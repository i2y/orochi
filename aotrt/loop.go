package aotrt

import "github.com/i2y/orochi/internal/vm"

// Loops.
//
// The interpreter enters the Go code of a loop at a JUMP_BACKWARD to the
// loop's header, in the frame that runs the code object, which can be of any
// kind: a function that is not compiled otherwise, a generator, a module, a
// class body. The code is framed code (ops.go):
//
//	func aotLoop_X_12(ts *aotrt.Thread, f *aotrt.Frame) (next int)
//
//   - At its entry the frame's registers are the interpreter's at the header
//     (pc = Header), and the pending work of the back edge is done. The code
//     reads the registers that it needs (Local) and tests that they are of
//     the kinds that it was made for. Where a test fails it returns
//     LoopRefused with nothing done, and the interpreter goes on.
//   - The iterators of the loop are objects in registers, which other code
//     can hold too. The code may take their fields into variables
//     (RangeIterFields, ListIterFields, TupleIterFields), writes them back
//     into the same object wherever it writes the frame, and takes them
//     again after an operation that can have run Python code.
//   - Where it leaves, at the loop's end, at a `break`, or before an
//     instruction that it has no code for or whose operands it was not made
//     for, it writes the frame (the locals and the live temporaries) and
//     returns the index of the instruction where the interpreter goes on. A
//     `return` in the loop is one of these: it returns the index of the
//     Return.
//   - Where an instruction raised, the frame is written (it was, before the
//     operation), SetPC names the instruction, and the code returns
//     LoopRaised: the interpreter adds the traceback and unwinds the frame,
//     and a handler in it runs in the interpreter, which enters the loop
//     again at the next back edge.
//   - At its back edges it tests Breaker, and does the pending work in place
//     with DoPending, whose results it treats as compiled functions do, with
//     LoopRaised for PendingRaised and the return of the header, for
//     PendingLocals and PendingBreaker.
//   - It may call frameless functions, as other framed code does.
//
// While the code runs, f is the current frame. It does not pop it.

// Func.Start is the same for the whole of a function: the interpreter calls it
// when a frame of the code object starts, whatever the call bound (keywords,
// defaults, *args, free variables), with the arguments in their registers and
// the pending work of the start done, unless Entry took the call. Header is
// then the first instruction. The code of a module or a class body can have
// one as well. A generator has none.

// Loop is a compiled loop of a code object: Func.Loops lists those of Func.
type Loop = vm.AOTLoop

// The fields of Loop:
//
//	Header int    // the index of the first instruction of the loop, the target of its back edges
//	Back   []int  // the indexes of the JUMP_BACKWARDs to Header at which the interpreter enters
//	Enter  func(ts *Thread, f *Frame) (next int)

// The results of Loop.Enter that are not the index of an instruction.
const (
	LoopRefused = vm.AOTLoopRefused // nothing was done
	LoopRaised  = vm.AOTLoopRaised  // the instruction of SetPC raised
)

// Raised is what a loop returns where the instruction pc raised.
func Raised(f *Frame, pc int) int {
	SetPC(f, pc)
	return LoopRaised
}

// IsModuleFrame reports whether the names that the code of f loads and stores
// are those of its globals, as in the code of a module that is imported or run
// as a script.
func IsModuleFrame(f *Frame) bool { return vm.AOTIsModuleFrame(f) }

// IsGlobals reports whether v is the dict of the globals of f, a view or an
// iterator of it, or the module.
func IsGlobals(f *Frame, v Value) bool { return vm.AOTIsGlobals(f, v) }

// RangeIterIs reports whether the next item and the number of items left of
// the iterator v of a range are still those that the code holds.
func RangeIterIs(v Value, start, length int64) bool {
	x, _, n, _ := vm.AOTRangeIterFields(v)
	return x == start && n == length
}

// ListIterIs, TupleIterIs and StrIterIs report whether the index of the next
// item of the iterator v is still the one that the code holds.
func ListIterIs(v Value, index int64) bool {
	_, i, ok := vm.AOTListIterFields(v)
	return ok && i == index
}

// TupleIterIs is ListIterIs for the iterator of a tuple.
func TupleIterIs(v Value, index int64) bool {
	_, i, ok := vm.AOTTupleIterFields(v)
	return ok && i == index
}

// StrIterIs is ListIterIs for the iterator of a str.
func StrIterIs(v Value, index int64) bool {
	_, i, ok := vm.AOTStrIterFields(v)
	return ok && i == index
}

// BytesIterIs is ListIterIs for the iterator of a bytes or a bytearray.
func BytesIterIs(v Value, index int64) bool {
	_, i, ok := vm.AOTBytesIterFields(v)
	return ok && i == index
}

