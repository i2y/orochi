//go:build !darwin && !linux

package vm

// fileWritersForget does nothing: there are no files here (dropped_files.go).
func fileWritersForget(ts *ThreadState) {}

// collectDescriptors is dropped_files.go's.
func collectDescriptors(ts *ThreadState) bool { return false }

// settleAccept is dropped_files.go's.
func settleAccept(ts *ThreadState, fd int) {}

// nativeFinalizer is dropped_files.go's.
func nativeFinalizer(o *Object) bool { return false }
