//go:build darwin || linux

package vm

import "testing"

func TestRuntimeStrerror(t *testing.T) {
	ts := newTestThreadState(t)
	for _, test := range []struct {
		code int
		want string
	}{
		{2, "No such file or directory"},
		{13, "Permission denied"},
	} {
		v := _Py_strerror(ts, test.code)
		if v.IsNULL() {
			t.Fatalf("_Py_strerror(%d) raised %s", test.code, formatExceptionForPanic(ts))
		}
		if got := PyUnicode_AsUTF8(asStr(v)); got != test.want {
			t.Errorf("_Py_strerror(%d) = %q, want %q", test.code, got, test.want)
		}
	}
	// Every code gives a str, as os.strerror does for the codes that
	// the C library does not know.
	for _, code := range []int{0, 100000, -1} {
		if v := _Py_strerror(ts, code); v.IsNULL() || !PyUnicode_Check(v) {
			t.Errorf("_Py_strerror(%d) did not return a str", code)
		}
	}
	checkSameAsCPython(t, runtimeShow+`
import os
for code in (0, 1, 2, 13, 22, 35, 60, 100000, -1):
    show(code, os.strerror, code)
`)
}
