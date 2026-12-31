"""AnyIO's functions in threads. The program writes what AnyIO does on CPython's loop,
and the application the same for the loop of the server.

    PYTHONPATH=site python anyio_threads.py
"""

import asyncio
import contextvars
import os
import sys
import threading
import time
import traceback

import anyio
import anyio.from_thread
import anyio.to_thread
from anyio import CapacityLimiter, from_thread, to_thread
from anyio.lowlevel import current_token

lines = []
number = contextvars.ContextVar("number", default=0)


def say(*args):
    lines.append(" ".join(map(str, args)))


def text(exc):
    """The exception with the functions of its traceback."""
    where = [f.name for f in traceback.extract_tb(exc.__traceback__) if "queues" not in f.filename]
    return f"{type(exc).__module__}.{type(exc).__qualname__}{exc.args} {where} cause={exc.__cause__!r}"


async def outcome(awaitable):
    try:
        return repr(await awaitable)
    except BaseException as exc:
        return text(exc)


def fail(exc):
    raise exc


def kind(exc):
    return type(exc).__name__


async def warm():
    """After these calls the replaced function has a thread that is idle."""
    for i in range(5):
        await to_thread.run_sync(int)
        await asyncio.sleep(0.001)


async def until(f):
    while not f():
        await asyncio.sleep(0.001)


async def results():
    say(await to_thread.run_sync(pow, 2, 5), await to_thread.run_sync(lambda: None))
    say(*[await to_thread.run_sync(pow, 2, i) for i in range(10)])
    say(*await asyncio.gather(*[to_thread.run_sync(pow, 3, i) for i in range(20)]))
    for exc in ValueError("bad", 1), StopIteration(3), SystemExit(4), KeyboardInterrupt(), asyncio.CancelledError("own"):
        say(await outcome(to_thread.run_sync(fail, exc)))
    say(await outcome(to_thread.run_sync(pow)))
    seen = set()
    for i in range(20):
        seen.add(await to_thread.run_sync(lambda: threading.current_thread().name))
    say(seen)


async def contexts():
    number.set(5)

    def change():
        seen = number.get()
        number.set(seen + 1)
        return seen, number.get(), threading.current_thread() is threading.main_thread(), asyncio._get_running_loop()
    say(await to_thread.run_sync(change), number.get())
    local = threading.local()

    def count():
        local.n = getattr(local, "n", 0) + 1
        return local.n
    say([await to_thread.run_sync(count) for i in range(5)])

    def library():
        try:
            import sniffio
        except ImportError:
            return "NoEventLoopError"
        try:
            return sniffio.current_async_library()
        except sniffio.AsyncLibraryNotFoundError:
            return "NoEventLoopError"
    say(await to_thread.run_sync(library))


async def limits():
    default = to_thread.current_default_thread_limiter()
    say(default.total_tokens, default.borrowed_tokens, default.available_tokens)

    async def most(limiter, n):
        """The largest number of functions that run at once, and the limiter meanwhile."""
        running, largest, lock, go = 0, 0, threading.Lock(), threading.Event()

        def f():
            nonlocal running, largest
            with lock:
                running += 1
                largest = max(largest, running)
            go.wait()
            with lock:
                running -= 1
        tasks = [asyncio.create_task(to_thread.run_sync(f, limiter=limiter)) for i in range(n)]
        used = limiter or default
        await until(lambda: running == min(n, used.total_tokens) and used.statistics().tasks_waiting == max(0, n - used.total_tokens))
        s = used.statistics()
        said = s.borrowed_tokens, s.total_tokens, len(s.borrowers), s.tasks_waiting
        go.set()
        await asyncio.gather(*tasks)
        await until(lambda: used.borrowed_tokens == 0)
        return largest, said
    say(await most(None, 3))
    default.total_tokens = 2
    say(await most(None, 5))
    default.total_tokens = 7
    say(await most(None, 12))
    default.total_tokens = 40
    own = CapacityLimiter(1)
    say(await most(own, 4), await most(CapacityLimiter(3), 4))
    say(await to_thread.run_sync(lambda: (own.borrowed_tokens, default.borrowed_tokens), limiter=own))
    say(await to_thread.run_sync(lambda: (own.borrowed_tokens, default.borrowed_tokens)), own.borrowed_tokens, default.borrowed_tokens)
    say(await outcome(to_thread.run_sync(fail, ValueError("x"), limiter=own)), own.borrowed_tokens)
    # One more than the limit, while the token is taken by a task and not by a call.
    async with own:
        waits = asyncio.create_task(to_thread.run_sync(int, limiter=own))
        await until(lambda: own.statistics().tasks_waiting)
        say(waits.done(), own.borrowed_tokens)
    say(await waits, own.borrowed_tokens)


