// Translated from CPython 3.15.3 Python/flowgraph.c: the control-flow and
// line-number cleanup passes, adapted to orochi's register instruction
// sequence.
//
// orochi: CPython mutates a graph of basic blocks in place. The register
// sequence is linear, so transformations that delete instructions compact it
// and retarget jumps and exception-table entries. The passes preserve the
// observable control-flow decisions of the C passes rather than C's pointer
// structure.

package compiler

import (
	"github.com/i2y/orochi/internal/bytecode"
)

func isUnconditionalJump(op bytecode.Op) bool {
	return op == bytecode.OpJump || op == bytecode.OpJumpBackward
}
func isConditionalJump(op bytecode.Op) bool {
	return op == bytecode.OpJumpIfTrue || op == bytecode.OpJumpIfFalse || op == bytecode.OpJumpIfNone || op == bytecode.OpJumpIfNotNone
}
func isJumpOp(op bytecode.Op) bool {
	return isUnconditionalJump(op) || isConditionalJump(op) || op == bytecode.OpForIter || op == bytecode.OpSend
}
func isScopeExit(op bytecode.Op) bool {
	return op == bytecode.OpReturn || op == bytecode.OpRaise || op == bytecode.OpReraise
}
func noFallthrough(op bytecode.Op) bool { return isUnconditionalJump(op) || isScopeExit(op) }

func jumpTarget(in bytecode.Instr) (int32, bool) {
	switch in.Op {
	case bytecode.OpJump, bytecode.OpJumpBackward:
		return in.A, true
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		return in.B, true
	case bytecode.OpForIter, bytecode.OpSend:
		return in.C, true
	}
	return 0, false
}

func constTruth(c bytecode.Const) (bool, bool) {
	switch c.Kind {
	case bytecode.ConstNone:
		return false, true
	case bytecode.ConstEllipsis, bytecode.ConstCode:
		return true, true
	case bytecode.ConstBool:
		return c.Bool, true
	case bytecode.ConstInt:
		if c.Big != nil {
			return c.Big.Sign() != 0, true
		}
		return c.Int != 0, true
	case bytecode.ConstFloat:
		return c.Float != 0, true
	case bytecode.ConstComplex:
		return c.Float != 0 || c.Imag != 0, true
	case bytecode.ConstStr, bytecode.ConstBytes:
		return len(c.Str) != 0, true
	case bytecode.ConstTuple, bytecode.ConstFrozenset:
		return len(c.Items) != 0, true
	case bytecode.ConstSlice:
		return true, true
	}
	return false, false
}

// blockLeaders marks the instructions that start a basic block: the first,
// every jump target, the instruction after an instruction that does not fall
// through, and the bounds of every exception-table range (where C's SETUP_*
// and POP_BLOCK pseudo-instructions split blocks).
func blockLeaders(instrs []bytecode.Instr, handlers []bytecode.Handler) []bool {
	n := len(instrs)
	leader := make([]bool, n)
	if n != 0 {
		leader[0] = true
	}
	for i, in := range instrs {
		if t, ok := jumpTarget(in); ok && int(t) >= 0 && int(t) < n {
			leader[t] = true
		}
		if (noFallthrough(in.Op) || isJumpOp(in.Op)) && i+1 < n {
			leader[i+1] = true
		}
	}
	for _, h := range handlers {
		for _, x := range []int32{h.Start, h.End, h.Target} {
			if int(x) > 0 && int(x) < n {
				leader[x] = true
			}
		}
	}
	return leader
}

// foldConstantConditionalJumps is the conditional-jump part of
// basicblock_optimize_load_const. In the register sequence the jump names the
// value register explicitly; the constant load and the jump must be adjacent
// in one basic block, as C looks at the next instruction of the same block
// only. A jump that is itself a jump target is reached with other values.
func foldConstantConditionalJumps(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler, consts []bytecode.Const) {
	leader := blockLeaders(instrs, handlers)
	for i := 0; i+1 < len(instrs); i++ {
		if leader[i+1] {
			continue
		}
		in := &instrs[i]
		truth, ok := false, false
		switch in.Op {
		case bytecode.OpLoadConst:
			if int(in.B) >= 0 && int(in.B) < len(consts) {
				truth, ok = constTruth(consts[in.B])
			}
		case bytecode.OpLoadInt:
			truth, ok = in.B != 0, true
		case bytecode.OpLoadNone:
			truth, ok = false, true
		}
		if !ok {
			continue
		}
		j := &instrs[i+1]
		if j.A != in.A || (j.Op != bytecode.OpJumpIfFalse && j.Op != bytecode.OpJumpIfTrue) {
			continue
		}
		// orochi: unlike CPython's POP_JUMP, the register jump does not consume
		// the value. Boolean operators use the same register as their result, so
		// the load itself must remain even when the branch outcome is constant.
		jumpIfTrue := j.Op == bytecode.OpJumpIfTrue
		if truth == jumpIfTrue {
			j.Op = bytecode.OpJump
			j.A, j.B, j.C = j.B, 0, 0
		} else {
			j.Op = bytecode.OpNop
			j.A, j.B, j.C = 0, 0, 0
		}
	}
}

