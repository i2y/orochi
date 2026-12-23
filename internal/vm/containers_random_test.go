package vm

import (
	"strings"
	"testing"
)

// containersRandom makes random programs of operations on a dict, a set and a
// list each, and prints after each operation the order of the items and
// sys.getsizeof. The keys are strs, ints, floats, bools, None, tuples and
// objects with hashes that often are the same, whose __eq__ may change the
// container that it is called for.
const containersRandom = `
import sys, json, pickle, random

R = random.Random(SEED)
action = None

class K:
    def __init__(self, n, h): self.n, self.h = n, h
    def __hash__(self): return self.h
    def __repr__(self): return 'K%d' % self.n
    def __eq__(self, other):
        global action
        a, action = action, None
        if a: a()
        return isinstance(other, K) and self.n == other.n or isinstance(other, int) and self.n == other
    def __reduce__(self): return K, (self.n, self.h)

class S(str):
    def __repr__(self): return 'S' + str.__repr__(self)
    def __hash__(self): return 40
    def __eq__(self, other): return isinstance(other, S) and str.__eq__(self, other)

FLOATS = [0.0, -0.0, 0.5, 1.0, 2.5, 1e300, -1.0, -2.0, float('inf'), 2.0**70, 8.0, 16.0]
INTS = [-2, -1, 0, 1, 2, 3, 5, 8, 16, 40, 2**61 - 1, 2**61, 2**61 - 3, 2**70, -2**63, 2**63]
def key(strs):
    if strs and R.random() < strs: return R.choice('abcdefghijklmnopqrstuvwxyz') * R.randrange(1, 3)
    k = R.randrange(9)
    if k < 3: return R.choice(INTS)
    if k == 3: return R.choice(FLOATS)
    if k == 4: return K(R.randrange(8), R.randrange(4) * 8)
    if k == 5: return (R.randrange(3), R.randrange(3))
    if k == 6: return R.choice([True, False])
    if k == 7: return S(R.randrange(3))
    return R.randrange(200) * 8

def show(x):
    if isinstance(x, (set, frozenset)): return '%s%r %d' % (type(x).__name__, list(x), sys.getsizeof(x))
    if isinstance(x, (dict, list)): return '%r %d' % (x, sys.getsizeof(x))
    return repr(x)

ERRORS = (KeyError, ValueError, RuntimeError, IndexError, TypeError, AttributeError)

def step(ops, x):
    global action
    f = R.choice(ops)
    try: r = show(f(x))
    except ERRORS as e: r = '%s %s' % (type(e).__name__, e)
    action = None
    print(f.__name__, r, '->', show(x))

def kw(**k): return k
def star(*a): return list(a)

class DictOps:
    strs = 1
    def key(): return key(DictOps.strs)
    def pick(d): return R.choice(list(d)) if d and R.random() < .7 else DictOps.key()
    def items(n): return [(DictOps.key(), i) for i in range(n)]
    def few(): return R.choice([0, 1, 2, 3, 4, 5, 6, 11])
    def store(d): d[DictOps.key()] = len(d)
    def replace(d): d[DictOps.pick(d)] = -1
    def delete(d): del d[DictOps.pick(d)]
    def pop(d): return d.pop(DictOps.pick(d))
    def popitem(d): return d.popitem()
    def get(d): return d.get(DictOps.pick(d)), DictOps.pick(d) in d
    def setdefault(d): return d.setdefault(DictOps.pick(d), 'x')
    def update(d): d.update(dict(DictOps.items(DictOps.few())))
    def update_pairs(d): d.update(DictOps.items(DictOps.few()))
    def ior(d): d |= dict(DictOps.items(DictOps.few()))
    def union(d): return d | dict(DictOps.items(DictOps.few()))
    def copy(d): return d.copy()
    def copied_and_grown(d):
        c = d.copy(); c['new'] = 1; c['new2'] = 2
        return c
    def unpack(d): return {**d}
    def unpack2(d): return {**d, 'z': 1, **d}
    def fromkeys(d): return dict.fromkeys(d)
    def fromkeys2(d): return dict.fromkeys(list(d), 1)
    def comp(d): return {k: 1 for k in d}
    def comp_if(d): return {k: v for k, v in d.items() if v}
    def of_dict(d): return dict(d)
    def of_items(d): return dict(list(d.items()))
    def kwargs(d): return kw(**{k: v for k, v in d.items() if isinstance(k, str)})
    def json(d): return json.loads(json.dumps({str(k): v for k, v in d.items() if type(k) is str}))
    def pickle(d): return pickle.loads(pickle.dumps(d, R.choice([2, 4, 5])))
    def pypickle(d): return pickle._loads(pickle._dumps(d))
    def clear(d):
        if R.random() < .3: d.clear()
    def views(d): return list(d.keys()), list(d.values()), list(d.items()), list(reversed(d))
    def display1(d): return {'b': 3}
    def display3(d): a, b, c = DictOps.key(), DictOps.key(), DictOps.key(); return {a: 1, b: 2, c: 3}
    def display5(d): a, b, c = DictOps.key(), DictOps.key(), DictOps.key(); return {a: 1, b: 2, c: 3, 'v': 4, 'w': 5}
    def display6(d): return {'a': 1, 'b': 2, 'c': 3, 'v': 4, 'w': 5, 'x': 6}
    def changed_while_iterated(d):
        for i, k in enumerate(d):
            if i == 1: d[R.choice(['new', k])] = 1
    def deleted_while_iterated(d):
        for i, k in enumerate(d):
            if i == 1: del d[k]
    def eq_clears(d):
        global action
        action = d.clear
        d[K(9, 8)] = 1
    def eq_adds(d):
        global action
        def action(): d.update(p=1, q=2, r=3, s=4)
        d[K(9, 8)] = 1
    def eq_in_get(d):
        global action
        def action(): d.pop(K(1, 8), None); d['new'] = 1
        return d.get(K(9, 8))

class SetOps:
    def key(): return key(0)
    def pick(s): return R.choice(list(s)) if s and R.random() < .7 else SetOps.key()
    def keys(n): return [SetOps.key() for _ in range(n)]
    def few(): return R.choice([0, 1, 2, 3, 4, 5, 6, 11, 25])
    def add(s): s.add(SetOps.key())
    def add2(s): s.add(SetOps.key()); s.add(SetOps.key())
    def discard(s): s.discard(SetOps.pick(s))
    def remove(s): s.remove(SetOps.pick(s))
    def pop(s): return s.pop()
    def contains(s): return SetOps.pick(s) in s
    def update(s): s.update(SetOps.keys(SetOps.few()))
    def update_set(s): s.update(set(SetOps.keys(SetOps.few())))
    def ior(s): s |= set(SetOps.keys(SetOps.few()))
    def iand(s): s &= set(list(s)[1:] + SetOps.keys(3))
    def isub(s): s -= set(list(s)[:2])
    def ixor(s): s ^= set(list(s)[:2] + SetOps.keys(2))
    def union(s): return s | set(SetOps.keys(SetOps.few()))
    def inter(s): return s & set(list(s)[1:] + SetOps.keys(3))
    def diff(s): return s - set(list(s)[:2])
    def xor(s): return s ^ set(list(s)[:2] + SetOps.keys(2))
    def copy(s): return s.copy()
    def copied_and_grown(s): c = s.copy(); c.add(7); c.add(9); return c
    def frozen(s): return frozenset(s)
    def of_list(s): return set(list(s))
    def of_dict(s): return set(dict.fromkeys(s))
    def as_dict(s): return dict.fromkeys(s)
    def comp(s): return {k for k in s}
    def comp_if(s): return {k for k in list(s) if k}
    def display(s): a, b, c = SetOps.keys(3); return {a, b, c}
    def display6(s): a, b, c = SetOps.keys(3); return {a, b, c, 1, 2, 3}
    def pickle(s): return pickle.loads(pickle.dumps(s, R.choice([2, 4, 5])))
    def pypickle(s): return pickle._loads(pickle._dumps(s))
    def clear(s):
        if R.random() < .3: s.clear()
    def changed_while_iterated(s):
        for i, k in enumerate(s):
            if i == 1: s.add(R.choice([10**6, k]))
    def eq_clears(s):
        global action
        action = s.clear
        s.add(K(9, 8))
    def eq_adds(s):
        global action
        def action(): s.update(range(1000, 1009))
        s.add(K(9, 8))

class ListOps:
    def some(n): return [R.randrange(100) for _ in range(n)]
    def few(): return R.choice([0, 1, 2, 3, 4, 5, 6, 9, 17, 40])
    def at(l): return R.randrange(-len(l) - 1, len(l) + 2)
    def append(l): l.append(R.randrange(100))
    def append5(l):
        for i in range(5): l.append(i)
    def extend(l): l.extend(ListOps.some(ListOps.few()))
    def extend_iter(l): l.extend(iter(ListOps.some(ListOps.few())))
    def extend_gen(l): l.extend(x for x in ListOps.some(ListOps.few()))
    def extend_str(l): l.extend(map(ord, 'abc' * R.randrange(3)))
    def extend_dict(l): l.extend(dict.fromkeys(ListOps.some(4)))
    def extend_set(l): l.extend(set(ListOps.some(4)))
    def extend_self(l):
        if len(l) < 50: l.extend(l)
    def iadd(l): l += ListOps.some(ListOps.few())
    def imul(l):
        if len(l) < 50: l *= R.randrange(4)
    def mul(l): return l * R.randrange(3)
    def add(l): return l + ListOps.some(ListOps.few())
    def insert(l): l.insert(ListOps.at(l), 7)
    def pop(l): return l.pop()
    def pop_at(l): return l.pop(ListOps.at(l))
    def pop5(l): return [l.pop() for _ in range(5)]
    def remove(l): l.remove(R.choice(l))
    def store(l): l[ListOps.at(l)] = 5
    def delete(l): del l[ListOps.at(l)]
    def store_slice(l): i = ListOps.at(l); l[i:i + R.randrange(4)] = ListOps.some(ListOps.few())
    def delete_slice(l): i = ListOps.at(l); del l[i:i + R.randrange(9)]
    def delete_step(l): del l[::R.choice([-1, 2, 3, -2])]
    def slice(l): return l[ListOps.at(l):ListOps.at(l)]
    def slice_step(l): return l[::R.choice([-1, 2, 3])]
    def copy(l): return l.copy()
    def copied_and_grown(l): c = l.copy(); c.append(1); c.append(2); return c
    def of_list(l): return list(l)
    def of_tuple(l): return list(tuple(l))
    def of_iter(l): return list(iter(l))
    def of_map(l): return list(map(abs, l))
    def of_gen(l): return list(x for x in l)
    def of_dict(l): return list(dict.fromkeys(l))
    def of_range(l): return list(range(len(l)))
    def of_filter(l): return list(filter(None, l))
    def display(l): return [1, 2, 3]
    def display_grown(l): d = [1, 2]; d.append(3); d.append(4); d.append(5); return d
    def unpack(l): return [*l]
    def unpack2(l): return [*l, 1, *l]
    def rest(l): a, *b = l; return b
    def comp(l): return [x for x in l]
    def comp_if(l): return [x for x in l if x % 2]
    def sort(l): l.sort()
    def sort_key(l): l.sort(key=lambda x: -x)
    def sorted(l): return sorted(l)
    def reverse(l): l.reverse()
    def clear(l):
        if R.random() < .3: l.clear()
    def args(l): return star(*l)
    def json(l): return json.loads(json.dumps(l))
    def pickle(l): return pickle.loads(pickle.dumps(l, R.choice([2, 4, 5])))
    def pypickle(l): return pickle._loads(pickle._dumps(l))
    def split(l): return ' '.join(map(str, l)).split()
    def appended_while_iterated(l):
        for i, x in enumerate(l):
            if i < 6: l.append(x)
    def init(l): l.__init__(ListOps.some(ListOps.few()))
    def changed_by_sort_key(l):
        def k(x): l.append(x); return x
        l.sort(key=k)

HELPERS = {'key', 'keys', 'pick', 'items', 'few', 'some', 'at', 'strs'}
def ops(c): return [f for n, f in vars(c).items() if callable(f) and n not in HELPERS]

for program in range(PROGRAMS):
    print('program', program)
    DictOps.strs = R.choice([1, 1, .7, .2])
    for c, x in (DictOps, {}), (SetOps, set()), (ListOps, []):
        o = ops(c)
        if R.random() < .5: o = R.sample(o, 8)
        for _ in range(40): step(o, x)
`

// TestContainersRandomSameAsCPython runs 200 programs of containersRandom.
func TestContainersRandomSameAsCPython(t *testing.T) {
	for _, seed := range []string{"1", "2", "3", "4"} {
		t.Run(seed, func(t *testing.T) {
			checkSameAsCPython(t, strings.NewReplacer("SEED", seed, "PROGRAMS", "50").Replace(containersRandom))
		})
	}
}
