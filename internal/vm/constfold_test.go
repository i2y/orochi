package vm

import "testing"

// Tests of what the compiler folds, and of the constants that it leaves in
// co_consts.

const constfoldShow = `
import sys, warnings
warnings.simplefilter('ignore')
sys.set_int_max_str_digits(0)
def show(k):
    if type(k) is tuple:
        return '(' + ','.join(map(show, k)) + ')'
    if type(k) is frozenset:
        return 'frozenset(' + ','.join(sorted(map(show, k))) + ')'
    if hasattr(k, 'co_consts'):
        return k.co_name + '[' + ','.join(map(show, k.co_consts)) + ']'
    return type(k).__name__ + ':' + (ascii(k) if len(ascii(k)) < 60 else f'{ascii(k)[:30]}...{ascii(k)[-30:]} {len(ascii(k))}')
def consts(src, mode='eval'):
    code = compile(src, 'x', mode)
    print(src if len(src) < 80 else src[:80], '|', *map(show, code.co_consts))
    return code
def result(src):
    code = consts(src)
    try:
        r = eval(code, {'__builtins__': {}})
    except Exception as e:
        r = type(e).__name__ + ': ' + str(e)
    print('   =', show(r))
`

// TestConstfoldBinop folds every binary operation of a list of constants.
func TestConstfoldBinop(t *testing.T) {
	checkSameAsCPython(t, constfoldShow+`
values = ['0', '1', '2', '7', '255', '256', '1000', '(10**20)', '(-3)', '(-1)', 'True', 'False', 'None', '...',
          '0.0', '(-0.0)', '1.5', '(-2.5)', '1e300', '1e999', '5e-324',
          "'ab'", "''", "'\\ud800\\xe9'", "b'xy'", "b''", '()', '(1, 2)', "('a', (1.0, None))"]
for op in '+', '-', '*', '/', '//', '%', '**', '<<', '>>', '&', '|', '^':
    for a in values:
        for b in values:
            if op == '**' and (b == '(10**20)' or a[:2] == '(-' and b in ('1.5', '(-2.5)', '5e-324')):
                continue # too much to compute, or a complex power, which is left to the run
            result(f'{a} {op} {b}')
`)
}

// TestConstfoldComplex folds the operations of complex constants.
func TestConstfoldComplex(t *testing.T) {
	checkSameAsCPython(t, constfoldShow+`
values = ['1j', '0j', '(-0j)', '(1+2j)', '(-1.5-0.5j)', '(1e200+1j)', '(3e-200j)',
          '1e999j', '((1e999-1e999)*1j)', '(-1e999+1e999j)', '(1e999+0j)']
others = ['0', '2', '(-3)', '1.5', '(-0.0)', 'True', '10**400', "'a'", 'None']
for op in '+', '-', '*', '/', '//', '%', '@':
    for a in values:
        for b in values + others:
            result(f'{a} {op} {b}')
            result(f'{b} {op} {a}')
for a in values:
    for n in 0, 1, 2, 3, 5, 10, 99, 100, -1, -2, -7, -100:
        result(f'{a} ** ({n})')
        result(f'{a} ** ({n}.0)')
        result(f'{a} ** ({n}+0j)')
`)
}

// TestConstfoldLimits is at the limits past which an operation is left to
// the run, and at the bounds of the small ints.
func TestConstfoldLimits(t *testing.T) {
	checkSameAsCPython(t, constfoldShow+`
for src in ['2**127', '2**128', '2**129', '3**80', '3**81', '(-2)**127', '1<<127', '1<<128', '1<<129', '0<<1000',
            '0<<(10**30)', '5<<(10**30)', '1<<(-1)', '1>>(10**30)', '(-1)>>(10**30)', '(2**60)*(2**67)', '(2**64)*(2**64)',
            '(2**64)*(2**63)', "'a'*4096", "'a'*4097", "'ab'*2048", "'ab'*2049", "4096*b'x'", "4097*b'x'", "'a'*(-5)", "'a'*0",
            "''*(10**30)", "'a'*(10**30)", "('%s'%1)", '(1,)*256', '(1,)*257', '(1,2)*128', '(1,2)*129', '()*1000',
            '((1,)*20,)*12', '((1,)*20,)*13', '((1,)*20,)*300', '(1,)*(-1)', '(1,)*(10**30)',
            '254+1', '255+1', '256-1', '0-1', '1-2', '-1', '-2', '--1', '-0', '- -5', '+5', '+-5', '~0', '~-1', '~255', '~True', '-True',
            '+True', 'not 0', 'not 5', 'not "a"', 'not not "a"', 'not ()', 'not (1+2)', 'not ("a"+"b")', 'not None', 'not ...',
            '-None', '+"a"', '~1.5', '-1.5', '-0.0', '-1j', '-(1+2j)', '~1j', '+1j', '-(10**30)', '-"a"', '1/0', '1.0/0', '1%0', '1//0.0',
            '0**-1', '0.0**-1', '10.0**400', '1e308*10', '1e308*10*0', '10**400/3', '10**100/3', '3.5//0.5', '-7//2', '-7%3', '-7.5%2', '7%-3',
            '1 if 1 else 2', '1 and 2', '"" or 5', '"" and 5', '("a" or x) + "b"', '1+2+3', '1+(2*3)-4', '1 < 2', '1 in (1, 2)',
            'True+True', 'True&False', 'True&1', 'True|False', 'True^True', 'True<<1', 'True*5', 'True**2', '+(+1)']:
    result(src)
`)
}

