// The instructions of a code object as CPython 3.15.3 has them: co_code,
// co_exceptiontable and co_linetable, and the offsets that f_lasti, tb_lasti,
// co_lines(), co_positions(), co_branches() and the events of sys.monitoring
// show.
//
// orochi: a code object holds orochi's register instructions
// (internal/bytecode), and dis, inspect and other programs read CPython's code
// units. The units are made when a program asks for them
// (PyCodeObject.units), from the register instructions, which stay what runs.
//
// The index of an instruction of orochi's and the offset of a code unit are two
// numbers for the same place. Everything inside the interpreter counts
// instructions; the functions of this file translate where Python code sees an
// offset or gives one. The offset of an instruction is that of the code unit
// that does its work, after the EXTENDED_ARGs and the loads of its operands.
//
// code() and code.replace() get their instructions back from the end of
// co_exceptiontable (unitsPayload): the units alone do not say which registers
// orochi's instructions use.

package vm

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/i2y/orochi/internal/bytecode"
)

// codeUnits are the code units of a code object. They do not change once they
// are made.
type codeUnits struct {
	// code is co_code.
	code string
	// main is the index of the code unit of each of orochi's instructions, and
	// after them that of each STORE_FAST that is a part of one
	// (bytecode.StoreIndex).
	main []int32
	// linetable is co_linetable, and exceptiontable the entries of
	// co_exceptiontable.
	linetable      string
	exceptiontable string
	// resume is the index of the RESUME that a frame starts at.
	resume int32
	// given is set when code() or code.replace() was given them, and they are
	// not those that makeCodeUnits makes.
	given bool
	// simple is set for those of simpleProgram, which are more than CPython has.
	simple bool
}

// codeLazy is what a code object computes of itself when it is needed.
type codeLazy struct {
	// positions is the position of each instruction, and of each store that is
	// a part of one (bytecode.Code.Positions), once they are decoded.
	positions atomic.Pointer[[]bytecode.Position]

	// yieldLive is the liveness of the registers of a suspended Yield
	// (frame_liveness.go).
	yieldLive atomic.Pointer[pythonYieldLiveness]

	live  codeLiveIn
	units atomic.Pointer[codeUnits]

	// quietHandlers has for each entry of coExceptiontable whether its handler
	// shows the exception to anybody (heldtraceback.go), and is made by the
	// first exception.
	quietHandlers atomic.Pointer[[]atomic.Uint32]

	// yieldLiveMu is held while yieldLive is made.
	yieldLiveMu sync.Mutex
}

// lazy returns the lazy part of co, which it makes at its first use.
func (co *PyCodeObject) lazy() *codeLazy {
	l := co.coLazy.Load()
	if l == nil {
		co.coLazy.CompareAndSwap(nil, new(codeLazy))
		l = co.coLazy.Load()
	}
	return l
}

// units returns the code units of co, which it makes at their first use. Any
// goroutine may call it: two that make them at once make the same.
func (co *PyCodeObject) units() *codeUnits {
	l := co.lazy()
	if u := l.units.Load(); u != nil {
		return u
	}
	u := makeCodeUnits(co.unitsInput())
	if l.units.CompareAndSwap(nil, u) {
		return u
	}
	return l.units.Load()
}

// unitsInput returns what the units of co are made of.
func (co *PyCodeObject) unitsInput() *codeUnitsInput {
	return &codeUnitsInput{
		instrs:      genericInstructions(co),
		positions:   co.positions(),
		handlers:    co.coExceptiontable,
		kinds:       co.kinds(),
		names:       co.coLocalsplusnames.ObItem,
		consts:      co.coConsts.ObItem,
		nregs:       co.coNlocalsplus + co.stacksize(),
		flags:       int(co.coFlags),
		firstlineno: int(co.coFirstlineno),
		first:       int(co.coFirsttraceable),
		held: func(pc, r int) bool {
			return co.liveness().frameRegisterHeld(pc, r)
		},
	}
}

// hasGivenUnits reports whether co has the code units, or the line table, that
// code() or code.replace() was given.
func (co *PyCodeObject) hasGivenUnits() bool {
	if l := co.coLazy.Load(); l != nil {
		if u := l.units.Load(); u != nil {
			return u.given
		}
	}
	return co.coRawLinetable
}

// _PyCode_GetCode is co.co_code.
func _PyCode_GetCode(co *PyCodeObject) Value { return PyBytes_FromString(co.units().code) }

// codeUnitsInput is what the code units are made of.
type codeUnitsInput struct {
	instrs      []bytecode.Instr // the generic ones
	positions   []bytecode.Position
	handlers    []bytecode.Handler
	kinds       []byte
	names       []Value // co_localsplusnames
	consts      []Value
	nregs       int
	flags       int
	firstlineno int
	first       int // coFirsttraceable
	// held reports whether the register r has a value that the instruction pc or
	// one after it reads.
	held func(pc, r int) bool
}

// loopIterators returns the registers of the iterators of loops, with the number
// of stack entries that CPython has for each: two for a for loop (the iterator
// and its index), one for an async for. An OpLoadNull that writes to one of them
// where nothing reads it any more stands for the POP_TOPs of a break or return
// that leaves the loop (basicblock.removeStackOps in internal/compiler).
func (in *codeUnitsInput) loopIterators() map[int32]int {
	var iters map[int32]int
	for i := range in.instrs {
		entries := 0
		switch in.instrs[i].Op {
		case bytecode.OpForIter:
			entries = 2
		case bytecode.OpGetANext:
			entries = 1
		default:
			continue
		}
		if iters == nil {
			iters = make(map[int32]int)
		}
		iters[in.instrs[i].B] = max(iters[in.instrs[i].B], entries)
	}
	return iters
}

/* Reading the units */

// len is the number of the code units.
func (u *codeUnits) len() int { return len(u.code) / 2 }

// opcode returns the first byte of the code unit at unit, or -1 outside the
// code.
func (u *codeUnits) opcode(unit int) int {
	if unit < 0 || unit >= u.len() {
		return -1
	}
	return int(u.code[2*unit])
}

// oparg returns the argument of the instruction at unit, with those of the
// EXTENDED_ARGs before it.
func (u *codeUnits) oparg(unit int) int {
	if unit < 0 || unit >= u.len() {
		return 0
	}
	arg := int(u.code[2*unit+1])
	// The unit before the EXTENDED_ARGs is an instruction or a cache entry,
	// whose first byte is 0.
	for p, shift := unit-1, 8; shift < 32 && u.opcode(p) == cpOpcode_EXTENDED_ARG; p, shift = p-1, shift+8 {
		arg |= int(u.code[2*p+1]) << shift
	}
	return arg
}

// next returns the index of the code unit after the instruction at unit and
// its caches.
func (u *codeUnits) next(unit int) int {
	if op := u.opcode(unit); op >= 0 {
		return unit + 1 + int(_PyOpcode_Caches[op])
	}
	return unit + 1
}

// jumpUnit returns the code unit of the jump of the instruction pc, which the
// TO_BOOL of its operand comes before.
func (u *codeUnits) jumpUnit(pc int) int {
	unit := int(u.main[pc])
	if u.opcode(unit) == cpOpcode_TO_BOOL {
		unit = u.next(unit)
		for u.opcode(unit) == cpOpcode_EXTENDED_ARG {
			unit++
		}
	}
	return unit
}

