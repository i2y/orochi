// The order between the threads that use an interpreter and the one that
// ends it (orochi's). CPython 3.15.3 has none: it crashes when a thread ends
// an interpreter that another one is about to run code in (the conversion of
// the arguments of concurrent.interpreters.Interpreter.call() can run Python
// code that does so), when two threads end the same one, and when the
// interpreters that daemon threads make and destroy are finalized with the
// main interpreter, and it hangs when code is run in an interpreter that
// waits for its atexit functions.
//
// The fields of Interpreter named below are guarded by the head lock of the
// runtime (starting is atomic, as _PyInterpreterState_IsReady reads it
// too):
//
//   - starting is set until new_interpreter has made the interpreter: it is
//     not ready, and its end waits.
//   - sessions counts the threads of other interpreters that run code in it,
//     or are about to (_PyXI_Enter): it is not destroyed meanwhile
//     (InterpreterError, "interpreter running"), and when the last reference
//     to it goes, the last session ends it (endDeferred).
//   - leaving counts the sessions among them whose code has ended, so that
//     is_running() is false, but whose thread states are not deleted yet. A
//     program that asks is_running() first expects no error, so destroy()
//     waits for them (interp_wait_leaving). They run no Python code any more.
//   - making, of the runtime, counts the threads that make one and have let
//     go of the GIL of their own interpreter (_PyXI_NewInterpreter): the
//     interpreter may not be in the list of the runtime yet.
//   - onlyMaker, of the runtime, is the identifier of the thread that
//     finalizes the main interpreter, once that ends the subinterpreters: no
//     other thread makes one from then on (PythonFinalizationError), as a
//     daemon thread that makes them in a loop would keep the process running.
//   - ending is set by the thread that ends it, before it does anything
//     else, and stays set: for every other thread the interpreter is gone
//     (InterpreterNotFoundError).
//   - deleting is set when that thread takes it out of the list of the runtime
//     next, whatever happens.
//   - changedBy is the thread that makes it, and then the one that takes it out of
//     the list: the end of a run waits for that one, unless it has ended itself, by
//     a fault on the way (interps_of_ended_run).
//
// The finalization of the main interpreter ends the interpreters that are
// left, whether a daemon thread has a session in them or not, and waits for
// those that another thread makes or ends (interp_next_to_finalize), unless
// the context of the finalization is done (cancel.go) or a memory fault ends the
// run (runtime_end.go).

package vm

import (
	"runtime"
	"sync"
	"time"
	"weak"
)

// The results of interp_begin_end.
const (
	interpEndBegun  = iota // the caller ends the interpreter
	interpStarting         // new_interpreter has not made it yet
	interpInSession        // a thread runs code in it
	interpEnding           // another thread ends it, or has ended it
)

// interp_begin_end makes the calling thread the one that ends interp,
// unless there is a reason against it, which it returns.
func interp_begin_end(interp *Interpreter) int {
	HEAD_LOCK(interp.runtime)
	defer HEAD_UNLOCK(interp.runtime)
	switch {
	case interp.ending:
		return interpEnding
	case interp.starting.Load():
		return interpStarting
	case interp.sessions != 0:
		return interpInSession
	}
	interp.ending = true
	return interpEndBegun
}

// interp_wait_leaving waits, after interp_begin_end has returned
// interpInSession, until the sessions of interp that are about to end have
// ended. It returns 1 when they have, 0 when another session runs code, and -1
// with an exception set when a signal handler raises one or the Run of ts is
// cancelled.
func interp_wait_leaving(ts *ThreadState, interp *Interpreter) int {
	for pause := 20 * time.Microsecond; ; pause = min(2*pause, time.Millisecond) {
		var sessions, leaving int
		with_head_lock(interp.runtime, func() {
			sessions, leaving = interp.sessions, interp.leaving
		})
		switch {
		case sessions == 0:
			return 1
		case sessions != leaving:
			return 0
		}
		_PyThreadState_Detach(ts)
		time.Sleep(pause)
		_PyThreadState_Attach(ts)
		if PyErr_CheckSignals(ts) != 0 {
			return -1
		}
	}
}

