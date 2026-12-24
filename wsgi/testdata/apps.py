"""WSGI applications for the tests of package wsgi. They run under wsgiref on
CPython too."""

import json
import sys
import threading
import time

try:
    # A test that has to know when a request runs: tell says it, and released
    # is true when the test lets the requests of /held go.
    from testhost import released, tell
except ImportError:
    def released():
        return True

    def tell(what):
        pass

events = []
routes = {}


def route(f):
    routes["/" + f.__name__] = f
    return f


def app(environ, start_response):
    handler = routes.get(environ["PATH_INFO"])
    if handler is None:
        return respond(start_response, "no route " + environ["PATH_INFO"], "404 Not Found")
    tell(environ["PATH_INFO"])
    return handler(environ, start_response)


def respond(start_response, body, status="200 OK", headers=()):
    if isinstance(body, str):
        body = body.encode()
    start_response(status, [("Content-Type", "text/plain"), ("Content-Length", str(len(body))), *headers])
    return [body]


@route
def plain(environ, start_response):
    return respond(start_response, "Hello, World!")


@route
def environ(environ, start_response):
    # What is another value in each run, or only wsgiref's or only ours.
    skip = {"SERVER_SOFTWARE", "SERVER_PORT", "REMOTE_PORT", "SERVER_NAME", "REMOTE_HOST", "REQUEST_URI",
            "wsgi.input_terminated"}
    if environ.get("CONTENT_TYPE") == "text/plain":
        skip.add("CONTENT_TYPE")  # wsgiref's default
    if environ.get("CONTENT_LENGTH") == "":
        skip.add("CONTENT_LENGTH")  # which can be empty or missing
    seen = {k: v if isinstance(v, (str, bool, tuple)) else "an object"
            for k, v in environ.items()
            if k not in skip and (k.startswith(("HTTP_", "wsgi.", "SERVER_", "REMOTE_", "CONTENT_"))
                                  or k in ("REQUEST_METHOD", "SCRIPT_NAME", "PATH_INFO", "QUERY_STRING", "REQUEST_URI"))}
    return respond(start_response, json.dumps(seen, sort_keys=True))


@route
def echo(environ, start_response):
    length = environ.get("CONTENT_LENGTH")
    body = environ["wsgi.input"].read(int(length)) if length else b""
    return respond(start_response, body)


@route
def read_all(environ, start_response):
    """Reads to the end that wsgi.input_terminated promises."""
    return respond(start_response, environ["wsgi.input"].read())


@route
def reads(environ, start_response):
    f = environ["wsgi.input"]
    if environ["QUERY_STRING"] == "lines":
        out = [f.readline(), f.readline(3), f.readline(0), f.readlines(4), f.read(2), next(f), list(f), f.read(), f.readline(),
               f.readlines(), f.read(5)]
    else:
        out = [f.read(0), f.read(3), f.read(1000), f.read(), f.read(-1)]
    return respond(start_response, repr(out))


@route
def generator(environ, start_response):
    """Calls start_response with the first block."""
    start_response("200 OK", [("Content-Type", "text/plain")])
    yield b""
    yield b"one "
    yield b"two"


@route
def writes(environ, start_response):
    write = start_response("201 Made", [("X-A", "1")])
    write(b"by write ")
    write(b"")
    return [b"and ", b"returned"]


class Closing:
    def __init__(self, blocks, fail=False):
        self.blocks = blocks
        self.fail = fail

    def __iter__(self):
        for block in self.blocks:
            if isinstance(block, Exception):
                raise block
            yield block

    def close(self):
        events.append("closed")
        if self.fail:
            raise ValueError("in close")


@route
def closing(environ, start_response):
    start_response("200 OK", [])
    return Closing([b"ab", b"cd"])


@route
def closing_raises(environ, start_response):
    start_response("200 OK", [("Content-Length", "4")])
    return Closing([b"ab", b"cd"], fail=True)


@route
def raises_first(environ, start_response):
    start_response("200 OK", [("X-A", "1")])
    return Closing([ValueError("before the first block")])


@route
def raises_late(environ, start_response):
    start_response("200 OK", [("Content-Length", "10")])
    return Closing([b"12345", ValueError("after the first block")])


@route
def raises(environ, start_response):
    raise ValueError("before the start")


@route
def exits(environ, start_response):
    sys.exit("bye")


