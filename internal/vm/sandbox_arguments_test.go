//go:build darwin || linux

package vm

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// TestSandboxArguments checks which flags, options and modes of system calls
// a sandbox lets through. A recorder takes the place of the system calls: no
// value of the test reaches the kernel.
func TestSandboxArguments(t *testing.T) {
	rw := t.TempDir()
	sb, err := NewSandbox(SandboxConfig{Read: []string{testStdlibDir, PREFIX}, Write: []string{rw}, Net: []string{"192.0.2.1:9"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sb.Release)
	ts := newSubinterpRunWith(t, strings.NewReader(""), io.Discard, func() string { return "" }, func(config *PyConfig) { config.Sandbox = sb })
	if e := subinterpExec(ts, fmt.Sprintf(`
import fcntl, os, resource, select, socket, time
path = %q
f = open(path, 'wb', buffering=0)
fd = f.fileno()
tcp, udp6 = socket.socket(), None
a, b = socket.socketpair()
kq = select.kqueue() if hasattr(select, 'kqueue') else None
ep = select.epoll() if hasattr(select, 'epoll') else None
def call(f):
    try:
        return f()
    except OSError as e:
        return type(e).__name__, e.errno
`, rw+"/f")); e != "" {
		t.Fatal(e)
	}
	var recorded []uint64
	sb.record = func(value uint64) { recorded = append(recorded, value) }
	defer func() { sb.record = nil }()

	const refused, passed = "('PermissionError', 1)", "('OSError', 22)"
	check := func(call string, value int, allowed bool) {
		t.Helper()
		recorded = nil
		want := refused
		if allowed {
			want = passed
		}
		if got := subinterpEval(t, ts, "call(lambda: "+fmt.Sprintf(call, value)+")"); got != want || (len(recorded) == 1) != allowed {
			t.Errorf(call+": %s with the system calls %#x, want %s", value, got, recorded, want)
		}
	}
	// Each call, with the values that it may have; of a set of flags, each.
	type call struct {
		call  string
		flags bool
		known []int
	}
	calls := []call{
		{"fcntl.flock(fd, %d)", false, []int{LOCK_SH, LOCK_EX, LOCK_UN, LOCK_SH | LOCK_NB, LOCK_EX | LOCK_NB, LOCK_UN | LOCK_NB}},
		{"fcntl.lockf(fd, fcntl.LOCK_EX, 0, 0, %d)", false, []int{unix.SEEK_SET, unix.SEEK_CUR, unix.SEEK_END}},
		{"os.lseek(fd, 0, %d)", false, []int{unix.SEEK_SET, unix.SEEK_CUR, unix.SEEK_END, unix.SEEK_DATA, unix.SEEK_HOLE}},
		{"f.seek(0, %d)", false, []int{unix.SEEK_SET, unix.SEEK_CUR, unix.SEEK_END, unix.SEEK_DATA, unix.SEEK_HOLE}},
		{"a.shutdown(%d)", false, []int{unix.SHUT_RD, unix.SHUT_WR, unix.SHUT_RDWR}},
		{"resource.getrusage(%d)", false, sandbox_rusage_who},
		{"os.open(path, %d)", true, []int{unix.O_WRONLY, unix.O_RDWR, unix.O_APPEND, unix.O_CREAT, unix.O_EXCL, unix.O_TRUNC, unix.O_CLOEXEC,
			unix.O_DIRECTORY, unix.O_NOFOLLOW, unix.O_NONBLOCK, unix.O_NOCTTY, unix.O_SYNC, unix.O_DSYNC}},
		{"a.send(b'x', %d)", true, []int{unix.MSG_OOB, unix.MSG_DONTWAIT, unix.MSG_NOSIGNAL}},
		{"a.sendmsg([b'x'], [], %d)", true, []int{unix.MSG_OOB, unix.MSG_DONTWAIT, unix.MSG_NOSIGNAL}},
		{"b.recv(1, %d)", true, []int{unix.MSG_OOB, unix.MSG_PEEK, unix.MSG_WAITALL, unix.MSG_DONTWAIT}},
		{"b.recvfrom(1, %d)", true, []int{unix.MSG_OOB, unix.MSG_PEEK, unix.MSG_WAITALL, unix.MSG_DONTWAIT}},
		{"b.recvmsg(1, 0, %d)", true, []int{unix.MSG_OOB, unix.MSG_PEEK, unix.MSG_WAITALL, unix.MSG_DONTWAIT}},
		{"tcp.setsockopt(socket.SOL_SOCKET, %d, 1)", false, []int{unix.SO_REUSEADDR, unix.SO_REUSEPORT, unix.SO_KEEPALIVE, unix.SO_RCVBUF}},
		{"tcp.getsockopt(socket.SOL_SOCKET, %d)", false, []int{unix.SO_REUSEADDR, unix.SO_ERROR, unix.SO_TYPE}},
		{"tcp.getsockopt(socket.SOL_SOCKET, %d, 8)", false, []int{unix.SO_REUSEADDR, unix.SO_LINGER}},
	}
	for _, c := range time_clock_macros {
		for _, f := range []string{"clock_gettime", "clock_gettime_ns", "clock_getres"} {
			check("time."+f+"(%d)", int(c.value), true)
		}
	}
	if socket_linux {
		calls = append(calls,
			call{"os.pipe2(%d)", true, []int{unix.O_CLOEXEC, unix.O_NONBLOCK}},
			call{"ep.register(a, %d)", true, []int{1, 2, 4, 0x2000, 1 << 28, 1 << 30, 1 << 31}},
		)
	}
	for _, c := range calls {
		union := 0
		for _, known := range c.known {
			check(c.call, known, true)
			union |= known
		}
		unknown := []int{12345678, -2, 77, 1 << 29}
		if c.flags {
			unknown = []int{1 << 27, union | 1<<27}
		}
		for _, value := range unknown {
			check(c.call, value, false)
		}
	}
	for _, f := range []string{"clock_gettime", "clock_gettime_ns", "clock_getres"} {
		check("time."+f+"(%d)", 12345, false)
		check("time."+f+"(%d)", -6, false) // on linux a clock of a process
	}
	// os.access answers, as for a mode that the system does not know.
	recorded = nil
	if got := subinterpEval(t, ts, "os.access(path, 1 << 9), os.access(path, os.R_OK)"); got != "(False, True)" || recorded != nil {
		t.Errorf("access: %s with the system calls %#x", got, recorded)
	}
	if socket_linux {
		return
	}
	// The flags and the filter flags of kqueue.
	check("kq.control([select.kevent(a, select.KQ_FILTER_READ, select.KQ_EV_ADD, %d)], 0)", 0, true)
	check("kq.control([select.kevent(a, select.KQ_FILTER_READ, select.KQ_EV_ADD, %d)], 0)", 1<<20, false)
	check("kq.control([select.kevent(a, select.KQ_FILTER_READ, select.KQ_EV_ADD | %d)], 0)", 0x100, false)
	recorded = nil
	if got := subinterpEval(t, ts, "call(lambda: kq.control([select.kevent(a, select.KQ_FILTER_READ, select.KQ_EV_DELETE | select.KQ_EV_EOF, 54)], 0))"); got != passed || !slices.Equal(recorded, []uint64{2}) {
		t.Errorf("the change that deletes an event: %s with the system calls %#x", got, recorded)
	}
}
