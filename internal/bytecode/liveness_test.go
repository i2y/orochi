package bytecode

import "testing"

func liveAt(in [][]uint64, pc int, r int32) bool {
	return in[pc][uint(r)/64]&(1<<(uint(r)%64)) != 0
}

// TestLiveInRegistersProtectedWrite checks that a write in an instruction of
// a try body ends the old value's life on the path that leaves the
// instruction normally, while a handler that reads the register keeps the old
// value live up to the write. The register compactor's analysis is the same.
func TestLiveInRegistersProtectedWrite(t *testing.T) {
	// 0: r0 = None  1: r2 = bool(r0)  2: goto 0, in a try body (0-2) whose
	// handler (3) returns the exception, r1.
	loop := func(handlerReads int32) *Code {
		return &Code{
			NRegs: 3,
			Instrs: []Instr{
				{Op: OpLoadNone, A: 0},
				{Op: OpToBool, A: 2, B: 0},
				{Op: OpJump, A: 0},
				{Op: OpReturn, A: handlerReads},
			},
			Handlers: []Handler{{Start: 0, End: 3, Target: 3, Reg: 1}},
		}
	}

	co := loop(1)
	exact := LiveInRegisters(co, 0)
	for pc, want := range []bool{false, true, false} {
		if got := liveAt(exact, pc, 0); got != want {
			t.Errorf("exact: r0 live before %d: %v, want %v", pc, got, want)
		}
	}
	compact, _ := compactLiveness(co, 0)
	for pc, want := range []bool{false, true, false} {
		if got := liveAt(compact, pc, 0); got != want {
			t.Errorf("compactor: r0 live before %d: %v, want %v", pc, got, want)
		}
	}

	// A handler that reads r0 sees its old value when the instruction that
	// writes it raises first: r0 is live all through the body.
	co = loop(0)
	exact = LiveInRegisters(co, 0)
	compact, _ = compactLiveness(co, 0)
	for pc := 0; pc < 3; pc++ {
		if !liveAt(exact, pc, 0) {
			t.Errorf("handler reads r0: not live before %d", pc)
		}
		if !liveAt(compact, pc, 0) {
			t.Errorf("compactor: handler reads r0: not live before %d", pc)
		}
	}
}

// TestCompactSharesInProtectedRange checks that temporaries whose lives do
// not overlap share a register inside a protected range, as they do outside
// one: a generator's or a coroutine's whole body is such a range.
func TestCompactSharesInProtectedRange(t *testing.T) {
	// 0: r1 = None  1: r2 = bool(r1)  2: r3 = None  3: r4 = bool(r3)
	// 4: return r4, all in a try body (0-5) whose handler (5) returns the
	// exception, r0.
	co := &Code{
		NRegs: 5,
		Instrs: []Instr{
			{Op: OpLoadNone, A: 1},
			{Op: OpToBool, A: 2, B: 1},
			{Op: OpLoadNone, A: 3},
			{Op: OpToBool, A: 4, B: 3},
			{Op: OpReturn, A: 4},
			{Op: OpReturn, A: 0},
		},
		Handlers: []Handler{{Start: 0, End: 5, Target: 5, Reg: 0}},
	}
	CompactRegisters(co)
	// The exception register stays apart from nothing that the handler
	// needs, and the four temporaries of the body fit in one.
	if co.NRegs > 2 {
		t.Errorf("NRegs = %d after compaction, want at most 2", co.NRegs)
	}
}

