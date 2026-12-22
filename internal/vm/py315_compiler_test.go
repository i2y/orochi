package vm

import "testing"

// Tests of the parts of Python/flowgraph.c, Python/codegen.c and
// Python/compile.c of CPython 3.15.3 that the compiler follows.

// TestLoadCommonConstantConsts checks the constants of code objects whose
// code loads None, the empty str, True, False and -1: CPython 3.15 loads
// them with LOAD_COMMON_CONSTANT, and keeps them in co_consts only as the
// first constant or inside another constant. It also runs, compares,
// marshals and replaces the constants of code that loads them. Small ints
// are left out: orochi keeps them in co_consts.
func TestLoadCommonConstantConsts(t *testing.T) {
	checkSameAsCPython(t, `
import marshal
CodeType = type((lambda: 0).__code__)

def show(co, depth=0):
    print('  ' * depth + co.co_name, [c for c in co.co_consts
                                      if not isinstance(c, CodeType) and not (type(c) is int and 0 <= c < 256)])
    for c in co.co_consts:
        if isinstance(c, CodeType):
            show(c, depth + 1)

src = '''
"module doc"
flag = True
empty = ''
def f1(x):
    "doc"
    a = True; b = False; c = ''; e = None
    return x
def f2(x):
    "doc"
    return x == '' or x is True or x is False
def f3(x):
    "doc"
    return (x, None, True, '')
def f4(x):
    "doc"
    return (None, True, '', -1)
def f5(x):
    "doc"
    while True:
        if x:
            return ''
def f6(x):
    "doc"
    return x[-1], x.find('a') == -1
def f7():
    return True
def f8():
    return ''
class C:
    "C doc"
    attr = False
    def m(self):
        "doc"
        return self.attr is None
g = lambda x: x or ''
def f9(x=None, y=True, z=''):
    "doc"
    return x
'''
co = compile(src, 'm', 'exec')
show(co)
show(compile("x or ''", 'm', 'eval'))
show(compile("True", 'm', 'eval'))
ns = {}
exec(co, ns)
print(ns['f2'](''), ns['f2'](True), ns['f2'](0), ns['f6']('xyz'), ns['f5'](1), ns['f9'](), ns['g'](0))
# The same code, run and then compared and marshalled.
def code_of(src):
    return [c for c in compile(src, 'm', 'exec').co_consts if isinstance(c, CodeType)][0]
a = code_of("def f():\n    'd'\n    return True\n")
b = code_of("def f():\n    'd'\n    return False\n")
print(a == b, a == code_of("def f():\n    'd'\n    return True\n"), hash(a) == hash(code_of("def f():\n    'd'\n    return True\n")))
fa = type(lambda: 0)(a, {})
print(fa(), fa(), a == b)
a2 = marshal.loads(marshal.dumps(a))
print(a2 == a, a2.co_consts, type(lambda: 0)(a2, {})())
r = a.replace(co_consts=('other doc', 'extra'))
print(r.co_consts, type(lambda: 0)(r, {})(), r == a)
`)
}

// TestParserNormalize replaces unicodedata.normalize, which the parser
// calls for each identifier that is not ASCII.
func TestParserNormalize(t *testing.T) {
	checkSameAsCPython(t, `
import unicodedata, sys
real = unicodedata.normalize
calls = []
class E(Exception): pass
def raising(*a): raise E(*a)
def recording(*a):
    calls.append(a)
    return real(*a)
for f in recording, raising, lambda *a: None, lambda *a: 5, lambda *a: b'x', lambda *a: 'abc', lambda *a: 'None', lambda *a: '\ud800', lambda a: 'x', None:
    unicodedata.normalize = f
    for src in '\u03d5', 'x = \ufb01 + \ufb01', 'ascii', '"\u03d5"', 'def \u03d5(): (', 'f(\u03d5=1, \u03d5=2)', 'import \u212a.b as \ufb01':
        try:
            code = compile(src, 'x', 'exec')
            print(ascii(src), ascii(code.co_names), calls)
        except Exception as e:
            print(ascii(src), type(e).__name__, ascii(str(e)), type(e.__context__))
        calls.clear()
del unicodedata.normalize
try: compile('\u03d5', 'x', 'exec')
except Exception as e: print(type(e).__name__, e)
sys.modules['unicodedata'] = None
try: compile('\u03d5', 'x', 'exec')
except Exception as e: print(type(e).__name__, e)
`)
}
