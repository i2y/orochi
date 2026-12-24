//go:build darwin || linux

package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// newTestHostBell returns the bell of a port with a pipe that no loop watches.
func newTestHostBell(t *testing.T) *hostBell {
	t.Helper()
	home := new(hostHome)
	home.ctx, home.end = context.WithCancel(context.Background())
	b := newHostBell(home)
	b.ring = b.pipe.ring
	if fd, errno := b.openPipe(); fd < 0 {
		t.Fatalf("openPipe: errno %d", errno)
	}
	t.Cleanup(b.close)
	return b
}

func newTestHostRun(b *hostBell) *hostRun {
	r := &hostRun{ctx: newHostContext(context.Background(), b.home.ctx), bell: b}
	b.begin(r)
	return r
}

// readable reports whether a byte is in the pipe of b.
func readable(t *testing.T, b *hostBell) bool {
	t.Helper()
	fds := []unix.PollFd{{Fd: int32(b.pipe.fd[0]), Events: unix.POLLIN}}
	n, err := unix.Poll(fds, 0)
	if err != nil {
		t.Fatal(err)
	}
	return n == 1
}

// TestHostBellPipe checks the descriptors of the pipe: no program inherits them,
// they do not block, and they are orochi's own until the bell is closed.
func TestHostBellPipe(t *testing.T) {
	b := newTestHostBell(t)
	fds := b.pipe.fd
	for _, fd := range fds {
		if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil || flags&unix.FD_CLOEXEC == 0 {
			t.Errorf("descriptor %d: flags %#x, %v: a new program would inherit it", fd, flags, err)
		}
		if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err != nil || flags&unix.O_NONBLOCK == 0 {
			t.Errorf("descriptor %d: status %#x, %v: it blocks", fd, flags, err)
		}
		if fd < own_fds_from || !own_fd(fd) {
			t.Errorf("descriptor %d is not one of orochi's own", fd)
		}
	}
	if again, _ := b.openPipe(); again != fds[0] {
		t.Errorf("a second openPipe made the pipe %d, not %d", again, fds[0])
	}

	// One byte for all works that return before the loop looks.
	runs := []*hostRun{newTestHostRun(b), newTestHostRun(b), newTestHostRun(b)}
	if readable(t, b) {
		t.Error("the bell rang before a work returned")
	}
	for _, r := range runs {
		r.main(func(context.Context) {})
	}
	if !readable(t, b) {
		t.Error("the bell did not ring")
	}
	if ended := b.take(); len(ended) != 3 || readable(t, b) {
		t.Errorf("%d works, and rung is still %v", len(ended), b.rung)
	}
	b.close()
	b.close()
	for _, fd := range fds {
		if own_fd(fd) {
			t.Errorf("descriptor %d is still orochi's own after the end", fd)
		}
	}
	if fd, errno := b.openPipe(); fd != -1 || errno != int(unix.EBADF) {
		t.Errorf("openPipe of a closed bell: %d, errno %d", fd, errno)
	}
}

