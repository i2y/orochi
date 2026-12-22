package bytecode

import (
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

// instrRuns calls run for the register runs whose relative layout in depends
// on. It reports false when one lies outside the temporaries, which are the
// registers from locals to total.
func instrRuns(locals, total int, in Instr, run func(base, n int32)) bool {
	add := func(base, n int32) bool {
		if n <= 0 {
			return true
		}
		if int(base) < locals || int(base+n) > total {
			return false
		}
		run(base, n)
		return true
	}
	switch in.Op {
	case OpLoadMethod, OpLoadSpecial, OpCheckEgMatch:
		if !add(in.A, 2) {
			return false
		}
	case OpLoadSuperAttr:
		if !add(in.B, 3) {
			return false
		}
		if in.Flags&1 != 0 && !add(in.A, 2) {
			return false
		}
	case OpCall:
		if !add(in.B, in.C+2) {
			return false
		}
	case OpCallKw:
		if !add(in.B, in.C+3) {
			return false
		}
	case OpCallEx:
		if !add(in.B, 4) {
			return false
		}
	case OpMakeFunction:
		n := int32(0)
		for _, bit := range []uint8{1, 2, 4, 8, 16} {
			if in.Flags&bit != 0 {
				n++
			}
		}
		if in.C >= 0 && !add(in.C, n) {
			return false
		}
	case OpIntrinsic2:
		if !add(in.B, 2) {
			return false
		}
	case OpBinarySlice:
		if !add(in.C, 2) {
			return false
		}
	case OpStoreSlice:
		if !add(in.B, 2) {
			return false
		}
	case OpBuildTuple, OpBuildList, OpBuildSet, OpBuildString, OpBuildSlice:
		if !add(in.B, in.C) {
			return false
		}
	case OpBuildMap:
		if !add(in.B, 2*in.C) {
			return false
		}
	case OpBuildInterpolation:
		n := int32(2)
		if in.Flags&1 != 0 {
			n = 3
		}
		if !add(in.B, n) {
			return false
		}
	case OpUnpackSequence:
		if !add(in.A, in.C) {
			return false
		}
	case OpUnpackEx:
		if !add(in.A, int32(in.C&0xff)+1+int32(in.C>>8)) {
			return false
		}
	case OpWithExceptStart:
		if !add(in.B, 2) {
			return false
		}
	case OpImportName:
		if !add(in.C, 2) {
			return false
		}
	case OpMatchClass:
		if !add(in.B, 3) {
			return false
		}
	}
	return true
}

// compactRuns returns the register runs of co. ok is false when one lies
// outside the temporary area; the caller then leaves the code unchanged.
func compactRuns(co *Code) (runs []compactRun, ok bool) {
	locals := len(co.LocalsPlusNames)
	total := locals + co.NRegs
	add := func(base, n int32) { runs = append(runs, compactRun{base, n}) }
	for _, in := range co.Instrs {
		if !instrRuns(locals, total, in, add) {
			return nil, false
		}
	}
	for _, h := range co.Handlers {
		if h.Lasti {
			if int(h.Reg) < locals || int(h.Reg+2) > total {
				return nil, false
			}
			add(h.Reg, 2)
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
// With observer, a PushExcInfo has no edge into the handler that protects it.
// It is the first instruction of a handler and cannot raise, so the register
// that it writes, and that the next handler restores the exception from, has
// no value that anything reads before it; the edge would make it live in the
// whole try body, where its memory can have a value of an earlier call. The
// compactor keeps the edge.
//
// The bit of the register r is r - first.
func liveness(co *Code, locals, first int, observer bool) (in, out [][]uint64) {
	n := len(co.Instrs)
	total := locals + co.NRegs
	uses := bitsets(n, total-first)
	defs := bitsets(n, total-first)
	in = bitsets(n, total-first)
	out = bitsets(n, total-first)
	keepTemp := func(r int32) bool { return int(r) >= locals && int(r) < total }
	set := func(bs []uint64, r int32) { setBit(bs, r-int32(first)) }
	for pc, ins := range co.Instrs {
		ef := regEffectsOf(co, ins)
		for _, r := range ef.read {
			if keepTemp(r) {
				set(uses[pc], r)
			}
		}
		for _, r := range ef.write {
			if keepTemp(r) {
				set(defs[pc], r)
			}
		}
	}
	handlerDefs := handlerEntries(co, locals, first)
	succ, hsucc := flowEdges(co, observer)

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
		if (ins.Op == OpForIter || ins.Op == OpGetANext) && keepTemp(ins.B) {
			bodies.each(pc, func(q int) { set(uses[q], ins.B) })
		}
	}

	unionHandler := func(dst []uint64, target int) {
		for i, x := range in[target] {
			dst[i] |= x &^ handlerDefs[target][i]
		}
	}
	nextIn := bitset(total - first)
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
			for i, u := range uses[pc] {
				nextIn[i] = u | (out[pc][i] &^ defs[pc][i])
			}
			for _, q := range hsucc[pc] {
				unionHandler(out[pc], q)
				unionHandler(nextIn, q)
			}
			if !bitsEqual(nextIn, in[pc]) {
				copy(in[pc], nextIn)
				changed = true
			}
		}
	}
	return in, out
}

// handlerEntries returns, for each instruction, the temporaries that the edge
// into a handler which starts there writes. The bit of the register r is
// r - first.
func handlerEntries(co *Code, locals, first int) [][]uint64 {
	total := locals + co.NRegs
	handlerDefs := bitsets(len(co.Instrs), total-first)
	keepTemp := func(r int32) bool { return int(r) >= locals && int(r) < total }
	set := func(bs []uint64, r int32) { setBit(bs, r-int32(first)) }
	for _, h := range co.Handlers {
		// The exception value (and lasti when present) is written on the
		// edge into the handler, so they are not live on the edge's input:
		// the handler reads the exception just written there, not the
		// temporary the protected body held in the register. The compactor
		// keeps these registers apart from what is live at the handler's
		// target (CompactRegisters), which the edge must not clobber.
		if keepTemp(h.Reg) {
			set(handlerDefs[int(h.Target)], h.Reg)
		}
		if h.Lasti && keepTemp(h.Reg+1) {
			set(handlerDefs[int(h.Target)], h.Reg+1)
		}
	}
	return handlerDefs
}

// flowEdges returns the instructions that can follow each instruction, and
// apart from them the handlers that protect it. observer is that of liveness.
func flowEdges(co *Code, observer bool) (succ, hsucc [][]int) {
	n := len(co.Instrs)
	succ = make([][]int, n)
	hsucc = make([][]int, n)
	for pc := range co.Instrs {
		ins := &co.Instrs[pc]
		add := func(x int) {
			if x >= 0 && x < n {
				succ[pc] = append(succ[pc], x)
			}
		}
		fall := true
		switch ins.Op {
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
		if observer && ins.Op == OpPushExcInfo {
			continue
		}
		for _, h := range co.Handlers {
			if int(h.Start) <= pc && pc < int(h.End) {
				hsucc[pc] = append(hsucc[pc], int(h.Target))
			}
		}
	}
	return succ, hsucc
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
// the number. The compiler does not leave more registers allocated than that
// at the end of a statement (see codegenStmt).
const MaxCompactRegisters = 2048

// CompactRegisters renumbers the temporary registers of co so that
// non-overlapping lifetimes share space, and reduces NRegs accordingly.
// co must already be valid. If the temporary area is too large for the
// quadratic interference graph, co is left unchanged.
func CompactRegisters(co *Code) {
	locals := len(co.LocalsPlusNames)
	if co.NRegs <= 1 || co.NRegs > MaxCompactRegisters || len(co.Instrs) == 0 {
		return
	}
	runs, ok := compactRuns(co)
	if !ok {
		return
	}
	liveIn, liveOut := compactLiveness(co, locals)
	before := *co
	if runs = longestRuns(runs); runsOverlap(runs) && splitRanges(co, locals, liveIn, liveOut) {
		liveIn, liveOut = compactLiveness(co, locals)
		runs, _ = compactRuns(co)
		runs = longestRuns(runs)
	}
	runs = mergeRuns(runs)
	nvirt := co.NRegs
	total := locals + nvirt
	temp := func(r int32) (int32, bool) {
		if int(r) < locals || int(r) >= total {
			return 0, false
		}
		return r - int32(locals), true
	}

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

	// Assign every original temporary to a block. A register can be in at
	// most one run because overlapping runs were merged above.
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

	// placed are the temporaries at each physical position so far.
	var placed [][]int32
	for _, b := range order {
		// Test each position member by member. Two blocks may overlap partly
		// when only some of their members interfere: a call argument commonly
		// dies in the call while a value stored in another operand of the same
		// contiguous run lives on. The interval test above cannot express
		// that and would keep a whole run apart from every interfering value.
		p := int32(0)
	place:
		for ; ; p++ {
			for i, x := range b.members {
				if phys := int(p) + i; phys < len(placed) {
					for _, y := range placed[phys] {
						if hasBit(inter[x], y) || hasBit(inter[y], x) {
							continue place
						}
					}
				}
			}
			break
		}
		b.pos = p
		for i, x := range b.members {
			phys := int(p) + i
			for phys >= len(placed) {
				placed = append(placed, nil)
			}
			placed[phys] = append(placed[phys], x)
		}
	}

	maxEnd := int32(0)
	for _, b := range blocks {
		maxEnd = max(maxEnd, b.pos+b.size)
	}
	if int(maxEnd) >= before.NRegs {
		// Compaction should never grow the frame. The unchanged bytecode is
		// already valid.
		*co = before
		return
	}

	maxEnd = rotateRegisters(co, blocks, owner, inter, maxEnd, int32(before.NRegs))
	mapping := make([]int32, nvirt)
	for _, b := range blocks {
		for i, v := range b.members {
			mapping[v] = b.pos + int32(i)
		}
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

// maxRotated is the size of a packed frame up to which rotateRegisters works:
// it looks at each position for each block.
const maxRotated = 256

// rotationRoom is the number of positions that a function with a loop gets for
// rotateRegisters.
const rotationRoom = 3

// generatorFlags are CO_GENERATOR, CO_COROUTINE and CO_ASYNC_GENERATOR.
const generatorFlags = 0x20 | 0x80 | 0x200

// rotateRegisters moves the blocks, in the order of the code, to the position
// among those free for them that was used the longest ago, and returns the
// number of positions. In the packed frame, each instruction of a loop such as
// d['a']; d['b'] writes the register that the next one reads and writes again,
// and the loop takes half as many cycles again for the same instructions. size
// is the number of positions of the packed frame, which grows only in a
// function with a loop, by rotationRoom, and never to more than limit. The
// frame of a generator is allocated for each one, so it does not grow.
//
// The output of an instruction takes the place of an operand that ends there,
// if there is one. In another place, a value that nothing reads any more would
// stay alive while the instruction runs, such as a deleted object during the
// call of gc.collect(): the sweep of the registers must keep the outputs of the
// instruction that runs (LiveInOrWrittenRegisters).
//
// The registers that a handler finds its exception in stay where they are, and
// no other value moves there: the code units of a code object (codeunits.go in
// internal/vm) take a value of the protected instructions in one of them for
// one that the exception replaces.
func rotateRegisters(co *Code, blocks []*compactBlock, owner []int, inter [][]uint64, size, limit int32) int32 {
	locals, nvirt := int32(len(co.LocalsPlusNames)), int32(len(owner))
	if size > maxRotated {
		return size
	}
	room := size
	if co.Flags&generatorFlags == 0 && slices.ContainsFunc(co.Instrs, func(in Instr) bool { return in.Op == OpJumpBackward }) {
		room = min(size+rotationRoom, limit)
	}
	held := make([][]uint64, room) // the temporaries at each position
	for p := range held {
		held[p] = bitset(int(nvirt))
	}
	for _, b := range blocks {
		for i, v := range b.members {
			setBit(held[b.pos+int32(i)], v)
		}
	}
	placed := make([]bool, len(blocks))
	taken := make([]bool, room) // by the exception that a handler starts with
	for _, h := range co.Handlers {
		for r := h.Reg; r == h.Reg || h.Lasti && r == h.Reg+1; r++ {
			if v := r - locals; v >= 0 && v < nvirt {
				b := blocks[owner[v]]
				placed[owner[v]] = true
				taken[b.pos+v-b.members[0]] = true
			}
		}
	}
	free := func(b *compactBlock, p int32) bool {
		if p != b.pos && slices.Contains(taken[p:p+b.size], true) {
			return false
		}
		for i, v := range b.members {
			for w, x := range held[p+int32(i)] {
				if x&inter[v][w] != 0 {
					return false
				}
			}
		}
		return true
	}
	used := make([]int, room) // the last instruction that used each position, plus one
	place := func(b *compactBlock, operands []int32) {
		// The position that the block has is free for it, so there is one.
		best, bestUse := b.pos, -1
		for _, r := range operands {
			if v := r - locals; v >= 0 && v < nvirt {
				if p := blocks[owner[v]].pos + v - blocks[owner[v]].members[0]; p+b.size <= room && free(b, p) {
					best, bestUse = p, 0
					break
				}
			}
		}
		for p := int32(0); p+b.size <= room; p++ {
			use := slices.Max(used[p : p+b.size])
			if (bestUse < 0 || use < bestUse) && free(b, p) {
				best, bestUse = p, use
			}
		}
		for i, v := range b.members {
			clearBit(held[b.pos+int32(i)], v)
			setBit(held[best+int32(i)], v)
		}
		b.pos = best
	}
	for pc, in := range co.Instrs {
		ef := regEffectsOf(co, in)
		for i, regs := range [...][]int32{ef.read, ef.write} {
			var operands []int32
			if i == 1 {
				operands = ef.read
			}
			for _, r := range regs {
				v := r - locals
				if v < 0 || v >= nvirt {
					continue
				}
				b := blocks[owner[v]]
				if !placed[owner[v]] {
					placed[owner[v]] = true
					place(b, operands)
				}
				used[b.pos+v-b.members[0]] = pc + 1
			}
		}
	}
	end := int32(0)
	for _, b := range blocks {
		end = max(end, b.pos+b.size)
	}
	return end
}

// longestRuns sorts runs, and keeps the longest one at each base. Runs with
// the same base arise when a method load's output pair is the beginning of the
// call run that consumes it; the longer run then supplies the contiguity
// constraint of both.
func longestRuns(runs []compactRun) []compactRun {
	sort.Slice(runs, func(i, j int) bool {
		if runs[i].base != runs[j].base {
			return runs[i].base < runs[j].base
		}
		return runs[i].n > runs[j].n
	})
	return slices.CompactFunc(runs, func(a, b compactRun) bool { return a.base == b.base })
}

// runsOverlap reports whether two of runs, the result of longestRuns, have a
// register in common.
func runsOverlap(runs []compactRun) bool {
	for i := 1; i < len(runs); i++ {
		if runs[i].base < runs[i-1].base+runs[i-1].n {
			return true
		}
	}
	return false
}

// mergeRuns makes one run of those that overlap, whose registers must all stay
// at their distances then.
func mergeRuns(runs []compactRun) []compactRun {
	merged := runs[:0]
	for _, r := range runs {
		if n := len(merged); n > 0 && r.base < merged[n-1].base+merged[n-1].n {
			merged[n-1].n = max(merged[n-1].n, r.base+r.n-merged[n-1].base)
		} else {
			merged = append(merged, r)
		}
	}
	return merged
}

func popcount64(x uint64) uint64 {
	x -= (x >> 1) & 0x5555555555555555
	x = (x & 0x3333333333333333) + ((x >> 2) & 0x3333333333333333)
	x = (x + (x >> 4)) & 0x0f0f0f0f0f0f0f0f
	return (x * 0x0101010101010101) >> 56
}
