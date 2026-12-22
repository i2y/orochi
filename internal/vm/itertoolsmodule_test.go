// Tests of itertoolsmodule.go: each program runs with orochi and with
// CPython 3.14, whose output, errors and exit status must be the same.

package vm

import "testing"

// itertoolsPrelude starts each program: the imports and the helpers.
// drain lists the items of an iterator with its errors, its end and what
// comes after the end; Flaky raises once in the middle of its items.
const itertoolsPrelude = `import itertools
import sys
from itertools import (accumulate, batched, chain, combinations,
                       combinations_with_replacement, compress, count, cycle,
                       dropwhile, filterfalse, groupby, islice, pairwise,
                       permutations, product, repeat, starmap, takewhile, tee,
                       zip_longest)


def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!', type(e).__name__ + ':', e)
    else:
        print(label, r)


def drain(it, limit=60):
    # The items of it, its errors and its end, and what comes after the end.
    out = []
    for _ in range(limit):
        try:
            out.append(next(it))
        except StopIteration:
            out.append('<stop>')
            try:
                out.append(next(it))
            except StopIteration:
                out.append('<stop>')
            except Exception as e:
                out.append('<' + type(e).__name__ + ': ' + str(e) + '>')
            break
        except Exception as e:
            out.append('<' + type(e).__name__ + ': ' + str(e) + '>')
    return out


class Flaky:
    # An iterator of items that raises ValueError once, before the item
    # numbered at, and then goes on.
    def __init__(self, items, at):
        self.items = list(items)
        self.at = at
        self.n = 0
        self.raised = False

    def __iter__(self):
        return self

    def __next__(self):
        if self.n == self.at and not self.raised:
            self.raised = True
            raise ValueError('flaky at ' + str(self.n))
        if self.n >= len(self.items):
            raise StopIteration
        v = self.items[self.n]
        self.n += 1
        return v


class Idx:
    def __init__(self, v):
        self.v = v

    def __index__(self):
        return self.v

    def __repr__(self):
        return 'Idx(' + str(self.v) + ')'


class BadBool:
    def __bool__(self):
        raise ZeroDivisionError('bad bool')
`

// TestItertoolsModule checks the module, its types and their slots, flags, sizes and docstrings.
func TestItertoolsModule(t *testing.T) {
	checkSameAsCPython(t, itertoolsPrelude+`print(itertools.__name__)
print(itertools.__doc__)
print(list(vars(itertools)))
names = ['accumulate', 'batched', 'chain', 'combinations',
         'combinations_with_replacement', 'compress', 'count', 'cycle',
         'dropwhile', 'filterfalse', 'groupby', '_grouper', 'islice',
         'pairwise', 'permutations', 'product', 'repeat', 'starmap',
         'takewhile', '_tee', '_tee_dataobject', 'zip_longest']
for name in names:
    t = getattr(itertools, name)
    print(name, t.__name__, t.__qualname__, t.__module__, repr(t), type(t).__name__)
    print('  sizes', t.__basicsize__, t.__itemsize__, t.__weakrefoffset__, t.__dictoffset__)
    # Without Py_TPFLAGS_HEAPTYPE, _Py_TPFLAGS_STATIC_BUILTIN and
    # Py_TPFLAGS_VALID_VERSION_TAG: orochi's types are static.
    print('  flags', hex(t.__flags__ & ~(0x200 | 0x2 | (1 << 19))))
    print('  mro', t.__mro__, t.__base__)
    print('  sig', t.__text_signature__)
    print('  doc', repr(t.__doc__))
    # Without __module__, which CPython's heap types have in their dict, and
    # __getattribute__, whose slot wrapper a static type does not get when
    # it has object's slot (add_operators).
    print('  dict', sorted(k for k in vars(t) if k not in ('__module__', '__getattribute__')))
print(itertools.tee.__name__, itertools.tee.__qualname__, itertools.tee.__module__,
      itertools.tee.__text_signature__, repr(itertools.tee), type(itertools.tee).__name__)
print(repr(itertools.tee.__doc__))
print(itertools.tee.__self__ is itertools)
f = itertools.chain.from_iterable
print(f.__name__, f.__qualname__, f.__text_signature__, repr(f.__doc__), f.__self__)
print(type(vars(itertools.chain)['from_iterable']).__name__,
      type(vars(itertools.chain)['__class_getitem__']).__name__)
print(repr(itertools.chain.__class_getitem__.__doc__), itertools.chain.__class_getitem__.__qualname__)
print(repr(itertools._tee.__copy__.__doc__), itertools._tee.__copy__.__qualname__)
print(repr(itertools.repeat.__length_hint__.__doc__), itertools.repeat.__length_hint__.__qualname__)
for name in ['product', 'combinations', 'combinations_with_replacement', 'permutations']:
    m = getattr(itertools, name).__sizeof__
    print(name, m.__qualname__, repr(m.__doc__), m.__text_signature__)
print(itertools.count.__repr__.__qualname__, itertools.repeat.__repr__.__qualname__)
print(itertools.batched.__new__.__qualname__, itertools.count.__init__ is object.__init__)
print(itertools.count.__next__.__qualname__, itertools.islice.__iter__.__qualname__)
`)
}

// TestItertoolsBatched checks batched.
func TestItertoolsBatched(t *testing.T) {
	checkSameAsCPython(t, itertoolsPrelude+`print(list(batched('ABCDEFG', 3)))
print(list(batched('ABCDEF', 3)))
print(list(batched('', 3)), list(batched([], 1)))
print(list(batched(range(5), 1)))
print(list(batched(range(3), 10)))
print(list(batched(iterable='abcde', n=2)), list(batched('abcde', n=2)))
print(list(batched('abcd', 2, strict=True)))
show('strict short', lambda: list(batched('abcde', 2, strict=True)))
print(drain(batched('abcde', 2, strict=True)))
print(list(batched('abcde', 2, strict=0)), list(batched('abcde', 2, strict=[])))
print(drain(batched('abcde', 2, strict=[0])))
show('strict bad', lambda: batched('ab', 1, strict=BadBool()))
show('n=0', lambda: batched('abc', 0))
show('n=-1', lambda: batched('abc', -1))
show('n=str', lambda: batched('abc', 'x'))
show('n=float', lambda: batched('abc', 2.0))
show('n=None', lambda: batched('abc', None))
show('n=big', lambda: batched('abc', 2**100))
show('n=-big', lambda: batched('abc', -2**100))
show('n=maxsize', lambda: list(batched('abc', sys.maxsize)))
show('n=maxsize//8', lambda: list(batched('abc', sys.maxsize // 8)))
show('n=maxsize//16', lambda: list(batched('abc', sys.maxsize // 16)))
show('n=2**16', lambda: list(batched(range(3), 2**16)))
print(list(batched('abcde', Idx(2))), list(batched('abc', True)))
show('no args', lambda: batched())
show('one arg', lambda: batched('abc'))
show('three pos', lambda: batched('abc', 2, True))
show('bad kw', lambda: batched('abc', 2, foo=1))
show('dup kw', lambda: batched('abc', 2, n=3))
show('not iterable', lambda: batched(5, 2))
show('not iterable n=0', lambda: batched(5, 0))
print(drain(batched(Flaky(range(7), 3), 2)))
print(drain(batched(Flaky(range(7), 0), 2)))
print(drain(batched(Flaky(range(7), 4), 2, strict=True)))
print(drain(batched(Flaky(range(4), 4), 2, strict=True)))


def gen():
    yield 1
    yield 2
    raise KeyError('k')


print(drain(batched(gen(), 3)))
b = batched(iter([1, 2, 3]), 2)
print(type(b).__name__, iter(b) is b, b.__sizeof__())


class B(batched):
    pass


print(type(B('ab', 1)).__name__, list(B('abc', 2)), isinstance(B('a', 1), batched))
show('B bad kw', lambda: B('abc', 2, x=1))
show('B n=0', lambda: B('abc', 0))


# re-entering
class R:
    def __init__(self):
        self.n = 0

    def __iter__(self):
        return self

    def __next__(self):
        self.n += 1
        if self.n == 2:
            return ('inner', next(b, 'end'))
        if self.n > 7:
            raise StopIteration
        return self.n


b = batched(R(), 3)
print(list(b))
`)
}

