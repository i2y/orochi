package vm

import (
	"context"
	"testing"
)

// TestImportRelease checks that no lock of importlib stays taken when the interrupt of
// a cancelled Run ends the code of importlib that takes or releases it, at whatever
// check of the eval breaker.
func TestImportRelease(t *testing.T) {
	a := newAttrTest(t)
	ts := a.ts
	a.run(`
import importlib._bootstrap as B, _imp, _thread
names = iter(range(1 << 30))
# Each of these returns the function that looks for the lock, and the one to end.
def held(times, waits, manager):
    lock = B._ModuleLock("m")
    for i in range(times):
        lock.acquire()
    if waits:
        lock.wakeup.acquire()
        lock.waiters.append(None)
    if not manager:
        return lambda: lock, lock.release
    m = B._ModuleLockManager("m")
    m._lock = lock
    return lambda: lock, lambda: m.__exit__(None, None, None)
def enters():
    m = B._ModuleLockManager("m%d" % next(names))
    return lambda: B._module_locks.get(m._name, int)(), lambda: m.__enter__()
def imports(takes):
    context = B._ImportLockContext()
    if takes:
        return int, lambda: context.__enter__()
    context.__enter__()
    return int, lambda: context.__exit__(None, None, None)
def blocked():
    m = B._BlockingOnManager(_thread.get_ident(), B._ModuleLock("m"))
    managers.append(m) # its list goes with it
    def call():
        with m:
            pass
    return int, call
managers = []
def contended():
    # Another thread has the lock, and releases it as soon as this one is to wait.
    global step
    lock, started = B._ModuleLock("m"), []
    lock.owner = -1
    lock.count.append(True)
    def step(waits=1):
        if started and lock.owner == -1 and len(lock.waiters) >= waits:
            lock.owner = _thread.get_ident()
            lock.release()
    def find():
        step(0)
        return lock
    def call():
        started.append(1)
        lock.acquire()
    return find, call
step = int
def state(find):
    lock = find()
    waits = len(B._blocking_on.get(_thread.get_ident(), ()))
    if not lock:
        return False, 0, 0, False, False, _imp.lock_held(), waits
    return lock.owner == _thread.get_ident(), len(lock.count), len(lock.waiters), lock.wakeup.locked(), lock.lock.locked(), _imp.lock_held(), waits
def ended(exc):
    # The function that the exception ended. The next interrupt is the same object.
    tb = exc.__traceback__
    exc.__traceback__ = None
    while tb.tb_next:
        tb = tb.tb_next
    return tb.tb_frame.f_code.co_name
def cleans():
    global step
    step = int
    while _imp.lock_held():
        _imp.release_lock()
    managers.clear()
    B._blocking_on.clear()
for i in range(100): # the instructions take the forms for the operands that they meet
    held(1, i % 2, i % 3)[1]()
    enters()[1](), imports(True)[1](), imports(False)[1](), blocked()[1]()
    cleans()
`)
	// A pending call runs at each check, and the next check sees what it did. One that
	// adds itself again runs a hundred times at a check.
	checks, stop, on, steps := 0, 0, false, false
	var frame *_PyInterpreterFrame
	var at int
	var each _Py_pending_call_func
	each = func(ts *ThreadState, _ any) int {
		if !on || steps {
			return 0
		}
		if ts.currentFrame != frame || frame.instrPtr != at {
			frame, at = ts.currentFrame, ts.currentFrame.instrPtr
			if ts.cancel == nil {
				steps = true
				a.run("step()")
				steps = false
			}
			if checks++; checks == stop {
				ts.cancel = &ThreadCancel{err: context.Canceled}
				ts.cancel.stage.Store(cancelHard)
				_Py_set_eval_breaker_bit(ts, _PY_CANCEL_BIT)
			}
		}
		_PyEval_AddPendingCall(ts.interp, each, nil, 0)
		return 0
	}
	const free = "(False, 0, 0, False, False, False, 0)"
	for _, c := range []struct {
		call, inside, after string // the states after an interrupt in importlib, and after the call
		ends                []string
	}{
		{"held(1, False, False)", free, free, []string{"release"}},
		{"held(1, True, False)", free, free, []string{"release"}},
		{"held(2, True, False)", "(True, 1, 1, True, False, False, 0)", "(True, 1, 1, True, False, False, 0)", []string{"release"}},
		{"held(1, True, True)", free, free, []string{"release", "__exit__"}},
		{"enters()", free, "(True, 1, 0, False, False, False, 0)", []string{"acquire", "__enter__", "__exit__", "_get_module_lock"}},
		{"imports(True)", free, "(False, 0, 0, False, False, True, 0)", []string{"__enter__"}},
		{"imports(False)", free, free, []string{"__exit__"}},
		{"contended()", free, "(True, 1, 0, False, False, False, 0)", []string{"acquire"}},
		{"blocked()", free, free, []string{"__enter__", "__exit__"}},
	} {
		ends := map[string]int{}
		for stop = 1; ; stop++ {
			a.run("find, call = " + c.call + "\nbefore = str(state(find))")
			checks, frame, on = 0, nil, true
			_PyEval_AddPendingCall(ts.interp, each, nil, 0)
			res := PyRun_StringFlags(ts, []byte("call()"), Py_file_input, a.globals, a.globals, nil)
			on = false
			ts.cancel = nil
			_Py_unset_eval_breaker_bit(ts, _PY_CANCEL_BIT)
			where := ""
			if res.IsNULL() {
				PyDict_SetItemString(ts, a.globals, "exc", PyErr_GetRaisedException(ts))
				where = asStr(a.eval("ended(exc)")).goString()
				ends[where]++
			}
			got, before := asStr(a.eval("str(state(find))")).goString(), asStr(a.eval("before")).goString()
			switch where {
			case "":
				if got != c.after {
					t.Errorf("%s: %s, want %s", c.call, got, c.after)
				}
			case "<module>", "<lambda>", "call": // before the call or after it
				if got != c.after && got != before && got != c.inside {
					t.Errorf("%s, check %d, ended in %s: %s, want %s or %s", c.call, stop, where, got, before, c.after)
				}
			default:
				if got != c.inside {
					t.Errorf("%s, check %d, ended in %s: %s, want %s", c.call, stop, where, got, c.inside)
				}
			}
			a.run("cleans()")
			if checks < stop {
				break
			}
		}
		for _, where := range c.ends {
			if ends[where] == 0 {
				t.Errorf("%s: no interrupt in %s: %v", c.call, where, ends)
			}
		}
	}
}
