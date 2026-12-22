from collections import deque

from oraclelib import *

i, a = cs.int_schema(), cs.any_schema()


def gen():
    return (x for x in range(6))


numbers = list(range(6))
title('include and exclude of a sequence')
filters = [
    {'include': {0, 2}}, {'exclude': {0, 2}}, {'include': {-1}}, {'exclude': {-1}}, {'include': {9}}, {'include': set()}, {'exclude': set()}, {'include': {0, 1, 2}, 'exclude': {1}}, {'include': {0: True}}, {'exclude': {0: ...}}, {'exclude': {0: False}},
    {'include': {'__all__'}}, {'exclude': {'__all__'}}, {'exclude': {'__all__': True, 0: False}}, {'include': {'a'}}, {'include': [0]}, {'include': 1}, {'exclude': {0: 5}}, {'include': {0: {1}}}, {'exclude': None},
]
for kind, schema, make_it in ('list', cs.list_schema(i), list), ('tuple', cs.tuple_variable_schema(i), tuple), ('positional', cs.tuple_positional_schema([i] * 6), tuple), ('deque', cs.deque_schema(i), deque), ('any', a, list):
    x = SchemaSerializer(schema)
    for options in filters if kind in ('list', 'any') else filters[:4]:
        say(f'  {kind} {show(options)}', x.to_python, make_it(numbers), **options)
        say(f'    text', x.to_json, make_it(numbers), **options)
x = SchemaSerializer(cs.generator_schema(i))
for options in filters[:4]:
    say(f'  generator {show(options)}', x.to_python, gen(), mode='json', **options)
nested = [[1, 2, 3], [4, 5, 6]]
x = SchemaSerializer(cs.list_schema(cs.list_schema(i)))
for options in {'include': {0: {1}}}, {'exclude': {0: {1}, 1: True}}, {'include': {'__all__': {0}}}, {'exclude': {'__all__': {0}, 1: {1}}}, {'include': {'__all__': {0}, 1: {1}}}, {'exclude': {'__all__': {0}, 1: ...}}, {'include': {1: {'__all__'}}}:
    say(f'  nested {show(options)}', x.to_python, nested, **options)
title('include and exclude in the schema')
flt = cs.filter_seq_schema(include={1, 3, 5}, exclude={5})
for kind, schema, make_it in ('list', cs.list_schema(i, serialization=flt), list), ('tuple', cs.tuple_variable_schema(i, serialization=flt), tuple), ('deque', cs.deque_schema(i, serialization=flt), deque), ('generator', cs.generator_schema(i, serialization=flt), iter):
    x = SchemaSerializer(schema)
    for options in {}, {'include': {1, 2}}, {'exclude': {1}}:
        say(f'  {kind} {show(options)}', x.to_python, make_it(numbers), mode='json', **options)
schemas('wrong filters', cs.list_schema(i, serialization={'type': 'include-exclude-sequence', 'include': [1]}), cs.list_schema(i, serialization={'type': 'include-exclude-sequence', 'include': {'a'}}), cs.dict_schema(i, i, serialization={'type': 'include-exclude-dict', 'include': 1}), classes=[SchemaSerializer])
