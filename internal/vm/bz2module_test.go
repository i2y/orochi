package vm

// Tests of bz2module.go: Python programs that use the bz2 module run
// with orochi and with CPython 3.14, whose outputs must be the same.
// (After zlibmodule_test.go, whose harness is the same without the
// start-up fallback: the start-up imports bz2.)

import (
	"testing"
)

// bz2Prelude imports the modules and defines the helpers of the test
// programs: show(label, f) prints repr(f()), or the type and message of
// the exception f raises, with the addresses in reprs masked (" at 0x?");
// digest(b) describes a bytes object, in full when it is short, else by
// its length, its checksums and its ends; lcg(n, seed) makes n bytes that
// do not compress well; INPUTS are the inputs that most programs
// compress.
const bz2Prelude = `import bz2, zlib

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
    out = []
    x = seed
    for i in range(n):
        x = (x * 1103515245 + 12345) & 0x7fffffff
        out.append((x >> 16) & 255)
    return bytes(out)

RAND = lcg(4096, 1)
TEXT = ' '.join(str(i * i % 1000) + ('abc' if i % 7 == 0 else 'xy') for i in range(3000)).encode()
RUNS = b'a' * 5000 + b'b' * 3000 + b'c' * 7000 + b'ab' * 4000
# more than 900 kB, so that compression crosses blocks even at level 9
BIG = (TEXT * 60 + RAND * 20 + bytes(100000) + RUNS * 5)[:950000] + TEXT[:20000]
INPUTS = [
    ('empty', b''),
    ('one', b'a'),
    ('short', b'hello, hello, hello world'),
    ('text', TEXT),
    ('rand', RAND),
    ('runs', RUNS),
    ('zeros', bytes(70000)),
    ('mixed', RAND[:1000] + TEXT[:9000] + bytes(5000) + RAND[1000:3000] + TEXT),
    ('big', BIG),
]
`

// TestBZ2Module compares the module, its types and their attributes,
// docstrings and text signatures.
func TestBZ2Module(t *testing.T) {
	checkSameAsCPython(t, bz2Prelude+`
print(bz2.__name__)
import _bz2
print(_bz2.__name__, repr(_bz2.__doc__))
print(sorted(n for n in dir(_bz2) if not n.startswith('__')))
c = bz2.BZ2Compressor()
d = bz2.BZ2Decompressor()
for tp in (type(c), type(d)):
    print(tp, tp.__name__, tp.__qualname__, tp.__module__, tp.__mro__)
    print(repr(tp.__doc__), repr(getattr(tp, '__text_signature__', '?')))
    print(tp.__basicsize__, tp.__itemsize__, tp.__weakrefoffset__, tp.__dictoffset__)
    print(sorted(k for k in tp.__dict__ if k != '__module__'))
    for name in sorted(tp.__dict__):
        if name in ('__module__', '__doc__', '__new__'):
            continue
        m = tp.__dict__[name]
        print(' ', name, type(m).__name__, repr(m.__doc__), repr(getattr(m, '__text_signature__', '?')))
print(type(c.compress).__name__, type(d.decompress).__name__)
show('BZ2Compressor()', lambda: type(c)())
def subclass(base):
    class X(base):
        pass
    return X
show('subclass Compressor', lambda: subclass(type(c)))
show('subclass Decompressor', lambda: subclass(type(d)))
show('pickle comp', lambda: __import__('pickle').dumps(c))
show('pickle decomp', lambda: __import__('pickle').dumps(d))
show('copy comp', lambda: __import__('copy').copy(c))
show('setattr comp', lambda: setattr(c, 'x', 1))
show('setattr eof', lambda: setattr(d, 'eof', True))
show('delattr eof', lambda: d.__delattr__('eof'))
print('baz-level names:', bz2.BZ2Compressor is type(c), bz2.BZ2Decompressor is type(d))
`)
}

// TestBZ2CompressBytes compares the compressed bytes of every input at
// every compression level.
func TestBZ2CompressBytes(t *testing.T) {
	checkSameAsCPython(t, bz2Prelude+`
for name, data in INPUTS:
    for level in range(1, 10):
        print(name, level, digest(bz2.compress(data, level)))
print('default-level', digest(bz2.compress(TEXT)))
`)
}

// TestBZ2IncrementalCompress compares incremental compression with flush
// points, empty chunks and the compressed output reassembled.
func TestBZ2IncrementalCompress(t *testing.T) {
	checkSameAsCPython(t, bz2Prelude+`
for name, data in INPUTS:
    for level in (1, 5, 9):
        c = bz2.BZ2Compressor(level)
        parts = []
        pos = 0
        step = 997
        while pos < len(data):
            parts.append(c.compress(data[pos:pos+step]))
            pos += step
            parts.append(c.compress(b''))
        parts.append(c.flush())
        print(name, level, digest(b''.join(parts)))
# compresslevel as positional and attribute checks
c = bz2.BZ2Compressor(9)
print(c.compress(b'x'), c.compress(b''))
print(c.flush().hex())
c = bz2.BZ2Compressor(1)
print(digest(c.compress(TEXT) + c.compress(RAND) + c.flush()))
`)
}

