// Package aotrt is the runtime of the Go code that orochi-compile generates
// from Python functions: the frames, guards and continuation that let that
// code run in place of orochi's interpreter with the interpreter's results,
// exceptions, tracebacks and frames.
//
// It is for generated code only. Its API follows orochi's internals and
// changes with them: there is no compatibility promise across orochi
// versions, and code generated for one version is to be built with that
// version only.
//
// A compiled function is registered (Register) with the key of the code
// object it was compiled from. A code object made after that whose key and
// hash are the function's is bound to it, and the interpreter's calls of a
// function with that code run Func.Entry when the entry guards hold: the
// arguments have the representations of Func.Args, and nothing needs the
// interpreter (pending work, monitoring, a step budget, the recursion
// limits). Otherwise the interpreter runs the call.
//
// The generated code of a function:
//
//   - pushes its frame (Push) and writes its arguments to their registers;
//   - performs an operation only when its result is the interpreter's, and
//     otherwise stops: it writes the registers that the instruction and the
//     rest of the code read, and the bound locals, and continues the frame
//     in the interpreter at that instruction (Continue), which returns the
//     function's result. A float operation whose operands are both NaN
//     stops: which NaN the result is depends on the order of the operands
//     in the machine code, which Go chooses for the interpreter's own;
//   - before a call, writes the registers and locals and the call's
//     instruction (SetPC); a call of compiled code is made when CanCall
//     holds and Callee finds the callee, and after a callee's error the
//     frame unwinds from the call (ContinueError);
//   - computes a builtin function only where the interpreter's call would
//     be its cache hit (Sqrt), and after it does the check that ends the
//     interpreter's call of a builtin (Pending); at the first run of the
//     call, whose cache is empty, it fills the cache as the interpreter's
//     run does (MathFill, FillO, FillFastKw), where the interpreter's
//     generic call there raises no RecursionError (FillRoom), and then
//     computes the call as at the hit;
//   - does the interpreter's pending work where the interpreter does it,
//     at its entry and its back edges (Breaker) and after the call of a
//     builtin (Pending), with its registers written (DoPending), and goes
//     on unless the work wrote a local or turned monitoring or a step
//     budget on; after a call of compiled code, it stops when NoEntry
//     holds;
//   - writes its bound locals and pops its frame (Pop) at its return.
package aotrt

import (
	"math"
	"math/bits"

	"github.com/i2y/orochi/internal/vm"
)

// Thread is the thread state that runs the code.
type Thread = vm.ThreadState

// Frame is the frame of a compiled function: the interpreter's frame.
type Frame = vm.AOTFrame

// Value is a Python object reference. The zero Value is no object (NULL):
// the result of a function that raised.
type Value = vm.Value

// Function is a Python function object.
type Function = vm.PyFunctionObject

// Func is what is compiled of a code object: its key, and its entry
// (Func.Entry, for calls with positional arguments), its loops (Func.Loops)
// or both. The code object of a module has the qualified name <module>.
type Func = vm.AOTFunc

// Arg is the representation that a parameter needs.
type Arg = vm.AOTArg

// The representations of parameters, from their annotations.
const (
	ArgInt   = vm.AOTArgInt   // int: an int that fits in an int64, not a bool or an int subclass
	ArgFloat = vm.AOTArgFloat // float: an exact float
	ArgBool  = vm.AOTArgBool  // bool: True or False
	ArgList  = vm.AOTArgList  // list[T]: an exact list, whose items are checked where they are read
	ArgTuple = vm.AOTArgTuple // tuple[T, ...]: an exact tuple, whose items are checked where they are read
	ArgAny   = vm.AOTArgAny   // any object: nothing is checked
	ArgStr   = vm.AOTArgStr   // str: an exact str
	ArgDict  = vm.AOTArgDict  // dict[K, V]: an exact dict, whose keys and values are checked where they are read
	ArgSet   = vm.AOTArgSet   // set[T]: an exact set
	ArgDeque = vm.AOTArgDeque // deque[T]: an exact collections.deque
)

// Math names a function of the math module that compiled code computes.
type Math = vm.AOTMath

