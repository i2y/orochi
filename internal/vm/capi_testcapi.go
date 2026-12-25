//go:build testcapi

// Translates Modules/_testcapimodule.c of CPython 3.15.3, with the macros of
// Modules/_testcapi/util.h that the test modules' files use: the functions,
// types and constants of _testcapi that are not in the files of
// Modules/_testcapi. testcapi.go makes the module.
//
// orochi: how this differs from CPython:
//   - C's static types are readied by testcapimodule_PyType_Ready, as
//     PyType_Ready of the runtime takes only the types that the
//     interpreters have a dict of their own for (static_shared.go). These
//     have one dict for all, as C's extension types have.
//   - assert() raises AssertionError with the text of the expression, where
//     C aborts the process (testcapimodule_asserting).
//   - There is no current thread state: functions get theirs, and what C
//     finds with PyGILState_Ensure takes the interpreter
//     (testcapimodule_PyGILState_Ensure).
//   - PyEval_SetTrace takes a function of Python: see
//     testcapimodule_PyEval_SetTrace.
//   - A capsule never calls its destructor, and an object has no reference
//     count: test_capsule, test_buildvalue_N and test_weakref_capi check
//     all but that, and argparsing, whose result is a reference count, is
//     left out.
//   - Left out, as they test what orochi does not have:
//     the C compiler and preprocessor (test_config, test_sizeof_c_types,
//     test_macros, test_soft_deprecated_macros); the reference tracer
//     (test_reftracer, start_counting_list_destroys,
//     stop_counting_list_destroys, toggle_reftrace_printer); critical
//     sections (test_critical_sections); thread-local storage
//     (test_pythread_tss_key_state); the current thread state
//     (crash_no_current_thread, test_current_tstate_matches) and the
//     functions that attach a thread without one (PyThreadState_Ensure,
//     PyInterpreterGuard and PyInterpreterView: test_interpreter_guards,
//     test_thread_state_ensure_nested, test_thread_state_ensure_crossinterp,
//     test_interp_view_after_shutdown, test_thread_state_ensure_view,
//     test_thread_state_ensure_detachment,
//     test_thread_state_ensure_detached_gilstate,
//     test_thread_state_release_with_destructor); the address of a C local
//     variable (stack_pointer: Go moves its stacks); the speed of the
//     allocator of ints (profile_int, which no test uses).
//   - uptime_bsd, which only test.pythoninfo uses, is left out.

package vm

import (
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"unsafe"
)

/* --- Modules/_testcapi/util.h ----------------------------------------- */

// testcapimodule_NULLABLE is NULLABLE(x): None stands for NULL.
func testcapimodule_NULLABLE(x *Value) {
	if Is(*x, Py_None) {
		*x = NULL
	}
}

// testcapimodule_RETURN_INT is RETURN_INT(value) and RETURN_SIZE(value).
func testcapimodule_RETURN_INT(ts *ThreadState, value int) Value {
	if value == -1 {
		testcapimodule_assert(PyErr_Occurred(ts) != nil, "PyErr_Occurred()")
		return NULL
	}
	testcapimodule_assert(PyErr_Occurred(ts) == nil, "!PyErr_Occurred()")
	return PyLong_FromLong(int64(value))
}

// testcapimodule_UNINITIALIZED_PTR is UNINITIALIZED_PTR: a marker to check
// that a pointer value was set.
var testcapimodule_UNINITIALIZED_PTR = PyUnicode_FromString("uninitialized")

/* --- Helpers of orochi ------------------------------------------------- */

// testcapimodule_assertion is the panic of a failed assert().
type testcapimodule_assertion string

// testcapimodule_assert is C's assert(expr), for the functions that
// testcapimodule_asserting wraps.
func testcapimodule_assert(ok bool, expr string) {
	if !ok {
		panic(testcapimodule_assertion(expr))
	}
}

// testcapimodule_catch raises the AssertionError of a failed assert().
func testcapimodule_catch(ts *ThreadState, res *Value) {
	if r := recover(); r != nil {
		expr, ok := r.(testcapimodule_assertion)
		if !ok {
			panic(r)
		}
		PyErr_Clear(ts)
		PyErr_SetString(ts, PyExc_AssertionError, string(expr))
		*res = NULL
	}
}

// testcapimodule_asserting is fn, a METH_NOARGS function that uses assert().
func testcapimodule_asserting(fn methNoargs) methNoargs {
	return func(ts *ThreadState, self Value) (res Value) {
		defer testcapimodule_catch(ts, &res)
		return fn(ts, self)
	}
}

// testcapimodule_varargsAsserting is fn, a METH_VARARGS function that uses
// assert().
func testcapimodule_varargsAsserting(fn methVarargs) methVarargs {
	return func(ts *ThreadState, self Value, args *TupleObject) (res Value) {
		defer testcapimodule_catch(ts, &res)
		return fn(ts, self, args)
	}
}

// testcapimodule_ready serializes PyType_Ready of the static types, which
// interpreters with a GIL of their own share (C's type lock).
var testcapimodule_ready sync.Mutex

// testcapimodule_PyType_Ready is PyType_Ready for a static type of a test
// module.
func testcapimodule_PyType_Ready(ts *ThreadState, t *TypeObject) int {
	testcapimodule_ready.Lock()
	defer testcapimodule_ready.Unlock()
	if t.TpFlags&Py_TPFLAGS_READY != 0 {
		return 0
	}
	/* Historically, all static types were immutable. See bpo-43908 */
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
		t.TpFlags |= Py_TPFLAGS_IMMUTABLETYPE
	}
	return type_ready(ts, t)
}

// testcapimodule_lock is a PyThread_type_lock: a lock that any thread may
// release.
type testcapimodule_lock chan struct{}

func testcapimodule_PyThread_allocate_lock() testcapimodule_lock {
	return make(testcapimodule_lock, 1)
}
func (l testcapimodule_lock) acquire() { l <- struct{}{} }
func (l testcapimodule_lock) release() { <-l }

// testcapimodule_PyGILState_Ensure is PyGILState_Ensure in the interpreter
// interp for a thread whose thread state is gilstate, nil for a thread that
// has none. It returns the thread state to use and the state to give to
// testcapimodule_PyGILState_Release: whether the thread state was attached
// before (PyGILState_LOCKED).
func testcapimodule_PyGILState_Ensure(interp *Interpreter, gilstate *ThreadState) (*ThreadState, bool) {
	tcur := gilstate
	if tcur == nil {
		/* Create a new Python thread state for this thread */
		tcur = _PyThreadState_NewBound(interp, _PyThreadState_WHENCE_C_API)
	} else if _PyThreadState_IsAttached(tcur) {
		return tcur, true
	}
	PyEval_RestoreThread(tcur)
	return tcur, false
}

// testcapimodule_PyGILState_Release is PyGILState_Release. fresh is whether
// testcapimodule_PyGILState_Ensure made tstate (C's gilstate_counter is 0).
func testcapimodule_PyGILState_Release(tstate *ThreadState, locked, fresh bool) {
	if fresh {
		PyThreadState_Clear(tstate)
		_PyThreadState_DeleteCurrent(tstate)
	} else if !locked {
		PyEval_SaveThread(tstate)
	}
}

/* --- Modules/_testcapimodule.c ----------------------------------------- */

// Module state
type testcapistate_t struct {
	error Value // _testcapi.error object
}

func get_testcapi_state(ts *ThreadState, module Value) *testcapistate_t {
	return PyModule_GetState(ts, module).(*testcapistate_t)
}

// get_testerror returns the error of the module self.
// orochi: C raises an exception of the state of the module, a class.
func get_testerror(ts *ThreadState, self Value) *TypeObject {
	return asType(get_testcapi_state(ts, self).error)
}

/* Raise _testcapi.error with test_name + ": " + msg, and return NULL. */
func raiseTestError(ts *ThreadState, self Value, test_name string, msg string) Value {
	PyErr_Format(ts, get_testerror(ts, self), "%s: %s", test_name, msg)
	return NULL
}

/* Issue #4701: Check that PyObject_Hash implicitly calls
 *   PyType_Ready if it hasn't already been called
 */
var _HashInheritanceTester_Type = TypeObject{
	TpName:      "hashinheritancetester", /* Name of this type */
	TpBasicsize: 16,                      /* Basic object size */
	TpGetattro:  PyObject_GenericGetAttr,
	TpFlags:     Py_TPFLAGS_DEFAULT,
	TpNew:       PyType_GenericNew,
}

func testcapimodule_pycompilestring(ts *ThreadState, self Value, obj Value) Value {
	if !PyBytes_CheckExact(obj) {
		PyErr_SetString(ts, PyExc_ValueError, "Argument must be a bytes object")
		return NULL
	}
	the_string, ok := PyBytes_AsString(ts, obj)
	if !ok {
		return NULL
	}
	if i := strings.IndexByte(the_string, 0); i >= 0 {
		the_string = the_string[:i] // C's string ends there
	}
	return Py_CompileStringExFlags(ts, []byte(the_string), "<string>", Py_file_input, nil, -1)
}

func testcapimodule_pycompilestringexflags(ts *ThreadState, self Value, args *TupleObject) Value {
	var the_string, filename string
	var start, flags int
	if !PyArg_ParseTuple(ts, args, "ysii", &the_string, &filename, &start, &flags) {
		return NULL
	}
	cf := _PyCompilerFlags_INIT()
	cf.CfFlags = flags
	return Py_CompileStringExFlags(ts, []byte(the_string), filename, start, &cf, -1)
}

func testcapimodule_test_lazy_hash_inheritance(ts *ThreadState, self Value) Value {
	typ := &_HashInheritanceTester_Type

	if typ.TpDict != nil {
		/* The type has already been initialized. This probably means
		   -R is being used. */
		// orochi: or that _testcapi_exec has readied it, as in C.
		return Py_None
	}

	obj := valueOf(&Object{ObType: typ})

	hash := PyObject_Hash(ts, obj)
	if (hash == -1) && PyErr_Occurred(ts) != nil {
		PyErr_Clear(ts)
		PyErr_SetString(ts,
			get_testerror(ts, self),
			"test_lazy_hash_inheritance: could not hash object")
		return NULL
	}

	if typ.TpDict == nil {
		PyErr_SetString(ts,
			get_testerror(ts, self),
			"test_lazy_hash_inheritance: type not initialised by hash()")
		return NULL
	}

	if !isFunc(typ.TpHash, PyType_Type.TpHash) {
		PyErr_SetString(ts,
			get_testerror(ts, self),
			"test_lazy_hash_inheritance: unexpected hash function")
		return NULL
	}

	return Py_None
}

