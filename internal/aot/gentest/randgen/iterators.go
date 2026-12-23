package randgen

import (
	"fmt"
	"slices"
	"strings"
)

// Iterators returns a random program of nested for loops over the builtin types,
// for the iterators that a finished loop leaves to the next one: the loops end
// by themselves, by a break, a return, an exception in the body or at the last
// step, or a jump; some wait in suspended generators; and gc.get_referents takes
// iterators out of frames that run and that wait. One that was taken stays what
// it was. Each line of the output but the first ones of the threads has all that
// the functions returned, as a sum, and ends with the iterators that changed
// after all loops, list[].
func Iterators(seed uint64) string {
	r := newRNG(seed ^ 0x71c3a55e9)
	var b strings.Builder
	fmt.Fprintf(&b, "# iterators %d\n%s", seed, iterHead)
	const functions, generators = 5, 3
	for i := range functions + generators {
		l := iterWriter{r: r, generator: i >= functions, next: i + 1, functions: functions, generators: generators}
		name := fmt.Sprintf("f%d", i)
		if l.generator {
			name = fmt.Sprintf("g%d", i-functions)
		}
		l.line(0, "def %s(a):", name)
		l.line(1, "r = []")
		l.line(1, "n = 0")
		l.line(1, "M = [1, 2, a]")
		l.line(1, "E = {1: 2, 3: a}")
		for range 1 + r.intn(3) {
			l.loop(1, 0)
		}
		l.line(1, "r.append(n)")
		if l.generator {
			l.line(1, "yield n")
		}
		l.line(1, "return r")
		b.WriteString(l.withJumps() + "\n\n")
	}
	b.WriteString("FUNCTIONS = [f0, f1, f2, f3, f4]\n")
	for k := range 3 {
		fmt.Fprintf(&b, "drive(%d, %d)\n", k, 10+r.intn(12))
	}
	fmt.Fprintf(&b, "drive_threads(3, %d)\n", 6+r.intn(10))
	return b.String()
}

type iterWriter struct {
	r                     *rng
	generator             bool
	next                  int // the first function that this one may call
	functions, generators int
	vars                  int
	loops                 []int      // the loops around the line that is written
	lines                 []iterLine // from the def
}

type iterLine struct {
	text  string
	loops []int
	jump  bool // text has a %d for the line of a jump
}

// withJumps returns the function. Its jumps stay in the loops around them or
// leave some: CPython also jumps into another loop of the same depth, whose
// iterators are then those of this one, which orochi refuses.
func (l *iterWriter) withJumps() string {
	var b strings.Builder
	for _, from := range l.lines {
		text := from.text
		if from.jump {
			target := 1
			for range 20 {
				k := 1 + l.r.intn(len(l.lines)-1)
				if to := l.lines[k].loops; len(to) <= len(from.loops) && slices.Equal(to, from.loops[:len(to)]) {
					target = k
					break
				}
			}
			text = fmt.Sprintf(text, target)
		}
		b.WriteString(text + "\n")
	}
	return b.String()
}

func (l *iterWriter) line(ind int, format string, args ...any) {
	l.lines = append(l.lines, iterLine{text: strings.Repeat("    ", ind) + fmt.Sprintf(format, args...), loops: slices.Clone(l.loops)})
}

func (l *iterWriter) pick(from ...string) string { return from[l.r.intn(len(from))] }

// iterable returns what a loop goes over.
func (l *iterWriter) iterable() string {
	return l.pick("L", "L", "L", "T", "T", "D", "S", "M", "[a, n]", "(a, n, 7)", "range(3)", "range(4)", "range(a, a + 3)", "range(n % 3)", "range(9, 0, -3)", "range(0)",
		"{a, 5, 6}", "frozenset((4, 5))", "D.keys()", "D.values()", "E", "E.values()", "dict.fromkeys(T)", "enumerate(L)", "zip(L, T)", "zip(range(2), D)",
		"'abc'", "iter(L)", "iter(range(3))", "iter(D)", "reversed(L)", "map(abs, T)", "[]", "()", "{}", "Odd(n % 3)", "made(n)", "made(n)", "made(a)", "L[1:]", "list(S)", "tuple(D)", "sorted(S)")
}