// TestCompactSplitsReusedRegisters checks that two operand runs that overlap
// because the compiler used a register again do not keep a code from being
// packed, and that runs which share a value do so in one register.
func TestCompactSplitsReusedRegisters(t *testing.T) {
	// 0-3: r1 to r4 = None  4: r0 = {r1: r2, r3: r4}
	// 5: r3 = None  6: r4 = NULL  7: r5 = r0  8: r9 = r3(r5)  9: return r9
	code := func() *Code {
		return &Code{
			NRegs: 10,
			Instrs: []Instr{
				{Op: OpLoadNone, A: 1},
				{Op: OpLoadNone, A: 2},
				{Op: OpLoadNone, A: 3},
				{Op: OpLoadNone, A: 4},
				{Op: OpBuildMap, A: 0, B: 1, C: 2},
				{Op: OpLoadNone, A: 3},
				{Op: OpLoadNull, A: 4},
				{Op: OpMove, A: 5, B: 0},
				{Op: OpCall, A: 9, B: 3, C: 1},
				{Op: OpReturn, A: 9},
			},
		}
	}
	check := func(co *Code, want int) {
		t.Helper()
		if co.NRegs > want {
			t.Errorf("NRegs = %d after compaction, want at most %d", co.NRegs, want)
		}
		in := co.Instrs
		for i := range int32(4) {
			if in[i].A != in[4].B+i {
				t.Errorf("operand %d of the dict display is in r%d, and the display reads r%d", i, in[i].A, in[4].B+i)
			}
		}
		for i := range int32(3) {
			if in[5+i].A != in[8].B+i {
				t.Errorf("operand %d of the call is in r%d, and the call reads r%d", i, in[5+i].A, in[8].B+i)
			}
		}
		if in[7].B != in[4].A || in[9].A != in[8].A {
			t.Errorf("a value is read from another register than it was written to: %v", in)
		}
	}
	co := code()
	CompactRegisters(co)
	check(co, 4)

	// The call reads the third operand of the display again: the two runs
	// share a value, and all their registers keep their distances.
	co = code()
	co.Instrs[5] = Instr{Op: OpNop}
	co.Instrs[4].A, co.Instrs[7].B = 6, 6
	CompactRegisters(co)
	in := co.Instrs
	if in[8].B != in[2].A || in[2].A != in[4].B+2 {
		t.Errorf("the operand of the display and the call is written to r%d, and read from r%d and r%d", in[2].A, in[4].B+2, in[8].B)
	}
	if co.NRegs >= 10 {
		t.Errorf("NRegs = %d after compaction", co.NRegs)
	}
}

// TestCompactRotatesRegisters checks that the values of a loop do not all pass
// through one register, and that a result takes the place of an operand.
func TestCompactRotatesRegisters(t *testing.T) {
	// for r1 in r0: r0['a']; r0['b'], without the iteration
	code := func(flags int) *Code {
		return &Code{
			Flags:           flags,
			LocalsPlusNames: []string{"d"},
			LocalsPlusKinds: []byte{0},
			Consts:          []Const{{}, {}},
			NRegs:           10,
			Instrs: []Instr{
				{Op: OpLoadConst, A: 1, B: 0},
				{Op: OpGetItem, A: 2, B: 0, C: 1},
				{Op: OpLoadConst, A: 3, B: 1},
				{Op: OpGetItem, A: 4, B: 0, C: 3},
				{Op: OpJumpBackward, A: 0},
			},
		}
	}
	co := code(0)
	CompactRegisters(co)
	in := co.Instrs
	if in[0].A == in[2].A || co.NRegs != 2 {
		t.Errorf("the two keys have r%d and r%d in a frame of %d, want two registers: %v", in[0].A, in[2].A, co.NRegs, in)
	}
	// A dead value in another output register would live while GetItem runs.
	if in[1].A != in[0].A || in[3].A != in[2].A {
		t.Errorf("a result has another register than the key, which ends there: %v", in)
	}
	if in[1].C != in[0].A || in[3].C != in[2].A || in[1].B != 0 || in[3].B != 0 {
		t.Errorf("a value is read from another register than it was written to: %v", in)
	}

	// A generator has the smallest frame, as one is allocated for each.
	co = code(0x20)
	CompactRegisters(co)
	if co.NRegs != 1 {
		t.Errorf("NRegs of a generator = %d after compaction, want 1", co.NRegs)
	}
}

// TestCompactHandlerEntryRegister checks that the register the edge into a
// handler writes the exception to is not shared with a temporary that is
// live at the handler's target, also when the handler never reads the
// exception.
func TestCompactHandlerEntryRegister(t *testing.T) {
	// 0: r1 = None (a temporary the handler returns)  1: r2 = None
	// 2: r3 = bool(r2), protected  3: return r3
	// 4: return r1, the handler, whose exception register r0 nothing reads.
	co := &Code{
		NRegs: 4,
		Instrs: []Instr{
			{Op: OpLoadNone, A: 1},
			{Op: OpLoadNone, A: 2},
			{Op: OpToBool, A: 3, B: 2},
			{Op: OpReturn, A: 3},
			{Op: OpReturn, A: 1},
		},
		Handlers: []Handler{{Start: 2, End: 3, Target: 4, Reg: 0}},
	}
	CompactRegisters(co)
	if co.Handlers[0].Reg == co.Instrs[4].A {
		t.Errorf("the handler's exception register r%d holds the temporary it returns", co.Handlers[0].Reg)
	}
}

