package bytecode

import (
	"cmp"
	"slices"
	"sort"
)

// Register compaction. The compiler emits a fresh temporary for every
// value of an expression. The width of that temporary area is part of the
// datastack memory every call uses. CompactRegisters renumbers the
// temporaries of valid bytecode so
// whose live ranges do not overlap share a register. It changes no opcode
// or operand encoding: the result is the same register bytecode with a
// smaller NRegs.

// compactRun is a sequence of registers that must stay contiguous because
// an instruction addresses later members relative to the first.
type compactRun struct {
	base int32
	n    int32
}

// compactRuns returns the register runs whose relative layout instructions
// depend on. ok is false when one lies outside the temporary area; the
// caller then leaves the code unchanged.
func compactRuns(co *Code) (runs []compactRun, ok bool) {
	locals := int32(len(co.LocalsPlusNames))
	total := locals + int32(co.NRegs)
	add := func(base, n int32) bool {
		if n <= 0 {
			return true
		}
		if base < locals || base+n > total {
			return false
		}
		runs = append(runs, compactRun{base, n})
		return true
	}
	for _, in := range co.Instrs {
		switch in.Op {
		case OpLoadMethod, OpLoadSpecial, OpCheckEgMatch:
			if !add(in.A, 2) {
				return nil, false
			}
		case OpLoadSuperAttr:
			if !add(in.B, 3) {
				return nil, false
			}
			if in.Flags&1 != 0 && !add(in.A, 2) {
				return nil, false
			}
		case OpCall:
			if !add(in.B, in.C+2) {
				return nil, false
			}
		case OpCallKw:
			if !add(in.B, in.C+3) {
				return nil, false
			}
		case OpCallEx:
			if !add(in.B, 4) {
				return nil, false
			}
		case OpMakeFunction:
			n := int32(0)
			for _, bit := range []uint8{1, 2, 4, 8, 16} {
				if in.Flags&bit != 0 {
					n++
				}
			}
			if in.C >= 0 && !add(in.C, n) {
				return nil, false
			}
		case OpIntrinsic2:
			if !add(in.B, 2) {
				return nil, false
			}
		case OpBinarySlice:
			if !add(in.C, 2) {
				return nil, false
			}
		case OpStoreSlice:
			if !add(in.B, 2) {
				return nil, false
			}
		case OpBuildTuple, OpBuildList, OpBuildSet, OpBuildString, OpBuildSlice:
			if !add(in.B, in.C) {
				return nil, false
			}
		case OpBuildMap:
			if !add(in.B, 2*in.C) {
				return nil, false
			}
		case OpBuildInterpolation:
			n := int32(2)
			if in.Flags&1 != 0 {
				n = 3
			}
			if !add(in.B, n) {
				return nil, false
			}
		case OpUnpackSequence:
			if !add(in.A, in.C) {
				return nil, false
			}
		case OpUnpackEx:
			if !add(in.A, int32(in.C&0xff)+1+int32(in.C>>8)) {
				return nil, false
			}
		case OpWithExceptStart:
			if !add(in.B, 2) {
				return nil, false
			}
		case OpImportName:
			if !add(in.C, 2) {
				return nil, false
			}
		case OpMatchClass:
			if !add(in.B, 3) {
				return nil, false
			}
		}
	}
	for _, h := range co.Handlers {
		if h.Lasti && !add(h.Reg, 2) {
			return nil, false
		}
	}
	return runs, true
}

func bitsEqual(a, b []uint64) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func eachBit(bs []uint64, f func(int32)) {
	for w, word := range bs {
		for word != 0 {
			bit := uint8(0)
			x := word
			// Trailing-zero count without bits.TrailingZeros64, which the
			// rest of this package does not need; the loop is over at most
			// the temporaries of one instruction.
			for x&1 == 0 {
				x >>= 1
				bit++
			}
			f(int32(w*64 + int(bit)))
			word &^= 1 << bit
		}
	}
}

func clearBit(bs []uint64, r int32) { bs[uint(r)/64] &^= 1 << (uint(r) % 64) }