// TestConstfoldSubscript folds the subscripts of str, bytes and tuple.
func TestConstfoldSubscript(t *testing.T) {
	checkSameAsCPython(t, constfoldShow+`
for seq in '"abcdef"', '"a\\xe9\\ud800\\U0001f600z"', 'b"abc"', '(1, 2.5, "x", (3, 4))', '()', '""', '5', 'None', '(300, 400)[0:1]':
    for index in ['0', '1', '-1', '-3', '5', '-6', '100', '10**30', 'True', 'False', '1.0', 'None', '"a"', ':', '1:', ':2', '1:3', '::-1', '::2',
                  '-2:', ':-1', '3:1', '5:0:-2', '::0', '::10**30', '10**30:', '-10**30:', ':10**30', '1.5:', '"a":', 'True:', 'None:None:None',
                  '1:2, 3', '...', '(1, 2)', '-1:-10**30:-1']:
        result(f'{seq}[{index}]')
`)
}

// TestConstfoldDisplays is of tuples, lists and sets of constants, where an
// iteration, a containment test, an unpacking or a call uses them.
func TestConstfoldDisplays(t *testing.T) {
	checkSameAsCPython(t, constfoldShow+`
elements = ['', '1,', '1, 2', '1, 2, 3', '1, "a", None', '1, 1.0, True', '1, x', '(1, 2), 3', '1+1, 2, -1', '300, 300.0, 301',
            '1, 2, *(3, 4)', '*(), 1, 2, 3', ', '.join(map(str, range(300, 330))), ', '.join(map(str, range(300, 331))), '0.0, -0.0, 0j, -0j',
            '"a", b"a", ...', '[1], 2, 3', '(1e999-1e999)*1j, (1e999-1e999)*2j, 1.5', '(1, 2, (3, (4, 5)))']
for e in elements:
    for form in ('y in ({})', 'y not in [{}]', 'y in {{{}}}', '[{}]', '{{{}}}', '({})', 'f(({}))', 'f(*({}))', '[k for k in ({})]', '[k for k in [{}]]',
                '[k for k in {{{}}}]', 'f(k for k in [{}])', '({})[0]', '[{}][0]', 'lambda a=({}): 0'):
        src = form.format(e)
        try:
            consts(src)
        except SyntaxError as err:
            print(src, err)
    for form in ('for k in ({}): pass', 'for k in [{}]: pass', 'for k in {{{}}}: pass', 'a, b, c = {}', '(a, b, c) = [{}]', 'a, *b = {}',
                 'def f(p=({})): pass', 'def f(): return ({})', 'x[{}] = 1', 'x[{}] += 1', 'del x[{}]', 'if y in [{}]: pass',
                 'while y in {{{}}}: pass', 'assert y in ({})', 'match y:\n  case ({}): pass', 'class A(b, k=({})): pass'):
        try:
            consts(form.format(e), 'exec')
        except SyntaxError as err:
            print(form.format(e)[:80], err)
class E(Exception): pass
ns = {}
exec('''
def f1(y): return y in {1, 2, 3}, y in [1, 2, 3], y in (1, 2, 3), y not in {'a'}
def f2(): return [k for k in {5}], [k for k in [1, 2]], {1, 2, 3}, [1, 2, 3], [*(1, 2), 3], {1.0, 1, True}
def f3():
    a = [1, 2, 3]; a.append(4)
    b = [1, 2, 3]
    s = {1, 2, 3}; s.add(9)
    return a, b, s, {1, 2, 3}
''', ns)
for y in 1, 1.0, 'a', 5: print(ns['f1'](y))
try: ns['f1']([])
except TypeError as e: print(e)
print(ns['f2'](), ns['f2'](), ns['f3'](), ns['f3']())
`)
}

