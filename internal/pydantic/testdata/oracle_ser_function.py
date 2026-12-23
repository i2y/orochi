from oraclelib import *

i, s, a, f = cs.int_schema(), cs.str_schema(), cs.any_schema(), cs.model_field
plain, wrap = cs.plain_serializer_function_ser_schema, cs.wrap_serializer_function_ser_schema


def with_info(v, info):
    return [v, str(info), repr(info) == str(info), info.mode, info.mode_is_json(), info.context, info.include, info.exclude, info.by_alias, info.exclude_unset, info.exclude_defaults, info.exclude_none, info.exclude_computed_fields, info.round_trip, info.serialize_as_any, info.polymorphic_serialization]


for when in 'always', 'unless-none', 'json', 'json-unless-none':
    ser(f'plain, when_used={when}', cs.any_schema(serialization=plain(lambda v: f'<{v}>', when_used=when)), [1, None, 'x'])
    ser(f'wrap, when_used={when}', cs.int_schema(serialization=wrap(lambda v, h: [h(v), 'wrapped'], when_used=when)), [1, None])
ser('return_schema', cs.any_schema(serialization=plain(lambda v: v, return_schema=i)), [1, 'x', None])
ser('a wrong return_schema for JSON', cs.any_schema(serialization=plain(lambda v: object(), return_schema=s)), [1])
ser('a return value that has no JSON', cs.any_schema(serialization=plain(lambda v: int)), [1])
z = SchemaSerializer(cs.any_schema(serialization=plain(with_info, info_arg=True)))
title('info')
for options in {}, {'mode': 'json', 'context': {'c': 1}, 'include': {'a'}, 'exclude': {'b': True}, 'by_alias': True, 'exclude_unset': True, 'exclude_defaults': True, 'exclude_none': True, 'exclude_computed_fields': True, 'round_trip': True, 'serialize_as_any': True, 'polymorphic_serialization': True}, {'mode': 'own', 'by_alias': False}:
    say(f'  {show(options)}', z.to_python, 1, **options)
say('  text', z.to_json, 1, context=5)

title('the handler of wrap')


def uses(v, h):
    out = [h(v), text(repr(h)), str(h) == repr(h)]
    for args in ('wrong',), (v, 0), (v, 'k'), (), (v, 1, 2):
        out.append(outcome(h, *args))
    return out


for schema in cs.int_schema(serialization=wrap(uses)), cs.any_schema(serialization=wrap(uses, schema=i)):
    z = SchemaSerializer(schema)
    say('  python', z.to_python, 1)
    say('  json', z.to_python, 1, mode='json')
    say('  text', z.to_json, 1)
    say('  include', z.to_python, 1, include={0})
z = SchemaSerializer(cs.list_schema(cs.int_schema(serialization=wrap(lambda v, h: h(v) + 1))))
say('  in a list', z.to_python, [1, 2, 'x'])
kept = []
z = SchemaSerializer(cs.int_schema(serialization=wrap(lambda v, h: kept.append(h) or h(v))))
say('  kept', z.to_python, 1)
say('  used later', kept[0], 5)
z = SchemaSerializer(cs.list_schema(i, serialization=wrap(lambda v, h, info: [h(v, 1), h(v), show(info.exclude)], info_arg=True)))
say('  the filter of an index', z.to_python, [1, 2], exclude={1: {0}})


def bad(v):
    raise {
        'value': ValueError('a value error'),
        'type': TypeError('a type error'),
        'serialization': PydanticSerializationError('own error'),
        'unexpected': PydanticSerializationUnexpectedValue('own warning'),
        'unexpected empty': PydanticSerializationUnexpectedValue(),
        'omit': PydanticOmit(),
        'custom': PydanticCustomError('a', 'b'),
        'recursion': RecursionError('deep'),
        'key': KeyError('k'),
    }[v]


kinds = ['value', 'type', 'serialization', 'unexpected', 'unexpected empty', 'omit', 'custom', 'recursion', 'key']
ser('plain that raises', cs.any_schema(serialization=plain(bad)), kinds)
ser('wrap that raises', cs.any_schema(serialization=wrap(lambda v, h: bad(v))), kinds[:4])
ser('omit in containers', cs.list_schema(cs.any_schema(serialization=plain(lambda v: bad('omit') if v == 2 else v))), [[1, 2, 3]])
ser('omit in a dict', cs.dict_schema(cs.any_schema(serialization=plain(lambda v: bad('omit') if v == 2 else v)), cs.any_schema(serialization=plain(lambda v: bad('omit') if v == 3 else v))), [{1: 1, 2: 2, 3: 3}])
ser('no function', cs.any_schema(serialization=plain(5)), [1])
ser('too few parameters', cs.any_schema(serialization=plain(lambda: 1)), [1])


class M(Model):
    def ser_a(self, v, info):
        return [type(self).__name__, v, info.field_name, info.mode]

    def ser_b(self, v, h, info):
        return [type(self).__name__, h(v), info.field_name]

    def ser_c(self, v):
        return -v

    def __repr__(self):
        return 'M()'


m = M()
m.__dict__.update(a=1, b=2, c=3)
m.__pydantic_fields_set__, m.__pydantic_extra__, m.__pydantic_private__ = {'a'}, None, None
schema = cs.model_schema(M, cs.model_fields_schema({
    'a': f(cs.int_schema(serialization=plain(M.ser_a, is_field_serializer=True, info_arg=True))),
    'b': f(cs.int_schema(serialization=wrap(M.ser_b, is_field_serializer=True, info_arg=True))),
    'c': f(cs.int_schema(serialization=plain(M.ser_c, is_field_serializer=True))),
}))
ser('serializers of fields', schema, [m])
ser('a field serializer outside a model', cs.any_schema(serialization=plain(M.ser_a, is_field_serializer=True, info_arg=True)), [1])
ser('of a model', cs.model_schema(M, cs.model_fields_schema({'a': f(i), 'b': f(i), 'c': f(i)}), serialization=wrap(lambda v, h: {'wrapped': h(v)})), [m])
ser('keys', cs.dict_schema(cs.any_schema(serialization=plain(lambda v: f'k{v}')), cs.int_schema(serialization=wrap(lambda v, h: h(v) * 2))), [{1: 2}])
ser('keys with a return_schema', cs.dict_schema(cs.any_schema(serialization=plain(lambda v: v + 1, return_schema=i)), a), [{1: 2}])
ser('functions of validators', cs.no_info_plain_validator_function(lambda v: v), [1, b'x'])
ser('function-wrap', cs.no_info_wrap_validator_function(lambda v, h: v, i), [1, 'x'])
ser('function-before', cs.no_info_before_validator_function(lambda v: v, i), [1, 'x'])
ser('function-after with serialization', cs.no_info_after_validator_function(lambda v: v, i, serialization=plain(str)), [1])
