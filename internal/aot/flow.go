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

// reachable marks the instructions that the control flow reaches from the
// first one, whatever the values, handlers included.
func (g *graph) reachable(co *bytecode.Code) []bool {
	seen := make([]bool, len(g.blocks))
	var stack []int32
	push := func(pc int) {
		if pc >= 0 && pc < len(g.at) && !seen[g.at[pc]] {
			seen[g.at[pc]] = true
			stack = append(stack, g.at[pc])
		}
	}
	push(0)
	for len(stack) > 0 {
		b := &g.blocks[stack[len(stack)-1]]
		stack = stack[:len(stack)-1]
		target, fall := bytecode.ControlFlow(&co.Instrs[b.end-1])
		push(target)
		if fall {
			push(b.end)
		}
		if b.handler != nil {
			push(int(b.handler.Target))
		}
	}
	out := make([]bool, len(g.at))
	for pc, i := range g.at {
		out[pc] = seen[i]
	}
	return out
}

// solver finds the states before the blocks of the code of an analysis.
type solver struct {
	a     *analysis
	queue []int32
	// rare is set while the states of the code that only handlers lead to
	// are found: those of the other blocks no longer change.
	rare bool
	// cur and next are the memory of the states in step.
	cur, next []aval
	// written are the registers that the instruction before wrote.
	written []int32
}

// solve finds the states, from the state entry before the first instruction.
func (a *analysis) solve(entry []aval) {
	s := &solver{a: a, cur: make([]aval, a.nregs), next: make([]aval, a.nregs)}
	s.flow(0, entry)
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

// again has the block of the instruction pc gone through once more.
func (s *solver) again(pc int) {
	i := s.a.graph.at[pc]
	if b := &s.a.graph.blocks[i]; b.in != nil && !b.queued {
		b.queued = true
		s.queue = append(s.queue, i)
	}
}

func (s *solver) run() {
	for len(s.queue) > 0 {
		b := &s.a.graph.blocks[s.queue[0]]
		s.queue = s.queue[1:]
		b.queued = false
		s.step(b)
	}
}

// flow joins state into the one before the instruction pc, the first of a
// block.
func (s *solver) flow(pc int, state []aval) {
	if pc >= len(s.a.graph.at) {
		return
	}
	i := s.a.graph.at[pc]
	b := &s.a.graph.blocks[i]
	switch {
	case s.rare && b.in != nil && !b.rare:
		return
	case b.in == nil:
		b.in, b.rare = slices.Clone(state), s.rare
	default:
		changed := false
		for r, v := range state {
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
		if s.rare && b.handler != nil {
			s.raise(b, pc, in, f)
		}
		if pc != b.end-1 {
			return
		}
		target, fall := bytecode.ControlFlow(&s.a.co.Instrs[pc])
		if target >= 0 && !f.NoJump {
			copy(s.next, in)
			write(s.next, f, f.Taken, f.TakenIs)
			s.flow(target, s.next)
		}
		if fall && !f.NoNext {
			copy(s.next, in)
			write(s.next, f, f.Next, f.NextIs)
			s.flow(b.end, s.next)
		}
	})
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
		s.flow(int(h.Target), s.next)
	} else if t := &s.a.graph.blocks[s.a.graph.at[h.Target]]; t.rare {
		// Only the registers that the instruction before wrote are others than
		// at the start of the block.
		changed := false
		for _, r := range s.written {
			if r == h.Reg || h.Lasti && r == h.Reg+1 {
				continue
			}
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
