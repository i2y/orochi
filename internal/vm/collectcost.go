// What a collection costs, and how long to wait for what it leaves to Go.
//
// Both look at more than the time that passes. When other work has the
// processors, a collection takes many times as long as it does alone, and the
// goroutine that runs Go's finalizers may not run for a while.

package vm

import (
	"runtime/metrics"
	"time"
)

// collectionStart is what the clocks said when a collection began.
type collectionStart struct {
	at               time.Time
	marking, process time.Duration
}

func startCollection() collectionStart {
	return collectionStart{time.Now(), goCollectorTime(), processCPUTime()}
}

// took is collectionCost for the collection that began at s.
func (s collectionStart) took() (pause, cpu time.Duration) {
	return collectionCost(time.Since(s.at), goCollectorTime()-s.marking, processCPUTime()-s.process)
}

// collectionCost returns how long a collection kept the program waiting, and
// the CPU time that it took on all processors, which is many times that when the
// heap is big. It gets the time that has passed, the growth of goCollectorTime
// and the CPU time that the process has used, or 0 when that is not known.
// Neither result is more than that: Go measures the work of its collector by the
// clock too, so both grow with the load of the machine.
func collectionCost(passed, collector, process time.Duration) (pause, cpu time.Duration) {
	pause, cpu = passed, max(passed, collector)
	if process > 0 {
		pause, cpu = min(pause, process), min(cpu, process)
	}
	return pause, cpu
}

// goCollectorTime returns the time that Go's collector has taken so far on all
// processors.
func goCollectorTime() time.Duration {
	sample := [1]metrics.Sample{{Name: "/cpu/classes/gc/total:cpu-seconds"}}
	metrics.Read(sample[:])
	if sample[0].Value.Kind() != metrics.KindFloat64 {
		return 0
	}
	return time.Duration(sample[0].Value.Float64() * float64(time.Second))
}

const (
	patienceTurns = 200
	patienceEnd   = 10 * time.Second
)

// patience bounds a wait that sleeps between its looks. It ends after limit.
// When the thread that waits gets few turns, others get few too, so it does not
// end before patienceTurns looks then, or patienceEnd, if that is longer.
type patience struct {
	start time.Time
	limit time.Duration
	turns int
}

func waitAtMost(limit time.Duration) patience {
	return patience{start: time.Now(), limit: limit}
}

// over reports whether to give up. It is called after each look.
func (p *patience) over() bool {
	p.turns++
	return p.overAfter(time.Since(p.start))
}

func (p *patience) overAfter(waited time.Duration) bool {
	return waited >= p.limit && (p.turns >= patienceTurns || p.limit == 0) || waited >= max(p.limit, patienceEnd)
}
