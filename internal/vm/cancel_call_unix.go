//go:build darwin || linux

// The system calls that can block in the kernel for good, where neither a
// signal nor the interrupt fd reaches them, on the thread of a Run that can
// be cancelled (cancel.go).
//
// A read or a write of a pipe, a terminal or a socket waits until the
// descriptor is ready first (fd_wait_intr), but can block all the same: a
// write larger than the room of the pipe does, and so does a read whose
// bytes another thread takes after the wait (cancel_blocks). The drain of a
// terminal, the close of a socket with SO_LINGER and the lookup of a host
// name wait in the kernel or the C library. cancel_call makes such a call on
// a goroutine of its own, and gives it up when the cancellation interrupts
// the wait for it. The call goes on then until the kernel ends it, with
// memory of its own, and on the file that it was made for, whatever becomes of
// the number of the descriptor (cancel_fd_call): a write still writes what the
// pipe takes, and what a read gets is lost.
//
// A call that goes on holds a thread of the operating system, of which the
// Go runtime allows 10,000 before it ends the process. So the code of an
// interpreter can leave cancelMaxGivenUp of them behind, however many Runs
// it has, and that of all interpreters cancelMaxGivenUpAll: while there are
// as many, a call of this kind waits for the end of one before it starts,
// which the cancellation interrupts too.
//
// The calls on sockets that wait in the kernel are made by the thread
// itself, and the cancellation shuts the socket down, which ends them
// (sock_kernel_call).

package vm

