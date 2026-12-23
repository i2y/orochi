//go:build darwin || linux

package vm

import "testing"

// TestObjectOps compares the operations on objects with CPython 3.15: their
// results, the errors with the line of each traceback entry, and what their
// special methods see of the frames, warm (a loop has run each function before)
// and under a trace function.
func TestObjectOps(t *testing.T) {
	checkSameAsCPython(t, `
import sys, re

class Seq:
    def __getitem__(self, i):
        if i == 3: raise IndexError(i)
        if i == 'x': raise KeyError(i)
        return i
    def __setitem__(self, i, v):
        if v is None: raise ValueError('none')
        self.last = i, v
    def __delitem__(self, i): raise RuntimeError(sys._getframe(1).f_lineno - sys._getframe(1).f_code.co_firstlineno)
    def __contains__(self, x):
        if x == 9: raise OSError('nine')
        return x
    def __bool__(self): raise ZeroDivisionError('bool')
    def __format__(self, s):
        if s == 'bad': raise ValueError(s)
        return '<' + s + '>'
    def __repr__(self): return 'Seq'

class Num:
    def __init__(self, r=NotImplemented): self.r = r
    def __add__(self, o): return self.r
    def __radd__(self, o): return 'radd'
    def __iadd__(self, o): return 'iadd', o
    def __eq__(self, o): return self.r
    def __lt__(self, o): raise LookupError('lt')
    def __hash__(self): return 1
    def __repr__(self): return 'Num'

class It:
    def __init__(self, n, exc=None): self.n, self.exc = n, exc
    def __iter__(self): return self
    def __next__(self):
        self.n -= 1
        if self.n < 0:
            raise self.exc or StopIteration
        return self.n

def getitem(a, b): return a[b]
def getslice(a, b, c): return a[b:c]
def setitem(a, b, c):
    a[b] = c
    return a
def delitem(a, b):
    del a[b]
    return a
def isin(a, b): return a in b
def notin(a, b): return a not in b
def not_(a): return not a
def cond(a): return 1 if a else 2
def add(a, b): return a + b
def mul(a, b): return a * b
def mod(a, b): return a % b
def iadd(a, b):
    a += b
    return a
def imul(a, b):
    a *= b
    return a
def eq(a, b): return a == b
def ne(a, b): return a != b
def lt(a, b):
    if a < b:
        return 'less'
    return 'not less'
def ge(a, b): return a >= b
def loop(it):
    out = []
    for x in it:
        out.append(x)
    else:
        out.append('end')
    return out
def loop2(it):
    n = 0
    for x in it:
        for y in b'ab':
            n += y
    return n
def listcomp(it): return [x for x in it if x is not None]
def setcomp(it): return sorted({x for x in it})
def dictcomp(it): return {x: 1 for x in it}
def fmt(a): return f'{a}'
def fmt2(a, b): return f'{a!r:>5}|{b:{a}}|{b}'
def build(a, b): return [a, b], (a, b), {a: b}, len({a, b})

def show(r):
    if type(r).__name__ in ('memoryview',): return bytes(r)
    return r

calls = []
def c(f, *mk): calls.append((f, mk))
B, BA = b'hello world, hello', lambda: bytearray(b'hello world, hello')
for s in B, BA, 'hello world, hello', lambda: [1, 2, 3, 4], (1, 2, 3, 4), lambda: memoryview(B), Seq, range(9), {1: 2, 'x': 3}, 5, None:
    for i in 0, -1, 3, 'x', 100, -100, 2.5, True, 2**70, None, slice(1, 3), slice(None, None, -2):
        c(getitem, s, i)
    for i, j in (0, 5), (None, None), (1, None), (None, -1), (3, 1), (-100, 100), ('x', 1), (2**70, None), (0, 1):
        c(getslice, s, i, j)
    for x in 1, 104, 256, -1, b'ell', 'ell', b'', None, 9, 2.0:
        c(isin, x, s); c(notin, x, s)
    for x in 2, 0, -3, 'x', 1.5, 2**70 if s is None else 1, True:
        c(mul, s, x); c(imul, s, x); c(mul, x, s)
    for x in B, BA, 'abc', lambda: [1], (1,), Num, 3, None:
        c(add, s, x); c(add, x, s); c(iadd, s, x)
        c(eq, s, x); c(ne, s, x); c(lt, s, x); c(ge, s, x)
    c(not_, s); c(cond, s); c(loop, s); c(fmt, s); c(fmt2, s, 'v')
for s in BA, lambda: [1, 2, 3, 4], lambda: {1: 2}, Seq, 'abc', B, (1, 2), None:
    for i in 0, -1, 1, 100, 'x', slice(0, 2), 2**70:
        for v in 1, 256, None, b'zz', 'q':
            c(setitem, s, i, v)
        c(delitem, s, i)
for x in lambda: Num(), lambda: Num('r'), lambda: Num([]):
    for y in 1, 'a', lambda: Num('q'):
        for f in add, iadd, eq, ne, lt, ge, isin: c(f, x, y); c(f, y, x)
for it in (lambda: It(4), lambda: It(2, ValueError('v')), lambda: It(2, StopIteration(5)), lambda: map(str, range(3)),
           lambda: filter(None, [0, 1, 2]), lambda: map(lambda x: 1 // x, [1, 0]), lambda: iter(BA()), lambda: iter(B), lambda: zip(B, 'abc'),
           lambda: (x for x in 'ab'), lambda: enumerate(b'ab'), lambda: iter(int, 0), lambda: reversed([1, 2]), lambda: memoryview(b'abc'), lambda: {1: 2}.items(),
           lambda: It(1, KeyError(1)), lambda: iter([None, 1]), lambda: iter({3, 4})):
    c(loop, it); c(loop2, it); c(listcomp, it); c(setcomp, it); c(dictcomp, it)
for v in 'a', 1, 2**80, 1.5, None, Seq, True, b'x':
    for w in 1, 'z', 2.5, Seq:
        c(fmt2, v, w)
    c(fmt, v); c(build, v, 1); c(build, 1, v)
c(build, lambda: [], 1); c(build, 1, lambda: [])
c(fmt2, 'bad', Seq); c(mod, b'%d %s', lambda: (1, b'x')); c(mod, b'%d', 'x'); c(mod, BA, 1); c(mod, '%s', 1)

def mask(s): return re.sub('0x[0-9a-f]+', '0x', s)
def run(f, mk):
    args = [m() if callable(m) else m for m in mk]
    try:
        r = f(*args)
        return mask(repr(show(r))) + ' ' + type(r).__name__
    except BaseException as e:
        lines, tb = [], e.__traceback__
        while tb:
            lines.append((tb.tb_frame.f_code.co_name, tb.tb_lineno))
            tb = tb.tb_next
        return mask(f'{type(e).__name__}: {e} {lines[1:]} {type(e.__context__).__name__}')

for _ in range(40):
    for f, args in ((getitem, (b'ab', 1)), (getslice, ('abc', 1, 2)), (loop, (lambda: map(str, 'ab'),)), (loop2, (lambda: map(str, 'ab'),)),
                    (add, (b'a', b'b')), (eq, (b'a', b'b')), (isin, ('a', 'b')), (fmt, (1,)), (listcomp, (lambda: map(str, 'ab'),))):
        run(f, args)
plain = [run(f, a) for f, a in calls]
events = 0
def tracer(frame, event, arg):
    global events
    events += 1
    return tracer
sys.settrace(tracer)
traced = [run(f, a) for f, a in calls]
sys.settrace(None)
print(len(calls), plain == traced, events > len(calls))
for (f, a), r, q in zip(calls, plain, traced):
    if r != q: print('TRACED', f.__name__, q, 'not', r)
for (f, a), r in zip(calls, plain): print(f.__name__, r)

# A special method that sets a trace function or the events of a tool.
class Trap:
    def __init__(self, what): self.what = what
    def __contains__(self, x): self.what(); return True
    def __eq__(self, x): self.what(); return True
    def __add__(self, x): self.what(); return 1
    def __iter__(self): return self
    def __next__(self): self.what(); return next(self.it)
seen = []
def tr(frame, event, arg):
    if frame.f_code.co_name == 'body': seen.append((event, frame.f_lineno - frame.f_code.co_firstlineno))
    return tr
def on():
    sys.settrace(tr); sys._getframe(2).f_trace = tr
def body(t):
    a = 1 in t
    b = t == 1
    c = t + 1
    for x in t:
        a = x
    return a, b, c
for k in range(30):
    t = Trap(on if k == 29 else lambda: None); t.it = iter([1, 2])
    r = body(t)
sys.settrace(None)
print(r, seen)
`)
}

