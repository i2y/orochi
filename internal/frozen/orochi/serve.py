"""Serve an ASGI or WSGI application.

    python -m orochi.serve [options] module:attribute

or, in a program,

    import orochi.serve

    if __name__ == "__main__":
        orochi.serve.run("module:attribute")

The server is Go's net/http, in this process. The application runs in one or
more interpreters of its own, each with its own GIL, event loop and copy of
the application: a global variable of the application is one per interpreter,
as it is one per process with the worker processes of another server.

The server sets GOGC, the percentage of Go's garbage collector, to 200, unless
the environment has the variable. GOGC=500 gives a plain ASGI application some
percent more requests, for more memory.

SIGINT (Ctrl-C) and SIGTERM end it, once the requests that run have ended. A
second SIGINT does not wait for them.
"""

import json
import os
import sys

try:
    import _orochi_serve
except ImportError:
    raise ImportError(
        "this program has no web server: a Go program gets it with "
        'import _ "github.com/i2y/orochi/serve"', name="_orochi_serve") from None

__all__ = ["run"]

_START_FAILED = 3  # uvicorn's status, too


def run(app, *, host="127.0.0.1", port=8000, interpreters=1, threads=1,
        wsgi=False, factory=False, lifespan="auto", root_path="",
        access_log=False, certfile=None, keyfile=None, h2c=False,
        timeout_graceful_shutdown=30, forwarded_allow_ips=None):
    """Serve app until a signal ends the server.

    app is the name of the application, "module:attribute", which each
    interpreter imports, or the application itself, which then runs in this
    interpreter, and only here.

    interpreters is the number of interpreters; 0 is one for each CPU.
    threads is the number of requests that an interpreter runs at once with
    wsgi=True. With factory=True, app is a function that returns the
    application. root_path is the path below which a proxy has the
    application. With certfile, a file with a certificate and its chain in
    PEM form, and keyfile, unless certfile has the key too, the server speaks
    HTTPS and HTTP/2. With h2c=True and no certfile, it speaks HTTP/2 without
    TLS beside HTTP/1.1, for a proxy that begins with HTTP/2 at once ("prior
    knowledge"). Requests have timeout_graceful_shutdown seconds to end when
    the server ends, or, with None, any time. forwarded_allow_ips are the
    addresses and networks, with commas, of the proxies whose X-Forwarded-For
    and X-Forwarded-Proto count, or "*" for all; by default
    $FORWARDED_ALLOW_IPS or 127.0.0.1.

    When the application cannot start, the reason goes to stderr, and
    SystemExit is raised.

    When app is the application itself, and it computes for ever or does not
    end its lifespan, the server does not end before the third SIGINT.
    """
    options = {
        "host": _text("host", host), "port": _number("port", port, 65535),
        "interpreters": _number("interpreters", interpreters, 1024),
        "threads": _number("threads", threads, 1024), "wsgi": bool(wsgi),
        "lifespan": lifespan, "root_path": _text("root_path", root_path),
        "access_log": bool(access_log),
        "certfile": os.fsdecode(certfile or ""),
        "keyfile": os.fsdecode(keyfile or ""), "h2c": bool(h2c),
    }
    if lifespan not in ("auto", "on", "off"):
        raise ValueError(f'lifespan must be "auto", "on" or "off", not {lifespan!r}')
    if keyfile and not certfile:
        raise ValueError("a keyfile needs a certfile")
    if h2c and certfile:
        raise ValueError("h2c is HTTP/2 without TLS, and a certfile is for TLS, "
                         "which has HTTP/2 anyway")
    if root_path and (root_path[0] != "/" or root_path[-1] == "/"):
        raise ValueError(f"root_path must begin with a slash and not end with one: {root_path!r}")
    if timeout_graceful_shutdown is not None:
        timeout = float(timeout_graceful_shutdown)
        if not 0 <= timeout <= 1e6:
            raise ValueError("timeout_graceful_shutdown must be a number of seconds")
        options["timeout_graceful_shutdown"] = timeout
    if forwarded_allow_ips is None:
        forwarded_allow_ips = os.environ.get("FORWARDED_ALLOW_IPS", "127.0.0.1")
    elif not isinstance(forwarded_allow_ips, str):
        forwarded_allow_ips = ",".join(forwarded_allow_ips)
    options["forwarded_allow_ips"] = forwarded_allow_ips

    if isinstance(app, str):
        module, _, attribute = app.partition(":")
        if not module or not attribute:
            raise ValueError(f'the application must be "module:attribute", not {app!r}')
        options["app"] = app
        options["factory"] = bool(factory)
        app = None
    else:
        if interpreters != 1:
            raise ValueError("to run in several interpreters, the application "
                             'must be a name, "module:attribute"')
        if factory:
            app = app()
        if not callable(app):
            raise TypeError(f"the application {app!r} is not callable")
    if os.name == "nt":
        environ = [f"{k}={v}".encode() for k, v in os.environ.items()]
    else:
        environ = [k + b"=" + v for k, v in os.environb.items()]
    server = _orochi_serve.listen(json.dumps(options), app, list(sys.path),
                                  list(sys.argv), environ)
    try:
        with _Signals(server):
            failure = server.run()
    except KeyboardInterrupt:
        return
    if failure is not None:
        print(f"orochi.serve: {failure}", file=sys.stderr, flush=True)
        raise SystemExit(_START_FAILED)