func testcapimodule_return_none(ts *ThreadState, unused any) Value {
	return Py_None
}

func testcapimodule_raise_error(ts *ThreadState, unused any) Value {
	PyErr_SetNone(ts, PyExc_ValueError)
	return NULL
}

func testcapimodule_py_buildvalue(ts *ThreadState, self Value, args *TupleObject) Value {
	var fmt string
	var objs [10]Value
	if !PyArg_ParseTuple(ts, args, "s|OOOOOOOOOO", &fmt,
		&objs[0], &objs[1], &objs[2], &objs[3], &objs[4],
		&objs[5], &objs[6], &objs[7], &objs[8], &objs[9]) {
		return NULL
	}
	for i := 0; i < 10; i++ {
		testcapimodule_NULLABLE(&objs[i])
	}
	return Py_BuildValue(ts, fmt,
		objs[0], objs[1], objs[2], objs[3], objs[4],
		objs[5], objs[6], objs[7], objs[8], objs[9])
}

func testcapimodule_py_buildvalue_ints(ts *ThreadState, self Value, args *TupleObject) Value {
	var fmt string
	var values [10]uint32
	if !PyArg_ParseTuple(ts, args, "s|IIIIIIIIII", &fmt,
		&values[0], &values[1], &values[2], &values[3], &values[4],
		&values[5], &values[6], &values[7], &values[8], &values[9]) {
		return NULL
	}
	return Py_BuildValue(ts, fmt,
		values[0], values[1], values[2], values[3], values[4],
		values[5], values[6], values[7], values[8], values[9])
}

func testcapimodule_buildvalue_N_error(ts *ThreadState, self Value, fmt string) int {
	arg := valueOf(PyList_New(0))
	res := Py_BuildValue(ts, fmt, testcapimodule_return_none, nil, arg)
	if res.IsNULL() {
		return -1
	}

	res = Py_BuildValue(ts, fmt, testcapimodule_raise_error, nil, arg)
	if !res.IsNULL() || PyErr_Occurred(ts) == nil {
		PyErr_Format(ts, get_testerror(ts, self), "test_buildvalue_N: "+
			"Py_BuildValue(\"%s\") didn't complain", fmt)
		return -1
	}
	PyErr_Clear(ts)
	return 0
}

func testcapimodule_test_buildvalue_N(ts *ThreadState, self Value) Value {
	arg := valueOf(PyList_New(0))
	res := Py_BuildValue(ts, "N", arg)
	if res.IsNULL() {
		return NULL
	}
	if !Is(res, arg) {
		return raiseTestError(ts, self, "test_buildvalue_N",
			"Py_BuildValue(\"N\") returned wrong result")
	}

	for _, fmt := range []string{"O&N", "(O&N)", "[O&N]", "{O&N}", "{()O&(())N}"} {
		if testcapimodule_buildvalue_N_error(ts, self, fmt) < 0 {
			return NULL
		}
	}

	return Py_None
}

func testcapimodule_test_buildvalue_p(ts *ThreadState, self Value) Value {
	res := Py_BuildValue(ts, "p", 3)
	if res.IsNULL() {
		return NULL
	}
	if !Is(res, Py_True) {
		return raiseTestError(ts, self, "test_buildvalue_p", "Py_BuildValue(\"p\", 3) returned wrong result")
	}

	res = Py_BuildValue(ts, "p", 0)
	if res.IsNULL() {
		return NULL
	}
	if !Is(res, Py_False) {
		return raiseTestError(ts, self, "test_buildvalue_p", "Py_BuildValue(\"p\", 0) returned wrong result")
	}

	return Py_None
}

func testcapimodule_pyobject_repr_from_null(ts *ThreadState, self Value) Value {
	return PyObject_Repr(ts, NULL)
}

func testcapimodule_pyobject_str_from_null(ts *ThreadState, self Value) Value {
	return PyObject_Str(ts, NULL)
}

func testcapimodule_pyobject_bytes_from_null(ts *ThreadState, self Value) Value {
	return PyObject_Bytes(ts, NULL)
}

func testcapimodule_set_errno(ts *ThreadState, self Value, args *TupleObject) Value {
	var new_errno int

	if !PyArg_ParseTuple(ts, args, "i:set_errno", &new_errno) {
		return NULL
	}

	ts.errno = new_errno
	return Py_None
}

/* test_thread_state spawns a thread of its own, and that thread releases
 * `thread_done` when it's finished.  The driver code has to know when the
 * thread finishes, because the thread uses a PyObject (the callable) that
 * may go away when the driver finishes.  The former lack of this explicit
 * synchronization caused rare segfaults, so rare that they were seen only
 * on a Mac buildbot (although they were possible on any box).
 */
var testcapimodule_thread_done testcapimodule_lock

func testcapimodule__make_call(interp *Interpreter, gilstate *ThreadState, callable Value) bool {
	ts, s := testcapimodule_PyGILState_Ensure(interp, gilstate)
	rc := PyObject_CallNoArgs(ts, callable)
	success := !rc.IsNULL()
	testcapimodule_PyGILState_Release(ts, s, gilstate == nil)
	return success
}

func testcapimodule_test_thread_state(ts *ThreadState, self Value, args *TupleObject) Value {
	var fn Value
	success := true

	if !PyArg_ParseTuple(ts, args, "O:test_thread_state", &fn) {
		return NULL
	}

	if !PyCallable_Check(fn) {
		PyErr_Format(ts, PyExc_TypeError, "'%T' object is not callable", fn)
		return NULL
	}

	testcapimodule_thread_done = testcapimodule_PyThread_allocate_lock()
	thread_done := testcapimodule_thread_done
	thread_done.acquire()
	interp := ts.interp

	/* Same thing, but releases `thread_done` when it returns.  This variant
	 * should be called only from threads spawned by test_thread_state().
	 */
	_make_call_from_thread := func(callable any) {
		testcapimodule__make_call(interp, nil, callable.(Value))
		thread_done.release()
	}

	/* Start a new thread with our callback. */
	PyThread_start_new_thread(_make_call_from_thread, fn)
	/* Make the callback with the thread lock held by this thread */
	success = testcapimodule__make_call(interp, ts, fn) && success
	/* Do it all again, but this time with the thread-lock released */
	PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	success = testcapimodule__make_call(interp, ts, fn) && success
	thread_done.acquire()    /* wait for thread to finish */
	PyEval_RestoreThread(ts) // Py_END_ALLOW_THREADS

	/* And once more with and without a thread
	   XXX - should use a lock and work out exactly what we are trying
	   to test <wink>
	*/
	PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	PyThread_start_new_thread(_make_call_from_thread, fn)
	success = testcapimodule__make_call(interp, ts, fn) && success
	thread_done.acquire()    /* wait for thread to finish */
	PyEval_RestoreThread(ts) // Py_END_ALLOW_THREADS

	/* Release lock we acquired above.  This is required on HP-UX. */
	thread_done.release()

	if !success {
		return NULL
	}
	return Py_None
}

func testcapimodule_gilstate_ensure_release(ts *ThreadState, module Value) Value {
	ts, state := testcapimodule_PyGILState_Ensure(ts.interp, ts)
	testcapimodule_PyGILState_Release(ts, state, false)
	return Py_None
}

var testcapimodule_wait_done testcapimodule_lock

func testcapimodule_wait_for_lock(unused any) {
	wait_done := unused.(testcapimodule_lock)
	wait_done.acquire()
	wait_done.release()
}

// These can be used to test things that care about the existence of another
// thread that the threading module doesn't know about.

func testcapimodule_spawn_pthread_waiter(ts *ThreadState, self Value) Value {
	if testcapimodule_wait_done != nil {
		PyErr_SetString(ts, PyExc_RuntimeError, "thread already running")
		return NULL
	}
	testcapimodule_wait_done = testcapimodule_PyThread_allocate_lock()
	testcapimodule_wait_done.acquire()
	PyThread_start_new_thread(testcapimodule_wait_for_lock, testcapimodule_wait_done)
	return Py_None
}

func testcapimodule_end_spawned_pthread(ts *ThreadState, self Value) Value {
	if testcapimodule_wait_done == nil {
		PyErr_SetString(ts, PyExc_RuntimeError, "call _spawn_pthread_waiter 1st")
		return NULL
	}
	testcapimodule_wait_done.release()
	// orochi: C's thread sets wait_done to NULL when it ends.
	testcapimodule_wait_done = nil
	return Py_None
}

/* test Py_AddPendingCalls using threads */
func testcapimodule__pending_callback(ts *ThreadState, arg any) int {
	/* we assume the argument is callable object to which we own a reference */
	callable := arg.(Value)
	r := PyObject_CallNoArgs(ts, callable)
	if r.IsNULL() {
		return -1
	}
	return 0
}

/* The following requests n callbacks to _pending_callback.  It can be
 * run from any python thread.
 */
func testcapimodule_pending_threadfunc(ts *ThreadState, self Value, arg *TupleObject, kwargs *DictObject) Value {
	kwlist := []string{"callback", "num",
		"blocking", "ensure_added"}
	var callable Value
	var num uint32 = 1
	blocking := 0
	ensure_added := 0
	if !PyArg_ParseTupleAndKeywords(ts, arg, kwargs,
		"O|I$pp:_pending_threadfunc", kwlist,
		&callable, &num, &blocking, &ensure_added) {
		return NULL
	}

	if blocking == 0 {
		PyEval_SaveThread(ts)
	}

	var num_added uint32 = 0
	for ; num_added < num; num_added++ {
		if ensure_added != 0 {
			for Py_AddPendingCall(ts.interp, testcapimodule__pending_callback, callable) < 0 {
			}
		} else {
			if Py_AddPendingCall(ts.interp, testcapimodule__pending_callback, callable) < 0 {
				break
			}
		}
	}

	if blocking == 0 {
		PyEval_RestoreThread(ts)
	}

	/* The callable is decref'ed above in each added _pending_callback(). */
	return PyLong_FromUnsignedLong(uint64(num_added))
}

/* Coverage testing of capsule objects. */

var (
	testcapimodule_capsule_name                  = cstr("capsule name")
	testcapimodule_capsule_pointer               = any("capsule pointer")
	testcapimodule_capsule_context               = any("capsule context")
	testcapimodule_capsule_error                 = ""
	testcapimodule_capsule_destructor_call_count = 0
)

