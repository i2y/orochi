package vm

// Tests of zlibmodule.go: Python programs that use the zlib module run
// with orochi and with CPython 3.15, whose outputs must be the same.

import (
	"runtime"
	"testing"
	"unsafe"
	"weak"
)

// checkZlibProgram runs src, which imports zlib,
// with orochi and with CPython 3.15 (checkSameAsCPython).
func checkZlibProgram(t *testing.T, src string) {
	t.Helper()
	checkSameAsCPython(t, src)
}

// zlibPrelude imports the module and defines the helpers of the test
// programs: show(label, f) prints repr(f()), or the type and message of
// the exception f raises, with the addresses in reprs masked (" at 0x?");
// digest(b) describes a bytes object, in full when it is short, else by
// its length, its checksums (zlib's own, which TestZlibChecksums compares
// on their own) and its ends; lcg(n, seed) makes n bytes that do not
// compress well; INPUTS are the inputs that most programs compress.
const zlibPrelude = `import zlib

def mask(s):
    out = []
    i = 0
    while True:
        j = s.find(' at 0x', i)
        if j < 0:
            out.append(s[i:])
            return ''.join(out)
        k = j + 6
        while k < len(s) and s[k] in '0123456789abcdef':
            k += 1
        out.append(s[i:j] + ' at 0x?')
        i = k

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', mask(str(e)))
    else:
        print(label, '->', mask(repr(r)))

def digest(b):
    if len(b) <= 160:
        return b.hex()
    return '%d %08x %08x %s..%s' % (len(b), zlib.crc32(b), zlib.adler32(b), b[:48].hex(), b[-48:].hex())

def lcg(n, seed):
    # deterministic bytes that do not compress well
    out = []
    x = seed
    for i in range(n):
        x = (x * 1103515245 + 12345) & 0x7fffffff
        out.append((x >> 16) & 255)
    return bytes(out)

RAND = lcg(4096, 1)
TEXT = ' '.join(str(i * i % 1000) + ('abc' if i % 7 == 0 else 'xy') for i in range(3000)).encode()
INPUTS = [
    ('empty', b''),
    ('one', b'a'),
    ('short', b'hello, hello, hello world'),
    ('text', TEXT),
    ('rand', RAND),
    ('zeros', bytes(70000)),
    ('mixed', RAND[:1000] + TEXT[:9000] + bytes(5000) + RAND[1000:3000] + TEXT),
    ('high', bytes(0x90 + (b % 0x70) for b in RAND)),
]
`

// TestZlibModule compares the module, its constants, its types and their
// attributes, docstrings and text signatures.
func TestZlibModule(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
print(zlib.__name__, repr(zlib.__doc__), repr(zlib.__version__))
# orochi: zlib is a built-in module here; CPython's is an extension
# module, which has __file__.
print([n for n in dir(zlib) if n != '__file__'])
# orochi: zlib's version is 1.4 here (see zlibmodule.go).
print(type(zlib.ZLIB_VERSION).__name__, type(zlib.ZLIB_RUNTIME_VERSION).__name__)
for name in ('MAX_WBITS', 'DEFLATED', 'DEF_MEM_LEVEL', 'DEF_BUF_SIZE',
             'Z_NO_COMPRESSION', 'Z_BEST_SPEED', 'Z_BEST_COMPRESSION', 'Z_DEFAULT_COMPRESSION',
             'Z_FILTERED', 'Z_HUFFMAN_ONLY', 'Z_RLE', 'Z_FIXED', 'Z_DEFAULT_STRATEGY',
             'Z_NO_FLUSH', 'Z_PARTIAL_FLUSH', 'Z_SYNC_FLUSH', 'Z_FULL_FLUSH', 'Z_FINISH',
             'Z_BLOCK', 'Z_TREES'):
    print(name, getattr(zlib, name))
e = zlib.error
print(e, e.__name__, e.__qualname__, e.__module__, e.__mro__, repr(e.__doc__))
print(issubclass(e, Exception), e('x').args)
for f in (zlib.adler32, zlib.compress, zlib.compressobj, zlib.crc32, zlib.decompress, zlib.decompressobj):
    print(f.__name__, f.__qualname__, f.__module__, repr(f.__doc__), repr(f.__text_signature__))
c = zlib.compressobj()
d = zlib.decompressobj()
z = zlib._ZlibDecompressor()
for tp in (type(c), type(d), zlib._ZlibDecompressor):
    print(tp, tp.__name__, tp.__qualname__, tp.__module__, tp.__mro__)
    print(repr(tp.__doc__), repr(getattr(tp, '__text_signature__', '?')))
    print(tp.__basicsize__, tp.__itemsize__, tp.__weakrefoffset__, tp.__dictoffset__)
    print(sorted(tp.__dict__))
    for name in sorted(tp.__dict__):
        if name in ('__module__', '__doc__', '__new__'):
            continue
        m = tp.__dict__[name]
        print(' ', name, type(m).__name__, repr(m.__doc__), repr(getattr(m, '__text_signature__', '?')))
print(zlib._ZlibDecompressor.__new__.__doc__)
show('Compress()', lambda: type(c)())
show('Decompress()', lambda: type(d)())
def subclass(base):
    class X(base):
        pass
    return X
show('subclass Compress', lambda: subclass(type(c)))
show('subclass _ZlibDecompressor', lambda: subclass(zlib._ZlibDecompressor))
show('eof', lambda: (d.eof, d.unused_data, d.unconsumed_tail, z.eof, z.unused_data, z.needs_input))
def setattr_(o, name):
    setattr(o, name, 1)
for o, names in ((d, ('eof', 'unused_data', 'unconsumed_tail', 'x')), (z, ('eof', 'unused_data', 'needs_input', 'x')), (c, ('x',))):
    for name in names:
        show('set ' + name, lambda: setattr_(o, name))
`)
}

// TestZlibCompressLevels compares the bytes that zlib.compress makes of
// each input at each level and in each container (wbits), and their round
// trips.
func TestZlibCompressLevels(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
for name, data in INPUTS:
    for level in (-1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9):
        out = zlib.compress(data, level)
        print(name, level, digest(out), zlib.decompress(out) == data)
    for wbits in (9, 10, 12, 15, -9, -12, -15, 25, 28, 31):
        out = zlib.compress(data, wbits=wbits)
        print(name, 'wbits', wbits, digest(out), zlib.decompress(out, wbits) == data)
    print(name, 'kw', digest(zlib.compress(data, level=1, wbits=-15)))
for level in (-2, 10, 100, -100):
    show('level %d' % level, lambda: zlib.compress(b'abc', level))
for wbits in (0, 1, 7, 8, -8, 16, 24, -16, 32, 47, 100, -100):
    show('wbits %d' % wbits, lambda: zlib.compress(b'abc', wbits=wbits))
`)
}

