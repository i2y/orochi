package vm

import (
	"strings"
	"testing"
)

// The C API functions that take the name of a file as bytes decode it from
// the encoding of the file system, with surrogateescape.
func TestRunUndecodableFilename(t *testing.T) {
	ts := newInitializedThreadState(t)
	const filename, want = "a\xffb.py", `'a\udcffb.py'`

	code := Py_CompileStringExFlags(ts, []byte("x = 1"), filename, Py_file_input, nil, -1)
	if code.IsNULL() {
		PyErr_Print(ts)
		t.Fatal("Py_CompileStringExFlags failed")
	}
	if got := asStr(PyObject_Repr(ts, asCode(code).coFilename.value())).goString(); got != want {
		t.Errorf("Py_CompileStringExFlags: co_filename is %s, want %s", got, want)
	}

	d := PyDict_New()
	if PyRun_FileExFlags(ts, strings.NewReader("def f(): pass\n"), filename, Py_file_input, d, d, false, nil).IsNULL() {
		PyErr_Print(ts)
		t.Fatal("PyRun_FileExFlags failed")
	}
	f := asFunction(PyDict_GetItemString(ts, d, "f"))
	if got := asStr(PyObject_Repr(ts, f.funcCode.coFilename.value())).goString(); got != want {
		t.Errorf("PyRun_FileExFlags: co_filename is %s, want %s", got, want)
	}
}
