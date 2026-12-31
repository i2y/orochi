"""Functions in threads for an event loop. The program writes what CPython's loop
does, and the application the same for the loop of the server.

    python threads.py > threads.txt
"""

import asyncio
import concurrent.futures
import contextvars
import os
import sys
import threading
import traceback
from concurrent.futures import ThreadPoolExecutor

lines = []
number = contextvars.ContextVar("number", default=0)


def say(*args):
    lines.append(" ".join(map(str, args)))


def text(exc):
    """The exception with the functions and files of its traceback, without those of the
    server's own loop."""
    where = [f"{os.path.basename(f.filename)}:{f.name}" for f in traceback.extract_tb(exc.__traceback__) if "_asgi" not in f.filename]
    return f"{type(exc).__module__}.{type(exc).__qualname__}{exc.args} {where} cause={exc.__cause__!r} context={exc.__context__!r}"


async def outcome(awaitable):
    try:
        return repr(await awaitable)
    except BaseException as exc:
        return text(exc)


def fail(exc):
    raise exc


async def idle(pool):
    """Wait until a thread of the pool is free for the next function. It is that only a
    moment after the loop has its result, and a function that comes in between can get a
    new thread."""
    while not pool._idle_semaphore._value:
        await asyncio.sleep(0.001)


def chained():
    try:
        {}["key"]
    except KeyError as exc:
        raise ValueError("no key") from exc


async def results(loop):
    say(await loop.run_in_executor(None, pow, 2, 5), await asyncio.to_thread(int, "11", base=2))
    thing = object()
    say(await loop.run_in_executor(None, lambda: thing) is thing, await asyncio.to_thread(lambda: None))
    say(*await asyncio.gather(*[loop.run_in_executor(None, pow, 2, i) for i in range(20)]))
    say(*await asyncio.gather(*[asyncio.to_thread(pow, 3, i) for i in range(20)]))
    future = loop.run_in_executor(None, int)
    say(type(future).__name__, asyncio.isfuture(future), future.get_loop() is loop, await asyncio.shield(future),
        future.done(), future.result(), future.cancel(), future.cancelled())


async def exceptions(loop):
    for exc in (ValueError("bad", 1), StopIteration(3), SystemExit(4), KeyboardInterrupt(),
                asyncio.CancelledError("own"), concurrent.futures.InvalidStateError("state"),
                concurrent.futures.CancelledError("other")):
        say(await outcome(loop.run_in_executor(None, fail, exc)))
    say(await outcome(asyncio.to_thread(chained)))
    say(await outcome(asyncio.to_thread(pow)))
    say([type(r).__name__ for r in await asyncio.gather(*[asyncio.to_thread(f) for f in (int, chained, str)], return_exceptions=True)])


async def contexts(loop):
    number.set(5)

    def change():
        seen = number.get()
        number.set(seen + 1)
        return seen, number.get(), threading.current_thread() is threading.main_thread(), asyncio._get_running_loop()
    say(await asyncio.to_thread(change), await loop.run_in_executor(None, change), number.get())
    context = contextvars.copy_context()
    say(await loop.run_in_executor(None, context.run, change), context[number], number.get())
    seen = []
    future = loop.run_in_executor(None, int)
    future.add_done_callback(lambda f: seen.append((number.get(), f.result())))
    number.set(7)
    await future
    await asyncio.sleep(0)
    say(seen)


async def pools(loop):
    """The number of the threads, their names and data, and the order of the functions."""
    local = threading.local()

    def count():
        local.n = getattr(local, "n", 0) + 1
        return threading.current_thread().name, local.n

    with ThreadPoolExecutor(1, thread_name_prefix="single") as pool:
        say([await loop.run_in_executor(pool, count) for i in range(5)])
        say(await asyncio.gather(*[loop.run_in_executor(pool, count) for i in range(5)]))
        order = []
        await asyncio.gather(*[loop.run_in_executor(pool, order.append, i) for i in range(30)])
        say(order == list(range(30)), len(pool._threads))
    with ThreadPoolExecutor(3, thread_name_prefix="many") as pool:
        barrier, running, most, lock = threading.Barrier(3), 0, 0, threading.Lock()

        def meet():
            nonlocal running, most
            with lock:
                running += 1
                most = max(most, running)
            barrier.wait()
            with lock:
                running -= 1
            return threading.current_thread().name
        names = await asyncio.gather(*[loop.run_in_executor(pool, meet) for i in range(12)])
        say(sorted(set(names)), most, len(pool._threads))
    with ThreadPoolExecutor(4) as pool:
        for i in range(10):
            await loop.run_in_executor(pool, int)
            await idle(pool)
        say("one after the other:", len(pool._threads))