// TestHostBellCancel checks HostWork.Cancel: it is called once, before the context
// of the work is done, and the function that it returns when the loop has passed, or
// at the end of the port.
func TestHostBellCancel(t *testing.T) {
	b := newTestHostBell(t)
	var log []string
	work := func(name string) *hostRun {
		r := newTestHostRun(b)
		r.cancel = func() func() {
			log = append(log, fmt.Sprint("cancel ", name, " ", r.ctx.Err() == nil))
			return func() { log = append(log, "passed "+name) }
		}
		return r
	}
	check := func(what string, want ...string) {
		t.Helper()
		if !slices.Equal(log, want) {
			t.Errorf("%s: %q, want %q", what, log, want)
		}
		log = nil
	}
	drain := func() { b.take(); b.passed() }

	r := work("a")
	b.cancelled(r)
	b.drop(r)
	check("cancelled and dropped", "cancel a true")
	if r.ctx.Err() == nil || !readable(t, b) {
		t.Errorf("the context: %v, the bell rang: %v", r.ctx.Err(), b.rung)
	}
	drain()
	check("the loop has passed", "passed a")

	// The loop has been told of another work: its next pass does not count.
	other := newTestHostRun(b)
	other.main(func(context.Context) {})
	b.drop(work("b"))
	drain()
	check("the first pass", "cancel b true")
	if !readable(t, b) {
		t.Error("the bell does not ring for the second pass")
	}
	drain()
	check("the second pass", "passed b")

	// A work that ends in order has no Cancel.
	r = work("c")
	r.main(func(context.Context) {})
	drain()
	b.mu.Lock()
	b.unlink(r) // as hostCall.result does
	b.mu.Unlock()
	check("a work that returned")

	waits := work("d")
	b.drop(work("e"))
	b.close()
	check("the end of the port", "cancel e true", "cancel d true", "passed e", "passed d")
	if waits.ctx.Err() == nil {
		t.Error("the context is not done after the end of the port")
	}
	b.drop(work("f"))
	check("after the end", "cancel f false", "passed f")
}

// TestHostBellPipeClosed: the program that embeds the interpreter closes an end
// of the pipe, and a file of its own gets the number. The bell writes nothing
// into it, does not close it, and has a new pipe at the next call.
func TestHostBellPipeClosed(t *testing.T) {
	for end := range 2 {
		b := newTestHostBell(t)
		r, late := newTestHostRun(b), newTestHostRun(b)
		fd := b.pipe.fd[end]
		f, err := os.CreateTemp(t.TempDir(), "")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		// dup2 closes the end, and the number is the file's.
		if ts := new(ThreadState); dup2(ts, int(f.Fd()), fd) < 0 {
			t.Fatalf("dup2: errno %d", ts.errno)
		}
		if own_fd(fd) {
			t.Errorf("end %d: orochi takes the file for its own", end)
		}
		r.main(func(context.Context) {})
		if broken, _ := b.state(); !broken {
			t.Errorf("end %d: the bell takes the pipe for whole", end)
		}
		if size, _ := f.Seek(0, 2); size != 0 {
			t.Errorf("end %d: %d bytes in the file", end, size)
		}
		again, errno := b.openPipe()
		if again < 0 || again == fd {
			t.Fatalf("end %d: the new pipe is %d, errno %d", end, again, errno)
		}
		b.again()
		if !readable(t, b) {
			t.Errorf("end %d: the new pipe does not tell of the work that returned before", end)
		}
		late.main(func(context.Context) {})
		if ended := b.take(); len(ended) != 2 {
			t.Errorf("end %d: %d works", end, len(ended))
		}
		b.close()
		if _, ok := fd_identity_of(fd); !ok {
			t.Errorf("end %d: the bell closed the file", end)
		}
		unix.Close(fd)
	}
}

