// Differential tests of built-in functions called with odd arguments: every
// program runs with orochi and with CPython, and standard output, standard
// error and exit status must match.

package vm

import (
	"regexp"
	"runtime"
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
        print('->', ascii(r) if type(r) in (int, str, bytes, bool, tuple, list, dict, type(None)) else type(r))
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

// TestOddArgsType checks type() with keyword arguments, which are not
// counted as positional ones.
func TestOddArgsType(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
t(type, 1, a=1)
t(type, a=1)
t(type, 1, 2, a=1)
t(type, 1, 2)
t(type, 1, 2, 3, a=1)
t(type, 1, 2, 3, 4, a=1)
t(type, name='X', bases=(), dict={})
`)
}

// TestOddArgsSequenceSuite checks the item access of types that have the
// sequence suite because they are heap types: the index is converted, and
// its errors raised, before the item access is refused.
func TestOddArgsSequenceSuite(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import operator, decimal, sqlite3, io, _bz2, _struct, collections, functools, re, _thread, datetime, contextvars, types, weakref, sys, random, itertools, zlib, _csv, array, _queue, select, _asyncio, time
class Plain: pass
class Slots: __slots__ = ('a',)
for o in Plain(), Slots(), ExceptionGroup('a', [ValueError()]), io.IOBase(), decimal.Context(), sqlite3.connect(':memory:'), io.BytesIO(), _bz2.BZ2Compressor(), \
          _struct.Struct('i'), functools.partial(len), re.compile('a'), re.match('a', 'a'), _thread.RLock(), datetime.date.today(), datetime.timezone.utc, contextvars.copy_context(), \
          contextvars.ContextVar('a'), types.SimpleNamespace(), list[int], weakref.ref(Plain), int | str, random.Random(), itertools.count(), zlib.compressobj(), \
          _csv.reader([]), _queue.SimpleQueue(), iter(collections.deque()), sys.flags, time.gmtime(0), iter(array.array('i')):
    print(type(o).__name__)
    for k in 5, 2**100, Index(3), Index(ZeroDivisionError('boom')), Index('a'), 'a', 1.5, slice(1, 2):
        t(operator.delitem, o, k)
        t(operator.setitem, o, k, 1)
for o in 5, (), object(), None, 1.5, len:
    for k in 5, 2**100, Index(3), 'a':
        t(operator.delitem, o, k)
        t(operator.setitem, o, k, 1)
`)
}

// TestOddArgsCode checks the attributes of code objects that cannot be
// written, and the methods that the clinic parses the arguments of.
func TestOddArgsCode(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
def f(a, b=1, *c, d, **e):
    x = 1
    def g(): return x
    return g
c = f.__code__
g = [k for k in c.co_consts if hasattr(k, 'co_code')][0]
for n in 'co_varnames', 'co_cellvars', 'co_freevars', 'co_code', '_co_code_adaptive', 'co_argcount', 'co_name', 'co_linetable':
    t(delattr, c, n)
    t(setattr, c, n, 1)
    print(n, type(type(c).__dict__[n]).__name__, type(c).__dict__[n].__doc__)
print(c.co_varnames, c.co_cellvars, c.co_freevars, g.co_varnames, g.co_cellvars, g.co_freevars)
v = c._varname_from_oparg
t(v)
t(v, 0)
t(v, oparg=1)
t(v, 0, oparg=1)
t(v, 0, 1)
t(v, x=1)
t(v, 'a')
t(v, 1000)
t(v, -1)
t(v, 2**40)
t(c.__sizeof__, 1)
print(c.__sizeof__() == object.__sizeof__(c), '__sizeof__' in type(c).__dict__)
`)
}

// TestOddArgsLazyImports checks the arguments of sys.set_lazy_imports,
// sys.set_lazy_imports_filter and _imp._set_lazy_attributes.
func TestOddArgsLazyImports(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import sys, _imp
for f, k in (sys.set_lazy_imports, 'mode'), (sys.set_lazy_imports_filter, 'filter'):
    t(f)
    t(f, 1, 2)
    t(f, 1, **{k: 2})
    t(f, x=2)
    t(f, 5)
    t(f, **{k: 5})
    t(f, **{k: 'nosuchmode'})
t(sys.set_lazy_imports, mode='all')
print(sys.get_lazy_imports())
t(sys.set_lazy_imports, 'normal')
t(sys.set_lazy_imports_filter, filter=None)
print(sys.set_lazy_imports.__text_signature__, sys.set_lazy_imports_filter.__text_signature__)
t(_imp._set_lazy_attributes, sys, 5)
t(_imp._set_lazy_attributes, sys)
t(' '.join, [1])
t('a'.join, 5)
t('a'.replace, 5, 'a')
t('a'.split, 5)
t('a'.count, 5)
t('a'.find, None)
`)
}

