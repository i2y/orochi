// Translates Objects/genobject.c of CPython 3.15.3: generators,
// coroutines, the coroutine wrapper and the async generator types
// (async_generator and its asend, athrow and value wrapper objects).

package vm

import (
	"fmt"
	"unsafe"
	"weak"

	"github.com/i2y/orochi/internal/bytecode"
)

// The states of a generator's frame (CPython's PyFrameState). The free
// threaded build of CPython holds a frame in FRAME_SUSPENDED_YIELD_FROM_LOCKED
// while it reads gi_yieldfrom; orochi, like the default build, does not.
const (
	FRAME_CREATED                     int8 = 0
	FRAME_SUSPENDED                   int8 = 1
	FRAME_SUSPENDED_YIELD_FROM        int8 = 2
	FRAME_SUSPENDED_YIELD_FROM_LOCKED int8 = 3
	FRAME_EXECUTING                   int8 = 4
	FRAME_CLEARED                     int8 = 5
	// FRAME_CREATED_RECORDED is FRAME_CREATED for a coroutine that
	// finalizerState.coros has a record of (orochi's; finalize_asyncio.go).
	// The evaluator's own resumptions leave it to gen_send_ex, as they do a
	// running frame.
	FRAME_CREATED_RECORDED int8 = 6
)

// FRAME_STATE_SUSPENDED reports whether s is a suspended state.
func FRAME_STATE_SUSPENDED(s int8) bool {
	return s >= FRAME_SUSPENDED && s <= FRAME_SUSPENDED_YIELD_FROM_LOCKED
}

// FRAME_STATE_FINISHED reports whether s is the state after the frame ran.
func FRAME_STATE_FINISHED(s int8) bool { return s == FRAME_CLEARED }

const (
	NON_INIT_CORO_MSG          = "can't send non-None value to a just-started coroutine"
	ASYNC_GEN_IGNORED_EXIT_MSG = "async generator ignored GeneratorExit"
)

// PyGenObject is a generator, a coroutine (PyCoroObject) or an async
// generator (PyAsyncGenObject): CPython's _PyGenObject_HEAD, whose fields
// have the prefixes gi_, cr_ and ag_ in the three structs.
type PyGenObject struct {
	Object
	giWeakreflist *weakrefList // List of weak reference.
	giName        Value        // Name of the generator.
	giQualname    Value        // Qualified name of the generator.
	giExcState    errStackItem
	// giOriginOrFinalizer is a coroutine's cr_origin or an async
	// generator's finalizer.
	giOriginOrFinalizer Value
	giHooksInited       bool
	giClosed            bool
	giRunningAsync      bool
	giFrameState        int8 // The frame
	// giDetached says that the frame has left giIframe (detachGenFrame);
	// giIframe.previous is then the frame. Use iframe().
	giDetached bool
	// giTracked is set when finalizerState.young lists the generator, and
	// stays set; that of an async generator is cleared when it leaves the
	// list.
	giTracked bool
	// giSize is 1 and the index of the generator's size (genSizeOf), 0 for one
	// with an array of its own for the registers.
	giSize   uint8
	giIframe _PyInterpreterFrame
}

// iframe returns the frame of gen.
func (gen *PyGenObject) iframe() *_PyInterpreterFrame {
	if gen.giDetached {
		return gen.giIframe.previous
	}
	return &gen.giIframe
}

// detachedGenFrame is the frame of a generator that detachGenFrame moved
// out of the generator.
type detachedGenFrame struct {
	_PyInterpreterFrame
	generator weak.Pointer[PyGenObject]
}

// detachedGen is the generator that the field gen of a detached frame names,
// which must not refer to its own.
var detachedGen PyGenObject

// runningGen returns the generator that ts runs: its exception state is the
// top one.
func runningGen(ts *ThreadState) *PyGenObject { return genOfExcState(ts.excInfo) }

// genOfExcState returns the generator whose exception state is exc.
func genOfExcState(exc *errStackItem) *PyGenObject {
	return (*PyGenObject)(unsafe.Add(unsafe.Pointer(exc), -int(unsafe.Offsetof(PyGenObject{}.giExcState))))
}

// detachGenFrame moves the frame of gen, which is suspended and has a frame
// object, to an allocation of its own, which refers to gen weakly.
//
// orochi: a frame object does not own the generator whose frame it shows. In
// C it points into the generator without a reference, and takes the contents
// of the frame over when the generator is freed. Go keeps a whole allocation
// alive for a pointer into it, so with the frame inside the generator the
// frame object, and a traceback, would keep the generator alive. Ordinary
// code would then make a cycle of a generator that has a finalizer, which Go
// never frees: a generator that is dropped at a yield in an except block has
// the exception, its traceback, the frame object and through it itself.
func detachGenFrame(gen *PyGenObject) {
	frame := &gen.giIframe
	d := &detachedGenFrame{_PyInterpreterFrame: *frame, generator: weak.Make(gen)}
	d.localsplus = append([]Value(nil), frame.localsplus...)
	d.gen = &detachedGen
	d.detached = true
	d.frameObj.fFrame = &d._PyInterpreterFrame
	// _PyGen_GetCode reads the code of a finished generator too.
	clear(frame.localsplus)
	*frame = _PyInterpreterFrame{fExecutable: d.fExecutable, previous: &d._PyInterpreterFrame}
	gen.giDetached = true
}

// PyCoroObject is a coroutine.
type PyCoroObject = PyGenObject

// PyAsyncGenObject is an async generator.
type PyAsyncGenObject = PyGenObject

// PyGen_Type, PyCoro_Type and PyAsyncGen_Type are the types of generators,
// coroutines and async generators; _PyCoroWrapper_Type is the type of a
// coroutine's __await__().
var (
	PyGen_Type          TypeObject
	PyCoro_Type         TypeObject
	PyAsyncGen_Type     TypeObject
	_PyCoroWrapper_Type TypeObject
)

// _PyGen_CAST returns the generator op.
func _PyGen_CAST(op Value) *PyGenObject { return cast[PyGenObject](op.O) }

// PyGen_Check reports whether op is a generator.
func PyGen_Check(op Value) bool { return PyObject_TypeCheck(op, &PyGen_Type) }

// PyGen_CheckExact reports whether op is a generator.
func PyGen_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyGen_Type) }

// PyCoro_CheckExact reports whether op is a coroutine.
func PyCoro_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyCoro_Type) }

// PyAsyncGen_CheckExact reports whether op is an async generator.
func PyAsyncGen_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyAsyncGen_Type) }

// _PyGen_GetCode returns the code of gen.
func _PyGen_GetCode(gen *PyGenObject) *PyCodeObject {
	return _PyFrame_GetCode(&gen.giIframe) // also of a detached frame
}

// PyGen_GetCode returns the code of gen.
func PyGen_GetCode(gen *PyGenObject) *PyCodeObject { return _PyGen_GetCode(gen) }

// _PyGen_GetGeneratorFromFrame returns the generator that owns frame, whose
// owner is FRAME_OWNED_BY_GENERATOR. orochi: it is nil for a frame object's
// frame whose generator Go has found unreachable; the generator is then freed,
// or waits for its finalizer, which closes it.
func _PyGen_GetGeneratorFromFrame(frame *_PyInterpreterFrame) *PyGenObject {
	if frame.detached {
		return generatorOfDetachedFrame(frame)
	}
	return (*PyGenObject)(unsafe.Add(unsafe.Pointer(frame), -int(unsafe.Offsetof(PyGenObject{}.giIframe))))
}

// generatorOfDetachedFrame is _PyGen_GetGeneratorFromFrame for a frame that
// detachGenFrame moved: a function of its own, so that the other one is
// inlined where each generator ends (clear_gen_frame).
//
//go:noinline
func generatorOfDetachedFrame(frame *_PyInterpreterFrame) *PyGenObject {
	return (*detachedGenFrame)(unsafe.Pointer(frame)).generator.Value()
}

// _PyGen_Finalize closes a generator that is collected while suspended, or
// warns about a coroutine that was never awaited.
func _PyGen_Finalize(ts *ThreadState, self Value) {
	gen := _PyGen_CAST(self)
	if FRAME_STATE_FINISHED(gen.giFrameState) {
		// Generator isn't paused, so no need to close
		return
	}
	if gen.giDetached {
		// orochi: Go cleared the weak pointer when it found gen unreachable.
		(*detachedGenFrame)(unsafe.Pointer(gen.iframe())).generator = weak.Make(gen)
	}
	if PyAsyncGen_CheckExact(self) {
		agen := gen
		finalizer := agen.giOriginOrFinalizer
		if !finalizer.IsNULL() && !agen.giClosed {
			// Save the current exception, if any.
			exc := PyErr_GetRaisedException(ts)
			res := PyObject_CallOneArg(ts, finalizer, self)
			if res.IsNULL() {
				PyErr_FormatUnraisable(ts, "Exception ignored while finalizing generator %R", self)
			}
			// Restore the saved exception.
			PyErr_SetRaisedException(ts, exc)
			return
		}
	}
	// Save the current exception, if any.
	exc := PyErr_GetRaisedException(ts)
	// If `gen` is a coroutine, and if it was never awaited on, issue a
	// RuntimeWarning.
	if gen.giFrameState == FRAME_CREATED_RECORDED {
		ts.interp.fin.dropCoroRecord(gen)
	}
	if _PyGen_GetCode(gen).coFlags&CO_COROUTINE != 0 && gen.giFrameState == FRAME_CREATED {
		_PyErr_WarnUnawaitedCoroutine(ts, self)
	} else {
		res := gen_close(ts, self)
		if res.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				PyErr_FormatUnraisable(ts, "Exception ignored while closing generator %R", self)
			}
		}
	}
	// Restore the saved exception.
	PyErr_SetRaisedException(ts, exc)
}