// TestZlibCompressobj compares the bytes that compression objects make
// for each level, strategy, memLevel and wbits, fed whole and in chunks,
// with each flush mode between the chunks.
func TestZlibCompressobj(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
SOME = [(name, data) for name, data in INPUTS if name in ('short', 'text', 'rand', 'zeros', 'mixed', 'high')]
for name, data in SOME:
    for strategy in (zlib.Z_DEFAULT_STRATEGY, zlib.Z_FILTERED, zlib.Z_HUFFMAN_ONLY, zlib.Z_RLE, zlib.Z_FIXED):
        for level in (-1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9):
            c = zlib.compressobj(level, zlib.DEFLATED, 15, 8, strategy)
            out = c.compress(data) + c.flush()
            if strategy == zlib.Z_FIXED and name == 'high' and level != 0:
                # orochi: zlib 1.2.13 changed the choice of block type
                # under Z_FIXED (trees.c, _tr_flush_block: a stored block
                # when it is smaller than the fixed codes' block), so the
                # zlib 1.4 here makes a stored block of this input, whose
                # bytes 0x90-0xff take 9 bits each in the fixed codes,
                # where CPython's zlib 1.2.12 makes a larger block of
                # fixed codes. Only the round trip is the same.
                print(name, 'strategy', strategy, level, zlib.decompress(out) == data)
                continue
            print(name, 'strategy', strategy, level, digest(out), zlib.decompress(out) == data)
for name, data in SOME:
    for memLevel in range(1, 10):
        for level in (1, 6, 9):
            c = zlib.compressobj(level, memLevel=memLevel)
            out = c.compress(data) + c.flush()
            print(name, 'memLevel', memLevel, level, digest(out))
    for wbits in tuple(range(9, 16)) + tuple(range(-15, -8)) + tuple(range(25, 32)):
        for level in (1, 6, 9):
            c = zlib.compressobj(level, wbits=wbits)
            out = c.compress(data) + c.flush()
            print(name, 'wbits', wbits, level, digest(out), zlib.decompress(out, wbits) == data)
# chunks and flush modes
data = INPUTS[6][1]
for size in (1, 7, 100, 4096, 40000):
    for mode in (zlib.Z_NO_FLUSH, zlib.Z_PARTIAL_FLUSH, zlib.Z_SYNC_FLUSH, zlib.Z_FULL_FLUSH, zlib.Z_BLOCK):
        c = zlib.compressobj(6, zlib.DEFLATED, -15)
        parts = []
        for i in range(0, len(data), size):
            parts.append(c.compress(data[i:i + size]))
            if (i // size) % 3 == 0:
                parts.append(c.flush(mode))
        parts.append(c.flush())
        out = b''.join(parts)
        print('chunks', size, mode, len(parts), digest(out), zlib.decompress(out, -15) == data)
        if size >= 4096:
            print(' ', [len(p) for p in parts])
c = zlib.compressobj()
print(c.compress(b'abc'), c.flush(zlib.Z_NO_FLUSH), c.flush(zlib.Z_SYNC_FLUSH).hex())
print(c.flush(zlib.Z_FULL_FLUSH).hex(), c.compress(b'abc').hex(), c.flush().hex())
show('compress after finish', lambda: c.compress(b'x'))
show('flush after finish', lambda: c.flush())
show('flush(Z_SYNC_FLUSH) after finish', lambda: c.flush(zlib.Z_SYNC_FLUSH))
show('flush(Z_NO_FLUSH) after finish', lambda: c.flush(zlib.Z_NO_FLUSH))
for mode in (-1, 6, 7, 100):
    c = zlib.compressobj()
    c.compress(b'abc')
    show('flush(%d)' % mode, lambda: c.flush(mode))
    show('then flush()', lambda: zlib.decompress(c.flush()))
for args, kwargs in (((10,), {}), ((-2,), {}), ((6, 9), {}), ((6, 8, 8), {}), ((6, 8, -8), {}), ((6, 8, 24), {}),
                     ((6, 8, 16), {}), ((6, 8, 32), {}), ((6, 8, 15, 0), {}), ((6, 8, 15, 10), {}),
                     ((6, 8, 15, 8, 5), {}), ((6, 8, 15, 8, -1), {}), ((), {'zdict': 'abc'}),
                     ((), {'zdict': None}), ((), {'wbits': 8}), ((), {'level': 1, 'zdict': b''})):
    def make():
        c = zlib.compressobj(*args, **kwargs)
        return (c.compress(b'abcabc') + c.flush()).hex()
    show('compressobj%r%r' % (args, kwargs), make)
`)
}

// TestZlibCompressParameters compares the bytes that compression objects
// make of two inputs with each combination of level, strategy, memLevel
// and wbits (their lengths and CRC-32s).
func TestZlibCompressParameters(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
for name, data in (('small', TEXT[:700] + RAND[:300]), ('text', TEXT)):
    for strategy in (zlib.Z_DEFAULT_STRATEGY, zlib.Z_FILTERED, zlib.Z_HUFFMAN_ONLY, zlib.Z_RLE, zlib.Z_FIXED):
        for memLevel in range(1, 10):
            for wbits in (9, 10, 12, 15, -9, -11, -15, 25, 31):
                row = []
                for level in range(-1, 10):
                    c = zlib.compressobj(level, zlib.DEFLATED, wbits, memLevel, strategy)
                    out = c.compress(data) + c.flush()
                    row.append('%d:%08x' % (len(out), zlib.crc32(out)))
                print(name, strategy, memLevel, wbits, ' '.join(row))
`)
}

