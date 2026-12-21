package vm

import "testing"

// Tests of the parts of Python/codegen.c, Python/compile.c and
// Python/pythonrun.c of CPython 3.14.6 that the compiler follows: the
// warnings of the code generator, the inlined calls of all, any and tuple
// with a generator expression, the limit of nested blocks, and the context
// of the errors of the parser and the compiler.

// TestCodegenWarnings checks the SyntaxWarnings of the code generator that
// CPython 3.14 reports at compile time: an assert of a non-empty tuple, a
// call or a subscript of a constant, and an index that is not an int or a
// slice, with their lines, and the module filter of compile().
func TestCodegenWarnings(t *testing.T) {
	checkSameAsCPython(t, `import warnings
for src in ["assert (1,2)", "assert (1,2), 'm'", "x = 1\nassert (x, 2)", "assert ()", "assert (1,)", "x is 1", "x is ()", "1 is x", "[] is x", "x is []", "x is not 'a'", "x == 1 is 1", "f'{x}' is 1", "'a' in 'b' is 'c'", "return 1", "def f():\n  try:\n    pass\n  finally:\n    return 1", "while 1:\n  try:\n    pass\n  finally:\n    break", "for i in x:\n  try:\n    pass\n  finally:\n    continue", "x = 1() ", "1[0]", "'a'[0]", "x = 1 (2)", "None()", "(1, 2)()", "[1][2]", "{}[1]", "(1)(2)", "1.5()", "...()", "f'a'()", "1 .a", "'' ''()", "x = [1][1,2]", "'a' 'b'[x]", "del x[1] if 1 else 2", "print(1)"]:
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        try:
            compile(src, '<s>', 'exec')
        except SyntaxError as e:
            print(repr(src), 'SyntaxError', e.msg)
        print(repr(src), [(x.category.__name__, str(x.message), x.lineno) for x in w])
`)
	checkSameAsCPython(t, `
import warnings
src = "x = 1()\nassert (1, 2)\n"
warnings.filterwarnings("error", module="pkg.mod")
for m in ("pkg.mod", "other"):
    try:
        compile(src, "<s>", "exec", module=m)
        print(m, "compiled")
    except SyntaxError as e:
        print(m, "SyntaxError", e.msg, e.lineno)
`)
}

