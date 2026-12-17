package bytecode

import (
	"fmt"
	"math/rand"
	"runtime"
	"testing"
)

// refMemory is the memory of the reference analysis.
type refMemory struct {
	in, scratch                            []uint64
	reached                                []bool
	cover, entryNext, queue, reads, writes []int32
}

// validateDefiniteAssignmentRef is the analysis of validateDefiniteAssignment
// with a state for every instruction, which the one with a state for every
// block must give the verdicts of.
func validateDefiniteAssignmentRef(co *Code) error {
	n := len(co.Instrs)
	locals := len(co.LocalsPlusNames)
	total := locals + co.NRegs
	words := (total + 63) / 64
	m := new(refMemory)
	// The state on entry of each instruction, words words from pc*words,
	// written when a path first reaches it, and whether one did.
	in := resize(m.in, n*words)
	clear(in[:words])
	reached := resize(m.reached, n)
	clear(reached)
	scratch := resize(m.scratch, words)
	m.in, m.reached, m.scratch = in, reached, scratch
	// The handler that covers each instruction (validate checked that the
	// ranges do not overlap), and the handlers whose target each instruction
	// is, chained through entryNext.
	cover := resize(m.cover, 2*n)
	m.cover = cover
	entry := cover[n:]
	cover = cover[:n]
	for i := range cover {
		cover[i], entry[i] = -1, -1
	}
	entryNext := resize(m.entryNext, len(co.Handlers))
	m.entryNext = entryNext
	for i, h := range co.Handlers {
		for pc := h.Start; pc < h.End; pc++ {
			cover[pc] = int32(i)
		}
		entryNext[i] = entry[h.Target]
		entry[h.Target] = int32(i)
	}
	isTemp := func(r int32) bool { return int(r) >= locals && int(r) < total }
	reads, writes := m.reads[:0], m.writes[:0]
	reached[0] = true
	queue := append(m.queue[:0], 0)
	defer func() { m.queue, m.reads, m.writes = queue, reads, writes }()
	for head := 0; head < len(queue); head++ {
		pc := int(queue[head])
		state := scratch
		copy(state, in[pc*words:(pc+1)*words])
		// At a handler target the vm first writes the exception and optionally lasti.
		for i := entry[pc]; i >= 0; i = entryNext[i] {
			h := &co.Handlers[i]
			setBit(state, h.Reg)
			if h.Lasti {
				setBit(state, h.Reg+1)
			}
		}
		reads, writes = appendRegEffects(reads[:0], writes[:0], co, co.Instrs[pc])
		for _, r := range reads {
			if isTemp(r) && !hasBit(state, r) {
				return fmt.Errorf("bytecode: instruction %d (%s): temporary register r%d read before assignment", pc, co.Instrs[pc].Op, r)
			}
		}
		for _, r := range writes {
			if int(r) >= 0 && int(r) < total {
				setBit(state, r)
			}
		}
		ins := &co.Instrs[pc]
		// The successors: a jump's target, the next instruction, and the
		// handler.
		var succ [3]int
		k := 0
		target := -1
		fall := true
		switch ins.Op {
		case OpJump, OpJumpBackward:
			target = int(ins.A)
			fall = false
		case OpJumpIfTrue, OpJumpIfFalse, OpJumpIfNone, OpJumpIfNotNone:
			target = int(ins.B)
		case OpForIter:
			target = int(ins.C)
		case OpSend:
			target = int(ins.C)
		case OpReturn, OpRaise, OpReraise:
			fall = false
		}
		if target >= 0 && target < n {
			succ[k], k = target, k+1
		}
		if fall && pc+1 < n {
			succ[k], k = pc+1, k+1
		}
		// An exception at any covered instruction may enter its handler. This
		// conservative edge is exactly the path validate must account for.
		if h := cover[pc]; h >= 0 {
			succ[k], k = int(co.Handlers[h].Target), k+1
		}
		for _, q := range succ[:k] {
			if q >= n {
				continue
			}
			qin := in[q*words : (q+1)*words]
			if !reached[q] {
				reached[q] = true
				copy(qin, state)
				queue = append(queue, int32(q))
			} else if intersectInto(qin, state) {
				// If the intersection lost bits, successors need the narrower input.
				queue = append(queue, int32(q))
			}
		}
	}
	return nil
}

