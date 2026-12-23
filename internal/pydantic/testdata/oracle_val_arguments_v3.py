from oraclelib import *

i, s, p = cs.int_schema(), cs.str_schema(), cs.arguments_v3_parameter
d = cs.with_default_schema
A = ArgsKwargs


def td(**fields):
    return cs.typed_dict_schema({k: cs.typed_dict_field(x) for k, x in fields.items()})


three = [p('a', i, mode='positional_only'), p('b', s), p('c', i, mode='keyword_only')]
py = [{'a': 1, 'b': 'x', 'c': 3}, {'a': '1', 'b': 5, 'c': 'z'}, {}, {'a': 1, 'b': 'x', 'c': 3, 'd': 4}, A((1, 'x'), {'c': 3}), A((1,), {'b': 'x', 'c': '3'}), A((1, 'x', 3)), A((1, 'x'), {'b': 'y', 'c': 3}), A(()), A((), {'a': 1, 'b': 'x', 'c': 3}), A((1, 'x', 2), {'c': 1, 'z': 5}), (1, 'x'), [1], 1, None, {1: 2}]
js = ['{"a": 1, "b": "x", "c": 3}', '{"a": "u"}', '[1, "x"]', '1']
check('three modes', cs.arguments_v3_schema(three), py, js, [{'a': '1', 'b': 'x', 'c': '3'}, 'x'])
args = cs.arguments_v3_schema([p('a', i), p('args', s, mode='var_args'), p('k', d(i, default=9), mode='keyword_only')])
one('var_args', args, [{'a': 1, 'args': ['x', 'y']}, {'a': 1}, {'a': 1, 'args': ('x', 2)}, {'a': 1, 'args': 'x'}, A((1, 'x', 'y')), A((1, 2, 'y'), {'k': 'z'}), A((1,), {'args': ['x']})], ['{"a": 1, "args": ["x", 2]}'])
uniform = cs.arguments_v3_schema([p('a', i), p('kw', s, mode='var_kwargs_uniform')])
one('var_kwargs_uniform', uniform, [{'a': 1, 'kw': {'x': 'y'}}, {'a': 1}, {'a': 1, 'kw': {'x': 2, 'z': 3}}, {'a': 1, 'kw': 1}, {'a': 1, 'kw': {1: 'x'}}, A((1,), {'x': 'y'}), A((1,), {'x': 2}), A((1,), {'a': 1})], ['{"a": 1, "kw": {"x": "y"}}'])
unpacked = cs.arguments_v3_schema([p('a', i), p('kw', td(x=i, y=s), mode='var_kwargs_unpacked_typed_dict')])
one('var_kwargs_unpacked_typed_dict', unpacked, [{'a': 1, 'kw': {'x': '1', 'y': 'z'}}, {'a': 1}, {'a': 1, 'kw': {'x': 'q'}}, A((1,), {'x': 1, 'y': 'z'}), A((1,), {'x': 'q'}), A((1,)), A((1,), {'x': 1, 'y': 'z', 'w': 0})], ['{"a": 1, "kw": {"x": 1, "y": "z"}}'])
defaults = cs.arguments_v3_schema([p('a', d(i, default=1), mode='positional_only'), p('b', d(i, default_factory=lambda: 2)), p('c', d(i, default='3', validate_default=True), mode='keyword_only')])
one('defaults', defaults, [{}, {'b': 5}, {'a': 7, 'c': 8}, A(()), A((5,)), A((), {'b': 7}), A(('x',), {'c': 'y'})], ['{}'])
al = [p('a', i, alias='A'), p('b', i, alias=[['x', 0], ['y']])]
values = [{'A': 1, 'y': 2}, {'A': 1, 'x': [2]}, {'a': 1, 'b': 2}, A((), {'A': 1, 'y': 2}), A((1,), {'x': [2]}), A((), {'a': 1, 'b': 2}), A((), {'A': 'u', 'y': 'v'})]
one('aliases', cs.arguments_v3_schema(al), values)
one('aliases, by_name', cs.arguments_v3_schema(al, validate_by_name=True), values)
one('aliases, by_name only', cs.arguments_v3_schema(al, validate_by_name=True, validate_by_alias=False), values[:3])
for extra in 'forbid', 'ignore':
    one(f'extra {extra}', cs.arguments_v3_schema([p('a', i)], extra_behavior=extra), [{'a': 1, 'b': 2}, A((1,), {'b': 2}), A((1, 2))])
one('omit', cs.arguments_v3_schema([p('a', d(i, on_error='omit')), p('b', i)]), [{'a': 'x', 'b': 1}, A(('x', 1))])
print(SchemaValidator(cs.arguments_v3_schema(three)).title)
schemas(
    'wrong schemas',
    {'type': 'arguments-v3'},
    {'type': 'arguments-v3', 'arguments_schema': [1]},
    {'type': 'arguments-v3', 'arguments_schema': [{'name': 'a'}]},
    {'type': 'arguments-v3', 'arguments_schema': [p('a', i, mode='x')]},
    {'type': 'arguments-v3', 'arguments_schema': [p('a', d(i, default=1)), p('b', i)]},
    {'type': 'arguments-v3', 'arguments_schema': [p('a', i, mode='keyword_only'), p('b', i, mode='positional_only')]},
    {'type': 'arguments-v3', 'arguments_schema': [p('a', i, mode='var_args'), p('b', i, mode='var_args')]},
    {'type': 'arguments-v3', 'arguments_schema': [p('a', i, mode='var_kwargs_uniform'), p('b', i, mode='var_kwargs_uniform')]},
    {'type': 'arguments-v3', 'arguments_schema': [p('a', i, mode='var_kwargs_unpacked_typed_dict')]},
    {'type': 'arguments-v3', 'arguments_schema': [p('a', i), p('a', i)]},
)
