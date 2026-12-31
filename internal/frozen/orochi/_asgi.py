"""The driver of orochi's ASGI server (the Go package asgi).

Each interpreter of the server runs serve() in its main thread, from its start
to its end: an asyncio event loop that also waits for the requests that Go
hands it. The Go side (internal/web/asgi) makes the scopes and is receive()
and send(); worker is its object.
"""

import asyncio
import concurrent.futures.thread as _threads
import functools
import selectors
import sys

from asyncio.futures import _copy_future_state
from orochi import _web

# run_in_executor below takes the place of these two. When a program or a tool has
# replaced one of them, its own is called instead.
_run_in_executor = asyncio.BaseEventLoop.run_in_executor
_submit = _threads.ThreadPoolExecutor.submit


class ClientDisconnected(OSError):
    """What send() raises once the client has disconnected."""


class _Selector(selectors._BaseSelectorImpl):
    """The selector of the loop: its select() waits in Go, for descriptors
    and for the server at once, and starts the tasks of new requests."""

    # FDWatcher (internal/vm) is its counterpart in Go.

    def __init__(self, worker):
        super().__init__()
        self._watch = worker.watch
        self.select = worker.select

    def select(self, timeout=None):  # abstract in the base; see __init__
        raise NotImplementedError

    def register(self, fileobj, events, data=None):
        key = super().register(fileobj, events, data)
        try:
            self._watch(key.fd, 0, events, key)
        except BaseException:
            super().unregister(fileobj)
            raise
        return key

    def unregister(self, fileobj):
        key = super().unregister(fileobj)
        self._watch(key.fd, key.events, 0, None)
        return key

    def modify(self, fileobj, events, data=None):
        try:
            old = self._fd_to_key[self._fileobj_lookup(fileobj)]
        except KeyError:
            raise KeyError(f"{fileobj!r} is not registered") from None
        key = old._replace(events=events, data=data)
        self._watch(key.fd, old.events, events, key)
        self._fd_to_key[key.fd] = key
        return key

    def close(self):
        for key in list(self._fd_to_key.values()):
            self.unregister(key.fd)
        super().close()


class _PollingSelector(selectors.DefaultSelector):
    """The selector where Go cannot watch descriptors (Windows): while there
    are any, it looks at them a hundred times a second."""

    def __init__(self, worker):
        super().__init__()
        self._wait = worker.select

    def select(self, timeout=None):
        if not self.get_map():
            return self._wait(timeout)
        ready = super().select(0)
        if ready:
            timeout = 0
        elif timeout is None or timeout > 0.01:
            timeout = 0.01
        self._wait(timeout)
        return ready or super().select(0)


class _Loop(asyncio.SelectorEventLoop):
    """asyncio's loop with that selector, which other threads wake without a
    socket."""

    _ssock = _csock = None

    def __init__(self, worker, selector):
        self._worker = worker
        self._write_to_self = worker.wake
        super().__init__(selector(worker))
        worker.attach(self)

    def _make_self_pipe(self):
        pass

    def _close_self_pipe(self):
        if self._csock is not None:
            super()._close_self_pipe()

    def run_in_executor(self, executor, func, *args):
        """Run func in a thread of the executor, as the base class does.

        A thread of a ThreadPoolExecutor gets the GIL at once, so that the
        future that this returns has the result already when func takes no
        longer than a moment (jobs.go in the Go package). The executor is used
        as its submit() uses it. When its threads are busy, they come to func only
        after the functions that they have: the loop goes on, and gives them more.
        """
        chosen = executor
        if chosen is None:
            chosen = self._default_executor  # None before the first call
        if (chosen is None or self._debug or self._closed
                or executor is None and self._executor_shutdown_called
                or getattr(type(chosen), "submit", None) is not _submit
                or "submit" in chosen.__dict__
                or asyncio.BaseEventLoop.run_in_executor is not _run_in_executor):
            return super().run_in_executor(executor, func, *args)
        worker = self._worker
        with chosen._shutdown_lock, _threads._global_shutdown_lock:
            takes = not (chosen._broken or chosen._shutdown or _threads._shutdown)
            if takes:
                busy = not chosen._idle_semaphore._value and len(chosen._threads) >= chosen._max_workers
                job = worker.job(func, args)
                task = chosen._resolve_work_item_task(func, args, {})
                chosen._work_queue.put(_threads._WorkItem(job, task))
                chosen._adjust_thread_count()
        if not takes:
            return super().run_in_executor(executor, func, *args)  # raises
        future = self.create_future()
        if worker.keep(job) if busy else worker.hand_over(job):
            _copy_future_state(job, future)
        else:
            future.add_done_callback(functools.partial(_job_unwanted, job))
            job.then(functools.partial(_job_over, future))
        return future

    def close(self):
        super().close()
        self._worker.dismiss()

    def set_task_factory(self, factory):
        super().set_task_factory(factory)
        self._worker.task_factory(factory)

    def add_signal_handler(self, sig, callback, *args):
        if self._csock is None:
            super()._make_self_pipe()  # signal.set_wakeup_fd needs it
        return super().add_signal_handler(sig, callback, *args)


def _job_unwanted(job, future):
    if future.cancelled():
        job.cancel()


def _job_over(future, job):
    """Give the end of the job to the future; any thread calls it."""
    loop = future.get_loop()
    try:
        if asyncio._get_running_loop() is loop:
            _copy_future_state(job, future)
        elif not loop.is_closed():
            loop.call_soon_threadsafe(_copy_future_state, job, future)
    except Exception:
        _threads._base.LOGGER.exception("exception calling callback for %r", job)