// removeUnreachable translates remove_unreachable for a linear sequence. The
// exception table contributes edges to handler targets, as block pushes do in
// CPython's CFG.
func removeUnreachable(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	n := len(instrs)
	if n == 0 {
		return instrs, positions, handlers
	}
	reachable := make([]bool, n)
	queue := []int{0}
	reachable[0] = true
	// A handler is reachable when any instruction in its protected interval is.
	// Recompute the seed set until the reachable closure is stable.
	for changed := true; changed; {
		changed = false
		for len(queue) != 0 {
			pc := queue[0]
			queue = queue[1:]
			in := instrs[pc]
			if target, ok := jumpTarget(in); ok && int(target) >= 0 && int(target) < n && !reachable[target] {
				reachable[target] = true
				queue = append(queue, int(target))
				changed = true
			}
			if !noFallthrough(in.Op) && pc+1 < n && !reachable[pc+1] {
				reachable[pc+1] = true
				queue = append(queue, pc+1)
				changed = true
			}
		}
		for _, h := range handlers {
			any := false
			for pc := int(h.Start); pc < int(h.End) && pc < n; pc++ {
				if pc >= 0 && reachable[pc] {
					any = true
					break
				}
			}
			if any && int(h.Target) >= 0 && int(h.Target) < n && !reachable[h.Target] {
				reachable[h.Target] = true
				queue = append(queue, int(h.Target))
				changed = true
			}
		}
	}
	oldToNew := make([]int32, n)
	kept := make([]bool, n)
	newInstrs := make([]bytecode.Instr, 0, n)
	newPositions := make([]bytecode.Position, 0, n)
	for i := range instrs {
		if reachable[i] {
			oldToNew[i] = int32(len(newInstrs))
			kept[i] = true
			newInstrs = append(newInstrs, instrs[i])
			newPositions = append(newPositions, positions[i])
		} else {
			oldToNew[i] = -1
		}
	}
	// Rewrite jump targets. A reachable jump to a deleted target should not be
	// possible once all control-flow edges are seeding reachability; fall back
	// to the next kept instruction only as a safety net.
	for i := range newInstrs {
		for _, field := range []int{0, 1, 2} {
			kinds := bytecode.OperandKinds[newInstrs[i].Op]
			if kinds[field] != bytecode.OperandJump {
				continue
			}
			var old int32
			switch field {
			case 0:
				old = newInstrs[i].A
			case 1:
				old = newInstrs[i].B
			case 2:
				old = newInstrs[i].C
			}
			if int(old) < 0 || int(old) >= n {
				continue
			}
			nt := oldToNew[old]
			if nt < 0 {
				for j := int(old) + 1; j < n; j++ {
					if kept[j] {
						nt = oldToNew[j]
						break
					}
				}
			}
			switch field {
			case 0:
				newInstrs[i].A = nt
			case 1:
				newInstrs[i].B = nt
			case 2:
				newInstrs[i].C = nt
			}
		}
	}
	var newHandlers []bytecode.Handler
	for _, h := range handlers {
		first, last := -1, -1
		for pc := int(h.Start); pc < int(h.End) && pc < n; pc++ {
			if pc >= 0 && kept[pc] {
				if first < 0 {
					first = pc
				}
				last = pc
			}
		}
		if first < 0 || int(h.Target) >= n || !kept[h.Target] {
			continue
		}
		newHandlers = append(newHandlers, bytecode.Handler{
			Start: oldToNew[first], End: oldToNew[last] + 1, Target: oldToNew[h.Target], Reg: h.Reg, Lasti: h.Lasti,
		})
	}
	return newInstrs, newPositions, newHandlers
}

type lineBlock struct {
	start, end int
	preds      int
}

