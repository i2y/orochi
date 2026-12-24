package vm

import (
	"math"
	"runtime/debug"
	"testing"
)

// TestMemoryLimitVisits: once a collection has found the memory over the limit, the
// text of a container is one visit, however many items it has, so that the eval breaker
// can still run the finalizers of the dropped objects first; the visits of code that
// looks once in n items count n.
func TestMemoryLimitVisits(t *testing.T) {
	g := newGILTest(t)
	if e := g.run(g.ts, `
values = [[0] * 300, (0,) * 300, dict.fromkeys(range(300), 0), [[0] * 100] * 5, ['a' * 5000]]
`); e != "" {
		t.Fatal(e)
	}
	values := asList(PyDict_GetItemString(g.ts, g.globals, "values")).ObItem
	goLimit := debug.SetMemoryLimit(-1)
	prev := PyMem_SetMemoryLimit(1)
	debug.SetMemoryLimit(math.MaxInt64)
	defer func() {
		PyMem_SetMemoryLimit(prev)
		debug.SetMemoryLimit(goLimit)
	}()
	over := func() {
		_Py_set_eval_breaker_bit(g.ts, _PY_MEMORY_BIT)
		g.ts.visitsLook.Store(true)
		g.ts.memoryVisits = 0
	}
	for _, v := range values {
		over()
		if PyObject_Repr(g.ts, v).IsNULL() {
			t.Errorf("a %s of %d items: %s", Py_TYPE(v).TpName, PyObject_Size(g.ts, v), formatExceptionForPanic(g.ts))
			PyErr_Clear(g.ts)
		}
	}
	for _, test := range []struct {
		n    int
		want bool
	}{{1, false}, {memoryVisits - 1, false}, {memoryVisits, true}} {
		over()
		if got := X_Py_CheckVisits(g.ts, test.n); got != test.want {
			t.Errorf("a look after %d items: %v, want %v", test.n, got, test.want)
		}
		PyErr_Clear(g.ts)
	}
	_Py_unset_eval_breaker_bit(g.ts, _PY_MEMORY_BIT)
	g.ts.memoryVisits = 0
}
