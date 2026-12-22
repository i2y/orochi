# The schema type json: which inputs hold a text, the errors, the strs of the
# cache, partial mode, and a validator for the value.
from pydantic_core import SchemaValidator, ValidationError, core_schema as cs


def show(v, value, **kwargs):
    for method in 'validate_python', 'validate_strings', 'validate_json':
        try:
            result = getattr(v, method)(value, **kwargs)
            text = f'{type(result).__name__} {result!r}'
        except ValidationError as e:
            text = f'{e.title} {e.errors(include_url=False)}'
        except Exception as e:
            text = f'{type(e).__name__}: {e}'
        print(' ', method, ascii(value)[:80], ascii(kwargs), '->', ascii(text)[:400])


class Bytes(bytes):
    pass


VALUES = [
    '1', b'1', bytearray(b'[1, "a"]'), Bytes(b'{"a": null}'), '"\\"[1, 2]\\""', '"5"', b'"\\"5\\""', '"x"', '[NaN]', '{"a": 1, "a": 2}',
    '', ' ', '[', '[1,\n x]', b'"\xff"', '"\ud800"', 1, 1.5, None, True, [1], {'a': '1'}, memoryview(b'1').tobytes(), object,
]
SCHEMAS = [
    cs.json_schema(), cs.json_schema(cs.any_schema()), cs.json_schema(cs.int_schema()), cs.json_schema(cs.int_schema(strict=True)),
    cs.json_schema(cs.list_schema(cs.int_schema())), cs.json_schema(cs.json_schema()), cs.json_schema(cs.json_schema(cs.int_schema())),
]
for schema in SCHEMAS:
    v = SchemaValidator(schema)
    print(v.title)
    for value in VALUES:
        show(v, value)
        show(v, value, strict=True)

print('partial')
for schema in SCHEMAS[0], SCHEMAS[4]:
    v = SchemaValidator(schema)
    for value in '[1, 2', '[1, "a', '[1, 2,', b'[1, 2, 3', '[1, x':
        for mode in False, True, 'trailing-strings':
            show(v, value, allow_partial=mode)

print('cache')
for mode in True, 'all', 'keys', 'none', False:
    v = SchemaValidator(cs.json_schema(), {'cache_strings': mode})
    a, b = v.validate_python('[{"key": "value"}, {"key": "value"}]')
    print(mode, list(a)[0] is list(b)[0], a['key'] is b['key'])

print('unions')
for choices in [cs.json_schema(cs.int_schema()), cs.str_schema()], [cs.str_schema(), cs.json_schema(cs.int_schema())], [cs.json_schema(), cs.bytes_schema()]:
    v = SchemaValidator(cs.union_schema(choices))
    print(v.title)
    for value in '1', b'1', bytearray(b'1'), 'x', b'x':
        show(v, value)

for schema in {'type': 'json', 'schema': 1}, {'type': 'json', 'schema': {}}, {'type': 'json', 'schema': {'type': 'nothing'}}:
    try:
        SchemaValidator(schema)
    except Exception as e:
        print(type(e).__name__, ascii(str(e))[:300])
