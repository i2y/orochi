//go:build darwin || linux

package vm

import (
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
)

// closeAllPrograms are programs that take every descriptor number that they
// do not know, as daemons do, and then use what the Go runtime needs its own
// descriptors for: signals, timers, threads and waits.
var closeAllPrograms = []struct{ name, src string }{
	{"closerange", "os.closerange(3, 256)"},
	{"closerange beyond", "os.closerange(3, 100000)"},
	{"close", "for fd in range(3, 256):\n    try: os.close(fd)\n    except OSError as e: assert e.errno == 9, e"},
	{"open closefd", "for fd in range(3, 256):\n    try: open(fd, 'rb', 0, closefd=True).close()\n    except OSError as e: pass"},
	{"socket", "for fd in range(3, 256):\n    try: socket.close(fd)\n    except OSError as e: assert e.errno == 9, e"},
	{"write", "for fd in range(3, 256):\n    try: os.write(fd, b'x' * 100)\n    except OSError as e: pass"},
	{"set flags", "for fd in range(3, 256):\n    try: os.set_blocking(fd, False); os.set_inheritable(fd, True); fcntl.fcntl(fd, fcntl.F_SETFL, 0)\n    except OSError as e: pass"},
	{"dup", "for fd in range(3, 64):\n    try: os.write(os.dup(fd), b'x' * 100)\n    except OSError as e: assert e.errno == 9, e"},
	{"dup2", "for fd in range(3, 64):\n    try: os.dup2(1, fd)\n    except OSError as e: assert e.errno == 9, e"},
	{"read", "for fd in range(3, 64):\n    try: os.set_blocking(fd, False); os.read(fd, 100)\n    except OSError as e: pass"},
}

const closeAllEpilogue = `
print('taken', flush=True)
time.sleep(0.01)
t = threading.Thread(target=time.sleep, args=(0.01,))
t.start()
t.join()
got = []
signal.signal(signal.SIGALRM, lambda s, f: got.append(s))
for i in range(3):
    signal.setitimer(signal.ITIMER_REAL, 0.01)
    while len(got) == i:
        time.sleep(0.005)
print(got == [signal.SIGALRM] * 3)
print(select.select([], [], [], 0.01))
r, w = os.pipe()
os.write(w, b'abc')
print(select.select([r], [], [], 5)[0] == [r], os.read(r, 5))
a, b = socket.socketpair()
a.settimeout(5)
b.send(b'x')
print(a.recv(5))
`

const closeAllPrologue = "import os, select, signal, threading, time, socket, fcntl\nsignal.signal(signal.SIGUSR1, lambda *a: None)\ntime.sleep(0.001)\n"

// TestRuntimeDescriptors checks that Python code cannot close, replace or
// use the descriptors of the Go runtime: for it they are not open, as in
// CPython, which has none at their numbers.
func TestRuntimeDescriptors(t *testing.T) {
	const env = "OROCHI_RUNTIME_FDS_CHILD"
	if name := os.Getenv(env); name != "" {
		for _, p := range closeAllPrograms {
			if p.name == name {
				out, errOut, status := runOrochi(closeAllPrologue + p.src + closeAllEpilogue)
				os.Stdout.WriteString(out + errOut)
				os.Exit(status)
			}
		}
	}
	for _, p := range closeAllPrograms {
		t.Run(p.name, func(t *testing.T) {
			want, wantErr, wantStatus := runCPythonFull(t, closeAllPrologue+p.src+closeAllEpilogue)
			cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestRuntimeDescriptors$")
			cmd.Env = append(os.Environ(), env+"="+p.name)
			out, err := cmd.CombinedOutput()
			got := string(out)
			if i := strings.Index(got, "goroutine "); i >= 0 {
				got = got[:i]
			}
			if got != want+wantErr || cmd.ProcessState.ExitCode() != wantStatus {
				t.Errorf("got %v\n%s\nwant status %d\n%s%s", err, got, wantStatus, want, wantErr)
			}
		})
	}
}

// TestRuntimeDescriptorsAfterNotify is TestRuntimeDescriptors in a Go program
// that called signal.Notify before it started the interpreter, also with many
// descriptors of its own. The signals that the program catches still arrive.
func TestRuntimeDescriptorsAfterNotify(t *testing.T) {
	const env = "OROCHI_RUNTIME_FDS_NOTIFY_CHILD"
	const prologue = "import os, select, signal, threading, time, socket, fcntl\n"
	if name := os.Getenv(env); name != "" {
		name, many := strings.CutPrefix(name, "many ")
		if many {
			for range 300 {
				if _, err := syscall.Open(os.DevNull, syscall.O_RDONLY|syscall.O_CLOEXEC, 0); err != nil {
					t.Fatal(err)
				}
			}
		}
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGUSR2)
		for _, p := range closeAllPrograms {
			if p.name == name {
				out, errOut, status := runOrochi(prologue + p.src + closeAllEpilogue)
				syscall.Kill(os.Getpid(), syscall.SIGUSR2)
				select {
				case <-c:
				case <-time.After(10 * time.Second):
					out += "the signal of the program did not arrive\n"
				}
				os.Stdout.WriteString(out + errOut)
				os.Exit(status)
			}
		}
	}
	for _, name := range []string{"closerange", "closerange beyond", "close", "socket", "write", "dup2", "many closerange beyond"} {
		t.Run(name, func(t *testing.T) {
			src := ""
			for _, p := range closeAllPrograms {
				if p.name == strings.TrimPrefix(name, "many ") {
					src = prologue + p.src + closeAllEpilogue
				}
			}
			want, wantErr, wantStatus := runCPythonFull(t, src)
			cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestRuntimeDescriptorsAfterNotify$")
			cmd.Env = append(os.Environ(), env+"="+name)
			out, err := cmd.CombinedOutput()
			got, _, _ := strings.Cut(string(out), "goroutine ")
			if got != want+wantErr || cmd.ProcessState.ExitCode() != wantStatus {
				t.Errorf("got %v\n%s\nwant status %d\n%s%s", err, got, wantStatus, want, wantErr)
			}
		})
	}
}
