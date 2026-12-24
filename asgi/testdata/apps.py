"""ASGI applications for the tests of package asgi. They run under uvicorn on
CPython too."""

import asyncio
import contextvars
import json

try:
    # A test that has to know where a request is: tell says it, and released
    # is true when the test lets the requests of /held go.
    from testhost import released, tell
except ImportError:
    def released():
        return True

    def tell(what):
        pass

started = []
events = []


def jsonable(value):
    match value:
        case bytes():
            return value.decode("latin-1")
        case dict():
            return {k: jsonable(v) for k, v in value.items()}
        case list() | tuple():
            return [jsonable(v) for v in value]
    return value


async def respond(send, body, status=200, headers=()):
    if isinstance(body, str):
        body = body.encode()
    await send({"type": "http.response.start", "status": status,
                "headers": [(b"content-type", b"text/plain"), *headers]})
    await send({"type": "http.response.body", "body": body})


async def read_body(receive):
    body = b""
    parts = 0
    while True:
        message = await receive()
        if message["type"] == "http.disconnect":
            return None, parts
        body += message.get("body", b"")
        parts += 1
        if not message.get("more_body", False):
            return body, parts


async def lifespan(scope, receive, send):
    while True:
        message = await receive()
        if message["type"] == "lifespan.startup":
            started.append(1)
            scope["state"]["shared"] = ["from startup"]
            scope["state"]["plain"] = "text"
            await send({"type": "lifespan.startup.complete"})
        else:
            await send({"type": "lifespan.shutdown.complete"})
            return


routes = {}


def route(f):
    routes["/" + f.__name__] = f
    return f


async def app(scope, receive, send):
    if scope["type"] == "lifespan":
        return await lifespan(scope, receive, send)
    assert scope["type"] == "http"
    handler = routes.get(scope["path"])
    if handler is None and scope["path"].startswith("/scope/"):
        handler = routes["/scope"]
    if handler is None:
        return await respond(send, "no route " + scope["path"], 404)
    tell(scope["path"])
    return await handler(scope, receive, send)


@route
async def plain(scope, receive, send):
    await respond(send, "Hello, World!")


@route
async def scope(scope, receive, send):
    scope = dict(scope)
    scope.pop("state", None)
    await respond(send, json.dumps(jsonable(scope), sort_keys=True))


@route
async def state(scope, receive, send):
    state = scope["state"]
    seen = json.dumps(state)
    state["plain"] = "changed"
    state["shared"].append(len(state["shared"]))
    await respond(send, seen)


@route
async def echo(scope, receive, send):
    body, _ = await read_body(receive)
    await respond(send, body)


@route
async def busy(scope, receive, send):
    """Keeps the loop busy, and sends its body only when told to."""
    gate = asyncio.get_running_loop().create_future()
    gates.append(gate)
    await send({"type": "http.response.start", "status": 200, "headers": []})
    while not gate.done():
        await asyncio.sleep(0)
    await send({"type": "http.response.body", "body": b"late"})


@route
async def selects(scope, receive, send):
    """The selector of the loop is not the application's."""
    selector = asyncio.get_running_loop()._selector
    out = []
    for call in (lambda: selector.select(0.001), lambda: asyncio.to_thread(selector.select, 0.001)):
        await asyncio.sleep(0)
        try:
            result = call()
            if asyncio.iscoroutine(result):
                result = await result
            out.append("selected" if result in ((), []) else repr(result))
        except RuntimeError as exc:
            out.append(str(exc))
    await respond(send, "\n".join(out))


@route
async def first_part(scope, receive, send):
    message = await receive()
    asyncio.ensure_future(receive())  # goes on with the reading
    await asyncio.sleep(0.05)
    tell("answers")
    await respond(send, message["body"])


@route
async def first_part_streams(scope, receive, send):
    """Answers in parts, and tells what it received in the meantime. With the
    query "more", something comes for sure."""
    message = await receive()
    more = asyncio.ensure_future(receive())
    await asyncio.sleep(0.05)
    tell("answers")
    await send({"type": "http.response.start", "status": 200, "headers": []})
    for part in message["body"], b"-", b"=":
        await send({"type": "http.response.body", "body": part, "more_body": True})
        await asyncio.sleep(0.05)
    if scope["query_string"] == b"more":
        await more
    await send({"type": "http.response.body", "body": more.result().get("body", b"") if more.done() else b"nothing"})


@route
async def ignores_body(scope, receive, send):
    await asyncio.sleep(0.05)
    await respond(send, b"answer")


@route
async def wait_body(scope, receive, send):
    for _ in range(2):
        message = await receive()
        events.append(f"{message['type']} {len(message.get('body', b''))}")


