package aotrt

import (
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/vm"
)

// Framed code and its generic operations.
//
// Framed code (the body of a function that pushes its frame, and loops)
// holds registers in Go variables and performs an instruction that it has no
// typed code for with a function below, which does what the interpreter does
// for the instruction, inline cache included. Such an operation can run any
// Python code, which can look at the frame.
//
// Before a generic operation the code has written to the frame:
//
//   - every bound local whose register differs from the variable;
//   - the live temporaries: those that the code after the instruction or a
//     handler of the instruction reads, the iterator of each enclosing loop
//     among them, with the fields of the iterators that it holds in
//     variables;
//   - the operands of the instruction, for the operations that take them from
//     the frame's registers (they have no parameters for them);
//   - the index of the instruction: SetPC(f, pc).
//
// The operations that take operands as parameters do not read their
// registers, and those that return a result do not write it to its register,
// unless their comment says so.
//
// When an operation reports an error (NULL, false, -1, raised), an exception
// is set, and the frame unwinds in the interpreter: a body returns
// ContinueError(ts, f, pc), a loop returns LoopRaised.
//
// After one that succeeded, GoOn tells whether the code may go on with the
// values that it holds. Where it is false, the code writes the results of the
// instruction to their registers and leaves at the next instruction, a body
// with Continue, a loop by returning its index. It does not write the
// locals again: the frame has them, with what other code wrote to them. The
// iterators whose fields it holds, the closures that it checked and Room are
// read again after an operation that can have run Python code.
//
// The operations whose comment says that they run no Python code need none
// of this.

// GoOn reports whether framed code may go on after an operation that can
// have run Python code: neither monitoring nor a step budget is on, and
// nobody wrote a local of f through the f_locals of a frame object.
func GoOn(ts *Thread, f *Frame) bool { return vm.AOTGoOn(ts, f) }

// Exec performs the instruction at pc of f on the frame's registers, reading
// its operands there and writing its results there, as the interpreter does,
// and reports whether it did not raise. It is the generic form of every
// instruction that goes on at pc+1 and neither leaves the frame nor handles
// exceptions: all but the jumps (a JumpIf is Truth and a branch), ForIter
// (IterNext), Return, Yield, Send, Raise, Reraise, CleanupThrow,
// EndAsyncFor, PushExcInfo, PopExcept, CheckExcMatch, CheckEgMatch and
// WithExceptStart, before which code leaves. The functions below are faster,
// for the instructions that are common.
func Exec(ts *Thread, f *Frame, pc int) bool { return vm.AOTExec(ts, f, pc) }

// Op is an operation of the bytecode, for BinaryOp and UnaryOp.
type Op = bytecode.Op

// The binary operations of BinaryOp and QuickBinary, and the unary ones of
// UnaryOp.
const (
	OpAdd                   = bytecode.OpAdd
	OpSubtract              = bytecode.OpSubtract
	OpMultiply              = bytecode.OpMultiply
	OpTrueDivide            = bytecode.OpTrueDivide
	OpFloorDivide           = bytecode.OpFloorDivide
	OpRemainder             = bytecode.OpRemainder
	OpPower                 = bytecode.OpPower
	OpLshift                = bytecode.OpLshift
	OpRshift                = bytecode.OpRshift
	OpAnd                   = bytecode.OpAnd
	OpOr                    = bytecode.OpOr
	OpXor                   = bytecode.OpXor
	OpMatrixMultiply        = bytecode.OpMatrixMultiply
	OpInplaceAdd            = bytecode.OpInplaceAdd
	OpInplaceSubtract       = bytecode.OpInplaceSubtract
	OpInplaceMultiply       = bytecode.OpInplaceMultiply
	OpInplaceTrueDivide     = bytecode.OpInplaceTrueDivide
	OpInplaceFloorDivide    = bytecode.OpInplaceFloorDivide
	OpInplaceRemainder      = bytecode.OpInplaceRemainder
	OpInplacePower          = bytecode.OpInplacePower
	OpInplaceLshift         = bytecode.OpInplaceLshift
	OpInplaceRshift         = bytecode.OpInplaceRshift
	OpInplaceAnd            = bytecode.OpInplaceAnd
	OpInplaceOr             = bytecode.OpInplaceOr
	OpInplaceXor            = bytecode.OpInplaceXor
	OpInplaceMatrixMultiply = bytecode.OpInplaceMatrixMultiply

	OpNegative = bytecode.OpNegative
	OpPositive = bytecode.OpPositive
	OpInvert   = bytecode.OpInvert
)

