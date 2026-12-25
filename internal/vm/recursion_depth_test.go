package vm

import (
	"strconv"
	"strings"
	"testing"
)

// checkSmallStack is checkChildProgram with a stack of at most 64 MB: a
// recursion that nothing bounds ends the process soon.
func checkSmallStack(t *testing.T, src, want string) {
	t.Helper()
	stdout, stderr := runOrochiInChild(t, 64<<20, src)
	if stdout != want {
		t.Errorf("stdout differs:\n%s\nsource:\n%s", lineDiff(stdout, want), src)
	}
	if stderr != "" {
		t.Errorf("stderr: %.2000s", stderr)
	}
}

// TestCloseGeneratorChain closes, and throws into, chains of generators that
// are longer than the stack of Go is deep. The frames of a chain do not take
// from that stack while it runs. A short chain does the same in CPython.
func TestCloseGeneratorChain(t *testing.T) {
	const src = `
import sys
N = 30
sys.setrecursionlimit(10**9)
log = []
def g(n, end):
    if n == 0:
        yield from end
    elif n % (N // 3) == 0:
        try: yield from g(n - 1, end)
        finally: log.append(n * 3 // N)
    else:
        yield from g(n - 1, end)
async def a(n, end):
    if n == 0:
        await end
    elif n % (N // 3) == 0:
        try: await a(n - 1, end)
        finally: log.append(n * 3 // N)
    else:
        await a(n - 1, end)
class End:
    def __init__(self, how): self.how = how
    def __iter__(self): return self
    __await__ = __iter__
    def __next__(self): return 1
    def close(self):
        if self.how == 'raise': raise KeyError('close')
    def throw(self, e):
        if self.how == 'raise': raise e
        return self.how
def show(f, *args):
    try: print(f(*args))
    except BaseException as e: print(type(e).__name__, e)
def start(f, how):
    x = f(N, End(how))
    print(x.send(None))
    return x

for f in g, a:
    for how in 'go on', 'raise':
        x = start(f, how)
        show(x.close); print(log); log.clear()
        show(x.close)
        print(x.gi_running if f is g else x.cr_running)

        x = start(f, how)
        show(x.throw, ValueError('v')); print(log); log.clear()
        print(x.gi_running if f is g else x.cr_running)
        show(x.send, None)
        show(x.throw, GeneratorExit() if how == 'go on' else KeyError(2)); print(log); log.clear()
        x = None
`
	n := "300000"
	if framestressBuild {
		n = "3000" // it moves all frames at each call
	}
	long := strings.Replace(src, "N = 30\n", "N = "+n+"\n", 1)
	// The output does not depend on N.
	want, _ := runOrochiInChild(t, 0, src)
	checkSmallStack(t, long, want)
	checkSameAsCPython(t, src)
}

// TestGetterIsType has a type as the getter of a special method that the call
// of the type looks up again. Nothing counts the call of such a type.
func TestGetterIsType(t *testing.T) {
	checkSmallStack(t, `
def show(f, a):
    try: print(f(a))
    except RecursionError as e: print(str(e))
for name, getter, f in [('__iter__', list, iter), ('__iter__', tuple, list), ('__iter__', set, iter),
        ('__iter__', dict, iter), ('__iter__', enumerate, iter), ('__int__', int, int), ('__float__', float, float),
        ('__len__', bool, len), ('__bool__', bool, bool), ('__bytes__', bytes, bytes), ('__reversed__', reversed, reversed),
        ('__buffer__', memoryview, memoryview)]:
    show(f, type('A', (), {name: property(getter)})())
class Zip:
    __get__ = zip
Zip.__iter__ = Zip()
show(iter, Zip())
class B:
    x = property(list)
    def __iter__(self): return iter([1, 2])
print(B().x)
`, strings.Repeat("maximum recursion depth exceeded while calling a Python object\n", 13)+"[1, 2]\n")
}

// TestOrigClassIsAlias calls a GenericAlias that sets __orig_class__ by a call
// of itself.
func TestOrigClassIsAlias(t *testing.T) {
	checkSmallStack(t, `
from types import GenericAlias
class A:
    def __init__(self, *args): pass
class L(A, list): pass
for t in A, L:
    t.__setattr__ = staticmethod(GenericAlias(t, int))
    try: print(GenericAlias(t, int)())
    except RecursionError as e: print(e)
    del t.__setattr__
    print(type(GenericAlias(t, int)()).__name__)
`, `maximum recursion depth exceeded
A
maximum recursion depth exceeded
L
`)
}

// longClassChain makes a chain of N classes with a metaclass that has a
// short mro().
const longClassChain = `
class Meta(type):
    def mro(cls): return [cls, object] if cls.__name__ == 'First' else [cls, First, object]
First = Meta('First', (), {})
last = First
for i in range(N): last = Meta('C', (last,), {})
`

// TestLongClassChain changes the first class of a long chain of classes.
func TestLongClassChain(t *testing.T) {
	stdout, stderr := runOrochiInChild(t, 1<<20, "N = 12000"+longClassChain+`
print(hasattr(last, 'x'), hasattr(last(), '__len__'))
First.x = 1
First.__len__ = lambda self: 3
prop = First.__iter__ = property(lambda self: lambda: iter('ab'))
print(last.x, len(last()), [*last()], last.__base__.__base__.x)
print(issubclass(last, First), isinstance(last(), First))
prop.__init__(lambda self: lambda: iter('cd'))
print([*last()])
del First.__len__
print(hasattr(last(), '__len__'))
import abc, collections.abc
collections.abc.Sequence.register(First) # sets a flag of all subclasses
match last():
    case [*_]: print('sequence')
`)
	const want = `False False
1 3 ['a', 'b'] 1
True True
['c', 'd']
False
sequence
`
	if stdout != want || stderr != "" {
		t.Errorf("got:\n%s%.2000s", stdout, stderr)
	}
}