func testcapimodule_capsule_destructor(ts *ThreadState, o Value) {
	testcapimodule_capsule_destructor_call_count++
	if PyCapsule_GetContext(ts, o) != testcapimodule_capsule_context {
		testcapimodule_capsule_error = "context did not match in destructor!"
	} else if !isFunc(PyCapsule_GetDestructor(ts, o), PyCapsule_Destructor(testcapimodule_capsule_destructor)) {
		testcapimodule_capsule_error = "destructor did not match in destructor!  (woah!)"
	} else if PyCapsule_GetName(ts, o) != testcapimodule_capsule_name {
		testcapimodule_capsule_error = "name did not match in destructor!"
	} else if PyCapsule_GetPointer(ts, o, testcapimodule_capsule_name) != testcapimodule_capsule_pointer {
		testcapimodule_capsule_error = "pointer did not match in destructor!"
	}
}

func testcapimodule_test_capsule(ts *ThreadState, self Value) Value {
	type known_capsule struct{ name, module, attribute string }
	known_capsules := []known_capsule{
		{"_socket.CAPI", "_socket", "CAPI"},
		{"_curses._C_API", "_curses", "_C_API"},
		{"datetime.datetime_CAPI", "datetime", "datetime_CAPI"},
	}
	FAIL := func(x string) Value {
		return raiseTestError(ts, self, "test_capsule", x)
	}
	CHECK_DESTRUCTOR := func() bool {
		if testcapimodule_capsule_error != "" {
			FAIL(testcapimodule_capsule_error)
			return false
		} else if testcapimodule_capsule_destructor_call_count == 0 {
			FAIL("destructor not called!")
			return false
		}
		testcapimodule_capsule_destructor_call_count = 0
		return true
	}

	// orochi: the calls of the destructor that C makes with Py_DECREF are
	// left out (see the header).
	object := PyCapsule_New(ts, testcapimodule_capsule_pointer, testcapimodule_capsule_name, testcapimodule_capsule_destructor)
	PyCapsule_SetContext(ts, object, testcapimodule_capsule_context)
	testcapimodule_capsule_destructor(ts, object)
	if !CHECK_DESTRUCTOR() {
		return NULL
	}

	object = PyCapsule_New(ts, &known_capsules[0], cstr("ignored"), nil)
	PyCapsule_SetPointer(ts, object, testcapimodule_capsule_pointer)
	PyCapsule_SetName(ts, object, testcapimodule_capsule_name)
	PyCapsule_SetDestructor(ts, object, testcapimodule_capsule_destructor)
	PyCapsule_SetContext(ts, object, testcapimodule_capsule_context)
	testcapimodule_capsule_destructor(ts, object)
	if !CHECK_DESTRUCTOR() {
		return NULL
	}
	/* intentionally access using the wrong name */
	pointer2 := PyCapsule_GetPointer(ts, object, cstr("the wrong name"))
	if PyErr_Occurred(ts) == nil {
		return FAIL("PyCapsule_GetPointer should have failed but did not!")
	}
	PyErr_Clear(ts)
	if pointer2 != nil {
		if pointer2 == testcapimodule_capsule_pointer {
			return FAIL("PyCapsule_GetPointer should not have" +
				" returned the internal pointer!")
		}
		return FAIL("PyCapsule_GetPointer should have " +
			"returned NULL pointer but did not!")
	}
	PyCapsule_SetDestructor(ts, object, nil)
	if testcapimodule_capsule_destructor_call_count != 0 {
		return FAIL("destructor called when it should not have been!")
	}

	for i := range known_capsules {
		known := &known_capsules[i]
		FAIL := func(x string) Value {
			return FAIL(x + " module: \"" + known.module + "\" attribute: \"" + known.attribute + "\"")
		}

		module := PyImport_ImportModule(ts, known.module)
		if module.IsNULL() {
			PyErr_Clear(ts)
			continue
		}
		pointer := PyCapsule_Import(ts, known.name, 0)
		if pointer == nil {
			return FAIL("PyCapsule_GetPointer returned NULL unexpectedly!")
		}
		object = PyObject_GetAttrString(ts, module, known.attribute)
		if object.IsNULL() {
			return NULL
		}
		pointer2 = PyCapsule_GetPointer(ts, object,
			cstr("weebles wobble but they don't fall down"))
		if PyErr_Occurred(ts) == nil {
			return FAIL("PyCapsule_GetPointer should have failed but did not!")
		}
		PyErr_Clear(ts)
		if pointer2 != nil {
			if pointer2 == pointer {
				return FAIL("PyCapsule_GetPointer should not have" +
					" returned its internal pointer!")
			}
			return FAIL("PyCapsule_GetPointer should have" +
				" returned NULL pointer but did not!")
		}
	}

	return Py_None
}

/* To test that the result of PyCode_NewEmpty has the right members. */
func testcapimodule_code_newempty(ts *ThreadState, self Value, args *TupleObject) Value {
	var filename, funcname string
	var firstlineno int

	if !PyArg_ParseTuple(ts, args, "ssi:code_newempty",
		&filename, &funcname, &firstlineno) {
		return NULL
	}

	co := PyCode_NewEmpty(ts, filename, funcname, firstlineno)
	if co == nil {
		return NULL
	}
	return valueOf(co)
}

func testcapimodule_make_memoryview_from_NULL_pointer(ts *ThreadState, self Value) Value {
	var info Py_buffer
	// orochi: the length, which is that of the memory for
	// PyBuffer_FillInfo, is set after it.
	if PyBuffer_FillInfo(ts, &info, NULL, nil, 1, PyBUF_FULL_RO) < 0 {
		return NULL
	}
	info.Len = 1
	return PyMemoryView_FromBuffer(ts, &info)
}

func testcapimodule_buffer_fill_info(ts *ThreadState, self Value, args *TupleObject) Value {
	var info Py_buffer
	var data string
	var size, readonly, flags int

	if !PyArg_ParseTuple(ts, args, "s#ii:buffer_fill_info",
		&data, &size, &readonly, &flags) {
		return NULL
	}

	if PyBuffer_FillInfo(ts, &info, NULL, []byte(data[:size]), readonly, flags) < 0 {
		return NULL
	}
	return PyMemoryView_FromBuffer(ts, &info)
}

func testcapimodule_test_from_contiguous(ts *ThreadState, self Value) Value {
	data := [9]int32{-1, -1, -1, -1, -1, -1, -1, -1, -1}
	init := [5]int32{0, 1, 2, 3, 4}
	const itemsize = 4 // sizeof(int)
	mem := unsafe.Slice((*byte)(unsafe.Pointer(&data[0])), len(data)*itemsize)
	initmem := unsafe.Slice((*byte)(unsafe.Pointer(&init[0])), len(init)*itemsize)
	shape := []int{5}
	strides := []int{2 * itemsize}
	view := Py_buffer{
		Buf:      mem,
		Len:      5 * itemsize,
		Itemsize: itemsize,
		Readonly: 1,
		Ndim:     1,
		Shape:    shape,
		Strides:  strides,
	}

	PyBuffer_FromContiguous(ts, &view, initmem, view.Len, 'C')
	for i := 0; i < 5; i++ {
		if data[2*i] != int32(i) {
			PyErr_SetString(ts, get_testerror(ts, self),
				"test_from_contiguous: incorrect result")
			return NULL
		}
	}

	view.Buf = mem[8*itemsize:]
	view.Strides[0] = -2 * itemsize

	PyBuffer_FromContiguous(ts, &view, initmem, view.Len, 'C')
	for i := 0; i < 5; i++ {
		if data[8-2*i] != int32(i) {
			PyErr_SetString(ts, get_testerror(ts, self),
				"test_from_contiguous: incorrect result")
			return NULL
		}
	}

	return Py_None
}

func testcapimodule_test_pep3118_obsolete_write_locks(ts *ThreadState, self Value) Value {
	var b, typ Value
	var match bool

	/* PyBuffer_FillInfo() */
	ret := PyBuffer_FillInfo(ts, nil, NULL, make([]byte, 1), 0, PyBUF_SIMPLE)
	match = PyErr_Occurred(ts) != nil && PyErr_ExceptionMatches(ts, PyExc_BufferError)
	PyErr_Clear(ts)
	if ret != -1 || !match {
		goto error
	}

	/* bytesiobuf_getbuffer() */
	typ = PyImport_ImportModuleAttrString(ts,
		"_io",
		"_BytesIOBuffer")
	if typ.IsNULL() {
		return NULL
	}
	b = PyType_GenericAlloc(ts, asType(typ), 0)
	if b.IsNULL() {
		return NULL
	}

	ret = PyObject_GetBuffer(ts, b, nil, PyBUF_SIMPLE)
	match = PyErr_Occurred(ts) != nil && PyErr_ExceptionMatches(ts, PyExc_BufferError)
	PyErr_Clear(ts)
	if ret != -1 || !match {
		goto error
	}

	return Py_None

error:
	PyErr_SetString(ts, get_testerror(ts, self),
		"test_pep3118_obsolete_write_locks: failure")
	return NULL
}

/*
This tests functions that historically supported write locks.  It is

	wrong to call getbuffer() with view==NULL and a compliant getbufferproc
	is entitled to segfault in that case.
*/
func testcapimodule_getbuffer_with_null_view(ts *ThreadState, self Value, obj Value) Value {
	if PyObject_GetBuffer(ts, obj, nil, PyBUF_SIMPLE) < 0 {
		return NULL
	}

	return Py_None
}

/* PyBuffer_SizeFromFormat() */
func testcapimodule_test_PyBuffer_SizeFromFormat(ts *ThreadState, self Value, args *TupleObject) Value {
	var format string

	if !PyArg_ParseTuple(ts, args, "s:test_PyBuffer_SizeFromFormat",
		&format) {
		return NULL
	}

	return testcapimodule_RETURN_INT(ts, PyBuffer_SizeFromFormat(ts, format))
}

/* To run some code in a sub-interpreter. */
func testcapimodule_run_in_subinterp(ts *ThreadState, self Value, args *TupleObject) Value {
	var code string
	/* only initialise 'cflags.cf_flags' to test backwards compatibility */
	cflags := PyCompilerFlags{}

	if !PyArg_ParseTuple(ts, args, "s:run_in_subinterp",
		&code) {
		return NULL
	}

	// orochi: Py_NewInterpreter detaches the thread state of its caller.
	substate := Py_NewInterpreter(ts)
	if substate == nil {
		/* Since no new thread state was created, there is no exception to
		   propagate; raise a fresh one after swapping in the old thread
		   state. */
		PyErr_SetString(ts, PyExc_RuntimeError, "sub-interpreter creation failed")
		return NULL
	}
	r := PyRun_SimpleStringFlags(substate, []byte(code), &cflags)
	Py_EndInterpreter(substate)

	PyThreadState_Swap(nil, ts)

	return PyLong_FromLong(int64(r))
}