// interp_begin_making counts the thread of ts as one that makes an
// interpreter. It returns false with an exception set when it is too late.
func interp_begin_making(ts *ThreadState) bool {
	runtime := ts.interp.runtime
	late := false
	with_head_lock(runtime, func() {
		only := runtime.interpreters.onlyMaker
		late = only != 0 && only != ts.threadId
		if !late {
			runtime.interpreters.making++
		}
	})
	if late {
		PyErr_SetString(ts, PyExc_PythonFinalizationError,
			"can't create new interpreter at interpreter shutdown")
	}
	return !late
}

// interp_end_making ends what interp_begin_making began.
func interp_end_making(runtime *_PyRuntimeState) {
	HEAD_LOCK(runtime)
	defer HEAD_UNLOCK(runtime)
	runtime.interpreters.making--
}

// interp_begin_delete says that the thread of tstate takes the interpreter of
// tstate, which it has ended, out of the list of the runtime next
// (PyInterpreterState_Delete). It returns false when the run has ended
// (runtime_end.go): the interpreter stays in the list, and PyRuntime_CloseEnded
// gives back what it has.
func interp_begin_delete(tstate *ThreadState) bool {
	interp := tstate.interp
	HEAD_LOCK(interp.runtime)
	defer HEAD_UNLOCK(interp.runtime)
	interp.changedBy = tstate.thread
	interp.deleting = !interp.runtime.end.ended.Load()
	return interp.deleting
}

// interps_of_ended_run returns the interpreters of runtime, whose run has ended.
// It waits for the threads that are about to give one its GIL (new_interpreter) or
// to take one out of the list, which run no Python code on the way. No other thread
// begins either, now that the run has ended, so that only the caller ends the
// interpreters, and all of them have a GIL that it can take, but those whose thread
// has ended on the way: they have no GIL, or are deleting.
func interps_of_ended_run(runtime *_PyRuntimeState) []*Interpreter {
	for pause := 20 * time.Microsecond; ; pause = min(2*pause, time.Millisecond) {
		var interps []*Interpreter
		changes := false
		with_head_lock(runtime, func() {
			for interp := runtime.interpreters.head; interp != nil; interp = interp.next {
				interps = append(interps, interp)
				if interp.ceval.gil == nil || interp.deleting {
					changes = changes || interp.changedBy != nil && !interp.changedBy.gone.Load()
				}
			}
		})
		if !changes {
			return interps
		}
		time.Sleep(pause)
	}
}

// interp_begin_session counts a session of the thread of ts, a thread state
// of another interpreter, in interp. It returns false with an exception set
// when interp is gone.
func interp_begin_session(ts *ThreadState, interp *Interpreter) bool {
	var gone, starting bool
	with_head_lock(interp.runtime, func() {
		gone, starting = interp.ending, interp.starting.Load()
		if !gone && !starting {
			interp.sessions++
		}
	})
	switch {
	case gone:
		// As _PyInterpreterState_LookUpID.
		PyErr_Format(ts, PyExc_InterpreterNotFoundError,
			"unrecognized interpreter ID %lld", interp.id)
	case starting:
		PyErr_Format(ts, PyExc_InterpreterError,
			"cannot use interpreter %lld (not ready)", interp.id)
	default:
		return true
	}
	return false
}

// interp_leave_session says that a session of interp runs no more code.
func interp_leave_session(interp *Interpreter) {
	HEAD_LOCK(interp.runtime)
	defer HEAD_UNLOCK(interp.runtime)
	interp.leaving++
}

// interp_end_session ends a session of interp_begin_session, after
// interp_leave_session, when its thread state is deleted.
func interp_end_session(interp *Interpreter) {
	HEAD_LOCK(interp.runtime)
	defer HEAD_UNLOCK(interp.runtime)
	interp.leaving--
	interp.sessions--
}

