//go:build !interactive_pending

// A stand-in for the interactive loop of Python/pythonrun.c of CPython
// 3.14.6 (pythonrun_interactive.go), which builds only with -tags
// interactive_pending until the parser package has the interactive entry
// point it calls: see the top of that file.

package vm

import "io"

// interactiveLoopTranslated says whether the interactive loop is built:
// the tests of the start-up expect the stand-in's error when it is not.
const interactiveLoopTranslated = false

// _PyRun_InteractiveLoopObject stands for the interactive loop: it raises
// RuntimeError, prints it, and returns -1, as the loop does when it
// cannot start.
func _PyRun_InteractiveLoopObject(ts *ThreadState, fp io.Reader, filename Value, flags *PyCompilerFlags) int {
	PyErr_SetString(ts, PyExc_RuntimeError,
		"orochi: the interactive loop is not supported yet")
	PyErr_Print(ts)
	return -1
}
