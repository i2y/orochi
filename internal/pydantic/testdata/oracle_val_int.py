from decimal import Decimal
from enum import Enum, IntEnum
from fractions import Fraction

from oraclelib import *


class Sub(int):
    pass


class E(IntEnum):
    one = 1


class P(Enum):
    two = 2


class S(str):
    pass


class Index:
    def __index__(self):
        return 3


big = 10**30
py = [0, -0, 1, -1, True, False, 2**63 - 1, 2**63, -(2**63), -(2**63) - 1, big, 1.0, 1.5, -0.0, 1e15, 1e18, 2.0**63, 1e30, float('nan'), float('inf'), float('-inf')]
py += ['1', ' 1 ', '+1', '-1', '1.0', '1.00', '1.5', '1.', '.0', '1_000', '1__0', '_1', '1_', '0x10', '1e3', '', ' ', 'a', '٣', '00012', '-0', '- 1', '+-1', str(2**63), '9' * 30, '-' + '9' * 30, '9' * 30 + '.000', '1\n', '\t1', '1\x00']
py += [b'1', b' 12 ', b'x', b'\xff', bytearray(b'5'), Decimal('1'), Decimal('1.5'), Decimal('1.00'), Decimal('1e3'), Decimal('NaN'), Decimal('Infinity'), Fraction(4, 2), Fraction(1, 2)]
py += [Sub(7), Sub(big), E.one, P.two, S('8'), None, [], [1], {}, (1,), 1j, Index(), int, object]
js = ['0', '-0', '1', '-1', '1.0', '1.5', '1e3', '1E+2', '1e30', 'true', 'false', 'null', '"1"', '" 1"', '"1.0"', '"x"', '[]', '{}', str(2**63), str(-(2**63) - 1), str(big), f'"{big}"', '01', '+1', '1.', 'NaN', 'Infinity', '', ' 5 ', '5 5', '"1', b'12', bytearray(b'13')]
st = ['1', ' 1', '1.0', '1.5', 'true', '', 'x', str(big), 1, None, b'1', {}, {'a': '1'}]

check('int', cs.int_schema(), py, js, st)
one('int, strict in the schema', cs.int_schema(strict=True), [1, True, 1.0, '1', Sub(3)], ['1', '1.0', '"1"'], ['1', '1.0'])
one('int, strict in the config', cs.int_schema(), [1, '1'], ['1', '"1"'], ['1'], config={'strict': True})
one('int, schema wins over config', cs.int_schema(strict=False), [1, '1'], config={'strict': True})
one('int, argument wins over schema', cs.int_schema(strict=True), [1, '1'], strict=False)

for name, x in (('gt', 5), ('ge', 5), ('lt', 5), ('le', 5), ('multiple_of', 5)):
    check(f'{name}=5', cs.int_schema(**{name: x}), [4, 5, 6, 10, '5', '4', 5.0, 0, -5, big, -big, 'x', True], ['4', '5', '6', str(big)], ['5', '6'])
for name in 'gt', 'ge', 'lt', 'le', 'multiple_of':
    one(f'{name}=10**30', cs.int_schema(**{name: big}), [0, 5, big - 1, big, big + 1, 2 * big, -big])
one('all constraints', cs.int_schema(gt=0, ge=2, lt=20, le=16, multiple_of=2), [0, 1, 2, 3, 16, 18, 20, 21])
one('gt before the others', cs.int_schema(gt=10, multiple_of=7), [1, 11, 14])
one('multiple_of negative', cs.int_schema(multiple_of=-3), [3, -3, 4, -4, 0])
one('zero bounds', cs.int_schema(gt=0), [0, -0, 1, True, False])
schemas(
    'wrong schemas',
    {'type': 'int', 'gt': 'x'},
    {'type': 'int', 'gt': 1.5},
    {'type': 'int', 'gt': None},
    {'type': 'int', 'multiple_of': 0},
    {'type': 'int', 'strict': 'x'},
    {'type': 'int', 'strict': 1},
    {'type': 'int', 'unknown': 1},
)

title('str() and repr() of the error')
v = SchemaValidator(cs.int_schema(ge=3))
for x in 'x', 2, 1.5, None, 'y' * 100, big * big:
    try:
        v.validate_python(x)
    except ValidationError as e:
        print(e)
        print(repr(e))
title('huge numbers')
for n in 4299, 4300, 4301, 5000:
    v = SchemaValidator(cs.int_schema())
    r = outcome(v.validate_python, '1' * n)
    print(f'  py {n} digits -> {len(r)} {r[:60]} ... {r[-40:]}')
    r = outcome(v.validate_json, '1' * n)
    print(f'  json {n} digits -> {len(r)} {r[:60]} ... {r[-40:]}')
