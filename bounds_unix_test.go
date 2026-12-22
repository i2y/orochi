//go:build darwin || linux

package orochi

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The bounds of a Run in a sandbox, and what the calls that a Run gave up
// may do after it.

// startSandboxed starts an interpreter whose sandbox lets the code read lib
// and read, and write write.
func startSandboxed(t *testing.T, read, write []string) *testInterpreter {
	t.Helper()
	lib, err := filepath.Abs(filepath.Join("third_party", "cpython-src", "Lib"))
	if err != nil {
		t.Fatal(err)
	}
	return startTestInterpreter(t, func(o *Options) {
		o.CancelGrace = boundsGrace
		o.Sandbox = &Sandbox{Read: append([]string{lib}, read...), Write: write, Net: []string{"127.0.0.1"}}
	})
}

// givenUpCalls returns the number of the goroutines of calls that Runs gave
// up, those of other tests included. No other Run may be under way.
func givenUpCalls(t *testing.T) int {
	t.Helper()
	var buf bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&buf, 1); err != nil {
		t.Fatal(err)
	}
	n, count := 0, 0
	for s := bufio.NewScanner(&buf); s.Scan(); {
		if first, _, ok := strings.Cut(s.Text(), " @ "); ok {
			count, _ = strconv.Atoi(first)
		} else if strings.Contains(s.Text(), "vm.cancel_call[") {
			n += count
			count = 0
		}
	}
	return n
}

// sandboxForms are programs that try to keep a Run from returning in a
// sandbox. ro is a directory that the code may only read, with the FIFO f.
var sandboxForms = []struct{ name, setup, src string }{
	{"fifo", "", "os.open(ro + '/f', os.O_RDONLY)"},
	{"fifo_threads", "threading.Thread(target=time.sleep, args=(3,), daemon=True).start()", "open(ro + '/f')"},
	{"pipe_write", "r, w = os.pipe()", "while True: os.write(w, bytes(1 << 20))"},
	{"pipe_read", "r, w = os.pipe()", "os.read(r, 1)"},
	{"recv_waitall", "import socket\na, b = socket.socketpair(); a.send(b'x')", "b.recv(10, socket.MSG_WAITALL)"},
	{"accept", "import socket\nl = socket.create_server(('127.0.0.1', 0))", "l.accept()"},
	{"tcdrain", "import termios\nm, s = os.openpty(); os.write(s, b'x')", "termios.tcdrain(s); time.sleep(1e6)"},
}

func TestRunBoundsInSandbox(t *testing.T) {
	for _, f := range sandboxForms {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			ro := t.TempDir()
			if err := unix.Mkfifo(filepath.Join(ro, "f"), 0o600); err != nil {
				t.Fatal(err)
			}
			it := startSandboxed(t, []string{ro}, nil)
			t.Cleanup(func() {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				bounded(t, "the close of the interpreter", func() { it.closeContext(ctx, 0) })
			})
			if err := it.Exec(context.Background(), boundsPrelude+"ro = "+pyRepr(ro)+"\n"+f.setup); err != nil {
				t.Fatal(tracebackOf(err))
			}
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			var err error
			if bounded(t, "Run", func() { err = it.Exec(ctx, f.src) }) && !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Run returned %v, want context.DeadlineExceeded", err)
			}
		})
	}
}

