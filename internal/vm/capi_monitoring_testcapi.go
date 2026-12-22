//go:build testcapi

// Translates Modules/_testcapi/monitoring.c of CPython 3.15.3, with the
// part of Python/instrumentation.c that only it uses: the functions
// PyMonitoring_*, with which an extension module fires the events of
// sys.monitoring for its own code.
//
// orochi: a failed assert() raises AssertionError. The functions
// fire_event_*, which C writes out one by one, are made by
// testcapi_fire_event, and _PyMonitoring_Fire*Event by the functions of the
// arguments of their event. PyMonitoring_FireBranchEvent, which is
// deprecated and which monitoring.c does not use, is left out.

package vm

import "math/bits"

/* --- Python/instrumentation.c ------------------------------------------ */

// PyMonitoringState holds which tools want an event of a code-like object.
type PyMonitoringState struct {
	active uint8
}

func capi_call_instrumentation(ts *ThreadState, state *PyMonitoringState, codelike Value, offset int, event int, extra ...Value) int {
	interp := ts.interp

	tools := state.active
	args := []Value{codelike}
	if offset < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "offset must be non-negative")
		return -1
	}
	if event != PY_MONITORING_EVENT_LINE {
		args = append(args, PyLong_FromLong(int64(offset)))
	}
	args = append(args, extra...)
	pc := -1 // of a code object only, for the handler of the BRANCH event
	if PyCode_Check(codelike) {
		pc = branchAtOffset(asCode(codelike), offset)
	}
	for tools != 0 {
		tool := bits.Len8(tools) - 1
		tools ^= (1 << tool)
		res := callOneMonitoring(ts, tool, event, pc, args)
		if res == 0 {
			/* Nothing to do */
		} else if res < 0 {
			/* error */
			return -1
		} else {
			/* DISABLE */
			if event >= _PY_MONITORING_LOCAL_EVENTS { // !PY_MONITORING_IS_INSTRUMENTED_EVENT(event)
				PyErr_Format(ts, PyExc_ValueError,
					"Cannot disable %s events. Callback removed.",
					monitoringEventNames[event])
				/* Clear tool to prevent infinite loop */
				interp.monitoring.callables[tool][event] = NULL
				return -1
			}
			state.active &^= (1 << tool)
		}
	}
	return 0
}

func PyMonitoring_EnterScope(ts *ThreadState, state_array []PyMonitoringState, version *uint64, event_types []uint8) int {
	m := ts.interp.monitoring
	if uint64(m.version) == *version {
		return 0
	}

	for i, event := range event_types {
		state_array[i].active = m.tools[event]
	}
	*version = uint64(m.version)
	return 0
}

func PyMonitoring_ExitScope() int {
	return 0
}

func testcapi_exception_event_setup(ts *ThreadState, event int) (Value, int) {
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		PyErr_Format(ts, PyExc_ValueError,
			"Firing event %d with no exception set",
			event)
		return NULL, -1
	}
	return exc, 0
}

// testcapi_PyMonitoring_Fire fires event, whose arguments after the offset
// are extra.
func testcapi_PyMonitoring_Fire(ts *ThreadState, state *PyMonitoringState, codelike Value, offset int, event int, extra ...Value) int {
	if state.active == 0 {
		return 0
	}
	return capi_call_instrumentation(ts, state, codelike, offset, event, extra...)
}

// testcapi_PyMonitoring_FireException fires event, whose argument is the
// raised exception.
func testcapi_PyMonitoring_FireException(ts *ThreadState, state *PyMonitoringState, codelike Value, offset int, event int) int {
	if state.active == 0 {
		return 0
	}
	exc, res := testcapi_exception_event_setup(ts, event)
	if res < 0 {
		return -1
	}
	err := capi_call_instrumentation(ts, state, codelike, offset, event, exc)
	if err == 0 {
		PyErr_SetRaisedException(ts, exc)
	}
	return err
}

func PyMonitoring_FireStopIterationEvent(ts *ThreadState, state *PyMonitoringState, codelike Value, offset int, value Value) int {
	if state.active == 0 {
		return 0
	}
	event := PY_MONITORING_EVENT_STOP_ITERATION
	testcapimodule_assert(PyErr_Occurred(ts) == nil, "!PyErr_Occurred()")
	PyErr_SetObject(ts, PyExc_StopIteration, value)
	exc, res := testcapi_exception_event_setup(ts, event)
	if res < 0 {
		return -1
	}
	err := capi_call_instrumentation(ts, state, codelike, offset, event, exc)
	if err == 0 {
		PyErr_SetRaisedException(ts, NULL)
	}
	return err
}

/* --- Modules/_testcapi/monitoring.c ------------------------------------ */

type PyCodeLikeObject struct {
	Object
	monitoring_states []PyMonitoringState
	version           uint64
	num_events        int
	/* Other fields */
}