func splitLineBlocks(instrs []bytecode.Instr, handlers []bytecode.Handler) []lineBlock {
	n := len(instrs)
	leader := blockLeaders(instrs, handlers)
	var blocks []lineBlock
	for i := 0; i < n; {
		j := i + 1
		for j < n && !leader[j] {
			j++
		}
		blocks = append(blocks, lineBlock{start: i, end: j})
		i = j
	}
	blockAt := make([]int, n)
	for bi, b := range blocks {
		for pc := b.start; pc < b.end; pc++ {
			blockAt[pc] = bi
		}
	}
	for bi, b := range blocks {
		last := instrs[b.end-1]
		if t, ok := jumpTarget(last); ok && int(t) >= 0 && int(t) < n {
			blocks[blockAt[t]].preds++
		}
		if !noFallthrough(last.Op) && b.end < n {
			blocks[blockAt[b.end]].preds++
		}
		_ = bi
	}
	// CPython's CFG has an explicit block-push edge for every protected
	// interval. orochi records the interval only in the exception table, but
	// the edge still counts as a predecessor for line propagation and exit
	// duplication.
	for _, h := range handlers {
		if h.Target >= 0 && int(h.Target) < n {
			blocks[blockAt[h.Target]].preds++
		}
	}
	return blocks
}

func blockHasNoLineno(positions []bytecode.Position, b lineBlock) bool {
	for pc := b.start; pc < b.end; pc++ {
		if positions[pc].Line >= 0 {
			return false
		}
	}
	return true
}

// propagateLineNumbers translates propagate_line_numbers. It copies a missing
// line from the preceding instruction in a block, and across a fallthrough or
// jump edge when the successor block has one predecessor.
func propagateLineNumbers(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler) {
	blocks := splitLineBlocks(instrs, handlers)
	handlerTarget := make([]bool, len(instrs))
	for _, h := range handlers {
		if h.Target >= 0 && int(h.Target) < len(instrs) {
			handlerTarget[h.Target] = true
		}
	}
	blockAt := make([]int, len(instrs))
	for bi, b := range blocks {
		for pc := b.start; pc < b.end; pc++ {
			blockAt[pc] = bi
		}
	}
	for _, b := range blocks {
		prev := bytecode.Position{Line: -1, EndLine: -1, Col: -1, EndCol: -1}
		for pc := b.start; pc < b.end; pc++ {
			if positions[pc].Line < 0 {
				positions[pc] = prev
			} else {
				prev = positions[pc]
			}
		}
		last := instrs[b.end-1]
		if !noFallthrough(last.Op) && b.end < len(instrs) {
			nb := blockAt[b.end]
			if blocks[nb].preds == 1 && positions[b.end].Line < 0 && !handlerTarget[b.end] {
				positions[b.end] = prev
			}
		}
		if t, ok := jumpTarget(last); ok && int(t) >= 0 && int(t) < len(instrs) {
			tb := blockAt[t]
			if blocks[tb].preds == 1 && positions[t].Line < 0 && !handlerTarget[t] {
				positions[t] = prev
			}
		}
	}
}

// removeRedundantNops translates basicblock_remove_redundant_nops. It also
// compacts the sequence once, because orochi does not retain NOP-only gaps as
// CPython's cfg blocks do. Positions of surviving instructions are unchanged.
func removeRedundantNops(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	blocks := splitLineBlocks(instrs, handlers)
	isTarget := make([]bool, len(instrs))
	for _, in := range instrs {
		if t, ok := jumpTarget(in); ok && int(t) >= 0 && int(t) < len(instrs) {
			isTarget[t] = true
		}
	}
	remove := make([]bool, len(instrs))
	for bi, b := range blocks {
		prevLine := int32(-1)
		for pc := b.start; pc < b.end; pc++ {
			line := positions[pc].Line
			if instrs[pc].Op == bytecode.OpNop && instrs[pc].Flags&bytecode.InstrFlagReturnGenerator != 0 {
				// RETURN_GENERATOR, which is no NOP in C, as the RESUME
				// after it is none.
				continue
			}
			if instrs[pc].Op == bytecode.OpNop {
				if line < 0 || prevLine == line {
					remove[pc] = true
				} else if pc+1 < b.end {
					nextLine := positions[pc+1].Line
					if nextLine == line {
						remove[pc] = true
					} else if nextLine < 0 {
						// A line-bearing NOP that is itself a jump target is
						// the line boundary for the edge that enters it. Moving
						// its line onto the next instruction would also manufacture
						// that boundary on edges that bypass the NOP (notably the
						// shared cleanup exits of except* handlers).
						if !isTarget[pc] {
							positions[pc+1] = positions[pc]
							remove[pc] = true
						}
					}
				} else if bi+1 < len(blocks) {
					nb := blocks[bi+1]
					nextLine := int32(-1)
					for npc := nb.start; npc < nb.end; npc++ {
						if instrs[npc].Op == bytecode.OpNop && positions[npc].Line < 0 {
							continue
						}
						nextLine = positions[npc].Line
						break
					}
					if nextLine == line {
						remove[pc] = true
					}
				}
			}
			if !remove[pc] {
				prevLine = line
			}
		}
	}
	return compactInstructions(instrs, positions, handlers, remove)
}

