// Translates Python/sysmodule.c and Python/clinic/sysmodule.c.h of
// CPython 3.15.3: the sys module. With it is what other C files give the
// sys module: PyFloat_GetInfo of Objects/floatobject.c, PyLong_GetInfo of
// Objects/longobject.c, PyThread_GetInfo of Python/thread.c, Py_GetVersion
// of Python/getversion.c, Py_GetBuildInfo (Modules/getbuildinfo.c),
// Py_GetCompiler (Python/getcompiler.c), Py_GetCopyright of
// Python/getcopyright.c, Py_GetPlatform of Python/getplatform.c, and the
// list of Python/stdlib_module_names.h.
//
// orochi: left out are
//   - the calling of trace and profile functions: sys.settrace and
//     sys.setprofile audit and keep the function, which sys.gettrace and
//     sys.getprofile return, but the interpreter loop does not call it
//     (call_trampoline, profile_trampoline, trace_trampoline and the
//     callbacks of Python/legacy_tracing.c are left out);
//   - sys._settraceallthreads and sys._setprofileallthreads, which set the
//     trace and profile functions of every thread state: orochi keeps
//     one of each for the interpreter (see sysState);
//   - the functions of other platforms and builds: gettotalrefcount,
//     getwindowsversion, _enablelegacywindowsfsencoding,
//     getandroidapilevel, _emscripten_info, mdebug, the Py_STATS
//     functions, and sys.dllhandle, winver and _vpath. What a build
//     without pymalloc, the perf trampoline, the remote debugger and the
//     JIT does is what sys._debugmallocstats, getallocatedblocks,
//     activate_stack_trampoline, remote_exec and _dump_tracelets do here;
//   - the legacy embedding API: PySys_AddWarnOption(Unicode),
//     PySys_ResetWarnOptions, PySys_HasWarnOptions, PySys_AddXOption,
//     PySys_GetXOptions and their lists from before the initialization,
//     PySys_SetPath, PySys_SetArgv(Ex) and makepathobject;
//   - the DTrace probe of audit events, the free-threaded build's code
//     (Py_GIL_DISABLED) and _PySys_FiniTypes (static types are not
//     finalized).
//
// What CPython keeps for sys in PyInterpreterState and PyThreadState that
// Interpreter and ThreadState do not have is in sysState.

package vm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
	"weak"

	"github.com/i2y/orochi/internal/version"
)

// sysState holds what CPython keeps for the sys module in
// PyInterpreterState and PyThreadState and Interpreter and ThreadState do
// not have.
//
// orochi: sysStateOf finds it in a table keyed by a weak pointer to the
// interpreter, until these are fields of Interpreter. CPython keeps the
// trace and profile functions per thread state (tstate->c_traceobj,
// c_profileobj); orochi keeps one of each for the interpreter, which the
// interpreter loop does not call (see the top of the file), so a thread's
// sys.gettrace() and sys.getprofile() return what any thread set last.
type sysState struct {
	// auditHooks is interp->audit_hooks: the list of the hooks that
	// sys.addaudithook added, or NULL.
	auditHooks Value

	// traceObj and profileObj are the functions of sys.settrace() and
	// sys.setprofile(), or NULL.
	traceObj   Value
	profileObj Value

	// unsupportedOperation is the io.UnsupportedOperation of the
	// standard streams of stdio.go, made when first needed.
	unsupportedOperation Value

	// dlopenflags is interp->imports.dlopenflags: the flags of
	// sys.setdlopenflags(), which orochi keeps and does not use, as there
	// is no dynamic loading.
	dlopenflags int
}

// DEFAULT_INTERVAL is the default switch interval in microseconds
// (Python/ceval_gil.c).
const DEFAULT_INTERVAL = 5000

// sysStates maps each interpreter to its sysState.
var sysStates struct {
	sync.Mutex
	m map[weak.Pointer[Interpreter]]*sysState
}

// sysStateOf returns the sysState of interp, making it the first time.
func sysStateOf(interp *Interpreter) *sysState {
	key := weak.Make(interp)
	sysStates.Lock()
	defer sysStates.Unlock()
	st := sysStates.m[key]
	if st == nil {
		if sysStates.m == nil {
			sysStates.m = make(map[weak.Pointer[Interpreter]]*sysState)
		}
		st = &sysState{dlopenflags: _Py_DLOPEN_FLAGS}
		sysStates.m[key] = st
		runtime.AddCleanup(interp, func(key weak.Pointer[Interpreter]) {
			sysStates.Lock()
			delete(sysStates.m, key)
			sysStates.Unlock()
		}, key)
	}
	return st
}

// _PySys_GetRequiredAttr returns sys.name, or raises RuntimeError
// "lost sys.%U" when it does not exist.
func _PySys_GetRequiredAttr(ts *ThreadState, name Value) Value {
	if !PyUnicode_Check(name) {
		return PyErr_Format(ts, PyExc_TypeError, "attribute name must be string, not '%.200s'", Py_TYPE(name).TpName)
	}
	sysdict := ts.interp.sysdict
	if sysdict == nil {
		PyErr_SetString(ts, PyExc_RuntimeError, "no sys module")
		return NULL
	}
	var value Value
	if PyDict_GetItemRef(ts, sysdict.value(), name, &value) == 0 {
		PyErr_Format(ts, PyExc_RuntimeError, "lost sys.%U", name)
	}
	return value
}

// _PySys_GetRequiredAttrString is _PySys_GetRequiredAttr with a Go string.
func _PySys_GetRequiredAttrString(ts *ThreadState, name string) Value {
	sysdict := ts.interp.sysdict
	if sysdict == nil {
		PyErr_SetString(ts, PyExc_RuntimeError, "no sys module")
		return NULL
	}
	var value Value
	if PyDict_GetItemStringRef(ts, sysdict.value(), name, &value) == 0 {
		PyErr_Format(ts, PyExc_RuntimeError, "lost sys.%s", name)
	}
	return value
}

// _PySys_GetOptionalAttr stores sys.name in *value and returns 1, or
// stores NULL and returns 0 when it does not exist, or returns -1 with an
// exception.
func _PySys_GetOptionalAttr(ts *ThreadState, name Value, value *Value) int {
	if !PyUnicode_Check(name) {
		PyErr_Format(ts, PyExc_TypeError, "attribute name must be string, not '%.200s'", Py_TYPE(name).TpName)
		*value = NULL
		return -1
	}
	sysdict := ts.interp.sysdict
	if sysdict == nil {
		*value = NULL
		return 0
	}
	return PyDict_GetItemRef(ts, sysdict.value(), name, value)
}

// _PySys_GetOptionalAttrString is _PySys_GetOptionalAttr with a Go string.
func _PySys_GetOptionalAttrString(ts *ThreadState, name string, value *Value) int {
	sysdict := ts.interp.sysdict
	if sysdict == nil {
		*value = NULL
		return 0
	}
	return PyDict_GetItemStringRef(ts, sysdict.value(), name, value)
}

// PySys_GetObject returns sys.name, or NULL with no exception set.
func PySys_GetObject(ts *ThreadState, name string) Value {
	sysdict := ts.interp.sysdict
	if sysdict == nil {
		return NULL
	}
	exc := PyErr_GetRaisedException(ts)
	var value Value
	_ = PyDict_GetItemStringRef(ts, sysdict.value(), name, &value)
	/* XXX Suppress a new exception if it was raised and restore
	 * the old one. */
	if PyErr_Occurred(ts) != nil {
		PyErr_FormatUnraisable(ts, "Exception ignored in PySys_GetObject()")
	}
	PyErr_SetRaisedException(ts, exc)
	return value
}

// sys_set_object sets sys.key to v, or deletes it when v is NULL.
func sys_set_object(ts *ThreadState, interp *Interpreter, key, v Value) int {
	if key.IsNULL() {
		return -1
	}
	sd := interp.sysdict
	if sd == nil {
		PyErr_SetString(ts, PyExc_RuntimeError, "no sys module")
		return -1
	}
	if v.IsNULL() {
		if PyDict_Pop(ts, sd.value(), key, nil) < 0 {
			return -1
		}
		return 0
	} else {
		return PyDict_SetItem(ts, sd.value(), key, v)
	}
}

// _PySys_SetAttr sets sys.key to v, or deletes it when v is NULL.
func _PySys_SetAttr(ts *ThreadState, key, v Value) int {
	interp := ts.interp
	return sys_set_object(ts, interp, key, v)
}

// sys_set_object_str is sys_set_object with a Go string.
func sys_set_object_str(ts *ThreadState, interp *Interpreter, name string, v Value) int {
	var key Value
	if !v.IsNULL() {
		key = PyUnicode_InternFromString(ts, name).value()
	} else {
		key = PyUnicode_FromString(name)
	}
	r := sys_set_object(ts, interp, key, v)
	return r
}

// PySys_SetObject sets sys.name to v, or deletes it when v is NULL.
func PySys_SetObject(ts *ThreadState, name string, v Value) int {
	interp := ts.interp
	return sys_set_object_str(ts, interp, name, v)
}

// _PySys_ClearAttrString sets sys.name to None, for the finalization of
// the interpreter.
func _PySys_ClearAttrString(ts *ThreadState, interp *Interpreter, name string, verbose int) int {
	if verbose != 0 {
		PySys_WriteStderr(ts, "# clear sys.%s\n", name)
	}
	/* To play it safe, we set the attr to None instead of deleting it. */
	if PyDict_SetItemString(ts, interp.sysdict.value(), name, Py_None) < 0 {
		return -1
	}
	return 0
}

// Py_AuditHookFunction is the type of the hooks of PySys_AddAuditHook.
// orochi: it takes the thread state first, as the functions of the
// runtime do; userData is what PySys_AddAuditHook was given.
type Py_AuditHookFunction func(ts *ThreadState, event string, args Value, userData any) int

// _Py_AuditHookEntry is an entry of the list of the runtime's audit hooks.
type _Py_AuditHookEntry struct {
	next          atomic.Pointer[_Py_AuditHookEntry]
	hookCFunction Py_AuditHookFunction
	userData      any
}

// _PyRuntime_audit_hooks is the list of the audit hooks that
// PySys_AddAuditHook added, for every interpreter of the process
// (CPython's _PyRuntime.audit_hooks). orochi: head and next are atomic
// pointers, read without the mutex as C reads them.
var _PyRuntime_audit_hooks struct {
	mutex sync.Mutex
	head  atomic.Pointer[_Py_AuditHookEntry]
}

// sysAuditHookInterps counts the interpreters that have audit hooks of
// sys.addaudithook. orochi: it lets should_audit answer without finding
// the interpreter's sysState while no interpreter has any.
var sysAuditHookInterps atomic.Int32

// Py_InterpreterAuditHook is the audit hook of the embedder of an
// interpreter: it is called with the name and the tuple of arguments of
// each audit event that the interpreter raises, and returns 0, or -1 with
// an exception set to abort the operation that raised the event.
type Py_InterpreterAuditHook func(ts *ThreadState, event string, args Value) int

// PySys_SetInterpreterAuditHook makes hook the audit hook of the embedder
// of interp, or removes it (nil). orochi's own: CPython's embedders have
// the hooks of PySys_AddAuditHook, which are the process's. It is called
// after those and before the hooks of sys.addaudithook, and the clearing
// of the interpreter removes it, after its event
// cpython.PyInterpreterState_Clear. The interpreter's threads read it
// holding its GIL, so it is set before they run, or holding the GIL.
func PySys_SetInterpreterAuditHook(interp *Interpreter, hook Py_InterpreterAuditHook) {
	interp.embedderAuditHook = hook
}

// should_audit returns 1 if there are audit hooks to call for an event of
// interp, else 0.
func should_audit(interp *Interpreter) int {
	/* interp must not be NULL, but test it just in case for extra safety */
	if interp == nil {
		return 0
	}
	// orochi: PyDTrace_AUDIT_ENABLED() is always false (no DTrace probe).
	if _PyRuntime_audit_hooks.head.Load() != nil || interp.embedderAuditHook != nil ||
		(sysAuditHookInterps.Load() != 0 && !sysStateOf(interp).auditHooks.IsNULL()) {
		return 1
	}
	return 0
}

// sysAuditBuildValue builds the arguments of an audit event.
//
// orochi: it stands in for Py_VaBuildValue with the format of the C
// caller, the arguments being Go values of the units of the format: a
// Value is "O" (a NULL one is an error, as Py_BuildValue's "O" with NULL),
// a Go string "s", a []byte "y", a cstring "s" or "z" (None when it is NULL), a Go
// integer "i" or "n", a bool "p", a float64 "d", a *TypeObject, a
// *StrObject or a *TupleObject "O", and nil "z" with NULL (None). One
// argument gives that object, which sys_audit_tstate uses as the tuple of
// arguments when it is a tuple, as C's format "O" does; to pass a tuple as
// the only argument (C's "(O)"), the caller passes PyTuple_Pack of it.
// Several arguments give the tuple of them.
func sysAuditBuildValue(ts *ThreadState, args []any) Value {
	items := make([]Value, len(args))
	for i, a := range args {
		var v Value
		switch a := a.(type) {
		case Value:
			v = a
			if v.IsNULL() {
				if PyErr_Occurred(ts) == nil {
					PyErr_SetString(ts, PyExc_SystemError, "NULL object passed to Py_BuildValue")
				}
				return NULL
			}
		case string:
			v = PyUnicode_FromString(a)
		case cstring:
			if a.isNULL() {
				v = Py_None
			} else {
				v = PyUnicode_FromString(a.s)
			}
		case []byte:
			v = PyBytes_FromStringAndSize(string(a))
		case int:
			v = PyLong_FromLong(int64(a))
		case int32:
			v = PyLong_FromLong(int64(a))
		case int64:
			v = PyLong_FromLong(a)
		case uint32:
			v = PyLong_FromLong(int64(a))
		case bool:
			v = PyBool_FromLong(a)
		case float64:
			v = PyFloat_FromDouble(a)
		case *TypeObject:
			v = typeValue(a)
		case *StrObject:
			v = a.value()
		case *TupleObject:
			v = a.value()
		case nil:
			v = Py_None
		default:
			// A unit that the format does not have, as do_mkvalue's
			// default case.
			PyErr_SetString(ts, PyExc_SystemError,
				"bad format char passed to Py_BuildValue")
			return NULL
		}
		items[i] = v
	}
	if len(items) == 1 {
		return items[0]
	}
	return tupleFromSlice(items).value()
}

// sys_audit_tstate calls the audit hooks for the event with the
// arguments args (see sysAuditBuildValue). It returns 0, or -1 with the
// exception of a hook.
func sys_audit_tstate(ts *ThreadState, event string, args []any) int {
	var eventName, eventArgs, hooks, hook, exc Value
	var is *Interpreter
	var auditHooks Value
	res := -1

	if ts == nil {
		/* Audit hooks cannot be called with a NULL thread state */
		return 0
	}

	/* Early exit when no hooks are registered */
	is = ts.interp
	if should_audit(is) == 0 {
		return 0
	}

	// orochi: no DTrace probe (PyDTrace_AUDIT_ENABLED).

	exc = PyErr_GetRaisedException(ts)

	/* Initialize event args now */
	if len(args) > 0 {
		eventArgs = sysAuditBuildValue(ts, args)
		if !eventArgs.IsNULL() && !PyTuple_Check(eventArgs) {
			argTuple := PyTuple_Pack(eventArgs)
			eventArgs = argTuple
		}
	} else {
		eventArgs = PyTuple_New(0).value()
	}
	if eventArgs.IsNULL() {
		goto exit
	}

	/* Call global hooks
	 *
	 * We don't worry about any races on hooks getting added,
	 * since that would not leave is in an inconsistent state. */
	for e := _PyRuntime_audit_hooks.head.Load(); e != nil; e = e.next.Load() {
		if e.hookCFunction(ts, event, eventArgs, e.userData) < 0 {
			goto exit
		}
	}

	/* Call interpreter hooks */
	// orochi: the hook of the embedder first (PySys_SetInterpreterAuditHook).
	if hook := is.embedderAuditHook; hook != nil && hook(ts, event, eventArgs) < 0 {
		goto exit
	}
	if sysAuditHookInterps.Load() != 0 {
		auditHooks = sysStateOf(is).auditHooks
	}
	if !auditHooks.IsNULL() {
		eventName = PyUnicode_FromString(event)
		if eventName.IsNULL() {
			goto exit
		}

		hooks = PyObject_GetIter(ts, auditHooks)
		if hooks.IsNULL() {
			goto exit
		}

		/* Disallow tracing in hooks unless explicitly enabled */
		ts.tracing++ // PyThreadState_EnterTracing
		for {
			hook = PyIter_Next(ts, hooks)
			if hook.IsNULL() {
				break
			}
			var o Value
			canTrace := PyObject_GetOptionalAttr(ts, hook, _Py_ID.__cantrace__.value(), &o)
			if !o.IsNULL() {
				canTrace = PyObject_IsTrue(ts, o)
			}
			if canTrace < 0 {
				break
			}
			if canTrace != 0 {
				ts.tracing-- // PyThreadState_LeaveTracing
			}
			args := []Value{eventName, eventArgs}
			o = PyObject_Vectorcall(ts, hook, args, nil)
			if canTrace != 0 {
				ts.tracing++
			}
			if o.IsNULL() {
				break
			}
			hook = NULL
		}
		ts.tracing--
		if PyErr_Occurred(ts) != nil {
			goto exit
		}
	}

	res = 0

exit:
	if res == 0 {
		PyErr_SetRaisedException(ts, exc)
	}

	return res
}

// _PySys_Audit raises the audit event named event, with the arguments
// args (see sysAuditBuildValue). It returns 0, or -1 with the exception of
// a hook.
func _PySys_Audit(ts *ThreadState, event string, args ...any) int {
	res := sys_audit_tstate(ts, event, args)
	return res
}

// PySys_Audit is _PySys_Audit for the current thread state, ts.
func PySys_Audit(ts *ThreadState, event string, args ...any) int {
	res := sys_audit_tstate(ts, event, args)
	return res
}

// PySys_AuditTuple raises the audit event named event with the tuple of
// arguments args (NULL for none).
func PySys_AuditTuple(ts *ThreadState, event string, args Value) int {
	if args.IsNULL() {
		return _PySys_Audit(ts, event)
	}

	if !PyTuple_Check(args) {
		PyErr_Format(ts, PyExc_TypeError, "args must be tuple, got %s", Py_TYPE(args).TpName)
		return -1
	}
	return _PySys_Audit(ts, event, args)
}

/* We expose this function primarily for our own cleanup during
 * finalization. In general, it should not need to be called,
 * and as such the function is not exported.
 *
 * Must be finalizing to clear hooks */