// TestInlinedAllAnyTupleOfGenexp checks the inlined calls of all,
// any and tuple with one generator expression: laziness,
// shadowed builtins, subclasses, tracebacks, trace events, the code
// constants and the comprehensions that unpack.
func TestInlinedAllAnyTupleOfGenexp(t *testing.T) {
	checkSameAsCPython(t, `import dis
def f(y, z):
    a = all(x for x in y)
    b = any(x > 1 for x in y)
    c = tuple(x for x in y)
    d = list(x for x in y)
    e = set(x for x in y)
    g = list((x, w) for x in y for w in z)
    h = all(x for x in y if x)
    return a, b, c, d, e, g, h
print([(type(c).__name__, getattr(c,'co_name',None)) for c in f.__code__.co_consts])
y = [1, 0, 2]
print(f(y, 'ab'))
print(f([], []))
print(f([1,2], [3]))
class Sub(list): pass
import builtins
def run(y):
    return (all(x for x in y), any(x for x in y), tuple(x for x in y), list(x for x in y), set(x for x in y))
print(run([1,2,0]))
orig = (builtins.all, builtins.any, builtins.tuple, builtins.list, builtins.set)
builtins.all = lambda g: ('all', type(g).__name__)
builtins.tuple = lambda g: ('tuple', type(g).__name__)
print(run([1,2,0]))
builtins.all, builtins.any, builtins.tuple, builtins.list, builtins.set = orig
def sh(y):
    set = frozenset
    list = Sub
    return set(x for x in y), list(x for x in y)
print(sh([1,1,2]))
def nested(y):
    return all(any(c for c in w) for w in y)
print(nested([[0,1],[1]]), nested([[0],[1]]), nested([]))
def exc(y):
    return list(1 // x for x in y)
try: exc([1, 0])
except ZeroDivisionError as e:
    import traceback; traceback.print_exc()
def lazy_all():
    seen = []
    r = all((seen.append(x), x)[1] for x in [1, 0, 2])
    return r, seen
print(lazy_all())
def lazy_any():
    seen = []
    r = any((seen.append(x), x)[1] for x in [0, 1, 2])
    return r, seen
print(lazy_any())
def withclosure(n):
    return list(x + n for x in range(3))
print(withclosure(10))
def inclass():
    class C:
        y = list(i for i in range(3))
        z = tuple(i * 2 for i in range(3))
    return C.y, C.z
print(inclass())
async def am(y):
    return list(x for x in y), all(x for x in y)
import asyncio
print(asyncio.run(am([1,2])))
def gen_in_genexp(y):
    return tuple((yield_ for yield_ in range(2)) for _ in y)
print([list(g) for g in gen_in_genexp([1,2])])
print(sum(x for x in range(4)), max(x for x in [1,3,2]), sorted(x for x in [3,1]), min((x for x in [3,1]), default=0))
print(list(x for x in range(3)) == [0,1,2], set(x%2 for x in range(5)))
def lam(y): return (lambda: list(x for x in y))()
print(lam([1,2]))
def deep(y):
    return [list(a for a in b) for b in y]
print(deep([[1],[2,3]]))
def ass(y):
    x = 0
    r = list(x for x in y)
    return x, r
print(ass([5]))
def walrus(y):
    r = any((last := v) > 1 for v in y)
    return r, last
print(walrus([1, 2, 3]))
`)
	checkSameAsCPython(t, `import sys, dis
# list/set of genexp inline
def f1(y):
    return list(x for x in y)
def f2(y):
    return set(x*2 for x in y)
def f3(y):
    return tuple(x for x in y)
print(f1(range(3)), f2(range(3)), f3(range(3)))
def g():
    yield 1
    raise ValueError("boom")
for fn in (f1, f2, f3):
    try: fn(g())
    except ValueError as e: print("err", e, [l for l in __import__('traceback').format_tb(e.__traceback__)][-1].strip().split("\n")[0])
# shadowed list
def f4(y):
    return list(x for x in y)
list_orig = list
def mylist(g): return ("mine", g.__class__.__name__)
import builtins
builtins.list = mylist
print(f4(range(3)))
builtins.list = list_orig
class L(list): pass
def f5(y):
    list = L
    return list(x for x in y)
print(type(f5(range(2))))
# settrace events
events=[]
def tr(frame, ev, arg):
    events.append((frame.f_code.co_name, ev))
    return tr
sys.settrace(tr)
f1(range(2))
sys.settrace(None)
print(events)
events=[]
sys.settrace(tr)
f2(range(2)); f3(range(2))
sys.settrace(None)
print(events)
# unhashable in set
`)
}

// TestCodegenNestedBlockLimit checks the number of blocks that can be
// nested (CO_MAXBLOCKS) against CPython 3.14: loops, with, try and except,
// async blocks, and the stop-iteration block of generators and coroutines.
//
// CPython 3.14.6 crashes (label_exception_targets) when with blocks are
// nested past the limit with an async comprehension in the body, and when
// comprehensions are nested: TestCodegenNestedBlockLimitWithoutOracle covers those.
func TestCodegenNestedBlockLimit(t *testing.T) {
	checkSameAsCPython(t, `def build(kind, n, pre, async_):
    ind = 1
    out = ['%sdef f(y):' % ('async ' if async_ else '')]
    stack = []
    def add(s): out.append(' ' * ind + s)
    for i in range(n):
        if kind == 'while': add('while y:'); ind += 1
        elif kind == 'for': add('for i%d in y:' % i); ind += 1
        elif kind == 'with': add('with y:'); ind += 1
        elif kind == 'try': add('try:'); ind += 1; stack.append(('except E: pass', ind-1))
        elif kind == 'tryfin': add('try:'); ind += 1; stack.append(('finally: pass', ind-1))
        elif kind == 'handler': add('try:'); add(' pass'); add('except E:'); ind += 1
        elif kind == 'handleras': add('try:'); add(' pass'); add('except E as e:'); ind += 1
        elif kind == 'exceptstar': add('try:'); add(' pass'); add('except* E:'); ind += 1
        elif kind == 'finally': add('try:'); add(' pass'); add('finally:'); ind += 1
        elif kind == 'asyncfor': add('async for i%d in y:' % i); ind += 1
        elif kind == 'asyncwith': add('async with y:'); ind += 1
    add(pre)
    for s, i2 in reversed(stack):
        ind = i2
        add(s)
    return '\n'.join(out) + '\n'
def limit(kind, pre, async_=False):
    for n in range(1, 26):
        try:
            compile(build(kind, n, pre, async_), 's', 'exec')
        except SyntaxError as e:
            if 'nested blocks' in e.msg: return (n, e.lineno)
            return 'other: %s' % e.msg
    return None
for kind in ['while', 'for', 'with', 'try', 'handler', 'handleras', 'exceptstar']:
    for pre in ['pass', 'z = [v for v in y]', 'return', 'yield', 'with y: pass']:
        print(kind, repr(pre), limit(kind, pre))
for kind in ['asyncfor', 'asyncwith', 'for', 'while', 'with']:
    for pre in ['pass', 'z = [v async for v in y]', 'await y']:
        # CPython 3.14.6 crashes (label_exception_targets) when with blocks past
        # the limit hold an async comprehension.
        if kind in ('asyncwith', 'with') and 'async for' in pre: continue
        print('async', kind, repr(pre), limit(kind, pre, True))
for n in range(1, 40):
    src = 'def f(y):\n' + ''.join(' ' * (i + 1) + 'for i%d in y:\n' % i for i in range(n)) + ' ' * (n + 1) + 'yield 1\n'
    try: compile(src, 's', 'exec')
    except SyntaxError as e: print('genfor limit', n, e.lineno); break
for n in range(1, 40):
    src = 'class C:\n' + ''.join(' ' * (i + 1) + 'for i%d in y:\n' % i for i in range(n)) + ' ' * (n + 1) + 'pass\n'
    try: compile(src, 's', 'exec')
    except SyntaxError as e: print('classfor limit', n, e.lineno); break
for n in range(1, 40):
    src = ''.join(' ' * (i) + 'for i%d in y:\n' % i for i in range(n)) + ' ' * (n) + 'pass\n'
    try: compile(src, 's', 'exec')
    except SyntaxError as e: print('modulefor limit', n, e.lineno); break
`)
}

