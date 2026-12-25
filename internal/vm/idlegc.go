// The collection of an idle run.
//
// orochi: CPython finalizes most objects when their last reference goes: a
// socket that the program dropped is closed at once, and its peer sees the
// end of the connection. orochi finalizes them after a collection of Go's
// collector (finalize.go), which comes when the program allocates. A
// program that waits allocates nothing, so what it dropped before the wait
// stayed open for as long as it waited, and for ever when it waited for
// what the finalizer does: for a server thread that reads from the dropped
// socket, or for another process.
//
// So a run whose signals are initialized (the command's: _PySignal_Init)
// collects when it becomes idle. A release of the GIL starts a timer of
// idle_interval, unless it runs already. When the timer finds that no
// thread holds the GIL, and that it was released idle_drops times at most
// meanwhile (a program that polls with short sleeps is idle), it drops the
// dead registers of the frames, as gc.collect() does, and runs Go's
// collector on its own goroutine. When that queued finalizers or callbacks
// of weak references, it wakes the wait of the main thread (signal_wake in
// signalmodule_eintr.go), which runs them, then goes on with the time that
// remains; the program sees nothing of it. They run on the main
// thread and not on a thread of the collector, which the program does not
// know (threading.local, an sqlite3 connection's check of its thread).
// While the handler of a signal waits for the end of that wait, which it does
// not interrupt, only the finalizers that run no Python code run, in the way of
// a run without signals: the wait may be for what they close.
//
// It costs a program that does not wait nothing, as it never releases the
// GIL, and one that waits often little: between two collections there is
// idle_cost times the CPU time that the last one took on all processors, and
// collections that find nothing come at longer and longer intervals
// (idle_backoff_max), until the program opens a socket, a pipe or a file to write.
//
// A run without signals, as those of an embedding program and the
// subinterpreters with a GIL of their own, has no wait that it could wake, and
// Go's collector is the whole program's. It collects only while the program
// may have dropped something that somebody waits for: a socket, a file object
// that writes or a lock of sqlite3 (idleDropped in dropped_files.go). While it
// opens no new one, those that find nothing come at longer and longer intervals
// here too. These collections have a budget, which the runs of the process
// share, as those that wait are not limited by the processors. What they find is
// closed on a thread state of the collector's own when that runs no Python code
// (runQueueNative in finalize.go): other finalizers wait for a thread of the
// program. Another collection follows when something was closed: Go finds what that
// held after its finalizer only, and what a collection of another cause found need
// not be what the program waits for. While the budget allows none the dead registers
// are dropped all the same, so that one of another cause finds what this one would,
// and counts for it when it finds nothing: one is enough for all the runs of the
// process that wait.

package vm

import (
	"sync"
	"sync/atomic"
	"time"
)

const (
	idle_interval    = 100 * time.Millisecond
	idle_drops       = 20
	idle_cost        = 50
	idle_backoff_max = 10 * time.Second

	// For the runs without signals, all together: idle_burst, and a
	// idle_share-th of the time.
	idle_burst = 20 * time.Millisecond
	idle_share = 100
	// For each of them, idle_quiet_cost times the CPU time of a collection is
	// the longest time between two that find nothing, when that is more than
	// idle_backoff_max, and idle_recheck the time between two looks at the
	// threads meanwhile.
	idle_quiet_cost = 200
	idle_recheck    = 200 * time.Millisecond
)

// idleBudget bounds the collections of the runs without signals.
var idleBudget struct {
	mu sync.Mutex
	collectBudget
}

