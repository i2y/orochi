// Translates Python/crossinterp.c of CPython 3.15.3 with the declarations
// of Include/internal/pycore_crossinterp.h: the API that isolated
// interpreters use to work with each other. This file has the
// cross-interpreter calls, the cross-interpreter data (with its pickle,
// marshal and script wrappers), the exception snapshots and the error
// codes; crossinterp_session.go has the shared namespaces, the sessions
// that switch a thread to another interpreter and the lifecycle;
// crossinterp_data_lookup.go and crossinterp_exceptions.go have the
// headers that crossinterp.c includes.
//
// orochi: how this differs from CPython:
//   - There is no current thread state: a function that C runs with the
//     current thread state takes it (ts, the thread state of the caller,
//     attached), and so do the new_object and free functions of the data,
//     which run in an interpreter of their own (C's current one there).
//     _Py_CallInInterpreter calls its function at once when interp is the
//     interpreter of ts, else in a pending call of interp, as C does.
//   - Memory: C allocates the data with PyMem_RawMalloc and frees it in
//     the interpreter that made it (_PyXIData_Release). Go's collector
//     frees it here: C's PyMem_RawFree, as the free function of the data
//     that _PyXIData_InitWithSize makes, is xidata_rawfree, which does
//     nothing, but the release still goes to the owning interpreter as in
//     C, where the free functions that do more run (those of a tuple's
//     data, of a queue's or a channel's ID). The "AndRawFree" variants
//     differ from the others only in C's free.
//   - void *data is any, and C's NULL data is nil. C's strings that may be
//     NULL are cstring values.
//   - The excinfo snapshots and failures hold Go strings: C's copies
//     (_copy_string_obj_raw) make the snapshot independent of the
//     interpreter that made it, which Go strings are.

package vm

import "unsafe"

// _Py_GetMainfile returns the __file__ of the __main__ module of the
// interpreter of ts, "" when it has none, or -1 with an exception set.
// orochi: C copies it into the buffer of the caller, of maxlen bytes.
func _Py_GetMainfile(ts *ThreadState, maxlen int) (string, int) {
	// We don't expect subinterpreters to have the __main__ module's
	// __name__ set, but proceed just in case.
	module := _Py_GetMainModule(ts)
	if _Py_CheckMainModule(ts, module) < 0 {
		return "", -1
	}
	return _PyModule_GetFilenameUTF8(ts, module, maxlen)
}

// runpy_run_path returns the globals of runpy.run_path(filename, None,
// modname).
func runpy_run_path(ts *ThreadState, filename, modname string) Value {
	run_path := PyImport_ImportModuleAttrString(ts, "runpy", "run_path")
	if run_path.IsNULL() {
		return NULL
	}
	args := asTuple(PyTuple_Pack(PyUnicode_FromString(filename), Py_None, PyUnicode_FromString(modname)))
	return PyObject_Call(ts, run_path, args, nil)
}

// set_exc_with_cause raises exctype(msg) with the raised exception as its
// cause.
func set_exc_with_cause(ts *ThreadState, exctype *TypeObject, msg string) {
	cause := PyErr_GetRaisedException(ts)
	PyErr_SetString(ts, exctype, msg)
	exc := PyErr_GetRaisedException(ts)
	PyException_SetCause(exc, cause)
	PyErr_SetRaisedException(ts, exc)
}

/****************************/
/* module duplication utils */
/****************************/

type sync_module_result struct {
	module Value
	loaded Value
	failed Value
}

type sync_module struct {
	// filename is NULL when the file is not known. orochi: C's _filename
	// buffer, which filename may point to, is not needed.
	filename cstring
	cached   sync_module_result
}

func sync_module_clear(data *sync_module) {
	data.filename = cstring{}
	data.cached = sync_module_result{}
}

func sync_module_capture_exc(ts *ThreadState, data *sync_module) {
	context := data.cached.failed
	exc := PyErr_GetRaisedException(ts)
	PyErr_SetRaisedException(ts, exc)
	if !context.IsNULL() {
		PyException_SetContext(exc, context)
	}
	data.cached.failed = exc
}

func ensure_isolated_main(ts *ThreadState, main *sync_module) int {
	// Load the module from the original file (or from a cache).

	// First try the local cache.
	if !main.cached.failed.IsNULL() {
		// We'll deal with this in apply_isolated_main().
		return 0
	} else if !main.cached.loaded.IsNULL() {
		return 0
	}

	if main.filename.isNULL() {
		PyErr_SetString(ts, PyExc_NotImplementedError, "")
		return -1
	}

	// It wasn't in the local cache so we'll need to populate it.
	mod := _Py_GetMainModule(ts)
	if _Py_CheckMainModule(ts, mod) < 0 {
		// This is probably unrecoverable, so don't bother caching the error.
		return -1
	}
	var loaded Value

	// Try the per-interpreter cache for the loaded module.
	// XXX Store it in sys.modules?
	interpns := PyInterpreterState_GetDict(ts.interp)
	key := PyUnicode_FromString("CACHED_MODULE_NS___main__")
	if PyDict_GetItemRef(ts, interpns, key, &loaded) < 0 {
		// It's probably unrecoverable, so don't bother caching the error.
		return -1
	} else if loaded.IsNULL() {
		// It wasn't already loaded from file.
		loaded = PyModule_NewObject(ts, _Py_ID.__main__.value())
		if loaded.IsNULL() {
			sync_module_capture_exc(ts, main)
			return -1
		}
		ns := _PyModule_GetDict(loaded).value()

		// We don't want to trigger "if __name__ == '__main__':",
		// so we use a bogus module name.
		loaded_ns := runpy_run_path(ts, main.filename.s, "<fake __main__>")
		if loaded_ns.IsNULL() {
			sync_module_capture_exc(ts, main)
			return -1
		}
		if PyDict_Update(ts, ns, loaded_ns) < 0 {
			sync_module_capture_exc(ts, main)
			return -1
		}

		// Set the per-interpreter cache entry.
		if PyDict_SetItem(ts, interpns, key, loaded) < 0 {
			sync_module_capture_exc(ts, main)
			return -1
		}
	}

	main.cached = sync_module_result{
		module: mod,
		loaded: loaded,
	}
	return 0
}

func apply_isolated_main(ts *ThreadState, main *sync_module) int {
	if !main.cached.failed.IsNULL() {
		// It must have failed previously.
		PyErr_SetRaisedException(ts, main.cached.failed)
		return -1
	}

	if _PyImport_SetModule(ts, _Py_ID.__main__.value(), main.cached.loaded) < 0 {
		sync_module_capture_exc(ts, main)
		return -1
	}
	return 0
}

func restore_main(ts *ThreadState, main *sync_module) {
	exc := PyErr_GetRaisedException(ts)
	res := _PyImport_SetModule(ts, _Py_ID.__main__.value(), main.cached.module)
	if res < 0 {
		PyErr_FormatUnraisable(ts, "Exception ignored while restoring __main__")
	}
	PyErr_SetRaisedException(ts, exc)
}

/***************************/
/* cross-interpreter calls */
/***************************/

// _Py_CallInInterpreter calls fn(arg) in interp: at once when interp is
// the interpreter of ts, the thread state of the caller (nil: none), else
// in a pending call of interp.
func _Py_CallInInterpreter(ts *ThreadState, interp *Interpreter, fn _Py_pending_call_func, arg any) int {
	if ts != nil && interp == ts.interp {
		return fn(ts, arg)
	}
	// XXX Emit a warning if this fails?
	_PyEval_AddPendingCall(interp, fn, arg, 0)
	return 0
}

