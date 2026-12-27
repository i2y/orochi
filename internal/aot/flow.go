package aot

import (
	"math/bits"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the control flow of a code object and the fixed point of the
// states along it.
//
// The states are those of the normal path: what an exception handler leaves
// is not joined into code that is reached without one. Compiled code never
// runs a handler, for the interpreter unwinds the frame, and where it goes on
// after the handler it stays the interpreter's until compiled code is entered
// again, which tests what it relies on. Code that only handlers lead to has
// states of its own (block.rare).

// codeFlow is what the control flow of a code object says for each of its
// analyses. It is made once for all of them.
type codeFlow struct {
	blocks []block // by the indexes of their instructions, without states
	at     []int32 // the block of each instruction
	// live are the registers, locals too, that are read from each block on.
	// What a handler reads is read in all of its block.
	live [][]uint64
	// temps are the temporaries, by their indexes, that a frame has to hold
	// before each instruction (bytecode.LiveInFrame): those of the instruction
	// pc are temps[tempsAt[pc]:tempsAt[pc+1]].
	temps   []int32
	tempsAt []int32
	// targets are the instructions where a jump or a handler lands.
	targets []bool
	// unsupported are the instructions that checkOp rejects, and gives says of
	// each kind of gift whether an instruction can give one.
	unsupported []bool
	gives       [giftKinds]bool
	// order are the blocks in reverse postorder: each comes after those that
	// lead to it, but for the jumps back of loops. place is where each is.
	order, place []int32
	// returns says that control can come to a return without an exception,
	// whatever the values.
	returns bool
}

// block is a run of instructions that control enters at its first and leaves
// after its last.
type block struct {
	start, end int
	// handler is the entry of Code.Handlers that covers the instructions, or
	// nil. One entry covers all of them, or none.
	handler *bytecode.Handler
	// regs are the registers whose state before the block says something, in
	// order: the locals, and the temporaries that are read later. The others
	// have no value there, whatever a path has left in them. used are the
	// others that the instructions of the block read or write.
	regs, used []int32
	// in is the state of regs before the first instruction: nil where no path
	// leads to it.
	in []aval
	// rare is set for a block that only exception handlers lead to.
	rare bool
}

// index returns the index in regs, and in, of the register r, or -1.
func (b *block) index(r int32) int {
	if int(r) < len(b.regs) && b.regs[r] == r {
		return int(r) // a local
	}
	if i, ok := slices.BinarySearch(b.regs, r); ok {
		return i
	}
	return -1
}

// newCodeFlow makes the codeFlow of the code of a.
func (a *analysis) newCodeFlow() *codeFlow {
	co, n := a.co, len(a.co.Instrs)
	leader, targets := make([]bool, n+1), make([]bool, n+1)
	mark := func(pc int) {
		if pc >= 0 && pc < n {
			leader[pc] = true
		}
	}
	mark(0)
	for pc := range co.Instrs {
		target, fall := bytecode.ControlFlow(&co.Instrs[pc])
		if target >= 0 || !fall {
			mark(target)
			mark(pc + 1)
		}
		if target >= 0 {
			targets[target] = true
		}
	}
	for _, h := range co.Handlers {
		mark(int(h.Start))
		mark(int(h.End))
		mark(int(h.Target))
		targets[h.Target] = true
	}
	g := &codeFlow{at: make([]int32, n), targets: targets, unsupported: make([]bool, n)}
	for pc := range n {
		if leader[pc] {
			g.blocks = append(g.blocks, block{start: pc})
		}
		g.blocks[len(g.blocks)-1].end = pc + 1
		g.at[pc] = int32(len(g.blocks) - 1)
	}
	for i := range co.Handlers {
		h := &co.Handlers[i]
		for pc := int(h.Start); pc < int(h.End) && pc < n; {
			b := &g.blocks[g.at[pc]]
			b.handler = h
			pc = b.end
		}
	}
	quiet := a.quiet
	a.quiet = true
	for pc := range n {
		g.unsupported[pc] = a.checkOp(pc) != nil
		if kind := a.giftOf(co.Instrs[pc]); kind < giftKinds {
			g.gives[kind] = true
		}
	}
	a.quiet = quiet
	if n > 0 {
		g.findTemps(co, a.folded, a.nlocal, a.nregs)
		g.findLive(co, a.nregs)
		g.findRegs(a)
		g.findOrder(co)
		g.returns = g.canReturn(co)
	}
	return g
}

// findTemps finds temps.
func (g *codeFlow) findTemps(co *bytecode.Code, folded *foldedCode, nlocal, nregs int) {
	g.tempsAt = make([]int32, len(co.Instrs)+1)
	for pc, live := range folded.liveInFrame(co, nlocal) {
		for r := nlocal; r < nregs; r++ {
			switch word := live[r/64] >> (uint(r) % 64); {
			case word == 0:
				r |= 63
			case word&1 != 0:
				g.temps = append(g.temps, int32(r))
			}
		}
		g.tempsAt[pc+1] = int32(len(g.temps))
	}
	g.temps = slices.Clip(g.temps)
}

// liveTemps returns the temporaries that a frame has to hold before the
// instruction pc. The slice must not be changed.
func (g *codeFlow) liveTemps(pc int) []int32 {
	if pc < 0 || pc+1 >= len(g.tempsAt) || g.tempsAt[pc] == g.tempsAt[pc+1] {
		return nil
	}
	return g.temps[g.tempsAt[pc]:g.tempsAt[pc+1]:g.tempsAt[pc+1]]
}

// findLive finds live.
func (g *codeFlow) findLive(co *bytecode.Code, nregs int) {
	blocks, words := g.blocks, (nregs+63)/64
	// What a block reads before it writes it, and what it writes.
	all := make([]uint64, (3*len(blocks)+1)*words)
	set := func(i int) []uint64 { return all[i*words : (i+1)*words : (i+1)*words] }
	g.live = make([][]uint64, len(blocks))
	var reads, writes []int32
	for i := range blocks {
		g.live[i] = slices.Clone(set(0))
		use, def := set(1+2*i), set(2+2*i)
		for pc := blocks[i].end - 1; pc >= blocks[i].start; pc-- {
			reads, writes = bytecode.AppendRegEffects(reads[:0], writes[:0], co.Instrs[pc])
			if co.Instrs[pc].Op == bytecode.OpForIter {
				writes = nil // only on the way into the loop, below
			}
			for _, r := range writes {
				if r >= 0 && int(r) < nregs {
					def[r/64] |= 1 << (uint(r) % 64)
					use[r/64] &^= 1 << (uint(r) % 64)
				}
			}
			for _, r := range reads {
				if r >= 0 && int(r) < nregs {
					use[r/64] |= 1 << (uint(r) % 64)
				}
			}
		}
	}
	cur := set(0)
	for changed := true; changed; {
		changed = false
		for i := len(blocks) - 1; i >= 0; i-- {
			b := &blocks[i]
			clear(cur)
			from := func(pc int) {
				if pc >= 0 && pc < len(g.at) {
					for w, x := range g.live[g.at[pc]] {
						cur[w] |= x
					}
				}
			}
			last := &co.Instrs[b.end-1]
			target, fall := bytecode.ControlFlow(last)
			if fall {
				from(b.end)
			}
			if r := last.A; last.Op == bytecode.OpForIter && r >= 0 && int(r) < nregs {
				// The end of the loop leaves its variable as it is.
				cur[r/64] &^= 1 << (uint(r) % 64)
			}
			from(target)
			use, def := set(1+2*i), set(2+2*i)
			for w := range cur {
				cur[w] = cur[w]&^def[w] | use[w]
			}
			if b.handler != nil {
				from(int(b.handler.Target))
			}
			for w, x := range cur {
				if x&^g.live[i][w] != 0 {
					g.live[i][w] |= x
					changed = true
				}
			}
		}
	}
}

// findRegs finds the registers of the blocks.
func (g *codeFlow) findRegs(a *analysis) {
	in, used := make([]bool, a.nregs), make([]bool, a.nregs)
	var reads, writes []int32
	for i := range g.blocks {
		b := &g.blocks[i]
		clear(in)
		clear(used)
		for r := range in {
			in[r] = a.isLocal(int32(r)) || g.live[i][r/64]&(1<<(uint(r)%64)) != 0
		}
		for _, r := range g.liveTemps(b.start) {
			in[r] = true
		}
		for pc := b.start; pc < b.end; pc++ {
			reads, writes = bytecode.AppendRegEffects(reads[:0], writes[:0], a.co.Instrs[pc])
			for _, rs := range [][]int32{reads, writes} {
				for _, r := range rs {
					if r >= 0 && int(r) < a.nregs {
						used[r] = true
					}
				}
			}
		}
		for r := range in {
			switch {
			case in[r]:
				b.regs = append(b.regs, int32(r))
			case used[r]:
				b.used = append(b.used, int32(r))
			}
		}
		b.regs, b.used = slices.Clip(b.regs), slices.Clip(b.used)
	}
}

// keeping returns g for an analysis in which the temporaries temps, in order,
// say something before every block.
func (g *codeFlow) keeping(temps []int32) *codeFlow {
	flow := *g
	flow.blocks = slices.Clone(g.blocks)
	for i := range flow.blocks {
		b := &flow.blocks[i]
		for _, r := range temps {
			if j, ok := slices.BinarySearch(b.regs, r); !ok {
				b.regs = slices.Insert(slices.Clip(b.regs), j, r)
			}
		}
	}
	return &flow
}

// findOrder finds order and place.
func (g *codeFlow) findOrder(co *bytecode.Code) {
	n := len(g.blocks)
	g.order, g.place = make([]int32, 0, n), make([]int32, n)
	seen := make([]bool, n)
	type visit struct {
		block int32
		next  int // of the ways out of the block
	}
	var path []visit
	for i := range g.blocks { // the first block leads to most of the others
		if !seen[i] {
			seen[i] = true
			path = append(path, visit{block: int32(i)})
		}
		for len(path) > 0 {
			v := &path[len(path)-1]
			b := &g.blocks[v.block]
			target, fall := bytecode.ControlFlow(&co.Instrs[b.end-1])
			ways := [3]int{-1, target, -1}
			if b.handler != nil {
				ways[0] = int(b.handler.Target)
			}
			if fall {
				ways[2] = b.end
			}
			if v.next == len(ways) {
				g.order = append(g.order, v.block)
				path = path[:len(path)-1]
				continue
			}
			pc := ways[v.next]
			v.next++
			if pc >= 0 && pc < len(g.at) && !seen[g.at[pc]] {
				seen[g.at[pc]] = true
				path = append(path, visit{block: g.at[pc]})
			}
		}
	}
	slices.Reverse(g.order)
	for i, b := range g.order {
		g.place[b] = int32(i)
	}
}

// canReturn finds returns.
func (g *codeFlow) canReturn(co *bytecode.Code) bool {
	seen := make([]bool, len(g.blocks))
	work := []int32{0}
	seen[0] = true
	for len(work) > 0 {
		b := &g.blocks[work[len(work)-1]]
		work = work[:len(work)-1]
		if co.Instrs[b.end-1].Op == bytecode.OpReturn {
			return true
		}
		target, fall := bytecode.ControlFlow(&co.Instrs[b.end-1])
		next := -1
		if fall {
			next = b.end
		}
		for _, pc := range []int{target, next} {
			if pc >= 0 && pc < len(g.at) && !seen[g.at[pc]] {
				seen[g.at[pc]] = true
				work = append(work, g.at[pc])
			}
		}
	}
	return false
}

// graph is the control-flow graph of an analysis: that of its code, with the
// states that the analysis finds.
type graph struct {
	*codeFlow
	blocks []block
}

// start makes the graph of the analysis, without states. flow is the codeFlow
// of its code.
func (a *analysis) start(flow *codeFlow) {
	a.space = a.mod.newSpace()
	a.graph = &graph{flow, append(a.space.blocks[:0], flow.blocks...)}
	a.space.blocks = a.graph.blocks
	if len(a.space.cur) < a.nregs {
		a.space.cur = make([]aval, a.nregs)
	}
	a.cur = a.space.cur[:a.nregs]
}

// space is the memory of the states of an analysis, which the next one uses
// again.
type space struct {
	blocks []block
	// cur is the state before the instruction that walk has come to. It has no
	// values between two walks.
	cur []aval
	// avals is where the states of the blocks are.
	avals []aval
	// form is that of the instruction that walk has come to, and rule what its
	// rules ask, expect with what they expect (inferExpected).
	form         form
	rule, expect state
}

// newSpace returns memory for an analysis.
func (mi *moduleInfo) newSpace() *space {
	if t := mi.classes; t != nil && len(t.spaces) > 0 {
		s := t.spaces[len(t.spaces)-1]
		t.spaces = t.spaces[:len(t.spaces)-1]
		return s
	}
	return &space{}
}

// release gives the memory of the states back. The analysis has none then.
func (a *analysis) release() {
	if s, t := a.space, a.mod.classes; s != nil && t != nil {
		s.avals = s.avals[:0]
		t.spaces = append(t.spaces, s)
	}
	a.space, a.graph, a.cur, a.normal, a.ends = nil, nil, nil, nil, nil
}

// take returns memory for n avals, which is not nil for none either.
func (s *space) take(n int) []aval {
	i := len(s.avals)
	if s.avals == nil || i+n > cap(s.avals) {
		s.avals, i = make([]aval, 0, max(2*cap(s.avals), n, 256)), 0
	}
	s.avals = s.avals[:i+n]
	return s.avals[i : i+n : i+n]
}

// keep returns the state of the registers regs in state.
func (s *space) keep(state []aval, regs []int32) []aval {
	in := s.take(len(regs))
	for i, r := range regs {
		in[i] = state[r]
	}
	return in
}

// reads reports whether the code reads register r after it entered b, before
// it writes it.
func (a *analysis) reads(b *block, r int32) bool {
	return a.graph.live[a.graph.at[b.start]][r/64]&(1<<(uint(r)%64)) != 0
}

// solver finds the states before the blocks of the code of an analysis.
type solver struct {
	a *analysis
	// queue are the blocks to go through, by their places in codeFlow.order.
	// The first of them is next, so that a loop comes to rest before what
	// follows it is looked at.
	queue []uint64
	// rare is set while the states of the code that only handlers lead to
	// are found. Those of the other blocks change then only where that code
	// stores an item into a container that they know (sites.go).
	rare bool
	// written are the registers that the instruction before wrote.
	written []int32
}

func newSolver(a *analysis) *solver {
	return &solver{a: a, queue: make([]uint64, (len(a.graph.blocks)+63)/64)}
}

// push puts the block i into the queue.
func (s *solver) push(i int32) {
	at := s.a.graph.place[i]
	s.queue[at/64] |= 1 << (at % 64)
}

// pop takes the next block out of the queue: nil when there is none.
func (s *solver) pop() *block {
	for i, word := range s.queue {
		if word != 0 {
			s.queue[i] = word & (word - 1)
			return &s.a.graph.blocks[s.a.graph.order[i*64+bits.TrailingZeros64(word)]]
		}
	}
	return nil
}

// solve finds the states.
func (a *analysis) solve() {
	s := newSolver(a)
	s.enter()
	s.run()
	if len(a.co.Handlers) == 0 {
		return
	}
	s.rare = true
	for i := range a.graph.blocks {
		if b := &a.graph.blocks[i]; b.in != nil && b.handler != nil {
			s.step(b)
		}
	}
	s.run()
}

// enter joins the state before the first instruction into that of its block.
func (s *solver) enter() {
	if a := s.a; a.in != nil {
		s.flow(a.from, a.in, false)
		return
	}
	entry, learns := s.a.entry()
	s.lookAgain(s.a.items.learn(learns))
	s.flow(0, entry, false)
}

// solveFrom finds the states of the code that follows the instruction start, the
// first of a block, from the state entry before it, without that of the
// handlers.
func (a *analysis) solveFrom(start int, entry []aval) {
	a.from, a.in = start, entry
	s := newSolver(a)
	s.enter()
	s.run()
}

// again has the block of the instruction pc gone through once more, or the
// state before the first instruction made again for a parameter (siteAt).
func (s *solver) again(pc int) {
	if pc < 0 {
		s.enter()
		return
	}
	i := s.a.graph.at[pc]
	if s.a.graph.blocks[i].in != nil {
		s.push(i)
	}
}

func (s *solver) run() {
	for {
		for b := s.pop(); b != nil; b = s.pop() {
			s.step(b)
		}
		pcs := s.a.items.settle(s.a.growing())
		if len(pcs) == 0 {
			return
		}
		s.lookAgain(pcs)
	}
}

func (s *solver) lookAgain(pcs []int) {
	for _, pc := range pcs {
		s.again(pc)
	}
}

// join joins v into the state in of the register r before b, and reports
// whether that changes it. A value of r can be the one of v from now on: two
// containers have one site then, unless nothing reads r.
func (s *solver) join(b *block, r int32, in, v *aval) bool {
	if in.same(v) {
		return false
	}
	if in.typ.Elem != nil && v.typ.Elem != nil && s.a.reads(b, r) {
		s.lookAgain(s.a.items.unite(in.typ, v.typ, nil))
	}
	return in.add(v)
}

// flow joins state into the one before the instruction pc, the first of a
// block. rare says that a handler, or code that only handlers lead to, leaves
// it.
func (s *solver) flow(pc int, state []aval, rare bool) {
	if pc >= len(s.a.graph.at) {
		return
	}
	i := s.a.graph.at[pc]
	b := &s.a.graph.blocks[i]
	switch {
	case rare && b.in != nil && !b.rare:
		return
	case b.in == nil:
		b.in, b.rare = s.a.space.keep(state, b.regs), rare
	default:
		changed := b.rare && !rare
		b.rare = rare
		for i, r := range b.regs {
			if s.join(b, r, &b.in[i], &state[r]) {
				changed = true
			}
		}
		if !changed {
			return
		}
	}
	s.push(i)
}

// step goes through the instructions of b and joins the states after it into
// the blocks that follow.
func (s *solver) step(b *block) {
	s.a.walk(b, func(pc int, in []aval, f *form) {
		s.lookAgain(s.a.items.learn(f.Learns))
		if s.rare && b.handler != nil {
			s.raise(b, pc, in, f)
		}
		if pc == b.end-1 {
			s.a.after(pc, in, f, func(to int, state []aval) { s.flow(to, state, b.rare) })
		}
	})
}

// after calls visit for the instructions to which control goes from pc, the
// last of its block, which has the form f and before which the state is in,
// with the state after it. That is in itself, changed until visit returns.
func (a *analysis) after(pc int, in []aval, f *form, visit func(to int, state []aval)) {
	target, fall := bytecode.ControlFlow(&a.co.Instrs[pc])
	if target >= 0 && !f.NoJump {
		a.with(in, f, f.Taken, f.TakenIs, func() { visit(target, in) })
	}
	if fall && !f.NoNext {
		a.with(in, f, f.Next, f.NextIs, func() { visit(pc+1, in) })
	}
}

// with calls visit while state has what an instruction of the form f writes,
// and what is in more and is.
func (a *analysis) with(state []aval, f *form, more, is []regType, visit func()) {
	var memory [8]aval
	var saved []aval
	all := [3][]regType{f.Writes, more, is}
	if n := len(f.Writes) + len(more) + len(is); n <= len(memory) {
		saved = memory[:0]
	} else {
		saved = make([]aval, 0, n)
	}
	for _, ws := range all {
		for _, w := range ws {
			saved = append(saved, state[w.Reg])
		}
	}
	write(state, f, more, is)
	visit()
	// A register can be there twice: the first one has what it was.
	for i := len(all) - 1; i >= 0; i-- {
		for j := len(all[i]) - 1; j >= 0; j-- {
			state[all[i][j].Reg] = saved[len(saved)-1]
			saved = saved[:len(saved)-1]
		}
	}
}

// raise joins the state in before the instruction pc of b into the one of the
// handler of b: every instruction may raise.
func (s *solver) raise(b *block, pc int, in []aval, f *form) {
	h := b.handler
	if pc == b.start {
		exc := form{opInfo: opInfo{Writes: []regType{{h.Reg, TypeObject}}}}
		if h.Lasti {
			exc.Writes = append(exc.Writes, regType{h.Reg + 1, TypeObject})
		}
		s.a.with(in, &exc, nil, nil, func() { s.flow(int(h.Target), in, true) })
	} else if t := &s.a.graph.blocks[s.a.graph.at[h.Target]]; t.rare {
		// Only the registers that the instruction before wrote are others than
		// at the start of the block.
		changed := false
		for _, r := range s.written {
			if r == h.Reg || h.Lasti && r == h.Reg+1 {
				continue
			}
			if i := t.index(r); i >= 0 && s.join(t, r, &t.in[i], &in[r]) {
				changed = true
			}
		}
		if changed {
			s.push(s.a.graph.at[h.Target])
		}
	}
	s.written = s.written[:0]
	for _, ws := range [][]regType{f.Writes, f.Next, f.NextIs} {
		for _, w := range ws {
			s.written = append(s.written, w.Reg)
		}
	}
}

// write sets in state the registers that an instruction of the form f writes,
// and those of more.
func write(state []aval, f *form, more ...[]regType) {
	for _, w := range f.Writes {
		state[w.Reg] = avalOf(w.Type)
	}
	for _, r := range f.MayNull {
		state[r].unbound = true
	}
	for _, ws := range more {
		for _, w := range ws {
			state[w.Reg] = avalOf(w.Type)
		}
	}
}

// walk calls visit for each instruction of b that is reached, with the state
// before it and its form. Both are visit's only until it returns. A temporary
// that nothing reads after it entered the block has no value in the state,
// unless the block gives it one.
func (a *analysis) walk(b *block, visit func(pc int, in []aval, f *form)) {
	cur := a.enter(b, b.in)
	for pc := b.start; pc < b.end; pc++ {
		f := &a.space.form
		*f = a.apply(pc, cur)
		visit(pc, cur, f)
		if f.NoNext {
			break
		}
		write(cur, f, f.Next, f.NextIs)
	}
	a.leave(b)
}

// enter returns the state of all registers before b where those of b.regs have
// the state in, until leave.
func (a *analysis) enter(b *block, in []aval) []aval {
	for i, r := range b.regs {
		a.cur[r] = in[i]
	}
	return a.cur
}

func (a *analysis) leave(b *block) {
	for _, r := range b.regs {
		a.cur[r] = aval{}
	}
	for _, r := range b.used {
		a.cur[r] = aval{}
	}
}

// each calls visit for every instruction that is reached, in the order of
// their indexes, with the state before it and its form, after run. Both are
// visit's only until it returns.
func (a *analysis) each(visit func(pc int, in []aval, f *form)) {
	for i := range a.graph.blocks {
		if b := &a.graph.blocks[i]; b.in != nil {
			a.walk(b, visit)
		}
	}
}

// The paths that lead to an exception and nowhere else, without a loop, and the
// exception handlers run rarely, as a rule: compiled code leaves them to the
// interpreter. What stands there (a raise, the call that makes its message, an
// except clause) keeps no function from being compiled. The compiled code
// stops before the first instruction of such a path (StopRaise).

// normalPath returns which blocks are on the normal path of the code, after
// run: those from which it can come to a return or around a loop without an
// exception. ends has the states before the other blocks that these lead to, as
// these leave them. Where the code does neither, all of it that is reached
// without an exception is its normal path.
func (a *analysis) normalPath() (normal []bool, ends map[int32][]aval) {
	if a.normal == nil {
		a.normal, a.ends = a.findNormal()
	}
	return a.normal, a.ends
}

func (a *analysis) findNormal() (normal []bool, ends map[int32][]aval) {
	quiet := a.quiet
	a.quiet = true // most of what it goes through is judged by others, or never
	defer func() { a.quiet = quiet }()
	g := a.graph
	normal = make([]bool, len(g.blocks))
	from := make([][]int32, len(g.blocks)) // the blocks that lead to each
	// ways calls visit for the blocks that control goes to from the block i,
	// with the states before them, and reports whether it comes to the last
	// instruction of i.
	ways := func(i int, visit func(to int32, state []aval)) bool {
		b, last := &g.blocks[i], false
		a.walk(b, func(pc int, in []aval, f *form) {
			if pc == b.end-1 {
				last = true
				a.after(pc, in, f, func(to int, state []aval) {
					if to < len(g.at) {
						visit(g.at[to], state)
					}
				})
			}
		})
		return last
	}
	var work []int32
	for i := range g.blocks {
		b := &g.blocks[i]
		if b.in == nil || b.rare {
			continue
		}
		last := ways(i, func(to int32, _ []aval) { from[to] = append(from[to], int32(i)) })
		if op := a.co.Instrs[b.end-1].Op; (op == bytecode.OpReturn || op == bytecode.OpJumpBackward) && last {
			normal[i] = true
			work = append(work, int32(i))
		}
	}
	for len(work) > 0 {
		i := work[len(work)-1]
		work = work[:len(work)-1]
		for _, j := range from[i] {
			if !normal[j] {
				normal[j] = true
				work = append(work, j)
			}
		}
	}
	if !normal[0] {
		for i := range g.blocks {
			normal[i] = g.blocks[i].in != nil && !g.blocks[i].rare
		}
		return normal, nil
	}
	leaves := make([]bool, len(g.blocks))
	for i, js := range from {
		for _, j := range js {
			leaves[j] = leaves[j] || normal[j] && !normal[i]
		}
	}
	ends = map[int32][]aval{}
	for i, ok := range leaves {
		if !ok {
			continue
		}
		ways(i, func(to int32, state []aval) {
			if normal[to] {
				return
			}
			end, regs := ends[to], g.blocks[to].regs
			if end == nil {
				ends[to] = a.space.keep(state, regs)
				return
			}
			for i, r := range regs {
				end[i] = end[i].join(state[r])
			}
		})
	}
	return normal, ends
}

// raises is the form of the first instruction of a path that leads to an
// exception and nowhere else.
var raises = form{opInfo: opInfo{Class: opLeave, Stops: []StopKind{StopRaise}, NoNext: true, NoJump: true}}
