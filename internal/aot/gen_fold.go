package aot

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file writes what the instructions of the generator expressions in place
// (fold.go, infer_fold.go) do beside their operations: the sum, or the least or
// the greatest of the items, and the way back to the interpreter.

// foldTurns is the number of turns that the loops of a generator expression go
// on while there is pending work. A stop in it has the interpreter begin again,
// so that all but the last of a long one would be done for nothing: one that
// ends soon does so first, as a builtin would.
const foldTurns = 1 << 16

// emitFoldEnter writes the way into the code of the generator expression. Code
// with a frame checks its closure first, as before the call of a frameless
// function: all names of the generator expression are in it.
func emitFoldEnter(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if info.NoJump {
		return fmt.Errorf("a generator expression in place that is another one")
	}
	if !fg.inPlace(pc) {
		v := fg.foldOf(pc)
		fg.stopIf(StopFold, fmt.Sprintf("aotrt.FoldWatched(&%s) && !aotrt.FoldEnter(ts, &%s)", v, v), pc)
	}
	if fg.framed() {
		fg.checkNames(pc, StopGlobal)
	}
	if !fg.inPlace(pc) {
		fg.foldRoom(pc)
	}
	return emitJump(fg, pc, in, info)
}

// foldRoom writes the test, before the generator expression that is called at
// the instruction pc, that the recursions have room for it: for the frames of
// the generators that run inside one another, and that of a function that it
// calls. The interpreter counts the recursion of C code for them as well, no
// more than for an operator (aotrt.MayOperate).
func (fg *funcGen) foldRoom(pc int) {
	_, outer := fg.fn.folded.roleOf(pc)
	frames, calls := 0, false
	for _, s := range fg.fn.folded.sites {
		if s != outer && fg.fn.folded.outermost(s.start) != outer {
			continue
		}
		frames = max(frames, s.level())
		for q := s.start; q < s.end; q++ {
			ti := fg.fn.Instrs[q]
			calls = calls || ti.Reachable && ti.Call != nil && len(ti.Call.Callees()) != 0
		}
	}
	room := "room"
	if fg.framed() && !calls {
		room = "aotrt.Room(ts)"
	}
	full := fmt.Sprintf("%s < %d", room, frames)
	if calls {
		full = fmt.Sprintf("room < %d || !aotrt.MayOperate(ts, room)", frames+1)
	}
	fg.stopIf(StopCallRoom, full, pc)
}

// foldOf returns the variable of the aotrt.Fold of the generator expression in
// place that is called at the instruction pc.
func (fg *funcGen) foldOf(pc int) string {
	v, ok := fg.foldVars[pc]
	if !ok {
		v = "aotF_" + strconv.Itoa(fg.g.folds)
		fg.g.folds++
		if fg.foldVars == nil {
			fg.foldVars = map[int]string{}
		}
		fg.foldVars[pc] = v
	}
	return v
}

// writeFolds declares the variables of the aotrt.Folds.
func (g *generator) writeFolds() {
	if g.folds == 0 {
		return
	}
	fmt.Fprintf(&g.decls, "// The generator expressions in place.\nvar aotF_0")
	for i := range g.folds {
		if i > 0 {
			fmt.Fprintf(&g.decls, ", aotF_%d", i)
		}
		fmt.Fprintf(&g.inits, "\taotrt.RegisterFold(&aotF_%d)\n", i)
	}
	g.decls.WriteString(" aotrt.Fold\n\n")
}

// foldVar returns the variable part of the place whose register for the last
// item is r: more, whether there was an item, or lo, the error of the sum of
// floats.
func (fg *funcGen) foldVar(r int32, part, typ string) string {
	return fg.use(fmt.Sprintf("fold%d%s", r, part), typ)
}

func emitFoldReset(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	_, s := fg.fn.folded.roleOf(pc)
	last := fg.fn.Instrs[s.start+s.last-1]
	if !last.Reachable {
		return fmt.Errorf("a generator expression in place that does not end")
	}
	k := last.In[s.item].Type.Kind
	if k == KindNever {
		return nil // no item comes: emitFoldResult
	}
	fg.assign(int(s.item), k, "0")
	if s.use != foldSum || k == KindFloat {
		fg.line("%s = false", fg.foldVar(s.item, "more", "bool"))
	}
	if s.use == foldSum && k == KindFloat {
		fg.line("%s = 0", fg.foldVar(s.item, "lo", "float64"))
	}
	return nil
}

