# White space, digits and letters of other scripts around and in the values of
# every validator that reads a str, documents with many equal strings, and
# the largest patterns that the Rust engine takes.
import random

from pydantic_core import SchemaError, SchemaValidator, ValidationError, from_json, to_json


def outcome(f, *args):
    try:
        return ascii(f(*args))
    except ValidationError as e:
        return '; '.join(ascii((x['type'], x['msg'])) for x in e.errors(include_url=False))


def validator(kind, config=None, **k):
    return SchemaValidator({'type': kind, **k}, config).validate_python


print('white space')
READERS = [('str', 'a'), ('int', '1'), ('float', '1'), ('bool', '1'), ('decimal', '1'), ('fraction', '1'), ('complex', '1'), ('uuid', '1' * 32), ('date', '2020-01-01'), ('datetime', '2020-01-01T00:00'), ('time', '01:02'), ('timedelta', 'P1D'), ('url', 'http://a')]
SPACES = [*range(0x21), 0x7F, 0x85, 0xA0, 0xAD, 0x1680, 0x180E, *range(0x2000, 0x2010), 0x2028, 0x2029, 0x202F, 0x205F, 0x2060, 0x3000, 0xFEFF]
for kind, value in READERS:
    validate = validator(kind, strip_whitespace=True) if kind == 'str' else validator(kind)
    for c in SPACES:
        print(kind, hex(c), outcome(validate, chr(c) + value + chr(c)))

print('digits')
for kind in 'int', 'float', 'decimal', 'complex':
    for c in '²³¹¼٠٣۹߀०৯๐༡၀០᠐ⅠⅫ①〇一二〡０９𝟎𝟗🄀𐄇':
        print(kind, hex(ord(c)), outcome(validator(kind), c), outcome(validator(kind), '1' + c))

print('letters')
source = random.Random(5)
for _ in range(300):
    s = ''.join(source.choice('ΣσςΑα\u0345\u0301.:\'aA ẞßİıIiǅ\u00ad𐐀Ω1-_\u2019\u180e') for _ in range(source.randint(1, 9)))
    print(ascii(s), outcome(validator('str', to_lower=True), s), outcome(validator('str', to_upper=True), s), outcome(validator('str', to_lower=True, pattern='^[^A-Z]*$', max_length=6), s))

print('many strings')
keys = [''.join(source.choice('abé日\U0001f600\x00"\\') for _ in range(source.choice((1, 2, 3, 10, 63, 64, 65)))) for _ in range(5000)]
value = [{k: k, k[::-1]: [k, k]} for k in keys + keys[:500]]
document = to_json(value)
for mode in True, False, 'all', 'keys', 'none':
    print(mode, from_json(document, cache_strings=mode) == value, SchemaValidator({'type': 'any'}, {'cache_strings': mode}).validate_json(document) == value)

print('nesting')
for name, wrap in ('list', lambda x: [x]), ('dict', lambda x: {'a': x}), ('tuple', lambda x: (x,)):
    schema = {'list': {'type': 'list'}, 'dict': {'type': 'dict'}, 'tuple': {'type': 'tuple', 'variadic_item_index': 0, 'items_schema': [{'type': 'any'}]}}[name]
    for depth in 9, 100, 199, 200, 201, 254, 255, 256, 300:
        x = 1
        for _ in range(depth):
            x = wrap(x)
        for f in to_json, SchemaValidator(schema).validate_python:
            try:
                r = f(x)
                print(name, depth, r == x or len(r))
            except ValueError as e:
                print(name, depth, type(e).__name__, e)
        document = b'[' * depth + b']' * depth
        for f in from_json, SchemaValidator({'type': 'any'}).validate_json:
            try:
                print(name, depth, len(f(document)))
            except ValueError as e:
                print(name, depth, type(e).__name__, ascii(str(e).split('\n    For further')[0]))

print('large patterns')
for piece in '\\w', '.', 'a', '[^a]', '\\pL', '(?i)k', 'é', '\\d', '(a|b)', '(?:)', '\\b', '[ab]', '(?-u:a)', '[\\w--\\d]', 'abc':
    for n, m in (10, 50), (100, 10), (100, 100), (500, 50), (1000, 10), (1000, 200):
        pattern = f'(?:(?:{piece}){{{n}}}){{{m}}}'
        try:
            SchemaValidator({'type': 'str', 'pattern': pattern})
            print(pattern, 'fits')
        except SchemaError as e:
            print(pattern, ascii(str(e)[-80:]))
