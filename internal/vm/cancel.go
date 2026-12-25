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
// expressions), in the iterators that can run without end and the
// conversion of a value for another interpreter (_PyIter_CheckBounds), at
// each container that a comparison, repr(), hash() and the like visit in
// another one (_Py_CheckVisit), and in a blocking wait, which the
// cancellation wakes as a signal does (signalmodule_eintr.go). Go code that
// checks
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
//     no call and no loop. The locks that importlib has for the modules are
//     released without it (import_release).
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
// Nor is it raised at the checks of the eval breaker in the code of asyncio,
// or at the end of a handler there, within the grace, except where the event
// loop begins a turn or waits for events: asyncio could not run the handlers
// of its tasks after it (asyncio_interrupt.go).
//
// The epilogue of a Run is what the Run does itself once its function has
// returned: it formats the tracebacks of the error, which runs Python code
// (the traceback module, the str() of the exceptions, what the program put
// in their place), and clears the thread state, which can call callbacks
// of weak references. The epilogue goes on under the context and the budget
// of the Run (PyThreadState_StartEpilogue), with a fixed allowance of time
// and steps after their end, and no handlers: when the allowance is over,
// the interrupt is raised at every check and in every wait, as after the
// grace. The text of an exception whose formatting is interrupted comes
// from PyErr_FormatExceptionNoCode (traceback_nocode.go), which runs no
// Python code.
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
// the handlers or after the grace, is interrupted at once: its caller
// checks the signals, which raises the interrupt. A caller that waits again
// when it is interrupted, as the internal locks do, checks nothing: of the
// waits for a lock, only every other one is interrupted at once (armed,
// which each raise of the interrupt sets too), so that such a caller waits
// again for good, and not in a loop that spins. The locks
// that Python code can hold for ever are not waited for so: the import
// lock, the warnings lock, those of the buffered files and the one that a
// condition's wait takes back (_PY_LOCK_CANCEL, lock.go). Nor does a thread
// whose cancellation started wait for the GIL for longer than
// cancelGILWait before it asks for it, whatever sys.setswitchinterval says
// (take_gil). Another thread of the program may keep the GIL in a builtin that
// does not come back to Python code, as in sum(itertools.count()): it gives
// the GIL up to such a thread at the places where the interrupt would stop the
// builtin (_PyThreadState_HandleGILRequest), and goes on when it has the GIL
// again.
//
// A call that no event can wake, a statement of SQLite that runs for long
// or the open of a FIFO that has no other end, says how the cancellation
// ends it (cancel_block). One that nothing ends, a write larger than the room
// of a pipe or the lookup of a host name, runs on a goroutine of its own,
// and the cancellation gives it up (cancel_call_unix.go). A computation that
// takes as long as its arguments say, a key derivation, asks in between
// (kdfStop).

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

// _PY_GIL_YIELD_BIT asks the thread that holds the GIL to give it up once, in
// a builtin that runs for long too (orochi's bit,
// _PyThreadState_HandleGILRequest). A thread that takes the GIL has it unset.
const _PY_GIL_YIELD_BIT = 1 << 12

// The stages of a cancellation.
const (
	cancelNone = iota // the context is not done, and the budget lasts
	cancelSoft        // the context is done or the budget ran out, and the grace lasts
	cancelHard        // the grace has ended
)

// cancelGILWait is the longest wait for the GIL, in microseconds, of a
// thread whose Run can be cancelled before it looks at its cancellation
// (take_gil).
const cancelGILWait = 50000

