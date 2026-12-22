package vm

import "testing"

// The differential tests of fastpath_test.go cover the fast paths added to
// the eval loop and the object implementations: each one must produce
// exactly CPython's behavior, in the cases it takes and in the subclass,
// override and error cases that must fall back to the general machinery.

func TestSameLengthSliceAssignFastPath(t *testing.T) {
	checkSameAsCPython(t, `
# The same-length replacement of list_ass_slice, with the reversal shape
# of fannkuch, self-assignment, overlapping copies and tuples.
perm = list(range(6))
perm[:3] = perm[2::-1]
print(perm)
perm[2:4] = perm[3:1:-1]
print(perm)
a = list(range(10))
a[2:5] = a[2:5]
print(a)
a[2:5] = tuple(reversed(a[2:5]))
print(a)
a[4:4] = [99]   # insertion, not same-length
print(a)
a[0:0] = []     # empty insertion at the start
print(a)
b = list(range(8))
b[2:6] = reversed(b[2:6])  # an iterator source
print(b)
c = list(range(6))
c[1:5] = (x * 10 for x in range(4))  # a generator source
print(c)
d = list(range(5))
d[:] = d[:]     # the whole list, same length
print(d)
e = list(range(5))
e[1:4] = 'abc'  # a str source iterates its characters
print(e)
`)
}

func TestSameLengthSliceAssignSubclass(t *testing.T) {
	checkSameAsCPython(t, `
class L(list):
    pass
class R:
    # An object whose iteration observes the list mutating under it.
    def __init__(self, n):
        self.n = n
    def __iter__(self):
        return iter(range(self.n))
x = L(range(6))
x[:3] = x[2::-1]
print(x, type(x).__name__)
# A subclass with a changed __setitem__ does not take the exact-type path.
class S(list):
    def __setitem__(self, key, value):
        print('setitem', type(key).__name__)
        super().__setitem__(key, value)
s = S(range(6))
s[:3] = s[2::-1]
print(s)
`)
}

func TestStrReplaceFastPath(t *testing.T) {
	checkSameAsCPython(t, `
# Positional calls take the fast path; keyword and mixed calls must agree.
print('aaaa'.replace('a', 'b'))
print('aaaa'.replace('a', 'b', 2))
print('aaaa'.replace('a', 'b', 0))
print('aaaa'.replace('a', 'b', -1))
print('hello world'.replace('o', '0'))
print('abc'.replace('x', 'y'))
print(''.replace('', 'x'))
print('ab'.replace('', '-'))
print('aaa'.replace('a', '', 2))
print('abcabc'.replace('bc', 'X'))
print('aaa'.replace('a', 'bb'))
# Keywords still work and still agree.
print('aaaa'.replace('a', 'b', count=2))
print('aaaa'.replace('a', 'b', **{'count': 3}))
# Errors keep their messages.
for call in [
    lambda: 'a'.replace(),
    lambda: 'a'.replace('a'),
    lambda: 'a'.replace('a', 'b', 'c', 'd'),
    lambda: 'a'.replace(1, 'b'),
    lambda: 'a'.replace('a', 2),
    lambda: 'a'.replace('a', 'b', 'x'),
    lambda: 'a'.replace('a', 'b', count=2.5),
    lambda: (1).replace('a', 'b'),
]:
    try:
        call()
        print('no error')
    except TypeError as e:
        print('TypeError:', e)
    except ValueError as e:
        print('ValueError:', e)
    except AttributeError as e:
        print('AttributeError:', e)
`)
}

func TestStrFormatFastPath(t *testing.T) {
	checkSameAsCPython(t, `
# The {}-only ASCII format strings of the fast path, then the shapes that
# must fall back to the full parser with identical results.
print('{}-{}'.format('a', 1))
print('{}{}{}'.format(1, 2, 3))
print('{} {} {}'.format('x', -5, 'y'))
print('no fields'.format())
print('no fields'.format(1, 2))  # extra arguments are ignored
print('{}'.format(0))
print('{}'.format(-123456789))
print('pre {} mid {} post'.format(1, 'z'))
print('{}'.format(''))
# Not the fast path: indexing, names, specifications, conversions.
print('{0} {1} {0}'.format('a', 'b'))
print('{1} {0}'.format('a', 'b'))
print('{name}'.format(name=42))
print('{:>8}|'.format('x'))
print('{:08.3f}'.format(3.14159))
print('{!r}'.format('a'))
print('{!s}'.format('a'))
print('{{}}'.format())
print('{:{}}{}'.format('a', '>4', 'c'))
print('%s-%d' % ('s', 4))
# Unicode arguments go through the full parser but must agree.
print('{}-{}'.format('ábç', 1))
print('{}-{}'.format('x', 'ábç'))
# Error cases keep their messages.
for call in [
    lambda: '{} {}'.format(1),
    lambda: '{}'.format(),
    lambda: '{'.format(1),
    lambda: '}'.format(1),
    lambda: '{}{}'.format(1, 2, 3),
    lambda: '{:{}}{}'.format('a', 'b', 'c'),
]:
    try:
        call()
        print('no error')
    except (IndexError, ValueError, KeyError) as e:
        print(type(e).__name__ + ':', e)
`)
}

