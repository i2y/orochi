package orochi

import (
	"context"
	"errors"
	"math"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/vm"
)

// mappedMemory returns the memory that the Go runtime maps and has not
// returned to the operating system, which Go's memory limit counts.
func mappedMemory() int64 {
	s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(s)
	return int64(s[0].Value.Uint64() - s[1].Value.Uint64())
}

// setTestMemoryLimit sets the memory limit to headroom bytes over the
// memory that the process maps, until the test ends, and returns it. First
// it collects what earlier tests have left, until five collections in a row
// have freed nothing: an object with a finalizer keeps its memory until a
// collection after the one that finds it.
func setTestMemoryLimit(t *testing.T, headroom int64) int64 {
	t.Helper()
	goLimit := debug.SetMemoryLimit(-1)
	used := int64(math.MaxInt64)
	for same := 0; same < 5; same++ {
		debug.FreeOSMemory()
		waitGoFinalizers(t)
		if now := mappedMemory(); now < used-1<<20 {
			used, same = now, 0
		}
	}
	limit := mappedMemory() + headroom
	prev := SetMemoryLimit(limit)
	t.Cleanup(func() {
		SetMemoryLimit(prev)
		debug.SetMemoryLimit(goLimit)
	})
	return limit
}

// peakSampler records the largest mappedMemory while it runs, and calls over once
// when that passes most.
type peakSampler struct {
	most int64
	over func()
	peak atomic.Int64
	stop chan struct{}
	wg   sync.WaitGroup
}

func startPeakSampler() *peakSampler { return startPeakGuard(math.MaxInt64, nil) }

func startPeakGuard(most int64, over func()) *peakSampler {
	p := &peakSampler{most: most, over: over, stop: make(chan struct{})}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			if m := mappedMemory(); m > p.peak.Load() {
				if p.peak.Store(m); m > p.most && p.over != nil {
					p.over()
					p.over = nil
				}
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
		// Large blocks, each of which is refused or not before it is made.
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
		{"strcoll", "import _locale\n_locale.strcoll('x' * (150 << 20), 'x')"},
		{"strxfrm", "import _locale\n_locale.strxfrm('x' * (40 << 20))"},
		// The blocks of a deque are small, and no instruction runs between two calls.
		{"dequemap", "import collections\nlist(map(collections.deque, [[None] * (1 << 22)] * 64))"},
		{"dequecopy", "import collections\nlist(map(collections.deque.copy, [collections.deque([None] * (1 << 22))] * 64))"},
		{"dequeleft", "import collections\nany(map(collections.deque().extendleft, [(None,) * (1 << 22)] * 64))"},
		{"dequeview", "import collections\nany(map(collections.deque().extend, [dict.fromkeys(range(1 << 20)).keys()] * 256))"},
		// Small ones without an end, which the end of a collection stops.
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
			large := !strings.Contains(tc.src, "while True") && !strings.Contains(tc.src, "itertools") && tc.name != "elements"
			// The memory passes the limit by what the program allocates
			// while a collection runs: little here, but how much depends on
			// how fast the collection is and when it gets its turn, so for
			// the programs without an end the bound is only a guard, which
			// ends them before they take all the memory of the machine.
			over := int64(headroom)
			if !large {
				over = 3 << 30
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := startPeakGuard(limit+over, cancel)
			start := time.Now()
			err := it.Exec(ctx, tc.src)
			elapsed := time.Since(start)
			peak := p.end()
			t.Logf("%v, the memory peaked %d MiB over the limit of %d MiB", elapsed, (peak-limit)>>20, limit>>20)
			if peak > limit+over {
				t.Errorf("the memory peaked %d MiB over the limit", (peak-limit)>>20)
			}
			checkMemoryError(t, err)
			if got := evalString(t, it, "str(sum(range(10)))"); got != "45" {
				t.Fatalf("after the MemoryError, sum(range(10)) is %s", got)
			}
		})
	}
}