// compactLiveness computes the temporary registers live before and after
// every instruction. Handlers are exceptional CFG edges. A write in a
// protected instruction kills its register on the paths that leave the
// instruction normally, and the registers that a handler reads are live
// before every instruction it protects: when the instruction raises before
// its write, the handler sees the old value. The edge into a handler
// writes the handler's entry registers; CompactRegisters keeps them apart
// from what is live at the handler's target. The bit sets start with the
// first temporary: a function can have so many parameters that a bit for each
// local at each instruction would take gigabytes.
func compactLiveness(co *Code, locals int) (in, out [][]uint64) {
	return liveness(co, locals, locals, false)
}

// bitsets returns n bit sets for regs registers, in one piece of memory.
func bitsets(n, regs int) [][]uint64 {
	words := (regs + 63) / 64
	all := make([]uint64, n*words)
	sets := make([][]uint64, n)
	for i := range sets {
		sets[i] = all[i*words : (i+1)*words : (i+1)*words]
	}
	return sets
}

// liveness is compactLiveness, which is also what an observer of the
// registers of a suspended frame needs (LiveInRegisters), so that the
// temporaries of a finished expression in a try body, or a loop around
// one, are dead. A write in a protected instruction kills its register on
// the paths that leave the instruction normally and keeps it live only
// toward the handlers (the old value is what a handler sees when the
// instruction raises before the write). The compactor's analysis once let
// a protected write kill nothing, so every temporary of a protected range
// was live from the range's start to its last use. That shared nothing in
// a generator or a coroutine, whose whole body a handler protects (the one
// that turns an escaping StopIteration into a RuntimeError), and it gave
// `return await f(n - 1) + await f(n - 2)` 20 temporaries where 4 do,
// which every coroutine of it carried.
//
// With observer, the register that a PushExcInfo writes is not live before it
// because the handler that protects it reads the register. The instruction
// does not raise, and when a callback raises in its place, the vm writes the
// register all the same (monitoringNotRun of internal/vm), so nothing reads what
// it had before; it would be live in the whole try body, where its memory can
// have a value of an earlier call. The compactor takes it as live.
//
// The bit of the register r is r - first.
func liveness(co *Code, locals, first int, observer bool) (in, out [][]uint64) {
	n := len(co.Instrs)
	total := locals + co.NRegs
	in = bitsets(n, total-first)
	out = bitsets(n, total-first)
	keepTemp := func(r int32) bool { return int(r) >= locals && int(r) < total }
	set := func(bs []uint64, r int32) { setBit(bs, r-int32(first)) }
	cells := HasCellVars(co.LocalsPlusKinds)
	// The registers that each instruction reads and writes: lists, as they are
	// few (bit sets of them took as much memory as in and out).
	uses := make([][]int32, n)
	defs := make([][]int32, n)
	temps := func(regs []int32) []int32 {
		kept := regs[:0]
		for _, r := range regs {
			if keepTemp(r) {
				kept = append(kept, r-int32(first))
			}
		}
		return kept
	}
	for pc, ins := range co.Instrs {
		ef := regEffectsOf(co, ins)
		uses[pc], defs[pc] = temps(ef.read), temps(ef.write)
		if cells && MovesCells(ins.Op) {
			CellMoves(co.Instrs, co.LocalsPlusKinds, pc, func(_, from int32) {
				if keepTemp(from) {
					uses[pc] = append(uses[pc], from-int32(first))
				}
			})
		}
	}
	handlerDefs := bitsets(len(co.Handlers), total-first)
	for i, h := range co.Handlers {
		// The exception value (and lasti when present) is written on the
		// edge into the handler, so they are not live on the edge's input:
		// the handler reads the exception just written there, not the
		// temporary the protected body held in the register. The compactor
		// keeps these registers apart from what is live at the handler's
		// target (CompactRegisters), which the edge must not clobber. Another
		// handler with the same target can write another register.
		if keepTemp(h.Reg) {
			set(handlerDefs[i], h.Reg)
		}
		if h.Lasti && keepTemp(h.Reg+1) {
			set(handlerDefs[i], h.Reg+1)
		}
	}

	succ := make([][]int, n)
	hsucc := make([][]int, n) // the handlers' targets, apart from succ
	hs := make([][]int, n)    // the handlers of each instruction
	for pc := range co.Instrs {
		ins := &co.Instrs[pc]
		add := func(x int) {
			if x >= 0 && x < n {
				succ[pc] = append(succ[pc], x)
			}
		}
		fall := true
		switch ins.Op.Base() {
		case OpJump, OpJumpBackward:
			add(int(ins.A))
			fall = false
		case OpJumpIfTrue, OpJumpIfFalse, OpJumpIfNone, OpJumpIfNotNone:
			add(int(ins.B))
		case OpForIter:
			add(int(ins.C))
		case OpSend:
			add(int(ins.C))
		case OpReturn, OpRaise, OpReraise:
			fall = false
		}
		if fall {
			add(pc + 1)
		}
	}
	for i, h := range co.Handlers {
		for pc := max(int(h.Start), 0); pc < min(int(h.End), n); pc++ {
			hs[pc] = append(hs[pc], i)
			hsucc[pc] = append(hsucc[pc], int(h.Target))
		}
	}

	// CPython keeps a for loop's iterator on the evaluation stack for the
	// whole body, whether or not control can come back to the FOR_ITER:
	// an iterator that holds a buffer, or an object a weak reference watches,
	// is still referenced while a body that ends in break or return runs.
	// The registers have no stack to say so, and a body that cannot reach
	// the next FOR_ITER or GET_ANEXT does not read the iterator again, so it
	// counts as used by every instruction of the body. The register is then
	// neither reused by the compactor nor treated as dead by an observer of
	// the frame.
	bodies := loopBodies{co: co, succ: succ, hsucc: hsucc}
	for pc, ins := range co.Instrs {
		if (ins.Op.Base() == OpForIter || ins.Op == OpGetANext) && keepTemp(ins.B) {
			bodies.each(pc, func(q int) { uses[q] = append(uses[q], ins.B-int32(first)) })
		}
	}

	unionHandler := func(dst []uint64, h int) {
		for i, x := range in[co.Handlers[h].Target] {
			dst[i] |= x &^ handlerDefs[h][i]
		}
	}
	nextIn := bitset(total - first)
	// before turns nextIn from what is live after pc into what is live before it.
	before := func(pc int) {
		for _, r := range defs[pc] {
			clearBit(nextIn, r)
		}
		for _, r := range uses[pc] {
			setBit(nextIn, r)
		}
	}
	changed := true
	for changed {
		changed = false
		for pc := n - 1; pc >= 0; pc-- {
			clear(out[pc])
			for _, q := range succ[pc] {
				unionInto(out[pc], in[q])
			}
			// A write kills its register on the paths that leave the
			// instruction normally; the live registers of the handlers that
			// protect it stay live before it.
			copy(nextIn, out[pc])
			before(pc)
			// An iterator that is exhausted writes no item.
			if ins := &co.Instrs[pc]; ins.Op.Base() == OpForIter && ins.C >= 0 && int(ins.C) < n {
				unionInto(nextIn, in[ins.C])
			}
			for _, h := range hs[pc] {
				unionHandler(out[pc], h)
				unionHandler(nextIn, h)
			}
			if observer && co.Instrs[pc].Op == OpPushExcInfo {
				before(pc)
			}
			if !bitsEqual(nextIn, in[pc]) {
				copy(in[pc], nextIn)
				changed = true
			}
		}
	}
	return in, out
}

