package vm

import "testing"

// TestKeyCompareRandom compares tuples that are keys of dicts and members of
// sets, nested, of subclasses and with items whose hashes are the same, with
// CPython: the results, the order of the entries, and which comparisons call
// Python code, change the table or raise.
func TestKeyCompareRandom(t *testing.T) {
	checkSameAsCPython(t, `
import collections, random

R = random.Random(315)
log = []
action = None

class K:
    def __init__(self, n): self.n = n
    def __hash__(self): return 7
    def __repr__(self): return 'K%d' % self.n
    def __eq__(self, other):
        log.append((self.n, getattr(other, 'n', None)))
        if action: action()
        return isinstance(other, K) and self.n == other.n

class T(tuple): pass
class E(tuple):
    __hash__ = tuple.__hash__
    def __eq__(self, other):
        log.append('E')
        return tuple.__eq__(self, other)
class S(str):
    __hash__ = str.__hash__
    def __eq__(self, other):
        log.append('S')
        return str.__eq__(self, other)
N = collections.namedtuple('N', 'a b')
nan = float('nan')
KS = [K(i % 5) for i in range(12)]

def item(depth):
    k = R.randrange(14)
    if k < 3: return R.choice([0, 1, 2, -1, -2, 2**61, 2**61 - 1, 2**70, 2**70 + 0])
    if k == 3: return R.choice([0.0, -0.0, 1.0, 2.0, nan, 1e300, 0.5])
    if k == 4: return R.choice([True, False, None])
    if k == 5: return R.choice(['a', 'ab', 'a' * 30]) + R.choice(['', 'b', '\xe9', '\u3042'])
    if k == 6: return R.choice(KS)
    if k == 7: return R.choice([b'a', b'', 1j, 0j, frozenset([1]), frozenset()])
    if k == 8: return S(R.choice('ab'))
    if depth == 0: return R.randrange(3)
    return tup(depth - 1)

def tup(depth):
    n = R.choice([0, 1, 2, 2, 2, 3, 3, 4])
    items = [item(depth) for _ in range(n)]
    c = R.randrange(8)
    if c == 0: return T(items)
    if c == 1: return E(items)
    if c == 2 and n == 2: return N(*items)
    return tuple(items)

def again(x):
    "an equal object made again, sometimes of another type or with one item changed"
    if isinstance(x, tuple):
        y = [again(i) for i in x]
        c = R.randrange(12)
        if c == 0 and y: y[R.randrange(len(y))] = item(0)
        if c == 1: y.append(1)
        if c == 2: return T(y)
        if type(x) is N and len(y) == 2: return N(*y)
        return type(x)(y) if type(x) is not N else tuple(y)
    if type(x) is int and abs(x) < 2**53: return R.choice([x, x, x, float(x), bool(x) if x in (0, 1) else x])
    if type(x) is str: return ''.join(list(x))
    if type(x) is K: return R.choice([x, K(x.n)])
    return x

def run(f, *a):
    try:
        return repr(f(*a))
    except TypeError as e:
        return str(e)
    except (KeyError, ValueError, RecursionError) as e:
        return type(e).__name__

for n in range(3000):
    keys = [tup(R.randrange(4)) for _ in range(R.choice([2, 5, 20, 60]))]
    more = [again(k) for k in keys] + [again(k) for k in keys]
    R.shuffle(more)
    mode = R.randrange(8)
    # The hash of a nan is its address: how often __eq__ is called is chance.
    chance = 'nan' in repr(keys)
    if chance: mode = 2
    d, s = {}, set()
    left = [R.randrange(1, 6)]
    action = None
    if mode == 0:
        def action():
            left[0] -= 1
            if left[0] == 0: raise ValueError('eq')
    elif mode == 1:
        def action():
            left[0] -= 1
            if left[0] == 0: d.clear(); s.clear()
    out = []
    for i, k in enumerate(keys + more):
        out.append(run(d.__setitem__, k, i))
        out.append(run(s.add, k))
    for k in more[:20]:
        c = R.randrange(6)
        out.append(run([d.get, s.__contains__, d.pop, s.discard, d.__contains__, s.remove][c], k))
    f = [run(x.__eq__, y) + run(x.__lt__, y) + run(x.__ne__, y) for x, y in zip(keys, more)] if mode > 1 else []
    if chance: log.clear()
    print(n, mode, len(log), len(d), len(s), list(d.items())[:6], out[-20:], f[:10])
    print(hash(tuple(log)) if all(type(x) is tuple and None not in x for x in log) else len(log))
    log.clear()

deep = 1
for _ in range(400): deep = (deep, 2)
deep2 = 1
for _ in range(400): deep2 = (deep2, 2)
print({deep: 1}[deep2], deep == deep2, deep2 in {deep})
wide, wide2 = tuple(range(1900)), tuple(map(int, map(str, range(1900))))
print({wide: 1}[wide2], wide2 in {wide}, (wide, 1) == (wide2, 1), {(wide, 1): 2}[wide2, 1])
class H:
    h = 1
    def __hash__(self): return self.h
o = H(); d = {o: 1, 3: 4}; o.h = 9
print(o in d, d.get(o), o in {3: 4, o: 1})
print("end")
`)
}
