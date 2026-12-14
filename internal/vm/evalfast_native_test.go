package vm

import "testing"

// Calls of C functions that evalFast makes itself (the OpCallNative case of
// evalFast, which holds its only call): every kind of the adaptive call, the
// quick exact-type test of isinstance, and what happens when the call raises
// or runs Python code that reaches back into the frame that made it. Each
// program runs on CPython and on orochi and must print the same.

// TestEvalFastNativeKindsSameAsCPython runs each kind of OpCallNative at a
// site that has warmed up, then with receivers and callables that fail its
// guard.
func TestEvalFastNativeKindsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import collections, array, sys, builtins

class Sub(list): pass
class SStr(str): pass
class SDict(dict): pass
class SSet(set): pass

def rep(f, n=6):
    out = []
    for i in range(n):
        try:
            out.append(f(i))
        except BaseException as e:
            out.append((type(e).__name__, str(e)))
    return out

# CALL_BUILTIN_O: builtin functions of one argument
def b_o(x): return abs(x), ord(x) if isinstance(x, str) else 0
print(rep(lambda i: abs(-i)), rep(lambda i: abs('x')), rep(lambda i: abs(1.5 - i)), rep(lambda i: abs(10**30 * -(i + 1)) % 1000))
print(rep(lambda i: ord('a') + i), rep(lambda i: ord('ab')), rep(lambda i: ord(5)))
print(rep(lambda i: callable(i)), rep(lambda i: repr([i])), rep(lambda i: ascii('é' * i)), rep(lambda i: id(i) == id(i)))
print(rep(lambda i: hash(i)), rep(lambda i: hash([i])), rep(lambda i: bin(i)), rep(lambda i: hex(-i)), rep(lambda i: chr(65 + i)), rep(lambda i: chr(-i - 1)))
print(rep(lambda i: len([i] * i)), rep(lambda i: len(5)), rep(lambda i: len(SDict(a=i))), rep(lambda i: len(SStr('x') * i)))
print(rep(lambda i: dir(i) is not None), rep(lambda i: next(iter([i]))), rep(lambda i: next(iter([]))), rep(lambda i: iter(5)))
print(rep(lambda i: any([i])), rep(lambda i: all([i, 1])), rep(lambda i: sum(range(i))), rep(lambda i: sorted([3, i, 1])), rep(lambda i: sorted([1, 'a'])))

# CALL_BUILTIN_FAST: min, max, getattr, hasattr, setattr, isinstance (non-exact)
class A:
    x = 1
class B(A): pass
class M(type):
    def __instancecheck__(cls, inst): return inst == 'magic'
class Mc(metaclass=M): pass
def fast(i):
    o = B()
    return (min(i, 3), max(i, 3), getattr(o, 'x'), hasattr(o, 'y'), isinstance(o, A), isinstance(i, int), isinstance(o, B), isinstance(o, (str, A)))
print(rep(fast))
print(rep(lambda i: getattr(B(), 'nope')), rep(lambda i: getattr(B(), 'nope', i)), rep(lambda i: setattr(5, 'x', 1)), rep(lambda i: min()), rep(lambda i: max([])))
print(rep(lambda i: isinstance(i, Mc)), rep(lambda i: isinstance('magic', Mc)), rep(lambda i: isinstance(i, 5)), rep(lambda i: isinstance(i)))
print(rep(lambda i: (isinstance(True, int), isinstance(True, bool), isinstance(1, bool), isinstance(1.5, float), isinstance(1.5, int), isinstance(1, float), isinstance(i, type(i)))))
print(rep(lambda i: (isinstance(A, type), isinstance(A, M), isinstance(Mc, M), isinstance(Mc, type), isinstance(None, type(None)), isinstance(NotImplemented, int))))
print(rep(lambda i: (isinstance(object(), object), isinstance(i, object), isinstance(lambda: 0, type(lambda: 0)), isinstance(len, type(len)), isinstance([].append, type([].append)))))
# the same isinstance call site with exact, subclass, unrelated and metaclass-checked operands
def site(o, c): return isinstance(o, c)
print([site(B(), B) for _ in range(5)], [site(B(), A) for _ in range(5)], [site(A(), B) for _ in range(5)], [site('magic', Mc) for _ in range(3)])
print([site(Mc(), Mc) for _ in range(3)], [site(1, int) for _ in range(3)], [site(True, bool) for _ in range(3)], [site(2.5, float) for _ in range(3)])
class Liar:
    __class__ = property(lambda s: A)
