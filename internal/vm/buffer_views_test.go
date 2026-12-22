package vm

import "testing"

// TestViewsAsArguments passes views of a part of a buffer, and views with
// other shapes, to the functions that read a bytes-like object: they read
// the bytes of the view and none of those behind it.
func TestViewsAsArguments(t *testing.T) {
	checkSameAsCPython(t, `
import array, mmap, io, sys, struct, binascii, base64, zlib, bz2, lzma, hashlib, hmac, marshal, pickle, re, codecs, os, socket, sqlite3, ssl, operator, random, uuid, gzip
import xml.etree.ElementTree as ET, _codecs, quopri, tempfile, encodings.aliases, _operator, _hashlib
from compression import zstd
def views(data):
    # Each view has the bytes of data, with others before and after them in memory.
    pad = b'41'
    whole = pad + data + pad
    n = len(data)
    yield 'bytes', memoryview(whole)[2:2 + n]
    yield 'bytearray', memoryview(bytearray(whole))[2:2 + n]
    b = bytearray(whole + pad); del b[:2]; del b[n:]
    yield 'cut', b
    yield 'cut view', memoryview(b)
    yield 'array', memoryview(array.array('B', whole))[2:2 + n]
    yield 'cast b', memoryview(whole).cast('b')[2:2 + n]
    yield 'cast c', memoryview(whole).cast('c')[2:2 + n]
    mm = mmap.mmap(-1, 4096); mm[:len(whole)] = whole
    yield 'mmap', memoryview(mm)[2:2 + n]
    f = io.BytesIO(whole)
    yield 'getbuffer', f.getbuffer()[2:2 + n]
    yield 'step', memoryview(bytes(x for c in whole for x in (c, 0x42)))[4:4 + 2 * n:2]
    yield 'back', memoryview(whole[::-1])[2 + n - 1:1:-1]
    if n % 2 == 0 and n:
        yield 'H', memoryview(whole).cast('H')[1:1 + n // 2]
        yield '2-D', memoryview(whole[:n // 2 * 2 + 4]).cast('B', [n // 2 + 2, 2]).toreadonly()
    yield 'Pickle', memoryview(pickle.PickleBuffer(memoryview(whole)[2:2 + n]))
def norm(r):
    if isinstance(r, memoryview): return r.tobytes()
    return r
def show(f, v):
    try: r = repr(norm(f(v)))
    except Exception as e: r = type(e).__name__ + ': ' + str(e)
    return re.sub('0x[0-9a-f]+', '0x', r)
def check(name, f, data):
    want = show(f, data)
    print(name, want if len(want) < 300 else want[:300])
    for kind, v in views(data):
        got = show(f, v)
        if got != want: print('   ', kind, got[:300])
def same(f, g):
    # f's bytes are not CPython's; g undoes them.
    return lambda v: g(f(v))
D = b'0123abcd'
def into(f):
    # f changes a bytearray with the view.
    def call(v):
        b = bytearray(b'xy12'); r = f(b, v); return r, b
    return call
text = 'a\u65e5\u672c\xe9'
for name, f in {
    'bytes': bytes,
    'bytearray': bytearray,
    'join': lambda v: b','.join([v, b'x', v]),
    'join1': lambda v: b','.join([v]),
    'bjoin': lambda v: bytearray(b',').join([v, v]),
    'add': lambda v: b'<' + v,
    'radd': lambda v: bytearray(b'<') + v,
    'iadd': into(operator.iadd),
    'extend': into(lambda b, v: b.extend(v)),
    'setslice': into(lambda b, v: b.__setitem__(slice(1, 2), v)),
    'setstep': lambda v: into(lambda b, v: b.__setitem__(slice(0, 4, 2), v))(v[:2]),
    'mod b': lambda v: b'<%b>' % v,
    'mod s': lambda v: b'<%s>' % (v,),
    'bmod': lambda v: bytearray(b'<%b>') % (v,),
    'find': lambda v: (b'xx' + D + b'yy').find(v),
    'rfind': lambda v: (b'xx' + D + D).rfind(v),
    'count': lambda v: (D * 3).count(v),
    'index': lambda v: (b'1' + D).index(v),
    'in': lambda v: v in b'1' + D + b'2',
    'startswith': lambda v: (D + b'q').startswith(v),
    'endswith': lambda v: bytearray(b'q' + D).endswith((b'z', v)),
    'split': lambda v: (b'1' + D + b'2').split(v),
    'rsplit': lambda v: (b'1' + D + b'2').rsplit(v, 1),
    'partition': lambda v: (b'1' + D + b'2').partition(v),
    'rpartition': lambda v: bytearray(b'1' + D + b'2').rpartition(v),
    'replace': lambda v: (b'1' + D + b'2').replace(v, v[:3]),
    'strip': lambda v: b'0a1zz4141'.strip(v),
    'lstrip': lambda v: bytearray(b'0a14zz').lstrip(v),
    'rstrip': lambda v: b'zz4141b'.rstrip(v),
    'removeprefix': lambda v: (D + b'z').removeprefix(v),
    'removesuffix': lambda v: bytearray(b'z' + D).removesuffix(v),
    'translate del': lambda v: b'0a4141z'.translate(None, v),
    'maketrans': lambda v: bytes.maketrans(v, v)[40:60],
    'eq': lambda v: (bytearray(D) == v, D == v, v == D, bytearray(D) < v),
    'fromhex': lambda v: bytes.fromhex(v),
    'int': lambda v: int(v, 16),
    'from_bytes': lambda v: (int.from_bytes(v), int.from_bytes(v, 'little', signed=True)),
    'tobytes': lambda v: memoryview(v).tobytes(),
    'hex': lambda v: memoryview(v).hex(),
    'hash': lambda v: hash(memoryview(v).toreadonly()) == hash(D),
    'contains int': lambda v: 0x34 in memoryview(v),
    'tolist': lambda v: bytes(memoryview(v).cast('B').tolist()),
    'str': lambda v: str(v, 'ascii'),
    'unpack': lambda v: struct.unpack('>4sHH', v),
    'unpack_from': lambda v: struct.unpack_from('>4sH', v, 1),
    'iter_unpack': lambda v: list(struct.iter_unpack('>4s', v)),
    'Struct': lambda v: struct.Struct('<q').unpack(v),
    'frombytes': lambda v: (lambda a: (a.frombytes(v), a))(array.array('H')),
    'array': lambda v: array.array('B', v),
    'BytesIO': lambda v: io.BytesIO(v).read(),
    'BytesIO.write': lambda v: (lambda f: (f.write(v), f.getvalue()))(io.BytesIO(b'ZZ')),
    'writelines': lambda v: (lambda f: (f.writelines([v, v]), f.getvalue()))(io.BytesIO(b'ZZ')),
    'marshal': lambda v: marshal.dumps(v)[1:20],
    'compare_digest': lambda v: (hmac.compare_digest(v, D), _operator._compare_digest(v, D), _hashlib.compare_digest(D, v)),
    'seed': lambda v: (random.seed(bytes(v)), random.random())[1],
    're': lambda v: [m.span() for m in re.finditer(rb'\w', v)],
    're.findall': lambda v: re.findall(rb'.', v),
    're.sub': lambda v: re.sub(rb'[a-d]', b'_', v),
    're.sub repl': lambda v: re.sub(rb'q', v, b'aqb'),
    're.split': lambda v: re.split(rb'[3b]', v),
    're.fullmatch': lambda v: re.fullmatch(rb'.*', v).group(),
    're.end': lambda v: re.search(rb'\Z', v).span(),
    're.expand': lambda v: re.match(b'(x)', b'x').expand(v),
    're.compile': lambda v: re.escape(bytes(v)),
    'b2a_hex': binascii.b2a_hex,
    'b2a_hex sep': lambda v: binascii.b2a_hex(v, '-', 2),
    'a2b_hex': binascii.a2b_hex,
    'b2a_base64': binascii.b2a_base64,
    'a2b_base64': binascii.a2b_base64,
    'b2a_uu': binascii.b2a_uu,
    'b2a_qp': binascii.b2a_qp,
    'a2b_qp': binascii.a2b_qp,
    'crc32': binascii.crc32,
    'crc_hqx': lambda v: binascii.crc_hqx(v, 1),
    'b64encode': base64.b64encode,
    'b32encode': base64.b32encode,
    'b85encode': base64.b85encode,
    'a85encode': base64.a85encode,
    'z85encode': base64.z85encode,
    'b64 altchars': lambda v: base64.b64encode(b'\xff\xfe\xfd', v[:2]),
    'encodebytes': base64.encodebytes,
    'zlib': same(zlib.compress, zlib.decompress),
    'compressobj': same(lambda v: (lambda c: c.compress(v) + c.flush())(zlib.compressobj()), zlib.decompress),
    'zlib.crc32': zlib.crc32,
    'adler32': zlib.adler32,
    'zdict': same(lambda v: (lambda c: c.compress(v) + c.flush())(zlib.compressobj(zdict=v)), lambda z: zlib.decompressobj(zdict=D).decompress(z)),
    'bz2': same(bz2.compress, bz2.decompress),
    'lzma': same(lambda v: lzma.compress(v, preset=0), lzma.decompress),
    'zstd': same(zstd.compress, zstd.decompress),
    'gzip': same(gzip.compress, gzip.decompress),
    'zstd dict': lambda v: zstd.ZstdDict(v, is_raw=True).dict_content,
    'md5': lambda v: hashlib.md5(v).hexdigest(),
    'sha512 update': lambda v: (lambda h: (h.update(v), h.hexdigest()))(hashlib.sha512()),
    'sha3': lambda v: hashlib.sha3_256(v).hexdigest(),
    'shake': lambda v: hashlib.shake_128(v).hexdigest(8),
    'blake2b': lambda v: hashlib.blake2b(v, key=v, salt=v, person=v).hexdigest(),
    'blake2s': lambda v: hashlib.blake2s(v, key=v, salt=v, person=v).hexdigest(),
    'hmac': lambda v: hmac.new(bytes(v), v, 'sha256').hexdigest(),
    'hmac.digest': lambda v: hmac.digest(v, v, 'sha256').hex(),
    'pbkdf2': lambda v: hashlib.pbkdf2_hmac('sha256', v, v, 2).hex(),
    'scrypt': lambda v: hashlib.scrypt(v, salt=v, n=4, r=1, p=1, dklen=8).hex(),
    'uuid': lambda v: uuid.UUID(bytes=bytes(v) * 2),
    'inet_ntoa': lambda v: socket.inet_ntoa(v[:4]),
    'inet_ntop': lambda v: socket.inet_ntop(socket.AF_INET, v[:4]),
    'MemoryBIO': lambda v: (lambda b: (b.write(v), b.read()))(ssl.MemoryBIO()),
    'RAND_add': lambda v: ssl.RAND_add(v, 0.0),
    'sqlite': lambda v: sqlite3.connect(':memory:').execute('select ?, length(?1)', (v,)).fetchall(),
    'pickle buffer': lambda v: pickle.dumps(pickle.PickleBuffer(v), 5),
    'readbuffer_encode': codecs.readbuffer_encode,
    'escape_decode': codecs.escape_decode,
    'quopri': quopri.encodestring,
    'sha1 new': lambda v: hashlib.new('sha1', v).hexdigest(),
}.items():
    check(name, f, D)
for name, f, data in (
    ('marshal.loads', marshal.loads, marshal.dumps([1, 'ab', 2.5])),
    ('pickle.loads', pickle.loads, pickle.dumps([1, 'ab', {2: 3}])),
    ('pickle protocol 0', pickle.loads, pickle.dumps([1, 'ab'], 0)),
    ('int decimal', int, b'1234'),
    ('float', float, b'1.25'),
    ('float cut', float, b'1e'),
    ('a2b_uu', binascii.a2b_uu, binascii.b2a_uu(b'hello')),
    ('a2b_hex odd', binascii.a2b_hex, b'abc'),
    ('zlib.decompress', zlib.decompress, zlib.compress(b'hello' * 9)),
    ('decompressobj', lambda v: (lambda d: (d.decompress(v, 7), d.unconsumed_tail != b'', d.flush(), d.unused_data))(zlib.decompressobj()), zlib.compress(b'hello' * 9)),
    ('raw', lambda v: zlib.decompress(v, -15), zlib.compress(b'hello' * 9)[2:-4]),
    ('bz2.decompress', bz2.decompress, bz2.compress(b'hello' * 9)),
    ('BZ2Decompressor', lambda v: (lambda d: (d.decompress(v, 5), d.decompress(b''), d.unused_data))(bz2.BZ2Decompressor()), bz2.compress(b'hello' * 9)),
    ('lzma.decompress', lzma.decompress, lzma.compress(b'hello' * 9)),
    ('LZMADecompressor', lambda v: (lambda d: (d.decompress(v, 5), d.decompress(b''), d.unused_data))(lzma.LZMADecompressor()), lzma.compress(b'hello' * 9)),
    ('zstd.decompress', zstd.decompress, zstd.compress(b'hello' * 9)),
    ('ZstdDecompressor', lambda v: (lambda d: (d.decompress(v, 5), d.decompress(b''), d.unused_data))(zstd.ZstdDecompressor()), zstd.compress(b'hello' * 9)),
    ('zstd frame', lambda v: zstd.get_frame_info(v), zstd.compress(b'hello' * 9)),
    ('compile', lambda v: eval(compile(v, 'f', 'eval')), b'1 + 2 #'),
    ('eval', eval, b'7 * 6'),
    ('exec', lambda v: (lambda d: (exec(v, d), d['x']))({}), b'x = 5\n'),
    ('ET', lambda v: ET.fromstring(v).text, b'<a>text</a>'),
    ('XMLParser', lambda v: (lambda p: (p.feed(v), p.close().text))(ET.XMLParser()), b'<a>text</a>'),
    ('b64decode', base64.b64decode, b'aGVsbG8='),
    ('b32decode', base64.b32decode, base64.b32encode(b'hello')),
    ('b85decode', base64.b85decode, base64.b85encode(b'hello')),
    ('a85decode', base64.a85decode, base64.a85encode(b'hello')),
    ('z85decode', base64.z85decode, base64.z85encode(b'hell')),
    ('b16decode', base64.b16decode, b'4142'),
    ('decodebytes', base64.decodebytes, b'aGVsbG8='),
): check(name, f, data)
`)
}

