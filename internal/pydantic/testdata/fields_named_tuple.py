"""named-tuple: tuples, iterators, instances, dicts, classes that do not work, and wrong schemas."""

from collections import UserDict, deque, namedtuple

from oraclelib import *

f, a, i, s = cs.named_tuple_field, cs.any_schema(), cs.int_schema(), cs.str_schema()
d = cs.with_default_schema
P = namedtuple('P', 'a b')


class SubP(P):
    pass


def wrong(*items):
    """What SchemaValidator says to each schema."""
    title('wrong schemas')
    for schema in items:
        print(' ', show(schema))
        if make(SchemaValidator, schema):
            print('    built')


class S(str):
    pass


class Items:
    def __init__(self, *items):
        self.items = items

    def __iter__(self):
        for x in self.items:
            if isinstance(x, Exception):
                raise x
            yield x

    def __repr__(self):
        return 'Items()'


class NoIter:
    def __iter__(self):
        raise RuntimeError('iter')

    def __repr__(self):
        return 'NoIter()'


def endless():
    n = 0
    while True:
        yield n
        n += 1


two = cs.named_tuple_schema(P, [f('a', i), f('b', d(i, default=7))])
one('iterators', two, [
    Items(1, 2), Items(1), Items(), Items('x', 'y'), Items(1, 2, 3), Items(1, ValueError('v')), Items(ValueError('v')), Items('x', ValueError('v')), Items(1, 2, ValueError('v')), NoIter(),
    once('endless', endless), once('zip', lambda: zip([1], [2])), once('map', lambda: map(int, ['1', 'x'])), deque([1, 2, 3]), {1}, frozenset([1]), range(2), {1: 2}.keys(), {1: 2}.values(), b'ab', bytearray(b'ab'), 'ab', S('ab'),
])
one('dicts', two, [{'a': 1, 'b': 2}, {'a': 1, 5: 6}, {'a': 1, S('c'): 6}, {S('a'): 1}, once('UserDict', lambda: UserDict(a=1)), {'a': 1, None: 2}, {'c': 1, 'e': 2}], ['{"a": 1, "a": "x"}', '{"a": 1, "c": 1, "c": 2}'], [{'a': '1', 'b': 'x'}, {'a': '1', 5: '2'}, {'a': 1}, {'a': '1', 'c': '2'}, {'a': '1', 'c': 2}])
for x in {'a': 1, '\ud800': 1}, {'a': 1, S('\ud800'): 1}:
    for m in SchemaValidator(two).validate_python, SchemaValidator(two).validate_strings:
        print(ascii(x), '->', ascii(outcome(m, x)))
one('strict makes no difference', two, [[1, 2], ['1', 2], {'a': 1}, P(1, 2)], ['[1]'], strict=True)


def log(tag, result=None):
    def fn(value, info):
        print('     ', tag, show(value), show(info.data), info.field_name, info.mode)
        if result is not None:
            raise result
        return value

    return fn


def plain(tag, result=None):
    return cs.with_info_plain_validator_function(log(tag, result))


one('data', cs.named_tuple_schema(P, [f('a', plain('a')), f('b', plain('b'))]), [(1, 2), {'a': 1, 'b': 2}, P(1, 2)], ['[1, 2]', '{"a": 1, "b": 2}'])
one('data of the outer validator', cs.typed_dict_schema({'x': cs.typed_dict_field(i), 'y': cs.typed_dict_field(cs.named_tuple_schema(P, [f('a', plain('a')), f('b', plain('b'))]))}), [{'x': 1, 'y': (1, 2)}])
for tag, e in ('omit', PydanticOmit()), ('use default', PydanticUseDefault()), ('value', ValueError('v')), ('runtime', RuntimeError('r')):
    one(tag, cs.named_tuple_schema(P, [f('a', plain('a', e)), f('b', plain('b'))]), [(1, 2), {'a': 1, 'b': 2}])
one('wrong defaults', cs.named_tuple_schema(P, [f('a', i), f('b', d(i, default='x', validate_default=True))]), [('x',), (1,), {'a': 1}, {'a': 'x'}, P('x', 'y')])
one('a factory that raises', cs.named_tuple_schema(P, [f('a', i), f('b', d(i, default_factory=lambda: 1 / 0))]), [(1,), {'a': 1}, (1, 2)])

names = [f('a', i, validation_alias='b'), f('b', i, validation_alias=['c', 0])]
for loc_by_alias in True, False:
    one(f'loc_by_alias={loc_by_alias}', cs.named_tuple_schema(P, names), [{'b': 'x', 'c': ['y']}, {}, {'b': 1}, ('x', 'y'), ('x',), P('x', 'y')], config={'loc_by_alias': loc_by_alias})
one('by name', cs.named_tuple_schema(P, names), [{'a': 1, 'b': 2}, {'b': 1, 'c': [2]}], by_name=True)
one('no lookup at all', cs.named_tuple_schema(P, names), [{'a': 1, 'b': 2}, (1, 2)], by_name=False, by_alias=False)
one('revalidated instances', two, [P('1', 2), SubP('1', 2), P(1, None), tuple.__new__(P, (1,)), tuple.__new__(P, (1, 2, 3))])
one('partial validation is off', cs.named_tuple_schema(P, [f('a', i), f('b', cs.list_schema(i))]), [(1, [1, 'x']), {'a': 1, 'b': [1, 'x']}], ['[1, [1, "x"]]'], allow_partial=True)

title('classes')


class Raises(P):
    def __new__(cls, a, b):
        raise a


one('__new__ raises', cs.named_tuple_schema(Raises, [f('a', a), f('b', a)]), [once(type(e).__name__, lambda e=e: (e, 1)) for e in (ValueError('v'), AssertionError('a'), TypeError('t'), PydanticOmit(), PydanticUseDefault(), PydanticCustomError('kind', 'text'))])


class Lies:
    __class__ = P

    def __iter__(self):
        return iter(('1', 2))


one('an object that says it is an instance', two, [once('Lies()', Lies)])
one('too few fields', cs.named_tuple_schema(P, [f('a', i)]), [(1,), P(1, 2)])
one('no fields', cs.named_tuple_schema(P, []), [(), (1,), {}, {'a': 1}])
Q = namedtuple('Q', 'a b')
one('union', cs.union_schema([cs.named_tuple_schema(P, [f('a', i), f('b', i)]), cs.named_tuple_schema(Q, [f('a', i), f('b', i)]), cs.list_schema(i)]), [P(1, 2), Q(1, 2), (1, 2), [1, 2], {'a': 1, 'b': 2}], ['[1, 2]'])

title('names')
for more in {}, {'cls_name': 'Name'}:
    print(SchemaValidator({**two, **more}).title)
nt = {'type': 'named-tuple', 'cls': P, 'fields': []}
field = {'type': 'named-tuple-field', 'name': 'a', 'schema': i}
wrong(
    {**nt, 'cls_name': 1},
    {**nt, 'cls_name': None},
    {**nt, 'fields': ()},
    {**nt, 'fields': [1]},
    {**nt, 'fields': [{**field, 'name': 1}]},
    {**nt, 'fields': [{**field, 'validation_alias': 1}]},
    {**nt, 'fields': [f('a', d(i, on_error='omit'))]},
    {**nt, 'fields': [f('a', cs.named_tuple_schema(P, [f('b', {'type': 'x'})]))]},
)
