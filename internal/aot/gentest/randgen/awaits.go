package randgen

import (
	"fmt"
	"strings"
)

// Awaits returns a random program of coroutines and generators that await each
// other, for the reuse of finished ones: at random steps something looks at
// those that run (cr_await, frames, tracebacks, gc, trace functions), keeps
// what it finds, or throws or sends into it, and calls hand out what they
// return in many ways. Each that was kept must stay the one that it was. The
// program drives its coroutines itself, some at the same time, then asyncio
// does, then three threads do, which switch all the time, and at the end one
// thread that signals interrupt.
func Awaits(seed uint64) string { return awaits(seed, false) }

// Jumps returns such a program in which a trace function jumps out of awaits
// too, into the middle of a tuple that then takes the coroutine from the stack.
// CPython can crash there, so only what the program finds itself counts: each
// line of its output ends with list[], the list of the coroutines that are not
// what they were.
func Jumps(seed uint64) string { return awaits(seed, true) }

func awaits(seed uint64, jumps bool) string {
	r := newRNG(seed ^ 0x2fa9e05b1)
	var b strings.Builder
	line := func(ind int, format string, args ...any) {
		b.WriteString(strings.Repeat("    ", ind))
		fmt.Fprintf(&b, format, args...)
		b.WriteByte('\n')
	}
	pick := func(from []string) string { return from[r.intn(len(from))] }
	fmt.Fprintf(&b, "# awaits %d\n%s", seed, awaitsHead)
	// Generator functions, each of which delegates to those after it only.
	const generators = 4
	common := r.intn(4) * r.intn(9) // so that most have frames of one size
	for i := range generators {
		// Without a star the call takes the short way (callGenerator).
		line(0, "def g%d(%s):", i, pick([]string{"a", "a", "a, b=3", "a, b=3, c=()", "*a"}))
		pads := common
		if r.chance(25) {
			pads = r.intn(4) * r.intn(9)
		}
		for k := range pads {
			line(1, "v%d = a, %d", k, k)
		}
		line(1, "r = ['g%d', type(sys.exception()).__name__]", i)
		line(1, "for i in range(%d):", r.intn(5))
		ind := 2
		how := r.intn(6) // what it does with an exception; 4 and 5: there is no try statement
		if how < 4 {
			line(2, "try:")
			ind = 3
		}
		line(ind, "r.append((yield r[0], i))")
		if i+1 < generators && r.chance(40) {
			line(ind, "r.append((yield from g%d(i)))", i+1+r.intn(generators-i-1))
		}
		if r.chance(30) {
			line(ind, "look(%d)", r.intn(3))
		}
		if r.chance(20) {
			line(ind, "r.append(sum(x[1] for x in %s))", pick([]string{"zip((a, a), (1, 2))", "enumerate(v for v in range(3))", "[(1, 2), (3, 4)]"}))
		}
		switch how {
		case 0:
			line(2, "except Thrown as e:")
			line(3, "keep_traceback(e)")
			line(3, "%s", pick([]string{"r.append(str(e))", "return r", "raise StopIteration(1)", "raise"}))
		case 1:
			line(2, "except GeneratorExit:")
			line(3, "%s", pick([]string{"yield 'ignored', 0", "return r", "raise Thrown('at the exit')"}))
		case 2, 3:
			line(2, "finally:")
			line(3, "r.append('finally')")
		}
		if !jumps && r.chance(40) { // a jump gives them all None
			unassigned(line)
		}
		line(1, "own(r, 'g%d', a%s)", i, padding(pads))
		line(1, "return r")
		b.WriteString("\n\n")
	}
	n := 4 + r.intn(5)
	// A function awaits those after it only, so the program ends.
	for i := range n {
		params := pick([]string{"a", "a", "a=1, b=2", "a=1, b=2, c=3", "*a", "a, b=2, *c", "a=1, *b, c=3, **d", "a=1, b=(), c=None, *d"})
		generator := i != 0 && r.chance(12)
		if generator {
			line(0, "@types.coroutine")
			line(0, "def f%d(%s):", i, params)
		} else {
			line(0, "async def f%d(%s):", i, params)
		}
		line(1, "if spent():")
		line(2, "return 'spent'")
		// Variables, for the sizes of the frames.
		pads := r.intn(4) * r.intn(7)
		for k := range pads {
			line(1, "v%d = a, %d", k, k)
		}
		if r.chance(30) {
			line(1, "get = lambda: a")
		}
		line(1, "r = ['f%d', type(sys.exception()).__name__]", i)
		await := func(what string) string {
			if generator {
				return "(yield from " + what + ")"
			}
			return "await " + what
		}
		base := 1
		if r.chance(60) {
			line(1, "for i in range(%d):", 1+r.intn(4))
			base = 2
		} else {
			line(1, "i = 0")
		}
		for range 1 + r.intn(3) {
			ind, guard := base, r.intn(8)
			if guard < 3 {
				line(ind, "try:")
				ind++
			} else if guard == 3 && !generator {
				line(ind, "async with Manager(%d):", i)
				ind++
			}
			if i+1 == n || r.chance(20) {
				step := fmt.Sprintf("Step(%d)", i)
				if generator {
					step += ".__await__()"
				}
				line(ind, "r.append(%s)", await(step))
			} else {
				to := fmt.Sprintf("f%d", i+1+r.intn(min(3, n-i-1)))
				call := strings.ReplaceAll(pick(awaitsCalls), "$", to)
				form := r.intn(8)
				if generator {
					form = min(form, 3)
				}
				switch form {
				case 0:
					line(ind, "c = %s", call)
					line(ind, "keep(c)")
					line(ind, "r.append(%s)", await("c"))
				case 5:
					line(ind, "r.append([%s for t in range(%d)])", await(call), 1+r.intn(3))
				case 6:
					line(ind, "async for t in each(%s, %d):", to, 1+r.intn(3))
					line(ind+1, "r.append(t)")
				case 7:
					line(ind, "r.append((%s, %s))", await(call), await(strings.ReplaceAll(pick(awaitsCalls), "$", to)))
				default:
					line(ind, "r.append(%s)", await(call))
				}
			}
			if r.chance(35) {
				line(ind, "look(%d)", r.intn(3))
			}
			if r.chance(50) {
				line(ind, "r.append(noted(%s))", strings.ReplaceAll(pick(awaitsUses), "$", fmt.Sprintf("g%d", r.intn(generators))))
			}
			if guard < 3 {
				line(ind-1, "except ERRORS as e:")
				line(ind, "r.append(str(e))")
				if r.chance(50) {
					line(ind, "keep_traceback(e)")
				}
				if r.chance(30) {
					line(ind, "raise")
				}
			}
		}
		for range 3 {
			if i+1 == n || !jumps && !r.chance(20) {
				continue
			}
			// An await with little else on the stack, and somewhere to jump to.
			line(1, "%s", await(strings.ReplaceAll(pick(awaitsCalls), "$", fmt.Sprintf("f%d", i+1+r.intn(n-i-1)))))
			line(1, "t = (%s", strings.Repeat("'before', ", 1+r.intn(5)))
			line(1, "     'landing'.upper())")
			line(1, "%s", await("again(t)"))
		}
		if r.chance(20) {
			line(1, "if CALLS %% %d == 1:", 2+r.intn(4))
			line(2, "raise Thrown('of f%d')", i)
		}
		if !jumps && r.chance(40) { // a jump gives them all None
			unassigned(line)
		}
		line(1, "own(r, 'f%d', a%s)", i, padding(pads))
		line(1, "return r")
		b.WriteString("\n\n")
	}
	for k := range 7 {
		looks := make([]string, 1+r.intn(4))
		for i := range looks {
			looks[i] = pick(awaitsLooks)
			if jumps && r.chance(40) {
				looks[i] = pick([]string{"jumping", "jumping", "abandoned"})
			}
		}
		drive := "drive"
		if k == 3 {
			drive = "drive_asyncio"
		} else if k == 6 {
			drive = "drive_signals"
		} else if k > 3 {
			drive = "drive_threads"
			looks = append(looks, pick([]string{"others", "others", "other_states", "steal"}))
		}
		line(0, "%s(%d, looks=(%s,), every=%d, throws=%d, tops=%d)", drive, k, strings.Join(looks, ", "), 1+r.intn(7), []int{0, 0, 5, 9, 14}[r.intn(5)], 1+r.intn(3))
	}
	return b.String()
}