// TestItertoolsPairwise checks pairwise, with the re-entrant iterators of test_itertools.
func TestItertoolsPairwise(t *testing.T) {
	checkSameAsCPython(t, itertoolsPrelude+`print(list(pairwise('abcde')), list(pairwise('a')), list(pairwise('')))
print(list(pairwise(range(4))), list(pairwise(iter([1, 2]))))
show('kw', lambda: pairwise(iterable='abc'))
show('none', lambda: pairwise())
show('two', lambda: pairwise('a', 'b'))
show('not iterable', lambda: pairwise(1))
print(drain(pairwise(Flaky('abcde', 0))))
print(drain(pairwise(Flaky('abcde', 1))))
print(drain(pairwise(Flaky('abcde', 2))))
print(drain(pairwise(Flaky('abcde', 5))))
p = pairwise('abc')
t1 = next(p)
t2 = next(p)
print(t1, t2, t1 is t2, type(p).__name__, iter(p) is p, p.__sizeof__())


class P(pairwise):
    def __init__(self, *args, **kwargs):
        self.kwargs = kwargs


p = P('abc', x=1)
print(list(p), p.kwargs)


class Q(pairwise):
    pass


show('Q kw', lambda: Q('abc', x=1))
print(list(Q('abc')))


# re-entering (test_itertools.test_pairwise_reenter)
class Reenter:
    count = 0

    def __init__(self, reenter_at):
        self.reenter_at = reenter_at

    def __iter__(self):
        return self

    def __next__(self):
        self.count += 1
        if self.count in self.reenter_at:
            return next(self.it)
        return [self.count]  # new object


def check(reenter_at, n):
    src = Reenter(reenter_at)
    src.it = it = pairwise(src)
    print(sorted(reenter_at), [next(it) for _ in range(n)])


check({1}, 2)
check({2}, 3)
check({3}, 4)
check({1, 2}, 2)
check({1, 3}, 2)
check({1, 4}, 3)
check({2, 3}, 3)


# test_itertools.test_pairwise_reenter2
class Reenter2:
    count = 0

    def __init__(self, maxcount):
        self.maxcount = maxcount

    def __iter__(self):
        return self

    def __next__(self):
        if self.count >= self.maxcount:
            raise StopIteration
        self.count += 1
        if self.count == 1:
            return next(self.it, None)
        return [self.count]  # new object


def check2(maxcount):
    src = Reenter2(maxcount)
    src.it = it = pairwise(src)
    print(maxcount, list(it))


for m in (1, 2, 3, 4):
    check2(m)
`)
}

// TestItertoolsGroupby checks groupby and _grouper.
func TestItertoolsGroupby(t *testing.T) {
	checkSameAsCPython(t, itertoolsPrelude+`print([(k, list(g)) for k, g in groupby('AAAABBBCCDAABBB')])
print([k for k, g in groupby('AAAABBBCCD')])
print([(k, list(g)) for k, g in groupby([1, 2, 3, 4, 5, 6], key=lambda x: x // 3)])
print([(k, list(g)) for k, g in groupby([], key=len)], list(groupby('')))
print([(k, list(g)) for k, g in groupby('aAbB', None)])
print([(k, list(g)) for k, g in groupby(iterable='aab', key=str.upper)])
print([(k, list(g)) for k, g in groupby('aAbB', str.lower)])
# advancing the groupby ends the current group
g = groupby('aaabbbcc')
k1, g1 = next(g)
k2, g2 = next(g)
print(k1, k2, list(g1), list(g2))
g = groupby('aaabbbcc')
k1, g1 = next(g)
print(next(g1), [k for k, _ in g])
print(list(g1))
# an exhausted groupby and its old group
g = groupby('aab')
k, grp = next(g)
rest = list(g)
print(k, [(kk, list(gg)) for kk, gg in rest], list(grp), list(g))
g = groupby('aab')
k, grp = next(g)
print(next(grp))
print(list(g)[0][0], list(grp))
# the group goes on while the groupby is not advanced
g = groupby('aaab')
k, grp = next(g)
print(next(grp), next(grp), next(grp), next(grp, 'end'), next(grp, 'end'))
print(next(g)[0], next(g, 'end'))


# errors of the key function
def badkey(x):
    if x == 'c':
        raise ValueError('bad key ' + repr(x))
    return x


print([k for k, _ in drain(groupby('aabbcc', badkey))[:2]], drain(groupby('aabbcc', badkey))[2:])


class K:
    def __init__(self, v):
        self.v = v

    def __eq__(self, other):
        if self.v == 3 or other.v == 3:
            raise TypeError('cannot compare 3')
        return self.v == other.v

    def __repr__(self):
        return 'K(' + str(self.v) + ')'


r = drain(groupby([K(1), K(1), K(2), K(3), K(4)]), 6)
print([x if isinstance(x, str) else x[0] for x in r])
g = groupby([K(1), K(3)])
k, grp = next(g)
print(drain(grp, 4))
# errors of the iterable
r = drain(groupby(Flaky('aabbc', 3)))
print([x if isinstance(x, str) else x[0] for x in r])
g = groupby(Flaky('aabbc', 1))
k, grp = next(g)
print(k, drain(grp))
r = drain(g)
print([x if isinstance(x, str) else (x[0], list(x[1])) for x in r])
show('no args', lambda: groupby())
show('3 args', lambda: groupby('a', None, 1))
show('bad kw', lambda: groupby('a', keyfunc=None))
show('dup kw', lambda: groupby('a', iterable='b'))
show('not iterable', lambda: groupby(None))
show('key not callable', lambda: list(groupby('ab', 5)))
# _grouper
g = groupby('aab')
k, grp = next(g)
G = type(grp)
print(G.__name__, G.__module__, iter(grp) is grp, grp.__sizeof__(), g.__sizeof__())
show('_grouper bad parent', lambda: G(1, 'a'))
show('_grouper kw', lambda: G(g, tgtkey='a'))
show('_grouper count', lambda: G(g))
show('_grouper none', lambda: G())
grp2 = G(g, 'a')
print(type(grp2).__name__, list(grp2), list(grp))
g = groupby('aab')
grp3 = G(g, 'x')
print(list(grp3), [(kk, list(gg)) for kk, gg in g])
show('subclass _grouper', lambda: type('X', (G,), {}))


class GB(groupby):
    pass


print([(kk, list(gg)) for kk, gg in GB('aabc')], type(next(GB('a'))[1]).__name__)


# a re-entrant __eq__ (gh-143543)
class Key:
    def __init__(self, do_advance):
        self.do_advance = do_advance

    def __eq__(self, other):
        if self.do_advance:
            self.do_advance = False
            next(g)
            return NotImplemented
        return False


def keys():
    yield Key(True)
    yield Key(False)


g = groupby([None, None], keys().send)
r = next(g)
print(type(r[0]).__name__, r[0].do_advance)
r = next(g)
print(type(r[0]).__name__, r[0].do_advance)
show('after', lambda: next(g))


# a group whose iterable re-enters the groupby
class R:
    def __init__(self):
        self.n = 0

    def __iter__(self):
        return self

    def __next__(self):
        self.n += 1
        if self.n == 3:
            k, _ = next(g)
            return ('inner', k)
        if self.n > 6:
            raise StopIteration
        return self.n // 2


g = groupby(R())
print([(kk, list(gg)) for kk, gg in g])
`)
}

