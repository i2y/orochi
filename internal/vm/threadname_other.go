//go:build !linux

package vm

// threadNameMain returns the name of the main thread of the process: on
// darwin pthread_getname_np gives the main thread an empty name.
func threadNameMain() string { return "" }

// threadNameInherited returns the name of a thread that creator started: on
// darwin a new thread has an empty name until it sets one.
func threadNameInherited(creator *ThreadState) string { return "" }
