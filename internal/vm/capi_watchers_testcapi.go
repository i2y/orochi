//go:build testcapi

// Translates Modules/_testcapi/watchers.c of CPython 3.15.3: the tests of
// the watchers of contexts, and the functions that set the defaults of a
// function.
//
// orochi: orochi has no watchers of dicts, types, code objects and functions,
// with which C extensions such as JIT compilers follow the changes that their
// code depends on: telling them would cost on each store in a dict. So their
// functions are left out: add_dict_watcher, clear_dict_watcher, watch_dict,
// unwatch_dict, get_dict_watcher_events, add_type_watcher,
// clear_type_watcher, watch_type, unwatch_type, get_type_modified_events,
// add_code_watcher, clear_code_watcher, get_code_watcher_num_created_events,
// get_code_watcher_num_destroyed_events, allocate_too_many_code_watchers,
// add_func_watcher, clear_func_watcher, allocate_too_many_func_watchers and
// the constants PYFUNC_EVENT_*.

package vm

// Test contexct object watchers
const testcapi_NUM_CONTEXT_WATCHERS = 2

var testcapi_context_watcher_ids = [testcapi_NUM_CONTEXT_WATCHERS]int{-1, -1}
var testcapi_context_switches [testcapi_NUM_CONTEXT_WATCHERS]Value

func testcapi_handle_context_watcher_event(ts *ThreadState, which_watcher int, event PyContextEvent, ctx Value) int {
	if event == Py_CONTEXT_SWITCHED {
		PyList_Append(ts, testcapi_context_switches[which_watcher], ctx)
	} else {
		return -1
	}
	return 0
}

func testcapi_first_context_watcher_callback(ts *ThreadState, event PyContextEvent, ctx Value) int {
	return testcapi_handle_context_watcher_event(ts, 0, event, ctx)
}

func testcapi_second_context_watcher_callback(ts *ThreadState, event PyContextEvent, ctx Value) int {
	return testcapi_handle_context_watcher_event(ts, 1, event, ctx)
}

func testcapi_noop_context_event_handler(ts *ThreadState, event PyContextEvent, ctx Value) int {
	return 0
}

func testcapi_error_context_event_handler(ts *ThreadState, event PyContextEvent, ctx Value) int {
	PyErr_SetString(ts, PyExc_RuntimeError, "boom!")
	return -1
}

func testcapi_add_context_watcher(ts *ThreadState, self Value, which_watcher Value) (res Value) {
	defer testcapimodule_catch(ts, &res)
	callbacks := []PyContext_WatchCallback{
		testcapi_first_context_watcher_callback,
		testcapi_second_context_watcher_callback,
		testcapi_error_context_event_handler,
	}
	testcapimodule_assert(PyLong_Check(which_watcher), "PyLong_Check(which_watcher)")
	which_l := PyLong_AsLong(ts, which_watcher)
	if which_l < 0 || which_l >= int64(len(callbacks)) {
		PyErr_Format(ts, PyExc_ValueError, "invalid watcher %d", int(which_l))
		return NULL
	}
	watcher_id := PyContext_AddWatcher(ts, callbacks[which_l])
	if watcher_id < 0 {
		return NULL
	}
	if which_l >= 0 && which_l < testcapi_NUM_CONTEXT_WATCHERS {
		testcapi_context_watcher_ids[which_l] = watcher_id
		testcapi_context_switches[which_l] = PyList_New(0).value()
	}
	return PyLong_FromLong(int64(watcher_id))
}

func testcapi_clear_context_watcher(ts *ThreadState, self Value, watcher_id Value) (res Value) {
	defer testcapimodule_catch(ts, &res)
	testcapimodule_assert(PyLong_Check(watcher_id), "PyLong_Check(watcher_id)")
	watcher_id_l := int(PyLong_AsLong(ts, watcher_id))
	if PyContext_ClearWatcher(ts, watcher_id_l) < 0 {
		return NULL
	}
	// reset static events counters
	if watcher_id_l >= 0 {
		for i := range testcapi_context_watcher_ids {
			if watcher_id_l == testcapi_context_watcher_ids[i] {
				testcapi_context_watcher_ids[i] = -1
				testcapi_context_switches[i] = NULL
			}
		}
	}
	return Py_None
}

