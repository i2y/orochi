// The cancellation of a Run: orochi's own, with no counterpart in CPython,
// whose embedders stop running code with signals or with
// PyThreadState_SetAsyncExc. The public package gives the context of each
// Run to PyThreadState_WatchContext (docs/go-api.md, "Cancellation and
// budgets").
//
// When the context is done, the thread of the Run raises KeyboardInterrupt,
// the exception of a request to stop from outside the program, as a signal
// handler raises it for SIGINT: at its next check of the eval breaker (a
// backward jump, a call, a return from a builtin), in the code that checks
// the signals while it runs long (PyErr_CheckSignals: the regular
// expressions), in the iterators that can run without end
// (_PyIter_CheckBounds), and in a blocking wait, which the cancellation
// wakes as a signal does (signalmodule_eintr.go). Go code that checks
// none of these, such as the arithmetic of big integers, runs to its end.
// The step budget of the Run (steps.go) starts the cancellation too, when
// it runs out: synchronously, at the check that took the last step, where
// the interrupt is raised at once.
//
// The interrupt cannot be swallowed:
//   - The handlers of the interrupt run: except clauses, finally blocks and
//     __exit__ methods, with the calls, loops and waits they make. While a
//     thread handles the interrupt, or an exception that was raised while
//     it handled it (one with the interrupt in its chain of __context__),
//     the interrupt is not raised again.
//   - A handler that ends without raising, so that the code after the try
//     statement would go on, raises the interrupt again where it ends
//     (POP_EXCEPT), and so does every later check of a thread that no
//     longer handles it.
//   - The handlers have a grace period (the grace of the Run). When it ends,
//     the interrupt is raised at every check and in every wait, handlers
//     included, and every handler that ends raises it again: the thread
//     unwinds its stack, running only the code of the handlers that makes
//     no call and no loop.
//
// The interrupt waits while the thread holds the import lock, within the
// grace: it is not raised, and the waits of the thread are not
// interrupted, until the thread releases the lock. Raised between
// _imp.acquire_lock() and the try statement whose finally block releases
// the lock, as in importlib's _get_module_lock, the interrupt would leave
// the lock held, and every later import of the interpreter would wait for
// it for good: the thread state of a later Run does not own the lock.
// (CPython has the window too, for the KeyboardInterrupt of SIGINT; but
// that comes only to the main thread, which takes the recursive lock
// again in its later imports.)
//
// The cancellation belongs to the thread of the Run: when the thread runs
// another interpreter (a thread state that _PyThreadState_Swap attaches in
// place of the Run's, or that new_interpreter makes, once the start-up of
// the new interpreter is done), the thread state it attaches takes the
// Run's context and its cancellation over (cancel_handover), and gives
// them back when the thread swaps back, or to the Run's thread state when
// it is deleted. Each thread state raises an
// interrupt of its own interpreter (ThreadState.cancelExc): an exception
// does not cross from one interpreter to another.
//
// A wait is interrupted when the cancellation moves on (the context ends,
// or the grace) while it waits, unless the thread handles the interrupt
// and the grace lasts. A wait that starts after the context ended, outside
// the handlers or after the grace, is interrupted at once unless the wait
// before it was (armed, which each raise of the interrupt sets too): the
// waits whose callers check the signals when they are interrupted raise
// the interrupt again, and so the next wait is interrupted at once too,
// while a caller that waits again when it is interrupted, as the internal
// locks do, waits again for good, and not in a loop that spins.

package vm

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// _PY_CANCEL_BIT asks the thread whose Run's context is done to raise the
// interrupt (orochi's bit, cancel.go). It stays set while the
// cancellation lasts.
const _PY_CANCEL_BIT = 1 << 8

// The stages of a cancellation.
const (
	cancelNone = iota // the context is not done, and the budget lasts
	cancelSoft        // the context is done or the budget ran out, and the grace lasts
	cancelHard        // the grace has ended
)

// ThreadCancel is the cancellation of the Run of a thread state by the
// Run's context or by its step budget.
type ThreadCancel struct {
	ctx   context.Context
	grace time.Duration
	// ts is the thread state that holds the cancellation: home, the
	// thread state of the Run, or one that its thread attached in its
	// place (cancel_handover). mu guards it.
	ts   *ThreadState
	home *ThreadState

	// mu orders start, harden and Release.
	mu       sync.Mutex
	released bool
	stop     func() bool
	timer    *time.Timer
	// err is the context's error, or that of the step budget, set before
	// stage leaves cancelNone.
	err error

	// stage is cancelNone, cancelSoft or cancelHard.
	stage atomic.Uint32
	// armed is set when the cancellation starts and when the thread raises
	// the interrupt: the next wait that the interrupt applies to is
	// interrupted at once (cancel_wait).
	armed atomic.Bool

	// raised says that the thread raised the interrupt (the
	// KeyboardInterrupt of each thread state, ThreadState.cancelExc). Only
	// the thread uses it.
	raised bool
	// budget says that the Run has a step budget (steps.go), whose counts
	// are in the fields of ts, which has the bit _PY_STEPS_BIT; it goes
	// with the cancellation (cancel_handover). Only the thread uses it.
	budget bool

	// hub wakes the waits of the thread (cancel_unix.go).
	hub cancelHub
}