// _PyGen_ClearFrame clears the frame of gen unless it finished, raising
// for an executing or suspended one (CPython 3.15's _PyGen_ClearFrame,
// which frame.clear delegates to).
func _PyGen_ClearFrame(ts *ThreadState, gen *PyGenObject) int {
	frameState := gen.giFrameState
	if FRAME_STATE_FINISHED(frameState) {
		return 0
	} else if frameState == FRAME_EXECUTING {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"cannot clear an executing frame")
		return -1
	} else if FRAME_STATE_SUSPENDED(frameState) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"cannot clear an suspended frame")
		return -1
	}
	if frameState == FRAME_CREATED_RECORDED {
		ts.interp.fin.dropCoroRecord(gen)
	}
	gen.giFrameState = FRAME_CLEARED
	if _PyGen_GetCode(gen).coFlags&CO_COROUTINE != 0 {
		_PyErr_WarnUnawaitedCoroutine(ts, valueOf(gen))
	}
	gen_clear_frame(ts, gen)
	return 0
}

// gen_clear_frame clears the frame of gen, whose state is already
// FRAME_CLEARED.
func gen_clear_frame(ts *ThreadState, gen *PyGenObject) {
	frame := gen.iframe()
	frame.previous = nil
	_PyFrame_ClearExceptCode(ts, frame)
	_PyErr_ClearExcState(&gen.giExcState)
}

// gen_raise_already_executing_error raises the ValueError of a send,
// throw or close of a generator that is already executing.
func gen_raise_already_executing_error(ts *ThreadState, gen *PyGenObject) {
	msg := "generator already executing"
	if PyCoro_CheckExact(valueOf(gen)) {
		msg = "coroutine already executing"
	} else if PyAsyncGen_CheckExact(valueOf(gen)) {
		msg = "async generator already executing"
	}
	PyErr_SetString(ts, PyExc_ValueError, msg)
}

// gen_send_ex2 sends arg into gen (NULL when next() resumes it), or with
// exc raises the current exception in it, and runs it until it yields
// (PYGEN_NEXT), returns (PYGEN_RETURN) or raises (PYGEN_ERROR). The caller
// has put gen in FRAME_EXECUTING. orochi: frame is gen's.
func gen_send_ex2(ts *ThreadState, gen *PyGenObject, frame *_PyInterpreterFrame, arg Value, presult *Value, exc bool) PySendResult {
	prevExcInfo := ts.excInfo
	gen.giExcState.previous = prevExcInfo
	ts.excInfo = &gen.giExcState
	if exc {
		_PyErr_ChainStackItem(ts)
	}

	result := _PyEval_EvalFrame(ts, frame, exc)

	// If the generator just returned (as opposed to yielding), signal that
	// the generator is exhausted.
	if !result.IsNULL() {
		if FRAME_STATE_SUSPENDED(gen.giFrameState) {
			*presult = result
			return PYGEN_NEXT
		}
		if Is(result, Py_None) && !PyAsyncGen_CheckExact(valueOf(gen)) && arg.IsNULL() {
			// Return NULL if called by gen_iternext()
			result = NULL
		}
	}
	*presult = result
	if result.IsNULL() {
		return PYGEN_ERROR
	}
	return PYGEN_RETURN
}

// gen_send_ex checks the state of gen, puts it in FRAME_EXECUTING and
// sends arg into it as gen_send_ex2 does.
func gen_send_ex(ts *ThreadState, gen *PyGenObject, arg Value, presult *Value) PySendResult {
	frameState := gen.giFrameState
	frame := gen.iframe()
	// orochi: C clears *presult first and asks for each of the other states
	// in turn. gen_send_ex2 sets *presult in every case.
	if FRAME_STATE_SUSPENDED(frameState) {
		// Push arg onto the frame's value stack. orochi: a suspended frame
		// waits at its Yield, whose register A receives the sent value, and
		// goes on after it; a frame that has not started takes no value and
		// goes on after its RETURN_GENERATOR, and a thrown exception is raised
		// at the Yield or RETURN_GENERATOR itself.
		argObj := arg
		if argObj.IsNULL() {
			argObj = Py_None
		}
		frame.localsplus[_PyFrame_GetCode(frame).code[frame.instrPtr].A] = argObj
	} else {
		*presult = NULL
		if (frameState == FRAME_CREATED || frameState == FRAME_CREATED_RECORDED) && !arg.IsNULL() && !Is(arg, Py_None) {
			msg := "can't send non-None value to a just-started generator"
			if PyCoro_CheckExact(valueOf(gen)) {
				msg = NON_INIT_CORO_MSG
			} else if PyAsyncGen_CheckExact(valueOf(gen)) {
				msg = "can't send non-None value to a just-started async generator"
			}
			PyErr_SetString(ts, PyExc_TypeError, msg)
			return PYGEN_ERROR
		}
		if frameState == FRAME_EXECUTING {
			gen_raise_already_executing_error(ts, gen)
			return PYGEN_ERROR
		}
		if FRAME_STATE_FINISHED(frameState) {
			if PyCoro_CheckExact(valueOf(gen)) {
				// `gen` is an exhausted coroutine: raise an error.
				PyErr_SetString(ts, PyExc_RuntimeError, "cannot reuse already awaited coroutine")
			} else if !arg.IsNULL() {
				// `gen` is an exhausted generator: only return value if
				// called from send().
				*presult = Py_None
				return PYGEN_RETURN
			}
			return PYGEN_ERROR
		}
		if frameState == FRAME_CREATED_RECORDED {
			ts.interp.fin.coroutineStarts(ts, gen)
		}
	}
	frame.instrPtr++
	gen.giFrameState = FRAME_EXECUTING

	// orochi: gen_send_ex2 without an exception, written out, as the C
	// compiler inlines it here and Go does not.
	prevExcInfo := ts.excInfo
	gen.giExcState.previous = prevExcInfo
	ts.excInfo = &gen.giExcState

	result := _PyEval_EvalFrame(ts, frame, false)

	if !result.IsNULL() {
		if FRAME_STATE_SUSPENDED(gen.giFrameState) {
			*presult = result
			return PYGEN_NEXT
		}
		if Is(result, Py_None) && !PyAsyncGen_CheckExact(valueOf(gen)) && arg.IsNULL() {
			// Return NULL if called by gen_iternext()
			result = NULL
		}
	}
	*presult = result
	if result.IsNULL() {
		return PYGEN_ERROR
	}
	return PYGEN_RETURN
}

// PyGen_am_send is the am_send of generators and coroutines.
func PyGen_am_send(ts *ThreadState, self, arg Value, result *Value) PySendResult {
	return gen_send_ex(ts, _PyGen_CAST(self), arg, result)
}

// gen_set_stop_iteration raises StopIteration (or StopAsyncIteration) with
// the value the generator returned.
func gen_set_stop_iteration(ts *ThreadState, gen *PyGenObject, result Value) Value {
	if PyAsyncGen_CheckExact(valueOf(gen)) {
		PyErr_SetNone(ts, PyExc_StopAsyncIteration)
	} else if Is(result, Py_None) {
		PyErr_SetNone(ts, PyExc_StopIteration)
	} else {
		_PyGen_SetStopIterationValue(ts, result)
	}
	return NULL
}

const send_doc = "send(value) -> send 'value' into generator,\nreturn next yielded value or raise StopIteration."

// gen_send is the generator's send().
func gen_send(ts *ThreadState, op, arg Value) Value {
	var result Value
	gen := _PyGen_CAST(op)
	if gen_send_ex(ts, gen, arg, &result) == PYGEN_RETURN {
		return gen_set_stop_iteration(ts, gen, result)
	}
	return result
}

const close_doc = "close() -> raise GeneratorExit inside generator."

// gen_close_iter closes yf, the subiterator that gen_close and gen_throw
// delegate to by yield from.
func gen_close_iter(ts *ThreadState, yf Value) int {
	var retval Value
	if PyGen_CheckExact(yf) || PyCoro_CheckExact(yf) {
		retval = gen_close(ts, yf)
		if retval.IsNULL() {
			return -1
		}
	} else {
		var meth Value
		if PyObject_GetOptionalAttr(ts, yf, _Py_ID.close.value(), &meth) < 0 {
			PyErr_FormatUnraisable(ts, "Exception ignored while closing generator %R", yf)
		}
		if !meth.IsNULL() {
			retval = _PyObject_CallNoArgs(ts, meth)
			if retval.IsNULL() {
				return -1
			}
		}
	}
	return 0
}

// _PyGen_yf returns the subiterator that gen delegates to by yield from or
// await, or NULL.
func _PyGen_yf(gen *PyGenObject) Value {
	yf := genYieldFromRegister(gen)
	if yf.IsNULL() {
		return yf
	}
	return virtualIterable(yf)
}

// genYieldFromRegister is _PyGen_yf without virtualIterable.
func genYieldFromRegister(gen *PyGenObject) Value {
	if gen.giFrameState == FRAME_SUSPENDED_YIELD_FROM {
		frame := gen.iframe()
		// orochi: the subiterator is in the register that the Yield the
		// frame waits at names (CPython's top of the stack).
		return frame.localsplus[_PyFrame_GetCode(frame).code[frame.instrPtr].C]
	}
	return NULL
}

// virtualIterator is the N of the iterator that GET_YIELD_FROM_ITER puts in
// a register for an exact list, tuple, str or bytes object.
//
// orochi: CPython 3.15 has no iterator object there. The types with a
// _tp_iteritem slot stay on the stack themselves, with an index above them,
// so gi_yieldfrom and the message of a failed send show the sequence. orochi
// keeps the iterator object, and marks the value in the register, which
// SEND, _PyGen_yf and the traversal of the frame for gc.get_referents read.
const virtualIterator = 1

// virtualIterable returns the sequence that iter iterates over if iter is
// marked as a virtual iterator, and iter if not. iter is the value of any
// register: the N of an int or a float is its value, not a mark.
func virtualIterable(iter Value) Value {
	if iter.N != virtualIterator {
		return iter
	}
	switch Py_TYPE(iter) {
	case &PyListIter_Type:
		if seq := cast[_PyListIterObject](iter.O).itSeq; seq != nil {
			return seq.value()
		}
	case &PyTupleIter_Type:
		if seq := cast[_PyTupleIterObject](iter.O).itSeq; seq != nil {
			return seq.value()
		}
	case &_PyUnicodeASCIIIter_Type, &PyUnicodeIter_Type:
		if seq := cast[unicodeiterobject](iter.O).it_seq; seq != nil {
			return seq.value()
		}
	case &PyBytesIter_Type:
		if seq := cast[striterobject](iter.O).itSeq; seq != nil {
			return valueOf(seq)
		}
	default:
		return iter
	}
	return Value{O: iter.O}
}