// The functions of the math module that compiled code computes.
const (
	MathSqrt     = vm.AOTMathSqrt
	MathAcos     = vm.AOTMathAcos
	MathAcosh    = vm.AOTMathAcosh
	MathAsin     = vm.AOTMathAsin
	MathAsinh    = vm.AOTMathAsinh
	MathAtan     = vm.AOTMathAtan
	MathAtan2    = vm.AOTMathAtan2
	MathAtanh    = vm.AOTMathAtanh
	MathCbrt     = vm.AOTMathCbrt
	MathCeil     = vm.AOTMathCeil
	MathCopysign = vm.AOTMathCopysign
	MathCos      = vm.AOTMathCos
	MathCosh     = vm.AOTMathCosh
	MathErf      = vm.AOTMathErf
	MathErfc     = vm.AOTMathErfc
	MathExp      = vm.AOTMathExp
	MathExp2     = vm.AOTMathExp2
	MathExpm1    = vm.AOTMathExpm1
	MathFabs     = vm.AOTMathFabs
	MathFloor    = vm.AOTMathFloor
	MathFmod     = vm.AOTMathFmod
	MathIsfinite = vm.AOTMathIsfinite
	MathIsinf    = vm.AOTMathIsinf
	MathIsnan    = vm.AOTMathIsnan
	MathLog      = vm.AOTMathLog
	MathLog10    = vm.AOTMathLog10
	MathLog1p    = vm.AOTMathLog1p
	MathLog2     = vm.AOTMathLog2
	MathPow      = vm.AOTMathPow
	MathSin      = vm.AOTMathSin
	MathSinh     = vm.AOTMathSinh
	MathTan      = vm.AOTMathTan
	MathTanh     = vm.AOTMathTanh
)

// Builtin names a builtin that compiled code calls.
type Builtin = vm.AOTBuiltin

// The builtins that compiled code calls.
const (
	BuiltinAbs       = vm.AOTBuiltinAbs
	BuiltinBool      = vm.AOTBuiltinBool
	BuiltinFloat     = vm.AOTBuiltinFloat
	BuiltinInt       = vm.AOTBuiltinInt
	BuiltinMax       = vm.AOTBuiltinMax
	BuiltinMin       = vm.AOTBuiltinMin
	BuiltinRange     = vm.AOTBuiltinRange
	BuiltinLen       = vm.AOTBuiltinLen
	BuiltinOrd       = vm.AOTBuiltinOrd
	BuiltinChr       = vm.AOTBuiltinChr
	BuiltinStr       = vm.AOTBuiltinStr
	BuiltinBytes     = vm.AOTBuiltinBytes
	BuiltinBytearray = vm.AOTBuiltinByteArray
	BuiltinRepr      = vm.AOTBuiltinRepr
	BuiltinAscii     = vm.AOTBuiltinASCII
	BuiltinFormat    = vm.AOTBuiltinFormat

	BuiltinAll        = vm.AOTBuiltinAll
	BuiltinAny        = vm.AOTBuiltinAny
	BuiltinDivmod     = vm.AOTBuiltinDivmod
	BuiltinPow        = vm.AOTBuiltinPow
	BuiltinRound      = vm.AOTBuiltinRound
	BuiltinSorted     = vm.AOTBuiltinSorted
	BuiltinSum        = vm.AOTBuiltinSum
	BuiltinIsinstance = vm.AOTBuiltinIsinstance
	BuiltinId         = vm.AOTBuiltinID
	BuiltinSuper      = vm.AOTBuiltinSuper

	BuiltinDict      = vm.AOTBuiltinDict
	BuiltinEnumerate = vm.AOTBuiltinEnumerate
	BuiltinList      = vm.AOTBuiltinList
	BuiltinReversed  = vm.AOTBuiltinReversed
	BuiltinSet       = vm.AOTBuiltinSet
	BuiltinTuple     = vm.AOTBuiltinTuple
	BuiltinDeque     = vm.AOTBuiltinDeque
	BuiltinZip       = vm.AOTBuiltinZip
)

