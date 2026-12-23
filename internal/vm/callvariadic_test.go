package vm

import (
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// Calls of functions with *args and **kwargs, and calls with *t and **d. The
// programs run the same calls in CPython and in orochi, each site often enough to
// have its inline cache or its form, then with another callee.

// TestCallShapesSameAsCPython calls functions of every shape of parameters in
// every way, at a site of its own and at a site that all of them share, and
// prints the arguments that each parameter got, or the error.
func TestCallShapesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, callShapesPrelude+`
for call in calls:
    ns = {}
    exec('def shared(f): return ' + call, globals(), ns)
    shared = ns['shared']
    print('==', call)
    for name, f in funcs:
        exec('def own(f): return ' + call, globals(), ns)
        own = ns['own']
        got = {run(own, f) for _ in range(6)}
        got.add(run(shared, f))
        print(name, *got)
    # Back at the first ones, after the site has seen all.
    print('again', *[run(shared, f) for _, f in funcs[:20]])
`)
}

// callShapesPrelude makes funcs, the functions, and calls, the calls.
const callShapesPrelude = `
from collections import UserDict

class SubDict(dict): pass
class SubStr(str): pass
class Mapping:
    def __init__(self, d): self.d = d
    def keys(self): return list(self.d)
    def __getitem__(self, k): return self.d[k]
class BadMapping(Mapping):
    def __getitem__(self, k): raise ValueError('no ' + k)

funcs = []
def make():
    for posonly in ('', 'a', 'a, b', 'a=10', 'a, b=11'):
        for pos in ('', 'c', 'c=12', 'c, d', 'c, d=13', 'c=12, d=13'):
            if '=' in posonly and pos and not pos.startswith('c='):
                continue
            for star in ('', '*args'):
                for kwonly in ('', 'k', 'k=14', 'k=14, m', 'k, m=15'):
                    for kw in ('', '**kw'):
                        params = []
                        if posonly: params += [posonly, '/']
                        if pos: params.append(pos)
                        if star: params.append(star)
                        elif kwonly: params.append('*')
                        if kwonly: params.append(kwonly)
                        if kw: params.append(kw)
                        names = [x for x in 'abcdkm' if any(p.strip().split('=')[0] == x for q in params for p in q.split(','))]
                        body = ', '.join(names + (['args'] if star else []) + (['list(kw.items()), kw.__sizeof__()'] if kw else []))
                        ns = {}
                        src = 'def f(%s): return (%s)' % (', '.join(params), body + ',' if body else '')
                        exec(src, ns)
                        funcs.append((src[4:src.index(': return')], ns['f']))
make()

T0, T1, T2, T5 = (), (1,), (1, 2), (1, 2, 3, 4, 5)
L2 = [1, 2]
D0, DC, DK, DZ, DA = {}, {'c': 21}, {'k': 22}, {'z': 23}, {'a': 24}
DCKZ = {'z': 25, 'c': 26, 'k': 27}
DHOLE = {'x': 0, 'z': 28, 'k': 29}; del DHOLE['x']
DMANY = {'n%d' % i: i for i in range(9)}
DSS = {SubStr('c'): 30, SubStr('z'): 31}
DINT = {1: 2}
DEQ = {''.join(['c', '']): 32, ''.join(['z', 'z']): 33}

calls = [
    'f()', 'f(1)', 'f(1, 2)', 'f(1, 2, 3)', 'f(1, 2, 3, 4, 5)', 'f(1, c=2)', 'f(c=1)', 'f(c=1, d=2)', 'f(d=1, c=2, k=3)',
    'f(1, k=5)', 'f(1, 2, k=5, z=6)', 'f(z=6, y=7)', 'f(1, m=1, k=2, z=3, c=4)', 'f(a=1)', 'f(1, 2, a=1, z=2)',
    'f(*T0)', 'f(*T1)', 'f(*T2)', 'f(*T5)', 'f(*L2)', 'f(0, *T1)', 'f(*T1, *T2)', 'f(*(x for x in T2))',
    'f(**D0)', 'f(**DC)', 'f(**DK)', 'f(**DZ)', 'f(**DA)', 'f(**DCKZ)', 'f(**DHOLE)', 'f(**DMANY)', 'f(**DEQ)',
    'f(*T1, **D0)', 'f(*T1, **DK)', 'f(*T1, **DCKZ)', 'f(*T2, **DC)', 'f(*T5, **DMANY)', 'f(1, **DK)', 'f(1, 2, **DHOLE)',
    'f(*T1, k=1, **DZ)', 'f(*T1, **DZ, k=2)', 'f(**DK, **DZ)', 'f(**DZ, **DZ)', 'f(k=1, **DK)', 'f(**DK, k=1)',
    'f(*T1, **SubDict(DCKZ))', 'f(**UserDict(DK))', 'f(*T1, **Mapping(DCKZ))', 'f(**BadMapping(DK))',
    'f(**DSS)', 'f(*T1, **DSS)', 'f(**DINT)', 'f(*T1, **DINT)', 'f(*5)', 'f(**5)', 'f(*T1, **None)',
]

def run(site, f):
    try:
        return repr(site(f))
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)
`

func TestVariadicObjectsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys, weakref

# Which objects *args and **kwargs are, and who sees a change of them.
def va(*a): return a
def kw(**k): return k
def both(*a, **k): return a, k
def named(x=1, *, y=2): return x, y
def pop(*a, **k):
    k.pop('p', None); k['new'] = a
    return k
T, D = (1, 2), {'p': 1, 'q': 2}
def sites(f):
    return f(*T), f(*T, **{})
for _ in range(5):
    r = sites(va)
print([x is T for x in r], r, va(*()) is (), va() is ())
for _ in range(5):
    a = kw(**D); b = kw(**D)
    c = kw(); d = kw(**{})
    print(a is D, a is b, c is d, a == D, c == {} == d)
    a['more'] = 1
    c['x'] = 2
    print(D, kw(**D), kw(), kw(**{}))
for _ in range(5):
    print(pop(*T, **D), D, pop(1, p=2), pop(1), pop(z=1))

# A dict that changes while the call runs, and one that the caller changes later.
def change(**k):
    D2['later'] = 1; D2.pop('first', None)
    return k
def change2(first=None, **k):
    D2.clear()
    return first, k
def change3(first=None):
    D2.clear()
    return first
for f in change, change2, change3:
    for _ in range(4):
        D2 = {'first': [1]}
        print(f(**D2), D2)

# Forwarding.
def outer(*args, **kwargs):
    before = (args, dict(kwargs))
    r = both(*args, **kwargs)
    r[1]['seen'] = True
    return r, (args, kwargs) == before, args is r[0], kwargs is r[1]
for _ in range(5):
    print(outer(), outer(1), outer(1, b=2), outer(b=2, c=3))

# Variables of the callee that are cells, and closures.
def cells(a, *args, k=1, **kwargs):
    def get(): return a, args, k, kwargs
    args += (9,)
    return get
def closure(n):
    def inner(*args, **kwargs):
        return n, args, kwargs
    return inner
i1, i2 = closure(1), closure(2)
def csite(f): return f(5), f(5, k=6), f(5, 6, z=7), f(*T), f(*T, **D)
for f in cells, i1, i2, i1, cells:
    for _ in range(4):
        r = csite(f)
    print([x() if callable(x) else x for x in r])

# Unbound variables, del, and what locals() shows.
def unbound(*args, **kwargs):
    try: late
    except UnboundLocalError as e: print(e)
    l = sorted(locals())
    late = args
    del args
    return l, sorted(locals()), sorted(sys._getframe().f_locals)
for _ in range(4):
    print(unbound(1), unbound(*T, **D))

# What a site calls is not kept alive.
class Token: pass
def site(f, x): return f(x), f(*(x,)), f(k=x), f(**{'k': x}), f(*(x,), **{'k': x})
def life():
    def g(*args, **kwargs): return len(args), len(kwargs)
    t = Token(); w = weakref.ref(g), weakref.ref(t)
    for _ in range(5): print(site(g, t))
    return w
