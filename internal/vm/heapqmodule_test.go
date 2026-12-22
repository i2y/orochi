package vm

// Tests of heapqmodule.go: Python programs that use the _heapq module run
// with orochi and with CPython 3.15 (checkRandBisectHeapqProgram, in
// randommodule_test.go), whose outputs must be the same.

import "testing"

// heapqPrelude imports the module and defines show(label, f), which
// prints repr(f()), or the type and message of the exception f raises; C,
// whose instances count the calls of their __lt__ (and log the operands
// when C.log is a list); rand, a generator of reproducible ints; and
// isheap and ismaxheap.
const heapqPrelude = `import _heapq
from _heapq import (heappush, heappop, heapify, heapreplace, heappushpop,
                    heappush_max, heappop_max, heapify_max, heapreplace_max,
                    heappushpop_max)

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)
    else:
        print(label, '->', repr(r))

class C:
    n = 0
    log = None
    def __init__(self, v):
        self.v = v
    def __lt__(self, other):
        C.n += 1
        if C.log is not None:
            C.log.append((self.v, other.v))
        return self.v < other.v
    def __repr__(self):
        return 'C(%r)' % (self.v,)

def rand(n, seed):
    out = []
    x = seed
    for _ in range(n):
        x = (x * 1103515245 + 12345) % 2**31
        out.append(x % 1000)
    return out

def isheap(h):
    return all(not h[c] < h[i] for i in range(len(h))
               for c in (2*i + 1, 2*i + 2) if c < len(h))

def ismaxheap(h):
    return all(not h[i] < h[c] for i in range(len(h))
               for c in (2*i + 1, 2*i + 2) if c < len(h))
`

// TestHeapqModule compares the module and its functions: names,
// docstrings, text signatures and __about__.
func TestHeapqModule(t *testing.T) {
	checkRandBisectHeapqProgram(t, heapqPrelude+`
print(_heapq.__name__, repr(_heapq.__doc__))
print(repr(_heapq.__about__))
print([k for k in _heapq.__dict__ if not k.startswith('__')])
print(sorted(k for k in _heapq.__dict__ if k.startswith('__') and k != '__file__'))
for name in ('heappush', 'heappushpop', 'heappop', 'heapreplace', 'heapify',
             'heappush_max', 'heappushpop_max', 'heappop_max',
             'heapreplace_max', 'heapify_max'):
    f = getattr(_heapq, name)
    print(name, type(f).__name__, f.__name__, f.__qualname__, f.__module__, f.__self__ is _heapq)
    print(repr(f.__doc__), repr(f.__text_signature__))
`)
}

// TestHeapqInts compares heaps of ints made by every function, on both
// sides of the size from which heapify works in the cache friendly order,
// and the functions on empty heaps.
func TestHeapqInts(t *testing.T) {
	checkRandBisectHeapqProgram(t, heapqPrelude+`
for n in [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 15, 16, 17, 31, 32, 33, 100, 1000,
          2500, 2501, 2502, 2600, 4095, 4096, 4097, 5000]:
    data = rand(n, n + 1)
    h = list(data)
    print(n, heapify(h), isheap(h), h[:10], hash(tuple(h)), end=' ')
    h = list(data)
    heapify_max(h)
    print(ismaxheap(h), h[:10], hash(tuple(h)))

data = rand(60, 7)
h = []
for v in data:
    heappush(h, v)
print(h, isheap(h))
print([heappop(h) for _ in range(len(data))] == sorted(data), h)
h = []
for v in data:
    heappush_max(h, v)
print(h, ismaxheap(h))
print([heappop_max(h) for _ in range(len(data))] == sorted(data, reverse=True), h)

h = [1, 3, 5, 7, 9, 11]
print(heapreplace(h, 6), h)
print(heapreplace(h, 0), h)
print(heappushpop(h, -1), h)
print(heappushpop(h, 8), h)
print(heappushpop(h, 3), h)
h = [11, 9, 7, 5, 3, 1]
print(heapreplace_max(h, 6), h)
print(heapreplace_max(h, 20), h)
print(heappushpop_max(h, 30), h)
print(heappushpop_max(h, 4), h)
print(heappushpop_max(h, 9), h)
print(heappushpop([], 5), heappushpop_max([], 5))
h = [5]
print(heappop(h), h, heappop_max([7]), heapreplace([1], 2), heapreplace_max([1], 2))

h = []
for i, p in enumerate([3, 1, 3, 2, 1, 3]):
    heappush(h, (p, i, 'task%d' % i))
print([heappop(h) for _ in range(6)])
h = [2.5, 1, True, 0.5, 3]
heapify(h)
print(h)
h = [[3], [1, 2], [1], []]
heapify_max(h)
print(h)

for f in (heappop, heappop_max):
    show(f.__name__ + '([])', lambda: f([]))
for f in (heapreplace, heapreplace_max):
    show(f.__name__ + '([], 1)', lambda: f([], 1))
for f in (heapify, heapify_max):
    show(f.__name__ + '([])', lambda: f([]))
`)
}