// TestRunBoundsReadOnlyFIFO: the open of a FIFO that the user may only read
// has no other end that the Run could open.
func TestRunBoundsReadOnlyFIFO(t *testing.T) {
	name := filepath.Join(t.TempDir(), "f")
	if err := unix.Mkfifo(name, 0o400); err != nil {
		t.Fatal(err)
	}
	it := startBounds(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var err error
	if bounded(t, "Run", func() { err = it.Exec(ctx, "open("+pyRepr(name)+")") }) && !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Run returned %v, want context.DeadlineExceeded", err)
	}
	// End the open.
	if err := os.Chmod(name, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	f.Close()
}

// TestRunBoundsSemaphoreFile: on linux a semaphore is a file, whose lock the
// code can hold itself. That keeps no other interpreter waiting.
func TestRunBoundsSemaphoreFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the semaphores of this system are not files")
	}
	const setup = `
import _multiprocessing, fcntl, os
name = '/orochi-test-%d-%d' % (os.getpid(), id(object()))
sem = _multiprocessing.SemLock(1, 1, 1, name, False)
file = open(os.environ.get('TMPDIR', '/tmp') + '/.orochi-sem-' + name.encode().hex())
os.unlink(file.name)
`
	it, other := startBounds(t), startBounds(t)
	for _, i := range []*testInterpreter{it, other} {
		if err := i.Exec(context.Background(), setup); err != nil {
			t.Fatal(tracebackOf(err))
		}
	}
	if err := it.Exec(context.Background(), "fcntl.flock(file, fcntl.LOCK_EX)"); err != nil {
		t.Fatal(tracebackOf(err))
	}
	for _, src := range []string{"sem.acquire()", "sem.acquire(False)", "sem._get_value()", "sem.release()"} {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		var err, otherErr error
		ok := bounded(t, src, func() {
			done := make(chan struct{})
			go func() {
				defer close(done)
				time.Sleep(50 * time.Millisecond)
				otherErr = other.Exec(context.Background(), "assert sem.acquire(); assert sem._get_value() == 0; sem.release()")
			}()
			err = it.Exec(ctx, src)
			<-done
		})
		cancel()
		if !ok {
			return
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %v, want context.DeadlineExceeded", src, err)
		}
		if otherErr != nil {
			t.Error(tracebackOf(otherErr))
		}
	}
	if err := it.Exec(context.Background(), "file.close(); assert sem.acquire(); sem.release()"); err != nil {
		t.Error(tracebackOf(err))
	}
}

// TestGivenUpCalls: the calls that go on after their Runs, each of which
// holds a thread of the process, do not pile up over the Runs of an
// interpreter, and end with a sandboxed interpreter.
func TestGivenUpCalls(t *testing.T) {
	before := givenUpCalls(t)
	it := startSandboxed(t, nil, nil)
	if err := it.Exec(context.Background(), "import os\npipes = []"); err != nil {
		t.Fatal(tracebackOf(err))
	}
	const limit = 64
	for i := range limit + 20 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		var err error
		ok := bounded(t, fmt.Sprintf("Run %d", i), func() {
			err = it.Exec(ctx, "pipes.append(os.pipe())\nwhile True: os.write(pipes[-1][1], bytes(1 << 18))")
		})
		cancel()
		if !ok {
			return
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run %d returned %v", i, err)
		}
	}
	if n := givenUpCalls(t) - before; n <= 0 || n > limit {
		t.Errorf("%d calls go on after %d Runs, want at most %d", n, limit+20, limit)
	}
	// The end of one lets another call begin, which writes to a pipe that
	// another thread reads.
	ctx, cancel := context.WithTimeout(context.Background(), boundsWatchdog)
	defer cancel()
	if err := it.Exec(ctx, `
import threading
os.close(pipes[0][0])
r, w = os.pipe()
got = 0
def read():
    global got
    while data := os.read(r, 1 << 16): got += len(data)
t = threading.Thread(target=read); t.start()
data = memoryview(bytes(1 << 18))
while data: data = data[os.write(w, data):]
os.close(w); t.join()
assert got == 1 << 18, got
`); err != nil {
		t.Error(tracebackOf(err))
	}
	closeTestInterpreter(t, it)
	for deadline := time.Now().Add(boundsWatchdog); givenUpCalls(t) > before; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d calls go on after the end of the interpreter", givenUpCalls(t)-before)
		}
	}
}

