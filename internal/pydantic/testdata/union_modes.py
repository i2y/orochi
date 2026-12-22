# chain, json-or-python, lax-or-strict and custom-error: what happens to exceptions, omits and the exactness that they meet.
from oraclelib import *

i, s, fl = cs.int_schema(), cs.str_schema(), cs.float_schema()
plain, after = cs.no_info_plain_validator_function, cs.no_info_after_validator_function


def raiser(e):
    def f(v):
        raise e

    return plain(f)


KINDS = {
    'ValueError': ValueError('bad'),
    'AssertionError': AssertionError('bad'),
    'RuntimeError': RuntimeError('bad'),
    'custom': PydanticCustomError('my', 'Mine {a}', {'a': 1}),
    'known': PydanticKnownError('less_than', {'lt': 3}),
    'omit': PydanticOmit(),
    'default': PydanticUseDefault(),
}

for name, e in KINDS.items():
    title(name)
    r = raiser(e)
    for label, schema in {
        'alone': r,
        'chain, first': cs.chain_schema([r, i]),
        'chain, last': cs.chain_schema([s, r]),
        'custom-error': cs.custom_error_schema(r, 'other', custom_error_message='Other'),
        'lax': cs.lax_or_strict_schema(r, i),
        'strict in a union': cs.union_schema([cs.lax_or_strict_schema(s, r), i]),
        'lax in a union': cs.union_schema([cs.lax_or_strict_schema(r, i), s]),
        'nullable': cs.nullable_schema(r),
        'union, first': cs.union_schema([r, s]),
        'union, last': cs.union_schema([i, r]),
        'left_to_right, first': cs.union_schema([r, s], mode='left_to_right'),
        'left_to_right, last': cs.union_schema([i, r], mode='left_to_right'),
        'default': cs.with_default_schema(r, default=7),
        'default without one': cs.with_default_schema(r),
        'default, omit': cs.with_default_schema(r, default=7, on_error='omit'),
        'default, default': cs.with_default_schema(r, default=7, on_error='default'),
        'default, validated': cs.with_default_schema(r, default=7, validate_default=True),
        'default, validated, omit': cs.with_default_schema(r, default=7, validate_default=True, on_error='omit'),
        'default, validated, default': cs.with_default_schema(r, default=7, validate_default=True, on_error='default'),
    }.items():
        in_list, alone = SchemaValidator(cs.list_schema(schema)), SchemaValidator(schema)
        print(f'  {label} -> {outcome(in_list.validate_python, ["x"])} | {outcome(alone.validate_python, "x")}')
        if name in ('omit', 'default', 'ValueError'):
            print(f'    get_default_value -> {outcome(alone.get_default_value)}')

title('the input type stays after a step of Python objects')
seen = cs.json_or_python_schema(plain(lambda v: ('json', v)), plain(lambda v: ('python', v)))
one('chain', cs.chain_schema([plain(lambda v: [v]), seen]), ['1'], ['"1"'], ['1'])
one('chain with strings', cs.chain_schema([plain(lambda v: '5'), i]), ['1'], ['"1"'], ['1'])
one('strict steps see Python objects', cs.chain_schema([s, cs.date_schema(strict=True)]), ['2020-01-01'], ['"2020-01-01"'], ['2020-01-01'])

title('lax-or-strict in a union')
los = cs.lax_or_strict_schema(after(lambda v: ('lax', v), i), after(lambda v: ('strict', v), cs.int_schema(strict=True)))
check('alone', los, [1, '1', 1.0, True, 'x'], ['1', '"1"'], ['1'])
check('int, str', cs.union_schema([los, s]), [1, '1', 1.0, True, 'x', b'1'], ['1', '"1"'], ['1'])
check('str, int', cs.union_schema([s, los]), [1, '1', 1.0, True, 'x', b'1'], ['1', '"1"'], ['1'])
check('float, int', cs.union_schema([fl, los]), [1, '1', 1.0, True], ['1', '"1"'], ['1'])
check('left_to_right', cs.union_schema([los, s], mode='left_to_right'), [1, '1', 1.0], ['1', '"1"'], ['1'])

title('custom-error')
one('a location inside is lost, one outside stays', cs.dict_schema(s, cs.custom_error_schema(cs.list_schema(i), 'e', custom_error_message='m')), [{'a': [1, 'x', 'y']}])
one('text with braces', cs.custom_error_schema(i, 'e', custom_error_message='{a} {b} {{a}} {a', custom_error_context={'a': 'A', 'b': 1.5}), ['x'])
one('known types', cs.custom_error_schema(i, 'string_too_short', custom_error_context={'min_length': 5}), ['x'])
one('known type that needs no context', cs.custom_error_schema(i, 'recursion_loop', custom_error_context={'more': 5}), ['x'])
context = {'n': 1}
v = SchemaValidator(cs.custom_error_schema(i, 'e', custom_error_message='n is {n}', custom_error_context=context))
context['n'] = 2
say('the context is not copied', v.validate_python, 'x')
schemas(
    'wrong schemas',
    {'type': 'custom-error', 'schema': i, 'custom_error_type': 1},
    {'type': 'custom-error', 'schema': i, 'custom_error_type': 'x', 'custom_error_message': 1},
    {'type': 'custom-error', 'schema': i, 'custom_error_type': 'missing', 'custom_error_message': 'm'},
    {'type': 'custom-error', 'schema': i, 'custom_error_type': 'missing', 'custom_error_context': 1},
    {'type': 'custom-error', 'custom_error_type': 'missing'},
    {'type': 'custom-error', 'schema': {'type': 'x'}, 'custom_error_type': 'missing'},
    {'type': 'chain', 'steps': [i, {'type': 'int', 'strict': 1}]},
    {'type': 'chain', 'steps': (i, i)},
    {'type': 'chain', 'steps': [{'type': 'chain', 'steps': []}]},
    {'type': 'lax-or-strict', 'lax_schema': i, 'strict_schema': i, 'strict': 1},
    {'type': 'json-or-python', 'json_schema': i, 'python_schema': 5},
    classes=[SchemaValidator],
)
for schema in (
    cs.chain_schema([i, cs.chain_schema([s, fl]), cs.nullable_schema(i)]),
    cs.json_or_python_schema(cs.list_schema(i), cs.nullable_schema(s)),
    cs.lax_or_strict_schema(cs.list_schema(i), cs.nullable_schema(s)),
    cs.custom_error_schema(cs.list_schema(i), 'missing'),
    cs.with_default_schema(cs.list_schema(i), default=1),
):
    print(SchemaValidator(schema).title)