// loopBodies finds the instructions of the bodies of for loops: those that run
// while CPython has the iterator on its stack. Most of them lie between the
// FOR_ITER and the instruction where it goes on exhaustion, but the order of
// the blocks, which is CPython's, is not that of the source. Blocks of an outer
// loop can lie between the two (in while True: if done: break; more() the rest
// comes last), and the blocks that only an exception leads to, such as an except
// clause of the body, are at the end of the code.
//
// Such a block can also be what follows the loop: when only an except clause
// has a break, and the else clause leaves the function. The compiler writes
// over the iterator where a block of this kind leaves the loop, as POP_ITER
// does, and wherever a break or return leaves an async for loop, whose body has
// no FOR_ITER to show its end (basicblock.removeStackOps in internal/compiler).
type loopBodies struct {
	co          *Code
	succ, hsucc [][]int
	normal      []bool  // reached from the start without an exception
	seen        []int32 // the last loop whose search came here: its head, plus one
	todo        []int
}

// each calls use for the instructions of the body of the loop with the FOR_ITER
// or GET_ANEXT at head.
func (l *loopBodies) each(head int, use func(int)) {
	n := len(l.co.Instrs)
	if head+1 >= n {
		return
	}
	in := &l.co.Instrs[head]
	iter, async := in.B, in.Op == OpGetANext
	end := min(int(in.C), n) // of a for loop
	around := l.hsucc[head]  // the handlers that are not a part of the loop
	if async {
		i := slices.IndexFunc(around, func(x int) bool { return l.co.Instrs[x].Op == OpEndAsyncFor && l.co.Instrs[x].B == iter })
		if i < 0 {
			return
		}
		end = around[i]
		around = l.hsucc[end]
	} else if head+1 >= end {
		return
	}
	if l.seen == nil {
		l.seen = make([]int32, n)
		l.findNormal()
	}
	visit := func(x int) {
		if x != head && x != end && l.seen[x] != int32(head+1) {
			l.seen[x] = int32(head + 1)
			l.todo = append(l.todo, x)
		}
	}
	visit(head + 1)
	for len(l.todo) != 0 {
		pc := l.pop()
		use(pc)
		if in := &l.co.Instrs[pc]; in.Op == OpLoadNull && in.A == iter {
			continue // POP_ITER
		}
		inside := head < pc && pc < end
		for _, x := range l.succ[pc] {
			// A jump out of the range leaves a for loop, but for one between
			// blocks that are at the end of the code.
			if async || head < x && x < end || x > end && !l.normal[x] && !inside {
				visit(x)
			}
		}
		for _, x := range l.hsucc[pc] {
			if !slices.Contains(around, x) {
				visit(x)
			}
		}
	}
}