// TestZlibFlushInMatch compares streams of few letters that are flushed after
// every few bytes: most matches end where the input does, up to which their
// strings are inserted in the hash table and no further.
func TestZlibFlushInMatch(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
import random
r = random.Random(1)
for letters in (b'\0a', b'\0ab', b'\0\0\0a'):
    for level in range(1, 10):
        for wbits in (-9, -15):
            row = []
            for flush in (zlib.Z_SYNC_FLUSH, zlib.Z_PARTIAL_FLUSH, zlib.Z_NO_FLUSH):
                c, d, out, data = zlib.compressobj(level, zlib.DEFLATED, wbits), zlib.decompressobj(wbits), b'', b''
                for _ in range(400):
                    piece = bytes(r.choices(letters, k=r.randrange(1, 30)))
                    data += piece
                    out += c.compress(piece)
                    if flush != zlib.Z_NO_FLUSH: out += c.flush(flush)
                out += c.flush()
                row.append((digest(out), d.decompress(out) == data))
            print(letters, level, wbits, row)
`)
}

// TestZlibDecompress compares zlib.decompress and the decompression
// objects of streams in each container with each wbits (the windows, gzip,
// raw deflate and auto-detection), the initial buffer sizes, and truncated
// and corrupt input, whose zlib.error messages are zlib's.
func TestZlibDecompress(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
data = INPUTS[6][1]
for cw, dws in ((15, (0, 15, 14, 9, 8, 32, 40, 46, 47, 31, -15, 7, 16, 48, -8, -7, -16, 1, 100)),
                (9, (9, 8, 15, 0, 32, 41, 47, -9, 25)),
                (8, (8, 9, 15, 0, 40)),
                (-15, (-15, -9, -8, 15, 47, 0)),
                (-9, (-9, -8, -15)),
                (31, (31, 47, 32, 25, 24, 15, 23, 0, -15)),
                (25, (25, 31, 47, 24, 41))):
    z = zlib.compress(data, wbits=cw)
    for w in dws:
        show('decompress %d %d' % (cw, w), lambda: zlib.decompress(z, w) == data)
        show('decompressobj %d %d' % (cw, w), lambda: zlib.decompressobj(w).decompress(z) == data)
z = zlib.compress(data)
for bufsize in (0, 1, 2, 100, 16384, 2**20, len(data), len(data) + 1, len(data) - 1):
    show('bufsize %d' % bufsize, lambda: zlib.decompress(z, bufsize=bufsize) == data)
for bufsize in (-1, -2**63, 2**62, 2**63, 'x', 1.5, None, True):
    show('bufsize %r' % (bufsize,), lambda: zlib.decompress(z, 15, bufsize) == data)
show('trailing garbage', lambda: zlib.decompress(z + b'garbage') == data)
show('two streams', lambda: zlib.decompress(z + z) == data)

def hdr(cmf, flg):
    flg &= 0xe0
    flg |= 31 - (cmf * 256 + flg) % 31 if (cmf * 256 + flg) % 31 else 0
    return bytes([cmf, flg])

t = zlib.compress(TEXT)
g = zlib.compress(TEXT, wbits=31)
r = zlib.compress(TEXT, wbits=-15)
c = zlib.compressobj(wbits=-15, zdict=b'hello world, hello')
far = c.compress(b'hello world, hello world') + c.flush()
cases = [
    ('empty', b'', 15),
    ('one byte', t[:1], 15),
    ('header only', t[:2], 15),
    ('truncated', t[:-1], 15),
    ('half', t[:len(t) // 2], 15),
    ('no checksum', t[:-4], 15),
    ('bad checksum', t[:-1] + bytes([t[-1] ^ 1]), 15),
    ('bad header check', bytes([t[0], t[1] ^ 1]) + t[2:], 15),
    ('bad method', hdr(0x77, 0x9c) + t[2:], 15),
    ('window too large', hdr(0x88, 0x9c) + t[2:], 15),
    ('window larger than wbits', hdr(0x78, 0x9c) + t[2:], 10),
    ('preset dict', hdr(0x78, 0xbc) + b'\x00\x00\x00\x01' + t[2:], 15),
    ('invalid block type', hdr(0x78, 0x9c) + b'\x07\x00', 15),
    ('stored lengths', hdr(0x78, 0x9c) + b'\x01\x05\x00\x00\x00abcde', 15),
    ('too many symbols', hdr(0x78, 0x9c) + b'\xfd\xff\xff\xff', 15),
    ('raw truncated', r[:-3], -15),
    ('raw garbage', b'\xff' * 20, -15),
    ('too far back', far, -15),
    ('gzip bad magic', b'\x1f\x8c' + g[2:], 31),
    ('gzip method', g[:2] + b'\x07' + g[3:], 31),
    ('gzip flags', g[:3] + b'\xe0' + g[4:], 31),
    ('gzip header crc', g[:3] + b'\x02' + g[4:10] + b'\x00\x00' + g[10:], 31),
    ('gzip bad crc', g[:-8] + bytes([g[-8] ^ 1]) + g[-7:], 31),
    ('gzip bad length', g[:-1] + bytes([g[-1] ^ 1]), 31),
    ('gzip truncated', g[:-3], 31),
    ('gzip as zlib', g, 15),
    ('zlib as gzip', t, 31),
    ('auto garbage', b'garbage!', 47),
    ('auto truncated', g[:5], 47),
    ('auto ok', g, 47),
]
for label, b, w in cases:
    show(label, lambda: digest(zlib.decompress(b, w)))
    def stream():
        d = zlib.decompressobj(w)
        out = d.decompress(b)
        return (digest(out), d.eof, digest(d.unused_data), digest(d.unconsumed_tail), digest(d.flush()), d.eof)
    show(label + ' (object)', stream)
    def again():
        d = zlib.decompressobj(w)
        try:
            d.decompress(b)
        except zlib.error as e:
            print('   first', e.args)
        return digest(d.decompress(b'more'))
    show(label + ' (again)', again)
    if label == 'preset dict':
        # _ZlibDecompressor's decompress returns NULL without an
        # exception for a stream that asks for a dictionary; the message
        # of the SystemError depends on whether CPython has specialized
        # this call (see TestZlibDecompressor, which checks it once).
        continue
    show(label + ' (_ZlibDecompressor)', lambda: digest(zlib._ZlibDecompressor(w).decompress(b)))
try:
    zlib.decompress(b'x')
except zlib.error as e:
    print(type(e), e.args, isinstance(e, Exception))
`)
}

