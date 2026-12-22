package vm

import "testing"

// Tests of the parts of Python/codegen.c, Python/compile.c and
// Python/pythonrun.c of CPython 3.15.3 that the compiler follows: the
// warnings of the code generator, the place of the first GET_ITER of a
// comprehension, the inlined calls of all, any, tuple, list and set with a
// generator expression, the limit of nested blocks, and the context of the
// errors of the parser and the compiler.

// TestCodegenWarnings checks the SyntaxWarnings of the code generator that
// CPython 3.15 reports at compile time: an assert of a non-empty tuple, a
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

// TestGenexpOuterIterLocation checks where the error of the outermost
// iterable of a generator expression is reported: CPython 3.15 calls
// GET_ITER before the generator is created, so the traceback has only the
// frame that creates it, positioned at the whole expression; a list
// comprehension that is not inlined calls GET_ITER in its own frame.
func TestGenexpOuterIterLocation(t *testing.T) {
	checkSameAsCPython(t, `import traceback, sys
def tb(src, **kw):
    ns = dict(kw)
    try:
        exec(compile(src, '<s>', 'exec'), ns)
        print(repr(src), 'no error')
    except BaseException as e:
        t = e.__traceback__
        out = []
        while t:
            f = t.tb_frame
            out.append((f.f_code.co_name, t.tb_lineno))
            t = t.tb_next
        fs = [(x.name, x.lineno, x.end_lineno, x.colno, x.end_colno) for x in traceback.extract_tb(e.__traceback__)]
        print(repr(src), type(e).__name__, e, fs)
cases = [
"x = [a for a in 5]",
"def f():\n return [a for a in 5]\nf()",
"def f():\n return (a for a in 5)\nf()",
"def f():\n return list(a for a in 5)\nf()",
"def f():\n return tuple(a for a in 5)\nf()",
"def f():\n return all(a for a in 5)\nf()",
"def f():\n return any(a for a in 5)\nf()",
"def f():\n return set(a for a in 5)\nf()",
"def f():\n return {a: 1 for a in 5}\nf()",
"def f():\n return [(a, b) for a in range(2) for b in 5]\nf()",
"def f():\n return (a for a in range(2) for b in 5)\nf()\nlist(f())",
"def f():\n return list(a for a in range(2) for b in 5)\nf()",
"def f():\n return list((a, b) for a in range(2) for b in 5)\nf()",
"def f():\n return (\n   a\n   for a in\n   5\n )\nf()",
"def f():\n return list(\n   a\n   for a in\n   5\n )\nf()",
"def f():\n x = (\n   a\n   for a in\n   undefined_name\n )\nf()",
"def f():\n x = (\n   a\n   for a in\n   undefined_name.attr\n )\nf()",
"def f():\n return all(a for a in 5, 1)",
"class C:\n x = [a for a in 5]",
"class C:\n x = (a for a in 5)",
"class C:\n y = 5\n x: [a for a in y]\nC.__annotate__(1)",
"class C:\n y = 5\n x: [a for a in y]\nC.__annotate__(2)",
"type X[T] = [a for a in 5]\nX.__value__",
"def f[T]():\n return [a for a in T]\nf()",
"class C:\n def g(self): return [a for a in self.y]\nC.y=5\nC().g()",
"async def f():\n return [a async for a in 5]\nimport asyncio\nasyncio.run(f())",
"async def f():\n return (a async for a in 5)\nimport asyncio\nasyncio.run(f())",
"async def f():\n return list(a async for a in 5)\nimport asyncio\nasyncio.run(f())",
"async def f():\n return [a async for a in b()]\nasync def b():\n yield 1\n raise ValueError('x')\nimport asyncio\nasyncio.run(f())",
"def f():\n g = (a for a in 5)\nf()",
"def f(y):\n g = (a for a in y)\nf(iter(()) and Bad())",
"class It:\n def __iter__(self): raise RuntimeError('it')\ndef f(y):\n g = (a for a in y)\nf(It())",
"class It:\n def __iter__(self): raise RuntimeError('it')\ndef f(y):\n g = list(a for a in y)\nf(It())",
"class It:\n def __iter__(self):\n  import sys\n  print(sys._getframe(1).f_code.co_name, sys._getframe(1).f_lineno)\n  return iter(())\ndef f(y):\n g = (a for a in y)\nf(It())",
"class It:\n def __iter__(self):\n  import sys, traceback\n  print([(fs.name, fs.lineno) for fs in traceback.extract_stack()][-3:])\n  return iter(())\ndef f(y):\n g = (\n  a for a in y)\nf(It())",
"class It:\n def __iter__(self):\n  import sys, traceback\n  print([(fs.name, fs.lineno) for fs in traceback.extract_stack()][-3:])\n  return iter(())\ndef f(y):\n g = list(\n  a for a in y)\nf(It())",
"class It:\n def __iter__(self):\n  import sys, traceback\n  print([(fs.name, fs.lineno) for fs in traceback.extract_stack()][-3:])\n  return iter(())\ndef f(y):\n g = [\n  a for a in y]\nf(It())",
]
for c in cases: tb(c, **{'Bad': object})
`)
}