// PyThreadState_WatchContext makes ctx the context of the Run of ts, which
// PyThreadState_Context returns. When ctx can be done, it makes the
// cancellation that ctx's end starts, whose handlers have grace to run. A
// step budget (steps.go) makes one too, for a context that is never done.
// The caller releases the cancellation (PyThreadState_Cancellation), on the
// thread, when the Run ends.
func PyThreadState_WatchContext(ts *ThreadState, ctx context.Context, grace time.Duration) {
	ts.ctx = ctx
	ts.cancelGrace = grace
	if ctx.Done() != nil {
		cancel_new(ts)
	}
}

// PyThreadState_UnwatchContext ends what PyThreadState_WatchContext began
// for ts, whose Run has ended and whose cancellation the caller released:
// ts forgets the context of the Run and its interrupt, so that it can run
// another Run with a context of its own. The main thread state of an
// interpreter, which runs the Executes of the public package's Executor one
// after another, is such a thread state.
func PyThreadState_UnwatchContext(ts *ThreadState) {
	ts.ctx = nil
	ts.cancelGrace = 0
	ts.cancelExc = NULL
}

// PyInterpreterState_WatchThreads makes ctx the context of the threads that
// Python code starts in interp from now on, with grace for their handlers
// (orochi's: the public package's Executor gives it the context of its
// session). Each such thread watches ctx from its start to its end, as the
// thread of a Run watches the Run's (PyThreadState_WatchContext): when ctx
// is done, the thread raises the interrupt at its next check and in its
// waits, which the cancellation wakes, its handlers run for the grace, and
// then it unwinds. A thread that is woken or wants the GIL after the
// finalization of interp ends there (_PyThreadState_MustExit), as a daemon
// thread does in CPython. A nil ctx is no context for the threads that
// start later. The caller holds the GIL of interp.
//
// The interpreters that Python code makes (concurrent.interpreters) take
// ctx over from the interpreter that makes them (new_interpreter), so that
// their threads stop with its.
func PyInterpreterState_WatchThreads(interp *Interpreter, ctx context.Context, grace time.Duration) {
	interp.threadsCtx = ctx
	interp.threadsGrace = grace
}

// PyThreadState_Cancellation returns the cancellation of the Run of ts, or
// nil when it has none: its context is never done and it had no step
// budget.
func PyThreadState_Cancellation(ts *ThreadState) *ThreadCancel {
	return ts.cancel
}

// cancel_new makes the cancellation of the Run of ts, which the end of its
// context starts when the context can be done.
//
// ts holds the cancellation; its home is the Run's thread state, which is
// another one when ts is a thread state that the thread of the Run attached
// in its place (a step budget that a host function called in a
// subinterpreter sets, Thread.SetMaxSteps).
func cancel_new(ts *ThreadState) *ThreadCancel {
	home := ts
	if ts.runHome != nil {
		home = ts.runHome
	}
	c := &ThreadCancel{ctx: ts.ctx, grace: ts.cancelGrace, ts: ts, home: home}
	c.hub.init(ts)
	ts.cancel = c
	if ts.ctx.Done() != nil {
		c.mu.Lock()
		c.stop = context.AfterFunc(ts.ctx, c.fire)
		c.mu.Unlock()
	}
	return c
}

// PyThreadState_Context returns the context of the Run of ts, or
// context.Background() for a thread state of no Run.
func PyThreadState_Context(ts *ThreadState) context.Context {
	if ts == nil || ts.ctx == nil {
		return context.Background()
	}
	return ts.ctx
}

// fire starts the cancellation: the context is done.
func (c *ThreadCancel) fire() {
	c.start(c.ctx.Err())
}

// start starts the cancellation, whose error is err, unless it has started
// already: the end of the context, or the end of the step budget
// (steps.go), whichever comes first.
func (c *ThreadCancel) start(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.released || c.stage.Load() != cancelNone {
		return
	}
	c.err = err
	c.armed.Store(true)
	c.stage.Store(cancelSoft)
	c.timer = time.AfterFunc(c.grace, c.harden)
	_Py_set_eval_breaker_bit(c.ts, _PY_CANCEL_BIT)
	c.hub.wake()
}

