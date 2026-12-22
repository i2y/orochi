// Modules/_remote_debugging/module.c and clinic/module.c.h of CPython 3.15.3:
// the _remote_debugging module, which reads the stacks and the tasks of another
// CPython process out of its memory. orochi:
//
//   - The module is what CPython builds for a system on which it cannot read
//     another process (the last #else branch of _Py_RemoteDebug_GetPyRuntimeAddress
//     in Python/remote_debug.h, and that of get_child_pids_platform in
//     subprocess.c): an orochi process has no PyRuntime section to find. So
//     RemoteUnwinder(), GCMonitor() and get_gc_stats() raise RuntimeError,
//     get_child_pids() raises NotImplementedError and is_python_process() is
//     False. python -m asyncio imports the module before it starts its REPL, and
//     the collectors of profiling.sampling use its result types.
//   - As no unwinder can be made, RemoteUnwinder and GCMonitor have no methods.
//     BinaryWriter and BinaryReader, the file format of
//     profiling.sampling, are not there.
//   - RemoteUnwinder and GCMonitor are static types that the interpreters
//     share and stand for the heap types of C (see specSlots of TypeObject),
//     as in the other modules (queuemodule.go); the struct sequence types
//     belong to the module, as in C.

package vm

// Flags of the status of a thread in ThreadInfo (_remote_debugging.h).
const (
	THREAD_STATUS_HAS_GIL       = 1 << 0
	THREAD_STATUS_ON_CPU        = 1 << 1
	THREAD_STATUS_UNKNOWN       = 1 << 2
	THREAD_STATUS_GIL_REQUESTED = 1 << 3
	THREAD_STATUS_HAS_EXCEPTION = 1 << 4
	THREAD_STATUS_MAIN_THREAD   = 1 << 5
)

// remoteDebuggingStructSequences are the struct sequence types of the module, in
// the order in which _remote_debugging_exec makes them.
var remoteDebuggingStructSequences = []PyStructSequence_Desc{
	{"_remote_debugging.TaskInfo", "Information about an asyncio task or future", []PyStructSequence_Field{
		{"task_id", "Task ID (memory address)"},
		{"task_name", "Task name"},
		{"coroutine_stack", "Coroutine call stack"},
		{"awaited_by", "Tasks awaiting this task"},
		{"is_future", "Whether this node is a plain Future rather than a Task"},
	}, 4},
	{"_remote_debugging.LocationInfo", "Source location information: (lineno, end_lineno, col_offset, end_col_offset)", []PyStructSequence_Field{
		{"lineno", "Line number"},
		{"end_lineno", "End line number"},
		{"col_offset", "Column offset"},
		{"end_col_offset", "End column offset"},
	}, 4},
	{"_remote_debugging.FrameInfo", "Information about a frame", []PyStructSequence_Field{
		{"filename", "Source code filename"},
		{"location", "LocationInfo structseq or None for synthetic frames"},
		{"funcname", "Function name"},
		{"opcode", "Opcode being executed (None if not gathered)"},
	}, 4},
	{"_remote_debugging.CoroInfo", "Information about a coroutine", []PyStructSequence_Field{
		{"call_stack", "Coroutine call stack"},
		{"task_name", "Task name"},
	}, 2},
	{"_remote_debugging.ThreadInfo", "Information about a thread", []PyStructSequence_Field{
		{"thread_id", "Thread ID"},
		{"status", "Thread status (flags: HAS_GIL, ON_CPU, UNKNOWN or legacy enum)"},
		{"frame_info", "Frame information"},
	}, 3},
	{"_remote_debugging.InterpreterInfo", "Information about an interpreter", []PyStructSequence_Field{
		{"interpreter_id", "Interpreter ID"},
		{"threads", "List of threads in this interpreter"},
	}, 2},
	{"_remote_debugging.AwaitedInfo", "Information about what a thread is awaiting", []PyStructSequence_Field{
		{"thread_id", "Thread ID"},
		{"awaited_by", "List of tasks awaited by this thread"},
	}, 2},
	{"_remote_debugging.GCStatsInfo", "Information about a garbage collector stats sample", []PyStructSequence_Field{
		{"gen", "GC generation number"},
		{"iid", "Interpreter ID"},
		{"ts_start", "Raw timestamp at collection start"},
		{"ts_stop", "Raw timestamp at collection stop"},
		{"collections", "Total number of collections"},
		{"collected", "Total number of collected objects"},
		{"uncollectable", "Total number of uncollectable objects"},
		{"candidates", "Total objects considered and traversed"},
		{"heap_size", "Number of live objects"},
		{"duration", "Total collection time, in seconds"},
	}, 10},
}

