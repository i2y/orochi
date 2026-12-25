// Translates Objects/iterobject.c of CPython 3.15.3: the sequence and
// callable iterators, and the awaitable of anext() with a default.

package vm

import "math"

// seqiterobject is the iterator of a sequence that has __getitem__ but no
// __iter__.
type seqiterobject struct {
	Object
	itIndex int   // -1 when iterator is exhausted
	itSeq   Value // set to NULL when iterator is exhausted
}

// PySeqIter_Type is the type of the sequence iterators.
var PySeqIter_Type TypeObject

// PySeqIter_New returns an iterator over the sequence seq.
func PySeqIter_New(ts *ThreadState, seq Value) Value {
	if !PySequence_Check(seq) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return valueOf(&seqiterobject{Object: Object{ObType: &PySeqIter_Type}, itSeq: seq})
}

// iter_iternext returns seq[index] and advances, ending at IndexError or
// StopIteration.
func iter_iternext(ts *ThreadState, iterator Value) Value {
	it := cast[seqiterobject](iterator.O)
	index := it.itIndex
	if index < 0 {
		return NULL
	}
	seq := it.itSeq
	if seq.IsNULL() {
		return NULL
	}
	if index == math.MaxInt {
		PyErr_SetString(ts, PyExc_OverflowError, "iter index too large")
		return NULL
	}
	// orochi: a __getitem__ that is a builtin function never raises
	// IndexError, and a loop of Go code over it has no other check.
	if index&1023 == 1023 && _PyIter_CheckBounds(ts, 1024) != 0 {
		return NULL
	}
	result := PySequence_GetItem(ts, seq, index)
	if !result.IsNULL() {
		/* PySequence_GetItem() can exhaust the iterator re-entrantly.
		 * Preserve the exhaustion sentinel if it is observed. */
		if it.itIndex >= 0 {
			it.itIndex = index + 1
		}
		return result
	}
	if PyErr_ExceptionMatches(ts, PyExc_IndexError) || PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
		/* Mark the iterator exhausted before anything that can run
		 * arbitrary code. */
		it.itIndex = -1
		it.itSeq = NULL
		PyErr_Clear(ts)
	}
	return NULL
}

// iter_len is the iterator's __length_hint__().
func iter_len(ts *ThreadState, op Value) Value {
	it := cast[seqiterobject](op.O)
	index := it.itIndex
	if index >= 0 && !it.itSeq.IsNULL() {
		var seqsize int
		if _PyObject_HasLen(it.itSeq) {
			seqsize = PySequence_Size(ts, it.itSeq)
			if seqsize == -1 {
				return NULL
			}
		} else {
			return Py_NotImplemented
		}
		length := seqsize - index
		if length >= 0 {
			return MakeInt(int64(length))
		}
	}
	return MakeInt(0)
}

// iter_reduce is the iterator's __reduce__().
func iter_reduce(ts *ThreadState, op Value) Value {
	iter := _PyEval_GetBuiltin(ts, _Py_ID.iter)
	if iter.IsNULL() {
		return NULL
	}
	// _PyEval_GetBuiltin can invoke arbitrary code, call must be before
	// access of iterator pointers. see issue #101765
	it := cast[seqiterobject](op.O)
	index := it.itIndex
	if index >= 0 && !it.itSeq.IsNULL() {
		return PyTuple_Pack(iter, PyTuple_Pack(it.itSeq), MakeInt(int64(index)))
	}
	return PyTuple_Pack(iter, PyTuple_Pack(emptyTuple.value()))
}

// iter_setstate is the iterator's __setstate__().
func iter_setstate(ts *ThreadState, op, state Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	index := PyLong_AsSsize_t(ts, state)
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if index < 0 {
		index = 0
	}
	it := cast[seqiterobject](op.O)
	if !it.itSeq.IsNULL() && it.itIndex >= 0 {
		it.itIndex = index
	}
	return Py_None
}

// calliterobject is iter(callable, sentinel).
type calliterobject struct {
	Object
	itCallable Value // set to NULL when iterator is exhausted
	itSentinel Value // set to NULL when iterator is exhausted
	// scanner is set for the iterator of re.Pattern.finditer(), whose
	// callable is the search method of the scanner and whose sentinel is
	// None.
	scanner *ScannerObject
}

// PyCallIter_Type is the type of iter(callable, sentinel).
var PyCallIter_Type TypeObject

// PyCallIter_New returns iter(callable, sentinel).
func PyCallIter_New(callable, sentinel Value) Value {
	return valueOf(&calliterobject{Object: Object{ObType: &PyCallIter_Type}, itCallable: callable, itSentinel: sentinel})
}