@route
async def bad_body(scope, receive, send):
    """Does what the query says once the body turns out to be broken."""
    while (message := await receive())["type"] == "http.request":
        pass
    match scope["query_string"]:
        case b"return":
            return
        case b"raise":
            raise ValueError("the body is broken")
        case b"send":
            await respond(send, "too late")


@route
async def parts(scope, receive, send):
    """Sends each part of the body back when it comes."""
    await send({"type": "http.response.start", "status": 200, "headers": []})
    more = True
    while more:
        message = await receive()
        if message["type"] != "http.request":
            return
        more = message.get("more_body", False)
        await send({"type": "http.response.body", "body": message["body"], "more_body": more})


@route
async def stream(scope, receive, send):
    await send({"type": "http.response.start", "status": 200,
                "headers": [(b"content-type", b"text/event-stream")]})
    gate = asyncio.get_running_loop().create_future()
    gates.append(gate)
    await gate
    for i in range(3):
        await send({"type": "http.response.body", "body": b"data: %d\n\n" % i, "more_body": True})
    gate = asyncio.get_running_loop().create_future()
    gates.append(gate)
    await gate
    await send({"type": "http.response.body", "body": b"end", "more_body": False})


gates = []


@route
async def open_gate(scope, receive, send):
    gates.pop(0).set_result(None)
    await respond(send, "opened")


@route
async def wait_gone(scope, receive, send):
    """Waits for the client's end, and says so in events."""
    await receive()
    events.append("waiting")
    message = await receive()
    events.append(message["type"])
    try:
        await send({"type": "http.response.start", "status": 200})
    except OSError as exc:
        events.append(type(exc).__name__)
        raise


@route
async def take_events(scope, receive, send):
    seen = events[:]
    events.clear()
    await respond(send, json.dumps(seen))


@route
async def after_complete(scope, receive, send):
    await receive()
    await respond(send, "done")
    message = await receive()
    events.append(message["type"])
    try:
        await send({"type": "http.response.body", "body": b"more"})
    except Exception as exc:
        events.append(f"{type(exc).__name__}: {exc}")


@route
async def raises(scope, receive, send):
    raise ValueError("before the start")


@route
async def raises_late(scope, receive, send):
    await send({"type": "http.response.start", "status": 200, "headers": [(b"content-length", b"10")]})
    await send({"type": "http.response.body", "body": b"12345", "more_body": True})
    raise ValueError("after the start")


@route
async def raises_between(scope, receive, send):
    await send({"type": "http.response.start", "status": 200, "headers": []})
    raise ValueError("between start and body")


@route
async def returns_nothing(scope, receive, send):
    pass


@route
async def returns_value(scope, receive, send):
    await respond(send, "x")
    return 5


@route
async def incomplete(scope, receive, send):
    await send({"type": "http.response.start", "status": 200, "headers": []})
    await send({"type": "http.response.body", "body": b"part", "more_body": True})


BAD = {
    "body_first": [{"type": "http.response.body", "body": b"x"}],
    "no_type": [{"status": 200}],
    "unknown": [{"type": "http.unknown"}],
    "two_starts": [{"type": "http.response.start", "status": 200, "headers": []},
                   {"type": "http.response.start", "status": 200, "headers": []}],
    "no_status": [{"type": "http.response.start"}],
    "status_text": [{"type": "http.response.start", "status": "200"}],
    "status_small": [{"type": "http.response.start", "status": 99}],
    "status_big": [{"type": "http.response.start", "status": 1000}],
    "header_name": [{"type": "http.response.start", "status": 200, "headers": [(b"a b", b"x")]}],
    "header_empty": [{"type": "http.response.start", "status": 200, "headers": [(b"", b"x")]}],
    "header_value": [{"type": "http.response.start", "status": 200, "headers": [(b"a", b"x\r\nb: y")]}],
    "header_one": [{"type": "http.response.start", "status": 200, "headers": [(b"a",)]}],
    "header_str": [{"type": "http.response.start", "status": 200, "headers": [("a", "b")]}],
    "headers_int": [{"type": "http.response.start", "status": 200, "headers": 5}],
    "body_str": [{"type": "http.response.start", "status": 200, "headers": []},
                 {"type": "http.response.body", "body": "text"}],
    "message_none": [None],
    "message_int": [5],
    "length_long": [{"type": "http.response.start", "status": 200, "headers": [(b"content-length", b"3")]},
                    {"type": "http.response.body", "body": b"1234"}],
    "length_short": [{"type": "http.response.start", "status": 200, "headers": [(b"content-length", b"3")]},
                     {"type": "http.response.body", "body": b"12"}],
    "length_bad": [{"type": "http.response.start", "status": 200, "headers": [(b"content-length", b"x")]}],
    "length_sign": [{"type": "http.response.start", "status": 200, "headers": [(b"content-length", b"+2")]}],
    "length_two": [{"type": "http.response.start", "status": 200,
                    "headers": [(b"content-length", b"2"), (b"content-length", b"3")]}],
    "coding": [{"type": "http.response.start", "status": 200, "headers": [(b"transfer-encoding", b"gzip")]}],
    "no_content": [{"type": "http.response.start", "status": 204, "headers": []},
                   {"type": "http.response.body", "body": b"x"}],
}


