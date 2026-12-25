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
// a g of up to 5, so objects of one class with a `__del__` and a large attribute are
// enough (k = 1, f close to 1), and with a k of 2 or more it happens with Go's
// default, g = 1, too.
//
// So once the finalizers that a collection queued have run, and the live heap
// is twice the base, which is what the last unwinding left or the smaller heap
// that a collection found since, the next collection starts at once, as in
// gc.collect(), and again as long as a collection finds objects that are older
// than the start of the unwinding: then what was garbage at the start is gone,
// however fast the program makes more and whatever its finalizers make, and the
// heap that is left is the new base. The program goes on meanwhile, unless the heap
// gets larger than it was at the start: then the thread waits for one collection
// with the GIL (unwindNext).
//
// Each collection marks the live heap once, so a program pays for about k + 1
// markings each time its live heap doubles, and for nothing if its collections
// queue no finalizers. Two rules keep it so for a heap that is in use and not
// garbage: next ends an unwinding that only finds what the program drops
// meanwhile, and after one that made the heap little smaller no other one starts
// for a while (unwindCost).
//
// The young objects of finalize_asyncio.go are alive in the first collection
// that finds them, with all they refer to, and count in the same way
// (afterCollection).
//
// This holds in every process, the ones that embed orochi too: it starts
// collections, but it does not change the percentage of the host. With GOGC=off
// an unwinding starts after a collection of gc.collect(), of a memory limit or of
// the host only. The heap is the process's, so there is one base and one unwinding
// at a time for all interpreters. It goes on when each interpreter whose
// finalizers its last collection queued has run them, or without those that have
// run none for unwindIdle: an interpreter that waits in a call, or that nobody
// runs, keeps its garbage until it runs again, and the base then stays as it is.
// It ends when none has found an object that is older than the start. The
// collection of an idle run (idlegc.go) waits while one of an unwinding runs; the
// timer of the idle run then wakes the main thread for what it queued.

package vm

import (
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"weak"
)

// unwindMin is the live heap below which no unwinding starts.
var unwindMin uint64 = 64 << 20

const (
	// unwindRoundsMax is the number of collections of an unwinding, the
	// rounds of finalizeCollected. A longer chain of objects with finalizers
	// goes on at the next unwinding.
	unwindRoundsMax = 50
	// unwindPatience is the number of collections that may pass without the heap
	// getting a quarter smaller (unwindRun.next).
	unwindPatience = 8
	// unwindIdle is how long an unwinding waits for interpreters that run none of
	// the finalizers of a collection.
	unwindIdle = 100 * time.Millisecond
	// unwindCost is how many times as long as an unwinding took that made the
	// heap little smaller no other one starts for a heap of about that size.
	unwindCost = 50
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
	// used is the live heap that the last unwinding left if it freed less than an
	// eighth: until next, a heap of that size is not taken for garbage, unless
	// a collection has found it gone.
	used uint64
	next time.Time
	// ran is the number of the finalizers that have run in the process, and
	// cycle what it was at the end of the last collection.
	ran, cycle atomic.Uint64
	// collections counts the collections started, for tests.
	collections atomic.Int64
}

// unwindRun is an unwinding. gcUnwind's mutex guards it.
type unwindRun struct {
	// start is the live heap when it started, and low the smallest one that
	// its collections have found. The heap of the last one has garbage that
	// the program made meanwhile.
	start, low uint64
	began      time.Time
	// rounds is the number of its collections. From the one with the number until
	// on, it goes on only while they find many objects (next). until moves on
	// when the heap has got a quarter smaller than goal.
	rounds, until int
	goal          uint64
	// round is its last collection.
	round *unwindRound
	// found is the number of finalizers that have run since the last collection,
	// of objects that were there when the unwinding started
	// (finalizerState.unwindFinalized).
	found atomic.Uint64
	// ran is gcUnwind.ran at the end of the collection before the unwinding, and
	// first the number of the finalizers that ran from then on until the first
	// collection of the unwinding had been dealt with.
	ran, first uint64
	// starter is the run that started it (startedBy).
	starter weak.Pointer[_PyRuntimeState]
}

