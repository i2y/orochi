package vm

// Tests of hamt.go through _testinternalcapi.hamt(), the hamt type that
// CPython's tests use: Python programs run with orochi (by
// runContextProgram of context_test.go, whose _testinternalcapi has hamt)
// and with CPython 3.14, whose outputs must be the same. The keys hash to
// fixed values (ints and objects with a fixed __hash__), so the shapes of
// the trees, and with them the orders of iteration, are CPython's.

import "testing"

// hamtPrelude imports hamt and defines the keys of Lib/test/test_context.py
// (HashKey, KeyStr and HaskKeyCrasher) and show(label, f), which prints
// repr(f()), or the type and message of the exception f raises.
const hamtPrelude = `from _testinternalcapi import hamt

class HashKey:
    _crasher = None

    def __init__(self, hash, name, *, error_on_eq_to=None):
        assert hash != -1
        self.name = name
        self.hash = hash
        self.error_on_eq_to = error_on_eq_to

    def __repr__(self):
        return f'<Key name:{self.name} hash:{self.hash}>'

    def __hash__(self):
        if self._crasher is not None and self._crasher.error_on_hash:
            raise HashingError

        return self.hash

    def __eq__(self, other):
        if not isinstance(other, HashKey):
            return NotImplemented

        if self._crasher is not None and self._crasher.error_on_eq:
            raise EqError

        if self.error_on_eq_to is not None and self.error_on_eq_to is other:
            raise ValueError(f'cannot compare {self!r} to {other!r}')
        if other.error_on_eq_to is not None and other.error_on_eq_to is self:
            raise ValueError(f'cannot compare {other!r} to {self!r}')

        return (self.name, self.hash) == (other.name, other.hash)


class KeyStr(str):
    def __hash__(self):
        if HashKey._crasher is not None and HashKey._crasher.error_on_hash:
            raise HashingError
        return super().__hash__()

    def __eq__(self, other):
        if HashKey._crasher is not None and HashKey._crasher.error_on_eq:
            raise EqError
        return super().__eq__(other)


class HaskKeyCrasher:
    def __init__(self, *, error_on_hash=False, error_on_eq=False):
        self.error_on_hash = error_on_hash
        self.error_on_eq = error_on_eq

    def __enter__(self):
        if HashKey._crasher is not None:
            raise RuntimeError('cannot nest crashers')
        HashKey._crasher = self

    def __exit__(self, *exc):
        HashKey._crasher = None


class HashingError(Exception):
    pass


class EqError(Exception):
    pass


def show(label, f):
    try:
        r = repr(f())
    except BaseException as e:
        print(label, '->', type(e).__name__ + ':', str(e))
    else:
        print(label, '->', r)

def crash(label, f, **kw):
    with HaskKeyCrasher(**kw):
        show(label, f)

class Rand:
    # A linear congruential generator, the same with orochi and CPython.
    def __init__(self, seed):
        self.x = seed
    def next(self, n):
        self.x = (self.x * 6364136223846793005 + 1442695040888963407) % (1 << 64)
        return (self.x >> 33) % n
    def shuffle(self, lst):
        for i in range(len(lst) - 1, 0, -1):
            j = self.next(i + 1)
            lst[i], lst[j] = lst[j], lst[i]
`