// TestMemoryLimitLZMA checks that the dictionaries of LZMA, which grow with
// the data, raise MemoryError at the limit, and that streams whose data fits
// work under it, whatever size their dictionaries may get.
func TestMemoryLimitLZMA(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import lzma
def filters(size):
    return [{'id': lzma.FILTER_LZMA2, 'preset': 0, 'dict_size': size}]
def compress(filters, mib):
    c = lzma.LZMACompressor(lzma.FORMAT_RAW, filters=filters)
    return b''.join([c.compress(bytes(1 << 20)) for i in range(mib)]) + c.flush()
def decompress(data, size):
    d = lzma.LZMADecompressor(lzma.FORMAT_RAW, filters=filters(size))
    n = len(d.decompress(data, 1 << 20))
    while not d.eof and not d.needs_input:
        n += len(d.decompress(b'', 1 << 20))
    return n
long = compress(filters(1 << 16), 600)
`); err != nil {
		t.Fatal(err)
	}
	const headroom = 256 << 20
	limit := setTestMemoryLimit(t, headroom)
	for _, tc := range []struct{ name, src, want string }{
		{"small", "str(len(compress([{'id': lzma.FILTER_LZMA2, 'preset': 9}], 1)) < 1000)", "True"},
		{"decompress small", "str(decompress(compress(filters(1 << 30), 3), 1 << 30))", "3145728"},
		{"decompress with a small dictionary", "str(decompress(long, 1 << 16))", "629145600"},
		{"compress", "str(len(compress([{'id': lzma.FILTER_LZMA2, 'preset': 9}], 200)))", ""},
		{"compress with a delta filter", "str(len(compress([{'id': lzma.FILTER_DELTA}, {'id': lzma.FILTER_LZMA2, 'preset': 9}], 200)))", ""},
		{"hash", "str(len(compress([{'id': lzma.FILTER_LZMA2, 'dict_size': 1 << 30, 'mf': lzma.MF_BT4}], 1)))", ""},
		{"decompress", "str(decompress(long, 1 << 30))", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := startPeakSampler()
			err := it.Exec(context.Background(), "result = "+tc.src)
			peak := p.end()
			if tc.want == "" {
				checkMemoryError(t, err)
			} else if err != nil {
				t.Fatal(err)
			} else if got := evalString(t, it, "result"); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
			if peak > limit+headroom {
				t.Errorf("the memory peaked %d MiB over the limit", (peak-limit)>>20)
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

// TestMemoryLimitUnfinishedObjects: coroutines, tasks, generators and futures
// that a program drops unfinished do not count as memory in use, though
// orochi keeps account of them to report them.
func TestMemoryLimitUnfinishedObjects(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import asyncio, warnings
warnings.simplefilter("ignore")
loop = asyncio.new_event_loop()
loop.set_exception_handler(lambda loop, context: None)
def run(): loop.run_until_complete(asyncio.sleep(0))
async def waits(block): await loop.create_future()
async def fails(block): raise ValueError
def coroutine(): c = waits(bytes(20 << 20))
def task(): loop.create_task(waits(bytes(20 << 20))); run()
def failed(): loop.create_task(fails(bytes(20 << 20))); run(); run()
def retrieved():
    a, b = (loop.create_task(fails(bytes(20 << 20))) for i in range(2)); run(); run()
    a.exception(); b.exception()
`); err != nil {
		t.Fatal(err)
	}
	setTestMemoryLimit(t, 100<<20)
	for _, name := range []string{"coroutine", "task", "failed", "retrieved"} {
		if err := it.Exec(context.Background(), "for i in range(30): "+name+"()"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := it.Exec(context.Background(), "loop.close()"); err != nil {
		t.Fatal(err)
	}
}

// TestMemoryLimitDroppedObjects: a program near the limit that drops objects
// with a finalizer, or unfinished ones, gets no MemoryError for the memory that
// these hold, also when Go starts no collection before the limit.
func TestMemoryLimitDroppedObjects(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	var limit int64
	host := NewModule("host", Members{
		"over": Func("over", func(*Thread, Args) (Object, error) {
			if mappedMemory() > limit {
				return True, nil
			}
			return False, nil
		}),
		"collections": Func("collections", func(th *Thread, _ Args) (Object, error) {
			var stats debug.GCStats
			debug.ReadGCStats(&stats)
			return th.NewInt(stats.NumGC), nil
		}),
	})
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{host} })
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import asyncio, host, time, warnings
warnings.simplefilter("ignore")
loop = asyncio.new_event_loop()
loop.set_exception_handler(lambda loop, context: None)
def run(): loop.run_until_complete(asyncio.sleep(0))
async def waits(block): await loop.create_future()
async def fails(block): raise ValueError
def pauses(block):
    try: yield
    finally: len(block)
