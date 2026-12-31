// Translates Python/ceval_gil.c of CPython 3.15.3, with the structures of
// Include/internal/pycore_gil.h and Include/internal/pycore_ceval_state.h,
// the pending calls of Include/internal/pycore_interp_structs.h, the eval
// breaker bits and helpers of Include/internal/pycore_ceval.h, and the mutex
// and condition variable of Include/internal/pycore_condvar.h and
// Python/condvar.h: the GIL, the eval breaker, the pending calls and
// _Py_HandlePending.
//
// orochi: how this differs from CPython:
//   - C's mutex and condition variable are Go's. PyMUTEX_T is a sync.Mutex.
//     PyCOND_T needs a timed wait (take_gil waits for the switch interval),
//     which sync.Cond lacks, so it is a list of waiters with a mutex of its
//     own: a waiter adds itself to the list while it holds the mutex of the
//     wait, then unlocks that mutex and receives from a channel of its own
//     (buffered, one element), or from a time.Timer for a timed wait.
//     PyCOND_SIGNAL takes the first waiter off the list and sends on its
//     channel; a timed wait that times out takes itself off the list, unless
//     a signal took it off first, in which case the wait counts as signaled,
//     so that no signal is lost. The waits of the GIL (PyCOND_WAIT,
//     PyCOND_TIMEDWAIT) have no spurious wakeups, which the callers allow
//     for anyway. The waits of the semaphores of lock.go
//     (pthread_cond_wait, pthread_cond_timedwait_relative_np) end early, as
//     a spurious wakeup, when a signal trips for the run of the thread that
//     handles signals (signalmodule_eintr.go), as darwin's
//     pthread_cond_wait returns after a signal handler ran: the waiter
//     takes itself off the list, unless a signal of the condition took it
//     off first, in which case the wait was signaled.
//   - The runtime is the run's (pylifecycle.go): the main thread's pending
//     calls and main thread state (CPython's
//     _PyRuntime.ceval.pending_mainthread and _PyRuntime.main_tstate) are
//     those of the runtime of the interpreter (interp.runtime).
//   - There is no current thread state: the functions take the thread state
//     they act for (PyEval_SaveThread returns it, as CPython's does).
//   - take_gil does not save and restore errno: orochi's errno is
//     ts.errno, which nothing here changes.
//   - The mutex of the pending calls is a sync.Mutex rather than a PyMutex
//     (lock.go): it is held for a few instructions and never while blocking,
//     so a PyMutex would never detach for it either.
//   - The free-threaded build (Py_GIL_DISABLED: gil->enabled, transient
//     enabling, _PyEval_EnableGILTransient, _PyEval_DisableGIL), stop-the-
//     world (only that build sets _PY_EVAL_PLEASE_STOP_BIT; _Py_HandlePending
//     keeps the branch), the JIT (_PY_EVAL_JIT_INVALIDATE_COLD_BIT is never
//     set), the instrumentation version that update_eval_breaker_for_thread
//     copies (copy_eval_breaker_bits; monitoring.go tells the thread states
//     of a change with _PY_MONITORING_ACTIVE_BIT), Py_STATS, the remote debugger (_PyRunRemoteDebugger), fork
//     (recreate_gil, _PyEval_ReInitThreads) and the deprecated
//     PyEval_InitThreads are left out.
//   - DEFAULT_INTERVAL, which ceval_gil.c defines, is sysmodule.go's.
//   - _PY_GC_SCHEDULED_BIT is defined in pystate.go, and _Py_ScheduleGC
//     in gcmodule.go.

package vm

import (
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/i2y/orochi/internal/bytecode"
)

/* --- Include/internal/pycore_condvar.h and Python/condvar.h --------- */

// PyMUTEX_T is the mutex of the GIL: C's pthread_mutex_t.
type PyMUTEX_T = sync.Mutex

// PyCOND_T is a condition variable with timed waits (see the top of the
// file): C's pthread_cond_t.
type PyCOND_T struct {
	mu      sync.Mutex
	waiters []*condWaiter
	n       atomic.Int32 // the length of waiters, written under mu (see PyCOND_SIGNAL)
	// place is the place of the next waiter in the list, if not 0 (take_gil):
	// before the waiters of the same place or a later one.
	place uint64
}

// placeFirst is the place before all that _gil_runtime_state.places gives.
const placeFirst = 1

// condWaiter is a thread waiting on a PyCOND_T.
type condWaiter struct {
	ch    chan struct{}
	place uint64
}

// enqueue adds a new waiter to cond and returns it.
func (cond *PyCOND_T) enqueue() *condWaiter {
	w := &condWaiter{ch: make(chan struct{}, 1)}
	cond.mu.Lock()
	i := len(cond.waiters)
	if cond.place != 0 {
		w.place, cond.place = cond.place, 0
		for i > 0 && cond.waiters[i-1].place >= w.place {
			i--
		}
	}
	if i == len(cond.waiters) {
		cond.waiters = append(cond.waiters, w)
	} else {
		cond.waiters = slices.Insert(cond.waiters, i, w)
	}
	cond.n.Add(1)
	cond.mu.Unlock()
	return w
}

// remove takes w off the waiters of cond and reports whether it was on.
func (cond *PyCOND_T) remove(w *condWaiter) bool {
	cond.mu.Lock()
	defer cond.mu.Unlock()
	for i, x := range cond.waiters {
		if x == w {
			copy(cond.waiters[i:], cond.waiters[i+1:])
			cond.waiters[len(cond.waiters)-1] = nil
			cond.waiters = cond.waiters[:len(cond.waiters)-1]
			cond.n.Add(-1)
			return true
		}
	}
	return false
}

// PyCOND_SIGNAL wakes one thread waiting on cond, if any. The caller holds the mutex
// that the waits for cond release: gil.mutex for gil.cond, gil.switchMutex for
// gil.switchCond, and the mutex of a _PySemaphore for its cond. orochi: the GIL
// signals each time that a thread releases or takes it, and mostly nobody waits,
// which cond.n tells without cond.mu. A thread adds itself to n before it releases
// that mutex (cond_wait), so 0 means that no thread waits for what the caller has
// changed. A thread whose wait ends by itself takes itself off without that mutex:
// n is then too large for a moment, and the list decides.
func PyCOND_SIGNAL(cond *PyCOND_T) int {
	if cond.n.Load() == 0 {
		return 0
	}
	cond.mu.Lock()
	if len(cond.waiters) > 0 {
		w := cond.waiters[0]
		copy(cond.waiters, cond.waiters[1:])
		cond.waiters[len(cond.waiters)-1] = nil
		cond.waiters = cond.waiters[:len(cond.waiters)-1]
		cond.n.Add(-1)
		w.ch <- struct{}{}
	}
	cond.mu.Unlock()
	return 0
}

// PyCOND_BROADCAST wakes all the threads waiting on cond.
func PyCOND_BROADCAST(cond *PyCOND_T) int {
	cond.mu.Lock()
	for i, w := range cond.waiters {
		w.ch <- struct{}{}
		cond.waiters[i] = nil
	}
	cond.waiters = cond.waiters[:0]
	cond.n.Store(0)
	cond.mu.Unlock()
	return 0
}

// PyCOND_WAIT unlocks mut, waits until cond is signaled and locks mut
// again. The caller holds mut. orochi: the GIL's wait, which signals do
// not interrupt (see the top of the file).
func PyCOND_WAIT(cond *PyCOND_T, mut *PyMUTEX_T) int {
	return pthread_cond_wait(cond, mut, eintr{})
}

