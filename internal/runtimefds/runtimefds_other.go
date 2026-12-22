//go:build !darwin && !linux

package runtimefds

// Free does nothing here: Go's runtime has no file descriptors of its own
// that Python code reaches.
func Free() {}
