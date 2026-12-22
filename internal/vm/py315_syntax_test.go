package vm

import "testing"

// Tests of the parts of Parser/ of CPython 3.15.3 that Python code sees in
// a SyntaxError.

// TestSyntaxErrorMetadata checks the _metadata that the parser gives to a
// SyntaxError (_PyPegen_set_syntax_error_metadata), for the sources that
// compile() takes, and that the errors of the other stages have none.
func TestSyntaxErrorMetadata(t *testing.T) {
	checkSameAsCPython(t, `
import ast
def show(src, mode='exec', **kw):
    try:
        compile(src, 'f', mode, **kw)
    except SyntaxError as e:
        print(type(e).__name__, e.args, e._metadata)
    except Exception as e:
        print(type(e).__name__, e)
    else:
        print('compiled')
sources = ["a = 3 if True eles 5\n", "fur a in range(10):\n  pass\n", "for x im range(3): pass\n",
           "x = 1 adn 2", "a = 1\nb = 2; c = 3\nif a:\n  d = 4\n  e f\n", "def f():\n  x = 1\n  y z\n",
           "a\r\nb c\r\n", "a = (1,\n", "'abc", "  a\n", "if a:\nb\n", "if a:\n    b\n  c\n", "é = 1\nà b\n",
           "a b\0c", "", "1 +\n", "class C:\n  def f(self):\n    pass\n  whlie True: pass\n", "0777", "a\n\tb\n"]
for src in sources:
    for mode in ('exec', 'eval', 'single'):
        show(src, mode)
    show(src.encode())
    show(b'\xef\xbb\xbf' + src.encode())
# A source with a cookie is decoded from its encoding again.
show(b'# coding: latin-1\nx = "\xe9"\na b\n')
show(b'# coding: ascii\na b\n')
show(b'# coding: cp1252\nx = "\xe9\x80"\na b\n')
show(b'# coding: nonesuch\na b\n')
show(b'x = "\xe9"\na b\n')
# The errors of the symbol table and the compiler.
for src in ["return\n", "def f(a, a): pass\n", "x = 1\ndef f():\n  x\n  global x\n", "from __future__ import nonesuch\n",
            "break\n", "f() = 1\n", "from __future__ import braces\n", "nonlocal x\n"]:
    show(src)
# The flags that end the parse before the second pass.
show("a b\n", flags=ast.PyCF_ONLY_AST)
show("def f():\n", flags=0x4000 | ast.PyCF_ONLY_AST)
show("a\nb\n", 'single')
e = SyntaxError('m', ('f', 1, 2, 't', 3, 4, 'meta'))
print(e._metadata)
e._metadata = 5
print(e._metadata)
del e._metadata
print(e._metadata)
`)
}

// TestKeywordTypoSuggestions checks the "Did you mean" of a misspelled
// keyword, which Lib/traceback.py finds with the _metadata of the
// SyntaxError.
func TestKeywordTypoSuggestions(t *testing.T) {
	checkSameAsCPython(t, `
import traceback
def show(src):
    try:
        compile(src, 'f', 'exec')
    except SyntaxError as e:
        print(''.join(traceback.format_exception_only(e)))
for src in ["fur a in range(10):\n  pass\n", "for x im range(3): pass\n", "x = 1 adn 2\n", "a and b ro c\n",
            "a = 1\nwhlie True:\n  pass\n", "def f():\n  retrun 1\n", "clss C:\n  pass\n", "improt sys\n",
            "form os import path\n", "x = [a fro a in b]\n", "tyr:\n  pass\nexcept: pass\n", "a = 3 if True eles 5\n",
            "async dfe f(): pass\n", "a b\n", "zzz yyy\n", "with a sa b: pass\n", "raies ValueError()\n",
            "match x:\n  caes 1:\n    pass\n", "'fur' a\n", "x = lamba: 1\n", "x = (a, b c)\n"]:
    show(src)
exec("fur a in range(10):\n  pass\n")
`)
}

// TestFutureFeatureErrors checks that the features of a __future__ import
// are checked after the parse (Python/future.c): an error of the syntax
// comes first, an import that is not at the beginning of the file is
// reported as such, and ast.parse() lets it pass.
func TestFutureFeatureErrors(t *testing.T) {
	checkSameAsCPython(t, `
import ast, symtable
def show(src):
    for name, f in [('exec', lambda: compile(src, 'f', 'exec')), ('single', lambda: compile(src, 'f', 'single')),
                    ('ast', lambda: ast.parse(src, 'f')), ('opt', lambda: ast.parse(src, 'f', optimize=1)),
                    ('st', lambda: symtable.symtable(src, 'f', 'exec'))]:
        try:
            f()
        except SyntaxError as e:
            print(name, repr(src), e.args, e.lineno, e.offset, e.end_lineno, e.end_offset, e.text, e._metadata)
        else:
            print(name, repr(src), 'ok')
for src in ["from __future__ import nonesuch\n", "from __future__ import nonesuch\na b\n",
            "from __future__ import nonesuch\nreturn\n", "from __future__ import braces, nonesuch\n",
            "from __future__ import (generators,\n braces, nonesuch)\n", "x=1\nfrom __future__ import nonesuch\n",
            "x=1\nfrom __future__ import braces\n", "x=1\nfrom __future__ import generators\n",
            "'d'\nfrom __future__ import generators; import x; from __future__ import \u00e9\n",
            "def f():\n from __future__ import generators\n", "def f():\n from __future__ import nonesuch\n",
            "from __future__ import *\n", "from .__future__ import nonesuch\n",
            "from __future__ import barry_as_FLUFL\n1 <> 2\n", "from __future__ import barry_as_FLUFL\n1 != 2\n",
            "from __future__ import \u00e9\n", "lazy from __future__ import annotations\n",
            "from __future__ import " + "x" * 200 + "\n", "from __future__ import " + "\u00e9" * 99 + "\n"]:
    show(src)
`)
}
