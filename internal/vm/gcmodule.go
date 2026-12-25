// Translates Modules/gcmodule.c and Modules/clinic/gcmodule.c.h of CPython
// 3.15.3, the gc module, with the parts of Python/gc.c that it calls (the
// state of the collector, invoke_gc_callback, gc_select_generation,
// gc_collect_main, show_stats_each_generations, _PyGC_GetReferrers,
// _PyGC_GetObjects, the freeze family, PyGC_Enable and its siblings,
// PyGC_Collect, PyObject_GC_IsTracked and PyObject_GC_IsFinalized) and
// those that the eval breaker calls (_Py_ScheduleGC, _Py_RunGC), the GC
// state of Include/internal/pycore_interp_structs.h, the flags of
// Include/internal/pycore_gc.h and _PyObject_IS_GC of
// Include/internal/pycore_object.h.
//
// orochi: there is no cyclic garbage collector: Go's collector frees every
// object that nothing reaches, cycles included. So:
//
//   - gc.collect() runs Go's collector (runtime.GC), waits until Go has run
//     the cleanups of the objects it found unreachable and the finalizers
//     of those that have one (a second at most), calls tp_finalize of the
//     latter (finalize.go) and then the callbacks of the weak references
//     to the objects that died (weakrefobject.go). It collects again as
//     long as finalizers ran, so that the objects they released are
//     finalized and their weak references' callbacks run; otherwise it
//     collects once: an object that a callback drops dies at the next
//     collection, where CPython frees it at once. Go clears the weak
//     references to the dead objects before the finalizers run, those
//     without a callback too, which CPython clears after the finalizers:
//     a finalizer sees None in a weak reference to another object that
//     died in the same collection. It returns 0, and
//     get_stats() counts 0 collected and 0 uncollectable objects: Go does
//     not tell which objects it freed. The callbacks of gc.callbacks run,
//     with those counts.
//   - Nothing collects automatically: enable(), disable() and isenabled()
//     keep the flag and set_threshold() the thresholds, which change
//     nothing. Go's collector runs as it sees fit, disable() or not, and so
//     do the weak reference callbacks, which CPython also calls with the
//     collector disabled (when reference counts drop to zero).
//   - There are no generations of tracked objects: get_count() counts the
//     collections of the younger generations but no allocations (its first
//     count stays 0); get_objects() and get_referrers() return empty lists;
//     freeze() only resets the counts, and get_freeze_count() is 0. The
//     DEBUG_STATS lines show no objects, DEBUG_COLLECTABLE,
//     DEBUG_UNCOLLECTABLE and DEBUG_SAVEALL find none, and gc.garbage stays
//     empty. get_referents() is the exception: it traverses the objects as
//     gcreferents.go describes, without tp_traverse slots.
//   - is_tracked() follows CPython's rules for objects made and not
//     untracked since: an object is tracked when its type has
//     Py_TPFLAGS_HAVE_GC (a type only when it is a heap type), except an
//     exact tuple, which CPython tracks when it is made only if an item's
//     type has Py_TPFLAGS_HAVE_GC. A collection does not untrack the tuples
//     of untracked items, as CPython's does, and the tuples that CPython
//     makes with PyTuple_New, tracked until a collection, count as made
//     from their items.
//   - is_finalized() is True for an object whose tp_finalize has run
//     (finalize.go keeps the set; CPython has a flag in the object's GC
//     header) and False for any other.
//   - The state of an interpreter's collector is set up on its first use
//     (get_gc_state) where the interpreter's creation has not: an
//     interpreter that pylifecycle.go does not initialize misses
//     _PyGC_Init.

package vm

import (
	"fmt"
	"runtime"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"
)

// NUM_GENERATIONS is the number of generations of the collector. If we
// change this, we need to change the default value in the signature of
// gc.collect.
const NUM_GENERATIONS = 3

// GENERATION_AUTO asks gc_collect_main to choose the generation.
const GENERATION_AUTO = -1

// The debugging flags of the collector (Include/internal/pycore_gc.h).
const (
	_PyGC_DEBUG_STATS         = 1 << 0 /* print collection statistics */
	_PyGC_DEBUG_COLLECTABLE   = 1 << 1 /* print collectable objects */
	_PyGC_DEBUG_UNCOLLECTABLE = 1 << 2 /* print uncollectable objects */
	_PyGC_DEBUG_SAVEALL       = 1 << 5 /* save all garbage in gc.garbage */
	_PyGC_DEBUG_LEAK          = _PyGC_DEBUG_COLLECTABLE |
		_PyGC_DEBUG_UNCOLLECTABLE |
		_PyGC_DEBUG_SAVEALL
)

// _PyGC_Reason says why a collection runs.
type _PyGC_Reason int

const (
	// GC was triggered by heap allocation
	_Py_GC_REASON_HEAP _PyGC_Reason = iota

	// GC was called during shutdown
	_Py_GC_REASON_SHUTDOWN

	// GC was called by gc.collect() or PyGC_Collect()
	_Py_GC_REASON_MANUAL

	// orochi: Py_FinalizeEx called PyGC_Collect (finalizeCollect), which
	// is _Py_GC_REASON_MANUAL in C.
	_Py_GC_REASON_FINALIZE
)

// gc_generation is a generation of the collector. orochi: head, the list
// of the objects of the generation, is gone (see the file's comment).
type gc_generation struct {
	threshold int /* collection threshold */
	count     int /* count of allocations or collections of younger
	   generations */
}

// gc_generation_stats are the statistics of the collections of a
// generation.
type gc_generation_stats struct {
	/* total number of collections */
	collections int
	/* total number of collected objects */
	collected int
	/* total number of uncollectable objects (put into gc.garbage) */
	uncollectable int
	/* total number of objects examined (the candidates of a collection) */
	candidates int
	/* total duration of the collections in seconds */
	duration float64
}

// _gc_runtime_state is the state of the collector of an interpreter
// (interp->gc). orochi: the lists of objects, trash_delete_later and the
// counts of the heap are gone; the fields after longLivedPending are
// orochi's, for the weak references (weakrefobject.go).
type _gc_runtime_state struct {
	/* Is automatic collection enabled? */
	enabled int
	debug   int
	/* linked lists of container objects */
	generations [NUM_GENERATIONS]gc_generation

	/* a permanent generation which won't be collected */
	permanentGeneration gc_generation
	generationStats     [NUM_GENERATIONS]gc_generation_stats
	/* true if we are currently running the collector */
	collecting int
	/* list of uncollectable objects */
	garbage Value
	/* a list of callbacks to be invoked when collection is performed */
	callbacks Value

	/* This is the number of objects that survived the last full
	   collection. It approximates the number of long lived objects
	   tracked by the GC.

	   (by "full collection", we mean a collection of the oldest
	   generation). */
	longLivedTotal int
	/* This is the number of objects that survived all "non-full"
	   collections, and are awaiting to undergo a full collection for
	   the first time. */
	longLivedPending int

	// initialized is set once _PyGC_InitState has run.
	initialized bool

	// staticTypeWeaklists hold the lists of the weak references to the
	// static types in the interpreter (CPython's
	// managed_static_type_state.tp_weaklist).
	staticTypeWeaklists map[*TypeObject]**weakrefList

	// interpWeak is the weak pointer to the interpreter that the lists of
	// weak references hold.
	interpWeak weak.Pointer[Interpreter]

	// weakrefMu guards weakrefPending, which the cleanups of the collected
	// referents (weakrefListCleanup) append to from goroutines of the Go
	// runtime, and the five fields after it.
	weakrefMu sync.Mutex

	// weakrefPending are the lists of the weak references with callbacks
	// whose referents Go has collected, in the order of their cleanups.
	weakrefPending []*weakrefList

	// weakrefCalls are the callbacks of the list that comes before those: its
	// weak references are cleared.
	weakrefCalls []weakrefCall

	// weakrefRunning is set while a thread of the interpreter calls the
	// pending callbacks. A nested _Py_RunGC, reached when a callback's own
	// frame checks the eval breaker, returns instead of running the next
	// callbacks inside the first one. weakrefPass counts the passes.
	weakrefRunning bool
	weakrefPass    uint64

	// weakrefWaits are the callbacks that wait until their package has
	// returned (weakrefwait.go).
	weakrefWaits weakrefWaits

	// weakrefGC decides on collections for the referents of these lists
	// (weakrefgc.go).
	weakrefGC weakrefGCState

	// callbackLists is the number of the lists of weak references with
	// callbacks whose referents Go has not collected yet (setHasCallbacks
	// and weakrefListCleanup): a collection can still find one of them.
	// Lists that have only callbacks whose work no program can see
	// (quietWeakrefCallback) do not count. earlyLists is the number of those
	// among them that have only callbacks that do nothing any more once the
	// finalization of the interpreter has begun (earlyWeakrefCallback).
	callbackLists, earlyLists atomic.Int64
	// finalizeClass is weakref.finalize when earlyLists counts one of its
	// objects (finalizeHasRun): the first such class, if a program loads
	// weakref again.
	finalizeClass Value
}

