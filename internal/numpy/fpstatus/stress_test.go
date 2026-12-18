// Stress test of fpstatus, the Go form of numpy/_core/src/npymath/ieee754.cpp (NumPy 2.5.5).

package fpstatus

import (
	"flag"
	"fmt"
	"math/rand"
	"os"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The stress test of the hardware mechanism: many goroutines, each opening brackets
// around clean arithmetic or around arithmetic that raises one known flag, while the
// garbage collector is forced, goroutines yield and sleep inside their brackets,
// loops run long enough to be preempted asynchronously, and the process signals
// itself with SIGURG (the signal of the runtime's asynchronous preemption, which
// runs the signal handler on whatever thread receives it). A bracket must read the
// flag it raised and no other: a lost flag or a spurious one fails the test.

//go:noinline
func spin(x float64, n int) float64 {
	// Exact arithmetic on small integers: raises no flag (not even inexact).
	for i := 0; i < n; i++ {
		x = x*3 + 1
		if x > 1e6 {
			x = 1
		}
	}
	return x
}

// raiseOne does arithmetic that raises exactly the flag want (0 for none) and stores
// its results.
func raiseOne(want int, out *[4]float64) {
	switch want {
	case 0:
		out[0] = add(one, 2)
		out[1] = mul(3, 5)
	case FPE_DIVIDEBYZERO:
		out[0] = div(one, zero)
	case FPE_OVERFLOW:
		out[0] = mul(big, 2)
	case FPE_UNDERFLOW:
		out[0] = div(tiny, 3)
	case FPE_INVALID:
		out[0] = div(zero, zero)
	case 100: // a flag set by hand
		SetFloatstatusInvalid()
	}
}

// only, from the environment variable FPSTRESS_ONLY, restricts the in-bracket events of
// the workers to one (0-6), to find which of them disturbs the flags.
var only = func() int {
	if v, err := strconv.Atoi(os.Getenv("FPSTRESS_ONLY")); err == nil {
		return v
	}
	return -1
}()

type stressStats struct {
	brackets, lost, spurious atomic.Int64
	first                    atomic.Value
}

func (s *stressStats) fail(msg string) {
	s.first.CompareAndSwap(nil, msg)
}

func stressWorker(id int, deadline time.Time, st *stressStats, locked bool) {
	rng := rand.New(rand.NewSource(int64(id)))
	kinds := []int{0, FPE_DIVIDEBYZERO, FPE_OVERFLOW, FPE_UNDERFLOW, FPE_INVALID, 100}
	var keep [][]byte
	for time.Now().Before(deadline) {
		want := kinds[rng.Intn(len(kinds))]
		var br Barrier
		var out [4]float64
		var bp *Barrier
		if locked {
			bp = &br
		}
		ClearFloatstatusBarrier(bp)
		raiseOne(want, &out)
		// Things that happen inside a bracket of the core: allocation (with GC
		// assists), a yield, a sleep, a long loop (preemption), more clean work.
		sw := rng.Intn(10)
		if only >= 0 {
			sw = only
		}
		switch sw {
		case 0:
			keep = append(keep[:0], make([]byte, 1<<(10+rng.Intn(10))))
		case 1:
			runtime.Gosched()
		case 2:
			time.Sleep(time.Duration(rng.Intn(300)) * time.Microsecond)
		case 3:
			out[1] = spin(1, 2_000_000+rng.Intn(4_000_000)) // some ms
		case 6:
			// Long enough (tens of ms) for sysmon to preempt it asynchronously when
			// other goroutines wait for a P, which they do: there are more workers
			// than Ps.
			out[1] = spin(1, 20_000_000+rng.Intn(40_000_000))
		case 4:
			for i := 0; i < 50; i++ {
				keep = append(keep, make([]byte, 512))
			}
			keep = keep[:0]
		}
		out[2] = spin(out[2], 100)
		got := GetFloatstatusBarrier(bp)
		st.brackets.Add(1)
		if want == 100 {
			want = FPE_INVALID
		}
		if got != want {
			if got&want != want {
				st.lost.Add(1)
			}
			if got&^want != 0 {
				st.spurious.Add(1)
			}
			st.fail(fmt.Sprintf("worker %d: want flags %d, got %d (in-bracket event %d)", id, want, got, sw))
		}
	}
}

func runStress(t *testing.T, locked bool, d time.Duration) *stressStats {
	var st stressStats
	deadline := time.Now().Add(d)
	var wg sync.WaitGroup
	workers := 2 * runtime.GOMAXPROCS(0) // more locked threads than CPUs: the OS moves them
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			stressWorker(i, deadline, &st, locked)
		}(i)
	}
	stop := make(chan struct{})
	var bg sync.WaitGroup
	bg.Add(3)
	go func() { // forced collections
		defer bg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				runtime.GC()
				time.Sleep(2 * time.Millisecond)
			}
		}
	}()
	go func() { // garbage
		defer bg.Done()
		var sink [][]float64
		for {
			select {
			case <-stop:
				return
			default:
				sink = append(sink, make([]float64, 4096))
				if len(sink) > 256 {
					sink = nil
				}
			}
		}
	}()
	go func() { // SIGURG at ourselves, where there are signals
		defer bg.Done()
		selfSignal(stop)
	}()
	wg.Wait()
	close(stop)
	bg.Wait()
	return &st
}

// stressFor is how long TestStressBrackets runs. It is short by default because go test
// runs the packages' tests in parallel and the workers take every CPU, which delays the
// tests of time limits in other packages; -fpstatus.stress=30s runs it longer.
var stressFor = flag.Duration("fpstatus.stress", 500*time.Millisecond, "how long TestStressBrackets runs")

func TestStressBrackets(t *testing.T) {
	skipUnsupported(t)
	d := *stressFor
	if testing.Short() {
		d = min(d, 200*time.Millisecond)
	}
	st := runStress(t, true, d)
	t.Logf("%d brackets, %d lost, %d spurious", st.brackets.Load(), st.lost.Load(), st.spurious.Load())
	if m := st.first.Load(); m != nil {
		t.Errorf("%s (%d lost, %d spurious of %d brackets)", m, st.lost.Load(), st.spurious.Load(), st.brackets.Load())
	}
}

// The control: the same work without the thread lock. It only reports, because the
// number of wrong results depends on the scheduler; it shows what the lock is for.
func TestStressWithoutLockReports(t *testing.T) {
	skipUnsupported(t)
	if testing.Short() {
		t.Skip("control experiment")
	}
	st := runStress(t, false, 300*time.Millisecond)
	t.Logf("without the lock: %d brackets, %d lost, %d spurious", st.brackets.Load(), st.lost.Load(), st.spurious.Load())
}
