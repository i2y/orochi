package vm

import "testing"

// The differential tests of the gc module run as those of
// weakrefobject_test.go (runWeakrefTest, weakrefTestCPython).

func TestGCDifferential(t *testing.T) {
	checkWeakrefTests(t, gcTestCases)
}

var gcTestCases = []weakrefTestCase{
	// The functions' results and errors, the constants and the
	// docstrings. get_objects() lists nothing in orochi (no object is
	// tracked), so only the type of its result is compared.
	{name: "api", src: `
def show(f):
    try:
        out.append(f())
    except Exception as e:
        out.append(type(e).__name__ + ': ' + str(e))
out.append(gc.isenabled())
gc.disable()
out.append(gc.isenabled())
gc.enable()
out.append(gc.isenabled())
t = gc.get_threshold()
out.append(t)
gc.set_threshold(100)
out.append(gc.get_threshold())
gc.set_threshold(700, 5)
out.append(gc.get_threshold())
gc.set_threshold(700, 5, 6)
out.append(gc.get_threshold())
gc.set_threshold(*t)
show(lambda: gc.set_threshold())
show(lambda: gc.set_threshold(1, 2, 3, 4))
show(lambda: gc.set_threshold('a'))
show(lambda: gc.set_threshold(1.5))
out.append(gc.get_debug())
gc.set_debug(gc.DEBUG_SAVEALL)
out.append(gc.get_debug())
gc.set_debug(0)
show(lambda: gc.set_debug('x'))
show(lambda: gc.set_debug())
out.append([gc.DEBUG_STATS, gc.DEBUG_COLLECTABLE, gc.DEBUG_UNCOLLECTABLE, gc.DEBUG_SAVEALL, gc.DEBUG_LEAK])
out.append((gc.garbage, gc.callbacks))
gc.disable()
gc.collect()
out.append(gc.get_count())
gc.collect(0)
out.append(gc.get_count())
gc.collect(0)
out.append(gc.get_count())
gc.collect(1)
out.append(gc.get_count())
gc.collect(2)
out.append(gc.get_count())
gc.enable()
show(lambda: gc.collect(3))
show(lambda: gc.collect(-1))
show(lambda: gc.collect('x'))
show(lambda: gc.collect(1.5))
show(lambda: gc.collect(generation=4))
show(lambda: gc.collect(1, 2))
show(lambda: type(gc.collect(generation=0)).__name__)
for g in (3, -2, 'x', 1.5):
    show(lambda: gc.get_objects(generation=g))
show(lambda: gc.get_objects(1, 2))
show(lambda: (type(gc.get_objects(None)).__name__, type(gc.get_objects(-1)).__name__, type(gc.get_objects(generation=0)).__name__))
show(lambda: [sorted(s) for s in gc.get_stats()])
show(lambda: gc.is_finalized(object()))
show(lambda: gc.is_tracked())
show(lambda: gc.get_freeze_count())
gc.freeze()
gc.unfreeze()
show(lambda: gc.get_freeze_count())
show(lambda: gc.get_referents())
show(lambda: gc.get_referrers())
show(lambda: gc.get_referents(x=1))
show(lambda: [n for n in dir(gc) if not n.startswith('__')])
show(lambda: gc.__doc__)
for name in [m for m in dir(gc) if not m.startswith('_') and callable(getattr(gc, m))]:
    f = getattr(gc, name)
    show(lambda: (name, f.__doc__, f.__text_signature__))
`},
	// is_tracked() of objects as they are made. The tuples are built when
	// the code runs: CPython tracks the tuples of a code object's
	// constants until a collection, where orochi goes by their items.
	{name: "tracked", src: `
class C: pass
def f(): pass
def gen(): yield 1
one, two, a, none = 1, 2, 'a', None
cases = [1, 1.5, 1j, 'a', b'b', None, True, Ellipsis, (), (one, two), (one, a, none), (one, []), ([],), (C(),), (int,), (C,),
         [], [1], {}, {'a': 1}, {'a': []}, set(), {1}, frozenset(), frozenset([1]), C(), C, int, type,
         len, f, lambda: 0, gen(), object(), range(3), slice(1, 2), C().__init__, [].append,
         gc, _weakref.ref(C), iter([]), {}.keys(), property(), staticmethod(f), classmethod(f), super(C, C()),
         list[int], int | str, NotImplemented, type(None), ValueError(), ValueError, enumerate([]), zip(), map(f, []),
         reversed([]), sys]
out.append([gc.is_tracked(x) for x in cases])
out.append([gc.is_tracked(tuple(x for x in y)) for y in ([], [1], [[]], [C()], [1, 'a'])])
out.append([gc.is_tracked(tuple(y)) for y in ([], [1], [[]], [C()], [1, 'a'])])
`},
	// gc.callbacks: the phases and the keys of the info dict.
	{name: "callbacks", src: `
gc.disable()
gc.collect()
log = []
def cb(phase, info):
    log.append((phase, sorted(info), info['generation']))
gc.callbacks.append(cb)
gc.collect()
gc.collect(0)
gc.collect(1)
gc.callbacks.remove(cb)
gc.collect()
out.append(log)
gc.enable()
`},
	// Callbacks that raise go to sys.unraisablehook.
	{name: "callbacks raising", src: `
gc.disable()
def bad(phase, info):
    if phase == 'stop':
        raise KeyError('k')
unr = []
sys.unraisablehook = lambda u: unr.append((u.exc_type.__name__, str(u.exc_value), u.err_msg, u.object is bad))
gc.callbacks.append(bad)
gc.collect()
gc.callbacks.remove(bad)
out.append(unr)
gc.callbacks.append(1)
try:
    gc.collect()
except Exception as e:
    out.append(type(e).__name__)
gc.callbacks.remove(1)
out.append(unr[1:])
old = gc.callbacks
gc.callbacks = None
out.append(gc.collect() >= 0)
gc.callbacks = old
gc.enable()
`},
}

// TestGCFromGo uses the C API of the collector from Go.
func TestGCFromGo(t *testing.T) {
	ts := newTestThreadState(t)
	for _, step := range []struct {
		name string
		f    func(*ThreadState) int
		want int
	}{
		{"PyGC_IsEnabled", PyGC_IsEnabled, 1},
		{"PyGC_Disable", PyGC_Disable, 1},
		{"PyGC_IsEnabled", PyGC_IsEnabled, 0},
		{"PyGC_Disable", PyGC_Disable, 0},
		{"PyGC_Collect", PyGC_Collect, 0},
		{"PyGC_Enable", PyGC_Enable, 0},
		{"PyGC_Enable", PyGC_Enable, 1},
		{"PyGC_Collect", PyGC_Collect, 0},
	} {
		if got := step.f(ts); got != step.want {
			t.Errorf("%s = %d, want %d", step.name, got, step.want)
		}
	}
	for _, c := range []struct {
		obj  Value
		want int
	}{
		{MakeInt(1), 0},
		{PyUnicode_FromString("a"), 0},
		{PyList_New(0).value(), 1},
		{newDict().value(), 1},
		{typeValue(&PyLong_Type), 0},
		{PyTuple_New(0).value(), 0},
	} {
		if got := PyObject_GC_IsTracked(c.obj); got != c.want {
			t.Errorf("PyObject_GC_IsTracked(%s) = %d, want %d", reprOf(t, ts, c.obj), got, c.want)
		}
		if got := PyObject_GC_IsFinalized(c.obj); got != 0 {
			t.Errorf("PyObject_GC_IsFinalized(%s) = %d, want 0", reprOf(t, ts, c.obj), got)
		}
	}
}
