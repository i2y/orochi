package vm

import (
	"math"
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

// TestGCPercentRule checks the percentage for programs of several sizes that
// allocate at several speeds.
func TestGCPercentRule(t *testing.T) {
	const MB = 1 << 20
	at := func(scanned int, speed float64) int { return gc_percent(scanned, speed, 14) }
	usual := at(20*MB, 700*MB)
	if usual != gcPercentUsual {
		t.Errorf("%d for the usual program, want %d", usual, gcPercentUsual)
	}
	// Four times the speed gives twice the room, and 16 times the heap 8 times.
	if got := at(320*MB, 700*MB); got != usual/2 {
		t.Errorf("%d for 320 MB, want %d", got, usual/2)
	}
	if got := at(20*MB, 175*MB); got != usual/2 {
		t.Errorf("%d for a slow program, want %d", got, usual/2)
	}
	// With two processors the marking takes four times as long, or the limit is reached.
	if got := gc_percent(20*MB, 700*MB, 2); got != min(2*usual, gcPercentFirst) {
		t.Errorf("%d with two processors, want %d", got, min(2*usual, gcPercentFirst))
	}
	if got := gc_percent(20*MB, 700*MB, 8); got != usual {
		t.Errorf("%d with eight processors, want %d", got, usual)
	}
	// The limits, and what no program should have.
	for _, c := range []struct {
		scanned int
		speed   float64
		want    int
	}{
		{20 * MB, 0, gcPercentLeast},
		{1000 * MB, 10 * MB, gcPercentLeast},
		{1 * MB, 5000 * MB, gcPercentFirst},
		{0, 0, gcPercentLeast},
		{0, 700 * MB, gcPercentFirst},
		{20 * MB, math.Inf(1), gcPercentFirst},
	} {
		if got := at(c.scanned, c.speed); got != c.want {
			t.Errorf("gc_percent(%d MB, %g MB/s) = %d, want %d", c.scanned/MB, c.speed/MB, got, c.want)
		}
	}
	// More data never means less room, nor does more speed.
	for scanned := MB; scanned < 4000*MB; scanned *= 2 {
		for speed := 10.0 * MB; speed < 8000*MB; speed *= 2 {
			room := scanned / 100 * at(scanned, speed)
			if next := scanned / 100 * 2 * at(2*scanned, speed); next < room {
				t.Errorf("%d MB at %g MB/s have a room of %d MB, twice as much data %d MB", scanned/MB, speed/MB, room/MB, next/MB)
			}
			if at(scanned, 2*speed) < at(scanned, speed) {
				t.Errorf("%d MB: less room at twice %g MB/s", scanned/MB, speed/MB)
			}
		}
	}
}

// TestAllocSpeed checks the mean of the speeds, and that a collection right after
// another one does not count.
func TestAllocSpeed(t *testing.T) {
	at := time.Unix(1000, 0)
	s := allocSpeed{at: at, allocated: 100}
	step := func(passed time.Duration, bytes uint64, want float64) {
		t.Helper()
		at = at.Add(passed)
		s.add(at, bytes)
		if s.perSecond != want {
			t.Errorf("%g bytes per second, want %g", s.perSecond, want)
		}
	}
	step(time.Second, 1100, 1000)
	step(time.Millisecond, 9000, 1000) // too short
	step(999*time.Millisecond, 4100, 2000)
	step(2*time.Second, 4100, 1000)
	step(-time.Second, 5000, 1000)
}

// TestGCPaceRuled checks that PyMem_PaceGC starts at the first percentage, that the
// percentage goes down after a collection of a program that allocates little, and
// that PyMem_SetGCPercent ends the rule.
func TestGCPaceRuled(t *testing.T) {
	prev := debug.SetGCPercent(500)
	defer PyMem_SetGCPercent(prev)
	percent := func() int {
		s := []metrics.Sample{{Name: "/gc/gogc:percent"}}
		metrics.Read(s)
		return int(s[0].Value.Uint64())
	}
	PyMem_PaceGC()
	if got := percent(); got != gcPercentFirst {
		t.Fatalf("%d at the start, want %d", got, gcPercentFirst)
	}
	// The speed of a program that has allocated nothing since an hour.
	set := func() {
		gcPace.Lock()
		gcPace.speed = allocSpeed{at: time.Now().Add(-time.Hour), allocated: allocatedBytes()}
		gcPace.Unlock()
	}
	set()
	gc_pace_cycle()
	if got := percent(); got != gcPercentLeast {
		t.Fatalf("%d for a program that allocates nothing, want %d", got, gcPercentLeast)
	}
	PyMem_SetGCPercent(200)
	set()
	gc_pace_cycle()
	if got := percent(); got != 200 {
		t.Fatalf("%d after PyMem_SetGCPercent(200)", got)
	}

	// A large array does not count for the rule, but for the percentage that is set.
	const size = 256 << 20
	array := bigarray.Make[byte](size)
	runtime.GC()
	PyMem_PaceGC()
	gcPace.Lock()
	gcPace.speed = allocSpeed{at: time.Now().Add(time.Hour), perSecond: 700 << 20}
	gcPace.Unlock()
	gc_pace_cycle()
	gcPace.Lock()
	base, current := gcPace.base, gcPace.current
	gcPace.Unlock()
	// The rest of the heap is what the other tests have left, so its size is not known.
	live := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(live)
	if least := gc_percent(int(live[0].Value.Uint64()), 700<<20, runtime.GOMAXPROCS(0)); base <= least || current >= base {
		t.Fatalf("%d with a large array, of %d without it, want less than that, and that more than %d", current, base, least)
	}
	runtime.KeepAlive(array)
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