// findNormal finds the instructions that are not at the end of the code (the
// warm blocks of the compiler). What follows an async for loop is no part of
// them, as an exception ends the loop.
func (l *loopBodies) findNormal() {
	l.normal = make([]bool, len(l.co.Instrs))
	l.normal[0] = true
	l.todo = append(l.todo, 0)
	for len(l.todo) != 0 {
		for _, x := range l.succ[l.pop()] {
			if !l.normal[x] {
				l.normal[x] = true
				l.todo = append(l.todo, x)
			}
		}
	}
}

func (l *loopBodies) pop() int {
	pc := l.todo[len(l.todo)-1]
	l.todo = l.todo[:len(l.todo)-1]
	return pc
}

// LiveInRegisters computes the temporary registers live before every
// instruction of co, as bit sets indexed by the register's absolute index
// (locals included in the indexes, though only temporary registers are set).
// Handlers are exceptional control-flow edges. A write in a protected
// instruction kills its register on the paths that leave the instruction
// normally. The bit sets must not be changed.
func LiveInRegisters(co *Code, locals int) [][]uint64 {
	in, _ := liveness(co, locals, 0, false)
	return in
}

// LiveInFrame is LiveInRegisters for who has to fill the registers of a frame
// before an instruction: without the register that the PushExcInfo of a handler
// writes and only another handler reads, which has no value yet (liveness, with
// observer).
func LiveInFrame(co *Code, locals int) [][]uint64 {
	in, _ := liveness(co, locals, 0, true)
	return in
}

// LiveInOrWrittenRegisters is LiveInRegisters with the outputs of each
// instruction added at that instruction. A sweep may hold a slice of the
// outputs while Go code of the instruction runs, so those registers are
// live there even when no later instruction reads the old values.
//
// stale is, for each instruction, the temporary register that is in its set
// only as its one output, or -1: until the instruction ends, that register
// has a value that nothing reads, which can be one that an earlier call left
// in the memory of the frame.
func LiveInOrWrittenRegisters(co *Code, locals int) (in [][]uint64, stale []int32) {
	in, _ = liveness(co, locals, 0, true)
	stale = make([]int32, len(co.Instrs))
	total := locals + co.NRegs
	for pc, ins := range co.Instrs {
		stale[pc] = -1
		write := regEffectsOf(co, ins).write
		for _, r := range write {
			if int(r) >= locals && int(r) < total {
				if len(write) == 1 && in[pc][uint(r)/64]&(1<<(uint(r)%64)) == 0 {
					stale[pc] = r
				}
				in[pc][uint(r)/64] |= 1 << (uint(r) % 64)
			}
		}
	}
	return in, stale
}

