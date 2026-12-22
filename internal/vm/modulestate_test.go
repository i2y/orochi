package vm

import (
	"strings"
	"testing"
)

// moduleStatePrelude has the builtin modules whose classes of exceptions
// are made when something needs them first, the import of the module or a
// method of a type that is reachable without it, and refuse, which lets the
// making of every class fail.
const moduleStatePrelude = `
import _imp, gc, sys
from importlib.machinery import BuiltinImporter
modules = ('_queue', '_struct', 'zlib', '_lzma', '_zstd', 'pyexpat', '_pickle', '_socket', '_elementtree', '_sqlite3', '_decimal',
    '_csv', '_datetime')
modules = [m for m in modules if m in sys.builtin_module_names]
def load(name):
    return _imp.create_builtin(BuiltinImporter.find_spec(name))
def outcome(f, *args):
    try:
        r = f(*args)
    except BaseException as e:
        return type(e).__name__
    return 'ok' if r is None or type(r).__name__ == 'module' else r
types = {}
def collect(c):
    for s in type.__subclasses__(c):
        name = s.__module__ + '.' + s.__name__
        if name not in types:
            types[name] = s
            collect(s)
collect(object)
namespace = gc.get_referents(object.__dict__)[0]
init_subclass = namespace['__init_subclass__']
def refuse(on):
    def __init_subclass__(cls):
        raise ZeroDivisionError
    namespace['__init_subclass__'] = classmethod(__init_subclass__) if on else init_subclass
`

// TestModuleStateRefusedClass: when the classes of a builtin module cannot
// be made, its import fails with the exception that making them raised, and
// works when they can be made again.
func TestModuleStateRefusedClass(t *testing.T) {
	stdout, stderr := runOrochiInChild(t, 0, moduleStatePrelude+`
refuse(True)
first = [outcome(load, m) for m in modules]
second = [outcome(load, m) for m in modules]
refuse(False)
# The class of _csv is made from a spec, which need not call __init_subclass__.
print(first == second, [m for m, o in zip(modules, first) if o == 'ZeroDivisionError' and m != '_csv'])
print({m: o for m, o in zip(modules, first) if o not in ('ZeroDivisionError', 'ok')})
print({outcome(load, m) for m in modules})
import zlib, struct, decimal
try: zlib.decompress(b'x')
except zlib.error as e: print(zlib.error.__module__, e)
try: struct.unpack('i', b'')
except struct.error as e: print(e)
print(decimal.Decimal(1) / 3)
`)
	want := `True ['_queue', '_struct', 'zlib', '_lzma', '_zstd', 'pyexpat', '_pickle', '_socket', '_elementtree', '_sqlite3', '_decimal']
{}
{'ok'}
zlib Error -5 while decompressing data: incomplete or truncated stream
unpack requires a buffer of 4 bytes
0.3333333333333333333333333333
`
	if PY_MINOR_VERSION < 15 {
		want = strings.Replace(want, " '_zstd',", "", 1)
	}
	if stdout != want || stderr != "" {
		t.Errorf("stdout differs:\n%s\nstderr:\n%.2000s", lineDiff(stdout, want), stderr)
	}
}

// moduleStateCalls has calls of the types that moduleStatePrelude finds.
const moduleStateCalls = `
class File:
    def write(self, b): return len(b)
    def read(self, n=-1): return b''
    def readline(self): return b''
calls = []
def call(name, f):
    if name in types: calls.append((name, lambda: f(types[name])))
call('_queue.SimpleQueue', lambda c: c().get(False))
call('_struct.Struct', lambda c: c('i').unpack(b''))
call('_struct.Struct', lambda c: c('i').pack('x'))
call('_struct.Struct', lambda c: list(c('b').iter_unpack(b'ab')))
call('_struct.Struct', lambda c: c('b').unpack_from(b''))
call('_struct.Struct', lambda c: c('b').pack_into(bytearray(), 0, 1))
call('_struct.Struct', lambda c: c('?!'))
call('zlib._ZlibDecompressor', lambda c: c().decompress(b'yy'))
call('_lzma.LZMACompressor', lambda c: c().compress(b'x')[:6])
call('_lzma.LZMADecompressor', lambda c: c().decompress(b'x' * 100))
call('compression.zstd.ZstdDecompressor', lambda c: c().decompress(b'x' * 100))
call('_pickle.Pickler', lambda c: c(File()).dump(1))
call('_pickle.Unpickler', lambda c: c(File()).load())
call('_pickle.Unpickler', lambda c: c(File()).find_class('sys', 'path') is sys.path)
element = 'xml.etree.ElementTree.Element'
call(element, lambda c: c('a').find('b'))
call(element, lambda c: c('a').find('./b'))
call(element, lambda c: c('a').findall('./b'))
call(element, lambda c: c('a').findtext('./b', 'no'))
call(element, lambda c: list(c('a').iterfind('b')))
call(element, lambda c: len(list(c('a').iter())))
call(element, lambda c: list(c('a').itertext()))
call(element, lambda c: c('a').__setstate__({'tag': 'b', 'attrib': {}, '_children': []}))
call(element, lambda c: c('a').__deepcopy__({}).tag)
call('xml.etree.ElementTree.TreeBuilder', lambda c: c().start('a', {}).tag)
call('xml.etree.ElementTree.XMLParser', lambda c: c().feed('<a/>'))
call('xml.etree.ElementTree.XMLParser', lambda c: c().feed('</a>'))
call('sqlite3.Connection', lambda c: c.__new__(c).close())
call('sqlite3.Connection', lambda c: c.__new__(c).cursor())
call('sqlite3.Connection', lambda c: c(':memory:').execute('select 2').fetchall())
call('sqlite3.Cursor', lambda c: c.__new__(c).close())
call('sqlite3.Cursor', lambda c: c.__new__(c).execute(''))
call('sqlite3.Row', lambda c: c(1, 2))
call('decimal.Context', lambda c: c(prec=5).divide(1, 3).as_tuple().digits)
call('decimal.Decimal', lambda c: str(c('1.5') + 1))
call('decimal.Decimal', lambda c: c('sNaN') + 1)
call('decimal.Decimal', lambda c: str(c.from_float(1.5)))
call('decimal.Decimal', lambda c: c('1.5').as_tuple().exponent)
`

