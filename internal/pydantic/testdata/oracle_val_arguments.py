from oraclelib import *

i, s, p = cs.int_schema(), cs.str_schema(), cs.arguments_parameter
d = cs.with_default_schema
A = ArgsKwargs


def td(total=True, **fields):
    return cs.typed_dict_schema({k: cs.typed_dict_field(x) for k, x in fields.items()}, total=total)


three = [p('a', i, mode='positional_only'), p('b', s, mode='positional_or_keyword'), p('c', i, mode='keyword_only')]
py = [A((1, 'x'), {'c': 3}), A((1,), {'b': 'x', 'c': '3'}), A(('u',), {'b': 5}), A((1, 'x', 3)), A((1, 'x'), {'b': 'y', 'c': 3}), A(()), A((), {'a': 1, 'b': 'x', 'c': 3}), A((1, 'x', 2, 3), {'c': 1, 'z': 5}), (1, 'x'), [1, 'x'], {'b': 'x', 'c': 3}, {}, 1, None, 'ab', {1: 2}, A((1, 'x'), {1: 2, 'c': 3})]
js = ['[1, "x"]', '{"b": "x", "c": 3}', '{"a": 1, "b": "x", "c": 3}', '1', 'null', '[]', '{}']
check('three modes', cs.arguments_schema(three), py, js, [{'b': 'x', 'c': '3'}, 'x', ['1']])
one('no parameters', cs.arguments_schema([]), [A(()), A((1,)), A((), {'a': 1}), (), {}, [1]])
one('defaults', cs.arguments_schema([p('a', d(i, default=1)), p('b', d(i, default_factory=lambda: 2)), p('c', d(i, default='3', validate_default=True), mode='keyword_only')]), [A(()), A((5,)), A((), {'b': 7}), A(('x',), {'c': 'y'}), {}, ()])
one('positional-only default', cs.arguments_schema([p('a', i, mode='positional_only'), p('b', d(i, default=2), mode='positional_only')]), [A((1,)), A((1, 3)), A(()), A((1,), {'b': 3})])
one('var_args', cs.arguments_schema([p('a', i)], var_args_schema=s), [A((1, 'x', 'y')), A((1, 2)), A((1,)), A((), {'a': 1}), A(('x', 1, 2))], ['[1, "x"]'])
one('var_kwargs, uniform', cs.arguments_schema([p('a', i)], var_kwargs_schema=s), [A((1,), {'x': 'y', 'z': 2}), A((), {'a': 1, 'b': 'c'}), A((1,), {'a': 2})], ['{"a": 1, "x": "y"}'])
one('var_kwargs, typed dict', cs.arguments_schema([p('a', i)], var_kwargs_mode='unpacked-typed-dict', var_kwargs_schema=td(x=i, y=s)), [A((1,), {'x': 1, 'y': 'z'}), A((1,), {'x': 'q'}), A((1,)), A((1,), {'x': 1, 'y': 'z', 'w': 0})])
one('both', cs.arguments_schema([], var_args_schema=i, var_kwargs_schema=i), [A((1, 2), {'a': 3}), A(('x',), {'a': 'y'})])
al = [p('a', i, alias='A'), p('b', i, alias=[['x', 0], ['y']])]
one('aliases', cs.arguments_schema(al), [A((), {'A': 1, 'y': 2}), A((1,), {'x': [2]}), A((), {'a': 1, 'b': 2}), A((), {'A': 'u', 'y': 'v'}), A((1,), {'A': 1, 'y': 2})], ['{"A": 1, "x": [2]}'])
one('aliases, by_name in the schema', cs.arguments_schema(al, validate_by_name=True), [A((), {'a': 1, 'b': 2}), A((), {'A': 1, 'b': 2})])
one('aliases, by_name only', cs.arguments_schema(al, validate_by_name=True, validate_by_alias=False), [A((), {'a': 1, 'b': 2}), A((), {'A': 1, 'b': 'x'})])
one('aliases, by_name in the call', cs.arguments_schema(al), [A((), {'a': 1, 'b': 2})], by_name=True)
one('omit', cs.arguments_schema([p('a', d(i, on_error='omit')), p('b', i)]), [A(('x', 1)), A((), {'a': 'x', 'b': 1})])
one('strict', cs.arguments_schema([p('a', i)]), [A(('1',)), A((1,))], strict=True)
print(SchemaValidator(cs.arguments_schema(three)).title, SchemaValidator(cs.arguments_schema([], var_args_schema=i, var_kwargs_schema=s)).title)

title('call')


def func(*args, **kwargs):
    if args and args[0] == 13:
        raise ValueError('thirteen')
    if args and args[0] == 14:
        raise RuntimeError('fourteen')
    return args, kwargs


call = cs.call_schema(cs.arguments_schema([p('a', i), p('b', d(i, default=2))]), func)
one('call', call, [A((1,)), A(('x',)), A((13,)), A((14,)), {'a': 5}, (1, 2), 1], ['[1, 5]', '{"a": 1}'])
one('return_schema', cs.call_schema(cs.arguments_schema([p('a', i)]), lambda a: str(a), return_schema=i), [A((1,)), A(('7',))])
one('a wrong return value', cs.call_schema(cs.arguments_schema([p('a', i)]), lambda a: 'x', return_schema=i), [A((1,))])
one('arguments that are no ArgsKwargs', cs.call_schema(cs.tuple_variable_schema(i), func), [(1, 2), ['3']])
one('arguments that are a dict', cs.call_schema(cs.dict_schema(), func), [{'a': 1}])
one('arguments that are an int', cs.call_schema(i, func), [1])
print(SchemaValidator(call).title, SchemaValidator(cs.call_schema(cs.arguments_schema([]), func, function_name='other')).title)

title('ArgsKwargs')
for x in A((1, 2)), A((1,), {'a': 2}), A((), {}), A([1]) if False else A(()):
    print(repr(x), x.args, x.kwargs, x == A((1, 2)), x == (1, 2))
say('a list', A, [1])
say('nothing', A)
say('hash', lambda: hash(A((1,))) == hash(A((1,))))
schemas(
    'wrong schemas',
    {'type': 'arguments'},
    {'type': 'arguments', 'arguments_schema': [1]},
    {'type': 'arguments', 'arguments_schema': [{}]},
    {'type': 'arguments', 'arguments_schema': [{'name': 'a'}]},
    {'type': 'arguments', 'arguments_schema': [p('a', i, mode='x')]},
    {'type': 'arguments', 'arguments_schema': [p('a', i, mode='keyword_only'), p('b', i, mode='positional_only')]},
    {'type': 'arguments', 'arguments_schema': [p('a', d(i, default=1)), p('b', i)]},
    {'type': 'arguments', 'arguments_schema': [p('a', {'type': 'x'})]},
    {'type': 'arguments', 'arguments_schema': [], 'var_kwargs_mode': 'unpacked-typed-dict'},
    {'type': 'arguments', 'arguments_schema': [], 'var_kwargs_mode': 'x', 'var_kwargs_schema': i},
    {'type': 'arguments', 'arguments_schema': [p('a', i), p('a', i)]},
    {'type': 'call'},
    {'type': 'call', 'arguments_schema': i},
    {'type': 'call', 'arguments_schema': i, 'function': 5},
)
