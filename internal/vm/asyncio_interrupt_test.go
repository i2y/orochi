package vm

import (
	"math"
	"runtime"
	"runtime/debug"
	"testing"
	"time"
)

// TestMemoryErrorInAsyncio checks where the MemoryError of the memory limit waits, and for
// how long: a function that gives itself out as one of asyncio stays in its reach. Only
// the program collects, and each collection finds the memory over the limit.
func TestMemoryErrorInAsyncio(t *testing.T) {
	g := newGILTest(t)
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	goLimit := debug.SetMemoryLimit(-1)
	// limit sets the memory limit to a byte. For such a limit Go may begin a collection at
	// once: one that sets no bits comes after it, so that only those of the program count.
	limit := func() int64 {
		prev := PyMem_SetMemoryLimit(1)
		debug.SetMemoryLimit(math.MaxInt64)
		mem_collect()
		_Py_unset_eval_breaker_bit(g.ts, _PY_MEMORY_BIT)
		return prev
	}
	prev := limit()
	defer func() {
		PyMem_SetMemoryLimit(prev)
		debug.SetMemoryLimit(goLimit)
	}()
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
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	if e := g.run(g.ts, `
source = '''
def run(f=None):
    collect()
    for i in range(5): pass
    seen.append('first')
    if f: f()
    collect()
    for i in range(5): pass
    seen.append('second')

def call(f):
    f()
'''

def module(name):
    space = {'__name__': name, 'collect': collect, 'seen': seen}
    exec(source, space)
    return space

def other():
    seen.append('other')

seen = []
program, tasks, selectors, own = map(module, ('program', 'asyncio.tasks', 'selectors', 'orochi._await'))
`); e != "" {
		t.Fatal(e)
	}
	for _, c := range []struct{ code, want string }{
		{"program['run']()", "[]"},
		{"selectors['run']()", "[]"},
		// Until the next collection that finds the memory over the limit, or until it calls
		// a function of the program.
		{"tasks['run']()", "['first']"},
		{"tasks['run'](other)", "['first']"},
		{"own['run']()", "['first']"},
		{"tasks['call'](selectors['run'])", "['first']"},
		{"tasks['call'](program['run'])", "[]"},
	} {
		if e := g.run(g.ts, "seen.clear()\ntry: "+c.code+"\nexcept MemoryError: got = repr(seen)\nelse: got = 'no error'"); e != "" {
			t.Fatalf("%s: %s", c.code, e)
		}
		if got, _ := PyUnicode_AsGoString(g.get("got")); got != c.want {
			t.Errorf("%s: %s, want %s", c.code, got, c.want)
		}
	}

	// It is raised by the event loop when no function of the program begins: between two of
	// its turns. The loop ends as after another exception.
	PyMem_SetMemoryLimit(prev)
	if e := g.run(g.ts, `
import asyncio, gc, itertools, types
@types.coroutine
def turns(n): yield from itertools.repeat(None, n)
async def main():
    try:
        asyncio.get_running_loop().call_soon(collect)
        await turns(1000)
        seen.append('all turns')
    finally:
        await turns(3)
        seen.append('finally')
asyncio.run(turns(1))
seen.clear()
gc.collect()
`); e != "" {
		t.Fatal(e)
	}
	// The callbacks of weak references that the imports left run here.
	if e := g.run(g.ts, "for i in range(10): module('program')"); e != "" {
		t.Fatal(e)
	}
	limit()
	if e := g.run(g.ts, "try: asyncio.run(main())\nexcept MemoryError: seen.append('MemoryError')\ngot = repr(seen)"); e != "" {
		t.Fatal(e)
	}
	if got, _ := PyUnicode_AsGoString(g.get("got")); got != "['finally', 'MemoryError']" {
		t.Errorf("an event loop: %s\nstandard error: %s", got, g.stderr.String())
	}
}
