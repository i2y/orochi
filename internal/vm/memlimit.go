// The memory limit of the process: orochi's own. CPython raises
// MemoryError when its allocator fails, which a limit of the operating
// system on the memory of the process makes happen at the limit; Go's
// allocations do not fail, and a Go process that runs out of memory ends
// with a fatal error. The public package sets the limit with
// PyMem_SetMemoryLimit (docs/go-api.md, "Memory limit").
//
// The limit is on the memory that stays in use after a collection of Go's
// garbage: the live objects of the heap and the memory that the runtime
// uses beside them (stacks, the free parts of the spans that hold objects,
// metadata), as Go's memory limit (runtime/debug.SetMemoryLimit) counts it,
// but without the garbage that waits for a collection. It counts the whole
// process: the allocations of the host and of every interpreter.
//
// Python code raises MemoryError:
//   - In the allocation of a large block (allocTooLarge: 32 KiB or more)
//     that would take the memory past the limit, as C's failed allocation
//     does. The estimate is the memory in use after the last collection
//     and the large blocks allocated since; when the block does not fit in
//     it, a collection runs, and the block is refused if it does not fit
//     beside what stays in use after it.
//   - In each thread that runs Python code when a collection leaves the
//     memory in use over the limit, at its next check (_PyMem_HandleBit:
//     the eval breaker's, at a backward jump or a call, and those of the
//     iterators that can run without end, of the code that checks the
//     signals and of the visits of the items of containers,
//     _Py_CheckVisit): structures that grow by small allocations. As in CPython,
//     where the threads that allocate fail when the memory runs out, the
//     threads that wait (for a lock, for I/O, for the GIL) are left alone.
//     The memory may have been freed since the collection, as when the
//     thread that held it raised MemoryError and ended: the check collects
//     again, and raises only if the memory is still over the limit.
//     PyMem_SetMemoryLimit sets Go's memory limit too, so that the
//     collector runs as the memory nears the limit.
//
// At the limit collections run all the time, and each asks for a MemoryError. So
// that the handler of the first one can let memory go, the next memoryRest checks
// of the thread raise no second one (mem_raised).
//
// A collection does not free what a finalizer has to look at first, with all
// that it refers to: an object with a `__del__`, or a coroutine, task or
// generator that was dropped unfinished. Finalizers run Python code, which an
// allocation cannot do. So the threads run them, and collect, at their next
// check in the eval breaker once the large blocks have taken half of the room
// that was left (mem_near), and also before they raise MemoryError there
// (_PyMem_HandleBitAtSafePoint). orochi: a large block that does not fit beside
// such an object that was dropped after that check is refused, where CPython
// has freed the object when its last reference went.
//
// Memory that Go's runtime does not allocate is not counted, such as the
// maps of the mmap module.

package vm

import (
	"math"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"sync/atomic"
	"time"

	"github.com/i2y/orochi/internal/bigarray"
)

// _PY_MEMORY_BIT asks a thread to raise MemoryError: a collection left the
// memory in use over the limit (orochi's bit, memlimit.go).
const _PY_MEMORY_BIT = 1 << 10

// memLargeAlloc is the size from which allocTooLarge checks an allocation
// against the limit: the size of Go's large objects, which have spans of
// their own.
const memLargeAlloc = 32 << 10

// noMemoryLimit is the limit when there is none.
const noMemoryLimit = math.MaxInt64