// TestGivenUpClose: what a Run closed is closed when it returns, also when
// the close of a socket with SO_LINGER goes on, so that the numbers of the
// descriptors are free for the host.
func TestGivenUpClose(t *testing.T) {
	const setup = `
import fcntl, os, socket, struct, sys
with socket.create_server(('127.0.0.1', 0)) as l:
    a = socket.create_connection(l.getsockname()); b = l.accept()[0]
a.setblocking(False)
try:
    while True: a.send(bytes(1 << 16))
except BlockingIOError:
    pass
a.setblocking(True)
a.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack('ii', 1, 100 if sys.platform == 'darwin' else 1)) # a second
n = fcntl.fcntl(a, fcntl.F_DUPFD_CLOEXEC, 400)
null = os.open('/dev/null', os.O_RDONLY)
assert fcntl.fcntl(null, fcntl.F_DUPFD_CLOEXEC, n + 1) == n + 1
a.close(); os.close(null)
`
	for _, c := range []struct {
		src    string
		closed int // of n and n + 1
	}{
		{"os.closerange(n, n + 2)", 2},
		{"os.close(n)", 1},
		{"open(n).close()", 1},
		{"os.dup2(n + 1, n); os.close(n); os.close(n + 1)", 2},
	} {
		it := startBounds(t)
		if err := it.Exec(context.Background(), setup); err != nil {
			t.Fatal(tracebackOf(err))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		var fd int64
		var err error
		ok := bounded(t, c.src, func() {
			err = it.Run(ctx, func(th *Thread) error {
				v, err := th.Eval("n")
				if err != nil {
					return err
				}
				if fd, err = th.Int(v); err != nil {
					return err
				}
				return th.Exec(c.src)
			})
		})
		cancel()
		if !ok {
			return
		}
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(tracebackOf(err))
		}
		if fd < 400 {
			t.Fatalf("the descriptor is %d", fd)
		}
		// The host takes the numbers that are free.
		null, err := os.Open("/dev/null")
		if err != nil {
			t.Fatal(err)
		}
		for n := int(fd); n < int(fd)+c.closed; n++ {
			var st unix.Stat_t
			if unix.Fstat(n, &st) == nil {
				t.Errorf("%s: descriptor %d is open after the Run", c.src, n)
			} else if err := unix.Dup2(int(null.Fd()), n); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(1300 * time.Millisecond)
		for n := int(fd); n < int(fd)+2; n++ {
			if err := unix.Close(n); err != nil {
				t.Errorf("%s: something closed descriptor %d after the Run: %v", c.src, n, err)
			}
		}
		null.Close()
	}
}

// TestSandboxClosesDescriptors: the descriptors that the code of a sandboxed
// interpreter left open end with the interpreter.
func TestSandboxClosesDescriptors(t *testing.T) {
	dir := t.TempDir()
	it := startSandboxed(t, nil, []string{dir})
	var fd int64
	if err := it.Run(context.Background(), func(th *Thread) error {
		if err := th.Exec("import os\nfd = os.open(" + pyRepr(filepath.Join(dir, "f")) + ", os.O_WRONLY | os.O_CREAT)"); err != nil {
			return err
		}
		v, err := th.Eval("fd")
		if err == nil {
			fd, err = th.Int(v)
		}
		return err
	}); err != nil {
		t.Fatal(tracebackOf(err))
	}
	var file, st unix.Stat_t
	if err := unix.Stat(filepath.Join(dir, "f"), &file); err != nil {
		t.Fatal(err)
	}
	if err := unix.Fstat(int(fd), &st); err != nil || st.Ino != file.Ino {
		t.Fatalf("descriptor %d: %v", fd, err)
	}
	closeTestInterpreter(t, it)
	if err := unix.Fstat(int(fd), &st); err == nil && st.Ino == file.Ino && st.Dev == file.Dev {
		t.Errorf("descriptor %d is open after the end of the interpreter", fd)
	}
}
