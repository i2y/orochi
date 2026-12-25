// The callbacks of weak references that wait until their package has returned.
//
// CPython calls the callback of a weak reference when the last reference to the
// object goes, which is mostly in the program's own code, and seldom in the
// middle of the library that the callback belongs to. Libraries are written for
// that: one reads an entry of a dict, calls a function and deletes the entry,
// and its callback deletes the same entry. In orochi the callback comes after a
// collection of Go's, at whatever check of the eval breaker comes next
// (runWeakrefQueue in weakrefobject.go), which can be between the read and the
// deletion.
//
// So a callback in Python code waits while a function of its own top-level
// package is on the stack of the thread that would call it, or on that of the
// thread that made the weak reference: another thread can have stopped anywhere
// to give the GIL away. The package is the first part of __name__ in the globals
// of the function. A callback of __main__, one whose globals have no name and
// one in Go never wait. The weak references themselves are cleared as always:
// they return None before the first callback runs.
//
// The outermost frame of the package gets the flag frameCallbacks, and its end
// makes the thread look again at its next check (weakrefFrameLeft). That check is
// often the entry of the next call into the package, so an outermost frame that
// has not begun to run does not count. A generator's frame gets no flag, a
// greenlet that switched away keeps its frames, and some packages stay on the
// stack, as the main loop of a server. For all these a timer ends the wait
// weakrefWaitMax after it began: then the callbacks run at the next check,
// wherever that is.
//
// That bound is a compromise. Something can wait for what a callback gives back,
// as a pool does for its connections, so nothing may wait for long. But a single
// call into the package that takes longer than the bound, say one that writes
// thousands of objects to a database, still gets callbacks in its middle, once in
// each such time at most. What waits is the callback: the memory of the dead
// object is free already.
//
// At the exit of the program weakref.finalize goes through the dict of its objects to
// find those to call (_select_for_exit), which takes longer when there are many. CPython
// calls neither a callback nor a __del__ in its middle: each could change the dict, and
// the exit function would end with a RuntimeError and call none. There all of them wait,
// however long it takes (selectsForExit).
//
// While callbacks wait, the eval breaker is not set for them. They run at once
// in gc.collect(), at the end of the interpreter and when all threads wait
// (idlegc.go), and a cancelled Run drops them with the others that are queued.
// Within a package the callbacks keep their order.

package vm

import (
	"slices"
	"strings"
	"time"

	"github.com/i2y/orochi/internal/bytecode"
)

// weakrefWaitMax is the longest time that a callback waits. Tests change it.
var weakrefWaitMax = 100 * time.Millisecond

// weakrefWaits are the callbacks of an interpreter that wait. weakrefMu guards
// it.
type weakrefWaits struct {
	// calls are the callbacks, in order, and packages the packages that they
	// belong to.
	calls    []weakrefCall
	packages []string
	// timer runs while there are some, from the first of them on.
	timer *time.Timer
	// again is set when a frame with the flag has ended, and due when the timer
	// has: the next pass looks at the callbacks, or calls them.
	again, due bool
}

// ready reports whether the next pass has something to do for w.
func (w *weakrefWaits) ready() bool { return len(w.calls) != 0 && (w.again || w.due) }

// take returns the callbacks of w for a pass, which runs them wherever it is
// when now is set or their time is over.
func (w *weakrefWaits) take(now bool) []weakrefCall {
	if !now && !w.ready() {
		return nil
	}
	calls := w.calls
	if now || w.due {
		for i := range calls {
			calls[i].waited = true
		}
	}
	w.calls, w.packages = nil, nil
	w.again, w.due = false, false
	return calls
}

// settle stops the timer when nothing waits any more.
func (w *weakrefWaits) settle() {
	if len(w.calls) == 0 {
		if w.timer != nil {
			w.timer.Stop()
			w.timer = nil
		}
		w.packages = nil
		w.again, w.due = false, false
	}
}

// waitWeakrefCall makes call, a callback of the package pkg, wait. The caller
// holds weakrefMu.
func (gcstate *_gc_runtime_state) waitWeakrefCall(interp *Interpreter, call weakrefCall, pkg string) {
	w := &gcstate.weakrefWaits
	w.calls = append(w.calls, call)
	if !slices.Contains(w.packages, pkg) {
		w.packages = append(w.packages, pkg)
	}
	if w.timer != nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(weakrefWaitMax, func() {
		// Without a boundary (run_guard) until scheduleGCAll: nothing in between can panic.
		gcstate.weakrefMu.Lock()
		over := w.timer == timer
		if over {
			w.timer = nil
			w.due = true
		}
		gcstate.weakrefMu.Unlock()
		if over {
			run_guard(interp.runtime, func() { scheduleGCAll(interp) })
		}
	})
	w.timer = timer
}

// weakrefFrameLeft is called when a frame with the flag frameCallbacks has
// ended.
//
//go:noinline
func weakrefFrameLeft(ts *ThreadState) {
	gcstate := &ts.interp.gc
	gcstate.weakrefMu.Lock()
	waits := len(gcstate.weakrefWaits.calls) != 0
	gcstate.weakrefWaits.again = waits
	gcstate.weakrefMu.Unlock()
	if waits {
		_Py_ScheduleGC(ts)
	}
}

