from collections import deque

from oraclelib import *


class Hash:
    def __init__(self, n):
        self.n = n

    def __hash__(self):
        return 1

    def __eq__(self, other):
        return isinstance(other, Hash) and other.n == self.n

    def __repr__(self):
        return f'Hash({self.n})'


class NoHash:
    __hash__ = None

    def __repr__(self):
        return 'NoHash()'


class BadHash:
    def __hash__(self):
        raise RuntimeError('from __hash__')

    def __repr__(self):
        return 'BadHash()'


class S(set):
    pass


gen = once('generator', lambda: iter([1, '2', 2]))
endless = once('endless generator', lambda: iter(object, 1))
same = once('endless generator of 0', lambda: iter(int, 1))
py = [set(), {'2'}, frozenset(['x']), [1, 1, '1', 2], (3,), deque([1]), gen, {1: 2}, once('keys', {1: 2}.keys), once('items', {1: 2}.items), S([1]), 'ab', b'ab', 1, None, ['x', 'y']]
js = ['[]', '[1, 1, "1", 2]', '["x", 1, "y"]', '{}', '"ab"', 'null']
for kind, schema in ('set', cs.set_schema), ('frozenset', cs.frozenset_schema):
    check(f'{kind} of int', schema(cs.int_schema()), py, js, [['1'], '1'])
    check(f'{kind} of anything', schema(), [{1, 'x'}, [1, 'x', 1.0], [[]], [1, {}, [], {2}], [NoHash()], [Hash(1), Hash(2), Hash(1)]], ['[1, "x", null, 1.0]', '[[1], {}]'])
    one(f'{kind} with __hash__ that raises', schema(), [[BadHash()], [1, BadHash(), 2]])
    one(f'{kind}, lengths 1 to 2', schema(cs.int_schema(), min_length=1, max_length=2), [[], {1}, {1, 2, 3}, [1, 1, 1, 1, 2], [1, 2, 3], ['x', 'y', 'z']], ['[]', '[1, 1, 1]', '[1, 2, 3]'])
    one(f'{kind}, max_length and an endless input', schema(max_length=3), [endless, once('range', lambda: range(100))])
    one(f'{kind}, strict in the schema', schema(cs.int_schema(), strict=True), [{1}, frozenset([1]), [1], S([1])], ['[1]', '["1"]'])
    one(f'{kind}, fail_fast', schema(cs.int_schema(), fail_fast=True), [['x', 'y'], [1]])
    one(f'{kind}, omit', schema(cs.with_default_schema(cs.int_schema(), on_error='omit')), [['x', 1, 'y']])
    schemas(f'wrong schemas, {kind}', {'type': kind, 'items_schema': 1}, {'type': kind, 'min_length': 'x'}, {'type': kind, 'strict': 'x'})