// The comparison operators of CompareFloatInt.
const (
	CmpLt = vm.Py_LT
	CmpLe = vm.Py_LE
	CmpEq = vm.Py_EQ
	CmpNe = vm.Py_NE
	CmpGt = vm.Py_GT
	CmpGe = vm.Py_GE
)

// Register registers the compiled function f, for the code objects made
// from then on. Generated code calls it from init functions.
func Register(f *Func) { vm.AOTRegister(f) }

// Push pushes the frame of a call of fn and makes it the current frame.
func Push(ts *Thread, fn *Function) *Frame { return vm.AOTPush(ts, fn) }

// Pop pops f, the current frame, at its return instruction pc.
func Pop(ts *Thread, f *Frame, pc int) { vm.AOTPop(ts, f, pc) }

// Continue runs f in the interpreter from the instruction pc and returns
// the function's result. f is popped.
func Continue(ts *Thread, f *Frame, pc int) Value { return vm.AOTContinue(ts, f, pc) }

// ContinueError unwinds f in the interpreter from the call at pc, whose
// callee raised, and returns the function's result: no object, unless a
// handler of the frame catches the exception. f is popped.
func ContinueError(ts *Thread, f *Frame, pc int) Value { return vm.AOTContinueError(ts, f, pc) }

// SetInt writes the int v to register i of f.
func SetInt(f *Frame, i int, v int64) { vm.AOTSetInt(f, i, v) }

// SetFloat writes the float v to register i of f.
func SetFloat(f *Frame, i int, v float64) { vm.AOTSetFloat(f, i, v) }

// SetBool writes the bool v to register i of f.
func SetBool(f *Frame, i int, v bool) { vm.AOTSetBool(f, i, v) }

// SetValue writes v to register i of f.
func SetValue(f *Frame, i int, v Value) { vm.AOTSetValue(f, i, v) }

// SetNull writes no object to register i of f (the self slot of a call).
func SetNull(f *Frame, i int) { vm.AOTSetValue(f, i, Value{}) }

// SetRangeIter writes to register i of f the iterator of a range whose
// next item is start, followed by length-1 more, step apart.
func SetRangeIter(f *Frame, i int, start, step, length int64) {
	vm.AOTSetRangeIter(f, i, start, step, length)
}

// SetListIter writes to register i of f the iterator of the list seq whose
// next item is at index, or the exhausted one for index -1.
func SetListIter(f *Frame, i int, seq Value, index int64) { vm.AOTSetListIter(f, i, seq, index) }

// SetTupleIter writes to register i of f the iterator of the tuple seq
// whose next item is at index, or the exhausted one for index -1.
func SetTupleIter(f *Frame, i int, seq Value, index int64) { vm.AOTSetTupleIter(f, i, seq, index) }

// SetPC writes the index of the instruction that f runs, before a call.
func SetPC(f *Frame, pc int) { vm.AOTSetPC(f, pc) }

// CanCall reports whether compiled code may call compiled code now.
func CanCall(ts *Thread) bool { return vm.AOTCanCall(ts) }

// Monitoring reports whether monitoring is on, which a callee can turn on.
func Monitoring(ts *Thread) bool { return vm.AOTMonitoring(ts) }

// Breaker reports whether the eval breaker is set, which the entry and a
// loop's back edge check.
func Breaker(ts *Thread) bool { return vm.AOTBreaker(ts) }

// NoEntry reports whether monitoring or a step budget is on, which a callee
// or pending work can turn on, and at which compiled code stops.
func NoEntry(ts *Thread) bool { return vm.AOTNoEntry(ts) }

// Pending reports whether the check after a call of a builtin function has
// work to do, which HandlePending does.
func Pending(ts *Thread) bool { return vm.AOTPending(ts) }

// The results of DoPending.
const (
	// PendingGoOn: the code goes on with the values it holds.
	PendingGoOn = vm.AOTPendingGoOn
	// PendingRaised: the work raised; the frame unwinds from the check.
	PendingRaised = vm.AOTPendingRaised
	// PendingLocals: the work wrote a local through a frame object's
	// f_locals.
	PendingLocals = vm.AOTPendingLocals
	// PendingBreaker: the work turned monitoring or a step budget on.
	PendingBreaker = vm.AOTPendingBreaker
)

