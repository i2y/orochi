package vm

// Differential tests of the tokenizer and the lexer of CPython 3.15.3:
// source-encoding names, the columns of errors, f-string and t-string
// expressions, and the tokenize module.

import "testing"

func TestPy315TokenizerCodingCookies(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, src):
    try:
        co = compile(src, '<s>', 'exec')
        ns = {}
        exec(co, ns)
        print(label, 'ok', ascii(ns.get('x')))
    except BaseException as e:
        print(label, type(e).__name__, e.args)

utf8 = 'x = "\u00e9\u20ac"\n'.encode('utf-8')
lat1 = 'x = "\u00e9"\n'.encode('latin-1')
for cookie in ('latin-1', 'Latin-1', 'LATIN-1', 'latin_1', 'latin1', 'Latin1', 'l1', 'iso-8859-1',
               'ISO-8859-1', 'iso_8859_1', 'iso8859-1', 'iso-latin-1', 'ISO-LATIN-1-unix',
               'latin-1-mac', 'utf-8', 'UTF-8', 'utf_8', 'utf8', 'UTF8', 'u8', 'utf', 'U8',
               'csutf8', 'CSUTF8', 'CsUtf8', 'cp65001', 'utf-8-sig', 'utf-8-unix', 'utf_8_sig',
               'ascii', 'ASCII', 'us-ascii', 'US_ASCII', 'ansi_x3.4-1968', '646', 'cp819',
               'latin', 'csisolatin1', 'ibm819', 'latin-10', 'latin_10', 'cp1252', 'windows-1252',
               'cswindows1252', 'big5hkscs', 'csbig5hkscs', 'no-such-codec', 'utf-', 'utf--8',
               '-utf-8', 'utf-8-', 'x.y', 'Latin', 'iso-8859', 'euc-jp', 'shift_jis'):
    for label, body in (('utf8', utf8), ('lat1', lat1), ('asc', b'x = 1\n')):
        show(cookie + ' ' + label, ('# -*- coding: %s -*-\n' % cookie).encode() + body)
        show(cookie + ' ' + label + ' line2', b'# first\n' + ('# vim: set fileencoding=%s :\n' % cookie).encode() + body)

show('space Latin 1', b'# coding: Latin 1\nx = 1\n')
show('space utf 8', b'# coding: utf 8\nx = 1\n')
show('colon', b'# coding: latin-1:\nx = "\xe9"\n')
show('eq', b'# coding=latin-1\nx = "\xe9"\n')
show('not in comment', b'x = 1  # coding: latin-1\ny = "\xe9"\n')
show('third line', b'# a\n# b\n# coding: latin-1\nx = "\xe9"\n')
show('no cookie latin', b'x = "\xe9"\n')
show('no cookie utf8', 'x = "\u00e9"\n'.encode())
`)
}

func TestPy315TokenizerCodingBOM(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, src):
    try:
        co = compile(src, '<s>', 'exec')
        ns = {}
        exec(co, ns)
        print(label, 'ok', ascii(ns.get('x')))
    except BaseException as e:
        print(label, type(e).__name__, e.args)

bom = b'\xef\xbb\xbf'
for cookie in ('utf-8', 'UTF-8', 'utf_8', 'utf8', 'UTF8', 'u8', 'csutf8', 'CSUTF8', 'cp65001',
               'utf-8-sig', 'utf_8_sig', 'latin-1', 'Latin1', 'iso-8859-1', 'ascii', 'nonexistent',
               'utf-8-unix', 'utf-16'):
    show('bom ' + cookie, bom + ('# coding: %s\nx = "a"\n' % cookie).encode())
    show('bom2 ' + cookie, bom + ('# first\n# coding: %s\nx = "a"\n' % cookie).encode())
show('bom plain', bom + b'x = "a"\n')
show('bom bad', bom + b'x = "\xe9"\n')
show('bom only', bom)
show('bom nl', bom + b'\n')
`)
}

func TestPy315TokenizerCodingStrSource(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, src):
    try:
        co = compile(src, '<s>', 'exec')
        ns = {}
        exec(co, ns)
        print(label, 'ok', ascii(ns.get('x')))
    except BaseException as e:
        print(label, type(e).__name__, e.args)

for cookie in ('latin-1', 'csutf8', 'utf-8', 'no-such-codec', 'Latin 1', 'utf 8', 'CSUTF8'):
    show('str ' + cookie, '# coding: %s\nx = "\u00e9"\n' % cookie)
    show('str2 ' + cookie, '# a\n# coding: %s\nx = 1\n' % cookie)