// gen_close is the generator's close().
func gen_close(ts *ThreadState, self Value) Value {
	gen := _PyGen_CAST(self)

	frameState := gen.giFrameState
	if frameState == FRAME_CREATED_RECORDED {
		ts.interp.fin.dropCoroRecord(gen)
		frameState = FRAME_CREATED
	}
	if frameState == FRAME_CREATED {
		gen.giFrameState = FRAME_CLEARED
		gen_clear_frame(ts, gen)
		return Py_None
	}
	if FRAME_STATE_FINISHED(frameState) {
		return Py_None
	}
	if frameState == FRAME_EXECUTING {
		gen_raise_already_executing_error(ts, gen)
		return NULL
	}

	// orochi: the subiterator is in a frame register; take it before the
	// state becomes FRAME_EXECUTING (CPython reads the frame stack after
	// the transition).
	yf := genYieldFromRegister(gen)
	gen.giFrameState = FRAME_EXECUTING
	err := 0
	if !yf.IsNULL() {
		err = gen_close_iter(ts, virtualIterable(yf))
	}
	// orochi: CPython completes a generator that waits at a yield with no
	// exception handler around it but its own without running it (its
	// RESUME's exception depth is 1); raising GeneratorExit there has the
	// same result, as nothing catches it on the way out.
	if err == 0 {
		PyErr_SetNone(ts, PyExc_GeneratorExit)
	}
	var retval Value
	if gen_send_ex2(ts, gen, gen.iframe(), Py_None, &retval, true) == PYGEN_RETURN {
		// The generator returned a value while closing; return it here.
		return retval
	}
	if !retval.IsNULL() {
		msg := "generator ignored GeneratorExit"
		if PyCoro_CheckExact(self) {
			msg = "coroutine ignored GeneratorExit"
		} else if PyAsyncGen_CheckExact(self) {
			msg = ASYNC_GEN_IGNORED_EXIT_MSG
		}
		PyErr_SetString(ts, PyExc_RuntimeError, msg)
		return NULL
	}
	if PyErr_ExceptionMatches(ts, PyExc_GeneratorExit) {
		PyErr_Clear(ts) // ignore this error
		return Py_None
	}
	return NULL
}

const throw_doc = "throw(value)\nthrow(type[,value[,tb]])\n\nRaise exception in generator, return next yielded value or raise\nStopIteration.\nthe (type, val, tb) signature is deprecated, \nand may be removed in a future version of Python."

// gen_set_exception sets the exception of a throw() call. It returns 0
// on success and -1 on failure.
func gen_set_exception(ts *ThreadState, typ, val, tb Value) int {
	// First, check the traceback argument, replacing None with NULL.
	if Is(tb, Py_None) {
		tb = NULL
	} else if !tb.IsNULL() && !PyTraceBack_Check(tb) {
		PyErr_SetString(ts, PyExc_TypeError, "throw() third argument must be a traceback object")
		return -1
	}

	if PyExceptionClass_Check(typ) {
		_PyErr_NormalizeException(ts, &typ, &val, &tb)
	} else if PyExceptionInstance_Check(typ) {
		// Raising an instance. The value should be a dummy.
		if !val.IsNULL() && !Is(val, Py_None) {
			PyErr_SetString(ts, PyExc_TypeError, "instance exception may not have a separate value")
			return -1
		}
		// Normalize to raise <class>, <instance>
		val = typ
		typ = typeValue(Py_TYPE(typ))
		if tb.IsNULL() {
			// Returns NULL if there's no traceback
			tb = PyException_GetTraceback(val)
		}
	} else {
		// Not something you can raise. throw() fails.
		PyErr_Format(ts, PyExc_TypeError,
			"exceptions must be classes or instances deriving from BaseException, not %s",
			Py_TYPE(typ).TpName)
		return -1
	}

	PyErr_Restore(ts, typ, val, tb)
	return 0
}

// gen_throw_current_exception raises the current exception in gen, whose
// state is FRAME_EXECUTING.
func gen_throw_current_exception(ts *ThreadState, gen *PyGenObject) Value {
	var result Value
	if gen_send_ex2(ts, gen, gen.iframe(), Py_None, &result, true) == PYGEN_RETURN {
		return gen_set_stop_iteration(ts, gen, result)
	}
	return result
}

// _gen_throw raises the exception typ (val, tb) in gen, or in the
// subiterator it delegates to.
func _gen_throw(ts *ThreadState, gen *PyGenObject, closeOnGenexit bool, typ, val, tb Value) Value {
	frameState := gen.giFrameState
	if frameState == FRAME_EXECUTING {
		gen_raise_already_executing_error(ts, gen)
		return NULL
	}
	if FRAME_STATE_FINISHED(frameState) {
		if PyCoro_CheckExact(valueOf(gen)) {
			// `gen` is an exhausted coroutine: raise an error.
			PyErr_SetString(ts, PyExc_RuntimeError, "cannot reuse already awaited coroutine")
			return NULL
		}
		gen_set_exception(ts, typ, val, tb)
		return NULL
	}
	if frameState == FRAME_CREATED_RECORDED {
		ts.interp.fin.coroutineStarts(ts, gen)
		frameState = FRAME_CREATED
	}

	// orochi: the subiterator is in a frame register; take it before the
	// state becomes FRAME_EXECUTING (CPython reads the frame stack after
	// the transition).
	yf := genYieldFromRegister(gen)
	gen.giFrameState = FRAME_EXECUTING

	if !yf.IsNULL() {
		yf = virtualIterable(yf)
		frame := gen.iframe()
		var ret Value
		if PyErr_GivenExceptionMatches(ts, typ, typeValue(PyExc_GeneratorExit)) && closeOnGenexit {
			// Asynchronous generators *should not* be closed right away.
			// We have to allow some awaits to work it through, hence the
			// `close_on_genexit` parameter here.
			err := gen_close_iter(ts, yf)
			if err < 0 {
				return gen_throw_current_exception(ts, gen)
			}
			goto throw_here
		}
		if PyGen_CheckExact(yf) || PyCoro_CheckExact(yf) {
			// `yf` is a generator or a coroutine.

			// Link frame into the stack to enable complete backtraces.
			// XXX We should probably be updating the current frame
			// somewhere in ceval.c.
			prev := ts.currentFrame
			frame.previous = prev
			ts.currentFrame = frame
			// Close the generator that we are currently iterating with
			// 'yield from' or awaiting on with 'await'.
			ret = _gen_throw(ts, _PyGen_CAST(yf), closeOnGenexit, typ, val, tb)
			ts.currentFrame = prev
			frame.previous = nil
		} else {
			// `yf` is an iterator or a coroutine-like object.
			var meth Value
			if PyObject_GetOptionalAttr(ts, yf, _Py_ID.throw.value(), &meth) < 0 {
				gen.giFrameState = frameState
				return NULL
			}
			if meth.IsNULL() {
				goto throw_here
			}

			prev := ts.currentFrame
			frame.previous = prev
			ts.currentFrame = frame
			args := []Value{typ}
			if !val.IsNULL() {
				args = append(args, val)
				if !tb.IsNULL() {
					args = append(args, tb)
				}
			}
			ret = PyObject_CallFunctionObjArgs(ts, meth, args...)
			ts.currentFrame = prev
			frame.previous = nil
		}
		if ret.IsNULL() {
			return gen_throw_current_exception(ts, gen)
		}
		gen.giFrameState = frameState
		return ret
	}

throw_here:
	if gen_set_exception(ts, typ, val, tb) < 0 {
		gen.giFrameState = frameState
		return NULL
	}
	return gen_throw_current_exception(ts, gen)
}

// gen_throw is the generator's throw().
func gen_throw(ts *ThreadState, op Value, args []Value) Value {
	gen := _PyGen_CAST(op)
	var typ, tb, val Value

	if !_PyArg_CheckPositional(ts, "throw", len(args), 1, 3) {
		return NULL
	}
	if len(args) > 1 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"the (type, exc, tb) signature of throw() is deprecated, use the single-arg signature instead.",
			1) < 0 {
			return NULL
		}
	}
	typ = args[0]
	if len(args) == 3 {
		val = args[1]
		tb = args[2]
	} else if len(args) == 2 {
		val = args[1]
	}
	return _gen_throw(ts, gen, true, typ, val, tb)
}

// gen_iternext is the generator's __next__().
func gen_iternext(ts *ThreadState, self Value) Value {
	gen := _PyGen_CAST(self)
	var result Value
	if gen_send_ex(ts, gen, NULL, &result) == PYGEN_RETURN {
		if !Is(result, Py_None) {
			_PyGen_SetStopIterationValue(ts, result)
		}
		result = NULL
	}
	return result
}

// _PyGen_SetStopIterationValue sets StopIteration with the specified value.
// Value can be arbitrary object or NULL.
//
// Returns 0 if StopIteration is set and -1 if any other exception is set.
func _PyGen_SetStopIterationValue(ts *ThreadState, value Value) int {
	// Construct an exception instance manually with PyObject_CallOneArg()
	// but use PyErr_SetRaisedException() instead of PyErr_SetObject() as
	// PyErr_SetObject(exc_type, value) has a fast path when 'value' is a
	// tuple, where the value of the StopIteration exception would be set
	// to 'value[0]' instead of 'value'.
	var exc Value
	if value.IsNULL() {
		exc = PyObject_CallNoArgs(ts, typeValue(PyExc_StopIteration))
	} else {
		exc = PyObject_CallOneArg(ts, typeValue(PyExc_StopIteration), value)
	}
	if exc.IsNULL() {
		return -1
	}
	PyErr_SetRaisedException(ts, exc)
	return 0
}