func TestStrFormatOverrides(t *testing.T) {
	checkSameAsCPython(t, `
# Exact str and inline int arguments only take the fast path; every object
# with a __format__ of its own, a subclassed str or a format method
# overridden goes through the general machinery.
class S(str):
    pass
print('{}'.format(S('sub')))
class F:
    def __init__(self, v):
        self.v = v
    def __format__(self, spec):
        return 'F(' + spec + ',' + str(self.v) + ')'
print('{}'.format(F(7)))
print('{:x}'.format(F(7)))
class G:
    def __str__(self):
        return 'G!'
print('{}'.format(G()))
print('{} and {}'.format(G(), 1))
class B:
    def __format__(self, spec):
        raise ValueError('bad format')
try:
    print('{}'.format(B()))
except ValueError as e:
    print('ValueError:', e)
# bool is an int subclass but its format is 'True'/'False'.
print('{} {}'.format(True, False))
# A large int is no inline value; its decimal string must agree.
print('{}'.format(10**40))
print('{}'.format(-10**40 + 1))
# float and other types go through __format__.
print('{}'.format(1.5))
print('{}'.format(None))
print('{}'.format([1, 2]))
`)
}

func TestIntConstructorFastPath(t *testing.T) {
	checkSameAsCPython(t, `
print(int(3.7), int(-3.7), int(0.0), int(-0.0))
print(int(5), int(-5), int(0))
print(int(True), int(False))
print(int('42'), int('-42'), int('  17  '))
print(int(10**30))
x = 10**20
print(int(x) is x)   # an exact int is itself
print(int(3.0) == 3)
# Objects with __int__, __index__ and __trunc__ keep their protocol.
class I:
    def __int__(self):
        print('__int__ called')
        return 42
print(int(I()))
class X:
    def __index__(self):
        print('__index__ called')
        return 7
print(int(X()))
class T:
    def __trunc__(self):
        print('__trunc__ called')
        return 9
try:
    print(int(T()))
except TypeError as e:
    print('TypeError:', e)
class W:
    def __int__(self):
        return 'not an int'
try:
    int(W())
except TypeError as e:
    print('TypeError:', e)
# int subclasses as arguments.
class MyInt(int):
    pass
print(int(MyInt(5)), type(int(MyInt(5))).__name__)
# Errors keep their messages.
for call in [
    lambda: int(),
    lambda: int(None),
    lambda: int('abc'),
    lambda: int(1, 2),
    lambda: int(x=1),
    lambda: int('ff', 16),
    lambda: int([]),
]:
    try:
        print(call())
    except (TypeError, ValueError) as e:
        print(type(e).__name__ + ':', e)
`)
}

func TestPyCFunctionFastPath(t *testing.T) {
	checkSameAsCPython(t, `
import math
# METH_O and METH_FASTCALL positional calls.
print(math.sin(0.0), math.cos(0.0))
print(round(math.sin(1.0), 10), round(math.cos(1.0), 10))
print(math.pow(2.0, 10.0))
print(math.floor(3.7), math.ceil(3.7))
print(math.sqrt(16.0))
print(len('abc'), len([1, 2]), len((1,)))
print(abs(-5), abs(5.5))
print(math.gcd(12, 18))
print(math.isqrt(17))
# Error shapes fall back to the general call with its exact messages.
for call in [
    lambda: math.sin(),
    lambda: math.sin(1.0, 2.0),
    lambda: math.sin(x=1.0),
    lambda: math.floor(),
    lambda: math.gcd(),
    lambda: len(),
    lambda: len(1, 2),
]:
    try:
        call()
        print('no error')
    except TypeError as e:
        print('TypeError:', e)
# floor/ceil of huge floats, infinities and nan keep their exact errors.
for v in [float('inf'), float('-inf'), float('nan')]:
    try:
        print(math.floor(v))
    except (ValueError, OverflowError) as e:
        print(type(e).__name__ + ':', e)
`)
}

