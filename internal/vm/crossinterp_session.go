// Translates the second half of Python/crossinterp.c of CPython 3.15.3
// (see crossinterp.go): the shared namespaces, the sessions that switch a
// thread to another interpreter (_PyXI_Enter, _PyXI_Exit), the lifecycle
// of the cross-interpreter state (_PyXI_Init, _PyXI_Fini,
// _PyXI_InitTypes, _PyXI_FiniTypes) and _PyXI_NewInterpreter and
// _PyXI_EndInterpreter.
//
// orochi: a session that enters another interpreter makes a thread state
// of it, bound to the thread of the caller, and swaps to it
// (_PyThreadState_Swap), as C's does; the Run's context and cancellation
// go with the thread (cancel.go). There is no current thread state: the
// caller of _PyXI_Enter passes its own (ts), runs the code of the session
// in session.init_tstate, and is back in ts once _PyXI_Exit returns.

package vm

import "unsafe"

/* shared namespaces */

/* Shared namespaces are expected to have relatively short lifetimes.
   This means dealloc of a shared namespace will normally happen "soon".
   Namespace items hold cross-interpreter data, which must get released.
   If the namespace/items are cleared in a different interpreter than
   where the items' cross-interpreter data was set then that will cause
   pending calls to be used to release the cross-interpreter data.
   The tricky bit is that the pending calls can happen sufficiently
   later that the namespace/items might already be deallocated.  This is
   a problem if the cross-interpreter data is allocated as part of a
   namespace item.  If that's the case then we must ensure the shared
   namespace is only cleared/freed *after* that data has been released. */

type _PyXI_namespace_item struct {
	name   cstring
	xidata *_PyXIData_t
	// We could have a "PyXIData _data" field, so it would
	// be allocated as part of the item and avoid an extra allocation.
	// However, doing so adds a bunch of complexity because we must
	// ensure the item isn't freed before a pending call might happen
	// in a different interpreter to release the XI data.
}

func _sharednsitem_init(ts *ThreadState, item *_PyXI_namespace_item, key Value) int {
	item.name = _copy_string_obj_raw(ts, key)
	if item.name.isNULL() {
		return -1
	}
	item.xidata = nil
	return 0
}

func _sharednsitem_has_value(item *_PyXI_namespace_item, p_interpid *int64) bool {
	if item.xidata == nil {
		return false
	}
	if p_interpid != nil {
		*p_interpid = item.xidata.interpid
	}
	return true
}

func _sharednsitem_set_value(ts *ThreadState, item *_PyXI_namespace_item, value Value,
	fallback xidata_fallback_t) int {
	item.xidata = _PyXIData_New()
	if _PyObject_GetXIData(ts, value, fallback, item.xidata) < 0 {
		item.xidata = nil
		// The caller may want to propagate PyExc_NotShareableError
		// if currently switched between interpreters.
		return -1
	}
	return 0
}

func _sharednsitem_clear_value(ts *ThreadState, item *_PyXI_namespace_item) {
	xidata := item.xidata
	if xidata != nil {
		item.xidata = nil
		rawfree := true
		_release_xid_data(ts, xidata, rawfree)
	}
}

func _sharednsitem_clear(ts *ThreadState, item *_PyXI_namespace_item) {
	item.name = cstring{}
	_sharednsitem_clear_value(ts, item)
}

func _sharednsitem_copy_from_ns(ts *ThreadState, item *_PyXI_namespace_item, ns Value,
	fallback xidata_fallback_t) int {
	value := PyDict_GetItemString(ts, ns, item.name.s) // borrowed
	if value.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		// When applied, this item will be set to the default (or fail).
		return 0
	}
	if _sharednsitem_set_value(ts, item, value, fallback) < 0 {
		return -1
	}
	return 0
}

func _sharednsitem_apply(ts *ThreadState, item *_PyXI_namespace_item, ns, dflt Value) int {
	name := PyUnicode_FromString(item.name.s)
	var value Value
	if item.xidata != nil {
		value = _PyXIData_NewObject(ts, item.xidata)
		if value.IsNULL() {
			return -1
		}
	} else {
		value = dflt
		if value.IsNULL() {
			// orochi: C stores the NULL, which crashes what reads the name
			// next. The name had no value when _sharednsitem_copy_from_ns
			// looked for it: a dict that changes in the middle, or a str
			// whose hash is another one than that of its text.
			PyErr_Format(ts, PyExc_RuntimeError, "no value for name '%U'", name)
			return -1
		}
	}
	return PyDict_SetItem(ts, ns, name, value)
}