// PyCOND_TIMEDWAIT is PyCOND_WAIT for at most us microseconds: it returns
// 1 when the wait timed out, else 0. orochi: C's waits until the absolute
// time that _PyThread_cond_after computes; here the wait is relative.
func PyCOND_TIMEDWAIT(cond *PyCOND_T, mut *PyMUTEX_T, us int64) int {
	reltime := timespec{tv_sec: us / 1000000, tv_nsec: us % 1000000 * 1000}
	if pthread_cond_timedwait_relative_np(cond, mut, &reltime, eintr{}) == int(syscall.ETIMEDOUT) {
		return 1
	}
	return 0
}

// pthread_cond_wait is the function of the C library for a PyCOND_T: it
// unlocks mut, waits until cond is signaled and locks mut again; the
// caller holds mut. It returns 0. orochi: e is the interruption of the
// wait (signalmodule_eintr.go): a signal that trips for the run of the
// thread that handles signals ends it early, as a spurious wakeup (see
// the top of the file). The semaphore of lock.go waits with it, as
// CPython's does on darwin.
func pthread_cond_wait(cond *PyCOND_T, mut *PyMUTEX_T, e eintr) int {
	return cond_wait(cond, mut, nil, e)
}

// pthread_cond_timedwait_relative_np is the function of darwin's C library
// for a PyCOND_T: pthread_cond_wait for at most the time reltime says. It
// returns ETIMEDOUT when the wait timed out, else 0. The semaphore of
// lock.go waits with it, as CPython's does on darwin.
func pthread_cond_timedwait_relative_np(cond *PyCOND_T, mut *PyMUTEX_T, reltime *timespec, e eintr) int {
	return cond_wait(cond, mut, reltime, e)
}

// cond_wait is pthread_cond_wait (reltime nil) and
// pthread_cond_timedwait_relative_np.
func cond_wait(cond *PyCOND_T, mut *PyMUTEX_T, reltime *timespec, e eintr) int {
	w := cond.enqueue()
	mut.Unlock()
	ev := e.event()
	if reltime == nil && ev == nil && e.end == nil {
		// A wait that no signal interrupts (the zero eintr).
		<-w.ch
		mut.Lock()
		return 0
	}
	var timeout <-chan time.Time
	if reltime != nil {
		timer := time.NewTimer(time.Duration(reltime.tv_sec)*time.Second + time.Duration(reltime.tv_nsec))
		defer timer.Stop()
		timeout = timer.C
	}
	r := 0
	for {
		if e.interrupted() {
			// A spurious wakeup, unless a signal took w off the list
			// first: then the wait was signaled. Both return 0.
			cond.remove(w)
			break
		}
		select {
		case <-w.ch:
		case <-timeout:
			if cond.remove(w) {
				r = int(syscall.ETIMEDOUT)
			}
			// else a signal took w off the list: the wait was signaled.
		case <-ev:
			// A trip, or a signal kept pending: check again.
			ev = e.event()
			continue
		case <-e.end:
			// The run has ended: a spurious wakeup, as above.
			cond.remove(w)
		}
		break
	}
	mut.Lock()
	return r
}

/* --- Include/internal/pycore_gil.h ------------------------------------ */

// _gil_runtime_state is a GIL. orochi: FORCE_SWITCHING is defined, as in
// CPython; the atomic fields are Go's atomic types.
type _gil_runtime_state struct {
	/* microseconds (the Python API uses seconds, though) */
	interval atomic.Uint64
	/* Last PyThreadState holding / having held the GIL. This helps us
	   know whether anyone else was scheduled after we dropped the GIL. */
	lastHolder atomic.Pointer[ThreadState]
	/* Whether the GIL is already taken (-1 if uninitialized). This is
	   atomic because it can be read without any lock taken in ceval.c. */
	locked atomic.Int32
	/* Number of GIL switches since the beginning. */
	switchNumber uint64
	/* This condition variable allows one or several threads to wait
	   until the GIL is released. In addition, the mutex also protects
	   the above variables. */
	cond  PyCOND_T
	mutex PyMUTEX_T
	// orochi: the line of the threads that wait for the GIL in take_gil: places is
	// the last place that one has got (placeFirst is not given), waiting their
	// number, and since the time since which none of them has got the GIL. mutex
	// guards them.
	places  uint64
	waiting int
	since   PyTime_t
	/* This condition variable helps the GIL-releasing thread wait for
	   a GIL-awaiting thread to be scheduled and take the GIL. */
	switchCond  PyCOND_T
	switchMutex PyMUTEX_T
	// orochi: coming is the number of threads that are about to take the GIL:
	// those that wait for it, and those that another thread has woken from a
	// lock (parkingLotPark). See gil_lets_others_run.
	coming atomic.Int32
	// orochi: idle collects when no thread holds the GIL for a while
	// (idlegc.go); nil for a GIL whose run does not. mutex guards it.
	idle *idleCollector
	// orochi: handOver is the wait of an event loop for a function that another
	// thread runs, or nil (gil_handover.go). mutex guards it.
	handOver *GILHandOver
}

/* --- Include/internal/pycore_interp_structs.h ------------------------- */

// _Py_pending_call_func is a function of a pending call. orochi: it takes
// the thread state that makes the call, as there is no current one.
type _Py_pending_call_func func(ts *ThreadState, arg any) int

type _pending_call struct {
	fn    _Py_pending_call_func
	arg   any
	flags int
}

const PENDINGCALLSARRAYSIZE = 300

type _pending_calls struct {
	handlingThread *ThreadState
	mutex          sync.Mutex
	/* Request for running pending calls. */
	npending atomic.Int32
	/* The maximum allowed number of pending calls.
	   If the queue fills up to this point then _PyEval_AddPendingCall()
	   will return _Py_ADD_PENDING_FULL. */
	max int32
	/* We don't want a flood of pending calls to interrupt any one thread
	   for too long, so we keep a limit on the number handled per pass.
	   A value of 0 means there is no limit (other than the maximum
	   size of the list of pending calls). */
	maxloop int32
	calls   [PENDINGCALLSARRAYSIZE]_pending_call
	first   int
	next    int
}

// _ceval_runtime_state is the runtime's part of the state of the
// evaluation loop (CPython's _PyRuntime.ceval). orochi: there is no perf
// trampoline, and sys_trace_profile_mutex is left out.
type _ceval_runtime_state struct {
	/* Pending calls to be made only on the main thread. */
	// The signal machinery falls back on this
	// so it must be especially stable and efficient.
	// For example, we use a preallocated array
	// for the list of pending calls.
	pendingMainthread _pending_calls
}

// _ceval_state is the state of an interpreter's evaluation loop (CPython's
// interp->ceval). orochi: recursion_limit is the interpreter's
// recursionLimit (pystate.go), and there is no instrumentation_version.
type _ceval_state struct {
	gil    *_gil_runtime_state
	ownGil int
	// pending holds the calls that any thread of the interpreter may make.
	pending _pending_calls
}

/* --- Include/internal/pycore_ceval_state.h ---------------------------- */

const MAXPENDINGCALLS = PENDINGCALLSARRAYSIZE

/*
For interpreter-level pending calls, we want to avoid spending too

	much time on pending calls in any one thread, so we apply a limit.
*/
const MAXPENDINGCALLSLOOP = 100 // MAXPENDINGCALLS > 100

/*
We keep the number small to preserve as much compatibility

	as possible with earlier versions.
*/
const MAXPENDINGCALLS_MAIN = 32

/*
For the main thread, we want to make sure all pending calls are

	run at once, for the sake of prompt signal handling.  This is
	unlikely to cause any problems since there should be very few
	pending calls for the main thread.
*/
const MAXPENDINGCALLSLOOP_MAIN = 0

/* --- Include/internal/pycore_ceval.h ---------------------------------- */

const (
	_Py_PENDING_MAINTHREADONLY = 1
	_Py_PENDING_RAWFREE        = 2
)

type _Py_add_pending_call_result = int

const (
	_Py_ADD_PENDING_SUCCESS = 0
	_Py_ADD_PENDING_FULL    = -1
)