// _Py_CallInInterpreterAndRawFree is _Py_CallInInterpreter for an arg that
// C then frees. orochi: Go's collector frees it.
func _Py_CallInInterpreterAndRawFree(ts *ThreadState, interp *Interpreter, fn _Py_pending_call_func, arg any) int {
	if ts != nil && interp == ts.interp {
		return fn(ts, arg)
	}
	// XXX Emit a warning if this fails?
	_PyEval_AddPendingCall(interp, fn, arg, _Py_PENDING_RAWFREE)
	return 0
}

/**************************/
/* cross-interpreter data */
/**************************/

// xid_newobjfunc makes the object of the data in the interpreter of ts.
type xid_newobjfunc func(ts *ThreadState, xidata *_PyXIData_t) Value

// xid_freefunc frees the data in the interpreter of ts, the one that made
// it.
type xid_freefunc func(ts *ThreadState, data any)

// _PyXIData_t is the data of an object of one interpreter, from which
// another interpreter makes an object of its own (CPython's struct
// _xidata).
type _PyXIData_t struct {
	// data is the data that the object is made from, which new_object
	// reads in the other interpreter: it is never changed after the data
	// is made, and holds nothing of the owning interpreter but what never
	// changes either (see the top of crossinterp_data_lookup.go).
	data any
	// obj is the object of the data, which the data keeps alive in the
	// owning interpreter (it may be NULL).
	obj Value
	// interpid is the ID of the interpreter that made the data, which
	// releases it (_PyXIData_Release): -1 for none.
	interpid int64
	// new_object makes the object of the data in another interpreter.
	new_object xid_newobjfunc
	// free frees data in the owning interpreter (nil: nothing to free).
	free xid_freefunc
}

// _PyXIData_New returns a new, cleared data.
func _PyXIData_New() *_PyXIData_t {
	return &_PyXIData_t{}
}

// _PyXIData_Free clears xid, in the interpreter of ts, which owns it.
func _PyXIData_Free(ts *ThreadState, xid *_PyXIData_t) {
	_PyXIData_Clear(ts, ts.interp, xid)
}

/* defining cross-interpreter data */

func _xidata_init(xidata *_PyXIData_t) {
	// If the value is being reused
	// then _xidata_clear() should have been called already.
	*xidata = _PyXIData_t{}
	xidata.interpid = -1 // _PyXIData_INTERPID(xidata)
}

func _xidata_clear(ts *ThreadState, xidata *_PyXIData_t) {
	// _PyXIData_t only has two members that need to be
	// cleaned up, if set: "xidata" must be freed and "obj" must be decref'ed.
	// In both cases the original (owning) interpreter must be used,
	// which is the caller's responsibility to ensure.
	if xidata.data != nil {
		if xidata.free != nil {
			xidata.free(ts, xidata.data)
		}
		xidata.data = nil
	}
	xidata.obj = NULL // Py_CLEAR(xidata->obj)
}

// _PyXIData_Init initializes xidata with the data shared and the object
// obj of interp (nil: none), from which new_object makes an object.
func _PyXIData_Init(xidata *_PyXIData_t, interp *Interpreter, shared any, obj Value,
	new_object xid_newobjfunc) {
	_xidata_init(xidata)
	xidata.data = shared
	if !obj.IsNULL() {
		// released in _PyXIData_Clear()
		xidata.obj = obj
	}
	// Ideally every object would know its owning interpreter.
	// Until then, we have to rely on the caller to identify it
	// (but we don't need it in all cases).
	if interp != nil {
		xidata.interpid = interp.id // PyInterpreterState_GetID(interp)
	} else {
		xidata.interpid = -1
	}
	xidata.new_object = new_object
}

// xidata_rawfree is C's PyMem_RawFree as the free function of the data
// that _PyXIData_InitWithSize allocates: Go's collector frees it.
func xidata_rawfree(ts *ThreadState, data any) {}

// _PyXIData_InitWithSize is _PyXIData_Init for data that C allocates with
// PyMem_RawCalloc, of size bytes, and frees with PyMem_RawFree. orochi:
// the caller passes the Go value of the data for C's size.
func _PyXIData_InitWithSize(xidata *_PyXIData_t, interp *Interpreter, data any, obj Value,
	new_object xid_newobjfunc) int {
	// For now we always free the shared data in the same interpreter
	// where it was allocated, so the interpreter is required.
	_PyXIData_Init(xidata, interp, nil, obj, new_object)
	xidata.data = data
	xidata.free = xidata_rawfree
	return 0
}

// _PyXIData_Clear frees the data of xidata and drops its object; it must
// run in interp, the interpreter that owns the data (nil: any), of which
// ts is a thread state.
func _PyXIData_Clear(ts *ThreadState, interp *Interpreter, xidata *_PyXIData_t) {
	// This must be called in the owning interpreter.
	_xidata_clear(ts, xidata)
}

/* getting cross-interpreter data */

func _set_xid_lookup_failure(ts *ThreadState, obj Value, msg cstring, cause Value) {
	// orochi: a nested tuple comes here once for each level, with a repr that
	// takes time for all levels below, so the bounds of the Run are checked.
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return
	}
	if !msg.isNULL() {
		set_notshareableerror(ts, cause, false, msg.s)
	} else if obj.IsNULL() {
		set_notshareableerror(ts, cause, false, "object does not support cross-interpreter data")
	} else {
		format_notshareableerror(ts, cause, false, "%R does not support cross-interpreter data", obj)
	}
}

// _PyObject_CheckXIData raises NotShareableError, and returns -1, unless
// the type of obj is registered for cross-interpreter data.
func _PyObject_CheckXIData(ts *ThreadState, obj Value) int {
	var ctx dlcontext_t
	if get_lookup_context(ts, &ctx) < 0 {
		return -1
	}
	getdata := lookup_getdata(&ctx, obj)
	if getdata.basic == nil && getdata.fallback == nil {
		if PyErr_Occurred(ts) == nil {
			_set_xid_lookup_failure(ts, obj, cstring{}, NULL)
		}
		return -1
	}
	return 0
}

func _check_xidata(ts *ThreadState, xidata *_PyXIData_t) int {
	// xidata->data can be anything, including NULL, so we don't check it.

	// xidata->obj may be NULL, so we don't check it.

	if xidata.interpid < 0 {
		PyErr_SetString(ts, PyExc_SystemError, "missing interp")
		return -1
	}

	if xidata.new_object == nil {
		PyErr_SetString(ts, PyExc_SystemError, "missing new_object func")
		return -1
	}

	// xidata->free may be NULL, so we don't check it.

	return 0
}