// compactBlock is a unit assigned to contiguous physical temporary
// registers. Most units are one register; call and container operand runs
// are larger.
type compactBlock struct {
	members []int32
	size    int32
	pos     int32
}

// MaxCompactRegisters is the number of temporaries up to which
// CompactRegisters renumbers them: its interference graph is the square of
// the number. A function that needs more frees registers for others while it is
// compiled (ReleaseRegistersFrom of internal/compiler) and is not packed.
const MaxCompactRegisters = 4096

// CompactRegisters renumbers the temporary registers of co so that
// non-overlapping lifetimes share space, and reduces NRegs accordingly.
// co must already be valid. If the temporary area is too large for the
// quadratic interference graph, co is left unchanged.
func CompactRegisters(co *Code) {
	locals := len(co.LocalsPlusNames)
	nvirt := co.NRegs
	if nvirt <= 1 || nvirt > MaxCompactRegisters || len(co.Instrs) == 0 {
		return
	}
	total := locals + nvirt
	temp := func(r int32) (int32, bool) {
		if int(r) < locals || int(r) >= total {
			return 0, false
		}
		return r - int32(locals), true
	}

	liveIn, liveOut := compactLiveness(co, locals)

	// Build the interference graph of the original virtual temporaries.
	inter := make([][]uint64, nvirt)
	for i := range inter {
		inter[i] = bitset(nvirt)
	}
	addInter := func(a, b int32) {
		if a != b {
			setBit(inter[a], b)
			setBit(inter[b], a)
		}
	}
	// addClique makes every temporary of bs interfere with every other one.
	// A row of the graph takes the whole clique as one mask, so the cost is
	// the members times the words of a row, not the square of the members
	// (a list display of hundreds of elements holds them all live). The
	// live set often repeats from one instruction to the next; a repeat
	// adds nothing.
	var members []int32
	last := bitset(nvirt)
	addClique := func(bs []uint64) {
		if bitsEqual(bs, last) {
			return
		}
		copy(last, bs)
		members = members[:0]
		eachBit(bs, func(v int32) { members = append(members, v) })
		if len(members) < 2 {
			return
		}
		for _, a := range members {
			row := inter[a]
			for i, w := range bs {
				row[i] |= w
			}
			clearBit(row, a)
		}
	}
	// The edge into a handler writes the exception (and lasti) into the
	// handler's entry registers, which the liveness above leaves out of the
	// protected instructions (it is the exception the handler reads there,
	// not what they held). The write must not clobber a temporary that is
	// live at the handler's target, whether or not the handler reads the
	// entry registers.
	for _, h := range co.Handlers {
		entry := []int32{h.Reg}
		if h.Lasti {
			entry = append(entry, h.Reg+1)
		}
		for _, r := range entry {
			ve, ok := temp(r)
			if !ok || int(h.Target) >= len(liveIn) {
				continue
			}
			eachBit(liveIn[h.Target], func(vx int32) { addInter(ve, vx) })
		}
	}
	for pc, ins := range co.Instrs {
		ef := regEffectsOf(co, ins)
		// Values read together are simultaneously live, as are the values
		// live after the instruction. A write conflicts with the latter,
		// but not with the inputs: effects are read-before-write, so an
		// output may reuse an input whose lifetime ends here.
		addClique(liveIn[pc])
		addClique(liveOut[pc])
		for _, wr := range ef.write {
			vw, ok := temp(wr)
			if !ok {
				continue
			}
			eachBit(liveOut[pc], func(vr int32) { addInter(vw, vr) })
		}
	}

	runs, ok := compactRuns(co)
	if !ok {
		return
	}
	runs = joinRuns(runs)

	// Assign every original temporary to a block. A register is in at most
	// one run, as joinRuns has joined those that overlap.
	owner := make([]int, nvirt)
	for i := range owner {
		owner[i] = -1
	}
	var blocks []*compactBlock
	for _, run := range runs {
		b := &compactBlock{size: run.n, pos: -1}
		for x := run.base; x < run.base+run.n; x++ {
			v, _ := temp(x)
			owner[v] = len(blocks)
			b.members = append(b.members, v)
		}
		blocks = append(blocks, b)
	}
	for v := 0; v < nvirt; v++ {
		if owner[v] >= 0 {
			continue
		}
		owner[v] = len(blocks)
		blocks = append(blocks, &compactBlock{members: []int32{int32(v)}, size: 1, pos: -1})
	}

	// Color large and highly constrained blocks first. The physical spaces
	// of two blocks may overlap exactly when their lifetimes do not.
	order := append([]*compactBlock(nil), blocks...)
	index := make(map[*compactBlock]int, len(blocks))
	degree := make([]int, len(blocks))
	for i, b := range blocks {
		index[b] = i
		d := 0
		for _, x := range b.members {
			for _, w := range inter[x] {
				d += int(popcount64(w))
			}
		}
		degree[i] = d
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if a.size != b.size {
			return a.size > b.size
		}
		return degree[index[a]] > degree[index[b]]
	})

	for _, b := range order {
		// Test each position member by member. Two blocks may overlap partly
		// when only some of their members interfere: a call argument commonly
		// dies in the call while a value stored in another operand of the same
		// contiguous run lives on. The interval test above cannot express
		// that and would keep a whole run apart from every interfering value.
		p := int32(0)
	place:
		for ; p < int32(nvirt+int(b.size)); p++ {
			for i, x := range b.members {
				phys := p + int32(i)
				for _, other := range blocks {
					if other.pos < 0 {
						continue
					}
					j := phys - other.pos
					if j < 0 || j >= other.size {
						continue
					}
					y := other.members[j]
					if hasBit(inter[x], y) || hasBit(inter[y], x) {
						continue place
					}
				}
			}
			break
		}
		b.pos = p
	}

	mapping := make([]int32, nvirt)
	maxEnd := int32(0)
	for _, b := range blocks {
		if b.pos+b.size > maxEnd {
			maxEnd = b.pos + b.size
		}
		for i, v := range b.members {
			mapping[v] = b.pos + int32(i)
		}
	}
	if int(maxEnd) >= nvirt {
		// Compaction should never grow the frame. This is only a guard
		// against a bug in the block constraints; the unchanged bytecode is
		// already valid.
		return
	}

	remap := func(r int32) int32 {
		if v, ok := temp(r); ok {
			return int32(locals) + mapping[v]
		}
		return r
	}
	for i := range co.Instrs {
		ins := &co.Instrs[i]
		kinds := OperandKinds[ins.Op]
		if kinds[0] == OperandReg || kinds[0] == OperandRegOpt {
			ins.A = remap(ins.A)
		}
		if kinds[1] == OperandReg || kinds[1] == OperandRegOpt {
			ins.B = remap(ins.B)
		}
		if kinds[2] == OperandReg || kinds[2] == OperandRegOpt {
			ins.C = remap(ins.C)
		}
	}
	for i := range co.Handlers {
		co.Handlers[i].Reg = remap(co.Handlers[i].Reg)
	}
	co.NRegs = int(maxEnd)
}