show('nul in cookie', b'# coding: utf-8\x00\nx = 1\n')
show('long name', ('# coding: ' + 'a' * 100 + '\nx = 1\n').encode())
show('long name bytes', ('# coding: ' + 'a' * 100 + '\nx = 1\n').encode('ascii'))
show('long utf8 name', ('# coding: utf-8-' + 'z' * 100 + '\nx = 1\n').encode('ascii'))
`)
}

func TestPy315TokenizerCodingFiles(t *testing.T) {
	checkSameAsCPython(t, `
import os, tempfile, subprocess, sys, runpy, importlib.util, tokenize, io

d = tempfile.mkdtemp()
cases = {
  'a': b'# coding: csutf8\nx = "\xc3\xa9"\n',
  'b': b'# coding: Latin1\nx = "\xe9"\n',
  'c': b'# coding: csutf8\nx = "\xe9"\n',
  'd': b'# coding: nonexistent\nx = 1\n',
  'e': b'\xef\xbb\xbf# coding: csutf8\nx = "\xc3\xa9"\n',
  'f': b'\xef\xbb\xbf# coding: latin-1\nx = 1\n',
  'g': b'# coding: UTF8\nx = "\xc3\xa9"\n',
}
for name, data in sorted(cases.items()):
    p = os.path.join(d, name + '.py')
    with open(p, 'wb') as f:
        f.write(data)
    try:
        ns = runpy.run_path(p)
        print(name, 'run', ascii(ns['x']))
    except BaseException as e:
        print(name, 'run', type(e).__name__, e.args[0] if e.args else '', getattr(e, 'lineno', None), getattr(e, 'offset', None), os.path.basename(getattr(e, 'filename', '') or ''))
    try:
        print(name, 'detect', tokenize.detect_encoding(io.BytesIO(data).readline))
    except BaseException as e:
        print(name, 'detect', type(e).__name__, e.args)
    try:
        with tokenize.open(p) as f:
            print(name, 'open', ascii(f.read()))
    except BaseException as e:
        print(name, 'open', type(e).__name__, [a.replace(d, '<dir>') for a in e.args[:1]])
    try:
        print(name, 'tokens', [tuple(x)[:2] for x in tokenize.tokenize(io.BytesIO(data).readline)][:6])
    except BaseException as e:
        print(name, 'tokens', type(e).__name__, e.args[:1])
`)
}

func TestPy315TokenizerErrorColumns(t *testing.T) {
	checkSameAsCPython(t, `
def show(src):
    try:
        compile(src, '<s>', 'exec')
        print('ok', ascii(src))
    except SyntaxError as e:
        print(ascii(src), '|', e.msg, e.lineno, e.offset, e.end_lineno, e.end_offset, ascii(e.text))

for src in ('x = "\u00e9\u00e9" $\n', 'caf\u00e9 = 1 ?\n', '"\u20ac" + (1]\n', '"\u20ac\u20ac" + (\n1]\n',
            '\u00e9 = "abc\n', '\u00e9 = """abc\n', 'x = 1 \u00e9 ! 2\n', 'x = "\U0001f600" + )\n',
            'a = "\u00e9" \\ \n', 'x = 0b12\u00e9\n', 'x = 1__0\u00e9\n', 'x = "\u00e9" 1_\n',
            's = f"\u00e9{1 \u00e9}"\n', 's = f"\u00e9{"\n', 's = f"\u00e9{)}"\n',
            'x = "\u00e9"\n  y = 1\n', 'if 1:\n\tx\n        y\n', 'x = 1 \u00e9\n',
            "x = '\u00e9\n", "x = '''\u00e9\n"):
    show(src)

def showb(b):
    try:
        compile(b, '<s>', 'exec')
        print('ok', ascii(b))
    except SyntaxError as e:
        print(ascii(b), '|', e.msg, e.lineno, e.offset, e.end_lineno, e.end_offset, ascii(e.text))
    except Exception as e:
        print(ascii(b), '|', type(e).__name__, e.args)

showb(b'x = 1\ny = "\xe9" # \xff\n')
showb('x = "\u00e9"\ny = "'.encode() + b'\xff"\n')
showb(b'# \xe9\n')
showb(b'\xff\n')
showb(b'x = "\xc3\xa9\xc3\xa9\xff"\n')
`)
}

func TestPy315TokenizerFStringErrors(t *testing.T) {
	checkSameAsCPython(t, `
def show(src):
    try:
        compile(src, '<s>', 'exec')
        print('ok', ascii(src))
    except SyntaxError as e:
        print(ascii(src), '|', e.msg, e.lineno, e.offset, e.end_lineno, e.end_offset, ascii(e.text))

