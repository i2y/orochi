"""Containers whose items are validated by Python code, which may change the container."""

import itertools
from collections import Counter, OrderedDict, deque
from collections.abc import Mapping

from oraclelib import *

makers = {
    'list': cs.list_schema, 'deque': cs.deque_schema, 'tuple': cs.tuple_variable_schema,
    'set': cs.set_schema, 'frozenset': cs.frozenset_schema,
}


def omit(x):
    if x == 'omit':
        raise PydanticOmit
    if x == 'default':
        raise PydanticUseDefault
    if x == 'raise':
        raise KeyError(x)
    if x == 'bad':
        raise ValueError(x)
    return x


o = cs.no_info_plain_validator_function(omit)
title('omitted items')
for name, make in makers.items():
    for limits in {}, {'max_length': 2}, {'min_length': 2}, {'fail_fast': True}:
        v = SchemaValidator({**make(o), **limits})
        for x in ['omit'], [1, 'omit', 2], [1, 'omit', 2, 'omit'], ['bad', 'omit', 'bad', 1, 2], [1, 'raise', 'bad'], [1, 'default', 2], [1, [], 2]:
            say(f'{name} {limits} {x}', v.validate_python, x)
            say(f'{name} {limits} {x} partial', v.validate_python, x, allow_partial=True)
for index in None, 0, 1, 2:
    v = SchemaValidator(cs.tuple_schema([o, o, o], variadic_item_index=index))
    for x in (1, 2, 3), (1, 'omit', 3), ('omit', 'bad', 3, 4), (1,), (1, 2, 'raise'), ():
        say(f'tuple {index} {x}', v.validate_python, x)
for name, make in {'dict': cs.dict_schema, 'ordered-dict': cs.ordered_dict_schema, 'counter': cs.counter_schema}.items():
    for limits in {}, {'max_length': 1}, {'min_length': 2}, {'fail_fast': True}:
        v = SchemaValidator({**(make(o) if name == 'counter' else make(o, o)), 'values_schema': o, **limits})
        for x in {}, {'omit': 1, 2: 3}, {1: 'omit', 2: 3}, {'bad': 'bad', 1: 2}, {'bad': 'omit'}, {'omit': 'bad'}, {1: 'raise'}, {'raise': 1}, {'default': 1}, {1: 2, 3: 'bad'}, {1: 2, 'bad': 3}:
            say(f'{name} {limits} {x}', v.validate_python, x)
            say(f'{name} {limits} {x} partial', v.validate_python, x, allow_partial=True)

title('defaults of missing items')
d = cs.with_default_schema(cs.bool_schema(), default=7)
f = cs.with_default_schema(cs.bool_schema(), default_factory=lambda: [])
for index in None, 0, 1, 2:
    v = SchemaValidator(cs.tuple_schema([cs.bool_schema(), d, f], variadic_item_index=index))
    for x in (), (1,), (1, 0), (1, 0, 1), (1, 0, 1, 'x'), ('x', 'y', 'z'):
        say(f'{index} {x}', v.validate_python, x)
for name, make in makers.items():
    v = SchemaValidator(make(cs.with_default_schema(cs.bool_schema(), default=False, on_error='default')))
    say(f'{name} on_error default', v.validate_python, [1, 'x', 1])
    v = SchemaValidator(make(cs.with_default_schema(cs.bool_schema(), on_error='omit')))
    say(f'{name} on_error omit', v.validate_python, [1, 'x', 1])


def changing(change, times=1):
    """A validator that changes the container at the first items."""
    left = [times]

    def call(x):
        if left[0]:
            left[0] -= 1
            change()
        return x

    return cs.no_info_plain_validator_function(call)


title('the container changes')
for name, make in makers.items():
    for how in 'clear', 'append', 'pop', 'set':
        x = [1, 2, 3, 4]
        change = {'clear': x.clear, 'append': lambda: x.append(9), 'pop': x.pop, 'set': lambda: x.__setitem__(slice(None), [5, 6, 7, 8])}[how]
        try:
            print(name, how, show(SchemaValidator(make(changing(change))).validate_python(x)), x)
        except Exception as e:
            print(name, how, type(e).__name__, e)
        if name != 'tuple':
            x = [1, 2, 3, 4]
            try:
                print(name, how, 'partial', show(SchemaValidator(make(changing(change))).validate_python(x, allow_partial=True)), x)
            except Exception as e:
                print(name, how, type(e).__name__, e)
