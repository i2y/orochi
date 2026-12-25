// Translated from CPython 3.15.3 Python/flowgraph.c: the control-flow graph
// of a code object and the passes over it.
//
// orochi: the instructions are those of the register machine, so the passes
// that rewrite the value stack (swaptimize, apply_static_swaps,
// insert_superinstructions, optimize_load_fast) have no counterpart, and copy
// propagation, which C does not have, takes out the moves that stand for
// LOAD_FASTs. SETUP_FINALLY, SETUP_CLEANUP and SETUP_WITH are no instructions:
// code generation gives the range of every handler, from which newCfgBuilder
// makes i_except (label_exception_targets) and the block pushes.

package compiler

import (
	"fmt"
	"math/bits"

	"github.com/i2y/orochi/internal/bytecode"
)

// cfgInstr is cfg_instr. The jump operand of in is not set before the graph is
// made a sequence again: target stands for it.
type cfgInstr struct {
	in     bytecode.Instr    // i_opcode, i_oparg
	loc    bytecode.Position // i_loc
	target *basicblock       // i_target (if jump instruction)
	except *exceptHandler    // i_except (target block when exception is raised)
}

// exceptHandler is a handler and the registers it receives the exception in.
type exceptHandler struct {
	target *basicblock
	reg    int32
	lasti  bool // b_preserve_lasti
}

// basicblock is a node of the graph.
type basicblock struct {
	instr []cfgInstr
	// next is the next block in layout order. Normal control flow either
	// jumps to a block or falls through to the next one.
	next *basicblock
	// pushes are the handlers whose ranges start in the block, the targets of
	// its SETUP_* instructions.
	pushes []*exceptHandler
	// predecessors is the number of predecessors that a block has.
	predecessors int
	// exceptHandler is set for the target of a handler.
	exceptHandler bool
	// cold is set for a block that is not perf critical (like an exception
	// handler), warm for one that is not cold.
	cold, warm bool
	// visited is used by the passes that walk over the graph.
	visited bool
	// popped is set for a block that lost operations on the stack when the
	// code was finished (removeStackOps).
	popped bool
}

// cfgBuilder is cfg_builder.
type cfgBuilder struct {
	entryblock *basicblock
	nblocks    int
	consts     *constTable
}

// The flags that the code generator gives an instruction that is a
// pseudo-operation or another operation of C. toInstructionSequence takes them
// off.
const (
	// minConstSequenceSize is MIN_CONST_SEQUENCE_SIZE.
	minConstSequenceSize = 3

	// jumpNoInterrupt makes an OpJump C's pseudo-operation JUMP_NO_INTERRUPT;
	// an OpJump without it is C's JUMP.
	jumpNoInterrupt = 1
	// jumpKeepsValue makes a conditional jump C's pseudo-operation
	// JUMP_IF_FALSE or JUMP_IF_TRUE, which leave the value that they test as
	// the result of the expression. Without it, it is a POP_JUMP_IF_*.
	jumpKeepsValue = 1
	// nopResume makes an OpNop C's RESUME, which no pass removes.
	nopResume = 1
	// nopStackOp makes an OpNop an operation of C that only moves or drops
	// stack entries (compiler.stackOps). The passes see it as C's do, as an
	// instruction that has a line and a place in its block, and the finished
	// code does not have it.
	nopStackOp = 2
)

func isNop(in *cfgInstr) bool { return in.in.Op == bytecode.OpNop && in.in.Flags == 0 }

// setNop is INSTR_SET_OP0(instr, NOP).
func (i *cfgInstr) setNop() {
	i.in = bytecode.Instr{Op: bytecode.OpNop}
	i.target = nil
}

func isUnconditionalJump(op bytecode.Op) bool {
	return op == bytecode.OpJump || op == bytecode.OpJumpBackward
}
func isConditionalJump(op bytecode.Op) bool {
	return op == bytecode.OpJumpIfTrue || op == bytecode.OpJumpIfFalse || op == bytecode.OpJumpIfNone || op == bytecode.OpJumpIfNotNone
}

// isJump is is_jump: the operations that have a jump target.
//
// orochi: OpEndAsyncFor has none (C's END_ASYNC_FOR has the SEND of the loop,
// for the source of its BRANCH_RIGHT event), but ends its block all the same.
func isJump(op bytecode.Op) bool {
	return isUnconditionalJump(op) || isConditionalJump(op) || op == bytecode.OpForIter || op == bytecode.OpSend
}
func isScopeExit(op bytecode.Op) bool {
	return op == bytecode.OpReturn || op == bytecode.OpRaise || op == bytecode.OpReraise
}

// isTerminator is IS_TERMINATOR_OPCODE: the operations that must be last in a
// basic block.
func isTerminator(op bytecode.Op) bool {
	return isJump(op) || isScopeExit(op) || op == bytecode.OpEndAsyncFor
}

// hasEvalBreak is OPCODE_HAS_EVAL_BREAK.
func hasEvalBreak(in *cfgInstr) bool {
	switch in.in.Op {
	case bytecode.OpCall, bytecode.OpCallEx:
		return true
	case bytecode.OpJump:
		return in.in.Flags&jumpNoInterrupt == 0
	case bytecode.OpNop:
		return in.in.Flags&nopResume != 0
	}
	return false
}

func (g *cfgBuilder) newBlock() *basicblock {
	g.nblocks++
	return &basicblock{}
}

// lastInstr is basicblock_last_instr.
func (b *basicblock) lastInstr() *cfgInstr {
	if len(b.instr) == 0 {
		return nil
	}
	return &b.instr[len(b.instr)-1]
}

// nofallthrough is basicblock_nofallthrough.
func (b *basicblock) nofallthrough() bool {
	last := b.lastInstr()
	return last != nil && (isScopeExit(last.in.Op) || isUnconditionalJump(last.in.Op))
}

// exitsScope is basicblock_exits_scope.
func (b *basicblock) exitsScope() bool {
	last := b.lastInstr()
	return last != nil && isScopeExit(last.in.Op)
}

// hasEvalBreak is basicblock_has_eval_break.
func (b *basicblock) hasEvalBreak() bool {
	for i := range b.instr {
		if hasEvalBreak(&b.instr[i]) {
			return true
		}
	}
	return false
}

// hasNoLineno is basicblock_has_no_lineno.
func (b *basicblock) hasNoLineno() bool {
	for i := range b.instr {
		if b.instr[i].loc.Line >= 0 {
			return false
		}
	}
	return true
}

// nextNonemptyBlock is next_nonempty_block.
func nextNonemptyBlock(b *basicblock) *basicblock {
	for b != nil && len(b.instr) == 0 {
		b = b.next
	}
	return b
}

