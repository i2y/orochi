from collections import namedtuple

from oraclelib import *

f, i, s = cs.named_tuple_field, cs.int_schema(), cs.str_schema()
d = cs.with_default_schema
P = namedtuple('P', 'a b')


class SubP(P):
    pass


Q = namedtuple('Q', 'a b')
schema = cs.named_tuple_schema(P, [f('a', i), f('b', d(s, default='B'))])
py = [(1, 'x'), ['1', b'x'], P(1, 'x'), P('1', 'x'), SubP(1, 'x'), Q(1, 'x'), (1,), (), (1, 'x', 3), {'a': 1}, {'a': 'x', 'c': 1}, {}, {1: 2}, ArgsKwargs((1,), {'b': 'x'}), ArgsKwargs((1,), {'a': 1}), ArgsKwargs((), {}), {1}, 'ab', None, 1, once('generator', lambda: iter([1, 'x']))]
js = ['[1, "x"]', '["x"]', '[]', '[1, "x", 3]', '{"a": 1}', '{"a": 1, "c": 2}', '1', 'null']
check('named-tuple', schema, py, js, [{'a': '1'}, ['1'], 'x'])
one('cls_name', cs.named_tuple_schema(P, [f('a', i), f('b', s)], cls_name='Name'), [1])
al = [f('a', i, validation_alias='A'), f('b', i, validation_alias=[['x', 0], ['y']])]
one('aliases', cs.named_tuple_schema(P, al), [{'A': 1, 'x': [2]}, {'a': 1, 'b': 2}, {'A': 'u', 'y': 'v'}, (1, 2)], ['{"A": 1, "y": 2}'])
one('aliases, by_name', cs.named_tuple_schema(P, al), [{'a': 1, 'b': 2}, {'A': 1, 'b': 'x'}], by_name=True)
for revalidate in 'always', 'never', 'subclass-instances':
    one(f'revalidate_instances={revalidate}', schema, [P('1', 'x'), SubP('1', 'x')], config={'revalidate_instances': revalidate})
for extra in 'allow', 'forbid', 'ignore':
    one(f'extra {extra}', schema, [{'a': 1, 'c': 2}, (1, 'x', 3)], config={'extra_fields_behavior': extra})
one('defaults that take data', cs.named_tuple_schema(P, [f('a', i), f('b', d(i, default_factory=lambda x: x['a'] * 2, default_factory_takes_data=True))]), [(4,), {'a': 4}, ('x',)])
one('from_attributes', schema, [once('object', lambda: type('O', (), {'a': 1})())], from_attributes=True)
one('fields that the class does not have', cs.named_tuple_schema(P, [f('a', i)]), [(1,)])
print(SchemaValidator(schema).title)
x = P(1, 'x')
print(SchemaValidator(schema).validate_python(x) is x)
schemas(
    'wrong schemas',
    {'type': 'named-tuple'},
    {'type': 'named-tuple', 'cls': P},
    {'type': 'named-tuple', 'cls': 'P', 'fields': []},
    {'type': 'named-tuple', 'cls': int, 'fields': []},
    {'type': 'named-tuple', 'cls': P, 'fields': [{'type': 'named-tuple-field'}]},
    {'type': 'named-tuple', 'cls': P, 'fields': [f('a', {'type': 'x'})]},
    {'type': 'named-tuple', 'cls': P, 'fields': [f('a', d(i, default=1)), f('b', i)]},
)