// selectsForExit reports whether ts is in weakref.finalize._select_for_exit, or in a
// function that it calls.
func selectsForExit(ts *ThreadState) bool {
	frame := ts.currentFrame
	for range 4 {
		if frame == nil {
			return false
		}
		if !_PyFrame_IsIncomplete(frame) && _PyFrame_GetCode(frame).coName.goString() == "_select_for_exit" &&
			globalsPackage(ts, frame.fGlobals) == "weakref" {
			return true
		}
		frame = frame.previous
	}
	return false
}

// weakrefCallsWait reports whether callbacks of interp wait for their package.
func weakrefCallsWait(interp *Interpreter) bool {
	gcstate := &interp.gc
	gcstate.weakrefMu.Lock()
	defer gcstate.weakrefMu.Unlock()
	return len(gcstate.weakrefWaits.calls) != 0
}

// weakrefPlaces is what a pass over the callbacks knows of the stacks: outside
// has the packages that are not on the stack of its thread, which stays as it is
// between two callbacks.
type weakrefPlaces struct{ outside []string }

// inside returns the package for which call has to wait, or "". It flags the
// frames whose end it waits for.
func (p *weakrefPlaces) inside(ts *ThreadState, call *weakrefCall) string {
	if call.waited {
		return ""
	}
	pkg := callbackPackage(ts, call.callback)
	if pkg == "" || pkg == "__main__" {
		return ""
	}
	gcstate := &ts.interp.gc
	gcstate.weakrefMu.Lock()
	behind := slices.Contains(gcstate.weakrefWaits.packages, pkg)
	gcstate.weakrefMu.Unlock()
	if behind {
		return pkg // after those that wait already
	}
	in := false
	if !slices.Contains(p.outside, pkg) {
		if in = flagPackageFrame(ts, pkg); !in {
			p.outside = append(p.outside, pkg)
		}
	}
	if call.maker != uint32(ts.id) {
		if maker := threadOfNumber(ts.interp, call.maker); maker != nil && flagPackageFrame(maker, pkg) {
			in = true
		}
	}
	if !in {
		return ""
	}
	return pkg
}

// threadOfNumber returns the thread state of interp whose id has the low bits n,
// or nil when that thread has ended. After 1<<32 threads a new one can have the
// number of one that has ended: then a callback may wait for it, no longer than
// for others.
func threadOfNumber(interp *Interpreter, n uint32) *ThreadState {
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for t := interp.threads.head; t != nil; t = t.next {
		if uint32(t.id) == n {
			return t
		}
	}
	return nil
}

// flagPackageFrame reports whether a function of the package pkg runs on the
// stack of ts, and gives the outermost one the flag. The caller has the GIL.
func flagPackageFrame(ts *ThreadState, pkg string) bool {
	var outermost *_PyInterpreterFrame
	var globals *DictObject
	in := false
	for frame := ts.currentFrame; frame != nil; frame = frame.previous {
		if _PyFrame_IsIncomplete(frame) {
			continue
		}
		if frame.fGlobals != globals {
			globals = frame.fGlobals
			in = globalsPackage(ts, globals) == pkg
		}
		if in {
			outermost = frame
		}
	}
	if outermost == nil || outermost == ts.currentFrame && outermost.atEntry() {
		return false
	}
	if !outermost.ofGenerator() {
		outermost.special |= frameCallbacks
	}
	return true
}

// atEntry reports whether frame has not run anything yet: it is about to begin,
// or at the check of its RESUME (resumeChecksPeriodic).
func (frame *_PyInterpreterFrame) atEntry() bool {
	code, pc := _PyFrame_GetCode(frame), frame.instrPtr
	first := int(code.coFirsttraceable)
	return pc < first || pc == first && instrBaseOp(code, &code.code[pc], pc) == bytecode.OpNop
}

// callbackPackage returns the top-level package of the Python function that
// callback calls, or "" when it is none.
func callbackPackage(ts *ThreadState, callback Value) string {
	for range 8 { // a partial of a method of ...
		switch {
		case PyFunction_Check(callback):
			return globalsPackage(ts, asFunction(callback).funcGlobals)
		case PyMethod_Check(callback):
			callback = asMethod(callback).imFunc
		case PyCFunction_Check(callback) || PyType_Check(callback):
			return ""
		case PyObject_TypeCheck(callback, &partial_type):
			callback = cast[partialobject](callback.O).fn
		default:
			callback, _ = typeAttrQuiet(ts, Py_TYPE(callback), _Py_ID.__call__)
			if callback.IsNULL() || !PyFunction_Check(callback) {
				return ""
			}
		}
	}
	return ""
}

// globalsPackage returns the first part of __name__ in globals, or "". It runs no
// Python code: a key that is no str and has the same hash hides the name.
func globalsPackage(ts *ThreadState, globals *DictObject) string {
	if globals == nil {
		return ""
	}
	name, _ := dictGetQuiet(globals, _Py_ID.__name__)
	if name.IsNULL() || !PyUnicode_CheckExact(name) {
		return ""
	}
	pkg, _, _ := strings.Cut(asStr(name).goString(), ".")
	return pkg
}
