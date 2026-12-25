// Translates parts of Python/ceval.c and Include/internal/pycore_ceval.h
// of CPython 3.15.3: the recursion checks and the evaluation helpers that
// the object model uses.

package vm

// _Py_EnterRecursiveCallTstate counts a call of Go code that can recurse
// (repr of nested containers, comparisons, calls through slots) and raises
// RecursionError when too many are running; _Py_LeaveRecursiveCallTstate
// undoes the count. orochi: CPython compares the machine stack
// pointer with the stack's limits; goroutine stacks grow until Go aborts
// the program, so a count of the recursing calls stands in for the stack
// depth, as CPython 3.12's c_recursion_remaining did (with its message).
// The calls between two counts may use any amount of stack (select.select
// has 33 KB of arrays, a parser thousands of frames), so each 32nd count
// looks at the size of the stack too (native_stack_check). The last count,
// zero, is one of these: it stays there until a call returns, and goes below
// only while RecursionError is being raised. (A second comparison would keep
// Go from inlining the function.)
func _Py_EnterRecursiveCallTstate(ts *ThreadState, where string) int {
	ts.cRecursionRemaining--
	if ts.cRecursionRemaining&31 == 0 {
		return _Py_CheckRecursiveCall(ts, where)
	}
	return 0
}

// _Py_LeaveRecursiveCallTstate ends a call that
// _Py_EnterRecursiveCallTstate counted.
func _Py_LeaveRecursiveCallTstate(ts *ThreadState) { ts.cRecursionRemaining++ }

// _Py_EnterRecursiveCall is _Py_EnterRecursiveCallTstate.
func _Py_EnterRecursiveCall(ts *ThreadState, where string) int {
	return _Py_EnterRecursiveCallTstate(ts, where)
}

// _Py_LeaveRecursiveCall is _Py_LeaveRecursiveCallTstate.
func _Py_LeaveRecursiveCall(ts *ThreadState) { _Py_LeaveRecursiveCallTstate(ts) }

// _Py_CheckVisit is the check of the code that visits the items of containers
// without a memo: comparisons, repr(), hash(), isinstance() with tuples, json,
// pickle and the like, once for each container, and of the builtins that call
// a function for each item, such as map() and sort(), whose function can be a
// builtin too. orochi: a list that holds the
// same list twice, and so on for a few tens of levels, or a thousand times for
// a few levels, has more visits than a computer makes in years, and no Python
// code runs between them. So once the Run of ts is cancelled (cancel.go) or
// the memory in use is over the limit (memlimit.go), which sets
// visitsLook, each visit looks whether to raise the interrupt or MemoryError,
// and returns true when it does. A call of an object, which checks the eval
// breaker when it returns, does not look: raised before the call of a lock's
// __exit__, the interrupt would leave the lock held.
//
// The result is a bool, true with an exception set, as the compiler then
// branches on the flag alone: the check takes four instructions, and seven
// with -1 and 0.
func _Py_CheckVisit(ts *ThreadState) bool {
	return ts.visitsLook.Load() && cancel_visit(ts) != 0
}

// _Py_CheckVisits is _Py_CheckVisit for a container of n items, or a text as long
// as those of n items: for the memory limit it is one visit (cancel_visits).
func _Py_CheckVisits(ts *ThreadState, n int) bool {
	return ts.visitsLook.Load() && cancel_visits(ts, n, 1) != 0
}

// _Py_EnterRecursiveVisit is _Py_EnterRecursiveCallTstate with _Py_CheckVisit.
func _Py_EnterRecursiveVisit(ts *ThreadState, where string) int {
	if _Py_CheckVisit(ts) {
		return -1
	}
	return _Py_EnterRecursiveCallTstate(ts, where)
}

// _Py_CheckRecursiveCall raises RecursionError when the count of recursing
// calls ran out, except while one is being raised.
func _Py_CheckRecursiveCall(ts *ThreadState, where string) int {
	if ts.recursionHeadroom != 0 {
		if ts.cRecursionRemaining < -50 {
			// Overflowing while handling an overflow. Give up.
			Py_FatalError("Cannot recover from stack overflow.")
		}
	} else {
		if ts.cRecursionRemaining <= 0 {
			ts.recursionHeadroom++
			PyErr_Format(ts, PyExc_RecursionError, "maximum recursion depth exceeded%s", where)
			ts.recursionHeadroom--
			ts.cRecursionRemaining++
			return -1
		}
		if native_stack_check(ts, where) < 0 {
			ts.cRecursionRemaining++
			return -1
		}
	}
	return 0
}

