//go:build darwin || linux

// The interruption of the blocking calls of the thread that handles
// signals by the signals of its run: what EINTR is to CPython (see
// signalmodule_unix.go, whose hub trips the signals).
//
// In C, a signal whose handler runs on the main thread interrupts the
// system call that the thread is blocked in, which fails with EINTR (the
// handlers of CPython are installed without SA_RESTART); the ported code
// then checks the signals (PyErr_CheckSignals, Py_MakePendingCalls),
// which runs the Python handler, and fails when the handler raises, or
// calls again with the time that remains (PEP 475). Go's runtime takes
// the signals on a thread of its own and restarts the system calls, so
// orochi's waits watch the signals of the run instead:
//   - A wait of the thread that handles signals (_Py_ThreadCanHandleSignals:
//     the main thread of the run) takes the count of the run's trips
//     (_signals_runtime_state.trips) when it starts (eintr_start); where
//     the wait releases the GIL itself, before it releases it. It is
//     interrupted when the count moves: signal_handler_trip, the hub's C
//     signal_handler, adds one for a signal that reaches the thread that
//     handles signals (one sent to the process, or to that thread), then
//     closes the run's event (signal_event), which the waits on Go
//     channels select on. PyErr_SetInterruptEx (_thread.interrupt_main)
//     trips the signal without a signal, which interrupts nothing in C, so
//     it does not count.
//   - A call that C restarts when the signal's action has SA_RESTART
//     (signal.siginterrupt(sig, False); signal(7)) takes
//     eintr_start_restartable: read, write, the socket calls and waitpid.
//     It is interrupted when the run's eintrs moves, the count of the
//     trips of the signals whose action has none (sighub.restart). The
//     calls that C never restarts (select, poll, epoll_wait, kevent, the
//     sleeps, pause) and the waits of the parking lot (lock.go) are
//     interrupted by every trip.
//   - A signal that has tripped before the wait starts, and whose handler has
//     not run yet, interrupts it as well (late). It came after the last look
//     at the signals, and no count tells of it any more.
//   - An interrupted wait reports what C's call reports on EINTR: errno
//     EINTR, or the wait's own result (Py_PARK_INTR for the semaphores of
//     the parking lot, lock.go), so that the code above it, CPython's,
//     handles the signal as in C.
//   - A wait on file descriptors watches the run's interrupt fd too: a pipe
//     of the run, made when a wait first needs it (intr_fd), to which
//     signal_handler_trip writes a byte (intr_write). The wait drains the
//     pipe of the bytes of the trips before it started, then waits on its
//     descriptors and the read end of the pipe; woken by the read end, it
//     is interrupted when its count moved, else the byte was an old one:
//     it drains the pipe and waits again, with the time that remains. The
//     descriptors that are ready are returned, interrupted or not: the
//     wait fails with EINTR only when none is. select.select and the poll
//     objects wait so (libc_select_intr, poll_intr).
//     Without a pipe that the wait can watch, as when the program has all the
//     descriptors of the process, its system call is interrupted as by
//     intr_call, below (wait_without_fd).
//   - A call that blocks until a descriptor is ready waits so first
//     (fd_wait_intr), then makes the call: the reads and writes of
//     _Py_read and _Py_write (fileutils.go: os.read, os.write, FileIO, so
//     input()), and the other calls of os. It does not wait for a
//     descriptor that is ready or in non-blocking mode, nor for a regular
//     file of FileIO, which is always ready. The calls of the blocking
//     sockets wait too (socketmodule_eintr.go), and the sockets with a
//     timeout poll with poll_intr (internal_select).
//   - A call that may block in the kernel all the same is made by
//     intr_call: the trip, and the cancellation of a Run, interrupt the
//     system call itself, with a signal sent to its thread. That is the call
//     after such a wait, as another process may have read what there was, a
//     write of more than PIPE_BUF bytes, the open of a FIFO, the lock of a
//     file and connect. epoll.poll and kqueue.control, in which an event
//     loop waits at each turn, are such calls too, one system call each, as
//     in C (intr_wait: epoll_wait_intr in selectmodule_linux.go, kevent_intr
//     in selectmodule_darwin.go). So the interruption of every call is an
//     eintr, which
//     either a wait watches or intr_call acts on, whether a signal or the
//     cancellation causes it; the exceptions are the few calls that no
//     signal ends.
//   - os.waitpid waits for a helper goroutine that waits for the change of
//     state with waitid and WNOWAIT, and on the run's event
//     (waitpid_intr in posixmodule.go).
//   - The pipe's descriptors are not open for Python code (runtime_fds.go),
//     as CPython has none at their numbers, and they make way when os.dup2
//     takes one of them (intr_fd_yield). But the Go program that embeds the
//     interpreter can close them, and their numbers may be another file's
//     then. As CPython keeps the fd of
//     /dev/urandom (Python/bootstrap_hash.c), the run keeps the identity
//     of each end (st_dev and st_ino) and checks it before each use: the
//     wait makes a new pipe when it changed, and signal_handler_trip does
//     not write. darwin gives a new pipe the inode numbers of one just
//     closed, so there the ends have a mark too (intr_mark: the
//     F_NOSIGPIPE flag of the open file), which a pipe that the program
//     made on the numbers lacks. A pipe whose ends fail the check is
//     forgotten without closing them: their numbers are the program's.
//   - The finalizers of what an idle program dropped (idlegc.go) wake a
//     wait too (signal_wake). A wait that C never restarts ends with EINTR
//     for them, as for a signal: the code above it runs them where it checks
//     the signals, and waits again. A call that C restarts must not return
//     for them, as a signal with SA_RESTART would have its handler run
//     before the call is over then, and a send would return the count of
//     the bytes that it sent so far: its wait runs them itself (finalize)
//     and goes on.
//   - The waits of the other threads are not interrupted, as signals reach
//     the main thread in CPython; nor are those of a run without signals.
//     A wait whose call cannot block (a timeout of 0) needs no
//     interruption.