// jumpUnits returns the code units of the jump at the instruction pc and of
// the place that it goes to.
func (u *codeUnits) jumpUnits(pc int) (src, dest int, ok bool) {
	src = u.jumpUnit(pc)
	next := u.next(src)
	switch u.opcode(src) {
	case cpOpcode_JUMP_FORWARD, cpOpcode_SEND, cpOpcode_FOR_ITER, cpOpcode_POP_JUMP_IF_FALSE, cpOpcode_POP_JUMP_IF_TRUE,
		cpOpcode_POP_JUMP_IF_NONE, cpOpcode_POP_JUMP_IF_NOT_NONE:
		return src, next + u.oparg(src), true
	case cpOpcode_JUMP_BACKWARD, cpOpcode_JUMP_BACKWARD_NO_INTERRUPT, cpOpcode_END_ASYNC_FOR:
		return src, next - u.oparg(src), true
	}
	return 0, 0, false
}

// jumpAfter returns the code units of the jump of the JUMP event that the
// instruction pc has, and of the place that it goes to: its own jump, or for a
// comparison and for a conditional jump the one that ends a chain of
// comparisons (bytecode.InstrFlagJumpAfter). dest is the instruction that it
// goes to.
func (u *codeUnits) jumpAfter(pc, dest int) (src, to int, ok bool) {
	src, left, right, ok := u.branchUnits(pc)
	switch {
	case ok && dest == pc+1:
		src = left
	case ok:
		src = right
	default:
		if src, to, ok = u.jumpUnits(pc); ok {
			return src, to, true
		}
		src = u.next(int(u.main[pc]))
	}
	for {
		switch u.opcode(src) {
		case cpOpcode_POP_TOP, cpOpcode_SWAP, cpOpcode_EXTENDED_ARG:
			src++
		case cpOpcode_JUMP_FORWARD:
			return src, u.next(src) + u.oparg(src), true
		case cpOpcode_JUMP_BACKWARD:
			return src, u.next(src) - u.oparg(src), true
		default:
			return 0, 0, false
		}
	}
}

// handlerStart returns the first unit of the handler whose first instruction has
// the unit: a COPY or a SWAP can be before it.
func (u *codeUnits) handlerStart(unit int) int {
	start, value, n := -1, 0, 0
	for i := range len(u.exceptiontable) {
		b := u.exceptiontable[i]
		if value = value<<6 | int(b&63); b&64 != 0 {
			continue
		}
		if n%4 == 2 && value <= unit {
			start = max(start, value) // the target of an entry
		}
		value, n = 0, n+1
	}
	if start < 0 {
		return unit
	}
	return start
}

// branchUnits returns the code units of the branch at the instruction pc, as
// co_branches() and the events BRANCH_LEFT and BRANCH_RIGHT have them: the
// instruction that branches, and where it goes to when it does not jump and
// when it does. It reports false for an instruction that is no branch.
func (u *codeUnits) branchUnits(pc int) (src, left, right int, ok bool) {
	src, dest, ok := u.jumpUnits(pc)
	if !ok {
		return 0, 0, 0, false
	}
	next := u.next(src)
	switch u.opcode(src) {
	case cpOpcode_FOR_ITER:
		return src, next, dest + 2, true // Skips END_FOR and POP_ITER
	case cpOpcode_POP_JUMP_IF_FALSE, cpOpcode_POP_JUMP_IF_TRUE, cpOpcode_POP_JUMP_IF_NONE, cpOpcode_POP_JUMP_IF_NOT_NONE:
		/* Skip NOT_TAKEN */
		return src, next + 1, dest, true
	case cpOpcode_END_ASYNC_FOR:
		return dest, dest + 2, next, true
	}
	return 0, 0, 0, false
}

/* The offsets, in bytes */

// codeOffset returns the offset of the instruction pc of co, or of the store
// with the index pc (bytecode.StoreIndex), or -1 for one before the first.
func codeOffset(co *PyCodeObject, pc int) int {
	if pc < 0 {
		return -1
	}
	u := co.units()
	if pc >= len(u.main) {
		return len(u.code)
	}
	return 2 * int(u.main[pc])
}

// afterCallOffset returns the offset of the POP_TOP or STORE_FAST that takes the
// result of the call at the instruction pc of co, for which orochi has no
// instruction, or that of the call without one.
func afterCallOffset(co *PyCodeObject, pc int) int {
	u := co.units()
	unit := int(u.main[pc])
	if next := u.next(unit); next < u.len() {
		switch u.opcode(next) {
		case cpOpcode_POP_TOP, cpOpcode_STORE_FAST, cpOpcode_STORE_FAST_LOAD_FAST, cpOpcode_STORE_FAST_STORE_FAST:
			unit = next
		}
	}
	return 2 * unit
}

// suspendedOffset returns the offset of the instruction pointer of a frame
// that is not running, whose last instruction is pc: CPython's is past the
// RETURN_GENERATOR of a generator that has not started and past the
// YIELD_VALUE of one that has.
func suspendedOffset(co *PyCodeObject, pc int) int {
	off := codeOffset(co, pc)
	if op := co.units().opcode(off / 2); off >= 0 && (op == cpOpcode_YIELD_VALUE || op == cpOpcode_RETURN_GENERATOR) {
		off += 2
	}
	return off
}

// frameOffset returns the f_lasti of frame.
func frameOffset(ts *ThreadState, frame *_PyInterpreterFrame) int {
	co, pc := _PyFrame_GetCode(frame), _PyInterpreterFrame_LASTI(frame)
	if frame.atStore() {
		return codeOffset(co, monitoringStoreIndex(co, pc))
	}
	switch {
	case frame.owner == FRAME_OWNED_BY_FRAME_OBJECT:
		// The frame has ended: an exception left it if it was at a yield.
		return suspendedOffset(co, pc)
	case frame.ofGenerator() && frame.gen == nil: // suspended
		return suspendedOffset(co, pc)
	}
	if event, ok := reportedEvent(ts, frame); ok {
		// While an event for the resumption is reported, CPython's instruction
		// pointer is at the RESUME after the YIELD_VALUE; so it is for the
		// events of an exception that throw() raised there.
		switch event {
		case PY_MONITORING_EVENT_PY_RESUME, PY_MONITORING_EVENT_PY_THROW, PY_MONITORING_EVENT_RAISE,
			PY_MONITORING_EVENT_RERAISE, PY_MONITORING_EVENT_PY_UNWIND:
			return suspendedOffset(co, pc)
		}
	}
	return codeOffset(co, pc)
}

// eventOffset returns the offset that an event of sys.monitoring at the
// instruction pc of co has, and for a jump or a branch that of its destination
// dest too.
func eventOffset(co *PyCodeObject, event, pc, dest int) (int, int) {
	switch event {
	case PY_MONITORING_EVENT_PY_START:
		return 2 * int(co.units().resume), 0
	case PY_MONITORING_EVENT_PY_RESUME, PY_MONITORING_EVENT_PY_THROW:
		return suspendedOffset(co, pc), 0
	case PY_MONITORING_EVENT_STOP_ITERATION:
		// CPython's SEND goes to END_SEND and FOR_ITER to END_FOR, which have
		// the event.
		if u := co.units(); pc >= 0 && pc < len(u.main) {
			switch u.opcode(int(u.main[pc])) {
			case cpOpcode_SEND, cpOpcode_FOR_ITER:
				_, dest, _ := u.jumpUnits(pc)
				return 2 * dest, 0
			}
		}
	case PY_MONITORING_EVENT_EXCEPTION_HANDLED:
		if u := co.units(); pc >= 0 && pc < len(u.main) {
			return 2 * u.handlerStart(int(u.main[pc])), 0
		}
	case PY_MONITORING_EVENT_JUMP:
		if u := co.units(); pc >= 0 && pc < len(u.main) {
			if src, to, ok := u.jumpAfter(pc, dest); ok {
				return 2 * src, 2 * to
			}
		}
	case PY_MONITORING_EVENT_BRANCH_LEFT, PY_MONITORING_EVENT_BRANCH_RIGHT:
		u := co.units()
		if pc < 0 || pc >= len(u.main) {
			break
		}
		if u.opcode(int(u.main[pc])) == cpOpcode_SEND {
			// The branch of an async for is at the END_SEND of its SEND, and
			// goes to the end of the END_ASYNC_FOR before dest.
			_, src, _ := u.jumpUnits(pc)
			if event == PY_MONITORING_EVENT_BRANCH_LEFT {
				return 2 * src, 2 * (src + 2)
			}
			if dest > 0 && dest <= len(u.main) {
				return 2 * src, 2 * u.next(int(u.main[dest-1]))
			}
			return 2 * src, codeOffset(co, dest)
		}
		if src, left, right, ok := u.branchUnits(pc); ok {
			if event == PY_MONITORING_EVENT_BRANCH_LEFT {
				return 2 * src, 2 * left
			}
			return 2 * src, 2 * right
		}
	}
	return codeOffset(co, pc), codeOffset(co, dest)
}

