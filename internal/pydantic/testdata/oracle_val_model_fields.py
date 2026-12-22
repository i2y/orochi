from types import SimpleNamespace

from oraclelib import *

f, i, s = cs.model_field, cs.int_schema(), cs.str_schema()
d = cs.with_default_schema


class Obj:
    def __init__(self, **k):
        self.__dict__.update(k)

    def __repr__(self):
        return f'Obj({self.__dict__})'


class Prop:
    a = 1

    @property
    def b(self):
        raise RuntimeError('from b')

    def __repr__(self):
        return 'Prop()'


class PropMissing(Prop):
    @property
    def b(self):
        raise AttributeError('no b here')


ab = {'a': f(i), 'b': f(s)}
py = [{'a': 1, 'b': 'x'}, {'a': '1', 'b': b'x', 'c': 3}, {}, {'a': 'x'}, {'b': 1, 'a': None}, {1: 2, 'a': 1, 'b': 'x'}, Obj(a=1, b='x'), [], None, 'x', 1, cs]
js = ['{"a": 1, "b": "x"}', '{"a": "x", "c": 1}', '{"a": 1, "a": 2, "b": "x"}', '[]', 'null', '{}']
st = [{'a': '1', 'b': 'x'}, {'a': 'x'}, {'a': '1', 'b': 'x', 'c': 'y'}, 'x']
check('two fields', cs.model_fields_schema(ab), py[:-1], js, st)
one('no fields', cs.model_fields_schema({}), [{}, {'a': 1}, 1])
one('model_name', cs.model_fields_schema(ab, model_name='Name'), [1], ['1'])
for extra in 'ignore', 'allow', 'forbid':
    one(f'extra {extra}', cs.model_fields_schema(ab, extra_behavior=extra), [py[0], {'a': 1, 'b': 'x', 'c': 3, 'd': [1]}, {'c': 3}, {'a': 1, 'b': 'x', 5: 6}, {'a': 1, 'b': 'x', b'c': 1}], ['{"a": 1, "b": "x", "c": [1, {"d": 2}]}'], [{'a': '1', 'b': 'x', 'c': 'y'}])
    one(f'extra {extra} in the config', cs.model_fields_schema(ab), [{'a': 1, 'b': 'x', 'c': 3}], config={'extra_fields_behavior': extra})
    one(f'extra {extra} in the call', cs.model_fields_schema(ab, extra_behavior='allow'), [{'a': 1, 'b': 'x', 'c': 3}], ['{"a": 1, "b": "x", "c": 3}'], extra=extra)
one('extras_schema', cs.model_fields_schema(ab, extra_behavior='allow', extras_schema=i), [{'a': 1, 'b': 'x', 'c': '3', 'd': 'y'}, {'a': 1, 'b': 'x', 'c': '3'}], ['{"a": 1, "b": "x", "c": "3", "d": "y"}'])
one('extras_keys_schema', cs.model_fields_schema(ab, extra_behavior='allow', extras_keys_schema=cs.str_schema(max_length=2, to_upper=True)), [{'a': 1, 'b': 'x', 'cc': 3, 'ddd': 4}, {'a': 1, 'b': 'x', 'cc': 3}], ['{"a": 1, "b": "x", "ddd": 3}'])
one('strict in the schema', cs.model_fields_schema(ab, strict=True), [{'a': 1, 'b': 'x'}, {'a': '1', 'b': 'x'}, Obj(a=1, b='x')])
one('a strict field', cs.model_fields_schema({'a': f(cs.int_schema(strict=True))}), [{'a': 1}, {'a': '1'}])

title('defaults')
fields = {'a': f(d(i, default=5)), 'b': f(d(s, default_factory=lambda: 'made')), 'c': f(d(i, default='x')), 'd': f(d(i, default='7', validate_default=True))}
one('defaults are not in the set', cs.model_fields_schema(fields), [{}, {'a': 1, 'd': 2}, {'c': 'y'}], ['{}'], [{}])
one('a wrong default', cs.model_fields_schema({'a': f(d(i, default='x', validate_default=True))}), [{}])
one('a factory that takes data', cs.model_fields_schema({'a': f(i), 'b': f(d(i, default_factory=lambda data: data['a'] + 1, default_factory_takes_data=True))}), [{'a': 1}, {'a': 'x'}, {'a': 1, 'b': 7}, {'b': 1}])
one('on_error', cs.model_fields_schema({'a': f(d(i, on_error='omit')), 'b': f(d(i, on_error='default', default=3)), 'c': f(d(i, on_error='raise', default=4))}), [{'a': 'x', 'b': 'x', 'c': 'x'}, {'a': 'x', 'b': 'x'}, {'c': 1}])

