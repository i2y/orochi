"""Containers of items that need no other validator than bool, none, any and nullable."""

import collections
from collections import Counter, OrderedDict, deque
from collections.abc import Mapping

from oraclelib import *

b = cs.bool_schema()
n = cs.none_schema()


class Map(Mapping):
    def __init__(self, d):
        self.d = d

    def __getitem__(self, k):
        return self.d[k]

    def __iter__(self):
        return iter(self.d)

    def __len__(self):
        return len(self.d)


class Bad(Map):
    def __init__(self, items):
        self.i = items

    def items(self):
        return self.i


class MaxLen(deque):
    maxlen = 'x'


class Len(deque):
    def __len__(self):
        return 7


class IterSet(set):
    def __iter__(self):
        return iter([True, 'x'])


class Lies:
    __class__ = deque


class LiesDict:
    def __init__(self, c):
        self.c = c

    def items(self):
        return []

    @property
    def __class__(self):
        return self.c


class RaisesClass:
    @property
    def __class__(self):
        raise ValueError('no class')


class Loud:
    """An iterator that prints when it is asked."""

    def __init__(self, *items, size=None):
        self.items, self.size = list(items), size

    def __iter__(self):
        print('      iter')
        return self

    def __next__(self):
        if not self.items:
            print('      end')
            raise StopIteration
        x = self.items.pop(0)
        print('      next', show(x))
        if isinstance(x, Exception):
            raise x
        return x


class Sized(Loud):
    def __len__(self):
        print('      len')
        if isinstance(self.size, Exception):
            raise self.size
        return self.size


class GetItem:
    def __getitem__(self, i):
        if i > 2:
            raise IndexError
        return i == 1


def loud(*a, **k):
    return once('Loud', lambda: Loud(*a, **k))


def sized(*a, **k):
    return once(f'Sized {k["size"]}', lambda: Sized(*a, **k))


inputs = [
    [], [True, 'no', 1, 2, None], (True, 'x'), {True}, frozenset(['f']), deque([True, 'x', 0]), deque([1, 0], maxlen=3), Counter([True]), {True: False}, once('GetItem', GetItem),
    'ab', b'', bytearray(b'a'), 5, None, loud(True, 'x', False), loud(), loud(True, ValueError('one'), True), loud(KeyError()), IterSet([False]), Len([True]), once('Lies', Lies),
]
# Not with the validators of anything: the original also asks these for their length when it makes room for more items.
sizes = [sized(True, False, size=1), sized(True, size=1000), sized(True, size=ValueError('len')), sized(True, size=-1)]
texts = ['[]', '[true, "no", 1, 2, null]', '["x", [], {}]', '{"true": "false"}', '"ab"', '1', '[true']
strings = [['true'], ('true',), {'true': 'false'}, 'true', {}]
for name, make_schema in ('list', cs.list_schema), ('deque', cs.deque_schema), ('tuple', cs.tuple_variable_schema), ('set', cs.set_schema), ('frozenset', cs.frozenset_schema):
    check(f'{name} of bool', make_schema(b), inputs + sizes, texts, strings)
    check(f'{name} of anything', make_schema(), inputs, texts, strings)
    for lo, hi in (1, None), (None, 1), (2, 2), (3, 1), (0, 0):
        limits = {k: v for k, v in (('min_length', lo), ('max_length', hi)) if v is not None}
        one(f'{name} of bool, {limits}', make_schema(b, **limits), [[], [True], [True, False], [True, 'x'], ['x', True], [True, True, False], loud(True, False, 'x', True), sized(True, False, True, size=9), deque([1, 0, 1])], ['[true, 0, 1]', '["x", "x"]', '[]'])
        one(f'{name} of anything, {limits}', make_schema(**limits), [[], [1], [1, 2], [1, 2, 3], (1, 2, 3), {1, 2, 3}, loud(1, 2, 3, 4), deque([1, 2, 3])], ['[1, 2, 3]', '[]'])
    one(f'{name}, fail_fast', {**make_schema(b), 'fail_fast': True}, [loud('x', 'y', True), ['x', 'y'], [True, 'x', 'y']], ['["x", "y"]'])
    one(f'{name} of {name}', make_schema(make_schema(b)), [[[True], ['x', True]], [True], [[[]]]], ['[[true], ["x", 1], 2]'])

title('deques')
v = SchemaValidator(cs.deque_schema(b))
say('maxlen that is not an int', v.validate_python, MaxLen([True]))
say('maxlen 0', v.validate_python, deque([True], maxlen=0))
say('maxlen 2', v.validate_python, deque([1, 0, 1], maxlen=2))
say('no __class__', v.validate_python, RaisesClass())

title('tuples')
for items, index in ([b, n], None), ([b, n], 0), ([b, n], 1), ([b, n, b], 1), ([b, n, b, n], 0), ([b, n, b, n], 1), ([], None), ([n, b, b, b], 0):
    for limits in {}, {'max_length': 2}, {'min_length': 3}, {'fail_fast': True}:
        schema = cs.tuple_schema(items, variadic_item_index=index, **limits)
        one(f'{[i["type"] for i in items]} {index} {limits}', schema, [(), (True,), (True, None), (None, True), [1, 0, 1], (True, None, None, True), (None, 1, None, 0, None, 'x', 'y'), loud(True, None, True, ValueError('v'), 1), loud(ValueError('v')), loud()], ['[true, null, null, false]'], [('true',)])

