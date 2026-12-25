//go:build darwin || linux

// The calls that wait where no signal reaches them, on the thread of a Run
// that can be cancelled (cancel.go).
//
// The cancellation interrupts a system call that waits in the kernel as a
// signal does (intr_call). The lookup of a host name and the lock of a Go
// mutex have none: cancel_call makes such a call on a goroutine of its own,
// and gives it up when the cancellation interrupts the wait for it. The call
// goes on then until it ends, with memory of its own.
//
// A call that goes on may hold a thread of the operating system, of which the
// Go runtime allows 10,000 before it ends the process. So the code of an
// interpreter can leave cancelMaxGivenUp of them behind, however many Runs
// it has, and that of all interpreters cancelMaxGivenUpAll: while there are
// as many, a call of this kind waits for the end of one before it starts,
// which the cancellation interrupts too.

package vm

import (
	"os"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// cancelMaxGivenUp is how many calls that the cancellation gave up may be
// under way at a time in an interpreter and those that it made, and
// cancelMaxGivenUpAll in the process.
const (
	cancelMaxGivenUp    = 64
	cancelMaxGivenUpAll = 4096
)

// cancelGivenUpPause is how often a call that waits for the end of one of them
// looks for it.
const cancelGivenUpPause = 20 * time.Millisecond

// cancelGivenUpAll is the number of the calls under way in the process that
// the cancellation of a Run gave up.
var cancelGivenUpAll atomic.Int32

// What became of a cancel_call.
const (
	cancelCallMade    = iota + 1 // it returned
	cancelCallGivenUp            // it goes on by itself
	cancelCallNotMade            // it did not begin, and does not any more
)

// cancel_call makes call and returns what it returns, with cancelCallMade;
// or, once the cancellation of e interrupts the wait for it,
// cancelCallGivenUp while call goes on, or cancelCallNotMade when it had not
// begun: the next check of ts raises the interrupt then, so that no caller
// makes the call again. call uses no memory that Python code sees, nor ts.
func cancel_call[T any](ts *ThreadState, e eintr, call func() T) (r T, end int) {
	if e.cancel == nil {
		return call(), cancelCallMade
	}
	interrupted := func() bool {
		return e.cancelled() && (e.pre || e.cancel.stage.Load() == cancelHard || !cancel_holds_import_lock(ts))
	}
	givenUp := &ts.interp.runtime.cancelGivenUp
	count := func(n int32) {
		givenUp.Add(n)
		cancelGivenUpAll.Add(n)
	}
	for {
		event := e.cancel_event()
		if interrupted() {
			return r, cancelCallNotMade
		}
		if givenUp.Load() < cancelMaxGivenUp && cancelGivenUpAll.Load() < cancelMaxGivenUpAll {
			break
		}
		select {
		case <-event:
		case <-time.After(cancelGivenUpPause):
		}
	}
	const (
		begun = iota + 1
		returned
		gone // given up, before it began or after
	)
	var state atomic.Int32
	done := make(chan T, 1)
	go func() {
		// After a panic of call the run has ended, and so does the thread, which gets
		// no result.
		defer close(done)
		run_guard(ts.interp.runtime, func() {
			if !state.CompareAndSwap(0, begun) {
				return
			}
			defer func() {
				if !state.CompareAndSwap(begun, returned) {
					count(-1)
				}
			}()
			done <- call()
		})
	}()
	for {
		event := e.cancel_event()
		select {
		case r = <-done:
			return r, cancelCallMade
		default:
		}
		if interrupted() {
			if state.CompareAndSwap(0, gone) {
				return r, cancelCallNotMade
			}
			count(1)
			if !state.CompareAndSwap(begun, gone) {
				count(-1)
				return <-done, cancelCallMade
			}
			select {
			case r = <-done: // it returned just now
				return r, cancelCallMade
			default:
			}
			return r, cancelCallGivenUp
		}
		select {
		case r = <-done:
			return r, cancelCallMade
		case <-event:
		}
	}
}

// cancel_lock locks mu, which another thread can hold for as long as a call
// in the kernel lasts, and returns true; or false once the cancellation of e
// interrupts the wait.
func cancel_lock(ts *ThreadState, e eintr, mu *sync.Mutex) bool {
	if mu.TryLock() {
		return true
	}
	const (
		taken = iota + 1
		given_up
	)
	var state atomic.Int32
	_, end := cancel_call(ts, e, func() bool {
		mu.Lock()
		if !state.CompareAndSwap(0, taken) {
			mu.Unlock()
		}
		return true
	})
	switch end {
	case cancelCallMade:
		return true
	case cancelCallNotMade:
		return false
	}
	return !state.CompareAndSwap(0, given_up)
}

// close_lingers reports whether the close of fd waits: that of a socket
// with SO_LINGER, until its peer has the bytes that it sent.
func close_lingers(fd int) bool {
	l, err := unix.GetsockoptLinger(fd, unix.SOL_SOCKET, unix.SO_LINGER)
	return err == nil && l.Onoff != 0 && l.Linger != 0
}

// sock_linger_used says that a program of darwin has set SO_LINGER on a
// socket: a close without a cancellation asks close_lingers only then.
var sock_linger_used atomic.Bool

// without_signals makes call with the signals of its thread blocked.
//
// Go's runtime handles signals with SA_RESTART, SIGURG among them, with
// which it preempts goroutines. When one comes while the close of a socket
// waits, darwin makes the close again: it has given up the number of the
// descriptor by then, so the second one fails, or closes the file that
// another thread has opened meanwhile.
func without_signals(call func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var old exec_thread_sigset
	if exec_thread_setmask(sigfillset_mask(), &old) == 0 {
		defer exec_thread_setmask_back(&old)
	}
	return call()
}

// close_linger is unix.Close for a socket whose close waits.
func close_linger(fd int) error {
	return without_signals(func() error { return unix.Close(fd) })
}

// close_linger_off makes the close of the socket fd not wait: the kernel
// sends what is left by itself.
func close_linger_off(fd int) {
	_ = unix.SetsockoptLinger(fd, unix.SOL_SOCKET, unix.SO_LINGER, &unix.Linger{})
}

// cancel_close is unix.Close for the thread of ts, which need not hold the
// GIL. The cancellation of the Run of ts interrupts the wait of a close that
// lingers: fd is closed then, and the kernel sends what is left by itself.
func cancel_close(ts *ThreadState, fd int) error {
	if ts == nil || ts.cancel == nil {
		if sock_linger_used.Load() && close_lingers(fd) {
			return close_linger(fd)
		}
		return unix.Close(fd)
	}
	if !close_lingers(fd) {
		return unix.Close(fd)
	}
	var err error
	closed := false
	intr_call(ts, cancel_wait_detached(ts), intr_once, func() int {
		err, closed = unix.Close(fd), true
		return posix_result(ts, err)
	})
	switch {
	case !closed: // interrupted before the call
		close_linger_off(fd)
		return unix.Close(fd)
	case err == unix.EINTR:
		return nil
	}
	return err
}

// cancel_close_lingering closes the sockets from first to last whose close
// waits (cancel_close), for a closerange of the thread of ts, whose Run can
// be cancelled.
func cancel_close_lingering(ts *ThreadState, first, last int) {
	closeOne := func(fd int) {
		if fd >= first && fd <= last && !hidden_fd(fd) && close_lingers(fd) {
			cancel_close(ts, fd)
		}
	}
	entries, err := os.ReadDir("/dev/fd")
	for _, entry := range entries {
		if fd, err := strconv.Atoi(entry.Name()); err == nil {
			closeOne(fd)
		}
	}
	if err != nil {
		for fd := max(first, 0); fd <= last && fd < runtime_fds_max; fd++ {
			closeOne(fd)
		}
	}
}

// cancel_wait_detached is the interruption of a wait of ts by its
// cancellation for a caller that may not hold the GIL, which cannot tell
// whether ts handles the interrupt: a wait that starts within the grace
// lasts until its end.
func cancel_wait_detached(ts *ThreadState) eintr {
	stage := ts.cancel.stage.Load()
	return eintr{cancel: ts.cancel, stage: stage, pre: stage == cancelHard}
}
