package vm

import "testing"

// The tests of this file are reductions of what packages of PyPI do.

// The frame of an await or a yield from has the position of the whole
// expression, not that of its operand.
func TestAwaitPosition(t *testing.T) {
	checkSameAsCPython(t, `
import asyncio, traceback
class A:
    async def f(self, *a): raise ValueError
    async def g(self):
        await self.f(
            1,
            2,
            3, 4,
            5)
    async def h(self):
        x = await self.f(1) + 1
    async def j(self):
        return [await self.f(k) for k in range(3)]
    async def k(self):
        async for x in self.ag(
            1, 2): pass
    async def ag(self, *a):
        yield 1
        raise ValueError
    async def m(self):
        return (await self.f(1)).x
    async def n(self):
        async with self.cm(
            1) as x: pass
    def cm(self, *a): return self
    async def __aenter__(self): raise KeyError
    async def __aexit__(self, *a): pass
    async def o(self):
        await (
            3)
    def y(self):
        yield from self.z(1,
               2)
    def z(self, *a):
        yield 1; 1/0
    def w(self):
        x = 1, (yield from
            5)
def show(n, e):
    for f in traceback.extract_tb(e.__traceback__):
        if 'asyncio' not in f.filename: print(n, f.name, f.lineno, f.end_lineno, f.colno, f.end_colno)
for n in 'ghjkmno':
    try: asyncio.run(getattr(A(), n)())
    except Exception as e: show(n, e)
for n in 'yw':
    try: list(getattr(A(), n)())
    except Exception as e: show(n, e)
`)
}

// A NUL character in a docstring is a character like others when the common
// indentation of its lines is searched.
func TestDocstringWithNUL(t *testing.T) {
	checkSameAsCPython(t, `
for doc in ('a\n    b\n\0\n    c', 'a\n    b\n    \0\n      c', 'a\n  \0', '\0\n  b', '  a\0\n    b\0\n  \0c', 'a\n    b\n\0', ' \0', 'a\n  b\n \0\t c'):
    ns = {}
    exec('def f():\n    """' + doc.replace('\0', '\\0') + '"""', ns)
    print(ascii(ns['f'].__doc__))
`)
}

// types.__all__ has the order of the dict of _types.
func TestTypesAll(t *testing.T) {
	checkSameAsCPython(t, `
import types, _types
print(types.__all__)
print([n for n in vars(_types) if n[0] != '_'])
`)
}

// co_varnames has the names in the order in which the code first uses them:
// those that the right-hand side of an unpacking assignment binds come
// before its targets.
func TestVarnamesOfTupleAssignment(t *testing.T) {
	checkSameAsCPython(t, `
def f(p, k):
    e = 1
    r, s = [e for _ in range(k)], 1
    w = [z for z in p]; [q, *m] = [n := 1, 2]; (a.b, c) = (lambda: d), (x := 2)
    for i, j in [y for y in p]: pass
    g, h = h2, g2 = (o for o in p), {t: u for t, u in p}
    a1, b1 = p[0], (c1 := 3)
    with (d1 := p) as (e1, f1): pass
def g(a):
    b, c = c1(d := 1), (e := 2)
    l, m, n = (o := 1), 2, (p := 3)
    q, r, s = (t := 1), a, 5
    u, v = a, 5
    return [(w, x) for w, x in a]
def h(p):
    a, b = [x for x in p], p
    b, a = a, b
    c, d = (y := 1), y
    e, e = (z := 1), 2
    return locals()
def k():
    a, b = c, 1
    d, e, a = 1, f, 2
    c = f = 0
def i(p):
    return [(a, b, c, (d := 1)) for a in p for b, c in [(1, a)]]
class C:
    def j(self, __p):
        __a, __b = (__c := 1), [__d for __d in __p]
        return locals()
for fn in f, g, h, i, k, C.j: print(fn.__code__.co_varnames)
print(h([1, 2])); print(i([1, 2])); print(C().j([3])['_C__b'])
a, b = [v for v in range(3)], (vv := 3); print(a, b, vv)
class D: a, b = [v for v in range(3)], (vv := 3); print(a, b, vv)
print([k for k in vars(D) if k[0] != '_'])
`)
}

// A queue of memoryviews, as tornado's streams have, keeps the buffers under
// them from being resized.
func TestResizeWithViewInDeque(t *testing.T) {
	checkSameAsCPython(t, `
import collections
def resize(data, name):
    try: data += b'!'; print(name, 'resized')
    except BufferError as e: print(name, e)
class Buffers:
    def __init__(self, *a): self.q = collections.deque(*a)
    def append(self, data): self.q.append((True, memoryview(data)))
class Queue(collections.deque): pass
def run(n, make, wrap):
    a = bytearray(b'a' * 20)
    q = make()
    for i in range(n): q.append(None)
    q.append(wrap(memoryview(a)))
    if n: q.rotate(1)
    resize(a, (n, make.__name__, 'in the queue'))
    x = q.popleft() if n else q.pop()
    x = x[-1] if type(x) is tuple else x
    resize(a, (n, make.__name__, 'popped'))
    print(bytes(x[:3])); x.release()
    resize(a, (n, make.__name__, 'released'))
for make in collections.deque, Queue, list:
    if make is list: run(0, make, lambda v: v); continue
    for n in 0, 1, 70, 130:
        run(n, make, lambda v: v); run(n, make, lambda v: (1, v))
b = Buffers(); a = bytearray(b'a' * 20); b.append(a); resize(a, 'attribute')
b.q[0][1].release(); resize(a, 'attribute released'); print(a)
`)
}
