package gentest_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest/progrun"
)

// A capturedProgram has loops in code whose variables are in cells, since a
// function inside it has them too.
type capturedProgram struct {
	src string
	// ran are the functions of which the code of a loop has to run, always
	// those of which it has to run also where the functions have code, and
	// never those of which no loop has code.
	ran, always, never []string
}

var capturedPrograms = map[string]capturedProgram{
	"generators": {src: `
from rt import emit
def gen(n):
    total = 0
    get = lambda: total
    for i in range(n):
        for j in range(i):
            total += j
        got = yield total, get()
        if got:
            total += got
        for j in range(5):
            total += j * 2
    for i in range(n):
        total -= i
    yield total, get()
g = gen(12)
emit(next(g))
for k in range(11):
    emit(g.send(k))
emit(list(g))
async def co(n):
    total = 0
    get = lambda: total
    for i in range(n):
        total += i * 3
    return total, get()
async def agen(n):
    total = 0
    get = lambda: total
    for i in range(n):
        for j in range(i):
            total += j + 1
        yield total, get()
async def drain(n):
    out = []
    add = lambda: len(out)
    async for x in agen(n):
        out.append(x)
    for i in range(n):
        out.append(i)
    return out[-4:], add(), await co(n)
c = drain(9)
try:
    c.send(None)
except StopIteration as e:
    emit(e.value)
`, ran: []string{"gen", "co", "agen", "drain"}},

	"classes": {src: `
from rt import emit
def make(n):
    base = n * 2
    class K:
        total = 0
        for i in range(n):
            total += i * base
        names = [i for i in range(3)]
        def cls(self, m):
            s = 0
            for i in range(m):
                s += i
                if __class__ is not K:
                    s += 1000
            return s, __class__.__name__
        def up(self, m):
            s = 0
            for i in range(m):
                s += super().__sizeof__() * 0 + i
            return s
    return K
for n in 3, 90:
    K = make(n)
    emit((K.total, K.names, K().cls(90), K().up(90)))
class Annotated[T]:
    size = 0
    for i in range(80):
        size += i
    x: T
    def m(self) -> T:
        s = 0
        for i in range(self.size):
            s += i
        return s, len(__class__.__type_params__)
emit((Annotated.size, Annotated().m(), sorted(Annotated.__annotations__)))
total = 0
fs = []
for i in range(200):
    total += i
    fs.append(lambda: i + total)
emit((total, fs[0]()))
emit([f() for f in [lambda: i for i in range(4)]])
`, ran: []string{"make.<locals>.K.cls", "Annotated.m", "<module>"}},

	"cells": {src: `
from rt import emit
def free_only(n):
    k = 3
    def inner(m):
        s = 0
        for i in range(m):
            s += i * k
        return s
    return inner(n), inner(2)
def both(n):
    a = 1
    def inner(m):
        nonlocal a
        b = 2
        get = lambda: (a, b)
        for i in range(m):
            a += b
            b += i
        return get()
    out = []
    for i in range(n):
        out.append(inner(i * 9) + (a,))
        a += 1
    return out, a, inner(40)
def emptied(n, at):
    v = 5
    def drop():
        nonlocal v
        del v
    s = 0
    try:
        for i in range(n):
            s += v
            if i == at:
                drop()
    except NameError as e:
        return s, i, type(e).__name__, str(e)
    return s, v
def empty(n):
    s = 0
    try:
        for i in range(n):
            s += i
            if i > 4:
                s += late
    except NameError as e:
        return s, i, type(e).__name__, str(e)
    late = 1
    return s, lambda: late
def outer_empty(n):
    def inner():
        s = 0
        for i in range(n):
            s += i
            if i > 4:
                s += late
        return s
    try:
        return inner()
    except NameError as e:
        return type(e).__name__, str(e)
    late = 1
def deleted(n):
    s = 0
    v = 1
    get = lambda: v
    for i in range(n):
        v = i
        s += get()
        del v
        try:
            get()
        except NameError as e:
            s += 1
    try:
        return s, v
    except UnboundLocalError as e:
        return s, str(e)
def changed(n):
    v = 1
    def change(i):
        nonlocal v
        v = "text" if i % 9 == 7 else None if i % 9 == 5 else 2.5 if i % 9 == 3 else 1 << 70 if i % 9 == 2 else i
    out = []
    for i in range(n):
        change(i)
        if v is None:
            out.append("none")
        elif isinstance(v, str):
            out.append(v + "!")
        else:
            out.append(v * 2)
    return out
def handled(n):
    s = 0
    v = 6
    get = lambda: v
    for i in range(n):
        try:
            s += v // (i % 4)
            v += 1
        except ZeroDivisionError:
            s += get()
            v -= 1
    return s, v, get()
for n in 4, 30:
    emit((free_only(n), both(n % 11), emptied(n, 20), outer_empty(n), deleted(n), changed(n), handled(n)))
    r = empty(n)
    emit(r[0] if callable(r[1]) else r)
`, ran: []string{"free_only.<locals>.inner", "both", "both.<locals>.inner", "emptied", "empty", "outer_empty.<locals>.inner", "deleted", "changed", "handled"}},

	"others": {src: `
import sys
from rt import emit
def contents(n):
    v = 1
    get = lambda: v
    cell = get.__closure__[0]
    s = 0
    for i in range(n):
        v += 1
        if i % 5 == 3:
            cell.cell_contents = i * 10
        if i == 11:
            cell.cell_contents = 1.5
        s += v
    return s, v, get()
def frames(n):
    v = 1
    w = 0
    get = lambda: v
    f = sys._getframe()
    s = 0
    for i in range(n):
        if i % 5 == 3:
            f.f_locals["v"] = v + 100
        if i % 7 == 6:
            f.f_locals["w"] = w + 7
        s += v + w + f.f_locals["v"]
        v += 1
    return s, v, w, get()
def poke(name, value):
    f = sys._getframe(1)
    f.f_locals[name] = value(f.f_locals[name])
def poked(n):
    v = 1
    get = lambda: v
    s = 0
    for i in range(n):
        s += v
        if i % 4 == 1:
            poke("v", lambda x: x + i)
        if i % 4 == 2:
            poke("s", lambda x: x + 1)
        v += 1
    return s, v, get()
lines = []
def tracer(frame, event, arg):
    if frame.f_code.co_name == "traced":
        lines.append((event, frame.f_lineno - frame.f_code.co_firstlineno, frame.f_locals.get("v")))
        if event == "line" and len(lines) == 9:
            frame.f_locals["v"] = 500
    return tracer
def traced(n):
    v = 0
    get = lambda: v
    for i in range(n):
        v += i
        if i == 5:
            sys.settrace(tracer)
            sys._getframe().f_trace = tracer
        if i == 9:
            sys.settrace(None)
            sys._getframe().f_trace = None
    return v, get()
def long(n):
    v = 0
    get = lambda: v
    for i in range(n):
        v += i & 3
        if v & 1023 == 5:
            emit(get())
    return v
for n in 3, 40:
    emit((contents(n), frames(n), poked(n)))
emit(traced(20))
old = sys.gettrace()
emit(lines)
emit(long(60000))
`, ran: []string{"contents", "frames", "poked", "traced", "long"}},

	// A comprehension puts something else into the register of the variable of
	// the function that has the name of its own: such loops have no code, nor those
	// after it. That of kept puts another cell there.
	"comprehensions": {src: `
import sys
from rt import emit
def around(x, n):
    g = lambda: x
    s = 0
    for i in range(n):
        s += x + g()
        s += sum([x * 2 for x in (i, 1)])
        x += 1
    return s, x, g()
def within(x, n):
    g = lambda: x
    return [x * 2 + g() for x in range(n)][-3:], x, g()
def deeper(x, n):
    g = lambda: x
    return [[x + y for y in range(x)] for x in range(n)][-2:], x, g()
def kept(x, n):
    g = lambda: x
    fs = [lambda: x for x in range(n)]
    return list(map(lambda f: f(), fs))[-3:], x, g()
def fails(x, n):
    g = lambda: x
    try:
        [n // (n - 2 - x) for x in range(n)]
    except ZeroDivisionError:
        pass
    return x, g()
def before(x, n):
    g = lambda: x
    s = 0
    for i in range(n):
        s += x * i + g()
        x += 1
    return s, [x + 1 for x in range(n)][-1], x, g()
def after(x, n):
    g = lambda: x
    first = [x + 1 for x in range(n)]
    s = 0
    for i in range(n):
        s += x * i + g()
        x += 1
    return first[-1], s, x, g(), [x for x in "ab"], x
for n in 4, 60:
    emit((around(5, n), within(5, n), deeper(5, n), kept(5, n), fails(5, n), before(5, n), after(5, n)))
`, ran: []string{"before"}, never: []string{"around", "within", "deeper", "fails", "after"}},
}