// The comparisons, for EnterOperator, OperatorResult and Rec.Operator only.
const (
	OpLt = bytecode.OpLt
	OpLe = bytecode.OpLe
	OpEq = bytecode.OpEq
	OpNe = bytecode.OpNe
	OpGt = bytecode.OpGt
	OpGe = bytecode.OpGe
)

// Operators.

// BinaryOp is a op b (Add to InplaceMatrixMultiply).
func BinaryOp(ts *Thread, f *Frame, pc int, op Op, a, b Value) Value {
	return vm.AOTBinaryOp(ts, f, pc, op, a, b)
}

// UnaryOp is op v (Negative, Positive, Invert).
func UnaryOp(ts *Thread, f *Frame, pc int, op Op, v Value) Value {
	return vm.AOTUnaryOp(ts, f, pc, op, v)
}

// Compare is the comparison op (CmpLt, ...) of a and b (Lt to Ge), whose
// result can be any object.
func Compare(ts *Thread, f *Frame, pc, op int, a, b Value) Value {
	return vm.AOTCompare(ts, f, pc, op, a, b)
}

// Is reports whether a and b are the same object (Is, IsNot, JumpIfNone). It
// runs no Python code.
func Is(a, b Value) bool { return vm.Is(a, b) }

// Contains is item in container (In, NotIn): 1, 0, or -1 when it raised.
func Contains(ts *Thread, f *Frame, pc int, item, container Value) int {
	return vm.AOTContains(ts, f, pc, item, container)
}

// Truth is bool(v) (ToBool, Not, JumpIfTrue, JumpIfFalse): 1, 0, or -1 when
// it raised.
func Truth(ts *Thread, f *Frame, pc int, v Value) int { return vm.AOTTruth(ts, f, pc, v) }

// Items.

// GetItem is obj[key].
func GetItem(ts *Thread, f *Frame, pc int, obj, key Value) Value {
	return vm.AOTGetItem(ts, f, pc, obj, key)
}

// StoreItem is obj[key] = v.
func StoreItem(ts *Thread, f *Frame, pc int, obj, key, v Value) bool {
	return vm.AOTStoreItem(ts, f, pc, obj, key, v)
}

// DeleteItem is del obj[key].
func DeleteItem(ts *Thread, f *Frame, pc int, obj, key Value) bool {
	return vm.AOTDeleteItem(ts, f, pc, obj, key)
}

// GetSlice is obj[start:stop] (BinarySlice).
func GetSlice(ts *Thread, f *Frame, pc int, obj, start, stop Value) Value {
	return vm.AOTGetSlice(ts, f, pc, obj, start, stop)
}

// StoreSlice is obj[start:stop] = v.
func StoreSlice(ts *Thread, f *Frame, pc int, obj, start, stop, v Value) bool {
	return vm.AOTStoreSlice(ts, f, pc, obj, start, stop, v)
}

// Attributes. The name is the one of the instruction at pc.

// LoadAttr is obj.name (LoadAttr).
func LoadAttr(ts *Thread, f *Frame, pc int, obj Value) Value { return vm.AOTLoadAttr(ts, f, pc, obj) }

// LoadMethod is obj.name for a call (LoadMethod): the method and the object
// to pass before the arguments, or the attribute and NULL. meth is NULL when
// it raised.
func LoadMethod(ts *Thread, f *Frame, pc int, obj Value) (meth, self Value) {
	return vm.AOTLoadMethod(ts, f, pc, obj)
}

// StoreAttr is obj.name = v.
func StoreAttr(ts *Thread, f *Frame, pc int, obj, v Value) bool {
	return vm.AOTStoreAttr(ts, f, pc, obj, v)
}

// DeleteAttr is del obj.name.
func DeleteAttr(ts *Thread, f *Frame, pc int, obj Value) bool {
	return vm.AOTDeleteAttr(ts, f, pc, obj)
}

// Names. The name is the one of the instruction at pc.

