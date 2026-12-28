package aot

import (
	"math"
	"math/bits"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file finds the ranges of the ints of a function: the least and the
// greatest value that each register can have before an instruction.
//
// An int of compiled code is an int64, and each operation tests that its result
// fits in one. Where the ranges of the operands say that it does, there is
// nothing to test, and one that is not negative makes many a test shorter: that
// of an index, a product, a remainder.
//
// The analysis goes through the typed form as the code is generated from it. It
// begins with the constants, the lengths and the items of a range. An operation
// gives the range of its result, a comparison narrows its operands on both ways
// that lead on, and where ways meet, the range has all that comes there. One that
// grows with each turn of a loop goes on to the next of a few limits (widen).
//
// All that the analysis says is about values that the variables of the generated
// code hold. Other code can write a local of a frame through a frame object: the
// code takes only the same int from there again (reloadLocal).

// intRange is the least and the greatest value of an int.
type intRange struct{ lo, hi int64 }

var (
	anyInt = intRange{math.MinInt64, math.MaxInt64}
	noInt  = intRange{math.MaxInt64, math.MinInt64} // of the items of an empty range
)

// maxLen is more than the length of any container: the items would not fit in
// the memory that a program can address.
const maxLen = 1 << 48

// exactInts are the ints that a float has exactly, all of them.
var exactInts = intRange{-1 << 53, 1 << 53}

func exactly(x int64) intRange { return intRange{x, x} }

// constant reports whether the range has only one int.
func (a intRange) constant() bool { return a.lo == a.hi }

func (a intRange) join(b intRange) intRange { return intRange{min(a.lo, b.lo), max(a.hi, b.hi)} }

// meet returns the range of the ints that are in both, whose lo is greater than
// its hi when there are none.
func (a intRange) meet(b intRange) intRange { return intRange{max(a.lo, b.lo), min(a.hi, b.hi)} }

// within reports whether all ints of a are in b.
func (a intRange) within(b intRange) bool { return a.lo >= b.lo && a.hi <= b.hi }

// spill says on which side the results of an operation can leave the int64s.
type spill struct{ low, high bool }

func (s spill) any() bool { return s.low || s.high }

// clip returns the int64 next to the sum of s and carry * 1<<64, and on which
// side the sum itself is.
func (s *spill) clip(x int64, side int) int64 {
	switch {
	case side < 0:
		s.low = true
		return math.MinInt64
	case side > 0:
		s.high = true
		return math.MaxInt64
	}
	return x
}

func (s *spill) add(a, b int64) int64 {
	x := a + b
	side := 0
	if a < 0 && b < 0 && x >= 0 {
		side = -1
	} else if a > 0 && b > 0 && x < 0 {
		side = 1
	}
	return s.clip(x, side)
}

func (s *spill) sub(a, b int64) int64 {
	x := a - b
	side := 0
	if a < 0 && b > 0 && x >= 0 {
		side = -1
	} else if a >= 0 && b < 0 && x < 0 {
		side = 1
	}
	return s.clip(x, side)
}

func (s *spill) mul(a, b int64) int64 {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	x := int64(lo)
	side := 0
	if int64(hi)-a>>63&b-b>>63&a != x>>63 {
		side = 1
		if (a < 0) != (b < 0) {
			side = -1
		}
	}
	return s.clip(x, side)
}

func (a intRange) plus(b intRange) (intRange, spill) {
	var s spill
	return intRange{s.add(a.lo, b.lo), s.add(a.hi, b.hi)}, s
}

func (a intRange) minus(b intRange) (intRange, spill) {
	var s spill
	return intRange{s.sub(a.lo, b.hi), s.sub(a.hi, b.lo)}, s
}

func (a intRange) times(b intRange) (intRange, spill) {
	var s spill
	xs := []int64{s.mul(a.lo, b.lo), s.mul(a.lo, b.hi), s.mul(a.hi, b.lo), s.mul(a.hi, b.hi)}
	return intRange{slices.Min(xs), slices.Max(xs)}, s
}

// shiftedLeft is the range of a << b, for a b that is not negative.
func (a intRange) shiftedLeft(b intRange) (intRange, spill) {
	if b.hi <= 62 {
		return a.times(intRange{1 << max(b.lo, 0), 1 << max(b.hi, 0)})
	}
	if a.lo >= 0 {
		return intRange{0, math.MaxInt64}, spill{high: true}
	}
	return anyInt, spill{true, true}
}

// shiftedRight is the range of a >> b, for a b that is not negative.
func (a intRange) shiftedRight(b intRange) intRange {
	least, most := uint64(max(b.lo, 0)), uint64(max(b.hi, 0))
	r := intRange{a.lo >> least, a.hi >> most}
	if a.lo >= 0 {
		r.lo = a.lo >> most
	}
	if a.hi >= 0 {
		r.hi = a.hi >> least
	}
	return r
}

// divided is the range of a // b.
func (a intRange) divided(b intRange) intRange {
	if b.lo <= 0 {
		return anyInt
	}
	floor := func(x, y int64) int64 {
		q := x / y
		if x%y < 0 {
			q--
		}
		return q
	}
	r := intRange{floor(a.lo, b.lo), floor(a.hi, b.hi)}
	if a.lo >= 0 {
		r.lo = a.lo / b.hi
	}
	if a.hi >= 0 {
		r.hi = a.hi / b.lo
	}
	return r
}

// remainder is the range of a % b.
func (a intRange) remainder(b intRange) intRange {
	switch {
	case b.lo > 0 && a.lo >= 0:
		if a.hi < b.lo {
			return a
		}
		return intRange{0, min(a.hi, b.hi-1)}
	case b.lo > 0:
		return intRange{0, b.hi - 1}
	case b.hi < 0:
		return intRange{b.lo + 1, 0}
	}
	return anyInt
}

// bitwise is the range of a & b, a | b or a ^ b.
func (a intRange) bitwise(op bytecode.Op, b intRange) intRange {
	if op == bytecode.OpAnd {
		switch {
		case a.lo >= 0 && b.lo >= 0:
			return intRange{0, min(a.hi, b.hi)}
		case a.lo >= 0:
			return intRange{0, a.hi}
		case b.lo >= 0:
			return intRange{0, b.hi}
		}
		return anyInt
	}
	if a.lo < 0 || b.lo < 0 {
		return anyInt
	}
	r := intRange{0, int64(uint64(1)<<bits.Len64(uint64(a.hi|b.hi)) - 1)}
	if op == bytecode.OpOr {
		r.lo = max(a.lo, b.lo)
	}
	return r
}

func (a intRange) negated() (intRange, spill) { return exactly(0).minus(a) }

// binary returns the range of the results of the operation op that are ints, and
// where they can be too wide.
func (a intRange) binary(op bytecode.Op, b intRange) (intRange, spill) {
	switch op {
	case bytecode.OpAdd:
		return a.plus(b)
	case bytecode.OpSubtract:
		return a.minus(b)
	case bytecode.OpMultiply:
		return a.times(b)
	case bytecode.OpFloorDivide:
		return a.divided(b), spill{}
	case bytecode.OpRemainder:
		return a.remainder(b), spill{}
	case bytecode.OpLshift:
		return a.shiftedLeft(b)
	case bytecode.OpRshift:
		return a.shiftedRight(b), spill{}
	case bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor:
		return a.bitwise(op, b), spill{}
	case bytecode.OpPower:
		if a.lo >= 0 {
			return intRange{0, math.MaxInt64}, spill{high: true}
		}
	}
	return anyInt, spill{true, true}
}

// tested returns the ranges of a and b where the comparison op of the two is
// true, and whether it can be.
func (a intRange) tested(op bytecode.Op, b intRange) (intRange, intRange, bool) {
	switch op {
	case bytecode.OpGt, bytecode.OpGe:
		b, a, ok := b.tested(compareOps[op].reflected, a)
		return a, b, ok
	case bytecode.OpLt:
		if b.hi == math.MinInt64 || a.lo == math.MaxInt64 {
			return a, b, false
		}
		a.hi, b.lo = min(a.hi, b.hi-1), max(b.lo, a.lo+1)
	case bytecode.OpLe:
		a.hi, b.lo = min(a.hi, b.hi), max(b.lo, a.lo)
	case bytecode.OpEq:
		a = a.meet(b)
		b = a
	case bytecode.OpNe:
		a, b = a.without(b), b.without(a)
	}
	return a, b, a.lo <= a.hi && b.lo <= b.hi
}

// without is the range of the ints of a that differ from the one that b has, if
// it is only one.
func (a intRange) without(b intRange) intRange {
	switch {
	case !b.constant():
	case a == b:
		return noInt
	case a.lo == b.lo:
		a.lo++
	case a.hi == b.lo:
		a.hi--
	}
	return a
}

// opposite is the comparison that is true where op is not.
var opposite = map[bytecode.Op]bytecode.Op{
	bytecode.OpLt: bytecode.OpGe, bytecode.OpGe: bytecode.OpLt, bytecode.OpGt: bytecode.OpLe, bytecode.OpLe: bytecode.OpGt,
	bytecode.OpEq: bytecode.OpNe, bytecode.OpNe: bytecode.OpEq,
}

// regRange is a register and the range of the int in it.
type regRange struct {
	reg int32
	intRange
}

// rangeOf returns the range of the int or the bool in register r, which the
// instruction pc reads.
func (fg *funcGen) rangeOf(pc, r int) intRange {
	if _, ok := fg.expects[r]; ok && pc == fg.expectsAt {
		return anyInt
	}
	if fg.kind(pc, r) == KindBool {
		return intRange{0, 1}
	}
	if pc < len(fg.ranges) {
		for _, x := range fg.ranges[pc] {
			if int(x.reg) == r {
				return x.intRange
			}
		}
	}
	return anyInt
}

// takesNames reports whether the code of the instruction pc of a loop can take
// other values for the variables of the module that the loop has in registers
// (takeName).
func (fg *funcGen) takesNames(pc int) bool {
	info := &fg.fn.Instrs[pc].info
	return info.Class != opTyped || info.Flushes || info.Call != nil
}

// checkRanges writes the tests that the ints that the instruction pc reads are
// in their ranges (GenOptions.ForceStops).
func (fg *funcGen) checkRanges(pc int) {
	if pc >= len(fg.ranges) {
		return
	}
	for _, x := range fg.ranges[pc] {
		if s := fg.slot(pc, int(x.reg)); s.Type.Kind == KindInt && s.Binding == Set {
			fg.line("aotInRange(%s, %d, %d)", fg.regVar(int(x.reg), KindInt), x.lo, x.hi)
		}
	}
}

// rangeFinder finds the ranges of the ints of a function or a loop.
type rangeFinder struct {
	fg     *funcGen
	limits []int64
	in     map[int][]intRange // before the first instruction of each block, by register
	joins  map[int]int
}

// intTest is a comparison of two ints whose result is in a register: the ranges
// that they had, and a register that has the value of each still, or -1.
type intTest struct {
	op       bytecode.Op
	b, c     int32
	onB, onC intRange
}

// rangeState is what is known at an instruction inside a block.
type rangeState struct {
	regs  []intRange
	same  []int32 // a register that has the same value, for all of these the same one
	tests map[int32]intTest
}

// findRanges finds the ranges of the ints that the instructions read.
func (fg *funcGen) findRanges() {
	n := len(fg.co.Instrs)
	start := 0
	if fg.loop != nil {
		start = fg.loop.Header
	}
	ints := false
	a := &rangeFinder{fg: fg, in: map[int][]intRange{}, joins: map[int]int{}}
	consts := map[int64]bool{}
	for pc, in := range fg.co.Instrs {
		if !fg.reach[pc] {
			continue
		}
		ints = ints || fg.fn.Instrs[pc].Result.Kind == KindInt
		if c, ok := loadedConst(fg.co, in); ok && c.Kind == bytecode.ConstInt && c.Big == nil && len(consts) < 32 {
			consts[c.Int] = true
		}
	}
	if !ints {
		return
	}
	a.limits = []int64{math.MinInt64, -1 << 62, -1 << 53, -1 << 47, -1 << 31, -1, 0, 1, 1 << 31, 1 << 47, 1 << 53, 1 << 62, math.MaxInt64 - 1, math.MaxInt64}
	for c := range consts {
		a.limits = append(a.limits, max(c, math.MinInt64+1)-1, c, min(c, math.MaxInt64-1)+1)
	}
	slices.Sort(a.limits)
	a.limits = slices.Compact(a.limits)

	first := slices.Repeat([]intRange{anyInt}, fg.nreg)
	a.in[start] = first
	for work := []int{start}; len(work) > 0; {
		slices.Sort(work)
		work = slices.Compact(work)
		pc := work[0]
		work = work[1:]
		a.walk(pc, func(s int, regs []intRange) {
			if a.widen(s, regs) {
				work = append(work, s)
			}
		}, nil)
	}
	// What the wide steps gave away comes back: the ranges that follow from those
	// that hold hold too.
	for i := range 4 {
		next := map[int][]intRange{start: first}
		for pc := range a.in {
			a.walk(pc, func(s int, regs []intRange) {
				if old := next[s]; old == nil {
					next[s] = slices.Clone(regs)
				} else {
					for r := range old {
						old[r] = old[r].join(regs[r])
					}
				}
			}, nil)
		}
		for pc, regs := range next {
			for r := range regs {
				if a.in[pc] == nil || !regs[r].within(a.in[pc][r]) {
					return // no fixed point: nothing is known
				}
			}
		}
		if i < 3 { // the last turn is for the test alone
			a.in = next
		}
	}
	fg.ranges = make([][]regRange, n)
	for pc := range a.in {
		a.walk(pc, func(int, []intRange) {}, func(pc int, regs []intRange) {
			reads, _ := bytecode.RegEffects(fg.co, fg.co.Instrs[pc])
			for _, r := range reads {
				if r >= 0 && int(r) < fg.nreg && regs[r] != anyInt {
					fg.ranges[pc] = append(fg.ranges[pc], regRange{r, regs[r]})
				}
			}
		})
	}
}

// widen joins regs with what is known before the instruction pc, where a block
// begins, and reports whether that is less then. A range that grows again and
// again goes to the next limit, and in the end to all ints.
func (a *rangeFinder) widen(pc int, regs []intRange) bool {
	old := a.in[pc]
	if old == nil {
		a.in[pc] = slices.Clone(regs)
		return true
	}
	a.joins[pc]++
	n, changed := a.joins[pc], false
	for r := range old {
		x := old[r].join(regs[r])
		if x == old[r] {
			continue
		}
		changed = true
		if n > 3 && x.lo < old[r].lo {
			i, found := slices.BinarySearch(a.limits, x.lo)
			if !found {
				i--
			}
			if x.lo = a.limits[i]; n > 20 {
				x.lo = math.MinInt64
			}
		}
		if n > 3 && x.hi > old[r].hi {
			i, _ := slices.BinarySearch(a.limits, x.hi)
			if x.hi = a.limits[i]; n > 20 {
				x.hi = math.MaxInt64
			}
		}
		old[r] = x
	}
	return changed
}

// walk goes through the block that begins at the instruction pc, and calls to
// with the ranges at the end of each way out of it, and look, if any, with those
// before each instruction.
func (a *rangeFinder) walk(pc int, to func(pc int, regs []intRange), look func(pc int, regs []intRange)) {
	fg := a.fg
	st := &rangeState{regs: slices.Clone(a.in[pc]), same: make([]int32, fg.nreg), tests: map[int32]intTest{}}
	for r := range st.same {
		st.same[r] = int32(r)
	}
	for {
		if look != nil {
			look(pc, st.regs)
		}
		target, _ := bytecode.ControlFlow(&fg.co.Instrs[pc])
		on := false
		for _, s := range fg.succs[pc] {
			if s == pc+1 && !fg.labels[s] {
				on = true
				continue
			}
			out := st
			if len(fg.succs[pc]) > 1 {
				out = st.clone()
			}
			if a.step(pc, out, s == target, target == pc+1) {
				to(s, out.regs)
			}
		}
		if !on || !a.step(pc, st, false, target == pc+1) {
			return
		}
		pc++
	}
}

func (st *rangeState) clone() *rangeState {
	out := &rangeState{regs: slices.Clone(st.regs), same: slices.Clone(st.same), tests: make(map[int32]intTest, len(st.tests))}
	for r, t := range st.tests {
		out.tests[r] = t
	}
	return out
}

// forget is what a write of register r does to what is known.
func (st *rangeState) forget(r int32) {
	st.regs[r] = anyInt
	// Another register stands for those that have the same value.
	other := int32(-1)
	for x, s := range st.same {
		if s == r && int32(x) != r {
			if other < 0 {
				other = int32(x)
			}
			st.same[x] = other
		}
	}
	st.same[r] = r
	delete(st.tests, r)
	for x, t := range st.tests {
		if t.b == r {
			t.b = other
		}
		if t.c == r {
			t.c = other
		}
		st.tests[x] = t
	}
}

// narrow says that the value of register r, if any, is in the range x too. It
// reports whether that can be.
func (st *rangeState) narrow(r int32, x intRange) bool {
	if r < 0 {
		return true
	}
	s := st.same[r]
	for y := range st.regs {
		if st.same[y] == s {
			if st.regs[y] = st.regs[y].meet(x); st.regs[y].lo > st.regs[y].hi {
				return false
			}
		}
	}
	return true
}

// assume says that the test t came out as result. It reports whether it can.
func (st *rangeState) assume(t intTest, result bool) bool {
	op := t.op
	if !result {
		op = opposite[op]
	}
	b, c, ok := t.onB.tested(op, t.onC)
	return ok && st.narrow(t.b, b) && st.narrow(t.c, c)
}

// step does the instruction pc to st, on the way where it jumps or on the other.
// both says that the two lead to the same place. It reports whether the code can
// go that way.
func (a *rangeFinder) step(pc int, st *rangeState, jumped, both bool) bool {
	fg := a.fg
	in, ti := fg.co.Instrs[pc], fg.fn.Instrs[pc]
	info := &ti.info
	kind := func(r int32) Kind { return ti.In[r].Type.Kind }
	of := func(r int32) intRange {
		if kind(r) == KindBool {
			return intRange{0, 1}
		}
		return st.regs[r]
	}
	isInt := func(r int32) bool { return kind(r) == KindInt || kind(r) == KindBool }
	switch in.Op {
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse:
		if both {
			return true
		}
		truth := jumped == (in.Op == bytecode.OpJumpIfTrue)
		if t, ok := st.tests[in.A]; ok {
			return st.assume(t, truth)
		}
		if kind(in.A) == KindInt {
			return st.assume(intTest{bytecode.OpNe, in.A, -1, of(in.A), exactly(0)}, truth)
		}
		return true
	}
	x, known := anyInt, false
	var test *intTest
	copied := int32(-1)
	res := ti.Result.Kind
	switch op := binaryBase(in.Op); {
	case info.Class != opTyped:
	case op == bytecode.OpMove:
		x, known = st.regs[in.B], true
		copied = st.same[in.B]
		if t, ok := st.tests[in.B]; ok {
			test = &t
		}
	case op == bytecode.OpLoadInt || op == bytecode.OpLoadConst || op == bytecode.OpLoadCommonConstant:
		if c, ok := loadedConst(fg.co, in); ok && c.Kind == bytecode.ConstInt && c.Big == nil {
			x, known = exactly(c.Int), true
		}
	case (op == bytecode.OpLoadGlobal || op == bytecode.OpLoadAttr) && res == KindInt:
		if c := fg.knownVariable(pc); c != nil {
			x, known = exactly(c.Int), true
		}
	case op == bytecode.OpNot:
		if t, ok := st.tests[in.B]; ok {
			t.op = opposite[t.op]
			test = &t
		}
	case compareOps[op].goOp != "" && isInt(in.B) && isInt(in.C):
		test = &intTest{op, in.B, in.C, of(in.B), of(in.C)}
	case op == bytecode.OpGetIter:
		x, known = st.regs[in.B], res == KindRangeIter
	case op == bytecode.OpForIter:
		if known = kind(in.B) == KindRangeIter; known {
			x = st.regs[in.B]
		} else if kind(in.B) == KindBytesIter {
			x, known = intRange{0, 255}, true
		}
	case res == KindRange:
		x, known = a.items(in, of), isInt(in.B+2)
	case res != KindInt:
	case op == bytecode.OpCall && info.Call != nil && info.Call.Kind == CallBuiltin:
		x, known = builtinRange(info.Call.Name, in, isInt, of), true
	case op == bytecode.OpGetItem && (kind(in.B) == KindBytes || kind(in.B) == KindByteArray):
		x, known = intRange{0, 255}, true
	case op == bytecode.OpNegative && isInt(in.B):
		x, _ = of(in.B).negated()
		known = true
	case op == bytecode.OpInvert && isInt(in.B):
		x, known = intRange{^of(in.B).hi, ^of(in.B).lo}, true
	case op == bytecode.OpIntrinsic1 && isInt(in.B):
		x, known = of(in.B), true
	case bytecode.OpAdd <= op && op <= bytecode.OpXor && isInt(in.B) && isInt(in.C):
		y := of(in.C)
		x = of(in.B)
		if r, ok := fg.wideEnds[pc]; ok {
			// The second form of the instructions before can have any int there.
			if in.B == r {
				x = anyInt
			} else {
				y = anyInt
			}
		}
		x, _ = x.binary(op, y)
		known = true
	}
	if in.Op == bytecode.OpForIter && !jumped && known && x.lo > x.hi {
		return false
	}
	// What the test is about can be in the register that the instruction writes,
	// and in another one too.
	if test != nil {
		for _, r := range []*int32{&test.b, &test.c} {
			if *r == in.A {
				s := st.same[in.A]
				*r = int32(slices.IndexFunc(st.same, func(x int32) bool { return x == s }))
				if *r == in.A {
					*r = -1
					for y := in.A + 1; int(y) < fg.nreg; y++ {
						if st.same[y] == s {
							*r = y
							break
						}
					}
				}
			}
		}
	}
	written := slices.Clone(info.Writes)
	if both || !jumped {
		written = append(written, info.Next...)
	}
	if both || jumped {
		written = append(written, info.Taken...)
	}
	for _, w := range written {
		st.forget(w.Reg)
	}
	if fg.loop != nil && fg.takesNames(pc) {
		for r := fg.loop.firstName; r < fg.nreg; r++ {
			st.forget(int32(r))
		}
	}
	if !slices.ContainsFunc(written, func(w regType) bool { return w.Reg == in.A }) {
		return true
	}
	if known {
		st.regs[in.A] = x
	}
	if b := fg.wordEnds[pc]; b != nil {
		// What the word block says of the registers that it writes, beside the
		// instructions one by one.
		for _, o := range b.outs {
			y, _ := b.wordResult(o.reg)
			if o.reg != in.A || known {
				st.regs[o.reg] = st.regs[o.reg].join(y)
			}
		}
	}
	if copied >= 0 && copied != in.A {
		st.same[in.A] = st.same[copied]
	}
	if test != nil {
		st.tests[in.A] = *test
	}
	return true
}

// items returns the range of the items of the range that the call in makes. of
// returns that of the ints in its arguments.
func (a *rangeFinder) items(in bytecode.Instr, of func(r int32) intRange) intRange {
	lo, hi, st := exactly(0), of(in.B+2), exactly(1)
	if in.C > 1 {
		lo, hi = hi, of(in.B+3)
	}
	if in.C > 2 {
		st = of(in.B + 4)
	}
	x := anyInt
	if lo == noInt || hi == noInt || st == noInt {
		return x
	}
	if st.lo > 0 { // from lo on, and below hi
		x = intRange{lo.lo, max(hi.hi, math.MinInt64+1) - 1}
	} else if st.hi < 0 {
		x = intRange{min(hi.lo, math.MaxInt64-1) + 1, lo.hi}
	}
	if x.lo > x.hi {
		return noInt
	}
	return x
}

// builtinRange returns the range of the int that the call in of a builtin
// returns.
func builtinRange(name string, in bytecode.Instr, isInt func(r int32) bool, of func(r int32) intRange) intRange {
	arg := in.B + 2
	switch name {
	case "len":
		return intRange{0, maxLen}
	case "ord":
		return intRange{0, 0x10ffff}
	}
	for i := range in.C {
		if !isInt(arg + i) {
			return anyInt
		}
	}
	switch {
	case name == "int" && in.C == 1:
		return of(arg)
	case name == "abs" && in.C == 1:
		x := of(arg)
		if x.lo >= 0 {
			return x
		}
		y, _ := x.negated()
		return intRange{0, max(x.hi, y.hi)}
	case (name == "min" || name == "max") && in.C > 1:
		x := of(arg)
		for i := int32(1); i < in.C; i++ {
			y := of(arg + i)
			if name == "min" {
				x = intRange{min(x.lo, y.lo), min(x.hi, y.hi)}
			} else {
				x = intRange{max(x.lo, y.lo), max(x.hi, y.hi)}
			}
		}
		return x
	}
	return anyInt
}