// TestItertoolsTee checks tee, _tee and _tee_dataobject.
func TestItertoolsTee(t *testing.T) {
	checkSameAsCPython(t, itertoolsPrelude+`a, b = tee('abc')
print(list(a), list(b))
a, b = tee(range(5))
print(next(a), next(a), next(b), list(a), list(b))
print(tee('abc', 0), [list(x) for x in tee('abc', 1)], [list(x) for x in tee('abc', 3)])
print(len(tee('abc', 5)), type(tee('abc')).__name__, type(tee('abc')[0]).__name__)
show('n=-1', lambda: tee('abc', -1))
show('n=str', lambda: tee('abc', 'x'))
show('n=float', lambda: tee('abc', 1.0))
show('n=big', lambda: tee('abc', 2**100))
show('n=maxsize', lambda: tee('abc', sys.maxsize))
show('n=maxsize//8', lambda: tee('abc', sys.maxsize // 8))
show('n=maxsize//16', lambda: tee('abc', sys.maxsize // 16))
print(len(tee('abc', Idx(3))), len(tee('abc', True)))
show('no args', lambda: tee())
show('3 args', lambda: tee('a', 2, 3))
show('kw', lambda: tee('a', n=2))
show('not iterable', lambda: tee(1))
show('not iterable n=0', lambda: tee(1, 0))
show('not iterable n=-1', lambda: tee(1, -1))
# more than one link of values (LINKCELLS is 57)
a, b, c = tee(range(200), 3)
print(sum(a), list(b)[-3:], next(c), list(c)[100])
a, b = tee(iter(range(130)))
x = [next(a) for _ in range(120)]
print(x[-1], next(b), list(b)[-1], list(a))
a, b = tee(range(57))
print(len(list(a)), len(list(b)))
a, b = tee(range(114))
print(len(list(a)), next(b), len(list(b)))
# copies
a, b = tee('abcdef')
next(a)
c = a.__copy__()
print(type(c).__name__, list(c), list(a), list(b))
a, = tee(iter('xyz'), 1)
c, d = tee(a)
print(type(a) is type(c), list(c), list(d), list(a))
a, b = tee('abc')
next(a)
c, d = tee(a, 2)
print(list(c), list(d), list(a), list(b))
a, b = tee(range(100))
for _ in range(60):
    next(a)
c = a.__copy__()
print(next(c), len(list(c)), next(a), next(b))
t = itertools._tee('hello')
print(type(t).__name__, list(t))
t = itertools._tee(iter('hello'))
u = itertools._tee(t)
print(next(t), list(u), list(t))
show('_tee no args', lambda: itertools._tee())
show('_tee kw', lambda: itertools._tee(iterable='a'))
show('_tee two', lambda: itertools._tee('a', 'b'))
show('_tee not iterable', lambda: itertools._tee(1))
show('_tee subclass', lambda: type('X', (itertools._tee,), {}))
show('copy args', lambda: t.__copy__(1))
# the iterable is read once, as the first copy needs it
log = []


def src():
    for i in range(4):
        log.append(i)
        yield i


a, b = tee(src())
print(next(a), log, next(b), log, list(b), log, list(a))
# errors of the iterable reach the copy that reads it
a, b = tee(Flaky('abcd', 2))
print(drain(a), drain(b))
a, b = tee(Flaky('abcd', 2))
print(next(a), next(a), next(b))
show('err', lambda: next(a))
print(next(b), next(b), drain(b), drain(a))


def gen():
    yield 1
    raise KeyError('k')


a, b = tee(gen())
print(drain(a), drain(b))


# re-entering (test_itertools.test_tee_reenter)
class I:
    first = True

    def __iter__(self):
        return self

    def __next__(self):
        first = self.first
        self.first = False
        if first:
            return next(b)


a, b = tee(I())
show('reenter', lambda: next(a))
print(next(a), next(b))
# weak references
import _weakref
a, b = tee('ab')
r = _weakref.ref(a)
print(r() is a, _weakref.getweakrefcount(a), _weakref.getweakrefcount(b), a.__sizeof__())
show('weakref count', lambda: _weakref.ref(count()))
# _tee_dataobject
TD = itertools._tee_dataobject
print(TD.__name__, type(TD).__name__)
d = TD(iter('abc'), [], None)
print(type(d).__name__, d.__sizeof__())
d = TD(iter('abc'), [1, 2], None)
show('td values tuple', lambda: TD(iter('a'), (1,), None))
show('td values none', lambda: TD(iter('a'), None, None))
show('td too many', lambda: TD(iter('a'), list(range(58)), None))
show('td next not full', lambda: TD(iter('a'), [1], TD(iter(''), [], None)))
show('td next bad', lambda: TD(iter('a'), list(range(57)), 5))
print(type(TD(iter('a'), list(range(57)), None)).__name__,
      type(TD(iter('a'), list(range(57)), TD(iter('b'), [], None))).__name__)
show('td no args', lambda: TD())
show('td 4 args', lambda: TD(1, [], None, 4))
show('td kw', lambda: TD(iter('a'), [], next=None))
show('td iter', lambda: iter(TD(iter('a'), [], None)))
show('td subclass', lambda: type('X', (TD,), {}))
show('td not an iterator', lambda: type(TD(5, [], None)).__name__)
`)
}

