// Dropped objects that something waits for while the program waits too.
//
// CPython closes a socket or a pipe with its last reference, and who waits at
// the other end goes on: a thread of the same program, or another process.
// Here nothing would happen as long as all threads wait, for Go collects as a
// program allocates memory. So a moment after the program made a socket, a
// file object that writes or a cursor of sqlite3 with a lock, and after a
// thread ran while one of them was open, a goroutine looks whether all threads
// wait. Then it collects garbage once, without the GIL, and closes what Go has
// found. It runs no Python code for that (finalizerState.runQueueNative):
// other finalizers wait for a thread of the program. Its collections have a
// budget of CPU time of their own, which the interpreters of the process
// share, as those that wait are not limited by the processors. A program that
// closes what it opens has none.

package vm

import (
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// idleDelay is the time after which idleCollector looks at the threads.
	idleDelay = 50 * time.Millisecond
	idleBurst = 20 * time.Millisecond
	idleShare = 50 // a fiftieth
)

// idleBudget bounds the collections of all idleCollectors.
var idleBudget struct {
	mu sync.Mutex
	collectBudget
}

// idleCollector is the part of finalizerState that this file uses.
type idleCollector struct {
	// armed is set while a timer runs, and watch while there is an object that
	// the threads may drop.
	armed, watch atomic.Bool

	// mu guards the next two, and cond waits for the end of tick.
	mu               sync.Mutex
	cond             sync.Cond
	running, stopped bool

	// seq is the number of the newest object of the registry that a collection
	// of this file has seen. The GIL guards it.
	seq uint64
}

// active is called when ts takes the GIL.
func (c *idleCollector) active(ts *ThreadState) {
	if c.watch.Load() && !ts.idleCollector {
		c.arm(ts.interp, idleDelay)
	}
}

// arm starts the timer, if it does not run.
func (c *idleCollector) arm(interp *Interpreter, delay time.Duration) {
	if c.armed.Load() || c.armed.Swap(true) {
		return
	}
	wi := interpreterWeakPointer(interp)
	time.AfterFunc(delay, func() {
		if interp := wi.Value(); interp != nil {
			interp.fin.idle.tick(interp, delay)
		}
	})
}

// tick is what the timer calls after delay.
func (c *idleCollector) tick(interp *Interpreter, delay time.Duration) {
	c.mu.Lock()
	if c.stopped {
		// armed stays set.
		c.mu.Unlock()
		return
	}
	c.running = true
	c.mu.Unlock()
	c.armed.Store(false)
	if interp.ceval.gil.locked.Load() != 0 {
		// A thread runs. The longer they do, the less often this looks.
		c.arm(interp, min(2*delay, time.Second))
	} else {
		c.run(interp)
	}
	c.mu.Lock()
	c.running = false
	if c.cond.L != nil {
		c.cond.Broadcast()
	}
	c.mu.Unlock()
}

// run closes what the program dropped.
func (c *idleCollector) run(interp *Interpreter) {
	collect := false
	c.attached(interp, func(ts *ThreadState) {
		interp.fin.runQueueNative(ts)
		c.watch.Store(idleDropped(ts))
		if !c.watch.Load() {
			return
		}
		idleBudget.mu.Lock()
		collect = idleBudget.allows(idleBurst, idleShare)
		idleBudget.mu.Unlock()
		if !collect {
			c.arm(interp, time.Second)
			return
		}
		c.seq = interp.fin.nextSeq
		python_sweep_all_frames(ts)
	})
	if !collect {
		return
	}
	start := startCollection()
	runtime.GC()
	waitGoFinalizers(time.Second)
	_, took := start.took()
	idleBudget.mu.Lock()
	idleBudget.left -= took
	idleBudget.mu.Unlock()
	c.attached(interp, func(ts *ThreadState) {
		interp.fin.runQueueNative(ts)
	})
}

// attached calls f with the GIL, on a thread state of its own.
func (c *idleCollector) attached(interp *Interpreter, f func(ts *ThreadState)) {
	ts := PyThreadState_New(interp)
	if ts == nil {
		return
	}
	ts.idleCollector = true
	PyEval_AcquireThread(ts)
	f(ts)
	PyThreadState_Clear(ts)
	_PyThreadState_DeleteCurrent(ts)
}

// stop ends the work of c for good, at the end of the interpreter of ts. It
// waits for a call of run without the GIL, which that one takes.
func (c *idleCollector) stop(ts *ThreadState) {
	save := PyEval_SaveThread(ts)
	c.mu.Lock()
	c.stopped = true
	c.cond.L = &c.mu
	for c.running {
		c.cond.Wait()
	}
	c.mu.Unlock()
	PyEval_RestoreThread(save)
}
