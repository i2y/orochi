// Translated from CPython 3.14.6 Python/flowgraph.c: the control-flow and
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
	var newInstrs []bytecode.Instr
	var newPositions []bytecode.Position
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
			if blocks[nb].preds == 1 && positions[b.end].Line < 0 {
				positions[b.end] = prev
			}
		}
		if t, ok := jumpTarget(last); ok && int(t) >= 0 && int(t) < len(instrs) {
			tb := blockAt[t]
			if blocks[tb].preds == 1 && positions[t].Line < 0 {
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
	remove := make([]bool, len(instrs))
	for bi, b := range blocks {
		prevLine := int32(-1)
		for pc := b.start; pc < b.end; pc++ {
			line := positions[pc].Line
			if instrs[pc].Op == bytecode.OpNop {
				if line < 0 || prevLine == line {
					remove[pc] = true
				} else if pc+1 < b.end {
					nextLine := positions[pc+1].Line
					if nextLine == line {
						remove[pc] = true
					} else if nextLine < 0 {
						positions[pc+1] = positions[pc]
						remove[pc] = true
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
	var outI []bytecode.Instr
	var outP []bytecode.Position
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
func removeRedundantJumpInstructions(instrs []bytecode.Instr) int {
	changes := 0
	nextNonNop := func(at int) int {
		for at < len(instrs) && instrs[at].Op == bytecode.OpNop {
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
		jumpChanges := removeRedundantJumpInstructions(instrs)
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

// optimizeRegisterSequence is the part of optimize_cfg that is implemented
// so far, in C's order: remove_unreachable, resolve_line_numbers,
// optimize_load_const (its conditional jumps), remove_unreachable again and
// remove_redundant_nops_and_jumps. inline_small_or_no_lineno_blocks,
// optimize_basic_block and remove_redundant_nops_and_pairs are not
// translated yet.
func optimizeRegisterSequence(instrs []bytecode.Instr, positions []bytecode.Position, handlers []bytecode.Handler, consts ...[]bytecode.Const) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	var constTable []bytecode.Const
	if len(consts) != 0 {
		constTable = consts[0]
	}
	instrs, positions, handlers = removeUnreachable(instrs, positions, handlers)
	// orochi: duplicate_exits_without_lineno is represented by propagation
	// through the linear CFG edges here; physical duplication is only needed
	// for exact per-path positions and is a remaining departure.
	propagateLineNumbers(instrs, positions, handlers)
	foldConstantConditionalJumps(instrs, positions, handlers, constTable)
	instrs, positions, handlers = removeUnreachable(instrs, positions, handlers)
	instrs, positions, handlers = removeRedundantNopsAndJumps(instrs, positions, handlers)
	return instrs, positions, handlers
}