// GCState is the state of the collector of an interpreter.
type GCState = _gc_runtime_state

// get_gc_state returns the state of the collector of the interpreter of
// ts. orochi: C's takes the current interpreter. The state is set up on
// first use: _PyGC_InitState (with the static initializer of interp->gc)
// and _PyGC_Init, which CPython calls when it makes the interpreter.
func get_gc_state(ts *ThreadState) *GCState {
	gcstate := &ts.interp.gc
	if !gcstate.initialized {
		_PyGC_InitState(gcstate)
	}
	if gcstate.garbage.IsNULL() {
		_PyGC_Init(ts.interp)
	}
	return gcstate
}

// _PyGC_InitState sets up the state of the collector. orochi: with the
// values of C's static initializer (_PyInterpreterState_INIT); there are
// no list heads to set up.
func _PyGC_InitState(gcstate *GCState) {
	gcstate.enabled = 1
	gcstate.generations[0].threshold = 2000
	gcstate.generations[1].threshold = 10
	gcstate.generations[2].threshold = 10
	gcstate.initialized = true
}

// frameSweepSentinel observes Go's GC cycles. It holds its interpreter
// weakly: when the interpreter has ended (interp_is_open) or is gone, the
// finalizer simply does not re-arm itself, and the sentinel dies too.
type frameSweepSentinel struct {
	interp weak.Pointer[Interpreter]
}

// startFrameSweepSentinel arranges a frame sweep request after every Go GC
// cycle. The finalizer runs on a runtime goroutine, so it only sets eval
// breaker bits; Python threads sweep when they next hold the GIL.
func startFrameSweepSentinel(interp *Interpreter) {
	sentinel := &frameSweepSentinel{interp: interp_opens(interp)}
	runtime.SetFinalizer(sentinel, frameSweepCycle)
}

// frameSweepCycle runs once per Go GC cycle and re-arms itself. It must not
// run Python code or sweep frames here: it neither holds the GIL nor runs
// on a Python thread. It also checks the memory limit (memlimit.go) and lowers
// the base of the unwindings (finalize_unwind.go). A mistake in one of these ends
// the run of interp and does not keep the others from their turn.
func frameSweepCycle(sentinel *frameSweepSentinel) {
	if !interp_is_open(sentinel.interp) {
		return
	}
	interp := sentinel.interp.Value()
	if interp == nil {
		return
	}
	defer runtime.SetFinalizer(sentinel, frameSweepCycle)
	rt := interp.runtime
	run_guard(rt, func() {
		_Py_set_eval_breaker_bit_all(interp, _PY_FRAME_SWEEP_BIT)
		interp.gc.weakrefGC.cycled(interp.gc.weakrefGC.made.Load())
	})
	run_guard(rt, func() { mem_cycle(interp) })
	run_guard(rt, unwindCycle)
}

// _PyGC_Init makes gc.garbage and gc.callbacks of interp.
func _PyGC_Init(interp *Interpreter) PyStatus {
	gcstate := &interp.gc

	gcstate.garbage = PyList_New(0).value()

	gcstate.callbacks = PyList_New(0).value()

	return _PyStatus_OK()
}

// gc_list_size returns the number of objects of gen. orochi: the
// generations keep no objects (see the file's comment).
func gc_list_size(gen *gc_generation) int { return 0 }

// show_stats_each_generations shows stats for objects in each
// generations.
func show_stats_each_generations(ts *ThreadState, gcstate *GCState) {
	var buf strings.Builder // char buf[100]

	for i := 0; i < NUM_GENERATIONS && buf.Len() < 100; i++ {
		fmt.Fprintf(&buf, " %d", gc_list_size(&gcstate.generations[i]))
	}

	PySys_FormatStderr(ts,
		"gc: objects in each generation:%s\n"+
			"gc: objects in permanent generation: %zd\n",
		buf.String(), gc_list_size(&gcstate.permanentGeneration))
}

/* Invoke progress callbacks to notify clients that garbage collection
 * is starting or stopping
 */
func invoke_gc_callback(ts *ThreadState, phase string,
	generation int, stats *gc_generation_stats) {
	/* we may get called very early */
	gcstate := &ts.interp.gc
	if gcstate.callbacks.IsNULL() {
		return
	}

	/* The local variable cannot be rebound, check it for sanity */
	callbacks := asList(gcstate.callbacks)
	info := NULL
	if PyList_GET_SIZE(callbacks) != 0 {
		// Py_BuildValue("{sisnsnsnsd}", ...)
		info = PyDict_New()
		if PyDict_SetItemString(ts, info, "generation", PyLong_FromLong(int64(generation))) < 0 ||
			PyDict_SetItemString(ts, info, "collected", PyLong_FromSsize_t(stats.collected)) < 0 ||
			PyDict_SetItemString(ts, info, "uncollectable", PyLong_FromSsize_t(stats.uncollectable)) < 0 ||
			PyDict_SetItemString(ts, info, "candidates", PyLong_FromSsize_t(stats.candidates)) < 0 ||
			PyDict_SetItemString(ts, info, "duration", PyFloat_FromDouble(stats.duration)) < 0 {
			PyErr_FormatUnraisable(ts, "Exception ignored on invoking gc callbacks")
			return
		}
	}

	phase_obj := PyUnicode_FromString(phase)

	stack := []Value{phase_obj, info}
	for i := 0; i < PyList_GET_SIZE(callbacks); i++ {
		cb := PyList_GET_ITEM(callbacks, i)
		r := PyObject_Vectorcall(ts, cb, stack, nil)
		if r.IsNULL() {
			PyErr_FormatUnraisable(ts, "Exception ignored while "+
				"calling GC callback %R", cb)
		}
	}
}

/* Find the oldest generation (highest numbered) where the count
 * exceeds the threshold.  Objects in the that generation and
 * generations younger than it will be collected. */