/* Bits that can be set in PyThreadState.eval_breaker */
const (
	_PY_GIL_DROP_REQUEST_BIT = 1 << 0
	_PY_SIGNALS_PENDING_BIT  = 1 << 1
	_PY_CALLS_TO_DO_BIT      = 1 << 2
	_PY_ASYNC_EXCEPTION_BIT  = 1 << 3
	// _PY_GC_SCHEDULED_BIT (1 << 4) is in pystate.go.
	_PY_EVAL_PLEASE_STOP_BIT         = 1 << 5
	_PY_EVAL_EXPLICIT_MERGE_BIT      = 1 << 6
	_PY_EVAL_JIT_INVALIDATE_COLD_BIT = 1 << 7
)

/* Reserve a few bits for future use */
const (
	_PY_EVAL_EVENTS_BITS = 8
	_PY_EVAL_EVENTS_MASK = (1 << _PY_EVAL_EVENTS_BITS) - 1
)

func _Py_set_eval_breaker_bit(tstate *ThreadState, bit uint32) {
	tstate.evalBreakerBits.Or(uint64(bit))
}

func _Py_unset_eval_breaker_bit(tstate *ThreadState, bit uint32) {
	tstate.evalBreakerBits.And(^uint64(bit))
}

func _Py_eval_breaker_bit_is_set(tstate *ThreadState, bit uint32) bool {
	b := uint32(tstate.evalBreakerBits.Load())
	return (b & bit) != 0
}

/* --- Python/ceval_gil.c ------------------------------------------------ */

/*
   Notes about the implementation:

   - The GIL is just a boolean variable (locked) whose access is protected
     by a mutex (gil_mutex), and whose changes are signalled by a condition
     variable (gil_cond). gil_mutex is taken for short periods of time,
     and therefore mostly uncontended.

   - In the GIL-holding thread, the main loop (PyEval_EvalFrameEx) must be
     able to release the GIL on demand by another thread. A volatile boolean
     variable (gil_drop_request) is used for that purpose, which is checked
     at every turn of the eval loop. That variable is set after a wait of
     `interval` microseconds on `gil_cond` has timed out.

      [Actually, another volatile boolean variable (eval_breaker) is used
       which ORs several conditions into one. Volatile booleans are
       sufficient as inter-thread signalling means since Python is run
       on cache-coherent architectures only.]

   - A thread wanting to take the GIL will first let pass a given amount of
     time (`interval` microseconds) before setting gil_drop_request. This
     encourages a defined switching period, but doesn't enforce it since
     opcodes can take an arbitrary time to execute.

     The `interval` value is available for the user to read and modify
     using the Python API `sys.{get,set}switchinterval()`.

   - When a thread releases the GIL and gil_drop_request is set, that thread
     ensures that another GIL-awaiting thread gets scheduled.
     It does so by waiting on a condition variable (switch_cond) until
     the value of last_holder is changed to something else than its
     own thread state pointer, indicating that another thread was able to
     take the GIL.

     This is meant to prohibit the latency-adverse behaviour on multi-core
     machines where one thread would speculatively release the GIL, but still
     run and end up being the first to re-acquire it, making the "timeslices"
     much longer than expected.
     (Note: this mechanism is enabled with FORCE_SWITCHING above)
*/

// When attaching a thread, set the global instrumentation version and
// _PY_CALLS_TO_DO_BIT from the current state of the interpreter.
func update_eval_breaker_for_thread(interp *Interpreter, tstate *ThreadState) {
	npending := interp.ceval.pending.npending.Load()
	if npending != 0 {
		_Py_set_eval_breaker_bit(tstate, _PY_CALLS_TO_DO_BIT)
	} else if _Py_IsMainThread(tstate) {
		npending = interp.runtime.ceval.pendingMainthread.npending.Load()
		if npending != 0 {
			_Py_set_eval_breaker_bit(tstate, _PY_CALLS_TO_DO_BIT)
		}
	}

	// orochi: finalizers that Go queued while no thread of the interpreter
	// held the GIL wait for one that does (finalize.go).
	if interp.fin.nqueued.Load() != 0 {
		_Py_set_eval_breaker_bit(tstate, _PY_GC_SCHEDULED_BIT)
	}

	// _PY_CALLS_TO_DO_BIT was derived from other state above, so the only bits
	// we copy from our interpreter's state are the instrumentation version.
	// orochi: there is no instrumentation version (see the top of the
	// file).
}

/*
 * Implementation of the Global Interpreter Lock (GIL).
 */

func MUTEX_LOCK(mut *PyMUTEX_T)   { mut.Lock() }
func MUTEX_UNLOCK(mut *PyMUTEX_T) { mut.Unlock() }

func COND_SIGNAL(cond *PyCOND_T) { PyCOND_SIGNAL(cond) }

func COND_WAIT(cond *PyCOND_T, mut *PyMUTEX_T) { PyCOND_WAIT(cond, mut) }

// COND_TIMED_WAIT waits on cond for at most microseconds and returns 1 if
// the wait timed out, else 0 (the timeout_result of the C macro).
func COND_TIMED_WAIT(cond *PyCOND_T, mut *PyMUTEX_T, microseconds uint64) int {
	r := PyCOND_TIMEDWAIT(cond, mut, int64(min(microseconds, uint64(1<<62)/1000)))
	if r != 0 { /* 1 == timeout, 2 == impl. can't say, so assume timeout */
		return 1
	}
	return 0
}

func _gil_initialize(gil *_gil_runtime_state) {
	gil.locked.Store(-1)
	gil.interval.Store(DEFAULT_INTERVAL)
}

func gil_created(gil *_gil_runtime_state) bool {
	if gil == nil {
		return false
	}
	return gil.locked.Load() >= 0
}

// create_gil makes gil ready. orochi: the zero mutexes and condition
// variables are ready (MUTEX_INIT and COND_INIT have nothing to do).
func create_gil(gil *_gil_runtime_state) {
	gil.lastHolder.Store(nil)
	gil.locked.Store(0)
}

// destroy_gil marks gil uninitialized. orochi: MUTEX_FINI and COND_FINI
// have nothing to free.
func destroy_gil(gil *_gil_runtime_state) {
	gil.locked.Store(-1)
}

func drop_gil_impl(tstate *ThreadState, gil *_gil_runtime_state) {
	MUTEX_LOCK(&gil.mutex)
	gil.locked.Store(0)
	if tstate != nil {
		tstate.holdsGil = false
	}
	if gil.idle != nil {
		gil.idle.released(tstate)
	}
	if gil.handOver != nil {
		gil.handOver.released(tstate, gil)
	}
	COND_SIGNAL(&gil.cond)
	MUTEX_UNLOCK(&gil.mutex)
}

func drop_gil(interp *Interpreter, tstate *ThreadState, final_release int) {
	ceval := &interp.ceval
	/* If final_release is true, the caller is indicating that we're releasing
	   the GIL for the last time in this thread.  This is particularly
	   relevant when the current thread state is finalizing or its
	   interpreter is finalizing (either may be in an inconsistent
	   state).  In that case the current thread will definitely
	   never try to acquire the GIL again. */
	// XXX It may be more correct to check tstate->_status.finalizing.
	// XXX assert(final_release || !tstate->_status.cleared);

	gil := ceval.gil
	if gil.locked.Load() == 0 {
		Py_FatalError("drop_gil: GIL is not locked")
	}

	if final_release == 0 {
		/* Sub-interpreter support: threads might have been switched
		   under our feet using PyThreadState_Swap(). Fix the GIL last
		   holder variable so that our heuristics work. */
		gil.lastHolder.Store(tstate)
	}

	drop_gil_impl(tstate, gil)

	// FORCE_SWITCHING
	/* We might be releasing the GIL for the last time in this thread.  In that
	   case there's a possible race with tstate->interp getting deleted after
	   gil->mutex is unlocked and before the following code runs, leading to a
	   crash.  We can use final_release to indicate the thread is done with the
	   GIL, and that's the only time we might delete the interpreter.  See
	   https://github.com/python/cpython/issues/104341. */
	// orochi: nor does the thread wait for the one that asked for the GIL
	// when the run has ended (runtime_end.go): that one ends instead of
	// taking it.
	if final_release == 0 &&
		_Py_eval_breaker_bit_is_set(tstate, _PY_GIL_DROP_REQUEST_BIT) && !run_has_ended(tstate) {
		MUTEX_LOCK(&gil.switchMutex)
		/* Not switched yet => wait */
		if gil.lastHolder.Load() == tstate {
			_Py_unset_eval_breaker_bit(tstate, _PY_GIL_DROP_REQUEST_BIT)
			/* NOTE: if COND_WAIT does not atomically start waiting when
			   releasing the mutex, another thread can run through, take
			   the GIL and drop it again, and reset the condition
			   before we even had a chance to wait for it. */
			COND_WAIT(&gil.switchCond, &gil.switchMutex)
		}
		MUTEX_UNLOCK(&gil.switchMutex)
	}
}