// randomFlowCode makes code of n instructions with jumps, loops, handlers and
// reads of registers that may not have been written.
func randomFlowCode(rng *rand.Rand, n, nregs int) *Code {
	co := &Code{Name: "r", QualName: "r", Filename: "r", NRegs: nregs,
		Consts: []Const{{Kind: ConstInt, Int: 1}}, Names: []string{"x"},
		LocalsPlusNames: []string{"a"}, LocalsPlusKinds: []byte{0}}
	reg := func() int32 { return int32(rng.Intn(nregs + 1)) }
	// Mostly writes, so that most programs are valid and the reads of the
	// others fail on few paths.
	for pc := 0; pc < n; pc++ {
		var in Instr
		switch r := rng.Intn(16); {
		case r < 6:
			in = Instr{Op: OpLoadConst, A: reg()}
		case r < 8:
			in = Instr{Op: OpMove, A: reg(), B: reg()}
		case r < 9:
			in = Instr{Op: OpAdd, A: reg(), B: reg(), C: reg()}
		case r < 11:
			in = Instr{Op: OpJumpIfTrue, A: reg(), B: int32(rng.Intn(n))}
		case r < 12:
			in = Instr{Op: OpJump, A: int32(rng.Intn(n))}
		case r < 13:
			in = Instr{Op: OpForIter, A: reg(), B: reg(), C: int32(rng.Intn(n))}
		case r < 14:
			in = Instr{Op: OpReturn, A: reg()}
		case r < 15:
			in = Instr{Op: OpRaise, A: reg()}
		default:
			in = Instr{Op: OpNop}
		}
		co.Instrs = append(co.Instrs, in)
		co.Positions = append(co.Positions, Position{Line: 1})
	}
	for pc := 0; pc < n; {
		if rng.Intn(6) == 0 {
			end := pc + 1 + rng.Intn(8)
			if end > n {
				end = n
			}
			co.Handlers = append(co.Handlers, Handler{Start: int32(pc), End: int32(end), Target: int32(rng.Intn(n)),
				Reg: int32(1 + rng.Intn(nregs-1)), Lasti: rng.Intn(2) == 0})
			pc = end
		} else {
			pc++
		}
	}
	return co
}

func TestDefiniteAssignmentMatchesPerInstructionAnalysis(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	accepted, rejected := 0, 0
	for i := 0; i < 20000; i++ {
		n := 2 + rng.Intn(40)
		co := randomFlowCode(rng, n, 2+rng.Intn(10))
		// A handler's lasti register is the one after Reg.
		for j := range co.Handlers {
			if co.Handlers[j].Lasti && int(co.Handlers[j].Reg)+1 >= len(co.LocalsPlusNames)+co.NRegs {
				co.Handlers[j].Lasti = false
			}
		}
		want := validateDefiniteAssignmentRef(co)
		got := validateDefiniteAssignment(co)
		if (want == nil) != (got == nil) {
			t.Fatalf("case %d: the per-instruction analysis says %v, the per-block one says %v\n%+v\n%+v", i, want, got, co.Instrs, co.Handlers)
		}
		if want == nil {
			accepted++
		} else {
			rejected++
		}
	}
	if accepted < 1000 || rejected < 1000 {
		t.Fatalf("the cases are lopsided: %d accepted, %d rejected", accepted, rejected)
	}
}

// A straight line of a million instructions over many registers holds one
// state, not one for each instruction: this is the shape of a display with
// tens of thousands of items.
func TestDefiniteAssignmentMemoryDoesNotGrowWithInstructionsTimesRegisters(t *testing.T) {
	const n, nregs = 200000, 3000
	co := &Code{Name: "r", QualName: "r", Filename: "r", NRegs: nregs}
	for pc := 0; pc < n; pc++ {
		co.Instrs = append(co.Instrs, Instr{Op: OpLoadConst, A: int32(pc % nregs)})
		co.Positions = append(co.Positions, Position{Line: 1})
	}
	co.Instrs = append(co.Instrs, Instr{Op: OpReturn, A: 0})
	co.Positions = append(co.Positions, Position{Line: 1})
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	if err := validateDefiniteAssignment(co); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	// A state for every instruction would be 200000 * 47 words, 75 MB.
	if got := after.TotalAlloc - before.TotalAlloc; got > 8<<20 {
		t.Fatalf("validateDefiniteAssignment allocated %d bytes for %d instructions over %d registers", got, n, nregs)
	}
}
