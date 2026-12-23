// Translates Modules/atexitmodule.c of CPython 3.15.3, with struct
// atexit_state of Include/internal/pycore_interp_structs.h: the atexit
// module, which runs the functions that Python code registers at the end
// of the interpreter's run, and PyUnstable_AtExit, which registers the
// low-level callbacks of the interpreter.
//
// orochi: how this differs from CPython:
//   - Functions that C runs on the current thread state take one, ts.
//   - The lock of the low-level callbacks (ll_callbacks_lock, free-threaded
//     builds only) and the critical section of unregister are left out:
//     the GIL serializes the callers.
//   - _Py_AtExit, which pycore_atexit.h declares, is defined nowhere in
//     CPython, and is left out.

package vm

/* ===================================================================== */
/* Callback machinery. */

// atexit_datacallbackfunc is a low-level callback of PyUnstable_AtExit,
// which gets its data, and the thread state that finalizes the
// interpreter (C's current one).
type atexit_datacallbackfunc = func(ts *ThreadState, data any)

// atexit_callback is an entry of the list of the low-level callbacks.
type atexit_callback struct {
	fn   atexit_datacallbackfunc
	data any
	next *atexit_callback
}

// atexit_state is the atexit state of an interpreter (interp->atexit).
type atexit_state struct {
	ll_callbacks *atexit_callback

	// XXX The rest of the state could be moved to the atexit module state
	// and a low-level callback added for it during module exec.
	// For the moment we leave it here.

	// List containing tuples with callback information.
	// e.g. [(func, args, kwargs), ...]
	callbacks Value
}

// get_atexit_state returns the atexit state of the interpreter of ts.
func get_atexit_state(ts *ThreadState) *atexit_state {
	interp := ts.interp
	return &interp.atexit
}

// PyUnstable_AtExit registers fn, to be called with data when interp is
// finalized, after the atexit module's functions. It returns 0, or -1
// with an exception.
func PyUnstable_AtExit(ts *ThreadState, interp *Interpreter, fn atexit_datacallbackfunc, data any) int {
	// orochi: _Py_EnsureTstateNotNULL and assert(tstate->interp ==
	// interp): the caller passes its thread state.
	callback := &atexit_callback{}
	callback.fn = fn
	callback.data = data
	callback.next = nil

	state := &interp.atexit
	top := state.ll_callbacks
	if top == nil {
		state.ll_callbacks = callback
	} else {
		callback.next = top
		state.ll_callbacks = callback
	}
	return 0
}

/* Clear all callbacks without calling them */
func atexit_cleanup(ts *ThreadState, state *atexit_state) {
	PyList_Clear(ts, state.callbacks)
}

// _PyAtExit_Init makes the list of the atexit callbacks of interp.
func _PyAtExit_Init(interp *Interpreter) PyStatus {
	state := &interp.atexit
	// _PyAtExit_Init() must only be called once

	state.callbacks = valueOf(PyList_New(0))
	return _PyStatus_OK()
}

// _PyAtExit_Fini clears the atexit callbacks of interp and calls its
// low-level callbacks, at the finalization: interpreter_clear
// (pylifecycle.go, from Python/pystate.c) calls it.
func _PyAtExit_Fini(ts *ThreadState, interp *Interpreter) {
	// In theory, there shouldn't be any threads left by now, so we
	// won't lock this.
	state := &interp.atexit
	atexit_cleanup(ts, state)
	state.callbacks = NULL

	next := state.ll_callbacks
	state.ll_callbacks = nil
	for next != nil {
		callback := next
		next = callback.next
		exitfunc := callback.fn
		data := callback.data
		exitfunc(ts, data)
	}
}