/*
Take the GIL.

	The function saves errno at entry and restores its value at exit.
	It may hang rather than return if the interpreter has been finalized.

	tstate must be non-NULL.
*/
func take_gil(tstate *ThreadState) {
	// orochi: errno is not saved (see the top of the file).

	/* We shouldn't be using a thread state that isn't viable any more. */
	// XXX It may be more correct to check tstate->_status.finalizing.
	// XXX assert(!tstate->_status.cleared);

	if _PyThreadState_MustExit(tstate) {
		/* bpo-39877: If Py_Finalize() has been called and tstate is not the
		   thread which called Py_Finalize(), this thread cannot continue.

		   This code path can be reached by a daemon thread after Py_Finalize()
		   completes.

		   This used to call a *thread_exit API, but that was not safe as it
		   lacks stack unwinding and local variable destruction important to
		   C++. gh-87135: The best that can be done is to hang the thread as
		   the public APIs calling this have no error reporting mechanism (!).
		*/
		_PyThreadState_HangThread(tstate)
	}

	interp := tstate.interp
	gil := interp.ceval.gil

	/* Check that _PyEval_InitThreads() was called to create the lock */
	if !gil_created(gil) {
		Py_FatalError("take_gil: the GIL is not created")
	}

	MUTEX_LOCK(&gil.mutex)

	drop_requested := 0
	var waited uint64 // orochi: see below
	waits := gil.locked.Load() != 0
	// orochi: a thread goes to the end of the line when its wait times out for the
	// first time, so that one that came meanwhile, as after a short sleep, does not
	// wait for the turn of a thread that computes. From then on it keeps its place,
	// however often it times out. With one processor the waits of all threads have
	// timed out when the thread that has the GIL is preempted, and the one that
	// came last runs first: if each went to the end of the line then, the one that
	// waits longest would stay the last.
	var place uint64
	placed := tstate.gilWaited != 0
	lets := !waits && gil_lets_line_go_first(tstate, gil)
	if lets {
		waits = true
	}
	if waits {
		tstate.wantsGIL.Store(true)
		gil.coming.Add(1)
		if gil.waiting++; gil.waiting == 1 {
			PyTime_MonotonicRaw(&gil.since)
		}
		place = gil.nextPlace()
		if gil.handOver != nil {
			gil.handOver.wants(tstate)
		}
	}
	for gil.locked.Load() != 0 || lets {
		saved_switchnum := gil.switchNumber

		interval := gil.interval.Load()
		if interval < 1 {
			interval = 1
		}
		if tstate.gilWaited != 0 { // orochi: it has let others run already (gil_handover.go)
			interval -= min(interval-1, tstate.gilWaited)
			tstate.gilWaited = 0
		}
		// orochi: a program can make the switch interval as long as it
		// likes. The thread of a Run that can be cancelled waits for a
		// longer one in parts, and no longer once its cancellation has
		// started (cancel.go). The thread that ends the interpreter waits
		// for one part only.
		timeout := interval
		if tstate.cancel != nil || tstate.insistsOnGIL {
			timeout = min(interval, cancelGILWait)
		}
		if lets { // it gives the other one the time to come, however short the interval
			lets = false
			timeout = max(timeout, DEFAULT_INTERVAL)
		}
		gil.cond.place = place
		if gil_goes_first(tstate) {
			gil.cond.place = placeFirst
		}
		timed_out := COND_TIMED_WAIT(&gil.cond, &gil.mutex, timeout)
		if timeout < interval && timed_out != 0 && gil.switchNumber == saved_switchnum {
			waited += timeout
			if waited < interval && !tstate.insistsOnGIL && tstate.cancel.stage.Load() == cancelNone {
				continue
			}
		}
		waited = 0
		if timed_out != 0 && !placed {
			placed = true
			place = gil.nextPlace()
		}

		/* If we timed out and no switch occurred in the meantime, it is time
		   to ask the GIL-holding thread to drop it. */
		if timed_out != 0 &&
			gil.locked.Load() != 0 &&
			gil.switchNumber == saved_switchnum {
			holder_tstate := gil.lastHolder.Load()
			if _PyThreadState_MustExit(tstate) {
				gil.coming.Add(-1)
				gil.waiting--
				MUTEX_UNLOCK(&gil.mutex)
				// gh-96387: If the loop requested a drop request in a previous
				// iteration, reset the request. Otherwise, drop_gil() can
				// block forever waiting for the thread which exited. Drop
				// requests made by other threads are also reset: these threads
				// may have to request again a drop request (iterate one more
				// time).
				if drop_requested != 0 {
					_Py_unset_eval_breaker_bit(holder_tstate, _PY_GIL_DROP_REQUEST_BIT)
				}
				// gh-87135: hang the thread as *thread_exit() is not a safe
				// API. It lacks stack unwind and local variable destruction.
				_PyThreadState_HangThread(tstate)
			}

			_Py_set_eval_breaker_bit(holder_tstate, _PY_GIL_DROP_REQUEST_BIT)
			drop_requested = 1
			gil_request_yield(tstate, holder_tstate) // orochi: see cancel.go
		}
	}

	if waits {
		tstate.wantsGIL.Store(false)
		gil.coming.Add(-1)
		gil.waiting--
		PyTime_MonotonicRaw(&gil.since)
	}

	// FORCE_SWITCHING
	/* This mutex must be taken before modifying gil->last_holder:
	   see drop_gil(). */
	MUTEX_LOCK(&gil.switchMutex)
	/* We now hold the GIL */
	gil.locked.Store(1)

	if tstate != gil.lastHolder.Load() {
		gil.lastHolder.Store(tstate)
		gil.switchNumber++
	}

	// FORCE_SWITCHING
	COND_SIGNAL(&gil.switchCond)
	MUTEX_UNLOCK(&gil.switchMutex)

	if _PyThreadState_MustExit(tstate) {
		/* bpo-36475: If Py_Finalize() has been called and tstate is not
		   the thread which called Py_Finalize(), gh-87135: hang the
		   thread.

		   This code path can be reached by a daemon thread which was waiting
		   in take_gil() while the main thread called
		   wait_for_thread_shutdown() from Py_Finalize(). */
		MUTEX_UNLOCK(&gil.mutex)
		/* tstate could be a dangling pointer, so don't pass it to
		   drop_gil(). */
		drop_gil(interp, nil, 1)
		_PyThreadState_HangThread(tstate)
	}

	tstate.holdsGil = true
	if gil.handOver != nil {
		gil.handOver.taken(tstate)
	}
	_Py_unset_eval_breaker_bit(tstate, _PY_GIL_DROP_REQUEST_BIT)
	gil_request_done(tstate)
	update_eval_breaker_for_thread(interp, tstate)

	MUTEX_UNLOCK(&gil.mutex)
}