// DoPending does the pending work of the check at pc (the entry, a back
// edge, or the call of a builtin function, whose result is written), with
// the frame's registers written, and reports how the code goes on; nlocals
// is the number of the function's locals, which the work can write.
func DoPending(ts *Thread, f *Frame, pc, nlocals int) int {
	return vm.AOTDoPending(ts, f, pc, nlocals)
}

// Callee returns the function v when its code is compiled to fn, and nil
// otherwise.
func Callee(v Value, fn *Func) *Function { return vm.AOTCallee(v, fn) }

// LoadGlobal returns the global or builtin of the LOAD_GLOBAL at pc of f,
// whose name is co_names[nameIndex]; ok is false when only the instruction
// can find it.
func LoadGlobal(ts *Thread, f *Frame, pc, nameIndex int) (v Value, ok bool) {
	return vm.AOTLoadGlobal(ts, f, pc, nameIndex)
}

// LoadModuleAttr returns the attribute co_names[nameIndex] of module for
// the LOAD_ATTR or LOAD_METHOD at pc of f; ok is false when only the
// instruction can find it.
func LoadModuleAttr(ts *Thread, f *Frame, pc, nameIndex int, module Value) (v Value, ok bool) {
	return vm.AOTLoadModuleAttr(ts, f, pc, nameIndex, module)
}

// IsRange reports whether v is the builtin range.
func IsRange(v Value) bool { return vm.AOTIsRange(v) }

// IsMath reports whether v is the builtin function m of the math module.
func IsMath(v Value, m Math) bool { return vm.AOTIsMath(v, m) }

// Sqrt is math.sqrt(x) for the call at pc of f of the builtin (IsMath); ok
// is false when the interpreter is to make the call: where its result
// could differ from the interpreter's cache hit of the call, or the call
// would raise.
func Sqrt(ts *Thread, f *Frame, pc int, x float64) (r float64, ok bool) {
	return vm.AOTSqrt(ts, f, pc, x)
}

// Int returns the int v.
func Int(v int64) Value { return vm.AOTInt(v) }

// Float returns the float v.
func Float(v float64) Value { return vm.AOTFloat(v) }

// Bool returns True or False.
func Bool(v bool) Value {
	if v {
		return vm.Py_True
	}
	return vm.Py_False
}

// None returns None.
func None() Value { return vm.Py_None }

// AsInt returns the int that v holds and whether it holds one that fits in
// an int64.
func AsInt(v Value) (int64, bool) { return vm.AOTAsInt(v) }

// AsFloat returns the float that v holds and whether v is a float.
func AsFloat(v Value) (float64, bool) { return vm.AOTAsFloat(v) }

// AsBool returns the bool that v is and whether v is True or False.
func AsBool(v Value) (bool, bool) { return vm.AOTAsBool(v) }

// Local returns register i of f, which a call may have changed when f has a
// frame object (HasFrameObject).
func Local(f *Frame, i int) Value { return vm.AOTLocal(f, i) }

// HasFrameObject reports whether f has a frame object, through whose
// f_locals code that ran during a call could write f's locals.
func HasFrameObject(f *Frame) bool { return vm.AOTHasFrameObject(f) }

// SetNone writes None to register i of f.
func SetNone(f *Frame, i int) { vm.AOTSetValue(f, i, vm.Py_None) }

// SetRange writes to register i of f the range of start, stop and step.
func SetRange(ts *Thread, f *Frame, i int, start, stop, step int64) {
	vm.AOTSetRange(ts, f, i, start, stop, step)
}

// RangeIterLength is the length of the iterator of the range of start, stop
// and step (step not zero); ok is false when the interpreter's iterator of
// it is not one of int64s.
func RangeIterLength(start, stop, step int64) (n int64, ok bool) {
	if step == 1 && start >= 0 {
		return max(stop-start, 0), true
	}
	return vm.AOTRangeIterLength(start, stop, step)
}