// branchAtOffset returns the instruction of co whose branch has its event at
// offset, or -1. Instructions before the one that jumps can have the same units:
// the OpToBool in the handler of a with statement, and one without a unit.
func branchAtOffset(co *PyCodeObject, offset int) int {
	found := -1
	var instrs []bytecode.Instr
	for pc := range co.ninstrs() {
		at := -1
		if _, _, _, ok := co.units().branchUnits(pc); ok {
			at, _ = eventOffset(co, PY_MONITORING_EVENT_BRANCH_LEFT, pc, 0)
		}
		switch {
		case at != offset && found >= 0:
			return found
		case at != offset:
			continue
		case found < 0:
			found = pc
			continue
		}
		if instrs == nil {
			instrs = genericInstructions(co)
		}
		if target, _ := bytecode.ControlFlow(&instrs[pc]); target >= 0 {
			found = pc
		}
	}
	return found
}

/* Making the units */

// cuItem is an instruction of CPython's.
type cuItem struct {
	op  uint8
	arg int32
	pos bytecode.Position
	// exc is the index of the handler that protects it, or -1.
	exc int32
	// target is where a jump goes to, or, for nil, to is one more than the
	// index of the instruction that it goes to (codeunits_stack.go).
	target *cuBlock
	to     int32
	// gone is set for a SWAP that is not needed, and single for an instruction
	// that does not become a part of a superinstruction.
	gone, single bool

	merged *cuItem // the superinstruction that has it
	unit   int32   // the index of its code unit, after the EXTENDED_ARGs
}

// cuBlock is a run of instructions that jumps enter at its first one only.
type cuBlock struct {
	items []*cuItem
	depth int   // the number of stack entries at its start, or -1
	start int32 // the index of its first code unit
}

// cuProgram is the program that assembleUnits writes: its blocks, the item of
// each of orochi's instructions (nil for one that has none), the block and the
// stack depth of each handler, and the RESUME that a frame starts at.
type cuProgram struct {
	blocks   []*cuBlock
	main     []*cuItem
	handlers []*cuBlock
	depths   []int
	resume   *cuItem
}

// cuPrologue returns the instructions that CPython runs before those of the
// code generator: COPY_FREE_VARS and MAKE_CELL.
func cuPrologue(in *codeUnitsInput) []*cuItem {
	var items []*cuItem
	nfree := int32(0)
	for i, kind := range in.kinds {
		if kind&CO_FAST_FREE != 0 {
			nfree++
		} else if kind&CO_FAST_CELL != 0 {
			items = append(items, &cuItem{op: cpOpcode_MAKE_CELL, arg: int32(i), pos: noPosition, exc: -1})
		}
	}
	if nfree != 0 {
		items = append([]*cuItem{{op: cpOpcode_COPY_FREE_VARS, arg: nfree, pos: noPosition, exc: -1}}, items...)
	}
	return items
}

// resumeLocation returns the location of the RESUME that a frame starts at
// (codegen_enter_scope). orochi: it is a NOP, which older pyc files do not have
// where the instruction after it is on the same line. Code without any lines has
// none for the RESUME either, and code that was compiled with
// -X no_debug_ranges has no columns.
func (in *codeUnitsInput) resumeLocation() bytecode.Position {
	p := in.positions[in.first]
	if p.Col == 0 && p.EndCol == 0 {
		// The RESUME itself, or the end of a module without statements, which
		// has the same location.
		return p
	}
	if p.Col < 0 && (in.instrs[in.first].Op == bytecode.OpNop || int(p.Line) == in.firstlineno-1) {
		return p // the same without columns; a module's is on the line 0
	}
	pos := noPosition
	for _, p := range in.positions {
		if p.Col >= 0 {
			return bytecode.Position{Line: int32(in.firstlineno), EndLine: int32(in.firstlineno)}
		}
		if p.Line >= 0 {
			pos.Line, pos.EndLine = int32(in.firstlineno), int32(in.firstlineno)
		}
	}
	return pos
}

// makeCodeUnits translates the instructions of a code object.
func makeCodeUnits(in *codeUnitsInput) *codeUnits {
	if len(in.instrs) == 0 {
		return &codeUnits{}
	}
	if bytecode.CountStores(in.instrs, len(in.kinds)) != 0 {
		return makeSplitUnits(in)
	}
	handlerAt := in.handlerAt()
	p := stackProgram(in, handlerAt)
	simple := p == nil
	if simple {
		p = simpleProgram(in, handlerAt)
	}
	u := assembleUnits(in, p)
	u.simple = simple
	return u
}

// split returns the input with an OpMove for each store that an instruction does
// itself, by which the translation knows the STORE_FAST, and the new index of each
// instruction (bytecode.SplitStores).
func (in *codeUnitsInput) split() (*codeUnitsInput, []int32) {
	split := *in
	var index []int32
	split.instrs, split.positions, split.handlers, index =
		bytecode.SplitStores(in.instrs, in.positions, in.handlers, len(in.kinds), int32(in.nregs))
	split.nregs++
	split.first = int(index[in.first])
	n := len(in.instrs)
	of := make([]int, len(split.instrs)) // the instruction from which each goes on
	for pc := range n {
		for i := index[pc]; i < index[pc+1]; i++ {
			of[i] = pc + int(i-index[pc])
		}
	}
	split.held = func(pc, r int) bool { return pc < len(of) && r < in.nregs && in.held(of[pc], r) }
	return &split, index
}

// makeSplitUnits is makeCodeUnits for instructions that store their results in
// variables.
func makeSplitUnits(in *codeUnitsInput) *codeUnits {
	split, index := in.split()
	u := makeCodeUnits(split)
	n := len(in.instrs)
	main := make([]int32, n, len(split.instrs))
	for pc := range n {
		main[pc] = u.main[index[pc]]
	}
	for pc := range n {
		if index[pc+1]-index[pc] == 2 {
			main = append(main, u.main[index[pc]+1])
		}
	}
	u.main = main
	return u
}

// handlerAt returns the index of the handler that protects each instruction, or
// -1.
func (in *codeUnitsInput) handlerAt() []int32 {
	handlerAt := make([]int32, len(in.instrs))
	for i := range handlerAt {
		handlerAt[i] = -1
	}
	for i, h := range in.handlers {
		for pc := max(h.Start, 0); pc < h.End && int(pc) < len(handlerAt); pc++ {
			handlerAt[pc] = int32(i)
		}
	}
	return handlerAt
}