var testcapimodule_ml PyMethodDef

func testcapimodule_create_cfunction(ts *ThreadState, self Value) Value {
	return PyCFunction_NewEx(&testcapimodule_ml, self, NULL)
}

func testcapimodule_test_structseq_newtype_doesnt_leak(ts *ThreadState, self Value) Value {
	descr := PyStructSequence_Desc{
		Name: "_testcapi.test_descr",
		Doc:  "This is used to test for memory leaks in NewType",
		Fields: []PyStructSequence_Field{
			{Name: "foo", Doc: "foo value"},
			{Doc: "some hidden value"},
		},
		NInSequence: 1,
	}

	structseq_type := PyStructSequence_NewType(ts, &descr)
	if structseq_type == nil {
		return NULL
	}
	testcapimodule_assert(PyType_Check(typeValue(structseq_type)), "PyType_Check(structseq_type)")
	testcapimodule_assert(PyType_FastSubclass(structseq_type, Py_TPFLAGS_TUPLE_SUBCLASS),
		"PyType_FastSubclass(structseq_type, Py_TPFLAGS_TUPLE_SUBCLASS)")

	return Py_None
}

func testcapimodule_test_structseq_newtype_null_descr_doc(ts *ThreadState, self Value) Value {
	// Test specifically for NULL .doc field.
	descr := PyStructSequence_Desc{Name: "_testcapi.test_descr"}

	structseq_type := PyStructSequence_NewType(ts, &descr)
	testcapimodule_assert(structseq_type != nil, "structseq_type != NULL")
	testcapimodule_assert(PyType_Check(typeValue(structseq_type)), "PyType_Check(structseq_type)")
	testcapimodule_assert(PyType_FastSubclass(structseq_type, Py_TPFLAGS_TUPLE_SUBCLASS),
		"PyType_FastSubclass(structseq_type, Py_TPFLAGS_TUPLE_SUBCLASS)")

	return Py_None
}

type test_c_thread_t struct {
	start_event testcapimodule_lock
	exit_event  testcapimodule_lock
	callback    Value
	interp      *Interpreter
}

func testcapimodule_temporary_c_thread(data any) {
	test_c_thread := data.(*test_c_thread_t)

	test_c_thread.start_event.release()

	/* Allocate a Python thread state for this thread */
	ts, state := testcapimodule_PyGILState_Ensure(test_c_thread.interp, nil)

	res := PyObject_CallNoArgs(ts, test_c_thread.callback)
	test_c_thread.callback = NULL

	if res.IsNULL() {
		PyErr_Print(ts)
	}

	/* Destroy the Python thread state for this thread */
	testcapimodule_PyGILState_Release(ts, state, true)

	test_c_thread.exit_event.release()
}

var testcapimodule_test_c_thread *test_c_thread_t

func testcapimodule_call_in_temporary_c_thread(ts *ThreadState, self Value, args *TupleObject) Value {
	var callback Value
	wait := 1
	if !PyArg_ParseTuple(ts, args, "O|i", &callback, &wait) {
		return NULL
	}

	test_c_thread := &test_c_thread_t{
		start_event: testcapimodule_PyThread_allocate_lock(),
		exit_event:  testcapimodule_PyThread_allocate_lock(),
		callback:    callback,
		interp:      ts.interp,
	}
	testcapimodule_test_c_thread = test_c_thread

	test_c_thread.start_event.acquire()
	test_c_thread.exit_event.acquire()

	PyThread_start_new_thread(testcapimodule_temporary_c_thread, test_c_thread)

	test_c_thread.start_event.acquire()
	test_c_thread.start_event.release()

	if wait == 0 {
		return Py_None
	}

	testcapimodule_join(ts, test_c_thread)
	return Py_None
}

// testcapimodule_join waits for the end of the thread of test_c_thread.
func testcapimodule_join(ts *ThreadState, test_c_thread *test_c_thread_t) {
	PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	test_c_thread.exit_event.acquire()
	test_c_thread.exit_event.release()
	PyEval_RestoreThread(ts) // Py_END_ALLOW_THREADS
	testcapimodule_test_c_thread = nil
}

func testcapimodule_join_temporary_c_thread(ts *ThreadState, self Value) Value {
	testcapimodule_join(ts, testcapimodule_test_c_thread)
	return Py_None
}

/* marshal */

// testcapimodule_fopen is Py_fopen, with the exception of a failure set.
func testcapimodule_fopen(ts *ThreadState, filename Value, mode string) *os.File {
	fp, _ := Py_fopen(ts, filename, mode)
	return fp
}

func testcapimodule_pymarshal_write_long_to_file(ts *ThreadState, self Value, args *TupleObject) Value {
	var value int64
	var filename Value
	var version int

	if !PyArg_ParseTuple(ts, args, "lOi:pymarshal_write_long_to_file",
		&value, &filename, &version) {
		return NULL
	}

	fp := testcapimodule_fopen(ts, filename, "wb")
	if fp == nil {
		return NULL
	}
	defer fp.Close()

	PyMarshal_WriteLongToFile(value, fp, version)
	testcapimodule_assert(PyErr_Occurred(ts) == nil, "!PyErr_Occurred()")

	return Py_None
}

func testcapimodule_pymarshal_write_object_to_file(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, filename Value
	var version int

	if !PyArg_ParseTuple(ts, args, "OOi:pymarshal_write_object_to_file",
		&obj, &filename, &version) {
		return NULL
	}

	fp := testcapimodule_fopen(ts, filename, "wb")
	if fp == nil {
		return NULL
	}
	defer fp.Close()

	PyMarshal_WriteObjectToFile(ts, obj, fp, version)
	testcapimodule_assert(PyErr_Occurred(ts) == nil, "!PyErr_Occurred()")

	return Py_None
}

// testcapimodule_marshal_read is what the functions pymarshal_read_* do:
// name is the function's, and read returns the value that it reads.
func testcapimodule_marshal_read(name string, read func(ts *ThreadState, fp *os.File) Value) methVarargs {
	return func(ts *ThreadState, self Value, args *TupleObject) Value {
		var filename Value

		if !PyArg_ParseTuple(ts, args, "O:"+name, &filename) {
			return NULL
		}

		fp := testcapimodule_fopen(ts, filename, "rb")
		if fp == nil {
			return NULL
		}
		defer fp.Close()

		value := read(ts, fp)
		pos, err := fp.Seek(0, 1) // ftell(fp)
		if err != nil {
			pos = -1
		}

		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return Py_BuildValue(ts, "Nl", value, pos)
	}
}

func testcapimodule_return_null_without_error(ts *ThreadState, self Value) Value {
	/* invalid call: return NULL without setting an error,
	 * _Py_CheckFunctionResult() must detect such bug at runtime. */
	PyErr_Clear(ts)
	return NULL
}

func testcapimodule_return_result_with_error(ts *ThreadState, self Value) Value {
	/* invalid call: return a result with an error set,
	 * _Py_CheckFunctionResult() must detect such bug at runtime. */
	PyErr_SetNone(ts, PyExc_ValueError)
	return Py_None
}

func testcapimodule_getitem_with_error(ts *ThreadState, self Value, args *TupleObject) Value {
	var mapv, key Value
	if !PyArg_ParseTuple(ts, args, "OO", &mapv, &key) {
		return NULL
	}

	PyErr_SetString(ts, PyExc_ValueError, "bug")
	return PyObject_GetItem(ts, mapv, key)
}

func testcapimodule_raise_SIGINT_then_send_None(ts *ThreadState, self Value, args *TupleObject) Value {
	var gen Value

	if !PyArg_ParseTuple(ts, args, "O", &gen) {
		return NULL
	}

	/* This is used in a test to check what happens if a signal arrives just
	   as we're in the process of entering a yield from chain (see
	   bpo-30039).

	   Needs to be done in C, because:
	   - we don't have a Python wrapper for raise()
	   - we need to make sure that the Python-level signal handler doesn't run
	     *before* we enter the generator frame, which is impossible in Python
	     because we check for signals before every bytecode operation.
	*/
	raise(ts, 2) // SIGINT
	return PyObject_CallMethodObjArgs(ts, gen, PyUnicode_FromString("send"), Py_None)
}

func testcapimodule_py_w_stopcode(ts *ThreadState, self Value, args *TupleObject) Value {
	var sig int
	if !PyArg_ParseTuple(ts, args, "i", &sig) {
		return NULL
	}
	status := sig<<8 | 0x7f // W_STOPCODE(sig)
	return PyLong_FromLong(int64(status))
}

/*
def bad_get(self, obj, cls):

	cls()
	return repr(self)
*/
func testcapimodule_bad_get(ts *ThreadState, module Value, args *TupleObject) Value {
	var self, obj, cls Value
	if !PyArg_ParseTuple(ts, args, "OOO", &self, &obj, &cls) {
		return NULL
	}

	res := PyObject_CallNoArgs(ts, cls)
	if res.IsNULL() {
		return NULL
	}

	return PyObject_Repr(ts, self)
}

/* Functions for testing C calling conventions (METH_*) are named meth_*,
 * e.g. "meth_varargs" for METH_VARARGS.
 *
 * They all return a tuple of their C-level arguments, with None instead
 * of NULL and Python tuples instead of C arrays.
 */

func testcapimodule__null_to_none(obj Value) Value {
	if obj.IsNULL() {
		return Py_None
	}
	return obj
}

func testcapimodule_meth_varargs(ts *ThreadState, self Value, args *TupleObject) Value {
	return Py_BuildValue(ts, "NO", testcapimodule__null_to_none(self), args.value())
}

func testcapimodule_meth_varargs_keywords(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	kw := Py_None
	if kwargs != nil {
		kw = kwargs.value()
	}
	return Py_BuildValue(ts, "NON", testcapimodule__null_to_none(self), args.value(), kw)
}

func testcapimodule_meth_o(ts *ThreadState, self Value, obj Value) Value {
	return Py_BuildValue(ts, "NO", testcapimodule__null_to_none(self), obj)
}

func testcapimodule_meth_noargs(ts *ThreadState, self Value) Value {
	return testcapimodule__null_to_none(self)
}

func testcapimodule__fastcall_to_tuple(args []Value) Value {
	return _PyTuple_FromArray(args).value()
}

func testcapimodule_meth_fastcall(ts *ThreadState, self Value, args []Value) Value {
	return Py_BuildValue(ts,
		"NN", testcapimodule__null_to_none(self), testcapimodule__fastcall_to_tuple(args),
	)
}