@route
async def bad(scope, receive, send):
    """Sends messages that are wrong; the exception of each is the answer."""
    for message in BAD[scope["query_string"].decode()]:
        try:
            await send(message)
        except Exception as exc:
            events.append(f"{type(exc).__name__}: {exc}")
            raise


@route
async def kinds(scope, receive, send):
    """Bodies and headers of other types than bytes and lists."""
    await send({"type": "http.response.start", "status": 201,
                "headers": iter([[bytearray(b"X-One"), memoryview(b"1")], (b"x-two", b"2"), (b"x-two", b"3")])})
    await send({"type": "http.response.body", "body": bytearray(b"ab"), "more_body": True})
    await send({"type": "http.response.body", "body": memoryview(b"cd"), "more_body": 1})
    await send({"type": "http.response.body"})


@route
async def trailers(scope, receive, send):
    await send({"type": "http.response.start", "status": 200, "headers": [(b"trailer", b"x-sum")], "trailers": True})
    await send({"type": "http.response.body", "body": b"abc"})
    await send({"type": "http.response.trailers", "headers": [(b"x-sum", b"3")], "more_trailers": True})
    await send({"type": "http.response.trailers", "headers": [(b"x-more", b"4")]})


@route
async def big(scope, receive, send):
    n = int(scope["query_string"])
    await send({"type": "http.response.start", "status": 200, "headers": []})
    for i in range(n):
        await send({"type": "http.response.body", "body": bytes([65 + i % 26]) * 65536, "more_body": True})
        events.append(i)
    await send({"type": "http.response.body", "body": b""})


@route
async def status(scope, receive, send):
    status = int(scope["query_string"])
    await send({"type": "http.response.start", "status": status, "headers": []})
    await send({"type": "http.response.body", "body": b"" if status in (204, 304) else b"body"})


RESPONSES = {
    "length": ([(b"Content-Length", b"4")], [b"ab", b"cd"]),
    "one": ([], [b"abcd"]),
    "stream": ([], [b"ab", b"cd", b""]),
    "empty": ([], [b""]),
    "chunked": ([(b"transfer-encoding", b"chunked")], [b"ab", b"cd"]),
    "close": ([(b"content-length", b"2"), (b"connection", b"close")], [b"ab"]),
    "lengths": ([(b"content-length", b"4"), (b"Content-Length", b"4")], [b"abcd"]),
    "both": ([(b"content-length", b"4"), (b"Transfer-Encoding", b"chunked")], [b"ab", b"cd"]),
    "headers": ([(b"Set-Cookie", b"a=1"), (b"x-empty", b""), (b"set-cookie", b"b=2"), (b"X-Bytes", b"\xe9\xff"),
                 (b"x-tab", b"a\tb"), (b"x_y", b"1"), (b"content-length", b"0")], [b""]),
}


@route
async def resp(scope, receive, send):
    headers, parts = RESPONSES[scope["query_string"].decode()]
    await send({"type": "http.response.start", "status": 200, "headers": headers})
    for i, part in enumerate(parts, 1):
        await send({"type": "http.response.body", "body": part, "more_body": i < len(parts)})
        await asyncio.sleep(0.02)


var = contextvars.ContextVar("var", default="unset")


@route
async def context(scope, receive, send):
    before = var.get()
    var.set(scope["query_string"].decode())
    await asyncio.sleep(0.001)
    task = asyncio.current_task()
    await respond(send, f"{before} {var.get()} {type(task).__name__} {task in asyncio.all_tasks()}")


