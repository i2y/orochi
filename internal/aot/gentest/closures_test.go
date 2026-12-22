package gentest_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aot/gentest"
)

// closuresPrelude is the start of the programs of TestClosures.
const closuresPrelude = `
import struct, sys, traceback
import closures
from closures import *

BIG = 2**63 - 1

def fmt(v):
    if type(v) is float:
        return 'f' + struct.pack('<d', v).hex()
    if isinstance(v, (list, tuple)):
        return type(v).__name__ + '[' + ', '.join(map(fmt, v)) + ']'
    if isinstance(v, Base):
        return type(v).__name__ + fmt(vars(v).get('x'))
    if hasattr(v, '__name__'):
        return type(v).__name__ + ' ' + v.__name__
    return type(v).__name__ + ' ' + repr(v)

def cells(f):
    out = []
    for name, c in zip(f.__code__.co_freevars, f.__closure__ or ()):
        try:
            out.append(name + '=' + fmt(c.cell_contents))
        except ValueError:
            out.append(name + ' empty')
    return ' '.join(out)

def show(f, *args, **kw):
    try:
        r = fmt(f(*args, **kw))
    except Exception as e:
        r = 'raises ' + ''.join(traceback.format_exception(e))
    print(f.__qualname__, args, kw, r, '|', cells(f))

class I(int):
    def __radd__(self, other): return ('radd', int(self), other)
    def __add__(self, other): return ('add', int(self), other)

VALUES = [0, 1, -7, 3.5, -0.0, True, None, 's', 't' * 3, BIG, 2**64, [1, 2, 3], (1.5, 2.5), {1: 2}, I(4), Base(3)]
`