async def initializers(loop):
    seen = []
    with ThreadPoolExecutor(2, "init", seen.append, ("ready",)) as pool:
        for i in range(4):
            await loop.run_in_executor(pool, int)
            await idle(pool)
    say(seen)
    with ThreadPoolExecutor(1, "broken", fail, (OSError("no"),)) as pool:
        say(await outcome(loop.run_in_executor(pool, int)))
        try:
            loop.run_in_executor(pool, int)
        except Exception as exc:
            say(text(exc))


async def cancellations(loop):
    begun, go, ran = threading.Event(), threading.Event(), []

    def block(value):
        ran.append(value)
        begun.set()
        go.wait()
        return value

    async def until(event):
        while not event.is_set():
            await asyncio.sleep(0.001)
    # One that waits for a thread never runs.
    with ThreadPoolExecutor(1) as pool:
        first = loop.run_in_executor(pool, block, "first")
        second = loop.run_in_executor(pool, block, "second")
        third = loop.run_in_executor(pool, block, "third")
        await until(begun)
        say(first.done(), second.done(), second.cancel(), second.cancelled(), await outcome(second))
        await asyncio.sleep(0)  # in which the executor learns of it
        go.set()
        say(await first, await third, ran)
    # One that runs goes on, and its result is lost.
    begun.clear(), go.clear(), ran.clear()
    with ThreadPoolExecutor(1) as pool:
        task = asyncio.create_task(asyncio.wait_for(loop.run_in_executor(pool, block, "running"), 60))
        await until(begun)
        task.cancel("enough")
        say(await outcome(task), ran)
        begun.clear()
        go.set()
        say(await loop.run_in_executor(pool, block, "next"), ran)
    # A time limit, and a shield.
    begun.clear(), go.clear(), ran.clear()
    with ThreadPoolExecutor(1) as pool:
        future = loop.run_in_executor(pool, block, "shielded")
        say(await outcome(asyncio.wait_for(asyncio.shield(future), 0.01)))
        go.set()
        say(await future)
    begun.clear(), go.clear(), ran.clear()
    with ThreadPoolExecutor(1) as pool:
        say(await outcome(asyncio.wait_for(loop.run_in_executor(pool, block, "late"), 0.01)))
        go.set()


async def shutdowns(loop):
    pool = ThreadPoolExecutor(1)
    say(await loop.run_in_executor(pool, int))
    pool.shutdown()
    try:
        loop.run_in_executor(pool, int)
    except RuntimeError as exc:
        say(text(exc))
    pool, begun, go = ThreadPoolExecutor(1), threading.Event(), threading.Event()

    def runs():
        begun.set()
        return go.wait()
    futures = [loop.run_in_executor(pool, f) for f in (runs, int, int)]
    while not begun.is_set():
        await asyncio.sleep(0.001)
    pool.shutdown(wait=False, cancel_futures=True)
    go.set()
    say([await outcome(f) for f in futures])


class Counting(ThreadPoolExecutor):
    submitted = 0

    def submit(self, fn, /, *args, **kwargs):
        self.submitted += 1
        return super().submit(fn, *args, **kwargs)


class Noting(ThreadPoolExecutor):
    """Its threads and submit are the standard ones."""

    def __init__(self, workers):
        super().__init__(workers)
        self.done = []


async def others(loop):
    """Executors that do something of their own."""
    with Counting(1) as pool:
        say(await loop.run_in_executor(pool, int), pool.submitted)
    with Noting(1) as pool:
        await loop.run_in_executor(pool, pool.done.append, 1)
        say(pool.done)
    with ThreadPoolExecutor(1) as pool:
        submit, calls = pool.submit, []
        pool.submit = lambda *args: calls.append(args[1:]) or submit(*args)
        say(await loop.run_in_executor(pool, pow, 2, 3), calls)
    standard, calls = ThreadPoolExecutor.submit, []

    def traced(self, fn, /, *args, **kwargs):
        calls.append(args)
        return standard(self, fn, *args, **kwargs)
    ThreadPoolExecutor.submit = traced
    try:
        say(await loop.run_in_executor(None, pow, 2, 4), calls)
    finally:
        ThreadPoolExecutor.submit = standard

    class Now(concurrent.futures.Executor):
        def submit(self, fn, /, *args, **kwargs):
            future = concurrent.futures.Future()
            future.set_result(fn(*args, **kwargs))
            return future
    say(await loop.run_in_executor(Now(), pow, 2, 5))
    for wrong in (object(), 3):
        say(await outcome(asyncio.sleep(0)))
        try:
            loop.run_in_executor(wrong, int)
        except Exception as exc:
            say(type(exc).__name__, exc)