title('dicts')
kinds = ('dict', cs.dict_schema), ('ordered-dict', cs.ordered_dict_schema), ('counter', cs.counter_schema)
moved = OrderedDict([(1, 0), (0, 1)])
moved.move_to_end(1)
pairs = [
    {}, {True: False}, {'x': 'y', 'no': 'z', 1: 1}, moved, Counter([True, True, False]), OrderedDict(t='f'), once('Map', lambda: Map({1: 0})), once('pairs', lambda: Bad([(1, 0), (0, 1)])),
    once('a list as a pair', lambda: Bad([(1, 0), [0, 1]])), once('one', lambda: Bad([('x', 0), (1,)])), once('Loud items', lambda: Bad(Loud((1, 0), (0, 'x')))), once('items raise', lambda: Bad(Loud((1, 0), ValueError('v')))),
    once('lies dict', lambda: LiesDict(dict)), once('lies OrderedDict', lambda: LiesDict(OrderedDict)), once('lies Counter', lambda: LiesDict(Counter)), [(1, 0)], None,
    {(1, 2): 1, 7: 1, -2.5: 1, 'a.b': 1, 2**63: 1, 2**63 - 1: 1, None: 1},
]
texts = ['{}', '{"true": false, "x": "y", "": 1}', '{"true": 1, "1": 0}', '{"true": {"x": 1}}', '[]', '{"true"']
strings = [{}, {'true': 'false', 'x': 'y'}, {'true': {'a': 'b'}}, {1: '1'}, {'1': 1}, {'1': None}, {'1': '1', 2: 'x'}, 'x', {'true': True}]
for name, make_schema in kinds:
    check(f'{name} of bool', make_schema(b, b), pairs, texts, strings)
    check(f'{name} of anything', make_schema(), pairs, texts, strings)
    for limits in {'min_length': 1}, {'max_length': 1}, {'min_length': 2, 'max_length': 1}, {'max_length': 0}, {'fail_fast': True}:
        one(f'{name} {limits}', make_schema(b, b, **limits), [{}, {1: 1}, {1: 1, 0: 0}, {1: 1, '1': 0}, {'x': 1, 'y': 2}, {0: 'x', 'y': 1}, {0: 'x', 1: 'y'}], ['{"1": 0, "true": 1}', '{"0": 1, "1": 2}'])
    one(f'{name} of {name}', make_schema(b, make_schema(b, b)), [{1: {1: 0}, 0: {'x': 'y'}}, {1: 1}], ['{"1": {"1": 0}, "0": {"x": "y"}}'])

title('partial validation')
nested = cs.dict_schema(cs.any_schema(), cs.list_schema(b))
for schema in cs.list_schema(b), cs.deque_schema(b), cs.set_schema(b), cs.tuple_variable_schema(b), cs.dict_schema(b, b), cs.ordered_dict_schema(b, b), nested, cs.list_schema(cs.list_schema(b)), cs.list_schema(b, min_length=2), cs.list_schema(b, fail_fast=True), cs.dict_schema(b, b, fail_fast=True):
    v = SchemaValidator(schema)
    for x in [], [True, 'x'], ['x', True], ['x', 'x'], [[True, 'x'], [True, 'x']], (True, 'x'), {'x'}, {1: 'x'}, {1: 'x', 0: 'y'}, {1: [1, 'x'], 0: [1, 'x']}, {'x': 1}, {1: 1, 'x': 1}, OrderedDict({1: 1, 0: 'x'}):
        say(f'{v.title} {show(x)}', v.validate_python, x, allow_partial=True)
    say(f'{v.title} Loud', v.validate_python, Loud(True, 'x'), allow_partial=True)
    say(f'{v.title} Loud with an exception', v.validate_python, Loud(True, 'x', ValueError('v')), allow_partial=True)
    for x in '[true, "x', '[true, "x"]', '["x", tr', '[[1, "x"], [1, "x', '{"1": "x"}', '{"1": 1, "0": "x', '{"1": [1, "x"], "0": [1, "x"', '{"x": 1, "y": 2', '[1, 0':
        for mode in True, 'trailing-strings':
            say(f'{v.title} {x!r} {mode}', v.validate_json, x, allow_partial=mode)

title('names')
for schema in cs.list_schema(), cs.list_schema(cs.list_schema(b)), cs.deque_schema(b), cs.set_schema(), cs.frozenset_schema(b), cs.dict_schema(), cs.dict_schema(b, n), cs.ordered_dict_schema(b), cs.counter_schema(b), cs.tuple_schema([]), cs.tuple_schema([b, n], variadic_item_index=0), cs.tuple_schema([b, n], variadic_item_index=1):
    v = SchemaValidator(schema)
    print(v.title)
    print(repr(v))
ref = cs.definition_reference_schema('x')
for schema in cs.list_schema(ref, ref='x'), cs.deque_schema(ref, ref='x'), cs.dict_schema(b, ref, ref='x'), cs.set_schema(ref, ref='x'), cs.tuple_schema([b, ref], variadic_item_index=1, ref='x'):
    v = SchemaValidator(cs.definitions_schema(ref, [schema]))
    print(v.title)
    x = []
    x.append(x)
    say('a list in itself', v.validate_python, x)
    d = {1: None}
    d[1] = d
    say('a dict in itself', v.validate_python, d)
deep = []
for _ in range(300):
    deep = [deep]
v = SchemaValidator(cs.definitions_schema(ref, [cs.list_schema(ref, ref='x')]))
try:
    v.validate_python(deep)
except ValidationError as e:
    for i in e.errors(include_url=False, include_input=False):
        print(i['type'], i['msg'], len(i['loc']))
