package vm

import (
	"strings"
	"testing"
)

// TestSandboxNegativeErrno checks that an OSError of a negative errno,
// which glibc's getlogin sets, is not taken for a refusal of the sandbox,
// whose flag bit a negative number has.
func TestSandboxNegativeErrno(t *testing.T) {
	ts := newInitializedThreadState(t)
	PyErr_SetFromErrno(ts, PyExc_OSError, -25)
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		t.Fatal("no exception")
	}
	s := PyUnicode_AsUTF8(asStr(PyObject_Str(ts, exc)))
	if strings.Contains(s, "sandbox") || !strings.HasPrefix(s, "[Errno -25] ") {
		t.Errorf("OSError of errno -25: %q", s)
	}
}
