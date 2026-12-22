//go:build linux

package vm

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func init() {
	signalChildModes["pidfd"] = signalPidfdChild
}

// TestSignalPidfdSendSignalSelf checks signal.pidfd_send_signal to this
// process (pidfd_self): as os.kill, it returns once the hub has had the
// signal, so that its handler runs when the call returns, as in C, whose
// kernel delivers the signal before the call returns. The process is
// given by a /proc/<pid> directory, /proc/self and a pid file descriptor;
// a fault signal goes to faulthandler only when the kernel takes the call,
// which fails with flags that it does not know; a signal to another
// process does not wait.
func TestSignalPidfdSendSignalSelf(t *testing.T) {
	signalChildCheck()
	out, errOut, end := signalRunChild(t, "pidfd", "")
	want := "proc dir True\n" +
		"proc self True\n" +
		"pidfd True\n" +
		"KeyboardInterrupt\n" +
		"fd 0 EBADF\n" +
		"bad flags EINVAL\n" +
		"child True\n"
	if out != want || errOut != "" || end != "exit 0" {
		t.Errorf("got %q, %q, %s; want %q, \"\", exit 0", out, errOut, end, want)
	}
}

// signalPidfdChild sends itself SIGUSR1, whose handler appends to got,
// with signal.pidfd_send_signal through the descriptors of
// TestSignalPidfdSendSignalSelf, then SIGINT, and SIGTERM to a child. The
// pid file descriptor comes from Go, as orochi's os has no pidfd_open.
func signalPidfdChild() {
	ts := signalStart()
	pidfd, err := unix.PidfdOpen(unix.Getpid(), 0)
	if err != nil {
		fmt.Println("pidfd_open:", err)
		os.Exit(1)
	}
	src := fmt.Sprintf(`
import errno, os, signal, subprocess
got = []
signal.signal(signal.SIGUSR1, lambda n, f: got.append(n))
def send(label, fd):
    del got[:]
    signal.pidfd_send_signal(fd, signal.SIGUSR1)
    print(label, got == [signal.SIGUSR1], flush=True)
send('proc dir', os.open('/proc/%%d' %% os.getpid(), os.O_DIRECTORY))
send('proc self', os.open('/proc/self', os.O_DIRECTORY))
send('pidfd', %d)
try:
    signal.pidfd_send_signal(%d, signal.SIGINT)
    print('no KeyboardInterrupt', flush=True)
except KeyboardInterrupt:
    print('KeyboardInterrupt', flush=True)
try:
    signal.pidfd_send_signal(0, signal.SIGINT)
except OSError as e:
    print('fd 0', errno.errorcode[e.errno])
import faulthandler
faulthandler.enable()
try:
    signal.pidfd_send_signal(%d, signal.SIGSEGV, None, 0x100)
except OSError as e:
    print('bad flags', errno.errorcode[e.errno], flush=True)
faulthandler.disable()
child = subprocess.Popen(['sleep', '30'])
signal.pidfd_send_signal(os.open('/proc/%%d' %% child.pid, os.O_DIRECTORY), signal.SIGTERM)
print('child', child.wait() == -signal.SIGTERM, flush=True)
`, pidfd, pidfd, pidfd)
	if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
		os.Exit(1)
	}
	Py_FinalizeEx(ts)
}

// TestSignalAlarmLeft checks what alarm returns of a timer with a part of a
// second left, as observed with the C library's.
func TestSignalAlarmLeft(t *testing.T) {
	defer alarm(0)
	for _, c := range []struct {
		sec, usec int64
		want      uint32
	}{{0, 0, 0}, {0, 100000, 1}, {0, 400000, 1}, {0, 900000, 1}, {1, 200000, 1}, {1, 700000, 2},
		{2, 0, 2}, {2, 300000, 2}, {2, 700000, 3}, {100, 999999, 101}} {
		unix.Setitimer(unix.ITIMER_REAL, unix.Itimerval{Interval: unix.Timeval{Sec: 3}, Value: unix.Timeval{Sec: c.sec, Usec: c.usec}})
		if got := alarm(5); got != c.want {
			t.Errorf("alarm with %d.%06d s left = %d, want %d", c.sec, c.usec, got, c.want)
		}
		if it, err := unix.Getitimer(unix.ITIMER_REAL); err != nil || it.Interval != (unix.Timeval{}) {
			t.Errorf("the interval stays: %v %v", it, err)
		}
	}
	for _, sec := range []uint32{1, 1<<31 - 1, 1 << 31, 1<<32 - 1} {
		alarm(sec)
		if got := alarm(0); got != sec {
			t.Errorf("alarm(0) after alarm(%d) = %d", sec, got)
		}
	}
}