// _PyGen_FetchStopIterationValue fetches the 'value' attribute of the
// StopIteration being raised, if any, otherwise sets *pvalue to None.
//
// Returns 0 if no exception or StopIteration is set. If any other
// exception is set, returns -1 and leaves pvalue unchanged.
func _PyGen_FetchStopIterationValue(ts *ThreadState, pvalue *Value) int {
	var value Value
	if PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
		exc := PyErr_GetRaisedException(ts)
		value = cast[PyStopIterationObject](exc.O).value
	} else if PyErr_Occurred(ts) != nil {
		return -1
	}
	if value.IsNULL() {
		value = Py_None
	}
	*pvalue = value
	return 0
}

// gen_repr is the generator's repr().
func gen_repr(ts *ThreadState, self Value) Value {
	gen := _PyGen_CAST(self)
	return PyUnicode_FromFormat(ts, "<generator object %S at %p>", gen.giQualname, self)
}

func gen_get_name(ts *ThreadState, self Value, closure any) Value {
	return _PyGen_CAST(self).giName
}

func gen_set_name(ts *ThreadState, self, value Value, closure any) int {
	op := _PyGen_CAST(self)
	// Not legal to del gen.gi_name or to set it to anything other than a
	// string object.
	if value.IsNULL() || !PyUnicode_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "__name__ must be set to a string object")
		return -1
	}
	op.giName = value
	return 0
}

func gen_get_qualname(ts *ThreadState, self Value, closure any) Value {
	return _PyGen_CAST(self).giQualname
}

func gen_set_qualname(ts *ThreadState, self, value Value, closure any) int {
	op := _PyGen_CAST(self)
	// Not legal to del gen.__qualname__ or to set it to anything other
	// than a string object.
	if value.IsNULL() || !PyUnicode_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "__qualname__ must be set to a string object")
		return -1
	}
	op.giQualname = value
	return 0
}

func gen_getyieldfrom(ts *ThreadState, gen Value, closure any) Value {
	yf := _PyGen_yf(_PyGen_CAST(gen))
	if yf.IsNULL() {
		return Py_None
	}
	genShown(yf)
	return yf
}

func gen_getrunning(ts *ThreadState, self Value, closure any) Value {
	return PyBool_FromLong(_PyGen_CAST(self).giFrameState == FRAME_EXECUTING)
}

func gen_getsuspended(ts *ThreadState, self Value, closure any) Value {
	return PyBool_FromLong(FRAME_STATE_SUSPENDED(_PyGen_CAST(self).giFrameState))
}

// frameStateString returns the state string of gen_getstate, cr_getstate
// and ag_getstate.
func frameStateString(frameState int8, created, suspended, running, closed *StrObject) Value {
	switch frameState {
	case FRAME_CREATED, FRAME_CREATED_RECORDED:
		return created.value()
	case FRAME_SUSPENDED, FRAME_SUSPENDED_YIELD_FROM, FRAME_SUSPENDED_YIELD_FROM_LOCKED:
		return suspended.value()
	case FRAME_EXECUTING:
		return running.value()
	default: // FRAME_CLEARED
		return closed.value()
	}
}

// gen_getstate is the generator's gi_state.
func gen_getstate(ts *ThreadState, self Value, closure any) Value {
	gen := _PyGen_CAST(self)
	return frameStateString(gen.giFrameState,
		_Py_ID.GEN_CREATED, _Py_ID.GEN_SUSPENDED, _Py_ID.GEN_RUNNING, _Py_ID.GEN_CLOSED)
}

// cr_getstate is the coroutine's cr_state.
func cr_getstate(ts *ThreadState, self Value, closure any) Value {
	gen := _PyGen_CAST(self)
	return frameStateString(gen.giFrameState,
		_Py_ID.CORO_CREATED, _Py_ID.CORO_SUSPENDED, _Py_ID.CORO_RUNNING, _Py_ID.CORO_CLOSED)
}

// ag_getstate is the async generator's ag_state.
func ag_getstate(ts *ThreadState, self Value, closure any) Value {
	gen := _PyGen_CAST(self)
	return frameStateString(gen.giFrameState,
		_Py_ID.AGEN_CREATED, _Py_ID.AGEN_SUSPENDED, _Py_ID.AGEN_RUNNING, _Py_ID.AGEN_CLOSED)
}

func _gen_getframe(ts *ThreadState, gen *PyGenObject, name string) Value {
	if PySys_Audit(ts, "object.__getattr__", valueOf(gen), name) < 0 {
		return NULL
	}
	if FRAME_STATE_FINISHED(gen.giFrameState) {
		return Py_None
	}
	f := _PyFrame_GetFrameObject(gen.iframe())
	if f == nil {
		return Py_None
	}
	if FRAME_STATE_SUSPENDED(gen.giFrameState) && !gen.giDetached {
		detachGenFrame(gen)
	}
	return valueOf(f)
}

func gen_getframe(ts *ThreadState, self Value, closure any) Value {
	return _gen_getframe(ts, _PyGen_CAST(self), "gi_frame")
}

func _gen_getcode(ts *ThreadState, gen *PyGenObject, name string) Value {
	if PySys_Audit(ts, "object.__getattr__", valueOf(gen), name) < 0 {
		return NULL
	}
	return _PyGen_GetCode(gen).value()
}

func gen_getcode(ts *ThreadState, self Value, closure any) Value {
	return _gen_getcode(ts, _PyGen_CAST(self), "gi_code")
}

// gen_sizeof is the generator's __sizeof__(): its frame's size, which
// CPython allocates with the generator.
func gen_sizeof(ts *ThreadState, op Value) Value {
	gen := _PyGen_CAST(op)
	res := Py_TYPE(op).TpBasicsize
	code := _PyGen_GetCode(gen)
	res += code.coFramesize * 8
	return MakeInt(int64(res))
}

const sizeof__doc__ = "gen.__sizeof__() -> size of gen in memory, in bytes"

// Generator frame storage in the same allocation as the generator. The
// capacities are the ones whose additions to PyGenObject exactly fill Go's
// small allocation size classes. A larger frame keeps a backing array of
// its own.
type pyGenObjectSlots3 struct {
	PyGenObject
	slots [3]Value
}
type pyGenObjectSlots5 struct {
	PyGenObject
	slots [5]Value
}
type pyGenObjectSlots7 struct {
	PyGenObject
	slots [7]Value
}
type pyGenObjectSlots9 struct {
	PyGenObject
	slots [9]Value
}
type pyGenObjectSlots13 struct {
	PyGenObject
	slots [13]Value
}
type pyGenObjectSlots17 struct {
	PyGenObject
	slots [17]Value
}
type pyGenObjectSlots21 struct {
	PyGenObject
	slots [21]Value
}
type pyGenObjectSlots25 struct {
	PyGenObject
	slots [25]Value
}
type pyGenObjectSlots33 struct {
	PyGenObject
	slots [33]Value
}
type pyGenObjectSlots45 struct {
	PyGenObject
	slots [45]Value
}
type pyGenObjectSlots65 struct {
	PyGenObject
	slots [65]Value
}

// make_gen returns a generator, coroutine or async generator of type t for
// a call of func, with a cleared frame.
func make_gen(t *TypeObject, fn *PyFunctionObject) *PyGenObject {
	gen := genAlloc(fn.funcCode.coFramesize)
	gen.init(t, fn)
	return gen
}

// genAlloc returns a generator with room for framesize registers, all of it
// zero.
func genAlloc(framesize int) *PyGenObject {
	var gen *PyGenObject
	switch {
	case framesize <= 3:
		x := &pyGenObjectSlots3{}
		gen = &x.PyGenObject
		gen.giIframe.localsplus = x.slots[:framesize]
		gen.giSize = 1
	case framesize <= 5:
		x := &pyGenObjectSlots5{}
		gen = &x.PyGenObject
		gen.giIframe.localsplus = x.slots[:framesize]
		gen.giSize = 2
	case framesize <= 7:
		x := &pyGenObjectSlots7{}
		gen = &x.PyGenObject
		gen.giIframe.localsplus = x.slots[:framesize]
		gen.giSize = 3
	case framesize <= 9:
		x := &pyGenObjectSlots9{}
		gen = &x.PyGenObject
		gen.giIframe.localsplus = x.slots[:framesize]
		gen.giSize = 4
	case framesize <= 13:
		x := &pyGenObjectSlots13{}
		gen = &x.PyGenObject
		gen.giIframe.localsplus = x.slots[:framesize]
		gen.giSize = 5
	case framesize <= 17:
		x := &pyGenObjectSlots17{}
		gen = &x.PyGenObject
		gen.giIframe.localsplus = x.slots[:framesize]
		gen.giSize = 6
	case framesize <= 21:
		x := &pyGenObjectSlots21{}
		gen = &x.PyGenObject
		gen.giIframe.localsplus = x.slots[:framesize]
		gen.giSize = 7
	case framesize <= 25:
		x := &pyGenObjectSlots25{}
		gen = &x.PyGenObject
		gen.giIframe.localsplus = x.slots[:framesize]
		gen.giSize = 8
	case framesize <= 33:
		x := &pyGenObjectSlots33{}
		gen = &x.PyGenObject
		gen.giIframe.localsplus = x.slots[:framesize]
		gen.giSize = 9
	case framesize <= 45:
		x := &pyGenObjectSlots45{}
		gen = &x.PyGenObject
		gen.giIframe.localsplus = x.slots[:framesize]
		gen.giSize = 10
	case framesize <= 65:
		x := &pyGenObjectSlots65{}
		gen = &x.PyGenObject
		gen.giIframe.localsplus = x.slots[:framesize]
		gen.giSize = 11
	default:
		gen = &PyGenObject{}
		gen.giIframe.localsplus = make([]Value, framesize)
	}
	return gen
}

// init fills the fields of gen that its frame does not have.
func (gen *PyGenObject) init(t *TypeObject, fn *PyFunctionObject) {
	// orochi: C fills the fields that its deallocator needs if binding the
	// arguments fails; the others are zero here.
	gen.Object = Object{ObType: t}
	gen.giFrameState = FRAME_CLEARED
	gen.giName = fn.funcName
	gen.giQualname = fn.funcQualname
}

