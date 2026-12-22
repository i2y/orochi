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
