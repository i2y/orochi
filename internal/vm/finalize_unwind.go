// The bound of the memory that waits for finalizers: orochi's own (CPython
// frees an object when its last reference goes).
//
// Go frees an object with a finalizer, and everything that it refers to, only
// after the finalizer has run, by a later collection. A payload under k such
// objects that refer to each other (a stream that refers to a transport that
// refers to a socket) so survives the k collections that find them, one by
// one. Go lets the heap grow in proportion to what a collection found alive,
// that garbage included. When the payload is the share f of what a program
// allocates and the heap grows by g times its live part between collections (g
// = GOGC / 100), the live heap L after the collection n is
//
//	L[n] = base + f*g*(L[n-1] + ... + L[n-k])
//
// which multiplies with each collection when f*g*k > 1. The orochi command has
// g = 5, so objects of one class with a `__del__` and a large attribute are
// enough (k = 1, f close to 1), and with a k of 2 or more it happens with Go's
// default, g = 1, too.
//
// So once the finalizers that a collection queued have run, and the live heap
// is twice the base, which is what the last unwinding left or the smaller heap
// that a collection found since, the next collection starts at once, as in
// gc.collect(), and again as long as a collection finds objects that are older
// than the start of the unwinding: then what was garbage at the start is gone,
// however fast the program makes more and whatever its finalizers make, and the
// heap that is left is the new base. Each collection marks the live heap once,
// so a program pays for at most k markings each time its live heap doubles, and
// for nothing if its collections queue no finalizers.
//
// The young objects of finalize_asyncio.go are alive in the first collection
// that finds them, with all they refer to, and count in the same way
// (afterCollection).
//
// This holds in every process, the ones that embed orochi too: it starts
// collections, but it does not change the percentage of the host. With
// GOGC=off there are no collections that queue finalizers, so nothing starts.
// The heap is the process's, so there is one base and one unwinding at a time
// for all interpreters. It goes on when each interpreter whose finalizers its last
// collection queued has run them, or after unwindIdle without those that have
// not: an interpreter that waits in a call, or that nobody runs, keeps its garbage
// until it runs again. It ends when none has found an object that is older than
// the start. The collection of an idle run (idlegc.go) waits while one of an
// unwinding runs; the timer of the idle run then wakes the main thread for what it
// queued.

package vm