func gc_select_generation(gcstate *GCState) int {
	for i := NUM_GENERATIONS - 1; i >= 0; i-- {
		if gcstate.generations[i].count > gcstate.generations[i].threshold {
			/* Avoid quadratic performance degradation in number
			   of tracked objects (see also issue #4074):

			   To limit the cost of garbage collection, there are two strategies;
			     - make each collection faster, e.g. by scanning fewer objects
			     - do less collections
			   This heuristic is about the latter strategy.

			   In addition to the various configurable thresholds, we only trigger a
			   full collection if the ratio

			    long_lived_pending / long_lived_total

			   is above a given value (hardwired to 25%).

			   The reason is that, while "non-full" collections (i.e., collections of
			   the young and middle generations) will always examine roughly the same
			   number of objects -- determined by the aforementioned thresholds --,
			   the cost of a full collection is proportional to the total number of
			   long-lived objects, which is virtually unbounded.

			   Indeed, it has been remarked that doing a full collection every
			   <constant number> of object creations entails a dramatic performance
			   degradation in workloads which consist in creating and storing lots of
			   long-lived objects (e.g. building a large list of GC-tracked objects would
			   show quadratic performance, instead of linear as expected: see issue #4074).

			   Using the above ratio, instead, yields amortized linear performance in
			   the total number of objects (the effect of which can be summarized
			   thusly: "each full garbage collection is more and more costly as the
			   number of objects grows, but we do fewer and fewer of them").

			   This heuristic was suggested by Martin von Löwis on python-dev in
			   June 2008. His original analysis and proposal can be found at:
			   http://mail.python.org/pipermail/python-dev/2008-June/080579.html
			*/
			if i == NUM_GENERATIONS-1 &&
				gcstate.longLivedPending < gcstate.longLivedTotal/4 {
				continue
			}
			return i
		}
	}
	return -1
}

/* This is the main function.  Read this to understand how the
 * collection process works. */
// orochi: Go's collector does the work of deduce_unreachable,
// handle_weakref_callbacks, finalize_garbage, clear_weakrefs and
// delete_garbage (collectGoGarbage),
// and the callbacks of the weak references to what it collected run
// (runPendingWeakrefCallbacks); m and n stay 0 (see the file's comment).
func gc_collect_main(ts *ThreadState, generation int, reason _PyGC_Reason) int {
	m := 0 /* # objects collected */
	n := 0 /* # unreachable objects that couldn't be collected */
	var t1 time.Time
	var stats gc_generation_stats
	gcstate := get_gc_state(ts)

	if gcstate.collecting != 0 {
		// Don't start a garbage collection if one is already in progress.
		return 0
	}
	gcstate.collecting = 1
	returned := false
	defer func() {
		if !returned { // a panic of the host's, in a callback or a finalizer
			gcstate.collecting = 0
		}
	}()

	if generation == GENERATION_AUTO {
		// Select the oldest generation that needs collecting. We will collect
		// objects from that generation and all generations younger than it.
		generation = gc_select_generation(gcstate)
		if generation < 0 {
			// No generation needs to be collected.
			gcstate.collecting = 0
			returned = true
			return 0
		}
	}

	if reason != _Py_GC_REASON_SHUTDOWN {
		var start_stats gc_generation_stats
		invoke_gc_callback(ts, "start", generation, &start_stats)
	}

	if gcstate.debug&_PyGC_DEBUG_STATS != 0 {
		PySys_WriteStderr(ts, "gc: collecting generation %d...\n", generation)
		show_stats_each_generations(ts, gcstate)
	}
	// orochi: PyTime_PerfCounterRaw is Go's monotonic clock.
	t1 = time.Now()

	/* update collection and allocation counters */
	if generation+1 < NUM_GENERATIONS {
		gcstate.generations[generation+1].count += 1
	}
	for i := 0; i <= generation; i++ {
		gcstate.generations[i].count = 0
	}

	// orochi: in place of finding the unreachable objects, clearing
	// their weak references, calling the callbacks and finalizers and
	// clearing the objects. A collection of the interpreter's finalization
	// whose Go collection could find nothing that runs code (no object
	// with a Go finalizer, no weak reference callback, no release of a
	// handle waits for one: shutdownCollectionFinds) runs what is queued
	// already and leaves the memory to Go's next collection.
	shutdown := reason == _Py_GC_REASON_SHUTDOWN || reason == _Py_GC_REASON_FINALIZE &&
		gcstate.debug == 0 && PyList_GET_SIZE(asList(gcstate.callbacks)) == 0
	if !shutdown || shutdownCollectionFinds(ts) {
		// orochi: frames and datastack slots can still hold references
		// that CPython's reference counts dropped. Drop those stale
		// references in every thread before Go's collector traces the
		// heap.
		python_sweep_all_frames(ts)
		if shutdown {
			shutdownGoCollections.Add(1)
		}
		ts.interp.fin.demote(ts)
		collectGoGarbage()
	}
	finalizeCollected(ts, shutdown)
	runPendingWeakrefCallbacks(ts)

	// orochi: stats.candidates stays 0 like m and n: Go does not tell
	// how many objects its collector examined.
	stats.duration = time.Since(t1).Seconds()
	if gcstate.debug&_PyGC_DEBUG_STATS != 0 {
		d := stats.duration
		// orochi: PySys_WriteStderr formats with Go's fmt, where %zd is
		// %d.
		PySys_WriteStderr(ts,
			"gc: done, %d unreachable, %d uncollectable, %.4fs elapsed\n",
			n+m, n, d)
	}

	if PyErr_Occurred(ts) != nil {
		if reason == _Py_GC_REASON_SHUTDOWN {
			PyErr_Clear(ts)
		} else {
			PyErr_FormatUnraisable(ts, "Exception ignored in garbage collection")
		}
	}

	/* Update stats */
	stats.collected = m
	stats.uncollectable = n
	cur_stats := &gcstate.generationStats[generation]
	cur_stats.collections++
	cur_stats.collected += stats.collected
	cur_stats.uncollectable += stats.uncollectable
	cur_stats.candidates += stats.candidates
	cur_stats.duration += stats.duration

	if reason != _Py_GC_REASON_SHUTDOWN {
		invoke_gc_callback(ts, "stop", generation, &stats)
	}

	gcstate.collecting = 0
	returned = true
	return n + m
}

// shutdownCollectionFinds reports whether a Go collection at the
// finalization of ts's interpreter can change what the program sees: when
// it can find something whose finalizer, weak reference callback or release
// then runs (a list of weak references with callbacks whose referent Go has
// not collected, a release of a handle, finalizerReleaseRegistered, whose
// object Go has not collected, a cursor or a Blob of sqlite3 that has a lock,
// or a live object of the registry that still has its Go finalizer,
// finEntry.armed), or when an audit hook or the output of -v can
// see which modules the first collection of finalize_modules leaves alive;
// no other code of the program runs during the rest of the finalization.
//
// A callback or a finalizer that does nothing at this point is no reason to
// collect (earlyWeakrefCallback, registerFinalizerIdle): that of an event loop
// or a database that the program has closed, say. finalizeLiveObjects calls
// these finalizers. A collection takes processor time in proportion to the heap of
// the process, which is the host's where the interpreter is embedded. They
// count while there is an object whose end can need a message
// (reportsWait), so that the messages come before the modules go.
// The standard streams that the sys module holds, or held at an earlier
// collection of the finalization, are not counted among the armed objects
// (sysStreamsHeld): no collection finds them while sys holds them, and their
// finalizers run no code of the program. finalize_modules flushes them before
// it clears the sys module, and the last finalizeLiveObjects of Py_FinalizeEx
// finalizes them. Nothing else that a collection does is seen: the
// collector runs no callbacks of gc.callbacks at the finalization, and
// orochi's gc.garbage is not filled by it.
func shutdownCollectionFinds(ts *ThreadState) bool {
	interp := ts.interp
	for _, o := range sysStreamsHeld(ts) {
		if !slices.Contains(interp.fin.sysStreams, o) {
			interp.fin.sysStreams = append(interp.fin.sysStreams, o)
		}
	}
	interp.fin.demote(ts) // registers the generators that have a finalizer
	lists := interp.gc.callbackLists.Load()
	reports := interp.fin.reportsWait(ts)
	if !reports && finalizeHasRun(ts) {
		lists -= interp.gc.earlyLists.Load()
	}
	if lists > 0 || interp.fin.releases.Load() > 0 || interp.fin.locksHeld != nil && interp.fin.locksHeld() ||
		codeTraced(ts) || should_audit(interp) != 0 || _PyInterpreterState_GetConfig(interp).Verbose != 0 {
		return true
	}
	if reports {
		return interp.fin.armedExcept(interp.fin.sysStreams)
	}
	return interp.fin.armedVisible(ts, interp.fin.sysStreams)
}