func _get_xidata(ts *ThreadState, obj Value, fallback xidata_fallback_t, xidata *_PyXIData_t) int {
	interp := ts.interp

	// orochi: a tuple of tuples that share their items has far more items
	// than objects, and no Python code runs between them, so the bounds of
	// the Run are checked for each. CPython checks nothing here.
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return -1
	}

	if xidata.data != nil || !xidata.obj.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError, "xidata not cleared")
		return -1
	}

	// Call the "getdata" func for the object.
	var ctx dlcontext_t
	if get_lookup_context(ts, &ctx) < 0 {
		return -1
	}
	getdata := lookup_getdata(&ctx, obj)
	if getdata.basic == nil && getdata.fallback == nil {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		// Fall back to obj
		if PyErr_Occurred(ts) == nil {
			_set_xid_lookup_failure(ts, obj, cstring{}, NULL)
		}
		return -1
	}
	var res int
	if getdata.basic != nil {
		res = getdata.basic(ts, obj, xidata)
	} else {
		res = getdata.fallback(ts, obj, fallback, xidata)
	}
	if res != 0 {
		cause := PyErr_GetRaisedException(ts)
		// orochi: a RecursionError or a MemoryError from the getdata func
		// is a resource limit, not a sign that obj has no cross-interpreter
		// form, so keep it raised rather than wrapping it as a lookup
		// failure. The full-fallback path re-raises such an error instead of
		// trying to pickle obj (see _PyObject_GetXIData); wrapping it would
		// hide it there and make a deeply nested container pickle at every
		// level of the recursion as it unwinds, an uninterruptible O(n^2)
		// loop that holds the GIL and hangs the process.
		if PyErr_GivenExceptionMatches(ts, cause, typeValue(PyExc_RecursionError)) ||
			PyErr_GivenExceptionMatches(ts, cause, typeValue(PyExc_MemoryError)) {
			PyErr_SetRaisedException(ts, cause)
			return -1
		}
		_set_xid_lookup_failure(ts, obj, cstring{}, cause)
		return -1
	}

	// Fill in the blanks and validate the result.
	xidata.interpid = interp.id // PyInterpreterState_GetID(interp)
	if _check_xidata(ts, xidata) != 0 {
		_PyXIData_Release(ts, xidata)
		return -1
	}

	return 0
}

// _PyObject_GetXIDataNoFallback makes the cross-interpreter data of obj
// from the registry only.
func _PyObject_GetXIDataNoFallback(ts *ThreadState, obj Value, xidata *_PyXIData_t) int {
	return _get_xidata(ts, obj, _PyXIDATA_XIDATA_ONLY, xidata)
}

// _PyObject_GetXIData makes the cross-interpreter data of obj, from the
// registry, and with _PyXIDATA_FULL_FALLBACK from a stateless function or
// a pickle when the registry has nothing.
func _PyObject_GetXIData(ts *ThreadState, obj Value, fallback xidata_fallback_t, xidata *_PyXIData_t) int {
	switch fallback {
	case _PyXIDATA_XIDATA_ONLY:
		return _get_xidata(ts, obj, fallback, xidata)
	case _PyXIDATA_FULL_FALLBACK:
		if _get_xidata(ts, obj, fallback, xidata) == 0 {
			return 0
		}
		exc := PyErr_GetRaisedException(ts)
		// orochi: a RecursionError or a MemoryError means the object is too
		// deeply nested or too large to convert, not that its type has no
		// cross-interpreter form, so the function and pickle fallbacks would
		// only fail the same way. They must be skipped: the structured
		// conversion of a nested container (a tuple) fails at every level as
		// the recursion unwinds, so each level would retry the pickle on its
		// own sub-object, which is O(n^2) attempts for a container nested n
		// deep, each holding the GIL with no interruption, and hangs the
		// whole process. Re-raise at once. CPython compares the machine
		// stack pointer rather than a count (_Py_EnterRecursiveCallTstate),
		// so it reaches a shallow object's fallback but not this one.
		if PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_RecursionError)) ||
			PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_MemoryError)) {
			PyErr_SetRaisedException(ts, exc)
			return -1
		}
		// orochi: each level of a nested tuple that cannot be pickled tries
		// a pickle of all levels below; none is tried after the end of the
		// Run.
		if _PyIter_CheckBounds(ts, 1) != 0 {
			return -1
		}
		if PyFunction_Check(obj) {
			if _PyFunction_GetXIData(ts, obj, xidata) == 0 {
				return 0
			}
			PyErr_Clear(ts)
		}
		// We could try _PyMarshal_GetXIData() but we won't for now.
		if _PyPickle_GetXIData(ts, obj, xidata) == 0 {
			return 0
		}
		// Raise the original exception.
		PyErr_SetRaisedException(ts, exc)
		return -1
	default:
		PyErr_SetString(ts, PyExc_SystemError, "unsupported xidata fallback option")
		return -1
	}
}

// xidata_fallback_t says what _PyObject_GetXIData falls back to.
type xidata_fallback_t int

const (
	_PyXIDATA_XIDATA_ONLY   xidata_fallback_t = 0
	_PyXIDATA_FULL_FALLBACK xidata_fallback_t = 1
)

// xidatafunc makes the cross-interpreter data of obj.
type xidatafunc func(ts *ThreadState, obj Value, xidata *_PyXIData_t) int

// xidatafbfunc makes the cross-interpreter data of obj, falling back as
// fallback says for what it holds.
type xidatafbfunc func(ts *ThreadState, obj Value, fallback xidata_fallback_t, xidata *_PyXIData_t) int

// _PyXIData_getdata_t holds the function that makes the cross-interpreter
// data of the objects of a type: basic or fallback.
type _PyXIData_getdata_t struct {
	basic    xidatafunc
	fallback xidatafbfunc
}

/* pickle C-API */

type _pickle_context struct {
	tstate *ThreadState
}

/* Per-interpreter cache for pickle.dumps and pickle.loads.
 *
 * Each interpreter has its own cache in _PyXI_state_t.pickle, preserving
 * interpreter isolation.  The cache is populated lazily on first use and
 * cleared during interpreter finalization in _Py_xi_state_fini().
 *
 * Note: the cached references are captured at first use and not invalidated
 * on module reload.  This matches the caching pattern used elsewhere in
 * CPython (e.g. arraymodule.c, _decimal.c). */

func _get_pickle_dumps(ts *ThreadState) Value {
	state := _PyXI_GET_STATE(ts.interp)
	dumps := state.pickle.dumps
	if !dumps.IsNULL() {
		return dumps
	}
	dumps = PyImport_ImportModuleAttrString(ts, "pickle", "dumps")
	if dumps.IsNULL() {
		return NULL
	}
	state.pickle.dumps = dumps
	return dumps
}

func _get_pickle_loads(ts *ThreadState) Value {
	state := _PyXI_GET_STATE(ts.interp)
	loads := state.pickle.loads
	if !loads.IsNULL() {
		return loads
	}
	loads = PyImport_ImportModuleAttrString(ts, "pickle", "loads")
	if loads.IsNULL() {
		return NULL
	}
	state.pickle.loads = loads
	return loads
}

func _PyPickle_Dumps(ctx *_pickle_context, obj Value) Value {
	ts := ctx.tstate
	dumps := _get_pickle_dumps(ts)
	if dumps.IsNULL() {
		return NULL
	}
	return PyObject_CallOneArg(ts, dumps, obj)
}

type _unpickle_context struct {
	tstate *ThreadState
	// We only special-case the __main__ module,
	// since other modules behave consistently.
	main sync_module
}

func _unpickle_context_clear(ctx *_unpickle_context) {
	sync_module_clear(&ctx.main)
}

