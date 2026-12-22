# A key with a lone surrogate: the serializer of str replaces it, the others
# raise.
from pydantic_core import SchemaSerializer, to_json, to_jsonable_python


class Sub(str):
    pass


KEYS = ['\ud800', 'a\udfff"b\n', '\ud83d\ude00', 'é\ud800', Sub('\ud800')]


def show(f, *args, **kwargs):
    try:
        print('  ', ascii(f(*args, **kwargs)))
    except Exception as e:
        print('  ', type(e).__name__, ascii(str(e)))


for key in KEYS:
    print(ascii(key))
    for name, schema in {
        'str': {'type': 'dict', 'keys_schema': {'type': 'str'}}, 'any': {'type': 'dict'},
        'nullable': {'type': 'dict', 'keys_schema': {'type': 'nullable', 'schema': {'type': 'str'}}},
        'chain': {'type': 'dict', 'keys_schema': {'type': 'chain', 'steps': [{'type': 'str'}]}},
        'ordered-dict': {'type': 'ordered-dict', 'keys_schema': {'type': 'str'}},
        'value': {'type': 'dict', 'values_schema': {'type': 'str'}},
    }.items():
        print(' ', name)
        s = SchemaSerializer(schema)
        value = {'first': 'x', key: 'y', 'last': 'z'} if name != 'value' else {'a': key}
        if name == 'ordered-dict':
            import collections
            value = collections.OrderedDict(value)
        show(s.to_json, value)
        show(s.to_json, value, ensure_ascii=True)
        show(s.to_json, value, indent=1)
        show(s.to_json, value, exclude={'first'})
        show(s.to_python, value, mode='json')
    show(to_json, {key: 1})
    show(to_jsonable_python, {key: 1})
