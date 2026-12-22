package aot

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// calledFunc is a function of the program that the code calls.
type calledFunc struct {
	gf *genFunc
	// fn is the Go of its function object, which a function with a frame gets.
	fn string
	// name is a name that holds the function object, of a frameless function:
	// the closure of the code has it.
	name *globalVar
}

// emitCallFunc writes the call of a function of the program by a name (Call
// and CallKw).
func emitCallFunc(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	call, _, err := fg.callOf(pc, in)
	if err != nil {
		return err
	}
	callee := calledFunc{gf: fg.g.byFunc[call.Func], fn: "callee"}
	if callee.gf == nil {
		return fmt.Errorf("the callee %s is not a function of the program", call.Name)
	}
	// Whether the callable is another function than the one that the code was
	// compiled for. Of frameless code the closure says that it is not.
	B, other := int(in.B), ""
	if callee.gf.fast {
		if callee.name, err = fg.nameOf(pc, B, callee.gf); err != nil {
			return err
		}
		if fg.framed() {
			other = fmt.Sprintf("!aotrt.Is(%s, %s)", fg.regVar(B, KindFunc), callee.name.value())
		}
	} else if fg.framed() {
		fg.line("%s = aotrt.Callee(%s, &%s)", fg.scratch("callee"), fg.regVar(B, KindFunc), callee.gf.funcVar())
		other = "callee == nil"
	}
	fg.beforeCall(pc, callee, other)
	args, err := fg.callArgs(pc, in, call, callee)
	if err != nil {
		return err
	}
	return fg.callCompiled(pc, int(in.A), callee, args)
}

// beforeCall writes the tests before the call at pc of callee: whether
// compiled code can make it now, and other, the Go condition that another
// function is called ("" when there is none). Where not, the interpreter makes
// the call, from the state before it. Nothing of the call has happened, and
// nothing that the tests looked at can change before callCompiled.
//
// Before the call of a frameless function code with a frame checks the closure
// (checked says that it did so, and that no Python code has run since) and the
// room of the recursions. Pending work waits for the next check of the code.
// In frameless code only the room can be missing, or there is pending work,
// which the interpreter does at the callee's entry.
func (fg *funcGen) beforeCall(pc int, callee calledFunc, other string) {
	switch {
	case !fg.framed():
		if other != "" {
			fg.stopIf(StopCallee, other, pc)
		}
		fg.stopIf(StopCallRoom, "!aotrt.MayCall(ts, room)", pc)
	case !callee.gf.fast:
		fg.stopIf(StopCallee, anyOf(other, "!aotrt.CanCall(ts)"), pc)
	default:
		room := ""
		if fg.g.compares(callee.gf) {
			room = "!aotrt.CompareRoom(ts)"
		}
		fg.line("if !%s {", fg.scratch("checked"))
		fg.stopIf(StopCallee, anyOf(fmt.Sprintf("!aotrt.CheckFrame(ts, f, &%s)", fg.gf.closure()), room), pc)
		fg.line("checked = true\n}")
		fg.line("%s = aotrt.Room(ts)", fg.scratch("room"))
		fg.stopIf(StopCallee, anyOf("room <= 0", other), pc)
	}
}

// anyOf returns the Go condition that one of conds holds, without the empty
// ones.
func anyOf(conds ...string) string {
	return strings.Join(slices.DeleteFunc(conds, func(c string) bool { return c == "" }), " || ")
}