// nextPlace gives the place at the end of the line for the GIL. gil.mutex is held.
func (gil *_gil_runtime_state) nextPlace() uint64 {
	gil.places = max(gil.places, placeFirst) + 1
	return gil.places
}

// gil_lets_line_go_first reports whether tstate, which finds the GIL free, lets the
// threads that wait for it go first. The one that has been told that the GIL is free
// has not run yet. With several processors it does within microseconds. With one, Go
// runs it once the running thread blocks, or after 10 ms or more, and by then this
// thread or the next run of the host has the GIL again: beside a host that makes one
// run after the other, a thread would get it only by chance. So if the line has not
// moved for a while, this one joins it. gil.mutex is held.
func gil_lets_line_go_first(tstate *ThreadState, gil *_gil_runtime_state) bool {
	if gil.waiting == 0 || gil_goes_first(tstate) {
		return false
	}
	var now PyTime_t
	PyTime_MonotonicRaw(&now)
	return gil.lineStands(now) && runtime.GOMAXPROCS(0) == 1
}

// lineStands reports whether none of the threads that wait for the GIL has got it for a
// switch interval at the time now, or for the default one where the program has made
// it shorter: a turn of the line takes some milliseconds, whatever the interval is, and
// a thread that gives the GIL up again and again, for each read of a file, would wait
// for one each time. gil.mutex is held.
func (gil *_gil_runtime_state) lineStands(now PyTime_t) bool {
	return uint64(now-gil.since)/1000 > max(gil.interval.Load(), DEFAULT_INTERVAL)
}

// gil_lets_others_run is for a thread that has dropped the GIL and is about to
// block in a system call: it lets the threads that are about to take the GIL run
// first, and reports whether there were any. Go starts a goroutine that this one
// has woken when this one blocks in Go. It does not see that a system call blocks
// until its monitor looks, which takes tens of microseconds: a thread that an event
// loop gives work, and whose answer ends the wait of the loop, would begin so much
// later. So would the works of coroutine functions of the host that this thread
// has started (hostasync.go).
func gil_lets_others_run(ts *ThreadState) bool {
	gil := ts.interp.ceval.gil
	if ts.hostWorkStarted {
		ts.hostWorkStarted = false
	} else if gil == nil || gil.coming.Load() == 0 && gil.locked.Load() == 0 {
		return false
	}
	runtime.Gosched()
	return true
}

// _PyEval_SetSwitchInterval sets the switch interval of the GIL of the
// interpreter of ts (sys.setswitchinterval()), in microseconds.
func _PyEval_SetSwitchInterval(ts *ThreadState, microseconds uint64) {
	interp := ts.interp
	gil := interp.ceval.gil
	gil.interval.Store(microseconds)
}

// _PyEval_GetSwitchInterval returns the switch interval of the GIL of the
// interpreter of ts (sys.getswitchinterval()), in microseconds.
func _PyEval_GetSwitchInterval(ts *ThreadState) uint64 {
	interp := ts.interp
	gil := interp.ceval.gil
	return gil.interval.Load()
}

// _PyEval_ThreadsInitialized reports whether the GIL of the main
// interpreter of the run of ts is created. orochi: CPython asks the main
// interpreter of its one runtime.
func _PyEval_ThreadsInitialized(ts *ThreadState) int {
	/* XXX This is only needed for an assert in PyGILState_Ensure(),
	 * which currently does not work with subinterpreters.
	 * Thus we only use the main interpreter. */
	interp := _PyInterpreterState_Main(ts.interp.runtime)
	if interp == nil {
		return 0
	}
	gil := interp.ceval.gil
	if gil_created(gil) {
		return 1
	}
	return 0
}

// Function removed in the Python 3.13 API but kept in the stable ABI.
func PyEval_ThreadsInitialized(ts *ThreadState) int {
	return _PyEval_ThreadsInitialized(ts)
}

func init_shared_gil(interp *Interpreter, gil *_gil_runtime_state) {
	interp.ceval.gil = gil
	interp.ceval.ownGil = 0
}

func init_own_gil(interp *Interpreter, gil *_gil_runtime_state) {
	create_gil(gil)
	interp.ceval.gil = gil
	interp.ceval.ownGil = 1
}

// _PyEval_InitGIL gives the interpreter of tstate its own GIL, which it
// creates, or the main interpreter's when own_gil is 0, and attaches
// tstate, which takes it.
func _PyEval_InitGIL(tstate *ThreadState, own_gil int) {
	// orochi: run_holds_gil reads the GILs of the run (runtime_end.go).
	with_head_lock(tstate.interp.runtime, func() {
		if own_gil == 0 {
			/* The interpreter will share the main interpreter's instead. */
			main_interp := _PyInterpreterState_Main(tstate.interp.runtime)
			gil := main_interp.ceval.gil
			init_shared_gil(tstate.interp, gil)
		} else {
			PyThread_init_thread()
			init_own_gil(tstate.interp, &tstate.interp._gil)
		}
	})

	// Lock the GIL and mark the current thread as attached.
	_PyThreadState_Attach(tstate)
}

// _PyEval_FiniGIL destroys the GIL of interp.
func _PyEval_FiniGIL(interp *Interpreter) {
	HEAD_LOCK(interp.runtime) // orochi: see _PyEval_InitGIL
	defer HEAD_UNLOCK(interp.runtime)
	gil := interp.ceval.gil
	if gil == nil {
		/* It was already finalized (or hasn't been initialized yet). */
		return
	} else if interp.ceval.ownGil == 0 {
		interp.ceval.gil = nil
		return
	}

	if !gil_created(gil) {
		/* First Py_InitializeFromConfig() call: the GIL doesn't exist
		   yet: do nothing. */
		return
	}

	destroy_gil(gil)
	interp.ceval.gil = nil
}

// Function removed in the Python 3.13 API but kept in the stable ABI.
// orochi: it takes the thread state, as there is no current one.
func PyEval_AcquireLock(tstate *ThreadState) {
	take_gil(tstate)
}

// Function removed in the Python 3.13 API but kept in the stable ABI.
// orochi: it takes the thread state, as there is no current one.
func PyEval_ReleaseLock(tstate *ThreadState) {
	/* This function must succeed when the current thread state is NULL.
	   We therefore avoid PyThreadState_Get() which dumps a fatal error
	   in debug mode. */
	drop_gil(tstate.interp, tstate, 0)
}

// _PyEval_AcquireLock takes the GIL for tstate.
func _PyEval_AcquireLock(tstate *ThreadState) {
	take_gil(tstate)
}

// _PyEval_ReleaseLock drops the GIL that tstate holds.
func _PyEval_ReleaseLock(interp *Interpreter, tstate *ThreadState, final_release int) {
	drop_gil(interp, tstate, final_release)
}

// PyEval_AcquireThread attaches tstate, taking the GIL.
func PyEval_AcquireThread(tstate *ThreadState) {
	_PyThreadState_Attach(tstate)
}

// PyEval_ReleaseThread detaches tstate, dropping the GIL.
func PyEval_ReleaseThread(tstate *ThreadState) {
	_PyThreadState_Detach(tstate)
}

// PyEval_SaveThread detaches tstate, the thread state of the caller,
// dropping the GIL so that other threads run Python code while the caller
// blocks, and returns it for PyEval_RestoreThread (C's
// Py_BEGIN_ALLOW_THREADS). orochi: it takes the thread state, as there is
// no current one.
func PyEval_SaveThread(tstate *ThreadState) *ThreadState {
	_PyThreadState_Detach(tstate)
	return tstate
}

// PyEval_RestoreThread attaches tstate again, taking the GIL (C's
// Py_END_ALLOW_THREADS).
func PyEval_RestoreThread(tstate *ThreadState) {
	_PyThreadState_Attach(tstate)
}