// TestHamtBasics compares the basic operations of hamts and their errors:
// the tests of HamtTest in Lib/test/test_context.py, with what they check
// printed, and the orders of iteration.
func TestHamtBasics(t *testing.T) {
	checkContextProgramInProcess(t, hamtPrelude+`
h = hamt()
print(type(h), type(h).__name__, type(h).__module__, len(h), h == hamt(), h is hamt(), type(h)() is h, type(h)(1, a=2) is h)
h2 = h.set('a', 'b')
print(h2 is not h, len(h), len(h2), h.get('a'), h.get('a', 42), h2.get('a'))
h3 = h2.set('b', 10)
print(h3 is not h2, len(h), len(h2), len(h3), h3.get('a'), h3.get('b'), h.get('b'), h2.get('b'), h.get('a'), h2.get('a'))

o = object()
h1 = h.set('1', o)
print(h1.set('1', o) is h1)
h1 = h.set('key', [])
h2 = h1.set('key', [])
print(h1 is not h2, len(h1), len(h2), h1.get('key') is not h2.get('key'))

k1 = HashKey(10, 'aaa')
k2 = HashKey(10, 'bbb')
k3 = HashKey(10, 'ccc')
h = hamt()
h2 = h.set(k1, 'a')
h3 = h2.set(k2, 'b')
print(h.get(k1), h.get(k2), h2.get(k1), h2.get(k2), h3.get(k1), h3.get(k2))
h4 = h3.set(k2, 'cc')
h5 = h4.set(k3, 'aa')
print(h3.get(k1), h3.get(k2), h4.get(k1), h4.get(k2), h4.get(k3), h5.get(k1), h5.get(k2), h5.get(k3))
print(len(h), len(h2), len(h3), len(h4), len(h5), list(h5), list(h5.values()), list(h5.items()))
print(h5.set(k3, 'aa') is h5, h5.set(k3, 'bb') is h5, h5.delete(HashKey(10, 'zzz')) is h5)

C = HashKey(0b10000000_00000000_00000000_00000000, 'C')
D = HashKey(0b10000000_00000000_00000000_00000000, 'D')
E = HashKey(0b00000000_00000000_00000000_00000000, 'E')
h = hamt()
h = h.set(C, 'C')
h = h.set(D, 'D')
h = h.set(E, 'E')
print(list(h.keys()), list(h.values()), list(h.items()), len(h))
for k in (C, D, E):
    h = h.delete(k)
    print(len(h), list(h))
print(h is hamt())

A = HashKey(100, 'A')
B = HashKey(101, 'B')
C = HashKey(102, 'C')
D = HashKey(103, 'D')
E = HashKey(104, 'E')
Z = HashKey(-100, 'Z')
Er = HashKey(103, 'Er', error_on_eq_to=D)
h = hamt()
for k, v in ((A, 'a'), (B, 'b'), (C, 'c'), (D, 'd'), (E, 'e')):
    h = h.set(k, v)
print(len(h), list(h))
h = h.delete(C)
print(len(h), list(h))
show('h.delete(Er)', lambda: h.delete(Er))
h = h.delete(D)
print(len(h), h.delete(Z) is h)
h = h.delete(A)
print(len(h), h.get(A, 42), h.get(B), h.get(E), list(h.items()))

A = HashKey(100, 'A')
B = HashKey(201001, 'B')
C = HashKey(101001, 'C')
D = HashKey(103, 'D')
E = HashKey(104, 'E')
Z = HashKey(-100, 'Z')
Er = HashKey(201001, 'Er', error_on_eq_to=B)
h = hamt()
for k, v in ((A, 'a'), (B, 'b'), (C, 'c'), (D, 'd'), (E, 'e')):
    h = h.set(k, v)
print(len(h), list(h))
show('h.delete(Er)', lambda: h.delete(Er))
h = h.delete(Z)
print(len(h))
for k in (C, B, A):
    h = h.delete(k)
    print(len(h), list(h))
print(h.get(D), h.get(E))
for k in (A, B, D, E):
    h = h.delete(k)
print(len(h), h is hamt())

A = HashKey(100, 'A')
B = HashKey(101, 'B')
C = HashKey(100100, 'C')
D = HashKey(100100, 'D')
E = HashKey(104, 'E')
h = hamt()
for k, v in ((A, 'a'), (B, 'b'), (C, 'c'), (D, 'd'), (E, 'e')):
    h = h.set(k, v)
print(len(h), list(h))
h = h.delete(A)
print(len(h), list(h))
h = h.delete(E)
print(len(h), list(h), h.get(C), h.get(B))

A = HashKey(100, 'A')
B = HashKey(101, 'B')
C = HashKey(100100, 'C')
D = HashKey(100100, 'D')
E = HashKey(100100, 'E')
h = hamt()
for k, v in ((A, 'a'), (B, 'b'), (C, 'c'), (D, 'd'), (E, 'e')):
    h = h.set(k, v)
print(len(h), list(h))
for k in (D, E, C, A, B):
    h = h.delete(k)
    print(len(h), list(h))

h = hamt()
keys = []
for i in range(17):
    key = HashKey(i, str(i))
    keys.append(key)
    h = h.set(key, f'val-{i}')
collision_key16 = HashKey(16, '18')
h = h.set(collision_key16, 'collision')
print(len(h), list(h.values()))
print(h.set(keys[3], 'val-3') is h, h.set(keys[3], 'val-3') == h)
h = h.delete(keys[2])
print(len(h))
h = h.delete(collision_key16)
print(len(h))
h = h.delete(keys[16])
print(len(h), list(h.values()))
h = h.delete(keys[1])
print(len(h))
h = h.delete(keys[1])
print(len(h), list(h.values()))
for key in keys:
    h = h.delete(key)
print(len(h))

A = HashKey(100, 'A')
B = HashKey(201001, 'B')
C = HashKey(101001, 'C')
D = HashKey(103, 'D')
E = HashKey(104, 'E')
F = HashKey(110, 'F')
h = hamt()
for k, v in ((A, 'a'), (B, 'b'), (C, 'c'), (D, 'd'), (E, 'e'), (F, 'f')):
    h = h.set(k, v)
print(list(h.items()))
A = HashKey(100, 'A')
B = HashKey(101, 'B')
C = HashKey(100100, 'C')
D = HashKey(100100, 'D')
E = HashKey(100100, 'E')
F = HashKey(110, 'F')
h = hamt()
for k, v in ((A, 'a'), (B, 'b'), (C, 'c'), (D, 'd'), (E, 'e'), (F, 'f')):
    h = h.set(k, v)
print(list(h.items()), list(h.keys()), list(h))
h = hamt()
print(len(h.items()), list(h.items()), list(h.keys()), list(h.values()), list(h))
`)
}

