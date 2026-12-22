# The keys of JSON objects and of dicts of strings as input: every type that a
# key can have, errors at a key, keys that are there twice, fields found by
# alias, and tags of unions.
import json
from decimal import Decimal
from enum import Enum

from pydantic_core import SchemaValidator, ValidationError, core_schema as cs


def show(f, *args, **kwargs):
    try:
        return f'{f(*args, **kwargs)!r}'
    except ValidationError as e:
        return ' | '.join(f"{x['type']} {x['loc']} {x['input']!r} {x['msg']}"[:240] for x in e.errors(include_url=False))
    except Exception as e:
        return f'{type(e).__name__}: {e}'


def both(v, text, **kwargs):
    lax, strict = show(v.validate_json, text, **kwargs), show(v.validate_json, text, strict=True, **kwargs)
    strings = show(v.validate_strings, json.loads(text), **kwargs) if text.startswith('{') and 'NaN' not in text else ''
    print('  json   ', ascii(text)[:200], ascii(lax), '=' if strict == lax else ascii(strict))
    if strings:
        print('  strings', ascii(strings))


class Color(Enum):
    RED = 'red'
    ONE = 1


class IntColor(int, Enum):
    ONE = 1
    TWO = 2


KEYS = [
    '', '1', ' 1 ', '-1', '1_000', '1.0', '1.5', 'x', 'true', 'off', '\xe9', '\u65e5\u672c', '\U0001f600', 'a"b\\c\n', '\0', 'x' * 100, '9' * 30, 'nan', 'inf', '1e3',
    '2024-02-29', '2023-02-29', '2024-02-29T12:34:56Z', '12:34:56', '12:34', 'PT1H', '1 day', '3 days, 1:02:03', '1700000000', '1700000000000',
    '12345678-1234-5678-1234-567812345678', '12345678123456781234567812345678', '1+2j', 'red', 'ONE', 'http://a.b/c', '1/3', 'YWJj', 'YWI=', 'null', '[1]', '"1"',
]
SCHEMAS = {
    'any': cs.any_schema(), 'str': cs.str_schema(), 'str of numbers': cs.str_schema(coerce_numbers_to_str=True, max_length=20), 'pattern': cs.str_schema(pattern='^[a-z]+$', to_upper=True),
    'bool': cs.bool_schema(), 'int': cs.int_schema(), 'int > 0': cs.int_schema(gt=0), 'float': cs.float_schema(), 'finite': cs.float_schema(allow_inf_nan=False),
    'decimal': cs.decimal_schema(), 'fraction': {'type': 'fraction'}, 'complex': cs.complex_schema(), 'bytes': cs.bytes_schema(), 'date': cs.date_schema(), 'time': cs.time_schema(), 'datetime': cs.datetime_schema(), 'timedelta': cs.timedelta_schema(),
    'uuid': cs.uuid_schema(), 'url': cs.url_schema(), 'none': cs.none_schema(), 'nullable int': cs.nullable_schema(cs.int_schema()), 'literal': cs.literal_schema(['red', 1, True, '1']),
    'literal of ints': cs.literal_schema([1, 2]), 'enum': cs.enum_schema(Color, list(Color)), 'int enum': cs.enum_schema(IntColor, list(IntColor), sub_type='int'),
    'json': cs.json_schema(), 'json int': cs.json_schema(cs.int_schema()), 'int or str': cs.union_schema([cs.int_schema(), cs.str_schema()]), 'str or int': cs.union_schema([cs.str_schema(), cs.int_schema()]),
    'left to right': cs.union_schema([cs.int_schema(), cs.str_schema()], mode='left_to_right'), 'float, int or bool': cs.union_schema([cs.float_schema(), cs.int_schema(), cs.bool_schema()]), 'date or str': cs.union_schema([cs.date_schema(), cs.str_schema()]),
    'list': cs.list_schema(), 'dict': cs.dict_schema(), 'tuple': cs.tuple_schema([cs.any_schema()]), 'set': cs.set_schema(), 'generator': cs.generator_schema(cs.str_schema()),
    'lax or strict': cs.lax_or_strict_schema(cs.int_schema(), cs.str_schema()), 'json or python': cs.json_or_python_schema(cs.int_schema(), cs.str_schema()),
    'after': cs.no_info_after_validator_function(lambda x: (x, type(x).__name__), cs.int_schema()), 'before': cs.no_info_before_validator_function(lambda x: x[::-1], cs.str_schema()),
    'wrap': cs.no_info_wrap_validator_function(lambda x, h: (x, h(x)), cs.int_schema()), 'plain': cs.no_info_plain_validator_function(lambda x: (type(x).__name__, x)),
    'chain': cs.chain_schema([cs.str_schema(strip_whitespace=True), cs.int_schema()]), 'custom': cs.custom_error_schema(cs.int_schema(), 'my_type', custom_error_message='My message'),
    'base64': None,
}
for name, schema in SCHEMAS.items():
    config = None
    if schema is None:
        schema, config = cs.bytes_schema(), {'val_json_bytes': 'base64'}
    v = SchemaValidator(cs.dict_schema(schema, cs.any_schema()), config)
    print(name, v.title)
    for key in KEYS:
        text = json.dumps({key: 0}, ensure_ascii=False)
        if name == 'generator':
            print('  json   ', ascii(key)[:200], show(lambda: [list(k) for k in v.validate_json(text)]) if len(key) else '')
        else:
            both(v, text)

