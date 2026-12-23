import dataclasses
from datetime import date, datetime
from decimal import Decimal
from enum import Enum, IntEnum

from oraclelib import *

i, s, b, fl = cs.int_schema(), cs.str_schema(), cs.bool_schema(), cs.float_schema()
f = cs.model_field


class E(IntEnum):
    one = 1


class SE(str, Enum):
    a = 'a'


class A(Model):
    pass


class B(Model):
    pass


class C(A):
    pass


def model(cls, **fields):
    return cs.model_schema(cls, cs.model_fields_schema({k: f(x) for k, x in fields.items()}))


def many(name, choices, py=(), js=(), st=()):
    for mode in 'smart', 'left_to_right':
        check(f'{name}, {mode}', cs.union_schema(choices, mode=mode), py, js, st)


values = [1, True, 1.0, 1.5, '1', 'x', b'1', None, E.one, [], Decimal('1')]
js = ['1', 'true', '1.0', '1.5', '"1"', '"x"', 'null', '[]']
many('int | str', [i, s], values, js, ['1', 'x'])
many('str | int', [s, i], [1, '1', True], ['1', '"1"', 'true'], ['1'])
many('bool | int | float | str', [b, i, fl, s], values, js, ['1', 'true', '1.5', 'x'])
many('float | int', [fl, i], [1, 1.0, '1', True], ['1', '1.0'], ['1'])
one('int | str, strict in the schema', cs.union_schema([cs.int_schema(strict=True), cs.str_schema(strict=True)]), values[:7])
one('one choice', cs.union_schema([i]), ['x', 1])
one('one choice, auto_collapse=False', cs.union_schema([i], auto_collapse=False), ['x', 1])
one('a union in a union', cs.union_schema([cs.union_schema([i, b]), cs.nullable_schema(s)]), ['x', None, 1, [], 1.5])
one('labels', cs.union_schema([(i, 'first'), (s, 'second'), fl]), [[], None])
one('labels of containers', cs.union_schema([cs.list_schema(i), cs.dict_schema(s, i), cs.tuple_positional_schema([i, s]), cs.set_schema(i)]), [['x'], {'a': 'x'}, ('x', 'y'), 1])
one('enum and literal', cs.union_schema([cs.enum_schema(SE, list(SE), sub_type='str'), cs.literal_schema(['a', 'b']), s]), ['a', 'b', 'c', SE.a], ['"a"', '"b"'])
one('dates', cs.union_schema([cs.date_schema(), cs.datetime_schema(), s]), ['2020-01-01', '2020-01-01T00:00:00', '2020-01-01T01:00:00', date(2020, 1, 1), datetime(2020, 1, 1), datetime(2020, 1, 1, 1), 1577836800], ['"2020-01-01"', '"2020-01-01T01:00"', '1577836800'])
one('list[int] | list[str]', cs.union_schema([cs.list_schema(i), cs.list_schema(s)]), [[1], ['1'], ['x'], [1, 'x'], [], ['1', 2]], ['[1]', '["1"]'])
one('tuple exactness', cs.union_schema([cs.tuple_variable_schema(i), cs.list_schema(i), cs.set_schema(i)]), [(1,), [1], {1}, (1.0,), ['1']])

models = [model(A, x=i), model(B, x=i, y=cs.with_default_schema(i, default=0))]
many('models', models, [{'x': 1}, {'x': 1, 'y': 2}, {'x': '1', 'y': 2}, {'x': 'z'}, {}, once('A', A), once('B', B), once('C', C), 1], ['{"x": 1}', '{"x": 1, "y": 2}', '{"x": "z"}'])
three = [model(A, a=cs.with_default_schema(i, default=1)), model(B, a=cs.with_default_schema(i, default=1), b=cs.with_default_schema(i, default=1)), model(C, a=cs.with_default_schema(i, default=1), b=cs.with_default_schema(i, default=1), c=cs.with_default_schema(i, default=1))]
one('the most fields set', cs.union_schema(three), [{}, {'a': 1}, {'a': 1, 'b': 2}, {'a': 1, 'b': 2, 'c': 3}, {'c': 3, 'z': 0}, {'b': '2'}])
one('fields set against exactness', cs.union_schema([model(A, a=i), model(B, a=s, b=s)]), [{'a': 1}, {'a': 1, 'b': 'x'}, {'a': '1', 'b': 'x'}, {'a': '1'}])
nested = [cs.list_schema(m) for m in three]
one('fields set inside lists', cs.union_schema(nested), [[{'a': 1}, {'b': 1}], [{'c': 1}], []])
td = [cs.typed_dict_schema({'a': cs.typed_dict_field(i)}), cs.typed_dict_schema({'a': cs.typed_dict_field(i), 'b': cs.typed_dict_field(i, required=False)})]
one('typed dicts', cs.union_schema(td), [{'a': 1}, {'a': 1, 'b': 2}, {'b': 1}])


@dataclasses.dataclass
class D:
    a: int


@dataclasses.dataclass
class F(D):
    b: int = 0


dc = [cs.dataclass_schema(c, cs.dataclass_args_schema(c.__name__, [cs.dataclass_field(n, i) for n in names]), names) for c, names in ((D, ['a']), (F, ['a', 'b']))]
one('dataclasses', cs.union_schema(dc), [{'a': 1}, {'a': 1, 'b': 2}, F(1, 2), D(1), ArgsKwargs((), {'a': 1, 'b': 2})])

title('a custom error')
one('type and message', cs.union_schema([i, b], custom_error_type='my_error', custom_error_message='Bad'), ['x', 1])
one('type, message and context', cs.union_schema([i, b], custom_error_type='my_error', custom_error_message='Bad {what}', custom_error_context={'what': 5}), ['x'])
one('a known type', cs.union_schema([i, b], custom_error_type='greater_than', custom_error_context={'gt': 5}), ['x'])


def omit(v):
    raise PydanticOmit


def default(v):
    raise PydanticUseDefault


one('omit and use default', cs.list_schema(cs.union_schema([cs.no_info_plain_validator_function(omit), i])), [[1, 'x']])
one('use default', cs.with_default_schema(cs.union_schema([i, cs.no_info_plain_validator_function(default)]), default=8), ['x', 1])
floats = cs.no_info_after_validator_function(lambda v: v, i)
one('functions keep the exactness', cs.union_schema([floats, s]), ['1', 1])
one('a plain function is lax', cs.union_schema([cs.no_info_plain_validator_function(lambda v: 'plain'), i]), ['1', 1, 1.0])
schemas(
    'wrong schemas',
    {'type': 'union'},
    {'type': 'union', 'choices': []},
    {'type': 'union', 'choices': [1]},
    {'type': 'union', 'choices': [{'type': 'x'}, i]},
    {'type': 'union', 'choices': [i, s], 'mode': 'x'},
    {'type': 'union', 'choices': [i, b], 'custom_error_type': 'x'},
    {'type': 'union', 'choices': [i, b], 'custom_error_type': 'greater_than'},
)
