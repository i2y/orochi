package vm

import (
	"bytes"
	"math"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// unwindTest makes every collection of Go's that queues finalizers start an
// unwinding, whatever the size of the heap is.
func unwindTest(t *testing.T) {
	t.Helper()
	runtime.GC()
	gcUnwind.Lock()
	oldMin, oldBase, oldRun := unwindMin, gcUnwind.base.Load(), gcUnwind.run.Load()
	unwindMin = 1
	gcUnwind.run.Store(nil)
	gcUnwind.Unlock()
	unwindAgain()
	t.Cleanup(func() {
		gcUnwind.Lock()
		unwindMin = oldMin
		gcUnwind.run.Store(oldRun)
		gcUnwind.base.Store(oldBase)
		gcUnwind.Unlock()
	})
}

// noUnwinding makes no unwinding start during the test, and waits for the end of
// one that runs.
func noUnwinding(t *testing.T) {
	t.Helper()
	gcUnwind.Lock()
	old := unwindMin
	unwindMin = math.MaxUint64
	gcUnwind.Unlock()
	t.Cleanup(func() {
		gcUnwind.Lock()
		unwindMin = old
		gcUnwind.Unlock()
	})
	if !comesTrue(func() bool { return gcUnwind.run.Load() == nil }) {
		t.Fatal("the unwinding does not end")
	}
}

// unwindAgain makes the next one start whatever the last one left.
func unwindAgain() {
	gcUnwind.Lock()
	gcUnwind.base.Store(0)
	gcUnwind.used = 0
	gcUnwind.Unlock()
}

// left returns the number of the interpreters that r waits for.
func (r *unwindRound) left() int {
	gcUnwind.Lock()
	defer gcUnwind.Unlock()
	return len(r.interps)
}

// unwindSettle runs a collection of Go's and Python code until the unwinding
// that it starts has ended, twice, as the frames that have returned can hold an
// object in the first one. It returns the number of the unwindings'
// collections.
func (g *gilTest) unwindSettle() int64 {
	g.t.Helper()
	before := gcUnwind.collections.Load()
	g.unwindOnce()
	g.unwindOnce()
	return gcUnwind.collections.Load() - before
}

// unwindOnce is one round of unwindSettle.
func (g *gilTest) unwindOnce() {
	g.t.Helper()
	runtime.GC()
	deadline := time.Now().Add(60 * time.Second)
	for quiet := 0; quiet < 20; {
		if time.Now().After(deadline) {
			g.t.Fatal("the unwinding has not ended")
		}
		if err := g.run(g.ts, "import time\nfor i in range(100): pass\ntime.sleep(0.001)\n"); err != "" {
			g.t.Fatal(err)
		}
		if gcUnwind.run.Load() == nil && g.ts.interp.fin.finalizerQueueLen() == 0 {
			quiet++
		} else {
			quiet = 0
		}
	}
}

// TestUnwindingFreesChains: the finalizers of a chain of objects all run after
// the first collection that finds it, and the unwinding ends with the chain.
func TestUnwindingFreesChains(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
class Node:
    dels = 0
    def __init__(self, next): self.next = next
    def __del__(self): Node.dels += 1
def make(n):
    x = None
    for _ in range(n): x = Node(x)
`); err != "" {
		t.Fatal(err)
	}
	g.unwindSettle()
	unwindTest(t)
	for _, levels := range []string{"1", "2", "7", "20"} {
		if err := g.run(g.ts, "Node.dels = 0\nmake("+levels+")\nn = "+levels+"\n"); err != "" {
			t.Fatal(err)
		}
		unwindAgain()
		rounds := g.unwindSettle()
		if err := g.run(g.ts, "assert Node.dels == n, Node.dels"); err != "" {
			t.Errorf("%s levels: %s", levels, err)
		}
		if n, _ := PyLong_AsLongAndOverflow(g.get("n")); rounds < n || rounds > n+4 {
			t.Errorf("%s levels: %d collections", levels, rounds)
		}
	}
}

// TestUnwindingEndsWithNewObjects: an unwinding is over when what was garbage
// at its start is gone. A finalizer that makes the next object with a
// finalizer, or that makes its own object live again, does not keep it going.
func TestUnwindingEndsWithNewObjects(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
class Next:
    dels = 0
    def __del__(self):
        Next.dels += 1
        if Next.dels < 10_000: Next()
class Back:
    dels = 0
    kept = []
    def __del__(self):
        Back.dels += 1
        self.kept.append(self)
`); err != "" {
		t.Fatal(err)
	}
	g.unwindSettle()
	unwindTest(t)
	for _, name := range []string{"Next", "Back"} {
		if err := g.run(g.ts, name+"()"); err != "" {
			t.Fatal(err)
		}
		unwindAgain()
		if rounds := g.unwindSettle(); rounds < 1 || rounds > 6 {
			t.Errorf("%s: %d collections", name, rounds)
		}
	}
	if err := g.run(g.ts, `
assert 1 <= Next.dels <= 12, Next.dels
Back.kept.clear()
`); err != "" {
		t.Error(err)
	}
	g.unwindSettle()
	if err := g.run(g.ts, "assert Back.dels == 1 and not Back.kept, Back.dels"); err != "" {
		t.Error(err)
	}
}