func check_missing___main___attr(ts *ThreadState, exc Value) bool {
	if !PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_AttributeError)) {
		return false
	}

	// Get the error message.
	args := PyException_GetArgs(exc)
	if args.IsNULL() || Is(args, Py_None) || PyObject_Size(ts, args) < 1 {
		return false
	}
	msgobj := args
	if !PyUnicode_Check(msgobj) {
		msgobj = PySequence_GetItem(ts, args, 0)
		if msgobj.IsNULL() {
			PyErr_Clear(ts)
			return false
		}
	}
	if !PyUnicode_Check(msgobj) {
		// orochi: C's PyUnicode_AsUTF8 raises TypeError and returns NULL,
		// which strncmp would then read; such a message is no missing
		// attribute's.
		return false
	}
	err := PyUnicode_AsUTF8(asStr(msgobj))

	// Check if it's a missing __main__ attr.
	const prefix = "module '__main__' has no attribute '"
	return len(err) >= len(prefix) && err[:len(prefix)] == prefix
}

func _PyPickle_Loads(ctx *_unpickle_context, pickled Value) Value {
	ts := ctx.tstate

	var exc Value
	loads := _get_pickle_loads(ts)
	if loads.IsNULL() {
		return NULL
	}

	// Make an initial attempt to unpickle.
	obj := PyObject_CallOneArg(ts, loads, pickled)
	if !obj.IsNULL() {
		goto finally
	}
	if ctx == nil {
		goto finally
	}
	exc = PyErr_GetRaisedException(ts)
	if !check_missing___main___attr(ts, exc) {
		goto finally
	}

	// Temporarily swap in a fake __main__ loaded from the original
	// file and cached.  Note that functions will use the cached ns
	// for __globals__, // not the actual module.
	if ensure_isolated_main(ts, &ctx.main) < 0 {
		goto finally
	}
	if apply_isolated_main(ts, &ctx.main) < 0 {
		goto finally
	}

	// Try to unpickle once more.
	obj = PyObject_CallOneArg(ts, loads, pickled)
	restore_main(ts, &ctx.main)
	if obj.IsNULL() {
		goto finally
	}
	exc = NULL

finally:
	if !exc.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			sync_module_capture_exc(ts, &ctx.main)
		}
		// We restore the original exception.
		// It might make sense to chain it (__context__).
		PyErr_SetRaisedException(ts, exc)
	}
	return obj
}

/* pickle wrapper */

type _pickle_xid_context struct {
	// __main__.__file__
	mainfile struct {
		utf8 cstring
	}
}

func _set_pickle_xid_context(ts *ThreadState, ctx *_pickle_xid_context) int {
	// Set mainfile if possible.
	mainfile, len := _Py_GetMainfile(ts, MAXPATHLEN)
	if len < 0 {
		// For now we ignore any exceptions.
		PyErr_Clear(ts)
	} else if len > 0 {
		ctx.mainfile.utf8 = cstr(mainfile)
	}

	return 0
}

type _shared_pickle_data struct {
	pickled _PyBytes_data_t // Must be first if we use _PyBytes_FromXIData().
	ctx     _pickle_xid_context
}

func (d *_shared_pickle_data) bytesData() *_PyBytes_data_t { return &d.pickled }

// _PyPickle_LoadFromXIData is the new_object function of the data of a
// pickle: the unpickled object.
func _PyPickle_LoadFromXIData(ts *ThreadState, xidata *_PyXIData_t) Value {
	shared := xidata.data.(*_shared_pickle_data)
	// We avoid copying the pickled data by wrapping it in a memoryview.
	// The alternative is to get a bytes object using _PyBytes_FromXIData().
	// orochi: the view is read-only, of the Go string of the bytes.
	pickled := PyMemoryView_FromMemory(ts, unsafeStringBytes(shared.pickled.bytes), PyBUF_READ)
	if pickled.IsNULL() {
		return NULL
	}

	// Unpickle the object.
	ctx := _unpickle_context{
		tstate: ts,
		main: sync_module{
			filename: shared.ctx.mainfile.utf8,
		},
	}
	obj := _PyPickle_Loads(&ctx, pickled)
	_unpickle_context_clear(&ctx)
	if obj.IsNULL() {
		cause := PyErr_GetRaisedException(ts)
		_set_xid_lookup_failure(ts, NULL, cstr("object could not be unpickled"), cause)
	}
	return obj
}

// unsafeStringBytes returns the bytes of s, which must not be written.
func unsafeStringBytes(s string) []byte {
	if len(s) == 0 {
		return []byte{}
	}
	return unsafe.Slice(unsafe.StringData(s), len(s))
}

// _PyPickle_GetXIData makes the cross-interpreter data of obj from its
// pickle.
func _PyPickle_GetXIData(ts *ThreadState, obj Value, xidata *_PyXIData_t) int {
	// Pickle the object.
	ctx := _pickle_context{
		tstate: ts,
	}
	bytes := _PyPickle_Dumps(&ctx, obj)
	if bytes.IsNULL() {
		cause := PyErr_GetRaisedException(ts)
		_set_xid_lookup_failure(ts, NULL, cstr("object could not be pickled"), cause)
		return -1
	}

	// If we had an "unwrapper" mechnanism, we could call
	// _PyObject_GetXIData() on the bytes object directly and add
	// a simple unwrapper to call pickle.loads() on the bytes.
	shared := &_shared_pickle_data{}
	if _PyBytes_GetXIDataWrapped(ts, bytes, shared, _PyPickle_LoadFromXIData, xidata) == nil {
		return -1
	}

	// If it mattered, we could skip getting __main__.__file__
	// when "__main__" doesn't show up in the pickle bytes.
	if _set_pickle_xid_context(ts, &shared.ctx) < 0 {
		_xidata_clear(ts, xidata)
		return -1
	}

	return 0
}

/* marshal wrapper */

// _PyMarshal_ReadObjectFromXIData is the new_object function of the data
// of a marshalled object.
func _PyMarshal_ReadObjectFromXIData(ts *ThreadState, xidata *_PyXIData_t) Value {
	shared := xidata.data.(bytesDataHolder).bytesData()
	obj := PyMarshal_ReadObjectFromString(ts, shared.bytes)
	if obj.IsNULL() {
		cause := PyErr_GetRaisedException(ts)
		_set_xid_lookup_failure(ts, NULL, cstr("object could not be unmarshalled"), cause)
		return NULL
	}
	return obj
}

// _PyMarshal_GetXIData makes the cross-interpreter data of obj from its
// marshal data.
func _PyMarshal_GetXIData(ts *ThreadState, obj Value, xidata *_PyXIData_t) int {
	bytes := PyMarshal_WriteObjectToString(ts, obj, Py_MARSHAL_VERSION)
	if bytes.IsNULL() {
		cause := PyErr_GetRaisedException(ts)
		_set_xid_lookup_failure(ts, NULL, cstr("object could not be marshalled"), cause)
		return -1
	}
	shared := _PyBytes_GetXIDataWrapped(ts, bytes, &_PyBytes_data_t{}, _PyMarshal_ReadObjectFromXIData, xidata)
	if shared == nil {
		return -1
	}
	return 0
}

/* script wrapper */

