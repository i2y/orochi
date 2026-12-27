//go:build darwin || linux

package vm

import (
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestWaitForgetsEINTR: a signal of Go's runtime ends the system call of a wait with
// EINTR, and the wait goes on. When a descriptor is ready then, or the time is up,
// the caller must not see that EINTR: it would take the result for an interrupted
// wait, and return it with the exception of a signal set.
func TestWaitForgetsEINTR(t *testing.T) {
	ts, _ := newCancelTest(t)
	var p [2]int
	if err := unix.Pipe(p[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p[0])
	defer unix.Close(p[1])
	poll := func(timeout PyTime_t) (int, bool) {
		fds := []unix.PollFd{{Fd: int32(p[0]), Events: unix.POLLIN}}
		n := ppoll_intr(ts, eintr_start(ts), fds, timeout)
		return n, fds[0].Revents != 0
	}
	sel := func(timeout PyTime_t) (int, bool) {
		var r fd_set
		r.Set(p[0])
		var tv *timeval
		if timeout >= 0 {
			tv = new(timeval)
			_PyTime_AsTimeval_clamp(timeout, tv, _PyTime_ROUND_CEILING)
		}
		n := libc_select_intr(ts, eintr_start(ts), p[0]+1, &r, nil, nil, tv)
		return n, r.IsSet(p[0])
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	kill := threadKiller()
	for _, wait := range []struct {
		name    string
		f       func(PyTime_t) (int, bool)
		timeout time.Duration
		want    int
	}{
		{"poll", poll, -1, 1},
		{"select", sel, -1, 1},
		{"poll until its time is up", poll, 50 * time.Millisecond, 0},
		{"select until its time is up", sel, 50 * time.Millisecond, 0},
	} {
		over, ended := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(ended)
			for range 50 {
				kill(int(unix.SIGURG))
				time.Sleep(time.Millisecond)
			}
			if wait.want == 1 {
				unix.Write(p[1], []byte("x"))
				return
			}
			for {
				select {
				case <-over:
					return
				default:
					kill(int(unix.SIGURG))
				}
			}
		}()
		ts.errno = 0
		n, ready := wait.f(PyTime_t(wait.timeout))
		errno := ts.errno
		close(over)
		<-ended
		if n != wait.want || ready != (wait.want == 1) || errno == EINTR {
			t.Errorf("%s: %d, ready %v, errno %d; want %d without EINTR", wait.name, n, ready, errno, wait.want)
		}
		if wait.want == 1 {
			unix.Read(p[0], make([]byte, 1))
		}
	}
}
