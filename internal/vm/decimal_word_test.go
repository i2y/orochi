package vm

import "testing"

// TestDecimalWordSameAsCPython adds, subtracts, multiplies, rounds and prints
// decimals whose coefficients and results are around the 19 digits of a word,
// the precision, the limits of the exponent, zeros of each sign and special
// values, in contexts of each rounding, with traps and with clamp.
func TestDecimalWordSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import random
from decimal import *

R = random.Random(20261225)
ROUND = [ROUND_CEILING, ROUND_DOWN, ROUND_FLOOR, ROUND_HALF_DOWN, ROUND_HALF_EVEN, ROUND_HALF_UP, ROUND_UP, ROUND_05UP]
SPECIAL = ['0', '-0', '0E-30', '-0E+30', '0E+19', 'NaN', '-sNaN12', 'Infinity', '-Infinity', '9999999999999999999', '10000000000000000000', '-9999999999999999999',
    '1E-7', '1E-6', '0.000001', '0.0000001', '123E-8', '-5E-6', '12345678.9', '1E+1', '1844674407370955161.5', '18446744073709551616']

def coefficient():
    k = R.randrange(4)
    if k == 0: return R.randrange(1000)
    if k == 1: return max(0, 10 ** R.randrange(21) + R.randrange(-2, 3))
    if k == 2: return R.randrange(10 ** R.randrange(1, 22)) // 5 * 5
    return R.randrange(10 ** R.randrange(1, 22))

def number(near):
    k = R.randrange(12)
    if k == 0: return Decimal(R.choice(SPECIAL))
    if k == 1: return R.choice([0, 1, -1, 2**63 - 1, -2**63, 2**63, -2**64, True, R.randrange(-10**6, 10**6)])
    return Decimal((R.randrange(2), tuple(map(int, str(coefficient()))), near + R.randrange(-12, 12)))

def attempt(c, f, *args):
    c.clear_flags()
    try: r = f(*args)
    except (ArithmeticError, TypeError) as e: r = type(e).__name__ + str(e)
    return repr(r), str(r), [s.__name__[:4] for s, on in c.flags.items() if on]

OPS = [lambda a, b: a + b, lambda a, b: a - b, lambda a, b: a * b, lambda a, b: a.quantize(b), lambda a, b: a.quantize(b, ROUND_UP), lambda a, b: -a]
for n in range(6000):
    c = Context(prec=R.choice([1, 2, 5, 17, 18, 19, 20, 28]), rounding=R.choice(ROUND), clamp=R.randrange(8) == 0, capitals=R.randrange(2),
        Emin=R.choice([0, -5, -30, -999999]), Emax=R.choice([0, 5, 30, 999999]))
    if R.random() < .2: c.traps[R.choice([Inexact, Rounded, Subnormal, Clamped, Underflow])] = True
    setcontext(c)
    near = R.choice([0, 0, 0, -5, -30, 20])
    a, b = number(near), number(near)
    if type(a) is not Decimal: a, b = Decimal(a) if type(b) is not Decimal else a, b
    out = [attempt(c, f, a, b) if type(a) is Decimal or f is not OPS[3] and f is not OPS[4] else None for f in OPS]
    out += [attempt(c, f, a, b) for f in (c.quantize, c.add, c.subtract, c.multiply)]
    print(n, a, b, out)

class D(Decimal): pass
setcontext(Context())
for a, b in ((D('1.25'), Decimal('0.1')), (Decimal('1.25'), D('0.1')), (D(1), 2), (2, D(1))):
    for r in (a + b, a - b, a * b, Decimal(a).quantize(b), getcontext().quantize(a, b)): print(type(r).__name__, r)
for f in (lambda: Decimal(1) + 1.5, lambda: 'x' * Decimal(1), lambda: Decimal(1).quantize(1.5), lambda: getcontext().quantize('1', 1), lambda: getcontext().quantize(1, None), lambda: getcontext().quantize(1)):
    try: print(f())
    except TypeError as e: print(e)
`)
}

// TestDecimalWordGridSameAsCPython goes through every rounding, with precisions
// from 1 to 20, limits of the exponent close to those of the numbers, both values of
// clamp and the traps of inexact and rounded results. Each context gets operands
// around those limits, one of them an int or of a subclass at times. A line
// has the results of a context: their parts, the flags and the errors.
func TestDecimalWordGridSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import random
from decimal import *

R = random.Random(1225)
class D(Decimal):
    def __add__(self, other): return 'D.__add__'
    def __rsub__(self, other): return 'D.__rsub__'
class E(Decimal): pass

first = Context()
NAMES = [(s, s.__name__[0:3]) for s in first.flags]
def attempt(c, f, a, b):
    c.clear_flags()
    try: r = f(a, b)
    except ArithmeticError as e: r = type(e).__name__ + str(e)
    if isinstance(r, Decimal):
        t = r.as_tuple()
        r = '%s %d %s %s %s' % (type(r).__name__, t.sign, ''.join(map(str, t.digits)), t.exponent, r)
    flags = c.flags
    return r + ''.join([n for s, n in NAMES if flags[s]])

INTS = [0, 1, -1, 7, -10**18, 10**18, 2**63 - 1, -2**63, -2**63 + 1, 2**62]
def operand(prec, emin, emax, k):
    if k == 0: return R.choice(INTS)
    n = R.choice((1, prec - 1, prec, prec + 1, 19, R.randrange(1, 21))) or 1
    c = R.choice((0, 10**n - 1, 10**(n - 1), 5 * 10**(n - 1), R.randrange(10**n), R.randrange(10**n)))
    e = R.choice((0, -2, emin - n + 1, emin - prec + 1, emin - prec, emin - prec - 2, emax - n + 1, emax - prec + 1, emax, emax + 1, R.randrange(-8, 8)))
    x = Decimal('%s%dE%d' % (R.choice('+-'), c, e))
    return D(x) if k == 1 else E(x) if k == 2 else x

OPS = [lambda a, b: a + b, lambda a, b: a - b, lambda a, b: a * b, lambda a, b: a.quantize(b) if isinstance(a, Decimal) else b.quantize(a), lambda a, b: getcontext().quantize(a, b)]
for rounding in (ROUND_CEILING, ROUND_DOWN, ROUND_FLOOR, ROUND_HALF_DOWN, ROUND_HALF_EVEN, ROUND_HALF_UP, ROUND_UP, ROUND_05UP):
    for prec in range(1, 21):
        for emin, emax in ((0, 0), (-1, 1), (-6, 6), (-19, 20), (-999999, 999999)):
            for clamp in (0, 1):
                for traps in ([], [Inexact], [Rounded], [InvalidOperation]):
                    c = Context(prec, rounding, emin, emax, 1, clamp, [], traps)
                    setcontext(c)
                    out = []
                    for _ in range(6):
                        a = operand(prec, emin, emax, R.randrange(12))
                        b = operand(prec, emin, emax, R.randrange(12))
                        if type(a) is type(b) is int: b = Decimal(b)
                        out.append('%r %r' % (a, b))
                        out += [attempt(c, f, a, b) for f in OPS]
                    print(rounding, prec, emin, emax, clamp, len(traps), '|'.join(out))
`)
}
