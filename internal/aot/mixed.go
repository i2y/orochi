package aot

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file compiles functions of which no rule compiles every instruction: the
// interpreter's own code does the others (aotrt.Exec) on the registers of the
// frame, as in a loop (gen_generic.go). So an import, a print or the call of a
// function that does not compile costs that instruction, and not the function.
//
// Such code has a frame. It is taken where it is expected to save time (gain):
// where the interpreter's code does most of a function, the interpreter is
// faster.

// mixedScope is what the analysis of such a function knows more than another.
type mixedScope struct {
	// compiles says whether a function of the program compiles.
	compiles func(c *candidate) bool
	// plainSuper says that the interpreter's code does every super() without
	// arguments of the function: one of them has no typed form, and the
	// instruction before it, which loads the class, has another result then.
	plainSuper bool
}

// needs returns the functions of the program of which the form needs one that
// compiles.
func (f *form) needs() []*funcRef { return neededBy(&f.opInfo) }

func neededBy(info *opInfo) []*funcRef {
	var refs []*funcRef
	if info.Call != nil {
		refs = slices.Clone(info.Call.refs())
	}
	switch load := info.Data.(type) {
	case *attrLoad:
		if load.ref != nil {
			refs = append(refs, load.ref)
		}
	case *classFunc:
		refs = append(refs, load.ref)
	case *boundMethod:
		refs = append(refs, load.refs...)
	}
	return refs
}

// adapt changes the form f of the instruction pc to its generic form where
// there is no Go of its types for the instruction, and where that calls a
// function that does not compile. What has no generic form either is left to
// the interpreter, and all that follows it.
func (s *mixedScope) adapt(a *analysis, pc int, in []aval, f *form) {
	if in == nil || f.Class == opLeave {
		return
	}
	ins := a.co.Instrs[pc]
	typed := f.rule != nil && f.rule.emit != nil && f.why == nil && callsAll(f.needs(), s.compiles)
	switch {
	case ins.Op == bytecode.OpLoadSuperAttr && ins.Flags&2 == 0:
		s.plainSuper = s.plainSuper || !typed
		typed = !s.plainSuper
	case ins.Op == bytecode.OpLoadDeref && slices.ContainsFunc(f.Writes, func(w regType) bool { return w.Type.Kind == KindClass }):
		typed = typed && !s.plainSuper
	case ins.Op == bytecode.OpMakeFunction:
		typed = typed && a.checkOp(pc) == nil
	case ins.Op == bytecode.OpGetIter || ins.Op == bytecode.OpForIter:
		typed = typed && (a.folded.inPlace(pc) || !overUnknown(ins, in[ins.B].typ))
	}
	if typed {
		return
	}
	st := &state{a: a, pc: pc, in: in}
	if ins.Op == bytecode.OpLoadGlobal {
		// Any other name is read as a variable is, which can hold anything.
		v, t := a.variableOf(ins), TypeObject
		if v != nil {
			a.uses(v)
			t = v.typ
		}
		info := st.loadVariable(ins, v, t)
		info.Global = &Global{Name: a.co.Names[ins.B], Kind: GlobalVar}
		*f = form{opInfo: info, rule: &globalRules[0]}
		return
	}
	info := a.fallback(st, ins)
	if ins.Op == bytecode.OpCall || ins.Op == bytecode.OpCallKw {
		if f.rule != nil && f.why == nil && len(f.Writes) == 1 && len(info.Writes) == 1 && f.Writes[0].Type.Kind.IsData() {
			// What the function is expected to return, which the code tests.
			info.Writes[0].Type, info.Learns = f.Writes[0].Type, f.Learns
		}
	}
	if genericIn(ins, &info) || ins.Op == bytecode.OpDeleteFast {
		*f = form{opInfo: info}
		return
	}
	*f = raises
}

// callsAll reports whether all functions that refs are compile, as compiles
// says: a call of a method that several classes have goes on in the interpreter
// where that of the object does not. One that only raises does not count, as
// the method of a base class whose subclasses all have their own.
func callsAll(refs []*funcRef, compiles func(c *candidate) bool) bool {
	some := len(refs) == 0
	for _, ref := range refs {
		switch {
		case ref == nil || ref.cand == nil:
			return false
		case compiles(ref.cand):
			some = true
		case returns(ref.cand.code):
			return false
		}
	}
	return some
}

