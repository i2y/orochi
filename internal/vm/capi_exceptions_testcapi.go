//go:build testcapi

// Translates Modules/_testcapi/exceptions.c of CPython 3.15.3: the tests of
// the C API of exceptions.
//
// orochi: how this differs from CPython:
//   - The functions of errors.go take a type for the class of an exception,
//     so testcapi_exc_type makes the check that C makes in _PyErr_SetObject,
//     and err_setstring decodes its string.
//   - Py_FatalError panics (_Py_CrashHook writes C's report) and does not
//     know the name of its caller, which the message holds.
//   - PyUnstable_Exc_PrepReraiseStar, which only this file calls, is here.

package vm

// testcapi_exc_type returns the class exc, or nil with the SystemError of
// _PyErr_SetObject.
func testcapi_exc_type(ts *ThreadState, exc Value) *TypeObject {
	if !PyExceptionClass_Check(exc) {
		PyErr_Format(ts, PyExc_SystemError,
			"_PyErr_SetObject: "+
				"exception %R is not a BaseException subclass",
			exc)
		return nil
	}
	return asType(exc)
}

// testcapi_PyErr_SetObject is PyErr_SetObject.
func testcapi_PyErr_SetObject(ts *ThreadState, exc, value Value) {
	if t := testcapi_exc_type(ts, exc); t != nil {
		PyErr_SetObject(ts, t, value)
	}
}

func testcapi_err_set_raised(ts *ThreadState, module Value, exc Value) Value {
	PyErr_SetRaisedException(ts, exc)
	return NULL
}

func testcapi_err_restore(ts *ThreadState, self Value, args *TupleObject) (res Value) {
	defer testcapimodule_catch(ts, &res)
	var typ, value, traceback Value
	switch PyTuple_GET_SIZE(args) {
	case 3:
		traceback = args.ObItem[2]
		fallthrough
	case 2:
		value = args.ObItem[1]
		fallthrough
	case 1:
		typ = args.ObItem[0]
	default:
		PyErr_SetString(ts, PyExc_TypeError,
			"wrong number of arguments")
		return NULL
	}
	testcapimodule_assert(PyExceptionClass_Check(typ), "PyExceptionClass_Check(type)")
	PyErr_Restore(ts, typ, value, traceback)
	testcapimodule_assert(PyErr_Occurred(ts) != nil, "PyErr_Occurred()")
	return NULL
}

func testcapi_err_givenexceptionmatches(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "err_givenexceptionmatches", len(args), 2, 2) {
		return NULL
	}
	return PyBool_FromLong(PyErr_GivenExceptionMatches(ts, args[0], args[1]))
}

func testcapi_exception_print(ts *ThreadState, module Value, args []Value) Value {
	var exc Value
	legacy := 0
	if !_PyArg_ParseStack(ts, args, "O|p:exception_print", &exc, &legacy) {
		return NULL
	}
	if legacy != 0 {
		tb := NULL

		if PyExceptionInstance_Check(exc) {
			tb = PyException_GetTraceback(exc)
		}
		PyErr_Display(ts, typeValue(Py_TYPE(exc)), exc, tb)
	} else {
		PyErr_DisplayException(ts, exc)
	}
	return Py_None
}

var testcapi_make_exception_with_doc_parser = _PyArg_Parser{
	keywords: []string{"name", "doc", "base", "dict"},
	fname:    "make_exception_with_doc",
}

func testcapi_make_exception_with_doc(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var name, doc, base, dict Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	if !_PyArg_UnpackKeywordsTo(ts, &testcapi_make_exception_with_doc_parser, args, nargs, nil, kwnames,
		1, 4, 0, &name, &doc, &base, &dict) {
		return NULL
	}
	if !PyUnicode_Check(name) {
		_PyArg_BadArgument(ts, "make_exception_with_doc", "argument 'name'", "str", name)
		return NULL
	}
	var c_name string
	if !_PyArg_ParseStack(ts, []Value{name}, "s", &c_name) {
		return NULL
	}
	var c_doc cstring
	if !doc.IsNULL() {
		if !PyUnicode_Check(doc) {
			_PyArg_BadArgument(ts, "make_exception_with_doc", "argument 'doc'", "str", doc)
			return NULL
		}
		if !_PyArg_ParseStack(ts, []Value{doc}, "z", &c_doc) {
			return NULL
		}
	}
	var c_dict *DictObject
	if !dict.IsNULL() {
		if !PyDict_Check(dict) {
			PyErr_BadInternalCall(ts) // of PyDict_SetItemString or PyDict_Contains
			return NULL
		}
		c_dict = asDict(dict)
	}
	return PyErr_NewExceptionWithDoc(ts, c_name, c_doc, base, c_dict)
}