// _PyEval_SignalReceived asks the main thread of the main interpreter to
// handle the signals that arrived. orochi: the runtime is that of interp,
// an interpreter of the run (CPython's is _PyRuntime).
func _PyEval_SignalReceived(interp *Interpreter) {
	_Py_set_eval_breaker_bit(interp.runtime.mainTstate, _PY_SIGNALS_PENDING_BIT)
}

func signal_active_thread(interp *Interpreter, bit uint32) {
	gil := interp.ceval.gil

	// If a thread from the targeted interpreter is holding the GIL, signal
	// that thread. Otherwise, the next thread to run from the targeted
	// interpreter will have its bit set as part of taking the GIL.
	MUTEX_LOCK(&gil.mutex)
	if gil.locked.Load() != 0 {
		holder := gil.lastHolder.Load()
		if holder.interp == interp {
			_Py_set_eval_breaker_bit(holder, bit)
		}
	}
	MUTEX_UNLOCK(&gil.mutex)
}

/* Mechanism whereby asynchronously executing callbacks (e.g. UNIX
   signal handlers or Mac I/O completion routines) can schedule calls
   to a function to be called synchronously.
   The synchronous function is called with one void* argument.
   It should return 0 for success or -1 for failure -- failure should
   be accompanied by an exception.

   If registry succeeds, the registry function returns 0; if it fails
   (e.g. due to too many pending calls) it returns -1 (without setting
   an exception condition).

   Note that because registry may occur from within signal handlers,
   or other asynchronous events, calling malloc() is unsafe!

   Any thread can schedule pending calls, but only the main thread
   will execute them.
   There is no facility to schedule calls to a particular thread, but
   that should be easy to change, should that ever be required.  In
   that case, the static variables here should go into the python
   threadstate.
*/

/* Push one item onto the queue while holding the lock. */
func _push_pending_call(pending *_pending_calls, fn _Py_pending_call_func, arg any, flags int) int {
	if pending.npending.Load() == pending.max {
		return _Py_ADD_PENDING_FULL
	}

	i := pending.next

	pending.calls[i].fn = fn
	pending.calls[i].arg = arg
	pending.calls[i].flags = flags

	pending.npending.Add(1)

	pending.next = (i + 1) % PENDINGCALLSARRAYSIZE

	return _Py_ADD_PENDING_SUCCESS
}

func _next_pending_call(pending *_pending_calls, fn *_Py_pending_call_func, arg *any, flags *int) int {
	i := pending.first
	if pending.npending.Load() == 0 {
		/* Queue empty */
		return -1
	}
	*fn = pending.calls[i].fn
	*arg = pending.calls[i].arg
	*flags = pending.calls[i].flags
	return i
}

/* Pop one item off the queue while holding the lock. */
func _pop_pending_call(pending *_pending_calls, fn *_Py_pending_call_func, arg *any, flags *int) {
	i := _next_pending_call(pending, fn, arg, flags)
	if i >= 0 {
		pending.calls[i] = _pending_call{}
		pending.first = (i + 1) % PENDINGCALLSARRAYSIZE
		pending.npending.Add(-1)
	}
}

/* This implementation is thread-safe.  It allows
   scheduling to be made from any thread, and even from an executing
   callback.
*/

// _PyEval_AddPendingCall schedules fn(arg) to be called by a thread of
// interp (by its main thread if flags has _Py_PENDING_MAINTHREADONLY). It
// may be called from any goroutine.
func _PyEval_AddPendingCall(interp *Interpreter, fn _Py_pending_call_func, arg any, flags int) _Py_add_pending_call_result {
	pending := &interp.ceval.pending
	main_only := (flags & _Py_PENDING_MAINTHREADONLY) != 0
	if main_only {
		/* The main thread only exists in the main interpreter. */
		pending = &interp.runtime.ceval.pendingMainthread
	}

	var result int
	with_lock(&pending.mutex, func() { result = _push_pending_call(pending, fn, arg, flags) })

	if main_only {
		_Py_set_eval_breaker_bit(interp.runtime.mainTstate, _PY_CALLS_TO_DO_BIT)
	} else {
		signal_active_thread(interp, _PY_CALLS_TO_DO_BIT)
	}

	return result
}

// Py_AddPendingCall schedules fn(arg) to be called by the main thread of
// the main interpreter. orochi: of the run of interp, an interpreter of
// the run (CPython's runtime is the process's).
func Py_AddPendingCall(interp *Interpreter, fn _Py_pending_call_func, arg any) int {
	/* Legacy users of this API will continue to target the main thread
	   (of the main interpreter). */
	interp = _PyInterpreterState_Main(interp.runtime)
	r := _PyEval_AddPendingCall(interp, fn, arg, _Py_PENDING_MAINTHREADONLY)
	if r == _Py_ADD_PENDING_FULL {
		return -1
	} else {
		return 0
	}
}

func handle_signals(tstate *ThreadState) int {
	_Py_unset_eval_breaker_bit(tstate, _PY_SIGNALS_PENDING_BIT)
	if !_Py_ThreadCanHandleSignals(tstate, tstate.interp) {
		return 0
	}
	if _PyErr_CheckSignalsTstate(tstate) < 0 {
		/* On failure, re-schedule a call to handle_signals(). */
		_Py_set_eval_breaker_bit(tstate, _PY_SIGNALS_PENDING_BIT)
		return -1
	}
	return 0
}

// _make_pending_calls makes the calls of pending, at most its maxloop. It
// stores in *p_npending the number of calls left. orochi: it takes the
// thread state that makes the calls.
func _make_pending_calls(tstate *ThreadState, pending *_pending_calls, p_npending *int32) int {
	res := 0
	npending := int32(-1)

	maxloop := pending.maxloop
	if maxloop == 0 {
		maxloop = pending.max
	}

	/* perform a bounded number of calls, in case of recursion */
	for i := int32(0); i < maxloop; i++ {
		var fn _Py_pending_call_func
		var arg any
		flags := 0

		/* pop one item off the queue while holding the lock */
		with_lock(&pending.mutex, func() {
			_pop_pending_call(pending, &fn, &arg, &flags)
			npending = pending.npending.Load()
		})

		/* Check if there are any more pending calls. */
		if fn == nil {
			break
		}

		/* having released the lock, perform the callback */
		res = fn(tstate, arg)
		// orochi: _Py_PENDING_RAWFREE frees arg in CPython; Go's collector
		// frees it here.
		if res != 0 {
			res = -1
			goto finally
		}
	}

finally:
	*p_npending = npending
	return res
}

func signal_pending_calls(tstate *ThreadState, interp *Interpreter) {
	_Py_set_eval_breaker_bit(tstate, _PY_CALLS_TO_DO_BIT)
}

func unsignal_pending_calls(tstate *ThreadState, interp *Interpreter) {
	_Py_unset_eval_breaker_bit(tstate, _PY_CALLS_TO_DO_BIT)
}

func clear_pending_handling_thread(pending *_pending_calls) {
	// orochi: CPython writes it without the mutex with the GIL; here the
	// mutex is taken, as make_pending_calls reads it under the mutex.
	pending.mutex.Lock()
	pending.handlingThread = nil
	pending.mutex.Unlock()
}

