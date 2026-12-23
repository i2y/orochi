// The reuse of finished coroutines and generators.
//
// orochi: CPython frees the coroutine of `await f()` when it returns, and its
// memory serves the next call. Here Go's collector would have to find it: a
// coroutine has its frame in it, of 300 to 1300 bytes, and a server's request
// awaits dozens. So a coroutine that only the frame that awaits it refers to
// is taken back when it returns, and make_gen makes the next generator in it.
// The same goes for the generator of `for x in f()` and `yield from f()`, which
// callGenerator marks and which returns to the FOR_ITER or the SEND.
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

// genSizeOf has the index of the size of a generator with n registers. One with
// more has an array of its own.
var genSizeOf = [...]uint8{
	0, 0, 0, 0, 1, 1, 2, 2, 3, 3,
	4, 4, 4, 4, 5, 5, 5, 5, 6, 6, 6, 6, 7, 7, 7, 7,
	8, 8, 8, 8, 8, 8, 8, 8, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9, 9,
	10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10,
}

// genWaits reports whether genTake has a generator with room for n registers.
func genWaits(ts *ThreadState, n int) bool {
	return n < len(genSizeOf) && ts.genFree[genSizeOf[n]].n != 0
}

// genTake returns a finished coroutine or generator with room for n registers,
// all of its fields and registers zero, or nil.
func genTake(ts *ThreadState, n int) *PyGenObject {
	if !genWaits(ts, n) {
		return nil
	}
	free := &ts.genFree[genSizeOf[n]]
	free.n--
	gen := free.gens[free.n]
	free.gens[free.n] = nil
	gen.giIframe.localsplus = gen.giIframe.localsplus[:n]
	return gen
}

// coroMarkAwaited marks res, the result of the call of callable at pc of code,
// if it is a coroutine that only the instruction after the call gets.
func coroMarkAwaited(ts *ThreadState, code *PyCodeObject, pc int, callable, res Value) {
	if pc+1 >= len(code.code) {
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
// coroMarkAwaited, to the instruction of the frame that awaits it, and takes the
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
	in := &code.code[parent.instrPtr] // SEND, or the FOR_ITER of a loop over a generator
	size := gen.giSize
	if in.Op != bytecode.OpSend && in.Op != bytecode.OpForIter || size == 0 {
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
	parent.localsplus[in.B] = NULL
	if in.Op == bytecode.OpSend {
		parent.localsplus[in.A] = retval
	}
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
	if Py_IS_TYPE(v, &PyCoro_Type) || Py_IS_TYPE(v, &PyGen_Type) {
		if frame := &_PyGen_CAST(v).giIframe; frame.owner == FRAME_OWNED_BY_AWAIT {
			frame.owner = FRAME_OWNED_BY_GENERATOR
		}
	}
}