// returns reports whether the code can return without an exception that it
// handles.
func returns(code *bytecode.Code) bool {
	seen, work := make([]bool, len(code.Instrs)), []int{0}
	for len(work) > 0 {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		if seen[pc] {
			continue
		}
		seen[pc] = true
		if code.Instrs[pc].Op == bytecode.OpReturn {
			return true
		}
		work = append(work, flowOf(code, pc)...)
	}
	return false
}

// mixedForm is the typed form of a function that has generic instructions.
type mixedForm struct {
	res *result
	// folded is the code of the form, nil for that of the interpreter.
	folded *foldedCode
	// generic is the number of the instructions that the interpreter's code
	// does, or from which on the interpreter does all, and why says why the
	// function has no other form.
	generic int
	why     Verdict
}

// acceptMixed accepts functions that are rejected for some of their
// instructions, or for what they call, where their code is expected to be
// faster than the interpreter; all is for every one that has such code.
func acceptMixed(units []*pickUnit, all bool) {
	var work []*candidate
	mixed := map[*candidate]*mixedForm{}
	for _, unit := range units {
		for _, c := range unit.cands {
			if c.def.node != nil && c.refused == nil && c.def.verdict.Reason != "" && len(c.code.Instrs) <= maxLoopInstrs {
				mixed[c] = nil
				work = append(work, c)
			}
		}
	}
	list := slices.Clone(work)
	// Each is taken to compile until it is seen that it does not: then those
	// whose analysis asked for it (callers) are looked at again. That is more
	// than those whose code calls it: a call that is taken not to return can
	// make the code around it one that only raises, which has no calls.
	callers := map[*candidate][]*candidate{}
	var caller *candidate // the one that is analyzed
	compiles := func(c *candidate) bool {
		if _, ok := mixed[c]; ok {
			if !slices.Contains(callers[c], caller) {
				callers[c] = append(callers[c], caller)
			}
			return true
		}
		return c.def.node != nil && c.refused == nil && c.def.verdict.Reason == ""
	}
	for len(work) > 0 {
		c := work[0]
		work = work[1:]
		if _, ok := mixed[c]; !ok {
			continue
		}
		caller = c
		form := c.analyzeMixed(compiles, all)
		if form == nil {
			delete(mixed, c)
			work = append(work, callers[c]...)
			continue
		}
		// The states of the instructions are most of what the analysis of a
		// large program holds: here none are kept.
		form.res = nil
		mixed[c] = form
	}
	for _, c := range list {
		if mixed[c] != nil {
			caller = c
			form, v := c.analyzeMixed(compiles, all), c.def.verdict // as the last time
			form.why = *v
			c.res, c.mixed = form.res, form
			v.Reason, v.Message = "", ""
		}
	}
}

// analyzeMixed returns the form of c with generic instructions, or nil where it
// has none, or none that is worth it.
func (c *candidate) analyzeMixed(compiles func(c *candidate) bool, all bool) *mixedForm {
	s := &mixedScope{compiles: compiles}
	var a *analysis
	var res *result
	folded := c.folded
	for again := true; again; {
		plain := s.plainSuper
		a = newAnalysisOf(c.unit.mi, c, folded)
		a.mixed = s
		a.quiet = true
		if folded != nil {
			if bad, _ := a.badFolds(); len(bad) > 0 {
				// The interpreter's code does them here.
				folded = folded.without(bad)
				a.release()
				continue
			}
		} else {
			a.run()
		}
		res = a.check()
		if again = s.plainSuper != plain; again {
			a.release()
		}
	}
	defer a.release()
	if res.err != nil {
		return nil
	}
	form, rare := &mixedForm{res: res, folded: folded}, a.rareInstrs()
	for pc := range res.instrs {
		ti := res.instrs[pc]
		if !ti.Reachable {
			continue
		}
		if ti.rule == nil && (ti.info.Class == opGeneric || ti.info.Class == opLeave && !rare[pc]) {
			form.generic++
		}
	}
	if form.generic > 0 && !all {
		if f := (&Function{Code: a.co, folded: folded, Instrs: res.instrs, mod: c.unit.mi}); f.gain(rare, f.ownLoops()) < leastGain {
			return nil
		}
	}
	return form
}

// ownLoops returns the headers of the loops of f that are worth Go of their own:
// the interpreter enters that in a function that does not compile.
func (f *Function) ownLoops() map[int]bool {
	own := map[int]bool{}
	for h, back := range f.loopsBack() {
		if f.folded.inPlace(h) {
			continue
		}
		of := *f
		l := &Loop{Func: &of, Header: h, Back: back}
		of.loop = l
		own[h] = l.saves() >= leastSaved
	}
	return own
}

