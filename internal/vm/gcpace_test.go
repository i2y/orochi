package vm

import (
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/bigarray"
)

// TestGCPace checks that the goal of Go's collector, live + (live + roots) *
// percent / 100, is the large arrays and 6 times the rest.
func TestGCPace(t *testing.T) {
	const MB = 1 << 20
	for _, c := range []struct{ base, live, roots, large, want int }{
		{500, 40 * MB, MB, 0, 500},
		{500, 800 * MB, MB, 768 * MB, 21}, // the goal is 969 MB, not 4.8 GB
		{500, 768 * MB, 0, 768 * MB, 3},   // at least 4 MB count as the rest
		{500, 10 * MB, 0, 768 * MB, 3},    // the arrays are newer than the collection
		{500, 9000 * MB, 0, 8999 * MB, 1},
		{500, 3 * MB, 0, 2 * MB, 500},
		{100, 800 * MB, 0, 700 * MB, 13},
	} {
		if got := gc_pace(c.base, c.live, c.roots, c.large); got != c.want {
			t.Errorf("gc_pace(%d, %d MB, %d, %d MB) = %d, want %d", c.base, c.live/MB, c.roots, c.large/MB, got, c.want)
		}
	}
}

// TestGCPercentLargeArrays checks that a large array does not raise the goal of
// Go's collector to 6 times its size, and that the percentage comes back when
// the array is gone.
func TestGCPercentLargeArrays(t *testing.T) {
	prev := debug.SetGCPercent(500)
	PyMem_SetGCPercent(500)
	defer PyMem_SetGCPercent(prev)
	s := []metrics.Sample{{Name: "/gc/gogc:percent"}, {Name: "/gc/heap/goal:bytes"}, {Name: "/gc/heap/live:bytes"}}
	wait := func(what string, ok func(percent, goal, live uint64) bool) {
		t.Helper()
		for start := time.Now(); time.Since(start) < time.Minute; {
			runtime.GC()
			metrics.Read(s)
			if ok(s[0].Value.Uint64(), s[1].Value.Uint64(), s[2].Value.Uint64()) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("%s: percentage %d, goal %d MB, live %d MB", what, s[0].Value.Uint64(), s[1].Value.Uint64()>>20, s[2].Value.Uint64()>>20)
	}
	const size = 256 << 20
	a := bigarray.Make[byte](size)
	wait("with a large array", func(percent, goal, live uint64) bool {
		return percent < 500 && live > size && goal < size+7*(live-size)+64<<20
	})
	runtime.KeepAlive(a)
	a = nil
	wait("without it", func(percent, goal, live uint64) bool { return percent == 500 })
}
