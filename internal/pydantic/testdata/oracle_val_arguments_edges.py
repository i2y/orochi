"""Edges of arguments, arguments-v3 and call: many parameters, odd keys, input that changes, functions of all kinds."""
import collections
import functools
import types

from oraclelib import *

i, s, p, p3 = cs.int_schema(), cs.str_schema(), cs.arguments_parameter, cs.arguments_v3_parameter
d = cs.with_default_schema
A = ArgsKwargs


class Str(str):
    pass


class Dict(dict):
    pass


class Tuple(tuple):
    pass


class List(list):
    pass


uniform = cs.arguments_schema([p('a', i)], var_args_schema=i, var_kwargs_schema=i)
unpacked = cs.arguments_schema([p('a', i)], var_kwargs_mode='unpacked-typed-dict', var_kwargs_schema=cs.typed_dict_schema({'x': cs.typed_dict_field(i, required=False)}, extra_behavior='allow'))
plain = cs.arguments_schema([p('a', i)])
ignore = {'type': 'arguments', 'arguments_schema': [p('a', i)], 'extra_behavior': 'ignore'}
inputs = [
    A((1,), {Str('x'): 2}), A((), {Str('a'): 2}), A((1,), {b'x': 2}), A((1,), {None: 2, (1, 2): 3, 5: 4, 2**70: 1}), A((1,), {'\ud800': 2}),
    A(Tuple((1, 2))), Dict(a=1), Tuple((1, 2)), List([1, 2]), A((1,), Dict(x=1)), {'a': 1, 'x': 'y', 'z': 'w'}, (x for x in [1]), {1}, b'a', 'a',
]
for name, schema in ('uniform', uniform), ('unpacked', unpacked), ('plain', plain), ('ignore', ignore):
    title(name)
    v = SchemaValidator(schema)
    for x in inputs:
        label = text(repr(x)) if type(x) is not type(e for e in ()) else 'generator'
        print(' ', ascii(label), '->', ascii(outcome(v.validate_python, x)))
    for x in '{"a": 1, "a": 2}', '{"x": 1, "a": 1, "x": 2}', '{"x": "u", "a": 1, "x": 2, "": 5}', '[1, 2, "x"]', '[]', '"a"', '{"a": {"a": 1}}':
        say('  ' + x, v.validate_json, x)
    for x in {'a': '1'}, 'a':
        say(f'  strings {x}', v.validate_strings, x)

title('the keys of the result are those of the input')
key = Str('x')
args, kwargs = SchemaValidator(uniform).validate_python(A((1,), {key: 1}))
print(type(next(iter(kwargs))), next(iter(kwargs)) is key)

title('extra in the call')
for extra in 'allow', 'ignore', 'forbid':
    say(f'  arguments {extra}', SchemaValidator(plain).validate_python, A((1,), {'b': 2}), extra=extra)
    v = SchemaValidator(cs.arguments_v3_schema([p3('a', i)]))
    say(f'  v3 {extra}', v.validate_python, A((1,), {'b': 2}), extra=extra)
    say(f'  v3 {extra}', v.validate_python, {'a': 1, 'b': 2, 3: 4}, extra=extra)
for by_alias, by_name in (True, True), (True, False), (False, True), (False, False):
    for schema in cs.arguments_schema([p('a', i, alias='A')]), cs.arguments_v3_schema([p3('a', i, alias='A')]):
        for x in A((), {'a': 1}), A((), {'A': 1}), {'a': 1}, {'A': 1}, A(()):
            say(f'  by_alias={by_alias} by_name={by_name} {x}', SchemaValidator(schema).validate_python, x, by_alias=by_alias, by_name=by_name)

