// The collection for the objects that weak references with callbacks watch.
//
// CPython frees an object when its last reference goes, calls the callbacks of its
// weak references then, and the program's own tables of such objects stay small: a
// session of an object mapper that keeps a state for each object it made, by a
// weak reference whose callback takes the state out again, has the states of the
// few objects in use. In orochi the states stay until Go's collector has found the
// objects dead, and it comes by the size of the heap: with GOGC=500 a program with
// a heap of 35 MB makes tens of thousands of objects before, and walks over all
// their states at each commit.
//
// So there is a collection when enough of them are new: when the lists of weak
// references with callbacks (callbackLists in gcmodule.go) that were made since the
// last collection of any cause are weakrefGCMin at least, and as many as were there
// before. A program that keeps its objects so has a collection each time that
// their number has doubled, and one that drops them has at most twice as many as it
// uses, or weakrefGCMin more. Callbacks of which a program sees nothing
// (quietWeakrefCallback) do not count, so weak sets and the caches of the standard
// library cause none, nor do the connections of asyncio.
//
// The thread that makes the list only asks for it. The check of the eval breaker
// that follows (_Py_RunGC) does what gc.collect() does before a collection, as the
// dead registers of the frames would keep the last object of each loop. Then the
// thread waits for the collection with the GIL, a few milliseconds, while the live
// heap has bigGoHeap bytes at most. The wait is what makes it work: Go keeps an
// object for one more collection when a weak reference to it is read while it
// marks, and the programs that this is for read all of theirs again and again. A
// larger heap would make the program wait too long: there the collection runs on a
// goroutine of its own, and finds what the program does not look at meanwhile.
// There is one at a time in the process.
//
// A collection takes processor time in proportion to the live heap, so it is
// bounded: in a program that is orochi's own, the command or a compiled one, by a
// weakrefGCShare-th of the time that passes, after a burst. That alone would let the
// memory of a program that makes such objects quickly grow without end: the later a
// collection comes, the more tables it finds, the longer it takes, and the later the
// budget allows the next one. So there is one, whatever the budget says, when
// weakrefGCMany lists are new and the heap has doubled since the last collection,
// which takes a time in proportion to what the program has allocated since. Go's own
// pace does not do that there: with GOGC=500 it waits for six times the heap, most of
// which is tables. In an embedding program,
// whose heap and GOGC are its own, these collections share the budget of the idle
// ones (idlegc.go), a hundredth of the time for all interpreters together. It can
// expect that its objects with callbacks stay longer than in the command, until
// that budget or Go's own pace allows a collection; with Go's default of GOGC=100
// that comes five times as often as in the command. There is none when the
// collector is switched off (GOGC=off).

package vm

import (
	"math"
	"runtime"
	"runtime/metrics"
	"sync"
	"sync/atomic"
	"time"
)

const (
	weakrefGCMin = 250
	// weakrefGCAgain is the number of lists between two looks when a collection
	// is due and the budget does not allow it yet.
	weakrefGCAgain = 50
	// weakrefGCMany is the number of new lists from which on a heap that has doubled
	// is a reason of its own. A program that makes other garbage most of all does not
	// come to it.
	weakrefGCMany = 10000
	// weakrefGCPatience is how long to wait for the cleanups that queue the
	// callbacks.
	weakrefGCPatience = 10 * time.Millisecond
)

// Tests change them.
var (
	weakrefGCBurst               = 50 * time.Millisecond
	weakrefGCShare time.Duration = 6
)

// weakrefGC is the state of these collections of the process.
var weakrefGC struct {
	mu      sync.Mutex
	budget  collectBudget // of the programs that are orochi's own
	running atomic.Bool
	// collections counts them, for tests.
	collections atomic.Int64
}

// weakrefGCState is that of an interpreter.
type weakrefGCState struct {
	// made counts the lists that callbackLists has counted. cycle is what it was
	// at the last collection, and look the value at which to look next.
	made, cycle, look atomic.Int64
	// due is set until _Py_RunGC starts the collection, and grown when that is
	// because the heap has doubled. The GIL guards them.
	due, grown bool
}

// weakrefListCounted is called when callbackLists counts the new list of obj in the
// interpreter of ts.
func weakrefListCounted(ts *ThreadState, obj Value) {
	if Py_TYPE(obj).TpName == "_SelectorSocketTransport" {
		// An event loop of asyncio keeps its transports by weak references with
		// callbacks, and nobody walks over them. A server makes one for each
		// connection.
		return
	}
	s := &ts.interp.gc.weakrefGC
	if made := s.made.Add(1); made >= s.look.Load() {
		s.lookAt(ts, made)
	}
}