package vm

import (
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

/* --- the interruption of a wait ---------------------------------------- */

// eintr is the interruption of a wait by the signals of a run: the run's
// signal state and its count of trips when the wait started, and the count
// that interrupts the wait (the trips, or the run's eintrs) with its value
// then; and the count of the run's wakes then (signal_wake), and whether
// one ends the wait. orochi: and by the cancellation of the Run of the
// thread (cancel.go): the cancellation, its stage when the wait started, and
// whether it interrupts the wait at once. The zero value interrupts
// nothing: the wait of a thread that does not handle signals, or of a run
// without signals, in a Run without a cancellation.
type eintr struct {
	state *_signals_runtime_state
	n     uint64
	count *atomic.Uint64
	m     uint64
	wakes uint64
	wake  bool
	// late says that a signal that came before the wait started interrupts it
	// at once (_signals_runtime_state.late).
	late bool

	cancel *ThreadCancel
	stage  uint32
	pre    bool

	// unwound is set when a greenlet waited in a finalizer that the wait ran, and is
	// unwound now (greenletobject.go): it interrupts the wait.
	unwound bool

	// end is closed when a memory fault ends the run (runtime_end.go): the
	// parking lot (lock.go) waits on it too.
	end <-chan struct{}
}

// eintr_start returns the interruption of a wait of ts that starts now:
// the zero eintr unless ts is the thread that handles the signals of its
// run, or its Run has a cancellation. Every signal that trips interrupts
// it: the wait of a call that C never restarts (select, poll, the sleeps).
func eintr_start(ts *ThreadState) eintr {
	e := eintr_from_now(ts)
	if e.state != nil {
		e.late = e.state.late(e.n, sigEndsWait)
	}
	return e
}

// eintr_from_now is eintr_start without the signals that have tripped already.
func eintr_from_now(ts *ThreadState) eintr {
	var e eintr
	if state := eintr_state(ts); state != nil {
		n := state.trips.Load()
		e = eintr{state: state, n: n, count: &state.trips, m: n, wakes: state.wakes.Load(), wake: true}
	}
	e.cancel, e.stage, e.pre = cancel_wait(ts)
	return e
}

// eintr_start_lock is eintr_start for a wait of the parking lot, whose
// caller may wait again without a look at the signals: when the cancellation
// interrupts it at once, it does not so interrupt the next one (cancel.go), and
// a signal that has tripped already is left to a wait whose caller looks.
func eintr_start_lock(ts *ThreadState) eintr {
	e := eintr_from_now(ts)
	if e.pre {
		e.pre = e.cancel.take_armed()
	}
	return e
}

// eintr_start_restartable is eintr_start for the wait of a call that C
// restarts when the signal's action has SA_RESTART (read, write, the
// socket calls, waitpid): only the signals whose action has none
// interrupt it (the run's eintrs). A byte of the interrupt fd from a
// signal with SA_RESTART is an old one for it.
func eintr_start_restartable(ts *ThreadState) eintr {
	var e eintr
	if state := eintr_state(ts); state != nil {
		m, n := state.eintrs.Load(), state.trips.Load()
		e = eintr{state: state, n: n, count: &state.eintrs, m: m, wakes: state.wakes.Load(), late: state.late(n, sigEndsRestartable)}
	}
	e.cancel, e.stage, e.pre = cancel_wait(ts)
	return e
}

// eintr_start_open is eintr_start_restartable for open, which waits for
// the other end of a FIFO: darwin's fails with EINTR for a signal whose
// action has SA_RESTART too, as a C program shows.
func eintr_start_open(ts *ThreadState) eintr {
	e := eintr_start_restartable(ts)
	if !open_restarts {
		e = e.every()
	}
	return e
}

// eintr_state returns the signal state of the run of ts when ts is the
// thread that handles its signals, else nil.
func eintr_state(ts *ThreadState) *_signals_runtime_state {
	if ts == nil || ts.interp == nil || !_Py_ThreadCanHandleSignals(ts, ts.interp) {
		return nil
	}
	return sighub_state(ts.interp)
}

// none reports whether nothing interrupts the wait of e.
func (e eintr) none() bool {
	return e.state == nil && e.cancel == nil
}

// every returns the interruption of the wait of e by every signal that
// trips (as eintr_start's), for a call that a signal interrupts whatever
// the SA_RESTART of its action.
func (e eintr) every() eintr {
	if e.state == nil {
		return e
	}
	e.count, e.m = &e.state.trips, e.n
	e.late = e.late || e.state.late(e.n, sigEndsWait)
	return e
}

// late reports whether a signal interrupts the wait that starts now, though it
// came before it: it has tripped, its handler has not run yet, and it interrupts
// the calls of the kind that ends says (sigEndsWait or sigEndsRestartable). It
// came after the last look of the thread at the signals, while the call did
// something else before it waits, such as the collection of dropped files that
// flock makes first (flockDropped). No count tells of it any more, and the wait
// would go on until the next signal. trips is the count of the trips now: each
// trip interrupts one wait in this way, as a caller that does not look at the
// signals would not wait at all otherwise.
//
// C has a gap of this kind too, between the look at the signals and the system
// call, but it is only a few instructions long.
func (state *_signals_runtime_state) late(trips uint64, ends int32) bool {
	if state.is_tripped.Load() == 0 || state.lateSeen == trips {
		return false
	}
	for i := range state.handlers {
		if state.handlers[i].tripped.Load()&ends != 0 {
			state.lateSeen = trips
			return true
		}
	}
	return false
}

// interrupted reports whether a signal that interrupts the wait tripped
// for the run since the wait started, or the cancellation interrupts it,
// or finalizers wait for the thread and end the wait (signal_wake).
func (e eintr) interrupted() bool {
	return e.wake && e.woken() || e.signaled()
}

// raised returns the channel that gets a token with each signal of the run, or
// nil when the wait of e is not that of the thread that handles them.
func (e eintr) raised() <-chan struct{} {
	if e.state == nil {
		return nil
	}
	return e.state.raised
}

// tripped reports whether a signal waits for its handler.
func (e eintr) tripped() bool { return e.state != nil && e.state.handler_waits() }

// woken reports whether finalizers wait for the thread since the wait
// started.
func (e eintr) woken() bool {
	return e.state != nil && e.state.wakes.Load() != e.wakes
}

// finalize runs the finalizers that woke the wait of e, one that does not
// end for them, on its thread ts, which waits without the GIL. It returns
// whether there was a wake. _Py_RunGC leaves them for later while the
// handler of a signal waits for the call to return.
func (e *eintr) finalize(ts *ThreadState) bool {
	if !e.woken() {
		return false
	}
	e.wakes = e.state.wakes.Load()
	errno := ts.errno
	PyEval_RestoreThread(ts) // Py_BLOCK_THREADS
	_Py_RunGC(ts)
	e.unwound = ts.unwinds
	PyEval_SaveThread(ts) // Py_UNBLOCK_THREADS
	ts.errno = errno
	return true
}

// signaled is interrupted without the finalizers, for a system call that
// goes on when they come (intr_call).
func (e eintr) signaled() bool {
	if e.late || e.state != nil && e.count.Load() != e.m {
		return true
	}
	return e.cancelled()
}

// cancelled reports whether the cancellation interrupts the wait of e, or the end of
// its greenlet.
func (e eintr) cancelled() bool {
	return e.unwound || e.cancel != nil && (e.pre || cancel_moved(e.cancel, e.stage))
}

// block is cancel_block for a call that the cancellation of e ends.
func (e eintr) block(by cancelUnblocker) *cancelBlocked {
	return e.cancel.block(e.stage, e.pre, by)
}

// wait_without_fd makes a wait of at most timeout nanoseconds (negative: no
// limit) for which e has no interrupt fd: Python code can take all the
// descriptors of the process, or leave only those that select cannot watch. wait
// makes the system call, which returns 0 when its time is up. intr_call interrupts
// it: then the wait fails with EINTR.
func (e eintr) wait_without_fd(ts *ThreadState, timeout PyTime_t, wait func(timeout PyTime_t) int) int {
	var deadline PyTime_t
	if timeout > 0 {
		deadline = _PyDeadline_Init(timeout)
	}
	return intr_call(ts, e, intr_wait, func() int {
		left := timeout
		if timeout > 0 {
			left = max(_PyDeadline_Get(deadline), 0)
		}
		interrupted := e.interrupted()
		if interrupted {
			left = 0
		}
		ts.errno = 0
		n := wait(left)
		if n == 0 && interrupted {
			ts.errno = EINTR
			return -1
		}
		return n
	})
}

// cancel_event returns the event that the next stage of the cancellation
// closes (nil without a cancellation). A wait takes it before it checks
// cancelled, as it takes event before interrupted.
func (e eintr) cancel_event() <-chan struct{} {
	if e.cancel == nil {
		return nil
	}
	return e.cancel.hub.event()
}

// event returns the run's event, which the next trip closes (nil, which
// never fires, for the zero eintr). A wait takes it, then checks
// interrupted, then waits on it, so that no trip is missed. orochi: the
// cancellation closes it too; a thread that does not handle signals takes
// the cancellation's own.
func (e eintr) event() <-chan struct{} {
	if e.state != nil {
		return e.state.signal_event()
	}
	if e.cancel != nil {
		return e.cancel.hub.event()
	}
	return nil
}

// pipe returns the interrupt fd that the wait of e watches, and the count
// of the trips, or the stage of the cancellation, when the wait started.
func (e eintr) pipe() (*intrPipe, uint64) {
	if e.state != nil {
		return &e.state.intr, e.n
	}
	if e.cancel != nil {
		return &e.cancel.hub.pipe, uint64(e.stage)
	}
	return nil, 0
}

// shared_pipe returns the interrupt fd that the wait of e watches in place of
// the one of pipe, or nil (cancel_at_end).
func (e eintr) shared_pipe() *endingPipe {
	if e.state != nil || e.cancel == nil {
		return nil
	}
	return e.cancel.hub.shared
}

// only_ends reports whether nothing but the end of the interpreter interrupts
// the wait of e, that of a started thread (cancel_at_end). It happens once, so a
// call that intr_call makes needs no wait before it, which would cost every
// call a poll.
func (e eintr) only_ends() bool { return e.shared_pipe() != nil }

// without_end returns e, or for the wait of such a thread the zero eintr: that
// of a wait for a child process, which goes on after the end of the interpreter
// as after the end of CPython. The thread takes its status then, which would
// stay in the process otherwise.
func (e eintr) without_end() eintr {
	if e.only_ends() {
		return eintr{}
	}
	return e
}

// signal_wake has the thread that handles the signals of the run of state
// run the finalizers that wait (_Py_RunGC) when it waits (see the top of
// the file). The idle run calls it (idlegc.go). A system call that
// intr_call makes goes on, unless it is a wait (intr_wait).
//
// It leaves the wait alone while the handler of a signal waits for its end,
// and returns false then:
// a signal that another thread took, or _thread.interrupt_main(), does not
// interrupt the wait, and the check of the signals after a wake would run
// the handler early. _Py_RunGC leaves the finalizers for after the handler
// too.
func (state *_signals_runtime_state) signal_wake() bool {
	if state.handler_waits() {
		return false
	}
	state.wakes.Add(1)
	state.fire_event()
	state.intr.wake()
	return true
}

/* --- the interrupt fd ---------------------------------------------------- */

// fd_identity is what tells an open file from another: the st_dev and
// st_ino of fstat.
type fd_identity struct {
	dev uint64
	ino uint64
}

// fd_identity_of returns the identity of the file of fd, and whether fstat
// succeeded.
func fd_identity_of(fd int) (fd_identity, bool) {
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil {
		return fd_identity{}, false
	}
	return fd_identity{dev: uint64(st.Dev), ino: uint64(st.Ino)}, true
}

// is reports whether fd is still the end of a run's interrupt fd whose
// identity is id: the same file, with the mark that intr_pipe gives the
// ends (intr_marked), since darwin gives a new pipe the inode numbers of
// one just closed.
func (id fd_identity) is(fd int) bool {
	got, ok := fd_identity_of(fd)
	return ok && got == id && intr_marked(fd)
}

// intrPipe is an interrupt fd: the read and write ends of a pipe (-1 when
// there is none), the identity of each, and the count of trips (of a run),
// or the stage (of a cancellation), when the read end was last drained,
// which mu guards. A run's and a cancellation's are made when a wait first
// needs them. A thread that blocks in a system call rather than in a wait
// has the call here instead.
type intrPipe struct {
	mu      sync.Mutex
	fd      [2]int
	id      [2]fd_identity
	drained uint64
	// call is the system call that the next write interrupts (intr_call).
	call intrCall
}

// intr_fd returns the read end of the run's interrupt fd for the wait of
// e, or -1: for the zero eintr, or when the pipe cannot be made. It makes
// the pipe when the run has none, or when the program closed an end of it;
// it drains the read end when signals tripped since it was last drained,
// so that the bytes of the trips before the wait started do not end it.
func (e eintr) intr_fd() int {
	p, n := e.pipe()
	if p == nil {
		return -1
	}
	if shared := e.shared_pipe(); shared != nil {
		p = &shared.intrPipe
		p.mu.Lock()
		defer p.mu.Unlock()
		if shared.ended {
			return -1 // the wait is interrupted
		}
	} else {
		p.mu.Lock()
		defer p.mu.Unlock()
	}
	if p.fd[0] >= 0 && !(p.id[0].is(p.fd[0]) && p.id[1].is(p.fd[1])) {
		p.forget()
	}
	if p.fd[0] < 0 {
		var fds [2]int
		if intr_pipe(&fds) != nil {
			return -1
		}
		for i := range fds {
			fds[i] = own_fd_high(fds[i])
		}
		for i := range fds {
			id, ok := fd_identity_of(fds[i])
			if !ok {
				unix.Close(fds[0])
				unix.Close(fds[1])
				return -1
			}
			p.id[i] = id
		}
		p.fd = fds
		own_fds_add(own_fd_entry{fd: fds[0], id: p.id[0], pipe: p})
		own_fds_add(own_fd_entry{fd: fds[1], id: p.id[1], pipe: p})
	} else if p.drained != n {
		intr_drain(p.fd[0])
	}
	p.drained = n
	return p.fd[0]
}

// intr_drain_stale drains the run's interrupt fd for the wait of e, which
// a byte of a trip before the wait started woke.
func (e eintr) intr_drain_stale() {
	p, _ := e.pipe()
	if p == nil {
		return
	}
	if shared := e.shared_pipe(); shared != nil {
		p = &shared.intrPipe
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fd[0] >= 0 && p.id[0].is(p.fd[0]) {
		intr_drain(p.fd[0])
	}
}

// intr_drain reads what the read end fd of an interrupt fd holds.
func intr_drain(fd int) {
	var buf [64]byte
	for {
		n, err := unix.Read(fd, buf[:])
		if err != nil || n < len(buf) {
			return
		}
	}
}

// intr_write writes a byte to the run's interrupt fd, when the run has one
// and its write end is still the pipe's: the waits on file descriptors
// watch its read end. A full pipe (EAGAIN) holds a byte already.
func (state *_signals_runtime_state) intr_write() {
	state.intr.write()
}

// write writes a byte to the interrupt fd p (see intr_write), and
// interrupts the system call of intr_call.
func (p *intrPipe) write() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.call.active {
		p.interrupt_call()
	}
	p.write_byte()
}

// wake writes a byte to the interrupt fd p (signal_wake), and interrupts the
// wait of intr_call.
func (p *intrPipe) wake() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.call.active && p.call.mode == intr_wait {
		p.interrupt_call()
	}
	p.write_byte()
}