def _text(name, value):
    if not isinstance(value, str):
        raise TypeError(f"{name} must be a str, not {type(value).__name__}")
    return value


def _number(name, value, most):
    value = int(value)
    if not 0 <= value <= most:
        raise ValueError(f"{name} must be from 0 to {most}, not {value}")
    return value


class _Signals:
    """SIGINT and SIGTERM stop the server, while it runs in the main thread;
    afterwards they do what they did before."""

    def __init__(self, server):
        self.server = server
        self.caught = []
        self.interrupts = 0
        self.old = {}

    def __enter__(self):
        import threading
        try:
            import signal
        except ImportError:  # Windows: Go takes Ctrl-C
            return
        if threading.current_thread() is threading.main_thread():
            for number in (signal.SIGINT, signal.SIGTERM):
                self.old[number] = signal.signal(number, self.stop)

    def stop(self, number, frame):
        import signal
        self.caught.append(number)
        if number == signal.SIGINT:
            self.interrupts += 1
            if self.interrupts > 2:
                # Code of the application may hold this thread.
                raise KeyboardInterrupt
        self.server.stop(self.interrupts > 1)

    def __exit__(self, *exc):
        if self.old:
            import signal
            for number, handler in self.old.items():
                signal.signal(number, signal.SIG_DFL if handler is None else handler)
            for number in reversed(self.caught):
                signal.raise_signal(number)


def main(argv=None):
    import argparse

    parser = argparse.ArgumentParser(
        prog=f"{os.path.basename(sys.executable or '') or 'python'} -m orochi.serve",
        description="Serve an ASGI application, such as those of FastAPI and "
        "Starlette, or, with --wsgi, a WSGI application, such as those of "
        "Django and Flask.",
    )
    parser.add_argument(
        "app", metavar="module:attribute",
        help='the application, as in "main:app"',
    )
    parser.add_argument(
        "--host", default="127.0.0.1",
        help="the address to listen at (default: %(default)s)",
    )
    parser.add_argument(
        "--port", type=int, default=8000,
        help="the port to listen at, or 0 for a free one (default: %(default)s)",
    )
    parser.add_argument(
        "--interpreters", type=int, default=1, metavar="N",
        help="the number of interpreters that run the application, each with "
        "its own copy of it; 0 is one for each CPU (default: %(default)s)",
    )
    parser.add_argument(
        "--wsgi", action="store_true",
        help="the application is one of WSGI",
    )
    parser.add_argument(
        "--threads", type=int, default=1, metavar="N",
        help="the number of requests that an interpreter runs at once with "
        "--wsgi (default: %(default)s)",
    )
    parser.add_argument(
        "--factory", action="store_true",
        help="the attribute is a function that returns the application",
    )
    parser.add_argument(
        "--lifespan", choices=("auto", "on", "off"), default="auto",
        help="whether an ASGI application has a lifespan (default: %(default)s)",
    )
    parser.add_argument(
        "--root-path", default="", metavar="PATH",
        help="the path below which a proxy has the application",
    )
    parser.add_argument(
        "--access-log", action="store_true",
        help="write a line to stdout for each request",
    )
    parser.add_argument(
        "--certfile", metavar="FILE",
        help="serve HTTPS, with the certificate in FILE (PEM)",
    )
    parser.add_argument(
        "--keyfile", metavar="FILE",
        help="the key of the certificate, when it is not in the same file",
    )
    parser.add_argument(
        "--h2c", action="store_true",
        help="speak HTTP/2 without TLS, too, for a proxy that uses it",
    )
    parser.add_argument(
        "--timeout-graceful-shutdown", type=float, default=30, metavar="SECONDS",
        help="how long the requests that run have to end when the server "
        "ends (default: %(default)s)",
    )
    parser.add_argument(
        "--forwarded-allow-ips", metavar="ADDRESSES",
        help="the proxies whose X-Forwarded-For and X-Forwarded-Proto count: "
        "addresses and networks, with commas, or * (default: "
        "$FORWARDED_ALLOW_IPS or 127.0.0.1)",
    )
    args = vars(parser.parse_args(argv))
    try:
        run(args.pop("app"), **args)
    except (OSError, ValueError) as exc:
        hint = ""
        if isinstance(exc, PermissionError) and "by the sandbox" in str(exc):
            hint = " (orochi --sandbox-log names the flag that allows it)"
        parser.exit(1, f"orochi.serve: {exc}{hint}\n")


if __name__ == "__main__":
    main()