title('loc_by_alias')
for config in {'loc_by_alias': True}, {'loc_by_alias': False}:
    for schema in cs.arguments_schema([p('a', i, alias=['x', 0, 'y', -1]), p('b', i, alias='B', mode='keyword_only')]), cs.arguments_v3_schema([p3('a', i, alias=['x', 0, 'y', -1]), p3('b', i, alias='B', mode='keyword_only')]):
        v = SchemaValidator(schema, config)
        for x in A((), {'x': [{'y': ['u']}], 'B': 'v'}), A(()), A((), {'a': 1, 'b': 1}), {'x': [{'y': [1, 'u']}], 'B': 'v'}, {}:
            say(f'  {x}', v.validate_python, x)

title('many parameters')
names = [f'p{n}' for n in range(40)]
for schema in cs.arguments_schema([p(n, i) for n in names]), cs.arguments_v3_schema([p3(n, i) for n in names]):
    v = SchemaValidator(schema)
    everything = dict.fromkeys(names, 1)
    say('  all', v.validate_python, A((), everything))
    say('  all and one', v.validate_python, A((), everything | {'q': 1, 'p1x': 2}))
    say('  half', v.validate_python, A((1,) * 20, dict.fromkeys(names[20:], 'x')))
    say('  dict', v.validate_python, everything | {'q': 1})

title('two parameters with one key')
v = SchemaValidator(cs.arguments_schema([p('a', i, alias=['x', 0]), p('b', i, alias=['x', 1])]))
for x in A((), {'x': [1, 2]}), A((), {'x': [1, 2], 'y': 3}), A((), {'x': [1]}), A((1,), {'x': [1, 2]}):
    say(f'  {x}', v.validate_python, x)

title('order of errors and results')
v = SchemaValidator(cs.arguments_schema([p('a', i, mode='keyword_only'), p('b', i), p('c', d(i, default=5), mode='positional_only')], var_args_schema=i))
for x in A((1, 2, 3), {}), A((1, 2, 3, 4), {'a': 5}), A((), {'a': 5, 'b': 6}), A(('x', 'y', 'z', 'w'), {'a': 'v', 'q': 1}):
    say(f'  {x}', v.validate_python, x)

title('names of the fields and defaults')
seen = []


def see(v, info):
    seen.append((v, info.field_name, info.data))
    return v


w = cs.with_info_plain_validator_function(see)
for schema in cs.arguments_schema([p('a', w), p('b', w, alias='B')], var_args_schema=w, var_kwargs_schema=w), cs.arguments_v3_schema([p3('a', w), p3('b', w, alias='B'), p3('r', w, mode='var_args'), p3('k', w, mode='var_kwargs_uniform')]):
    SchemaValidator(schema).validate_python(A((1,), {'B': 2, 'c': 3}))
    SchemaValidator(schema).validate_python(A((1, 2, 3)))
    SchemaValidator(cs.typed_dict_schema({'f': cs.typed_dict_field(schema)})).validate_python({'f': A((1,), {'B': 2, 'c': 3})})
print(seen)


def fail(*_):
    raise PydanticUseDefault


def omit(*_):
    raise PydanticOmit


for mode in 'positional_only', 'positional_or_keyword', 'keyword_only':
    schema = cs.arguments_schema([p('a', d(i, default='x', validate_default=True), mode=mode)])
    say(f'  wrong default, {mode}', SchemaValidator(schema).validate_python, A(()))
    schema = cs.arguments_schema([p('a', {'type': 'default', 'schema': i, 'default': [1], 'copy_default': True}, mode=mode)])
    say(f'  default, {mode}', SchemaValidator(schema).validate_python, A(()))
for g in fail, omit:
    x = cs.no_info_plain_validator_function(g)
    say(f'  {g.__name__}', SchemaValidator(cs.arguments_schema([p('a', x)])).validate_python, A((1,)))
    say(f'  {g.__name__}, default', SchemaValidator(cs.arguments_schema([p('a', d(x, default=3))])).validate_python, A((1,)))
    say(f'  {g.__name__}, var_args', SchemaValidator(cs.arguments_schema([], var_args_schema=x)).validate_python, A((1,)))
    say(f'  {g.__name__}, in a list', SchemaValidator(cs.list_schema(cs.arguments_schema([p('a', x)]))).validate_python, [A((1,))])

