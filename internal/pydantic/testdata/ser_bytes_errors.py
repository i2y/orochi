# Bytes that are not UTF-8: where the errors begin and end.
from pydantic_core import SchemaSerializer, to_jsonable_python


def show(name, f, *args, **kwargs):
    try:
        print(name, f(*args, **kwargs))
    except Exception as e:
        print(name, type(e).__name__, e)


def three(name, schema, value):
    s = SchemaSerializer(schema)
    show(f'{name} python', s.to_python, value)
    show(f'{name} mode json', s.to_python, value, mode='json')
    show(f'{name} json', s.to_json, value)


for b in (
    b'ab\xff', b'\xc3', b'a\xc3(', b'\xe2\x82', b'\xe2\x82(', b'\xe0\x80\x80', b'\xed\xa0\x80', b'\xf0\x9f\x98', b'\xf0\x9f\x98(',
    b'\xf0\x80\x80\x80', b'\xf4\x90\x80\x80', b'\xf5\x80', b'a\xf0\x9f', b'\x80',
):
    for typ in 'bytes', 'any':
        three(f'{b} {typ}', {'type': typ}, b)
        three(f'{b} {typ} key', {'type': 'dict', 'keys_schema': {'type': typ}}, {b: 1})
    try:
        to_jsonable_python(b)
    except UnicodeDecodeError as e:
        print(e.start, e.end, e.object)
