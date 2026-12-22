// Differential tests of built-in functions called with odd arguments: every
// program runs with orochi and with CPython, and standard output, standard
// error and exit status must match.

package vm

import (
	"regexp"
	"strings"
	"testing"
)

// oddArgsPrologue defines t(f, *args, **kwargs), which prints the result of
// a call, or its exception.
const oddArgsPrologue = `
def t(f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except BaseException as e:
        print(type(e).__name__, e, getattr(e, '__notes__', ''))
    else:
        print('->', r if type(r) in (int, str, bytes, bool, tuple, list, dict, type(None)) else type(r))
class Index:
    def __init__(self, r): self.r = r
    def __index__(self):
        print('index')
        if isinstance(self.r, BaseException): raise self.r
        return self.r
class Bool:
    def __bool__(self):
        print('bool')
        return 5
`

// TestOddArgsSqliteBackup checks backup of a connection that was not
// initialized, and to objects that are not connections.
func TestOddArgsSqliteBackup(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import sqlite3
C = sqlite3.Connection
new = C.__new__(C)
good = sqlite3.connect(':memory:')
closed = sqlite3.connect(':memory:')
closed.close()
for c in new, closed, good:
    t(c.backup)
    t(c.backup, tuple)
    t(c.backup, 5)
    if c is not new:
        t(c.backup, c)
        t(c.backup, good, pages='a')
        t(c.backup, good, progress=5)
        t(c.backup, good, name=5)
        t(c.backup, good, sleep='a')
t(good.backup, closed)
`)
}

// TestOddArgsAcceptNotListening checks that the accept of a socket that does
// not listen fails at once, whatever its family.
func TestOddArgsAcceptNotListening(t *testing.T) {
	checkSameAsCPython(t, `
import socket, _socket, os, tempfile, threading
def t(name, s):
    try:
        s._accept()
    except OSError as e:
        print(name, e)
t('pair', socket.socketpair()[0])
t('unix', socket.socket(socket.AF_UNIX))
t('tcp', socket.socket())
t('udp', socket.socket(type=socket.SOCK_DGRAM))
t('dgram pair', socket.socketpair(type=socket.SOCK_DGRAM)[0])
with tempfile.TemporaryDirectory() as d:
    s = socket.socket(socket.AF_UNIX)
    s.bind(os.path.join(d, 's'))
    t('bound', s)
    s.listen()
    def connect():
        with socket.socket(socket.AF_UNIX) as c:
            c.connect(os.path.join(d, 's'))
    th = threading.Timer(0.2, connect)
    th.start()
    c, a = s.accept()
    print(repr(a))
    th.join()
    c.close()
    s.close()
`)
}

// TestWrongEndOfPipe checks that a read or a write of a descriptor that is
// not open for it, or not open at all, fails at once: it does not wait for
// what never comes. The program has a process of its own, as an earlier test
// can have left a file open at one of the numbers.
func TestWrongEndOfPipe(t *testing.T) {
	checkChildSameAsCPython(t, oddArgsPrologue+`
import os
r, w = os.pipe()
t(os.read, w, 5)
t(os.write, r, b'x')
t(os.readinto, w, bytearray(5))
t(os.write, w, b'abc')
t(os.read, r, 5)
t(os.read, w, 0)
t(os.write, r, b'')
os.close(r)
os.close(w)
for fd in r, w, 25, 26, 100, 200, 1000, 1023, 1024, 5000, 2**31 - 1, -1:
    t(os.read, fd, 5)
    t(os.write, fd, b'x')
f = open(os.open(os.devnull, os.O_RDONLY), 'rb', 0)
t(os.write, f.fileno(), b'x')
t(f.read, 5)
`)
}

// TestCompileTreeNoneInLists compiles trees with None in their lists of
// nodes. CPython checks only the lists of statements and expressions, and
// crashes on None in the others.
func TestCompileTreeNoneInLists(t *testing.T) {
	stdout, stderr, _ := runOrochi(`
import ast
def t(src, path, *attrs):
    for only in ast.PyCF_ONLY_AST, 0:
        m = ast.parse(src)
        o = m.body[0]
        for k in path: o = o[k] if isinstance(k, int) else getattr(o, k)
        for a in attrs: setattr(o, a, [None])
        try: compile(m, 'f', 'exec', only)
        except ValueError as e: print(attrs[0], e)
t('match x:\n case [a]: pass', ['cases', 0, 'pattern'], 'patterns')
t('match x:\n case 1 | 2: pass', ['cases', 0, 'pattern'], 'patterns')
t('match x:\n case C(a, b=1): pass', ['cases', 0, 'pattern'], 'patterns')
t('match x:\n case C(a, b=1): pass', ['cases', 0, 'pattern'], 'kwd_patterns')
t('match x:\n case {1: a}: pass', ['cases', 0, 'pattern'], 'patterns')
t('match x:\n case {1: a}: pass', ['cases', 0, 'pattern'], 'keys')
t('try: pass\nexcept E: pass', [], 'handlers')
t('try: pass\nexcept* E: pass', [], 'handlers')
t('def f[T](): pass', [], 'type_params')
t('async def f[T](): pass', [], 'type_params')
t('class C[T]: pass', [], 'type_params')
t('type A[T] = 1', [], 'type_params')
t('type A[T] = 1; pass', [], 'type_params')
t('if x: pass', [], 'body')
t('a = 1', [], 'targets')
`)
	// Each once with PyCF_ONLY_AST and once without.
	want := strings.ReplaceAll(`patterns None disallowed in pattern list
patterns MatchOr requires at least 2 patterns
patterns None disallowed in pattern list
kwd_patterns None disallowed in pattern list
patterns None disallowed in pattern list
keys None disallowed in expression list
handlers None disallowed in except handler list
handlers None disallowed in except handler list
type_params None disallowed in type parameter list
type_params None disallowed in type parameter list
type_params None disallowed in type parameter list
type_params None disallowed in type parameter list
type_params None disallowed in type parameter list
body None disallowed in statement list
targets None disallowed in expression list
`, "\n", "\n\n")
	want = regexp.MustCompile(`(.+)\n\n`).ReplaceAllString(want, "$1\n$1\n")
	if stdout != want || stderr != "" {
		t.Errorf("got:\n%swant:\n%s%s", stdout, want, stderr)
	}
}

// TestBoolOpTruthOnce counts the calls of __bool__ in nested boolean
// operations and conditional expressions.
func TestBoolOpTruthOnce(t *testing.T) {
	checkSameAsCPython(t, `
class V:
    def __init__(s, k, v): s.k = k; s.v = v
    def __bool__(s): out.append(s.k); return s.v
    def __repr__(s): return s.k
def tree(d):
    yield 'N'
    if d:
        for op in ' and ', ' or ':
            for l in tree(d - 1):
                for r in tree(d - 1): yield '(' + l + op + r + ')'
        for l in tree(d - 1): yield 'not ' + l
        yield '(N if N else N)'
        if d == 2:
            for l in tree(1):
                for f in '(N if N else %s)', '(%s if N else N)', '((N if N else %s) and N)', '((N if N else %s) or N)', '((%s if N else N) or N)', '((%s if N else N) and N)', '(N and (%s if N else N) or N)', '((q := %s) or N)', '(N or N and %s or N)':
                    yield f % l
for e in tree(2):
    for f in 'r = %s', 'r = 1 if %s else 2', 'def f(): return %s\nr = f()', 'r = [1 for _ in (1,) if %s]':
        p = (f % e).split('N'); m = len(p) - 1
        s = p[0] + ''.join('v%d' % i + x for i, x in enumerate(p[1:]))
        c = compile(s, 'f', 'exec')
        for bits in range(1 << m):
            out = []; g = {'out': out, **{'v%d' % i: V('v%d' % i, bool(bits >> i & 1)) for i in range(m)}}
            exec(c, g); print(repr(s), bits, g['r'], out)
`)
}

// TestObjectsThatHoldThemselves calls objects that an __init__ or a
// __setstate__ made to hold themselves. CPython runs out of its stack for
// all of them but the staticmethod. The check for a closed file takes any
// error of the attribute closed for true, as in C.
func TestObjectsThatHoldThemselves(t *testing.T) {
	stdout, stderr, _ := runOrochi(`
import functools, io, types
def t(f, *args):
    try: print(f(*args))
    except (RecursionError, ValueError) as e: print(type(e).__name__, '' if type(e) is RecursionError else e)
s = staticmethod(len); s.__init__(s)
c = classmethod(len); c.__init__(c)
p = property(); p.__init__(p, p, p)
f = functools.partial(len); f.__setstate__((f, (), {}, {}))
g = functools.partial(len); g.__setstate__((types.MethodType(g, 1), (), {}, {}))
h = functools.partial(len); h.__setstate__((staticmethod(h), (1,), {'a': 1}, {}))
b = io.BufferedRWPair(io.BytesIO(b'abc'), io.BytesIO()); b.__init__(b, b)
for x in s, f, g, h: t(x)
for x in s, c, p: t(lambda: x.__isabstractmethod__)
for x in b.read, b.flush, b.close, b.readable, b.peek, b.isatty: t(x)
t(b.write, b'a')
t(lambda: b.closed)
print('end')
`)
	n := strings.Count(stdout, "RecursionError \n") + strings.Count(stdout, " closed file\n")
	if n != 15 || strings.Count(stdout, "\n") != 16 || !strings.HasSuffix(stdout, "\nend\n") || stderr != "" {
		t.Errorf("got:\n%s%s", stdout, stderr)
	}
}

// TestBytesIOTruncateIndex truncates a BytesIO to a size whose __index__
// closes the BytesIO or exports its buffer. CPython 3.14 crashes; the
// expected output is that of CPython 3.15.
func TestBytesIOTruncateIndex(t *testing.T) {
	checkChild(t, `
import io
class I:
    def __init__(self, f): self.f = f
    def __index__(self):
        self.f()
        return 200
def t(f, *args):
    try: print(f(*args))
    except Exception as e: print(type(e).__name__, e)
b = io.BytesIO(b'abc\n' * 1000)
t(b.truncate, I(b.close))
b = io.BytesIO(b'abc\n' * 1000)
def export():
    global view
    view = b.getbuffer()
t(b.truncate, I(export))
print(len(view), view[3999], len(b.getvalue()))
view.release()
t(b.truncate, I(lambda: None))
print(len(b.getvalue()))
`, `ValueError I/O operation on closed file.
BufferError Existing exports of data: object cannot be re-sized
4000 10 4000
200
200
`, "", 0)
}

// TestExceptionGroupReprArgs takes the repr() of an exception group whose
// args were set to a tuple of another length. CPython 3.14 crashes; the
// expected output is that of CPython 3.15.
func TestExceptionGroupReprArgs(t *testing.T) {
	checkChild(t, `
g = ExceptionGroup('m', [ValueError(1)])
for args in (), ('a',), ('a', 1), ('a', []), ('a', [], 1):
    g.args = args
    print(repr(g))
`, `ExceptionGroup('m', (ValueError(1),))
ExceptionGroup('m', (ValueError(1),))
ExceptionGroup('m', (ValueError(1),))
ExceptionGroup('m', [ValueError(1)])
ExceptionGroup('m', (ValueError(1),))
`, "", 0)
}

// TestSqliteDeleteAttributes deletes the attributes autocommit and
// row_factory of sqlite3 objects, which stay usable. CPython 3.14 crashes in
// the first and in the fetch after the second; the expected output is that of
// CPython 3.15.
func TestSqliteDeleteAttributes(t *testing.T) {
	checkChild(t, `
import sqlite3
def t(f, *args):
    try: print(f(*args))
    except Exception as e: print(type(e).__name__, e)
con = sqlite3.connect(':memory:')
cur = con.cursor()
t(delattr, con, 'autocommit')
print(con.autocommit == sqlite3.LEGACY_TRANSACTION_CONTROL)
t(delattr, cur, 'row_factory')
print(cur.row_factory, cur.execute('select 1, 2').fetchall())
cur.row_factory = lambda c, row: list(row)
t(delattr, cur, 'row_factory')
print(cur.execute('select 1, 2').fetchall())
cur.row_factory = None
print(cur.row_factory, cur.execute('select 1, 2').fetchone())
con.close()
t(delattr, con, 'autocommit')
print(sqlite3.Cursor.__new__(sqlite3.Cursor).row_factory)
`, `AttributeError cannot delete autocommit attribute
True
AttributeError cannot delete row_factory attribute
None [(1, 2)]
AttributeError cannot delete row_factory attribute
[[1, 2]]
None (1, 2)
AttributeError cannot delete autocommit attribute
None
`, "", 0)
}

// TestEmptyClassName makes classes whose name is empty.
func TestEmptyClassName(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
C = type('', (), {'__module__': 'm', 'f': lambda self: 1})
print(ascii(C), ascii(C.__name__), ascii(C.__qualname__), C().f())
D = type('', (C, int), {'__slots__': ()})
print(ascii(D), D(5) + 1, D.__mro__)
t(D, 'a')
t(len, C())
C.__name__ = 'x'
C.__name__ = ''
print(ascii(C.__name__))
class E: pass
E.__name__ = ''
t(type('', (E,), {}).g)
t(type, '', (bool,), {})
import enum, collections, typing
t(type, 'a\0b', (), {})
`)
}