type _PyXI_namespace struct {
	maxitems  int
	numnames  int
	numvalues int
	items     []_PyXI_namespace_item
}

func _sharedns_alloc(ts *ThreadState, maxitems int) *_PyXI_namespace {
	if maxitems < 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_BadInternalCall(ts)
		}
		return nil
	} else if maxitems == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "empty namespaces not allowed")
		return nil
	}

	// Allocate the value, including items.
	// orochi: the array grows with the names (_sharedns_add), as maxitems
	// is what the __len__ of the caller's object says.
	const size = int(unsafe.Sizeof(_PyXI_namespace_item{}))
	if maxitems > maxSsize/size || allocTooLarge(maxitems*size) {
		PyErr_NoMemory(ts)
		return nil
	}
	return &_PyXI_namespace{maxitems: maxitems}
}

// _sharedns_add initializes the next item of ns with name.
func _sharedns_add(ts *ThreadState, ns *_PyXI_namespace, name Value) int {
	var item _PyXI_namespace_item
	if _sharednsitem_init(ts, &item, name) < 0 {
		return -1
	}
	ns.items = append(ns.items, item)
	ns.numnames += 1
	return 0
}

func _sharedns_free(ts *ThreadState, ns *_PyXI_namespace) {
	// If we weren't always dynamically allocating the cross-interpreter
	// data in each item then we would need to use a pending call
	// to call _sharedns_free(), to avoid the race between freeing
	// the shared namespace and releasing the XI data.
	i := 0
	if ns.numvalues > 0 {
		// One or more items may have interpreter-specific data.
		for ; i < ns.numvalues; i++ {
			// While we do want to ensure consistency across items,
			// technically they don't need to match the current
			// interpreter.  However, we keep the constraint for
			// simplicity, by giving _PyXI_FreeNamespace() the exclusive
			// responsibility of dealing with the owning interpreter.
			_sharednsitem_clear(ts, &ns.items[i])
		}
	}
	for ; i < ns.numnames; i++ {
		_sharednsitem_clear(ts, &ns.items[i])
	}
}

func _create_sharedns(ts *ThreadState, names Value) *_PyXI_namespace {
	var numnames int
	if PyDict_CheckExact(names) {
		numnames = PyDict_Size(ts, names)
	} else {
		numnames = PySequence_Size(ts, names)
	}

	ns := _sharedns_alloc(ts, numnames)
	if ns == nil {
		return nil
	}

	// Fill in the names.
	if PyDict_CheckExact(names) {
		pos := 0
		var name Value
		for PyDict_Next(names, &pos, &name, nil) {
			if _sharedns_add(ts, ns, name) < 0 {
				_sharedns_free(ts, ns)
				return nil
			}
		}
	} else if PySequence_Check(names) {
		for i := 0; i < numnames; i++ {
			name := PySequence_GetItem(ts, names, i)
			if name.IsNULL() {
				_sharedns_free(ts, ns)
				return nil
			}
			if _sharedns_add(ts, ns, name) < 0 {
				_sharedns_free(ts, ns)
				return nil
			}
		}
	} else {
		PyErr_SetString(ts, PyExc_NotImplementedError,
			"non-sequence namespace not supported")
		_sharedns_free(ts, ns)
		return nil
	}
	return ns
}

func _fill_sharedns(ts *ThreadState, ns *_PyXI_namespace, nsobj Value,
	fallback xidata_fallback_t, p_err *_PyXI_failure) int {
	// All items are expected to be shareable.
	for i := 0; i < ns.maxitems; i++ {
		if _sharednsitem_copy_from_ns(ts, &ns.items[i], nsobj, fallback) < 0 {
			if p_err != nil {
				_propagate_not_shareable_error(ts, p_err)
			}
			// Clear out the ones we set so far.
			for j := 0; j < i; j++ {
				_sharednsitem_clear_value(ts, &ns.items[j])
				ns.numvalues -= 1
			}
			return -1
		}
		ns.numvalues += 1
	}
	return 0
}

func _sharedns_free_pending(ts *ThreadState, data any) int {
	_sharedns_free(ts, data.(*_PyXI_namespace))
	return 0
}