// plainOp returns the instruction of CPython's that the operation of in stands
// for, when it is one instruction with operands on the stack.
func plainOp(in *bytecode.Instr) (op uint8, arg int32, ok bool) {
	switch in.Op {
	case bytecode.OpLoadConst:
		return cpOpcode_LOAD_CONST, in.B, true
	case bytecode.OpLoadInt:
		return cpOpcode_LOAD_SMALL_INT, in.B, true
	case bytecode.OpLoadNone:
		return cpOpcode_LOAD_COMMON_CONSTANT, bytecode.CommonConstantNone, true
	case bytecode.OpLoadNull:
		return cpOpcode_PUSH_NULL, 0, true
	case bytecode.OpLoadCommonConstant:
		return cpOpcode_LOAD_COMMON_CONSTANT, in.B, true
	case bytecode.OpCheckFast:
		return cpOpcode_LOAD_FAST_CHECK, in.A, true
	case bytecode.OpDeleteFast:
		return cpOpcode_DELETE_FAST, in.A, true
	case bytecode.OpLoadDeref:
		return cpOpcode_LOAD_DEREF, in.B, true
	case bytecode.OpStoreDeref:
		return cpOpcode_STORE_DEREF, in.B, true
	case bytecode.OpDeleteDeref:
		return cpOpcode_DELETE_DEREF, in.A, true
	case bytecode.OpLoadFromDictOrDeref:
		return cpOpcode_LOAD_FROM_DICT_OR_DEREF, in.C, true
	case bytecode.OpMakeCell:
		return cpOpcode_MAKE_CELL, in.A, true
	case bytecode.OpLoadName:
		return cpOpcode_LOAD_NAME, in.B, true
	case bytecode.OpStoreName:
		return cpOpcode_STORE_NAME, in.B, true
	case bytecode.OpDeleteName:
		return cpOpcode_DELETE_NAME, in.B, true
	case bytecode.OpLoadGlobal:
		return cpOpcode_LOAD_GLOBAL, in.B << 1, true
	case bytecode.OpStoreGlobal:
		return cpOpcode_STORE_GLOBAL, in.B, true
	case bytecode.OpDeleteGlobal:
		return cpOpcode_DELETE_GLOBAL, in.B, true
	case bytecode.OpLoadFromDictOrGlobals:
		return cpOpcode_LOAD_FROM_DICT_OR_GLOBALS, in.C, true
	case bytecode.OpLoadLocals:
		return cpOpcode_LOAD_LOCALS, 0, true
	case bytecode.OpSetupAnnotations:
		return cpOpcode_SETUP_ANNOTATIONS, 0, true
	case bytecode.OpLoadAttr:
		return cpOpcode_LOAD_ATTR, in.C << 1, true
	case bytecode.OpLoadMethod:
		return cpOpcode_LOAD_ATTR, in.C<<1 | 1, true
	case bytecode.OpStoreAttr:
		return cpOpcode_STORE_ATTR, in.B, true
	case bytecode.OpDeleteAttr:
		return cpOpcode_DELETE_ATTR, in.B, true
	case bytecode.OpLoadSuperAttr:
		return cpOpcode_LOAD_SUPER_ATTR, in.C<<2 | int32(in.Flags&3), true
	case bytecode.OpLoadSpecial:
		return cpOpcode_LOAD_SPECIAL, in.C, true
	case bytecode.OpGetItem:
		return cpOpcode_BINARY_OP, NB_SUBSCR, true
	case bytecode.OpStoreItem:
		return cpOpcode_STORE_SUBSCR, 0, true
	case bytecode.OpDeleteItem:
		return cpOpcode_DELETE_SUBSCR, 0, true
	case bytecode.OpNegative:
		return cpOpcode_UNARY_NEGATIVE, 0, true
	case bytecode.OpPositive:
		return cpOpcode_CALL_INTRINSIC_1, 5, true // INTRINSIC_UNARY_POSITIVE
	case bytecode.OpInvert:
		return cpOpcode_UNARY_INVERT, 0, true
	case bytecode.OpToBool:
		return cpOpcode_TO_BOOL, 0, true
	case bytecode.OpIs:
		return cpOpcode_IS_OP, 0, true
	case bytecode.OpIsNot:
		return cpOpcode_IS_OP, 1, true
	case bytecode.OpIn:
		return cpOpcode_CONTAINS_OP, 0, true
	case bytecode.OpNotIn:
		return cpOpcode_CONTAINS_OP, 1, true
	case bytecode.OpGetIter:
		return cpOpcode_GET_ITER, 0, true
	case bytecode.OpGetAIter:
		return cpOpcode_GET_AITER, 0, true
	case bytecode.OpGetANext:
		return cpOpcode_GET_ANEXT, 0, true
	case bytecode.OpGetAwaitable:
		return cpOpcode_GET_AWAITABLE, in.C, true
	case bytecode.OpCall:
		return cpOpcode_CALL, in.C, true
	case bytecode.OpCallKw:
		return cpOpcode_CALL_KW, in.C, true
	case bytecode.OpCallEx:
		return cpOpcode_CALL_FUNCTION_EX, 0, true
	case bytecode.OpLoadBuildClass:
		return cpOpcode_LOAD_BUILD_CLASS, 0, true
	case bytecode.OpIntrinsic1:
		return cpOpcode_CALL_INTRINSIC_1, in.C, true
	case bytecode.OpIntrinsic2:
		return cpOpcode_CALL_INTRINSIC_2, in.C, true
	case bytecode.OpBuildTuple:
		return cpOpcode_BUILD_TUPLE, in.C, true
	case bytecode.OpBuildList:
		return cpOpcode_BUILD_LIST, in.C, true
	case bytecode.OpBuildSet:
		return cpOpcode_BUILD_SET, in.C, true
	case bytecode.OpBuildMap:
		return cpOpcode_BUILD_MAP, in.C, true
	case bytecode.OpBuildString:
		return cpOpcode_BUILD_STRING, in.C, true
	case bytecode.OpBuildSlice:
		return cpOpcode_BUILD_SLICE, in.C, true
	case bytecode.OpBuildInterpolation:
		return cpOpcode_BUILD_INTERPOLATION, int32(in.Flags), true
	case bytecode.OpBuildTemplate:
		return cpOpcode_BUILD_TEMPLATE, 0, true
	case bytecode.OpConvertValue:
		return cpOpcode_CONVERT_VALUE, in.C, true
	case bytecode.OpFormatSimple:
		return cpOpcode_FORMAT_SIMPLE, 0, true
	case bytecode.OpFormatWithSpec:
		return cpOpcode_FORMAT_WITH_SPEC, 0, true
	case bytecode.OpUnpackSequence:
		return cpOpcode_UNPACK_SEQUENCE, in.C, true
	case bytecode.OpUnpackEx:
		return cpOpcode_UNPACK_EX, in.C, true
	case bytecode.OpReturn:
		return cpOpcode_RETURN_VALUE, 0, true
	case bytecode.OpCleanupThrow:
		return cpOpcode_CLEANUP_THROW, 0, true
	case bytecode.OpPushExcInfo:
		return cpOpcode_PUSH_EXC_INFO, 0, true
	case bytecode.OpPopExcept:
		return cpOpcode_POP_EXCEPT, 0, true
	case bytecode.OpCheckExcMatch:
		return cpOpcode_CHECK_EXC_MATCH, 0, true
	case bytecode.OpCheckEgMatch:
		return cpOpcode_CHECK_EG_MATCH, 0, true
	case bytecode.OpWithExceptStart:
		return cpOpcode_WITH_EXCEPT_START, 0, true
	case bytecode.OpImportName:
		return cpOpcode_IMPORT_NAME, in.B<<2 | int32(in.Flags&3), true
	case bytecode.OpImportFrom:
		return cpOpcode_IMPORT_FROM, in.C, true
	case bytecode.OpMatchClass:
		return cpOpcode_MATCH_CLASS, in.C, true
	case bytecode.OpMatchMapping:
		return cpOpcode_MATCH_MAPPING, 0, true
	case bytecode.OpMatchSequence:
		return cpOpcode_MATCH_SEQUENCE, 0, true
	case bytecode.OpMatchKeys:
		return cpOpcode_MATCH_KEYS, 0, true
	case bytecode.OpGetLen:
		return cpOpcode_GET_LEN, 0, true
	case bytecode.OpBinarySlice:
		return cpOpcode_BINARY_SLICE, 0, true
	case bytecode.OpStoreSlice:
		return cpOpcode_STORE_SLICE, 0, true
	case bytecode.OpRaise:
		return cpOpcode_RAISE_VARARGS, int32(boolToInt(in.A >= 0) + boolToInt(in.A >= 0 && in.B >= 0)), true
	case bytecode.OpLt, bytecode.OpLe, bytecode.OpEq, bytecode.OpNe, bytecode.OpGt, bytecode.OpGe:
		// codegen_addcompare
		cmp := int32(in.Op - bytecode.OpLt)
		return cpOpcode_COMPARE_OP, cmp<<5 | cuCompareMasks[cmp], true
	}
	if in.Op >= bytecode.OpAdd && in.Op <= bytecode.OpInplaceMatrixMultiply {
		return cpOpcode_BINARY_OP, cuBinaryOps[in.Op-bytecode.OpAdd], true
	}
	return 0, 0, false
}