// calliter_iternext calls the callable, ending when it returns the
// sentinel or raises StopIteration.
func calliter_iternext(ts *ThreadState, op Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	it := cast[calliterobject](op.O)
	if it.itCallable.IsNULL() {
		return NULL
	}
	var result Value
	if it.scanner != nil {
		result = _sre_SRE_Scanner_search_impl(ts, it.scanner, it.scanner.ObType)
		if !result.IsNULL() && !Is(result, Py_None) {
			return result
		}
	} else {
		result = _PyObject_CallNoArgs(ts, it.itCallable)
	}
	if !result.IsNULL() && !it.itSentinel.IsNULL() {
		ok := PyObject_RichCompareBool(ts, it.itSentinel, result, Py_EQ)
		if ok == 0 {
			return result // Common case, fast path
		}
		if ok > 0 {
			it.itCallable = NULL
			it.itSentinel = NULL
			it.scanner = nil
		}
	} else if PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
		PyErr_Clear(ts)
		it.itCallable = NULL
		it.itSentinel = NULL
		it.scanner = nil
	}
	return NULL
}

// calliter_reduce is the iterator's __reduce__().
func calliter_reduce(ts *ThreadState, op Value) Value {
	iter := _PyEval_GetBuiltin(ts, _Py_ID.iter)
	if iter.IsNULL() {
		return NULL
	}
	it := cast[calliterobject](op.O)
	if !it.itCallable.IsNULL() && !it.itSentinel.IsNULL() {
		return PyTuple_Pack(iter, PyTuple_Pack(it.itCallable, it.itSentinel))
	}
	return PyTuple_Pack(iter, PyTuple_Pack(emptyTuple.value()))
}

func init() {
	PySeqIter_Type = TypeObject{
		TpName:      "iterator",
		TpBasicsize: 32,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  iter_iternext,
		TpMethods: []PyMethodDef{
			{MlName: "__length_hint__", MlMeth: methNoargs(iter_len), MlFlags: METH_NOARGS,
				MlDoc: "Private method returning an estimate of len(list(it))."},
			{MlName: "__reduce__", MlMeth: methNoargs(iter_reduce), MlFlags: METH_NOARGS,
				MlDoc: "Return state information for pickling."},
			{MlName: "__setstate__", MlMeth: methO(iter_setstate), MlFlags: METH_O,
				MlDoc: "Set state information for unpickling."},
		},
		layout: layoutOf[seqiterobject](0),
	}
	PyCallIter_Type = TypeObject{
		holdsExport: true,
		TpName:      "callable_iterator",
		TpBasicsize: 32,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  calliter_iternext,
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(calliter_reduce), MlFlags: METH_NOARGS,
				MlDoc: "Return state information for pickling."},
		},
		layout: layoutOf[calliterobject](0),
	}
	registerStaticType(&PySeqIter_Type)
	registerStaticType(&PyCallIter_Type)
}

/* -------------------------------------- */

type anextawaitableobject struct {
	Object
	wrapped      Value
	defaultValue Value
}

// _PyAnextAwaitable_Type is the type of the awaitables of anext(aiterator,
// default).
var _PyAnextAwaitable_Type TypeObject

func anextawaitable_getiter(ts *ThreadState, obj *anextawaitableobject) Value {
	awaitable := _PyCoro_GetAwaitableIter(ts, obj.wrapped)
	if awaitable.IsNULL() {
		return NULL
	}
	if Py_TYPE(awaitable).TpIternext == nil {
		// _PyCoro_GetAwaitableIter returns a Coroutine, a Generator, or an
		// iterator. Of these, only coroutines lack tp_iternext.
		getter := Py_TYPE(awaitable).AmAwait
		newAwaitable := getter(ts, awaitable)
		if newAwaitable.IsNULL() {
			return NULL
		}
		awaitable = newAwaitable
		if !PyIter_Check(awaitable) {
			PyErr_Format(ts, PyExc_TypeError,
				"%T.__await__() must return an iterable, not %T",
				valueOf(obj), awaitable)
			return NULL
		}
	}
	return awaitable
}

func anextawaitable_iternext(ts *ThreadState, op Value) Value {
	// Consider the following class:
	//
	//     class A:
	//         async def __anext__(self):
	//             ...
	//     a = A()
	//
	// Then `await anext(a)` should call
	// a.__anext__().__await__().__next__()
	//
	// On the other hand, given
	//
	//     async def agen():
	//         yield 1
	//         yield 2
	//     gen = agen()
	//
	// Then `await anext(gen)` can just call
	// gen.__anext__().__next__()
	obj := cast[anextawaitableobject](op.O)
	awaitable := anextawaitable_getiter(ts, obj)
	if awaitable.IsNULL() {
		return NULL
	}
	// orochi: the awaitable can be another anextawaitable, whose awaitable
	// can be another, and so on. Nothing counts these calls, in C either.
	if native_stack_check(ts, " while calling a Python object") < 0 {
		return NULL
	}
	result := Py_TYPE(awaitable).TpIternext(ts, awaitable)
	if !result.IsNULL() {
		return result
	}
	if PyErr_ExceptionMatches(ts, PyExc_StopAsyncIteration) {
		PyErr_Clear(ts)
		_PyGen_SetStopIterationValue(ts, obj.defaultValue)
	}
	return NULL
}