func _destroy_sharedns(ts *ThreadState, ns *_PyXI_namespace) {
	if ns.numvalues == 0 {
		_sharedns_free(ts, ns)
		return
	}

	var interpid0 int64
	if !_sharednsitem_has_value(&ns.items[0], &interpid0) {
		// This shouldn't have been possible.
		// We can deal with it in _sharedns_free().
		_sharedns_free(ts, ns)
		return
	}
	interp := _PyInterpreterState_LookUpID(ts, interpid0)
	if interp == ts.interp {
		_sharedns_free(ts, ns)
		return
	}
	if interp == nil {
		// orochi: C goes on with the NULL interpreter, which crashes in
		// _PyEval_AddPendingCall; the owner of the data is gone, so the
		// release of each item fails and clears it here
		// (_release_xid_data).
		PyErr_Clear(ts)
		_sharedns_free(ts, ns)
		return
	}

	// One or more items may have interpreter-specific data.
	// Currently the xidata for each value is dynamically allocated,
	// so technically we don't need to worry about that.
	// However, explicitly adding a pending call here is simpler.
	_Py_CallInInterpreter(ts, interp, _sharedns_free_pending, ns)
}

func _apply_sharedns(ts *ThreadState, ns *_PyXI_namespace, nsobj, dflt Value) int {
	for i := 0; i < ns.maxitems; i++ {
		if _sharednsitem_apply(ts, &ns.items[i], nsobj, dflt) != 0 {
			return -1
		}
	}
	return 0
}

/*********************************/
/* switched-interpreter sessions */
/*********************************/

const (
	SESSION_UNUSED = 0
	SESSION_ACTIVE = 1
)

// _PyXI_session is a session of a thread in an interpreter (CPython's
// struct xi_session).
type _PyXI_session struct {
	status   int
	switched bool

	// Once a session has been entered, this is the tstate that was
	// current before the session.  If it is different from cur_tstate
	// then we must have switched interpreters.  Either way, this will
	// be the current tstate once we exit the session.
	prev_tstate *ThreadState
	// Once a session has been entered, this is the current tstate.
	// It must be current when the session exits.
	init_tstate *ThreadState
	// This is true if init_tstate needs cleanup during exit.
	own_init_tstate bool

	// This is true if, while entering the session, init_thread took
	// "ownership" of the interpreter's __main__ module.  This means
	// it is the only thread that is allowed to run code there.
	// (Caveat: for now, users may still run exec() against the
	// __main__ module's dict, though that isn't advisable.)
	running bool
	// This is a cached reference to the __dict__ of the entered
	// interpreter's __main__ module.  It is looked up when at the
	// beginning of the session as a convenience.
	main_ns Value

	// This is a dict of objects that will be available (via sharing)
	// once the session exits.  Do not access this directly; use
	// _PyXI_Preserve() and _PyXI_GetPreserved() instead;
	_preserved Value

	// outer is the session of the thread around this one, or nil (orochi's:
	// runThread.session).
	outer *_PyXI_session
}

// _PyXI_session_result is what a session passes back to the caller.
type _PyXI_session_result struct {
	preserved Value
	excinfo   Value
	errcode   _PyXI_errcode
}

// _PyXI_NewSession returns a new, unused session.
func _PyXI_NewSession() *_PyXI_session {
	return &_PyXI_session{}
}

// _PyXI_FreeSession frees session, which is unused. orochi: Go's
// collector frees it.
func _PyXI_FreeSession(session *_PyXI_session) {}

func _session_is_active(session *_PyXI_session) bool {
	return session.status == SESSION_ACTIVE
}

/* enter/exit a cross-interpreter session */

// _enter_session starts session. orochi: it returns -1 with an exception
// set when interp is gone (interplife.go).
func _enter_session(ts *ThreadState, session *_PyXI_session, interp *Interpreter) int {
	// Switch to interpreter.
	tstate := ts
	prev := tstate
	same_interp := interp == tstate.interp
	if !same_interp {
		if !interp_begin_session(ts, interp) {
			return -1
		}
		tstate = _PyThreadState_NewBoundTo(interp, _PyThreadState_WHENCE_EXEC, prev)
		// XXX Possible GILState issues?
		PyThreadState_Swap(prev, tstate)
	}

	*session = _PyXI_session{
		status:          SESSION_ACTIVE,
		switched:        !same_interp,
		init_tstate:     tstate,
		prev_tstate:     prev,
		own_init_tstate: !same_interp,
		outer:           tstate.thread.session,
	}
	tstate.thread.session = session
	return 0
}

