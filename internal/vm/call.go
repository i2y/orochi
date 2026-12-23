// Translates Objects/call.c of CPython 3.15.3: calling objects.
//
// orochi: every callable type's tp_call takes the vectorcall convention
// (TpCall is a vectorcallfunc), so PyVectorcall_Function is tp_call and
// _PyObject_MakeTpCall, which builds a tuple and a dict for a tp_call that
// takes them, has no counterpart: the types whose CPython tp_call takes a
// tuple and a dict build them in their own tp_call. A callee does not keep
// args: it copies what it keeps (the slice may be the caller's registers).

package vm

// _PY_FASTCALL_SMALL_STACK is the size of the arrays on the stack that C's
// calls use for a few arguments (pycore_call.h).
const _PY_FASTCALL_SMALL_STACK = 5

// vectorcallStack is PyObject_Vectorcall for args that may be an array on
// the caller's stack, as C's arrays of arguments are. orochi: Go cannot see
// that a callee reached through a function pointer does not keep args, so
// such a call moves the caller's array to the heap. A Python function, or a
// method of one, copies its arguments into its frame: it gets args as they
// are, through calls that Go can follow. Any other callable gets a copy, on
// the thread's data stack: there the interpreter has the registers whose
// slices it passes to the same callables, so none of them may keep args, as
// in C.
func vectorcallStack(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	switch Py_TYPE(callable) {
	case &PyFunction_Type:
		if f := asFunction(callable); funcPtr(f.vectorcall) == funcPtr[vectorcallfunc](_PyFunction_Vectorcall) {
			if kwnames == nil {
				if res, ok := callExact(ts, f, args); ok {
					if !res.IsNULL() && PyErr_Occurred(ts) == nil {
						return res
					}
					return _Py_CheckFunctionResult(ts, callable, res, "")
				}
			}
			res := function_vectorcall_general(ts, f, args, kwnames)
			return _Py_CheckFunctionResult(ts, callable, res, "")
		}
	case &PyMethod_Type:
		res := method_vectorcall(ts, callable, args, kwnames)
		return _Py_CheckFunctionResult(ts, callable, res, "")
	}
	n := len(args)
	chunk := ts.datastack
	if n == 0 || chunk == nil || chunk.top+n > len(chunk.data) {
		return PyObject_Vectorcall(ts, callable, append(make([]Value, 0, n), args...), kwnames)
	}
	// The frames that the call pushes are above the copy, and gone when it
	// returns.
	base := chunk.top
	stack := chunk.data[base : base+n : base+n]
	copy(stack, args)
	chunk.top = base + n
	chunk.dirty = max(chunk.dirty, chunk.top)
	res := PyObject_Vectorcall(ts, callable, stack, kwnames)
	if framestressBuild {
		for i := range stack {
			stack[i] = framestressDeadValue()
		}
	}
	chunk.top = base
	return res
}

// _Py_CheckFunctionResult checks that a call of callable (or of the
// function named where, when callable is NULL) returned a result or set an
// exception, not both or neither.
func _Py_CheckFunctionResult(ts *ThreadState, callable, result Value, where string) Value {
	if result.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			if !callable.IsNULL() {
				PyErr_Format(ts, PyExc_SystemError, "%R returned NULL without setting an exception", callable)
			} else {
				PyErr_Format(ts, PyExc_SystemError, "%s returned NULL without setting an exception", where)
			}
			return NULL
		}
	} else {
		if PyErr_Occurred(ts) != nil {
			if !callable.IsNULL() {
				_PyErr_FormatFromCauseTstate(ts, PyExc_SystemError,
					"%R returned a result with an exception set", callable)
			} else {
				_PyErr_FormatFromCauseTstate(ts, PyExc_SystemError,
					"%s returned a result with an exception set", where)
			}
			return NULL
		}
	}
	return result
}

// --- Core PyObject call functions -------------------------------

// PyObject_CallNoArgs calls a callable Python object without any
// arguments.
func PyObject_CallNoArgs(ts *ThreadState, fn Value) Value {
	return PyObject_Vectorcall(ts, fn, nil, nil)
}