// TestBoolOpLines compares the line events and the truth calls of nested
// boolean operations whose operands are on lines of their own.
func TestBoolOpLines(t *testing.T) {
	checkSameAsCPython(t, `
import sys
class V:
    def __init__(s, k, v): s.k = k; s.v = v
    def __bool__(s):
        out.append(s.k)
        if s.v == 2: raise ZeroDivisionError(s.k)
        return bool(s.v)
    def __repr__(s): return s.k
def tr(f, ev, arg):
    if f.f_code.co_filename == 'f':
        out.append((ev, f.f_lineno))
        return tr
for e in '''(N\n or N) and N@(N\n or N) and (\nN)@(N\n and N) or (\nN)@N or (N\n and N) or (\nN or N)@N\n or (N\n or (N\n or N)\n or N)\n or N@N\n and (N\n and (N\n and N)\n and N)\n and N@((N\n and N)\n or N)\n and (N\n or N)@(N\n or (N\n and (N\n or N)))\n and N@((N\n or 1)\n and (0\n or N))\n or N@(N\n and N\n and ()) or (\nN)@N\n and ('x'\n and N)\n and N@N\n or (None\n or N) or (0 or 1)\n or N@(N\n and (0\n and N))\n or N@(N\n and (5\n or N))\n and N@(N\n or not N)\n and N@(N\n or (N if N else N))\n and N'''.split('@'):
    p = e.split('N'); m = len(p) - 1
    s = p[0] + ''.join('v%d' % i + x for i, x in enumerate(p[1:]))
    c = compile('r = (' + s + ')', 'f', 'exec')
    for bits in range(1 << m):
        for bad in (None, *range(m)):
            out = []
            g = {'v%d' % i: V('v%d' % i, 2 if i == bad else bits >> i & 1) for i in range(m)}
            sys.settrace(tr)
            try: exec(c, g)
            except ZeroDivisionError: pass
            sys.settrace(None)
            print(repr(s), bits, bad, g.get('r'), out)
`)
}