func _exit_session(session *_PyXI_session) {
	tstate := session.init_tstate
	tstate.thread.session = session.outer
	if session.prev_tstate != tstate {
		PyThreadState_FinishGreenlets(tstate) // orochi: greenletobject.go
	}

	// Release any of the entered interpreters resources.
	session.main_ns = NULL
	session._preserved = NULL

	if session.prev_tstate != session.init_tstate {
		interp_leave_session(tstate.interp) // orochi: interplife.go
	}

	// Ensure this thread no longer owns __main__.
	if session.running {
		_PyInterpreterState_SetNotRunningMain(tstate.interp)
		session.running = false
	}

	// Switch back.
	if session.prev_tstate != session.init_tstate {
		session.own_init_tstate = false
		interp, prev := tstate.interp, session.prev_tstate
		PyThreadState_Clear(tstate)
		// orochi: C swaps to prev_tstate and then deletes tstate. Here
		// tstate is deleted with the GIL of interp, which a thread that
		// ends interp needs too, and the session is over before the thread
		// waits for the GIL of prev_tstate, which it may never get
		// (interplife.go).
		cancel_handover(tstate, prev)
		_PyThreadState_DeleteCurrent(tstate)
		interp_end_session(interp)
		_PyThreadState_Attach(prev)
		interp_end_unreferenced(prev, interp, true)
	}

	*session = _PyXI_session{}
}

func _propagate_not_shareable_error(ts *ThreadState, override *_PyXI_failure) {
	exctype := get_notshareableerror_type(ts)
	if exctype.IsNULL() {
		PyErr_FormatUnraisable(ts,
			"Exception ignored while propagating not shareable error")
		return
	}
	if PyErr_ExceptionMatches(ts, asType(exctype)) {
		// We want to propagate the exception directly.
		*override = _PyXI_failure{
			code: _PyXI_ERR_NOT_SHAREABLE,
		}
	}
}

// _PyXI_Enter enters a session of the thread of ts, the thread state of
// the caller, in interp, whose __main__ gets the shareable items of
// nsupdates (nil: none). On success, the caller runs the code of the
// session in session.init_tstate (a new thread state when interp is not
// the interpreter of ts) until _PyXI_Exit; on error, it returns -1 with
// the exception set in ts, and result has the error code and, for an
// exception raised in interp, its snapshot (excinfo).
func _PyXI_Enter(ts *ThreadState, session *_PyXI_session, interp *Interpreter, nsupdates Value,
	result *_PyXI_session_result) int {
	// Convert the attrs for cross-interpreter use.
	var sharedns *_PyXI_namespace
	if !nsupdates.IsNULL() {
		len := PyDict_Size(ts, nsupdates)
		if len < 0 {
			if result != nil {
				result.errcode = _PyXI_ERR_APPLY_NS_FAILURE
			}
			return -1
		}
		if len > 0 {
			sharedns = _create_sharedns(ts, nsupdates)
			if sharedns == nil {
				if result != nil {
					result.errcode = _PyXI_ERR_APPLY_NS_FAILURE
				}
				return -1
			}
			// For now we limit it to shareable objects.
			fallback := _PyXIDATA_XIDATA_ONLY
			var _err _PyXI_failure
			if _fill_sharedns(ts, sharedns, nsupdates, fallback, &_err) < 0 {
				if _err.code == _PyXI_ERR_NO_ERROR {
					_err.code = _PyXI_ERR_UNCAUGHT_EXCEPTION
				}
				_destroy_sharedns(ts, sharedns)
				if result != nil {
					result.errcode = _err.code
				}
				return -1
			}
		}
	}

	// Switch to the requested interpreter (if necessary).
	if _enter_session(ts, session, interp) < 0 {
		if sharedns != nil {
			_destroy_sharedns(ts, sharedns)
		}
		if result != nil {
			result.errcode = _PyXI_ERR_UNCAUGHT_EXCEPTION
		}
		return -1
	}
	var override _PyXI_failure
	override.code = _PyXI_ERR_UNCAUGHT_EXCEPTION
	tstate := session.init_tstate
	var err _PyXI_error
	var failure cstring
	var excinfo Value

	// Ensure this thread owns __main__.
	if _PyInterpreterState_SetRunningMain(tstate, interp) < 0 {
		// In the case where we didn't switch interpreters, it would
		// be more efficient to leave the exception in place and return
		// immediately.  However, life is simpler if we don't.
		override.code = _PyXI_ERR_ALREADY_RUNNING
		goto error
	}
	session.running = true

	// Apply the cross-interpreter data.
	if sharedns != nil {
		if _ensure_main_ns(session, &override) < 0 {
			goto error
		}
		if _apply_sharedns(tstate, sharedns, session.main_ns, NULL) < 0 {
			override.code = _PyXI_ERR_APPLY_NS_FAILURE
			goto error
		}
		_destroy_sharedns(tstate, sharedns)
	}

	override.code = _PyXI_ERR_NO_ERROR
	return 0

error:
	// We want to propagate all exceptions here directly (best effort).
	failure = capture_session_error(session, &err, &override)

	// Exit the session.
	_exit_session(session)

	if sharedns != nil {
		_destroy_sharedns(ts, sharedns)
	}

	// Apply the error from the other interpreter.
	excinfo = _PyXI_ApplyError(ts, &err, failure)
	xi_error_clear(&err)
	if !excinfo.IsNULL() {
		if result != nil {
			result.excinfo = excinfo
		}
	}

	return -1
}