// TestConstfoldNames is of the constants of statements: docstrings,
// annotations, imports, class keywords, matches, templates, dead code and
// what else keeps or drops a constant.
func TestConstfoldNames(t *testing.T) {
	checkSameAsCPython(t, constfoldShow+`
for src in ['"doc"', '"doc"; x = "doc"', 'def f(): "doc"', 'def f(): "doc"; return "doc"', 'def f(): 5', 'def f(): return 5', 'def f(): return 300',
            'def f(a: int = 300, *, b: str = "x") -> None: pass', 'x: int = 5', 'class A:\n  "doc"\n  x: int', 'class A(b, metaclass=c, k=300): pass',
            'class A(*b): pass', 'class A(b, **c): pass', 'class A[T](b, k=5): pass', 'class A[T: int = 5]: pass', 'def f[T](a: T): pass', 'type X[T] = list[T]',
            'import a', 'import a.b as c', 'from a import b, c', 'from .a import b', 'from .. import b', 'from a import *', 'lazy import a',
            'match x:\n  case {"a": 1, "b": 2}: pass', 'match x:\n  case {"a": 1, b.c: 2, **r}: pass', 'match x:\n  case A(b=1, c=2): pass',
            'match x:\n  case 1 | 300 | "a" | -1 | 1+2j | None | True: pass', 'match x:\n  case [1, *_, 300]: pass',
            't"a{b}c"', 't"{b}{c!r:>{d}}"', 't"a"', 't""', 'f"a{b}c{d!r:>10}"', 'f""', 'f"a"', '"%s-%r" % (a, b)', '"%5s%%" % (a,)', '"%d" % (a,)',
            'if 0: x = 300', 'if 0.0: x = 300', 'if "": x = 300\nelse: y = 301', 'while 1: x = 300', 'while "a": break', 'if 1: 300', 'if not "a": x = 300',
            'def f():\n  return 300\n  x = 301', 'x = 300 if "a" else 301', 'x = "a" and y', 'x = "a" or y', 'x = "" or 300', 'assert 300, "m"', 'assert 0, "m"',
            'with a as b: x = 300', 'try: x = 300\nexcept E: x = 301\nfinally: x = 302', 'def f():\n  try: return 300\n  finally: x = 301',
            'x = y = 300', 'x = 300; y = 300', 'x = 1.0; y = 1; z = True', 'x = (1.0, 0.0, -0.0, 1)', 'x = 1.0, 0.0, -0.0, 1, 300, 300.0; y = 1, 300.0; z = (300,), (300.0,), (300+0j,)', 'x = 0.0; y = -0.0', 'x = 1e999*0; y = 1e999*0', 'x = (1e999*0, 1); y = (1e999*0, 1)',
            'x += 300', 'x[300] += 301', 'x["a"].b += 1', 'x[1:300] = 5', 'x[1:2]', 'x[1:2:300]', 'x[:]', 'x[1:2, 3]', 'del x[1:2]', 'x[-1]', 'x[:-1]',
            'a, b, c = 1, 2, 3', 'a, b, c, d = 1, 2, 3, 300', 'a, b = 300, 301', '(a, b), c = (300, 301), 302', 'a = b, c = 300, 301',
            'lambda: 300', 'lambda x=300: (yield 301)', 'async def f():\n  async with a: await b(300)', 'def f():\n  x = yield 300\n  return 301',
            'f(300, a=301, b=302)', 'f(**{"a": 300})', 'f(a=300, **b, c=301)', 'f(**b)', 'f(*a, 300)',
            'f(' + ', '.join(f'a{i}=300' for i in range(15)) + ')', 'f(' + ', '.join(f'a{i}=300' for i in range(16)) + ')',
            'f(' + ', '.join(str(i + 300) for i in range(30)) + ')', 'f(' + ', '.join(str(i + 300) for i in range(31)) + ')',
            'a.f(' + ', '.join(str(i + 300) for i in range(31)) + ')', 'class A(' + ', '.join(f'a{i}=300' for i in range(16)) + '): pass',
            '{"a": 300, "b": 301}', '{"a": 300, **b}', '{' + ', '.join(f'{i}: 300' for i in range(16)) + '}', '{' + ', '.join(f'{i}: 300' for i in range(40)) + '}',
            '[' + ', '.join(f'x{i}' for i in range(40)) + ']', '{300: 301 for x in y}', 'global x; x = 300', 'raise 300 from 301', 'return_ = 300, 301, *x']:
    consts(src, 'exec')
`)
}

