// The reuse of finished coroutines.
//
// orochi: CPython frees the coroutine of `await f()` when it returns, and its
// memory serves the next call. Here Go's collector would have to find it: a
// coroutine has its frame in it, of 300 to 1300 bytes, and a server's request
// awaits dozens. So a coroutine that only the frame that awaits it refers to
// is taken back when it returns, and make_gen makes the next generator in it.
//
// coroMarkAwaited finds these when they are made: the instruction after the
// call awaits the result, and the call was one of the coroutine's own
// function, so that no other code has seen the coroutine (a call of
// functools.lru_cache's wrapper returns one that the cache has too). What can
// show it to a program later takes the mark off, or keeps coroReturn from
// taking it back:
//   - cr_await, gi_yieldfrom and ag_await of the generator that awaits it,
//     and the functions of gc, which read the registers of that generator or
//     frame: genShown.
//   - a frame object, which a traceback, sys._getframe() and the trace
//     functions make: the frame has one then (frameObj).
//   - the list of generators to finalize (finalize_asyncio.go): giTracked.

package vm

import "github.com/i2y/orochi/internal/bytecode"

// genFreeMax is the number of finished coroutines of each size that a thread
// keeps: the depth of the awaits of a large application, or a few requests.
const genFreeMax = 16

// genSizes is the number of the sizes of generators that make_gen makes in one
// allocation with their registers.
const genSizes = 11

// genFreeList are the finished coroutines of one size.
type genFreeList struct {
	n    int
	gens [genFreeMax]*PyGenObject
}

// genSizeOf returns the index of the size of a generator with n registers, or
// genSizes for one with an array of its own.
func genSizeOf(n int) int {
	switch {
	case n <= 3:
		return 0
	case n <= 5:
		return 1
	case n <= 7:
		return 2
	case n <= 9:
		return 3
	case n <= 13:
		return 4
	case n <= 17:
		return 5
	case n <= 21:
		return 6
	case n <= 25:
		return 7
	case n <= 33:
		return 8
	case n <= 45:
		return 9
	case n <= 65:
		return 10
	}
	return genSizes
}

// genTake returns a finished coroutine with room for n registers, all of its
// fields and registers zero, or nil.
func genTake(ts *ThreadState, n int) *PyGenObject {
	size := genSizeOf(n)
	if size == genSizes {
		return nil
	}
	free := &ts.genFree[size]
	if free.n == 0 {
		return nil
	}
	free.n--
	gen := free.gens[free.n]
	free.gens[free.n] = nil
	gen.giIframe.localsplus = gen.giIframe.localsplus[:n]
	return gen
}

// reuseCoroutines is whether finished coroutines are used again. It is off: a
// program can get at such a coroutine by ways that do not take the mark off,
// as the jump of a trace function, which copies the registers of an await. So
// no coroutine gets the mark, and all are left to the garbage collector.
const reuseCoroutines = false

// coroMarkAwaited marks res, the result of the call of callable at pc of code,
// if it is a coroutine that only the instruction after the call gets.
func coroMarkAwaited(ts *ThreadState, code *PyCodeObject, pc int, callable, res Value) {
	if !reuseCoroutines || pc+1 >= len(code.code) {
		return
	}
	if next := &code.code[pc+1]; next.Op != bytecode.OpGetAwaitable || next.B != code.code[pc].A {
		return
	}
	gen := _PyGen_CAST(res)
	if gen.giFrameState != FRAME_CREATED {
		return
	}
	fn := gen.giIframe.fFuncobj
	if Py_IS_TYPE(callable, &PyMethod_Type) {
		callable = asMethod(callable).imFunc
	}
	if !Py_IS_TYPE(callable, &PyFunction_Type) {
		// An object with a method __call__ that is a coroutine function.
		tp := Py_TYPE(callable)
		if !isFunc(tp.TpCall, slot_tp_call) {
			return
		}
		callable = _PyType_Lookup(ts, tp, _Py_ID.__call__)
	}
	if !callable.IsNULL() && Is(callable, fn) {
		gen.giIframe.owner = FRAME_OWNED_BY_AWAIT
	}
}

// coroReturn returns retval from frame, that of a coroutine with the mark of
// coroMarkAwaited, to the SEND of the frame that awaits it, and takes the
// coroutine back. It returns the frame that goes on, at its SEND, or nil when
// the return is one for the interpreter loop. evalFast has this written out for
// the coroutines that are not listed for finalization.
func coroReturn(ts *ThreadState, frame *_PyInterpreterFrame, retval Value) *_PyInterpreterFrame {
	gen, parent := frame.gen, frame.previous
	frame.owner = FRAME_OWNED_BY_GENERATOR
	if gen == nil || frame.isEntry() || frame.frameObj != nil || ts.monitoringActive ||
		gen.giDetached || gen.giWeakreflist != nil || parent == nil {
		return nil
	}
	code := asCode(parent.fExecutable)
	send := &code.code[parent.instrPtr]
	size := gen.giSize
	if send.Op != bytecode.OpSend || size == 0 {
		return nil
	}
	free := &ts.genFree[size-1]
	if free.n == genFreeMax {
		return nil
	}
	if gen.giTracked {
		// Coroutines return in the opposite order of their calls, so it is
		// the last of the list, but after a collection or between tasks.
		fs := &ts.interp.fin
		n := len(fs.young) - 1
		if n < 0 || fs.young[n].gen != gen {
			return nil
		}
		fs.young[n] = youngGen{}
		fs.young = fs.young[:n]
	}
	ts.pyRecursionRemaining++
	ts.excInfo = gen.giExcState.previous
	ts.currentFrame = parent
	parent.localsplus[send.B] = NULL
	parent.localsplus[send.A] = retval
	regs := frame.localsplus
	clear(regs)
	*gen = PyGenObject{giSize: size}
	gen.giIframe.localsplus = regs
	free.gens[free.n] = gen
	free.n++
	return parent
}

// genShown takes the mark of coroMarkAwaited off v, a value that a program
// gets from the registers of a frame or generator.
func genShown(v Value) {
	if Py_IS_TYPE(v, &PyCoro_Type) {
		if frame := &_PyGen_CAST(v).giIframe; frame.owner == FRAME_OWNED_BY_AWAIT {
			frame.owner = FRAME_OWNED_BY_GENERATOR
		}
	}
}