func verify_script(ts *ThreadState, co *PyCodeObject, checked, pure bool) int {
	// Make sure it isn't a closure and (optionally) doesn't use globals.
	var builtins Value
	if pure {
		builtins = _PyEval_GetBuiltins(ts)
	}
	if checked {
		// C asserts that it is stateless.
	} else if pure && !PyAnyDict_Check(builtins) {
		// orochi: C reads any object as a dict here, which reads foreign
		// memory; the error is that of _PyFunction_VerifyStateless.
		PyErr_Format(ts, PyExc_TypeError, "unsupported builtins %R", builtins)
		return -1
	} else if _PyCode_VerifyStateless(ts, co, NULL, NULL, builtins) < 0 {
		return -1
	}
	// Make sure it doesn't have args.
	if co.coArgcount > 0 ||
		co.coPosonlyargcount > 0 ||
		co.coKwonlyargcount > 0 ||
		co.coFlags&(CO_VARARGS|CO_VARKEYWORDS) != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"code with args not supported")
		return -1
	}
	// Make sure it doesn't return anything.
	if !_PyCode_ReturnsOnlyNone(co) {
		PyErr_SetString(ts, PyExc_ValueError,
			"code that returns a value is not a script")
		return -1
	}
	return 0
}

func get_script_xidata(ts *ThreadState, obj Value, pure bool, xidata *_PyXIData_t) int {
	// Get the corresponding code object.
	var code Value
	checked := false
	if PyCode_Check(obj) {
		code = obj
	} else if PyFunction_Check(obj) {
		code = PyFunction_GET_CODE(obj)
		if pure {
			if _PyFunction_VerifyStateless(ts, obj) < 0 {
				goto error
			}
			checked = true
		}
	} else {
		filename := "<script>"
		optimize := 0
		cf := _PyCompilerFlags_INIT()
		cf.CfFlags = PyCF_SOURCE_IS_UTF8
		var ref Value
		script, ok := _Py_SourceAsString(ts, obj, "???", "???", &cf, &ref)
		if !ok {
			if !_PyObject_SupportedAsScript(obj) {
				// We discard the raised exception.
				PyErr_Format(ts, PyExc_TypeError,
					"unsupported script %R", obj)
			}
			goto error
		}
		code = Py_CompileStringExFlags(ts, script, filename, Py_file_input, &cf, optimize)
		if code.IsNULL() {
			goto error
		}
		// Compiled text can't have args or any return statements,
		// nor be a closure.  It can use globals though.
		if !pure {
			// We don't need to check for globals either.
			checked = true
		}
	}

	// Make sure it's actually a script.
	if verify_script(ts, asCode(code), checked, pure) < 0 {
		goto error
	}

	// Convert the code object.
	if _PyCode_GetXIData(ts, code, xidata) < 0 {
		return -1
	}
	return 0

error:
	cause := PyErr_GetRaisedException(ts)
	_set_xid_lookup_failure(ts, NULL, cstr("object not a valid script"), cause)
	return -1
}

// _PyCode_GetScriptXIData makes the cross-interpreter data of the script
// obj: a code object, a function or source text, with no arguments and
// no return value.
func _PyCode_GetScriptXIData(ts *ThreadState, obj Value, xidata *_PyXIData_t) int {
	return get_script_xidata(ts, obj, false, xidata)
}

// _PyCode_GetPureScriptXIData is _PyCode_GetScriptXIData for a script that
// must use no globals but builtins.
func _PyCode_GetPureScriptXIData(ts *ThreadState, obj Value, xidata *_PyXIData_t) int {
	return get_script_xidata(ts, obj, true, xidata)
}

/* using cross-interpreter data */

// _PyXIData_NewObject makes the object of xidata in the interpreter of ts.
func _PyXIData_NewObject(ts *ThreadState, xidata *_PyXIData_t) Value {
	return xidata.new_object(ts, xidata)
}

func _call_clear_xidata(ts *ThreadState, data any) int {
	_xidata_clear(ts, data.(*_PyXIData_t))
	return 0
}

func _xidata_release(ts *ThreadState, xidata *_PyXIData_t, rawfree bool) int {
	if (xidata.data == nil || xidata.free == nil) && xidata.obj.IsNULL() {
		// Nothing to release!
		if !rawfree {
			xidata.data = nil
		}
		return 0
	}

	// Switch to the original interpreter.
	interp := _PyInterpreterState_LookUpID(ts, xidata.interpid)
	if interp == nil {
		// The interpreter was already destroyed.
		// This function shouldn't have been called.
		// XXX Someone leaked some memory...
		return -1
	}

	// "Release" the data and/or the object.
	if rawfree {
		return _Py_CallInInterpreterAndRawFree(ts, interp, _call_clear_xidata, xidata)
	}
	return _Py_CallInInterpreter(ts, interp, _call_clear_xidata, xidata)
}

// _PyXIData_Release releases xidata in the interpreter that owns it (see
// _Py_CallInInterpreter); it returns -1 with an exception set when that
// interpreter is gone.
func _PyXIData_Release(ts *ThreadState, xidata *_PyXIData_t) int {
	return _xidata_release(ts, xidata, false)
}

// _PyXIData_ReleaseAndRawFree is _PyXIData_Release for an xidata that C
// then frees. orochi: Go's collector frees it.
func _PyXIData_ReleaseAndRawFree(ts *ThreadState, xidata *_PyXIData_t) int {
	return _xidata_release(ts, xidata, true)
}

/*************************/
/* convenience utilities */
/*************************/

// _copy_string_obj_raw returns the UTF-8 of the str strobj, or NULL with
// an exception set. orochi: C copies it to raw memory; a Go string is
// the interpreter's no more than C's copy is.
func _copy_string_obj_raw(ts *ThreadState, strobj Value) cstring {
	if !PyUnicode_Check(strobj) {
		PyErr_BadArgument(ts)
		return cstring{}
	}
	str, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(strobj))
	if !ok {
		return cstring{}
	}

	for i := 0; i < len(str); i++ {
		if str[i] == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "found embedded NULL character")
			return cstring{}
		}
	}

	return cstr(str)
}

func _convert_exc_to_TracebackException(ts *ThreadState, exc Value, p_tbexc *Value) int {
	// This is inspired by _PyErr_Display().
	tbexc_type := PyImport_ImportModuleAttrString(ts, "traceback", "TracebackException")
	if tbexc_type.IsNULL() {
		return -1
	}
	create := PyObject_GetAttrString(ts, tbexc_type, "from_exception")
	if create.IsNULL() {
		return -1
	}

	args := asTuple(PyTuple_Pack(exc))

	kwargs := PyDict_New()
	if PyDict_SetItemString(ts, kwargs, "save_exc_type", Py_False) < 0 {
		return -1
	}
	if PyDict_SetItemString(ts, kwargs, "lookup_lines", Py_False) < 0 {
		return -1
	}

	tbexc := PyObject_Call(ts, create, args, asDict(kwargs))
	if tbexc.IsNULL() {
		return -1
	}

	*p_tbexc = tbexc
	return 0
}

func _format_TracebackException(ts *ThreadState, tbexc Value) cstring {
	lines := PyObject_CallMethodNoArgs(ts, tbexc, PyUnicode_FromString("format"))
	if lines.IsNULL() {
		return cstring{}
	}
	formatted_obj := PyUnicode_Join(ts, unicode_empty.value(), lines) // &_Py_STR(empty)
	if formatted_obj.IsNULL() {
		return cstring{}
	}

	formatted := _copy_string_obj_raw(ts, formatted_obj)
	if formatted.isNULL() || len(formatted.s) == 0 {
		return formatted
	}
	// Remove a trailing newline if needed.
	if formatted.s[len(formatted.s)-1] == '\n' {
		formatted.s = formatted.s[:len(formatted.s)-1]
	}
	return formatted
}