/***** CFG construction and modification *****/

// newCfgBuilder makes the graph of the sequence of the code generator:
// _PyCfg_FromInstructionSequence, with translate_jump_labels_to_targets,
// mark_except_handlers and label_exception_targets. Where the ranges of handlers
// nest, the innermost one has the instruction.
func newCfgBuilder(s *instrSequence, consts *constTable) (*cfgBuilder, error) {
	n := len(s.instrs)
	at := func(l label) (int, error) {
		pc, ok := s.labels[l.id]
		if !ok {
			return 0, fmt.Errorf("compiler: unresolved label %d", l.id)
		}
		return int(pc), nil
	}
	leader := make([]bool, n+1)
	leader[0] = true
	targets := make([]int, len(s.fixups))
	for i, fx := range s.fixups {
		t, err := at(fx.lbl)
		if err != nil {
			return nil, err
		}
		if t >= n {
			return nil, fmt.Errorf("compiler: label %d at the end of the code", fx.lbl.id)
		}
		targets[i] = t
		leader[t] = true
	}
	for pc := range s.instrs {
		if isTerminator(s.instrs[pc].Op) {
			leader[pc+1] = true
		}
	}
	type handlerRange struct{ start, end, target int }
	ranges := make([]handlerRange, len(s.ranges))
	for i, rr := range s.ranges {
		var r handlerRange
		var err error
		if r.start, err = at(rr.start); err != nil {
			return nil, err
		}
		if r.end, err = at(rr.end); err != nil {
			return nil, err
		}
		if r.target, err = at(rr.target); err != nil {
			return nil, err
		}
		if r.start >= n || r.target >= n {
			return nil, fmt.Errorf("compiler: a handler's range or target is at the end of the code")
		}
		ranges[i] = r
		leader[r.target] = true
	}

	g := &cfgBuilder{consts: consts}
	instrs := make([]cfgInstr, n)
	blockAt := make([]*basicblock, n)
	var last *basicblock
	for start := 0; start < n; {
		end := start + 1
		for end < n && !leader[end] {
			end++
		}
		b := g.newBlock()
		// Appending to a block copies it: the blocks share instrs.
		b.instr = instrs[start:end:end]
		for pc := start; pc < end; pc++ {
			blockAt[pc] = b
		}
		if last == nil {
			g.entryblock = b
		} else {
			last.next = b
		}
		last = b
		start = end
	}
	for pc := range instrs {
		instrs[pc].in, instrs[pc].loc = s.instrs[pc], s.positions[pc]
	}
	for i, fx := range s.fixups {
		instrs[fx.pc].target = blockAt[targets[i]]
	}

	width := make([]int, n)
	for i, rr := range s.ranges {
		r := ranges[i]
		h := &exceptHandler{target: blockAt[r.target], reg: rr.reg, lasti: rr.lasti}
		h.target.exceptHandler = true
		blockAt[r.start].pushes = append(blockAt[r.start].pushes, h)
		w := r.end - r.start
		pc := r.start
		cover := func(end int) {
			for ; pc < end; pc++ {
				if instrs[pc].except == nil || w <= width[pc] {
					instrs[pc].except, width[pc] = h, w
				}
			}
		}
		// The popped spans are in the order of the code and may overlap.
		for _, sp := range rr.popped {
			start, err := at(sp.start)
			if err != nil {
				return nil, err
			}
			end, err := at(sp.end)
			if err != nil {
				return nil, err
			}
			cover(min(start, r.end))
			pc = max(pc, end)
		}
		cover(r.end)
	}
	return g, nil
}

/***** CFG optimizations *****/

// removeUnreachable is remove_unreachable.
func (g *cfgBuilder) removeUnreachable() {
	for b := g.entryblock; b != nil; b = b.next {
		b.predecessors = 0
		b.visited = false
	}
	stack := make([]*basicblock, 0, 16)
	push := func(b *basicblock) {
		if !b.visited {
			stack = append(stack, b)
			b.visited = true
		}
		b.predecessors++
	}
	push(g.entryblock)
	for len(stack) != 0 {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if b.next != nil && !b.nofallthrough() {
			push(b.next)
		}
		for _, h := range b.pushes {
			push(h.target)
		}
		if last := b.lastInstr(); last != nil && last.target != nil {
			push(last.target)
		}
	}

	/* Delete unreachable instructions */
	for b := g.entryblock; b != nil; b = b.next {
		if b.predecessors == 0 {
			b.instr = nil
			b.pushes = nil
			b.exceptHandler = false
		}
	}
}

// removeRedundantNops is basicblock_remove_redundant_nops.
func (b *basicblock) removeRedundantNops() int {
	/* Remove NOPs when legal to do so. */
	dest := 0
	prevLineno := int32(-1)
	for src := range b.instr {
		lineno := b.instr[src].loc.Line
		if isNop(&b.instr[src]) {
			/* Eliminate no-op if it doesn't have a line number */
			if lineno < 0 {
				continue
			}
			/* or, if the previous instruction had the same line number. */
			if prevLineno == lineno {
				continue
			}
			/* or, if the next instruction has same line number or no line number */
			if src < len(b.instr)-1 {
				nextLineno := b.instr[src+1].loc.Line
				if nextLineno == lineno {
					continue
				}
				if nextLineno < 0 {
					b.instr[src+1].loc = b.instr[src].loc
					continue
				}
			} else if next := nextNonemptyBlock(b.next); next != nil {
				/* or if last instruction in BB and next BB has same line number */
				nextLineno := int32(-1)
				for i := range next.instr {
					if isNop(&next.instr[i]) && next.instr[i].loc.Line < 0 {
						/* Skip over NOPs without a location, they will be removed */
						continue
					}
					nextLineno = next.instr[i].loc.Line
					break
				}
				if lineno == nextLineno {
					continue
				}
			}
		}
		if dest != src {
			b.instr[dest] = b.instr[src]
		}
		dest++
		prevLineno = lineno
	}
	numRemoved := len(b.instr) - dest
	b.instr = b.instr[:dest]
	return numRemoved
}

// removeRedundantNops is remove_redundant_nops.
func (g *cfgBuilder) removeRedundantNops() int {
	changes := 0
	for b := g.entryblock; b != nil; b = b.next {
		changes += b.removeRedundantNops()
	}
	return changes
}

