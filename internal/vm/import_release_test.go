package vm

import (
	"context"
	"testing"
)

// TestImportRelease checks that a module's lock is released when the interrupt of a
// cancelled Run ends the code of importlib that releases it, at whatever check of
// the eval breaker.
func TestImportRelease(t *testing.T) {
	a := newAttrTest(t)
	ts := a.ts
	a.run(`
import importlib._bootstrap as B, _thread
def held(times, waits, manager):
    lock = B._ModuleLock("m")
    for i in range(times):
        lock.acquire()
    if waits:
        lock.wakeup.acquire()
        lock.waiters.append(None)
    if not manager:
        return lock, lock.release
    m = B._ModuleLockManager("m")
    m._lock = lock
    return lock, lambda: m.__exit__(None, None, None)
def state(lock):
    return lock.owner == _thread.get_ident(), len(lock.count), len(lock.waiters), lock.wakeup.locked(), lock.lock.locked()
def ended(exc):
    # The function that the exception ended. The next interrupt is the same object.
    tb = exc.__traceback__
    exc.__traceback__ = None
    while tb.tb_next:
        tb = tb.tb_next
    return tb.tb_frame.f_code.co_name
for i in range(100): # the instructions take the forms for the operands that they meet
    held(1, i % 2, i % 3)[1]()
`)
	// A pending call runs at each check, and the next check sees what it did. One that
	// adds itself again runs a hundred times at a check.
	checks, stop, on := 0, 0, false
	var frame *_PyInterpreterFrame
	var at int
	var each _Py_pending_call_func
	each = func(ts *ThreadState, _ any) int {
		if !on {
			return 0
		}
		if ts.currentFrame != frame || frame.instrPtr != at {
			frame, at = ts.currentFrame, ts.currentFrame.instrPtr
			if checks++; checks == stop {
				ts.cancel = &ThreadCancel{err: context.Canceled}
				ts.cancel.stage.Store(cancelHard)
				_Py_set_eval_breaker_bit(ts, _PY_CANCEL_BIT)
			}
		}
		_PyEval_AddPendingCall(ts.interp, each, nil, 0)
		return 0
	}
	for _, c := range []struct{ call, want string }{
		{"held(1, False, False)", "(False, 0, 0, False, False)"},
		{"held(1, True, False)", "(False, 0, 0, False, False)"},
		{"held(2, True, False)", "(True, 1, 1, True, False)"},
		{"held(1, True, True)", "(False, 0, 0, False, False)"},
	} {
		inside := map[string]int{}
		for stop = 1; ; stop++ {
			a.run("lock, release = " + c.call + "\nbefore = str(state(lock))")
			checks, frame, on = 0, nil, true
			_PyEval_AddPendingCall(ts.interp, each, nil, 0)
			res := PyRun_StringFlags(ts, []byte("release()"), Py_file_input, a.globals, a.globals, nil)
			on = false
			ts.cancel = nil
			_Py_unset_eval_breaker_bit(ts, _PY_CANCEL_BIT)
			where := ""
			if res.IsNULL() {
				PyDict_SetItemString(ts, a.globals, "exc", PyErr_GetRaisedException(ts))
				where = asStr(a.eval("ended(exc)")).goString()
				inside[where]++
			}
			got := asStr(a.eval("str(state(lock))")).goString()
			if before := asStr(a.eval("before")).goString(); got != c.want && (got != before || where == "release" || where == "__exit__" || where == "") {
				t.Errorf("%s, check %d, ended in %q: %s, want %s", c.call, stop, where, got, c.want)
			}
			if checks < stop {
				break
			}
		}
		if inside["release"] < 4 || c.call == "held(1, True, True)" && inside["__exit__"] == 0 {
			t.Errorf("%s: interrupts in %v", c.call, inside)
		}
	}
}
