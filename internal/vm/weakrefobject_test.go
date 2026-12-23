package vm

import (
	"fmt"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"
	"weak"
)

// The tests of weakrefobject.go, weakrefmodule.go and gcmodule.go run
// Python sources with orochi and with CPython 3.15 and compare what each
// appends to the list out. CPython frees an object as soon as nothing refers
// to it, orochi when Go's collector finds it unreachable: the sources drop
// referents in functions that return (so that no variable of a running
// frame keeps them), call gc.collect() and only then look at what happened.

// weakrefTestAddr matches the addresses that reprs show.
var weakrefTestAddr = regexp.MustCompile(`0x[0-9a-f]+`)

// runWeakrefTest runs src as the __main__ module of a new interpreter whose
// globals have the modules _weakref and gc, a module sys and an empty list
// out, and returns the str() of the items of out, one per line, with the
// addresses masked.
//
// orochi: the import system is not set up in these tests, so src does not
// import _weakref, gc and sys, which the CPython run imports
// (weakrefTestCPython). The module sys has nothing but what src sets in it
// (sys.unraisablehook), and it is the interpreter's sys, where
// PyErr_FormatUnraisable looks for the hook.
//
// A panic is recovered and returned as the output, with the stack, so
// that one case cannot stop the others.
func runWeakrefTest(t *testing.T, src string) (got string) {
	t.Helper()
	defer func() {
		if e := recover(); e != nil {
			got = fmt.Sprintf("panic: %v\n%s", e, debug.Stack())
		}
	}()
	ts := newTestThreadState(t)
	builtins := _PyBuiltin_Init(ts)
	if builtins.IsNULL() {
		t.Fatalf("_PyBuiltin_Init: %s", formatExceptionForPanic(ts))
	}
	ts.interp.builtins = _PyModule_GetDict(builtins)
	sys := mustOK(t, ts, PyModule_New(ts, "sys"))
	ts.interp.sysdict = _PyModule_GetDict(sys)
	out := PyList_New(0)
	globals := newDict()
	for _, g := range []struct {
		name  string
		value Value
	}{
		{"__builtins__", builtins},
		{"__name__", PyUnicode_FromString("__main__")},
		{"_weakref", mustOK(t, ts, PyInit__weakref(ts))},
		{"gc", mustOK(t, ts, PyInit_gc(ts))},
		{"sys", sys},
		{"out", out.value()},
	} {
		if PyDict_SetItemString(ts, globals.value(), g.name, g.value) < 0 {
			t.Fatalf("globals[%q]: %s", g.name, formatExceptionForPanic(ts))
		}
	}
	mustOK(t, ts, PyRun_StringFlags(ts, []byte(src), Py_file_input, globals.value(), globals.value(), nil))
	lines := make([]string, len(out.ObItem))
	for i, item := range out.ObItem {
		lines[i] = asStr(mustOK(t, ts, PyObject_Str(ts, item))).goString()
	}
	return weakrefTestAddr.ReplaceAllString(strings.Join(lines, "\n"), "0xADDR")
}

// weakrefTestCPython runs src with CPython 3.15 as runWeakrefTest runs it
// with orochi.
func weakrefTestCPython(t *testing.T, src string) string {
	t.Helper()
	return weakrefTestReference(t, src, runCPython)
}

// weakrefTestReference runs src as weakrefTestCPython does, with the
// CPython that run starts.
func weakrefTestReference(t *testing.T, src string, run func(testing.TB, string) string) string {
	t.Helper()
	got := run(t, "import _weakref, gc, sys\nout = []\n"+src+"\nprint('\\n'.join(map(str, out)))\n")
	return weakrefTestAddr.ReplaceAllString(strings.TrimSuffix(got, "\n"), "0xADDR")
}

// weakrefTestCase is a Python source of a differential test.
type weakrefTestCase struct {
	name string
	src  string
	// difference, when not "", is why orochi's output differs from
	// CPython's: the test then fails when the outputs come to match, so
	// that the difference is removed.
	difference string
}

// checkWeakrefTests runs each case with orochi and with CPython and fails
// when their outputs differ (or match, for a known difference).
func checkWeakrefTests(t *testing.T, cases []weakrefTestCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := weakrefTestCPython(t, c.src)
			got := runWeakrefTest(t, c.src)
			if c.difference != "" {
				if got == want {
					t.Errorf("now the same as CPython; remove the known difference (%s)", c.difference)
				}
				return
			}
			if got != want {
				t.Errorf("out differs\n--- orochi:\n%s\n--- CPython:\n%s", got, want)
			}
		})
	}
}

