from enum import Enum, IntEnum

from oraclelib import *

i, s = cs.int_schema(), cs.str_schema()
f = cs.model_field


class K(str, Enum):
    a = 'a'


class N(IntEnum):
    one = 1


class A(Model):
    pass


class B(Model):
    pass


class Obj:
    def __init__(self, **k):
        self.__dict__.update(k)

    def __repr__(self):
        return f'Obj({self.__dict__})'


class Raises:
    @property
    def kind(self):
        raise RuntimeError('from kind')

    def __repr__(self):
        return 'Raises()'


def td(**fields):
    return cs.typed_dict_schema({k: cs.typed_dict_field(x) for k, x in fields.items()})


one_, two = td(kind=cs.literal_schema(['a']), x=i), td(kind=cs.literal_schema(['b']), y=s)
choices = {'a': one_, 'b': two}
py = [{'kind': 'a', 'x': 1}, {'kind': 'b', 'y': 'z'}, {'kind': 'a', 'x': 'u'}, {'kind': 'a', 'y': 1}, {'kind': 'c'}, {'x': 1}, {'kind': None}, {'kind': 1}, {'kind': [1]}, {'kind': K.a, 'x': 1}, {'kind': b'a', 'x': 1}, {}, 1, None, 'a', []]
js = ['{"kind": "a", "x": 1}', '{"kind": "a", "x": "u"}', '{"kind": "c"}', '{"kind": 1}', '{"x": 1}', '{"kind": null}', '1', '[]']
check('discriminator is a key', cs.tagged_union_schema(choices, 'kind'), py, js, [{'kind': 'a', 'x': '1'}, {'kind': 'z'}, 'a'])
check('int tags', cs.tagged_union_schema({1: td(kind=i), 2: td(kind=i, x=i)}, 'kind'), [{'kind': 1}, {'kind': '1'}, {'kind': 1.0}, {'kind': True}, {'kind': N.one}, {'kind': 2}, {'kind': 3}], ['{"kind": 1}', '{"kind": "1"}', '{"kind": 1.0}', '{"kind": true}'], [{'kind': '1'}])
one('enum tags', cs.tagged_union_schema({K.a: one_, N.one: td(kind=i)}, 'kind'), [{'kind': K.a, 'x': 1}, {'kind': 'a', 'x': 1}, {'kind': 1}, {'kind': N.one}, {'kind': 'z'}])
one('mixed tags', cs.tagged_union_schema({'a': i, 1: s, None: s, True: s, 1.5: s}, lambda v: v), ['a', 1, None, True, 1.5, 2])
one('a path', cs.tagged_union_schema(choices, ['meta', 'kind']), [{'meta': {'kind': 'a'}, 'x': 1}, {'meta': {}}, {}, {'meta': {'kind': 'q'}}])
one('several paths', cs.tagged_union_schema(choices, [['kind'], ['kinds', 0], ['kinds', 'k']]), [{'kind': 'a', 'x': 1}, {'kinds': ['b'], 'y': 'q'}, {'kinds': {'k': 'a'}}, {'z': 1}, {'kind': 'q'}], ['{"kinds": ["b"]}'])


def kind(v):
    if v == 'raise':
        raise RuntimeError('from the function')
    if v == 'value':
        raise ValueError('from the function')
    return 'a' if isinstance(v, int) else 'b' if isinstance(v, str) else None if v is None else 'other'


one('a function', cs.tagged_union_schema({'a': i, 'b': s}, kind), [1, 'x', None, [], 'raise', 'value'], ['1', '"x"', 'null', '[1]'], ['x'])
model = {'a': cs.model_schema(A, cs.model_fields_schema({'kind': f(s), 'x': f(i)})), 'b': cs.model_schema(B, cs.model_fields_schema({'kind': f(s)}))}


def made(cls, **k):
    m = cls()
    m.__dict__.update(k)
    m.__pydantic_fields_set__ = set(k)
    m.__pydantic_extra__ = m.__pydantic_private__ = None
    return m


instances = [once('A', lambda: made(A, kind='a', x=1)), once('B', lambda: made(B, kind='b')), once('B as a', lambda: made(B, kind='a')), once('A()', A), {'kind': 'a', 'x': '5'}]
one('models', cs.tagged_union_schema(model, 'kind'), instances)
one('from_attributes=False', cs.tagged_union_schema(model, 'kind', from_attributes=False), instances)
one('from_attributes', cs.tagged_union_schema({'a': cs.model_fields_schema({'x': f(i)}, from_attributes=True)}, 'kind', from_attributes=True), [Obj(kind='a', x=1), Obj(kind='z'), Obj(x=1), Raises()])
one('strict', cs.tagged_union_schema(choices, 'kind', strict=True), [{'kind': 'a', 'x': '1'}, {'kind': 'a', 'x': 1}])
one('nested', cs.tagged_union_schema({'a': cs.tagged_union_schema({'1': td(kind=s, sub=s)}, 'sub'), 'b': two}, 'kind'), [{'kind': 'a', 'sub': '1'}, {'kind': 'a', 'sub': '2'}, {'kind': 'a'}, {'kind': 'a', 'sub': '1', 'q': 1}])
one('one choice', cs.tagged_union_schema({'a': one_}, 'kind'), [{'kind': 'z'}, {'kind': 'a'}])
one('custom error', cs.tagged_union_schema(choices, 'kind', custom_error_type='my_error', custom_error_message='Bad {what}', custom_error_context={'what': 1}), [{'kind': 'z'}, {}, 1, {'kind': 'a'}])
one('custom known error', cs.tagged_union_schema(choices, 'kind', custom_error_type='missing'), [{'kind': 'z'}])
print(SchemaValidator(cs.tagged_union_schema(choices, 'kind')).title)
print(SchemaValidator(cs.tagged_union_schema({'a': i, 'b': s}, kind)).title)
schemas(
    'wrong schemas',
    {'type': 'tagged-union'},
    {'type': 'tagged-union', 'choices': choices},
    {'type': 'tagged-union', 'choices': {}, 'discriminator': 'x'},
    {'type': 'tagged-union', 'choices': {'a': 1}, 'discriminator': 'x'},
    {'type': 'tagged-union', 'choices': {'a': 'b', 'b': i}, 'discriminator': 'x'},
    {'type': 'tagged-union', 'choices': {'a': i}, 'discriminator': 1},
    {'type': 'tagged-union', 'choices': {'a': i}, 'discriminator': []},
)