// removeRedundantJumps is remove_redundant_jumps.
func (g *cfgBuilder) removeRedundantJumps() int {
	/* If a non-empty block ends with a jump instruction, check if the next
	 * non-empty block reached through normal flow control is the target
	 * of that jump. If it is, then the jump instruction is redundant and
	 * can be deleted.
	 */
	changes := 0
	for b := g.entryblock; b != nil; b = b.next {
		last := b.lastInstr()
		if last == nil || !isUnconditionalJump(last.in.Op) {
			continue
		}
		if nextNonemptyBlock(last.target) == nextNonemptyBlock(b.next) {
			changes++
			last.setNop()
		}
	}
	return changes
}

// removeRedundantNopsAndJumps is remove_redundant_nops_and_jumps.
func (g *cfgBuilder) removeRedundantNopsAndJumps() {
	/* Convergence is guaranteed because the number of
	 * redundant jumps and nops only decreases.
	 */
	for g.removeRedundantNops()+g.removeRedundantJumps() > 0 {
	}
}

// size is b_iused: the number of instructions that C has for the block.
//
// orochi: a load of a local that may be unbound is a CheckFast and a Move, Not
// has no TO_BOOL, MakeFunction has the code object and the attributes of the
// function, and the call of AssertionError has a NULL that C's does not have.
func (b *basicblock) size() int {
	n := len(b.instr)
	for i := range b.instr {
		switch in := &b.instr[i].in; in.Op {
		case bytecode.OpMakeFunction:
			n += 1 + bits.OnesCount8(in.Flags)
		case bytecode.OpCheckFast:
			if i+1 < len(b.instr) && b.instr[i+1].in.Op == bytecode.OpMove && b.instr[i+1].in.B == in.A {
				n--
			}
		case bytecode.OpNot:
			n++
		case bytecode.OpLoadNull:
			if i > 0 && b.instr[i-1].in.Op == bytecode.OpLoadCommonConstant && b.instr[i-1].in.B == bytecode.CommonConstantAssertionError {
				n--
			}
		}
	}
	return n
}

// maxCopySize is MAX_COPY_SIZE: the maximum size of basic block that should be
// copied in optimizer.
const maxCopySize = 4

// inlineIntoBlock is
// basicblock_inline_small_or_no_lineno_blocks: if this block ends with an
// unconditional jump to a small exit block or a block that has no line numbers
// (and no fallthrough), then remove the jump and extend this block with the
// target. It reports whether it extended it.
func (g *cfgBuilder) inlineIntoBlock(b *basicblock) bool {
	last := b.lastInstr()
	if last == nil || !isUnconditionalJump(last.in.Op) {
		return false
	}
	target := last.target
	smallExitBlock := target.exitsScope() && target.size() <= maxCopySize
	noLinenoNoFallthrough := target.hasNoLineno() && target.nofallthrough()
	if !smallExitBlock && !noLinenoNoFallthrough {
		return false
	}
	removedJump := last.in
	last.setNop()
	b.instr = append(b.instr, target.instr...)
	b.pushes = append(b.pushes, target.pushes...)
	if noLinenoNoFallthrough {
		last = b.lastInstr()
		if isUnconditionalJump(last.in.Op) && removedJump.Flags&jumpNoInterrupt == 0 {
			/* Make sure we don't lose eval breaker checks */
			last.in.Flags &^= jumpNoInterrupt
		}
	}
	target.predecessors--
	return true
}

// inlineSmallOrNoLinenoBlocks is inline_small_or_no_lineno_blocks.
func (g *cfgBuilder) inlineSmallOrNoLinenoBlocks() {
	for changes := true; changes; { /* every change removes a jump, ensuring convergence */
		changes = false
		for b := g.entryblock; b != nil; b = b.next {
			if g.inlineIntoBlock(b) {
				changes = true
			}
		}
	}
}

// jumpThread is jump_thread: attempt to eliminate jumps to jumps by updating
// the last instruction of b to jump to the target of target, the jump that it
// jumps to. It reports whether the optimization was successful.
//
// orochi: C has a TO_BOOL before a POP_JUMP_IF_FALSE or POP_JUMP_IF_TRUE, which
// keeps its location: a __bool__ that raises does so on the line of the
// condition. Here the conversion is part of the jump, which so keeps the
// location that it has when that is on the line of target, and an OpToBool
// stands for the TO_BOOL when it is not.
func (b *basicblock) jumpThread(target *cfgInstr) bool {
	inst := b.lastInstr()
	// bpo-45773: If inst->i_target == target->i_target, then nothing actually
	// changes (and we fall into an infinite loop):
	if inst.target == target.target {
		return false
	}
	/* Change inst to NOP and append a jump to target->i_target. The
	 * NOP will be removed later if it's not needed for the lineno.
	 */
	jump := cfgInstr{in: inst.in, loc: target.loc, target: target.target, except: target.except}
	if isUnconditionalJump(inst.in.Op) && target.in.Flags&jumpNoInterrupt == 0 {
		jump.in.Flags &^= jumpNoInterrupt
	}
	if (inst.in.Op == bytecode.OpJumpIfFalse || inst.in.Op == bytecode.OpJumpIfTrue) && inst.in.Flags&jumpKeepsValue == 0 {
		if target.loc.Line < 0 || target.loc.Line == inst.loc.Line {
			jump.loc = inst.loc
		} else if r := inst.in.A; !b.endsWithBool(r) {
			inst.in = bytecode.Instr{Op: bytecode.OpToBool, A: r, B: r}
			inst.target = nil
			b.instr = append(b.instr, jump)
			return true
		}
	}
	inst.setNop()
	b.instr = append(b.instr, jump)
	return true
}