// TestOddArgsPickle checks the arguments of the functions of _pickle.
func TestOddArgsPickle(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import _pickle, io
for f in _pickle.loads, _pickle.load, _pickle.dumps, _pickle.dump:
    t(f)
    t(f, data=b'')
    t(f, file=io.BytesIO())
    t(f, 1, data=2)
    t(f, 1, 2, 3, 4, 5, 6, 7)
    t(f, 5)
    print(f.__doc__, f.__text_signature__)
t(_pickle.loads, b'N.', fix_imports=0, encoding='a', errors='b', buffers=None)
t(_pickle.loads, b'N.', encoding=5)
t(_pickle.loads, b'N.', errors=5)
t(_pickle.loads, b'N.', encoding='a\0b')
`)
}

// TestOddArgsPicklerMembers checks the members of a Pickler, and the pickling
// of an object that has more than a dict.
func TestOddArgsPicklerMembers(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import _pickle, io, warnings, asyncio
warnings.simplefilter('always')
def show(message, category, filename, lineno, file=None, line=None):
    print(category.__name__, message)
warnings.showwarning = show
p = _pickle.Pickler(io.BytesIO())
t(delattr, p, 'dispatch_table')
p.dispatch_table = 5
t(delattr, p, 'dispatch_table')
t(delattr, p, 'dispatch_table')
t(getattr, p, 'dispatch_table')
for n in 'fast', 'bin':
    for v in 5, -2**63, 2**31, -2**31 - 1, 2**70, 'a', 1.5, True:
        t(setattr, p, n, v)
        print(getattr(p, n))
    t(delattr, p, n)
warnings.simplefilter('error')
t(setattr, p, 'fast', 2**32 + 7)
print(p.fast)
l = asyncio.new_event_loop()
f = l.create_future()
t(iter(f).__reduce_ex__, 2)
l.close()
`)
}

// TestOddArgsLZMA checks the arguments of LZMADecompressor.
func TestOddArgsLZMA(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
from _lzma import *
from _lzma import LZMADecompressor
D = LZMADecompressor
t(D)
t(D, FORMAT_AUTO)
t(D, 0, 1, 2, 3)
t(D, 1.5)
t(D, Index(b''))
t(D, Index(FORMAT_XZ), None, None)
t(D, 2**31)
t(D, -2**31 - 1)
t(D, 77)
t(D, format='a', memlimit=5)
t(D, 1, format=1)
t(D, x=1)
t(D, FORMAT_XZ, -1)
t(D, FORMAT_XZ, 2**64)
t(D, FORMAT_XZ, 'a')
t(D, FORMAT_XZ, None, [])
t(D, FORMAT_RAW, 1000)
t(D, FORMAT_RAW)
t(D, FORMAT_RAW, None, 5)
t(D, FORMAT_RAW, None, [])
`)
}

// TestOddArgsInterpqueues checks the arguments of the functions of
// _interpqueues.
func TestOddArgsInterpqueues(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import _interpqueues as Q
for n in 'destroy', 'get', 'bind', 'release', 'get_maxsize', 'get_queue_defaults', 'is_full', 'get_count':
    f = getattr(Q, n)
    print(n)
    t(f)
    t(f, 1, 2)
    t(f, 1, qid=2)
    t(f, x=1)
    t(f, qid=-1)
    t(f, qid='a')
    t(f, 1.5)
    t(f, Index(99))
    t(f, 2**70)
    t(f, 99)
`)
}

