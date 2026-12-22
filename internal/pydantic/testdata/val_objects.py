"""callable, ellipsis, is-instance, is-subclass, missing-sentinel and complex."""

import enum
import re
import typing

from pydantic_core import MISSING

from oraclelib import *


def shown(v):
    return re.sub('0x[0-9a-f]+', '0x..', repr(v))


class A:
    class Inner:
        pass

    def __call__(self):
        pass

    __repr__ = lambda self: 'A()'


class NotCallable:
    __call__ = None
    __repr__ = lambda self: 'NotCallable()'


class Fake:
    __class__ = A
    __repr__ = lambda self: 'Fake()'


class Raises(type):
    def __instancecheck__(cls, x):
        raise RuntimeError('from __instancecheck__')

    def __subclasscheck__(cls, x):
        raise KeyError('from __subclasscheck__')


class R(metaclass=Raises):
    pass


class Meta(type):
    pass


class WithMeta(metaclass=Meta):
    pass


values = [A(), A, A.Inner, NotCallable(), Fake(), int, bool, type, Meta, WithMeta, 1, True, 'x', None, ..., MISSING, len, list[int], typing.List, typing.Any, int | str]
js = ['1', '"x"', 'null', '[]', '{}']
check('callable', {'type': 'callable'}, values, js, ['x'])
check('ellipsis', {'type': 'ellipsis'}, values, js, ['...'])
for cls in A, int, object, type, (int, str), int | str, (A, (int, (str,))), typing.Any, list[int], typing.Callable, R, None, 5, (int, 5), ():
    check(f'is-instance {show(cls)}', {'type': 'is-instance', 'cls': cls}, values, js, ['x'])
    r = outcome(lambda: SchemaValidator({'type': 'is-instance', 'cls': cls}).title)
    print(' ', r)
for cls in A, A.Inner, int, object, type, R, (int, str), int | str, list[int], None:
    check(f'is-subclass {show(cls)}', {'type': 'is-subclass', 'cls': cls}, values, js, ['x'])
    r = outcome(lambda: SchemaValidator({'type': 'is-subclass', 'cls': cls}).title)
    print(' ', r)
for typ in 'is-instance', 'is-subclass':
    one(typ, {'type': typ, 'cls': A, 'cls_repr': 'the class'}, [A, 1], ['1'])
    schemas(typ, {'type': typ}, {'type': typ, 'cls': A, 'cls_repr': 5}, {'type': typ, 'cls': A, 'cls_repr': 'a\ud800'}, classes=[SchemaValidator])
    print(shown(SchemaValidator({'type': typ, 'cls': A})))

title('MISSING')
for schema in {'type': 'missing-sentinel'}, {'type': 'missing-sentinel', 'schema': {'type': 'callable'}}:
    v = SchemaValidator(schema)
    print(v.title, v.validate_python(MISSING) is MISSING)
    for x in values:
        if x is not MISSING:
            say(show(x), v.validate_python, x)
    say('json', v.validate_json, '1')
    say('strings', v.validate_strings, 'x')
    print(shown(v))
schemas('missing-sentinel', {'type': 'missing-sentinel', 'schema': 5}, {'type': 'missing-sentinel', 'schema': {}}, {'type': 'missing-sentinel', 'schema': None}, classes=[SchemaValidator])


class C(complex):
    pass


class Complex:
    def __init__(self, x):
        self.x = x

    def __complex__(self):
        if isinstance(self.x, BaseException):
            raise self.x
        return self.x

    __repr__ = lambda self: f'Complex({self.x!r})'


class Index:
    __index__ = lambda self: 7
    __repr__ = lambda self: 'Index()'


numbers = [1j, C(1, 2), 1, -0.0, True, 10**400, '1', ' 1j ', '1+j', '1 +1j', 'j', '', 'x', 'a\ud800', '1_0j', '１j', 'infj', 'nan', b'1', Complex(2j), Complex(5), Complex(ValueError('v')), Complex(KeyError('k')), Index(), None, [], (1, 2)]
check('complex', {'type': 'complex'}, numbers, ['1', '1.5', '-0.0', '1e400', '"1j"', '"x"', '""', '" 1j "', 'true', 'null', '[1, 2]', '123456789012345678901234567890', '9007199254740993', 'NaN'], ['1j', '1', 'x', '', 'infj'])
c = C(1, 2)
v = SchemaValidator({'type': 'complex'})
print(v.validate_python(c) is c, repr(v))
