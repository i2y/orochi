// Translates Modules/signalmodule.c of CPython 3.14.6: signals.
//
// orochi: not translated yet. Until it is, no signal handler runs, and
// PyErr_CheckSignals, which reports the signals that arrived, has none to
// report.

package vm

// PyErr_CheckSignals runs the Python handlers of the signals that arrived
// and returns -1 if one raised.
func PyErr_CheckSignals(ts *ThreadState) int {
	return _PyErr_CheckSignalsTstate(ts)
}

// _PyErr_CheckSignalsTstate is PyErr_CheckSignals.
func _PyErr_CheckSignalsTstate(ts *ThreadState) int {
	return 0
}