func testcapimodule_meth_fastcall_keywords(ts *ThreadState, self Value, args []Value, kwargs *TupleObject) Value {
	nargs := len(args)
	if kwargs != nil {
		nargs -= len(kwargs.ObItem)
	}
	pyargs := testcapimodule__fastcall_to_tuple(args[:nargs])
	pykwargs := PyObject_Vectorcall(ts, typeValue(&PyDict_Type),
		args[nargs:], kwargs)
	return Py_BuildValue(ts, "NNN", testcapimodule__null_to_none(self), pyargs, pykwargs)
}

func testcapimodule_test_pycfunction_call(ts *ThreadState, module Value, args *TupleObject) Value {
	// Function removed in the Python 3.13 API but was kept in the stable ABI.
	// orochi: PyCFunction_Call is PyObject_Call.
	var fn, pos_args, kwargs Value
	if !PyArg_ParseTuple(ts, args, "OO!|O!", &fn, &PyTuple_Type, &pos_args, &PyDict_Type, &kwargs) {
		return NULL
	}
	var kw *DictObject
	if !kwargs.IsNULL() {
		kw = asDict(kwargs)
	}
	return PyObject_Call(ts, fn, asTuple(pos_args), kw)
}

func testcapimodule_pynumber_tobase(ts *ThreadState, module Value, args *TupleObject) Value {
	var obj Value
	var base int
	if !PyArg_ParseTuple(ts, args, "Oi:pynumber_tobase",
		&obj, &base) {
		return NULL
	}
	return PyNumber_ToBase(ts, obj, base)
}

/* We only use 2 in test_capi/test_misc.py. */
const NUM_BASIC_STATIC_TYPES = 2

var BasicStaticTypes = [NUM_BASIC_STATIC_TYPES]TypeObject{
	{TpName: "BasicStaticType", TpBasicsize: 16},
	{TpName: "BasicStaticType", TpBasicsize: 16},
}

var num_basic_static_types_used = 0

func testcapimodule_get_basic_static_type(ts *ThreadState, self Value, args *TupleObject) Value {
	var base Value
	if !PyArg_ParseTuple(ts, args, "|O", &base) {
		return NULL
	}
	testcapimodule_assert(base.IsNULL() || PyType_Check(base), "base == NULL || PyType_Check(base)")

	if num_basic_static_types_used >= NUM_BASIC_STATIC_TYPES {
		PyErr_SetString(ts, PyExc_RuntimeError, "no more available basic static types")
		return NULL
	}
	cls := &BasicStaticTypes[num_basic_static_types_used]
	num_basic_static_types_used++

	if !base.IsNULL() {
		cls.TpBases = asTuple(PyTuple_Pack(base))
		cls.TpBase = asType(base)
	}
	if testcapimodule_PyType_Ready(ts, cls) < 0 {
		return NULL
	}
	return typeValue(cls)
}

// Test PyThreadState C API
// orochi: without PyThreadState_Get and PyThreadState_GetUnchecked.
func testcapimodule_test_tstate_capi(ts *ThreadState, self Value) Value {
	tstate := ts

	// PyThreadState_EnterTracing(), PyThreadState_LeaveTracing()
	tstate.tracing++
	tstate.tracing--

	// PyThreadState_GetDict()
	dict := PyThreadState_GetDict(tstate)
	// PyThreadState_GetDict() API can return NULL if PyDict_New() fails,
	// but it should not occur in practice.
	testcapimodule_assert(!dict.IsNULL(), "dict != NULL")
	testcapimodule_assert(PyDict_Check(dict), "PyDict_Check(dict)")

	// PyThreadState_GetInterpreter()
	interp := PyThreadState_GetInterpreter(tstate)
	testcapimodule_assert(interp != nil, "interp != NULL")

	// PyThreadState_GetFrame()
	frame := PyThreadState_GetFrame(tstate)
	testcapimodule_assert(frame != nil, "frame != NULL")
	testcapimodule_assert(PyFrame_Check(valueOf(frame)), "PyFrame_Check(frame)")

	// PyThreadState_GetID()
	id := PyThreadState_GetID(tstate)
	testcapimodule_assert(id >= 1, "id >= 1")

	return Py_None
}

func testcapimodule_gen_get_code(ts *ThreadState, self Value, gen Value) Value {
	if !PyGen_Check(gen) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a generator object")
		return NULL
	}
	return valueOf(PyGen_GetCode(cast[PyGenObject](gen.O)))
}

func testcapimodule_eval_eval_code_ex(ts *ThreadState, mod Value, pos_args *TupleObject) Value {
	var code, globals, locals, args, kwargs, defaults, kw_defaults, closure Value

	if !PyArg_ParseTuple(ts, pos_args,
		"OO|OO!O!O!OO:eval_code_ex",
		&code,
		&globals,
		&locals,
		&PyTuple_Type, &args,
		&PyDict_Type, &kwargs,
		&PyTuple_Type, &defaults,
		&kw_defaults,
		&closure) {
		return NULL
	}

	testcapimodule_NULLABLE(&code)
	testcapimodule_NULLABLE(&globals)
	testcapimodule_NULLABLE(&locals)
	testcapimodule_NULLABLE(&kw_defaults)
	testcapimodule_NULLABLE(&closure)

	var c_args []Value
	if !args.IsNULL() {
		c_args = asTuple(args).ObItem
	}

	var c_kwargs []Value
	if !kwargs.IsNULL() {
		pos := 0
		var key, value Value
		for PyDict_Next(kwargs, &pos, &key, &value) {
			c_kwargs = append(c_kwargs, key, value)
		}
		/* XXX This is broken if the caller deletes dict items! */
	}

	var c_defaults []Value
	if !defaults.IsNULL() {
		c_defaults = asTuple(defaults).ObItem
	}

	var c_globals *DictObject
	if !globals.IsNULL() {
		c_globals = asDict(globals)
	}

	return PyEval_EvalCodeEx(ts,
		code,
		c_globals,
		locals,
		c_args,
		c_kwargs,
		c_defaults,
		kw_defaults,
		closure,
	)
}

func testcapimodule_get_feature_macros(ts *ThreadState, self Value) Value {
	result := PyDict_New()
	// _testcapi_feature_macros.inc
	for _, m := range []struct {
		name string
		def  bool
	}{
		{"HAVE_FORK", runtime.GOOS != "windows"},
		{"MS_WINDOWS", runtime.GOOS == "windows"},
		{"PY_HAVE_THREAD_NATIVE_ID", true},
		{"Py_REF_DEBUG", false},
		{"Py_TRACE_REFS", false},
		{"USE_STACKCHECK", false},
	} {
		if PyDict_SetItemString(ts, result, m.name, PyBool_FromLong(m.def)) != 0 {
			return NULL
		}
	}
	return result
}

func testcapimodule_test_code_api(ts *ThreadState, self Value) Value {
	co := PyCode_NewEmpty(ts, "_testcapi", "dummy", 1)
	if co == nil {
		return NULL
	}
	/* co_code */
	{
		co_code := marshal_code_bytes(co) // PyCode_GetCode(co)
		if co_code.IsNULL() {
			return NULL
		}
		testcapimodule_assert(PyBytes_CheckExact(co_code), "PyBytes_CheckExact(co_code)")
		if PyObject_Length(ts, co_code) == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "empty co_code")
			return NULL
		}
	}
	for _, c := range []struct {
		name string
		get  func(co *PyCodeObject) Value
	}{
		{"co_varnames", _PyCode_GetVarnames},
		{"co_cellvars", _PyCode_GetCellvars},
		{"co_freevars", _PyCode_GetFreevars},
	} {
		v := c.get(co)
		if v.IsNULL() {
			return NULL
		}
		if !PyTuple_CheckExact(v) {
			PyErr_SetString(ts, PyExc_TypeError, c.name+" not tuple")
			return NULL
		}
		if PyTuple_GET_SIZE(asTuple(v)) != 0 {
			PyErr_SetString(ts, PyExc_ValueError, "non-empty "+c.name)
			return NULL
		}
	}
	return Py_None
}

// testcapimodule_Py_tracefunc is Py_tracefunc.
type testcapimodule_Py_tracefunc = func(ts *ThreadState, obj Value, f *PyFrameObject, what int, arg Value) int

// testcapimodule_PyEval_SetTrace is PyEval_SetTrace.
//
// orochi: the trace function of a thread state is an object that is called
// with a frame, the name of the event and an argument
// (legacy_tracing.go), and the events of a frame other than its call go
// to its f_trace. So fn becomes such an object, a built-in function that
// calls fn and returns itself, and the frames that run now get it as their
// f_trace, as C calls fn for their events too. sys.gettrace() returns the
// built-in function, where C's returns obj.
func testcapimodule_PyEval_SetTrace(ts *ThreadState, fn testcapimodule_Py_tracefunc, obj Value) int {
	var callback Value
	callback = PyCFunction_NewEx(&PyMethodDef{
		MlName: "tracefunc",
		MlMeth: methFastcall(func(ts *ThreadState, self Value, args []Value) Value {
			frame := cast[PyFrameObject](args[0].O)
			if !Is(ts.traceObj, callback) {
				// The trace function has changed since frame got this one.
				frame.fTrace = valueRef{}
				return Py_None
			}
			for what := PyTrace_CALL; what <= PyTrace_OPCODE; what++ {
				if Is(legacyWhatString(ts, what), args[1]) {
					if fn(ts, self, frame, what, args[2]) != 0 {
						return NULL
					}
				}
			}
			return callback
		}),
		MlFlags: METH_FASTCALL,
	}, obj, NULL)
	if _PyEval_SetTrace(ts, callback) < 0 {
		return -1
	}
	for f := PyThreadState_GetFrame(ts); f != nil; f = PyFrame_GetBack(f) {
		f.fTrace = valueRefOf(callback)
	}
	return 0
}

func testcapimodule_record_func(ts *ThreadState, obj Value, f *PyFrameObject, what int, arg Value) int {
	what_obj := PyLong_FromLong(int64(what))
	line := PyFrame_GetLineNumber(f)
	line_obj := PyLong_FromLong(int64(line))
	tuple := PyTuple_Pack(what_obj, line_obj, arg)
	if PyList_Append(ts, obj, tuple) != 0 {
		return -1
	}
	return 0
}

func testcapimodule_settrace_to_record(ts *ThreadState, self Value, list Value) Value {
	if !PyList_Check(list) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a list")
		return NULL
	}
	if testcapimodule_PyEval_SetTrace(ts, testcapimodule_record_func, list) < 0 {
		return NULL
	}
	return Py_None
}