// TestBZ2DecompressBits compares decompression in one shot, in pieces,
// and with max_length sequences, watching eof, needs_input and
// unused_data.
func TestBZ2DecompressBits(t *testing.T) {
	checkSameAsCPython(t, bz2Prelude+`
for name, data in INPUTS[:6]:
    comp = bz2.compress(data)
    print(name, digest(bz2.decompress(comp)))
    # byte at a time
    d = bz2.BZ2Decompressor()
    out = []
    states = []
    for i in range(len(comp)):
        out.append(d.decompress(comp[i:i+1]))
        if i % 977 == 0:
            states.append((d.eof, d.needs_input, len(d.unused_data)))
    states.append((d.eof, d.needs_input, len(d.unused_data)))
    print(name, digest(b''.join(out)), states)
    # max_length
    d = bz2.BZ2Decompressor()
    out = []
    mls = []
    chunk = d.decompress(comp, max_length=100)
    out.append(chunk)
    mls.append((len(chunk), d.eof, d.needs_input))
    while not d.eof and len(out) < 100000:
        chunk = d.decompress(b'', max_length=100)
        out.append(chunk)
        if len(out) < 4 or not chunk:
            mls.append((len(chunk), d.eof, d.needs_input))
        if len(out) > 10000:
            break
    print(name, 'ml', digest(b''.join(out)), mls[:8], d.eof)
    # max_length of the whole input then zero
    d = bz2.BZ2Decompressor()
    r = d.decompress(comp, max_length=len(data) + 1000)
    print(name, 'mlbig', len(r), d.eof, d.needs_input)
    # max_length=0
    d = bz2.BZ2Decompressor()
    r0 = d.decompress(comp, max_length=0)
    print(name, 'ml0', len(r0), d.needs_input, d.eof)
    while not d.eof:
        d.decompress(b'', max_length=100)
    print(name, 'ml0fin', d.eof, len(d.unused_data))
`)
}

// TestBZ2Concatenated compares concatenated streams through
// bz2.decompress and BZ2File, and trailing garbage.
func TestBZ2Concatenated(t *testing.T) {
	checkSameAsCPython(t, bz2Prelude+`
import io, os, tempfile
two = bz2.compress(b'first') + bz2.compress(b'second')
print(digest(bz2.decompress(two)))
three = bz2.compress(b'x') + bz2.compress(b'') + bz2.compress(b'yz')
print(digest(bz2.decompress(three)))
show('garbage-end', lambda: bz2.decompress(bz2.compress(b'ok') + b'garbage'))
show('garbage-only', lambda: bz2.decompress(b'garbage'))
show('empty-stream-mid', lambda: bz2.decompress(bz2.compress(b'') + bz2.compress(b'')))
# unused_data chains through the decompressor object
d = bz2.BZ2Decompressor()
out = d.decompress(two)
print(out, d.eof, len(d.unused_data))
d2 = bz2.BZ2Decompressor()
out2 = d2.decompress(d.unused_data)
print(out2, d2.eof, d2.unused_data)
# BZ2File over concatenated streams
fn = tempfile.mktemp()
with bz2.BZ2File(fn, 'w') as f:
    nm = f.name
    f.write(b'hello hello')
os.unlink(nm)
bio = io.BytesIO(two)
with bz2.BZ2File(bio, 'r') as f:
    print(f.read())
bio = io.BytesIO(two + bz2.compress(b'third'))
with bz2.BZ2File(bio, 'r') as f:
    print(f.read())
`)
}

