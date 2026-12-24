//go:build darwin || linux

package vm

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// newCancelTest returns the thread state of a new interpreter and what ends
// the context that it watches.
func newCancelTest(t *testing.T) (*ThreadState, context.CancelFunc) {
	t.Helper()
	ts := newInitializedThreadState(t)
	ctx, cancel := context.WithCancel(context.Background())
	PyThreadState_WatchContext(ts, ctx, 100*time.Millisecond)
	t.Cleanup(func() {
		cancel()
		if c := PyThreadState_Cancellation(ts); c != nil {
			c.Release()
		}
		PyThreadState_UnwatchContext(ts)
	})
	return ts, cancel
}

// cancelWhen calls cancel once ok returns true.
func cancelWhen(t *testing.T, what string, ok func() bool, cancel func()) {
	go func() {
		if !comesTrue(ok) {
			t.Errorf("%s does not come", what)
		}
		cancel()
	}()
}

// pipeIsFull returns a function that reports whether the pipe that fd writes to
// has no room.
func pipeIsFull(fd int) func() bool {
	return func() bool {
		n, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}, 0)
		return n == 0 && err == nil
	}
}

// waitsIn returns a function that reports whether a goroutine that waits for
// reason, as the dumps of goroutines name it, has fn on its stack.
func waitsIn(reason, fn string) func() bool {
	return func() bool {
		buf := make([]byte, 1<<20)
		n := runtime.Stack(buf, true)
		for ; n == len(buf); n = runtime.Stack(buf, true) {
			buf = make([]byte, 2*len(buf))
		}
		for stack := range strings.SplitSeq(string(buf[:n]), "\n\n") {
			state, calls, _ := strings.Cut(stack, "\n")
			if strings.Contains(state, "["+reason) && strings.Contains(calls, "/vm."+fn) {
				return true
			}
		}
		return false
	}
}

// TestCancelLookup: the end of the context gives up a lookup of a name that
// the resolver does not answer, which goes on with an errno of its own.
func TestCancelLookup(t *testing.T) {
	ts, cancel := newCancelTest(t)
	h, herr, ok := sock_gethost(ts, func(own *ThreadState) (hostent, int) {
		if own == ts || own.interp != ts.interp {
			t.Error("the lookup uses the thread state of its caller")
		}
		own.errno = EAGAIN
		return hostent{h_name: "x"}, 3
	})
	if !ok || h.h_name != "x" || herr != 3 || ts.errno != EAGAIN {
		t.Fatalf("a lookup that ends: %v, %d, %v, errno %d", h, herr, ok, ts.errno)
	}
	answer, asked := make(chan struct{}), make(chan struct{})
	go func() {
		<-asked
		cancel()
	}()
	returns(t, func() {
		_, _, ok = sock_gethost(ts, func(*ThreadState) (hostent, int) {
			close(asked)
			<-answer
			return hostent{}, 0
		})
	})
	if ok || !PyErr_ExceptionMatches(ts, PyExc_KeyboardInterrupt) {
		t.Errorf("the lookup returned %v and raised %v, want KeyboardInterrupt", ok, PyErr_Occurred(ts))
	}
	PyErr_Clear(ts)
	close(answer)
}

// TestCancelWrite: the end of the context interrupts a write that waits for
// room in a pipe, which returns the count of the bytes that it wrote, and the
// write after it.
func TestCancelWrite(t *testing.T) {
	ts, cancel := newCancelTest(t)
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[0])
	data := bytes.Repeat([]byte("x"), 1<<20)
	cancelWhen(t, "a full pipe", pipeIsFull(p[1]), cancel)
	written := 0
	returns(t, func() {
		for {
			n := _Py_write(ts, p[1], data)
			if n < 0 {
				break
			}
			written += n
		}
	})
	if !PyErr_ExceptionMatches(ts, PyExc_KeyboardInterrupt) {
		t.Errorf("the write raised %v, want KeyboardInterrupt", PyErr_Occurred(ts))
	}
	PyErr_Clear(ts)
	unix.Close(p[1])
	if written == 0 || written >= len(data) {
		t.Errorf("the writes wrote %d bytes", written)
	}
	got, buf := 0, make([]byte, 1<<16)
	for {
		n, err := unix.Read(p[0], buf)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		got += n
	}
	if got != written {
		t.Errorf("the pipe has %d bytes, want %d", got, written)
	}
}

