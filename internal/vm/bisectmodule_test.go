package vm

// Tests of bisectmodule.go: Python programs that use the _bisect module
// run with orochi and with CPython 3.15 (checkRandBisectHeapqProgram, in
// randommodule_test.go), whose outputs must be the same.

import "testing"

// bisectPrelude imports the module and defines show(label, f), which
// prints repr(f()), or the type and message of the exception f raises, and
// C, whose instances count the calls of their __lt__.
const bisectPrelude = `import _bisect
from _bisect import bisect_left, bisect_right, insort_left, insort_right

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)
    else:
        print(label, '->', repr(r))

class C:
    n = 0
    def __init__(self, v):
        self.v = v
    def __lt__(self, other):
        C.n += 1
        return self.v < other.v
    def __repr__(self):
        return 'C(%r)' % (self.v,)
`

// TestBisectModule compares the module and its functions: names,
// docstrings and text signatures.
func TestBisectModule(t *testing.T) {
	checkRandBisectHeapqProgram(t, bisectPrelude+`
print(_bisect.__name__, repr(_bisect.__doc__))
print([k for k in sorted(_bisect.__dict__) if not k.startswith('__')])
for name in ('bisect_right', 'insort_right', 'bisect_left', 'insort_left'):
    f = getattr(_bisect, name)
    print(name, type(f).__name__, f.__name__, f.__qualname__, f.__module__)
    print(repr(f.__doc__), repr(f.__text_signature__))
`)
}

// TestBisectInts compares bisection of lists of ints, with every lo and hi
// up to the list's length, and the keyword forms of the arguments.
func TestBisectInts(t *testing.T) {
	checkRandBisectHeapqProgram(t, bisectPrelude+`
a = [1, 2, 2, 2, 3, 5, 8, 8, 13]
for x in [-1, 0, 1, 2, 3, 4, 8, 13, 14, 2.5, True]:
    print(x, bisect_left(a, x), bisect_right(a, x))
    out = []
    for lo in (0, 1, 3, 4, 8, 9):
        for hi in (None, -1, -2, 0, 1, 2, 5, 8, 9):
            out.append((bisect_left(a, x, lo, hi), bisect_right(a, x, lo, hi)))
    print(out)
print(bisect_left([], 5), bisect_right([], 5), bisect_left([5], 5), bisect_right([5], 5))
print(bisect_left(a=a, x=3, lo=1, hi=7, key=None), bisect_right(a, x=3, hi=None))
print(bisect_left(a, 3, hi=4), bisect_right(a, 2, lo=2), bisect_left(a, 8, 0, key=None))
print(bisect_left(a, 2, True, False), bisect_right(a, 2, False, True))
for v in [5, 1, 4, 1, 5, 9, 2, 6, 5, 3, 5]:
    insort_left(a, v)
    insort_right(a, -v)
print(a)
b = []
for v in [3, 1, 2, 3, 1]:
    insort_right(b, v, 0, len(b))
    insort_left(b, v + 0.5)
print(b)
print(insort_left(b, 0), insort_right(b, 0, lo=0, hi=None, key=None), b[:3])
print(bisect_left((1, 3, 5), 4), bisect_right('aceg', 'd'), bisect_left(range(0, 100, 7), 50))
`)
}

// TestBisectKey compares bisection with key functions, insort with a key
// (the key of x is searched for and x itself inserted), and keys that
// raise.
func TestBisectKey(t *testing.T) {
	checkRandBisectHeapqProgram(t, bisectPrelude+`
recs = [('a', 1), ('b', 3), ('c', 3), ('d', 7)]
k = lambda r: r[1]
for x in (0, 1, 2, 3, 7, 8):
    print(x, bisect_left(recs, x, key=k), bisect_right(recs, x, key=k),
          bisect_left(recs, x, 1, 3, key=k), bisect_right(recs, x, lo=2, key=k))
L = list(recs)
insort_left(L, ('e', 3), key=k)
insort_right(L, ('f', 3), key=k)
insort_left(L, ('g', 0), key=k)
insort_right(L, ('h', 9), 1, key=k)
print(L)
calls = []
def key(v):
    calls.append(v)
    return -v
d = [9, 7, 7, 4, 1]
print(bisect_left(d, -7, key=key), calls)
calls.clear()
insort_right(d, 7, key=key)
print(d, calls)
show('key raises', lambda: bisect_left([1, 2, 3], 2, key=lambda v: 1 // 0))
show('insort key raises', lambda: insort_left([1, 2, 3], 2, key=lambda v: {}[v]))
show('key not callable', lambda: bisect_right([1, 2, 3], 2, key=5))
show('key not callable, empty', lambda: bisect_right([], 2, key=5))
show('insort key not callable', lambda: insort_right([], 2, key=5))
`)
}

