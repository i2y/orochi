//go:build linux

package vm

import (
	"bytes"
	"os"
)

// The name of a thread on linux is its comm, which pthread_getname_np reads
// from /proc/self/task/<tid>/comm (glibc's pthread_getname_np). orochi's
// threads are goroutines that have no OS thread of their own, so the name
// is kept in the thread state (ThreadState.threadName; see the top of
// threadmodule.go). The two functions below give it its two initial values.

// threadNameMain returns the name of the main thread of the process: its
// comm, the basename of the executable truncated to 15 bytes, which is what
// pthread_getname_np returns for the main thread (/proc/self/comm is the
// comm of the thread group leader). It is "" where /proc is not mounted.
func threadNameMain() string {
	b, err := os.ReadFile("/proc/self/comm")
	if err != nil {
		return ""
	}
	return string(bytes.TrimSuffix(b, []byte("\n")))
}

// threadNameInherited returns the name of a thread that creator started:
// clone(2) copies the comm of the creator to the new thread, so the new
// thread has the name of the creator until it sets its own.
func threadNameInherited(creator *ThreadState) string {
	return creator.threadName.get()
}
