from collections import OrderedDict
from typing import Any

from oraclelib import *


class Sub(str):
    pass


class Yes:
    def __bool__(self):
        return True

    def __repr__(self):
        return 'Yes()'


values = [None, True, 0, 1, 2, -1, 1.0, 0.0, 1.5, 'x', b'x', [1, {'a': None}], (1,), {1: 2}, {1, 2}, Yes(), int, ...]
js = ['null', 'true', '1', '1.5', '1e400', '-1e400', '"x"', '"\\ud83d\\ude00"', '[1, [2, {"a": [null]}]]', '{"a": 1, "a": 2}', '{}', '[]', '', '[1', '{"a"}', 'nul', 'NaN', '-Infinity', '123456789012345678901234567890']
check('any', cs.any_schema(), values, js, ['1', '', {'a': 'b'}, 1])
check('none', cs.none_schema(), values, js, ['null', 'None', '', 'none'])

words = ['0', '1', 'off', 'on', 'OFF', 'On', 'f', 'F', 't', 'T', 'n', 'y', 'N', 'Y', 'no', 'yes', 'NO', 'YES', 'false', 'true', 'False', 'TRUE', 'FaLsE', ' true', 'true ', 'tru', '', '2', 'nope']
values += [2.0, -0.0, float('nan'), b'true', b'0', b'\xff', bytearray(b'1'), Sub('yes'), 10**30, [], {}]
check('bool', cs.bool_schema(), values + words, js + ['0', '0.0', '1.0', '2', '"on"', '"x"'], words)
one('bool, strict in the schema', cs.bool_schema(strict=True), [True, 1, 'true'], ['true', '1', '"true"'], ['true', '1'])

check('nullable', cs.nullable_schema(cs.int_schema()), [None, 1, '1', 'x'], ['null', '1', '"1"', '"null"'], ['1', 'null', ''])
one('nullable, strict', cs.nullable_schema(cs.int_schema(), strict=True), [None, 1, '1'])
one('nullable of nullable', cs.nullable_schema(cs.nullable_schema(cs.none_schema())), [None, 1])

check('callable', cs.callable_schema(), [len, int, lambda: 1, Yes(), 1, None], ['1'], ['x'])
check('ellipsis', cs.ellipsis_schema(), [..., None, 'Ellipsis'], ['null', '"..."'], ['...'])

title('missing sentinel')
from pydantic_core import MISSING

for schema in cs.missing_sentinel_schema(), cs.missing_sentinel_schema(cs.int_schema()):
    v = SchemaValidator(schema)
    for x in MISSING, None, 1, 'x', '2':
        r = outcome(v.validate_python, x)
        print(f'  py {x!r} -> {r}', v.isinstance_python(x))
    print('  json', outcome(v.validate_json, '1'))


class A:
    pass


class B(A):
    pass


class Meta(type):
    def __instancecheck__(self, instance):
        if instance == 'raise':
            raise RuntimeError('from __instancecheck__')
        return instance == 'yes'

    def __subclasscheck__(self, cls):
        if cls is int:
            raise RuntimeError('from __subclasscheck__')
        return cls is str


class M(metaclass=Meta):
    pass


a, b = once('A()', A), once('B()', B)
check('is-instance', cs.is_instance_schema(A), [a, b, A, B, 1, None], ['1', 'null'], ['x'])
one('is-instance, cls_repr', cs.is_instance_schema(A, cls_repr='an A'), [a, 1])
one('is-instance of a tuple', cs.is_instance_schema((int, str)), [1, 'x', 1.5, True])
one('is-instance, metaclass', cs.is_instance_schema(M), ['yes', 'no', 'raise'])
check('is-subclass', cs.is_subclass_schema(A), [A, B, a, int, 1, None], ['1'], ['A'])
one('is-subclass, cls_repr', cs.is_subclass_schema(A, cls_repr='a kind of A'), [B, int])
one('is-subclass, metaclass', cs.is_subclass_schema(M), [str, bool, int])
one('is-subclass of a generic alias', cs.is_subclass_schema(list), [list[int], list, dict[int, int], Any])
schemas(
    'wrong schemas',
    {'type': 'is-instance'},
    {'type': 'is-instance', 'cls': 'x'},
    {'type': 'is-instance', 'cls': 1},
    {'type': 'is-subclass'},
    {'type': 'is-subclass', 'cls': 'x'},
    {'type': 'nullable'},
    {'type': 'nullable', 'schema': {}},
    {'type': 'nullable', 'schema': {'type': 'nope'}},
    {'type': 'nullable', 'schema': None},
    {'type': 'nope'},
    {'type': 1},
    {},
    [],
    None,
    'int',
)