// loopsBack returns the jumps back to the header of each loop.
func (f *Function) loopsBack() map[int][]int {
	back := map[int][]int{}
	for pc, in := range f.Code.Instrs {
		if in.Op == bytecode.OpJumpBackward {
			back[int(in.A)] = append(back[int(in.A)], pc)
		}
	}
	return back
}

// rareInstrs returns the instructions from which the code comes to an exception
// only.
func (a *analysis) rareInstrs() []bool {
	normal, _ := a.normalPath()
	rare := make([]bool, len(a.co.Instrs))
	for pc := range rare {
		rare[pc] = !normal[a.graph.at[pc]]
	}
	return rare
}

// What the compiled code of a function gains on the interpreter in one run of
// an instruction, or loses (negative), in half nanoseconds, as measured on an M4
// Max with functions of a few instructions; cost.go has the calls of Python code. A move, a constant and a name are
// nothing in both, and a new container costs both the same.
const (
	gainEntry    = -15 // the call of the function
	gainTyped    = 4   // arithmetic, a comparison, an item, an attribute, a jump back
	gainUnknown  = 2   // one of these with a test of an operand of which nothing is known
	gainJump     = 2   // a conditional jump
	gainAny      = 1   // an operation on what can be any object (rules_any.go)
	gainCall     = 12  // a call of a compiled function
	gainBuiltin  = 8   // a call of a builtin or of a method of a builtin type
	gainQuick    = 0   // one that aotrt does without the frame (quickMixed)
	gainItem     = 50  // a turn of a generator expression in place: the generator goes on and comes back
	gainGeneric  = -3  // an instruction that the interpreter's code does
	gainStep     = -4  // the step of an iterator of anything: the interpreter has ways of its own for those of enumerate, zip and dicts
	gainAnyCall  = -6  // a call in it
	gainMethod   = -6  // the load of a method in it
	gainLeave    = -80 // the interpreter goes on
	leastGain    = 10  // below which the code is not worth its size
	maxLoopTurns = 1000
)

// gain returns what one call of the function gains on the interpreter. Each loop
// is taken to have loopTurns turns, but one where it has Go of its own, by its
// header in own, which has that without the Go of the function too. The
// instructions in rare do not count.
func (f *Function) gain(rare []bool, own map[int]bool) float64 {
	sum := float64(gainEntry)
	for pc, times := range f.times(rare, own) {
		if times > 0 { // reachable, too
			gain, ti := gainQuick, f.Instrs[pc]
			if in := f.Code.Instrs[pc]; in.Op == bytecode.OpJumpBackward && f.folded.inPlace(pc) {
				gain = gainItem
			} else if in.Op == bytecode.OpForIter || !f.quickMixed(pc) {
				gain = ti.gain(in)
				if ti.info.Class == opGeneric && ti.rule == nil {
					gain = cmp.Or(f.knownCost(pc), gain)
				}
			}
			sum += float64(gain) * times
		}
	}
	return sum
}

// times returns how often one call of the function runs each instruction, as
// far as that can be guessed: a condition goes each way in half of the cases,
// but none that leads to an exception only, and out of a loop once.
func (f *Function) times(rare []bool, own map[int]bool) []float64 {
	type loop struct {
		body  []bool
		turns float64
	}
	loops := map[int]loop{}
	for h, back := range f.loopsBack() {
		body, _ := loopBody(f.Code, h, back)
		l := loop{body, loopTurns}
		if own[h] {
			l.turns = 1
		}
		loops[h] = l
	}
	times := make([]float64, len(f.Instrs))
	times[0] = 1
	order, place := f.folded.order(len(f.Instrs)), make([]int, len(f.Instrs))
	for i, pc := range order {
		place[pc] = i
	}
	for _, pc := range order {
		if l, ok := loops[pc]; ok {
			times[pc] = min(times[pc]*l.turns, maxLoopTurns)
		}
		if times[pc] == 0 || !f.Instrs[pc].Reachable {
			continue
		}
		var stays []int
		for _, s := range f.successors(pc) {
			if place[s] <= place[pc] || rare[s] {
				continue
			}
			leaves, turns := false, 1.0
			for _, l := range loops {
				if l.body[pc] && !l.body[s] {
					leaves, turns = true, turns*l.turns
				}
			}
			if leaves {
				times[s] += times[pc] / turns
			} else {
				stays = append(stays, s)
			}
		}
		for _, s := range stays {
			times[s] += times[pc] / float64(len(stays))
		}
	}
	for pc := range times {
		if rare[pc] || !f.Instrs[pc].Reachable {
			times[pc] = 0
		}
	}
	return times
}

