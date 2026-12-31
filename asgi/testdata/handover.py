"""An application whose loop gives functions to threads. A loop that such a function
could hold up, or a task that does nothing else, would never answer."""

import asyncio
import gc
import hashlib
import socket
import sqlite3
import threading
import time
import zlib
from concurrent.futures import ThreadPoolExecutor


async def holds(loop):
    """Functions that end only after the loop has gone on."""
    going = True
    event, lock = threading.Event(), threading.Lock()
    ours, theirs = socket.socketpair()
    db = sqlite3.connect(":memory:", check_same_thread=False)
    data = bytes(1 << 20)

    def computes():
        while going:
            pass

    def sleeps():
        while going:
            time.sleep(0.001)

    def hashes():
        while going:
            hashlib.sha256(data)
            zlib.compress(data, 1)

    def queries():
        try:
            while going:
                db.execute("with recursive n(i) as (select 1 union all select i + 1 from n) select max(i) from n").fetchall()
        except sqlite3.OperationalError as exc:
            assert str(exc) == "interrupted", exc

    def many_queries():
        while going:
            db.execute("select 1").fetchall()

    def asks():
        while going:
            asyncio.run_coroutine_threadsafe(asyncio.sleep(0), loop).result()

    def ends():
        nonlocal going
        going = False

    def ends_query():
        ends()
        db.interrupt()
    lock.acquire()
    names = []
    for f, end in ((event.wait, event.set), (lock.acquire, lock.release), (lambda: theirs.recv(1), lambda: ours.send(b"x")),
                   (computes, ends), (sleeps, ends), (hashes, ends), (queries, ends_query), (many_queries, ends), (asks, ends)):
        for start in loop.run_in_executor, None:
            going = True
            event.clear()
            future = loop.run_in_executor(None, f) if start else asyncio.create_task(asyncio.to_thread(f))
            await asyncio.sleep(0.002)
            assert not future.done(), f
            end()
            while not future.done():
                await asyncio.sleep(0.001)
                if f is queries:  # the next statement can have begun after the interrupt
                    end()
            await future
        names.append(f.__name__)
    ours.close()
    theirs.close()
    db.close()
    return names


async def fair(loop):
    """Tasks that do nothing but such calls, and a step that makes many, leave the
    others, the timers and the sockets their turns."""
    going = True

    async def hog(f):
        n = 0
        while going:
            await f()
            n += 1
        return n

    def spins():
        for i in range(3000):
            pass
    hogs = [asyncio.create_task(hog(f)) for f in (
        lambda: asyncio.to_thread(int), lambda: loop.run_in_executor(None, spins),
        lambda: asyncio.gather(*[loop.run_in_executor(None, spins) for i in range(20)]))]
    for i in range(100):
        await asyncio.sleep(0)
    for i in range(10):
        await asyncio.sleep(0.001)
    ours, theirs = socket.socketpair()
    ours.setblocking(False)
    theirs.setblocking(False)
    for i in range(10):
        reading = asyncio.create_task(loop.sock_recv(theirs, 1))
        await asyncio.sleep(0)
        await loop.sock_sendall(ours, b"x")
        assert await reading == b"x"
    ours.close()
    theirs.close()
    going = False
    return [n > 0 for n in await asyncio.gather(*hogs)]


async def misuse(loop):
    """What a program can do with the parts when it finds them."""
    worker, said = loop._worker, []

    def attempt(f, *args):
        try:
            said.append(repr(f(*args)))
        except Exception as exc:
            said.append(f"{type(exc).__name__}: {exc}")
    for wrong in None, 1, object(), worker:
        attempt(worker.hand_over, wrong)
    attempt(worker.hand_over)
    attempt(worker.keep, 1)
    attempt(worker.keep, worker.job(int, ()))
    job = worker.job(int, ())
    attempt(type(job))
    attempt(worker.hand_over, job)  # no thread comes
    attempt(job.then, None)
    attempt(job.set_running_or_notify_cancel)
    attempt(job.set_running_or_notify_cancel)
    attempt(worker.hand_over, job)
    attempt(job.cancel)
    attempt(job.set_result, 1)  # then is None
    attempt(job.set_result, 1)
    attempt(job.set_exception, 1)
    attempt(job._get_snapshot)
    attempt(worker.hand_over, job)
    job = worker.job(int, ())
    ended = []
    job.then(ended.append)
    attempt(job.cancel)
    attempt(job.cancel)
    attempt(job.set_running_or_notify_cancel)
    attempt(job._get_snapshot)
    said.append(str(ended == [job]))
    # Another thread than the loop's, beside one that comes.
    thread = threading.Thread(target=lambda: attempt(worker.hand_over, worker.job(int, ())))
    thread.start()
    thread.join()
    # A job that nobody runs, while threads come and go.
    tasks = [asyncio.create_task(asyncio.to_thread(int)) for i in range(20)]
    for i in range(20):
        assert worker.hand_over(worker.job(int, ())) is False
        await asyncio.sleep(0)
    await asyncio.gather(*tasks)
    # A thread that ends a job that another one runs.
    job, go = worker.job(int, ()), threading.Event()

    def twice():
        go.wait()
        job.set_running_or_notify_cancel()
        job.set_exception(ValueError("x"))
    threads = [threading.Thread(target=twice)]
    threads[0].start()
    go.set()
    worker.hand_over(job)
    threads[0].join()
    said.append(str(worker.hand_over(job)))
    gc.collect()
    said.append(str(await asyncio.to_thread(pow, 2, 3)))
    return said


