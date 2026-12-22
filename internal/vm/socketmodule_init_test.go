//go:build darwin || linux

package vm

import (
	"testing"

	"golang.org/x/sys/unix"
)

// TestSocketInitSetsStateFirst checks that a socket has the state of the
// module before init_sockobject lets other threads run, which may use the
// socket already: its errors come from the state.
func TestSocketInitSetsStateFirst(t *testing.T) {
	ts := newTestThreadState(t)
	state := socket_get_state(ts)
	if state == nil {
		t.Fatal(formatExceptionForPanic(ts))
	}
	state.defaulttimeout.Store(int64(_PYTIME_FROMSECONDS(1)))
	s := _PySocketSockObject_CAST(PyType_GenericAlloc(ts, state.sock_type, 0))
	// A socket without a descriptor has no mode to set.
	if init_sockobject(ts, state, s, INVALID_SOCKET, unix.AF_INET, unix.SOCK_STREAM, 0) != -1 {
		t.Error("init_sockobject succeeds without a descriptor")
	}
	PyErr_Clear(ts)
	if s.state != state {
		t.Error("the socket has no state")
	}
}
