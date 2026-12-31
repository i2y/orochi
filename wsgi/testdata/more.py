"""Applications of single tests."""

import io
import json


def respond(start_response, body):
    start_response("200 OK", [("Content-Length", str(len(body)))])
    return [body]


def environ(environ, start_response):
    seen = dict(environ)
    seen["wsgi.input"] = environ["wsgi.input"].read().decode()
    seen["type"] = type(environ).__name__
    return respond(start_response, json.dumps(seen, default=repr).encode())


# Ways through a whole body.
WAYS = [
    lambda f: [f.read(), f.read(), f.read(5), f.readline(), f.readlines(), list(f)],
    lambda f: [f.read(0), f.read(3), f.read(-1), f.read(None)],
    lambda f: [f.read(7) for _ in range(40)] + [f.read(100000), f.read(1 << 40)],
    lambda f: [f.readline() for _ in range(12)],
    lambda f: [f.readline(4) for _ in range(12)] + [f.readline(0), f.readline(-1), f.readline(None)],
    lambda f: [f.readlines(), f.readlines()],
    lambda f: [f.readlines(4), f.readlines(0), f.readlines(-1)],
    lambda f: [line for line in f],
    lambda f: [f.readline(), f.read(2), next(f, None), f.readline(3), f.readlines(1), f.read()],
]
body = b""


def reads(environ, start_response):
    """/keep keeps the body; then each way goes through wsgi.input and through
    an io.BytesIO with the same bytes."""
    global body
    f = environ["wsgi.input"]
    if environ["PATH_INFO"] == "/keep":
        body = f.read()
        return respond(start_response, str(len(WAYS)).encode())
    if environ["PATH_INFO"] == "/some":
        return respond(start_response, f.read(3))
    way = WAYS[int(environ["QUERY_STRING"])]
    got, want = way(f), way(io.BytesIO(body))
    if got == want:
        return respond(start_response, b"same")
    return respond(start_response, f"got {got!r:.500}\nwant {want!r:.500}".encode())


def turns(environ, start_response):
    return respond(start_response, b"x")