// TestBisectArguments compares the errors of the arguments: lo and hi
// out of range or of the wrong type, objects that are not sequences, and
// the parsing of the arguments.
func TestBisectArguments(t *testing.T) {
	checkRandBisectHeapqProgram(t, bisectPrelude+`
class Idx:
    def __index__(self):
        return 1

a = [1, 2, 3]
show('lo=-1', lambda: bisect_left(a, 2, -1))
show('lo=-1, hi=0', lambda: bisect_right(a, 2, -1, 0))
show('insort lo=-1', lambda: insort_left(a, 2, -1))
show('hi=10', lambda: bisect_left(a, 2, 0, 10))
show('hi=4', lambda: bisect_right(a, 0, 0, 4))
show('lo=7', lambda: bisect_left(a, 2, 7))
show('lo=7, hi=9', lambda: bisect_left(a, 2, 7, 9))
show('lo=Idx()', lambda: bisect_left(a, 2, Idx()))
show('hi=Idx()', lambda: bisect_left(a, 2, 0, Idx()))
show('lo=1.5', lambda: bisect_left(a, 2, 1.5))
show('hi=1.5', lambda: bisect_left(a, 2, 0, 1.5))
show('lo=None', lambda: bisect_left(a, 2, None))
show("hi='3'", lambda: bisect_left(a, 2, 0, '3'))
show('lo=2**63', lambda: bisect_left(a, 2, 2**63))
show('lo=-2**63-1', lambda: bisect_left(a, 2, -2**63 - 1))
show('hi=2**63', lambda: bisect_left(a, 2, 0, 2**63))
show('hi=-2**63-1', lambda: bisect_left(a, 2, 0, -2**63 - 1))
show('insort hi=10', lambda: insort_right([1, 2, 3], 2, 0, 10))
show('int', lambda: bisect_left(5, 1))
show('int hi', lambda: bisect_left(5, 1, 0, 1))
show('dict', lambda: bisect_left({}, 1))
show('dict hi', lambda: bisect_left({1: 2}, 1, 0, 1))
show('set', lambda: bisect_right({1, 2}, 1))
show('set hi', lambda: bisect_right({1, 2}, 1, 0, 0))
show('None', lambda: insort_left(None, 1))
show('no arguments', lambda: bisect_left())
show('one argument', lambda: bisect_right([]))
show('five arguments', lambda: bisect_right([], 1, 0, 1, None))
show('unknown keyword', lambda: bisect_right([], 1, foo=1))
show('a twice', lambda: bisect_right([], 1, a=[]))
show('hi twice', lambda: bisect_left([], 1, 0, 0, hi=0))
show('key positional', lambda: insort_left([], 1, 0, 0, None))
show('x missing', lambda: insort_right(a=[]))
`)
}