// atexit_callfuncs calls the atexit callbacks, the last registered first,
// and clears them.
func atexit_callfuncs(ts *ThreadState, state *atexit_state) {
	// Create a copy of the list for thread safety
	copy := PyList_GetSlice(ts, state.callbacks, 0, PyList_GET_SIZE(asList(state.callbacks)))
	if copy.IsNULL() {
		PyErr_FormatUnraisable(ts, "Exception ignored while "+
			"copying atexit callbacks")
		atexit_cleanup(ts, state)
		return
	}

	for i := 0; i < PyList_GET_SIZE(asList(copy)); i++ {
		// We don't have to worry about evil borrowed references, because
		// no other threads can access this list.
		tuple := asTuple(PyList_GET_ITEM(asList(copy), i))

		fn := PyTuple_GET_ITEM(tuple, 0)
		args := PyTuple_GET_ITEM(tuple, 1)
		kwargs := PyTuple_GET_ITEM(tuple, 2)

		// orochi: an interrupted finalization calls no function in Python code
		// any more. Each would raise the interrupt where it starts.
		if atexit_is_python(fn) && cancel_leave_out(ts) {
			continue
		}

		var kw *DictObject
		if !Is(kwargs, Py_None) {
			kw = asDict(kwargs)
		}
		res := PyObject_Call(ts, fn, asTuple(args), kw)
		if res.IsNULL() {
			PyErr_FormatUnraisable(ts,
				"Exception ignored in atexit callback %R", fn)
		}
	}

	atexit_cleanup(ts, state)
}

// atexit_is_python reports whether fn is a function in Python code or a bound
// method that is one.
func atexit_is_python(fn Value) bool {
	if PyMethod_Check(fn) {
		fn = PyMethod_GET_FUNCTION(fn)
	}
	return PyFunction_Check(fn)
}

// _PyAtExit_Call calls the atexit callbacks of interp, which runs on ts.
func _PyAtExit_Call(ts *ThreadState, interp *Interpreter) {
	state := &interp.atexit
	atexit_callfuncs(ts, state)
}

/* ===================================================================== */
/* Module methods. */

const atexit_register__doc__ = "register($module, func, /, *args, **kwargs)\n" +
	"--\n" +
	"\n" +
	"Register a function to be executed upon normal program termination\n" +
	"\n" +
	"    func - function to be called at exit\n" +
	"    args - optional arguments to pass to func\n" +
	"    kwargs - optional keyword arguments to pass to func\n" +
	"\n" +
	"    func is returned to facilitate usage as a decorator."

// atexit_register is atexit.register(func, *args, **kwargs).
func atexit_register(ts *ThreadState, module Value, args *TupleObject, kwargs *DictObject) Value {
	if PyTuple_GET_SIZE(args) == 0 {
		PyErr_SetString(ts, PyExc_TypeError,
			"register() takes at least 1 argument (0 given)")
		return NULL
	}

	fn := PyTuple_GET_ITEM(args, 0)
	if !PyCallable_Check(fn) {
		PyErr_SetString(ts, PyExc_TypeError,
			"the first argument must be callable")
		return NULL
	}
	func_args := PyTuple_GetSlice(ts, valueOf(args), 1, PyTuple_GET_SIZE(args))
	if func_args.IsNULL() {
		return NULL
	}
	var func_kwargs Value
	if kwargs != nil {
		func_kwargs = valueOf(kwargs)
	}

	if func_kwargs.IsNULL() {
		func_kwargs = Py_None
	}
	callback := PyTuple_Pack(fn, func_args, func_kwargs)

	state := get_atexit_state(ts)
	// atexit callbacks go in a LIFO order
	if PyList_Insert(ts, state.callbacks, 0, callback) < 0 {
		return NULL
	}

	return fn
}

const atexit_run_exitfuncs__doc__ = "_run_exitfuncs($module, /)\n" +
	"--\n" +
	"\n" +
	"Run all registered exit functions.\n" +
	"\n" +
	"If a callback raises an exception, it is logged with sys.unraisablehook."

// atexit_run_exitfuncs is atexit._run_exitfuncs().
func atexit_run_exitfuncs(ts *ThreadState, module Value) Value {
	state := get_atexit_state(ts)
	atexit_callfuncs(ts, state)
	return Py_None
}

