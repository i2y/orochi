//go:build !darwin && !linux

// The functions of Modules/faulthandler.c of CPython 3.14.6 that the rest
// of the interpreter calls, on the systems where orochi does not build the
// faulthandler module (faulthandlermodule.go builds on darwin and linux):
// the module needs file descriptors, thread names and signals, which these
// systems do not have yet (see signalmodule_windows.go).

package vm

// _PyFaulthandler_Init does nothing: there is no module to enable.
func _PyFaulthandler_Init(ts *ThreadState, enable int) PyStatus {
	return _PyStatus_OK()
}

// _PyFaulthandler_Fini does nothing: there is no module.
func _PyFaulthandler_Fini(interp *Interpreter) {}

// _PyFaulthandler_Crash does nothing: there is no handler.
func _PyFaulthandler_Crash(interp *Interpreter, tstate *ThreadState, r any) {}
