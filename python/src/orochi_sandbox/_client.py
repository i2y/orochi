from __future__ import annotations

import ast
import asyncio
import atexit
import concurrent.futures
import inspect
import itertools
import json
import os
import subprocess
import threading
import weakref
from collections.abc import Callable, Iterable, Mapping
from typing import Any


class OrochiError(Exception):
    """The code could not be run. What the code itself did wrong is in its Result."""


class Result:
    """What a run did."""

    __slots__ = ("stop", "repr", "stdout", "stderr", "error", "error_type", "hint", "exit_code", "seconds", "session_lost", "truncated")

    stop: str
    """Why the code stopped: finished, exception, exit, time, memory, steps, tool_calls, result_size, cancelled or crash."""
    repr: str
    """repr() of the last expression, or '' when the code ends with none, or with None."""
    stdout: str
    stderr: str
    error: str | None
    """The traceback of the exception that ended the code."""
    error_type: str | None
    """The type of that exception, such as 'ValueError'."""
    hint: str
    """Advice for the model that wrote the code, or ''."""
    exit_code: int
    seconds: float
    """The time that the code took."""
    session_lost: bool
    """The process of the session ended: the names that earlier runs defined are gone."""
    truncated: bool
    """Output or repr passed max_output and was cut."""

    def __init__(self, d: dict[str, Any]) -> None:
        x = d.get("exception") or {}
        self.stop = d["stop"]
        self.repr = d.get("value", "")
        self.stdout = d.get("stdout", "")
        self.stderr = d.get("stderr", "")
        self.error = x.get("traceback")
        self.error_type = x.get("type")
        self.hint = d.get("hint", "")
        self.exit_code = d.get("exit_code", 0)
        self.seconds = d.get("duration_ns", 0) / 1e9
        self.session_lost = d.get("session_lost", False)
        self.truncated = bool(d.get("output_dropped") or d.get("value_truncated"))

    @property
    def ok(self) -> bool:
        """The code ran to its end, or ended with exit code 0."""
        return self.stop == "finished" or (self.stop == "exit" and self.exit_code == 0)

    @property
    def value(self) -> Any:
        """The last expression as an object: numbers, strings, bytes, lists, tuples, dicts, sets, True, False and None.

        ValueError for anything else, whose text is in repr.
        """
        if not self.repr:
            return None
        try:
            return ast.literal_eval(self.repr)
        except (ValueError, SyntaxError, TypeError, MemoryError, RecursionError):
            raise ValueError(f"not a value made of literals: {self.repr[:80]}") from None

    def __repr__(self) -> str:
        parts = [f"stop={self.stop!r}"]
        parts += [f"{k}={v!r}" for k in ("repr", "stdout", "stderr", "error_type", "hint") if (v := getattr(self, k))]
        return f"Result({', '.join(parts)})"


def _binary() -> str:
    path = os.environ.get("OROCHI_BIN") or os.path.join(os.path.dirname(os.path.abspath(__file__)), "bin", "orochi")
    if not os.path.exists(path):
        raise OrochiError(f"the orochi program is missing: {path}")
    return path


class _Runtime:
    """The process that holds the sessions of this process."""

    def __init__(self) -> None:
        self.pid = os.getpid()
        self.ids = itertools.count(1)
        self.lock = threading.Lock()
        self.waiting: dict[int, concurrent.futures.Future[Any]] = {}
        self.boxes: weakref.WeakValueDictionary[str, Sandbox] = weakref.WeakValueDictionary()
        self.tools = concurrent.futures.ThreadPoolExecutor(32, "orochi-tool")
        keep = ("PATH", "HOME", "TMPDIR", "LANG", "SSL_CERT_FILE", "SSL_CERT_DIR", "GOMAXPROCS")
        env = {k: v for k, v in os.environ.items() if k in keep}
        env["OROCHI_SANDBOX_SERVE"] = "1"
        # A session of its own: Ctrl-C in a terminal is for this process, which then cancels the run.
        self.proc = subprocess.Popen([_binary()], stdin=subprocess.PIPE, stdout=subprocess.PIPE, env=env, start_new_session=True)
        assert self.proc.stdin and self.proc.stdout
        self.stdin, self.stdout = self.proc.stdin, self.proc.stdout
        hello = self.stdout.readline()
        if not hello or json.loads(hello).get("protocol") != 1:
            self.proc.kill()
            self.proc.wait()
            raise OrochiError(f"the orochi program did not start: {hello[:200]!r}")
        threading.Thread(target=self.read, name="orochi-reader", daemon=True).start()

    def send(self, message: dict[str, Any]) -> None:
        data = json.dumps(message).encode() + b"\n"
        try:
            with self.lock:
                self.stdin.write(data)
                self.stdin.flush()
        except (OSError, ValueError) as e:
            raise OrochiError("the orochi process has ended") from e

    def ask(self, op: str, **fields: Any) -> tuple[int, concurrent.futures.Future[Any]]:
        future: concurrent.futures.Future[Any] = concurrent.futures.Future()
        future.set_running_or_notify_cancel()  # only the reader ends it, also when an asyncio task that waits is cancelled
        i = next(self.ids)
        self.waiting[i] = future
        try:
            self.send({"id": i, "op": op, **fields})
        except OrochiError:
            self.waiting.pop(i, None)
            raise
        if self.proc.poll() is not None and self.waiting.pop(i, None):
            raise OrochiError("the orochi process has ended")  # after the reader's last look at waiting
        return i, future

    def read(self) -> None:
        for line in self.stdout:
            m = json.loads(line)
            if "call" in m:
                box = self.boxes.get(m["session"])
                if box is not None:
                    self.tools.submit(box._call, self, m)
                continue
            future = self.waiting.pop(m["id"], None)
            if future is None:
                continue
            if "error" in m:
                future.set_exception(OrochiError(m["error"]))
            else:
                future.set_result(m["ok"])
        self.stdout.close()
        self.proc.wait()
        for i in list(self.waiting):
            if future := self.waiting.pop(i, None):
                future.set_exception(OrochiError("the orochi process has ended"))

    def close_session(self, name: str) -> None:
        if self.pid == os.getpid():
            try:
                self.ask("close", session=name)
            except OrochiError:
                pass

    def close(self) -> None:
        if self.pid != os.getpid():
            return
        try:
            self.stdin.close()
        except OSError:
            pass
        try:
            self.proc.wait(6)
        except subprocess.TimeoutExpired:
            self.proc.kill()
            self.proc.wait()
        self.tools.shutdown(wait=False)