func TestWeakrefDifferential(t *testing.T) {
	// The case "breaker" waits for Go's collector while it makes objects. When
	// the tests before it left a big heap, that would take more objects than
	// it makes.
	defer debug.SetGCPercent(debug.SetGCPercent(10))
	checkWeakrefTests(t, weakrefTestCases)
}

var weakrefTestCases = []weakrefTestCase{
	// The order of a referent's weak references (basic ref, basic proxy,
	// then the others, newest first), the reuse of the basic ones, and
	// callbacks called in that order once every reference is cleared.
	{name: "callbacks", src: `
class C: pass
log = []
def cb1(r): log.append('cb1 ' + str(r() is None))
def cb2(r): log.append('cb2 ' + str(r() is None))
def cb3(p): log.append('cb3 ' + type(p).__name__)
def same(c, w, callback):
    return w is _weakref.ref(c, callback)
def make():
    c = C()
    r0 = _weakref.ref(c)
    r1 = _weakref.ref(c, cb1)
    r2 = _weakref.ref(c, cb2)
    p0 = _weakref.proxy(c)
    p1 = _weakref.proxy(c, cb3)
    out.append(r0 is _weakref.ref(c))
    out.append(r0 is _weakref.ref(c, None))
    out.append(p0 is _weakref.proxy(c))
    out.append(p0 is _weakref.proxy(c, None))
    out.append(same(c, r1, cb1))
    gc.collect()
    out.append(_weakref.getweakrefcount(c))
    names = {id(r0): 'r0', id(r1): 'r1', id(r2): 'r2', id(p0): 'p0', id(p1): 'p1'}
    out.append(' '.join(names[id(w)] for w in _weakref.getweakrefs(c)))
    out.append(c.__weakref__ is r0)
    out.append((r0() is c, r1() is c, p0.__class__ is C))
    return r0, r1, r2, p0, p1
refs = make()
gc.collect()
out.append(log)
out.append([w() for w in refs[:3]])
out.append([w.__callback__ for w in refs[:3]])
out.append((_weakref.getweakrefcount(1), _weakref.getweakrefs(1)))
class D: pass
out.append((_weakref.getweakrefcount(D()), _weakref.getweakrefs(D()), D().__weakref__))
`},
	// Hashes and comparisons before and after the referent dies, reprs and
	// __callback__.
	{name: "dead", src: `
class C:
    def __init__(self, n): self.n = n
    def __hash__(self): return self.n
    def __eq__(self, other): return isinstance(other, C) and self.n == other.n
def cb(r): pass
def make():
    a, b, c = C(1), C(1), C(2)
    ra, rb, rc = _weakref.ref(a), _weakref.ref(b), _weakref.ref(c)
    rcb = _weakref.ref(a, cb)
    out.append((rcb.__callback__ is cb, ra.__callback__))
    out.append((ra == rb, ra != rb, ra == rc, ra != rc, ra == ra))
    out.append((ra == a, ra.__eq__(a), ra.__lt__(rb)))
    out.append((hash(ra), hash(rc)))
    out.append(repr(ra))
    return ra, rb, rc, rcb
ra, rb, rc, rcb = make()
gc.collect()
out.append((ra(), rb(), rc(), rcb()))
out.append((ra == rb, ra != rb, ra == ra, ra != ra, rcb == ra))
out.append(hash(ra))
try:
    hash(rb)
except TypeError as e:
    out.append('TypeError: ' + str(e))
out.append(rcb.__callback__)
out.append(repr(ra))
out.append({ra: 1}[ra])
`},
	// What proxies forward, what CallableProxyType lacks (__bytes__ and
	// __reversed__), and ReferenceError once the referent is dead.
	{name: "proxy", src: `
class V:
    def __init__(self): self.items = [1, 2, 3]; self.x = 5
    def __len__(self): return len(self.items)
    def __getitem__(self, i): return self.items[i]
    def __setitem__(self, i, v): self.items[i] = v
    def __delitem__(self, i): del self.items[i]
    def __contains__(self, v): return v in self.items
    def __iter__(self): return iter(self.items)
    def __add__(self, o): return 'add ' + str(o)
    def __radd__(self, o): return 'radd ' + str(o)
    def __iadd__(self, o): self.x += o; return self
    def __mul__(self, o): return 'mul ' + str(o)
    def __pow__(self, o, m=None): return 'pow ' + str((o, m))
    def __neg__(self): return 'neg'
    def __invert__(self): return 'invert'
    def __abs__(self): return 'abs'
    def __bool__(self): return False
    def __str__(self): return 'V-str'
    def __bytes__(self): return b'V-bytes'
    def __reversed__(self): return reversed(self.items)
    def __eq__(self, o): return o == 'eq'
    def __lt__(self, o): return 'lt'
    def __index__(self): return 7
    def __int__(self): return 8
    def __float__(self): return 9.5
    def __matmul__(self, o): return 'matmul'
    def __hash__(self): return 1
    def m(self): return 'method'
class F(V):
    def __call__(self, *a, **k): return ('called', a, sorted(k.items()))
class It:
    def __init__(self): self.n = 0
    def __iter__(self): return self
    def __next__(self):
        self.n += 1
        if self.n > 2: raise StopIteration
        return self.n
v = V()
p = _weakref.proxy(v)
out.append((type(p).__name__, p.__class__ is V, isinstance(p, V), callable(p)))
f = F()
pf = _weakref.proxy(f)
out.append((type(pf).__name__, callable(pf), pf(1, k=2), pf.__class__ is F))
for g in (lambda: bytes(pf), lambda: list(reversed(pf)), lambda: pf.__bytes__(), lambda: pf.__reversed__()):
    try:
        out.append(g())
    except TypeError as e:
        out.append('TypeError: ' + str(e))
try:
    p()
except TypeError as e:
    out.append('TypeError: ' + str(e))
out.append((len(p), p[0], 3 in p, 4 in p, list(p), list(reversed(p))))
p[0] = 9
del p[1]
out.append(v.items)
out.append((p + 1, 1 + p, p * 2, p ** 2, pow(p, 2, 5), -p, ~p, abs(p), p @ 1))
out.append((bool(p), str(p), bytes(p), int(p), float(p), [10, 20, 30, 40, 50, 60, 70, 80][p]))
out.append((p == 'eq', p != 'eq', p < 1, p.m(), p.x))
p.y = 3
out.append(v.y)
del p.y
out.append(hasattr(v, 'y'))
try:
    hash(p)
except TypeError as e:
    out.append('TypeError: ' + str(e))
q = p
q += 2
out.append((type(q).__name__, v.x))
try:
    next(p)
except TypeError as e:
    out.append('TypeError: ' + str(e))
it = It()
pi = _weakref.proxy(it)
out.append((type(pi).__name__, next(pi), list(pi)))
out.append(_weakref.proxy(v) is p)
out.append(_weakref.proxy(p.m.__func__)(v))
out.append(repr(p))
def make():
    return _weakref.proxy(V()), _weakref.proxy(It()), _weakref.proxy(F())
dp, dpi, dpf = make()
gc.collect()
for f in (lambda: dp.x, lambda: len(dp), lambda: bool(dp), lambda: str(dp), lambda: dpf(),
          lambda: dp + 1, lambda: 1 + dp, lambda: dp[0], lambda: 1 in dp, lambda: iter(dp),
          lambda: next(dpi), lambda: dp == 1, lambda: bytes(dp), lambda: reversed(dp)):
    try:
        f()
        out.append('no error')
    except ReferenceError as e:
        out.append('ReferenceError: ' + str(e))
try:
    dp.y = 1
except ReferenceError as e:
    out.append('ReferenceError: ' + str(e))
out.append((repr(dp), repr(dpf)))
try:
    class P(type(p)): pass
except TypeError as e:
    out.append('TypeError: ' + str(e))
`},
	// Subclasses of ref: weakref.py's KeyedRef and one with a __dict__ and
	// a __call__.
	{name: "subclass", src: `
class KeyedRef(_weakref.ref):
    __slots__ = "key",
    def __new__(type, ob, callback, key):
        self = _weakref.ref.__new__(type, ob, callback)
        self.key = key
        return self
    def __init__(self, ob, callback, key):
        _weakref.ref.__init__(self, ob, callback)
class R(_weakref.ref):
    def __call__(self):
        o = _weakref.ref.__call__(self)
        return 'R ' + type(o).__name__
class C: pass
log = []
def cb(r): log.append((type(r).__name__, getattr(r, 'key', None), r()))
def same(c, w):
    return type(w)(c) is w
def make():
    c = C()
    k1 = KeyedRef(c, cb, 'one')
    k2 = KeyedRef(c, cb, 'two')
    r = R(c)
    r.extra = 'x'
    b = _weakref.ref(c)
    out.append((k1.key, k2.key, k1() is c, r(), r.extra, k1 is k2, same(c, r), b is _weakref.ref(c)))
    out.append((isinstance(k1, _weakref.ref), type(k1).__name__, k1 == b, hash(k1) == hash(b)))
    try:
        k1.other = 1
    except AttributeError as e:
        out.append('AttributeError: ' + str(e))
    gc.collect()
    out.append(_weakref.getweakrefcount(c))
    names = {id(k1): 'k1', id(k2): 'k2', id(r): 'r', id(b): 'b'}
    out.append(' '.join(names[id(w)] for w in _weakref.getweakrefs(c)))
    return k1, k2, r
refs = make()
gc.collect()
out.append(log)
out.append(refs[2]())
out.append(refs[0].key)
`},
	// importlib._bootstrap's _WeakValueDictionary (of CPython 3.15.3),
	// whose KeyedRef callbacks remove dead entries with
	// _remove_dead_weakref, with ref's __new__ and __init__ called by name
	// and remove set after the class statement (the next case is the
	// verbatim class, with super() and a class body that uses a variable
	// of __init__).
	{name: "importlib", src: `
class _WeakValueDictionary:

    def __init__(self):
        self_weakref = _weakref.ref(self)

        # Inlined to avoid issues with inheriting from _weakref.ref before _weakref is
        # set by _setup(). Since there's only one instance of this class, this is
        # not expensive.
        class KeyedRef(_weakref.ref):

            __slots__ = "key",

            def __new__(type, ob, key):
                self = _weakref.ref.__new__(type, ob, type.remove)
                self.key = key
                return self

            def __init__(self, ob, key):
                _weakref.ref.__init__(self, ob, self.remove)

        def remove(wr):
            nonlocal self_weakref

            self = self_weakref()
            if self is not None:
                if self._iterating:
                    self._pending_removals.append(wr.key)
                else:
                    _weakref._remove_dead_weakref(self.data, wr.key)
        KeyedRef.remove = staticmethod(remove)

        self._KeyedRef = KeyedRef
        self.clear()

    def clear(self):
        self._pending_removals = []
        self._iterating = set()
        self.data = {}

    def _commit_removals(self):
        pop = self._pending_removals.pop
        d = self.data
        while True:
            try:
                key = pop()
            except IndexError:
                return
            _weakref._remove_dead_weakref(d, key)

    def get(self, key, default=None):
        if self._pending_removals:
            self._commit_removals()
        try:
            wr = self.data[key]
        except KeyError:
            return default
        else:
            if (o := wr()) is None:
                return default
            else:
                return o

    def setdefault(self, key, default=None):
        try:
            o = self.data[key]()
        except KeyError:
            o = None
        if o is None:
            if self._pending_removals:
                self._commit_removals()
            self.data[key] = self._KeyedRef(default, key)
            return default
        else:
            return o
class Lock: pass
d = _WeakValueDictionary()
held = []
def fill():
    a, b = Lock(), Lock()
    out.append((d.setdefault('a', a) is a, d.setdefault('b', b) is b, d.setdefault('a', b) is a))
    out.append((d.get('a') is a, sorted(d.data), type(d.data['a']).__name__, d.data['a'].key))
    held.append(b)
def check():
    return sorted(d.data), d.get('a'), d.get('b') is held[0]
fill()
gc.collect()
out.append(check())
d._iterating.add(1)
held.clear()
gc.collect()
out.append((list(d._pending_removals), sorted(d.data)))
d._iterating.clear()
out.append((d.get('b'), sorted(d.data), d._pending_removals))
`},
	{name: "importlib verbatim", src: `
class _WeakValueDictionary:

    def __init__(self):
        self_weakref = _weakref.ref(self)

        # Inlined to avoid issues with inheriting from _weakref.ref before _weakref is
        # set by _setup(). Since there's only one instance of this class, this is
        # not expensive.
        class KeyedRef(_weakref.ref):

            __slots__ = "key",

            def __new__(type, ob, key):
                self = super().__new__(type, ob, type.remove)
                self.key = key
                return self

            def __init__(self, ob, key):
                super().__init__(ob, self.remove)

            @staticmethod
            def remove(wr):
                nonlocal self_weakref

                self = self_weakref()
                if self is not None:
                    if self._iterating:
                        self._pending_removals.append(wr.key)
                    else:
                        _weakref._remove_dead_weakref(self.data, wr.key)

        self._KeyedRef = KeyedRef
        self.clear()

    def clear(self):
        self._pending_removals = []
        self._iterating = set()
        self.data = {}

    def _commit_removals(self):
        pop = self._pending_removals.pop
        d = self.data
        while True:
            try:
                key = pop()
            except IndexError:
                return
            _weakref._remove_dead_weakref(d, key)

    def get(self, key, default=None):
        if self._pending_removals:
            self._commit_removals()
        try:
            wr = self.data[key]
        except KeyError:
            return default
        else:
            if (o := wr()) is None:
                return default
            else:
                return o

    def setdefault(self, key, default=None):
        try:
            o = self.data[key]()
        except KeyError:
            o = None
        if o is None:
            if self._pending_removals:
                self._commit_removals()
            self.data[key] = self._KeyedRef(default, key)
            return default
        else:
            return o
class Lock: pass
d = _WeakValueDictionary()
held = []
def fill():
    a, b = Lock(), Lock()
    out.append((d.setdefault('a', a) is a, d.setdefault('b', b) is b, d.setdefault('a', b) is a))
    out.append((d.get('a') is a, sorted(d.data), type(d.data['a']).__name__, d.data['a'].key))
    held.append(b)
def check():
    return sorted(d.data), d.get('a'), d.get('b') is held[0]
fill()
gc.collect()
out.append(check())
d._iterating.add(1)
held.clear()
gc.collect()
out.append((list(d._pending_removals), sorted(d.data)))
d._iterating.clear()
out.append((d.get('b'), sorted(d.data), d._pending_removals))
`},
	// The types whose objects support weak references, which die with
	// their referents, and those whose objects do not.
	{name: "types", src: `
class C:
    def m(self): pass
def gen(): yield 1
class I(int): pass
class T(tuple): pass
class S(str): pass
class Sl:
    __slots__ = ('a', '__weakref__')
class NoW:
    __slots__ = ()
def make():
    objs = {
        'function': lambda: 0,
        'class': type('K', (), {}),
        'instance': C(),
        'method': C().m,
        'generator': gen(),
        'builtin method': [].append,
        'module': type(gc)('m'),
        'set': set(),
        'frozenset': frozenset([1]),
        'GenericAlias': list[int],
        'Union': int | str,
        'str subclass': S('s'),
        'slots': Sl(),
    }
    refs = {}
    for k, v in objs.items():
        refs[k] = _weakref.ref(v)
        out.append(k + ': ' + type(v).__name__ + ' ' + str(refs[k]() is v) + ' ' + str(_weakref.getweakrefcount(v)))
    return refs
refs = make()
gc.collect()
out.append([key for key, ref in refs.items() if ref() is not None])
for o in (int, len, gc, _weakref.ref, type, object):
    r = _weakref.ref(o)
    out.append((repr(r), r() is o, _weakref.ref(o) is r, _weakref.getweakrefcount(o) > 0))
for o in (NoW(), I(5), T((1,)), 1, 'a', (), [], {}, None, object(), 1.5, b'', range(1), _weakref.ref(C)):
    try:
        _weakref.ref(o)
        out.append('no error')
    except TypeError as e:
        out.append('TypeError: ' + str(e))
    try:
        _weakref.proxy(o)
        out.append('no error')
    except TypeError as e:
        out.append('TypeError: ' + str(e))
`},
	{name: "code", src: `
def f(): pass
try:
    out.append(_weakref.ref(f.__code__)() is f.__code__)
    out.append(type(f.__code__).__weakrefoffset__)
except TypeError as e:
    out.append('TypeError: ' + str(e))
`},
	// The errors of ref, proxy and the functions of _weakref, the
	// attributes of the types and the docstrings.
	{name: "errors", src: `
class C: pass
c = C()
r = _weakref.ref(c)
def show(f):
    try:
        out.append(f())
    except Exception as e:
        out.append(type(e).__name__ + ': ' + str(e))
show(lambda: _weakref.ref())
show(lambda: _weakref.ref(c, None, 1))
show(lambda: _weakref.ref(c, callback=None))
show(lambda: _weakref.ref(c, 1)())
show(lambda: r(1))
show(lambda: r(x=1))
show(lambda: _weakref.proxy())
show(lambda: _weakref.proxy(c, None, 1))
show(lambda: _weakref.proxy(c, callback=None))
show(lambda: _weakref.getweakrefcount())
show(lambda: _weakref.getweakrefs(c, c))
show(lambda: _weakref._remove_dead_weakref({}, 'k'))
show(lambda: _weakref._remove_dead_weakref([], 'k'))
show(lambda: _weakref._remove_dead_weakref({'k': 1}, 'k'))
show(lambda: _weakref._remove_dead_weakref({'k': r}, 'k'))
show(lambda: _weakref._remove_dead_weakref({}))
d = {'k': r, 'j': 1}
_weakref._remove_dead_weakref(d, 'k')
out.append(sorted(d))
def setcb():
    r.__callback__ = None
show(setcb)
show(lambda: _weakref.ref.__new__(C, c))
show(lambda: _weakref.ref.__new__(1, c))
show(lambda: _weakref.ref[int])
show(lambda: repr(_weakref.ref[int]))
show(lambda: _weakref.ref.__class_getitem__.__doc__)
show(lambda: _weakref.ProxyType[int])
show(lambda: (r < r))
show(lambda: _weakref.ref.__init__(r, c, None, 1))
show(lambda: _weakref.ref.__init__(r, c, x=1))
show(lambda: _weakref.ref.__init__(r, c))
show(lambda: type(r).__name__ + ' ' + type(r).__module__ + ' ' + type(r).__qualname__)
show(lambda: (_weakref.ref is _weakref.ReferenceType, _weakref.ProxyType.__name__, _weakref.CallableProxyType.__module__))
show(lambda: [n for n in dir(_weakref) if not n.startswith('__')])
show(lambda: _weakref.__doc__)
for f in (_weakref.getweakrefcount, _weakref.getweakrefs, _weakref.proxy, _weakref._remove_dead_weakref):
    show(lambda: (f.__name__, f.__doc__, f.__text_signature__))
show(lambda: _weakref.ref.__doc__)
show(lambda: _weakref.ref.__callback__.__doc__)
show(lambda: sorted(n for n in vars(_weakref.ref) if n not in ('__doc__',)))
show(lambda: sorted(n for n in vars(_weakref.ProxyType)))
show(lambda: sorted(n for n in vars(_weakref.CallableProxyType)))
show(lambda: (_weakref.ref.__basicsize__, _weakref.ProxyType.__basicsize__, _weakref.ref.__weakrefoffset__, _weakref.ref.__flags__ & (1 << 10)))
`},
	// A callback that raises goes to sys.unraisablehook, and the next
	// callbacks still run.
	{name: "unraisable", src: `
log = []
def hook(u):
    log.append((u.exc_type.__name__, str(u.exc_value), u.err_msg, u.object, u.exc_traceback is not None))
sys.unraisablehook = hook
class C: pass
def bad(r): raise ValueError('boom')
def good(r): log.append('good')
def make():
    c = C()
    return _weakref.ref(c, good), _weakref.ref(c, bad), _weakref.proxy(c, bad)
refs = make()
gc.collect()
out.append(log)
`},
	// A weak reference dropped while its frame runs.
	{name: "temporaries", src: `
class C: pass
def cb(r): pass
def make():
    c = C()
    _weakref.ref(c, cb)
    gc.collect()
    out.append(_weakref.getweakrefcount(c))
make()
`},
	// Without gc.collect(), the callbacks run when the evaluation loop
	// looks at its eval breaker after Go's collector has run on its own.
	{name: "breaker", src: `
class C: pass
log = []
def make():
    c = C()
    return _weakref.ref(c, lambda r: log.append('cb'))
r = make()
n = 0
while not log and n < 1000000:
    n += 1
    junk = [C() for _ in range(10)]
out.append(log)
out.append(r())
`},
}

