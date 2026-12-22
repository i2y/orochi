//go:build darwin || linux

package vm

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
	"os"
	"path/filepath"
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

// returns fails the test when fn does not return soon.
func returns(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("the call did not return in 60 s")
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
	time.AfterFunc(50*time.Millisecond, cancel)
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
	<-asked
	close(answer)
}

// TestCancelWrite: a write that the end of the context gave up goes on with
// a copy of the bytes, so that the memory of the caller is its own again.
func TestCancelWrite(t *testing.T) {
	ts, cancel := newCancelTest(t)
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[0])
	data := bytes.Repeat([]byte("x"), 1<<20)
	time.AfterFunc(50*time.Millisecond, cancel)
	returns(t, func() {
		if n := _Py_write(ts, p[1], data); n != -1 {
			t.Errorf("the write returned %d, want -1", n)
		}
	})
	if !PyErr_ExceptionMatches(ts, PyExc_KeyboardInterrupt) {
		t.Errorf("the write raised %v, want KeyboardInterrupt", PyErr_Occurred(ts))
	}
	PyErr_Clear(ts)
	clear(data)
	got, buf := 0, make([]byte, 1<<16)
	for got < len(data) {
		n, err := unix.Read(p[0], buf)
		if err == unix.EINTR {
			continue
		}
		if n <= 0 || err != nil {
			t.Fatalf("read after %d bytes: %d, %v", got, n, err)
		}
		if i := bytes.IndexFunc(buf[:n], func(r rune) bool { return r != 'x' }); i >= 0 {
			t.Fatalf("byte %d is %q", got+i, buf[i])
		}
		got += n
	}
	unix.Close(p[1])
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

// TestCancelCallKeepsItsFile: a call that the end of the context gave up
// before it reached the kernel does not reach the file that has its number
// by then.
func TestCancelCallKeepsItsFile(t *testing.T) {
	ts, cancel := newCancelTest(t)
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[0])
	fd := p[1]
	begun, goOn, written := make(chan struct{}), make(chan struct{}), make(chan struct{})
	own := -1
	time.AfterFunc(50*time.Millisecond, cancel)
	returns(t, func() {
		n := cancel_fd_call(ts, eintr_start(ts), fd, false, func(fd int) (int, error) {
			defer close(written)
			own = fd
			close(begun)
			<-goOn
			return unix.Write(fd, []byte("x"))
		})
		if n != -1 || ts.errno != EINTR {
			t.Errorf("the call returned %d, errno %d", n, ts.errno)
		}
	})
	<-begun
	// The program cannot close or replace what the call goes on with.
	runtime_closerange(own, own, cancel_fds_closerange)
	if err := cancel_close(ts, own); err != unix.EBADF || !hidden_fd(own) || !cancel_fds_held(own) {
		t.Errorf("the duplicate is not hidden: close: %v", err)
	}
	name := filepath.Join(t.TempDir(), "f")
	f, err := unix.Open(name, unix.O_RDWR|unix.O_CREAT, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Dup2(f, fd); err != nil {
		t.Fatal(err)
	}
	unix.Close(f)
	defer unix.Close(fd)
	close(goOn)
	<-written
	if data, err := os.ReadFile(name); err != nil || len(data) != 0 {
		t.Errorf("the other file has %q, %v", data, err)
	}
	var b [1]byte
	if n, err := unix.Read(p[0], b[:]); n != 1 || b[0] != 'x' {
		t.Errorf("read of the pipe: %d, %v", n, err)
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
	time.AfterFunc(50*time.Millisecond, cancel)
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

// TestCancelDeviceKeepsItsNumber: the number of a terminal is not free while
// a call that the end of the context gave up uses it.
func TestCancelDeviceKeepsItsNumber(t *testing.T) {
	ts, cancel := newCancelTest(t)
	null, err := unix.Open("/dev/null", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(null)
	open := func() int {
		fd, err := unix.FcntlInt(uintptr(null), unix.F_DUPFD_CLOEXEC, 200)
		if err != nil {
			t.Fatal(err)
		}
		return fd
	}
	isOpen := func(fd int) bool {
		_, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		return err == nil
	}
	begun, goOn := make(chan struct{}), make(chan struct{})
	first := open()
	between := open()
	fds := []int{first, open()}
	go func() {
		<-begun
		cancel()
	}()
	returns(t, func() {
		n := cancel_fd_call(ts, eintr_start(ts), first, true, func(n int) (int, error) {
			if n != first {
				t.Errorf("the call has descriptor %d, want %d", n, first)
			}
			close(begun)
			<-goOn
			return 0, nil
		})
		if n != -1 || ts.errno != EINTR {
			t.Errorf("the call returned %d, errno %d", n, ts.errno)
		}
	})
	cancel_fds_begin(fds[1], false)
	cancel_fds_give_up(fds[1])
	if err := cancel_close(ts, fds[0]); err != nil {
		t.Errorf("close: %v", err)
	}
	if err := cancel_close(ts, fds[0]); err != unix.EBADF {
		t.Errorf("the second close: %v, want EBADF", err)
	}
	if !cancel_fds_held(fds[1]) {
		t.Error("another file can take the number of the second descriptor")
	}
	cancel_fds_closerange(fds[0], fds[1])
	if isOpen(between) {
		t.Error("closerange left a descriptor that no call uses")
	}
	for _, fd := range fds {
		if !isOpen(fd) {
			t.Errorf("descriptor %d is free while a call uses it", fd)
		}
	}
	close(goOn)
	cancel_fds_end(fds[1])
	for deadline := time.Now().Add(10 * time.Second); cancel_fds.n.Load() != 0 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	for _, fd := range fds {
		if isOpen(fd) {
			t.Errorf("descriptor %d is open after the last call", fd)
		}
	}
}
