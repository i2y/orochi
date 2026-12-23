// Translates Python/intrinsics.c of CPython 3.15.3 (the functions of
// CALL_INTRINSIC_1 and CALL_INTRINSIC_2, with the INTRINSIC_* numbers of
// Include/internal/pycore_intrinsics.h). The except* machinery that its
// prep_reraise_star calls (_PyExc_PrepReraiseStar) is in exceptions.go.
//
// The intrinsics of the typing syntax (INTRINSIC_TYPEVAR,
// INTRINSIC_PARAMSPEC, INTRINSIC_TYPEVARTUPLE, INTRINSIC_SUBSCRIPT_GENERIC,
// INTRINSIC_TYPEALIAS, INTRINSIC_TYPEVAR_WITH_BOUND,
// INTRINSIC_TYPEVAR_WITH_CONSTRAINTS, INTRINSIC_SET_TYPEPARAM_DEFAULT) call
// the functions of Objects/typevarobject.c (typevarobject.go).
//
// PyUnstable_Exc_PrepReraiseStar, the checked C API entry of
// _PyExc_PrepReraiseStar, is in capi_exceptions_testcapi.go.

package vm

import "github.com/i2y/orochi/internal/bytecode"

// The numbers of the intrinsics of CALL_INTRINSIC_1.
const (
	INTRINSIC_1_INVALID           = 0
	INTRINSIC_PRINT               = 1
	INTRINSIC_IMPORT_STAR         = 2
	INTRINSIC_STOPITERATION_ERROR = 3
	INTRINSIC_ASYNC_GEN_WRAP      = bytecode.IntrinsicAsyncGenWrap // 4
	INTRINSIC_UNARY_POSITIVE      = 5
	INTRINSIC_LIST_TO_TUPLE       = 6
	INTRINSIC_TYPEVAR             = 7
	INTRINSIC_PARAMSPEC           = 8
	INTRINSIC_TYPEVARTUPLE        = 9
	INTRINSIC_SUBSCRIPT_GENERIC   = 10
	INTRINSIC_TYPEALIAS           = 11

	MAX_INTRINSIC_1 = 11
)

// The numbers of the intrinsics of CALL_INTRINSIC_2.
const (
	INTRINSIC_2_INVALID                = 0
	INTRINSIC_PREP_RERAISE_STAR        = 1
	INTRINSIC_TYPEVAR_WITH_BOUND       = 2
	INTRINSIC_TYPEVAR_WITH_CONSTRAINTS = 3
	INTRINSIC_SET_FUNCTION_TYPE_PARAMS = 4
	INTRINSIC_SET_TYPEPARAM_DEFAULT    = 5

	MAX_INTRINSIC_2 = 5
)

// intrinsic_func1 is a function of CALL_INTRINSIC_1.
type intrinsic_func1 func(ts *ThreadState, value Value) Value

// intrinsic_func2 is a function of CALL_INTRINSIC_2.
type intrinsic_func2 func(ts *ThreadState, value1, value2 Value) Value

// intrinsic_func1_info is an entry of _PyIntrinsics_UnaryFunctions.
// orochi: C's field func is fn (func is a keyword of Go).
type intrinsic_func1_info struct {
	fn   intrinsic_func1
	name string
}

// intrinsic_func2_info is an entry of _PyIntrinsics_BinaryFunctions.
type intrinsic_func2_info struct {
	fn   intrinsic_func2
	name string
}

/******** Unary functions ********/

func no_intrinsic1(ts *ThreadState, unused Value) Value {
	PyErr_SetString(ts, PyExc_SystemError, "invalid intrinsic function")
	return NULL
}

func print_expr(ts *ThreadState, value Value) Value {
	hook := _PySys_GetRequiredAttr(ts, _Py_ID.displayhook.value())
	if hook.IsNULL() {
		return NULL
	}
	res := PyObject_CallOneArg(ts, hook, value)
	return res
}