// maxNativeStack is the size of a goroutine's stack at which Python code
// gets RecursionError. Go ends the process, which no recover stops, when a
// stack of 512 MB has to grow (runtime/debug.SetMaxStack: 1 GB, and a stack
// grows to twice its size). The rest is for what runs between two checks.
const maxNativeStack = 256 << 20

// native_stack_check raises RecursionError, with CPython's message, when the
// stack of the goroutine is near the size at which Go ends the process. It
// sees what the count of a thread state does not: the interpreters and the
// functions of the host further up on the same goroutine.
func native_stack_check(ts *ThreadState, where string) int {
	used := goroutine_stack_used()
	if used < maxNativeStack || ts.recursionHeadroom != 0 {
		return 0
	}
	ts.recursionHeadroom++
	PyErr_Format(ts, PyExc_RecursionError, "Stack overflow (used %d kB)%s", int(used/1024), where)
	ts.recursionHeadroom--
	return -1
}

// _Py_CheckRecursiveCallPy raises RecursionError when the Python frames
// ran out (sys.getrecursionlimit()), except while one is being raised.
func _Py_CheckRecursiveCallPy(ts *ThreadState) int {
	if ts.recursionHeadroom != 0 {
		if ts.pyRecursionRemaining < -50 {
			// Overflowing while handling an overflow. Give up.
			Py_FatalError("Cannot recover from Python stack overflow.")
		}
	} else {
		if ts.pyRecursionRemaining <= 0 {
			ts.recursionHeadroom++
			PyErr_Format(ts, PyExc_RecursionError, "maximum recursion depth exceeded")
			ts.recursionHeadroom--
			return -1
		}
	}
	return 0
}

// Py_FatalError aborts the program with msg.
func Py_FatalError(msg string) {
	panic("Fatal Python error: " + msg)
}

// PyThreadState_EnterTracing suspends the events of the thread (the trace and
// profile functions and the callbacks of sys.monitoring) until
// PyThreadState_LeaveTracing.
func PyThreadState_EnterTracing(ts *ThreadState) { ts.tracing++ }

// PyThreadState_LeaveTracing ends what PyThreadState_EnterTracing began.
func PyThreadState_LeaveTracing(ts *ThreadState) { ts.tracing-- }

// _PyEval_CallTracing calls fn(*args) with the events of the thread enabled.
func _PyEval_CallTracing(ts *ThreadState, fn, args Value) Value {
	// Save and disable tracing
	saveTracing := ts.tracing
	ts.tracing = 0
	// Call the tracing function...
	result := PyObject_Call(ts, fn, asTuple(args), nil)
	// Restore tracing
	ts.tracing = saveTracing
	return result
}

// _PyEval_SliceIndex stores the index v (None leaves *pi as it is) in *pi,
// clipped to the int range. It returns false with an exception set when v
// is not an index. CPython 3.15 shares _PyEval_SliceIndexNotNone's error,
// without "or None".
func _PyEval_SliceIndex(ts *ThreadState, v Value, pi *int) bool {
	// orochi: an int held in a value is taken here, small enough to inline.
	if v.O == smallIntObject {
		*pi = int(v.N)
		return true
	}
	return sliceIndexOrNone(ts, v, pi)
}

// sliceIndexOrNone is _PyEval_SliceIndex without its shortcut.
func sliceIndexOrNone(ts *ThreadState, v Value, pi *int) bool {
	if Is(v, Py_None) {
		return true
	}
	return _PyEval_SliceIndexNotNone(ts, v, pi)
}

// _PyEval_SliceIndexNotNone is _PyEval_SliceIndex for a v that may not be
// None.
func _PyEval_SliceIndexNotNone(ts *ThreadState, v Value, pi *int) bool {
	var x int
	if v.isSmallInt() {
		*pi = int(v.smallInt())
		return true
	}
	if _PyIndex_Check(v) {
		x = PyNumber_AsSsize_t(ts, v, nil)
		if x == -1 && PyErr_Occurred(ts) != nil {
			return false
		}
	} else {
		PyErr_SetString(ts, PyExc_TypeError,
			"slice indices must be integers or have an __index__ method")
		return false
	}
	*pi = x
	return true
}

// _PyEval_GetGlobals returns the globals of the running frame, or nil.
func _PyEval_GetGlobals(ts *ThreadState) *DictObject {
	currentFrame := _PyThreadState_GetFrame(ts)
	if currentFrame == nil {
		return nil
	}
	return currentFrame.fGlobals
}