// write_byte writes a byte to the interrupt fd p, when its write end is
// still the pipe's. The caller holds p.mu.
func (p *intrPipe) write_byte() {
	fd := p.fd[1]
	if fd < 0 || !p.id[1].is(fd) {
		return
	}
	b := [1]byte{0}
	_, _ = unix.Write(fd, b[:])
}

// intr_close closes the run's interrupt fd: _PySignal_Fini calls it.
func (state *_signals_runtime_state) intr_close() {
	state.intr.close()
}

// close closes the interrupt fd p.
func (p *intrPipe) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.forget()
}

// forget forgets the interrupt fd p. It closes the ends that are still the
// pipe's and leaves the others, whose numbers may be other files' now, as
// CPython forgets the fd of /dev/urandom that the program closed. The
// caller holds p.mu.
func (p *intrPipe) forget() {
	p.forget_end(0)
	p.forget_end(1)
}

// forget_end is forget for the end i. The caller holds p.mu.
func (p *intrPipe) forget_end(i int) {
	fd := p.fd[i]
	if fd < 0 {
		return
	}
	ours := p.id[i].is(fd)
	own_fds_remove(fd, p)
	if ours {
		unix.Close(fd)
	}
	p.fd[i] = -1
}

// intr_fd_yield gives up the number fd when an end of an interrupt fd has
// it, for os.dup2, which replaces what fd is, and reports whether it did.
// The end moves to another number. With no number left, the interrupt fd
// goes, and the next wait makes one when it can.
func intr_fd_yield(fd int) bool {
	p := own_fd_find(fd).pipe
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.fd {
		if p.fd[i] != fd {
			continue
		}
		high, err := -1, error(unix.EBADF)
		if p.id[i].is(fd) {
			high, err = own_fd_dup(fd)
		}
		if err != nil {
			p.forget()
			return true
		}
		own_fds_add(own_fd_entry{fd: high, id: p.id[i], pipe: p})
		own_fds_remove(fd, p)
		p.fd[i] = high
		p.write_byte() // a wait that watches the old number goes on with the new one
		return true
	}
	return false
}

