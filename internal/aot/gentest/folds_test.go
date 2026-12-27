package gentest_test

import (
	"runtime"
	"testing"
)

// TestGeneratorExpressions checks the generator expressions that compiled code
// has in place of their calls (../testdata/gen/folds.py) where the interpreter
// has to do them: it begins them again, and what it prints is what it prints
// when it runs all of the program.
func TestGeneratorExpressions(t *testing.T) {
	_, c := kernelCompare(t, foldsPrelude+`
class Log(list):
    def __iter__(self):
        print('iter')
        return super().__iter__()

class Num:
    def __init__(self, x):
        self.x = x
    def __repr__(self):
        return f'Num({self.x!r})'
    def __mul__(self, other):
        print('mul', self.x, other)
        return self.x * other
    def __add__(self, other):
        print('add', self.x, other)
        return self.x + other
    __radd__ = __add__
    def __eq__(self, other):
        print('eq', self.x, other)
        return self.x == other
    def __bool__(self):
        print('bool', self.x)
        return self.x > 0
    def __hash__(self):
        print('hash', self.x)
        return hash(self.x)
    def __format__(self, spec):
        print('format', self.x)
        return 'F'
    def __lt__(self, other):
        print('lt', self.x, other)
        return self.x < other
    __gt__ = __lt__

# Items of other types in the middle, and iterators, whose items can be taken once.
for xs in ([1, 2, 3], [1, 2, 'a'], [1, 2.5, 3], [1, None], [1, 2**64, 3], [2**62, 2**62, 2**62], [], [True, 2], [1, Num(5), 3]):
    for name in 'total', 'least', 'some_items', 'over_calls', 'joined_strs', 'many_constants':
        show(name, xs)
        show(name, iter(xs))
        show(name, tuple(xs))
        show(name, Log(xs))
    for name in 'total_if', 'total_bools', 'some', 'every', 'as_list', 'as_tuple', 'as_set', 'as_sorted', 'one_after_the_other', 'in_conditions', 'in_expressions':
        show(name, xs, 2)
        show(name, (x for x in xs), 2)
        show(name, xs, 2.0)

# What the objects print comes once, also where a value after them stops the code.
for xs in ([1, Num(1), 2], [Num(1), 'a', 1], [Num(3), None], [2, Num(1), 2.5], [1, 2, 'a']):
    for ys in ([1, 2], [Num(1), 2], [2, Num(2), 'a'], []):
        show('members', xs, ys)
        show('members', ys, xs)
        show('lookups', xs, {k: 1 for k in (1, 2, 3)})
        show('lookups', xs, {1: Num(2), 2: 3, 'a': 4})
    show('texts', xs)
    show('in_displays', xs)
show('total', 5)
show('total', None)
show('joined', [1, 2], 5)
show('joined', [1, 2], None)
show('joined_strs', ['a', 'b', 5])
show('joined_strs', ['', 'b', 'c'])

# Floats: the error of the sum, no items, and what is no number.
nan, inf = float('nan'), float('inf')
for xs in ([0.1] * 10, [1e16, 1.0, -1e16], [1e308, 1e308, -1e308], [inf, 1.0], [inf, -inf], [nan, 1.0], [1.0, nan], [-0.0], [-0.0, -0.0], [], [1.0, 2], [2, 1.0], [0.5, 'a']):
    for name in 'total_floats', 'least_float', 'greatest_float', 'every_float', 'total_roots', 'vector_norm', 'vector_biggest', 'vector_by_calls':
        show(name, xs)
    show('total_scaled', xs, 0.5)
    show('total_products', xs, xs)
    show('vector_dot', xs, xs)

# Exceptions, in the generator expression and out of it.
for k in 0, 1, 12, 2.0, 'a':
    show('handled_division', [1, 2, 0, 3], k)
    show('handled_division', [1, 2, 3], k)
show('handled', [])
show('handled', [3, 'a'])
show('unbound', [1, 2], True)
show('unbound', [1, 2], False)
show('unbound', [], False)
show('shared_with_function', [1, 2], 3)
show('shared_with_function', [1, 'a'], 3)
# Comprehensions with variables that the generator expressions in them use.
M = [[1, 2, 3], [4, 5, 6], [7, 8, 9]]
for a, b, n in (M, M, 3), (M, M, 2), (M, M, 4), (M, [[1, 2, 3], [4, 'a', 6], [7, 8, 9]], 3), (M, [[1.5] * 3] * 3, 3), ([], [], 0), ([], [], 1):
    show('product', a, b, n)
for rows, n in (M, 3), (M, 4), ([[1, 2], [3, 'a']], 2), ([[1, 2], (3, 4)], 2), ([], 2):
    show('column_sums', rows, n)
for xs in ([1, 2, 3], [], [1, 'a'], [2, None], [1.5, 2], [2**62, 2**62], [True, 0]):
    for i in 5, 0, 2.5, 'b', None:
        show('shadowed', xs, i)
        show('shadowed_twice', xs, i)
        show('kept_functions', xs, i)
        show('divisions', xs, i)
    show('shadowed_later', xs, True)
    show('shadowed_later', xs, False)
show('counts', ['ab', 'bc', 'c'], 'abcd')
show('counts', ['ab', 5, 'c'], 'abcd')
show('counts', [], '')
show('same_names', [1, 2], 3)
show('same_names', [1, 'a'], 3)

# Sums that the function calls itself for, and items that are something else.
for n in 0, 1, 4:
    show('tree_sums', n)
    show('paths', n, 2)
show('over_endless', [])
show('over_endless', [1])
class Other:
    def size(self):
        print('size')
        return 5
    ones = twos = nothing = total = size
Tree = folds.Tree
for leaf in Tree(2, []), Tree(2**70, []), Tree('a', []), Tree(1.5, ()), Tree(1.5, None), Other(), 5:
    for t in Tree(0.5, [Tree(1.5, []), leaf, Tree(2.5, [])]), Tree(1, [Tree(3, [leaf]), Tree(4, [])]):
        for name in 'size', 'total', 'ones', 'twos', 'nothing':
            try:
                print(name, getattr(t, name)())
            except Exception as e:
                print(name, type(e).__name__, e)

class Grows(dict):
    pass
d = {1: 2, 3: 4}
show('over_items', d)
show('over_items', Grows(d))
show('over_items', {1: 2, 'a': 4})
show('over_keys', {3: 1, 1: 2, 2: 3})
show('over_keys', {3: 1, 'a': 2})
`)
	aotCheckRan(t, c, funcIndex("folds.total"), funcIndex("folds.as_list"), funcIndex("folds.vector_dot"), funcIndex("folds.tree_sums"), funcIndex("folds.paths"))
}

