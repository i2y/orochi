// The program for CPython's stack machine that does what the register
// instructions of a code object do (codeunits.go).
//
// orochi: the compiler has CPython's flow graph, and evaluates in CPython's
// order, so an operation finds the results of the operations before it where
// CPython's stack has them. What the registers leave out are the loads of the
// fast locals that an operation names as its operands, the stores of a result
// that goes to a fast local, and the instructions that move and drop stack
// entries (COPY, SWAP, POP_TOP). The translation follows the stack, entry by
// entry, through the instructions, and adds them.
//
// An operand that is a fast local is loaded before the operands above it are
// computed: the a of a + f(x) before f. The translation finds that at the
// addition, notes the load for the instruction at which the computation of f(x)
// began, and starts again (cuHoist). It ends when a run finds nothing new, which
// is the second or the third for most code. It gives up on code that has no
// such program, which the compiler makes little of.

package vm

import (
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// cuHoist is what an earlier run found has to happen before an instruction: the
// load of a local for the operand number operand, of count, of the instruction
// user, or, for local -1, the move of the entries of regs to the top of the
// stack. A temporary register in local is a copy of its entry, and cuBuildClass
// the LOAD_BUILD_CLASS and the NULL of a class statement.
type cuHoist struct {
	local          int32
	regs           []int32
	user           int32
	operand, count int
	item           *cuItem // the instruction that it became, in the last run
}

// cuUse is the operand number operand of the instruction user.
type cuUse struct {
	user    int32
	operand int
}

// cuPoint is a place between two instructions: before the hoist h of the
// instruction pc, or, for a nil h, after its hoists. pc is -1 for no place.
type cuPoint struct {
	pc int32
	h  *cuHoist
}

var cuNoPoint = cuPoint{pc: -1}

const cuBuildClass = -2

// cuSlot is an entry of the stack.
type cuSlot struct {
	// regs are the temporary registers that hold its value.
	regs []int32
	// hoist is set for a local that was loaded for an operand.
	hoist *cuHoist
	// aux is set for the second entry of an iterator, and generator for that of
	// the generator expression of any(), all(), tuple(), list() and set().
	aux, generator bool
	// saved is set for the value of a variable that a comprehension saves.
	saved bool
}

// cuBound is a temporary register whose value is in a fast local, since the
// OpMove at pc.
type cuBound struct{ reg, local, pc int32 }

// cuBranch is a conditional jump that the control flow has gone through: the
// height of the stack after it, and where the computation of its condition
// began.
type cuBranch struct {
	parent *cuBranch
	depth  int
	height int
	start  cuPoint
}

// cuState is the state of the stack. starts has for each entry the place where
// the stack was last as low as below it.
type cuState struct {
	slots  []cuSlot
	starts []cuPoint
	bound  []cuBound
	branch *cuBranch
}

func (s *cuState) clone() *cuState {
	return &cuState{slots: slices.Clone(s.slots), starts: slices.Clone(s.starts), bound: slices.Clone(s.bound), branch: s.branch}
}

func (s *cuState) push(slot cuSlot, start cuPoint) {
	s.slots = append(s.slots, slot)
	s.starts = append(s.starts, start)
}

func (s *cuState) truncate(n int) {
	s.slots, s.starts = s.slots[:n], s.starts[:n]
}

// dead reports whether live has no register of the entry i that no entry above
// it has.
func (s *cuState) dead(i int, live []uint64) bool {
	slot := &s.slots[i]
	if slot.aux {
		return i > 0 && s.dead(i-1, live)
	}
	return slot.hoist == nil && !slices.ContainsFunc(slot.regs, func(r int32) bool {
		return hasRegister(live, r) && !slices.ContainsFunc(s.slots[i+1:], func(o cuSlot) bool { return slices.Contains(o.regs, r) })
	})
}

// fits reports whether the entries of s and o are the same as far as live
// tells.
func (s *cuState) fits(o *cuState, live []uint64) bool {
	if len(s.slots) != len(o.slots) {
		return false
	}
	has := func(p, q *cuSlot) bool {
		return !slices.ContainsFunc(p.regs, func(r int32) bool { return hasRegister(live, r) && !slices.Contains(q.regs, r) })
	}
	for i := range s.slots {
		p, q := &s.slots[i], &o.slots[i]
		if p.aux != q.aux || p.hoist != q.hoist || !has(p, q) || !has(q, p) {
			return false
		}
	}
	return true
}

func hasRegister(set []uint64, r int32) bool {
	return int(uint(r)/64) < len(set) && set[uint(r)/64]&(1<<(uint(r)%64)) != 0
}

// cuRegion is a basic block of orochi's instructions, from start to before end.
type cuRegion struct {
	start, end int32
	// loop is set when a way into it comes from a region that is translated
	// after it.
	loop bool
	// entered is set when it is not a part of the block before it: a jump or
	// an exception goes to it.
	entered bool
	// spare is set for a handler that no instruction needs, as nothing in its try
	// statement raises. CPython's program has it nevertheless.
	spare *cuSpare
	// extra is set when only such handlers go to it. These regions are first in
	// the order, and their ways into the others the last ones there.
	extra bool

	// The run.
	edges  []*cuEdge
	entry  *cuState
	blocks []*cuBlock
	pads   []cuPad
}

// cuEdge is a way into a region, from the end of block at the instruction pc,
// with the state that it brings: the jump item, or for nil from one block into
// the next. A conditional one has no place of its own for instructions.
type cuEdge struct {
	pc          int32
	block       *cuBlock
	item        *cuItem
	state       *cuState
	conditional bool
	extra       bool // from an extra region
}

// cuPad is a block that only some ways into the region after it go through.
// falls is set when the block before it goes on in it.
type cuPad struct {
	block *cuBlock
	falls bool
}

// cuTranslator translates a code object.
type cuTranslator struct {
	in   *codeUnitsInput
	nl   int32 // the number of localsplus
	live [][]uint64
	// handlerLive are the registers that a handler needs from the instructions
	// that it protects.
	handlerLive [][]uint64
	handlerAt   []int32
	regions     []*cuRegion // by the index of their first instruction
	order       []*cuRegion // the reachable ones, in the order of the translation
	spares      []*cuSpare
	sends       map[int32]int32 // asyncForEnds
	notTaken    map[int32]bool
	receiver    map[int32]int32 // the receiver of the OpSend that goes to an instruction

	// What the runs find.
	hoists  map[int32][]*cuHoist
	late    map[cuUse]bool // the copies that cannot come before their instruction
	lifted  map[int32]bool
	copied  map[int32]bool // the OpMoves to a local that keep the value on the stack
	limit   map[int32]int  // the largest stack depths of the handlers
	changed bool
	failed  bool
	why     string

	// The run.
	pc       int32
	st       *cuState
	region   *cuRegion
	block    *cuBlock // the current one
	after    []uint64 // the registers that are live after the instruction
	sendPads map[int32]*cuBlock
	sendIn   map[int32]*cuState
	chain    *cuChain
	fallItem *cuItem // the jump at the end of a region to the next one
	main     []*cuItem
	resume   *cuItem
	direct   map[int32]bool // the registers of the NULLs that calls do not have
	class    int32          // the register of the NULL that a hoist has pushed
	null     *cuItem        // and its PUSH_NULL
	saved    int32          // the instruction that makes the result of a comprehension
	depth    map[int32]int  // the stack depths of the handlers
	started  map[int32]int  // and those where the first range of each starts
	skip     bool           // the next instruction is part of this one
}

// cuChain is the block that the comparisons of a chain go to when one is false
// (codegen_jump_if): it drops the operand that the next one would have, and
// jumps to the instruction to.
type cuChain struct {
	block *cuBlock
	state *cuState
	to    int32
}

func isConditionalOp(op bytecode.Op) bool {
	switch op {
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		return true
	}
	return false
}

// cuMaxRuns bounds the runs of the translation.
const cuMaxRuns = 20

// cuMaxSpareSearch bounds the search for the stacks of the spare handlers, each
// of which looks at the instructions before it.
const cuMaxSpareSearch = 1 << 24

// stackProgram returns the program of in, or nil when it finds none.
func stackProgram(in *codeUnitsInput, handlerAt []int32) *cuProgram {
	if t := newTranslator(in, handlerAt); t != nil {
		return t.translate()
	}
	return nil
}

func (t *cuTranslator) translate() *cuProgram {
	for range cuMaxRuns {
		t.changed, t.failed = false, false
		t.run()
		if !t.changed {
			if t.failed {
				return nil
			}
			return t.program()
		}
	}
	t.failed = false
	t.fail("no end")
	return nil
}

func newTranslator(in *codeUnitsInput, handlerAt []int32) *cuTranslator {
	n := len(in.instrs)
	if n*((in.nregs+63)/64) > maxLivenessWords {
		return nil
	}
	// PUSH_EXC_INFO raises nothing: what the handler of its range needs is not
	// needed before it.
	handlers := slices.Clone(in.handlers)
	for i := range handlers {
		if h := &handlers[i]; h.Start < h.End && in.instrs[h.Start].Op == bytecode.OpPushExcInfo {
			h.Start++
		}
	}
	t := &cuTranslator{
		in: in, nl: int32(len(in.kinds)), handlerAt: handlerAt,
		live: bytecode.LiveInRegisters(&bytecode.Code{Instrs: in.instrs, Handlers: handlers,
			NRegs: in.nregs - len(in.kinds)}, len(in.kinds)),
		regions: make([]*cuRegion, n), receiver: make(map[int32]int32),
		hoists: make(map[int32][]*cuHoist), late: make(map[cuUse]bool), lifted: make(map[int32]bool), copied: make(map[int32]bool),
		limit: make(map[int32]int),
	}
	t.sends, t.notTaken = asyncForEnds(in)
	starts, entered := make([]bool, n+1), make([]bool, n)
	starts[0] = true
	for pc := range in.instrs {
		ins := &in.instrs[pc]
		target, falls := bytecode.ControlFlow(ins)
		if target >= 0 {
			starts[target], entered[target] = true, true
		}
		if target >= 0 || !falls {
			starts[pc+1] = true
		}
		if isConditionalOp(ins.Op) && ins.Flags&bytecode.InstrFlagJumpAfterNotTaken != 0 && pc+1 < n {
			entered[pc+1] = true
		}
		if ins.Op == bytecode.OpSend {
			t.receiver[ins.C] = ins.B
		}
	}
	for _, h := range in.handlers {
		starts[h.Target], entered[h.Target] = true, true
		live := slices.Clone(t.live[h.Target])
		for r := h.Reg; r <= h.Reg+int32(boolToInt(h.Lasti)); r++ {
			if int(r)/64 < len(live) {
				live[r/64] &^= 1 << (uint(r) % 64)
			}
		}
		t.handlerLive = append(t.handlerLive, live)
	}
	var r *cuRegion
	for pc := range n {
		if starts[pc] {
			r = &cuRegion{start: int32(pc), entered: entered[pc]}
			t.regions[pc] = r
		}
		r.end = int32(pc) + 1
	}
	for _, r := range t.regions {
		if r != nil && r.start != 0 && !r.entered && in.instrs[r.start].Op == bytecode.OpPushExcInfo {
			r.spare, r.entered = t.newSpare(r), true
			t.spares = append(t.spares, r.spare)
		}
	}
	if n*len(t.spares) > cuMaxSpareSearch {
		return nil
	}
	t.sortRegions()
	return t
}

// sortRegions finds the order of the translation: a region comes after the
// ways into it, but for those of loops.
func (t *cuTranslator) sortRegions() {
	successors := func(r *cuRegion) []int32 {
		var next []int32
		target, falls := bytecode.ControlFlow(&t.in.instrs[r.end-1])
		if falls && int(r.end) < len(t.in.instrs) {
			next = append(next, r.end)
		}
		if target >= 0 {
			next = append(next, int32(target))
		}
		previous := int32(-1)
		for pc := r.start; pc < r.end; pc++ {
			if h := t.handlerAt[pc]; h != previous && h >= 0 {
				next = append(next, t.in.handlers[h].Target)
			}
			previous = t.handlerAt[pc]
		}
		return next
	}
	type visit struct {
		r    *cuRegion
		next []int32
	}
	number := make(map[*cuRegion]int)
	seen := make(map[*cuRegion]bool)
	var stack []visit
	add := func(r *cuRegion) {
		if !seen[r] {
			seen[r] = true
			stack = append(stack, visit{r, successors(r)})
		}
	}
	visitAll := func(root *cuRegion) {
		add(root)
		for len(stack) != 0 {
			v := &stack[len(stack)-1]
			if len(v.next) == 0 {
				t.order = append(t.order, v.r)
				stack = stack[:len(stack)-1]
				continue
			}
			r := t.regions[v.next[len(v.next)-1]]
			v.next = v.next[:len(v.next)-1]
			add(r)
		}
	}
	visitAll(t.regions[0])
	n := len(t.order)
	for _, s := range t.spares {
		visitAll(s.region)
	}
	for _, r := range t.order[n:] {
		r.extra = true
	}
	slices.Reverse(t.order)
	for i, r := range t.order {
		number[r] = i
	}
	for i, r := range t.order {
		for _, to := range successors(r) {
			if to := t.regions[to]; number[to] <= i {
				to.loop = true
			}
		}
	}
}

func (t *cuTranslator) fail(why string) {
	if !t.failed {
		t.failed, t.why = true, why
	}
}

/* Emitting */

// outsideThrow returns the index of the handler that protects the current
// instruction, or -1. Of the instructions of a send loop CLEANUP_THROW protects
// the YIELD_VALUE only: for the others it is the handler of the SEND before it.
func (t *cuTranslator) outsideThrow() int32 {
	h := t.handlerAt[t.pc]
	if h < 0 {
		return h
	}
	r := &t.in.handlers[h]
	if t.in.instrs[r.Target].Op != bytecode.OpCleanupThrow || r.Start <= 0 {
		return h
	}
	return t.handlerAt[r.Start-1]
}

func (t *cuTranslator) emit(op uint8, arg int32) *cuItem {
	return t.emitAt(op, arg, t.in.positions[t.pc])
}

func (t *cuTranslator) emitAt(op uint8, arg int32, pos bytecode.Position) *cuItem {
	it := &cuItem{op: op, arg: max(arg, 0), pos: pos, exc: t.handlerAt[t.pc]}
	t.block.items = append(t.block.items, it)
	return it
}

// last returns the last instruction of the current block, or nil.
func (t *cuTranslator) last() *cuItem {
	if items := t.block.items; len(items) != 0 {
		return items[len(items)-1]
	}
	return nil
}

// startBlock starts a block of the region.
func (t *cuTranslator) startBlock() {
	t.block = &cuBlock{depth: len(t.st.slots)}
	t.region.blocks = append(t.region.blocks, t.block)
}

func (t *cuTranslator) swap(i int) {
	n := len(t.st.slots)
	t.emit(cpOpcode_SWAP, int32(i))
	t.st.slots[n-1], t.st.slots[n-i] = t.st.slots[n-i], t.st.slots[n-1]
}

func (t *cuTranslator) popTop() {
	t.emit(cpOpcode_POP_TOP, 0)
	t.st.truncate(len(t.st.slots) - 1)
}

/* Registers and entries */

// find returns the index of the highest entry that holds the register r, or -1.
func (t *cuTranslator) find(r int32) int {
	for i := len(t.st.slots) - 1; i >= 0; i-- {
		if s := &t.st.slots[i]; !s.aux && slices.Contains(s.regs, r) {
			return i
		}
	}
	return -1
}

// width returns the number of entries of the value at the index i.
func (t *cuTranslator) width(i int) int {
	if i+1 < len(t.st.slots) && t.st.slots[i+1].aux {
		return 2
	}
	return 1
}

// writes reports whether the instruction writes the register r.
func (t *cuTranslator) writes(r int32) bool {
	_, w := bytecode.RegEffects(nil, t.in.instrs[t.pc])
	return slices.Contains(w, r)
}

// needed reports whether the value of the register r is read after the
// instruction.
func (t *cuTranslator) needed(r int32) bool {
	if !hasRegister(t.after, r) {
		return false
	}
	h := t.handlerAt[t.pc]
	return !t.writes(r) || h >= 0 && hasRegister(t.handlerLive[h], r)
}

// dies reports whether nothing reads the entry i after the instruction.
func (t *cuTranslator) dies(i int) bool {
	s := &t.st.slots[i]
	if s.hoist != nil {
		return true
	}
	return !slices.ContainsFunc(s.regs, func(r int32) bool {
		return t.needed(r) && !slices.ContainsFunc(t.st.slots, func(o cuSlot) bool {
			return !o.aux && len(o.regs) != 0 && &o.regs[0] != &s.regs[0] && slices.Contains(o.regs, r)
		})
	})
}

// kill takes the register r, which is about to be written, off the entries.
func (t *cuTranslator) kill(r int32) {
	if r < t.nl {
		t.st.bound = slices.DeleteFunc(t.st.bound, func(b cuBound) bool {
			if b.local != r {
				return false
			}
			if t.needed(b.reg) {
				t.keep(b)
			}
			return true
		})
		return
	}
	t.st.bound = slices.DeleteFunc(t.st.bound, func(b cuBound) bool { return b.reg == r })
	for i := range t.st.slots {
		if s := &t.st.slots[i]; slices.Contains(s.regs, r) {
			s.regs = slices.DeleteFunc(slices.Clone(s.regs), func(q int32) bool { return q == r })
		}
	}
}

// keep notes that the value of b must stay on the stack: its local changes.
func (t *cuTranslator) keep(b cuBound) {
	if t.copied[b.pc] {
		t.fail("bound register")
	}
	t.copied[b.pc] = true
	t.changed = true
}

// boundTo returns the local that has the value of the register r, or -1.
func (t *cuTranslator) boundTo(r int32) int32 {
	for _, b := range t.st.bound {
		if b.reg == r {
			return b.local
		}
	}
	return -1
}

// cleanup drops the entries on top of the stack that live does not have.
func (t *cuTranslator) cleanup(live []uint64) {
	for n := len(t.st.slots); n > 0 && t.st.dead(n-1, live); n-- {
		t.popTop()
	}
}

/* Operands */

// cuOperand is an operand of an instruction: an entry of the stack that it
// takes, or, with peek, only reads.
type cuOperand struct {
	reg  int32
	peek bool
}

// insertHoist adds h at the place p.
func (t *cuTranslator) insertHoist(p cuPoint, h *cuHoist) {
	list := t.hoists[p.pc]
	i := len(list)
	if p.h != nil {
		if i = slices.Index(list, p.h); i < 0 {
			t.fail("lost hoist")
			return
		}
	}
	t.hoists[p.pc] = slices.Insert(list, i, h)
	t.changed = true
}

// loadPosition returns the position of the load of a local for the operand i of
// count of the instruction pc. orochi: the instruction has the position of its
// expression, which the name of its first operand begins and that of its last
// ends.
func (t *cuTranslator) loadPosition(pc, local int32, i, count int) bytecode.Position {
	pos := t.in.positions[pc]
	n := int32(0)
	if v := t.in.names[local]; PyUnicode_Check(v) {
		name := asStr(v).goString()
		if strings.HasPrefix(name, ".") {
			return pos // the iterable of a comprehension, which has no name
		}
		n = int32(len(name))
	}
	if pos.Line < 0 || pos.Col < 0 || pos.EndCol < 0 || pos.Line == pos.EndLine && pos.EndCol-pos.Col < n {
		return pos
	}
	switch op := t.in.instrs[pc].Op; {
	case op == bytecode.OpStoreAttr && i == 0, op == bytecode.OpStoreItem && i == 0, op == bytecode.OpStoreSlice && i == 0:
		return pos // the value is elsewhere
	case op == bytecode.OpStoreAttr || (op == bytecode.OpStoreItem || op == bytecode.OpStoreSlice) && i == 1,
		i == 0 && count > 1, op == bytecode.OpLoadAttr, op == bytecode.OpLoadMethod, op == bytecode.OpDeleteAttr:
		return bytecode.Position{Line: pos.Line, EndLine: pos.Line, Col: pos.Col, EndCol: pos.Col + n}
	case i == count-1:
		end := pos.EndCol
		switch op {
		case bytecode.OpGetItem, bytecode.OpDeleteItem, bytecode.OpStoreItem, bytecode.OpBinarySlice, bytecode.OpStoreSlice:
			end--
		}
		if end-n >= 0 {
			return bytecode.Position{Line: pos.EndLine, EndLine: pos.EndLine, Col: end - n, EndCol: end}
		}
	}
	return pos
}

// load pushes the value of the operand i of count: a local, or a copy of the
// entry of a register.
func (t *cuTranslator) load(r int32, i, count int) {
	local := r
	if local >= t.nl {
		if j := t.find(r); j >= 0 {
			t.emit(cpOpcode_COPY, int32(len(t.st.slots)-j))
			t.st.push(cuSlot{}, cuPoint{pc: t.pc})
			return
		}
		if local = t.boundTo(r); local < 0 {
			t.fail("operand without a value")
			return
		}
	}
	t.emitAt(cpOpcode_LOAD_FAST, local, t.loadPosition(t.pc, local, i, count))
	t.st.push(cuSlot{}, cuPoint{pc: t.pc})
}

// take puts the operands on top of the stack, in order, and takes them off,
// but for the first ones that are only read. It returns the place where the
// computation of the first that it takes off began.
func (t *cuTranslator) take(ops ...cuOperand) cuPoint {
	st := t.st
	idx := make([]int, len(ops)) // the index of the entry of each, or -1
	for i, o := range ops {
		idx[i] = slices.IndexFunc(st.slots, func(s cuSlot) bool {
			return s.hoist != nil && s.hoist.user == t.pc && s.hoist.operand == i
		})
		if idx[i] < 0 && o.reg >= t.nl {
			if j := t.find(o.reg); j >= 0 && !slices.Contains(idx[:i], j) && (o.peek || t.dies(j)) {
				idx[i] = j
			}
		}
	}
	// The entries of the operands from top on are the highest ones, in order.
	if n := len(st.slots); n != 0 && len(ops) == 2 && !ops[0].peek && idx[1] < 0 && ops[1].reg >= t.nl && t.find(ops[1].reg) == n-1 {
		// The middle operand of a chain of comparisons stays under the two
		// (codegen_compare).
		local := ops[0].reg
		if local >= t.nl {
			local = t.boundTo(local)
		}
		if idx[0] >= 0 && idx[0] == n-2 {
			start := st.starts[n-2]
			t.swap(2)
			t.emit(cpOpcode_COPY, 2)
			st.truncate(n - 1)
			return start
		} else if p := st.starts[n-1]; idx[0] < 0 && local >= 0 && p.pc >= 0 {
			t.insertHoist(p, &cuHoist{local: local, user: t.pc, count: 2})
		}
	}
	k, top, inOrder := len(st.slots), len(ops), true
	for i := len(ops) - 1; i >= 0; i-- {
		if idx[i] < 0 {
			continue
		}
		if idx[i]+t.width(idx[i]) != k {
			inOrder = false
			break
		}
		k, top = idx[i], i
	}
	first := cuNoPoint
	hoisted := make([]bool, len(ops))
	if inOrder {
		above, low := cuNoPoint, 0
		for i := len(ops) - 1; i >= 0; i-- {
			if idx[i] >= 0 {
				above, low = st.starts[idx[i]], idx[i]
				continue
			}
			local := ops[i].reg
			if local >= t.nl {
				if j := t.find(local); j >= low || j >= 0 && t.late[cuUse{t.pc, i}] {
					continue // a copy of what is above, or of what was made after it
				} else if j < 0 {
					local = t.boundTo(local)
				}
			}
			if local < 0 || above.pc < 0 {
				continue
			}
			h := &cuHoist{local: local, user: t.pc, operand: i, count: len(ops)}
			t.insertHoist(above, h)
			hoisted[i] = true
			above = cuPoint{pc: above.pc, h: h}
			if i == 0 {
				first = above
			}
		}
	} else if top < len(ops) && !t.lifted[t.pc] {
		// The entries of the operands before top are under others. They come up
		// before those of the operands from top on are computed.
		t.lifted[t.pc] = true
		h := &cuHoist{local: -1, user: t.pc}
		for i := range top {
			if idx[i] >= 0 && len(st.slots[idx[i]].regs) != 0 {
				h.regs = append(h.regs, st.slots[idx[i]].regs[0])
			}
		}
		if p := st.starts[idx[top]]; p.pc >= 0 && len(h.regs) != 0 {
			t.insertHoist(p, h)
		}
	}
	for i, o := range ops {
		if idx[i] < 0 && !hoisted[i] {
			idx[i] = len(st.slots)
			t.load(o.reg, i, len(ops))
			if t.failed {
				return cuNoPoint
			}
		}
	}
	var want []int
	for i := range ops {
		if idx[i] >= 0 {
			for w := range t.width(idx[i]) {
				want = append(want, idx[i]+w)
			}
		}
	}
	base := len(st.slots) - len(want)
	for i := 0; i < len(ops) && ops[i].peek; i++ {
		if idx[i] >= 0 {
			base += t.width(idx[i])
		}
	}
	t.arrange(want)
	if first == cuNoPoint {
		if first = (cuPoint{pc: t.pc}); base < len(st.slots) {
			first = st.starts[base]
		}
	}
	st.truncate(base)
	return first
}

// arrange moves the entries want, by their indices, to the top of the stack, in
// that order.
func (t *cuTranslator) arrange(want []int) {
	n := len(t.st.slots)
	low := n
	for _, i := range want {
		low = min(low, i)
	}
	order := make([]int, 0, n-low)
	for i := low; i < n; i++ {
		if !slices.Contains(want, i) {
			order = append(order, i)
		}
	}
	order = append(order, want...)
	// The entry order[p] goes to low+p; cur[p] is the one that is there.
	cur, dest := make([]int, n-low), make([]int, n-low)
	for p := range cur {
		cur[p] = low + p
		dest[order[p]-low] = p
	}
	top := len(cur) - 1
	for top > 0 {
		p := dest[cur[top]-low]
		if p == top {
			// The top is right: take one that is not.
			if p = slices.IndexFunc(cur, func(i int) bool { return cur[dest[i-low]] != i }); p < 0 {
				return
			}
		}
		t.swap(top - p + 1)
		cur[top], cur[p] = cur[p], cur[top]
	}
}

// produce pushes the results regs of an operation whose first operand began at
// start, and stores those that go to locals.
func (t *cuTranslator) produce(start cuPoint, regs ...int32) {
	for _, r := range regs {
		t.kill(r)
	}
	for _, r := range regs {
		slot := cuSlot{}
		if r >= t.nl {
			slot.regs = []int32{r}
		}
		t.st.push(slot, start)
		start = cuPoint{pc: t.pc}
	}
	for i := len(regs) - 1; i >= 0; i-- {
		if regs[i] < t.nl {
			if i != len(regs)-1 && regs[i+1] >= t.nl {
				t.fail("results in locals and registers")
				return
			}
			t.emit(cpOpcode_STORE_FAST, regs[i])
			t.st.truncate(len(t.st.slots) - 1)
		}
	}
}

/* Control flow */

// drop takes the entries off the stack that live does not have.
func (t *cuTranslator) drop(live []uint64) {
	st := t.st
	t.cleanup(live)
	for i := len(st.slots) - 2; i >= 0; i-- {
		if st.slots[i].aux || !st.dead(i, live) {
			continue
		}
		t.dropEntry(i)
	}
}

// dropEntry takes the value at the index i off the stack. It returns the last
// instruction for that.
func (t *cuTranslator) dropEntry(i int) *cuItem {
	w, n := t.width(i), len(t.st.slots)
	if i+w == n-1 {
		// SWAP and POP_TOP leave the entry above it in its place.
		t.swap(w + 1)
	} else {
		var want []int
		for j := range w {
			want = append(want, i+j)
		}
		t.arrange(want)
	}
	for range w {
		t.popTop()
	}
	return t.last()
}

// needsDrop reports whether drop has something to do, or, without buried,
// cleanup has.
func (s *cuState) needsDrop(live []uint64, buried bool) bool {
	if !buried {
		return len(s.slots) != 0 && s.dead(len(s.slots)-1, live)
	}
	for i := range s.slots {
		if s.dead(i, live) {
			return true
		}
	}
	return false
}

// dropOn takes the entries off that r does not need on the way e into it: those
// on top of the stack, and with buried those under others too.
func (t *cuTranslator) dropOn(e *cuEdge, r *cuRegion, buried bool) {
	live := t.live[r.start]
	if !e.state.needsDrop(live, buried) {
		return
	}
	drop := t.cleanup
	if buried {
		drop = t.drop
	}
	st, block, pc := t.st, t.block, t.pc
	t.st, t.pc = e.state, e.pc
	if e.conditional {
		if e.item.target == nil {
			t.block = &cuBlock{depth: len(t.st.slots)}
			r.pads = append(r.pads, cuPad{block: t.block})
			e.item.target = t.block
		} else {
			t.block = e.item.target // the pad of an earlier drop
		}
		drop(live)
	} else {
		t.block = e.block
		n := len(t.block.items)
		if e.item != nil {
			t.block.items = t.block.items[:n-1]
		}
		drop(live)
		if e.item != nil {
			t.block.items = append(t.block.items, e.item)
		}
	}
	t.st, t.block, t.pc = st, block, pc
}

// goTo records a way into the region of the instruction to, with the current
// state.
func (t *cuTranslator) goTo(to int32, item *cuItem, conditional bool) {
	r := t.regions[to]
	if item != nil && item.target == nil {
		item.to = to + 1
	}
	e := &cuEdge{pc: t.pc, block: t.block, item: item, state: t.st.clone(), conditional: conditional, extra: t.region.extra}
	if r.entry == nil {
		r.edges = append(r.edges, e)
		return
	}
	// The end of a loop.
	t.dropOn(e, r, false)
	if !e.state.fits(r.entry, t.live[to]) {
		t.dropOn(e, r, true)
	}
	if !e.state.fits(r.entry, t.live[to]) {
		t.fail("end of a loop with another stack")
	}
}

// jumpToChain makes the conditional jump item go to the block at the end of the
// chain of comparisons that it is of, and on from there to the instruction to.
func (t *cuTranslator) jumpToChain(item *cuItem, to int32) {
	if c := t.chain; c != nil {
		if c.to != to || !c.state.fits(t.st, t.live[to]) {
			t.fail("comparisons with other stacks")
			return
		}
		item.target = c.block
		return
	}
	st, block := t.st, t.block
	t.chain = &cuChain{block: &cuBlock{depth: len(st.slots)}, state: st.clone(), to: to}
	item.target = t.chain.block
	t.st, t.block = st.clone(), t.chain.block
	t.drop(t.live[to])
	t.goTo(to, t.emit(cpOpcode_JUMP_FORWARD, 0), false)
	t.st, t.block = st, block
}

// endsSend reports whether the stack has the iterator of an OpSend that goes to
// the instruction to under its result.
func (t *cuTranslator) endsSend(to int32) bool {
	r, ok := t.receiver[to]
	n := len(t.st.slots)
	return ok && n >= 3 && t.st.slots[n-2].aux && slices.Contains(t.st.slots[n-3].regs, r)
}

// sendPad returns the block with the END_SEND of the OpSend that goes to the
// instruction to.
func (t *cuTranslator) sendPad(to int32) *cuBlock {
	if b := t.sendPads[to]; b != nil {
		if !t.sendIn[to].fits(t.st, t.live[to]) {
			t.fail("END_SEND with another stack")
		}
		return b
	}
	saved, block := t.st, t.block
	t.sendIn[to] = saved.clone()
	t.st = saved.clone()
	t.block = &cuBlock{depth: len(t.st.slots)}
	b := t.block
	t.regions[to].pads = append(t.regions[to].pads, cuPad{block: b})
	t.sendPads[to] = b
	t.emit(cpOpcode_END_SEND, 0)
	if t.notTaken[to] {
		t.emit(cpOpcode_NOT_TAKEN, 0)
	}
	n := len(t.st.slots)
	value, start := t.st.slots[n-1], t.st.starts[n-3]
	t.st.truncate(n - 3)
	t.st.push(value, start)
	t.goTo(to, nil, false)
	t.st, t.block = saved, block
	return b
}

// fallInto ends a region that goes on in that of the instruction to.
func (t *cuTranslator) fallInto(to int32) {
	item := t.fallItem
	t.fallItem = nil
	if item != nil || !t.endsSend(to) {
		t.goTo(to, item, false)
		return
	}
	b := t.sendPad(to)
	pads := t.regions[to].pads
	for i := range pads {
		if pads[i].block == b {
			pads[i].falls = true
		}
	}
}

// enter sets the state at the start of r from the ways into it. The entries
// that nothing needs any more leave the stack in r when all ways bring the same
// ones, and before it otherwise. Those under others stay where they are, as they
// do in CPython's programs, unless the ways differ.
func (t *cuTranslator) enter(r *cuRegion) {
	if len(r.edges) == 0 {
		t.fail("region without a way into it")
		return
	}
	live := t.live[r.start]
	if r.loop {
		for _, e := range r.edges {
			t.dropOn(e, r, false)
		}
	}
	same := true
	for _, e := range r.edges[1:] {
		same = same && e.state.fits(r.edges[0].state, live)
	}
	if !same {
		for _, e := range r.edges {
			t.dropOn(e, r, true)
		}
	}
	st := r.edges[0].state.clone()
	for _, e := range r.edges[1:] {
		if !e.state.fits(st, live) {
			t.fail("ways with other stacks")
			return
		}
		// common is the last branch before the two ways part.
		common, b := st.branch, e.state.branch
		for common != b {
			if b == nil || common != nil && common.depth >= b.depth {
				common = common.parent
			} else {
				b = b.parent
			}
		}
		for i := range st.starts {
			if st.starts[i] != e.state.starts[i] {
				st.starts[i] = cuNoPoint
				if common != nil && common.height == i {
					st.starts[i] = common.start
				}
			}
		}
		if st.branch != e.state.branch && common != nil {
			common = common.parent
		}
		st.branch = common
		for i := range st.slots {
			s, q := &st.slots[i], &e.state.slots[i]
			s.regs = slices.DeleteFunc(slices.Clone(s.regs), func(r int32) bool { return !slices.Contains(q.regs, r) })
		}
		// A register that is in a local on one way only stays on the stack.
		for _, list := range [2][2][]cuBound{{st.bound, e.state.bound}, {e.state.bound, st.bound}} {
			for _, b := range list[0] {
				if hasRegister(live, b.reg) && !slices.ContainsFunc(list[1], func(o cuBound) bool { return o.reg == b.reg && o.local == b.local }) {
					t.keep(b)
				}
			}
		}
		st.bound = slices.DeleteFunc(st.bound, func(b cuBound) bool { return !slices.Contains(e.state.bound, b) })
	}
	t.st = st
}

/* The run */

func (t *cuTranslator) run() {
	n := int32(len(t.in.instrs))
	t.sendPads, t.sendIn = make(map[int32]*cuBlock), make(map[int32]*cuState)
	t.depth, t.started = make(map[int32]int), make(map[int32]int)
	t.main, t.resume, t.skip = make([]*cuItem, n), nil, false
	t.chain, t.fallItem = nil, nil
	t.direct, t.class, t.saved = make(map[int32]bool), -1, -1
	for _, r := range t.order {
		r.edges, r.entry, r.blocks, r.pads = nil, nil, nil, nil
	}
	for _, s := range t.spares {
		s.found, s.rank = nil, 0
	}
	waits := false // for the stack of a handler, which this run finds
	for _, r := range t.order {
		t.region = r
		if len(t.spares) != 0 && !r.extra {
			slices.SortStableFunc(r.edges, func(a, b *cuEdge) int {
				switch {
				case a.extra == b.extra:
					return 0
				case b.extra:
					return -1
				}
				return 1
			})
		}
		_, handler := t.depth[r.start]
		switch {
		case handler:
			if len(r.edges) != 1 || r.loop {
				t.fail("jump to a handler")
				return
			}
			t.st = r.edges[0].state.clone()
		case r.start == 0 && len(r.edges) == 0:
			t.st = &cuState{}
		case r.spare != nil:
			if len(r.edges) != 0 {
				t.fail("jump to a handler")
				return
			}
			if len(r.spare.stack) == 0 && len(r.spare.regs) != 0 {
				waits = true
				continue
			}
			t.st = r.spare.state(t)
		case waits && len(r.edges) == 0:
			continue
		default:
			t.enter(r)
		}
		if t.failed {
			return
		}
		r.entry = t.st.clone()
		t.pc = r.start
		switch {
		case r.start == 0:
			if r.loop {
				t.fail("loop at the start")
				return
			}
			t.startBlock()
			t.block.items = cuPrologue(t.in)
		case !r.entered:
			// The code after a conditional jump goes on in its block.
			t.block = r.edges[0].block
			t.pc = r.edges[0].pc
		default:
			t.startBlock()
		}
		items, top := len(t.block.items), len(t.st.slots)-1
		// What a conditional jump drops is its condition (x or y), the exception
		// of an except clause, or the subject of a match statement, which has the
		// line of the code after it.
		exception := func(pc int32) bool { return pc > 0 && t.in.instrs[pc-1].Op == bytecode.OpCheckExcMatch }
		subject := !r.entered && t.pc > 0 && top >= 0 && !slices.Contains(t.st.slots[top].regs, t.in.instrs[t.pc].A) && !exception(t.pc)
		t.cleanup(t.live[r.start])
		for _, it := range t.block.items[items:] {
			switch {
			case subject:
				it.pos = t.in.positions[r.start]
			case r.entered && !handler && len(r.edges) != 0 && !exception(r.edges[0].pc):
				it.pos = t.in.positions[r.edges[0].pc] // of the pattern that failed, or of the await
			}
		}
		if handler && t.in.instrs[r.start].Op == bytecode.OpMove {
			// The result of a comprehension goes before its variables get their
			// values again (pop_inlined_comprehension_state).
			if n, top := len(t.block.items), len(t.st.slots)-1; top > 0 && !t.st.slots[top-1].aux && t.st.dead(top-1, t.live[r.start]) {
				t.dropEntry(top - 1)
				for _, it := range t.block.items[n:] {
					it.pos = noPosition
				}
			}
		}
		previous := int32(-1)
		for pc := r.start; pc < r.end; pc++ {
			t.pc = pc
			if t.skip {
				t.skip = false
				continue
			}
			t.saveVariables(&t.in.instrs[pc])
			h := t.handlerAt[pc]
			if h >= 0 && h != previous {
				t.enterRange(&t.in.handlers[h])
			}
			previous = h
			in := &t.in.instrs[pc]
			target, falls := bytecode.ControlFlow(in)
			t.setAfter(target, falls)
			if pc == 0 && t.in.first > 1 {
				// The GET_ITER of a generator expression comes before its
				// RETURN_GENERATOR.
				t.emitAt(cpOpcode_RESUME, RESUME_AT_GEN_EXPR_START, noPosition)
			}
			if int(pc) == t.in.first && in.Op != bytecode.OpNop {
				t.resume = t.emitAt(cpOpcode_RESUME, RESUME_AT_FUNC_START, t.in.resumeLocation())
			}
			for _, h := range t.hoists[pc] {
				if t.hoist(h); t.failed {
					return
				}
			}
			for _, s := range t.spares {
				s.find(t, pc)
			}
			t.step(in)
			if t.failed {
				return
			}
			next := pc + 1
			if t.skip {
				next++
			}
			if falls && next < r.end && in.Op != bytecode.OpCleanupThrow {
				t.cleanup(t.live[next])
			}
		}
		if _, falls := bytecode.ControlFlow(&t.in.instrs[r.end-1]); falls {
			if r.end == n {
				t.fail("end without a return")
				return
			}
			t.fallInto(r.end)
		}
		if t.failed {
			return
		}
	}
	if t.chain != nil {
		t.fail("chain without an end")
	}
	for _, s := range t.spares {
		if !slices.EqualFunc(s.stack, s.found, func(a, b cuSlot) bool { return a.aux == b.aux && slices.Equal(a.regs, b.regs) }) {
			s.stack, t.changed = s.found, true
		}
	}
	if waits && !t.changed {
		t.fail("stack of a handler")
	}
}

// cuSpare is a handler that no range has. No instruction has the stack of its
// start, so it comes from one that has the same temporaries on the stack: the
// numbers of registers do not show the order.
type cuSpare struct {
	region *cuRegion
	regs   []int32 // the temporaries that are live at its start, without the exception
	lasti  int32   // the register of the index of the instruction that raised, or -1
	stack  []cuSlot

	// The run.
	found []cuSlot
	rank  int // of the stack found: 0 for none
}

func (t *cuTranslator) newSpare(r *cuRegion) *cuSpare {
	start := &t.in.instrs[r.start]
	s := &cuSpare{region: r, lasti: -1}
	for pc := r.start + 1; int(pc) < len(t.in.instrs); pc++ {
		in := &t.in.instrs[pc]
		if in.Op == bytecode.OpReraise && in.A == start.B {
			s.lasti = in.B
			break
		}
		if in.Op == bytecode.OpPopExcept && in.A == start.A {
			break
		}
	}
	for i := t.nl; int(i) < t.in.nregs; i++ {
		if i != start.B && i != s.lasti && hasRegister(t.live[r.start], i) {
			s.regs = append(s.regs, i)
		}
	}
	return s
}

// find looks for the stack of the handler in that of the instruction pc. The
// call of __exit__ of a with statement has the location of the handler.
func (s *cuSpare) find(t *cuTranslator, pc int32) {
	rank := 1
	if t.in.positions[pc] == t.in.positions[s.region.start] {
		rank = 2
	}
	if len(s.regs) == 0 || rank < s.rank || pc >= s.region.start {
		return
	}
	var stack []cuSlot
	n, below := 0, false
	for _, slot := range t.st.slots {
		if slot.aux {
			if below {
				stack = append(stack, cuSlot{aux: true, generator: slot.generator})
			}
			continue
		}
		i := slices.IndexFunc(slot.regs, func(r int32) bool { return slices.Contains(s.regs, r) })
		if below = i >= 0; below {
			stack = append(stack, cuSlot{regs: []int32{slot.regs[i]}})
			n++
		}
	}
	if n == len(s.regs) {
		s.found, s.rank = stack, rank
	}
}

// state returns the stack at the start of the handler: that of its try
// statement, the index of the instruction that raised and the exception.
func (s *cuSpare) state(t *cuTranslator) *cuState {
	st := &cuState{}
	for _, slot := range s.stack {
		st.push(slot, cuNoPoint)
	}
	if s.lasti >= 0 {
		st.push(cuSlot{regs: []int32{s.lasti}}, cuNoPoint)
	}
	st.push(cuSlot{regs: []int32{t.in.instrs[s.region.start].B}}, cuNoPoint)
	return st
}

// saveVariables brings the iterable of a comprehension above the variables that
// the instructions before in have saved, when in makes the result of the
// comprehension (push_inlined_comprehension_state).
func (t *cuTranslator) saveVariables(in *bytecode.Instr) {
	if in.Op != bytecode.OpBuildList && in.Op != bytecode.OpBuildSet && in.Op != bytecode.OpBuildMap || in.C != 0 || in.A < t.nl {
		return
	}
	items, n := t.block.items, 0
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].op == cpOpcode_LOAD_FAST_AND_CLEAR {
			n++
		} else if items[i].op != cpOpcode_MAKE_CELL {
			break
		}
	}
	if top := len(t.st.slots) - 1; n != 0 && top >= n && !t.st.slots[top-n].aux {
		t.swap(n + 1)
		t.saved = t.pc
	}
}

