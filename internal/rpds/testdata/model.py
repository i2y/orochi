"""Random operations on the collections and on a dict, a frozenset, a list and their copies: each collection keeps what it was. The keys often have
the same hash. It passes with rpds-py too."""

import random
import sys

from rpds import HashTrieMap, HashTrieSet, List, Queue, Stack

rnd = random.Random(int(sys.argv[1]))


class Key:
    def __init__(self, n):
        self.n = n

    def __hash__(self):
        return self.n % 7 << 20

    def __eq__(self, other):
        return isinstance(other, Key) and self.n == other.n


keys = [*range(60), *(n << 32 for n in range(1, 40)), *map(Key, range(60)), *(str(n) for n in range(40)), None, 1.5, (1, 2)]
some = lambda n=20: rnd.sample(keys, rnd.randrange(n))


def check_map(m, d):
    assert len(m) == len(d) and dict(m.items()) == d and {k: v for k, v in zip(m.keys(), m.values())} == d
    k = rnd.choice(keys)
    assert (k in m) == (k in d) and m.get(k, 'no') == d.get(k, 'no')
    assert m == HashTrieMap(d) and hash(m) == hash(HashTrieMap(dict(reversed(d.items()))))


def check_set(s, f):
    assert len(s) == len(f) and frozenset(s) == f and s == HashTrieSet(f) and hash(s) == hash(HashTrieSet(sorted(f, key=id)))


maps, sets, lists = [(HashTrieMap(), {})], [(HashTrieSet(), frozenset())], [(List(), Queue(), Stack(), [])]
for step in range(3000):
    m, d = rnd.choice(maps)
    other, od = rnd.choice(maps)
    k, new = rnd.choice(keys), dict(d)
    match rnd.randrange(5):
        case 0 | 1:
            m2, new[k] = m.insert(k, step), step
        case 2:
            m2 = m.discard(k)
            new.pop(k, None)
        case 3:
            try:
                m2 = m.remove(k)
                del new[k]
            except KeyError:
                assert k not in d
                m2 = m
        case 4:
            pairs = [(x, step) for x in some()]
            m2 = m.update(other, pairs)
            new = {**d, **od, **dict(pairs)}
    maps.append((m2, new))
    a, fa = rnd.choice(sets)
    b, fb = rnd.choice(sets)
    items = some(60)
    assert (a == b, a < b, a <= b, a > b, a >= b) == (fa == fb, fa < fb, fa <= fb, fa > fb, fa >= fb) == (a == fb, a < fb, a <= fb, a > fb, a >= fb)
    sets.append([(a | b, fa | fb), (a & b, fa & fb), (a - b, fa - fb), (a ^ b, fa ^ fb), (a.insert(k), fa | {k}), (a.discard(k), fa - {k}), (HashTrieSet(items), frozenset(items)), (a.update(items, b), fa | fb | set(items))][rnd.randrange(8)])
    l, q, t, x = rnd.choice(lists)
    assert list(l) == list(q) == [*reversed(list(t))] == x and len(l) == len(q) == len(t) == len(x)
    if x and rnd.random() < 0.4:
        assert l.first is q.peek() is x[0] and t.peek() is x[-1]
        lists.append((l.drop_first(), q.dequeue(), Stack(x[1:]), x[1:]) if rnd.random() < 0.7 else (List(x[:-1]), Queue(x[:-1]), t.pop(), x[:-1]))
    else:
        lists.append((List([*x, k]), q.enqueue(k), t.push(k), [*x, k]))
    if step % 20 == 0:
        for m, d in rnd.sample(maps, min(10, len(maps))):
            check_map(m, d)
        for s, f in rnd.sample(sets, min(10, len(sets))):
            check_set(s, f)
        assert (m == other) == (d == od)
print('ok')