//
// orochi: the hooks that PySys_AddAuditHook adds are the process's
// (_PyRuntime_audit_hooks), as in CPython, whose runtime state is the
// process's; orochi's _PyRuntimeState is a run's, so clearing them at
// the end of a run clears them for the other runs of the process too. An
// interpreter made without a configuration has no runtime state, and no
// finalization to check.
func _PySys_ClearAuditHooks(ts *ThreadState) {
	if ts == nil {
		return
	}

	runtime := ts.interp.config.runtime
	/* The hooks are global so we have to check for runtime finalization. */
	if runtime != nil {
		finalizing := _PyRuntimeState_GetFinalizing(runtime)
		if finalizing != ts {
			return
		}
	}

	config := _PyInterpreterState_GetConfig(ts.interp)
	if config.Verbose != 0 {
		PySys_WriteStderr(ts, "# clear sys.audit hooks\n")
	}

	/* Hooks can abort later hooks for this event, but cannot
	   abort the clear operation itself. */
	_PySys_Audit(ts, "cpython._PySys_ClearAuditHooks")
	PyErr_Clear(ts)

	/* We don't worry about the very unlikely race right here,
	 * since it's entirely benign.  Nothing else removes entries
	 * from the list and adding an entry right now would not cause
	 * any trouble. */
	_PyRuntime_audit_hooks.head.Store(nil)
}

// add_audit_hook_entry_unlocked appends entry to the runtime's audit
// hooks; the caller holds their mutex.
func add_audit_hook_entry_unlocked(entry *_Py_AuditHookEntry) {
	if _PyRuntime_audit_hooks.head.Load() == nil {
		_PyRuntime_audit_hooks.head.Store(entry)
	} else {
		last := _PyRuntime_audit_hooks.head.Load()
		for last.next.Load() != nil {
			last = last.next.Load()
		}
		last.next.Store(entry)
	}
}

// PySys_AddAuditHook adds hook to the audit hooks of every interpreter of
// the process; userData is passed to it. ts is nil when no interpreter
// runs yet (CPython's PySys_AddAuditHook before the runtime is
// initialized).
func PySys_AddAuditHook(ts *ThreadState, hook Py_AuditHookFunction, userData any) int {
	/* tstate can be NULL, so access directly _PyRuntime:
	   PySys_AddAuditHook() can be called before Python is initialized. */

	/* Invoke existing audit hooks to allow them an opportunity to abort. */
	/* Cannot invoke hooks until we are initialized */
	if ts != nil {
		if _PySys_Audit(ts, "sys.addaudithook") < 0 {
			if PyErr_ExceptionMatches(ts, PyExc_RuntimeError) {
				/* We do not report errors derived from RuntimeError */
				PyErr_Clear(ts)
				return 0
			}
			return -1
		}
	}

	e := &_Py_AuditHookEntry{}
	e.hookCFunction = hook
	e.userData = userData

	_PyRuntime_audit_hooks.mutex.Lock()
	add_audit_hook_entry_unlocked(e)
	_PyRuntime_audit_hooks.mutex.Unlock()

	return 0
}

var sys_addaudithook_parser = _PyArg_Parser{keywords: []string{"hook"}, fname: "addaudithook"}

// sys_addaudithook is the parsing of sys.addaudithook's arguments that
// Argument Clinic generates.
func sys_addaudithook(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var hook Value
	if !_PyArg_UnpackKeywordsTo(ts, &sys_addaudithook_parser, args, nargs, nil, kwnames,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, &hook) {
		return NULL
	}
	return sys_addaudithook_impl(ts, module, hook)
}

// sys_addaudithook_impl is sys.addaudithook(hook): adds a new audit hook
// callback.
func sys_addaudithook_impl(ts *ThreadState, module, hook Value) Value {
	/* Invoke existing audit hooks to allow them an opportunity to abort. */
	if _PySys_Audit(ts, "sys.addaudithook") < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_Exception) {
			/* We do not report errors derived from Exception */
			PyErr_Clear(ts)
			return Py_None
		}
		return NULL
	}

	st := sysStateOf(ts.interp)
	if st.auditHooks.IsNULL() {
		st.auditHooks = PyList_New(0).value()
		/* Avoid having our list of hooks show up in the GC module */
		// orochi: PyObject_GC_UnTrack disappears (no gc module lists).
		sysAuditHookInterps.Add(1)
	}

	if PyList_Append(ts, st.auditHooks, hook) < 0 {
		return NULL
	}

	return Py_None
}

// sys_audit is the parsing of sys.audit's arguments that Argument Clinic
// generates.
func sys_audit(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "audit", nargs, 1, math.MaxInt) {
		return NULL
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "audit", "argument 1", "str", args[0])
		return NULL
	}
	event, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(args[0]))
	if !ok {
		return NULL
	}
	if strings.IndexByte(event, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	__clinic_args := _PyTuple_FromArray(args[1:])
	return sys_audit_impl(ts, module, event, __clinic_args.value())
}

// sys_audit_impl is sys.audit(event, *args): passes the event to any
// audit hooks that are attached.
func sys_audit_impl(ts *ThreadState, module Value, event string, args Value) Value {
	if should_audit(ts.interp) == 0 {
		return Py_None
	}

	res := _PySys_Audit(ts, event, args)
	if res < 0 {
		return NULL
	}

	return Py_None
}

// sys_breakpointhook is sys.breakpointhook(*args, **kws): calls the
// function that $PYTHONBREAKPOINT names (pdb.set_trace by default).
// orochi: Py_GETENV reads the run's environment (PyConfig.Environ)
// unless -E or -I was given, as Py_IgnoreEnvironmentFlag, which the
// configuration sets in CPython, makes it.
func sys_breakpointhook(ts *ThreadState, self Value, args []Value, keywords *TupleObject) Value {
	var lastDot int
	var attrname string
	var modulepath, module, hook, retval Value
	var status int

	config := _Py_GetConfig(ts)
	envar := _Py_GetEnv(config.Environ, config.UseEnvironment, "PYTHONBREAKPOINT")

	if envar == "" {
		envar = "pdb.set_trace"
	} else if envar == "0" {
		/* The breakpoint is explicitly no-op'd. */
		return Py_None
	}
	/* According to POSIX the string returned by getenv() might be invalidated
	 * or the string content might be overwritten by a subsequent call to
	 * getenv().  Since importing a module can performs the getenv() calls,
	 * we need to save a copy of envar. */
	lastDot = strings.LastIndexByte(envar, '.')

	if lastDot < 0 {
		/* The breakpoint is a built-in, e.g. PYTHONBREAKPOINT=int */
		modulepath = PyUnicode_FromString("builtins")
		attrname = envar
	} else if lastDot != 0 {
		/* Split on the last dot; */
		modulepath = PyUnicode_FromString(envar[:lastDot])
		attrname = envar[lastDot+1:]
	} else {
		goto warn
	}
	if modulepath.IsNULL() {
		return NULL
	}

	module = PyImport_Import(ts, modulepath)

	if module.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_ImportError) {
			goto warn
		}
		return NULL
	}

	hook = PyObject_GetAttrString(ts, module, attrname)

	if hook.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
			goto warn
		}
		return NULL
	}
	retval = PyObject_Vectorcall(ts, hook, args, keywords)
	return retval

warn:
	/* If any of the imports went wrong, then warn and ignore. */
	PyErr_Clear(ts)
	status = PyErr_WarnFormat(ts, PyExc_RuntimeWarning, 0,
		"Ignoring unimportable $PYTHONBREAKPOINT: \"%s\"", envar)
	if status < 0 {
		/* Printing the warning raised an exception. */
		return NULL
	}
	/* The warning was (probably) issued. */
	return Py_None
}

const breakpointhook_doc = "breakpointhook($module, /, *args, **kwargs)\n" +
	"--\n" +
	"\n" +
	"This hook function is called by built-in breakpoint().\n"

/*
Write repr(o) to sys.stdout using sys.stdout.encoding and 'backslashreplace'

	error handler. If sys.stdout has a buffer attribute, use
	sys.stdout.buffer.write(encoded), otherwise redecode the string and use
	sys.stdout.write(redecoded).

	Helper function for sys_displayhook().
*/
func sys_displayhook_unencodable(ts *ThreadState, outf, o Value) int {
	var stdout_encoding, encoded, escaped_str, repr_str, buffer, result Value
	var stdout_encoding_str string
	var ok bool

	stdout_encoding = PyObject_GetAttr(ts, outf, _Py_ID.encoding.value())
	if stdout_encoding.IsNULL() {
		return -1
	}
	if !PyUnicode_Check(stdout_encoding) {
		// orochi: PyUnicode_AsUTF8 raises this for an object that is not
		// a str.
		PyErr_BadArgument(ts)
		return -1
	}
	stdout_encoding_str, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(stdout_encoding))
	if !ok {
		return -1
	}

	repr_str = PyObject_Repr(ts, o)
	if repr_str.IsNULL() {
		return -1
	}
	encoded = PyUnicode_AsEncodedString(ts, repr_str, cstr(stdout_encoding_str), cstr("backslashreplace"))
	if encoded.IsNULL() {
		return -1
	}

	if PyObject_GetOptionalAttr(ts, outf, _Py_ID.buffer.value(), &buffer) < 0 {
		return -1
	}
	if !buffer.IsNULL() {
		result = PyObject_CallMethodOneArg(ts, buffer, _Py_ID.write.value(), encoded)
		if result.IsNULL() {
			return -1
		}
	} else {
		escaped_str = PyUnicode_FromEncodedObject(ts, encoded, cstr(stdout_encoding_str), cstr("strict"))
		if PyFile_WriteObject(ts, escaped_str, outf, Py_PRINT_RAW) != 0 {
			return -1
		}
	}
	return 0
}

// sys_displayhook is sys.displayhook(object): prints an object to
// sys.stdout and also saves it in builtins._
func sys_displayhook(ts *ThreadState, module, o Value) Value {
	var outf, builtins Value

	builtins = PyImport_GetModule(ts, _Py_ID.builtins.value())
	if builtins.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_RuntimeError, "lost builtins module")
		}
		return NULL
	}

	/* Print value except if None */
	/* After printing, also assign to '_' */
	/* Before, set '_' to None to avoid recursion */
	if Is(o, Py_None) {
		return Py_None
	}
	if PyObject_SetAttr(ts, builtins, latin1['_'].value(), Py_None) != 0 {
		return NULL
	}
	outf = _PySys_GetRequiredAttr(ts, _Py_ID.stdout.value())
	if outf.IsNULL() {
		return NULL
	}
	if Is(outf, Py_None) {
		PyErr_SetString(ts, PyExc_RuntimeError, "lost sys.stdout")
		return NULL
	}
	if PyFile_WriteObject(ts, o, outf, 0) != 0 {
		if PyErr_ExceptionMatches(ts, PyExc_UnicodeEncodeError) {
			/* repr(o) is not encodable to sys.stdout.encoding with
			 * sys.stdout.errors error handler (which is probably 'strict') */
			PyErr_Clear(ts)
			err := sys_displayhook_unencodable(ts, outf, o)
			if err != 0 {
				return NULL
			}
		} else {
			return NULL
		}
	}
	if PyFile_WriteObject(ts, latin1['\n'].value(), outf, Py_PRINT_RAW) != 0 {
		return NULL
	}
	if PyObject_SetAttr(ts, builtins, latin1['_'].value(), o) != 0 {
		return NULL
	}
	return Py_None
}

// sys_excepthook is the parsing of sys.excepthook's arguments that
// Argument Clinic generates.
func sys_excepthook(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "excepthook", nargs, 3, 3) {
		return NULL
	}
	exctype := args[0]
	value := args[1]
	traceback := args[2]
	return sys_excepthook_impl(ts, module, exctype, value, traceback)
}

// sys_excepthook_impl is sys.excepthook(exctype, value, traceback):
// handles an exception by displaying it with a traceback on sys.stderr.
func sys_excepthook_impl(ts *ThreadState, module, exctype, value, traceback Value) Value {
	PyErr_Display(ts, NULL, value, traceback)
	return Py_None
}

// sys_exception_impl is sys.exception(): returns the current exception.
func sys_exception_impl(ts *ThreadState, module Value) Value {
	// orochi: _PyErr_GetTopmostException returns the exc_value of the
	// topmost item of the stack that has one, or NULL (CPython's returns
	// the item).
	exc_value := _PyErr_GetTopmostException(ts)
	if !exc_value.IsNULL() {
		return exc_value
	}
	return Py_None
}

// sys_exc_info_impl is sys.exc_info(): returns current exception
// information, (type, value, traceback).
func sys_exc_info_impl(ts *ThreadState, module Value) Value {
	exc_value := _PyErr_GetTopmostException(ts)
	// orochi: the body of _PyErr_StackItemToExcInfoTuple (with get_exc_type
	// and get_exc_traceback) of Python/errors.c.
	var exc_type, exc_traceback Value
	if !exc_value.IsNULL() && !Is(exc_value, Py_None) {
		exc_type = typeValue(Py_TYPE(exc_value))
		exc_traceback = PyException_GetTraceback(exc_value)
	}
	return PyTuple_Pack(orNone(exc_type), orNone(exc_value), orNone(exc_traceback))
}

// sys_unraisablehook is sys.unraisablehook(unraisable): handles an
// unraisable exception.
func sys_unraisablehook(ts *ThreadState, module, unraisable Value) Value {
	return _PyErr_WriteUnraisableDefaultHook(ts, unraisable)
}

// sys_exit is the parsing of sys.exit's arguments that Argument Clinic
// generates.
func sys_exit(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	status := Py_None

	if !_PyArg_CheckPositional(ts, "exit", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	status = args[0]
skip_optional:
	return sys_exit_impl(ts, module, status)
}

// sys_exit_impl is sys.exit(status=None): exits the interpreter by raising
// SystemExit(status).
func sys_exit_impl(ts *ThreadState, module, status Value) Value {
	/* Raise SystemExit so callers may catch it or clean up. */
	PyErr_SetObject(ts, PyExc_SystemExit, status)
	return NULL
}

// get_utf8_unicode returns "utf-8".
func get_utf8_unicode(ts *ThreadState) Value {
	// orochi: CPython's static string; the interned one here.
	return _Py_STR.utf_8.value()
}

// sys_getdefaultencoding_impl is sys.getdefaultencoding().
func sys_getdefaultencoding_impl(ts *ThreadState, module Value) Value {
	return get_utf8_unicode(ts)
}

// sys_getfilesystemencoding_impl is sys.getfilesystemencoding().
func sys_getfilesystemencoding_impl(ts *ThreadState, module Value) Value {
	interp := ts.interp
	config := _PyInterpreterState_GetConfig(interp)

	// orochi: an interpreter made without a configuration (newInterpreter
	// alone) has no filesystem_encoding: it is UTF-8, as config_read makes
	// it for orochi.
	if config.FilesystemEncoding == nil || *config.FilesystemEncoding == "utf-8" {
		return get_utf8_unicode(ts)
	}

	u := PyUnicode_FromString(*config.FilesystemEncoding)
	return PyUnicode_InternMortal(ts, asStr(u)).value()
}

// sys_getfilesystemencodeerrors_impl is sys.getfilesystemencodeerrors().
func sys_getfilesystemencodeerrors_impl(ts *ThreadState, module Value) Value {
	interp := ts.interp
	config := _PyInterpreterState_GetConfig(interp)
	// orochi: without a configuration, the default of config_read:
	// "surrogateescape", or "surrogatepass" on Windows.
	filesystem_errors := "surrogateescape"
	if MS_WINDOWS {
		filesystem_errors = "surrogatepass"
	}
	if config.FilesystemErrors != nil {
		filesystem_errors = *config.FilesystemErrors
	}
	u := PyUnicode_FromString(filesystem_errors)
	return PyUnicode_InternMortal(ts, asStr(u)).value()
}

// sys_intern is the parsing of sys.intern's argument that Argument Clinic
// generates.
func sys_intern(ts *ThreadState, module, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "intern", "argument", "str", arg)
		return NULL
	}
	s := arg
	return sys_intern_impl(ts, module, s)
}

// sys_intern_impl is sys.intern(string): returns the interned string.
func sys_intern_impl(ts *ThreadState, module, s Value) Value {
	if PyUnicode_CheckExact(s) {
		return PyUnicode_InternMortal(ts, asStr(s)).value()
	} else {
		return PyErr_Format(ts, PyExc_TypeError, "can't intern %.400s", Py_TYPE(s).TpName)
	}
}

// sys__is_interned is sys._is_interned(string) with the parsing of its
// argument that Argument Clinic generates.
func sys__is_interned(ts *ThreadState, module, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "_is_interned", "argument", "str", arg)
		return NULL
	}
	string := arg
	_return_value := sys__is_interned_impl(ts, module, string)
	return PyBool_FromLong(_return_value != 0)
}

// sys__is_interned_impl returns 1 if string is interned, else 0.
func sys__is_interned_impl(ts *ThreadState, module, string Value) int {
	// PyUnicode_CHECK_INTERNED
	return int(asStr(string).interned)
}

// sys_settrace is sys.settrace(function): sets the debug tracing function
// of the current thread.
func sys_settrace(ts *ThreadState, module, function Value) Value {
	if _PySys_Audit(ts, "sys.settrace") < 0 {
		return NULL
	}
	if Is(function, Py_None) {
		function = NULL
	}
	if legacySetTrace(ts, function) < 0 {
		return NULL
	}
	return Py_None
}

// sys_gettrace_impl is sys.gettrace(): returns the debug tracing function of
// the current thread.
func sys_gettrace_impl(ts *ThreadState, module Value) Value {
	temp := ts.traceObj
	if temp.IsNULL() {
		temp = Py_None
	}
	return temp
}

// sys__settraceallthreads is sys._settraceallthreads(function).
func sys__settraceallthreads(ts *ThreadState, module, function Value) Value {
	if _PySys_Audit(ts, "sys.settrace") < 0 {
		return NULL
	}
	if Is(function, Py_None) {
		function = NULL
	}
	if legacySetTraceAllThreads(ts, function) < 0 {
		return NULL
	}
	return Py_None
}

// sys_setprofile is sys.setprofile(function): sets the profiling function of
// the current thread.
func sys_setprofile(ts *ThreadState, module, function Value) Value {
	if _PySys_Audit(ts, "sys.setprofile") < 0 {
		return NULL
	}
	if Is(function, Py_None) {
		function = NULL
	}
	if legacySetProfile(ts, function) < 0 {
		return NULL
	}
	return Py_None
}

// sys_getprofile_impl is sys.getprofile(): returns the profiling function of
// the current thread.
func sys_getprofile_impl(ts *ThreadState, module Value) Value {
	temp := ts.profileObj
	if temp.IsNULL() {
		temp = Py_None
	}
	return temp
}

// sys__setprofileallthreads is sys._setprofileallthreads(function).
func sys__setprofileallthreads(ts *ThreadState, module, function Value) Value {
	if _PySys_Audit(ts, "sys.setprofile") < 0 {
		return NULL
	}
	if Is(function, Py_None) {
		function = NULL
	}
	if legacySetProfileAllThreads(ts, function) < 0 {
		return NULL
	}
	return Py_None
}