// TestBZ2Errors compares errors: bad data, wrong types, compresslevel
// out of range, use after eof, flush and error.
func TestBZ2Errors(t *testing.T) {
	checkSameAsCPython(t, bz2Prelude+`
for lvl in (0, 10, -1, 100):
    show('level %d' % lvl, lambda lvl=lvl: bz2.BZ2Compressor(lvl))
show('level str', lambda: bz2.BZ2Compressor('9'))
show('level float', lambda: bz2.BZ2Compressor(9.0))
show('level none', lambda: bz2.BZ2Compressor(None))
show('level kwargs', lambda: bz2.BZ2Compressor(compresslevel=9))
show('level 2args', lambda: bz2.BZ2Compressor(9, 9))
show('compresslevel kw bz2.compress', lambda: bz2.compress(b'x', compresslevel=3)[-4:].hex())
show('compress wrong type', lambda: bz2.compress('x'))
show('compress int', lambda: bz2.compress(1))
show('func compress kw level 0', lambda: bz2.compress(b'x', 0))
show('func compress kw level 10', lambda: bz2.compress(b'x', 10))
c = bz2.BZ2Compressor()
show('comp str', lambda: c.compress('x'))
show('comp int', lambda: c.compress(42))
show('comp list', lambda: c.compress([1]))
print('comp memoryview', len(c.compress(memoryview(b'abc'))))
print('comp bytearray', len(c.compress(bytearray(b'abc'))))
c.compress(b'x')
c.flush()
show('compress after flush', lambda: c.compress(b'x'))
show('flush twice', lambda: c.flush())
d = bz2.BZ2Decompressor()
show('decomp str', lambda: d.decompress('x'))
show('decomp int', lambda: d.decompress(0))
show('junk', lambda: bz2.decompress(b'not bzip2 data at all'))
show('empty input', lambda: bz2.decompress(b''))
comp = bz2.compress(b'hello world')
show('truncated', lambda: bz2.decompress(comp[:len(comp)//2]))
show('truncated1', lambda: bz2.decompress(comp[:1]))
show('bad magic', lambda: bz2.decompress(b'X' + comp[1:]))
show('bad level digit', lambda: bz2.decompress(comp[:3] + b'0' + comp[4:]))
d = bz2.BZ2Decompressor()
try:
    d.decompress(b'junk junk junk junk')
except Exception as e:
    print('first error', type(e).__name__, str(e))
show('use after error', lambda: d.decompress(bz2.compress(b'x')))
d = bz2.BZ2Decompressor()
d.decompress(comp)
show('use after eof', lambda: d.decompress(b''))
show('use after eof 2', lambda: d.decompress(comp))
d = bz2.BZ2Decompressor()
show('ml str', lambda: d.decompress(comp, max_length='x'))
show('ml none', lambda: d.decompress(comp, max_length=None))
show('ml float', lambda: d.decompress(comp, max_length=1.5))
print('ml neg', len(d.decompress(comp, max_length=-100)))
d = bz2.BZ2Decompressor()
print('ml kw', len(d.decompress(data=comp, max_length=5)), d.needs_input)
show('data kw only', lambda: bz2.BZ2Decompressor().decompress(data=comp))
show('decomp noargs', lambda: bz2.BZ2Decompressor().decompress())
show('decomp 3args', lambda: bz2.BZ2Decompressor().decompress(comp, 1, 2))
show('decomp bad kw', lambda: bz2.BZ2Decompressor().decompress(comp, mximum=1))
show('bool max_length', lambda: len(bz2.BZ2Decompressor().decompress(comp, max_length=True)))
`)
}

// TestBZ2CorruptChunking is a regression test for a fast Huffman decode
// experiment which consumed compressed input earlier than CPython. That
// made a block's output appear in an earlier decompress call for some
// chunk sizes. The exact stream below must produce the same output before
// the same error at every input chunking.
func TestBZ2CorruptChunking(t *testing.T) {
	checkSameAsCPython(t, bz2Prelude+`
bad = bytes.fromhex('425a6838314159265359b462cf9c011fd5c8430200400002004000400020005066804d5264ca5002da5082e2a005bd4a00585400be2ee48a70a12168c59f38')
for step in (1, 2, 3, 4, 7, 19, len(bad)):
    d = bz2.BZ2Decompressor()
    parts = []
    err = None
    pos = 0
    try:
        while pos < len(bad):
            parts.append(d.decompress(bad[pos:pos+step]))
            pos += step
    except Exception as e:
        err = type(e).__name__ + ': ' + str(e)
    print('corrupt-chunk', step, digest(b''.join(parts)), err, pos, d.eof, d.needs_input, len(d.unused_data))
`)
}

