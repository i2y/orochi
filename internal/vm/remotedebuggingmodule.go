// Modules/_remote_debugging_module.c and its clinic file of CPython 3.14.6: the
// _remote_debugging module, which reads the stacks and the tasks of another
// CPython process out of its memory. orochi:
//
//   - orochi cannot read another process, and an orochi process has no PyRuntime
//     section to find, so RemoteUnwinder() raises RuntimeError. The message is
//     that of CPython 3.15 for a system without support, where the module of
//     3.14 is not built. python -m asyncio imports the module before it starts
//     its REPL.
//   - As no unwinder can be made, RemoteUnwinder has no methods. It is a static
//     type that the interpreters share, as in the other modules
//     (queuemodule.go); the struct sequence types belong to the module, as in C.

package vm

import "unsafe"

// remoteDebuggingStructSequences are the struct sequence types of the module, in
// the order in which _remote_debugging_exec makes them.
var remoteDebuggingStructSequences = []PyStructSequence_Desc{
	{"_remote_debugging.TaskInfo", "Information about an asyncio task", []PyStructSequence_Field{
		{"task_id", "Task ID (memory address)"},
		{"task_name", "Task name"},
		{"coroutine_stack", "Coroutine call stack"},
		{"awaited_by", "Tasks awaiting this task"},
	}, 4},
	{"_remote_debugging.FrameInfo", "Information about a frame", []PyStructSequence_Field{
		{"filename", "Source code filename"},
		{"lineno", "Line number"},
		{"funcname", "Function name"},
	}, 3},
	{"_remote_debugging.CoroInfo", "Information about a coroutine", []PyStructSequence_Field{
		{"call_stack", "Coroutine call stack"},
		{"task_name", "Task name"},
	}, 2},
	{"_remote_debugging.ThreadInfo", "Information about a thread", []PyStructSequence_Field{
		{"thread_id", "Thread ID"},
		{"frame_info", "Frame information"},
	}, 2},
	{"_remote_debugging.AwaitedInfo", "Information about what a thread is awaiting", []PyStructSequence_Field{
		{"thread_id", "Thread ID"},
		{"awaited_by", "List of tasks awaited by this thread"},
	}, 2},
}

type remoteDebuggingObject struct {
	Object
}

// RemoteDebugging_Type is RemoteUnwinder.
var RemoteDebugging_Type TypeObject

var remoteUnwinderParser = _PyArg_Parser{fname: "RemoteUnwinder",
	keywords: []string{"pid", "all_threads", "only_active_thread", "debug"}}

// _remote_debugging_RemoteUnwinder___init__ is RemoteUnwinder.__init__.
func _remote_debugging_RemoteUnwinder___init__(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwds, nil, &remoteUnwinderParser, 1, 1, 0, false,
		make([]Value, 4))
	if fastargs == nil {
		return -1
	}
	if pid := PyLong_AsInt(ts, fastargs[0]); pid == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	var flags [4]int // by the index of the keyword
	for i := 1; i < len(flags) && i < len(fastargs); i++ {
		if fastargs[i].IsNULL() {
			continue
		}
		if flags[i] = PyObject_IsTrue(ts, fastargs[i]); flags[i] < 0 {
			return -1
		}
	}
	allThreads, onlyActiveThread, debug := flags[1], flags[2], flags[3]
	// Validate that all_threads and only_active_thread are not both True
	if allThreads != 0 && onlyActiveThread != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"all_threads and only_active_thread cannot both be True")
		return -1
	}
	// _Py_RemoteDebug_GetPyRuntimeAddress
	PyErr_SetString(ts, PyExc_RuntimeError,
		"Reading the PyRuntime section is not supported on this platform")
	if debug != 0 {
		_PyErr_FormatFromCause(ts, PyExc_RuntimeError, "Failed to get Python runtime address")
	}
	return -1
}

// _remote_debugging_exec is the Py_mod_exec slot of the module.
func _remote_debugging_exec(ts *ThreadState, m Value) int {
	if PyModule_AddType(ts, m, &RemoteDebugging_Type) < 0 {
		return -1
	}
	for i := range remoteDebuggingStructSequences {
		typ := PyStructSequence_NewType(ts, &remoteDebuggingStructSequences[i])
		if typ == nil || PyModule_AddType(ts, m, typ) < 0 {
			return -1
		}
	}
	return PyModule_AddIntConstant(ts, m, "PROCESS_VM_READV_SUPPORTED", 0)
}

var remote_debugging_module = PyModuleDef{
	MName:  "_remote_debugging",
	MExec:  _remote_debugging_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// PyInit__remote_debugging makes the _remote_debugging module.
func PyInit__remote_debugging(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &remote_debugging_module)
}

func init() {
	RemoteDebugging_Type = TypeObject{
		TpName:      "_remote_debugging.RemoteUnwinder",
		TpBasicsize: int(unsafe.Sizeof(remoteDebuggingObject{})),
		TpDoc:       "RemoteUnwinder(pid): Inspect stack of a remote Python process.",
		TpInit:      _remote_debugging_RemoteUnwinder___init__,
		TpNew:       PyType_GenericNew,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE,
		layout:      layoutOf[remoteDebuggingObject](0),
	}
	registerStaticType(&RemoteDebugging_Type)
	PyImport_AppendInittab("_remote_debugging", PyInit__remote_debugging)
}