// setAfter sets the registers that are live after the instruction, and those of
// the handler that protects it.
func (t *cuTranslator) setAfter(target int, falls bool) {
	if t.after == nil {
		t.after = make([]uint64, len(t.live[0]))
	}
	clear(t.after)
	add := func(set []uint64) {
		for i, w := range set {
			t.after[i] |= w
		}
	}
	if falls && int(t.pc)+1 < len(t.live) {
		add(t.live[t.pc+1])
	}
	if target >= 0 {
		add(t.live[target])
	}
	if h := t.handlerAt[t.pc]; h >= 0 {
		add(t.handlerLive[h])
	}
}

// hoist does what an earlier run noted for this place.
func (t *cuTranslator) hoist(h *cuHoist) {
	at := cuPoint{pc: t.pc, h: h}
	switch {
	case h.local == cuBuildClass:
		pos := t.in.positions[h.user]
		t.main[h.user] = t.emitAt(cpOpcode_LOAD_BUILD_CLASS, 0, pos)
		t.null = t.emitAt(cpOpcode_PUSH_NULL, 0, pos)
		t.st.push(cuSlot{hoist: h}, at)
		t.st.push(cuSlot{hoist: h}, at)
		return
	case h.local >= t.nl:
		i := t.find(h.local)
		if i < 0 {
			// The value is made after this place, and the operand that begins
			// here comes above it later: the instruction makes the copy.
			t.hoists[t.pc] = slices.DeleteFunc(slices.Clone(t.hoists[t.pc]), func(o *cuHoist) bool { return o == h })
			t.late[cuUse{h.user, h.operand}] = true
			t.changed = true
			return
		}
		h.item = t.emitAt(cpOpcode_COPY, int32(len(t.st.slots)-i), t.in.positions[h.user])
		t.st.push(cuSlot{hoist: h}, at)
		return
	case h.local >= 0:
		h.item = t.emitAt(cpOpcode_LOAD_FAST, h.local, t.loadPosition(h.user, h.local, h.operand, h.count))
		t.st.push(cuSlot{hoist: h}, cuPoint{pc: t.pc, h: h})
		return
	}
	var want []int
	for _, r := range h.regs {
		if i := t.find(r); i >= 0 && !slices.Contains(want, i) {
			for w := range t.width(i) {
				want = append(want, i+w)
			}
		}
	}
	if len(want) != 0 {
		t.arrange(want)
	}
}