func testcapimodule_error_func(ts *ThreadState, obj Value, f *PyFrameObject, what int, arg Value) int {
	/* Only raise if list is empty, otherwise append None
	 * This ensures that we only raise once */
	if PyList_GET_SIZE(asList(obj)) != 0 {
		return 0
	}
	if PyList_Append(ts, obj, Py_None) != 0 {
		return -1
	}
	PyErr_SetString(ts, PyExc_Exception, "an exception")
	return -1
}

func testcapimodule_settrace_to_error(ts *ThreadState, self Value, list Value) Value {
	if !PyList_Check(list) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a list")
		return NULL
	}
	if testcapimodule_PyEval_SetTrace(ts, testcapimodule_error_func, list) < 0 {
		return NULL
	}
	return Py_None
}

// orochi: without the checks of a dead reference, whose object Go's
// collector frees at some later time.
func testcapimodule_test_weakref_capi(ts *ThreadState, module Value) Value {
	assert := testcapimodule_assert

	// Create a new heap type, create an instance of this type, and delete the
	// type. This object supports weak references.
	new_type := PyObject_CallFunctionObjArgs(ts, typeValue(&PyType_Type),
		PyUnicode_FromString("TypeName"), emptyTuple.value(), PyDict_New())
	if new_type.IsNULL() {
		return NULL
	}
	obj := PyObject_CallNoArgs(ts, new_type)
	if obj.IsNULL() {
		return NULL
	}

	// test PyWeakref_NewRef(), reference is alive
	weakref := PyWeakref_NewRef(ts, obj, NULL)
	if weakref.IsNULL() {
		return NULL
	}

	// test PyWeakref_Check(), valid weakref object
	assert(PyWeakref_Check(weakref), "PyWeakref_Check(weakref)")
	assert(PyWeakref_CheckRefExact(weakref), "PyWeakref_CheckRefExact(weakref)")

	// test PyWeakref_GetRef(), reference is alive
	ref := testcapimodule_UNINITIALIZED_PTR
	assert(PyWeakref_GetRef(ts, weakref, &ref) == 1, "PyWeakref_GetRef(weakref, &ref) == 1")
	assert(Is(ref, obj), "ref == obj")
	assert(PyWeakref_IsDead(ts, weakref) == 0, "!PyWeakref_IsDead(weakref)")

	// test PyWeakref_GetObject(), reference is alive
	ref = PyWeakref_GetObject(ts, weakref) // borrowed ref
	assert(Is(ref, obj), "ref == obj")

	// test PyWeakref_Check(), not a weakref object
	invalid_weakref := Py_None
	assert(!PyWeakref_Check(invalid_weakref), "!PyWeakref_Check(invalid_weakref)")
	assert(!PyWeakref_CheckRefExact(invalid_weakref), "!PyWeakref_CheckRefExact(invalid_weakref)")

	// test PyWeakref_GetRef(), invalid type
	assert(PyErr_Occurred(ts) == nil, "!PyErr_Occurred()")
	ref = testcapimodule_UNINITIALIZED_PTR
	assert(PyWeakref_GetRef(ts, invalid_weakref, &ref) == -1, "PyWeakref_GetRef(invalid_weakref, &ref) == -1")
	assert(PyErr_ExceptionMatches(ts, PyExc_TypeError), "PyErr_ExceptionMatches(PyExc_TypeError)")
	PyErr_Clear(ts)
	assert(ref.IsNULL(), "ref == NULL")

	// test PyWeakRef_IsDead(), invalid type
	assert(PyErr_Occurred(ts) == nil, "!PyErr_Occurred()")
	assert(PyWeakref_IsDead(ts, invalid_weakref) == -1, "PyWeakref_IsDead(invalid_weakref) == -1")
	assert(PyErr_ExceptionMatches(ts, PyExc_TypeError), "PyErr_ExceptionMatches(PyExc_TypeError)")
	PyErr_Clear(ts)

	// test PyWeakref_GetObject(), invalid type
	assert(PyWeakref_GetObject(ts, invalid_weakref).IsNULL(), "PyWeakref_GetObject(invalid_weakref) == NULL")
	assert(PyErr_ExceptionMatches(ts, PyExc_SystemError), "PyErr_ExceptionMatches(PyExc_SystemError)")
	PyErr_Clear(ts)

	// test PyWeakref_GetRef(NULL)
	ref = testcapimodule_UNINITIALIZED_PTR
	assert(PyWeakref_GetRef(ts, NULL, &ref) == -1, "PyWeakref_GetRef(NULL, &ref) == -1")
	assert(PyErr_ExceptionMatches(ts, PyExc_SystemError), "PyErr_ExceptionMatches(PyExc_SystemError)")
	assert(ref.IsNULL(), "ref == NULL")
	PyErr_Clear(ts)

	// test PyWeakref_IsDead(NULL)
	assert(PyWeakref_IsDead(ts, NULL) == -1, "PyWeakref_IsDead(NULL) == -1")
	assert(PyErr_ExceptionMatches(ts, PyExc_SystemError), "PyErr_ExceptionMatches(PyExc_SystemError)")
	PyErr_Clear(ts)

	// test PyWeakref_GetObject(NULL)
	assert(PyWeakref_GetObject(ts, NULL).IsNULL(), "PyWeakref_GetObject(NULL) == NULL")
	assert(PyErr_ExceptionMatches(ts, PyExc_SystemError), "PyErr_ExceptionMatches(PyExc_SystemError)")
	PyErr_Clear(ts)

	return Py_None
}

func testcapimodule_function_set_warning(ts *ThreadState, module Value) Value {
	if PyErr_WarnEx(ts, PyExc_RuntimeWarning, "Testing PyErr_WarnEx", 2) != 0 {
		return NULL
	}
	return Py_None
}

// Tests that finalization does not trigger pthread cleanup.
//
// Must be called with a single nullary callable function that should block
// (with GIL released) until finalization is in progress.
//
// orochi: a thread that would hang ends instead (PyThread_hang_thread),
// without returning here.
func testcapimodule_finalize_thread_hang(ts *ThreadState, self Value, callback Value) Value {
	PyObject_CallNoArgs(ts, callback)
	// Should not reach here.
	Py_FatalError("thread unexpectedly did not hang")
	return Py_None
}

type testcapimodule_atexit_data struct {
	called int
	interp *Interpreter
}

func testcapimodule_atexit_callback(ts *ThreadState, data any) {
	at_data := data.(*testcapimodule_atexit_data)
	// Ensure that the callback is from the same interpreter
	testcapimodule_assert(ts.interp == at_data.interp, "PyInterpreterState_Get() == at_data->interp")
	at_data.called++
}

func testcapimodule_test_atexit(ts *ThreadState, self Value) Value {
	oldts := ts
	tstate := Py_NewInterpreter(ts)

	data := testcapimodule_atexit_data{interp: tstate.interp}

	amount := 10
	for i := 0; i < amount; i++ {
		res := PyUnstable_AtExit(tstate, tstate.interp, testcapimodule_atexit_callback, &data)
		if res < 0 {
			Py_EndInterpreter(tstate)
			PyThreadState_Swap(nil, oldts)
			PyErr_SetString(ts, PyExc_RuntimeError, "atexit callback failed")
			return NULL
		}
	}

	Py_EndInterpreter(tstate)
	PyThreadState_Swap(nil, oldts)

	if data.called != amount {
		PyErr_SetString(ts, PyExc_RuntimeError, "atexit callback not called")
		return NULL
	}
	return Py_None
}

func testcapimodule_code_offset_to_line(ts *ThreadState, self Value, args []Value) Value {
	if len(args) != 2 {
		PyErr_SetString(ts, PyExc_TypeError, "code_offset_to_line takes 2 arguments")
		return NULL
	}
	var offset int32
	if PyLong_AsInt32(ts, args[1], &offset) < 0 {
		return NULL
	}
	if !PyCode_Check(args[0]) {
		PyErr_SetString(ts, PyExc_TypeError, "first arg must be a code object")
		return NULL
	}
	return PyLong_FromInt32(int32(PyCode_Addr2Line(asCode(args[0]), int(offset))))
}

// testcapimodule_meth_methods are the functions meth_* with the flags of
// the methods of a class (0, METH_CLASS or METH_STATIC).
func testcapimodule_meth_methods(flags int) []PyMethodDef {
	return []PyMethodDef{
		{MlName: "meth_varargs", MlMeth: methVarargs(testcapimodule_meth_varargs), MlFlags: METH_VARARGS | flags},
		{MlName: "meth_varargs_keywords", MlMeth: methVarargsKw(testcapimodule_meth_varargs_keywords), MlFlags: METH_VARARGS | METH_KEYWORDS | flags},
		{MlName: "meth_o", MlMeth: methO(testcapimodule_meth_o), MlFlags: METH_O | flags},
		{MlName: "meth_noargs", MlMeth: methNoargs(testcapimodule_meth_noargs), MlFlags: METH_NOARGS | flags},
		{MlName: "meth_fastcall", MlMeth: methFastcall(testcapimodule_meth_fastcall), MlFlags: METH_FASTCALL | flags},
		{MlName: "meth_fastcall_keywords", MlMeth: methFastcallKw(testcapimodule_meth_fastcall_keywords), MlFlags: METH_FASTCALL | METH_KEYWORDS | flags},
	}
}