// weakrefTestError returns the exception being raised as "Type: message",
// clearing it, or "no exception".
func weakrefTestError(t *testing.T, ts *ThreadState) string {
	t.Helper()
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return "no exception"
	}
	return Py_TYPE(exc).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, exc))).goString()
}

// TestWeakrefFromGo uses weak references through the C API from Go, with
// Go callbacks, and drops the referent in Go.
func TestWeakrefFromGo(t *testing.T) {
	ts := newTestThreadState(t)
	var calls []string
	record := &PyMethodDef{MlName: "record", MlFlags: METH_O, MlMeth: func(ts *ThreadState, self, ref Value) Value {
		var obj Value
		got := PyWeakref_GetRef(ts, ref, &obj)
		calls = append(calls, fmt.Sprintf("%s: dead %d, GetRef %d, NULL %v", asStr(self).goString(), PyWeakref_IsDead(ts, ref), got, obj.IsNULL()))
		return Py_None
	}}
	cb1 := PyCFunction_NewEx(record, PyUnicode_FromString("cb1"), NULL)
	cb2 := PyCFunction_NewEx(record, PyUnicode_FromString("cb2"), NULL)
	cls := mustOK(t, ts, PyObject_Call(ts, typeValue(&PyType_Type),
		asTuple(PyTuple_Pack(PyUnicode_FromString("C"), PyTuple_New(0).value(), newDict().value())), nil))

	refs := func() []Value {
		obj := mustOK(t, ts, _PyObject_CallNoArgs(ts, cls))
		r0 := mustOK(t, ts, PyWeakref_NewRef(ts, obj, NULL))
		r1 := mustOK(t, ts, PyWeakref_NewRef(ts, obj, cb1))
		r2 := mustOK(t, ts, PyWeakref_NewRef(ts, obj, cb2))
		p := mustOK(t, ts, PyWeakref_NewProxy(ts, obj, NULL))
		if again := mustOK(t, ts, PyWeakref_NewRef(ts, obj, Py_None)); !Is(again, r0) {
			t.Errorf("PyWeakref_NewRef(obj, None) made a new reference")
		}
		if again := mustOK(t, ts, PyWeakref_NewProxy(ts, obj, NULL)); !Is(again, p) {
			t.Errorf("PyWeakref_NewProxy(obj, NULL) made a new proxy")
		}
		if n := _PyWeakref_GetWeakrefCount(ts, obj); n != 4 {
			t.Errorf("_PyWeakref_GetWeakrefCount = %d, want 4", n)
		}
		for _, r := range []Value{r0, r1, r2, p} {
			var got Value
			if n := PyWeakref_GetRef(ts, r, &got); n != 1 || !Is(got, obj) {
				t.Errorf("PyWeakref_GetRef(%s) = %d", reprOf(t, ts, r), n)
			}
			if !Is(PyWeakref_GetObject(ts, r), obj) {
				t.Errorf("PyWeakref_GetObject(%s) is not the referent", reprOf(t, ts, r))
			}
			if n := PyWeakref_IsDead(ts, r); n != 0 {
				t.Errorf("PyWeakref_IsDead(%s) = %d", reprOf(t, ts, r), n)
			}
		}
		return []Value{r0, r1, r2, p}
	}()

	if n := PyGC_Collect(ts); n != 0 {
		t.Errorf("PyGC_Collect = %d, want 0", n)
	}
	want := []string{"cb2: dead 1, GetRef 0, NULL true", "cb1: dead 1, GetRef 0, NULL true"}
	if fmt.Sprint(calls) != fmt.Sprint(want) {
		t.Errorf("callbacks %q, want %q", calls, want)
	}
	for _, r := range refs {
		var got Value
		if n := PyWeakref_GetRef(ts, r, &got); n != 0 || !got.IsNULL() {
			t.Errorf("PyWeakref_GetRef of a dead reference = %d", n)
		}
		if !Is(PyWeakref_GetObject(ts, r), Py_None) {
			t.Errorf("PyWeakref_GetObject of a dead reference is not None")
		}
		if n := PyWeakref_IsDead(ts, r); n != 1 {
			t.Errorf("PyWeakref_IsDead of a dead reference = %d", n)
		}
	}

	var got Value
	if n := PyWeakref_GetRef(ts, MakeInt(1), &got); n != -1 || !got.IsNULL() {
		t.Errorf("PyWeakref_GetRef(1) = %d", n)
	}
	if e := weakrefTestError(t, ts); e != "TypeError: expected a weakref" {
		t.Errorf("PyWeakref_GetRef(1) raised %q", e)
	}
	if n := PyWeakref_IsDead(ts, MakeInt(1)); n != -1 {
		t.Errorf("PyWeakref_IsDead(1) = %d", n)
	}
	if e := weakrefTestError(t, ts); e != "TypeError: expected a weakref, got int" {
		t.Errorf("PyWeakref_IsDead(1) raised %q", e)
	}
	if r := PyWeakref_NewRef(ts, MakeInt(1), NULL); !r.IsNULL() {
		t.Errorf("PyWeakref_NewRef(1) = %s", reprOf(t, ts, r))
	}
	if e := weakrefTestError(t, ts); e != "TypeError: cannot create weak reference to 'int' object" {
		t.Errorf("PyWeakref_NewRef(1) raised %q", e)
	}
}

