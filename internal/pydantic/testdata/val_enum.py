"""Enums: the lookups of each sub_type, the fall-back to the class, and the errors that it passes on."""

import enum
import re
from decimal import Decimal as D

from oraclelib import *


# One NaN for all: whether two NaN objects are the same one is a matter of the interpreter.
nan = float('nan')


class Plain(enum.Enum):
    a = 'x'
    b = 1
    c = 2.5
    d = None
    e = (1, 2)
    f = [1]


class Ints(enum.IntEnum):
    one = 1
    big = 2**70
    neg = -3


class Strs(enum.StrEnum):
    a = 'A'
    one = '1'


class Floats(float, enum.Enum):
    half = 0.5
    one = 1.0
    nan = nan


class Flags(enum.IntFlag):
    r = 4
    w = 2


class Alias(enum.Enum):
    a = 1
    b = 1
    c = True


class S(str):
    pass


class I(int):
    pass


values = [None, True, False, 1, 1.0, 2.5, 0.5, 2**70, -3, 3, 'x', 'A', '1', ' 1 ', '0.5', b'x', b'A', (1, 2), [1], [2], S('x'), S('A'), S('1'), I(1), I(3), D(1), D('0.5'), 1j, nan, float('inf'), Plain.a, Ints.one, Strs.a, Floats.half, 6, 'nothing', 'a\ud800', S('a\ud800')]
js = ['null', 'true', '1', '1.0', '2.5', '0.5', '"x"', '"A"', '"1"', '"0.5"', '[1, 2]', '[1]', '6', '1180591620717411303424', '-3', '{}']
for cls, sub in (Plain, None), (Ints, 'int'), (Ints, None), (Strs, 'str'), (Strs, None), (Floats, 'float'), (Floats, None), (Flags, 'int'), (Flags, None), (Alias, None), (Plain, 'str'), (Plain, 'int'), (Plain, 'float'):
    schema = {'type': 'enum', 'cls': cls, 'members': list(cls)}
    if sub:
        schema['sub_type'] = sub
    check(f'{cls.__name__} as {sub}', schema, values, js, ['x', 'A', '1', '0.5', '6'])
    print(' ', SchemaValidator(schema).title)

title('identity and subclasses')
v = SchemaValidator({'type': 'enum', 'cls': Plain, 'members': list(Plain)})
print(v.validate_python(Plain.f) is Plain.f, v.validate_python([1]) is Plain.f, v.validate_python('x') is Plain.a)


def returning(what):
    class Missing(enum.Enum):
        a = 'a'

        @classmethod
        def _missing_(cls, value):
            if isinstance(what, BaseException):
                raise what
            return cls.a if what == 'a' else what

    return Missing


title('_missing_')
for what in 'a', None, 5, ValueError('v'), TypeError('t'), KeyError('k'), UnicodeDecodeError('utf-8', b'', 0, 1, 'u'):
    cls = returning(what)
    for sub in None, 'str', 'int':
        w = SchemaValidator({'type': 'enum', 'cls': cls, 'members': list(cls), **({'sub_type': sub} if sub else {})})
        for f, x in (w.validate_python, 'zz'), (w.validate_json, '"zz"'), (w.validate_strings, 'zz'):
            say(f'{what!r} {sub}', f, x)


class NotEnum:
    def __init__(self, x):
        self.x = x

    __repr__ = lambda self: f'NotEnum({self.x!r})'


class Member:
    def __init__(self, value):
        self.value = value

    __repr__ = lambda self: f'Member({self.value!r})'


title('a class that is not an Enum')
w = SchemaValidator({'type': 'enum', 'cls': NotEnum, 'members': [Member(1), Member('a')], 'cls_repr': 'Name'})
for x in 1, 'a', 'b', NotEnum(1):
    say(show(x), w.validate_python, x)
    say(show(x) + ' strict', w.validate_python, x, strict=True)
print(w.title)
schemas(
    'wrong',
    {'type': 'enum'},
    {'type': 'enum', 'members': [1]},
    {'type': 'enum', 'cls': 5, 'members': [Plain.a]},
    {'type': 'enum', 'cls': Plain, 'members': (Plain.a,)},
    {'type': 'enum', 'cls': Plain, 'members': [Plain.a], 'sub_type': None},
    {'type': 'enum', 'cls': Plain, 'members': [Plain.a], 'sub_type': 'bool', 'strict': 5},
    {'type': 'enum', 'cls': Plain, 'members': [Plain.a], 'strict': 5},
    {'type': 'enum', 'cls': Plain, 'members': [Plain.a], 'cls_repr': 5},
    classes=[SchemaValidator],
)
for cls, sub in (Plain, None), (Ints, 'int'), (Strs, 'str'), (Floats, 'float'):
    schema = {'type': 'enum', 'cls': cls, 'members': list(cls)[:1]}
    if sub:
        schema['sub_type'] = sub
    print(re.sub('0x[0-9a-f]+', '0x..', repr(SchemaValidator(schema))))
