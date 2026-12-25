//go:build darwin || linux

// The signal masks and the pending signals of the threads of a run, for
// the hub of orochi's signals (signalmodule_unix.go).
//
// orochi: a mask belongs to a thread (pthread_sigmask(3)), and a thread of
// Python is a goroutine, which has none. So the hub keeps the mask of each
// thread, by its identifier, which the thread states that run on the thread
// share: a new thread starts with the mask of the thread that starts it. A
// signal is sent to a thread (signal.raise_signal, signal.pthread_kill) or
// to the process:
//   - one sent to a thread that blocks it waits for that thread;
//   - one sent to the process goes to a thread that does not block it, the
//     main thread first (receiver). The Python handler runs in the main
//     thread in any case, but the signal ends the main thread's wait only
//     when the main thread takes it, as only that thread's system call fails
//     with EINTR in C. When every thread blocks it, it waits: on linux for
//     the first thread that unblocks it or waits for it with sigwait, and
//     sigpending shows it in every thread (signal(7), sigpending(2)); on
//     darwin for the main thread alone (sigpend_process), whose pending
//     signals a sigwait of any thread takes, as it does those of the others.
//
// The threads that the hub knows are the main thread of the run and those
// that _thread starts. A thread that a Go program makes for the run by
// itself (PyThreadState_New in a goroutine) is not one that takes a signal
// from the process.
//
// Most programs mask nothing. Then no thread has an entry in the table, and
// the start and the end of a thread cost an atomic addition each.

package vm