// closuresProgram makes the functions of the module closures and calls them:
// with the values that the code gives their variables, and with others, which
// the program writes into the cells.
const closuresProgram = closuresPrelude + `
def every():
    yield add_int(5), (1, 2, BIG, 1.5, True)
    yield add_int(BIG), (0, 1, -1)
    yield add_int(2.5), (1, 2)
    yield add_int('a'), (1, 'b')
    yield add_float(2.0), (1.0, 2, 'x', float('inf'))
    yield add_float(3), (1.0, 2)
    yield polynomial(1.5, -2.0, 0.25), (0.5, 3.0, 1)
    yield polynomial(1, 2, 3), (0.5, 3)
    yield either(True, 3), (1, 2, BIG)
    yield either(False, 3), (1, 2, -BIG)
    yield either(1, 3), (1, 2)
    for x in (None, 1, 's'):
        for f in nothing(x):
            yield f, ()
    for f in text('ab') + text('') + text(None):
        yield f, ('x', 'y' * 50, 3) if f.__name__ == 'join' else ()
    for xs in ([1, 2, 3, 4], [1, BIG, 2.5, 's'], (1, 2, 3), []):
        for f in items(xs, (1.5, 2.5, 3), 1):
            n = f.__code__.co_argcount
            yield f, [(0, 5), (1, 6), (-1, 7), (9, 9), (0, 's')] if n == 2 else (0, 1, 2, -2, 99) if n else ()
    for k in (0, 3, 2.5, None):
        for f in guessed(k):
            yield f, (1.0, 2, 's') if f.__code__.co_argcount else ()
    for t in call_guessed():
        for f in t:
            yield f, (1.0, 2, 's') if f.__code__.co_argcount else ()
    for n in (1, 3, 5):
        for f in mixed(n):
            yield f, ()
    for f in counter(3):
        yield f, (10, 'x', BIG) if f.__name__ == 'reset' else ()
    t = counter(BIG)
    for f in t + t + t:
        yield f, (1,) if f.__name__ == 'reset' else ()
    for f in assign(1):
        yield f, () if f.__name__ == 'look' else (1, 2.5, None, 's', True, BIG, 2**70)
    t = outside(3)(4)
    for f in t + t + outside(3.5)(4):
        yield f, (5, 6, BIG)
    for k in (0, 5, BIG // 2, BIG):
        for f in late(k) + late(k)[::-1]:
            yield f, ()
    for f in shadow(4) + shadow(None):
        yield f, (1, 2)
    for f in loops(9) + loops(2.5):
        yield f, (0, 3, 8, 20)
    yield table([0] * 5, [False] * 5), (0, 1, 0, 4, 5, -1, -1)
    o = Base(5)
    for f in of_object(o) + of_object(o) + of_object(None):
        yield f, () if f.__name__ == 'read' else (1, 's')

def call(f, args):
    if f.__code__.co_argcount == 0:
        for _ in range(4):
            show(f)
    for a in args:
        a = a if type(a) is tuple else (a,)
        # Twice, for the second call of a site can go another way.
        for _ in range(2):
            show(f, *a)

for f, args in every():
    call(f, args)

# The keywords, the defaults and the rest.
for f in shadow(4):
    if f.__name__ != 'only_locals':
        for _ in range(2):
            show(f, 1, y=2)
            show(f, x=3)
            show(f, 1, 2, 3)
            show(f)

# Other code writes the cells, or empties them.
for f, args in every():
    if f.__name__ in ('count', 'triangle'):
        continue
    for i in range(len(f.__closure__ or ())):
        try:
            old = f.__closure__[i].cell_contents
        except ValueError:
            old = 1
        for v in VALUES:
            f.__closure__[i].cell_contents = v
            call(f, args[:1])
        f.__closure__[i].cell_contents = 1
        del f.__closure__[i].cell_contents
        call(f, args[:1])
        f.__closure__[i].cell_contents = old
        call(f, args[:1])

# Go code calls them.
print(list(map(add_int(3), range(5))), sorted([3, -1, 2], key=add_int(1)), max([1.5, 2.5], key=polynomial(-1.0, 0.0, 1.0)))
print(list(filter(either(True, -2), range(5))), min([4, 1, 3], key=either(False, 2)))
tick = counter(2)[0]
print([tick() for _ in range(5)], list(iter(tick, 20)))

# Many functions of one def, at one place that calls them.
adders = [add_int(i) for i in range(20)] + [add_int(0.5), add_int('s'), add_int(BIG)]
for j in range(3):
    for f in adders:
        show(f, j)

# One code with another closure, other globals and other code.
import types
f = add_int(5)
g = types.FunctionType(f.__code__, {'__builtins__': __builtins__}, 'g', None, (types.CellType(7),))
show(f, 1); show(g, 1)
g.__code__ = add_float(2.0).__code__
show(g, 1); show(g, 1.0)
def of(x: int):
    def add(y: int): return x - y
    return add
f.__code__ = of(1).__code__
show(f, 1)

d = Derived(4)
for _ in range(3):
    show(d.cls), show(d.plus, 1), show(d.plus, BIG)
`

// closuresFrames looks at the frames of the functions while they run, and
// writes their variables from there.
const closuresFrames = closuresPrelude + `
class Look:
    def __init__(self, v): self.v = v
    def __radd__(self, other):
        fr = sys._getframe(1)
        names = []
        while fr:
            names.append((fr.f_code.co_qualname, fr.f_lineno - fr.f_code.co_firstlineno))
            fr = fr.f_back
        fr = sys._getframe(1)
        print(names[:2], sorted(fr.f_locals), 'n' in fr.f_locals)
        return other
    __add__ = __radd__
    __repr__ = lambda self: 'Look'

for f in (add_int(Look(1)), add_int(5)):
    for x in (1, Look(2)):
        show(f, x)

# Events of the interpreter: compiled code runs under none.
events = []
def trace(frame, event, arg):
    if frame.f_code.co_filename.endswith('closures.py'):
        events.append((frame.f_code.co_name, event, frame.f_lineno - frame.f_code.co_firstlineno))
    return trace
tick, get, reset, clear = counter(1)
tick()
sys.settrace(trace)
tick(); get(); reset(5); clear()
sys.settrace(None)
print(events)
show(get)
reset(1); show(tick)

# The recursion limit.
def deep(n, f):
    try:
        return f(1) if n == 0 else deep(n - 1, f)
    except RecursionError as e:
        return str(e)
old = sys.getrecursionlimit()
sys.setrecursionlimit(120)
f = add_int(1)
for n in range(90, 125):
    print(n, deep(n, f), end=' ')
print()
sys.setrecursionlimit(old)
`

