"""base64 and hex as the crates of the original decode them: every short text, and changes of longer ones."""

import itertools

from oraclelib import *


def v(mode):
    return SchemaValidator(cs.bytes_schema(), {'val_json_bytes': mode}).validate_python


def result(f, s):
    try:
        return f(s).hex() or '-'
    except ValidationError as e:
        e = e.errors(include_url=False)[0]
        return e['type'] + ' ' + e['ctx']['encoding_error']


base64, hexa = v('base64'), v('hex')
title('short base64')
for n in range(5):
    for t in itertools.product('AQ=-/', repeat=n):
        s = ''.join(t)
        print(s, result(base64, s))
title('longer base64')
for s in 'aGVsbG8gd29ybGQh', 'aGVsbG8gd29ybGQ=', 'aGVsbG8gd29ybA==', '_-_-_-_-_-_-_w':
    for i in range(len(s) + 1):
        for c in '', '=', '/', '+', '_', 'B', 'é', '\n', ' ':
            for t in s[:i] + c + s[i:], s[:i] + c + s[i + 1:]:
                print(ascii(t), result(base64, t))
title('hex')
for c in map(chr, range(0x180)):
    print(ascii(c), result(hexa, c), result(hexa, c + '0'), result(hexa, '0' + c), result(hexa, 'aB' + c + 'f'), sep=' | ')
print(result(hexa, '日本'), result(hexa, '日本語'), result(hexa, "'\""), result(hexa, '"0'), sep=' | ')

title('kinds')
b = b'abc'
val = SchemaValidator(cs.bytes_schema())
print(val.validate_python(b) is b, type(val.validate_python(bytearray(b'x'))), type(val.validate_json('"x"')))
for schema in cs.bytes_schema(), cs.bytes_schema(min_length=0), cs.bytes_schema(max_length=2, min_length=1, strict=True):
    for mode in 'utf8', 'base64', 'hex':
        print(repr(SchemaValidator(schema, {'val_json_bytes': mode})))
schemas('wrong lengths', *({'type': 'bytes', 'max_length': x} for x in (None, 1.5, True, 2**63, 2**64, -(2**70), '1')), classes=[SchemaValidator])
schemas('wrong mode', {'type': 'bytes'}, config={'val_json_bytes': 1}, classes=[SchemaValidator])
schemas('mode None', {'type': 'bytes'}, config={'val_json_bytes': None}, classes=[SchemaValidator])