w = life()
gc.collect()
print([x() is None for x in w])
`)
}

func TestVariadicSiteChangesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import functools, operator
from types import MethodType

def show(fn):
    try: print(fn())
    except Exception as e: print(type(e).__name__, e)

def f(*args, k=1, **kwargs): return 'f', args, k, kwargs
def g(a, b=2, *args): return 'g', a, b, args
def h(a, b=2): return 'h', a, b
def gen(*args, **kwargs):
    yield args
    yield kwargs
async def coro(*args, **kwargs): return args, kwargs
class C:
    def __init__(self, *args, **kwargs): self.v = args, kwargs
    def __repr__(self): return 'C%r' % (self.v,)
    def m(self, *args, **kwargs): return 'm', args, kwargs
    def plain(self, a, b=5): return 'plain', a, b
    @classmethod
    def cm(cls, *args, **kwargs): return cls.__name__, args, kwargs
    @staticmethod
    def sm(*args, **kwargs): return args, kwargs
    def __call__(self, *args, **kwargs): return 'call', args, kwargs
class Slots:
    __slots__ = 'v',
    def __new__(cls, *args, **kwargs):
        self = super().__new__(cls); self.v = args, kwargs
        return self
    def __repr__(self): return 'Slots%r' % (self.v,)
class Meta(type):
    def __call__(cls, *args, **kwargs): return cls.__name__, args, kwargs
class M(metaclass=Meta): pass
class NotInit:
    def __init__(self, *args): return args and args[0]
def drive(x):
    if hasattr(x, 'send'):
        if hasattr(x, 'close') and hasattr(x, '__next__'): return list(x)
        try: x.send(None)
        except StopIteration as e: return e.value
    return x
T, D = (3, 4), {'b': 6}
c = C()
callees = [f, g, h, gen, coro, C, c, c.m, c.plain, C.cm, C.sm, C.m, Slots, M, NotInit, functools.partial(f, 0, q=1), functools.partial(h, 1),
    print, dict, max, operator.itemgetter(1), str, 5, lambda *a: a, lambda **k: k, lambda *a, b=1: (a, b), type(c).__call__,
    MethodType(f, 0), MethodType(h, 0), MethodType(MethodType(f, 1), 2), MethodType(max, 0), MethodType(C, 1), MethodType(gen, 3)]
sites = [lambda f: f(1), lambda f: f(1, 2), lambda f: f(), lambda f: f(1, b=2), lambda f: f(b=2), lambda f: f(*T), lambda f: f(**D),
    lambda f: f(*T, **D), lambda f: f(1, *T), lambda f: f(1, **D), lambda f: f(*T, **{}), lambda f: f(1, **{}), lambda f: f(**{}), lambda f: f(*(), **{}),
    lambda f: f(*[1]), lambda f: f(*[1], **D), lambda f, a=T, d=D: f(*a, **d), lambda f, a=(1,), d={'k': 8, 'z': 9}: f(*a, **d),
    lambda f, a=(), d={'a': 1}: f(*a, **d), lambda f, a=(1,), d={}: f(*a, **d), lambda f, d=D: f(1, **d), lambda f, a=(1,)*9, d={'k': 1}: f(*a, **d)]
for warm in callees:
    for s in sites:
        s2 = type(s)(s.__code__.replace(), globals())
        for _ in range(4):
            try: drive(s2(warm))
            except Exception: pass
        for other in (f, g, h, C, c.m, gen):
            show(lambda: drive(s2(other)))
        show(lambda: drive(s2(warm)))

# The code, the defaults and the keyword defaults of the callee change.
def v(a, b=2, *args, k=3, **kwargs): return a, b, args, k, kwargs
def v2(*args, b='other'): return 'v2', args, b
code = v.__code__
def all_sites():
    show(lambda: v(1)); show(lambda: v(1, 2, 3)); show(lambda: v(1, z=4)); show(lambda: v(1, b=5, z=6)); show(lambda: v(*T)); show(lambda: v(**{'a': 1})); show(lambda: v(*T, **{'z': 7}))
def one(): return v(1)
def two(): return v(1, z=4)
def three(): return v(*(1,), **{'z': 5})
def hot():
    for s in one, two, three: show(s)
def steps():
    for _ in range(4): hot()
    all_sites()
    v.__defaults__ = (20,); hot()
    v.__defaults__ = (10, 20); hot(); all_sites()
    v.__defaults__ = None; hot()
    v.__defaults__ = (2,)
    v.__kwdefaults__ = {'k': 30}; hot()
    v.__kwdefaults__['k'] = 31; hot()
    v.__kwdefaults__['z'] = 32; hot()
    del v.__kwdefaults__['k']; hot(); all_sites()
    v.__kwdefaults__ = None; hot()
    v.__kwdefaults__ = {'k': 3, 1: 2}; hot()
    v.__code__ = v2.__code__; hot(); all_sites()
    v.__kwdefaults__ = {'b': 7}; hot()
    v.__code__ = code; hot()
    v.__kwdefaults__ = {'k': 3}; hot()
steps()
`)
}

func TestVariadicFramesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import asyncio, contextlib, functools, gc, sys, traceback

def deco(f):
    @functools.wraps(f)
    def wrapper(*args, **kwargs):
        return f(*args,
                 **kwargs)
    return wrapper
def deco_self(f):
    def wrapper(self, *args, **kwargs):
        return f(self, *args, **kwargs)
    return wrapper