const _remote_debugging_zstd_available__doc__ = "zstd_available($module, /)\n" +
	"--\n" +
	"\n" +
	"Check if zstd compression is available.\n" +
	"\n" +
	"Returns:\n" +
	"    True if zstd available, False otherwise"

const _remote_debugging_get_child_pids__doc__ = "get_child_pids($module, /, pid, *, recursive=True)\n" +
	"--\n" +
	"\n" +
	"Get all child process IDs of the given process.\n" +
	"\n" +
	"  pid\n" +
	"    Process ID of the parent process\n" +
	"  recursive\n" +
	"    If True, return all descendants (children, grandchildren, etc.).\n" +
	"    If False, return only direct children.\n" +
	"\n" +
	"Returns a list of child process IDs.  Returns an empty list if no\n" +
	"children are found.\n" +
	"\n" +
	"This function provides a snapshot of child processes at a moment in\n" +
	"time.  Child processes may exit or new ones may be created after the\n" +
	"list is returned.\n" +
	"\n" +
	"Raises:\n" +
	"    OSError: If unable to enumerate processes\n" +
	"    NotImplementedError: If not supported on this platform"

const _remote_debugging_is_python_process__doc__ = "is_python_process($module, /, pid)\n" +
	"--\n" +
	"\n" +
	"Check if a process is a Python process."

const _remote_debugging_get_gc_stats__doc__ = "get_gc_stats($module, /, pid, *, all_interpreters=False)\n" +
	"--\n" +
	"\n" +
	"Get garbage collector statistics from external Python process.\n" +
	"\n" +
	"  all_interpreters\n" +
	"    If True, return GC statistics from all interpreters.\n" +
	"    If False, return only from main interpreter.\n" +
	"\n" +
	"Returns:\n" +
	"    list of GCStatsInfo: A list of stats samples containing:\n" +
	"        - gen: GC generation number.\n" +
	"        - iid: Interpreter ID.\n" +
	"        - ts_start: Raw timestamp at collection start.\n" +
	"        - ts_stop: Raw timestamp at collection stop.\n" +
	"        - collections: Total number of collections.\n" +
	"        - collected: Total number of collected objects.\n" +
	"        - uncollectable: Total number of uncollectable objects.\n" +
	"        - candidates: Total objects considered and traversed.\n" +
	"        - duration: Total collection time, in seconds.\n" +
	"\n" +
	"Raises:\n" +
	"    RuntimeError: If the target process cannot be inspected or if its\n" +
	"        debug offsets or GC stats layout are incompatible."

type remoteDebuggingObject struct {
	Object
}

var (
	RemoteDebugging_Type TypeObject // RemoteUnwinder
	GCMonitor_Type       TypeObject
)

// _Py_RemoteDebug_ReadDebugOffsets sets the exception of a system on which the
// PyRuntime section of a process cannot be found, and the ones that debug adds
// to it. It always fails.
func _Py_RemoteDebug_ReadDebugOffsets(ts *ThreadState, debug int) int {
	PyErr_SetString(ts, PyExc_RuntimeError,
		"Reading the PyRuntime section is not supported on this platform")
	if debug != 0 {
		_PyErr_FormatFromCause(ts, PyExc_RuntimeError, "Failed to read debug offsets")
	}
	return -1
}

