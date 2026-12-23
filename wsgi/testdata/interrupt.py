"""Applications for the tests of Ctrl-C in a Go program."""

import atexit
import signal
import time

print("SIGINT:", signal.getsignal(signal.SIGINT), flush=True)
atexit.register(print, "atexit", flush=True)


def app(environ, start_response):
    print("running", flush=True)
    time.sleep(0.5)
    start_response("200 OK", [("Content-Type", "text/plain")])
    return [b"done"]


def own():
    signal.signal(signal.SIGINT, lambda *args: print("own handler", flush=True))
    return app


def raising():
    signal.signal(signal.SIGINT, signal.default_int_handler)
    return app