@route
async def awaitables(scope, receive, send):
    """receive() and send() as the objects that asyncio and AnyIO expect."""
    import inspect
    out = []
    c = receive()
    out.append(inspect.isawaitable(c))
    c.close()
    try:
        await c
    except RuntimeError as exc:
        out.append(str(exc))
    first = await asyncio.wait_for(receive(), 5)
    out.append(first["type"])
    try:
        await asyncio.wait_for(receive(), 0.01)
    except TimeoutError:
        out.append("timeout")
    task = asyncio.ensure_future(receive())
    await asyncio.sleep(0)
    task.cancel()
    try:
        await task
    except asyncio.CancelledError:
        out.append("cancelled")
    two = [asyncio.ensure_future(receive()) for _ in range(2)]
    await asyncio.sleep(0)
    await asyncio.gather(send({"type": "http.response.start", "status": 200, "headers": []}))
    await send(message={"type": "http.response.body", "body": json.dumps(out).encode()})
    events.append([(await t)["type"] for t in two])


@route
async def threads(scope, receive, send):
    loop = asyncio.get_running_loop()
    import threading
    results = await asyncio.gather(*(loop.run_in_executor(None, threading.get_ident) for _ in range(4)))
    ok = threading.current_thread() is threading.main_thread() and threading.get_ident() not in results
    await respond(send, str(ok))


@route
async def sockets(scope, receive, send):
    """A client and a server of asyncio in the loop that serves."""
    async def handle(reader, writer):
        while line := await reader.readline():
            writer.write(line.upper())
            await writer.drain()
        writer.close()

    server = await asyncio.start_server(handle, "127.0.0.1", 0)
    async with server:
        host, port = server.sockets[0].getsockname()

        async def client(i):
            reader, writer = await asyncio.open_connection(host, port)
            seen = []
            for j in range(5):
                writer.write(b"line %d %d\n" % (i, j))
                seen.append(await reader.readline())
            writer.close()
            await writer.wait_closed()
            return seen == [b"LINE %d %d\n" % (i, j) for j in range(5)]

        results = await asyncio.gather(*(client(i) for i in range(10)))
    await respond(send, str(results.count(True)))


@route
async def sleep(scope, receive, send):
    await asyncio.sleep(float(scope["query_string"]))
    await respond(send, "slept")


@route
async def held(scope, receive, send):
    while not released():
        await asyncio.sleep(0.001)
    await respond(send, "released")


@route
async def spin(scope, receive, send):
    while True:
        pass


@route
async def forever(scope, receive, send):
    events.append("forever")
    try:
        await asyncio.sleep(3600)
    except asyncio.CancelledError:
        events.append("cancelled")
        raise


@route
async def lose(scope, receive, send):
    """Leaves the loop as an exception of a signal handler does that comes
    between the loop's taking of the next step of a task and that step."""
    async def lost():
        try:
            await asyncio.sleep(0)
        finally:
            events.append("lost")

    async def waiting():
        try:
            await task
        finally:
            events.append("waiting")
            print("events", *events, flush=True)
            events.clear()

    task = asyncio.create_task(lost())
    asyncio.create_task(waiting())
    await asyncio.sleep(0)
    loop = asyncio.get_running_loop()
    for handle in list(loop._ready):
        if handle._callback.__self__ is task:
            loop._ready.remove(handle)

    def interrupted():
        raise KeyboardInterrupt
    loop.call_soon(interrupted)
    await asyncio.sleep(60)


@route
async def leave(scope, receive, send):
    """Stops the event loop of the interpreter."""
    asyncio.get_running_loop().stop()
    await asyncio.sleep(3600)


@route
async def reach(scope, receive, send):
    """Tries to leave the sandbox."""
    import socket
    path, address, fd = scope["query_string"].decode().split(",")
    host, port = address.split(":")
    loop = asyncio.get_running_loop()

    def pair():
        a, b = socket.socketpair()
        with a, b:
            loop.add_reader(a, print)
            loop.remove_reader(a)

    out = []
    for name, f in (("open", lambda: open(path)),
                    ("connect", lambda: socket.create_connection((host, int(port)))),
                    ("add_reader", lambda: loop.add_reader(int(fd), print)),
                    ("pair", pair)):
        try:
            f()
            out.append(f"{name}: ok")
        except Exception as exc:
            out.append(f"{name}: {type(exc).__name__}")
    await respond(send, "\n".join(out))


def factory():
    return app


class Holder:
    app = staticmethod(app)


async def no_lifespan(scope, receive, send):
    if scope["type"] != "http":
        raise TypeError("only http")
    await respond(send, "without lifespan")


async def failing_startup(scope, receive, send):
    await receive()
    await send({"type": "lifespan.startup.failed", "message": "no database"})


async def slow_startup(scope, receive, send):
    tell("startup")
    await asyncio.sleep(3600)


async def raising_startup(scope, receive, send):
    await receive()
    raise LookupError("in the startup")


not_callable = 5
