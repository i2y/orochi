from collections import Counter, OrderedDict, deque, namedtuple

from oraclelib import *

i, s, a = cs.int_schema(), cs.str_schema(), cs.any_schema()


class L(list):
    pass


def gen():
    return (x for x in (1, 2, 3))


g = once('generator', gen)
bad = [[1, 'x'], (1,), {1}, 'x', None, L([1])]
for kind, schema, make_it in ('list', cs.list_schema, list), ('tuple', cs.tuple_variable_schema, tuple), ('set', cs.set_schema, set), ('frozenset', cs.frozenset_schema, frozenset), ('deque', cs.deque_schema, deque):
    ser(f'{kind} of int', schema(i), [make_it([1]), make_it([]), make_it(['x'])] + [x for x in bad if type(x) is not make_it])
    ser(f'{kind} of anything', schema(), [make_it([1]), make_it([b'x'])])
    ser(f'{kind} of set', schema(cs.frozenset_schema(i)), [make_it([frozenset([1])])])
ser('generator', cs.generator_schema(i), [g, [1, 2], once('of str', lambda: iter('ab')), 1, 'ab', (1,)])
ser('deque with maxlen', cs.deque_schema(i), [deque([1, 2], 5)])
P = namedtuple('P', 'x y')
two = cs.tuple_positional_schema([i, s])
ser('positional tuple', two, [(1, 'a'), (1,), (1, 'a', 2), ('x', 1), [1, 'a'], P(1, 'a')])
ser('positional tuple with more', cs.tuple_positional_schema([i, s], extras_schema=i), [(1, 'a', 2, 3), (1, 'a', 'x'), (1,)])
for index in 0, 1:
    ser(f'variadic_item_index={index}', cs.tuple_schema([i, s], variadic_item_index=index), [(1, 'a'), (1, 2, 'a'), (1, 'a', 'b'), ()])

for kind, schema, make_it in ('dict', cs.dict_schema, dict), ('ordered-dict', cs.ordered_dict_schema, OrderedDict), ('counter', cs.counter_schema, Counter):
    ser(f'{kind} of int to int', schema(i, i), [make_it({1: 2}), make_it({'a': 2}), make_it({1: 'x'}), {1: 2}, OrderedDict({3: 4}), [1], None])
    ser(f'{kind} of anything', schema(), [make_it({1: 2, 'a': 3})])
    x = SchemaSerializer(schema(a, i))
    d = make_it({'a': 1, 'b': 2, 3: 3})
    for options in {'include': {'a'}}, {'exclude': {'a', 3}}, {'include': {'__all__'}}, {'exclude': {'a': True}}, {'include': {'a': {'z'}}}:
        say(f'  {show(options)}', x.to_python, d, **options)
        say('    text', x.to_json, d, **options)
    x = SchemaSerializer(schema(a, i, serialization=cs.filter_dict_schema(include={'a', 3}, exclude={3})))
    say('  in the schema', x.to_python, d)
    say('  in the schema and the call', x.to_python, d, include={'b'})
ser('keys', cs.dict_schema(cs.float_schema(), i), [{1.5: 1, float('nan'): 2}])
ser('keys of lists', cs.dict_schema(cs.tuple_variable_schema(i), i), [{(1, 2): 1}])
ser('keys of None', cs.dict_schema(cs.nullable_schema(i), i), [{None: 1, 2: 2}])