// harden ends the grace.
func (c *ThreadCancel) harden() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.released {
		return
	}
	c.armed.Store(true)
	c.stage.Store(cancelHard)
	c.hub.wake()
}

// Release ends the cancellation of the Run, on its thread, when the Run's
// function has returned.
func (c *ThreadCancel) Release() {
	c.mu.Lock()
	c.released = true
	stop, timer, ts := c.stop, c.timer, c.ts
	c.mu.Unlock()
	if stop != nil {
		stop()
	}
	if timer != nil {
		timer.Stop()
	}
	_Py_unset_eval_breaker_bit(ts, _PY_CANCEL_BIT)
	if ts.cancel == c {
		ts.cancel = nil
	}
	c.hub.close()
}

// cancel_abandon ends the cancellation of the thread of ts, which ends for
// good without the GIL (_PyThreadState_HangThread) and so never releases
// it: the cancellation stops watching its context and closes its interrupt
// fd. It leaves ts alone, which the finalization of its interpreter
// deletes meanwhile.
func cancel_abandon(ts *ThreadState) {
	c := ts.cancel
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.released || c.ts != ts {
		c.mu.Unlock()
		return
	}
	c.released = true
	stop, timer := c.stop, c.timer
	c.mu.Unlock()
	if stop != nil {
		stop()
	}
	if timer != nil {
		timer.Stop()
	}
	c.hub.close()
}

// Interrupted returns the context's error when the thread raised the
// interrupt, else nil.
func (c *ThreadCancel) Interrupted() error {
	if !c.raised {
		return nil
	}
	return c.err
}

// _PyThreadState_CheckCancel raises the interrupt in ts, and returns -1,
// when the cancellation of its Run applies (see the top of the file): the
// eval breaker's handler (_Py_HandlePending), PyErr_CheckSignals and
// Py_MakePendingCalls call it.
func _PyThreadState_CheckCancel(ts *ThreadState) int {
	c := ts.cancel
	if c == nil {
		return 0
	}
	switch c.stage.Load() {
	case cancelNone:
		return 0
	case cancelSoft:
		if cancel_handling(ts, c) || cancel_holds_import_lock(ts) {
			return 0
		}
	}
	return cancel_raise(ts, c)
}

// _PyIter_CheckBounds raises what orochi's bounds ask of ts, as its next
// check of the eval breaker would: MemoryError past the memory limit
// (memlimit.go) or the interrupt of the cancellation of its Run, and
// returns -1; or it returns 0. It counts n steps of the budget of the Run
// (steps.go), for a check once in n items. The iterators whose __next__ is
// Go code and that can run without end, or for very long, call it
// (itertools' count, repeat, cycle, product, combinations,
// combinations_with_replacement and permutations, the callable iterator,
// and the iterators of range), so that a loop of Go code over them, such
// as sum(itertools.count()) or collections.deque(itertools.count()), stops
// as a Python loop does. CPython checks nothing there, and a SIGINT does
// not stop such a loop: the signals are left so.
func _PyIter_CheckBounds(ts *ThreadState, n int64) int {
	if uint32(ts.evalBreakerBits.Load())&(_PY_CANCEL_BIT|_PY_MEMORY_BIT|_PY_STEPS_BIT) == 0 {
		return 0
	}
	return _PyIter_HandleBounds(ts, n)
}

// _PyIter_HandleBounds is _PyIter_CheckBounds when a bit is set.
func _PyIter_HandleBounds(ts *ThreadState, n int64) int {
	if _PyMem_HandleBit(ts) != 0 {
		return -1
	}
	if _PyThreadState_HandleSteps(ts, n) != 0 {
		return -1
	}
	return _PyThreadState_CheckCancel(ts)
}

// _PyThreadState_CancelSwallowed is called by POP_EXCEPT when a handler of
// handled ends without raising, while ts has a cancellation: it raises the
// interrupt again, and returns -1, when the handler swallowed it (handled
// is the interrupt or was raised while it was handled, and ts no longer
// handles it), or when the grace has ended.
func _PyThreadState_CancelSwallowed(ts *ThreadState, handled Value) int {
	c := ts.cancel
	switch c.stage.Load() {
	case cancelNone:
		return 0
	case cancelSoft:
		if ts.cancelExc.IsNULL() || !cancel_caused(handled, ts.cancelExc) || cancel_handling(ts, c) ||
			cancel_holds_import_lock(ts) {
			return 0
		}
	}
	return cancel_raise(ts, c)
}

