package vm

import (
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
	"weak"
)

// TestInterpreterDestroyedInCall destroys an interpreter while the arguments
// of a call in it are pickled, and while the shared values of a script are.
// CPython crashes.
func TestInterpreterDestroyedInCall(t *testing.T) {
	checkChild(t, interpLifePrologue+`
class P:
    def __reduce__(self):
        I.destroy(i)
        return int, (5,)
i = I.create()
print(step(I.call, i, print, (P(),)))
print(step(I.is_running, i))
print(len(I.list_all()))
`, `('InterpreterNotFoundError', 'unrecognized interpreter ID 1')
('InterpreterNotFoundError', 'unrecognized interpreter ID 1')
1
`, "", 0)
}

// TestInterpreterDestroyedByThreads destroys interpreters from several
// threads at once, with and without threads that run code in them. CPython
// crashes.
func TestInterpreterDestroyedByThreads(t *testing.T) {
	checkChild(t, interpLifePrologue+`
import collections
seen = collections.Counter()
def run(f, *args):
    r = step(f, *args)
    if r[0] == 'ok':
        seen[f.__name__] += 1
    elif r not in (('InterpreterNotFoundError', f'unrecognized interpreter ID {i}'), ('InterpreterError', 'interpreter running'),
                   ('InterpreterError', 'interpreter already running')):
        print(r)
for _ in range(15):
    i = I.create()
    for t in [th(lambda: run(I.destroy, i)) for _ in range(4)]:
        t.join()
print(seen['destroy'], len(I.list_all()))
for _ in range(15):
    i = I.create()
    for t in [th(lambda: run(I.exec, i, 'x = 1\nfor n in range(1000): x += n')) for _ in range(3)] + [th(lambda: run(I.destroy, i)) for _ in range(3)]:
        t.join()
    run(I.destroy, i)
print(seen['destroy'], len(I.list_all()))
`, "15 1\n30 1\n", "", 0)
}

// TestInterpreterUsedWhileItEnds uses an interpreter from another thread
// while its atexit functions run. CPython hangs.
func TestInterpreterUsedWhileItEnds(t *testing.T) {
	checkChild(t, interpLifePrologue+`
import os
r, w = os.pipe()
r2, w2 = os.pipe()
i = I.create()
print(step(I.exec, i, f'''
import atexit, os
def f():
    os.write({w}, b'x')
    os.read({r2}, 1)
atexit.register(f)
'''))
t = th(lambda: print(step(I.destroy, i)))
os.read(r, 1)
print(step(I.exec, i, 'print(1)'))
print(step(I.set___main___attrs, i, {'a': 1}))
print(step(I.call, i, len, ((),)))
print(step(I.destroy, i))
os.write(w2, b'x')
t.join()
print(len(I.list_all()))
`, `('ok', None)
('InterpreterNotFoundError', 'unrecognized interpreter ID 1')
('InterpreterNotFoundError', 'unrecognized interpreter ID 1')
('InterpreterNotFoundError', 'unrecognized interpreter ID 1')
('InterpreterNotFoundError', 'unrecognized interpreter ID 1')
('ok', None)
1
`, "", 0)
}

// TestInterpreterLastReferenceWhileItRuns drops the last reference to an
// interpreter from the code that runs in it, and from another thread
// meanwhile: it ends when the code has. CPython hangs.
func TestInterpreterLastReferenceWhileItRuns(t *testing.T) {
	checkChild(t, interpLifePrologue+`
import os
i = I.create(reqrefs=True)
I.incref(i)
print(step(I.exec, i, f'''
import _interpreters
_interpreters.decref({i})
print('goes on', flush=True)
'''))
print(step(I.is_running, i))
r, w = os.pipe()
r2, w2 = os.pipe()
i = I.create(reqrefs=True)
I.incref(i)
t = th(lambda: print(step(I.exec, i, f'''
import os
os.write({w}, b'x')
os.read({r2}, 1)
''')))
os.read(r, 1)
print(step(I.decref, i), step(I.is_running, i))
os.write(w2, b'x')
t.join()
print(step(I.is_running, i))
# One that is referred to again does not end.
i = I.create(reqrefs=True)
I.incref(i)
print(step(I.exec, i, f'''
import _interpreters
_interpreters.decref({i})
_interpreters.incref({i})
'''))
print(step(I.is_running, i), step(I.decref, i), step(I.is_running, i))
print(len(I.list_all()))
`, `goes on
('ok', None)
('InterpreterNotFoundError', 'unrecognized interpreter ID 1')
('ok', None) ('ok', True)
('ok', None)
('InterpreterNotFoundError', 'unrecognized interpreter ID 2')
('ok', None)
('ok', False) ('ok', None) ('InterpreterNotFoundError', 'unrecognized interpreter ID 3')
1
`, "", 0)
}

