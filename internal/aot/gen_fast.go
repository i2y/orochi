package aot

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
)

// This file writes what is special to frameless code (product.go): the
// function aotFast_<id> and its entry, the records that it leaves for the
// interpreter where it stops, and the calls of frameless functions, from
// frameless code and from code with a frame.
//
// A frameless function returns its result, of the Go type of the function's
// return type, and a status. Where a stop holds it appends the record of its
// state to the thread's buffer (aotrt.Before) and returns the status Deopt.
// Then each caller appends its own (aotrt.AtCall) and returns Deopt too, up to
// the code that entered the first, which makes the frames of the records and
// has the interpreter go on (aotrt.Materialize).
//
// The registers that hold a function, a builtin or a module have no variables
// here: the closure says what they hold (static).

func (gf *genFunc) fastName() string { return "aotFast_" + gf.id }
func (gf *genFunc) closure() string  { return "aotK_" + gf.id }

// addCall adds the frameless function callee to those that the code of gf
// calls.
func (gf *genFunc) addCall(callee *genFunc) {
	if !slices.Contains(gf.calls, callee) {
		gf.calls = append(gf.calls, callee)
	}
}

// compares reports whether the frameless function gf, or one that it calls,
// has an instruction for which the interpreter counts the C recursion
// (countsCompare). The recursion is the same in all calls of frameless code, so
// what enters it tests the room for them once, that of aotrt.StrRoom, which is
// enough for each of them. Without the room, the interpreter makes the call and
// raises.
func (g *generator) compares(gf *genFunc) bool {
	seen := map[*Function]bool{}
	var compares func(f *Function) bool
	compares = func(f *Function) bool {
		if seen[f] {
			return false
		}
		seen[f] = true
		return slices.ContainsFunc(f.Instrs, func(ti Instr) bool {
			return ti.Reachable && (ti.countsCompare() || slices.ContainsFunc(ti.Call.Callees(), compares))
		})
	}
	return compares(gf.fn)
}

// countsCompare reports whether the interpreter may count the C recursion
// twice in the instruction: in a comparison, also that of min and max, in
// int.__floor__ and int.__ceil__, and where it makes a str of a value. An
// operation that counts it once (a math function, a builtin of the style callO)
// needs no more than a running frame leaves, once its inline cache is filled,
// as frameless code takes it to be.
func (ti *Instr) countsCompare() bool {
	if !slices.Contains(ti.Stops, StopCRecursion) {
		return false
	}
	switch call := ti.Call; {
	case call == nil:
		return true
	case call.Kind == CallMath:
		return (call.Name == "floor" || call.Name == "ceil") && call.Args[0].Kind != KindFloat
	default:
		return !slices.Contains([]string{"abs", "chr", "len", "ord"}, call.Name)
	}
}

// constant returns the Go of the constant i of the code, an object.
func (fg *funcGen) constant(i int) string {
	if fg.framed() {
		return fmt.Sprintf("aotrt.Const(f, %d)", i)
	}
	return fg.gf.need(fg.g.constantVar(fg.gf, i)).value()
}

// needName has the closure check the name whose value the instruction pc puts
// into register A of frameless code, which has no variable.
func (fg *funcGen) needName(pc, A int) error {
	x, ok := fg.fn.staticsAfter(pc, fg.gf.statics[pc])[int32(A)]
	if !ok {
		return fmt.Errorf("a global with no resolution")
	}
	v, err := fg.g.staticVar(fg.gf, x)
	if err != nil {
		return err
	}
	fg.gf.need(v)
	return nil
}

// nameOf returns the name of the function callee that register r holds before
// the instruction pc. In code with a frame the register can have it from
// several names: then it is one of them, and the code tests whether the
// register holds what that name does.
func (fg *funcGen) nameOf(pc, r int, callee *genFunc) (*globalVar, error) {
	x, ok := fg.gf.statics[pc][int32(r)]
	for p := 0; !ok && fg.framed() && p < len(fg.gf.statics); p++ {
		if fg.gf.statics[p] == nil {
			continue
		}
		for _, s := range fg.fn.staticsAfter(p, fg.gf.statics[p]) {
			if s.fn() == callee.fn {
				x, ok = s, true
				break
			}
		}
	}
	if !ok {
		return nil, fmt.Errorf("no name says which function r%d holds", r)
	}
	v, err := fg.g.staticVar(fg.gf, x)
	if err != nil {
		return nil, err
	}
	return fg.gf.need(v), nil
}

