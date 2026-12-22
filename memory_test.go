package orochi

import (
	"context"
	"errors"
	"math"
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// mappedMemory returns the memory that the Go runtime maps and has not
// returned to the operating system, which Go's memory limit counts.
func mappedMemory() int64 {
	s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(s)
	return int64(s[0].Value.Uint64() - s[1].Value.Uint64())
}

// setTestMemoryLimit sets the memory limit to headroom bytes over the
// memory that the process maps after a collection, until the test ends,
// and returns it.
func setTestMemoryLimit(t *testing.T, headroom int64) int64 {
	t.Helper()
	goLimit := debug.SetMemoryLimit(-1)
	debug.FreeOSMemory() // what earlier tests have left
	limit := mappedMemory() + headroom
	prev := SetMemoryLimit(limit)
	t.Cleanup(func() {
		SetMemoryLimit(prev)
		debug.SetMemoryLimit(goLimit)
	})
	return limit
}

// peakSampler records the largest mappedMemory while it runs.
type peakSampler struct {
	peak atomic.Int64
	stop chan struct{}
	wg   sync.WaitGroup
}

func startPeakSampler() *peakSampler {
	p := &peakSampler{stop: make(chan struct{})}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			if m := mappedMemory(); m > p.peak.Load() {
				p.peak.Store(m)
			}
			select {
			case <-p.stop:
				return
			case <-tick.C:
			}
		}
	}()
	return p
}

func (p *peakSampler) end() int64 {
	close(p.stop)
	p.wg.Wait()
	return p.peak.Load()
}

// checkMemoryError checks that err is the error of a Run whose Python code
// raised MemoryError.
func checkMemoryError(t *testing.T, err error) {
	t.Helper()
	var exc *Exception
	if !errors.As(err, &exc) {
		t.Fatalf("Run returned %v, want a MemoryError", err)
	}
	if exc.Type != "MemoryError" {
		t.Fatalf("the Python exception is %s: %s, want MemoryError", exc.Type, exc.Message)
	}
}

// TestMemoryLimit checks that Python code raises MemoryError instead of
// taking the memory of the process past the limit: in the allocations of
// large blocks, and as structures grow by small objects. The interpreter
// works on afterwards.
func TestMemoryLimit(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	const headroom = 256 << 20
	limit := setTestMemoryLimit(t, headroom)
	for _, tc := range []struct{ name, src string }{
		{"bytes", "b'x' * (1 << 30)"},
		{"str", "'x' * (1 << 30)"},
		{"list", "[None] * (1 << 27)"},
		{"tuple", "(None,) * (1 << 27)"},
		{"bytearray", "bytearray(1 << 30)"},
		{"lshift", "1 << (1 << 33)"},
		{"pow", "7 ** (1 << 32)"},
		{"listgrow", "list(range(1 << 30))"},
		{"dict", "dict.fromkeys(range(1 << 27))"},
		{"set", "set(range(1 << 27))"},
		{"join", "b''.join([b'x' * (1 << 20)] * 1024)"},
		{"small", `
def grow():
    l = []
    while True:
        l.append(bytes(1000))
grow()
`},
		{"smallstr", `
def grow():
    l = []
    while True:
        l.append(str(len(l)) * 10)
grow()
`},
		// Loops of Go code over an iterator without end.
		{"deque", "import collections, itertools\ncollections.deque(itertools.count())"},
		{"tee", "import collections, itertools\nt1, t2 = itertools.tee(itertools.count())\ncollections.deque(t1, maxlen=0)"},
		{"elements", "import _elementtree\ne = _elementtree.Element('a')\ne.append(e)\nnext(e.iter('b'))"},
		{"nested", `
def grow():
    x = None
    while True:
        x = [x, x]
        x = [x]
grow()
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := startPeakSampler()
			start := time.Now()
			err := it.Exec(context.Background(), tc.src)
			elapsed := time.Since(start)
			peak := p.end()
			checkMemoryError(t, err)
			t.Logf("%v, the memory peaked %d MiB over the limit of %d MiB", elapsed, (peak-limit)>>20, limit>>20)
			// The memory passes the limit by what the program allocates
			// while a collection runs: little, but the collection of a
			// long chain (nested) is slow, as it cannot be marked in
			// parallel, and slower on a busy machine. Without the limit,
			// each of these grows without end.
			over := int64(headroom)
			if tc.name == "nested" {
				over *= 2
			}
			if peak > limit+over {
				t.Errorf("the memory peaked %d MiB over the limit", (peak-limit)>>20)
			}
			if got := evalString(t, it, "str(sum(range(10)))"); got != "45" {
				t.Fatalf("after the MemoryError, sum(range(10)) is %s", got)
			}
		})
	}
}

// TestMemoryLimitThreads checks that a thread that takes the memory past
// the limit raises MemoryError, and that the thread that waits for it goes
// on once it has ended and its memory is free.
func TestMemoryLimitThreads(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	setTestMemoryLimit(t, 256<<20)
	err := it.Exec(context.Background(), `
import threading
def grow():
    l = []
    while True:
        l.append(bytes(1000))
raised = []
def worker():
    try:
        grow()
    except MemoryError:
        raised.append('MemoryError')
th = threading.Thread(target=worker)
th.start()
th.join()
total = 0
for i in range(100000):
    total += i
`)
	if err != nil {
		t.Fatalf("the waiting thread: %v", err)
	}
	if got := evalString(t, it, "str(raised)"); got != "['MemoryError']" {
		t.Fatalf("the growing thread raised %s, want ['MemoryError']", got)
	}
}

// TestMemoryLimitNone checks that without a limit, or with one that the
// program stays under, nothing raises MemoryError.
func TestMemoryLimitNone(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	const src = `
def grow():
    l = []
    for i in range(200000):
        l.append(bytes(500))
    return len(b'x' * (64 << 20)) + len(l)
n = grow()
`
	if got := SetMemoryLimit(-1); got != math.MaxInt64 {
		t.Fatalf("the limit at the start is %d, want math.MaxInt64", got)
	}
	if err := it.Exec(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	setTestMemoryLimit(t, 1<<30)
	if err := it.Exec(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if got := evalString(t, it, "str(n)"); got != "67308864" {
		t.Fatalf("n is %s", got)
	}
}