// TestInterpreterDestroyedAfterItRan destroys interpreters as soon as
// is_running() is false, while the thread that ran code in them may still
// clean up.
func TestInterpreterDestroyedAfterItRan(t *testing.T) {
	checkChild(t, interpLifePrologue+`
seen = set()
for _ in range(30):
    i = I.create()
    t = th(lambda: seen.add(step(I.exec, i, 'import time; time.sleep(.002)')))
    was = False
    while t.is_alive():
        now = I.is_running(i)
        if was and not now:
            break
        was = now
    seen.add(step(I.destroy, i))
    t.join()
print(seen, len(I.list_all()))
`, "{('ok', None)} 1\n", "", 0)
}

// TestInterpretersOfDaemonsAtExit ends a program whose daemon threads make,
// use and destroy interpreters, or are in the middle of the end of one.
func TestInterpretersOfDaemonsAtExit(t *testing.T) {
	const warning = "<sys>:0: RuntimeWarning: remaining subinterpreters; close them with Interpreter.close()\n"
	for round := range 5 {
		stdout, stderr, status := runOrochiChild(t, interpLifePrologue+`
made = threading.Semaphore(0)
def f():
    while True:
        i = step(I.create)
        if i[0] != 'ok':
            break
        made.release()
        i = i[1]
        step(I.exec, i, 'x = 1')
        step(I.destroy, i)
for _ in range(3):
    th(f, daemon=True)
for _ in range(`+strconv.Itoa(3+4*round)+`):
    made.acquire()
print('main ends')
`)
		if stdout != "main ends\n" || stderr != "" && stderr != warning || status != 0 {
			t.Fatalf("status %d\nstdout:\n%s\nstderr:\n%.3000s", status, stdout, stderr)
		}
	}
	// The function of atexit goes on once the finalization of the main interpreter
	// has warned of the other one, and sleeps then, so that a finalization that does
	// not wait for its end is over before it prints.
	checkChild(t, interpLifePrologue+`
import os, warnings
r, w = os.pipe()
warned, warns = os.pipe()
show = warnings.showwarning
def showwarning(*args, **kwargs):
    show(*args, **kwargs)
    os.write(warns, b'x')
warnings.showwarning = showwarning
i = I.create()
print(step(I.exec, i, f'''
import atexit, os, time
def f():
    os.write({w}, b'x')
    os.read({warned}, 1)
    time.sleep(0.2)
    print('atexit', flush=True)
atexit.register(f)
'''))
th(lambda: I.destroy(i), daemon=True)
os.read(r, 1)
print('main ends', flush=True)
`, "('ok', None)\nmain ends\natexit\n", warning, 0)
}

// TestInterpreterEndOrder checks the order between the end of an
// interpreter and the threads that use it (interplife.go).
func TestInterpreterEndOrder(t *testing.T) {
	main, _ := newSubinterpRun(t)
	runtime := main.interp.runtime
	sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
	interp := sub.interp
	if interp.starting.Load() || !_PyInterpreterState_IsReady(interp) {
		t.Error("a new interpreter is not ready")
	}
	interp.starting.Store(true)
	if _PyInterpreterState_IsReady(interp) {
		t.Error("an interpreter that is being made is ready")
	}
	if got := interp_begin_end(interp); got != interpStarting {
		t.Errorf("interp_begin_end of an interpreter that is being made: %d", got)
	}
	interp.starting.Store(false)
	Py_EndInterpreter(sub)
	if got := interp_begin_end(interp); got != interpEnding {
		t.Errorf("interp_begin_end of an interpreter that has ended: %d", got)
	}
	_PyThreadState_Attach(main)
	if interp_begin_session(main, interp) {
		t.Error("a session in an interpreter that has ended")
	}
	PyErr_Clear(main)

	// The one that ends it waits for a session whose code has ended, until its
	// Run is cancelled, but not for one that runs code.
	sub = newSubinterp(t, main, _PyInterpreterConfig_INIT())
	interp = sub.interp
	_PyThreadState_Swap(runtime, sub, main)
	if !interp_begin_session(main, interp) || interp_begin_end(interp) != interpInSession {
		t.Fatal("no session")
	}
	if got := interp_wait_leaving(main, interp); got != 0 {
		t.Errorf("interp_wait_leaving with a session that runs code: %d", got)
	}
	interp_leave_session(interp)
	main.cancel = &ThreadCancel{ts: main}
	main.cancel.stage.Store(cancelHard)
	if got := interp_wait_leaving(main, interp); got != -1 || !PyErr_ExceptionMatches(main, PyExc_KeyboardInterrupt) {
		t.Errorf("interp_wait_leaving when the Run is cancelled: %d", got)
	}
	main.cancel = nil
	PyErr_Clear(main)
	go func() {
		time.Sleep(20 * time.Millisecond)
		interp_end_session(interp)
	}()
	if got := interp_wait_leaving(main, interp); got != 1 || interp.sessions != 0 || interp.leaving != 0 {
		t.Errorf("interp_wait_leaving with a session that has ended: %d", got)
	}
	_PyThreadState_Swap(runtime, main, sub)
	Py_EndInterpreter(sub)
	_PyThreadState_Attach(main)

	// The finalization waits for one that is being made.
	_PyThreadState_Detach(main)
	if !interp_begin_making(main) {
		t.Fatal("interp_begin_making fails")
	}
	done := make(chan *Interpreter)
	go func() { done <- interp_next_to_finalize(main) }()
	select {
	case <-done:
		t.Error("interp_next_to_finalize does not wait")
	case <-time.After(20 * time.Millisecond):
		interp_end_making(runtime)
		if got := <-done; got != nil {
			t.Error("interp_next_to_finalize returns an interpreter that has ended")
		}
	}
	_PyThreadState_Attach(main)

	// Another thread makes none once the finalization ends them.
	runtime.interpreters.onlyMaker = main.threadId + 1
	if interp_begin_making(main) || !PyErr_ExceptionMatches(main, PyExc_PythonFinalizationError) {
		t.Error("a thread makes an interpreter while the main one is finalized")
	}
	PyErr_Clear(main)
	runtime.interpreters.onlyMaker = 0
}