// TestOddArgsMonitoring checks the arguments of the functions of
// sys.monitoring, and the order in which they are converted and checked.
func TestOddArgsMonitoring(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import sys
M = sys.monitoring
code = t.__code__
for n in 'use_tool_id', 'clear_tool_id', 'free_tool_id', 'get_tool', 'register_callback', 'get_events', 'set_events', 'get_local_events', 'set_local_events', 'restart_events', '_all_events':
    f = getattr(M, n)
    print(n, f.__doc__, f.__text_signature__)
    t(f, 1, 2, 3, 4)
    t(f, tool_id=1)
    if n not in ('restart_events', '_all_events'):
        t(f)
        t(f, 'a')
        t(f, 9)
        t(f, 2**40)
        t(f, 'a', 'b')
        t(f, 9, 'b')
        t(f, 9, code)
        t(f, 9, 2**40)
        t(f, Index(9), Index(-1))
        t(f, 'a', 'b', 'c')
        t(f, 9, 'b', 'c')
        t(f, Index(9), Index(-1), Index(-1))
        t(f, 9, code, 'c')
        t(f, 1, 5, 6)
        t(f, 1, -2**31, None)
        t(f, 1, code, 2**40)
        t(f, 1, code, 1)
        t(f, 1, code, -1)
`)
}

// TestOddArgsMultibyteCodec checks the arguments of the methods of the
// multibyte codecs, and the order in which they are converted.
func TestOddArgsMultibyteCodec(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import codecs, io, _codecs_jp, _multibytecodec
c = _codecs_jp.getcodec('shift_jis')
class Str:
    def __str__(self):
        print('str')
        return 'a'
for f in c.encode, c.decode:
    t(f)
    t(f, 1, 2, 3)
    t(f, Str(), 5)
    t(f, Str(), errors=5)
    t(f, Str(), 'a\0b')
    t(f, Str(), None)
    t(f, b'\xff', 'nosuch')
    t(f, '\xff', 'nosuch')
    t(f, '', '\udc80')
e = codecs.getincrementalencoder('shift_jis')()
d = codecs.getincrementaldecoder('shift_jis')()
for f in e.encode, d.decode:
    t(f)
    t(f, 5, Bool())
    t(f, 'a', final=Bool())
    t(f, b'a', final=Bool())
    t(f, b'a', x=1)
r = codecs.getreader('shift_jis')(io.BytesIO(b'ab\ncd\nef\n'))
for f in r.read, r.readline, r.readlines:
    t(f, 1, 2)
    t(f, 1, 2, 3)
    t(f, size=1)
    t(f, 'a')
    t(f, 2**70)
    t(f, Index(2))
    t(f, 2)
t(r.reset, 1)
w = codecs.getwriter('shift_jis')(io.BytesIO())
for f in w.write, w.writelines, w.reset:
    t(f, 1, 2, 3)
    t(f, x=1)
    t(f)
    t(f, 5)
t(w.writelines, ['a', 5])
`)
}