func import_all_from(ts *ThreadState, locals, v Value) int {
	var all, dict, name, value Value
	skipLeadingUnderscores := false
	var pos, err int

	if PyObject_GetOptionalAttr(ts, v, _Py_ID.__all__.value(), &all) < 0 {
		return -1 /* Unexpected error */
	}
	if all.IsNULL() {
		if PyObject_GetOptionalAttr(ts, v, _Py_ID.__dict__.value(), &dict) < 0 {
			return -1
		}
		if dict.IsNULL() {
			PyErr_SetString(ts, PyExc_ImportError,
				"from-import-* object has no __dict__ and no __all__")
			return -1
		}
		all = PyMapping_Keys(ts, dict)
		if all.IsNULL() {
			return -1
		}
		skipLeadingUnderscores = true
	}

	for pos, err = 0, 0; ; pos++ {
		// orochi: an __all__ whose __getitem__ is a builtin function has no
		// end, and this loop has no other check.
		if pos&1023 == 1023 && _PyIter_CheckBounds(ts, 1024) != 0 {
			err = -1
			break
		}
		name = PySequence_GetItem(ts, all, pos)
		if name.IsNULL() {
			if !PyErr_ExceptionMatches(ts, PyExc_IndexError) {
				err = -1
			} else {
				PyErr_Clear(ts)
			}
			break
		}
		if !PyUnicode_Check(name) {
			modname := PyObject_GetAttr(ts, v, _Py_ID.__name__.value())
			if modname.IsNULL() {
				err = -1
				break
			}
			if !PyUnicode_Check(modname) {
				PyErr_Format(ts, PyExc_TypeError,
					"module __name__ must be a string, not %.100s",
					Py_TYPE(modname).TpName)
			} else {
				keyOrItem, dictOrAll := "Item", "__all__"
				if skipLeadingUnderscores {
					keyOrItem, dictOrAll = "Key", "__dict__"
				}
				PyErr_Format(ts, PyExc_TypeError,
					"%s in %U.%s must be str, not %.100s",
					keyOrItem, modname, dictOrAll, Py_TYPE(name).TpName)
			}
			err = -1
			break
		}
		if skipLeadingUnderscores {
			// orochi: C reads the terminating NUL of an empty str here;
			// Go's strings have none, so an empty name is checked first
			// (it does not start with an underscore either way).
			if PyUnicode_GET_LENGTH(asStr(name)) > 0 && PyUnicode_READ_CHAR(asStr(name), 0) == '_' {
				continue
			}
		}
		value = PyObject_GetAttr(ts, v, name)
		if value.IsNULL() {
			err = -1
		} else if PyDict_CheckExact(locals) {
			err = PyDict_SetItem(ts, locals, name, value)
		} else {
			err = PyObject_SetItem(ts, locals, name, value)
		}
		if err < 0 {
			break
		}
	}
	return err
}

func import_star(ts *ThreadState, from Value) Value {
	frame := ts.currentFrame

	locals := _PyFrame_GetLocals(ts, frame)
	if locals.IsNULL() {
		PyErr_SetString(ts, PyExc_SystemError,
			"no locals found during 'import *'")
		return NULL
	}
	err := import_all_from(ts, locals, from)
	if err < 0 {
		return NULL
	}
	return Py_None
}

func stopiteration_error(ts *ThreadState, exc Value) Value {
	frame := ts.currentFrame
	var msg string
	if PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_StopIteration)) {
		msg = "generator raised StopIteration"
		if _PyFrame_GetCode(frame).coFlags&CO_ASYNC_GENERATOR != 0 {
			msg = "async generator raised StopIteration"
		} else if _PyFrame_GetCode(frame).coFlags&CO_COROUTINE != 0 {
			msg = "coroutine raised StopIteration"
		}
	} else if _PyFrame_GetCode(frame).coFlags&CO_ASYNC_GENERATOR != 0 &&
		PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_StopAsyncIteration)) {
		/* code in `gen` raised a StopAsyncIteration error:
		raise a RuntimeError.
		*/
		msg = "async generator raised StopAsyncIteration"
	}
	if msg != "" {
		message := PyUnicode_FromString(msg)
		errorValue := PyObject_CallOneArg(ts, typeValue(PyExc_RuntimeError), message)
		if errorValue.IsNULL() {
			return NULL
		}
		PyException_SetCause(errorValue, exc)
		// Steal exc reference, rather than Py_NewRef+Py_DECREF
		PyException_SetContext(errorValue, exc)
		return errorValue
	}
	return exc
}

func unary_pos(ts *ThreadState, value Value) Value {
	return PyNumber_Positive(ts, value)
}

func list_to_tuple(ts *ThreadState, v Value) Value {
	return _PyTuple_FromArray(asList(v).ObItem).value()
}

func make_typevar(ts *ThreadState, v Value) Value {
	return _Py_make_typevar(ts, v, NULL, NULL)
}

// _PyIntrinsics_UnaryFunctions are the functions of CALL_INTRINSIC_1, by
// INTRINSIC_* number. orochi: init fills it, as the functions reach the
// interpreter loop, which reads the table (Go rejects the initialization
// cycle of a variable's initializer).
var _PyIntrinsics_UnaryFunctions [MAX_INTRINSIC_1 + 1]intrinsic_func1_info

/******** Binary functions ********/