// TestCodegenNestedBlockLimitFinally checks the limit with try and finally,
// whose body is compiled once for each way out (the normal one, the
// exception, return, break and continue). The nesting is kept to a few
// levels of try, as the compile time grows with every one. The finally body
// holds the loops that reach the limit, so the blocks that a copy of it
// holds on top of the enclosing ones decide where the error is.
func TestCodegenNestedBlockLimitFinally(t *testing.T) {
	checkSameAsCPython(t, `def build(k, depth, m, kind, has_except):
    out = ['def f(x, y):']
    ind = 1
    for i in range(k):
        out.append(' ' * ind + 'for a%d in x:' % i); ind += 1
    for d in range(depth):
        out.append(' ' * ind + 'try:'); ind += 1
    body = {'ret': 'return y', 'brk': 'break', 'cont': 'continue', 'exc': 'pass'}[kind]
    out.append(' ' * ind + body)
    for d in range(depth):
        ind -= 1
        if has_except:
            out.append(' ' * ind + 'except E:'); out.append(' ' * (ind + 1) + 'pass')
        out.append(' ' * ind + 'finally:')
        if d == depth - 1:
            for j in range(m):
                out.append(' ' * (ind + 1 + j) + 'for b%d in y:' % j)
            out.append(' ' * (ind + 1 + m) + 'pass')
        else:
            out.append(' ' * (ind + 1) + 'pass')
    return '\n'.join(out) + '\n'
for kind in ['ret', 'brk', 'cont', 'exc']:
    for depth in [1, 2, 3]:
        for has_except in [False, True]:
            for k in range(1, 22):
                row = []
                for m in range(0, 23):
                    if kind in ('brk', 'cont') and k == 0: continue
                    try:
                        compile(build(k, depth, m, kind, has_except), 's', 'exec')
                        row.append('.')
                    except SyntaxError as e:
                        row.append('E%d' % e.lineno if 'nested blocks' in e.msg else 'other: ' + e.msg)
                print(kind, depth, has_except, k, ' '.join(row))
`)
}

