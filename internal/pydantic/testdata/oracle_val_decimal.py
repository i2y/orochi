from decimal import Decimal as D
from enum import Enum
from fractions import Fraction as F

from oraclelib import *


class Sub(D):
    pass


class SubF(F):
    pass


class E(Enum):
    a = D('1.5')


class Dec:
    def __str__(self):
        return '1.5'

    def __repr__(self):
        return 'Dec()'


big = 10**40
nan = float('nan')
py = [0, 1, -1, True, big, 1.0, 1.5, 0.1, 1e300, nan, float('inf'), '1', '1.50', ' 1.5 ', '1e3', '1E-7', '1_000', '.5', '5.', 'x', '', 'nan', 'sNaN', 'Infinity', '-inf', '٣', '0x1', '-0', D('1.50'), D('NaN'), D('sNaN'), D('-Infinity'), Sub('1.5'), E.a, F(1, 2), b'1.5', None, [], (0, (1, 5), -1), [0, [1, 5], -1], 1j, once('Dec()', Dec)]
js = ['1', '-0', '1.50', '0.1', '1e3', '1e400', '123456789012345678901234567890.123456789', '"1.50"', '"x"', '"NaN"', 'NaN', 'Infinity', 'true', 'null', '[]', '{}', '[0, [1, 5], -1]']
check('decimal', cs.decimal_schema(), py, js, ['1.5', 'x', 'nan', ''])
check('allow_inf_nan=True', cs.decimal_schema(allow_inf_nan=True), [D('NaN'), D('sNaN'), 'inf', nan, '1'], ['NaN', '"-Infinity"', '1e400'], ['nan'])
one('allow_inf_nan in the config', cs.decimal_schema(), ['nan'], config={'allow_inf_nan': True})
one('strict in the schema', cs.decimal_schema(strict=True), ['1', 1, 1.5, D(1)], ['1', '"1"'], ['1'])
for name in 'gt', 'ge', 'lt', 'le':
    check(f'{name}=1.5', cs.decimal_schema(**{name: D('1.5')}), [1, '1.5', D('1.50'), 2, 1.5, 'x'], ['1.5', '1', '2'], ['1.5'])
    one(f'{name}=1.5, NaN and infinities', cs.decimal_schema(allow_inf_nan=True, **{name: D('1.5')}), ['nan', 'inf', '-inf'])
check('multiple_of=0.1', cs.decimal_schema(multiple_of=D('0.1')), ['0.3', '0.35', 1, 0.3, big, D('1e-1')], ['0.3', '0.35'])
one('multiple_of, infinities', cs.decimal_schema(multiple_of=D('0.1'), allow_inf_nan=True), ['inf', 'nan'])
numbers = ['0', '1', '12', '123', '1.2', '1.23', '12.3', '0.12', '0.012', '1e2', '1e3', '1e-2', '1e-3', '1.200', '100', '-12.3', '00012', '0.00', '1.0e1', '120e-1']
for md, dp in (2, None), (None, 1), (3, 1), (2, 2), (1, 2), (4, 0), (0, 0):
    schema = cs.decimal_schema(max_digits=md, decimal_places=dp)
    one(f'max_digits={md}, decimal_places={dp}', schema, numbers, ['1.23', '12.3'])
one('max_digits, infinities', cs.decimal_schema(max_digits=2, allow_inf_nan=True), ['inf', 'nan'])
one('one digit, one place', cs.decimal_schema(max_digits=1, decimal_places=1), ['1.23', '12', '1'])
schemas('wrong schemas', {'type': 'decimal', 'gt': 'x'}, {'type': 'decimal', 'gt': 1}, {'type': 'decimal', 'max_digits': 'x'}, {'type': 'decimal', 'max_digits': -1}, {'type': 'decimal', 'strict': 'x'}, {'type': 'decimal', 'multiple_of': None})

py = [0, 1, True, big, 1.5, 0.1, nan, float('inf'), '1', '1/2', ' 1/2 ', '-3/6', '1 / 2', '1.5', '1e3', '1_0/3', 'x', '', '1/0', '1/x', D('1.5'), D('NaN'), F(1, 2), SubF(1, 2), b'1/2', None, [], [1, 2], 1j]
js = ['1', '1.5', '0.1', '1e3', '"1/2"', '"1/0"', '"x"', 'true', 'null', '[]', 'NaN']
check('fraction', cs.fraction_schema(), py, js, ['1/2', 'x', '1'])
one('fraction, strict in the schema', cs.fraction_schema(strict=True), ['1/2', F(1, 2)], ['1', '"1/2"'], ['1/2'])
for name in 'gt', 'ge', 'lt', 'le':
    one(f'fraction {name}=1/2', cs.fraction_schema(**{name: F(1, 2)}), ['1/3', '1/2', '2/3', 0.5, 1], ['0.5', '"1/3"'])
one('fraction multiple_of=1/3', cs.fraction_schema(multiple_of=F(1, 3)), ['2/3', '1/2', 1, 0])
schemas('wrong fraction schemas', {'type': 'fraction', 'gt': 'x'}, {'type': 'fraction', 'gt': 1}, {'type': 'fraction', 'strict': 'x'})