// shutdownGoCollections counts the Go collections that the collections of
// interpreters' finalization ran (gc_collect_main and finalizeCollected),
// for tests.
var shutdownGoCollections atomic.Int64

// collectGoGarbage runs Go's collector and waits until Go has run the
// cleanups of the objects that it found unreachable, which queue the lists
// of their weak references (weakrefListCleanup), and the finalizers of the
// objects with Go finalizers, which queue them for tp_finalize
// (finalizerEnqueue), a second at most: a cleanup or finalizer that takes
// longer, say one of another package that blocks, leaves the ones after it
// to a later collection. (orochi's.)
func collectGoGarbage() {
	n := goCollections.begun.Add(1)
	// runtime.GC returns once the collection has swept the heap, when the
	// cleanups and finalizers of the unreachable objects are queued.
	runtime.GC()
	if waitGoFinalizers(time.Second) {
		for e := goCollections.ended.Load(); e < n && !goCollections.ended.CompareAndSwap(e, n); {
			e = goCollections.ended.Load()
		}
	}
}

// goCollections counts the calls of collectGoGarbage. ended is the number of the
// newest one after which Go had run all that the collection queued: what was
// unreachable before it began has been found by then.
var goCollections struct {
	begun, ended atomic.Uint64
}

// waitGoFinalizers waits until Go has run the cleanups and finalizers that a
// collection has queued, but no longer than limit (patience), and reports
// whether it has.
// One counts as executed once it has run.
func waitGoFinalizers(limit time.Duration) bool {
	queued, ran := goFinalizers()
	for wait := waitAtMost(limit); ran[0] < queued[0] || ran[1] < queued[1]; _, ran = goFinalizers() {
		if wait.over() {
			return false
		}
		time.Sleep(50 * time.Microsecond)
	}
	return true
}

// goFinalizers returns how many cleanups, and how many finalizers, Go has queued
// and run so far.
func goFinalizers() (queued, ran [2]uint64) {
	samples := [4]metrics.Sample{
		{Name: "/gc/cleanups/queued:cleanups"},
		{Name: "/gc/finalizers/queued:finalizers"},
		{Name: "/gc/cleanups/executed:cleanups"},
		{Name: "/gc/finalizers/executed:finalizers"},
	}
	metrics.Read(samples[:])
	for i := range samples {
		if samples[i].Value.Kind() != metrics.KindUint64 {
			return [2]uint64{}, [2]uint64{}
		}
	}
	for i := range queued {
		queued[i], ran[i] = samples[i].Value.Uint64(), samples[2+i].Value.Uint64()
	}
	return queued, ran
}

// _PyGC_GetReferrers returns the list of the tracked objects that refer to
// any of objs. orochi: there are no lists of tracked objects to search
// (see the file's comment), so the list is empty.
func _PyGC_GetReferrers(interp *Interpreter, objs Value) Value {
	result := PyList_New(0).value()
	return result
}

// _PyGC_GetObjects returns the list of the objects that the collector
// tracks in generation, or in all of them when generation is -1.
// orochi: the generations keep no objects (see the file's comment), so
// the list is empty.
func _PyGC_GetObjects(interp *Interpreter, generation int) Value {
	result := PyList_New(0).value()
	return result
}

// _PyGC_Freeze moves the tracked objects to the permanent generation.
// orochi: there are no objects to move; the counts are reset.
func _PyGC_Freeze(interp *Interpreter) {
	gcstate := &interp.gc
	for i := 0; i < NUM_GENERATIONS; i++ {
		gcstate.generations[i].count = 0
	}
}

// _PyGC_Unfreeze moves the objects of the permanent generation to the
// oldest generation. orochi: there are none.
func _PyGC_Unfreeze(interp *Interpreter) {
}

// _PyGC_GetFreezeCount returns the number of objects in the permanent
// generation.
func _PyGC_GetFreezeCount(interp *Interpreter) int {
	gcstate := &interp.gc
	return gc_list_size(&gcstate.permanentGeneration)
}

/* C API for controlling the state of the garbage collector */

// PyGC_Enable enables the collector and returns its previous state.
func PyGC_Enable(ts *ThreadState) int {
	gcstate := get_gc_state(ts)
	old_state := gcstate.enabled
	gcstate.enabled = 1
	return old_state
}

// PyGC_Disable disables the collector and returns its previous state.
func PyGC_Disable(ts *ThreadState) int {
	gcstate := get_gc_state(ts)
	old_state := gcstate.enabled
	gcstate.enabled = 0
	return old_state
}

// PyGC_IsEnabled returns the state of the collector.
func PyGC_IsEnabled(ts *ThreadState) int {
	gcstate := get_gc_state(ts)
	return gcstate.enabled
}

/* Public API to invoke gc.collect() from C */
func PyGC_Collect(ts *ThreadState) int { return collectIfEnabled(ts, _Py_GC_REASON_MANUAL) }

// finalizeCollect is the PyGC_Collect of Py_FinalizeEx. It runs Go's
// collector, as the later collections of the finalization do, only when the
// program can see what that does (shutdownCollectionFinds), or has callbacks
// in gc.callbacks or debugging flags.
func finalizeCollect(ts *ThreadState) int { return collectIfEnabled(ts, _Py_GC_REASON_FINALIZE) }

func collectIfEnabled(ts *ThreadState, reason _PyGC_Reason) int {
	gcstate := get_gc_state(ts)

	if gcstate.enabled == 0 {
		return 0
	}

	exc := PyErr_GetRaisedException(ts)
	n := gc_collect_main(ts, NUM_GENERATIONS-1, reason)
	PyErr_SetRaisedException(ts, exc)

	return n
}

// _PyGC_Collect runs a collection of generation for reason.
func _PyGC_Collect(ts *ThreadState, generation int, reason _PyGC_Reason) int {
	return gc_collect_main(ts, generation, reason)
}

// _PyGC_CollectNoFail runs a full collection at shutdown.
func _PyGC_CollectNoFail(ts *ThreadState) {
	/* Ideally, this function is only called on interpreter shutdown,
	   and therefore not recursively.  Unfortunately, when there are daemon
	   threads, a daemon thread can start a cyclic garbage collection
	   during interpreter shutdown (and then never finish it).
	   See http://bugs.python.org/issue8713#msg195178 for an example.
	*/
	gc_collect_main(ts, NUM_GENERATIONS-1, _Py_GC_REASON_SHUTDOWN)
}

// _PyGC_DumpShutdownStats warns, at the finalization of interp, about the
// objects left in gc.garbage (finalize_modules in pylifecycle.go calls
// it). orochi: the collector puts none there (see the file's comment);
// what a program appends is warned about.
func _PyGC_DumpShutdownStats(ts *ThreadState, interp *Interpreter) {
	gcstate := &interp.gc
	if gcstate.debug&_PyGC_DEBUG_SAVEALL == 0 &&
		!gcstate.garbage.IsNULL() && PyList_GET_SIZE(asList(gcstate.garbage)) > 0 {
		var message string
		if gcstate.debug&_PyGC_DEBUG_UNCOLLECTABLE != 0 {
			message = "gc: %zd uncollectable objects at shutdown"
		} else {
			message = "gc: %zd uncollectable objects at shutdown; " +
				"use gc.set_debug(gc.DEBUG_UNCOLLECTABLE) to list them"
		}
		/* PyErr_WarnFormat does too many things and we are at shutdown,
		   the warnings module's dependencies (e.g. linecache) may be gone
		   already. */
		module := "gc"
		if PyErr_WarnExplicitFormat(ts, PyExc_ResourceWarning, "gc", 0,
			&module, NULL, message,
			PyList_GET_SIZE(asList(gcstate.garbage))) != 0 {
			PyErr_FormatUnraisable(ts, "Exception ignored in GC shutdown")
		}
		if gcstate.debug&_PyGC_DEBUG_UNCOLLECTABLE != 0 {
			var repr, bytes Value
			repr = PyObject_Repr(ts, gcstate.garbage)
			if !repr.IsNULL() {
				bytes = PyUnicode_EncodeFSDefault(ts, repr)
			}
			if repr.IsNULL() || bytes.IsNULL() {
				PyErr_FormatUnraisable(ts, "Exception ignored in GC shutdown while formatting garbage")
			} else {
				// orochi: PySys_WriteStderr formats with Go's fmt.
				PySys_WriteStderr(ts,
					"      %s\n",
					PyBytes_AS_STRING(bytes),
				)
			}
		}
	}
}

