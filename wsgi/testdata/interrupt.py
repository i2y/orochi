"""Applications for the tests of Ctrl-C in a Go program."""

import atexit
import os
import signal
import time

print("SIGINT:", signal.getsignal(signal.SIGINT), flush=True)
atexit.register(print, "atexit", flush=True)


def waiting(ends):
    """An application whose requests run until ends() is true."""
    def app(environ, start_response):
        print("running", flush=True)
        while not ends():
            time.sleep(0.01)
        start_response("200 OK", [("Content-Type", "text/plain")])
        return [b"done"]
    return app


def stopping():
    # The Go program makes the file when it has the signal and ends its server.
    return os.path.exists(os.environ["OROCHI_TEST_STOPPING"])


app = waiting(stopping)


def own():
    handled = []

    def handler(*args):
        # Not with print: the signal may come while print("running") still holds
        # the lock of stdout's buffer, and a second print then raises RuntimeError.
        os.write(1, b"own handler\n")
        handled.append(True)

    signal.signal(signal.SIGINT, handler)
    return waiting(lambda: handled and stopping())


def raising():
    signal.signal(signal.SIGINT, signal.default_int_handler)
    return waiting(lambda: False)