// _Py_MakeCoro returns the generator, coroutine or async generator of a
// call of fn, whose code has one of their flags.
func _Py_MakeCoro(ts *ThreadState, fn *PyFunctionObject) Value {
	coroFlags := fn.funcCode.coFlags & (CO_GENERATOR | CO_COROUTINE | CO_ASYNC_GENERATOR)
	if coroFlags == CO_GENERATOR {
		gen := genTake(ts, fn.funcCode.coFramesize)
		if gen == nil {
			return valueOf(make_gen(&PyGen_Type, fn))
		}
		gen.init(&PyGen_Type, fn)
		return valueOf(gen)
	}
	if coroFlags == CO_ASYNC_GENERATOR {
		return valueOf(make_gen(&PyAsyncGen_Type, fn))
	}

	coro := genTake(ts, fn.funcCode.coFramesize)
	if coro != nil {
		coro.init(&PyCoro_Type, fn)
	} else {
		coro = make_gen(&PyCoro_Type, fn)
	}
	originDepth := ts.coroutineOriginTrackingDepth
	if originDepth != 0 {
		// orochi: the call makes the coroutine before its frame exists,
		// so the frame running is the caller's (CPython's
		// RETURN_GENERATOR runs in the coroutine's frame and starts from
		// the one before it).
		frame := _PyFrame_GetFirstComplete(ts.currentFrame)
		crOrigin := compute_cr_origin(ts, originDepth, frame)
		if crOrigin.IsNULL() {
			return NULL
		}
		coro.giOriginOrFinalizer = crOrigin
	}
	return valueOf(coro)
}

// makeGenerator returns the generator, coroutine or async generator of a
// call of fn with the arguments args (argcount positional ones, then the
// values of kwnames). orochi: CPython runs the function's frame up to its
// RETURN_GENERATOR instruction, which makes the generator and moves the
// frame into it; the call makes the generator here, binds the arguments in
// its own frame and runs the GET_ITER of a generator expression.
func makeGenerator(ts *ThreadState, fn *PyFunctionObject, locals Value, args []Value, argcount int, kwnames *TupleObject) Value {
	code := fn.funcCode
	genv := _Py_MakeCoro(ts, fn)
	if genv.IsNULL() {
		return NULL
	}
	gen := _PyGen_CAST(genv)
	genFrame := &gen.giIframe
	localsplus := genFrame.localsplus
	if !initializeLocalsSimple(fn, localsplus, args, argcount, kwnames) &&
		initialize_locals(ts, fn, localsplus, args, argcount, kwnames, nil) != 0 {
		return NULL
	}
	_PyFrame_Initialize(ts, genFrame, fn, locals, code, nil)
	_PyFrame_MakeCellsAndFreeVars(genFrame, code, fn)
	framestressPoisonFrame(genFrame)
	if code.coFirsttraceable > 1 && !genexpr_get_iter(ts, genFrame, code) {
		return NULL
	}
	// The frame waits at RETURN_GENERATOR and starts at the instruction
	// after it. orochi: C's waits at the POP_TOP after it, but raises the
	// exception of a throw() at RETURN_GENERATOR.
	genFrame.instrPtr = int(code.coFirsttraceable) - 1
	gen.giFrameState = FRAME_CREATED
	genFrame.setGenerator(gen)
	// orochi: tracked for finalization (finalize_asyncio.go), an async
	// generator when its hooks are initialized
	// (async_gen_init_hooks).
	if code.coFlags&CO_COROUTINE != 0 {
		if finalizable := codeGenFinalizable(code); finalizable || !coroutineAwaited(ts) {
			coroutineCreated(ts, gen, fn, finalizable)
		}
	} else if code.coFlags&CO_ASYNC_GENERATOR == 0 && codeGenFinalizable(code) {
		ts.interp.fin.trackYoung(ts, gen)
	}
	return genv
}

// genexpr_get_iter runs the instruction of a generator expression that
// comes before CPython's RETURN_GENERATOR: the GET_ITER, or GET_AITER, of
// its outermost iterable, which the argument .0 of the frame holds. It
// reports whether it succeeded.
//
// orochi: C runs it in the frame of the call, which is incomplete until its
// first RESUME that is not RESUME_AT_GEN_EXPR_START (_PyFrame_IsIncomplete):
// no traceback, f_back or sys._getframe() sees it. Here the frame, already
// the generator's own, is not linked while the instruction runs. The events
// of an error, which C reports for the incomplete frame, name its code.
func genexpr_get_iter(ts *ThreadState, frame *_PyInterpreterFrame, code *PyCodeObject) bool {
	in := &code.code[0]
	var iter Value
	if in.Op == bytecode.OpGetIter {
		iter = PyObject_GetIter(ts, frame.localsplus[in.B])
	} else {
		iter = _PyEval_GetAIter(ts, frame.localsplus[in.B])
	}
	if iter.IsNULL() {
		if ts.monitoringActive {
			ensureCodeInstrumentation(ts.interp, code)
			monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_RAISE, 0)
			monitoringFireCurrentException(ts, frame, PY_MONITORING_EVENT_PY_UNWIND, 0)
		}
		return false
	}
	frame.localsplus[in.A] = iter
	return true
}

// Coroutine Object

// PyCoroWrapper is a coroutine's __await__().
type PyCoroWrapper struct {
	Object
	cwCoroutine *PyCoroObject
}

// gen_is_coroutine reports whether o is a generator decorated with
// types.coroutine.
func gen_is_coroutine(o Value) bool {
	if PyGen_CheckExact(o) {
		code := _PyGen_GetCode(_PyGen_CAST(o))
		if code.coFlags&CO_ITERABLE_COROUTINE != 0 {
			return true
		}
	}
	return false
}

// coro_repr is the coroutine's repr().
func coro_repr(ts *ThreadState, self Value) Value {
	coro := _PyGen_CAST(self)
	if addr := coro.standInAddress(); addr != 0 {
		return PyUnicode_FromFormat(ts, "<coroutine object %S at %s>", coro.giQualname, fmt.Sprintf("0x%x", addr))
	}
	return PyUnicode_FromFormat(ts, "<coroutine object %S at %p>", coro.giQualname, self)
}

// coro_await is the coroutine's __await__().
func coro_await(ts *ThreadState, coro Value) Value {
	return valueOf(&PyCoroWrapper{Object: Object{ObType: &_PyCoroWrapper_Type}, cwCoroutine: _PyGen_CAST(coro)})
}

func cr_getframe(ts *ThreadState, coro Value, closure any) Value {
	return _gen_getframe(ts, _PyGen_CAST(coro), "cr_frame")
}

func cr_getcode(ts *ThreadState, coro Value, closure any) Value {
	return _gen_getcode(ts, _PyGen_CAST(coro), "cr_code")
}

const (
	coro_send_doc  = "send(arg) -> send 'arg' into coroutine,\nreturn next iterated value or raise StopIteration."
	coro_throw_doc = "throw(value)\nthrow(type[,value[,traceback]])\n\nRaise exception in coroutine, return next iterated value or raise\nStopIteration.\nthe (type, val, tb) signature is deprecated, \nand may be removed in a future version of Python."
	coro_close_doc = "close() -> raise GeneratorExit inside coroutine."
)

func coro_wrapper_iternext(ts *ThreadState, self Value) Value {
	return gen_iternext(ts, valueOf(cast[PyCoroWrapper](self.O).cwCoroutine))
}

func coro_wrapper_send(ts *ThreadState, self, arg Value) Value {
	return gen_send(ts, valueOf(cast[PyCoroWrapper](self.O).cwCoroutine), arg)
}

func coro_wrapper_throw(ts *ThreadState, self Value, args []Value) Value {
	return gen_throw(ts, valueOf(cast[PyCoroWrapper](self.O).cwCoroutine), args)
}

func coro_wrapper_close(ts *ThreadState, self Value) Value {
	return gen_close(ts, valueOf(cast[PyCoroWrapper](self.O).cwCoroutine))
}

// compute_cr_origin returns the origin of a coroutine made in
// currentFrame: the (filename, line, name) of origin_depth frames.
func compute_cr_origin(ts *ThreadState, originDepth int, currentFrame *_PyInterpreterFrame) Value {
	frame := currentFrame
	// First count how many frames we have
	frameCount := 0
	for ; frame != nil && frameCount < originDepth; frameCount++ {
		frame = _PyFrame_GetFirstComplete(frame.previous)
	}

	// Now collect them
	crOrigin := make([]Value, frameCount)
	frame = currentFrame
	for i := 0; i < frameCount; i++ {
		code := _PyFrame_GetCode(frame)
		line := PyUnstable_InterpreterFrame_GetLine(frame)
		crOrigin[i] = PyTuple_Pack(code.coFilename.value(), MakeInt(int64(line)), code.coName.value())
		frame = _PyFrame_GetFirstComplete(frame.previous)
	}
	return tupleFromSlice(crOrigin).value()
}

// PyUnstable_InterpreterFrame_GetLine returns the line that frame runs.
func PyUnstable_InterpreterFrame_GetLine(frame *_PyInterpreterFrame) int {
	return codeLine(_PyFrame_GetCode(frame), _PyInterpreterFrame_LASTI(frame))
}