func TestExceptionConstructFastPath(t *testing.T) {
	checkSameAsCPython(t, `
# Exceptions constructed through the direct vectorcall, and the classes
# that must not take it.
e = ValueError(42)
print(e.args, repr(e))
print(ValueError().args)
print(ValueError('a', 'b').args)
try:
    raise ValueError(7)
except ValueError as exc:
    print('caught', exc.args[0])
# A subclass gets the general construction.
class MyErr(ValueError):
    pass
try:
    raise MyErr(9)
except MyErr as exc:
    print('sub caught', exc.args)
except ValueError:
    print('caught as parent')
class InitErr(Exception):
    def __init__(self, x):
        print('init', x)
        super().__init__(x * 2)
try:
    raise InitErr(3)
except InitErr as exc:
    print('init caught', exc.args)
# Exception matching: exact classes, subclass relations, tuples.
try:
    raise KeyError('k')
except (ValueError, KeyError) as exc:
    print('tuple match', type(exc).__name__)
try:
    raise MyErr(1)
except ValueError:
    print('parent matches subclass')
try:
    raise ValueError(2)
except MyErr:
    print('subclass should not match parent')
except ValueError:
    print('parent caught properly')
# except with an invalid class keeps its error.
try:
    try:
        raise ValueError(1)
    except 42:
        pass
except TypeError as e:
    print('TypeError:', e)
`)
}

func TestConstSliceFolding(t *testing.T) {
	checkSameAsCPython(t, `
x = list(range(10))
print(x[1:5:2])
print(x[::-1])
print(x[2:8])
print(x[:3])
print(x[7:])
print(x[::3])
print(x[-5:-1:2])
s = 'abcdefghij'
print(s[1:5:2])
t = tuple(range(8))
print(t[2:6:2])
# The constant slice is one object per constant: identity as CPython has it.
def f():
    return [][1:5:2]
print(type(f()).__name__ if f() is not None else 'never')
# Slice object equality and attributes.
sl = slice(1, 5, 2)
print(sl.start, sl.stop, sl.step)
print(slice(1, 2) == slice(1, 2))
`)
}

func TestFStringIntFastPath(t *testing.T) {
	checkSameAsCPython(t, `
x = 42
print(f"{x}")
print(f"{x} and {x + 1}")
print(f"{-7}")
print(f"{10**30}")
print(f"{'str'}")
print(f"{3.5}")
# __format__ overrides are honored.
class F:
    def __format__(self, spec):
        return 'custom'
print(f"{F()}")
class S(str):
    pass
print(f"{S('sub')}")
print(f"{True}")
print(f"{None}")
# With format specs.
print(f"{x:5d}")
print(f"{x!r}")
`)
}

func TestMoveChainAndLoopFusion(t *testing.T) {
	checkSameAsCPython(t, `
# Chains of assignments and the loop shapes of the fused instructions.
a = b = c = 0
for i in range(5):
    a = i
    b = a
    c = b
print(a, b, c)
x, y, z = 1, 2, 3
x = y = z = x + y + z
print(x, y, z)
i = 0
acc = 0
while i < 10:
    acc += i
    i += 1
print(acc)
total = 0
for n in range(20):
    if n % 3 == 0:
        continue
    if n > 15:
        break
    total += n
print(total)
`)
}

// evalFastArithPrelude formats results exactly: a float with its repr and
// its bits (float.hex keeps the sign of a zero), an exception with its type
// and message.
const evalFastArithPrelude = `
def show(x):
    if type(x) is float:
        return repr(x) + ' ' + x.hex()
    return repr(x)

def attempt(f, a, b):
    try:
        return show(f(a, b))
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)

P = 2**53
M = 2**63 - 1
m = -2**63
`