// enterRange notes the stack at the start of a range of instructions that h
// protects: that of the first range is the one that the handler has.
func (t *cuTranslator) enterRange(h *bytecode.Handler) {
	slots := t.st.slots
	ofHandler := func(r int32) bool { return r == h.Reg || h.Lasti && r == h.Reg+1 }
	if in := &t.in.instrs[t.pc]; in.Op == bytecode.OpPushExcInfo && len(slots) != 0 {
		// It raises nothing, and puts the exception that was handled before
		// where the new one is.
		slots = append(slices.Clone(slots[:len(slots)-1]), cuSlot{regs: []int32{in.A}})
	}
	n := len(slots)
	live := t.handlerLive[t.handlerAt[t.pc]]
	reads, _ := bytecode.RegEffects(nil, t.in.instrs[t.pc])
	// The value that the target of a with statement gets is not below the
	// exception: the range starts with the instruction that stores it.
	if n > 1 && t.pc > 0 && !slots[n-1].aux {
		// Nor is the exception that a finally clause raises again at its end.
		if in := &t.in.instrs[t.pc-1]; in.Op == bytecode.OpPushExcInfo && slices.Contains(slots[n-1].regs, in.B) && !hasRegister(live, in.B) {
			n--
		}
	}
	stored := func(r int32) bool {
		return ofHandler(r) || slices.Contains(reads, r) && !hasRegister(live, r)
	}
	// wanted reports whether the handler reads a value that only the entry i of
	// those up to it has.
	wanted := func(i int) bool {
		return slices.ContainsFunc(slots[i].regs, func(r int32) bool {
			return !ofHandler(r) && hasRegister(live, r) &&
				!slices.ContainsFunc(slots[:i], func(o cuSlot) bool { return slices.Contains(o.regs, r) })
		})
	}
	for n > 0 && !slots[n-1].aux && slices.ContainsFunc(slots[n-1].regs, stored) && !wanted(n-1) &&
		t.in.instrs[h.Target].Op != bytecode.OpCleanupThrow {
		n--
	}
	depth, ok := t.depth[h.Target]
	if ok && n < depth {
		t.limit[h.Target] = n
		t.changed = true
		t.fail("range with a lower stack")
		return
	}
	for _, b := range t.st.bound {
		if hasRegister(live, b.reg) {
			t.keep(b)
		}
	}
	if ok {
		return
	}
	depth = n
	if limit, ok := t.limit[h.Target]; ok {
		depth = min(depth, limit)
	}
	t.depth[h.Target], t.started[h.Target] = depth, n
	s := &cuState{}
	for _, slot := range slots[:depth] {
		slot.hoist = nil
		s.push(slot, cuNoPoint)
	}
	if h.Lasti {
		s.push(cuSlot{regs: []int32{h.Reg + 1}}, cuNoPoint)
	}
	s.push(cuSlot{regs: []int32{h.Reg}}, cuNoPoint)
	r := t.regions[h.Target]
	r.edges = append(r.edges, &cuEdge{pc: t.pc, state: s, extra: t.region.extra})
}

