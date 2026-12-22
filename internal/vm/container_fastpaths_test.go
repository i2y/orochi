package vm

import "testing"

// Differential tests (against CPython) of the fast paths of sorted(),
// comprehensions and the exact-container instructions: the sort state that
// each thread keeps, the call-free probes of evalFast for dict and set
// lookups, the str index and LIST_APPEND with room.

// TestSortSameAsCPython sorts every kind of key the pre-sort check
// distinguishes, with and without a key function and reverse.
func TestSortSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import math
cases = {
 'ints': [5, 3, 9, 1, 7, 3, 3, -4, 0, 2**29, 2**30, -2**30, 2**31, 2**31 - 1],
 'bigints': [2**70, -2**70, 5, 2**62, -2**63, 2**63, 3, 2**64],
 'floats': [3.5, -1.0, 2.25, 0.0, -0.0, 1e300, float('inf'), -float('inf')],
 'nan': [1.0, float('nan'), 0.5, float('nan'), 2.0],
 'mixed': [3, 1.5, 2, True, 0, False],
 'strs': ['b', 'a', 'abc', '', 'ab', '\xe9', 'z', 'B'],
 'widestr': ['b', '中', 'a', '\U0001f600', '\xe9'],
 'tuples': [(2, 'a'), (1, 'b'), (2, 'A'), (1, 'a'), (3,)],
 'tuples_mixed_first': [(1, 2), (1.5, 0), (0, 5)],
 'tuple_empty': [(), (1,), ()],
 'tuple_of_tuples': [((2,), 1), ((1,), 2), ((1,), 1)],
 'tuple_str_first': [('b', 1), ('a', 2), ('b', 0)],
 'tuple_then_other': [(1, 2), 3, (0, 1)],
 'bytes': [b'b', b'a', b'ab', b''],
 'lists': [[2], [1, 2], [1], []],
 'bools': [True, False, True],
 'complex': [1j, 2j],
 'none': [None, None],
 'one': [7],
 'empty': [],
}
for name, vs in cases.items():
    for kw in ({}, {'reverse': True}, {'key': lambda x: x}, {'key': lambda x: x, 'reverse': True}):
        try:
            print(name, sorted(vs, **kw))
        except Exception as e:
            print(name, type(e).__name__, e)
    c = list(vs)
    try:
        r = c.sort()
        print(name, 'inplace', r, c)
    except Exception as e:
        print(name, 'inplace', type(e).__name__, e, c)
for src in ([3, 1, 2], (3, 1, 2), {3: 1, 1: 2, 2: 3}, {3, 1, 2}, 'hello', range(5, 0, -1), iter([2, 1]),
            (x for x in [3, 1, 2]), b'cab', map(str, [10, 9, 100])):
    print(sorted(src), sorted(src, reverse=True))
`)
}

// TestSortOverridesSameAsCPython has subclasses and classes with their own
// __lt__ (which the pre-sort check must not bypass), comparisons that
// return non-bools, NotImplemented or raise.
func TestSortOverridesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
class I(int):
    def __lt__(self, o): return int(self) > int(o)
print(sorted([I(3), I(1), I(2), I(10)]))
class I2(int): pass
print(sorted([I2(3), I2(1), I2(2)]), sorted([3, I2(1), 2]))
class S(str):
    def __lt__(self, o): return len(self) < len(o)
print(sorted([S('ccc'), S('a'), S('bb')]))
class F(float):
    def __lt__(self, o): return float(self) > float(o)
print(sorted([F(1.5), F(3.5), F(2.5)]))
class T(tuple):
    def __lt__(self, o): return False
print(sorted([T((2,)), T((1,))]))
class T2(tuple):
    def __lt__(self, o): return tuple(self) > tuple(o)
print(sorted([T2((2,)), T2((1,)), T2((3,))]))
class W:
    def __init__(self, v): self.v = v
    def __lt__(self, o): return [self.v < o.v]
    def __repr__(self): return 'W%d' % self.v
print(sorted([W(3), W(1), W(2)]))
class N:
    def __lt__(self, o): return NotImplemented
    def __repr__(self): return 'N'
try: sorted([N(), N()])
except TypeError as e: print(e)
class G:
    def __init__(self, v): self.v = v
    def __gt__(self, o): return self.v > o.v
    def __repr__(self): return 'G%d' % self.v
try: print(sorted([G(3), G(1), G(2)]))
except TypeError as e: print(e)
class R:
    def __init__(s, v): s.v = v
    def __lt__(s, o):
        if s.v == 2 or o.v == 2: raise RuntimeError('boom')
        return s.v < o.v
    def __repr__(s): return 'R%d' % s.v
try: sorted([R(3), R(2), R(1)])
except RuntimeError as e: print('raised', e)
L = [R(3), R(2), R(1)]
try: L.sort()
except RuntimeError: print(L)
L = [R(3), R(1), R(5), R(4)]
L.sort(); print(L)
class Cmp:
    def __init__(self, v): self.v = v
    def __lt__(self, o): return self.v < o.v
    def __repr__(self): return 'C%d' % self.v
print(sorted([Cmp(3), Cmp(1), Cmp(2)]), sorted([Cmp(3), Cmp(1), Cmp(2)], reverse=True))
print(sorted([(Cmp(3), 1), (Cmp(1), 2), (Cmp(1), 0)]))
class Bad:
    def __lt__(self, o): return 1 / 0
try: sorted([Bad(), Bad()])
except ZeroDivisionError as e: print(e)
# a bool-ish result that raises in __bool__
class Odd:
    def __bool__(self): raise ValueError('bool')
class W2:
    def __lt__(self, o): return Odd()
try: sorted([W2(), W2()])
except ValueError as e: print(e)
# sort is stable, and keys of equal rank keep their order
pairs = [(i % 3, i) for i in range(20)]
print(sorted(pairs, key=lambda p: p[0]))
print(sorted(pairs, key=lambda p: p[0], reverse=True))
`)
}

