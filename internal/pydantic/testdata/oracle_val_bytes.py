from oraclelib import *


class Sub(bytes):
    pass


py = [b'', b'x', b'\xff', bytearray(b'y'), Sub(b's'), '', 'x', 'é', 'a\ud800', memoryview(b'x'), 1, None, [], [1]]
js = ['""', '"x"', '"\\u00e9"', '"aGk="', '1', 'null', '[]']
check('bytes', cs.bytes_schema(), py, js, ['x', 'é', ''])
one('strict in the schema', cs.bytes_schema(strict=True), [b'x', 'x', bytearray(b'x')], ['"x"'], ['x'])
one('min_length=2', cs.bytes_schema(min_length=2), [b'', b'a', b'ab', 'é', 'a'], ['"a"', '"ab"'], ['a'])
one('min_length=1', cs.bytes_schema(min_length=1), [b''])
one('max_length=2', cs.bytes_schema(max_length=2), [b'ab', b'abc', 'éé', bytearray(b'abc')], ['"abc"'])
one('max_length=1', cs.bytes_schema(max_length=1), [b'ab'])
texts = ['"aGk="', '"aGk"', '"_-8="', '"/+8="', '"6869"', '"686"', '"zz"', '"ABcd"', '"!"', '""', '" aGk="', '"aGl="', '1']
strings = ['aGk=', '_-8=', '/+8=', '6869', '686', 'zz', '', '!']
for mode in 'utf8', 'base64', 'hex':
    one(f'val_json_bytes={mode}', cs.bytes_schema(), ['aGk=', '6869', b'6869'], texts, strings, config={'val_json_bytes': mode})
one('val_json_bytes=base64, lengths', cs.bytes_schema(max_length=1), [], ['"aGk="', '"aA=="'], config={'val_json_bytes': 'base64'})
one('val_json_bytes=x', cs.bytes_schema(), [], ['"x"'], config={'val_json_bytes': 'x'})
schemas('wrong schemas', {'type': 'bytes', 'min_length': 'x'}, {'type': 'bytes', 'max_length': -1}, {'type': 'bytes', 'strict': 'x'})