func (l *iterWriter) loop(ind, depth int) {
	x := fmt.Sprintf("x%d", l.vars)
	l.vars++
	caught := l.r.chance(35)
	if caught {
		l.line(ind, "try:")
		ind++
	}
	if l.r.chance(20) {
		l.line(ind, "for k%s, %s in %s:", x, x, l.pick("D.items()", "E.items()", "P", "[(1, a), (n, 2)]", "enumerate(T)", "zip(S, L)", "Odd(2)"))
	} else {
		l.line(ind, "for %s in %s:", x, l.iterable())
	}
	l.loops = append(l.loops, l.vars)
	l.line(ind+1, "if spent():")
	l.line(ind+2, "return r")
	l.line(ind+1, "n += 1")
	for range 1 + l.r.intn(4) {
		l.statement(ind+1, depth, x)
	}
	l.loops = l.loops[:len(l.loops)-1]
	if l.r.chance(15) {
		l.line(ind, "else:")
		l.line(ind+1, "r.append('else')")
	}
	if caught {
		l.line(ind-1, "except (*ERRORS, NameError) as e:")
		l.line(ind, "r.append(type(e).__name__)")
		if l.r.chance(30) {
			l.line(ind, "steal(e.__traceback__.tb_frame)")
		}
	}
}

func (l *iterWriter) statement(ind, depth int, x string) {
	r := l.r
	c := r.intn(4)
	switch k := r.intn(20); {
	case k < 4 && depth < 3:
		l.loop(ind, depth+1)
	case k < 6:
		l.line(ind, "if %s == %d or n %% 5 == %d:", x, c, c)
		l.line(ind+1, "%s", l.pick("break", "break", "continue", "raise Oops(n)", "return r"))
	case k == 6 || k == 16:
		l.line(ind, "steal(sys._getframe())")
	case k == 17:
		l.line(ind, "comprehend(%s, n)", l.pick("0", "1", "2", "3", "4", "n", "n"))
	case k == 7:
		l.line(ind, "%s", l.pick("states()", "states()", "steal(sys._getframe(), True)", "steal(sys._getframe(), True)"))
	case k == 8:
		l.line(ind, "r.append(%s)", fmt.Sprintf(l.pick("[(y, n) for y in %s]", "{str(y) for y in %s} == 0", "sum(1 for y in %s)", "[y for z in T for y in %s]", "{str(y): n for y in %s}", "[[y for y in (z, 1)] for z in %s]", "[y for y in %s if y != 2]"), l.iterable()))
	case k == 9 && l.next <= l.functions:
		if l.next == l.functions || r.chance(30) {
			// The function itself, with a smaller argument.
			l.line(ind, "if a > 0:")
			l.line(ind+1, "r.append(call(f%d, a - 1))", l.next-1)
			break
		}
		l.line(ind, "r.append(call(f%d, n %% 4))", l.next+r.intn(l.functions-l.next))
	case k == 10 || k == 11:
		// A generator calls those after it only.
		first := max(0, l.next-l.functions)
		if first >= l.generators {
			l.line(ind, "r.append(%s)", x)
			break
		}
		g := first + r.intn(l.generators-first)
		switch r.intn(4) {
		case 0:
			l.line(ind, "for y in g%d(n %% 3):", g)
			l.line(ind+1, "r.append(y)")
			if r.chance(40) {
				l.line(ind+1, "break")
			}
		default:
			l.line(ind, "start(g%d, n %% 3)", g)
		}
	case k == 12 || k == 13:
		if l.generator {
			l.line(ind, "r.append(%s)", x) // it would run itself
			break
		}
		l.line(ind, "%s", l.pick("resume(r)", "resume(r)", "resume(r)", "elsewhere(r)", "gone()", "steal_waiting()", "steal_waiting()", "steal_waiting(True)", "stop(r)"))
	case k == 14:
		l.line(ind, "%s", l.pick("if len(M) < 6: M.append(n)", "if M: M.pop()", "if n == 2: E[n + 5] = n", "E[1] = n", "if n == 3: E.pop(1, None)", "M.clear()"))
	case k == 15:
		if r.chance(40) {
			l.line(ind, "MINE.alone and switch()")
		} else {
			l.line(ind, "jump(%%d)")
			l.lines[len(l.lines)-1].jump = true
		}
	default:
		l.line(ind, "r.append(%s)", x)
	}
	if l.generator && r.chance(45) {
		l.line(ind, "yield %s", l.pick(x, "n", "(n, a)"))
	}
}