var (
	// memLimit is the limit in bytes.
	memLimit atomic.Int64
	// memInUse is the memory in use after the last collection that was
	// measured.
	memInUse atomic.Int64
	// memSince is the bytes of the large blocks that allocTooLarge let
	// through since that collection.
	memSince atomic.Int64
	// memOver reports whether memInUse is over memLimit.
	memOver atomic.Bool

	// memShortages is the number of times that a measurement found the memory over
	// the limit after one that did not.
	memShortages atomic.Uint64

	// memMu serializes the measurements.
	memMu sync.Mutex
	// memCycles is the number of Go's GC cycles at the last measurement.
	memCycles uint64
	// memSamples are the metrics of a measurement.
	memSamples = []metrics.Sample{
		{Name: "/gc/heap/live:bytes"},
		{Name: "/memory/classes/total:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
		{Name: "/memory/classes/heap/free:bytes"},
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/gc/cycles/total:gc-cycles"},
	}

	// memCollectMu serializes the collections of mem_collect.
	memCollectMu sync.Mutex
	// memCollecting is set while mem_collect collects.
	memCollecting atomic.Bool
	// memCollected is memCycles after the last collection of mem_collect.
	memCollected atomic.Uint64
	// memOverCycle is memCycles after the last collection that mem_cycle found the
	// memory over the limit after.
	memOverCycle atomic.Uint64
)

func init() {
	memLimit.Store(noMemoryLimit)
	bigarray.SetLimit(func(size int) bool {
		return size >= memLargeAlloc && memLimit.Load() != noMemoryLimit && !mem_reserve(int64(size))
	})
}

// PyMem_SetMemoryLimit sets the memory limit of the process to limit bytes
// and returns the previous limit. math.MaxInt64 is no limit, as at the
// start; a negative limit leaves the limit as it is. It sets Go's memory
// limit (runtime/debug.SetMemoryLimit) to limit too, so that the collector
// runs before the memory grows far past it.
func PyMem_SetMemoryLimit(limit int64) int64 {
	if limit < 0 {
		return memLimit.Load()
	}
	memMu.Lock()
	defer memMu.Unlock()
	prev := memLimit.Swap(limit)
	debug.SetMemoryLimit(limit)
	mem_measure_locked()
	return prev
}

// mem_measure_locked measures the memory in use after the last collection:
// the live objects of the heap and the memory of the runtime that is not
// the heap's objects or free (Go's memory limit's "non-heap memory"). The
// large blocks allocated since are forgotten when a collection ran since
// the last measurement. memMu is held.
func mem_measure_locked() {
	metrics.Read(memSamples)
	live := memSamples[0].Value.Uint64()
	total := memSamples[1].Value.Uint64()
	other := memSamples[2].Value.Uint64() + memSamples[3].Value.Uint64() + memSamples[4].Value.Uint64()
	var nonHeap uint64
	if total > other {
		nonHeap = total - other
	}
	inUse := int64(min(live+nonHeap, math.MaxInt64))
	if cycles := memSamples[5].Value.Uint64(); cycles != memCycles {
		memCycles = cycles
		memSince.Store(0)
	}
	memInUse.Store(inUse)
	over := inUse > memLimit.Load()
	if over && !memOver.Load() {
		memShortages.Add(1) // first: mem_raised reads both
	}
	memOver.Store(over)
}

// PyMem_GetMemoryInUse returns the memory in use as the memory limit counts
// it (mem_measure_locked): the live objects of the heap that the last
// collection found, and the memory that the runtime uses beside the heap's
// objects now. It is the whole process's.
func PyMem_GetMemoryInUse() int64 {
	s := []metrics.Sample{
		{Name: "/gc/heap/live:bytes"},
		{Name: "/memory/classes/total:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
		{Name: "/memory/classes/heap/free:bytes"},
		{Name: "/memory/classes/heap/objects:bytes"},
	}
	metrics.Read(s)
	live := s[0].Value.Uint64()
	total := s[1].Value.Uint64()
	other := s[2].Value.Uint64() + s[3].Value.Uint64() + s[4].Value.Uint64()
	var nonHeap uint64
	if total > other {
		nonHeap = total - other
	}
	return int64(min(live+nonHeap, math.MaxInt64))
}

// mem_cycle runs after each Go GC cycle, from the frame sweep sentinel of
// interp (gcmodule.go), on a runtime goroutine: under a limit, it measures
// the memory in use, and when that is over the limit it asks the threads
// of interp that run Python code (the attached ones) to raise MemoryError.
// The collections of mem_collect set no bits: their callers act on what
// they find, and a check of the bit, which collects, would otherwise set
// the bit again for the next check.
func mem_cycle(interp *Interpreter) {
	if memLimit.Load() == noMemoryLimit {
		return
	}
	var cycles uint64
	with_lock(&memMu, func() {
		mem_measure_locked()
		cycles = memCycles
	})
	if !memOver.Load() || memCollecting.Load() || cycles == memCollected.Load() {
		return
	}
	memOverCycle.Store(cycles)
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	for tstate := interp.threads.head; tstate != nil; tstate = tstate.next {
		if tstate.state.Load() == _Py_THREAD_ATTACHED {
			_Py_set_eval_breaker_bit(tstate, _PY_MEMORY_BIT)
			tstate.visitsLook.Store(true)
		}
	}
}

// memoryRest is the number of checks with _PY_MEMORY_BIT that raise nothing after a
// MemoryError. A program can allocate a block below memLargeAlloc between two of
// them, so with these it passes the limit by 8 MiB at most.
const memoryRest = 1 << 8

// mem_raised begins the rest of ts, which raises MemoryError. While the memory stays
// over the limit there is one rest: a program that causes a MemoryError again and
// again, and drops it, would go past the limit without end.
func mem_raised(ts *ThreadState) {
	if memLimit.Load() == noMemoryLimit {
		return
	}
	if memOver.Load() {
		shortage := memShortages.Load()
		if ts.memoryRested == shortage {
			return
		}
		ts.memoryRested = shortage
	}
	ts.memoryRest = memoryRest
}

// mem_refused is mem_raised for an allocation that fails (PyErr_NoMemory). While the
// memory is over the limit it asks for the MemoryError of a check too, as the
// collections of mem_reserve do not (mem_cycle), and they leave Go hardly a reason for
// others: a program that drops the errors and grows by small blocks would go past the
// limit.
func mem_refused(ts *ThreadState) {
	mem_raised(ts)
	if memOver.Load() && memLimit.Load() != noMemoryLimit {
		_Py_set_eval_breaker_bit(ts, _PY_MEMORY_BIT)
		ts.visitsLook.Store(true)
	}
}

// mem_fail raises the MemoryError of a check and returns -1.
func mem_fail(ts *ThreadState) int {
	mem_raised(ts)
	PyErr_SetNone(ts, PyExc_MemoryError)
	return -1
}

// mem_rests reports whether a check with _PY_MEMORY_BIT belongs to the rest of ts: it
// leaves the bit to a later one.
func mem_rests(ts *ThreadState) bool {
	if ts.memoryRest == 0 {
		return false
	}
	ts.memoryRest--
	return true
}

// _PyMem_HandleBit raises MemoryError for the _PY_MEMORY_BIT of ts, when it
// is set and the memory is still over the limit, and returns -1; or it
// returns 0. The eval breaker (_Py_HandlePending), the iterators that can
// run without end (_PyIter_CheckBounds) and the code that runs long and
// checks the signals (PyErr_CheckSignals) call it.
func _PyMem_HandleBit(ts *ThreadState) int {
	if !_Py_eval_breaker_bit_is_set(ts, _PY_MEMORY_BIT) || mem_rests(ts) {
		return 0
	}
	_Py_unset_eval_breaker_bit(ts, _PY_MEMORY_BIT)
	ts.memoryVisits, ts.memoryWaits = 0, 0
	if _PyMem_OverLimit() {
		return mem_fail(ts)
	}
	return 0
}

// _PyMem_OverLimit reports whether the memory in use is over the limit,
// for _Py_HandlePending's _PY_MEMORY_BIT. The collection that set the bit
// found it over, but the memory may have been freed since: it collects
// again, unless a later measurement found the memory under the limit.
func _PyMem_OverLimit() bool {
	if !memOver.Load() {
		return false
	}
	mem_collect()
	return memOver.Load()
}

// allocTooLarge reports whether an allocation of nbytes bytes fails: past
// maxLongBits bits (8 GiB; see longobject.go), the one bound for ints, strs
// and bytes, and for a large block past the memory limit (see the top of
// the file). orochi: CPython raises MemoryError when an allocation fails;
// Go ends the process instead. So where an operation can make a huge object
// from small operands (the repetition, padding, joining and formatting of
// strs) or grow a structure (the resizes of lists, dicts and sets), it
// raises MemoryError when this reports true, as C's failed allocation does.
// The bytes of a block that it lets through are counted against the limit
// until the next collection.
func allocTooLarge(nbytes int) bool {
	if uint64(nbytes) > maxLongBits/8 {
		return true
	}
	return nbytes >= memLargeAlloc && memLimit.Load() != noMemoryLimit && !mem_reserve(int64(nbytes))
}

// largeRefused is allocTooLarge for code that makes many small blocks and
// rarely a large one: it raises MemoryError when it reports true.
func largeRefused(ts *ThreadState, nbytes int) bool {
	if nbytes < memLargeAlloc || !allocTooLarge(nbytes) {
		return false
	}
	PyErr_NoMemory(ts)
	return true
}

// bytesRoom returns the buffer b with room for n more bytes: b itself when it has
// it, else a larger copy. When there is not enough memory for that it returns nil
// with MemoryError set, which append does not.
func bytesRoom(ts *ThreadState, b []byte, n int) []byte {
	if n <= cap(b)-len(b) {
		return b
	}
	return bytesGrow(ts, b, n)
}

// bytesGrow is bytesRoom for a buffer that has not enough room. Half as much again
// is the usual growth. When the limit refuses that, the new buffer takes all that
// the limit leaves, or the largest size that nobody has to ask for. It is refused
// when that is not a sixteenth more: each of the next few bytes would copy the whole
// buffer, and collect.
func bytesGrow(ts *ThreadState, b []byte, n int) []byte {
	need := len(b) + n
	size := max(need, cap(b)+cap(b)/2)
	if size > need && size >= memLargeAlloc && allocTooLarge(size) {
		left := memLimit.Load() - memInUse.Load() - memSince.Load()
		size = max(need, int(min(int64(size), max(left, memLargeAlloc-1))))
		if size < cap(b)+cap(b)/16 {
			PyErr_NoMemory(ts)
			return nil
		}
	}
	if largeRefused(ts, size) {
		return nil
	}
	return append(make([]byte, 0, size), b...)
}

// copiedString returns a string of the bytes b, which may change, or false with
// MemoryError set.
func copiedString(ts *ThreadState, b []byte) (string, bool) {
	if largeRefused(ts, len(b)) {
		return "", false
	}
	return string(b), true
}

// roomFor asks for the memory of a buffer of bytes that append makes larger and
// that is to hold n of them. It returns the size up to which there is no need to
// ask again, or 0 when the buffer may not grow. Up to memLargeAlloc nobody has
// to ask.
func roomFor(n int) int {
	if n > maxSsize/2 || allocTooLarge(2*n) {
		return 0
	}
	return 2 * n
}

// mem_reserve reports whether a large block of n bytes fits within the
// limit, and counts it if it does. When it does not fit beside the memory
// in use after the last collection and the blocks allocated since, a
// collection runs first, as C's allocator would reuse the memory that was
// freed since.
func mem_reserve(n int64) bool {
	limit := memLimit.Load()
	if memInUse.Load()+memSince.Load()+n > limit {
		mem_collect()
		if memInUse.Load()+memSince.Load()+n > limit {
			return false
		}
	}
	if since := memSince.Add(n); since-n < (limit-memInUse.Load())/2 && since >= (limit-memInUse.Load())/2 {
		mem_near()
	}
	return true
}

// mem_near asks the threads that run Python code to run the finalizers of what
// the program has dropped (_PyMem_HandleBitAtSafePoint). It runs in the
// allocation of a large block, which can hold one of the locks: then it leaves
// the threads of that interpreter alone.
func mem_near() {
	if !openInterps.TryLock() {
		return
	}
	defer openInterps.Unlock()
	for wi := range openInterps.set {
		interp := wi.Value()
		if interp == nil {
			continue
		}
		with_head_trylock(interp, func() {
			for tstate := interp.threads.head; tstate != nil; tstate = tstate.next {
				if tstate.state.Load() == _Py_THREAD_ATTACHED {
					_Py_set_eval_breaker_bit(tstate, _PY_MEMORY_BIT)
				}
			}
		})
	}
}

const (
	// memRounds is the number of collections that _PyMem_HandleBitAtSafePoint
	// runs at most: an object with a finalizer that only another one refers to
	// takes one more each.
	memRounds = 8
	// memFinalizersWait is how long it waits for Go to queue the finalizers
	// that a collection found.
	memFinalizersWait = 100 * time.Millisecond
)

// _PyMem_HandleBitAtSafePoint is _PyMem_HandleBit for the eval breaker, where
// Python code can run: it runs the finalizers of what the program has dropped,
// and collects what they let go, before it raises MemoryError. The first check of a
// rest does so too, without the MemoryError: the memory of a dropped object with a
// finalizer is there for the handler.
func _PyMem_HandleBitAtSafePoint(ts *ThreadState) int {
	if ts.rawFile > 0 || _PyInterpreterState_GetFinalizing(ts.interp) != nil || _Py_eval_breaker_bit_is_set(ts, _PY_CANCEL_BIT) {
		return _PyMem_HandleBit(ts)
	}
	rests := mem_rests(ts)
	if rests && ts.memoryRest != memoryRest-1 {
		return 0
	}
	_Py_unset_eval_breaker_bit(ts, _PY_MEMORY_BIT)
	ts.memoryVisits, ts.memoryWaits = 0, 0
	fs := &ts.interp.fin
	for round := 1; ; round++ {
		fs.unwindSweep(ts)
		if !memOver.Load() && (round > 1 || !fs.armedExcept(nil) && !greenletsWait(ts.interp)) {
			// The next collection, which the allocation runs, frees the rest.
			return 0
		}
		mem_collect()
		waitGoFinalizers(memFinalizersWait)
		fs.queueDeadReports(ts)
		// The finalizers can make new objects with finalizers each time: the
		// end of the Run's context does not wait for the other rounds.
		if n := runPendingFinalizers(ts); memOver.Load() && (n == 0 || round == memRounds || _Py_eval_breaker_bit_is_set(ts, _PY_CANCEL_BIT)) {
			if rests {
				_Py_set_eval_breaker_bit(ts, _PY_MEMORY_BIT)
				ts.visitsLook.Store(true)
				return 0
			}
			return mem_fail(ts)
		}
	}
}

// mem_collect runs a collection and measures the memory in use after it,
// unless another one did while this one waited for its turn.
func mem_collect() {
	before := memCollected.Load()
	memCollectMu.Lock()
	defer memCollectMu.Unlock()
	if memCollected.Load() != before {
		return
	}
	memCollecting.Store(true)
	defer memCollecting.Store(false)
	runtime.GC()
	memMu.Lock()
	defer memMu.Unlock()
	mem_measure_locked()
	memCollected.Store(memCycles)
}