func PyCodeLikeObject_CAST(op Value) *PyCodeLikeObject { return cast[PyCodeLikeObject](op.O) }

func CodeLike_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var num_events int
	if !PyArg_ParseTuple(ts, args, "i", &num_events) {
		return NULL
	}
	if num_events < 0 {
		return NULL // PyMem_Calloc fails
	}
	self := PyType_GenericAlloc(ts, typ, 0)
	if !self.IsNULL() {
		cl := PyCodeLikeObject_CAST(self)
		cl.version = 0
		cl.monitoring_states = make([]PyMonitoringState, num_events)
		cl.num_events = num_events
	}
	return self
}

func CodeLike_str(ts *ThreadState, op Value) Value {
	self := PyCodeLikeObject_CAST(op)
	parts := valueOf(PyList_New(0))
	if PyList_Append(ts, parts, PyUnicode_FromString("PyCodeLikeObject")) < 0 {
		return NULL
	}
	for i := range self.monitoring_states {
		part := PyUnicode_FromFormat(ts, " %d", int(self.monitoring_states[i].active))
		if part.IsNULL() {
			return NULL
		}
		if PyList_Append(ts, parts, part) < 0 {
			return NULL
		}
	}
	return PyUnicode_Join(ts, PyUnicode_FromString(": "), parts)
}

var PyCodeLike_Type = TypeObject{
	TpName:      "monitoring.CodeLike",
	TpDoc:       "CodeLike objects",
	TpBasicsize: 40,
	TpFlags:     Py_TPFLAGS_DEFAULT,
	TpNew:       CodeLike_new,
	TpStr:       CodeLike_str,
	layout:      layoutOf[PyCodeLikeObject](0),
}

func testcapi_unless_codelike(ts *ThreadState, v Value) bool {
	if Py_TYPE(v) != &PyCodeLike_Type {
		PyErr_Format(ts, PyExc_TypeError, "expected a code-like, got %T", v)
		return true
	}
	return false
}

/*******************************************************************/

func testcapi_setup_fire(ts *ThreadState, codelike Value, offset int, exc Value) *PyMonitoringState {
	if testcapi_unless_codelike(ts, codelike) {
		return nil
	}
	cl := PyCodeLikeObject_CAST(codelike)
	testcapimodule_assert(offset >= 0 && offset < cl.num_events, "offset >= 0 && offset < cl->num_events")
	state := &cl.monitoring_states[offset]

	if !exc.IsNULL() {
		PyErr_SetRaisedException(ts, exc)
	}
	return state
}

func testcapi_teardown_fire(ts *ThreadState, res int, state *PyMonitoringState, exception Value) int {
	if res == -1 {
		return -1
	}
	if !exception.IsNULL() {
		testcapimodule_assert(PyErr_Occurred(ts) != nil, "PyErr_Occurred()")
		testcapimodule_assert(Py_TYPE(exception) == PyErr_Occurred(ts),
			"((PyObject*)Py_TYPE(exception)) == PyErr_Occurred()")
	} else {
		testcapimodule_assert(PyErr_Occurred(ts) == nil, "!PyErr_Occurred()")
	}
	PyErr_Clear(ts)
	return int(state.active)
}

// The kinds of the functions fire_event_*, by what their arguments after
// codelike and offset are.
const (
	testcapi_fire_objects   = iota // objects, arguments of the event
	testcapi_fire_line             // a C int, the line number
	testcapi_fire_exception        // the exception that is set, or None
	testcapi_fire_value            // the value of the StopIteration
)

// testcapi_fire_event returns the function name of the C file, which fires
// event. nargs is the number of its arguments after codelike and offset.
func testcapi_fire_event(name string, event, kind, nargs int) PyMethodDef {
	fire := func(ts *ThreadState, self Value, args *TupleObject) Value {
		var codelike Value
		var offset, lineno int
		var objs [2]Value
		ptrs := []any{&codelike, &offset, &objs[0], &objs[1]}[:2+nargs]
		format := "OiOO"[:2+nargs]
		if kind == testcapi_fire_line {
			format = "Oii"
			ptrs[2] = &lineno
		}
		if !PyArg_ParseTuple(ts, args, format, ptrs...) {
			return NULL
		}
		exception := NULL
		if kind == testcapi_fire_exception {
			testcapimodule_NULLABLE(&objs[0])
			exception = objs[0]
		} else if kind == testcapi_fire_value {
			testcapimodule_NULLABLE(&objs[0])
		}
		state := testcapi_setup_fire(ts, codelike, offset, exception)
		if state == nil {
			return NULL
		}
		var res int
		switch kind {
		case testcapi_fire_objects:
			res = testcapi_PyMonitoring_Fire(ts, state, codelike, offset, event, objs[:nargs]...)
		case testcapi_fire_line:
			res = testcapi_PyMonitoring_Fire(ts, state, codelike, offset, event, PyLong_FromLong(int64(lineno)))
		case testcapi_fire_exception:
			res = testcapi_PyMonitoring_FireException(ts, state, codelike, offset, event)
		case testcapi_fire_value:
			res = PyMonitoring_FireStopIterationEvent(ts, state, codelike, offset, objs[0])
		}
		return testcapimodule_RETURN_INT(ts, testcapi_teardown_fire(ts, res, state, exception))
	}
	return PyMethodDef{MlName: name, MlMeth: testcapimodule_varargsAsserting(fire), MlFlags: METH_VARARGS}
}