// TestModuleStateTypesBeforeImport: the types of the modules are reachable
// before an import. Their methods fail with the exception that making the
// classes of the module raised, and work when they can be made.
func TestModuleStateTypesBeforeImport(t *testing.T) {
	stdout, stderr := runOrochiInChild(t, 0, moduleStatePrelude+moduleStateCalls+`
print([m for m in modules if m in sys.modules])
refuse(True)
print({(n, o) for n, o in [(n, outcome(f)) for n, f in calls] if o != 'ZeroDivisionError'})
refuse(False)
for n, f in calls: print(n, outcome(f))
if '_lsprof.Profiler' in types: print(types['_lsprof.Profiler']().getstats())
`)
	want := `[]
set()
_queue.SimpleQueue Empty
_struct.Struct error
_struct.Struct error
_struct.Struct [(97,), (98,)]
_struct.Struct error
_struct.Struct error
_struct.Struct error
zlib._ZlibDecompressor error
_lzma.LZMACompressor b'\xfd7zXZ\x00'
_lzma.LZMADecompressor LZMAError
compression.zstd.ZstdDecompressor ZstdError
_pickle.Pickler ok
_pickle.Unpickler EOFError
_pickle.Unpickler True
xml.etree.ElementTree.Element ok
xml.etree.ElementTree.Element ok
xml.etree.ElementTree.Element []
xml.etree.ElementTree.Element no
xml.etree.ElementTree.Element []
xml.etree.ElementTree.Element 1
xml.etree.ElementTree.Element []
xml.etree.ElementTree.Element ok
xml.etree.ElementTree.Element a
xml.etree.ElementTree.TreeBuilder a
xml.etree.ElementTree.XMLParser ok
xml.etree.ElementTree.XMLParser ParseError
sqlite3.Connection ProgrammingError
sqlite3.Connection ProgrammingError
sqlite3.Connection [(2,)]
sqlite3.Cursor ProgrammingError
sqlite3.Cursor ProgrammingError
sqlite3.Row TypeError
decimal.Context (3, 3, 3, 3, 3)
decimal.Decimal 2.5
decimal.Decimal InvalidOperation
decimal.Decimal 1.5
decimal.Decimal -1
[]
`
	if PY_MINOR_VERSION < 15 {
		want = strings.Replace(want, "compression.zstd.ZstdDecompressor ZstdError\n", "", 1)
		want = strings.TrimSuffix(want, "[]\n")
	}
	if stdout != want || stderr != "" {
		t.Errorf("stdout differs:\n%s\nstderr:\n%.2000s", lineDiff(stdout, want), stderr)
	}
}

// TestModuleStateRecursionLimit imports each module for the first time near
// the limit of the recursion: it fails with a RecursionError until there is
// room.
func TestModuleStateRecursionLimit(t *testing.T) {
	stdout, stderr := runOrochiInChild(t, 0, moduleStatePrelude+`
sys.setrecursionlimit(1000000)
class Deep:
    def __index__(self):
        # Each int() is a recursing call; the attempts run from the deepest one on.
        try:
            return int(self)
        except RecursionError:
            pass
        if seen[-1:] != ['ok'] and len(seen) < 1000:
            seen.append(outcome(load, name))
        raise RecursionError
for name in modules:
    seen = []
    end = outcome(int, Deep())
    if (end, seen[-1], set(seen) - {'RecursionError'}) != ('RecursionError', 'ok', {'ok'}): print(name, end, seen[-1], set(seen))
print(len(modules) > 11)
`)
	if stdout != "True\n" || stderr != "" {
		t.Errorf("got:\n%s%.2000s", stdout, stderr)
	}
}