// GetGlobal is the LoadGlobal at pc, NameError and lazy imports included.
// (LoadGlobal, without the name's error, runs no Python code.)
func GetGlobal(ts *Thread, f *Frame, pc int) Value { return vm.AOTGetGlobal(ts, f, pc) }

// StoreGlobal is the StoreGlobal at pc of v.
func StoreGlobal(ts *Thread, f *Frame, pc int, v Value) bool {
	return vm.AOTStoreGlobal(ts, f, pc, v)
}

// LoadName is the LoadName at pc: a name in the code of a module or of a
// class body.
func LoadName(ts *Thread, f *Frame, pc int) Value { return vm.AOTLoadName(ts, f, pc) }

// StoreName is the StoreName at pc of v.
func StoreName(ts *Thread, f *Frame, pc int, v Value) bool { return vm.AOTStoreName(ts, f, pc, v) }

// NameRef is the place, in the dict of the globals or of the module's locals,
// of the value of the name of the LoadName, StoreName, LoadGlobal or
// StoreGlobal at pc, or nil when code cannot use one: the name has no value
// there yet, or it is a builtin, or pc is a store and a closure depends on what
// the name holds. The code reads the variable through it, and where pc is a
// store it also writes it. So a loop of a module can hold its variables in Go
// variables, as it holds the locals of a function, and write them where it
// writes the frame.
//
// It is good until Python code can have run, a new name can have come into
// the dict (StoreName, StoreGlobal), or a closure was checked (CheckFrame,
// which can move the dict's table): the code asks for it after the check, and
// again after a generic operation. What an ImportName gave is stored with
// StoreName, because it can be a lazy import. It runs no Python code.
func NameRef(ts *Thread, f *Frame, pc int) *Value { return vm.AOTNameRef(ts, f, pc) }

// CellValue is the contents of the cell in register reg of f (LoadDeref), or
// NULL when it is empty: the code then leaves before the instruction. Other
// code can write a cell whenever Python code runs: a variable that has one
// is read again after a generic operation, or always. It runs no Python code.
func CellValue(f *Frame, reg int) Value { return vm.AOTCellValue(f, reg) }

// SetCell sets the contents of the cell in register reg of f (StoreDeref).
// It runs no Python code.
func SetCell(f *Frame, reg int, v Value) { vm.AOTSetCell(f, reg, v) }

// Const is item i of co_consts of the code of f. It runs no Python code.
func Const(f *Frame, i int) Value { return vm.AOTLoadConst(f, i) }

// Calls. The callable, the self slot (NULL when the call has none) and the
// arguments are in the registers of the call. The result is returned and is
// also in register A of the instruction. The pending work of the end of a
// call of a builtin is done.

// Call is the Call at pc. A Python function runs in the interpreter or in
// its compiled code, whatever fits the arguments.
func Call(ts *Thread, f *Frame, pc int) Value { return vm.AOTCall(ts, f, pc) }

// CallKw is the CallKw at pc.
func CallKw(ts *Thread, f *Frame, pc int) Value { return vm.AOTCallKw(ts, f, pc) }

// CallEx is the CallEx at pc.
func CallEx(ts *Thread, f *Frame, pc int) Value { return vm.AOTCallEx(ts, f, pc) }

// Iteration.

// GetIter is iter(v).
func GetIter(ts *Thread, f *Frame, pc int, v Value) Value { return vm.AOTGetIter(ts, f, pc, v) }

// IterNext is the step of the ForIter at pc of the iterator it: the next
// item; NULL and false when the iterator is exhausted; NULL and true when it
// raised.
func IterNext(ts *Thread, f *Frame, pc int, it Value) (v Value, raised bool) {
	return vm.AOTIterNext(ts, f, pc, it)
}

// Containers and strings. BuildList and BuildTuple are in aotrt.go: they run
// no Python code.

// BuildSet is the new set of items. The items of BuildSet, BuildMap and
// BuildString may be parts of an array of the caller's.
func BuildSet(ts *Thread, f *Frame, pc int, items ...Value) Value {
	return vm.AOTBuildSet(ts, f, pc, items...)
}

