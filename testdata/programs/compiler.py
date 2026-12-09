"""Programs for the compiler's translations of codegen.c.

    The module docstring is cleaned as _PyCompile_CleanDoc cleans it.
"""
print(repr(__doc__))

# codegen_lambda and codegen_default_arguments: defaults, keyword-only
# defaults keyed by mangled names, and generator lambdas.
def make_adders():
    return [lambda n, i=i: n + i for i in range(3)]
print([f(10) for f in make_adders()])

class Private:
    def f(self, *, __x=1):
        return __x
    g = lambda self, *, __y=2: __y
print(Private.f.__kwdefaults__, Private().f(), Private.g.__kwdefaults__, Private().g())

f = lambda a, b=2, *c, d, e=5, **k: (a, b, c, d, e, k)
print(f.__defaults__, f.__kwdefaults__, f(1, d=4))
g = (lambda: (yield 1))()
print(next(g))
try:
    g.send(5)
except StopIteration as e:
    print("generator lambda returned", e.value)

# Closures over the cells of inlined comprehensions (MAKE_CELL), names
# free in the function and cells of the comprehension at once
# (_PyCompile_LookupArg), and DELETE_DEREF.
def cells():
    fs = [lambda: x for x in range(3)]
    return [g() for g in fs]
print(cells())

def outer():
    x = 10
    def inner():
        r = [lambda: x for x in range(2)]
        return [g() for g in r], x
    return inner()
print(outer())

def deleted():
    x = 1
    def g():
        return x
    del x
    try:
        g()
    except NameError as e:
        print("NameError:", e)
deleted()

marks = [1, 2]
print([v for v in marks])
for v in (5,):
    print((lambda: v)())

# Tuple constants that differ only in their floats stay distinct.
print({(0.0,): 1, (2.5,): 2, (0j,): 3, (2.5j,): 4})

# Interactive input prints the values of its top-level expression
# statements only (codegen_stmt_expr, IS_INTERACTIVE_TOP_LEVEL), and a
# string there is not a docstring.
exec(compile('1', '<s>', 'single'))
exec(compile('"hi"', '<s>', 'single'))
exec(compile('def h():\n  1+1\n  "x"\n  return 5\n', '<s>', 'single'))
print(h())
exec(compile('[x for x in (1, 2)]', '<s>', 'single'))
exec(compile('class C:\n  3\n', '<s>', 'single'))

# except*: the exception state while handlers run and after them
# (codegen_try_star_except, codegen_try_star_finally).
import sys
try:
    raise ExceptionGroup("g", [ValueError(1), TypeError(2)])
except* ValueError as v:
    print("v", repr(v), repr(sys.exception()))
except* TypeError as t:
    print("t", t, repr(sys.exception()))
print(repr(sys.exception()))
try:
    try:
        raise ExceptionGroup("g", [TypeError(2)])
    except* TypeError:
        raise KeyError("in handler")
    finally:
        print("finally", repr(sys.exception()))
except BaseException as e:
    # One exception raised in a handler, nothing left to reraise:
    # _PyExc_PrepReraiseStar raises it as it is.
    print("outer", repr(e), repr(e.__context__))
print(repr(sys.exception()))
try:
    try:
        raise ExceptionGroup("g", [OSError(3)])
    except* ValueError:
        print("not reached")
except BaseException as e:
    print("unmatched", repr(e), repr(sys.exception()))
print(repr(sys.exception()))

# The location of a SyntaxError: in the arguments for the parser's and
# the compiler's errors, on the attributes only for the symtable's
# (PyErr_RangedSyntaxLocationObject), with the text read from the file.
for src in ['1 +\n', 'try:\n  pass\nexcept* E: pass\nexcept F: pass\n',
            'def f[T=int, U](): pass\n', 'nonlocal x\n',
            'def f():\n  x = 1\n  global x\n', 'return 5\n',
            'from __future__ import braces\n']:
    for filename in ('f.py', '<string>'):
        try:
            compile(src, filename, 'exec')
        except SyntaxError as e:
            print(repr(e.msg), e.args[1:], e.lineno, e.offset, repr(e.text),
                  e.end_lineno, e.end_offset, e.print_file_and_line)
            print(str(e))