@route
def take_events(environ, start_response):
    seen = events[:]
    events.clear()
    return respond(start_response, json.dumps(seen))


@route
def exc_info(environ, start_response):
    start_response("200 OK", [("X-A", "1")])
    try:
        raise ValueError("replaced")
    except ValueError:
        start_response("500 Oops", [("X-B", "2")], sys.exc_info())
    return [b"error page"]


@route
def exc_info_late(environ, start_response):
    write = start_response("200 OK", [("Content-Length", "10")])
    write(b"12345")
    try:
        raise ValueError("too late")
    except ValueError:
        start_response("500 Oops", [], sys.exc_info())
    return [b"never"]


@route
def nothing(environ, start_response):
    return []


@route
def none(environ, start_response):
    start_response("200 OK", [])


@route
def empty(environ, start_response):
    start_response("200 OK", [])
    return []


@route
def no_content(environ, start_response):
    start_response("204 No Content", [])
    return []


@route
def status(environ, start_response):
    start_response(environ["QUERY_STRING"].replace("+", " "), [("Content-Length", "2")])
    return [b"ok"]


@route
def headers(environ, start_response):
    start_response("200 OK", [("Set-Cookie", "a=1"), ("x-empty", ""), ("set-cookie", "b=2"), ("X-Latin", "\xe9\xff"),
                              ("Content-Length", "0")])
    return [b""]


@route
def hop_by_hop(environ, start_response):
    start_response("200 OK", [("Transfer-Encoding", "chunked"), ("Keep-Alive", "5"), ("Connection", "close"), ("Upgrade", "x")])
    return [b"ab", b"cd"]


@route
def long(environ, start_response):
    start_response("200 OK", [("Content-Length", "3")])
    return [b"12", b"345", b"6"]


@route
def short(environ, start_response):
    start_response("200 OK", [("Content-Length", "10")])
    return [b"12345"]


@route
def file(environ, start_response):
    import io
    start_response("200 OK", [])
    f = io.BytesIO(b"0123456789" * 10000)
    return environ["wsgi.file_wrapper"](f, 4096)


BAD = {
    "status_int": (200, []),
    "status_short": ("200", []),
    "status_text": ("abc OK", []),
    "status_space": ("200OK", []),
    "status_line": ("200 OK\r\nX: y", []),
    "status_small": ("100 Continue", []),
    "headers_tuple": ("200 OK", ()),
    "headers_none": ("200 OK", None),
    "header_bytes": ("200 OK", [(b"a", "b")]),
    "header_value_int": ("200 OK", [("a", 5)]),
    "header_one": ("200 OK", [("a",)]),
    "header_name": ("200 OK", [("a b", "c")]),
    "header_lines": ("200 OK", [("a", "b\r\nc: d")]),
    "header_wide": ("200 OK", [("a", "\u3042")]),
    "length": ("200 OK", [("Content-Length", "x")]),
    "no_arguments": (),
}


@route
def bad(environ, start_response):
    try:
        start_response(*BAD[environ["QUERY_STRING"]])
    except Exception as exc:
        return respond(start_response, f"{type(exc).__name__}: {exc}")
    return [b"accepted"]


@route
def bad_twice(environ, start_response):
    start_response("200 OK", [])
    start_response("200 OK", [])
    return [b"accepted"]


@route
def bad_block(environ, start_response):
    start_response("200 OK", [])
    return ["text"]


@route
def bad_write(environ, start_response):
    write = start_response("200 OK", [])
    out = []
    for arg in ("text", bytearray(b"x"), None):
        try:
            write(arg)
        except Exception as exc:
            out.append(f"{type(exc).__name__}: {exc}")
    return ["\n".join(out).encode()]


kept = []
came = threading.Condition()
inside = most = 0
alone = False


@route
def keep(environ, start_response):
    kept[:] = [environ["wsgi.input"], start_response("200 OK", [])]
    return [b"kept"]


@route
def use_kept(environ, start_response):
    out = []
    for f in (kept[0].read, kept[0].readline, lambda: list(kept[0]), lambda: kept[1](b"x")):
        try:
            out.append(repr(f()))
        except Exception as exc:
            out.append(f"{type(exc).__name__}: {exc}")
    return respond(start_response, "\n".join(out))


gate = threading.Event()


@route
def stream(environ, start_response):
    start_response("200 OK", [("Content-Type", "text/event-stream")])
    yield b"first"
    gate.wait(10)
    yield b"last"