func compactInstructions(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler, remove []bool) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	n := len(instrs)
	oldToNew := make([]int32, n)
	outI := make([]bytecode.Instr, 0, n)
	outP := make([]bytecode.Position, 0, n)
	for i := range instrs {
		if remove[i] {
			oldToNew[i] = -1
			continue
		}
		oldToNew[i] = int32(len(outI))
		outI = append(outI, instrs[i])
		outP = append(outP, positions[i])
	}
	mapTarget := func(t int32) int32 {
		if int(t) < 0 || int(t) >= n {
			return t
		}
		if x := oldToNew[t]; x >= 0 {
			return x
		}
		for j := int(t); j < n; j++ {
			if !remove[j] {
				return oldToNew[j]
			}
		}
		return int32(len(outI))
	}
	for i := range outI {
		kinds := bytecode.OperandKinds[outI[i].Op]
		for field := 0; field < 3; field++ {
			if kinds[field] != bytecode.OperandJump {
				continue
			}
			switch field {
			case 0:
				outI[i].A = mapTarget(outI[i].A)
			case 1:
				outI[i].B = mapTarget(outI[i].B)
			case 2:
				outI[i].C = mapTarget(outI[i].C)
			}
		}
	}
	var outH []bytecode.Handler
	for _, h := range handlers {
		first, last := -1, -1
		for pc := int(h.Start); pc < int(h.End) && pc < n; pc++ {
			if pc >= 0 && !remove[pc] {
				if first < 0 {
					first = pc
				}
				last = pc
			}
		}
		if first < 0 {
			continue
		}
		outH = append(outH, bytecode.Handler{Start: oldToNew[first], End: oldToNew[last] + 1, Target: mapTarget(h.Target), Reg: h.Reg, Lasti: h.Lasti})
	}
	return outI, outP, outH
}

// removeRedundantJumpInstructions translates remove_redundant_jumps: an
// unconditional jump whose target is the next non-empty instruction in normal
// order is redundant. At this stage NOPs are the gaps left by optimization.
func removeRedundantJumpInstructions(instrs []bytecode.Instr, positions []bytecode.Position) int {
	changes := 0
	nextNonNop := func(at int) int {
		for at < len(instrs) && instrs[at].Op == bytecode.OpNop && positions[at].Line < 0 {
			at++
		}
		return at
	}
	for i := range instrs {
		if !isUnconditionalJump(instrs[i].Op) {
			continue
		}
		target := int(instrs[i].A)
		if target < 0 || target >= len(instrs) {
			continue
		}
		target = nextNonNop(target)
		next := nextNonNop(i + 1)
		if target == next {
			instrs[i].Op = bytecode.OpNop
			instrs[i].A, instrs[i].B, instrs[i].C = 0, 0, 0
			changes++
		}
	}
	return changes
}

// removeRedundantNopsAndJumps translates remove_redundant_nops_and_jumps.
func removeRedundantNopsAndJumps(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	for {
		before := len(instrs)
		instrs, positions, handlers = removeRedundantNops(instrs, positions, handlers)
		jumpChanges := removeRedundantJumpInstructions(instrs, positions)
		if len(instrs) == before && jumpChanges == 0 {
			break
		}
		if jumpChanges == 0 {
			// NOP removal alone may expose another redundant jump, but it cannot
			// expose another removable NOP; continue once more to notice that jump.
			continue
		}
	}
	return instrs, positions, handlers
}