// _PyXI_Exit ends session: it captures the exception that the code of the
// session left (and override, the error to propagate instead), and the
// preserved objects (result), swaps back to the thread state of the caller
// of _PyXI_Enter and raises the propagated error there. It returns -1 when
// it raised.
func _PyXI_Exit(session *_PyXI_session, override *_PyXI_failure, result *_PyXI_session_result) int {
	tstate := session.init_tstate
	prev := session.prev_tstate
	res := 0

	// Capture the raised exception, if any.
	var err _PyXI_error
	var failure cstring
	if override != nil && override.code == _PyXI_ERR_NO_ERROR {
		override = nil
	}
	if PyErr_Occurred(tstate) != nil {
		failure = capture_session_error(session, &err, override)
	}

	// Capture the preserved namespace.
	var preserved *_PyXI_namespace
	var preservedobj Value
	if result != nil {
		var _override _PyXI_failure
		if _pop_preserved(session, &preserved, &preservedobj, &_override) < 0 {
			if xi_error_is_set(&err) {
				// XXX Chain the exception (i.e. set __context__)?
				PyErr_FormatUnraisable(tstate,
					"Exception ignored while capturing preserved objects")
				clear_xi_failure(&_override)
			} else {
				if _override.code == _PyXI_ERR_NO_ERROR {
					_override.code = _PyXI_ERR_UNCAUGHT_EXCEPTION
				}
				failure = capture_session_error(session, &err, &_override)
			}
		}
	}

	// Exit the session.
	_exit_session(session)
	tstate = prev

	// Restore the preserved namespace.
	if _finish_preserved(tstate, preserved, &preservedobj) < 0 {
		if xi_error_is_set(&err) {
			// XXX Chain the exception (i.e. set __context__)?
			PyErr_FormatUnraisable(tstate,
				"Exception ignored while capturing preserved objects")
		} else {
			xi_error_set_override_code(tstate, &err, _PyXI_ERR_PRESERVE_FAILURE)
			_propagate_not_shareable_error(tstate, err.override)
		}
	}
	if result != nil {
		result.preserved = preservedobj
		if err.override != nil {
			result.errcode = err.override.code
		} else {
			result.errcode = _PyXI_ERR_NO_ERROR
		}
	}

	// Apply the error from the other interpreter, if any.
	if xi_error_is_set(&err) {
		res = -1
		excinfo := _PyXI_ApplyError(tstate, &err, failure)
		if excinfo.IsNULL() {
			if result != nil && !xi_error_has_override(&err) {
				_PyXI_ClearResult(result)
				*result = _PyXI_session_result{
					errcode: _PyXI_ERR_EXC_PROPAGATION_FAILURE,
				}
			}
		} else if result != nil {
			result.excinfo = excinfo
		}
		xi_error_clear(&err)
	}
	return res
}

/* in an active cross-interpreter session */

func capture_session_error(session *_PyXI_session, err *_PyXI_error, override *_PyXI_failure) cstring {
	tstate := session.init_tstate

	// Normalize the exception override.
	if override != nil {
		if override.code == _PyXI_ERR_UNCAUGHT_EXCEPTION {
			override = nil
		}
	}

	// Handle the exception, if any.
	var failure cstring
	exc := xi_error_resolve_current_exc(tstate, override)
	if !exc.IsNULL() {
		// There is an unhandled exception we need to preserve.
		failure = xi_error_set_exc(tstate, err, exc)
		if PyErr_Occurred(tstate) != nil {
			PyErr_FormatUnraisable(tstate, failure.s)
		}
	}

	// Handle the override.
	if override != nil && failure.isNULL() {
		xi_error_set_override(tstate, err, override)
	}

	// Finished!
	return failure
}

func _ensure_main_ns(session *_PyXI_session, failure *_PyXI_failure) int {
	tstate := session.init_tstate
	if !session.main_ns.IsNULL() {
		return 0
	}
	// Cache __main__.__dict__.
	main_mod := _Py_GetMainModule(tstate)
	if _Py_CheckMainModule(tstate, main_mod) < 0 {
		if failure != nil {
			*failure = _PyXI_failure{
				code: _PyXI_ERR_MAIN_NS_FAILURE,
			}
		}
		return -1
	}
	ns := PyModule_GetDict(tstate, main_mod) // borrowed
	if ns.IsNULL() {
		if failure != nil {
			*failure = _PyXI_failure{
				code: _PyXI_ERR_MAIN_NS_FAILURE,
			}
		}
		return -1
	}
	session.main_ns = ns
	return 0
}

