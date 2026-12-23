"""Applications for the tests of Ctrl-C in a Go program."""

import atexit
import os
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
    # Not with print: the signal may come while print("running") still holds the
    # lock of stdout's buffer, and a second print then raises RuntimeError.
    signal.signal(signal.SIGINT, lambda *args: os.write(1, b"own handler\n"))
    return app


def raising():
    signal.signal(signal.SIGINT, signal.default_int_handler)
    return app
