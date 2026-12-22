//go:build darwin || linux

package vm

import (
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// interruptibleOpen is an open(2) that can wait on the thread of a Run that
// can be cancelled: that of a FIFO waits until another open has the other
// end, that of a serial line for its carrier. Nothing but a signal
// interrupts it, so it runs on a goroutine of its own, which the
// cancellation gives up (cancel_call), and which ends when the name still
// leads to the FIFO: unblock is the other end then.
type interruptibleOpen struct {
	ts    *ThreadState
	dirFd int
	name  string
}

// open_file opens the file name, relative to the directory dir_fd
// (DEFAULT_DIR_FD: the current one), as openat does, and as Options.Sandbox
// allows in a sandbox. It releases the GIL while it does, and fails with
// EINTR when the cancellation of the Run of ts interrupts it.
func open_file(ts *ThreadState, dir_fd int, name string, flags int, mode uint32) (int, error) {
	o := &interruptibleOpen{ts: ts, dirFd: dir_fd, name: name}
	var e eintr
	if flags&unix.O_NONBLOCK == 0 {
		e.cancel, e.stage, e.pre = cancel_wait(ts)
	}
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	defer PyEval_RestoreThread(_save)
	if e.cancel != nil && (!cancel_alone(ts) || o.waits()) {
		return o.openDetached(e, flags, mode)
	}
	return o.open(flags, mode)
}

// waits reports whether the open can wait, as that of a regular file, of a
// directory or of a name that does not exist does not. Another thread can put
// another file in the place of the one that it saw.
func (o *interruptibleOpen) waits() bool {
	var st unix.Stat_t
	if o.stat(&st) != nil {
		return false
	}
	t := st.Mode & unix.S_IFMT
	return t != unix.S_IFREG && t != unix.S_IFDIR
}

// openDetached is open on a goroutine of its own, which the cancellation of
// e gives up.
func (o *interruptibleOpen) openDetached(e eintr, flags int, mode uint32) (int, error) {
	const (
		taken = iota + 1
		given_up
	)
	var (
		state    atomic.Int32
		fd       int
		err      error
		finished = make(chan struct{})
	)
	call, dir := *o, -1
	if o.dirFd != DEFAULT_DIR_FD {
		// The open goes on with a directory of its own, as the calls of
		// cancel_fd_call do. Without one it fails or needs none, when the
		// name is absolute.
		if n, err := unix.FcntlInt(uintptr(o.dirFd), unix.F_DUPFD_CLOEXEC, 0); err == nil {
			cancel_fds_begin(n, true)
			call.dirFd, dir = n, n
		}
	}
	_, end := cancel_call(o.ts, e, func() bool {
		defer close(finished)
		fd, err = call.open(flags, mode)
		if dir >= 0 {
			cancel_fds_end(dir)
		}
		if !state.CompareAndSwap(0, taken) && err == nil {
			unix.Close(fd)
		}
		return true
	})
	switch {
	case end == cancelCallNotMade:
		if dir >= 0 {
			cancel_fds_end(dir)
		}
		return -1, unix.EINTR
	case end == cancelCallMade || !state.CompareAndSwap(0, given_up):
		return fd, err
	}
	if peer, ok := o.unblock(); ok {
		go func() {
			<-finished
			unix.Close(peer)
		}()
	}
	return -1, unix.EINTR
}

func (o *interruptibleOpen) open(flags int, mode uint32) (int, error) {
	if sb := o.ts.interp.sandbox; sb != nil {
		return sb.Open(o.name, flags, mode)
	}
	if o.dirFd != DEFAULT_DIR_FD {
		return unix.Openat(o.dirFd, o.name, flags, mode)
	}
	return unix.Open(o.name, flags, mode)
}

func (o *interruptibleOpen) stat(st *unix.Stat_t) error {
	if sb := o.ts.interp.sandbox; sb != nil {
		return sb.Stat(o.name, true, st)
	}
	return unix.Fstatat(o.dirFd, o.name, st, 0)
}

// unblock opens both ends of the FIFO that the open waits for, which does
// not wait itself. A file of another type is left alone.
func (o *interruptibleOpen) unblock() (fd int, ok bool) {
	var st unix.Stat_t
	if o.stat(&st) != nil || st.Mode&unix.S_IFMT != unix.S_IFIFO {
		return -1, false
	}
	var err error
	if sb := o.ts.interp.sandbox; sb != nil {
		fd, err = sb.openFIFO(o.name)
	} else {
		fd, err = o.open(unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	}
	return fd, err == nil
}