// TestCancelCallKeepsItsFile: a write that the end of the context interrupted
// is over, so it does not reach the file that has its number by then.
func TestCancelCallKeepsItsFile(t *testing.T) {
	ts, cancel := newCancelTest(t)
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[0])
	defer unix.Close(p[1])
	cancelWhen(t, "a full pipe", pipeIsFull(p[1]), cancel)
	written := 0
	returns(t, func() {
		written = _Py_write(ts, p[1], bytes.Repeat([]byte("x"), 1<<20))
	})
	PyErr_Clear(ts)
	name := filepath.Join(t.TempDir(), "f")
	f, err := unix.Open(name, unix.O_RDWR|unix.O_CREAT, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Dup2(f, p[1]); err != nil {
		t.Fatal(err)
	}
	unix.Close(f)
	got, buf := 0, make([]byte, 1<<16)
	for { // to the end, as the pipe has no writer
		n, err := unix.Read(p[0], buf)
		if n <= 0 && err != unix.EINTR {
			break
		}
		got += max(n, 0)
	}
	if got == 0 || got != written {
		t.Errorf("the write returned %d, and the pipe has %d bytes", written, got)
	}
	if data, err := os.ReadFile(name); err != nil || len(data) != 0 {
		t.Errorf("the other file has %d bytes, %v", len(data), err)
	}
}