// callCompiled writes the call at pc of callee with the Go args of its
// parameters (callArgs), after beforeCall, and what follows the call. The
// result goes into register A.
func (fg *funcGen) callCompiled(pc, A int, callee calledFunc, args []string) error {
	if callee.gf.fast {
		fg.gf.addCall(callee.gf)
		if fg.framed() {
			return fg.callFastInFrame(pc, A, callee.gf, args)
		}
		fg.callInFast(pc, A, callee.gf, args)
		return nil
	}
	if !fg.framed() {
		return fmt.Errorf("code without a frame calls %s, which has one", callee.gf.fn.Name)
	}
	// The code that the callee runs can read the frame's locals and its
	// line (a frame object, a traceback): the frame gets them. The
	// temporaries are written only when the frame goes on in the
	// interpreter after the call: those live after it, and the result.
	fg.writeLocals(&fg.body, pc, fg.dirty[pc])
	fg.line("aotrt.SetPC(f, %d)", pc)
	fg.line("%s = %s(%s)", fg.scratch("r"), callee.gf.body(), strings.Join(append([]string{"ts", callee.fn}, args...), ", "))
	fg.body.WriteString(fg.ranPython())
	res := callee.gf.fn.Return.Kind
	x, err := fg.callResult(&fg.body, pc, A, res)
	if err != nil || res == KindNever {
		return err
	}
	fg.afterCall(pc, A, res)
	// StopCallLocals: the locals of the frame, which code that ran
	// during the call may have written through a frame object's f_locals.
	if reload := fg.reloadLocals(pc, A); reload != "" {
		fg.line("if aotrt.HasFrameObject(f) {\n%s}", reload)
	}
	// StopCallBreaker: monitoring or a step budget, which the callee may
	// have turned on.
	fg.line("if aotrt.NoEntry(ts) {\n%s\n}", fg.gotoStop(StopCallBreaker, pc, fmt.Sprintf("c%d", pc)))
	fg.assign(A, res, x)
	return nil
}

// callResult writes to w what follows a call at pc whose result is the Value
// r: an exception unwinds the frame (StopCallError), a result that is not of
// the kind res goes on in the interpreter after the call (StopCallResult), and
// one of the kind goes to the scratch variable that callResult returns.
func (fg *funcGen) callResult(w *bytes.Buffer, pc, A int, res Kind) (x string, err error) {
	failed := fmt.Sprintf("if r.IsNULL() {\n%sreturn %s\n}\n%s%saotrt.SetValue(f, %d, r)\nreturn %s",
		fg.countKind(StopCallError, pc), fg.unwind(pc), fg.countKind(StopCallResult, pc), fg.liveAfter(pc), A, fg.after(pc))
	switch l := &layouts[res]; {
	case res == KindNever:
		fmt.Fprintf(w, "%s\n", failed)
	case res == KindNone:
		fmt.Fprintf(w, "if !aotrt.IsNone(r) {\n%s\n}\n", failed)
	case res.IsAny():
		x = fg.scratch(resultScratch(res))
		fmt.Fprintf(w, "if %s = r; r.IsNULL() {\n%s\n}\n", x, failed)
	case l.as == "":
		return "", fmt.Errorf("a call that returns %s", res)
	default:
		x = fg.scratch(resultScratch(res))
		fmt.Fprintf(w, "%s, %s = aotrt.%s(r)\nif !ok {\n%s\n}\n", x, fg.scratch("ok"), l.as, failed)
	}
	return x, nil
}

// afterCall writes the block c<pc> of the stops after the call at pc, whose
// result, of kind res, is in its scratch variable.
func (fg *funcGen) afterCall(pc, A int, res Kind) {
	fmt.Fprintf(&fg.tail, "c%d:\n%s", pc, fg.liveAfter(pc))
	if len(layouts[res].vars) == 0 {
		fmt.Fprintf(&fg.tail, "aotrt.SetNone(f, %d)\n", A)
	} else {
		fmt.Fprintf(&fg.tail, "%s, %d, %s)\n", layouts[res].set, A, fg.scratch(resultScratch(res)))
	}
	fmt.Fprintf(&fg.tail, "return %s\n", fg.after(pc))
}

// liveAfter returns the code that writes the temporaries that live across the
// call at pc to the frame.
func (fg *funcGen) liveAfter(pc int) string {
	var live bytes.Buffer
	for _, r := range fg.fn.Instrs[pc].LiveAfter {
		fg.setReg(&live, pc, int(r), fg.slot(pc, int(r)).Type)
	}
	return live.String()
}

