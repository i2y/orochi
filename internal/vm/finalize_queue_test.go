//go:build darwin || linux

package vm

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// usesStream gives the interpreter another thread that is finalizing o, as far as the
// other threads can see, until the function that it returns is called.
func (g *gilTest) usesStream(o *Object) (end func()) {
	other := _PyThreadState_New(g.ts.interp, _PyThreadState_WHENCE_THREADING)
	other.finalizing = &finalizerCall{o: o}
	fs := &g.ts.interp.fin
	fs.active++
	return func() {
		fs.active--
		other.finalizing = nil
		PyThreadState_Clear(other)
		PyThreadState_Delete(other)
	}
}

// nothingWaits takes the scheduled collection off the thread of g and empties the
// queue of the finalizers.
func (g *gilTest) nothingWaits() {
	g.t.Helper()
	waitGoFinalizers(time.Minute)
	runPendingFinalizers(g.ts)
	if n := g.ts.interp.fin.finalizerQueueLen(); n != 0 {
		g.t.Fatalf("%d finalizers wait", n)
	}
	_Py_unset_eval_breaker_bit(g.ts, _PY_GC_SCHEDULED_BIT)
}

// TestFinalizerQueueStreamInUse: a pass over the queue leaves two file objects over a
// stream that another thread uses. It ends though something else takes the first one
// off the queue meanwhile, and what Go queues later schedules a run again.
func TestFinalizerQueueStreamInUse(t *testing.T) {
	g := newGILTest(t)
	g.must(`
import io, os
r, w = os.pipe(); raw = io.FileIO(w, "w")
used, first, second = [io.BufferedWriter(raw) for _ in range(3)]
`)
	g.nothingWaits()
	fs := &g.ts.interp.fin
	first, second := g.get("first").O, g.get("second").O
	end := g.usesStream(g.get("used").O)
	ran := 0
	fs.enqueue(g.ts.interp, finQueued{o: first, seq: 1 << 60})
	fs.enqueue(g.ts.interp, finQueued{seq: 1<<60 + 1, runs: actionNative, action: func(ts *ThreadState) {
		ran++
		fs.runQueueWhere(ts, func(*finQueued) bool { return false }, nil) // only sorts
		for i := range fs.batch {
			if fs.batch[i].o == first {
				fs.mu.Lock()
				fs.take(i)
				fs.mu.Unlock()
				return
			}
		}
		t.Error("the first file object does not wait")
	}})
	fs.enqueue(g.ts.interp, finQueued{o: second, seq: 1<<60 + 2})
	returns(t, func() { runFinalizerQueue(g.ts, true) })
	if n := fs.finalizerQueueLen(); ran != 1 || n != 1 {
		t.Errorf("%d actions ran, %d entries wait, want 1 and 1", ran, n)
	}
	_Py_unset_eval_breaker_bit(g.ts, _PY_GC_SCHEDULED_BIT)
	fs.enqueue(g.ts.interp, finQueued{seq: 1<<60 + 3, runs: actionNative, action: func(*ThreadState) { ran++ }})
	if !_Py_eval_breaker_bit_is_set(g.ts, _PY_GC_SCHEDULED_BIT) {
		t.Error("a finalizer that comes while one waits for a stream schedules no run")
	}
	runFinalizerQueue(g.ts, true)
	if ran != 2 || isFinalizedObject(Value{O: second}) {
		t.Errorf("%d actions ran, the second file object is finalized: %v", ran, isFinalizedObject(Value{O: second}))
	}
	end()
	runPendingFinalizers(g.ts)
	if n := fs.finalizerQueueLen(); n != 0 || !isFinalizedObject(Value{O: second}) {
		t.Errorf("%d entries wait after the stream is free", n)
	}
	g.must("assert raw.closed; os.close(r)")
}

