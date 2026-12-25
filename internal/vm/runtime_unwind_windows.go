package vm

// As in runtime_unwind_unix.go: there are no handlers of signals, buffered files and
// sandbox here.

func sigint_handler(*ThreadState) Value            { return NULL }
func sigint_unwind(ts *ThreadState, handler Value) {}
func files_unwind(ts *ThreadState, mark *HostMark) {}