// idleCollector is the collection of a run when it is idle. The mutex of
// its GIL guards armed, drops and sampled; next and backoff are the
// timer's function's (tick), of which one runs at a time.
type idleCollector struct {
	// tstate is the run's main thread, and wake ends its wait. It is nil for
	// a run without signals.
	tstate *ThreadState
	wake   idleWaker
	timer  *time.Timer

	// armed says that the timer runs, or tick; drops counts the releases
	// of the GIL, sampled those that tick has seen.
	armed   bool
	drops   uint64
	sampled uint64

	// next is the time from which tick may collect again, and backoff the
	// time that it waits after a collection that found nothing. paid is the time
	// from which it may, for what the last one cost, when the program has opened
	// something. closed is
	// finalizerState.added when tick last closed what another collection had
	// queued.
	next    time.Time
	paid    time.Time
	backoff time.Duration
	closed  uint64

	// swept is the state when tick last dropped the dead registers: drops,
	// finalizerState.added, the collections begun (goCollections) and the newest
	// object of the registry of finalizers. While drops and added stay the same, a
	// collection that began after it finds what the program has dropped, whoever
	// runs it.
	swept struct{ drops, added, begun, seen uint64 }

	// opened is set when there is a new object that the program may drop and that
	// idleDropped reports. sleeps, which the mutex guards, is set while the timer runs
	// until next, for which such an object does not wait.
	opened atomic.Bool
	sleeps bool

	// Of a run without signals: watch is set while there is such an object.
	// seen is the
	// number of the newest object of the registry of finalizers that a
	// collection has seen, which the mutex guards, and closing, which it guards
	// too, is closed when tick has closed what it found.
	watch   atomic.Bool
	seen    uint64
	closing chan struct{}

	// collections counts the collections, for tests.
	collections atomic.Uint64
}

// idleWaker is the state of the signals of a run: signal_wake ends the wait of the
// main thread, unless handler_waits reports that the handler of a signal waits for
// its end.
type idleWaker interface {
	signal_wake() bool
	handler_waits() bool
}

// idle_start makes the run whose main thread is tstate collect when it is
// idle, and wake that thread then, if wake is not nil.
func idle_start(tstate *ThreadState, wake idleWaker) {
	gil := tstate.interp.ceval.gil
	c := &idleCollector{tstate: tstate, wake: wake}
	c.timer = time.AfterFunc(time.Hour, func() { c.tick(gil) })
	c.timer.Stop()
	MUTEX_LOCK(&gil.mutex)
	gil.idle = c
	MUTEX_UNLOCK(&gil.mutex)
}

// idle_stop ends what idle_start began for the interpreter of tstate, which
// holds the GIL.
func idle_stop(tstate *ThreadState) {
	if closing := idle_off(tstate.interp); closing != nil {
		save := PyEval_SaveThread(tstate)
		select {
		case <-closing:
		case <-run_end_event(tstate):
		}
		PyEval_RestoreThread(save)
	}
}

// idle_off ends the collections of interp. It returns what is closed when tick has
// closed what it found, or nil.
func idle_off(interp *Interpreter) (closing chan struct{}) {
	gil := interp.ceval.gil
	MUTEX_LOCK(&gil.mutex)
	defer MUTEX_UNLOCK(&gil.mutex)
	c := gil.idle
	if c == nil || c.tstate.interp != interp {
		return nil
	}
	gil.idle = nil
	c.timer.Stop()
	return c.closing
}

// idle_watch is called with the GIL when the program made something that
// idleDropped reports, in a run of interp.
func idle_watch(interp *Interpreter) {
	gil := interp.ceval.gil
	c := gil.idle
	if c == nil || c.tstate.interp != interp {
		return
	}
	if c.wake == nil {
		c.watch.Store(true)
	}
	if !c.opened.Swap(true) {
		c.wakes(gil)
	}
}

// wakes ends a long sleep of the timer.
func (c *idleCollector) wakes(gil *_gil_runtime_state) {
	MUTEX_LOCK(&gil.mutex)
	defer MUTEX_UNLOCK(&gil.mutex)
	if c.sleeps && c.timer.Stop() {
		c.timer.Reset(idle_interval)
	}
	c.sleeps = false
}

// idle_queue is called when Go has queued a finalizer of interp, which nobody
// runs when all threads wait already.
func idle_queue(interp *Interpreter) {
	gil := interp.ceval.gil
	if gil == nil {
		return
	}
	MUTEX_LOCK(&gil.mutex)
	defer MUTEX_UNLOCK(&gil.mutex)
	if c := gil.idle; c != nil && !c.armed && c.tstate.interp == interp && gil.locked.Load() == 0 {
		c.arm()
	}
}

// released counts a release of the GIL by tstate, which can be nil. The caller
// holds its mutex. A thread can release it without having looked at the queue of the
// finalizers, for which idle_queue did nothing while it had the GIL.
func (c *idleCollector) released(tstate *ThreadState) {
	if tstate != nil && tstate.idleCollector {
		return
	}
	c.drops++
	if !c.armed && (c.wake != nil || c.watch.Load() || c.tstate.interp.fin.nqueued.Load() != 0) {
		c.arm()
	}
}