// TestSortMutationSameAsCPython changes the list while it is sorted, runs
// key functions that raise, sort or look at the list, and sorts in nested
// and concurrent sorts.
func TestSortMutationSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
class M:
    def __init__(self, v, lst): self.v = v; self.lst = lst
    def __lt__(self, o):
        self.lst.append(0)
        return self.v < o.v
L = []
L.extend([M(3, L), M(1, L), M(2, L)])
try: L.sort()
except ValueError as e: print(e, len(L))

class P:
    def __init__(self, v, lst): self.v = v; self.lst = lst
    def __lt__(self, o):
        print('during', len(self.lst), self.lst)
        try: self.lst[0]
        except IndexError as e: print('IndexError', e)
        self.lst.sort() if False else None
        return self.v < o.v
L = []
L.extend([P(2, L), P(1, L)])
L.sort(); print(len(L))

class Q:
    def __init__(self, v, lst): self.v = v; self.lst = lst
    def __lt__(self, o):
        self.lst.clear()
        return self.v < o.v
L = []
L.extend([Q(3, L), Q(1, L), Q(2, L)])
try: L.sort()
except ValueError as e: print(e, len(L))

class Re:
    # sorts the very list it is sorted in
    def __init__(self, v, lst): self.v = v; self.lst = lst
    def __lt__(self, o):
        self.lst.sort()
        return self.v < o.v
L = []
L.extend([Re(3, L), Re(1, L)])
L.sort(); print([x.v for x in L])

def key(x):
    inner = sorted([3, 1, 2] * 50)
    inner2 = sorted([str(i) for i in range(70)], key=len)
    return -x
print(sorted(range(10), key=key))
print(sorted(['bb', 'a', 'ccc'], key=len, reverse=True))
def badkey(x):
    if x == 5: raise KeyError(x)
    return x
L = list(range(10))[::-1]
try: L.sort(key=badkey)
except KeyError as e: print('key', e, L)
L = list(range(200))[::-1]
try: L.sort(key=lambda x: badkey(x))
except KeyError as e: print('key', e, L[:5], len(L))
# a key function that mutates the list
L = [3, 1, 2]
def mkey(x):
    L.append(9)
    return x
try: L.sort(key=mkey)
except ValueError as e: print(e, L)
# nested sorts from the compare function, with keys
class Nest:
    def __init__(self, v): self.v = v
    def __lt__(self, o):
        sorted([Nest2(i) for i in range(70)], key=lambda x: x.v)
        return self.v < o.v
class Nest2:
    def __init__(self, v): self.v = v
    def __lt__(self, o): return self.v < o.v
print([x.v for x in sorted([Nest(i % 4) for i in range(8)])])
# deep nesting
def deep(n):
    if n == 0: return sorted([3, 2, 1] * 30)[0]
    return sorted([7], key=lambda x: deep(n - 1) + x)[0]
