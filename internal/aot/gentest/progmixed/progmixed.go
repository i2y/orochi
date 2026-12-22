// Package progmixed is the Go that internal/aot.Generate writes for the
// program corpus of package gentest when it chooses the form of each function
// (gentest.WriteOverlay, in place of stub.go): without a frame of the interpreter
// where that is possible, where package progcompiled gives each function a
// frame. Importing it registers the compiled functions.
package progmixed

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