const iterHead = `import array
import collections
import gc
import itertools
import operator
import sys
import threading
import warnings
import weakref
import zlib

from rt import emit, switch

warnings.simplefilter("ignore")
sys.unraisablehook = lambda *args: None
L, T, S, D = [3, 1, 2], (5, 2, 8, 1), {1, 2, 3}, {1: 10, 2: 20, 6: 60}
P = [(1, 2), (3, 4), (5, 6)]


class Oops(Exception):
    pass


ERRORS = Oops, RuntimeError, TypeError, ValueError
SEQUENCES = type(iter([])), type(iter(()))
SHRINKING = type(iter(range(0))), type(iter(set()))
ITERATORS = tuple({type(iter(x)) for x in ([], (), range(0), set(), {}, {}.values(), {}.items())})


class Odd:
    """An iterator that raises at the last step."""

    def __init__(self, n):
        self.n = n

    def __iter__(self):
        return self

    def __next__(self):
        self.n -= 1
        if self.n < 0:
            raise Oops("the last step")
        return self.n, 1


# What each thread has: the steps left, the iterators taken from frames, the
# generators that wait, and what happened.
MINE = threading.local()


def begin(steps, alone):
    MINE.alone = alone  # what switch does is for all threads
    MINE.warm = set()
    MINE.steps, MINE.held, MINE.wrong, MINE.waiting, MINE.log, MINE.sum, MINE.probes, MINE.threads, MINE.gone = steps, [], [], [], [], 0, 0, 0, 0


def spent():
    MINE.steps -= 1
    return MINE.steps < 0


def note(x):
    text = repr(x)
    MINE.sum = zlib.crc32(text.encode(), MINE.sum)
    MINE.log.append(text[:40])


def steal(x, step=False):
    """Keeps the iterators that x has. What it finds is not in the output: where
    CPython has a list and an index, orochi has an iterator, and it has some of
    loops that a break ended. A step takes an item from the loop."""
    for v in gc.get_referents(x):
        if type(v) not in ITERATORS:
            continue
        if step and type(v) not in SEQUENCES:
            try:
                next(v, None)
            except RuntimeError:
                pass
        if len(MINE.held) < 300 and not any(v is h for h, _ in MINE.held):
            MINE.held.append((v, [operator.length_hint(v), False]))


def every():
    """Waits in loops of all kinds."""
    for a in [1, 2]:
        for b in (3, 4):
            for c in range(2):
                for d in D:
                    for e in S:
                        for k, v in D.items():
                            yield a


def states():
    """The iterators of ranges and sets have less and less before them, and new
    loops take none that the program has."""
    was = [state(v) for v, _ in MINE.held]
    g = every()
    next(g)
    MINE.wrong += [("taken", x, state(v)) for x, (v, _) in zip(was, MINE.held) if x != state(v)]
    MINE.probes += 1
    if MINE.probes % 2:
        for a in g:
            pass
    for v, last in MINE.held:
        n = operator.length_hint(v)
        if n > last[0] and (type(v) in SHRINKING or last[1]):
            MINE.wrong.append((type(v).__name__, last[0], n))
        # One of a list or tuple that has ended refers to it no more.
        last[:] = n, type(v) in SEQUENCES and len(v.__reduce__()) == 2


def used(n):
    yield from range(n % 4)


SOURCES = [
    lambda n: [1, 2, 3, n], lambda n: list(range(n % 11)), lambda n: (1, 2, n), lambda n: tuple(range(n % 11)), lambda n: range(n % 11), lambda n: range(9, n % 9, -2),
    lambda n: {1, 2, n}, lambda n: frozenset((1, n)), lambda n: {1: n, 2: 3}, lambda n: {1: n, 2: 3}.values(), lambda n: {1: n, 2: 3}.items(), lambda n: "abcde"[n % 5:], lambda n: "\u3042b" * (n % 3),
    lambda n: b"abc"[n % 3:], lambda n: bytearray(b"abc"), lambda n: memoryview(b"abcd"), lambda n: reversed([1, 2, n]), lambda n: reversed({1: 2, n: 3}), lambda n: enumerate([4, n]), lambda n: zip((1, 2), [n, 4]),
    lambda n: map(abs, [1, n]), lambda n: filter(None, [0, n, 1]), used, lambda n: iter([1, 2, 0, 3].pop, 0), lambda n: collections.deque((1, n)), lambda n: itertools.chain([1], (n,)), lambda n: itertools.islice([1, 2, n], 2),
    lambda n: array.array("i", [1, n]), lambda n: [], lambda n: (),
]
NEW = threading.local()


def made(n):
    """An iterator that the program made: new, used in part or to its end, and
    what it goes over may have changed since."""
    k = NEW.k = getattr(NEW, "k", 0) + 1
    source = SOURCES[(k * 7 + n) % len(SOURCES)](n)
    it = iter(source)
    for _ in range((0, 0, 1, 2, 3, 99)[k * k % 6 if k % 5 else 5]):
        if next(it, "end") == "end":
            break
    how = k % 8
    try:
        if how == 1:
            source.append(n)
        elif how == 2:
            source.extend([n] * 9)
        elif how == 3:
            source.pop()
        elif how == 4:
            source.clear()
        elif how == 5:
            del source[1:]
    except (AttributeError, TypeError, IndexError, BufferError, KeyError):
        pass
    return it


def twice(it):
    r = []
    for x in it:
        for y in it:
            r.append((x, y))
            if len(r) % 3 == 0:
                break
    return r


def again(it):
    r = []
    for x in it:
        r.append(x)
        if len(r) == 2:
            break
    for x in it:
        r.append(x)
    for x in it:
        r.append("more")
    return r


# Each of them is a place that sees iterators of all kinds.
PLACES = [
    lambda it: [x for x in it], lambda it: [(x, 1) for x in it], lambda it: [[y for y in it] for x in it], lambda it: [(x, y) for x in it for y in it], lambda it: [str(x) for x in it],
    lambda it: {str(x) for x in it} == 0, lambda it: {str(x): 1 for x in it}, lambda it: [x for x in it if x], lambda it: [x for x in iter(it)], lambda it: [None for _ in it], lambda it: [*it], twice, again,
    lambda it: sum(1 for x in it),
]


def comprehend(k, n):
    """A warm place gets iterators of the program, and sys.getsizeof shows the
    room of the list."""
    f = PLACES[k % len(PLACES)]
    if k not in MINE.warm:
        MINE.warm.add(k)
        for i in range(12):
            f([1, 2])
    for i in range(3):
        try:
            x = f(made(n + i))
            note((x, sys.getsizeof(x)) if type(x) is list else x)
        except ERRORS as e:
            note(e)


def start(g, n):
    if len(MINE.waiting) < 6:
        g = g(n)
        MINE.waiting.append(g)
        try:
            next(g, None)
        except ERRORS as e:
            note(e)


def resume(r):
    for g in MINE.waiting[-2:]:
        try:
            r.append(next(g, "end"))
        except ERRORS as e:
            r.append(str(e))


def elsewhere(r):
    """Another thread goes on with a generator that waits in a loop."""
    if not MINE.waiting or MINE.threads > 8:
        return
    MINE.threads += 1
    mine, g, got = MINE.__dict__, MINE.waiting[-1], []

    def run():
        MINE.__dict__.update(mine)
        MINE.alone = False
        try:
            got.append(next(g, "end"))
        except ERRORS as e:
            got.append(str(e))
        mine["steps"], mine["log"], mine["sum"] = MINE.steps, MINE.log, MINE.sum

    t = threading.Thread(target=run)
    t.start()
    t.join()
    r.append(got)


class Thing:
    pass


def over(things):
    for t in things:
        pass


def gone():
    """What a loop went over does not live longer for it. With other threads a
    collection may leave it to the next one."""
    if not MINE.alone or MINE.gone > 3:
        return
    MINE.gone += 1
    for kind in list, tuple, set, dict.fromkeys:
        for i in range(10):
            things = [Thing(), Thing()]
            refs = weakref.ref(things[0]), weakref.ref(things[1])
            over(kind(things))
            del things
        gc.collect()
        if refs[0]() is not None or refs[1]() is not None:
            note(("lives", kind.__name__))


def steal_waiting(step=False):
    for g in MINE.waiting[-2:]:
        steal(g, step)
        if g.gi_frame is not None:
            steal(g.gi_frame)


def stop(r):
    if MINE.waiting:
        g = MINE.waiting.pop(0)
        try:
            r.append(g.throw(Oops("stop")) if len(r) % 2 else g.close())
        except (*ERRORS, StopIteration) as e:
            r.append(str(e))


def call(f, *args):
    try:
        return f(*args)
    except (*ERRORS, NameError) as e:
        return type(e).__name__, str(e)


def jump(line):
    """The next line of the caller is another one of it."""
    frame = sys._getframe(1)

    def tracer(f, event, arg):
        if f is not frame:
            return None
        # The collector closes a generator that nothing has, at any time.
        if event == "line" and type(sys.exception()) is not GeneratorExit:
            sys.settrace(None)
            f.f_trace = None
            try:
                f.f_lineno = f.f_code.co_firstlineno + line
            except ValueError as e:
                note("no jump")
        return tracer

    MINE.steps -= 10
    if sys.gettrace() is None and MINE.steps > 0:
        frame.f_trace = tracer
        sys.settrace(tracer)


def rounds(n):
    for i in range(n):
        states()
        for f in FUNCTIONS:
            note(call(f, i % 4))


def changed():
    """Nothing uses an iterator that the program has when all loops are done."""
    if MINE.alone:
        switch(False)
    for g in MINE.waiting:
        call(g.close)
    states()
    held, wrong = MINE.held, MINE.wrong
    was = [state(v) for v, _ in held]
    begin(400, MINE.alone)
    rounds(4)
    waiting = [every() for _ in range(3)]
    for g in waiting:
        next(g)
    if MINE.alone:
        switch(False)
    return wrong + MINE.wrong + [(x, state(v)) for x, (v, _) in zip(was, held) if x != state(v)]


def state(v):
    return type(v).__name__, operator.length_hint(v)


def drive(k, n):
    begin(6000, True)
    gone()
    NEW.k = k * 100
    for i in range(3 * len(PLACES)):
        comprehend(i % len(PLACES), i)
    rounds(n)
    total, log, steps = MINE.sum, MINE.log[-12:], MINE.steps
    emit(k, steps, total, log, changed())


def drive_threads(k, n):
    results = {}

    def run(i):
        begin(3000, False)
        NEW.k = i * 1000
        rounds(n + i)
        total = MINE.sum
        for f in sys._current_frames().values():
            for v in gc.get_referents(f):
                if type(v) in ITERATORS and f is not sys._getframe():
                    others.append(v)
        results[i] = total, changed()

    others = []
    interval = sys.getswitchinterval()
    sys.setswitchinterval(1e-6)
    threads = [threading.Thread(target=run, args=(i,)) for i in range(3)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    sys.setswitchinterval(interval)
    was = [state(it) for it in others]
    begin(1000, True)
    rounds(4)
    wrong = [(x, y) for x, y in zip(was, map(state, others)) if x != y]
    emit(k, [results[i][0] for i in range(3)], wrong + [w for i in range(3) for w in results[i][1]])


`