func emitFoldStep(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	_, s := fg.fn.folded.roleOf(pc)
	k := info.Writes[0].Type.Kind
	last, item := fg.regVar(int(in.A), k), ""
	if k == KindInt {
		item = fg.intOf(pc, int(in.B))
	} else {
		item = fg.data(pc, int(in.B))
	}
	switch {
	case s.use == foldSum && k == KindInt:
		fg.addInts(pc, bytecode.OpAdd, last, item, anyInt, fg.rangeOf(pc, int(in.B)))
		fg.assign(int(in.A), k, fg.scratch("xi"))
	case s.use == foldSum:
		// cs_add of the interpreter's sum. It starts with the first item, and
		// not with 0, to which this one adds it: the sum is the same.
		lo, sum := fg.foldVar(s.item, "lo", "float64"), fg.temp("float64")
		fg.line("%s = %s + %s", sum, last, item)
		fg.line("if aotrt.Abs(%s) >= aotrt.Abs(%s) {\n%s += (%s - %s) + %s\n} else {\n%s += (%s - %s) + %s\n}", last, item, lo, last, sum, item, lo, item, sum, last)
		fg.assign(int(in.A), k, sum)
		fg.line("%s = true", fg.foldVar(s.item, "more", "bool"))
	default:
		more, than := fg.foldVar(s.item, "more", "bool"), ">"
		if s.use == foldMin {
			than = "<"
		}
		fg.line("if !%s || %s %s %s {\n%s, %s = %s, true\n}", more, item, than, last, last, more, item)
	}
	return nil
}

func emitFoldResult(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if info.NoNext {
		return fmt.Errorf("a generator expression in place without items")
	}
	_, s := fg.fn.folded.roleOf(pc)
	if s.use == foldSorted {
		fg.assign(int(in.A), KindList, fg.get(StopContainer, pc, "aotrt.SortedItems(ts, %s)", fg.data(pc, int(in.B))))
		return nil
	}
	k := info.Writes[0].Type.Kind
	if fg.slot(pc, int(in.B)).Type.Kind == KindNever {
		fg.assign(int(in.A), k, "0")
		return nil
	}
	x := fg.regVar(int(in.B), k)
	if s.use != foldSum || k == KindFloat {
		fg.stopIf(StopFold, "!"+fg.foldVar(s.item, "more", "bool"), pc)
	}
	if s.use == foldSum && k == KindFloat {
		sum := fg.temp("float64")
		fg.line("%s = aotrt.FloatSum(%s, %s)", sum, x, fg.foldVar(s.item, "lo", "float64"))
		fg.stopIf(StopFold, sum+" != "+sum, pc)
		x = sum
	}
	fg.assign(int(in.A), k, x)
	return nil
}

func emitFoldBack(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.forcedStop(StopLoopPending, pc)
	turns := fg.use("turns", "int")
	fg.line("if aotrt.Breaker(ts) {\n%s++\nif %s > %d && aotrt.Urgent(ts) {\n%s = 0\n%s\n}\n}", turns, turns, foldTurns, turns, fg.jumpToStop(StopLoopPending, pc))
	fg.line("%s", fg.goTo(pc, int(in.A)))
	return nil
}

func emitLoadPlain(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	B := int(in.B)
	if info.NoNext {
		fg.stopNow(StopUnbound, pc)
		return nil
	}
	if fg.slot(pc, B).Binding == MaybeSet {
		fg.stopIf(StopUnbound, "!"+fg.use(fg.flagName(B), "bool"), pc)
	}
	fg.move(pc, int(in.A), B)
	return nil
}

func emitListToTuple(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.assign(int(in.A), KindTuple, fg.get(StopContainer, pc, "aotrt.TupleFrom(ts, %s)", fg.data(pc, int(in.B))))
	return nil
}

// inPlace reports whether the instruction pc is one of a generator expression
// that stands in place of its call.
func (fg *funcGen) inPlace(pc int) bool { return fg.fn.folded.inPlace(pc) }

// jumpToStop returns the jump to the stop block of a stop of kind before the
// instruction q: that of the call of the generator function where q is in a
// generator expression in place, after the stop there is counted.
func (fg *funcGen) jumpToStop(kind StopKind, q int) string {
	if fg.inlined != nil {
		fg.inlined.stops = true
		fg.inlined.late = fg.inlined.late || fg.inlined.done[fg.inlined.at]
		return "goto " + inlineStopped
	}
	home, label := fg.fn.folded.home(q), "s"
	if home == q {
		home = fg.stopsAt(q)
		fg.stops[home] = true
		count := ""
		if home != q && fg.g.opts.Counters {
			count = fmt.Sprintf("aotCountEarlier(%d, %d, %d)\n", fg.gf.index, q, home)
		}
		return count + fg.gotoStop(kind, q, label+strconv.Itoa(home))
	}
	fg.stops[home] = true
	if home != q {
		label = "r"
		if !fg.restarts[home] {
			if fg.restarts == nil {
				fg.restarts = map[int]bool{}
			}
			fg.restarts[home] = true
			fmt.Fprintf(&fg.tail, "r%d:\naotrt.FoldStopped(ts, &%s)\ngoto s%d\n", home, fg.foldOf(home), home)
		}
	}
	return fg.gotoStop(kind, q, label+strconv.Itoa(home))
}

