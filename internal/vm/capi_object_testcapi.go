//go:build testcapi

// Translates Modules/_testcapi/object.c of CPython 3.15.3.
//
// orochi: left out, as Go's collector manages the memory and objects have no
// reference counts:
//   - the tests of reference counts and immortality:
//     pyobject_print_noref_object, pyobject_is_unique_temporary,
//     pyobject_is_unique_temporary_new_object, is_uniquely_referenced,
//     test_py_try_inc_ref (with MyType), test_py_set_immortal,
//     test_xincref_doesnt_leak, test_incref_doesnt_leak,
//     test_xdecref_doesnt_leak, test_decref_doesnt_leak,
//     test_incref_decref_API, negative_refcount, decref_freed_object (the
//     last two are only in a build with Py_REF_DEBUG);
//   - the tests of macros that change reference counts: test_py_clear,
//     test_py_setref, test_refcount_macros, test_refcount_funcs.
//
// Py_Is is a function only (Is), so test_py_is_macros and test_py_is_funcs
// are the same test. PyObject_Print, PyObject_Dump and
// PyObject_ClearManagedDict have no caller in orochi: they are here.

package vm

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func init() {
	testcapi_module.add(testcapi_object_methods, nil)
}

// testcapi_PyObject_Print is PyObject_Print of Objects/object.c. orochi: fp
// is not buffered, so the error of a write is the write's own, and there is
// no reference count to check.
func testcapi_PyObject_Print(ts *ThreadState, op Value, fp *os.File, flags int) int {
	ret := 0
	var write_error error
	if PyErr_CheckSignals(ts) != 0 {
		return -1
	}
	if _Py_EnterRecursiveCall(ts, " printing an object") != 0 {
		return -1
	}
	if op.IsNULL() {
		PyEval_SaveThread(ts)
		_, write_error = fp.WriteString("<nil>")
		PyEval_RestoreThread(ts)
	} else {
		var s Value
		if flags&Py_PRINT_RAW != 0 {
			s = PyObject_Str(ts, op)
		} else {
			s = PyObject_Repr(ts, op)
		}
		if s.IsNULL() {
			ret = -1
		} else {
			testcapi_assert(PyUnicode_Check(s))
			t := PyUnicode_AsUTF8String(ts, s)
			if t.IsNULL() {
				ret = -1
			} else {
				_, write_error = fp.WriteString(PyBytes_AS_STRING(t))
			}
		}
	}
	if ret == 0 {
		if write_error != nil {
			var errno syscall.Errno
			errors.As(write_error, &errno)
			PyErr_SetFromErrno(ts, PyExc_OSError, int(errno))
			ret = -1
		}
	}

	_Py_LeaveRecursiveCall(ts)
	return ret
}

// testcapi_PyObject_Dump is PyObject_Dump of Objects/object.c. orochi:
// _PyObject_IsFreed is true for NULL only, the count is the one that
// sys.getrefcount gives, and the thread state is attached, as the caller
// does what C's PyGILState_Ensure does.
func testcapi_PyObject_Dump(ts *ThreadState, op Value) {
	stderr := os.Stderr
	if op.IsNULL() {
		/* It seems like the object memory has been freed:
		   don't access it to prevent a segmentation fault. */
		fmt.Fprintf(stderr, "<object at %p is freed>\n", op.O)
		return
	}

	/* first, write fields which are the least likely to crash */
	fmt.Fprintf(stderr, "object address  : %p\n", op.O)
	fmt.Fprintf(stderr, "object refcount : %d\n", sys_getrefcount_impl(ts, NULL, op))

	typ := Py_TYPE(op)
	fmt.Fprintf(stderr, "object type     : %p\n", typ)
	name := "NULL"
	if typ != nil {
		name = typ.TpName
	}
	fmt.Fprintf(stderr, "object type name: %s\n", name)

	/* the most dangerous part */
	fmt.Fprintf(stderr, "object repr     : ")

	exc := PyErr_GetRaisedException(ts)

	testcapi_PyObject_Print(ts, op, stderr, 0)

	PyErr_SetRaisedException(ts, exc)

	fmt.Fprintf(stderr, "\n")
}

