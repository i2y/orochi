//go:build darwin || linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/i2y/orochi/internal/cpytest"
)

// fionread is FIONREAD, which package unix has as TIOCINQ, and on Linux only.
var fionread = map[string]uint{"darwin": 0x4004667f, "linux": 0x541b}[runtime.GOOS]

func init() {
	unread = func(r *os.File) (n int, err error) {
		c, err := r.SyscallConn()
		if err != nil {
			return 0, err
		}
		if e := c.Control(func(fd uintptr) { n, err = unix.IoctlGetInt(int(fd), fionread) }); e != nil {
			err = e
		}
		return n, err
	}
}

// A signal that the program does not handle takes its default action, as
// in CPython's python3: SIGALRM, SIGUSR1 and the others that Go's runtime
// ignores end the process.
func TestUnhandledSignalEndsCommand(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGALRM, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGVTALRM} {
		src := fmt.Sprintf("import os, time\nos.kill(os.getpid(), %d)\ntime.sleep(60)\nprint('alive')", int(sig))
		err := runCommand(t, "-I", "-c", src)
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Errorf("%v: the command ended with %v, want death by the signal", sig, err)
			continue
		}
		ws, ok := exitErr.Sys().(syscall.WaitStatus)
		if !ok || !ws.Signaled() || ws.Signal() != sig {
			t.Errorf("%v: the command ended with %v, want death by the signal", sig, err)
		}
	}
}

// signal.getsignal reports SIG_DFL for them, and a handler, SIG_IGN and
// SIG_DFL set again behave as in CPython.
func TestSignalActionsOfCommand(t *testing.T) {
	src := `import os, signal, time
assert signal.getsignal(signal.SIGUSR1) == signal.SIG_DFL
assert signal.getsignal(signal.SIGALRM) == signal.SIG_DFL
got = []
signal.signal(signal.SIGUSR1, lambda s, f: got.append(s))
os.kill(os.getpid(), signal.SIGUSR1)
while not got: time.sleep(0.001)
assert got == [signal.SIGUSR1], got
signal.signal(signal.SIGUSR1, signal.SIG_IGN)
os.kill(os.getpid(), signal.SIGUSR1)
time.sleep(0.1)
signal.signal(signal.SIGUSR1, signal.SIG_DFL)
os.kill(os.getpid(), signal.SIGUSR1)
time.sleep(60)
`
	err := runCommand(t, "-I", "-c", src)
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("the command ended with %v, want death by SIGUSR1", err)
	}
	ws, ok := exitErr.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() || ws.Signal() != syscall.SIGUSR1 {
		t.Fatalf("the command ended with %v, want death by SIGUSR1", err)
	}
}

// The command starts with the signal mask that it inherits, as python3
// does: a blocked signal stays pending, whoever sends it, and takes its
// action when it is unblocked. Its own children get the mask too. (The
// signals that Go's runtime unblocks when it starts, SIGTERM among them, are
// not inherited.)
func TestCommandInheritsSignalMask(t *testing.T) {
	child := `import os, signal, subprocess, sys
mask = {signal.SIGUSR1, signal.SIGUSR2}
assert signal.pthread_sigmask(signal.SIG_BLOCK, []) == mask
if sys.argv[1] == 'outer':
    subprocess.run([sys.executable, '-I', '-c', sys.argv[2], 'inner'], check=True)
signal.raise_signal(signal.SIGUSR1)
os.kill(os.getpid(), signal.SIGUSR2)
assert signal.sigwait([signal.SIGUSR2]) == signal.SIGUSR2
assert signal.sigpending() == {signal.SIGUSR1}, signal.sigpending()
got = []
signal.signal(signal.SIGUSR1, lambda s, f: got.append(s))
signal.pthread_sigmask(signal.SIG_UNBLOCK, mask)
assert got == [signal.SIGUSR1], got
os.kill(os.getpid(), signal.SIGUSR1)
assert got == [signal.SIGUSR1] * 2, got
if sys.argv[1] == 'outer':
    os.kill(os.getpid(), signal.SIGUSR2)
    signal.pause()
`
	src := `import os, signal, subprocess, sys
child = sys.argv[1]
args = [sys.executable, '-I', '-c', child, 'outer', child]
pid = os.posix_spawn(sys.executable, args, os.environ, setsigmask=[signal.SIGUSR1, signal.SIGUSR2])
print(os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]), flush=True)
signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGUSR1, signal.SIGUSR2])
print(subprocess.run(args, start_new_session=True).returncode, flush=True)
`
	cmd := cpytest.Child(t, os.Args[0], "-I", "-c", src, child)
	cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
	out, err := cmd.CombinedOutput()
	if want := fmt.Sprintf("-%d\n-%[1]d\n", int(syscall.SIGUSR2)); err != nil || string(out) != want {
		t.Errorf("%v, output:\n%s\nwant:\n%s", err, out, want)
	}
}

