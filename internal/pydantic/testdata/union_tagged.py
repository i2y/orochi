# The validator "tagged-union": how the tag is found, looked up and shown.
import collections
import enum
import functools

from oraclelib import *

i, s = cs.int_schema(), cs.str_schema()
t = cs.tagged_union_schema
f = cs.model_field


def tag(name):
    return cs.no_info_plain_validator_function(lambda v: name)


def same(v):
    return v


class E(enum.Enum):
    a = 'a'
    b = 2


class Num(enum.IntEnum):
    one = 1


class Text(str):
    pass


class Same:
    def __init__(self, name):
        self.name = name

    def __eq__(self, other):
        return self.name == getattr(other, 'name', None)

    def __hash__(self):
        return 7

    def __repr__(self):
        return f'Same({self.name})'


class NoRepr:
    def __repr__(self):
        raise RuntimeError('from __repr__')


class NoEq:
    def __eq__(self, other):
        raise RuntimeError('from __eq__')

    def __hash__(self):
        return 7

    def __repr__(self):
        return 'NoEq()'


title('tags of every kind')
tags = ['a', 'a.b', 1, 2**70, -5, 1.5, True, None, b'a', E.a, E.b, Num.one, ('x', 1), Same('q')]
for x in tags:
    if x is None:  # stands for "no tag" in the result of a function
        continue
    v = SchemaValidator(t({x: i}, lambda v: x))
    print(show(x), v.title, outcome(v.validate_python, 'bad'))
v = SchemaValidator(t({k: tag(f'choice {show(k)}') for k in tags}, same))
for x in ['a', Text('a'), 1, True, 1.0, 2**70, -5, 1.5, None, b'a', bytearray(b'a'), E.a, E.b, Num.one, ('x', 1), ['x', 1], Same('q'), Same('r'), 'zz', {}, NoEq()]:
    print(f'  {show(x)} -> {outcome(v.validate_python, x)}')
one('equal tags: the last wins', t({1: tag('1'), 2: tag('2')}, same), [1, 1.0, True, Num.one, '1'])
one('bool tags', t({True: tag('T'), False: tag('F')}, same), [1, 0, True, False, 1.0, 'true', 'x'])

title('where the tag is')


class Dict(dict):
    def __getitem__(self, k):
        return 'b'

    def __repr__(self):
        return 'Dict()'


class Attrs:
    kind = 'a'
    nested = {'kind': 'b'}
    items = ['a', 'b']

    def __repr__(self):
        return 'Attrs()'


class Get:
    def __getattr__(self, name):
        raise KeyError(name)

    def __repr__(self):
        return 'Get()'


choices = {'a': tag('A'), 'b': tag('B')}
inputs = [{'kind': 'a'}, collections.UserDict(kind='a'), Dict(kind='a'), Attrs(), Get(), (Attrs(), {'kind': 'b'}), (1, {'kind': 'b'}), 5, 'a', None, [], b'x']
for options in {}, {'strict': True}, {'from_attributes': True}, {'from_attributes': False}, {'from_attributes': False, 'strict': True}:
    v = SchemaValidator(t(choices, 'kind', **options))
    print(' ', options)
    for x in inputs:
        for more in {}, {'from_attributes': True}, {'from_attributes': False}, {'strict': True}:
            print(f'    {show(x)} {more} -> {outcome(v.validate_python, x, **more)}')
one('in the config', t(choices, 'kind'), [{'kind': 'a'}, Attrs()], config={'from_attributes': False})
for path in ['nested', 'kind'], ['items', 0], ['items', -1], ['items', 5], ['items', -3], ['items', 'x'], [['none'], ['nested', 'kind']], [['items', 7], ['kind']]:
    one(f'path {path}', t(choices, path), [Attrs(), {'nested': {'kind': 'a'}, 'items': ('b', 'a')}, {'nested': 'kind', 'items': 'ab'}, {}], ['{"nested": {"kind": "b"}, "items": ["b"]}', '{"items": {"x": "a"}}', '{"kind": "b"}'], [{'nested': {'kind': 'a'}}, {'items': {'x': 'b'}}])
one('tags in JSON', t(choices, 'kind'), (), ['{"kind": "a", "kind": "b"}', '{"kind": {"a": 1}}', '{"kind": ["a"]}', '{"kind": 1.5}', '{"kind": 100000000000000000000}'])
one('strings', t(choices, 'kind'), (), (), [{'kind': 'a'}, {'kind': {'a': 'b'}}, {}, 'a'])

title('a function')


def named_function(v):
    if v == 'omit':
        raise PydanticOmit
    if v == 'default':
        raise PydanticUseDefault
    raise PydanticCustomError('x', 'y')


for x in 'omit', 'default', 'custom':
    say(x, SchemaValidator(cs.list_schema(cs.with_default_schema(t(choices, named_function), default=1))).validate_python, [x])


class Callable:
    __name__ = 'the name'

    def __call__(self, v):
        return v


one('an object with a name', t(choices, Callable()), ['a', 'c'])
one('a builtin', t({3: tag('three')}, len), ['abc', 'ab', 5])
one('a class', t({'5': tag('five')}, str), [5, '5', 6], ['5', '"5"'])


def printing(v):
    print('   sees', show(v))


one('a function sees Python objects', t(choices, printing), [{'a': 1}], ['{"a": [1, null]}'], [{'a': 'b'}])
say('a partial has no name', SchemaValidator, t(choices, functools.partial(named_function)))

title('errors')
one('an outer location', cs.dict_schema(s, cs.list_schema(t({'a': cs.model_fields_schema({'x': f(i)}), 5: tag('5')}, 'kind'))), [{'k': [{'kind': 'a', 'x': 'y'}, {'kind': 'b'}, {}, 1, {'kind': 5}]}])
one('no choices', t({}, 'kind'), [{'kind': 'a'}, {}])
one('tags as text', t(choices, 'kind'), [{'kind': 'q' * 60}, {'kind': "it's"}, {'kind': 'a\nb'}])
one('in a union', cs.union_schema([t({'a': cs.model_fields_schema({'x': f(i)})}, 'kind'), i]), [{'kind': 'a', 'x': 'z'}, {'kind': 'b'}, 'x', '5'])
one('omit in a choice', cs.list_schema(t({'a': cs.with_default_schema(i, on_error='omit')}, 'kind')), [[{'kind': 'a'}]])
say('a tag without repr', SchemaValidator, t({NoRepr(): i}, 'kind'))
schemas(
    'wrong schemas',
    {'type': 'tagged-union', 'choices': [i], 'discriminator': 'x'},
    {'type': 'tagged-union', 'choices': {'a': i}, 'discriminator': [1]},
    {'type': 'tagged-union', 'choices': {'a': i}, 'discriminator': [[]]},
    {'type': 'tagged-union', 'choices': {'a': i}, 'discriminator': [['a', 1.5]]},
    {'type': 'tagged-union', 'choices': {'a': i}, 'discriminator': ['a', None]},
    {'type': 'tagged-union', 'choices': {'a': i}, 'discriminator': ('a',)},
    {'type': 'tagged-union', 'choices': {'a': i}, 'discriminator': 'x', 'from_attributes': 1},
    {'type': 'tagged-union', 'choices': {'a': i}, 'discriminator': 'x', 'custom_error_type': 'less_than'},
    classes=[SchemaValidator],
)
for d in 'k', ['a', 'b', -1], [['a'], ['b', 0]], len:
    print(outcome(SchemaValidator(t({'a': i, 'b': s}, d)).validate_python, {}))
