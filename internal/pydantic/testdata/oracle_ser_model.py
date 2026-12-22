import dataclasses
from collections import namedtuple

from oraclelib import *

i, s, a, f = cs.int_schema(), cs.str_schema(), cs.any_schema(), cs.model_field
d = cs.with_default_schema


class A(Model):
    pass


class SubA(A):
    pass


class B(Model):
    pass


def new(cls, fields_set=None, extra=None, **values):
    m = cls()
    m.__dict__.update(values)
    m.__pydantic_fields_set__ = set(values) if fields_set is None else fields_set
    m.__pydantic_extra__ = extra
    m.__pydantic_private__ = None
    return m


fields = {
    'a': f(i),
    'b': f(d(s, default='B'), serialization_alias='bee'),
    'c': f(d(a, default=None)),
    'x': f(d(i, default=9), serialization_exclude=True),
    'y': f(d(i, default=0), serialization_exclude_if=lambda v: v == 0),
}
schema = cs.model_schema(A, cs.model_fields_schema(fields))
full = new(A, a=1, b='q', c=[1, {'k': None}], x=5, y=3)
part = new(A, {'a'}, a=1, b='B', c=None, x=9, y=0)
ser('model', schema, [full, part, new(SubA, a=1), new(B, a=1), {'a': 1}, 1, None, new(A, a='wrong', b=5)])
z = SchemaSerializer(schema)
title('options')
combinations = [
    {'by_alias': True}, {'by_alias': False}, {'exclude_unset': True}, {'exclude_defaults': True}, {'exclude_none': True}, {'round_trip': True}, {'include': {'a', 'b'}}, {'include': {'bee'}}, {'exclude': {'a'}}, {'exclude': {'a': True, 'c': {0}}},
    {'include': {'c': {1: {'k'}}}}, {'include': {'a', 'x'}}, {'include': {'a', 'c'}, 'exclude': {'a'}}, {'exclude_none': True, 'by_alias': True, 'exclude_unset': True}, {'include': {}}, {'include': {'zz'}}, {'exclude': {'__all__'}}, {'include': {'__all__'}}, {'mode': 'other'},
]
for options in combinations:
    for name, m in ('full', full), ('part', part):
        say(f'  {show(options)} {name}', z.to_python, m, **options)
        if 'mode' not in options:
            say('    text', z.to_json, m, **options)
ser('serialize_by_alias in the config', schema, [full], {'serialize_by_alias': True})
say('  by_alias=False wins', SchemaSerializer(schema, {'serialize_by_alias': True}).to_python, full, by_alias=False)
ser('the config of the model', cs.model_schema(A, cs.model_fields_schema(fields), config={'serialize_by_alias': True}), [full])

title('extra')
ex = cs.model_schema(A, cs.model_fields_schema({'a': f(i)}, extra_behavior='allow'))
x = SchemaSerializer(ex)
m = new(A, extra={'e': b'x', 'n': None, 'z': [1]}, a=1)
for options in {}, {'mode': 'json'}, {'exclude_none': True}, {'include': {'e'}}, {'exclude': {'e', 'a'}}, {'exclude_unset': True}, {'exclude_defaults': True}:
    say(f'  {show(options)}', x.to_python, m, **options)
say('  text', x.to_json, m)
x = SchemaSerializer(cs.model_schema(A, cs.model_fields_schema({'a': f(i)}, extra_behavior='allow', extras_schema=i)))
say('  extras_schema', x.to_python, new(A, extra={'e': 5, 'f': 'wrong'}, a=1))
say('  no extra attribute', x.to_python, new(A, a=1))

title('computed fields')


class C(Model):
    @property
    def area(self):
        return self.a * 2

    @property
    def none(self):
        return None

    @property
    def fails(self):
        raise ValueError('from the property')


def computed(*c):
    return SchemaSerializer(cs.model_schema(C, cs.model_fields_schema({'a': f(i)}, computed_fields=list(c))))


x = computed(cs.computed_field('area', i, alias='Area'), cs.computed_field('none', a))
m = new(C, a=3)
for options in {}, {'by_alias': True}, {'exclude_none': True}, {'include': {'area'}}, {'exclude': {'area'}}, {'exclude_computed_fields': True}, {'round_trip': True}, {'exclude_unset': True}, {'exclude_defaults': True}:
    say(f'  {show(options)}', x.to_python, m, **options)
    say('    text', x.to_json, m, **options)