/* --- the calls that block in the kernel --------------------------------- */

// intrMode says what a system call of intr_call does when a signal
// interrupts it.
type intrMode int

const (
	// intr_again: nothing, so that it can be made again (open, flock).
	intr_again intrMode = iota
	// intr_partial: it returns what it did so far when it did something,
	// the count of the bytes written, for a signal whose action has
	// SA_RESTART too.
	intr_partial
	// intr_once: it goes on without the caller, which must not make it
	// again (connect, close), nor may the kernel (without_signals).
	intr_once
	// intr_wait: nothing, as intr_again, but it is a wait that C never
	// restarts (epoll_wait, kevent), which ends for the finalizers too
	// (signal_wake). It is made even when e is interrupted before it starts:
	// it must not block then, and says what is ready.
	intr_wait
)

// intr_call_mask is the mask of the thread of an intr_partial or intr_once
// call: the signals of sigfillset but intr_signal and those of a fault, which end the
// process when they are blocked.
var intr_call_mask = func() sigset_t {
	mask := sigfillset_mask()
	for _, sig := range []syscall.Signal{syscall.Signal(intr_signal), unix.SIGILL, unix.SIGTRAP,
		unix.SIGABRT, unix.SIGFPE, unix.SIGBUS, unix.SIGSEGV, unix.SIGSYS} {
		mask.del(int(sig))
	}
	return mask
}()

