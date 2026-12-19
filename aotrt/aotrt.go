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
//     interpreter's call of a builtin (Pending, HandlePending);
//   - stops at a loop's back edge when Breaker holds, and after a call
//     when Monitoring holds;
//   - writes its bound locals and pops its frame (Pop) at its return.
package aotrt

import "github.com/i2y/orochi/internal/vm"

// Thread is the thread state that runs the code.
type Thread = vm.ThreadState

// Frame is the frame of a compiled function: the interpreter's frame.
type Frame = vm.AOTFrame

// Value is a Python object reference. The zero Value is no object (NULL):
// the result of a function that raised.
type Value = vm.Value

// Function is a Python function object.
type Function = vm.PyFunctionObject

// Func is a compiled function: the key of its code object and its entry.
type Func = vm.AOTFunc

// Arg is the representation that a parameter needs.
type Arg = vm.AOTArg

// The representations of parameters, from their annotations.
const (
	ArgInt   = vm.AOTArgInt   // int: an int that fits in an int64, not a bool or an int subclass
	ArgFloat = vm.AOTArgFloat // float: an exact float
	ArgBool  = vm.AOTArgBool  // bool: True or False
)

// Math names a function of the math module that compiled code computes.
type Math = vm.AOTMath

// The functions of the math module that compiled code computes.
const (
	MathSqrt = vm.AOTMathSqrt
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

// SetPC writes the index of the instruction that f runs, before a call.
func SetPC(f *Frame, pc int) { vm.AOTSetPC(f, pc) }

// CanCall reports whether compiled code may call compiled code now.
func CanCall(ts *Thread) bool { return vm.AOTCanCall(ts) }

// Monitoring reports whether monitoring is on, which a callee can turn on.
func Monitoring(ts *Thread) bool { return vm.AOTMonitoring(ts) }

// Breaker reports whether a loop's back edge is to stop.
func Breaker(ts *Thread) bool { return vm.AOTBreaker(ts) }

// Pending reports whether the check after a call of a builtin function has
// work to do, which HandlePending does.
func Pending(ts *Thread) bool { return vm.AOTPending(ts) }

// HandlePending does the work of the check after the call at pc of a
// builtin function, whose result is written. It reports false when it
// raised.
func HandlePending(ts *Thread, f *Frame, pc int) bool { return vm.AOTHandlePending(ts, f, pc) }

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
func Int(v int64) Value { return vm.MakeInt(v) }

// Float returns the float v.
func Float(v float64) Value { return vm.MakeFloat(v) }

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