func testcapi_exc_set_object(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "exc_set_object", len(args), 2, 2) {
		return NULL
	}
	testcapi_PyErr_SetObject(ts, args[0], args[1])
	return NULL
}

func testcapi_exc_set_object_fetch(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "exc_set_object_fetch", len(args), 2, 2) {
		return NULL
	}
	var typ, value, tb Value

	testcapi_PyErr_SetObject(ts, args[0], args[1])
	_PyErr_Fetch(ts, &typ, &value, &tb)
	return value
}

func testcapi_err_setstring(ts *ThreadState, module Value, args []Value) Value {
	var exc Value
	var value cstring
	var value_length int
	if !_PyArg_ParseStack(ts, args, "Oz#:err_setstring",
		&exc, &value, &value_length) {
		return NULL
	}
	testcapimodule_NULLABLE(&exc)
	// PyErr_SetString(exc, value)
	if str := PyUnicode_DecodeUTF8(ts, testcapi_strz(value.s), cstring{}); !str.IsNULL() {
		testcapi_PyErr_SetObject(ts, exc, str)
	}
	return NULL
}

// testcapi_strz returns s up to its first NUL, as C reads a string.
func testcapi_strz(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return s[:i]
		}
	}
	return s
}

func testcapi_err_setfromerrnowithfilename(ts *ThreadState, module Value, args []Value) Value {
	var error int
	var exc Value
	var value cstring
	var value_length int
	if !_PyArg_ParseStack(ts, args, "iOz#:err_setfromerrnowithfilename",
		&error, &exc, &value, &value_length) {
		return NULL
	}
	testcapimodule_NULLABLE(&exc)
	// PyErr_SetFromErrnoWithFilename(exc, value)
	var name Value
	if !value.isNULL() {
		name = PyUnicode_DecodeFSDefault(ts, testcapi_strz(value.s))
		if name.IsNULL() {
			return NULL
		}
	}
	if !PyType_Check(exc) {
		PyErr_Format(ts, PyExc_TypeError, "'%.200s' object is not callable", Py_TYPE(exc).TpName)
		return NULL
	}
	PyErr_SetFromErrnoWithFilenameObject(ts, asType(exc), error, name)
	return NULL
}

func testcapi_raise_exception(ts *ThreadState, module Value, args []Value) Value {
	var exc Value
	var num_args int
	if !_PyArg_ParseStack(ts, args, "Oi:raise_exception", &exc, &num_args) {
		return NULL
	}
	if num_args < 0 {
		PyErr_BadInternalCall(ts) // of PyTuple_New
		return NULL
	}
	exc_args := PyTuple_New(num_args)
	for i := 0; i < num_args; i++ {
		exc_args.ObItem[i] = PyLong_FromLong(int64(i))
	}
	testcapi_PyErr_SetObject(ts, exc, exc_args.value())
	return NULL
}

func testcapi_raise_memoryerror(ts *ThreadState, module Value) Value {
	return PyErr_NoMemory(ts)
}

func testcapi_fatal_error(ts *ThreadState, module Value, args []Value) Value {
	var message string
	release_gil := 0
	if !_PyArg_ParseStack(ts, args, "y|p:fatal_error", &message, &release_gil) {
		return NULL
	}
	if release_gil != 0 {
		PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	}
	Py_FatalError("_testcapi_fatal_error_impl: " + message)
	// Py_FatalError() does not return, but exits the process.
	return Py_None
}