// sys_setswitchinterval is the parsing of sys.setswitchinterval's
// argument that Argument Clinic generates.
func sys_setswitchinterval(ts *ThreadState, module, arg Value) Value {
	var interval float64

	if PyFloat_CheckExact(arg) {
		interval = PyFloat_AS_DOUBLE(arg)
	} else {
		interval = PyFloat_AsDouble(ts, arg)
		if interval == -1.0 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return sys_setswitchinterval_impl(ts, module, interval)
}

// sys_setswitchinterval_impl is sys.setswitchinterval(interval).
func sys_setswitchinterval_impl(ts *ThreadState, module Value, interval float64) Value {
	if interval <= 0.0 {
		PyErr_SetString(ts, PyExc_ValueError, "switch interval must be strictly positive")
		return NULL
	}
	_PyEval_SetSwitchInterval(ts, uint64(1e6*interval))
	return Py_None
}

// sys_getswitchinterval is sys.getswitchinterval() with the conversion of
// its result that Argument Clinic generates.
func sys_getswitchinterval(ts *ThreadState, module Value) Value {
	_return_value := sys_getswitchinterval_impl(ts, module)
	if _return_value == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyFloat_FromDouble(_return_value)
}

// sys_getswitchinterval_impl returns the thread switch interval in
// seconds.
func sys_getswitchinterval_impl(ts *ThreadState, module Value) float64 {
	return 1e-6 * float64(_PyEval_GetSwitchInterval(ts))
}

// sys_setrecursionlimit is the parsing of sys.setrecursionlimit's
// argument that Argument Clinic generates.
func sys_setrecursionlimit(ts *ThreadState, module, arg Value) Value {
	new_limit := PyLong_AsInt(ts, arg)
	if new_limit == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return sys_setrecursionlimit_impl(ts, module, new_limit)
}

// sys_setrecursionlimit_impl is sys.setrecursionlimit(limit): sets the
// maximum depth of the Python interpreter stack.
func sys_setrecursionlimit_impl(ts *ThreadState, module Value, new_limit int) Value {
	if new_limit < 1 {
		PyErr_SetString(ts, PyExc_ValueError, "recursion limit must be greater or equal than 1")
		return NULL
	}

	/* Reject too low new limit if the current recursion depth is higher than
	   the new low-water mark. */
	// orochi: a thread state has no py_recursion_limit of its own; the
	// interpreter's recursionLimit is it (see Py_SetRecursionLimit).
	depth := ts.interp.recursionLimit - ts.pyRecursionRemaining
	if depth >= new_limit {
		PyErr_Format(ts, PyExc_RecursionError,
			"cannot set the recursion limit to %i at the recursion depth %i: the limit is too low",
			new_limit, depth)
		return NULL
	}

	Py_SetRecursionLimit(ts, new_limit)
	return Py_None
}

var sys_set_coroutine_origin_tracking_depth_parser = _PyArg_Parser{
	keywords: []string{"depth"},
	fname:    "set_coroutine_origin_tracking_depth",
}

// sys_set_coroutine_origin_tracking_depth is the parsing of
// sys.set_coroutine_origin_tracking_depth's arguments that Argument Clinic
// generates.
func sys_set_coroutine_origin_tracking_depth(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var arg Value
	if !_PyArg_UnpackKeywordsTo(ts, &sys_set_coroutine_origin_tracking_depth_parser, args, nargs, nil, kwnames,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, &arg) {
		return NULL
	}
	depth := PyLong_AsInt(ts, arg)
	if depth == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return sys_set_coroutine_origin_tracking_depth_impl(ts, module, depth)
}

// sys_set_coroutine_origin_tracking_depth_impl is
// sys.set_coroutine_origin_tracking_depth(depth): enables or disables
// origin tracking for coroutine objects in this thread.
func sys_set_coroutine_origin_tracking_depth_impl(ts *ThreadState, module Value, depth int) Value {
	// orochi: the body of _PyEval_SetCoroutineOriginTrackingDepth of
	// Python/ceval.c, which ceval_helpers.go leaves out.
	if depth < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "depth must be >= 0")
		return NULL
	}
	ts.coroutineOriginTrackingDepth = depth
	return Py_None
}

// sys_get_coroutine_origin_tracking_depth is
// sys.get_coroutine_origin_tracking_depth() with the conversion of its
// result that Argument Clinic generates.
func sys_get_coroutine_origin_tracking_depth(ts *ThreadState, module Value) Value {
	_return_value := sys_get_coroutine_origin_tracking_depth_impl(ts, module)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(_return_value))
}

// sys_get_coroutine_origin_tracking_depth_impl returns the depth of the
// origin tracking for coroutine objects in this thread.
func sys_get_coroutine_origin_tracking_depth_impl(ts *ThreadState, module Value) int {
	// _PyEval_GetCoroutineOriginTrackingDepth
	return ts.coroutineOriginTrackingDepth
}

// AsyncGenHooksType is the type of sys.get_asyncgen_hooks().
var AsyncGenHooksType TypeObject

const asyncgen_hooks_doc = "asyncgen_hooks\n" +
	"\n" +
	"A named tuple providing information about asynchronous\n" +
	"generators hooks.  The attributes are read only."

var asyncgen_hooks_fields = []PyStructSequence_Field{
	{"firstiter", "Hook to intercept first iteration"},
	{"finalizer", "Hook to intercept finalization"},
}

var asyncgen_hooks_desc = PyStructSequence_Desc{
	Name:        "asyncgen_hooks",      /* name */
	Doc:         asyncgen_hooks_doc,    /* doc */
	Fields:      asyncgen_hooks_fields, /* fields */
	NInSequence: 2,
}

// sys_set_asyncgen_hooks is sys.set_asyncgen_hooks([firstiter] [,
// finalizer]): sets a finalizer for async generators objects.
//
// orochi: the getters and setters of the hooks (_PyEval_GetAsyncGen... and
// _PyEval_SetAsyncGen... of Python/ceval.c, which ceval_helpers.go leaves
// out) are the functions setFirstiter and setFinalizer below and reads of
// the thread state's fields.
func sys_set_asyncgen_hooks(ts *ThreadState, self Value, args *TupleObject, kw *DictObject) Value {
	var firstiter, finalizer, cur_finalizer Value

	// _PyEval_SetAsyncGenFirstiter
	setFirstiter := func(firstiter Value) int {
		if _PySys_Audit(ts, "sys.set_asyncgen_hook_firstiter") < 0 {
			return -1
		}
		ts.asyncGenFirstiter = firstiter
		return 0
	}
	// _PyEval_SetAsyncGenFinalizer
	setFinalizer := func(finalizer Value) int {
		if _PySys_Audit(ts, "sys.set_asyncgen_hook_finalizer") < 0 {
			return -1
		}
		ts.asyncGenFinalizer = finalizer
		return 0
	}

	if !PyArg_ParseTupleAndKeywords(ts, args, kw, "|OO", []string{"firstiter", "finalizer"},
		&firstiter, &finalizer) {
		return NULL
	}

	if !finalizer.IsNULL() && !Is(finalizer, Py_None) {
		if !PyCallable_Check(finalizer) {
			PyErr_Format(ts, PyExc_TypeError, "callable finalizer expected, got %.50s", Py_TYPE(finalizer).TpName)
			return NULL
		}
	}

	if !firstiter.IsNULL() && !Is(firstiter, Py_None) {
		if !PyCallable_Check(firstiter) {
			PyErr_Format(ts, PyExc_TypeError, "callable firstiter expected, got %.50s", Py_TYPE(firstiter).TpName)
			return NULL
		}
	}

	cur_finalizer = ts.asyncGenFinalizer

	if !finalizer.IsNULL() && !Is(finalizer, Py_None) {
		if setFinalizer(finalizer) < 0 {
			return NULL
		}
	} else if Is(finalizer, Py_None) && setFinalizer(NULL) < 0 {
		return NULL
	}

	if !firstiter.IsNULL() && !Is(firstiter, Py_None) {
		if setFirstiter(firstiter) < 0 {
			goto error
		}
	} else if Is(firstiter, Py_None) && setFirstiter(NULL) < 0 {
		goto error
	}

	return Py_None

error:
	setFinalizer(cur_finalizer)
	return NULL
}

const set_asyncgen_hooks_doc = "set_asyncgen_hooks([firstiter] [, finalizer])\n" +
	"\n" +
	"Set a finalizer for async generators objects."

// sys_get_asyncgen_hooks_impl is sys.get_asyncgen_hooks(): returns the
// installed asynchronous generators hooks.
func sys_get_asyncgen_hooks_impl(ts *ThreadState, module Value) Value {
	firstiter := ts.asyncGenFirstiter
	finalizer := ts.asyncGenFinalizer

	res := PyStructSequence_New(ts, &AsyncGenHooksType)
	if res.IsNULL() {
		return NULL
	}

	if firstiter.IsNULL() {
		firstiter = Py_None
	}

	if finalizer.IsNULL() {
		finalizer = Py_None
	}

	PyStructSequence_SET_ITEM(res, 0, firstiter)
	PyStructSequence_SET_ITEM(res, 1, finalizer)

	return res
}

// Hash_InfoType is the type of sys.hash_info.
var Hash_InfoType TypeObject

const hash_info_doc = "hash_info\n" +
	"\n" +
	"A named tuple providing parameters used for computing\n" +
	"hashes. The attributes are read only."

var hash_info_fields = []PyStructSequence_Field{
	{"width", "width of the type used for hashing, in bits"},
	{"modulus", "prime number giving the modulus on which the hash " +
		"function is based"},
	{"inf", "value to be used for hash of a positive infinity"},
	{"nan", "value to be used for hash of a nan"},
	{"imag", "multiplier used for the imaginary part of a complex number"},
	{"algorithm", "name of the algorithm for hashing of str, bytes and " +
		"memoryviews"},
	{"hash_bits", "internal output size of hash algorithm"},
	{"seed_bits", "seed size of hash algorithm"},
	{"cutoff", "small string optimization cutoff"},
}

var hash_info_desc = PyStructSequence_Desc{
	Name:        "sys.hash_info",
	Doc:         hash_info_doc,
	Fields:      hash_info_fields,
	NInSequence: 9,
}

// get_hash_info returns sys.hash_info.
func get_hash_info(ts *ThreadState) Value {
	field := 0
	hash_info := PyStructSequence_New(ts, &Hash_InfoType)
	if hash_info.IsNULL() {
		return NULL
	}
	// orochi: PyHash_GetFuncDef() returns the definition of SipHash-1-3,
	// the hash of pyhash.go: {"siphash13", 64, 128}; Py_HASH_CUTOFF is 0.
	hashfunc := struct {
		name                 string
		hash_bits, seed_bits int
	}{"siphash13", 64, 128}
	const Py_HASH_CUTOFF = 0

	SET_HASH_INFO_ITEM := func(item Value) {
		PyStructSequence_SET_ITEM(hash_info, field, item)
		field++
	}

	SET_HASH_INFO_ITEM(PyLong_FromLong(8 * int64(unsafe.Sizeof(Py_hash_t(0)))))
	SET_HASH_INFO_ITEM(PyLong_FromSsize_t(_PyHASH_MODULUS))
	SET_HASH_INFO_ITEM(PyLong_FromLong(_PyHASH_INF))
	SET_HASH_INFO_ITEM(PyLong_FromLong(0)) // This is no longer used
	SET_HASH_INFO_ITEM(PyLong_FromLong(_PyHASH_IMAG))
	SET_HASH_INFO_ITEM(PyUnicode_FromString(hashfunc.name))
	SET_HASH_INFO_ITEM(PyLong_FromLong(int64(hashfunc.hash_bits)))
	SET_HASH_INFO_ITEM(PyLong_FromLong(int64(hashfunc.seed_bits)))
	SET_HASH_INFO_ITEM(PyLong_FromLong(Py_HASH_CUTOFF))

	return hash_info
}

// sys_getrecursionlimit_impl is sys.getrecursionlimit().
func sys_getrecursionlimit_impl(ts *ThreadState, module Value) Value {
	return PyLong_FromLong(int64(Py_GetRecursionLimit(ts)))
}

// sys_get_int_max_str_digits_impl is sys.get_int_max_str_digits().
func sys_get_int_max_str_digits_impl(ts *ThreadState, module Value) Value {
	interp := ts.interp
	return PyLong_FromLong(int64(interp.intMaxStrDigits))
}

var sys_set_int_max_str_digits_parser = _PyArg_Parser{keywords: []string{"maxdigits"}, fname: "set_int_max_str_digits"}

// sys_set_int_max_str_digits is the parsing of
// sys.set_int_max_str_digits's arguments that Argument Clinic generates.
func sys_set_int_max_str_digits(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var arg Value
	if !_PyArg_UnpackKeywordsTo(ts, &sys_set_int_max_str_digits_parser, args, nargs, nil, kwnames,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, &arg) {
		return NULL
	}
	maxdigits := PyLong_AsInt(ts, arg)
	if maxdigits == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return sys_set_int_max_str_digits_impl(ts, module, maxdigits)
}

// sys_set_int_max_str_digits_impl is sys.set_int_max_str_digits(maxdigits).
func sys_set_int_max_str_digits_impl(ts *ThreadState, module Value, maxdigits int) Value {
	if _PySys_SetIntMaxStrDigits(ts, maxdigits) < 0 {
		return NULL
	}
	return Py_None
}

// _PySys_GetSizeOf returns the size of o in bytes, or -1 with an
// exception.
func _PySys_GetSizeOf(ts *ThreadState, o Value) int {
	var res, method Value
	var size int

	/* Make sure the type is initialized. float gets initialized late */
	if PyType_Ready(ts, Py_TYPE(o)) < 0 {
		return -1
	}

	method = _PyObject_LookupSpecial(ts, o, _Py_ID.__sizeof__)
	if method.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			PyErr_Format(ts, PyExc_TypeError, "Type %.100s doesn't define __sizeof__", Py_TYPE(o).TpName)
		}
	} else {
		res = _PyObject_CallNoArgs(ts, method)
	}

	if res.IsNULL() {
		return -1
	}

	size = PyLong_AsSsize_t(ts, res)
	if size == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}

	if size < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "__sizeof__() should return >= 0")
		return -1
	}

	presize := 0
	if !Py_IS_TYPE(o, &PyType_Type) || _PyType_IsHeapType(asType(o)) {
		/* Add the size of the pre-header if "o" is not a static type */
		// orochi: _PyType_PreHeaderSize of Include/internal/pycore_object.h:
		// sizeof(PyGC_Head) for a type with GC, and two pointers for one
		// with a managed dict or weak references.
		tp := Py_TYPE(o)
		if _PyType_HasFeature(tp, Py_TPFLAGS_HAVE_GC) {
			presize += 2 * sizeofPyObjectPtr
		}
		if _PyType_HasFeature(tp, Py_TPFLAGS_PREHEADER) {
			presize += 2 * sizeofPyObjectPtr
		}
	}

	return size + presize
}

// sys_getsizeof is sys.getsizeof(object [, default]): returns the size of
// object in bytes.
func sys_getsizeof(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	var o, dflt Value

	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "O|O:getsizeof", []string{"object", "default"}, &o, &dflt) {
		return NULL
	}

	size := _PySys_GetSizeOf(ts, o)

	if size == -1 && PyErr_Occurred(ts) != nil {
		/* Has a default value been given */
		if !dflt.IsNULL() && PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_Clear(ts)
			return dflt
		} else {
			return NULL
		}
	}

	return PyLong_FromSize_t(uint(size))
}

const getsizeof_doc = "getsizeof(object [, default]) -> int\n" +
	"\n" +
	"Return the size of object in bytes."

// sys_getrefcount is sys.getrefcount(object) with the conversion of its
// result that Argument Clinic generates.
func sys_getrefcount(ts *ThreadState, module, object Value) Value {
	_return_value := sys_getrefcount_impl(ts, module, object)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromSsize_t(_return_value)
}

// _Py_IMMORTAL_INITIAL_REFCNT is the reference count that sys.getrefcount
// gives for an immortal object on a 64-bit build
// (Include/refcount.h).
const _Py_IMMORTAL_INITIAL_REFCNT = 3 << 30

// The range of CPython's cache of small ints, which are immortal
// (Include/internal/pycore_runtime_structs.h).
const (
	_PY_NSMALLPOSINTS = 1025
	_PY_NSMALLNEGINTS = 5
)

// _Py_IsImmortal reports whether CPython makes op immortal.
//
// orochi: objects have no reference counts here (Go's collector frees
// them). These are the objects that CPython makes immortal and orochi can
// tell: None, True, False, Ellipsis, NotImplemented, the ints of CPython's
// small int cache (-5..1024), the empty tuple, the empty str and bytes, the
// str of one Latin-1 character and the bytes of one byte, the static types
// and the strings interned for good.
func _Py_IsImmortal(op Value) bool {
	switch {
	case Is(op, Py_None), Is(op, Py_True), Is(op, Py_False),
		Is(op, Py_Ellipsis), Is(op, Py_NotImplemented):
		return true
	case PyLong_CheckExact(op):
		i, big := longValue(op)
		return big == nil && -_PY_NSMALLNEGINTS <= i && i < _PY_NSMALLPOSINTS
	case PyTuple_CheckExact(op):
		return len(asTuple(op).ObItem) == 0
	case PyType_Check(op):
		return !_PyType_IsHeapType(asType(op))
	case PyBytes_CheckExact(op):
		return PyBytes_GET_SIZE(op) <= 1
	case PyUnicode_CheckExact(op):
		s := asStr(op)
		if s.interned == SSTATE_INTERNED_IMMORTAL {
			return true
		}
		n := PyUnicode_GET_LENGTH(s)
		return n == 0 || n == 1 && PyUnicode_READ(int(s.kind), s.data, 0) < 256
	}
	return false
}

// sys_getrefcount_impl returns the reference count of object.
//
// orochi: _Py_IMMORTAL_INITIAL_REFCNT for an immortal object (see
// _Py_IsImmortal), and 2 for any other object, the count that the
// docstring describes for an object one name refers to (its own reference
// and the argument's). Code that compares counts sees no change.
func sys_getrefcount_impl(ts *ThreadState, module, object Value) int {
	if _Py_IsImmortal(object) {
		return _Py_IMMORTAL_INITIAL_REFCNT
	}
	return 2
}

// sys__is_immortal is sys._is_immortal(op).
func sys__is_immortal(ts *ThreadState, module, op Value) Value {
	return PyBool_FromLong(_Py_IsImmortal(op))
}

// _Py_DLOPEN_FLAGS is <dlfcn.h>'s RTLD_NOW, the start value of
// sys.getdlopenflags().
const _Py_DLOPEN_FLAGS = 2