for src in ('f"{a\n', 'f"{a"\n', "f'{a'\n", 'f"""{a\n"""\n', 'f"""\n{a\n"""\n', 'f"""{\na\n"""\n',
            'f"""{(\n1\n"""\n', 'x = (\nf"{a"\n', 'f"{a(\n"\n', 'f"{{a}"', 'f"{a}}"', 'f"{)}"', 'f"{(]}"',
            'f"{a:{b}"', 'f"{a:{b"', 'f"""x\n{a:\n{b\n"""', 'f"abc{', 'f"{', 't"{a"', 't"""\n{a\n"""',
            'f"{a!"', 'f"{a=}"', 'f"{a=!r:>{w}}"', 't"{a=}"', 'f"{ {1:2} }"', 'f"{ {1:2}"',
            'f"{(1,\n2}"', 'f"""{(1,\n2}"""', 'f"{a:\n}"', "f'{a'}'", 'f"{"a"}"', 'f"{a b}"'):
    show(src)

def ftext(src):
    try:
        tree = compile(src, '<s>', 'eval', 0x400)
        import ast
        print(ascii(src), ast.dump(ast.parse(src, mode='eval')))
    except SyntaxError as e:
        print(ascii(src), '|', e.msg)

for src in ('f"{a=}"', 'f"{a = }"', 'f"{ a=}"', 'f"{a=!r}"', 'f"{a=:>10}"', 'f"{a=:{w}}"', 'f"{(a)=}"',
            'f"{a # c\n=}"', 'f"""{a # c\n=}"""', 'f"""{a # c "x" \n=}"""', 'f"""{"#"=}"""',
            'f"""{"\\"#"=}"""', 'f"""{a # \\\n=}"""', 'f"""{"\\\\" # c\n=}"""', 'f"""{\'a\\\'#\'=}"""',
            'f"{\'\\n\'=}"', 'f"""{1 +  # c1\n 2 # c2\n =}"""', 'f"{x=}{y=}"', 'f"{{x=}}"', 'f"{x=}}}"',
            't"{a=}"', 't"""{a # c\n=}"""', 't"{a}"', 't"{a!r:>5}"', 't"{ a }"', 't"{a:{b}}"',
            't"""{a # c "q\n}"""', 't"""{a # \\\n}"""', 't"{"\\\\"}"', 't"{a}{b=}"'):
    ftext(src)
`)
}

func TestPy315TokenizerFStringStringValues(t *testing.T) {
	checkSameAsCPython(t, `
import string.templatelib as tl

a = 1; b = 'x'; w = 6
def e(src):
    try:
        v = eval(src)
        if isinstance(v, tl.Template):
            print(ascii(src), [ (s, getattr(i, 'expression', None), getattr(i, 'conversion', None), getattr(i, 'format_spec', None)) for s, i in zip(v.strings, list(v.interpolations) + [None])])
        else:
            print(ascii(src), ascii(v))
    except BaseException as ex:
        print(ascii(src), type(ex).__name__, ex)

for src in ('f"{a=}"', 'f"{a = }"', 'f"{ a =}"', 'f"{a=!r}"', 'f"{b=:>{w}}"', 'f"""{a # c\n=}"""',
            'f"""{a # c "x" \n=}"""', 'f"""{b + "#"=}"""', 'f"""{b + "\\"#" # c\n=}"""',
            'f"""{b + "\\\\" # c\n=}"""', 'f"""{a +  # c1\n 1 # c2\n =}"""', 'f"{b!s:^{w}}"',
            't"{a}"', 't"{a=}"', 't"{ a }"', 't"{a!r:>{w}}"', 't"""{a # c\n}"""',
            't"""{a # c "q\n}"""', 't"""{b + "#" }"""', 't"""{b + "\\\\" # c\n}"""', 't"{a}{b}"',
            't"{a:{w}}"', 't"{ (a, b)[0] }"', 't"""{a +\n 1}"""', 'f"{b=}" "x" f"{a=}"', 't"{a}" "z"', 't"{{{a}}}"',
            'f"""\n{a=}\n"""', 't"""\n{a}\n"""', 'f"é{a=}ü"', 't"é{a}ü"', 'f"\\N{DIGIT ONE}{a=}"', 'f"{a=:{b!r}}"'):
    e(src)