async def back():
    """Functions that need the loop."""
    async def double(n):
        await anyio.sleep(0)
        return 2 * n

    async def fails():
        await anyio.sleep(0)
        raise LookupError("on the loop")

    def nested():
        return from_thread.run(to_thread.run_sync, lambda: from_thread.run(double, 6))
    loop = threading.get_ident()
    say(await to_thread.run_sync(from_thread.run, double, 4))
    say(await to_thread.run_sync(lambda: from_thread.run_sync(threading.get_ident)) == loop)
    say(await to_thread.run_sync(nested))
    say(await outcome(to_thread.run_sync(from_thread.run, fails)))
    say(*await asyncio.gather(*[to_thread.run_sync(from_thread.run, double, i) for i in range(10)]))
    token = current_token()
    say(await to_thread.run_sync(lambda: from_thread.run(double, 5, token=token)))
    event = anyio.Event()
    await to_thread.run_sync(from_thread.run_sync, event.set)
    say(event.is_set())
    try:
        from_thread.run(double, 1)
    except RuntimeError as exc:
        say(kind(exc))

    def portal():
        with from_thread.start_blocking_portal() as p:
            return p.call(double, 7), p.start_task_soon(double, 8).result(), p.call(to_thread.run_sync, pow, 2, 3)
    say(await to_thread.run_sync(portal))
    async with from_thread.BlockingPortal() as p:
        say(await to_thread.run_sync(p.call, double, 9), await to_thread.run_sync(p.call, threading.get_ident) == loop)
    say(await to_thread.run_sync(lambda: from_thread.run(double, 10)))


async def scopes():
    """Cancellation by AnyIO, which waits for the thread."""
    def checks(go):
        go.wait()
        from_thread.check_cancelled()
        return "not cancelled"
    go = threading.Event()
    go.set()
    say(await to_thread.run_sync(checks, go))
    with anyio.CancelScope():
        say(await to_thread.run_sync(checks, go))
    with anyio.CancelScope() as scope:
        scope.cancel()
        ran = []
        await to_thread.run_sync(ran.append, 1)
        say("not reached")
    say(scope.cancelled_caught, ran)
    with anyio.CancelScope() as scope:
        scope.cancel()
        with anyio.CancelScope(shield=True):
            say(await to_thread.run_sync(checks, go))
        await anyio.sleep(0)
        say("not reached")
    say(scope.cancelled_caught)
    # While it runs: the function sees it, and its end comes first.
    seen = []
    for shield in False, True:
        go = threading.Event()
        begun = threading.Event()

        def runs():
            begun.set()
            try:
                seen.append(checks(go))
            except BaseException as exc:
                seen.append(kind(exc))
                raise
            finally:
                seen.append("ended")
            return "result"

        async def cancels(scope):
            await until(begun.is_set)
            scope.cancel()
            await anyio.sleep(0.002)
            seen.append("goes on")
            go.set()
        async with anyio.create_task_group() as group:
            with anyio.CancelScope() as scope:
                group.start_soon(cancels, scope)
                with anyio.CancelScope(shield=shield):
                    seen.append(await to_thread.run_sync(runs))
                await anyio.sleep(0)
                seen.append("not reached")
        seen.append(scope.cancelled_caught)
    say(seen)
    with anyio.move_on_after(0.002) as scope:
        ended = []
        await to_thread.run_sync(lambda: (threading.Event().wait(0.01), ended.append(1)))
        await anyio.sleep(0)
        say("not reached")
    say(scope.cancelled_caught, ended)
    go = threading.Event()
    with anyio.move_on_after(0.002) as scope:
        await to_thread.run_sync(go.wait, abandon_on_cancel=True)
    say(scope.cancelled_caught, to_thread.current_default_thread_limiter().borrowed_tokens < 2)
    go.set()
    await until(lambda: to_thread.current_default_thread_limiter().borrowed_tokens == 0)
    async with anyio.create_task_group() as group:
        got = []

        async def one(i):
            got.append(await to_thread.run_sync(pow, 2, i))
        for i in range(10):
            group.start_soon(one, i)
    say(sorted(got))