// TestHamtEqInGetitem compares the comparison, the in operator and the
// subscription of hamts, with the errors of keys' __hash__ and __eq__.
func TestHamtEqInGetitem(t *testing.T) {
	checkContextProgramInProcess(t, hamtPrelude+`
A = HashKey(100, 'A')
B = HashKey(101, 'B')
C = HashKey(100100, 'C')
D = HashKey(100100, 'D')
E = HashKey(120, 'E')
h1 = hamt()
for k, v in ((A, 'a'), (B, 'b'), (C, 'c'), (D, 'd')):
    h1 = h1.set(k, v)
h2 = hamt()
h2 = h2.set(A, 'a')
print(h1 == h2, h1 != h2)
h2 = h2.set(B, 'b')
print(h1 == h2, h1 != h2)
h2 = h2.set(C, 'c')
print(h1 == h2, h1 != h2)
h2 = h2.set(D, 'd2')
print(h1 == h2, h1 != h2)
h2 = h2.set(D, 'd')
print(h1 == h2, h1 != h2)
h2 = h2.set(E, 'e')
print(h1 == h2, h1 != h2)
h2 = h2.delete(D)
print(h1 == h2, h1 != h2)
h2 = h2.set(E, 'd')
print(h1 == h2, h1 != h2)
print(h1 == h1, h1 != h1, h1 == 1, h1 != 1, hamt() == hamt())
show('h1 < h2', lambda: h1 < h2)
show('hash(h1)', lambda: hash(h1))

A = HashKey(100, 'A')
Er = HashKey(100, 'Er', error_on_eq_to=A)
h1 = hamt().set(A, 'a')
h2 = hamt().set(Er, 'a')
show('h1 == h2', lambda: h1 == h2)
show('h1 != h2', lambda: h1 != h2)
class BadEq:
    def __eq__(self, other):
        raise ValueError('values cannot compare')
h3 = hamt().set(A, BadEq())
h4 = hamt().set(A, BadEq())
show('h3 == h4', lambda: h3 == h4)
print(hamt().set(A, 1) == hamt().set(A, 1.0), hamt().set(A, 1) == hamt().set(A, 2))

A = HashKey(100, 'A')
AA = HashKey(100, 'A')
B = HashKey(101, 'B')
h = hamt()
h = h.set(A, 1)
print(A in h, B in h, AA in h, h[A], h[AA], h.get(AA))
crash('AA in h (eq)', lambda: AA in h, error_on_eq=True)
crash('AA in h (hash)', lambda: AA in h, error_on_hash=True)
show('h[B]', lambda: h[B])
crash('h[AA] (eq)', lambda: h[AA], error_on_eq=True)
crash('h[AA] (hash)', lambda: h[AA], error_on_hash=True)
crash('h.get(AA) (eq)', lambda: h.get(AA), error_on_eq=True)
crash('h.set(AA, 1) (hash)', lambda: h.set(AA, 1), error_on_hash=True)
crash('h.set(AA, 2) (eq)', lambda: h.set(AA, 2), error_on_eq=True)
crash('h.delete(AA) (hash)', lambda: h.delete(AA), error_on_hash=True)
crash('h.delete(AA) (eq)', lambda: h.delete(AA), error_on_eq=True)
crash('h == h.set(B, 1) (eq)', lambda: h == h.set(B, 1), error_on_eq=True)
print(h.set(B, 1) == h.set(B, 1))
crash('hamt() == hamt() (hash)', lambda: hamt() == hamt(), error_on_hash=True)
crash('h.get(B) on a collision (eq)', lambda: h.set(HashKey(100, 'X'), 2).get(B), error_on_eq=True)
crash('h.get(AA) on a collision (eq)', lambda: h.set(HashKey(100, 'X'), 2).get(AA), error_on_eq=True)

show('h[[]]', lambda: h[[]])
show('h.set([], 1)', lambda: h.set([], 1))
show('h.delete([])', lambda: h.delete([]))
show('[] in h', lambda: [] in h)
show('h.get([])', lambda: h.get([]))
show('h.set(1)', lambda: h.set(1))
show('h.set(1, 2, 3)', lambda: h.set(1, 2, 3))
show('h.set(a=1)', lambda: h.set(a=1))
show('h.get()', lambda: h.get())
show('h.get(1, 2, 3)', lambda: h.get(1, 2, 3))
show('h.delete()', lambda: h.delete())
show('h.items(1)', lambda: h.items(1))
show('h.keys(1)', lambda: h.keys(1))
show('h.values(1)', lambda: h.values(1))
show('h[1]', lambda: h[1])
show('h.x', lambda: h.x)
show('h.x = 1', lambda: setattr(h, 'x', 1))
show('h[1] = 2', lambda: h.__setitem__(1, 2))
print(sorted(k for k in type(h).__dict__))
for name in ('set', 'get', 'delete', 'items', 'keys', 'values'):
    m = type(h).__dict__[name]
    print(name, repr(m.__doc__), repr(m.__text_signature__))
it = h.items()
print(type(it).__name__, type(h.keys()).__name__, type(h.values()).__name__, type(iter(h)).__name__)
print(type(it).__basicsize__, type(h).__basicsize__, type(h).__weakrefoffset__, type(h).__flags__ & ((1 << 10) | (1 << 14)))
show('type(it)()', lambda: type(it)())
import _weakref, gc
r = _weakref.ref(h)
print(r() is h, _weakref.getweakrefcount(h))
show('weakref of an iterator', lambda: _weakref.ref(it))
# orochi: gc.is_tracked goes by the type (gcmodule.go), so it is true for
# the iterators, which CPython never tracks (hamt_baseiter_new).
print(gc.is_tracked(h))
`)
}