// cancelHostVisits is the number of items of containers that the host can
// visit after the cancellation has started (cancel_visit): some tens of
// milliseconds. In a text, visitedChars characters count as an item, once the
// text has visitedText of them (_PyUnicodeWriter_PrepareInternal).
const (
	cancelHostVisits = 1 << 20
	visitedChars     = 64
	visitedText      = 4096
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
	// the interrupt: the next wait for a lock that the interrupt applies to
	// is interrupted at once (eintr_start_lock).
	armed atomic.Bool

	// epilogue says that the cancellation is that of the epilogue of the
	// Run: it starts in cancelHard, when the time allowance has passed or
	// the steps allowanceSteps have been taken after the end of the context
	// or of the budget. allowanceSteps is 0 once they are given (allowSteps).
	epilogue       bool
	allowance      time.Duration
	allowanceSteps int64
	// expiring says that the time of the allowance runs.
	expiring atomic.Bool

	// raised says that the thread raised the interrupt (the
	// KeyboardInterrupt of each thread state, ThreadState.cancelExc). Only
	// the thread uses it.
	raised bool
	// leftOut says that code did not run for the interrupt: a finalizer or a
	// callback (dropInterrupted), or what the finalization still had to wait
	// for or to call. Only the thread uses it.
	leftOut bool
	// quiet drops the reports of the interrupt (PyThreadState_QuietInterrupt).
	quiet bool
	// hostVisits counts the visits of cancel_visit outside Python code. Only
	// the thread uses it.
	hostVisits int
	// budget says that the Run has a step budget (steps.go), whose counts
	// are in the fields of ts, which has the bit _PY_STEPS_BIT; it goes
	// with the cancellation (cancel_handover). Only the thread uses it.
	budget bool
	// callsEnd says that the calls end that compute without the GIL
	// (cancel_end_calls).
	callsEnd atomic.Bool

	// hub wakes the waits of the thread (cancel_unix.go).
	hub cancelHub

	// blocked is the innermost call of the thread that the cancellation
	// ends in its own way (cancel_block), and blocksNone says that there is
	// none any more (unblockNone); blockMu guards them.
	blockMu    sync.Mutex
	blocked    *cancelBlocked
	blocksNone bool
}

// cancelBlocked is a call that cancel_block began.
type cancelBlocked struct {
	c      *ThreadCancel
	by     cancelUnblocker
	outer  *cancelBlocked
	kicked bool // the cancellation interrupts the call
}

// cancelUnblocker ends a call that is under way on another thread, or makes
// it end soon. It is called again and again until the call has returned,
// since it may come before the call has begun to wait.
type cancelUnblocker interface{ unblock() }

// cancelUnblockInterval is the time between two calls of unblock.
const cancelUnblockInterval = 5 * time.Millisecond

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

// PyThreadState_QuietInterrupt makes the interrupt of ts leave no report where
// nothing can raise it, in the start and in the finalization of an interpreter:
// neither sys.unraisablehook nor sys.excepthook gets it, and nothing is written.
// The host has asked for the interrupt, and returns an error that tells of it.
// The caller has called PyThreadState_WatchContext.
func PyThreadState_QuietInterrupt(ts *ThreadState) {
	if c := ts.cancel; c != nil {
		c.quiet = true
	}
}

// cancel_drops_report reports whether exc is an interrupt without a report.
// Another exception, also one that the interrupt led to, has its report.
func cancel_drops_report(ts *ThreadState, exc Value) bool {
	return ts.cancel != nil && ts.cancel.quiet && !exc.IsNULL() && Is(exc, ts.cancelExc)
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
	ts.cancelShared.Store(c)
	if run_has_ended(ts) {
		c.end()
	}
	c.watch()
	return c
}

// cancel_at_end gives ts, the thread state of a thread that Python code is about
// to start and that has no cancellation, one for its waits only: nothing starts
// it but the end of the thread's interpreter (cancel_end_waits). The threads of
// an interpreter share one interrupt fd.
//
// CPython leaves a daemon thread that waits for ever to the end of the process,
// and Close does so with a thread that is no daemon when nothing waits for it. In
// a program that goes on after it closed the interpreter, the goroutine would
// keep all of the interpreter.
func cancel_at_end(ts *ThreadState) {
	c := &ThreadCancel{ts: ts, home: ts}
	c.hub.init(ts)
	c.hub.share(ts.interp)
	ts.ending.Store(c)
}

// cancel_end_waits wakes the waits of the threads of the thread states list for
// good, as c.end does in a run that has ended. The finalization of interp has
// marked them (_PyThreadState_SetShuttingDown): each thread ends when it wants
// the GIL back, and runs no Python code. It is the last step of the
// finalization, so that the deferred calls of the threads, which can release the
// lock of a buffered file, find nothing that still uses it. A thread in a
// system call that nothing interrupts, in a wait for a child process
// (without_end) or in a function of the host ends when that returns.
func cancel_end_waits(interp *Interpreter, list *ThreadState) {
	for ts := list; ts != nil; ts = ts.next {
		cancel_end_wait(ts)
	}
	interp.endingPipe.finish()
}

// cancelCallsWait is how long the finalization of an interpreter lets the calls go
// on that cancel_end_calls ends.
const cancelCallsWait = 100 * time.Millisecond

