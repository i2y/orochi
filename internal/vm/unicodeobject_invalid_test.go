package vm

import (
	"strings"
	"testing"
)

// TestUnicodeInvalidCharacter: a str made of units past MAX_UNICODE, which
// only an extension module can make, raises SystemError when its characters
// are read, as in C.
func TestUnicodeInvalidCharacter(t *testing.T) {
	ts := newTestThreadState(t)
	const want = "SystemError: invalid maximum character passed to PyUnicode_New"
	check := func(what string, v Value) {
		t.Helper()
		if !v.IsNULL() {
			t.Errorf("%s did not fail", what)
			PyErr_Clear(ts)
			return
		}
		if got := bytesException(t, ts); !strings.HasPrefix(got, want) {
			t.Errorf("%s raised %s", what, got)
		}
	}
	for _, ch := range []uint32{MAX_UNICODE + 1, 1<<32 - 1} {
		check("PyUnicode_FromKindAndData of one unit", PyUnicode_FromKindAndData(ts, PyUnicode_4BYTE_KIND, []uint32{ch}))

		s := PyUnicode_FromKindAndData(ts, PyUnicode_4BYTE_KIND, []uint32{'a', ch})
		if s.IsNULL() {
			t.Fatal("PyUnicode_FromKindAndData of two units failed")
		}
		check("s[1]", PySequence_GetItem(ts, s, 1))
		check("list(s)", PySequence_List(ts, s))
		check("tuple(s)", PySequence_Tuple(ts, s))
		list := PyList_New(0).value()
		if !_PyList_Extend(ts, asList(list), s).IsNULL() {
			t.Error("list.extend(s) did not fail")
		}
		PyErr_Clear(ts)
		if got := asStr(PyObject_Repr(ts, list)).goString(); got != "['a']" {
			t.Errorf("after list.extend(s) the list is %s", got)
		}
		if n := PyUnicode_GET_LENGTH(PyUnicode_Substring(asStr(s), 1, 2)); n != 1 {
			t.Errorf("s[1:2] has %d characters", n)
		}
	}
}