title('v3 from a dict')
v = SchemaValidator(cs.arguments_v3_schema([p3('a', i, mode='positional_only'), p3('b', i), p3('r', i, mode='var_args'), p3('k', i, mode='keyword_only'), p3('w', i, mode='var_kwargs_uniform')]))
base = {'a': 1, 'b': 2, 'k': 3}
for more in {}, {'r': [4, '5', 'x', 'y']}, {'r': (4,)}, {'r': {4}}, {'r': iter([4, 5])}, {'r': 'ab'}, {'r': {4: 5}}, {'r': None}, {'w': {'q': 1, 'r': 'x', 3: 4, b'z': 1}}, {'w': Dict(q=1)}, {'w': []}, {'w': {'k': 9, 'a': 8}}, {'w': None}, {'q': 1}, {5: 1, None: 2}:
    x = base | more
    label = ', '.join(f'{k}: {show(y) if k != "r" or type(y) in (list, tuple, set, str, dict) else type(y).__name__}' for k, y in more.items())
    print(f'  {{{label}}} -> {outcome(v.validate_python, x)}'.replace(text(repr(x)), '...'))
for x in '{"a": 1, "b": 2, "k": 3, "r": [4, "x"], "w": {"z": 1, "y": 2, "z": 3}}', '{"a": 1, "b": 2, "k": 3, "w": 5, "r": {}}', '{"a": 1, "b": 2, "b": 3, "k": 4, "z": 5, "z": 6}', '{}', '[]':
    say(f'  {x}', v.validate_json, x)
for x in {'a': '1', 'b': '2', 'k': '3'}, {'a': '1', 'b': '2', 'k': '3', 'w': {'x': '4'}}, {'a': '1', 'b': '2', 'k': '3', 'r': '4'}, {'a': '1', 'z': '1'}, 'a':
    say(f'  strings {x}', v.validate_strings, x)

title('v3, other mappings')
for x in collections.UserDict(a=1), collections.OrderedDict(a=1), types.MappingProxyType({'a': 1, 'b': 2}), collections.Counter('a'):
    say(f'  {type(x).__name__}', SchemaValidator(cs.arguments_v3_schema([p3('a', i)])).validate_python, x)

title('call')


def func(a, *r, b=5, **kw):
    return a, r, b, kw


class Callable:
    def __call__(self, *args, **kwargs):
        return args, kwargs

    def method(self, *args):
        return args


class Named:
    __name__ = 5

    def __call__(self):
        pass


call = cs.arguments_schema([p('a', i)], var_args_schema=i, var_kwargs_schema=i)
for g in func, functools.partial(func, b=7), functools.partial(functools.partial(func, 1), 2), Callable().method, len, dict, functools.partial(Callable()), lambda a: a:
    schema = cs.call_schema(call, g)
    try:
        v = SchemaValidator(schema)
    except SchemaError as e:
        print('  SchemaError', text(str(e)))
        continue
    print(' ', text(v.title))
    say('   ', v.validate_python, A((1,)))
    say('   ', v.validate_python, A((1, 2), {'c': '3'}))
for g in Callable(), Named(), 5:
    try:
        print(' ', text(SchemaValidator(cs.call_schema(call, g)).title))
    except SchemaError as e:
        print('  SchemaError', text(str(e)))
for name in 'x', '', None, 5:
    say(f'  function_name {name!r}', lambda: SchemaValidator({'type': 'call', 'arguments_schema': call, 'function': func, 'function_name': name}).title)
for arguments in (((), {}), ((1,), {}), ((1,), 2), ([1], {}), ((1,), {}, 3), {'a': 1}, {1: 2}, ((), {1: 2}), [], None):
    schema = cs.call_schema(cs.no_info_plain_validator_function(lambda v: arguments), func)
    say(f'  arguments {arguments}', SchemaValidator(schema).validate_python, None)
