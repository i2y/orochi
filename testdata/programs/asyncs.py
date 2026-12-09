# Coroutines and async generators, driven by hand (no event loop).
import sys

class Future:
    def __await__(self):
        value = yield "suspend"
        return value

async def add_later(a, b):
    got = await Future()
    return a + b + got

def run(coro, *sends):
    try:
        print("first:", coro.send(None))
        for s in sends:
            print("sent:", coro.send(s))
    except StopIteration as e:
        print("result:", e.value)

run(add_later(1, 2), 10)

async def chain():
    x = await add_later(1, 1)
    y = await add_later(x, 1)
    return x, y

run(chain(), 100, 200)

async def agen(n):
    for i in range(n):
        got = await Future()
        yield i * got

async def consume():
    results = []
    async for v in agen(3):
        results.append(v)
    return results

run(consume(), 2, 3, 4)

class AsyncCM:
    async def __aenter__(self):
        print("aenter")
        return self
    async def __aexit__(self, *exc):
        print("aexit", exc[0])
        return False

async def use_cm():
    async with AsyncCM() as cm:
        return type(cm).__name__

run(use_cm())

async def comp():
    return [v async for v in agen(2)]

run(comp(), 5, 6)

coro = add_later(0, 0)
print(type(coro).__name__, coro.__qualname__, coro.cr_running, coro.cr_suspended)
coro.close()

async def raiser():
    raise ValueError("inside coroutine")

try:
    raiser().send(None)
except ValueError as e:
    print("caught", e)

ag = agen(1)
print(type(ag).__name__, ag.__name__, ag.ag_running)
anext_aw = ag.__anext__()
print(type(anext_aw).__name__)
print(anext_aw.send(None))
try:
    anext_aw.send(7)
except StopIteration as e:
    print("yielded", e.value)