// The command closes and replaces descriptors that it did not open, as
// daemons do, and those of Go's runtime are not among them: its timers, its
// threads and its signals go on.
func TestCommandKeepsRuntimeDescriptors(t *testing.T) {
	src := `import errno, os, signal, subprocess, sys, threading, time
def close(fd):
    try:
        os.close(fd)
    except OSError as e:
        assert e.errno == errno.EBADF, e
if sys.argv[1] == 'closerange':
    os.closerange(3, 256)
    os.closerange(3, 1024)
elif sys.argv[1] == 'close':
    for fd in range(3, 1024):
        close(fd)
elif sys.argv[1] == 'listing':
    for fd in os.listdir('/dev/fd'):
        if int(fd) > 2:
            close(int(fd))
elif sys.argv[1] == 'dup2':
    null = os.dup2(os.open('/dev/null', os.O_RDONLY), 1000)
    busy = []
    for fd in range(3, 1000):
        try:
            os.dup2(null, fd)
        except OSError as e:
            assert e.errno == errno.EBADF, e
            busy.append(fd)
    assert len(busy) <= 3 and all(fd > 200 for fd in busy), busy
    os.closerange(3, 1024)
for i in range(3):
    thread = threading.Thread(target=time.sleep, args=(0.01,))
    thread.start()
    thread.join()
    got = []
    signal.signal(signal.SIGUSR1, lambda *args: got.append(args[0]))
    os.kill(os.getpid(), signal.SIGUSR1)
    while not got: time.sleep(0.001)
    assert got == [signal.SIGUSR1], got
    assert subprocess.check_output(['/bin/echo', 'child']) == b'child\n'
print('done')
`
	for _, mode := range []string{"closerange", "close", "listing", "dup2"} {
		cmd := cpytest.Child(t, os.Args[0], "-I", "-c", src, mode)
		cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
		if out, err := cmd.CombinedOutput(); err != nil || string(out) != "done\n" {
			t.Errorf("%s: %v, output:\n%.2000s", mode, err, out)
		}
	}
}

// A program that closes every descriptor that it does not know, as a daemon
// does, or that gives a file a low number, runs on: the descriptors of Go's
// runtime are not its own.
func TestDescriptorsOfCommand(t *testing.T) {
	src := `import os, select, signal, sys, threading, time
print(os.open(os.devnull, os.O_RDONLY), os.pipe())
os.dup2(1, 9)
def use():
    # A timer, a signal and a wait: what Go's runtime needs its own for.
    got = []
    signal.signal(signal.SIGUSR1, lambda s, f: got.append(s))
    os.kill(os.getpid(), signal.SIGUSR1)
    while not got: time.sleep(0.001)
    t = threading.Timer(0.01, got.append, ['timer'])
    t.start()
    t.join()
    r, w = os.pipe()
    print(got, select.select([r], [], [], 0.01), select.select([], [w], [], 60) == ([], [w], []))
    os.close(r)
    os.close(w)
    return r, w
print(use())
os.closerange(3, 256)
print(use())
for fd in range(3, 256):
    try:
        os.close(fd)
    except OSError as e:
        if e.errno != 9:
            raise
    else:
        print('closed', fd)
print(use())
def is_open(fd):
    try:
        os.fstat(fd)
    except OSError:
        return False
    return True
print([fd for fd in range(256) if is_open(fd)])
for fd in range(200):
    if not is_open(fd):
        try:
            print(os.dup2(fd, 3))
        except OSError as e:
            if e.errno != 9:
                raise
time.sleep(0.05)
print(use())
`
	want, err := cpytest.Command(t, "-c", src).CombinedOutput()
	if err != nil {
		t.Fatalf("CPython: %v\n%s", err, want)
	}
	cmd := cpytest.Child(t, os.Args[0], "-P", "-s", "-B", "-c", src)
	cmd.Env = append(cpytest.Env(), "OROCHI_TEST_MAIN=1")
	got, err := cmd.CombinedOutput()
	if err != nil || string(got) != string(want) {
		t.Errorf("%v, got\n%s\nwant\n%s", err, got, want)
	}
}