// fastResults are the results of a frameless function that returns a value of
// the type t: the value, if it needs a variable, and the status.
func fastResults(t Type) string {
	if len(layouts[t.Kind].vars) == 0 {
		return "aotrt.Status"
	}
	return "(" + goType(t.Kind) + ", aotrt.Status)"
}

// fastReturn is the return statement of frameless code with the value x and
// the status.
func (fg *funcGen) fastReturn(x, status string) string {
	if k := fg.fn.Return.Kind; len(layouts[k].vars) != 0 {
		return "return " + x + ", aotrt." + status
	}
	return "return aotrt." + status
}

// fastZero is the value of the Go type of the function's result that goes with
// the status Deopt, where it means nothing.
func (fg *funcGen) fastZero() string {
	switch goType(fg.fn.Return.Kind) {
	case "int64", "float64":
		return "0"
	case "bool":
		return "false"
	}
	return "aotrt.Value{}"
}

// record writes to w the code that appends the record of the state at the
// instruction pc and returns: before the instruction (Before), or at a call
// whose callee stopped (AtCall). It has the bound locals and the registers
// temps.
func (fg *funcGen) record(w *bytes.Buffer, method string, pc int, temps []int32) {
	if fg.g.opts.Counters {
		fmt.Fprintf(w, "aotCountRecord(%d, %d, %t)\n", fg.gf.index, pc, method == "AtCall")
	}
	var regs bytes.Buffer
	fg.writeLocals(&regs, pc, fg.dirty[pc])
	for _, r := range temps {
		fg.setReg(&regs, pc, int(r), fg.slot(pc, int(r)).Type)
	}
	rec := fmt.Sprintf("aotrt.%s(ts, &%s, %d)", method, fg.gf.funcVar(), pc)
	if regs.Len() == 0 {
		fmt.Fprintf(w, "%s\n", rec)
	} else {
		fmt.Fprintf(w, "{\nrec := %s\n%s}\n", rec, regs.Bytes())
	}
	fmt.Fprintf(w, "%s\n", fg.fastReturn(fg.fastZero(), "Deopt"))
}

// recordReg writes the code that writes register r, of type t before the
// instruction pc, to the record rec.
func (fg *funcGen) recordReg(w *bytes.Buffer, pc, r int, t Type, vars func() []string) {
	x, named := fg.gf.statics[pc][int32(r)]
	switch {
	case named:
		v, err := fg.g.staticVar(fg.gf, x)
		if err != nil {
			panic(fmt.Sprintf("aot: r%d at %d: %v", r, pc, err))
		}
		fmt.Fprintf(w, "rec.Value(%d, %s)\n", r, fg.gf.need(v).value())
	case t.Kind.isStatic():
		panic(fmt.Sprintf("aot: r%d holds %s that no name says, at %d", r, t, pc))
	case t.Kind == KindNull:
		// A register that is not written is NULL.
	case t.Kind == KindRange:
		fmt.Fprintf(w, "rec.Range(ts, %d, %s)\n", r, strings.Join(vars(), ", "))
	default:
		fmt.Fprintf(w, "rec.%s(%s)\n", layouts[t.Kind].rec, strings.Join(append([]string{fmt.Sprint(r)}, vars()...), ", "))
	}
}

// fastCall writes the statement that calls the frameless function callee with
// the arguments args and with room for calls inside it, and returns the
// variable of the result, or "" when the callee has none.
func (fg *funcGen) fastCall(callee *genFunc, room string, args []string) string {
	call := callee.fastName() + "(" + strings.Join(append([]string{"ts", room}, args...), ", ") + ")"
	k := callee.fn.Return.Kind
	if k == KindNever {
		fg.line("%s", call) // it always stops
		return ""
	}
	if len(layouts[k].vars) == 0 {
		fg.line("%s = %s", fg.scratch("st"), call)
		return ""
	}
	x := fg.scratch(resultScratch(k))
	fg.line("%s, %s = %s", x, fg.scratch("st"), call)
	return x
}

// resultScratch is the scratch variable of a result of kind k: xi, xf, xb, or xl
// for a Value.
func resultScratch(k Kind) string {
	return "x" + strings.Replace(layouts[k].vars[0].suffix, "v", "l", 1)
}