// TestFinalizerQueueHoles: the queue does not keep the places of the finalizers that
// other threads have run while one in Python code waits for a slow one before it.
func TestFinalizerQueueHoles(t *testing.T) {
	g := newGILTest(t)
	g.nothingWaits()
	fs := &g.ts.interp.fin
	var order []int
	longest, ran := 0, 0
	add := func(seq uint64, runs actionKind, f func(ts *ThreadState)) {
		fs.enqueue(g.ts.interp, finQueued{seq: seq, runs: runs, action: f})
	}
	add(1<<60, actionPython, func(ts *ThreadState) {
		order = append(order, 0)
		for i := range 10000 {
			add(1<<61+uint64(i), actionNative, func(*ThreadState) { ran++ })
			if i%10 == 0 {
				fs.runQueueNative(ts)
			}
			longest = max(longest, len(fs.batch))
		}
	})
	for i := range 3 {
		add(1<<60+1+uint64(i), actionPython, func(*ThreadState) { order = append(order, i+1) })
	}
	runPendingFinalizers(g.ts)
	if ran != 10000 || len(order) != 4 || order[0] != 0 || order[1] != 1 || order[2] != 2 || order[3] != 3 {
		t.Errorf("%d native finalizers ran, those in Python code in the order %v", ran, order)
	}
	if n := fs.finalizerQueueLen(); n != 0 || longest > 1000 {
		t.Errorf("%d entries wait, and the queue had %d places for 13 at most", n, longest)
	}
}

// TestFinalizerQueueNobodyElse: a thread that has run a slow finalizer for another
// thread runs the next one too when no other thread wants to run. That thread waits
// for what the next one does, and this one for its end.
func TestFinalizerQueueNobodyElse(t *testing.T) {
	g := newGILTest(t)
	g.goCollects()
	src := `
import threading, time
objs, made, done = [], threading.Event(), threading.Event()
class Slow:
    def __del__(self): time.sleep(0.03)
class Sets:
    def __del__(self): done.set()
def work():
    objs.extend([Slow(), Sets()]); made.set(); done.wait()
thread = threading.Thread(target=work); thread.start(); made.wait()
objs.clear(); collected()
thread.join()
`
	returns(t, func() {
		if err := g.run(g.ts, src); err != "" {
			t.Error(err)
		}
	})
}

// TestFinalizerQueueDaemonStuck: at the end of the interpreter a daemon thread is in a
// finalizer, or in the callback of a weak reference, that does not end. What waits
// behind it runs all the same: a dropped file has its data, a __del__ and a callback
// are called.
func TestFinalizerQueueDaemonStuck(t *testing.T) {
	for name, stuck := range map[string]string{"finalizer": `
class Stuck:
    def __del__(self): stop()
def drop(): Stuck()
`, "callback": `
class O: pass
refs = []
def drop(): refs.append(weakref.ref(O(), lambda r: stop()))
`} {
		t.Run(name, func(t *testing.T) {
			g := newGILTest(t)
			dir := t.TempDir()
			if PyDict_SetItemString(g.ts, g.globals, "dir", PyUnicode_FromString(dir)) < 0 {
				t.Fatal(formatExceptionForPanic(g.ts))
			}
			g.goCollects()
			g.must(`
import gc, os, threading, weakref
main, inside, never = threading.get_ident(), threading.Event(), threading.Lock()
never.acquire()
def stop():
    if threading.get_ident() != main: inside.set(); never.acquire()
def write(name): os.close(os.open(os.path.join(dir, name), os.O_CREAT | os.O_WRONLY))
` + stuck + `
class D:
    def __init__(self, name): self.name = name
    def __del__(self): write(self.name)
made = []
def run():
    made.append(D("of the thread"))
    # The main thread may run the first ones.
    while not inside.is_set(): drop(); gc.collect()
threading.Thread(target=run, daemon=True).start(); inside.wait()
class R: pass
def leave():
    open(os.path.join(dir, "file"), "w").write("data"); D("del"); made.clear()
    return weakref.ref(R(), lambda r: write("callback"))
kept = leave(); collected()
`)
			returns(t, func() { Py_FinalizeEx(g.ts) })
			if data, err := os.ReadFile(filepath.Join(dir, "file")); string(data) != "data" {
				t.Errorf("the dropped file has %q, %v", data, err)
			}
			for _, name := range []string{"del", "of the thread", "callback"} {
				if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
					t.Errorf("%s was not called", name)
				}
			}
		})
	}
}