print([site(Liar(), A) for _ in range(3)], [site(Liar(), Liar) for _ in range(3)], [site(Liar(), B) for _ in range(3)])
class SelfInst(type):
    def __instancecheck__(cls, inst): return False
class Q(metaclass=SelfInst): pass
print([site(Q(), Q) for _ in range(3)], [site(Q(), (Q, int)) for _ in range(3)], [site(1, (Q, int)) for _ in range(3)])

# CALL_METHOD_DESCRIPTOR_O: set.add, list.extend, str.join, dict.update, list.index, str.startswith
def mo(s, x): return s.add(x)
sets = [set(), SSet(), set(), set()]
for s in sets: print(rep(lambda i: mo(s, i)), sorted(s))
print(rep(lambda i: mo(set(), [i])), rep(lambda i: mo(frozenset(), i)))
def jn(s, l): return s.join(l)
print(rep(lambda i: jn(',', ['a', str(i)])), rep(lambda i: jn(SStr(','), ['a'])), rep(lambda i: jn(',', [i])), rep(lambda i: jn(',', i)))
def ext(l, x): return l.extend(x)
print(rep(lambda i: ext([], range(i))), rep(lambda i: ext(Sub(), range(i))), rep(lambda i: ext([], i)))
def idx(l, x): return l.index(x)
print(rep(lambda i: idx([0, 1, 2], i)), rep(lambda i: idx(Sub([0, 1]), i)))
def dq(d, x): return d.append(x)
print(rep(lambda i: dq(collections.deque(), i)), rep(lambda i: dq(collections.deque(maxlen=1), i)), rep(lambda i: dq([], i)), rep(lambda i: dq(array.array('i'), i)))

# CALL_METHOD_DESCRIPTOR_NOARGS: str.upper, list.copy, dict.keys, list.pop() ... and wrong receivers
def noargs(o): return o.upper()
print(rep(lambda i: noargs('ab' * i)), rep(lambda i: noargs(SStr('ab'))), rep(lambda i: noargs(5)), rep(lambda i: noargs(b'ab')))
def cp(o): return o.copy()
print(rep(lambda i: cp([i])), rep(lambda i: cp(Sub([i]))), rep(lambda i: cp({i: i})), rep(lambda i: cp(SDict(a=i))), rep(lambda i: cp(set([i]))), rep(lambda i: cp(5)))
def ks(d): return list(d.keys())
print(rep(lambda i: ks({i: 1})), rep(lambda i: ks(collections.OrderedDict(a=i))), rep(lambda i: ks(SDict(a=1))))
def lw(s): return s.lower(), s.strip(), s.title()
print(rep(lambda i: lw(' Ab' * i)), rep(lambda i: lw(SStr(' Ab'))))

# CALL_METHOD_DESCRIPTOR_FAST: list.pop, str.split, dict.get, str.startswith, str.replace, dict.pop
def pp(l): return l.pop()
print(rep(lambda i: pp(list(range(i)))), rep(lambda i: pp(Sub([i]))), rep(lambda i: pp(collections.deque([i]))))
def pp1(l, i): return l.pop(i)
print(rep(lambda i: pp1([1, 2, 3], i)), rep(lambda i: pp1([1, 2, 3], 'x')))
def spl(s): return s.split()
print(rep(lambda i: spl('a b ' * i)), rep(lambda i: spl(SStr('a b'))), rep(lambda i: spl(b'a b')), rep(lambda i: spl(5)))
def gt(d, k): return d.get(k)
print(rep(lambda i: gt({1: 2}, i)), rep(lambda i: gt(collections.defaultdict(int), i)), rep(lambda i: gt(SDict({1: 2}), i)), rep(lambda i: gt({}, [i])))
def sw(s, p): return s.startswith(p)
print(rep(lambda i: sw('hello', 'he' if i % 2 else 'lo')), rep(lambda i: sw('hello', ('he', 'x'))), rep(lambda i: sw('hello', 5)), rep(lambda i: sw(SStr('hello'), 'h')))
def rpl(s, a, b): return s.replace(a, b)
print(rep(lambda i: rpl('abcabc', 'b', str(i))), rep(lambda i: rpl('abc', 1, 'x')), rep(lambda i: rpl('abc', 'a')))
def dpop(d, k): return d.pop(k)
print(rep(lambda i: dpop({1: 1, 2: 2}, i)), rep(lambda i: dpop(SDict({1: 1}), i)))

