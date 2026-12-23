package vm

import "testing"

// TestSetRandomSameAsCPython runs random set operations on elements whose
// hashes often are the same, and compares the results with the order of their
// elements and the number of calls of __eq__. Some of these calls change the
// set or raise.
func TestSetRandomSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import random

R = random.Random(20261223)
calls = 0
action = None

class K:
    def __init__(self, n, h): self.n, self.h = n, h
    def __hash__(self): return self.h
    def __repr__(self): return 'K%d' % self.n
    def __eq__(self, other):
        global calls
        calls += 1
        if action: action()
        return isinstance(other, K) and self.n == other.n or isinstance(other, int) and self.n == other

class S(str):
    def __hash__(self): return R0
    def __eq__(self, other): return str.__eq__(self, other)

R0 = 40
def key():
    k = R.randrange(9)
    if k < 3: return R.choice([-2, -1, 0, 1, 2, 5, 8, 16, 2**61 - 1, 2**61, 2**61 - 3, R.randrange(200)])
    if k == 3: return float(R.randrange(20))
    if k == 4: return K(R.randrange(8), R.randrange(4) * 8)
    if k == 5: return (R.randrange(3), R.randrange(3))
    if k == 6: return True
    if k == 7: return S(R.randrange(3))
    return R.randrange(2000) * 1024

def make(n): return [key() for _ in range(n)]

# The hash of a tuple of ints, of an int and of a float is the same in all runs.
def show(x):
    if type(x) in (set, frozenset): return type(x).__name__ + repr(list(x))
    return repr(x)

OPS = ['issubset', 'issuperset', 'isdisjoint', 'union', 'intersection', 'difference', 'symmetric_difference',
       'update', 'intersection_update', 'difference_update', 'symmetric_difference_update',
       '__eq__', '__ne__', '__lt__', '__le__', '__gt__', '__ge__']
one = ['add', 'discard', 'remove', '__contains__']

def run(f, *a):
    try:
        return show(f(*a))
    except (KeyError, ValueError, RuntimeError) as e:
        return type(e).__name__ + str(e)

for n in range(4000):
    size = R.choice([0, 1, 3, 5, 9, 30, 200])
    a = set(make(size))
    for _ in range(R.randrange(size // 2 + 1)): a.discard(key() if R.random() < .5 or not a else a.pop())
    b = R.choice([set, frozenset, frozenset])(R.sample(list(a), R.randrange(len(a) + 1)) + make(R.choice([0, 0, 1, 40])))
    action = None
    L, D = [list(a), list(b)], [dict.fromkeys(a), dict.fromkeys(b)]
    out = []
    mode = R.randrange(8)
    if mode == 0:
        left = [R.randrange(1, 4)]
        def action():
            left[0] -= 1
            if left[0] == 0: raise ValueError('eq')
    elif mode == 1:
        def action():
            if R.random() < .1: a.clear()
    elif mode == 2:
        def action():
            if R.random() < .2: a.add(R.randrange(10**6))
    else:
        action = None
    for _ in range(4):
        if R.random() < .6:
            op = R.choice(OPS)
            x, y = (a, b) if R.random() < .7 else (b, a)
            if op[0] != '_': y = R.choice([y, y, y, L[x is a], D[x is a]])
            if hasattr(x, op): out.append(op + run(getattr(x, op), y))
        else:
            op = R.choice(one)
            out.append(op + run(getattr(a, op), key()))
    action = None
    f = frozenset(x for x in a if type(x) is not S)
    print(n, mode, calls, out, show(a), hash(f), len(a), a.__sizeof__())
`)
}