// TestUnwindingOnePerProcess: while an unwinding runs, no other one starts.
func TestUnwindingOnePerProcess(t *testing.T) {
	g := newGILTest(t)
	g.unwindSettle()
	unwindTest(t)
	other := &unwindRun{}
	other.newRound()
	gcUnwind.run.Store(other)
	before := gcUnwind.collections.Load()
	g.ts.interp.fin.unwindIfGrown(g.ts)
	if gcUnwind.run.Load() != other || gcUnwind.collections.Load() != before {
		t.Error("a second unwinding has started")
	}
	gcUnwind.run.Store(nil)
	g.ts.interp.fin.unwindIfGrown(g.ts)
	if gcUnwind.collections.Load() == before {
		t.Error("no unwinding has started")
	}
	g.unwindSettle()
}

// TestUnwindingGoesOnWithoutIdleInterpreter: an interpreter that does not run
// its finalizers holds the unwinding up for a short time only, and one that runs
// them later does not disturb it.
func TestUnwindingGoesOnWithoutIdleInterpreter(t *testing.T) {
	g := newGILTest(t)
	g.unwindSettle()
	unwindTest(t)
	fs := &g.ts.interp.fin
	run := &unwindRun{}
	run.newRound()
	gcUnwind.run.Store(run)
	unwindQueued(g.ts.interp)
	r := run.round
	start := time.Now()
	run.collect(true)
	// On a busy machine it may have gone on already.
	if n := r.left(); n != 1 && time.Since(start) < unwindIdle || fs.finalizerQueueLen() == 0 {
		t.Fatalf("%d interpreters, %d entries", n, fs.finalizerQueueLen())
	}
	deadline := time.Now().Add(60 * time.Second)
	for gcUnwind.run.Load() != nil {
		if time.Now().After(deadline) {
			t.Fatal("the unwinding waits for the interpreter")
		}
		time.Sleep(time.Millisecond)
	}
	if base := gcUnwind.base.Load(); base != 0 {
		t.Errorf("the garbage of the idle interpreter is part of the base, %d", base)
	}
	next := &unwindRun{}
	next.newRound()
	gcUnwind.run.Store(next)
	fs.unwindDue = false
	runPendingFinalizers(g.ts)
	if gcUnwind.run.Load() != next || r.left() != 0 {
		t.Error("the late interpreter ended another unwinding")
	}
	gcUnwind.run.Store(nil)
	g.unwindSettle()
}

// TestUnwindingBaseGoesDown: a collection that finds a smaller heap than the
// last unwinding left makes that the base.
func TestUnwindingBaseGoesDown(t *testing.T) {
	g := newGILTest(t)
	g.unwindSettle()
	unwindTest(t)
	gcUnwind.base.Store(1 << 50)
	g.unwindSettle()
	if base := gcUnwind.base.Load(); base == 0 || base == 1<<50 {
		t.Errorf("the base is %d", base)
	}
}

// TestUnwindingAfterYield: runFinalizerQueue goes on with what it has left for a
// signal handler, and starts the unwinding then.
func TestUnwindingAfterYield(t *testing.T) {
	g := newGILTest(t)
	g.unwindSettle()
	unwindTest(t)
	fs := &g.ts.interp.fin
	fs.unwindDue = true // a finalizer ran before the queue was given up
	fs.enqueue(g.ts.interp, finQueued{seq: 1, action: func(*ThreadState) {}})
	before := gcUnwind.collections.Load()
	runFinalizerQueue(g.ts, true)
	if n := gcUnwind.collections.Load() - before; n != 1 || fs.unwindDue {
		t.Errorf("%d collections, due %v", n, fs.unwindDue)
	}
	g.unwindSettle()
}