// callInFast writes the call of the frameless function callee in frameless
// code.
func (fg *funcGen) callInFast(pc, A int, callee *genFunc, args []string) {
	x := fg.fastCall(callee, "room-1", args)
	left := fg.gotoStop(StopCallLeft, pc, fmt.Sprintf("c%d", pc))
	fmt.Fprintf(&fg.tail, "c%d:\n", pc)
	fg.record(&fg.tail, "AtCall", pc, fg.fn.Instrs[pc].LiveAfter)
	if callee.fn.Return.Kind == KindNever {
		fg.line("%s", left)
		return
	}
	fg.line("if st != aotrt.Returned {\n%s\n}", left)
	fg.assign(A, callee.fn.Return.Kind, x)
}

// callFastInFrame writes the call of the frameless function callee in code
// with a frame. Where the callee stops, the block m<pc> makes its frames, and
// the code goes on with the result at n<pc>.
func (fg *funcGen) callFastInFrame(pc, A int, callee *genFunc, args []string) error {
	res := callee.fn.Return.Kind
	result := fg.fastCall(callee, "room-1", args)
	w := &fg.tail
	fmt.Fprintf(w, "m%d:\n", pc)
	fg.writeLocals(w, pc, fg.dirty[pc])
	fmt.Fprintf(w, "aotrt.SetPC(f, %d)\n%s = aotrt.Materialize(ts, nil)\nchecked = false\n", pc, fg.scratch("r"))
	if _, err := fg.callResult(w, pc, A, res); err != nil {
		return err
	}
	if res == KindNever {
		fg.line("goto m%d", pc)
		return nil
	}
	fg.line("if st != aotrt.Returned {\ngoto m%d\n}\nn%d:", pc, pc)
	// What ran can have written the locals of the frame, when a frame object
	// gives access to them, or turned monitoring or a step budget on.
	fmt.Fprintf(w, "if aotrt.HasFrameObject(f) {\n%s\n}\nif aotrt.NoEntry(ts) {\n%s\n}\ngoto n%d\n",
		fg.gotoStop(StopCallLocals, pc, fmt.Sprintf("c%d", pc)), fg.gotoStop(StopCallBreaker, pc, fmt.Sprintf("c%d", pc)), pc)
	fg.afterCall(pc, A, res)
	fg.assign(A, res, result)
	return nil
}

// ranPython returns the code that says that Python code has run since the
// closure was checked.
func (fg *funcGen) ranPython() string {
	if fg.entersFast {
		return "checked = false\n"
	}
	return ""
}

// assembleFast writes the frameless function and its entry.
func (fg *funcGen) assembleFast() {
	gf, fn := fg.gf, fg.fn
	w := &fg.out
	params := fg.writeEntry(w)
	// The interpreter makes the call where there is pending work, which it does
	// at the callee's entry, where a name holds something else now, and at the
	// limit of the C recursion.
	refused := []string{"aotrt.Breaker(ts)"}
	if fg.g.addClosure(gf) {
		refused = append(refused, fmt.Sprintf("!aotrt.Check(ts, fn, &%s)", gf.closure()))
	}
	if fg.g.compares(gf) {
		refused = append(refused, "!aotrt.StrRoom(ts)")
	}
	if fg.g.opts.ForceStops {
		refused = append(refused, "aotForced()")
	}
	fmt.Fprintf(w, "if %s {\nreturn aotrt.Refused()\n}\n", strings.Join(refused, " || "))
	call := gf.fastName() + "(" + strings.Join(append([]string{"ts", "aotrt.Room(ts)-1"}, params...), ", ") + ")"
	const left = "return aotrt.Materialize(ts, fn)\n"
	switch l := &layouts[fn.Return.Kind]; {
	case fn.Return.Kind == KindNever:
		fmt.Fprintf(w, "%s\n%s}\n\n", call, left)
	case len(l.vars) == 0:
		fmt.Fprintf(w, "if %s != aotrt.Returned {\n%s}\nreturn %s\n}\n\n", call, left, l.box)
	default:
		fmt.Fprintf(w, "r, st := %s\nif st != aotrt.Returned {\n%s}\nreturn %s\n}\n\n", call, left, fmt.Sprintf(l.box, "r"))
	}
	sig := []string{"ts *aotrt.Thread", "room int"}
	for i, p := range fn.Params {
		sig = append(sig, fmt.Sprintf("%s %s", fg.localName(i), goType(p.Kind)))
	}
	fmt.Fprintf(w, "func %s(%s) %s {\n", gf.fastName(), strings.Join(sig, ", "), fastResults(fn.Return))
	if fg.g.opts.Counters {
		fmt.Fprintf(w, "aotCountEnter(%d)\n", gf.index)
	}
	fg.writeCode(w)
}
