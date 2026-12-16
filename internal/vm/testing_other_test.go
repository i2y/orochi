//go:build !linux

package vm

// nameTestProcess does nothing: the main thread has no name on darwin.
func nameTestProcess() {}
