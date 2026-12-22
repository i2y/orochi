package vm

import "testing"

// Differential tests of the built-in types, functions and generators against
// CPython 3.15, for the cases that CPython's own test suite covers.

// TestBuiltinsNotADict covers a __builtins__ that is no dict: the frame and
// the function keep it, and each lookup of a builtin reads it.
func TestBuiltinsNotADict(t *testing.T) {
	checkSameAsCPython(t, `
import types

class Missing(dict):
    def __missing__(self, key):
        print('missing', key)
        return 7

programs = [
    ('zz', 'eval'), ('zz', 'exec'), ('import foo.bar', 'exec'), ('from foo import bar', 'exec'),
    ('class A: pass', 'exec'), ('def f(): return zz\nf()', 'exec'), ('(lambda: 0).__builtins__', 'eval'),
    ('x.__reduce__()', 'eval'), ('__import__("sys")', 'eval'), ('[zz for i in (1, 2)]', 'eval'),
]
hooks = {'zz': 1, '__import__': lambda *a: a[0], '__build_class__': lambda *a: a[1], 'iter': 5}
for b in (123, None, 1.5, 10**30, 'abc', [], {}, types, Missing(), frozendict(zz=3),
          types.MappingProxyType({}), types.MappingProxyType(hooks), hooks):
    for source, mode in programs:
        ns = {'__builtins__': b, 'x': iter([1])}
        try:
            r = eval(compile(source, 'test', mode), ns)
            r = r if not isinstance(r, dict) else type(r)
            print(type(b).__name__, source.encode(), repr(r)[:60], ns.get('foo'), ns.get('A'))
        except Exception as e:
            print(type(b).__name__, source.encode(), type(e).__name__, e)

# A function keeps the mapping, and sees its later changes.
d = {'zz': 9}
f = types.FunctionType((lambda: zz).__code__, {'__builtins__': types.MappingProxyType(d)})
for i in range(3):
    d['zz'] = i
    print(f(), f.__builtins__)
del d['zz']
try:
    f()
except NameError as e:
    print(e)
`)
}

// TestNoneComparisonMethods covers the comparison methods of None, which are
// NoneType's own.
func TestNoneComparisonMethods(t *testing.T) {
	checkSameAsCPython(t, `
for name in '__eq__', '__ne__', '__lt__', '__le__', '__gt__', '__ge__':
    m = getattr(None, name)
    print(name, [m(x) for x in (None, 0, 'abc')], name in type(None).__dict__, m.__self__, m.__objclass__)
print(sorted(type(None).__dict__))

# The same through object's methods and the operators.
class E:
    def __eq__(self, other): return 'E.__eq__', other
    def __lt__(self, other): return 'E.__lt__', other
for x in None, 0, 'a', 1.5, [], type(None):
    print(x, object.__eq__(None, x), object.__ne__(None, x), object.__lt__(None, x), object.__ne__(x, None))
    print(None == x, None != x, x == None, x != None, [None] == [x], (None,) != (x,), [x].count(None))
print(None == E(), E() == None, None > E(), E() < None)
for f in lambda: None < None, lambda: None >= 1, lambda: sorted([None, None]), lambda: 'a' <= None:
    try:
        f()
    except TypeError as e:
        print(e)
`)
}

// TestTypeNameAndDocAsUTF8 covers the names and the docstrings of classes
// that have no UTF-8 form, are empty or hold a null character.
func TestTypeNameAndDocAsUTF8(t *testing.T) {
	checkSameAsCPython(t, `
def show(f, *args):
    try:
        print(ascii(f(*args)))
    except Exception as e:
        print(type(e).__name__, e)

names = '', 'A', '\xc4', '\U0001f40d', 'B.A', '42', 'A\0B', 'A\udcdcB', b'A', None
for name in names:
    show(type, name, (), {})
    show(lambda: type(name, (), {}).__qualname__)
    C = type('C', (), {})
    show(setattr, C, '__name__', name)
    show(lambda: (C.__name__, C.__qualname__, C))
E = type('', (), {})
show(lambda: E() + 1)
for doc in 'x', '\xc4', 'x\0y', 'x\udcdcy', b'x', 42, None:
    show(lambda: type('A', (), {'__doc__': doc}).__doc__)
    A = type('A', (), {})
    show(setattr, A, '__doc__', doc)
    show(lambda: A.__doc__)
`)
}

