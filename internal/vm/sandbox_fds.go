// The descriptors of a sandbox (sandbox.go): the table of the file
// descriptors that the Python code of a sandboxed interpreter may use.
//
// A descriptor is a number of the process, and the process is the host's
// too: its sockets, logs and databases are numbers that Python code could
// otherwise read, write, close or dup2 over. So the code may use only the
// numbers in its table: those that the interpreter opened for it (open,
// os.open, pipe, dup, socket, accept, socketpair, openpty, kqueue, epoll,
// and the descriptors that recvmsg receives), its standard streams when
// they are descriptors, and those that the host grants
// (SandboxConfig.FDs). Every function that takes a descriptor checks it;
// a number that is not in the table is, for the code, a descriptor that
// is not open: EBADF, with a strerror that says that the sandbox has no
// such descriptor.
//
// Ordering. A close takes the number out of the table before the
// descriptor is closed, so that a number that the kernel then gives to the
// host is never the code's. An operation that uses a descriptor while it
// does not hold the GIL (a read, a write, a wait in accept) holds it in
// the table (use, done): a close by another thread in the meantime takes
// the number out of the table at once, for every later check, and leaves
// the descriptor open until the last operation that holds it is done,
// when done closes it. So no operation that passed its check ever runs on
// a number that has been closed and given to someone else. The closes
// that finalizers do (FileIO, socket, kqueue, epoll) go through the same
// path. The host's descriptors (the standard streams and the granted
// ones: shared) are never closed by the code: its close only takes them
// out of its table, and dup2 over them is refused.

package vm

import (
	"math"
	"sort"
	"sync"
	"syscall"
)

// sandboxFds is the table of descriptors of a sandbox.
type sandboxFds struct {
	mu sync.Mutex
	m  map[int]*sandboxFd
	// closed is set by closeAll. A thread of an interpreter that has ended
	// can be in a system call that opens a descriptor then: done closes it.
	closed bool
}

// sandboxFd is an entry of the table.
type sandboxFd struct {
	uses    int32 // operations in progress that hold the descriptor
	closing bool  // closed by the code: closed for real by the last done
	shared  bool  // the host's: never closed by the code
}

// errSandboxBadFd is the error of a number that is not in the table.
var errSandboxBadFd error = sandboxDenial(syscall.EBADF)

// add puts fd, a descriptor that the interpreter opened for the code, in
// the table. The number is not in it already: the table holds only open
// descriptors, and the kernel gives a new descriptor a number that is not
// open.
func (t *sandboxFds) add(fd int) {
	if fd < 0 {
		return
	}
	t.mu.Lock()
	if t.m[fd] == nil {
		t.m[fd] = &sandboxFd{}
	}
	t.mu.Unlock()
}

// addHeld is add, with fd held (use) for the interpreter, which makes
// system calls on it before the code has it (sandboxFdAddHeld).
func (t *sandboxFds) addHeld(fd int) {
	if fd < 0 {
		return
	}
	t.mu.Lock()
	e := t.m[fd]
	if e == nil {
		e = &sandboxFd{}
		t.m[fd] = e
	}
	e.uses++
	e.closing = e.closing || t.closed
	t.mu.Unlock()
}

// addShared puts fd, a descriptor of the host, in the table. An entry that
// is there already (the same stream granted twice) keeps its holds.
func (t *sandboxFds) addShared(fd int) {
	if fd < 0 {
		return
	}
	t.mu.Lock()
	if e := t.m[fd]; e != nil {
		e.shared, e.closing = true, false
	} else {
		t.m[fd] = &sandboxFd{shared: true}
	}
	t.mu.Unlock()
}

// isShared reports whether fd is a descriptor of the host that the code may
// use now: a standard stream, or one of SandboxConfig.FDs.
func (t *sandboxFds) isShared(fd int) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.m[fd]
	return e != nil && e.shared && !e.closing
}

// has reports whether the code may use fd now.
func (t *sandboxFds) has(fd int) bool {
	t.mu.Lock()
	e := t.m[fd]
	ok := e != nil && !e.closing
	t.mu.Unlock()
	return ok
}

// use holds fd for an operation, if the code may use it; done ends the
// operation.
func (t *sandboxFds) use(fd int) bool {
	t.mu.Lock()
	e := t.m[fd]
	ok := e != nil && !e.closing
	if ok {
		e.uses++
	}
	t.mu.Unlock()
	return ok
}

// useTarget is use for a descriptor that the operation replaces (the
// target of dup2): it must be the code's own, not the host's.
func (t *sandboxFds) useTarget(fd int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.m[fd]
	switch {
	case e == nil || e.closing:
		return errSandboxBadFd
	case e.shared:
		return errSandboxForbidden
	}
	e.uses++
	return nil
}

// done ends an operation that use began, and closes the descriptor when
// the code closed it in the meantime and this was the last operation.
func (t *sandboxFds) done(fd int) {
	t.mu.Lock()
	e := t.m[fd]
	if e == nil {
		t.mu.Unlock()
		return
	}
	e.uses--
	closeNow := e.uses == 0 && e.closing
	if closeNow {
		delete(t.m, fd)
	}
	t.mu.Unlock()
	if closeNow {
		sbCloseFd(fd)
	}
}