func init() {
	genGetset := func(kind string) []PyGetSetDef {
		return []PyGetSetDef{
			{Name: "__name__", Get: gen_get_name, Set: gen_set_name, Doc: "name of the " + kind},
			{Name: "__qualname__", Get: gen_get_qualname, Set: gen_set_qualname, Doc: "qualified name of the " + kind},
		}
	}
	PyGen_Type = TypeObject{
		TpName:           "generator",
		TpBasicsize:      152,
		TpItemsize:       8,
		PyAsyncMethods:   PyAsyncMethods{AmSend: PyGen_am_send},
		TpRepr:           gen_repr,
		TpGetattro:       PyObject_GenericGetAttr,
		TpFlags:          Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpWeaklistoffset: 16,
		TpIter:           PyObject_SelfIter,
		TpIternext:       gen_iternext,
		fastIter:         fastIterGen,
		TpMethods: []PyMethodDef{
			{MlName: "send", MlMeth: methO(gen_send), MlFlags: METH_O, MlDoc: send_doc},
			{MlName: "throw", MlMeth: methFastcall(gen_throw), MlFlags: METH_FASTCALL, MlDoc: throw_doc},
			{MlName: "close", MlMeth: methNoargs(gen_close), MlFlags: METH_NOARGS, MlDoc: close_doc},
			{MlName: "__sizeof__", MlMeth: methNoargs(gen_sizeof), MlFlags: METH_NOARGS, MlDoc: sizeof__doc__},
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: "generators are generic over the types of their yield, send, and return values"},
		},
		TpGetset: append(genGetset("generator"),
			PyGetSetDef{Name: "gi_yieldfrom", Get: gen_getyieldfrom, Doc: "object being iterated by yield from, or None"},
			PyGetSetDef{Name: "gi_running", Get: gen_getrunning},
			PyGetSetDef{Name: "gi_frame", Get: gen_getframe},
			PyGetSetDef{Name: "gi_suspended", Get: gen_getsuspended},
			PyGetSetDef{Name: "gi_code", Get: gen_getcode},
			PyGetSetDef{Name: "gi_state", Get: gen_getstate, Doc: "state of the generator"},
		),
		TpFinalize: _PyGen_Finalize,
		layout:     layoutOfWeak(0, func(o *PyGenObject) **weakrefList { return &o.giWeakreflist }),
	}
	PyCoro_Type = TypeObject{
		TpName:           "coroutine",
		TpBasicsize:      152,
		TpItemsize:       8,
		PyAsyncMethods:   PyAsyncMethods{AmAwait: coro_await, AmSend: PyGen_am_send},
		TpRepr:           coro_repr,
		TpGetattro:       PyObject_GenericGetAttr,
		TpFlags:          Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpWeaklistoffset: 16,
		TpMethods: []PyMethodDef{
			{MlName: "send", MlMeth: methO(gen_send), MlFlags: METH_O, MlDoc: coro_send_doc},
			{MlName: "throw", MlMeth: methFastcall(gen_throw), MlFlags: METH_FASTCALL, MlDoc: coro_throw_doc},
			{MlName: "close", MlMeth: methNoargs(gen_close), MlFlags: METH_NOARGS, MlDoc: coro_close_doc},
			{MlName: "__sizeof__", MlMeth: methNoargs(gen_sizeof), MlFlags: METH_NOARGS, MlDoc: sizeof__doc__},
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: "coroutines are generic over the types of their yield, send, and return values"},
		},
		TpMembers: []PyMemberDef{
			readonlyValueMember("cr_origin", func(c *PyGenObject) Value {
				if c.giOriginOrFinalizer.IsNULL() {
					return Py_None
				}
				return c.giOriginOrFinalizer
			}),
		},
		TpGetset: append(genGetset("coroutine"),
			PyGetSetDef{Name: "cr_await", Get: gen_getyieldfrom, Doc: "object being awaited on, or None"},
			PyGetSetDef{Name: "cr_running", Get: gen_getrunning},
			PyGetSetDef{Name: "cr_frame", Get: cr_getframe},
			PyGetSetDef{Name: "cr_code", Get: cr_getcode},
			PyGetSetDef{Name: "cr_suspended", Get: gen_getsuspended},
			PyGetSetDef{Name: "cr_state", Get: cr_getstate, Doc: "state of the coroutine"},
		),
		TpFinalize: _PyGen_Finalize,
		layout:     layoutOfWeak(0, func(o *PyGenObject) **weakrefList { return &o.giWeakreflist }),
	}
	_PyCoroWrapper_Type = TypeObject{
		TpName:      "coroutine_wrapper",
		TpBasicsize: 24,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpDoc:       "A wrapper object implementing __await__ for coroutines.",
		TpIter:      PyObject_SelfIter,
		TpIternext:  coro_wrapper_iternext,
		TpMethods: []PyMethodDef{
			{MlName: "send", MlMeth: methO(coro_wrapper_send), MlFlags: METH_O, MlDoc: coro_send_doc},
			{MlName: "throw", MlMeth: methFastcall(coro_wrapper_throw), MlFlags: METH_FASTCALL, MlDoc: coro_throw_doc},
			{MlName: "close", MlMeth: methNoargs(coro_wrapper_close), MlFlags: METH_NOARGS, MlDoc: coro_close_doc},
		},
		layout: layoutOf[PyCoroWrapper](0),
	}
	PyAsyncGen_Type = TypeObject{
		TpName:           "async_generator",
		TpBasicsize:      152,
		TpItemsize:       8,
		PyAsyncMethods:   PyAsyncMethods{AmAiter: PyObject_SelfIter, AmAnext: async_gen_anext, AmSend: PyGen_am_send},
		TpRepr:           async_gen_repr,
		TpGetattro:       PyObject_GenericGetAttr,
		TpFlags:          Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpWeaklistoffset: 16,
		TpMethods: []PyMethodDef{
			{MlName: "asend", MlMeth: methO(async_gen_asend), MlFlags: METH_O, MlDoc: async_asend_doc},
			{MlName: "athrow", MlMeth: methVarargs(async_gen_athrow), MlFlags: METH_VARARGS, MlDoc: async_athrow_doc},
			{MlName: "aclose", MlMeth: methNoargs(async_gen_aclose), MlFlags: METH_NOARGS, MlDoc: async_aclose_doc},
			{MlName: "__sizeof__", MlMeth: methNoargs(gen_sizeof), MlFlags: METH_NOARGS, MlDoc: sizeof__doc__},
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: "async generators are generic over the types of their yield and send values"},
		},
		TpMembers: []PyMemberDef{
			readonlyValueMember("ag_running", func(ag *PyGenObject) Value { return PyBool_FromLong(ag.giRunningAsync) }),
		},
		TpGetset: append(genGetset("async generator"),
			PyGetSetDef{Name: "ag_await", Get: gen_getyieldfrom, Doc: "object being awaited on, or None"},
			PyGetSetDef{Name: "ag_frame", Get: ag_getframe},
			PyGetSetDef{Name: "ag_code", Get: ag_getcode},
			PyGetSetDef{Name: "ag_suspended", Get: gen_getsuspended},
			PyGetSetDef{Name: "ag_state", Get: ag_getstate, Doc: "state of the async generator"},
		),
		TpFinalize: _PyGen_Finalize,
		layout:     layoutOfWeak(0, func(o *PyGenObject) **weakrefList { return &o.giWeakreflist }),
	}
	_PyAsyncGenASend_Type = TypeObject{
		TpName:         "async_generator_asend",
		TpBasicsize:    40,
		PyAsyncMethods: PyAsyncMethods{AmAwait: PyObject_SelfIter, AmSend: _PyAsyncGenASend_Send},
		TpGetattro:     PyObject_GenericGetAttr,
		TpFlags:        Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:         PyObject_SelfIter,
		TpIternext:     async_gen_asend_iternext,
		TpMethods: []PyMethodDef{
			{MlName: "send", MlMeth: methO(async_gen_asend_send), MlFlags: METH_O, MlDoc: send_doc},
			{MlName: "throw", MlMeth: methFastcall(async_gen_asend_throw), MlFlags: METH_FASTCALL, MlDoc: throw_doc},
			{MlName: "close", MlMeth: methNoargs(async_gen_asend_close), MlFlags: METH_NOARGS, MlDoc: close_doc},
		},
		TpFinalize: async_gen_asend_finalize,
		layout:     layoutOf[PyAsyncGenASend](0),
	}
	_PyAsyncGenWrappedValue_Type = TypeObject{
		TpName:      "async_generator_wrapped_value",
		TpBasicsize: 24,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		layout:      layoutOf[_PyAsyncGenWrappedValue](0),
	}
	_PyAsyncGenAThrow_Type = TypeObject{
		TpName:         "async_generator_athrow",
		TpBasicsize:    56, // sizeof(PyAsyncGenAThrow)
		PyAsyncMethods: PyAsyncMethods{AmAwait: PyObject_SelfIter},
		TpGetattro:     PyObject_GenericGetAttr,
		TpFlags:        Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:         PyObject_SelfIter,
		TpIternext:     async_gen_athrow_iternext,
		TpMethods: []PyMethodDef{
			{MlName: "send", MlMeth: methO(async_gen_athrow_send), MlFlags: METH_O, MlDoc: send_doc},
			{MlName: "throw", MlMeth: methFastcall(async_gen_athrow_throw), MlFlags: METH_FASTCALL, MlDoc: throw_doc},
			{MlName: "close", MlMeth: methNoargs(async_gen_athrow_close), MlFlags: METH_NOARGS, MlDoc: close_doc},
		},
		TpFinalize: async_gen_athrow_finalize,
		layout:     layoutOf[PyAsyncGenAThrow](0),
	}
	registerStaticType(&PyGen_Type)
	registerStaticType(&PyCoro_Type)
	registerStaticType(&_PyCoroWrapper_Type)
	registerStaticType(&PyAsyncGen_Type)
	registerStaticType(&_PyAsyncGenASend_Type)
	registerStaticType(&_PyAsyncGenWrappedValue_Type)
	registerStaticType(&_PyAsyncGenAThrow_Type)
}

// ========= Asynchronous Generators =========

// AwaitableState is the state of an asend() or athrow() awaitable.
type AwaitableState int

const (
	AWAITABLE_STATE_INIT   AwaitableState = iota // new awaitable, has not yet been iterated
	AWAITABLE_STATE_ITER                         // being iterated
	AWAITABLE_STATE_CLOSED                       // closed
)

// PyAsyncGenASend is the awaitable of agen.__anext__() and agen.asend().
type PyAsyncGenASend struct {
	Object
	agsGen *PyAsyncGenObject

	// Can be NULL, when in the __anext__() mode (equivalent of
	// "asend(None)")
	agsSendval Value

	agsState AwaitableState
}

// PyAsyncGenAThrow is the awaitable of agen.athrow() and agen.aclose().
type PyAsyncGenAThrow struct {
	Object
	agtGen *PyAsyncGenObject

	// Can be NULL, when in the "aclose()" mode (equivalent of
	// "athrow(GeneratorExit)")
	agtTyp Value
	agtTb  Value
	agtVal Value

	agtState AwaitableState
}

// _PyAsyncGenWrappedValue is a value that an async generator yields
// (CALL_INTRINSIC_1 INTRINSIC_ASYNC_GEN_WRAP wraps it before the yield).
type _PyAsyncGenWrappedValue struct {
	Object
	agwVal Value
}

