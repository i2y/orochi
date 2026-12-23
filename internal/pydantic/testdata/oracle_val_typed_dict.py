from types import MappingProxyType

from oraclelib import *

f, i, s = cs.typed_dict_field, cs.int_schema(), cs.str_schema()
d = cs.with_default_schema


class Obj:
    a = 1
    b = 'x'


class T(dict):
    pass


ab = {'a': f(i), 'b': f(s, required=False)}
py = [{'a': 1, 'b': 'x'}, {'a': '1', 'c': 3}, {}, {'a': 'x', 'b': 1}, T(a=1), once('mappingproxy', lambda: MappingProxyType({'a': 1})), once('Obj()', Obj), [], None, 1, {1: 2, 'a': 1}]
js = ['{"a": 1, "b": "x"}', '{"a": "x"}', '{}', '{"a": 1, "a": 2}', '[]', 'null']
check('typed-dict', cs.typed_dict_schema(ab), py, js, [{'a': '1'}, {}, 'x'])
one('total=False', cs.typed_dict_schema({'a': f(i), 'b': f(i, required=True)}, total=False), [{}, {'b': 1}, {'a': 1, 'b': 2}])
one('typed_dict_total=False in the config', cs.typed_dict_schema({'a': f(i)}), [{}], config={'typed_dict_total': False})
one('total=True wins', cs.typed_dict_schema({'a': f(i)}, total=True), [{}], config={'typed_dict_total': False})
one('strict in the schema', cs.typed_dict_schema(ab, strict=True), [{'a': 1}, {'a': '1'}, T(a=1)], ['{"a": "1"}'])
one('cls_name', cs.typed_dict_schema(ab, cls_name='Name'), [1])
for extra in 'ignore', 'allow', 'forbid':
    schema = cs.typed_dict_schema(ab, extra_behavior=extra)
    one(f'extra {extra}', schema, [{'a': 1, 'c': 3, 'd': [4]}, {'a': 1, 5: 6}, {'c': 1}], ['{"a": 1, "c": {"d": null}}'], [{'a': '1', 'c': 'x'}])
    one(f'extra {extra} in the config', cs.typed_dict_schema(ab), [{'a': 1, 'c': 3}], config={'extra_fields_behavior': extra})
    one(f'extra {extra} in the call', cs.typed_dict_schema(ab), [{'a': 1, 'c': 3}], extra=extra)
    one(f'extra {extra} in the config of the schema', cs.typed_dict_schema(ab, config={'extra_fields_behavior': extra, 'title': 'T'}), [{'a': 1, 'c': 3}])
one('extras_schema', cs.typed_dict_schema(ab, extra_behavior='allow', extras_schema=i), [{'a': 1, 'c': '3', 'd': 'x'}, {'a': 1, 'c': '3'}])
one('defaults', cs.typed_dict_schema({'a': f(d(i, default=5)), 'b': f(d(i, default=6), required=False), 'c': f(d(i, on_error='omit'), required=False)}), [{}, {'c': 'x'}, {'a': 1, 'b': 2, 'c': 3}])
al = {'a': f(i, validation_alias='A'), 'b': f(i, validation_alias=[['x', 0], ['y']])}
values = [{'A': 1, 'x': [2]}, {'A': 1, 'y': 2}, {'a': 1, 'b': 2}, {'A': 'u', 'x': ['v']}, {}]
one('aliases', cs.typed_dict_schema(al, extra_behavior='forbid'), values, ['{"A": 1, "x": [2]}', '{"a": 1}'])
one('aliases, by_name', cs.typed_dict_schema(al), values, by_name=True)
one('aliases, loc_by_alias=False', cs.typed_dict_schema(al), values[3:], config={'loc_by_alias': False})
v = SchemaValidator(cs.typed_dict_schema(ab))
print('title', v.title)
say('validate_assignment', v.validate_assignment, {'a': 1}, 'a', 2)
one('fields without required but omit', cs.typed_dict_schema({'x': f(d(i, on_error='omit'))}), [{}])
schemas(
    'wrong schemas',
    {'type': 'typed-dict'},
    {'type': 'typed-dict', 'fields': 1},
    {'type': 'typed-dict', 'fields': {'a': {'type': 'typed-dict-field'}}},
    {'type': 'typed-dict', 'fields': {'a': {'type': 'typed-dict-field', 'schema': {'type': 'x'}}}},
    {'type': 'typed-dict', 'fields': {'a': f(d(i, default=1), required=True)}},
    {'type': 'typed-dict', 'fields': {'a': f(d(i, on_error='omit'), required=True)}},
    {'type': 'typed-dict', 'fields': {}, 'extras_schema': i},
    {'type': 'typed-dict', 'fields': {}, 'extra_behavior': 'x'},
    {'type': 'typed-dict', 'fields': {'a': {**f(i), 'validation_alias': []}}},
)