// BuildMap is the new dict of items: a key, its value, the next key and so
// on.
func BuildMap(ts *Thread, f *Frame, pc int, items ...Value) Value {
	return vm.AOTBuildMap(ts, f, pc, items...)
}

// BuildString is the concatenation of items, which are strs. It runs no
// Python code, but can raise MemoryError.
func BuildString(ts *Thread, f *Frame, pc int, items ...Value) Value {
	return vm.AOTBuildString(ts, f, pc, items...)
}

// BuildSlice is slice(start, stop, step), step None for a slice of two. It
// runs no Python code and does not raise.
func BuildSlice(start, stop, step Value) Value { return vm.AOTBuildSlice(start, stop, step) }

// ListAppend appends v to list, a list that a comprehension or a display
// builds (ListAppend). It runs no Python code. It reports whether it did it:
// where the memory limit does not allow it, nothing is done, and the code
// leaves before the instruction.
func ListAppend(ts *Thread, list, v Value) bool { return vm.AOTListAppend(ts, list, v) }

// SetAdd adds v to set (SetAdd).
func SetAdd(ts *Thread, f *Frame, pc int, set, v Value) bool {
	return vm.AOTSetAdd(ts, f, pc, set, v)
}

// MapAdd is dict[key] = v of a comprehension (MapAdd).
func MapAdd(ts *Thread, f *Frame, pc int, dict, key, v Value) bool {
	return vm.AOTMapAdd(ts, f, pc, dict, key, v)
}

// FormatSimple is format(v) of an f-string (FormatSimple).
func FormatSimple(ts *Thread, f *Frame, pc int, v Value) Value {
	return vm.AOTFormatSimple(ts, f, pc, v)
}

// FormatWithSpec is format(v, spec) of an f-string (FormatWithSpec).
func FormatWithSpec(ts *Thread, f *Frame, pc int, v, spec Value) Value {
	return vm.AOTFormatWithSpec(ts, f, pc, v, spec)
}

// Unpack is the UnpackSequence at pc of v: it writes the items to the
// registers A to A+C-1 of the instruction, where the code reads them
// (Local).
func Unpack(ts *Thread, f *Frame, pc int, v Value) bool { return vm.AOTUnpack(ts, f, pc, v) }

// A hand-written framed function. The code of
//
//	def scale(p, n: int):
//	    return p * (n + 1)
//
// is
//
//	0 Nop
//	1 LoadConst r3 = 1
//	2 Add r3 = r1 + r3
//	3 Multiply r2 = r0 * r3
//	4 Return r2
//
// and its Go, with Func.Args {ArgAny, ArgInt}:
//
//	func aotEntry_scale(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
//		n, _ := aotrt.AsInt(args[1])
//		return aotBody_scale(ts, fn, args[0], n)
//	}
//
//	func aotBody_scale(ts *aotrt.Thread, fn *aotrt.Function, p aotrt.Value, n int64) (r aotrt.Value) {
//		var m int64
//		var ok bool
//		f := aotrt.Push(ts, fn)
//		aotrt.SetValue(f, 0, p)
//		aotrt.SetInt(f, 1, n)
//		if aotrt.Breaker(ts) {
//			switch aotrt.DoPending(ts, f, 0, 2) {
//			case aotrt.PendingRaised:
//				return aotrt.ContinueError(ts, f, 0)
//			case aotrt.PendingLocals, aotrt.PendingBreaker:
//				return aotrt.Continue(ts, f, 1)
//			}
//		}
//		m, ok = aotrt.AddInt(n, 1)
//		if !ok {
//			return aotrt.Continue(ts, f, 1)
//		}
//		r, ok = aotrt.QuickBinary(aotrt.OpMultiply, p, aotrt.Int(m))
//		if !ok {
//			aotrt.SetPC(f, 3) // the frame has the locals, and no temporary lives on
//			r = aotrt.BinaryOp(ts, f, 3, aotrt.OpMultiply, p, aotrt.Int(m))
//			if r.IsNULL() {
//				return aotrt.ContinueError(ts, f, 3)
//			}
//			if !aotrt.GoOn(ts, f) {
//				aotrt.SetValue(f, 2, r)
//				return aotrt.Continue(ts, f, 4)
//			}
//		}
//		aotrt.Pop(ts, f, 4)
//		return r
//	}
