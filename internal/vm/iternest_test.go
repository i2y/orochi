package vm

import (
	"strconv"
	"testing"
)

// iterNestPrelude defines nest, which nests n iterators of each kind.
const iterNestPrelude = `
from itertools import *
import weakref
kinds = {
    'map': lambda it: map(abs, it), 'map2': lambda it: map(max, count(), it), 'filter': lambda it: filter(None, it),
    'zip': lambda it: zip(it), 'zip2': lambda it: zip('ab', it), 'enumerate': enumerate, 'accumulate': accumulate,
    'batched': lambda it: batched(it, 1), 'chain': chain, 'chain.from_iterable': lambda it: chain.from_iterable([it]),
    'source': chain.from_iterable, 'compress': lambda it: compress(it, 'ab'), 'compress2': lambda it: compress('ab', it),
    'cycle': cycle, 'dropwhile': lambda it: dropwhile(callable, it), 'takewhile': lambda it: takewhile(bool, it),
    'filterfalse': lambda it: filterfalse(callable, it), 'groupby': groupby, 'group': lambda it: next(groupby(it, bool))[1],
    'islice': lambda it: islice(it, 5), 'pairwise': pairwise, 'starmap': lambda it: starmap(lambda *a: a, it),
    'tee': lambda it: tee(filter(None, it))[0], 'zip_longest': lambda it: zip_longest(it), 'subclass': type('M', (map,), {}).__new__,
}
kinds['subclass'] = lambda it, M=type('M', (filter,), {}): M(None, it)
class Proxy: # an iterable whose iterator is a weak proxy to a map
    class M(map): pass
    alive = []
    def __init__(self, it):
        self.m = self.M(abs, it)
        self.alive.append(self.m)
    def __iter__(self): return weakref.proxy(self.m)
kinds['proxy'] = lambda it: filter(None, Proxy(it))
kinds['alternate'] = lambda it: chain(islice(map(abs, it), 5))
def nest(kind, n):
    it = iter([[1], [2]] if kind in ('source', 'starmap') else [1, 2])
    for i in range(n): it = kinds[kind](it)
    return it
`

// TestIteratorNestTooDeep nests iterators over iterators deeper than
// maxIteratorDepth. Go ended the process at some millions of them.
func TestIteratorNestTooDeep(t *testing.T) {
	stdout, stderr, _ := runOrochi(iterNestPrelude + `
for kind in kinds:
    # A group reads its first item when it is made, and a chain takes its iterators as it runs.
    if kind in ('group', 'chain', 'chain.from_iterable', 'alternate'): continue
    try: nest(kind, 200001)
    except RecursionError as e:
        if str(e) != 'maximum depth of iterators over iterators exceeded': print(kind, e)
    else: print(kind)
print('end')
`)
	if stdout != "end\n" || stderr != "" {
		t.Errorf("got:\n%s%s", stdout, stderr)
	}
}

// TestIteratorNestStack takes an item of the deepest nesting of each kind,
// with a limit of the stack that a half of what Go allows is far below.
func TestIteratorNestStack(t *testing.T) {
	stdout, stderr := runOrochiInChild(t, 256<<20, iterNestPrelude+`
for kind in kinds:
    n = 60000 if kind in ('tee', 'alternate', 'proxy') else 20000 if kind == 'group' else 199999
    try: next(nest(kind, n))
    except (TypeError, StopIteration): pass # abs of a tuple; pairwise of one item
print('end')
`)
	if stdout != "end\n" || stderr != "" {
		t.Errorf("got:\n%s%.2000s", stdout, stderr)
	}
}

// TestChainOfItself runs chains whose source gives an iterator over the
// chain itself: RecursionError, where CPython crashes and Go ended the
// process.
func TestChainOfItself(t *testing.T) {
	if goroutine_stack_used() == 0 {
		t.Skip("the size of the stack is not known here")
	}
	checkChildProgram(t, `
from itertools import chain, zip_longest
for f in iter, enumerate, zip, zip_longest, lambda it: map(abs, it), chain, lambda it: chain('', it):
    l = []
    it = chain.from_iterable(l)
    l.append(f(it))
    try: print(next(it))
    except RecursionError as e: print(type(e).__name__, str(e)[:14], str(e)[-24:])
class C(chain): pass
l = [()]
it = C.from_iterable(l)
l.append(it)
try: print(next(it))
except RecursionError as e: print(type(e).__name__)
it = chain.from_iterable([chain('ab', chain('cd', 'e')), chain(chain('f'))])
print(*it)
`, `RecursionError Stack overflow  in a chain of iterators
RecursionError Stack overflow  in a chain of iterators
RecursionError Stack overflow  in a chain of iterators
RecursionError Stack overflow  in a chain of iterators
RecursionError Stack overflow  in a chain of iterators
RecursionError Stack overflow  in a chain of iterators
RecursionError Stack overflow  in a chain of iterators
RecursionError
a b c d e f
`)
}

// TestAnextAwaitableNest nests the awaitables of anext(x, default), without
// and with a stack that is nearly as large as Python code may make it.
func TestAnextAwaitableNest(t *testing.T) {
	const src = `
class X:
    def __init__(self, a): self.a = a
    def __anext__(self): return self.a
class A:
    def __await__(self): yield 1
def nest(n):
    a = A()
    for i in range(n): a = anext(X(a), None)
    return a
print(nest(100).__await__().__next__())
try: print(nest(100000).__await__().__next__())
except RecursionError as e: print(str(e)[:14], str(e)[-29:])
`
	checkChildProgram(t, src, "1\n1\n")
	if goroutine_stack_used() == 0 {
		return // the size of the stack is not known here
	}
	t.Setenv("OROCHI_CHILD_USED", strconv.Itoa(maxNativeStack-4<<20))
	checkChildProgram(t, src, "1\nStack overflow while calling a Python object\n")
}