func testcapi_set_exc_info(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "set_exc_info", len(args), 3, 3) {
		return NULL
	}
	new_value := args[1]

	// PyErr_GetExcInfo(&type, &value, &tb)
	typ, tb := Py_None, Py_None
	value := _PyErr_GetTopmostException(ts)
	if value.IsNULL() || Is(value, Py_None) {
		value = Py_None
	} else {
		typ = typeValue(Py_TYPE(value))
		if t := PyException_GetTraceback(value); !t.IsNULL() {
			tb = t
		}
	}

	// PyErr_SetExcInfo(new_type, new_value, new_tb): the type and the
	// traceback are no longer used
	if !Is(new_value, Py_None) && !PyExceptionInstance_Check(new_value) {
		// orochi: C stores any object, which a later exception then takes
		// as its context
		PyErr_SetString(ts, PyExc_TypeError, "new_value must be an exception instance or None")
		return NULL
	}
	PyErr_SetHandledException(ts, new_value)

	return PyTuple_Pack(typ, value, tb)
}

func testcapi_set_exception(ts *ThreadState, module Value, new_exc Value) Value {
	exc := PyErr_GetHandledException(ts)
	if !Is(new_exc, Py_None) && !PyExceptionInstance_Check(new_exc) {
		// orochi: as in set_exc_info
		PyErr_SetString(ts, PyExc_TypeError, "new_exc must be an exception instance or None")
		return NULL
	}
	PyErr_SetHandledException(ts, new_exc)
	return exc
}

func testcapi_traceback_print(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "traceback_print", len(args), 2, 2) {
		return NULL
	}
	if PyTraceBack_Print(ts, args[0], args[1]) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_err_writeunraisable(ts *ThreadState, module Value, args *TupleObject) Value {
	var exc, obj Value
	if !PyArg_ParseTuple(ts, args, "OO", &exc, &obj) {
		return NULL
	}
	testcapimodule_NULLABLE(&exc)
	testcapimodule_NULLABLE(&obj)
	if !exc.IsNULL() {
		PyErr_SetRaisedException(ts, exc)
	}
	PyErr_WriteUnraisable(ts, obj)
	return Py_None
}

func testcapi_err_formatunraisable(ts *ThreadState, module Value, args *TupleObject) Value {
	var exc Value
	var fmt cstring
	var fmtlen int
	var objs [10]Value

	if !PyArg_ParseTuple(ts, args, "Oz#|OOOOOOOOOO", &exc, &fmt, &fmtlen,
		&objs[0], &objs[1], &objs[2], &objs[3], &objs[4],
		&objs[5], &objs[6], &objs[7], &objs[8], &objs[9]) {
		return NULL
	}
	testcapimodule_NULLABLE(&exc)
	if !exc.IsNULL() {
		PyErr_SetRaisedException(ts, exc)
	}
	PyErr_FormatUnraisable(ts, testcapi_strz(fmt.s),
		objs[0], objs[1], objs[2], objs[3], objs[4],
		objs[5], objs[6], objs[7], objs[8], objs[9])
	return Py_None
}

// PyUnstable_Exc_PrepReraiseStar is _PyExc_PrepReraiseStar with checks of
// its arguments (Objects/exceptions.c).
func PyUnstable_Exc_PrepReraiseStar(ts *ThreadState, orig, excs Value) Value {
	if orig.IsNULL() || !PyExceptionInstance_Check(orig) {
		PyErr_SetString(ts, PyExc_TypeError, "orig must be an exception instance")
		return NULL
	}
	if excs.IsNULL() || !PyList_Check(excs) {
		PyErr_SetString(ts, PyExc_TypeError,
			"excs must be a list of exception instances")
		return NULL
	}
	numexcs := PyList_GET_SIZE(asList(excs))
	for i := 0; i < numexcs; i++ {
		exc := PyList_GetItem(ts, excs, i)
		if exc.IsNULL() || !(PyExceptionInstance_Check(exc) || Is(exc, Py_None)) {
			PyErr_Format(ts, PyExc_TypeError,
				"item %zd of excs is not an exception", i)
			return NULL
		}
	}

	/* Make sure that orig has something as traceback, in the interpreter
	 * it always does because it's a raised exception.
	 */
	if PyException_GetTraceback(orig).IsNULL() {
		PyErr_Format(ts, PyExc_ValueError, "orig must be a raised exception")
		return NULL
	}

	return _PyExc_PrepReraiseStar(ts, orig, excs)
}