// step translates the instruction in, which is at t.pc.
func (t *cuTranslator) step(in *bytecode.Instr) {
	st := t.st
	reg := func(r int32) cuOperand { return cuOperand{reg: r} }
	peek := func(r int32) cuOperand { return cuOperand{reg: r, peek: true} }
	run := func(first, count int32) []cuOperand {
		ops := make([]cuOperand, count)
		for i := range ops {
			ops[i] = reg(first + int32(i))
		}
		return ops
	}
	set := func(it *cuItem) { t.main[t.pc] = it }
	// simple is an operation that is one instruction of CPython's: it takes ops
	// and pushes results.
	simple := func(ops []cuOperand, results ...int32) {
		start := t.take(ops...)
		op, arg, ok := plainOp(in)
		if !ok {
			t.fail("operation without an instruction")
			return
		}
		set(t.emit(op, arg))
		t.produce(start, results...)
	}
	next := func() *bytecode.Instr {
		if pc := t.pc + 1; pc < t.region.end && len(t.hoists[pc]) == 0 {
			return &t.in.instrs[pc]
		}
		return nil
	}
	switch in.Op {
	case bytecode.OpNop:
		switch {
		case in.Flags&bytecode.InstrFlagReturnGenerator != 0:
			set(t.emit(cpOpcode_RETURN_GENERATOR, 0))
			t.emit(cpOpcode_POP_TOP, 0)
		case int(t.pc) == t.in.first:
			// The RESUME, or a pass on its line, which CPython's compiler
			// leaves out after it.
			t.resume = t.emitAt(cpOpcode_RESUME, RESUME_AT_FUNC_START, t.in.resumeLocation())
			set(t.resume)
		default:
			if n, top := len(t.block.items), len(st.slots)-1; top > 0 && st.slots[top].aux && int(t.pc)+1 < len(t.live) && st.dead(top, t.live[t.pc+1]) {
				t.cleanup(t.live[t.pc+1]) // a break
				set(t.block.items[n])
				return
			}
			if last := t.last(); last != nil && last.op == cpOpcode_POP_TOP && (last.pos.Line < 0 || last.pos == t.in.positions[t.pc]) {
				last.pos = t.in.positions[t.pc] // of the exception, in an except clause without a type
				set(last)
				return
			}
			if local := t.loadsName(); local >= 0 {
				if h := t.nextUse(local); h != nil {
					set(t.emit(cpOpcode_LOAD_FAST, local))
					st.push(cuSlot{hoist: h}, cuPoint{pc: t.pc})
					return
				}
			}
			set(t.emit(cpOpcode_NOP, 0))
		}

	case bytecode.OpMove:
		t.move(in, next())

	case bytecode.OpLoadConst, bytecode.OpLoadInt, bytecode.OpLoadNone, bytecode.OpLoadCommonConstant:
		if n, top := next(), len(st.slots)-1; n != nil && top > 0 && st.slots[top].generator &&
			(n.Op == bytecode.OpJump && st.dead(top, t.live[n.A]) || n.Op == bytecode.OpReturn) {
			// The loop of any() or all() ends before its result is loaded.
			t.emit(cpOpcode_POP_ITER, 0)
			st.truncate(top - 1)
		}
		if n := next(); n != nil && n.Op == bytecode.OpReturn && n.A == in.A {
			t.unwind(t.in.positions[t.pc+1])
		}
		simple(nil, in.A)
	case bytecode.OpLoadNull:
		if int(t.pc)+1 == len(t.live) || !hasRegister(t.live[t.pc+1], in.A) {
			// A break or return drops the iterator of its loop
			// (codegen_unwind_fblock).
			if i := t.find(in.A); i >= 0 {
				set(t.dropEntry(i))
			}
			t.kill(in.A)
			return
		}
		if in.A == t.class {
			set(t.null)
			t.class = -1
			return
		}
		if t.callsDirectly(in.A) {
			t.direct[in.A] = true
			t.kill(in.A)
			return
		}
		simple(nil, in.A)
	case bytecode.OpLoadBuildClass:
		if i := slices.IndexFunc(st.slots, func(s cuSlot) bool { return s.hoist != nil && s.hoist.user == t.pc }); i >= 0 && i+1 < len(st.slots) && in.A >= t.nl {
			t.kill(in.A)
			t.kill(in.A + 1)
			st.slots[i], st.slots[i+1] = cuSlot{regs: []int32{in.A}}, cuSlot{regs: []int32{in.A + 1}}
			t.class = in.A + 1
			return
		}
		// orochi: the function of the body is made first.
		i := t.find(in.A + 2)
		if last := t.last(); i < 0 && last != nil && (last.op == cpOpcode_MAKE_FUNCTION || last.op == cpOpcode_SET_FUNCTION_ATTRIBUTE) {
			i = len(st.slots) - 1
		}
		if i >= 0 && st.starts[i].pc >= 0 {
			n := t.pc + 1
			for n < t.region.end && t.in.instrs[n].Op == bytecode.OpMove && t.in.instrs[n].A == t.in.instrs[n].B {
				n++
			}
			if n < t.region.end && t.in.instrs[n].Op == bytecode.OpLoadNull && t.in.instrs[n].A == in.A+1 {
				t.insertHoist(st.starts[i], &cuHoist{local: cuBuildClass, user: t.pc})
			}
		}
		simple(nil, in.A)
	case bytecode.OpLoadDeref, bytecode.OpLoadName, bytecode.OpLoadLocals:
		simple(nil, in.A)
	case bytecode.OpLoadGlobal:
		if n := next(); n != nil && n.Op == bytecode.OpLoadNull && n.A == in.A+1 && in.A >= t.nl {
			// basicblock_optimize_load_global: with the PUSH_NULL
			it := t.emit(cpOpcode_LOAD_GLOBAL, in.B<<1|1)
			set(it)
			if n := t.pc + 1; t.in.positions[n].Line == it.pos.Line {
				t.main[n] = it
			}
			t.produce(cuPoint{pc: t.pc}, in.A, in.A+1)
			t.skip = true
			return
		}
		simple(nil, in.A)

	case bytecode.OpCheckFast:
		t.checkFast(in)
	case bytecode.OpDeleteFast:
		t.kill(in.A)
		simple(nil)
	case bytecode.OpDeleteDeref, bytecode.OpDeleteName, bytecode.OpDeleteGlobal, bytecode.OpSetupAnnotations,
		bytecode.OpMakeCell:
		simple(nil)
	case bytecode.OpStoreDeref, bytecode.OpStoreName, bytecode.OpStoreGlobal, bytecode.OpDeleteAttr:
		value := in.A
		if r := t.justMoved(in.A); r >= 0 && in.Op == bytecode.OpStoreName {
			value = r // __classcell__, which the body of a class also returns
		}
		simple([]cuOperand{reg(value)})
	case bytecode.OpLt, bytecode.OpLe, bytecode.OpEq, bytecode.OpNe, bytecode.OpGt, bytecode.OpGe, bytecode.OpIs,
		bytecode.OpIsNot, bytecode.OpIn, bytecode.OpNotIn:
		second := in.C
		if r := t.justMoved(in.C); r >= 0 {
			second = r // of a chain of comparisons, which keeps it
		}
		simple([]cuOperand{reg(in.B), reg(second)}, in.A)
	case bytecode.OpLoadFromDictOrDeref, bytecode.OpLoadFromDictOrGlobals, bytecode.OpNegative,
		bytecode.OpPositive, bytecode.OpInvert, bytecode.OpIntrinsic1, bytecode.OpConvertValue, bytecode.OpFormatSimple,
		bytecode.OpGetAIter:
		simple([]cuOperand{reg(in.B)}, in.A)
	case bytecode.OpLoadAttr, bytecode.OpGetItem:
		ops := t.augmented(in)
		if ops == nil {
			if ops = []cuOperand{reg(in.B)}; in.Op == bytecode.OpGetItem {
				ops = append(ops, reg(in.C))
			}
		}
		simple(ops, in.A)
	case bytecode.OpLoadMethod, bytecode.OpLoadSpecial:
		simple([]cuOperand{reg(in.B)}, in.A, in.A+1)
	case bytecode.OpStoreAttr:
		simple([]cuOperand{reg(in.C), reg(in.A)})
	case bytecode.OpLoadSuperAttr:
		if in.Flags&1 != 0 {
			simple(run(in.B, 3), in.A, in.A+1)
		} else {
			simple(run(in.B, 3), in.A)
		}
	case bytecode.OpStoreItem:
		simple([]cuOperand{reg(in.C), reg(in.A), reg(in.B)})
	case bytecode.OpDeleteItem:
		simple([]cuOperand{reg(in.A), reg(in.B)})
	case bytecode.OpBinarySlice:
		simple([]cuOperand{reg(in.B), reg(in.C), reg(in.C + 1)}, in.A)
	case bytecode.OpStoreSlice:
		simple([]cuOperand{reg(in.C), reg(in.A), reg(in.B), reg(in.B + 1)})

	case bytecode.OpNot, bytecode.OpToBool:
		boolean := t.isBool(in.B)
		start := t.take(reg(in.B))
		if boolean {
			t.compareToBool()
			set(t.last())
		} else {
			set(t.emit(cpOpcode_TO_BOOL, 0))
		}
		if in.Op == bytecode.OpNot {
			if it := t.emit(cpOpcode_UNARY_NOT, 0); boolean {
				set(it)
			}
		}
		t.produce(start, in.A)

	case bytecode.OpJump, bytecode.OpJumpBackward:
		if top := len(st.slots) - 1; top > 0 && st.slots[top].aux && !t.endsSend(in.A) && st.dead(top, t.live[in.A]) {
			t.cleanup(t.live[in.A]) // a break or a continue of an outer loop
		}
		op := uint8(cpOpcode_JUMP_FORWARD)
		if in.A <= t.pc {
			if op = cpOpcode_JUMP_BACKWARD; in.Op == bytecode.OpJump {
				op = cpOpcode_JUMP_BACKWARD_NO_INTERRUPT
			}
		}
		it := t.emit(op, 0)
		it.exc = t.outsideThrow()
		set(it)
		if t.endsSend(in.A) {
			it.target = t.sendPad(in.A)
			return
		}
		t.goTo(in.A, it, false)
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		condition := in.A
		if r := t.justMoved(in.A); r >= 0 {
			condition = r // x or y, which keeps x
		}
		boolean := in.Op == bytecode.OpJumpIfNone || in.Op == bytecode.OpJumpIfNotNone
		if !boolean && t.isBool(condition) {
			boolean = true
			t.compareToBool()
		}
		// The condition of an "and" or an "or" that is its value too stays.
		kept := t.find(condition)
		start, height := cuNoPoint, len(st.slots)
		if condition >= t.nl && kept >= 0 && !t.dies(kept) {
			start, height = st.starts[kept], kept
			t.take(reg(condition))
		} else {
			start = t.take(reg(condition))
			height = len(st.slots)
		}
		var test *cuItem
		if !boolean {
			test = t.emit(cpOpcode_TO_BOOL, 0)
		}
		jump := t.emit(cuConditionalJump(in.Op), 0)
		if test == nil {
			test = jump
		}
		set(test)
		depth := 0
		if st.branch != nil {
			depth = st.branch.depth + 1
		}
		st.branch = &cuBranch{parent: st.branch, depth: depth, height: height, start: start}
		if in.Flags&bytecode.InstrFlagJumpAfterTaken != 0 {
			t.jumpToChain(jump, in.B)
		} else {
			t.goTo(in.B, jump, true)
		}
		t.startBlock()
		t.emit(cpOpcode_NOT_TAKEN, 0)
		if in.Flags&bytecode.InstrFlagJumpAfterNotTaken != 0 {
			t.fallItem = t.emit(cpOpcode_JUMP_FORWARD, 0)
			if t.chain != nil {
				t.region.blocks = append(t.region.blocks, t.chain.block)
				t.chain = nil
			}
		}

	case bytecode.OpForIter:
		if n := len(st.slots); n < 2 || !st.slots[n-1].aux || !slices.Contains(st.slots[n-2].regs, in.B) {
			t.cleanup(t.live[t.pc])
			if n = len(st.slots); n < 2 || !st.slots[n-1].aux || !slices.Contains(st.slots[n-2].regs, in.B) {
				t.fail("FOR_ITER without its iterator")
				return
			}
		}
		it := t.emit(cpOpcode_FOR_ITER, 0)
		set(it)
		block := t.block
		t.st = st.clone()
		t.block = &cuBlock{depth: len(st.slots) + 1}
		it.target = t.block
		t.regions[in.C].pads = append(t.regions[in.C].pads, cuPad{block: t.block})
		t.emit(cpOpcode_END_FOR, 0)
		t.emit(cpOpcode_POP_ITER, 0)
		t.st.truncate(len(t.st.slots) - 2)
		t.goTo(in.C, nil, false)
		t.st, t.block = st, block
		t.st.push(cuSlot{}, cuNoPoint)
		t.startBlock()
		t.st.truncate(len(t.st.slots) - 1)
		t.produce(cuPoint{pc: t.pc}, in.A)
	case bytecode.OpGetIter, bytecode.OpGetYieldFromIter, bytecode.OpGetAwaitable, bytecode.OpGetANext:
		operand := reg(in.B)
		operand.peek = in.Op == bytecode.OpGetANext
		start := t.take(operand)
		var it *cuItem
		switch in.Op {
		case bytecode.OpGetIter:
			it = t.emit(cpOpcode_GET_ITER, 0)
		case bytecode.OpGetYieldFromIter:
			it = t.emit(cpOpcode_GET_ITER, getIterYieldFrom(t.in.flags))
		case bytecode.OpGetAwaitable:
			it = t.emit(cpOpcode_GET_AWAITABLE, in.C)
			t.emit(cpOpcode_PUSH_NULL, 0)
		case bytecode.OpGetANext:
			it = t.emit(cpOpcode_GET_ANEXT, 0)
			t.emit(cpOpcode_PUSH_NULL, 0)
		}
		set(it)
		if in.A < t.nl {
			t.fail("iterator in a local")
			return
		}
		t.produce(start, in.A)
		st.push(cuSlot{aux: true}, cuNoPoint)
	case bytecode.OpEndAsyncFor:
		t.take(reg(in.B), reg(in.A))
		it := t.emit(cpOpcode_END_ASYNC_FOR, 0)
		if send, ok := t.sends[t.pc]; ok {
			it.target = t.sendPads[send]
		}
		if it.target == nil {
			t.fail("END_ASYNC_FOR without its loop")
			return
		}
		set(it)
	case bytecode.OpSend:
		t.take(peek(in.B), reg(in.A))
		if n := len(st.slots); n < 2 || !st.slots[n-1].aux {
			t.fail("SEND without its iterator")
			return
		}
		it := t.emit(cpOpcode_SEND, 0)
		set(it)
		t.produce(cuPoint{pc: t.pc}, in.A)
		it.target = t.sendPad(in.C)
		t.startBlock()

	case bytecode.OpCall:
		if t.direct[in.B+1] && in.C == 1 {
			delete(t.direct, in.B+1)
			start := t.take(reg(in.B), reg(in.B+2))
			set(t.emit(cpOpcode_CALL, 0))
			t.produce(start, in.A)
		} else {
			simple(run(in.B, in.C+2), in.A)
		}
		if pc := t.pc + 1; int(pc) < len(t.in.instrs) && t.in.instrs[pc].Op == bytecode.OpForIter && t.in.instrs[pc].B == in.A {
			// The loop of any(), all(), tuple(), list() and set() with a generator
			// expression.
			t.emitAt(cpOpcode_PUSH_NULL, 0, t.in.positions[pc])
			st.push(cuSlot{aux: true, generator: true}, cuNoPoint)
		}
	case bytecode.OpCallKw:
		simple(run(in.B, in.C+3), in.A)
	case bytecode.OpCallEx:
		simple(run(in.B, 4), in.A)
	case bytecode.OpMakeFunction:
		// The run has them in the order of the bits; the stack has the closure
		// above __annotate__.
		var ops []cuOperand
		closure, r := cuOperand{reg: -1}, in.C
		for _, bit := range []uint8{1, 2, 4, 8, 16} {
			if in.Flags&bit != 0 {
				if bit == 8 {
					closure.reg = r
				} else {
					ops = append(ops, reg(r))
				}
				r++
			}
		}
		if closure.reg >= 0 {
			ops = append(ops, closure)
		}
		start := t.take(ops...)
		t.emit(cpOpcode_LOAD_CONST, in.B)
		set(t.emit(cpOpcode_MAKE_FUNCTION, 0))
		for _, bit := range cuFunctionAttributes {
			if in.Flags&bit != 0 {
				t.emit(cpOpcode_SET_FUNCTION_ATTRIBUTE, int32(bit))
			}
		}
		t.produce(start, in.A)
	case bytecode.OpIntrinsic2:
		simple(run(in.B, 2), in.A)
	case bytecode.OpBuildList, bytecode.OpBuildSet, bytecode.OpBuildMap:
		count := in.C
		if in.Op == bytecode.OpBuildMap {
			count *= 2
		}
		simple(run(in.B, count), in.A)
		if t.saved == t.pc {
			t.swap(2) // the iterator is above the result
		}
	case bytecode.OpBuildTuple, bytecode.OpBuildString, bytecode.OpBuildSlice:
		simple(run(in.B, in.C), in.A)
	case bytecode.OpBuildInterpolation:
		simple(run(in.B, 2+int32(in.Flags&1)), in.A)
	case bytecode.OpBuildTemplate, bytecode.OpFormatWithSpec:
		simple([]cuOperand{reg(in.B), reg(in.C)}, in.A)
	case bytecode.OpListAppend, bytecode.OpSetAdd, bytecode.OpMapAdd, bytecode.OpListExtend, bytecode.OpSetUpdate,
		bytecode.OpDictUpdate, bytecode.OpDictMerge:
		ops := []cuOperand{reg(in.B)}
		if in.Op == bytecode.OpMapAdd {
			ops = append(ops, reg(in.C))
		}
		t.take(ops...)
		i := t.find(in.A)
		if i < 0 {
			t.fail("container that is not on the stack")
			return
		}
		set(t.emit(cuContainerOp(in.Op), int32(len(st.slots)-i)))
	case bytecode.OpUnpackSequence, bytecode.OpUnpackEx:
		n := in.C
		if in.Op == bytecode.OpUnpackEx {
			n = in.C&0xff + 1 + in.C>>8
		}
		results := make([]int32, n)
		for i := range results {
			results[i] = in.A + n - 1 - int32(i)
		}
		simple([]cuOperand{reg(in.B)}, results...)

	case bytecode.OpReturn:
		t.take(reg(in.A))
		pos := t.in.positions[t.pc]
		for len(st.slots) != 0 {
			w := 1
			if st.slots[len(st.slots)-1].aux {
				w = 2
			}
			t.emitAt(cpOpcode_SWAP, int32(w+1), pos)
			for range w {
				t.emitAt(cpOpcode_POP_TOP, 0, pos)
			}
			st.truncate(len(st.slots) - w)
		}
		set(t.emit(cpOpcode_RETURN_VALUE, 0))
	case bytecode.OpYield:
		start := t.take(reg(in.B))
		set(t.emit(cpOpcode_YIELD_VALUE, int32(in.Flags&1)))
		t.emit(cpOpcode_RESUME, yieldResumeArg(t.in, t.handlerAt, int(t.pc))).exc = t.outsideThrow()
		t.produce(start, in.A)
	case bytecode.OpCleanupThrow:
		// [iterator, NULL, value, exception] -> [NULL, NULL, value]
		n := len(st.slots)
		if n < 4 || !st.slots[n-3].aux || !slices.Contains(st.slots[n-1].regs, in.B) || in.A < t.nl {
			t.fail("CLEANUP_THROW")
			return
		}
		set(t.emit(cpOpcode_CLEANUP_THROW, 0))
		st.truncate(n - 2)
		t.produce(cuPoint{pc: t.pc}, in.A)

	case bytecode.OpRaise:
		var ops []cuOperand
		if in.A >= 0 {
			if ops = append(ops, reg(in.A)); in.B >= 0 {
				ops = append(ops, reg(in.B))
			}
		}
		simple(ops)
	case bytecode.OpReraise:
		t.take(reg(in.A))
		arg := 0
		if in.B >= 0 {
			i := t.find(in.B)
			if i < 0 {
				t.fail("RERAISE without the offset")
				return
			}
			arg = len(st.slots) - i
		}
		set(t.emit(cpOpcode_RERAISE, int32(arg)))
	case bytecode.OpPushExcInfo:
		n := len(st.slots)
		if n == 0 || !slices.Contains(st.slots[n-1].regs, in.B) || in.A < t.nl {
			t.fail("PUSH_EXC_INFO")
			return
		}
		set(t.emit(cpOpcode_PUSH_EXC_INFO, 0))
		exc := st.slots[n-1]
		st.truncate(n - 1)
		t.produce(cuNoPoint, in.A)
		st.push(exc, cuNoPoint)
	case bytecode.OpPopExcept:
		n := next()
		if i := t.find(in.A); i >= 0 && i < len(st.slots)-1 && n != nil && n.Op == bytecode.OpReraise {
			// The entry goes when the exception leaves.
			t.emit(cpOpcode_COPY, int32(len(st.slots)-i))
			set(t.emit(cpOpcode_POP_EXCEPT, 0))
			return
		}
		simple([]cuOperand{reg(in.A)})
	case bytecode.OpCheckExcMatch:
		simple([]cuOperand{peek(in.B), reg(in.C)}, in.A)
	case bytecode.OpCheckEgMatch:
		simple([]cuOperand{reg(in.B), reg(in.C)}, in.A+1, in.A)
	case bytecode.OpWithExceptStart:
		n := len(st.slots)
		if n < 5 || !slices.Contains(st.slots[n-1].regs, in.C) || !slices.Contains(st.slots[n-5].regs, in.B) ||
			!slices.Contains(st.slots[n-4].regs, in.B+1) {
			t.fail("WITH_EXCEPT_START")
			return
		}
		simple(nil, in.A)

	case bytecode.OpImportName:
		simple(run(in.C, 2), in.A)
	case bytecode.OpImportFrom, bytecode.OpMatchMapping, bytecode.OpMatchSequence, bytecode.OpGetLen:
		simple([]cuOperand{peek(in.B)}, in.A)
	case bytecode.OpMatchClass:
		simple(run(in.B, 3), in.A)
	case bytecode.OpMatchKeys:
		simple([]cuOperand{peek(in.B), peek(in.C)}, in.A)

	default: // the binary operations and the comparisons
		simple([]cuOperand{reg(in.B), reg(in.C)}, in.A)
	}
}

