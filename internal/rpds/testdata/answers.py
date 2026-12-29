"""What the classes of rpds answer. answers.out is the output with rpds-py 2026.12.2 on CPython 3.15:

    PYTHONPATH=<folder with rpds-py 2026.12.2> python3.15 -B answers.py > answers.out

Left out is what differs (module.go), and the order of maps and sets, which show() sorts."""

import collections
import collections.abc as abc
import copy
import pickle
import types

import rpds
from rpds import HashTrieMap as M, HashTrieSet as S, List, Queue, Stack


def text(v):
    n = type(v).__name__
    if n in ('HashTrieMap', 'ItemsView'):
        return f'{n}{sorted(v.items() if n == "HashTrieMap" else v, key=repr)}'
    if n in ('HashTrieSet', 'KeysView', 'ValuesView', 'set'):
        return f'{n}{sorted(v, key=repr)}'
    if isinstance(v, tuple):
        return '(' + ', '.join(map(text, v)) + ')'
    if isinstance(v, (type, types.BuiltinFunctionType)):
        return v.__name__
    return repr(v)


def show(name, f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except Exception as e:
        print(f'{name}: {type(e).__name__}: {e}')
    else:
        print(f'{name}: {text(r)}')


m, s, l, q, t = M({'a': 1}), S([1, 2, 3]), List([1, 2, 3]), Queue([1, 2, 3]), Stack([1, 2, 3])
ALL = [m, s, l, q, t, m.keys(), m.values(), m.items()]

print('--- the classes')
print(rpds.__all__, repr(rpds.__doc__), rpds.rpds.__name__, rpds.rpds.__all__)
ABCS = ('Mapping', 'Set', 'Iterable', 'Iterator', 'Sequence', 'Hashable', 'Sized', 'Container', 'KeysView', 'ValuesView', 'ItemsView', 'Collection', 'Reversible')
for o in (*ALL, *map(iter, ALL)):
    c = type(o)
    print('==', c.__module__, c.__qualname__, [b.__name__ for b in c.__mro__], repr(c.__doc__), c.__text_signature__)
    for n, v in sorted(vars(c).items()):
        if n[0] != '_' or n in ('__reduce__', '__reversed__'):
            print('  ', n, type(v).__name__, getattr(v, '__text_signature__', None))
    print('  ', [n for n in vars(c) if n in ('__contains__', '__getitem__', '__and__', '__sub__', '__next__')] and sorted(n for n in vars(c) if n in ('__contains__', '__getitem__', '__and__', '__sub__', '__next__')))
    print('  ', [n for n in ABCS if issubclass(c, getattr(abc, n))])
    if c.__text_signature__ is None:
        show('new', c)
    show('subclass', type, 'X', (c,), {})
    show('subscript', lambda: c[int])
    print('  ', iter(o) is o, bool(o))
    show('len', len, o)
    show('reversed', lambda: list(reversed(o)))
    show('attribute', lambda: o.none)
    show('hash', lambda: type(hash(o)))
    show('compare', lambda: (o == o, o != o, o == 5))
    show('less', lambda: o < o)
    show('item', lambda: o[0])
    show('pickle', lambda: (r := pickle.loads(pickle.dumps(o)), type(r) is c, r == o))
    show('copy', lambda: (r := copy.copy(o), r == o, copy.deepcopy(o) == o))
for o in ALL[:5]:
    show('empty', lambda: (type(o)(), len(type(o)()), bool(type(o)())))
print(repr(M()), repr(m), repr(S([1])), repr(l), repr(q), repr(t), repr(m.keys()), repr(m.values()), repr(m.items()), repr(M().keys()), repr(M().values()), repr(M().items()))
print(repr(M({List([1]): S([M({1: 2})])})), str(l))
show('reduce', lambda: (M({1: 2}).__reduce__(), S([1]).__reduce__(), l.__reduce__(), M().__reduce__()))

print('--- new maps')


class Keys:
    def keys(self):
        return ['p', 'q']

    def __getitem__(self, k):
        if isinstance(k, int):
            raise IndexError(k)  # the end of an iteration by index
        return k * 2


class Broken:
    def __iter__(self):
        raise ZeroDivisionError('iter')


def generator():
    yield (1, 2)
    raise ZeroDivisionError('generator')


N = collections.namedtuple('N', 'a b')
SOURCES = [None, 5, 'ab', [1], ['ab'], [None], [('a', 2)], [N(1, 2)], [(1, 2, 3)], [(1,)], [([], 1)], {}, {'a': 2}, collections.OrderedDict(a=1), types.MappingProxyType({'a': 1}), collections.ChainMap({'a': 1}), collections.UserDict(a=1), type('D', (dict,), {})(z=1), Keys(), Broken(), m, m.items(), {'x': 5}.items(), {(1, 2), (3, 4)}]
for src in [*SOURCES, generator()]:
    n = type(src).__name__
    show(f'{n} new', M, src)
    if n != 'generator':
        show(f'{n} update', m.update, src)
        show(f'{n} convert', M.convert, src)
        show(f'{n} fromkeys', M.fromkeys, src)
        for c in (S, List, Queue, Stack):
            show(f'{n} {c.__name__}', c, src)
        show(f'{n} set update', s.update, src)
show('names', M, x=1)
show('names', M, {'a': 1}, b=2)
show('names', M, value={'a': 1})
show('names', M, {'x': 1}, x=2)
show('names', M, {(): 1}, **{'self': 2, '': 3})
show('two', M, {}, {})
show('two', M, {}, value={})
show('convert', lambda: M.convert(m) is m)
show('fromkeys', M.fromkeys, 'ab', 5)
show('fromkeys', M.fromkeys, keys='a', val=5)

print('--- maps')
show('get', lambda: (m['a'], m.get('a'), m.get('b'), m.get('b', 5), m.get(key='a', default=5), 'a' in m, 'b' in m))
for f in (m.__getitem__, m.remove):
    show('no key', f, 'b')
    show('unhashable', f, [])
for f in (m.get, m.discard, M().get, M().remove, M().__contains__, S().__contains__, s.insert, s.discard, s.remove, s.__contains__, m.keys().__contains__):
    show('unhashable', f, [])
show('remove', lambda: (m.remove('a'), m.discard('a'), m.discard('b'), m.discard('b') is m, m))
show('insert', lambda: (m.insert('b', 2), m.insert('a', 2), m.insert(key='q', value=1), m))
show('update', lambda: (m.update({'b': 2}, [('c', 3)], d=4), m.update(), m.update({'x': 1}, x=2), m.update({'a': 0}, {'a': 3}), m.update(value=1, maps=2), m.update(m)))
show('key', lambda: (M({1: 'a'}).insert(1.0, 'b'), M({1: 'a'}).insert(True, 'a'), M({1: 'a'}).update({1.0: 'b'}), m.keys(), m.values(), m.items()))
show('hash', lambda: (hash(M(a=1, b=2)) == hash(M(b=2, a=1)), hash(M({'a': 1})) == hash(M({'a': 1.0})), hash(M({1: 2})) == hash(M({2: 1})), hash(M()) == hash(M())))
show('hash', hash, M({'a': []}))
show('mapping', lambda: M({M({1: 2}): 1})[M({1: 2})])
match m:
    case {'a': x}:
        print('pattern', x)
it = iter(M({1: 2}))
print(next(it), next(it, 'end'), next(it, 'end'))


class E:
    def __init__(self, hash, result):
        self.hash, self.result = hash, result

    def __hash__(self):
        if isinstance(self.hash, Exception):
            raise self.hash
        return self.hash

    def __eq__(self, other):
        if isinstance(self.result, Exception):
            raise self.result
        return self.result

    def __repr__(self):
        return 'E'


class NoBool:
    def __bool__(self):
        raise ZeroDivisionError('bool')


e, bad = E(5, ZeroDivisionError('eq')), E(ZeroDivisionError('hash'), True)
for a, b in ((m, M({'a': 1})), (m, M({'a': 2})), (m, M({'b': 1})), (m, M()), (m, {'a': 1}), (M({'a': 1.0}), m), (M({'a': e}), M({'a': e})), (M({'a': e}), M({'a': E(5, e.result)})), (M({'a': E(1, [])}), M({'a': E(1, 5)})), (M({'a': E(1, 5)}), M({'a': E(1, [])})), (M({'a': E(1, NoBool())}), M({'a': 1})), (m, None)):
    show('equal', lambda: (a == b, a != b))
    show('less', lambda: a <= b)
for f in (lambda: M({e: 1})[E(5, e.result)], lambda: M({e: 1})[e], lambda: M({e: 1}).get(E(5, e.result)), lambda: M({e: 1}).insert(E(5, e.result), 2), lambda: M({e: 1}).remove(E(5, e.result)), lambda: S([e, E(5, e.result)]), lambda: E(5, e.result) in S([e]), lambda: S([e]) == S([E(5, e.result)]), lambda: E(5, e.result) in List([e]), lambda: List([e]) == List([1]), lambda: Queue([e]) == Queue([1]), lambda: M({bad: 1}), lambda: S([bad]), lambda: hash(M({1: bad})), lambda: hash(List([1, bad])), lambda: hash(Queue([1, bad])), lambda: hash(Stack([1, bad]))):
    show('errors', f)

print('--- sets')
OTHERS = [S([2, 3, 4]), S(), S([1, 2, 3]), S([1, 2]), S([1.0, 9]), {2, 3, 4}, {1, 2, 3}, {1, 2, 3, 4}, frozenset([2]), [2, 3], (9,), 'ab', {2: 1}, {2: 1}.keys(), M({1: 1}), M({1: 1}).keys(), 5, None, [[]]]
OPERATORS = ('|', '&', '-', '^', '==', '!=', '<', '<=', '>', '>=')
for o in OTHERS:
    n = f's and {type(o).__name__}'
    for f in ('union', 'intersection', 'difference', 'symmetric_difference', 'update'):
        show(f'{n} {f}', getattr(s, f), o)
    for op in OPERATORS:
        show(f'{n} s {op} o', eval, f's {op} o', {'s': s, 'o': o})
        show(f'{n} o {op} s', eval, f'o {op} s', {'s': s, 'o': o})
show('elements', lambda: tuple(getattr(S(a), f)(S(b)) for a, b in (([1], [1.0]), ([1], [1.0, 2]), ([1, 2], [1.0]), ([1, 2], [1.0, 3])) for f in ('union', 'intersection', 'difference', 'symmetric_difference')))
show('new', S, 1, 2)
show('new', lambda: (S(value=[1]), S(s), S([1]).insert(1.0), S([1]).insert(1.0) == S([1])))
show('remove', lambda: (s.remove(1), s.discard(1), s.discard(9), s.discard(9) is s, s.insert(4), s.insert(1) is s))
show('remove', s.remove, 9)
show('update', lambda: (s.update([7], {8}, (9,)), s.update(), s.update(s)))
show('hash', lambda: (hash(S([1, 2])) == hash(S([2, 1])), hash(S([1])) == hash(S([2])), S([S([1]), S([1])])))

print('--- views')
k, i = M({'a': 1, 'b': 2}).keys(), m.items()
for v in ('a', 5, ('a', 1), ('a', 2), ('b', 1), ('a',), ('a', 1, 2), ['a', 1]):
    show('in', lambda: (v in i, v in m.values()))
show('in', lambda: ([], 1) in i)
for o in ({'a'}, {'a', 'b'}, {'a', 'b', 'c'}, ['a'], {'a': 1}.keys(), M({'a': 1}).keys(), m, S(['a', 'b']), frozenset('abc'), 'ab', 5, [[]]):
    for op in OPERATORS:
        show(f'keys and {type(o).__name__} k {op} o', eval, f'k {op} o', {'k': k, 'o': o})
        show(f'keys and {type(o).__name__} o {op} k', eval, f'o {op} k', {'k': k, 'o': o})
for o in ({('a', 1)}, {('a', 1), ('c', 3)}, [('a', 1)], {'a': 1}.items(), M({'a': 1}).items(), set(), {('a', 1.0)}, {('a', 2)}, 5):
    for op in OPERATORS:
        show(f'items and {type(o).__name__} i {op} o', eval, f'i {op} o', {'i': i, 'o': o})
        show(f'items and {type(o).__name__} o {op} i', eval, f'o {op} i', {'i': i, 'o': o})
show('methods', lambda: (k.union(['a', 'c']), k.intersection(['a', 'c']), k.union(other=[]), i.union([('a', 1)]), i.intersection([('a', 1), 5])))
show('values', lambda: (m.values() == m.values(), m.items() == M(a=1.0).items(), M({1: []}).items() > set()))
show('values', lambda: M({1: []}).items() <= {(1, 2)})
show('values', lambda: ((1, E(1, [])) in M({1: E(1, 5)}).items(), (1, E(1, 5)) in M({1: E(1, [])}).items()))

print('--- lists, queues and stacks')
for c in (List, Queue, Stack):
    for args in ((), (5,), ([1, 2],), (1, 2), ([1], [2]), ('ab',), (None,), (l,), (l, 3), ((1, 2),), ({1: 2},), ({1},), (range(3),), (iter([1, 2]),), (Broken(),)):
        show(f'{c.__name__} of {len(args)} {type(args[0]).__name__ if args else ""}', lambda: (r := c(*args), list(r), len(r)))
    show('names', c, a=1)
    a = c([1, 2, 3])
    for b in (c([1, 2, 3]), c([1, 2]), c([1, 2, 4]), c([3, 2, 1]), c([1.0, 2, 3]), [1, 2, 3], l, q, t):
        show('equal', lambda: (a == b, a != b, hash(a) == hash(b)) if b.__hash__ else a == b)
        show('less', lambda: a < b)
    show('in', lambda: (2 in a, 9 in a))
    show('eq', lambda: (c([E(1, [])]) == c([E(1, 5)]), c([E(1, 5)]) == c([E(1, [])])))
    show('hash', hash, c([1, []]))
show('first', lambda: (l.first, l.rest, List().rest, l.drop_first(), l.push_front(0), l.push_front(other=0), l.__reversed__(), l))
show('first', lambda: List().first)
show('drop_first', List().drop_first)
show('set', setattr, l, 'first', 1)
show('queue', lambda: (q.peek(), q.is_empty(), Queue().is_empty(), q.dequeue(), q.enqueue(4), q.enqueue(value=4), list(q.dequeue().enqueue(9)), Queue([0, 1, 2]).dequeue().enqueue(3) == q, hash(Queue([0, 1, 2]).dequeue().enqueue(3)) == hash(q), q))
show('peek', Queue().peek)
show('dequeue', Queue().dequeue)
show('stack', lambda: (t.peek(), t.pop(), t.push(4), list(t), t.push(other=4).pop() == t, t))
show('peek', Stack().peek)
show('pop', Stack().pop)

print('--- arguments')
for f in (m.insert, m.remove, m.discard, m.get, m.keys, s.insert, s.union, s.remove, l.push_front, l.drop_first, q.enqueue, q.dequeue, t.push, t.pop, M.convert, M.fromkeys, k.union, i.intersection):
    show(f.__qualname__, f, *(1,) * 5)
    show(f.__qualname__, f, bogus=1)
    if f not in (m.keys, l.drop_first, q.dequeue, t.pop):
        show(f.__qualname__, f)
show('keyword', s.update, x=1)