_runtime: _Runtime | None = None
_start = threading.Lock()


def _get() -> _Runtime:
    global _runtime
    with _start:
        # A forked process has a runtime of its own, and one that ended is replaced.
        if _runtime is None or _runtime.pid != os.getpid() or _runtime.proc.poll() is not None:
            _runtime = _Runtime()
            atexit.register(_runtime.close)
        return _runtime


def _after_fork() -> None:
    global _start
    _start = threading.Lock()


if hasattr(os, "register_at_fork"):
    os.register_at_fork(after_in_child=_after_fork)

_names = itertools.count(1)


class Sandbox:
    """A session that runs code: the names that one run defines are there for the next one.

    tools: functions that the code may call, as tools.NAME(...) after import tools. Arguments and results pass as
        JSON. The code awaits a coroutine function: await tools.NAME(...). A dict gives them other names.
    read, write: files and folders that the code may read, or read and write.
    net: hosts that it may reach, such as "api.example.com:443". A name leads to public addresses only.
    packages: folders with packages in pure Python that it may import.
    env: its environment.
    memory_mb, timeout (seconds), max_output (bytes), max_steps, max_tool_calls: the limits of each run.
    confine: the operating system confines the process of the code too. Where it cannot, such as a Linux kernel
        without Landlock, OrochiError says so, and False leaves only the checks of orochi itself.
    warm: how many sessions with these settings are kept ready for the next Sandbox. By default one, and none with
        read or write. They end after five minutes.
    """

    def __init__(
        self,
        *,
        tools: Iterable[Callable[..., Any]] | Mapping[str, Callable[..., Any]] = (),
        read: Iterable[str | os.PathLike[str]] = (),
        write: Iterable[str | os.PathLike[str]] = (),
        net: Iterable[str] = (),
        packages: Iterable[str | os.PathLike[str]] = (),
        env: Mapping[str, str] | None = None,
        memory_mb: int = 512,
        timeout: float = 30.0,
        max_output: int = 1 << 20,
        max_steps: int = 0,
        max_tool_calls: int = 1000,
        confine: bool = True,
        warm: int | None = None,
    ) -> None:
        for name, value in (("read", read), ("write", write), ("net", net), ("packages", packages)):
            if isinstance(value, (str, bytes)):
                raise TypeError(f"{name} is a list, not one {type(value).__name__}")
        for name, limit in (("memory_mb", memory_mb), ("timeout", timeout), ("max_output", max_output), ("max_tool_calls", max_tool_calls)):
            if not limit > 0:
                raise ValueError(f"{name} must be greater than 0")
        self._tools = dict(tools) if isinstance(tools, Mapping) else {f.__name__: f for f in tools}
        self._positional: dict[str, list[str]] = {}
        specs = []
        for name, f in self._tools.items():
            params = list(inspect.signature(f).parameters.values())
            if any(p.kind is p.VAR_POSITIONAL for p in params):
                raise TypeError(f"the tool {name} takes *args: give its parameters names")
            self._positional[name] = [p.name for p in params if p.kind is p.POSITIONAL_ONLY]
            specs.append({
                "name": name, "description": inspect.getdoc(f) or "", "async": inspect.iscoroutinefunction(f),
                "params": [p.name for p in params if p.kind in (p.POSITIONAL_ONLY, p.POSITIONAL_OR_KEYWORD)],
            })
        reads, writes, folders = ([os.path.abspath(p) for p in paths] for paths in (read, write, packages))
        if warm is None:
            # A folder may be another one of the same name when a session that waited is taken.
            warm = 0 if reads or writes else 1
        self._options = {
            "read": reads + folders, "write": writes, "net": list(net), "path": folders, "env": [f"{k}={v}" for k, v in (env or {}).items()],
            "memory_mb": memory_mb, "timeout": timeout, "max_output": max_output, "max_steps": max_steps, "max_tool_calls": max_tool_calls,
            "no_confine": not confine, "warm": warm, "tools": specs,
        }
        self._runtime: _Runtime | None = None
        self._name = ""
        self._loop: asyncio.AbstractEventLoop | None = None
        self._lock = threading.Lock()
        self._end: weakref.finalize[Any, Any] | None = None
        self.unconfined: list[str] = []
        """Parts of the operating system's confinement that this system lacks; orochi's own checks hold there."""

    def _open(self) -> _Runtime:
        with self._lock:
            if self._runtime is None:
                runtime, name = _get(), f"s{next(_names)}"
                runtime.boxes[name] = self
                try:
                    self.unconfined = runtime.ask("open", session=name, options=self._options)[1].result()["unconfined"]
                except OrochiError as e:
                    if "cannot confine the child process" not in str(e):
                        raise
                    raise OrochiError("this system cannot confine the process of the code; confine=False runs it with the checks "
                                      f"of orochi alone. {str(e).removeprefix('orochi: ').partition('; set ')[0]}") from None
                self._runtime, self._name = runtime, name
                self._end = weakref.finalize(self, runtime.close_session, name)
                self._end.atexit = False
            elif self._runtime.pid != os.getpid():
                raise OrochiError("this Sandbox belongs to the process that forked this one: make a new one here")
            return self._runtime

    def _begin(self, code: str, inputs: Mapping[str, Any] | None, timeout: float | None) -> tuple[_Runtime, int, concurrent.futures.Future[Any]]:
        fields: dict[str, Any] = {}
        if inputs:
            for k in inputs:
                if not (isinstance(k, str) and k.isidentifier()):
                    raise ValueError(f"not a name: {k!r}")
            fields["inputs"] = json.dumps(dict(inputs))
        if timeout is not None:
            if not timeout > 0:
                raise ValueError("timeout must be greater than 0")
            fields["timeout"] = timeout
        runtime = self._open()
        return runtime, *runtime.ask("run", session=self._name, code=code, **fields)

    def run(self, code: str, inputs: Mapping[str, Any] | None = None, timeout: float | None = None) -> Result:
        """Runs code. inputs are names for it, with values that JSON can hold. timeout can shorten that of the Sandbox."""
        runtime, i, future = self._begin(code, inputs, timeout)
        try:
            return Result(future.result())
        except KeyboardInterrupt:
            runtime.send({"op": "cancel", "id": i})
            raise

    async def arun(self, code: str, inputs: Mapping[str, Any] | None = None, timeout: float | None = None) -> Result:
        """run for asyncio. Coroutine tools run in this event loop. Cancelling the task stops the code."""
        self._loop = asyncio.get_running_loop()
        await asyncio.to_thread(self._open)
        runtime, i, future = self._begin(code, inputs, timeout)
        try:
            return Result(await asyncio.wrap_future(future))
        except asyncio.CancelledError:
            runtime.send({"op": "cancel", "id": i})
            raise

    def _call(self, runtime: _Runtime, m: dict[str, Any]) -> None:
        name = m["tool"]
        message: dict[str, Any] = {"op": "tool_result", "call": m["call"]}
        try:
            f = self._tools[name]
            kwargs = json.loads(m["args"])
            args = [kwargs.pop(p) for p in self._positional[name] if p in kwargs]
            if inspect.iscoroutinefunction(f):
                if self._loop is not None and self._loop.is_running():
                    value = asyncio.run_coroutine_threadsafe(f(*args, **kwargs), self._loop).result()
                else:
                    value = asyncio.run(f(*args, **kwargs))
            else:
                value = f(*args, **kwargs)
            message["result"] = json.dumps(value)
        except BaseException as e:  # the code gets it as tools.ToolError
            message["error"] = f"{type(e).__name__}: {e}"
        try:
            runtime.send(message)
        except OrochiError:
            pass

    def close(self) -> None:
        """Ends the session. A Sandbox that is run again starts a new one."""
        with self._lock:
            end, self._end, self._runtime = self._end, None, None
        if end is not None:
            end()

    def __enter__(self) -> Sandbox:
        self._open()
        return self

    def __exit__(self, *exc: object) -> None:
        self.close()

    async def __aenter__(self) -> Sandbox:
        await asyncio.to_thread(self._open)
        return self

    async def __aexit__(self, *exc: object) -> None:
        self.close()


def run(code: str, inputs: Mapping[str, Any] | None = None, **settings: Any) -> Result:
    """Runs code once, in a session of its own. settings are those of Sandbox."""
    with Sandbox(**settings) as box:
        return box.run(code, inputs)


async def arun(code: str, inputs: Mapping[str, Any] | None = None, **settings: Any) -> Result:
    """run for asyncio."""
    async with Sandbox(**settings) as box:
        return await box.arun(code, inputs)