func make_pending_calls(tstate *ThreadState) int {
	interp := tstate.interp
	pending := &interp.ceval.pending
	pending_main := &interp.runtime.ceval.pendingMainthread

	/* Only one thread (per interpreter) may run the pending calls
	   at once.  In the same way, we don't do recursive pending calls. */
	pending.mutex.Lock()
	if pending.handlingThread != nil {
		/* A pending call was added after another thread was already
		   handling the pending calls (and had already "unsignaled").
		   Once that thread is done, it may have taken care of all the
		   pending calls, or there might be some still waiting.
		   To avoid all threads constantly stopping on the eval breaker,
		   we clear the bit for this thread and make sure it is set
		   for the thread currently handling the pending call. */
		_Py_set_eval_breaker_bit(pending.handlingThread, _PY_CALLS_TO_DO_BIT)
		_Py_unset_eval_breaker_bit(tstate, _PY_CALLS_TO_DO_BIT)
		pending.mutex.Unlock()
		return 0
	}
	pending.handlingThread = tstate
	pending.mutex.Unlock()

	/* unsignal before starting to call callbacks, so that any callback
	   added in-between re-signals */
	unsignal_pending_calls(tstate, interp)

	var npending int32
	if _make_pending_calls(tstate, pending, &npending) != 0 {
		clear_pending_handling_thread(pending)
		/* There might not be more calls to make, but we play it safe. */
		signal_pending_calls(tstate, interp)
		return -1
	}
	if npending > 0 {
		/* We hit pending->maxloop. */
		signal_pending_calls(tstate, interp)
	}

	if _Py_IsMainThread(tstate) && _Py_IsMainInterpreter(interp) {
		if _make_pending_calls(tstate, pending_main, &npending) != 0 {
			clear_pending_handling_thread(pending)
			/* There might not be more calls to make, but we play it safe. */
			signal_pending_calls(tstate, interp)
			return -1
		}
		if npending > 0 {
			/* We hit pending_main->maxloop. */
			signal_pending_calls(tstate, interp)
		}
	}

	clear_pending_handling_thread(pending)
	return 0
}

// _Py_set_eval_breaker_bit_all sets bit in the eval breaker of every thread
// state of interp.
func _Py_set_eval_breaker_bit_all(interp *Interpreter, bit uint32) {
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for tstate := interp.threads.head; tstate != nil; tstate = tstate.next {
		_Py_set_eval_breaker_bit(tstate, bit)
	}
}

// _Py_unset_eval_breaker_bit_all clears bit in the eval breaker of every
// thread state of interp.
func _Py_unset_eval_breaker_bit_all(interp *Interpreter, bit uint32) {
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for tstate := interp.threads.head; tstate != nil; tstate = tstate.next {
		_Py_unset_eval_breaker_bit(tstate, bit)
	}
}

// _Py_FinishPendingCalls makes the pending calls until there are none left
// (at the finalization).
func _Py_FinishPendingCalls(tstate *ThreadState) {
	pending := &tstate.interp.ceval.pending
	var pending_main *_pending_calls
	if _Py_IsMainThread(tstate) && _Py_IsMainInterpreter(tstate.interp) {
		pending_main = &tstate.interp.runtime.ceval.pendingMainthread
	}
	/* make_pending_calls() may return early without making all pending
	   calls, so we keep trying until we're actually done. */
	var npending int32
	for {
		if make_pending_calls(tstate) < 0 {
			exc := PyErr_GetRaisedException(tstate)
			PyErr_BadInternalCall(tstate)
			_PyErr_ChainExceptions1(tstate, exc)
			_PyErr_Print(tstate)
		}

		npending = pending.npending.Load()
		if pending_main != nil {
			npending += pending_main.npending.Load()
		}
		if npending <= 0 {
			break
		}
	}
}

// _PyEval_MakePendingCalls handles the signals that arrived (in the main
// thread) and makes the pending calls. It returns -1 with an exception set
// if one failed.
func _PyEval_MakePendingCalls(tstate *ThreadState) int {
	var res int

	if _Py_IsMainThread(tstate) && _Py_IsMainInterpreter(tstate.interp) {
		/* Python signal handler doesn't really queue a callback:
		   it only signals that a signal was received,
		   see _PyEval_SignalReceived(). */
		res = handle_signals(tstate)
		if res != 0 {
			return res
		}
	}

	res = make_pending_calls(tstate)
	if res != 0 {
		return res
	}

	return 0
}

/*
Py_MakePendingCalls() is a simple wrapper for the sake

	of backward-compatibility.
*/
func Py_MakePendingCalls(tstate *ThreadState) int {
	// orochi: as PyErr_CheckSignals.
	if tstate.unwinds {
		greenlet_unwind(tstate)
		return -1
	}
	// orochi: the cancellation of the Run of tstate (cancel.go), which
	// interrupts its waits as a signal interrupts the waits of the main
	// thread.
	if tstate.cancel != nil && _PyThreadState_CheckCancel(tstate) != 0 {
		return -1
	}

	/* Only execute pending calls on the main thread. */
	if !_Py_IsMainThread(tstate) || !_Py_IsMainInterpreter(tstate.interp) {
		return 0
	}
	if res := _PyEval_MakePendingCalls(tstate); res != 0 {
		return res
	}
	// orochi: the finalizers and callbacks for which a wait on a lock was
	// woken (idlegc.go), as PyErr_CheckSignals runs them for other waits.
	if _Py_eval_breaker_bit_is_set(tstate, _PY_GC_SCHEDULED_BIT) {
		_Py_unset_eval_breaker_bit(tstate, _PY_GC_SCHEDULED_BIT)
		_Py_RunGC(tstate)
		if tstate.unwinds { // out of a finalizer
			greenlet_unwind(tstate)
			return -1
		}
		// The handler of a signal that came meanwhile runs before the wait
		// goes on.
		if signalHandlersPending(tstate) {
			return _PyEval_MakePendingCalls(tstate)
		}
	}
	return 0
}

// _PyEval_InitState initializes the evaluation state of interp: its GIL,
// not created yet, and the limits of its pending calls
// (_PyInterpreterState_INIT and _PyRuntimeState_INIT set the limits).
func _PyEval_InitState(interp *Interpreter) {
	_gil_initialize(&interp._gil)
	// orochi: the static initializers of CPython.
	interp.ceval.pending.max = MAXPENDINGCALLS
	interp.ceval.pending.maxloop = MAXPENDINGCALLSLOOP
}

// check_periodics_at_end is what the periodic check at the end of the CALL at
// pc of the current frame does when the eval breaker is set
// (check_periodics_at_end of Python/ceval_macros.h).
//
// orochi: it finds the instructions itself. An argument that only this rare
// call needs would be stored by the evaluation loop on every trip, or by
// callNativeRun before every call.
//
//go:noinline
func check_periodics_at_end(ts *ThreadState, pc int) int {
	// Do not handle pending interrupts if the previous instruction was LOAD_SPECIAL
	if pc > 0 && _PyFrame_GetCode(ts.currentFrame).code[pc-1].Op == bytecode.OpLoadSpecial {
		return 0
	}
	return _Py_HandlePending(ts)
}

// storeAfterPeriodics ends the CALL at pc of the current frame when the eval
// breaker is set: the periodic check, and then the store of the result res in
// regs[a], when the check has not failed. A signal handler can raise here, and
// it can read the variables of the frame: neither may find the result in a
// variable, where C's STORE_FAST has not put it yet.
//
//go:noinline
func storeAfterPeriodics(ts *ThreadState, pc int, regs []Value, a int32, res Value) int {
	n := ts.holdResult(res)
	err := check_periodics_at_end(ts, pc)
	ts.dropResults(n)
	if err == 0 {
		regs[a] = res
	}
	return err
}

// storeAfterNative is storeAfterPeriodics for the CALL that the current frame
// is at.
//
//go:noinline
func storeAfterNative(ts *ThreadState, regs []Value, a int32, res Value) int {
	return storeAfterPeriodics(ts, ts.currentFrame.instrPtr, regs, a, res)
}

// check_periodics_after_native is the periodic check at the end of the CALL that
// the current frame is at, whose result res nothing stores.
//
//go:noinline
func check_periodics_after_native(ts *ThreadState, res Value) int {
	n := ts.holdResult(res)
	err := check_periodics_at_end(ts, ts.currentFrame.instrPtr)
	ts.dropResults(n)
	return err
}