print(deep(30))
def deep2(n):
    if n == 0: return 0
    return sorted([3, 2, 1], key=lambda x: deep2(n - 1) + x)[0]
print(deep2(7))
# threads
import threading, random
res = []
def work(seed):
    r = random.Random(seed)
    l = [r.random() for _ in range(3000)]
    res.append(sorted(l) == sorted(l, key=lambda x: x) and sorted(l, reverse=True) == sorted(l)[::-1])
ts = [threading.Thread(target=work, args=(i,)) for i in range(4)]
[t.start() for t in ts]; [t.join() for t in ts]
print(res)
# errors of the call
for f in (lambda: sorted(1), lambda: sorted([1], 2), lambda: sorted([1], key=1), lambda: sorted([], foo=1),
          lambda: sorted(key=len), lambda: sorted(), lambda: [].sort(1), lambda: [].sort(key=1, foo=2),
          lambda: sorted([2, 1], key=None), lambda: sorted([2, 1], reverse=None), lambda: sorted([2, 1], reverse=2)):
    try: print(f())
    except Exception as e: print(type(e).__name__, e)
`)
}

// TestSortKeepsNothingAliveSameAsCPython sorts lists that the garbage
// collector must free afterwards: the sort state a thread keeps holds none
// of their items.
func TestSortKeepsNothingAliveSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import weakref, gc
class O:
    def __init__(self, v): self.v = v
    def __lt__(self, o): return self.v < o.v
for n in (1, 2, 3, 10, 64, 65, 70, 127, 128, 130, 300, 1000):
    for mode in range(4):
        objs = [O(i * 7 % n) for i in range(n)]
        refs = [weakref.ref(o) for o in objs]
        if mode == 0: s = sorted(objs)
        elif mode == 1: s = sorted(objs, key=lambda o: o.v)
        elif mode == 2: s = sorted(objs, reverse=True)
        else:
            s = sorted(objs, key=lambda o: (o.v, 1))
        t = sorted(range(n))
        del objs, s, t
        gc.collect()
        print(n, mode, sum(r() is not None for r in refs))
# keys made by the key function are freed as well
class K:
    def __init__(self, v): self.v = v
    def __lt__(self, o): return self.v < o.v
made = []
def mk(x):
    k = K(x); made.append(weakref.ref(k)); return k
for n in (5, 100, 300):
    del made[:]
    sorted(range(n), key=mk)
    gc.collect()
    print(n, sum(r() is not None for r in made))
`)
}

// TestDictProbesSameAsCPython looks up, stores to and tests membership in
// dicts through the instructions evalFast completes itself.
func TestDictProbesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def probe(d, keys):
    out = []
    for k in keys:
        try: v = d[k]
        except KeyError: v = 'KeyError'
        except Exception as e: v = type(e).__name__
        out.append((v, k in d, k not in d))
    return out

ints = {i: str(i) for i in range(40)}
print(probe(ints, [0, 5, 39, 40, -1, 2**61 - 1, 2**61, 2**62, 2**63, -2**63, 2**64, True, False, 1.0, 5.0, 7.5]))
big = {i * 3: i for i in range(5000)}
print(probe(big, [0, 3, 14997, 14998, 15000, 6, 7]))
huge = {i: i for i in range(70000)}
print(probe(huge, [0, 69999, 70000, 35000]))
# hash collisions between ints: hash(0) == hash(2**61 - 1), hash(-1) == hash(-2)
coll = {0: 'zero', 2**61 - 1: 'max', -1: 'm1', -2: 'm2', 2**61: 'p61', 1: 'one', 2**61 + 1: 'p61+1'}
print(probe(coll, [0, 2**61 - 1, -1, -2, 2**61, 1, 2**61 + 1, 2, -3, 2**122 - 2**61]))
# keys that are equal to ints but are not ints
mix = {1: 'a', 2.5: 'b', 'x': 'c', (1, 2): 'd', None: 'e', 3.0: 'f', True: 'g'}
print(mix)
print(probe(mix, [1, True, 1.0, 2, 2.5, 'x', 0, False, 3, 3.0, (1, 2), None]))
import decimal, fractions
other = {decimal.Decimal(5): 'dec', fractions.Fraction(7): 'frac', 9.0: 'float', True: 'bool'}
print(probe(other, [5, 7, 9, 1, 2, 5.0]))
class E:
    def __init__(s, v): s.v = v
    def __hash__(s): return hash(s.v)
    def __eq__(s, o): return o == s.v
    def __repr__(s): return 'E%r' % (s.v,)