// TestOddArgsLock checks that the errors of lock.acquire_lock name it.
func TestOddArgsLock(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import _thread
l = _thread.allocate_lock()
r = _thread.RLock()
for f in l.acquire, l.acquire_lock, r.acquire:
    t(f, 1, 2, 3)
    t(f, x=1)
    t(f, 1, blocking=1)
    t(f, False, 1)
    t(f, Bool())
    t(f, True, -2)
    t(f, True, 1e300)
    t(f, True, 'a')
    t(f, timeout=0.001)
    t(f, False)
`)
}

// TestOddArgsMarshalLoad checks marshal.load from objects whose read and
// readinto methods are not those of a file.
func TestOddArgsMarshalLoad(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import marshal, io
class File:
    def __init__(self, data, read=b'', n=None):
        self.f, self.r, self.n = io.BytesIO(data), read, n
    def read(self, n=-1):
        print('read', n)
        return self.r
    def readinto(self, b):
        print('readinto', type(b).__name__, len(b), b.readonly, b.format)
        n = self.f.readinto(b)
        return n if self.n is None else self.n
data = marshal.dumps([1, 'abc', b'x' * 10, 1.5, (2, None), 2**100])
t(marshal.load, File(data))
t(marshal.load, File(data, 'text'))
t(marshal.load, File(data, None))
t(marshal.load, File(data[:-3]))
t(marshal.load, File(b''))
for n in 0, 2, -1, 2**70, 'a', 1.5, None, Index(1), Index('a'):
    print(n if type(n) is not Index else 'Index')
    t(marshal.load, File(b'N', b'', n))
class ReadOnly:
    def __init__(self, data): self.f = io.BytesIO(data)
    def read(self, n): return self.f.read(n)
t(marshal.load, ReadOnly(data))
class Raises(File):
    def readinto(self, b): raise KeyError(5)
t(marshal.load, Raises(data))
t(marshal.load, 5)
f = io.BytesIO(data + data)
t(marshal.load, f)
t(marshal.load, f)
t(marshal.load, f)
`)
}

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