// TestZlibDecompressobj compares decompression objects fed whole and in
// pieces, with small max_length values (unconsumed_tail), the data after
// the end (unused_data), flush with each length, and errors in the
// middle of a stream.
func TestZlibDecompressobj(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
data = INPUTS[6][1]
z = zlib.compress(data, 6)
d = zlib.decompressobj()
print(d.eof, d.unused_data, d.unconsumed_tail)
out = d.decompress(z)
print(out == data, d.eof, d.unused_data, d.unconsumed_tail)
print(d.flush(), d.eof, d.unused_data, d.unconsumed_tail)
show('decompress after flush', lambda: d.decompress(b'x'))
show('flush after flush', lambda: d.flush())
# max_length
for max_length in (1, 7, 100, 4096, 32768, 40000, len(data), len(data) + 1):
    d = zlib.decompressobj()
    parts = []
    tails = []
    buf = z
    while buf:
        chunk = d.decompress(buf, max_length)
        parts.append(len(chunk))
        buf = d.unconsumed_tail
        tails.append(len(buf))
    tail = d.flush()
    print(max_length, len(parts), sum(parts), len(tail), max(parts), d.eof, zlib.crc32(repr(parts).encode()), zlib.crc32(repr(tails).encode()))
# input in pieces, with and without max_length
for size in (1, 5, 64, 1000):
    for max_length in (0, 1, 13, 1000):
        d = zlib.decompressobj()
        out = []
        tails = []
        for i in range(0, len(z), size):
            out.append(d.decompress(d.unconsumed_tail + z[i:i + size], max_length))
            tails.append(len(d.unconsumed_tail))
        while d.unconsumed_tail:
            out.append(d.decompress(d.unconsumed_tail, max_length))
            tails.append(len(d.unconsumed_tail))
        out.append(d.flush())
        print(size, max_length, b''.join(out) == data, len(out), zlib.crc32(repr([len(o) for o in out]).encode()), zlib.crc32(repr(tails).encode()), d.eof, d.unused_data)
# unused_data after the end
d = zlib.decompressobj()
print(d.decompress(z + b'extra') == data, d.eof, d.unused_data, d.unconsumed_tail)
print(d.decompress(b'more'), d.unused_data, d.unconsumed_tail)
print(d.decompress(b''), d.unused_data, d.unconsumed_tail)
print(d.flush(), d.unused_data, d.unconsumed_tail, d.eof)
d = zlib.decompressobj()
print(d.decompress(z[:-2]) == data, d.eof, d.unused_data)
print(d.decompress(z[-2:] + b'XY'), d.eof, d.unused_data)
d = zlib.decompressobj()
for i in range(len(z) + 6):
    d.decompress((z + b'abcdef')[i:i + 1])
print(d.eof, d.unused_data, d.unconsumed_tail)
# the end reached with an unconsumed tail
d = zlib.decompressobj()
out1 = d.decompress(z + b'XYZ', 10)
print(len(out1), len(d.unconsumed_tail), d.unused_data)
out2 = d.decompress(d.unconsumed_tail)
print(out1 + out2 == data, d.eof, d.unconsumed_tail, d.unused_data)
out3 = d.decompress(d.unconsumed_tail)
print(out3, d.eof, d.unconsumed_tail, d.unused_data)
print(d.flush(), d.unconsumed_tail, d.unused_data)
# flush
d = zlib.decompressobj()
part = d.decompress(z, 100)
print(len(part), len(d.unconsumed_tail))
rest = d.flush()
print(part + rest == data, d.eof, d.unconsumed_tail, d.unused_data)
for length in (1, 2, 100, 2**20):
    d = zlib.decompressobj()
    part = d.decompress(z, 100)
    show('flush(%d)' % length, lambda: part + d.flush(length) == data)
d = zlib.decompressobj()
part = d.decompress(z, 100)
for length in (0, -1, -2**63, 2**63, 'x', 2**62):
    show('flush(%r)' % (length,), lambda: d.flush(length))
d = zlib.decompressobj()
part = d.decompress(z[:100])
show('flush partial', lambda: len(part + d.flush(1)))
print(d.eof, d.unconsumed_tail, d.unused_data)
show('decompress after partial flush', lambda: len(d.decompress(z[100:])))
show('flush again', lambda: len(d.flush()))
print(d.eof)
d = zlib.decompressobj()
part = d.decompress(z[:100], 10)
print(len(part), len(d.unconsumed_tail))
show('flush partial with tail', lambda: len(part + d.flush()))
print(d.eof, d.unconsumed_tail, d.unused_data)
d = zlib.decompressobj()
show('flush unused', lambda: d.flush())
print(d.eof)
d = zlib.decompressobj()
print(d.decompress(z + b'tail', 5), d.unconsumed_tail[:3], d.unused_data)
show('flush with tail and trailer', lambda: (d.flush() == data[5:], d.eof, d.unused_data, d.unconsumed_tail))
# errors in the middle
d = zlib.decompressobj()
bad = z[:50] + bytes([z[50] ^ 0xff]) + z[51:]
show('corrupt', lambda: len(d.decompress(bad)))
show('corrupt again', lambda: d.decompress(b''))
show('corrupt flush', lambda: d.flush())
# empty and zero-length
d = zlib.decompressobj()
print(d.decompress(b''), d.decompress(b'', 1), d.eof, d.unconsumed_tail)
print(d.decompress(z, 0) == data, d.eof)
d = zlib.decompressobj(-15)
print(d.decompress(zlib.compress(b'', wbits=-15)), d.eof)
# flush modes on the compression side fed to a decompressor in pieces
c = zlib.compressobj(6, zlib.DEFLATED, -15)
d = zlib.decompressobj(-15)
got = []
for i, mode in enumerate((zlib.Z_SYNC_FLUSH, zlib.Z_FULL_FLUSH, zlib.Z_PARTIAL_FLUSH, zlib.Z_BLOCK, zlib.Z_NO_FLUSH) * 4):
    piece = TEXT[i * 100:(i + 1) * 100]
    zc = c.compress(piece) + c.flush(mode)
    got.append((mode, len(zc), d.decompress(zc) == piece if mode in (zlib.Z_SYNC_FLUSH, zlib.Z_FULL_FLUSH) else len(d.decompress(zc))))
print(got)
`)
}

// TestZlibCopy compares copies (copy, __copy__ and __deepcopy__) of
// compression and decompression objects made in the middle of a stream,
// at its end and after flush.
func TestZlibCopy(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
data = INPUTS[6][1]
for level in (0, 1, 6, 9):
    c = zlib.compressobj(level)
    a = c.compress(data[:20000])
    c2 = c.copy()
    c3 = c.__copy__()
    c4 = c.__deepcopy__({})
    print(type(c2).__name__, c2 is c, c3 is c, c4 is c2)
    r1 = a + c.compress(data[20000:]) + c.flush()
    r2 = a + c2.compress(b'other data' * 100) + c2.flush()
    r3 = a + c3.flush()
    r4 = a + c4.compress(data[20000:]) + c4.flush(zlib.Z_SYNC_FLUSH) + c4.flush()
    print(level, digest(r1), digest(r2), digest(r3), digest(r4))
    print(zlib.decompress(r1) == data, zlib.decompress(r2) == data[:20000] + b'other data' * 100,
          zlib.decompress(r3) == data[:20000], zlib.decompress(r4) == data)
    show('copy after flush', lambda: c.copy())
    show('__copy__ after flush', lambda: c.__copy__())
    show('__deepcopy__ after flush', lambda: c.__deepcopy__(None))
    show('copy of a copy', lambda: digest(c2.copy().flush()))
c = zlib.compressobj(wbits=31)
c.compress(TEXT[:100])
c.flush(zlib.Z_SYNC_FLUSH)
c5 = c.copy()
print(digest(c.flush()), digest(c5.compress(b'x') + c5.flush()))
c = zlib.compressobj()
c.compress(TEXT)
c6 = c.copy()
c.flush(zlib.Z_FULL_FLUSH)
print(digest(c6.flush()), digest(c.flush()))
z = zlib.compress(data)
for split, max_length in ((1000, 0), (3000, 1000), (len(z) - 10, 0), (2, 0), (0, 0)):
    d = zlib.decompressobj()
    p = d.decompress(z[:split], max_length)
    d2 = d.copy()
    d3 = d.__copy__()
    d4 = d.__deepcopy__({})
    print(type(d2).__name__, len(p), len(d.unconsumed_tail), d2.unconsumed_tail == d.unconsumed_tail, d2.unused_data, d2.eof)
    q1 = d.decompress(d.unconsumed_tail + z[split:]) + d.flush()
    q2 = d2.decompress(d2.unconsumed_tail + z[split:]) + d2.flush()
    q3 = d3.decompress(d3.unconsumed_tail + z[split:split + 500])
    q4 = d4.flush()
    print(p + q1 == data, p + q2 == data, len(q3), len(q4), d.eof, d2.eof, d3.eof, d4.eof)
    show('decompress copy after flush', lambda: d.copy())
    show('copy after partial flush', lambda: type(d4.copy()).__name__)
d = zlib.decompressobj()
d.decompress(z + b'tail')
d5 = d.copy()
print(d5.eof, d5.unused_data, d5.decompress(b'x'), d5.unused_data, d.unused_data)
show('flush of copy at eof', lambda: d5.flush())
show('copy of flushed copy', lambda: d5.copy())
print(d.flush(), d.eof)
d = zlib.decompressobj(zdict=b'dictionary')
d6 = d.copy()
c = zlib.compressobj(zdict=b'dictionary')
zd = c.compress(b'dictionary dictionary') + c.flush()
print(d6.decompress(zd), d.decompress(zd))
d = zlib.decompressobj()
bad = z[:50] + bytes([z[50] ^ 0xff]) + z[51:]
show('corrupt', lambda: d.decompress(bad))
show('copy after error', lambda: type(d.copy()).__name__)
show('decompress of copy after error', lambda: d.copy().decompress(b''))
`)
}