// unwind drops the whole stack before a constant is returned
// (codegen_unwind_fblock).
func (t *cuTranslator) unwind(pos bytecode.Position) {
	for n := len(t.st.slots); n > 0; n-- {
		t.emitAt(cpOpcode_POP_TOP, 0, pos)
	}
	t.st.truncate(0)
}

// isBool reports whether the register r has the bool that the last instruction
// made, on top of the stack, and nothing else needs it.
func (t *cuTranslator) isBool(r int32) bool {
	last, n := t.last(), len(t.st.slots)
	if last == nil || n == 0 || r < t.nl || t.find(r) != n-1 || !t.dies(n-1) {
		return false
	}
	switch last.op {
	case cpOpcode_COMPARE_OP, cpOpcode_CONTAINS_OP, cpOpcode_IS_OP, cpOpcode_UNARY_NOT, cpOpcode_TO_BOOL,
		cpOpcode_CHECK_EXC_MATCH, cpOpcode_MATCH_MAPPING, cpOpcode_MATCH_SEQUENCE:
		return true
	}
	return false
}

// compareToBool makes the last comparison return a bool.
func (t *cuTranslator) compareToBool() {
	last := t.last()
	if last == nil || last.op != cpOpcode_COMPARE_OP {
		return
	}
	if pc := int(t.pc) + 1; pc < len(t.in.instrs) {
		// The test of the format in __annotate__ (codegen_setup_annotations_scope)
		// is no jump of codegen_jump_if.
		if in := &t.in.instrs[pc]; in.Op == bytecode.OpLoadCommonConstant && in.B == bytecode.CommonConstantNotImplementedError {
			return
		}
	}
	last.arg |= 16
}

