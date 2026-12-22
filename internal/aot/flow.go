package aot

import (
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

// reads reports whether the code reads register r after it entered b, before
// it writes it.
func (a *analysis) reads(b *block, r int) bool {
	if a.live == nil {
		a.findLive()
	}
	return a.live[a.graph.at[b.start]][r/64]&(1<<(uint(r)%64)) != 0
}

// findLive finds the registers, locals too, that are read from each block on
// (analysis.live). What a handler reads is read in all of its block.
func (a *analysis) findLive() {
	blocks, words := a.graph.blocks, (a.nregs+63)/64
	a.live = make([][]uint64, len(blocks))
	for i := range a.live {
		a.live[i] = make([]uint64, words)
	}
	cur := make([]uint64, words)
	for changed := true; changed; {
		changed = false
		for i := len(blocks) - 1; i >= 0; i-- {
			b := &blocks[i]
			clear(cur)
			from := func(pc int) {
				if pc >= 0 && pc < len(a.graph.at) {
					for w, x := range a.live[a.graph.at[pc]] {
						cur[w] |= x
					}
				}
			}
			target, fall := bytecode.ControlFlow(&a.co.Instrs[b.end-1])
			from(target)
			if fall {
				from(b.end)
			}
			for pc := b.end - 1; pc >= b.start; pc-- {
				reads, writes := bytecode.RegEffects(a.co, a.co.Instrs[pc])
				for _, r := range writes {
					if r >= 0 && int(r) < a.nregs {
						cur[r/64] &^= 1 << (uint(r) % 64)
					}
				}
				for _, r := range reads {
					if r >= 0 && int(r) < a.nregs {
						cur[r/64] |= 1 << (uint(r) % 64)
					}
				}
			}
			if b.handler != nil {
				from(int(b.handler.Target))
			}
			for w, x := range cur {
				if x&^a.live[i][w] != 0 {
					a.live[i][w] |= x
					changed = true
				}
			}
		}
	}
}

// block is a run of instructions that control enters at its first and leaves
// after its last.
type block struct {
	start, end int
	// handler is the entry of Code.Handlers that covers the instructions, or
	// nil. One entry covers all of them, or none.
	handler *bytecode.Handler
	// in is the state before the first instruction: nil where no path leads
	// to it.
	in []aval
	// rare is set for a block that only exception handlers lead to.
	rare   bool
	queued bool
}

// graph is the control-flow graph of a code object.
type graph struct {
	blocks []block // by the indexes of their instructions
	at     []int32 // the block of each instruction
}

func newGraph(co *bytecode.Code) *graph {
	n := len(co.Instrs)
	leader := make([]bool, n+1)
	mark := func(pc int) {
		if pc >= 0 && pc < n {
			leader[pc] = true
		}
	}
	mark(0)
	for pc := range co.Instrs {
		if target, fall := bytecode.ControlFlow(&co.Instrs[pc]); target >= 0 || !fall {
			mark(target)
			mark(pc + 1)
		}
	}
	for _, h := range co.Handlers {
		mark(int(h.Start))
		mark(int(h.End))
		mark(int(h.Target))
	}
	g := &graph{at: make([]int32, n)}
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
	return g
}

// returns reports whether control can come to a return without an exception,
// whatever the values.
func (g *graph) returns(co *bytecode.Code) bool {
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

// solver finds the states before the blocks of the code of an analysis.
type solver struct {
	a     *analysis
	queue []int32
	// rare is set while the states of the code that only handlers lead to
	// are found. Those of the other blocks change then only where that code
	// stores an item into a container that they know (sites.go).
	rare bool
	// cur and next are the memory of the states in step.
	cur, next []aval
	// written are the registers that the instruction before wrote.
	written []int32
}

// solve finds the states.
func (a *analysis) solve() {
	s := &solver{a: a, cur: make([]aval, a.nregs), next: make([]aval, a.nregs)}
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
	s := &solver{a: a, cur: make([]aval, a.nregs), next: make([]aval, a.nregs)}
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
	if b := &s.a.graph.blocks[i]; b.in != nil && !b.queued {
		b.queued = true
		s.queue = append(s.queue, i)
	}
}

func (s *solver) run() {
	for {
		for len(s.queue) > 0 {
			b := &s.a.graph.blocks[s.queue[0]]
			s.queue = s.queue[1:]
			b.queued = false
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

// unite says that a value of register r in b can be the one that v has there
// as well: two containers have one site then, unless nothing reads r.
func (s *solver) unite(b *block, r int, v aval) {
	if t := b.in[r].typ; t.Elem != nil && v.typ.Elem != nil && s.a.reads(b, r) {
		s.lookAgain(s.a.items.unite(t, v.typ, nil))
	}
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
		b.in, b.rare = slices.Clone(state), rare
	default:
		changed := b.rare && !rare
		b.rare = rare
		for r, v := range state {
			s.unite(b, r, v)
			if j := b.in[r].join(v); !j.equal(b.in[r]) {
				b.in[r], changed = j, true
			}
		}
		if !changed {
			return
		}
	}
	if !b.queued {
		b.queued = true
		s.queue = append(s.queue, i)
	}
}

// step goes through the instructions of b and joins the states after it into
// the blocks that follow.
func (s *solver) step(b *block) {
	s.a.walk(b, s.cur, func(pc int, in []aval, f *form) {
		s.lookAgain(s.a.items.learn(f.Learns))
		if s.rare && b.handler != nil {
			s.raise(b, pc, in, f)
		}
		if pc == b.end-1 {
			s.a.after(pc, in, f, s.next, func(to int, state []aval) { s.flow(to, state, b.rare) })
		}
	})
}

// after calls visit for the instructions to which control goes from pc, the
// last of its block, which has the form f and before which the state is in,
// with the state after it. next is memory for that.
func (a *analysis) after(pc int, in []aval, f *form, next []aval, visit func(to int, state []aval)) {
	target, fall := bytecode.ControlFlow(&a.co.Instrs[pc])
	if target >= 0 && !f.NoJump {
		copy(next, in)
		write(next, f, f.Taken, f.TakenIs)
		visit(target, next)
	}
	if fall && !f.NoNext {
		copy(next, in)
		write(next, f, f.Next, f.NextIs)
		visit(pc+1, next)
	}
}

// raise joins the state in before the instruction pc of b into the one of the
// handler of b: every instruction may raise.
func (s *solver) raise(b *block, pc int, in []aval, f *form) {
	h := b.handler
	if pc == b.start {
		copy(s.next, in)
		s.next[h.Reg] = avalOf(TypeObject)
		if h.Lasti {
			s.next[h.Reg+1] = avalOf(TypeObject)
		}
		s.flow(int(h.Target), s.next, true)
	} else if t := &s.a.graph.blocks[s.a.graph.at[h.Target]]; t.rare {
		// Only the registers that the instruction before wrote are others than
		// at the start of the block.
		changed := false
		for _, r := range s.written {
			if r == h.Reg || h.Lasti && r == h.Reg+1 {
				continue
			}
			s.unite(t, int(r), in[r])
			if j := t.in[r].join(in[r]); !j.equal(t.in[r]) {
				t.in[r], changed = j, true
			}
		}
		if changed && !t.queued {
			t.queued = true
			s.queue = append(s.queue, s.a.graph.at[h.Target])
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
// before it and its form. Both are visit's only until it returns. cur is
// memory for the state.
func (a *analysis) walk(b *block, cur []aval, visit func(pc int, in []aval, f *form)) {
	copy(cur, b.in)
	for pc := b.start; pc < b.end; pc++ {
		f := a.apply(pc, cur)
		visit(pc, cur, &f)
		if f.NoNext {
			return
		}
		write(cur, &f, f.Next, f.NextIs)
	}
}

// each calls visit for every instruction that is reached, in the order of
// their indexes, with the state before it and its form, after run. Both are
// visit's only until it returns.
func (a *analysis) each(visit func(pc int, in []aval, f *form)) {
	cur := make([]aval, a.nregs)
	for i := range a.graph.blocks {
		if b := &a.graph.blocks[i]; b.in != nil {
			a.walk(b, cur, visit)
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
	quiet := a.quiet
	a.quiet = true // most of what it goes through is judged by others, or never
	defer func() { a.quiet = quiet }()
	g := a.graph
	normal = make([]bool, len(g.blocks))
	from := make([][]int32, len(g.blocks)) // the blocks that lead to each
	cur, next := make([]aval, a.nregs), make([]aval, a.nregs)
	// ways calls visit for the blocks that control goes to from the block i,
	// with the states before them.
	ways := func(i int, visit func(to int32, state []aval)) {
		b := &g.blocks[i]
		a.walk(b, cur, func(pc int, in []aval, f *form) {
			if pc == b.end-1 {
				a.after(pc, in, f, next, func(to int, state []aval) {
					if to < len(g.at) {
						visit(g.at[to], state)
					}
				})
			}
		})
	}
	var work []int32
	for i := range g.blocks {
		b := &g.blocks[i]
		if b.in == nil || b.rare {
			continue
		}
		if op := a.co.Instrs[b.end-1].Op; (op == bytecode.OpReturn || op == bytecode.OpJumpBackward) && a.reaches(b, cur) {
			normal[i] = true
			work = append(work, int32(i))
		}
		ways(i, func(to int32, _ []aval) { from[to] = append(from[to], int32(i)) })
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
			if ends[to] == nil {
				ends[to] = append([]aval(nil), state...)
				return
			}
			for r, v := range state {
				ends[to][r] = ends[to][r].join(v)
			}
		})
	}
	return normal, ends
}

// reaches reports whether control comes to the last instruction of b, whose
// states run has found.
func (a *analysis) reaches(b *block, cur []aval) bool {
	last := false
	a.walk(b, cur, func(pc int, _ []aval, _ *form) { last = pc == b.end-1 })
	return last
}

// raises is the form of the first instruction of a path that leads to an
// exception and nowhere else.
var raises = form{opInfo: opInfo{Class: opLeave, Stops: []StopKind{StopRaise}, NoNext: true, NoJump: true}}
