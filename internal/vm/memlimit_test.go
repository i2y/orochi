package vm

import (
	"math"
	"runtime"
	"runtime/debug"
	"strings"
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

// memoryOver sets the memory limit to a byte and returns the previous one. For such a
// limit Go may begin a collection at once: one that sets no bits comes after it, so that
// only those of the program count. The thread has had the rest after a MemoryError
// (mem_raised).
func memoryOver(g *gilTest) int64 {
	prev := PyMem_SetMemoryLimit(1)
	debug.SetMemoryLimit(math.MaxInt64)
	mem_collect()
	_Py_unset_eval_breaker_bit(g.ts, _PY_MEMORY_BIT)
	g.ts.memoryRest, g.ts.memoryRested = 0, memShortages.Load()
	return prev
}

// giveCollect gives the program of g the function collect(), which collects and waits
// until that has asked the thread for a MemoryError.
func giveCollect(g *gilTest) {
	collect := PyCFunction_NewEx(&PyMethodDef{MlName: "collect", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, _ Value) Value {
		before, end := memOverCycle.Load(), time.Now().Add(time.Minute)
		runtime.GC()
		for memOverCycle.Load() == before || !_Py_eval_breaker_bit_is_set(ts, _PY_MEMORY_BIT) {
			if time.Now().After(end) {
				PyErr_SetString(ts, PyExc_RuntimeError, "the collection was not noticed")
				return NULL
			}
			time.Sleep(time.Millisecond)
		}
		return Py_None
	})}, NULL, NULL)
	if PyDict_SetItemString(g.ts, g.globals, "collect", collect) < 0 {
		g.t.Fatal(formatExceptionForPanic(g.ts))
	}
}

// TestMemoryErrorOnce checks that the handler of a MemoryError gets no second one, however
// many collections find the memory over the limit meanwhile, and that a program that
// lets nothing go does get it later. While the memory stays over the limit, this holds
// for the first MemoryError only.
func TestMemoryErrorOnce(t *testing.T) {
	g := newGILTest(t)
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	goLimit := debug.SetMemoryLimit(-1)
	prev := memoryOver(g)
	defer func() {
		PyMem_SetMemoryLimit(prev)
		debug.SetMemoryLimit(goLimit)
	}()
	giveCollect(g)
	if e := g.run(g.ts, `
def run(ask):
    seen = []
    try:
        try:
            ask()
            for i in range(1000): pass
            seen.append('no error')
        except MemoryError:
            collect()
            for i in range(100): pass
            collect()
            seen.append('handled')
            for i in range(1000): pass
            seen.append('no second error')
    except MemoryError:
        seen.append('second')
    return repr(seen)
def refused(): bytearray(1 << 62)
`); e != "" {
		t.Fatal(e)
	}
	for _, c := range []struct {
		ask, want string
		rested    bool
	}{
		{"collect", "['handled', 'second']", false},
		{"refused", "['handled', 'second']", false},
		{"collect", "['second']", true},
		{"refused", "['second']", true},
	} {
		if !c.rested {
			g.ts.memoryRested = 0
		}
		if e := g.run(g.ts, "got = run("+c.ask+")"); e != "" {
			t.Fatalf("%s: %s", c.ask, e)
		}
		if got, _ := PyUnicode_AsGoString(g.get("got")); got != c.want {
			t.Errorf("%s, had its rest %v: %s, want %s", c.ask, c.rested, got, c.want)
		}
	}
}

// TestMemoryErrorDropped checks that a program that causes a MemoryError again and again,
// and drops it, does not grow past the limit without end: with a block that is refused
// without a collection, and with one that is refused after one.
func TestMemoryErrorDropped(t *testing.T) {
	for _, size := range []string{"1 << 62", "1 << 30"} {
		g := newGILTest(t)
		limitMemory(t, 16<<20)
		if e := g.run(g.ts, `
kept, n = None, 0
try:
    while n < 5_000: # 100 MB
        try: bytearray(`+size+`)
        except MemoryError: pass
        kept = kept, bytearray(20_000) # no block that is large itself
        n += 1
    got = 'grows without end'
except MemoryError:
    kept, got = None, 'ended'
got += f' after {n} blocks of 20 kB'
`); e != "" {
			t.Fatalf("%s: %s", size, e)
		}
		got, _ := PyUnicode_AsGoString(g.get("got"))
		t.Logf("%s: %s", size, got)
		if !strings.HasPrefix(got, "ended") {
			t.Errorf("%s: the program is not stopped", size)
		}
	}
}