// intr_blocked reports whether the threads of the process block intr_signal,
// as those of a program whose parent blocked every signal do: a call needs a
// mask of its own then.
var intr_blocked = sync.OnceValue(func() bool {
	mask := exec_thread_getmask()
	return mask.has(int(intr_signal))
})

// intrCall is a system call that a thread makes and that a trip interrupts
// (intr_call): whether there is one, its number among those of the pipe, its
// interruption and mode, the thread, and whether a goroutine interrupts it
// already. returned says that the call has returned: the thread takes the
// signals that it was sent, and gets no more.
type intrCall struct {
	active       bool
	interrupting bool
	returned     bool
	number       uint64
	mode         intrMode
	thread       uintptr
	e            eintr
}

// intr_call makes call, a system call that blocks in the kernel and that e
// interrupts, for a call that no wait on a descriptor can precede (its
// descriptor is ready, or it has none, and it blocks all the same). It
// returns what call returns: -1 with ts.errno set to EINTR when a signal
// interrupted it, or its partial result, as the call does in C (mode). A
// zero eintr makes the call alone.
//
// Go's runtime installs its signal handlers with SA_RESTART and takes most
// signals on another thread, so none interrupts the call. The trip, which
// comes once the hub has the signal, sends the thread of the call a signal
// that nothing else uses (intr_signal), whose handler does nothing and has
// no SA_RESTART: the kernel then ends the call as it ends one that a signal
// of the program interrupts. The signal may come just before the thread
// enters the kernel, where it interrupts nothing, so it is sent again until
// the call is over.
//
// A signal of Go's runtime (SIGURG, with which it preempts goroutines) can
// end the call too: one that did nothing is made again. One with a partial
// result would return less than the signals of the program let it, and the
// kernel makes a close again after it, so the thread blocks the other signals
// while it makes a call of intr_partial or intr_once.
func intr_call(ts *ThreadState, e eintr, mode intrMode, call func() int) int {
	if e.none() {
		return call()
	}
	interrupted := e.signaled
	if mode == intr_wait {
		interrupted = e.interrupted
	}
	p, _ := e.pipe()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	thread := intr_thread_self()
	for {
		n := p.make_call(ts, mode, thread, e, call)
		if n < 0 && ts.errno == EINTR && mode != intr_once && !interrupted() {
			continue
		}
		return n
	}
}