title('aliases')
al = {
    'a': f(i, validation_alias='A'),
    'b': f(i, validation_alias=['x', 'y', 0]),
    'c': f(i, validation_alias=[['p'], ['q', 1], ['r', 'k', -1]]),
}
values = [
    {'A': 1, 'x': {'y': [2]}, 'p': 3},
    {'A': 1, 'x': {'y': [2]}, 'q': [0, 3]},
    {'A': 1, 'x': {'y': [2]}, 'r': {'k': [0, 0, 3]}},
    {'A': 'u', 'x': {'y': ['v']}, 'q': [0, 'w']},
    {'a': 1, 'b': 2, 'c': 3},
    {'A': 1, 'x': {'y': []}, 'q': 'ab'},
    {'A': 1, 'x': [1], 'q': {1: 5}},
    {'A': 1, 'x': {'y': 'str'}, 'r': {'k': 'abc'}},
]
schema = cs.model_fields_schema(al, extra_behavior='forbid')
texts = ['{"A": 1, "x": {"y": [2]}, "r": {"k": [0, 3]}}', '{"A": "u", "x": {"y": ["v"]}, "p": "w", "z": 1}', '{"a": 1, "b": 2, "c": 3}']
one('by alias', schema, values, texts)
one('by_name in the call', schema, values, texts, by_name=True)
one('by_name, not by_alias', schema, values[4:5], texts[2:], by_name=True, by_alias=False)
one('neither', schema, values[4:5], by_name=False, by_alias=False)
one('by name in the config', cs.model_fields_schema(al), values[3:5], texts[2:], config={'validate_by_name': True, 'validate_by_alias': False})
one('both in the config', cs.model_fields_schema(al), values[3:5], texts[2:], config={'validate_by_name': True})
one('loc_by_alias=False', cs.model_fields_schema(al), values[3:5], texts[1:], config={'loc_by_alias': False})
one('alias and name at once', cs.model_fields_schema({'a': f(i, validation_alias='A')}, extra_behavior='allow'), [{'a': 1, 'A': 2}, {'A': 'x', 'a': 1}], by_name=True)

title('attributes')
objects = [Obj(a=1, b='x'), Obj(a='1', b='x', c=3), Obj(a='x'), SimpleNamespace(a=1, b='x'), Prop(), PropMissing(), {'a': 1, 'b': 'x'}, 1, 'x', None, (Obj(a=1), {'b': 'x'}), Obj]
one('from_attributes', cs.model_fields_schema(ab, from_attributes=True), objects)
one('from_attributes in the config', cs.model_fields_schema(ab), objects[:2], config={'from_attributes': True})
one('from_attributes in the call', cs.model_fields_schema(ab), objects[:2], from_attributes=True)
one('from_attributes, not in the call', cs.model_fields_schema(ab, from_attributes=True), objects[:2], from_attributes=False)
for extra in 'allow', 'forbid':
    one(f'from_attributes, extra {extra}', cs.model_fields_schema(ab, from_attributes=True, extra_behavior=extra), [Obj(a=1, b='x', c=3, _d=4), Prop()])
one('from_attributes, alias paths', cs.model_fields_schema({'a': f(i, validation_alias=['x', 'y', 0])}, from_attributes=True), [Obj(x=Obj(y=[1])), Obj(x={'y': [1]}), Obj(x=Obj(z=1)), Obj()])

title('validate_assignment')
v = SchemaValidator(cs.model_fields_schema({'a': f(i), 'b': f(s, frozen=True), 'c': f(d(i, default=1), validation_alias='C')}))
for name, value in ('a', '5'), ('a', 'x'), ('b', 'y'), ('zz', 1), ('c', 2), ('C', 2):
    say(f'  {name} = {value!r}', v.validate_assignment, {'a': 1, 'b': 'x'}, name, value)
for extra in 'allow', 'forbid', 'ignore':
    v = SchemaValidator(cs.model_fields_schema(ab, extra_behavior=extra, extras_schema=i if extra == 'allow' else None))
    say(f'  extra {extra}: c = "3"', v.validate_assignment, {'a': 1, 'b': 'x'}, 'c', '3')
    say(f'  extra {extra}: c = "y"', v.validate_assignment, {'a': 1, 'b': 'x'}, 'c', 'y')
say('  not a dict', v.validate_assignment, 5, 'a', 1)


def seen(value, info):
    return f'{value} {info.field_name} {info.data}'


title('info.data')
v = SchemaValidator(cs.model_fields_schema({'a': f(i), 'b': f(cs.with_info_plain_validator_function(seen)), 'c': f(cs.with_info_after_validator_function(seen, i))}))
say('  validate_python', v.validate_python, {'a': 1, 'b': 2, 'c': 3})
say('  after an error', v.validate_python, {'a': 'x', 'b': 2, 'c': 3})
say('  validate_assignment', v.validate_assignment, {'a': 1, 'b': 2, 'c': 3}, 'b', 9)

i1 = {'type': 'model-field', 'schema': {'type': 'int'}}
schemas(
    'wrong schemas',
    {'type': 'model-fields'},
    {'type': 'model-fields', 'fields': []},
    {'type': 'model-fields', 'fields': {'a': 1}},
    {'type': 'model-fields', 'fields': {'a': {}}},
    {'type': 'model-fields', 'fields': {'a': {'type': 'model-field'}}},
    {'type': 'model-fields', 'fields': {'a': {'type': 'model-field', 'schema': {'type': 'x'}}}},
    {'type': 'model-fields', 'fields': {1: i1}},
    {'type': 'model-fields', 'fields': {'a': i1}, 'extra_behavior': 'x'},
    {'type': 'model-fields', 'fields': {'a': i1}, 'extras_schema': i},
    {'type': 'model-fields', 'fields': {'a': i1}, 'extras_schema': i, 'extra_behavior': 'ignore'},
    *({'type': 'model-fields', 'fields': {'a': {**i1, 'validation_alias': alias}}} for alias in (1, [], [[]], ['a', 1.5], [1, 'a'], [['a'], []], ['a', ['b']], [['a', None]])),
    {'type': 'model-fields', 'fields': {'a': {**i1, 'frozen': 'x'}}},
)
