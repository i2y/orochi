//go:build testcapi

// Helpers of the files of _testcapi and _testlimitedcapi about bytes and str,
// which stand for C's pointers, and for RETURN_UINT of Modules/_testcapi/util.h.

package vm

import "unsafe"

// testcapi_RETURN_UINT is RETURN_UINT(value), without its return statement.
func testcapi_RETURN_UINT(ts *ThreadState, value uint32) Value {
	if value == 1<<32-1 {
		testcapi_assert(PyErr_Occurred(ts) != nil)
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) == nil)
	return PyLong_FromUnsignedLong(uint64(value))
}

// testcapi_chars returns the size bytes at the C string s, which ends with a
// NUL that a Go string does not have. A size past it gives, as a pointer and a
// size do in C, a string of which only the length may be read: the tests pass
// such a size to a function that must refuse it before it reads.
func testcapi_chars(s string, size int) string {
	if size <= len(s) {
		return s[:size]
	}
	b := make([]byte, len(s)+1)
	copy(b, s)
	return unsafe.String(&b[0], size)
}

// testcapi_utf8 is the use of the C string s as the UTF-8 name that a function
// of the C API decodes: the string, or false with the UnicodeDecodeError of that
// function. orochi: the names of orochi's functions are Go strings of valid
// UTF-8, which their callers make, as this does.
func testcapi_utf8(ts *ThreadState, s cstring) (string, bool) {
	name := testcapi_cstr(s)
	if PyUnicode_DecodeUTF8(ts, name, cstring{}).IsNULL() {
		return "", false
	}
	return name, true
}

// testcapi_type_from_spec is PyType_FromSpec for a type with the flags
// Py_TPFLAGS_DEFAULT whose slots the function slots sets.
func testcapi_type_from_spec(ts *ThreadState, name string, basicsize int, layout *layout, slots func(t *TypeObject)) *TypeObject {
	return PyType_FromModuleAndSpec(ts, NULL, &PyType_Spec{
		name:      name,
		basicsize: basicsize,
		flags:     Py_TPFLAGS_DEFAULT,
		slots:     slots,
		layout:    layout,
	}, nil)
}