// A hand-written loop. The code of
//
//	total = 0
//	for i in range(n):
//	    total += step(i)
//
// in a function where total is register 1, i 2 and n 0, and step a frameless
// function, is
//
//	 7 GetIter r3 = iter(r3)
//	 8 ForIter r5 = next(r3), else 17
//	 9 Move r2 = r5
//	10 Move r4 = r1
//	11 LoadGlobal r5 = step
//	12 LoadNull r6
//	13 Move r7 = r2
//	14 Call r5 = r5(r7)
//	15 InplaceAdd r1 = r4 + r5
//	16 JumpBackward 8
//	17 ...
//
// and its Go:
//
//	func aotLoop_f_8(ts *aotrt.Thread, f *aotrt.Frame) (next int) {
//		var total, i, k, n, stepSize, x, sum int64
//		var it, v aotrt.Value
//		var ok, bound, checked bool
//		var st aotrt.Status
//		var room int
//		total, ok = aotrt.AsInt(aotrt.Local(f, 1))
//		if !ok {
//			return aotrt.LoopRefused
//		}
//		it = aotrt.Local(f, 3)
//		k, stepSize, n, ok = aotrt.RangeIterFields(it)
//		if !ok {
//			return aotrt.LoopRefused
//		}
//		checked = aotrt.CheckFrame(ts, f, &aotK_f)
//		room = aotrt.Room(ts)
//	header:
//		if n == 0 {
//			goto end
//		}
//		i = k
//		k += stepSize
//		n--
//		bound = true
//		if !checked || room == 0 {
//			goto leave11
//		}
//		x, st = aotFast_step(ts, room-1, i)
//		if st != aotrt.Returned {
//			// The interpreter runs step's frame on top of f.
//			aotrt.SetInt(f, 1, total)
//			aotrt.SetInt(f, 2, i)
//			aotrt.SetRangeIterFields(it, k, n)
//			aotrt.SetInt(f, 4, total)
//			aotrt.SetPC(f, 14)
//			v = aotrt.Materialize(ts, nil)
//			if v.IsNULL() {
//				return aotrt.LoopRaised
//			}
//			x, ok = aotrt.AsInt(v)
//			if !ok || !aotrt.GoOn(ts, f) {
//				aotrt.SetValue(f, 5, v)
//				return 15 // the locals are written: not again
//			}
//			k, stepSize, n, _ = aotrt.RangeIterFields(it)
//			checked = aotrt.CheckFrame(ts, f, &aotK_f)
//			room = aotrt.Room(ts)
//		}
//		sum, ok = aotrt.AddInt(total, x)
//		if !ok {
//			goto leave15 // not 11: step may have had effects and runs once
//		}
//		total = sum
//		if aotrt.Breaker(ts) {
//			aotrt.SetInt(f, 1, total)
//			aotrt.SetInt(f, 2, i)
//			aotrt.SetRangeIterFields(it, k, n)
//			switch aotrt.DoPending(ts, f, 16, 3) {
//			case aotrt.PendingRaised:
//				return aotrt.LoopRaised
//			case aotrt.PendingLocals, aotrt.PendingBreaker:
//				return 8
//			}
//			k, stepSize, n, _ = aotrt.RangeIterFields(it)
//			checked = aotrt.CheckFrame(ts, f, &aotK_f)
//			room = aotrt.Room(ts)
//		}
//		goto header
//	leave11:
//		aotrt.SetInt(f, 1, total)
//		aotrt.SetInt(f, 2, i)
//		aotrt.SetRangeIterFields(it, k, n)
//		aotrt.SetInt(f, 4, total)
//		return 11
//	leave15:
//		aotrt.SetInt(f, 1, total)
//		aotrt.SetInt(f, 2, i)
//		aotrt.SetRangeIterFields(it, k, n)
//		aotrt.SetInt(f, 4, total)
//		aotrt.SetInt(f, 5, x)
//		return 15
//	end:
//		aotrt.SetInt(f, 1, total)
//		if bound {
//			aotrt.SetInt(f, 2, i)
//		}
//		aotrt.SetRangeIterFields(it, k, 0)
//		return 17
//	}

// The iterators that IterIs tells apart.
const (
	IterAny       = vm.AOTIterAny
	IterKeys      = vm.AOTIterKeys
	IterValues    = vm.AOTIterValues
	IterItems     = vm.AOTIterItems
	IterSet       = vm.AOTIterSet
	IterEnumerate = vm.AOTIterEnumerate
	IterZip       = vm.AOTIterZip
	IterReversed  = vm.AOTIterReversed
	IterDeque     = vm.AOTIterDeque
)

// IterIs reports whether v is an iterator of the given kind: IterAny is any
// object, for which Next is defined too.
func IterIs(v Value, kind int) bool { return vm.AOTIterIs(v, kind) }