// arm starts the timer. The caller holds the mutex of the GIL.
func (c *idleCollector) arm() {
	c.armed = true
	c.sampled = c.drops
	c.timer.Reset(idle_interval)
}

// tick is the timer's function.
func (c *idleCollector) tick(gil *_gil_runtime_state) {
	run_guard(c.tstate.interp.runtime, func() {
		if l, looks := c.look(gil); looks {
			c.collect(gil, &l)
		}
	})
}

// idleLook is what one tick does.
type idleLook struct {
	// native says that closeNative closes what is found, queued that something is
	// there to run, and collects that a collection is to look for it.
	native, queued, collects bool
	// added is that of the finalizerState before the look, and seen the number of the
	// newest object then.
	added, seen uint64
}

// look is the first part of tick, with the mutex of the GIL: it reports whether there
// is something to do, and starts the timer again or stops it when there is not.
func (c *idleCollector) look(gil *_gil_runtime_state) (l idleLook, looks bool) {
	interp := c.tstate.interp
	MUTEX_LOCK(&gil.mutex)
	defer MUTEX_UNLOCK(&gil.mutex)
	if gil.idle != c || gil.locked.Load() != 0 || run_has_ended(c.tstate) {
		// The run is over, or a thread runs: it releases the GIL before
		// the run is idle, which starts the timer.
		c.armed = false
		return l, false
	}
	c.sleeps = false
	drops := c.drops - c.sampled
	c.sampled = c.drops
	l.native = c.wake == nil || c.wake.handler_waits() // closeNative closes what is found
	ended := goCollections.ended.Load()                // before added, which has what they found
	l.added = interp.fin.added.Load()
	if !l.native {
		l.queued = idle_queued(interp) || weakrefCallsWait(interp)
	} else if l.added != c.closed { // else closeNative has left what is there
		l.queued = interp.fin.nativeQueued()
	}
	wait := idle_interval
	if c.opened.Swap(false) {
		c.next, c.backoff = c.paid, 0
	}
	if drops <= idle_drops {
		wait = 0
		if !l.queued {
			wait = max(time.Until(c.next), 0)
			if c.wake == nil {
				wait = min(wait, idle_recheck)
			}
			if unwindCollecting() || weakrefGC.running.Load() {
				wait = idle_interval // it queues what this would
			}
		}
	}
	if wait == 0 && !l.queued && c.wake == nil {
		// The mutex stands for the GIL, as for the sweep below.
		served := c.swept.drops == c.drops && c.swept.added == l.added && ended > c.swept.begun
		if served { // by the collection of another run, which found nothing here
			c.seen = c.swept.seen
			c.backoff = idle_pause(c.backoff, 0)
			c.next = time.Now().Add(c.backoff)
		}
		c.watch.Store(idleDropped(c.tstate, c.seen))
		if served || !c.watch.Load() {
			if c.armed = false; !interp.fin.idleEnds(l.added) {
				c.arm()
			}
			return l, false
		}
		with_lock(&idleBudget.mu, func() {
			if !idleBudget.allows(time.Now(), idle_burst, idle_share) {
				wait = time.Second
			}
		})
		if wait > 0 && (c.swept.drops != c.drops || c.swept.added != l.added) {
			c.sweep(l.added)
		}
	}
	if wait > 0 {
		c.sleeps = wait > idle_interval
		c.timer.Reset(wait)
		return l, false
	}
	l.collects, l.seen = !l.queued, interp.fin.nextSeq
	if l.collects {
		// No thread runs Python code while the mutex is held, so that the
		// frames can be swept as with the GIL.
		c.sweep(l.added)
	}
	return l, true
}