x = computed(cs.computed_field('area', s))
say('  a wrong type', x.to_python, m)
say('  a wrong type, text', x.to_json, m)
x = computed(cs.computed_field('fails', s))
say('  a property that raises', x.to_python, m)
say('  a property that raises, text', x.to_json, m)
say('  a property that is not there', computed(cs.computed_field('nope', s)).to_python, m)
say('  serialization_exclude_if', computed(cs.computed_field('area', i, serialization_exclude_if=lambda v: v == 6)).to_python, m)

title('subclasses')
sub_schema = cs.model_schema(SubA, cs.model_fields_schema({'a': f(i), 'more': f(i)}))
SubA.__pydantic_serializer__ = SchemaSerializer(sub_schema)
sub = new(SubA, a=1, more=2)
outer = SchemaSerializer(cs.model_schema(B, cs.model_fields_schema({'n': f(cs.model_schema(A, cs.model_fields_schema({'a': f(i)})))})))
for options in {}, {'serialize_as_any': True}, {'polymorphic_serialization': True}, {'polymorphic_serialization': False}, {'serialize_as_any': True, 'polymorphic_serialization': False}:
    say(f'  {options}', outer.to_python, new(B, n=sub), **options)
    say('    text', outer.to_json, new(B, n=sub), **options)
say('  in the config', SchemaSerializer(cs.model_schema(A, cs.model_fields_schema({'a': f(i)})), {'polymorphic_serialization': True}).to_python, sub)
say('  another class without a serializer', outer.to_python, new(B, n=new(B, n=1)))

title('root model')
root = SchemaSerializer(cs.model_schema(A, cs.list_schema(i), root_model=True))
r = new(A, root=[1, 2])
say('  python', root.to_python, r)
say('  text', root.to_json, r)
say('  exclude', root.to_python, r, exclude={0})
say('  wrong', root.to_python, new(A, root='x'))
say('  exclude_unset', root.to_python, new(A, set(), root=[1]), exclude_unset=True)
say('  as key', SchemaSerializer(cs.dict_schema(cs.model_schema(A, i, root_model=True), i)).to_json, {new(A, root=5): 1})

title('typed-dict')
tf = cs.typed_dict_field
td = SchemaSerializer(cs.typed_dict_schema({'a': tf(i), 'b': tf(d(s, default='B'), serialization_alias='bee', required=False), 'c': tf(a, serialization_exclude=True, required=False), 'y': tf(i, serialization_exclude_if=lambda v: v == 0, required=False)}))
for value in {'a': 1}, {'a': 1, 'b': 'B', 'c': 5, 'y': 0}, {'b': 'q', 'y': 1}, {'a': 1, 'zz': 1}, {}, 1, {'a': 'x'}:
    say(f'  {value}', td.to_python, value)
    say('    text', td.to_json, value, by_alias=True)
for options in {'exclude_defaults': True}, {'exclude_none': True}, {'include': {'a'}}, {'exclude': {'b'}}:
    say(f'  {show(options)}', td.to_python, {'a': 1, 'b': 'B', 'y': 1}, **options)
td = SchemaSerializer(cs.typed_dict_schema({'a': tf(i)}, extra_behavior='allow'))
say('  extra', td.to_python, {'a': 1, 'zz': b'x'}, mode='json')

title('dataclass')


@dataclasses.dataclass
class D:
    a: int
    b: str = 'B'


@dataclasses.dataclass
class SubD(D):
    c: int = 0


df = cs.dataclass_field
args = cs.dataclass_args_schema('D', [df('a', i), df('b', d(s, default='B'), serialization_alias='bee'), df('p', i, init_only=True)])
dc = SchemaSerializer(cs.dataclass_schema(D, args, ['a', 'b']))
for value in D(1), SubD(1, 'x', 5), D('x'), 1, {'a': 1}:
    say(f'  {show(value)}', dc.to_python, value)
    say('    text', dc.to_json, value, by_alias=True)
for options in {'exclude_defaults': True}, {'include': {'a'}}, {'exclude': {'a'}}, {'serialize_as_any': True}, {'exclude_unset': True}, {'polymorphic_serialization': True}:
    say(f'  {show(options)}', dc.to_python, SubD(1), **options)

title('named-tuple')
P = namedtuple('P', 'x y')
nt = SchemaSerializer(cs.named_tuple_schema(P, [cs.named_tuple_field('x', i), cs.named_tuple_field('y', s)]))
for value in P(1, 'a'), P('x', 2), (1, 'a'), 1:
    say(f'  {show(value)}', nt.to_python, value)
    say('    json', nt.to_python, value, mode='json')
    say('    text', nt.to_json, value)
say('  include', nt.to_python, P(1, 'a'), include={0})
