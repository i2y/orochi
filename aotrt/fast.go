package aotrt

import "github.com/i2y/orochi/internal/vm"

// Frameless functions.
//
// A frameless function is the Go form of a Python function whose normal
// path runs no Python code and raises nothing:
//
//	func aotFast_X(ts *aotrt.Thread, room int, a0 int64, a1 float64) (r float64, st aotrt.Status)
//
// It takes its arguments and returns its result in Go types, pushes no
// frame, counts nothing and writes no register. The rules:
//
//   - Who enters it from code with a frame has checked the closure of the
//     function (Check, CheckFrame): the names that it and the functions it
//     calls read. What Check found stays true until Python code runs.
//   - room is the number of Python calls that may be running inside its own.
//     Code with a frame reads Room(ts), makes the call when that is more
//     than 0, and passes one less. (It reads it again after an operation
//     that can have run Python code: sys.setrecursionlimit.)
//   - Before each call of a frameless function it tests MayCall(ts, room),
//     and passes room-1; at each back edge of a loop it tests Breaker(ts).
//     There is no test at its entry: a function without calls and loops
//     tests nothing.
//   - Where the interpreter has to go on (a test above fails, an int
//     overflows, a value has another type, an operation would raise), the
//     function stops: it appends the record of its state before the
//     instruction (Before, then the registers) and returns Deopt. All that
//     the function did before that instruction has happened (it may have
//     stored into a list), and nothing of the instruction has.
//   - After a call of a frameless function that returned Deopt, the caller
//     appends its own record (AtCall), and returns Deopt.
//   - The code with a frame that gets Deopt calls Materialize.
//
// The registers of a record are those that the instruction and the rest of
// the function read: the bound locals and the live temporaries, boxed.
// Registers that are not set are NULL: an unbound local, the self slot of a
// call. The register of a cell variable gets the variable's value, for which
// Materialize makes the cell. Registers of free variables need not be set:
// Materialize takes the cells of the function. Setting a register that
// nothing reads is harmless.

// Status is the second result of a frameless function.
type Status = vm.AOTStatus

// The statuses of frameless functions.
const (
	// Returned: the first result is the function's result.
	Returned = vm.AOTReturned
	// Deopt: the function stopped, and its record is in the thread's
	// buffer. The first result means nothing.
	Deopt = vm.AOTDeopt
)

// Room is the room (see above) of code with a frame: the number of Python
// calls that may be running inside its frame, 0 when the next call is the
// interpreter's to make, and to raise RecursionError.
func Room(ts *Thread) int { return vm.AOTRoom(ts) }

// MayCall reports whether frameless code with the given room may call a
// frameless function now: the room is not 0 and the eval breaker is not set.
// Where it is false, the code stops before the CALL. room is what Room
// returned, or less, and not negative.
func MayCall(ts *Thread, room int) bool { return vm.AOTMayCall(ts, room) }

// Rec is the record that Before or AtCall appended last. Its methods write
// registers; a register is written at most once. Nothing else of this package
// is called between Before or AtCall and the last of them.
type Rec = vm.AOTRec

// The methods of Rec:
//
//	Int(reg int, v int64)
//	Float(reg int, v float64)
//	Bool(reg int, v bool)
//	None(reg int)
//	Value(reg int, v Value)
//	Range(ts *Thread, reg int, start, stop, step int64) // range(start, stop, step), step not 0
//	RangeIter(reg int, start, step, length int64)    // a new iterator: RangeIter
//	ListIter(reg int, seq Value, index int64)        // ListIter
//	TupleIter(reg int, seq Value, index int64)       // TupleIter
//	StrIter(reg int, seq Value, index int64)         // StrIter
//	Slice(reg int, start, stop, step int64)          // slice(start, stop, step)
//	Cell(reg int, c *Cell)                           // the cell of the variable of the register
//	Of(fn *Function) *Rec                            // the function object that runs, which no name of the closure holds
//
// and, for a record of AtCall whose callee is the __init__ of the new object
// obj, called by the CALL of its class:
//
//	Init(obj Value)

