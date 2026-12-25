// Package bytecode defines orochi's register bytecode: the code that
// internal/compiler makes of a module, class body or function and that
// internal/vm runs.
//
// A frame holds its fast locals, cells and free variables (CPython's
// localsplus) followed by temporary registers; an instruction names
// registers by their index in that array, so no value stack exists.
// Exceptions unwind through a per-code table of handlers, as in CPython
// 3.11 and later.
package bytecode

import "math/big"

// Op is an operation.
type Op uint8

// Instr is an instruction: an operation and the operands it says how to
// read (registers, indices of constants or names, jump targets, counts).
//
// Cache belongs to the interpreter: the index of the instruction's inline cache
// among those of its code object, once that is about to run. It is 0 in all
// other instructions, and in those that have no inline cache.
type Instr struct {
	Op    Op
	Flags uint8
	Cache uint16
	A     int32
	B     int32
	C     int32
}

// Instruction flags whose meaning depends on the operation. For the
// instructions the interpreter fuses, they certify the shape of the following
// instructions and that control cannot enter those instructions directly;
// bytecode.Validate checks both facts. A fused instruction still performs
// every register write of the instructions it skips.
const (
	InstrFlagFusedNext   = 0x01 // the next instruction has the operation's fusible shape
	InstrFlagFusedBranch = 0x02 // the conditional branch after a comparison has its fusible shape
	InstrFlagMoveChain   = 0x02 // on Move, the next instruction is another non-entry Move
	InstrFlagFusedCall   = 0x04 // on LoadMethod, the next instruction is its non-entry positional Call
	// On a conditional jump, CPython has a JUMP after it, on the path of the
	// jump or on the one of the next instruction, over or after the POP_TOP that
	// ends a chain of comparisons. orochi goes to its target directly, and
	// monitoring fires the JUMP event.
	InstrFlagJumpAfterTaken    = 0x02
	InstrFlagJumpAfterNotTaken = 0x04
	// On a comparison, the last one of a chain whose value is used: the same
	// JUMP comes after it.
	InstrFlagJumpAfter = 0x08
	// On EndAsyncFor, the loop is a statement: CPython has a NOT_TAKEN after
	// its SEND, and monitoring fires the BRANCH_LEFT event of it.
	InstrFlagNotTaken = 0x01
	// On ForIter, the next instruction is a non-entry UnpackSequence of the
	// iterated value into registers that include the value's own, or that value
	// is in a temporary register (forIterUnpacks).
	InstrFlagForIterUnpack = 0x01
	// On a BuildMap of no items, the next instructions are the non-entry Move,
	// DictMerge and CallEx of a call whose only keyword arguments are those of
	// **name (starStarCall).
	InstrFlagStarStarCall = 0x01
	// On Nop, the place of RETURN_GENERATOR (FirstTraceable). The low bits are
	// left to the passes of the compiler.
	InstrFlagReturnGenerator = 0x80
)

// FirstTraceable returns the index of the instruction at which a frame of a
// code object with the instructions instrs starts: CPython's
// _co_firsttraceable, the first RESUME that is not RESUME_AT_GEN_EXPR_START.
// It is 0 but for the code of a generator, coroutine or async generator
// (generator says whether the code has one of their flags), where the
// instructions before it are those that CPython runs before a frame belongs
// to the generator: the GET_ITER or GET_AITER of a generator expression and
// RETURN_GENERATOR, which is a Nop here (InstrFlagReturnGenerator).
func FirstTraceable(instrs []Instr, generator bool) int {
	if !generator {
		return 0
	}
	for pc := 0; pc < 2 && pc+1 < len(instrs); pc++ {
		in := instrs[pc]
		if in.Op == OpNop && in.Flags&InstrFlagReturnGenerator != 0 {
			return pc + 1
		}
		if in.Op != OpGetIter && in.Op != OpGetAIter {
			break
		}
	}
	return 0
}

// Position is the source span of an instruction: lines from 1, columns as
// UTF-8 byte offsets from 0, as CPython's co_positions(). A line of -1
// means the instruction has no position.
type Position struct {
	Line, EndLine, Col, EndCol int32
}

// Handler is an entry of the exception table: an exception raised by an
// instruction in [Start, End) is stored in register Reg and execution
// continues at Target. With Lasti, register Reg+1 also receives the index
// of the instruction that raised, as an int, for the OpReraise that ends
// the handler to report (CPython's lasti, pushed for the cleanup handlers
// of with and finally). Entries do not overlap: an instruction has at most
// one handler, the innermost one, as in CPython's exception table, and the
// entries are sorted by Start.
type Handler struct {
	Start, End, Target int32
	Reg                int32
	Lasti              bool
}

// ConstKind is the kind of a constant.
type ConstKind uint8

// The kinds of constants.
const (
	ConstNone ConstKind = iota
	ConstEllipsis
	ConstBool
	ConstInt     // Int, or Big when it does not fit
	ConstFloat   // Float
	ConstComplex // Float + Imag j
	ConstStr     // Str, in generalized UTF-8 (internal/gutf8)
	ConstBytes   // Str
	ConstTuple   // Items
	ConstFrozenset
	ConstSlice // Items[3]: start, stop and step
	ConstCode  // Code
)

// Const is a constant of a code object.
type Const struct {
	Kind  ConstKind
	Bool  bool
	Int   int64
	Big   *big.Int
	Float float64
	Imag  float64
	Str   string
	Items []Const
	Code  *Code
}

// Code is the bytecode of a module, class body or function, with what its
// code object holds (CPython's co_* attributes).
//
// When a function is called, the interpreter binds the arguments to the
// first registers in the order of CPython's co_varnames (positional-only,
// positional, keyword-only, *args, **kwargs), wraps each register whose
// kind has CO_FAST_CELL in a new cell (holding the argument for an argument
// that is a cell, else empty), and stores the cells of the closure in the
// registers of the free variables: what CPython's MAKE_CELL and
// COPY_FREE_VARS do at the start of the code. Calling a generator,
// coroutine or async generator function makes the generator object without
// running the code (CPython's RETURN_GENERATOR), but for the instruction
// that makes the iterator of a generator expression; the instructions from
// FirstTraceable on run when it is first resumed.
type Code struct {
	Name, QualName, Filename string

	Flags           int
	ArgCount        int
	PosOnlyArgCount int
	KwOnlyArgCount  int
	FirstLineNo     int

	// LocalsPlusNames names the fast locals, cells and free variables, and
	// LocalsPlusKinds says which each is (CO_FAST_* of internal/vm).
	LocalsPlusNames []string
	LocalsPlusKinds []byte

	// NRegs is the number of temporary registers after the localsplus.
	NRegs int

	Consts []Const
	Names  []string
	Instrs []Instr
	// Positions has one position for each instruction, and after them one for
	// each store that an instruction does itself (Instr.StoresVariable), in
	// the order of the instructions: that of the variable.
	Positions []Position
	Handlers  []Handler
}