// TestBZ2FileCompares compares BZ2File and bz2.open behavior: reading in
// chunks, iteration, seek/tell, writing, peek, fileno errors, and the
// concatenated-stream handling of the file object.
func TestBZ2FileCompares(t *testing.T) {
	checkSameAsCPython(t, bz2Prelude+`
import io, os, tempfile
data = TEXT * 3 + b'\n' + RAND
comp = bz2.compress(data)
# read in various chunk sizes
for size in (1, 7, 100, 8192, -1):
    bio = io.BytesIO(comp)
    with bz2.BZ2File(bio, 'r') as f:
        out = []
        while True:
            b = f.read(size)
            if not b:
                break
            out.append(b)
        print('readsize', size, digest(b''.join(out)))
# iteration and readline
bio = io.BytesIO(bz2.compress(b'line1\nline2\nline3\n'))
with bz2.BZ2File(bio) as f:
    print(list(f))
bio = io.BytesIO(bz2.compress(b'line1\nline2\n'))
with bz2.BZ2File(bio) as f:
    print(f.readline(), f.readline(), f.readline())
# seek and tell
bio = io.BytesIO(comp)
with bz2.BZ2File(bio, 'r') as f:
    print(f.read(10))
    print(f.tell())
    f.seek(0)
    print(f.read(5), f.tell())
    f.seek(20)
    print(f.read(5), f.tell())
    print(f.seek(0, 2), f.tell())
    show('seek negative', lambda: f.seek(-1))
# write then read back
fn = tempfile.mktemp()
with bz2.BZ2File(fn, 'wb') as f:
    print('write ret', f.write(data[:1000]))
with bz2.BZ2File(fn, 'rb') as f:
    print('readback', digest(f.read()))
os.unlink(fn)
# bz2.open with text mode
fn = tempfile.mktemp()
with bz2.open(fn, 'wt') as f:
    f.write('hello\nworld\n')
with bz2.open(fn, 'rt') as f:
    print(repr(f.read()))
os.unlink(fn)
# empty file and junk file
fn = tempfile.mktemp()
w = open(fn, 'wb')
w.close()
with bz2.BZ2File(fn, 'rb') as f:
    show('empty file read', lambda: f.read())
os.unlink(fn)
fn = tempfile.mktemp()
w = open(fn, 'wb')
w.write(b'junk data here')
w.close()
with bz2.BZ2File(fn, 'rb') as f:
    show('junk file read', lambda: f.read())
os.unlink(fn)
# concatenated in a file
fn = tempfile.mktemp()
with open(fn, 'wb') as raw:
    raw.write(bz2.compress(b'one') + bz2.compress(b'two'))
with bz2.BZ2File(fn, 'rb') as f:
    print('concat file', f.read())
os.unlink(fn)
# mode errors
fn = tempfile.mktemp()
with bz2.BZ2File(fn, 'wb') as f:
    pass
show('write-mode read', lambda: bz2.BZ2File(fn, 'wb').read())
show('bad mode', lambda: bz2.BZ2File(fn, 'xyz'))
os.unlink(fn)
`)
}

// TestBZ2InterleavedStreams runs several compressors and decompressors at
// once, finishing them in different orders, with a stream that fails and
// one-shot calls in between: the large arrays of a finished stream are
// reused by the next one (internal/bzip2/pool.go), and no stream may see
// another's, or its own after it has finished.
func TestBZ2InterleavedStreams(t *testing.T) {
	checkSameAsCPython(t, bz2Prelude+`
datas = [TEXT, RAND, RUNS, BIG[:300000], b'x', b'']
levels = [9, 1, 5, 9, 2, 3]
comps = [bz2.compress(d, l) for d, l in zip(datas, levels)]
bad = bytearray(comps[1])
bad[len(bad) // 2] ^= 0x10
streams = [comps[0], bytes(bad), comps[2], comps[3] + b'trailing', comps[4], comps[5]]
ds = [bz2.BZ2Decompressor() for _ in streams]
cs = [bz2.BZ2Compressor(l) for l in levels]
outs = [[] for _ in streams]
couts = [[] for _ in streams]
errs = [None] * len(streams)
pos = [0] * len(streams)
for rnd in range(2000):
    live = 0
    for i, s in enumerate(streams):
        if errs[i] is None and not ds[i].eof and pos[i] < len(s):
            live += 1
            try:
                outs[i].append(ds[i].decompress(s[pos[i]:pos[i] + 700 + 13 * i]))
            except Exception as e:
                errs[i] = type(e).__name__ + ': ' + str(e)
            pos[i] += 700 + 13 * i
        if pos[i] < len(datas[i]):
            couts[i].append(cs[i].compress(datas[i][pos[i] // 2:pos[i] // 2 + 500]))
    if rnd % 3 == 0:
        bz2.decompress(comps[(rnd // 3) % len(comps)])
        bz2.compress(datas[rnd % len(datas)][:3000], 1 + rnd % 9)
    if not live:
        break
for i in range(len(streams)):
    print(i, digest(b''.join(outs[i])), errs[i], ds[i].eof, ds[i].needs_input, len(ds[i].unused_data))
    show('again %d' % i, lambda: ds[i].decompress(b'more'))
    print(i, 'flush', digest(b''.join(couts[i]) + cs[i].flush()))
    show('flush again %d' % i, lambda: cs[i].flush())
    show('compress after flush %d' % i, lambda: cs[i].compress(b'x'))
for i in range(len(comps)):
    print(i, digest(bz2.decompress(comps[i])) if i != 1 else 'skip', digest(comps[i]))
`)
}