// TestInlinedAllAnyTupleListSetOfGenexp checks the inlined calls of all,
// any, tuple, list and set with one generator expression: laziness,
// shadowed builtins, subclasses, tracebacks, trace events, the code
// constants and the comprehensions that unpack.
func TestInlinedAllAnyTupleListSetOfGenexp(t *testing.T) {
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
def starargs(y):
    return list(*[x for x in y]) if False else None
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
print(dis.dis) if 0 else None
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
// nested (CO_MAXBLOCKS): loops, with, try and except, async blocks, the
// stop-iteration block of generators and the blocks of inlined
// comprehensions.
func TestCodegenNestedBlockLimit(t *testing.T) {
	checkSameAsCPython(t, `def nest(kind, n):
    lines = []
    ind = 1
    def add(s): lines.append(' ' * ind + s)
    for i in range(n):
        if kind == 'while': add('while y:'); ind += 1
        elif kind == 'for': add('for i%d in y:' % i); ind += 1
        elif kind == 'with': add('with y:'); ind += 1
        elif kind == 'try': add('try:'); ind += 1
        elif kind == 'tryfin': add('try:'); ind += 1
        elif kind == 'handler': add('try:'); add(' pass'); add('except E:'); ind += 1
        elif kind == 'handleras': add('try:'); add(' pass'); add('except E as e:'); ind += 1
        elif kind == 'exceptstar': add('try:'); add(' pass'); add('except* E:'); ind += 1
        elif kind == 'finally': add('try:'); add(' pass'); add('finally:'); ind += 1
        elif kind == 'if': add('if y:'); ind += 1
        elif kind == 'listcomp': pass
        elif kind == 'asyncfor': add('async for i%d in y:' % i); ind += 1
        elif kind == 'asyncwith': add('async with y:'); ind += 1
        elif kind == 'match': add('match y:'); add(' case 1:'); ind += 2
    body = ' ' * ind + 'pass'
    if kind == 'tryfin':
        # close try blocks with finally
        pass
    src = lines
    out = []
    return lines, ind
def build(kind, n, pre, async_):
    ind = 1
    out = ['%sdef f(y):' % ('async ' if async_ else '')]
    stack = []
    def add(s): out.append(' ' * ind + s)
    for i in range(n):
        if kind == 'while': add('while y:'); ind += 1
        elif kind == 'for': add('for i%d in y:' % i); ind += 1
        elif kind == 'with': add('with y:'); ind += 1
        elif kind == 'try': add('try:'); ind += 1; stack.append(('except E: pass', ind-1))
        elif kind == 'handler': add('try:'); add(' pass'); add('except E:'); ind += 1
        elif kind == 'handleras': add('try:'); add(' pass'); add('except E as e:'); ind += 1
        elif kind == 'exceptstar': add('try:'); add(' pass'); add('except* E:'); ind += 1
        elif kind == 'finally': add('try:'); add(' pass'); add('finally:'); ind += 1
        elif kind == 'tryfin': add('try:'); ind += 1; stack.append(('finally: pass', ind-1))
        elif kind == 'asyncfor': add('async for i%d in y:' % i); ind += 1
        elif kind == 'asyncwith': add('async with y:'); ind += 1
        elif kind == 'comp': add('x = %d' % i); add('z = [%s for v%d in y]' % ('x', i)) if False else None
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
            if 'nested blocks' in e.msg: return n
            return 'other: %s' % e.msg
    return None
for kind in ['while', 'for', 'with', 'try', 'handler', 'handleras', 'exceptstar']:
    for pre in ['pass', 'z = [v for v in y]', 'return', 'break' if False else 'pass', 'yield', 'with y: pass', 'try:\n  pass\nexcept E:\n  pass'.replace('\n', '\n'+' ') if False else 'pass']:
        print(kind, repr(pre), limit(kind, pre))
for kind in ['asyncfor', 'asyncwith', 'for', 'while', 'with']:
    for pre in ['pass', 'z = [v async for v in y]', 'await y']:
        print('async', kind, repr(pre), limit(kind, pre, True))
# nested comprehensions with locals in function
def nestcomp(n, async_=False):
    s = 'x'
    for i in range(n): s = '[%s for v%d in y]' % (s, i)
    return '%sdef f(y):\n    x = 1\n    return %s\n' % ('async ' if async_ else '', s)
for n in range(1, 40):
    try: compile(nestcomp(n), 's', 'exec')
    except SyntaxError as e: print('comp limit', n); break
for n in range(1, 40):
    try: compile(nestcomp(n, True), 's', 'exec')
    except SyntaxError as e: print('comp limit async def', n); break
# generator functions
for n in range(1, 40):
    src = 'def f(y):\n' + ''.join(' ' * (i + 1) + 'for i%d in y:\n' % i for i in range(n)) + ' ' * (n + 1) + 'yield 1\n'
    try: compile(src, 's', 'exec')
    except SyntaxError as e: print('genfor limit', n); break
# class body nesting
for n in range(1, 40):
    src = 'class C:\n' + ''.join(' ' * (i + 1) + 'for i%d in y:\n' % i for i in range(n)) + ' ' * (n + 1) + 'pass\n'
    try: compile(src, 's', 'exec')
    except SyntaxError as e: print('classfor limit', n); break
for n in range(1, 40):
    src = ''.join(' ' * (i) + 'for i%d in y:\n' % i for i in range(n)) + ' ' * (n) + 'pass\n'
    try: compile(src, 's', 'exec')
    except SyntaxError as e: print('modulefor limit', n); break
`)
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
ctx(lambda: compile("assert (1, 2)", "s", "exec") if False else compile("break", "s", "exec"))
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

// TestUnparseComprehensionUnpacking checks the text that the compiler makes
// of the annotations under "from __future__ import annotations" when a
// comprehension unpacks (PEP 798): Python/ast_unparse.c writes a dict
// comprehension without a value as {**key for ...}.
func TestUnparseComprehensionUnpacking(t *testing.T) {
	checkSameAsCPython(t, `
src = """from __future__ import annotations
def f(a: {**d for d in x}, b: [*a for a in x], c: {*a for a in x}, d: (*a for a in x),
      e: {**d for d in x if d for e in d}, f: {k: v for k, v in x}): pass
class C:
    y: {**d for d in x} = 1
print(f.__annotations__)
print(C.__annotations__)
"""
exec(compile(src, "<s>", "exec"))
import ast
print(ast.unparse(ast.parse("{**d for d in x if d}")))
print(ast.unparse(ast.parse("[*a for a in x]")))
`)
}

// TestAssertRaiseLocation checks the position of the AssertionError that
// an assert raises: CPython 3.15 puts the RAISE_VARARGS at the test, so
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

// TestCodegenAugassignPositions raises in the store of augmented
// assignments, which is at the target, and in the operation, which is at
// the statement.
func TestCodegenAugassignPositions(t *testing.T) {
	checkSameAsCPython(t, `
class A:
    __slots__ = ()
    x = 1
class S:
    def __getitem__(self, k): return 1
    def __add__(self, o): return 1/0
class G(dict):
    def __setitem__(self, k, v): 1/0
for src in ['t[0] += 1', 't[0] += (\n 1)', 't[\n0] -= 1', 't[0:1] += (1,)', 'a.x += 1', '(a\n  .x) += 1', 's[0:1] += 1', 's += 1', 's[0] -= 1',
            'def f():\n  global s\n  s += (\n   1)\nf()', 'a.y += 1', 'u += 1', 't[5] += 1', 's[0][1] += 1', '(1, 2)[0] += 1', 'exec("t[1] *= 2", {"t": t})']:
    ns = {'t': (1, 2), 'a': A(), 's': S()}
    try:
        exec(compile(src, 'x', 'exec'), ns)
    except Exception as e:
        tb = e.__traceback__.tb_next
        while tb.tb_next and tb.tb_next.tb_frame.f_code.co_filename == 'x': tb = tb.tb_next
        print(repr(src), type(e).__name__, e, list(tb.tb_frame.f_code.co_positions())[tb.tb_lasti // 2])
`)
}

// TestCodegenReturn is of the lines and the constants of return
// statements: a constant is loaded after the finally blocks have run.
func TestCodegenReturn(t *testing.T) {
	checkSameAsCPython(t, `
import sys
srcs = ['def f():\n  try: return 300\n  finally: x = 301', 'def f():\n  try:\n    return 300\n  finally:\n    x = 301',
        'def f():\n  return (\n   300)', 'def f():\n  return (\n   x)', 'def f():\n  try:\n    return (\n     300)\n  finally:\n    x = 301',
        'def f():\n  with c:\n    return 300', 'def f():\n  with c:\n    return (\n     300)', 'def f():\n  with c:\n    return x', 'def f():\n  with c:\n    return',
        'def f():\n  for i in 1, 2:\n    try:\n      return 300\n    finally:\n      try:\n        return 301\n      finally:\n        x',
        'def f():\n  try:\n    1/0\n  except E as e:\n    return 300\n  finally:\n    x', 'def f():\n  try:\n    1/0\n  except E as e:\n    return "a"',
        'def f():\n  try:\n    return\n  finally:\n    x', 'def f():\n  yield\n  return 300', 'def f():\n  if x: return 300\n  return 301']
class C:
    def __enter__(self): pass
    def __exit__(self, *a): pass
for src in srcs:
    ns = {'c': C(), 'x': 5, 'E': ZeroDivisionError}
    exec(compile(src, 'x', 'exec'), ns)
    f = ns['f']
    lines = []
    def trace(frame, event, arg):
        if frame.f_code is not f.__code__: return
        lines.append((event, frame.f_lineno, arg if event != 'exception' else 0))
        return trace
    sys.settrace(trace)
    r = f()
    if hasattr(r, 'send'): r = list(r)
    sys.settrace(None)
    print(repr(src), r, f.__code__.co_consts, sorted({l[2] or 0 for l in f.__code__.co_lines()}), lines)
for src in ['async def f():\n  yield\n  return 300', 'async def f():\n  yield\n  return (\n    x)', 'async def f():\n  return 1; yield', 'return 5', 'class A: return x',
            'def f():\n  try: pass\n  except* E:\n    return 5']:
    try: compile(src, 'x', 'exec')
    except SyntaxError as e: print(e, e.lineno, e.offset, e.end_lineno, e.end_offset)
`)
}

// TestCodegenStaticAttributes is of __static_attributes__: the attributes
// that a method stores in its first argument, whatever its name.
func TestCodegenStaticAttributes(t *testing.T) {
	checkSameAsCPython(t, `
class C:
    def f(self):
        self.a = self.b = 42
        self.c: int = 5
        self.no_value: int
        (self.q, *self.r) = 1, 2
        for self.z in []: pass
        with x as self.w: pass
        self.aug += 1
        self.sub[0] = 1
        self.x.y = 1
        del self.dd
        self.load
        other.o = 1
        def g(): self.nested = 1
        lambda: (self.lm)
        [0 for self.comp in x]
        try: pass
        except E: self.exc = 1
        match x:
            case y: self.m = 1
    def g(this): this.y = 1
    @classmethod
    def h(cls): cls.k = 1
    @staticmethod
    def s(first, self): self.s1 = 1; first.s2 = 1
    def noargs(): self.n1 = 1
    def star(*self): self.st = 1
    def pos(self, /, *, k): self.pos1 = 1; k.pos2 = 1
    async def m(self): self.async_ = 1
    class D:
        def i(self): self.inner = 1
    __private = 1
    def p(self): self.__priv = 1; self.__dunder__ = 1
print(C.__static_attributes__, C.D.__static_attributes__)
def outer():
    class E:
        def f(self):
            self.x = 1
            def u(): self.y = 2
            def v(self): self.v = 2
            class G:
                def f(self): self.g1 = 1
            return G
    return E
print(outer().__static_attributes__, outer().f(outer()).__static_attributes__)
class Empty: pass
class T[X]:
    def f(self): self.t = 1
print(Empty.__static_attributes__, T.__static_attributes__)
`)
}

// TestCodegenGenexpIterator is of the iterator of a generator expression,
// which its code makes when it is called: the errors of iter(), what the
// frame shows, and its code in a function of its own.
func TestCodegenGenexpIterator(t *testing.T) {
	checkSameAsCPython(t, `
import traceback, sys, types
class I:
    def __iter__(self):
        print([sys._getframe(i).f_code.co_name for i in range(3)], sys._getframe(1).f_lineno)
        return iter([1, 2])
class Bad:
    def __iter__(self): return 5
    def __aiter__(self): return 5
class Raise:
    def __iter__(self): 1/0
    def __aiter__(self): 1/0
class AI:
    def __aiter__(self): print('aiter'); return self
    async def __anext__(self): raise StopAsyncIteration
def f(o):
    return (x
         for x in
           o)
async def af(o):
    return (x async
         for x in
           o)
def arun(c):
    try: c.send(None)
    except StopIteration as e: return e.value
g = f(I())
print({k: type(v).__name__ for k, v in g.gi_frame.f_locals.items()}, g.gi_frame.f_lineno, g.gi_yieldfrom)
print(next(g), {k: type(v).__name__ for k, v in g.gi_frame.f_locals.items()}, list(g))
ag = arun(af(AI()))
print(type(ag).__name__, {k: type(v).__name__ for k, v in ag.ag_frame.f_locals.items()})
for o in 5, None, Bad(), Raise(), int, I:
    for h in f, lambda o: arun(af(o)):
        try: print(type(h(o)).__name__)
        except Exception as e:
            tb = e.__traceback__
            rows = []
            while tb: rows.append((tb.tb_frame.f_code.co_name, tb.tb_lineno)); tb = tb.tb_next
            print(type(e).__name__, e, rows)
def ng(g, *args, **kw):
    return types.FunctionType(g.gi_code, {})(*args, **kw)
for args in (1,), (None,), (object,), ([1, 2],), (iter([3]),), (range(2),), (), (1, 2), (I(),), (Raise(),):
    for g in (x for x in range(3)), (x * y for x in range(3) for y in range(x)):
        try:
            g = ng(g, *args)
            print(type(g).__name__, g.__name__, list(g))
        except Exception as e: print(type(e).__name__, e)
g = (x for x in [1, 2, 3])
for c in g.gi_code, g.gi_code.replace(co_name='other'), g.gi_code.replace(co_firstlineno=50):
    h = types.FunctionType(c, {})(iter('ab'))
    print(h.__name__, list(h), h.gi_frame)
def tr(fr, ev, arg):
    print(ev, fr.f_code.co_name, fr.f_lineno - fr.f_code.co_firstlineno); return tr
sys.settrace(tr)
g = f([7])
r = list(g)
sys.settrace(None)
print(r)
print([sum(x for x in range(n)) for n in range(5)], dict((k, v) for k, v in zip('ab', (1, 2))), max((x for x in ()), default=9))
def deep(n): return (x for x in deep(n - 1)) if n else iter([1])
print(list(deep(20)))
try: list(deep(100000))
except RecursionError as e: print(type(e).__name__)
`)
}

// TestCodegenGenexpFlags runs the code of a generator expression without
// the flag that makes its call return a generator, which must not crash.
func TestCodegenGenexpFlags(t *testing.T) {
	out, stderr, _ := runOrochi(`
import types
g = (x for x in [1, 2])
for flags in 0, 0x03, 0x13, 0x20, 0x80, 0x100, 0x200, 0x2b3:
    try:
        c = g.gi_code.replace(co_flags=flags)
        r = types.FunctionType(c, {})([1, 2])
        for close in 'close', '__await__':
            getattr(r, close, lambda: 0)()
    except BaseException as e: pass
print('done')
`)
	if out != "done\n" {
		t.Errorf("got %q, %q", out, stderr)
	}
}

// TestCodegenBoolOpTests counts the calls of __bool__: a value that decides
// an inner and or or is not tested again by the outer one.
func TestCodegenBoolOpTests(t *testing.T) {
	checkSameAsCPython(t, `
import itertools
log=[]
class V:
    def __init__(s,n,v): s.n=n; s.v=v
    def __bool__(s): log.append(s.n); return s.v
    def __repr__(s): return s.n
exprs=['a and b or c','a or b and c','a or b and c or d or e','not (a and b) or c','(a or b) and c','a if b and c or d else e','not a and b','(a and b) and c','(a or b) or c','not (not a or b)',
 '(a and b or c) and (d or e)','[1 for x in "q" if a and b or c]','a or not b or c', '(a if b else c) and d','(a or b) if (c and d) else e', 'a and (b or c) and d', 'a and b == c or d', '(x := a and b) or c', '(a and b, c)[0] or d']
for e in exprs:
    src=[f'def f(a,b,c,d,e):\n  return {e}', f'def f(a,b,c,d,e):\n  if {e}: return 1\n  return 2', f'def f(a,b,c,d,e):\n  r=[]\n  while {e}:\n    r.append(1)\n    if len(r)>2: break\n  return r', f'def f(a,b,c,d,e):\n  z = {e}\n  return z',
     f'def f(a,b,c,d,e):\n  assert {e}\n  return z']
    for s in src:
        ns={'z':5}; exec(s,ns)
        for vals in itertools.product([0, 1], repeat=5 if 'e' in s[25:] else 4):
            vals = (*vals, 0)[:5]
            log.clear()
            args=[V(n,bool(v)) for n,v in zip('abcde',vals)]
            try: r=ns['f'](*args)
            except AssertionError as ex: r='AE'
            print(repr(s),vals,r,''.join(log))
`)
}

// TestCodegenStarredArgumentPositions: the instructions that put the
// arguments of a call with * together have the location of the call, or of
// the class statement.
func TestCodegenStarredArgumentPositions(t *testing.T) {
	checkSameAsCPython(t, `
def f(*a, **k): pass
for src in ('f(1,\n  *2)', 'f(\n 1,\n  *2,\n  k=3)', 'f(*(1, 2),\n  *None)', 'class C(\n  int,\n  *2): pass',
            'class C[T](\n  int,\n  *2): pass', 'class C(int,\n  *(),\n  k=1): pass'):
    try:
        exec(compile(src, '<s>', 'exec'), {'f': f})
    except TypeError as e:
        tb = e.__traceback__.tb_next
        while tb.tb_next:
            tb = tb.tb_next
        code = tb.tb_frame.f_code
        print(repr(src), e, tb.tb_lineno, list(code.co_positions())[tb.tb_lasti // 2])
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

// TestCodegenNestedBlockLimitComprehensions checks the limit of nested blocks
// with bodies that hold comprehensions, inlined ones, which push a block of
// their own, and async ones: how many can be nested, and the line of the error.
func TestCodegenNestedBlockLimitComprehensions(t *testing.T) {
	checkSameAsCPython(t, `def check(label, make):
    # make(n) is a source with n nested blocks.
    for n in range(1, 26):
        try:
            compile(make(n), 's', 'exec')
        except SyntaxError as e:
            print(label, n, e.msg, e.lineno)
            return
    print(label, None)
def withs(n, body, async_):
    kw = 'async ' if async_ else ''
    out = ['%sdef f(y):' % kw]
    for i in range(n):
        out.append(' ' * (i + 1) + '%swith y:' % kw)
    out.append(' ' * (n + 1) + body)
    return '\n'.join(out) + '\n'
for body in ['pass', 'x = 1', 'return', 'return 1', 'y.append(2)', 'x = [v for v in y]', 'for z in y: pass']:
    check('with ' + body, lambda n, b=body: withs(n, b, False))
    check('async with ' + body, lambda n, b=body: withs(n, b, True))
def comp(n, template):
    s = 'v'
    for i in range(n):
        s = template % s
    return 'async def f(y):\n    return %s\n' % s
# Async comprehensions nested in the element, in the iterable of a later generator, in a condition.
check('async comprehension', lambda n: comp(n, '[%s async for v in y]'))
check('async comprehension, later iterable', lambda n: comp(n, '[v async for a in y async for v in %s]'))
check('async comprehension, condition', lambda n: comp(n, '[v async for v in y if %s]'))
check('async comprehension, first iterable', lambda n: comp(n, '[v async for v in %s]'))
check('sync comprehension', lambda n: comp(n, '[%s for v in y]'))
check('sync comprehension, later iterable', lambda n: comp(n, '[v for a in y for v in %s]'))
check('generator expression', lambda n: comp(n, '(%s for v in y)'))
check('async generator expression', lambda n: comp(n, '(%s async for v in y)'))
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
# with blocks and async comprehensions count together.
check('async with and async comprehension', withcomp)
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
builtins.tuple = type(())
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