// _PyObject_CallNoArgs is PyObject_CallNoArgs.
func _PyObject_CallNoArgs(ts *ThreadState, fn Value) Value {
	return PyObject_Vectorcall(ts, fn, nil, nil)
}

// PyObject_VectorcallDict calls callable with the positional arguments args
// and the keyword arguments kwargs (nil for none).
func PyObject_VectorcallDict(ts *ThreadState, callable Value, args []Value, kwargs *DictObject) Value {
	// PyObject_VectorcallDict() must not be called with an exception set,
	// because it can clear it (directly or indirectly) and so the caller
	// loses its exception
	fn := Py_TYPE(callable).TpCall
	if fn == nil {
		object_is_not_callable(ts, callable)
		return NULL
	}
	var res Value
	if kwargs == nil || PyDict_GET_SIZE(kwargs) == 0 {
		res = fn(ts, callable, args, nil)
	} else {
		newargs, kwnames := _PyStack_UnpackDict(ts, args, kwargs)
		if kwnames == nil {
			return NULL
		}
		res = fn(ts, callable, newargs, kwnames)
	}
	return _Py_CheckFunctionResult(ts, callable, res, "")
}

// object_is_not_callable raises the TypeError of calling callable.
func object_is_not_callable(ts *ThreadState, callable Value) {
	if Py_IS_TYPE(callable, &PyModule_Type) {
		// >>> import pprint
		// >>> pprint(thing)
		// Traceback (most recent call last):
		//   File "<stdin>", line 1, in <module>
		// TypeError: 'module' object is not callable. Did you mean: 'pprint.pprint(...)'?
		name := PyModule_GetNameObject(ts, callable)
		if name.IsNULL() {
			PyErr_Clear(ts)
		} else {
			var attr Value
			res := PyObject_GetOptionalAttr(ts, callable, name, &attr)
			if res < 0 {
				PyErr_Clear(ts)
			} else if res > 0 && PyCallable_Check(attr) {
				PyErr_Format(ts, PyExc_TypeError, "'%.200s' object is not callable. Did you mean: '%U.%U(...)'?",
					Py_TYPE(callable).TpName, name, name)
				return
			}
		}
	}
	PyErr_Format(ts, PyExc_TypeError, "'%.200s' object is not callable", Py_TYPE(callable).TpName)
}

// PyVectorcall_Function returns the vectorcall function of callable.
func PyVectorcall_Function(callable Value) vectorcallfunc { return Py_TYPE(callable).TpCall }

// PyObject_Vectorcall calls callable with the positional arguments
// args[:len(args)-len(kwnames)] and the keyword arguments named by kwnames.
func PyObject_Vectorcall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	fn := Py_TYPE(callable).TpCall
	if fn == nil {
		object_is_not_callable(ts, callable)
		return NULL
	}
	res := fn(ts, callable, args, kwnames)
	return _Py_CheckFunctionResult(ts, callable, res, "")
}

// _PyObject_Call calls callable(*args, **kwargs).
func _PyObject_Call(ts *ThreadState, callable Value, args *TupleObject, kwargs *DictObject) Value {
	// PyObject_Call() must not be called with an exception set, because it
	// can clear it (directly or indirectly) and so the caller loses its
	// exception
	fn := Py_TYPE(callable).TpCall
	if fn == nil {
		object_is_not_callable(ts, callable)
		return NULL
	}
	if isFunc(fn, type_tp_call) && !type_has_vectorcall(asType(callable)) {
		// The type has no vectorcall: its tp_new and tp_init get the tuple
		// itself, which an exception keeps as its args.
		if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
			return NULL
		}
		if kwargs != nil && PyDict_GET_SIZE(kwargs) == 0 {
			kwargs = nil
		}
		result := type_call(ts, callable, args, kwargs)
		_Py_LeaveRecursiveCallTstate(ts)
		return _Py_CheckFunctionResult(ts, callable, result, "")
	}
	// Fast path for no keywords
	if kwargs == nil || PyDict_GET_SIZE(kwargs) == 0 {
		if len(args.ObItem) != 1 && isFunc(fn, lru_cache_tp_call) {
			// It takes the tuple itself, and needs no copy of it.
			if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
				return NULL
			}
			result := lru_cache_call(ts, callable, args, nil)
			_Py_LeaveRecursiveCallTstate(ts)
			return _Py_CheckFunctionResult(ts, callable, result, "")
		}
		return _Py_CheckFunctionResult(ts, callable, fn(ts, callable, args.ObItem, nil), "")
	}
	if call := tupleDictCall(callable); call != nil {
		if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
			return NULL
		}
		result := call(ts, callable, args, kwargs)
		_Py_LeaveRecursiveCallTstate(ts)
		return _Py_CheckFunctionResult(ts, callable, result, "")
	}
	// Convert arguments & call
	stack, kwnames := _PyStack_UnpackDict(ts, args.ObItem, kwargs)
	if kwnames == nil {
		return NULL
	}
	result := fn(ts, callable, stack, kwnames)
	return _Py_CheckFunctionResult(ts, callable, result, "")
}

