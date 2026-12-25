package vm

import (
	"fmt"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// Tests of the iterator of a generator expression's outermost iterable: the
// GET_ITER (GET_AITER for async for) that codegen_comprehension of
// Python/codegen.c inserts before RETURN_GENERATOR. The call that makes the
// generator passes the iterable itself, which is the argument .0, and runs
// that instruction in a frame that is not complete yet.

// TestGenexprIterableArgument checks that the variable .0 of a generator
// expression holds its iterable, that a change of it has no effect on the
// iteration, and that the generator reads the iterable that it was made of.
func TestGenexprIterableArgument(t *testing.T) {
	checkSameAsCPython(t, `import inspect, sys
g = (x for x in range(3))
print(g.gi_frame.f_locals, g.gi_frame.f_lineno, g.gi_suspended, g.gi_running, g.gi_yieldfrom)
print(inspect.getgeneratorstate(g), inspect.getgeneratorlocals(g))
g.gi_frame.f_locals['.0'] = [7, 8]
print(next(g), g.gi_frame.f_locals)
g.gi_frame.f_locals['.0'] = None
print(list(g), g.gi_frame, inspect.getgeneratorlocals(g))
for it in ([1, 2], (1, 2), "ab", {1: 2}, b"ab", {5}, range(2, 9, 3), iter([1, 2]), (y for y in "cd"), enumerate("ef"), {3: 4}.items()):
    g = (x for x in it)
    print(type(it).__name__, g.gi_frame.f_locals['.0'] is it, list(g))
    g = (x for x in it)
    f = g.gi_frame
    first = next(g, None)
    print(first, f.f_locals.get('.0', 0) is it)
    list(g)
def outer(y):
    g = (x + y for x in [1, 2] if y)
    print(g.gi_frame.f_locals, g.gi_code.co_varnames, g.gi_code.co_freevars)
    return g
print(list(outer(2)))
g = ((lambda: x) for x in [1, 2])
print(g.gi_frame.f_locals, g.gi_code.co_varnames, g.gi_code.co_cellvars, [h() for h in g])
g = (a + b for a in range(2) for b in range(a))
print(g.gi_frame.f_locals, g.gi_code.co_varnames)
print(next(g), g.gi_frame.f_locals)
class C:
    z = [1, 2]
    g = (i for i in z)
print(C.g.gi_frame.f_locals, list(C.g))
g = (x for x in [1])
f = g.gi_frame
print(f.f_lineno, f.f_code is g.gi_code, f.f_back, f.f_generator is g)
f.clear()
print(list(g), f.f_locals)
l = [1, 2, 3]
g = (x for x in l)
l.append(4)
print(list(g))
d = {1: 2}
g = (x for x in d)
d[5] = 6
try:
    print(list(g))
except RuntimeError as e:
    print(e)
class L(list):
    def __iter__(self):
        print("iter")
        return iter([42])
g = (x for x in L())
print("made", g.gi_frame.f_locals)
print(list(g))
g = (
    x
    for x in
    [1, 2])
print(g.gi_frame.f_lineno, next(g), g.gi_frame.f_lineno, next(g), next(g, None))
`)
}

// TestGenexprCodeCalled checks functions made of the code of a generator
// expression, which take the iterable, and copies of that code.
func TestGenexprCodeCalled(t *testing.T) {
	checkSameAsCPython(t, `import copy, inspect, marshal, types
g = (x for x in [1])
f = types.FunctionType(g.gi_code, {})
def t(*args, **kwargs):
    try:
        r = f(*args, **kwargs)
        print(type(r).__name__, r.gi_frame.f_locals, list(r))
    except Exception as e:
        print(type(e).__name__, e)
t([1, 2])
t((1, 2))
t("ab")
t(5)
t(None)
t()
t(1, 2)
t(**{'.0': [3]})
t([3], x=1)
print(inspect.signature(f))
c = g.gi_code
print(c.co_varnames, c.co_argcount, c.co_posonlyargcount, c.co_kwonlyargcount, c.co_nlocals, hex(c.co_flags), c.co_name, c.co_qualname, c.co_freevars, c.co_cellvars, c.co_consts)
f = types.FunctionType(marshal.loads(marshal.dumps(c)), {})
print(f.__code__ == c, hash(f.__code__) == hash(c))
t([4, 5])
t(6)
f = types.FunctionType(c.replace(co_name='other'), {})
print(f.__code__ == c)
t({4: 5})
t(6)
f = types.FunctionType(c.replace(co_code=c.co_code), {})
print(f.__code__ == c)
t(range(2))
print(copy.copy(c) is c, copy.deepcopy(c) is c)
f = types.FunctionType(compile("(x async for x in y)", "s", "eval").co_consts[0], {})
try:
    f(5)
except TypeError as e:
    print(e)
class A:
    def __init__(self, n): self.n = n
    def __aiter__(self): return self
    async def __anext__(self):
        if not self.n:
            raise StopAsyncIteration
        self.n -= 1
        return self.n
a = A(3)
g = f(a)
print(type(g).__name__, g.ag_frame.f_locals['.0'] is a, g.ag_code.co_varnames, hex(g.ag_code.co_flags))
async def main():
    return [x async for x in g]
try:
    main().send(None)
except StopIteration as e:
    print(e.value)
f = types.FunctionType(compile("(x for x in y for z in x)", "s", "eval").co_consts[0], {})
t([[1, 2], [3]])
t([1])
`)
}

// TestGenexprIterFails checks what a program sees of an iterable without an
// iterator: the traceback, the frames that __iter__ sees, the events of
// sys.settrace, sys.setprofile and sys.monitoring, and a generator that is
// closed or thrown into before it starts.
func TestGenexprIterFails(t *testing.T) {
	checkSameAsCPython(t, `import gc, sys, traceback
# The callbacks of importlib's module locks run now, not in the middle of the events.
gc.collect()
class Bad:
    def __iter__(self):
        raise ValueError("bad iter")
class NoIter:
    __iter__ = None
class NotIterator:
    def __iter__(self):
        return 5
class Stop:
    def __iter__(self):
        raise StopIteration("stop")
class Frames:
    def __iter__(self):
        f = sys._getframe()
        names = []
        while f:
            names.append((f.f_code.co_name, f.f_lineno))
            f = f.f_back
        print(names)
        return iter([1])
    __aiter__ = __iter__
class NotAsyncIterator:
    def __aiter__(self):
        return 5
class BadAsync:
    def __aiter__(self):
        raise KeyError("aiter")
def f1(it):
    return (x
            for x in
            it)
def f2(it):
    return (x for x in it)
def f3(it):
    return list(x for x in it)
def f4(it):
    return sum((x
       for x in it), 0)
def f5(it):
    return (x async for x in it)
def f6(it):
    return (y for x in it for y in x)
def f7(it):
    return list(z for z in (x for x in it))
def check(f, it):
    print(f.__name__, type(it).__name__)
    try:
        r = f(it)
        print(type(r).__name__)
    except BaseException as e:
        traceback.print_exception(e, file=sys.stdout)
for it in (5, Bad(), NoIter(), NotIterator(), Stop(), Frames(), NotAsyncIterator(), BadAsync(), None):
    for f in (f1, f2, f3, f4, f5, f6, f7):
        check(f, it)
def trace(frame, event, arg):
    print("trace", frame.f_code.co_name, event, frame.f_lineno, arg[0].__name__ if event == 'exception' else type(arg).__name__)
    return trace
def profile(frame, event, arg):
    print("profile", frame.f_code.co_name, event, frame.f_lineno, type(arg).__name__)
def run(f, it):
    try:
        r = f(it)
        if type(r).__name__ == 'generator':
            r = list(r)
        print(r)
    except Exception as e:
        print(type(e).__name__)
for it in (5, Bad(), NotIterator(), [1, 2], (), range(1)):
    for f in (f1, f2, f3, f4, f5, f7):
        print(f.__name__, type(it).__name__)
        sys.settrace(trace)
        run(f, it)
        sys.settrace(None)
        sys.setprofile(profile)
        run(f, it)
        sys.setprofile(None)
M = sys.monitoring
M.use_tool_id(3, "test")
events = 0
def callback(name):
    def report(code, *args):
        args = [type(a).__name__ if not isinstance(a, int) else '' if name != 'LINE' else a for a in args]
        print(name, code.co_name, *args)
    return report
# JUMP depends on the layout of the code
for name in ('PY_START', 'PY_RESUME', 'PY_RETURN', 'PY_YIELD', 'PY_THROW', 'PY_UNWIND', 'RAISE', 'RERAISE', 'EXCEPTION_HANDLED', 'CALL', 'LINE'):
    event = getattr(M.events, name)
    events |= event
    M.register_callback(3, event, callback(name))
for it in (5, Bad(), NotIterator(), [1], ()):
    for f in (f1, f2, f3, f4, f5, f7):
        print(f.__name__, type(it).__name__)
        M.set_events(3, events)
        run(f, it)
        M.set_events(3, 0)
# local events of the code of the generator expression
code = f2.__code__.co_consts[-1]
if not hasattr(code, 'co_code'):
    code = [c for c in f2.__code__.co_consts if hasattr(c, 'co_code')][0]
M.set_local_events(3, code, M.events.PY_START | M.events.PY_RETURN | M.events.PY_YIELD)
run(f2, [1, 2])
run(f2, 5)
M.set_local_events(3, code, 0)
M.free_tool_id(3)
`)
}

// TestGenexprBeforeItStarts checks close(), throw() and send() of a generator
// expression that has not run, and the generator that waits.
func TestGenexprBeforeItStarts(t *testing.T) {
	checkSameAsCPython(t, `import sys, traceback
def new(one_line=True):
    if one_line:
        return (x for x in [1, 2])
    return (
        x
        for x in
        [1, 2])
for one_line in (True, False):
    g = new(one_line)
    print(g.close(), g.gi_frame, list(g))
    g = new(one_line)
    try:
        g.throw(ValueError("thrown"))
    except ValueError as e:
        traceback.print_exception(e, file=sys.stdout)
    print(g.gi_frame, list(g))
    g = new(one_line)
    try:
        g.throw(StopIteration("thrown"))
    except (RuntimeError, StopIteration) as e:
        traceback.print_exception(e, file=sys.stdout)
    g = new(one_line)
    try:
        g.send(1)
    except TypeError as e:
        print(e)
    print(g.send(None), g.send(5))
    try:
        g.send(5)
    except StopIteration as e:
        print(repr(e))
    g = new(one_line)
    print(next(g), g.gi_frame.f_lineno, g.close(), list(g))
def trace(frame, event, arg):
    print(frame.f_code.co_name, event, frame.f_lineno)
    return trace
for one_line in (True, False):
    sys.settrace(trace)
    g = new(one_line)
    sys.settrace(None)
    sys.settrace(trace)
    try:
        g.throw(ValueError)
    except ValueError:
        pass
    sys.settrace(None)
    g = new(one_line)
    sys.settrace(trace)
    list(g)
    g.close()
    sys.settrace(None)
`)
}

// TestThrowBeforeStart checks throw() into a generator, coroutine or async
// generator that has not started: CPython raises the exception at its
// RETURN_GENERATOR, which no handler covers, so a StopIteration or
// StopAsyncIteration stays one, and whose location has no columns.
func TestThrowBeforeStart(t *testing.T) {
	checkSameAsCPython(t, `import sys, traceback
def one_line(): yield 1
def two_lines():
    yield 1
def decorator(f):
    return f
@decorator
def decorated(
        x=1):
    try:
        yield 1
    except ValueError:
        print("caught")
def argument(x=1): yield x
lam = lambda: (yield)
async def agen(): yield 1
async def agen2():
    try:
        yield 1
    finally:
        print("finally")
async def coro(): pass
async def coro2():
    await coro()
def genexpr():
    return (x for x in [1])
def genexpr2():
    return (
        x
        for x in
        [1])
def agenexpr():
    return (
        x
        async for x in
        agen())
def check(name, start, throw):
    g = start()
    try:
        throw(g)
    except BaseException as e:
        print(name, type(e).__name__, e, repr(e.__cause__), repr(e.__context__))
        print([(f.name, f.lineno, f.end_lineno, f.colno, f.end_colno) for f in traceback.extract_tb(e.__traceback__)])
        traceback.print_exception(e, file=sys.stdout)
    else:
        print(name, "no error")
for exc in (StopIteration, StopAsyncIteration, ValueError, GeneratorExit):
    for f in (one_line, two_lines, decorated, argument, lam, genexpr, genexpr2, coro, coro2):
        g = f()
        frame = getattr(g, 'gi_frame', None) or g.cr_frame
        print(frame.f_lineno, frame.f_code.co_firstlineno)
        g.close()
        check(f.__name__, f, lambda g: g.throw(exc("message")))
    for f in (agen, agen2, agenexpr):
        print(f().ag_frame.f_lineno)
        check(f.__name__, f, lambda g: g.athrow(exc("message")).send(None))
        check(f.__name__, f, lambda g: g.asend(None).throw(exc("message")))
def trace(frame, event, arg):
    print(frame.f_code.co_name, event, frame.f_lineno, arg[0].__name__ if event == 'exception' else arg)
    return trace
for f in (one_line, two_lines, decorated, argument, lam, genexpr, genexpr2, coro):
    g = f()
    sys.settrace(trace)
    try:
        g.throw(StopIteration)
    except BaseException as e:
        print(repr(e))
    sys.settrace(None)
    g = f()
    sys.settrace(trace)
    try:
        g.send(None)
        g.close()
    except StopIteration as e:
        print(repr(e))
    sys.settrace(None)
`)
}

// TestJumpToLineOfGenexprIterable checks an assignment to f_lineno that goes
// to the line of the outermost iterable, on which lie the instruction that
// makes the iterator, which has run, and the head of the loop: the loop goes
// on and does not start again.
func TestJumpToLineOfGenexprIterable(t *testing.T) {
	checkSameAsCPython(t, `import sys
def new(it):
    return (
        a
        for a in it
        if a)
def run(event, source, target):
    done = False
    def trace(frame, what, arg):
        nonlocal done
        if frame.f_code.co_name == '<genexpr>' and not done:
            line = frame.f_code.co_firstlineno
            if what == event and frame.f_lineno == line + source and frame.f_locals.get('a'):
                done = True
                frame.f_lineno = line + target
        return trace
    result = []
    g = new([1, 2, 3, 0, 4])
    sys.settrace(trace)
    try:
        for x in g:
            result.append(x)
            if len(result) > 9:
                break
    except ValueError as e:
        print(e)
    finally:
        sys.settrace(None)
    print(event, source, target, done, result)
# C's jumps from the element or from a yield to that line pop the iterator,
# which ends the loop.
run('line', 3, 2)
`)
}

// TestThrowBeforeStartHandler checks that the verifier of marshal data
// follows the exception of a throw() into a generator that has not started
// to a handler that covers its RETURN_GENERATOR, as no code of the compiler
// has: the instructions of that handler run with the registers of that place.
func TestThrowBeforeStartHandler(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, src := range []string{"def f(a):\n    yield a\n", "async def f(a):\n    return a\n", "async def f(a):\n    yield a\n", "f = lambda a: (x for x in a)\n"} {
		module := marshalTestCompile(t, ts, src, "<marshal>")
		var co *PyCodeObject
		for x := module; x != nil; {
			var inner *PyCodeObject
			for _, c := range x.coConsts.ObItem {
				if PyCode_Check(c) {
					inner = asCode(c)
				}
			}
			if inner != nil {
				co = inner
			}
			x = inner
		}
		first := int32(co.coFirsttraceable)
		co.code = genericInstructions(co)
		if first < 1 || len(co.coExceptiontable) == 0 {
			t.Fatalf("%q: no RETURN_GENERATOR or no handler", src)
		}
		h := co.coExceptiontable[len(co.coExceptiontable)-1]
		h.Start, h.End = first-1, first
		co.rare().coExceptiontable = []bytecode.Handler{h}
		if v, msg := marshalTestLoad(ts, marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION)); v.IsNULL() {
			t.Errorf("%q: a handler of RETURN_GENERATOR alone: %s", src, msg)
		}
		// The argument is no cell.
		co.code[h.Target] = bytecode.Instr{Op: bytecode.OpLoadDeref, A: h.Reg, B: 0}
		v, msg := marshalTestLoad(ts, marshalTestDump(t, ts, co.value(), Py_MARSHAL_VERSION))
		if !v.IsNULL() || !strings.Contains(msg, "bad marshal data") {
			t.Errorf("%q: a handler of RETURN_GENERATOR that reads the argument as a cell loads: %s", src, msg)
		}
	}
}