# a long source line forces buffer growth while an expression is read
for n in (10, 1000, 100000):
    s = 'f"{' + 'x' * n + "'" + '=}"'
    try:
        print(n, len(eval(s)))
    except BaseException as ex:
        print(n, type(ex).__name__)
    s = 't"""{' + 'a+\n' * 3 + 'a # c' + 'x' * n + '\n}"""'
    try:
        print(n, eval(s).interpolations[0].expression[:8], len(eval(s).interpolations[0].expression))
    except BaseException as ex:
        print(n, type(ex).__name__)
`)
}

func TestPy315TokenizerMismatchedBrackets(t *testing.T) {
	checkSameAsCPython(t, `
import tokenize, io

def toks(src):
    try:
        out = [(tokenize.tok_name[t.type], t.string, t.start, t.end) for t in tokenize.generate_tokens(io.StringIO(src).readline)]
        print(ascii(src), out)
    except BaseException as e:
        print(ascii(src), type(e).__name__, e.args)

for src in ('(]\n', '[)\n', '{)\n', '(\n]\n', ')\n', ']\n', '}\n', '(a, b]\nx = 1\n', '((a]\n', 'a = [1, 2\n',
            'f"{a)}"\n', 'f"{(a]}"\n', 'x = (1,\n2\n', '1 <> 2\n', 'a <> b\n', '<>\n', '1 < > 2\n', 'a <>= b\n',
            'f"{a<>b}"\n', 'x = (\n', '"abc\n', "'''abc\n", 'x = 1 \\\n', 'f"{a\n', 'f"""{a\n', 't"{a\n', "x = 0xg\n",
            "# c\n", "\n", "if 1:\n  x\n y\n", "x\\\n", "a\u00e9 = 1\n", "x = $\n", "x = ?\n", "0_\n", "1__2\n"):
    toks(src)

def code(src):
    try:
        compile(src, '<s>', 'exec')
        print(ascii(src), 'ok')
    except SyntaxError as e:
        print(ascii(src), '|', e.msg, e.lineno, e.offset)

for src in ('1 <> 2\n', '(]\n', 'x = (1,\n2]\n', 'f"{(]}"\n', 'f"{a)}"\n', 'a = (\n    1,\n    2\n]\n'):
    code(src)
import __future__
code_ = compile('1 <> 2', '<s>', 'eval', __future__.barry_as_FLUFL.compiler_flag)
print(code_.co_consts, eval(code_))
`)
}

func TestPy315TokenizerWarnings(t *testing.T) {
	checkSameAsCPython(t, `
import warnings

def run(src, **kw):
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        try:
            compile(src, '<s>', 'exec', **kw)
        except SyntaxError as e:
            print(ascii(src), 'SyntaxError', e.msg, e.lineno, e.offset)
        for x in w:
            print(ascii(src), x.category.__name__, x.message, x.lineno, x.filename)

for src in ('x = "\\d"\n', 'x = b"\\d"\n', 'x = f"\\d{1}"\n', 'x = t"\\d{1}"\n', 'x = 0_1\n',
            'x = 1if 2 else 3\n', 'x = 0x1for 1\n', 'x = 1in [1]\n', 'x = 1is 2\n', 'x = 1_000if 1else 2\n',
            'x = "\\d" "\\e"\n', 'x = 1\n  # c\ny = "\\q"\n'):
    run(src)
    run(src, module='some.mod')
    run(src, module=None)

with warnings.catch_warnings():
    warnings.simplefilter('error')
    for src in ('x = "\\d"\n', 'x = 1if 2 else 3\n', 'x = 0x1for 1\n'):
        try:
            compile(src, '<s>', 'exec')
        except BaseException as e:
            print(ascii(src), type(e).__name__, e.msg, e.lineno, e.offset)
        try:
            compile(src, '<s>', 'exec', module='m')
        except BaseException as e:
            print(ascii(src), type(e).__name__, e.msg, e.lineno, e.offset)

with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter('ignore')
    warnings.filterwarnings('error', module=r'^some\.mod$')
    for mod in ('some.mod', 'other'):
        try:
            compile('x = "\\d"\n', '<s>', 'exec', module=mod)
            print(mod, 'ok')
        except SyntaxError as e:
            print(mod, 'SyntaxError', e.msg)
`)
}

func TestPy315TokenizerTokenizeModule(t *testing.T) {
	checkSameAsCPython(t, `
import tokenize, io

def toks(src, extra=False):
    try:
        out = [(tokenize.tok_name[t.type], t.string, t.start, t.end, t.line) for t in tokenize.generate_tokens(io.StringIO(src).readline)]
        print(ascii(src), out)
    except BaseException as e:
        print(ascii(src), type(e).__name__, e.args)