func testcapi_unstable_exc_prep_reraise_star(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "unstable_exc_prep_reraise_star", len(args), 2, 2) {
		return NULL
	}
	return PyUnstable_Exc_PrepReraiseStar(ts, args[0], args[1])
}

// testcapi_unicode_get returns the METH_O function name, which returns what
// get stores (unicode_encode_get_start and the others of its kind).
func testcapi_unicode_get(name string, get func(ts *ThreadState, self Value, p *int) int) PyMethodDef {
	return PyMethodDef{MlName: name, MlFlags: METH_O,
		MlMeth: methO(func(ts *ThreadState, module Value, arg Value) (res Value) {
			defer testcapimodule_catch(ts, &res)
			var p int
			if get(ts, arg, &p) < 0 {
				return NULL
			}
			return testcapimodule_RETURN_INT(ts, p)
		})}
}

// testcapi_unicode_set returns the METH_VARARGS function name, which calls
// set (unicode_encode_set_start and the others of its kind).
func testcapi_unicode_set(name string, set func(ts *ThreadState, self Value, p int) int) PyMethodDef {
	return PyMethodDef{MlName: name, MlFlags: METH_VARARGS,
		MlMeth: methVarargs(func(ts *ThreadState, module Value, args *TupleObject) Value {
			var exc Value
			var p int
			if !PyArg_ParseTuple(ts, args, "On", &exc, &p) {
				return NULL
			}
			if set(ts, exc, p) < 0 {
				return NULL
			}
			return Py_None
		})}
}

/*
 * Define the PyRecurdingInfinitelyError_Type
 */

func testcapi_recurse_infinitely_error_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	/* Instantiating this exception starts infinite recursion. */
	PyErr_SetObject(ts, &PyRecursingInfinitelyError_Type, NULL)
	return -1
}

var PyRecursingInfinitelyError_Type = TypeObject{
	TpName:  "RecursingInfinitelyError",
	TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	TpDoc:   "Instantiating this exception starts infinite recursion.",
}