// TestHeapqCompare compares the comparisons the functions make, counted
// and logged by C.__lt__ (which operand is self tells the order of the
// operands), for heaps of every small size and for heaps that heapify
// makes in the cache friendly order.
func TestHeapqCompare(t *testing.T) {
	checkRandBisectHeapqProgram(t, heapqPrelude+`
for n in range(0, 14):
    for f in (heapify, heapify_max):
        h = [C(v) for v in rand(n, 3 * n + 1)]
        C.log = []
        f(h)
        print(f.__name__, n, len(C.log), C.log, [c.v for c in h])

# The cache friendly order sifts the same nodes over the same subtrees as
# the plain one, so only the order of the comparisons tells them apart.
for n in (100, 1000, 2499, 2500, 2501, 2502, 3000, 4095, 4096, 4097, 6000):
    for f in (heapify, heapify_max):
        h = [C(v * 10000 + i) for i, v in enumerate(rand(n, n))]
        C.log = []
        f(h)
        print(f.__name__, n, len(C.log), hash(tuple(C.log)), C.log[:3],
              C.log[-3:], hash(tuple(c.v for c in h)))

def run(label, f, h, *args):
    C.log = []
    r = f(h, *args)
    print(label, r, C.log, [c.v for c in h])

base = rand(21, 5)
for f in (heapify, heapify_max):
    push = heappush if f is heapify else heappush_max
    pop = heappop if f is heapify else heappop_max
    replace = heapreplace if f is heapify else heapreplace_max
    pushpop = heappushpop if f is heapify else heappushpop_max
    h = [C(v) for v in base]
    f(h)
    run(push.__name__, push, h, C(-5))
    run(push.__name__, push, h, C(5000))
    run(push.__name__, push, h, C(500))
    run(pop.__name__, pop, h)
    run(pop.__name__, pop, h)
    run(replace.__name__, replace, h, C(-5))
    run(replace.__name__, replace, h, C(5000))
    run(replace.__name__, replace, h, C(500))
    run(pushpop.__name__, pushpop, h, C(-5))
    run(pushpop.__name__, pushpop, h, C(5000))
    run(pushpop.__name__, pushpop, h, C(h[0].v))
    run(pushpop.__name__, pushpop, [], C(1))
    while len(h) > 1:
        run(pop.__name__, pop, h)
    run(pop.__name__, pop, h)

class D(C):
    pass

h = [C(4), D(2), C(3), D(1)]
C.log = []
heapify(h)
print(C.log, [type(c).__name__ for c in h])
`)
}

// TestHeapqCompareResults compares comparisons whose __lt__ returns
// NotImplemented (so that the reflected __gt__ runs) or results that are
// not bools, whose __bool__ may raise, and comparisons of items that
// cannot be compared, with the heap each failure leaves.
func TestHeapqCompareResults(t *testing.T) {
	checkRandBisectHeapqProgram(t, heapqPrelude+`
class N:
    log = []
    def __init__(self, v):
        self.v = v
    def __lt__(self, other):
        N.log.append(('lt', self.v, other.v))
        return NotImplemented
    def __gt__(self, other):
        N.log.append(('gt', self.v, other.v))
        return self.v > other.v

h = [N(v) for v in rand(9, 2)]
heapify(h)
print(N.log, [n.v for n in h])
N.log = []
heappush(h, N(-1))
print(heappop_max(h).v, N.log, [n.v for n in h])

class T:
    def __init__(self, v):
        self.v = v
    def __lt__(self, other):
        return [1] if self.v < other.v else ''
    def __repr__(self):
        return 'T(%r)' % (self.v,)

h = [T(v) for v in rand(12, 4)]
heapify(h)
print(h)
heapify_max(h)
print(h)

class B:
    def __bool__(self):
        raise ValueError('bad bool')

class TB(T):
    def __lt__(self, other):
        return B()

h = [TB(2), TB(1)]
show('bool raises', lambda: heapify(h))
print(h)

class E:
    count = 0
    def __init__(self, v):
        self.v = v
    def __lt__(self, other):
        E.count += 1
        if E.count == E.limit:
            raise KeyError('boom %d %d' % (self.v, other.v))
        return self.v < other.v

for f in (heapify, heapify_max):
    for limit in (1, 5, 17, 40):
        h = [E(v) for v in rand(30, limit)]
        E.count, E.limit = 0, limit
        show('%s, limit %d' % (f.__name__, limit), lambda: f(h))
        print([e.v for e in h])
for n, limit in ((3000, 2000), (5000, 9000)):
    h = [E(v) for v in rand(n, 11)]
    E.count, E.limit = 0, limit
    show('heapify %d, limit %d' % (n, limit), lambda: heapify(h))
    print(hash(tuple(e.v for e in h)))
for f, args in ((heappush, (E(-1),)), (heappop, ()), (heapreplace, (E(999),)),
                (heappushpop, (E(999),)), (heappush_max, (E(1999),)),
                (heappop_max, ()), (heapreplace_max, (E(-1),)),
                (heappushpop_max, (E(-1),))):
    h = [E(v) for v in rand(15, 6)]
    E.limit = 0
    (heapify if 'max' not in f.__name__ else heapify_max)(h)
    E.count, E.limit = 0, 2
    show(f.__name__, lambda: f(h, *args))
    print([e.v for e in h])

class NoLt:
    pass

show('no __lt__', lambda: heapify([NoLt(), NoLt()]))
h = [1]
show('int and str', lambda: heappush(h, 'a'))
print(h)
h = [1, 2]
show('str and int', lambda: heappushpop_max(h, 'a'))
print(h)
`)
}