import (
	"slices"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// sigpend is a set of pending signals, with what each carries.
type sigpend struct {
	set  sigset_t
	info map[int]siginfo_t
}

// add keeps sig pending. The first of several instances stays (signal(7)).
func (p *sigpend) add(sig int, info siginfo_t) {
	if p.set.has(sig) {
		return
	}
	if p.info == nil {
		p.info = make(map[int]siginfo_t)
	}
	p.set.add(sig)
	p.info[sig] = info
}

func (p *sigpend) del(sig int) {
	p.set.del(sig)
	delete(p.info, sig)
}

// take takes the lowest pending signal of set, or returns 0.
func (p *sigpend) take(set sigset_t) (int, siginfo_t) {
	if p.set&set == 0 {
		return 0, siginfo_t{}
	}
	sig := (p.set & set).first()
	info := p.info[sig]
	p.del(sig)
	return sig, info
}

// sigthread is what the hub keeps of a thread that blocks signals, waits
// for some with sigwait and the like, or has some pending.
type sigthread struct {
	mask    sigset_t
	waiting sigset_t
	pend    sigpend
}

// holds reports whether the thread keeps sig pending when it arrives.
func (t *sigthread) holds(sig int) bool { return (t.mask | t.waiting).has(sig) }

// sigthreads is the threads of a run. The hub's mutex guards table.
type sigthreads struct {
	main  PyThread_ident_t
	table map[PyThread_ident_t]*sigthread
	// used is the length of table, for the threads that start and end
	// without the mutex.
	used atomic.Int32
	// started counts the threads that _thread started and that have not
	// ended.
	started atomic.Int32
}

// get returns the entry of the thread ident, which it makes when there is
// none. The caller calls tidy when it is done.
func (ths *sigthreads) get(ident PyThread_ident_t) *sigthread {
	t := ths.table[ident]
	if t == nil {
		if ths.table == nil {
			ths.table = make(map[PyThread_ident_t]*sigthread)
		}
		t = new(sigthread)
		ths.table[ident] = t
		ths.used.Store(int32(len(ths.table)))
	}
	return t
}

// peek returns the entry of the thread ident, or an empty one.
func (ths *sigthreads) peek(ident PyThread_ident_t) *sigthread {
	if t := ths.table[ident]; t != nil {
		return t
	}
	return new(sigthread)
}

// tidy removes the entry of the thread ident when nothing is left in it.
func (ths *sigthreads) tidy(ident PyThread_ident_t) {
	if t := ths.table[ident]; t != nil && t.mask|t.waiting|t.pend.set == 0 {
		delete(ths.table, ident)
		ths.used.Store(int32(len(ths.table)))
	}
}

// held returns the signals that a thread of the run blocks or waits for.
func (ths *sigthreads) held() sigset_t {
	var set sigset_t
	for _, t := range ths.table {
		set |= t.mask | t.waiting
	}
	return set
}

// sigreceiver says which thread takes a signal that is sent to the process.
type sigreceiver int

const (
	sig_to_main  sigreceiver = iota // the main thread
	sig_to_other                    // another thread, which does not block it
	sig_to_none                     // none: it is kept pending
)

// receiver returns the thread of the run that takes sig, which is sent to
// the process, and for sig_to_none the thread that waits for it (0: none
// does). The caller holds sighub.mu.
func (ths *sigthreads) receiver(sig int) (sigreceiver, PyThread_ident_t) {
	if len(ths.table) == 0 || !ths.peek(ths.main).holds(sig) {
		return sig_to_main, 0
	}
	blocked := int32(0)
	waiter := PyThread_ident_t(0)
	for ident, t := range ths.table {
		if t.waiting.has(sig) {
			if waiter == 0 || ident < waiter {
				waiter = ident
			}
		} else if t.mask.has(sig) {
			blocked++
		}
	}
	if waiter == 0 && blocked <= ths.started.Load() {
		return sig_to_other, 0
	}
	return sig_to_none, waiter
}

// sighub_apply_set calls sighub_apply for the signals of set. The caller
// holds sighub.mu.
func sighub_apply_set(set sigset_t) {
	for sig := 1; set != 0; sig++ {
		if set.has(sig) {
			set.del(sig)
			sighub_apply(sig)
		}
	}
}

// sighub_thread_start tells the hub of the thread ident, which the thread
// of ts has started and which runs no code yet: it has its mask.
func sighub_thread_start(ts *ThreadState, ident PyThread_ident_t) {
	state := sighub_state(ts.interp)
	if state == nil {
		return
	}
	if state.threads.used.Load() == 0 {
		// Only this thread sets its mask, so it has none.
		state.threads.started.Add(1)
		return
	}
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	state.threads.started.Add(1)
	if mask := state.threads.peek(PyThread_get_thread_ident(ts)).mask; mask != 0 {
		state.threads.get(ident).mask = mask
	}
}

// sighub_thread_end tells the hub that the thread ident of the run of
// interp has ended: the signals that were sent to it are gone, and a signal
// that all the others block is blocked now.
func sighub_thread_end(interp *Interpreter, ident PyThread_ident_t) {
	state := sighub_state(interp)
	if state == nil {
		return
	}
	state.threads.started.Add(-1)
	if state.threads.used.Load() == 0 {
		return
	}
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	set := state.threads.held()
	if state.threads.table[ident] != nil {
		delete(state.threads.table, ident)
		state.threads.used.Store(int32(len(state.threads.table)))
	}
	sighub_apply_set(set)
}

// thread_mask returns the mask of the thread of ts. The caller holds
// sighub.mu.
func (state *_signals_runtime_state) thread_mask(ts *ThreadState) sigset_t {
	return state.threads.peek(PyThread_get_thread_ident(ts)).mask
}

// thread_pending returns the signals that sigpending shows to the thread of
// ts: those sent to it and those sent to the process. The caller holds
// sighub.mu.
func (state *_signals_runtime_state) thread_pending(ts *ThreadState) sigset_t {
	return state.pend.set | state.threads.peek(PyThread_get_thread_ident(ts)).pend.set
}

// hold keeps sig, which is sent to the process, pending; waiter is the
// thread that waits for it, or 0. The caller holds sighub.mu.
func (state *_signals_runtime_state) hold(sig int, waiter PyThread_ident_t, info siginfo_t) {
	switch {
	case waiter != 0:
		state.threads.get(waiter).pend.add(sig, info)
	case sigpend_process:
		state.pend.add(sig, info)
	default:
		state.threads.get(state.threads.main).pend.add(sig, info)
	}
}

// discard drops the pending instances of sig. The caller holds sighub.mu.
func (state *_signals_runtime_state) discard(sig int) {
	state.pend.del(sig)
	for ident, t := range state.threads.table {
		t.pend.del(sig)
		state.threads.tidy(ident)
	}
}

// sigwait_take takes a pending signal of set for the thread of ts, or
// returns 0. first says that the thread has not waited yet. The caller holds
// sighub.mu.
func (state *_signals_runtime_state) sigwait_take(ts *ThreadState, set sigset_t, first bool) (int, siginfo_t) {
	ths := &state.threads
	if first && !sigpend_process {
		// Those of every thread, in the order in which they started.
		idents := make([]PyThread_ident_t, 0, len(ths.table))
		for ident := range ths.table {
			idents = append(idents, ident)
		}
		slices.SortFunc(idents, func(a, b PyThread_ident_t) int {
			switch {
			case a == b:
				return 0
			case a == ths.main || b != ths.main && a < b:
				return -1
			}
			return 1
		})
		for _, ident := range idents {
			if sig, info := ths.table[ident].pend.take(set); sig != 0 {
				ths.tidy(ident)
				return sig, info
			}
		}
		return 0, siginfo_t{}
	}
	if sig, info := ths.peek(PyThread_get_thread_ident(ts)).pend.take(set); sig != 0 {
		return sig, info
	}
	return state.pend.take(set)
}

// sighub_unhold gives the pending signals that the thread of ts no longer
// blocks or waits for their actions, in that thread: after its mask or its
// wait changed.
func sighub_unhold(ts *ThreadState, state *_signals_runtime_state) {
	ident := PyThread_get_thread_ident(ts)
	for {
		var sig int
		var info siginfo_t
		with_lock(&sighub.mu, func() {
			t := state.threads.peek(ident)
			free := ^(t.mask | t.waiting)
			sig, info = t.pend.take(free)
			if sig == 0 {
				sig, info = state.pend.take(free)
			}
			state.threads.tidy(ident)
		})
		if sig == 0 {
			return
		}
		info.ts = ts
		sighub_deliver(sig, state, true, info)
	}
}

// pthread_sigmask is the C library's pthread_sigmask for the thread of ts:
// it returns 0 or an errno value. The pending signals that it unblocks take
// their actions before it returns.
func pthread_sigmask(ts *ThreadState, how int, set sigset_t, oset *sigset_t) int {
	state := sighub_state(ts.interp)
	if state == nil {
		*oset = 0
		if how != SIG_BLOCK && how != SIG_UNBLOCK && how != SIG_SETMASK {
			return int(unix.EINVAL)
		}
		return 0
	}
	freed, errno := state.setmask(PyThread_get_thread_ident(ts), how, set, oset)
	if freed {
		sighub_unhold(ts, state)
	}
	return errno
}

// setmask changes the mask of the thread ident for pthread_sigmask. It returns
// whether the thread no longer blocks a signal that it blocked, and an errno value.
func (state *_signals_runtime_state) setmask(ident PyThread_ident_t, how int, set sigset_t, oset *sigset_t) (freed bool, errno int) {
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	old := state.threads.peek(ident).mask
	*oset = old
	var mask sigset_t
	switch how {
	case SIG_BLOCK:
		mask = old | set
	case SIG_UNBLOCK:
		mask = old &^ set
	case SIG_SETMASK:
		mask = set
	default:
		return false, int(unix.EINVAL)
	}
	// The kernel never blocks SIGKILL and SIGSTOP (sigprocmask(2)), and the
	// C library never the signals that a set of its own cannot have.
	mask.del(int(unix.SIGKILL))
	mask.del(int(unix.SIGSTOP))
	for sig := 1; sig < Py_NSIG; sig++ {
		if !sigaddset_valid(sig) {
			mask.del(sig)
		}
	}
	if mask == old {
		return false, 0
	}
	state.threads.get(ident).mask = mask
	state.threads.tidy(ident)
	sighub_apply_set(old ^ mask)
	return old&^mask != 0, 0
}

// sigpending is the C library's sigpending for the thread of ts.
func sigpending(ts *ThreadState) sigset_t {
	state := sighub_state(ts.interp)
	if state == nil {
		return 0
	}
	sighub.mu.Lock()
	defer sighub.mu.Unlock()
	return state.thread_pending(ts)
}
