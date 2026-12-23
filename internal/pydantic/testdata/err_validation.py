# ValidationError made from Python: locations, errors(), str(), the cut
# of long inputs, pickling.
import copy
import enum
import pickle

from pydantic_core import PydanticCustomError, PydanticKnownError, ValidationError


def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, '!!', type(e).__name__, ascii(str(e)))
    else:
        print(label, '->', ascii(r) if isinstance(r, str) else r)


def make(*errors, title='Title', **kw):
    return ValidationError.from_exception_data(title, list(errors), **kw)


e = make(
    {'type': 'missing', 'loc': ('a', 1, 'b'), 'input': {'x': 1}},
    {'type': 'greater_than', 'loc': ['x.y', -5], 'input': 3, 'ctx': {'gt': 5, 'more': [1]}},
    {'type': PydanticCustomError('my_type', 'my {what}', {'what': 'message'}), 'input': None},
    {'type': PydanticCustomError('plain', 'no context'), 'loc': ()},
    {'type': 'value_error', 'loc': ('v',), 'input': 'x', 'ctx': {'error': ValueError('wrong')}},
)
print(e)
print(str(e) == repr(e))
print(e.title, e.error_count(), len(e.args), e.args[0], e.args[2:], e.__cause__, e.__context__)
print([str(i).split(' at ')[0] for i in e.args[1]])
for d in e.errors():
    print(d)
print(e.errors(include_url=False)[0], e.errors(include_context=False)[1], e.errors(include_input=False)[1])
print(e.errors(include_url=False, include_context=False, include_input=False))
print(e.errors(include_url=0 or False)[2])
print(isinstance(e, ValueError))

print('--- counts and titles')
print(make())
print(repr(make()))
print(make().errors(), make().error_count())
print(make({'type': 'missing'}))
print(make({'type': 'missing', 'loc': ('a',)}, {'type': 'missing', 'loc': ('b',)}, title='<b>'))
for title in ['', 'é€😀', 'a\nb']:
    print(ascii(str(make(title=title))))

print('--- hidden inputs, input types')
two = [{'type': 'dict_type', 'loc': ('a',), 'input': [1]}, {'type': 'default_factory_not_called', 'loc': ('b',), 'input': [2]}]
for kw in [{}, {'hide_input': True}, {'input_type': 'json'}, {'input_type': 'string'}, {'input_type': 'json', 'hide_input': True}]:
    x = ValidationError.from_exception_data('T', two, **kw)
    print(kw, x, x.errors(), sep='\n')
show('bad input type', lambda: ValidationError.from_exception_data('T', [], 'foo'))
show('empty input type', lambda: ValidationError.from_exception_data('T', [], ''))

print('--- locations')


class S(str):
    def __str__(self):
        return 'other'


class I(int):
    pass


class R:
    def __repr__(self):
        return 'R<>'


class BadR:
    def __repr__(self):
        raise ZeroDivisionError


class E1(enum.Enum):
    A = 1


class E2(int, enum.Enum):
    A = 1


def name(loc):
    try:
        return ascii(loc)
    except ZeroDivisionError:
        return 'BadR'


for loc in [
    (), [], ('',), ('a.b', 'c'), ('.',), (1, 2, 3), (True, None), (1.5, b'x'), (2**63 - 1, -(2**63)), (2**63,), (S('s.t'), I(3)), (R(),),
    (BadR(),), (E1.A, E2.A), ((1, 2),), ('\ud800',), ('a\nb',), ('  a  ',), 'abc', {'a': 1}, None, 1, ('a',) * 5,
]:
    try:
        x = make({'type': 'missing', 'loc': loc, 'input': 0})
    except Exception as exc:
        print(name(loc), type(exc).__name__, exc)
        continue
    got = x.errors()[0]['loc']
    print(name(loc), '->', ascii(got), [type(i).__name__ for i in got], ascii(str(x).splitlines()[1:3]))
x = make({'type': 'missing', 'loc': ()}, {'type': 'missing'})
print(x.errors()[0]['loc'] is x.errors()[1]['loc'])

print('--- wrong line errors')


class Unhashable:
    __hash__ = None


for item in [
    1, None, [], {}, {'loc': ()}, {'type': 1}, {'type': None}, {'type': 'foo'}, {'type': 'greater_than'}, {'type': 'greater_than', 'ctx': {}},
    {'type': 'greater_than', 'ctx': []}, {'type': 'greater_than', 'ctx': 1}, {'type': 'missing', 'ctx': 'x'}, {'type': 'missing', 'ctx': None},
    {'type': 'greater_than', 'ctx': {'gt': []}}, {'type': 'missing', 'loc': 'a'}, {'type': 'missing', 'msg': 'ignored', 'url': 'x', 'foo': 1},
    {'type': PydanticKnownError('missing')}, {'type': 'custom_error'}, {'type': '\ud800'}, {'type': b'missing'},
]:
    show(ascii(item), lambda: make(item).errors(include_url=False))