// TestLenOfProxySite takes len() of a weakref.proxy, whose referent's __len__
// runs the code of the same call again: with other functions than len, with
// objects without a length, with an error, and with a trace function or the
// events of a tool set in it.
func TestLenOfProxySite(t *testing.T) {
	checkSameAsCPython(t, `
import sys, weakref

class C:
    def __init__(self, n, *todo): self.n, self.todo = n, list(todo)
    def __len__(self):
        if self.todo: self.todo.pop()()
        if isinstance(self.n, BaseException): raise self.n
        return self.n

def g(x, len=len, tag='t'):
    a = tag
    n = len(x)
    b = tag
    return a, n, b

def direct(x):
    n = len(x)
    return n, 'end'

def show(f, *args):
    try: r = f(*args)
    except Exception as e:
        tb = e.__traceback__; lines = []
        while tb: lines.append((tb.tb_frame.f_code.co_name, tb.tb_lineno)); tb = tb.tb_next
        r = type(e).__name__, str(e), lines[1:]
    print(r)

events = []
def tracer(frame, event, arg):
    if frame.f_code in (g.__code__, direct.__code__): events.append((event, frame.f_lineno))
    return tracer
def tools(on):
    m = sys.monitoring
    if on:
        m.use_tool_id(3, 'x'); m.register_callback(3, m.events.CALL, lambda *a: events.append(a[0].co_name)); m.set_events(3, m.events.CALL)
    else:
        m.set_events(3, 0); m.free_tool_id(3)

def run(f):
    for again in (
        lambda: show(f, [1, 2]),
        lambda: show(f, 5),
        lambda: show(f, C(-1)),
        lambda: show(f, C(ValueError('no'))),
        lambda: show(g, [1], lambda v: 'other'),
        lambda: show(g, 'ab', int),
        lambda: [show(g, C(4), lambda v: v.n) for _ in range(40)],
        lambda: [show(f, x) for x in ([], '', (), {}, b'', set(), bytearray(3), range(7), memoryview(b'abcd'))],
        lambda: show(f, weakref.proxy(keep)),
        lambda: sys.settrace(tracer),
        lambda: tools(True),
    ):
        for n in 3, ValueError('outer'), -5:
            for warm in 0, 1, 60:
                for _ in range(warm): f([1])
                c = C(n, again); show(f, weakref.proxy(c))
                sys.settrace(None)
                if sys.monitoring.get_tool(3): tools(False)
                c = C(n, again, again); show(f, weakref.proxy(c)); show(f, c)
                print(len(events)); events.clear()

keep = C(9)
run(g); run(direct)
sys.settrace(tracer); run(g); run(direct); sys.settrace(None)
`)
}
