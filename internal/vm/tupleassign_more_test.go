package vm

import "testing"

// More differential tests of the tuple-assignment transformation: the
// scopes it must leave alone, the line numbers of multi-line shapes (co_lines)
// and a generated family of shapes with their evaluation and store order.

// TestTupleAssignScopesSameAsCPython covers generators, coroutines, cells, globals,
// class bodies, walrus operands, repeated targets, one-element forms and what
// a frame shows in the middle of an assignment.
func TestTupleAssignScopesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, gc
def gen(x):
    a, b = (yield 1), (yield 2)
    print('got', a, b)
    a, b = b, a
    c, d, e = a, (yield 3), b
    print(c, d, e)
    return a
g = gen(0)
print(next(g)); print(g.send('A')); print(g.send('B')); 
try: print(g.send('C'))
except StopIteration as e: print('stop', e.value)

async def co(x):
    a, b = await x, await x
    return a, b
class Aw:
    def __await__(self):
        v = yield 1
        return v
c = co(Aw())
print(c.send(None)); print(c.send(10))
try: c.send(20)
except StopIteration as e: print(e.value)

def clo():
    a = 1
    b = 2
    def inner():
        nonlocal a, b
        a, b = b, a
        return a, b
    r = inner()
    a, b = b + 10, a + 10
    return r, a, b, inner()
print(clo())

G1 = 1; G2 = 2
def glob():
    global G1, G2
    G1, G2 = G2, G1
    return G1, G2
print(glob(), G1, G2)
G1, G2 = G2, G1
print(G1, G2)

class K:
    a, b = 1, 2
    a, b = b, a
    print(a, b)
    c, d = [a, b]
    e, f = (a, 'x')
print(K.a, K.b, K.e, K.f)

def walrus():
    a, b = (c := 1), c
    d, e = (f := 5) + 1, f
    return a, b, c, d, e, f
print(walrus())

def dup():
    a, a = 1, 2
    b, b, b = 1, 2, 3
    return a, b
print(dup())

def one():
    a, = 5,
    [b] = [6],
    (c,) = 7,
    [d] = 8,
    return a, b, c, d
print(one())

def deleted():
    a = 1
    del a
    try:
        a, b = a, 2
    except UnboundLocalError as e: print('UL', e)
    try:
        print(b)
    except UnboundLocalError as e: print('UL', e)
    a, b = 1, 2
    del a
    a, b = 3, a if False else 9
    return a, b
print(deleted())

def locals_view():
    a = 'old-a'; b = 'old-b'
    def peek():
        fr = sys._getframe(1)
        return sorted(fr.f_locals)
    a, b = peek(), b
    return a, b
print(locals_view())

def locals_view2():
    a = 'old-a'; b = 'old-b'
    def peek():
        fr = sys._getframe(1)
        return fr.f_locals['a'], fr.f_locals['b']
    b, a = 1, peek()
    return a, b
print(locals_view2())

def exc_mid():
    a = 'A'; b = 'B'
    class Bad:
        def __bool__(self): raise ValueError('bad')
    try:
        a, b = b, (1 if Bad() else 2)
    except ValueError:
        pass
    return a, b
print(exc_mid())

def loops():
    a, b = 0, 1
    for _ in range(10):
        a, b = b, a + b
    return a, b
print(loops())

def three():
    a, b, c = 1, 2, 3
    for _ in range(5):
        a, b, c = b, c, a + b + c
    return a, b, c
print(three())

def mixed(o, d):
    a, o.x, d['k'] = 1, 2, 3
    d['k'], o.x, a = a, d['k'], o.x
    return a, o.x, d['k']
class O: pass
print(mixed(O(), {}))

def with_ctx():
    class CM:
        def __enter__(s): return s
        def __exit__(s, *a): return False
    a, b = 1, 2
    with CM() as c:
        a, b = b, a
    try:
        a, b = b, a
        raise ValueError
    except ValueError:
        a, b = b, a
    finally:
        a, b = b, a
    return a, b
print(with_ctx())
`)
}

// TestTupleAssignLinesSameAsCPython compares the line table of multi-line
// assignments: the NOPs that replace BUILD_TUPLE and UNPACK_SEQUENCE keep the
// lines flowgraph.c keeps.
func TestTupleAssignLinesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
src = '''
def f1(x):
    a, b = 1, x
    a, b = b, a
    return a

def f2(x):
    a, b = (
        1,
        x)
    return a

def f3(x):
    a, b = (1,
        x
    )
    return a

def f4(x):
    a, \\
      b = 1, x
    return a

def f5(x):
    a, b = 1, \\
        x
    return a

def f6(x):
    (a,
     b) = x, 1
    return a

def f7(x, y):
    a, b, c = (
        x,
        y,
        1
    )
    return a

def f8(x, y):
    x.a, y[0] = (
        1,
        2)
    return a

def f9(x, y):
    a, b = (x
        ), (
        y)
    return a
'''
ns = {}
exec(compile(src, 'm.py', 'exec'), ns)
for n in sorted(k for k in ns if k.startswith('f')):
    co = ns[n].__code__
    ls = [l for _, _, l in co.co_lines() if l is not None]
    dedup = [l for i, l in enumerate(ls) if i == 0 or ls[i-1] != l]
    print(n, dedup)
    print('  ', sorted(set(ls)))
`)
}