// TestClosures compares the functions of the module closures in compiled and
// interpreted code, and checks that the compiled code of each accepted one
// ran.
func TestClosures(t *testing.T) {
	_, c := kernelCompare(t, closuresProgram)
	kernelCompare(t, closuresFrames)
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name != gentest.ClosuresModule {
			continue
		}
		n := 0
		for _, v := range reports[i].Verdicts {
			if !strings.Contains(v.QualName, "<locals>") || v.Line >= firstMade(t, reports[i]) {
				continue
			}
			if !v.Accepted {
				if v.QualName != "outside.<locals>.middle" { // it has cells of its own
					t.Errorf("%s is rejected: %s: %s", v.QualName, v.Reason, v.Message)
				}
				continue
			}
			n++
			if c.entries[funcIndex(m.Name+"."+v.QualName)] == 0 {
				t.Errorf("the compiled code of %s did not run", v.QualName)
			}
		}
		if n < 30 {
			t.Errorf("%d functions are accepted", n)
		}
	}
}

// TestClosuresNoStops runs the functions with the values that their code
// expects: nothing is left to the interpreter.
func TestClosuresNoStops(t *testing.T) {
	_, c := kernelCompare(t, `
from closures import *

fs = [add_int(i) for i in range(16)]
value = polynomial(1.5, -2.0, 0.25)
scale = add_float(1.5)
pick, other = either(True, 1), either(False, 1)
tick, get, reset, clear = counter(3)
at, second, put, total = items([1, 2, 3, 4], (1.5, 2.5), 1)
join, twice = text('ab')
inside, set_all = outside(3)(4)
read, remove = late(5)
mark = table([0] * 300, [False] * 300)
count, triangle = loops(9)
both, through, sum_all = guessed(3)
o = Base(1)
get_x, set_x = of_object(o)
acc = 0.0
for i in range(200):
    acc += fs[i & 15](i) + value(0.5) + scale(2.0) + pick(i) + other(i) + tick() + get()
    acc += at(i % 3) + second(i % 2) + put(2, i) + len(join('c')) + len(twice()) + inside(i) + read() + mark(i)
    acc += both(1.5) + through() + sum_all(1) + get_x()
    set_x(i)
    set_all(i)
    if i % 10 == 9:
        reset(i)
print(acc, count(0), triangle(5), total())
`)
	names := 0
	for i, name := range c.names {
		if !strings.HasPrefix(name, gentest.ClosuresModule+".") || c.entries[i] < 50 {
			continue
		}
		names++
		if c.stops[i] != 0 {
			t.Errorf("%s: %d stops in %d runs: %v", name, c.stops[i], c.entries[i], c.kinds[i])
		}
	}
	if names < 18 {
		t.Errorf("only %d functions ran", names)
	}
}