func _release_xid_data(ts *ThreadState, xidata *_PyXIData_t, rawfree bool) int {
	exc := PyErr_GetRaisedException(ts)
	var res int
	if rawfree {
		res = _PyXIData_ReleaseAndRawFree(ts, xidata)
	} else {
		res = _PyXIData_Release(ts, xidata)
	}
	if res < 0 {
		/* The owning interpreter is already destroyed. */
		_PyXIData_Clear(ts, nil, xidata)
		// XXX Emit a warning?
		PyErr_Clear(ts)
	}
	PyErr_SetRaisedException(ts, exc)
	return res
}

/***********************/
/* exception snapshots */
/***********************/

// _excinfo_type is the snapshot of the type of an exception.
type _excinfo_type struct {
	builtin  *TypeObject
	name     cstring
	qualname cstring
	module   cstring
}

// _PyXI_excinfo is the snapshot of an exception, which another interpreter
// reads (CPython's struct _excinfo).
type _PyXI_excinfo struct {
	typ        _excinfo_type // C's type
	msg        cstring
	errdisplay cstring
}

func _excinfo_init_type_from_exception(ts *ThreadState, info *_excinfo_type, exc Value) int {
	/* Note that this copies directly rather than into an intermediate
	   struct and does not clear on error.  If we need that then we
	   should have a separate function to wrap this one
	   and do all that there. */
	t := Py_TYPE(exc)
	if t.TpFlags&_Py_TPFLAGS_STATIC_BUILTIN != 0 {
		info.builtin = t
	} else {
		// Only builtin types are preserved.
		info.builtin = nil
	}

	// __name__
	strobj := PyType_GetName(ts, t)
	if strobj.IsNULL() {
		return -1
	}
	info.name = _copy_string_obj_raw(ts, strobj)
	if info.name.isNULL() {
		return -1
	}

	// __qualname__
	strobj = PyType_GetQualName(ts, t)
	if strobj.IsNULL() {
		return -1
	}
	info.qualname = _copy_string_obj_raw(ts, strobj)
	if info.qualname.isNULL() {
		return -1
	}

	// __module__
	strobj = PyType_GetModuleName(ts, t)
	if strobj.IsNULL() {
		return -1
	}
	info.module = _copy_string_obj_raw(ts, strobj)
	if info.module.isNULL() {
		return -1
	}

	return 0
}

func _excinfo_init_type_from_object(ts *ThreadState, info *_excinfo_type, exctype Value) int {
	// __name__
	strobj := PyObject_GetAttrString(ts, exctype, "__name__")
	if strobj.IsNULL() {
		return -1
	}
	info.name = _copy_string_obj_raw(ts, strobj)
	if info.name.isNULL() {
		return -1
	}

	// __qualname__
	strobj = PyObject_GetAttrString(ts, exctype, "__qualname__")
	if strobj.IsNULL() {
		return -1
	}
	info.qualname = _copy_string_obj_raw(ts, strobj)
	if info.qualname.isNULL() {
		return -1
	}

	// __module__
	strobj = PyObject_GetAttrString(ts, exctype, "__module__")
	if strobj.IsNULL() {
		return -1
	}
	info.module = _copy_string_obj_raw(ts, strobj)
	if info.module.isNULL() {
		return -1
	}

	return 0
}

func _excinfo_clear_type(info *_excinfo_type) {
	*info = _excinfo_type{}
}

func _excinfo_normalize_type(info *_excinfo_type) (p_module, p_qualname cstring) {
	if info.name.isNULL() {
		// This is inspired by TracebackException.format_exception_only().
		return cstring{}, cstring{}
	}

	module := info.module
	qualname := info.qualname
	if qualname.isNULL() {
		qualname = info.name
	}
	if module.s == "builtins" {
		module = cstring{}
	} else if module.s == "__main__" {
		module = cstring{}
	}
	return module, qualname
}

func excinfo_is_set(info *_PyXI_excinfo) bool {
	return !info.typ.name.isNULL() || !info.msg.isNULL()
}

func _PyXI_excinfo_clear(info *_PyXI_excinfo) {
	*info = _PyXI_excinfo{}
}

// _PyXI_excinfo_format returns the "module.qualname: msg" of info.
func _PyXI_excinfo_format(ts *ThreadState, info *_PyXI_excinfo) Value {
	module, qualname := _excinfo_normalize_type(&info.typ)
	if !qualname.isNULL() {
		if !module.isNULL() {
			if !info.msg.isNULL() {
				return PyUnicode_FromFormat(ts, "%s.%s: %s", module.s, qualname.s, info.msg.s)
			}
			return PyUnicode_FromFormat(ts, "%s.%s", module.s, qualname.s)
		}
		if !info.msg.isNULL() {
			return PyUnicode_FromFormat(ts, "%s: %s", qualname.s, info.msg.s)
		}
		return PyUnicode_FromString(qualname.s)
	} else if !info.msg.isNULL() {
		return PyUnicode_FromString(info.msg.s)
	}
	return Py_None
}

func _PyXI_excinfo_InitFromException(ts *ThreadState, info *_PyXI_excinfo, exc Value) cstring {
	if PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_MemoryError)) {
		_PyXI_excinfo_clear(info)
		return cstring{}
	}
	var failure cstring
	var msgobj, tbexc Value

	if _excinfo_init_type_from_exception(ts, &info.typ, exc) < 0 {
		failure = cstr("error while initializing exception type snapshot")
		goto error
	}

	// Extract the exception message.
	msgobj = PyObject_Str(ts, exc)
	if msgobj.IsNULL() {
		failure = cstr("error while formatting exception")
		goto error
	}
	info.msg = _copy_string_obj_raw(ts, msgobj)
	if info.msg.isNULL() {
		failure = cstr("error while copying exception message")
		goto error
	}

	// Pickle a traceback.TracebackException.
	if _convert_exc_to_TracebackException(ts, exc, &tbexc) < 0 {
		PyErr_Clear(ts)
	} else {
		info.errdisplay = _format_TracebackException(ts, tbexc)
		if info.errdisplay.isNULL() {
			PyErr_Clear(ts)
		}
	}

	return cstring{}

error:
	_PyXI_excinfo_clear(info)
	return failure
}

func _PyXI_excinfo_InitFromObject(ts *ThreadState, info *_PyXI_excinfo, obj Value) cstring {
	var failure cstring
	var exctype, msgobj, errdisplay Value

	exctype = PyObject_GetAttrString(ts, obj, "type")
	if exctype.IsNULL() {
		failure = cstr("exception snapshot missing 'type' attribute")
		goto error
	}
	if _excinfo_init_type_from_object(ts, &info.typ, exctype) < 0 {
		failure = cstr("error while initializing exception type snapshot")
		goto error
	}

	// Extract the exception message.
	msgobj = PyObject_GetAttrString(ts, obj, "msg")
	if msgobj.IsNULL() {
		failure = cstr("exception snapshot missing 'msg' attribute")
		goto error
	}
	info.msg = _copy_string_obj_raw(ts, msgobj)
	if info.msg.isNULL() {
		failure = cstr("error while copying exception message")
		goto error
	}

	// Pickle a traceback.TracebackException.
	errdisplay = PyObject_GetAttrString(ts, obj, "errdisplay")
	if errdisplay.IsNULL() {
		failure = cstr("exception snapshot missing 'errdisplay' attribute")
		goto error
	}
	info.errdisplay = _copy_string_obj_raw(ts, errdisplay)
	if info.errdisplay.isNULL() {
		failure = cstr("error while copying exception error display")
		goto error
	}

	return cstring{}

error:
	_PyXI_excinfo_clear(info)
	return failure
}