const atexit_clear__doc__ = "_clear($module, /)\n" +
	"--\n" +
	"\n" +
	"Clear the list of previously registered exit functions."

// atexit_clear is atexit._clear().
func atexit_clear(ts *ThreadState, module Value) Value {
	atexit_cleanup(ts, get_atexit_state(ts))
	return Py_None
}

const atexit_ncallbacks__doc__ = "_ncallbacks($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the number of registered exit functions."

// atexit_ncallbacks is atexit._ncallbacks().
func atexit_ncallbacks(ts *ThreadState, module Value) Value {
	state := get_atexit_state(ts)
	return PyLong_FromSsize_t(PyList_GET_SIZE(asList(state.callbacks)))
}

// atexit_unregister_locked removes the callbacks of func from callbacks.
func atexit_unregister_locked(ts *ThreadState, callbacks Value, fn Value) int {
	list := asList(callbacks)
	for i := PyList_GET_SIZE(list) - 1; i >= 0; i-- {
		tuple := PyList_GET_ITEM(list, i)
		to_compare := PyTuple_GET_ITEM(asTuple(tuple), 0)
		cmp := PyObject_RichCompareBool(ts, fn, to_compare, Py_EQ)
		if cmp < 0 {
			return -1
		}
		if cmp == 1 {
			// We found a callback!
			// But its index could have changed if it or other callbacks were
			// unregistered during the comparison.
			j := PyList_GET_SIZE(list) - 1
			j = min(j, i)
			for ; j >= 0; j-- {
				if Is(PyList_GET_ITEM(list, j), tuple) {
					// We found the callback index! For real!
					if PyList_SetSlice(ts, callbacks, j, j+1, NULL) < 0 {
						return -1
					}
					i = j
					break
				}
			}
		}
		if i >= PyList_GET_SIZE(list) {
			i = PyList_GET_SIZE(list)
		}
	}

	return 0
}

const atexit_unregister__doc__ = "unregister($module, func, /)\n" +
	"--\n" +
	"\n" +
	"Unregister an exit function which was previously registered using\n" +
	"atexit.register\n" +
	"\n" +
	"    func - function to be unregistered"

// atexit_unregister is atexit.unregister(func).
func atexit_unregister(ts *ThreadState, module Value, fn Value) Value {
	state := get_atexit_state(ts)
	result := atexit_unregister_locked(ts, state.callbacks, fn)
	if result < 0 {
		return NULL
	}
	return Py_None
}

// atexit_methods are the functions of the atexit module.
var atexit_methods = []PyMethodDef{
	{MlName: "register", MlMeth: methVarargsKw(atexit_register), MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc: atexit_register__doc__},
	{MlName: "_clear", MlMeth: methNoargs(atexit_clear), MlFlags: METH_NOARGS, MlDoc: atexit_clear__doc__},
	{MlName: "unregister", MlMeth: methO(atexit_unregister), MlFlags: METH_O, MlDoc: atexit_unregister__doc__},
	{MlName: "_run_exitfuncs", MlMeth: methNoargs(atexit_run_exitfuncs), MlFlags: METH_NOARGS,
		MlDoc: atexit_run_exitfuncs__doc__},
	{MlName: "_ncallbacks", MlMeth: methNoargs(atexit_ncallbacks), MlFlags: METH_NOARGS,
		MlDoc: atexit_ncallbacks__doc__},
}

/* ===================================================================== */
/* Initialization function. */

const atexit__doc__ = "allow programmer to define multiple exit functions to be executed\n" +
	"upon normal program termination.\n" +
	"\n" +
	"Two public functions, register and unregister, are defined.\n"

// atexitmodule is the definition of the atexit module.
var atexitmodule = PyModuleDef{
	MName:    "atexit",
	MDoc:     atexit__doc__,
	MMethods: atexit_methods,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_atexit makes the atexit module.
func PyInit_atexit(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &atexitmodule)
}

func init() {
	PyImport_AppendInittab("atexit", PyInit_atexit)
}
