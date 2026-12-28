package aot

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file writes what is special to the Go of a loop (loop.go):
//
//	func aotLoop_<id>_<header>(ts *aotrt.Thread, f *aotrt.Frame) int
//
// aotrt/loop.go says what it does for the interpreter, and gen.go how the Go
// of the instructions between the entry and the leaves is written, which is that of
// a function with a frame. The differences:
//
//   - The frame has all registers at the entry. The Go takes those that the
//     loop reads, and tests their types. It writes a register only where it
//     has another value than the frame (dirty), so that it need not know the
//     others.
//   - A register has a variable for each kind that it holds in the loop. Where
//     paths meet on which it holds different kinds, its value is boxed.
//   - The iterators that are there at the entry are objects that other code
//     can have too. The Go writes their fields back into them, also where the
//     loop is over, and looks whether they are the same after other code ran.
//   - The variables of the module are written to their places in the globals
//     (aotrt.NameRef), and looked at again after other code ran.

// loopGen is what the generator knows of the loop that it writes.
type loopGen struct {
	*Loop
	// iters are the registers with an iterator that is there at the entry.
	iters map[int]Type
	// held says, for each instruction, which registers have their values in
	// variables on every path to it. A register that has not, and that is
	// dirty, has a flag.
	held [][]bool
	// uses is what nameUses says, without the variables that a function which
	// the Go calls stores.
	uses [][]bool
}

// looksUp reports whether the variable in register r has to be looked up again
// when other code has run in the instruction pc.
func (l *loopGen) looksUp(r, pc int) bool {
	uses := l.uses[r-l.firstName]
	return l.usedAfter(uses, pc) || uses[pc]
}

// loopName is the name of the Go function of the loop.
func (gf *genFunc) loopName() string { return "aotLoop_" + gf.id }

// refName is the variable of the place of the name in register r.
func (l *loopGen) refName(r int) string { return "n" + strconv.Itoa(r-l.firstName) }

// nameOfReg returns the variable of the module whose register r is.
func (l *loopGen) nameOfReg(r int) nameReg { return l.names[r-l.firstName] }

func (l *loopGen) isName(r int) bool { return r >= l.firstName }

// loopRegName is the stem of the variables of register r in the Go of a loop.
func (fg *funcGen) loopRegName(r int) string {
	switch l := fg.loop; {
	case r < fg.nloc:
		return fg.localName(r)
	case l.isName(r):
		name := "g" + strconv.Itoa(r-l.firstName)
		if py := fg.co.Names[l.nameOfReg(r).index]; isGoIdent(py) {
			name += "_" + py
		}
		return name + "_"
	}
	return "t" + strconv.Itoa(r)
}

// loopVar is the variable of the kind k with the suffix part of register r.
func (fg *funcGen) loopVar(r int, k Kind, part string) string {
	name := fg.loopRegName(r)
	if r < fg.nloc {
		name += "_"
	}
	if part == "" {
		if vars := layouts[k].vars; len(vars) == 1 {
			part = vars[0].suffix
		} else {
			part = "v"
		}
	}
	return name + part
}

// target is the variable of register r of the kind k where it is given a value.
func (fg *funcGen) target(r int, k Kind) string { return fg.declare(fg.regName(r, k), goType(k)) }

// analyzeLoop is analyze for a loop: the reachability, the labels, which
// registers are dirty and which are held.
func (fg *funcGen) analyzeLoop() error {
	fn, l := fg.fn, fg.loop
	n := len(fg.co.Instrs)
	fg.succs = make([][]int, n)
	fg.reach = make([]bool, n)
	fg.dirty = make([][]bool, n)
	fg.flags = make([]bool, fg.nreg)
	l.held = make([][]bool, n)
	l.iters = map[int]Type{}
	l.uses = l.nameUses()
	for _, ti := range fn.Instrs {
		if ti.Reachable && fg.g.callsFast(ti.Call) {
			_, stored := fg.namesOf(ti.Call)
			for i := range l.uses {
				if stored[l.firstName+i] {
					l.uses[i] = nil
				}
			}
		}
	}
	entry := make([]bool, fg.nreg)
	for _, h := range l.hold {
		entry[h.reg] = true
		if h.typ.Kind.isIter() {
			l.iters[h.reg] = h.typ
		}
	}
	h := l.Header
	fg.reach[h], fg.dirty[h], l.held[h] = true, make([]bool, fg.nreg), entry
	fg.labels[h] = true
	for work := []int{h}; len(work) > 0; {
		pc := work[len(work)-1]
		work = work[:len(work)-1]
		fg.succs[pc] = fn.successors(pc)
		// The generic form of a test has its goto also where both ways lead to
		// the next instruction.
		target, _ := bytecode.ControlFlow(&fg.co.Instrs[pc])
		same := target == pc+1 && fn.Instrs[pc].info.Class == opGeneric && fn.Instrs[pc].rule == nil
		for _, s := range fg.succs[pc] {
			if s != pc+1 || fg.isJump(pc) || same {
				fg.labels[s] = true
			}
			dirty, held := fg.loopAfter(pc, s)
			changed := !fg.reach[s]
			if changed {
				fg.reach[s], fg.dirty[s], l.held[s] = true, dirty, held
			} else {
				for r := range dirty {
					if dirty[r] && !fg.dirty[s][r] {
						fg.dirty[s][r], changed = true, true
					}
					if !held[r] && l.held[s][r] {
						l.held[s][r], changed = false, true
					}
				}
			}
			if changed {
				work = append(work, s)
			}
		}
		if in := fg.co.Instrs[pc]; in.Op == bytecode.OpForIter && int(in.C) == pc+1 {
			return fmt.Errorf("instruction %d: a ForIter whose loop ends at the next instruction", pc)
		}
	}
	for pc := range fg.reach {
		for r := range fg.flags {
			fg.flags[r] = fg.flags[r] || fg.reach[pc] && fg.dirty[pc][r] && !l.held[pc][r] && !l.temporary(r)
		}
	}
	return nil
}