// copyScalarReadFields are the scalar register operands into which copy
// propagation may substitute. Instructions whose operands are the base of
// a contiguous run are deliberately absent: replacing one member of the
// run would change the relative layout the instruction depends on.
func copyScalarReadFields(op bytecode.Op) (a, b, c bool) {
	switch op {
	case bytecode.OpMove,
		bytecode.OpNegative, bytecode.OpPositive, bytecode.OpInvert, bytecode.OpNot, bytecode.OpToBool:
		return false, true, false
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone,
		bytecode.OpStoreName, bytecode.OpStoreGlobal, bytecode.OpStoreDeref,
		bytecode.OpDeleteAttr, bytecode.OpReturn:
		return true, false, false
	case bytecode.OpStoreAttr:
		return true, false, true
	case bytecode.OpListAppend, bytecode.OpSetAdd:
		return true, true, false
	case bytecode.OpMapAdd:
		return true, true, true
	case bytecode.OpLoadAttr, bytecode.OpLoadMethod, bytecode.OpBinarySlice:
		// OpBinarySlice's C is the base of the run of its start and stop.
		return false, true, false
	case bytecode.OpStoreSlice:
		// B is the base of the run of the start and the stop.
		return true, false, true
	case bytecode.OpRaise, bytecode.OpReraise:
		return true, true, false
	case bytecode.OpGetItem, bytecode.OpStoreItem, bytecode.OpDeleteItem,
		bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply, bytecode.OpTrueDivide,
		bytecode.OpFloorDivide, bytecode.OpRemainder, bytecode.OpPower,
		bytecode.OpLshift, bytecode.OpRshift, bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor,
		bytecode.OpMatrixMultiply,
		bytecode.OpInplaceAdd, bytecode.OpInplaceSubtract, bytecode.OpInplaceMultiply,
		bytecode.OpInplaceTrueDivide, bytecode.OpInplaceFloorDivide, bytecode.OpInplaceRemainder,
		bytecode.OpInplacePower, bytecode.OpInplaceLshift, bytecode.OpInplaceRshift,
		bytecode.OpInplaceAnd, bytecode.OpInplaceOr, bytecode.OpInplaceXor,
		bytecode.OpInplaceMatrixMultiply,
		bytecode.OpLt, bytecode.OpLe, bytecode.OpEq, bytecode.OpNe, bytecode.OpGt, bytecode.OpGe,
		bytecode.OpIs, bytecode.OpIsNot, bytecode.OpIn, bytecode.OpNotIn,
		bytecode.OpFormatWithSpec:
		return false, true, true
	}
	return false, false, false
}

// copyPropagationBarrier reports whether an instruction may run Python code
// or otherwise mutate a fast local behind the compiler's back (a frame
// locals proxy reached from a callee is the important case). Copies may be
// used by the instruction itself, but not across it: the instruction reads
// its operands before running any such code.
func copyPropagationBarrier(op bytecode.Op) bool {
	switch op {
	case bytecode.OpNop, bytecode.OpMove, bytecode.OpLoadConst, bytecode.OpLoadInt,
		bytecode.OpLoadNone, bytecode.OpLoadNull, bytecode.OpLoadCommonConstant,
		bytecode.OpCheckFast, bytecode.OpDeleteFast, bytecode.OpMakeCell,
		bytecode.OpJump, bytecode.OpJumpBackward,
		bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone,
		bytecode.OpReturn, bytecode.OpRaise, bytecode.OpReraise:
		return false
	}
	return true
}

// propagateRegisterCopies performs copy propagation inside basic blocks and
// then turns dead stores to temporaries into NOPs. A Move copies a reference
// at its own point of execution. Substituting its source for the temporary
// is valid only while neither register is written; copies therefore do not
// cross block boundaries and are invalidated by every write in the block.
// This is the register-machine counterpart of CPython leaving a loaded value
// on its stack: it avoids one MOVE for most loads of a fast local.
func propagateRegisterCopies(instrs []bytecode.Instr, handlers []bytecode.Handler, co *bytecode.Code) {
	leader := blockLeaders(instrs, handlers)
	for start := 0; start < len(instrs); {
		end := start + 1
		for end < len(instrs) && !leader[end] {
			end++
		}
		copies := make(map[int32]int32)
		for pc := start; pc < end; pc++ {
			in := &instrs[pc]
			useA, useB, useC := copyScalarReadFields(in.Op)
			if useA {
				if src, ok := copies[in.A]; ok {
					in.A = src
				}
			}
			if useB {
				if src, ok := copies[in.B]; ok {
					in.B = src
				}
			}
			if useC {
				if src, ok := copies[in.C]; ok {
					in.C = src
				}
			}

			_, writes := bytecode.RegEffects(co, *in)
			for _, w := range writes {
				for dst, src := range copies {
					if dst == w || src == w {
						delete(copies, dst)
					}
				}
			}
			// The restore of an inlined comprehension's local stores what
			// LOAD_FAST_AND_CLEAR saved, which may be NULL: it does not make
			// the local a copy of the saved register (a load of the local that
			// follows its check would read the saved register, which the
			// check says nothing of).
			if in.Op == bytecode.OpMove && in.A != in.B && in.Flags&storeFastMaybeNull == 0 {
				copies[in.A] = in.B
			}
			if copyPropagationBarrier(in.Op) {
				clear(copies)
			}
		}
		start = end
	}

	reads := make(map[int32]int)
	for _, in := range instrs {
		rs, _ := bytecode.RegEffects(co, in)
		for _, r := range rs {
			reads[r]++
		}
	}
	for pc := range instrs {
		in := &instrs[pc]
		if (in.Op == bytecode.OpMove || loadsConst(in.Op)) && in.A >= tempRegBase && in.A < cellRegBase && reads[in.A] == 0 {
			in.Op = bytecode.OpNop
			in.A, in.B, in.C = 0, 0, 0
		}
	}
}