// holdResult keeps res, the result of an instruction that has not stored it yet,
// where the scan for the exports of a buffer sees it (memoryview_scan.thread):
// C has it on the stack of the frame. dropResults of what it returns ends that.
func (ts *ThreadState) holdResult(res Value) int {
	n := len(ts.heldResults)
	ts.heldResults = append(ts.heldResults, res)
	return n
}

// dropResults forgets the results that are held since holdResult returned n.
func (ts *ThreadState) dropResults(n int) {
	clear(ts.heldResults[n:])
	ts.heldResults = ts.heldResults[:n]
}

/* Do periodic things, like check for signals and async I/0.
* We need to do reasonably frequently, but not too frequently.
* All loops should include a check of the eval breaker.
* We also check on return from any builtin function.
*
* ## More Details ###
*
* The eval loop (this function) normally executes the instructions
* of a code object sequentially.  However, the runtime supports a
* number of out-of-band execution scenarios that may pause that
* sequential execution long enough to do that out-of-band work
* in the current thread using the current PyThreadState.
*
* The scenarios include:
*
*  - cyclic garbage collection
*  - GIL drop requests
*  - "async" exceptions
*  - "pending calls"  (some only in the main thread)
*  - signal handling (only in the main thread)
*
* When the need for one of the above is detected, the eval loop
* pauses long enough to handle the detected case.  Then, if doing
* so didn't trigger an exception, the eval loop resumes executing
* the sequential instructions.
*
* To make this work, the eval loop periodically checks if any
* of the above needs to happen.  The individual checks can be
* expensive if computed each time, so a while back we switched
* to using pre-computed, per-interpreter variables for the checks,
* and later consolidated that to a single "eval breaker" variable
* (now a PyInterpreterState field).
*
* For the longest time, the eval breaker check would happen
* frequently, every 5 or so times through the loop, regardless
* of what instruction ran last or what would run next.  Then, in
* early 2021 (gh-18334, commit 4958f5d), we switched to checking
* the eval breaker less frequently, by hard-coding the check to
* specific places in the eval loop (e.g. certain instructions).
* The intent then was to check after returning from calls
* and on the back edges of loops.
*
* In addition to being more efficient, that approach keeps
* the eval loop from running arbitrary code between instructions
* that don't handle that well.  (See gh-74174.)
*
* Currently, the eval breaker check happens on back edges in
* the control flow graph, which pretty much applies to all loops,
* and most calls.
* (See bytecodes.c for exact information.)
*
* One consequence of this approach is that it might not be obvious
* how to force any specific thread to pick up the eval breaker,
* or for any specific thread to not pick it up.  Mostly this
* involves judicious uses of locks and careful ordering of code,
* while avoiding code that might trigger the eval breaker
* until so desired.
 */
func _Py_HandlePending(tstate *ThreadState) int {
	frame := tstate.currentFrame
	tstate.checkedFrames = append(tstate.checkedFrames, frame)
	res := handle_pending(tstate)
	// It is the last one, but for greenlets that switched in the meantime.
	for i := len(tstate.checkedFrames) - 1; i >= 0; i-- {
		if tstate.checkedFrames[i] == frame {
			tstate.checkedFrames = slices.Delete(tstate.checkedFrames, i, i+1)
			break
		}
	}
	return res
}

func handle_pending(tstate *ThreadState) int {
	breaker := uint32(tstate.evalBreakerBits.Load())

	// orochi: no Python code runs (greenletobject.go).
	if (breaker & _PY_UNWIND_BIT) != 0 {
		return handle_unwinding(tstate)
	}

	/* Stop-the-world */
	if (breaker & _PY_EVAL_PLEASE_STOP_BIT) != 0 {
		_Py_unset_eval_breaker_bit(tstate, _PY_EVAL_PLEASE_STOP_BIT)
		_PyThreadState_Suspend(tstate)

		/* The attach blocks until the stop-the-world event is complete. */
		_PyThreadState_Attach(tstate)
	}

	/* Pending signals */
	if (breaker & _PY_SIGNALS_PENDING_BIT) != 0 {
		if handle_signals(tstate) != 0 {
			return -1
		}
	}

	/* Pending calls */
	if (breaker & _PY_CALLS_TO_DO_BIT) != 0 {
		if make_pending_calls(tstate) != 0 {
			return -1
		}
	}

	/* Frame sweep requested by the Go GC cycle watcher: this thread
	 * holds the GIL here, as the sweep requires. */
	if (breaker & _PY_FRAME_SWEEP_BIT) != 0 {
		_Py_unset_eval_breaker_bit(tstate, _PY_FRAME_SWEEP_BIT)
		python_sweep_thread_frames(tstate)
		tstate.interp.fin.passTables()
	}

	/* GC scheduled to run */
	if (breaker & _PY_GC_SCHEDULED_BIT) != 0 {
		_Py_unset_eval_breaker_bit(tstate, _PY_GC_SCHEDULED_BIT)
		_Py_RunGC(tstate)
	}

	// orochi: _PY_EVAL_JIT_INVALIDATE_COLD_BIT: no JIT (see the top of the
	// file).

	// orochi: the greenlet waited in what ran above, and is unwound now.
	if tstate.unwinds {
		return handle_unwinding(tstate)
	}

	/* GIL drop request */
	if (breaker & (_PY_GIL_DROP_REQUEST_BIT | _PY_GIL_YIELD_BIT)) != 0 {
		// orochi: it wants the GIL back, also before it comes to wait for it.
		tstate.wantsGIL.Store(true)
		/* Give another thread a chance */
		_PyThreadState_Detach(tstate)

		/* Other threads may run now */

		_PyThreadState_Attach(tstate)
		tstate.wantsGIL.Store(false)
	}

	/* Check for asynchronous exception. */
	if (breaker & _PY_ASYNC_EXCEPTION_BIT) != 0 {
		_Py_unset_eval_breaker_bit(tstate, _PY_ASYNC_EXCEPTION_BIT)
		exc := tstate.asyncExc.Swap(nil)
		if exc != nil {
			_PyErr_SetNoneValue(tstate, *exc)
			return -1
		}
	}

	// orochi: the memory limit of the process (memlimit.go), if the memory
	// is still over it.
	if (breaker&_PY_MEMORY_BIT) != 0 && !memory_waits(tstate) {
		if _PyMem_HandleBitAtSafePoint(tstate) != 0 {
			import_release(tstate)
			return -1
		}
		if tstate.unwinds { // as above
			return handle_unwinding(tstate)
		}
	}

	// orochi: _PY_STEPS_BIT, the step budget of the Run of tstate, which
	// stays set while it has one, is counted by the checks that are steps
	// (_Py_HandlePendingStep, steps.go).

	// orochi: the cancellation of the Run of tstate (cancel.go), whose bit
	// stays set while it lasts.
	if (breaker & _PY_CANCEL_BIT) != 0 {
		if cancel_checked(tstate) != 0 {
			import_release(tstate)
			return -1
		}
	}

	return 0
}

// handle_unwinding ends the current frame of a greenlet that is unwound.
func handle_unwinding(tstate *ThreadState) int {
	panic_goes_on(tstate) // runtime_unwind.go
	import_release(tstate)
	greenlet_unwind(tstate)
	return -1
}

// _PyErr_SetNoneValue is CPython's _PyErr_SetNone(tstate, exception) for an
// exception that is a Value: an asynchronous exception may be any object
// (PyThreadState_SetAsyncExc), and _PyErr_SetObject takes a type.
func _PyErr_SetNoneValue(tstate *ThreadState, exception Value) {
	if PyType_Check(exception) {
		_PyErr_SetObject(tstate, asType(exception), NULL)
		return
	}
	// orochi: _PyErr_SetObject's error for an exception that is not a
	// BaseException subclass.
	PyErr_Format(tstate, PyExc_SystemError,
		"_PyErr_SetObject: exception %R is not a BaseException subclass", exception)
}
