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
// makes an operation for which the interpreter counts the C recursion more than
// a running frame has room for (StopCRecursion). The recursion is the same in
// all calls of frameless code, so what enters it tests the room for them once.
// Without the room, the interpreter makes the call and raises.
func (g *generator) compares(gf *genFunc) bool {
	seen := map[*Function]bool{}
	var compares func(f *Function) bool
	compares = func(f *Function) bool {
		if seen[f] {
			return false
		}
		seen[f] = true
		return slices.ContainsFunc(f.Instrs, func(ti *Instr) bool {
			_, fold := ti.info.Data.(*foldSite) // the generator runs in a call from C code
			return ti.Reachable && (fold || slices.Contains(ti.Stops, StopCRecursion) || slices.ContainsFunc(ti.Call.Callees(), compares))
		})
	}
	return compares(gf.fn)
}

// constant returns the Go of the constant i of the code, an object.
func (fg *funcGen) constant(i int) string {
	if fc := fg.fn.folded; fc != nil && i >= len(fc.own.Consts) {
		// It is one of a code object that is a constant.
		path := fc.paths[i-len(fc.own.Consts)]
		x := fg.constant(int(path[0]))
		for _, k := range path[1:] {
			x = fmt.Sprintf("aotrt.CodeConst(%s, %d)", x, k)
		}
		return x
	}
	switch {
	case fg.framed():
		return fmt.Sprintf("aotrt.Const(f, %d)", i)
	case fg.gf.takesFunc || fg.folding:
		return fmt.Sprintf("aotrt.ConstOf(%s, %d)", fg.runs(), i)
	}
	return fg.gf.need(fg.g.constantVar(fg.gf, i)).value()
}

// nameOf returns the name of the function callee that register r holds before
// the instruction pc. In code with a frame the register can have it from
// several names: then it is one of them, and the code tests whether the
// register holds what that name does.
func (fg *funcGen) nameOf(pc, r int, callee *genFunc) (*globalVar, error) {
	x := fg.staticOf(pc, r, func(s static) bool { return fg.g.byFunc[s.fn()] == callee })
	if x == nil {
		return nil, fmt.Errorf("no name says which function r%d holds", r)
	}
	v, err := fg.g.staticVar(fg.gf, *x)
	if err != nil {
		return nil, err
	}
	return fg.gf.need(v), nil
}