print('keys that are there twice')
for schema in cs.dict_schema(cs.str_schema(), cs.int_schema()), cs.dict_schema(cs.int_schema(), cs.int_schema()), cs.dict_schema(cs.float_schema(), cs.any_schema()):
    v = SchemaValidator(schema)
    for text in '{"1": 1, "2": 2, "1": 3}', '{"1": "x", "1": 3}', '{"1": 1, "1": "x"}', '{"1": 1, "01": 2, "1.0": 3}', '{"x": 1, "x": 2}', '{"a": "x", "b": "y"}', '{"": 1}', '{}':
        both(v, text)
for schema in cs.dict_schema(cs.int_schema(), cs.int_schema(), min_length=2), cs.dict_schema(cs.int_schema(), cs.int_schema(), max_length=1):
    v = SchemaValidator(schema)
    for text in '{}', '{"1": 1}', '{"1": 1, "1": 2}', '{"1": 1, "2": 2}', '{"1": 1, "2": 2, "x": 3}':
        both(v, text)
v = SchemaValidator(cs.dict_schema(cs.int_schema(), cs.dict_schema(cs.date_schema(), cs.list_schema(cs.int_schema()))))
for text in '{"1": {"2024-01-02": [1, 2]}}', '{"1": {"2024-01-02": [1, "x"], "y": [null]}, "z": {"w": 1}}', '{"a.b\\n": {"2024-01-02": []}}':
    both(v, text)

print('partial')
v = SchemaValidator(cs.dict_schema(cs.int_schema(), cs.list_schema(cs.int_schema())))
for text in '{"1": [1, 2', '{"1": [1], "2', '{"1": [1], "2"', '{"1": [1], "2":', '{"1": [1], "2": [1, "', '{"x": [1], "2": [1]', '{"1": [1], "x": [1]':
    for mode in False, True, 'trailing-strings':
        print('  json   ', ascii(text), mode, show(v.validate_json, text, allow_partial=mode))