// TestTupleAssignGeneratedShapesSameAsCPython compares, for generated assignments
// of one to three targets (names, attributes, subscripts, in lists and
// parentheses) and values (constants, names, calls, operators) on one or
// several lines, the line table, the order of every evaluation and store, the
// results and the lines of the tracebacks.
func TestTupleAssignGeneratedShapesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
class LCG:
    def __init__(self, seed): self.s = seed
    def rnd(self):
        self.s = (self.s * 6364136223846793005 + 1442695040888963407) & 0xFFFFFFFFFFFFFFFF
        return (self.s >> 33) / float(1 << 31)
    def choice(self, seq): return seq[int(self.rnd() * len(seq))]
    def sample(self, seq, n):
        seq = list(seq); out = []
        for _ in range(n): out.append(seq.pop(int(self.rnd() * len(seq))))
        return out
tgts = ['a', 'b', 'c', 'o.x', 'd[0]', 'o.y', '(a)', 'e']
vals = ['1', 'x', 'y', 'f(x)', 'x.z', 'None', '"s"', 'b', 'a', 'g(1, 2)', 'x + 1', '(x)']
def gen(seed, count):
    R = LCG(seed)
    out = []
    for k in range(1, count + 1):
        n = R.choice([1, 2, 2, 3, 3])
        ts = R.sample(tgts, n)
        vs = [R.choice(vals) for _ in range(n)]
        paren_t = R.rnd() < 0.3
        paren_v = R.rnd() < 0.5
        lst_t = R.rnd() < 0.15
        nl = R.rnd() < 0.6
        tstr = ts[0] + ',' if n == 1 else ', '.join(ts)
        if lst_t: tstr = '[' + tstr + ']'
        elif paren_t: tstr = '(' + tstr + ')'
        if paren_v or n == 1:
            sep = ',\n        ' if nl else ', '
            vstr = '(' + ('\n        ' if nl and R.rnd() < .5 else '') + sep.join(vs) + (',' if n == 1 else '') + ('\n    ' if nl and R.rnd() < .5 else '') + ')'
        else:
            vstr = ', '.join(vs)
        if R.rnd() < 0.2 and not (paren_t or lst_t) and n > 1:
            tstr = tstr.replace(', ', ', \\\n      ', 1)
        if R.rnd() < 0.2 and not paren_v and n > 1:
            vstr = vstr.replace(', ', ', \\\n        ', 1)
        out.append("def f%d(x, y, o, d, a=1, b=2, e=3):\n    %s = %s\n    return 1\n" % (k, tstr, vstr))
    return '\n'.join(out)

log = []
def f(v):
    log.append(('f', repr(v)[:20]))
    return v
def g(*a):
    log.append(('g', a))
    return 7
class X:
    def __init__(s, fail=None): s.fail = fail
    @property
    def z(s):
        log.append('x.z')
        if s.fail == 'z': raise KeyError('z')
        return 5
    def __add__(s, o):
        log.append('x+')
        if s.fail == 'add': raise OverflowError('add')
        return 9
    def __repr__(s): return 'X'
class O:
    def __init__(s, fail=None): object.__setattr__(s, 'fail', fail)
    def __setattr__(s, n, v):
        log.append(('set', n, v))
        if n == s.fail: raise RuntimeError('set ' + n)
        object.__setattr__(s, n, v)
class D:
    def __init__(s, fail=False): s.fail = fail
    def __setitem__(s, k, v):
        log.append(('setitem', k, v))
        if s.fail: raise RuntimeError('setitem')

for seed in (1, 2, 3):
    src = gen(seed, 120)
    ns = {'f': f, 'g': g}
    exec(compile(src, 'gen%d.py' % seed, 'exec'), ns)
    names = sorted((k for k in ns if k.startswith('f') and k != 'f'), key=lambda s: int(s[1:]))
    for n in names:
        co = ns[n].__code__
        ls = [l for _, _, l in co.co_lines() if l is not None]
        print(seed, n, [l for i, l in enumerate(ls) if i == 0 or ls[i - 1] != l])
        for variant in range(4):
            del log[:]
            x = X(['z', 'add', None, None][variant])
            o = O([None, None, 'x', 'y'][variant])
            d = D(variant == 3)
            try:
                res = ('ok', ns[n](x, 3, o, d))
            except BaseException as e:
                tb = e.__traceback__
                lines = []
                while tb:
                    lines.append(tb.tb_lineno)
                    tb = tb.tb_next
                res = ('exc', type(e).__name__, str(e), lines[1:])
            print(seed, n, variant, res, log)
`)
}