// TestHamtShapes compares hamts whose keys make bitmap, array and
// collision nodes at every level, and the 64-bit hashes that the hamt
// reduces to the same 32 bits: their lengths, their orders of iteration
// and the deletions that make nodes of one kind into another.
func TestHamtShapes(t *testing.T) {
	checkContextProgramInProcess(t, hamtPrelude+`
class K:
    __slots__ = ('h', 'n')
    def __init__(self, h, n):
        self.h = h
        self.n = n
    def __hash__(self):
        return self.h
    def __eq__(self, other):
        return isinstance(other, K) and self.n == other.n
    def __repr__(self):
        return 'K(%d)' % self.n

def build(hashes):
    h = hamt()
    keys = [K(x, i) for i, x in enumerate(hashes)]
    for k in keys:
        h = h.set(k, k.n)
    return h, keys

def check(label, hashes):
    h, keys = build(hashes)
    print(label, len(h), [k.n for k in h])
    rand = Rand(len(hashes))
    order = list(keys)
    rand.shuffle(order)
    for i, k in enumerate(order):
        h2 = h.delete(k)
        if len(h2) != len(h) - 1 or k in h2 or h2.get(k, 'gone') != 'gone':
            print('bad delete', label, k)
        h = h2
        if i % 7 == 0:
            print(' ', len(h), [k.n for k in h])
    print(' ', h is hamt())

# 64-bit hashes that reduce to the same 32 bits, -1 (as -2) included
check('fold', [0, 1 << 32, (1 << 32) | 1, 1, 0xFFFFFFFF, -2, (1 << 63) - 1, -(1 << 63), 0x1234567800000000, 0x12345678])
# every level of the tree, down to collision nodes at the bottom
check('deep', [0, 1 << 30, 1 << 31, (1 << 31) | 1, 1 << 25, 1 << 20, 1 << 15, 1 << 10, 1 << 5, 1, 0, 1 << 31, 1 << 30])
# array nodes at the root and below
check('array', list(range(40)) + [i << 5 for i in range(40)] + [(i << 10) | 3 for i in range(20)])
# many collisions in one node
check('collision', [12345] * 20 + [12345 + (1 << 5)] * 3)
# bitmap nodes that become array nodes and back
check('grow', [i * 32 + 7 for i in range(18)] + [i for i in range(16)])

# setting a key that is there with the same value
for n in (5, 16, 17, 40):
    h, keys = build(list(range(n)))
    print(n, h.set(keys[3], 3) is h, h.set(keys[3], 3) == h, h.set(keys[3], 4) is h, len(h.set(keys[3], 4)))
    print(n, h.set(keys[3], h.get(keys[3])) is h, h.delete(K(1000, 1000)) is h)

# the old versions stay as they were
h0, keys = build(list(range(0, 3000, 7)))
versions = [h0]
h = h0
for k in keys[::5]:
    h = h.delete(k)
    versions.append(h)
print([len(v) for v in versions][:10], len(versions))
print(len(h0), [k.n for k in h0][:20], sum(k.n for k in h0))
print(len(versions[-1]), [k.n for k in versions[-1]][:20])
print(all(versions[i] != versions[i + 1] for i in range(len(versions) - 1)))

# a context keeps its variables in a hamt: the context and a hamt with the
# same variables set in the same order iterate in the same order (that of
# the variables' hashes, which are their addresses'), as variables are set
# and deleted through reset
import _contextvars
vs = [_contextvars.ContextVar('v%d' % i) for i in range(300)]
ctx = _contextvars.Context()
toks = []
def fill():
    for i, v in enumerate(vs):
        toks.append(v.set(i))
ctx.run(fill)
h = hamt()
for i, v in enumerate(vs):
    h = h.set(v, i)
print(list(ctx) == list(h), list(ctx.values()) == list(h.values()), len(ctx), len(h))
rand = Rand(3)
order = list(range(300))
rand.shuffle(order)
def drop():
    global h
    same = True
    for i in order[:200]:
        vs[i].reset(toks[i])
        h = h.delete(vs[i])
        same = same and list(ctx.items()) == list(h.items())
    return same
print(ctx.run(drop), len(ctx), len(h), sorted(ctx.values()) == sorted(h.values()))
`)
}