// _Py_ScheduleGC asks the evaluation loop of ts to run _Py_RunGC at its
// next check of the eval breaker (_Py_HandlePending).
//
// orochi: allocations do not schedule collections (_PyObject_GC_Link is
// not translated); the cleanups of the referents of weak references
// schedule one on the interpreter's thread states (weakrefListCleanup in
// weakrefobject.go), from a goroutine of the Go runtime.
func _Py_ScheduleGC(tstate *ThreadState) {
	if !_Py_eval_breaker_bit_is_set(tstate, _PY_GC_SCHEDULED_BIT) {
		_Py_set_eval_breaker_bit(tstate, _PY_GC_SCHEDULED_BIT)
	}
}

// scheduleGCAll is _Py_ScheduleGC for each thread state of interp: whichever
// runs Python code first runs what is queued.
func scheduleGCAll(interp *Interpreter) {
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for t := interp.threads.head; t != nil; t = t.next {
		_Py_ScheduleGC(t)
	}
}

// _Py_RunGC runs the collection that _Py_ScheduleGC scheduled.
//
// orochi: CPython's runs an automatic collection (GENERATION_AUTO,
// _Py_GC_REASON_HEAP) when the collector is enabled, which calls the
// callbacks of the weak references to the unreachable objects it finds.
// Here Go's collector has found them already, and this calls the
// callbacks of the weak references to the referents it has collected
// (runPendingWeakrefCallbacks in weakrefobject.go), enabled or not, as
// CPython calls those of referents that reference counting frees.
//
// Those finalizers and callbacks are of objects that died before this
// point, where CPython ran them as the objects died, before the signals
// that are pending now arrived. So a collection that finds a signal whose
// handler the thread of tstate is to run, at its start or between two of
// them, stays scheduled, for the next eval-breaker check, which comes after
// the handlers start. Run first, the
// callbacks would run those handlers (the eval-breaker check of the first
// callback's RESUME; PyErr_CheckSignals calls this before the handlers),
// and a handler's exception, a KeyboardInterrupt, would end the callback,
// reported as unraisable (handle_callback), and not reach the code that
// the signal interrupted, as it does in CPython. While the thread has the
// lock of a buffered file only some of them run (runInFileCall in dropped.go).
// A callback whose package is on the stack waits for its return
// (weakrefwait.go), unless the whole run was idle. It also starts the collection
// that new weak references with callbacks ask for (weakrefgc.go).
func _Py_RunGC(tstate *ThreadState) {
	if tstate.unwinds { // no Python code runs (greenletobject.go)
		tstate.interp.fin.runQueueNative(tstate)
		return
	}
	if tstate.interp.finalizing != 0 && selectsForExit(tstate) {
		tstate.interp.fin.runQueueNative(tstate)
		if idle_queued(tstate.interp) {
			_Py_ScheduleGC(tstate) // for the first check after it
		}
		return
	}
	if !signalHandlersPending(tstate) {
		if tstate.rawFile == 0 {
			idle := tstate.interp.fin.idleWake.Swap(false)
			runFinalizerQueue(tstate, true)
			runWeakrefQueue(tstate, true, idle)
			if tstate.interp.gc.weakrefGC.due {
				tstate.interp.gc.weakrefGC.start(tstate)
			}
		} else {
			tstate.interp.fin.runInFileCall(tstate)
		}
	}
	if signalHandlersPending(tstate) || tstate.rawFile > 0 && idle_queued(tstate.interp) {
		_Py_ScheduleGC(tstate)
	}
}

// _PyType_IS_GC reports whether the instances of t are objects of the
// collector.
func _PyType_IS_GC(t *TypeObject) bool { return _PyType_HasFeature(t, Py_TPFLAGS_HAVE_GC) }

// _PyObject_IS_GC reports whether obj is an object of the collector (the
// fast inlined version of PyObject_IS_GC()).
func _PyObject_IS_GC(obj Value) bool {
	typ := Py_TYPE(obj)
	// orochi: tp_is_gc, which type alone has (type_is_gc, which its
	// subclasses inherit), is the check of the types: those of the
	// collector are the heap types.
	return _PyType_IS_GC(typ) &&
		(!PyType_Check(obj) || _PyType_IsHeapType(asType(obj)))
}

// _PyObject_GC_IS_TRACKED reports whether the collector tracks obj, an
// object of the collector. orochi: there are no lists of tracked
// objects; obj is tracked unless CPython makes it untracked: an exact
// tuple, which is tracked when it is made only if an item may be
// tracked (maybe_tracked in tupleobject.c: its type has
// Py_TPFLAGS_HAVE_GC), and the empty tuple, the untracked singleton. A
// tuple of NULL items, being made, is tracked, as PyTuple_New makes it.
// frozensetIsTracked knows it of an exact frozenset
// (_PyFrozenSet_MaybeUntrack).
func _PyObject_GC_IS_TRACKED(obj Value) bool {
	if PyTuple_CheckExact(obj) {
		for _, item := range asTuple(obj).ObItem {
			if item.IsNULL() || _PyType_IS_GC(Py_TYPE(item)) {
				return true
			}
		}
		return false
	}
	if PyFrozenSet_CheckExact(obj) {
		return frozensetIsTracked(asSet(obj))
	}
	return true
}

// _PyObject_GC_MAY_BE_TRACKED reports whether obj may be tracked by the
// collector: an object of the collector that is not an untracked tuple.
func _PyObject_GC_MAY_BE_TRACKED(obj Value) bool {
	if !_PyObject_IS_GC(obj) {
		return false
	}
	if PyTuple_CheckExact(obj) {
		return _PyObject_GC_IS_TRACKED(obj)
	}
	return true
}

// PyObject_GC_IsTracked reports (1) whether the collector tracks obj.
func PyObject_GC_IsTracked(obj Value) int {
	if _PyObject_IS_GC(obj) && _PyObject_GC_IS_TRACKED(obj) {
		return 1
	}
	return 0
}

// PyObject_GC_IsFinalized reports (1) whether the collector has finalized
// obj.
func PyObject_GC_IsFinalized(obj Value) int {
	if _PyObject_IS_GC(obj) && _PyGC_FINALIZED(obj) {
		return 1
	}
	return 0
}

// The rest translates Modules/gcmodule.c, with the argument parsing of
// Modules/clinic/gcmodule.c.h before each function it parses for.

/*[clinic input]
module gc
[clinic start generated code]*/

const gc_enable__doc__ = "enable($module, /)\n" +
	"--\n" +
	"\n" +
	"Enable automatic garbage collection."

func gc_enable(ts *ThreadState, module Value) Value {
	return gc_enable_impl(ts, module)
}

/*[clinic input]
gc.enable

Enable automatic garbage collection.
[clinic start generated code]*/

func gc_enable_impl(ts *ThreadState, module Value) Value {
	PyGC_Enable(ts)
	return Py_None
}

const gc_disable__doc__ = "disable($module, /)\n" +
	"--\n" +
	"\n" +
	"Disable automatic garbage collection."

func gc_disable(ts *ThreadState, module Value) Value {
	return gc_disable_impl(ts, module)
}

/*[clinic input]
gc.disable

Disable automatic garbage collection.
[clinic start generated code]*/

func gc_disable_impl(ts *ThreadState, module Value) Value {
	PyGC_Disable(ts)
	return Py_None
}

