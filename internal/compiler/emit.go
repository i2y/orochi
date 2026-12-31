// Translated from CPython 3.15.3 Python/codegen.c, Python/compile.c,
// Python/flowgraph.c and Python/assemble.c: instruction construction.
//
// orochi: CPython first emits a stack-machine instruction sequence and only
// later resolves labels and exception-table entries. orochi's sequence is a
// register-machine sequence, so temporary operands are allocated while the
// visitors run and are shifted behind the final localsplus when the code
// object is assembled. The sequence has the ranges of the exception handlers
// in place of SETUP_FINALLY, SETUP_CLEANUP, SETUP_WITH and POP_BLOCK.

package compiler

import (
	"fmt"
	"slices"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/symtable"
)

type location = symtable.PySourceLocation

var noLocation = symtable.NO_LOCATION

func LOC[N interface{ GetLoc() *ast.Loc }](x N) location {
	return symtable.SRC_LOCATION_FROM_AST(x)
}

func posOf(loc location) bytecode.Position {
	return bytecode.Position{
		Line:    int32(loc.Lineno),
		EndLine: int32(loc.EndLineno),
		Col:     int32(loc.ColOffset),
		EndCol:  int32(loc.EndColOffset),
	}
}

// Registers under construction are tagged because the number of fast locals
// grows during code generation, while the final frame layout places cells,
// free variables and temporaries after all of them.
const (
	tempRegBase = 1 << 24
	cellRegBase = 1 << 25
	freeRegBase = 1 << 26
)

func tempReg(i int) int32 { return int32(tempRegBase + i) }
func cellReg(i int) int32 { return int32(cellRegBase + i) }
func freeReg(i int) int32 { return int32(freeRegBase + i) }

type label struct{ id int }

var noLabel = label{}

type jumpFixup struct {
	pc    int
	field int // 0 A, 1 B, 2 C
	lbl   label
}

type protectedRange struct {
	start, end, target label
	reg                int32
	lasti              bool
	serial             int
	// popped are the spans inside start..end that the range does not
	// cover: paths on which C's POP_BLOCK ends the block before its end
	// (popBlock).
	popped []labelSpan
}

// labelSpan is the instructions from the label start up to, not including,
// the label end.
type labelSpan struct{ start, end label }

type instrSequence struct {
	instrs    []bytecode.Instr
	positions []bytecode.Position
	labels    map[int]int32
	nextLabel int
	fixups    []jumpFixup
	ranges    []protectedRange
}

func newInstrSequence() *instrSequence {
	return &instrSequence{labels: make(map[int]int32), nextLabel: 1}
}

func (s *instrSequence) newLabel() label {
	l := label{s.nextLabel}
	s.nextLabel++
	return l
}

func (s *instrSequence) useLabel(l label) {
	s.labels[l.id] = int32(len(s.instrs))
}

func (s *instrSequence) pc() int { return len(s.instrs) }

// insertUnlabeledSequence inserts the instructions of ann at pos before label
// resolution. This is _PyInstructionSequence_SetAnnotationsCode plus the
// expansion of ANNOTATIONS_PLACEHOLDER in flowgraph.c. CPython requires the
// annotation-setup sequence to contain no jump targets; the nested
// __annotate__ code object's jumps are in its own sequence.
func (s *instrSequence) insertUnlabeledSequence(pos int, ann *instrSequence) {
	n := len(ann.instrs)
	if n == 0 {
		return
	}
	if len(ann.fixups) != 0 || len(ann.ranges) != 0 {
		panic("compiler: annotation setup sequence has control flow")
	}
	instrs := make([]bytecode.Instr, 0, len(s.instrs)+n)
	instrs = append(instrs, s.instrs[:pos]...)
	instrs = append(instrs, ann.instrs...)
	instrs = append(instrs, s.instrs[pos:]...)
	s.instrs = instrs
	positions := make([]bytecode.Position, 0, len(s.positions)+n)
	positions = append(positions, s.positions[:pos]...)
	positions = append(positions, ann.positions...)
	positions = append(positions, s.positions[pos:]...)
	s.positions = positions
	for id, pc := range s.labels {
		if int(pc) >= pos {
			s.labels[id] = pc + int32(n)
		}
	}
	for i := range s.fixups {
		if s.fixups[i].pc >= pos {
			s.fixups[i].pc += n
		}
	}
}

// insertInstruction translates _PyInstructionSequence_InsertInstruction: it
// inserts an instruction at pos, and every label at or after pos moves with
// its instruction.
func (s *instrSequence) insertInstruction(pos int, loc location, op bytecode.Op, flags uint8, a, b, c int32) {
	s.instrs = slices.Insert(s.instrs, pos, bytecode.Instr{Op: op, Flags: flags, A: a, B: b, C: c})
	s.positions = slices.Insert(s.positions, pos, posOf(loc))
	// fix the labels map
	for id, pc := range s.labels {
		if int(pc) >= pos {
			s.labels[id] = pc + 1
		}
	}
	for i := range s.fixups {
		if s.fixups[i].pc >= pos {
			s.fixups[i].pc++
		}
	}
}

// firstTraceable returns the index of the instruction after the one that
// stands for RETURN_GENERATOR, which the unit has.
func (s *instrSequence) firstTraceable() int { return bytecode.FirstTraceable(s.instrs, true) }

