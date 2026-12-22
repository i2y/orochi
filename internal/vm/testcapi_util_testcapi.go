//go:build testcapi

// Translates Modules/_testcapi/util.h of CPython 3.15.3, the macros that
// the files of _testcapi and _testlimitedcapi share.
//
// orochi: the asserts of the C files are kept: testcapi_assert panics, as
// a debug build of CPython aborts.

package vm

import "strings"

// testcapi_NULLABLE is NULLABLE(x): None stands for NULL.
func testcapi_NULLABLE(x *Value) {
	if Is(*x, Py_None) {
		*x = NULL
	}
}

// testcapi_assert is assert.
func testcapi_assert(ok bool) {
	if !ok {
		panic("orochi: an assertion of a test module failed")
	}
}

// testcapi_RETURN_INT is RETURN_INT(value), without its return statement.
func testcapi_RETURN_INT(ts *ThreadState, value int) Value {
	if value == -1 {
		testcapi_assert(PyErr_Occurred(ts) != nil)
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) == nil)
	return PyLong_FromLong(int64(value))
}

// testcapi_RETURN_SIZE is RETURN_SIZE(value), without its return statement.
func testcapi_RETURN_SIZE(ts *ThreadState, value int) Value {
	return testcapi_RETURN_INT(ts, value)
}

/* Marker to check that pointer value was set. */
var testcapi_UNINITIALIZED_PTR = objectValue(&Object{})

/* Marker to check that Py_ssize_t value was set. */
const testcapi_UNINITIALIZED_SIZE = 236892191

/* Marker to check that integer value was set. */
const testcapi_UNINITIALIZED_INT = 63256717

// testcapi_cstr is the use of c as a C string: it ends at the first NUL,
// and NULL crashes.
func testcapi_cstr(c cstring) string {
	if c.isNULL() {
		panic("orochi: a NULL C string")
	}
	s, _, _ := strings.Cut(c.s, "\x00")
	return s
}

// testcapi_PyTuple_New is C's PyTuple_New, with its errors: orochi's callers
// of PyTuple_New pass sizes that cannot fail.
func testcapi_PyTuple_New(ts *ThreadState, size int) Value {
	if size == 0 {
		return tuple_get_empty().value()
	}
	op := tuple_alloc(ts, size)
	if op == nil {
		return NULL
	}
	return op.value()
}

// testcapi_PyList_New is C's PyList_New, with its errors, as
// testcapi_PyTuple_New.
func testcapi_PyList_New(ts *ThreadState, size int) Value {
	if size < 0 {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if size > maxSsize/int(sizeofValue) || allocTooLarge(size*int(sizeofValue)) {
		return PyErr_NoMemory(ts)
	}
	return PyList_New(size).value()
}