// sys_getdlopenflags_impl is sys.getdlopenflags().
func sys_getdlopenflags_impl(ts *ThreadState, module Value) Value {
	return PyLong_FromLong(int64(sysStateOf(ts.interp).dlopenflags))
}

// sys_setdlopenflags is sys.setdlopenflags(flags) with the parsing of its
// argument that Argument Clinic generates.
func sys_setdlopenflags(ts *ThreadState, module, arg Value) Value {
	new_val := PyLong_AsInt(ts, arg)
	if new_val == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	sysStateOf(ts.interp).dlopenflags = new_val
	return Py_None
}

var sys_getunicodeinternedsize_parser = _PyArg_Parser{keywords: []string{"_only_immortal"}, fname: "getunicodeinternedsize"}

// sys_getunicodeinternedsize is
// sys.getunicodeinternedsize(*, _only_immortal=False) with the parsing of
// its arguments that Argument Clinic generates.
func sys_getunicodeinternedsize(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var arg Value
	if !_PyArg_UnpackKeywordsTo(ts, &sys_getunicodeinternedsize_parser, args, builtinNargs(args, kwnames), nil, kwnames,
		0 /*minpos*/, 0 /*maxpos*/, 0 /*minkw*/, &arg) {
		return NULL
	}
	_only_immortal := 0
	if !arg.IsNULL() {
		_only_immortal = PyObject_IsTrue(ts, arg)
		if _only_immortal < 0 {
			return NULL
		}
	}
	// _PyUnicode_InternedSize, _PyUnicode_InternedSize_Immortal
	size := len(staticInterned)
	if _only_immortal == 0 {
		size += len(ts.interp.interned)
	}
	return PyLong_FromLong(int64(size))
}

// sys_getallocatedblocks is sys.getallocatedblocks().
//
// orochi: it is 0, as in CPython's builds without pymalloc: Go's allocator
// has no blocks to count, and the number of its objects includes the
// interpreter's own.
func sys_getallocatedblocks(ts *ThreadState, module Value) Value {
	return PyLong_FromLong(0)
}

// printone writes msg and value (with commas) to out as a line of a
// table of statistics (Objects/obmalloc.c).
func printone(out io.Writer, msg string, value int) {
	s := strconv.Itoa(value)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	fmt.Fprintf(out, "%-35s=%21s\n", msg, s)
}

// _PyDebugAllocatorStats writes the line of num_blocks blocks of
// sizeof_block bytes each (Objects/obmalloc.c).
func _PyDebugAllocatorStats(out io.Writer, block_name string, num_blocks, sizeof_block int) {
	buf1 := fmt.Sprintf("%d %ss * %d bytes each", num_blocks, block_name, sizeof_block)
	printone(out, fmt.Sprintf("%48s ", buf1), num_blocks*sizeof_block)
}

// sys__debugmallocstats_impl is sys._debugmallocstats().
//
// orochi: this is what CPython writes in a build without pymalloc, the
// free lists of _PyObject_DebugTypeStats, which are empty here: Go's
// allocator keeps the free objects.
func sys__debugmallocstats_impl(ts *ThreadState, module Value) Value {
	const gc_head, var_object = 16, 24 // sizeof(PyGC_Head), sizeof(PyVarObject)
	out := sysConfigStderr(ts.interp)
	_PyDebugAllocatorStats(out, "free PyDictObject", 0, gc_head+PyDict_Type.TpBasicsize)
	_PyDebugAllocatorStats(out, "free PyDictKeysObject", 0, 32)
	_PyDebugAllocatorStats(out, "free PyFloatObject", 0, PyFloat_Type.TpBasicsize)
	_PyDebugAllocatorStats(out, "free PyListObject", 0, gc_head+PyList_Type.TpBasicsize)
	for i := range 20 { // PyTuple_MAXSAVESIZE
		_PyDebugAllocatorStats(out, fmt.Sprintf("free %d-sized PyTupleObject", i+1), 0,
			gc_head+PyTuple_Type.TpBasicsize+(i+1)*PyTuple_Type.TpItemsize)
	}
	return Py_None
}

// sys_activate_stack_trampoline is sys.activate_stack_trampoline(backend).
//
// orochi: a build without PY_HAVE_PERF_TRAMPOLINE.
func sys_activate_stack_trampoline(ts *ThreadState, module, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "activate_stack_trampoline", "argument", "str", arg)
		return NULL
	}
	backend, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
	if !ok {
		return NULL
	}
	if strings.IndexByte(backend, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	PyErr_SetString(ts, PyExc_ValueError, "perf trampoline not available")
	return NULL
}

// sys_deactivate_stack_trampoline_impl is sys.deactivate_stack_trampoline().
func sys_deactivate_stack_trampoline_impl(ts *ThreadState, module Value) Value {
	return Py_None
}

// sys_is_stack_trampoline_active_impl is sys.is_stack_trampoline_active().
func sys_is_stack_trampoline_active_impl(ts *ThreadState, module Value) Value {
	return Py_False
}

// sys_is_remote_debug_enabled_impl is sys.is_remote_debug_enabled().
//
// orochi: a build without Py_REMOTE_DEBUG (configure
// --without-remote-debug): no debugger writes into the memory of a
// process of orochi.
func sys_is_remote_debug_enabled_impl(ts *ThreadState, module Value) Value {
	return Py_False
}

var sys_remote_exec_parser = _PyArg_Parser{keywords: []string{"pid", "script"}, fname: "remote_exec"}

// sys_remote_exec is sys.remote_exec(pid, script) with the parsing of its
// arguments that Argument Clinic generates.
func sys_remote_exec(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var pid_obj, script Value
	if !_PyArg_UnpackKeywordsTo(ts, &sys_remote_exec_parser, args, builtinNargs(args, kwnames), nil, kwnames,
		2 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, &pid_obj, &script) {
		return NULL
	}
	pid := PyLong_AsInt(ts, pid_obj)
	if pid == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return sys_remote_exec_impl(ts, module, pid, script)
}

func sys_remote_exec_impl(ts *ThreadState, module Value, pid int, script Value) Value {
	var path Value

	if PyUnicode_FSConverter(ts, script, &path) == 0 {
		return NULL
	}

	if PySys_Audit(ts, "sys.remote_exec", PyLong_FromLong(int64(pid)), script) < 0 {
		return NULL
	}

	if err := sysRemoteExecAccess(ts, PyBytes_AS_STRING(path)); err != nil {
		_, denied := sandboxErrno(err)
		switch {
		case errors.Is(err, syscall.ENOENT):
			PyErr_SetString(ts, PyExc_FileNotFoundError, "Script file does not exist")
		case denied, errors.Is(err, syscall.EACCES):
			PyErr_SetString(ts, PyExc_PermissionError, "Script file cannot be read")
		default:
			return sandboxRaise(ts, err, NULL)
		}
		return NULL
	}
	// _PySysRemoteDebug_SendExec
	PyErr_SetString(ts, PyExc_RuntimeError, "Remote debugging support has not been compiled in")
	return NULL
}

var sys__dump_tracelets_parser = _PyArg_Parser{keywords: []string{"outpath"}, fname: "_dump_tracelets"}

// sys__dump_tracelets is sys._dump_tracelets(outpath).
//
// orochi: a build without the JIT (_Py_TIER2): _PyDumpExecutors raises
// after the file is opened.
func sys__dump_tracelets(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var outpath Value
	if !_PyArg_UnpackKeywordsTo(ts, &sys__dump_tracelets_parser, args, builtinNargs(args, kwnames), nil, kwnames,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, &outpath) {
		return NULL
	}
	out, _ := Py_fopen(ts, outpath, "wb")
	if out == nil {
		return NULL
	}
	out.Close()
	PyErr_SetString(ts, PyExc_NotImplementedError, "No JIT available")
	return NULL
}

// sys__getframe is the parsing of sys._getframe's arguments that Argument
// Clinic generates.
func sys__getframe(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	depth := 0

	if !_PyArg_CheckPositional(ts, "_getframe", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	depth = PyLong_AsInt(ts, args[0])
	if depth == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional:
	return sys__getframe_impl(ts, module, depth)
}

// sys__getframe_impl is sys._getframe(depth=0): returns a frame object
// from the call stack.
func sys__getframe_impl(ts *ThreadState, module Value, depth int) Value {
	frame := ts.currentFrame

	if frame != nil {
		for depth > 0 {
			frame = _PyFrame_GetFirstComplete(frame.previous)
			if frame == nil {
				break
			}
			depth--
		}
	}
	if frame == nil {
		PyErr_SetString(ts, PyExc_ValueError, "call stack is not deep enough")
		return NULL
	}

	pyFrame := valueOf(_PyFrame_GetFrameObject(frame))
	if !pyFrame.IsNULL() && _PySys_Audit(ts, "sys._getframe", PyTuple_Pack(pyFrame)) < 0 {
		return NULL
	}
	return pyFrame
}

// sys__current_frames_impl is sys._current_frames(): returns a dict
// mapping each thread's thread id to its current stack frame.
func sys__current_frames_impl(ts *ThreadState, module Value) Value {
	return _PyThread_CurrentFrames(ts)
}

// sys__current_exceptions_impl is sys._current_exceptions(): returns a
// dict mapping each thread's identifier to its current raised exception.
func sys__current_exceptions_impl(ts *ThreadState, module Value) Value {
	return _PyThread_CurrentExceptions(ts)
}

// sys_call_tracing is the parsing of sys.call_tracing's arguments that
// Argument Clinic generates.
func sys_call_tracing(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "call_tracing", nargs, 2, 2) {
		return NULL
	}
	fn := args[0]
	if !PyTuple_Check(args[1]) {
		_PyArg_BadArgument(ts, "call_tracing", "argument 2", "tuple", args[1])
		return NULL
	}
	funcargs := args[1]
	return sys_call_tracing_impl(ts, module, fn, funcargs)
}

// sys_call_tracing_impl is sys.call_tracing(func, args): calls
// func(*args), while tracing is enabled. _PyEval_CallTracing saves and
// clears the thread's tracing flag around the call.
func sys_call_tracing_impl(ts *ThreadState, module, fn, funcargs Value) Value {
	saveTracing := ts.tracing
	ts.tracing = 0
	result := PyObject_Call(ts, fn, asTuple(funcargs), nil)
	ts.tracing = saveTracing
	return result
}

// sys__clear_type_cache_impl is sys._clear_type_cache().
func sys__clear_type_cache_impl(ts *ThreadState, module Value) Value {
	if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
		"sys._clear_type_cache() is deprecated and"+
			" scheduled for removal in a future version."+
			" Use sys._clear_internal_caches() instead.",
		1) < 0 {
		return NULL
	}
	PyType_ClearCache(ts)
	return Py_None
}

// sys__clear_internal_caches_impl is sys._clear_internal_caches().
// orochi: there is no JIT and no thread-local bytecode, so only the type
// cache is cleared.
func sys__clear_internal_caches_impl(ts *ThreadState, module Value) Value {
	PyType_ClearCache(ts)
	return Py_None
}

/* Note that, for now, we do not have a per-interpreter equivalent
for sys.is_finalizing(). */

// sys_is_finalizing_impl is sys.is_finalizing(): returns True if Python
// is exiting.
func sys_is_finalizing_impl(ts *ThreadState, module Value) Value {
	return PyBool_FromLong(Py_IsFinalizing(ts))
}

var sys__getframemodulename_parser = _PyArg_Parser{keywords: []string{"depth"}, fname: "_getframemodulename"}

// sys__getframemodulename is the parsing of sys._getframemodulename's
// arguments that Argument Clinic generates.
func sys__getframemodulename(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args)
	depth := 0
	var arg Value
	if !_PyArg_UnpackKeywordsTo(ts, &sys__getframemodulename_parser, args, nargs, nil, kwnames,
		0 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, &arg) {
		return NULL
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	depth = PyLong_AsInt(ts, arg)
	if depth == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional_pos:
	return sys__getframemodulename_impl(ts, module, depth)
}

// sys__getframemodulename_impl is sys._getframemodulename(depth=0):
// returns the name of the module for a calling frame.
func sys__getframemodulename_impl(ts *ThreadState, module Value, depth int) Value {
	if _PySys_Audit(ts, "sys._getframemodulename", depth) < 0 {
		return NULL
	}
	f := ts.currentFrame
	for f != nil && (_PyFrame_IsIncomplete(f) || postDecrement(&depth) > 0) {
		f = f.previous
	}
	if f == nil || f.fFuncobj.IsNULL() {
		return Py_None
	}
	fn := f.fFuncobj
	r := PyFunction_GetModule(ts, fn)
	if r.IsNULL() {
		PyErr_Clear(ts)
		r = Py_None
	}
	return r
}

// postDecrement is C's (*p)--: it returns *p and decrements it.
func postDecrement(p *int) int {
	v := *p
	*p--
	return v
}

// sys__get_cpu_count_config_impl is sys._get_cpu_count_config(): returns
// PyConfig.cpu_count (-X cpu_count, $PYTHON_CPU_COUNT).
func sys__get_cpu_count_config_impl(ts *ThreadState, module Value) int {
	config := _Py_GetConfig(ts)
	return config.CpuCount
}

// sys__baserepl_impl is sys._baserepl(): the basic REPL on C's stdin
// (cStdin), which _pyrepl runs when it cannot run its own.
// orochi: a run without standard streams (no runtime) reads an empty
// stdin.
func sys__baserepl_impl(ts *ThreadState, module Value) Value {
	cf := _PyCompilerFlags_INIT()
	var stdin io.Reader = strings.NewReader("")
	if rt := ts.interp.config.runtime; rt != nil {
		stdin = cStdin(rt)
	}
	PyRun_AnyFileExFlags(ts, stdin, "<stdin>", 0, &cf)
	return Py_None
}

// sys__get_cpu_count_config is sys._get_cpu_count_config() with the
// conversion of its result that Argument Clinic generates.
func sys__get_cpu_count_config(ts *ThreadState, module Value) Value {
	_return_value := sys__get_cpu_count_config_impl(ts, module)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(_return_value))
}

// sys__is_gil_enabled is sys._is_gil_enabled(): returns True if the GIL
// is currently enabled. orochi: the answer of CPython's default build,
// which has a GIL: True.
func sys__is_gil_enabled(ts *ThreadState, module Value) Value {
	_return_value := 1
	return PyBool_FromLong(_return_value != 0)
}

var sys_set_lazy_imports_filter_parser = _PyArg_Parser{
	keywords: []string{"filter"},
	fname:    "set_lazy_imports_filter",
}

// sys_set_lazy_imports_filter is the parsing of sys.set_lazy_imports_filter's
// arguments that Argument Clinic generates.
func sys_set_lazy_imports_filter(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var filter Value
	if !_PyArg_UnpackKeywordsTo(ts, &sys_set_lazy_imports_filter_parser, args, nargs, nil, kwnames,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, &filter) {
		return NULL
	}
	return sys_set_lazy_imports_filter_impl(ts, module, filter)
}

// sys_set_lazy_imports_filter_impl is sys.set_lazy_imports_filter(filter):
// installs the lazy imports filter callback.
func sys_set_lazy_imports_filter_impl(ts *ThreadState, module, filter Value) Value {
	if PyImport_SetLazyImportsFilter(ts, filter) < 0 {
		return NULL
	}
	return Py_None
}

// sys_get_lazy_imports_filter_impl is sys.get_lazy_imports_filter():
// returns the filter callable or None if no filter is set.
func sys_get_lazy_imports_filter_impl(ts *ThreadState, module Value) Value {
	filter := PyImport_GetLazyImportsFilter(ts)
	if filter.IsNULL() {
		return Py_None
	}
	return filter
}

var sys_set_lazy_imports_parser = _PyArg_Parser{
	keywords: []string{"mode"},
	fname:    "set_lazy_imports",
}

// sys_set_lazy_imports is the parsing of sys.set_lazy_imports's
// arguments that Argument Clinic generates.
func sys_set_lazy_imports(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var mode Value
	if !_PyArg_UnpackKeywordsTo(ts, &sys_set_lazy_imports_parser, args, nargs, nil, kwnames,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, &mode) {
		return NULL
	}
	return sys_set_lazy_imports_impl(ts, module, mode)
}

// sys_set_lazy_imports_impl is sys.set_lazy_imports(mode): sets the lazy
// import mode of the interpreter.
func sys_set_lazy_imports_impl(ts *ThreadState, module, mode Value) Value {
	var lazy_mode int
	if !PyUnicode_Check(mode) {
		PyErr_SetString(ts, PyExc_TypeError,
			"mode must be a string: 'normal' or 'all'")
		return NULL
	}
	if PyUnicode_CompareWithASCIIString(asStr(mode), "normal") == 0 {
		lazy_mode = PyImport_LAZY_NORMAL
	} else if PyUnicode_CompareWithASCIIString(asStr(mode), "all") == 0 {
		lazy_mode = PyImport_LAZY_ALL
	} else {
		PyErr_SetString(ts, PyExc_ValueError,
			"mode must be 'normal' or 'all'")
		return NULL
	}

	if PyImport_SetLazyImportsMode(ts, lazy_mode) != 0 {
		return NULL
	}
	return Py_None
}

// sys_get_lazy_imports_impl is sys.get_lazy_imports(): returns the lazy
// import mode of the interpreter.
func sys_get_lazy_imports_impl(ts *ThreadState, module Value) Value {
	switch PyImport_GetLazyImportsMode(ts) {
	case PyImport_LAZY_NORMAL:
		return PyUnicode_FromString("normal")
	case PyImport_LAZY_ALL:
		return PyUnicode_FromString("all")
	default:
		PyErr_SetString(ts, PyExc_RuntimeError, "unknown lazy imports mode")
		return NULL
	}
}