// _PyXI_GetMainNamespace returns the dict of the __main__ module of the
// interpreter of the active session.
func _PyXI_GetMainNamespace(session *_PyXI_session, failure *_PyXI_failure) Value {
	if !_session_is_active(session) {
		// orochi: C raises in the current thread state; a session that is
		// not active has none, and nothing calls this then.
		Py_FatalError("_PyXI_GetMainNamespace: session not active")
	}
	if _ensure_main_ns(session, failure) < 0 {
		return NULL
	}
	return session.main_ns
}

func _pop_preserved(session *_PyXI_session, p_xidata **_PyXI_namespace, p_obj *Value,
	p_failure *_PyXI_failure) int {
	var failure _PyXI_failure
	var xidata *_PyXI_namespace
	tstate := session.init_tstate // active session

	if session._preserved.IsNULL() {
		*p_xidata = nil
		*p_obj = NULL
		return 0
	}
	if session.init_tstate == session.prev_tstate {
		// We did not switch interpreters.
		*p_xidata = nil
		*p_obj = session._preserved
		session._preserved = NULL
		return 0
	}
	*p_obj = NULL

	// We did switch interpreters.
	len := PyDict_Size(tstate, session._preserved)
	if len < 0 {
		failure.code = _PyXI_ERR_PRESERVE_FAILURE
		goto error
	} else if len == 0 {
		*p_xidata = nil
	} else {
		xidata = _create_sharedns(tstate, session._preserved)
		if xidata == nil {
			failure.code = _PyXI_ERR_PRESERVE_FAILURE
			goto error
		}
		if _fill_sharedns(tstate, xidata, session._preserved,
			_PyXIDATA_FULL_FALLBACK, &failure) < 0 {
			if failure.code != _PyXI_ERR_NOT_SHAREABLE {
				failure.code = _PyXI_ERR_PRESERVE_FAILURE
			}
			goto error
		}
		*p_xidata = xidata
	}
	session._preserved = NULL
	return 0

error:
	if p_failure != nil {
		*p_failure = failure
	}
	if xidata != nil {
		_destroy_sharedns(tstate, xidata)
	}
	return -1
}

func _finish_preserved(ts *ThreadState, xidata *_PyXI_namespace, p_preserved *Value) int {
	if xidata == nil {
		return 0
	}
	res := -1
	if p_preserved != nil {
		ns := PyDict_New()
		if _apply_sharedns(ts, xidata, ns, NULL) < 0 {
			goto finally
		}
		*p_preserved = ns
	}
	res = 0

finally:
	_destroy_sharedns(ts, xidata)
	return res
}

// _PyXI_Preserve keeps value, under name, for the caller of the session to
// get once it ends (_PyXI_GetPreserved).
func _PyXI_Preserve(session *_PyXI_session, name string, value Value, p_failure *_PyXI_failure) int {
	var failure _PyXI_failure
	tstate := session.init_tstate
	if !_session_is_active(session) {
		// orochi: see _PyXI_GetMainNamespace.
		Py_FatalError("_PyXI_Preserve: session not active")
	}
	if session._preserved.IsNULL() {
		session._preserved = PyDict_New()
	}
	if PyDict_SetItemString(tstate, session._preserved, name, value) < 0 {
		set_exc_with_cause(tstate, PyExc_RuntimeError, "failed to preserve object")
		failure.code = _PyXI_ERR_PRESERVE_FAILURE
		if p_failure != nil {
			*p_failure = failure
		}
		return -1
	}
	return 0
}

// _PyXI_GetPreserved returns the object that the session preserved under
// name, or NULL.
func _PyXI_GetPreserved(ts *ThreadState, result *_PyXI_session_result, name string) Value {
	var value Value
	if !result.preserved.IsNULL() {
		PyDict_GetItemStringRef(ts, result.preserved, name, &value)
	}
	return value
}

// _PyXI_ClearResult clears result.
func _PyXI_ClearResult(result *_PyXI_session_result) {
	result.preserved = NULL
	result.excinfo = NULL
}

/*********************/
/* runtime lifecycle */
/*********************/

// _PyXI_global_state_t is the run's cross-interpreter state: the registry
// of the static types.
type _PyXI_global_state_t struct {
	// builtin types
	data_lookup _PyXIData_lookup_t
}

