// The step budget of a Run: orochi's own, with no counterpart in CPython,
// as Starlark-go's SetMaxExecutionSteps is. The public package gives the
// budget of each Run (Options.MaxSteps, Thread.SetMaxSteps) to
// PyThreadState_SetMaxSteps (docs/go-api.md, "Cancellation and budgets").
//
// The steps of the thread of a Run that has a budget are:
//   - a backward jump (JUMP_BACKWARD);
//   - the entry of a Python frame, at RESUME's check: a call, and the
//     resumption of a generator or coroutine, except at the yield of a
//     yield from or an await, which CPython does not check either
//     (_CHECK_PERIODIC_IF_NOT_YIELD_FROM): the subiterator takes the steps
//     there;
//   - an item of the iterators that can run without end, counted at their
//     check (_PyIter_CheckBounds): n steps for a check once in n items;
//   - a lookup in a dict or a set that starts again, as an __eq__ changed
//     the table;
//   - a call of a method that can set an iterator back: __setstate__() of an
//     iterator, seek() of a file;
//   - a read of a file object by a loop that reads to the end of the file, of
//     a line or of a pickle: io's, pickle's, those of the XML parsers and the
//     tokenizer's;
//   - an item that is converted for another interpreter, and a few more
//     where that fails (_get_xidata, _set_xid_lookup_failure and
//     _PyObject_GetXIData);
//   - an item of a container that is converted to a Go value, counted at its
//     check (PyThreadState_CheckItem): 1024 steps once in 1024 items;
//   - a call of PyErr_CheckSignals, which the code that runs long without
//     the eval loop makes, such as the regular expression matcher (once in
//     4096 of its operations).
//
// Every loop and every recursion takes steps, and the count depends only
// on what the thread runs: not on the machine, its load or the other
// threads, nor on how the instructions are specialized, which changes the
// checks that the end of a call of a builtin makes (CALL's
// _CHECK_PERIODIC, which CALL_LEN and CALL_TYPE_1 leave out), so those
// are not steps. The same program with the same input and the same state
// of the interpreter takes the same steps in every run, and a budget stops
// it at the same place. Go code that checks none of these, such as the
// compression of a large buffer, takes no steps; the memory limit and the
// deadline bound it. The threads that the Run's code starts are not
// counted, as the cancellation does not interrupt them. The steps that the
// thread of the Run takes in a subinterpreter are counted: the budget goes
// with the cancellation of the Run to the thread state that the thread
// runs there (steps_handover).
//
// The code that Go's collector queued, the finalizers and the callbacks of
// weak references (runPendingFinalizers and runPendingWeakrefCallbacks),
// runs when Go finds their objects, which no program decides: CPython runs
// most of it where the program drops the last reference. Its steps are
// counted apart, on a count of its own with a budget of the same size (the
// fields steps and stepsOther are swapped while it runs): the budget bounds
// it, and it does not move the place where the program stops. The steps of
// the Run (PyThreadState_Steps) are those of the other count.
//
// While the Run has a budget, the bit _PY_STEPS_BIT of its thread is set, so
// that the checks take the slow way. evalFast counts the step of a backward
// jump, of a call of a Python function and of the resumption of a generator
// or coroutine when the bit is all that is set and the budget has room for
// the step, as callInit and the driver's own pushes do for the frame of an
// __init__, a property and the like (countEntry). It leaves the others to
// the driver, whose checks count them (_Py_HandlePendingStep). The checks
// that are not steps, CALL's _CHECK_PERIODIC after a call of a builtin, pass
// over the bit alone (pendingBreaker). In evalFast the count is in the
// branch that is taken when a bit is set, so without a budget the checks
// cost what they cost before, and a Run without a budget counts no steps.
// When a step takes the count past the budget, the Run is cancelled as when
// its context is done (cancel.go): the thread raises the interrupt at that
// check, at once and on the thread, or, in the code of asyncio, at the next
// one where it may be raised (asyncio_interrupt.go), its handlers have the
// grace of the Run, then the hard stage comes, and the Run returns the error
// of the budget.

