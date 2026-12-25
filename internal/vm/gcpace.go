// The pace of Go's collector in a program that is orochi's own.
//
// Go starts a collection when the heap has grown by a percentage of what the last
// one left (GOGC). That room for garbage is most of the memory of a small program,
// and each collection costs time: while Go marks, a store of a pointer goes
// through the write barrier, and the evaluation loop, which stores a pointer with
// each result, makes about a twentieth of its progress. So a collection takes about
// as long from the program as the marking lasts, in proportion to the live heap.
// With a room of H bytes, a live heap of L and G bytes allocated per second, that is
// the share
//
//	G / H * L * (time to mark a byte)
//
// of the time. The least memory for a given sum of such shares comes with an H in
// proportion to the square root of G, and of the time to mark a byte, which is
// longer when there are few processors. For L the root would be right too if a
// megabyte counted the same in each program. What counts is the size of a program
// against what it was, so H grows with the power 3/4 of L (gc_percent). A program
// that allocates little has a small room this way, and one that makes much garbage
// from little data has a larger one.
//
// The first collection comes at 20 MB, whatever the rule says, so that a short
// program has none. After each collection gcPaceCycle sets the percentage for the
// next one from what this one left. The speed is by the clock, so a program that
// waits has little room too.
//
// Large arrays without pointers (internal/bigarray) count in Go's heap, but marking
// them takes no time. A zstd compressor of level 22 has 768 MB of tables and
// buffers, and a percentage of 500 would let the heap grow to 4.6 GB during its
// frame, with garbage of the Python program, which has nothing to do with the
// tables. CPython needs 0.8 GB there. So the percentage is set to what makes the
// goal the size of the arrays and what the rest would have without them (gc_pace).
//
// Go has one percentage for the process, so only a program that is orochi's own
// does this: the command and compiled programs by the rule (PyMem_PaceGC), a server
// of orochi.serve with a fixed percentage (PyMem_SetGCPercent). An embedding program
// sets its GOGC itself; under Go's default of 100 the heap grows to twice the arrays
// at most.

package vm

import (
	"math"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"time"

	"github.com/i2y/orochi/internal/bigarray"
)

var gcPace struct {
	sync.Mutex
	base    int // the percentage without large arrays
	current int // the percentage that is set
	started bool
	ruled   bool // each collection sets base anew
	speed   allocSpeed
}

// gcPercentFirst is the percentage until the first collection, and the most that
// the rule gives. gcPercentLeast is the least.
const (
	gcPercentFirst = 500
	gcPercentLeast = 50
)

// gcPercentUsual is the percentage for a heap of gcUsualHeap in a program that
// allocates gcUsualSpeed bytes per second. It is the one number that trades memory
// for time: the measurements are in DESIGN.md.
const (
	gcPercentUsual = 200
	gcUsualHeap    = 20 << 20
	gcUsualSpeed   = 700 << 20
	// gcUsualProcs is the number of processors up to which each one more makes the
	// marking shorter. With one it takes eight times as long.
	gcUsualProcs = 8
)

// gcPaceSentinel observes Go's collections, like frameSweepSentinel.
type gcPaceSentinel struct{ self *gcPaceSentinel }

// PyMem_SetGCPercent sets the percentage of the collector, as
// runtime/debug.SetGCPercent does, for the rest of the heap when there are large
// arrays. It is for programs that leave the percentage to orochi from then on.
func PyMem_SetGCPercent(percent int) { gc_set_pace(percent, false) }

// PyMem_PaceGC leaves the percentage of the collector to orochi, which sets it
// anew after each collection, by the size of the live heap and by how fast the
// program allocates. PyMem_SetGCPercent ends that.
func PyMem_PaceGC() { gc_set_pace(gcPercentFirst, true) }

func gc_set_pace(percent int, ruled bool) {
	gcPace.Lock()
	defer gcPace.Unlock()
	gcPace.base, gcPace.current, gcPace.ruled = percent, percent, ruled
	gcPace.speed = allocSpeed{at: time.Now()} // little is allocated before
	debug.SetGCPercent(percent)
	if !gcPace.started {
		gcPace.started = true
		runtime.SetFinalizer(new(gcPaceSentinel), gcPaceCycle)
	}
}