# CALL_METHOD_DESCRIPTOR_FAST_WITH_KEYWORDS and CALL_BUILTIN_FAST_WITH_KEYWORDS (without keywords)
def enc(s): return s.encode()
print(rep(lambda i: enc('é' * i)), rep(lambda i: enc(SStr('x'))), rep(lambda i: enc(5)))
def srt(l): return l.sort()
print(rep(lambda i: srt([3, 1, i])), rep(lambda i: srt(Sub([3, 1, i]))), rep(lambda i: srt([1, 'a'])))
def pr(*a): return print(*a)
print(rep(lambda i: pr(i, 'x')), rep(lambda i: pr()))
def ints(x): return int(x)
print(rep(lambda i: ints(str(i))), rep(lambda i: ints('z')), rep(lambda i: ints([])))
print(rep(lambda i: sorted([i, 1])), rep(lambda i: list(range(i))), rep(lambda i: dict(a=i)), rep(lambda i: tuple(range(i))), rep(lambda i: str(i)), rep(lambda i: type(i)), rep(lambda i: int(i)))

# rebinding the builtin at a warm site, and a site that sees several callables
def caller(f, x): return f(x)
print([caller(abs, -i) for i in range(4)], [caller(len, 'x' * i) for i in range(4)], [caller(hash, i) for i in range(4)], [caller(repr, i) for i in range(4)])
print([caller(str.upper, 'a') for _ in range(3)], [caller(str.lower, 'A') for _ in range(3)], [caller(list.copy, [1]) for _ in range(3)], rep(lambda i: caller(str.upper, i)))
print([caller(lambda x: x + 1, i) for i in range(3)], [caller(abs, -i) for i in range(3)])
g = globals()
def uses_abs(x): return abs(x)
print([uses_abs(-i) for i in range(5)])
g['abs'] = lambda x: ('shadow', x)
print([uses_abs(-i) for i in range(3)])
del g['abs']
print([uses_abs(-i) for i in range(3)])
saved = builtins.abs
builtins.abs = lambda x: ('patched', x)
print([uses_abs(-i) for i in range(3)])
builtins.abs = saved
print([uses_abs(-i) for i in range(3)])
`)
}

// TestEvalFastNativeRaisesSameAsCPython has C functions raise at sites in
// every kind of enclosing construct, so that the handler, the traceback
// lines and the state of the frame are those the failing call leaves.
func TestEvalFastNativeRaisesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, traceback, gc

def lines(e):
    return [(f.name, f.lineno - f.name.__len__() * 0) for f in traceback.extract_tb(e.__traceback__)]

def plain(x):
    return abs(
        x)
def in_try(x):
    r = []
    for i in range(3):
        try:
            r.append(abs(x if i == 1 else -i))
        except TypeError:
            r.append('te')
        finally:
            r.append('f')
    return r
def in_with(x):
    class CM:
        def __enter__(s): return s
        def __exit__(s, *a): print('exit', a[0].__name__ if a[0] else None); return True
    with CM():
        return abs(x)
    return 'swallowed'
def in_gen(x):
    for i in range(3):
        yield abs(x if i == 2 else i)
def in_comp(xs):
    return [abs(x) for x in xs]
def in_nested(x):
    def inner():
        return len(x)
    try:
        return inner()
    except TypeError as e:
        return ('nested', str(e), lines(e))
def in_except_handler(x):
    try:
        raise ValueError('first')
    except ValueError:
        try:
            return abs(x)
        except TypeError as e:
            return ('inner', repr(e.__context__))
def in_finally(x):
    try:
        pass
    finally:
        return abs(x) if x else 0
def in_loop_else(x):
    for i in range(2):
        pass
    else:
        return len(x)
def deep_call(x, n):
    if n == 0:
        return [].pop()
    return deep_call(x, n - 1)

for _ in range(4):
    for f, a in ((plain, 'x'), (in_try, 'x'), (in_with, 'x'), (in_comp, [1, 'x']), (in_finally, 'x'), (in_loop_else, 5), (in_except_handler, 'x'), (in_nested, 5)):
        try:
            r = f(a)
        except BaseException as e:
            r = (type(e).__name__, str(e), lines(e))
        print(f.__name__, r)
    try:
        list(in_gen('x'))
    except TypeError as e:
        print('gen', lines(e))
    try:
        deep_call(0, 30)
    except IndexError as e:
        print('deep', len(lines(e)), lines(e)[-1])
    print([plain(-i) for i in range(3)], in_try(-2), list(in_gen(-1)) if False else None)

# an exception that carries a chain and a note through a native call
def chained():
    try:
        {}[1]
    except KeyError as e:
        try:
            abs('x')
        except TypeError as e2:
            e2.add_note('note')
            raise
for _ in range(3):
    try: chained()
    except TypeError as e:
        print(type(e.__context__).__name__, e.__notes__, [l for _, l in lines(e)])

# natives that raise from Python callbacks: the exception passes through the call
def boom(x): raise ZeroDivisionError('boom %s' % (type(x).__name__,))
for _ in range(3):
    for call in (lambda: sorted([2, 1], key=boom), lambda: list(map(boom, [1])), lambda: max([1, 2], key=boom),
                 lambda: min(1, 2, key=boom), lambda: sum(boom(x) for x in [1]), lambda: any(boom(x) for x in [1]),
                 lambda: [1, 2].sort(key=boom), lambda: {}.setdefault(boom, 1), lambda: set([1]).add(type('K', (), {'__hash__': boom})())):
        try: call()
        except ZeroDivisionError as e: print('zde', e, len(lines(e)))
        except TypeError as e: print('te', e)

# KeyboardInterrupt, SystemExit, StopIteration and GeneratorExit from natives
def stop(it): return next(it)
for _ in range(3):
    try: stop(iter(()))
    except StopIteration as e: print('stopiteration', e.value)
def gen_next():
    g = iter([1])
    yield next(g)
    yield next(g)
try: list(gen_next())
except RuntimeError as e: print(type(e).__name__, e)
def ex(): raise SystemExit(3)
for _ in range(2):
    try: sorted([1, 2], key=lambda x: ex())
    except SystemExit as e: print('systemexit', e.code)
def kb(x): raise KeyboardInterrupt
for _ in range(2):
    try: sorted([1, 2], key=kb)
    except KeyboardInterrupt: print('kbint')
print('done')
`)
}

