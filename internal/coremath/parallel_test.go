package coremath

import (
	"math"
	"sync"
	"testing"
)

// fenvSink receives results in the tests, so that the calls are not removed.
var fenvSink float64

// TestParallel calls what raises flags on two goroutines at once. The race
// detector finds a write that they share: interpreters run at the same time.
func TestParallel(t *testing.T) {
	inf := math.Inf(1)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range 100 {
				if !math.IsNaN(Sin(inf)) || !math.IsNaN(Cos(inf)) || !math.IsNaN(Pow(-2, 0.5)) || !math.IsInf(Pow(0, -1), 1) {
					t.Error("wrong result")
				}
				raiseUnderflow()
				Log10f(0)
				Log10f(-1)
				Acoshf(0)
			}
		})
	}
	wg.Wait()
}