// TestTopLevelAwait covers await in code compiled with
// PyCF_ALLOW_TOP_LEVEL_AWAIT, and the errors of await and yield in every place
// where they are not allowed.
func TestTopLevelAwait(t *testing.T) {
	checkSameAsCPython(t, `
import ast, types
f = ast.PyCF_ALLOW_TOP_LEVEL_AWAIT
samples = [
    'a = await sleep(0, result=1)', 'await x', 'a = [await sleep(0, x) async for x in arange(2)][1]',
    'a = [await sleep(0, 1) for _ in [0]][0]', 'a = {await sleep(0, 1) for _ in [0]}.pop()',
    'a = {0: await sleep(0, 1) for _ in [0]}[0]', 'a = (lambda x=[await sleep(0, 1) for _ in [0]]: x)()[0]',
    'a = await sleep(0, 1) if await sleep(0, 1) else 0', 'x: int = await sleep(0, 3); a = x',
    'assert not await sleep(0); a = 1', 'async for x in arange(3): a = x', 'def f(): await x',
    'async def f(): return await x\na = f', 'class A: await x', 'class A:\n  a = [await x for y in z]',
    'def f(): [await x for y in z]', 'lambda: await x', 'a = (await sleep(0, i) for i in (1, 2))',
    'def f(a=await sleep(0, 5)): return a\na = f()', '@(await sleep(0, lambda f: 6))\ndef a(): pass',
    'yield 1', 'yield from x', 'async def f(): yield from x', 'await x; yield 1',
]
async def sleep(delay, result=None): return result
async def arange(n):
    for i in range(n): yield i
for flags in (0, f):
    for mode in ('exec', 'single', 'eval'):
        for s in samples:
            for tree in (0, ast.PyCF_ONLY_AST):
                try:
                    c = compile(s, '?', mode, flags=flags | tree)
                    if tree:
                        c = compile(c, '?', mode, flags=flags)
                except SyntaxError as e:
                    print(flags, mode, s.encode(), e, e.offset, e.end_offset)
                    continue
                ns = {'sleep': sleep, 'arange': arange}
                try:
                    r = eval(c, ns)
                    if isinstance(r, types.CoroutineType): r.send(None)
                except StopIteration: pass
                except NameError as e: print(e)
                a = ns.get('a')
                print(flags, mode, s.encode(), c.co_flags, a if isinstance(a, (int, list)) else type(a))
`)
}

// TestSuperMethodOfAClass covers super().name(...) where the object is a
// class: a function that super() finds there is not bound to the class.
func TestSuperMethodOfAClass(t *testing.T) {
	checkSameAsCPython(t, `
import enum

class A:
    def __new__(cls, v): return v
    def f(self): return self
    @classmethod
    def c(cls): return cls
    @staticmethod
    def s(*a): return a
class B(A): pass
# __new__ as a plain function in the dict of the class: super().__new__ is
# the function, not a method.
B.__new__ = A.__new__
class C(B):
    def __new__(cls, v): return super().__new__(cls, v)
    def g(self): return super().f(), super().c(), super().s(self), super().f, super().s
    @classmethod
    def h(cls): return super().f(cls), super().c(), super().s(cls), super().f, super().c
    @classmethod
    def bad(cls): return super().f()
class G(C):
    def __getattr__(self, name): return name
    def g(self): return super().f(), super().c(), super().s(self), super().f, super().s
class M(type):
    def f(cls): return cls
class N(M):
    def g(cls): return super().f(), super().mro()
class D(metaclass=N): pass
for i in range(3):
    print(C(1), C.h()[:3] == (C, C, (C,)), D.g())
    for K in C, G:
        o = object.__new__(K)
        r = o.g()
        print(r[0] is o, r[1], r[2] == (o,), type(r[3]), type(r[4]))
    try:
        C.bad()
    except TypeError as e:
        print(e)
for E in enum.Enum, enum.IntEnum, enum.Flag, enum.IntFlag, enum.StrEnum:
    try:
        class BadSuper(E):
            def __new__(cls, value):
                return super().__new__(cls, value)
            failed = 1
    except Exception as e:
        print(type(e).__name__, e, type(e.__context__))
`)
}