// TestEvalFastNativeReentrySameAsCPython has C functions run Python code that
// calls the same site, deepens the stack, collects garbage, changes the
// frame's locals or switches threads, while the call from evalFast is open.
func TestEvalFastNativeReentrySameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, gc, threading, weakref, time

# recursion through a native call site: sorted(key=...) calls the function that sorts
def rec(n):
    if n == 0:
        return [0]
    return sorted([n], key=lambda x: len(rec(n - 1)))
for _ in range(3):
    print(len(rec(30)))

# a native that runs Python code that raises past the recursion limit
def deep(n):
    return len(sorted([1], key=lambda x: deep(n + 1)))
for _ in range(2):
    try: deep(0)
    except RecursionError as e: print('RecursionError')

# gc and weakrefs while a call is open
class Obj:
    def __init__(self): self.alive = True
    def __del__(self): dels.append(1)
dels = []
def collect(x):
    gc.collect()
    return x
def gc_inside():
    o = Obj()
    r = weakref.ref(o)
    out = sorted([2, 1], key=collect)
    del o
    gc.collect()
    return out, r() is None
for _ in range(3):
    dels.clear()
    print(gc_inside())

# f_locals and tracing helpers while a call is open
def locals_inside():
    x = 1
    def key(v):
        f = sys._getframe(1)
        return (f.f_locals.get('x'), f.f_lineno - f.f_code.co_firstlineno, f.f_code.co_name)
    return sorted([3, 1, 2], key=lambda v: (key(v)[0], v)), key(0)