// TestLongClassChainBases sets the bases of the first class of a long chain,
// with a stack that is nearly as large as Python code may make it.
func TestLongClassChainBases(t *testing.T) {
	if goroutine_stack_used() == 0 {
		t.Skip("the size of the stack is not known here")
	}
	t.Setenv("OROCHI_CHILD_USED", strconv.Itoa(maxNativeStack-512<<10))
	checkChildProgram(t, "N = 6000"+longClassChain+`
class Q: y = 5
class R(Q): pass
class First2(R): pass
class Second(First2): pass
try: First.__bases__ = R,
except RecursionError as e: print(str(e).partition(") ")[2], First.__bases__, hasattr(last, 'y'))
First2.__bases__ = Q,
print(Second.mro() == [Second, First2, Q, object], Second.y)
`, "in a chain of classes (<class 'object'>,) False\nTrue 5\n")
}

// TestNestedRegexCode compiles nested code of a regular expression, which only
// a program that calls _sre.compile can give.
func TestNestedRegexCode(t *testing.T) {
	const src = `
import _sre
from re import _constants as C
def nest(n, op, args, item): # op with skip, args and an item, which is op again
    size, sizes = len(item), []
    for i in range(n):
        sizes.append(size + 2 + len(args))
        size += 3 + len(args)
    code = []
    for skip in reversed(sizes): code += [op, skip, *args]
    code += item + [C.SUCCESS] * (n + 1)
    return [int(c) for c in code]
def run(*args):
    try:
        p = _sre.compile('p', 0, nest(*args), 0, {}, ())
        return p.match('abc')
    except RecursionError as e: return str(e)[-23:]
    except RuntimeError as e: return e
for op, args in (C.ASSERT, (0,)), (C.MIN_REPEAT_ONE, (1, 1)), (C.REPEAT_ONE, (1, 1)):
    print(run(3, op, args, [C.ANY]), run(DEPTH // 10, op, args, [C.ANY]), run(DEPTH, op, args, [C.ANY]))
print(run(2, C.ASSERT, (0,), [C.SUCCESS]))
`
	if goroutine_stack_used() != 0 { // the size of the stack is known here
		t.Setenv("OROCHI_CHILD_USED", strconv.Itoa(maxNativeStack-4<<20))
		stdout, stderr := runOrochiInChild(t, 0, strings.Replace(src, "DEPTH", "100000", -1))
		if n := strings.Count(stdout, " in a regular expression"); n != 5 || stderr != "" {
			t.Errorf("got:\n%s%.2000s", stdout, stderr)
		}
	}
	checkSameAsCPython(t, strings.Replace(src, "DEPTH", "40", -1))
}

// TestNestedCodeFilename gives nested code objects a new file name.
func TestNestedCodeFilename(t *testing.T) {
	stdout, stderr := runOrochiInChild(t, 8<<20, `
import _imp
def f(): pass
c = f.__code__
for i in range(200000): c = c.replace(co_consts=(c, None))
_imp._fix_co_filename(c, 'new')
n = 0
while type(c.co_consts[0]) is type(c):
    n += c.co_filename == 'new'
    c = c.co_consts[0]
print(n, c.co_filename)
`)
	if stdout != "200000 new\n" || stderr != "" {
		t.Errorf("got:\n%s%.2000s", stdout, stderr)
	}
}

// TestQueueHoldsQueue destroys the last of many queues between interpreters each
// of which holds the only reference to the one before it.
func TestQueueHoldsQueue(t *testing.T) {
	stdout, stderr := runOrochiInChild(t, 4<<20, `
import _interpqueues as q, gc
from concurrent import interpreters
last = interpreters.create_queue()
for i in range(30000):
    next = interpreters.create_queue()
    next.put(last)
    last = next
del next
gc.collect(); gc.collect()
print(len(q.list_all()))
q.destroy(last.id)
print(len(q.list_all()))
`)
	if stdout != "30001\n0\n" || stderr != "" {
		t.Errorf("got:\n%s%.2000s", stdout, stderr)
	}
}

// TestWaitingTaskChain has a collection look at a long chain of tasks, each of
// which waits for the next one. What the event loop would report of a task shows
// the task that it waits for.
func TestWaitingTaskChain(t *testing.T) {
	t.Setenv("GOGC", "off") // the first collection finds all tasks waiting
	stdout, stderr := runOrochiInChild(t, 4<<20, `
import asyncio, gc
async def wait(i): await tasks[i + 1]
async def main():
    loop = asyncio.get_running_loop()
    tasks[:] = [loop.create_task(wait(i)) for i in range(30000)] + [loop.create_future()]
    await asyncio.sleep(0)
    gc.collect()
    print(tasks[0]._fut_waiter is tasks[1])
    tasks[-1].set_result(1)
    print(await tasks[0])
tasks = []
asyncio.run(main())
`)
	if stdout != "True\nNone\n" || stderr != "" {
		t.Errorf("got:\n%s%.2000s", stdout, stderr)
	}
}