// IsBuiltin reports whether v is the builtin b.
func IsBuiltin(v Value, b Builtin) bool { return vm.AOTIsBuiltin(v, b) }

// HitO reports whether the call at pc of f of a builtin function of one
// argument (METH_O) is the interpreter's cache hit, where compiled code may
// compute it.
func HitO(ts *Thread, f *Frame, pc int) bool { return vm.AOTHitO(ts, f, pc) }

// CacheO is the cache condition of HitO alone (StopCallCache).
func CacheO(f *Frame, pc int) bool { return vm.AOTCacheO(f, pc) }

// CallRoom is the C recursion condition of HitO alone (StopCRecursion).
func CallRoom(ts *Thread) bool { return vm.AOTCallRoom(ts) }

// MathCache is the cache condition of the call at pc of the math function
// m (StopCallCache).
func MathCache(f *Frame, pc int, m Math) bool { return vm.AOTMathCache(f, pc, m) }

// MathRoom is the C recursion condition of the cache hit of a call of the
// math function m (StopCRecursion): CallRoom for a METH_O function, true
// for the others.
func MathRoom(ts *Thread, m Math) bool { return vm.AOTMathRoom(ts, m) }

// HitFastKw is HitO for min and max.
func HitFastKw(f *Frame, pc int) bool { return vm.AOTHitFastKw(f, pc) }

// FillRoom reports whether the interpreter's first run of a call of a
// builtin function, whose generic call counts the C recursion n times, one
// inside the other (2 for floor or ceil of an int, and for min and max of other
// arguments than ints, 1 for the others), raises no RecursionError now (StopCRecursion).
func FillRoom(ts *Thread, n int) bool { return vm.AOTFillRoom(ts, n) }

// MathFill fills the empty cache of the call at pc of f of the math
// function m as the interpreter's first run of the call fills it, with the
// registers of the call written (the callable, the NULL of the self slot,
// the arguments), where FillRoom holds; it reports whether MathCache holds
// now (StopCallCache).
func MathFill(ts *Thread, f *Frame, pc int, m Math) bool { return vm.AOTMathFill(ts, f, pc, m) }

// FillO is MathFill for abs: it reports whether CacheO holds now.
func FillO(ts *Thread, f *Frame, pc int) bool { return vm.AOTFillO(ts, f, pc) }

// FillFastKw is MathFill for min and max: it reports whether HitFastKw
// holds now.
func FillFastKw(ts *Thread, f *Frame, pc int) bool { return vm.AOTFillFastKw(ts, f, pc) }

// HitLen reports whether the call at pc of f of len, the builtin in
// callable, is the interpreter's cache hit, where compiled code may compute
// it (StopCallCache).
func HitLen(f *Frame, pc int, callable Value) bool { return vm.AOTHitLen(f, pc, callable) }

// FillLen is MathFill for len: it reports whether HitLen holds now.
func FillLen(ts *Thread, f *Frame, pc int) bool { return vm.AOTFillLen(ts, f, pc) }

// RefillLen refills the cache of the call at pc of f of len, the builtin in
// callable, that the frame sweep dropped, as the interpreter does: it
// reports whether HitLen holds now.
func RefillLen(ts *Thread, f *Frame, pc int, callable Value) bool {
	return vm.AOTRefillLen(ts, f, pc, callable)
}

// CompareRoom reports whether the interpreter's comparison of a bool or None
// would not raise RecursionError now.
func CompareRoom(ts *Thread) bool { return vm.AOTCompareRoom(ts) }

// CompareOpRoom is CompareRoom for a comparison of the values a and b, which are
// of any types: some are compared without a count in the recursion.
func CompareOpRoom(ts *Thread, a, b Value) bool { return vm.AOTCompareOpRoom(ts, a, b) }

// MinMaxRoom is CompareRoom for min and max of the values a and b.
func MinMaxRoom(ts *Thread, a, b Value) bool { return vm.AOTMinMaxRoom(ts, a, b) }