// callInPlace writes the call of the frameless function callee in a generator
// expression in place. Where the callee stops, the interpreter does all of it
// again: its records are of no use.
func (fg *funcGen) callInPlace(pc, A int, callee calledFunc, args []string) {
	x := fg.fastCall(callee, fmt.Sprintf("room-%d", 1+fg.fn.folded.site[pc].level()), args)
	at := callee.at("c", pc)
	fmt.Fprintf(&fg.tail, "%s:\naotrt.Drop(ts)\n%s\n", at, fg.jumpToStop(StopCallLeft, pc))
	if callee.result() == KindNever {
		fg.line("goto %s", at)
		return
	}
	fg.line("if st != aotrt.Returned {\ngoto %s\n}", at)
	fg.assignResult(pc, A, callee.result(), x)
}

// madeValue writes the object made, a new one, to the register r of the record.
// It is made before: nothing else is called while a record is written.
func (fg *funcGen) madeValue(w *bytes.Buffer, r int, made string) {
	fmt.Fprintf(&fg.made, "made%d := %s\n", r, made)
	fmt.Fprintf(w, "rec.Value(%d, made%d)\n", r, r)
}

// newCell writes to the record the cell of the local r, which the code keeps in
// a register (foldedCode.plain), with what it holds before the instruction q.
func (fg *funcGen) newCell(w *bytes.Buffer, q, r int) {
	fmt.Fprintf(w, "rec.Cell(%d, %s)\n", r, fg.makeCell(q, r))
}

// makeCell writes the making of a cell with what the register r holds before the
// instruction q, for the code of a stop, and returns its variable.
func (fg *funcGen) makeCell(q, r int) string {
	s, c := fg.slot(q, r), madeCell(r)
	switch s.Binding {
	case Set:
		fmt.Fprintf(&fg.made, "%s := aotrt.NewCell(%s)\n", c, fg.boxAs(r, s.Type.Kind))
	case MaybeSet:
		fmt.Fprintf(&fg.made, "%s := aotrt.NewCell(aotrt.Value{})\nif %s {\naotrt.CellSet(%s, %s)\n}\n", c, fg.use(fg.flagName(r), "bool"), c, fg.boxAs(r, s.Type.Kind))
	default:
		fmt.Fprintf(&fg.made, "%s := aotrt.NewCell(aotrt.Value{})\n", c)
	}
	return c
}

// madeCell is the variable of the cell of the register r in the code of a stop.
func madeCell(r int) string { return fmt.Sprintf("cell%d", r) }

// boxAs is box for a register that holds a value of kind k, one of data.
func (fg *funcGen) boxAs(r int, k Kind) string {
	if len(layouts[k].vars) == 0 {
		return layouts[k].box
	}
	return fmt.Sprintf(layouts[k].box, fg.regVar(r, k))
}

// genexp returns the Go of the function of a generator expression in place, of
// the type t, which only the interpreter needs: the code that stops makes it,
// with the cells that the frame has.
func (fg *funcGen) genexp(t Type) string {
	at, err := strconv.Atoi(t.Name)
	if err != nil {
		panic(fmt.Sprintf("aot: a generator expression made at %q", t.Name))
	}
	_, s := fg.fn.folded.roleOf(at)
	args := []string{"ts", fg.runs(), fg.constant(int(s.konst))}
	for _, c := range s.cells {
		if fg.fn.folded.inCell(int(c)) {
			args = append(args, madeCell(int(c)))
		} else {
			args = append(args, fg.cell(int(c)))
		}
	}
	return "aotrt.Genexp(" + strings.Join(args, ", ") + ")"
}

// CalledInPlace returns the functions that the generator expressions in place in
// the functions of a program call, and those that these call. None of them has a
// frame, with GenOptions.Framed either.
func CalledInPlace(program ...*Report) map[*Function]bool {
	out := map[*Function]bool{}
	var work []*Function
	call := func(f *Function, is func(pc int) bool) {
		for pc, ti := range f.Instrs {
			if !ti.Reachable || ti.Call == nil || !is(pc) {
				continue
			}
			for _, c := range ti.Call.Callees() {
				if !out[c] {
					out[c] = true
					work = append(work, c)
				}
			}
		}
	}
	for _, r := range program {
		for _, f := range r.Accepted() {
			call(f, f.folded.inPlace)
		}
	}
	for len(work) > 0 {
		f := work[0]
		work = work[1:]
		call(f, func(int) bool { return true })
	}
	return out
}
