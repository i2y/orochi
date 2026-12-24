"""An application of websockets for the tests."""

import asyncio
import json

events = []
routes = {}


def route(f):
    routes["/" + f.__name__] = f
    return f


async def app(scope, receive, send):
    if scope["type"] == "lifespan":
        while (await receive())["type"] == "lifespan.startup":
            await send({"type": "lifespan.startup.complete"})
        return await send({"type": "lifespan.shutdown.complete"})
    if scope["type"] == "http":
        if scope["path"] == "/enough":
            enough.pop().cancel()
        body = json.dumps(events).encode()
        events.clear()
        await send({"type": "http.response.start", "status": 200, "headers": []})
        return await send({"type": "http.response.body", "body": body})
    assert await receive() == {"type": "websocket.connect"}
    return await routes[scope["path"]](scope, receive, send)


async def text(send, value):
    await send({"type": "websocket.send", "text": value})


def query(scope):
    return scope["query_string"].decode()


@route
async def echo(scope, receive, send):
    await send({"type": "websocket.accept"})
    while (message := await receive())["type"] == "websocket.receive":
        await send({**message, "type": "websocket.send"})
    events.append(message)


@route
async def scope(scope, receive, send):
    await send({"type": "websocket.accept"})
    seen = {k: repr(v) for k, v in sorted(scope.items()) if k not in ("client", "server", "state")}
    await text(send, json.dumps(seen))


@route
async def accept(scope, receive, send):
    await send({"type": "websocket.accept", "subprotocol": query(scope) or None,
                "headers": [(b"x-a", b"1"), (b"Set-Cookie", b"a=b"), (b"Upgrade", b"no"), (b"Content-Length", b"5")]})


@route
async def closes(scope, receive, send):
    await send({"type": "websocket.accept"})
    await text(send, "before")
    await send({"type": "websocket.close", **json.loads(query(scope).replace("%22", '"').replace("%20", " "))})
    events.append(await receive())
    events.append(await receive())
    try:
        await text(send, "after")
    except RuntimeError as exc:
        events.append(str(exc))


@route
async def rejects(scope, receive, send):
    await send({"type": "websocket.close", "code": 1008})
    events.append(await receive())
    try:
        await send({"type": "websocket.accept"})
    except RuntimeError as exc:
        events.append(str(exc))


@route
async def responds(scope, receive, send):
    assert "websocket.http.response" in scope["extensions"]
    await send({"type": "websocket.http.response.start", "status": 401, "headers": [(b"x-a", b"1")]})
    await send({"type": "websocket.http.response.body", "body": b"log ", "more_body": True})
    await send({"type": "websocket.http.response.body", "body": b"in"})
    events.append(await receive())


@route
async def responds_half(scope, receive, send):
    await send({"type": "websocket.http.response.start", "status": 200, "headers": [(b"content-length", b"10")]})
    await send({"type": "websocket.http.response.body", "body": b"half", "more_body": True})


@route
async def returns(scope, receive, send):
    pass


@route
async def raises(scope, receive, send):
    raise ValueError("before the accept")


@route
async def raises_open(scope, receive, send):
    await send({"type": "websocket.accept"})
    raise ValueError("in the websocket")


@route
async def returns_open(scope, receive, send):
    await send({"type": "websocket.accept"})


@route
async def returns_value(scope, receive, send):
    await send({"type": "websocket.accept"})
    return 5


@route
async def exits(scope, receive, send):
    await send({"type": "websocket.accept"})
    await text(send, "open")
    await receive()

    def stop():
        raise KeyboardInterrupt
    asyncio.get_running_loop().call_soon(stop)  # A task would not end the loop.
    await receive()


@route
async def floods(scope, receive, send):
    """Sends until the client has left."""
    await send({"type": "websocket.accept"})
    n = 0
    try:
        while True:
            await send({"type": "websocket.send", "bytes": b"x" * 65536})
            n += 1
    except OSError as exc:
        events.append([type(exc).__name__, n < 1000])
        await send({"type": "websocket.close"})  # Nothing is wrong with that.
        raise


@route
async def stuffs(scope, receive, send):
    """Sends until a request of /enough, and returns."""
    await send({"type": "websocket.accept"})

    async def stuff():
        while True:
            await send({"type": "websocket.send", "bytes": b"x" * 65536})
    enough.append(asyncio.ensure_future(stuff()))
    try:
        await enough[-1]
    except asyncio.CancelledError:
        events.append("stuffed")


enough = []


@route
async def deaf(scope, receive, send):
    """Receives only after a while."""
    await send({"type": "websocket.accept"})
    await asyncio.sleep(0.3)
    n = 0
    while (message := await receive())["type"] == "websocket.receive":
        n += 1
    events.append([n, message["code"]])


BAD = {
    "no_type": {},
    "unknown": {"type": "websocket.nothing"},
    "accept_twice": {"type": "websocket.accept"},
    "http": {"type": "http.response.start", "status": 200},
    "nothing": {"type": "websocket.send"},
    "nones": {"type": "websocket.send", "bytes": None, "text": None},
    "text_bytes": {"type": "websocket.send", "text": b"a"},
    "bytes_text": {"type": "websocket.send", "bytes": "a"},
    "surrogate": {"type": "websocket.send", "text": "\ud800"},
    "code": {"type": "websocket.close", "code": 1005},
    "code_text": {"type": "websocket.close", "code": "1000"},
    "reason": {"type": "websocket.close", "reason": b"a"},
}

BAD_FIRST = {
    "send_first": {"type": "websocket.send", "text": "a"},
    "subprotocol": {"type": "websocket.accept", "subprotocol": b"a"},
    "subprotocol_line": {"type": "websocket.accept", "subprotocol": "a\r\nb: c"},
    "header_line": {"type": "websocket.accept", "headers": [(b"a", b"b\r\nc: d")]},
    "status": {"type": "websocket.http.response.start", "status": 101},
}


@route
async def bad(scope, receive, send):
    out = []

    async def attempt(name, message):
        try:
            await send(message)
            out.append(f"{name}: sent")
        except Exception as exc:
            out.append(f"{name}: {type(exc).__name__}: {exc}")

    for name, message in BAD_FIRST.items():
        await attempt(name, message)
    await send({"type": "websocket.accept"})
    for name, message in BAD.items():
        await attempt(name, message)
    await text(send, "\n".join(out))


members = set()


@route
async def chat(scope, receive, send):
    """Each message goes to all."""
    await send({"type": "websocket.accept"})
    members.add(send)
    await text(send, "in")
    try:
        while (message := await receive())["type"] == "websocket.receive":
            for member in list(members):
                await text(member, message["text"])
    finally:
        members.discard(send)
