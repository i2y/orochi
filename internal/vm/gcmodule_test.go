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
	// constants until a collection, where orochi goes by their items. A
	// new tuple is tracked when an item's type is a GC type, and a
	// collection untracks it when no item can be tracked, as (int,): the
	// collector is off, so that no collection runs as the cases are made.
	{name: "tracked", src: `
gc.disable()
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
	// test_get_referents of Lib/test/test_gc.py.
	{name: "get_referents", src: `
alist = [1, 3, 5]
got = gc.get_referents(alist)
got.sort()
out.append(got == alist)

atuple = tuple(alist)
got = gc.get_referents(atuple)
got.sort()
out.append(got == alist)

adict = {1: 3, 5: 7}
expected = [1, 3, 5, 7]
got = gc.get_referents(adict)
got.sort()
out.append(got == expected)

got = gc.get_referents([1, 2], {3: 4}, (0, 0, 0))
got.sort()
out.append(got == [0, 0] + list(range(5)))

out.append(gc.get_referents(1, 'a', 4j) == [])
`},
	// The order in which the central types visit their referents.
	{name: "get_referents order", src: `
def desc(x):
    if isinstance(x, (str, int, type(None))):
        return repr(x)
    return type(x).__name__
def refs(o):
    return [desc(x) for x in gc.get_referents(o)]
out.append(refs([1, 'x', None]))
out.append(refs((2, None, 'a')))
out.append(refs({1: 'a', 2: 'b'}))
out.append(refs({'a': 1, 'b': 2}))
out.append(refs(slice('a', 'b', 'c')))
`},
	// Objects beyond the containers. The instance dict is read before
	// get_referents, which makes it; see also the instance attributes below.
	{name: "get_referents objects", src: `
def types(o):
    return [type(x).__name__ for x in gc.get_referents(o)]
class C:
    def meth(self):
        return self
c = C()
c.x = 1
c.y = 'y'
c.__dict__
out.append(types(c))
out.append(types(C))
def f(a, b=2, *args, c=3, **kw):
    return a
out.append(types(f))
out.append(types(gc))
out.append(types(iter([])))
out.append(types(c.meth))
out.append(types(len))
out.append(types(str.join))
r = _weakref.ref(c, lambda r: None)
out.append(types(r))
out.append(types(_weakref.ref(c)))
class S:
    __slots__ = ('a', 'b')
s = S()
s.a = []
s.b = 'b'
out.append(types(s))
`},
	// The traversal of memoryviews, exceptions and generators.
	{name: "get_referents more objects", src: `
def desc(x):
    if isinstance(x, (str, int, type(None), bool)):
        return repr(x)
    return type(x).__name__
def refs(o):
    return [desc(x) for x in gc.get_referents(o)]
b = bytearray(b'x')
m = memoryview(b)
out.append(refs(m))
out.append(refs(gc.get_referents(m)[0]))
out.append(refs(iter(m)))
out.append(refs(OSError(2, 'x')))
out.append(refs(StopIteration('x')))
out.append(refs(SystemExit('x')))
out.append(refs(ImportError('x', name='n', path='p')))
out.append(refs(SyntaxError('x')))
def gen():
    yield 1
g = gen()
out.append(refs(g))
g.close()
`},
	// orochi does not reuse the result tuples of enumerate and zip
	// (without reference counts it cannot know that the previous one is
	// unreferenced), so it does not have CPython's en_result and result
	// objects to visit.
	{name: "get_referents reused result tuples", difference: "orochi does not reuse enumerate/zip result tuples", src: `
def types(o):
    return [type(x).__name__ for x in gc.get_referents(o)]
out.append(types(enumerate([])))
out.append(types(zip([], [])))
`},
	// The attributes of an instance are its referents until its __dict__ is
	// made, which then is.
	{name: "get_referents instance attributes", src: `
def types(o):
    return [type(x).__name__ for x in gc.get_referents(o)]
class C:
    pass
c = C()
c.x = 1
c.y = 'y'
out.append(types(c))
c.z = []
out.append(types(c))
vars(c)
out.append(types(c))
class D:
    __slots__ = 's', '__dict__'
d = D()
d.s, d.t = 1, 2.5
out.append(types(d))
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

// TestReferentsOfClasses shows what gc.get_referents gives for classes, those of
// a metaclass of Python code with and without __slots__ and a __dict__ among them.
func TestReferentsOfClasses(t *testing.T) {
	checkSameAsCPython(t, `
import abc, enum, gc, types
class M(types.ModuleType): pass
class T(type): pass
class T0(type): __slots__ = ()
class T1(T): pass
class V(int): pass
ns = lambda: {"a": 1}
objs = [M("m"), T("K", (), ns()), T0("K", (), ns()), T1("K", (V,), ns()), types.ModuleType("n"), type("J", (), ns()), abc.ABCMeta("A", (), ns()), T("K", (dict,), ns())]
objs[1].x = objs
for x in objs:
    r = gc.get_referents(x)
    print(type(x).__name__, type(x) in r, [y.__name__ if isinstance(y, type) else type(y).__name__ for y in r])
print(T in gc.get_referents(objs[3]), T1 in gc.get_referents(objs[3]), int in gc.get_referents(5), gc.get_referents(int))
class E(enum.Enum): A = 1
print(enum.EnumMeta in gc.get_referents(E))
print("end")
`)
}
