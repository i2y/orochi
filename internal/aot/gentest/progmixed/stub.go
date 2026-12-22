package progmixed

import "sync/atomic"

// What the generated Go of the program corpus has, for no functions. The tests of
// package gentest need the generated Go in place of this file: gentest.Overlay.
var (
	aotCounting   bool
	aotCounts     [0][3]atomic.Int64
	aotCountNames [0]string
	aotStopsAt    [0][]atomic.Int64
	aotAftersAt   [0][]atomic.Int64
	aotPendingAt  [0][]atomic.Int64
	aotKinds      [0][1]atomic.Int64
	aotStopSites  [0][][2]int
	aotStopEvery  atomic.Int64
	aotStopTests  atomic.Int64
)