// foldIdentityNoneJumps folds the register form of
// LOAD_NONE; IS_OP; conditional jump into JumpIfNone or JumpIfNotNone.
// The comparison's exact boolean temporary and the None temporary must have
// no other use: then the only observable effect of the three instructions is
// the identity branch. Neither LOAD_NONE nor IS_OP can raise, and the jump's
// input is already an exact bool, so no truth-conversion behavior is lost.
func foldIdentityNoneJumps(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	if len(instrs) < 3 {
		return instrs, positions, handlers
	}
	reads := make(map[int32]int)
	effectsCode := &bytecode.Code{Instrs: instrs}
	for _, in := range instrs {
		rs, _ := bytecode.RegEffects(effectsCode, in)
		for _, r := range rs {
			reads[r]++
		}
	}
	leader := blockLeaders(instrs, handlers)
	remove := make([]bool, len(instrs))
	changed := false
	for pc := 0; pc+2 < len(instrs); pc++ {
		// The first two instructions are deleted, so entering them from
		// another edge would make the rewrite visible. The jump itself is
		// replaced in place and may remain a control-flow target.
		if leader[pc] || leader[pc+1] {
			continue
		}
		load := instrs[pc]
		cmp := instrs[pc+1]
		jump := instrs[pc+2]
		if load.Op != bytecode.OpLoadNone || (cmp.Op != bytecode.OpIs && cmp.Op != bytecode.OpIsNot) ||
			(jump.Op != bytecode.OpJumpIfTrue && jump.Op != bytecode.OpJumpIfFalse) {
			continue
		}
		if cmp.C != load.A || jump.A != cmp.A {
			continue
		}
		// Fresh temporaries are the only registers whose absence cannot
		// change the fast-local binding state. One read of the None register
		// is the comparison; one read of the boolean is this jump.
		if load.A < tempRegBase || cmp.A < tempRegBase || reads[load.A] != 1 || reads[cmp.A] != 1 {
			continue
		}
		jumpOnNone := (jump.Op == bytecode.OpJumpIfTrue) == (cmp.Op == bytecode.OpIs)
		if jumpOnNone {
			instrs[pc+2].Op = bytecode.OpJumpIfNone
		} else {
			instrs[pc+2].Op = bytecode.OpJumpIfNotNone
		}
		instrs[pc+2].A = cmp.B
		// NOPs that keep their positions, not deletions: the caller's
		// removeRedundantNopsAndJumps keeps one that is the sole instruction
		// of its line (the `None` on the line of its own in a multi-line
		// condition), which carries that line's event as CPython's does.
		remove[pc], remove[pc+1] = true, true
		changed = true
		pc += 2
	}
	if !changed {
		return instrs, positions, handlers
	}
	return nopOutInstructions(instrs, positions, handlers, remove)
}

// exitDuplicator holds what duplicateExitBlocksWithoutLineno needs while it
// appends copies: the blocks of the original code, split once, and the
// instructions and positions with the copies appended.
//
// Retargeting a jump to a copy changes only that jump's operand and adds
// leaders at or beyond the original length, so the split of the original code
// stays valid for the walk over trampolines: a trampoline ends in a jump, which
// always ends its block, and a block that a retargeted jump stopped
// delimiting could only have been merged into a block that is no trampoline.
type exitDuplicator struct {
	n       int
	blocks  []lineBlock
	blockAt []int
	outI    []bytecode.Instr
	outP    []bytecode.Position
	seen    []int
}