// unassigned writes a test of variables that never get a value: one that has
// one shows what an earlier function left in the frame. It raises no exception,
// whose traceback would keep the frame from the next function.
func unassigned(line func(ind int, format string, args ...any)) {
	line(1, "if r is None:")
	line(2, "w0 = w1 = w2 = w3 = 0")
	line(1, "if any(k[0] == 'w' for k in locals()):")
	line(2, "BAD.append((r[0], sorted(locals())))")
}

// padding returns the arguments of own for n variables.
func padding(n int) string {
	var b strings.Builder
	for k := range n {
		fmt.Fprintf(&b, ", v%d", k)
	}
	return b.String()
}

// awaitsUses are what the coroutines do with the generator function $.
var awaitsUses = []string{
	"list($(i))", "sum(1 for x in $(i))", "next($(i), None)", "[next(x, None) for x in [$(i) for _ in range(20)]]", "[len(list(x)) for x in [$(t) for t in range(19)]]",
	"dict(enumerate($(i)))", "list(zip($(i), $(i)))", "(lambda *x: len(x))(*$(i))", "[x for x, y in $(i)]", "begun($, 'throw')", "begun($, 'close')", "stopped($, 'throw')", "stopped($, 'close')",
	"itself($)", "frame_after($)", "frame_after($)", "fresh($)", "fresh($)", "mixed(i)", "mixed(i)", "mixed(i)", "cleared($)", "dropped($)", "delegated($)", "unawaited($)",
}