// TestViewsAsTargets does so for the functions that write into a buffer and
// for those that write a buffer to a file, a socket or a database.
func TestViewsAsTargets(t *testing.T) {
	checkSameAsCPython(t, `
import array, io, os, socket, struct, mmap, sqlite3, tempfile, zlib, ssl, hashlib, sys, random
from compression import zstd
def show(f, *a):
    try: return repr(f(*a))
    except Exception as e: return type(e).__name__ + ': ' + str(e)
class Raw(io.RawIOBase):
    def readable(self): return True
    def writable(self): return True
    def readinto(self, b): b[:] = b'r' * len(b); return len(b)
    def write(self, b): got.append(bytes(b)); return len(b)
class Reads(io.RawIOBase):
    def readable(self): return True
    def read(self, n=-1): return b'q' * max(n, 0)
def targets():
    b = bytearray(b'0123456789')
    yield b, memoryview(b)[2:6]
    b = bytearray(b'0123456789')
    yield b, memoryview(b)[2:2]
    a = array.array('H', b'0123456789')
    yield a, memoryview(a)[1:3]
    b = bytearray(b'0123456789')
    yield b, memoryview(b).cast('c')[2:6]
    b = bytearray(b'0123456789')
    yield b, memoryview(b)[2:9:2]
    b = bytearray(b'0123456789')
    yield b, memoryview(b)[8:3:-1]
    m = mmap.mmap(-1, 16); m[:10] = b'0123456789'
    yield m, memoryview(m)[2:6]
def pipe_read(v):
    r, w = os.pipe()
    try: os.write(w, b'P' * 9); return os.readv(r, [v, v[:1]]) if v.contiguous and v.nbytes else None
    finally: os.close(r); os.close(w)
def file(f):
    def call(v):
        with tempfile.TemporaryFile() as t:
            t.write(b'F' * 20); t.seek(0); return f(t, v)
    return call
def pair(f):
    def call(v):
        a, b = socket.socketpair()
        with a, b: b.sendall(b'S' * 12); return f(a, v)
    return call
for name, f in {
    'BytesIO.readinto': lambda v: io.BytesIO(b'B' * 20).readinto(v),
    'BytesIO.readinto1': lambda v: io.BufferedReader(io.BytesIO(b'B' * 20)).readinto1(v),
    'BufferedReader': lambda v: io.BufferedReader(Raw(), 3).readinto(v),
    'BufferedReader big': lambda v: io.BufferedReader(Raw(), 100).readinto(v),
    'IOBase.readinto': lambda v: io.BufferedIOBase.readinto(Reads(), v),
    'BufferedRandom': lambda v: io.BufferedRandom(io.BytesIO(b'B' * 20)).readinto(v),
    'BufferedRWPair': lambda v: io.BufferedRWPair(Raw(), Raw()).readinto(v),
    'FileIO': file(lambda t, v: t.raw.readinto(v)),
    'readv': pipe_read,
    'recv_into': pair(lambda s, v: s.recv_into(v)),
    'recv_into n': pair(lambda s, v: s.recv_into(v, 2)),
    'recvfrom_into': pair(lambda s, v: s.recvfrom_into(v)[0]),
    'recvmsg_into': pair(lambda s, v: s.recvmsg_into([v])[0]),
    'preadv': file(lambda t, v: (t.flush(), os.preadv(t.fileno(), [v], 1))[1]),
    'pack_into': lambda v: struct.pack_into('4s', v, 0, b'pack'),
    'pack_into neg': lambda v: struct.pack_into('2s', v, -2, b'pk'),
    'pack_into past': lambda v: struct.pack_into('4s', v, 1, b'pack'),
    'setitem': lambda v: v.__setitem__(slice(None), v.tobytes()[::-1]),
}.items():
    for o, v in targets():
        r = show(f, v)
        v.release() if show(v.release) == 'None' else None
        print(name, r, bytes(o)[:10])
def sources():
    b = b'0123456789'
    yield memoryview(b)[2:6]
    yield memoryview(b)[2:2]
    yield memoryview(array.array('H', b))[1:3]
    yield memoryview(b)[1:8:2]
    yield memoryview(b)[7:2:-1]
    c = bytearray(b); del c[4:]
    yield c
def sent(f):
    def call(v):
        a, b = socket.socketpair()
        with a, b: r = f(a, v); a.shutdown(socket.SHUT_WR); return r, b.recv(100)
    return call
def piped(f):
    def call(v):
        r, w = os.pipe()
        try: n = f(w, v); os.write(w, b'.'); return n, os.read(r, 100)
        finally: os.close(r); os.close(w)
    return call
def written(f):
    def call(v):
        with tempfile.TemporaryFile() as t: r = f(t, v); t.seek(0); return r, t.read()
    return call
def buffered(size):
    def call(v):
        global got
        got = []; w = io.BufferedWriter(Raw(), size); r = w.write(v), w.write(v); w.flush(); return r, got
    return call
def blob(v):
    c = sqlite3.connect(':memory:'); c.execute('create table t(b)'); c.execute('insert into t values (zeroblob(8))')
    with c.blobopen('t', 'b', 1) as b: b.write(v); b.seek(0); b[4:4 + len(v)] = v; return b.read()
for name, f in {
    'send': sent(lambda s, v: s.send(v)),
    'sendall': sent(lambda s, v: s.sendall(v)),
    'sendmsg': sent(lambda s, v: s.sendmsg([v, b'-', v])),
    'os.write': piped(os.write),
    'writev': piped(lambda w, v: os.writev(w, [v, b'-', v])),
    'file.write': written(lambda t, v: t.write(v)),
    'raw.write': written(lambda t, v: t.raw.write(v)),
    'pwrite': written(lambda t, v: os.pwrite(t.fileno(), v, 1)),
    'pwritev': written(lambda t, v: os.pwritev(t.fileno(), [v, v], 1)),
    'buffered 1': buffered(1),
    'buffered 5': buffered(5),
    'buffered 100': buffered(100),
    'blob': blob,
    'BufferedRandom': lambda v: (lambda b: (b.write(v), b.flush(), b.seek(0), b.read()))(io.BufferedRandom(io.BytesIO(b'zzzzzzzzz'))),
    'mmap.write': lambda v: (lambda m: (m.write(v), m.find(v), m.find(v, 1), m[:9]))(mmap.mmap(-1, 16)),
    'mmap slice': lambda v: (lambda m: (m.__setitem__(slice(1, 1 + len(bytes(v))), v), m[:9]))(mmap.mmap(-1, 16)),
    'deserialize': lambda v: sqlite3.connect(':memory:').deserialize(v),
    'function': lambda v: (lambda c: (c.create_function('f', 0, lambda: v), c.execute('select f()').fetchall())[1])(sqlite3.connect(':memory:')),
    'randbytes': lambda v: random.Random(bytes(v)).random(),
    'takes': lambda v: ssl.MemoryBIO().write(v),
    'text': lambda v: io.TextIOWrapper(io.BytesIO(bytes(v))).read(),
}.items():
    for v in sources(): print(name, show(f, v))
class Chunks(io.BufferedIOBase):
    # read() returns views: TextIOWrapper takes bytes-like objects.
    def __init__(self, enc): self.data = bytearray('aé日本\nbc'.encode(enc) + b'\xa4\xa4\xa4'); self.i = 0
    def readable(self): return True
    def read1(self, n): self.i += 3; return memoryview(self.data)[self.i - 3:min(self.i, len(self.data) - 3)]
    def read(self, n=-1): return memoryview(self.data)[:-3]
for enc in 'utf-8', 'latin-1', 'utf-16-le', 'utf-7', 'cp1252':
    for call in (lambda t: t.read(2), lambda t: t.readline(), lambda t: t.read(), lambda t: list(t)):
        try: t = io.TextIOWrapper(Chunks(enc), encoding=enc, errors='replace', newline='')
        except Exception as e: print(enc, e); continue
        print(enc, show(call, t))

`)
}