func (s *instrSequence) emit(loc location, op bytecode.Op, flags uint8, a, b, c int32) int {
	s.instrs = append(s.instrs, bytecode.Instr{Op: op, Flags: flags, A: a, B: b, C: c})
	s.positions = append(s.positions, posOf(loc))
	return len(s.instrs) - 1
}

func jumpOperandField(op bytecode.Op) int {
	switch op {
	case bytecode.OpJump, bytecode.OpJumpBackward:
		return 0
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		return 1
	case bytecode.OpForIter, bytecode.OpSend:
		return 2
	}
	panic(fmt.Sprintf("jumpOperandField(%s)", op))
}

func (s *instrSequence) emitJump(loc location, op bytecode.Op, target label, a, b int32) int {
	pc := s.emit(loc, op, 0, 0, 0, 0)
	field := jumpOperandField(op)
	s.fixups = append(s.fixups, jumpFixup{pc: pc, field: field, lbl: target})
	switch field {
	case 1:
		s.instrs[pc].A = a
	case 2:
		s.instrs[pc].A = a
		s.instrs[pc].B = b
	}
	return pc
}

// emitJumpNoInterrupt emits C's JUMP_NO_INTERRUPT to target.
func (s *instrSequence) emitJumpNoInterrupt(loc location, target label) int {
	pc := s.emitJump(loc, bytecode.OpJump, target, 0, 0)
	s.instrs[pc].Flags = jumpNoInterrupt
	return pc
}

// storeFastMaybeNull, in the flags of an OpMove the codegen emits, makes it
// C's pseudo-operation STORE_FAST_MAYBE_NULL: the move stores a value that
// may be NULL (the restore of a local that an inlined comprehension saved
// with LOAD_FAST_AND_CLEAR, which may have been unbound), so the local is
// not known to be bound after it. flowgraph.c's pass that adds the checks
// for loads of uninitialized variables is its only reader, and the flag is
// cleared once removeRedundantFastChecks has run.
const storeFastMaybeNull = 0x80

// protect records the protected range from start to end, whose handler is
// target, and returns its index for popBlock.
func (s *instrSequence) protect(start, end, target label, reg int32, lasti bool) int {
	s.ranges = append(s.ranges, protectedRange{start: start, end: end, target: target, reg: reg, lasti: lasti, serial: len(s.ranges)})
	return len(s.ranges) - 1
}

// popBlock is C's POP_BLOCK on a path that leaves range rng before the
// range's end, the unwinding done by a return, break or continue, or the
// normal completion of an exception handler. The instructions from start up
// to end are not in the range, so an exception they raise goes to the
// handler of the enclosing block, as in CPython, where the block is no longer
// on the stack there.
func (s *instrSequence) popBlock(rng int, start, end label) {
	s.ranges[rng].popped = append(s.ranges[rng].popped, labelSpan{start: start, end: end})
}

// regAlloc is a stack of temporary register indexes. Marks are restored in
// LIFO order; persistent values simply keep their registers below the mark.
type regAlloc struct {
	next, max int
}

func (r *regAlloc) alloc() int32 {
	x := r.next
	r.next++
	if r.next > r.max {
		r.max = r.next
	}
	return tempReg(x)
}

func (r *regAlloc) allocRun(n int) int32 {
	x := r.next
	r.next += n
	if r.next > r.max {
		r.max = r.next
	}
	return tempReg(x)
}

func (r *regAlloc) mark() int { return r.next }

// release frees the registers allocated since mark. The runs of the code that
// takes them again overlap with those of the code before, and CompactRegisters
// keeps overlapping runs together. So this is for a few operands; what can hold
// calls or displays one after the other (the items of a display, the cases of a
// match) uses releaseOverflow.
func (r *regAlloc) release(mark int) {
	if mark < r.next {
		r.next = mark
	}
}

// ReleaseRegistersFrom is the number of registers from which on a function frees
// those of a finished statement or item for the next (regAlloc.releaseOverflow).
// Such a function is not packed: with one register for many values, packing puts
// more results where an ended value still is, not where an operand was. While the
// instruction runs, that value is alive: an __exit__ would run before the iterator
// of the loop that the exception left is gone. Few functions need so many
// registers. It is a variable for the tests, where a small number makes nearly
// every function free them. No compilation may run while it changes.
var ReleaseRegistersFrom = bytecode.MaxCompactRegisters

// packRegisters packs the registers of finished code. A variable for the tests.
var packRegisters = bytecode.CompactRegisters

// releaseOverflow frees the registers allocated since mark when more than
// ReleaseRegistersFrom are allocated. Registers are numbered without reuse so
// that CompactRegisters can pack them by liveness, as C's stack does. A module of
// tens of thousands of statements, or a chain of as many comparisons, would
// take as many registers as it has temporaries, and the passes over its code
// memory by their number times its blocks. Where C pops its stack, the code
// that has finished with its temporaries calls this.
func (r *regAlloc) releaseOverflow(mark int) {
	if r.next > ReleaseRegistersFrom {
		r.release(mark)
	}
}

// releaseItem frees the registers of an item of a display of n items. Those of a
// long display are free for the next item at once, as it could take all that a
// function may have. A short one keeps them for CompactRegisters: the displays of
// a function would else take the same registers from different ones on (release).
func (r *regAlloc) releaseItem(mark, n int) {
	if n > 256 {
		r.release(mark)
	} else {
		r.releaseOverflow(mark)
	}
}