// make_call makes call once for intr_call. Its ends are deferred: after a panic of
// call too, the thread gets no more signals, and has its mask back.
func (p *intrPipe) make_call(ts *ThreadState, mode intrMode, thread uintptr, e eintr, call func() int) int {
	with_lock(&p.mu, func() {
		p.call = intrCall{active: true, number: p.call.number + 1, mode: mode, thread: thread, e: e}
	})
	defer p.end_call()
	switch {
	case mode != intr_wait && e.signaled():
		ts.errno = EINTR
		return -1
	case mode == intr_partial || mode == intr_once || intr_blocked():
		var old exec_thread_sigset
		exec_thread_setmask(intr_call_mask, &old)
		defer exec_thread_setmask_back(&old)
	}
	return call()
}

// end_call ends the call of p.
func (p *intrPipe) end_call() {
	if !p.call_over(false) {
		exec_thread_getmask() // the thread takes its signals at the latest in a system call
		p.call_over(true)
	}
}

// call_over makes the call of p, which has returned, no longer active, unless a
// goroutine sends signals to the thread, which has not taken them.
func (p *intrPipe) call_over(taken bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.call.interrupting && !taken {
		p.call.returned = true
		return false
	}
	p.call.active = false
	p.call.e = eintr{}
	return true
}

// fd_call_intr makes call, a system call that waits until fd is ready for
// events and that e interrupts: it waits with fd_wait_intr, which costs no
// signal and lets the finalizers run, and then makes the call as intr_call
// does, since it waits all the same when another reader of the pipe or the
// socket took what there was. It returns what call returns, or -1 with
// ts.errno EINTR.
func fd_call_intr(ts *ThreadState, e eintr, fd int, events int16, call func() int) int {
	if !e.only_ends() && fd_wait_intr(ts, e, fd, events) < 0 {
		return -1
	}
	return intr_call(ts, e, intr_again, call)
}

// fd_write_intr is fd_call_intr for a call that writes size bytes to fd. A
// write of more than PIPE_BUF bytes may block though fd is writable, when
// the pipe or the socket has less room, so there is no wait before it. When
// a signal interrupts it, it returns the count of the bytes written, if it
// wrote some.
func fd_write_intr(ts *ThreadState, e eintr, fd int, size int, call func() int) int {
	if size > PIPE_BUF {
		return intr_call(ts, e, intr_partial, call)
	}
	if size == 0 {
		return call()
	}
	return fd_call_intr(ts, e, fd, unix.POLLOUT, call)
}

// interrupt_call starts to interrupt the call of p, if the trip that has
// come is one that interrupts it. The caller holds p.mu.
func (p *intrPipe) interrupt_call() {
	c := &p.call
	if c.interrupting {
		return
	}
	switch c.mode {
	case intr_partial:
	case intr_wait:
		if !c.e.interrupted() {
			return
		}
	default:
		if !c.e.signaled() {
			return
		}
	}
	c.interrupting = true
	number := c.number
	go run_guard_shared(func() { p.interrupt_run(number) }, no_run)
}

// interrupt_run sends intr_signal to the thread of the call of p with the
// given number until the call is over.
func (p *intrPipe) interrupt_run(number uint64) {
	if !sighub_intr_begin() {
		return
	}
	defer sighub_intr_end() // the thread has taken its signals by then
	for wait := 50 * time.Microsecond; p.interrupt(number); wait = min(2*wait, 10*time.Millisecond) {
		time.Sleep(wait)
	}
}

// interrupt sends intr_signal once to the thread of the call of p with the given
// number, unless the call has returned. It reports whether it is still active.
func (p *intrPipe) interrupt(number uint64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.call.active || p.call.number != number {
		return false
	}
	if !p.call.returned {
		intr_thread_kill(p.call.thread, intr_signal)
	}
	return true
}

/* --- the waits on file descriptors ------------------------------------- */

// poll_intr is poll (selectmodule.go) for a wait that e interrupts: it
// watches the read end of the run's interrupt fd too, and fails with EINTR
// when a signal tripped since the wait started and no descriptor of fds is
// ready. timeout is in milliseconds, negative for none.
func poll_intr(ts *ThreadState, e eintr, fds []unix.PollFd, timeout int) int {
	return ppoll_intr(ts, e, fds, PyTime_t(timeout)*1000000)
}

// ppoll_intr is poll_intr with the timeout in nanoseconds, which linux waits
// for with ppoll (poll_time).
func ppoll_intr(ts *ThreadState, e eintr, fds []unix.PollFd, timeout PyTime_t) int {
	if e.none() || timeout == 0 {
		return poll_time(ts, fds, timeout)
	}
	without := func() int {
		return e.wait_without_fd(ts, timeout, func(timeout PyTime_t) int { return poll_time(ts, fds, timeout) })
	}
	rfd := e.intr_fd()
	if rfd < 0 {
		return without()
	}
	var deadline PyTime_t
	if timeout > 0 {
		deadline = _PyDeadline_Init(timeout)
	}
	all := make([]unix.PollFd, len(fds)+1)
	for {
		if e.interrupted() {
			// The byte of the trip may be drained: what is ready now.
			n := poll(ts, fds, 0)
			if n == 0 {
				ts.errno = EINTR
				return -1
			}
			return n
		}
		copy(all, fds)
		all[len(fds)] = unix.PollFd{Fd: int32(rfd), Events: unix.POLLIN}
		n := poll_time(ts, all, timeout)
		if n < 0 && ts.errno != EINTR {
			return -1
		}
		if n >= 0 {
			for i := range fds {
				fds[i].Revents = all[i].Revents
			}
			if all[len(fds)].Revents == 0 {
				return n
			}
			if n--; n > 0 {
				return n
			}
			if e.interrupted() {
				ts.errno = EINTR
				return -1
			}
			// The byte of a trip before the wait started: wait again.
			e.intr_drain_stale()
		}
		// else EINTR: a signal that Go's runtime took on this thread, which
		// the hub may trip only after the call returned. The check at the
		// top of the loop says whether a trip since the wait started
		// interrupts it; else the wait goes on with the time that remains.
		// A result that the wait returns now must not come with the EINTR.
		ts.errno = 0
		if timeout > 0 {
			left := _PyDeadline_Get(deadline)
			if left <= 0 {
				return 0
			}
			timeout = left
		}
		if rfd = e.intr_fd(); rfd < 0 {
			return without()
		}
	}
}