// TestHamtStress compares test_hamt_stress of Lib/test/test_context.py
// (with a generator of its own in place of random, and the checks
// printed), and a stress test with keys whose hashes collide.
func TestHamtStress(t *testing.T) {
	if testing.Short() {
		t.Skip("stress test")
	}
	checkContextProgramInProcess(t, hamtPrelude+`
COLLECTION_SIZE = 7000
TEST_ITERS_EVERY = 647
CRASH_HASH_EVERY = 97
CRASH_EQ_EVERY = 11
rand = Rand(1)
bad = []

h = hamt()
d = dict()
for i in range(COLLECTION_SIZE):
    key = KeyStr(i)
    if not (i % CRASH_HASH_EVERY):
        with HaskKeyCrasher(error_on_hash=True):
            try:
                h.set(key, i)
            except HashingError:
                pass
            else:
                bad.append(('set hash', i))
    h = h.set(key, i)
    if not (i % CRASH_EQ_EVERY):
        with HaskKeyCrasher(error_on_eq=True):
            try:
                h.get(KeyStr(i))  # really trigger __eq__
            except EqError:
                pass
            else:
                bad.append(('get eq', i))
    d[key] = i
    if len(d) != len(h):
        bad.append(('len', i))
    if not (i % TEST_ITERS_EVERY):
        if set(h.items()) != set(d.items()) or len(h.items()) != len(d.items()):
            bad.append(('items', i))
        print(i, len(h), list(h.values())[:12])
print(len(h), bad)
print([h.get(KeyStr(key), 'not found') == key for key in range(COLLECTION_SIZE)].count(True))
print(list(h.values())[:40])
print(sum(i * v for i, v in enumerate(h.values())))

keys_to_delete = list(range(COLLECTION_SIZE))
rand.shuffle(keys_to_delete)
print(keys_to_delete[:10])
for iter_i, i in enumerate(keys_to_delete):
    key = KeyStr(i)
    if not (iter_i % CRASH_HASH_EVERY):
        with HaskKeyCrasher(error_on_hash=True):
            try:
                h.delete(key)
            except HashingError:
                pass
            else:
                bad.append(('delete hash', i))
    if not (iter_i % CRASH_EQ_EVERY):
        with HaskKeyCrasher(error_on_eq=True):
            try:
                h.delete(KeyStr(i))
            except EqError:
                pass
            else:
                bad.append(('delete eq', i))
    h = h.delete(key)
    if h.get(key, 'not found') != 'not found':
        bad.append(('deleted', i))
    del d[key]
    if len(d) != len(h):
        bad.append(('len', i))
    if iter_i == COLLECTION_SIZE // 2:
        hm = h
        dm = d.copy()
    if not (iter_i % TEST_ITERS_EVERY):
        if set(h.keys()) != set(d.keys()) or len(h.keys()) != len(d.keys()):
            bad.append(('keys', i))
        print(iter_i, len(h), list(h.values())[:12])
print(len(d), len(h), bad, h is hamt())

print(all(hm.get(str(key)) == dm[key] for key in dm), len(dm), len(hm))
for i, key in enumerate(keys_to_delete):
    hm = hm.delete(str(key))
    if hm.get(str(key), 'not found') != 'not found':
        bad.append(('hm deleted', key))
    dm.pop(str(key), None)
    if len(dm) != len(hm):
        bad.append(('hm len', key))
    if not (i % TEST_ITERS_EVERY):
        if set(hm.values()) != set(dm.values()) or len(hm.values()) != len(dm.values()):
            bad.append(('values', i))
print(len(dm), len(hm), bad, list(hm.items()))

# keys whose hashes collide: every fifth key has the hash of an earlier one
class K:
    __slots__ = ('h', 'n')
    def __init__(self, h, n):
        self.h = h
        self.n = n
    def __hash__(self):
        return self.h
    def __eq__(self, other):
        return isinstance(other, K) and self.n == other.n
N = 4000
hashes = []
for n in range(N):
    if n % 5 == 4:
        hashes.append(hashes[rand.next(len(hashes))])
    elif n % 11 == 3:
        hashes.append(rand.next(1 << 62) - (1 << 61))
    else:
        hashes.append(rand.next(1 << 32))
keys = [K(x, n) for n, x in enumerate(hashes)]
h = hamt()
d = {}
for k in keys:
    h = h.set(k, k.n)
    d[k] = k.n
    if len(h) != len(d):
        bad.append(('collide len', k.n))
order = [k.n for k in h]
print(len(h), order[:40], sum(i * n for i, n in enumerate(order)))
print(all(h[k] == k.n for k in keys), all(K(x, -1) not in h for x in hashes[:200]))
for k in keys[::3]:
    h = h.set(k, -k.n)
print(len(h), sum(h.values()), list(h.values())[:20])
deletes = list(keys)
rand.shuffle(deletes)
for i, k in enumerate(deletes):
    h = h.delete(k)
    if k in h or len(h) != N - i - 1:
        bad.append(('collide delete', k.n))
    if i % 500 == 0:
        print(i, len(h), [k.n for k in h][:15])
print(len(h), h is hamt(), bad)
`)
}