// A program can give a file every number below its limit with os.dup2, also
// while signals and waits work on descriptors that orochi opens for itself.
func TestEveryDescriptorOfCommand(t *testing.T) {
	src := `import os, resource, select, signal, sys, threading, time
print(resource.getrlimit(resource.RLIMIT_NOFILE)[0] == int(sys.argv[1]))
got = []
signal.signal(signal.SIGUSR1, lambda s, f: got.append(s))
def wait():
    # A signal ends the wait of a read, which starts again.
    r, w = os.pipe()
    n = len(got)
    def other():
        time.sleep(0.05) # mostly the read waits then
        os.kill(os.getpid(), signal.SIGUSR1)
        while len(got) == n: time.sleep(0.001)
        os.write(w, b'x')
    t = threading.Thread(target=other)
    t.start()
    print(os.read(r, 1), select.select([r], [], [], 0.01), len(got))
    t.join()
    os.close(r)
    os.close(w)
wait()
def is_open(fd):
    try:
        os.fstat(fd)
    except OSError:
        return False
    return True
try:
    os.dup2(1000, 255)
except OSError as e:
    print(e, is_open(255))
null = os.open(os.devnull, os.O_RDONLY)
new = [fd for fd in range(256) if not is_open(fd)]
print(new == [os.dup2(null, fd) for fd in new], new[0], new[-1])
print(all(os.path.sameopenfile(null, fd) for fd in new))
try:
    print(os.dup2(null, int(sys.argv[1])))
except OSError as e:
    print(e)
for fd in new[-8:]:
    os.close(fd)
wait()
print([fd for fd in new[:-8] if not os.path.sameopenfile(null, fd)])
`
	for _, limit := range []string{"256", "300", "1024"} {
		args := []string{"-c", `ulimit -S -n $0 && exec "$@"`, limit}
		python := cpytest.Command(t, "-c", src, limit)
		python.Args = append(append([]string{"sh"}, args...), append([]string{python.Path}, python.Args[1:]...)...)
		python.Path = "/bin/sh"
		want, err := python.CombinedOutput()
		if err != nil {
			t.Fatalf("limit %s: CPython: %v\n%s", limit, err, want)
		}
		cmd := cpytest.Child(t, "/bin/sh", append(args, os.Args[0], "-P", "-s", "-B", "-c", src, limit)...)
		cmd.Env = append(cpytest.Env(), "OROCHI_TEST_MAIN=1")
		got, err := cmd.CombinedOutput()
		if err != nil || string(got) != string(want) {
			t.Errorf("limit %s: %v, got\n%s\nwant\n%s", limit, err, got, want)
		}
	}
}

// A standard input in non-blocking mode, which makes Go's runtime start its
// poller before main, and a limit of open files that leaves no room above the
// program's numbers: the program runs in both, and has the number 3 in the
// first.
func TestDescriptorsOfCommandAtStart(t *testing.T) {
	src := `import os, resource, sys, threading
if sys.argv[1] == 'stdin':
    print(os.get_blocking(0), os.open(os.devnull, os.O_RDONLY), os.pipe(), os.dup2(1, 9))
else:
    print(resource.getrlimit(resource.RLIMIT_NOFILE))
    resource.setrlimit(resource.RLIMIT_NOFILE, (64, 64))
os.closerange(3, 256)
t = threading.Timer(0.01, print, ['timer'])
t.start()
t.join()
`
	for _, how := range []string{"stdin", "64", "256"} {
		run := func(cmd *exec.Cmd) string {
			if how == "stdin" {
				outer := cpytest.Command(t, "-c", `import os, sys
r, w = os.pipe()
os.set_blocking(r, False)
os.dup2(r, 0)
os.close(r)
os.execv(sys.argv[1], sys.argv[1:])
`, cmd.Path)
				cmd.Path, cmd.Args = outer.Path, append(outer.Args, cmd.Args[1:]...)
			} else {
				cmd.Args = append([]string{"sh", "-c", `ulimit -n $0 && exec "$@"`, how, cmd.Path}, cmd.Args[1:]...)
				cmd.Path = "/bin/sh"
			}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Errorf("%s: %v\n%.2000s", how, err, out)
			}
			return string(out)
		}
		want := run(cpytest.Command(t, "-c", src, how))
		cmd := cpytest.Child(t, os.Args[0], "-P", "-s", "-B", "-c", src, how)
		cmd.Env = append(cpytest.Env(), "OROCHI_TEST_MAIN=1")
		if got := run(cmd); got != want {
			t.Errorf("%s: got\n%s\nwant\n%s", how, got, want)
		}
	}
}

// orochi -m venv DIR makes an environment with pip, as CPython's does: venv
// starts DIR/bin/orochi-main -m ensurepip, which installs the pip wheel that
// the embedded standard library carries. The environment's python is a
// symlink to the test binary, so the children run as the command through
// OROCHI_TEST_MAIN, which they inherit.
func TestVenvInstallsPip(t *testing.T) {
	if testing.Short() {
		t.Skip("venv runs ensurepip, which takes seconds")
	}
	dir := filepath.Join(t.TempDir(), "env")
	run := func(args ...string) string {
		t.Helper()
		cmd := cpytest.Child(t, os.Args[0], args...)
		cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("orochi %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("-m", "venv", dir)
	python := filepath.Join(dir, "bin", "python")
	runPython := func(args ...string) string {
		t.Helper()
		cmd := cpytest.Child(t, python, args...)
		cmd.Env = append(os.Environ(), "OROCHI_TEST_MAIN=1")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("python %v: %v", args, err)
		}
		return string(out)
	}
	if got := runPython("-m", "pip", "--version"); !strings.HasPrefix(got, "pip 26.3 from ") {
		t.Errorf("python -m pip --version printed %q, want pip 26.3", got)
	}
	if got := runPython("-m", "pip", "list", "--format=freeze"); !strings.Contains(got, "pip==26.3\n") {
		t.Errorf("python -m pip list printed %q, want pip==26.3", got)
	}
}
