// Package proglooped is the Go that internal/aot.Generate writes for the program corpus of
// package gentest, of which the interpreter enters only the loops: it runs
// everything around them. Importing it registers the compiled code.
package proglooped

import (
	"sync/atomic"

	"github.com/i2y/orochi/internal/aot/gentest/counters"
)

// Counters are the counters of the generated code.
var Counters = func() *counters.Counters {
	c := &counters.Counters{
		Names:     aotCountNames[:],
		Runs:      aotCounts[:],
		StopsAt:   aotStopsAt[:],
		AftersAt:  aotAftersAt[:],
		PendingAt: aotPendingAt[:],
		Kinds:     make([][]atomic.Int64, len(aotKinds)),
		StopEvery: &aotStopEvery,
		StopTests: &aotStopTests,
	}
	for i := range aotKinds {
		c.Kinds[i] = aotKinds[i][:]
	}
	return c
}()

// Sites returns the stops that the compiled code of function i tests: for
// each, the instruction and the kind, sorted.
func Sites(i int) [][2]int { return aotStopSites[i] }