// awaitsCalls are ways to call the function $, whose result is awaited.
var awaitsCalls = []string{
	"$(i)", "$(i)", "$(i)", "$()", "$(*(i,))", "$(*(i,), **{})", "$(*Args(i))", "$(*Args(i), **Names())",
	"method($).m(i)", "method($).m(*(i,))", "method(staticmethod($)).m(i)", "method(classmethod($)).m(i)", "method(classmethod($)).m(*(i,))", "Any($).m(i)", "Any($).m(*Args(i))",
	"called($)(i)", "called($)(*(i,))", "called($)(*(i,), **Names())", "called(called($))(i)", "types.MethodType($, i)()", "types.MethodType(called($), i)(*())",
	"functools.partial($, i)()", "functools.partial($, i)(*())", "called(functools.partial($, i))()", "cached($)(i)", "cached($)(*(i,))",
	"kept_call($)(i)", "kept_call($)(*(i,))", "(lambda *a: $(*a))(i)", "wrapped($)(i)", "wrapped($)(*Args(i))",
	"swapped($)(i)", "swapped($)(*(i,))", "swapped($)(*(i,), **{})", "moved($)(i)", "moved($)(*(i,))", "types.MethodType(swapped($), i)()", "types.MethodType(swapped($), i)(*())",
	"method(late($)).m(i)", "method(late($)).m(*(i,))", "late($)(i)", "late($)(*(i,))", "late($)(*(i,), **{})", "called(late($))(i)", "called(late($))(*(i,))", "types.MethodType(late($), i)(*())",
	"meta($)(i)", "meta($)(*(i,))", "made($)(i)", "made($)(*(i,))", "renamed('$')(i)", "renamed('$')(*(i,))",
}

// awaitsLooks are the functions of the program that do something to the
// coroutines that run.
var awaitsLooks = []string{
	"chain", "chain", "deepest", "frames", "backs", "current", "referents", "frame_referents", "objects", "tracebacks", "states", "weak", "origins", "nothing", "nothing", "collected",
	"profiled", "traced", "monitored", "hold_frames", "hold_frames", "hold_awaited", "hold_traceback", "clear_frames", "frame_contents", "send_deepest", "throw_deepest", "close_deepest", "send_top",
}