d = {E(5): 'e5', 6: 'six', E('k'): 'ek', 'plain': 'p'}
print(probe(d, [5, 6, 7, 'k', 'plain', 'nope']))
class Boom:
    def __init__(s, v): s.v = v
    def __hash__(s): return hash(s.v)
    def __eq__(s, o): raise RuntimeError('eq')
d = {Boom(5): 1, 'a': 2}
for k in 5, 'a', 6, 'b':
    try:
        print(probe(d, [k]))
    except RuntimeError as e:
        print(k, 'raises', e)
# an __eq__ that changes the dict being probed
log = []
class Evil:
    def __init__(s, v, d): s.v = v; s.d = d
    def __hash__(s): return hash(s.v)
    def __eq__(s, o):
        log.append(o)
        s.d.clear()
        return o == s.v
d = {}
d[Evil(5, d)] = 'x'
d[1] = 'one'
print(probe(d, [5, 1]), log, d)
# str keys: equal text in other objects, other kinds, long keys
words = ['k%d' % i for i in range(30)] + ['caf\xe9', 'x' * 31, 'y' * 32, 'z' * 33, 'w' * 100, '中文', '\U0001f600', '']
sd = {w: len(w) for w in words}
fresh = [''.join(['k', str(i)]) for i in range(30)] + [''.join(['caf', '\xe9']), 'x' * 31, ''.join(['y'] * 32),
         ''.join(['z'] * 33), 'w' * 100, ''.join(['中', '文']), '\U0001f600', '', 'missing', 'k', 'k30', 'x' * 30]
print(probe(sd, fresh))
print(probe(sd, [1, 2.5, None, (1,), 'k1']))
# a table of str keys that is made general by another key
sd2 = dict(sd); sd2[1] = 'one'; sd2[None] = 'none'
print(probe(sd2, fresh + [1, None, 2, True]))
# str subclasses
class S(str):
    def __eq__(s, o): return str.__eq__(s, o)
    __hash__ = str.__hash__
sd3 = {S('abc'): 1, 'def': 2}
print(probe(sd3, ['abc', 'def', S('def'), S('abc'), 'xyz']))
class S2(str):
    def __eq__(s, o): return True
    __hash__ = str.__hash__
sd4 = {'abc': 1}
print(probe(sd4, [S2('abc'), S2('zzz')]))
# deleted entries
dd = {i: i for i in range(20)}
for i in range(0, 20, 2): del dd[i]
print(probe(dd, list(range(22))))
for i in range(0, 20, 2): dd[i] = 'again%d' % i
print(probe(dd, list(range(22))), list(dd)[:6])
ds = {'a%d' % i: i for i in range(20)}
for i in range(0, 20, 2): del ds['a%d' % i]
print(probe(ds, ['a%d' % i for i in range(22)]))
# stores: replace, insert, resize, order
d = {}
for i in range(100):
    d[i] = i
    d['s%d' % i] = i
    d[i] = -i
    d['s%d' % i] = -i
print(len(d), list(d.items())[:6], list(d.items())[-4:], sum(d.values()))
for i in range(0, 100, 3):
    d[i] = 'r'
    d['s%d' % i] = 'r'
print(sum(1 for v in d.values() if v == 'r'), len(d))
d = {'a': 1}
d['a'] = d['a'] + 1; d['b'] = 2; d['a'] = 5
print(d)
# store into dict subclasses and others
class D(dict):
    def __setitem__(s, k, v): print('set', k, v); dict.__setitem__(s, k, v)
    def __getitem__(s, k): print('get', k); return dict.__getitem__(s, k)
    def __contains__(s, k): print('has', k); return dict.__contains__(s, k)
x = D(a=1); x['a'] = 2; x[3] = 4; print(x['a'], 'a' in x, 3 in x, 4 in x, 3 not in x)
class M(dict):
    def __missing__(s, k): return 'missing%r' % (k,)
m = M({1: 'one'}); print(m[1], m[2], m['q'])
import collections
dd = collections.defaultdict(list); dd[1].append(2); dd['a'].append(3); print(dd[1], dd['a'], dd[5], 1 in dd, 7 in dd)
od = collections.OrderedDict(a=1); od['a'] = 2; od[1] = 3; print(od['a'], od[1], 'a' in od, 2 in od)
# unhashable keys
for k in ([], {}, [1], {1}):
    try: print({}[k])
    except Exception as e: print(type(e).__name__, e)
    try: print(k in {1: 2})
    except Exception as e: print(type(e).__name__, e)
    try:
        dx = {}; dx[k] = 1
    except Exception as e: print(type(e).__name__, e)