const gc_isenabled__doc__ = "isenabled($module, /)\n" +
	"--\n" +
	"\n" +
	"Returns true if automatic garbage collection is enabled."

func gc_isenabled(ts *ThreadState, module Value) Value {
	return_value := NULL
	var _return_value int

	_return_value = gc_isenabled_impl(ts, module)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

/*[clinic input]
gc.isenabled -> bool

Returns true if automatic garbage collection is enabled.
[clinic start generated code]*/

func gc_isenabled_impl(ts *ThreadState, module Value) int {
	return PyGC_IsEnabled(ts)
}

const gc_collect__doc__ = "collect($module, /, generation=2)\n" +
	"--\n" +
	"\n" +
	"Run the garbage collector.\n" +
	"\n" +
	"With no arguments, run a full collection.  The optional argument\n" +
	"may be an integer specifying which generation to collect.  A ValueError\n" +
	"is raised if the generation number is invalid.\n" +
	"\n" +
	"The number of unreachable objects is returned."

var gc_collect_parser = _PyArg_Parser{
	keywords: []string{"generation"},
	fname:    "collect",
}

func gc_collect(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	noptargs := len(args) // nargs + len(kwnames) - 0
	generation := NUM_GENERATIONS - 1
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &gc_collect_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	generation = PyLong_AsInt(ts, args[0])
	if generation == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_pos:
	_return_value = gc_collect_impl(ts, module, generation)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	return return_value
}

/*[clinic input]
gc.collect -> Py_ssize_t

    generation: int(c_default="NUM_GENERATIONS - 1") = 2

Run the garbage collector.

With no arguments, run a full collection.  The optional argument
may be an integer specifying which generation to collect.  A ValueError
is raised if the generation number is invalid.

The number of unreachable objects is returned.
[clinic start generated code]*/

func gc_collect_impl(ts *ThreadState, module Value, generation int) int {
	if generation < 0 || generation >= NUM_GENERATIONS {
		PyErr_SetString(ts, PyExc_ValueError, "invalid generation")
		return -1
	}

	return _PyGC_Collect(ts, generation, _Py_GC_REASON_MANUAL)
}

const gc_set_debug__doc__ = "set_debug($module, flags, /)\n" +
	"--\n" +
	"\n" +
	"Set the garbage collection debugging flags.\n" +
	"\n" +
	"  flags\n" +
	"    An integer that can have the following bits turned on:\n" +
	"      DEBUG_STATS - Print statistics during collection.\n" +
	"      DEBUG_COLLECTABLE - Print collectable objects found.\n" +
	"      DEBUG_UNCOLLECTABLE - Print unreachable but uncollectable objects\n" +
	"        found.\n" +
	"      DEBUG_SAVEALL - Save objects to gc.garbage rather than freeing them.\n" +
	"      DEBUG_LEAK - Debug leaking programs (everything but STATS).\n" +
	"\n" +
	"Debugging information is written to sys.stderr."

func gc_set_debug(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var flags int

	flags = PyLong_AsInt(ts, arg)
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = gc_set_debug_impl(ts, module, flags)

exit:
	return return_value
}

/*[clinic input]
gc.set_debug

    flags: int
        An integer that can have the following bits turned on:
          DEBUG_STATS - Print statistics during collection.
          DEBUG_COLLECTABLE - Print collectable objects found.
          DEBUG_UNCOLLECTABLE - Print unreachable but uncollectable objects
            found.
          DEBUG_SAVEALL - Save objects to gc.garbage rather than freeing them.
          DEBUG_LEAK - Debug leaking programs (everything but STATS).
    /

Set the garbage collection debugging flags.

Debugging information is written to sys.stderr.
[clinic start generated code]*/

func gc_set_debug_impl(ts *ThreadState, module Value, flags int) Value {
	gcstate := get_gc_state(ts)
	gcstate.debug = flags
	return Py_None
}

const gc_get_debug__doc__ = "get_debug($module, /)\n" +
	"--\n" +
	"\n" +
	"Get the garbage collection debugging flags."

func gc_get_debug(ts *ThreadState, module Value) Value {
	return_value := NULL
	var _return_value int

	_return_value = gc_get_debug_impl(ts, module)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

/*[clinic input]
gc.get_debug -> int

Get the garbage collection debugging flags.
[clinic start generated code]*/

func gc_get_debug_impl(ts *ThreadState, module Value) int {
	gcstate := get_gc_state(ts)
	return gcstate.debug
}

const gc_set_threshold__doc__ = "set_threshold(threshold0, [threshold1, [threshold2]])\n" +
	"Set the collection thresholds (the collection frequency).\n" +
	"\n" +
	"Setting 'threshold0' to zero disables collection."

func gc_set_threshold(ts *ThreadState, module Value, args *TupleObject) Value {
	return_value := NULL
	var threshold0 int
	group_right_1 := 0
	threshold1 := 0
	group_right_2 := 0
	threshold2 := 0

	switch PyTuple_GET_SIZE(args) {
	case 1:
		if !PyArg_ParseTuple(ts, args, "i:set_threshold", &threshold0) {
			goto exit
		}
	case 2:
		if !PyArg_ParseTuple(ts, args, "ii:set_threshold", &threshold0, &threshold1) {
			goto exit
		}
		group_right_1 = 1
	case 3:
		if !PyArg_ParseTuple(ts, args, "iii:set_threshold", &threshold0, &threshold1, &threshold2) {
			goto exit
		}
		group_right_1 = 1
		group_right_2 = 1
	default:
		PyErr_SetString(ts, PyExc_TypeError, "gc.set_threshold requires 1 to 3 arguments")
		goto exit
	}
	return_value = gc_set_threshold_impl(ts, module, threshold0, group_right_1, threshold1, group_right_2, threshold2)

exit:
	return return_value
}

/*[clinic input]
gc.set_threshold

    threshold0: int
    [
    threshold1: int
    [
    threshold2: int
    ]
    ]
    /

Set the collection thresholds (the collection frequency).

Setting 'threshold0' to zero disables collection.
[clinic start generated code]*/

func gc_set_threshold_impl(ts *ThreadState, module Value, threshold0 int, group_right_1 int,
	threshold1 int, group_right_2 int, threshold2 int) Value {
	gcstate := get_gc_state(ts)

	gcstate.generations[0].threshold = threshold0
	if group_right_1 != 0 {
		gcstate.generations[1].threshold = threshold1
	}
	if group_right_2 != 0 {
		gcstate.generations[2].threshold = threshold2
	}
	return Py_None
}

const gc_get_threshold__doc__ = "get_threshold($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the current collection thresholds."

func gc_get_threshold(ts *ThreadState, module Value) Value {
	return gc_get_threshold_impl(ts, module)
}

/*[clinic input]
gc.get_threshold

Return the current collection thresholds.
[clinic start generated code]*/

func gc_get_threshold_impl(ts *ThreadState, module Value) Value {
	gcstate := get_gc_state(ts)
	// Py_BuildValue("(iii)", ...)
	return PyTuple_Pack(
		PyLong_FromLong(int64(gcstate.generations[0].threshold)),
		PyLong_FromLong(int64(gcstate.generations[1].threshold)),
		PyLong_FromLong(int64(gcstate.generations[2].threshold)))
}

const gc_get_count__doc__ = "get_count($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a three-tuple of the current collection counts."

func gc_get_count(ts *ThreadState, module Value) Value {
	return gc_get_count_impl(ts, module)
}

/*[clinic input]
gc.get_count

Return a three-tuple of the current collection counts.
[clinic start generated code]*/

func gc_get_count_impl(ts *ThreadState, module Value) Value {
	gcstate := get_gc_state(ts)

	// Py_BuildValue("(iii)", ...)
	return PyTuple_Pack(
		PyLong_FromLong(int64(gcstate.generations[0].count)),
		PyLong_FromLong(int64(gcstate.generations[1].count)),
		PyLong_FromLong(int64(gcstate.generations[2].count)))
}

const gc_get_referrers__doc__ = "get_referrers($module, /, *objs)\n" +
	"--\n" +
	"\n" +
	"Return the list of objects that directly refer to any of 'objs'."

func gc_get_referrers(ts *ThreadState, module Value, args []Value) Value {
	objs := _PyTuple_FromArray(args).value()
	return gc_get_referrers_impl(ts, module, objs)
}

/*[clinic input]
gc.get_referrers

    *objs: tuple

Return the list of objects that directly refer to any of 'objs'.
[clinic start generated code]*/

func gc_get_referrers_impl(ts *ThreadState, module, objs Value) Value {
	if PySys_Audit(ts, "gc.get_referrers", PyTuple_Pack(objs)) < 0 {
		return NULL
	}

	interp := ts.interp
	return _PyGC_GetReferrers(interp, objs)
}

// append_referrents appends to result the objects that the objects of
// args refer to (C spells "referrents" with two rs). orochi: gcTraverse
// takes the place of Py_TYPE(obj)->tp_traverse (gcreferents.go), and its
// scanner's visit of referentsvisit appends what it visits.
func append_referrents(ts *ThreadState, result Value, args *TupleObject) int {
	for i := 0; i < PyTuple_GET_SIZE(args); i++ {
		obj := PyTuple_GET_ITEM(args, i)
		if !_PyObject_IS_GC(obj) {
			continue
		}
		if gcTraverse(ts, obj, result) < 0 {
			return -1
		}
	}
	return 0
}

const gc_get_referents__doc__ = "get_referents($module, /, *objs)\n" +
	"--\n" +
	"\n" +
	"Return the list of objects that are directly referred to by 'objs'."

func gc_get_referents(ts *ThreadState, module Value, args []Value) Value {
	objs := _PyTuple_FromArray(args).value()
	return gc_get_referents_impl(ts, module, objs)
}

/*[clinic input]
gc.get_referents

    *objs: tuple

Return the list of objects that are directly referred to by 'objs'.
[clinic start generated code]*/

func gc_get_referents_impl(ts *ThreadState, module, objs Value) Value {
	if PySys_Audit(ts, "gc.get_referents", PyTuple_Pack(objs)) < 0 {
		return NULL
	}
	result := PyList_New(0).value()

	// NOTE: stop the world is a no-op in default build
	err := append_referrents(ts, result, asTuple(objs))

	if err < 0 {
		result = NULL
	}

	return result
}

const gc_get_objects__doc__ = "get_objects($module, /, generation=None)\n" +
	"--\n" +
	"\n" +
	"Return a list of objects tracked by the collector (excluding the list returned).\n" +
	"\n" +
	"  generation\n" +
	"    Generation to extract the objects from.\n" +
	"\n" +
	"If generation is not None, return only the objects tracked by the\n" +
	"collector that are in that generation."

var gc_get_objects_parser = _PyArg_Parser{
	keywords: []string{"generation"},
	fname:    "get_objects",
}

func gc_get_objects(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	noptargs := len(args) // nargs + len(kwnames) - 0
	generation := -1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &gc_get_objects_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	// _Py_convert_optional_to_ssize_t
	if !Is(args[0], Py_None) {
		if !_PyIndex_Check(args[0]) {
			PyErr_Format(ts, PyExc_TypeError, "argument should be integer or None, not '%.200s'",
				Py_TYPE(args[0]).TpName)
			goto exit
		}
		generation = PyNumber_AsSsize_t(ts, args[0], PyExc_OverflowError)
		if generation == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
skip_optional_pos:
	return_value = gc_get_objects_impl(ts, module, generation)

exit:
	return return_value
}

/*[clinic input]
gc.get_objects
    generation: Py_ssize_t(accept={int, NoneType}, c_default="-1") = None
        Generation to extract the objects from.

Return a list of objects tracked by the collector (excluding the list returned).

If generation is not None, return only the objects tracked by the
collector that are in that generation.
[clinic start generated code]*/

func gc_get_objects_impl(ts *ThreadState, module Value, generation int) Value {
	if PySys_Audit(ts, "gc.get_objects", generation) < 0 {
		return NULL
	}

	if generation >= NUM_GENERATIONS {
		return PyErr_Format(ts, PyExc_ValueError,
			"generation parameter must be less than the number of "+
				"available generations (%i)",
			NUM_GENERATIONS)
	}

	if generation < -1 {
		PyErr_SetString(ts, PyExc_ValueError,
			"generation parameter cannot be negative")
		return NULL
	}

	interp := ts.interp
	return _PyGC_GetObjects(interp, generation)
}

const gc_get_stats__doc__ = "get_stats($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a list of dictionaries containing per-generation statistics."

func gc_get_stats(ts *ThreadState, module Value) Value {
	return gc_get_stats_impl(ts, module)
}

/*[clinic input]
gc.get_stats

Return a list of dictionaries containing per-generation statistics.
[clinic start generated code]*/

func gc_get_stats_impl(ts *ThreadState, module Value) Value {
	var stats [NUM_GENERATIONS]gc_generation_stats

	/* To get consistent values despite allocations while constructing
	   the result list, we use a snapshot of the running stats. */
	gcstate := get_gc_state(ts)
	for i := 0; i < NUM_GENERATIONS; i++ {
		stats[i] = gcstate.generationStats[i]
	}

	result := PyList_New(0).value()

	for i := 0; i < NUM_GENERATIONS; i++ {
		st := &stats[i]
		// Py_BuildValue("{snsnsnsnsd}", ...)
		dict := PyDict_New()
		if PyDict_SetItemString(ts, dict, "collections", PyLong_FromSsize_t(st.collections)) < 0 ||
			PyDict_SetItemString(ts, dict, "collected", PyLong_FromSsize_t(st.collected)) < 0 ||
			PyDict_SetItemString(ts, dict, "uncollectable", PyLong_FromSsize_t(st.uncollectable)) < 0 ||
			PyDict_SetItemString(ts, dict, "candidates", PyLong_FromSsize_t(st.candidates)) < 0 ||
			PyDict_SetItemString(ts, dict, "duration", PyFloat_FromDouble(st.duration)) < 0 {
			return NULL
		}
		if PyList_Append(ts, result, dict) != 0 {
			return NULL
		}
	}
	return result
}

const gc_is_tracked__doc__ = "is_tracked($module, obj, /)\n" +
	"--\n" +
	"\n" +
	"Returns true if the object is tracked by the garbage collector.\n" +
	"\n" +
	"Simple atomic objects will return false."

func gc_is_tracked(ts *ThreadState, module, obj Value) Value {
	return_value := NULL
	var _return_value int

	_return_value = gc_is_tracked_impl(ts, module, obj)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

/*[clinic input]
gc.is_tracked -> bool

    obj: object
    /

Returns true if the object is tracked by the garbage collector.

Simple atomic objects will return false.
[clinic start generated code]*/

func gc_is_tracked_impl(ts *ThreadState, module, obj Value) int {
	return PyObject_GC_IsTracked(obj)
}

const gc_is_finalized__doc__ = "is_finalized($module, obj, /)\n" +
	"--\n" +
	"\n" +
	"Returns true if the object has been already finalized by the GC."

func gc_is_finalized(ts *ThreadState, module, obj Value) Value {
	return_value := NULL
	var _return_value int

	_return_value = gc_is_finalized_impl(ts, module, obj)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

/*[clinic input]
gc.is_finalized -> bool

    obj: object
    /

Returns true if the object has been already finalized by the GC.
[clinic start generated code]*/

func gc_is_finalized_impl(ts *ThreadState, module, obj Value) int {
	return PyObject_GC_IsFinalized(obj)
}

const gc_freeze__doc__ = "freeze($module, /)\n" +
	"--\n" +
	"\n" +
	"Freeze all current tracked objects and ignore them for future collections.\n" +
	"\n" +
	"This can be used before a POSIX fork() call to make the gc copy-on-write\n" +
	"friendly.\n" +
	"Note: collection before a POSIX fork() call may free pages for future\n" +
	"allocation which can cause copy-on-write."

func gc_freeze(ts *ThreadState, module Value) Value {
	return gc_freeze_impl(ts, module)
}

/*[clinic input]
gc.freeze

Freeze all current tracked objects and ignore them for future collections.

This can be used before a POSIX fork() call to make the gc copy-on-write
friendly.
Note: collection before a POSIX fork() call may free pages for future
allocation which can cause copy-on-write.
[clinic start generated code]*/

func gc_freeze_impl(ts *ThreadState, module Value) Value {
	interp := ts.interp
	_PyGC_Freeze(interp)
	return Py_None
}

const gc_unfreeze__doc__ = "unfreeze($module, /)\n" +
	"--\n" +
	"\n" +
	"Unfreeze all objects in the permanent generation.\n" +
	"\n" +
	"Put all objects in the permanent generation back into oldest generation."

func gc_unfreeze(ts *ThreadState, module Value) Value {
	return gc_unfreeze_impl(ts, module)
}

/*[clinic input]
gc.unfreeze

Unfreeze all objects in the permanent generation.

Put all objects in the permanent generation back into oldest generation.
[clinic start generated code]*/

func gc_unfreeze_impl(ts *ThreadState, module Value) Value {
	interp := ts.interp
	_PyGC_Unfreeze(interp)
	return Py_None
}

const gc_get_freeze_count__doc__ = "get_freeze_count($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the number of objects in the permanent generation."

func gc_get_freeze_count(ts *ThreadState, module Value) Value {
	return_value := NULL
	var _return_value int

	_return_value = gc_get_freeze_count_impl(ts, module)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	return return_value
}

/*[clinic input]
gc.get_freeze_count -> Py_ssize_t

Return the number of objects in the permanent generation.
[clinic start generated code]*/

func gc_get_freeze_count_impl(ts *ThreadState, module Value) int {
	interp := ts.interp
	return _PyGC_GetFreezeCount(interp)
}

const gc__doc__ = "This module provides access to the garbage collector for reference cycles.\n" +
	"\n" +
	"enable() -- Enable automatic garbage collection.\n" +
	"disable() -- Disable automatic garbage collection.\n" +
	"isenabled() -- Returns true if automatic collection is enabled.\n" +
	"collect() -- Do a full collection right now.\n" +
	"get_count() -- Return the current collection counts.\n" +
	"get_stats() -- Return list of dictionaries containing per-generation stats.\n" +
	"set_debug() -- Set debugging flags.\n" +
	"get_debug() -- Get debugging flags.\n" +
	"set_threshold() -- Set the collection thresholds.\n" +
	"get_threshold() -- Return the current collection thresholds.\n" +
	"get_objects() -- Return a list of all objects tracked by the collector.\n" +
	"is_tracked() -- Returns true if a given object is tracked.\n" +
	"is_finalized() -- Returns true if a given object has been already finalized.\n" +
	"get_referrers() -- Return the list of objects that refer to an object.\n" +
	"get_referents() -- Return the list of objects that an object refers to.\n" +
	"freeze() -- Freeze all tracked objects and ignore them for future collections.\n" +
	"unfreeze() -- Unfreeze all objects in the permanent generation.\n" +
	"get_freeze_count() -- Return the number of objects in the permanent generation.\n"

// GcMethods are the functions of the gc module.
var GcMethods = []PyMethodDef{
	{MlName: "enable", MlMeth: methNoargs(gc_enable), MlFlags: METH_NOARGS, MlDoc: gc_enable__doc__},
	{MlName: "disable", MlMeth: methNoargs(gc_disable), MlFlags: METH_NOARGS, MlDoc: gc_disable__doc__},
	{MlName: "isenabled", MlMeth: methNoargs(gc_isenabled), MlFlags: METH_NOARGS, MlDoc: gc_isenabled__doc__},
	{MlName: "set_debug", MlMeth: methO(gc_set_debug), MlFlags: METH_O, MlDoc: gc_set_debug__doc__},
	{MlName: "get_debug", MlMeth: methNoargs(gc_get_debug), MlFlags: METH_NOARGS, MlDoc: gc_get_debug__doc__},
	{MlName: "get_count", MlMeth: methNoargs(gc_get_count), MlFlags: METH_NOARGS, MlDoc: gc_get_count__doc__},
	{MlName: "set_threshold", MlMeth: methVarargs(gc_set_threshold), MlFlags: METH_VARARGS, MlDoc: gc_set_threshold__doc__},
	{MlName: "get_threshold", MlMeth: methNoargs(gc_get_threshold), MlFlags: METH_NOARGS, MlDoc: gc_get_threshold__doc__},
	{MlName: "collect", MlMeth: methFastcallKw(gc_collect), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: gc_collect__doc__},
	{MlName: "get_objects", MlMeth: methFastcallKw(gc_get_objects), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: gc_get_objects__doc__},
	{MlName: "get_stats", MlMeth: methNoargs(gc_get_stats), MlFlags: METH_NOARGS, MlDoc: gc_get_stats__doc__},
	{MlName: "is_tracked", MlMeth: methO(gc_is_tracked), MlFlags: METH_O, MlDoc: gc_is_tracked__doc__},
	{MlName: "is_finalized", MlMeth: methO(gc_is_finalized), MlFlags: METH_O, MlDoc: gc_is_finalized__doc__},
	{MlName: "get_referrers", MlMeth: methFastcall(gc_get_referrers), MlFlags: METH_FASTCALL, MlDoc: gc_get_referrers__doc__},
	{MlName: "get_referents", MlMeth: methFastcall(gc_get_referents), MlFlags: METH_FASTCALL, MlDoc: gc_get_referents__doc__},
	{MlName: "freeze", MlMeth: methNoargs(gc_freeze), MlFlags: METH_NOARGS, MlDoc: gc_freeze__doc__},
	{MlName: "unfreeze", MlMeth: methNoargs(gc_unfreeze), MlFlags: METH_NOARGS, MlDoc: gc_unfreeze__doc__},
	{MlName: "get_freeze_count", MlMeth: methNoargs(gc_get_freeze_count), MlFlags: METH_NOARGS, MlDoc: gc_get_freeze_count__doc__},
}

// gcmodule_exec adds gc.garbage, gc.callbacks and the debugging flags to
// the module.
func gcmodule_exec(ts *ThreadState, module Value) int {
	gcstate := get_gc_state(ts)

	/* garbage and callbacks are initialized by _PyGC_Init() early in
	 * interpreter lifecycle. */
	if PyModule_AddObjectRef(ts, module, "garbage", gcstate.garbage) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "callbacks", gcstate.callbacks) < 0 {
		return -1
	}

	for _, c := range []struct {
		name  string
		value int64
	}{
		{"DEBUG_STATS", _PyGC_DEBUG_STATS},
		{"DEBUG_COLLECTABLE", _PyGC_DEBUG_COLLECTABLE},
		{"DEBUG_UNCOLLECTABLE", _PyGC_DEBUG_UNCOLLECTABLE},
		{"DEBUG_SAVEALL", _PyGC_DEBUG_SAVEALL},
		{"DEBUG_LEAK", _PyGC_DEBUG_LEAK},
	} {
		if PyModule_AddIntConstant(ts, module, c.name, c.value) < 0 {
			return -1
		}
	}
	return 0
}

// gcmodule is the definition of the gc module.
var gcmodule = PyModuleDef{
	MName:    "gc",
	MDoc:     gc__doc__,
	MMethods: GcMethods,
	MExec:    gcmodule_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_gc makes the gc module.
func PyInit_gc(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &gcmodule)
}

func init() {
	PyImport_AppendInittab("gc", PyInit_gc)
}
