//go:build !darwin && !linux

package vm

// fileWritersForget does nothing: there are no files here (dropped_files.go).
func fileWritersForget(ts *ThreadState) {}