// tupleDictCall returns the tp_call that C's _PyObject_Call gives the tuple
// and the dict of a call to, for a callable that has no vectorcall there,
// or nil. orochi: TpCall takes the vectorcall convention, which has only
// str keywords (_PyStack_UnpackDict), but such a tp_call sees every key of
// the dict: OrderedDict(**{1: 2}) works, and the error of other types is
// their own.
func tupleDictCall(callable Value) func(ts *ThreadState, callable Value, args *TupleObject, kwargs *DictObject) Value {
	tp_call := Py_TYPE(callable).TpCall
	switch {
	case isFunc(tp_call, type_tp_call):
		// The vectorcall of the types named here is orochi's own.
		vc := asType(callable).TpVectorcall
		if vc == nil || isFunc(vc, bytes_vectorcall) || isFunc(vc, memoryview_vectorcall) ||
			isFunc(vc, asyncioFutureVectorcall) || isFunc(vc, asyncioTaskVectorcall) ||
			isFunc(vc, zip_vectorcall) || isFunc(vc, elementVectorcall) ||
			isFunc(vc, bytearray_vectorcall) || isBytesioCall(vc) || callable.O == &_PyWeakref_RefType.Object {
			return type_call
		}
	case isFunc(tp_call, cfunction_vectorcall):
		if cast[PyCFunctionObject](callable.O).mMl.MlFlags&(METH_VARARGS|METH_FASTCALL|METH_KEYWORDS) == METH_VARARGS|METH_KEYWORDS {
			return cfunction_call
		}
	case isFunc(tp_call, wrapper_tp_call):
		return wrapper_call
	case isFunc(tp_call, wrapperdescr_tp_call):
		return wrapperdescr_call
	case isFunc(tp_call, classmethoddescr_tp_call):
		return classmethoddescr_call
	case isFunc(tp_call, lru_cache_tp_call):
		return lru_cache_call
	}
	return nil
}

// PyObject_Call calls callable(*args, **kwargs); kwargs may be nil.
func PyObject_Call(ts *ThreadState, callable Value, args *TupleObject, kwargs *DictObject) Value {
	return _PyObject_Call(ts, callable, args, kwargs)
}

// PyObject_CallOneArg calls fn(arg).
func PyObject_CallOneArg(ts *ThreadState, fn, arg Value) Value {
	return vectorcallStack(ts, fn, []Value{arg}, nil)
}

// --- More complex call functions --------------------------------

// PyObject_CallObject calls callable(*args); args is a tuple or NULL.
func PyObject_CallObject(ts *ThreadState, callable, args Value) Value {
	if args.IsNULL() {
		return _PyObject_CallNoArgs(ts, callable)
	}
	if !PyTuple_Check(args) {
		PyErr_SetString(ts, PyExc_TypeError, "argument list must be a tuple")
		return NULL
	}
	return _PyObject_Call(ts, callable, asTuple(args), nil)
}

// _PyObject_Call_Prepend calls callable(obj, *args, **kwargs).
func _PyObject_Call_Prepend(ts *ThreadState, callable, obj Value, args *TupleObject, kwargs *DictObject) Value {
	stack := make([]Value, 1+len(args.ObItem))
	stack[0] = obj
	copy(stack[1:], args.ObItem)
	return PyObject_VectorcallDict(ts, callable, stack, kwargs)
}