class Finalized:
    def __init__(self, held): self.held = held
    def __del__(self): self.held
def coroutine(): c = waits(bytes(20 << 20))
def task(): loop.create_task(waits(bytes(20 << 20))); run()
def failed(): loop.create_task(fails(bytes(20 << 20))); run(); run()
def generator(): g = pauses(bytes(20 << 20)); next(g)
def deleted(): f = Finalized(bytes(20 << 20))
def chain(): f = Finalized(Finalized(bytes(20 << 20)))
def small():
    f = Finalized([bytes(20 << 10) for i in range(1 << 10)])
    del f
    # Over the limit Go collects while the program runs: how much a program that
    # goes on makes meanwhile depends on the machine. (Go collects before it makes
    # a large object there.)
    n = host.collections()
    while host.over() and host.collections() < n + 2: time.sleep(0.0001)
`); err != nil {
		t.Fatal(err)
	}
	limit = setTestMemoryLimit(t, 100<<20)
	for _, name := range []string{"coroutine", "task", "failed", "generator", "deleted", "chain", "small"} {
		p := startPeakSampler()
		if err := it.Exec(context.Background(), "for i in range(30): "+name+"()"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if peak := p.end(); peak > limit+(100<<20) {
			t.Errorf("%s: the memory peaked %d MiB over the limit", name, (peak-limit)>>20)
		}
	}
	if err := it.Exec(context.Background(), "loop.close()"); err != nil {
		t.Fatal(err)
	}
}

// TestUnfinishedObjectsHeapGrowth: the heap of a program that drops much data
// with failed and unfinished tasks and unawaited coroutines stays far below
// all that it drops, at the GC percent of cmd/orochi. The account of these
// objects keeps them alive in the first collection that finds them, from
// which Go computes the heap of the next.
func TestUnfinishedObjectsHeapGrowth(t *testing.T) {
	const env = "OROCHI_TEST_HEAP_GROWTH"
	if os.Getenv(env) == "" {
		// It runs in a process of its own: what other tests have left in
		// this one makes every heap larger.
		cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestUnfinishedObjectsHeapGrowth$", "-test.v", "-test.timeout=9m")
		// The program stands still during a collection, and makes nothing new
		// while collections follow one another (unwinding). How much garbage
		// it makes meanwhile, which Go counts as live, depends on the machine.
		cmd.Env = append(os.Environ(), env+"=1", "GODEBUG=gcstoptheworld=2")
		out, err := cmd.CombinedOutput()
		t.Logf("%s", out)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	defer debug.SetGCPercent(debug.SetGCPercent(500))
	peakOf := func(t *testing.T, name string) int64 {
		host := NewModule("host", Members{"unwinding": Func("unwinding", func(*Thread, Args) (Object, error) {
			if vm.PyGC_Unwinding() {
				return True, nil
			}
			return False, nil
		})})
		it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{host} })
		defer closeTestInterpreter(t, it)
		debug.FreeOSMemory()
		p := startPeakSampler()
		err := it.Exec(context.Background(), `
import asyncio, host, time, warnings
warnings.simplefilter("ignore")
async def fails(data): await asyncio.sleep(0); raise ValueError
async def waits(data): await asyncio.get_running_loop().create_future()
class Never:
    def __init__(self, data): self.data = data; self.coro = self.run()
    async def run(self): pass
async def main(name):
    loop = asyncio.get_running_loop()
    loop.set_exception_handler(lambda loop, context: None)
    for i in range(8000):
        data = bytes(200000)
        if name == "never": Never(data)
        else: loop.create_task(globals()[name](data))
        await asyncio.sleep(0)
        while host.unwinding(): time.sleep(0.0001)
asyncio.run(main("`+name+`"))
`)
		peak := p.end()
		if err != nil {
			t.Fatal(err)
		}
		return peak
	}
	for _, name := range []string{"fails", "waits", "never"} {
		t.Run(name, func(t *testing.T) {
			peak := peakOf(t, name)
			t.Logf("the memory peaked at %d MiB", peak>>20)
			if peak > 1000<<20 {
				t.Errorf("the memory peaked at %d MiB, of 1600 MB dropped", peak>>20)
			}
		})
	}
}
