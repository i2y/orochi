package vm

import (
	"math"
	"runtime"
	"testing"
	"time"
)

// limitMemory sets the memory limit to headroom bytes over the memory in use, until
// the test ends. First it collects what earlier tests have left, until five
// collections in a row have freed nothing: an object with a finalizer keeps its
// memory, and that of what it refers to, until a collection after the one that finds
// it. After one collection the limit would be too high by what the next ones free
// while the test runs.
func limitMemory(t *testing.T, headroom int64) {
	t.Helper()
	prev := PyMem_SetMemoryLimit(noMemoryLimit)
	t.Cleanup(func() { PyMem_SetMemoryLimit(prev) })
	used := int64(math.MaxInt64)
	for same := 0; same < 5; same++ {
		runtime.GC()
		waitGoFinalizers(10 * time.Second)
		if now := PyMem_GetMemoryInUse(); now < used-1<<20 {
			used, same = now, 0
		}
	}
	PyMem_SetMemoryLimit(PyMem_GetMemoryInUse() + headroom)
}