// TestWeakrefClearWeakRefs calls PyObject_ClearWeakRefs on a live object,
// as a deallocation does (pystate_threads.go's thread-local sentinels): the
// callbacks run at once, in CPython's order, the weak references are dead
// while the object lives, and Go's later collection of the object calls no
// callback again.
func TestWeakrefClearWeakRefs(t *testing.T) {
	ts := newTestThreadState(t)
	var calls []string
	record := &PyMethodDef{MlName: "record", MlFlags: METH_O, MlMeth: func(ts *ThreadState, self, ref Value) Value {
		calls = append(calls, fmt.Sprintf("%s: dead %d", asStr(self).goString(), PyWeakref_IsDead(ts, ref)))
		return Py_None
	}}
	cb1 := PyCFunction_NewEx(record, PyUnicode_FromString("cb1"), NULL)
	cb2 := PyCFunction_NewEx(record, PyUnicode_FromString("cb2"), NULL)
	cls := mustOK(t, ts, PyObject_Call(ts, typeValue(&PyType_Type),
		asTuple(PyTuple_Pack(PyUnicode_FromString("C"), PyTuple_New(0).value(), newDict().value())), nil))

	referent := func() weak.Pointer[Object] {
		obj := mustOK(t, ts, _PyObject_CallNoArgs(ts, cls))
		r0 := mustOK(t, ts, PyWeakref_NewRef(ts, obj, NULL))
		r1 := mustOK(t, ts, PyWeakref_NewRef(ts, obj, cb1))
		r2 := mustOK(t, ts, PyWeakref_NewRef(ts, obj, cb2))
		PyObject_ClearWeakRefs(ts, obj)
		if PyErr_Occurred(ts) != nil {
			t.Fatalf("PyObject_ClearWeakRefs raised %s", weakrefTestError(t, ts))
		}
		want := []string{"cb2: dead 1", "cb1: dead 1"}
		if fmt.Sprint(calls) != fmt.Sprint(want) {
			t.Errorf("callbacks %q, want %q", calls, want)
		}
		for _, r := range []Value{r0, r1, r2} {
			if n := PyWeakref_IsDead(ts, r); n != 1 {
				t.Errorf("PyWeakref_IsDead(%s) = %d after PyObject_ClearWeakRefs", reprOf(t, ts, r), n)
			}
		}
		if n := _PyWeakref_GetWeakrefCount(ts, obj); n != 0 {
			t.Errorf("_PyWeakref_GetWeakrefCount = %d after PyObject_ClearWeakRefs, want 0", n)
		}
		return weak.Make(obj.O)
	}()

	calls = nil
	if n := PyGC_Collect(ts); n != 0 {
		t.Errorf("PyGC_Collect = %d, want 0", n)
	}
	if referent.Value() != nil {
		t.Fatalf("Go did not collect the object")
	}
	if len(calls) != 0 {
		t.Errorf("the collection of the object called callbacks again: %q", calls)
	}
}

