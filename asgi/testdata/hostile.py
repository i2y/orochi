"""ASGI applications that do what an application should not, for the tests of
package asgi."""

import asyncio
import json
import sys
import threading
import time

from apps import events, lifespan, respond, tell

routes = {}


def route(f):
    routes["/" + f.__name__] = f
    return f


async def app(scope, receive, send):
    if scope["type"] == "lifespan":
        return await lifespan(scope, receive, send)
    tell(scope["path"])
    await routes[scope["path"]](scope, receive, send)


@route
async def ok(scope, receive, send):
    await respond(send, "ok")


@route
async def take_events(scope, receive, send):
    seen = events[:]
    events.clear()
    await respond(send, json.dumps(seen))


@route
async def unread(scope, receive, send):
    await asyncio.sleep(0.01)
    await respond(send, "unread")


@route
async def never(scope, receive, send):
    events.append("never")
    await asyncio.sleep(3600)


@route
async def gone(scope, receive, send):
    """Waits for the client's end."""
    while (await receive())["type"] != "http.disconnect":
        pass
    events.append("gone")


@route
async def endless(scope, receive, send):
    await send({"type": "http.response.start", "status": 200})
    n = 0
    try:
        while True:
            await send({"type": "http.response.body", "body": b"x" * 10000, "more_body": True})
            n += 1
    except OSError:
        events.append("endless")


@route
async def after_end(scope, receive, send):
    await respond(send, "end")
    for _ in range(1000):
        assert (await receive())["type"] == "http.disconnect"
        try:
            await send({"type": "http.response.body", "body": b"more"})
        except RuntimeError:
            pass
    events.append("after_end")


@route
async def kept(scope, receive, send):
    """Leaves tasks that use receive and send after the return."""
    async def later():
        n = 0
        while (await receive())["type"] != "http.disconnect":
            n += 1
        try:
            await send({"type": "http.response.body", "body": b"more"})
        except RuntimeError:
            events.append("kept")
    background.extend(asyncio.ensure_future(later()) for _ in range(3))
    await asyncio.sleep(0)
    await respond(send, "kept")


background = []


@route
async def blocks(scope, receive, send):
    events.append("blocks")
    time.sleep(float(scope["query_string"]))
    await respond(send, "blocked")


@route
async def busy(scope, receive, send):
    """Another task keeps the loop from sleeping; the start is sent."""
    async def spin():
        while True:
            await asyncio.sleep(0)
    task = asyncio.ensure_future(spin())
    await send({"type": "http.response.start", "status": 200})
    try:
        await asyncio.sleep(float(scope["query_string"]))
    finally:
        task.cancel()
    await send({"type": "http.response.body", "body": b"late"})


@route
async def thread_left(scope, receive, send):
    """Leaves a thread that sleeps, and one that calls the loop."""
    loop = asyncio.get_running_loop()

    def call():
        try:
            while True:
                loop.call_soon_threadsafe(int)
                time.sleep(0.001)
        except RuntimeError:
            pass  # the loop is closed
    threading.Thread(target=time.sleep, args=(3600,), daemon=True).start()
    threading.Thread(target=call, daemon=True).start()
    await respond(send, "threads")


@route
async def thread_stays(scope, receive, send):
    """Leaves a thread for which the end of the interpreter waits."""
    threading.Thread(target=time.sleep, args=(float(scope["query_string"]),)).start()
    await respond(send, "thread")


class Odd(BaseException):
    pass


@route
async def raises(scope, receive, send):
    kind = scope["query_string"].decode()
    match kind:
        case "exit":
            sys.exit(3)
        case "odd":
            raise Odd("odd")
        case "interrupt":
            raise KeyboardInterrupt
        case "generator":
            raise GeneratorExit
        case "cancelled":
            raise asyncio.CancelledError
        case "memory":
            raise MemoryError
        case "huge":
            b"x" * (1 << 62)
        case "deep":
            def deep():
                deep()
            deep()
        case "stop":
            raise StopIteration
        case "group":
            raise BaseExceptionGroup("g", [Odd("1"), ValueError("2")])
        case "str":
            class Bad(Exception):
                def __str__(self):
                    raise ValueError("no text")
            raise Bad


@route
async def loop_exit(scope, receive, send):
    """A callback of the loop leaves with an exception that asyncio does not
    keep."""
    def leave():
        raise {"exit": SystemExit(3), "interrupt": KeyboardInterrupt()}[scope["query_string"].decode()]
    asyncio.get_running_loop().call_soon(leave)
    await asyncio.sleep(3600)


@route
async def reentered(scope, receive, send):
    """Awaits one call from two tasks, and drives calls by hand."""
    out = []
    call = receive()
    tasks = [asyncio.ensure_future(_await(call)) for _ in range(2)]
    for t in tasks:
        try:
            out.append((await asyncio.wait_for(t, 1))["type"])
        except Exception as exc:
            out.append(type(exc).__name__)
    call = receive()
    for f in (lambda: call.throw(ValueError("x")), lambda: call.send(None),
              lambda: call.throw(ValueError), lambda: call.close(), lambda: receive().throw()):
        try:
            f()
            out.append("returned")
        except BaseException as exc:
            out.append(type(exc).__name__)
    await respond(send, " ".join(out))


async def _await(x):
    return await x
