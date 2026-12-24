"""An application that awaits functions of the program that serves it."""

import asyncio

import host

started = []


async def app(scope, receive, send):
    if scope["type"] == "lifespan":
        await receive()
        started.append(await host.double(21))
        await send({"type": "lifespan.startup.complete"})
        await receive()
        host.note(f"shutdown {await host.double(4)}")
        await send({"type": "lifespan.shutdown.complete"})
        return
    query = scope["query_string"].decode()
    match scope["path"]:
        case "/double":
            text = str(await host.double(int(query)))
        case "/meet":
            text = await host.meet(int(query))
        case "/startup":
            text = str(started)
        case "/descriptors":
            # What the loop watches while calls of the host run.
            loop = asyncio.get_running_loop()
            tasks = [loop.create_task(host.meet(11)) for i in range(10)]
            await asyncio.sleep(0)
            text = str(len(loop._selector.get_map()))
            await asyncio.gather(host.meet(11), *tasks)
        case "/timeout":
            try:
                async with asyncio.timeout(0.01):
                    await host.forever()
            except TimeoutError:
                text = "timeout"
        case "/other_loop":
            # An event loop of asyncio in another thread.
            text = str(await asyncio.to_thread(lambda: asyncio.run(host.double(5))))
        case "/attach":
            # The worker's functions are not the application's.
            worker = asyncio.get_running_loop()._worker
            try:
                worker.attach(asyncio.get_running_loop())
            except TypeError as exc:
                text = str(exc)
        case "/repeat":
            for i in range(int(query)):
                await host.nothing()
            text = "done"
        case "/repeat_sync":
            for i in range(int(query)):
                await asyncio.to_thread(host.nothing_sync)
            text = "done"
        case "/repeat_many":
            for i in range(0, int(query), 100):
                await asyncio.gather(*[host.nothing() for j in range(100)])
            text = "done"
        case "/forever":
            await host.forever()
        case "/no_task":
            # The next request ends the loop.
            def no_task(loop, coro, **kwargs):
                coro.close()
                raise SystemExit("no task")
            loop = asyncio.get_running_loop()
            loop.set_task_factory(no_task)
            loop.call_later(0.01, host.block)
            try:
                await host.gate()
            finally:
                await host.meet(1)
                host.note("cleaned up")
        case "/leave":
            asyncio.get_running_loop().stop()
            await asyncio.sleep(100)
    await send({"type": "http.response.start", "status": 200, "headers": []})
    await send({"type": "http.response.body", "body": text.encode()})
