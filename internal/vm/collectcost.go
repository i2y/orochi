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

// took returns how long the collection that began at s kept the program
// waiting, and the CPU time that it took on all processors, which is many times
// that when the heap is big. Neither is more than the CPU time that the process
// has used: Go measures the work of its collector by the clock too, so both
// grow with the load of the machine.
func (s collectionStart) took() (pause, cpu time.Duration) {
	pause = time.Since(s.at)
	cpu = max(pause, goCollectorTime()-s.marking)
	if s.process > 0 {
		used := processCPUTime() - s.process
		pause, cpu = min(pause, used), min(cpu, used)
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
// end before patienceTurns looks then, or patienceEnd.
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
	waited := time.Since(p.start)
	return waited >= p.limit && (p.turns >= patienceTurns || p.limit == 0) || waited >= patienceEnd
}