// TestOpenInterps checks that an interpreter leaves openInterps when it ends, in
// each of the ways in which one can, and that a collection has nothing to tell
// it from then on (see openInterps).
func TestOpenInterps(t *testing.T) {
	check := func(what string, wi weak.Pointer[Interpreter], want bool) {
		t.Helper()
		if got := interp_is_open(wi); got != want {
			t.Errorf("%s: open: %v", what, got)
		}
		if interp := wi.Value(); interp != nil {
			seen := &interp.gc.weakrefGC
			made := seen.made.Add(1)
			frameSweepCycle(&frameSweepSentinel{interp: wi})
			if told := seen.cycle.Load() == made; told != want {
				t.Errorf("%s: a collection tells it: %v", what, told)
			}
		}
	}
	main, _ := newSubinterpRun(t)
	mainPointer := interpreterWeakPointer(main.interp)
	sub := newSubinterp(t, main, _PyInterpreterConfig_INIT())
	subPointer := interpreterWeakPointer(sub.interp)
	check("the main interpreter", mainPointer, true)
	check("a subinterpreter", subPointer, true)
	Py_EndInterpreter(sub)
	PyEval_RestoreThread(main)
	check("the subinterpreter after its end", subPointer, false)
	check("the main interpreter after that", mainPointer, true)
	Py_FinalizeEx(main)
	check("the main interpreter after its end", mainPointer, false)
	runtime.KeepAlive(sub)
	runtime.KeepAlive(main)

	// What the host does after a start that failed.
	ts := newTestThreadState(t)
	abandoned := interpreterWeakPointer(ts.interp)
	PyInterpreterState_EndOnFault(ts.interp)
	check("an interpreter whose start will fail", abandoned, true)
	PyRuntime_Abandon(ts)
	check("the interpreter whose start failed", abandoned, false)
	runtime.KeepAlive(ts)

	dropped := interp_opens(alloc_interpreter())
	for start := time.Now(); interp_is_open(dropped); runtime.GC() {
		if time.Since(start) > time.Minute {
			t.Fatal("an interpreter that nothing refers to is still in openInterps")
		}
	}
}

// TestEndedInterpreterIsFreed checks that the next collections free an
// interpreter that has ended, whatever the process does for the others during
// them: when a weak pointer is read while Go marks the heap, it keeps what it
// points to. The test has data that take a while to mark.
func TestEndedInterpreterIsFreed(t *testing.T) {
	type node struct {
		next *node
		data [3]int
	}
	var data *node
	for range 1 << 20 {
		data = &node{next: data}
	}
	var freed atomic.Bool
	ended := func() weak.Pointer[Interpreter] {
		ts := newInitializedThreadState(t)
		if sqliteEndRelease != nil {
			if e := subinterpExec(ts, "import sqlite3\nsqlite3.connect(':memory:').close()"); e != "" {
				t.Fatal(e)
			}
		}
		runtime.AddCleanup(ts.interp, func(int) { freed.Store(true) }, 0)
		Py_FinalizeEx(ts)
		return interpreterWeakPointer(ts.interp)
	}()
	other := newInitializedThreadState(t)
	PyEval_SaveThread(other)
	var stop atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for !stop.Load() {
			interp_ends(interp_opens(alloc_interpreter()))
			mem_near()
			frameSweepCycle(&frameSweepSentinel{interp: ended})
			if sqliteEndRelease != nil {
				sqliteEndRelease(other.interp.runtime, other)
			}
			time.Sleep(20 * time.Microsecond)
		}
	}()
	collections := 0
	for ; !freed.Load() && collections < 20; collections++ {
		runtime.GC()
		waitGoFinalizers(time.Minute)
	}
	stop.Store(true)
	<-done
	if !freed.Load() {
		t.Errorf("an interpreter that has ended is still in memory after %d collections", collections)
	}
	runtime.KeepAlive(data)
	PyEval_RestoreThread(other)
	Py_FinalizeEx(other)
}