// loopAfter returns the dirty and the held registers after the instruction pc
// on its way to s.
func (fg *funcGen) loopAfter(pc, s int) (dirty, held []bool) {
	in, info := fg.co.Instrs[pc], &fg.fn.Instrs[pc].info
	quick := fg.fn.quick(pc)
	whole := info.Class == opGeneric && !quick // the frame has all before it, and its results
	dirty, held = slices.Clone(fg.dirty[pc]), slices.Clone(fg.loop.held[pc])
	call := fg.fn.Instrs[pc].Call
	fast := fg.g.callsFast(call)
	if fast {
		used, _ := fg.namesOf(call)
		for r, ok := range used {
			dirty[r] = dirty[r] && !ok
		}
	}
	if info.Flushes && !quick && !fast {
		// The frame has the locals, the names and the iterators, and before a
		// generic instruction everything.
		for r := range dirty {
			if _, iter := fg.loop.iters[r]; iter || whole || !fg.loop.temporary(r) {
				dirty[r] = false
			}
		}
	}
	lists := [][]regType{info.Writes}
	if s == pc+1 {
		lists = append(lists, info.Next)
	}
	if target, _ := bytecode.ControlFlow(&in); s == target {
		lists = append(lists, info.Taken)
	}
	for _, ws := range lists {
		for _, w := range ws {
			dirty[w.Reg], held[w.Reg] = !whole, true
		}
	}
	if in.Op == bytecode.OpForIter && info.Class != opGeneric { // the step changes the iterator
		dirty[in.B] = true
	}
	return dirty, held
}

// loopState writes the code that writes to the frame the registers whose
// values differ from it, before the instruction q or, where the code has just
// done the instruction pc, on the way from it to q; pc is -1 for the first.
// Of the temporaries it writes those of temps.
func (fg *funcGen) loopState(w *bytes.Buffer, pc, q int, temps []int32) {
	l := fg.loop
	dirty, held := fg.dirty[q], l.held[q]
	slot := func(r int) Slot { return *fg.fn.Instrs[q].In[r] }
	if pc >= 0 {
		dirty, held = fg.loopAfter(pc, q)
		slot = func(r int) Slot { return fg.fn.slotAfter(pc, q, r) }
	}
	fg.loopWrite(w, dirty, held, slot, temps)
}

// loopWrite writes the registers dirty to the frame, but of the temporaries
// only temps and the iterators of the entry.
func (fg *funcGen) loopWrite(w *bytes.Buffer, dirty, held []bool, slot func(r int) Slot, temps []int32) {
	l := fg.loop
	for r := range fg.nreg {
		if _, iter := l.iters[r]; !dirty[r] || !iter && l.temporary(r) && !containsReg(temps, int32(r)) {
			continue
		}
		t := slot(r).Type
		if t.Kind == KindNever {
			continue
		}
		if held[r] {
			fg.setLoopReg(w, r, t)
			continue
		}
		fmt.Fprintf(w, "if %s {\n", fg.use(fg.loopFlag(r), "bool"))
		fg.setLoopReg(w, r, t)
		w.WriteString("}\n")
	}
}

// loopFlag is the variable that says that the Go has given register r a value.
func (fg *funcGen) loopFlag(r int) string { return fg.loopRegName(r) + "ok" }