const awaitsHead = `import asyncio
import functools
import gc
import logging
import signal
import sys
import threading
import _thread
import time
import types
import warnings
import weakref
import zlib
from rt import emit

SPACE = globals()
# What was found, with what it was then.
KEPT = []
WEAK = []
LOG = []
KINDS = types.CoroutineType, types.GeneratorType, types.AsyncGeneratorType
CACHED = {}
TOP = LOOKS = None
EVERY = STEPS = CALLS = 0
ASYNCIO = False
# What the threads run: the coroutine at the top of each that drives its own,
# and those that have an event loop.
THREADS = False
TOPS = {}
LOOPS = set()
ENDED = []
# The functions of the program by their names, which can have another meaning
# for a while.
REAL = {}


class Thrown(Exception):
    pass


ERRORS = Thrown, RuntimeError, ValueError, TypeError, NameError


# Frames, the views of their variables and exceptions that were kept, with the
# names of their functions.
FRAMES = []
HELD = []
BAD = []


def own(r, name, a, *pads):
    """At the end of a function its variables are its own."""
    if r[0] != name or any(p != (a, k) for k, p in enumerate(pads)):
        BAD.append((name, r[0]))


def hold(frame):
    if frame is not None and frame.f_globals is SPACE and frame.f_locals is not SPACE and len(FRAMES) < 300 and not any(f is frame for f, _, _ in FRAMES[-50:]):
        FRAMES.append((frame, frame.f_locals, frame.f_code))


def wrong_frames():
    """Each function of the program has its name in r[0]."""
    wrong = []
    for frame, view, code in FRAMES:
        names = {*code.co_varnames, *code.co_cellvars, *code.co_freevars}
        found = dict(frame.f_locals)
        r = found.get("r") or [code.co_name]
        if frame.f_code is not code or code.co_name[1:].isdigit() and r[0] != code.co_name or not names >= found.keys() or found.keys() != dict(view).keys():
            wrong.append((code.co_name, frame.f_code.co_name, sorted(found), r[0]))
        c = frame.f_generator
        if c is not None and frame_of(c) is not frame and frame_of(c) is not None:
            wrong.append((code.co_name, "the generator has another frame"))
    for e, codes in HELD:
        if codes != codes_of(e):
            wrong.append(("traceback", [c.co_name for c in codes], [c.co_name for c in codes_of(e)]))
    return wrong


def codes_of(e):
    codes, tb = [], e.__traceback__
    while tb is not None:
        codes.append(tb.tb_frame.f_code)
        tb = tb.tb_next
    return codes


def spent():
    global CALLS
    CALLS += 1
    return CALLS > 250


def has_loop():
    return threading.get_ident() in LOOPS if THREADS else ASYNCIO


class Step:
    def __init__(self, n):
        self.n = n

    def __await__(self):
        if has_loop():
            yield from asyncio.sleep(0).__await__()
            return self.n
        return (yield self.n)


class Manager:
    def __init__(self, n):
        self.n = n

    async def __aenter__(self):
        look(0)
        await Step(self.n)

    async def __aexit__(self, *exc):
        if exc[0] is not GeneratorExit:  # when an abandoned one is closed is not the same in every Python
            look(1)
        await Step(-self.n)


def about(c):
    code = getattr(c, "cr_code", None) or getattr(c, "gi_code", None) or getattr(c, "ag_code", None)
    return type(c).__name__, c.__name__, c.__qualname__, code and code.co_name


def keep(c):
    if type(c) in KINDS and len(KEPT) < 300 and not any(k is c for k, _ in KEPT):
        KEPT.append((c, about(c)))


def keep_traceback(e):
    tb = e.__traceback__
    while tb is not None:
        keep(tb.tb_frame.f_generator)
        tb = tb.tb_next


def of(c, *names):
    for name in names:
        if hasattr(c, name):
            return getattr(c, name)


def awaited(c):
    return of(c, "cr_await", "gi_yieldfrom", "ag_await")


def hold_frames(top):
    f = sys._getframe(1)
    while f is not None:
        hold(f)
        f = f.f_back


def hold_awaited(top):
    c = top
    for _ in range(DEEP):
        if type(c) not in KINDS:
            break
        hold(frame_of(c))
        c = awaited(c)


def hold_traceback(top):
    try:
        last(top).throw(Thrown("held"))
    except (*ERRORS, StopIteration, GeneratorExit) as e:
        if len(HELD) < 100:
            HELD.append((e, codes_of(e)))
        keep_traceback(e)


def clear_frames(top):
    for f, _, _ in FRAMES[::3]:
        try:
            f.clear()
        except RuntimeError:
            pass


def frame_contents(top):
    f = sys._getframe(1)
    while f is not None:
        hold(f)
        for x in gc.get_referents(f, f.f_locals):
            keep(x)
        f = f.f_back


OTHER = []


def abandoned(top):
    """A generator whose finalizer runs others."""
    def last_words(n):
        try:
            yield n
        finally:
            for c in OTHER:
                next(c, None)
            OTHER.append(g1(n))
            list(g0(n))
    del OTHER[:-3]
    next(last_words(STEPS))


TOTAL = 0


def noted(x):
    """The lines of the output show little of what is deep in a result, so they
    have a sum of all of them."""
    global TOTAL
    text = " ".join(w for w in repr(x).split() if not w.startswith("0x"))
    if not THREADS:
        TOTAL = zlib.crc32(text.encode(), TOTAL)
        LOG.append(text[:50])
    return x


# What the program does with a generator function.
def result(f, *args):
    try:
        x = f(*args)
        return x if type(x) in (str, int, tuple) else type(x).__name__
    except (*ERRORS, StopIteration, StopAsyncIteration, GeneratorExit) as e:
        keep_traceback(e)
        return type(e).__name__, str(e)


def state_of(frame):
    """What a frame shows, and it is kept."""
    hold(frame)
    found = dict(frame.f_locals)
    return frame.f_code.co_name, sorted(found), found.get("r", ["none"])[0], frame.f_generator is None


def begun(f, how):
    c = f(0)
    keep(c)
    x = result(c.throw, Thrown("early")) if how == "throw" else result(c.close)
    return x, c.gi_frame is None, result(next, c)


def stopped(f, how):
    c = f(0)
    keep(c)
    x = result(next, c), result(next, c)
    return x, result(c.throw, Thrown("late")) if how == "throw" else result(c.close), result(next, c), result(c.close)


def itself(f):
    """A generator that refers to itself."""
    c = f(0)
    keep(c)
    x = result(next, c), result(c.send, c)
    gc.collect(0)
    return x, c.gi_frame is None, [result(next, c) for _ in range(3)]


def frame_after(f):
    c = f(0)
    frame = c.gi_frame
    x = state_of(frame), result(next, c), state_of(frame)
    for _ in range(40):
        if type(result(next, c)) is tuple and c.gi_frame is None:
            break
    y = c.gi_frame is None, state_of(frame)
    [list(f(1)) for _ in range(3)]
    return x, y, state_of(frame)


def fresh(f):
    """The call of a warm place gives a frame with nothing but the arguments."""
    seen = []
    for i in range(4):
        for x in f(i):
            pass
        c = f(0)
        frame = c.gi_frame
        seen.append((sorted(frame.f_locals), c.gi_running, frame.f_generator is c))
        if i % 2:
            hold(frame)
            result(next, c)
    return seen


def mixed(n):
    """The generators of one warm place, one after the other in the frames of
    each other, some at the same time."""
    seen, held = [], []
    for i in range(12):
        c = (g0, g1, g2, g3)[(i * i + n) % 4](i)
        seen.append(sorted(c.gi_frame.f_locals) if i % 3 == 0 else result(next, c))
        if i % 4 == 3:
            held.append(c)
        else:
            for x in c:
                pass
    return seen, [len(list(c)) for c in held]


def cleared(f):
    c = f(0)
    result(next, c)
    frame = c.gi_frame
    if frame is None:
        return "ended"
    x = result(frame.clear), state_of(frame)
    result(c.close)
    return x, result(c.close), result(frame.clear), state_of(frame)[:2] if c.gi_frame is None else "goes on"


DROPS = 0


def dropped(f):
    global DROPS
    DROPS += 1
    if DROPS > 40:
        return "enough"  # each is a whole collection
    c = f(0)
    result(next, c)
    frame = c.gi_frame
    del c
    if frame is None:
        return "ended"
    gc.collect()
    return state_of(frame)[:3]


def delegated(f):
    def outer():
        try:
            return (yield from f(1))
        except Thrown as e:
            keep_traceback(e)
            return (yield from f(2))
    c = outer()
    x = result(next, c), result(next, c)
    chain(c)
    hold_awaited(c)
    return x, result(c.throw, Thrown("middle")), [result(next, c) for _ in range(4)]


def unawaited(f):
    async def agen():
        for x in f(1):
            yield x
    a = agen()
    WEAK.append((weakref.ref(a), about(a)))
    x = a.asend(None), a.athrow(Thrown("never")), a.aclose()
    y = result(x[0].send, None)
    x[1].close()
    return y, a.ag_running, a.ag_frame is None


def frame_of(c):
    return of(c, "cr_frame", "gi_frame", "ag_frame")


def running(c):
    return of(c, "cr_running", "gi_running", "ag_running")


# As far as a walk goes: a coroutine of another thread changes while it is
# looked at.
DEEP = 40


# Each gets the coroutine at the top. It runs when one of its steps looks, and
# is suspended when the driver does.
def chain(top):
    c, names = top, []
    while type(c) in KINDS and len(names) < DEEP:
        keep(c)
        names.append(c.__name__)
        c = awaited(c)
    LOG.append(names)


def last(top):
    c = top
    for _ in range(DEEP):
        below = awaited(c)
        if type(below) not in KINDS:
            break
        c = below
    return c


def deepest(top):
    c = last(top)
    keep(c)
    LOG.append((c.__name__, running(c)))


def frames(top):
    f = frame_of(top)
    if f is not None:
        keep(f.f_generator)
        LOG.append(f.f_code.co_name)


def backs(top):
    f, names = sys._getframe(1), []
    while f is not None:
        if f.f_generator is not None and f.f_code.co_filename == __file__:
            keep(f.f_generator)
            names.append(f.f_code.co_name)
        f = f.f_back
    LOG.append(names)


def current(top):
    for f in list(sys._current_frames().values()):
        while f is not None:
            keep(f.f_generator)
            f = f.f_back


# What gc finds is not the same in every Python, so it is only kept.
def referents(top):
    todo = [top]
    for c in todo:
        keep(c)
        todo += [x for x in gc.get_referents(c) if type(x) in KINDS and not any(x is y for y in todo)]


def frame_referents(top):
    f = sys._getframe(1)
    while f is not None:
        for c in gc.get_referents(f):
            keep(c)
        f = f.f_back


def objects(top):
    if STEPS % 4 == 0:
        for c in [c for c in gc.get_objects() if type(c) in KINDS and c.__name__[0] == "f"]:
            keep(c)


def tracebacks(top):
    try:
        raise Thrown("looked")
    except Thrown as e:
        keep_traceback(e)
        f = e.__traceback__.tb_frame.f_back
        while f is not None:
            keep(f.f_generator)
            f = f.f_back


def states(top):
    c, names = top, []
    while type(c) in KINDS and len(names) < DEEP:
        names.append((c.__name__, running(c), frame_of(c) is None))
        c = awaited(c)
    LOG.append(names)


def weak(top):
    c = awaited(top)
    while type(c) in KINDS and len(WEAK) < 300:
        WEAK.append((weakref.ref(c), about(c)))
        c = awaited(c)


def origins(top):
    sys.set_coroutine_origin_tracking_depth(STEPS % 2)


def nothing(top):
    pass


def collected(top):
    gc.collect(0)


def watch(frame, event, arg):
    keep(frame.f_generator)
    return watch


def profiled(top):
    sys.setprofile(None if sys.getprofile() else watch)


def traced(top):
    sys.settrace(None if sys.gettrace() else watch)


# A trace function that jumps into the middle of a tuple, which then takes what
# is on the stack: the coroutine of an await, if there are as many objects.
LANDINGS = {}
JUMPS = 0


def find_landings():
    """The lines of each function to jump to, the one with most on the stack
    first."""
    name = before = None
    with open(__file__) as lines:
        for n, line in enumerate(lines, 1):
            if line.startswith(("def ", "async def ")):
                name = line[line.index("def ") + 4:line.index("(")]
            elif line.strip().startswith("'landing'"):
                LANDINGS.setdefault(name, []).append((-before, n))
            before = line.count("'before'")
    for lines in LANDINGS.values():
        lines.sort()


def jump(frame, event, arg):
    """Jumps when a coroutine goes on after its await. The frames that are
    traced are frame objects, so the tracing ends then."""
    global JUMPS
    if event != "call" or frame.f_globals is not SPACE or frame.f_generator is None:
        return None
    for _, line in LANDINGS.get(frame.f_code.co_name, ()):
        try:
            frame.f_lineno = line
        except (ValueError, SystemError):  # too little on the stack, or a new frame
            continue
        JUMPS += 1
        sys.settrace(None)
        return None


def jumping(top):
    if not LANDINGS:
        find_landings()
    if JUMPS < 12:
        sys.settrace(jump)


@types.coroutine
def again(found):
    """Runs the coroutines that a jump has put into a tuple to their end, by
    yield from, as an await refuses one that awaits. It has no try statement:
    one with it is finalized, which changes when others are used again."""
    for x in found:
        keep(x)
    for x in found:
        if type(x) is types.CoroutineType:
            yield from x


MONITORING = sys.monitoring


def event(code, *args):
    keep(sys._getframe(1).f_generator)


def monitored(top):
    if MONITORING.get_tool(3) is None:
        MONITORING.use_tool_id(3, "awaits")
        events = MONITORING.events
        for e in events.PY_START, events.PY_RETURN, events.PY_YIELD, events.PY_RESUME, events.CALL:
            MONITORING.register_callback(3, e, event)
        MONITORING.set_events(3, events.PY_START | events.PY_RETURN | events.PY_YIELD | events.PY_RESUME | events.CALL)
    else:
        MONITORING.set_events(3, 0)
        MONITORING.free_tool_id(3)


def quiet():
    sys.setprofile(None)
    sys.settrace(None)
    sys.set_coroutine_origin_tracking_depth(0)
    if MONITORING.get_tool(3) is not None:
        monitored(None)


def attempt(f, *args):
    try:
        LOG.append(f(*args))
    except (*ERRORS, StopIteration, GeneratorExit) as e:
        LOG.append((type(e).__name__, str(e)))


def send_deepest(top):
    attempt(last(top).send, None)


def throw_deepest(top):
    attempt(last(top).throw, Thrown("deep"))


def close_deepest(top):
    attempt(last(top).close)


def send_top(top):
    if running(top):
        attempt(top.send, None)


# For the threads: each looks at the coroutines of the others, or runs a step
# of one, which then goes on in this thread.
def others(top):
    for f in list(sys._current_frames().values()):
        while f is not None:
            keep(f.f_generator)
            f = f.f_back
    for c in list(TOPS.values()):
        chain(c)


def other_states(top):
    for c in list(TOPS.values()):
        states(c)
        for x in gc.get_referents(c):
            keep(x)


def steal(top):
    for c in list(TOPS.values()):
        if c is not top:
            attempt(c.send, None)


# The ways to call a function.
class Args:
    def __init__(self, *args):
        self.args = args

    def __iter__(self):
        look(0)
        yield from self.args
        look(1)


class Names(dict):
    def keys(self):
        look(2)
        return ()


def method(f):
    return type("Method", (), {"m": f})()


class Any:
    def __init__(self, f):
        self.f = f

    def __getattr__(self, name):
        look(1)
        return self.f


def called(f):
    return type("Called", (), {"__call__": f})()


def cached(f):
    if f not in CACHED:
        CACHED[f] = functools.lru_cache(maxsize=2)(f)
    return CACHED[f]


def kept_call(f):
    def call(*args):
        c = f(*args)
        keep(c)
        return c
    return call


def wrapped(f):
    async def call(*args):
        return await f(*args)
    return call


def swapping(f):
    """A function whose call puts another one in the place of __call__, the
    function of the coroutine that it returns and keeps."""
    async def after(self, *args):
        return await f(*args)

    def call(self, *args):
        c = after(self, *args)
        keep(c)
        type(self).__call__ = after
        return c
    return call, after


def swapped(f):
    return type("Swapped", (), {"__call__": swapping(f)[0]})()


def moved(f):
    """An object that gets another class in its call."""
    call, after = swapping(f)
    other = type("Other", (), {"__call__": after})

    def __call__(self, *args):
        c = after(self, *args)
        keep(c)
        self.__class__ = other
        return c
    return type("Moved", (), {"__call__": __call__})()


async def late_body(*args):
    return await target(*args)


LATE = """def m(*args):
    m.__code__ = body.__code__
    c = m(*args)
    keep(c)
    return c
"""


def late(f):
    """A function that gets the code of a coroutine function in its call."""
    space = {"body": late_body, "keep": keep, "target": f}
    exec(LATE, space)
    return space["m"]


def meta(f):
    call, after = swapping(f)
    return type("Meta", (type,), {"__call__": call})("OfMeta", (), {})


def made(f):
    def __new__(cls, *args):
        c = f(*args)
        keep(c)
        cls.__new__ = f
        return c
    return type("Made", (), {"__new__": __new__})


def renamed(name):
    """A function of the program that is another one while it is called."""
    def call(*args):
        f = REAL[name]
        c = f(*args)
        keep(c)
        SPACE[name] = call
        look(0)
        SPACE[name] = f
        return c
    return call


async def each(f, n):
    for i in range(n):
        yield await f(i)


def look(k):
    global STEPS
    STEPS += 1
    top = TOPS.get(threading.get_ident()) if THREADS else TOP
    if has_loop():
        task = asyncio.current_task()
        top = task and task.get_coro()
    if top is not None and STEPS % EVERY == 0:
        what = LOOKS[(STEPS // EVERY + k) % len(LOOKS)]
        if not THREADS:
            what(top)
            return
        # Which thread does what when is not the same in two runs.
        try:
            what(top)
        except (*ERRORS, KeyError):
            pass


def check(end):
    """What is kept is still what it was."""
    changed = [(was, about(c)) for c, was in KEPT if about(c) != was]
    for ref, was in WEAK:
        c = ref()
        if c is not None and about(c) != was:
            changed.append((was, about(c)))
    changed += wrong_frames() + BAD
    if end:
        for c, was in KEPT:
            if frame_of(c) is None:
                # ag_running stays True for good when a step is abandoned.
                if awaited(c) is not None or running(c) and type(c) is not types.AsyncGeneratorType:
                    changed.append((was, "has ended and awaits or runs"))
                if type(c) is not types.AsyncGeneratorType:
                    try:
                        changed.append((was, "has ended and gives", c.send(None)))
                    except (RuntimeError, StopIteration):
                        pass
    return changed


# What an abandoned coroutine raises when it is closed, and the warning for one
# that never ran, come when it is freed, which is not the same in every Python.
# asyncio logs what the other threads do to its asynchronous generators.
logging.disable(logging.CRITICAL)
sys.unraisablehook = lambda *args: None
warnings.simplefilter("ignore")


def begin(looks, every):
    global LOOKS, EVERY, STEPS, CALLS, TOP, JUMPS
    quiet()
    LOOKS, EVERY, STEPS, CALLS, TOP, JUMPS = looks, every, 1, 0, None, 0
    for name in SPACE:
        if name[0] == "f" and name[1:].isdigit():
            SPACE[name] = REAL.setdefault(name, SPACE[name])
    for kept in LOG, KEPT, WEAK, CACHED, FRAMES, HELD, BAD:
        kept.clear()


def drive(k, looks, every, throws, tops):
    global TOP
    begin(looks, every)
    tasks = [(n, f0(n)) for n in range(tops)]
    ready = list(tasks)
    steps = 0
    while ready and steps < 2000:
        n, TOP = task = ready.pop(0)
        steps += 1
        try:
            if steps > tops and throws and steps % throws == 0:
                LOG.append(TOP.throw(Thrown("at %d" % steps)))
            else:
                LOG.append(TOP.send(None if steps <= tops else steps))
            look(2)
            ready.append(task)
        except StopIteration as e:
            LOG.append((n, "returned", e.value))
        except (*ERRORS, GeneratorExit) as e:
            LOG.append((n, type(e).__name__, str(e)))
            keep_traceback(e)
        TOP = None
        if steps % 8 == 0 and (changed := check(False)):
            LOG.append(("changed", changed))
    quiet()
    for n, c in ready:
        attempt(c.close)
    emit(k, steps, TOTAL, LOG[-120:], check(True))


async def canceller(tasks, throws):
    for i in range(60):
        await asyncio.sleep(0)
        if throws and i % throws == throws - 1:
            task = tasks[i % len(tasks)]
            for f in task.get_stack():
                keep(f.f_generator)
            LOG.append(task.cancel())


async def main(throws, tops):
    async def timed(n):
        async with asyncio.timeout(1000):
            return await f0(n)
    tasks = [asyncio.create_task(asyncio.wait_for(f0(n), 1000) if n % 2 else timed(n)) for n in range(tops)]
    other = asyncio.create_task(canceller(tasks, throws))
    LOG.append([type(x).__name__ + str(x) if isinstance(x, BaseException) else x for x in await asyncio.gather(*tasks, return_exceptions=True)])
    await other


def drive_asyncio(k, looks, every, throws, tops):
    global ASYNCIO
    begin(looks, every)
    ASYNCIO = True
    try:
        asyncio.run(main(throws, tops))
    except ERRORS as e:
        LOG.append((type(e).__name__, str(e)))
    ASYNCIO = False
    quiet()
    emit(k, TOTAL, LOG[-120:], check(True))


def worker(n, loop, throws, tops):
    me = threading.get_ident()
    try:
        if loop:
            LOOPS.add(me)
            try:
                asyncio.run(main(throws, tops))
            except ERRORS:
                pass
        else:
            ready = [f0(i) for i in range(tops)]
            steps = 0
            while ready and steps < 400:
                c = TOPS[me] = ready.pop(0)
                steps += 1
                try:
                    if steps > tops and throws and steps % throws == 0:
                        c.throw(Thrown("at %d" % steps))
                    else:
                        c.send(None)
                    look(2)
                    ready.append(c)
                except StopIteration:
                    pass
                except (*ERRORS, GeneratorExit) as e:
                    keep_traceback(e)
                del TOPS[me]
            for c in ready:
                attempt(c.close)
        ENDED.append(n)
    except BaseException as e:
        ENDED.append((n, type(e).__name__, str(e)))
    finally:
        LOOPS.discard(me)
        sys.setprofile(None)
        sys.settrace(None)
        sys.set_coroutine_origin_tracking_depth(0)


def drive_threads(k, looks, every, throws, tops):
    """Only what was kept is compared: the rest depends on the switches."""
    global THREADS, CALLS
    begin(looks, every)
    CALLS = -400
    for kept in TOPS, LOOPS, ENDED:
        kept.clear()
    interval = sys.getswitchinterval()
    THREADS = True
    try:
        sys.setswitchinterval(1e-6)
        threads = [threading.Thread(target=worker, args=(n, (n + k) % 3 == 0, throws, tops)) for n in range(3)]
        for t in threads:
            t.start()
        for t in threads:
            t.join()
    finally:
        sys.setswitchinterval(interval)
        THREADS = False
    quiet()
    emit(k, sorted(ENDED, key=str), check(True))
    gc.collect()


def drive_signals(k, looks, every, throws, tops):
    """A signal's handler raises in the functions of the program, also between
    the call that makes a coroutine and its await."""
    global THREADS, CALLS

    def raises(number, frame):
        if frame is not None and (frame.f_code.co_name in REAL or frame.f_code.co_name in ("after", "each", "call", "late_body")):
            raise Thrown("signal")

    def send():
        while not ENDED:
            _thread.interrupt_main(signal.SIGUSR1)
            time.sleep(0.0001)
    begin(looks, every)
    CALLS = -400
    for kept in TOPS, LOOPS, ENDED:
        kept.clear()
    try:
        old = signal.signal(signal.SIGUSR1, raises)
    except ValueError:  # not in the main thread
        old = None
    THREADS = True
    sender = threading.Thread(target=send)
    try:
        if old is not None:
            sender.start()
        worker(0, False, throws, tops)
    finally:
        ENDED.append("sender")
        THREADS = False
        if old is not None:
            sender.join()
            signal.signal(signal.SIGUSR1, signal.SIG_IGN)
            signal.signal(signal.SIGUSR1, old)
    quiet()
    emit(k, ENDED, check(True))
    gc.collect()


`