// cuCompareMasks is compare_masks of Python/codegen.c, by Py_LT and the others.
var cuCompareMasks = [6]int32{Py_LT: 2, Py_LE: 2 | 8, Py_EQ: 8, Py_NE: 1 | 2 | 4, Py_GT: 4, Py_GE: 4 | 8}

// cuBinaryOps are the NB_* of the operations from OpAdd to
// OpInplaceMatrixMultiply.
var cuBinaryOps = [...]int32{
	NB_ADD, NB_SUBTRACT, NB_MULTIPLY, NB_TRUE_DIVIDE, NB_FLOOR_DIVIDE, NB_REMAINDER, NB_POWER,
	NB_LSHIFT, NB_RSHIFT, NB_AND, NB_OR, NB_XOR, NB_MATRIX_MULTIPLY,
	NB_INPLACE_ADD, NB_INPLACE_SUBTRACT, NB_INPLACE_MULTIPLY, NB_INPLACE_TRUE_DIVIDE,
	NB_INPLACE_FLOOR_DIVIDE, NB_INPLACE_REMAINDER, NB_INPLACE_POWER, NB_INPLACE_LSHIFT,
	NB_INPLACE_RSHIFT, NB_INPLACE_AND, NB_INPLACE_OR, NB_INPLACE_XOR, NB_INPLACE_MATRIX_MULTIPLY,
}

// The places that a RESUME is at (pycore_opcode_utils.h).
const (
	RESUME_AT_FUNC_START     = 0
	RESUME_AFTER_YIELD       = 1
	RESUME_AFTER_YIELD_FROM  = 2
	RESUME_AFTER_AWAIT       = 3
	RESUME_AT_GEN_EXPR_START = 4

	RESUME_OPARG_DEPTH1_MASK = 0x8
)

const intrinsicStopiterationError = 3 // INTRINSIC_STOPITERATION_ERROR

// yieldResumeArg returns the oparg of the RESUME after the OpYield at pc.
func yieldResumeArg(in *codeUnitsInput, handlerAt []int32, pc int) int32 {
	if in.instrs[pc].Flags&1 != 0 {
		if in.flags&(CO_COROUTINE|CO_ASYNC_GENERATOR) != 0 {
			return RESUME_AFTER_AWAIT
		}
		return RESUME_AFTER_YIELD_FROM
	}
	arg := int32(RESUME_AFTER_YIELD)
	// label_exception_targets: the handler of the generator, which makes a
	// RuntimeError of a StopIteration, is the only one there.
	if h := handlerAt[pc]; h >= 0 {
		if t := in.instrs[in.handlers[h].Target]; t.Op == bytecode.OpIntrinsic1 && t.C == intrinsicStopiterationError {
			arg |= RESUME_OPARG_DEPTH1_MASK
		}
	}
	return arg
}

// getIterYieldFrom returns the oparg of the GET_ITER of a yield from, after
// fixup_getiter of Python/specialize.c.
func getIterYieldFrom(flags int) int32 {
	if flags&(CO_COROUTINE|CO_ITERABLE_COROUTINE) != 0 {
		return 2 // GET_ITER_YIELD_FROM_NO_CHECK
	}
	return 3 // GET_ITER_YIELD_FROM_CORO_CHECK
}

// cuFunctionAttributes are the bits of OpMakeFunction in the order of
// CPython's SET_FUNCTION_ATTRIBUTEs.
var cuFunctionAttributes = [...]uint8{8, 4, 16, 2, 1}

// asyncForEnds returns, by the index of each OpEndAsyncFor, the instruction
// that the OpSend of its loop goes to, and which of those a NOT_TAKEN comes
// before.
func asyncForEnds(in *codeUnitsInput) (sends map[int32]int32, notTaken map[int32]bool) {
	for _, h := range in.handlers {
		end := &in.instrs[h.Target]
		if end.Op != bytecode.OpEndAsyncFor {
			continue
		}
		if _, ok := sends[h.Target]; ok {
			continue
		}
		for i := h.Start; i < h.End && int(i) < len(in.instrs); i++ {
			if in.instrs[i].Op != bytecode.OpSend {
				continue
			}
			if sends == nil {
				sends, notTaken = make(map[int32]int32), make(map[int32]bool)
			}
			sends[h.Target] = in.instrs[i].C
			if end.Flags&bytecode.InstrFlagNotTaken != 0 {
				notTaken[in.instrs[i].C] = true
			}
			break
		}
	}
	return sends, notTaken
}

