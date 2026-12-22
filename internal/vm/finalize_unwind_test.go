package vm

import (
	"runtime"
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
	gcUnwind.base.Store(0)
	gcUnwind.Unlock()
	t.Cleanup(func() {
		gcUnwind.Lock()
		unwindMin = oldMin
		gcUnwind.run.Store(oldRun)
		gcUnwind.base.Store(oldBase)
		gcUnwind.Unlock()
	})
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
	for _, levels := range []string{"1", "2", "7"} {
		if err := g.run(g.ts, "Node.dels = 0\nmake("+levels+")\nn = "+levels+"\n"); err != "" {
			t.Fatal(err)
		}
		gcUnwind.base.Store(0)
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
		gcUnwind.base.Store(0)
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
	run.collect(true)
	if len(r.interps) != 1 || fs.finalizerQueueLen() == 0 {
		t.Fatalf("%d interpreters, %d entries", len(r.interps), fs.finalizerQueueLen())
	}
	deadline := time.Now().Add(60 * time.Second)
	for gcUnwind.run.Load() != nil {
		if time.Now().After(deadline) {
			t.Fatal("the unwinding waits for the interpreter")
		}
		time.Sleep(time.Millisecond)
	}
	next := &unwindRun{}
	next.newRound()
	gcUnwind.run.Store(next)
	fs.unwindDue = false
	runPendingFinalizers(g.ts)
	if gcUnwind.run.Load() != next || r.waiting != 0 {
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
