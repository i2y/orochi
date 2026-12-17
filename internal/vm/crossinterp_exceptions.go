// Translates Python/crossinterp_exceptions.h of CPython 3.14.6: the
// exception types of the cross-interpreter API (InterpreterError and
// InterpreterNotFoundError, static, and NotShareableError, a heap type of
// each interpreter) and the functions that raise NotShareableError.
//
// orochi: the static types are made once per process with the other
// static types (init_static_exctypes, which exceptions.go's init calls);
// init_static_exctypes_state records them in the state of each
// interpreter, which C's init_static_exctypes does as it readies them for
// the interpreter (_PyStaticType_InitBuiltin).

package vm

func _ensure_current_cause(ts *ThreadState, cause Value) {
	if cause.IsNULL() {
		return
	}
	exc := PyErr_GetRaisedException(ts)
	PyException_SetCause(exc, cause)
	PyErr_SetRaisedException(ts, exc)
}

/* InterpreterError extends Exception */

// PyExc_InterpreterError is concurrent.interpreters.InterpreterError.
var PyExc_InterpreterError *TypeObject

/* InterpreterNotFoundError extends InterpreterError */

// PyExc_InterpreterNotFoundError is
// concurrent.interpreters.InterpreterNotFoundError.
var PyExc_InterpreterNotFoundError *TypeObject

// init_static_exctypes makes the two static types; exceptions.go's init
// calls it once PyExc_Exception exists.
func init_static_exctypes() {
	base := PyExc_Exception

	// PyExc_InterpreterError
	PyExc_InterpreterError = &TypeObject{
		Object:  Object{ObType: &PyType_Type},
		TpName:  "concurrent.interpreters.InterpreterError",
		TpDoc:   "A cross-interpreter operation failed",
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
		TpBase:  base,
	}
	registerStaticType(PyExc_InterpreterError)

	// PyExc_InterpreterNotFoundError
	PyExc_InterpreterNotFoundError = &TypeObject{
		Object:  Object{ObType: &PyType_Type},
		TpName:  "concurrent.interpreters.InterpreterNotFoundError",
		TpDoc:   "An interpreter was not found",
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
		TpBase:  PyExc_InterpreterError,
	}
	registerStaticType(PyExc_InterpreterNotFoundError)
}

/* NotShareableError extends TypeError */

func _init_notshareableerror(ts *ThreadState, state *xi_exceptions) int {
	name := "concurrent.interpreters.NotShareableError"
	base := typeValue(PyExc_TypeError)
	var ns *DictObject
	exctype := PyErr_NewException(ts, name, base, ns)
	if exctype.IsNULL() {
		return -1
	}
	state.PyExc_NotShareableError = exctype
	return 0
}

func _fini_notshareableerror(state *xi_exceptions) {
	state.PyExc_NotShareableError = NULL
}

func get_notshareableerror_type(ts *ThreadState) Value {
	local := _PyXI_GET_STATE(ts.interp)
	return local.exceptions.PyExc_NotShareableError
}

func _ensure_notshareableerror(ts *ThreadState, cause Value, force bool, msgobj Value) {
	ctx := PyErr_GetRaisedException(ts)
	exctype := get_notshareableerror_type(ts)
	if !exctype.IsNULL() {
		if !force && !ctx.IsNULL() && Is(typeValue(Py_TYPE(ctx)), exctype) {
			// A NotShareableError instance is already set.
			PyErr_SetRaisedException(ts, ctx)
		}
	} else {
		exctype = typeValue(PyExc_TypeError)
	}
	_PyErr_SetObject(ts, asType(exctype), msgobj)
	// We have to set the context manually since _PyErr_SetObject() doesn't.
	_PyErr_ChainExceptions1(ts, ctx)
	_ensure_current_cause(ts, cause)
}

func set_notshareableerror(ts *ThreadState, cause Value, force bool, msg string) {
	msgobj := PyUnicode_FromString(msg)
	_ensure_notshareableerror(ts, cause, force, msgobj)
}

func format_notshareableerror_v(ts *ThreadState, cause Value, force bool, format string, vargs []any) {
	msgobj := PyUnicode_FromFormat(ts, format, vargs...)
	if msgobj.IsNULL() {
		return
	}
	_ensure_notshareableerror(ts, cause, force, msgobj)
}

func format_notshareableerror(ts *ThreadState, cause Value, force bool, format string, args ...any) {
	format_notshareableerror_v(ts, cause, force, format, args)
}

/* lifecycle */

// init_static_exctypes_state records the static types in state, the
// cross-interpreter exceptions of interp (see the top of the file).
func init_static_exctypes_state(state *xi_exceptions, interp *Interpreter) int {
	// PyExc_InterpreterError
	state.PyExc_InterpreterError = typeValue(PyExc_InterpreterError)

	// PyExc_InterpreterNotFoundError
	state.PyExc_InterpreterNotFoundError = typeValue(PyExc_InterpreterNotFoundError)

	return 0
}

func fini_static_exctypes(state *xi_exceptions, interp *Interpreter) {
	if !state.PyExc_InterpreterNotFoundError.IsNULL() {
		state.PyExc_InterpreterNotFoundError = NULL
	}
	if !state.PyExc_InterpreterError.IsNULL() {
		state.PyExc_InterpreterError = NULL
	}
}

func init_heap_exctypes(ts *ThreadState, state *xi_exceptions) int {
	if _init_notshareableerror(ts, state) < 0 {
		fini_heap_exctypes(state)
		return -1
	}
	return 0
}

func fini_heap_exctypes(state *xi_exceptions) {
	_fini_notshareableerror(state)
}