// simpleProgram translates each instruction by itself, without the loads of its
// operands.
func simpleProgram(in *codeUnitsInput, handlerAt []int32) *cuProgram {
	n := len(in.instrs)
	blocks := make([]*cuBlock, n)
	for i := range blocks {
		blocks[i] = &cuBlock{depth: -1}
	}
	p := &cuProgram{main: make([]*cuItem, n)}
	sends, notTaken := asyncForEnds(in)
	iters := in.loopIterators()
	// The blocks of the instructions that CPython has at the end of a for loop
	// or of a SEND, before the instruction that orochi's jump goes to. A jump
	// that is not the one of the loop or the SEND goes past them.
	forEnds, sendEnds := make(map[int32]*cuBlock), make(map[int32]*cuBlock)
	emit := func(b *cuBlock, pc int, op uint8, arg int32) *cuItem {
		it := &cuItem{op: op, arg: max(arg, 0), pos: in.positions[pc], exc: handlerAt[pc]}
		b.items = append(b.items, it)
		return it
	}
	for pc := range in.instrs {
		switch ins := &in.instrs[pc]; ins.Op {
		case bytecode.OpForIter:
			// The iterator is popped where the loop ends.
			if forEnds[ins.C] == nil {
				b := &cuBlock{depth: -1}
				emit(b, pc, cpOpcode_END_FOR, 0)
				emit(b, pc, cpOpcode_POP_ITER, 0)
				forEnds[ins.C] = b
			}
		case bytecode.OpSend:
			if sendEnds[ins.C] == nil {
				b := &cuBlock{depth: -1}
				emit(b, pc, cpOpcode_END_SEND, 0)
				if notTaken[ins.C] {
					emit(b, pc, cpOpcode_NOT_TAKEN, 0)
				}
				sendEnds[ins.C] = b
			}
		}
	}
	for pc := range in.instrs {
		ins, b := &in.instrs[pc], blocks[pc]
		if pc == 0 {
			b.items = append(cuPrologue(in), b.items...)
		}
		if pc == 0 && in.first > 1 {
			// The GET_ITER of a generator expression comes before its
			// RETURN_GENERATOR.
			emit(b, pc, cpOpcode_RESUME, RESUME_AT_GEN_EXPR_START).pos = noPosition
		}
		if pc == in.first && ins.Op != bytecode.OpNop {
			p.resume = emit(b, pc, cpOpcode_RESUME, RESUME_AT_FUNC_START)
			p.resume.pos = in.resumeLocation()
		}
		var it *cuItem
		switch ins.Op {
		case bytecode.OpNop:
			switch {
			case ins.Flags&bytecode.InstrFlagReturnGenerator != 0:
				it = emit(b, pc, cpOpcode_RETURN_GENERATOR, 0)
				emit(b, pc, cpOpcode_POP_TOP, 0)
			case pc == in.first:
				// The RESUME, or in older pyc files a pass on its line, which
				// CPython's compiler leaves out after it.
				it = emit(b, pc, cpOpcode_RESUME, RESUME_AT_FUNC_START)
				it.pos = in.resumeLocation()
				p.resume = it
			default:
				it = emit(b, pc, cpOpcode_NOP, 0)
			}
		case bytecode.OpMove:
			switch {
			case int(ins.B) < len(in.kinds):
				it = emit(b, pc, cpOpcode_LOAD_FAST, ins.B)
				if int(ins.A) < len(in.kinds) {
					emit(b, pc, cpOpcode_STORE_FAST, ins.A)
				}
			case int(ins.A) < len(in.kinds):
				it = emit(b, pc, cpOpcode_STORE_FAST, ins.A)
			default:
				it = emit(b, pc, cpOpcode_NOP, 0)
			}
		case bytecode.OpNot:
			it = emit(b, pc, cpOpcode_TO_BOOL, 0)
			emit(b, pc, cpOpcode_UNARY_NOT, 0)
		case bytecode.OpJump, bytecode.OpJumpBackward:
			op := uint8(cpOpcode_JUMP_FORWARD)
			if int(ins.A) <= pc {
				if op = cpOpcode_JUMP_BACKWARD; ins.Op == bytecode.OpJump {
					op = cpOpcode_JUMP_BACKWARD_NO_INTERRUPT
				}
			}
			it = emit(b, pc, op, 0)
			it.target = blocks[ins.A]
			if end := sendEnds[ins.A]; end != nil && pc > 0 && in.instrs[pc-1].Op == bytecode.OpCleanupThrow {
				it.target = end
			}
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
			if ins.Op == bytecode.OpJumpIfTrue || ins.Op == bytecode.OpJumpIfFalse {
				it = emit(b, pc, cpOpcode_TO_BOOL, 0)
			}
			jump := emit(b, pc, cuConditionalJump(ins.Op), 0)
			jump.target = blocks[ins.B]
			if it == nil {
				it = jump
			}
			emit(b, pc, cpOpcode_NOT_TAKEN, 0)
		case bytecode.OpForIter:
			it = emit(b, pc, cpOpcode_FOR_ITER, 0)
			it.target = forEnds[ins.C]
		case bytecode.OpSend:
			it = emit(b, pc, cpOpcode_SEND, 0)
			it.target = sendEnds[ins.C]
		case bytecode.OpEndAsyncFor:
			it = emit(b, pc, cpOpcode_END_ASYNC_FOR, 0)
			if send, ok := sends[int32(pc)]; ok {
				it.target = sendEnds[send]
			}
		case bytecode.OpYield:
			it = emit(b, pc, cpOpcode_YIELD_VALUE, int32(ins.Flags&1))
			emit(b, pc, cpOpcode_RESUME, yieldResumeArg(in, handlerAt, pc))
		case bytecode.OpGetYieldFromIter:
			it = emit(b, pc, cpOpcode_GET_ITER, getIterYieldFrom(in.flags))
		case bytecode.OpMakeFunction:
			emit(b, pc, cpOpcode_LOAD_CONST, ins.B)
			it = emit(b, pc, cpOpcode_MAKE_FUNCTION, 0)
			for _, bit := range cuFunctionAttributes {
				if ins.Flags&bit != 0 {
					emit(b, pc, cpOpcode_SET_FUNCTION_ATTRIBUTE, int32(bit))
				}
			}
		case bytecode.OpListAppend, bytecode.OpSetAdd, bytecode.OpMapAdd, bytecode.OpListExtend,
			bytecode.OpSetUpdate, bytecode.OpDictUpdate, bytecode.OpDictMerge:
			it = emit(b, pc, cuContainerOp(ins.Op), 1)
		case bytecode.OpReraise:
			it = emit(b, pc, cpOpcode_RERAISE, int32(boolToInt(ins.B >= 0)))
		case bytecode.OpLoadNull:
			if entries := iters[ins.A]; entries != 0 && !in.held(pc+1, int(ins.A)) {
				it = emit(b, pc, cpOpcode_POP_TOP, 0)
				if entries == 2 {
					emit(b, pc, cpOpcode_POP_TOP, 0)
				}
			} else {
				it = emit(b, pc, cpOpcode_PUSH_NULL, 0)
			}
		default:
			op, arg, ok := plainOp(ins)
			if !ok {
				op, arg = cpOpcode_NOP, 0
			}
			it = emit(b, pc, op, arg)
		}
		p.main[pc] = it
	}
	for _, h := range in.handlers {
		p.handlers = append(p.handlers, blocks[h.Target])
		p.depths = append(p.depths, max(int(h.Reg)-len(in.kinds), 0))
	}
	for pc, b := range blocks {
		falls := false
		if pc > 0 {
			_, falls = bytecode.ControlFlow(&in.instrs[pc-1])
		}
		for _, end := range []*cuBlock{forEnds[int32(pc)], sendEnds[int32(pc)]} {
			if end == nil {
				continue
			}
			if falls && !(end == sendEnds[int32(pc)] && in.instrs[pc-1].Op == bytecode.OpCleanupThrow) {
				emit(p.blocks[len(p.blocks)-1], pc-1, cpOpcode_JUMP_FORWARD, 0).target = b
			}
			p.blocks = append(p.blocks, end)
			falls = true
		}
		p.blocks = append(p.blocks, b)
	}
	return p
}

// cuConditionalJump returns the opcode of a conditional jump.
func cuConditionalJump(op bytecode.Op) uint8 {
	switch op {
	case bytecode.OpJumpIfTrue:
		return cpOpcode_POP_JUMP_IF_TRUE
	case bytecode.OpJumpIfFalse:
		return cpOpcode_POP_JUMP_IF_FALSE
	case bytecode.OpJumpIfNone:
		return cpOpcode_POP_JUMP_IF_NONE
	}
	return cpOpcode_POP_JUMP_IF_NOT_NONE
}

// cuContainerOp returns the opcode of an operation that adds to a container.
func cuContainerOp(op bytecode.Op) uint8 {
	switch op {
	case bytecode.OpListAppend:
		return cpOpcode_LIST_APPEND
	case bytecode.OpSetAdd:
		return cpOpcode_SET_ADD
	case bytecode.OpMapAdd:
		return cpOpcode_MAP_ADD
	case bytecode.OpListExtend:
		return cpOpcode_LIST_EXTEND
	case bytecode.OpSetUpdate:
		return cpOpcode_SET_UPDATE
	case bytecode.OpDictUpdate:
		return cpOpcode_DICT_UPDATE
	}
	return cpOpcode_DICT_MERGE
}

