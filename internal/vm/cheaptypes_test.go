package vm

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestCHeapTypes compares what Python code sees of the types that are heap
// types in C and static types here (specSlots): Py_TPFLAGS_HEAPTYPE in
// __flags__, the names in their dicts, __module__ of their instances,
// __annotations__ and __annotate__, __sizeof__ and gc.is_tracked.
// socket.sendmsg_afalg of Linux is left out: orochi does not have it.
func TestCHeapTypes(t *testing.T) {
	checkSameAsCPython(t, `
import _blake2, _bz2, _csv, _elementtree, _hashlib, _hmac, _io, _lzma, _md5, _multibytecodec, _multiprocessing
import _pickle, _queue, _random, _sha1, _sha2, _sha3, _socket, _sqlite3, _ssl, _struct, _thread, _datetime
import array, collections, functools, itertools, mmap, operator, os, pyexpat, re, unicodedata, zlib
import gc, io, sys, warnings

def attribute(o, name):
    try:
        return repr(getattr(o, name))
    except AttributeError as e:
        return str(e)

seen = []
for m in (_blake2, _bz2, _csv, _elementtree, _hashlib, _hmac, _io, _lzma, _md5, _multibytecodec, _multiprocessing,
          _pickle, _queue, _random, _sha1, _sha2, _sha3, _socket, _sqlite3, _ssl, _struct, _thread, _datetime,
          array, collections, functools, itertools, mmap, operator, pyexpat, unicodedata, zlib):
    for n, t in sorted(vars(m).items()):
        if isinstance(t, type) and t.__flags__ & 256 and t not in seen:
            seen.append(t)
seen += [type(array.array('b').__iter__()), type(iter(collections.deque())), type(reversed(collections.deque())),
         type(functools.cmp_to_key(len)), type(functools.lru_cache(len)), type(itertools.tee('')[0]),
         re.Pattern, re.Match, type(re.compile('a').scanner('')), os.DirEntry, type(os.scandir('.')),
         type(unicodedata.ucd_3_2_0), type(zlib.compressobj()), type(zlib.decompressobj()),
         type(_struct.iter_unpack('b', b'a')), int, list, dict, type, type(None), types_function := type(attribute)]
seen.sort(key=lambda t: (t.__module__, t.__qualname__))
for t in seen:
    print(t.__module__, t.__qualname__, t.__flags__ >> 9 & 1, t.__flags__ >> 1 & 1, gc.is_tracked(t), type.__sizeof__(t))
    if t.__qualname__ not in ('code', 'NoneType', 'Connection', 'ScandirIterator', 'TextIOWrapper'):
        print(sorted(n for n in vars(t) if n != 'sendmsg_afalg'))
    print(repr(vars(t).get('__module__')), attribute(t, '__annotations__'), attribute(t, '__annotate__'))
    print([n for n in ('__annotations_cache__', '__annotate_func__') if n in vars(t)])
    for name, value in ('__annotations__', {}), ('__annotate__', None), ('__module__', 'x'), ('x', 1):
        try:
            setattr(t, name, value)
        except TypeError as e:
            print(e)

for o in (io.BytesIO(), zlib.compressobj(), _random.Random(), array.array('b'), collections.deque(), itertools.count(),
          functools.partial(len), re.compile('a'), re.match('a', 'a'), operator.itemgetter(1), _thread.allocate_lock(),
          _queue.SimpleQueue(), collections.defaultdict(), _struct.Struct('b'), sys.stdout, [], 1, 'a', {}):
    print(type(o).__name__, attribute(o, '__module__'))
class D(collections.deque): pass
class S(_struct.Struct): __module__ = 'elsewhere'
print(D().__module__, S('b').__module__)
`)
}