// cancel_end_calls ends the calls in which the threads of the thread states list
// compute without the GIL for as long as the program likes, once the finalization of
// their interpreter, which begins, has taken cancelCallsWait: the statements of SQLite
// (cancel_block) and the derivations of keys (kdfStop). With one processor the
// finalization takes turns with such a call, and it gives the processor away often:
// Go's collector does so after each span of memory that it sweeps. A thread whose call
// has ended ends when it wants the GIL back. The finalization calls over when it has
// come to its end.
func cancel_end_calls(list *ThreadState) (over func()) {
	var cancels []*ThreadCancel
	for ts := list; ts != nil; ts = ts.next {
		if c := ts.cancelShared.Load(); c != nil {
			cancels = append(cancels, c)
		}
		if c := ts.ending.Load(); c != nil {
			cancels = append(cancels, c)
		}
	}
	if len(cancels) == 0 {
		return func() {}
	}
	timer := time.AfterFunc(cancelCallsWait, func() {
		for _, c := range cancels {
			c.guard(func() {
				c.callsEnd.Store(true)
				c.kick()
			})
		}
	})
	return func() { timer.Stop() }
}

// cancel_end_wait is cancel_end_waits for the thread of ts, but for the waits
// that watch the interrupt fd of all.
func cancel_end_wait(ts *ThreadState) {
	if c := ts.cancelShared.Load(); c != nil {
		c.end()
	}
	if c := ts.ending.Load(); c != nil {
		c.end()
	}
}

// watch makes the end of the context start the cancellation.
func (c *ThreadCancel) watch() {
	if c.ctx.Done() == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stop = context.AfterFunc(c.ctx, func() { c.guard(c.fire) })
}

// guard calls f, which a timer or the end of the context has started: a mistake
// in it ends the run (run_guard).
func (c *ThreadCancel) guard(f func()) { run_guard(c.home.interp.runtime, f) }

// PyThreadState_StartEpilogue ends the cancellation of the function of the
// Run of ts, which has returned, and makes that of the epilogue (see the
// top of the file). The epilogue goes on under the Run's context and step
// budget, and once the first of them has ended, or if it had ended before,
// for allowance and for steps steps at most. It does nothing for a Run
// without a cancellation, which has no bounds, and in the epilogue. The
// caller has read what it needs of the function's cancellation
// (Interrupted), and releases the new one (PyThreadState_Cancellation).
//
// The interrupt of the function, an exception that the caller may have to
// format, stays as it is: the epilogue raises one of its own.
func PyThreadState_StartEpilogue(ts *ThreadState, allowance time.Duration, steps int64) {
	old := ts.cancel
	if old == nil || old.epilogue {
		return
	}
	started := old.stage.Load() != cancelNone
	old.Release()
	ts.cancelExc = NULL
	c := &ThreadCancel{ctx: ts.ctx, ts: ts, home: old.home, budget: old.budget,
		epilogue: true, allowance: allowance, allowanceSteps: steps}
	c.hub.init(ts)
	ts.cancel = c
	ts.cancelShared.Store(c)
	if run_has_ended(ts) {
		c.end()
		return
	}
	if !started {
		c.watch()
		return
	}
	c.expire(old.err)
	if !c.budget {
		if ts.stepsErr == nil {
			ts.stepsErr = errStepsExhausted
		}
		c.budget = true
		_Py_set_eval_breaker_bit(ts, _PY_STEPS_BIT)
	}
	c.allowSteps(ts)
}

// allowSteps gives ts, which holds the cancellation c of an epilogue, the
// steps of the allowance from now on. It returns false when it has done so
// already. Only the thread of ts calls it.
func (c *ThreadCancel) allowSteps(ts *ThreadState) bool {
	n := c.allowanceSteps
	if n == 0 {
		return false
	}
	c.allowanceSteps = 0
	ts.stepsLimit = steps_limit(ts.steps, n)
	ts.stepsOtherLimit = steps_limit(ts.stepsOther, n)
	return true
}

// PyThreadState_CancelPending reports whether the next check of ts raises
// the interrupt of the cancellation of its Run, so that no Python code can
// run on it.
func PyThreadState_CancelPending(ts *ThreadState) bool {
	c := ts.cancel
	if c == nil {
		return false
	}
	switch c.stage.Load() {
	case cancelNone:
		return false
	case cancelSoft:
		return !cancel_handling(ts, c) && !cancel_holds_import_lock(ts)
	}
	return true
}