// TestGeneratorCodeWithoutReturnGenerator runs code of generators and
// coroutines that has no instruction for RETURN_GENERATOR, as pyc files and
// marshal data of before it have: throw(), close() and the events before the
// start are those of code that has it.
func TestGeneratorCodeWithoutReturnGenerator(t *testing.T) {
	ts := newInitializedThreadState(t)
	module := marshalTestCompile(t, ts, "def f(a):\n    yield a\n    yield 2\nasync def g(a):\n    return a\nasync def h(a):\n    yield a\n", "<old>")
	var with, without []string
	for _, c := range module.coConsts.ObItem {
		if !PyCode_Check(c) {
			continue
		}
		co := asCode(c)
		with = append(with, fmt.Sprintf("bytes.fromhex('%x')", marshalTestDump(t, ts, c, Py_MARSHAL_VERSION)))
		if co.coFirsttraceable != 1 {
			t.Fatalf("%s: the frame starts at %d", co.coName.goString(), co.coFirsttraceable)
		}
		positions := co.positions()[1:]
		co.code = genericInstructions(co)[1:]
		handlers := append([]bytecode.Handler(nil), co.coExceptiontable...)
		for i := range handlers {
			handlers[i].Start--
			handlers[i].End--
			handlers[i].Target--
		}
		co.rare().coExceptiontable = handlers
		co.lazy().positions.Store(&positions)
		co.setLinetableData("")
		without = append(without, fmt.Sprintf("bytes.fromhex('%x')", marshalTestDump(t, ts, c, Py_MARSHAL_VERSION)))
	}
	run := func(codes []string) string {
		out, stderr, _ := runOrochi("codes = [" + strings.Join(codes, ", ") + "]\n" + `import gc, inspect, marshal, sys, traceback, types
functions = [types.FunctionType(marshal.loads(c), {}) for c in codes]
def frame(g):
    return getattr(g, 'gi_frame', None) or getattr(g, 'cr_frame', None) or getattr(g, 'ag_frame', None)
def throw(g, e):
    try:
        if hasattr(g, 'athrow'):
            g.athrow(e).send(None)
        else:
            g.throw(e)
    except BaseException as x:
        print(repr(x), [(f.name, f.lineno) for f in traceback.extract_tb(x.__traceback__)][1:])
def finish(g):
    if hasattr(g, 'close'):
        g.close()
    else:
        try:
            g.aclose().send(None)
        except StopIteration:
            pass
def all():
    for f in functions:
        for e in KeyError(1), StopIteration(2), GeneratorExit():
            throw(f(1), e)
        g = f(1)
        print(frame(g).f_lineno, frame(g).f_locals, len(gc.get_referents(g)) > 0)
        finish(g)
        print(frame(g))
        if hasattr(g, 'gi_frame'):
            print(list(f(1)))
all()
def trace(frame, event, arg):
    if frame.f_code.co_filename == '<old>':
        print(frame.f_code.co_name, event, frame.f_lineno)
    return trace
sys.settrace(trace)
all()
sys.settrace(None)
M = sys.monitoring
M.use_tool_id(3, 'test')
events = 0
for name in 'PY_START', 'PY_RETURN', 'PY_YIELD', 'PY_THROW', 'PY_UNWIND', 'RAISE', 'LINE', 'BRANCH_LEFT', 'JUMP':
    def callback(code, *args, name=name):
        if code.co_filename == '<old>':
            print(code.co_name, name)
    event = getattr(M.events, name)
    events |= event
    M.register_callback(3, event, callback)
M.set_events(3, events)
all()
M.set_events(3, 0)
M.free_tool_id(3)
`)
		return out + stderr
	}
	want, got := run(with), run(without)
	if got != want || !strings.Contains(want, "PY_THROW") {
		t.Errorf("without RETURN_GENERATOR:\n%s\nwith it:\n%s", got, want)
	}
}