// TestLiveInRegistersHandlerEntryWrite checks that the exception register
// does not keep its old temporary alive into a handler: the exceptional edge
// itself writes that register before the handler's first instruction.
func TestLiveInRegistersHandlerEntryWrite(t *testing.T) {
	co := &Code{
		NRegs: 3,
		Instrs: []Instr{
			{Op: OpLoadNone, A: 1}, // 0: r1 has a temporary value
			{Op: OpNop},            // 1: protected; may raise
			{Op: OpLoadNone, A: 0},
			{Op: OpReturn, A: 0},
			{Op: OpToBool, A: 2, B: 1}, // 4: the handler reads the exception
			{Op: OpReturn, A: 2},
		},
		Handlers: []Handler{{Start: 1, End: 2, Target: 4, Reg: 1}},
	}
	exact := LiveInRegisters(co, 0)
	if liveAt(exact, 1, 1) {
		t.Errorf("r1's old value is live into the handler that overwrites it")
	}
}

// TestLiveInOrWrittenRegistersSavedException checks that a sweep may clear
// the register in which PushExcInfo saves the handled exception until that
// instruction has written it: the clean-up handler, which reads it, protects
// PushExcInfo too, but PushExcInfo does not raise. In the handler's body the
// register is live.
func TestLiveInOrWrittenRegistersSavedException(t *testing.T) {
	co := &Code{
		NRegs: 4,
		Instrs: []Instr{
			{Op: OpNop},                  // 0
			{Op: OpNop},                  // 1: protected by the handler at 3
			{Op: OpReturn, A: 2},         // 2
			{Op: OpPushExcInfo, A: 3},    // 3: r3 = the handled exception
			{Op: OpNop},                  // 4: the body, protected like 3
			{Op: OpPopExcept, A: 3},      // 5
			{Op: OpReturn, A: 2},         // 6
			{Op: OpPopExcept, A: 3},      // 7: the clean-up handler
			{Op: OpReraise, A: 1, B: -1}, // 8
		},
		Handlers: []Handler{
			{Start: 1, End: 2, Target: 3, Reg: 0},
			{Start: 3, End: 5, Target: 7, Reg: 1},
		},
	}
	swept, _ := LiveInOrWrittenRegisters(co, 0)
	for pc, want := range []bool{false, false, false, true, true, true, false, true, false} {
		if got := liveAt(swept, pc, 3); got != want {
			t.Errorf("the saved exception r3 is kept at %d: %v, want %v", pc, got, want)
		}
	}
}

// TestForIterIteratorLiveThroughBody checks that a for loop's iterator is
// live in the whole body, also when the body ends in a break or a return and
// no path leads back to the FOR_ITER: CPython keeps the iterator on the
// stack there, and the register compactor must not give its register to a
// temporary of the body.
func TestForIterIteratorLiveThroughBody(t *testing.T) {
	// 0: r0 = None  1: r0 = iter(r0)  2: r1 = next(r0), or go to 6
	// 3: r2 = bool(r1)  4: r3 = bool(r2)  5: return r3 (the body never
	// loops)  6: return r0 (after the loop)
	build := func() *Code {
		return &Code{
			NRegs: 4,
			Instrs: []Instr{
				{Op: OpLoadNone, A: 0},
				{Op: OpGetIter, A: 0, B: 0},
				{Op: OpForIter, A: 1, B: 0, C: 6},
				{Op: OpToBool, A: 2, B: 1},
				{Op: OpToBool, A: 3, B: 2},
				{Op: OpReturn, A: 3},
				{Op: OpReturn, A: 1},
			},
		}
	}
	co := build()
	exact := LiveInRegisters(co, 0)
	for pc, want := range []bool{false, true, true, true, true, true, false} {
		if got := liveAt(exact, pc, 0); got != want {
			t.Errorf("exact: the iterator r0 is live before %d: %v, want %v", pc, got, want)
		}
	}
	compact, _ := compactLiveness(co, 0)
	for pc, want := range []bool{false, true, true, true, true, true, false} {
		if got := liveAt(compact, pc, 0); got != want {
			t.Errorf("compactor: the iterator r0 is live before %d: %v, want %v", pc, got, want)
		}
	}

	// The compactor keeps the iterator's register apart from the registers
	// the body writes.
	CompactRegisters(co)
	for pc := 3; pc <= 4; pc++ {
		if co.Instrs[pc].A == co.Instrs[2].B {
			t.Errorf("the body's instruction %d writes r%d, the register of the iterator", pc, co.Instrs[pc].A)
		}
	}
	if co.Instrs[2].A == co.Instrs[2].B {
		t.Errorf("FOR_ITER writes its item into r%d, the register of the iterator", co.Instrs[2].A)
	}
}