// TestItertoolsCycleDropwhileTakewhile checks cycle, dropwhile and takewhile.
func TestItertoolsCycleDropwhileTakewhile(t *testing.T) {
	checkSameAsCPython(t, itertoolsPrelude+`print(list(islice(cycle('abc'), 10)))
print(list(cycle('')), list(cycle([])), list(islice(cycle(iter([1])), 3)))
print(drain(cycle(Flaky('abc', 1)), 8))
print(drain(cycle(Flaky('ab', 2)), 6))
print(drain(cycle(Flaky('ab', 0)), 6))


def gen():
    yield 1
    raise KeyError('k')


print(drain(cycle(gen()), 5))
l = [1, 2]
c = cycle(l)
print(next(c))
l.append(3)
print([next(c) for _ in range(6)])
l.append(4)
print([next(c) for _ in range(6)])


class R:
    def __init__(self):
        self.n = 0

    def __iter__(self):
        return self

    def __next__(self):
        self.n += 1
        if self.n == 2:
            return ('inner', next(c))
        if self.n > 4:
            raise StopIteration
        return self.n


c = cycle(R())
print([next(c) for _ in range(8)])
show('cycle none', lambda: cycle())
show('cycle 2', lambda: cycle('a', 'b'))
show('cycle kw', lambda: cycle(iterable='a'))
show('cycle not iterable', lambda: cycle(5))
c = cycle('ab')
print(type(c).__name__, iter(c) is c, c.__sizeof__())


class C(cycle):
    def __init__(self, iterable, extra=None):
        self.extra = extra


c = C('xy', extra=5)
print([next(c) for _ in range(3)], c.extra)

print(list(dropwhile(lambda x: x < 5, [1, 4, 6, 4, 1])))
print(list(takewhile(lambda x: x < 5, [1, 4, 6, 4, 1])))
print(list(dropwhile(bool, [])), list(takewhile(bool, [])))
print(list(dropwhile(lambda x: True, 'abc')), list(takewhile(lambda x: True, 'abc')))
print(list(dropwhile(lambda x: False, 'abc')), list(takewhile(lambda x: False, 'abc')))
calls = []


def pred(x):
    calls.append(x)
    return x < 3


print(list(dropwhile(pred, range(6))), calls)
calls.clear()
it = iter(range(6))
tw = takewhile(pred, it)
print(list(tw), calls, next(it), list(tw), calls)


def badpred(x):
    if x == 2:
        raise ValueError('bad pred')
    return True


print(drain(dropwhile(badpred, range(4))))
print(drain(takewhile(badpred, range(4))))
print(drain(dropwhile(lambda x: BadBool() if x == 1 else True, range(4))))
print(drain(takewhile(lambda x: BadBool() if x == 1 else True, range(4))))
print(drain(dropwhile(lambda x: x < 1, Flaky(range(5), 2))))
print(drain(dropwhile(lambda x: x < 3, Flaky(range(5), 1))))
print(drain(takewhile(lambda x: x < 4, Flaky(range(6), 2))))


# re-entering predicates
def p2(x):
    if x == 1:
        print('inner', next(dw))
    return x < 3


dw = dropwhile(p2, range(6))
print(list(dw))


def p3(x):
    if x == 1:
        print('inner', next(tw))
    return x < 4


tw = takewhile(p3, range(6))
print(list(tw))


def p4(x):
    if x == 1:
        print('inner', list(tw))
    return x < 4


tw = takewhile(p4, range(6))
print(list(tw))
show('dw none', lambda: dropwhile())
show('dw 1', lambda: dropwhile(bool))
show('dw kw', lambda: dropwhile(bool, iterable=[]))
show('dw not iterable', lambda: dropwhile(bool, 1))
show('dw not callable', lambda: list(dropwhile(1, [1])))
show('tw none', lambda: takewhile())
show('tw 3', lambda: takewhile(bool, [], []))
show('tw kw', lambda: takewhile(predicate=bool, iterable=[]))
show('tw not iterable', lambda: takewhile(bool, None))
show('tw not callable', lambda: list(takewhile(1, [1])))
print(dropwhile(bool, []).__sizeof__(), takewhile(bool, []).__sizeof__())


class DW(dropwhile):
    pass


class TW(takewhile):
    pass


print(list(DW(lambda x: x < 2, range(4))), list(TW(lambda x: x < 2, range(4))))
`)
}

// TestItertoolsIslice checks islice and the messages of its arguments.
func TestItertoolsIslice(t *testing.T) {
	checkSameAsCPython(t, itertoolsPrelude+`print(list(islice('ABCDEFG', 2)))
print(list(islice('ABCDEFG', 2, 4)))
print(list(islice('ABCDEFG', 2, None)))
print(list(islice('ABCDEFG', 0, None, 2)))
print(list(islice('ABCDEFG', None)), list(islice('ABCDEFG', None, None)),
      list(islice('ABCDEFG', None, None, None)))
print(list(islice('ABCDEFG', 1, 6, 3)), list(islice('ABCDEFG', 10, 20)), list(islice('ABCDEFG', 3, 2)))
print(list(islice(count(), 3, 10, 2)), list(islice(repeat(1), 3)))
print(list(islice('abc', 0)), list(islice('abc', 0, 0)), list(islice('', 5)))
print(list(islice('abcdef', True, 5, True)), list(islice('abcdef', Idx(1), Idx(5), Idx(2))))
print(list(islice(range(10), sys.maxsize)), list(islice(range(10), 0, sys.maxsize, sys.maxsize)))
print(list(islice(range(10), 0, None, sys.maxsize)), list(islice(range(10), 5, None, sys.maxsize)))
print(list(islice(range(10), 3, None, sys.maxsize - 1)))
print(list(islice(range(10), 8, sys.maxsize, sys.maxsize)))
print(list(islice(range(10), 2, 9, sys.maxsize)))
# argument errors
for args in [(-1,), (-5,), ('x',), (2.0,), (2**100,), (-2**100,), (Idx(-1),), (Idx(-2),),
             (-1, 3), (1, -1), (1, -2), ('x', 3), (1, 'x'), (2**100, 3), (1, 2**100),
             (None, -1), (-1, None), (-2, None), (None, 'x'), ('x', None),
             (0, 3, 0), (0, 3, -1), (0, 3, 'x'), (0, 3, 2**100), (0, 3, 1.5),
             (0, None, -2**100), (-1, 3, 0), (1, -3, 0), (1, 3, None), (1, -1, 0)]:
    show('islice' + repr(args), lambda: list(islice('abcdef', *args)))
show('islice none', lambda: islice())
show('islice 1', lambda: islice('abc'))
show('islice 5', lambda: islice('abc', 1, 2, 3, 4))
show('islice kw', lambda: islice('abc', stop=2))
show('islice not iterable', lambda: islice(None, 2))
show('islice not iterable bad', lambda: islice(None, -2))
# what is read from the iterable
it = iter(range(10))
print(list(islice(it, 3)), next(it))
it = iter(range(10))
print(list(islice(it, 1, 4)), next(it))
it = iter(range(10))
print(list(islice(it, 1, 7, 3)), next(it))
it = iter(range(10))
s = islice(it, 2, 5)
print(next(s), next(it), list(s), next(it))
it = iter(range(10))
print(list(islice(it, 4, 4)), next(it))
it = iter(range(10))
s = islice(it, 0)
print(list(s), next(it), list(s))
# errors of the iterable
print(drain(islice(Flaky(range(8), 1), 1, 6, 2)))
print(drain(islice(Flaky(range(8), 3), 1, 6, 2)))
print(drain(islice(Flaky(range(8), 0), 0, None)))
print(drain(islice(Flaky(range(8), 2), 1, None)))


# re-entering
class R:
    def __init__(self):
        self.n = 0

    def __iter__(self):
        return self

    def __next__(self):
        self.n += 1
        if self.n == 2:
            return ('inner', next(s, 'end'))
        if self.n > 9:
            raise StopIteration
        return self.n


s = islice(R(), 0, 8, 2)
print(list(s))
s = islice(R(), 1, None)
print(list(s))
s = islice('abc', 2)
print(type(s).__name__, iter(s) is s, s.__sizeof__())


class S(islice):
    pass


print(list(S('abcdef', 1, None, 2)), type(S('a', 1)).__name__)
show('S kw', lambda: S('abc', stop=1))
`)
}

