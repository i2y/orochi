"""Decimals and fractions: digits, bounds, contexts, and what Python code can do in them."""

import decimal
import fractions
from decimal import Decimal as D
from fractions import Fraction as F

from oraclelib import *

decs = ['0', '-0', '0.0', '0e5', '0e-5', '0.000', '1', '10', '100', '1e1', '1e2', '1.0', '1.00', '1.10', '10.10', '0.1', '0.10', '0.010', '-1.5', '123.456', '1e-3', '12e-1', '1200e-2', '1200e-3', '1200e-6', '999999999999999999999999999999.99', '1e999999', '1e-999999', '9.9e-10']
for places in None, 0, 1, 2, 5:
    for digits in None, 0, 1, 2, 5, 40:
        if places is None is digits:
            continue
        schema = {'type': 'decimal'}
        if places is not None:
            schema['decimal_places'] = places
        if digits is not None:
            schema['max_digits'] = digits
        title(f'places={places} digits={digits}')
        v = SchemaValidator(schema)
        for d in decs:
            print(d, '->', outcome(v.validate_python, D(d)))


class SubD(D):
    pass


class Quiet(D):
    def is_finite(self):
        return 1


class Tuples(D):
    parts = None

    def as_tuple(self):
        return self.parts


class NoStr(D):
    def __str__(self):
        raise RuntimeError('from __str__')


py = [SubD('1.50'), (0, (1, 5), -1), (1, (1, 2, 3), 0), (0, (1, 5), 'F'), (0, (), 0), (0, (1, 5)), (0, (1, 'x'), 0), (0, (12,), 0), (2, (1,), 0), [0, [1, 5], -1], (0, [1, 5], -1), [0, 1], '1' * 60, '  12\n', '１２', '1e', 'Infinity', '-inf', 1.1, 5e-324, 1e22, -0.0, 2**200, 'a\ud800', bytearray(b'1'), b'1', 1j, F(1, 2), object, Quiet(1)]
js = ['[0, [1, 5], -1]', '[0, [1, 5], "x"]', '[0, [1, 5]]', '[1, 2, 3]', '[0, [1, 5], -1, 2]', '{}', '1e22', '1e16', '1.5e-7', '-0.0', '1.0', '0.1e1', '1e-400', '123456789012345678901234567890', '"\\u0661"']
check('kinds', cs.decimal_schema(), py, js, ['1e5', '１', '-0', 'Infinity'])
check('kinds, infinities allowed', cs.decimal_schema(allow_inf_nan=True), py, js, ['Infinity'])
v = SchemaValidator(cs.decimal_schema())
d, s = D('1.5'), SubD('1.5')
print(v.validate_python(d) is d, type(v.validate_python(s)))

title('contexts')
with decimal.localcontext(decimal.Context(prec=3)):
    for m, x in ('0.1', '12345'), ('0.1', '1.23456'), ('3', '9999'), ('1e-20', '1'), ('7', '1e30'):
        say(f'{x} of {m}', SchemaValidator({'type': 'decimal', 'multiple_of': D(m)}).validate_python, D(x))
    say('long', v.validate_python, '1.23456789')
with decimal.localcontext(decimal.Context(prec=5, traps=[decimal.Inexact])):
    say('inexact', SchemaValidator({'type': 'decimal', 'multiple_of': D(3)}).validate_python, D(10))
    say('long', v.validate_python, '1.23456789')
with decimal.localcontext(decimal.Context(traps=[])):
    say('no traps', v.validate_python, 'x')
    say('no traps, NaN allowed', SchemaValidator(cs.decimal_schema(allow_inf_nan=True)).validate_python, 'x')
with decimal.localcontext(decimal.Context(traps=[decimal.FloatOperation, decimal.InvalidOperation])):
    say('float', v.validate_python, 1.5)
for m in D('0.1'), 3, '0.5', 1.5, D('1e-30'):
    one(f'multiple of {m!r}', {'type': 'decimal', 'multiple_of': m}, ['0', '-3', '1.5', '1e30', '1e-29', '4.5'])
