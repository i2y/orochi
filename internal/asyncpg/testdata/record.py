# asyncpg.Record, RecordDescriptor and the iterators.

import collections
import collections.abc
import copy
import gc
import pickle
import weakref

import asyncpg
from asyncpg.protocol import protocol, record

from wire import case, print

R = record.Record
D = record.RecordDescriptor
mk = protocol._create_record
r = mk({'a': 0, 'b': 1, 'c': 2}, (1, 'x', None))
dup = mk(collections.OrderedDict([('a', 1), ('b', 2)]), (1, 2, 3))
e = mk(None, ())
d = D({'a': 0}, ('a',))


class S(R):
    pass


class New(R):
    def __new__(cls, *a):
        print('new', a)
        return super().__new__(cls)

    def __init__(self, *a):
        print('init', a)


class Over(R):
    __slots__ = ()

    def __getitem__(self, k):
        return 'over', k

    def __getattr__(self, name):
        try:
            return R.__getitem__(self, name)
        except KeyError:
            raise AttributeError(name)


class Key(str):
    def __eq__(self, other): raise ValueError('eq')
    __hash__ = str.__hash__


class Loud:
    def __eq__(self, other): raise ValueError('eq')
    def __hash__(self): raise ValueError('hash')
    def __repr__(self): raise ValueError('repr')


class Index:
    def __index__(self): return 1


class BadIndex:
    def __index__(self): raise ValueError('index')


print(R.__mro__, R.__module__, R.__qualname__, R.__doc__, D.__doc__, asyncpg.Record is R)
print([n for n in sorted(vars(R)) if n[:2] != '__'], [n for n in sorted(vars(D)) if n[:2] != '__'])
loud = mk({'a': 0}, (Loud(),))
nested = mk({'a': 0}, ([],))
nested[0].append(nested)
for s in '''r
e
str(r)
len(r)
r[0]
r[-1]
r[5]
r[-9]
r['a']
r['zz']
r[1.5]
r[None]
r[True]
r[1:]
r[::-1]
r[1:1]
r[5:]
r[::0]
r[10**30]
r[-10**30]
r[Index()]
r[BadIndex()]
r[Key('a')]
r[(1,)]
r[[]]
list(r)
tuple(r)
dict(r)
dict(r.items())
dict(**r)
r.items()
list(r.keys())
list(r.values())
list(r.items())
list(reversed(r))
len(iter(r))
len(r.items())
iter(r).__length_hint__()
r.items().__length_hint__()
r.get('a')
r.get('zz')
r.get('zz', 5)
r.get(0)
r.get()
r.get('a', 1, 2)
r.get('a', default=3)
r.get(key='a')
r.get([])
r.get(Key('a'))
r.items(1)
r.keys(1)
r.values(a=1)
r == r
r == (1, 'x', None)
(1, 'x', None) == r
r != (1, 'x', None)
r == mk({'q': 0, 'b': 1, 'c': 2}, (1, 'x', None))
r == mk({'q': 0}, (1,))
r < mk({'q': 0}, (2,))
r > mk({'q': 0}, (1,))
r <= r
r >= r
r < (2,)
r < (1, 'x')
r < (1, 2)
r < 5
r == 5
r == [1, 'x', None]
(2,) > r
loud == loud
loud == (1,)
hash(loud)
repr(loud)
hash(r) == hash((1, 'x', None))
hash(e) == hash(())
hash(mk({'a': 0}, ([],)))
'a' in r
'zz' in r
1 in r
0 in r
[] in r
r + (1,)
r * 2
(1,) + r
isinstance(r, tuple)
bool(e)
bool(r)
R()
R(1)
R.__new__(R)
S()
S.__new__(S)
D()
D({}, ())
D({'a': 0}, ('a',))
D({}, 5)
D({}, ['a'])
D(5, ())
D({}, (), 1)
D({}, keys=())
D({}, ()).make_record(int, 1)
D({}, ()).make_record(5, 1)
D({}, ()).make_record(R, 'x')
D({}, ()).make_record(R)
D({}, ()).make_record(R, -1)
D({}, ()).make_record()
D({}, ()).make_record(R, 0)
D({}, ()).mapping
D({}, ()).keys
d.make_record(S, 1)
d.make_record(R, 1)
d.make_record(New, 0)
d.make_record(Over, 1)
copy.copy(r)
copy.deepcopy(r)
pickle.dumps(r)
r.__reduce__()
r.__reduce_ex__(2)
r.a
r.count
r.__dict__
r[0] = 1
del r[0]
dup
dup['a']
dup['b']
dup[2]
list(dup.items())
mk({'a': 0}, (1, 2))
mk({'a': 5}, (1,))['a']
mk({'a': 5}, (1,)).get('a')
mk({'a': -1}, (1, 2))['a']
mk({'a': 'q'}, (1,))['a']
mk({'a': 'q'}, (1,)).get('a')
mk({'k': 0}, (r,))
mk({'a': 0, 'b': 1}, (1,))
list(mk({'a': 0, 'b': 1}, (1,)).items())
dict(mk({'a': 0, 'b': 1}, (1,)))
mk({}, (1,))
list(mk(None, (1,)).items())
mk({'k': 0}, [1])
mk({'k': 0}, 5)
mk(5, (1,))
mk({'k': 0}, None)
mk({5: 0}, (1,))
mk({'\\u3042': 0}, ('\\u3042',))
nested
type(iter(r))
type(r.items())
iter(iter(r)) == iter(r)
next(iter(e))
next(e.items())
R.get
issubclass(R, collections.abc.Hashable)
[n for n in ('Sequence', 'Mapping', 'Collection', 'Iterable', 'Sized', 'Hashable', 'Reversible') if isinstance(r, getattr(collections.abc, n))]
sorted([mk({'a': 0}, (n,)) for n in (3, 1, 2)])
{r: 1}[(1, 'x', None)]
max(r[0:1])
'%s %s %s' % tuple(r)
f'{r}'
format(r, 'x')'''.split('\n'):
    case(s)
    try:
        if s in ('r[0] = 1', 'del r[0]'):
            exec(s)
            print(s)
        else:
            print(s, '->', ascii(eval(s)))
    except BaseException as ex:
        print(s, '!!', type(ex).__name__, ascii(str(ex)))

# The items of a record of make_record are NULL: the original breaks when one
# is read.
s = d.make_record(S, 1)


class Reduced(R):
    def __reduce__(self): return list, ((1, 2),)


print(copy.copy(d.make_record(Reduced, 1)), pickle.loads(pickle.dumps(d.make_record(Reduced, 1))))
s.attr = 5
print(s.attr, s.__dict__, isinstance(s, R), type(s) is S)
it = iter(r)
print(next(it), it.__length_hint__(), list(it), list(it), it.__length_hint__())
it = r.items()
print(next(it), it.__length_hint__(), list(it), list(it), it.__length_hint__())
match r:
    case [a, b, c]:
        print('sequence', a)
    case {'a': a}:
        print('mapping', a)
    case _:
        print('neither')

# Records take part in the garbage collection.


class Cycle:
    pass


c = Cycle()
c.record = mk({'a': 0}, (c,))
c.items = c.record.items()
w = weakref.ref(c)
del c
gc.collect()
print(w())
try:
    weakref.ref(r)
except TypeError as ex:
    print(ex)

# A long chain of records.
chain = None
for _ in range(1000):
    chain = mk({'a': 0}, (chain,))
del chain
print('freed')