async def shared(loop):
    """Threads that are all busy come to a further function only after those that they
    have: the loop keeps the GIL, and gives them more."""
    worker, ways = loop._worker, []

    class Noting:
        def __getattr__(self, name):
            if name in ("hand_over", "keep"):
                ways.append(name)
            return getattr(worker, name)
    loop._worker = Noting()
    try:
        for size in 1, 2:
            go = threading.Event()
            with ThreadPoolExecutor(size) as executor:
                calls = [loop.run_in_executor(executor, f) for f in (go.wait, int)]
                go.set()
                assert await asyncio.gather(*calls) == [True, 0]
                while executor._idle_semaphore._value != size:
                    await asyncio.sleep(0.001)
                await loop.run_in_executor(executor, int)
    finally:
        loop._worker = worker
    return ways


async def crew(loop):
    """The loop's own threads, without a library that uses them."""
    worker, said = loop._worker, []
    await asyncio.to_thread(int)  # which starts a thread that stays
    before = set(threading.enumerate())

    def attempt(f, *args):
        try:
            said.append(repr(f(*args)))
        except Exception as exc:
            said.append(f"{type(exc).__name__}: {exc}")

    def work(hand):
        try:
            while (item := hand.next()) is not None:
                try:
                    hand.returned(item[1](*item[2]))
                except BaseException as exc:
                    hand.raised(exc)
        finally:
            hand.leave()
    hands = []

    def start(hand, work=work):
        hands.append(hand)
        threading.Thread(target=work, args=(hand,)).start()

    async def over(job):
        while not job.over():
            await asyncio.sleep(0.001)
        return job

    def ours():
        return set(threading.enumerate()) - before
    for wrong in (), (1, start), ((None, int), start), ((None, int, ()),):
        attempt(worker.call, *wrong)
    attempt(worker.idle, 0)
    attempt(worker.idle, float("nan"))
    attempt(worker.idle, "x")
    # An idle thread ends, and there is a new one afterwards.
    worker.idle(0.001)
    for i in range(3):
        assert (await over(worker.call((None, pow, (2, i)), start))).outcome() == 2 ** i
        while ours():
            await asyncio.sleep(0.001)
    said.append(str(len(hands)))
    hands.clear()
    worker.idle(1000)
    # One thread is enough for one call after the other.
    for i in range(50):
        assert (await over(worker.call((None, pow, (2, i)), start))).outcome() == 2 ** i
    said.append(f"{len(hands)} {len(ours())}")
    attempt(type(hands[0]))
    attempt(hands[0].next)
    job = await over(worker.call((None, divmod, (1, 0)), start))
    attempt(job.outcome)
    attempt(job.outcome)
    # Many at once need as many threads.
    event = threading.Event()
    jobs = [worker.call((None, event.wait, ()), start) for i in range(8)]
    event.set()
    for job in jobs:
        assert (await over(job)).outcome() is True
    said.append(f"{len(hands)} {len(ours())}")
    # A job that is cancelled before a thread has begun it does not run.
    ran, cancelled = [], []

    def cancels():
        for i in range(200):
            job = worker.call((None, ran.append, (i,)), start)
            if job.cancel():
                cancelled.append(i)
    await asyncio.to_thread(cancels)
    while len(ran) + len(cancelled) < 200:
        await asyncio.sleep(0.001)
    said.append(str(sorted(ran + cancelled) == list(range(200))))

    # Threads that end too early, and one that is not started.
    def early(hand):
        try:
            hand.next()
        finally:
            hand.leave()

    def fails(hand):
        raise RuntimeError("no thread")
    event, waiting, busy = threading.Event(), [], []

    def waits():
        waiting.append(1)
        event.wait()
    while len(waiting) < len(hands):  # until no thread is idle, or about to be
        busy.append(worker.call((None, waits, ()), start))
        await asyncio.sleep(0.001)
    job = await over(worker.call((None, int, ()), lambda hand: start(hand, early)))
    attempt(job.outcome)
    attempt(worker.call, (None, int, ()), fails)
    event.set()
    for job in busy:
        await over(job)
    said.append(str(len(ours()) >= 8))
    worker.dismiss()
    while ours():
        await asyncio.sleep(0.001)
    attempt(worker.call, (None, int, ()), start)
    return said


async def app(scope, receive, send):
    if scope["type"] == "http" and scope["path"] == "/first":
        # The first step of the task, which the loop makes when the request comes.
        future = asyncio.get_running_loop().run_in_executor(None, int)
        done = future.done()
        await future
        await send({"type": "http.response.start", "status": 200, "headers": []})
        await send({"type": "http.response.body", "body": str(done).encode()})
        return
    if scope["type"] == "http":
        lines = await globals()[scope["path"][1:]](asyncio.get_running_loop())
        await send({"type": "http.response.start", "status": 200, "headers": []})
        await send({"type": "http.response.body", "body": "\n".join(map(str, lines)).encode()})


running = []


async def ending(scope, receive, send):
    """An application that is full of such calls when its server ends."""
    if scope["type"] == "http":
        db = sqlite3.connect(":memory:", check_same_thread=False)

        async def hog(f):
            while True:
                await asyncio.to_thread(f)
        for f in (int, lambda: time.sleep(1e-4), lambda: sum(range(3000)), lambda: zlib.compress(bytes(100000)),
                  lambda: db.execute("select 1").fetchall(), threading.Lock().acquire if scope["path"] == "/blocked" else str):
            running.append(asyncio.create_task(hog(f)))
        for i in range(20):
            await asyncio.sleep(0)
        await send({"type": "http.response.start", "status": 200, "headers": []})
        await send({"type": "http.response.body", "body": b""})
