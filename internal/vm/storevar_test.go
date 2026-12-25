package vm

import (
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// The tests of the operations that write their result to a variable by
// themselves (bytecode.StoresVariable). In CPython the STORE_FAST after them is
// an instruction of its own, and what a program can see of that has to stay.

// TestStoreVariableLine checks that the variable has the line of the operation: a value on another line has a LINE event of its own, and so has its store.
func TestStoreVariableLine(t *testing.T) {
	checkSameAsCPython(t, `
import sys
class N:
    def __init__(self, v): self.v = v
    def __add__(self, o): return N(self.v + 1)
    def __repr__(self): return 'N%s' % self.v
def g(*a, **k): return N(1)
def ops(a, b, args, kw):
    x = \
        a + b
    y = \
        g(x)
    z = \
        g(x, k=1)
    w = \
        g(*args, **kw)
    v = \
        -b.v
    u = \
        a is b
    t = \
        args[0]
    s = \
        a.v
    r = \
        5
    q = \
        None
    p = \
        [a, b]
    (o
     ) = g(a)
    x += \
        b
    return x, y, z, w, v, u, t, s, r, q, p, o
def loops(xs):
    n = 0
    for x \
        in \
        xs:
        n += x
    for x in \
        range(3):
        n += x
    for (y
         ) in tuple(xs):
        n += y
    return n
def trace(f, *args):
    out = []
    def tr(frame, event, arg):
        if frame.f_code is not f.__code__: return None
        out.append((event, frame.f_lineno - f.__code__.co_firstlineno, sorted(frame.f_locals)))
        return tr
    sys.settrace(tr)
    try: r = f(*args)
    finally: sys.settrace(None)
    print(f.__name__, r)
    for e in out: print(e)
trace(ops, N(1), N(2), (3, 4), {'z': 1})
trace(loops, [1, 2])
`)
}

// TestStoreVariablePaths checks that nothing else leads to the store, and nothing else reads the result.
func TestStoreVariablePaths(t *testing.T) {
	checkSameAsCPython(t, `
def f(a, b, c, g):
    x = a if c else b
    y = a + 1 if c else b + 2
    z = c and g(a)
    w = c or g(b)
    v = a < b < c
    u = not (a < b)
    t = s = g(a)
    r = (q := g(b)) + 1
    p = o = a + b
    n = m = l = [a, b]
    k = g(a) if g(c) else g(b) if g(a) else g(c)
    j = (i := a * b, i + 1)
    h = g(a) == g(b) == g(c)
    return x, y, z, w, v, u, t, s, r, q, p, o, n is m is l, k, j, i, h
for args in (1, 2, 3), (3, 2, 1), (0, 0, 0), (5, 0, 7), (0, 1, 0), (-1, -1, 5):
    for i in range(3): print(f(*args, lambda x: x), f(*args, lambda x: x + 1))
def swap(a, b, g):
    a, b = g(b), g(a)
    b, a = a + b, a - b
    x, (y, z) = g(a), (g(b), a)
    x, y, z = z, x, y
    return a, b, x, y, z
print(swap(3, 4, abs), swap(-3, 4, abs))
def loops(xs, g):
    out = []
    for x in xs:
        if g(x): continue
        y = x if x % 2 else g(x)
        for z in range(x):
            y = y + z if z != 2 else y
            if z == 3: break
        else:
            y = g(y)
        out.append((x, y, z))
    return out, x, y, z
print(loops([1, 2, 3, 4, 5], lambda x: x == 4))
def cells(xs, g):
    x = g(1)
    a = [lambda: x for x in xs]
    b = [f() for f in a]
    y = g(x)
    c = [y for y in xs if y != g(1)]
    d = {x: [x + y for y in xs] for x in xs}
    x = g(x) + y
    def h():
        nonlocal y
        y = g(y)
        return y
    y = h() + h()
    return x, y, b, c, d
print(cells([1, 2, 3], lambda x: x + 10))
def borrowed(xs, g):
    # y is a cell here, and a plain variable in the comprehensions
    y = 1
    h = lambda: y
    a = [y for b in xs for y in [g(b)]]
    b = [y + z for y in xs for z in [y * 2] for y in [z - g(y)]]
    try: [y for b in xs for y in [g(b) / (b - 2)]]
    except ZeroDivisionError: a.append(h())
    y += 1
    return a, b, y, h()
print(borrowed([1, 2, 3], lambda x: x + 10))
class C:
    a = len('abc')
    b = a + 1
    for c in range(3): d = c + b
print(C.a, C.b, C.c, C.d)
e = len('ab'); f = e + 1
for g in [1, 2]: h = g + f
print(e, f, g, h)
`)
}

// TestStoreVariableKept checks that a variable keeps its value when the operation raises, for a handler, a finally, f_locals and a variable that is not bound.
func TestStoreVariableKept(t *testing.T) {
	checkSameAsCPython(t, `
import sys, operator
class Bad(Exception): pass
class B:
    def bad(self, *a, **k): raise Bad
    __add__ = __sub__ = __mul__ = __truediv__ = __floordiv__ = __mod__ = __pow__ = __lshift__ = __rshift__ = __and__ = __or__ = __xor__ = __matmul__ = bad
    __iadd__ = __isub__ = __imul__ = __itruediv__ = __ifloordiv__ = __imod__ = __ipow__ = __ilshift__ = __irshift__ = __iand__ = __ior__ = __ixor__ = __imatmul__ = bad
    __neg__ = __pos__ = __invert__ = __lt__ = __le__ = __eq__ = __ne__ = __gt__ = __ge__ = __getitem__ = __contains__ = __call__ = __bool__ = bad
    __hash__ = None
    def __getattr__(self, name): raise Bad
class I:
    def __init__(self, n): self.n = n
    def __iter__(self): return self
    def __next__(self):
        if self.n == 0: raise Bad
        self.n -= 1
        return self.n
class P:
    def __init__(self): raise Bad
def gen(n):
    for i in range(n): yield i
    raise Bad
def cfail(): return int('x')
exprs = ['b %s 1' % o for o in ('+', '-', '*', '/', '//', '%', '**', '<<', '>>', '&', '|', '^', '@', '<', '<=', '==', '!=', '>', '>=')]
exprs += ['-b', '+b', '~b', 'not b', '1 in b', '1 not in b', 'b[0]', 'b[1:2]', 'b.attr', 'b(1)', 'b(k=1)', 'b(*(1,))', 'b(**{"k": 1})', 'P()',
          'int("x")', 'int(b)', 'str(b, "x")', 'len(b)', 'ord("ab")', 'b.bad()', 'b.bad(1, k=2)', '"%d" % "x"', 'f"{b:x}"', '[*b.attr]', '{**b.attr}', '{b: 1}', '{b}',
          'undefined', 'undefined(1)', '1 / zero', '1 % zero', '1 << -1', '[1][5]', '{}["k"]', '(1, 2)[7]', '"abc"[9]', '1 < "a"', 'max()', 'ValueError(*b.attr)', 'next(iter(()))',
          'sum(b.attr)', 'super().x', '[x for x in b.attr]', 'b.attr if 1 else 2', 'dict(1)', 'type(1, 2)', 'operator.add(b, 1)', 'getattr(b, "z")', 'chr(-1)']
stmts = [('x = ' + e, e) for e in exprs] + [('x %s 1' % o, o) for o in ('+=', '-=', '*=', '/=', '//=', '%=', '**=', '<<=', '>>=', '&=', '|=', '^=', '@=')]
stmts += [('for x in %s: pass' % e, 'for ' + e) for e in ('I(0)', 'I(2)', 'gen(0)', 'gen(2)', 'map(int, "1x")', 'zip([1], I(0))', 'enumerate(I(1))', 'b')]
src = '''
def handler(b, zero, x):
    try:
        S
    except Exception as e: return x, type(e).__name__
def final(b, zero, x, out):
    try:
        S
    finally: out.append(x)
def outer(b, zero, x):
    S
def deleted(b, zero, x):
    del x
    try:
        S
    except Exception as e: name = type(e).__name__
    try: return x, name
    except UnboundLocalError as e: return str(e), name
def unbound(b, zero):
    try:
        S
    except Exception as e: name = type(e).__name__
    try: return x, name
    except UnboundLocalError as e: return str(e), name
'''
def show(v): return 'B' if isinstance(v, B) else v
for s, name in stmts:
    ns = {'P': P, 'I': I, 'gen': gen, 'operator': operator}
    exec(compile(src.replace('S\n', s + '\n'), '<%s>' % name, 'exec'), ns)
    old = B() if s[2:].startswith(tuple('+-*/%<>&|^@')) and s[2] != ' ' and '=' in s[:6] and s[2] != '=' else 'old'
    for i in range(12):
        r = [name]; b = B()
        try: r.append([show(v) for v in ns['handler'](b, 0, old)])
        except BaseException as e: r.append(repr(e))
        out = []
        try: ns['final'](b, 0, old, out)
        except Exception as e: r.append((type(e).__name__, [show(v) for v in out]))
        try: ns['outer'](b, 0, old)
        except Exception as e:
            tb = e.__traceback__
            while tb.tb_frame.f_code.co_name != 'outer': tb = tb.tb_next
            r.append((type(e).__name__, show(tb.tb_frame.f_locals['x']), tb.tb_lineno))
        r.append([show(v) for v in ns['deleted'](b, 0, old)])
        r.append([show(v) for v in ns['unbound'](b, 0)])
        if i in (0, 11): print(r)
`)
}

// TestStoreVariableHandler checks that the store has the handler of the operation. A trace function that raises at the store shows which one it has.
func TestStoreVariableHandler(t *testing.T) {
	checkSameAsCPython(t, `
import sys, dis
class CM:
    def __init__(self, log): self.log = log
    def __enter__(self): return 'cm'
    def __exit__(self, *a): self.log.append(a[0] and a[0].__name__); return False
class Stop(Exception): pass
def one(cm):
    with cm as f:
        return f
def two(cm, x):
    with cm as f, cm as g:
        x = len(f)
    return x
def attempt(g, log):
    x = g()
    try:
        y = g()
        for z in (1, 2):
            try: w = g()
            except Stop: log.append('inner')
    except Stop: log.append('outer')
    finally: v = g()
    return v
def after(g, log):
    y = 1
    try: y = g() + 1
    except Stop: log.append(y)
    y = -y
    return y
def frames(tb):
    while tb: yield tb; tb = tb.tb_next
def at(f, n, *args):
    # raises at the n-th store of f
    code = f.__code__; stores = {i.offset for i in dis.get_instructions(code) if i.opname == 'STORE_FAST'}
    seen = 0; where = []
    def tr(frame, event, arg):
        nonlocal seen
        if frame.f_code is not code: return None
        frame.f_trace_opcodes = True
        if event == 'opcode' and frame.f_lasti in stores:
            seen += 1
            if seen == n:
                where.append((sorted(stores).index(frame.f_lasti), frame.f_lineno - code.co_firstlineno, sorted((k, repr(v)) for k, v in frame.f_locals.items() if k in 'fxyzwv')))
                raise Stop
        return tr
    sys.settrace(tr)
    try: r = f(*args)
    except Stop as e: r = [(t.tb_lasti in stores, t.tb_frame.f_lasti in stores, t.tb_lasti == t.tb_frame.f_lasti) for t in frames(e.__traceback__) if t.tb_frame.f_code is code]
    finally: sys.settrace(None)
    return seen >= n, where, r
for f, make in (one, lambda log: (CM(log),)), (two, lambda log: (CM(log), 0)), (attempt, lambda log: (lambda: 7, log)), (after, lambda log: (lambda: 7, log)):
    n = 1
    while True:
        log = []; more, where, r = at(f, n, *make(log))
        if not more: break
        print(f.__name__, n, where, r, log); n += 1
`)
}

// TestStoreVariableEvents checks that the store has an INSTRUCTION event of its own, before which the variable has its old value.
func TestStoreVariableEvents(t *testing.T) {
	checkSameAsCPython(t, `
import sys, dis
M = sys.monitoring; I = M.events.INSTRUCTION
class A:
    v = 3
    def __add__(self, o): return 8
def g(*a, **k): return 5
def f(a, b, xs, args):
    x = 0
    x = a + 1
    x = g(b)
    x = g(b, k=2)
    x = g(*args)
    x = a.v
    x = xs[0]
    x = -b
    x = b < 3
    x += b
    x = None
    x = [b, x]
    for x in xs:
        y = x * 2
    for x in range(2): pass
    x = y if b else x
    g(x)
    x = len(xs)
    return x
code = f.__code__; stores = sorted(i.offset for i in dis.get_instructions(code) if i.opname == 'STORE_FAST')
def run(cb):
    M.use_tool_id(4, 't'); M.register_callback(4, I, cb); M.set_local_events(4, code, I)
    try: return f(A(), 2, [1, 2], (3,))
    except ZeroDivisionError as e: return 'raised at %s, store %s' % (e.__traceback__.tb_next.tb_lineno - code.co_firstlineno, e.__traceback__.tb_next.tb_lasti in stores)
    finally: M.set_local_events(4, code, 0); M.register_callback(4, I, None); M.free_tool_id(4)
log = []
def see(c, off):
    if off not in stores: return
    fr = sys._getframe(1); log.append((stores.index(off), fr.f_lasti == off, fr.f_lineno - code.co_firstlineno, repr(fr.f_locals.get('x')), repr(fr.f_locals.get('y'))))
print(run(see))
for e in log: print(e)
# DISABLE is for the store alone, or for all but the stores
log.clear(); print(run(lambda c, off: (log.append(off) if off in stores else None, M.DISABLE)[1])); print([stores.index(o) for o in log])
log.clear(); print(run(lambda c, off: log.append(off) if off in stores else M.DISABLE)); print([stores.index(o) for o in log])
def others(c, off):
    if off in stores: return M.DISABLE
    if off in calls: log.append(calls.index(off))
calls = sorted(i.offset for i in dis.get_instructions(code) if i.opname in ('CALL', 'CALL_KW', 'BINARY_OP', 'UNARY_NEGATIVE', 'COMPARE_OP'))
log.clear(); print(run(others)); print(log)
# a callback that raises at a store: the variable keeps its value
for n in range(1, 100):
    seen = 0; at = []
    def cb(c, off):
        global seen
        if off not in stores: return
        seen += 1
        if seen == n: at.append((stores.index(off), repr(sys._getframe(1).f_locals.get('x')))); 1 / 0
    r = run(cb)
    if not at: break
    print(n, at, r)
# a callback that writes the variable: the store comes after it
def write(c, off):
    if off in stores: sys._getframe(1).f_locals['x'] = 'written'
print(run(write))
def trace_from_callee():
    out = []
    def tr(frame, event, arg):
        if event == 'opcode' and frame.f_lasti in at: out.append((at.index(frame.f_lasti), repr(frame.f_locals.get('x'))))
        return tr
    def on():
        fr = sys._getframe(1); fr.f_trace = tr; fr.f_trace_opcodes = True; sys.settrace(tr); return 9
    def h():
        x = 1
        x = on()
        x = x + 1
        sys.settrace(None)
        return x
    at = sorted(i.offset for i in dis.get_instructions(h) if i.opname == 'STORE_FAST')
    print(h(), out)
trace_from_callee()
def watch(f, *args, events=I, raises=()):
    # the stores of f that have an event, with the values of x and y before them
    c = f.__code__; at = sorted(i.offset for i in dis.get_instructions(c) if i.opname == 'STORE_FAST'); out = []
    def value(fr, name): return repr(fr.f_locals.get(name))
    def cb(code, off):
        fr = sys._getframe(1)
        if off in at: out.append((at.index(off), value(fr, 'x'), value(fr, 'y')))
    M.use_tool_id(4, 't'); M.register_callback(4, I, cb); M.register_callback(4, M.events.JUMP, lambda code, off, dest: out.append(('jump', value(sys._getframe(1), 'x')))); M.set_local_events(4, c, events)
    try: r = f(*args)
    except Exception as e: r = repr(e)
    finally: M.set_local_events(4, c, 0); M.register_callback(4, I, None); M.register_callback(4, M.events.JUMP, None); M.free_tool_id(4)
    print(f.__name__, r, out)
def set_x(v):
    # writes x of the caller while its call runs
    sys._getframe(1).f_locals['x'] = v
    return v + 1
def written(n):
    x = 0
    for i in range(n):
        x = set_x(i * 10)
        y = x
    return x, y
def unbound():
    # x has no value before the call that writes it
    x = set_x(7)
    y = x
    del x, y
    y = set_x(8)
    return y, x
def dropped():
    x = 1
    del x
    x = drop_x()
    return x
def drop_x():
    # the caller's x has no value, and the write of another variable leaves that
    sys._getframe(1).f_locals['z'] = 3
    return 4
def fail(*a): raise ValueError(len(a))
def raising(n):
    x = y = 0
    for i in range(n):
        try: x = fail(i)
        except ValueError: y = i + 5
        try: x = i / 0
        except ZeroDivisionError: y = -i
        try: x = i < 'a'
        except TypeError: pass
        x = y
    return x
def chained(a, b, c):
    x = 'old'
    x = a < b < c
    x = c < b < a
    return x
watch(written, 3); watch(unbound); watch(dropped); watch(raising, 3)
watch(chained, 1, 2, 3); watch(chained, 3, 2, 1)
watch(chained, 1, 2, 3, events=M.events.JUMP); watch(chained, 3, 2, 1, events=M.events.JUMP); watch(chained, 3, 2, 1, events=M.events.JUMP | I)
import gc
class Seen:
    def __repr__(self): return 'seen'
    def __del__(self): gone.append('gone')
gone = []
def released():
    # the value that x had before the call that failed is not kept
    x = Seen()
    try: x = fail()
    except ValueError: pass
    x = None
    gc.collect()
    return list(gone)
watch(released)
def exported(g, b):
    for z in memoryview(b):
        try: y = g()
        finally: z = 1
def reraised():
    # a callback raises at the store of y; the iterator still exports b at the RERAISE
    c = exported.__code__; b = bytearray(b'ab'); out = []
    store = [i.offset for i in dis.get_instructions(c) if i.opname == 'STORE_FAST' and i.argval == 'y'][0]
    def at(code, off):
        if off == store: raise KeyError
    def again(code, off, exc):
        if code is not c: return
        out.append((sys._getframe(1).f_lasti == store, sys._getframe(1).f_lineno - c.co_firstlineno))
        try: b.append(1); out.append('resized')
        except BufferError as e: out.append(str(e))
    M.use_tool_id(4, 't'); M.register_callback(4, I, at); M.register_callback(4, M.events.RERAISE, again); M.set_local_events(4, c, I); M.set_events(4, M.events.RERAISE)
    try: exported(lambda: 1, b)
    except KeyError as e: out.append(e.__traceback__.tb_next.tb_lasti == store)
    finally: M.set_events(4, 0); M.set_local_events(4, c, 0); M.register_callback(4, I, None); M.register_callback(4, M.events.RERAISE, None); M.free_tool_id(4)
    print(out, len(b))
reraised()
`)
}

// TestStoreVariablePositions checks that the store has a position of its own.
func TestStoreVariablePositions(t *testing.T) {
	checkSameAsCPython(t, `
import dis
def f(a, b, g, args):
    x = a + b
    y = \
        g(a,
          b)
    x = g(*args)
    x += a
    z = a < b
    w = not a
    v = -a if a else g(b)
    try: x = g(a)
    except E as e: x = str(e)
    return x, y, z, w, v
c = f.__code__
for i in dis.get_instructions(c):
    if i.opname.startswith(('STORE_FAST', 'CALL', 'BINARY_OP', 'COMPARE_OP', 'UNARY')) and i.opname != 'STORE_FAST_STORE_FAST':
        p = i.positions; print(i.opname, i.argval, p.lineno and (p.lineno - c.co_firstlineno, p.end_lineno - c.co_firstlineno, p.col_offset, p.end_col_offset))
print(len(list(c.co_positions())) == len(c.co_code) // 2)
import marshal, types
def places(k):
    first = k.co_firstlineno
    return [(a and a - first, b and b - first, *cols) for a, b, *cols in k.co_positions()]
def bad(a, b, g, args):
    x = a + b
    x = x \
        * g(x)
    x = g(x) + args
    return x
def make(f):
    c = f.__code__
    yield c.replace()
    yield c.replace(co_name='other', co_qualname='other', co_firstlineno=99)
    yield c.replace(co_varnames=tuple(n.upper() for n in c.co_varnames))
    yield c.replace(co_consts=c.co_consts + (1,), co_flags=c.co_flags)
    yield marshal.loads(marshal.dumps(c))
    yield marshal.loads(marshal.dumps(c.replace(co_firstlineno=7)))
for h in f, bad:
    for k in make(h):
        print(k == h.__code__, k.co_code == h.__code__.co_code, places(k) == places(h.__code__), len(k.co_varnames))
        try: print(types.FunctionType(k, globals())(1, 2, lambda *a: len(a), (3,)))
        except TypeError as e:
            tb = e.__traceback__.tb_next
            print(e, tb.tb_lasti, tb.tb_lineno - k.co_firstlineno, tb.tb_frame.f_lasti, sorted(tb.tb_frame.f_locals.values(), key=repr)[:3])
`)
}

// TestStoreVariableLoops checks the loops, items and attributes that write their
// variable by themselves: the end of a loop leaves the variable alone, the
// BRANCH_LEFT callback comes before the store, and what an iterator, a
// __getitem__ or a __getattr__ does with the variable comes before it too.
func TestStoreVariableLoops(t *testing.T) {
	checkSameAsCPython(t, `
import sys, dis
M = sys.monitoring; E = M.events
class It:
    # writes x of the loop while the loop asks for its value
    def __init__(self, n): self.n = n
    def __iter__(self): return self
    def __next__(self):
        sys._getframe(1).f_locals['x'] = 'next %d' % self.n
        self.n -= 1
        if self.n < 0: raise StopIteration
        return self.n
class Seq:
    def __getitem__(self, i):
        sys._getframe(1).f_locals['x'] = 'item %s' % i
        if i == 2: raise IndexError
        return i * 10
    def __getattr__(self, name):
        sys._getframe(1).f_locals['x'] = name
        if name == 'none': raise AttributeError(name)
        return name * 2
    @property
    def prop(self): sys._getframe(1).f_locals['x'] = 'prop'; return 'p'
    @property
    def bad(self): sys._getframe(1).f_locals['x'] = 'bad'; raise KeyError
def gen(n):
    for i in range(n): yield i
def loop(xs):
    x = 'old'
    for x in xs:
        y = x
    return x
def again(xs):
    x = 'old'
    for x in xs:
        if x == 1: continue
        if x == 3: break
    else: return 'else', x
    return x
def unbound(xs):
    for x in xs: pass
    try: return x
    except UnboundLocalError as e: return str(e)
def nested(xs):
    out = []
    for x in xs:
        for x in range(2): out.append(x)
        for x in (): pass
        out.append(x)
    return out
def same(x):
    for x in x: pass
    return x
def items(a, d, s):
    x = 'old'
    x = a[1]
    y = x
    x = d['k']
    y = (y, x)
    x = s[1]
    y = (y, x)
    x = s.attr
    y = (y, x)
    x = s.prop
    y = (y, x)
    try: x = s.bad
    except KeyError: y = (y, x)
    try: x = s[2]
    except IndexError: y = (y, x)
    try: x = s.none
    except AttributeError: y = (y, x)
    try: x = d[a]
    except TypeError: y = (y, x)
    try: x = a[99]
    except IndexError: y = (y, x)
    a = a[0]; s = s.b
    return x, y, a, s
kinds = [lambda: [1, 2, 3], lambda: (1, 2), lambda: range(4), lambda: range(0), lambda: [], lambda: (), lambda: gen(3), lambda: gen(0), lambda: It(2), lambda: It(0),
         lambda: 'ab', lambda: b'ab', lambda: {'k': 1}, lambda: {1: 2}.items(), lambda: enumerate('a'), lambda: map(str, [1]), lambda: iter([5]), lambda: Seq(), lambda: [[1], [2]], lambda: range(300, 0, -100)]
def watch(f, *args, events, returned=None):
    # every event of f, with x before it
    c = f.__code__; out = []; ins = {i.offset: i.opname for i in dis.get_instructions(c)}
    at = sorted(o for o in ins if ins[o].startswith('STORE_FAST'))
    def x(fr): return repr(fr.f_locals.get('x')) if not isinstance(fr.f_locals.get('x'), (It, Seq)) else 'object'
    def left(code, src, dest): out.append(('left', x(sys._getframe(1)), dest in at)); return returned
    def right(code, src, dest): out.append(('right', x(sys._getframe(1)))); return returned
    def ins_(code, off):
        if off in at: out.append(('store', at.index(off), x(sys._getframe(1)), sys._getframe(1).f_lasti == off)); return returned
    def line(code, n): out.append(('line', n - c.co_firstlineno, x(sys._getframe(1)))); return returned
    M.use_tool_id(4, 't')
    for e, cb in (E.BRANCH_LEFT, left), (E.BRANCH_RIGHT, right), (E.INSTRUCTION, ins_), (E.LINE, line): M.register_callback(4, e, cb)
    M.set_local_events(4, c, events)
    try: r = f(*args)
    except Exception as e: r = repr(e)
    finally:
        M.set_local_events(4, c, 0)
        for e in E.BRANCH_LEFT, E.BRANCH_RIGHT, E.INSTRUCTION, E.LINE: M.register_callback(4, e, None)
        M.free_tool_id(4)
    return r if not isinstance(r, (It, Seq)) else 'object', out
for i, k in enumerate(kinds):
    for f in loop, again, unbound, nested:
        for n in range(12): r = f(k())
        print(i, f.__name__, r)
    r = same(k()); print(i, 'same', type(r).__name__)
    for events in E.INSTRUCTION, E.BRANCH_LEFT, E.BRANCH_LEFT | E.INSTRUCTION, E.BRANCH_RIGHT | E.INSTRUCTION, E.BRANCH_LEFT | E.BRANCH_RIGHT | E.INSTRUCTION | E.LINE:
        for f in loop, nested:
            for returned in None, M.DISABLE: print(i, f.__name__, events, returned is None, watch(f, k(), events=events, returned=returned))
            M.restart_events()
for n in range(12): r = items([1, 2], {'k': 3}, Seq())
print(r)
for returned in None, M.DISABLE:
    print(watch(items, [1, 2], {'k': 3}, Seq(), events=E.INSTRUCTION | E.LINE, returned=returned)); M.restart_events()
# A callback of the branch that raises, or that writes x: before the store.
def branch(f, xs, cb):
    log = []
    M.use_tool_id(4, 't'); M.register_callback(4, E.BRANCH_LEFT, cb); M.set_local_events(4, f.__code__, E.BRANCH_LEFT)
    try: r = f(xs)
    except Exception as e:
        tb = e.__traceback__.tb_next; r = type(e).__name__, tb.tb_frame.f_locals['x'], tb.tb_lineno - f.__code__.co_firstlineno, dis.opname[f.__code__.co_code[tb.tb_lasti]].startswith('STORE')
    finally: M.set_local_events(4, f.__code__, 0); M.register_callback(4, E.BRANCH_LEFT, None); M.free_tool_id(4)
    return r
def after(n):
    left = [n]
    def cb(code, src, dest):
        left[0] -= 1
        if left[0] < 0: 1 / 0
    return cb
def write(code, src, dest): sys._getframe(1).f_locals['x'] = 'written'
for k in kinds[:3] + kinds[6:7]:
    print([branch(loop, k(), after(n)) for n in range(4)], branch(loop, k(), write))
# A trace function that jumps from the line of the loop, and out of it.
def jumps(xs):
    x = 'old'
    for x in xs:
        y = x
        z = y
    return x
for source, target in (3, 5), (2, 5), (4, 2), (3, 2):
    def tr(frame, event, arg, left=[1]):
        if frame.f_code is not jumps.__code__: return None
        if event == 'line' and frame.f_lineno - jumps.__code__.co_firstlineno == source and left[0]:
            left[0] = 0; frame.f_lineno = jumps.__code__.co_firstlineno + target
        return tr
    for xs in [1, 2, 3], (4, 5), range(3):
        tr.__defaults__[0][0] = 1
        sys.settrace(tr)
        try: r = jumps(xs)
        except Exception as e: r = repr(e)
        finally: sys.settrace(None)
        print(source, target, r)
# The trace events of every instruction, with a jump at a store.
def opcodes(source, xs):
    c = jumps.__code__; at = sorted(i.offset for i in dis.get_instructions(c) if i.opname.startswith('STORE_FAST')); out = []; left = [1]
    def tr(frame, event, arg):
        if frame.f_code is not c: return None
        frame.f_trace_opcodes = True
        if event == 'opcode' and frame.f_lasti in at:
            out.append((at.index(frame.f_lasti), repr(frame.f_locals.get('x'))))
            if source == at.index(frame.f_lasti) and left[0]:
                left[0] = 0
                try: frame.f_lineno = c.co_firstlineno + 5
                except ValueError as e: out.append(str(e))
        return tr
    sys.settrace(tr)
    try: r = jumps(xs)
    except Exception as e: r = repr(e)
    finally: sys.settrace(None)
    return r, out
for source in range(5): print(opcodes(source, [1, 2]), opcodes(source, range(2)))
`)
}

// TestStoreVariableRaisedBefore has an exception that a callback raises at a store, and a RERAISE after the tool or the
// trace function has gone: the traceback still names the store.
func TestStoreVariableRaisedBefore(t *testing.T) {
	checkSameAsCPython(t, `
import sys, dis
M = sys.monitoring; E = M.events
class Stop(Exception): pass
class CM:
    def __init__(self, off): self.off = off
    def __enter__(self): return 'cm'
    def __exit__(self, *a): self.off(); return False
def final(off, g):
    try:
        a = g()
        b = a + 1
        for c in (a, b):
            d = c * 2
    finally:
        off()
    return a, b, c, d
def named(off, g):
    try:
        a = g()
        b = a + 1
    except KeyError as e:
        a = e
    finally: off()
    return a, b
def manager(off, g):
    with CM(off) as a:
        b = g()
        c = b < 3
    return a, b, c
def twice(off, g):
    try:
        try: a = g()
        finally:
            off(); b = g()
    finally:
        c = g()
    return a, b, c
def star(off, g):
    try:
        a = g()
        b = a - 1
    except* KeyError: a = 0
    finally: off()
    return a, b
def entries(e, code, stores):
    t = e.__traceback__; r = []
    while t:
        if t.tb_frame.f_code is code: r.append((stores.get(t.tb_lasti, t.tb_lasti in stores), t.tb_lineno - code.co_firstlineno, sorted((k, repr(v)) for k, v in t.tb_frame.f_locals.items() if len(k) == 1 and k != 'g')))
        t = t.tb_next
    return r
def run(f, n, how):
    code = f.__code__; stores = {i.offset: k for k, i in enumerate(i for i in dis.get_instructions(code) if i.opname in ('STORE_FAST', 'STORE_FAST_LOAD_FAST', 'STORE_FAST_STORE_FAST'))}
    seen = 0
    def at(offset):
        nonlocal seen
        if offset in stores:
            seen += 1
            if seen == n: raise Stop
    def tr(frame, event, arg):
        if frame.f_code is not code: return None
        frame.f_trace_opcodes = True
        if event == 'opcode': at(frame.f_lasti)
        return tr
    def off():
        if how == 'trace': sys.settrace(None)
        elif how == 'events': M.set_local_events(4, code, 0)
        elif M.get_tool(4): M.set_local_events(4, code, 0); M.free_tool_id(4)
    if how == 'trace': sys.settrace(tr)
    else:
        M.use_tool_id(4, 't'); M.register_callback(4, E.INSTRUCTION, lambda c, o: at(o)); M.set_local_events(4, code, E.INSTRUCTION)
    try: r = f(off, lambda: 2)
    except Stop as e: r = entries(e, code, stores)
    finally:
        sys.settrace(None)
        if M.get_tool(4): M.set_local_events(4, code, 0); M.free_tool_id(4)
    return seen >= n, r
for f in final, named, manager, twice, star:
    for how in 'trace', 'events', 'tool':
        n = 1
        while True:
            more, r = run(f, n, how)
            if not more: print(f.__name__, how, n, r); break
            print(f.__name__, how, n, r); n += 1
`)
}

// TestStoreVariableSpecialMethods has operations whose method is written in Python and that write a variable: the store
// and its event come when the method has returned, also when the method starts or ends the tracing or raises. Each
// statement has a line of its own: two instructions of a line can share a code unit.
func TestStoreVariableSpecialMethods(t *testing.T) {
	checkSameAsCPython(t, `
import sys, dis
class Stop(Exception): pass
hook = lambda: None
class X:
    def __getitem__(self, i): hook(); return ('item', i)
    def __len__(self): hook(); return 3
    def __bool__(self): hook(); return False
    def __contains__(self, v): hook(); return v == 1
    def __add__(self, o): hook(); return 'add'
    def __radd__(self, o): hook(); return 'radd'
    def __iadd__(self, o): hook(); return self
    def __lt__(self, o): hook(); return 'lt'
    def __eq__(self, o): hook(); return 'eq'
    def __neg__(self): hook(); return 'neg'
    def __iter__(self): hook(); return self
    def __next__(self): hook(); raise StopIteration
    def __call__(self, *a): hook(); return a
    def __getattr__(self, n): hook(); return n
    @property
    def p(self): hook(); return 'p'
class Y:
    def __init__(self): hook()
def item(x):
    a = 'old'
    a = x[1]
    return a
def length(x):
    a = 'old'
    a = len(x)
    return a
def negate(x):
    a = 'old'
    a = not x
    return a
def inside(x):
    a = 'old'
    a = 1 in x
    b = 2 not in x
    return a, b
def add(x):
    a = 'old'
    a = x + 1
    b = 1 + x
    return a, b
def iadd(x):
    a = x
    a += 1
    return a is x
def less(x):
    a = 'old'
    a = x < 1
    b = x == 1
    return a, b
def minus(x):
    a = 'old'
    a = -x
    return a
def loop(x):
    a = 'old'
    for a in x: pass
    return a
def call(x):
    a = 'old'
    a = x(1)
    b = x(1, *(2,))
    return a, b
def attr(x):
    a = 'old'
    a = x.q
    b = x.p
    return a, b
def make(x):
    a = 'old'
    a = Y()
    return type(a).__name__
def same(x):
    x = x[1]
    return x
fs = item, length, negate, inside, add, iadd, less, minus, loop, call, attr, make, same
def show(v): return type(v).__name__ if isinstance(v, (X, Y)) else repr(v)
def run(f, how, at):
    global hook
    code = f.__code__; names = {i.offset: i.opname for i in dis.get_instructions(code)}; log = []; calls = 0
    def tr(frame, event, arg):
        if frame.f_code is not code: return None
        frame.f_trace_opcodes = True
        if event != 'opcode' or 'STORE' in names[frame.f_lasti] or 'RETURN' in names[frame.f_lasti]:
            log.append((event, event != 'line' and names[frame.f_lasti], [(k, show(v)) for k, v in sorted(frame.f_locals.items())]))
        return tr
    def on():
        sys.settrace(tr); g = sys._getframe(2)
        while g.f_code is not code: g = g.f_back
        g.f_trace = tr; g.f_trace_opcodes = True
    def hook_():
        nonlocal calls
        calls += 1
        if calls != at: return
        if how == 'on': on()
        elif how == 'off': sys.settrace(None)
        elif how in ('raise', 'quiet'): raise Stop
        elif how == 'on, raise': on(); raise Stop
        elif how == 'write': sys._getframe(2).f_locals['a'] = 'written'
    hook = hook_
    x = X()
    if not how.startswith('on') and how != 'quiet': sys.settrace(tr)
    try: r = show(f(x))
    except Stop as e:
        t = e.__traceback__
        while t.tb_frame.f_code is not code: t = t.tb_next
        r = 'Stop', names[t.tb_lasti], [(k, show(v)) for k, v in sorted(t.tb_frame.f_locals.items())]
    finally: sys.settrace(None); hook = lambda: None
    return r, log
for f in fs:
    for _ in range(40): f(X())    # the instructions have their caches
    for how in 'plain', 'quiet', 'on', 'off', 'raise', 'on, raise', 'write':
        for at in 1, 2:
            r, log = run(f, how, at); print(f.__name__, how, at, r)
            for l in log: print('   ', *l)
`)
}

// TestStoreVariableForgotten has loops that end before an instruction with the store of another one right before it: no
// event and no store of that one may come. While the callback of a store runs, the value has the exports that it has on
// the stack in C.
func TestStoreVariableForgotten(t *testing.T) {
	checkSameAsCPython(t, `
import sys, dis
M = sys.monitoring; E = M.events
def g(v): return v
def ends(xs, x, y):
    for x in xs: y = g(5); break
    return x, y
def ends_twice(xs, x, y):
    for n in g((0, 1)):
        for x in xs: y = g(n); break
        x = [x, y]
    return x, y
def views(b, x):
    x = g(memoryview(b))
    x = bytes(x)
    for x in map(memoryview, [b]): x = bytes(x)
    x = memoryview(b)[1:]
    x = None
    b.append(9)
    return x, bytes(b)
def run(f, *args, resize=None, events=E.INSTRUCTION):
    c = f.__code__; log = []; names = {i.offset: (i.opname, i.argval) for i in dis.get_instructions(c)}
    def at(code, off):
        name, arg = names[off]
        if name.startswith('STORE_FAST'):
            log.append((name, arg, {k: repr(v) for k, v in sorted(sys._getframe(1).f_locals.items()) if k in 'xy' and k != 'b' and not isinstance(v, memoryview)}))
            if resize is not None:
                try: resize.append(1); log.append('resized')
                except BufferError as e: log.append(str(e))
    def left(code, src, dst):
        log.append('left')
    M.use_tool_id(4, 't'); M.register_callback(4, E.INSTRUCTION, at); M.register_callback(4, E.BRANCH_LEFT, left)
    M.set_local_events(4, c, events)
    try: r = f(*args)
    finally: M.set_local_events(4, c, 0); M.register_callback(4, E.INSTRUCTION, None); M.register_callback(4, E.BRANCH_LEFT, None); M.free_tool_id(4)
    print(f.__name__, r, *log, sep='\n    ')
for events in E.INSTRUCTION, E.INSTRUCTION | E.BRANCH_LEFT, E.INSTRUCTION | E.BRANCH_RIGHT, E.INSTRUCTION | E.LINE:
    for f in ends, ends_twice:
        run(f, [], 'x', 'y', events=events); run(f, [1, 2], 'x', 'y', events=events)
b = bytearray(b'abc')
run(views, b, 0, resize=b)
`)
}

// TestStoreVariableBranchJump has a callback of BRANCH_LEFT that jumps: the item of the loop is not stored, no event of a
// store comes, and the frame does not keep the old value of the variable. (CPython 3.15.3 ends with a segmentation fault
// here.)
func TestStoreVariableBranchJump(t *testing.T) {
	checkOutput(t, `
import sys, dis, gc, warnings
warnings.simplefilter('ignore')  # the jump gives None to y and z
M = sys.monitoring; E = M.events
class Seen:
    def __repr__(self): return 'seen'
    def __del__(self): gone.append('gone')
def g(v): return v
def f(xs):
    x = Seen()
    for x in xs:
        y = g(5)
        z = 'z'
        x = None
        gc.collect()
        return y, z, list(gone)
c = f.__code__; stores = {i.offset: i.argval for i in dis.get_instructions(c) if i.opname == 'STORE_FAST'}
def left(code, src, dst):
    if jumps: sys._getframe(1).f_lineno = jumps.pop()
    if off: M.set_local_events(4, c, 0)
def at(code, offset):
    if offset in stores: log.append((stores[offset], repr(sys._getframe(1).f_locals.get(stores[offset]))))
M.use_tool_id(4, 't'); M.register_callback(4, E.INSTRUCTION, at); M.register_callback(4, E.BRANCH_LEFT, left)
for off in True, False:
    for to in 2, 3, 4, 5:
        log = []; gone = []; jumps = [c.co_firstlineno + to]
        M.set_local_events(4, c, E.INSTRUCTION | E.BRANCH_LEFT)
        print(off, to, f([1]), log)
M.set_local_events(4, c, 0); M.free_tool_id(4)
`, `True 2 (5, 'z', ['gone']) [('x', 'None')]
True 3 (5, 'z', ['gone']) [('x', 'None')]
True 4 (None, 'z', ['gone']) [('x', 'None')]
True 5 (None, None, ['gone']) [('x', 'None')]
False 2 (5, 'z', ['gone']) [('x', 'None'), ('x', 'seen'), ('y', 'None'), ('z', 'None'), ('x', '1')]
False 3 (5, 'z', ['gone']) [('x', 'None'), ('y', 'None'), ('z', 'None'), ('x', 'seen')]
False 4 (None, 'z', ['gone']) [('x', 'None'), ('z', 'None'), ('x', 'seen')]
False 5 (None, None, ['gone']) [('x', 'None'), ('x', 'seen')]
`)
}

// TestStoreVariableTurnedOn has callbacks that jump and turn INSTRUCTION events on, or off and on again, before or after
// the jump: the frame goes on at another instruction, so the one before that has not run, and its store has no event. A
// callback of a store that raises leaves the variables as they are.
func TestStoreVariableTurnedOn(t *testing.T) {
	checkSameAsCPython(t, `
import sys, dis, warnings
warnings.simplefilter('ignore')  # a jump gives None to the variables without a value
M = sys.monitoring; E = M.events
def g(v): return v
def lines(xs, x, y):
    x = 1 + len(xs)
    y = x + 1
    z = x - y
    x = z * 2
    y = x - z
    x = y + z
    return x, y
def calls(xs, x, y):
    g(1)
    x = g(2)
    g(3); y = g(x)
    while y != 9:
        y = g(9)
    g(x)
    x = xs[0]
    return x, y
NAMES = {f.__code__: {i.offset: i.opname for i in dis.get_instructions(f)} for f in (lines, calls)}
def variables(frame): return ' '.join(f'{k}={v!r}' for k, v in sorted(frame.f_locals.items()) if k != 'xs')
def call(f):
    try: return f([1, 2], 'x', 'y')
    except Exception as e:
        t = e.__traceback__
        while t.tb_frame.f_code is not f.__code__: t = t.tb_next
        return type(e).__name__, t.tb_lineno - f.__code__.co_firstlineno, variables(t.tb_frame)
def stored(code, offset, frame, *names):
    if NAMES[code][offset].startswith(('STORE_FAST', *names)):
        log.append((offset, frame.f_lineno - code.co_firstlineno, variables(frame)))
        return True
def traced(f, line, to, order, fails):
    code = f.__code__; left = [1]
    def trace(frame, event, arg):
        if frame.f_code is not code: return None
        if event == 'opcode':
            if stored(code, frame.f_lasti, frame) and fails: raise KeyError
        elif event == 'line':
            log.append(frame.f_lineno - code.co_firstlineno)
            if log[-1] == line and left:
                left.clear()
                try:
                    if order == 'on, jump': frame.f_trace_opcodes = True
                    if to: frame.f_lineno = code.co_firstlineno + to
                    if order != 'on, jump': frame.f_trace_opcodes = True
                    if order == 'jump, on, off, on': sys.settrace(None); sys.settrace(trace)
                except ValueError as e: log.append(str(e))
        return trace
    sys.settrace(trace)
    try: return call(f)
    finally: sys.settrace(None)
def monitored(f, line, to, order, fails):
    code = f.__code__; left = [1]
    def on(): M.set_local_events(4, code, E.LINE | E.INSTRUCTION)
    def off(): M.set_local_events(4, code, E.LINE)
    def at(code, offset):
        if stored(code, offset, sys._getframe(1), 'POP_TOP') and fails: raise KeyError
    def at_line(code, number):
        log.append(number - code.co_firstlineno)
        if log[-1] == line and left:
            left.clear()
            try:
                for step in order.split(', '):
                    if step == 'jump':
                        if to: sys._getframe(1).f_lineno = code.co_firstlineno + to
                    elif step == 'on': on()
                    elif step == 'off': off()
                    else: M.restart_events()
            except ValueError as e: log.append(str(e))
    M.use_tool_id(4, 't'); M.register_callback(4, E.INSTRUCTION, at); M.register_callback(4, E.LINE, at_line)
    off()
    try: return call(f)
    finally:
        M.set_local_events(4, code, 0); M.register_callback(4, E.INSTRUCTION, None); M.register_callback(4, E.LINE, None); M.free_tool_id(4)
for f in lines, calls:
    for line in range(1, 8):
        for to in range(8):
            for fails in False, True:
                for order in 'on, jump', 'jump, on', 'jump, on, off, on':
                    log = []; r = traced(f, line, to, order, fails); print('trace', f.__name__, line, to, order, fails, r, *log)
                for order in 'on, jump', 'jump, on', 'on, jump, off, on', 'on, off, jump, on', 'jump, on, restart':
                    log = []; r = monitored(f, line, to, order, fails); print('tool', f.__name__, line, to, order, fails, r, *log)
`)
}

// TestStoreVariableOldValueFreed has callbacks after which the instruction does not come to its store, or has none with an
// event: the frame does not keep the value that the variable had.
func TestStoreVariableOldValueFreed(t *testing.T) {
	checkOutput(t, `
import sys, gc, weakref
M = sys.monitoring; E = M.events
class Old: pass
def g(v): return v
def fail(v): raise KeyError(v)
def off(v): M.set_events(4, 0); M.set_local_events(4, f.__code__, 0); return v
def on(): M.set_local_events(4, f.__code__, local | E.INSTRUCTION)
def f(call, n):
    x = Old(); old = [weakref.ref(x)]
    try:
        x = call(n)
        x = Old(); old.append(weakref.ref(x))
        x = n + 1
    except KeyError: pass
    x = None
    gc.collect()
    return [ref() for ref in old]
def called(code, offset, callable, arg):
    if callable is g and code is f.__code__: raise KeyError
def line(code, number):
    if number == code.co_firstlineno + 5: on(); raise KeyError
def raised(code, offset, exc):
    if code is f.__code__: on()
M.use_tool_id(4, 't'); M.register_callback(4, E.INSTRUCTION, lambda *a: None)
for event, callback, call, local, everywhere in (
    ('CALL', called, g, E.INSTRUCTION | E.CALL, 0), ('LINE', line, g, E.LINE, 0), ('RAISE', raised, fail, 0, E.RAISE),
    ('RAISE', raised, fail, E.INSTRUCTION, E.RAISE), ('LINE', lambda *a: None, off, E.INSTRUCTION, 0)):
    M.register_callback(4, getattr(E, event), callback)
    M.set_local_events(4, f.__code__, local); M.set_events(4, everywhere)
    print(event, call.__name__, f(call, 1))
    M.set_events(4, 0); M.set_local_events(4, f.__code__, 0); M.register_callback(4, getattr(E, event), None)
M.free_tool_id(4)
`, `CALL g [None]
LINE g [None, None]
RAISE fail [None]
RAISE fail [None]
LINE off [None, None]
`)
}

// TestStoreVariableTwoTools has two tools at a store: the one that is called first turns all events off, and the callback of
// the other, which is a C function, raises. The traceback has the store, and in the handler the frame is there no longer.
func TestStoreVariableTwoTools(t *testing.T) {
	checkSameAsCPython(t, `
import sys, dis, functools
M = sys.monitoring; E = M.events
def g(v): return v
def lasti(): f = sys._getframe(1); return f.f_lasti in STORES, f.f_lineno - f.f_code.co_firstlineno
def quiet(v, x):
    x = 'old'
    for i in 1, 2:
        try: x = g(v); break
        except KeyError: pass
        except ValueError: x = 'value'
    y = lasti()
    return x, y
def shown(v, x):
    x = 'old'; y = None
    try: x = g(v)
    except KeyError as e: y = e.__traceback__.tb_lineno - shown.__code__.co_firstlineno, e.__traceback__.tb_lasti in STORES, lasti()
    return x, y
missing = functools.partial('{0[k]}'.format, {})  # called with (code, offset), it raises KeyError
def run(f, nth):
    c = f.__code__; seen = []
    STORES.clear(); STORES.update(i.offset for i in dis.get_instructions(c) if i.opname.startswith('STORE_FAST'))
    def first(code, offset):
        if offset in STORES:
            seen.append(offset)
            if len(seen) == nth:
                M.set_local_events(1, c, 0); M.set_local_events(2, c, 0)
                M.register_callback(1, E.INSTRUCTION, missing)
    for tool in 1, 2: M.use_tool_id(tool, str(tool)); M.set_local_events(tool, c, E.INSTRUCTION)
    M.register_callback(2, E.INSTRUCTION, first)
    try: return f(5, 0)
    except KeyError as e: return 'KeyError', e.__traceback__.tb_next.tb_lineno - c.co_firstlineno, e.__traceback__.tb_next.tb_lasti in STORES
    finally:
        for tool in 1, 2: M.set_local_events(tool, c, 0); M.register_callback(tool, E.INSTRUCTION, None); M.free_tool_id(tool)
STORES = set()
for f in quiet, shown:
    run(f, 0)  # CPython gives the first tool its events beside those of a second one from the next time on
    for nth in 1, 2, 3, 4:
        print(f.__name__, nth, run(f, nth))
`)
}

// TestStoreVariableLoopEnd changes code so that a loop ends at the instruction after a call that stores its result, which
// the compiler never makes: the end of the loop is not the end of that call, so there is no event of its store and its
// variable keeps its value, also when the callback of the end of the loop turns INSTRUCTION events on, and when the
// callback of an instruction raises then.
func TestStoreVariableLoopEnd(t *testing.T) {
	ts := newInitializedThreadState(t)
	module := marshalTestCompile(t, ts, `def f(xs, x, y):
    for x in xs:
        y = g(5)
        break
    return x, y
`, "<loop>")
	walkTestCodeObjects(module, func(co *PyCodeObject) {
		if co.coQualname.goString() == "<module>" {
			return
		}
		co.code = bytecode.Generalize(co.code, len(co.coConsts.ObItem), codeConstantPool(co))
		loop, call := marshalTestFindOp(co, bytecode.OpForIter), marshalTestFindOp(co, bytecode.OpCall)
		if loop < 0 || call < loop || !co.code[call].StoresVariable(co.coNlocalsplus) || int(co.code[loop].C) <= call {
			t.Fatalf("the code of f: %v", co.code)
		}
		co.code[loop].C = int32(call + 1)
	})
	loaded, msg := marshalTestLoad(ts, marshalTestDump(t, ts, module.value(), Py_MARSHAL_VERSION))
	if loaded.IsNULL() {
		t.Fatalf("the changed code does not load: %s", msg)
	}
	run := marshalTestCompile(t, ts, `
import sys
def g(v): return v
M = sys.monitoring; E = M.events; log = []
def at(code, offset): log.append((sys._getframe(1).f_locals['x'], sys._getframe(1).f_locals['y']))
M.use_tool_id(4, 't'); M.register_callback(4, E.INSTRUCTION, at)
def events(*args):
    log.clear(); r = f(*args)
    return r, len(log), sorted(set(log), key=repr)
M.set_local_events(4, f.__code__, E.INSTRUCTION)
got = [events([], 'x', 'y'), events([1], 'x', 'y'), events([], 'x', 'y')]
def right(code, src, dst): M.set_local_events(4, code, E.INSTRUCTION | E.BRANCH_RIGHT)
M.register_callback(4, E.BRANCH_RIGHT, right)
M.set_local_events(4, f.__code__, E.BRANCH_RIGHT)
late = events([], 'x', 'y')
assert late[0] == ('x', 'y') and late[1] and late[2] == [('x', 'y')], late
def fails(code, offset): at(code, offset); raise KeyError
M.set_local_events(4, f.__code__, E.BRANCH_RIGHT); M.register_callback(4, E.INSTRUCTION, fails)
try: f([], 'x', 'y')
except KeyError as e: tb = e.__traceback__
while tb.tb_frame.f_code is not f.__code__: tb = tb.tb_next
late = tb.tb_frame.f_locals['x'], tb.tb_frame.f_locals['y']
assert late == ('x', 'y'), late
M.set_local_events(4, f.__code__, 0); M.free_tool_id(4)
empty, one, again = got
assert empty == again == (('x', 'y'), empty[1], [('x', 'y')]), got
assert one[0] == (1, 5) and one[1] > empty[1], got
`, "<run>")
	globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
	if PyEval_EvalCode(ts, loaded, asDict(globals), globals).IsNULL() || PyEval_EvalCode(ts, run.value(), asDict(globals), globals).IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
}