// setLoopReg writes the code that writes register r of type t to the frame, a
// name to its place, and the fields of an iterator into it.
func (fg *funcGen) setLoopReg(w *bytes.Buffer, r int, t Type) {
	l := fg.loop
	lay := &layouts[t.Kind]
	if _, iter := l.iters[r]; iter {
		fg.setIterFields(w, r, t.Kind)
		return
	}
	if l.isName(r) {
		fmt.Fprintf(w, "*%s = %s\n", fg.use(l.refName(r), "*aotrt.Value"), fg.boxed(r, t))
		return
	}
	args := []string{strconv.Itoa(r)}
	for _, v := range lay.vars {
		args = append(args, fg.partVar(r, t.Kind, v.suffix))
	}
	if t.Kind.isIter() {
		// One object for the iterator, however often the frame gets it.
		it := fg.use(fg.loopVar(r, t.Kind, "it"), "aotrt.Value")
		fmt.Fprintf(w, "if %s.IsNULL() {\n%s, %s)\n%s = aotrt.Local(f, %d)\n} else {\n", it, lay.set, strings.Join(args, ", "), it, r)
		fg.setIterFields(w, r, t.Kind)
		w.WriteString("}\n")
		return
	}
	if t.Kind == KindMethod {
		args = append(args, fg.typeMethod(t))
	}
	fmt.Fprintf(w, "%s, %s)\n", lay.set, strings.Join(args, ", "))
}

// setIterFields writes the code that writes what the Go holds of the iterator
// of the kind k in register r into its object.
func (fg *funcGen) setIterFields(w *bytes.Buffer, r int, k Kind) {
	it := fg.use(fg.loopVar(r, k, "it"), "aotrt.Value")
	if k == KindRangeIter {
		fmt.Fprintf(w, "aotrt.SetRangeIterFields(%s, %s, %s)\n", it, fg.partVar(r, k, "nx"), fg.partVar(r, k, "ln"))
	} else {
		fmt.Fprintf(w, "aotrt.Set%sIterIndex(%s, %s)\n", seqName(k), it, fg.partVar(r, k, "ix"))
	}
}

// boxed returns the Go of the Value of register r, which holds a value of the
// type t in one variable or none.
func (fg *funcGen) boxed(r int, t Type) string {
	l := &layouts[t.Kind]
	switch {
	case t.Kind == KindMethod:
		return fg.typeMethod(t)
	case len(l.vars) == 0:
		return l.box
	}
	return fmt.Sprintf(l.box, fg.regVar(r, t.Kind))
}

// goodNames are the registers of the names that the loop uses.
func (l *loopGen) goodNames() []int {
	var out []int
	for i, name := range l.names {
		if name.index >= 0 {
			out = append(out, l.firstName+i)
		}
	}
	return out
}

// leaveGlobals writes the leave before a typed instruction that takes the dict
// of the globals, which has older values of the names than the Go.
func (fg *funcGen) leaveGlobals(pc int) {
	for _, v := range fg.globalsIn(pc) {
		fg.stopIf(StopGlobal, fmt.Sprintf("aotrt.IsGlobals(f, %s)", v), pc)
	}
}

// globalsIn returns the variables of the Go that have to be tested before the
// instruction pc of a loop that holds names: they could be the dict of the
// globals, or give its items.
func (fg *funcGen) globalsIn(pc int) []string {
	names := map[string]bool{}
	for _, r := range fg.loop.goodNames() {
		names[fg.co.Names[fg.loop.nameOfReg(r).index]] = true
	}
	if len(names) == 0 {
		return nil
	}
	var out []string
	for _, r := range dictsOf(fg.fn, pc, names) {
		k := fg.slot(pc, int(r)).Type.Kind
		switch lay := &layouts[k]; {
		case len(lay.vars) == 1:
			out = append(out, fg.regVar(int(r), k))
		case valueVar(k) != "":
			out = append(out, fg.use(fg.loopVar(int(r), k, valueVar(k)), "aotrt.Value"))
		}
	}
	return out
}

// valueVar returns the suffix of the first variable of a value of kind k that
// is a Value.
func valueVar(k Kind) string {
	for _, v := range layouts[k].vars {
		if v.typ == "aotrt.Value" {
			return v.suffix
		}
	}
	return ""
}

// givesGlobals reports whether a value of kind k can be the dict of the
// globals of a module, a view or an iterator of it, or the module. It is true
// for every kind that is not known to be something else.
func givesGlobals(k Kind) bool {
	switch k {
	case KindNever, KindInt, KindFloat, KindBool, KindNone, KindNull, KindStr, KindIntStr, KindBytes, KindByteArray, KindSlice,
		KindRange, KindRangeIter, KindList, KindTuple, KindSet, KindDeque, KindListIter, KindTupleIter, KindStrIter, KindBytesIter,
		KindFunc, KindMathModule, KindMathFunc, KindBuiltin, KindClass, KindInstance, KindMethod, KindBound, KindCell,
		KindPair, KindEnum, KindZip: // the last two are of lists and tuples
		return false
	case KindModule:
		return false // loopScope.adapt and varsOf know which module it is
	}
	return true
}