// PyThreadState_Context returns the context of the Run of ts, or
// context.Background() for a thread state of no Run.
func PyThreadState_Context(ts *ThreadState) context.Context {
	if ts == nil || ts.ctx == nil {
		return context.Background()
	}
	return ts.ctx
}

// fire starts the cancellation, or in the epilogue its allowance: the
// context is done.
func (c *ThreadCancel) fire() {
	if c.epilogue {
		c.expire(c.ctx.Err())
		return
	}
	c.start(c.ctx.Err())
}

// expire makes the cancellation of the epilogue start, with the error err,
// when the time of the allowance, which begins now unless it has begun
// already, has passed.
func (c *ThreadCancel) expire(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.released || c.timer != nil {
		return
	}
	c.expiring.Store(true)
	c.timer = time.AfterFunc(c.allowance, func() { c.guard(func() { c.start(err) }) })
}

// start starts the cancellation, whose error is err, unless it has started
// already: the end of the context, or the end of the step budget
// (steps.go), whichever comes first. The epilogue has no handlers, so its
// cancellation starts in the last stage.
func (c *ThreadCancel) start(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.released || c.stage.Load() != cancelNone {
		return
	}
	c.err = err
	c.armed.Store(true)
	if c.epilogue {
		c.stage.Store(cancelHard)
	} else {
		c.stage.Store(cancelSoft)
		c.timer = time.AfterFunc(c.grace, func() { c.guard(c.harden) })
	}
	_Py_set_eval_breaker_bit(c.ts, _PY_CANCEL_BIT)
	c.ts.visitsLook.Store(true)
	c.hub.wake()
	c.kick()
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
	c.ts.visitsLook.Store(true)
	c.hub.wake()
	c.kick()
}

// Release ends the cancellation of the Run, on its thread, when the Run
// ends, or its function (PyThreadState_StartEpilogue).
func (c *ThreadCancel) Release() {
	ts, _ := c.release()
	c.unblockNone()
	_Py_unset_eval_breaker_bit(ts, _PY_CANCEL_BIT)
	ts.visitsLook.Store(false)
	if ts.cancel == c {
		ts.cancel = nil
		ts.cancelShared.Store(nil)
	}
	c.hub.close()
}

// release ends what starts the cancellation, and returns the thread state that has
// it, and whether this is the first call.
func (c *ThreadCancel) release() (ts *ThreadState, first bool) {
	var stop func() bool
	var timer *time.Timer
	with_lock(&c.mu, func() {
		first = !c.released
		c.released = true
		stop, timer, ts = c.stop, c.timer, c.ts
	})
	if stop != nil {
		stop()
	}
	if timer != nil {
		timer.Stop()
	}
	return ts, first
}

// end wakes the waits of the thread for good, as a memory fault has ended
// its run (runtime_end.go), which any thread notices: the thread ends when
// it then wants the GIL.
func (c *ThreadCancel) end() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.released {
		return
	}
	if c.err == nil {
		c.err = context.Canceled
	}
	c.armed.Store(true)
	c.stage.Store(cancelHard)
	_Py_set_eval_breaker_bit(c.ts, _PY_CANCEL_BIT)
	c.hub.wake()
	c.kick()
}

// cancel_abandon ends the cancellation of the thread of ts, which ends for
// good without the GIL (_PyThreadState_HangThread) and so never releases
// it: the cancellation stops watching its context and closes its interrupt
// fd. It leaves ts alone, which the finalization of its interpreter
// deletes meanwhile.
func cancel_abandon(ts *ThreadState) {
	if c := ts.cancel; c != nil && c.ts == ts {
		c.abandon()
	}
	if c := ts.ending.Load(); c != nil {
		c.abandon()
	}
}