// TestGeneratorExpressionNames changes what the names of the generator
// expressions hold between the calls, and in them.
func TestGeneratorExpressionNames(t *testing.T) {
	kernelCompare(t, foldsPrelude+`
import builtins
XS = [1, 2, 3, 4]

def all_of_them():
    show('total', XS)
    show('some', XS, 3)
    show('every', XS, 9)
    show('as_list', XS, 1)
    show('as_tuple', XS, 1)
    show('as_set', XS, 1)
    show('as_sorted', XS, 1)
    show('greatest', XS, 1)
    show('over_calls', XS)
    show('of_global', XS)
    show('depth', 4)
    show('nested', [XS, XS])

all_of_them()
for name in 'sum', 'any', 'all', 'list', 'tuple', 'set', 'sorted', 'max':
    old = getattr(builtins, name)
    def mine(it, name=name, old=old):
        r = old(it)
        print('mine', name, r)
        return r
    setattr(folds, name, mine)
    all_of_them()
    delattr(folds, name)
    setattr(builtins, name, mine)
    try:
        folds_only = [folds.total(XS), folds.some(XS, 3), folds.every(XS, 9), folds.as_list(XS, 1), folds.as_tuple(XS, 1), folds.as_set(XS, 1), folds.as_sorted(XS, 1), folds.greatest(XS, 1)]
    finally:
        setattr(builtins, name, old)
    print(folds_only)
    all_of_them()

# A function that the generator expression calls: another one, one that looks
# at the frames, one that changes a name that the generator expression reads.
old = folds.square
def looks(x):
    f = sys._getframe(1)
    names = []
    while f is not None and f.f_code.co_filename.endswith('folds.py'):
        names.append((f.f_code.co_name, f.f_lineno, sorted(f.f_locals)))
        f = f.f_back
    print(x, names)
    if x == 3:
        folds.square = old
    if x == 4:
        folds.LIMIT = 1
    return x
folds.square = looks
all_of_them()
folds.square = looks
all_of_them()
folds.square = old
for limit in 2, 2.5, 2**70, 'a', 3:
    folds.LIMIT = limit
    all_of_them()
del folds.LIMIT
show('of_global', XS)
show('of_global', [])
folds.LIMIT = 3
all_of_them()
`)
}