for index in 0, 1, 2:
    x = [1, 2, 3, 4, 5]
    s = changing(x.clear)
    try:
        print(index, show(SchemaValidator(cs.tuple_schema([s, s, s], variadic_item_index=index)).validate_python(x)), x)
    except ValidationError as e:
        print(index, [(i['type'], i['loc']) for i in e.errors(include_url=False)])
x = {1: 2, 3: 4}
print(SchemaValidator(cs.dict_schema(changing(lambda: x.__setitem__(3, 9)))).validate_python(x), x)
x = {1: 2, 3: 4}
print(SchemaValidator(cs.dict_schema(cs.any_schema(), changing(lambda: x.__setitem__(3, 9)))).validate_python(x), x)


class Map(Mapping):
    def __init__(self, items):
        self.i = items

    def items(self):
        return self.i

    def __getitem__(self, k):
        raise KeyError(k)

    def __iter__(self):
        return iter(())

    def __len__(self):
        return 0


x = [(1, 2), (3, 4), (5, 6)]
print(SchemaValidator(cs.dict_schema(changing(x.clear))).validate_python(Map(x)), x)

title('the order of the calls')


def say_item(x):
    print('      item', x)
    if x == 2:
        raise ValueError('two')
    return x


def items():
    for i in range(4):
        print('      give', i)
        yield i


p = cs.no_info_plain_validator_function(say_item)
for name, make in makers.items():
    for limits in {}, {'max_length': 1}, {'fail_fast': True}:
        say(f'{name} {limits}', SchemaValidator({**make(p), **limits}).validate_python, items())
for index in None, 0, 1, 2:
    say(f'tuple {index}', SchemaValidator(cs.tuple_schema([p, p, p], variadic_item_index=index)).validate_python, items())
say('dict', SchemaValidator(cs.dict_schema(p, p)).validate_python, Map((i, i + 10) for i in items()))

title('hashes and equality')


class Key:
    def __init__(self, h):
        self.h = h

    def __repr__(self):
        return f'Key({self.h})'

    def __hash__(self):
        if isinstance(self.h, Exception):
            raise self.h
        return self.h

    def __eq__(self, other):
        if self.h == 1:
            raise ValueError('eq')
        return True


for keys in [Key(2), Key(2)], [Key(1), Key(1)], [Key(TypeError('t'))], [Key(ValueError('v'))], [[], {}], [Key(2), []]:
    for name in 'set', 'frozenset':
        say(f'{name} {keys}', SchemaValidator(makers[name]()).validate_python, keys)
    for name, make in {'dict': cs.dict_schema, 'ordered-dict': cs.ordered_dict_schema, 'counter': cs.counter_schema}.items():
        say(f'{name} {keys}', SchemaValidator(make()).validate_python, Map([(k, 1) for k in keys]))

title('endless and huge')
for name, make in makers.items():
    say(f'{name} count', SchemaValidator(make(max_length=5)).validate_python, itertools.count())
    say(f'{name} of bool, count', SchemaValidator(make(cs.bool_schema(), max_length=1)).validate_python, itertools.repeat(True, 4))
say('tuple of 2, count', SchemaValidator(cs.tuple_schema([o, o])).validate_python, itertools.count())
say('max_length 2**62', SchemaValidator(cs.list_schema(max_length=2**62)).validate_python, (1, 2))
say('min_length 2**62', SchemaValidator(cs.list_schema(min_length=2**62)).validate_python, (1, 2))
for bad in 2**64, -1, 1.0, True, '1':
    for make in cs.list_schema, cs.set_schema, cs.dict_schema, cs.deque_schema, cs.generator_schema, cs.frozenset_schema, cs.ordered_dict_schema, cs.counter_schema:
        try:
            print(SchemaValidator(make(max_length=bad)).title)
        except SchemaError as e:
            print(repr(str(e)))
for schema in {'type': 'tuple'}, {'type': 'tuple', 'items_schema': ()}, {'type': 'tuple', 'items_schema': [1]}, {'type': 'tuple', 'items_schema': [], 'variadic_item_index': 'x'}, {'type': 'dict', 'keys_schema': 1}, {'type': 'dict', 'values_schema': {}}, {'type': 'list', 'items_schema': []}, {'type': 'list', 'fail_fast': 1}, {'type': 'set', 'strict': 'x'}:
    try:
        print(SchemaValidator(schema).title)
    except SchemaError as e:
        print(repr(str(e)))