for errors in [(), None, 1, 'x', iter([]), {}]:
    show(type(errors).__name__, lambda: ValidationError.from_exception_data('T', errors).errors())


class L(list):
    def __iter__(self):
        return iter([{'type': 'missing'}])


class D(dict):
    def __getitem__(self, k):
        return 1

    def get(self, k, d=None):
        return 1


show('subclasses', lambda: ValidationError.from_exception_data('T', L([D(type='bool_type', loc=('q',))])).errors(include_url=False))

print('--- long inputs')


def cut(v):
    s = str(make({'type': 'missing', 'loc': ('a',), 'input': v}))
    return s.split('input_value=')[1].split('\n')[0]


for n in range(44, 60):
    print(n, cut('x' * n), cut(b'y' * n))
for c in 'é€😀':
    for shift in range(5):
        print(ascii(cut('a' * shift + c * 40)))
        print(ascii(cut(c * 20 + 'a' * shift)))
        print(ascii(cut('b' * 22 + 'a' * shift + c * 9 + 'z' * (22 + shift))))
print(cut(list(range(100))))
print(cut({'k': 'v' * 100}))
print(ascii(cut('\ud800')), ascii(cut(['\ud800' * 30])))
print(cut(10**100), cut(R()), cut(BadR()), cut(BadR), cut([BadR()]))


class Lone:
    def __repr__(self):
        return '\ud800' * 10 + 'x' * 30 + '\udfff' * 10


print(ascii(cut(Lone())))


class Outer:
    class Inner:
        __slots__ = ()

        def __repr__(self):
            return 'inner'


Outer.Inner.__qualname__ = 'Some.Thing'
print(cut(Outer.Inner()))

print('--- messages that fail')


class BadStr:
    def __str__(self):
        raise ZeroDivisionError('no str')

    __repr__ = __str__


x = make(
    {'type': PydanticCustomError('t', 'msg {a} {1}', {1: 2}), 'loc': ('a',), 'input': 1},
    {'type': PydanticCustomError('t', 'msg {a}', {'a': '\ud800'}), 'loc': ('b',), 'input': 1},
    {'type': 'missing', 'loc': ('c',), 'input': 1},
)
print(ascii(str(x)))
show('errors', x.errors)

print('--- copies and pickles')
for x in [e, make(), make(*two, hide_input=True, input_type='json')]:
    f, args = x.__reduce__()
    print(f.__name__, f.__self__, len(args), args[0], len(args[1]), args[2:])
    print(args[1] and args[1][0])
y = make(
    {'type': 'missing', 'loc': ('a', 1), 'input': {'x': 1}},
    {'type': PydanticCustomError('my_type', 'my {what}', {'what': 'message'}), 'input': None},
    {'type': 'less_than', 'loc': ['x.y', -5], 'input': 3, 'ctx': {'lt': 5, 'more': [1]}},
    hide_input=True, input_type='json',
)
print(y.__reduce__()[1])
for z in [pickle.loads(pickle.dumps(y)), copy.copy(y), copy.deepcopy(y)]:
    print(z is y, type(z) is type(y), str(z) == str(y), z.errors() == y.errors(), z.title)


class Sub(ValidationError):
    pass


s = Sub.from_exception_data('sub', [{'type': 'missing', 'input': 1}])
print(type(s), s)
show('Sub reduce', lambda: s.__reduce__()[0] == Sub.from_exception_data)
s.attr = 1
print(s.attr, s.__dict__)
print(type(pickle.loads(pickle.dumps(s))) is Sub)

print('--- the constructor')
show('no errors', lambda: ValidationError('T', []))
show('no errors, json', lambda: ValidationError('T', [], 'json', True))
show('dicts', lambda: ValidationError('T', [{'type': 'missing'}]))
show('kinds', lambda: ValidationError('T', [], 'x'))
show('str', lambda: ValidationError('T', ''))
show('tuple', lambda: ValidationError('T', ()))
show('int', lambda: ValidationError('T', 1))
show('items', lambda: ValidationError('T', e.args[1]).errors() == e.errors())
show('item twice', lambda: ValidationError('T', (e.args[1][0],) * 2, 'json').errors(include_url=False))
show('mixed', lambda: ValidationError('T', [e.args[1][0], 1]))
show('generator', lambda: ValidationError('T', (i for i in e.args[1])))
show('range', lambda: ValidationError('T', range(0)))
show('dict', lambda: ValidationError('T', {}))
show('bytes', lambda: ValidationError('T', b''))
i = e.args[1][0]
print(type(i).__name__, type(i).__module__, type(i).__qualname__, type(i).__doc__, sorted(k for k in dir(i) if k not in dir(object)))
show('new item', lambda: type(i)())
show('from data', lambda: ValidationError.from_exception_data('T', e.args[1]))
print(ValidationError('T', []).args, ValidationError('T', []).__reduce__()[1])