// TestConstfoldErrors is of the operations whose operands an instruction
// reads again, and of the tracebacks of those that are not folded.
func TestConstfoldErrors(t *testing.T) {
	checkSameAsCPython(t, constfoldShow+`
import traceback, sys
for src in ['(1, 2)[0] += 1', '"abc"[1] += "x"', '(300, 301)[1] -= x', '() [0] += 1', '1 + (2 /\n 0)', '("a" *\n 2)[5]', '-"a"', '(1).x += 1', 'x = (1/0,\n 2)',
            'not (1 <\n "a")', 'x = not ("a" in\n 5)', 'print(1 in\n "a")', 'x = [1, 2, 3][\n 5]', '"%d" % "a"', '1 .x']:
    try:
        exec(compile(src, '<string>', 'exec'), {'x': 1})
    except Exception as e:
        tb = e.__traceback__.tb_next
        code = tb.tb_frame.f_code
        print(src, type(e).__name__, e, tb.tb_lineno, list(code.co_positions())[tb.tb_lasti // 2])
def f1(a, b): return not (a < b)
def f2(a, b): return not (a in b)
def f3(a, b):
    if not (a in b): return 1
def f4(a, b):
    if not (a < b): return 1
def f5(a, b): return not not (a < b)
def f6(a, b): return (not a in b) and 3
def f7(a, b): return not (a < b < 3)
def f8(a, b): return not (a is b), not (a is not b), not (a not in [b]), not (a == b)
for f in f1, f2, f3, f4, f5, f6, f7, f8:
    try:
        print(f.__name__, f(1, 'a'))
    except TypeError as e:
        tb = e.__traceback__.tb_next
        print(f.__name__, e, list(f.__code__.co_positions())[tb.tb_lasti // 2])
`)
}

// TestConstfoldStacksize is of the calls of so many arguments that the
// compiler gathers them in a list and a dict.
func TestConstfoldStacksize(t *testing.T) {
	checkSameAsCPython(t, `
def f(*args, **kwargs): return len(args), len(kwargs), sum(args) + sum(kwargs.values())
class C:
    def m(self, *args, **kwargs): return f(*args, **kwargs)
    def __init_subclass__(cls, **kw): cls.kw = kw
c = C()
for n in 1, 14, 15, 16, 29, 30, 31, 100, 300:
    pos = ', '.join(map(str, range(n)))
    kw = ', '.join(f'k{i}={i}' for i in range(n))
    for src in f'f({pos})', f'f({kw})', f'c.m({pos})', f'c.m({kw})', f'f({pos}, {kw})', f'c.m(5, {kw}, x=1)':
        print(n, eval(src), compile(src, 'x', 'eval').co_stacksize < 100)
    ns = {'C': C}
    exec(f'class D(C, {kw}): pass', ns)
    print(ns['D'].kw)
for src in 'f(' + 'a=1, ' * 2 + ')', 'c.m(' + ', '.join(f'k{i}=1' for i in range(20)) + ', k3=1)':
    try: compile(src, 'x', 'eval')
    except SyntaxError as e: print(e)
def g(a, b): pass
for src in 'g(' + ', '.join(f'k{i}=1' for i in range(20)) + ')', 'g(' + ', '.join('1' for i in range(40)) + ')':
    try: eval(src)
    except TypeError as e: print(e)
`)
}

// TestConstfoldComparisonChain: the display between two comparisons of a
// chain is still a list or a set for the second one, where a constant tuple
// or frozenset takes the place of the one that an "in" alone looks into.
func TestConstfoldComparisonChain(t *testing.T) {
	checkSameAsCPython(t, constfoldShow+`
x = 3
tests = ['3 in [3, 2] in [[3, 2]]', 'x in [x, 2] in [[3, 2]]', 'x in [x, 2] == [3, 2]', '3 in [3, 2] in [(3, 2)]',
         '3 not in [4, 2] not in [(4, 2)]', '3 in [3, 2, 4] == [3, 2, 4] in ([3, 2, 4], 1)', '3 in {3, 2} in [{3, 2}]',
         '3 in {3, 2, 1} is None', '3 in (3, 2) in [(3, 2)]', '1 < 3 in [3, 2] != (3, 2)']
for s in tests:
    print(s, eval(s), [eval(s) for _ in (1,)])
    ns = {'x': 3}
    exec(f'''
def f():
    if {s}:
        return 1
    return 2 if not ({s}) else 3
def g():
    while {s}:
        return 1
    assert not ({s})
r = f(), g()''', ns)
    print(ns['r'])
    consts(s)
`)
}

// TestConstfoldShiftByZero: only a shift by more than nothing has a limit of
// its size.
func TestConstfoldShiftByZero(t *testing.T) {
	checkSameAsCPython(t, constfoldShow+`
for s in ('340282366920938463463374607431768211456 << 0', '340282366920938463463374607431768211456 << False',
          '340282366920938463463374607431768211456 << 1', '-340282366920938463463374607431768211456 << 0', '0 << 0', '0 << 10**20'):
    result(s)
`)
}