// close is the code's close of fd: it takes fd out of the table, and
// closes it now, or, while operations hold it, when the last is done. A
// descriptor of the host is only taken out of the table. It fails with
// errSandboxBadFd for a number that is not in the table, and returns the
// error of the close of the system otherwise.
func (t *sandboxFds) close(fd int) error {
	now, err := t.take(fd)
	if now {
		return sbCloseFd(fd)
	}
	return err
}

// take takes fd out of the table for close, and reports whether the caller
// closes the descriptor now.
func (t *sandboxFds) take(fd int) (now bool, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.m[fd]
	switch {
	case e == nil || e.closing:
		return false, errSandboxBadFd
	case e.shared:
		delete(t.m, fd)
		return false, nil
	case e.uses > 0:
		e.closing = true
		return false, nil
	}
	delete(t.m, fd)
	return true, nil
}

// closeAll closes the descriptors of the table, as the code's close of each
// does.
func (t *sandboxFds) closeAll() {
	t.mu.Lock()
	t.closed = true
	t.mu.Unlock()
	for _, fd := range t.inRange(0, math.MaxInt) {
		t.close(fd)
	}
}

// inRange returns the numbers of the table from low to high, in order.
func (t *sandboxFds) inRange(low, high int) []int {
	t.mu.Lock()
	var fds []int
	for fd, e := range t.m {
		if fd >= low && fd <= high && !e.closing {
			fds = append(fds, fd)
		}
	}
	t.mu.Unlock()
	sort.Ints(fds)
	return fds
}

// sandboxFdAdd puts fd, a descriptor that the interpreter of ts opened
// for its Python code, in the table of its sandbox, if it has one.
func sandboxFdAdd(ts *ThreadState, fd int) {
	if sb := ts.interp.sandbox; sb != nil {
		sb.fds.add(fd)
	}
}

// sandboxFdAddHeld is sandboxFdAdd for a descriptor on which the
// interpreter still makes system calls before the code has it (its
// close-on-exec flag, its stat): it holds it until sandboxFdDone, so that
// another thread of the code, which may close the number as soon as it is
// in the table, cannot make it the host's in the meantime.
func sandboxFdAddHeld(ts *ThreadState, fd int) {
	if sb := ts.interp.sandbox; sb != nil {
		sb.fds.addHeld(fd)
	}
}

// sandboxFdHold checks that the code of ts may use fd and holds it until
// sandboxFdDone. Without a sandbox the code may use every number but those
// of the Go runtime and of orochi's interrupt fds (runtime_fds.go). It
// returns false, with ts.errno set to EBADF (of the sandbox, if there is
// one), for a number that the code may not use: the caller raises its error
// as for a descriptor that is not open.
func sandboxFdHold(ts *ThreadState, fd int) bool {
	if sandboxFdKnown(ts, fd) {
		sb := ts.interp.sandbox
		if sb == nil || sb.fds.use(fd) {
			return true
		}
	}
	sandboxSetBadFd(ts)
	return false
}

// sandboxSetBadFd sets ts.errno for a number that the code of ts may not
// use.
func sandboxSetBadFd(ts *ThreadState) {
	ts.errno = int(syscall.EBADF)
	if ts.interp.sandbox != nil {
		ts.errno |= sandboxErrnoFlag
	}
}

// sandboxFdUse is sandboxFdHold that raises the OSError (EBADF) itself.
func sandboxFdUse(ts *ThreadState, fd int) bool {
	if sandboxFdHold(ts, fd) {
		return true
	}
	PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
	return false
}

// sandboxFdDone ends the operation that sandboxFdHold or sandboxFdUse
// began.
func sandboxFdDone(ts *ThreadState, fd int) {
	if sb := ts.interp.sandbox; sb != nil {
		sb.fds.done(fd)
	}
}

// sandboxFdWatch is sandboxFdHold for a selector that waits for fd, which can
// also be the read end of the pipe of an event loop's port (hostasync_unix.go),
// a descriptor that Python code can wait for and do nothing else with. held says
// whether the caller calls sandboxFdDone.
func sandboxFdWatch(ts *ThreadState, fd int) (held, ok bool) {
	if host_port_fd(ts, fd) {
		return false, true
	}
	ok = sandboxFdHold(ts, fd)
	return ok, ok
}

// sandboxFdKnown reports whether the code of ts may use fd now, for the
// functions that take a descriptor into an object without a system call on
// it (socket, kqueue.fromfd, epoll.fromfd): each later use of it is
// checked again.
func sandboxFdKnown(ts *ThreadState, fd int) bool {
	if sb := ts.interp.sandbox; sb != nil {
		return sb.fds.has(fd)
	}
	return !hidden_fd(fd)
}

// WithFd runs fn while it holds fd, a descriptor that the code passed: it
// returns errSandboxBadFd for a number that the code may not use, and the
// error of fn otherwise. It may run without the GIL.
func (sb *Sandbox) WithFd(fd int, fn func() error) error {
	if !sb.fds.use(fd) {
		return errSandboxBadFd
	}
	defer sb.fds.done(fd)
	return fn()
}