// TestZlibZdict compares preset dictionaries (zdict) of compression and
// decompression objects in each container: the round trips, the bytes, the
// missing and wrong dictionaries, and the arguments that are not
// buffers.
func TestZlibZdict(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
D = b'the quick brown fox jumps over the lazy dog ' * 3
data = b'the lazy dog jumps over the quick brown fox; ' * 20 + TEXT[:500]
for wbits in (15, -15, 31, 9, -9, 47):
    def make():
        c = zlib.compressobj(6, zlib.DEFLATED, wbits, zdict=D)
        return c.compress(data) + c.flush()
    show('compress %d' % wbits, lambda: digest(make()))
    try:
        z = make()
    except Exception:
        z = zlib.compress(data, wbits=wbits if wbits != 47 else 15)
    show('round trip %d' % wbits, lambda: zlib.decompressobj(wbits, zdict=D).decompress(z) == data)
    show('round trip memoryview %d' % wbits, lambda: zlib.decompressobj(wbits, memoryview(D)).decompress(z) == data)
    show('no zdict %d' % wbits, lambda: zlib.decompressobj(wbits).decompress(z))
    show('wrong zdict %d' % wbits, lambda: zlib.decompressobj(wbits, zdict=D[::-1]).decompress(z))
    show('empty zdict %d' % wbits, lambda: zlib.decompressobj(wbits, zdict=b'').decompress(z))
    show('zlib.decompress %d' % wbits, lambda: zlib.decompress(z, wbits))
    show('_ZlibDecompressor raw %d' % wbits, lambda: zlib._ZlibDecompressor(wbits, D).decompress(z) == data if wbits < 0 else 'skipped')
    def pieces():
        d = zlib.decompressobj(wbits, zdict=D)
        out = []
        for i in range(len(z)):
            out.append(d.decompress(z[i:i + 1]))
        out.append(d.flush())
        return b''.join(out) == data, d.eof
    show('pieces %d' % wbits, pieces)
    def limited():
        d = zlib.decompressobj(wbits, zdict=D)
        out = [d.decompress(z, 3)]
        while d.unconsumed_tail:
            out.append(d.decompress(d.unconsumed_tail, 3))
        out.append(d.flush())
        return b''.join(out) == data, len(out)
    show('limited %d' % wbits, limited)
def empty_dict():
    c = zlib.compressobj(zdict=b'')
    return c.compress(b'abc') + c.flush()
show('compress empty zdict', lambda: empty_dict().hex())
show('decompress empty zdict', lambda: zlib.decompressobj(zdict=b'').decompress(empty_dict()))
show('decompress empty zdict without', lambda: zlib.decompressobj().decompress(empty_dict()))
show('decompress empty zdict function', lambda: zlib.decompress(empty_dict()))
for bad in ('abc', None, 1, [b'x']):
    show('compressobj zdict %r' % (bad,), lambda: zlib.compressobj(zdict=bad))
    show('decompressobj zdict %r' % (bad,), lambda: zlib.decompressobj(zdict=bad))
    show('decompressobj raw zdict %r' % (bad,), lambda: zlib.decompressobj(-15, zdict=bad))
    show('_ZlibDecompressor zdict %r' % (bad,), lambda: zlib._ZlibDecompressor(15, bad))
    show('_ZlibDecompressor raw zdict %r' % (bad,), lambda: zlib._ZlibDecompressor(-15, bad))
big = RAND * 20
c = zlib.compressobj(9, zdict=big)
zb = c.compress(big[:30000]) + c.flush()
print(digest(zb), zlib.decompressobj(zdict=big).decompress(zb) == big[:30000])
c = zlib.compressobj(9, wbits=9, zdict=big)
zb = c.compress(big[:3000]) + c.flush()
print(digest(zb), zlib.decompressobj(9, zdict=big).decompress(zb) == big[:3000])
c = zlib.compressobj(zdict=D)
c.compress(b'abc')
show('zdict object after compress', lambda: (c.flush().hex(), c.copy()))
`)
}

// TestZlibDecompressor compares zlib._ZlibDecompressor (gzip's and
// zipfile's decompressor): needs_input, eof and unused_data with each
// max_length, input fed in pieces as gzip feeds it and regardless of
// needs_input (the input buffer), errors and arguments.
func TestZlibDecompressor(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
data = INPUTS[6][1]
for wbits, cw in ((15, 15), (31, 31), (-15, -15), (47, 15), (47, 31), (0, 15), (9, 9), (32, 9), (25, 31), (-9, -9)):
    z = zlib.compress(data, wbits=cw)
    d = zlib._ZlibDecompressor(wbits)
    print(d.eof, d.needs_input, d.unused_data)
    show('whole %d %d' % (wbits, cw), lambda: d.decompress(z) == data)
    print(d.eof, d.needs_input, d.unused_data)
    show('after eof', lambda: d.decompress(b'x'))
    show('after eof empty', lambda: d.decompress(b''))
    print(d.eof, d.needs_input, d.unused_data)
z = zlib.compress(data)
for max_length in (1, 10, 1000, 16384, 20000, len(data), 100000, -1, -5):
    d = zlib._ZlibDecompressor()
    out = [d.decompress(z, max_length)]
    states = [(len(out[-1]), d.needs_input, d.eof)]
    n = 0
    while not d.eof and n < 100000:
        out.append(d.decompress(b'', max_length))
        states.append((len(out[-1]), d.needs_input, d.eof))
        n += 1
    print(max_length, b''.join(out) == data, len(states), zlib.crc32(repr(states).encode()), states[:3], states[-2:], d.unused_data)
d = zlib._ZlibDecompressor()
print([d.decompress(z, 0) for i in range(3)], d.needs_input, d.eof)
print(d.decompress(z[:0], 5), d.needs_input, d.eof)
# input in pieces as gzip reads it
for size in (1, 7, 300, 5000):
    for max_length in (-1, 1, 50, 3000):
        d = zlib._ZlibDecompressor()
        out = []
        states = []
        i = 0
        steps = 0
        while not d.eof and steps < 200000:
            steps += 1
            if d.needs_input:
                chunk = (z + b'TRAILER')[i:i + size]
                i += size
                if not chunk:
                    break
            else:
                chunk = b''
            out.append(d.decompress(chunk, max_length))
            states.append((len(out[-1]), d.needs_input))
        print(size, max_length, b''.join(out) == data, d.eof, d.needs_input, len(states), zlib.crc32(repr(states).encode()), d.unused_data)
# input fed whatever needs_input says
for size in (1, 3, 100, 2000):
    for max_length in (-1, 2, 77, 5000):
        d = zlib._ZlibDecompressor()
        out = []
        states = []
        src = z + b'TRAILER' * 3
        try:
            for i in range(0, len(src), size):
                out.append(d.decompress(src[i:i + size], max_length))
                states.append((len(out[-1]), d.needs_input, d.eof))
            while not d.eof:
                out.append(d.decompress(b'', max_length))
                states.append((len(out[-1]), d.needs_input, d.eof))
        except EOFError as e:
            states.append(str(e))
        print(size, max_length, b''.join(out) == data, d.eof, len(states), zlib.crc32(repr(states).encode()), states[-1], d.unused_data)
# unused data
d = zlib._ZlibDecompressor()
print(d.decompress(z + b'tail') == data, d.eof, d.needs_input, d.unused_data)
d = zlib._ZlibDecompressor()
print(d.decompress(z + b'tail', 10), d.unused_data, d.needs_input)
print(len(d.decompress(b'more', 100000)), d.unused_data, d.needs_input, d.eof)
d = zlib._ZlibDecompressor()
print(len(d.decompress(z[:-3])), d.eof, d.needs_input, d.unused_data)
print(len(d.decompress(z[-3:] + b'XY')), d.eof, d.needs_input, d.unused_data)
# truncated and corrupt input
d = zlib._ZlibDecompressor()
print(len(d.decompress(z[:len(z) // 2])), d.eof, d.needs_input)
bad = z[:50] + bytes([z[50] ^ 0xff]) + z[51:]
for ml in (-1, 10):
    d = zlib._ZlibDecompressor()
    show('corrupt %d' % ml, lambda: len(d.decompress(bad, ml)))
    show('corrupt again', lambda: d.decompress(b'abc'))
    print(d.eof, d.needs_input, d.unused_data)
d = zlib._ZlibDecompressor()
show('garbage', lambda: d.decompress(b'garbage'))
show('garbage again', lambda: d.decompress(b''))
d = zlib._ZlibDecompressor(31)
show('zlib as gzip', lambda: d.decompress(z))
# a dictionary the zlib container asks for: the method returns NULL
# without an exception, which the call turns into a SystemError (each call
# runs once, so that CPython's call is not specialized, which would give
# the SystemError another message)
c = zlib.compressobj(zdict=b'dictionary')
zd = c.compress(b'dictionary dictionary dictionary') + c.flush()
try:
    zlib._ZlibDecompressor(15, b'dictionary').decompress(zd)
except SystemError as e:
    print('SystemError', mask(str(e)))
d = zlib._ZlibDecompressor()
try:
    d.decompress(zd)
except SystemError as e:
    print('SystemError', mask(str(e)))
print(d.eof, d.needs_input, d.unused_data)
# arguments
d = zlib._ZlibDecompressor()
show('decompress()', lambda: d.decompress())
show('decompress(data=, max_length=)', lambda: d.decompress(data=z, max_length=5))
show('decompress(max_length=)', lambda: d.decompress(max_length=5))
show('decompress str', lambda: d.decompress('abc'))
show('decompress 3 args', lambda: d.decompress(b'', 1, 2))
show('decompress max_length str', lambda: d.decompress(b'', 'x'))
show('decompress max_length big', lambda: d.decompress(b'', 2**63))
show('decompress foo=', lambda: d.decompress(b'', foo=1))
show('decompress memoryview', lambda: d.decompress(memoryview(z)[5:]))
for args, kwargs in (((), {}), ((15,), {}), ((-15, b''), {}), ((), {'wbits': 31}), ((), {'zdict': b'x'}),
                     ((100,), {}), ((-16,), {}), ((7,), {}), (('x',), {}), ((1, 2, 3), {}), ((), {'foo': 1}),
                     ((2**40,), {}), ((-2**40,), {}), ((1.5,), {}), ((15,), {'wbits': 15}), ((), {'wbits': None})):
    show('_ZlibDecompressor%r%r' % (args, kwargs), lambda: type(zlib._ZlibDecompressor(*args, **kwargs)).__name__)
show('new', lambda: type(zlib._ZlibDecompressor.__new__(zlib._ZlibDecompressor)).__name__)
show('new bad', lambda: zlib._ZlibDecompressor.__new__(int))
`)
}

