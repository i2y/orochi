"""The module that the programs of Script import: output that is the same in
every run, and functions that look at the frames of their callers."""

import gc
import os
import sys
from _struct import pack

try:
    from _hook import emitted  # of a Go program that wants to know
except ImportError:
    emitted = None

NAN = float("nan")
MODULE = __name__

# The output: all lines up to MOST, then only a checksum of the others.
MOST = 3000
lines = 0
checksum = 0


def write(line):
    global lines, checksum
    if emitted is not None:
        emitted()
    lines += 1
    if lines <= MOST:
        print(line)
        return
    for c in line.encode():
        checksum = (checksum * 31 + c) % 1000000007
    if lines % 1000 == 0:
        print("lines", lines, checksum)


def fmt(x, depth=0):
    t = type(x)
    if t is float:
        return "f" + pack(">d", x).hex()
    if t is int:
        return str(x) if x.bit_length() < 100 else f"int<{x.bit_length()} bits, {x % 1000000007}>"
    if t is bool or t is str or x is None:
        return repr(x)
    if depth > 3:
        return "..."
    if t is list or t is tuple:
        return t.__name__ + "[" + ", ".join([fmt(y, depth + 1) for y in x]) + "]"
    if t is set:
        return "set[" + ", ".join(sorted([fmt(y, depth + 1) for y in x])) + "]"
    if t is dict:
        return "dict[" + ", ".join([fmt(k, depth + 1) + ": " + fmt(v, depth + 1) for k, v in x.items()]) + "]"
    if isinstance(x, BaseException):
        return f"{t.__name__}{x.args}"
    if t.__module__ == "__main__":
        names = []
        for c in reversed(t.__mro__):
            names += c.__dict__.get("__slots__", ())
        names += [n for n in getattr(x, "__dict__", ()) if n not in names]
        return t.__name__ + "(" + ", ".join([n + "=" + fmt(getattr(x, n, "unset"), depth + 1) for n in names]) + ")"
    return f"<{t.__name__} {getattr(x, '__name__', '')}>"


def emit(*values):
    write(" ".join([fmt(v) for v in values]))


class Boom(Exception):
    pass


class Manager:
    """A context manager that keeps exceptions or lets them pass."""

    def __init__(self, keep):
        self.keep = keep

    def __enter__(self):
        return self

    def __exit__(self, kind, value, tb):
        write(f"exit {kind and kind.__name__}")
        return self.keep


def show_locals(frame):
    values = frame.f_locals
    if values is frame.f_globals or frame.f_globals.get("__name__") != "__main__":
        return ""  # the locals of the library may hold addresses
    # Closures share cells, whose variables may be functions.
    return " ".join([k + "=" + fmt(v) for k, v in values.items()])


def oops(e, depth=0):
    """Writes an exception: what it says, and each frame of its traceback with
    the position in the source and the locals."""
    write(f"{type(e).__name__}: {e}")
    tb = e.__traceback__
    entries = []
    while tb is not None:
        code = tb.tb_frame.f_code
        if tb.tb_frame.f_globals.get("__name__") == MODULE:
            entries.append(f"  in rt.{code.co_name}")
        else:
            position = list(code.co_positions())[tb.tb_lasti // 2]
            entries.append(f"  {code.co_qualname} {tb.tb_lineno} {position} {show_locals(tb.tb_frame)}")
        tb = tb.tb_next
    if len(entries) > 12:
        entries[6:-6] = [f"  ... {len(entries) - 12} more"]
    for entry in entries:
        write(entry)
    if depth < 3 and e.__context__ is not None:
        write("  context:")
        oops(e.__context__, depth + 1)


def peek():
    """Writes the frames of the callers: names, lines, locals."""
    frame = sys._getframe(1)
    n = 0
    while frame is not None and n < 8:
        if frame.f_globals.get("__name__") != MODULE:
            write(f"  frame {frame.f_code.co_name} {frame.f_lineno} {show_locals(frame)}")
            n += 1
        frame = frame.f_back


def poke(name, value):
    """Writes a local of the caller."""
    sys._getframe(1).f_locals[name] = value


collected = []


def limited(room, f, /, *args, **kwargs):
    """Calls f with room for so many frames below the recursion limit."""
    if not collected:
        # Weak references of the import system, whose callbacks would find no
        # room and say so when a collection comes.
        gc.collect()
        collected.append(True)
    depth = 0
    frame = sys._getframe()
    while frame is not None:
        depth += 1
        frame = frame.f_back
    limit = sys.getrecursionlimit()
    result = failure = None
    sys.setrecursionlimit(depth + room)
    try:
        result = f(*args, **kwargs)
    except Exception as e:
        failure = e
    finally:
        sys.setrecursionlimit(limit)
    if failure is not None:
        oops(failure)
    else:
        emit(result)


def replaced(method):
    """A method that calls method, for the class to have in its place."""

    def call(self, *args, **kwargs):
        return method(self, *args, **kwargs)

    return call


def pure(f):
    """Says that f has no arguments and no side effects: whatever disturbs the
    program may call it at any time."""
    if disturb is not None:
        disturb.pure.append(f)


def invariants(**conditions):
    """Gives functions of the locals of functions that must be true whenever
    another thread or a handler looks at them."""
    if disturb is not None:
        disturb.invariants.update(conditions)


TOOL = 3
turn = 0
local = None  # the code object with events of its own


def tracer(frame, event, arg):
    return tracer


def ignored(*args):
    pass


def switch(on=True):
    """Turns a trace function or the events of a tool on, and off at the next
    call, each time in another way; off when on is false."""
    global turn, local
    monitoring = sys.monitoring
    events = monitoring.events
    if monitoring.get_tool(TOOL) is None:
        monitoring.use_tool_id(TOOL, "rt")
        for event in (events.LINE, events.PY_START, events.PY_RETURN, events.JUMP, events.INSTRUCTION, events.BRANCH_LEFT, events.BRANCH_RIGHT):
            monitoring.register_callback(TOOL, event, ignored)
    sys.settrace(None)
    monitoring.set_events(TOOL, 0)
    if local is not None:
        monitoring.set_local_events(TOOL, local, 0)
        local = None
    if not on:
        turn = 0
        return
    turn += 1
    if turn % 2 == 0:
        return
    how = turn // 2 % 6
    if how == 0:
        monitoring.set_events(TOOL, events.LINE)
    elif how == 1:
        sys.settrace(tracer)
    elif how == 2:
        sys.settrace(tracer)
        frame = sys._getframe(1)
        while frame is not None:
            frame.f_trace = tracer
            frame = frame.f_back
    elif how == 3:
        monitoring.set_events(TOOL, events.PY_START | events.PY_RETURN | events.JUMP | events.BRANCH_LEFT | events.BRANCH_RIGHT)
    elif how == 4:
        monitoring.set_events(TOOL, events.INSTRUCTION)
    else:
        frame = sys._getframe(1)
        while frame.f_back is not None and frame.f_code.co_filename == sys._getframe(1).f_code.co_filename and frame.f_code.co_name.startswith("_"):
            frame = frame.f_back
        local = frame.f_code
        monitoring.set_local_events(TOOL, local, events.LINE | events.INSTRUCTION)


disturb = None
if os.environ.get("RT_DISTURB"):
    import disturb

    disturb.start(os.environ["RT_DISTURB"])