def _use_anyio(worker, backend):
    """AnyIO's module for asyncio is there, and threads run. Return whether it was
    looked at; else it is still being imported."""
    if getattr(backend.__spec__, "_initializing", False):
        return False
    from orochi import _anyio
    _anyio.use(backend, worker)
    return True


class _Lifespan:
    """The lifespan protocol with the application."""

    def __init__(self, app, mode, state, log):
        self.app = app
        self.mode = mode
        self.state = state
        self.log = log
        self.messages = asyncio.Queue()
        self.started = asyncio.Event()
        self.stopped = asyncio.Event()
        self.failure = None  # the message of a lifespan.*.failed
        self.error = None  # the exception of the application
        self.task = None

    async def run(self):
        scope = {
            "type": "lifespan",
            "asgi": {"version": "3.0", "spec_version": "2.0"},
            "state": self.state,
        }
        try:
            await self.app(scope, self.messages.get, self.send)
        except BaseException as exc:
            self.error = exc
            if isinstance(exc, (SystemExit, KeyboardInterrupt)):
                raise
        finally:
            self.started.set()
            self.stopped.set()

    async def send(self, message):
        match message["type"]:
            case "lifespan.startup.complete" | "lifespan.startup.failed" as kind:
                event = self.started
            case "lifespan.shutdown.complete" | "lifespan.shutdown.failed" as kind:
                event = self.stopped
                if not self.started.is_set():
                    raise RuntimeError(f"{kind!r} before the end of the startup")
            case kind:
                raise RuntimeError(f"unexpected ASGI message {kind!r}")
        if event.is_set():
            raise RuntimeError(f"unexpected ASGI message {kind!r}: it was sent before")
        if kind.endswith(".failed"):
            self.failure = message.get("message", "") or kind
        event.set()

    async def startup(self, talk):
        """Start the application; return the text of a failure, or None. With
        talk, the log says that it has no lifespan protocol."""
        if self.mode == "off":
            return None
        self.task = asyncio.get_running_loop().create_task(self.run())
        self.messages.put_nowait({"type": "lifespan.startup"})
        await self.started.wait()
        if self.failure is not None:
            return f"the startup of the application failed: {self.failure}"
        if self.error is not None:
            if self.mode == "on":
                return "the application failed in the lifespan protocol\n" + _web.text(self.error)
            # An application that raises does not support the protocol.
            if talk:
                self.log("The application appears not to support the ASGI "
                         f"lifespan protocol: {_web.line(self.error)}")
        return None

    async def shutdown(self):
        """Let the application end what it began."""
        if self.task is None or self.stopped.is_set():
            return
        self.messages.put_nowait({"type": "lifespan.shutdown"})
        await self.stopped.wait()
        if self.failure is not None:
            self.log(f"The shutdown of the application failed: {self.failure}")
        elif self.error is not None:
            self.log("Exception in the shutdown of the application\n" + _web.text(self.error))


async def _run(app, scope, receive, send, session):
    """The task of a request."""
    try:
        result = await app(scope, receive, send)
    except BaseException as exc:
        session.ended(None, exc)
    else:
        session.ended(result, None)


async def _serve(worker, name, factory, mode, talk):
    state = {}
    try:
        app = _web.load(name, factory)
        lifespan = _Lifespan(app, mode, state, worker.log)
        failure = await lifespan.startup(talk)
    except Exception as exc:
        failure = _web.text(exc)
    except SystemExit as exc:
        failure = f"the application left with SystemExit: {exc}"
    if failure is not None:
        worker.fail(failure)
        return

    def log_error(text, exc):
        worker.log(f"{text}\n{_web.text(exc)}")

    loop = asyncio.get_running_loop()
    stopped = loop.create_future()
    worker.start(loop, app, state, _run, stopped, log_error, ClientDisconnected)
    # From here on the loop starts a task for each request.
    if await stopped:
        # The time of the shutdown is over, and there are requests.
        tasks = worker.tasks()
        worker.log(f"Cancelled {len(tasks)} running request(s) at the end of the shutdown's time")
        for task in tasks:
            task.cancel("the server is shutting down")
        await asyncio.wait(tasks, timeout=0.5)
    await lifespan.shutdown()


def _end_lost_tasks(loop):
    """End the tasks that the loop, which an exception has left, will not run
    again.

    A signal handler of the application can raise between the loop's taking of
    the next step of a task and that step. The step is lost then, and the end
    of the loop, which cancels the tasks and waits for them, would wait for
    this one for ever: a task takes a cancellation at its next step.
    """
    queued = {id(getattr(handle._callback, "__self__", None)) for handle in loop._ready}
    for task in asyncio.all_tasks(loop):
        waiter = task._fut_waiter
        if id(task) in queued or waiter is not None and not waiter.done():
            continue
        try:
            task.get_coro().close()  # its finally blocks
        except BaseException as exc:
            loop.call_exception_handler({
                "message": "Exception in a task at the end of the event loop",
                "exception": exc, "task": task})
        # A task's own cancel() would wait for the step too.
        future = asyncio.Future if isinstance(task, asyncio.Future) else asyncio.futures._PyFuture
        future.cancel(task)


def serve(worker, name, factory, mode, talk):
    selector = _PollingSelector if sys.platform == "win32" else _Selector
    with asyncio.Runner(loop_factory=lambda: _Loop(worker, selector)) as runner:
        try:
            # Not runner.run(), which takes SIGINT: the signals are the
            # program's.
            runner.get_loop().run_until_complete(
                _serve(worker, name, factory, mode, talk))
        except BaseException:
            worker.closing()
            _end_lost_tasks(runner.get_loop())
            raise
        finally:
            worker.closing()