// TestItertoolsStarmapChain checks starmap and chain.
func TestItertoolsStarmapChain(t *testing.T) {
	checkSameAsCPython(t, itertoolsPrelude+`print(list(starmap(pow, [(2, 5), (3, 2), (10, 3)])))
print(list(starmap(lambda *a: a, [[1, 2], (3,), 'ab', range(2), ()])))
print(list(starmap(pow, [])))
print(drain(starmap(pow, [(2, 3), 5, (2, 2)])))
print(drain(starmap(lambda x: 1 / x, [(1,), (0,), (2,)])))
print(drain(starmap(pow, Flaky([(2, 1), (2, 2), (2, 3)], 1))))
print(drain(starmap(lambda *a: a, [Flaky('ab', 1), 'c'])))


class Seq:
    def __len__(self):
        return 2

    def __getitem__(self, i):
        if i >= 2:
            raise IndexError(i)
        return i + 10


print(list(starmap(lambda a, b: a * b, [Seq()])))
show('sm none', lambda: starmap())
show('sm 1', lambda: starmap(pow))
show('sm kw', lambda: starmap(pow, iterable=[]))
show('sm not iterable', lambda: starmap(pow, 1))
show('sm not callable', lambda: list(starmap(1, [()])))
show('sm args', lambda: list(starmap(lambda a, b: a, [(1, 2, 3)])))
print(starmap(pow, []).__sizeof__())


class SM(starmap):
    pass


print(list(SM(max, [(1, 5), (7, 2)])))


# re-entering
class R:
    def __init__(self):
        self.n = 0

    def __iter__(self):
        return self

    def __next__(self):
        self.n += 1
        if self.n == 2:
            return ('inner', next(sm, 'end'))
        if self.n > 4:
            raise StopIteration
        return (self.n,)


sm = starmap(lambda *a: a, R())
print(list(sm))

print(list(chain('abc', 'def')), list(chain('abc')), list(chain('')), list(chain()))
print(list(chain([1, 2], (), [3], range(2))))
print(list(chain.from_iterable(['abc', 'def'])), list(chain.from_iterable([])))
print(list(islice(chain.from_iterable(repeat(range(3))), 7)))
print(drain(chain('ab', 1, 'c')))
print(drain(chain.from_iterable(['ab', None, 'c'])))
print(drain(chain('ab', Flaky('cd', 1), 'e')))


def gen():
    yield 'x'
    raise KeyError('k')


print(drain(chain.from_iterable(gen())))
print(drain(chain(gen(), 'y')))
show('chain kw', lambda: chain('a', b='c'))
show('fi none', lambda: chain.from_iterable())
show('fi 2', lambda: chain.from_iterable('a', 'b'))
show('fi kw', lambda: chain.from_iterable(iterable='a'))
show('fi not iterable', lambda: chain.from_iterable(1))
print(chain[int], chain[int, str], type(chain[int]).__name__, chain[int].__origin__ is chain)
print(list(chain[int]('ab', 'c')))


class C(chain):
    pass


c = C.from_iterable(['ab'])
print(type(c).__name__, list(c), list(C('a', 'b')), C[int])
show('C kw', lambda: C('a', x=1))


class D(chain):
    def __init__(self, *args, **kwargs):
        self.kw = kwargs


d = D('ab', x=1)
print(list(d), d.kw, type(D.from_iterable([])).__name__)


# re-entering
class Src:
    def __init__(self):
        self.n = 0

    def __iter__(self):
        return self

    def __next__(self):
        self.n += 1
        if self.n == 2:
            return [('inner', next(c, 'end'))]
        if self.n > 4:
            raise StopIteration
        return [self.n]


c = chain.from_iterable(Src())
print(list(c))
c = chain('ab')
print(type(c).__name__, iter(c) is c, c.__sizeof__())
`)
}