for _ in range(3):
    print(locals_inside())

# writing through f_locals during a call from the same frame
def write_locals():
    x = 1
    y = [0]
    def key(v):
        f = sys._getframe(1)
        f.f_locals['x'] = 99
        return v
    sorted([2, 1], key=key)
    return x, y
for _ in range(3):
    print(write_locals())

# the callee mutates the receiver and the arguments of the call that is open
def mutate():
    l = [3, 2, 1]
    def key(v):
        if len(l) > 3: return v
        l.append(0)
        return v
    try:
        l.sort(key=key)
    except ValueError as e:
        print(e)
    return l
for _ in range(3):
    print(mutate())

# threads: a native call that blocks while other threads run the same code
results = []
lock = threading.Lock()
def worker(n):
    acc = 0
    for i in range(2000):
        acc += abs(-i) + len([i]) + max(i, 3)
        if i % 500 == 0:
            time.sleep(0)
    with lock:
        results.append((n, acc))
ts = [threading.Thread(target=worker, args=(n,)) for n in range(4)]
for t in ts: t.start()
for t in ts: t.join()
print(sorted(results))

# a generator suspended inside a call site that a native resumes
def gen():
    for i in range(3):
        yield abs(-i)
g = gen()
print(next(g), list(map(abs, g)))
def feeder():
    x = yield 1
    y = yield abs(x)
    return len(str(y))
f = feeder(); next(f)
print(f.send(-5))
try: f.send('abc')
except StopIteration as e: print('stop', e.value)

# the call site is the last instruction before a return and before a jump back
def tail(x): return abs(x)
def loop_tail(n):
    for i in range(n):
        abs(i)
    return abs(-n)
print([tail(-i) for i in range(5)], loop_tail(10))
`)
}

// TestEvalFastNativeFramesSameAsCPython checks the frames of the callers that
// the call leaves behind: tracebacks through inline frames, locals after a
// failed call, and the line numbers that sys._getframe and f_lineno report
// from inside a native call.
func TestEvalFastNativeFramesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, traceback

def where():
    f = sys._getframe(1)
    return f.f_lineno - f.f_code.co_firstlineno
def callsite(l):
    a = abs(-1)
    b = [where() for _ in range(1)]
    c = l.index(
        0)
    return a, b, c
for _ in range(3):
    try: callsite([1])
    except ValueError as e:
        print([(f.name, f.lineno - 1) for f in traceback.extract_tb(e.__traceback__)][-1][0], e)

def after_fail(l):
    x = 1
    try:
        y = l.pop()
    except IndexError:
        y = 'caught'
    return x, y
print([after_fail([]) for _ in range(4)], [after_fail([5]) for _ in range(4)])

def kw_and_plain(l):
    out = []
    for i in range(4):
        try:
            out.append(l.pop())
            out.append(int(str(i)))
            out.append(sorted([i, 0]))
        except Exception as e:
            out.append(type(e).__name__)
    return out
print(kw_and_plain([1, 2]), kw_and_plain([1, 2, 3, 4, 5]))

# the traceback is the same with the call in a frame entered by a simple call
def inner(x): return abs(x)
def middle(x): return inner(x)
def outer(x): return middle(x)
for _ in range(3):
    try: outer('s')
    except TypeError as e:
        print([(f.name, f.lineno - f.lineno + 1) for f in traceback.extract_tb(e.__traceback__)], len(traceback.extract_tb(e.__traceback__)))
print(sys.version_info[:2] >= (3, 14))
`)
}