// TestUnwindingWaitsForBusyInterpreter: an interpreter that has many finalizers
// to run is not taken for an idle one.
func TestUnwindingWaitsForBusyInterpreter(t *testing.T) {
	g := newGILTest(t)
	g.unwindSettle()
	unwindTest(t)
	run := &unwindRun{}
	run.newRound()
	r := run.round
	r.collecting, r.interps = false, []*Interpreter{g.ts.interp}
	r.look()
	gcUnwind.run.Store(run)
	g.ts.interp.fin.unwindFinalized(1)
	start := time.Now()
	r.goOnWithout()
	if gcUnwind.run.Load() != run && time.Since(start) < unwindIdle {
		t.Error("the unwinding has gone on without the interpreter")
	}
	for deadline := time.Now().Add(60 * time.Second); gcUnwind.run.Load() == run; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the unwinding waits for an interpreter that runs no finalizers")
		}
	}
	g.unwindSettle()
}

// TestUnwindingEndsWithDroppedObjects: a program that drops old objects all the
// time does not keep an unwinding going: what each collection finds is little
// next to what the one before the unwinding found.
func TestUnwindingEndsWithDroppedObjects(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import time
class Old:
    def __del__(self): pass
pool = [Old() for _ in range(20_000)]
def drop(n):
    for _ in range(n): pool.pop()
`); err != "" {
		t.Fatal(err)
	}
	g.unwindSettle()
	unwindTest(t)
	if err := g.run(g.ts, "drop(2000)"); err != "" {
		t.Fatal(err)
	}
	before := gcUnwind.collections.Load()
	runtime.GC()
	for deadline := time.Now().Add(60 * time.Second); gcUnwind.run.Load() != nil || gcUnwind.collections.Load() == before; {
		if time.Now().After(deadline) {
			t.Fatal("the unwinding has not ended")
		}
		if err := g.run(g.ts, "if len(pool) > 10: drop(1)\nfor i in range(100): pass\ntime.sleep(0.001)\n"); err != "" {
			t.Fatal(err)
		}
	}
	if n := gcUnwind.collections.Load() - before; n > unwindPatience+2 {
		t.Errorf("%d collections", n)
	}
	if err := g.run(g.ts, "assert len(pool) > 10, len(pool)"); err != "" {
		t.Error(err)
	}
	g.unwindSettle()
}

// TestUnwindingWaitLetsOthersRun: after a collection that a thread has waited
// for with the GIL, it runs other things before the finalizers that it queued.
func TestUnwindingWaitLetsOthersRun(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
class Node:
    dels = 0
    def __del__(self): Node.dels += 1
def make():
    for _ in range(100): Node()
`); err != "" {
		t.Fatal(err)
	}
	g.unwindSettle()
	unwindTest(t)
	fs := &g.ts.interp.fin
	if err := g.run(g.ts, "make()"); err != "" {
		t.Fatal(err)
	}
	run := &unwindRun{until: unwindPatience} // of a heap that has grown since
	run.newRound()
	r := run.round
	r.collecting, r.interps = false, []*Interpreter{g.ts.interp}
	run.low = 1 << 62
	run.found.Store(1)
	gcUnwind.run.Store(run)
	before := gcUnwind.collections.Load()
	fs.enqueue(g.ts.interp, finQueued{seq: 1 << 62, unwound: r})
	runFinalizerQueue(g.ts, true)
	if n := gcUnwind.collections.Load() - before; n != 1 {
		t.Errorf("%d collections", n)
	}
	if fs.finalizerQueueLen() == 0 || !_Py_eval_breaker_bit_is_set(g.ts, _PY_GC_SCHEDULED_BIT) {
		t.Error("the finalizers do not wait for the next check")
	}
	if err := g.run(g.ts, "for i in range(100): pass\nassert Node.dels, Node.dels"); err != "" {
		t.Error(err)
	}
	g.unwindSettle()
}