// keepsItems reports whether an instruction of operation op, other than in its
// generic form, neither reads nor stores the items of the dicts that it takes:
// it moves references, or does what it does with numbers and strs only.
func keepsItems(op bytecode.Op) bool {
	switch op {
	case bytecode.OpMove, bytecode.OpCheckFast, bytecode.OpDeleteFast, bytecode.OpMakeCell, bytecode.OpLoadDeref, bytecode.OpStoreDeref,
		bytecode.OpLoadName, bytecode.OpStoreName, bytecode.OpLoadGlobal, bytecode.OpStoreGlobal,
		bytecode.OpIs, bytecode.OpIsNot, bytecode.OpNot, bytecode.OpToBool, bytecode.OpNegative, bytecode.OpPositive, bytecode.OpInvert,
		bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe,
		bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone,
		bytecode.OpBuildTuple, bytecode.OpBuildList, bytecode.OpBuildMap, bytecode.OpListAppend, bytecode.OpMapAdd,
		bytecode.OpReturn, bytecode.OpRaise:
		return true
	case bytecode.OpOr, bytecode.OpInplaceOr:
		return false // of two dicts
	}
	return op >= bytecode.OpAdd && op <= bytecode.OpInplaceMatrixMultiply
}

// ofAttr returns the index of the name and the register of the object of an
// instruction for an attribute.
func ofAttr(in bytecode.Instr) (name, obj int32, ok bool) {
	switch in.Op {
	case bytecode.OpLoadAttr, bytecode.OpLoadMethod, bytecode.OpImportFrom:
		return in.C, in.B, true
	case bytecode.OpStoreAttr, bytecode.OpDeleteAttr:
		return in.B, in.A, true
	}
	return 0, 0, false
}

// dictsOf returns the registers that the instruction pc of f, typed or quick,
// takes the items of a dict from or stores them in, where they have one that
// can be the dict of the globals. An attribute counts when its name is one of
// names: the object can be the module. The arguments of a call of compiled
// functions are not among them (varsOf).
func dictsOf(f *Function, pc int, names map[string]bool) []int32 {
	in, ti := f.Code.Instrs[pc], f.Instrs[pc]
	if keepsItems(in.Op) || len(ti.Call.Callees()) > 0 {
		return nil
	}
	reads, _ := bytecode.RegEffects(f.Code, in)
	if name, obj, ok := ofAttr(in); ok {
		if reads = []int32{obj}; !names[f.Code.Names[name]] {
			return nil
		}
	}
	var out []int32
	for _, r := range reads {
		if r >= 0 && !slices.Contains(out, r) && givesGlobals(ti.In[r].Type.Kind) {
			out = append(out, r)
		}
	}
	return out
}

// sameNames returns the code that finds the places of the names again after
// other code ran, and goes to the block stop where one has another value than
// the Go wrote, or an iterator has gone on. It assigns no variable of a value,
// as pendingWork says. held are the registers that have values in variables, and
// slot is what they have.
func (fg *funcGen) sameNames(pc int, held []bool, slot func(r int) Slot, stop string) string {
	return fg.sameNamesBut(nil, pc, held, slot, stop)
}

// sameNamesBut is sameNames without a test of the values of the names stored,
// which the Go takes again.
func (fg *funcGen) sameNamesBut(stored []bool, pc int, held []bool, slot func(r int) Slot, stop string) string {
	l := fg.loop
	var w bytes.Buffer
	for _, r := range l.goodNames() {
		if !l.looksUp(r, pc) {
			continue
		}
		n := fg.use(l.refName(r), "*aotrt.Value")
		cond := n + " == nil"
		if t := slot(r).Type; t.Kind != KindNever && (held[r] || fg.flags[r]) && (stored == nil || !stored[r]) {
			differs := fmt.Sprintf("!aotrt.Is(*%s, %s)", n, fg.boxed(r, t))
			if !held[r] {
				differs = fg.use(fg.loopFlag(r), "bool") + " && " + differs
			}
			cond += " || " + differs
		}
		fmt.Fprintf(&w, "if %s = aotrt.NameRef(ts, f, %d); %s {\ngoto %s\n}\n", n, l.nameOfReg(r).pc, cond, stop)
	}
	for _, r := range l.iterRegs() {
		k := l.iters[r].Kind
		it := fg.use(fg.loopVar(r, k, "it"), "aotrt.Value")
		if k == KindRangeIter {
			fmt.Fprintf(&w, "if !aotrt.RangeIterIs(%s, %s, %s) {\ngoto %s\n}\n", it, fg.partVar(r, k, "nx"), fg.partVar(r, k, "ln"), stop)
		} else {
			fmt.Fprintf(&w, "if !aotrt.%sIterIs(%s, %s) {\ngoto %s\n}\n", seqName(k), it, fg.partVar(r, k, "ix"), stop)
		}
	}
	return w.String()
}

// namesAfter writes the check of a closure whose Go is refused, which can move
// the names of the globals, and the code that finds their places again, and
// returns the Go condition that it was refused.
func (fg *funcGen) namesAfter(refused string) string {
	if fg.loop == nil || len(fg.loop.goodNames()) == 0 {
		return refused
	}
	fg.line("%s = %s", fg.scratch("ok"), refused)
	for _, r := range fg.loop.goodNames() {
		if fg.loop.uses[r-fg.loop.firstName] != nil {
			continue // its place is for the look that finds it only
		}
		fg.line("%s = aotrt.NameRef(ts, f, %d)", fg.use(fg.loop.refName(r), "*aotrt.Value"), fg.loop.nameOfReg(r).pc)
	}
	return "ok"
}