// CompareFloatInt compares the float x and the int i with op (CmpLt, ...)
// as the interpreter does.
func CompareFloatInt(ts *Thread, x float64, i int64, op int) bool {
	return vm.AOTCompareFloatInt(ts, x, i, op)
}

// Math1 is the math function m of one float argument for the call at pc of
// f (IsMath) with x; ok is false when the interpreter is to make the call.
func Math1(ts *Thread, f *Frame, pc int, m Math, x float64) (r float64, ok bool) {
	return vm.AOTMath1(ts, f, pc, m, x)
}

// MathLogInt is Math1 for log, log2 and log10 of an int.
func MathLogInt(ts *Thread, f *Frame, pc int, m Math, i int64) (r float64, ok bool) {
	return vm.AOTMathLogInt(ts, f, pc, m, i)
}

// Math2 is Math1 for the functions of two arguments.
func Math2(ts *Thread, f *Frame, pc int, m Math, x, y float64) (r float64, ok bool) {
	return vm.AOTMath2(ts, f, pc, m, x, y)
}

// MathTest is Math1 for isfinite, isinf and isnan.
func MathTest(ts *Thread, f *Frame, pc int, m Math, x float64) (r, ok bool) {
	return vm.AOTMathTest(ts, f, pc, m, x)
}

// MathToInt is Math1 for floor and ceil of a float.
func MathToInt(ts *Thread, f *Frame, pc int, m Math, x float64) (r int64, ok bool) {
	return vm.AOTMathToInt(ts, f, pc, m, x)
}

// MathOfInt reports whether compiled code may compute floor or ceil of an
// int, which is the int.
func MathOfInt(ts *Thread, f *Frame, pc int, m Math) bool { return vm.AOTMathOfInt(ts, f, pc, m) }

// FloatFloorDiv is x // y of two floats; ok is false for a zero y.
func FloatFloorDiv(x, y float64) (r float64, ok bool) { return vm.AOTFloatFloorDiv(x, y) }

// FloatRem is x % y of two floats; ok is false for a zero y.
func FloatRem(x, y float64) (r float64, ok bool) { return vm.AOTFloatRem(x, y) }

// FloatPow is x ** y of two floats; ok is false where the interpreter
// raises or returns a complex.
func FloatPow(x, y float64) (r float64, ok bool) { return vm.AOTFloatPow(x, y) }

// FloatToInt is int(x) of a float; ok is false where the interpreter
// raises or makes an int past int64.
func FloatToInt(x float64) (r int64, ok bool) { return vm.AOTFloatToInt(x) }

// The int operations of compiled code: the result and whether it is the
// interpreter's, an int that fits in an int64.

// AddInt is a + b.
func AddInt(a, b int64) (int64, bool) {
	s := a + b
	return s, (a^s)&(b^s) >= 0
}

// SubInt is a - b.
func SubInt(a, b int64) (int64, bool) {
	d := a - b
	return d, (a^b)&(a^d) >= 0
}

// MulInt is a * b.
func MulInt(a, b int64) (int64, bool) {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	return int64(lo), int64(hi)-a>>63&b-b>>63&a == int64(lo)>>63
}

// MulPositive is a * b of two that are not negative.
func MulPositive(a, b int64) (int64, bool) {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	return int64(lo), hi|lo>>63 == 0
}

// FloorDivInt is a // b, b not zero (long_div): ok is false for the most
// negative int64 // -1.
func FloorDivInt(a, b int64) (int64, bool) {
	if a == math.MinInt64 && b == -1 {
		return 0, false
	}
	q := a / b
	if r := a - q*b; r != 0 && (r < 0) != (b < 0) {
		q--
	}
	return q, true
}

// ModInt is a % b, b not zero (long_mod): the remainder has the sign of b.
func ModInt(a, b int64) int64 {
	r := a % b
	if r != 0 && (r < 0) != (b < 0) {
		r += b
	}
	return r
}

// ModPositive is a % b, b positive.
func ModPositive(a, b int64) int64 {
	r := a % b
	return r + b&(r>>63)
}

// PowInt is a ** b, b not negative.
func PowInt(a, b int64) (int64, bool) { return vm.AOTPowInt(a, b) }

