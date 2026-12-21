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
