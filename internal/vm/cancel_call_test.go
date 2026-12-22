//go:build darwin || linux

package vm

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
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