// extendedArgs returns the number of the EXTENDED_ARGs of arg (instr_size of
// Python/assemble.c).
func extendedArgs(arg int32) int32 {
	switch {
	case arg > 0xFFFFFF:
		return 3
	case arg > 0xFFFF:
		return 2
	case arg > 0xFF:
		return 1
	}
	return 0
}

// assembleUnits writes the code units of p: the arguments of the jumps, as
// resolve_jump_offsets of Python/assemble.c makes them, the caches and the
// tables.
func assembleUnits(in *codeUnitsInput, p *cuProgram) *codeUnits {
	// Relative jumps need the offsets, which depend on the EXTENDED_ARGs of the
	// jumps. An argument never loses a byte, so the loop ends.
	size := int32(0)
	for changed := true; changed; {
		changed = false
		size = 0
		for _, b := range p.blocks {
			b.start = size
			for _, it := range b.items {
				it.unit = size + extendedArgs(it.arg)
				size = it.unit + 1 + int32(_PyOpcode_Caches[it.op])
			}
		}
		for _, b := range p.blocks {
			for _, it := range b.items {
				if it.target == nil {
					continue
				}
				arg := it.target.start - (it.unit + 1 + int32(_PyOpcode_Caches[it.op]))
				switch it.op {
				case cpOpcode_JUMP_BACKWARD, cpOpcode_JUMP_BACKWARD_NO_INTERRUPT, cpOpcode_END_ASYNC_FOR:
					arg = -arg
				}
				// A jump that goes the other way, which only code that no
				// compiler made has, cannot be written.
				arg = max(arg, 0)
				if arg != it.arg && extendedArgs(arg) >= extendedArgs(it.arg) {
					it.arg = arg
					changed = true
				}
			}
		}
	}

	u := &codeUnits{main: make([]int32, len(in.instrs))}
	code := make([]byte, 0, 2*size)
	var table, lines []byte
	exc, excStart := int32(-1), int32(0)
	endRange := func(end int32) {
		if exc < 0 || end == excStart {
			return
		}
		// assemble_emit_exception_table_entry
		table = assemble_emit_exception_table_item(table, int(excStart), 1<<7)
		table = assemble_emit_exception_table_item(table, int(end-excStart), 0)
		table = assemble_emit_exception_table_item(table, int(p.handlers[exc].start), 0)
		table = assemble_emit_exception_table_item(table, p.depths[exc]<<1|boolToInt(in.handlers[exc].Lasti), 0)
	}
	sameHandler := func(a, b int32) bool {
		return a == b || a >= 0 && b >= 0 && p.handlers[a] == p.handlers[b] && p.depths[a] == p.depths[b] &&
			in.handlers[a].Lasti == in.handlers[b].Lasti
	}
	// assemble_location_info
	a_lineno, loc, locSize := int32(in.firstlineno), noPosition, 0
	endLocation := func() {
		for ; locSize > 8; locSize -= 8 {
			lines = write_location_info_entry(lines, &a_lineno, loc, 8)
		}
		if locSize > 0 {
			lines = write_location_info_entry(lines, &a_lineno, loc, locSize)
		}
		locSize = 0
	}
	for _, b := range p.blocks {
		for _, it := range b.items {
			start := it.unit - extendedArgs(it.arg)
			if !sameHandler(it.exc, exc) {
				endRange(start)
				exc, excStart = it.exc, start
			}
			if it.pos != loc {
				endLocation()
				loc = it.pos
			}
			for shift := extendedArgs(it.arg) * 8; shift > 0; shift -= 8 {
				code = append(code, cpOpcode_EXTENDED_ARG, byte(it.arg>>shift))
			}
			code = append(code, it.op, byte(it.arg))
			for range _PyOpcode_Caches[it.op] {
				code = append(code, 0, 0)
			}
			locSize += len(code)/2 - int(start)
		}
	}
	endRange(size)
	endLocation()
	u.code, u.exceptiontable, u.linetable = string(code), string(table), string(lines)

	unitOf := func(it *cuItem) int32 {
		for it != nil && it.merged != nil {
			it = it.merged
		}
		if it == nil {
			return -1
		}
		return it.unit
	}
	u.resume = max(unitOf(p.resume), 0)
	// An instruction that has no code unit has the place of the one after it,
	// where the program goes on, or that of the one before it: at the end, and
	// when only that one is on its line.
	next := make([]*cuItem, len(u.main))
	var it *cuItem
	for pc := len(u.main) - 1; pc >= 0; pc-- {
		if p.main[pc] != nil {
			it = p.main[pc]
		}
		next[pc] = it
	}
	it = nil
	for pc := range u.main {
		line := in.positions[pc].Line
		if p.main[pc] != nil {
			it = p.main[pc]
		} else if it == nil || next[pc] != nil && (next[pc].pos.Line == line || it.pos.Line != line) {
			u.main[pc] = max(unitOf(next[pc]), 0)
			continue
		}
		u.main[pc] = unitOf(it)
	}
	return u
}

/* The instructions in co_exceptiontable */

// co_exceptiontable is a list of entries of four varints. Its readers
// (get_exception_handler of Python/ceval.c, Lib/dis.py) stop at the end of the
// bytes, also inside an entry. orochi: after CPython's entries comes one that
// has no end, which only code() and code.replace() read: it holds what the code
// units do not say. co_exceptiontable goes with co_code wherever a program
// makes a code object again, in another process too, so the instructions are
// there; and co_linetable has nothing that its readers would have to know.
//
// The entry holds bytes in groups of 6 bits, each in a byte with the
// continuation bit of a varint. The first three varints end, which bounds what
// a reader that makes ints of them has to do; the last does not. The bytes are:
//
//	version             1 byte
//	crc32 of co_code, of co_linetable                4 bytes each
//	the instructions and the handlers, in marshal's encoding (marshal_code.go),
//	                    each after its length
//	the number of the code units that follow, and the code unit of each
//	                    instruction and of each store that is a part of one
//	                    (codeUnits.main), from that of the one before
//	the positions that co_linetable does not have at that unit: the index from
//	                    the one before, and four numbers
//	crc32 of all that   4 bytes
//
// where the numbers are those of binary.AppendVarint.

const unitsPayloadVersion = 2

// unitsPayload returns the last entry of the co_exceptiontable of co.
func unitsPayload(co *PyCodeObject) string {
	u := co.units()
	linetable := code_linetable(co)
	instrs := PyBytes_AS_STRING(marshal_code_bytes(co))
	handlers := PyBytes_AS_STRING(marshal_exceptiontable(co))
	p := make([]byte, 0, len(instrs)+len(handlers)+len(u.main)+32)
	p = append(p, unitsPayloadVersion)
	p = binary.LittleEndian.AppendUint32(p, crc32.ChecksumIEEE([]byte(u.code)))
	p = binary.LittleEndian.AppendUint32(p, crc32.ChecksumIEEE([]byte(linetable)))
	p = append(binary.AppendVarint(p, int64(len(instrs))), instrs...)
	p = append(binary.AppendVarint(p, int64(len(handlers))), handlers...)
	p = binary.AppendVarint(p, int64(len(u.main)))
	prev := int32(0)
	for _, unit := range u.main {
		p = binary.AppendVarint(p, int64(unit-prev))
		prev = unit
	}
	positions := co.positions()
	last := 0
	for i, pos := range linetable_positions_at(linetable, int(co.coFirstlineno), u.main) {
		if q := positions[i]; q != pos {
			p = binary.AppendVarint(p, int64(i-last))
			p = binary.AppendVarint(p, int64(q.Line)-int64(co.coFirstlineno))
			p = binary.AppendVarint(p, int64(q.EndLine)-int64(q.Line))
			p = binary.AppendVarint(p, int64(q.Col))
			p = binary.AppendVarint(p, int64(q.EndCol)-int64(q.Col))
			last = i
		}
	}
	p = binary.LittleEndian.AppendUint32(p, crc32.ChecksumIEEE(p))

	groups := (len(p)*8 + 5) / 6
	entry := make([]byte, groups)
	acc, bits := uint32(0), 0
	for i, r := 0, 0; i < groups; i++ {
		if bits < 6 {
			acc <<= 8
			if r < len(p) {
				acc |= uint32(p[r])
				r++
			}
			bits += 8
		}
		bits -= 6
		entry[i] = byte(acc>>bits)&63 | 64
	}
	for k := 1; k <= 3; k++ {
		entry[k*groups/4] &^= 64
	}
	entry[0] |= 128 // the start of an entry
	return string(entry)
}