func _PyXI_excinfo_Apply(ts *ThreadState, info *_PyXI_excinfo, exctype *TypeObject) {
	var tbexc Value
	if !info.errdisplay.isNULL() {
		tbexc = PyUnicode_FromString(info.errdisplay.s)
		PyErr_SetObject(ts, exctype, tbexc)
		return
	}

	formatted := _PyXI_excinfo_format(ts, info)
	PyErr_SetObject(ts, exctype, formatted)
}

func _PyXI_excinfo_TypeAsObject(ts *ThreadState, info *_PyXI_excinfo) Value {
	ns := _PyNamespace_New(ts, NULL)
	if ns.IsNULL() {
		return NULL
	}
	empty := true

	if !info.typ.name.isNULL() {
		if PyObject_SetAttrString(ts, ns, "__name__", PyUnicode_FromString(info.typ.name.s)) < 0 {
			return NULL
		}
		empty = false
	}

	if !info.typ.qualname.isNULL() {
		if PyObject_SetAttrString(ts, ns, "__qualname__", PyUnicode_FromString(info.typ.qualname.s)) < 0 {
			return NULL
		}
		empty = false
	}

	if !info.typ.module.isNULL() {
		if PyObject_SetAttrString(ts, ns, "__module__", PyUnicode_FromString(info.typ.module.s)) < 0 {
			return NULL
		}
		empty = false
	}

	if empty {
		ns = NULL
	}

	return ns
}

func _PyXI_excinfo_AsObject(ts *ThreadState, info *_PyXI_excinfo) Value {
	ns := _PyNamespace_New(ts, NULL)
	if ns.IsNULL() {
		return NULL
	}

	typ := _PyXI_excinfo_TypeAsObject(ts, info)
	if typ.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		typ = Py_None
	}
	if PyObject_SetAttrString(ts, ns, "type", typ) < 0 {
		return NULL
	}

	msg := Py_None
	if !info.msg.isNULL() {
		msg = PyUnicode_FromString(info.msg.s)
	}
	if PyObject_SetAttrString(ts, ns, "msg", msg) < 0 {
		return NULL
	}

	formatted := _PyXI_excinfo_format(ts, info)
	if formatted.IsNULL() {
		return NULL
	}
	if PyObject_SetAttrString(ts, ns, "formatted", formatted) < 0 {
		return NULL
	}

	if !info.errdisplay.isNULL() {
		tbexc := PyUnicode_FromString(info.errdisplay.s)
		if PyObject_SetAttrString(ts, ns, "errdisplay", tbexc) < 0 {
			return NULL
		}
	}

	return ns
}

// _PyXI_NewExcInfo returns the snapshot of exc, an exception (or its
// type) or an object with the attributes of a snapshot.
func _PyXI_NewExcInfo(ts *ThreadState, exc Value) *_PyXI_excinfo {
	if exc.IsNULL() || Is(exc, Py_None) {
		PyErr_SetString(ts, PyExc_ValueError, "missing exc")
		return nil
	}
	info := &_PyXI_excinfo{}
	var failure cstring
	if PyExceptionInstance_Check(exc) || PyExceptionClass_Check(exc) {
		failure = _PyXI_excinfo_InitFromException(ts, info, exc)
	} else {
		failure = _PyXI_excinfo_InitFromObject(ts, info, exc)
	}
	if !failure.isNULL() {
		set_exc_with_cause(ts, PyExc_Exception, failure.s)
		return nil
	}
	return info
}

// _PyXI_FreeExcInfo clears info.
func _PyXI_FreeExcInfo(info *_PyXI_excinfo) {
	// orochi: C clears through a NULL info, which capture_exception passes
	// when _PyXI_NewExcInfo failed.
	if info == nil {
		return
	}
	_PyXI_excinfo_clear(info)
}

// _PyXI_FormatExcInfo returns the "module.qualname: msg" of info.
func _PyXI_FormatExcInfo(ts *ThreadState, info *_PyXI_excinfo) Value {
	return _PyXI_excinfo_format(ts, info)
}

// _PyXI_ExcInfoAsObject returns info as a namespace (type, msg,
// formatted, errdisplay).
func _PyXI_ExcInfoAsObject(ts *ThreadState, info *_PyXI_excinfo) Value {
	return _PyXI_excinfo_AsObject(ts, info)
}

/***************************/
/* short-term data sharing */
/***************************/

// _PyXI_errcode is the kind of an error to propagate from one interpreter
// to another.
type _PyXI_errcode int

const (
	_PyXI_ERR_NO_ERROR                _PyXI_errcode = 0
	_PyXI_ERR_UNCAUGHT_EXCEPTION      _PyXI_errcode = -1
	_PyXI_ERR_OTHER                   _PyXI_errcode = -2
	_PyXI_ERR_NO_MEMORY               _PyXI_errcode = -3
	_PyXI_ERR_ALREADY_RUNNING         _PyXI_errcode = -4
	_PyXI_ERR_MAIN_NS_FAILURE         _PyXI_errcode = -5
	_PyXI_ERR_APPLY_NS_FAILURE        _PyXI_errcode = -6
	_PyXI_ERR_PRESERVE_FAILURE        _PyXI_errcode = -7
	_PyXI_ERR_EXC_PROPAGATION_FAILURE _PyXI_errcode = -8
	_PyXI_ERR_NOT_SHAREABLE           _PyXI_errcode = -9
)

/* error codes */

func _PyXI_ApplyErrorCode(ts *ThreadState, code _PyXI_errcode, interp *Interpreter) int {
	switch code {
	case _PyXI_ERR_OTHER:
		// XXX msg?
		PyErr_SetNone(ts, PyExc_InterpreterError)
	case _PyXI_ERR_NO_MEMORY:
		PyErr_NoMemory(ts)
	case _PyXI_ERR_ALREADY_RUNNING:
		_PyErr_SetInterpreterAlreadyRunning(ts)
	case _PyXI_ERR_MAIN_NS_FAILURE:
		PyErr_SetString(ts, PyExc_InterpreterError,
			"failed to get __main__ namespace")
	case _PyXI_ERR_APPLY_NS_FAILURE:
		PyErr_SetString(ts, PyExc_InterpreterError,
			"failed to apply namespace to __main__")
	case _PyXI_ERR_PRESERVE_FAILURE:
		PyErr_SetString(ts, PyExc_InterpreterError,
			"failed to preserve objects across session")
	case _PyXI_ERR_EXC_PROPAGATION_FAILURE:
		PyErr_SetString(ts, PyExc_InterpreterError,
			"failed to transfer exception between interpreters")
	case _PyXI_ERR_NOT_SHAREABLE:
		_set_xid_lookup_failure(ts, NULL, cstring{}, NULL)
	default:
		PyErr_Format(ts, PyExc_RuntimeError, "unsupported error code %d", int(code))
	}
	return -1
}

