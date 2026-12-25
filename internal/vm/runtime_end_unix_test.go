//go:build darwin || linux

package vm

import (
	"os"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

// openSockets returns the descriptors of the process that are sockets.
func openSockets(t *testing.T) map[int]bool {
	t.Helper()
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Fatal(err)
	}
	sockets := map[int]bool{}
	for _, e := range entries {
		var st unix.Stat_t
		if fd, err := strconv.Atoi(e.Name()); err == nil && unix.Fstat(fd, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFSOCK {
			sockets[fd] = true
		}
	}
	return sockets
}

// TestRunEndUnfinishedSocket checks that the end of a run leaves the descriptor 0 of
// the host alone when a socket was just being made: its number is not set yet.
func TestRunEndUnfinishedSocket(t *testing.T) {
	ts := newTestThreadState(t)
	state := socket_get_state(ts)
	if state == nil {
		t.Fatal(formatExceptionForPanic(ts))
	}
	for name, typ := range map[string]*TypeObject{"socket": state.sock_type, "FileIO": &PyFileIO_Type} {
		if o := PyType_GenericAlloc(ts, typ, 0); run_has_descriptor(o) {
			t.Errorf("%s: a new object has a descriptor", name)
		}
	}
	s := sock_new(ts, state.sock_type, nil, nil)
	if run_has_descriptor(s) {
		t.Error("a socket without a descriptor has one")
	}
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	if init_sockobject(ts, state, _PySocketSockObject_CAST(s), fd, unix.AF_UNIX, unix.SOCK_STREAM, 0) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if !run_has_descriptor(s) {
		t.Error("a socket has no descriptor")
	}
	run_close_descriptor(ts, s)
	if run_has_descriptor(s) || unix.Close(fd) != unix.EBADF {
		t.Error("the descriptor of the socket is open")
	}
}

// TestRunEndUnownedDescriptor makes a mistake after the system has given a descriptor
// and before an object has it: the thread closes it on its way out.
func TestRunEndUnownedDescriptor(t *testing.T) {
	ts := newTestThreadState(t)
	mistake := func(f func()) (r any) {
		defer func() { r = recover() }()
		f()
		return nil
	}
	state := socket_get_state(ts)
	if state == nil {
		t.Fatal(formatExceptionForPanic(ts))
	}
	module := PyModule_New(ts, "_socket")
	asModule(module).mdState = state
	before := openSockets(t)
	typ := state.sock_type
	state.sock_type = nil // the objects of the pair cannot be made
	r := mistake(func() { socket_socketpair(ts, module, PyTuple_New(0)) })
	state.sock_type = typ
	if r == nil {
		t.Fatal("no mistake")
	}
	for fd := range openSockets(t) {
		if !before[fd] {
			t.Errorf("the socket %d is open", fd)
		}
	}
	for _, sandbox := range []bool{false, true} {
		var fds [2]int
		if err := unix.Pipe(fds[:]); err != nil {
			t.Fatal(err)
		}
		if sandbox {
			sb, err := NewSandbox(SandboxConfig{})
			if err != nil {
				t.Fatal(err)
			}
			ts.interp.sandbox = sb
		}
		mistake(func() {
			known, unknown := unownedFd{ts, -1}, unownedFd{ts, -1}
			defer known.close()
			defer unknown.close()
			known.fd, unknown.fd = fds[0], fds[1]
			sandboxFdAddHeld(ts, fds[0])
			defer sandboxFdDone(ts, fds[0])
			panic("mistake")
		})
		ts.interp.sandbox = nil
		for _, fd := range fds {
			if unix.Close(fd) != unix.EBADF {
				t.Errorf("sandbox %v: the descriptor %d is open", sandbox, fd)
			}
		}
	}
}