// TestWeakrefPendingCallbacksNotNested queues a second weak-reference
// callback from inside the first one at an eval-breaker check. The queue
// runner must finish the first callback before it runs the second: running
// the nested batch inside the first callback recursed once per pending
// callback and ended in RecursionError.
func TestWeakrefPendingCallbacksNotNested(t *testing.T) {
	g := newGILTest(t)
	var second *weakrefList
	hookDef := &PyMethodDef{MlName: "hook", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
		gcstate := &ts.interp.gc
		gcstate.weakrefMu.Lock()
		gcstate.weakrefPending = append(gcstate.weakrefPending, second)
		gcstate.weakrefMu.Unlock()
		_Py_ScheduleGC(ts)
		return Py_None
	})}
	if PyDict_SetItemString(g.ts, g.globals, "hook", PyCFunction_NewEx(hookDef, NULL, NULL)) < 0 {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	if err := g.run(g.ts, `
import _weakref
log = []
def cb1(w):
    log.append('cb1-start')
    hook()
    n = 0
    while n < 2:
        n += 1
    log.append('cb1-end')
def cb2(w):
    log.append('cb2')
class C: pass
o1, o2 = C(), C()
r1 = _weakref.ref(o1, cb1)
r2 = _weakref.ref(o2, cb2)
`); err != "" {
		t.Fatal(err)
	}
	first := _PyWeakref_CAST(g.get("r1")).wrList
	second = _PyWeakref_CAST(g.get("r2")).wrList
	gcstate := &g.ts.interp.gc
	gcstate.weakrefPending = append(gcstate.weakrefPending, first)
	runPendingWeakrefCallbacks(g.ts)
	if got, want := reprOf(t, g.ts, g.get("log")), "['cb1-start', 'cb1-end', 'cb2']"; got != want {
		t.Errorf("callback order %s, want %s", got, want)
	}
}

// TestWeakrefLayouts checks that every static type whose objects support
// weak references (tp_weaklistoffset != 0) has a weak reference list in
// its layout, where _PyObject_GET_WEAKREFS_LISTPTR_FROM_OFFSET looks for
// it: the struct needs a *weakrefList field, and the type layoutOfWeak.
func TestWeakrefLayouts(t *testing.T) {
	newTestThreadState(t) // readies the static types
	for _, typ := range staticTypes {
		if typ.TpWeaklistoffset == 0 {
			continue
		}
		if typ.layout == nil || typ.layout.weaklistOffset == 0 {
			t.Errorf("%s has tp_weaklistoffset %d but its layout has no weak reference list", typ.TpName, typ.TpWeaklistoffset)
		} else if typ.layout.extended == nil || typ.layout.extended.weaklistOffset != typ.layout.weaklistOffset {
			t.Errorf("%s: the layout of its subclasses' instances has no weak reference list", typ.TpName)
		}
	}
}