// cancel_raise raises the interrupt in ts, a KeyboardInterrupt made when
// ts first raises it.
func cancel_raise(ts *ThreadState, c *ThreadCancel) int {
	c.armed.Store(true)
	if ts.cancelExc.IsNULL() {
		exc := PyObject_CallNoArgs(ts, typeValue(PyExc_KeyboardInterrupt))
		if exc.IsNULL() {
			return -1
		}
		ts.cancelExc = exc
	}
	c.raised = true
	_PyErr_SetObject(ts, Py_TYPE(ts.cancelExc), ts.cancelExc)
	return -1
}

// cancel_handling reports whether ts handles the interrupt of c: whether an
// exception of its exc_info stack is the interrupt or was raised while it
// was handled.
func cancel_handling(ts *ThreadState, c *ThreadCancel) bool {
	if ts.cancelExc.IsNULL() {
		return false
	}
	for item := ts.excInfo; item != nil; item = item.previous {
		if cancel_caused(item.excValue, ts.cancelExc) {
			return true
		}
	}
	return false
}

// cancel_holds_import_lock reports whether ts holds the import lock of its
// interpreter, while which the interrupt waits (see the top of the file).
func cancel_holds_import_lock(ts *ThreadState) bool {
	return ts.interp != nil && _PyRecursiveMutex_IsLockedByCurrentThread(ts, &ts.interp.importLock)
}

// cancel_handover gives the context of the Run of from, with the grace of
// its handlers, and its cancellation and step budget to to, a thread state
// that the thread of from attaches in its place (see the top of the
// file). The context goes to to in any case; the cancellation and the
// budget unless to has a cancellation of its own.
func cancel_handover(from, to *ThreadState) {
	if from.ctx != nil {
		to.ctx = from.ctx
		to.cancelGrace = from.cancelGrace
		home := from.runHome
		if home == nil {
			home = from
		}
		if to == home {
			to.runHome = nil
		} else {
			to.runHome = home
		}
	}
	c := from.cancel
	if c == nil || to.cancel != nil {
		return
	}
	c.mu.Lock()
	from.cancel = nil
	to.cancel = c
	c.ts = to
	if !c.released && c.stage.Load() != cancelNone {
		_Py_unset_eval_breaker_bit(from, _PY_CANCEL_BIT)
		_Py_set_eval_breaker_bit(to, _PY_CANCEL_BIT)
	}
	c.mu.Unlock()
	// The steps that the thread takes in the interpreter of to are the
	// Run's (steps.go).
	steps_handover(from, to, c.budget)
}

// cancel_return gives the cancellation that tstate holds for the thread
// of a Run back to the Run's thread state, when tstate is deleted
// (tstate_delete_common).
func cancel_return(tstate *ThreadState) {
	if c := tstate.cancel; c != nil && c.home != tstate {
		cancel_handover(tstate, c.home)
	}
}

// cancelContextDepth bounds the walk of a chain of __context__, which
// Python code can make long or circular.
const cancelContextDepth = 100

// cancel_caused reports whether v is exc or has exc in its chain of
// __context__.
func cancel_caused(v, exc Value) bool {
	for i := 0; i < cancelContextDepth; i++ {
		if v.IsNULL() || Is(v, Py_None) {
			return false
		}
		if Is(v, exc) {
			return true
		}
		if !PyExceptionInstance_Check(v) {
			return false
		}
		v = PyException_GetContext(v)
	}
	return false
}

// cancel_wait returns the cancellation of the wait of ts that starts now,
// for eintr_start: the cancellation, its stage, and whether the wait is
// interrupted at once.
func cancel_wait(ts *ThreadState) (c *ThreadCancel, stage uint32, pre bool) {
	if ts == nil || ts.cancel == nil {
		return nil, 0, false
	}
	c = ts.cancel
	stage = c.stage.Load()
	switch stage {
	case cancelSoft:
		if cancel_handling(ts, c) || cancel_holds_import_lock(ts) {
			// A wait of a handler of the interrupt, or of a thread that
			// holds the import lock, within the grace: the end of the
			// grace interrupts it.
			return c, stage, false
		}
		fallthrough
	case cancelHard:
		// The wait takes the token, and leaves it to the next wait when it
		// finds none.
		for {
			armed := c.armed.Load()
			if c.armed.CompareAndSwap(armed, !armed) {
				pre = armed
				break
			}
		}
	}
	return c, stage, pre
}

// cancel_moved reports whether the cancellation c, which was at stage
// when a wait started, moved on since.
func cancel_moved(c *ThreadCancel, stage uint32) bool {
	return c.stage.Load() != stage
}
