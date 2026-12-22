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
// memory of its own: a write still writes what the pipe takes, and what a
// read gets is lost.
//
// The calls on sockets that wait in the kernel are made by the thread
// itself, and the cancellation shuts the socket down, which ends them
// (sock_kernel_call).

package vm

import (
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// cancelReadSize is the most that one read makes room for, when it reads
// into memory of its own: more than a pipe holds.
const cancelReadSize = 64 << 10

// cancel_call returns what call returns, and true; or false once the
// cancellation of e interrupts the wait for it, while call goes on: the
// next check of ts raises the interrupt then, so that no caller makes the
// call again. call uses no memory that Python code sees, nor ts.
func cancel_call[T any](ts *ThreadState, e eintr, call func() T) (T, bool) {
	if e.cancel == nil {
		return call(), true
	}
	done := make(chan T, 1)
	go func() { done <- call() }()
	for {
		event := e.cancel_event()
		select {
		case r := <-done:
			return r, true
		default:
		}
		if e.cancelled() && (e.pre || e.cancel.stage.Load() == cancelHard || !cancel_holds_import_lock(ts)) {
			var none T
			return none, false
		}
		select {
		case r := <-done:
			return r, true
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
	_, ok := cancel_call(ts, e, func() bool {
		mu.Lock()
		if !state.CompareAndSwap(0, taken) {
			mu.Unlock()
		}
		return true
	})
	return ok || !state.CompareAndSwap(0, given_up)
}

// cancel_result is what a system call returns.
type cancel_result struct {
	n   int
	err error
}

// cancel_fd_call is cancel_call for a system call on fd, which it holds in
// the table of a sandbox until the call is done, also when the cancellation
// gave it up: the number, or -1 with ts.errno set (EINTR when it was given
// up).
func cancel_fd_call(ts *ThreadState, e eintr, fd int, call func() (int, error)) int {
	sb := ts.interp.sandbox
	if e.cancel != nil && sb != nil && !sandboxFdHold(ts, fd) {
		return -1
	}
	r, ok := cancel_call(ts, e, func() cancel_result {
		n, err := call()
		if e.cancel != nil && sb != nil {
			sb.fds.done(fd)
		}
		return cancel_result{n, err}
	})
	if !ok {
		ts.errno = EINTR
		return -1
	}
	if r.err != nil {
		ts.errno = posix_errno(r.err)
		return -1
	}
	return r.n
}

// cancel_blocks reports whether a read of fd, or a write of n bytes to it (n
// is 0 for a read), can block for good on the thread of a Run that can be
// cancelled, although fd was ready: in blocking mode, that of a terminal or
// another device or a socket, whose settings say how much it waits for, and
// that of a pipe when the write is larger than the room that a pipe has at
// least when it is ready, or when another thread can take the bytes or the
// room first.
func cancel_blocks(ts *ThreadState, e eintr, fd, n int) bool {
	if e.cancel == nil {
		return false
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil {
		return false
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFIFO:
		return (n > PIPE_BUF || !cancel_alone(ts)) && fd_blocks(fd)
	case unix.S_IFCHR, unix.S_IFSOCK:
		return fd_blocks(fd)
	}
	return false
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
func cancel_read(ts *ThreadState, e eintr, fd int, buf []byte) int {
	own := make([]byte, min(len(buf), cancelReadSize))
	n := cancel_fd_call(ts, e, fd, func() (int, error) { return unix.Read(fd, own) })
	if n > 0 {
		copy(buf, own[:n])
	}
	return n
}

// cancel_write is libc_write for fd, which cancel_blocks tells can block.
func cancel_write(ts *ThreadState, e eintr, fd int, buf []byte) int {
	own := append([]byte(nil), buf...)
	return cancel_fd_call(ts, e, fd, func() (int, error) { return unix.Write(fd, own) })
}

// cancel_errno_call is cancel_fd_call for a call that returns an errno.
func cancel_errno_call(ts *ThreadState, e eintr, fd int, call func() int) int {
	errno := 0
	if cancel_fd_call(ts, e, fd, func() (int, error) {
		if errno := call(); errno != 0 {
			return -1, unix.Errno(errno)
		}
		return 0, nil
	}) < 0 {
		errno = ts.errno
	}
	return errno
}

// close_lingers reports whether the close of fd waits: that of a socket
// with SO_LINGER, until its peer has the bytes that it sent.
func close_lingers(fd int) bool {
	l, err := unix.GetsockoptLinger(fd, unix.SOL_SOCKET, unix.SO_LINGER)
	return err == nil && l.Onoff != 0 && l.Linger != 0
}

// cancel_close is unix.Close for the thread of ts, which need not hold the
// GIL. A close that lingers goes on by itself once the cancellation has
// interrupted the wait for it.
func cancel_close(ts *ThreadState, fd int) error {
	if ts == nil || ts.cancel == nil || !close_lingers(fd) {
		return unix.Close(fd)
	}
	err, _ := cancel_call(ts, cancel_wait_detached(ts), func() error { return unix.Close(fd) })
	return err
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
// the caller to close: fd itself when no other thread runs, or when the
// process has no descriptor left.
func sock_own_fd(ts *ThreadState, fd int) (n int, own bool) {
	if !cancel_alone(ts) {
		if n, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0); err == nil {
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
	peer, own := sock_own_fd(ts, fd)
	if own {
		defer unix.Close(peer)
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