for src in ('f"{a=}"\n', 'f"{a!r:>{w}}" + 1\n', 'f"""{\na # c\n=}"""\n', 't"{a}x{b!s}"\n', 'x = f"é{a}ü"\n',
            'f"{a:{b:{c}}}"\n', 'f"{{}}"\n', 'f"{x:%Y-%m}"\n', 'f"{ {1:2}[1] }"\n', 'f"{a\n', 'f"{a:\n',
            'def f():\n  return f"{x=}"\n', 'x = 1  # c\n', 'x = (1,\n  2)\n', 'if 1:\n    pass\n', 'x = 1 \\\n  + 2\n',
            '', '\n', 'x', 'x\n\n\n', '  x\n', 'a\n  b\n', 'x = "é" + f"é{a}"\n', 'f"{x!}"\n', 'f"{x=!}"\n'):
    toks(src)
    toks(src.rstrip('\n'))

# the token stream of the tokenizer module's own source, as the public API gives it
import tokenize as T
with open(T.__file__, 'rb') as f:
    data = f.read()
n = 0
for t in T.tokenize(io.BytesIO(data).readline):
    n += 1
print(n)
n = 0
last = None
for t in T.generate_tokens(io.StringIO(data.decode()).readline):
    n += 1
    last = t
print(n, last)
`)
}

func TestPy315TokenizerInitErrors(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        f()
        print(label, 'ok')
    except BaseException as e:
        print(label, type(e).__name__, e.args, getattr(e, 'filename', None), getattr(e, 'lineno', None), getattr(e, 'offset', None))

show('nul', lambda: compile(b'x = 1\x00\n', 'f.py', 'exec'))
show('nul str', lambda: compile('x = 1\x00\n', 'f.py', 'exec'))
show('lone surrogate', lambda: compile('x = "\udc80"\n', 'f.py', 'exec'))
show('lone surrogate eval', lambda: compile('"\udc80"', 'f.py', 'eval'))
show('unknown enc', lambda: compile(b'# coding: nope\nx = 1\n', 'f.py', 'exec'))
show('unknown enc eval', lambda: compile(b'# coding: nope\n1\n', 'f.py', 'eval'))
show('unknown enc single', lambda: compile(b'# coding: nope\n1\n', 'f.py', 'single'))
show('bad decode', lambda: compile(b'# coding: ascii\nx = "\xe9"\n', 'f.py', 'exec'))
show('bad decode utf8 cookie', lambda: compile(b'# coding: utf-8\nx = "\xe9"\n', 'f.py', 'exec'))
show('bom conflict', lambda: compile(b'\xef\xbb\xbf# coding: latin-1\nx = 1\n', 'f.py', 'exec'))
show('bom conflict ascii', lambda: compile(b'\xef\xbb\xbf# coding: ascii\nx = 1\n', 'f.py', 'exec'))
show('bom conflict unknown', lambda: compile(b'\xef\xbb\xbf# coding: nope\nx = 1\n', 'f.py', 'exec'))
show('exec unknown', lambda: exec(b'# coding: nope\nx = 1\n'))
show('eval unknown', lambda: eval(b'# coding: nope\n1\n'))
show('ast unknown', lambda: __import__('ast').parse(b'# coding: nope\nx = 1\n'))
show('ast surrogate', lambda: __import__('ast').parse('x = "\udc80"\n'))
show('ast bom conflict', lambda: __import__('ast').parse(b'\xef\xbb\xbf# coding: latin-1\nx = 1\n'))
show('ast csutf8', lambda: __import__('ast').parse(b'# coding: csutf8\nx = "\xc3\xa9"\n'))
show('ast no-name', lambda: __import__('ast').parse(b'# coding: utf-8-nope\nx = 1\n'))
`)
}

func TestPy315TokenizerInput(t *testing.T) {
	checkSameAsCPython(t, `
import sys, io, builtins

def show(label, f):
    try:
        print(label, ascii(f()))
    except BaseException as e:
        print(label, type(e).__name__, e.args)

old = sys.stdin
sys.stdin = io.StringIO('')
show('eof', input)
show('eof prompt', lambda: input('p> '))
sys.stdin = io.StringIO('abc\ndef')
show('line', input)
show('last no nl', input)
show('then eof', input)
sys.stdin = io.StringIO('x\x00y\n')
show('nul', input)
sys.stdin = old
class Closed:
    def readline(self):
        raise ValueError('I/O operation on closed file.')
sys.stdin = Closed()
show('closed', input)
sys.stdin = None
show('none', input)
sys.stdin = old
`)
}