// TestForIterIteratorOnlyInBody checks that a for loop's iterator is live in
// the instructions of the body only: the blocks of an outer loop can lie
// between the FOR_ITER and its exit, and a part of the body can be reached from
// an exception handler only.
func TestForIterIteratorOnlyInBody(t *testing.T) {
	for _, tc := range []struct {
		name string
		co   *Code
		want []bool
	}{
		{"a block of the loop around it", &Code{
			NRegs: 6,
			Instrs: []Instr{
				{Op: OpLoadNone, A: 5},
				{Op: OpToBool, A: 1, B: 5},
				{Op: OpJumpIfFalse, A: 1, B: 8},
				{Op: OpLoadNone, A: 0},
				{Op: OpGetIter, A: 0, B: 0},
				{Op: OpForIter, A: 2, B: 0, C: 10},
				{Op: OpToBool, A: 3, B: 2},
				{Op: OpJumpBackward, A: 5},
				{Op: OpToBool, A: 4, B: 5}, // the rest of the outer loop
				{Op: OpJumpBackward, A: 1},
				{Op: OpJumpBackward, A: 1},
			},
		}, []bool{false, false, false, false, true, true, true, true, false, false, false}},
		{"a handler in the body", &Code{
			NRegs: 6,
			Instrs: []Instr{
				{Op: OpLoadNone, A: 0},
				{Op: OpGetIter, A: 0, B: 0},
				{Op: OpForIter, A: 1, B: 0, C: 7},
				{Op: OpToBool, A: 2, B: 1},
				{Op: OpReturn, A: 2},
				{Op: OpToBool, A: 3, B: 1}, // after the handler
				{Op: OpReturn, A: 3},
				{Op: OpLoadNone, A: 2},
				{Op: OpReturn, A: 2},
				{Op: OpPushExcInfo, A: 4, B: 5},
				{Op: OpPopExcept, A: 4},
				{Op: OpJumpBackward, A: 5},
			},
			Handlers: []Handler{{Start: 3, End: 4, Target: 9, Reg: 5}},
		}, []bool{false, true, true, true, true, true, true, false, false, true, true, true}},
		{"an except clause at the end of the code that leaves the loop", &Code{
			NRegs: 7,
			Instrs: []Instr{
				{Op: OpLoadNone, A: 0},
				{Op: OpGetIter, A: 0, B: 0},
				{Op: OpForIter, A: 1, B: 0, C: 5},
				{Op: OpToBool, A: 2, B: 1},
				{Op: OpJumpBackward, A: 2},
				{Op: OpLoadNone, A: 2},
				{Op: OpReturn, A: 2},
				{Op: OpPushExcInfo, A: 4, B: 5},
				{Op: OpLoadNone, A: 3},
				{Op: OpPopExcept, A: 4},
				{Op: OpLoadNull, A: 0},
				{Op: OpLoadNone, A: 3}, // after the loop
				{Op: OpReturn, A: 3},
				{Op: OpPopExcept, A: 4},
				{Op: OpReraise, A: 5, B: -1},
			},
			Handlers: []Handler{{Start: 3, End: 4, Target: 7, Reg: 5}, {Start: 7, End: 9, Target: 13, Reg: 5}},
		}, []bool{false, true, true, true, true, false, false, true, true, true, true, false, false, true, true}},
		{"a handler around the loop", &Code{
			NRegs: 7,
			Instrs: []Instr{
				{Op: OpLoadNone, A: 0},
				{Op: OpGetIter, A: 0, B: 0},
				{Op: OpForIter, A: 1, B: 0, C: 5},
				{Op: OpToBool, A: 2, B: 1},
				{Op: OpJumpBackward, A: 2},
				{Op: OpLoadNone, A: 2},
				{Op: OpReturn, A: 2},
				{Op: OpPushExcInfo, A: 4, B: 5},
				{Op: OpLoadNone, A: 3},
				{Op: OpPopExcept, A: 4},
				{Op: OpReturn, A: 3},
			},
			Handlers: []Handler{{Start: 2, End: 5, Target: 7, Reg: 5}},
		}, []bool{false, true, true, true, true, false, false, false, false, false, false}},
	} {
		live := LiveInRegisters(tc.co, 0)
		for pc, want := range tc.want {
			if got := liveAt(live, pc, 0); got != want {
				t.Errorf("%s: the iterator r0 is live before %d: %v, want %v", tc.name, pc, got, want)
			}
		}
	}
}