func no_intrinsic2(ts *ThreadState, unused1, unused2 Value) Value {
	PyErr_SetString(ts, PyExc_SystemError, "invalid intrinsic function")
	return NULL
}

func prep_reraise_star(ts *ThreadState, orig, excs Value) Value {
	return _PyExc_PrepReraiseStar(ts, orig, excs)
}

func make_typevar_with_bound(ts *ThreadState, name, evaluateBound Value) Value {
	return _Py_make_typevar(ts, name, evaluateBound, NULL)
}

func make_typevar_with_constraints(ts *ThreadState, name, evaluateConstraints Value) Value {
	return _Py_make_typevar(ts, name, NULL, evaluateConstraints)
}

// _PyIntrinsics_BinaryFunctions are the functions of CALL_INTRINSIC_2, by
// INTRINSIC_* number (filled by init, as _PyIntrinsics_UnaryFunctions).
var _PyIntrinsics_BinaryFunctions [MAX_INTRINSIC_2 + 1]intrinsic_func2_info

func init() {
	_PyIntrinsics_UnaryFunctions = [MAX_INTRINSIC_1 + 1]intrinsic_func1_info{
		INTRINSIC_1_INVALID:           {no_intrinsic1, "INTRINSIC_1_INVALID"},
		INTRINSIC_PRINT:               {print_expr, "INTRINSIC_PRINT"},
		INTRINSIC_IMPORT_STAR:         {import_star, "INTRINSIC_IMPORT_STAR"},
		INTRINSIC_STOPITERATION_ERROR: {stopiteration_error, "INTRINSIC_STOPITERATION_ERROR"},
		INTRINSIC_ASYNC_GEN_WRAP:      {_PyAsyncGenValueWrapperNew, "INTRINSIC_ASYNC_GEN_WRAP"},
		INTRINSIC_UNARY_POSITIVE:      {unary_pos, "INTRINSIC_UNARY_POSITIVE"},
		INTRINSIC_LIST_TO_TUPLE:       {list_to_tuple, "INTRINSIC_LIST_TO_TUPLE"},
		INTRINSIC_TYPEVAR:             {make_typevar, "INTRINSIC_TYPEVAR"},
		INTRINSIC_PARAMSPEC:           {_Py_make_paramspec, "INTRINSIC_PARAMSPEC"},
		INTRINSIC_TYPEVARTUPLE:        {_Py_make_typevartuple, "INTRINSIC_TYPEVARTUPLE"},
		INTRINSIC_SUBSCRIPT_GENERIC:   {_Py_subscript_generic, "INTRINSIC_SUBSCRIPT_GENERIC"},
		INTRINSIC_TYPEALIAS:           {_Py_make_typealias, "INTRINSIC_TYPEALIAS"},
	}
	_PyIntrinsics_BinaryFunctions = [MAX_INTRINSIC_2 + 1]intrinsic_func2_info{
		INTRINSIC_2_INVALID:                {no_intrinsic2, "INTRINSIC_2_INVALID"},
		INTRINSIC_PREP_RERAISE_STAR:        {prep_reraise_star, "INTRINSIC_PREP_RERAISE_STAR"},
		INTRINSIC_TYPEVAR_WITH_BOUND:       {make_typevar_with_bound, "INTRINSIC_TYPEVAR_WITH_BOUND"},
		INTRINSIC_TYPEVAR_WITH_CONSTRAINTS: {make_typevar_with_constraints, "INTRINSIC_TYPEVAR_WITH_CONSTRAINTS"},
		INTRINSIC_SET_FUNCTION_TYPE_PARAMS: {_Py_set_function_type_params, "INTRINSIC_SET_FUNCTION_TYPE_PARAMS"},
		INTRINSIC_SET_TYPEPARAM_DEFAULT:    {_Py_set_typeparam_default, "INTRINSIC_SET_TYPEPARAM_DEFAULT"},
	}
}

// _PyCompile_GetUnaryIntrinsicName returns the name of the intrinsic index
// of CALL_INTRINSIC_1, or NULL when there is none.
func _PyCompile_GetUnaryIntrinsicName(index int) Value {
	if index < 0 || index > MAX_INTRINSIC_1 {
		return NULL
	}
	return PyUnicode_FromString(_PyIntrinsics_UnaryFunctions[index].name)
}

// _PyCompile_GetBinaryIntrinsicName returns the name of the intrinsic index
// of CALL_INTRINSIC_2, or NULL when there is none.
func _PyCompile_GetBinaryIntrinsicName(index int) Value {
	if index < 0 || index > MAX_INTRINSIC_2 {
		return NULL
	}
	return PyUnicode_FromString(_PyIntrinsics_BinaryFunctions[index].name)
}
