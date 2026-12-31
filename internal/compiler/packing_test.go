package compiler

import (
	"fmt"
	"slices"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// checkPacking returns what is wrong with after, the code of before with fewer
// registers: an instruction or a handler that finds another value in a register
// than before. It follows every path, those of the exceptions too, and keeps for
// each instruction the registers of before whose value is still in their
// register of after. It does not use the liveness that CompactRegisters goes by.
func checkPacking(before, after *bytecode.Code) error {
	n, locals := len(before.Instrs), len(before.LocalsPlusNames)
	if len(after.Instrs) != n || len(after.Handlers) != len(before.Handlers) {
		return fmt.Errorf("%d instructions and %d handlers, not %d and %d", len(after.Instrs), len(after.Handlers), n, len(before.Handlers))
	}
	// to is where each temporary of before is in after.
	to := make([]int32, before.NRegs)
	for i := range to {
		to[i] = -1
	}
	same := func(b, a []int32, where string) error {
		if len(a) != len(b) {
			return fmt.Errorf("%s: registers %v, not as many as %v", where, a, b)
		}
		for i, r := range b {
			if int(r) < locals {
				if a[i] != r {
					return fmt.Errorf("%s: the local %d is now %d", where, r, a[i])
				}
				continue
			}
			t, x := &to[int(r)-locals], a[i]-int32(locals)
			if x < 0 || int(x) >= after.NRegs || *t >= 0 && *t != x {
				return fmt.Errorf("%s: r%d is r%d, and r%d elsewhere", where, int(r)-locals, x, *t)
			}
			*t = x
		}
		return nil
	}
	temps := func(regs []int32) []int32 {
		return slices.DeleteFunc(regs, func(r int32) bool { return int(r) < locals })
	}
	reads, writes := make([][]int32, n), make([][]int32, n)
	for pc := range n {
		br, bw := bytecode.RegEffects(before, before.Instrs[pc])
		ar, aw := bytecode.RegEffects(after, after.Instrs[pc])
		if err := same(slices.Concat(br, bw), slices.Concat(ar, aw), fmt.Sprintf("instruction %d", pc)); err != nil {
			return err
		}
		reads[pc], writes[pc] = temps(br), temps(bw)
	}
	entry := make([][]int32, len(before.Handlers))
	hs := make([][]int, n)
	for i, h := range before.Handlers {
		b, a := []int32{h.Reg}, []int32{after.Handlers[i].Reg}
		if h.Lasti {
			b, a = append(b, h.Reg+1), append(a, a[0]+1)
		}
		if err := same(b, a, fmt.Sprintf("handler %d", i)); err != nil {
			return err
		}
		entry[i] = temps(b)
		for pc := h.Start; pc < h.End; pc++ {
			hs[pc] = append(hs[pc], i)
		}
	}
	// in has the temporaries of before that are in each register of after.
	in := make([][]int32, after.NRegs)
	for r, x := range to {
		if x >= 0 {
			in[x] = append(in[x], int32(r))
		}
	}
	lost := make([][]uint64, n) // the temporaries whose value is gone before each instruction
	seen := make([]bool, n)
	todo := []int{0}
	words := (before.NRegs + 63) / 64
	seen[0], lost[0] = true, make([]uint64, words)
	flow := func(q int, state []uint64) {
		if lost[q] == nil {
			lost[q] = make([]uint64, words)
		}
		changed := !seen[q]
		for i, w := range state {
			if w&^lost[q][i] != 0 {
				lost[q][i] |= w
				changed = true
			}
		}
		if changed {
			seen[q] = true
			todo = append(todo, q)
		}
	}
	write := func(state []uint64, regs []int32) {
		for _, r := range regs {
			v := int(r) - locals
			for _, o := range in[to[v]] {
				state[o/64] |= 1 << (o % 64)
			}
		}
		for _, r := range regs {
			v := int(r) - locals
			state[v/64] &^= 1 << (v % 64)
		}
	}
	for len(todo) != 0 {
		pc := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, r := range reads[pc] {
			if v := int(r) - locals; lost[pc][v/64]&(1<<(v%64)) != 0 {
				return fmt.Errorf("instruction %d (%v): r%d (r%d now) has another value, one of %v", pc, before.Instrs[pc].Op, v, to[v], in[to[v]])
			}
		}
		done := slices.Clone(lost[pc])
		write(done, writes[pc])
		ins := &before.Instrs[pc]
		target, fall := bytecode.ControlFlow(ins)
		if target >= 0 {
			if ins.Op.Base() == bytecode.OpForIter { // an iterator that is exhausted writes no item
				flow(target, lost[pc])
			}
			flow(target, done)
		}
		if fall {
			flow(pc+1, done)
		}
		for _, h := range hs[pc] {
			for _, state := range [][]uint64{lost[pc], done} {
				state = slices.Clone(state)
				write(state, entry[h])
				flow(int(before.Handlers[h].Target), state)
			}
		}
	}
	return nil
}

// TestCheckPacking: checkPacking finds a register that is in use twice, also when
// only the path through a handler needs its value.
func TestCheckPacking(t *testing.T) {
	// 0: r1 = None  1: r2 = None  2: r3 = [r1, r2]  3: return r3
	// 4: return r1, the handler of instruction 2 with the exception in r0
	before := &bytecode.Code{NRegs: 4, Instrs: []bytecode.Instr{
		{Op: bytecode.OpLoadNone, A: 1},
		{Op: bytecode.OpLoadNone, A: 2},
		{Op: bytecode.OpBuildList, A: 3, B: 1, C: 2},
		{Op: bytecode.OpReturn, A: 3},
		{Op: bytecode.OpReturn, A: 1},
	}, Handlers: []bytecode.Handler{{Start: 2, End: 3, Target: 4, Reg: 0}}}
	for _, tc := range []struct {
		name string
		to   [4]int32
		ok   bool
	}{
		{"as before", [4]int32{0, 1, 2, 3}, true},
		{"the list in place of its second item", [4]int32{0, 1, 2, 2}, true},
		{"the exception in place of the second item", [4]int32{2, 1, 2, 0}, true},
		{"the exception in place of what the handler returns", [4]int32{1, 1, 2, 0}, false},
	} {
		after := *before
		after.Instrs, after.Handlers = slices.Clone(before.Instrs), slices.Clone(before.Handlers)
		for i := range after.Instrs {
			in := &after.Instrs[i]
			in.A = tc.to[in.A]
			if in.Op == bytecode.OpBuildList {
				in.B = tc.to[in.B]
			}
		}
		after.Handlers[0].Reg = tc.to[0]
		if err := checkPacking(before, &after); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}
