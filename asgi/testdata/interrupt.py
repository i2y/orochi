"""Applications for the tests of Ctrl-C in a Go program."""

import asyncio
import os
import signal

print("SIGINT:", signal.getsignal(signal.SIGINT), flush=True)


def waiting(ends):
    """An application whose requests of /slow run until ends() is true."""
    async def app(scope, receive, send):
        if scope["type"] == "lifespan":
            while True:
                kind = (await receive())["type"]
                if kind == "lifespan.shutdown":
                    print("shutdown", flush=True)
                await send({"type": kind + ".complete"})
                if kind == "lifespan.shutdown":
                    return
        if scope["path"] == "/slow":
            print("running", flush=True)
            while not ends():
                await asyncio.sleep(0.01)
        await send({"type": "http.response.start", "status": 200, "headers": []})
        await send({"type": "http.response.body", "body": b"done"})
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


def ignoring():
    signal.signal(signal.SIGINT, signal.SIG_IGN)
    return app


def default():
    signal.signal(signal.SIGINT, signal.SIG_DFL)
    return app