# globals() and class namespaces
g = globals(); g['zz_new'] = 1; g['zz_new'] = 2; print(zz_new, 'zz_new' in g, g['zz_new'])
def readz(): return zz_new
print(readz()); g['zz_new'] = 3; print(readz()); g['zz_new'] = 4; print(readz())
`)
}

// TestDictSubclassProbesSameAsCPython looks up, stores to and tests
// membership in dict subclasses through the instructions evalFast completes
// for those whose slot is dict's, at the same sites as classes whose slots
// change: defined, assigned to and deleted from the class.
func TestDictSubclassProbesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import collections
def get(d, k):
    try: return d[k]
    except KeyError: return 'KeyError'
def has(d, k):
    return k in d, k not in d
def put(d, k, v):
    d[k] = v
def run(d, keys):
    out = []
    for _ in range(3):
        out = [(get(d, k), has(d, k)) for k in keys]
    return out
keys = [0, 1, 5, -1, -2, 2**61 - 1, 'a', 'b', 'zz', 1.0, True, None]
src = {0: 'zero', 1: 'one', -1: 'm1', -2: 'm2', 'a': 'A', None: 'N'}
dd = collections.defaultdict(lambda: 'made', src)
print(run(dd, keys), sorted(dd, key=repr))
od = collections.OrderedDict(src)
print(run(od, keys))
for k in [1, 'a', 0]:
    put(od, k, 'new%r' % (k,))
put(od, 'tail', 1)
od.move_to_end(1)
print(list(od.items()), run(od, [1, 'a', 'tail']))
cnt = collections.Counter({1: 2, 'x': 3})
print(run(cnt, [1, 'x', 2, 'y']), cnt)
for _ in range(4):
    put(cnt, 1, get(cnt, 1) + 1)
    put(cnt, 'x', get(cnt, 'x') + 1)
print(cnt)
strs = {'k%d' % i: i for i in range(20)}
for cls in (dict, collections.defaultdict, collections.OrderedDict, collections.Counter):
    d = cls(strs) if cls is not collections.defaultdict else cls(int, strs)
    probe = [''.join(['k', str(i)]) for i in range(22)]
    r = run(d, probe)
    for k in probe[:10]:
        put(d, k, -1)
    print(cls.__name__, r, sum(d.values()))
class UD(dict):
    pass
u = UD(src)
print(run(u, keys))
for k in [0, 'a', 7]:
    put(u, k, 'u%r' % (k,))
print(sorted(u.items(), key=repr))
log = []
UD.__getitem__ = lambda s, k: log.append(('get', k)) or 'over'
UD.__contains__ = lambda s, k: log.append(('has', k)) or k == 'a'
UD.__setitem__ = lambda s, k, v: log.append(('set', k, v))
print(run(u, [0, 'a']), log[:6])
put(u, 0, 'ignored'); put(u, 'a', 'ignored')
print(dict.__getitem__(u, 0), dict.__getitem__(u, 'a'), log[-2:])
del UD.__getitem__, UD.__contains__, UD.__setitem__
log.clear()
put(u, 0, 'back')
print(run(u, [0, 'a', 'gone']), log, u[0])
class MissingD(dict):
    def __missing__(s, k):
        return 'missing%r' % (k,)
m = MissingD({1: 'one', 'a': 'A'})
print(run(m, [1, 2, 'a', 'b']))
MissingD.__missing__ = lambda s, k: 'later'
print(run(m, [1, 2, 'a', 'b']))
class Sub(collections.defaultdict):
    def __getitem__(s, k):
        return ('sub', collections.defaultdict.__getitem__(s, k))
sd = Sub(int, {1: 1, 'a': 2})
print(run(sd, [1, 'a', 3]))
class OSub(collections.OrderedDict):
    pass
o = OSub(a=1, b=2)
for k in ['a', 'c', 'b']:
    put(o, k, k * 2)
o.move_to_end('a')
print(list(o.items()), run(o, ['a', 'b', 'c', 'd']))
`)
}

// TestSetProbesSameAsCPython tests membership in sets and frozensets of
// ints and strs, including collisions, deleted entries and equal keys that
// are not ints.
func TestSetProbesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def probe(s, keys):
    out = []
    for k in keys:
        try: out.append((k in s, k not in s))
        except Exception as e: out.append(type(e).__name__)
    return out