async def tasks():
    """Cancellation of the task by asyncio."""
    task = asyncio.create_task(to_thread.run_sync(int))
    task.cancel("early")
    say(await outcome(task))
    ran = []

    async def itself():
        asyncio.current_task().cancel("itself")
        await to_thread.run_sync(ran.append, 1)
    say((await outcome(asyncio.create_task(itself()))).partition(" ")[0], ran)
    go, begun = threading.Event(), threading.Event()
    task = asyncio.create_task(to_thread.run_sync(lambda: (begun.set(), go.wait())))
    await until(begun.is_set)
    task.cancel("while it runs")
    await asyncio.sleep(0.002)
    say(task.done(), "before the end of the function")
    go.set()
    say((await outcome(task)).partition(" ")[0], task.cancelled())
    await until(lambda: to_thread.current_default_thread_limiter().borrowed_tokens == 0)
    say([await to_thread.run_sync(pow, 2, i) for i in range(5)])


async def main():
    await warm()
    for part in results, contexts, limits, back, scopes, tasks:
        say("-", part.__name__)
        await asyncio.create_task(part())
    return "\n".join(lines) + "\n"


async def fair():
    """Tasks that do nothing but such calls leave the others their turns, and functions
    that end only after the loop has gone on end."""
    going = True

    async def hog(f):
        n = 0
        while going:
            await to_thread.run_sync(f)
            n += 1
        return n > 0
    hogs = [asyncio.create_task(hog(f)) for f in (int, lambda: sum(range(3000)), lambda: threading.Event().wait(0.0001))]
    for i in range(200):
        await asyncio.sleep(0)
    for i in range(10):
        await asyncio.sleep(0.001)

    def computes():
        while going:
            pass
    computing = asyncio.create_task(to_thread.run_sync(computes))
    await asyncio.sleep(0.01)
    going = False
    await computing
    return f"{await asyncio.gather(*hogs)}\n"


async def replaced():
    """Whether the server has replaced AnyIO's function."""
    await warm()
    f = anyio._backends._asyncio.AsyncIOBackend.run_sync_in_worker_thread
    return os.path.basename(f.__code__.co_filename) + "\n"


kept = []


async def leaves(path):
    """A function that still runs when the server ends, beside threads that are idle
    and would be for an hour."""
    import anyio._backends._asyncio as backend
    if hasattr(backend, "_threadpool"):
        backend._threadpool.max_idle_time = 3600
    else:
        backend.WorkerThread.MAX_IDLE_TIME = 3600
    await warm()
    go = threading.Event()
    waiting = [asyncio.create_task(to_thread.run_sync(go.wait)) for i in range(5)]
    await asyncio.sleep(0.001)
    go.set()
    await asyncio.gather(*waiting)
    begun = threading.Event()

    def slow():
        begun.set()
        time.sleep(0.3)
        with open(path, "w") as f:
            f.write(f"ended {threading.current_thread().daemon}")
    kept.append(asyncio.create_task(to_thread.run_sync(slow)))
    await until(begun.is_set)
    return "left\n"


async def app(scope, receive, send):
    if scope["type"] == "http" and scope["path"] == "/leaves":
        body = (await leaves(scope["query_string"].decode())).encode()
        await send({"type": "http.response.start", "status": 200, "headers": []})
        await send({"type": "http.response.body", "body": body})
    elif scope["type"] == "http":
        lines.clear()
        body = (await {"/": main, "/fair": fair, "/replaced": replaced}[scope["path"]]()).encode()
        await send({"type": "http.response.start", "status": 200, "headers": []})
        await send({"type": "http.response.body", "body": body})


if __name__ == "__main__":
    sys.stdout.write(asyncio.run(main()))