// collect does what look has found to do.
func (c *idleCollector) collect(gil *_gil_runtime_state, l *idleLook) {
	interp := c.tstate.interp
	if l.collects {
		start := startCollection()
		collectGoGarbage()
		_, took := start.took()
		c.collections.Add(1)
		l.added = interp.fin.added.Load()
		if l.queued = interp.fin.nativeQueued(); !l.native {
			l.queued = idle_queued(interp) || weakrefCallsWait(interp)
		}
		pause, cost := idle_cost*took, time.Duration(0)
		if c.wake == nil {
			pause, cost = 0, took
			idleBudget.mu.Lock()
			idleBudget.left -= took
			idleBudget.mu.Unlock()
		}
		if l.queued {
			c.backoff = 0
		} else {
			c.backoff = idle_pause(c.backoff, cost)
		}
		c.paid = time.Now().Add(pause)
		c.next = c.paid.Add(max(c.backoff-pause, 0))
	}
	closed := 0
	if l.queued && l.native {
		closed = c.closeNative(gil) // of idle_queued: other finalizers stay queued
	}
	if c.done(gil, l, closed) && l.queued && !l.native {
		interp.fin.idleWake.Store(true)
		if !c.wake.signal_wake() { // a signal has come since
			c.armAgain(gil)
		}
	}
}

// done ends the tick, whose closeNative ran closed finalizers, and starts the timer
// again if there can be more to do. It reports whether the run goes on.
func (c *idleCollector) done(gil *_gil_runtime_state, l *idleLook, closed int) bool {
	MUTEX_LOCK(&gil.mutex)
	defer MUTEX_UNLOCK(&gil.mutex)
	c.armed = false
	if l.collects && closed == 0 {
		c.seen = l.seen
	} else if l.native && !l.collects {
		c.closed = l.added
	}
	if gil.idle != c {
		return false
	}
	if c.drops != c.sampled || closed > 0 || l.native && !l.collects || !c.tstate.interp.fin.idleEnds(l.added) {
		c.arm()
	}
	return true
}

func (c *idleCollector) armAgain(gil *_gil_runtime_state) {
	MUTEX_LOCK(&gil.mutex)
	defer MUTEX_UNLOCK(&gil.mutex)
	if gil.idle == c && !c.armed {
		c.arm()
	}
}

// sweep drops the dead registers of the frames, for a collection that begins after
// it, and notes the state for swept. The caller holds the mutex of the GIL, which no
// thread has.
func (c *idleCollector) sweep(added uint64) {
	python_sweep_all_frames(c.tstate)
	c.swept.drops, c.swept.added = c.drops, added
	c.swept.begun, c.swept.seen = goCollections.begun.Load(), c.tstate.interp.fin.nextSeq
}

// idle_pause returns the time to the next collection after one that found
// nothing. last is the time before that one, and cost the CPU time that it took
// when that counts.
func idle_pause(last, cost time.Duration) time.Duration {
	return min(max(2*last, idle_interval), max(idle_backoff_max, idle_quiet_cost*cost))
}

// closeNative closes what the last collection of a run without signals found,
// unless the run is over. It returns the number of the finalizers that ran.
func (c *idleCollector) closeNative(gil *_gil_runtime_state) (n int) {
	closing := make(chan struct{})
	MUTEX_LOCK(&gil.mutex)
	goesOn := gil.idle == c
	if goesOn {
		c.closing = closing
	}
	MUTEX_UNLOCK(&gil.mutex)
	if !goesOn {
		return 0
	}
	// Deferred, as the end of the run can end this goroutine.
	defer func() {
		MUTEX_LOCK(&gil.mutex)
		c.closing = nil
		MUTEX_UNLOCK(&gil.mutex)
		close(closing)
	}()

	if ts := PyThreadState_New(c.tstate.interp); ts != nil {
		ts.idleCollector = true
		run_thread(ts, func() {
			PyEval_AcquireThread(ts)
			n = ts.interp.fin.runQueueNative(ts)
			PyThreadState_Clear(ts)
			_PyThreadState_DeleteCurrent(ts)
		})
	}
	return n
}

// idle_end stops the collections of the interpreter of ts, whose run a memory
// fault has ended (runtime_end.go). It does not wait for one that is under
// way, which ends when it wants the GIL.
func idle_end(ts *ThreadState) { idle_off(ts.interp) }

// idle_queued reports whether finalizers or callbacks of weak references
// of interp wait for a thread to run them (_Py_RunGC). Callbacks that wait until
// their package has returned count when they are to be looked at again.
func idle_queued(interp *Interpreter) bool {
	if interp.fin.nqueued.Load() != 0 {
		return true
	}
	gcstate := &interp.gc
	gcstate.weakrefMu.Lock()
	defer gcstate.weakrefMu.Unlock()
	return len(gcstate.weakrefPending)+len(gcstate.weakrefCalls) != 0 || gcstate.weakrefWaits.ready()
}