var (
	_PyAsyncGenASend_Type        TypeObject
	_PyAsyncGenAThrow_Type       TypeObject
	_PyAsyncGenWrappedValue_Type TypeObject
)

func _PyAsyncGenWrappedValue_CheckExact(o Value) bool {
	return Py_IS_TYPE(o, &_PyAsyncGenWrappedValue_Type)
}

// PyAsyncGenASend_CheckExact reports whether o is an asend() awaitable.
func PyAsyncGenASend_CheckExact(o Value) bool { return Py_IS_TYPE(o, &_PyAsyncGenASend_Type) }

func async_gen_repr(ts *ThreadState, self Value) Value {
	o := _PyGen_CAST(self)
	return PyUnicode_FromFormat(ts, "<async_generator object %S at %p>", o.giQualname, self)
}

// async_gen_init_hooks calls sys.set_asyncgen_hooks()'s firstiter with o
// the first time o is iterated, and keeps the finalizer. It returns 1 on
// error.
func async_gen_init_hooks(ts *ThreadState, o *PyAsyncGenObject) int {
	if o.giHooksInited {
		return 0
	}

	o.giHooksInited = true
	// orochi: the async generator joins those that need a finalizer once a
	// collection finds them unfinished. Before, it has not started and has
	// no finalizer hook, and _PyGen_Finalize does nothing to it, so one that
	// is never iterated needs none (codeGenFinalizable).
	ts.interp.fin.trackYoung(ts, o)

	finalizer := ts.asyncGenFinalizer
	if !finalizer.IsNULL() {
		o.giOriginOrFinalizer = finalizer
	}

	firstiter := ts.asyncGenFirstiter
	if !firstiter.IsNULL() {
		res := PyObject_CallOneArg(ts, firstiter, valueOf(o))
		if res.IsNULL() {
			return 1
		}
	}

	return 0
}

func async_gen_anext(ts *ThreadState, self Value) Value {
	ag := _PyGen_CAST(self)
	if async_gen_init_hooks(ts, ag) != 0 {
		return NULL
	}
	return trackAwaitable(ts, async_gen_asend_new(ag, NULL))
}

func async_gen_asend(ts *ThreadState, op, arg Value) Value {
	o := _PyGen_CAST(op)
	if async_gen_init_hooks(ts, o) != 0 {
		return NULL
	}
	return trackAwaitable(ts, async_gen_asend_new(o, arg))
}

func async_gen_aclose(ts *ThreadState, op Value) Value {
	o := _PyGen_CAST(op)
	if async_gen_init_hooks(ts, o) != 0 {
		return NULL
	}
	return trackAwaitable(ts, async_gen_athrow_new(ts, o, nil))
}

func async_gen_athrow(ts *ThreadState, op Value, args *TupleObject) Value {
	o := _PyGen_CAST(op)
	if PyTuple_GET_SIZE(args) > 1 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"the (type, exc, tb) signature of athrow() is deprecated, use the single-arg signature instead.",
			1) < 0 {
			return NULL
		}
	}
	if async_gen_init_hooks(ts, o) != 0 {
		return NULL
	}
	return trackAwaitable(ts, async_gen_athrow_new(ts, o, args))
}

func ag_getframe(ts *ThreadState, ag Value, closure any) Value {
	return _gen_getframe(ts, _PyGen_CAST(ag), "ag_frame")
}

func ag_getcode(ts *ThreadState, gen Value, closure any) Value {
	return _gen_getcode(ts, _PyGen_CAST(gen), "ag_code")
}

const (
	async_aclose_doc = "aclose() -> raise GeneratorExit inside generator."
	async_asend_doc  = "asend(v) -> send 'v' in generator."
	async_athrow_doc = "athrow(value)\nathrow(type[,value[,tb]])\n\nraise exception in generator.\nthe (type, val, tb) signature is deprecated, \nand may be removed in a future version of Python."
)

// async_gen_unwrap_value turns what the async generator gen gave back
// into what its awaitable gives: a yielded value becomes StopIteration
// with the value, and the end of gen StopAsyncIteration.
func async_gen_unwrap_value(ts *ThreadState, gen *PyAsyncGenObject, result Value) Value {
	if result.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetNone(ts, PyExc_StopAsyncIteration)
		}

		if PyErr_ExceptionMatches(ts, PyExc_StopAsyncIteration) ||
			PyErr_ExceptionMatches(ts, PyExc_GeneratorExit) {
			gen.giClosed = true
		}

		gen.giRunningAsync = false
		if FRAME_STATE_FINISHED(gen.giFrameState) {
			asyncgenFinished(ts, gen)
		}
		return NULL
	}

	if _PyAsyncGenWrappedValue_CheckExact(result) {
		// async yield
		_PyGen_SetStopIterationValue(ts, cast[_PyAsyncGenWrappedValue](result.O).agwVal)
		gen.giRunningAsync = false
		return NULL
	}

	return result
}

// ---------- Async Generator ASend Awaitable ------------

func async_gen_asend_send(ts *ThreadState, self, arg Value) Value {
	o := cast[PyAsyncGenASend](self.O)
	result, ran := async_gen_asend_resume(ts, o, arg)
	if !ran {
		return NULL
	}
	return async_gen_asend_result(ts, o, result)
}

// async_gen_asend_resume is the first part of async_gen_asend_send: it runs
// the async generator of o to its next yield, await or end. ran is false, with
// an exception set, when the awaitable cannot run.
func async_gen_asend_resume(ts *ThreadState, o *PyAsyncGenASend, arg Value) (result Value, ran bool) {
	if o.agsState == AWAITABLE_STATE_CLOSED {
		PyErr_SetString(ts, PyExc_RuntimeError, "cannot reuse already awaited __anext__()/asend()")
		return NULL, false
	}

	if o.agsState == AWAITABLE_STATE_INIT {
		if o.agsGen.giRunningAsync {
			o.agsState = AWAITABLE_STATE_CLOSED
			PyErr_SetString(ts, PyExc_RuntimeError, "anext(): asynchronous generator is already running")
			return NULL, false
		}

		if arg.IsNULL() || Is(arg, Py_None) {
			arg = o.agsSendval
		}
		o.agsState = AWAITABLE_STATE_ITER
	}

	o.agsGen.giRunningAsync = true
	return gen_send(ts, valueOf(o.agsGen), arg), true
}

// async_gen_asend_result is the second part: what the awaitable gives for
// result, which the async generator gave.
func async_gen_asend_result(ts *ThreadState, o *PyAsyncGenASend, result Value) Value {
	result = async_gen_unwrap_value(ts, o.agsGen, result)

	if result.IsNULL() {
		o.agsState = AWAITABLE_STATE_CLOSED
	}

	return result
}

func async_gen_asend_iternext(ts *ThreadState, ags Value) Value {
	return async_gen_asend_send(ts, ags, NULL)
}

// _PyAsyncGenASend_Send is the am_send of an asend() awaitable.
//
// orochi: a value that the async generator yields is the result itself. C
// makes the StopIteration of the awaitable with it and unpacks that at once.
func _PyAsyncGenASend_Send(ts *ThreadState, iter, arg Value, result *Value) PySendResult {
	o := cast[PyAsyncGenASend](iter.O)
	res, ran := async_gen_asend_resume(ts, o, arg)
	if !ran {
		return PYGEN_ERROR
	}
	if !res.IsNULL() && _PyAsyncGenWrappedValue_CheckExact(res) {
		*result = cast[_PyAsyncGenWrappedValue](res.O).agwVal
		o.agsGen.giRunningAsync = false
		o.agsState = AWAITABLE_STATE_CLOSED
		return PYGEN_RETURN
	}
	*result = async_gen_asend_result(ts, o, res)
	if !result.IsNULL() {
		return PYGEN_NEXT
	}
	if _PyGen_FetchStopIterationValue(ts, result) == 0 {
		return PYGEN_RETURN
	}
	return PYGEN_ERROR
}

func async_gen_asend_throw(ts *ThreadState, self Value, args []Value) Value {
	o := cast[PyAsyncGenASend](self.O)

	if o.agsState == AWAITABLE_STATE_CLOSED {
		PyErr_SetString(ts, PyExc_RuntimeError, "cannot reuse already awaited __anext__()/asend()")
		return NULL
	}

	if o.agsState == AWAITABLE_STATE_INIT {
		if o.agsGen.giRunningAsync {
			o.agsState = AWAITABLE_STATE_CLOSED
			PyErr_SetString(ts, PyExc_RuntimeError, "anext(): asynchronous generator is already running")
			return NULL
		}

		o.agsState = AWAITABLE_STATE_ITER
		o.agsGen.giRunningAsync = true
	}

	result := gen_throw(ts, valueOf(o.agsGen), args)
	result = async_gen_unwrap_value(ts, o.agsGen, result)

	if result.IsNULL() {
		o.agsGen.giRunningAsync = false
		o.agsState = AWAITABLE_STATE_CLOSED
	}

	return result
}

func async_gen_asend_close(ts *ThreadState, self Value) Value {
	o := cast[PyAsyncGenASend](self.O)
	if o.agsState == AWAITABLE_STATE_CLOSED {
		return Py_None
	}

	result := async_gen_asend_throw(ts, self, []Value{typeValue(PyExc_GeneratorExit)})
	if result.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_StopIteration) ||
			PyErr_ExceptionMatches(ts, PyExc_StopAsyncIteration) ||
			PyErr_ExceptionMatches(ts, PyExc_GeneratorExit) {
			PyErr_Clear(ts)
			return Py_None
		}
		return result
	}

	PyErr_SetString(ts, PyExc_RuntimeError, "coroutine ignored GeneratorExit")
	return NULL
}

func async_gen_asend_finalize(ts *ThreadState, self Value) {
	ags := cast[PyAsyncGenASend](self.O)
	if ags.agsState == AWAITABLE_STATE_INIT {
		_PyErr_WarnUnawaitedAgenMethod(ts, ags.agsGen, _Py_ID.asend.value())
	}
}