// checkFast is an OpCheckFast: CPython's LOAD_FAST_CHECK also loads the local,
// for the instruction whose operand it is.
func (t *cuTranslator) checkFast(in *bytecode.Instr) {
	item := t.emit(cpOpcode_LOAD_FAST_CHECK, in.A)
	t.main[t.pc] = item
	if h := t.nextUse(in.A); h != nil {
		t.st.push(cuSlot{hoist: h}, cuPoint{pc: t.pc})
		return
	}
	t.st.push(cuSlot{}, cuNoPoint)
	t.popTop()
}

// nextUse returns the load of a local, which the instruction is, for the next
// instruction whose expression has it, or nil.
func (t *cuTranslator) nextUse(local int32) *cuHoist {
	pos := t.in.positions[t.pc]
	for pc := t.pc + 1; pc < t.region.end; pc++ {
		user := &t.in.instrs[pc]
		if ops := t.localOperands(user); len(ops) != 0 {
			if i := slices.Index(ops, local); i >= 0 && (positionContains(t.in.positions[pc], pos) || i == 0 && storesValue(user.Op)) {
				return &cuHoist{local: local, user: pc, operand: i, count: len(ops)}
			}
		}
		_, w := bytecode.RegEffects(nil, *user)
		if _, falls := bytecode.ControlFlow(user); !falls || slices.Contains(w, local) {
			break
		}
	}
	return nil
}

// storesValue reports whether the first operand of op is a value that is stored
// elsewhere, which the position of the instruction does not have.
func storesValue(op bytecode.Op) bool {
	switch op {
	case bytecode.OpStoreAttr, bytecode.OpStoreItem, bytecode.OpStoreSlice, bytecode.OpStoreDeref, bytecode.OpStoreName,
		bytecode.OpStoreGlobal:
		return true
	}
	return false
}

// loadsName returns the local that the OpNop stands for, or -1: it has the
// position of a name on a line of its own, for the events of that line.
func (t *cuTranslator) loadsName() int32 {
	pos := t.in.positions[t.pc]
	if pos.Line < 0 || pos.Line != pos.EndLine || pos.EndCol <= pos.Col {
		return -1
	}
	for pc := t.pc + 1; pc < t.region.end; pc++ {
		user := &t.in.instrs[pc]
		for _, r := range t.localOperands(user) {
			if r < t.nl && r >= 0 && positionContains(t.in.positions[pc], pos) {
				if v := t.in.names[r]; PyUnicode_Check(v) && int32(len(asStr(v).goString())) == pos.EndCol-pos.Col {
					return r
				}
			}
		}
		if _, falls := bytecode.ControlFlow(user); !falls || t.in.positions[pc].Line == pos.Line {
			break
		}
	}
	return -1
}

