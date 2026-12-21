// Translates Python/tracemalloc.c, Modules/_tracemalloc.c and
// Modules/clinic/_tracemalloc.c.h of CPython 3.15.3: the built-in module
// _tracemalloc, the C part of tracemalloc.
//
// orochi: memory allocations cannot be traced, so tracing never starts:
//
//   - CPython hooks its memory allocators. orochi's objects are Go's, made
//     by the Go runtime, which has no such hook. The functions that make
//     strs, lists or dicts do not know the thread that runs them, and
//     following the values that instructions give cannot tell a new object
//     from an old one that a built-in function returns.
//   - _PyTraceMalloc_Start checks its argument as C does and then raises
//     NotImplementedError. At start-up a valid -X tracemalloc or
//     PYTHONTRACEMALLOC prints a line on stderr instead, and the program
//     runs (tracemalloc_start_at_init).
//   - The other functions do what C's do while tracemalloc is not tracing;
//     the hooks, the tables of the traces and their lock are left out, and
//     so are _PyTraceMalloc_Init and _PyTraceMalloc_Fini, which make and
//     free them. PyTraceMalloc_Track and PyTraceMalloc_Untrack have no
//     caller.

package vm

import "math"

// tracemalloc_MAX_NFRAME is MAX_NFRAME of tracemalloc.c.
const tracemalloc_MAX_NFRAME = math.MaxUint16

// tracemalloc_not_supported is the message of start().
const tracemalloc_not_supported = "orochi cannot trace memory allocations: its objects are allocated by the Go runtime"

// _PyTraceMalloc_Start starts tracing with tracebacks of max_nframe frames.
// orochi: it always fails (see the top of the file).
func _PyTraceMalloc_Start(ts *ThreadState, max_nframe int) int {
	if max_nframe < 1 || max_nframe > tracemalloc_MAX_NFRAME {
		PyErr_Format(ts, PyExc_ValueError,
			"the number of frames must be in range [1; %i]",
			tracemalloc_MAX_NFRAME)
		return -1
	}
	PyErr_SetString(ts, PyExc_NotImplementedError, tracemalloc_not_supported)
	return -1
}

// tracemalloc_start_at_init is init_interp_main's call of
// _PyTraceMalloc_Start with the number of frames of -X tracemalloc or
// PYTHONTRACEMALLOC. orochi: a number that C accepts prints a line on
// sys.stderr, and the program runs without tracing.
func tracemalloc_start_at_init(ts *ThreadState, nframe int) int {
	if _PyTraceMalloc_Start(ts, nframe) < 0 {
		if !PyErr_ExceptionMatches(ts, PyExc_NotImplementedError) {
			return -1
		}
		PyErr_Clear(ts)
		PySys_WriteStderr(ts, "orochi: -X tracemalloc and PYTHONTRACEMALLOC have no effect: %s\n", tracemalloc_not_supported)
	}
	return 0
}

// _PyTraceMalloc_Stop stops tracing.
func _PyTraceMalloc_Stop() {}

// _PyTraceMalloc_IsTracing reports whether tracemalloc is tracing.
func _PyTraceMalloc_IsTracing() bool { return false }

// _PyTraceMalloc_ClearTraces drops the traces.
func _PyTraceMalloc_ClearTraces() {}

// _PyTraceMalloc_GetTraces returns the list of the traces.
func _PyTraceMalloc_GetTraces() Value { return PyList_New(0).value() }

// _PyTraceMalloc_GetObjectTraceback returns the traceback where obj was
// allocated, or None when it is not traced.
func _PyTraceMalloc_GetObjectTraceback(obj Value) Value { return Py_None }

// _PyTraceMalloc_GetTracebackLimit returns the number of frames of a trace:
// 1 until _PyTraceMalloc_Start sets another one.
func _PyTraceMalloc_GetTracebackLimit() int { return 1 }

// _PyTraceMalloc_GetMemory returns the size of the tables of the traces.
func _PyTraceMalloc_GetMemory() int { return 0 }