// Before appends the record of a call of fn that stops before the
// instruction pc: the interpreter goes on there.
func Before(ts *Thread, fn *Func, pc int) *Rec { return vm.AOTBefore(ts, fn, pc) }

// AtCall appends the record of a call of fn whose callee, called at the CALL
// at pc, returned Deopt: the result of the callee goes to register A of the
// CALL and the interpreter goes on at pc+1, or it unwinds from pc when the
// callee raises. The registers are those that pc+1 and the handlers of pc
// read.
func AtCall(ts *Thread, fn *Func, pc int) *Rec { return vm.AOTAtCall(ts, fn, pc) }

// Materialize makes the frames of the records in the buffer, the outermost
// first, on top of the current frame, runs the innermost in the interpreter
// at its pc, then each next one with the result of its callee, and returns
// the result of the outermost, or NULL with an exception set. The buffer is
// empty when it runs them.
//
// The caller is the code with a frame that called the frameless function. Its
// frame is written as before a generic operation (ops.go), with SetPC at the
// CALL: the interpreter's code can look at it. After it, GoOn says whether
// the code may go on, and the closure is to be checked again. In an Entry
// function (Func.Entry), which has no frame of its own, there is nothing to
// write.
//
// fn is the function object of the outermost record: Entry passes the one
// that it got. Code with a frame passes nil for a function that the closure
// names, and Materialize takes the one that the check found.
func Materialize(ts *Thread, fn *Function) Value { return vm.AOTMaterialize(ts, fn) }

// MaterializeInit is Materialize for code that called the __init__ of the new
// object obj at the CALL of its class: it returns obj in place of None. fn is
// the function object of __init__, or nil where the closure names it.
func MaterializeInit(ts *Thread, fn *Function, obj Value) Value {
	return vm.AOTMaterializeInit(ts, fn, obj)
}

// Resume is Materialize for a Start (or a loop) that called a frameless
// function for its own frame f, the current frame: the outermost record is that
// of f. It writes the record's registers to f, runs the calls that f made, and
// returns what the Start returns: the index of the instruction where the
// interpreter goes on in f, or LoopRaised. With it a function whose calls can
// have keywords or defaults needs no other body:
//
//	func aotStart_f(ts *aotrt.Thread, f *aotrt.Frame) (next int) {
//		a, ok := aotrt.AsInt(aotrt.Local(f, 0))
//		if !ok || !aotrt.CheckFrame(ts, f, &aotK_f) || !aotrt.MayCall(ts, aotrt.Room(ts)+1) {
//			return aotrt.LoopRefused
//		}
//		r, st := aotFast_f(ts, aotrt.Room(ts), a)
//		if st != aotrt.Returned {
//			return aotrt.Resume(ts, f)
//		}
//		aotrt.SetInt(f, 2, r)
//		return 9 // Return r2
//	}
func Resume(ts *Thread, f *Frame) (next int) { return vm.AOTResume(ts, f) }

// MakeCells makes the cells of the frame that Push has pushed for a function
// with cell or free variables, once the arguments are in their registers: a
// cell variable's register then holds a cell with what the register held, and
// that of a free variable the function's cell (CellValue, SetCell).
func MakeCells(f *Frame) { vm.AOTMakeCells(f) }

// Refused is what an Entry returns when it did nothing and the interpreter
// has to make the call: a check of its own failed (the closure, the class of
// an argument).
func Refused() Value { return vm.AOTRefused }

// FreeVar is the contents of free variable i of the function fn, or NULL
// when the cell is empty: an Entry passes the ones that the function reads
// to the frameless function.
func FreeVar(fn *Function, i int) Value { return vm.AOTFreeVar(fn, i) }