// _PyXI_state_t is an interpreter's cross-interpreter state: the registry
// of its heap types and the exception types.
type _PyXI_state_t struct {
	// heap types
	data_lookup _PyXIData_lookup_t

	exceptions xi_exceptions

	// pickle holds pickle.dumps and pickle.loads, from their first use.
	pickle struct {
		dumps Value
		loads Value
	}
}

// xi_exceptions are the cross-interpreter exception types of an
// interpreter.
type xi_exceptions struct {
	// static types
	PyExc_InterpreterError         Value
	PyExc_InterpreterNotFoundError Value
	// heap types
	PyExc_NotShareableError Value
}

// _PyXI_GET_GLOBAL_STATE returns the cross-interpreter state of the run of
// interp.
func _PyXI_GET_GLOBAL_STATE(interp *Interpreter) *_PyXI_global_state_t {
	return &interp.runtime.xi
}

// _PyXI_GET_STATE returns the cross-interpreter state of interp.
func _PyXI_GET_STATE(interp *Interpreter) *_PyXI_state_t {
	return &interp.xi
}

func _Py_xi_global_state_init(state *_PyXI_global_state_t) int {
	xid_lookup_init(&state.data_lookup)
	return 0
}

func _Py_xi_global_state_fini(state *_PyXI_global_state_t) {
	xid_lookup_fini(&state.data_lookup)
}

func _Py_xi_state_init(ts *ThreadState, state *_PyXI_state_t, interp *Interpreter) int {
	// Initialize pickle function cache (before any fallible ops).
	state.pickle.dumps = NULL
	state.pickle.loads = NULL

	xid_lookup_init(&state.data_lookup)

	// Initialize exceptions.
	if interp != nil {
		if init_static_exctypes_state(&state.exceptions, interp) < 0 {
			fini_heap_exctypes(&state.exceptions)
			return -1
		}
	}
	if init_heap_exctypes(ts, &state.exceptions) < 0 {
		return -1
	}

	return 0
}

func _Py_xi_state_fini(state *_PyXI_state_t, interp *Interpreter) {
	// Clear pickle function cache first: the cached functions may hold
	// references to modules cleaned up by later finalization steps.
	state.pickle.dumps = NULL
	state.pickle.loads = NULL

	fini_heap_exctypes(&state.exceptions)
	if interp != nil {
		fini_static_exctypes(&state.exceptions, interp)
	}

	xid_lookup_fini(&state.data_lookup)
}

// _PyXI_Init initializes the cross-interpreter state of the interpreter of
// tstate, and that of its run for the main interpreter. orochi: C takes
// the interpreter; NotShareableError is made with tstate.
func _PyXI_Init(tstate *ThreadState) PyStatus {
	interp := tstate.interp
	if _Py_IsMainInterpreter(interp) {
		global_state := _PyXI_GET_GLOBAL_STATE(interp)
		if _Py_xi_global_state_init(global_state) < 0 {
			PyErr_PrintEx(tstate, 0)
			return _PyStatus_ERR(
				"failed to initialize  global cross-interpreter state")
		}
	}

	state := _PyXI_GET_STATE(interp)
	// The static types were already initialized in _PyXI_InitTypes(),
	// so we pass in NULL here to avoid initializing them again.
	if _Py_xi_state_init(tstate, state, nil) < 0 {
		PyErr_PrintEx(tstate, 0)
		return _PyStatus_ERR(
			"failed to initialize interpreter's cross-interpreter state")
	}

	return _PyStatus_OK()
}

// _PyXI_Fini finalizes the cross-interpreter state of interp, and that of
// its run for the main interpreter.
// _PyXI_Fini() must be called before the interpreter is cleared,
// since we must clear some heap objects.
func _PyXI_Fini(interp *Interpreter) {
	state := _PyXI_GET_STATE(interp)
	// The static types will be finalized soon in _PyXI_FiniTypes(),
	// so we pass in NULL here to avoid finalizing them right now.
	_Py_xi_state_fini(state, nil)

	if _Py_IsMainInterpreter(interp) {
		global_state := _PyXI_GET_GLOBAL_STATE(interp)
		_Py_xi_global_state_fini(global_state)
	}
}

// _PyXI_InitTypes readies the static cross-interpreter exception types for
// interp.
func _PyXI_InitTypes(interp *Interpreter) PyStatus {
	if init_static_exctypes_state(&_PyXI_GET_STATE(interp).exceptions, interp) < 0 {
		return _PyStatus_ERR(
			"failed to initialize the cross-interpreter exception types")
	}
	// We would initialize heap types here too but that leads to ref leaks.
	// Instead, we initialize them in _PyXI_Init().
	return _PyStatus_OK()
}