/*******************************************************************/

func testcapi_enter_scope(ts *ThreadState, self Value, args *TupleObject) Value {
	var codelike Value
	var event1, event2 int
	num_events := PyTuple_GET_SIZE(args) - 1
	if num_events == 1 {
		if !PyArg_ParseTuple(ts, args, "Oi", &codelike, &event1) {
			return NULL
		}
	} else {
		testcapimodule_assert(num_events == 2, "num_events == 2")
		if !PyArg_ParseTuple(ts, args, "Oii", &codelike, &event1, &event2) {
			return NULL
		}
	}
	if testcapi_unless_codelike(ts, codelike) {
		return NULL
	}
	cl := PyCodeLikeObject_CAST(codelike)

	events := []uint8{uint8(event1), uint8(event2)}

	PyMonitoring_EnterScope(ts, cl.monitoring_states,
		&cl.version,
		events[:num_events])

	return Py_None
}

func testcapi_exit_scope(ts *ThreadState, self Value, args *TupleObject) Value {
	PyMonitoring_ExitScope()
	return Py_None
}

var testcapi_monitoring_methods = []PyMethodDef{
	testcapi_fire_event("fire_event_py_start", PY_MONITORING_EVENT_PY_START, testcapi_fire_objects, 0),
	testcapi_fire_event("fire_event_py_resume", PY_MONITORING_EVENT_PY_RESUME, testcapi_fire_objects, 0),
	testcapi_fire_event("fire_event_py_return", PY_MONITORING_EVENT_PY_RETURN, testcapi_fire_objects, 1),
	testcapi_fire_event("fire_event_c_return", PY_MONITORING_EVENT_C_RETURN, testcapi_fire_objects, 1),
	testcapi_fire_event("fire_event_py_yield", PY_MONITORING_EVENT_PY_YIELD, testcapi_fire_objects, 1),
	testcapi_fire_event("fire_event_call", PY_MONITORING_EVENT_CALL, testcapi_fire_objects, 2),
	testcapi_fire_event("fire_event_line", PY_MONITORING_EVENT_LINE, testcapi_fire_line, 1),
	testcapi_fire_event("fire_event_jump", PY_MONITORING_EVENT_JUMP, testcapi_fire_objects, 1),
	testcapi_fire_event("fire_event_branch_left", PY_MONITORING_EVENT_BRANCH_LEFT, testcapi_fire_objects, 1),
	testcapi_fire_event("fire_event_branch_right", PY_MONITORING_EVENT_BRANCH_RIGHT, testcapi_fire_objects, 1),
	testcapi_fire_event("fire_event_py_throw", PY_MONITORING_EVENT_PY_THROW, testcapi_fire_exception, 1),
	testcapi_fire_event("fire_event_raise", PY_MONITORING_EVENT_RAISE, testcapi_fire_exception, 1),
	testcapi_fire_event("fire_event_c_raise", PY_MONITORING_EVENT_C_RAISE, testcapi_fire_exception, 1),
	testcapi_fire_event("fire_event_reraise", PY_MONITORING_EVENT_RERAISE, testcapi_fire_exception, 1),
	testcapi_fire_event("fire_event_exception_handled", PY_MONITORING_EVENT_EXCEPTION_HANDLED, testcapi_fire_exception, 1),
	testcapi_fire_event("fire_event_py_unwind", PY_MONITORING_EVENT_PY_UNWIND, testcapi_fire_exception, 1),
	testcapi_fire_event("fire_event_stop_iteration", PY_MONITORING_EVENT_STOP_ITERATION, testcapi_fire_value, 1),
	{MlName: "monitoring_enter_scope", MlMeth: testcapimodule_varargsAsserting(testcapi_enter_scope), MlFlags: METH_VARARGS},
	{MlName: "monitoring_exit_scope", MlMeth: methVarargs(testcapi_exit_scope), MlFlags: METH_VARARGS},
}

func testcapi_init_monitoring(ts *ThreadState, m Value) int {
	if testcapimodule_PyType_Ready(ts, &PyCodeLike_Type) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, m, "CodeLike", typeValue(&PyCodeLike_Type)) < 0 {
		return -1
	}
	return 0
}

func init() {
	testcapi_module.add(testcapi_monitoring_methods, testcapi_init_monitoring)
}
