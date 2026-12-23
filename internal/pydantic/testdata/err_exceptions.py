# PydanticCustomError, PydanticKnownError, PydanticOmit, PydanticUseDefault and
# SchemaError.
import copy
import pickle

from pydantic_core import PydanticCustomError, PydanticKnownError, PydanticOmit, PydanticUseDefault, SchemaError


def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, '!!', type(e).__name__, ascii(str(e)), *getattr(e, '__notes__', ()))
    else:
        print(label, '->', ascii(r) if isinstance(r, str) else r)


class Str(str):
    def __str__(self):
        return 'other'


class Int(int):
    def __str__(self):
        return 'other int'


class Index:
    def __index__(self):
        return 7

    def __str__(self):
        return 'an index'


class BadIndex:
    def __index__(self):
        raise ZeroDivisionError

    def __str__(self):
        return 'a bad index'


print('--- PydanticCustomError')
e = PydanticCustomError('my_error', 'this is a custom error {missed} {foo} {bar} {spam}', {'foo': 'X', 'bar': 42, 'spam': []})
print(e, repr(e), e.message(), e.type, e.message_template, e.context, e.args, sep='\n')
print(e.context is e.context)
for template, ctx in [
    ('', None), ('{a}', None), ('{a}', {}), ('{a}{a}{b}', {'a': 'x'}), ('{a}', {'a': '{b}', 'b': '{c}', 'c': 3}), ('{c}{b}', {'a': '{b}', 'b': '{c}', 'c': 3}),
    ('{{a}}', {'a': 1}), ('{}', {'': 'empty'}), ('{a b}', {'a b': 1}), ('{a}', {'a': True}), ('{a}', {'a': None}), ('{a}', {'a': 1.0}),
    ('{a}', {'a': 1e100}), ('{a}', {'a': 10**20}), ('{a}', {'a': -(2**63)}), ('{a}', {'a': Str('x')}), ('{a}', {'a': Int(5)}), ('{a}', {'a': Index()}),
    ('{a}', {'a': BadIndex()}), ('{a}', {'a': b'x'}), ('{a}', {'a': ValueError('v')}), ('{é}€', {'é': '😀'}), ('{a}', {Str('a'): 1}),
    ('{a}', {'a': '\ud800'}), ('{a}', {1: 1}), ('{a}', {'a': 'x', None: 1}), ('{a}', {'\ud800': 1}), ('{a}', {'a': ['\ud800']}), ('{a}', {'a': {}}),
]:
    x = PydanticCustomError('t', template, ctx)
    show(f'{template} {ascii(ctx) if not ctx or "object" not in ascii(ctx) else ""}', x.message)
    show('   str', lambda: str(x))
    show('   repr', lambda: repr(x) if 'object' not in repr(x) else '')

print('--- its arguments')
for args in [
    (), ('a',), (1, 'b'), ('a', 1), ('a', 'b', 1), ('a', 'b', []), ('a', 'b', {}, 1), ('a', 'b', None), (None, 'b'), (b'a', 'b'), ('\ud800', 'b'),
    ('a', '\ud800'), (Str('a'), Str('b')),
]:
    show(ascii(args), lambda: repr(PydanticCustomError(*args)))
show('kw', lambda: PydanticCustomError('a', 'b', context={}))
show('kw', lambda: PydanticCustomError(error_type='a', message_template='b'))
show('kw', lambda: PydanticCustomError('a', 'b', foo=1))
for name in 'type', 'message_template', 'context', 'message':
    show('set ' + name, lambda: setattr(e, name, 1))
    show('del ' + name, lambda: delattr(e, name))
e.foo = 1
print(e.foo, e.__dict__)

print('--- copies and pickles')
ctx = {'a': [1]}
e = PydanticCustomError('t', 'm {a}', ctx)
print(e.context is ctx)
for x in [e, PydanticCustomError('t', 'm'), PydanticCustomError('t', 'm', None)]:
    print(x.args, x.__reduce__())
    for y in [pickle.loads(pickle.dumps(x)), copy.copy(x), copy.deepcopy(x)]:
        print(type(y).__name__, repr(y), y.args, y.__dict__)
e.note = 'x'
e.add_note('n')
print(e.__reduce__())
y = pickle.loads(pickle.dumps(e))
print(repr(y), y.note, y.__notes__)
e.args = ()
print(e.__reduce__())
e.args = ('other', 'args')
print(e.__reduce__())


class Sub(PydanticCustomError):
    def __new__(cls, n):
        return super().__new__(cls, 'sub', 'sub {n}', {'n': n})

    def __init__(self, n):
        super().__init__()
        self.n = n


s = Sub(3)
print(repr(s), s.args, s.__reduce__())


class Sub2(PydanticCustomError):
    def __init__(self, *args):
        super().__init__(*args)

    def message(self):
        return 'overridden'

    @property
    def context(self):
        return 'mine'


s = Sub2('a', 'b {x}', {'x': 1})
print(s, repr(s), s.args, s.context)
show('subclass kwargs', lambda: Sub2('a', 'b', x=1))
print(PydanticCustomError.__new__(PydanticCustomError, 'a', 'b').args)

print('--- a context that changes')
ctx = {'a': 1}
e = PydanticCustomError('t', '{a} {b}', ctx)
ctx['b'] = 2
print(e, e.context)
ctx.clear()
print(repr(e))


class D(dict):
    def items(self):
        return [('a', 'from items')]


print(PydanticCustomError('t', '{a}', D(a=1)))

print('--- PydanticKnownError')
k = PydanticKnownError('greater_than', {'gt': 5})
print(k, repr(k), k.type, k.message_template, k.context, k.message(), k.args, sep='\n')
print(k.context is k.context)
print(repr(PydanticKnownError('missing')), PydanticKnownError('missing').args)
for args in [(), (1,), (None,), ('missing', 1), ('missing', {}, 1), ('missing', None), ('\ud800',), (Str('missing'),)]:
    show(ascii(args), lambda: repr(PydanticKnownError(*args)))
show('kw', lambda: PydanticKnownError('missing', context={}))
show('subclass', lambda: type('X', (PydanticKnownError,), {}))
show('set', lambda: setattr(k, 'type', 1))
show('reduce', lambda: k.__reduce__())
print(repr(pickle.loads(pickle.dumps(k))), repr(copy.copy(k)))

print('--- PydanticOmit, PydanticUseDefault')
for t in PydanticOmit, PydanticUseDefault:
    x = t()
    print(x, repr(x), x.args, x.__reduce__(), pickle.loads(pickle.dumps(x)))
    show('args', lambda: t(1))
    show('kw', lambda: t(a=1))
    show('subclass', lambda: type('X', (t,), {}))
    try:
        raise t
    except Exception as exc:
        print(type(exc).__name__, exc)
    try:
        raise x from ValueError(1)
    except Exception as exc:
        print(repr(exc.__cause__))

print('--- SchemaError')
s = SchemaError('foo\n\t"q" \'é€😀\x00\x7f\u200b\\')
print(ascii(str(s)), ascii(repr(s)), s.errors(), s.error_count(), len(s.args))
for args in [(), (1,), (None,), ('a', 'b'), ('\ud800',), ('',)]:
    show(ascii(args), lambda: repr(SchemaError(*args)))
show('kw', lambda: repr(SchemaError(message='x')))
show('kw', lambda: repr(SchemaError(msg='x')))
show('subclass', lambda: type('X', (SchemaError,), {}))
print(repr(pickle.loads(pickle.dumps(SchemaError('foo')))))
print(isinstance(s, ValueError), isinstance(s, Exception))