// madeProgram calls the functions of the module closures that make functions
// and call them.
const madeProgram = closuresPrelude + `
import types

def run(name, *lists):
    f = getattr(closures, name)
    for args in lists:
        for _ in range(3):
            show(f, *args)

run('twice', (5,), (BIG,), (BIG - 1,), (2.5,), ('a',))
run('shared', (1, 2), (BIG - 1, 1), (BIG, 1), (2**40, 2**40), (1.5, 2))
run('recursive', (0,), (5,), (20,), (21,), (25,), (2.0,))
run('mutual', (0, 0), (7, 0), (8, 0), (8, -1), (True, 0))
run('with_lambdas', (3,), (0,), (BIG,), (2.5,))
run('defaults', (3, 2.5), (BIG, 1.0), (1, 2), (-2**63, 1.0))
run('add_and_scale', (1, 2, 3), (BIG, 1, 1), (2, BIG, 3))
run('apply_adder', (3, 1, 10), (BIG // 3, 0, 10), (1, 1.5, 3), (1, 2, 0))
run('area', (1,), (100,))
run('one_cell', (0,), (1,), (9,))
run('deep_stop', (1, 2), (2**40, 2**40), (-2**63, 1), (BIG, 1))
run('raises_inside', (1,), (3,), (0,))
run('top_lambda', (3,), (3, 4), (BIG,), ('x',))
run('by_last', ([(1, 2.5), (2, 1.5), (3, 2.5), (4, 0.5)],), ([(1, 'b'), (2, 'a')],), ([(1, 2.5), 7],), ([(1, 2.5), (2,)],))
run('mapped', ([1, 2, 3], 2), ([1, BIG, 3], 2), ([1.5, 2], 1), ([1, 'a'], 2))
run('decorated', (3,), (BIG,), ('a',))
run('call_decorated', (3,), (BIG,), (1.5,))
run('not_yet', (1,), (0,), (2.5,), (-1,))
run('gone', (1,), (5,), (3,))
run('uses_helper', (3,), (BIG,), (1.5,))
run('uses_helper_in_a_loop', (0,), (5,))
old_helper = closures.helper
for other in (lambda x: x - 1000, lambda x: 'a', old_helper):
    closures.helper = other
    run('uses_helper', (3,), (BIG,))
    run('uses_helper_in_a_loop', (0,), (5,))
run('tally', (['a', 'b', 'a'],), (['a', 3, 'a'],), ([],), (['a', []],))
run('collected', (0,), (5,), (2.5,))
run('lambdas_in_a_list', (0,), (10,), (True,))
run('fib', (30,), (2.0,), (200,), ('a',))
print(queens([False] * 6, [False] * 12, [False] * 12, 6), queens([False] * 6, [False] * 12, [None] * 12, 6))
show(queens, [False] * 3, [False] * 12, [False] * 12, 6)

# The functions that come out share their cells with the code that made them.
for name in ('keep', 'keep_two'):
    for args in ((3, 4), (3, -4), (2**40, 2**40), (BIG, 1), (-BIG, 2), (1.5, 2)):
        try:
            f = getattr(closures, name)(*args)
        except Exception as e:
            print(name, args, ''.join(traceback.format_exception(e)))
            continue
        show(f, *([5] if f.__code__.co_argcount else []))
        show(f, *([BIG] if f.__code__.co_argcount else []))

f, g = annotated(3), annotated(4)
print(f.__name__, f.__qualname__, f.__module__, f.__doc__, f.__defaults__, f.__kwdefaults__, f.__dict__, f.__annotations__, f.__type_params__)
print(f.__code__ is g.__code__, f.__closure__[0] is g.__closure__[0], f.__globals__ is vars(closures), f.__builtins__ is g.__builtins__)
show(f, 1); show(g, 1.5)
print(compose(add_int(1), add_float(2.0), 3.0), compose(str, repr, 4), compose(top_lambda, add_int(5), 6))

# Other functions in the cells.
caller, callee = replaced(5)
show(caller, 1)
calls = []
def spy(x):
    fr = sys._getframe(1)
    calls.append((fr.f_code.co_qualname, fr.f_lineno - fr.f_code.co_firstlineno, x))
    return x
at = caller.__code__.co_freevars.index('callee')
for other in (spy, str, add_int(7), add_int('a'), lambda x: x, None, replaced(9)[1], types.FunctionType(callee.__code__, {}, 'z', None, callee.__closure__)):
    caller.__closure__[at].cell_contents = other
    for _ in range(3):
        try:
            print('replaced', caller(1))
        except Exception as e:
            print('replaced', type(e), e, traceback.extract_tb(e.__traceback__)[-1].name)
print(calls)
caller.__closure__[at].cell_contents = callee
show(caller, 1)
callee.__code__ = replaced(1)[0].__code__.replace(co_freevars=('n',)) if False else add_int(1).__code__
show(caller, 1)

# Globals that only the interpreter looks into, and others.
class K(str):
    def __eq__(self, other): return str(self) == other
    def __hash__(self): return hash(str(self))
for extra in ({5: 6}, {K('zz'): 1}, {}, {'__name__': 'other'}, {'__builtins__': {'sum': 1}}):
    ns = {**vars(closures), **extra}
    for name in ('twice', 'with_lambdas', 'keep', 'apply_adder', 'recursive'):
        o = getattr(closures, name)
        f = types.FunctionType(o.__code__, ns, name, o.__defaults__, o.__closure__)
        args = (5, 6, 7)[:o.__code__.co_argcount]
        for _ in range(2):
            show(f, *args)
        r = f(*args)
        if type(r) is types.FunctionType:
            print(r.__module__, r.__globals__ is ns, r.__builtins__ is f.__builtins__)
ns = dict(vars(closures))
del ns['__builtins__'], ns['__name__']
f = types.FunctionType(keep.__code__, ns)
r = f(3, 4)
print(r.__module__, r.__builtins__ is __builtins__, r.__builtins__ is f.__builtins__, r())

# The recursion limit, in calls of functions that code has made.
old = sys.getrecursionlimit()
sys.setrecursionlimit(150)
for n in range(100, 160, 3):
    try:
        print(n, recursive(n) % 1000007, end=' ')
    except RecursionError as e:
        print(n, e, len(traceback.extract_tb(e.__traceback__)) > 90, end=' ')
    try:
        print(mutual(n, 0), end=' ')
    except RecursionError as e:
        print(e, end=' ')
print()
sys.setrecursionlimit(old)

# Frames.
events = []
def trace(frame, event, arg):
    if frame.f_code.co_filename.endswith('closures.py'):
        events.append((frame.f_code.co_name, event, frame.f_lineno - frame.f_code.co_firstlineno))
    return trace
sys.settrace(trace)
shared(1, 2); with_lambdas(3)
sys.settrace(None)
print(events)
`