// unwindRound is a collection of an unwinding. gcUnwind's mutex guards it.
type unwindRound struct {
	run *unwindRun
	// collecting is set until the finalizers of what it found are queued.
	collecting bool
	// interps are the interpreters that have not run them yet, and none once
	// the unwinding has gone on. ran is the number of finalizers that they had
	// run (finalizerState.unwindRan) at the last look.
	interps []*Interpreter
	ran     uint64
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
// found, and forgets the heap in use when less than half of it is left. It runs
// after each of them, on a goroutine of the runtime (frameSweepCycle).
func unwindCycle() {
	gcUnwind.cycle.Store(gcUnwind.ran.Load())
	if gcUnwind.base.Load() == 0 {
		return
	}
	live := liveHeap()
	gcUnwind.Lock()
	defer gcUnwind.Unlock()
	gcUnwind.base.Store(min(gcUnwind.base.Load(), live))
	if live < gcUnwind.used/2 {
		gcUnwind.used = 0
	}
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
	run := &unwindRun{
		start: live, low: live, began: time.Now(),
		goal: live, until: unwindPatience, ran: gcUnwind.cycle.Load(),
		starter: weak.Make(ts.interp.runtime),
	}
	gcUnwind.Lock()
	if gcUnwind.run.Load() != nil || // its collections queue this interpreter's finalizers too
		live < gcUnwind.used+gcUnwind.used/4 && run.began.Before(gcUnwind.next) {
		gcUnwind.Unlock()
		return
	}
	run.newRound()
	gcUnwind.run.Store(run)
	gcUnwind.Unlock()
	goesOn := false
	defer func() {
		if !goesOn {
			run.abandon()
		}
	}()
	fs.unwindSweep(ts)
	fs.unwind, fs.unwindSeq = run, fs.nextSeq
	run.collect(false)
	goesOn = true
}

// abandon ends run, an unwinding that a mistake in orochi's own code has stopped.
// As long as there is one, no interpreter of the process begins another one, nor a
// collection for weak references or of an idle run (unwindCollecting).
func (run *unwindRun) abandon() {
	gcUnwind.Lock()
	defer gcUnwind.Unlock()
	run.round.collecting, run.round.interps = false, nil
	gcUnwind.run.CompareAndSwap(run, nil)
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
	gcUnwind.ran.Add(1)
	run := gcUnwind.run.Load()
	if run == nil {
		return
	}
	fs.unwindRan.Add(1)
	if fs.unwind != run {
		fs.unwind, fs.unwindSeq = run, fs.nextSeq
	}
	if seq <= fs.unwindSeq {
		run.found.Add(1)
	}
}

// PyGC_Unwinding reports whether an unwinding runs (orochi's: a test of the
// public package asks).
func PyGC_Unwinding() bool { return gcUnwind.run.Load() != nil }

// startedBy returns the run whose interpreter started the unwinding, or nil when
// it is gone.
func (run *unwindRun) startedBy() *_PyRuntimeState { return run.starter.Value() }

// newRound makes the state of the next collection of run. The caller holds
// gcUnwind's mutex.
func (run *unwindRun) newRound() {
	gcUnwind.collections.Add(1)
	run.rounds++
	run.round = &unwindRound{run: run, collecting: true}
}

// collect runs the collection of run.round, and the next ones as long as there is
// no finalizer to wait for. The program goes on meanwhile, unless wait is set: then
// the thread waits with the GIL, as in gc.collect().
func (run *unwindRun) collect(wait bool) {
	if !wait {
		go run_guard_shared(func() { run.collect(true) }, run.startedBy)
		return
	}
	done := false
	defer func() {
		if !done {
			run.abandon()
		}
	}()
	for more := true; more; {
		collectGoGarbage()
		var r *unwindRound
		var interps []*Interpreter
		with_lock(&gcUnwind, func() {
			r = run.round
			r.collecting = false
			if len(r.interps) == 0 {
				more = run.next(true)
				return
			}
			r.look()
			interps = slices.Clone(r.interps) // unwindNext takes them off
			more = false
		})
		if len(interps) != 0 {
			for _, interp := range interps {
				run_guard(interp.runtime, func() {
					interp.fin.enqueue(interp, finQueued{seq: math.MaxUint64, unwound: r})
				})
			}
			r.goOnLater()
		}
	}
	done = true
}

// look sets r.ran. The caller holds gcUnwind's mutex.
func (r *unwindRound) look() {
	r.ran = 0
	for _, interp := range r.interps {
		r.ran += interp.fin.unwindRan.Load()
	}
}

// goOnLater calls goOnWithout after unwindIdle.
func (r *unwindRound) goOnLater() {
	time.AfterFunc(unwindIdle, func() { run_guard_shared(r.goOnWithout, r.run.startedBy) })
}

// goOnWithout goes on with the unwinding if there are interpreters that have not
// run the finalizers that the collection r queued, and that have not run any
// since the last look.
func (r *unwindRound) goOnWithout() {
	done := false
	defer func() {
		if !done {
			r.run.abandon()
		}
	}()
	more := false
	with_lock(&gcUnwind, func() {
		before := r.ran
		if r.look(); len(r.interps) != 0 && r.ran != before {
			r.goOnLater()
			return
		}
		more = len(r.interps) != 0 && r.run.next(false)
		r.interps = nil
	})
	if more {
		r.run.collect(true)
	}
	done = true
}

// next makes the round of the next collection of run and returns true, or ends
// the unwinding and returns false. all says that every interpreter has run the
// finalizers of the last collection. The caller holds gcUnwind's mutex.
//
// An object that the program held at the start and dropped since looks like part
// of a chain, and a server drops connections all the time. So after
// unwindPatience collections that have not made the heap a quarter smaller, the
// unwinding goes on only while it finds many: a collection finds as many objects
// of chains as the one before the unwinding did, but few that the program has
// dropped in the short time since the last one.
func (run *unwindRun) next(all bool) bool {
	run.low = min(run.low, liveHeap())
	if run.rounds == 1 {
		run.first = gcUnwind.ran.Load() - run.ran
	}
	if run.low <= run.goal-run.goal/4 {
		run.goal, run.until = run.low, run.rounds+unwindPatience
	}
	base := gcUnwind.base.Load()
	switch found := run.found.Swap(0); {
	case found == 0 && !all:
		// The garbage of an interpreter is left. It is not part of the base.
	case found == 0, run.rounds >= run.until && found < run.first/4, run.rounds == unwindRoundsMax:
		gcUnwind.base.Store(run.low)
		gcUnwind.used = 0
		if run.low > run.start-run.start/8 {
			now := time.Now()
			gcUnwind.used, gcUnwind.next = run.low, now.Add(unwindCost*now.Sub(run.began))
		}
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
// finalizers that the collection r queued, if it is the last to do so. It
// returns whether the thread has waited for the next collection.
func (fs *finalizerState) unwindNext(ts *ThreadState, r *unwindRound) bool {
	finalizing := _PyInterpreterState_GetFinalizing(ts.interp) != nil
	if !finalizing {
		fs.unwindSweep(ts)
	}
	more := false
	with_lock(&gcUnwind, func() {
		i := slices.Index(r.interps, ts.interp)
		if i < 0 {
			return
		}
		r.interps = slices.Delete(r.interps, i, i+1)
		switch {
		case len(r.interps) != 0:
		case finalizing:
			gcUnwind.run.Store(nil) // it may be the last interpreter
		default:
			more = r.run.next(true)
		}
	})
	if !more {
		return false
	}
	// A program that makes garbage faster than the collections free it has to
	// wait for them.
	wait := liveHeap() > r.run.start
	r.run.collect(wait)
	return wait
}