// lookAt asks for a collection when made lists are enough.
func (s *weakrefGCState) lookAt(ts *ThreadState, made int64) {
	fresh := made - s.cycle.Load()
	before := ts.interp.gc.callbackLists.Load() - fresh
	if missing := max(weakrefGCMin, before) - fresh; missing > 0 {
		// The cleanups of the last collection may still run: then before is too
		// high.
		s.look.Store(made + min(missing, weakrefGCMin))
		return
	}
	s.look.Store(made + weakrefGCAgain)
	if weakrefGC.running.Load() || !weakrefGCPossible() {
		return
	}
	own := weakrefGCOwn(ts.interp)
	allowed := weakrefGCAllowed(own)
	if !allowed && !(own && fresh >= weakrefGCMany && goHeapDoubled()) {
		return
	}
	s.due, s.grown = true, !allowed
	_Py_ScheduleGC(ts)
}

// cycled notes that a collection, which has begun when s.made was made, is over.
func (s *weakrefGCState) cycled(made int64) {
	if made > s.cycle.Load() {
		s.cycle.Store(made)
		s.look.Store(made + weakrefGCMin)
	}
}

// weakrefGCPossible reports whether there may be a collection now at all.
func weakrefGCPossible() bool {
	percent := [1]metrics.Sample{{Name: "/gc/gogc:percent"}}
	metrics.Read(percent[:])
	if v := percent[0].Value; v.Kind() == metrics.KindUint64 && v.Uint64() == math.MaxUint64 {
		return false // GOGC=off
	}
	return !unwindCollecting() // it finds what this would
}

// goHeapDoubled reports whether the heap has twice the size that Go's last
// collection left, with what has died since.
func goHeapDoubled() bool {
	heap := [2]metrics.Sample{{Name: "/gc/heap/live:bytes"}, {Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(heap[:])
	live, now := heap[0].Value, heap[1].Value
	return live.Kind() == metrics.KindUint64 && now.Kind() == metrics.KindUint64 && now.Uint64()/2 >= live.Uint64()
}

// weakrefGCAllowed reports whether the budget allows a collection now: that of the
// programs that are orochi's own or that of the others.
func weakrefGCAllowed(own bool) bool {
	if !own {
		idleBudget.mu.Lock()
		defer idleBudget.mu.Unlock()
		return idleBudget.allows(time.Now(), idle_burst, idle_share)
	}
	weakrefGC.mu.Lock()
	defer weakrefGC.mu.Unlock()
	return weakrefGC.budget.allows(time.Now(), weakrefGCBurst, weakrefGCShare)
}

// weakrefGCOwn reports whether the program of interp is orochi's own: it left the
// percentage of the collector to orochi, or it has the signals (idlegc.go).
func weakrefGCOwn(interp *Interpreter) bool {
	gcPace.Lock()
	own := gcPace.started
	gcPace.Unlock()
	c := interp.ceval.gil.idle
	return own || c != nil && c.wake != nil
}

// start does the collection that is due, or starts it when the heap is big. ts has
// the GIL and is at a check of the eval breaker.
func (s *weakrefGCState) start(ts *ThreadState) {
	paid := !s.grown // out of the budget
	s.due, s.grown = false, false
	ts.interp.fin.demote(ts) // it can run Python code
	python_sweep_all_frames(ts)
	if !weakrefGC.running.CompareAndSwap(false, true) {
		return
	}
	own, made, interp := weakrefGCOwn(ts.interp), s.made.Load(), interpreterWeakPointer(ts.interp)
	collect := func() {
		defer weakrefGC.running.Store(false)
		start, marking, process := time.Now(), goMarkingTime(), processCPUTime()
		runtime.GC()
		passed := time.Since(start)
		waitGoFinalizers(weakrefGCPatience)
		// The time that passes counts too: with three processors or fewer Go marks on
		// those that are idle, as one is while this waits, and goMarkingTime leaves
		// that out.
		_, took := collectionCost(passed, goMarkingTime()-marking, processCPUTime()-process)
		weakrefGC.collections.Add(1)
		if !paid {
			// The program has paid for it by what it has allocated.
		} else if own {
			weakrefGC.mu.Lock()
			weakrefGC.budget.left -= took
			weakrefGC.mu.Unlock()
		} else {
			idleBudget.mu.Lock()
			idleBudget.left -= took
			idleBudget.mu.Unlock()
		}
		if interp := interp.Value(); interp != nil {
			interp.gc.weakrefGC.cycled(made)
		}
	}
	if goHeapIsBig() {
		go collect()
	} else {
		collect()
	}
}

// goMarkingTime returns the time that Go's collector has taken so far from the
// processors that something else could have used: goCollectorTime without the work
// that it did on idle ones, which on a machine with many is half of it.
func goMarkingTime() time.Duration {
	sample := [1]metrics.Sample{{Name: "/cpu/classes/gc/mark/idle:cpu-seconds"}}
	metrics.Read(sample[:])
	if sample[0].Value.Kind() != metrics.KindFloat64 {
		return goCollectorTime()
	}
	return goCollectorTime() - time.Duration(sample[0].Value.Float64()*float64(time.Second))
}
