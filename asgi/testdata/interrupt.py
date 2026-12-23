"""Applications for the tests of Ctrl-C in a Go program."""

import asyncio
import signal

print("SIGINT:", signal.getsignal(signal.SIGINT), flush=True)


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
        await asyncio.sleep(0.5)
    await send({"type": "http.response.start", "status": 200, "headers": []})
    await send({"type": "http.response.body", "body": b"done"})


def own():
    signal.signal(signal.SIGINT, lambda *args: print("own handler", flush=True))
    return app


def raising():
    signal.signal(signal.SIGINT, signal.default_int_handler)
    return app


def ignoring():
    signal.signal(signal.SIGINT, signal.SIG_IGN)
    return app


def default():
    signal.signal(signal.SIGINT, signal.SIG_DFL)
    return app