// libc_select_intr is libc_select (selectmodule_darwin.go,
// selectmodule_linux.go) for a wait that e interrupts: it adds the read end
// of the run's interrupt fd to readfds, while the read end is below
// FD_SETSIZE (else it waits without it), and fails with EINTR when a
// signal tripped since the wait started and no other descriptor is ready;
// the sets are then left as they were, as select leaves them when it
// fails.
func libc_select_intr(ts *ThreadState, e eintr, nfds int, readfds, writefds, exceptfds *fd_set, timeout *timeval) int {
	if e.none() || (timeout != nil && timeout.tv_sec == 0 && timeout.tv_usec == 0) {
		return libc_select(ts, nfds, readfds, writefds, exceptfds, timeout)
	}
	rfd := e.intr_fd()
	var deadline PyTime_t
	if timeout != nil {
		var t PyTime_t
		_ = pytime_fromtimeval(ts, &t, timeout, false)
		deadline = _PyDeadline_Init(t)
	}
	// The sets as the caller gave them, for an interrupted wait and for
	// the next wait.
	var in [3]fd_set
	sets := [3]*fd_set{readfds, writefds, exceptfds}
	for i, set := range sets {
		if set != nil {
			in[i] = *set
		}
	}
	restore := func() {
		for i, set := range sets {
			if set != nil {
				*set = in[i]
			}
		}
	}
	without := func() int {
		left := PyTime_t(-1)
		if timeout != nil {
			left = max(_PyDeadline_Get(deadline), 0)
		}
		n := e.wait_without_fd(ts, left, func(left PyTime_t) int {
			restore()
			var wait *timeval
			if left >= 0 {
				wait = new(timeval)
				_PyTime_AsTimeval_clamp(left, wait, _PyTime_ROUND_CEILING)
			}
			return libc_select(ts, nfds, readfds, writefds, exceptfds, wait)
		})
		if n < 0 {
			restore()
		}
		return n
	}
	if rfd < 0 || rfd >= FD_SETSIZE || in[0].IsSet(rfd) {
		return without()
	}
	for {
		if e.interrupted() {
			// The byte of the trip may be drained: what is ready now.
			var zero timeval
			n := libc_select(ts, nfds, readfds, writefds, exceptfds, &zero)
			if n == 0 {
				restore()
				ts.errno = EINTR
				return -1
			}
			return n
		}
		r := in[0]
		r.Set(rfd)
		n := libc_select(ts, max(nfds, rfd+1), &r, writefds, exceptfds, timeout)
		if n < 0 && ts.errno != EINTR {
			return -1
		}
		if n >= 0 {
			if !r.IsSet(rfd) {
				if readfds != nil {
					*readfds = r
				}
				return n
			}
			r.Clear(rfd)
			if n--; n > 0 {
				if readfds != nil {
					*readfds = r
				}
				return n
			}
		}
		restore()
		if n >= 0 {
			if e.interrupted() {
				ts.errno = EINTR
				return -1
			}
			// The byte of a trip before the wait started: wait again.
			e.intr_drain_stale()
		}
		// else EINTR: as in ppoll_intr, the check at the top of the loop
		// says whether a trip since the wait started interrupts it.
		ts.errno = 0
		if timeout != nil {
			left := _PyDeadline_Get(deadline)
			if left <= 0 {
				for _, set := range sets {
					if set != nil {
						set.Zero()
					}
				}
				return 0
			}
			_PyTime_AsTimeval_clamp(left, timeout, _PyTime_ROUND_CEILING)
		}
		if rfd = e.intr_fd(); rfd < 0 || rfd >= FD_SETSIZE || in[0].IsSet(rfd) {
			return without()
		}
	}
}

/* --- the waits of the calls that block on a file descriptor ------------ */

// fd_wait_intr is the wait of a call of the thread that handles signals
// that blocks until fd is ready for events (unix.POLLIN for read, recv and
// accept, unix.POLLOUT for write and send), for a wait that e interrupts
// (eintr_start_restartable): it waits until fd is ready, or until a signal
// interrupts the wait, when it fails with EINTR (-1, ts.errno set), as the
// call fails in C. It returns 0 when the call may go on: fd is ready, the
// call does not block (fd_waits: it fails at once, as it would) or the wait
// cannot watch fd (the call then blocks as it would, and no signal
// interrupts it). A zero eintr does not wait. The
// wait first checks, without waiting, whether fd is ready, and asks for
// the mode of fd only when it is not.
func fd_wait_intr(ts *ThreadState, e eintr, fd int, events int16) int {
	if e.none() || fd < 0 || fd_ready_now(ts, fd, events) || !fd_waits(fd, events) {
		return 0
	}
	if fd_wait_ready(ts, e, fd, events, -1) < 0 {
		return -1
	}
	return 0
}

// fd_wait_readable is fd_wait_intr for a call that reads fd.
func fd_wait_readable(ts *ThreadState, e eintr, fd int) int {
	return fd_wait_intr(ts, e, fd, unix.POLLIN)
}