// TestGeneratorExpressionRecursion calls functions that call themselves in a
// generator expression, up to the limit of the recursion: that is where the
// interpreter has it, which counts the frames of the generators.
func TestGeneratorExpressionRecursion(t *testing.T) {
	kernelCompare(t, foldsPrelude+`
def deepest(f, *args):
    # The largest first argument with which f does not raise, by its own count.
    n = 0
    try:
        while n < 2000:
            f(n + 1, *args)
            n += 1
    except RecursionError as e:
        return n, str(e)
    return n, ''

def at(depth, f, *args):
    # f(*args) under so many frames.
    if depth == 0:
        try:
            return f(*args)
        except RecursionError as e:
            return 'RecursionError ' + str(e)
    return at(depth - 1, f, *args)

for limit in 60, 61, 62, 63, 90, 1000:
    old = sys.getrecursionlimit()
    sys.setrecursionlimit(limit)
    try:
        r = [deepest(folds.down), deepest(folds.down_any), deepest(folds.down_nested), deepest(folds.down_max)]
        near = [[at(d, f, *args) for d in range(limit - 25, limit - 2)] for f, args in (
            (folds.total, ([1, 2],)), (folds.nested, ([[1, 2], [3]],)), (folds.over_calls, ([1, 2],)), (folds.joined, ([1, 2], ',')), (folds.some, ([1, 2], 2)))] if limit < 1000 else []
    finally:
        sys.setrecursionlimit(old)
    print(limit, r)
    for x in near:
        print(x)

def trace(f, n):
    try:
        f(n)
    except RecursionError as e:
        tb, names = e.__traceback__, []
        while tb is not None:
            names.append(tb.tb_frame.f_code.co_name + ':' + str(tb.tb_lineno))
            tb = tb.tb_next
        print(len(names), names[-6:])
trace(folds.down, 5000)
trace(folds.down_any, 5000)
trace(folds.down_nested, 5000)
print(folds.depth(5), folds.depth(6))
`)
}

// TestGeneratorExpressionPending runs long generator expressions while there is
// pending work: other threads that wait for the GIL, collections, and a signal
// whose handler raises, which ends one that would run for a long time.
func TestGeneratorExpressionPending(t *testing.T) {
	kernelCompare(t, `
import gc, sys, threading
import folds

old = sys.getswitchinterval()
sys.setswitchinterval(1e-6)
results = [None] * 4
def work(i):
    r = []
    for n in 0, 1, 100, 70000, 200000:
        r.append(folds.over_range(n, i))
        xs = list(range(n))
        r.append((folds.total(xs), folds.greatest(xs, i) if xs else None, folds.some(xs, -1), len(folds.as_list(xs, i))))
        r.append(folds.nested([xs[:300]] * 300))
    results[i] = r
threads = [threading.Thread(target=work, args=(i,)) for i in range(4)]
for th in threads:
    th.start()
for th in threads:
    th.join()
sys.setswitchinterval(old)
for r in results:
    print(r)

# Lists that a generator expression makes start collections.
gc.set_threshold(10)
print(len(folds.nested_list([[1, 2]] * 5000)))
gc.set_threshold(2000)
`)
	if runtime.GOOS == "windows" {
		return // no setitimer
	}
	kernelCompare(t, `
import signal, time
import folds

class Stop(Exception):
    pass
def handler(sig, frame):
    raise Stop
signal.signal(signal.SIGALRM, handler)
for f, args in (folds.over_range, (10**12, 1)), (folds.nested, ([range(10**12)],)), (folds.in_loop, ([1] * 100, 10**12)):
    signal.setitimer(signal.ITIMER_REAL, 0.02)
    try:
        f(*args)
    except Stop:
        print('stopped')
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
`)
}

const foldsPrelude = `
import sys, traceback
import folds

tbs = {}
def show(name, *args):
    try:
        r = getattr(folds, name)(*args)
    except Exception as e:
        tb = e.__traceback__
        frames = []
        while tb is not None:
            f = tb.tb_frame
            if f.f_code.co_filename.endswith('folds.py'):
                frames.append((f.f_code.co_name, tb.tb_lineno, tb.tb_lasti >= 0, sorted((k, type(v).__name__) for k, v in f.f_locals.items() if k != '.0')))
            tb = tb.tb_next
        print(name, type(e).__name__, e, frames)
        text = ''.join(traceback.format_exception(e))
        if text not in tbs:
            tbs[text] = len(tbs)
            print(text, end='')
        print('traceback', tbs[text])
    else:
        print(name, type(r).__name__, repr(r))
`