func (l *loopGen) iterRegs() []int {
	var out []int
	for r := range l.iters {
		out = append(out, r)
	}
	slices.Sort(out)
	return out
}

// loopWay returns the code of the way from the instruction pc to s: the values
// that s has in another variable are boxed.
func (fg *funcGen) loopWay(pc, s int) string {
	var w bytes.Buffer
	for r := range fg.nreg {
		from, to := fg.fn.slotAfter(pc, s, r), fg.slot(s, r)
		if move, _ := fg.loop.convert(s, r, from, to); move {
			fmt.Fprintf(&w, "%s = %s\n", fg.target(r, to.Type.Kind), fg.boxed(r, from.Type))
		}
	}
	return w.String()
}

// loopMoves writes what comes between the instruction pc and the next one: the
// moves, and for a new iterator that the frame has no object for it.
func (fg *funcGen) loopMoves(pc int) {
	for _, w := range fg.fn.Instrs[pc].info.Writes {
		if w.Type.Kind.isIter() {
			fg.line("%s = aotrt.Value{}", fg.use(fg.loopVar(int(w.Reg), w.Type.Kind, "it"), "aotrt.Value"))
		}
	}
	if slices.Contains(fg.succs[pc], pc+1) {
		if moves := fg.moves(pc, pc+1); moves != "" {
			fg.line("%s", moves)
		}
	}
}

// leaves returns the statement of a loop that goes on in the interpreter at the
// instruction at, whose state the frame has.
func (fg *funcGen) leaves(count string, pc, at int) string {
	if count != "" && fg.g.opts.Counters {
		return fmt.Sprintf("%s(%d, %d, %d)", count, fg.gf.index, pc, at)
	}
	return strconv.Itoa(at)
}

// emitLeave writes the return before the instruction pc, for which the loop has
// no Go: one outside it, or one that the interpreter does.
func (fg *funcGen) emitLeave(pc int) {
	fg.loopState(&fg.body, -1, pc, fg.fn.Instrs[pc].Live)
	count := ""
	if fg.insideLoop(pc) {
		count = "aotLoopStop"
	}
	fg.line("return %s", fg.leaves(count, pc, pc))
}

// insideLoop reports whether pc is an instruction of the loop.
func (fg *funcGen) insideLoop(pc int) bool {
	inside, _ := loopBody(fg.co, fg.loop.Header, fg.loop.Back)
	return inside[pc]
}

// loopEntry writes the start of the loop: what it takes out of the frame and
// out of the globals, with the tests of the types, before which nothing has
// happened.
func (fg *funcGen) loopEntry(w *bytes.Buffer) {
	l := fg.loop
	refused := "aotrt.LoopRefused"
	if wide := fg.gf.wide; wide != nil {
		refused = wide.loopName() + "(ts, f)"
	}
	refuse := func(cond string) { fmt.Fprintf(w, "if %s {\nreturn %s\n}\n", cond, refused) }
	if l.module {
		refuse("!aotrt.IsModuleFrame(f)")
	}
	for _, r := range l.goodNames() {
		n := fg.use(l.refName(r), "*aotrt.Value")
		fmt.Fprintf(w, "%s = aotrt.NameRef(ts, f, %d)\n", n, l.nameOfReg(r).pc)
		refuse(n + " == nil")
	}
	ok := func() string { return fg.scratch("ok") }
	for _, h := range l.hold {
		r, k := h.reg, h.typ.Kind
		src := fmt.Sprintf("aotrt.Local(f, %d)", r)
		if l.isName(r) {
			src = "*" + l.refName(r)
		}
		switch {
		case k == KindNone:
			refuse("!aotrt.IsNone(" + src + ")")
		case k == KindRangeIter:
			it := fg.use(fg.loopVar(r, k, "it"), "aotrt.Value")
			fmt.Fprintf(w, "%s = %s\n%s, %s, %s, %s = aotrt.RangeIterFields(%s)\n", it, src,
				fg.partVar(r, k, "nx"), fg.partVar(r, k, "sp"), fg.partVar(r, k, "ln"), ok(), it)
			refuse("!ok")
		case k.isIter():
			it := fg.use(fg.loopVar(r, k, "it"), "aotrt.Value")
			fmt.Fprintf(w, "%s = %s\n%s, %s, %s = aotrt.%sIterFields(%s)\n", it, src,
				fg.partVar(r, k, "sq"), fg.partVar(r, k, "ix"), ok(), seqName(k), it)
			refuse("!ok")
		case k == KindIter:
			it := fg.regVar(r, k)
			fmt.Fprintf(w, "%s = %s\n", it, src)
			refuse(fmt.Sprintf("!aotrt.IterIs(%s, aotrt.%s)", it, entryIters[h.typ.Name]))
		case k.IsAny():
			x := fg.regVar(r, k)
			fmt.Fprintf(w, "%s = %s\n", x, src)
			refuse(x + ".IsNULL()")
		default:
			fmt.Fprintf(w, "%s, %s = aotrt.%s(%s)\n", fg.target(r, k), ok(), layouts[k].as, src)
			refuse("!ok")
		}
	}
	w.WriteString(fg.provideOr(l.Header, nil, func(_ StopKind, cond string) { fg.line("if %s {\nreturn %s\n}", cond, refused) }))
}

