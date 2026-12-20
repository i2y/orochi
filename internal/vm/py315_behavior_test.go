package vm

// Tests of orochi's run-time behavior of the CPython 3.15 language surface:
// PEP 798 unpacking comprehensions, unary-plus pattern folding, the
// exception-handler table fixes and lazy imports.
// Every program runs with orochi and with CPython 3.15 and their standard
// output, standard error and exit status must be the same; the tests skip
// when OROCHI_CPYTHON315 has no 3.15 interpreter. The programs' syntax is
// a syntax error in 3.14, so there is no 3.14 oracle for them.

import "testing"

func TestPy315Pep798Unpacking(t *testing.T) {
	checkSameAsCPython315(t, `
def s(label, it):
    print('eval', label)
    return it

# list unpacking: order of evaluation is the order of the clauses
r = [*s('a', [1, 2]), *s('b', (3, 4)), s('c', 5)]
print(r)

# comprehension unpacking
r = [*x for x in s('it', [[1, 2], [3]])]
print(r)
r = {*x for x in [[1, 2], [2, 3]]}
print(sorted(r))
r = {**x for x in [{'a': 1}, {'b': 2}]}
print(sorted(r.items()))

# multiple starred in one display
print([*'ab', *[1], *(2, 3)])

# starred conditional parts interleave in evaluation order
order = []
def t(label, v):
    order.append(label)
    return v
r = [*t('x', [1]), t('y', 2), *t('z', [3])]
print(r, order)
`)
}

func TestPy315Pep798Errors(t *testing.T) {
	checkSameAsCPython315(t, `
# unpacking a non-iterable element of the comprehension fails when the
# comprehension executes, with the same type and message
try:
    r = [*x for x in [[1], 2]]
except TypeError as e:
    print(type(e).__name__ + ':', e)

# dict unpacking of a non-mapping
try:
    r = {**x for x in [[1]]}
except TypeError as e:
    print(type(e).__name__ + ':', e)

# keys later in the iteration order win, as in displays
print({**x for x in [{'a': 1}, {'a': 2}]})
`)
}

func TestPy315UnaryPlusPatterns(t *testing.T) {
	checkSameAsCPython315(t, `
# gh-135090: unary plus of a numeric literal folds in patterns
def probe(v):
    match v:
        case +0:
            return 'plus zero'
        case +1:
            return 'plus one'
        case -1:
            return 'minus one'
        case _:
            return 'other'
for v in (0, 1, -1, 2):
    print(v, probe(v))

# folded constants in expressions are still constants
x = +5
print(x, type(x).__name__)
print(+0.5, +True, type(+True).__name__)
`)
}

func TestPy315ExceptHandlerCoverage(t *testing.T) {
	checkSameAsCPython315(t, `
# gh-137288: the exception handler must not cover the instructions that
# evaluate the condition of the loop the exception escapes through
def f():
    for i in range(3):
        try:
            x = 1 / 0
        except ZeroDivisionError:
            print('caught', i)
        else:
            print('else', i)
f()

# gh-130279: backward jumps of loops inside a try land in the try again
def g():
    n = 0
    while n < 2:
        try:
            n += 1
            if n == 1:
                continue
            print('body', n)
        except Exception as e:
            print('except', type(e).__name__)
    print('done', n)
g()

# raise inside except re-raises through the right handlers
def h():
    try:
        try:
            raise ValueError('inner')
        except ValueError:
            raise KeyError('outer')
    except KeyError as e:
        print('final', type(e).__name__, e)
h()
`)
}

func TestPy315LazyImportBinds(t *testing.T) {
	checkSameAsCPython315(t, `
# orochi compiles lazy imports but still executes them eagerly; for
# already-imported or side-effect-free modules the binding results are the
# same as the reference's
import sys
lazy import os
lazy import json as j
print(os.__name__, j.__name__)
lazy from os import getcwd
print(getcwd.__name__)
print('os in sys.modules', 'os' in sys.modules)
`)
}