// gain returns what the instruction ti, which is in in the code, gains.
func (ti *Instr) gain(in bytecode.Instr) int {
	switch {
	case ti.info.Class == opLeave:
		return gainLeave
	case ti.info.Class == opGeneric && ti.rule == nil:
		switch in.Op {
		case bytecode.OpForIter:
			return gainStep
		case bytecode.OpCall, bytecode.OpCallKw, bytecode.OpCallEx:
			return gainAnyCall
		case bytecode.OpLoadMethod:
			return gainMethod
		}
		return gainGeneric
	case ti.info.Call != nil:
		switch ti.info.Call.Kind {
		case CallBuiltin, CallMath, CallTypeMethod:
			return gainBuiltin
		}
		return gainCall
	case in.Op == bytecode.OpLoadMethod && len(ti.info.Writes) == 0:
		return gainLeave // of None
	case in.Op == bytecode.OpLoadMethod && ti.info.Writes[0].Type.Kind == KindMethod:
		return 0 // the call has it
	case ti.ofAny():
		return gainAny
	case slices.Contains(ti.info.Stops, StopOperand):
		return gainUnknown
	}
	switch in.Op {
	case bytecode.OpNop, bytecode.OpMove, bytecode.OpLoadConst, bytecode.OpLoadInt, bytecode.OpLoadNone, bytecode.OpLoadCommonConstant, bytecode.OpLoadNull,
		bytecode.OpLoadGlobal, bytecode.OpCheckFast, bytecode.OpJump, bytecode.OpReturn,
		bytecode.OpBuildTuple, bytecode.OpBuildList, bytecode.OpBuildSet, bytecode.OpBuildMap, bytecode.OpBuildString, bytecode.OpBuildSlice, bytecode.OpMakeFunction:
		return 0
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		return gainJump
	}
	return gainTyped
}

// ofAny reports whether the instruction works on a value of which nothing is
// known, nor expected (rules_any.go).
func (ti *Instr) ofAny() bool {
	if _, ok := ti.info.Data.(*expected); ok || ti.rule == nil {
		return false
	}
	for i := range anyRules {
		if ti.rule == &anyRules[i] {
			return true
		}
	}
	return false
}

// explain says in the verdict of c, which is accepted, what the interpreter's
// code does in it. It comes last, as a verdict with a reason is a rejection
// before.
func (c *candidate) explain() {
	if v := c.def.verdict; c.mixed != nil && c.mixed.generic > 0 {
		v.Interpreted = c.mixed.generic
		v.Reason, v.Message, v.At = c.mixed.why.Reason, c.mixed.why.Message, c.mixed.why.At
	}
}

// quickMixed reports whether the generic instruction pc of a function first
// tries the part of it that runs no Python code, without the frame: a call of
// isinstance or id (quickCall), and the start and the steps of an iteration.
func (f *Function) quickMixed(pc int) bool {
	in, ti := f.Code.Instrs[pc], f.Instrs[pc]
	if f.loop != nil || ti.info.Class != opGeneric || ti.rule != nil {
		return false
	}
	boxes := func(r int32) bool {
		k := ti.In[r].Type.Kind
		return k != KindNever && (layouts[k].box != "" || k.isStatic())
	}
	switch in.Op {
	case bytecode.OpGetIter, bytecode.OpForIter:
		return boxes(in.B)
	case bytecode.OpCall:
		for i := range in.C {
			if !boxes(in.B + 2 + i) {
				return false
			}
		}
		return ti.In[in.B+1].Type.Kind == KindNull && quickCall(ti.In[in.B].Type, in.C) != ""
	}
	return false
}

// quickCall returns the function of aotrt that makes the call of callee with n
// arguments where no Python code can run in it, or "".
func quickCall(callee Type, n int32) string {
	switch {
	case callee.Kind != KindBuiltin:
	case callee.Name == "isinstance" && n == 2:
		return "IsInstanceOf"
	case callee.Name == "id" && n == 1:
		return "ID"
	}
	return ""
}

