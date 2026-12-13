package vm

import "testing"

// TestConstantOperandForms compares with CPython the operations the compiler
// turns into constant-operand forms (bytecode.OpAddConst and the rest): the
// small ints the forms compute themselves, and every other operand, which
// the operation after the form handles: big ints, overflow, floats, bools,
// an int subclass that overrides each operator, unsupported types and their
// error positions, and an uncaught error's traceback.
func TestConstantOperandForms(t *testing.T) {
	checkSameAsCPython(t, `
import traceback

def fib(n):
    if n < 2:
        return n
    return fib(n - 1) + fib(n - 2)

print(fib(20))

def ops(x):
    return (x + 1, x - 1, x < 2, x <= 2, x == 2, x != 2, x > 2, x >= 2)

def branches(x):
    out = []
    if x < 2: out.append('lt')
    if x <= 2: out.append('le')
    if x == 2: out.append('eq')
    if x != 2: out.append('ne')
    if x > 2: out.append('gt')
    if x >= 2: out.append('ge')
    return out

class I(int):
    def __add__(self, o): return ('add', int(self), o)
    def __sub__(self, o): return ('sub', int(self), o)
    def __lt__(self, o): return ('lt', int(self), o)
    def __le__(self, o): return []
    def __eq__(self, o): return 0
    def __ne__(self, o): return 'ne'
    def __gt__(self, o): return None
    def __ge__(self, o): return 1.5
    __hash__ = int.__hash__

for x in (-3, 0, 1, 2, 3, 2**62 - 1, 2**62, -2**62, 2**63 - 1, -2**63, 2**64,
          1.5, 2.0, True, False, I(2), 'a', None, [2]):
    for f in (ops, branches):
        try:
            print(f.__name__, repr(x), f(x))
        except Exception as e:
            tb = traceback.extract_tb(e.__traceback__)[-1]
            print(f.__name__, repr(x), type(e).__name__, e, tb.lineno, tb.colno, tb.end_colno)

def loop(n):
    i = 0
    total = 0
    while i < n:
        total = total + i
        i = i + 1
    return total, i

print(loop(10), loop(0))

def left(x):
    return (1 - x, 2 < x, 5 + x)

print(left(3))

def chain(x):
    return 0 < x < 10, x - 1 - 1

print(chain(5), chain(20))

def unbound():
    y = z + 1
    z = 0

try:
    unbound()
except UnboundLocalError as e:
    print('unbound', e)

print(None - 1)
`)
}

func TestMultiplyConstFormSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import traceback

def muls(x):
    return (x * 2, x * 2.5, x * 100000000000000000000)

for x in [0, 1, -1, 7, 2**30, 2**31, 2**62 - 1, 2**62, -2**62,
          2**63 - 1, -2**63, 2**64, 1.5, -0.0, float('inf'), float('nan'),
          True, False, 'ab', (1, 2), [3], None]:
    try:
        print('muls', repr(x), muls(x))
    except Exception as e:
        tb = traceback.extract_tb(e.__traceback__)[-1]
        print('muls', repr(x), type(e).__name__, e, tb.lineno, tb.colno, tb.end_colno)

class I(int):
    def __mul__(self, other):
        return ('mul', int(self), other)
class F(float):
    def __mul__(self, other):
        return ('floatmul', float(self), other)
print('overrides', muls(I(3)))
print('float subclass', muls(F(3.5)))

class R:
    def __mul__(self, other):
        return ('left', other)
print('object', muls(R()))

def repeated(x):
    a = x * 3
    b = a * 4
    c = b * 5
    return a, b, c
print('repeated', repeated(5), repeated(0.25), repeated('z'))
print('signed zero', repr((0.0 * -1.0)), repr((-0.0 * 1.0)))
`)
}

func TestGetItemConstFormSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import traceback

def reads(container):
    return (container[0], container[-1], container[2])

for container in [[10, 20, 30], (10, 20, 30), 'abcdef', b'abcdef',
                  {0: 'zero', -1: 'minus', 2: 'two'}, None]:
    try:
        print('reads', repr(container), reads(container))
    except Exception as e:
        tb = traceback.extract_tb(e.__traceback__)[-1]
        print('reads', repr(container), type(e).__name__, e, tb.lineno, tb.colno, tb.end_colno)

class L(list):
    pass
print('list subclass', reads(L([1, 2, 3])))
class S(list):
    def __getitem__(self, key):
        print('getitem', key)
        if key == 2:
            raise RuntimeError('two')
        return super().__getitem__(key) * 10
try:
    print('override', reads(S([4, 5, 6])))
except RuntimeError as e:
    print('override error', e)

def out_of_range(xs):
    try:
        return xs[3]
    except IndexError as e:
        return ('IndexError', str(e))
print('range', out_of_range([1, 2, 3]))

def repeated(xs):
    a = xs[0]
    b = xs[1]
    c = xs[-1]
    return a + b + c
print('repeated', repeated([1, 2, 3]))
obj = []
print('identity', (lambda xs: xs[0])([obj]) is obj)
`)
}

func TestFloatAddSubtractConstFormsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def ops(x):
    return (x + 1.5, x - 1.5)

for x in [0.0, 1.5, -2.25, 1e100, -1e100, float('inf'), float('-inf'), float('nan'),
          0, 1, -1, 2**63, True, 'a', None]:
    try:
        print('ops', repr(x), ops(x))
    except TypeError as e:
        print('ops', repr(x), 'TypeError:', e)
class F(float):
    def __add__(self, other):
        return ('add', float(self), other)
    def __sub__(self, other):
        return ('sub', float(self), other)
print('subclass', ops(F(2.5)))
class R:
    def __add__(self, other):
        return ('Radd', other)
    def __sub__(self, other):
        return ('Rsub', other)
print('object', ops(R()))
print('signed zero', repr(0.0 + -0.0), repr(-0.0 + 0.0), repr(0.0 - 0.0), repr(0.0 - -0.0))
def repeated(x):
    a = x + 0.25
    b = a - 0.5
    c = b + 0.75
    return a, b, c
print('repeated', repeated(1.0), repeated(-0.25))
`)
}