// TestZlibChecksums compares adler32 and crc32 with start values (masked
// to 32 bits) on short and long input (over 5 KiB the GIL is released),
// in pieces, and their argument errors.
func TestZlibChecksums(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
for f, default in ((zlib.adler32, 1), (zlib.crc32, 0)):
    name = f.__name__
    for data in (b'', b'a', b'abc', b'\xff' * 7, TEXT, RAND, bytes(5120), bytes(5121), RAND * 40,
                 bytes(range(256)) * 1000, b'\xff' * 100000, INPUTS[6][1]):
        print(name, len(data), f(data), f(data, default) == f(data), f(memoryview(data)) == f(data))
    for start in (0, 1, 2, 12345, 0x7fffffff, 0x80000000, 0xffffffff, 0x100000000, 0x100000001, -1, -2,
                  2**64 + 5, 2**64 - 1, -2**63, -2**70, 2**200 + 7, True, False):
        show(name + ' start ' + repr(start), lambda: f(b'abc', start))
        show(name + ' start big ' + repr(start), lambda: f(RAND * 3, start))
        show(name + ' start empty ' + repr(start), lambda: f(b'', start))
    a, b = TEXT[:7777], TEXT[7777:]
    print(name, f(b, f(a)) == f(TEXT), f(RAND * 5, f(TEXT)) == f(TEXT + RAND * 5))
    pieces = [INPUTS[6][1][i:i + 1000] for i in range(0, len(INPUTS[6][1]), 1000)]
    v = default
    for p in pieces:
        v = f(p, v)
    print(name, v == f(INPUTS[6][1]), v)
    for bad in ('abc', None, 1.5, [1], 12):
        show(name + ' data ' + repr(bad), lambda: f(bad))
    for bad in (1.5, 'x', None, b'1'):
        show(name + ' start ' + repr(bad), lambda: f(b'abc', bad))
    show(name + '()', lambda: f())
    show(name + ' 3 args', lambda: f(b'', 1, 2))
    show(name + ' data=', lambda: f(data=b''))
    show(name + ' value=', lambda: f(b'', value=1))
    show(name + ' memoryview slice', lambda: f(memoryview(TEXT)[5:500]))
    show(name + ' memoryview strided', lambda: f(memoryview(TEXT)[::2]))
`)
}

// TestZlibArguments compares the argument handling of the functions and
// methods (the clinic parsers): missing, extra and keyword arguments,
// conversions, buffers, and the descriptors' checks of self.
func TestZlibArguments(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
show('compress()', lambda: zlib.compress())
show('compress 4 args', lambda: zlib.compress(b'', 1, 2, 3))
show('compress data=', lambda: zlib.compress(data=b''))
show('compress foo=', lambda: zlib.compress(b'', foo=1))
show('compress level twice', lambda: zlib.compress(b'', 1, level=1))
show('compress level str', lambda: zlib.compress(b'', 'x'))
show('compress level big', lambda: zlib.compress(b'', 2**40))
show('compress level float', lambda: zlib.compress(b'', 1.0))
show('compress level bool', lambda: zlib.compress(b'abc', True).hex())
show('compress wbits big', lambda: zlib.compress(b'', wbits=-2**40))
show('compress str', lambda: zlib.compress('abc'))
show('compress None', lambda: zlib.compress(None))
show('compress memoryview', lambda: zlib.compress(memoryview(b'abcabc')).hex())
show('compress memoryview slice', lambda: zlib.compress(memoryview(TEXT)[100:300], 9, -9).hex())
show('compress strided', lambda: zlib.compress(memoryview(TEXT)[::3]))
show('compress level=, wbits=', lambda: zlib.compress(b'abc', wbits=-9, level=0).hex())
show('decompress()', lambda: zlib.decompress())
show('decompress 4 args', lambda: zlib.decompress(b'', 1, 2, 3))
show('decompress data=', lambda: zlib.decompress(data=b''))
show('decompress str', lambda: zlib.decompress('abc'))
show('decompress wbits=', lambda: zlib.decompress(zlib.compress(b'abc', wbits=-9), wbits=-9))
show('decompress bufsize=', lambda: zlib.decompress(zlib.compress(b'abc'), bufsize=1))
show('decompress foo=', lambda: zlib.decompress(b'', foo=1))
show('decompress memoryview', lambda: zlib.decompress(memoryview(zlib.compress(TEXT))) == TEXT)
show('compressobj 7 args', lambda: zlib.compressobj(1, 2, 3, 4, 5, 6, 7))
show('compressobj method', lambda: zlib.compressobj(method=9))
show('compressobj foo=', lambda: zlib.compressobj(foo=9))
show('compressobj kw all', lambda: zlib.compressobj(level=1, method=8, wbits=-12, memLevel=3, strategy=1, zdict=b'abc').compress(b'abc'))
show('compressobj memLevel str', lambda: zlib.compressobj(memLevel='x'))
show('compressobj strategy big', lambda: zlib.compressobj(strategy=2**31))
show('decompressobj 3 args', lambda: zlib.decompressobj(15, b'', 1))
show('decompressobj wbits str', lambda: zlib.decompressobj('x'))
show('decompressobj bad wbits', lambda: zlib.decompressobj(100))
show('decompressobj -16', lambda: zlib.decompressobj(-16))
show('decompressobj 7', lambda: zlib.decompressobj(7))
show('decompressobj kw', lambda: type(zlib.decompressobj(wbits=31, zdict=b'')).__name__)
show('decompressobj foo=', lambda: zlib.decompressobj(foo=1))
c = zlib.compressobj()
show('c.compress()', lambda: c.compress())
show('c.compress(data=)', lambda: c.compress(data=b''))
show('c.compress str', lambda: c.compress('abc'))
show('c.compress 2 args', lambda: c.compress(b'', b''))
show('c.compress memoryview', lambda: c.compress(memoryview(b'abc')))
show('c.flush 2 args', lambda: c.flush(1, 2))
show('c.flush str', lambda: c.flush('x'))
show('c.flush(mode=)', lambda: c.flush(mode=2))
show('c.flush big', lambda: c.flush(2**40))
show('c.copy(1)', lambda: c.copy(1))
show('c.copy(x=1)', lambda: c.copy(x=1))
show('c.__copy__(1)', lambda: c.__copy__(1))
show('c.__copy__(x=1)', lambda: c.__copy__(x=1))
show('c.__deepcopy__()', lambda: c.__deepcopy__())
show('c.__deepcopy__(1, 2)', lambda: c.__deepcopy__(1, 2))
show('c.__deepcopy__(memo=)', lambda: c.__deepcopy__(memo={}))
d = zlib.decompressobj()
show('d.decompress()', lambda: d.decompress())
show('d.decompress(data=)', lambda: d.decompress(data=b''))
show('d.decompress 3 args', lambda: d.decompress(b'', 1, 2))
show('d.decompress(b"", -1)', lambda: d.decompress(b'', -1))
show('d.decompress(b"", max_length=-1)', lambda: d.decompress(b'', max_length=-1))
show('d.decompress(b"", max_length="x")', lambda: d.decompress(b'', max_length='x'))
show('d.decompress(b"", max_length=2**63)', lambda: d.decompress(b'', max_length=2**63))
show('d.decompress(b"", foo=1)', lambda: d.decompress(b'', foo=1))
show('d.decompress str', lambda: d.decompress('abc'))
show('d.flush(length=5)', lambda: d.flush(length=5))
show('d.flush(1, 2)', lambda: d.flush(1, 2))
show('d.copy(1)', lambda: d.copy(1))
show('d.__copy__(x=1)', lambda: d.__copy__(x=1))
show('d.__deepcopy__()', lambda: d.__deepcopy__())
show('unbound compress', lambda: type(c).compress(c, b'abc'))
show('unbound wrong self', lambda: type(c).compress(d, b''))
show('unbound no args', lambda: type(c).compress())
show('unbound decompress', lambda: type(d).decompress(c, b''))
show('unbound copy', lambda: type(d).copy(c))
show('_ZlibDecompressor.decompress wrong self', lambda: zlib._ZlibDecompressor.decompress(d, b''))
show('error()', lambda: zlib.error())
show('error args', lambda: zlib.error('a', 1).args)
show('raise error', lambda: zlib.decompress(b'\x00\x00'))
`)
}