// TestCancelDeviceKeepsItsNumber: a wait for a terminal that the end of the
// context interrupted is over, so its close frees its number, once.
func TestCancelDeviceKeepsItsNumber(t *testing.T) {
	ts, cancel := newCancelTest(t)
	pair := os_openpty(ts, NULL)
	if pair.IsNULL() {
		t.Fatal("openpty failed")
	}
	fds := asTuple(pair).ObItem
	master, slave := PyLong_AsInt(ts, fds[0]), PyLong_AsInt(ts, fds[1])
	defer unix.Close(master)
	returns(t, func() {
		n := intr_call(ts, eintr_start(ts), intr_again, func() int {
			go cancel() // before the read or in it
			return posix_result_n[int](ts)(unix.Read(slave, make([]byte, 1)))
		})
		if n != -1 || ts.errno != EINTR {
			t.Errorf("the call returned %d, errno %d", n, ts.errno)
		}
	})
	returns(t, func() {
		if err := cancel_close(ts, slave); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	if err := cancel_close(ts, slave); err != unix.EBADF {
		t.Errorf("the second close: %v, want EBADF", err)
	}
}

// TestWithoutSignals: no signal reaches the thread of a call that must not be
// made again.
func TestWithoutSignals(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	urgent := func() bool { mask := exec_thread_getmask(); return mask.has(int(unix.SIGURG)) }
	if urgent() {
		t.Fatal("the thread blocks SIGURG")
	}
	if err := without_signals(func() error {
		if !urgent() {
			t.Error("SIGURG is not blocked in the call")
		}
		return unix.EBADF
	}); err != unix.EBADF {
		t.Errorf("without_signals returned %v", err)
	}
	ts, _ := newCancelTest(t)
	for _, mode := range []intrMode{intr_again, intr_partial, intr_once} {
		intr_call(ts, eintr_start(ts), mode, func() int {
			if urgent() != (mode != intr_again) {
				t.Errorf("mode %d: SIGURG is blocked: %v", mode, urgent())
			}
			return 0
		})
	}
	if urgent() {
		t.Error("the thread blocks SIGURG after the call")
	}
}

// TestCloseLingers: the close of a socket that waits closes it once, without
// a cancellation too.
func TestCloseLingers(t *testing.T) {
	sock_linger_used.Store(true)
	ts := newInitializedThreadState(t)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Connect(fd, &unix.SockaddrInet4{Port: l.Addr().(*net.TCPAddr).Port, Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	peer, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err := unix.SetsockoptLinger(fd, unix.SOL_SOCKET, unix.SO_LINGER, &unix.Linger{Onoff: 1, Linger: 1}); err != nil {
		t.Fatal(err)
	}
	if err := cancel_close(ts, fd); err != nil {
		t.Errorf("close: %v", err)
	}
	if err := cancel_close(ts, fd); err != unix.EBADF {
		t.Errorf("the second close: %v, want EBADF", err)
	}
}

// TestPBKDF2Stop: the key of pbkdf2Key with a stop function is that of
// pbkdf2.Key, and stop ends it.
func TestPBKDF2Stop(t *testing.T) {
	for _, n := range []int{1, 31, 32, 33, 100} {
		for _, iter := range []int{1, 2, 1500} {
			want, err := pbkdf2.Key(sha256.New, "password", []byte("salt"), iter, n)
			if err != nil {
				t.Fatal(err)
			}
			got, err := pbkdf2Key(sha256.New, "password", []byte("salt"), iter, n, func() bool { return false })
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("%d iterations, %d bytes: %x, %v, want %x", iter, n, got, err, want)
			}
		}
	}
	if key, err := pbkdf2Key(sha256.New, "", nil, 1<<40, 1, func() bool { return true }); err != errKDFStopped {
		t.Errorf("a derivation that stop ends: %x, %v", key, err)
	}
	if key, err := scryptKey(nil, nil, 1<<14, 8, 1<<20, 1, func() bool { return true }); err != errKDFStopped {
		t.Errorf("a derivation of scrypt that stop ends: %x, %v", key, err)
	}
}

// TestCancelLookupWaitsInLine: a lookup of the netdb library that the end of
// the context gave up while another one was under way is not made.
func TestCancelLookupWaitsInLine(t *testing.T) {
	if !USE_GETHOSTBYNAME_LOCK {
		t.Skip("the lookups of this system need no lock")
	}
	ts, cancel := newCancelTest(t)
	netdb_lock.Lock()
	cancelWhen(t, "a lookup in line", waitsIn("sync.Mutex.Lock", "cancel_lock"), cancel)
	var made atomic.Bool
	returns(t, func() {
		if _, _, ok := sock_gethost(ts, func(*ThreadState) (hostent, int) {
			made.Store(true)
			return hostent{}, 0
		}); ok {
			t.Error("the lookup returned")
		}
	})
	PyErr_Clear(ts)
	if n := ts.interp.runtime.cancelGivenUp.Load(); n != 1 {
		t.Errorf("%d lookups were given up, want 1", n)
	}
	netdb_lock.Unlock()
	returns(t, func() {
		for ts.interp.runtime.cancelGivenUp.Load() != 0 {
			time.Sleep(time.Millisecond)
		}
		netdb_lock.Lock()
		netdb_lock.Unlock()
	})
	if made.Load() {
		t.Error("the lookup was made after it was given up")
	}
}

// TestCancelCallLimit: the calls that go on after their Runs do not pile up.
// Past the limit a call waits for the end of one before it begins.
func TestCancelCallLimit(t *testing.T) {
	for _, limit := range []struct {
		name string
		max  int32
		of   func(ts *ThreadState) *atomic.Int32
	}{
		{"interpreter", cancelMaxGivenUp, func(ts *ThreadState) *atomic.Int32 { return &ts.interp.runtime.cancelGivenUp }},
		{"process", cancelMaxGivenUpAll, func(*ThreadState) *atomic.Int32 { return &cancelGivenUpAll }},
	} {
		t.Run(limit.name, func(t *testing.T) {
			ts, cancel := newCancelTest(t)
			givenUp := limit.of(ts)
			givenUp.Add(limit.max)
			defer givenUp.Add(-limit.max)
			begun := make(chan struct{}, 2)
			call := func() bool { begun <- struct{}{}; return true }
			waits := waitsIn("select", "cancel_call[")
			cancelWhen(t, "the wait of a call", waits, func() { givenUp.Add(-1) })
			returns(t, func() {
				if _, end := cancel_call(ts, eintr_start(ts), call); end != cancelCallMade {
					t.Errorf("the call ended with %d, want %d", end, cancelCallMade)
				}
			})
			<-begun
			givenUp.Add(1)
			cancelWhen(t, "the wait of a call", waits, cancel)
			returns(t, func() {
				if _, end := cancel_call(ts, eintr_start(ts), call); end != cancelCallNotMade {
					t.Errorf("the call ended with %d, want %d", end, cancelCallNotMade)
				}
			})
			PyErr_Clear(ts)
		})
	}
}
