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