package vm

import (
	"errors"
	"math"
)

// _PY_STEPS_BIT is set on the thread of a Run while it has a step budget,
// so that the checks of the eval breaker take the slow way, which counts
// the steps (orochi's bit, steps.go).
const _PY_STEPS_BIT = 1 << 11

// errStepsExhausted is the error of a Run whose budget ran out, when
// PyThreadState_SetMaxSteps is given none.
var errStepsExhausted = errors.New("step budget exhausted")

// PyThreadState_SetMaxSteps sets the steps left of the Run of ts to n, and
// err as the error of the Run when they run out; 0 removes the budget. It
// returns false, and changes nothing, for a thread state of no Run (one
// that a thread of Python code made), for a negative n, or in the epilogue
// of the Run (cancel.go), whose steps are fixed. Only the thread of ts
// calls it.
func PyThreadState_SetMaxSteps(ts *ThreadState, n int64, err error) bool {
	if ts == nil || ts.ctx == nil || n < 0 || ts.cancel != nil && ts.cancel.epilogue {
		return false
	}
	if n == 0 {
		_Py_unset_eval_breaker_bit(ts, _PY_STEPS_BIT)
		if ts.cancel != nil {
			ts.cancel.budget = false
		}
		return true
	}
	if err == nil {
		err = errStepsExhausted
	}
	if ts.cancel == nil {
		cancel_new(ts)
	}
	ts.cancel.budget = true
	ts.stepsErr = err
	ts.stepsLimit = steps_limit(ts.steps, n)
	ts.stepsOtherLimit = steps_limit(ts.stepsOther, n)
	_Py_set_eval_breaker_bit(ts, _PY_STEPS_BIT)
	return true
}

// steps_limit is the limit of a count at steps with n steps left.
func steps_limit(steps, n int64) int64 {
	if steps > math.MaxInt64-n {
		return math.MaxInt64
	}
	return steps + n
}

// PyThreadState_Steps returns the steps that the Run of ts has taken while
// it had a budget, without those of the code of the collector.
func PyThreadState_Steps(ts *ThreadState) int64 {
	if ts == nil {
		return 0
	}
	if ts.stepsCollector > 0 {
		return ts.stepsOther
	}
	return ts.steps
}

// steps_enter_collector makes the count of the steps of ts that of the code
// that Go's collector queued (see the top of the file), until the
// steps_leave_collector that matches it.
func steps_enter_collector(ts *ThreadState) {
	if ts.stepsCollector == 0 {
		steps_swap(ts)
	}
	ts.stepsCollector++
}

// steps_leave_collector ends a steps_enter_collector.
func steps_leave_collector(ts *ThreadState) {
	ts.stepsCollector--
	if ts.stepsCollector == 0 {
		steps_swap(ts)
	}
}

// steps_swap swaps the two counts of the steps of ts.
func steps_swap(ts *ThreadState) {
	ts.steps, ts.stepsOther = ts.stepsOther, ts.steps
	ts.stepsLimit, ts.stepsOtherLimit = ts.stepsOtherLimit, ts.stepsLimit
}

// steps_handover gives the step budget of the Run of from, with its counts
// and its error, to to, a thread state that the thread of from attaches
// in its place and that takes the cancellation of the Run over with it
// (cancel_handover, cancel.go): the steps that the thread takes in another
// interpreter are the Run's, and the budget comes back with the
// cancellation. budget says that the Run has one (ThreadCancel.budget),
// which the bit of from no longer says once the interpreter of from is
// cleared (finalize_interp_clear clears the bits). The counts that from
// keeps lie unused, without the bit, until the budget comes back.
func steps_handover(from, to *ThreadState, budget bool) {
	to.steps, to.stepsLimit = from.steps, from.stepsLimit
	to.stepsOther, to.stepsOtherLimit = from.stepsOther, from.stepsOtherLimit
	to.stepsCollector, to.stepsErr = from.stepsCollector, from.stepsErr
	_Py_unset_eval_breaker_bit(from, _PY_STEPS_BIT)
	if budget {
		_Py_set_eval_breaker_bit(to, _PY_STEPS_BIT)
	} else {
		_Py_unset_eval_breaker_bit(to, _PY_STEPS_BIT)
	}
}