// TestOddArgsTypeDicts checks the entries that the slots of a type add to
// its dict: types made from a spec without tp_new have no __new__.
func TestOddArgsTypeDicts(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import io, _io, sqlite3
for c in _io._IOBase, io.IncrementalNewlineDecoder, sqlite3.Connection, sqlite3.Cursor, sqlite3.PrepareProtocol, io.BytesIO, sqlite3.Row:
    print(c, '__new__' in c.__dict__, c.__new__ is object.__new__)
    t(c.__new__, 5)
    t(c.__new__, int)
t(_io._IOBase)
t(_io._IOBase, 1)
t(sqlite3.PrepareProtocol, 1)
t(sqlite3.Connection)
t(sqlite3.Cursor)
N = type(None)
print(sorted(k for k in N.__dict__))
print(None.__eq__(None), None.__eq__(5), N.__eq__, N.__lt__(None, None), None.__ne__(5), None != 5, None == None)
t(N.__eq__, 5, None)
t(lambda: None < None)
`)
}

// TestDocsAndSignatures compares the documentation and the text signature
// of every built-in function, method, getset, member and type of the
// modules.
func TestDocsAndSignatures(t *testing.T) {
	checkSameAsCPython(t, `
import sys, importlib, types
FUNCS = (type(len), type(list.append), type(dict.__dict__['fromkeys']), type(object.__init__),
         type(int.__dict__['real']), type(types.FunctionType.__globals__))
# What orochi leaves out or documents otherwise.
SKIP = {'create_dynamic', 'exec_dynamic', 'enable_load_extension', 'load_extension', 'pthread_getcpuclockid'}
seen = set()
def one(name, o):
    print(name, type(o).__name__, repr(o.__doc__), repr(getattr(o, '__text_signature__', None)))
def ty(name, c):
    if c in seen or c.__flags__ & (1 << 9) and '__firstlineno__' in c.__dict__:
        return
    seen.add(c)
    one(name, c)
    print(c.__basicsize__, c.__itemsize__, c.__dictoffset__, name != '_csv.Error' and c.__weakrefoffset__ != 0, [b.__name__ for b in c.__mro__])
    for k, v in sorted(c.__dict__.items()):
        if isinstance(v, FUNCS) and k not in SKIP and (not k.startswith('__') or k in ('__reduce__', '__getstate__', '__setstate__', '__format__', '__sizeof__', '__class_getitem__')):
            one(name + '.' + k, v)
for m in '''_abc _ast _asyncio _bisect _blake2 _bz2 _codecs _codecs_jp _collections _contextvars _csv
_datetime _decimal _elementtree _functools _hashlib _heapq _imp _interpqueues _interpreters _io _json _lzma
_math_integer _md5 _multibytecodec _opcode _operator _pickle _posixshmem _queue _random _sha1 _sha2 _sha3
_signal _sre _stat _statistics _string _struct _suggestions _symtable _thread _tokenize _types _typing
_warnings _weakref array atexit binascii builtins cmath errno fcntl gc grp itertools marshal math mmap pwd
pyexpat resource select termios time unicodedata zlib types'''.split():
    mod = importlib.import_module(m)
    for k, v in sorted(vars(mod).items()):
        if k in SKIP:
            pass
        elif isinstance(v, type):
            ty(m + '.' + k, v)
        elif isinstance(v, FUNCS):
            one(m + '.' + k, v)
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

// TestOddArgsNames checks the names that C converts to UTF-8: those with a
// lone surrogate or a null character, and the empty one.
func TestOddArgsNames(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import _symtable, _socket, _imp
class C: pass
class D: pass
for s in '\ud800', 'a\ud800b', 'a\0b', '\0', '', '\xe9', 5:
    print(ascii(s))
    t(type, s, (), {})
    t(type, 'x', (), {'__doc__': s})
    t(type, 'x', (), {'__qualname__': s})
    t(setattr, C, '__name__', s)
    t(setattr, C, '__qualname__', s)
    t(setattr, C, '__doc__', s)
    t(_symtable.symtable, 'a', 'b', s)
    t(_symtable.symtable, 'a', s, 'exec')
    t(_socket.if_nametoindex, s)
    t(_imp._set_lazy_attributes, 5, s)
    t('a'.__add__, s)
    t('a'.partition, s)
    t('a'.__contains__, s)
t(_socket.if_nametoindex, 'no such')
print(ascii(C.__name__), ascii(type('', (), {})), ascii(type('', (), {}).__name__))
print(ascii(type('X', (), {'__doc__': 'a\0b'}).__doc__))
C.__name__ = ''
C.__qualname__ = 'Q.C'
t(type, 'E', (C, D, C), {})
t(type, 'E', (object, C, D), {})
t('a'.partition, C())
t('a'.split, C())
t('a'.removeprefix, C())
class M(type):
    __name__ = '\ud800'
class O(metaclass=M): pass
t(type, 'E', (object, O), {})
class Deep:
    class C: pass
for v in C(), Deep.C(), 5, b'':
    t('a'.partition, v)
    t('a'.rpartition, v)
    t('a'.split, v)
    t('a'.count, v)
    t('a'.find, v)
    t('a'.replace, v, 'b')
`)
}

// TestOddLiterals checks integer literals of many zeros, which have no
// limit, and the positions in the errors of escape sequences after
// characters that are not ASCII.
func TestOddLiterals(t *testing.T) {
	checkSameAsCPython(t, `
for s in ['0' * 5000, '0_0' * 3000, '0' * 5000 + 'j', '0x' + '0' * 5000, '0' * 5000 + '.', '1' + '0' * 5000, '1' * 4300, '1' * 4301, '0' * 4301 + 'e5']:
    try:
        print(eval(s, {}) == 0)
    except SyntaxError as e:
        print(e.msg, e.args[1][:3], e.args[1][4:])
for s in [r"'\N{€}'", r"'\N{BU逳LLET}\x41'", r"'€\N{abc}'", r"'€\x4'", r"'\€ \u12'", r"'\€'", r"f'€\x4'", r"b'\x4'", r"'\N{😀'", r"'\N{a'",
          r"'😀\U00110000'", r"'\N{😀}' '\x1'", r"t'\N{€}'", r"'\\€\x1'", r"'\n€\n\N'", r"f'€\{1}\x'", r"f'€\N{5}'", r"'\x€'", r"'\u1€€'",
          r"'a\€\€\\€\\\x'", "'''\n€\n\\x1'''"]:
    print(ascii(s))
    try:
        print(ascii(eval(s, {})))
    except SyntaxError as e:
        print(e.msg, e.args[1][:3], e.args[1][4:])
`)
}

// TestCompileTreeStarHandlerWithoutType compiles trees whose except*
// handlers have no type, which the parser never makes.
func TestCompileTreeStarHandlerWithoutType(t *testing.T) {
	checkSameAsCPython(t, `
import ast
for s in ['try: pass\nexcept* A: pass', 'try: pass\nexcept* A as e: pass', 'try: pass\nexcept* A: pass\nexcept* B: pass',
          'try: pass\nexcept* B: pass\nexcept* A: pass', 'try: pass\nexcept* A as e: x\nexcept* B as e:\n  y\nelse: z\nfinally: q',
          'def f():\n try: pass\n except* A: x=1\n finally: y', 'while 1:\n try: pass\n except* A:\n  print(5)\n', 'try: pass\nexcept* A: 1 = 2',
          'try: pass\nexcept A: pass\nexcept B: pass', 'try: pass\nexcept B: pass\nexcept A as e: pass']:
    try:
        t = ast.parse(s)
        for n in ast.walk(t):
            if isinstance(n, ast.ExceptHandler) and n.type.id == 'A':
                n.type = None
        compile(t, 'f', 'exec')
        print('ok')
    except Exception as e:
        print(type(e), e)
`)
}

// TestDatetimeStrftimeFlags checks the conversions of the year after a
// flag that the C library takes with the percent sign that follows.
func TestDatetimeStrftimeFlags(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the strftime of orochi is the one of macOS")
	}
	checkSameAsCPython(t, `
import datetime
d = datetime.datetime(137, 5, 6)
for f in ['%Y', '%-%Y', '%-Y', '%-%Yd', '%_%Y', '%0%Y', '%E%Y', '%O%Y', '%-%f', '%-%z', '%-%:z', '%:%Y', '%-d%Y', '%-%-%Y', '%-', '%', '%E',
          '%-%d', '%-%F', '%-%C', '%5%Y', '%-%G', '%G', '%F', '%C', '%C%%', '%_Y', '%_C', '%_F']:
    for x in d, d.replace(year=2020), d.replace(year=1, month=1, day=1), d.replace(year=999, month=12, day=31), datetime.date(99, 1, 1):
        try:
            print(repr(f), x.year, repr(x.strftime(f)), end=' ')
        except Exception as e:
            print(repr(f), type(e).__name__, e, end=' ')
    print()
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

// TestZlibLargeBufsize gives sizes of the output buffer beyond the output,
// and outputs beyond the first block of the buffer.
func TestZlibLargeBufsize(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import zlib
data = b'0123456789abcdef' * (20 << 16)
c = zlib.compress(data)
s = zlib.compress(b'abc' * 100)
for n in 0, 1, 100, 1 << 20, (1 << 24) - 1, 1 << 24, (1 << 24) + 1, len(data) - 1, len(data), len(data) + 1, 1 << 31, 1 << 32:
    print(n)
    if n > 1000: print(zlib.decompress(c, 15, n) == data)
    t(zlib.decompress, s, 15, n)
    t(zlib.decompress, s[:-1], 15, n)
    t(zlib.decompress, b'abc', 15, n)
    d = zlib.decompressobj()
    d.decompress(s, 5)
    t(d.flush, n)
    if n > 1000:
        d = zlib.decompressobj()
        x = d.decompress(c, 5)
        print(x + d.flush(n) == data, d.eof)
for n in 1 << 62, (1 << 63) - 34, (1 << 63) - 33, (1 << 63) - 32, (1 << 63) - 1, 1 << 63, -1:
    t(zlib.decompress, s, 15, n)
    d = zlib.decompressobj()
    d.decompress(s, 5)
    t(d.flush, n)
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

// TestCompileErrorPositions compares the errors of the compiler, with their
// positions, and which one of several is raised.
func TestCompileErrorPositions(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
import ast, symtable
S = '''async def f():
    yield
    return (
      1)
~a, *b, *c = d
~x = 1; [a, *b,
    *c] = d
~def f():
    try: pass
    except* E:
        return 1
~def f():
    try: pass
    except* E:
        return (
          1)
~def f():
    try: pass
    except* E:
        return x
~def f():
    try: pass
    except* E:
        return
~for x in y:
    try: pass
    except* E:
        break
~return 1
~try: pass
except: pass
except E: pass
~f(a=1, b=2,
  a=3)
~match x:
    case [*a, 1,
          *b]: pass
~from __future__ import nosuch
~from __future__ import braces
~from __future__ import annotations, (x)
~if 1:
    from __future__ import nosuch
~x
from __future__ import (annotations, braces)
~from __future__ import annotations
from __future__ import a
~from __future__ import nosuch
1 +
~from __future__ import *
~from __future__ import `+"\u00e9"+`xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
~from .__future__ import x
'''.split('~')
for s in S:
    print(s)
    for f in ((lambda: ast.dump(ast.parse(s))), (lambda: compile(s, 'f', 'exec').co_name), (lambda: compile(ast.parse(s), 'f', 'exec').co_name),
              (lambda: symtable.symtable(s, 'f', 'exec').get_name()), (lambda: exec(s))):
        try: print(f())
        except SyntaxError as e: print(e.args, e.filename, e.lineno, e.offset, e.end_lineno, e.end_offset, e.text)
        except Exception as e: print(repr(e))
`)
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
// all of them but the staticmethod.
func TestObjectsThatHoldThemselves(t *testing.T) {
	stdout, stderr, _ := runOrochi(`
import functools, io, types
def t(f, *args):
    try: print(f(*args))
    except RecursionError as e: print('RecursionError')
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
	want := strings.Repeat("RecursionError\n", 15) + "end\n"
	if stdout != want || stderr != "" {
		t.Errorf("got:\n%s%s", stdout, stderr)
	}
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
t(getattr, type('', (E,), {}), 'g')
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
for e in '''(N\n or N) and N@(N\n or N) and (\nN)@(N\n and N) or (\nN)@N or (N\n and N) or (\nN or N)@N\n or (N\n or (N\n or N)\n or N)\n or N@N\n and (N\n and (N\n and N)\n and N)\n and N@((N\n and N)\n or N)\n and (N\n or N)@(N\n or (N\n and (N\n or N)))\n and N@((N\n or 1)\n and (0\n or N))\n or N@(N\n and N\n and ()) or (\nN)@N\n and ('x'\n and N)\n and N@N\n or (none\n or N) or (0 or 1)\n or N@(N\n and (0\n and N))\n or N@(N\n and (5\n or N))\n and N@(N\n or not N)\n and N@(N\n or (N if N else N))\n and N'''.split('@'):
    p = e.split('N'); m = len(p) - 1
    s = p[0] + ''.join('v%d' % i + x for i, x in enumerate(p[1:])).replace('none', 'None')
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

// TestLoadCertChainFilename checks that the error of load_cert_chain has the
// name of a missing file as os.fsdecode gives it.
func TestLoadCertChainFilename(t *testing.T) {
	checkSameAsCPython(t, `
import ssl
c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
for name in b'no\xff\xfe', 'no\udcff', 'no\xe9', b'nofile', 'nofile':
    try:
        c.load_cert_chain(name)
    except OSError as e:
        print(type(e).__name__, ascii(str(e)), ascii(e.filename), e.errno)
`)
}