// TestAsyncComprehensionStopAsyncIteration covers a StopAsyncIteration that
// the target, a condition or the element of an asynchronous comprehension
// raises: only that of __anext__ ends the iteration.
func TestAsyncComprehensionStopAsyncIteration(t *testing.T) {
	checkSameAsCPython(t, `
import types
class Target:
    def __init__(self, exc): self.exc = exc
    def __setitem__(self, key, value): raise self.exc
class BadIter:
    def __iter__(self): raise StopAsyncIteration(42)
class Item:
    def __bool__(self): raise StopAsyncIteration('bool')
    def __hash__(self): raise StopAsyncIteration('hash')
    def __call__(self): raise StopAsyncIteration('call')
async def source(*items):
    for i in items:
        yield i
async def one(x): return x
class Ends:
    'An asynchronous iterator that ends in __anext__ or in its await.'
    def __init__(self, how): self.how = how; self.n = 0
    def __aiter__(self): return self
    def __anext__(self):
        self.n += 1
        if self.n > 2 and self.how == 'anext': raise StopAsyncIteration
        return self.get()
    async def get(self):
        if self.n > 2: raise StopAsyncIteration
        return self.n
def run(coro):
    try:
        coro.send(None)
    except StopIteration as e:
        return e.value
    except BaseException as e:
        c = e.__cause__
        return type(e).__name__, e.args, type(c).__name__, c and c.args
stop = StopAsyncIteration(1)
async def a1(): return [0 async for Target(stop)[0] in source(1, 2)]
async def a2(): return {0 async for Target(ValueError(3))[0] in source(1, 2)}
async def a3(): return [0 async for i, j in source(BadIter())]
async def a4(): return [0 async for i in source(1, Item()) if i]
async def a5(): return {i async for i in source(1, Item())}
async def a6(): return {i: 1 async for i in source(1, Item())}
async def a7(): return [i() async for i in source(int, Item())]
async def a8(): return [j async for i in source(1, 2) async for j in source(i, i)]
async def a9(): return [j async for i in source(1, 2) for j in BadIter()]
async def b1(): return [x async for i in source((0 async for Target(stop)[0] in source(1))) async for x in i]
async def b2(): return [await one(i) async for i in Ends('anext')], [i async for i in Ends('await')]
async def b3(): return [x async for i in Ends('await') async for x in Ends('anext')]
async def b4():
    r = []
    async for i in source(1, 2):
        r.append([i async for i in source(3, 4) if i > r.__len__()])
    return r
async def b5():
    try:
        return [i() async for i in source(int, Item())]
    except StopAsyncIteration as e:
        return 'caught', e.args
async def b6(): return [i() async for i in source(int, Item())], [i() async for i in source(int, Item())]
for f in a1, a2, a3, a4, a5, a6, a7, a8, a9, b1, b2, b3, b4, b5, b6:
    for i in range(2):
        print(f.__name__, run(f()))
`)
}