for make in (set, frozenset):
    s = make(range(30))
    print(probe(s, [0, 5, 29, 30, -1, 2**61 - 1, 2**61, True, False, 1.0, 5.0, 7.5, 2**63]))
    s = make([0, 2**61 - 1, -1, -2, 2**61, 1, 2**61 + 1])
    print(probe(s, [0, 2**61 - 1, -1, -2, 2**61, 1, 2**61 + 1, 2, -3]))
    s = make([1, 2.5, 'x', (1, 2), None, 3.0, True])
    print(probe(s, [1, True, 1.0, 2, 2.5, 'x', 0, False, 3, 3.0, (1, 2), None]))
    s = make(['k%d' % i for i in range(20)] + ['caf\xe9', 'x' * 40, '中'])
    print(probe(s, [''.join(['k', str(i)]) for i in range(22)] + ['caf\xe9', ''.join(['caf', '\xe9']), 'x' * 40, 'x' * 39, '中', 1, None]))
    class E:
        def __init__(s, v): s.v = v
        def __hash__(s): return hash(s.v)
        def __eq__(s, o): return o == s.v
    s = make([E(5), 6, E('k')])
    print(probe(s, [5, 6, 7, 'k']))
    class Boom:
        def __init__(s, v): s.v = v
        def __hash__(s): return hash(s.v)
        def __eq__(s, o): raise RuntimeError('eq')
    s = make([Boom(5), 'a'])
    print(probe(s, [5, 'a', 6]))
big = set(range(0, 20000, 3))
print(probe(big, [0, 3, 19998, 19999, 1, 20001]), len(big))
s = set(range(30))
for i in range(0, 30, 2): s.discard(i)
print(probe(s, list(range(32))))
for i in range(0, 30, 2): s.add(i)
print(probe(s, list(range(32))))
s = {1, 2, 3}
print(probe(s, [[1], {1}, frozenset([1])]), {1} in {frozenset([1])})
try:
    print([1] in {frozenset([1])})
except TypeError as e:
    print(e)
class SS(set):
    def __contains__(s, k): print('has', k); return set.__contains__(s, k)
x = SS([1, 2]); print(1 in x, 5 in x, 1 not in x)
`)
}

// TestStrIndexSameAsCPython indexes strings of each width, from either
// end, past the end and with other index types.
func TestStrIndexSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
class S(str):
    def __getitem__(s, i): return 'sub' + type(i).__name__
class I(int): pass
class Idx:
    def __index__(s): return 1
for s in ('hello', 'caf\xe9\xff', 'a中b', '\U0001f600x', '', 'x', S('abc')):
    for i in (0, 1, 2, -1, -2, -5, -6, 5, 100, -100, True, False, I(1), Idx(), 1.5, None, 'a', 2**70, -2**70):
        try: r = s[i]
        except Exception as e: r = (type(e).__name__, str(e))
        print(repr(s), type(i).__name__, i if isinstance(i, (int, float, str, type(None))) else '', repr(r), r is s[0:1] if isinstance(r, str) else '')
# the characters are the shared one-character strings
s = 'hello world'
print(all(s[i] is s[i] for i in range(len(s))), s[0] is 'h', ('caf\xe9')[3] is '\xe9')
# the identity of the results of Latin-1 strings
t = ''.join(['ab', 'c'])
print(t[0] is 'a', t[2] is 'c', (t * 3)[4] is 'b')
# in a loop, in a function with a changing string
def f(s, n):
    r = []
    for i in range(n):
        r.append(s[i % len(s)])
    return ''.join(r)
print(f('abc', 7), f('中文', 5), f('caf\xe9', 6))
`)
}

// TestListAppendSameAsCPython checks the growth of lists that comprehensions
// and appends fill, as sys.getsizeof shows it, and lists that change while
// a comprehension runs.
func TestListAppendSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
print([sys.getsizeof([x for x in range(n)]) for n in range(0, 300)])
print([sys.getsizeof([x for x in range(n) if x % 3]) for n in range(0, 120)])
def grow(n):
    l = []
    out = []
    for i in range(n):
        l.append(i)
        out.append(sys.getsizeof(l))
    return out