@deco
@deco
def fail(a, b=0):
    return a / b
@deco
def fact(n): return 1 if n == 0 else n * fact(n - 1)

# Tracebacks: the lines and positions, of the call that raises and of those above.
def tb(fn):
    try: fn()
    except Exception as e:
        print(type(e).__name__, e)
        t = e.__traceback__
        while t:
            co = t.tb_frame.f_code
            print('  ', co.co_name, t.tb_lineno, list(co.co_positions())[t.tb_lasti // 2])
            t = t.tb_next
for _ in range(4):
    tb(lambda: fail(1)); tb(lambda: fail()); tb(lambda: fail(1, 2, 3)); tb(lambda: fail(1, c=2)); tb(lambda: fail(1, a=2)); tb(lambda: fail(1, **{1: 2})); tb(lambda: fail(*5)); tb(lambda: fail(1, **5))
print(fact(30))

# The recursion limit.
depth = 0
def deep(*args, **kwargs):
    global depth
    depth += 1
    deep(1, k=2)
def deep2(*args):
    global depth
    depth += 1
    deep2(1)
class Deep:
    def m(self, *args, **kwargs):
        global depth
        depth += 1
        self.m(1, k=2)
sys.setrecursionlimit(200)
for _ in range(3):
    for f in deep, deep2, Deep().m:
        depth = 0
        try: f(1)
        except RecursionError as e: print(depth, e)
sys.setrecursionlimit(1000)

# super().__init__(*args, **kwargs), decorated methods, partial, context managers.
class A:
    def __init__(self, x, y=2): self.x, self.y = x, y
class B(A):
    def __init__(self, *args, **kwargs): super().__init__(*args, **kwargs)
class C2(B):
    def __init__(self, *args, z=0, **kwargs):
        super().__init__(*args, **kwargs)
        self.z = z
    @deco
    def d(self, a, b=3): return self.x, a, b
    @deco_self
    def s(self, a, b=3): return self.y, a, b
    @classmethod
    @deco
    def c(cls, *a): return cls.__name__, a
    @property
    @deco
    def p(self): return self.z
for _ in range(5):
    o = C2(1, z=4); print(vars(o), o.d(1), o.d(1, b=2), o.s(1), o.s(*(1, 2)), o.c(1), o.p)
    tb(lambda: C2()); tb(lambda: C2(1, 2, 3)); tb(lambda: C2(1, w=3)); tb(lambda: o.d()); tb(lambda: o.s(1, q=1))
@contextlib.contextmanager
def cm(*args, **kwargs):
    yield args, kwargs
for _ in range(4):
    with cm(1, a=2) as v: print(v)

# Generators and coroutines behind a wrapper.
@deco
def gen(n, *rest, k=0):
    for i in range(n): yield i + k, rest
def adeco(f):
    async def wrapper(*args, **kwargs): return await f(*args, **kwargs)
    return wrapper
@adeco
async def co(a, b=1, *rest, k=0): return a, b, rest, k
async def main():
    for _ in range(4):
        print(await co(1), await co(1, 2, 3, k=4), await co(*(1, 2), **{'k': 5}))
        try: await co()
        except TypeError as e: print(e)
asyncio.run(main())
for _ in range(4):
    print(list(gen(2)), list(gen(2, 'r', k=5)), list(gen(*(1,), **{'k': 7})))

# The events of sys.settrace, sys.setprofile and sys.monitoring.
def body():
    fail(1, b=2); fail(1, 2); fail(*(1, 2)); fail(1, **{'b': 2}); B(1); o = B(1, y=3); C2.c(1, 2); max(*(1, 2)); dict(**{'a': 1}); dict(a=1)
for _ in range(3): body()
gc.collect()  # else callbacks of importlib, for the locks of the modules above, can come in body
log = []
def ev(frame, event, arg):
    log.append((frame.f_code.co_name, event, frame.f_lineno, getattr(arg, '__name__', None) if event.startswith('c_') else None))
    return ev
sys.settrace(ev); body(); sys.settrace(None)
print(log); log.clear()
sys.setprofile(ev); body(); sys.setprofile(None)
print(log); log.clear()
mon = sys.monitoring
mon.use_tool_id(3, 'test')
E = mon.events
names = {getattr(E, n): n for n in ('CALL', 'C_RETURN', 'PY_START', 'PY_RETURN', 'INSTRUCTION', 'LINE')}
def reg(event):
    def cb(code, *args):
        # orochi's LOAD_GLOBAL with PUSH_NULL is two instructions with one offset.
        if event == E.INSTRUCTION and log and log[-1] == (names[event], code.co_name, *args): return
        log.append((names[event], code.co_name) + tuple(a if type(a) in (int, tuple) else getattr(a, '__name__', None) or type(a).__name__ for a in args))
    return cb
for e in names: mon.register_callback(3, e, reg(e))
codes = [body.__code__, fail.__code__, B.__init__.__code__]
for events in E.INSTRUCTION, E.CALL, E.CALL | E.PY_START | E.PY_RETURN | E.LINE:
    for c in codes: mon.set_local_events(3, c, events)
    body()
    for c in codes: mon.set_local_events(3, c, 0)
    print(log); log.clear()
    body()
mon.free_tool_id(3)
print(log)
`)
}

// TestStarRecursionLimit recurses through calls with * and ** alone. CPython
// 3.15 looks at the limit in the plain calls between them (CALL_EX_PY has no
// _CHECK_RECURSION_REMAINING), so there is nothing to compare with.
func TestStarRecursionLimit(t *testing.T) {
	out, errOut, status := runOrochi(`
import sys
depth = 0
def deep(*args, **kwargs):
    global depth
    depth += 1
    deep(*args, **kwargs)
class Deep:
    def m(self, *args, **kwargs):
        global depth
        depth += 1
        self.m(*args, **kwargs)
sys.setrecursionlimit(200)
for _ in range(3):
    for f in deep, Deep().m:
        for d in {}, {'k': 1}:
            depth = 0
            try: f(1, **d)
            except RecursionError as e: print(depth, e)
`)
	want := strings.Repeat("199 maximum recursion depth exceeded\n", 12)
	if status != 0 || errOut != "" || out != want {
		t.Errorf("status %d, stderr %q, stdout:\n%s\nwant:\n%s", status, errOut, out, want)
	}
}

// TestVariadicCallForms: the sites that call functions with *args or **kwargs
// have their forms, also with many callees, and keep them.
func TestVariadicCallForms(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
def deco(f):
    def wrapper(*args, **kwargs): return f(*args, **kwargs)
    return wrapper
def star(a, *args, k=1): return a, args, k
fs = [deco(lambda *a, **k: (a, k)) for _ in range(6)]
def positional(): return [f(1, 2) for f in fs * 3 + [star]]
def keywords():
    for f in fs * 3: r = f(1, k=2)
    return r
def method(m): return m(3)
class C:
    def m(self, *args): return args
for _ in range(9):
    positional(); keywords(); method(C().m)
`); err != "" {
		t.Fatal(err)
	}
	for name, kind := range map[string]uint8{"positional": cacheCallPyVariadic, "keywords": cacheCallPyKwVariadic, "method": cacheCallPyVariadic} {
		code := asFunction(g.get(name)).funcCode
		if framestressBuild && (code.coInline == nil || kind == cacheCallPyKwVariadic) {
			continue // it drops the caches at each function that is new, and its sweeps those that hold objects
		}
		found := false
		for pc := range code.code {
			if base := code.code[pc].Op.Base(); (base == bytecode.OpCall || base == bytecode.OpCallKw) && cacheAt(code, pc).kind == kind {
				found = true
			}
		}
		if !found {
			t.Errorf("%s has no call of kind %d", name, kind)
		}
	}
}

// TestStarStarCallFusion: the calls that can leave out the merged dict have
// InstrFlagStarStarCall: those whose only keywords are those of one variable.
func TestStarStarCallFusion(t *testing.T) {
	ts := newInitializedThreadState(t)
	module := marshalTestCompile(t, ts, `
def yes(f, args, kw):
    f(*args, **kw); f(**kw); f(1, **kw); f(1, *args, **kw); return f(*args, **kw)
def no(f, args, kw):
    f(*args); f(*args, k=1, **kw); f(**kw, k=1); f(**kw, **kw); f(**f(1)); f(*args, **{}); {**kw}; {}
`, "<starstar>")
	got := map[string]int{}
	walkTestCodeObjects(module, func(co *PyCodeObject) {
		codeReady(nil, co)
		for _, in := range co.code {
			if in.Op == bytecode.OpBuildMap && in.Flags&bytecode.InstrFlagStarStarCall != 0 {
				got[co.coQualname.goString()]++
			}
		}
	})
	if got["yes"] != 5 || got["no"] != 0 {
		t.Errorf("fused calls: %v, want 5 in yes", got)
	}
}