// firstMade returns the line of the first function of the module closures that
// makes functions and calls them.
func firstMade(t *testing.T, rep *aot.Report) int {
	for _, v := range rep.Verdicts {
		if v.QualName == "twice" {
			return v.Line
		}
	}
	t.Fatal("no function twice")
	return 0
}

// TestClosuresMade compares the functions that make functions in compiled and
// interpreted code.
//
// The interpreter runs these: sorted and list are no builtins that compiled
// code calls, the key of by_last gets the items of any list, and the default of
// a parameter of annotated's function is not of the type of its annotation.
func TestClosuresMade(t *testing.T) {
	interpreted := []string{"by_last", "by_last.<locals>.<lambda>", "mapped", "annotated.<locals>.inner"}
	_, c := kernelCompare(t, madeProgram)
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name != gentest.ClosuresModule {
			continue
		}
		for _, v := range reports[i].Verdicts {
			if v.Line < firstMade(t, reports[i]) || slices.Contains(interpreted, v.QualName) {
				continue
			}
			if !v.Accepted {
				t.Errorf("%s is rejected: %s: %s", v.QualName, v.Reason, v.Message)
			} else if c.entries[funcIndex(m.Name+"."+v.QualName)] == 0 {
				t.Errorf("the compiled code of %s did not run", v.QualName)
			}
		}
	}
}

// TestClosuresMadeNoStops runs these functions with values that their code
// expects.
func TestClosuresMadeNoStops(t *testing.T) {
	_, c := kernelCompare(t, `
from closures import *

acc = 0.0
for i in range(100):
    acc += twice(i) + shared(i, 2) + keep(i, 2)() + keep_two(i, 3)(1) + recursive(9) + mutual(8, 0) + with_lambdas(i)
    acc += defaults(i, 0.5) + add_and_scale(i, 2, 3) + apply_adder(1, i, 5) + area(4) + one_cell(4) + deep_stop(i, 3)
    acc += replaced(i)[0](1) + raises_inside(1) + tally(['a', 'b', 'a'])['a'] + collected(5) + lambdas_in_a_list(5) + fib(40)
print(acc, queens([False] * 6, [False] * 12, [False] * 12, 6))
`)
	names := 0
	for i, name := range c.names {
		if !strings.HasPrefix(name, gentest.ClosuresModule+".") || c.entries[i] < 50 {
			continue
		}
		names++
		if c.stops[i] != 0 {
			t.Errorf("%s: %d stops in %d runs: %v", name, c.stops[i], c.entries[i], c.kinds[i])
		}
	}
	if names < 35 {
		t.Errorf("only %d functions ran", names)
	}
}