one('several bounds', cs.decimal_schema(gt=D(1), ge=D(2), lt=D(5), le=D(4), multiple_of=D('0.5')), ['1', '1.5', '2', '4', '4.5', '5', '2.2'])

title('Python code')
w = SchemaValidator(cs.decimal_schema(max_digits=2, decimal_places=1))
for parts in None, 1, (), (0, (1,), 0, 1), (0, [1], 0), (0, (1, 2, 3), 'x'), (0, ('x',), 0), (0, (1, 2, 3), 0), (0, (1, 0), 2**63), (0, (1, 0), -(2**70)), (0, (1, 0), 2**70), (0, (0, 0), 2**70):
    Tuples.parts = parts
    decimal_type = decimal.Decimal
    print(show(parts), SchemaValidator(cs.decimal_schema(max_digits=2, decimal_places=1), {}).isinstance_python(Tuples(1)))
say('bound without str', lambda: SchemaValidator({'type': 'decimal', 'gt': D(3)}).validate_python(NoStr(2)))
bounds = [{'gt': x} for x in ('1', 1, 1.5, True, None, 'x', [], (0, (1,), 0), D('nan'))]
schemas('bounds', *({'type': 'decimal', **b} for b in bounds), classes=[SchemaValidator])
schemas('multiple_of', *({'type': 'decimal', 'multiple_of': x} for x in ('nan', 'inf', 0, -1, '0.0', 'sNaN', None, 'x')), classes=[SchemaValidator])
schemas('digits', *({'type': 'decimal', k: x} for k in ('max_digits', 'decimal_places') for x in (-1, None, 1.0, 2**63, 2**64, True)), {'type': 'decimal', 'allow_inf_nan': True, 'max_digits': 1}, {'type': 'decimal', 'allow_inf_nan': 1}, classes=[SchemaValidator])
print(repr(SchemaValidator({'type': 'decimal', 'max_digits': 5, 'decimal_places': 2, 'strict': True})))


class SubF(F):
    pass


class Ratio:
    __repr__ = lambda self: 'Ratio()'

    def as_integer_ratio(self):
        return 3, 6


py = [SubF(1, 2), '1/2', '-1/2', '1/-2', ' 3/6 ', '1/0', '0/5', '1.5e3', '1e4300', '1e4301', '1e-4300', '1e-4301', '1E 5', '1e+5', '1e99999999999999999999', '2e', 'e', 'e5', '1/2e9999', '1_000.5', '１/２', 'a\ud800', 'ae9999\ud800', 1.1, float('inf'), float('nan'), D('1.5'), D('inf'), D('nan'), True, 2**100, 1j, None, b'1', [1, 2], (1, 2), Ratio(), '1' * 5000]
check('fraction', {'type': 'fraction'}, py, ['1', '1.5', '1e22', '"1/3"', '"1/0"', '"x"', '"1e4301"', 'true', 'null', '[1, 2]', '123456789012345678901234567890', '-0.0', '1e400', 'NaN'], ['1/2', '1.5', 'x', '1e5000', '1/0'])
spaces = [c for c in map(chr, range(0x3001)) if c.isspace()]
one('fraction, an exponent that is too large and white space', {'type': 'fraction'}, [f'1e32000000{c}' for c in spaces] + [f'{c}1e-32000000{c}{c}' for c in spaces] + [f'1e2{c}' for c in spaces] + ['1e 32000000', '1e\x1c32000000', '1e+\x1c5'], ['"1e32000000\\u001c"'], ['1e32000000\x1f'])
f = SubF(1, 2)
print(SchemaValidator({'type': 'fraction'}).validate_python(f) is f)
one('fraction, bounds', {'type': 'fraction', 'gt': '1/3', 'le': 2, 'multiple_of': 0.25}, ['1/3', '1/2', '0.3', 2, '9/4', 1.75])
schemas('fraction, wrong', *({'type': 'fraction', k: x} for k in ('ge', 'multiple_of') for x in ('x', None, 0, '-1/2', '1/2', D(1), 1.5, 'nan')), classes=[SchemaValidator])
print(repr(SchemaValidator({'type': 'fraction', 'strict': True})))