print(grow(500))
print(sys.getsizeof([x for x in 'abcdefghijklm']), sys.getsizeof([x for x in (1, 2, 3)]), sys.getsizeof([x for x in {1: 2, 3: 4}]))
l = [1, 2, 3]
print([x for x in l if len(l) >= 10 or l.append(x) is None], l)
l = list(range(20))
print([x for x in l if (l.pop() or True)], l)
l = list(range(5))
r = [x for x in l]; r.append(5); print(r, sys.getsizeof(r))
class L(list): pass
print([x for x in L([1, 2, 3])], sys.getsizeof([x for x in L(range(10))]))
print([[y for y in range(x)] for x in range(5)], [(x, y) for x in range(3) for y in range(x)])
print({x: x * x for x in range(5)}, {x % 3 for x in range(10)} == {0, 1, 2})
try: [x for x in 5]
except TypeError as e: print(e)
def gen():
    yield 1
    raise ValueError('mid')
try: [x for x in gen()]
except ValueError as e: print(e)
big = [x for x in range(100000)]
print(len(big), sys.getsizeof(big), big[-1])
`)
}

// TestSuperAttrSameAsCPython covers LOAD_SUPER_ATTR without the super
// object: methods, class methods, static methods, properties, plain
// attributes, __class__, a missing attribute, a shadowed or replaced super,
// a first argument that is deleted, captured by a closure, rebound or not
// positional, and the two-argument form with a wrong class or object.
func TestSuperAttrSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
class A:
    def m(self, x): return ('A.m', type(self).__name__, x)
    @classmethod
    def cm(cls, x): return ('A.cm', cls.__name__, x)
    @staticmethod
    def sm(x): return ('A.sm', x)
    @property
    def p(self): return ('A.p', type(self).__name__)
    attr = 5
    def __getattr__(self, n): return ('getattr', n)
class B(A):
    def m(self, x): return super().m(x)
    def m2(self, x): return super(B, self).m(x)
    @classmethod
    def cm(cls, x): return super().cm(x)
    @staticmethod
    def sm(x): return 'B.sm'
    def sm2(self, x): return super().sm(x)
    def p2(self): return super().p
    def at(self): return super().attr
    def cls(self): return super().__class__
    def missing(self):
        try: return super().nope
        except AttributeError as e: return ('AE', str(e))
    def missing_m(self):
        try: return super().nope2()
        except AttributeError as e: return ('AE', str(e))
    def noargs():
        try: return super().m
        except RuntimeError as e: return ('RE', str(e))
    def captured(self, x):
        f = lambda: self
        return super().m(x)
    def dele(self):
        del self
        try: return super().m(1)
        except Exception as e: return (type(e).__name__, str(e))
    def inst(self): return super().__init__
    def bad(self):
        try: return super(B, 3).m
        except TypeError as e: return ('TE', str(e))
    def bad2(self):
        try: return super(3, self).m
        except TypeError as e: return ('TE', str(e))
    def dunder(self): return super().__repr__()
    def eq(self): return super().__eq__(self)
    def getattrfallback(self): return super().zzz
    def kw(self, *a): return super().m(*a)
b = B()
for n in ['m','m2','p2','at','cls','missing','missing_m','noargs','captured','dele','bad','bad2','dunder','eq','getattrfallback']:
    try:
        f = getattr(b, n) if n != 'noargs' else B.noargs
        r = f(1) if n in ('m','m2','captured') else f()
        print(n, r if n not in ('dunder',) else r.split(' object')[0])
    except Exception as e:
        print(n, 'EXC', type(e).__name__, e)
print(B.cm(2), b.sm2(3), b.kw(4), type(b.inst()).__name__)
# monkeypatch global super
import builtins
class C(A):
    def m(self, x): return super().m(x)
real = builtins.super
class FakeSuper:
    def __init__(self, *a): self.a = a
    def __getattr__(self, n): return lambda *a: ('fake', n, a[:0])
builtins.super = FakeSuper
print(C().m(1))
builtins.super = real
print(C().m(1))
# class with metaclass and __class__ proxy
class P:
    __class__ = B
class D(A):
    def m(self, x): return super().m(x)
try: print(D.m(P(), 1))
except Exception as e: print(type(e).__name__, e)
# subclass of mro with slots / raise in descriptor
class E(A):
    @property
    def p(self): return super().p
print(E().p)
for i in range(3):
    print(B().m(i), B().m2(i))
# super in nested function / comprehension
class F(A):
    def m(self, x): return [super().m(i) for i in range(2)]
print(F().m(0))
class G(A):
    def m(self, x): return (lambda: super().m(x))() 
try: print(G().m(0))
except Exception as e: print(type(e).__name__, e)
class H(A):
    def m(self, x):
        return super(*[H, self]).m(x)
    def n(self, x):
        return super(H, *[self]).m(x)
print(H().m(1), H().n(2))
class I(A):
    def m(__self, x): return super().m(x)
    def n(__self, x): return [super().m(i) for i in range(2)]
    def o(self, x):
        def inner(): return self
        return super().m(x), inner() is self
print(I().m(1), I().n(0), I().o(5))
class J(A):
    def m(*a): return super().m(1)
try: print(J().m())
except Exception as e: print(type(e).__name__, e)
class K(A):
    def m(self, x):
        del self
        return super().m(x)
try: print(K().m(1))
except Exception as e: print(type(e).__name__, e)
class L(A):
    def m(self, x):
        self = L()
        return super().m(x)
print(L().m(1))
class M(A):
    def m(self, x):
        self = 5
        return super().m(x)
try: print(M().m(1))
except Exception as e: print(type(e).__name__, e)
`)
}