// assembleLoop writes the Go function of the loop.
func (fg *funcGen) assembleLoop() {
	gf, l := fg.gf, fg.loop
	if fg.names {
		fg.g.addClosure(gf)
	}
	w := &fg.out
	fmt.Fprintf(w, "// The loop at line %d of %s.%s (%s), from the instruction %d on:\n//\n", l.Line, gf.mod.Name, gf.fn.QualName, gf.mod.Path, l.Header)
	for pc, in := range fg.co.Instrs {
		if !fg.reach[pc] {
			continue
		}
		mark := ""
		if fg.fn.Instrs[pc].info.Class == opLeave {
			mark = " (not compiled)"
		}
		fmt.Fprintf(w, "//\t%3d %s A=%d B=%d C=%d%s\n", pc, in.Op, in.A, in.B, in.C, mark)
	}
	fmt.Fprintf(w, "func %s(ts *aotrt.Thread, f *aotrt.Frame) int {\n", gf.loopName())
	fg.loopEntry(&fg.head)
	if fg.g.opts.Counters {
		fmt.Fprintf(&fg.head, "aotCountEnter(%d)\n", gf.index)
	}
	if !slices.Contains(fg.reach[:l.Header], true) {
		// The code starts at the header.
	} else {
		fmt.Fprintf(&fg.head, "goto L%d\n", l.Header)
	}
	fg.writeCode(w)
	w.Write(fg.exits.Bytes())
}

// loopPending writes the state before the pending work at the instruction pc,
// where the instruction state comes next and the temporaries live are live, and
// returns the code that looks whether the work changed what the Go holds.
func (fg *funcGen) loopPending(w *bytes.Buffer, pc, state int, live []int32, stop string) string {
	held, slot, before := fg.loop.held[pc], func(r int) Slot { return fg.slot(pc, r) }, -1
	if state != pc {
		// The instruction is done, and what follows has not its values yet.
		_, held = fg.loopAfter(pc, state)
		slot, before = func(r int) Slot { return fg.fn.slotAfter(pc, state, r) }, pc
	}
	fg.loopState(w, before, state, live)
	return fg.sameNames(pc, held, slot, stop)
}

// addLoops makes a genFunc for each loop of the modules, and one for each code
// object that has loops and is no function of the program.
func (g *generator) addLoops(mods []GenModule) error {
	for mi := range mods {
		m := &mods[mi]
		codes := map[FuncKey]*genFunc{}
		for _, gf := range g.funcs {
			if gf.mod == m {
				codes[FuncKey{gf.fn.QualName, gf.fn.FirstLineNo}] = gf
			}
		}
		for _, l := range m.Report.Loops {
			if !l.Worth && !g.opts.AllLoops {
				continue
			}
			code := codes[l.Key]
			if code == nil {
				hash, ok := m.Hashes[l.Key]
				if !ok {
					return fmt.Errorf("aot: no hash of %s.%s (line %d)", m.Name, l.Key.QualName, l.Key.FirstLineNo)
				}
				code = &genFunc{mod: m, fn: l.Func, hash: hash,
					id: fmt.Sprintf("%s_S%s_L%d", identStem(m.Name), identStem(l.Key.QualName), l.Key.FirstLineNo)}
				codes[l.Key] = code
				g.codes = append(g.codes, code)
			}
			gf := &genFunc{mod: m, fn: l.Func, id: fmt.Sprintf("%s_%d", code.id, l.Header), index: len(g.funcs) + len(g.loops), hash: code.hash, loop: l, code: code}
			gf.statics = g.staticsOf(gf)
			code.loops = append(code.loops, gf)
			g.loops = append(g.loops, gf)
			if l.Wide != nil {
				w := &genFunc{mod: m, fn: l.Wide.Func, id: gf.id + "_wide", index: len(g.funcs) + len(g.loops), hash: code.hash, loop: l.Wide, code: code, wideOf: gf}
				w.statics = g.staticsOf(w)
				gf.wide = w
				g.loops = append(g.loops, w)
			}
		}
	}
	return nil
}

// dropLoop takes the loop gf out of the generated code.
func (g *generator) dropLoop(gf *genFunc) {
	if gf.wideOf != nil {
		gf.wideOf.wide = nil
		return
	}
	gf.wide = nil
	code := gf.code
	code.loops = slices.DeleteFunc(code.loops, func(l *genFunc) bool { return l == gf })
	if len(code.loops) == 0 {
		g.codes = slices.DeleteFunc(g.codes, func(c *genFunc) bool { return c == code })
	}
}