// TestItertoolsCombinatorics checks product, combinations, combinations_with_replacement and permutations.
func TestItertoolsCombinatorics(t *testing.T) {
	checkSameAsCPython(t, itertoolsPrelude+`print(list(product('ab', range(3))))
print(list(product((0, 1), (0, 1), (0, 1))))
print(list(product()), list(product(repeat=0)), list(product('abc', repeat=0)),
      list(product('ab', [], repeat=0)))
print(list(product('ab', repeat=2)), list(product('ab', 'c', repeat=2)))
print(list(product('ab', [])), list(product([], 'ab')), list(product([], repeat=2)))
print(list(product(repeat=3)), list(product('a', repeat=1)), list(product('ab', repeat=True)))
p = product('ab', 'cd')
print(next(p), p.__sizeof__(), product().__sizeof__(), product('a', repeat=3).__sizeof__(),
      product('ab', repeat=0).__sizeof__())
show('repeat -1', lambda: product('ab', repeat=-1))
show('repeat str', lambda: product('ab', repeat='x'))
show('repeat float', lambda: product('ab', repeat=1.0))
show('repeat big', lambda: product('ab', repeat=2**100))
show('repeat maxsize', lambda: product('ab', repeat=sys.maxsize))
show('repeat 2**60', lambda: product('a', repeat=2**60))
show('repeat 2**59', lambda: product('a', repeat=2**59))
show('repeat maxsize no args', lambda: list(product(repeat=sys.maxsize)))
show('repeat 16 args', lambda: product(*(['a'] * 16), repeat=2**56))
show('repeat 15 args', lambda: product(*(['a'] * 15), repeat=2**56))
show('bad kw', lambda: product('ab', foo=1))
show('two kw', lambda: product('ab', repeat=1, foo=1))
show('not iterable', lambda: product('ab', 1))
show('error in iterable', lambda: product('ab', Flaky('cd', 1)))
p = product('ab', 'cd')
first = next(p)
second = next(p)
print(first, second, first is second, list(p), list(p))
print(len(list(product(range(3), repeat=4))), list(product(range(2), 'xy', [None]))[-1])


class PR(product):
    pass


print(list(PR('ab', repeat=2))[:3], type(PR()).__name__)

print(list(combinations('ABCD', 2)), list(combinations(range(4), 3)))
print(list(combinations('abc', 0)), list(combinations('', 0)), list(combinations('abc', 4)),
      list(combinations('', 1)), list(combinations('abc', 3)))
print(list(combinations(iterable='abc', r=2)), list(combinations('abc', r=3)),
      list(combinations('abc', True)), list(combinations('abcd', Idx(3))))
c = combinations('abcd', 2)
print(next(c), c.__sizeof__(), combinations('abc', 0).__sizeof__(), combinations('ab', 5).__sizeof__())
show('r -1', lambda: combinations('abc', -1))
show('r str', lambda: combinations('abc', 'x'))
show('r none', lambda: combinations('abc', None))
show('r big', lambda: combinations('abc', 2**100))
show('r maxsize', lambda: combinations('abc', sys.maxsize))
show('r maxsize//8', lambda: combinations('abc', sys.maxsize // 8))
show('r maxsize//16', lambda: combinations('abc', sys.maxsize // 16))
show('no r', lambda: combinations('abc'))
show('no args', lambda: combinations())
show('3 args', lambda: combinations('abc', 1, 2))
show('bad kw', lambda: combinations('abc', 1, x=2))
show('dup kw', lambda: combinations('abc', 1, r=2))
show('not iterable', lambda: combinations(1, 2))
show('not iterable r -1', lambda: combinations(1, -1))
show('iter error', lambda: combinations(Flaky('abc', 1), 2))
c = combinations('abc', 2)
first = next(c)
print(first, next(c), first, list(c), list(c))
print(len(list(combinations(range(10), 4))), list(combinations(range(6), 5))[-1])

print(list(combinations_with_replacement('ABC', 2)), list(combinations_with_replacement(range(3), 3)))
print(list(combinations_with_replacement('abc', 0)), list(combinations_with_replacement('', 0)),
      list(combinations_with_replacement('', 2)), list(combinations_with_replacement('a', 3)))
print(list(combinations_with_replacement(iterable='ab', r=2)), list(combinations_with_replacement('ab', True)))
c = combinations_with_replacement('abc', 2)
print(next(c), c.__sizeof__(), combinations_with_replacement('', 3).__sizeof__())
show('cwr r -1', lambda: combinations_with_replacement('abc', -1))
show('cwr r str', lambda: combinations_with_replacement('abc', 'x'))
show('cwr r big', lambda: combinations_with_replacement('abc', 2**100))
show('cwr r maxsize', lambda: combinations_with_replacement('abc', sys.maxsize))
show('cwr r maxsize//16', lambda: combinations_with_replacement('abc', sys.maxsize // 16))
show('cwr no r', lambda: combinations_with_replacement('abc'))
show('cwr bad kw', lambda: combinations_with_replacement('abc', s=2))
show('cwr not iterable', lambda: combinations_with_replacement(1, 2))
show('cwr not iterable r -1', lambda: combinations_with_replacement(1, -1))
c = combinations_with_replacement('ab', 2)
first = next(c)
print(first, next(c), first, list(c), list(c))
print(len(list(combinations_with_replacement(range(5), 3))))

print(list(permutations('ABC')), list(permutations(range(3), 2)))
print(list(permutations('abc', 0)), list(permutations('')), list(permutations('', 0)),
      list(permutations('', 1)), list(permutations('ab', 3)))
print(list(permutations('abc', None)), list(permutations(iterable='ab', r=1)), list(permutations('abc', True)))
p = permutations('abcd', 2)
print(next(p), p.__sizeof__(), permutations('').__sizeof__(), permutations('abc', 5).__sizeof__(),
      permutations('abc').__sizeof__())
show('perm r -1', lambda: permutations('abc', -1))
show('perm r str', lambda: permutations('abc', 'x'))
show('perm r float', lambda: permutations('abc', 1.0))
show('perm r index', lambda: permutations('abc', Idx(1)))
show('perm r big', lambda: permutations('abc', 2**100))
show('perm r -big', lambda: permutations('abc', -2**100))
show('perm r maxsize', lambda: permutations('abc', sys.maxsize))
show('perm r maxsize//16', lambda: permutations('abc', sys.maxsize // 16))
show('perm no args', lambda: permutations())
show('perm 3 args', lambda: permutations('abc', 1, 2))
show('perm bad kw', lambda: permutations('abc', s=2))
show('perm not iterable', lambda: permutations(1))
show('perm not iterable r', lambda: permutations(1, 'x'))
p = permutations('abc', 2)
first = next(p)
print(first, next(p), first, list(p), list(p))
print(len(list(permutations(range(5)))), list(permutations(range(4)))[::5])
print(list(permutations(range(3), 3))[-1], len(list(permutations(range(6), 2))))


class PE(permutations):
    pass


print(list(PE('ab')), type(PE('')).__name__)
`)
}

