# from_json: values, options, errors with their positions, partial mode, and
# which strs are made once.
from pydantic_core import from_json


def show(*args, **kwargs):
    try:
        result = repr(from_json(*args, **kwargs))
    except Exception as e:
        result = f'{type(e).__name__}: {e} {getattr(e, "__notes__", None)}'
    if len(result) > 300:
        result = f'{result[:100]}...{result[-100:]} ({len(result)})'
    print(*[ascii(a)[:80] for a in args], ascii(kwargs), '->', ascii(result))


class Str(str):
    pass


class Bytes(bytes):
    pass


# The arguments.
show()
show(b'1', 2)
show(b'1', 2, 3)
show(b'1', foo=1)
show(b'1', foo=1, bar=2)
show(data=b'1')
show(b'1', data=b'2')
show(b'1', cache_strings='all', allow_inf_nan=True, allow_partial=False)
for value in 1, 'x', None, True:
    show(b'1', allow_inf_nan=value)
for value in 1, 'x', 'all', 'keys', 'none', True, False, None, 'ALL', b'all', '\ud800', Str('keys'):
    show(b'1', cache_strings=value)
for value in 1, 'x', 'on', 'off', 'trailing-strings', True, False, None, Str('on'):
    show(b'[1', allow_partial=value)
show(1, cache_strings=7)
show(1, allow_inf_nan=7, cache_strings='x')
show(b'x', allow_partial=1, cache_strings='x')
for data in '[1]', Str('[1]'), b'[1]', Bytes(b'[1]'), bytearray(b'[1]'), 1, None, [1], (), '\ud800', '"\xe9\u0100\U0001f600"', '', b'':
    show(data)
show(memoryview(b'1').tobytes())
print(from_json.__text_signature__, from_json.__doc__, from_json.__name__, from_json.__module__)

# Values.
for text in [
    'null', 'true', 'false', ' [ ] ', '{ }', '0', '-0', '-0.0', '0.0', '1e5', '1E-5', '1.5e+3', '1e400', '-1e400', '1e-400',
    '9223372036854775807', '9223372036854775808', '-9223372036854775808', '-9223372036854775809', '18446744073709551616',
    '123456789012345678901234567890', '0.1', '0.30000000000000004', '1.7976931348623157e308', '5e-324', '2.4703282292062328e-324',
    '9007199254740993.0', '123456789012345678901234567890.5', '7' * 4300, '7' * 4301, '-' + '7' * 4301, '7' * 4301 + '.5',
    '7' * 4300 + '.5', '0.' + '0' * 5000 + '1e5001', '0.' + '0' * 100000 + '1e100001', '1' + '0' * 4000 + '.0e-4000',
    '{"a": 1, "b": 2, "a": 3}', '{"": {"": []}}', '[[], {}, [[]], [{}]]', '[1, "a", null, true, false, 1.5, {"k": [1]}]',
    r'"\"\\\/\b\f\n\r\t"', r'"\u0041\u00e9\u20ac\ud83d\ude00"', '"\x7f"', '"\xe9"', '"\xff\u0100"', '"\u65e5\u672c"', '"\U0001f600a"',
    '"' + 'x' * 100 + '\xe9"', '"' + '\u65e5' * 100 + '"', '"a"', '"\u0100"', '"\U0010ffff"', r'"\u0000"',
]:
    show(text)
for text in '[NaN, Infinity, -Infinity]', '[NaN]', '[Infinity]', '[-Infinity]', '-NaN', 'Nan', 'Inf', 'nan':
    show(text)
    show(text, allow_inf_nan=False)

# Errors.
for text in [
    b'', b' ', b'[', b'[1', b'[1,', b'[1,]', b'[1 2]', b'[,]', b']', b'{', b'{"a"', b'{"a":', b'{"a":1', b'{"a":1,', b'{"a":1,}', b'{a:1}',
    b'{"a" 1}', b'{"a":1 "b"}', b'{1:1}', b'{"a":1,2}', b'1 1', b'[1] x', b'tru', b'trux', b'nul', b'falze', b'01', b'-', b'-a', b'1.', b'1.a', b'1e',
    b'1e+', b'1e+a', b'+1', b'.5', b'"', b'"a', b'"a\n"', b'"\x00"', b'"\\"', b'"\\x"', b'"\\u12"', b'"\\u12g4"', b'"\\ud800"', b'"\\ud800\\n"',
    b'"\\ud800x"', b'"\\ud800\\u0041"', b'"\\udc00"', b'"\\ud83d\\ude0', b'"\xff"', b'"abc\xe2\x82"', b'"\xed\xa0\x80"', b'"\\n\xff"', b'\xef\xbb\xbf1',
    b'\x00', b'[1,\n2,\n x]', b'\n\n', b'{"a":\n\n"b\n"}', b'"' + b'\xc3\xa9' * 10 + b'\xff"',
    b'[' * 1000, b'{"a":' * 1000, b'[' * 200 + b'1' + b']' * 200, b'[' * 201 + b']' * 201, b'[' * 201 + b'1' + b']' * 201, b'[' * 202 + b']' * 202,
]:
    show(text)
    show(text, allow_partial=True)
    show(text, allow_partial='trailing-strings')

# Partial mode, cut off everywhere.
text = '{"a": "v\xe9l\\u00e9e\\n", "b": [true, null, {"c": -1.5e3, "d": "\\ud83d\\ude00"}, 12], "e": {}} '.encode()
for end in range(len(text) + 1):
    show(text[:end], allow_partial='on')
    show(text[:end], allow_partial='trailing-strings')

# The cache of strs.
for mode in 'all', 'keys', 'none':
    a, b = from_json(b'[{"key_1": "value"}, {"key_1": "value"}]', cache_strings=mode)
    print(mode, list(a)[0] is list(b)[0], a['key_1'] is b['key_1'])
for size in 0, 1, 2, 63, 64:
    for char in 'x', '\xe9', '\u65e5':
        a, b = from_json(f'["{char * size}", "{char * size}"]')
        print(size, ascii(char), a == b == char * size, a is b)
many = [f'string {i}' for i in range(20000)]
print(from_json('["' + '", "'.join(many) + '"]') == many, from_json('["' + '", "'.join(many) + '"]') == many)
data = bytearray(b'["one", "two"]')
result = from_json(data)
data[:] = b'xxxxxxxxxxxxxx'
print(result)