// TestHostBellEnds checks what happens with works that nobody waits for: their
// contexts are done, and their panics are not recovered.
func TestHostBellEnds(t *testing.T) {
	failure := errors.New("failure")
	outcome := func(r *hostRun, run func(ctx context.Context)) (v any) {
		defer func() { v = recover() }()
		r.main(run)
		return nil
	}
	fails := func(context.Context) { panic(failure) }

	b := newTestHostBell(t)
	r := newTestHostRun(b)
	if v := outcome(r, fails); v != nil {
		t.Errorf("the panic of a work whose call waits went on: %v", v)
	}
	b.mu.Lock()
	p := b.takePanic(r)
	if p == nil || !errors.Is(p, failure) || !strings.Contains(p.Error(), "TestHostBellEnds") {
		t.Errorf("the panic is %v", p)
	}
	if b.takePanic(r) != nil {
		t.Error("the panic was there twice")
	}
	b.mu.Unlock()

	r = newTestHostRun(b)
	b.drop(r)
	if v := outcome(r, func(ctx context.Context) { <-ctx.Done(); panic(failure) }); v != failure {
		t.Errorf("the panic of a work that nobody waits for: %v", v)
	}

	running, returned, taken := newTestHostRun(b), newTestHostRun(b), newTestHostRun(b)
	taken.main(func(context.Context) {})
	b.take()
	returned.main(func(context.Context) {})
	b.close()
	for i, r := range []*hostRun{running, returned, taken} {
		if r.ctx.Err() == nil {
			t.Errorf("the context of work %d is not done after the end of the port", i)
		}
	}
	if v := outcome(running, fails); v != failure {
		t.Errorf("the panic of a work after the end of the port: %v", v)
	}
	r = newTestHostRun(b)
	if r.ctx.Err() == nil {
		t.Error("the context of a work that begins after the end of the port is not done")
	}
	if v := outcome(r, func(context.Context) {}); v != nil || len(b.ended) != 0 {
		t.Errorf("a work after the end: %v, %d in the list", v, len(b.ended))
	}

	// runtime.Goexit.
	b = newTestHostBell(t)
	r = newTestHostRun(b)
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.main(func(context.Context) { runtime.Goexit() })
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the work does not end")
	}
	if ended := b.take(); len(ended) != 1 || !r.exited || r.panicked != nil {
		t.Errorf("%d works, exited %v, panic %v", len(ended), r.exited, r.panicked)
	}
}

// TestHostPortDrainInterrupted: the port of an owner tells it again of the works
// that an interrupted Drain has left, at the first of them too.
func TestHostPortDrainInterrupted(t *testing.T) {
	a := newAttrTest(t)
	a.run(`
import signal
def handler(*args):
    raise KeyboardInterrupt
before = signal.signal(signal.SIGINT, handler)
class Loop:
    pass
loop = Loop()
`)
	defer a.run("signal.signal(signal.SIGINT, before or signal.SIG_DFL)")
	loop := a.eval("loop")
	rings := 0
	port := PyHostPort_New(a.ts, loop, func() { rings++ })
	defer port.Close()
	a.ts.asyncioRunningLoop = loop
	defer func() { a.ts.asyncioRunningLoop = NULL }()

	r := newTestHostRun(port.port.bell)
	r.main(func(context.Context) {})
	if rings != 1 {
		t.Fatalf("the bell rang %d times, want once", rings)
	}
	PyErr_SetInterruptEx(a.ts.interp, int(unix.SIGINT))
	if port.Drain(a.ts) || !PyErr_ExceptionMatches(a.ts, PyExc_KeyboardInterrupt) {
		t.Fatal("Drain did not raise the interrupt")
	}
	PyErr_Clear(a.ts)
	if rings != 2 {
		t.Errorf("the bell rang %d times after the interrupt, want twice", rings)
	}
	if !port.Drain(a.ts) {
		t.Error(formatExceptionForPanic(a.ts))
	}
	r = newTestHostRun(port.port.bell)
	r.main(func(context.Context) {})
	if rings != 3 {
		t.Errorf("the bell rang %d times for the next work, want three times", rings)
	}
}

// TestHostPortFdWithoutGIL: a selector asks for a descriptor without the GIL
// (epoll_ctl) while another thread imports the first coroutine function of the
// host. It is for the race detector.
func TestHostPortFdWithoutGIL(t *testing.T) {
	ts := newInitializedThreadState(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 1000 {
			if host_port_fd(ts, 0) {
				t.Error("descriptor 0 is taken for one of a port")
				return
			}
		}
	}()
	hostasync_state(ts)
	<-done
}

// TestHostWorkStartedBeforeWait: a thread that has started a work lets it run
// before it waits in a system call, once.
func TestHostWorkStartedBeforeWait(t *testing.T) {
	a := newAttrTest(t)
	defer PyEval_RestoreThread(PyEval_SaveThread(a.ts))
	if gil_lets_others_run(a.ts) {
		t.Error("nobody is to run, and the thread gave way")
	}
	a.ts.hostWorkStarted = true
	if !gil_lets_others_run(a.ts) || gil_lets_others_run(a.ts) {
		t.Error("the thread did not give way once to the work that it started")
	}
}