// remoteDebuggingArgs parses the arguments pid and the keyword-only ones after it,
// which are truth values except those that ints names. values holds the
// defaults, and takes what was passed; values[0] is the pid.
func remoteDebuggingArgs(ts *ThreadState, parser *_PyArg_Parser, args []Value, nargs int, kwds *DictObject,
	kwnames *TupleObject, ints map[string]bool, values []int) bool {
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, kwds, kwnames, parser, 1, 1, 0, false,
		make([]Value, len(values)))
	if unpacked == nil {
		return false
	}
	for i := range values {
		if i >= len(unpacked) || unpacked[i].IsNULL() {
			continue
		}
		if i == 0 || ints[parser.keywords[i]] {
			values[i] = PyLong_AsInt(ts, unpacked[i])
			if values[i] == -1 && PyErr_Occurred(ts) != nil {
				return false
			}
		} else if values[i] = PyObject_IsTrue(ts, unpacked[i]); values[i] < 0 {
			return false
		}
	}
	return true
}

var (
	remoteUnwinderParser = _PyArg_Parser{fname: "RemoteUnwinder", keywords: []string{"pid", "all_threads",
		"only_active_thread", "mode", "debug", "skip_non_matching_threads", "native", "gc", "opcodes",
		"cache_frames", "stats"}}
	remoteUnwinderInts     = map[string]bool{"mode": true}
	remoteGCMonitorParser  = _PyArg_Parser{fname: "GCMonitor", keywords: []string{"pid", "debug"}}
	remoteChildPidsParser  = _PyArg_Parser{fname: "get_child_pids", keywords: []string{"pid", "recursive"}}
	remoteIsProcessParser  = _PyArg_Parser{fname: "is_python_process", keywords: []string{"pid"}}
	remoteGetGCStatsParser = _PyArg_Parser{fname: "get_gc_stats", keywords: []string{"pid", "all_interpreters"}}
)

// _remote_debugging_RemoteUnwinder___init__ is RemoteUnwinder.__init__.
func _remote_debugging_RemoteUnwinder___init__(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	values := [11]int{5: 1} // skip_non_matching_threads
	if !remoteDebuggingArgs(ts, &remoteUnwinderParser, args.ObItem, len(args.ObItem), kwds, nil,
		remoteUnwinderInts, values[:]) {
		return -1
	}
	allThreads, onlyActiveThread, debug := values[1], values[2], values[4]
	if allThreads != 0 && onlyActiveThread != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"all_threads and only_active_thread cannot both be True")
		return -1
	}
	return _Py_RemoteDebug_ReadDebugOffsets(ts, debug)
}

// _remote_debugging_GCMonitor___init__ is GCMonitor.__init__.
func _remote_debugging_GCMonitor___init__(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	var values [2]int
	if !remoteDebuggingArgs(ts, &remoteGCMonitorParser, args.ObItem, len(args.ObItem), kwds, nil, nil, values[:]) {
		return -1
	}
	return _Py_RemoteDebug_ReadDebugOffsets(ts, values[1])
}

func _remote_debugging_zstd_available(ts *ThreadState, module Value) Value {
	return Py_False
}

func _remote_debugging_get_child_pids(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	values := [2]int{1: 1}
	if !remoteDebuggingArgs(ts, &remoteChildPidsParser, args, builtinNargs(args, kwnames), nil, kwnames, nil, values[:]) {
		return NULL
	}
	PyErr_SetString(ts, PyExc_NotImplementedError,
		"Subprocess enumeration not supported on this platform")
	return NULL
}

func _remote_debugging_is_python_process(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var values [1]int
	if !remoteDebuggingArgs(ts, &remoteIsProcessParser, args, builtinNargs(args, kwnames), nil, kwnames, nil, values[:]) {
		return NULL
	}
	return Py_False
}