// emitMixed writes the generic instruction pc of a function. Where a quick form
// does not do it, the code goes on at u<pc> with the whole instruction, and
// comes back at v<pc>.
func (fg *funcGen) emitMixed(pc int) error {
	if !fg.fn.quickMixed(pc) {
		return fg.emitWholeMixed(pc)
	}
	in, info := fg.co.Instrs[pc], &fg.fn.Instrs[pc].info
	value := func(r int32) string {
		if k := fg.kind(pc, int(r)); k.isStatic() {
			return fg.object(pc, int(r), k)
		}
		return fg.box(pc, int(r))
	}
	if in.Op == bytecode.OpForIter {
		x, step := fg.scratch("xv"), fg.scratch("state")
		fg.line("%s, %s = aotrt.QuickNext(ts, %s)\nif %s != aotrt.IterItem {\nif %s != aotrt.IterEnd {\ngoto u%d\n}\n%s\n}", x, step, value(in.B), step, step, pc, fg.goTo(pc, int(in.C)))
		fg.assign(int(in.A), info.Next[0].Type.Kind, x)
	} else {
		w := info.Writes[0]
		x, ok := fg.scratch(resultScratch(w.Type.Kind)), fg.scratch("ok")
		call := "IterOfAny(ts, " + value(in.B)
		if in.Op == bytecode.OpCall {
			call = quickCall(fg.slot(pc, int(in.B)).Type, in.C) + "(ts"
			for i := range in.C {
				call += ", " + value(in.B+2+i)
			}
		}
		fg.line("%s, %s = aotrt.%s)\nif !%s {\ngoto u%d\n}", x, ok, call, ok, pc)
		if int(w.Reg) < fg.nloc || containsReg(fg.fn.Instrs[pc+1].Live, w.Reg) {
			fg.assign(int(w.Reg), w.Type.Kind, x)
		}
	}
	fg.line("v%d:", pc)
	body := fg.body
	fg.body = bytes.Buffer{}
	err := fg.emitWholeMixed(pc)
	fg.body, body = body, fg.body
	fmt.Fprintf(&fg.tail, "u%d:\n%sgoto v%d\n", pc, body.Bytes(), pc)
	return err
}

// emitWholeMixed writes the instruction pc of a function in its generic form. The
// frame gets the locals, which the Python code that runs can see, and what the
// instruction reads. The other temporaries are written where the frame goes on
// in the interpreter, as at a call (callCompiled).
func (fg *funcGen) emitWholeMixed(pc int) error {
	in, info := fg.co.Instrs[pc], &fg.fn.Instrs[pc].info
	fg.writeLocals(&fg.body, pc, fg.dirty[pc])
	switch in.Op {
	case bytecode.OpForIter:
		it := fg.objectAt(pc, int(in.B))
		x, failed := fg.scratch("xv"), fg.scratch("ok")
		fg.line("aotrt.SetPC(f, %d)", pc)
		fg.line("%s, %s = aotrt.IterNext(ts, f, %d, %s)", x, failed, pc, it)
		fg.line("if %s {\n%s\n}", failed, fg.raised(pc))
		fg.line("if %s.IsNULL() {", x)
		fg.afterMixed(pc, int(in.C), "e", nil)
		fg.line("%s\n}", fg.goTo(pc, int(in.C)))
		fg.line("aotrt.SetValue(f, %d, %s)", in.A, x)
		fg.afterMixed(pc, pc+1, "g", info.Next)
		return fg.takeMixed(pc, info.Next)
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		v := fg.objectAt(pc, int(in.A))
		fg.line("aotrt.SetPC(f, %d)", pc)
		cond := fg.genericTest(pc, v, fg.raised(pc))
		if int(in.B) == pc+1 {
			fg.afterMixed(pc, pc+1, "g", nil)
			return nil
		}
		fg.line("if %s {", cond)
		fg.afterMixed(pc, int(in.B), "e", nil)
		fg.line("%s\n}", fg.goTo(pc, int(in.B)))
		fg.afterMixed(pc, pc+1, "g", nil)
		return nil
	}
	if target, _ := bytecode.ControlFlow(&in); target >= 0 {
		return fmt.Errorf("no generic form of %s", in.Op)
	}
	reads, _ := bytecode.RegEffects(fg.co, in)
	for i, r := range reads {
		if int(r) >= fg.nloc && !slices.Contains(reads[:i], r) {
			fg.setTemp(&fg.body, pc, int(r))
		}
	}
	fg.line("aotrt.SetPC(f, %d)", pc)
	fg.line("if !aotrt.Exec(ts, f, %d) {\n%s\n}", pc, fg.raised(pc))
	fg.afterMixed(pc, pc+1, "g", info.Writes)
	return fg.takeMixed(pc, info.Writes)
}