// TestUnwindingOfInterpretersThatEnd: interpreters that make garbage and end,
// also during an unwinding, neither stop the unwindings nor race with them, and
// an interpreter that goes on does not keep them alive.
func TestUnwindingOfInterpretersThatEnd(t *testing.T) {
	g := newGILTest(t)
	g.unwindSettle()
	unwindTest(t)
	const program = `
import time
class Node:
    def __init__(self, next): self.next = next
    def __del__(self): pass
for i in range(300):
    Node(Node(Node(bytearray(20_000))))
    if not i % 30: time.sleep(0.001)
`
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 3 {
				h := &gilTest{t: t}
				var config PyConfig
				PyConfig_InitIsolatedConfig(&config)
				config.Stdin, config.Stdout, config.Stderr = strings.NewReader(""), &bytes.Buffer{}, &h.stderr
				config.WriteBytecode = 0
				ts, status := Py_InitializeFromConfig(&config)
				if _PyStatus_EXCEPTION(status) {
					t.Errorf("start-up: %s: %s", status.Func, status.ErrMsg)
					return
				}
				h.ts, h.globals = ts, PyDict_New()
				if err := h.run(ts, program); err != "" {
					t.Error(err)
				}
				Py_FinalizeEx(ts)
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
			unwindAgain()
			if err := g.run(g.ts, program); err != "" {
				t.Error(err)
				running = false
			}
		}
	}
	<-done
	g.unwindSettle()
	if run := g.ts.interp.fin.unwind; run != nil && run.round.left() != 0 {
		t.Error("the last unwinding holds interpreters")
	}
}

// TestUnwindingOfHeapInUse: after an unwinding that made the heap little smaller,
// no other one starts for a while unless the heap gets larger.
func TestUnwindingOfHeapInUse(t *testing.T) {
	g := newGILTest(t)
	g.unwindSettle()
	unwindTest(t)
	started := func() bool {
		gcUnwind.base.Store(0)
		before := gcUnwind.collections.Load()
		g.ts.interp.fin.unwindIfGrown(g.ts)
		n := gcUnwind.collections.Load() - before
		for gcUnwind.run.Load() != nil {
			time.Sleep(time.Millisecond)
		}
		return n != 0 || gcUnwind.collections.Load() != before
	}
	began := time.Now()
	if !started() {
		t.Fatal("no unwinding has started")
	}
	gcUnwind.Lock()
	used, next := gcUnwind.used, gcUnwind.next
	gcUnwind.next = time.Now().Add(time.Hour)
	gcUnwind.Unlock()
	if used == 0 || !next.After(began) {
		t.Errorf("%d bytes in use, for %v", used, next.Sub(began))
	}
	if started() {
		t.Error("an unwinding of the same heap has started")
	}
	gcUnwind.Lock()
	gcUnwind.used /= 2
	gcUnwind.Unlock()
	if !started() {
		t.Error("no unwinding of a larger heap has started")
	}
	gcUnwind.Lock()
	gcUnwind.next = time.Now()
	gcUnwind.Unlock()
	if !started() {
		t.Error("no later unwinding has started")
	}
	// The heap in use goes.
	gcUnwind.Lock()
	gcUnwind.base.Store(0) // no collection of Go's looks
	gcUnwind.used, gcUnwind.next = 4*liveHeap(), time.Now().Add(time.Hour)
	gcUnwind.Unlock()
	if started() {
		t.Error("an unwinding of a smaller heap has started")
	}
	gcUnwind.base.Store(liveHeap())
	unwindCycle()
	if !started() {
		t.Error("no unwinding has started after the heap in use has gone")
	}
	g.unwindSettle()

	// One that made the heap a quarter smaller has found garbage: the next one
	// is not held back. One that took a second holds it back for 50 s.
	live := liveHeap()
	for _, start := range []uint64{live, live + live/3} {
		gcUnwind.Lock()
		now := time.Now()
		run := &unwindRun{start: start, low: start, goal: start, until: unwindPatience, rounds: 1, began: now.Add(-time.Second)}
		gcUnwind.run.Store(run)
		run.next(true)
		used, held := gcUnwind.used, gcUnwind.next.Sub(now)
		gcUnwind.Unlock()
		if used != 0 && held < unwindCost*time.Second {
			t.Errorf("the next unwinding is held back for %v", held)
		}
		if (used != 0) != (start == live) {
			t.Errorf("%d bytes in use after an unwinding from %d to %d bytes", used, start, live)
		}
	}
	unwindAgain()
}