say('  return', SchemaValidator(cs.list_schema(cs.call_schema(call, func, return_schema=cs.dict_schema()))).validate_python, [A((1,)), A(('x',))])


def raises(e):
    def g(*args):
        raise e
    return g


for e in ValueError('v'), AssertionError('a'), PydanticOmit(), PydanticUseDefault(), PydanticCustomError('t', 'm'), TypeError('t'):
    say(f'  raises {type(e).__name__}', SchemaValidator(cs.call_schema(call, raises(e))).validate_python, A((1,)))
schemas(
    'wrong schemas',
    {'type': 'arguments', 'arguments_schema': ()},
    {'type': 'arguments', 'arguments_schema': [{'name': 5, 'schema': i}]},
    {'type': 'arguments', 'arguments_schema': [{'name': 'a', 'mode': 5, 'schema': i}]},
    {'type': 'arguments', 'arguments_schema': [{'name': 'a', 'alias': 5, 'schema': i}]},
    {'type': 'arguments', 'arguments_schema': [{'name': 'a', 'alias': [], 'schema': i}]},
    {'type': 'arguments', 'arguments_schema': [{'name': 'a', 'mode': 'positional_only', 'alias': 5, 'schema': i}]},
    {'type': 'arguments', 'arguments_schema': [{'name': 'a', 'schema': d(i, on_error='omit')}]},
    {'type': 'arguments', 'arguments_schema': [], 'var_args_schema': {'type': 'x'}},
    {'type': 'arguments', 'arguments_schema': [], 'var_args_schema': None},
    {'type': 'arguments', 'arguments_schema': [], 'var_kwargs_schema': {'type': 'x'}},
    {'type': 'arguments', 'arguments_schema': [], 'var_kwargs_mode': 5},
    {'type': 'arguments', 'arguments_schema': [], 'validate_by_name': 5},
    {'type': 'arguments', 'arguments_schema': [], 'extra_behavior': 'x'},
    {'type': 'arguments', 'arguments_schema': [], 'extra_behavior': None},
    {'type': 'arguments', 'arguments_schema': [p('a', cs.arguments_schema([p('b', {'type': 'x'})]))]},
    {'type': 'arguments-v3', 'arguments_schema': [{'name': 'a', 'schema': d(i, on_error='omit')}]},
    {'type': 'arguments-v3', 'arguments_schema': [p3('a', i, mode='var_args'), p3('b', i)]},
    {'type': 'arguments-v3', 'arguments_schema': [p3('a', i, mode='keyword_only'), p3('b', i, mode='var_args')]},
    {'type': 'arguments-v3', 'arguments_schema': [p3('a', i, mode='var_kwargs_uniform'), p3('b', i, mode='keyword_only')]},
    {'type': 'arguments-v3', 'arguments_schema': [p3('a', i, mode='positional_only'), p3('b', d(i, default=1), mode='keyword_only'), p3('c', i, mode='keyword_only')]},
    classes=(SchemaValidator,),
)

title('many parameters')
names = [f'n{k}' for k in range(70)]
for count in 63, 64, 65, 70:
    values = {n: k for k, n in enumerate(names[:count])}
    for v in (
        SchemaValidator(cs.arguments_schema([p(n, i) for n in names[:count]], var_kwargs_schema=i)),
        SchemaValidator(cs.arguments_v3_schema([p3(n, i) for n in names[:count]] + [p3('k', i, mode='var_kwargs_uniform')])),
    ):
        args, kwargs = v.validate_python(A((), {**values, 'z': 5}))
        print(count, args, kwargs == {**values, 'z': 5}, list(kwargs)[-2:])
        say('  positional and keyword', v.validate_python, A((1,), {'z': 5, **{n: 0 for n in names[count - 2 : count]}, 'n0': 1}))
    v = SchemaValidator(cs.typed_dict_schema({n: cs.typed_dict_field(i) for n in names[:count]}, extra_behavior='forbid'))
    print(v.validate_python(values) == values)
    say('  extra', v.validate_python, {**values, 'n99': 1})