// PyEval_GetGlobals returns the globals of the running frame, or nil.
func PyEval_GetGlobals(ts *ThreadState) *DictObject { return _PyEval_GetGlobals(ts) }

// _PyEval_GetBuiltins returns the builtins of the running frame, or the
// interpreter's.
func _PyEval_GetBuiltins(ts *ThreadState) Value {
	frame := _PyThreadState_GetFrame(ts)
	if frame != nil {
		return builtinsValue(frame.fBuiltins)
	}
	return builtinsValue(ts.interp.builtins)
}

// PyEval_GetBuiltins returns the builtins of the running frame, or the
// interpreter's.
func PyEval_GetBuiltins(ts *ThreadState) Value { return _PyEval_GetBuiltins(ts) }

// _PyEval_GetFrame returns the running frame, or nil.
func _PyEval_GetFrame(ts *ThreadState) *_PyInterpreterFrame { return _PyThreadState_GetFrame(ts) }

// PyEval_GetFrame returns the frame object of the running frame, or nil.
func PyEval_GetFrame(ts *ThreadState) *PyFrameObject {
	frame := _PyEval_GetFrame(ts)
	if frame == nil {
		return nil
	}
	f := _PyFrame_GetFrameObject(frame)
	if f == nil {
		PyErr_Clear(ts)
	}
	return f
}

// _PyEval_GetGlobalsFromRunningMain returns the globals of __main__ when
// the interpreter runs its program, else nil (with an exception set when
// __main__ is missing or is not a module).
func _PyEval_GetGlobalsFromRunningMain(ts *ThreadState) *DictObject {
	if !_PyInterpreterState_IsRunningMain(ts.interp) {
		return nil
	}
	mod := _Py_GetMainModule(ts)
	if _Py_CheckMainModule(ts, mod) < 0 {
		return nil
	}
	globals := PyModule_GetDict(ts, mod) // borrowed
	if globals.IsNULL() {
		return nil
	}
	return asDict(globals)
}

// PyEval_MergeCompilerFlags adds the compiler flags of the running code
// (its future imports) to cf, and reports whether cf has any.
func PyEval_MergeCompilerFlags(ts *ThreadState, cf *PyCompilerFlags) bool {
	currentFrame := _PyThreadState_GetFrame(ts)
	result := cf.CfFlags != 0

	if currentFrame != nil {
		codeflags := int(_PyFrame_GetCode(currentFrame).coFlags)
		compilerflags := codeflags & PyCF_MASK
		if compilerflags != 0 {
			result = true
			cf.CfFlags |= compilerflags
		}
	}
	return result
}

// _PyEval_GetBuiltin returns the builtin name, raising AttributeError when
// there is none.
func _PyEval_GetBuiltin(ts *ThreadState, name *StrObject) Value {
	var attr Value
	if PyMapping_GetOptionalItem(ts, _PyEval_GetBuiltins(ts), name.value(), &attr) == 0 {
		PyErr_SetObject(ts, PyExc_AttributeError, name.value())
	}
	return attr
}

// get_globals_builtins returns globals['__builtins__'], or NULL (with an
// exception only on error).
func get_globals_builtins(ts *ThreadState, globals Value) Value {
	var builtins Value
	if PyAnyDict_Check(globals) {
		if PyDict_GetItemRef(ts, globals, _Py_ID.__builtins__.value(), &builtins) < 0 {
			return NULL
		}
	} else {
		if PyMapping_GetOptionalItem(ts, globals, _Py_ID.__builtins__.value(), &builtins) < 0 {
			return NULL
		}
	}
	return builtins
}

// set_globals_builtins sets globals['__builtins__'] to builtins.
func set_globals_builtins(ts *ThreadState, globals, builtins Value) int {
	if PyDict_Check(globals) {
		if PyDict_SetItem(ts, globals, _Py_ID.__builtins__.value(), builtins) < 0 {
			return -1
		}
	} else {
		if PyObject_SetItem(ts, globals, _Py_ID.__builtins__.value(), builtins) < 0 {
			if PyFrozenDict_Check(globals) {
				PyErr_SetString(ts, PyExc_TypeError,
					"cannot assign __builtins__ to frozendict globals")
			}
			return -1
		}
	}
	return 0
}

// _PyEval_EnsureBuiltins gives globals a __builtins__, the builtins of the
// running frame, when it has none, and returns it in *pBuiltins.
func _PyEval_EnsureBuiltins(ts *ThreadState, globals Value, pBuiltins *Value) int {
	builtins := get_globals_builtins(ts, globals)
	if builtins.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		builtins = _PyEval_GetBuiltins(ts)
		if builtins.IsNULL() {
			return -1
		}
		if set_globals_builtins(ts, globals, builtins) < 0 {
			return -1
		}
	}
	if pBuiltins != nil {
		*pBuiltins = builtins
	}
	return 0
}

