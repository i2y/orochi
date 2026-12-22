# The repr of a SchemaSerializer: the Debug format of every serializer.
import dataclasses
import enum
import re

from pydantic_core import SchemaSerializer, core_schema as cs


class A:
    pass


@dataclasses.dataclass
class D:
    a: int


class E(enum.Enum):
    a = 1


def f(*a):
    pass


def show(name, schema, config=None):
    try:
        r = repr(SchemaSerializer(schema, config))
    except Exception as e:
        r = type(e).__name__ + ' ' + str(e)
    print('==', name)
    print(re.sub(r'(?s)lookup: PyHashTable.*?choices: UnionChoices', 'lookup: .. choices: UnionChoices', re.sub(r'0x[0-9a-f]+', '0x..', r)))
i = cs.int_schema()
for t in ('none','int','bool','float','str','bytes','decimal','uuid','url','multi-host-url','datetime','date','time','timedelta','complex','any','missing-sentinel','ellipsis','fraction'):
    show(t, {'type': t})
show('float strings', {'type': 'float'}, {'ser_json_inf_nan': 'strings'})
show('bytes', {'type': 'bytes'}, {'ser_json_bytes': 'base64'})
show('timedelta', {'type': 'timedelta'}, {'ser_json_timedelta': 'float'})
show('datetime', {'type': 'datetime'}, {'ser_json_temporal': 'seconds'})
show('nullable', cs.nullable_schema(i))
show('default', cs.with_default_schema(i, default=3))
show('default factory', cs.with_default_schema(i, default_factory=list))
show('list', cs.list_schema(i))
show('list filter', cs.list_schema(i, serialization=cs.filter_seq_schema(include={1}, exclude={2})))
show('set', cs.set_schema(i))
show('frozenset', cs.frozenset_schema(i))
show('gen', cs.generator_schema(i))
for t in ('deque', 'ordered-dict', 'counter'):
    show(t, {'type': t})
show('dict', cs.dict_schema(i, i))
show('dict filter', cs.dict_schema(serialization=cs.filter_dict_schema(include={1})))
show('tuple', cs.tuple_schema([i, i], variadic_item_index=1))
show('tuple2', cs.tuple_schema([i]))
show('union', cs.union_schema([i, cs.str_schema()]))
show('tagged', cs.tagged_union_schema({'a': i, 'b': cs.str_schema()}, 'k'))
show('tagged path', cs.tagged_union_schema({'a': i, 'b': cs.str_schema()}, [['k', 1], ['x']]))
show('literal', cs.literal_schema([1]))
show('literal s', cs.literal_schema(['a']))
show('literal o', cs.literal_schema([None]))
show('enum', cs.enum_schema(E, [E.a]))
show('enum int', cs.enum_schema(E, [E.a], sub_type='int'))
show('format', cs.any_schema(serialization=cs.format_ser_schema('.2f')))
show('to-string', cs.any_schema(serialization=cs.to_string_ser_schema(when_used='always')))
show('json', cs.json_schema(i))
show('jop', cs.json_or_python_schema(i, cs.str_schema()))
show('plain', cs.int_schema(serialization=cs.plain_serializer_function_ser_schema(f, when_used='json')))
show('wrap', cs.int_schema(serialization=cs.wrap_serializer_function_ser_schema(f, info_arg=True)))
show('model', cs.model_schema(A, cs.model_fields_schema({'a': cs.model_field(i)})))
show('model2', cs.model_schema(A, cs.model_fields_schema({'a': cs.model_field(i, serialization_alias='b', serialization_exclude_if=f)}, extras_schema=i, computed_fields=[cs.computed_field('c', i, alias='q')]), config={'extra_fields_behavior': 'allow', 'polymorphic_serialization': True, 'serialize_by_alias': True}))
show('model x', cs.model_schema(A, cs.model_fields_schema({'a': cs.model_field(i, serialization_exclude=True)}), root_model=True))
show('typed-dict', cs.typed_dict_schema({'a': cs.typed_dict_field(i)}))
show('dataclass', cs.dataclass_schema(D, cs.dataclass_args_schema('D', [cs.dataclass_field('a', i)]), ['a']))
show('defs', cs.definitions_schema(cs.list_schema(cs.definition_reference_schema('x')), [cs.nullable_schema(cs.definition_reference_schema('x'), ref='x')]))
show('named-tuple', {'type': 'named-tuple', 'cls': D, 'fields': []})

s = SchemaSerializer(cs.union_schema([i, cs.str_schema()], ref='u'))
print(str(s) == repr(s), format(s) == repr(s))
tagged = SchemaSerializer(cs.tagged_union_schema({'a': i, 'b': cs.str_schema()}, 'k'))
tagged.to_python(5, warnings=False)
print('uninit' in repr(tagged))
A.__pydantic_complete__ = True
A.__pydantic_serializer__ = SchemaSerializer(cs.model_schema(A, cs.model_fields_schema({})))
show('prebuilt', cs.list_schema(cs.model_schema(A, cs.model_fields_schema({}))))