func async_gen_asend_new(gen *PyAsyncGenObject, sendval Value) Value {
	ags := &PyAsyncGenASend{Object: Object{ObType: &_PyAsyncGenASend_Type}}
	ags.agsGen = gen
	ags.agsSendval = sendval
	ags.agsState = AWAITABLE_STATE_INIT
	return valueOf(ags)
}

// ---------- Async Generator Value Wrapper ------------

// _PyAsyncGenValueWrapperNew wraps val, a value that an async generator
// yields.
func _PyAsyncGenValueWrapperNew(ts *ThreadState, val Value) Value {
	o := &_PyAsyncGenWrappedValue{Object: Object{ObType: &_PyAsyncGenWrappedValue_Type}}
	o.agwVal = val
	return valueOf(o)
}

// ---------- Async Generator AThrow awaitable ------------

func async_gen_athrow_send(ts *ThreadState, self, arg Value) Value {
	o := cast[PyAsyncGenAThrow](self.O)
	gen := o.agtGen
	var retval Value

	if o.agtState == AWAITABLE_STATE_CLOSED {
		PyErr_SetString(ts, PyExc_RuntimeError, "cannot reuse already awaited aclose()/athrow()")
		return NULL
	}

	if FRAME_STATE_FINISHED(gen.giFrameState) {
		o.agtState = AWAITABLE_STATE_CLOSED
		PyErr_SetNone(ts, PyExc_StopIteration)
		return NULL
	}

	if o.agtState == AWAITABLE_STATE_INIT {
		if o.agtGen.giRunningAsync {
			o.agtState = AWAITABLE_STATE_CLOSED
			if o.agtTyp.IsNULL() {
				PyErr_SetString(ts, PyExc_RuntimeError, "aclose(): asynchronous generator is already running")
			} else {
				PyErr_SetString(ts, PyExc_RuntimeError, "athrow(): asynchronous generator is already running")
			}
			return NULL
		}

		if o.agtGen.giClosed {
			o.agtState = AWAITABLE_STATE_CLOSED
			PyErr_SetNone(ts, PyExc_StopAsyncIteration)
			return NULL
		}

		if !Is(arg, Py_None) {
			PyErr_SetString(ts, PyExc_RuntimeError, NON_INIT_CORO_MSG)
			return NULL
		}

		o.agtState = AWAITABLE_STATE_ITER
		o.agtGen.giRunningAsync = true

		if o.agtTyp.IsNULL() {
			// aclose() mode
			o.agtGen.giClosed = true

			retval = _gen_throw(ts, gen,
				false, // Do not close generator when PyExc_GeneratorExit is passed
				typeValue(PyExc_GeneratorExit), NULL, NULL)

			if !retval.IsNULL() && _PyAsyncGenWrappedValue_CheckExact(retval) {
				goto yield_close
			}
		} else {
			retval = _gen_throw(ts, gen,
				false, // Do not close generator when PyExc_GeneratorExit is passed
				o.agtTyp, o.agtVal, o.agtTb)
			retval = async_gen_unwrap_value(ts, o.agtGen, retval)
		}
		if retval.IsNULL() {
			goto check_error
		}
		return retval
	}

	retval = gen_send(ts, valueOf(gen), arg)
	if !o.agtTyp.IsNULL() {
		return async_gen_unwrap_value(ts, o.agtGen, retval)
	}
	// aclose() mode
	if !retval.IsNULL() {
		if _PyAsyncGenWrappedValue_CheckExact(retval) {
			goto yield_close
		}
		return retval
	}
	goto check_error

yield_close:
	o.agtGen.giRunningAsync = false
	o.agtState = AWAITABLE_STATE_CLOSED
	PyErr_SetString(ts, PyExc_RuntimeError, ASYNC_GEN_IGNORED_EXIT_MSG)
	return NULL

check_error:
	o.agtGen.giRunningAsync = false
	o.agtState = AWAITABLE_STATE_CLOSED
	if FRAME_STATE_FINISHED(gen.giFrameState) {
		asyncgenFinished(ts, gen)
	}
	if PyErr_ExceptionMatches(ts, PyExc_StopAsyncIteration) ||
		PyErr_ExceptionMatches(ts, PyExc_GeneratorExit) {
		if o.agtTyp.IsNULL() {
			// when aclose() is called we don't want to propagate
			// StopAsyncIteration or GeneratorExit; just raise
			// StopIteration, signalling that this 'aclose()' await is
			// done.
			PyErr_Clear(ts)
			PyErr_SetNone(ts, PyExc_StopIteration)
		}
	}
	return NULL
}

func async_gen_athrow_throw(ts *ThreadState, self Value, args []Value) Value {
	o := cast[PyAsyncGenAThrow](self.O)

	if o.agtState == AWAITABLE_STATE_CLOSED {
		PyErr_SetString(ts, PyExc_RuntimeError, "cannot reuse already awaited aclose()/athrow()")
		return NULL
	}

	if o.agtState == AWAITABLE_STATE_INIT {
		if o.agtGen.giRunningAsync {
			o.agtState = AWAITABLE_STATE_CLOSED
			if o.agtTyp.IsNULL() {
				PyErr_SetString(ts, PyExc_RuntimeError, "aclose(): asynchronous generator is already running")
			} else {
				PyErr_SetString(ts, PyExc_RuntimeError, "athrow(): asynchronous generator is already running")
			}
			return NULL
		}

		o.agtState = AWAITABLE_STATE_ITER
		o.agtGen.giRunningAsync = true
	}

	retval := gen_throw(ts, valueOf(o.agtGen), args)
	if !o.agtTyp.IsNULL() {
		retval = async_gen_unwrap_value(ts, o.agtGen, retval)
		if retval.IsNULL() {
			o.agtGen.giRunningAsync = false
			o.agtState = AWAITABLE_STATE_CLOSED
		}
		return retval
	}
	// aclose() mode
	if !retval.IsNULL() && _PyAsyncGenWrappedValue_CheckExact(retval) {
		o.agtGen.giRunningAsync = false
		o.agtState = AWAITABLE_STATE_CLOSED
		PyErr_SetString(ts, PyExc_RuntimeError, ASYNC_GEN_IGNORED_EXIT_MSG)
		return NULL
	}
	if retval.IsNULL() {
		o.agtGen.giRunningAsync = false
		o.agtState = AWAITABLE_STATE_CLOSED
		if FRAME_STATE_FINISHED(o.agtGen.giFrameState) {
			asyncgenFinished(ts, o.agtGen)
		}
	}
	if PyErr_ExceptionMatches(ts, PyExc_StopAsyncIteration) ||
		PyErr_ExceptionMatches(ts, PyExc_GeneratorExit) {
		// when aclose() is called we don't want to propagate
		// StopAsyncIteration or GeneratorExit; just raise StopIteration,
		// signalling that this 'aclose()' await is done.
		PyErr_Clear(ts)
		PyErr_SetNone(ts, PyExc_StopIteration)
	}
	return retval
}

func async_gen_athrow_iternext(ts *ThreadState, agt Value) Value {
	return async_gen_athrow_send(ts, agt, Py_None)
}

func async_gen_athrow_close(ts *ThreadState, self Value) Value {
	agt := cast[PyAsyncGenAThrow](self.O)
	if agt.agtState == AWAITABLE_STATE_CLOSED {
		return Py_None
	}
	result := async_gen_athrow_throw(ts, self, []Value{typeValue(PyExc_GeneratorExit)})
	if result.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_StopIteration) ||
			PyErr_ExceptionMatches(ts, PyExc_StopAsyncIteration) ||
			PyErr_ExceptionMatches(ts, PyExc_GeneratorExit) {
			PyErr_Clear(ts)
			return Py_None
		}
		return result
	}
	PyErr_SetString(ts, PyExc_RuntimeError, "coroutine ignored GeneratorExit")
	return NULL
}

func async_gen_athrow_finalize(ts *ThreadState, op Value) {
	o := cast[PyAsyncGenAThrow](op.O)
	if o.agtState == AWAITABLE_STATE_INIT {
		method := _Py_ID.aclose.value()
		if !o.agtTyp.IsNULL() {
			method = _Py_ID.athrow.value()
		}
		_PyErr_WarnUnawaitedAgenMethod(ts, o.agtGen, method)
	}
}

func async_gen_athrow_new(ts *ThreadState, gen *PyAsyncGenObject, args *TupleObject) Value {
	var typ, val, tb Value
	if args != nil && !PyArg_UnpackTuple(ts, args, "athrow", 1, 3, &typ, &val, &tb) {
		return NULL
	}

	o := &PyAsyncGenAThrow{Object: Object{ObType: &_PyAsyncGenAThrow_Type}}
	o.agtGen = gen
	o.agtTyp = typ
	o.agtTb = tb
	o.agtVal = val
	o.agtState = AWAITABLE_STATE_INIT
	return valueOf(o)
}

// _PyCoro_GetAwaitableIter returns an awaitable for o:
//   - o if o is a coroutine-object;
//   - type(o)->tp_as_async->am_await(o)
//
// Raises a TypeError if it's not possible to return an awaitable and
// returns NULL.
func _PyCoro_GetAwaitableIter(ts *ThreadState, o Value) Value {
	var getter unaryfunc
	var ot *TypeObject

	if PyCoro_CheckExact(o) || gen_is_coroutine(o) {
		/* 'o' is a coroutine. */
		return o
	}

	ot = Py_TYPE(o)
	// orochi: tp_as_async is part of the type object.
	getter = ot.AmAwait
	if getter != nil {
		res := getter(ts, o)
		if !res.IsNULL() {
			if PyCoro_CheckExact(res) || gen_is_coroutine(res) {
				/* __await__ must return an *iterator*, not
				   a coroutine or another awaitable (see PEP 492) */
				PyErr_Format(ts, PyExc_TypeError,
					"%T.__await__() must return an iterator, not coroutine", o)
				res = NULL
			} else if !PyIter_Check(res) {
				PyErr_Format(ts, PyExc_TypeError,
					"%T.__await__() must return an iterator, not %T", o, res)
				res = NULL
			}
		}
		return res
	}

	PyErr_Format(ts, PyExc_TypeError,
		"'%.100s' object can't be awaited",
		ot.TpName)
	return NULL
}