// testcapi_PyObject_ClearManagedDict is PyObject_ClearManagedDict of
// Objects/dictobject.c: the dict of obj is dropped, and lives on by itself
// if something else refers to it. orochi: the inline values are the shape
// storage of obj (shapeobject.go), which has no dict to detach.
func testcapi_PyObject_ClearManagedDict(obj Value) {
	dropShapeStorage(obj)
	if dictptr := _PyObject_GetDictPtr(obj); dictptr != nil {
		*dictptr = nil
	}
}

// Test Py_SET_TYPE() and Py_SET_SIZE().
func testcapi_test_set_type_size(ts *ThreadState, self Value) Value {
	obj := PyList_New(0).value()

	// Ensure that following tests don't modify the object,
	// to ensure that Py_DECREF() will not crash.
	testcapi_assert(Py_TYPE(obj) == &PyList_Type)
	testcapi_assert(Py_SIZE(obj) == 0)

	// bpo-39573: Test Py_SET_TYPE() and Py_SET_SIZE() functions.
	obj.O.ObType = &PyList_Type                 // Py_SET_TYPE(obj, &PyList_Type)
	asList(obj).ObItem = asList(obj).ObItem[:0] // Py_SET_SIZE(obj, 0)

	return Py_None
}

func testcapi_call_pyobject_print(ts *ThreadState, self Value, args *TupleObject) Value {
	var object Value
	var filename Value
	var print_raw Value
	flags := 0

	if !PyArg_UnpackTuple(ts, args, "call_pyobject_print", 3, 3,
		&object, &filename, &print_raw) {
		return NULL
	}

	fp, _ := Py_fopen(ts, filename, "w+")
	if fp == nil {
		return NULL
	}

	if Is(print_raw, Py_True) {
		flags = Py_PRINT_RAW
	}

	if testcapi_PyObject_Print(ts, object, fp, flags) < 0 {
		fp.Close()
		return NULL
	}

	fp.Close()

	return Py_None
}

func testcapi_pyobject_print_null(ts *ThreadState, self Value, filename Value) Value {
	fp, _ := Py_fopen(ts, filename, "w+")
	if fp == nil {
		return NULL
	}

	if testcapi_PyObject_Print(ts, NULL, fp, 0) < 0 {
		fp.Close()
		return NULL
	}

	fp.Close()

	return Py_None
}

func testcapi_pyobject_print_os_error(ts *ThreadState, self Value, filename Value) Value {
	test_string := PyUnicode_FromString("Spam spam spam")

	// open file in read mode to induce OSError
	fp, _ := Py_fopen(ts, filename, "r")
	if fp == nil {
		return NULL
	}

	if testcapi_PyObject_Print(ts, test_string, fp, 0) < 0 {
		fp.Close()
		return NULL
	}

	fp.Close()

	return Py_None
}

func testcapi_pyobject_clear_weakrefs_no_callbacks(ts *ThreadState, self Value, obj Value) Value {
	PyUnstable_Object_ClearWeakRefsNoCallbacks(ts, obj)
	return Py_None
}

func testcapi_pyobject_enable_deferred_refcount(ts *ThreadState, self Value, obj Value) Value {
	// PyUnstable_Object_EnableDeferredRefcount does nothing and returns 0
	// in a build with the GIL.
	result := 0
	return PyLong_FromLong(int64(result))
}

func testcapi_pyobject_clear_managed_dict(ts *ThreadState, self Value, obj Value) Value {
	testcapi_PyObject_ClearManagedDict(obj)
	return Py_None
}

// Test Py_Is() function
func testcapi_test_py_is(ts *ThreadState, self Value) Value {
	o_none := Py_None
	o_true := Py_True
	o_false := Py_False
	obj := PyList_New(0).value()

	/* test Py_Is() */
	testcapi_assert(Is(obj, obj))
	testcapi_assert(!Is(obj, o_none))

	/* test Py_None */
	testcapi_assert(Is(o_none, o_none))
	testcapi_assert(!Is(obj, o_none))

	/* test Py_True */
	testcapi_assert(Is(o_true, o_true))
	testcapi_assert(!Is(o_false, o_true))
	testcapi_assert(!Is(obj, o_true))

	/* test Py_False */
	testcapi_assert(Is(o_false, o_false))
	testcapi_assert(!Is(o_true, o_false))
	testcapi_assert(!Is(obj, o_false))

	return Py_None
}

