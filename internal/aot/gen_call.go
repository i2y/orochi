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
	// fn is the Go of its function object, which a function with a frame gets,
	// and which has the defaults of one that has no name.
	fn string
	// name is a name that holds the function object, of a frameless function:
	// the closure of the code has it. held says that the code has checked its
	// closure where a register got the function, and that nothing has changed
	// since.
	name *globalVar
	held bool
	// value says that the callable, whose function object fn is, was expected
	// to be a function of the def (KindDef).
	value bool
	// method is instead the Go of the function object that was found through an
	// object, in code with a frame.
	method string
	// obj is the Go of the new object when the callee is its __init__: the
	// result of the call.
	obj string
	// site is the aotrt.NewSite of obj, which the code of the call makes.
	site string
	// op is the operator whose method the callee is, or nil, and regs are then
	// the registers of the arguments, which are not those of a Call.
	op   *operator
	regs []int
	// label ends the labels of the call, when the instruction has one for each
	// of several callees.
	label string
}

// at is the label of the call at pc with the first letter kind.
func (callee *calledFunc) at(kind string, pc int) string {
	return kind + strconv.Itoa(pc) + callee.label
}

// returned is the Go of the result of the call, for r, that of what the function
// object returned.
func (callee *calledFunc) returned(r string) string {
	switch {
	case callee.obj != "":
		return "aotrt.InitResult(ts, " + callee.obj + ", " + r + ")"
	case callee.op != nil:
		return callee.op.result(r)
	}
	return r
}

// record is the Go that tells the record rec of the call what its result is, when
// it is not what the function returned.
func (callee *calledFunc) record() string {
	switch {
	case callee.obj != "":
		return fmt.Sprintf("rec.Init(%s)\n", callee.obj)
	case callee.op != nil:
		return fmt.Sprintf("rec.Operator(%s, %s, %s)\n", callee.op.op, callee.op.left, callee.op.right)
	}
	return ""
}