// TestBuildTupleSameAsCPython covers the tuples of 3 to 16 items that are
// allocated together with their items, and the sizes around that limit.
func TestBuildTupleSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, copy, sys
for n in range(0, 22):
    t = tuple(range(n))
    u = tuple([i for i in range(n)])
    print(n, t == u, hash(t) == hash(u), t[1:], t[::-1][:3], pickle.loads(pickle.dumps(t)) == t, copy.copy(t) is t, sys.getsizeof(t) > 0)
a, b, c = 1, [2], 'x'
try:
    hash((a, b, c))
except TypeError as e:
    print(e)
x = (a, b, c); y = (a, b, c)
print(x, x == y, x is y, hash((a, c)) == hash((a, c)), x + y, x * 2, (x, y, x, y, x, y, x, y, x, y, x, y, x, y, x, y, x))
print((a, b, c)[1] is b, len((a, a, a, a, a, a, a, a, a, a, a, a, a, a, a, a)), (b,) * 3 == (b, b, b))
def many(*args): return args
print(many(1, 2, 3), many(*range(16)), many(*range(17)), many())
l = [(i, i + 1, i + 2) for i in range(1000)]
print(sum(len(p) for p in l), sorted(l, reverse=True)[0], max(l), l.index((10, 11, 12)))
import gc
gc.collect()
w = []
for i in range(100):
    w.append((i, [i], {i}))
print(len(w), w[50], gc.get_referents((1, [2], 3)) == [1, [2], 3])
`)
}

// TestDictSetSmallTablesSameAsCPython covers the dicts whose keys are
// allocated with their indices and entries (8, 16 and 32 slots), the
// growth into larger tables, deletion and reinsertion, and sets that fill
// with dummies.
func TestDictSetSmallTablesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
for n in [0, 1, 2, 5, 6, 10, 11, 21, 22, 42, 43, 85, 86, 200]:
    d = {}
    for i in range(n):
        d[i] = i * 2
    for i in range(0, n, 3):
        del d[i]
    for i in range(0, n, 3):
        d[i] = -i
    e = d.copy()
    f = dict(d)
    print(n, len(d), sys.getsizeof(d), sys.getsizeof(e), sorted(d.items())[:4], d == e == f, list(d)[:5], sum(d.values()))
    k = {str(i): i for i in range(n)}
    print(sys.getsizeof(k), list(k)[:3], k.get('3'), '5' in k, [x for x in k][-2:])
    s = set()
    for i in range(n):
        s.add(i)
        s.add(str(i))
    for i in range(0, n, 2):
        s.discard(i)
        s.discard(str(i))
    for i in range(0, n, 2):
        s.add(i)
    print(len(s), sys.getsizeof(s), sorted(x for x in s if type(x) is int)[:5])
d = {}
for i in range(100):
    d[i] = i
    d.pop(i - 3, None)
print(d, sys.getsizeof(d))
d = {1: 'a', 1.0: 'b', True: 'c', 2**61 - 1: 'd', 2**61: 'e', -1: 'f', -2: 'g'}
print(d, d[1], d[2**61 - 1], d[2**61], d[-1], d[-2], 1.0 in d, 2**61 in d)
class K:
    def __init__(self, h): self.h = h
    def __hash__(self): return self.h
    def __eq__(self, o): return isinstance(o, K) and self.h == o.h
d = {K(1): 1, K(9): 2, 1: 3, 9: 4}
print(d[K(1)], d[K(9)], d[1], d[9], len(d))
`)
}