var sys_methods = append(sys_dlopenflags_methods(), []PyMethodDef{
	/* Might as well keep this in alphabetic order */
	{MlName: "addaudithook", MlMeth: methFastcallKw(sys_addaudithook), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "addaudithook($module, /, hook)\n--\n\nAdds a new audit hook callback."},
	{MlName: "audit", MlMeth: methFastcall(sys_audit), MlFlags: METH_FASTCALL,
		MlDoc: "audit($module, event, /, *args)\n--\n\nPasses the event to any audit hooks that are attached."},
	{MlName: "breakpointhook", MlMeth: methFastcallKw(sys_breakpointhook), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: breakpointhook_doc},
	{MlName: "_clear_internal_caches", MlMeth: methNoargs(sys__clear_internal_caches_impl), MlFlags: METH_NOARGS,
		MlDoc: "_clear_internal_caches($module, /)\n--\n\nClear all internal performance-related caches."},
	{MlName: "_clear_type_cache", MlMeth: methNoargs(sys__clear_type_cache_impl), MlFlags: METH_NOARGS,
		MlDoc: "_clear_type_cache($module, /)\n--\n\nClear the internal type lookup cache."},
	{MlName: "_current_frames", MlMeth: methNoargs(sys__current_frames_impl), MlFlags: METH_NOARGS,
		MlDoc: "_current_frames($module, /)\n--\n\nReturn a dict mapping each thread's thread id to its current stack frame.\n\n" +
			"This function should be used for specialized purposes only."},
	{MlName: "_current_exceptions", MlMeth: methNoargs(sys__current_exceptions_impl), MlFlags: METH_NOARGS,
		MlDoc: "_current_exceptions($module, /)\n--\n\nReturn a dict mapping each thread's identifier to its current raised exception.\n\n" +
			"This function should be used for specialized purposes only."},
	{MlName: "displayhook", MlMeth: methO(sys_displayhook), MlFlags: METH_O,
		MlDoc: "displayhook($module, object, /)\n--\n\nPrint an object to sys.stdout and also save it in builtins._"},
	{MlName: "exception", MlMeth: methNoargs(sys_exception_impl), MlFlags: METH_NOARGS,
		MlDoc: "exception($module, /)\n--\n\nReturn the current exception.\n\n" +
			"Return the most recent exception caught by an except clause\n" +
			"in the current stack frame or in an older stack frame, or None\n" +
			"if no such exception exists."},
	{MlName: "exc_info", MlMeth: methNoargs(sys_exc_info_impl), MlFlags: METH_NOARGS,
		MlDoc: "exc_info($module, /)\n--\n\nReturn current exception information: (type, value, traceback).\n\n" +
			"Return information about the most recent exception caught by an except\n" +
			"clause in the current stack frame or in an older stack frame."},
	{MlName: "excepthook", MlMeth: methFastcall(sys_excepthook), MlFlags: METH_FASTCALL,
		MlDoc: "excepthook($module, exctype, value, traceback, /)\n--\n\n" +
			"Handle an exception by displaying it with a traceback on sys.stderr."},
	{MlName: "exit", MlMeth: methFastcall(sys_exit), MlFlags: METH_FASTCALL,
		MlDoc: "exit($module, status=None, /)\n--\n\nExit the interpreter by raising SystemExit(status).\n\n" +
			"If the status is omitted or None, it defaults to zero (i.e., success).\n" +
			"If the status is an integer, it will be used as the system exit status.\n" +
			"If it is another kind of object, it will be printed and the system\n" +
			"exit status will be one (i.e., failure)."},
	{MlName: "getdefaultencoding", MlMeth: methNoargs(sys_getdefaultencoding_impl), MlFlags: METH_NOARGS,
		MlDoc: "getdefaultencoding($module, /)\n--\n\nReturn the current default encoding used by the Unicode implementation."},
	{MlName: "getfilesystemencoding", MlMeth: methNoargs(sys_getfilesystemencoding_impl), MlFlags: METH_NOARGS,
		MlDoc: "getfilesystemencoding($module, /)\n--\n\nReturn the encoding used to convert Unicode filenames to OS filenames."},
	{MlName: "getfilesystemencodeerrors", MlMeth: methNoargs(sys_getfilesystemencodeerrors_impl), MlFlags: METH_NOARGS,
		MlDoc: "getfilesystemencodeerrors($module, /)\n--\n\nReturn the error mode used Unicode to OS filename conversion."},
	{MlName: "getrefcount", MlMeth: methO(sys_getrefcount), MlFlags: METH_O,
		MlDoc: "getrefcount($module, object, /)\n--\n\nReturn the reference count of object.\n\n" +
			"The count returned is generally one higher than you might expect,\n" +
			"because it includes the (temporary) reference as an argument to\n" +
			"getrefcount()."},
	{MlName: "getrecursionlimit", MlMeth: methNoargs(sys_getrecursionlimit_impl), MlFlags: METH_NOARGS,
		MlDoc: "getrecursionlimit($module, /)\n--\n\nReturn the current value of the recursion limit.\n\n" +
			"The recursion limit is the maximum depth of the Python interpreter\n" +
			"stack.  This limit prevents infinite recursion from causing an overflow\n" +
			"of the C stack and crashing Python."},
	{MlName: "getsizeof", MlMeth: methVarargsKw(sys_getsizeof), MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc: getsizeof_doc},
	{MlName: "_getframe", MlMeth: methFastcall(sys__getframe), MlFlags: METH_FASTCALL,
		MlDoc: "_getframe($module, depth=0, /)\n--\n\nReturn a frame object from the call stack.\n\n" +
			"If optional integer depth is given, return the frame object that many\n" +
			"calls below the top of the stack.  If that is deeper than the call\n" +
			"stack, ValueError is raised.  The default for depth is zero, returning\n" +
			"the frame at the top of the call stack.\n\n" +
			"This function should be used for internal and specialized purposes\n" +
			"only."},
	{MlName: "_getframemodulename", MlMeth: methFastcallKw(sys__getframemodulename), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "_getframemodulename($module, /, depth=0)\n--\n\nReturn the name of the module for a calling frame.\n\n" +
			"The default depth returns the module containing the call to this API.\n" +
			"A more typical use in a library will pass a depth of 1 to get the user's\n" +
			"module rather than the library module.\n\n" +
			"If no frame, module, or name can be found, returns None."},
	{MlName: "intern", MlMeth: methO(sys_intern), MlFlags: METH_O,
		MlDoc: "intern($module, string, /)\n--\n\n``Intern'' the given string.\n\n" +
			"This enters the string in the (global) table of interned strings whose\n" +
			"purpose is to speed up dictionary lookups. Return the string itself or\n" +
			"the previously interned string object with the same value."},
	{MlName: "_is_interned", MlMeth: methO(sys__is_interned), MlFlags: METH_O,
		MlDoc: "_is_interned($module, string, /)\n--\n\nReturn True if the given string is \"interned\"."},
	{MlName: "is_finalizing", MlMeth: methNoargs(sys_is_finalizing_impl), MlFlags: METH_NOARGS,
		MlDoc: "is_finalizing($module, /)\n--\n\nReturn True if Python is exiting."},
	{MlName: "setswitchinterval", MlMeth: methO(sys_setswitchinterval), MlFlags: METH_O,
		MlDoc: "setswitchinterval($module, interval, /)\n--\n\nSet the ideal thread switching delay inside the Python interpreter.\n\n" +
			"The actual frequency of switching threads can be lower if the\n" +
			"interpreter executes long sequences of uninterruptible code\n" +
			"(this is implementation-specific and workload-dependent).\n\n" +
			"The parameter must represent the desired switching delay in seconds\n" +
			"A typical value is 0.005 (5 milliseconds)."},
	{MlName: "getswitchinterval", MlMeth: methNoargs(sys_getswitchinterval), MlFlags: METH_NOARGS,
		MlDoc: "getswitchinterval($module, /)\n--\n\nReturn the current thread switch interval; see sys.setswitchinterval()."},
	{MlName: "_setprofileallthreads", MlMeth: methO(sys__setprofileallthreads), MlFlags: METH_O,
		MlDoc: "_setprofileallthreads($module, function, /)\n--\n\n" +
			"Set the profiling function in all running threads belonging to the current interpreter.\n\n" +
			"It will be called on each function call and return.  See the profiler\n" +
			"chapter in the library manual."},
	{MlName: "setprofile", MlMeth: methO(sys_setprofile), MlFlags: METH_O,
		MlDoc: "setprofile($module, function, /)\n--\n\nSet the profiling function.\n\n" +
			"It will be called on each function call and return.  See the profiler\n" +
			"chapter in the library manual."},
	{MlName: "getprofile", MlMeth: methNoargs(sys_getprofile_impl), MlFlags: METH_NOARGS,
		MlDoc: "getprofile($module, /)\n--\n\nReturn the profiling function set with sys.setprofile.\n\n" +
			"See the profiler chapter in the library manual."},
	{MlName: "setrecursionlimit", MlMeth: methO(sys_setrecursionlimit), MlFlags: METH_O,
		MlDoc: "setrecursionlimit($module, limit, /)\n--\n\nSet the maximum depth of the Python interpreter stack to n.\n\n" +
			"This limit prevents infinite recursion from causing an overflow of the C\n" +
			"stack and crashing Python.  The highest possible limit is platform-\n" +
			"dependent."},
	{MlName: "_settraceallthreads", MlMeth: methO(sys__settraceallthreads), MlFlags: METH_O,
		MlDoc: "_settraceallthreads($module, function, /)\n--\n\n" +
			"Set the global debug tracing function in all running threads belonging to the current interpreter.\n\n" +
			"It will be called on each function call. See the debugger chapter\n" +
			"in the library manual."},
	{MlName: "settrace", MlMeth: methO(sys_settrace), MlFlags: METH_O,
		MlDoc: "settrace($module, function, /)\n--\n\nSet the global debug tracing function.\n\n" +
			"It will be called on each function call.  See the debugger chapter\n" +
			"in the library manual."},
	{MlName: "gettrace", MlMeth: methNoargs(sys_gettrace_impl), MlFlags: METH_NOARGS,
		MlDoc: "gettrace($module, /)\n--\n\nReturn the global debug tracing function set with sys.settrace.\n\n" +
			"See the debugger chapter in the library manual."},
	{MlName: "call_tracing", MlMeth: methFastcall(sys_call_tracing), MlFlags: METH_FASTCALL,
		MlDoc: "call_tracing($module, func, args, /)\n--\n\nCall func(*args), while tracing is enabled.\n\n" +
			"The tracing state is saved, and restored afterwards.  This is intended\n" +
			"to be called from a debugger from a checkpoint, to recursively debug\n" +
			"some other code."},
	{MlName: "set_coroutine_origin_tracking_depth", MlMeth: methFastcallKw(sys_set_coroutine_origin_tracking_depth),
		MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "set_coroutine_origin_tracking_depth($module, /, depth)\n--\n\n" +
			"Enable or disable origin tracking for coroutine objects in this thread.\n\n" +
			"Coroutine objects will track 'depth' frames of traceback information\n" +
			"about where they came from, available in their cr_origin attribute.\n\n" +
			"Set a depth of 0 to disable."},
	{MlName: "get_coroutine_origin_tracking_depth", MlMeth: methNoargs(sys_get_coroutine_origin_tracking_depth),
		MlFlags: METH_NOARGS,
		MlDoc: "get_coroutine_origin_tracking_depth($module, /)\n--\n\n" +
			"Check status of origin tracking for coroutine objects in this thread."},
	{MlName: "set_asyncgen_hooks", MlMeth: methVarargsKw(sys_set_asyncgen_hooks), MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc: set_asyncgen_hooks_doc},
	{MlName: "get_asyncgen_hooks", MlMeth: methNoargs(sys_get_asyncgen_hooks_impl), MlFlags: METH_NOARGS,
		MlDoc: "get_asyncgen_hooks($module, /)\n--\n\nReturn the installed asynchronous generators hooks.\n\n" +
			"This returns a namedtuple of the form (firstiter, finalizer)."},
	{MlName: "unraisablehook", MlMeth: methO(sys_unraisablehook), MlFlags: METH_O,
		MlDoc: "unraisablehook($module, unraisable, /)\n--\n\nHandle an unraisable exception.\n\n" +
			"The unraisable argument has the following attributes:\n\n" +
			"* exc_type: Exception type.\n" +
			"* exc_value: Exception value, can be None.\n" +
			"* exc_traceback: Exception traceback, can be None.\n" +
			"* err_msg: Error message, can be None.\n" +
			"* object: Object causing the exception, can be None."},
	{MlName: "get_int_max_str_digits", MlMeth: methNoargs(sys_get_int_max_str_digits_impl), MlFlags: METH_NOARGS,
		MlDoc: "get_int_max_str_digits($module, /)\n--\n\n" +
			"Return the maximum string digits limit for non-binary int<->str conversions."},
	{MlName: "set_int_max_str_digits", MlMeth: methFastcallKw(sys_set_int_max_str_digits), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "set_int_max_str_digits($module, /, maxdigits)\n--\n\n" +
			"Set the maximum string digits limit for non-binary int<->str conversions."},
	{MlName: "get_lazy_imports", MlMeth: methNoargs(sys_get_lazy_imports_impl), MlFlags: METH_NOARGS,
		MlDoc: "get_lazy_imports($module, /)\n--\n\n" +
			"Return the lazy import mode for the current interpreter.\n\n" +
			"The mode is \"all\" if eligible module-scope imports are potentially lazy.\n" +
			"The default mode, \"normal\", respects the 'lazy' keyword and\n" +
			"__lazy_modules__."},
	{MlName: "set_lazy_imports", MlMeth: methFastcallKw(sys_set_lazy_imports), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "set_lazy_imports($module, /, mode)\n--\n\n" +
			"Set the lazy import mode for the current interpreter.\n\n" +
			"The mode parameter must be one of these strings:\n" +
			"- \"all\": Make eligible module-scope imports potentially lazy.\n" +
			"- \"normal\": Respect the 'lazy' keyword and __lazy_modules__.\n\n" +
			"The filter from sys.set_lazy_imports_filter can force an eager import."},
	{MlName: "get_lazy_imports_filter", MlMeth: methNoargs(sys_get_lazy_imports_filter_impl), MlFlags: METH_NOARGS,
		MlDoc: "get_lazy_imports_filter($module, /)\n--\n\n" +
			"Get the current lazy imports filter callback.\n\n" +
			"Returns the filter callable or None if no filter is set."},
	{MlName: "set_lazy_imports_filter", MlMeth: methFastcallKw(sys_set_lazy_imports_filter), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "set_lazy_imports_filter($module, /, filter)\n--\n\n" +
			"Set the lazy imports filter callback.\n\n" +
			"The filter receives three positional arguments:\n\n" +
			"(importing_module_name, resolved_imported_module_name, fromlist)\n\n" +
			"The filter returns True to allow a lazy import, or False to force an\n" +
			"eager import.\n" +
			"The filter runs when the import statement executes.\n\n" +
			"Pass None to clear the filter."},
	{MlName: "getallocatedblocks", MlMeth: methNoargs(sys_getallocatedblocks), MlFlags: METH_NOARGS,
		MlDoc: "getallocatedblocks($module, /)\n" +
			"--\n" +
			"\n" +
			"Return the number of memory blocks currently allocated."},
	{MlName: "getunicodeinternedsize", MlMeth: methFastcallKw(sys_getunicodeinternedsize), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "getunicodeinternedsize($module, /, *, _only_immortal=False)\n" +
			"--\n" +
			"\n" +
			"Return the number of elements of the unicode interned dictionary"},
	{MlName: "_is_immortal", MlMeth: methO(sys__is_immortal), MlFlags: METH_O,
		MlDoc: "_is_immortal($module, op, /)\n" +
			"--\n" +
			"\n" +
			"Return True if the given object is \"immortal\" per PEP 683.\n" +
			"\n" +
			"This function should be used for specialized purposes only."},
	{MlName: "_debugmallocstats", MlMeth: methNoargs(sys__debugmallocstats_impl), MlFlags: METH_NOARGS,
		MlDoc: "_debugmallocstats($module, /)\n" +
			"--\n" +
			"\n" +
			"Print summary info to stderr about the state of pymalloc's structures.\n" +
			"\n" +
			"In Py_DEBUG mode, also perform some expensive internal consistency\n" +
			"checks."},
	{MlName: "activate_stack_trampoline", MlMeth: methO(sys_activate_stack_trampoline), MlFlags: METH_O,
		MlDoc: "activate_stack_trampoline($module, backend, /)\n" +
			"--\n" +
			"\n" +
			"Activate stack profiler trampoline *backend*."},
	{MlName: "deactivate_stack_trampoline", MlMeth: methNoargs(sys_deactivate_stack_trampoline_impl), MlFlags: METH_NOARGS,
		MlDoc: "deactivate_stack_trampoline($module, /)\n" +
			"--\n" +
			"\n" +
			"Deactivate the current stack profiler trampoline backend.\n" +
			"\n" +
			"If no stack profiler is activated, this function has no effect."},
	{MlName: "is_stack_trampoline_active", MlMeth: methNoargs(sys_is_stack_trampoline_active_impl), MlFlags: METH_NOARGS,
		MlDoc: "is_stack_trampoline_active($module, /)\n" +
			"--\n" +
			"\n" +
			"Return *True* if a stack profiler trampoline is active."},
	{MlName: "is_remote_debug_enabled", MlMeth: methNoargs(sys_is_remote_debug_enabled_impl), MlFlags: METH_NOARGS,
		MlDoc: "is_remote_debug_enabled($module, /)\n" +
			"--\n" +
			"\n" +
			"Return True if remote debugging is enabled, False otherwise."},
	{MlName: "remote_exec", MlMeth: methFastcallKw(sys_remote_exec), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "remote_exec($module, /, pid, script)\n" +
			"--\n" +
			"\n" +
			"Executes a file containing Python code in a given remote Python process.\n" +
			"\n" +
			"This function returns immediately, and the code will be executed by the\n" +
			"target process's main thread at the next available opportunity,\n" +
			"similarly to how signals are handled.  There is no interface to\n" +
			"determine when the code has been executed.  The caller is responsible\n" +
			"for making sure that the file still exists whenever the remote process\n" +
			"tries to read it and that it hasn't been overwritten.\n" +
			"\n" +
			"The remote process must be running a CPython interpreter of the same\n" +
			"major and minor version as the local process.  If either the local or\n" +
			"remote interpreter is pre-release (alpha, beta, or release candidate)\n" +
			"then the local and remote interpreters must be the same exact version.\n" +
			"\n" +
			"Args:\n" +
			"     pid (int): The process ID of the target Python process.\n" +
			"     script (str|bytes): The path to a file containing\n" +
			"         the Python code to be executed."},
	{MlName: "_dump_tracelets", MlMeth: methFastcallKw(sys__dump_tracelets), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "_dump_tracelets($module, /, outpath)\n" +
			"--\n" +
			"\n" +
			"Dump the graph of tracelets in graphviz format"},
	{MlName: "_baserepl", MlMeth: methNoargs(sys__baserepl_impl), MlFlags: METH_NOARGS,
		MlDoc: "_baserepl($module, /)\n--\n\nPrivate function for getting the base REPL"},
	{MlName: "_get_cpu_count_config", MlMeth: methNoargs(sys__get_cpu_count_config), MlFlags: METH_NOARGS,
		MlDoc: "_get_cpu_count_config($module, /)\n--\n\nPrivate function for getting PyConfig.cpu_count"},
	{MlName: "_is_gil_enabled", MlMeth: methNoargs(sys__is_gil_enabled), MlFlags: METH_NOARGS,
		MlDoc: "_is_gil_enabled($module, /)\n--\n\nReturn True if the GIL is currently enabled and False otherwise."},
}...)