async def settings(loop):
    loop.set_debug(True)
    try:
        say(await loop.run_in_executor(None, pow, 2, 6))
        for wrong in (results, 3):
            try:
                loop.run_in_executor(None, wrong)
            except Exception as exc:
                say(type(exc).__name__, str(exc).partition(" 0x")[0])
    finally:
        loop.set_debug(False)
    say(await outcome(loop.run_in_executor(None, 3)))
    old, made = loop.get_task_factory(), []

    def factory(loop, coro, **kwargs):
        made.append(1)
        return asyncio.Task(coro, loop=loop, **kwargs)
    for f in (factory, asyncio.eager_task_factory):
        loop.set_task_factory(f)
        try:
            say(await asyncio.gather(asyncio.to_thread(int), asyncio.to_thread(str)), len(made))
        finally:
            loop.set_task_factory(old)
    own = ThreadPoolExecutor(1, "own")
    before, loop._default_executor = loop._default_executor, None
    loop.set_default_executor(own)
    say(await asyncio.to_thread(lambda: threading.current_thread().name))
    loop._default_executor = before
    own.shutdown()


async def callbacks(loop):
    """Functions that need the loop while they run."""
    async def double(n):
        await asyncio.sleep(0)
        return 2 * n

    def ask(n):
        return asyncio.run_coroutine_threadsafe(double(n), loop).result() + 1

    def own_loop():
        return asyncio.run(double(8))

    def soon(event):
        loop.call_soon_threadsafe(event.set)
        return "told"
    say(await asyncio.to_thread(ask, 4), await loop.run_in_executor(None, ask, 5), await asyncio.to_thread(own_loop))
    say(*await asyncio.gather(*[asyncio.to_thread(ask, i) for i in range(4)]))
    event = asyncio.Event()
    say(await asyncio.to_thread(soon, event), await event.wait())
    # A callback of the loop, which no task makes.
    done = loop.create_future()

    def callback():
        loop.run_in_executor(None, pow, 2, 7).add_done_callback(lambda f: done.set_result(f.result()))
    loop.call_soon(callback)
    say(await done)


async def interpreters(loop):
    """Threads that go to other interpreters: with a GIL of their own, and with this one."""
    from concurrent.futures import InterpreterPoolExecutor
    import _interpreters
    with InterpreterPoolExecutor(2, initializer=pow, initargs=(2, 2)) as pool:
        say(await loop.run_in_executor(pool, pow, 2, 5), *await asyncio.gather(*[loop.run_in_executor(pool, divmod, i, 3) for i in range(8)]))
        say(await outcome(loop.run_in_executor(pool, divmod, 1, 0)))
        say(type(await loop.run_in_executor(pool, threading.get_ident)) is int)
    for config in "isolated", "legacy":
        other = _interpreters.create(config)
        try:
            for source in "x = sum(range(2000))", "import time; time.sleep(0.001)", "assert x == 1999000":
                say(config, await asyncio.to_thread(_interpreters.run_string, other, source))
            got = await asyncio.gather(*[asyncio.to_thread(pow, 3, i) for i in range(4)],
                                       asyncio.to_thread(_interpreters.run_string, other, "for i in range(30000): pass"))
            say(*got)
            failure = await asyncio.to_thread(_interpreters.run_string, other, "1/0")
            say(failure.type.__name__, failure.msg)
        finally:
            await asyncio.to_thread(_interpreters.destroy, other)


async def last(loop):
    await loop.shutdown_default_executor()
    try:
        loop.run_in_executor(None, int)
    except RuntimeError as exc:
        say(text(exc))
    say(await loop.run_in_executor(concurrent.futures.ThreadPoolExecutor(1), int))


async def main():
    loop = asyncio.get_running_loop()
    for part in (results, exceptions, contexts, pools, initializers, cancellations, shutdowns, others, settings, callbacks, interpreters, last):
        say("-", part.__name__)
        await asyncio.create_task(part(loop))
    return "\n".join(lines) + "\n"


async def app(scope, receive, send):
    if scope["type"] == "http":
        body = (await main()).encode()
        await send({"type": "http.response.start", "status": 200, "headers": []})
        await send({"type": "http.response.body", "body": body})


if __name__ == "__main__":
    sys.stdout.write(asyncio.run(main()))
