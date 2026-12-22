// Package counters gives the tests of package gentest access to the counters
// that internal/aot.Generate writes into a package (aot.GenOptions).
package counters

import "sync/atomic"

// Counters are the counters of a generated package, by function: the
// variables aotCountNames, aotCounts, aotStopsAt, aotAftersAt, aotPendingAt and
// aotKinds of its code. Of StopEvery and StopTests see aotStopEvery and
// aotStopTests.
type Counters struct {
	Names                        []string
	Runs                         [][3]atomic.Int64
	StopsAt, AftersAt, PendingAt [][]atomic.Int64
	Kinds                        [][]atomic.Int64
	StopEvery, StopTests         *atomic.Int64
}

// Counts are the counts of a function's compiled code: how often it ran,
// stopped and unwound after a callee's error, its stops by instruction, before
// it (StopsAt) and after it (AftersAt), and by kind (Kinds, indexed by
// internal/aot.StopKind), and the pending work that it did at the checks of
// the eval breaker, by instruction (PendingAt).
type Counts struct {
	Entries, Stops, Unwinds      int64
	StopsAt, AftersAt, PendingAt []int64
	Kinds                        []int64
}

// Snapshot returns the counts of each function.
func (c *Counters) Snapshot() []Counts {
	out := make([]Counts, len(c.Runs))
	for i := range c.Runs {
		out[i] = Counts{
			Entries:   c.Runs[i][0].Load(),
			Stops:     c.Runs[i][1].Load(),
			Unwinds:   c.Runs[i][2].Load(),
			StopsAt:   load(c.StopsAt[i]),
			AftersAt:  load(c.AftersAt[i]),
			PendingAt: load(c.PendingAt[i]),
			Kinds:     load(c.Kinds[i]),
		}
	}
	return out
}

// Reset sets the counts to zero, that of the tests of the stops too.
func (c *Counters) Reset() {
	c.StopTests.Store(0)
	for i := range c.Runs {
		for _, counts := range [][]atomic.Int64{c.Runs[i][:], c.StopsAt[i], c.AftersAt[i], c.PendingAt[i], c.Kinds[i]} {
			for j := range counts {
				counts[j].Store(0)
			}
		}
	}
}

func load(counts []atomic.Int64) []int64 {
	out := make([]int64, len(counts))
	for i := range counts {
		out[i] = counts[i].Load()
	}
	return out
}