var testcapi_exceptions_methods = []PyMethodDef{
	{MlName: "err_restore", MlMeth: methVarargs(testcapi_err_restore), MlFlags: METH_VARARGS},
	{MlName: "err_writeunraisable", MlMeth: methVarargs(testcapi_err_writeunraisable), MlFlags: METH_VARARGS},
	{MlName: "err_formatunraisable", MlMeth: methVarargs(testcapi_err_formatunraisable), MlFlags: METH_VARARGS},
	{MlName: "err_set_raised", MlMeth: methO(testcapi_err_set_raised), MlFlags: METH_O,
		MlDoc: "err_set_raised($module, exception, /)\n--\n\n"},
	{MlName: "exception_print", MlMeth: methFastcall(testcapi_exception_print), MlFlags: METH_FASTCALL,
		MlDoc: "exception_print($module, exception, legacy=False, /)\n--\n\n" +
			"To test the format of exceptions as printed out."},
	{MlName: "fatal_error", MlMeth: methFastcall(testcapi_fatal_error), MlFlags: METH_FASTCALL,
		MlDoc: "fatal_error($module, message, release_gil=False, /)\n--\n\n"},
	{MlName: "make_exception_with_doc", MlMeth: methFastcallKw(testcapi_make_exception_with_doc), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: "make_exception_with_doc($module, /, name, doc=<unrepresentable>,\n" +
			"                        base=<unrepresentable>, dict=<unrepresentable>)\n--\n\n" +
			"Test PyErr_NewExceptionWithDoc (also exercise PyErr_NewException). Run via Lib/test/test_exceptions.py"},
	{MlName: "exc_set_object", MlMeth: methFastcall(testcapi_exc_set_object), MlFlags: METH_FASTCALL,
		MlDoc: "exc_set_object($module, exception, obj, /)\n--\n\n"},
	{MlName: "exc_set_object_fetch", MlMeth: methFastcall(testcapi_exc_set_object_fetch), MlFlags: METH_FASTCALL,
		MlDoc: "exc_set_object_fetch($module, exception, obj, /)\n--\n\n"},
	{MlName: "err_givenexceptionmatches", MlMeth: methFastcall(testcapi_err_givenexceptionmatches), MlFlags: METH_FASTCALL,
		MlDoc: "err_givenexceptionmatches($module, err, exc, /)\n--\n\n" +
			"Test PyErr_GivenExceptionMatches()."},
	{MlName: "err_setstring", MlMeth: methFastcall(testcapi_err_setstring), MlFlags: METH_FASTCALL,
		MlDoc: "err_setstring($module, exc, value, /)\n--\n\n"},
	{MlName: "err_setfromerrnowithfilename", MlMeth: methFastcall(testcapi_err_setfromerrnowithfilename), MlFlags: METH_FASTCALL,
		MlDoc: "err_setfromerrnowithfilename($module, error, exc, value, /)\n--\n\n"},
	{MlName: "raise_exception", MlMeth: methFastcall(testcapi_raise_exception), MlFlags: METH_FASTCALL,
		MlDoc: "raise_exception($module, exception, num_args, /)\n--\n\n"},
	{MlName: "raise_memoryerror", MlMeth: methNoargs(testcapi_raise_memoryerror), MlFlags: METH_NOARGS,
		MlDoc: "raise_memoryerror($module, /)\n--\n\n"},
	{MlName: "set_exc_info", MlMeth: methFastcall(testcapi_set_exc_info), MlFlags: METH_FASTCALL,
		MlDoc: "set_exc_info($module, new_type, new_value, new_tb, /)\n--\n\n"},
	{MlName: "set_exception", MlMeth: methO(testcapi_set_exception), MlFlags: METH_O,
		MlDoc: "set_exception($module, new_exc, /)\n--\n\n"},
	{MlName: "traceback_print", MlMeth: methFastcall(testcapi_traceback_print), MlFlags: METH_FASTCALL,
		MlDoc: "traceback_print($module, traceback, file, /)\n--\n\n" +
			"To test the format of tracebacks as printed out."},
	{MlName: "unstable_exc_prep_reraise_star", MlMeth: methFastcall(testcapi_unstable_exc_prep_reraise_star), MlFlags: METH_FASTCALL,
		MlDoc: "unstable_exc_prep_reraise_star($module, orig, excs, /)\n--\n\n" +
			"To test PyUnstable_Exc_PrepReraiseStar."},
	testcapi_unicode_get("unicode_encode_get_start", PyUnicodeEncodeError_GetStart),
	testcapi_unicode_get("unicode_decode_get_start", PyUnicodeDecodeError_GetStart),
	testcapi_unicode_get("unicode_translate_get_start", PyUnicodeTranslateError_GetStart),
	testcapi_unicode_set("unicode_encode_set_start", PyUnicodeEncodeError_SetStart),
	testcapi_unicode_set("unicode_decode_set_start", PyUnicodeDecodeError_SetStart),
	testcapi_unicode_set("unicode_translate_set_start", PyUnicodeTranslateError_SetStart),
	testcapi_unicode_get("unicode_encode_get_end", PyUnicodeEncodeError_GetEnd),
	testcapi_unicode_get("unicode_decode_get_end", PyUnicodeDecodeError_GetEnd),
	testcapi_unicode_get("unicode_translate_get_end", PyUnicodeTranslateError_GetEnd),
	testcapi_unicode_set("unicode_encode_set_end", PyUnicodeEncodeError_SetEnd),
	testcapi_unicode_set("unicode_decode_set_end", PyUnicodeDecodeError_SetEnd),
	testcapi_unicode_set("unicode_translate_set_end", PyUnicodeTranslateError_SetEnd),
}

func testcapi_init_exceptions(ts *ThreadState, mod Value) int {
	PyRecursingInfinitelyError_Type.TpBase = PyExc_Exception
	if testcapimodule_PyType_Ready(ts, &PyRecursingInfinitelyError_Type) < 0 {
		return -1
	}
	return PyModule_AddObjectRef(ts, mod, "RecursingInfinitelyError",
		typeValue(&PyRecursingInfinitelyError_Type))
}

func init() {
	PyRecursingInfinitelyError_Type.TpInit = testcapi_recurse_infinitely_error_init
	testcapi_module.add(testcapi_exceptions_methods, testcapi_init_exceptions)
}