// emitKwNames writes the LoadConst of the names of a CallKw, which reads them
// only where the call goes on in the interpreter or makes a dict of them.
func emitKwNames(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if fg.framed() {
		fg.assign(int(in.A), KindTuple, fg.constant(int(in.B)))
	}
	return nil // frameless code has them in its closure (statics)
}

// kwNames returns the Go of the names of the CallKw at pc, whose register is r.
func (fg *funcGen) kwNames(pc, r int) string {
	if fg.framed() {
		return fg.regVar(r, KindTuple)
	}
	return fg.constant(int(fg.co.Instrs[pc-1].B))
}

// defaultOf returns the Go of the default of the parameter i of callee, or
// NULL when the function has none now.
func (fg *funcGen) defaultOf(callee calledFunc, i int, kwonly bool) string {
	var v *globalVar
	switch {
	case !callee.gf.fast && kwonly:
		return fmt.Sprintf("aotrt.KwDefault(ts, %s, %d)", callee.fn, i)
	case !callee.gf.fast:
		return fmt.Sprintf("aotrt.Default(%s, %d)", callee.fn, i)
	case kwonly:
		v = fg.g.global(callee.name, "Kind: aotrt.GlobalKwDefault", "Name: "+strconv.Quote(callee.gf.fn.Code.LocalsPlusNames[i]))
	default:
		v = fg.g.global(callee.name, "Kind: aotrt.GlobalDefault", "Index: "+strconv.Itoa(i))
	}
	return fg.gf.need(v).value()
}

// callArgs writes what the arguments of the call at pc of callee need, and
// returns the Go expressions of the parameters. It is after beforeCall, and
// nothing of the call has happened: a default of another type than
// the parameter's (StopDefault) stops before the call.
func (fg *funcGen) callArgs(pc int, in bytecode.Instr, call *Call, callee calledFunc) ([]string, error) {
	params := callee.gf.fn.Params
	first := int(in.B) + 2
	sources := call.Params
	if sources == nil {
		if len(call.Args) != len(params) {
			return nil, fmt.Errorf("%d arguments for %d parameters", len(call.Args), len(params))
		}
		sources = make([]ArgSource, len(call.Args))
		for i := range sources {
			sources[i].Arg = i
		}
	}
	if len(sources) != len(params) {
		return nil, fmt.Errorf("%d values for %d parameters", len(sources), len(params))
	}
	exprs := make([]string, len(sources))
	for i, s := range sources {
		p := params[i]
		switch s.Kind {
		case SourceArg:
			switch t := fg.slot(pc, first+s.Arg).Type; {
			case !passes(t, p):
				return nil, fmt.Errorf("argument %d is %s for a parameter %s", s.Arg, t, p)
			case p.Kind.IsAny():
				exprs[i] = fg.box(pc, first+s.Arg)
			default:
				exprs[i] = fg.data(pc, first+s.Arg)
			}
		case SourceDefault, SourceKwDefault:
			get := fg.defaultOf(callee, i, s.Kind == SourceKwDefault)
			if p.Kind.IsAny() {
				x := fg.temp("aotrt.Value")
				fg.line("%s = %s", x, get)
				fg.stopIf(StopDefault, x+".IsNULL()", pc)
				exprs[i] = x
			} else {
				// A NULL is of no kind.
				exprs[i] = fg.unbox(StopDefault, pc, p, get)
			}
		case SourceRest:
			items := make([]string, len(s.Rest))
			for j, arg := range s.Rest {
				items[j] = fg.box(pc, first+arg)
			}
			exprs[i] = "aotrt.BuildTuple(" + strings.Join(items, ", ") + ")"
		case SourceKwRest:
			items := []string{"ts"}
			npos := len(call.Args) - call.Keywords
			for _, arg := range s.Rest {
				names := fg.kwNames(pc, first+len(call.Args))
				items = append(items, fmt.Sprintf("aotrt.TupleAt(%s, %d)", names, arg-npos), fg.box(pc, first+arg))
			}
			exprs[i] = "aotrt.KwDict(" + strings.Join(items, ", ") + ")"
		}
	}
	return exprs, nil
}
