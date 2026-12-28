"""Disturbs the program that imports rt while it runs, in ways that must not
change what it prints: rt imports this module when the environment variable
RT_DISTURB is set, to a list of these names or to "all":

    gil      a thread that wants the GIL all the time
    frames   a thread that reads the locals of all frames
    signals  a handler that reads the locals of the frame that it interrupts,
             and stores each local again
    trace    sys.settrace, turned on and off by a handler
    profile  sys.setprofile, turned on and off by a handler
    monitor  sys.monitoring, turned on and off by a handler
    gc       a handler that collects garbage whose finalizers call functions
             of the program
    replace  a handler that replaces the functions, methods and globals of the
             program by equal ones

A handler runs where the interpreter handles signals, but no signal of the
system is needed: _disturb.interrupt (package progrun) or, without it, a
thread that calls _thread.interrupt_main makes the interpreter handle one. A
program may
give functions for the finalizers (pure) and conditions on the locals of its
functions, which must hold wherever a handler or a thread looks (invariants).
"""

import _thread
import atexit
import gc
import signal
import sys
import time

try:
    import _disturb
except ImportError:
    _disturb = None

NAMES = ("gil", "frames", "signals", "trace", "profile", "monitor", "gc", "replace")
SIGNAL = signal.SIGTERM
EVENTS = 60  # that a trace function sees before it turns itself off
TOOL = 4

pure = []  # functions without arguments and side effects
invariants = {}  # the name of a function -> a function of its locals
counts = dict.fromkeys((*NAMES, "looks", "checks", "moved", "broken"), 0)
broken = []
stopping = False
busy = False
armed = False  # a call of the handler is on its way
threads = []  # a lock for each thread, which has it until it ends


def ours(frame):
    return frame.f_globals.get("__name__") == "__main__"


def look(frame, other=None):
    """Reads the locals of a frame and of its callers: frames of this thread,
    or of the other one with that number, which goes on meanwhile."""
    n = 0
    conditions = True
    while frame is not None and n < 40:
        if ours(frame):
            code = frame.f_code
            values = dict(frame.f_locals)
            counts["looks"] += 1
            for name, value in values.items():
                type(name), type(value)
            check = invariants.get(code.co_qualname)
            if check is not None and conditions:
                counts["checks"] += 1
                try:
                    fine = check(values)
                except KeyError:
                    fine = True  # a local that is not bound yet
                if not fine and other is not None and moved(other, frame, values):
                    counts["moved"] += 1
                elif not fine:
                    counts["broken"] += 1
                    if len(broken) < 5:
                        shown = ", ".join([f"{name}={value!r:.60}" for name, value in values.items()])
                        broken.append(f"{code.co_qualname} line {frame.f_lineno}: {shown}")
        elif frame.f_code in ANYWHERE:
            # It may stand between two statements that make a condition true
            # together.
            conditions = False
        frame = frame.f_back
        n += 1


def moved(other, frame, values):
    """Says whether a condition on values, the locals of a frame of another
    thread, need not hold: that thread went on after they were read, or before
    a list among them was looked at, or it is in a function that is called at
    any point of the program, between two statements that make the condition
    true together."""
    top = sys._current_frames().get(other)
    while top is not None and top is not frame:
        if top.f_code in ANYWHERE:
            return True
        top = top.f_back
    if top is None:
        return True  # the frame has ended
    # The locals are read after the place: if they are still the same, they
    # were so when the thread was there.
    now = dict(frame.f_locals)
    return now.keys() != values.keys() or any([now[name] is not values[name] for name in now])


def plain_locals(code):
    """Names the locals of code that a comprehension has no variable of the same
    name for: what is stored under such a name can go to the other variable."""
    args = code.co_argcount + code.co_kwonlyargcount + (code.co_flags >> 2 & 1) + (code.co_flags >> 3 & 1)
    names = code.co_varnames
    cells = code.co_cellvars + code.co_freevars
    return [name for i, name in enumerate(names) if names.count(name) == 1 and (i < args or name not in cells)]


def store_again(frame):
    """Stores the locals of a frame, and of its caller, with their values."""
    for _ in range(2):
        if frame is None:
            return
        if ours(frame) and frame.f_locals is not frame.f_globals:
            values = frame.f_locals
            names = plain_locals(frame.f_code)
            for name in list(values):
                if name in names:
                    values[name] = values[name]
        frame = frame.f_back


def tracer(frame, event, arg):
    counts["trace"] += 1
    if counts["trace"] % EVENTS == 0 or stopping:
        if sys.gettrace() is tracer:
            sys.settrace(None)
        return None
    if counts["trace"] % 7 == 0:
        look(sys._getframe())
    return tracer


def trace_on(frame):
    if sys.gettrace() not in (None, tracer):
        return  # the program has a trace function of its own just now
    sys.settrace(tracer)
    while frame is not None:
        if ours(frame):
            frame.f_trace = tracer
        frame = frame.f_back


def profiler(frame, event, arg):
    counts["profile"] += 1
    if counts["profile"] % EVENTS == 0 or stopping:
        sys.setprofile(None)


def monitored(*args):
    counts["monitor"] += 1
    if counts["monitor"] % EVENTS == 0 or stopping:
        sys.monitoring.set_events(TOOL, 0)


# The code that runs at any point of the program.
ANYWHERE = (tracer.__code__, profiler.__code__, monitored.__code__)