// loopsOf returns the field of the aotrt.Func of gf with its loops.
func (g *generator) loopsOf(gf *genFunc) string {
	if len(gf.loops) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\t\tLoops: []aotrt.Loop{\n")
	for _, l := range gf.loops {
		back := make([]string, len(l.loop.Back))
		for i, pc := range l.loop.Back {
			back[i] = strconv.Itoa(pc)
		}
		fmt.Fprintf(&b, "\t\t\t{Header: %d, Back: []int{%s}, Enter: %s},\n", l.loop.Header, strings.Join(back, ", "), l.loopName())
	}
	b.WriteString("\t\t},\n")
	return b.String()
}

// registerCodes writes the registrations of the code objects that have only
// loops.
func (g *generator) registerCodes(b *bytes.Buffer) {
	for _, gf := range g.codes {
		hash := make([]string, len(gf.hash))
		for i, c := range gf.hash {
			hash[i] = fmt.Sprintf("0x%02x", c)
		}
		fmt.Fprintf(b, "\t%s = aotrt.Func{\n\t\tPath: %s,\n\t\tQualname: %s,\n\t\tFirstlineno: %d,\n\t\tHash: [32]byte{%s},\n%s\t}\n", gf.funcVar(),
			strconv.Quote(gf.mod.Path), strconv.Quote(gf.fn.QualName), gf.fn.FirstLineNo, strings.Join(hash, ", "), g.loopsOf(gf))
		fmt.Fprintf(b, "\taotrt.Register(&%s)\n", gf.funcVar())
	}
}

// countName is the name of gf in aotCountNames.
func (gf *genFunc) countName() string {
	name := gf.mod.Name + "." + gf.fn.QualName
	if gf.loop != nil {
		name += fmt.Sprintf(" loop %d", gf.loop.Header)
		if gf.wideOf != nil {
			name += " wide"
		}
	}
	return name
}

// loopCounters are the functions that count the leaves of the loops.
const loopCounters = `func aotLoopStop(i, pc, at int) int {
	if aotCounting {
		aotCounts[i][1].Add(1)
		aotStopsAt[i][pc].Add(1)
	}
	return at
}

func aotLoopAfter(i, pc, at int) int {
	if aotCounting {
		aotCounts[i][1].Add(1)
		aotAftersAt[i][pc].Add(1)
	}
	return at
}

func aotLoopUnwind(i int, f *aotrt.Frame, pc int) int {
	if aotCounting {
		aotCounts[i][2].Add(1)
	}
	return aotrt.Raised(f, pc)
}

`

// loopLiveAfter is liveAfter for a loop: what the frame has already is not
// written, nor the iterators that were there at the entry, which other code
// can have moved.
func (fg *funcGen) loopLiveAfter(pc int) string {
	var w bytes.Buffer
	for _, r := range fg.fn.Instrs[pc].LiveAfter {
		if _, iter := fg.loop.iters[int(r)]; !iter && fg.loop.temporary(int(r)) && fg.dirty[pc][r] {
			fg.setLoopReg(&w, int(r), fg.slot(pc, int(r)).Type)
		}
	}
	return w.String()
}

// loopSame is the code after the call of the frameless function at pc that
// stopped: where the frame, a name or an iterator is not as the Go left it, the
// loop goes on in the interpreter after it (the block stop).
// The names stored are taken again where it comes back.
func (fg *funcGen) loopSame(pc int, stored []bool, stop string) string {
	return fmt.Sprintf("if !aotrt.GoOn(ts, f) {\n%s\n}\n%s", fg.gotoStop(StopCallLocals, pc, stop),
		fg.sameNamesBut(stored, pc, fg.loop.held[pc], func(r int) Slot { return fg.slot(pc, r) }, stop))
}

// takeName writes the code that takes the value of the name in register r
// again, after the instruction pc; where it is of another type, it does
// changed.
func (fg *funcGen) takeName(pc, r int, changed string) {
	if !fg.takesNames(pc) {
		panic(fmt.Sprintf("aot: the names are taken again at %d", pc)) // the ranges of the ints would be wrong
	}
	l := fg.loop
	n := fg.use(l.refName(r), "*aotrt.Value")
	t := fg.slot(pc, r).Type
	if t.Kind == KindNever || !l.held[pc][r] && !fg.flags[r] {
		return
	}
	if !l.held[pc][r] {
		fg.line("if %s {", fg.use(fg.loopFlag(r), "bool"))
	}
	switch {
	case t.Kind == KindNone:
		fg.line("if !aotrt.IsNone(*%s) {\n%s\n}", n, changed)
	case t.Kind.IsAny():
		fg.line("%s = *%s", fg.target(r, t.Kind), n)
	default:
		fg.line("if %s, %s = aotrt.%s(*%s); !ok {\n%s\n}", fg.target(r, t.Kind), fg.scratch("ok"), layouts[t.Kind].as, n, changed)
	}
	if !l.held[pc][r] {
		fg.line("}")
	}
}

// Frameless code reads and stores global variables in the dicts of their
// modules, and the loop has some of them in registers. So the loop writes those
// that the callee uses before the call, and takes those that it stores again
// after it.

// namesOf returns which registers of the loop have variables that the
// frameless functions of call read or store, and which they store. Variables
// of the same name in several modules are not told apart.
func (fg *funcGen) namesOf(call *Call) (used, stored []bool) {
	used, stored = make([]bool, fg.nreg), make([]bool, fg.nreg)
	names := fg.loop.goodNames()
	if len(names) == 0 {
		return used, stored
	}
	for _, f := range call.Callees() {
		u := fg.g.varsOf(f)
		for _, r := range names {
			store, ok := u[fg.co.Names[fg.loop.nameOfReg(r).index]]
			used[r], stored[r] = used[r] || ok || u[anyName], stored[r] || store || u[anyName]
		}
	}
	return used, stored
}

// anyName stands for all names in what varsOf returns.
const anyName = ""

// varsOf returns the names of the global variables that f and the functions
// that it calls use, each with whether they store it.
func (g *generator) varsOf(f *Function) map[string]bool {
	if vars, ok := g.vars[f]; ok {
		return vars
	}
	vars := map[string]bool{}
	seen := map[*Function]bool{f: true}
	for work := []*Function{f}; len(work) > 0; {
		fn := work[len(work)-1]
		work = work[:len(work)-1]
		for pc := range fn.Instrs {
			ti := fn.Instrs[pc]
			if !ti.Reachable {
				continue
			}
			switch in := fn.Code.Instrs[pc]; {
			case in.Op == bytecode.OpStoreGlobal:
				vars[fn.Code.Names[in.B]] = true
			case in.Op == bytecode.OpLoadGlobal:
				vars[fn.Code.Names[in.B]] = vars[fn.Code.Names[in.B]]
			case ti.info.Class == opGeneric && ti.rule == nil:
				vars[anyName] = true // it can run any Python code
			default:
				if name, obj, ok := ofAttr(in); ok {
					if k := ti.In[obj].Type.Kind; k == KindModule || givesGlobals(k) {
						name := fn.Code.Names[name]
						vars[name] = vars[name] || in.Op == bytecode.OpStoreAttr || in.Op == bytecode.OpDeleteAttr
					}
				}
			}
			if len(dictsOf(fn, pc, nil)) > 0 {
				vars[anyName] = true // it could be the dict of the variables
			}
			for _, callee := range ti.Call.Callees() {
				if !seen[callee] {
					seen[callee] = true
					work = append(work, callee)
				}
			}
		}
	}
	if g.vars == nil {
		g.vars = map[*Function]map[string]bool{}
	}
	g.vars[f] = vars
	return vars
}

// without returns the registers of a that are not in b, and those that are in
// both.
func without(a, b []bool) (rest, both []bool) {
	rest, both = make([]bool, len(a)), make([]bool, len(a))
	for r, ok := range a {
		rest[r], both[r] = ok && !b[r], ok && b[r]
	}
	return rest, both
}

// loopAgain writes the code after other code ran at the instruction pc, for
// which the frame was written: the values of the names and the iterators are
// taken again, but for those that no instruction reads before other code runs
// again. Where one is not of its type, or a local was written, the loop
// goes on in the interpreter after the instruction (the block stop).
func (fg *funcGen) loopAgain(pc int, stop string) {
	l := fg.loop
	fg.line("if !aotrt.GoOn(ts, f) {\n%s\n}", fg.gotoStop(StopCallLocals, pc, stop))
	changed := fg.gotoStop(StopCallLocals, pc, stop)
	for _, r := range l.goodNames() {
		if !l.usedAfter(l.uses[r-l.firstName], pc) {
			continue
		}
		n := fg.use(l.refName(r), "*aotrt.Value")
		fg.line("if %s = aotrt.NameRef(ts, f, %d); %s == nil {\n%s\n}", n, l.nameOfReg(r).pc, n, changed)
		fg.takeName(pc, r, changed)
	}
	for _, r := range l.iterRegs() {
		k := l.iters[r].Kind
		it := fg.use(fg.loopVar(r, k, "it"), "aotrt.Value")
		if k == KindRangeIter {
			fg.line("%s, _, %s, _ = aotrt.RangeIterFields(%s)", fg.partVar(r, k, "nx"), fg.partVar(r, k, "ln"), it)
		} else {
			fg.line("if %s, %s, %s = aotrt.%sIterFields(%s); !ok {\n%s\n}", fg.partVar(r, k, "sq"), fg.partVar(r, k, "ix"), fg.scratch("ok"), seqName(k), it, changed)
		}
	}
}