// _Py_HandlePendingStep is _Py_HandlePending at the checks that are steps
// of the budget (see the top of the file): a backward jump and RESUME. The
// step comes first, so that the budget stops the thread at the same check
// whatever else is pending. As at every check of the eval breaker, the
// interrupt waits in the code of asyncio.
func _Py_HandlePendingStep(ts *ThreadState) int {
	if steps_over(ts, 1) && cancel_checked(ts) != 0 {
		import_release(ts)
		return -1
	}
	return _Py_HandlePending(ts)
}

// _PyThreadState_HandleSteps counts n steps of ts when its Run has a
// budget, and cancels the Run when they take it past the budget: it raises
// the interrupt, and returns -1, as _PyThreadState_CheckCancel does.
// Otherwise it returns 0.
func _PyThreadState_HandleSteps(ts *ThreadState, n int64) int {
	if !steps_over(ts, n) {
		return 0
	}
	return _PyThreadState_CheckCancel(ts)
}

// steps_over counts n steps of ts when its Run has a budget. When they take it past
// the budget, it starts the cancellation of the Run and returns true: the caller
// raises the interrupt.
func steps_over(ts *ThreadState, n int64) bool {
	if !_Py_eval_breaker_bit_is_set(ts, _PY_STEPS_BIT) {
		return false
	}
	ts.steps += n
	return ts.steps > ts.stepsLimit && steps_run_out(ts)
}

// countEntry reports whether a frame may be entered without the check of RESUME
// (_Py_HandlePendingStep) although the breaker word is set: when only the step
// budget of the Run is pending and has room for the step. It takes the step, so it
// is the last thing that is asked before a frame is pushed.
func (ts *ThreadState) countEntry() bool {
	if ts.evalBreakerBits.Load() != _PY_STEPS_BIT || ts.steps >= ts.stepsLimit {
		return false
	}
	ts.steps++
	return true
}

// mayEnter reports whether a frame of code may start without the work of RESUME
// although the breaker word is set: only the step budget of the Run is pending and
// has room for the step, which it takes (countEntry), or only a tool of
// sys.monitoring has events, of which the start of code has none
// (pyCodeMonitoring.quietEntry). The caller clears the new frame's monNext and
// monPending.
func (ts *ThreadState) mayEnter(code *PyCodeObject) bool {
	if ts.evalBreakerBits.Load() == _PY_MONITORING_ACTIVE_BIT {
		md := code.coMonitoring
		return md != nil && md.quietEntry == ts.interp.monitoring.version
	}
	return ts.countEntry()
}

// uncountEntry gives the step of mayEnter back, if counted, when the frame was
// not entered after all. A thread with a tool's events alone has taken none.
func (ts *ThreadState) uncountEntry(counted bool) {
	if counted && ts.evalBreakerBits.Load()&_PY_STEPS_BIT != 0 {
		ts.steps--
	}
}

// steps_run_out starts the cancellation of the Run of ts, whose budget has
// run out, and returns true: its interrupt is due at once. A cancellation that
// has started already, by the context or by an earlier step, is left to its
// own bit. In the epilogue of the Run, the end of the budget begins the
// allowance (PyThreadState_StartEpilogue), whose end raises the interrupt.
func steps_run_out(ts *ThreadState) bool {
	c := ts.cancel
	if c == nil || c.stage.Load() != cancelNone {
		return false
	}
	if c.epilogue && c.allowSteps(ts) {
		c.expire(ts.stepsErr)
		return false
	}
	c.start(ts.stepsErr)
	return true
}