// sys_dlopenflags_methods returns the functions that sys has where C
// defines HAVE_DLOPEN.
func sys_dlopenflags_methods() []PyMethodDef {
	if runtime.GOOS == "windows" {
		return nil
	}
	return []PyMethodDef{
		{MlName: "getdlopenflags", MlMeth: methNoargs(sys_getdlopenflags_impl), MlFlags: METH_NOARGS,
			MlDoc: "getdlopenflags($module, /)\n" +
				"--\n" +
				"\n" +
				"Return the current value of the flags that are used for dlopen calls.\n" +
				"\n" +
				"The flag constants are defined in the os module."},
		{MlName: "setdlopenflags", MlMeth: methO(sys_setdlopenflags), MlFlags: METH_O,
			MlDoc: "setdlopenflags($module, flags, /)\n" +
				"--\n" +
				"\n" +
				"Set the flags used by the interpreter for dlopen calls.\n" +
				"\n" +
				"This is used, for example, when the interpreter loads extension\n" +
				"modules. Among other things, this will enable a lazy resolving of\n" +
				"symbols when importing a module, if called as sys.setdlopenflags(0).\n" +
				"To share symbols across extension modules, call as\n" +
				"sys.setdlopenflags(os.RTLD_GLOBAL).  Symbolic names for the flag\n" +
				"modules can be found in the os module (RTLD_xxx constants, e.g.\n" +
				"os.RTLD_LAZY)."},
	}
}

// list_builtin_module_names returns the sorted tuple of the names of the
// built-in modules (sys.builtin_module_names).
func list_builtin_module_names(ts *ThreadState) Value {
	// orochi: the body of _PyImport_GetBuiltinModuleNames of
	// Python/import.c, over the run's table (INITTAB); sys and builtins,
	// which the interpreter makes at its start-up, are added when the
	// table does not have them.
	list := PyList_New(0).value()
	haveSys, haveBuiltins := false, false
	for _, inittab := range INITTAB(ts) {
		name := PyUnicode_FromString(inittab.name)
		if PyList_Append(ts, list, name) < 0 {
			return NULL
		}
		haveSys = haveSys || inittab.name == "sys"
		haveBuiltins = haveBuiltins || inittab.name == "builtins"
	}
	if !haveSys && PyList_Append(ts, list, PyUnicode_FromString("sys")) < 0 {
		return NULL
	}
	if !haveBuiltins && PyList_Append(ts, list, PyUnicode_FromString("builtins")) < 0 {
		return NULL
	}
	if PyList_Sort(ts, list) != 0 {
		return NULL
	}
	tuple := PyList_AsTuple(ts, list)
	return tuple
}

// list_stdlib_module_names returns the frozenset of the names of the
// modules of the standard library (sys.stdlib_module_names).
func list_stdlib_module_names(ts *ThreadState) Value {
	length := len(_Py_stdlib_module_names)
	names := PyTuple_New(length)

	for i := 0; i < length; i++ {
		name := PyUnicode_FromString(_Py_stdlib_module_names[i])
		names.ObItem[i] = name
	}

	set := PyObject_CallOneArg(ts, typeValue(&PyFrozenSet_Type), names.value())
	return set
}

const sys_doc = "This module provides access to some objects used or maintained by the\n" +
	"interpreter and to functions that interact strongly with the interpreter.\n" +
	"\n" +
	"Dynamic objects:\n" +
	"\n" +
	"argv -- command line arguments; argv[0] is the script pathname if known\n" +
	"path -- module search path; path[0] is the script directory, else ''\n" +
	"modules -- dictionary of loaded modules\n" +
	"\n" +
	"displayhook -- called to show results in an interactive session\n" +
	"excepthook -- called to handle any uncaught exception other than SystemExit\n" +
	"  To customize printing in an interactive session or to install a custom\n" +
	"  top-level exception handler, assign other functions to replace these.\n" +
	"\n" +
	"stdin -- standard input file object; used by input()\n" +
	"stdout -- standard output file object; used by print()\n" +
	"stderr -- standard error object; used for error messages\n" +
	"  By assigning other file objects (or objects that behave like files)\n" +
	"  to these, it is possible to redirect all of the interpreter's I/O.\n" +
	"\n" +
	"last_exc - the last uncaught exception\n" +
	"  Only available in an interactive session after a\n" +
	"  traceback has been printed.\n" +
	"last_type -- type of last uncaught exception\n" +
	"last_value -- value of last uncaught exception\n" +
	"last_traceback -- traceback of last uncaught exception\n" +
	"  These three are the (deprecated) legacy representation of last_exc.\n" +
	/* concatenating string here */
	"\n" +
	"Static objects:\n" +
	"\n" +
	"abi_info -- Python ABI information.\n" +
	"builtin_module_names -- tuple of module names built into this interpreter\n" +
	"copyright -- copyright notice pertaining to this interpreter\n" +
	"exec_prefix -- prefix used to find the machine-specific Python library\n" +
	"executable -- absolute path of the executable binary of the Python interpreter\n" +
	"float_info -- a named tuple with information about the float implementation.\n" +
	"float_repr_style -- string indicating the style of repr() output for floats\n" +
	"hash_info -- a named tuple with information about the hash algorithm.\n" +
	"hexversion -- version information encoded as a single integer\n" +
	"implementation -- Python implementation information.\n" +
	"int_info -- a named tuple with information about the int implementation.\n" +
	"maxsize -- the largest supported length of containers.\n" +
	"maxunicode -- the value of the largest Unicode code point\n" +
	"platform -- platform identifier\n" +
	"prefix -- prefix used to find the Python library\n" +
	"thread_info -- a named tuple with information about the thread implementation.\n" +
	"version -- the version of this interpreter as a string\n" +
	"version_info -- version information as a named tuple\n" +
	"__stdin__ -- the original stdin; don't touch!\n" +
	"__stdout__ -- the original stdout; don't touch!\n" +
	"__stderr__ -- the original stderr; don't touch!\n" +
	"__displayhook__ -- the original displayhook; don't touch!\n" +
	"__excepthook__ -- the original excepthook; don't touch!\n" +
	"\n" +
	"Functions:\n" +
	"\n" +
	"displayhook() -- print an object to the screen, and save it in builtins._\n" +
	"excepthook() -- print an exception and its traceback to sys.stderr\n" +
	"exception() -- return the current thread's active exception\n" +
	"exc_info() -- return information about the current thread's active exception\n" +
	"exit() -- exit the interpreter by raising SystemExit\n" +
	"getdlopenflags() -- returns flags to be used for dlopen() calls\n" +
	"getprofile() -- get the global profiling function\n" +
	"getrefcount() -- return the reference count for an object (plus one :-)\n" +
	"getrecursionlimit() -- return the max recursion depth for the interpreter\n" +
	"getsizeof() -- return the size of an object in bytes\n" +
	"gettrace() -- get the global debug tracing function\n" +
	"setdlopenflags() -- set the flags to be used for dlopen() calls\n" +
	"setprofile() -- set the global profiling function\n" +
	"setrecursionlimit() -- set the max recursion depth for the interpreter\n" +
	"settrace() -- set the global debug tracing function\n"

const flags__doc__ = "sys.flags\n" +
	"\n" +
	"Flags provided through command line arguments or environment vars."

// FlagsType is the type of sys.flags.
var FlagsType TypeObject

var flags_fields = []PyStructSequence_Field{
	{"debug", "-d"},
	{"inspect", "-i"},
	{"interactive", "-i"},
	{"optimize", "-O or -OO"},
	{"dont_write_bytecode", "-B"},
	{"no_user_site", "-s"},
	{"no_site", "-S"},
	{"ignore_environment", "-E"},
	{"verbose", "-v"},
	{"bytes_warning", "-b"},
	{"quiet", "-q"},
	{"hash_randomization", "-R"},
	{"isolated", "-I"},
	{"dev_mode", "-X dev"},
	{"utf8_mode", "-X utf8"},
	{"warn_default_encoding", "-X warn_default_encoding"},
	{"safe_path", "-P"},
	{"int_max_str_digits", "-X int_max_str_digits"},
	{"gil", "-X gil"},
	{"thread_inherit_context", "-X thread_inherit_context"},
	{"context_aware_warnings", "-X context_aware_warnings"},
	{"lazy_imports", "-X lazy_imports"},
}

// SYS_FLAGS_INT_MAX_STR_DIGITS is the index of int_max_str_digits in
// sys.flags.
const SYS_FLAGS_INT_MAX_STR_DIGITS = 17

var flags_desc = PyStructSequence_Desc{
	Name:        "sys.flags",  /* name */
	Doc:         flags__doc__, /* doc */
	Fields:      flags_fields, /* fields */
	NInSequence: 18,
}

// sys_set_flag sets the field pos of flags to value.
func sys_set_flag(flags Value, pos int, value Value) {
	PyStructSequence_SET_ITEM(flags, pos, value)
}

// _PySys_SetFlagObj sets sys.flags to a copy with value in the field pos.
func _PySys_SetFlagObj(ts *ThreadState, pos int, value Value) int {
	flags_str := internedValue(ts, "flags")

	old_flags := _PySys_GetRequiredAttr(ts, flags_str)
	if old_flags.IsNULL() {
		return -1
	}

	new_flags := PyStructSequence_New(ts, &FlagsType)
	if new_flags.IsNULL() {
		return -1
	}

	// orochi: C copies the items of whatever object sys.flags is. The items
	// of an object that is not a sys.flags cannot be read here, so then the
	// values of the configuration stand for them.
	if !Py_IS_TYPE(old_flags, &FlagsType) {
		if set_flags_from_config(ts, ts.interp, new_flags) < 0 {
			return -1
		}
		sys_set_flag(new_flags, pos, value)
		return _PySys_SetAttr(ts, flags_str, new_flags)
	}

	for i := range flags_fields {
		if i != pos {
			sys_set_flag(new_flags, i, PyStructSequence_GET_ITEM(old_flags, i))
		} else {
			sys_set_flag(new_flags, pos, value)
		}
	}

	return _PySys_SetAttr(ts, flags_str, new_flags)
}

// _PySys_SetFlagInt sets the field pos of sys.flags to the int value.
func _PySys_SetFlagInt(ts *ThreadState, pos int, value int) int {
	obj := PyLong_FromLong(int64(value))
	res := _PySys_SetFlagObj(ts, pos, obj)
	return res
}

// set_flags_from_config sets the fields of flags from the configuration
// of interp.
func set_flags_from_config(ts *ThreadState, interp *Interpreter, flags Value) int {
	// orochi: interp->runtime->preconfig is the pre-configuration of the
	// run (see _PyRuntimeState); an interpreter made without a
	// configuration has none, and reads a zero one.
	preconfig := &PyPreConfig{}
	if interp.config.runtime != nil {
		preconfig = &interp.config.runtime.preconfig
	}
	config := _PyInterpreterState_GetConfig(interp)

	pos := 0
	SetFlagObj := func(value Value) {
		sys_set_flag(flags, pos, value)
		pos++
	}
	SetFlag := func(expr int) { SetFlagObj(PyLong_FromLong(int64(expr))) }

	SetFlag(config.ParserDebug)
	SetFlag(config.Inspect)
	SetFlag(config.Interactive)
	SetFlag(config.OptimizationLevel)
	SetFlag(b2i(config.WriteBytecode == 0))
	SetFlag(b2i(config.UserSiteDirectory == 0))
	SetFlag(b2i(config.SiteImport == 0))
	SetFlag(b2i(config.UseEnvironment == 0))
	SetFlag(config.Verbose)
	SetFlag(config.BytesWarning)
	SetFlag(config.Quiet)
	SetFlag(b2i(config.UseHashSeed == 0 || config.HashSeed != 0))
	SetFlag(config.Isolated)
	SetFlagObj(PyBool_FromLong(config.DevMode != 0))
	SetFlag(preconfig.Utf8Mode)
	SetFlag(config.WarnDefaultEncoding)
	SetFlagObj(PyBool_FromLong(config.SafePath != 0))
	SetFlag(config.IntMaxStrDigits)
	// orochi: not Py_GIL_DISABLED: the build has a GIL.
	SetFlagObj(PyLong_FromLong(1))
	SetFlag(config.ThreadInheritContext)
	SetFlag(config.ContextAwareWarnings)
	SetFlag(config.LazyImports)
	return 0
}

// make_flags returns a new sys.flags.
func make_flags(ts *ThreadState, interp *Interpreter) Value {
	flags := PyStructSequence_New(ts, &FlagsType)
	if flags.IsNULL() {
		return NULL
	}

	if set_flags_from_config(ts, interp, flags) < 0 {
		return NULL
	}
	return flags
}

const version_info__doc__ = "sys.version_info\n" +
	"\n" +
	"Version information as a named tuple."

// VersionInfoType is the type of sys.version_info.
var VersionInfoType TypeObject

var version_info_fields = []PyStructSequence_Field{
	{"major", "Major release number"},
	{"minor", "Minor release number"},
	{"micro", "Patch release number"},
	{"releaselevel", "'alpha', 'beta', 'candidate', or 'final'"},
	{"serial", "Serial release number"},
}

var version_info_desc = PyStructSequence_Desc{
	Name:        "sys.version_info",  /* name */
	Doc:         version_info__doc__, /* doc */
	Fields:      version_info_fields, /* fields */
	NInSequence: 5,
}

// The version of Python that orochi is (Include/patchlevel.h).
const (
	PY_MAJOR_VERSION  = 3
	PY_MINOR_VERSION  = 15
	PY_MICRO_VERSION  = 3
	PY_RELEASE_LEVEL  = PY_RELEASE_LEVEL_FINAL
	PY_RELEASE_SERIAL = 0

	PY_RELEASE_LEVEL_ALPHA = 0xA
	PY_RELEASE_LEVEL_BETA  = 0xB
	PY_RELEASE_LEVEL_GAMMA = 0xC
	PY_RELEASE_LEVEL_FINAL = 0xF

	PY_VERSION     = "3.15.3"
	PY_VERSION_HEX = PY_MAJOR_VERSION<<24 | PY_MINOR_VERSION<<16 | PY_MICRO_VERSION<<8 |
		PY_RELEASE_LEVEL<<4 | PY_RELEASE_SERIAL

	// PYTHON_API_VERSION is sys.api_version (Include/modsupport.h).
	PYTHON_API_VERSION = 1013
)

// make_version_info returns sys.version_info.
func make_version_info(ts *ThreadState) Value {
	var s string
	pos := 0

	version_info := PyStructSequence_New(ts, &VersionInfoType)
	if version_info.IsNULL() {
		return NULL
	}

	/*
	 * These release level checks are mutually exclusive and cover
	 * the field, so don't get too fancy with the pre-processor!
	 */
	switch PY_RELEASE_LEVEL {
	case PY_RELEASE_LEVEL_ALPHA:
		s = "alpha"
	case PY_RELEASE_LEVEL_BETA:
		s = "beta"
	case PY_RELEASE_LEVEL_GAMMA:
		s = "candidate"
	case PY_RELEASE_LEVEL_FINAL:
		s = "final"
	}

	SetIntItem := func(flag int64) {
		PyStructSequence_SET_ITEM(version_info, pos, PyLong_FromLong(flag))
		pos++
	}
	SetStrItem := func(flag string) {
		PyStructSequence_SET_ITEM(version_info, pos, PyUnicode_FromString(flag))
		pos++
	}

	SetIntItem(PY_MAJOR_VERSION)
	SetIntItem(PY_MINOR_VERSION)
	SetIntItem(PY_MICRO_VERSION)
	SetStrItem(s)
	SetIntItem(PY_RELEASE_SERIAL)

	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return version_info
}

/* sys.implementation values */

// _PySys_ImplName is sys.implementation.name. orochi: "orochi", where
// CPython has "cpython".
const _PySys_ImplName = "orochi"

// _PySys_ImplCacheTag is sys.implementation.cache_tag, which names the
// files of __pycache__: NAME "-" MAJOR MINOR. orochi: "orochi-315",
// where CPython has "cpython-315": orochi's pyc files hold orochi's
// bytecode (see import.go).
const _PySys_ImplCacheTag = _PySys_ImplName + "-" + "3" + "15"

// sysImplementationMultiarch is sys.implementation._multiarch, the
// platform triplet that CPython's configure substitutes for
// PLATFORM_TRIPLET (empty where there is none). orochi: Go has no
// configure-time host triplet, so the linux triplets are the GNU ones of
// the supported architectures; darwin's is "darwin", as configure's
// PLATFORM_TRIPLET is there.
func sysImplementationMultiarch() string {
	if runtime.GOOS == "darwin" {
		return "darwin"
	}
	if runtime.GOOS == "linux" {
		switch runtime.GOARCH {
		case "amd64":
			return "x86_64-linux-gnu"
		case "arm64":
			return "aarch64-linux-gnu"
		}
	}
	return ""
}

// make_impl_info returns sys.implementation, a types.SimpleNamespace.
//
// orochi: the implementation is orochi, whose version is the version
// of Python it is (version_info); supports_isolated_interpreters is
// False until the _interpreters module exists.
func make_impl_info(ts *ThreadState, version_info Value) Value {
	var res int
	var value, ns Value

	impl_info := PyDict_New()

	/* populate the dict */

	value = PyUnicode_FromString(_PySys_ImplName)
	res = PyDict_SetItemString(ts, impl_info, "name", value)
	if res < 0 {
		return NULL
	}

	value = PyUnicode_FromString(_PySys_ImplCacheTag)
	res = PyDict_SetItemString(ts, impl_info, "cache_tag", value)
	if res < 0 {
		return NULL
	}

	res = PyDict_SetItemString(ts, impl_info, "version", version_info)
	if res < 0 {
		return NULL
	}

	if multiarch := sysImplementationMultiarch(); multiarch != "" {
		value = PyUnicode_FromString(multiarch)
		res = PyDict_SetItemString(ts, impl_info, "_multiarch", value)
		if res < 0 {
			return NULL
		}
	}

	value = PyLong_FromLong(PY_VERSION_HEX)
	res = PyDict_SetItemString(ts, impl_info, "hexversion", value)
	if res < 0 {
		return NULL
	}

	// PEP-734
	value = Py_False
	res = PyDict_SetItemString(ts, impl_info, "supports_isolated_interpreters", value)
	if res < 0 {
		return NULL
	}

	/* dict ready */

	ns = _PyNamespace_New(ts, impl_info)
	return ns
}

// make_abi_info returns sys.abi_info of CPython 3.15.3, a
// types.SimpleNamespace. orochi is not free-threaded (the GIL is never
// disabled) and is not a debug build.
func make_abi_info(ts *ThreadState) Value {
	abi_info := PyDict_New()
	// sizeof(void *) * 8 of the platform.
	pointerBits := int64(32 << (^uintptr(0) >> 63))
	if PyDict_SetItemString(ts, abi_info, "pointer_bits", PyLong_FromLong(pointerBits)) < 0 {
		return NULL
	}
	if PyDict_SetItemString(ts, abi_info, "free_threaded", Py_False) < 0 {
		return NULL
	}
	if PyDict_SetItemString(ts, abi_info, "debug", Py_False) < 0 {
		return NULL
	}
	byteorder := "little"
	if binary.NativeEndian.Uint16([]byte{1, 0}) != 1 {
		byteorder = "big"
	}
	if PyDict_SetItemString(ts, abi_info, "byteorder", PyUnicode_FromString(byteorder)) < 0 {
		return NULL
	}
	return _PyNamespace_New(ts, abi_info)
}

