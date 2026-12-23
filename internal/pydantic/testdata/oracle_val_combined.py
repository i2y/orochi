from datetime import date

from oraclelib import *

i, s, fl = cs.int_schema(), cs.str_schema(), cs.float_schema()
fun = cs.no_info_plain_validator_function


def add(v):
    return f'{v}+'


def fail(v):
    raise ValueError(f'fails for {v!r}')


title('chain')
one('two steps', cs.chain_schema([s, i]), ['1', 'x', 1], ['"1"', '1'], ['1'])
one('functions', cs.chain_schema([fun(add), fun(add), fun(add)]), ['a'], ['1'])
one('one step', cs.chain_schema([i]), ['1'])
one('a chain in a chain', cs.chain_schema([cs.chain_schema([s, fun(add)]), fun(add)]), ['a', 1])
one('an error in the second step', cs.list_schema(cs.chain_schema([s, fun(fail)])), [['a', 1]])
one('strict', cs.chain_schema([i, i]), ['1', 1], strict=True)
print(SchemaValidator(cs.chain_schema([s, i])).title, SchemaValidator(cs.chain_schema([i])).title)
schemas('no steps', {'type': 'chain', 'steps': []}, classes=[SchemaValidator])
schemas('wrong schemas', {'type': 'chain'}, {'type': 'chain', 'steps': [1]}, {'type': 'chain', 'steps': i})

title('lax-or-strict')
schema = cs.lax_or_strict_schema(s, i)
check('lax str, strict int', schema, ['1', 1], ['"1"', '1'], ['1'])
one('strict=True in the schema', cs.lax_or_strict_schema(s, i, strict=True), ['1', 1])
one('strict in the config', schema, ['1', 1], config={'strict': True})
print(SchemaValidator(schema).title)
schemas('wrong schemas', {'type': 'lax-or-strict', 'lax_schema': i}, {'type': 'lax-or-strict', 'strict_schema': i}, {'type': 'lax-or-strict', 'lax_schema': i, 'strict_schema': 1})

title('json-or-python')
schema = cs.json_or_python_schema(s, i)
check('json str, python int', schema, ['1', 'x', 1], ['"1"', '1'], ['1', 'x'])
one('is-instance for Python', cs.json_or_python_schema(cs.no_info_after_validator_function(date.fromisoformat, s), cs.is_instance_schema(date)), [date(2020, 1, 1), '2020-01-01'], ['"2020-01-01"', '"x"', '1'], ['2020-01-01'])
print(SchemaValidator(schema).title)
schemas('wrong schemas', {'type': 'json-or-python', 'json_schema': i}, {'type': 'json-or-python', 'python_schema': i})

title('json')
py = ['1', '"x"', '[1, "a", null]', '{"a": 1}', b'1', bytearray(b'[2]'), '', '{', 'nan', 'NaN', '"\\ud800"', b'\xff', b'"\xff"', 1, None, [], '1 2']
check('json', cs.json_schema(), py, ['"1"', '"[1, {\\"a\\": 2}]"', '"["', '1', 'null'], ['1', '{', '[1]'])
check('json of list of int', cs.json_schema(cs.list_schema(i)), ['[1, "2"]', '["x"]', '{}', '[', 1], ['"[1]"', '"[\\"x\\"]"', '[1]'], ['[1]', '["x"]'])
one('json in a list, locations', cs.list_schema(cs.json_schema(cs.list_schema(i))), [['[1, "x"]', '[', 5]])
one('info in json', cs.json_schema(cs.with_info_plain_validator_function(lambda v, info: (v, info.mode))), ['[1]'], ['"[1]"'])
one('allow_inf_nan', cs.json_schema(fl), ['NaN', 'Infinity'], config={'allow_inf_nan': False})
print(SchemaValidator(cs.json_schema(i)).title, SchemaValidator(cs.json_schema()).title)
schemas('wrong schemas', {'type': 'json', 'schema': 1})

title('custom-error')
one('type and message', cs.custom_error_schema(i, 'my_error', custom_error_message='Bad {n}', custom_error_context={'n': 1}), ['x', 1], ['"x"'], ['x'])
one('no message', cs.custom_error_schema(i, 'missing'), ['x'])
one('context of a known type', cs.custom_error_schema(i, 'less_than', custom_error_context={'lt': 5.5}), ['x'])
one('many errors become one', cs.list_schema(cs.custom_error_schema(cs.list_schema(i), 'my_error', custom_error_message='Bad')), [[['x', 'y'], [1]]])
one('an exception stays', cs.custom_error_schema(fun(lambda v: v.nope), 'my_error', custom_error_message='Bad'), ['x'])
one('omit stays', cs.list_schema(cs.custom_error_schema(cs.with_default_schema(i, on_error='omit'), 'my_error', custom_error_message='Bad')), [['x', 1]])
print(SchemaValidator(cs.custom_error_schema(i, 'e', custom_error_message='m')).title)
schemas(
    'wrong schemas',
    {'type': 'custom-error', 'schema': i, 'custom_error_type': 'x'},
    {'type': 'custom-error', 'schema': i, 'custom_error_type': 'less_than'},
    {'type': 'custom-error', 'schema': i, 'custom_error_type': 'less_than', 'custom_error_context': {'lt': []}},
    {'type': 'custom-error', 'schema': i, 'custom_error_type': 'x', 'custom_error_message': 'm', 'custom_error_context': 1},
)