// TestItertoolsAccumulateCompressFilterfalse checks accumulate, compress and filterfalse.
func TestItertoolsAccumulateCompressFilterfalse(t *testing.T) {
	checkSameAsCPython(t, itertoolsPrelude+`print(list(accumulate([1, 2, 3, 4, 5])), list(accumulate([])), list(accumulate([7])))
print(list(accumulate([1, 2, 3], lambda a, b: a * b)), list(accumulate([1, 2, 3], func=lambda a, b: a - b)))
print(list(accumulate('abc')), list(accumulate([[1], [2], [3]])))
print(list(accumulate([1, 2, 3], initial=100)), list(accumulate([], initial=100)),
      list(accumulate([1, 2], None, initial=None)))
print(list(accumulate([1, 2, 3], max)), list(accumulate([3, 1, 4, 1, 5], min, initial=2)))
print(list(accumulate(iterable=[1, 2], func=None, initial=0)), list(accumulate([1.5, 2], initial=1)))
print(drain(accumulate([1, 2, 'x', 4])))
print(drain(accumulate([1, 'x', 4], initial=None)))
print(drain(accumulate(['a', 1], initial='')))
print(drain(accumulate(Flaky([1, 2, 3, 4], 2))))
print(drain(accumulate(Flaky([1, 2, 3, 4], 0), initial=10)))
print(drain(accumulate([1, 2, 3], lambda a, b: a / (b - 2))))
show('acc none', lambda: accumulate())
show('acc 3 pos', lambda: accumulate([1], None, 0))
show('acc bad kw', lambda: accumulate([1], foo=1))
show('acc dup kw', lambda: accumulate([1], iterable=[2]))
show('acc not iterable', lambda: accumulate(1))
show('acc not callable', lambda: list(accumulate([1, 2], 5)))


def f(a, b):
    if b == 2:
        print('inner', next(acc))
    return a + b


acc = accumulate([1, 2, 3, 4], f)
print(list(acc))
print(accumulate([]).__sizeof__())


class AC(accumulate):
    pass


print(list(AC([1, 2, 3], initial=5)))

print(list(compress('ABCDEF', [1, 0, 1, 0, 1, 1])), list(compress('ABC', [0, 0, 0])))
print(list(compress('ABCDEF', [1, 1])), list(compress('AB', [1, 1, 1, 1])), list(compress('', [])))
print(list(compress(data='abc', selectors=[0, 1, 1])), list(compress('abc', selectors=[1, 0, 1])))
print(list(compress(range(10), cycle([1, 0]))))
print(drain(compress('abc', [1, BadBool(), 1])))
print(drain(compress(Flaky('abcd', 2), [1, 1, 1, 1, 1])))
print(drain(compress('abcd', Flaky([1, 1, 1, 1], 1))))
log = []


def g(name, n):
    for i in range(n):
        log.append((name, i))
        yield i


print(list(compress(g('d', 3), g('s', 2))), log)
log.clear()
print(list(compress(g('d', 2), g('s', 3))), log)
show('cmp none', lambda: compress())
show('cmp 1', lambda: compress('abc'))
show('cmp 3', lambda: compress('abc', [], []))
show('cmp bad kw', lambda: compress('abc', foo=1))
show('cmp not iterable', lambda: compress(1, []))
show('cmp not iterable 2', lambda: compress([], 1))
print(compress('', '').__sizeof__())

print(list(filterfalse(lambda x: x % 2, range(10))), list(filterfalse(None, [0, 1, '', 'a', [], [0], None])))
print(list(filterfalse(bool, [0, 1, '', 'a'])), list(filterfalse(None, [])))


def badf(x):
    if x == 2:
        raise ValueError('bad ' + str(x))
    return x > 3


print(drain(filterfalse(badf, range(6))))
print(drain(filterfalse(None, [0, BadBool(), 0])))
print(drain(filterfalse(bool, [0, BadBool(), 0])))
print(drain(filterfalse(lambda x: BadBool() if x == 1 else False, range(3))))
print(drain(filterfalse(None, Flaky([0, 0, 1, 0], 1))))
show('ff none', lambda: filterfalse())
show('ff kw', lambda: filterfalse(None, iterable=[]))
show('ff not iterable', lambda: filterfalse(None, 1))
show('ff not callable', lambda: list(filterfalse(1, [1])))
print(filterfalse(None, []).__sizeof__())


class FF(filterfalse):
    pass


print(list(FF(None, [0, 1, 0])))
`)
}

// TestItertoolsCount checks count, its fast and slow modes and its repr.
func TestItertoolsCount(t *testing.T) {
	checkSameAsCPython(t, itertoolsPrelude+`def take(it, n):
    return [next(it) for _ in range(n)]


for args in [(), (5,), (-3,), (2.5,), (1, 2), (1, 1), (1, 1.0), (1.0, 1), (0, -1), (0, 0),
             (1j,), (1, 1j), (True,), (1, True), (False, True), (3, 2**100), (2**100,),
             (-2**100, 5), (0.5, 0.25), (10, -2.5), (0, 2), (0.0,), (-0.0, -1)]:
    c = count(*args)
    print(args, repr(c), take(c, 3), repr(c))
print(repr(count(start=3, step=2)), repr(count(step=2)), repr(count(start=7)), repr(count(step=1)),
      repr(count(step=1.0)))
c = count(sys.maxsize - 2)
print(repr(c))
for _ in range(5):
    print(next(c), repr(c))
c = count(sys.maxsize)
print(repr(c), next(c), repr(c), next(c), repr(c))
c = count(-sys.maxsize - 1)
print(repr(c), take(c, 2), repr(c))
c = count(-sys.maxsize - 2)
print(repr(c), take(c, 2), repr(c))
c = count(sys.maxsize, -1)
print(repr(c), take(c, 2), repr(c))
c = count(sys.maxsize - 1, 1)
print(repr(c), take(c, 3), repr(c))


class I(int):
    def __repr__(self):
        return 'I(' + int.__repr__(self) + ')'


c = count(I(5))
print(repr(c), take(c, 2), [type(x).__name__ for x in take(c, 2)])
c = count(I(5), 2)
print(repr(c), take(c, 2), repr(c))
c = count(0, I(1))
print(repr(c), take(c, 2), repr(c))
c = count(2.0, I(1))
print(repr(c), take(c, 2))
c = count(2.0, I(2))
print(repr(c), take(c, 2))


class Frac:
    def __init__(self, n, d):
        self.n = n
        self.d = d

    def __add__(self, other):
        if isinstance(other, Frac):
            return Frac(self.n * other.d + other.n * self.d, self.d * other.d)
        if isinstance(other, int):
            return Frac(self.n + other * self.d, self.d)
        return NotImplemented

    def __radd__(self, other):
        return self.__add__(other)

    def __float__(self):
        return self.n / self.d

    def __repr__(self):
        return 'Frac(' + str(self.n) + ', ' + str(self.d) + ')'


c = count(Frac(1, 2), Frac(1, 3))
print(repr(c), take(c, 3), repr(c))
c = count(1, Frac(1, 2))
print(repr(c), take(c, 3), repr(c))
c = count(Frac(1, 2))
print(repr(c), take(c, 3), repr(c))


class NoAdd:
    def __index__(self):
        return 1

    def __repr__(self):
        return 'NoAdd()'


c = count(NoAdd())
show('noadd', lambda: next(c))
print(repr(c))
c = count(0, NoAdd())
show('noadd step', lambda: take(c, 2))
print(repr(c))


class BadRepr:
    def __float__(self):
        return 0.0

    def __repr__(self):
        raise ValueError('bad repr')


show('bad repr', lambda: repr(count(BadRepr())))
show('bad repr step', lambda: repr(count(0, BadRepr())))
show('count str', lambda: count('a'))
show('count step str', lambda: count(1, 'b'))
show('count none', lambda: count(None))
show('count step none', lambda: count(0, None))
show('count list', lambda: count([]))
show('count 3', lambda: count(1, 2, 3))
show('count bad kw', lambda: count(stop=3))
show('count dup', lambda: count(1, start=2))


class MyCount(count):
    pass


print(repr(MyCount()), repr(MyCount(2.5, 0.5)), take(MyCount(3), 2), repr(MyCount(sys.maxsize + 1)))
c = count()
print(c.__sizeof__(), type(c).__name__, iter(c) is c)
`)
}