func (c *ThreadCancel) abandon() {
	if _, first := c.release(); !first {
		return
	}
	c.unblockNone()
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

// CutShort is Interrupted for a finalization: it also tells that code did not
// run for the interrupt.
func (c *ThreadCancel) CutShort() error {
	if !c.raised && !c.leftOut {
		return nil
	}
	return c.err
}

// cancel_leave_out reports whether the interrupt is due in ts, so that Python
// code that would begin now does not run at all, and notes that it did not.
func cancel_leave_out(ts *ThreadState) bool {
	if !PyThreadState_CancelPending(ts) {
		return false
	}
	ts.cancel.leftOut = true
	return true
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

// PyThreadState_CheckContext raises the interrupt in ts, and returns -1, when
// the context of its Run is done and the interrupt applies. A function of the
// host that waited for the end of the context too returns at the same moment,
// mostly before the goroutine of fire has started the cancellation.
func PyThreadState_CheckContext(ts *ThreadState) int {
	c := ts.cancel
	if c == nil || c.ctx == nil || c.ctx.Err() == nil {
		return 0
	}
	if c.stage.Load() == cancelNone {
		c.fire()
	}
	return _PyThreadState_CheckCancel(ts)
}

// PyThreadState_InsistOnGIL makes ts, when it waits for the GIL, ask the
// thread that holds it to give it up in a builtin that runs for long too, as
// the thread of a cancelled Run does (take_gil). The finalization of an
// interpreter does so.
func PyThreadState_InsistOnGIL(ts *ThreadState) { ts.insistsOnGIL = true }

// gil_request_yield asks holder, which keeps the GIL that ts waits for, to
// give it up in a builtin too, when ts is to end what it runs: when it
// insists, or its Run is cancelled or has the allowance of its epilogue.
// Otherwise a builtin keeps the GIL until it returns, as in CPython.
func gil_request_yield(ts, holder *ThreadState) {
	c := ts.cancel
	if ts.insistsOnGIL || c != nil && (c.stage.Load() != cancelNone || c.expiring.Load()) {
		_Py_set_eval_breaker_bit(holder, _PY_GIL_YIELD_BIT)
		holder.visitsLook.Store(true)
	}
}

// gil_goes_first reports whether ts, which waits for the GIL, gets it before the
// other threads that wait: a thread that finalizes its interpreter, or whose
// grace is over. It would otherwise wait for a switch interval of each of the
// threads that compute, however many the program has started, each time that it
// has released the GIL.
func gil_goes_first(ts *ThreadState) bool {
	return ts.insistsOnGIL || ts.cancel != nil && ts.cancel.stage.Load() == cancelHard
}

// _PyThreadState_HandleGILRequest gives the GIL up once when a thread asked ts
// for it (gil_request_yield). The code that runs long calls it where Python
// code could run too: before an iterator reads its state, before the visit of
// an item, and where the signals are checked.
func _PyThreadState_HandleGILRequest(ts *ThreadState) {
	if _Py_eval_breaker_bit_is_set(ts, _PY_GIL_YIELD_BIT) {
		_PyThreadState_Detach(ts)
		_PyThreadState_Attach(ts)
	}
}

// gil_request_done takes the request back from ts, which has just taken the
// GIL.
func gil_request_done(ts *ThreadState) {
	if !_Py_eval_breaker_bit_is_set(ts, _PY_GIL_YIELD_BIT) {
		return
	}
	_Py_unset_eval_breaker_bit(ts, _PY_GIL_YIELD_BIT)
	visits_rest(ts, cancelNone)
}

// cancel_visit is the look of the visits of the items of containers
// (_Py_CheckVisit): it raises the MemoryError of the memory limit
// (memlimit.go) or the interrupt, and returns -1. While neither applies, and
// while a handler of the interrupt runs, within the grace, it lets the visits
// go on without a look (visits_rest).
//
// Outside Python code the program is over, and the host looks at what it
// left, such as the text of its exception, whose arguments can be such a
// container: there the first cancelHostVisits visits raise nothing.
func cancel_visit(ts *ThreadState) int { return cancel_visits(ts, 1, 1) }

// memoryVisits is the number of visits after which a visit raises the
// MemoryError of _PY_MEMORY_BIT. Before that the eval breaker may get to it,
// which first lets the finalizers of the dropped objects run and so the memory
// go that these hold. A visit can be a call that allocates a block below
// memLargeAlloc, so these visits pass the limit by 8 MiB at most.
const memoryVisits = 1 << 8

// cancel_visits is cancel_visit for n visits, which count as memory visits for
// memoryVisits: 1 when the eval breaker may still come soon, as after the look at a
// container of n items, and n when the caller has made the n visits without a look.
func cancel_visits(ts *ThreadState, n, memory int) int {
	_PyThreadState_HandleGILRequest(ts)
	if ts.recursionHeadroom != 0 {
		return 0
	}
	if _Py_eval_breaker_bit_is_set(ts, _PY_MEMORY_BIT) {
		if ts.memoryVisits += memory; ts.memoryVisits >= memoryVisits && _PyMem_HandleBit(ts) != 0 {
			return -1
		}
	}
	c := ts.cancel
	if c == nil || c.stage.Load() == cancelNone {
		visits_rest(ts, cancelNone)
		return 0
	}
	if ts.currentFrame == nil && c.hostVisits+n <= cancelHostVisits {
		c.hostVisits += n
		return 0
	}
	if c.stage.Load() == cancelSoft && cancel_handling(ts, c) {
		visits_rest(ts, cancelSoft)
		return 0
	}
	return _PyThreadState_CheckCancel(ts)
}

// visits_rest lets the visits of ts go on without a look, while its
// cancellation, if it has one, is in the stage stage. What asks for a look
// first says why, in the stage or a bit of the eval breaker, and then sets
// visitsLook: so when it comes at the same time, either it sets visitsLook
// after this function, or this function sees why.
func visits_rest(ts *ThreadState, stage uint32) {
	ts.visitsLook.Store(false)
	if c := ts.cancel; c != nil && c.stage.Load() != stage || _Py_eval_breaker_bit_is_set(ts, _PY_MEMORY_BIT|_PY_GIL_YIELD_BIT) {
		ts.visitsLook.Store(true)
	}
}

// _PyIter_CheckBounds raises what orochi's bounds ask of ts, as its next
// check of the eval breaker would: MemoryError past the memory limit
// (memlimit.go) or the interrupt of the cancellation of its Run, and
// returns -1; or it returns 0. It counts n steps of the budget of the Run
// (steps.go), for a check once in n items. The iterators whose __next__ is
// Go code and that can run without end, or for very long, call it
// (itertools' count, repeat, cycle, product, combinations,
// combinations_with_replacement and permutations, the callable iterator,
// those of range and of objects with a __getitem__, and those of classes
// whose __next__ or readline() is Go code), so that a loop of Go code over them, such
// as sum(itertools.count()) or collections.deque(itertools.count()), stops
// as a Python loop does. CPython checks nothing there, and a SIGINT does
// not stop such a loop: the signals are left so.
//
// A method that can set an iterator back to items that it returned before,
// __setstate__() of an iterator and seek() of a file, calls it too: a loop of
// Go code that calls the method for each item, as
// any(map(it.__setstate__, it)) does, has no end. The loops that read a file
// until its end call it for each read. Another thread can run in it, so it
// comes before the function reads its object.
func _PyIter_CheckBounds(ts *ThreadState, n int64) int {
	if uint32(ts.evalBreakerBits.Load())&(_PY_CANCEL_BIT|_PY_MEMORY_BIT|_PY_STEPS_BIT|_PY_GIL_YIELD_BIT) == 0 {
		return 0
	}
	return _PyIter_HandleBounds(ts, n)
}

// _PyIter_HandleBounds is _PyIter_CheckBounds when a bit is set.
func _PyIter_HandleBounds(ts *ThreadState, n int64) int {
	_PyThreadState_HandleGILRequest(ts)
	if _PyMem_HandleBit(ts) != 0 {
		return -1
	}
	if _PyThreadState_HandleSteps(ts, n) != 0 {
		return -1
	}
	return _PyThreadState_CheckCancel(ts)
}

// PyThreadState_CheckItem checks the bounds of ts at item number n, from 1, of
// a loop of Go code over the items of Python containers that runs no Python
// code, as _PyIter_CheckBounds does: the memory at each item, as one may be
// large, and the cancellation and the budget once in 1024 items, which count
// 1024 steps, so that a short loop works after the cancellation too, as in a
// Run's function that reads what the code left.
func PyThreadState_CheckItem(ts *ThreadState, n int) int {
	if _PyMem_HandleBit(ts) != 0 {
		return -1
	}
	if n&1023 != 0 {
		return 0
	}
	return _PyIter_CheckBounds(ts, 1024)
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
			cancel_holds_import_lock(ts) || in_asyncio(ts) {
			return 0
		}
	}
	return cancel_raise(ts, c)
}

// cancel_raise raises the interrupt in ts, a KeyboardInterrupt made when
// ts first raises it.
func cancel_raise(ts *ThreadState, c *ThreadCancel) int {
	ts.interp.fin.dropInterrupted(ts)
	c.armed.Store(true)
	ts.visitsLook.Store(true)
	if ts.cancelExc.IsNULL() {
		// Nothing raises the interrupt while it is made (cancel_visit).
		ts.recursionHeadroom++
		exc := PyObject_CallNoArgs(ts, typeValue(PyExc_KeyboardInterrupt))
		ts.recursionHeadroom--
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
// exception of its exc_info stack, up to handlersEnd, is the interrupt or was
// raised while it was handled.
func cancel_handling(ts *ThreadState, c *ThreadCancel) bool {
	if ts.cancelExc.IsNULL() {
		return false
	}
	for item := ts.excInfo; item != nil && item != ts.handlersEnd; item = item.previous {
		if cancel_caused(objectValue(item.excValue), ts.cancelExc) {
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
	to.insistsOnGIL = from.insistsOnGIL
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
	if to.ending.Load() == nil {
		to.ending.Store(from.ending.Load())
	}
	c := from.cancel
	if c == nil || to.cancel != nil {
		return
	}
	with_lock(&c.mu, func() {
		from.cancel = nil
		to.cancel = c
		to.cancelShared.Store(c)
		from.cancelShared.Store(nil)
		c.ts = to
		if !c.released && c.stage.Load() != cancelNone {
			_Py_unset_eval_breaker_bit(from, _PY_CANCEL_BIT)
			_Py_set_eval_breaker_bit(to, _PY_CANCEL_BIT)
			from.visitsLook.Store(false)
			to.visitsLook.Store(true)
		}
	})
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

// cancel_waiting returns the cancellation that interrupts the waits of ts, or
// nil: that of its Run, or in a thread that Python code started that of the end
// of the interpreter (cancel_at_end).
func cancel_waiting(ts *ThreadState) *ThreadCancel {
	if c := ts.cancel; c != nil {
		return c
	}
	return ts.ending.Load()
}

// cancel_wait returns the cancellation of the wait of ts that starts now,
// for eintr_start: the cancellation, its stage, and whether the wait is
// interrupted at once. The caller of the wait checks the signals when it is
// interrupted (_PyThreadState_CheckCancel, which raises then).
func cancel_wait(ts *ThreadState) (c *ThreadCancel, stage uint32, pre bool) {
	if ts == nil {
		return nil, 0, false
	}
	if c = cancel_waiting(ts); c == nil {
		return nil, 0, false
	}
	stage = c.stage.Load()
	switch stage {
	case cancelSoft:
		// A wait of a handler of the interrupt, or of a thread that holds
		// the import lock, within the grace: the end of the grace
		// interrupts it.
		pre = !cancel_handling(ts, c) && !cancel_holds_import_lock(ts)
	case cancelHard:
		pre = true
	}
	return c, stage, pre
}

// take_armed takes the token of the waits for a lock, and reports whether it
// was there; when it was not, it leaves one to the next wait.
func (c *ThreadCancel) take_armed() bool {
	for {
		armed := c.armed.Load()
		if c.armed.CompareAndSwap(armed, !armed) {
			return armed
		}
	}
}

// cancel_lock_wait raises the interrupt in ts, whose wait for a lock with
// flags (_PY_LOCK_CANCEL, _PY_LOCK_CANCEL_HARD) was interrupted, and returns
// -1; or 0 when the thread goes on waiting.
func cancel_lock_wait(ts *ThreadState, flags _PyLockFlags) int {
	if flags&_PY_LOCK_CANCEL_HARD != 0 && (ts.cancel == nil || ts.cancel.stage.Load() != cancelHard) {
		return 0
	}
	return _PyThreadState_CheckCancel(ts)
}

// cancel_interrupts reports whether something can interrupt the calls of ts
// (cancel_block): the cancellation of its Run, or the end of the interpreter for a
// thread that Python code started.
func cancel_interrupts(ts *ThreadState) bool {
	return ts.cancel != nil || ts.ending.Load() != nil
}

// cancel_block begins a call of ts that by ends once the cancellation of
// the Run of ts interrupts it, as it interrupts a wait: at once when the
// interrupt is pending, or when the cancellation moves on. It returns nil
// for a thread without one (cancel_interrupts). The thread calls it with the GIL held,
// and end, also of nil, after the call; calls nest.
func cancel_block(ts *ThreadState, by cancelUnblocker) *cancelBlocked {
	c, stage, pre := cancel_wait(ts)
	return c.block(stage, pre, by)
}

// block is cancel_block for the thread of c, also without the GIL, with the
// stage and the state of the interrupt that cancel_wait returned.
func (c *ThreadCancel) block(stage uint32, pre bool, by cancelUnblocker) *cancelBlocked {
	if c == nil {
		return nil
	}
	b := &cancelBlocked{c: c, by: by}
	c.blockMu.Lock()
	b.outer = c.blocked
	if !c.blocksNone {
		c.blocked = b
	}
	c.blockMu.Unlock()
	if pre || cancel_moved(c, stage) {
		c.kick()
	}
	return b
}

// end ends the call b, and reports whether the cancellation interrupted it.
// No call of unblock is under way when it returns.
func (b *cancelBlocked) end() bool {
	if b == nil {
		return false
	}
	c := b.c
	c.blockMu.Lock()
	if c.blocked == b {
		c.blocked = b.outer
	}
	again := b.outer != nil && b.outer.kicked
	c.blockMu.Unlock()
	if again {
		c.kick()
	}
	return b.kicked
}

// cancel_takeBlocked takes the calls that cancel_block began and that have not
// ended from ts, for a greenlet that switches away: a callback of SQLite, for one,
// can do so in the middle of a statement. cancel_giveBlocked gives them back. They
// are then calls of the cancellation of the Run of that time: the greenlets of an
// Executor go on in a later one.
func cancel_takeBlocked(ts *ThreadState) *cancelBlocked {
	c := cancel_waiting(ts)
	c.blockMu.Lock()
	defer c.blockMu.Unlock()
	b := c.blocked
	c.blocked = nil
	return b
}

// cancel_giveBlocked gives the calls that cancel_takeBlocked took back to ts, whose
// greenlet goes on. A thread that ends without the GIL unwinds its greenlets when
// its cancellation is over (_PyThreadState_HangThread, then
// PyThreadState_EndGreenlets): the calls stay as they are there, as their goroutine
// ends without telling that they have ended.
func cancel_giveBlocked(ts *ThreadState, blocked *cancelBlocked) {
	c := cancel_waiting(ts)
	if c == nil {
		return
	}
	none := false
	with_lock(&c.blockMu, func() {
		for b := blocked; b != nil; b = b.outer {
			b.c = c
		}
		if none = c.blocksNone; !none {
			c.blocked = blocked
		}
	})
	if none {
		return
	}
	if _, _, pre := cancel_wait(ts); pre || blocked.kicked {
		c.kick()
	}
}

// cancel_unwind ends the calls that ts is in, one after the other, as a greenlet is
// unwound out of them (greenletThread.end). Those that began in a Run without a
// cancellation are in ts.sqliteCalls.
func cancel_unwind(ts *ThreadState) {
	if c := ts.cancel; c != nil {
		with_lock(&c.blockMu, func() {
			for b := c.blocked; b != nil; b = b.outer {
				b.kicked = true
			}
		})
		c.kick()
	}
	if n := len(ts.sqliteCalls); n != 0 {
		if c := ts.ending.Load(); c != nil { // which can interrupt the call too
			c.blockMu.Lock()
			defer c.blockMu.Unlock()
		}
		ts.sqliteCalls[n-1].unblock()
	}
}

// kick interrupts the call that cancel_block began, if there is one.
func (c *ThreadCancel) kick() {
	c.blockMu.Lock()
	defer c.blockMu.Unlock()
	if b := c.blocked; b != nil {
		b.kicked = true
		go c.guard(func() { c.unblock(b) })
	}
}

// unblock ends the call b, unless it has ended or began another one.
func (c *ThreadCancel) unblock(b *cancelBlocked) {
	c.blockMu.Lock()
	defer c.blockMu.Unlock()
	if c.blocked == b {
		b.by.unblock()
		time.AfterFunc(cancelUnblockInterval, func() { c.guard(func() { c.unblock(b) }) })
	}
}

// unblockNone ends what is left of the calls that cancel_block began when a
// panic unwound the thread past their end: nothing interrupts them any more,
// nor any that begins or comes back later, and no call of unblock is under way
// when it returns. What such a call used is freed next, and the memory can be
// that of a connection of another interpreter then.
func (c *ThreadCancel) unblockNone() {
	c.blockMu.Lock()
	defer c.blockMu.Unlock()
	c.blocked, c.blocksNone = nil, true
}

// cancel_moved reports whether the cancellation c, which was at stage
// when a wait started, moved on since.
func cancel_moved(c *ThreadCancel, stage uint32) bool {
	return c.stage.Load() != stage
}
