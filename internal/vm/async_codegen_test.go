package vm

import "testing"

// TestAsyncComprehensionStopAsyncIterationSameAsCPython: a StopAsyncIteration
// ends an async comprehension only when __anext__ raises it, not when the
// target, a condition or the element does.
func TestAsyncComprehensionStopAsyncIterationSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import asyncio
async def src(n=3):
    for i in range(n): yield i
async def bad(x):
    if x == 1: raise StopAsyncIteration("inner")
    return x
class It:
    def __aiter__(self): return self
    async def __anext__(self): raise StopAsyncIteration
class Raises:
    def __bool__(self): raise StopAsyncIteration("condition")
    def __setitem__(self, k, v): raise StopAsyncIteration("target")
    def __iter__(self): raise StopAsyncIteration("iter")
r = Raises()
async def a(): return [await bad(x) async for x in src()]
async def b(): return [x async for x in src() if r]
async def c(): return {await bad(x): 1 async for x in src()}
async def d(): return {await bad(x) async for x in src()}
async def e(): return [y async for x in src() for y in [await bad(x)]]
async def f(): return [(x, y) async for x in src(2) async for y in src(2)]
async def g(): return [x async for x in It()]
async def h(): return [y async for x in src(2) async for y in It()]
async def i(): return [x async for x in (await bad(z) async for z in src())]
async def j(): return [0 async for r[0] in src()]
async def k(): return [y async for x in src() for y in r]
async def l():
    try: return [await bad(x) async for x in src()]
    except StopAsyncIteration as ex: return "caught", ex.args
async def m():
    out = []
    async for x in src(): out.append(await bad(x))
    else: out.append("else")
    return out
async def main():
    for co in a, b, c, d, e, f, g, h, i, j, k, l, m:
        try: print(co.__name__, await co())
        except BaseException as ex: print(co.__name__, type(ex).__name__, ex.args, repr(ex.__cause__))
asyncio.run(main())
`)
}

// TestAwaitTracebackPositionsSameAsCPython: the entry of a traceback for an
// await, yield from, async for or async with marks the expression that C's
// code generator gives their instructions.
func TestAwaitTracebackPositionsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import traceback
SRC = """
async def bad(*args): raise ValueError("x")
async def agood():
    yield 1
class Await:
    def __await__(self):
        yield 1
        raise ValueError("resumed")
class AIter:
    def __aiter__(self): return self
    async def __anext__(self): raise ValueError("anext")
class NoIter:
    def __aiter__(self): return 1
class With:
    def __init__(self, enter): self.enter = enter
    async def __aenter__(self):
        if self.enter: raise ValueError("enter")
    async def __aexit__(self, *exc): raise ValueError("exit")
class Target:
    def __setitem__(self, k, v): raise ValueError("target")
def gen(*args):
    yield 1
    raise ValueError("gen")
async def a1(): return await bad(1, 2)
async def a2():
    x = (await
         bad(1,
             2))
async def a3(): await Await()
async def a4(): print(1, await bad(1), 2)
async def a5(): await 5
async def a6(): await 1 .real
async def f1():
    async for x in AIter(): pass
async def f2():
    async for x in NoIter(): pass
async def f3():
    async for x in 5: pass
async def f4():
    async for Target()[0] in agood(): pass
async def c1(): return [x async for x in AIter()]
async def c2(): return [x async for x in NoIter()]
async def c3(): return [await bad(x) async for x in agood()]
async def c4(): return [0 async for Target()[0] in agood()]
async def w1():
    async with With(True): pass
async def w2():
    async with With(False) as x: pass
async def w3():
    async with With(False) as x:
        await bad(3)
async def w4():
    async with 5 as x: pass
def y1(): x = yield from gen(1, 2)
def y2(): yield from 5
"""
ns = {}
exec(compile(SRC, "src.py", "exec"), ns)
for name in "a1 a2 a3 a4 a5 a6 f1 f2 f3 f4 c1 c2 c3 c4 w1 w2 w3 w4 y1 y2".split():
    co = ns[name]()
    try:
        co.send(None)
        co.send(None)
    except BaseException as e:
        while e is not None:
            print(name, type(e).__name__, e)
            tb = e.__traceback__
            while tb is not None:
                code = tb.tb_frame.f_code
                print("  ", code.co_name, tb.tb_lineno, list(code.co_positions())[tb.tb_lasti // 2])
                tb = tb.tb_next
            e = e.__context__
`)
}

// TestTopLevelAwaitSameAsCPython: with PyCF_ALLOW_TOP_LEVEL_AWAIT a module
// may await, and eval() of its code gives a coroutine.
func TestTopLevelAwaitSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import ast, asyncio, inspect
async def src(n=3):
    for i in range(n): yield i
async def val(x): return x
class With:
    async def __aenter__(self): return "entered"
    async def __aexit__(self, *exc): print("exit", exc[0])
SRC = [
    ("await val(1)", "eval"),
    ("print(await val(2))", "exec"),
    ("await val(3)", "single"),
    ("x = [await val(y) for y in [1, 2]]\nprint(x)", "exec"),
    ("print([y async for y in src()], {y async for y in src()}, {y: 1 async for y in src()})", "exec"),
    ("[y async for y in src()]", "eval"),
    ("async for y in src(): print(y)\nelse: print('else')", "exec"),
    ("async with With() as w: print(w)", "exec"),
    ("async def f(x=[await val(y) for y in [1]]): pass\nprint(f.__defaults__)", "exec"),
    ("class C(*[await val(object) for y in [1]]): pass\nprint(C.__bases__)", "exec"),
    ("print(f'{[await val(y) for y in [5]]}')", "exec"),
    ("print(list(x for x in [await val(y) for y in [6]]))", "exec"),
    ("print(1)", "exec"),
    ("async def f(): await val(1)", "exec"),
    ("lambda: [await x for x in y]", "exec"),
    ("lambda: await x", "exec"),
    ("def f():\n    await x", "exec"),
    ("def f():\n    async for x in y: pass", "exec"),
    ("class C:\n    await x", "exec"),
    ("class C:\n    def f(self, x=[await y for y in z]): pass", "exec"),
    ("type T = [await x for x in y]", "exec"),
    ("def f():\n    async with x: pass", "exec"),
    ("yield 1", "exec"),
    ("async with x: pass", "exec"),
    ("async for x in y: pass", "exec"),
    ("[x async for x in y]", "exec"),
]
for flags in ast.PyCF_ALLOW_TOP_LEVEL_AWAIT, 0:
    for src_, mode in SRC:
        print(repr(src_), mode, flags)
        try:
            code = compile(src_, "t", mode, flags)
        except SyntaxError as e:
            print("  ", e.msg, e.lineno, e.offset, e.end_lineno, e.end_offset)
            continue
        coro = bool(code.co_flags & inspect.CO_COROUTINE)
        print("  ", coro)
        ns = dict(val=val, src=src, With=With)
        try:
            got = eval(code, ns)
            if coro: got = asyncio.run(got)
            print("  ", got)
        except NameError as e:
            print("  ", e)
`)
}