// resolveNoLineJumpTrampoline follows a chain of blocks that contain only
// NO_LOCATION jumps and NOPs. The structured-statement compiler creates such
// trampolines at the end of nested if/try blocks; CPython's CFG duplication
// sees through them when it assigns the predecessor line of a shared exit.
// A pc in a copy, which is never a trampoline, is returned as it is.
func (d *exitDuplicator) resolveNoLineJumpTrampoline(pc int) int {
	d.seen = d.seen[:0]
walk:
	for pc >= 0 && pc < d.n {
		for _, s := range d.seen {
			if s == pc {
				break walk
			}
		}
		d.seen = append(d.seen, pc)
		b := d.blocks[d.blockAt[pc]]
		for at := b.start; at < b.end; at++ {
			op := d.outI[at].Op
			if d.outP[at].Line >= 0 || (op != bytecode.OpNop && op != bytecode.OpJump && op != bytecode.OpJumpBackward) {
				return pc
			}
		}
		last := d.outI[b.end-1]
		next, ok := jumpTarget(last)
		if !ok || !isUnconditionalJump(last.Op) {
			return pc
		}
		pc = int(next)
	}
	return pc
}

// duplicateExitBlocks is duplicateExitBlocksWithoutLineno; a test replaces it
// to compare the pass with a simpler one.
var duplicateExitBlocks = duplicateExitBlocksWithoutLineno

// duplicateExitBlocksWithoutLineno translates the exit half of
// duplicate_exits_without_lineno. CPython inserts each copy beside its
// original CFG block. orochi can append it instead because a basic block has
// no internal jumps and an exit block has no fallthrough successor; numeric
// jump operands make its physical address irrelevant.
func duplicateExitBlocksWithoutLineno(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	n := len(instrs)
	if n == 0 {
		return instrs, positions, handlers
	}
	blocks := splitLineBlocks(instrs, handlers)
	blockAt := make([]int, n)
	for bi, b := range blocks {
		for pc := b.start; pc < b.end; pc++ {
			blockAt[pc] = bi
		}
	}
	d := &exitDuplicator{
		n:       n,
		blocks:  blocks,
		blockAt: blockAt,
		outI:    append([]bytecode.Instr(nil), instrs...),
		outP:    append([]bytecode.Position(nil), positions...),
	}
	// A block is copied when more than one edge enters it, it has no line
	// and it ends in a scope exit. The handlers that cover such a block are
	// collected in one pass, in the order of the handler table, instead of
	// one pass per copy.
	wanted := make([]bool, len(blocks))
	anyWanted := false
	for bi, b := range blocks {
		if b.preds > 1 && isScopeExit(instrs[b.end-1].Op) && blockHasNoLineno(positions, b) {
			wanted[bi] = true
			anyWanted = true
		}
	}
	if !anyWanted {
		return d.outI, d.outP, handlers
	}
	covering := make(map[int][]bytecode.Handler)
	for _, h := range handlers {
		if h.Start >= h.End || int(h.Start) >= n {
			continue
		}
		for bi := blockAt[max(int(h.Start), 0)]; bi < len(blocks) && blocks[bi].start < int(h.End); bi++ {
			if wanted[bi] {
				covering[bi] = append(covering[bi], h)
			}
		}
	}
	for _, b := range blocks {
		last := d.outI[b.end-1]
		targetPC, ok := jumpTarget(last)
		if !ok || int(targetPC) < 0 || int(targetPC) >= n {
			continue
		}
		targetPC = int32(d.resolveNoLineJumpTrampoline(int(targetPC)))
		if int(targetPC) < 0 || int(targetPC) >= n {
			continue
		}
		tb := blockAt[targetPC]
		if !wanted[tb] {
			continue
		}
		target := blocks[tb]
		copyAt := len(d.outI)
		for pc := target.start; pc < target.end; pc++ {
			d.outI = append(d.outI, d.outI[pc])
			d.outP = append(d.outP, d.outP[pc])
		}
		d.outP[copyAt] = d.outP[b.end-1]
		// The copy is the same logical exit as its original, so a handler
		// that covered the original covers the copy too: the exceptional
		// exit of a finally inside an outer try must stay inside the outer
		// try's protection wherever it physically stands.
		for _, h := range covering[tb] {
			lo := max(int(h.Start), target.start)
			hi := min(int(h.End), target.end)
			if lo < hi {
				handlers = append(handlers, bytecode.Handler{
					Start:  int32(copyAt + lo - target.start),
					End:    int32(copyAt + hi - target.start),
					Target: h.Target,
					Reg:    h.Reg,
					Lasti:  h.Lasti,
				})
			}
		}
		switch last.Op {
		case bytecode.OpJump, bytecode.OpJumpBackward:
			d.outI[b.end-1].A = int32(copyAt)
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			d.outI[b.end-1].B = int32(copyAt)
		case bytecode.OpForIter, bytecode.OpSend:
			d.outI[b.end-1].C = int32(copyAt)
		}
	}
	// The copies are deliberately unreachable from instruction zero in the
	// linear reachability pass unless their predecessor was retargeted above.
	// Retargeting uses the copy's absolute pc, so appending beyond the
	// original length is not a problem for the later compaction passes.
	return d.outI, d.outP, handlers
}