def monitor_on():
    m = sys.monitoring
    e = m.events
    if m.get_tool(TOOL) is None:
        m.use_tool_id(TOOL, "disturb")
        for event in (e.LINE, e.PY_START, e.PY_RETURN, e.CALL, e.JUMP, e.RAISE):
            m.register_callback(TOOL, event, monitored)
    sets = (e.LINE, e.PY_START | e.PY_RETURN, e.CALL | e.JUMP, e.LINE | e.RAISE)
    m.set_events(TOOL, sets[counts["signals"] % len(sets)])


class Finalized:
    def __init__(self):
        self.me = self

    def __del__(self):
        counts["gc"] += 1
        for f in pure:
            f()


def copy(f):
    new = type(f)(f.__code__, f.__globals__, f.__name__, f.__defaults__, f.__closure__)
    new.__kwdefaults__ = f.__kwdefaults__
    new.__qualname__ = f.__qualname__
    return new


def replace_some():
    main = sys.modules["__main__"].__dict__
    counts["replace"] += 1
    turn = counts["replace"]
    names = [name for name in main if not name.startswith("__")]
    if not names:
        return
    name = names[turn % len(names)]
    value = main[name]
    if type(value) is type(copy) and value.__globals__ is main:
        if turn % 3 == 0:
            value.__code__ = value.__code__.replace()
        else:
            main[name] = copy(value)
    elif type(value) is type and value.__flags__ & 3 << 8 == 1 << 9:  # it can change
        members = [k for k, v in value.__dict__.items() if type(v) is type(copy) and v.__globals__ is main]
        if members:
            member = members[turn % len(members)]
            setattr(value, member, copy(value.__dict__[member]))
        value.disturbed = turn
    else:
        main[name] = value
    # A change of the keys of the globals, of the builtins, and a name that
    # hides a builtin of the same value.
    if turn % 5 == 0:
        main[f"disturbed{turn % 50}"] = turn
    if turn % 7 == 0:
        __builtins__["disturbed"] = turn
    # Not where the program has a value of its own under that name.
    for builtin in abs, len:
        if turn % 11 == 0:
            main.setdefault(builtin.__name__, builtin)
        elif turn % 11 == 5 and main.get(builtin.__name__) is builtin:
            del main[builtin.__name__]


def handler(modes):
    def handle(number, frame):
        global armed, busy
        armed = False
        begin = time.perf_counter()
        counts["signals"] += 1
        if busy or stopping:
            return
        if frame is None:
            arm(0)
            return
        busy = True
        try:
            mode = modes[counts["signals"] % len(modes)]
            look(frame)
            if mode == "signals":
                store_again(frame)
                for f in pure:
                    f()
            elif mode == "trace":
                trace_on(frame)
            elif mode == "profile":
                sys.setprofile(profiler)
            elif mode == "monitor":
                monitor_on()
            elif mode == "gc":
                for _ in range(3):
                    Finalized()
                if counts["signals"] % 20 == 0:
                    gc.collect()
            elif mode == "replace":
                replace_some()
        except RecursionError:
            pass
        finally:
            busy = False
            arm(time.perf_counter() - begin)

    return handle


def arm(took):
    """Asks for the next call of the handler, after this one has ended and
    not before it took as long again, so that the program goes on in
    between."""
    global armed
    if _disturb is not None and not stopping:
        armed = True
        _disturb.interrupt(SIGNAL, (5 << counts["signals"] % 7) + int(took * 1e6))


def thread(f):
    """Runs f in a thread that stop waits for."""
    lock = _thread.allocate_lock()
    lock.acquire()
    threads.append(lock)

    def run():
        try:
            f()
        except BaseException as error:
            broken.append(f"{f.__name__}: {error!r} line {error.__traceback__.tb_next.tb_lineno}")
        finally:
            lock.release()

    _thread.start_new_thread(run, ())


def interrupts():
    while not stopping:
        time.sleep(0.0003)
        if not stopping:
            _thread.interrupt_main(SIGNAL)


def wants_gil():
    n = 0
    while not stopping:
        counts["gil"] += 1
        n = 0
        while n < 200:
            n += 1
        time.sleep(0)


def reads_frames():
    me = _thread.get_ident()
    while not stopping:
        time.sleep(0.0002)
        counts["frames"] += 1
        for thread, frame in sys._current_frames().items():
            if thread != me:
                look(frame, thread)


def stop():
    global stopping
    stopping = True
    sys.settrace(None)
    sys.setprofile(None)
    if sys.monitoring.get_tool(TOOL) is not None:
        sys.monitoring.set_events(TOOL, 0)
    for lock in threads:
        lock.acquire(timeout=5)
    end = time.monotonic() + 5
    while armed and time.monotonic() < end:
        time.sleep(0.0001)
    if sys.monitoring.get_tool(TOOL) is not None:
        # Now that no thread runs a callback that uses it.
        sys.monitoring.set_events(TOOL, 0)
        sys.monitoring.free_tool_id(TOOL)
    time.sleep(0.001)  # the end of the threads
    for line in broken:
        print("broken:", line)
    # For the one who runs the program: this line is not compared.
    print("#disturbed", " ".join([f"{k}={v}" for k, v in counts.items() if v]))


def start(names):
    modes = list(NAMES) if names == "all" else names.split(",")
    unknown = set(modes) - set(NAMES)
    if unknown:
        raise ValueError(f"no such disturbance: {sorted(unknown)}")
    atexit.register(stop)
    sys.setswitchinterval(0.0001)
    if "gil" in modes:
        thread(wants_gil)
    if "frames" in modes:
        thread(reads_frames)
    handled = [m for m in modes if m not in ("gil", "frames")]
    if handled:
        signal.signal(SIGNAL, handler(handled))
        if _disturb is not None:
            arm(0)
        else:
            thread(interrupts)
