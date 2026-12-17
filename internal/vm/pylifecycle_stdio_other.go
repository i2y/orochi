//go:build !darwin && !linux

// create_stdio of Python/pylifecycle.c for the platforms whose _io
// module is not built: stdio.go's text streams
// (pylifecycle_stdio_fallback.go).

package vm

// stdioIOModule stands for the _io module where there is none.
func stdioIOModule(ts *ThreadState, config *PyConfig) Value { return Py_None }

// create_stdio returns the standard stream name, for writing when
// write_mode is set, with encoding and errors.
func create_stdio(tstate *ThreadState, config *PyConfig, ioModule Value, f any, write_mode int, name string, encoding, errors string) Value {
	return create_stdio_fallback(tstate, config, ioModule, f, write_mode, name, encoding, errors)
}
