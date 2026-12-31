"""AnyIO's functions in threads (anyio.to_thread.run_sync, which Starlette and
FastAPI call for each def function) on the event loop of packages asgi and
orochi.serve: a thread of the loop's own gets the GIL at once, and a short function is
done before the loop goes on (crew.go and jobs.go in the Go package).

use() replaces one function of AnyIO's backend for asyncio when it is one that this
module knows. AnyIO's limiter, its cancel scopes and what a thread knows of its loop
(from_thread) stay in force. Calls in a cancelled scope, those that can be abandoned,
those with a limiter of another kind and those on other loops are left to AnyIO's own
function, which has its threads for them.
"""

import asyncio
import threading
from contextvars import Context

# The digests (below) of the source text of what the functions here take the place
# of or rely on. The first is that of AnyIO 4.16.0, whose threads belong to the
# task that has started the first call, the other that of 4.17.0, which has a pool.
# scripts/anyio/digest.py prints that of another version, and what has changed.
_TASK_THREADS = "2a145d89283c5fed3edcc0fde89f9c833a159393ccb026fe8c1798d3b732be9c"
_POOL_THREADS = "cde9e6f956c369f6722adfc44bcf9f47aa9287de783daa26b90a86ab76282851"


class _Unknown(Exception):
    """This is not AnyIO as this module knows it."""


def _indent(line):
    return len(line) - len(line.lstrip())


def _text(module, lines, f):
    """The source text of a function that module defines, with its decorators."""
    f = getattr(f, "__func__", f)  # of a classmethod
    f = getattr(f, "fget", f)  # of a property
    f = getattr(f, "__wrapped__", f)  # of a context manager
    code = getattr(f, "__code__", None)
    if code is None or code.co_filename != module.__spec__.origin:
        raise _Unknown  # a tool has replaced it
    first = last = code.co_firstlineno - 1
    while not lines[last].lstrip().startswith(("def ", "async def ")):
        last += 1  # a decorator
    outer = _indent(lines[last])
    last += 1
    while last < len(lines) and (not lines[last].strip() or _indent(lines[last]) > outer
                                 or lines[last].lstrip().startswith(")")):
        last += 1
    return "".join(lines[first:last]).rstrip()


def texts(backend):
    """What the function here takes the place of or relies on in AnyIO's module
    anyio._backends._asyncio: the names, with their source text."""
    from anyio._core import _eventloop

    found = {}

    def add(module, *owners):
        lines = module.__loader__.get_source(module.__name__).splitlines(True)
        for owner, names in owners:
            for name in names.split():
                found[f"{owner.__name__}.{name}"] = _text(module, lines, vars(owner)[name])

    if hasattr(backend, "WorkerThreadPool"):
        threads = [(backend.WorkerThread, "__init__ _report_result _run_job run"),
                   (backend.WorkerThreadPool, "__init__ submit")]
    else:
        threads = [(backend.WorkerThread, "__init__ _report_result run")]
    add(backend, *threads,
        (backend.AsyncIOBackend, "run_sync_in_worker_thread checkpoint checkpoint_if_cancelled"
         " cancel_shielded_checkpoint current_default_thread_limiter check_cancelled"
         " run_async_from_thread run_sync_from_thread"),
        (backend.CapacityLimiter, "acquire_on_behalf_of acquire_on_behalf_of_nowait"
         " release_on_behalf_of _notify_next_waiter"),
        (backend.CancelScope, "cancel_called shield"))
    add(_eventloop, (_eventloop, "claim_worker_thread set_current_async_library"))
    return found


def digest(backend):
    """The digest of these texts."""
    from _sha2 import sha256
    return sha256("\n".join(texts(backend).values()).encode()).hexdigest()


def use(backend, worker):
    """Replace the function, if it is known. backend is AnyIO's module, and worker
    that of the loop, which runs."""
    try:
        found = digest(backend)
    except Exception:  # not the module that this one knows
        return False
    if found == _TASK_THREADS:
        worker.idle(backend.WorkerThread.MAX_IDLE_TIME)
        # Its threads are as the one that starts them, which is the loop's: no daemons,
        # and so the end of the interpreter waits for the functions that still run.
        _replace(backend, worker, "run", None, lambda task: task, _wait_or_leave(backend))
    elif found == _POOL_THREADS:
        worker.idle(backend._threadpool.max_idle_time)
        _replace(backend, worker, "_run_job", True, lambda task: object(), _wait_to_the_end(backend))
    else:
        return False
    return True


