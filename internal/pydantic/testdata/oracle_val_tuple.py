from collections import deque

from oraclelib import *

i, s = cs.int_schema(), cs.str_schema()
gen = once('generator', lambda: iter([1, 'a']))
py = [(), (1,), (1, 'a'), ['1', b'a'], (1, 'a', 2), ('x', 1), ('x', 1, 2, 3), {1: 'a', 2: 'b'}, {1}, deque([1, 'a']), gen, 'ab', None, 1]
js = ['[]', '[1]', '[1, "a"]', '["x", 1]', '[1, "a", 2]', '{}', 'null']
check('two items', cs.tuple_positional_schema([i, s]), py, js, [['1', 'a'], ('1', 'a')])
check('no items', cs.tuple_positional_schema([]), [(), (1,), []], ['[]', '[1]'])
one('two items and more', cs.tuple_positional_schema([i, s], extras_schema=i), [(1,), (1, 'a'), (1, 'a', 2, '3'), (1, 'a', 2, 'x', 'y')], ['[1, "a", 2, "x"]'])
one('strict in the schema', cs.tuple_positional_schema([i, s], strict=True), [(1, 'a'), [1, 'a'], ('1', 'a')], ['[1, "a"]', '["1", "a"]'])
for index in 0, 1, 2:
    schema = cs.tuple_schema([i, s, cs.float_schema()], variadic_item_index=index)
    one(f'variadic_item_index={index}', schema, [(), (1,), (1, 'a'), (1, 'a', 1.5), (1, 2, 'a', 1.5), (1, 'a', 'b', 1.5), (1, 'a', 1.5, 2.5), ('x', 'y', 'z', 'z')], ['[1, "a"]', '["x", 2, "z", "z"]'])
schema = cs.tuple_schema([i], variadic_item_index=0, min_length=2, max_length=3)
one('variadic with lengths', schema, [(1,), (1, 2), (1, 2, 3, 4), ('x',), ('x', 'x', 'x', 'x')])
one('positional with lengths', cs.tuple_schema([i, i], min_length=3), [(1, 2), (1, 2, 3)])
one('variadic in the middle with lengths', cs.tuple_schema([i, s, i], variadic_item_index=1, max_length=4), [(1, 2), (1, 'a', 'b', 2), (1, 'a', 'b', 'c', 2), (1, 'a', 'x')])
one('fail_fast', cs.tuple_schema([i, i, i], fail_fast=True), [('x', 'y', 'z'), ('x',)])
one('fail_fast, variadic', cs.tuple_schema([i], variadic_item_index=0, fail_fast=True), [('x', 'y', 'z')])
d = cs.with_default_schema(i, default=9)
one('defaults of missing items', cs.tuple_positional_schema([i, d]), [(1,), (), (1, 2), (1, 'x')], ['[1]'])
one('omit', cs.tuple_positional_schema([cs.with_default_schema(i, on_error='omit'), i]), [('x', 1), (1, 1)])
one('omit, variadic', cs.tuple_variable_schema(cs.with_default_schema(i, on_error='omit')), [('x', 1, 'y', 2)])


class T(tuple):
    __slots__ = ()


for x in (1, 2), T((1, 2)):
    r = SchemaValidator(cs.tuple_variable_schema()).validate_python(x)
    print(show(r), r is x, type(r).__name__)