// callsDirectly reports whether the call for which the OpLoadNull writes the
// register null has no NULL in CPython's program, where its one argument is in
// the place of self: a decorator, a generator expression, and the exception of
// an assert.
func (t *cuTranslator) callsDirectly(null int32) bool {
	st, last := t.st, t.last()
	n := len(st.slots)
	if null <= t.nl || n == 0 || last == nil {
		return false
	}
	// The argument was made before the NULL when it and the callable are on top
	// of the stack, maybe in registers that go to those of the call.
	callable, argument := null-1, null+1
	call := t.pc + 1
	for call < t.region.end && t.in.instrs[call].Op == bytecode.OpMove {
		call++
	}
	if call < t.region.end {
		if in := &t.in.instrs[call]; in.Op == bytecode.OpCall && in.B == null-1 && in.C == 1 {
			for pc := call - 1; pc > t.pc; pc-- {
				if m := &t.in.instrs[pc]; m.A == callable {
					callable = m.B
				} else if m.A == argument {
					argument = m.B
				}
			}
			if n >= 2 && argument >= t.nl && callable >= t.nl && t.find(argument) == n-1 && t.find(callable) == n-2 {
				return true
			}
		}
	}
	if !slices.Contains(st.slots[n-1].regs, null-1) {
		return false
	}
	switch last.op {
	case cpOpcode_LOAD_COMMON_CONSTANT:
		return last.arg == bytecode.CommonConstantAssertionError
	case cpOpcode_MAKE_FUNCTION, cpOpcode_SET_FUNCTION_ATTRIBUTE:
		for pc := t.pc - 1; pc >= t.region.start; pc-- {
			if in := &t.in.instrs[pc]; in.Op == bytecode.OpMakeFunction {
				if int(in.B) >= len(t.in.consts) || in.B < 0 {
					return false
				}
				co := t.in.consts[in.B]
				return PyCode_Check(co) && asCode(co).coName.goString() == "<genexpr>"
			}
		}
	}
	return false
}

// augmented returns the registers of the target of an augmented assignment that
// the instruction loads the old value of, or nil: the program loads that from
// copies of what the store at the end takes.
func (t *cuTranslator) augmented(in *bytecode.Instr) []cuOperand {
	pos := t.in.positions[t.pc]
	op, regs := bytecode.OpStoreAttr, []int32{in.B}
	if in.Op == bytecode.OpGetItem {
		op, regs = bytecode.OpStoreItem, []int32{in.B, in.C}
	}
	if pos.Line < 0 || !slices.ContainsFunc(regs, func(r int32) bool { return r < t.nl }) {
		return nil
	}
	for pc := int(t.pc) + 1; pc < min(int(t.pc)+100, len(t.in.instrs)); pc++ {
		user := &t.in.instrs[pc]
		if user.Op != op || t.in.positions[pc] != pos {
			continue
		}
		targets := []int32{user.A, user.B}
		ops := make([]cuOperand, len(regs))
		for i, r := range regs {
			if r != targets[i] && (r >= t.nl || targets[i] < t.nl || !t.movedTo(targets[i], r) || t.find(targets[i]) < 0) {
				return nil
			}
			ops[i].reg = targets[i]
		}
		return ops
	}
	return nil
}

// movedTo reports whether an OpMove shortly before the instruction gave the
// register r the value of the local, which both still have.
func (t *cuTranslator) movedTo(r, local int32) bool {
	for pc := t.pc - 1; pc >= max(t.region.start, t.pc-20); pc-- {
		in := &t.in.instrs[pc]
		if in.Op == bytecode.OpMove && in.A == r {
			return in.B == local
		}
		if _, w := bytecode.RegEffects(nil, *in); slices.Contains(w, r) || slices.Contains(w, local) {
			return false
		}
	}
	return false
}

// justMoved returns the temporary register that the instruction before gave the
// value of the local, when it is needed later, or -1.
func (t *cuTranslator) justMoved(local int32) int32 {
	if local >= t.nl || t.pc == t.region.start {
		return -1
	}
	in := &t.in.instrs[t.pc-1]
	if in.Op != bytecode.OpMove || in.B != local || in.A < t.nl || !t.needed(in.A) || t.find(in.A) < 0 {
		return -1
	}
	return in.A
}

// localOperands returns the operands of in, in the order in which step takes
// them, for the operations that take single registers.
func (t *cuTranslator) localOperands(in *bytecode.Instr) []int32 {
	switch in.Op {
	case bytecode.OpMove, bytecode.OpLoadAttr, bytecode.OpLoadMethod, bytecode.OpLoadSpecial, bytecode.OpNegative,
		bytecode.OpPositive, bytecode.OpInvert, bytecode.OpNot, bytecode.OpToBool, bytecode.OpIntrinsic1,
		bytecode.OpConvertValue, bytecode.OpFormatSimple, bytecode.OpGetIter, bytecode.OpGetAIter,
		bytecode.OpGetYieldFromIter, bytecode.OpGetAwaitable, bytecode.OpUnpackSequence, bytecode.OpUnpackEx,
		bytecode.OpYield, bytecode.OpListAppend, bytecode.OpSetAdd, bytecode.OpListExtend, bytecode.OpSetUpdate,
		bytecode.OpDictUpdate, bytecode.OpDictMerge, bytecode.OpImportFrom, bytecode.OpMatchMapping,
		bytecode.OpMatchSequence, bytecode.OpGetLen:
		return []int32{in.B}
	case bytecode.OpStoreDeref, bytecode.OpStoreName, bytecode.OpStoreGlobal, bytecode.OpDeleteAttr, bytecode.OpReturn,
		bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		return []int32{in.A}
	case bytecode.OpStoreAttr:
		return []int32{in.C, in.A}
	case bytecode.OpStoreItem:
		return []int32{in.C, in.A, in.B}
	case bytecode.OpDeleteItem:
		return []int32{in.A, in.B}
	case bytecode.OpBinarySlice:
		return []int32{in.B, in.C, in.C + 1}
	case bytecode.OpStoreSlice:
		return []int32{in.C, in.A, in.B, in.B + 1}
	case bytecode.OpRaise:
		if in.B >= 0 {
			return []int32{in.A, in.B}
		}
		return []int32{in.A}
	case bytecode.OpMapAdd, bytecode.OpBuildTemplate, bytecode.OpFormatWithSpec, bytecode.OpCheckExcMatch,
		bytecode.OpCheckEgMatch, bytecode.OpGetItem, bytecode.OpMatchKeys:
		return []int32{in.B, in.C}
	case bytecode.OpLt, bytecode.OpLe, bytecode.OpEq, bytecode.OpNe, bytecode.OpGt, bytecode.OpGe, bytecode.OpIs,
		bytecode.OpIsNot, bytecode.OpIn, bytecode.OpNotIn:
		return []int32{in.B, in.C}
	}
	if in.Op >= bytecode.OpAdd && in.Op <= bytecode.OpInplaceMatrixMultiply {
		return []int32{in.B, in.C}
	}
	return nil
}

// positionContains reports whether the source text at q is in that at p.
func positionContains(p, q bytecode.Position) bool {
	if p.Line < 0 || q.Line < 0 {
		return false
	}
	return (p.Line < q.Line || p.Line == q.Line && p.Col <= q.Col) &&
		(p.EndLine > q.EndLine || p.EndLine == q.EndLine && p.EndCol >= q.EndCol)
}

// move is an OpMove: the LOAD_FAST, STORE_FAST or COPY that it was, or nothing,
// when it only gives an entry of the stack another register.
func (t *cuTranslator) move(in, next *bytecode.Instr) {
	st := t.st
	if in.A == in.B && in.A >= t.nl {
		return
	}
	loaded := slices.IndexFunc(st.slots, func(s cuSlot) bool { return s.hoist != nil && s.hoist.user == t.pc })
	if in.B < t.nl && loaded < 0 {
		op := uint8(cpOpcode_LOAD_FAST)
		if next != nil && next.Op == bytecode.OpLoadNull && next.A == in.B && in.A >= t.nl {
			op, t.skip = cpOpcode_LOAD_FAST_AND_CLEAR, true
			t.kill(in.B)
		}
		if op == cpOpcode_LOAD_FAST && in.A >= t.nl && !hasRegister(t.after, in.A) {
			// The compiler made the instructions after it read the local.
			if h := t.nextUse(in.B); h != nil {
				t.kill(in.A)
				t.main[t.pc] = t.emit(op, in.B)
				st.push(cuSlot{hoist: h}, cuPoint{pc: t.pc})
				return
			}
		}
		t.main[t.pc] = t.emit(op, in.B)
		t.produce(cuPoint{pc: t.pc}, in.A)
		if in.A < t.nl {
			t.main[t.pc] = t.last() // the STORE_FAST
		}
		if op == cpOpcode_LOAD_FAST_AND_CLEAR {
			st.slots[len(st.slots)-1].saved = true
		}
		return
	}
	if in.A < t.nl {
		b := cuBound{reg: in.B, local: in.A, pc: t.pc}
		if in.B >= t.nl && t.needed(in.B) && !t.copied[t.pc] && !t.usedHere(in) {
			// The program reads the local where orochi's reads the register.
			if i := t.find(in.B); i >= 0 && i == len(st.slots)-1 {
				t.kill(in.A)
				t.main[t.pc] = t.emit(cpOpcode_STORE_FAST, in.A)
				for _, r := range st.slots[i].regs {
					if t.needed(r) {
						st.bound = append(st.bound, cuBound{reg: r, local: b.local, pc: b.pc})
					}
				}
				st.truncate(i)
				return
			}
		}
		t.restoreVariables(in)
		i := t.find(in.B)
		saved := i >= 0 && st.slots[i].saved
		t.take(cuOperand{reg: in.B})
		t.kill(in.A)
		t.main[t.pc] = t.emit(cpOpcode_STORE_FAST, in.A)
		t.last().single = saved // a STORE_FAST_MAYBE_NULL of the compiler
		return
	}
	if loaded < 0 && !hasRegister(t.after, in.A) {
		t.kill(in.A) // nothing reads it
		return
	}
	i := loaded
	if i < 0 {
		i = t.find(in.B)
	}
	if i < 0 {
		start := t.take(cuOperand{reg: in.B}) // from the local that has it
		t.main[t.pc] = t.last()
		t.produce(start, in.A)
		if n := len(st.slots); n != 0 && t.needed(in.B) {
			st.slots[n-1].regs = append(st.slots[n-1].regs, in.B)
		}
		return
	}
	if loaded < 0 && t.needed(in.B) {
		// Both entries have both registers: the first use takes the upper one.
		t.main[t.pc] = t.emit(cpOpcode_COPY, int32(len(st.slots)-i))
		t.kill(in.A)
		regs := append(slices.Clone(st.slots[i].regs), in.A)
		st.slots[i].regs = regs
		st.push(cuSlot{regs: slices.Clone(regs)}, cuPoint{pc: t.pc})
		return
	}
	t.kill(in.A)
	var regs []int32
	for _, r := range st.slots[i].regs {
		if r != in.B {
			regs = append(regs, r)
		}
	}
	if h := st.slots[i].hoist; h != nil {
		t.main[t.pc] = h.item
	}
	st.slots[i].regs, st.slots[i].hoist = append(regs, in.A), nil
}

// restoreVariables moves the result of a comprehension under the saved values of
// its variables, which the OpMove in and those after it store.
func (t *cuTranslator) restoreVariables(in *bytecode.Instr) {
	n := len(t.st.slots)
	count := n - 1 - t.find(in.B)
	if in.B < t.nl || count < 2 || count >= n || t.st.slots[n-1].aux {
		return
	}
	for i := 1; i < count; i++ {
		pc := t.pc + int32(i)
		if pc >= t.region.end {
			return
		}
		if m := &t.in.instrs[pc]; m.Op != bytecode.OpMove || m.A >= t.nl || m.B < t.nl || t.find(m.B) != n-1-i {
			return
		}
	}
	t.swap(count + 1)
}

// usedHere reports whether the value that the OpMove in stores in a local is
// also used in the expression or the statement that has the store: by the rest
// of the expression around a named expression, or by the next store of an
// assignment to several targets.
func (t *cuTranslator) usedHere(in *bytecode.Instr) bool {
	pos := t.in.positions[t.pc]
	for pc := t.pc + 1; int(pc) < len(t.in.instrs); pc++ {
		user := &t.in.instrs[pc]
		r, w := bytecode.RegEffects(nil, *user)
		if slices.Contains(r, in.B) {
			p := t.in.positions[pc]
			return positionContains(p, pos) || p.Line == pos.Line && (storesValue(user.Op) || user.Op == bytecode.OpMove && user.A < t.nl)
		}
		if slices.Contains(w, in.B) {
			return false
		}
	}
	return false
}