func _remote_debugging_get_gc_stats(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var values [2]int
	if !remoteDebuggingArgs(ts, &remoteGetGCStatsParser, args, builtinNargs(args, kwnames), nil, kwnames, nil, values[:]) {
		return NULL
	}
	_Py_RemoteDebug_ReadDebugOffsets(ts, 1)
	return NULL
}

// _remote_debugging_exec is the Py_mod_exec slot of the module.
func _remote_debugging_exec(ts *ThreadState, m Value) int {
	if PyModule_AddType(ts, m, &RemoteDebugging_Type) < 0 || PyModule_AddType(ts, m, &GCMonitor_Type) < 0 {
		return -1
	}
	for i := range remoteDebuggingStructSequences {
		typ := PyStructSequence_NewType(ts, &remoteDebuggingStructSequences[i])
		if typ == nil || PyModule_AddType(ts, m, typ) < 0 {
			return -1
		}
	}
	for _, c := range []struct {
		name  string
		value int64
	}{
		{"PROCESS_VM_READV_SUPPORTED", 0},
		{"THREAD_STATUS_HAS_GIL", THREAD_STATUS_HAS_GIL},
		{"THREAD_STATUS_ON_CPU", THREAD_STATUS_ON_CPU},
		{"THREAD_STATUS_UNKNOWN", THREAD_STATUS_UNKNOWN},
		{"THREAD_STATUS_GIL_REQUESTED", THREAD_STATUS_GIL_REQUESTED},
		{"THREAD_STATUS_HAS_EXCEPTION", THREAD_STATUS_HAS_EXCEPTION},
		{"THREAD_STATUS_MAIN_THREAD", THREAD_STATUS_MAIN_THREAD},
	} {
		if PyModule_AddIntConstant(ts, m, c.name, c.value) < 0 {
			return -1
		}
	}
	return 0
}

var remote_debugging_module = PyModuleDef{
	MName: "_remote_debugging",
	MMethods: []PyMethodDef{
		{MlName: "zstd_available", MlMeth: methNoargs(_remote_debugging_zstd_available), MlFlags: METH_NOARGS, MlDoc: _remote_debugging_zstd_available__doc__},
		{MlName: "get_child_pids", MlMeth: methFastcallKw(_remote_debugging_get_child_pids), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _remote_debugging_get_child_pids__doc__},
		{MlName: "is_python_process", MlMeth: methFastcallKw(_remote_debugging_is_python_process), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _remote_debugging_is_python_process__doc__},
		{MlName: "get_gc_stats", MlMeth: methFastcallKw(_remote_debugging_get_gc_stats), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _remote_debugging_get_gc_stats__doc__},
	},
	MExec:  _remote_debugging_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// PyInit__remote_debugging makes the _remote_debugging module.
func PyInit__remote_debugging(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &remote_debugging_module)
}

func init() {
	for _, t := range []struct {
		typ       *TypeObject
		name, doc string
		basicsize int
		init      func(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int
	}{
		{&RemoteDebugging_Type, "_remote_debugging.RemoteUnwinder", "RemoteUnwinder(pid): Inspect stack of a remote Python process.", 18712 /* sizeof(RemoteUnwinderObject) on macOS */, _remote_debugging_RemoteUnwinder___init__},
		{&GCMonitor_Type, "_remote_debugging.GCMonitor", "GCMonitor(pid): Monitor GC events of a remote Python process.", 17328 /* sizeof(GCMonitorObject) on macOS */, _remote_debugging_GCMonitor___init__},
	} {
		*t.typ = TypeObject{
			TpName:      t.name,
			specSlots:   true,
			TpBasicsize: t.basicsize,
			TpDoc:       t.doc,
			TpInit:      t.init,
			TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE,
			layout:      layoutOf[remoteDebuggingObject](0),
		}
		registerStaticType(t.typ)
	}
	PyImport_AppendInittab("_remote_debugging", PyInit__remote_debugging)
}