// anextawaitable_proxy calls the method meth of the awaitable with arg,
// NULL for none. orochi: C calls PyObject_CallMethod(awaitable, meth, "O",
// arg), which, as Py_BuildValue's "O" of a tuple is the tuple, passes the
// items of a tuple arg as the arguments: send((1, 2)) calls send(1, 2).
func anextawaitable_proxy(ts *ThreadState, obj *anextawaitableobject, meth string, arg Value) Value {
	awaitable := anextawaitable_getiter(ts, obj)
	if awaitable.IsNULL() {
		return NULL
	}
	// When specified, 'arg' may be a tuple (if coming from a METH_VARARGS
	// method) or a single object (if coming from a METH_O method).
	var ret Value
	name := internedValue(ts, meth)
	switch {
	case arg.IsNULL():
		ret = PyObject_CallMethodNoArgs(ts, awaitable, name)
	case PyTuple_Check(arg):
		ret = PyObject_CallMethodObjArgs(ts, awaitable, name, asTuple(arg).ObItem...)
	default:
		ret = PyObject_CallMethodOneArg(ts, awaitable, name, arg)
	}
	if !ret.IsNULL() {
		return ret
	}
	if PyErr_ExceptionMatches(ts, PyExc_StopAsyncIteration) {
		// `anextawaitableobject` is only used by `anext()` when a default
		// value is provided. So when we have a StopAsyncIteration exception
		// we replace it with a `StopIteration(default)`, as if it was the
		// return value of `__anext__()` coroutine.
		PyErr_Clear(ts)
		_PyGen_SetStopIterationValue(ts, obj.defaultValue)
	}
	return NULL
}

func anextawaitable_send(ts *ThreadState, op, arg Value) Value {
	return anextawaitable_proxy(ts, cast[anextawaitableobject](op.O), "send", arg)
}

func anextawaitable_throw(ts *ThreadState, op Value, args *TupleObject) Value {
	return anextawaitable_proxy(ts, cast[anextawaitableobject](op.O), "throw", args.value())
}

func anextawaitable_close(ts *ThreadState, op Value) Value {
	return anextawaitable_proxy(ts, cast[anextawaitableobject](op.O), "close", NULL)
}

const anextawaitable_send_doc = "send(arg) -> send 'arg' into the wrapped iterator,\n" +
	"return next yielded value or raise StopIteration."

const anextawaitable_throw_doc = "throw(value)\n" +
	"throw(typ[,val[,tb]])\n" +
	"\n" +
	"raise exception in the wrapped iterator, return next yielded value\n" +
	"or raise StopIteration.\n" +
	"the (type, val, tb) signature is deprecated, \n" +
	"and may be removed in a future version of Python."

const anextawaitable_close_doc = "close() -> raise GeneratorExit inside generator."

// PyAnextAwaitable_New returns the awaitable of anext(awaitable,
// default_value).
func PyAnextAwaitable_New(ts *ThreadState, awaitable, defaultValue Value) Value {
	anext := &anextawaitableobject{Object: Object{ObType: &_PyAnextAwaitable_Type}}
	anext.wrapped = awaitable
	anext.defaultValue = defaultValue
	return Value{O: &anext.Object}
}

var anextAwaitable_slots = TypeSlots{
	PyAsyncMethods: PyAsyncMethods{
		AmAwait: PyObject_SelfIter,
	},
}

func init() {
	_PyAnextAwaitable_Type = TypeObject{
		TpName:      "anext_awaitable",
		TpBasicsize: 32,
		TypeSlots:   &anextAwaitable_slots,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  anextawaitable_iternext,
		TpMethods: []PyMethodDef{
			{MlName: "send", MlMeth: methO(anextawaitable_send), MlFlags: METH_O, MlDoc: anextawaitable_send_doc},
			{MlName: "throw", MlMeth: methVarargs(anextawaitable_throw), MlFlags: METH_VARARGS, MlDoc: anextawaitable_throw_doc},
			{MlName: "close", MlMeth: methNoargs(anextawaitable_close), MlFlags: METH_NOARGS, MlDoc: anextawaitable_close_doc},
		},
		layout: layoutOf[anextawaitableobject](0),
	}
	registerStaticType(&_PyAnextAwaitable_Type)
}
