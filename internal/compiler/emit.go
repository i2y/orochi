// Translated from CPython 3.15.3 Python/codegen.c, Python/compile.c,
// Python/flowgraph.c and Python/assemble.c: instruction construction.
//
// orochi: CPython first emits a stack-machine instruction sequence and only
// later resolves labels and exception-table entries. orochi's sequence is a
// register-machine sequence, so temporary operands are allocated while the
// visitors run and are shifted behind the final localsplus when the code
// object is assembled. Labels are resolved to instruction indexes here rather
// than through CPython's basic-block CFG.

package compiler

import (
	"fmt"
	"slices"
	"sort"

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

// jumpNoInterrupt, in the flags of an OpJump the codegen emits, makes it
// C's pseudo-operation JUMP_NO_INTERRUPT; an OpJump without it is C's JUMP.
// resolve turns them into the operations resolve_unconditional_jumps
// (assemble.c) makes of them: JUMP_FORWARD (an OpJump), JUMP_BACKWARD (an
// OpJumpBackward, which checks the eval breaker) or, of JUMP_NO_INTERRUPT,
// JUMP_BACKWARD_NO_INTERRUPT (an OpJump), and clears the flag.
const jumpNoInterrupt = 1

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
// cleared once removeRedundantFastChecks has run. It shares no bit with the
// fusion flags that the specialization pass sets on a Move.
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
func (r *regAlloc) release(mark int) {
	if mark < r.next {
		r.next = mark
	}
}

// releaseOverflow frees the registers allocated since mark when more than
// bytecode.MaxCompactRegisters are allocated. Registers are numbered without
// reuse so that CompactRegisters can pack them by liveness, as C's stack
// does, and it can do so for that many. A function that needs more, a module
// of tens of thousands of statements or a chain of as many comparisons, would
// take as many registers as it has temporaries, and the passes over its code
// memory by their number times its blocks. Where C pops its stack, the code
// that has finished with its temporaries calls this.
func (r *regAlloc) releaseOverflow(mark int) {
	if r.next > bytecode.MaxCompactRegisters {
		r.release(mark)
	}
}

// resolve applies labels and turns the per-instruction protected intervals
// into the sorted, non-overlapping exception table. When intervals nest, the
// innermost interval owns the instruction, exactly as CPython's flowgraph
// exception-table construction does.
func (s *instrSequence) resolve(consts ...[]bytecode.Const) ([]bytecode.Instr, []bytecode.Position, []bytecode.Handler, error) {
	for _, fx := range s.fixups {
		t, ok := s.labels[fx.lbl.id]
		if !ok {
			return nil, nil, nil, fmt.Errorf("compiler: unresolved label %d", fx.lbl.id)
		}
		in := &s.instrs[fx.pc]
		switch fx.field {
		case 0:
			in.A = t
		case 1:
			in.B = t
		case 2:
			in.C = t
		}
		if in.Op == bytecode.OpJump {
			// resolve_unconditional_jumps
			if int(t) < fx.pc && in.Flags&jumpNoInterrupt == 0 {
				in.Op = bytecode.OpJumpBackward
			}
			in.Flags = 0
		}
	}

	type owner struct {
		target int32
		reg    int32
		lasti  bool
		serial int
		width  int32
	}
	owners := make([]owner, len(s.instrs))
	has := make([]bool, len(s.instrs))
	for _, rr := range s.ranges {
		st, ok1 := s.labels[rr.start.id]
		en, ok2 := s.labels[rr.end.id]
		tg, ok3 := s.labels[rr.target.id]
		if !ok1 || !ok2 || !ok3 {
			return nil, nil, nil, fmt.Errorf("compiler: unresolved exception-range label")
		}
		if en <= st {
			continue
		}
		width := en - st
		popped := make([][2]int32, 0, len(rr.popped))
		for _, sp := range rr.popped {
			ps, ok1 := s.labels[sp.start.id]
			pe, ok2 := s.labels[sp.end.id]
			if !ok1 || !ok2 {
				return nil, nil, nil, fmt.Errorf("compiler: unresolved popped-block label")
			}
			popped = append(popped, [2]int32{ps, pe})
		}
	pcs:
		for pc := int(st); pc < int(en) && pc < len(owners); pc++ {
			for _, sp := range popped {
				if int32(pc) >= sp[0] && int32(pc) < sp[1] {
					continue pcs
				}
			}
			if !has[pc] || width < owners[pc].width || width == owners[pc].width && rr.serial > owners[pc].serial {
				owners[pc] = owner{target: tg, reg: rr.reg, lasti: rr.lasti, serial: rr.serial, width: width}
				has[pc] = true
			}
		}
	}
	var handlers []bytecode.Handler
	for pc := 0; pc < len(owners); {
		if !has[pc] {
			pc++
			continue
		}
		start := pc
		o := owners[pc]
		for pc < len(owners) && has[pc] && owners[pc] == o {
			pc++
		}
		handlers = append(handlers, bytecode.Handler{
			Start: int32(start), End: int32(pc), Target: o.target, Reg: o.reg, Lasti: o.lasti,
		})
	}
	sort.SliceStable(handlers, func(i, j int) bool { return handlers[i].Start < handlers[j].Start })
	instrs, positions, handlers := optimizeRegisterSequence(s.instrs, s.positions, handlers, consts...)
	return instrs, positions, handlers, nil
}
