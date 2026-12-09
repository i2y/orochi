// Translates the static exception types of Python/crossinterp_exceptions.h
// of CPython 3.14.6: InterpreterError and InterpreterNotFoundError.
//
// orochi: NotShareableError and the helpers that format it come with the
// cross-interpreter data of Python/crossinterp.c, not translated yet. The
// types are made once per process with the other static types
// (init_static_exctypes readies them per interpreter).

package vm

// InterpreterError extends Exception
var PyExc_InterpreterError *TypeObject

// InterpreterNotFoundError extends InterpreterError
var PyExc_InterpreterNotFoundError *TypeObject

// init_static_exctypes makes the two types; exceptions.go's init calls it
// once PyExc_Exception exists.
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