// TestCapturedLoops runs capturedPrograms with only their loops compiled, and
// again while a collector, signals, threads and switches of the thread disturb
// them, and as a Go program that embeds orochi and cancels the run in a loop.
// Then it runs them with their functions compiled too.
func TestCapturedLoops(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	testLoopPrograms(t, capturedPrograms)
}

func testLoopPrograms(t *testing.T, set map[string]capturedProgram) {
	var programs []progrun.Program
	for name, p := range set {
		programs = append(programs, progrun.Program{Name: name, Src: p.src})
	}
	for _, only := range []bool{true, false} {
		t.Run(map[bool]string{true: "loops", false: "all"}[only], func(t *testing.T) { checkCaptured(t, set, programs, only) })
	}
}

func checkCaptured(t *testing.T, set map[string]capturedProgram, programs []progrun.Program, only bool) {
	opts := scriptOptions(t, nil)
	opts.OnlyLoops = only
	built, err := progrun.Build(programs, opts)
	if err != nil {
		t.Fatal(err)
	}
	runs := []progrun.Options{{}, {Env: []string{"RT_DISTURB=all"}}}
	for _, mode := range progrun.EmbedModes {
		runs = append(runs, progrun.Options{Embed: mode})
	}
	for _, run := range runs {
		run.Processes = opts.Processes
		results, err := built.Run(run)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range results {
			if r.Failure != progrun.Same {
				t.Errorf("%s (%v %s): %s", r.Name, run.Env, run.Embed, r.Explain())
			}
			loops := map[string]int64{}
			for name, n := range r.Runs {
				if name, _, ok := strings.Cut(name, " loop "); ok {
					_, name, _ = strings.Cut(name, ".")
					loops[name] += n
				}
			}
			p := set[r.Name]
			for _, name := range p.ran {
				// What disturbs a run can keep the interpreter from the loops.
				if only && run.Env == nil && loops[name] == 0 {
					t.Errorf("%s (%v %s): no compiled loop of %s ran", r.Name, run.Env, run.Embed, name)
				}
			}
			for _, name := range p.always {
				if run.Env == nil && loops[name] == 0 {
					t.Errorf("%s (%v %s): no compiled loop of %s ran", r.Name, run.Env, run.Embed, name)
				}
			}
			for name := range loops {
				if slices.Contains(p.never, name) {
					t.Errorf("%s: a loop of %s has code", r.Name, name)
				}
			}
			if run.Env == nil && run.Embed == "" {
				if strings.Contains(r.Want, "Traceback") {
					t.Errorf("%s ends with an error: %s", r.Name, r.Want)
				}
				t.Logf("%s: %d entries, %d stops, loops %v", r.Name, r.Entries, r.Stops, loops)
			}
		}
	}
}