// callTupleDict calls fn, which takes a tuple and a dict as CPython's
// tp_call does, with the vectorcall arguments args and kwnames.
// orochi: _PyObject_MakeTpCall's conversion, for the tp_call functions
// that CPython calls through it.
func callTupleDict(ts *ThreadState, fn func(ts *ThreadState, callable Value, args *TupleObject, kwargs *DictObject) Value,
	callable Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	var kwdict *DictObject
	if kwnames != nil && len(kwnames.ObItem) > 0 {
		nargs -= len(kwnames.ObItem)
		kwdict = _PyStack_AsDict(ts, args[nargs:], kwnames)
		if kwdict == nil {
			return NULL
		}
	}
	argstuple := _PyTuple_FromArray(args[:nargs])
	var result Value
	if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") == 0 {
		result = fn(ts, callable, argstuple, kwdict)
		_Py_LeaveRecursiveCallTstate(ts)
	}
	return _Py_CheckFunctionResult(ts, callable, result, "")
}

// --- Call methods ------------------------------------------------

// _PyObject_VectorcallPrepend calls callable(arg, *args) with the keyword
// arguments named by kwnames.
// orochi: a slice has no slot before args that C's
// PY_VECTORCALL_ARGUMENTS_OFFSET would let it borrow, so the arguments are
// always copied after arg, as C copies them without the flag.
func _PyObject_VectorcallPrepend(ts *ThreadState, callable, arg Value, args []Value, kwnames *TupleObject) Value {
	var newargs_stack [_PY_FASTCALL_SMALL_STACK]Value
	if totalargs := len(args); totalargs <= len(newargs_stack)-1 {
		newargs := newargs_stack[:1+totalargs]
		newargs[0] = arg
		copy(newargs[1:], args)
		return vectorcallStack(ts, callable, newargs, kwnames)
	}
	newargs := make([]Value, 1+len(args))
	newargs[0] = arg
	copy(newargs[1:], args)
	return PyObject_Vectorcall(ts, callable, newargs, kwnames)
}

// getMethodForCall looks up the method name of obj as _PyObject_GetMethod
// does, for a name that may not be a str.
// orochi: C's PyObject_VectorcallMethod only asserts that the object is not
// NULL and crashes. Python code can cause that, for example with a method of
// a stream that runs __init__ or detach() of the io object above it while
// that object uses its encoder; here it is a SystemError, as in
// PyObject_CallMethodObjArgs.
func getMethodForCall(ts *ThreadState, obj, name Value, method *Value) int {
	if obj.IsNULL() {
		*method = null_error(ts)
		return 0
	}
	if !PyUnicode_CheckExact(name) {
		*method = PyObject_GetAttr(ts, obj, name)
		return 0
	}
	return _PyObject_GetMethod(ts, obj, asStr(name), method)
}

// PyObject_VectorcallMethod calls the method name of args[0] with the
// rest of args.
func PyObject_VectorcallMethod(ts *ThreadState, name Value, args []Value, kwnames *TupleObject) Value {
	var callable Value
	// Use args[0] as "self" argument
	unbound := getMethodForCall(ts, args[0], name, &callable)
	if callable.IsNULL() {
		return NULL
	}
	if unbound != 0 {
		return vectorcallStack(ts, callable, args, kwnames)
	}
	// Drop "self".
	return vectorcallStack(ts, callable, args[1:], kwnames)
}

// PyObject_CallMethodNoArgs calls self.name().
func PyObject_CallMethodNoArgs(ts *ThreadState, self, name Value) Value {
	return PyObject_VectorcallMethod(ts, name, []Value{self}, nil)
}

// PyObject_CallMethodOneArg calls self.name(arg).
func PyObject_CallMethodOneArg(ts *ThreadState, self, name, arg Value) Value {
	return PyObject_VectorcallMethod(ts, name, []Value{self, arg}, nil)
}