// interp_end_unreferenced ends interp, whose last reference has gone, on the
// thread of caller, a thread state that the thread runs (attached) or not,
// or nil (_PyInterpreterState_IDDecref). It does nothing while a thread runs
// code in interp, as caller itself can: the end of the last session calls it
// again then (deferred), and the finalization of the main interpreter ends
// an interpreter that is left.
func interp_end_unreferenced(caller *ThreadState, interp *Interpreter, deferred bool) {
	runtime := interp.runtime
	begun := false
	with_head_lock(runtime, func() {
		switch {
		case interp.ending || interp.starting.Load() || deferred && (!interp.endDeferred || interp.idRefcount.Load() != 0):
		case interp.sessions != 0 || caller != nil && caller.interp == interp:
			interp.endDeferred = true
		default:
			interp.ending, begun = true, true
		}
	})
	if !begun {
		return
	}

	tstate := _PyThreadState_NewBoundTo(interp, _PyThreadState_WHENCE_FINI, caller)

	var current *ThreadState
	if caller != nil && _PyThreadState_IsAttached(caller) {
		current = caller
	}
	// XXX Possible GILState issues?
	save_tstate := _PyThreadState_Swap(runtime, current, tstate)
	Py_EndInterpreter(tstate)
	_PyThreadState_Swap(runtime, nil, save_tstate)
}

// interp_left reports whether runtime has subinterpreters, or a thread makes
// one.
func interp_left(runtime *_PyRuntimeState) bool {
	HEAD_LOCK(runtime)
	defer HEAD_UNLOCK(runtime)
	head := runtime.interpreters.head
	return runtime.interpreters.making != 0 || head != nil && (head != runtime.interpreters.main || head.next != nil)
}

// interp_next_to_finalize returns the next subinterpreter that the thread of
// final_tstate, which finalizes the main interpreter and is detached, is to
// end, or nil when none is left. It waits while other threads make or end
// the ones that are left, but not when the finalization is cancelled.
func interp_next_to_finalize(final_tstate *ThreadState) *Interpreter {
	runtime := final_tstate.interp.runtime
	for pause := 20 * time.Microsecond; ; pause = min(2*pause, time.Millisecond) {
		var next *Interpreter
		left := false
		with_head_lock(runtime, func() {
			left = runtime.interpreters.making != 0
			for interp := runtime.interpreters.head; interp != nil; interp = interp.next {
				if interp == runtime.interpreters.main {
					continue
				}
				if !interp.ending && !interp.starting.Load() {
					interp.ending = true
					next = interp
					return
				}
				left = true
			}
		})
		if next != nil {
			return next
		}
		if !left {
			return nil
		}
		if c := final_tstate.cancel; c != nil && c.stage.Load() != cancelNone {
			return nil
		}
		if run_has_ended(final_tstate) {
			// The other threads have ended with the run, perhaps before
			// they were done; the caller ends when it wants the GIL
			// (runtime_end.go).
			return nil
		}
		time.Sleep(pause)
	}
}

// openInterps has the interpreters of the process that have not ended, for
// what is told to them after each of Go's collections (frameSweepCycle) and near
// the memory limit (mem_near). An interpreter that ends leaves it at once, and
// is not looked for by its weak pointer: when weak.Pointer.Value is called while
// Go marks the heap, it keeps the object until the next collection, with all
// that this refers to. A look at the pointers of the ended interpreters after
// each collection, or each time that one starts, can keep all of them for good.
var openInterps struct {
	sync.Mutex
	set map[weak.Pointer[Interpreter]]struct{}
}

// interp_opens adds interp, a new interpreter, to openInterps, and returns its
// weak pointer. interp_ends takes it out, or a cleanup of Go's when the
// interpreter is dropped without its end.
func interp_opens(interp *Interpreter) weak.Pointer[Interpreter] {
	wi := interpreterWeakPointer(interp)
	openInterps.Lock()
	if openInterps.set == nil {
		openInterps.set = make(map[weak.Pointer[Interpreter]]struct{})
	}
	openInterps.set[wi] = struct{}{}
	openInterps.Unlock()
	runtime.AddCleanup(interp, interp_ends, wi)
	return wi
}

// interp_ends takes the interpreter of wi out of openInterps.
func interp_ends(wi weak.Pointer[Interpreter]) {
	openInterps.Lock()
	delete(openInterps.set, wi)
	openInterps.Unlock()
}

// interp_is_open reports whether the interpreter of wi has not ended.
func interp_is_open(wi weak.Pointer[Interpreter]) bool {
	openInterps.Lock()
	defer openInterps.Unlock()
	_, open := openInterps.set[wi]
	return open
}