// _PyXI_FiniTypes finalizes the static cross-interpreter exception types
// for interp.
func _PyXI_FiniTypes(interp *Interpreter) {
	// We would finalize heap types here too but that leads to ref leaks.
	// Instead, we finalize them in _PyXI_Fini().
	fini_static_exctypes(&_PyXI_GET_STATE(interp).exceptions, interp)
}

/*************/
/* other API */
/*************/

// _PyXI_NewInterpreter makes a new interpreter of the run of save_tstate,
// the thread state of the caller (attached), with config (C's current
// thread state, which it swaps out first, so that the new interpreter's
// configuration is the main interpreter's: new_interpreter). whence is
// what made it (nil: _PyInterpreterState_WHENCE_XI). With p_tstate, the
// new interpreter's thread state stays attached in place of save_tstate,
// which *p_save_tstate gets; else save_tstate is attached again. It
// returns nil with an exception set in save_tstate on error.
func _PyXI_NewInterpreter(save_tstate *ThreadState, config *PyInterpreterConfig, maybe_whence *int,
	p_tstate **ThreadState, p_save_tstate **ThreadState) *Interpreter {
	runtime := save_tstate.interp.runtime
	if !interp_begin_making(save_tstate) { // orochi: interplife.go
		return nil
	}
	var tstate *ThreadState
	var status PyStatus
	func() {
		defer interp_end_making(runtime)
		_PyThreadState_Swap(runtime, save_tstate, nil)
		status = Py_NewInterpreterFromConfig(save_tstate, &tstate, config)
	}()
	if _PyStatus_EXCEPTION(status) {
		// Since no new thread state was created, there is no exception
		// to propagate; raise a fresh one after swapping back in the
		// old thread state.
		_PyThreadState_Swap(runtime, nil, save_tstate)
		_PyErr_SetFromPyStatus(save_tstate, status)
		exc := PyErr_GetRaisedException(save_tstate)
		PyErr_SetString(save_tstate, PyExc_InterpreterError,
			"sub-interpreter creation failed")
		_PyErr_ChainExceptions1(save_tstate, exc)
		return nil
	}
	interp := PyThreadState_GetInterpreter(tstate)

	whence := _PyInterpreterState_WHENCE_XI
	if maybe_whence != nil {
		whence = *maybe_whence
	}
	_PyInterpreterState_SetWhence(interp, whence)

	if p_tstate != nil {
		// We leave the new thread state as the current one.
		*p_tstate = tstate
	} else {
		// Throw away the initial tstate.
		// orochi: with the GIL of interp, as _exit_session does.
		PyThreadState_Clear(tstate)
		cancel_handover(tstate, save_tstate)
		_PyThreadState_DeleteCurrent(tstate)
		_PyThreadState_Attach(save_tstate)
		save_tstate = nil
	}
	if p_save_tstate != nil {
		*p_save_tstate = save_tstate
	}
	return interp
}

// _PyXI_EndInterpreter ends interp, with tstate, its thread state that
// the thread of cur_tstate runs (nil: a new one), from cur_tstate, the
// thread state of the caller (attached), which is attached again
// afterwards unless *p_save_tstate (when given) says another one. orochi:
// C's current thread state is cur_tstate.
func _PyXI_EndInterpreter(cur_tstate *ThreadState, interp *Interpreter,
	tstate *ThreadState, p_save_tstate **ThreadState) {
	runtime := interp.runtime

	if !_PyInterpreterState_IsReady(interp) {
		// PyInterpreterState_Clear() requires the GIL,
		// which a not-ready does not have, so we don't clear it.
		// That means there may be leaks here until clearing the
		// interpreter is fixed.
		PyInterpreterState_Delete(nil, interp)
		return
	}

	var save_tstate *ThreadState
	if tstate == nil {
		if PyThreadState_GetInterpreter(cur_tstate) == interp {
			tstate = cur_tstate
		} else {
			tstate = _PyThreadState_NewBoundTo(interp, _PyThreadState_WHENCE_FINI, cur_tstate)
			save_tstate = _PyThreadState_Swap(runtime, cur_tstate, tstate)
		}
	} else {
		if tstate != cur_tstate {
			save_tstate = _PyThreadState_Swap(runtime, cur_tstate, tstate)
		}
	}

	Py_EndInterpreter(tstate)

	if p_save_tstate != nil {
		save_tstate = *p_save_tstate
	}
	_PyThreadState_Swap(runtime, nil, save_tstate)
}