// staticOf returns the static that register r holds before the instruction pc,
// or in code with a frame, where it can have several names, one that is.
func (fg *funcGen) staticOf(pc, r int, is func(s static) bool) *static {
	if x, ok := fg.gf.statics[pc][int32(r)]; ok {
		return &x
	}
	for p := 0; fg.framed() && p < len(fg.gf.statics); p++ {
		if fg.gf.statics[p] == nil {
			continue
		}
		for _, s := range fg.fn.staticsAfter(p, fg.gf.statics[p]) {
			if is(s) {
				return &s
			}
		}
	}
	return nil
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
// whose callee stopped (AtCall), at the label at. It has the bound locals, the
// registers temps and what of the call is told to the record
// (calledFunc.record).
func (fg *funcGen) record(w *bytes.Buffer, method, at string, pc int, temps []int32, call string) {
	var code, regs bytes.Buffer
	if fg.g.opts.Counters {
		fmt.Fprintf(&code, "aotCountRecord(%d, %d, %t)\n", fg.gf.index, pc, method == "AtCall")
	}
	code.WriteString(fg.fieldsAt(pc))
	regs.WriteString(call)
	fg.writeLocals(&regs, pc, fg.dirty[pc])
	for _, r := range temps {
		fg.setTemp(&regs, pc, int(r))
	}
	code.Write(fg.made.Bytes())
	fg.made.Reset()
	rec := fmt.Sprintf("aotrt.%s(ts, &%s, %d)", method, fg.gf.funcVar(), pc)
	if fg.gf.takesFunc {
		rec += ".Of(fn)"
	}
	if regs.Len() == 0 {
		fmt.Fprintf(&code, "%s\n", rec)
	} else {
		fmt.Fprintf(&code, "rec := %s\n%s", rec, regs.Bytes())
	}
	result := ""
	if len(layouts[fg.fn.Return.Kind].vars) != 0 {
		result = fg.fastZero() + ", "
	}
	fmt.Fprintf(w, "return %s%s\n", result, fg.exit(at, code.String()))
}

// exit writes the code that a stop runs last to a function of its own, whose
// parameters are the variables that it reads, and returns the call. The
// function itself stays small so: the Go compiler inlines next to nothing into
// a function of more than 5000 nodes (inlineBigFunctionNodes), and the records
// of the stops, which hardly ever run, are most of the code. The floats go there
// in an array, which is passed in memory: the Go compiler keeps a variable near
// the register in which a call takes it, and moved it there and back in every
// turn of a loop.
func (fg *funcGen) exit(at, code string) string {
	return fg.outside("aotStop_"+fg.gf.id+"_"+at, code+"return aotrt.Deopt\n", "aotrt.Status")
}

// outside writes the function name with the code and the type of the result, and
// returns the call of it.
func (fg *funcGen) outside(name, code, result string) string {
	types := map[string]string{"fn": "*aotrt.Function"}
	if fg.framed() {
		types["f"] = "*aotrt.Frame"
	}
	for i, p := range fg.fn.Params {
		types[fg.localName(i)] = goType(p.Kind)
	}
	params, args := []string{"ts *aotrt.Thread"}, []string{"ts"}
	var floats []string
	for _, name := range goNames(code) {
		typ := fg.vars[name]
		if typ == "" {
			typ = types[name]
		}
		switch {
		case typ == "" || slices.Contains(args, name) || slices.Contains(floats, name):
		case typ == "float64":
			floats = append(floats, name)
		default:
			params, args = append(params, name+" "+typ), append(args, name)
		}
	}
	var unpack bytes.Buffer
	if n := max(len(floats), 2); len(floats) > 0 { // an array of one would be in a register
		params, args = append(params, fmt.Sprintf("floats [%d]float64", n)), append(args, fmt.Sprintf("[%d]float64{%s}", n, strings.Join(floats, ", ")))
		for i, name := range floats {
			fmt.Fprintf(&unpack, "%s := floats[%d]\n", name, i)
		}
	}
	fmt.Fprintf(&fg.exits, "//go:noinline\nfunc %s(%s) %s {\n%s%s}\n\n", name, strings.Join(params, ", "), result, unpack.Bytes(), code)
	return name + "(" + strings.Join(args, ", ") + ")"
}

// goNames returns the identifiers of the Go code that are no selectors.
func goNames(code string) []string {
	var names []string
	for i := 0; i < len(code); {
		c := code[i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			i++
			for i < len(code) && code[i] != c {
				if code[i] == '\\' && c != '`' {
					i++
				}
				i++
			}
			i++
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9':
			start := i
			for i < len(code) && (code[i] == '_' || code[i] >= 'a' && code[i] <= 'z' || code[i] >= 'A' && code[i] <= 'Z' || code[i] >= '0' && code[i] <= '9') {
				i++
			}
			if start == 0 || code[start-1] != '.' {
				names = append(names, code[start:i])
			}
		default:
			i++
		}
	}
	return names
}

// recordReg writes the code that writes register r, of type t before the
// instruction pc, to the record rec.
func (fg *funcGen) recordReg(w *bytes.Buffer, pc, r int, t Type, vars func() []string) {
	x, named := fg.gf.statics[pc][int32(r)]
	switch {
	case named && x.konst > 0:
		fmt.Fprintf(w, "rec.Value(%d, %s)\n", r, fg.constant(x.konst-1))
	case named:
		v, err := fg.g.staticVar(fg.gf, x)
		if err != nil {
			panic(fmt.Sprintf("aot: r%d at %d: %v", r, pc, err))
		}
		fmt.Fprintf(w, "rec.Value(%d, %s)\n", r, fg.gf.need(v).value())
	case t.Kind == KindBound:
		fmt.Fprintf(w, "rec.Value(%d, %s)\n", r, fg.boundValue(pc, r, t))
	case t.Kind.isStatic():
		panic(fmt.Sprintf("aot: r%d holds %s that no name says, at %d", r, t, pc))
	case t.Kind == KindNull:
		// A register that is not written is NULL.
	case t.Kind == KindGenexp:
		fg.madeValue(w, r, fg.genexp(t))
	case t.Kind == KindRange:
		fmt.Fprintf(w, "rec.Range(ts, %d, %s)\n", r, strings.Join(vars(), ", "))
	default:
		fmt.Fprintf(w, "rec.%s(%s)\n", layouts[t.Kind].rec, strings.Join(append([]string{fmt.Sprint(r)}, vars()...), ", "))
	}
}

// fastCall writes the statement that calls the frameless function callee with
// the arguments args and with room for calls inside it, and returns the
// variable of the result, or "" when the callee has none. The result of an
// __init__ is the new object.
func (fg *funcGen) fastCall(callee calledFunc, room string, args []string) string {
	call := callee.gf.fastName() + "(" + strings.Join(append([]string{"ts", room}, args...), ", ") + ")"
	k := callee.gf.fn.Return.Kind
	if k == KindNever {
		fg.line("%s", call) // it always stops
		return ""
	}
	if callee.obj != "" {
		fg.line("%s = %s\n%s = %s", fg.scratch("st"), call, fg.scratch("xl"), callee.obj)
		return "xl"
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
func (fg *funcGen) callInFast(pc, A int, callee calledFunc, args []string) {
	if fg.inPlace(pc) {
		fg.callInPlace(pc, A, callee, args)
		return
	}
	x := fg.fastCall(callee, "room-1", args)
	left := fg.gotoStop(StopCallLeft, pc, callee.at("c", pc))
	fmt.Fprintf(&fg.tail, "%s:\n", callee.at("c", pc))
	// The interpreter goes on after the call, or in its handler.
	ti := fg.fn.Instrs[pc]
	temps := slices.Clone(ti.LiveAfter)
	for _, r := range ti.LiveRaised {
		if !slices.Contains(temps, r) {
			temps = append(temps, r)
		}
	}
	fg.record(&fg.tail, "AtCall", callee.at("c", pc), pc, temps, callee.record())
	res := callee.result()
	if res == KindNever {
		fg.line("%s", left)
		return
	}
	fg.line("if st != aotrt.Returned {\n%s\n}", left)
	fg.assignResult(pc, A, res, x)
}

// assignResult assigns the result x, of kind k, of the call at pc to register A.
// The register can have it as any object, where the call has several callees.
func (fg *funcGen) assignResult(pc, A int, k Kind, x string) {
	if u := fg.unmadeBy(pc); u != nil {
		fg.line("%s, %s = %s, nil", u.obj, u.plan, x) // the call has made it
		fg.bind(A)
		return
	}
	if to := fg.fn.Instrs[pc].Result.Kind; to != k && to.IsAny() {
		if len(layouts[k].vars) == 0 {
			x = layouts[k].box
		} else {
			x = fmt.Sprintf(layouts[k].box, x)
		}
		k = to
	}
	fg.assign(A, k, x)
}

// callFastInFrame writes the call of the frameless function callee in code
// with a frame. Where the callee stops, the block m<pc> makes its frames, and
// the code goes on with the result at n<pc>.
func (fg *funcGen) callFastInFrame(pc, A int, callee calledFunc, args []string) error {
	res := callee.result()
	dirty := fg.dirty[pc]
	var stored []bool // the names that the loop takes again after the call
	if fg.loop != nil {
		var used, now []bool
		used, stored = fg.namesOf(fg.fn.Instrs[pc].Call)
		dirty, now = without(dirty, used)
		fg.writeLocals(&fg.body, pc, now)
	}
	result := fg.fastCall(callee, "room-1", args)
	w := &fg.tail
	m, n, c := callee.at("m", pc), callee.at("n", pc), callee.at("c", pc)
	fmt.Fprintf(w, "%s:\n", m)
	fg.writeLocals(w, pc, dirty)
	fg.writeHeld(w, pc)
	materialize := callee.returned("aotrt.Materialize(ts, nil)")
	if callee.obj != "" {
		materialize = "aotrt.MaterializeInit(ts, nil, " + callee.obj + ")"
	}
	fmt.Fprintf(w, "aotrt.SetPC(f, %d)\n", pc)
	if callee.op != nil {
		fmt.Fprintf(w, "%s\n", callee.op.enter())
	}
	fmt.Fprintf(w, "%s = %s\n", fg.scratch("r"), materialize)
	if _, err := fg.callResult(w, pc, A, res); err != nil {
		return err
	}
	if res == KindNever {
		fg.line("goto %s", m)
		return nil
	}
	fg.line("if st != aotrt.Returned {\ngoto %s\n}\n%s:", m, n)
	// What ran can have written the locals of the frame, when a frame object
	// gives access to them, or turned monitoring or a step budget on, or
	// changed what a name holds.
	hold := fg.namesHold(pc, fg.fn.Instrs[pc].LiveAfter, !fg.g.runsPython(fg.fn.Instrs[pc]), fg.gotoStop(StopCallee, pc, c))
	if fg.loop != nil {
		fmt.Fprintf(w, "%s%sgoto %s\n", hold, fg.loopSame(pc, stored, c), n)
	} else {
		fmt.Fprintf(w, "if aotrt.HasFrameObject(f) {\n%s\n}\nif aotrt.NoEntry(ts) {\n%s\n}\n%sgoto %s\n",
			fg.gotoStop(StopCallLocals, pc, c), fg.gotoStop(StopCallBreaker, pc, c), hold, n)
	}
	fg.afterCall(pc, A, res, c)
	if slices.Contains(stored, true) {
		var changed bytes.Buffer
		fg.writeLocals(&changed, pc, dirty)
		for r, ok := range stored {
			if ok {
				fg.takeName(pc, r, changed.String()+fg.gotoStop(StopCallLocals, pc, c))
			}
		}
	}
	fg.assignResult(pc, A, res, result)
	return nil
}

// ranPython returns the code that says that the closure has to be checked again:
// Python code has run since the last check, or a variable was stored.
func (fg *funcGen) ranPython() string {
	if fg.names {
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
	switch checked := fg.g.addClosure(gf); {
	case gf.self:
		// super() in it needs the function itself.
		refused = append(refused, fmt.Sprintf("!aotrt.CheckMethod(ts, fn, &%s, &%s)", gf.closure(), gf.funcVar()))
	case checked:
		refused = append(refused, fmt.Sprintf("!aotrt.Check(ts, fn, &%s)", gf.closure()))
	}
	if fg.g.compares(gf) {
		refused = append(refused, "!aotrt.StrRoom(ts)")
	}
	if fg.g.opts.ForceStops {
		refused = append(refused, "aotForced()")
	}
	fmt.Fprintf(w, "if %s {\nreturn aotrt.Refused()\n}\n", strings.Join(refused, " || "))
	params = fg.withFunc(calledFunc{gf: gf, fn: "fn"}, params)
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
	if gf.takesFunc {
		sig = append(sig, "fn *aotrt.Function")
	}
	for i, p := range fn.Params {
		sig = append(sig, fmt.Sprintf("%s %s", fg.localName(i), goType(p.Kind)))
	}
	fmt.Fprintf(w, "func %s(%s) %s {\n", gf.fastName(), strings.Join(sig, ", "), fastResults(fn.Return))
	if fg.g.opts.Counters {
		fmt.Fprintf(w, "aotCountEnter(%d)\n", gf.index)
	}
	fg.writeCode(w)
	w.Write(fg.exits.Bytes())
}