// gcPaceCycle runs once after each collection, on a goroutine of the runtime,
// and re-arms itself.
func gcPaceCycle(sentinel *gcPaceSentinel) {
	defer runtime.SetFinalizer(sentinel, gcPaceCycle)
	run_guard_shared(gc_pace_cycle, no_run)
}

func gc_pace_cycle() {
	gcPace.Lock()
	defer gcPace.Unlock()
	large := bigarray.Live()
	if gcPace.ruled || large > 0 && gcPace.base > 0 {
		s := [4]metrics.Sample{
			{Name: "/gc/heap/live:bytes"},
			{Name: "/gc/scan/stack:bytes"},
			{Name: "/gc/scan/globals:bytes"},
			{Name: "/gc/heap/allocs:bytes"},
		}
		metrics.Read(s[:])
		live, roots := int(s[0].Value.Uint64()), int(s[1].Value.Uint64()+s[2].Value.Uint64())
		if gcPace.ruled {
			gcPace.speed.add(time.Now(), s[3].Value.Uint64())
			gcPace.base = gc_percent(live-large+roots, gcPace.speed.perSecond, runtime.GOMAXPROCS(0))
		}
		gc_apply(gc_pace(gcPace.base, live, roots, large))
		return
	}
	gc_apply(gcPace.base)
}

// gc_apply sets the percentage, if it is another one. gcPace is locked.
func gc_apply(percent int) {
	if percent != gcPace.current {
		gcPace.current = percent
		debug.SetGCPercent(percent)
	}
}

// allocSpeed is how fast the program allocates.
type allocSpeed struct {
	at        time.Time // of the last measurement
	allocated uint64    // until then
	perSecond float64   // the mean of the last ones, the newest counting a half
}

// allocSpeedLeast is the least time that a measurement takes in. gc.collect() can
// follow another collection at once.
const allocSpeedLeast = 2 * time.Millisecond

// add takes in what the program has allocated until now.
func (s *allocSpeed) add(now time.Time, allocated uint64) {
	passed := now.Sub(s.at)
	if passed < allocSpeedLeast {
		return
	}
	speed := float64(allocated-s.allocated) / passed.Seconds()
	if s.perSecond != 0 {
		speed = (speed + s.perSecond) / 2
	}
	s.at, s.allocated, s.perSecond = now, allocated, speed
}

// gc_percent returns the percentage for a program that allocates speed bytes per
// second on procs processors, when a collection scans scanned bytes: the live heap
// without large arrays, which can be more than was live, the stacks and the globals.
func gc_percent(scanned int, speed float64, procs int) int {
	percent := gcPercentUsual * math.Sqrt(speed/gcUsualSpeed*gcUsualProcs/float64(min(procs, gcUsualProcs))) *
		math.Pow(float64(max(scanned, 1))/gcUsualHeap, -0.25)
	return int(max(gcPercentLeast, min(gcPercentFirst, percent)))
}

// gc_pace returns the percentage which gives a heap of live bytes, large of them
// in large arrays, the garbage that the percentage base gives the rest. roots is
// the size of the stacks and the globals: the goal of Go's collector is
// live + (live + roots) * percentage / 100.
func gc_pace(base, live, roots, large int) int {
	const goHeapMinimum = 4 << 20 // Go's, at a percentage of 100
	// large has arrays allocated since the collection, which live has not.
	live = max(live, large)
	rest := max(live-large, goHeapMinimum) + roots
	return min(base, max(1, int((int64(base)*int64(rest)+int64(live+roots)-1)/int64(live+roots))))
}

// gcPaced reports whether the program leaves the percentage to orochi.
func gcPaced() bool {
	gcPace.Lock()
	defer gcPace.Unlock()
	return gcPace.started
}

// allocatedBytes returns the bytes that the process has allocated so far.
func allocatedBytes() uint64 {
	sample := [1]metrics.Sample{{Name: "/gc/heap/allocs:bytes"}}
	metrics.Read(sample[:])
	if sample[0].Value.Kind() != metrics.KindUint64 {
		return math.MaxUint64
	}
	return sample[0].Value.Uint64()
}