def _raised(exc):
    """The exception that a call raises for the one of its function."""
    if isinstance(exc, StopIteration):
        new = RuntimeError("coroutine raised StopIteration")
        new.__cause__ = exc
        return new
    return exc


class WorkerThread(threading.Thread):
    """A thread of the loop's own, with the name that AnyIO gives its threads."""

    def __init__(self, work, hand, daemon):
        super().__init__(target=work, args=(hand,), name="AnyIO worker thread", daemon=daemon, context=Context())


def _replace(backend, worker, name, daemon, borrower_of, wait):
    """name is that of the function in which AnyIO's threads call the functions, for
    tracebacks; daemon is as Thread() takes it; borrower_of(task) borrows the token;
    and wait(loop, job) waits for a job that is not over."""
    from anyio.lowlevel import EventLoopToken

    io = backend.AsyncIOBackend
    own = vars(io)["run_sync_in_worker_thread"].__func__
    limiter_type = backend.CapacityLimiter
    state_of = backend._task_states.get
    set_library = backend.set_current_async_library
    threadlocals = backend.threadlocals
    get_loop, current_task = asyncio.get_running_loop, asyncio.current_task
    copy_context = backend.copy_context
    call = worker.call

    def work(hand):
        # What this thread knows for from_thread. Nothing runs in it between two calls.
        threadlocals.current_token = EventLoopToken(io, loop)
        following, returned = hand.next, hand.returned
        try:
            while (item := following()) is not None:
                context, func, args, threadlocals.current_cancel_scope = item
                try:
                    returned(context.run(func, *args))
                except BaseException as exc:
                    hand.raised(_raised(exc))
                # An idle thread keeps nothing of a call alive.
                item = context = func = args = threadlocals.current_cancel_scope = None
        finally:
            hand.leave()

    def start(hand):
        WorkerThread(work, hand, daemon).start()

    async def run_sync_in_worker_thread(cls, func, args, abandon_on_cancel=False, limiter=None):
        limiter = limiter or cls.current_default_thread_limiter()
        task = current_task()
        if (abandon_on_cancel or get_loop() is not loop or type(limiter) is not limiter_type
                or getattr(task, "_must_cancel", True)):
            return await own(cls, func, args, abandon_on_cancel, limiter)
        scope = None
        if (state := state_of(task)) is not None:
            scope = outer = state.cancel_scope
            while outer is not None:
                if outer._cancel_called:
                    return await own(cls, func, args, abandon_on_cancel, limiter)
                if outer._shield:
                    break
                outer = outer._parent_scope
        borrower = borrower_of(task)
        if limiter._wait_queue or len(limiter._borrowers) >= limiter._total_tokens:
            await limiter.acquire_on_behalf_of(borrower)
        else:
            limiter.acquire_on_behalf_of_nowait(borrower)
        try:
            context = copy_context()
            context.run(set_library, None)
            job = call((context, func, args, scope), start)
            if not job.over():
                await wait(loop, job)
            return job.outcome()
        finally:
            limiter.release_on_behalf_of(borrower)

    loop = get_loop()
    # The close of the loop ends the idle threads. If nobody closes it, the end of the
    # interpreter does, before it waits for them.
    threading._register_atexit(worker.dismiss)
    work.__code__ = work.__code__.replace(co_name=name)
    run_sync_in_worker_thread.__qualname__ = own.__qualname__
    io.run_sync_in_worker_thread = classmethod(run_sync_in_worker_thread)


def _calls(loop, function):
    """What job.then takes to let the loop call the function."""
    def over(job):
        try:
            loop.call_soon_threadsafe(function)
        except RuntimeError:
            if not loop.is_closed():
                raise
    return over


def _wait_or_leave(backend):
    """The wait of AnyIO 4.16: a cancellation of the task by asyncio ends it at once."""
    async def wait(loop, job):
        future = loop.create_future()

        def ended():
            if not future.done():
                future.set_result(None)
        job.then(_calls(loop, ended))
        with backend.CancelScope(shield=True):
            try:
                await future
            except BaseException:
                job.cancel()
                raise
    return wait


def _wait_to_the_end(backend):
    """The wait of AnyIO 4.17: such a cancellation, too, waits for the function."""
    async def wait(loop, job):
        event = asyncio.Event()
        job.then(_calls(loop, event.set))
        cancelled = None
        with backend.CancelScope(shield=True):
            while True:
                try:
                    await event.wait()
                    break
                except asyncio.CancelledError as exc:  # of the task, and not of a scope
                    cancelled = cancelled or exc
            if cancelled is not None:
                try:
                    raise cancelled
                finally:
                    del cancelled
    return wait