// codeSource is what a payload holds.
type codeSource struct {
	crcCode, crcLinetable uint32
	instrs, handlers      string // in marshal's encoding
	main                  []int32
	// from is the code object that they are taken from, when it is not a
	// payload.
	from *PyCodeObject
	// moved are the positions that the line table does not have, by the
	// index of their instruction, their lines from the first line.
	moved map[int]bytecode.Position
}

var errUnitsPayload = errors.New("the end of co_exceptiontable is damaged")

// readUnitsPayload reads the last entry of a co_exceptiontable, of a code object
// with nlocalsplus variables.
func readUnitsPayload(entry string, nlocalsplus int) (*codeSource, error) {
	p := make([]byte, 0, len(entry)*6/8)
	acc, bits := uint32(0), 0
	for i := range len(entry) {
		acc = acc<<6 | uint32(entry[i]&63)
		if bits += 6; bits >= 8 {
			bits -= 8
			p = append(p, byte(acc>>bits))
		}
	}
	if len(p) < 13 || p[0] != unitsPayloadVersion {
		return nil, errUnitsPayload
	}
	end := len(p) - 4
	if crc32.ChecksumIEEE(p[:end]) != binary.LittleEndian.Uint32(p[end:]) {
		return nil, errUnitsPayload
	}
	s := &codeSource{crcCode: binary.LittleEndian.Uint32(p[1:]), crcLinetable: binary.LittleEndian.Uint32(p[5:])}
	r := marshalCodeReader{data: string(p[:end]), pos: 9}
	chunk := func() (string, bool) {
		n, ok := r.number()
		if !ok || n < 0 || n > int64(len(r.data)-r.pos) {
			return "", false
		}
		r.pos += int(n)
		return r.data[r.pos-int(n) : r.pos], true
	}
	var ok1, ok2 bool
	s.instrs, ok1 = chunk()
	s.handlers, ok2 = chunk()
	if !ok1 || !ok2 {
		return nil, errUnitsPayload
	}
	instrs, err := marshal_read_code(s.instrs)
	if err != nil {
		return nil, err
	}
	n, ok := r.number()
	if !ok || n != int64(len(instrs)+bytecode.CountStores(instrs, nlocalsplus)) {
		return nil, errUnitsPayload
	}
	s.main = make([]int32, n)
	unit := int64(0)
	for i := range s.main {
		d, ok := r.number32()
		if unit += int64(d); !ok || unit < 0 || unit != int64(int32(unit)) {
			return nil, errUnitsPayload
		}
		s.main[i] = int32(unit)
	}
	for i := int64(0); r.more(); {
		d, ok1 := r.number32()
		line, ok2 := r.number32()
		dend, ok3 := r.number32()
		col, ok4 := r.number32()
		dcol, ok5 := r.number32()
		if i += int64(d); !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || i < 0 || i >= int64(len(s.main)) {
			return nil, errUnitsPayload
		}
		if s.moved == nil {
			s.moved = make(map[int]bytecode.Position)
		}
		s.moved[int(i)] = bytecode.Position{Line: line, EndLine: line + dend, Col: col, EndCol: col + dcol}
	}
	return s, nil
}

// splitExceptionTable returns the entries of a co_exceptiontable and what
// follows them, an entry without an end.
func splitExceptionTable(table string) (entries, rest string) {
	r := 0
	for r < len(table) {
		start := r
		for range 4 {
			for r < len(table) && table[r]&64 != 0 {
				r++
			}
			if r >= len(table) {
				return table[:start], table[start:]
			}
			r++
		}
	}
	return table, ""
}

// linetable_positions_at returns the positions that linetable gives to the code
// units units, which ascend but for a few.
func linetable_positions_at(linetable string, firstlineno int, units []int32) []bytecode.Position {
	n := int32(0)
	for _, unit := range units {
		n = max(n, unit+1)
	}
	// A table that is shorter than the code gives no positions past its end.
	n = min(n, int32(min(8*len(linetable), 1<<30)))
	all := linetable_positions(linetable, firstlineno, int(n))
	positions := make([]bytecode.Position, len(units))
	for i, unit := range units {
		if positions[i] = noPosition; unit < n {
			positions[i] = all[unit]
		}
	}
	return positions
}

// readSource finds the instructions of a code object that code() or, for from,
// code.replace() makes with the co_code and the co_exceptiontable of con (NULL
// for those that replace() was not given): the ones of from, or the ones at the
// end of co_exceptiontable. It returns them with the units that they had.
func readSource(con *marshalCodeConstructor, from *PyCodeObject) (*codeSource, *codeUnits, error) {
	entries, payload := "", ""
	if !con.exceptiontable.IsNULL() {
		entries, payload = splitExceptionTable(PyBytes_AS_STRING(con.exceptiontable))
	}
	if from != nil {
		u := from.units()
		if con.code.IsNULL() || PyBytes_AS_STRING(con.code) == u.code {
			handlers := NULL
			switch {
			case con.exceptiontable.IsNULL() || entries == u.exceptiontable:
				handlers = marshal_exceptiontable(from)
			case entries == "" && payload == "":
				// No handlers.
				handlers = marshal_handlers(nil)
			}
			if !handlers.IsNULL() {
				if con.exceptiontable.IsNULL() {
					entries = u.exceptiontable
				}
				return &codeSource{
					instrs:   PyBytes_AS_STRING(marshal_code_bytes(from)),
					handlers: PyBytes_AS_STRING(handlers), main: u.main, from: from,
				}, &codeUnits{code: u.code, main: u.main, exceptiontable: strings.Clone(entries), resume: u.resume, simple: u.simple}, nil
			}
		}
	}
	if payload == "" {
		// orochi: CPython runs any co_code. Here the instructions that run
		// are not co_code.
		if from != nil && con.exceptiontable.IsNULL() {
			return nil, nil, errors.New("co_code of another code object needs its co_exceptiontable too")
		}
		return nil, nil, errors.New("co_exceptiontable does not have the instructions of co_code")
	}
	s, err := readUnitsPayload(payload, PyTuple_GET_SIZE(asTuple(con.localsplusnames)))
	if err != nil {
		return nil, nil, err
	}
	code := ""
	if !con.code.IsNULL() {
		code = PyBytes_AS_STRING(con.code)
	} else {
		code = from.units().code
	}
	if crc32.ChecksumIEEE([]byte(code)) != s.crcCode {
		return nil, nil, errors.New("co_code and co_exceptiontable are not of the same code object")
	}
	for _, unit := range s.main {
		if int(unit) >= len(code)/2 {
			return nil, nil, errUnitsPayload
		}
	}
	u := &codeUnits{code: strings.Clone(code), main: s.main, exceptiontable: strings.Clone(entries)}
	for unit := range u.len() {
		if u.opcode(unit) == cpOpcode_RESUME && code[2*unit+1] == RESUME_AT_FUNC_START {
			u.resume = int32(unit)
			break
		}
	}
	return s, u, nil
}