// testcapimodule_TestMethods returns TestMethods of the C file.
func testcapimodule_TestMethods() []PyMethodDef {
	noargs := func(name string, fn methNoargs) PyMethodDef {
		return PyMethodDef{MlName: name, MlMeth: fn, MlFlags: METH_NOARGS}
	}
	o := func(name string, fn methO) PyMethodDef {
		return PyMethodDef{MlName: name, MlMeth: fn, MlFlags: METH_O}
	}
	varargs := func(name string, fn methVarargs) PyMethodDef {
		return PyMethodDef{MlName: name, MlMeth: fn, MlFlags: METH_VARARGS}
	}
	marshal_read := func(name string, read func(ts *ThreadState, fp *os.File) Value) PyMethodDef {
		return varargs(name, testcapimodule_marshal_read(name, read))
	}
	methods := []PyMethodDef{
		varargs("set_errno", testcapimodule_set_errno),
		noargs("test_lazy_hash_inheritance", testcapimodule_test_lazy_hash_inheritance),
		noargs("test_structseq_newtype_doesnt_leak",
			testcapimodule_asserting(testcapimodule_test_structseq_newtype_doesnt_leak)),
		noargs("test_structseq_newtype_null_descr_doc",
			testcapimodule_asserting(testcapimodule_test_structseq_newtype_null_descr_doc)),
		noargs("pyobject_repr_from_null", testcapimodule_pyobject_repr_from_null),
		noargs("pyobject_str_from_null", testcapimodule_pyobject_str_from_null),
		noargs("pyobject_bytes_from_null", testcapimodule_pyobject_bytes_from_null),
		noargs("test_capsule", testcapimodule_test_capsule),
		noargs("test_from_contiguous", testcapimodule_test_from_contiguous),
		o("getbuffer_with_null_view", testcapimodule_getbuffer_with_null_view),
		varargs("PyBuffer_SizeFromFormat", testcapimodule_varargsAsserting(testcapimodule_test_PyBuffer_SizeFromFormat)),
		varargs("py_buildvalue", testcapimodule_py_buildvalue),
		varargs("py_buildvalue_ints", testcapimodule_py_buildvalue_ints),
		noargs("test_buildvalue_N", testcapimodule_test_buildvalue_N),
		noargs("test_buildvalue_p", testcapimodule_test_buildvalue_p),
		varargs("_test_thread_state", testcapimodule_test_thread_state),
		noargs("gilstate_ensure_release", testcapimodule_gilstate_ensure_release),
		{MlName: "_pending_threadfunc", MlMeth: methVarargsKw(testcapimodule_pending_threadfunc),
			MlFlags: METH_VARARGS | METH_KEYWORDS},
		varargs("code_newempty", testcapimodule_code_newempty),
		varargs("eval_code_ex", testcapimodule_eval_eval_code_ex),
		noargs("create_managed_weakref_nogc_type", testcapimodule_create_managed_weakref_nogc_type),
		noargs("make_memoryview_from_NULL_pointer", testcapimodule_make_memoryview_from_NULL_pointer),
		varargs("buffer_fill_info", testcapimodule_buffer_fill_info),
		varargs("run_in_subinterp", testcapimodule_run_in_subinterp),
		noargs("create_cfunction", testcapimodule_create_cfunction),
		{MlName: "call_in_temporary_c_thread", MlMeth: methVarargs(testcapimodule_call_in_temporary_c_thread),
			MlFlags: METH_VARARGS, MlDoc: "set_error_class(error_class) -> None"},
		noargs("join_temporary_c_thread", testcapimodule_join_temporary_c_thread),
		varargs("pymarshal_write_long_to_file",
			testcapimodule_varargsAsserting(testcapimodule_pymarshal_write_long_to_file)),
		varargs("pymarshal_write_object_to_file",
			testcapimodule_varargsAsserting(testcapimodule_pymarshal_write_object_to_file)),
		marshal_read("pymarshal_read_short_from_file", func(ts *ThreadState, fp *os.File) Value {
			return PyLong_FromLong(int64(PyMarshal_ReadShortFromFile(ts, fp)))
		}),
		marshal_read("pymarshal_read_long_from_file", func(ts *ThreadState, fp *os.File) Value {
			return PyLong_FromLong(PyMarshal_ReadLongFromFile(ts, fp))
		}),
		marshal_read("pymarshal_read_last_object_from_file", func(ts *ThreadState, fp *os.File) Value {
			return PyMarshal_ReadLastObjectFromFile(ts, fp)
		}),
		marshal_read("pymarshal_read_object_from_file", func(ts *ThreadState, fp *os.File) Value {
			return PyMarshal_ReadObjectFromFile(ts, fp)
		}),
		noargs("return_null_without_error", testcapimodule_return_null_without_error),
		noargs("return_result_with_error", testcapimodule_return_result_with_error),
		varargs("getitem_with_error", testcapimodule_getitem_with_error),
		o("Py_CompileString", testcapimodule_pycompilestring),
		varargs("Py_CompileStringExFlags", testcapimodule_pycompilestringexflags),
		varargs("raise_SIGINT_then_send_None", testcapimodule_raise_SIGINT_then_send_None),
		varargs("bad_get", testcapimodule_bad_get),
	}
	methods = append(methods, testcapimodule_meth_methods(0)...)
	methods = append(methods,
		varargs("pycfunction_call", testcapimodule_test_pycfunction_call),
		varargs("pynumber_tobase", testcapimodule_pynumber_tobase),
		varargs("get_basic_static_type", testcapimodule_varargsAsserting(testcapimodule_get_basic_static_type)),
		noargs("test_tstate_capi", testcapimodule_asserting(testcapimodule_test_tstate_capi)),
		o("gen_get_code", testcapimodule_gen_get_code),
		noargs("get_feature_macros", testcapimodule_get_feature_macros),
		noargs("test_code_api", testcapimodule_asserting(testcapimodule_test_code_api)),
		o("settrace_to_error", testcapimodule_settrace_to_error),
		o("settrace_to_record", testcapimodule_settrace_to_record),
		noargs("test_weakref_capi", testcapimodule_asserting(testcapimodule_test_weakref_capi)),
		noargs("function_set_warning", testcapimodule_function_set_warning),
		o("finalize_thread_hang", testcapimodule_finalize_thread_hang),
		noargs("test_atexit", testcapimodule_asserting(testcapimodule_test_atexit)),
		PyMethodDef{MlName: "code_offset_to_line", MlMeth: methFastcall(testcapimodule_code_offset_to_line), MlFlags: METH_FASTCALL},
	)
	if runtime.GOOS != "windows" {
		methods = append(methods,
			noargs("_spawn_pthread_waiter", testcapimodule_spawn_pthread_waiter),
			noargs("_end_spawned_pthread", testcapimodule_end_spawned_pthread),
			varargs("W_STOPCODE", testcapimodule_py_w_stopcode),
		)
	}
	if runtime.GOOS == "linux" {
		methods = append(methods,
			noargs("test_pep3118_obsolete_write_locks", testcapimodule_test_pep3118_obsolete_write_locks))
	}
	return methods
}

func matmulType_matmul(ts *ThreadState, self Value, other Value) Value {
	return Py_BuildValue(ts, "(sOO)", "matmul", self, other)
}

func matmulType_imatmul(ts *ThreadState, self Value, other Value) Value {
	return Py_BuildValue(ts, "(sOO)", "imatmul", self, other)
}

var matmulType = TypeObject{
	TpName:      "matmulType",
	TpBasicsize: 16, /* tp_basicsize */
	TypeSlots: &TypeSlots{
		PyNumberMethods: PyNumberMethods{
			NbMatrixMultiply:        matmulType_matmul,  /* nb_matrix_multiply */
			NbInplaceMatrixMultiply: matmulType_imatmul, /* nb_matrix_inplace_multiply */
		},
	},
	TpGetattro: PyObject_GenericGetAttr, /* tp_getattro */
	TpSetattro: PyObject_GenericSetAttr, /* tp_setattro */
	TpDoc:      "C level type with matrix operations defined",
	TpNew:      PyType_GenericNew, /* tp_new */
}

func ipowType_ipow(ts *ThreadState, self Value, other Value, mod Value) Value {
	return PyTuple_Pack(other, mod)
}

var ipowType = TypeObject{
	TpName:      "ipowType",
	TpBasicsize: 16,
	TypeSlots: &TypeSlots{
		PyNumberMethods: PyNumberMethods{NbInplacePower: ipowType_ipow},
	},
	TpNew: PyType_GenericNew,
}

type testcapimodule_awaitObject struct {
	Object
	ao_iterator Value
}

func testcapimodule_awaitObject_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var v Value

	if !PyArg_UnpackTuple(ts, args, "awaitObject", 1, 1, &v) {
		return NULL
	}

	ao := PyType_GenericAlloc(ts, typ, 0)
	if ao.IsNULL() {
		return NULL
	}

	cast[testcapimodule_awaitObject](ao.O).ao_iterator = v

	return ao
}

func testcapimodule_awaitObject_await(ts *ThreadState, op Value) Value {
	return cast[testcapimodule_awaitObject](op.O).ao_iterator
}

var testcapimodule_awaitType = TypeObject{
	TpName:      "awaitType",
	TpBasicsize: 24, /* tp_basicsize */
	TypeSlots: &TypeSlots{
		PyAsyncMethods: PyAsyncMethods{AmAwait: testcapimodule_awaitObject_await},
	},
	TpGetattro: PyObject_GenericGetAttr, /* tp_getattro */
	TpSetattro: PyObject_GenericSetAttr, /* tp_setattro */
	TpDoc:      "C level type with tp_as_async",
	TpNew:      testcapimodule_awaitObject_new, /* tp_new */
	layout:     layoutOf[testcapimodule_awaitObject](0),
}

/* Test bpo-35983: create a subclass of "list" which checks that instances
 * are not deallocated twice */
// orochi: nothing deallocates an object, so there is no deallocated field
// and no MyList_dealloc.

type MyListObject struct {
	list ListObject
}

func MyList_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	return PyList_Type.TpNew(ts, typ, args, kwds)
}

var MyList_Type = TypeObject{
	TpName:      "MyList",
	TpBasicsize: 48,
	TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE, /* tp_flags */
	TpNew:       MyList_new,                               /* tp_new */
	layout:      layoutOf[MyListObject](0),
}

/* Test PEP 560 */

type testcapimodule_PyGenericAliasObject struct {
	Object
	item Value
}

func testcapimodule_generic_alias_mro_entries(ts *ThreadState, op Value, bases Value) Value {
	return PyTuple_Pack(cast[testcapimodule_PyGenericAliasObject](op.O).item)
}

var testcapimodule_GenericAlias_Type = TypeObject{
	TpName:      "GenericAlias",
	TpBasicsize: 24,
	TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	TpMethods: []PyMethodDef{
		{MlName: "__mro_entries__", MlMeth: methO(testcapimodule_generic_alias_mro_entries), MlFlags: METH_O},
	},
	layout: layoutOf[testcapimodule_PyGenericAliasObject](0),
}

func testcapimodule_generic_alias_new(item Value) Value {
	return valueOf(&testcapimodule_PyGenericAliasObject{
		Object: Object{ObType: &testcapimodule_GenericAlias_Type}, item: item})
}

func testcapimodule_generic_class_getitem(ts *ThreadState, typ Value, item Value) Value {
	return testcapimodule_generic_alias_new(item)
}

var testcapimodule_Generic_Type = TypeObject{
	TpName:      "Generic",
	TpBasicsize: 16,
	TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	TpMethods: []PyMethodDef{
		{MlName: "__class_getitem__", MlMeth: methO(testcapimodule_generic_class_getitem), MlFlags: METH_O | METH_CLASS},
	},
}

var MethInstance_Type = TypeObject{
	TpName:      "MethInstance",
	TpBasicsize: 16,
	TpNew:       PyType_GenericNew,
	TpFlags:     Py_TPFLAGS_DEFAULT,
	TpMethods:   testcapimodule_meth_methods(0),
	TpDoc:       "Class with normal (instance) methods to test calling conventions",
}

