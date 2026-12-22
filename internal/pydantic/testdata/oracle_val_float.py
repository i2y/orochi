from decimal import Decimal
from enum import Enum
from fractions import Fraction

from oraclelib import *


class Sub(float):
    pass


class E(float, Enum):
    half = 0.5


class F:
    def __float__(self):
        return 1.25


class Index:
    def __index__(self):
        return 3


nan, inf = float('nan'), float('inf')
py = [0, 1, -1, True, 1.0, -0.0, 1.5, 1e308, 5e-324, nan, inf, -inf, 2**53 + 1, 10**400, -(10**400)]
py += ['1', '1.5', ' 1.5 ', '1e3', '1E-3', '.5', '5.', '+1.5', '-1.5', '1_000.5', '1__0', '_1', 'nan', 'NaN', '-nan', 'inf', '-inf', 'Infinity', '-INFINITY', 'infinit', '', ' ', 'x', '1,5', '0x1p3', '٣.٥', '1e400', '1e-400', '1.5\n', '0.1' + '0' * 50 + '1']
py += [b'1.5', b'x', b'\xff', bytearray(b'2'), Decimal('1.5'), Decimal('NaN'), Decimal('sNaN'), Fraction(1, 3), Sub(2.5), E.half, once('F()', F), once('Index()', Index), None, [], {}, 1j, float]
js = ['0', '-0', '-0.0', '1', '1.5', '1e3', '1e400', '-1e400', '1e-400', '0.1', '123456789012345678901234567890', '1.7976931348623159e308', '2.2250738585072011e-308', 'true', 'null', '"1.5"', '"nan"', '"x"', '[]', '{}', 'NaN', 'Infinity', '-Infinity', '1.', '.5', '1e', '-', '--1']
st = ['1.5', '1', 'nan', 'inf', ' 2 ', 'x', '', '1e400']
check('float', cs.float_schema(), py, js, st)
check('allow_inf_nan=False', cs.float_schema(allow_inf_nan=False), [nan, inf, -inf, 1.5, 'nan', 'inf', '1e400', 10**400], ['NaN', 'Infinity', '1e400', '1.5', '"nan"'], ['nan', '1'])
one('allow_inf_nan=False in the config', cs.float_schema(), [nan, inf, 1.5], ['NaN', '1'], config={'allow_inf_nan': False})
one('schema wins over config', cs.float_schema(allow_inf_nan=True), [nan], ['NaN'], config={'allow_inf_nan': False})
one('strict in the schema', cs.float_schema(strict=True), [1, 1.5, True, '1.5'], ['1', '1.5', '"1.5"'], ['1.5'])
for name, x in (('gt', 1.5), ('ge', 1.5), ('lt', 1.5), ('le', 1.5), ('multiple_of', 0.5)):
    check(f'{name}={x}', cs.float_schema(**{name: x}), [1, 1.5, 2, 1.25, -1.5, 0, nan, inf, -inf, '1.5', 'x', 1e300], ['1', '1.5', '2.25', 'NaN'], ['1.5', '1.6'])
one('multiple_of=0.1', cs.float_schema(multiple_of=0.1), [0.1, 0.2, 0.3, 0.7, 1.1, 0.15, 1e10, 123456.7, 0.30000000000000004])
one('multiple_of=0.01', cs.float_schema(multiple_of=0.01), [0.01, 0.29, 1.13, 1.135])
one('multiple_of=0', cs.float_schema(multiple_of=0.0), [0.0, 1.0])
one('all constraints', cs.float_schema(gt=0, ge=1, lt=10, le=9, multiple_of=0.5), [0, 0.5, 1, 9, 9.5, 10, 3.25])
one('whole bounds', cs.float_schema(gt=1, lt=10**20), [1, 1.0, 2, 1e20])
one('bounds not finite', cs.float_schema(gt=nan, lt=inf), [1, inf])
schemas('wrong schemas', {'type': 'float', 'gt': 'x'}, {'type': 'float', 'gt': None}, {'type': 'float', 'gt': 10**400}, {'type': 'float', 'strict': 0}, {'type': 'float', 'allow_inf_nan': 'x'}, {'type': 'float', 'multiple_of': 0})