func testcapi_clear_managed_dict(ts *ThreadState, self Value, obj Value) Value {
	testcapi_PyObject_ClearManagedDict(obj)
	return Py_None
}

func testcapi_pyobject_dump(ts *ThreadState, self Value, args *TupleObject) Value {
	var op Value
	release_gil := 0

	if !PyArg_ParseTuple(ts, args, "O|i", &op, &release_gil) {
		return NULL
	}
	testcapi_NULLABLE(&op)

	if release_gil != 0 {
		// orochi: PyObject_Dump, called without the GIL, takes it, which
		// is to attach the thread state again.
		PyEval_SaveThread(ts)
		PyEval_RestoreThread(ts)
		testcapi_PyObject_Dump(ts, op)
	} else {
		testcapi_PyObject_Dump(ts, op)
	}
	return Py_None
}

func testcapi_pysentinel_new(ts *ThreadState, self Value, args *TupleObject) Value {
	var name string
	var module_name string
	var repr string
	if !PyArg_ParseTuple(ts, args, "s|ss", &name, &module_name, &repr) {
		return NULL
	}
	// orochi: a string of Go cannot be NULL.
	var module_name_c, repr_c cstring
	if PyTuple_GET_SIZE(args) > 1 {
		module_name_c = cstr(module_name)
	}
	if PyTuple_GET_SIZE(args) > 2 {
		repr_c = cstr(repr)
	}
	return PySentinel_New(ts, name, module_name_c, repr_c)
}

func testcapi_pysentinel_check(ts *ThreadState, self Value, obj Value) Value {
	return PyBool_FromLong(PySentinel_Check(obj))
}

func testcapi_pysentinel_checkexact(ts *ThreadState, self Value, obj Value) Value {
	return PyBool_FromLong(PySentinel_CheckExact(obj))
}

var testcapi_object_methods = []PyMethodDef{
	{MlName: "test_set_type_size", MlMeth: methNoargs(testcapi_test_set_type_size), MlFlags: METH_NOARGS},
	{MlName: "call_pyobject_print", MlMeth: methVarargs(testcapi_call_pyobject_print), MlFlags: METH_VARARGS},
	{MlName: "pyobject_print_null", MlMeth: methO(testcapi_pyobject_print_null), MlFlags: METH_O},
	{MlName: "pyobject_print_os_error", MlMeth: methO(testcapi_pyobject_print_os_error), MlFlags: METH_O},
	{MlName: "pyobject_clear_weakrefs_no_callbacks", MlMeth: methO(testcapi_pyobject_clear_weakrefs_no_callbacks), MlFlags: METH_O},
	{MlName: "pyobject_enable_deferred_refcount", MlMeth: methO(testcapi_pyobject_enable_deferred_refcount), MlFlags: METH_O},
	{MlName: "pyobject_clear_managed_dict", MlMeth: methO(testcapi_pyobject_clear_managed_dict), MlFlags: METH_O},
	{MlName: "test_py_is_macros", MlMeth: methNoargs(testcapi_test_py_is), MlFlags: METH_NOARGS},
	{MlName: "test_py_is_funcs", MlMeth: methNoargs(testcapi_test_py_is), MlFlags: METH_NOARGS},
	{MlName: "clear_managed_dict", MlMeth: methO(testcapi_clear_managed_dict), MlFlags: METH_O},
	{MlName: "pyobject_dump", MlMeth: methVarargs(testcapi_pyobject_dump), MlFlags: METH_VARARGS},
	{MlName: "pysentinel_new", MlMeth: methVarargs(testcapi_pysentinel_new), MlFlags: METH_VARARGS},
	{MlName: "pysentinel_check", MlMeth: methO(testcapi_pysentinel_check), MlFlags: METH_O},
	{MlName: "pysentinel_checkexact", MlMeth: methO(testcapi_pysentinel_checkexact), MlFlags: METH_O},
}