// TestMarshalLoadReadinto covers marshal.load of an object with readinto(),
// which it calls with a memoryview of its buffer.
func TestMarshalLoadReadinto(t *testing.T) {
	checkSameAsCPython(t, `
import marshal,io,sys
class BadReader(io.BytesIO):
    k=10**6
    def readinto(self, buf):
        n = super().readinto(buf)
        if n is not None and n > 4:
            n += self.k
        return n
for k in 1,10**6,-1,-3:
  BadReader.k=k
  for value in (1.0, 1j, b'0123456789', '0123456789','\xe9'*10,(1,2.5),10**30,{1:2.5}):
    try: print(marshal.load(BadReader(marshal.dumps(value))))
    except Exception as e: print(type(e).__name__, e)
class R:
    def __init__(self, data, ret=None): self.f = io.BytesIO(data); self.ret = ret; self.views = []
    def read(self, n=-1): return self.f.read(n)
    def readinto(self, buf):
        self.views.append((buf.format, buf.readonly, buf.itemsize, buf.ndim, buf.contiguous, len(buf)))
        n = self.f.readinto(buf)
        return n if self.ret is None else self.ret(n)
data = marshal.dumps((1, 2.5, 'abc', b'defg', 10**40, {'k': [None, 'long' * 100]}))
r = R(data)
v = marshal.load(r)
print(v, r.views)
for ret in (lambda n: None), (lambda n: 'x'), (lambda n: 1.5), (lambda n: 10**30), (lambda n: 1/0), (lambda n: True), (lambda n: n - 1):
    try: print(marshal.load(R(data, ret)))
    except Exception as e: print(type(e).__name__, e)
class NoReadinto:
    def read(self, n): return b''
class ReadNone: read = None
class ReadintoNone(NoReadinto): readinto = 5
for f in NoReadinto(), io.BytesIO(b''), io.StringIO(''), 5, ReadNone(), ReadintoNone():
    try: print(marshal.load(f))
    except Exception as e: print(type(e).__name__, e)
for cut in range(0, len(data), 7):
    try: print(marshal.load(io.BytesIO(data[:cut])))
    except Exception as e: print(type(e).__name__, e)
`)
}