// TestCHeapTypeCopyreg pickles instances of subclasses of such types with
// each protocol. With the protocols 0 and 1 copyreg looks for the first base
// that is not a heap type or has a __new__ of its own.
func TestCHeapTypeCopyreg(t *testing.T) {
	checkSameAsCPython(t, `
import copyreg, io, pickle, queue, random, sqlite3, struct, _queue, _struct, zlib, codecs, collections

def reduce(label, o):
    for proto in range(6):
        try:
            print(label, proto, str(o.__reduce_ex__(proto)).split(' at 0x')[0])
        except Exception as e:
            print(label, proto, type(e).__name__, e)

class State:
    def __getstate__(self): return 'state'
class A(State, io.BufferedReader): pass
class B(State, io.IOBase): pass
class C(State, io.RawIOBase): pass
class T(State, io.TextIOWrapper): pass
class N(State, io.IncrementalNewlineDecoder): pass
class Q(State, _queue.SimpleQueue): pass
class Cursor(State, sqlite3.Cursor): pass
class Connection(State, sqlite3.Connection): pass
class Deque(State, collections.deque): pass
class Exc(State, __import__('ssl').SSLError): pass
connection = Connection(':memory:')
reduce('A', A(io.BytesIO(b'data')))
reduce('B', B())
reduce('C', C())
reduce('T', T(io.BytesIO()))
reduce('N', N(None, True))
reduce('Q', Q())
reduce('Cursor', Cursor(connection))
reduce('Connection', connection)
reduce('Deque', Deque([1, 2]))
reduce('Exc', Exc(1, 'text'))
reduce('BytesIO', io.BytesIO(b'a'))
reduce('BufferedReader', io.BufferedReader(io.BytesIO()))
connection.close()

class R(io.BufferedReader):
    def __init__(self, raw, tag):
        super().__init__(raw)
        self.tag = tag
    def __getstate__(self):
        return self.tag, self.raw.getvalue()
    def __setstate__(self, state):
        tag, value = state
        self.__init__(io.BytesIO(value), tag)
for proto in range(6):
    r = pickle.loads(pickle.dumps(R(io.BytesIO(b'data'), 'ham'), proto))
    print(r.raw.getvalue(), r.tag, r.read())

# __new__ is that of the base for the types without one of their own.
for t in io.IOBase, io.IncrementalNewlineDecoder, sqlite3.Cursor, sqlite3.Connection, io.BufferedReader:
    print(t.__name__, t.__new__.__self__, '__new__' in vars(t), type(object.__new__(t)) is t)
class Own(sqlite3.Cursor):
    def __new__(cls, *args):
        return super().__new__(cls, *args)
connection = sqlite3.connect(':memory:')
print(Own(connection).execute('select 1').fetchone())
for t in sqlite3.Cursor, sqlite3.Connection:
    o = t.__new__(t)
    for f in 'close', 'commit', 'execute':
        try:
            print(getattr(o, f)())
        except (AttributeError, TypeError, sqlite3.Error) as e:
            print(type(e).__name__, e)
connection.close()
`)
}

// TestCHeapTypeAnnotationsShareNothing checks that reading __annotations__
// and __annotate__ of such types, which keeps the results in the dict of the
// interpreter, changes nothing that the interpreters share: the types keep
// their version tags.
func TestCHeapTypeAnnotationsShareNothing(t *testing.T) {
	const src = `
import array, collections, functools, io, itertools, re, zlib
for t in (array.array, collections.deque, functools.partial, io.IOBase, io.BytesIO, io.TextIOWrapper, itertools.count,
          re.Pattern, type(zlib.compressobj())):
    assert t.__annotations__ == {} and t.__annotate__ is None and t.__annotations__ is t.__annotations__
`
	if os.Getenv("OROCHI_C_HEAP_TYPE_CHILD") != "" {
		initStaticTypes()
		before := sharedStateSnapshot()
		if err := runIsolatedProgram(src); err != nil {
			t.Fatal(err)
		}
		for _, d := range diffSharedState(before, sharedStateSnapshot()) {
			t.Errorf("changed shared state: %s", d)
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCHeapTypeAnnotationsShareNothing$", "-test.v")
	cmd.Env = append(os.Environ(), "OROCHI_C_HEAP_TYPE_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: TestCHeapTypeAnnotationsShareNothing") {
		t.Fatalf("child: %v\n%s", err, out)
	}
}