// LshiftInt is a << b, b not negative (long_lshift's int64 path).
func LshiftInt(a, b int64) (int64, bool) {
	if a == 0 {
		return 0, true
	}
	if b < 63 {
		if z := a << b; z>>b == a {
			return z, true
		}
	}
	return 0, false
}

// RshiftInt is a >> b, b not negative.
func RshiftInt(a, b int64) int64 { return a >> uint64(b) }

// NegInt is -a.
func NegInt(a int64) (int64, bool) { return -a, a != math.MinInt64 }

// AbsInt is abs(a).
func AbsInt(a int64) (int64, bool) {
	if a < 0 {
		return -a, a != math.MinInt64
	}
	return a, true
}

// Exact53 reports whether the int a converts to float64 exactly and is at
// most 2**53 in magnitude, where a / b of two ints is the quotient of their
// doubles.
func Exact53(a int64) bool { return a >= -1<<53 && a <= 1<<53 }

// Small48 reports whether the int a has at most 48 bits, where the
// interpreter compares it with a float by its double.
func Small48(a int64) bool { return a > -1<<48 && a < 1<<48 }

// Finite reports whether x is neither an infinity nor a NaN.
func Finite(x float64) bool { return x-x == 0 }

// BoolInt is the int of a bool: 1 or 0.
func BoolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// BoolFloat is the float of a bool: 1.0 or 0.0.
func BoolFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// IsNone reports whether v is None.
func IsNone(v Value) bool { return vm.Is(v, vm.Py_None) }

// The lists and tuples of compiled code: exact ones, whose items it checks
// where it reads them.

// AsList returns v and whether v is an exact list.
func AsList(v Value) (Value, bool) { return vm.AOTAsList(v) }

// AsTuple returns v and whether v is an exact tuple.
func AsTuple(v Value) (Value, bool) { return vm.AOTAsTuple(v) }

// ListLen is the length of the list v.
func ListLen(v Value) int64 { return vm.AOTListLen(v) }

// TupleLen is the length of the tuple v.
func TupleLen(v Value) int64 { return vm.AOTTupleLen(v) }

// ListItem is v[i] of the list v (a negative i counts from the end); ok is
// false when i is out of range.
func ListItem(v Value, i int64) (x Value, ok bool) { return vm.AOTListItem(v, i) }

// TupleItem is v[i] of the tuple v; ok is false when i is out of range.
func TupleItem(v Value, i int64) (x Value, ok bool) { return vm.AOTTupleItem(v, i) }

// ListSetItem is v[i] = x of the list v; ok is false, and nothing is
// stored, when i is out of range.
func ListSetItem(v Value, i int64, x Value) bool { return vm.AOTListSetItem(v, i, x) }

// ListItems and TupleItems are the items of the list or the tuple v, until the
// next operation that can change a list.
func ListItems(v Value) []Value  { return vm.AOTListItems(v) }
func TupleItems(v Value) []Value { return vm.AOTTupleItems(v) }

// Index is where the item i of n items is: a negative i counts from the end. It is
// not from 0 to n when i is out of range.
func Index(i int64, n int) int64 { return i + int64(n)&(i>>63) }

// ListAt is item i of the list v, which has more than i items.
func ListAt(v Value, i int) Value { return vm.AOTListAt(v, i) }

// TupleAt is item i of the tuple v, which has more than i items.
func TupleAt(v Value, i int) Value { return vm.AOTTupleAt(v, i) }

// ListNext is the next item of the iterator of the list v at index (-1
// when it is exhausted); ok is false when the iterator ends.
func ListNext(v Value, index int64) (x Value, ok bool) { return vm.AOTListNext(v, index) }

// TupleNext is ListNext for the iterator of the tuple v.
func TupleNext(v Value, index int64) (x Value, ok bool) { return vm.AOTTupleNext(v, index) }

// BuildList returns the new list of items.
func BuildList(items ...Value) Value { return vm.AOTBuildList(items...) }

// BuildTuple returns the new tuple of items.
func BuildTuple(items ...Value) Value { return vm.AOTBuildTuple(items...) }
