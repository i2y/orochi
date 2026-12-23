from enum import Enum, IntEnum

from oraclelib import *


class I(int):
    pass


class S(str):
    pass


class F(float):
    pass


class E(Enum):
    a = 'A'
    b = 2


class N(IntEnum):
    one = 1


nan, inf = float('nan'), float('inf')
ser('any', cs.any_schema(), [None, 1, 'x', b'x', 1.5, [1, (2,)], {'a': {1}}, E.a, object])
ser('none', cs.none_schema(), [None, 1])
ser('bool', cs.bool_schema(), [True, False, 1, 'x', None])
ser('int', cs.int_schema(), [1, -5, 10**30, True, I(3), N.one, 1.0, 1.5, '1', None])
ser('float', cs.float_schema(), [1.0, 1.5, -0.0, 0.1, 1e16, 1e-7, 1.5e300, 5e-324, 123456789012345680.0, 1e15, 100000.0, nan, inf, -inf, F(2.5), 1, True, '1.5', None])
for mode in 'null', 'constants', 'strings':
    ser(f'float, ser_json_inf_nan={mode}', cs.float_schema(), [nan, inf, -inf, 1.0], {'ser_json_inf_nan': mode})
    ser(f'any, ser_json_inf_nan={mode}', cs.any_schema(), [nan, [inf], {nan: -inf}], {'ser_json_inf_nan': mode})
ser('str', cs.str_schema(), ['', 'x', 'é😀', '"\\/\b\f\n\r\t\x00\x1f\x7f\u2028', S('sub'), E.a, b'x', 1, None, 'a\ud800'])
s = SchemaSerializer(cs.str_schema())
for x in 'é', '😀', '\x7f\x80', 'a"\n\\', '\u2028':
    say(f'ensure_ascii {x!r}', s.to_json, x, ensure_ascii=True)
ser('bytes', cs.bytes_schema(), [b'', b'x', 'é'.encode(), b'\xff', bytearray(b'y'), 'x', 1])
for mode in 'utf8', 'base64', 'hex':
    ser(f'bytes, ser_json_bytes={mode}', cs.bytes_schema(), [b'hi?>', b'\xff\xfe\xfd\xfb'], {'ser_json_bytes': mode})
    ser(f'any, ser_json_bytes={mode}', cs.any_schema(), [b'\xff', bytearray(b'x'), {b'\xfb': b'x'}], {'ser_json_bytes': mode})
