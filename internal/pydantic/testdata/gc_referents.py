"""What gc.get_referents gives for validators, serializers and the objects that share their trees; classes that hold their own are freed."""
import enum
import gc
import weakref

from oraclelib import *


class M:
    __slots__ = '__dict__', '__pydantic_extra__', '__pydantic_fields_set__', '__pydantic_private__'


class D:
    pass


class E(enum.Enum):
    a = 'x'
    b = 'y'


def f(v, *a):
    return v


def g(*a):
    return 1


i = cs.int_schema()


def fields(**k):
    return cs.model_fields_schema({n: cs.model_field(s) for n, s in k.items()})


schemas = dict(
    model=cs.model_schema(M, fields(x=i), post_init='pi'), custom=cs.model_schema(M, fields(x=i), custom_init=True), root=cs.model_schema(M, i, root_model=True),
    before=cs.no_info_before_validator_function(f, i), after=cs.no_info_after_validator_function(f, i), wrap=cs.with_info_wrap_validator_function(f, i), plain=cs.no_info_plain_validator_function(f),
    default=cs.with_default_schema(i, default=D), factory=cs.with_default_schema(i, default_factory=g), isinst=cs.is_instance_schema(D), issub=cs.is_subclass_schema(D),
    enum=cs.enum_schema(E, list(E)), literal=cs.literal_schema([E.a, 'x', 5]), lst=cs.list_schema(cs.is_instance_schema(D)), dct=cs.dict_schema(cs.is_instance_schema(D), cs.is_instance_schema(M)),
    union=cs.union_schema([cs.is_instance_schema(D), cs.is_instance_schema(M)]), tagged=cs.tagged_union_schema({'a': fields(x=cs.is_instance_schema(D)), 'b': fields(x=i)}, discriminator=g), tagged2=cs.tagged_union_schema({'a': fields(x=cs.is_instance_schema(D))}, discriminator='x'),
    args=cs.arguments_schema([cs.arguments_parameter('a', cs.is_instance_schema(D))]), call=cs.call_schema(cs.arguments_schema([]), f), dc=cs.dataclass_schema(D, cs.dataclass_args_schema('D', [cs.dataclass_field('x', i)]), ['x']),
    td=cs.typed_dict_schema({'x': cs.typed_dict_field(cs.is_instance_schema(D))}, cls=D), defs=cs.definitions_schema(cs.definition_reference_schema('r'), [cs.nullable_schema(cs.is_instance_schema(D), ref='r')]),
    chain=cs.chain_schema([cs.is_instance_schema(D), i]), json=cs.json_schema(cs.is_instance_schema(D)), gen=cs.generator_schema(cs.is_instance_schema(D)), custom_error=cs.custom_error_schema(i, 't', custom_error_message='m', custom_error_context={'a': 1}),
    lax=cs.lax_or_strict_schema(cs.is_instance_schema(D), i), jp=cs.json_or_python_schema(cs.is_instance_schema(D), i),
    sf=cs.any_schema(serialization=cs.plain_serializer_function_ser_schema(f, when_used='json')), sw=cs.any_schema(serialization=cs.wrap_serializer_function_ser_schema(f, schema=i)),
    computed=cs.model_schema(M, cs.model_fields_schema({'x': cs.model_field(i, serialization_exclude_if=g)}, computed_fields=[cs.computed_field('c', cs.any_schema())])),
)
names = {id(x): n for n, x in (('M', M), ('D', D), ('E', E), ('E.a', E.a), ('E.b', E.b), ('f', f), ('g', g), ('SchemaValidator', SchemaValidator), ('SchemaSerializer', SchemaSerializer))}


def referents(x):
    """The names of the classes, functions and members of an Enum among the referents: orochi gives also strs and ints, and no dict of its own."""
    return sorted({names[id(r)] for r in gc.get_referents(x) if id(r) in names})


for name, schema in schemas.items():
    for c in SchemaValidator, SchemaSerializer:
        say(f'{name} {c.__name__}', lambda: referents(c(schema)))

title('objects that share a tree')
shared = []


def wrap(v, handler):
    shared.append(handler)
    return handler(v)


SchemaValidator(cs.no_info_wrap_validator_function(wrap, cs.is_instance_schema(D))).validate_python(D())
shared.append(SchemaValidator(cs.generator_schema(cs.is_instance_schema(D))).validate_python([D()]))
SchemaSerializer(cs.any_schema(serialization=cs.wrap_serializer_function_ser_schema(wrap, schema=schemas['sf']))).to_python(1)
shared.append(SchemaSerializer(cs.generator_schema(schemas['sf'])).to_python(iter([1])))
for x in shared:
    print(type(x).__name__, [n for n in referents(x) if n in ('D', 'f')])

title('classes that hold their own validator and serializer')


def make():
    class Model(M):
        pass

    s = cs.model_schema(Model, fields(x=cs.no_info_wrap_validator_function(lambda v, h, c=Model: h(v), i), y=cs.nullable_schema(cs.definition_reference_schema('m'))), ref='m')
    s = cs.definitions_schema(cs.definition_reference_schema('m'), [s])
    Model.v, Model.s = SchemaValidator(s), SchemaSerializer(s)
    m = Model.v.validate_python({'x': 1, 'y': {'x': 2, 'y': None}})
    return weakref.ref(Model), Model.s.to_json(m)


made = [make() for _ in range(100)]
for _ in range(3):
    gc.collect()
print(made[0][1], sum(r() is not None for r, _ in made))