// TestNamedEscapeImportsUnicodedata covers the \N escape in a string literal,
// which imports unicodedata, and its SyntaxError when the import fails.
func TestNamedEscapeImportsUnicodedata(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def run(s):
    try: print(ascii(eval(s)))
    except Exception as e: print(type(e).__name__, ascii(e.args), type(e.__context__))
print('unicodedata' in sys.modules)
run(r"'\x41\u0042'")
print('unicodedata' in sys.modules)
sys.modules['unicodedata'] = None
for s in r"'\N{SOFT HYPHEN}'", r"f'\N{SOFT HYPHEN}'", r"'\N'", r"'a' '\N{x}'", r"b'\N{x}'", r"r'\N{x}'", r"t'\N{BULLET}'":
    run(s)
del sys.modules['unicodedata']
run(r"'\N{SOFT HYPHEN}'")
print('unicodedata' in sys.modules)
sys.modules['unicodedata'] = None
run(r"'\N{BULLET}' '\N{none}'")
run(r"'\N{BULLET}'")
`)
}

// TestForLocations covers the locations of GET_ITER, FOR_ITER and GET_AITER,
// the iterator expression, in tracebacks and in the line events of for
// statements of several lines.
func TestForLocations(t *testing.T) {
	checkSameAsCPython(t, `
import traceback
class BrokenIter:
    def __init__(self, init_raises=False, next_raises=False, iter_raises=False):
        if init_raises: 1/0
        self.next_raises=next_raises; self.iter_raises=iter_raises
    def __next__(self):
        if self.next_raises: 1/0
    def __iter__(self):
        if self.iter_raises: 1/0
        return self
def a():
    for x in BrokenIter(init_raises=True):
        pass
def b():
    for x in BrokenIter(next_raises=True):
        pass
def c():
    for x in BrokenIter(iter_raises=True):
        pass
def d():
    return [x for x in BrokenIter(next_raises=True)]
def e():
    return [x for x in BrokenIter(iter_raises=True)]
def f():
    return list(x for x in BrokenIter(next_raises=True))
def g():
    return {y for x in (1,)
        for y in BrokenIter(next_raises=True)}
def h():
    for x in [1, 2]: pass
    for x, y in BrokenIter(): pass
def i():
    return next(x for x in
       BrokenIter(next_raises=True))
def j():
    a, *b = BrokenIter(next_raises=True)
def k():
    return [*BrokenIter(next_raises=True)]
def l():
    return any(x for x in
         BrokenIter(next_raises=True) if x)
for fn in a,b,c,d,e,f,g,h,i,j,k,l:
    for n in range(2):
        try: fn()
        except Exception as e_:
            t=traceback.extract_tb(e_.__traceback__)[1:]
            print(fn.__name__,[(z.name,z.lineno-fn.__code__.co_firstlineno,z.end_lineno-z.lineno,z.colno,z.end_colno) for z in t])
import sys
def lines(src):
    ev = []
    code = compile(src, 'loop', 'exec')
    def tr(frame, event, arg):
        if frame.f_code.co_filename == 'loop':
            ev.append((event, frame.f_lineno))
            return tr
    old = sys.gettrace()
    sys.settrace(tr)
    try:
        exec(code, {})
    except Exception as e:
        ev.append(type(e).__name__)
    finally:
        sys.settrace(old)
    print(src.encode(), ev)
for src in ('for x in (1, 2): pass', 'for x in (1, 2):\n  pass', 'for x in (\n 1,\n 2):\n  pass\nelse:\n  y = 1',
            'for (\n x) in (1, 2):\n  y = x', 'for x \\\n in \\\n (1, 2): y = x', 'for (x,\n  y) in (\n (1, 2),\n (3, 4)):\n  pass',
            'for x in (1, 2):\n  if x: continue\n  break', 'for x in 5:\n  pass', 'for x in\\\n 5:\n  pass',
            'r = {}\nfor r[0] \\\n in (1, 2):\n  pass', 'for x in ():\n  pass\nz = 1',
            'def f():\n  for (\n    x) in (\n    1,):\n    y = x\n  return y\nf()'):
    lines(src)
async def an():
    async for x in BrokenIter(): pass
async def ao():
    async for x in (
        5): pass
for fn in an, ao:
    try: fn().send(None)
    except TypeError as e_:
        print(e_, [(z.name, z.lineno - fn.__code__.co_firstlineno, z.end_lineno-z.lineno, z.colno, z.end_colno) for z in traceback.extract_tb(e_.__traceback__)[1:]])
`)
}

// TestPositionalOnlyErrorQualname covers a __qualname__ that a keyword's
// __eq__ replaces while the error of positional-only arguments passed by
// keyword is made.
func TestPositionalOnlyErrorQualname(t *testing.T) {
	checkSameAsCPython(t, `
class Qualname(str): pass
def target(x, /): pass
target.__qualname__ = Qualname('original_qualname')
class Keyword(str):
    __hash__ = str.__hash__
    def __eq__(self, other):
        target.__qualname__ = 'new_qualname'
        return True
try: target(**{Keyword('x'): 1})
except TypeError as e: print(e)
`)
}

// TestNoneTypeClassPattern covers class patterns with NoneType, which takes no
// positional sub-patterns.
func TestNoneTypeClassPattern(t *testing.T) {
	checkSameAsCPython(t, `
NoneType = type(None)
def m(v):
    match v:
        case NoneType(x): return x
        case _: return 'no'
for v in (None, 1):
    try: print(m(v))
    except TypeError as e: print(type(e).__name__, e)
match None:
    case NoneType(): print('ok')
`)
}

// TestThreadLocalAttributeNames covers __setattr__, __delattr__ and
// __getattribute__ of a _thread._local, and of other types, with names that
// are not str.
func TestThreadLocalAttributeNames(t *testing.T) {
	checkSameAsCPython(t, `
import _thread, types, weakref, decimal
class Loop(_thread._local): attr = 1
class NameCompareTrue:
    def __eq__(self, other): return True
class NameCompareFalse:
    def __eq__(self, other): return False
class NameCompareRaises:
    def __eq__(self, other): 1/0
class S(str): pass
for name in NameCompareTrue(), NameCompareFalse(), NameCompareRaises(), 5, None, S('attr'), S('__dict__'), '__dict__':
    for op in (lambda: Loop().__setattr__(name, 2), lambda: Loop().__delattr__(name), lambda: Loop().__getattribute__(name),
               lambda: setattr(Loop(), name, 1), lambda: getattr(Loop(), name), lambda: object().__setattr__(name, 1), lambda: object().__getattribute__(name), lambda: type.__setattr__(Loop, name, 1),
               lambda: type.__getattribute__(Loop, name), lambda: types.ModuleType('m').__getattribute__(name), lambda: super(Loop, Loop()).__getattribute__(name), lambda: types.SimpleNamespace().__setattr__(name, 1),
               lambda: weakref.proxy(Loop).__setattr__(name, 1), lambda: list[int].__getattribute__(name), lambda: decimal.Context().__setattr__(name, 1), lambda: decimal.Context().__getattribute__(name),
               lambda: (lambda: 0).__setattr__(name, 1), lambda: ValueError().__setattr__(name, 1), lambda: [].append.__getattribute__(name), lambda: types.MethodType(len, []).__getattribute__(name)):
        try: r = op()
        except Exception as e: print(type(name).__name__, type(e).__name__, str(e).split(' at 0x')[0])
        else: print(type(name).__name__, type(r).__name__)

# _local itself looks the name up in the dict of the thread; a subclass and
# the two setters do not.
class HashedCompareFalse(NameCompareFalse): __hash__ = object.__hash__
class InitRaises(_thread._local):
    n = 0
    def __init__(self):
        InitRaises.n += 1
        if InitRaises.n > 1: raise OSError('init')
def ops(l, names):
    for name in names:
        for f in _thread._local.__getattribute__, lambda l, name: _thread._local.__setattr__(l, name, 1), _thread._local.__delattr__:
            try: r = f(l, name)
            except Exception as e: print(type(l).__name__, type(name).__name__, type(e).__name__, str(e).split(' at 0x')[0])
            else: print(type(l).__name__, type(name).__name__, r)
names = NameCompareTrue(), NameCompareFalse(), HashedCompareFalse(), NameCompareRaises(), [], 5, (1,)
for l in _thread._local(), Loop():
    l.__dict__[5] = 'five'
    ops(l, names)
l = InitRaises()
done = _thread.allocate_lock()
done.acquire()
def other():
    try: ops(l, names)
    finally: done.release()
_thread.start_new_thread(other, ())
done.acquire()
`)
}

// TestDecimalTypesOfTheCollector covers Py_TPFLAGS_HAVE_GC of the types of
// _decimal.
func TestDecimalTypesOfTheCollector(t *testing.T) {
	checkSameAsCPython(t, `
import decimal, gc
class D(decimal.Decimal): pass
print(gc.is_tracked(decimal.Decimal(1)), gc.is_tracked(decimal.Context()), gc.is_tracked((decimal.Decimal(1),)), bool(decimal.Decimal.__flags__ & 1 << 14))
for t in decimal.Decimal, decimal.Context, type(decimal.localcontext()), type(decimal.Context().flags), D:
    print(t.__name__, bool(t.__flags__ & 1 << 14))
# The objects that the traversals visit.
class C(decimal.Context): pass
for o in decimal.Decimal(1), D(1), decimal.Context(), C(), decimal.localcontext(), decimal.Context().flags:
    print(type(o).__name__, [r if isinstance(r, type) else type(r) for r in gc.get_referents(o)])
`)
}

// TestStringLiteralEscapePositions covers the positions in the errors for
// escapes of a string literal with characters that are not ASCII, which the
// parser counts in the form in which it decodes them.
func TestStringLiteralEscapePositions(t *testing.T) {
	checkSameAsCPython(t, `
import warnings
for s in [r"'é\x1'", r"'é\u12'", r"'é\UFFFFFFFF'", r"'éa\N{é}'", r"'é\N{NOPE é}x'", r"'é\N'", r"'\é\x1'", r"'\\é\xg'",
          r"'é\q'", r"'\q'", r"'aé\q\w'", "'''é\n\\q'''", "'''é\n é\\q'''", r"'é\400'", r"'\477é'", r"f'é\q{1}'", r"f'é\x1{1}'",
          r"f'{1}é\x1'", r"'€\x1'", r"'😀\x1'", r"'😀\q'", r"'é' '\x1'", r"f'é\{1}'", r"'\é'", "'é\\\né\\x'", r"'é\n\\é\t'", r"'\é\é\\'"]:
    for action in 'ignore', 'error', 'always':
        with warnings.catch_warnings(record=action == 'always') as w:
            warnings.simplefilter(action)
            try: print(ascii(s), action, ascii(eval(s)))
            except SyntaxError as e: print(ascii(s), action, ascii(e.msg), e.lineno, e.offset, e.end_lineno, e.end_offset, ascii(e.text))
            if w: print([(str(x.message), x.lineno) for x in w])
`)
}

// TestGeneratorDroppedAtYieldInExcept covers generators that are dropped at a
// yield where their frame has a frame object, in an except block for
// example: they are closed and freed.
func TestGeneratorDroppedAtYieldInExcept(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref
class O: pass
def mk(kind):
    o = O()
    def g_as():
        x = o
        try: raise ValueError
        except ValueError as e: yield 1
    def g_ex():
        x = o
        try: raise ValueError
        except ValueError: yield 1
    def g_for():
        x = o
        for i in range(3):
            try: int('x')
            except ValueError: yield i
    def g_try():
        x = o
        try: yield 1
        finally: print('fin')
    def g_with():
        x = o
        try: raise ValueError
        except ValueError:
            try: yield 1
            finally: print('fin2')
    def g_plain():
        x = o; yield 1
    def g_saved():
        x = o
        try: raise ValueError
        except ValueError as e: err = e
        yield 1
    def g_saved_try():
        x = o; err = None
        try: raise ValueError
        except ValueError as e: err = e
        try: yield 1
        finally: print('fin3')
    def g_frame():
        import sys
        f = sys._getframe(); x = o
        try: yield 1
        finally: print('fin4')
    def g_exg():
        x = o
        try: raise ExceptionGroup('', [ValueError()])
        except* ValueError: yield 1
    def g_deleg():
        yield from g_ex()
    async def ag():
        x = o
        try: raise ValueError
        except ValueError: yield 1
    return locals()[kind], weakref.ref(o)
for k in 'g_plain g_try g_as g_ex g_for g_with g_saved g_saved_try g_frame g_exg g_deleg'.split():
    f, w = mk(k)
    def use():
        for v in f(): break
    use(); del use
    f = None
    for _ in range(3): gc.collect()
    print(k, w() is None)
def abandoned():
    n = 0
    f, w = mk('g_ex'); g = f(); next(g); fr = g.gi_frame; del f, g; gc.collect(); gc.collect()
    print('frame alive', w() is None, fr.f_code.co_name, fr.f_lineno, fr.f_generator, sorted(fr.f_locals))
abandoned()
print('end')
`)
}

