//go:build darwin || linux

package vm

import (
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// interruptibleOpen is an open(2) under way: that of a FIFO waits until
// another open has the other end, which nothing but a signal interrupts.
// The cancellation of a Run ends the wait by being the other end
// (cancel_block).
type interruptibleOpen struct {
	ts    *ThreadState
	dirFd int
	name  string
	peers []int // what unblock opened: at most one
}

// open_file opens the file name, relative to the directory dir_fd
// (DEFAULT_DIR_FD: the current one), as openat does, and as Options.Sandbox
// allows in a sandbox. It releases the GIL while it does, and fails with
// EINTR when the cancellation of the Run of ts interrupts it.
func open_file(ts *ThreadState, dir_fd int, name string, flags int, mode uint32) (int, error) {
	var call *cancelBlocked
	o := &interruptibleOpen{ts: ts, dirFd: dir_fd, name: name}
	if flags&(unix.O_NONBLOCK|unix.O_RDWR) == 0 && ts.cancel != nil {
		if !cancel_alone(ts) {
			return o.openDetached(flags, mode)
		}
		call = cancel_block(ts, o)
	}
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	fd, err := o.open(flags, mode)
	if call.end() && len(o.peers) != 0 {
		if err == nil {
			unix.Close(fd)
		}
		fd, err = -1, unix.EINTR
	}
	for _, peer := range o.peers {
		unix.Close(peer)
	}
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	return fd, err
}

// openDetached is open_file where another thread can remove or rename the
// FIFO in the meantime, so that unblock does not find it: the open runs on a
// goroutine of its own, and the cancellation gives it up.
func (o *interruptibleOpen) openDetached(flags int, mode uint32) (int, error) {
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
	var e eintr
	e.cancel, e.stage, e.pre = cancel_wait(o.ts)
	_save := PyEval_SaveThread(o.ts) // Py_BEGIN_ALLOW_THREADS
	defer PyEval_RestoreThread(_save)
	_, ok := cancel_call(o.ts, e, func() bool {
		defer close(finished)
		fd, err = o.open(flags, mode)
		if !state.CompareAndSwap(0, taken) && err == nil {
			unix.Close(fd)
		}
		return true
	})
	if ok || !state.CompareAndSwap(0, given_up) {
		return fd, err
	}
	// The open ends now if the name still leads to the FIFO.
	if o.unblock(); len(o.peers) != 0 {
		go func() {
			<-finished
			unix.Close(o.peers[0])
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

// unblock opens both ends of the FIFO, which does not wait. A file of
// another type is left alone: its open ends by itself.
func (o *interruptibleOpen) unblock() {
	if len(o.peers) != 0 {
		return
	}
	var st unix.Stat_t
	var err error
	if sb := o.ts.interp.sandbox; sb != nil {
		err = sb.Stat(o.name, true, &st)
	} else {
		err = unix.Fstatat(o.dirFd, o.name, &st, 0)
	}
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFIFO {
		return
	}
	if fd, err := o.open(unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0); err == nil {
		o.peers = append(o.peers, fd)
	}
}
