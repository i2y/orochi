package vm

import "testing"

// TestHeapTypesOfSpecs compares the types that CPython makes from specs,
// which orochi keeps as static types: what Python code sees of a heap type.
func TestHeapTypesOfSpecs(t *testing.T) {
	checkSameAsCPython(t, heapTypesPrelude+`
import _collections, functools, itertools, operator, _random, _struct, zlib, bz2, _lzma, array, re, _io, _md5
import _thread, _csv, _pickle, _queue, unicodedata, _socket, _hashlib, _elementtree, pyexpat, _symtable, _tokenize
import _ssl, _sqlite3, datetime, _decimal, mmap, select, _operator
for t in (_collections.deque, _collections.defaultdict, functools.partial, type(functools.lru_cache(int)), itertools.chain,
          itertools.count, operator.itemgetter, _random.Random, _struct.Struct, zlib._ZlibDecompressor,
          bz2.BZ2Compressor, _lzma.LZMADecompressor, array.array, re.Pattern, re.Match, _io.BytesIO, _io.FileIO,
          _io.TextIOWrapper, _io._IOBase, _md5.MD5Type, _thread.RLock, _thread.LockType, _thread._local, _csv.Dialect, _csv.Reader,
          _pickle.Pickler, _queue.SimpleQueue, unicodedata.UCD, _socket.socket, _hashlib.HASH,
          _elementtree.Element, pyexpat.XMLParserType, _tokenize.TokenizerIter, _ssl._SSLContext, _ssl.SSLError,
          _sqlite3.Cursor, _sqlite3.Row, _decimal.Decimal, _decimal.Context, mmap.mmap):
    describe(t)
`)
}

// TestStaticTypesStayStatic compares types that CPython has as static types.
func TestStaticTypesStayStatic(t *testing.T) {
	checkSameAsCPython(t, heapTypesPrelude+`
import types, collections, datetime, _contextvars, weakref
for t in (int, dict, type(None), types.FunctionType, types.ModuleType, types.CodeType, collections.OrderedDict,
          datetime.date, _contextvars.Context, weakref.ref, types.GeneratorType, super, OSError):
    describe(t)
`)
}

// TestMutableHeapTypes compares the types whose specs have no
// Py_TPFLAGS_IMMUTABLETYPE: Python code can set their attributes, which
// their instances and subclasses see.
func TestMutableHeapTypes(t *testing.T) {
	checkSameAsCPython(t, heapTypesPrelude+`
import ast, _json, _csv, abc, _asyncio, select, typing
types = [ast.AST, _json.make_scanner, _json.make_encoder, _csv.Error, type(abc.ABC._abc_impl)]
if hasattr(select, 'kqueue'):
    types += [select.kqueue, select.kevent]
for t in types:
    describe(t)
ast.AST.x = 5
print(ast.Name.x, ast.parse('a').x, ast.parse('a').body[0].x)
ast.AST.__str__ = lambda self: 'AST!'
print(str(ast.Name('a')), str(ast.Load()))
del ast.AST.x, ast.AST.__str__
show('gone', lambda: ast.Name.x)
class N(ast.AST):
    _fields = ('a', 'b')
n = N(1, b=2)
print(n.a, n.b, N.__mro__, isinstance(n, ast.AST), issubclass(ast.Name, ast.AST))
if hasattr(select, 'kevent'):
    select.kevent.x = 1
    print(select.kevent(1).x, select.kevent(1) == select.kevent(1), select.kevent(1) < select.kevent(2))
    show('subclass', lambda: type('K', (select.kqueue,), {}))
    k = select.kqueue(); print(k.closed, k.close(), k.closed)
try:
    raise _csv.Error('a', 1)
except Exception as e:
    print(repr(e), e.args)
import weakref
show('weakref', lambda: weakref.ref(_csv.Error()))
`)
}