// TestZlibLarge compares a few megabytes of data, whose output grows
// the blocks output buffer past its first blocks, with max_length values
// at the block boundaries.
func TestZlibLarge(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
big = bytes(3 * 1024 * 1024) + TEXT * 10 + RAND * 50 + bytes(range(256)) * 4000
print(len(big), zlib.crc32(big), zlib.adler32(big), zlib.crc32(big, 12345), zlib.adler32(big, 12345))
for level in (0, 1, 6, 9):
    z = zlib.compress(big, level)
    print(level, digest(z))
    print(zlib.decompress(z) == big)
z = zlib.compress(big, 1)
for bufsize in (1, 100000, len(big), len(big) * 2):
    print(bufsize, zlib.decompress(z, bufsize=bufsize) == big)
d = zlib.decompressobj()
out = d.decompress(z, 100000)
print(len(out), len(d.unconsumed_tail))
out2 = d.decompress(d.unconsumed_tail, 3 * 1024 * 1024)
print(len(out2), len(d.unconsumed_tail))
out3 = d.decompress(d.unconsumed_tail)
print(len(out3), d.eof, out + out2 + out3 == big)
d = zlib.decompressobj()
print(d.decompress(z) == big, d.eof)
for max_length in (32768, 32769, 98304, 98305, 360448, 1000000):
    d = zlib.decompressobj()
    out = d.decompress(z, max_length)
    print(max_length, len(out), len(d.unconsumed_tail), out == big[:len(out)])
d = zlib.decompressobj()
print(len(d.decompress(z[:len(z) // 2])), len(d.flush(1)), len(d.flush()))
c = zlib.compressobj(6)
parts = [c.compress(big[i:i + 1000000]) for i in range(0, len(big), 1000000)]
parts.append(c.flush())
print([len(p) for p in parts], digest(b''.join(parts)))
c = zlib.compressobj(0)
parts = [c.compress(big[i:i + 100000]) for i in range(0, len(big), 100000)]
parts.append(c.flush())
print(len(parts), zlib.crc32(repr([len(p) for p in parts]).encode()), digest(b''.join(parts)))
d = zlib._ZlibDecompressor()
out = d.decompress(z)
print(out == big, d.eof, d.needs_input)
d = zlib._ZlibDecompressor()
outs = [d.decompress(z[:100000], 2**20)]
while not d.eof:
    outs.append(d.decompress(z[100000:] if d.needs_input else b'', 2**20))
print([len(o) for o in outs], b''.join(outs) == big)
`)
}

// TestZlibThreads compares compression and decompression in several
// threads: objects of their own, and a compression object and a
// decompression object shared by all of them, whose locks (ENTER_ZLIB)
// order the calls while the GIL is released around zlib's. The calls on
// the shared compressor all compress the same block, so each output is
// the same whichever thread makes it, and the program prints them
// sorted.
func TestZlibThreads(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
import _thread
lock = _thread.allocate_lock()
BLOCK = lcg(40000, 7)
c = zlib.compressobj(6)
shared_z = zlib.compress(TEXT * 20, 1)
d = zlib.decompressobj()
first = d.decompress(shared_z, 1000)
outputs = []
results = {}
def worker(i, finished):
    mine = []
    for k in range(8):
        mine.append(c.compress(BLOCK))
    data = RAND * (i + 1) + TEXT * i
    z = zlib.compress(data, i % 10)
    d2 = zlib.decompressobj()
    out = d2.decompress(z, 1000)
    while d2.unconsumed_tail:
        out += d2.decompress(d2.unconsumed_tail, 5000)
    out += d2.flush()
    zd = zlib._ZlibDecompressor()
    out2 = zd.decompress(z, 3000)
    while not zd.eof:
        out2 += zd.decompress(b'', 3000)
    copies = []
    for k in range(3):
        d3 = d.copy()
        copies.append(first + d3.decompress(d3.unconsumed_tail) == TEXT * 20)
    with lock:
        outputs.extend(mine)
        results[i] = (len(z), zlib.crc32(z), out == data, out2 == data, zlib.crc32(data * 3), zlib.adler32(data * 3), copies)
    finished.release()
waits = []
for i in range(6):
    finished = _thread.allocate_lock()
    finished.acquire()
    waits.append(finished)
    _thread.start_new_thread(worker, (i, finished))
for w in waits:
    w.acquire()
for i in sorted(results):
    print(i, results[i])
tail = c.flush()
print(len(outputs), sum(len(o) for o in outputs), len(tail))
print(sorted((len(o), zlib.crc32(o)) for o in outputs))
`)
}

// TestZlibKeptBlock compares outputs and tails at the sizes where the module
// changes between its kept block, blocks of its own, copies and shared memory.
// The results of all calls are looked at again after the last one: none may
// change when the block is used again.
func TestZlibKeptBlock(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
kept = []
def keep(label, *values):
    kept.append((label, values))
    print(label, [digest(v) if isinstance(v, bytes) else v for v in values])
SOURCE = TEXT * 6
SIZES = (0, 1, 2, 200, 16383, 16384, 16385, 32767, 32768, 32769, 98303, 98304, 98305)
for n in SIZES:
    data = SOURCE[:n]
    z = zlib.compress(data)
    raw = lcg(n, 3)
    keep('compress', z, zlib.compress(raw), zlib.decompress(zlib.compress(raw)) == raw)
    keep('decompress', zlib.decompress(z))
    for bufsize in (1, 16384, 32768, 32769):
        keep('bufsize', zlib.decompress(z, bufsize=bufsize))
    for rest in (0, 1, 2, 300, 4095, 4096, 5000, 70000, 262144):
        for kind in (bytes, bytearray, memoryview, type('B', (bytes,), {})):
            d = zlib.decompressobj()
            out = d.decompress(kind(z + RAND * (rest // 4096) + RAND[:rest % 4096]))
            keep('rest', out, d.unused_data, d.unconsumed_tail, d.eof, type(d.unused_data) is bytes)
        again = d.decompress(b'more')
        keep('again', again, d.unused_data, d.copy().unused_data, d.flush(), d.unused_data)
    for most in (1, 1000, 32767, 32768, 32769, 98304):
        d = zlib.decompressobj()
        parts = [d.decompress(z + RAND, most)]
        tails = [d.unconsumed_tail]
        while d.unconsumed_tail and not d.eof and len(parts) < 40:
            parts.append(d.decompress(d.unconsumed_tail, most))
            tails.append(d.unconsumed_tail)
        keep('most', len(parts), *parts[-3:], *tails[-3:], d.unused_data, d.flush(), d.unused_data)
    c = zlib.compressobj()
    keep('compressobj', c.compress(raw), c.compress(raw), c.flush(zlib.Z_FULL_FLUSH), c.copy().flush(), c.compress(data), c.flush())
    # a stream in pieces: the window is needed until the end
    d = zlib.decompressobj()
    keep('pieces', *[d.decompress(z[i:i + 50 + n // 20]) for i in range(0, len(z), 50 + n // 20)], d.eof, d.unused_data)
# many streams in one block
members = [zlib.compress(SOURCE[i * 100:i * 5000]) for i in range(40)]
data = b''.join(members)
while data:
    d = zlib.decompressobj()
    keep('member', d.decompress(data), d.unused_data)
    data = d.unused_data
for bad in (b'x', z[:-1] + b'?', z[:100] + b'?????' + z[105:]):
    show('bad', lambda: zlib.decompress(bad))
    show('bad', lambda: zlib.decompressobj().decompress(bad))
keep('after', zlib.decompress(z))
for label, values in kept:
    print(label, [digest(v) if isinstance(v, bytes) else v for v in values])
`)
}

// TestZlibChunks compares what the streams consume when the input comes in
// chunks, with and without a limit of the output.
func TestZlibChunks(t *testing.T) {
	checkZlibProgram(t, zlibPrelude+`
import sys, pickle, copy
SOURCE = TEXT * 2 + RAND * 2
def make(n, wbits):
    c = zlib.compressobj(6, zlib.DEFLATED, wbits)
    return c.compress(SOURCE[:n]) + c.flush()
for wbits in (-15, 15, 31, -9, 9, 25):
    for n in (0, 1, 700, 50000):
        z = make(n, wbits)
        for size in (1, 7, 4096, 65536):
            for most in (0, 1, 500, 40000):
                if size * max(most, 1) < 7 and n > 700:
                    continue
                d = zlib.decompressobj(wbits)
                data = z + RAND * 3
                seen = 0
                total = 0
                for i in range(0, len(z) + 3 * size, size):
                    chunk = data[i:i + size]
                    while True:
                        out = d.decompress(chunk, most)
                        total += len(out)
                        seen = zlib.crc32(repr((digest(out), d.eof, digest(d.unused_data), digest(d.unconsumed_tail))).encode(), seen)
                        if i == size * 2 and total % 3 == 0:
                            e = d.copy()
                            seen = zlib.crc32(repr((digest(e.flush()), e.eof, digest(e.unused_data), digest(e.unconsumed_tail))).encode(), seen)
                        chunk = d.unconsumed_tail
                        if not chunk or d.eof:
                            break
                e = copy.copy(d)
                print(wbits, n, size, most, total, seen, d.eof, digest(d.unused_data), digest(d.unconsumed_tail))
                print(digest(e.flush()), digest(e.decompress(b'') if e.eof == False else b''), digest(e.unused_data), digest(d.flush()), digest(d.unused_data), d.eof)
                show('late', lambda: e.copy().unused_data == e.unused_data)
                show('later', lambda: d.decompress(b'xyz', most))
z = make(50000, 15) + RAND * 15
d = zlib.decompressobj()
d.decompress(z)
u = d.unused_data
print(u is d.unused_data, d.unconsumed_tail is b'', len(u), sys.getsizeof(u) - sys.getsizeof(b''), pickle.loads(pickle.dumps(u)) == u, u == RAND * 15)
print(hash(u) == hash(RAND * 15), {u: 1}[RAND * 15], u[:4] + u[-4:], bytes(u) is u, bytearray(u) == u, u.find(RAND[4000:]), u + b'x' == RAND * 15 + b'x')
m = bytearray(z)
for kind in (lambda: m, lambda: memoryview(m), lambda: memoryview(m)[:]):
    d = zlib.decompressobj()
    d.decompress(kind())
    u = d.unused_data
    m[-5:] = b'12345'
    print(digest(u), digest(d.unused_data))
    m[-5:] = z[-5:]
d = zlib.decompressobj()
print(d.decompress(z, 100)[-20:], len(d.unconsumed_tail), sys.getsizeof(d.unconsumed_tail) - sys.getsizeof(b''), d.unused_data is b'')
`)
}

// TestZlibFirstBlock: the kept block is given back, a second call at the same
// time makes its own, and a collection drops it.
func TestZlibFirstBlock(t *testing.T) {
	ts := newInitializedThreadState(t)
	var slot weak.Pointer[firstBlock]
	var out, other []byte
	a, b := _BlocksOutputBuffer{scratch: &slot}, _BlocksOutputBuffer{scratch: &slot}
	_BlocksOutputBuffer_InitAndGrow(ts, &a, -1, &out)
	_BlocksOutputBuffer_InitWithSize(ts, &b, 100, &other)
	if len(out) != 32<<10 || len(other) != 100 || &out[0] == &other[0] || slot.Value() != nil {
		t.Fatal("two calls share a block")
	}
	copy(out, "abc")
	res := _BlocksOutputBuffer_Finish(ts, &a, len(out)-3)
	if slot.Value() == nil || &slot.Value()[0] != &out[0] {
		t.Error("the block was not kept")
	}
	copy(out, "xyz")
	if s := PyBytes_AS_STRING(res); s != "abc" {
		t.Errorf("the result is %q", s)
	}
	_BlocksOutputBuffer_OnError(&b)
	if slot.Value() == nil || &slot.Value()[0] != &other[0] {
		t.Error("the last block was not kept")
	}
	out, other = nil, nil
	runtime.GC()
	if slot.Value() != nil {
		t.Error("a collection keeps the block")
	}
}

// TestZlibTail: what shares the memory of the input and what does not.
func TestZlibTail(t *testing.T) {
	ts := newInitializedThreadState(t)
	for _, c := range []struct {
		size, n int
		shared  bool
	}{{65536, 65000, true}, {65536, 32768, true}, {65536, 32767, false}, {262144, 262000, true}, {262145, 262000, false}, {4096, 4095, false}, {4097, 4096, true}} {
		b := bytesFromSlice(make([]byte, c.size))
		var view Py_buffer
		getSimpleBuffer(ts, b, &view)
		tail := zlibTail(&view, c.n)
		s, whole := PyBytes_AS_STRING(tail), PyBytes_AS_STRING(b)
		if shared := unsafe.StringData(s) == unsafe.StringData(whole[c.size-c.n:]); len(s) != c.n || shared != c.shared {
			t.Errorf("the last %d of %d bytes: length %d, shared %v", c.n, c.size, len(s), shared)
		}
	}
}