// joinRuns returns runs in the order of their bases, with one run in place of
// those that overlap: it goes from the first of their registers to the last, and
// all of them keep their places relative to each other, so that each instruction
// finds its own run in it.
//
// A method load's output pair is the beginning of the call run that consumes it.
// Runs overlap at different bases too, where the compiler has released the
// registers of an expression and the next one takes them again
// (regAlloc.release). The compactor once left a function with such runs as it
// was: one with a hundred calls and the display {'a': y, **x, 'b': z} had 1204
// registers where 5 do, and each call of it cleared them all.
func joinRuns(runs []compactRun) []compactRun {
	slices.SortFunc(runs, func(a, b compactRun) int { return cmp.Compare(a.base, b.base) })
	joined := runs[:0]
	for _, r := range runs {
		if n := len(joined); n > 0 {
			if last := &joined[n-1]; r.base < last.base+last.n {
				last.n = max(last.n, r.base+r.n-last.base)
				continue
			}
		}
		joined = append(joined, r)
	}
	return joined
}

func popcount64(x uint64) uint64 {
	x -= (x >> 1) & 0x5555555555555555
	x = (x & 0x3333333333333333) + ((x >> 2) & 0x3333333333333333)
	x = (x + (x >> 4)) & 0x0f0f0f0f0f0f0f0f
	return (x * 0x0101010101010101) >> 56
}