// _PyEval_EnsureBuiltinsWithModule gives globals a __builtins__, the
// builtins module, when it has none, and returns it in *pBuiltins.
func _PyEval_EnsureBuiltinsWithModule(ts *ThreadState, globals Value, pBuiltins *Value) int {
	builtins := get_globals_builtins(ts, globals)
	if builtins.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		builtins = PyImport_ImportModuleLevel(ts, "builtins", NULL, NULL, NULL, 0)
		if builtins.IsNULL() {
			return -1
		}
		if set_globals_builtins(ts, globals, builtins) < 0 {
			return -1
		}
	}
	if pBuiltins != nil {
		*pBuiltins = builtins
	}
	return 0
}

// _PyEval_Vector runs the function fn with the arguments args (argcount
// positional ones, then the values of kwnames), with locals as its locals
// (NULL for a function's fast locals).
func _PyEval_Vector(ts *ThreadState, fn *PyFunctionObject, locals Value, args []Value, argcount int, kwnames *TupleObject) Value {
	if fn.funcCode.coFlags&(CO_GENERATOR|CO_COROUTINE|CO_ASYNC_GENERATOR) != 0 {
		return makeGenerator(ts, fn, locals, args, argcount, kwnames)
	}
	frame := _PyEvalFramePushAndInit(ts, fn, locals, args, argcount, kwnames, nil)
	if frame == nil {
		return NULL
	}
	return _PyEval_EvalFrame(ts, frame, false)
}

// PyEval_EvalCode runs the code object co with the globals and locals
// (NULL: the globals).
func PyEval_EvalCode(ts *ThreadState, co Value, globals *DictObject, locals Value) Value {
	if locals.IsNULL() {
		locals = globals.value()
	}
	builtins := _PyDict_LoadBuiltinsFromGlobals(ts, globals)
	if builtins == nil {
		return NULL
	}
	code := asCode(co)
	desc := PyFrameConstructor{
		fcGlobals:  globals,
		fcBuiltins: builtins,
		fcName:     code.coName.value(),
		fcQualname: code.coName.value(),
		fcCode:     code,
	}
	fn := _PyFunction_FromConstructor(ts, &desc)
	if fn == nil {
		return NULL
	}
	res := _PyEval_Vector(ts, fn, locals, nil, 0, nil)
	bodyEnded(ts, code)
	return res
}

// PyEval_EvalCodeEx runs the code object co with the globals and locals
// (NULL: the globals), the positional arguments args, the keyword
// arguments kws (name, value, name, value, ...), the defaults defs, the
// keyword-only defaults kwdefs (NULL or a dict) and the cells closure
// (NULL or a tuple). orochi: C passes each array with its count.
func PyEval_EvalCodeEx(ts *ThreadState, co Value, globals *DictObject, locals Value,
	args []Value, kws []Value, defs []Value, kwdefs Value, closure Value) Value {
	defaults := _PyTuple_FromArray(defs)
	builtins := _PyDict_LoadBuiltinsFromGlobals(ts, globals)
	if builtins == nil {
		return NULL
	}
	if locals.IsNULL() {
		locals = globals.value()
	}
	argcount := len(args)
	kwcount := len(kws) / 2
	var kwnames *TupleObject
	var allargs []Value
	if kwcount == 0 {
		allargs = args
	} else {
		kwnames = PyTuple_New(kwcount)
		newargs := make([]Value, kwcount+argcount)
		for i := 0; i < argcount; i++ {
			newargs[i] = args[i]
		}
		for i := 0; i < kwcount; i++ {
			kwnames.ObItem[i] = kws[2*i]
			newargs[argcount+i] = kws[2*i+1]
		}
		allargs = newargs
	}
	code := asCode(co)
	constr := PyFrameConstructor{
		fcGlobals:  globals,
		fcBuiltins: builtins,
		fcName:     code.coName.value(),
		fcQualname: code.coName.value(),
		fcCode:     code,
		fcDefaults: defaults,
	}
	if !kwdefs.IsNULL() {
		constr.fcKwdefaults = asDict(kwdefs)
	}
	if !closure.IsNULL() {
		constr.fcClosure = asTuple(closure)
	}
	fn := _PyFunction_FromConstructor(ts, &constr)
	if fn == nil {
		return NULL
	}
	return _PyEval_Vector(ts, fn, locals, allargs, argcount, kwnames)
}
