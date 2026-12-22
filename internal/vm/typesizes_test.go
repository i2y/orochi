package vm

import "testing"

// TestTypeSizes compares __basicsize__, __itemsize__, __dictoffset__ and
// __weakrefoffset__ of the types of the C modules, which are the sizes of
// CPython's structs, not of orochi's.
func TestTypeSizes(t *testing.T) {
	checkSameAsCPython(t, `
import warnings
warnings.simplefilter('ignore')
import _asyncio, _elementtree, _io, _multibytecodec, _codecs_jp, _multiprocessing, _pickle, _queue
import _random, _sqlite3, _ssl, _struct, _symtable, array, codecs, datetime, io, mmap, pyexpat, select, sys, types, zlib
import _bz2, _lzma, _hashlib, _csv, _blake2, _md5, _sha1, _sha2, _sha3, _hmac, _socket, _thread, unicodedata

def show(t):
    print(t.__module__, t.__qualname__, t.__basicsize__, t.__itemsize__, t.__dictoffset__, t.__weakrefoffset__)

codec = _codecs_jp.getcodec('euc_jp')
class IE(_multibytecodec.MultibyteIncrementalEncoder): codec = codec
class ID(_multibytecodec.MultibyteIncrementalDecoder): codec = codec
async def agen(): yield
p, u = _pickle.Pickler(io.BytesIO()), _pickle.Unpickler(io.BytesIO())
for t in [_asyncio.Future, _asyncio.Task, type(codec), _multibytecodec.MultibyteIncrementalEncoder,
          _multibytecodec.MultibyteIncrementalDecoder, _multibytecodec.MultibyteStreamReader,
          _multibytecodec.MultibyteStreamWriter, _multiprocessing.SemLock, _pickle.Pickler, _pickle.Unpickler,
          type(p.memo), type(u.memo), _pickle.PickleBuffer, _queue.SimpleQueue, _random.Random,
          _sqlite3.Connection, _sqlite3.Cursor, _sqlite3.Row, _sqlite3.Blob, _ssl._SSLContext, _ssl._SSLSocket,
          _ssl.MemoryBIO, _ssl.SSLSession, _ssl.Certificate, _struct.Struct,
          type(_symtable.symtable('1', 'x', 'exec')), array.array, type(iter(array.array('b'))),
          type(datetime.date.today().isocalendar()), datetime.date, datetime.time, datetime.datetime,
          datetime.timedelta, datetime.timezone, mmap.mmap, pyexpat.XMLParserType, types.FunctionType,
          types.ModuleType, type(agen().athrow(ValueError)), type(agen().asend(None)), _elementtree.Element,
          _elementtree.TreeBuilder, _elementtree.XMLParser, type(iter(_elementtree.Element('a').iter())),
          _bz2.BZ2Compressor, _bz2.BZ2Decompressor, _lzma.LZMACompressor, _lzma.LZMADecompressor,
          type(zlib.compressobj()), type(zlib.decompressobj()), _hashlib.HASH, _hashlib.HMAC, _csv.Dialect,
          _blake2.blake2b, _blake2.blake2s, _md5.MD5Type, _sha1.SHA1Type, _sha2.SHA224Type, _sha2.SHA512Type,
          _sha3.sha3_224, _hmac.HMAC, _socket.socket, _thread.LockType, _thread.RLock, unicodedata.UCD,
          _io.FileIO, _io.BytesIO, _io.StringIO, _io.BufferedReader, _io.BufferedWriter, _io.BufferedRandom,
          _io.BufferedRWPair, _io.TextIOWrapper, _io.IncrementalNewlineDecoder]:
    show(t)
class M(types.ModuleType): pass
class M2(types.ModuleType): __slots__ = ('a',)
class Q(_queue.SimpleQueue): pass
class F(_asyncio.Future): __slots__ = ('b',)
for t in M, M2, Q, F:
    show(t)
import weakref
m = types.ModuleType('m')
m.__class__ = M
m2 = _queue.SimpleQueue()
print(type(m), weakref.ref(m)() is m, type(weakref.ref(m2)()))
q = Q(); q.x = 1
print(weakref.ref(q)() is q, vars(q), sys.getsizeof(m) - sys.getsizeof(types.ModuleType('x')))
`)
}

// TestPickleSizeof compares __sizeof__ of the picklers and unpicklers, which
// counts their buffers and memos.
func TestPickleSizeof(t *testing.T) {
	checkSameAsCPython(t, `
import _pickle, io, pickle
for proto in range(6):
    p = _pickle.Pickler(io.BytesIO(), proto)
    print(proto, object.__sizeof__(p), p.__sizeof__(), end=' ')
    for i in range(200):
        p.dump(chr(i + 300) * 10)
        if i in (0, 5, 40, 199): print(p.__sizeof__(), end=' ')
    p.dump(b'x' * 100000)
    print(p.__sizeof__(), end=' ')
    p.clear_memo()
    print(p.__sizeof__())
    class Failing:
        def __reduce__(self): 1/0
    try: p.dump(['x' * 5000, Failing()])
    except ZeroDivisionError: print(p.__sizeof__())
def nested(deep):
    data = 0
    for i in range(deep):
        data = [data, data]
    return data
for data in 0, 'a', 'a\0b', 1.5, 2**100, [0] * 100, [chr(i) for i in range(300)], nested(1), nested(20), nested(50), nested(100), len, {'a': (1, 2, 3)}:
    for proto in range(6):
        for encoding, errors in ('ASCII', 'strict'), ('utf-16', 'replace'):
            dumped = pickle.dumps(data, proto)
            u = _pickle.Unpickler(io.BytesIO(dumped), encoding=encoding, errors=errors)
            before = u.__sizeof__()
            u.load()
            print(proto, object.__sizeof__(u), before, u.__sizeof__())
u = _pickle.Unpickler(io.BytesIO(b"S'a\\x00b'\n."))
u.load()
print(u.__sizeof__())
`)
}