// result is the kind of the result of the call.
func (callee *calledFunc) result() Kind {
	k := callee.gf.fn.Return.Kind
	if callee.obj != "" && k != KindNever {
		return KindInstance
	}
	return k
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
	callee.held = fg.held(pc, B) != ""
	if fg.kind(pc, B) == KindDef {
		callee, other = fg.calledValue(pc, B, callee)
	} else if callee.gf.fast {
		if callee.name, err = fg.nameOf(pc, B, callee.gf); err != nil {
			return err
		}
		if !callee.held {
			other = fmt.Sprintf("!aotrt.Is(%s, %s)", fg.regVar(B, KindFunc), callee.name.value())
		}
	} else if fg.framed() {
		fg.line("%s = aotrt.Callee(%s, &%s)", fg.scratch("callee"), fg.object(pc, B, KindFunc), callee.gf.funcVar())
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
// and the room of the recursions (checkNames, ready). Pending work waits for the
// next check of the code. In frameless code only the room can be missing, or
// there is pending work, which the interpreter does at the callee's entry.
func (fg *funcGen) beforeCall(pc int, callee calledFunc, other string) {
	switch {
	case !fg.framed():
		if other != "" {
			fg.stopIf(StopCallee, other, pc)
		}
		if fg.inPlace(pc) {
			// The code around it has made the test (foldRoom), and pending work
			// waits as at the jumps back (foldTurns).
			return
		}
		full := fmt.Sprintf("!aotrt.MayCall(ts, %s)", fg.roomInside())
		if callee.op != nil {
			full += fmt.Sprintf(" || !aotrt.MayOperate(ts, %s)", fg.roomInside())
		}
		fg.stopIf(StopCallRoom, full, pc)
	case !callee.gf.fast:
		fg.stopIf(StopCallee, anyOf(other, "!aotrt.CanCall(ts)"), pc)
	default:
		switch {
		case callee.method != "":
			fg.ready(StopCallee, callee.method, callee.gf, pc)
		case !callee.held:
			fg.checkNames(pc, StopCallee)
		}
		if other != "" {
			fg.stopIf(StopCallee, other, pc)
		}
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
	if fg.callsInPlace(pc) != nil {
		if ok, err := fg.inline(pc, A, callee, args); ok || err != nil {
			return err
		}
	}
	return fg.makeCall(pc, A, callee, args)
}

// makeCall is callCompiled for a call that is not in place.
func (fg *funcGen) makeCall(pc, A int, callee calledFunc, args []string) error {
	if fg.inlined != nil {
		fg.inlined.late = true // the call around it leaves no record
		return nil
	}
	if callee.site != "" {
		fg.line("%s = aotrt.New(ts, &%s)", callee.obj, callee.site)
		fg.stopIf(StopNew, callee.obj+".IsNULL()", pc)
	}
	if callee.gf.fast {
		if callee.name != nil || callee.value {
			fg.gf.addCall(callee.gf)
		}
		args = fg.withFunc(callee, args)
		if fg.framed() {
			return fg.callFastInFrame(pc, A, callee, args)
		}
		fg.callInFast(pc, A, callee, args)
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
	if callee.op != nil {
		fg.line("%s", callee.op.enter())
	}
	made := callee.gf.body() + "(" + strings.Join(append([]string{"ts", callee.fn}, args...), ", ") + ")"
	fg.line("%s = %s", fg.scratch("r"), callee.returned(made))
	fg.body.WriteString(fg.ranPython())
	res := callee.result()
	x, err := fg.callResult(&fg.body, pc, A, res)
	if err != nil || res == KindNever {
		return err
	}
	c := callee.at("c", pc)
	fg.afterCall(pc, A, res, c)
	if fg.loop != nil {
		fg.loopAgain(pc, c)
		fg.assignResult(pc, A, res, x)
		return nil
	}
	// StopCallLocals: the locals of the frame, which code that ran
	// during the call may have written through a frame object's f_locals.
	fg.reload(pc, []int{A}, c)
	// StopCallBreaker: monitoring or a step budget, which the callee may
	// have turned on.
	fg.line("if aotrt.NoEntry(ts) {\n%s\n}", fg.gotoStop(StopCallBreaker, pc, c))
	fg.assignResult(pc, A, res, x)
	return nil
}

// callResult writes to w what follows a call at pc whose result is the Value
// r: an exception unwinds the frame (StopCallError), a result that is not of
// the kind res goes on in the interpreter after the call (StopCallResult), and
// one of the kind goes to the scratch variable that callResult returns.
func (fg *funcGen) callResult(w *bytes.Buffer, pc, A int, res Kind) (x string, err error) {
	failed := fmt.Sprintf("if r.IsNULL() {\n%s%s\n}\n%s%saotrt.SetValue(f, %d, r)\nreturn %s",
		fg.countKind(StopCallError, pc), fg.raised(pc), fg.countKind(StopCallResult, pc), fg.liveAfter(pc), A, fg.after(pc))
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

// afterCall writes the block with the label c of the stops after the call at pc,
// whose result, of kind res, is in its scratch variable.
func (fg *funcGen) afterCall(pc, A int, res Kind, c string) {
	fmt.Fprintf(&fg.tail, "%s:\n%s", c, fg.liveAfter(pc))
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
	if fg.loop != nil {
		return fg.loopLiveAfter(pc)
	}
	var live bytes.Buffer
	for _, r := range fg.fn.Instrs[pc].LiveAfter {
		fg.setRegAfter(&live, pc, int(r))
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
	case callee.name == nil && kwonly:
		return fmt.Sprintf("aotrt.KwDefault(ts, %s, %d)", callee.fn, i)
	case callee.name == nil:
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
// nothing of the call has happened: a default or an argument of another type
// than the parameter's (StopDefault, StopArgument) stops before the call.
func (fg *funcGen) callArgs(pc int, in bytecode.Instr, call *Call, callee calledFunc) ([]string, error) {
	params := callee.gf.fn.Params
	first := int(in.B) + 2
	if call.Self {
		first--
	}
	reg := func(arg int) int {
		if callee.regs != nil {
			return callee.regs[arg]
		}
		return first + arg
	}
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
			switch t := fg.slot(pc, reg(s.Arg)).Type; {
			case tested(t, p):
				exprs[i] = fg.unbox(StopArgument, pc, p, fg.box(pc, reg(s.Arg)))
			case !passes(t, p):
				return nil, fmt.Errorf("argument %d is %s for a parameter %s", s.Arg, t, p)
			case p.Kind.IsAny():
				exprs[i] = fg.box(pc, reg(s.Arg))
			default:
				exprs[i] = fg.data(pc, reg(s.Arg))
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
				if arg < 0 {
					items[j] = callee.obj
				} else {
					items[j] = fg.box(pc, reg(arg))
				}
			}
			exprs[i] = "aotrt.BuildTuple(" + strings.Join(items, ", ") + ")"
		case SourceNew:
			exprs[i] = callee.obj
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