// TestHeapqMutation compares comparisons that change the heap: emptying
// it or adding to it (the size checks), replacing its items with the
// size kept, and making the list move its items, which the functions must
// read again after each comparison.
func TestHeapqMutation(t *testing.T) {
	checkRandBisectHeapqProgram(t, heapqPrelude+`
class M:
    action = None
    def __init__(self, v, heap):
        self.v = v
        self.heap = heap
    def __lt__(self, other):
        a = M.action
        if a is not None:
            M.action = None
            a(self.heap)
        return self.v < other.v
    def __repr__(self):
        return 'M(%r)' % (self.v,)

def clear(h):
    h.clear()

def grow(h):
    h.append(M(-100, h))

def shrink(h):
    del h[-1]

def reverse(h):
    h.reverse()

def move(h):
    h.extend([M(0, h)] * 5000)
    del h[-5000:]

def swap(h):
    h[:] = [M(-x.v, h) for x in h]

def heap(n):
    h = []
    h.extend(M(v, h) for v in rand(n, 9))
    return h

ops = [
    ('heappush', lambda h: heappush(h, M(-1, h))),
    ('heappush_max', lambda h: heappush_max(h, M(9999, h))),
    ('heappop', heappop),
    ('heappop_max', heappop_max),
    ('heapreplace', lambda h: heapreplace(h, M(9999, h))),
    ('heapreplace_max', lambda h: heapreplace_max(h, M(-1, h))),
    ('heappushpop', lambda h: heappushpop(h, M(9999, h))),
    ('heappushpop_max', lambda h: heappushpop_max(h, M(-1, h))),
    ('heapify', heapify),
    ('heapify_max', heapify_max),
]
for name, op in ops:
    for action in (clear, grow, shrink, reverse, move, swap):
        h = heap(12)
        if 'max' in name:
            heapify_max(h)
        else:
            heapify(h)
        M.action = action
        show('%s, %s' % (name, action.__name__), lambda: op(h))
        print(len(h), [m.v for m in h])

calls = [0]

class Late(M):
    def __lt__(self, other):
        calls[0] += 1
        if calls[0] == 2700:
            del self.heap[100:]
        return self.v < other.v
h = []
h.extend(Late(v, h) for v in rand(3000, 9))
show('heapify 3000, shrink', lambda: heapify(h))
print(len(h), calls[0])
`)
}

// TestHeapqArguments compares the errors of the arguments: heaps that are
// not lists, the counts of arguments and keyword arguments, and list
// subclasses, whose methods the functions do not call.
func TestHeapqArguments(t *testing.T) {
	checkRandBisectHeapqProgram(t, heapqPrelude+`
for f in (heappush, heapreplace, heappushpop, heappush_max, heapreplace_max,
          heappushpop_max):
    name = f.__name__
    show(name + '((), 1)', lambda: f((), 1))
    show(name + '(None, 1)', lambda: f(None, 1))
    show(name + '([])', lambda: f([]))
    show(name + '()', lambda: f())
    show(name + '([], 1, 2)', lambda: f([], 1, 2))
    show(name + '([], item=1)', lambda: f([], item=1))
    show(name + '(heap=[], item=1)', lambda: f(heap=[], item=1))
for f in (heappop, heapify, heappop_max, heapify_max):
    name = f.__name__
    show(name + '((1,))', lambda: f((1,)))
    show(name + '({})', lambda: f({}))
    show(name + '()', lambda: f())
    show(name + '([], [])', lambda: f([], []))
    show(name + '(heap=[])', lambda: f(heap=[]))

class L(list):
    def append(self, x):
        print('L.append')
        list.append(self, x)
    def __getitem__(self, i):
        print('L.__getitem__')
        return list.__getitem__(self, i)
    def __setitem__(self, i, x):
        print('L.__setitem__')
        list.__setitem__(self, i, x)
    def __delitem__(self, i):
        print('L.__delitem__')
        list.__delitem__(self, i)
    def __len__(self):
        print('L.__len__')
        return list.__len__(self)
    def pop(self, *args):
        print('L.pop')
        return list.pop(self, *args)
    def __lt__(self, other):
        print('L.__lt__')
        return list.__lt__(self, other)

h = L(rand(10, 1))
heapify(h)
heappush(h, -1)
print(heappop(h), heapreplace(h, 500), heappushpop(h, -2), heappushpop(h, 2000))
heapify_max(h)
heappush_max(h, 5000)
print(heappop_max(h), heapreplace_max(h, 3), heappushpop_max(h, 9999), heappushpop_max(h, 1))
print(type(h).__name__, list.__len__(h), list.__repr__(h))
`)
}