var MethClass_Type = TypeObject{
	TpName:      "MethClass",
	TpBasicsize: 16,
	TpNew:       PyType_GenericNew,
	TpFlags:     Py_TPFLAGS_DEFAULT,
	TpMethods:   testcapimodule_meth_methods(METH_CLASS),
	TpDoc:       "Class with class methods to test calling conventions",
}

var MethStatic_Type = TypeObject{
	TpName:      "MethStatic",
	TpBasicsize: 16,
	TpNew:       PyType_GenericNew,
	TpFlags:     Py_TPFLAGS_DEFAULT,
	TpMethods:   testcapimodule_meth_methods(METH_STATIC),
	TpDoc:       "Class with static methods to test calling conventions",
}

/* ContainerNoGC -- a simple container without GC methods */

type ContainerNoGCobject struct {
	Object
	value Value
}

func ContainerNoGC_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var value Value
	names := []string{"value"}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, "O", names, &value) {
		return NULL
	}
	self := PyType_GenericAlloc(ts, typ, 0)
	if self.IsNULL() {
		return NULL
	}
	cast[ContainerNoGCobject](self.O).value = value
	return self
}

var ContainerNoGC_type = TypeObject{
	TpName:      "_testcapi.ContainerNoGC",
	TpBasicsize: 24,
	TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	TpMembers: []PyMemberDef{
		{Name: "value", Get: func(ts *ThreadState, obj Value) Value { return cast[ContainerNoGCobject](obj.O).value },
			Flags: Py_READONLY, ReadOnly: true, Doc: "a container value for test purposes"},
	},
	TpNew:  ContainerNoGC_new,
	layout: layoutOf[ContainerNoGCobject](0),
}

/* Manually allocated heap type */

var testcapimodule_ManagedWeakrefNoGC_spec = PyType_SlotSpec{
	Name:      "_testcapi.ManagedWeakrefNoGCType",
	Basicsize: sizeofPyObject,
	Flags:     (Py_TPFLAGS_DEFAULT | Py_TPFLAGS_MANAGED_WEAKREF),
	Slots:     testcapi_empty_type_slots, // orochi: no tp_dealloc
}

func testcapimodule_create_managed_weakref_nogc_type(ts *ThreadState, self Value) Value {
	return PyType_FromSpec(ts, &testcapimodule_ManagedWeakrefNoGC_spec)
}

var testcapimodule_ManagedDict_spec = PyType_SlotSpec{
	Name:      "_testcapi.ManagedDictType",
	Basicsize: sizeofPyVarObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_MANAGED_DICT | Py_TPFLAGS_HEAPTYPE | Py_TPFLAGS_HAVE_GC,
	Slots: []PyType_Slot{
		{Py_tp_new, PyType_GenericNew},
		{Py_tp_getset, []PyGetSetDef{
			{Name: "__dict__", Get: PyObject_GenericGetDict, Set: PyObject_GenericSetDict},
		}},
		{Py_tp_traverse, func(self Value, visit func(Value) int) int {
			return visit(typeValue(Py_TYPE(self))) // orochi: the dict is not visited
		}},
		{Py_tp_clear, func(self Value) int { return 0 }}, // orochi: nor cleared
		{0, nil},
	},
}

type ManualHeapType struct {
	Object
	dict *DictObject
}

func create_manual_heap_type(ts *ThreadState) Value {
	// gh-128923: Ensure that a heap type allocated through PyType_Type.tp_alloc
	// with minimal initialization works correctly.
	heap_type := PyType_GenericAlloc(ts, &PyType_Type, 0)
	if heap_type.IsNULL() {
		return NULL
	}
	typ := asType(heap_type)
	typ.TpBasicsize = 24
	typ.TpFlags = Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HEAPTYPE | Py_TPFLAGS_HAVE_GC
	typ.TpNew = PyType_GenericNew
	typ.TpName = "ManualHeapType"
	typ.TpDictoffset = 16
	typ.layout = layoutOf[ManualHeapType](unsafe.Offsetof(ManualHeapType{}.dict))
	typ.HtName = asStr(PyUnicode_FromString(typ.TpName))
	typ.HtQualname = typ.HtName
	if PyType_Ready(ts, typ) < 0 {
		return NULL
	}
	return heap_type
}

func _testcapi_exec(ts *ThreadState, m Value) int {
	if testcapimodule_PyType_Ready(ts, &_HashInheritanceTester_Type) < 0 {
		return -1
	}
	MyList_Type.TpBase = &PyList_Type
	for _, t := range []struct {
		name string
		typ  *TypeObject
	}{
		{"matmulType", &matmulType},
		{"ipowType", &ipowType},
		{"awaitType", &testcapimodule_awaitType},
		{"MyList", &MyList_Type},
		{"GenericAlias", &testcapimodule_GenericAlias_Type},
		{"Generic", &testcapimodule_Generic_Type},
		{"MethInstance", &MethInstance_Type},
		{"MethClass", &MethClass_Type},
		{"MethStatic", &MethStatic_Type},
	} {
		if testcapimodule_PyType_Ready(ts, t.typ) < 0 {
			return -1
		}
		PyModule_Add(ts, m, t.name, typeValue(t.typ))
	}

	sizeof_wchar_t := int64(4)
	if runtime.GOOS == "windows" {
		sizeof_wchar_t = 2
	}
	for _, c := range []struct {
		name  string
		value Value
	}{
		{"CHAR_MAX", PyLong_FromLong(testcapimodule_CHAR_MAX)},
		{"CHAR_MIN", PyLong_FromLong(testcapimodule_CHAR_MIN)},
		{"UCHAR_MAX", PyLong_FromLong(math.MaxUint8)},
		{"SHRT_MAX", PyLong_FromLong(math.MaxInt16)},
		{"SHRT_MIN", PyLong_FromLong(math.MinInt16)},
		{"USHRT_MAX", PyLong_FromLong(math.MaxUint16)},
		{"INT_MAX", PyLong_FromLong(math.MaxInt32)},
		{"INT_MIN", PyLong_FromLong(math.MinInt32)},
		{"UINT_MAX", PyLong_FromUnsignedLong(math.MaxUint32)},
		{"LONG_MAX", PyLong_FromLong(math.MaxInt64)},
		{"LONG_MIN", PyLong_FromLong(math.MinInt64)},
		{"ULONG_MAX", PyLong_FromUnsignedLong(math.MaxUint64)},
		{"FLT_MAX", PyFloat_FromDouble(math.MaxFloat32)},
		{"FLT_MIN", PyFloat_FromDouble(0x1p-126)},
		{"DBL_MAX", PyFloat_FromDouble(math.MaxFloat64)},
		{"DBL_MIN", PyFloat_FromDouble(0x1p-1022)},
		{"LLONG_MAX", PyLong_FromLong(math.MaxInt64)},
		{"LLONG_MIN", PyLong_FromLong(math.MinInt64)},
		{"ULLONG_MAX", PyLong_FromUnsignedLong(math.MaxUint64)},
		{"PY_SSIZE_T_MAX", PyLong_FromSsize_t(math.MaxInt)},
		{"PY_SSIZE_T_MIN", PyLong_FromSsize_t(math.MinInt)},
		{"SIZE_MAX", PyLong_FromUnsignedLong(math.MaxUint)},
		{"SIZEOF_WCHAR_T", PyLong_FromLong(sizeof_wchar_t)},
		{"SIZEOF_VOID_P", PyLong_FromLong(8)},
		{"SIZEOF_TIME_T", PyLong_FromLong(8)},
		{"SIZEOF_PID_T", PyLong_FromLong(4)},
		{"Py_Version", PyLong_FromUnsignedLong(PY_VERSION_HEX)},
		{"instancemethod", typeValue(&PyInstanceMethod_Type)},

		{"the_number_three", PyLong_FromLong(3)},
		{"INT32_MIN", PyLong_FromInt32(math.MinInt32)},
		{"INT32_MAX", PyLong_FromInt32(math.MaxInt32)},
		{"UINT32_MAX", PyLong_FromUnsignedLong(math.MaxUint32)},
		{"INT64_MIN", PyLong_FromInt64(math.MinInt64)},
		{"INT64_MAX", PyLong_FromInt64(math.MaxInt64)},
		{"UINT64_MAX", PyLong_FromUInt64(math.MaxUint64)},
		{"_Py_STACK_GROWS_DOWN", PyLong_FromLong(1)},
		{"Py_single_input", PyLong_FromLong(Py_single_input)},
		{"Py_file_input", PyLong_FromLong(Py_file_input)},
		{"Py_eval_input", PyLong_FromLong(Py_eval_input)},
	} {
		if PyModule_Add(ts, m, c.name, c.value) < 0 {
			return -1
		}
	}
	if runtime.GOOS == "linux" { // HAVE_PPOLL
		if PyModule_AddObjectRef(ts, m, "HAVE_PPOLL", Py_True) < 0 {
			return -1
		}
	}

	state := get_testcapi_state(ts, m)
	state.error = PyErr_NewException(ts, "_testcapi.error", NULL, nil)
	if PyModule_AddObjectRef(ts, m, "error", state.error) < 0 {
		return -1
	}

	if testcapimodule_PyType_Ready(ts, &ContainerNoGC_type) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, m, "ContainerNoGC",
		typeValue(&ContainerNoGC_type)) < 0 {
		return -1
	}

	manual_heap_type := create_manual_heap_type(ts)
	if manual_heap_type.IsNULL() {
		return -1
	}
	if PyModule_Add(ts, m, "ManualHeapType", manual_heap_type) < 0 {
		return -1
	}

	managed_dict_type := PyType_FromSpec(ts, &testcapimodule_ManagedDict_spec) // create_managed_dict_type
	if PyModule_Add(ts, m, "ManagedDictType", managed_dict_type) < 0 {
		return -1
	}

	return 0
}

// The range of C's char, which is signed on every platform of orochi but
// 64-bit ARM Linux.
var testcapimodule_CHAR_MIN, testcapimodule_CHAR_MAX = func() (int64, int64) {
	if runtime.GOOS == "linux" && runtime.GOARCH == "arm64" {
		return 0, math.MaxUint8
	}
	return math.MinInt8, math.MaxInt8
}()

func init() {
	testcapimodule_ml = PyMethodDef{MlName: "create_cfunction",
		MlMeth: methNoargs(testcapimodule_create_cfunction), MlFlags: METH_NOARGS}
	testcapi_module.def.MSize = 24 // sizeof(testcapistate_t)
	testcapi_module.def.MNewState = func() any { return &testcapistate_t{} }
	testcapi_module.add(testcapimodule_TestMethods(), _testcapi_exec)
}
