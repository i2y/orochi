//go:build !darwin && !linux

package vm

// sysStreamsHeld leaves out none of the standard streams where there is no
// _io module (see gcmodule_stdio_unix.go).
func sysStreamsHeld(ts *ThreadState) []*Object { return nil }

// unopenedFileIO is false where there is no _io module.
func unopenedFileIO(o *Object) bool { return false }
