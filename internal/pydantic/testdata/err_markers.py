# PydanticUndefined, Some and ArgsKwargs.
import copy
import gc
import pickle

from pydantic_core import ArgsKwargs, PydanticUndefined, PydanticUndefinedType, Some


def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, '!!', type(e).__name__, ascii(str(e)))
    else:
        print(label, '->', ascii(r) if isinstance(r, str) else r)


print('--- PydanticUndefined')
u = PydanticUndefined
print(u, repr(u), type(u), type(u) is PydanticUndefinedType, bool(u), u == u, u == 1, hash(u) == hash(u))
print(copy.copy(u) is u, copy.deepcopy(u) is u, copy.deepcopy([u, {'a': u}])[0] is u, pickle.loads(pickle.dumps(u)) is u)
print(u.__reduce__(), u.__copy__() is u, u.__deepcopy__(1) is u, PydanticUndefinedType.new() is u)
for p in range(6):
    print(p, pickle.loads(pickle.dumps([u, u], p)) == [u, u])
show('new', lambda: PydanticUndefinedType())
show('new args', lambda: PydanticUndefinedType(1))
show('new()', lambda: PydanticUndefinedType.new(1))
show('deepcopy', lambda: u.__deepcopy__())
show('deepcopy', lambda: u.__deepcopy__(memo=1))
show('subclass', lambda: type('X', (PydanticUndefinedType,), {}))
show('setattr', lambda: setattr(u, 'a', 1))

print('--- Some')
s = Some([1])
print(s, repr(s), s.value, s.value is s.value, Some.__match_args__)
print(repr(Some('x')), Some(None), Some(Some(1)), Some(value=3), Some(PydanticUndefined))
match s:
    case Some(v):
        print('matched', v)
match Some(5):
    case Some(value=6):
        print('no')
    case Some(5):
        print('five')
print(Some[int] is Some, Some[int, str] is Some, Some(1) == Some(1), s == s, len({s, s}))
show('set', lambda: setattr(s, 'value', 1))
show('no args', lambda: Some())
show('two', lambda: Some(1, 2))
show('kw', lambda: Some(x=1))
show('both', lambda: Some(1, value=1))
show('subclass', lambda: type('X', (Some,), {}))
show('copy', lambda: copy.copy(s))
show('pickle', lambda: pickle.dumps(s))


class BadRepr:
    def __repr__(self):
        raise ZeroDivisionError('bad')


class LoneRepr:
    def __repr__(self):
        return '\ud800'


show('bad repr', lambda: repr(Some(BadRepr())))
show('lone repr', lambda: repr(Some(LoneRepr())))
l = []
s = Some(l)
l.append(s)
show('cycle', lambda: repr(s))

print('--- ArgsKwargs')
for args in [
    ((),), ((), None), ((), {}), ((1, 'a'),), ((1,), {'a': 2}), ((), {'a': 'b', 1: 2}), ([],), (1,), ((), 1), ((), []), (), ((), {}, 1), (None,),
]:
    show(args, lambda: ArgsKwargs(*args))
show('kw', lambda: ArgsKwargs(args=(1,), kwargs={'a': 1}))
show('kw', lambda: ArgsKwargs((1,), kw={}))
show('kw', lambda: ArgsKwargs(kwargs={}))
a = ArgsKwargs((1, 2), {'x': 3})
print(a.args, a.kwargs, ArgsKwargs((), {}).kwargs)
d = {'k': 1}
t = (1,)
b = ArgsKwargs(t, d)
print(b.args is t, b.kwargs is d)
d['z'] = 2
print(b)
show('set args', lambda: setattr(a, 'args', ()))
show('set kwargs', lambda: setattr(a, 'kwargs', {}))
show('hash', lambda: hash(a))
show('subclass', lambda: type('X', (ArgsKwargs,), {}))
show('pickle', lambda: pickle.dumps(a))
others = [
    ArgsKwargs((1, 2), {'x': 3}), ArgsKwargs((1, 2)), ArgsKwargs((1, 2), {}), ArgsKwargs((1.0, 2), {'x': 3.0}), ArgsKwargs((2, 2), {'x': 3}),
    ArgsKwargs((1, 2), {'y': 3}), (1, 2), None, 1,
]
for o in others:
    print(o, a == o, a != o, ArgsKwargs((1, 2)) == o, ArgsKwargs((1, 2)) != o)
for op in '__lt__', '__le__', '__gt__', '__ge__', '__eq__', '__ne__':
    print(op, getattr(a, op)(others[0]), getattr(a, op)(others[1]), getattr(a, op)(1))
show('lt', lambda: a < a)


class BadEq:
    def __eq__(self, other):
        raise ZeroDivisionError('eq')


show('bad eq', lambda: ArgsKwargs((BadEq(),)) == ArgsKwargs((1,)))
show('bad eq', lambda: ArgsKwargs((1,), {'a': BadEq()}) != ArgsKwargs((1,), {'a': 1}))
show('not reached', lambda: ArgsKwargs((1,), {'a': BadEq()}) == ArgsKwargs((2,), {'a': 1}))
show('bad repr', lambda: repr(ArgsKwargs((BadRepr(),), {'a': 1})))
show('bad repr', lambda: repr(ArgsKwargs((1,), {'a': BadRepr()})))
show('lone repr', lambda: repr(ArgsKwargs((LoneRepr(),), {'a': LoneRepr()})))


class T(tuple):
    def __repr__(self):
        return 'T()'


class D(dict):
    def __bool__(self):
        return False


show('subclasses', lambda: ArgsKwargs(T((1,)), D(a=1)))
print(type(ArgsKwargs(T((1,)), D(a=1)).args).__name__, type(ArgsKwargs((), D(a=1)).kwargs).__name__)
del a, b, others
gc.collect()