// _PyTraceMalloc_GetTracedMemory returns the size of the traced blocks and
// its peak.
func _PyTraceMalloc_GetTracedMemory(ts *ThreadState) Value {
	return PyTuple_Pack(MakeInt(0), MakeInt(0))
}

// _PyTraceMalloc_ResetPeak makes the peak the size of the traced blocks.
func _PyTraceMalloc_ResetPeak() {}

/*[clinic input]
module _tracemalloc
[clinic start generated code]*/
/*[clinic end generated code: output=da39a3ee5e6b4b0d input=708a98302fc46e5f]*/

const _tracemalloc_is_tracing__doc__ = "is_tracing($module, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the tracemalloc module is tracing Python memory allocations."

func _tracemalloc_is_tracing(ts *ThreadState, module Value) Value {
	return PyBool_FromLong(_PyTraceMalloc_IsTracing())
}

const _tracemalloc_clear_traces__doc__ = "clear_traces($module, /)\n" +
	"--\n" +
	"\n" +
	"Clear traces of memory blocks allocated by Python."

func _tracemalloc_clear_traces(ts *ThreadState, module Value) Value {
	_PyTraceMalloc_ClearTraces()
	return Py_None
}

const _tracemalloc__get_traces__doc__ = "_get_traces($module, /)\n" +
	"--\n" +
	"\n" +
	"Get traces of all memory blocks allocated by Python.\n" +
	"\n" +
	"Return a list of (size: int, traceback: tuple) tuples.\n" +
	"traceback is a tuple of (filename: str, lineno: int) tuples.\n" +
	"\n" +
	"Return an empty list if the tracemalloc module is disabled."

func _tracemalloc__get_traces(ts *ThreadState, module Value) Value {
	return _PyTraceMalloc_GetTraces()
}

const _tracemalloc__get_object_traceback__doc__ = "_get_object_traceback($module, obj, /)\n" +
	"--\n" +
	"\n" +
	"Get the traceback where the Python object obj was allocated.\n" +
	"\n" +
	"Return a tuple of (filename: str, lineno: int) tuples.\n" +
	"Return None if the tracemalloc module is disabled or did not\n" +
	"trace the allocation of the object."

func _tracemalloc__get_object_traceback(ts *ThreadState, module, obj Value) Value {
	return _PyTraceMalloc_GetObjectTraceback(obj)
}

const _tracemalloc_start__doc__ = "start($module, nframe=1, /)\n" +
	"--\n" +
	"\n" +
	"Start tracing Python memory allocations.\n" +
	"\n" +
	"Also set the maximum number of frames stored in the traceback of a\n" +
	"trace to nframe."