func TestEvalFastIntDivisionMatchesCPython(t *testing.T) {
	// The operands come from lists, so that no division is folded at compile
	// time, and the operations are written out in the loops, so that
	// evalFast runs them (the lambdas of attempt run them too, in their own
	// frames).
	checkSameAsCPython(t, evalFastArithPrelude+`
ints = [0, 1, -1, 2, -2, 3, -3, 7, -7, 10, -10, 255, -256, 1000003, -1000003,
        P - 1, P, P + 1, -P + 1, -P, -P - 1, M, M - 1, m, m + 1,
        2**64, -2**64, 10**30, -10**30, True, False]
def run(xs):
    for a in xs:
        for b in xs:
            row = [show(a), show(b)]
            try:
                row.append(show(a // b))
            except ZeroDivisionError as e:
                row.append('ZeroDivisionError: ' + str(e))
            try:
                row.append(show(a % b))
            except ZeroDivisionError as e:
                row.append('ZeroDivisionError: ' + str(e))
            try:
                row.append(show(a / b))
            except (ZeroDivisionError, OverflowError) as e:
                row.append(type(e).__name__ + ': ' + str(e))
            c = a
            try:
                c //= b
                row.append(show(c))
            except ZeroDivisionError as e:
                row.append('ZeroDivisionError: ' + str(e))
            c = a
            try:
                c %= b
                row.append(show(c))
            except ZeroDivisionError as e:
                row.append('ZeroDivisionError: ' + str(e))
            c = a
            try:
                c /= b
                row.append(show(c))
            except ZeroDivisionError as e:
                row.append('ZeroDivisionError: ' + str(e))
            row.append(attempt(lambda x, y: divmod(x, y), a, b))
            print(*row)
run(ints)

# Correct rounding of int / int over the whole exact range: a linear
# congruential generator spreads the operands over |x| <= 2**53, and every
# quotient's bits are compared.
seed = 12345
def nxt():
    global seed
    seed = (seed * 6364136223846793005 + 1442695040888963407) % 2**64
    return seed
def operands(n):
    out = []
    for i in range(n):
        r = nxt()
        bits = r % 54
        v = (nxt() % (2**bits + 1))
        if r & (1 << 60):
            v = -v
        out.append(v)
    return out
xs = operands(400)
ys = operands(400)
acc = []
for i in range(len(xs)):
    a = xs[i]
    b = ys[i] or 1
    acc.append((a / b).hex())
    acc.append(str(a // b))
    acc.append(str(a % b))
    acc.append((b / (a or 3)).hex())
print(len(acc))
print(' '.join(acc))
`)
}

func TestEvalFastFloatIntMixMatchesCPython(t *testing.T) {
	checkSameAsCPython(t, evalFastArithPrelude+`
floats = [0.0, -0.0, 1.0, -1.0, 0.5, -2.5, 1/3, 1e16, 2.0**53, -2.0**53,
          1e308, -1e308, 5e-324, float('inf'), float('-inf'), float('nan')]
ints = [0, 1, -1, 3, -7, 10**6, P - 1, P, -P, P + 1, -P - 1, M, m,
        2**64, 10**30, 2**1024, -2**1024, True, False]
def run(fs, xs):
    for f in fs:
        for i in xs:
            row = [show(f), show(i)]
            for a, b in ((f, i), (i, f)):
                try:
                    row.append(show(a + b))
                except OverflowError as e:
                    row.append('OverflowError: ' + str(e))
                try:
                    row.append(show(a - b))
                except OverflowError as e:
                    row.append('OverflowError: ' + str(e))
                try:
                    row.append(show(a * b))
                except OverflowError as e:
                    row.append('OverflowError: ' + str(e))
                try:
                    row.append(show(a / b))
                except (ZeroDivisionError, OverflowError) as e:
                    row.append(type(e).__name__ + ': ' + str(e))
                c = a
                try:
                    c += b
                    row.append(show(c))
                except OverflowError as e:
                    row.append('OverflowError: ' + str(e))
                c = a
                try:
                    c -= b
                    row.append(show(c))
                except OverflowError as e:
                    row.append('OverflowError: ' + str(e))
                c = a
                try:
                    c *= b
                    row.append(show(c))
                except OverflowError as e:
                    row.append('OverflowError: ' + str(e))
                c = a
                try:
                    c /= b
                    row.append(show(c))
                except (ZeroDivisionError, OverflowError) as e:
                    row.append(type(e).__name__ + ': ' + str(e))
                row.append(attempt(lambda x, y: x // y, a, b))
                row.append(attempt(lambda x, y: x % y, a, b))
            print(*row)
run(floats, ints)

# The 2**53 boundary: P + 1 is not a double, and its sums with a float are
# rounded once by the general path, as CPython rounds them.
for i in (P - 1, P, P + 1, P + 2, P + 3, -P - 1, -P - 3):
    for f in (0.5, 1.0, 1.5, 2.0, -0.5, -1.0):
        print(show(i), show(f), show(i + f), show(f - i), show(i * f), show(i / f), show(f / i))

# Subclasses of int and float take the general path: their methods run.
class I(int):
    def __add__(self, other):
        return 'I.__add__'
    def __rtruediv__(self, other):
        return 'I.__rtruediv__'
class F(float):
    def __radd__(self, other):
        return 'F.__radd__'
    def __floordiv__(self, other):
        return 'F.__floordiv__'
def sub(a, b, c):
    print(a + 1.5, 2.5 / a, 1 + c, c // 2, a // 2, a % -3, b / 2)
sub(I(7), 7, F(2.0))
`)
}