import (
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// cancelReadSize is the most that one read makes room for, when it reads
// into memory of its own: more than a pipe holds.
const cancelReadSize = 64 << 10

// cancelMaxGivenUp is how many calls that the cancellation gave up may be
// under way at a time in an interpreter and those that it made, and
// cancelMaxGivenUpAll in the process.
const (
	cancelMaxGivenUp    = 64
	cancelMaxGivenUpAll = 4096
)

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
		case <-time.After(cancelPollInterval * time.Millisecond):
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
		if !state.CompareAndSwap(0, begun) {
			return
		}
		r := call()
		done <- r
		if !state.CompareAndSwap(begun, returned) {
			count(-1)
		}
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

// cancel_fds are the descriptors that the calls of cancel_call use, by their
// numbers. n is how many there are.
var cancel_fds struct {
	n  atomic.Int32
	mu sync.Mutex
	m  map[int]*cancel_fd
}

type cancel_fd struct {
	calls   int
	own     bool // a duplicate that a call made for itself
	givenUp bool // a call that was given up uses it
	closed  bool // the code closed it meanwhile
}

// cancel_fds_begin says that a call uses fd, a duplicate of its own or a
// descriptor of the code.
func cancel_fds_begin(fd int, own bool) {
	d := &cancel_fds
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.m == nil {
		d.m = make(map[int]*cancel_fd)
	}
	use := d.m[fd]
	if use == nil {
		use = new(cancel_fd)
		d.m[fd] = use
		d.n.Add(1)
	}
	use.own = own
	use.calls++
}

// cancel_fds_end says that the call is done with fd. It closes a duplicate,
// and a descriptor that the code closed meanwhile.
func cancel_fds_end(fd int) error {
	d := &cancel_fds
	d.mu.Lock()
	use := d.m[fd]
	if use.calls--; use.calls > 0 {
		d.mu.Unlock()
		return nil
	}
	delete(d.m, fd)
	d.n.Add(-1)
	d.mu.Unlock()
	if use.own || use.closed {
		return unix.Close(fd)
	}
	return nil
}

// cancel_fds_find calls f with the use of fd, if it has one, and returns
// what f returns, else false.
func cancel_fds_find(fd int, f func(use *cancel_fd) bool) bool {
	d := &cancel_fds
	if d.n.Load() == 0 {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	use := d.m[fd]
	return use != nil && f(use)
}

// cancel_fds_give_up says that a call that uses fd was given up.
func cancel_fds_give_up(fd int) {
	cancel_fds_find(fd, func(use *cancel_fd) bool {
		use.givenUp = true
		return true
	})
}

// cancel_owns_fd reports whether fd is the duplicate of a call, which is not
// open for Python code (hidden_fd).
func cancel_owns_fd(fd int) bool {
	return cancel_fds_find(fd, func(use *cancel_fd) bool { return use.own })
}

// cancel_fds_held reports whether no other file may take the place of fd
// (os.dup2): a call that was given up uses it, or it is a duplicate.
func cancel_fds_held(fd int) bool {
	return cancel_fds_find(fd, func(use *cancel_fd) bool { return use.own || use.givenUp })
}

// cancel_fds_close puts the close of fd off until its calls are done, and
// reports whether it has any: until then no other file gets the number.
func cancel_fds_close(fd int) (held bool, err error) {
	held = cancel_fds_find(fd, func(use *cancel_fd) bool {
		if use.own || use.closed {
			err = unix.EBADF
		}
		use.closed = true
		return true
	})
	return held, err
}

// cancel_fds_closerange is _Py_closerange but for the descriptors that calls
// use (cancel_fds_close).
func cancel_fds_closerange(first, last int) {
	d := &cancel_fds
	if d.n.Load() != 0 {
		var held []int
		d.mu.Lock()
		for fd, use := range d.m {
			if fd >= first && fd <= last {
				use.closed = true
				held = append(held, fd)
			}
		}
		d.mu.Unlock()
		slices.Sort(held)
		for _, fd := range held {
			if first < fd {
				_Py_closerange(first, fd-1)
			}
			first = fd + 1
		}
	}
	if first <= last {
		_Py_closerange(first, last)
	}
}

// cancel_result is what a system call returns.
type cancel_result struct {
	n   int
	err error
}

// cancel_fd_call makes call, a system call on the descriptor that it is
// given, as cancel_call: it returns the number, or -1 with ts.errno set
// (EINTR when the cancellation of e interrupted it).
//
// A call that was given up can still be on its way into the kernel, and must
// not reach another file that has the number fd by then: one of the host, or
// of a later Run. So it uses a duplicate of fd, whose number is free only
// after the call. The close of a duplicate of a device would release the
// locks that the process has on it (lockf), so there the call uses fd, and
// the close of fd waits for it (cancel_fds, and in a sandbox its table).
func cancel_fd_call(ts *ThreadState, e eintr, fd int, device bool, call func(fd int) (int, error)) int {
	end := func() {}
	if e.cancel != nil {
		own := -1
		if !device {
			own, _ = unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
		}
		if own >= 0 {
			fd = own
			cancel_fds_begin(fd, true)
			end = func() { cancel_fds_end(fd) }
		} else {
			if !sandboxFdHold(ts, fd) {
				return -1
			}
			cancel_fds_begin(fd, false)
			sb := ts.interp.sandbox
			end = func() {
				cancel_fds_end(fd)
				if sb != nil {
					sb.fds.done(fd)
				}
			}
		}
	}
	r, made := cancel_call(ts, e, func() cancel_result {
		defer end()
		n, err := call(fd)
		return cancel_result{n, err}
	})
	switch {
	case made == cancelCallNotMade:
		end()
		ts.errno = EINTR
		return -1
	case made == cancelCallGivenUp:
		cancel_fds_give_up(fd)
		ts.errno = EINTR
		return -1
	case r.err != nil:
		ts.errno = posix_errno(r.err)
		return -1
	}
	return r.n
}

// cancel_blocks reports whether a read of fd, or a write of n bytes to it (n
// is 0 for a read), can block for good on the thread of a Run that can be
// cancelled, although fd was ready: in blocking mode, that of a terminal or
// another device (device) or a socket, whose settings say how much it waits
// for, and that of a pipe when the write is larger than the room that a pipe
// has at least when it is ready, or when another thread can take the bytes or
// the room first.
func cancel_blocks(ts *ThreadState, e eintr, fd, n int) (blocks, device bool) {
	if e.cancel == nil {
		return false, false
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil {
		return false, false
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFIFO:
		return (n > PIPE_BUF || !cancel_alone(ts)) && fd_blocks(fd), false
	case unix.S_IFSOCK:
		return fd_blocks(fd), false
	case unix.S_IFCHR:
		return fd_blocks(fd), true
	}
	return false, false
}

// cancel_alone reports whether ts is the only thread that runs Python code
// of its runtime. The other processes that may have the pipe do not count: a
// program that may start them has other ways to hold its host.
func cancel_alone(ts *ThreadState) bool {
	interp := ts.interp
	HEAD_LOCK(interp.runtime)
	alone := interp.runtime.interpreters.head.next == nil
	HEAD_UNLOCK(interp.runtime)
	if !alone || ts.whence == _PyThreadState_WHENCE_THREADING {
		return false
	}
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for t := interp.threads.head; t != nil; t = t.next {
		// The interpreter's first thread state rests while a Run has one
		// of its own.
		if t != ts && t.whence != _PyThreadState_WHENCE_INIT {
			return false
		}
	}
	return true
}

// cancel_read is libc_read for fd, which cancel_blocks tells can block.
func cancel_read(ts *ThreadState, e eintr, fd int, device bool, buf []byte) int {
	own := make([]byte, min(len(buf), cancelReadSize))
	n := cancel_fd_call(ts, e, fd, device, func(fd int) (int, error) { return unix.Read(fd, own) })
	if n > 0 {
		copy(buf, own[:n])
	}
	return n
}

// cancel_write is libc_write for fd, which cancel_blocks tells can block.
func cancel_write(ts *ThreadState, e eintr, fd int, device bool, buf []byte) int {
	own := append([]byte(nil), buf...)
	return cancel_fd_call(ts, e, fd, device, func(fd int) (int, error) { return unix.Write(fd, own) })
}

// cancel_errno_call is cancel_fd_call for a call on the device fd that
// returns an errno.
func cancel_errno_call(ts *ThreadState, e eintr, fd int, call func(fd int) int) int {
	if cancel_fd_call(ts, e, fd, true, func(fd int) (int, error) {
		if errno := call(fd); errno != 0 {
			return -1, unix.Errno(errno)
		}
		return 0, nil
	}) < 0 {
		return ts.errno
	}
	return 0
}

// close_lingers reports whether the close of fd waits: that of a socket
// with SO_LINGER, until its peer has the bytes that it sent.
func close_lingers(fd int) bool {
	l, err := unix.GetsockoptLinger(fd, unix.SOL_SOCKET, unix.SO_LINGER)
	return err == nil && l.Onoff != 0 && l.Linger != 0
}

// close_linger_off makes the close of the socket fd not wait: the kernel
// sends what is left by itself.
func close_linger_off(fd int) {
	_ = unix.SetsockoptLinger(fd, unix.SOL_SOCKET, unix.SO_LINGER, &unix.Linger{})
}

// cancel_close is unix.Close for the thread of ts, which need not hold the
// GIL. The number fd is free when it returns, whatever the file does: a
// close that lingers is that of a duplicate, and goes on by itself once the
// cancellation has interrupted the wait for it.
func cancel_close(ts *ThreadState, fd int) error {
	if held, err := cancel_fds_close(fd); held {
		return err
	}
	if ts == nil || ts.cancel == nil || !close_lingers(fd) {
		return unix.Close(fd)
	}
	own, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		close_linger_off(fd)
		return unix.Close(fd)
	}
	cancel_fds_begin(own, true)
	if err := unix.Close(fd); err != nil {
		cancel_fds_end(own)
		return err
	}
	err, end := cancel_call(ts, cancel_wait_detached(ts), func() error { return cancel_fds_end(own) })
	if end == cancelCallNotMade {
		close_linger_off(own)
		return cancel_fds_end(own)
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

// sock_own_fd returns a descriptor for the socket of fd that no other thread
// can replace (os.dup2) while a call on the socket waits, which own tells
// the caller to close (cancel_fds_end): fd itself when no other thread runs, or when the
// process has no descriptor left. The caller holds fd in the table of a
// sandbox.
func sock_own_fd(ts *ThreadState, fd int) (n int, own bool) {
	if !cancel_alone(ts) {
		if n, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0); err == nil {
			cancel_fds_begin(n, true)
			return n, true
		}
	}
	return fd, false
}

// sock_shut_peer ends a call that waits in the kernel on the socket fd: a
// shutdown of the socket wakes it.
type sock_shut_peer struct {
	fd     int
	kicked bool
}

func (s *sock_shut_peer) unblock() {
	if !s.kicked {
		// The call may be about to return, or not have begun to wait.
		s.kicked = true
		return
	}
	_ = unix.Shutdown(s.fd, unix.SHUT_RDWR)
}

// sock_connect_peer ends an accept that waits in the kernel on the listening
// socket fd: it connects to the socket.
type sock_connect_peer struct {
	fd     int
	kicked bool
}

func (s *sock_connect_peer) unblock() {
	if !s.kicked {
		s.kicked = true
		return
	}
	if unix.Shutdown(s.fd, unix.SHUT_RDWR) == nil {
		return // linux: the accept fails
	}
	sa, err := unix.Getsockname(s.fd)
	if err != nil {
		return
	}
	family := unix.AF_UNIX
	switch sa.(type) {
	case *unix.SockaddrInet4:
		family = unix.AF_INET
	case *unix.SockaddrInet6:
		family = unix.AF_INET6
	}
	peer, err := unix.Socket(family, unix.SOCK_STREAM, 0)
	if err != nil {
		return
	}
	defer unix.Close(peer)
	unix.CloseOnExec(peer)
	if unix.SetNonblock(peer, true) == nil {
		_ = unix.Connect(peer, sa)
	}
}

// sock_kernel_call makes call, a call on the socket fd that can wait in the
// kernel where no signal reaches it, and which a shutdown of the socket ends
// once the cancellation of e interrupts it: it fails with EINTR then.
func sock_kernel_call(ts *ThreadState, e eintr, fd int, call func() int) int {
	if e.cancel == nil {
		return call()
	}
	if !sandboxFdHold(ts, fd) {
		return -1
	}
	defer sandboxFdDone(ts, fd)
	peer, own := sock_own_fd(ts, fd)
	if own {
		defer cancel_fds_end(peer)
	}
	b := e.block(&sock_shut_peer{fd: peer})
	n := call()
	errno := ts.errno
	if b.end() && n < 0 {
		errno = EINTR
	}
	ts.errno = errno
	return n
}