// A hand-written frameless function, and its Entry. The code of
//
//	def fib(n: int) -> int:
//	    return n if n < 2 else fib(n - 1) + fib(n - 2)
//
// is
//
//	 0 Nop
//	 1 LoadConst r1 = 2
//	 2 Lt r1 = r0 < r1
//	 3 JumpIfFalse r1, 6
//	 4 Move r1 = r0
//	 5 Jump 17
//	 6 LoadGlobal r1 = fib
//	 7 LoadNull r2
//	 8 LoadConst r3 = 1
//	 9 Subtract r3 = r0 - r3
//	10 Call r4 = r1(r3)
//	11 LoadGlobal r1 = fib
//	12 LoadNull r2
//	13 LoadConst r3 = 2
//	14 Subtract r3 = r0 - r3
//	15 Call r1 = r1(r3)
//	16 Add r1 = r4 + r1
//	17 Return r1
//
// and its Go:
//
//	var (
//		aotF_fib aotrt.Func // filled by init: its Entry refers to it
//		aotG_fib = aotrt.Global{Kind: aotrt.GlobalFunc, Path: "app.py", Name: "fib", Func: &aotF_fib}
//		aotK_fib = aotrt.Closure{Path: "app.py", Globals: []*aotrt.Global{&aotG_fib}}
//	)
//
//	func aotFast_fib(ts *aotrt.Thread, room int, n int64) (r int64, st aotrt.Status) {
//		var a, x, y int64
//		var ok bool
//		if n < 2 {
//			return n, aotrt.Returned
//		}
//		a, ok = aotrt.SubInt(n, 1)
//		if !ok {
//			goto stop6 // the load of fib runs again: nothing can tell
//		}
//		if !aotrt.MayCall(ts, room) {
//			goto stop6
//		}
//		x, st = aotFast_fib(ts, room-1, a)
//		if st != aotrt.Returned {
//			goto call10
//		}
//		a, ok = aotrt.SubInt(n, 2)
//		if !ok || !aotrt.MayCall(ts, room) {
//			goto stop11
//		}
//		y, st = aotFast_fib(ts, room-1, a)
//		if st != aotrt.Returned {
//			goto call15
//		}
//		r, ok = aotrt.AddInt(x, y)
//		if !ok {
//			goto stop16
//		}
//		return r, aotrt.Returned
//	stop6:
//		aotrt.Before(ts, &aotF_fib, 6).Int(0, n)
//		return 0, aotrt.Deopt
//	call10:
//		aotrt.AtCall(ts, &aotF_fib, 10).Int(0, n)
//		return 0, aotrt.Deopt
//	stop11:
//		{
//			rec := aotrt.Before(ts, &aotF_fib, 11)
//			rec.Int(0, n)
//			rec.Int(4, x)
//		}
//		return 0, aotrt.Deopt
//	call15:
//		{
//			rec := aotrt.AtCall(ts, &aotF_fib, 15)
//			rec.Int(0, n)
//			rec.Int(4, x)
//		}
//		return 0, aotrt.Deopt
//	stop16:
//		{
//			rec := aotrt.Before(ts, &aotF_fib, 16)
//			rec.Int(0, n)
//			rec.Int(4, x)
//			rec.Int(1, y)
//		}
//		return 0, aotrt.Deopt
//	}
//
//	func aotEntry_fib(ts *aotrt.Thread, fn *aotrt.Function, args []aotrt.Value) aotrt.Value {
//		n, _ := aotrt.AsInt(args[0]) // Func.Args: an int
//		if !aotrt.Check(ts, fn, &aotK_fib) {
//			return aotrt.Refused()
//		}
//		r, st := aotFast_fib(ts, aotrt.Room(ts)-1, n)
//		if st != aotrt.Returned {
//			return aotrt.Materialize(ts, fn)
//		}
//		return aotrt.Int(r)
//	}
//
// The interpreter calls an Entry only when there is room for the call:
// Room(ts)-1 is not negative there.
