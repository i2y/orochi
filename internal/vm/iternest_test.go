package vm

import (
	"strconv"
	"strings"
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

// TestIteratorNestTypeCalls nests iterators whose items come from the call of
// a type that runs over its argument, another of these iterators. The depth
// of each is 1, and nothing counted the calls: the process ended.
func TestIteratorNestTypeCalls(t *testing.T) {
	if goroutine_stack_used() == 0 {
		t.Skip("the size of the stack is not known here")
	}
	stdout, stderr := runOrochiInChild(t, 0, `
import csv, weakref
from itertools import *
class M(map): pass
class Lines: # an iterable whose iterator is a weak proxy to a map over a reader
    alive = []
    def __init__(self, it): self.r = M(str, csv.reader(it)); self.alive.append(self.r)
    def __iter__(self): return weakref.proxy(self.r)
kinds = [lambda x, t=t: map(t, [x]) for t in (list, tuple, set, frozenset, dict, frozendict, bytes, bytearray)]
kinds += [lambda x: filter(tuple, [x]), lambda x: filterfalse(list, [x]), lambda x: dropwhile(list, [x]),
          lambda x: takewhile(set, [x]), lambda x: groupby([x], list), lambda x: starmap(list, [(x,)]),
          lambda x: starmap(max, [x]), lambda x: map(list, chain([x])), csv.reader, lambda x: csv.reader(map(str, x)),
          lambda x: csv.reader(Lines(x)), lambda x: map(list[int], [x]), lambda x: map(weakref.proxy(list), [x])]
for i, f in enumerate(kinds):
    x = iter([1, 2])
    for _ in range(1000000): x = f(x)
    try: next(x)
    except RecursionError as e: print(i, str(e)[-29:])
    x = None
print([*map(list, ['ab', (1,)])], [*filter(tuple, ['', 'a'])], [*starmap(max, [iter([1, 3])])], [*csv.reader(map(str, [1, 2]))])
`)
	want := ""
	for i := range 21 {
		// Most of them reach the limit of the stack first, and the call of
		// list[int] that of nested calls.
		want += strconv.Itoa(i) + " while calling a Python object\n"
	}
	want += "[['a', 'b'], [1]] ['a'] [3] [['1'], ['2']]\n"
	if stdout != want || stderr != "" {
		t.Errorf("got:\n%s%.2000s", stdout, stderr)
	}
}

// TestIteratorNestsJoined joins deep nests by calls that take the items of
// one for an item of the next: together they need more stack than there is.
// Only every 32nd of these calls looks at the stack, and the process ended.
func TestIteratorNestsJoined(t *testing.T) {
	if goroutine_stack_used() == 0 {
		t.Skip("the size of the stack is not known here")
	}
	stdout, stderr := runOrochiInChild(t, 0, `
from itertools import *
def gen(it):
    for i in it: yield i
for join in gen, lambda it: map(sum, [islice(it, 1)]), lambda it: iter(it.__next__, None):
    x = repeat(1)
    for _ in range(12):
        for _ in range(199000): x = map(abs, x)
        x = join(x)
    try: print(next(x))
    except RecursionError as e: print(str(e)[:14], str(e)[-20:])
`)
	want := strings.Repeat("Stack overflow  in nested iterators\n", 3)
	if stdout != want || stderr != "" {
		t.Errorf("got:\n%s%.2000s", stdout, stderr)
	}
}

// TestIteratorGuards checks that the guards in a nest change nothing that a
// program sees: the items, what a StopIteration carries, an iterator that goes
// on after its end, and __reduce__.
func TestIteratorGuards(t *testing.T) {
	stdout, stderr, _ := runOrochi(`
from itertools import *
class I:
    def __init__(self, *items): self.items = list(items)
    def __iter__(self): return self
    def __next__(self):
        i = self.items.pop(0)
        if i is None: raise StopIteration('end')
        return i
def take(it, n):
    for _ in range(n):
        try: yield next(it)
        except StopIteration as e: yield 'stop %s' % e.value
levels = {
    'map': lambda it: map(abs, it), 'map2': lambda it: map(max, repeat(0), it), 'filter': lambda it: filter(None, it),
    'accumulate': lambda it: accumulate(it, lambda a, b: b), 'compress': lambda it: compress(it, repeat(1)),
    'compress2': lambda it: compress(repeat(5), it), 'dropwhile': lambda it: dropwhile(callable, it),
    'takewhile': lambda it: takewhile(bool, it), 'filterfalse': lambda it: filterfalse(callable, it),
    'islice': lambda it: islice(it, None), 'starmap': lambda it: starmap(int, zip(it)), 'tee': lambda it: tee(filter(None, it))[0],
    'cycle': cycle, 'enumerate': lambda it: map(lambda t: t[1], enumerate(it)),
    'zip_longest': lambda it: map(lambda t: t[0], zip_longest(it)), 'batched': lambda it: map(sum, batched(it, 1)),
    'pairwise': lambda it: map(lambda t: t[1], pairwise(chain([0], it))), 'groupby': lambda it: map(lambda t: t[0], groupby(it)),
}
for name, f in levels.items():
    it = I(1, 2, None, 3, None)
    for _ in range(2003): it = f(it)
    print(name, *take(it, 4))
def children(it):
    a = it.__reduce__()[1]
    return a[1] if type(it) in (map, filter) else a[0]
for f in lambda it: map(abs, it), lambda it: filter(None, it), zip, enumerate:
    it = repeat(1)
    made = [it]
    for _ in range(3001): it = f(it); made.append(it)
    while made:
        if it is not made.pop(): print('differs')
        if made: it = children(it)
print('end')
`)
	// CPython 3.15 prints the same.
	want := `map 1 2 stop end 3
map2 1 2 stop end 3
filter 1 2 stop end 3
accumulate 1 2 stop end 3
compress 1 2 stop end 3
compress2 5 5 stop end 5
dropwhile 1 2 stop end 3
takewhile 1 2 stop end 3
filterfalse 1 2 stop end 3
islice 1 2 stop end stop None
starmap 1 2 stop end 3
tee 1 2 stop None 3
cycle 1 2 1 2
enumerate 1 2 stop end 3
zip_longest 1 2 stop None stop None
batched 1 2 stop None stop None
pairwise 1 2 stop None stop None
groupby 1 2 stop None 3
end
`
	if stdout != want || stderr != "" {
		t.Errorf("got:\n%s%.2000s", stdout, stderr)
	}
}