// resolveExitLines is guarantee_lineno_for_exits: a block that ends in a
// return that has no location gets the line of the last block, in layout
// order, whose last instruction has one (the first line of the code before
// any). Other exits keep what they have: the RERAISE that ends a cleanup
// handler has no location in CPython, and a line event at the handler would
// be an event that CPython does not make.
func resolveExitLines(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler, firstLine int32) {
	if len(instrs) == 0 {
		return
	}
	line := firstLine
	for _, b := range splitLineBlocks(instrs, handlers) {
		if b.end <= b.start {
			continue
		}
		last := b.end - 1
		if positions[last].Line >= 0 {
			line = positions[last].Line
			continue
		}
		if instrs[last].Op != bytecode.OpReturn {
			continue
		}
		for pc := b.start; pc < b.end; pc++ {
			if positions[pc].Line < 0 {
				positions[pc] = bytecode.Position{Line: line, EndLine: line, Col: -1, EndCol: -1}
			}
		}
	}
}

// threadConditionalJumps is optimize_basic_block's threading of a
// JUMP_IF_FALSE or JUMP_IF_TRUE whose target is another one: the value has
// been tested, so its __bool__ is not called again (a and b or c).
//
// orochi: JUMP_IF_FALSE and JUMP_IF_TRUE, which leave the value on the
// stack, are the conditional jumps whose target tests the same temporary;
// the codegen loads the value of every other test anew. The registers of
// locals are not temporaries: two tests of a local are two.
func threadConditionalJumps(instrs []bytecode.Instr) {
	for i := range instrs {
		inst := &instrs[i]
		if !isValueJump(*inst) {
			continue
		}
		for range len(instrs) { // a cycle of tests is an endless loop
			t := inst.B
			for int(t) < len(instrs) && instrs[t].Op == bytecode.OpNop {
				t++
			}
			if int(t) >= len(instrs) || !isValueJump(instrs[t]) || instrs[t].A != inst.A {
				break
			}
			if instrs[t].Op == inst.Op {
				inst.B = instrs[t].B
			} else {
				inst.B = t + 1
			}
		}
	}
}

func isValueJump(in bytecode.Instr) bool {
	return (in.Op == bytecode.OpJumpIfFalse || in.Op == bytecode.OpJumpIfTrue) && in.A >= tempRegBase && in.A < cellRegBase
}

// optimizeRegisterSequence is the part of optimize_cfg that is implemented
// so far, in C's order: optimize_basic_block's threading of jumps
// that test a value, remove_unreachable, resolve_line_numbers,
// optimize_load_const (its conditional jumps), optimize_basic_block (the
// folding of constants, constfold.go), remove_unreachable again and
// remove_redundant_nops_and_jumps. inline_small_or_no_lineno_blocks and
// remove_redundant_nops_and_pairs are not translated yet. The constants
// that it makes are added to consts.
func optimizeRegisterSequence(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler, consts *constTable) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	threadConditionalJumps(instrs)
	instrs, positions, handlers = removeUnreachable(instrs, positions, handlers)
	instrs, positions, handlers = duplicateExitBlocks(instrs, positions, handlers)
	propagateLineNumbers(instrs, positions, handlers)
	foldConstantConditionalJumps(instrs, positions, handlers, consts.order)
	foldConstants(instrs, positions, handlers, consts)
	instrs, positions, handlers = removeUnreachable(instrs, positions, handlers)
	// The effects model does not use localsplus metadata; the instruction
	// slice is enough for copy propagation's register-identity comparisons.
	effectsCode := &bytecode.Code{Instrs: instrs}
	propagateRegisterCopies(instrs, handlers, effectsCode)
	instrs, positions, handlers = foldIdentityNoneJumps(instrs, positions, handlers)
	instrs, positions, handlers = removeRedundantNopsAndJumps(instrs, positions, handlers)
	return instrs, positions, handlers
}