/* basic failure info */

// _PyXI_failure is the error to propagate (CPython's struct xi_failure).
type _PyXI_failure struct {
	// The kind of error to propagate.
	code _PyXI_errcode
	// The propagated message.
	msg cstring
	// orochi: C's msg_owned says who frees msg, which Go's collector
	// does.
}

func clear_xi_failure(failure *_PyXI_failure) {
	*failure = _PyXI_failure{code: _PyXI_ERR_NO_ERROR}
}

func copy_xi_failure(dest, src *_PyXI_failure) {
	*dest = *src
}

// _PyXI_NewFailure returns a new failure with no error.
func _PyXI_NewFailure() *_PyXI_failure {
	return &_PyXI_failure{code: _PyXI_ERR_NO_ERROR}
}

// _PyXI_FreeFailure clears failure.
func _PyXI_FreeFailure(failure *_PyXI_failure) {
	clear_xi_failure(failure)
}

// _PyXI_GetFailureCode returns the code of failure (nil: no error).
func _PyXI_GetFailureCode(failure *_PyXI_failure) _PyXI_errcode {
	if failure == nil {
		return _PyXI_ERR_NO_ERROR
	}
	return failure.code
}

// _PyXI_InitFailureUTF8 sets failure to code with the message msg.
func _PyXI_InitFailureUTF8(failure *_PyXI_failure, code _PyXI_errcode, msg cstring) {
	*failure = _PyXI_failure{
		code: code,
		msg:  msg,
	}
}

// _PyXI_InitFailure sets failure to code with the message str(obj) (none
// when obj is NULL).
func _PyXI_InitFailure(ts *ThreadState, failure *_PyXI_failure, code _PyXI_errcode, obj Value) int {
	*failure = _PyXI_failure{
		code: code,
	}
	if obj.IsNULL() {
		return 0
	}

	msgobj := PyObject_Str(ts, obj)
	if msgobj.IsNULL() {
		return -1
	}
	// This will leak if not paired with clear_xi_failure().
	// That happens automatically in _capture_current_exception().
	msg := _copy_string_obj_raw(ts, msgobj)
	if msg.isNULL() {
		return -1
	}
	*failure = _PyXI_failure{
		code: code,
		msg:  msg,
	}
	return 0
}

/* shared exceptions */

type _PyXI_error struct {
	// The originating interpreter.
	interp *Interpreter
	// The error to propagate, if different from the uncaught exception.
	override  *_PyXI_failure
	_override _PyXI_failure
	// The exception information to propagate, if applicable.
	// This is populated only for some error codes,
	// but always for _PyXI_ERR_UNCAUGHT_EXCEPTION.
	uncaught _PyXI_excinfo
}

func xi_error_clear(err *_PyXI_error) {
	err.interp = nil
	if err.override != nil {
		clear_xi_failure(err.override)
	}
	_PyXI_excinfo_clear(&err.uncaught)
}

func xi_error_is_set(error *_PyXI_error) bool {
	if error.override != nil {
		return true
	}
	return excinfo_is_set(&error.uncaught)
}

func xi_error_has_override(err *_PyXI_error) bool {
	if err.override == nil {
		return false
	}
	return err.override.code != _PyXI_ERR_NO_ERROR &&
		err.override.code != _PyXI_ERR_UNCAUGHT_EXCEPTION
}

func xi_error_resolve_current_exc(ts *ThreadState, override *_PyXI_failure) Value {
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
	} else if override == nil {
		// This is equivalent to _PyXI_ERR_UNCAUGHT_EXCEPTION.
	} else if override.code == _PyXI_ERR_UNCAUGHT_EXCEPTION {
		// We want to actually capture the current exception.
	} else if !exc.IsNULL() {
		// It might make sense to do similarly for other codes.
		if override.code == _PyXI_ERR_ALREADY_RUNNING {
			// We don't need the exception info.
			exc = NULL
		}
		// ...else we want to actually capture the current exception.
	}
	return exc
}

func xi_error_set_override(ts *ThreadState, err *_PyXI_error, override *_PyXI_failure) {
	// Use xi_error_set_exc() instead of setting _PyXI_ERR_UNCAUGHT_EXCEPTION..
	err.override = &err._override
	// The caller still owns override->msg.
	copy_xi_failure(&err._override, override)
	err.interp = ts.interp
}

func xi_error_set_override_code(ts *ThreadState, err *_PyXI_error, code _PyXI_errcode) {
	override := _PyXI_failure{code: code}
	xi_error_set_override(ts, err, &override)
}

func xi_error_set_exc(ts *ThreadState, err *_PyXI_error, exc Value) cstring {
	failure := _PyXI_excinfo_InitFromException(ts, &err.uncaught, exc)
	if !failure.isNULL() {
		// We failed to initialize err->uncaught.
		// XXX Print the excobj/traceback?  Emit a warning?
		// XXX Print the current exception/traceback?
		if PyErr_ExceptionMatches(ts, PyExc_MemoryError) {
			xi_error_set_override_code(ts, err, _PyXI_ERR_NO_MEMORY)
		} else {
			xi_error_set_override_code(ts, err, _PyXI_ERR_OTHER)
		}
		PyErr_Clear(ts)
	}
	return failure
}

func _PyXI_ApplyError(ts *ThreadState, error *_PyXI_error, failure cstring) Value {
	if !failure.isNULL() {
		if error.override != nil &&
			error.override.code == _PyXI_ERR_NO_MEMORY {
			PyErr_NoMemory(ts)
		} else {
			PyErr_SetString(ts, PyExc_InterpreterError, failure.s)
		}
		xi_error_clear(error)
		return NULL
	}

	code := _PyXI_ERR_UNCAUGHT_EXCEPTION
	if error.override != nil {
		code = error.override.code
	}

	if code == _PyXI_ERR_UNCAUGHT_EXCEPTION {
		// We will raise an exception that proxies the propagated exception.
		return _PyXI_excinfo_AsObject(ts, &error.uncaught)
	} else if code == _PyXI_ERR_NOT_SHAREABLE {
		// Propagate the exception directly.
		var cause Value
		if excinfo_is_set(&error.uncaught) {
			// Maybe instead set a PyExc_ExceptionSnapshot as __cause__?
			// That type doesn't exist currently
			// but would look like interpreters.ExecutionFailed.
			_PyXI_excinfo_Apply(ts, &error.uncaught, PyExc_Exception)
			cause = PyErr_GetRaisedException(ts)
		}
		msg := error.uncaught.msg
		if error.override != nil {
			msg = error.override.msg
		}
		_set_xid_lookup_failure(ts, NULL, msg, cause)
	} else {
		// Raise an exception corresponding to the code.
		_PyXI_ApplyErrorCode(ts, code, error.interp)
		if excinfo_is_set(&error.uncaught) {
			// __context__ will be set to a proxy of the propagated exception.
			// (or use PyExc_ExceptionSnapshot like _PyXI_ERR_NOT_SHAREABLE?)
			exc := PyErr_GetRaisedException(ts)
			_PyXI_excinfo_Apply(ts, &error.uncaught, PyExc_InterpreterError)
			exc2 := PyErr_GetRaisedException(ts)
			PyException_SetContext(exc, exc2)
			PyErr_SetRaisedException(ts, exc)
		}
	}
	return NULL
}