print('typed dicts')
field = cs.typed_dict_field
FIELDS = {
    'plain': field(cs.int_schema()),
    'camel_case': field(cs.int_schema(), validation_alias='camelCase'),
    'either': field(cs.int_schema(), validation_alias=[['e1'], ['e2', 'x'], ['e3', 1]], required=False),
    'path': field(cs.str_schema(), validation_alias=['deep', 'er', 0, 'k'], required=False),
    '\xe9t\xe9': field(cs.any_schema(), required=False),
}
TEXTS = [
    '{"plain": 1, "camelCase": 2}', '{"plain": 1, "camel_case": 2}', '{"plain": "1", "camelCase": "2", "e1": 3, "e2": {"x": 4}, "e3": [5, 6]}',
    '{"plain": 1, "camelCase": 2, "e2": {"x": 4}, "e3": [5, 6]}', '{"plain": 1, "camelCase": 2, "e2": 3, "e3": [5, 6]}', '{"plain": 1, "camelCase": 2, "e2": {"y": 4}, "e3": [5]}',
    '{"plain": 1, "camelCase": 2, "deep": {"er": [{"k": "v"}]}}', '{"plain": 1, "camelCase": 2, "deep": {"er": [{"k": 1}]}}', '{"plain": 1, "camelCase": 2, "deep": {"er": {"0": {"k": "v"}}}}',
    '{"plain": 1, "plain": "x", "camelCase": 2}', '{"plain": "x", "plain": 1, "camelCase": 2}', '{"plain": 1, "camelCase": 2, "e2": {"x": 4, "x": 5}}', '{"plain": 1, "camelCase": 2, "e1": "x"}',
    '{"plain": 1, "camelCase": 2, "\xe9t\xe9": 3, "extra": 4, "extra": "5", "x y": null}', '{"plain": 1, "camelCase": 2, "\\u00e9t\\u00e9": 3}', '{}', '[]', 'null', '"x"', '{"plain": null, "camelCase": [], "z": 1}',
]
for extra in 'ignore', 'allow', 'forbid':
    for settings in {}, {'extras_schema': cs.int_schema()}:
        if settings and extra != 'allow':
            continue
        for config in {}, {'loc_by_alias': False}, {'validate_by_name': True}, {'validate_by_name': True, 'validate_by_alias': False}:
            v = SchemaValidator(cs.typed_dict_schema(FIELDS, extra_behavior=extra, **settings), config)
            print(extra, sorted(settings), config)
            for text in TEXTS:
                both(v, text)

print('tagged unions')
cat = cs.typed_dict_schema({'kind': field(cs.literal_schema(['cat', 'kitten'])), 'lives': field(cs.int_schema())})
dog = cs.typed_dict_schema({'kind': field(cs.literal_schema(['dog'])), 'barks': field(cs.bool_schema())})
number = cs.typed_dict_schema({'kind': field(cs.any_schema()), 'n': field(cs.float_schema(), required=False)})
choices = {'cat': cat, 'kitten': cat, 'dog': dog, 1: number, '2': number, IntColor.TWO: dog}
for discriminator in 'kind', ['meta', 'kind'], [['kind'], ['meta', 'kind']], ['tags', 1], lambda x: x.get('kind') if isinstance(x, dict) else type(x).__name__:
    v = SchemaValidator(cs.tagged_union_schema(choices, discriminator))
    print(v.title if not callable(discriminator) else 'function')
    for text in [
        '{"kind": "cat", "lives": 9}', '{"kind": "kitten", "lives": "x"}', '{"kind": "dog", "barks": true}', '{"kind": 1}', '{"kind": "1"}', '{"kind": 1.0}', '{"kind": true}', '{"kind": 2}', '{"kind": "2"}', '{"kind": null}', '{"kind": [1]}',
        '{"kind": "cow"}', '{"lives": 9}', '{"meta": {"kind": "cat"}, "kind": "dog"}', '{"meta": {"kind": "cat"}, "lives": 1}', '{"meta": 1}', '{"tags": [0, "dog"], "barks": 0}', '{"tags": ["dog"]}', '{"kind": "dog", "kind": "cat", "lives": 1}', '"cat"', '[]', '1',
    ]:
        both(v, text)

print('many fields')
for n in 1, 63, 64, 65, 130:
    fields = {f'f{i}': field(cs.int_schema(), required=False) for i in range(n)}
    text = json.dumps({f'f{i}': i for i in reversed(range(n + 2))})
    for extra in 'ignore', 'allow', 'forbid':
        both(SchemaValidator(cs.typed_dict_schema(fields, extra_behavior=extra)), text)
        both(SchemaValidator(cs.typed_dict_schema(fields, extra_behavior=extra)), json.dumps({f'f{i}': i for i in range(0, n, 3)}))

print('many strs')
v = SchemaValidator(cs.dict_schema(cs.str_schema(), cs.str_schema()))
for prefix in '', 'k', '\xe9', 'a longer key, more than one word \u732b ', '\U0001f431':
    # More than there is room for in a cache of strs, twice.
    want = {f'{prefix}{i}': f'{i} {prefix}' for i in range(12000)}
    text = json.dumps(want, ensure_ascii=False)
    print(v.validate_json(text) == want, v.validate_json(json.dumps(want)) == want, len(v.validate_json(text)))
