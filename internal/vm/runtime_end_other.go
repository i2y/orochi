//go:build !darwin && !linux

package vm

// run_close_descriptor does nothing: the collector closes the os.Files of
// the platforms without FileIO and sockets of their own.
func run_close_descriptor(ts *ThreadState, o Value) {}

func run_has_descriptor(o Value) bool { return false }