// fd_ready_now reports whether fd is ready for events now, or the check
// fails (fd_poll without waiting).
func fd_ready_now(ts *ThreadState, fd int, events int16) bool {
	ready, _, ok := fd_poll(ts, fd, events, -1, 0)
	return ready || !ok
}

// fd_blocks reports whether fd is open and in blocking mode (no O_NONBLOCK).
// A call on a number that is not open fails at once, where the wait might not
// end: darwin's select reports no error for a number above its descriptor
// table.
func fd_blocks(fd int) bool {
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	return err == nil && flags&unix.O_NONBLOCK == 0
}

// fd_waits reports whether a read (events is unix.POLLIN) or a write
// (unix.POLLOUT) of fd, which is not ready for it, waits. It fails at once
// when fd is in non-blocking mode (EAGAIN), when fd is not open or open for
// the other direction only (EBADF: the write end of a pipe is never
// readable), and when it is a stream socket that is not connected
// (ENOTCONN).
func fd_waits(fd int, events int16) bool {
	return fd_blocks(fd) && fd_opens(fd, events) && !sock_send_fails_now(fd)
}

// fd_opens reports whether fd is open for reading (events is unix.POLLIN) or
// writing (unix.POLLOUT).
func fd_opens(fd int, events int16) bool {
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	other := unix.O_WRONLY
	if events == unix.POLLOUT {
		other = unix.O_RDONLY
	}
	return err == nil && flags&unix.O_ACCMODE != other
}

// fd_wait_ready waits until fd is ready for events, at most timeout
// milliseconds (-1: no limit), for a wait that e interrupts (not the zero
// eintr): it returns 0 when fd is ready (or the wait cannot watch it), 1
// when the time is up, and -1 with ts.errno EINTR when a signal
// interrupted the wait.
func fd_wait_ready(ts *ThreadState, e eintr, fd int, events int16, timeout int) int {
	var deadline PyTime_t
	if timeout > 0 {
		deadline = _PyDeadline_Init(PyTime_t(timeout) * 1000000)
	}
	rfd := e.intr_fd()
	if e.finalize(ts) {
		rfd = e.intr_fd() // they may wait too
	}
	for rfd >= 0 {
		if e.interrupted() {
			ts.errno = EINTR
			return -1
		}
		ready, intr, ok := fd_poll(ts, fd, events, rfd, timeout)
		switch {
		case !ok && ts.errno == EINTR:
			// A signal that Go's runtime took on this thread: the count
			// of the run says whether it interrupts the wait.
		case !ok || ready:
			return 0
		case intr:
			if e.interrupted() {
				ts.errno = EINTR
				return -1
			}
			// The byte of a trip that does not interrupt the wait: one
			// before it started, or of a signal whose action has
			// SA_RESTART; or that of finalizers. Wait again.
			e.intr_drain_stale()
			for e.finalize(ts) {
			}
			rfd = e.intr_fd()
		default:
			return 1
		}
		if timeout > 0 {
			left := _PyDeadline_Get(deadline)
			if left <= 0 {
				return 1
			}
			timeout = int(_PyTime_AsMilliseconds(left, _PyTime_ROUND_CEILING))
		}
	}
	left := PyTime_t(timeout)
	if timeout > 0 {
		left = max(_PyDeadline_Get(deadline), 0)
	}
	switch n := e.wait_without_fd(ts, left, func(left PyTime_t) int {
		ms := -1
		if left >= 0 {
			ms = int(min(_PyTime_AsMilliseconds(left, _PyTime_ROUND_CEILING), INT_MAX))
		}
		ready, _, ok := fd_poll(ts, fd, events, -1, ms)
		if !ok && ts.errno == EINTR {
			return -1
		}
		return boolToInt(ready || !ok)
	}); {
	case n > 0:
		return 0
	case n == 0:
		return 1
	}
	return -1
}

// fd_poll waits until fd is ready for events, or rfd (when it is not -1)
// is readable, at most timeout milliseconds (-1: no limit): it returns
// whether fd is ready (or has an error or a hang-up), whether rfd is
// readable, and false with ts.errno set when the wait failed. Where poll
// does not watch devices (darwin: poll_handles_devices), it is select
// while the descriptors are below FD_SETSIZE.
func fd_poll(ts *ThreadState, fd int, events int16, rfd int, timeout int) (ready, intr, ok bool) {
	if !poll_handles_devices && fd < FD_SETSIZE && rfd < FD_SETSIZE {
		var r, w fd_set
		writing := events&unix.POLLOUT != 0
		if writing {
			w.Set(fd)
		} else {
			r.Set(fd)
		}
		nfds := fd + 1
		if rfd >= 0 {
			r.Set(rfd)
			nfds = max(nfds, rfd+1)
		}
		var tv *timeval
		if timeout >= 0 {
			tv = &timeval{tv_sec: int64(timeout / 1000), tv_usec: int64(timeout%1000) * 1000}
		}
		if libc_select(ts, nfds, &r, &w, nil, tv) < 0 {
			return false, false, false
		}
		if writing {
			ready = w.IsSet(fd)
		} else {
			ready = r.IsSet(fd)
		}
		return ready, rfd >= 0 && r.IsSet(rfd), true
	}
	fds := [2]unix.PollFd{{Fd: int32(fd), Events: events}, {Fd: int32(rfd), Events: unix.POLLIN}}
	nfds := 1
	if rfd >= 0 {
		nfds = 2
	}
	if poll(ts, fds[:nfds], timeout) < 0 {
		return false, false, false
	}
	return fds[0].Revents != 0, rfd >= 0 && fds[1].Revents != 0, true
}