func _tracemalloc_start(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	nframe := 1

	if !_PyArg_CheckPositional(ts, "start", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	nframe = PyLong_AsInt(ts, args[0])
	if nframe == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = _tracemalloc_start_impl(ts, module, nframe)

exit:
	return return_value
}

func _tracemalloc_start_impl(ts *ThreadState, module Value, nframe int) Value {
	if _PyTraceMalloc_Start(ts, nframe) < 0 {
		return NULL
	}
	return Py_None
}

const _tracemalloc_stop__doc__ = "stop($module, /)\n" +
	"--\n" +
	"\n" +
	"Stop tracing Python memory allocations.\n" +
	"\n" +
	"Also clear traces of memory blocks allocated by Python."

func _tracemalloc_stop(ts *ThreadState, module Value) Value {
	_PyTraceMalloc_Stop()
	return Py_None
}

const _tracemalloc_get_traceback_limit__doc__ = "get_traceback_limit($module, /)\n" +
	"--\n" +
	"\n" +
	"Get the maximum number of frames stored in the traceback of a trace.\n" +
	"\n" +
	"By default, a trace of an allocated memory block only stores\n" +
	"the most recent frame: the limit is 1."

func _tracemalloc_get_traceback_limit(ts *ThreadState, module Value) Value {
	return MakeInt(int64(_PyTraceMalloc_GetTracebackLimit()))
}

const _tracemalloc_get_tracemalloc_memory__doc__ = "get_tracemalloc_memory($module, /)\n" +
	"--\n" +
	"\n" +
	"Get the memory usage in bytes of the tracemalloc module.\n" +
	"\n" +
	"This memory is used internally to trace memory allocations."

func _tracemalloc_get_tracemalloc_memory(ts *ThreadState, module Value) Value {
	return MakeInt(int64(_PyTraceMalloc_GetMemory()))
}

const _tracemalloc_get_traced_memory__doc__ = "get_traced_memory($module, /)\n" +
	"--\n" +
	"\n" +
	"Get the current size and peak size of memory blocks traced by tracemalloc.\n" +
	"\n" +
	"Returns a tuple: (current: int, peak: int)."

func _tracemalloc_get_traced_memory(ts *ThreadState, module Value) Value {
	return _PyTraceMalloc_GetTracedMemory(ts)
}

const _tracemalloc_reset_peak__doc__ = "reset_peak($module, /)\n" +
	"--\n" +
	"\n" +
	"Set the peak size of memory blocks traced by tracemalloc to the current size.\n" +
	"\n" +
	"Do nothing if the tracemalloc module is not tracing memory allocations."

func _tracemalloc_reset_peak(ts *ThreadState, module Value) Value {
	_PyTraceMalloc_ResetPeak()
	return Py_None
}

/*[clinic end generated code: output=9d4d884b156c2ddb input=a9049054013a1b77]*/

var tracemalloc_module_methods = []PyMethodDef{
	{MlName: "is_tracing", MlMeth: methNoargs(_tracemalloc_is_tracing), MlFlags: METH_NOARGS, MlDoc: _tracemalloc_is_tracing__doc__},
	{MlName: "clear_traces", MlMeth: methNoargs(_tracemalloc_clear_traces), MlFlags: METH_NOARGS, MlDoc: _tracemalloc_clear_traces__doc__},
	{MlName: "_get_traces", MlMeth: methNoargs(_tracemalloc__get_traces), MlFlags: METH_NOARGS, MlDoc: _tracemalloc__get_traces__doc__},
	{MlName: "_get_object_traceback", MlMeth: methO(_tracemalloc__get_object_traceback), MlFlags: METH_O, MlDoc: _tracemalloc__get_object_traceback__doc__},
	{MlName: "start", MlMeth: methFastcall(_tracemalloc_start), MlFlags: METH_FASTCALL, MlDoc: _tracemalloc_start__doc__},
	{MlName: "stop", MlMeth: methNoargs(_tracemalloc_stop), MlFlags: METH_NOARGS, MlDoc: _tracemalloc_stop__doc__},
	{MlName: "get_traceback_limit", MlMeth: methNoargs(_tracemalloc_get_traceback_limit), MlFlags: METH_NOARGS, MlDoc: _tracemalloc_get_traceback_limit__doc__},
	{MlName: "get_tracemalloc_memory", MlMeth: methNoargs(_tracemalloc_get_tracemalloc_memory), MlFlags: METH_NOARGS, MlDoc: _tracemalloc_get_tracemalloc_memory__doc__},
	{MlName: "get_traced_memory", MlMeth: methNoargs(_tracemalloc_get_traced_memory), MlFlags: METH_NOARGS, MlDoc: _tracemalloc_get_traced_memory__doc__},
	{MlName: "reset_peak", MlMeth: methNoargs(_tracemalloc_reset_peak), MlFlags: METH_NOARGS, MlDoc: _tracemalloc_reset_peak__doc__},
}

const tracemalloc_module_doc = "Debug module to trace memory blocks allocated by Python."

// tracemalloc_module is the definition of the _tracemalloc module, which
// does not support subinterpreters with a GIL of their own, as C's
// PyModule_Create does not.
var tracemalloc_module = PyModuleDef{
	MName:    "_tracemalloc",
	MDoc:     tracemalloc_module_doc,
	MMethods: tracemalloc_module_methods,
	MSlots:   suggestionsModuleSlots,
}

// PyInit__tracemalloc makes the _tracemalloc module.
func PyInit__tracemalloc(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &tracemalloc_module)
}

func init() {
	PyImport_AppendInittab("_tracemalloc", PyInit__tracemalloc)
}