@route
def open_gate(environ, start_response):
    gate.set()
    return respond(start_response, "opened")


@route
def big(environ, start_response):
    start_response("200 OK", [])

    def blocks():
        try:
            for i in range(int(environ["QUERY_STRING"])):
                yield b"x" * 65536
                events.append(i)
        finally:
            events.append("end")
    return blocks()


@route
def big_write(environ, start_response):
    write = start_response("200 OK", [])
    try:
        for i in range(int(environ["QUERY_STRING"])):
            write(b"x" * 65536)
    except OSError as exc:
        events.append(type(exc).__name__)
        raise
    return []


@route
def sleep(environ, start_response):
    time.sleep(float(environ["QUERY_STRING"]))
    return respond(start_response, "slept")


@route
def held(environ, start_response):
    while not released():
        time.sleep(0.001)
    return respond(start_response, "released")


@route
def spin(environ, start_response):
    while True:
        pass


@route
def thread(environ, start_response):
    current = threading.current_thread()
    return respond(start_response, f"{current is threading.main_thread()} {current.name}")


@route
def errors(environ, start_response):
    print("to wsgi.errors", file=environ["wsgi.errors"], flush=True)
    return respond(start_response, "written")


@route
def ends(environ, start_response):
    raise KeyboardInterrupt


@route
def swap_header(environ, start_response):
    """The list of the headers is the server's from the call on."""
    headers = [("X-A", "1")]
    start_response("200 OK", headers)
    headers.append(("X-B", "2"))
    return [b"ok"]


@route
def exc_info_bad(environ, start_response):
    write = start_response("200 OK", [])
    write(b"x")
    out = []
    for info in ((1, 2), 5, (None, None, None), [1, 2, 3]):
        try:
            start_response("500 Oops", [], info)
        except Exception as exc:
            out.append(f"{type(exc).__name__}: {exc}")
    return ["\n".join(out).encode()]


@route
def read_late(environ, start_response):
    """Reads its body after the response has begun."""
    start_response("200 OK", [("Content-Type", "text/plain")])
    yield b"begun "
    yield environ["wsgi.input"].read()


@route
def read_fails(environ, start_response):
    try:
        body = environ["wsgi.input"].read()
    except OSError as exc:
        events.append(type(exc).__name__)
        raise
    return respond(start_response, body)


@route
def read_caught(environ, start_response):
    try:
        environ["wsgi.input"].read()
    except OSError as exc:
        return respond(start_response, type(exc).__name__, "499 Gone")
    return respond(start_response, "all")


@route
def in_threads(environ, start_response):
    """The most requests that were in the application at once, once there were
    as many as the query says."""
    global inside, most, alone
    with came:
        inside += 1
        most = max(most, inside)
        came.notify_all()
        if not alone:  # after a minute, which only ends a test that would hang
            alone = not came.wait_for(lambda: most >= int(environ["QUERY_STRING"]), 60)
    time.sleep(0.05)  # for one more than there may be
    with came:
        inside -= 1
    return respond(start_response, str(most))


def factory():
    return app


def valid(environ, start_response):
    """Under wsgiref.validate, which looks at both sides."""
    from wsgiref.validate import validator

    def inner(environ, start_response):
        f = environ["wsgi.input"]
        out = [f.read(3), f.readline(), f.readline(2), f.readlines(), list(f)]
        environ["wsgi.errors"].write("")
        environ["wsgi.errors"].flush()
        environ["wsgi.errors"].writelines([])
        start_response("200 OK", [("Content-Type", "text/plain")])
        return [repr(out).encode()]
    return validator(inner)(environ, start_response)


not_callable = 5

if __name__ == "__main__":
    # The server whose answers wsgiref.txt has.
    from wsgiref.handlers import BaseHandler
    from wsgiref.simple_server import WSGIRequestHandler, make_server

    # The page for an error is each server's own: only the status is compared.
    BaseHandler.error_headers = [("Content-Type", "text/plain; charset=utf-8")]
    BaseHandler.error_body = b"Internal Server Error"

    class Handler(WSGIRequestHandler):
        def log_message(self, *args):
            pass

    server = make_server("127.0.0.1", 0, app, handler_class=Handler)
    print(f"running on http://127.0.0.1:{server.server_port}", file=sys.stderr, flush=True)
    server.serve_forever()