// TestLZMALargeData compresses and decompresses more data than the first
// arrays of the coders hold, in one piece and in chunks.
func TestLZMALargeData(t *testing.T) {
	checkSameAsCPython(t, `
import lzma, zlib
data = bytes((i * i >> 7 ^ i * 5 >> 3) & 255 for i in range(300000))
data += bytes(100000) + data[:250000] + data[1000:] + b'abc' * 200000 + data[::-1]
print(len(data), zlib.crc32(data))
D = {'id': lzma.FILTER_DELTA, 'dist': 3}
for kw in {}, {'preset': 1}, {'preset': 9}, {'format': lzma.FORMAT_ALONE}, {'filters': [D, {'id': lzma.FILTER_LZMA2, 'dict_size': 1 << 17}]}, \
          {'filters': [{'id': lzma.FILTER_X86}, {'id': lzma.FILTER_LZMA2, 'preset': 6}]}, {'filters': [{'id': lzma.FILTER_LZMA2, 'mf': lzma.MF_HC4, 'dict_size': 1 << 20}]}:
    for chunk in len(data), 70001, 9999:
        c = lzma.LZMACompressor(**kw)
        out = b''.join([c.compress(data[i:i + chunk]) for i in range(0, len(data), chunk)] + [c.flush()])
        print(chunk, len(out), zlib.crc32(out))
        d = lzma.LZMADecompressor()
        got = b''.join([d.decompress(out[i:i + chunk]) for i in range(0, len(out), chunk)])
        print(got == data, d.eof)
`)
}