import (
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// unwindMin is the live heap below which no unwinding starts.
var unwindMin uint64 = 64 << 20

const (
	// unwindRoundsMax is the number of collections of an unwinding, the
	// rounds of finalizeCollected. A longer chain of objects with finalizers
	// goes on at the next unwinding.
	unwindRoundsMax = 50
	// unwindIdle is how long an unwinding waits for the interpreters to run the
	// finalizers of a collection.
	unwindIdle = 100 * time.Millisecond
)

// gcUnwind is the state of the unwindings of the process.
var gcUnwind struct {
	sync.Mutex
	// base is the live heap that the last unwinding left, or what a
	// collection found since when that is less; 0 before the first one.
	base atomic.Uint64
	// run is the unwinding that runs, or nil. It and base are changed under
	// the mutex.
	run atomic.Pointer[unwindRun]
	// collections counts the collections started, for tests.
	collections atomic.Int64
}

// unwindRun is an unwinding. gcUnwind's mutex guards it.
type unwindRun struct {
	// start is the live heap when it started, and low the smallest one that
	// its collections have found. The heap of the last one has garbage that
	// the program made meanwhile.
	start, low uint64
	// rounds is the number of its collections.
	rounds int
	// round is its last collection.
	round *unwindRound
	// found is set when a finalizer has run since the last collection, of an
	// object that was there when the unwinding started
	// (finalizerState.unwindFinalized).
	found atomic.Bool
}

// unwindRound is a collection of an unwinding. gcUnwind's mutex guards it.
type unwindRound struct {
	run *unwindRun
	// collecting is set until the finalizers of what it found are queued, those
	// of interps.
	collecting bool
	interps    []*Interpreter
	// waiting is the number of the interpreters that have not run them yet, and
	// 0 once the unwinding has gone on.
	waiting int
}

// unwindCollecting reports whether a collection of an unwinding runs.
func unwindCollecting() bool {
	gcUnwind.Lock()
	defer gcUnwind.Unlock()
	run := gcUnwind.run.Load()
	return run != nil && run.round.collecting
}

// unwindQueued records that a collection has queued a finalizer of interp.
func unwindQueued(interp *Interpreter) {
	run := gcUnwind.run.Load()
	if run == nil {
		return
	}
	gcUnwind.Lock()
	if r := run.round; r.collecting && !slices.Contains(r.interps, interp) {
		r.interps = append(r.interps, interp)
	}
	gcUnwind.Unlock()
}

// unwindCycle lowers the base to the live heap that a collection of Go's has
// found. It runs after each of them, on a goroutine of the runtime
// (frameSweepCycle).
func unwindCycle() {
	if gcUnwind.base.Load() == 0 {
		return
	}
	live := liveHeap()
	gcUnwind.Lock()
	gcUnwind.base.Store(min(gcUnwind.base.Load(), live))
	gcUnwind.Unlock()
}

// unwindIfGrown starts an unwinding when the live heap has doubled. It is
// called after finalizers have run.
func (fs *finalizerState) unwindIfGrown(ts *ThreadState) {
	if _PyInterpreterState_GetFinalizing(ts.interp) != nil {
		return
	}
	live := liveHeap()
	base := gcUnwind.base.Load()
	if live < max(unwindMin, 2*base) {
		return
	}
	run := &unwindRun{start: live, low: live}
	gcUnwind.Lock()
	if gcUnwind.run.Load() != nil {
		gcUnwind.Unlock()
		return // its collections queue this interpreter's finalizers too
	}
	run.newRound()
	gcUnwind.run.Store(run)
	gcUnwind.Unlock()
	fs.unwindSweep(ts)
	fs.unwind, fs.unwindSeq = run, fs.nextSeq
	// Garbage that makes the heap this large at once comes faster than a
	// collection beside the program could free it.
	run.collect(live > 4*max(unwindMin, base))
}

// unwindSweep does what precedes each collection of gc.collect(): the frames of
// the finalizers do not hold their objects, nor the lists the young ones.
func (fs *finalizerState) unwindSweep(ts *ThreadState) {
	python_sweep_all_frames(ts)
	fs.demote(ts)
}

// unwindFinalized notes that the finalizer of the object with the number seq
// runs. The objects older than the start of the unwinding that runs are, in an
// interpreter that did not start it, those older than the first finalizer that
// ran there during it.
func (fs *finalizerState) unwindFinalized(seq uint64) {
	fs.unwindDue = true
	run := gcUnwind.run.Load()
	if run == nil {
		return
	}
	if fs.unwind != run {
		fs.unwind, fs.unwindSeq = run, fs.nextSeq
	}
	if seq <= fs.unwindSeq {
		run.found.Store(true)
	}
}

// newRound makes the state of the next collection of run. The caller holds
// gcUnwind's mutex.
func (run *unwindRun) newRound() {
	run.rounds++
	run.round = &unwindRound{run: run, collecting: true}
}

// collect runs the collection of run.round, and the next ones as long as there is
// no finalizer to wait for. The program goes on meanwhile, unless wait is set: then
// the thread waits with the GIL, as in gc.collect().
func (run *unwindRun) collect(wait bool) {
	if !wait {
		go run.collect(true)
		return
	}
	for more := true; more; {
		gcUnwind.collections.Add(1)
		collectGoGarbage()
		gcUnwind.Lock()
		r := run.round
		r.collecting, r.waiting = false, len(r.interps)
		if r.waiting != 0 {
			gcUnwind.Unlock()
			for _, interp := range r.interps {
				interp.fin.enqueue(interp, finQueued{seq: math.MaxUint64, unwound: r})
			}
			time.AfterFunc(unwindIdle, r.goOnWithout)
			return
		}
		more = run.next()
		gcUnwind.Unlock()
	}
}

// goOnWithout goes on with the unwinding if interpreters have not run the
// finalizers that the collection r queued.
func (r *unwindRound) goOnWithout() {
	gcUnwind.Lock()
	more := r.waiting != 0 && r.run.next()
	r.waiting = 0
	gcUnwind.Unlock()
	if more {
		r.run.collect(true)
	}
}

// next makes the round of the next collection of run and returns true, or ends
// the unwinding and returns false. The caller holds gcUnwind's mutex.
func (run *unwindRun) next() bool {
	run.low = min(run.low, liveHeap())
	base := gcUnwind.base.Load()
	switch {
	case !run.found.Swap(false) || run.rounds == unwindRoundsMax:
		gcUnwind.base.Store(run.low)
	case run.low > base+base/4:
		run.newRound()
		return true
	default:
		// What is left of the garbage is small. It is not part of the base.
	}
	gcUnwind.run.Store(nil)
	return false
}

// unwindNext goes on with the unwinding when ts's interpreter has run the
// finalizers that the collection r queued, if it is the last to do so.
func (fs *finalizerState) unwindNext(ts *ThreadState, r *unwindRound) {
	finalizing := _PyInterpreterState_GetFinalizing(ts.interp) != nil
	if !finalizing {
		fs.unwindSweep(ts)
	}
	more := false
	gcUnwind.Lock()
	if r.waiting != 0 {
		r.waiting--
		switch {
		case r.waiting != 0:
		case finalizing:
			gcUnwind.run.Store(nil) // it may be the last interpreter
		default:
			more = r.run.next()
		}
	}
	gcUnwind.Unlock()
	if more {
		// A program that makes garbage faster than the collections free it
		// has to wait for them.
		r.run.collect(liveHeap() > r.run.start)
	}
}