// PyObject_CallMethodObjArgs calls obj.name(*args).
func PyObject_CallMethodObjArgs(ts *ThreadState, obj, name Value, args ...Value) Value {
	if obj.IsNULL() || name.IsNULL() {
		return null_error(ts)
	}
	var callable Value
	if getMethodForCall(ts, obj, name, &callable) != 0 {
		// object_vacall's small_stack, with obj first.
		var small_stack [_PY_FASTCALL_SMALL_STACK]Value
		stack := small_stack[:0]
		if 1+len(args) > len(small_stack) {
			stack = make([]Value, 0, 1+len(args))
		}
		stack = append(stack, obj)
		stack = append(stack, args...)
		return vectorcallStack(ts, callable, stack, nil)
	}
	if callable.IsNULL() {
		return NULL
	}
	return vectorcallStack(ts, callable, args, nil)
}

// PyObject_CallFunctionObjArgs calls callable(*args).
func PyObject_CallFunctionObjArgs(ts *ThreadState, callable Value, args ...Value) Value {
	if callable.IsNULL() {
		return null_error(ts)
	}
	return vectorcallStack(ts, callable, args, nil)
}

// --- PyStack functions ------------------------------------------

// _PyStack_UnpackDict converts (args, kwargs: dict) into (stack, kwnames:
// tuple): the arguments followed by the values of kwargs, and the names of
// kwargs. It returns a nil kwnames with an exception set on error. This
// also checks that all keyword names are strings. If not, a TypeError is
// raised.
func _PyStack_UnpackDict(ts *ThreadState, args []Value, kwargs *DictObject) ([]Value, *TupleObject) {
	nargs := len(args)
	nkwargs := PyDict_GET_SIZE(kwargs)
	stack := make([]Value, nargs+nkwargs)
	// Copy positional arguments
	copy(stack, args)
	kwstack := stack[nargs:]
	kwnames := PyTuple_New(nkwargs)
	names := kwnames.ObItem
	// This loop doesn't support lookup function mutating the dictionary to
	// change its size. It's a deliberate choice for speed, this function is
	// called in the performance critical hot code.
	pos, i := 0, 0
	var key, value Value
	keysAreStrings := uint64(Py_TPFLAGS_UNICODE_SUBCLASS)
	for PyDict_Next(kwargs.value(), &pos, &key, &value) {
		keysAreStrings &= Py_TYPE(key).TpFlags
		names[i] = key
		kwstack[i] = value
		i++
	}
	// keys_are_strings has the value Py_TPFLAGS_UNICODE_SUBCLASS if that
	// flag is set for all keys. Otherwise, keys_are_strings equals 0. We do
	// this check once at the end instead of inside the loop above because
	// it simplifies the deallocation in the failing case. It happens to
	// also make the loop above slightly more efficient.
	if keysAreStrings == 0 {
		PyErr_SetString(ts, PyExc_TypeError, "keywords must be strings")
		return nil, nil
	}
	return stack, kwnames
}

// _PyFunction_Vectorcall calls the Python function fn.
func _PyFunction_Vectorcall(ts *ThreadState, fn Value, stack []Value, kwnames *TupleObject) Value {
	f := asFunction(fn)
	if kwnames == nil {
		if res, ok := callExact(ts, f, stack); ok {
			return res
		}
	}
	return function_vectorcall_general(ts, f, stack, kwnames)
}

// function_vectorcall_general is _PyFunction_Vectorcall for every call.
func function_vectorcall_general(ts *ThreadState, f *PyFunctionObject, stack []Value, kwnames *TupleObject) Value {
	// orochi: the compiled code of the function (aot.go), when its entry
	// guards hold.
	if code := f.funcCode; aotHasEntry(code) {
		var res Value
		var ok bool
		if kwnames == nil && aotPlainCall(code, len(stack)) {
			res, ok = aotVectorcall(ts, f, stack)
		} else {
			res, ok = aotVectorcallBound(ts, f, stack, kwnames)
		}
		if ok {
			return res
		}
	}
	nargs := len(stack)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	if f.funcCode.coFlags&CO_OPTIMIZED != 0 {
		return _PyEval_Vector(ts, f, NULL, stack, nargs, kwnames)
	}
	return _PyEval_Vector(ts, f, f.funcGlobals.value(), stack, nargs, kwnames)
}