// TestItertoolsRepeatZipLongest checks repeat and zip_longest.
func TestItertoolsRepeatZipLongest(t *testing.T) {
	checkSameAsCPython(t, itertoolsPrelude+`print(list(repeat('a', 3)), list(repeat('a', 0)), list(repeat('a', -1)), list(islice(repeat(None), 3)))
for r in [repeat('a'), repeat('a', 3), repeat('a', 0), repeat('a', -1), repeat('a', times=-5),
          repeat([1, 2], 2), repeat(None, sys.maxsize), repeat(object=1.5, times=True),
          repeat(times=2, object='x'), repeat('a', -sys.maxsize - 1), repeat(repeat(1, 2), 3)]:
    print(repr(r))
r = repeat('x', 3)
print(r.__length_hint__(), next(r), r.__length_hint__(), list(r), r.__length_hint__(), repr(r))
show('hint inf', lambda: repeat('x').__length_hint__())
print(repeat('x', -3).__length_hint__(), repeat('x', Idx(4)).__length_hint__())
show('rep none', lambda: repeat())
show('rep 3', lambda: repeat(1, 2, 3))
show('rep float', lambda: repeat(1, 2.0))
show('rep str', lambda: repeat(1, 'x'))
show('rep big', lambda: repeat(1, 2**100))
show('rep -big', lambda: repeat(1, -2**100))
show('rep bad kw', lambda: repeat(1, foo=2))
show('rep dup', lambda: repeat(1, object=2))
show('rep none times', lambda: repeat(1, None))
show('rep times only', lambda: repeat(times=1))


class BadRepr:
    def __repr__(self):
        raise ValueError('bad repr')


show('bad repr', lambda: repr(repeat(BadRepr())))
print(repeat(1).__sizeof__(), type(repeat(1)).__name__)


class MyRepeat(repeat):
    pass


print(repr(MyRepeat('z', 2)), list(MyRepeat('z', 2)), repr(MyRepeat('z')))
r = repeat([], 2)
a = next(r)
b = next(r)
print(a is b, next(r, 'end'), r.__length_hint__())

print(list(zip_longest('ABCD', 'xy', fillvalue='-')), list(zip_longest('ab', 'xyz')))
print(list(zip_longest()), list(zip_longest('abc')), list(zip_longest('', '')), list(zip_longest('a', '', [])))
print(list(zip_longest('ab', [1, 2, 3], fillvalue=None)), list(zip_longest(fillvalue=5)))
print(list(zip_longest(*['ab', 'c'], **{'fillvalue': 0})))
show('zl bad kw', lambda: zip_longest('ab', foo=1))
show('zl two kw', lambda: zip_longest('ab', fillvalue=1, foo=2))
show('zl not iterable', lambda: zip_longest('ab', 1))
print(drain(zip_longest('abc', Flaky('xyz', 1))))
print(drain(zip_longest('a', Flaky('xyz', 2))))
print(drain(zip_longest(Flaky('ab', 0), 'xyz')))


class Counted:
    def __init__(self, n):
        self.n = n
        self.calls = 0

    def __iter__(self):
        return self

    def __next__(self):
        self.calls += 1
        if self.n == 0:
            raise StopIteration
        self.n -= 1
        return self.n


a, b = Counted(1), Counted(3)
print(list(zip_longest(a, b)), a.calls, b.calls)
z = zip_longest('ab', 'c')
t1 = next(z)
t2 = next(z)
print(t1, t2, t1 is t2, list(z), list(z))


class R:
    def __init__(self):
        self.n = 0

    def __iter__(self):
        return self

    def __next__(self):
        self.n += 1
        if self.n == 2:
            return ('inner', next(z, 'end'))
        if self.n > 4:
            raise StopIteration
        return self.n


z = zip_longest(R(), 'abcdef')
print(list(z))
print(zip_longest().__sizeof__(), type(zip_longest()).__name__)


class Z(zip_longest):
    pass


print(list(Z('ab', 'c', fillvalue=0)))
`)
}

// TestItertoolsGroupbyReentrant runs a groupby whose keys take items of it
// through a group in their __eq__, which leaves no current key: the groupby
// goes on with the next item. CPython crashes.
func TestItertoolsGroupbyReentrant(t *testing.T) {
	checkChildProgram(t, `
from itertools import groupby
class E:
    armed = None
    def __init__(self, v): self.v = v
    def __repr__(self): return 'E%d' % self.v
    def __eq__(self, other):
        g, E.armed = E.armed, None
        if g:
            key, group = next(g)
            print('in', key, next(group))
            return False
        return self.v == other.v
for vs in [1, 2, 3, 4], [1, 2, 3, 3, 1], [1, 2], [1, 2, 1, 1]:
    g = groupby(map(E, vs))
    next(g)
    E.armed = g
    try:
        key, group = next(g)
        print(key, list(group), [(k, list(h)) for k, h in g])
    except StopIteration: print('end')
`, `in E2 E2
E3 [E3] [(E4, [E4])]
in E2 E2
E3 [E3, E3] [(E1, [E1])]
in E2 E2
end
in E2 E2
E1 [E1, E1] []
`)
}

// TestItertoolsZipLongestReentrant runs a zip_longest from the __next__ of
// one of its iterators, which ends both calls. CPython counts the end twice
// and returns tuples of the fill value without end.
func TestItertoolsZipLongestReentrant(t *testing.T) {
	stdout, stderr, _ := runOrochi(`
from itertools import islice, zip_longest
class I:
    armed = None
    def __init__(self, n, error=None): self.n, self.error = n, error
    def __iter__(self): return self
    def __next__(self):
        z, I.armed = I.armed, I.armed if self.n else None
        if z and not self.n:
            try: print('in', next(z, None))
            except ValueError as e: print('in', e)
            if self.error: raise StopIteration
        self.n -= 1
        if self.n < 0: raise self.error or StopIteration
        return self.n
for args in (I(0),), (I(3), I(0), I(5)), (I(0), I(2)), (I(0), I(0)), (I(2), I(0, ValueError('v'))):
    z = zip_longest(*args, fillvalue='-')
    I.armed = z
    print(list(islice(z, 9)), next(z, 'end'))
`)
	// The last one: the error of the inner call ended the iterator.
	want := `in None
[] end
in (1, '-', 4)
[(2, '-', 3), (0, '-', 2), ('-', '-', 1), ('-', '-', 0)] end
in ('-', 1)
[('-', 0)] end
in None
[] end
in v
[] end
`
	if stdout != want || stderr != "" {
		t.Errorf("got:\n%s%s", stdout, stderr)
	}
}