// TestCodegenNestedBlockLimitWithoutOracle checks the limit of nested blocks
// where CPython 3.14.6 itself crashes, so that the checks follow the rule of
// _PyCompile_PushFBlock instead: at most CO_MAXBLOCKS (21) blocks are open at
// once in a code unit, a coroutine holds one of them for its StopIteration
// handler, an async comprehension pushes one while it runs, and the 22nd
// block is a SyntaxError "too many statically nested blocks" at the line of
// the block that overflows.
func TestCodegenNestedBlockLimitWithoutOracle(t *testing.T) {
	out, errOut, status := runOrochi(`MSG = 'too many statically nested blocks'
def result(src):
    try:
        compile(src, 's', 'exec')
    except SyntaxError as e:
        return (e.msg, e.lineno)
    return None
checks = 0
bad = []
def check(label, make, base, line_of):
    # make(n) is a source with n nested blocks, of which base are open
    # already; blocks past the 21st fail, on line_of(n).
    global checks
    checks += 1
    for n in range(1, 26):
        got = result(make(n))
        want = None if n + base <= 21 else (MSG, line_of(n))
        if got != want:
            bad.append((label, n, got, want))
            return
def never(label, make):
    global checks
    checks += 1
    for n in range(1, 26):
        got = result(make(n))
        if got is not None:
            bad.append((label, n, got, None))
            return
def withs(n, body, async_):
    kw = 'async ' if async_ else ''
    out = ['%sdef f(y):' % kw]
    for i in range(n):
        out.append(' ' * (i + 1) + '%swith y:' % kw)
    out.append(' ' * (n + 1) + body)
    return '\n'.join(out) + '\n'
for body in ['pass', 'x = 1', 'return', 'return 1', 'y.append(2)', 'x = [v for v in y]', 'for z in y: pass']:
    # The overflowing block is the 22nd, on line 23: the def is on line 1.
    # A for in the body is one more block than the others.
    extra = 1 if body.startswith('for') else 0
    check('with ' + body, lambda n, b=body: withs(n, b, False), extra, lambda n: 23)
    # A coroutine keeps one block for its StopIteration handler.
    check('async with ' + body, lambda n, b=body: withs(n, b, True), 1 + extra, lambda n: 22)
def comp(n, template):
    s = 'v'
    for i in range(n):
        s = template % s
    return 'async def f(y):\n    return %s\n' % s
# Async comprehensions nested in the element, in the iterable of a later generator, in a condition.
check('async comprehension', lambda n: comp(n, '[%s async for v in y]'), 1, lambda n: 2)
# (The second generator pushes its block after its iterable: the innermost level holds two.)
check('async comprehension, later iterable', lambda n: comp(n, '[v async for a in y async for v in %s]'), 2, lambda n: 2)
check('async comprehension, condition', lambda n: comp(n, '[v async for v in y if %s]'), 1, lambda n: 2)
# The first iterable is evaluated before the block of its comprehension is open.
never('async comprehension, first iterable', lambda n: comp(n, '[v async for v in %s]'))
never('sync comprehension', lambda n: comp(n, '[%s for v in y]'))
never('sync comprehension, later iterable', lambda n: comp(n, '[v for a in y for v in %s]'))
# A generator expression has a code unit of its own: the count starts again.
never('generator expression', lambda n: comp(n, '(%s for v in y)'))
never('async generator expression', lambda n: comp(n, '(%s async for v in y)'))
def withcomp(n):
    k = n // 2
    out = ['async def f(y):']
    for i in range(k):
        out.append(' ' * (i + 1) + 'with y:')
    s = 'v'
    for i in range(n - k):
        s = '[%s async for v in y]' % s
    out.append(' ' * (k + 1) + 'return ' + s)
    return '\n'.join(out) + '\n'
# with blocks and async comprehensions count together: the 21st fails, on the line of the first overflowing comprehension.
check('async with and async comprehension', withcomp, 1, lambda n: n // 2 + 2)
print('checks', checks, 'bad', bad)
`)
	if status != 0 || errOut != "" {
		t.Fatalf("status %d, stderr %q", status, errOut)
	}
	if want := "checks 23 bad []\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

// TestParserErrorContext checks that the SyntaxError of the parser, the
// symbol table and the compiler gets the exception being handled as its
// __context__, as PyErr_SetObject does.
func TestParserErrorContext(t *testing.T) {
	checkSameAsCPython(t, `import ast
def ctx(f):
    try:
        1/0
    except ZeroDivisionError:
        try:
            f()
        except BaseException as e:
            print(type(e).__name__, repr(e.__context__))
ctx(lambda: ast.literal_eval(r"'\U'"))
ctx(lambda: compile("x = (", "s", "exec"))
ctx(lambda: compile("'\\U'", "s", "exec"))
ctx(lambda: ast.parse("'\\U'"))
ctx(lambda: compile("def f(a, a): pass", "s", "exec"))
ctx(lambda: compile("break", "s", "exec"))
ctx(lambda: compile(ast.Module(body=[ast.Expr(value=ast.Name(id='None', ctx=ast.Load()))], type_ignores=[]), "s", "exec"))
ctx(lambda: eval("1 +"))
ctx(lambda: exec("x ="))
ctx(lambda: __import__('symtable').symtable("def f(a,a): pass", "s", "exec"))
ctx(lambda: ast.unparse(ast.Constant(value=object())) )
ctx(lambda: ast.parse("x = 1\n\x00"))
ctx(lambda: compile(b"\xff", "s", "exec"))
ctx(lambda: compile("é = 1\n# coding: bogus", "s", "exec"))
ctx(lambda: compile(b"# coding: bogus\n", "s", "exec"))
`)
}

// TestAssertRaiseLocation checks the position of the AssertionError that
// an assert raises: CPython 3.14 puts the RAISE_VARARGS at the test, so
// the traceback underlines the test and not the whole statement.
func TestAssertRaiseLocation(t *testing.T) {
	checkSameAsCPython(t, `
import traceback
for src in ["assert None", "assert 1 > 2, 'm'", "assert (\n 1 > 2), 'x'", "assert (1 and\n 0)",
            "def f(a):\n  assert a == 1, a + 1\nf(0)", "class C:\n  assert not 1\n"]:
    try:
        exec(compile(src, "<s>", "exec"))
    except AssertionError as e:
        print(repr(src), [(f.lineno, f.end_lineno, f.colno, f.end_colno) for f in traceback.extract_tb(e.__traceback__)][1:])
        traceback.print_exception(e, file=__import__("sys").stdout)
`)
}

// TestCodegenWarningsInFinally checks that the SyntaxWarnings of a finally
// body are issued once for the copy that runs normally and not for the
// copy that handles an exception.
func TestCodegenWarningsInFinally(t *testing.T) {
	checkSameAsCPython(t, `import warnings, textwrap
srcs = ["""
try:
    pass
finally:
    1 is 1  # line 5
    try:
        pass
    finally: # nested
        1 is 1  # line 9
""", """
try:
    pass
except* ValueError:
    pass
finally:
    1 is 1
""", """
def f():
    for i in x:
        try:
            return 1
        finally:
            1 is 1
            break
""", """
try:
    pass
except ValueError:
    1 is 1
else:
    1 is 2
finally:
    1 is 3
    assert (1, 2)
    x = 1()
""", """
with a:
    try:
        pass
    finally:
        return 1 is 4
""", """
async def f():
    async with a:
        try:
            pass
        finally:
            1 is 5
            x = [1][1, 2]
"""]
for s in srcs:
    with warnings.catch_warnings(record=True) as caught:
        warnings.simplefilter("always")
        try: compile(s, '<stdin>', 'exec')
        except SyntaxError as e: print('SE', e.msg)
    print(sorted((wm.lineno, str(wm.message)) for wm in caught))
`)
}

// TestInlinedCallAsyncGlobalsAndConsts checks the calls of all, any and
// tuple that are not made inline (a generator expression of a coroutine, a
// global or a local that is not the builtin), the short-circuit of the
// inlined ones, and that the copies of a finally body that is compiled for
// each exit share one code constant.
func TestInlinedCallAsyncGlobalsAndConsts(t *testing.T) {
	checkSameAsCPython(t, `import asyncio, builtins, dis
async def agen(n):
    for i in range(n):
        yield i
async def co(n):
    a = all(x async for x in agen(n)) if False else None
    b = [x async for x in agen(n)]
    c = tuple(x for x in range(n))
    return b, c, any(await asyncio.sleep(0, x) for x in range(3)) if False else None
print(asyncio.run(co(3)))
async def co2():
    return tuple([x async for x in agen(2)]), list(x for x in range(2))
print(asyncio.run(co2()))
def local(y):
    all = lambda g: 'local all'
    return all(x for x in y)
print(local([1]))
def glob(y):
    return any(x for x in y), tuple(x for x in y)
any = lambda g: 'global any'
print(glob([0]))
del any
print(glob([0]))
builtins.tuple = lambda g: 'patched'
print(glob([0]))
def shortcircuit():
    seen = []
    def p(v):
        seen.append(v)
        return v
    r = (all(p(x) for x in [1, 0, 1]), any(p(x) for x in [0, 1, 0]), seen)
    return r
print(shortcircuit())
def consts(y):
    def g(z):
        try:
            return all(i for i in z)
        finally:
            tuple(i for i in z)
    return g
print([type(c).__name__ for c in consts([1]).__code__.co_consts])
def fin():
    for i in range(2):
        try:
            if i: break
            continue
        finally:
            q = [j for j in range(i)]
    return q
print(sum(1 for c in fin.__code__.co_consts if hasattr(c, 'co_code')), fin())
def walrus(y):
    return all((w := v) for v in y), w
print(walrus([1, 2]))
def clos(n):
    return [tuple(x + n for x in range(2)), all(x < n for x in range(2))]
print(clos(5))
def evalerr():
    return all(1 // x for x in [1, 0])
try:
    evalerr()
except ZeroDivisionError as e:
    import traceback; traceback.print_exc()
`)
}