// TestHeapTypesPerInterpreter checks that what one interpreter sets on a
// heap type of a module another does not see.
func TestHeapTypesPerInterpreter(t *testing.T) {
	checkSameAsCPython(t, heapTypesPrelude+`
import _interpreters, ast, _json, abc
i = _interpreters.create()
ast.AST.x = 'main'
_json.make_scanner.x = 'main'
code = '''
import ast, _json, abc, gc
print(hasattr(ast.AST, 'x'), hasattr(_json.make_scanner, 'x'), hasattr(type(abc.ABC._abc_impl), 'x'))
ast.AST.x = 'other'
_json.make_encoder.x = 'other'
type(abc.ABC._abc_impl).x = 'other'
class A(abc.ABC): pass
A.register(int)
print(isinstance(1, A), isinstance('', A), ast.dump(ast.parse('a + 1')), ast.Name.x, flush=True)
'''
_interpreters.exec(i, code)
print(ast.Name.x, _json.make_scanner.x, hasattr(_json.make_encoder, 'x'), hasattr(type(abc.ABC._abc_impl), 'x'))
_interpreters.destroy(i)
class A(abc.ABC): pass
A.register(str)
print(isinstance(1, A), isinstance('', A), ast.dump(ast.parse('b')))
`)
}

// TestNoneClassPattern compares class patterns of the types of the
// singletons: only some types match themselves by position.
func TestNoneClassPattern(t *testing.T) {
	checkSameAsCPython(t, heapTypesPrelude+`
for x in (None, ..., NotImplemented, 1, 'a', b'a', [1], {1}, 1.5, True, 1j, range(1)):
    T = type(x)
    def m():
        match x:
            case T(y): return ('match', y)
            case _: return 'no'
    show(T.__name__, m)
show('None == 1', lambda: type(None).__eq__(None, 1))
show('None == None', lambda: type(None).__eq__(None, None))
show('None < None', lambda: type(None).__lt__(None, None))
`)
}

// TestHeapTypesWithoutName compares two such types that no module names:
// object.__subclasses__() finds them.
func TestHeapTypesWithoutName(t *testing.T) {
	checkSameAsCPython(t, heapTypesPrelude+`
import _thread, functools
_thread._local(), functools.lru_cache(int)
for t in sorted((t for t in object.__subclasses__() if t.__name__ in ('_localdummy', '_lru_list_elem')), key=repr):
    describe(t)
`)
}

// TestSelectModuleTwice compares the types of two module objects of select,
// which each has its own of, as in CPython: the first go on working after the
// second import.
func TestSelectModuleTwice(t *testing.T) {
	checkSameAsCPython(t, heapTypesPrelude+`
import os, sys, select as first
del sys.modules['select']
import select as second
r, w = os.pipe()
os.write(w, b'x')
if hasattr(first, 'kqueue'):
    print(first.kqueue is second.kqueue, first.kevent is second.kevent)
    for m, other in (first, second), (second, first):
        k = m.kqueue()
        show('kevent', lambda: len(k.control([m.kevent(r)], 1, 0)))
        show('kevent of the other module', lambda: k.control([other.kevent(r)], 1, 0))
        show('the events', lambda: type(k.control(None, 1, 0)[0]) is m.kevent)
        show('eq', lambda: (m.kevent(1) == m.kevent(1), m.kevent(1) == other.kevent(1)))
        show('lt', lambda: m.kevent(1) < m.kevent(2))
        show('lt of the other module', lambda: m.kevent(1) < other.kevent(2))
        n = m.kqueue.fromfd(os.dup(k.fileno()))
        print(type(n) is m.kqueue, k.closed, k.close(), k.closed, n.close())
        os.write(w, b'x')
if hasattr(first, 'epoll'):
    for m in first, second:
        with m.epoll() as e:
            e.register(r, m.EPOLLIN)
            print(e.poll(0) == [(r, m.EPOLLIN)], e.closed)
        print(e.closed)
for m in first, second:
    if hasattr(m, 'poll'):
        p = m.poll()
        p.register(r, m.POLLIN)
        print(p.poll(0) == [(r, m.POLLIN)])
`)
}