// endsWithBool reports whether the instruction before the last one of b leaves
// a bool in the register r: C has no TO_BOOL after it.
func (b *basicblock) endsWithBool(r int32) bool {
	for i := len(b.instr) - 2; i >= 0; i-- {
		switch in := &b.instr[i]; in.in.Op {
		case bytecode.OpNop:
			if isNop(in) {
				continue
			}
		case bytecode.OpIs, bytecode.OpIsNot, bytecode.OpIn, bytecode.OpNotIn, bytecode.OpNot, bytecode.OpToBool:
			return in.in.A == r
		}
		return false
	}
	return false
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

// optimizeLoadConst is basicblock_optimize_load_const without the folding of
// TO_BOOL. orochi: an instruction names the register of
// its operand, and TO_BOOL is part of the jump. reads has the number of reads of
// every register, or is nil where the code compares nothing with None.
func (b *basicblock) optimizeLoadConst(consts []bytecode.Const, reads map[int32]int) {
	for i := range b.instr {
		inst := &b.instr[i]
		isTrue, ok := false, false
		switch inst.in.Op {
		case bytecode.OpLoadConst:
			c := consts[inst.in.B]
			if v, ok := smallInt(c); ok {
				inst.in.Op, inst.in.B = bytecode.OpLoadInt, v
			}
			isTrue, ok = constTruth(c)
		case bytecode.OpLoadInt:
			isTrue, ok = inst.in.B != 0, true
		case bytecode.OpLoadNone:
			isTrue, ok = false, true
		}
		if !ok || i+1 == len(b.instr) {
			continue
		}
		next := &b.instr[i+1]
		switch next.in.Op {
		case bytecode.OpJumpIfFalse, bytecode.OpJumpIfTrue:
			if next.in.A != inst.in.A {
				continue
			}
			/* Remove LOAD_CONST const; conditional jump */
			jumpIfTrue := next.in.Op == bytecode.OpJumpIfTrue
			if next.in.Flags&jumpKeepsValue == 0 {
				/* POP_JUMP_IF_FALSE or POP_JUMP_IF_TRUE */
				inst.setNop()
			}
			if isTrue == jumpIfTrue {
				next.in = bytecode.Instr{Op: bytecode.OpJump}
			} else {
				next.setNop()
			}
		case bytecode.OpIs, bytecode.OpIsNot:
			// Fold to POP_JUMP_IF_NONE:
			// - LOAD_CONST(None) IS_OP(0) POP_JUMP_IF_TRUE
			// - LOAD_CONST(None) IS_OP(1) POP_JUMP_IF_FALSE
			// Fold to POP_JUMP_IF_NOT_NONE:
			// - LOAD_CONST(None) IS_OP(0) POP_JUMP_IF_FALSE
			// - LOAD_CONST(None) IS_OP(1) POP_JUMP_IF_TRUE
			if inst.in.Op != bytecode.OpLoadNone || i+2 >= len(b.instr) {
				continue
			}
			jump := &b.instr[i+2]
			if jump.in.Op != bytecode.OpJumpIfTrue && jump.in.Op != bytecode.OpJumpIfFalse || jump.in.Flags&jumpKeepsValue != 0 {
				continue
			}
			// The None and the result of the comparison are on C's stack,
			// which the comparison and the jump pop: temporaries that nothing
			// else reads.
			if next.in.C != inst.in.A || jump.in.A != next.in.A || inst.in.A < tempRegBase || next.in.A < tempRegBase ||
				reads[inst.in.A] != 1 || reads[next.in.A] != 1 {
				continue
			}
			if (jump.in.Op == bytecode.OpJumpIfTrue) == (next.in.Op == bytecode.OpIs) {
				jump.in.Op = bytecode.OpJumpIfNone
			} else {
				jump.in.Op = bytecode.OpJumpIfNotNone
			}
			jump.in.A = next.in.B
			inst.setNop()
			next.setNop()
		}
	}
}

// optimizeLoadConst is optimize_load_const.
func (g *cfgBuilder) optimizeLoadConst() {
	var reads map[int32]int
scan:
	for b := g.entryblock; b != nil; b = b.next {
		for i := range b.instr {
			if op := b.instr[i].in.Op; op == bytecode.OpIs || op == bytecode.OpIsNot {
				reads = g.registerReads()
				break scan
			}
		}
	}
	for b := g.entryblock; b != nil; b = b.next {
		b.optimizeLoadConst(g.consts.order, reads)
	}
}

// registerReads counts the reads of every register.
func (g *cfgBuilder) registerReads() map[int32]int {
	reads := make(map[int32]int)
	// The effects do not depend on the code object's metadata.
	var co bytecode.Code
	for b := g.entryblock; b != nil; b = b.next {
		for i := range b.instr {
			rs, _ := bytecode.RegEffects(&co, b.instr[i].in)
			for _, r := range rs {
				reads[r]++
			}
		}
	}
	return reads
}

// optimize is optimize_basic_block: the threading of jumps.
//
// orochi: JUMP_IF_FALSE and JUMP_IF_TRUE test the top of C's stack, which a jump
// that they lead to finds there unchanged. Here that jump tests the same value
// only if it names the same register.
func (b *basicblock) optimize() {
	for i := 0; i < len(b.instr); i++ {
		inst := &b.instr[i]
		if inst.target == nil {
			continue
		}
		target := &inst.target.instr[0]
		switch inst.in.Op {
		case bytecode.OpJumpIfFalse, bytecode.OpJumpIfTrue:
			if inst.in.Flags&jumpKeepsValue != 0 {
				if isConditionalJump(target.in.Op) && (target.in.Flags&jumpKeepsValue == 0 || target.in.A != inst.in.A) {
					continue
				}
				switch target.in.Op {
				case bytecode.OpJump, inst.in.Op:
					if (target.in.Op != bytecode.OpJump || target.in.Flags&jumpNoInterrupt == 0) && b.jumpThread(target) {
						i--
					}
				case bytecode.OpJumpIfFalse, bytecode.OpJumpIfTrue:
					// No need to check for loops here, a block's b_next
					// cannot point to itself.
					inst.target = inst.target.next
					i--
				}
				continue
			}
			if target.in.Op == bytecode.OpJump && target.in.Flags&jumpNoInterrupt == 0 && b.jumpThread(target) {
				i--
			}
		case bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			if target.in.Op == bytecode.OpJump && target.in.Flags&jumpNoInterrupt == 0 && b.jumpThread(target) {
				i--
			}
		case bytecode.OpJump:
			if target.in.Op == bytecode.OpJump && b.jumpThread(target) {
				i--
			}
		}
	}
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

// jumpLines returns the lines of the jumps to each block that a jump or an
// exception goes to: the line that they all have, or -1.
func (g *cfgBuilder) jumpLines() map[*basicblock]int32 {
	lines := make(map[*basicblock]int32)
	for b := g.entryblock; b != nil; b = b.next {
		for i := range b.instr {
			instr := &b.instr[i]
			if instr.target != nil {
				if line, ok := lines[instr.target]; !ok {
					lines[instr.target] = instr.loc.Line
				} else if line != instr.loc.Line {
					lines[instr.target] = -1
				}
			}
			if instr.except != nil {
				lines[instr.except.target] = -1
			}
		}
	}
	return lines
}

// jumpTargets returns the blocks that a jump or an exception goes to. The
// others are reached only from the block before them.
func (g *cfgBuilder) jumpTargets() map[*basicblock]bool {
	targets := make(map[*basicblock]bool)
	for b := g.entryblock; b != nil; b = b.next {
		for i := range b.instr {
			instr := &b.instr[i]
			if instr.target != nil {
				targets[instr.target] = true
			}
			if instr.except != nil {
				targets[instr.except.target] = true
			}
		}
	}
	return targets
}

// propagateRegisterCopies performs copy propagation inside basic blocks and
// then turns dead stores to temporaries into NOPs. A Move copies a reference
// at its own point of execution. Substituting its source for the temporary
// is valid only while neither register is written; copies therefore go into the
// next block only when nothing jumps to it, and are invalidated by every write.
// This is the register-machine counterpart of CPython leaving a loaded value
// on its stack: it avoids one MOVE for most loads of a fast local.
//
// Only a temporary is a copy: a load of a local variable reads the variable and
// not the register that it was stored from, as a debugger can change the
// variable or jump to the load between the two.
func (g *cfgBuilder) propagateRegisterCopies() {
	jumpedTo := g.jumpTargets()
	var co bytecode.Code
	copies := make(map[int32]int32)
	for b := g.entryblock; b != nil; b = b.next {
		if jumpedTo[b] {
			clear(copies)
		}
		for i := range b.instr {
			in := &b.instr[i].in
			if len(copies) != 0 {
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
				_, writes := bytecode.RegEffects(&co, *in)
				for _, w := range writes {
					for dst, src := range copies {
						if dst == w || src == w {
							delete(copies, dst)
						}
					}
				}
			}
			if in.Op == bytecode.OpMove && in.A != in.B && in.A >= tempRegBase && in.A < cellRegBase {
				copies[in.A] = in.B
			}
			if copyPropagationBarrier(in.Op) {
				clear(copies)
			}
		}
		if b.nofallthrough() {
			clear(copies)
		}
	}

	reads := g.registerReads()
	for b := g.entryblock; b != nil; b = b.next {
		for i := range b.instr {
			in := &b.instr[i].in
			if (in.Op == bytecode.OpMove || loadsConst(in.Op)) && in.A >= tempRegBase && in.A < cellRegBase && reads[in.A] == 0 {
				b.instr[i].setNop()
			}
		}
		// Nothing reads a temporary after the return of another register.
		if n := len(b.instr); n > 1 && b.instr[n-1].in.Op == bytecode.OpReturn {
			move := &b.instr[n-2]
			if move.in.Op == bytecode.OpMove && move.in.A >= tempRegBase && move.in.A < cellRegBase && move.in.A != b.instr[n-1].in.A {
				move.setNop()
			}
		}
	}
}

// optimizeCfg is optimize_cfg: perform optimizations on a control flow graph.
//
// Code transformations that reduce code size initially fill the gaps with
// NOPs.  Later those NOPs are removed.
func (g *cfgBuilder) optimizeCfg() {
	g.inlineSmallOrNoLinenoBlocks()
	g.removeUnreachable()
	g.resolveLineNumbers()
	g.optimizeLoadConst()
	f := &constFolder{consts: g.consts}
	for b := g.entryblock; b != nil; b = b.next { // optimize_basic_block
		f.foldConstants(b)
		b.optimize()
	}
	g.propagateRegisterCopies()
	g.removeRedundantNops() // remove_redundant_nops_and_pairs, whose pairs propagateRegisterCopies has found
	g.removeUnreachable()
	g.removeRedundantNopsAndJumps()
}

// removeRedundantFastChecks is add_checks_for_loads_of_uninitialized_variables,
// with maybe_push and scan_block_for_locals. orochi: code generation has checked
// every load of a local (LOAD_FAST_CHECK), and the pass takes away the checks of
// the locals that are bound where they are loaded. It analyzes all locals, where
// C looks at those after the first 64 one basic block at a time.
//
// A CheckFast becomes a NOP that keeps its location: a check that has the line
// of a load in an expression of more than one line (`f(a,\n b)`) would otherwise
// take the line, and its line event and co_lines entry, with it.
func (g *cfgBuilder) removeRedundantFastChecks(nlocals, nparams int) {
	if nlocals == 0 {
		return
	}
	words := (nlocals + 63) / 64
	masks := make(map[*basicblock][]uint64, g.nblocks) // b_unsafe_locals_mask
	for b := g.entryblock; b != nil; b = b.next {
		b.visited = false
	}
	var stack []*basicblock
	maybePush := func(b *basicblock, unsafeMask []uint64) {
		// Push b if the unsafe mask is giving us any new information.
		// To avoid overflowing the stack, only allow each block once.
		// Use b.visited to mean that b is currently on the stack.
		mask := masks[b]
		if mask == nil {
			mask = make([]uint64, words)
			masks[b] = mask
		}
		changed := false
		for i, w := range unsafeMask {
			if mask[i]|w != mask[i] {
				mask[i] |= w
				changed = true
			}
		}
		// More work left to do.
		if changed && !b.visited {
			// not on the stack, so push it.
			stack = append(stack, b)
			b.visited = true
		}
	}
	unsafeMask := make([]uint64, words)
	unsafeLoads := make(map[*cfgInstr]bool)
	isLocal := func(r int32) bool { return r >= 0 && int(r) < nlocals }
	scan := func(b *basicblock) {
		// bit i is set if local i is potentially uninitialized
		if mask := masks[b]; mask != nil {
			copy(unsafeMask, mask)
		} else {
			clear(unsafeMask)
		}
		var pushed *exceptHandler
		for i := range b.instr {
			instr := &b.instr[i]
			if instr.except != nil && instr.except != pushed {
				maybePush(instr.except.target, unsafeMask)
				pushed = instr.except
			}
			in := &instr.in
			if !isLocal(in.A) {
				continue
			}
			w, bit := in.A/64, uint64(1)<<(in.A%64)
			switch in.Op {
			case bytecode.OpDeleteFast, bytecode.OpLoadNull: // LOAD_FAST_AND_CLEAR's clearing of the local
				unsafeMask[w] |= bit
				pushed = nil
			case bytecode.OpMove: // STORE_FAST
				if in.Flags&storeFastMaybeNull != 0 {
					unsafeMask[w] |= bit
					pushed = nil
				} else {
					unsafeMask[w] &^= bit
				}
			case bytecode.OpCheckFast:
				if unsafeMask[w]&bit != 0 {
					unsafeLoads[instr] = true
				}
				// If this doesn't raise, then the local is defined.
				unsafeMask[w] &^= bit
			}
		}
		if b.next != nil && !b.nofallthrough() {
			maybePush(b.next, unsafeMask)
		}
		if last := b.lastInstr(); last != nil && last.target != nil {
			maybePush(last.target, unsafeMask)
		}
	}

	// First origin of being uninitialized:
	// The non-parameter locals in the entry block.
	startMask := make([]uint64, words)
	for i := nparams; i < nlocals; i++ {
		startMask[i/64] |= 1 << (i % 64)
	}
	maybePush(g.entryblock, startMask)

	// Second origin of being uninitialized:
	// There could be DELETE_FAST somewhere, so
	// be sure to scan each basicblock at least once.
	for b := g.entryblock; b != nil; b = b.next {
		scan(b)
	}
	// Now propagate the uncertainty from the origins we found.
	for len(stack) != 0 {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		// mark as no longer on stack
		b.visited = false
		scan(b)
	}

	for b := g.entryblock; b != nil; b = b.next {
		for i := range b.instr {
			instr := &b.instr[i]
			if instr.in.Op == bytecode.OpCheckFast && isLocal(instr.in.A) && !unsafeLoads[instr] {
				instr.setNop()
			}
			// storeFastMaybeNull has had its reader.
			if instr.in.Op == bytecode.OpMove {
				instr.in.Flags &^= storeFastMaybeNull
			}
		}
	}
}

// optimizeCodeUnit is _PyCfg_OptimizeCodeUnit. The constants that no instruction
// uses are removed later (removeUnusedConsts).
func (g *cfgBuilder) optimizeCodeUnit(nlocals, nparams int) {
	g.optimizeCfg()
	g.removeRedundantFastChecks(nlocals, nparams)
	g.pushColdBlocksToEnd()
	g.resolveLineNumbers()
}

// markWarm is mark_warm.
func (g *cfgBuilder) markWarm() {
	for b := g.entryblock; b != nil; b = b.next {
		b.visited = false
	}
	stack := []*basicblock{g.entryblock}
	g.entryblock.visited = true
	push := func(b *basicblock) {
		if !b.visited {
			b.visited = true
			stack = append(stack, b)
		}
	}
	for len(stack) != 0 {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		b.warm = true
		if b.next != nil && !b.nofallthrough() {
			push(b.next)
		}
		if last := b.lastInstr(); last != nil && last.target != nil {
			push(last.target)
		}
	}
}

// markCold is mark_cold.
func (g *cfgBuilder) markCold() {
	g.markWarm()
	var stack []*basicblock
	for b := g.entryblock; b != nil; b = b.next {
		b.visited = b.exceptHandler
		if b.exceptHandler {
			stack = append(stack, b)
		}
	}
	push := func(b *basicblock) {
		if !b.warm && !b.visited {
			b.visited = true
			stack = append(stack, b)
		}
	}
	for len(stack) != 0 {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		b.cold = true
		if b.next != nil && !b.nofallthrough() {
			push(b.next)
		}
		if last := b.lastInstr(); last != nil && last.target != nil {
			push(last.target)
		}
	}
}

// pushColdBlocksToEnd is push_cold_blocks_to_end.
func (g *cfgBuilder) pushColdBlocksToEnd() {
	entryblock := g.entryblock
	if entryblock.next == nil {
		/* single basicblock, no need to reorder */
		return
	}
	g.markCold()

	/* If we have a cold block with fallthrough to a warm block, add */
	/* an explicit jump instead of fallthrough */
	for b := entryblock; b != nil; b = b.next {
		if b.cold && !b.nofallthrough() && b.next != nil && b.next.warm {
			explicitJump := g.newBlock()
			explicitJump.instr = []cfgInstr{{
				in:     bytecode.Instr{Op: bytecode.OpJump, Flags: jumpNoInterrupt},
				loc:    posOf(noLocation),
				target: b.next,
			}}
			explicitJump.cold = true
			explicitJump.next = b.next
			explicitJump.predecessors = 1
			b.next = explicitJump
		}
	}

	var coldBlocks, coldBlocksTail *basicblock
	b := entryblock
	for b.next != nil {
		for b.next != nil && !b.next.cold {
			b = b.next
		}
		if b.next == nil {
			/* no more cold blocks */
			break
		}
		/* b->b_next is the beginning of a cold streak */
		end := b.next
		for end.next != nil && end.next.cold {
			end = end.next
		}
		/* b_end is the end of the cold streak */
		if coldBlocks == nil {
			coldBlocks = b.next
		} else {
			coldBlocksTail.next = b.next
		}
		coldBlocksTail = end
		b.next = end.next
		end.next = nil
	}
	b.next = coldBlocks

	if coldBlocks != nil {
		g.removeRedundantNopsAndJumps()
	}
}

// isExitOrEvalCheckWithoutLineno is is_exit_or_eval_check_without_lineno.
func (b *basicblock) isExitOrEvalCheckWithoutLineno() bool {
	return (b.exitsScope() || b.hasEvalBreak()) && b.hasNoLineno()
}

// duplicateExitsWithoutLineno is duplicate_exits_without_lineno.
//
// PEP 626 mandates that the f_lineno of a frame is correct after a frame
// terminates. It would be prohibitively expensive to continuously update the
// f_lineno field at runtime, so we make sure that all exiting instruction
// (raises and returns) have a valid line number, allowing us to compute f_lineno
// lazily. We can do this by duplicating the exit blocks without line number so
// that none have more than one predecessor. We can then safely copy the line
// number from the sole predecessor block.
func (g *cfgBuilder) duplicateExitsWithoutLineno() {
	/* Copy all exit blocks without line number that are targets of a jump.
	 */
	for b := g.entryblock; b != nil; b = b.next {
		last := b.lastInstr()
		if last == nil || last.target == nil {
			continue
		}
		target := nextNonemptyBlock(last.target)
		if target.predecessors > 1 && target.isExitOrEvalCheckWithoutLineno() {
			// copy_basicblock
			newTarget := g.newBlock()
			newTarget.instr = append([]cfgInstr(nil), target.instr...)
			newTarget.pushes = append([]*exceptHandler(nil), target.pushes...)
			newTarget.instr[0].loc = last.loc
			last.target = newTarget
			target.predecessors--
			newTarget.predecessors = 1
			newTarget.next = target.next
			target.next = newTarget
		}
	}

	/* Any remaining reachable exit blocks without line number can only be reached by
	 * fall through, and thus can only have a single predecessor */
	for b := g.entryblock; b != nil; b = b.next {
		if b.next != nil && len(b.instr) > 0 && !b.nofallthrough() && b.next.isExitOrEvalCheckWithoutLineno() {
			b.next.instr[0].loc = b.lastInstr().loc
		}
	}
}

// propagateLineNumbers is propagate_line_numbers.
//
// If an instruction has no line number, but it's predecessor in the BB does,
// then copy the line number. If a successor block has no line number, and only
// one predecessor, then inherit the line number.
// This ensures that all exit blocks (with one predecessor) receive a line number.
// Also reduces the size of the line number table,
// but has no impact on the generated line number events.
func (g *cfgBuilder) propagateLineNumbers() {
	maybePropagateLocation := func(i *cfgInstr, loc bytecode.Position) {
		if i.loc.Line == int32(noLocation.Lineno) {
			i.loc = loc
		}
	}
	for b := g.entryblock; b != nil; b = b.next {
		last := b.lastInstr()
		if last == nil {
			continue
		}
		prevLocation := posOf(noLocation)
		for i := range b.instr {
			maybePropagateLocation(&b.instr[i], prevLocation)
			prevLocation = b.instr[i].loc
		}
		if b.next != nil && !b.nofallthrough() && b.next.predecessors == 1 && len(b.next.instr) > 0 {
			maybePropagateLocation(&b.next.instr[0], prevLocation)
		}
		if last.target != nil {
			target := last.target
			for len(target.instr) == 0 && target.predecessors == 1 {
				target = target.next
			}
			if target.predecessors == 1 {
				maybePropagateLocation(&target.instr[0], prevLocation)
			}
		}
	}
}

// resolveLineNumbers is resolve_line_numbers.
func (g *cfgBuilder) resolveLineNumbers() {
	g.duplicateExitsWithoutLineno()
	g.propagateLineNumbers()
}

// normalizeJumps is normalize_jumps: a conditional jump goes forward, or to the
// block after a jump backwards that has its condition reversed.
func (g *cfgBuilder) normalizeJumps() {
	for b := g.entryblock; b != nil; b = b.next {
		b.visited = false
	}
	for b := g.entryblock; b != nil; b = b.next {
		b.visited = true
		last := b.lastInstr()
		if last == nil || !isConditionalJump(last.in.Op) || !last.target.visited {
			continue
		}
		/* transform 'conditional jump T' to
		 * 'reversed_jump b_next' followed by 'jump_backwards T'
		 */
		backwardsJump := g.newBlock()
		backwardsJump.instr = []cfgInstr{{in: bytecode.Instr{Op: bytecode.OpJump}, loc: last.loc, target: last.target, except: last.except}}
		switch last.in.Op {
		case bytecode.OpJumpIfNotNone:
			last.in.Op = bytecode.OpJumpIfNone
		case bytecode.OpJumpIfNone:
			last.in.Op = bytecode.OpJumpIfNotNone
		case bytecode.OpJumpIfFalse:
			last.in.Op = bytecode.OpJumpIfTrue
		case bytecode.OpJumpIfTrue:
			last.in.Op = bytecode.OpJumpIfFalse
		}
		last.target = b.next
		backwardsJump.cold = b.cold
		backwardsJump.next = b.next
		b.next = backwardsJump
	}
}

// removeStackOps takes the operations on the stack out of the finished block.
// One that is all there is of its line stays as a NOP, for the LINE event. So
// does the POP_TOP without a line that both paths of a statement like
// `a and f()` go to: after it the line begins again, and a trace function that
// f has set sees its opcode event with no line.
// prevLineno is the line of the instruction that runs before the block, or -1
// when it can have different lines. It returns the line of the last instruction.
func (b *basicblock) removeStackOps(prevLineno int32) int32 {
	kept := b.instr[:0]
	for src := range b.instr {
		instr := &b.instr[src]
		lineno := instr.loc.Line
		if instr.in.Op == bytecode.OpNop && instr.in.Flags&nopStackOp != 0 && instr.in.A != 0 && (b.cold || instr.in.B != 0) {
			// The POP_ITER of a break or return that only an exception leads
			// to, or that leaves an async for loop. The body of the loop is not
			// one range here, so the end of the iterator has to be in the code
			// (loopBodies in internal/bytecode).
			instr.in = bytecode.Instr{Op: bytecode.OpLoadNull, A: instr.in.A}
		} else if instr.in.Op == bytecode.OpNop && instr.in.Flags&nopStackOp != 0 {
			nextLineno := int32(-1)
			if src < len(b.instr)-1 {
				nextLineno = b.instr[src+1].loc.Line
			} else if next := nextNonemptyBlock(b.next); next != nil {
				nextLineno = next.instr[0].loc.Line
			}
			joined := src == 0 && lineno == int32(noLocation.Lineno) && !b.cold
			if !joined && (lineno < 0 || lineno == prevLineno || lineno == nextLineno) {
				b.popped = true
				continue
			}
			instr.in.Flags = 0
		}
		kept = append(kept, *instr)
		prevLineno = lineno
	}
	b.instr = kept
	return prevLineno
}

// passChainCleanups takes jumps out of the condition of a chain of comparisons.
// C has
//
//	  compare the last operands; POP_JUMP_IF_FALSE next
//	  JUMP end
//	cleanup:
//	  POP_TOP
//	  JUMP next
//	end:
//
// for `if a < b < c`. There is nothing to pop here, so the jumps to cleanup go
// to next themselves, the last comparison goes on to end, and marks on the
// conditional jumps keep the JUMP events of the two jumps that are gone. A
// cleanup that cannot go away (one that jumps back, or holds a copy of an exit)
// moves out of the way, after the next instruction that does not go on.
//
// In `x = a < b < c` cleanup goes on to end, and the last comparison has the
// mark.
func (g *cfgBuilder) passChainCleanups(jumpLines map[*basicblock]int32) {
	var jumpers map[*basicblock][]*cfgInstr
	for b := g.entryblock; b != nil; b = b.next {
		last := b.lastInstr()
		if n := len(b.instr); n > 1 && last.in.Op == bytecode.OpJump && isComparison(b.instr[n-2].in.Op) &&
			b.next != nil && b.next.popped && len(b.next.instr) == 0 &&
			nextNonemptyBlock(b.next) == nextNonemptyBlock(last.target) {
			b.instr = b.instr[:n-1]
			b.instr[n-2].in.Flags |= bytecode.InstrFlagJumpAfter
			continue
		}
		if last == nil || !isConditionalJump(last.in.Op) {
			continue
		}
		over := nextNonemptyBlock(b.next)
		if over == nil || len(over.instr) != 1 {
			continue
		}
		if _, jumpedTo := jumpLines[over]; jumpedTo {
			continue
		}
		jump := &over.instr[0]
		if jump.in.Op != bytecode.OpJump || jump.loc.Line != last.loc.Line {
			continue
		}
		cleanup := over.next
		if cleanup == nil || !cleanup.popped {
			continue
		}
		end := nextNonemptyBlock(jump.target)
		if len(cleanup.instr) != 0 {
			if !cleanup.nofallthrough() || nextNonemptyBlock(cleanup.next) != end {
				continue
			}
			if jumpers == nil {
				jumpers = make(map[*basicblock][]*cfgInstr)
				for b := g.entryblock; b != nil; b = b.next {
					if last := b.lastInstr(); last != nil && last.target != nil {
						jumpers[last.target] = append(jumpers[last.target], last)
					}
				}
			}
			if exit := &cleanup.instr[0]; len(cleanup.instr) == 1 && exit.in.Op == bytecode.OpJump && isAfter(exit.target, cleanup) &&
				allConditionalAt(jumpers[cleanup], exit.loc.Line) {
				for _, j := range jumpers[cleanup] {
					j.target = exit.target
					j.in.Flags |= bytecode.InstrFlagJumpAfterTaken
				}
				cleanup.instr = nil
			} else {
				after := end
				for after != nil && !after.nofallthrough() {
					after = after.next
				}
				if after == nil {
					continue
				}
				over.next = cleanup.next
				cleanup.next = after.next
				after.next = cleanup
			}
		} else if nextNonemptyBlock(cleanup) != end {
			continue
		}
		over.instr = nil
		last.in.Flags |= bytecode.InstrFlagJumpAfterNotTaken
	}
}

// isComparison reports whether op is one of cmpop.
func isComparison(op bytecode.Op) bool {
	switch op {
	case bytecode.OpEq, bytecode.OpNe, bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe,
		bytecode.OpIs, bytecode.OpIsNot, bytecode.OpIn, bytecode.OpNotIn:
		return true
	}
	return false
}

// isAfter reports whether the block target comes after b.
func isAfter(target, b *basicblock) bool {
	for b = b.next; b != nil; b = b.next {
		if b == target {
			return true
		}
	}
	return false
}

// allConditionalAt reports whether all jumps are conditional ones of the line.
func allConditionalAt(jumps []*cfgInstr, line int32) bool {
	for _, j := range jumps {
		if !isConditionalJump(j.in.Op) || j.loc.Line != line {
			return false
		}
	}
	return true
}

// storeResults lets an instruction write its result to the variable that the
// OpMove after it stores it in, and takes that OpMove out. It returns the
// positions of these stores, in the order of the instructions. shared has the
// variables that are cells too: an inlined comprehension saves and restores
// them with moves that have their places (bytecode.CellMoves).
//
// Nothing else may read the result, and nothing but the instruction may lead to
// the store: no jump and no handler. The store has the line of the instruction,
// or it would have a LINE event of its own (a value on the line after the "=").
// It has its handler too: that of a with statement begins with the store of
// what __enter__ returned.
func (g *cfgBuilder) storeResults(shared map[int32]bool) []bytecode.Position {
	var stores []bytecode.Position
	targets := g.jumpTargets()
	reads := g.registerReads()
	var last *cfgInstr // the instruction before, when nothing else leads to the next one
	for b := g.entryblock; b != nil; b = b.next {
		if targets[b] {
			last = nil
		}
		kept := b.instr[:0]
		for i := range b.instr {
			store := b.instr[i]
			if last != nil && store.in.Op == bytecode.OpMove && store.in.A < tempRegBase && !shared[store.in.A] &&
				store.in.B >= tempRegBase && store.in.B < cellRegBase && store.in.B == last.in.A && reads[store.in.B] == 1 &&
				store.loc.Line == last.loc.Line && store.except == last.except && bytecode.StoresResult(&last.in) {
				last.in.A = store.in.A
				stores = append(stores, store.loc)
				last = nil
				continue
			}
			kept = append(kept, store)
			last = &kept[len(kept)-1]
		}
		b.instr = kept
		if b.nofallthrough() {
			last = nil
		}
	}
	return stores
}

// toInstructionSequence is _PyCfg_OptimizedCfgToInstructionSequence, with the
// jumps, the locations and the exception table of assemble.c. The positions of
// the stores that instructions do themselves come after those of the
// instructions (bytecode.Code.Positions).
func (g *cfgBuilder) toInstructionSequence(shared map[int32]bool) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler) {
	g.removeRedundantNopsAndJumps() // convert_pseudo_ops

	/* Order of basic blocks must have been determined by now */
	g.normalizeJumps()

	jumpLines := g.jumpLines()
	lineno := int32(-1) // that of the block before, when it goes on to b
	goesOn := false
	for b := g.entryblock; b != nil; b = b.next {
		if line, ok := jumpLines[b]; ok {
			if goesOn && line != lineno {
				line = -1
			}
			lineno, goesOn = line, true
		}
		if len(b.instr) != 0 {
			lineno = b.removeStackOps(lineno)
			goesOn = !b.nofallthrough()
		}
	}
	g.passChainCleanups(jumpLines)
	stores := g.storeResults(shared)

	n := 0
	pcs := make(map[*basicblock]int32, g.nblocks)
	for b := g.entryblock; b != nil; b = b.next {
		pcs[b] = int32(n)
		n += len(b.instr)
	}
	instrs := make([]bytecode.Instr, 0, n)
	positions := make([]bytecode.Position, 0, n+len(stores))
	var handlers []bytecode.Handler
	var handler *exceptHandler
	for b := g.entryblock; b != nil; b = b.next {
		for i := range b.instr {
			instr := &b.instr[i]
			in := instr.in
			pc := int32(len(instrs))
			if instr.target != nil {
				target := pcs[instr.target]
				switch in.Op {
				case bytecode.OpJump:
					// resolve_unconditional_jumps
					if target <= pc && in.Flags&jumpNoInterrupt == 0 {
						in.Op = bytecode.OpJumpBackward
					}
					in.A = target
				case bytecode.OpForIter, bytecode.OpSend:
					in.C = target
				default:
					in.B = target
				}
				if isConditionalJump(in.Op) {
					in.Flags &= bytecode.InstrFlagJumpAfterTaken | bytecode.InstrFlagJumpAfterNotTaken
				} else if isUnconditionalJump(in.Op) {
					in.Flags = 0
				}
			} else if in.Op == bytecode.OpNop {
				in.Flags &= bytecode.InstrFlagReturnGenerator
			}
			if h := instr.except; h != handler {
				if handler != nil {
					handlers[len(handlers)-1].End = pc
				}
				if h != nil {
					handlers = append(handlers, bytecode.Handler{Start: pc, Target: pcs[h.target], Reg: h.reg, Lasti: h.lasti})
				}
				handler = h
			}
			instrs = append(instrs, in)
			positions = append(positions, instr.loc)
		}
	}
	if handler != nil {
		handlers[len(handlers)-1].End = int32(len(instrs))
	}
	return instrs, append(positions, stores...), handlers
}