// program puts the blocks of the last run together.
func (t *cuTranslator) program() *cuProgram {
	p := &cuProgram{main: t.main, resume: t.resume}
	add := func(b *cuBlock) {
		for _, it := range b.items {
			if it.target == nil && it.to > 0 {
				it.target = t.regions[it.to-1].blocks[0]
			}
		}
		p.blocks = append(p.blocks, b)
	}
	// jumpOver ends the last block with a jump to the block to.
	jumpOver := func(to *cuBlock) {
		for i := len(p.blocks) - 1; i >= 0; i-- {
			b := p.blocks[i]
			if n := len(b.items); n != 0 {
				if last := b.items[n-1]; !cuEndsBlock(last.op) {
					b.items = append(b.items, &cuItem{op: cpOpcode_JUMP_FORWARD, pos: last.pos, exc: last.exc, target: to})
				}
				return
			}
		}
	}
	for _, r := range t.regions {
		if r == nil || r.entry == nil {
			continue
		}
		slices.SortStableFunc(r.pads, func(a, b cuPad) int { return boolToInt(b.falls) - boolToInt(a.falls) })
		for _, pad := range r.pads {
			if !pad.falls {
				jumpOver(r.blocks[0])
			}
			add(pad.block)
		}
		for _, b := range r.blocks {
			add(b)
		}
	}
	for _, h := range t.in.handlers {
		var b *cuBlock
		if r := t.regions[h.Target]; len(r.blocks) != 0 {
			b = r.blocks[0]
		}
		p.handlers = append(p.handlers, b)
		depth := t.depth[h.Target]
		if b != nil && len(b.items) != 0 && b.items[0].op == cpOpcode_CALL_INTRINSIC_1 && b.items[0].arg == intrinsicStopiterationError {
			// The compiler takes the depth where the range starts, which in a
			// generator expression is that of the loop. The handler reads the
			// exception only.
			depth = t.started[h.Target]
		}
		p.depths = append(p.depths, depth)
	}
	for _, b := range p.blocks {
		for i := range b.items {
			if b.items[i].op == cpOpcode_SWAP {
				applyStaticSwaps(b, i)
			}
		}
		insertSuperinstructions(b, t.in.kinds)
	}
	reached := reachableBlocks(p.blocks)
	for _, b := range p.blocks {
		if reached[b] && b.depth >= 0 {
			optimizeLoadFast(b)
		}
	}
	return p
}

// cuEndsBlock reports whether the instruction after op does not follow it.
func cuEndsBlock(op uint8) bool {
	switch op {
	case cpOpcode_JUMP_FORWARD, cpOpcode_JUMP_BACKWARD, cpOpcode_JUMP_BACKWARD_NO_INTERRUPT,
		cpOpcode_RETURN_VALUE, cpOpcode_RAISE_VARARGS, cpOpcode_RERAISE:
		return true
	}
	return false
}

// reachableBlocks returns the blocks that the start of the code reaches without
// an exception, which optimize_load_fast of Python/flowgraph.c visits.
func reachableBlocks(blocks []*cuBlock) map[*cuBlock]bool {
	index := make(map[*cuBlock]int, len(blocks))
	for i, b := range blocks {
		index[b] = i
	}
	seen := make(map[*cuBlock]bool, len(blocks))
	todo := []int{0}
	for len(todo) != 0 {
		i := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if i >= len(blocks) || seen[blocks[i]] {
			continue
		}
		b, falls := blocks[i], true
		seen[b] = true
		for _, it := range b.items {
			if it.target != nil && it.op != cpOpcode_END_ASYNC_FOR {
				todo = append(todo, index[it.target])
			}
			falls = !cuEndsBlock(it.op)
		}
		if falls {
			todo = append(todo, i+1)
		}
	}
	return seen
}

// applyStaticSwaps is apply_static_swaps of Python/flowgraph.c: it swaps the
// instructions after the SWAP at the index i instead of the entries of the
// stack.
func applyStaticSwaps(b *cuBlock, i int) {
	exc := b.items[i].exc
	nextSwappable := func(i int, line int32) int {
		for i++; i < len(b.items); i++ {
			it := b.items[i]
			if line >= 0 && it.pos.Line != line || it.exc != exc {
				// Optimizing across this instruction could cause user-visible
				// changes in the names bound between line tracing events!
				return -1
			}
			switch it.op {
			case cpOpcode_NOP:
				continue
			case cpOpcode_STORE_FAST, cpOpcode_POP_TOP:
				return i
			}
			return -1
		}
		return -1
	}
	storesTo := func(i int) int32 {
		if it := b.items[i]; it.op == cpOpcode_STORE_FAST {
			return it.arg
		}
		return -1
	}
	// SWAPs are to our left, and potential swaperands are to our right:
	for ; i >= 0; i-- {
		swap := b.items[i]
		if swap.op != cpOpcode_SWAP {
			switch swap.op {
			case cpOpcode_NOP, cpOpcode_STORE_FAST, cpOpcode_POP_TOP:
				// Nope, but we know how to handle these. Keep looking:
				continue
			}
			// We can't reason about what this instruction does. Bail:
			return
		}
		j := nextSwappable(i, -1)
		if j < 0 {
			return
		}
		k, line := j, b.items[j].pos.Line
		for count := swap.arg - 1; count > 0; count-- {
			if k = nextSwappable(k, line); k < 0 {
				return
			}
		}
		// The reordering is not safe if the two instructions to be swapped
		// store to the same location, or if any intervening instruction stores
		// to the same location as either of them.
		storeJ, storeK := storesTo(j), storesTo(k)
		if storeJ >= 0 || storeK >= 0 {
			if storeJ == storeK {
				return
			}
			for idx := j + 1; idx < k; idx++ {
				if store := storesTo(idx); store >= 0 && (store == storeJ || store == storeK) {
					return
				}
			}
		}
		// Success!
		swap.op, swap.arg, swap.gone = cpOpcode_NOP, 0, true
		b.items[j], b.items[k] = b.items[k], b.items[j]
	}
}

// insertSuperinstructions is insert_superinstructions of Python/flowgraph.c.
// orochi: it also takes the NOPs of applyStaticSwaps out.
func insertSuperinstructions(b *cuBlock, kinds []byte) {
	b.items = slices.DeleteFunc(b.items, func(it *cuItem) bool { return it.gone })
	for i := range len(b.items) - 1 {
		// Remove the store fast instruction if it is storing the same local as
		// the next instruction (optimize_basic_block)
		it, next := b.items[i], b.items[i+1]
		if it.op == cpOpcode_STORE_FAST && next.op == it.op && it.arg == next.arg && it.pos.Line == next.pos.Line && !it.single && !next.single {
			it.op, it.arg = cpOpcode_POP_TOP, 0
		}
	}
	// alone tells the instructions that are others then: the loads of cells for a
	// closure, LOAD_CLOSURE, and STORE_FAST_MAYBE_NULL.
	alone := func(it *cuItem) bool {
		return it.single || it.op == cpOpcode_LOAD_FAST && int(it.arg) < len(kinds) && kinds[it.arg]&(CO_FAST_CELL|CO_FAST_FREE) != 0
	}
	super := func(inst1, inst2 *cuItem, op uint8) bool {
		line1, line2 := inst1.pos.Line, inst2.pos.Line
		/* Skip if instructions are on different lines */
		if line1 >= 0 && line2 >= 0 && line1 != line2 {
			return false
		}
		if inst1.arg >= 16 || inst2.arg >= 16 {
			return false
		}
		inst1.op, inst1.arg = op, inst1.arg<<4|inst2.arg
		inst2.merged = inst1
		return true
	}
	kept := make([]*cuItem, 0, len(b.items))
	for i := 0; i < len(b.items); i++ {
		it := b.items[i]
		kept = append(kept, it)
		if i+1 == len(b.items) || b.items[i+1].exc != it.exc || alone(it) || alone(b.items[i+1]) {
			continue
		}
		next, merged := b.items[i+1], false
		switch {
		case it.op == cpOpcode_LOAD_FAST && next.op == cpOpcode_LOAD_FAST:
			merged = super(it, next, cpOpcode_LOAD_FAST_LOAD_FAST)
		case it.op == cpOpcode_STORE_FAST && next.op == cpOpcode_LOAD_FAST:
			merged = super(it, next, cpOpcode_STORE_FAST_LOAD_FAST)
		case it.op == cpOpcode_STORE_FAST && next.op == cpOpcode_STORE_FAST:
			merged = super(it, next, cpOpcode_STORE_FAST_STORE_FAST)
		}
		if merged {
			i++
		}
	}
	b.items = kept
}

// cuRef is an entry of the stack of optimizeLoadFast: the index of the
// instruction that made it, or -1, and the local that it holds, or -1.
type cuRef struct{ instr, local int32 }

// optimizeLoadFast is optimize_load_fast of Python/flowgraph.c for a block: it
// makes LOAD_FAST_BORROWs of the loads whose value is taken before the local
// changes and the block ends.
func optimizeLoadFast(b *cuBlock) {
	const (
		supportKilled = 1 << iota
		storedAsLocal
		refUnconsumed
	)
	flags := make([]uint8, len(b.items))
	refs := make([]cuRef, b.depth, b.depth+16)
	for i := range refs {
		refs[i] = cuRef{-1, -1}
	}
	push := func(instr, local int32) { refs = append(refs, cuRef{instr, local}) }
	pop := func() cuRef {
		if len(refs) == 0 {
			return cuRef{-1, -1}
		}
		r := refs[len(refs)-1]
		refs = refs[:len(refs)-1]
		return r
	}
	kill := func(local int32) {
		for _, r := range refs {
			if r.local == local && r.instr >= 0 {
				flags[r.instr] |= supportKilled
			}
		}
	}
	store := func(local int32, r cuRef) {
		kill(local)
		if r.instr >= 0 {
			flags[r.instr] |= storedAsLocal
		}
	}
	for n, it := range b.items {
		i, oparg := int32(n), it.arg
		switch it.op {
		case cpOpcode_DELETE_FAST:
			kill(oparg)
		case cpOpcode_LOAD_FAST:
			push(i, oparg)
		case cpOpcode_LOAD_FAST_AND_CLEAR:
			kill(oparg)
			push(i, oparg)
		case cpOpcode_LOAD_FAST_LOAD_FAST:
			push(i, oparg>>4)
			push(i, oparg&15)
		case cpOpcode_STORE_FAST:
			store(oparg, pop())
		case cpOpcode_STORE_FAST_LOAD_FAST:
			store(oparg>>4, pop())
			push(i, oparg&15)
		case cpOpcode_STORE_FAST_STORE_FAST:
			store(oparg>>4, pop())
			store(oparg&15, pop())
		case cpOpcode_COPY:
			if at := len(refs) - int(oparg); at >= 0 && at < len(refs) {
				push(refs[at].instr, refs[at].local)
			} else {
				push(-1, -1)
			}
		case cpOpcode_SWAP:
			if at := len(refs) - int(oparg); at >= 0 && at < len(refs) {
				top := len(refs) - 1
				refs[at], refs[top] = refs[top], refs[at]
			}
		case cpOpcode_FORMAT_SIMPLE, cpOpcode_GET_ANEXT, cpOpcode_GET_ITER, cpOpcode_GET_LEN, cpOpcode_IMPORT_FROM,
			cpOpcode_MATCH_KEYS, cpOpcode_MATCH_MAPPING, cpOpcode_MATCH_SEQUENCE, cpOpcode_WITH_EXCEPT_START:
			for range _PyOpcode_num_pushed(int(it.op), int(oparg)) - _PyOpcode_num_popped(int(it.op), int(oparg)) {
				push(i, -1)
			}
		case cpOpcode_DICT_MERGE, cpOpcode_DICT_UPDATE, cpOpcode_LIST_APPEND, cpOpcode_LIST_EXTEND, cpOpcode_MAP_ADD,
			cpOpcode_RERAISE, cpOpcode_SET_ADD, cpOpcode_SET_UPDATE:
			for range _PyOpcode_num_popped(int(it.op), int(oparg)) - _PyOpcode_num_pushed(int(it.op), int(oparg)) {
				pop()
			}
		case cpOpcode_END_SEND:
			tos := pop()
			pop()
			pop()
			push(tos.instr, tos.local)
		case cpOpcode_SET_FUNCTION_ATTRIBUTE:
			tos := pop()
			pop()
			push(tos.instr, tos.local)
		case cpOpcode_CHECK_EXC_MATCH:
			pop()
			push(i, -1)
		case cpOpcode_FOR_ITER:
			push(i, -1)
		case cpOpcode_LOAD_ATTR, cpOpcode_LOAD_SUPER_ATTR:
			self := pop()
			if it.op == cpOpcode_LOAD_SUPER_ATTR {
				pop()
				pop()
			}
			push(i, -1)
			if oparg&1 != 0 {
				// A method call; conservatively assume that self is pushed
				// back onto the stack
				push(self.instr, self.local)
			}
		case cpOpcode_LOAD_SPECIAL, cpOpcode_PUSH_EXC_INFO:
			tos := pop()
			push(i, -1)
			push(tos.instr, tos.local)
		case cpOpcode_SEND:
			pop()
			push(i, -1)
		default:
			for range _PyOpcode_num_popped(int(it.op), int(oparg)) {
				pop()
			}
			for range _PyOpcode_num_pushed(int(it.op), int(oparg)) {
				push(i, -1)
			}
		}
	}
	// Mark instructions that produce values that are on the stack at the end
	// of the basic block
	for _, r := range refs {
		if r.instr >= 0 {
			flags[r.instr] |= refUnconsumed
		}
	}
	for i, it := range b.items {
		if flags[i] != 0 {
			continue
		}
		switch it.op {
		case cpOpcode_LOAD_FAST:
			it.op = cpOpcode_LOAD_FAST_BORROW
		case cpOpcode_LOAD_FAST_LOAD_FAST:
			it.op = cpOpcode_LOAD_FAST_BORROW_LOAD_FAST_BORROW
		}
	}
}