// sysmodule is the definition of the sys module.
var sysmodule = PyModuleDef{
	MName:    "sys",
	MDoc:     sys_doc,
	MMethods: sys_methods,
}

// _PySys_InitCore sets the attributes of sys that do not come from the
// configuration.
func _PySys_InitCore(ts *ThreadState, sysdict *DictObject) PyStatus {
	var version_info Value
	var res int
	interp := ts.interp
	d := sysdict.value()

	/* Updating the sys namespace, returning NULL pointer on error */
	SET_SYS := func(key string, value Value) bool {
		if value.IsNULL() {
			return false
		}
		res = PyDict_SetItemString(ts, d, key, value)
		return res >= 0
	}

	SET_SYS_FROM_STRING := func(key, value string) bool {
		return SET_SYS(key, PyUnicode_FromString(value))
	}

	/* stdin/stdout/stderr are set in pylifecycle.c */

	COPY_SYS_ATTR := func(tokey, fromkey string) bool {
		return SET_SYS(tokey, PyMapping_GetItemString(ts, d, fromkey))
	}

	ENSURE_INFO_TYPE := func(typ *TypeObject, desc *PyStructSequence_Desc) bool {
		return _PyStructSequence_InitBuiltinWithFlags(ts, typ, desc, Py_TPFLAGS_DISALLOW_INSTANTIATION) >= 0
	}

	byteorder := "big"
	if binary.NativeEndian.Uint16([]byte{1, 0}) == 1 {
		byteorder = "little"
	}

	if !COPY_SYS_ATTR("__displayhook__", "displayhook") ||
		!COPY_SYS_ATTR("__excepthook__", "excepthook") ||
		!COPY_SYS_ATTR("__breakpointhook__", "breakpointhook") ||
		!COPY_SYS_ATTR("__unraisablehook__", "unraisablehook") {
		goto err_occurred
	}

	if !SET_SYS_FROM_STRING("version", Py_GetVersion()) ||
		!SET_SYS("hexversion", PyLong_FromLong(PY_VERSION_HEX)) ||
		// orochi: _Py_gitidentifier() and _Py_gitversion() are empty: the
		// build has no git information; the name is orochi's.
		!SET_SYS("_git", PyTuple_Pack(PyUnicode_FromString("orochi"), PyUnicode_FromString(""), PyUnicode_FromString(""))) ||
		// orochi: _PYTHONFRAMEWORK is empty: not a macOS framework build.
		!SET_SYS_FROM_STRING("_framework", "") ||
		!SET_SYS("api_version", PyLong_FromLong(PYTHON_API_VERSION)) ||
		!SET_SYS_FROM_STRING("copyright", Py_GetCopyright()) ||
		!SET_SYS_FROM_STRING("platform", Py_GetPlatform()) ||
		!SET_SYS("maxsize", PyLong_FromSsize_t(math.MaxInt)) {
		goto err_occurred
	}
	// orochi: the types of float_info and int_info are made ready here;
	// CPython's _PyFloat_InitTypes and _PyLong_InitTypes do it before.
	if _PyStructSequence_InitBuiltin(ts, &FloatInfoType, &floatinfo_desc) < 0 ||
		_PyStructSequence_InitBuiltin(ts, &Int_InfoType, &int_info_desc) < 0 {
		goto type_init_failed
	}
	if !SET_SYS("float_info", PyFloat_GetInfo(ts)) ||
		!SET_SYS("int_info", PyLong_GetInfo(ts)) {
		goto err_occurred
	}
	/* initialize hash_info */
	if _PyStructSequence_InitBuiltin(ts, &Hash_InfoType, &hash_info_desc) < 0 {
		goto type_init_failed
	}
	if !SET_SYS("hash_info", get_hash_info(ts)) ||
		!SET_SYS("maxunicode", PyLong_FromLong(0x10FFFF)) ||
		!SET_SYS("builtin_module_names", list_builtin_module_names(ts)) ||
		!SET_SYS("stdlib_module_names", list_stdlib_module_names(ts)) ||
		!SET_SYS_FROM_STRING("byteorder", byteorder) {
		goto err_occurred
	}

	// ABIFLAGS is defined on the platforms other than Windows.
	if runtime.GOOS != "windows" && !SET_SYS_FROM_STRING("abiflags", "") {
		goto err_occurred
	}

	/* version_info */
	if !ENSURE_INFO_TYPE(&VersionInfoType, &version_info_desc) {
		goto type_init_failed
	}
	version_info = make_version_info(ts)
	if !SET_SYS("version_info", version_info) {
		goto err_occurred
	}

	/* implementation */
	if !SET_SYS("implementation", make_impl_info(ts, version_info)) {
		goto err_occurred
	}

	// sys.flags: updated in-place later by _PySys_UpdateConfig()
	if !ENSURE_INFO_TYPE(&FlagsType, &flags_desc) {
		goto type_init_failed
	}
	if !SET_SYS("flags", make_flags(ts, ts.interp)) {
		goto err_occurred
	}

	/* float repr style: 0.03 (short) vs 0.029999999999999999 (legacy) */
	if !SET_SYS_FROM_STRING("float_repr_style", "short") {
		goto err_occurred
	}

	if !SET_SYS("thread_info", PyThread_GetInfo(ts)) {
		goto err_occurred
	}

	if !SET_SYS("abi_info", make_abi_info(ts)) {
		goto err_occurred
	}

	/* initialize asyncgen_hooks */
	if _PyStructSequence_InitBuiltin(ts, &AsyncGenHooksType, &asyncgen_hooks_desc) < 0 {
		goto type_init_failed
	}

	/* adding sys.path_hooks and sys.path_importer_cache */
	if !SET_SYS("meta_path", PyList_New(0).value()) ||
		!SET_SYS("path_importer_cache", PyDict_New()) ||
		!SET_SYS("path_hooks", PyList_New(0).value()) {
		goto err_occurred
	}

	if !SET_SYS("_path0", Py_None) {
		goto err_occurred
	}

	if PyErr_Occurred(ts) != nil {
		goto err_occurred
	}
	_ = interp
	return _PyStatus_OK()

type_init_failed:
	return _PyStatus_ERR("failed to initialize a type")

err_occurred:
	return _PyStatus_ERR("can't initialize sys module")
}

// Update sys attributes for a new PyConfig configuration.
// This function also adds attributes that _PySys_InitCore() didn't add.
func _PySys_UpdateConfig(ts *ThreadState) int {
	interp := ts.interp
	sysdict := interp.sysdict.value()
	config := _PyInterpreterState_GetConfig(interp)
	var res int
	var flags Value
	var stdlibdir *string

	SET_SYS := func(key string, value Value) bool {
		if value.IsNULL() {
			return false
		}
		res = PyDict_SetItemString(ts, sysdict, key, value)
		return res >= 0
	}

	COPY_LIST := func(key string, value []string) bool {
		return SET_SYS(key, _PyWideStringList_AsList(value))
	}

	SET_SYS_FROM_WSTR := func(key, value string) bool {
		return SET_SYS(key, PyUnicode_FromString(value))
	}

	COPY_WSTR := func(sys_attr string, wstr *string) bool {
		if wstr != nil {
			return SET_SYS_FROM_WSTR(sys_attr, *wstr)
		}
		return true
	}

	if config.ModuleSearchPathsSet != 0 {
		if !COPY_LIST("path", config.ModuleSearchPaths) {
			goto err_occurred
		}
	}

	if !COPY_WSTR("executable", config.Executable) ||
		!COPY_WSTR("_base_executable", config.BaseExecutable) ||
		!COPY_WSTR("prefix", config.Prefix) ||
		!COPY_WSTR("base_prefix", config.BasePrefix) ||
		!COPY_WSTR("exec_prefix", config.ExecPrefix) ||
		!COPY_WSTR("base_exec_prefix", config.BaseExecPrefix) ||
		!COPY_WSTR("platlibdir", config.Platlibdir) {
		goto err_occurred
	}

	if config.PycachePrefix != nil {
		if !SET_SYS_FROM_WSTR("pycache_prefix", *config.PycachePrefix) {
			goto err_occurred
		}
	} else {
		if PyDict_SetItemString(ts, sysdict, "pycache_prefix", Py_None) < 0 {
			return -1
		}
	}

	if !COPY_LIST("argv", config.Argv) ||
		!COPY_LIST("orig_argv", config.OrigArgv) ||
		!COPY_LIST("warnoptions", config.Warnoptions) {
		goto err_occurred
	}

	if !SET_SYS("_xoptions", _PyConfig_CreateXOptionsDict(ts, config)) {
		goto err_occurred
	}

	// orochi: _Py_GetStdlibDir() reads the stdlib_dir of the global path
	// configuration (Python/pathconfig.c), which
	// _PyPathConfig_UpdateGlobal copies from the configuration; orochi
	// keeps it in the configuration only.
	stdlibdir = config.StdlibDir
	if stdlibdir != nil && *stdlibdir != "" {
		if !SET_SYS_FROM_WSTR("_stdlib_dir", *stdlibdir) {
			goto err_occurred
		}
	} else {
		if PyDict_SetItemString(ts, sysdict, "_stdlib_dir", Py_None) < 0 {
			return -1
		}
	}

	// replace sys.flags
	flags = PyStructSequence_New(ts, &FlagsType)
	if flags.IsNULL() {
		return -1
	}
	if set_flags_from_config(ts, interp, flags) < 0 {
		return -1
	}
	if _PySys_SetAttr(ts, internedValue(ts, "flags"), flags) < 0 {
		return -1
	}

	if !SET_SYS("dont_write_bytecode", PyBool_FromLong(config.WriteBytecode == 0)) {
		goto err_occurred
	}

	if PyErr_Occurred(ts) != nil {
		goto err_occurred
	}

	return 0

err_occurred:
	return -1
}

/* Set up a preliminary stderr printer until we have enough
   infrastructure for the io module in place.

   Use UTF-8/backslashreplace and ignore EAGAIN errors. */
//
// orochi: the stdprinter of PyFile_NewStdPrinter is not translated; the
// preliminary stderr is a standard stream of stdio.go over the
// interpreter's standard error, with the stdprinter's encoding and error
// handler, which writes each text at once, as the stdprinter does.
func _PySys_SetPreliminaryStderr(ts *ThreadState, sysdict *DictObject) PyStatus {
	newline := "\n"
	pstderr := newStdioTextStream(ts, nil, sysConfigStderr(ts.interp), "<stderr>", "utf-8", "backslashreplace", &newline, false, true)
	if pstderr.IsNULL() {
		goto error
	}
	if PyDict_SetItem(ts, sysdict.value(), _Py_ID.stderr.value(), pstderr) < 0 {
		goto error
	}
	if PyDict_SetItemString(ts, sysdict.value(), "__stderr__", pstderr) < 0 {
		goto error
	}
	return _PyStatus_OK()

error:
	return _PyStatus_ERR("can't set preliminary stderr")
}

// sysConfigStdout and sysConfigStderr return C's stdout and stderr for
// interp: the C library's streams of its run (_PyRuntimeState), which
// take the locks of the run's C streams (cStdioWriter), where writes
// to a nil one (an invalid file descriptor) are lost, or the process's
// for an interpreter made without a configuration.
func sysConfigStdout(interp *Interpreter) io.Writer {
	if runtime := interp.config.runtime; runtime != nil {
		if writerOrNil(runtime.stdout) == nil {
			return io.Discard
		}
		return cStdioWriter(runtime, runtime.stdout)
	}
	return os.Stdout
}

func sysConfigStderr(interp *Interpreter) io.Writer {
	if runtime := interp.config.runtime; runtime != nil {
		if writerOrNil(runtime.stderr) == nil {
			return io.Discard
		}
		return cStdioWriter(runtime, runtime.stderr)
	}
	return os.Stderr
}

/* sys._jit */

// _jit_is_available is sys._jit.is_available(): False, there is no JIT
// compiler (no _Py_TIER2).
func _jit_is_available(ts *ThreadState, module Value) Value {
	_return_value := false
	return PyBool_FromLong(_return_value)
}

// _jit_is_enabled is sys._jit.is_enabled(): interp->jit, False.
func _jit_is_enabled(ts *ThreadState, module Value) Value {
	_return_value := false
	return PyBool_FromLong(_return_value)
}

// _jit_is_active is sys._jit.is_active(): whether the thread runs JIT
// code (current_executor), False.
func _jit_is_active(ts *ThreadState, module Value) Value {
	_return_value := false
	return PyBool_FromLong(_return_value)
}

var _jit_methods = []PyMethodDef{
	{MlName: "is_available", MlMeth: methNoargs(_jit_is_available), MlFlags: METH_NOARGS,
		MlDoc: "is_available($module, /)\n--\n\n" +
			"Return True if the current Python executable supports JIT compilation, and False otherwise."},
	{MlName: "is_enabled", MlMeth: methNoargs(_jit_is_enabled), MlFlags: METH_NOARGS,
		MlDoc: "is_enabled($module, /)\n--\n\n" +
			"Return True if JIT compilation is enabled for the current Python process (implies sys._jit.is_available()), and False otherwise."},
	{MlName: "is_active", MlMeth: methNoargs(_jit_is_active), MlFlags: METH_NOARGS,
		MlDoc: "is_active($module, /)\n--\n\n" +
			"Return True if the topmost Python frame is currently executing JIT code (implies sys._jit.is_enabled()), and False otherwise."},
}

var _jit_module = PyModuleDef{
	MName:    "sys._jit",
	MDoc:     "Utilities for observing just-in-time compilation.",
	MMethods: _jit_methods,
}

/* Create sys module without all attributes.
   _PySys_UpdateConfig() should be called later to add remaining attributes. */
//
// _PySys_Create makes the sys module of the interpreter of ts and
// sys.modules, sets interp.modules and interp.sysdict, and stores the
// module in *sysmod_p.
func _PySys_Create(ts *ThreadState, sysmod_p *Value) PyStatus {
	var modules, sysmod, sysdict, monitoring, _jit, lazyModules Value
	var err int
	var status PyStatus

	interp := ts.interp

	modules = _PyImport_InitModules(interp)
	if modules.IsNULL() {
		goto error
	}

	sysmod = _PyModule_CreateInitialized(ts, &sysmodule)
	if sysmod.IsNULL() {
		return _PyStatus_ERR("failed to create a module object")
	}

	sysdict = PyModule_GetDict(ts, sysmod)
	if sysdict.IsNULL() {
		goto error
	}
	interp.sysdict = asDict(sysdict)

	if copy := PyDict_Copy(ts, sysdict); copy.IsNULL() {
		goto error
	} else {
		interp.sysdictCopy = asDict(copy)
	}

	if PyDict_SetItemString(ts, sysdict, "modules", modules) < 0 {
		goto error
	}

	lazyModules = _PyImport_InitLazyModules(interp) // borrowed reference
	if lazyModules.IsNULL() {
		goto error
	}

	if PyDict_SetItemString(ts, sysdict, "lazy_modules", lazyModules) < 0 {
		goto error
	}

	status = _PySys_SetPreliminaryStderr(ts, interp.sysdict)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	status = _PySys_InitCore(ts, interp.sysdict)
	if _PyStatus_EXCEPTION(status) {
		return status
	}

	if _PyImport_FixupBuiltin(ts, sysmod, "sys", modules) < 0 {
		goto error
	}

	monitoring = _Py_CreateMonitoringObject(ts)
	if monitoring.IsNULL() {
		goto error
	}
	if PyDict_SetItemString(ts, sysdict, "monitoring", monitoring) < 0 {
		goto error
	}

	_jit = _PyModule_CreateInitialized(ts, &_jit_module)
	if _jit.IsNULL() {
		goto error
	}
	err = PyDict_SetItemString(ts, sysdict, "_jit", _jit)
	if err != 0 {
		goto error
	}

	*sysmod_p = sysmod
	return _PyStatus_OK()

error:
	return _PyStatus_ERR("can't initialize sys module")
}

/* Reimplementation of PyFile_WriteString() no calling indirectly
   PyErr_CheckSignals(): avoid the call to PyObject_Str(). */

func sys_pyfile_write_unicode(ts *ThreadState, unicode, file Value) int {
	if file.IsNULL() {
		return -1
	}
	result := PyObject_CallMethodOneArg(ts, file, _Py_ID.write.value(), unicode)
	if result.IsNULL() {
		return -1
	}
	return 0
}

func sys_pyfile_write(ts *ThreadState, text string, file Value) int {
	if file.IsNULL() {
		return -1
	}

	unicode := PyUnicode_FromString(text)
	if unicode.IsNULL() {
		return -1
	}

	err := sys_pyfile_write_unicode(ts, unicode, file)
	return err
}

/* APIs to write to sys.stdout or sys.stderr using a printf-like interface.
   Adapted from code submitted by Just van Rossum.

   PySys_WriteStdout(format, ...)
   PySys_WriteStderr(format, ...)

      The first function writes to sys.stdout; the second to sys.stderr.  When
      there is a problem, they write to the real (C level) stdout or stderr;
      no exceptions are raised.

      PyErr_CheckSignals() is not called to avoid the execution of the Python
      signal handlers: they may raise a new exception whereas sys_write()
      ignores all exceptions.

      Both take a printf-style format string as their first argument followed
      by a variable length argument list determined by the format string.

      *** WARNING ***

      The format should limit the total size of the formatted output string to
      1000 bytes.  In particular, this means that no unrestricted "%s" formats
      should occur; these should be limited using "%.<N>s where <N> is a
      decimal number calculated so that <N> plus the maximum size of other
      formatted text does not exceed 1000 bytes.  Also watch out for "%f",
      which can print hundreds of digits for very large numbers.

*/

// sys_write writes the formatted text to sys.key, or to fp when that
// fails. orochi: PyOS_vsnprintf is fmt.Sprintf, whose verbs read the
// printf formats the callers use (%s, %.Ns, %d); its output is cut at the
// 1000 bytes of C's buffer. fp is the interpreter's standard output or
// error (sysConfigStdout, sysConfigStderr).
func sys_write(ts *ThreadState, key string, fp io.Writer, format string, va []any) {
	const bufferSize = 1001 // sizeof(buffer)

	exc := PyErr_GetRaisedException(ts)
	buffer := fmt.Sprintf(format, va...)
	written := len(buffer)
	if written >= bufferSize {
		buffer = buffer[:bufferSize-1]
	}
	file := _PySys_GetRequiredAttr(ts, internedValue(ts, key))
	if sys_pyfile_write(ts, buffer, file) != 0 {
		PyErr_Clear(ts)
		fputs(buffer, fp)
	}
	if written < 0 || written >= bufferSize {
		truncated := "... truncated"
		if sys_pyfile_write(ts, truncated, file) != 0 {
			fputs(truncated, fp)
		}
	}
	PyErr_SetRaisedException(ts, exc)
}