func testcapi_clear_context_stack(ts *ThreadState, self Value) Value {
	cts := contextThreadState(ts)
	if cts.context.IsNULL() {
		return Py_None
	}
	if cast[PyContext](cts.context.O).previous() != nil {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"must first exit all non-base contexts")
		return NULL
	}
	cts.context = NULL
	return Py_None
}

func testcapi_get_context_switches(ts *ThreadState, self Value, watcher_id Value) (res Value) {
	defer testcapimodule_catch(ts, &res)
	testcapimodule_assert(PyLong_Check(watcher_id), "PyLong_Check(watcher_id)")
	watcher_id_l := PyLong_AsLong(ts, watcher_id)
	if watcher_id_l < 0 || watcher_id_l >= testcapi_NUM_CONTEXT_WATCHERS {
		PyErr_Format(ts, PyExc_ValueError, "invalid watcher %d", int(watcher_id_l))
		return NULL
	}
	if testcapi_context_switches[watcher_id_l].IsNULL() {
		return PyList_New(0).value()
	}
	return testcapi_context_switches[watcher_id_l]
}

func testcapi_allocate_too_many_context_watchers(ts *ThreadState, self Value) Value {
	var watcher_ids []int
	for i := 0; i < CONTEXT_MAX_WATCHERS+1; i++ {
		watcher_id := PyContext_AddWatcher(ts, testcapi_noop_context_event_handler)
		if watcher_id == -1 {
			break
		}
		watcher_ids = append(watcher_ids, watcher_id)
	}
	exc := PyErr_GetRaisedException(ts)
	for _, watcher_id := range watcher_ids {
		if PyContext_ClearWatcher(ts, watcher_id) < 0 {
			PyErr_FormatUnraisable(ts, "Exception ignored while "+
				"clearing context watcher")
			break
		}
	}
	if !exc.IsNULL() {
		PyErr_SetRaisedException(ts, exc)
		return NULL
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return Py_None
}

func testcapi_set_func_defaults_via_capi(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "set_func_defaults_via_capi", len(args), 2, 2) {
		return NULL
	}
	if PyFunction_SetDefaults(ts, args[0], args[1]) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_set_func_kwdefaults_via_capi(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "set_func_kwdefaults_via_capi", len(args), 2, 2) {
		return NULL
	}
	if PyFunction_SetKwDefaults(ts, args[0], args[1]) < 0 {
		return NULL
	}
	return Py_None
}

func init() {
	testcapi_module.add([]PyMethodDef{
		// Function watchers.
		{MlName: "set_func_defaults_via_capi", MlMeth: methFastcall(testcapi_set_func_defaults_via_capi), MlFlags: METH_FASTCALL,
			MlDoc: "set_func_defaults_via_capi($module, func, defaults, /)\n--\n\n"},
		{MlName: "set_func_kwdefaults_via_capi", MlMeth: methFastcall(testcapi_set_func_kwdefaults_via_capi), MlFlags: METH_FASTCALL,
			MlDoc: "set_func_kwdefaults_via_capi($module, func, defaults, /)\n--\n\n"},

		// Code object watchers.
		{MlName: "add_context_watcher", MlMeth: methO(testcapi_add_context_watcher), MlFlags: METH_O},
		{MlName: "clear_context_watcher", MlMeth: methO(testcapi_clear_context_watcher), MlFlags: METH_O},
		{MlName: "clear_context_stack", MlMeth: methNoargs(testcapi_clear_context_stack), MlFlags: METH_NOARGS},
		{MlName: "get_context_switches", MlMeth: methO(testcapi_get_context_switches), MlFlags: METH_O},
		{MlName: "allocate_too_many_context_watchers", MlMeth: methNoargs(testcapi_allocate_too_many_context_watchers), MlFlags: METH_NOARGS},
	}, nil)
}
