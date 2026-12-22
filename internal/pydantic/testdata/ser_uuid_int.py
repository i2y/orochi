# UUIDs whose int is not one of 128 bits.
import uuid

from pydantic_core import SchemaSerializer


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


for n in -1, 2**128, 2**128 - 1, 'x', 1.5, True:
    class U(uuid.UUID):
        __hash__ = object.__hash__

    u = U(int=5)
    U.int = property(lambda self: n)
    three(f'UUID {n}', {'type': 'uuid'}, u)
    three(f'UUID {n} any', {'type': 'any'}, u)
    three(f'UUID {n} key', {'type': 'dict', 'keys_schema': {'type': 'uuid'}}, {u: 1})