// fputs writes s to fp: C's fputs to stdout or stderr, whose errors are
// ignored.
func fputs(s string, fp io.Writer) {
	_, _ = io.WriteString(fp, s)
}

// PySys_WriteStdout writes the formatted text to sys.stdout (see
// sys_write).
func PySys_WriteStdout(ts *ThreadState, format string, args ...any) {
	sys_write(ts, "stdout", sysConfigStdout(ts.interp), format, args)
}

// PySys_WriteStderr writes the formatted text to sys.stderr (see
// sys_write).
func PySys_WriteStderr(ts *ThreadState, format string, args ...any) {
	sys_write(ts, "stderr", sysConfigStderr(ts.interp), format, args)
}

// sys_format writes the text that PyUnicode_FromFormat makes of format
// and va to sys.key, or to fp when that fails.
func sys_format(ts *ThreadState, key string, fp io.Writer, format string, va []any) {
	exc := PyErr_GetRaisedException(ts)
	message := PyUnicode_FromFormat(ts, format, va...)
	if !message.IsNULL() {
		file := _PySys_GetRequiredAttr(ts, internedValue(ts, key))
		if sys_pyfile_write_unicode(ts, message, file) != 0 {
			PyErr_Clear(ts)
			utf8 := PyUnicode_AsUTF8(asStr(message))
			fputs(utf8, fp)
		}
	}
	PyErr_SetRaisedException(ts, exc)
}

// PySys_FormatStdout writes PyUnicode_FromFormat(format, args...) to
// sys.stdout.
func PySys_FormatStdout(ts *ThreadState, format string, args ...any) {
	sys_format(ts, "stdout", sysConfigStdout(ts.interp), format, args)
}

// PySys_FormatStderr writes PyUnicode_FromFormat(format, args...) to
// sys.stderr.
func PySys_FormatStderr(ts *ThreadState, format string, args ...any) {
	sys_format(ts, "stderr", sysConfigStderr(ts.interp), format, args)
}

// _PySys_SetIntMaxStrDigits sets the limit of the digits of int and str
// conversions (sys.set_int_max_str_digits()).
func _PySys_SetIntMaxStrDigits(ts *ThreadState, maxdigits int) int {
	if maxdigits != 0 && maxdigits < _PY_LONG_MAX_STR_DIGITS_THRESHOLD {
		PyErr_Format(ts, PyExc_ValueError, "maxdigits must be >= %d or 0 for unlimited",
			_PY_LONG_MAX_STR_DIGITS_THRESHOLD)
		return -1
	}

	// Set sys.flags.int_max_str_digits
	const pos = SYS_FLAGS_INT_MAX_STR_DIGITS
	if _PySys_SetFlagInt(ts, pos, maxdigits) < 0 {
		return -1
	}

	// Set PyInterpreterState.long_state.max_str_digits
	// and PyInterpreterState.config.int_max_str_digits.
	interp := ts.interp
	interp.intMaxStrDigits = maxdigits
	// orochi: under configMu, against the copy that new_interpreter makes
	// of the configuration (pylifecycle.go).
	interp.configMu.Lock()
	interp.config.IntMaxStrDigits = maxdigits
	interp.configMu.Unlock()
	return 0
}

/* Python/getversion.c, Modules/getbuildinfo.c, Python/getcompiler.c,
   Python/getcopyright.c and Python/getplatform.c */

// Py_GetVersion returns the full version string (sys.version):
// "%.80s (%.80s) %.80s" of PY_VERSION, Py_GetBuildInfo() and
// Py_GetCompiler().
func Py_GetVersion() string {
	return trimTo(PY_VERSION, 80) + " (" + trimTo(Py_GetBuildInfo(), 80) + ") " + trimTo(Py_GetCompiler(), 80)
}

// trimTo returns the first n bytes of s, as the precision of %.Ns does.
func trimTo(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Py_GetBuildInfo describes the build. orochi: CPython gives its git
// branch and revision and the date and time of the build; here it names
// the implementation and the version of orochi's module in the build
// information of the binary (internal/version), as "orochi v0.9.1".
func Py_GetBuildInfo() string {
	return "orochi " + version.String()
}

// Py_GetCompiler names the compiler of the build in brackets. orochi:
// the Go toolchain, where CPython names its C compiler (as
// "[Clang 21.0.0 ]").
func Py_GetCompiler() string {
	return "[Go " + runtime.Version() + "]"
}

// Py_GetCopyright returns the copyright string (sys.copyright).
func Py_GetCopyright() string {
	return "Copyright (c) 2001 Python Software Foundation.\n" +
		"All Rights Reserved.\n" +
		"\n" +
		"Copyright (c) 2000 BeOpen.com.\n" +
		"All Rights Reserved.\n" +
		"\n" +
		"Copyright (c) 1995-2001 Corporation for National Research Initiatives.\n" +
		"All Rights Reserved.\n" +
		"\n" +
		"Copyright (c) 1991-1995 Stichting Mathematisch Centrum, Amsterdam.\n" +
		"All Rights Reserved."
}

// Py_GetPlatform returns sys.platform. orochi: CPython's PLATFORM of the
// build, here from the system Go builds for: "darwin", "linux", "win32",
// "android", "ios", "emscripten", "wasi", and the name of any other
// system as Go has it (CPython adds the major version of some, as
// "freebsd14").
func Py_GetPlatform() string {
	switch runtime.GOOS {
	case "windows":
		return "win32"
	case "js":
		return "emscripten"
	case "wasip1":
		return "wasi"
	}
	return runtime.GOOS
}

/* Objects/floatobject.c: sys.float_info */

// FloatInfoType is the type of sys.float_info.
var FloatInfoType TypeObject

const floatinfo__doc__ = "sys.float_info\n" +
	"\n" +
	"A named tuple holding information about the float type. It contains low level\n" +
	"information about the precision and internal representation. Please study\n" +
	"your system's :file:`float.h` for more information."

var floatinfo_fields = []PyStructSequence_Field{
	{"max", "DBL_MAX -- maximum representable finite float"},
	{"max_exp", "DBL_MAX_EXP -- maximum int e such that radix**(e-1) " +
		"is representable"},
	{"max_10_exp", "DBL_MAX_10_EXP -- maximum int e such that 10**e " +
		"is representable"},
	{"min", "DBL_MIN -- Minimum positive normalized float"},
	{"min_exp", "DBL_MIN_EXP -- minimum int e such that radix**(e-1) " +
		"is a normalized float"},
	{"min_10_exp", "DBL_MIN_10_EXP -- minimum int e such that 10**e is " +
		"a normalized float"},
	{"dig", "DBL_DIG -- maximum number of decimal digits that " +
		"can be faithfully represented in a float"},
	{"mant_dig", "DBL_MANT_DIG -- mantissa digits"},
	{"epsilon", "DBL_EPSILON -- Difference between 1 and the next " +
		"representable float"},
	{"radix", "FLT_RADIX -- radix of exponent"},
	{"rounds", "FLT_ROUNDS -- rounding mode used for arithmetic " +
		"operations"},
}

var floatinfo_desc = PyStructSequence_Desc{
	Name:        "sys.float_info", /* name */
	Doc:         floatinfo__doc__, /* doc */
	Fields:      floatinfo_fields, /* fields */
	NInSequence: 11,
}

// PyFloat_GetInfo returns sys.float_info: the parameters of C's double
// (<float.h>), which is Go's float64.
func PyFloat_GetInfo(ts *ThreadState) Value {
	pos := 0

	floatinfo := PyStructSequence_New(ts, &FloatInfoType)
	if floatinfo.IsNULL() {
		return NULL
	}

	SetFlag := func(flag Value) {
		PyStructSequence_SET_ITEM(floatinfo, pos, flag)
		pos++
	}
	SetIntFlag := func(flag int64) { SetFlag(PyLong_FromLong(flag)) }
	SetDblFlag := func(flag float64) { SetFlag(PyFloat_FromDouble(flag)) }

	SetDblFlag(math.MaxFloat64) // DBL_MAX
	SetIntFlag(1024)            // DBL_MAX_EXP
	SetIntFlag(308)             // DBL_MAX_10_EXP
	SetDblFlag(0x1p-1022)       // DBL_MIN
	SetIntFlag(-1021)           // DBL_MIN_EXP
	SetIntFlag(-307)            // DBL_MIN_10_EXP
	SetIntFlag(15)              // DBL_DIG
	SetIntFlag(53)              // DBL_MANT_DIG
	SetDblFlag(0x1p-52)         // DBL_EPSILON
	SetIntFlag(2)               // FLT_RADIX
	SetIntFlag(1)               // FLT_ROUNDS: to nearest

	return floatinfo
}

/* Objects/longobject.c: sys.int_info */

// Int_InfoType is the type of sys.int_info.
var Int_InfoType TypeObject

const int_info__doc__ = "sys.int_info\n" +
	"\n" +
	"A named tuple that holds information about Python's\n" +
	"internal representation of integers.  The attributes are read only."

var int_info_fields = []PyStructSequence_Field{
	{"bits_per_digit", "size of a digit in bits"},
	{"sizeof_digit", "size in bytes of the C type used to represent a digit"},
	{"default_max_str_digits", "maximum string conversion digits limitation"},
	{"str_digits_check_threshold", "minimum positive value for int_max_str_digits"},
}

var int_info_desc = PyStructSequence_Desc{
	Name:        "sys.int_info",  /* name */
	Doc:         int_info__doc__, /* doc */
	Fields:      int_info_fields, /* fields */
	NInSequence: 4,               /* number of fields */
}

// PyLong_GetInfo returns sys.int_info. orochi: big ints are math/big's
// here, but the digits are CPython's (30 bits in 4 bytes), which the
// algorithms of longobject.go keep (PyLong_SHIFT).
func PyLong_GetInfo(ts *ThreadState) Value {
	field := 0
	int_info := PyStructSequence_New(ts, &Int_InfoType)
	if int_info.IsNULL() {
		return NULL
	}
	PyStructSequence_SET_ITEM(int_info, field, PyLong_FromLong(PyLong_SHIFT))
	field++
	PyStructSequence_SET_ITEM(int_info, field, PyLong_FromLong(4)) // sizeof(digit)
	field++
	/*
	 * The following two fields were added after investigating uses of
	 * sys.int_info in the wild: Exceedingly rarely used. The ONLY use found was
	 * numba using sys.int_info.bits_per_digit as attribute access rather than
	 * sequence unpacking. Cython and sympy also refer to sys.int_info but only
	 * as info for debugging. No concern about adding these in a backport.
	 */
	PyStructSequence_SET_ITEM(int_info, field, PyLong_FromLong(defaultMaxStrDigits))
	field++
	PyStructSequence_SET_ITEM(int_info, field, PyLong_FromLong(_PY_LONG_MAX_STR_DIGITS_THRESHOLD))
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return int_info
}

/* Python/thread.c: sys.thread_info */

const threadinfo__doc__ = "sys.thread_info\n" +
	"\n" +
	"A named tuple holding information about the thread implementation."

var threadinfo_fields = []PyStructSequence_Field{
	{"name", "name of the thread implementation"},
	{"lock", "name of the lock implementation"},
	{"version", "name and version of the thread library"},
}

var threadinfo_desc = PyStructSequence_Desc{
	Name:        "sys.thread_info", /* name */
	Doc:         threadinfo__doc__, /* doc */
	Fields:      threadinfo_fields, /* fields */
	NInSequence: 3,
}

// ThreadInfoType is the type of sys.thread_info.
var ThreadInfoType TypeObject

// PyThread_GetInfo returns sys.thread_info. orochi: the values of
// CPython's builds. Its POSIX threads ("pthread") lock with semaphores
// where the C library has sem_timedwait or sem_clockwait (USE_SEMAPHORES:
// linux), and with a mutex and a condition variable elsewhere (macOS); the
// version is what confstr gives for _CS_GNU_LIBPTHREAD_VERSION, which only
// glibc has: that of glibc 2.39, which orochi's linux modules follow.
// Windows threads are "nt", with no lock name or version.
func PyThread_GetInfo(ts *ThreadState) Value {
	var value Value
	pos := 0

	if _PyStructSequence_InitBuiltin(ts, &ThreadInfoType, &threadinfo_desc) < 0 {
		return NULL
	}

	threadinfo := PyStructSequence_New(ts, &ThreadInfoType)
	if threadinfo.IsNULL() {
		return NULL
	}

	PYTHREAD_NAME := "pthread"
	if runtime.GOOS == "windows" {
		PYTHREAD_NAME = "nt"
	}
	value = PyUnicode_FromString(PYTHREAD_NAME)
	PyStructSequence_SET_ITEM(threadinfo, pos, value)
	pos++

	// 3.15's locks are PyMutex everywhere, whatever the thread library
	// (HAVE_PTHREAD_STUBS is not defined here).
	value = PyUnicode_FromString("pymutex")
	PyStructSequence_SET_ITEM(threadinfo, pos, value)
	pos++

	value = Py_None
	if runtime.GOOS == "linux" { // confstr(_CS_GNU_LIBPTHREAD_VERSION)
		value = PyUnicode_FromString("NPTL 2.39")
	}
	PyStructSequence_SET_ITEM(threadinfo, pos, value)
	return threadinfo
}

func init() {
	_PyStructSequence_RegisterBuiltin(&FlagsType, &flags_desc, Py_TPFLAGS_DISALLOW_INSTANTIATION)
	_PyStructSequence_RegisterBuiltin(&VersionInfoType, &version_info_desc, Py_TPFLAGS_DISALLOW_INSTANTIATION)
	_PyStructSequence_RegisterBuiltin(&Hash_InfoType, &hash_info_desc, 0)
	_PyStructSequence_RegisterBuiltin(&AsyncGenHooksType, &asyncgen_hooks_desc, 0)
	_PyStructSequence_RegisterBuiltin(&FloatInfoType, &floatinfo_desc, 0)
	_PyStructSequence_RegisterBuiltin(&Int_InfoType, &int_info_desc, 0)
	_PyStructSequence_RegisterBuiltin(&ThreadInfoType, &threadinfo_desc, 0)
}

/* Python/stdlib_module_names.h */

// _Py_stdlib_module_names lists the modules of the standard library
// (Auto-generated by Tools/build/generate_stdlib_module_names.py).
var _Py_stdlib_module_names = []string{
	"__future__", "_abc", "_aix_support", "_android_support",
	"_apple_support", "_ast", "_ast_unparse", "_asyncio", "_bisect",
	"_blake2", "_bz2", "_codecs", "_codecs_cn", "_codecs_hk",
	"_codecs_iso2022", "_codecs_jp", "_codecs_kr", "_codecs_tw",
	"_collections", "_collections_abc", "_colorize", "_compat_pickle",
	"_contextvars", "_csv", "_ctypes", "_curses", "_curses_panel",
	"_datetime", "_dbm", "_decimal", "_elementtree", "_frozen_importlib",
	"_frozen_importlib_external", "_functools", "_gdbm", "_hashlib",
	"_heapq", "_hmac", "_imp", "_interpchannels", "_interpqueues",
	"_interpreters", "_io", "_ios_support", "_json", "_locale", "_lsprof",
	"_lzma", "_markupbase", "_math_integer", "_md5", "_multibytecodec",
	"_multiprocessing", "_opcode", "_opcode_metadata", "_operator",
	"_osx_support", "_overlapped", "_pickle", "_posixshmem",
	"_posixsubprocess", "_py_abc", "_py_warnings", "_pydatetime",
	"_pydecimal", "_pyio", "_pylong", "_pyrepl", "_queue", "_random",
	"_remote_debugging", "_scproxy", "_sha1", "_sha2", "_sha3", "_signal",
	"_sitebuiltins", "_socket", "_sqlite3", "_sre", "_ssl", "_stat",
	"_statistics", "_string", "_strptime", "_struct", "_suggestions",
	"_symtable", "_sysconfig", "_thread", "_threading_local", "_tkinter",
	"_tokenize", "_tracemalloc", "_types", "_typing", "_uuid", "_warnings",
	"_weakref", "_weakrefset", "_winapi", "_wmi", "_zoneinfo", "_zstd",
	"abc", "annotationlib", "antigravity", "argparse", "array", "ast",
	"asyncio", "atexit", "base64", "bdb", "binascii", "bisect", "builtins",
	"bz2", "cProfile", "calendar", "cmath", "cmd", "code", "codecs",
	"codeop", "collections", "colorsys", "compileall", "compression",
	"concurrent", "configparser", "contextlib", "contextvars", "copy",
	"copyreg", "csv", "ctypes", "curses", "dataclasses", "datetime", "dbm",
	"decimal", "difflib", "dis", "doctest", "email", "encodings",
	"ensurepip", "enum", "errno", "faulthandler", "fcntl", "filecmp",
	"fileinput", "fnmatch", "fractions", "ftplib", "functools", "gc",
	"genericpath", "getopt", "getpass", "gettext", "glob", "graphlib",
	"grp", "gzip", "hashlib", "heapq", "hmac", "html", "http", "idlelib",
	"imaplib", "importlib", "inspect", "io", "ipaddress", "itertools",
	"json", "keyword", "linecache", "locale", "logging", "lzma", "mailbox",
	"marshal", "math", "mimetypes", "mmap", "modulefinder", "msvcrt",
	"multiprocessing", "netrc", "nt", "ntpath", "nturl2path", "numbers",
	"opcode", "operator", "optparse", "os", "pathlib", "pdb", "pickle",
	"pickletools", "pkgutil", "platform", "plistlib", "poplib", "posix",
	"posixpath", "pprint", "profile", "profiling", "pstats", "pty", "pwd",
	"py_compile", "pyclbr", "pydoc", "pydoc_data", "pyexpat", "queue",
	"quopri", "random", "re", "readline", "reprlib", "resource",
	"rlcompleter", "runpy", "sched", "secrets", "select", "selectors",
	"shelve", "shlex", "shutil", "signal", "site", "smtplib", "socket",
	"socketserver", "sqlite3", "ssl", "stat", "statistics", "string",
	"stringprep", "struct", "subprocess", "symtable", "sys", "sysconfig",
	"syslog", "tabnanny", "tarfile", "tempfile", "termios", "textwrap",
	"this", "threading", "time", "timeit", "tkinter", "token", "tokenize",
	"tomllib", "trace", "traceback", "tracemalloc", "tty", "turtle",
	"turtledemo", "types", "typing", "unicodedata", "unittest", "urllib",
	"uuid", "venv", "warnings", "wave", "weakref", "webbrowser", "winreg",
	"winsound", "wsgiref", "xml", "xmlrpc", "zipapp", "zipfile",
	"zipimport", "zlib", "zoneinfo",
}
