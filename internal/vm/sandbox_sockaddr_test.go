//go:build darwin || linux

package vm

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// TestSandboxAddressFamily checks that a sandbox checks an address by the
// family that the address has, whatever family the socket has by then: the
// code can give the socket another family (its __init__) after the address
// is parsed.
func TestSandboxAddressFamily(t *testing.T) {
	ts := newInitializedThreadState(t)
	state := socket_get_state(ts)
	if state == nil {
		t.Fatal(formatExceptionForPanic(ts))
	}
	dir, err := os.MkdirTemp("", "s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	rw := filepath.Join(dir, "rw")
	if err := os.Mkdir(rw, 0o700); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	sb, err := NewSandbox(SandboxConfig{Write: []string{rw}, Net: []string{"127.0.0.1:9"}, FDs: []int{fd}})
	if err != nil {
		t.Fatal(err)
	}
	ts.interp.sandbox = sb
	t.Cleanup(func() {
		ts.interp.sandbox = nil
		sb.Release()
	})

	// address parses args into an address for a socket of family.
	s := &PySocketSockObject{state: state, errorhandler: set_error}
	s.ObType = state.sock_type
	set_sock_fd(s, SOCKET_T(fd))
	address := func(family int, args Value) (*sock_addr_t, int) {
		t.Helper()
		addr, size := new(sock_addr_t), 0
		s.sock_family = family
		if getsockaddrarg_parse(ts, s, args, addr, &size, "connect") == 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		return addr, size
	}

	// An internet address is checked against the Net entries, whether or not
	// the socket still has the family it was parsed for. The socket keeps the
	// family AF_UNIX, so the check of the socket itself passes.
	for port, want := range map[int64]int{9: 1, 10: 0} {
		args := PyTuple_Pack(PyUnicode_FromString("127.0.0.1"), PyLong_FromLong(port))
		addr, size := address(unix.AF_INET, args)
		s.sock_family = unix.AF_UNIX
		if got := sandbox_sockaddr(ts, s, args, addr, &size, "connect"); got != want {
			t.Errorf("port %d: %d, want %d", port, got, want)
		}
		if want == 0 && !PyErr_ExceptionMatches(ts, PyExc_PermissionError) {
			t.Errorf("port %d: %s", port, formatExceptionForPanic(ts))
		}
		PyErr_Clear(ts)
	}

	// A bind checks the path of a unix address against the Write entries,
	// even when the socket no longer has the family AF_UNIX.
	out := filepath.Join(dir, "out")
	addr, size := address(unix.AF_UNIX, PyUnicode_FromString(out))
	s.sock_family = unix.AF_INET
	if sandbox_bind(ts, sb, s, addr, size) != -1 || ts.errno != posix_errno(errSandboxDenied) {
		t.Errorf("a bind outside of the sandbox: result errno %d", ts.errno)
	}
	if _, err := os.Lstat(out); err == nil {
		t.Error("a bind outside of the sandbox made a socket")
	}
}