// TestBisectCompare compares the comparisons of bisection, counted by
// __lt__: the fast path for items of the type of x, the default path for
// items of other types, __lt__ returning NotImplemented (from then on the
// default path, with the reflected __gt__), results that are not bools,
// and comparisons that raise or empty the list.
func TestBisectCompare(t *testing.T) {
	checkRandBisectHeapqProgram(t, bisectPrelude+`
data = [C(i) for i in range(0, 200, 3)]
for x in (-5, 0, 50, 51, 199, 300):
    C.n = 0
    i = bisect_left(data, C(x))
    nl = C.n
    C.n = 0
    j = bisect_right(data, C(x))
    nr = C.n
    C.n = 0
    k = bisect_left(data, C(x), 10, 40)
    print(x, i, nl, j, nr, k, C.n)

class D(C):
    pass

C.n = 0
print(bisect_left(data, D(100)), C.n)
C.n = 0
print(bisect_right(data, D(100)), C.n)
C.n = 0
mixed = [C(1), D(2), C(3), D(4), C(5)]
print(bisect_left(mixed, C(4)), bisect_right(mixed, D(2)), C.n)

class N:
    lt = 0
    gt = 0
    def __init__(self, v):
        self.v = v
    def __lt__(self, other):
        N.lt += 1
        return NotImplemented
    def __gt__(self, other):
        N.gt += 1
        return self.v > other.v

ndata = [N(i) for i in range(20)]
for x in (-1, 5, 25):
    N.lt = N.gt = 0
    print(x, bisect_left(ndata, N(x)), N.lt, N.gt)
    N.lt = N.gt = 0
    print(x, bisect_right(ndata, N(x)), N.lt, N.gt)

class T:
    def __init__(self, v):
        self.v = v
    def __lt__(self, other):
        return [1] if self.v < other.v else ()

tdata = [T(i) for i in range(10)]
print(bisect_left(tdata, T(4)), bisect_right(tdata, T(4)), bisect_left(tdata, T(4.5)))

class B:
    def __bool__(self):
        raise ValueError('bad bool')

class TB:
    def __init__(self, v):
        self.v = v
    def __lt__(self, other):
        return B()

show('bool raises', lambda: bisect_left([TB(1), TB(2)], TB(1)))

class E:
    def __init__(self, v):
        self.v = v
    def __lt__(self, other):
        raise KeyError('boom %d' % self.v)

show('__lt__ raises', lambda: bisect_right([E(1), E(2), E(3)], E(2)))
show('__lt__ raises, left', lambda: bisect_left([E(1), E(2), E(3)], E(9)))
show('insort __lt__ raises', lambda: insort_left([E(1)], E(2)))

class NoLt:
    pass

show('no __lt__', lambda: bisect_left([NoLt(), NoLt()], NoLt()))
show('int and str', lambda: bisect_right([1, 2, 3], 'a'))

class Mut:
    def __init__(self, v, lst):
        self.v = v
        self.lst = lst
    def __lt__(self, other):
        self.lst.clear()
        return self.v < other.v

lst = []
lst.extend(Mut(i, lst) for i in range(10))
show('list emptied', lambda: bisect_left(lst, Mut(5, lst)))
lst = []
lst.extend(Mut(i, lst) for i in range(10))
show('list emptied, insort', lambda: insort_right(lst, Mut(5, lst), 4, 6))
print(len(lst))

class Grow:
    def __init__(self, v, lst):
        self.v = v
        self.lst = lst
    def __lt__(self, other):
        self.lst.insert(0, Grow(-1, self.lst))
        return self.v < other.v

lst = []
lst.extend(Grow(i, lst) for i in range(16))
show('list grows', lambda: bisect_right(lst, Grow(7, lst)))
print([g.v for g in lst])
`)
}

// TestBisectInsortSequences compares insort into lists, list subclasses
// and other sequences, whose insert method it calls (a list subclass's
// too), and the errors of an insert that is missing or not callable.
func TestBisectInsortSequences(t *testing.T) {
	checkRandBisectHeapqProgram(t, bisectPrelude+`
class L(list):
    def insert(self, i, x):
        print('L.insert', i, x)
        list.insert(self, i, x)

l = L([1, 3, 5])
insort_left(l, 4)
insort_right(l, 3)
insort_right(l, 9, key=lambda v: v)
print(l, type(l).__name__)

class Seq:
    def __init__(self, items):
        self.items = items
    def __len__(self):
        return len(self.items)
    def __getitem__(self, i):
        return self.items[i]
    def insert(self, i, x):
        print('Seq.insert', type(i).__name__, i, x)
        self.items.insert(i, x)
        return 'ignored'

s = Seq([10, 20, 30])
print(insort_right(s, 25), insort_left(s, 5, key=None), insort_left(s, 30, 1, 3))
print(s.items, bisect_left(s, 20), bisect_right(s, 20, key=lambda v: v))

class Seq2(Seq):
    insert = 5

class Seq3:
    def __len__(self):
        return 0
    def __getitem__(self, i):
        raise IndexError(i)

class Seq4(Seq):
    def insert(self, i, x):
        raise RuntimeError('no room')

class Seq5(Seq):
    def __len__(self):
        raise ValueError('no len')

class Seq6(Seq):
    def __getitem__(self, i):
        raise LookupError('item %d' % i)

show('insert not callable', lambda: insort_left(Seq2([1]), 0))
show('no insert', lambda: insort_left(Seq3(), 0))
show('insert raises', lambda: insort_right(Seq4([1]), 2))
show('len raises', lambda: insort_right(Seq5([1]), 2))
show('len raises, hi given', lambda: insort_right(Seq5([1]), 2, 0, 1))
show('getitem raises', lambda: bisect_left(Seq6([1, 2]), 2))
show('tuple', lambda: insort_left((1, 2), 1))
show('str', lambda: insort_right('ab', 'b'))
show('range', lambda: insort_right(range(3), 1))
`)
}
