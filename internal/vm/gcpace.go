// The pace of Go's collector when there are large arrays without pointers.
//
// The orochi command runs with GOGC=500: a collection comes when the heap is 6
// times what the last one left, because marking takes time. An array without
// pointers takes no time, but it counts. A zstd compressor of level 22 has 768
// MB of tables and buffers, so a collection during its frame would let the heap
// grow to 4.6 GB before the next one, with garbage of the Python program,
// which has nothing to do with the tables. CPython needs 0.8 GB there.
//
// So after each collection that leaves such arrays (internal/bigarray), the
// percentage is set to what makes the goal the size of the arrays and 6 times
// the rest, as if they were not in the heap. It goes back when they are gone.
//
// Go has one percentage for the process, so only a program that is orochi's own
// does this (PyMem_SetGCPercent). An embedding program sets its GOGC itself;
// under Go's default of 100 the heap grows to twice the arrays at most.

package vm

import (
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sync"

	"github.com/i2y/orochi/internal/bigarray"
)

var gcPace struct {
	sync.Mutex
	base    int // the percentage without large arrays
	current int // the percentage that is set
	started bool
}

// gcPaceSentinel observes Go's collections, like frameSweepSentinel.
type gcPaceSentinel struct{ self *gcPaceSentinel }

// PyMem_SetGCPercent sets the percentage of the collector, as
// runtime/debug.SetGCPercent does, for the rest of the heap when there are large
// arrays. It is for programs that leave the percentage to orochi from then on.
func PyMem_SetGCPercent(percent int) {
	gcPace.Lock()
	defer gcPace.Unlock()
	gcPace.base, gcPace.current = percent, percent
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
	percent := gcPace.base
	if large := bigarray.Live(); large > 0 && percent > 0 {
		s := []metrics.Sample{
			{Name: "/gc/heap/live:bytes"},
			{Name: "/gc/scan/stack:bytes"},
			{Name: "/gc/scan/globals:bytes"},
		}
		metrics.Read(s)
		percent = gc_pace(percent, int(s[0].Value.Uint64()), int(s[1].Value.Uint64()+s[2].Value.Uint64()), large)
	}
	if percent != gcPace.current {
		gcPace.current = percent
		debug.SetGCPercent(percent)
	}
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
