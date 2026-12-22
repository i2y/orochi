from collections import ChainMap, Counter, OrderedDict, UserDict, defaultdict
from collections.abc import Mapping
from types import MappingProxyType

from oraclelib import *


class Map(Mapping):
    def __init__(self, d):
        self.d = d

    def __getitem__(self, k):
        return self.d[k]

    def __iter__(self):
        return iter(self.d)

    def __len__(self):
        return len(self.d)


class Raises(Map):
    def items(self):
        raise RuntimeError('from items')


class Triples(Map):
    def items(self):
        return [(1, 2, 3)]


class NotIter(Map):
    def items(self):
        return 5


class D(dict):
    pass


class Keys:
    def keys(self):
        return ['1']

    def __getitem__(self, k):
        return 5


def m(cls, *args):
    return once(cls.__name__, lambda: cls(*args))


d = {1: 2, '3': '4'}
py = [{}, d, {'x': 'y', 1: 'z'}, D(d), OrderedDict(d), defaultdict(int, d), Counter('1123'), m(MappingProxyType, d), m(Map, d), m(UserDict, d), m(ChainMap, d), m(Raises, d), m(Triples, d), m(NotIter, d), m(Keys), [(1, 2)], [], 'x', 1, None]
js = ['{}', '{"1": 2, "3": "4"}', '{"x": "y", "1": "z"}', '{"1": 1, "1": 2}', '{"1": 1, "01": 2}', '[]', 'null', '[["1", 2]]', '{"1": 1', '{1: 1}']
st = [{}, {'1': '2'}, {'x': 'y'}, '1']
kinds = ('dict', cs.dict_schema), ('ordered-dict', cs.ordered_dict_schema), ('counter', cs.counter_schema)
for kind, schema in kinds:
    ii = schema(cs.int_schema(), cs.int_schema())
    check(f'{kind} of int to int', ii, py, js, st)
    check(f'{kind} of anything', schema(), [{1: 'x', None: [1]}, {'a': 1}, m(Map, d)], ['{"a": [1, {"b": null}]}', '{"a": 1}'], [{'a': 'b'}])
    one(f'{kind}, lengths 1 to 2', schema(cs.str_schema(), cs.int_schema(), min_length=1, max_length=2), [{}, {'a': 1}, {'a': 1, 'b': 2, 'c': 3}, {'a': 'x', 'b': 'x', 'c': 'x'}], ['{}', '{"a": 1, "b": 2, "c": 3}'])
    one(f'{kind}, strict in the schema', schema(cs.int_schema(), cs.int_schema(), strict=True), [{1: 2}, {'1': 2}, OrderedDict({1: 2}), Counter([1]), D({1: 2}), m(Map, d)], ['{"1": 2}', '{"1": "2"}'])
    one(f'{kind}, fail_fast', schema(cs.int_schema(), cs.int_schema(), fail_fast=True), [{'x': 'y', 'z': 'a'}, {1: 'y', 2: 'a'}], ['{"x": "y"}'])
    one(f'{kind}, omit', schema(cs.str_schema(), cs.with_default_schema(cs.int_schema(), on_error='omit')), [{'a': 'x', 'b': 1}])
    schemas(f'wrong schemas, {kind}', {'type': kind, 'keys_schema': 1}, {'type': kind, 'values_schema': {'type': 'x'}}, {'type': kind, 'max_length': 'x'}, {'type': kind, 'strict': 1})
one('keys that become equal', cs.dict_schema(cs.int_schema()), [{'1': 'a', 1: 'b', ' 1': 'c'}], ['{"1": "a", " 1": "c"}'])
one('keys that have no hash after validation', cs.dict_schema(cs.no_info_plain_validator_function(lambda v: [v])), [{1: 2}])
one('locations of keys', cs.dict_schema(cs.int_schema(), cs.int_schema()), [{('a', 1): 1, None: 1, 1.5: 'x', b'k': 1, 10**30: 'x', True: 'x', 'k' * 60: 1}])
one('a dict of lists', cs.dict_schema(cs.str_schema(), cs.list_schema(cs.int_schema())), [{'a': [1, 'x'], 'b': 2}], ['{"a": [1, "x"], "b": 2}'])
one('counter with other counts', cs.counter_schema(cs.str_schema(), cs.int_schema()), [Counter({'a': 0, 'b': -1}), Counter({'a': 1.5})])
