import collections
from collections import deque

from oraclelib import *


class L(list):
    pass


class T(tuple):
    __slots__ = ()


class Iter:
    def __iter__(self):
        return iter([1, 2])


class Broken:
    def __iter__(self):
        yield 1
        raise RuntimeError('in the middle')


class Seq(collections.abc.Sequence):
    def __len__(self):
        return 2

    def __getitem__(self, i):
        return [5, 6][i]


gen = once('generator', lambda: (x for x in (1, '2')))
endless = once('endless generator', lambda: iter(int, 1))
broken = once('Broken()', Broken)
dicts = {1: 2, '3': 4}
py = [[], [1, '2', b'3'], ['x', 1, 'y'], (1, 2), T((1,)), L([1]), {1}, frozenset([2]), deque([1, 2]), once('range', lambda: range(3)), gen, broken, once('Iter()', Iter), once('Seq()', Seq), once('keys', dicts.keys), once('values', dicts.values), once('items', dicts.items), dicts, 'abc', b'abc', bytearray(b'ab'), 1, None, [[1]], once('map', lambda: map(int, '12'))]
js = ['[]', '[1, "2", 3.0]', '["x", 1, "y", null]', '{}', '"abc"', '1', 'null', '[1', '[1,]', '[[1]]', '{"0": 1}']
st = [[], ['1', 'x'], '1', '[1]', {}]
for kind, schema in ('list', cs.list_schema), ('tuple', cs.tuple_variable_schema), ('deque', cs.deque_schema):
    check(f'{kind} of int', schema(cs.int_schema()), py, js, st)
    check(f'{kind} of anything', schema(), [[1, 'x'], (1, 'x'), gen], ['[1, "x", null]'], ['x'])
    one(f'{kind}, lengths 1 to 2', schema(cs.int_schema(), min_length=1, max_length=2), [[], [1], [1, 2, 3], ['x', 'y', 'z'], endless, gen], ['[]', '[1,2,3]', '["x","y","z"]'])
    one(f'{kind}, length 2 to 2', schema(cs.int_schema(), min_length=2, max_length=2), [[1], [1, 2], [1, 2, 3], ['x']])
    one(f'{kind} of strict int in lax {kind}', schema(cs.int_schema(strict=True)), [(1, '2'), [1, True]], ['[1, "2"]'])
    one(f'{kind}, strict in the schema', schema(cs.int_schema(), strict=True), [[1, '2'], (1,), deque([1]), L([1])], ['[1, "2"]'])
    one(f'{kind} of {kind}', schema(schema(cs.int_schema())), [[[1], ['x', 2]], [[1], 2]], ['[[1], ["x", 2], 3]'])
one('deque with maxlen', cs.deque_schema(cs.int_schema()), [deque([1, 2], maxlen=2), deque([1, 'x'], maxlen=5)])
one('deque with maxlen, max_length', cs.deque_schema(cs.int_schema(), max_length=3), [deque([1, 2], maxlen=2), [1]])
one('fail_fast', cs.list_schema(cs.int_schema(), fail_fast=True), [['x', 'y', 'z'], [1]], ['[1, "x", "y"]'])
one('fail_fast, nested', cs.list_schema(cs.list_schema(cs.int_schema()), fail_fast=True), [[['x', 'y'], ['z']]])
one('no fail_fast, nested fail_fast', cs.list_schema(cs.list_schema(cs.int_schema(), fail_fast=True)), [[['x', 'y'], ['z']]])

title('the input is copied')
for schema in cs.list_schema(), cs.list_schema(cs.any_schema()), cs.list_schema(cs.int_schema()):
    x = [1, 2]
    r = SchemaValidator(schema).validate_python(x)
    print(' ', r, r is x)

title('the list changes while it is read')
x = [1, 2, 3]


def grow(v):
    if len(x) < 10:
        x.append(v)
    return v


def shrink(v):
    if x:
        x.pop()
    return v


say('  grows', SchemaValidator(cs.list_schema(cs.no_info_plain_validator_function(grow))).validate_python, x)
x = [1, 2, 3, 4]
say('  shrinks', SchemaValidator(cs.list_schema(cs.no_info_plain_validator_function(shrink))).validate_python, x)

title('a list that contains itself')
x = [1]
x.append(x)
v = SchemaValidator(cs.definitions_schema(cs.definition_reference_schema('l'), [cs.list_schema(cs.union_schema([cs.int_schema(), cs.definition_reference_schema('l')]), ref='l')]))
try:
    v.validate_python(x)
except ValidationError as e:
    for i in e.errors(include_url=False, include_input=False):
        print(' ', i)
schemas(
    'wrong schemas',
    {'type': 'list', 'items_schema': 1},
    {'type': 'list', 'items_schema': {'type': 'x'}},
    {'type': 'list', 'items_schema': {'type': 'list', 'items_schema': {'type': 'int', 'gt': 'x'}}},
    {'type': 'list', 'min_length': -1},
    {'type': 'list', 'max_length': 'x'},
    {'type': 'list', 'fail_fast': 'x'},
    {'type': 'deque', 'items_schema': 1},
    {'type': 'tuple'},
    {'type': 'tuple', 'items_schema': 1},
    {'type': 'tuple', 'items_schema': [1]},
    {'type': 'tuple', 'items_schema': [{'type': 'int'}], 'variadic_item_index': -1},
)