// TestGeneratorWithFrameObject covers every way to resume and to inspect a
// generator, a coroutine and an async generator whose frame has a frame
// object, and frame objects that outlive their generators.
func TestGeneratorWithFrameObject(t *testing.T) {
	checkSameAsCPython(t, `
import gc, sys, weakref, traceback, inspect, asyncio, contextlib
class O: pass
def collect():
    for _ in range(4): gc.collect()
def g(o=None, log=None):
    n = 0
    while True:
        try: int('x')
        except ValueError as e:
            try: got = yield n, sys.exc_info()[0].__name__
            except KeyError as k: got = 'KE ' + type(k.__context__).__name__
            finally:
                if log is not None: log.append(n)
        n += 1 if got is None else 10
        if n > 40: return 'ret'
# all ways to resume a generator with a frame object
a = g(); print([next(a) for _ in range(4)], a.send(5), a.throw(KeyError('z')), a.gi_frame.f_lineno, a.gi_frame.f_generator is a, a.gi_running, a.gi_suspended)
print([x for x in a], a.gi_frame, a.gi_code.co_name, repr(a)[:19])
def d(*x): r = yield from g(*x); yield r
a = d(); print([next(a) for _ in range(3)], a.send(5), a.throw(KeyError()), inspect.getgeneratorlocals(a.gi_yieldfrom)['n']); print(list(a))
a = d(); next(a); a.close(); print(a.gi_frame)
# frames that outlive the generator
log = []; a = g(None, log); next(a); f = a.gi_frame; print(f.f_generator is a, f.f_back)
del a; collect(); print(log, f.f_generator, f.f_locals.get('n'), f.f_lineno); f.clear(); print(dict(f.f_locals))
a = g(); next(a); f = a.gi_frame
try: f.clear()
except RuntimeError as e: print(e)
print(next(a), f is a.gi_frame, f.f_locals['n']); f.f_locals['n'] = 30; print(next(a))
def plain(o): x = o; yield 1; yield 2
o = O(); w = weakref.ref(o); a = plain(o); next(a); f = a.gi_frame; del a, o; collect(); print(f.f_generator, w() is None, f.f_locals['x'] is w()); f.clear(); collect(); print(w(), dict(f.f_locals))
a = plain(1); f = a.gi_frame; print(f.f_generator is a, f.f_lineno); f.clear(); print(list(a), a.gi_frame)
a = plain(1); f = a.gi_frame; print(next(a), next(a), f.f_generator is a, f.f_locals['o'], list(a), f.f_generator, f.f_locals['o'])
def selfref():
    me = yield
    try: 1/0
    except ZeroDivisionError: yield sys._getframe().f_generator is me
a = selfref(); next(a); print(a.send(a)); a.close(); del a
# running frame inspected from inside; recursion; already executing
def running():
    f = sys._getframe(); yield f.f_generator.gi_running, f.f_generator.gi_frame is f
    try: f.clear()
    except RuntimeError as e: yield str(e)
    try: next(f.f_generator)
    except ValueError as e: yield str(e)
    try: f.f_generator.close()
    except ValueError as e: yield str(e)
print(list(running()))
# tracebacks
def tb():
    try:
        try: raise KeyError('a')
        except KeyError: yield 1; raise IndexError('b')
    finally: yield 2
a = tb(); print(next(a), next(a))
try: next(a)
except IndexError as e: print([(x.name, x.lineno) for x in traceback.extract_tb(e.__traceback__)], type(e.__context__).__name__, [x.lineno for x in traceback.extract_tb(e.__context__.__traceback__)])
# deep unwinding through several suspended frames
def lv(n):
    try: raise ValueError(n)
    except ValueError:
        if n: yield from lv(n - 1)
        else: yield 'deep'; raise OSError
a = lv(5); print(next(a))
try: next(a)
except OSError as e:
    c = 0
    while e: c += 1; e = e.__context__
    print(c)
# coroutines and async generators
class Aw:
    def __await__(s): r = yield 's'; return r
async def co(w):
    try: raise ValueError(1)
    except ValueError as e: x = O(); w.append(weakref.ref(x)); r = await Aw()
    try: raise ValueError(2)
    except ValueError: r2 = await Aw()
    return r, r2
w = []; c = co(w); print(c.send(None), c.cr_frame.f_generator is c, c.cr_suspended, c.send(1))
try: c.send(2)
except StopIteration as e: print(e.value)
c = co(w); c.send(None); del c; collect(); print([x() for x in w[1:]])
async def ag(w):
    for i in range(3):
        try: raise ValueError(i)
        except ValueError: x = O(); w.append(weakref.ref(x)); yield i; await asyncio.sleep(0)
async def main():
    w = []
    print([x async for x in ag(w)])
    async for x in ag(w): break
    collect(); await asyncio.sleep(0); await asyncio.sleep(0); collect(); print(len(w), [x() for x in w])
    async def retry():
        for n in range(3):
            try: raise OSError(n)
            except OSError: await asyncio.sleep(0.001)
        return n
    print(await asyncio.gather(*[retry() for _ in range(5)]))
    t = asyncio.create_task(retry()); await asyncio.sleep(0); print(len(t.get_stack())); print(await t)
asyncio.run(main())
@contextlib.contextmanager
def cm():
    try: yield 1
    except KeyError as e:
        print('handled'); 
with cm(): raise KeyError
# profile and trace while frames detach
ev = []
def tr(f, e, a): ev.append((f.f_code.co_name, e, f.f_lineno)); return tr
sys.settrace(tr); a = tb(); next(a); next(a); sys.settrace(None); a.close(); print(ev)
import copy
print(sys.getsizeof(a) > 0, gc.get_referents(a) != [])
`)
}
