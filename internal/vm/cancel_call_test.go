//go:build darwin || linux

package vm

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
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
	time.AfterFunc(50*time.Millisecond, cancel)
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

// TestCancelCallLimit: the calls that go on after their Runs do not pile up.
// Past the limit a call waits for the end of one before it begins.
func TestCancelCallLimit(t *testing.T) {
	ts, cancel := newCancelTest(t)
	givenUp := &ts.interp.runtime.cancelGivenUp
	givenUp.Add(cancelMaxGivenUp)
	begun := make(chan struct{})
	call := func() bool { close(begun); return true }
	time.AfterFunc(50*time.Millisecond, func() { givenUp.Add(-1) })
	returns(t, func() {
		if _, end := cancel_call(ts, eintr_start(ts), call); end != cancelCallMade {
			t.Errorf("the call ended with %d, want %d", end, cancelCallMade)
		}
	})
	<-begun
	givenUp.Add(1)
	time.AfterFunc(50*time.Millisecond, cancel)
	returns(t, func() {
		if _, end := cancel_call(ts, eintr_start(ts), call); end != cancelCallNotMade {
			t.Errorf("the call ended with %d, want %d", end, cancelCallNotMade)
		}
	})
	givenUp.Add(-cancelMaxGivenUp)
	PyErr_Clear(ts)
}