// genericTest writes what the conditional jump pc in its generic form does with
// the object v, and returns the Go condition that it jumps. The test for None
// runs no code and raises nothing; raised is what the code does when the test
// of the truth raises.
func (fg *funcGen) genericTest(pc int, v, raised string) string {
	switch fg.co.Instrs[pc].Op {
	case bytecode.OpJumpIfNone:
		return fmt.Sprintf("aotrt.IsNone(%s)", v)
	case bytecode.OpJumpIfNotNone:
		return fmt.Sprintf("!aotrt.IsNone(%s)", v)
	}
	truth := fg.use("truth", "int")
	fg.line("%s = aotrt.Truth(ts, f, %d, %s)", truth, pc, v)
	fg.line("if %s < 0 {\n%s\n}", truth, raised)
	if fg.co.Instrs[pc].Op == bytecode.OpJumpIfTrue {
		return truth + " != 0"
	}
	return truth + " == 0"
}

// objectAt returns the Go of the object in register r before the generic
// instruction pc.
func (fg *funcGen) objectAt(pc, r int) string {
	if layouts[fg.kind(pc, r)].box != "" {
		return fg.box(pc, r)
	}
	fg.setTemp(&fg.body, pc, r)
	return fmt.Sprintf("aotrt.Local(f, %d)", r)
}

// afterMixed writes what follows the generic instruction pc, which wrote the
// registers written of the frame, on its way to the instruction next. Where the
// compiled code cannot go on, the interpreter does, with next.
func (fg *funcGen) afterMixed(pc, next int, label string, written []regType) {
	stop := fmt.Sprintf("%s%d", label, pc)
	writes := make([]int, len(written))
	for i, w := range written {
		writes[i] = int(w.Reg)
	}
	fg.body.WriteString(fg.ranPython())
	if next == pc+1 {
		fg.reload(pc, writes, stop)
	} else if reload := fg.reloadLocals(pc, writes, stop); reload != "" {
		// In the block of a jump, into which no other code can go.
		fg.line("if aotrt.HasFrameObject(f) {\n%s}", reload)
	}
	fg.line("if aotrt.NoEntry(ts) {\n%s\n}", fg.gotoStop(StopCallBreaker, pc, stop))
	var live bytes.Buffer
	for _, r := range fg.fn.Instrs[next].Live {
		if !slices.Contains(writes, int(r)) {
			fg.setRegAfter(&live, pc, int(r))
		}
	}
	fmt.Fprintf(&fg.tail, "%s:\n%sreturn %s\n", stop, live.String(), fg.afterAt(pc, next))
}

// takeMixed writes the code that takes the results of the generic instruction
// pc, of the types ws, out of the frame.
func (fg *funcGen) takeMixed(pc int, ws []regType) error {
	stop := func() string { return fg.gotoStop(StopCallResult, pc, fmt.Sprintf("g%d", pc)) }
	for _, w := range ws {
		r, k := int(w.Reg), w.Type.Kind
		if r >= fg.nloc && !containsReg(fg.fn.Instrs[pc+1].Live, int32(r)) {
			continue
		}
		value := fmt.Sprintf("aotrt.Local(f, %d)", r)
		switch lay := &layouts[k]; {
		case k == KindNever: // deleted
			if fg.flags[r] {
				fg.line("%s = false", fg.declare(fg.flagName(r), "bool"))
			}
		case k == KindNone:
			fg.line("if !aotrt.IsNone(%s) {\n%s\n}", value, stop())
			fg.assign(r, k, "")
		case lay.as != "":
			x := fg.scratch(resultScratch(k))
			fg.line("%s, %s = aotrt.%s(%s)\nif !ok {\n%s\n}", x, fg.scratch("ok"), lay.as, value, stop())
			fg.assign(r, k, x)
		case len(lay.vars) == 1 && lay.vars[0].typ == "aotrt.Value":
			fg.assign(r, k, value)
		default:
			return fmt.Errorf("a generic %s gives %s", fg.co.Instrs[pc].Op, w.Type)
		}
	}
	return nil
}
