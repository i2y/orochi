package vm

import "testing"

// TestLZMACompressedOutputSameAsCPython compares compressed bytes by length
// and SHA-256 for the container formats, presets, checks, input shapes and
// filter chains that _lzma exposes.
func TestLZMACompressedOutputSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import lzma, hashlib, random

r = random.Random(123)

def make_data(kind, n):
    if kind == 'empty':
        return b''
    if kind == 'one':
        return b'x'
    if kind == 'zero':
        return b'\0' * n
    if kind == 'run':
        return b'A' * n
    if kind == 'rand':
        return r.randbytes(n)
    if kind == 'text':
        unit = b'The quick brown fox jumps over the lazy dog.\n'
        return (unit * (n // len(unit) + 1))[:n]
    out = bytearray()
    while len(out) < n:
        if r.randrange(3) == 0:
            out += r.randbytes(200)
        else:
            out += bytes([65 + len(out) % 20]) * r.randrange(50, 600)
    return bytes(out[:n])

def digest(blob):
    return len(blob), hashlib.sha256(blob).hexdigest()

def compress_incremental(data, fmt, chunks=None, **kwargs):
    c = lzma.LZMACompressor(format=fmt, **kwargs)
    if chunks is None:
        chunks = [max(1, len(data) // 17)] * 17
    parts = []
    pos = 0
    sizes = []
    for n in chunks:
        part = c.compress(data[pos:pos+n])
        pos += n
        parts.append(part)
        sizes.append(len(part))
    if pos < len(data):
        part = c.compress(data[pos:])
        parts.append(part)
        sizes.append(len(part))
    parts.append(c.flush())
    sizes.append(len(parts[-1]))
    return b''.join(parts), sizes

inputs = [(kind, n, make_data(kind, n)) for kind, n in [
    ('empty', 0), ('one', 1), ('zero', 10000), ('run', 100000),
    ('rand', 100000), ('text', 100000), ('mixed', 300000)]]
lz2 = {'id': lzma.FILTER_LZMA2, 'preset': 1}
for kind, n, data in inputs:
    for fmt, kwargs in [
        (lzma.FORMAT_XZ, {'preset': 1}),
        (lzma.FORMAT_ALONE, {'preset': 1}),
        (lzma.FORMAT_RAW, {'filters': [lz2]}),
    ]:
        blob, sizes = compress_incremental(data, fmt, **kwargs)
        print('input', kind, n, fmt, digest(blob), sizes)

mixed = inputs[-1][2]
for preset in list(range(10)) + [p | lzma.PRESET_EXTREME for p in range(10)]:
    blob, sizes = compress_incremental(mixed, lzma.FORMAT_XZ, preset=preset)
    print('preset', preset, digest(blob))

big = make_data('mixed', 3 * 1024 * 1024)
for preset in [0, 6, 9, 6 | lzma.PRESET_EXTREME]:
    print('big', preset, digest(lzma.compress(big, preset=preset)))

for check in [lzma.CHECK_NONE, lzma.CHECK_CRC32, lzma.CHECK_CRC64, lzma.CHECK_SHA256]:
    blob, _ = compress_incremental(mixed, lzma.FORMAT_XZ, preset=1, check=check)
    print('check', check, digest(blob))

chains = [
    [{'id': lzma.FILTER_DELTA, 'dist': 1}, lz2],
    [{'id': lzma.FILTER_DELTA, 'dist': 4}, lz2],
    [{'id': lzma.FILTER_X86}, lz2],
    [{'id': lzma.FILTER_POWERPC, 'start_offset': 4}, lz2],
    [{'id': lzma.FILTER_IA64}, lz2],
    [{'id': lzma.FILTER_ARM}, lz2],
    [{'id': lzma.FILTER_ARMTHUMB}, lz2],
    [{'id': lzma.FILTER_SPARC}, lz2],
    [{'id': lzma.FILTER_DELTA, 'dist': 2}, {'id': lzma.FILTER_X86, 'start_offset': 8}, lz2],
]
for chain in chains:
    blob, _ = compress_incremental(mixed, lzma.FORMAT_RAW, filters=chain)
    print('chain', [(x['id'], x.get('dist'), x.get('start_offset')) for x in chain], digest(blob))

mf_data = mixed[:200000]
for mf in [lzma.MF_HC3, lzma.MF_HC4, lzma.MF_BT2, lzma.MF_BT3, lzma.MF_BT4]:
    for mode in [lzma.MODE_FAST, lzma.MODE_NORMAL]:
        for nice_len in [2, 64]:
            spec = {'id': lzma.FILTER_LZMA2, 'dict_size': 65536, 'mf': mf,
                    'mode': mode, 'nice_len': nice_len, 'depth': 0}
            blob, _ = compress_incremental(mf_data, lzma.FORMAT_RAW, filters=[spec])
            print('mf', mf, mode, nice_len, digest(blob))
for depth in [1, 16, 512]:
    spec = {'id': lzma.FILTER_LZMA2, 'dict_size': 65536, 'mf': lzma.MF_BT4,
            'mode': lzma.MODE_NORMAL, 'depth': depth}
    blob, _ = compress_incremental(mf_data, lzma.FORMAT_RAW, filters=[spec])
    print('depth', depth, digest(blob))
for lc, lp, pb in [(0, 0, 0), (4, 0, 0), (0, 4, 0), (3, 1, 2), (1, 2, 4)]:
    spec = {'id': lzma.FILTER_LZMA2, 'dict_size': 65536, 'lc': lc, 'lp': lp, 'pb': pb}
    blob, _ = compress_incremental(mf_data, lzma.FORMAT_RAW, filters=[spec])
    print('lclppb', lc, lp, pb, digest(blob))

blob, sizes = compress_incremental(mixed, lzma.FORMAT_XZ,
    chunks=[0, 1, 2, 3, 5, 8, 13, 21, 1000, 1, 70000], preset=1)
print('incremental-shapes', digest(blob), sizes)
`)
}

// TestLZMAIncrementalAndContainerSameAsCPython covers incremental decoding,
// max_length, stream state attributes, concatenated streams and padding,
// truncation/corruption, memory limits, and the xz test-file corpus.
func TestLZMAIncrementalAndContainerSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, refLibsPrelude(t)+`
import lzma, random, hashlib, glob, os

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__, str(e))

data = (b'abcdefghijklmnopqrstuvwxyz012345\n' * 100) + bytes(range(256)) * 2
lzf = {'id': lzma.FILTER_LZMA2, 'preset': 1}

def incrun(fmt, filters):
    kwargs = {'format': fmt}
    if filters is not None:
        kwargs['filters'] = filters
    ckwargs = dict(kwargs)
    c = lzma.LZMACompressor(**ckwargs)
    pieces = []
    pos = 0
    for n in [0, 1, 2, 17, 101, 1000]:
        pieces.append(c.compress(data[pos:pos+n]))
        pos += n
    pieces.append(c.compress(data[pos:]))
    pieces.append(c.flush())
    blob = b''.join(pieces)

    d = lzma.LZMADecompressor(**kwargs)
    pos = 0
    out = []
    events = []
    for step, (n, max_length) in enumerate(zip([0, 1, 2, 17, 101, 1000, 1000],
                                               [1, 1, 5, 17, 100, -1, -1])):
        try:
            piece = d.decompress(blob[pos:pos+n], max_length)
            pos = min(len(blob), pos + n)
            events.append((step, len(piece), d.needs_input, d.eof, len(d.unused_data), d.check))
            out.append(piece)
        except Exception as e:
            events.append((step, type(e).__name__, str(e)))
            break
    return (len(blob), hashlib.sha256(blob).hexdigest(),
            hashlib.sha256(b''.join(out)).hexdigest(), events,
            d.eof, d.needs_input, d.unused_data.hex(), d.check)

for label, fmt, filters in [
    ('xz', lzma.FORMAT_XZ, None),
    ('alone', lzma.FORMAT_ALONE, None),
    ('auto', lzma.FORMAT_AUTO, None),
    ('raw', lzma.FORMAT_RAW, [lzf]),
]:
    show(('inc', label), lambda fmt=fmt, filters=filters: incrun(fmt, filters))

c = lzma.LZMACompressor(preset=1)
blob = c.compress(data) + c.flush()
d = lzma.LZMADecompressor()
for i, max_length in enumerate([1, 0, 2, 3, 100, 1, -1]):
    try:
        piece = d.decompress(blob if i == 0 else b'', max_length)
        print('maxseq', i, len(piece), d.needs_input, d.eof)
    except Exception as e:
        print('maxseq', i, type(e).__name__, str(e))

one = lzma.compress(b'one')
two = lzma.compress(b'two')
for suffix in [one + two, one + b'\0' * 4 + two, one + b'junk', one + b'\0' * 3]:
    d = lzma.LZMADecompressor()
    try:
        result = d.decompress(suffix)
        print('cat', len(suffix), result, d.unused_data.hex(), d.eof, d.needs_input)
    except Exception as e:
        print('cat', len(suffix), type(e).__name__, str(e))

base = lzma.compress((b'abcdef' * 1000) + bytes(range(200)), preset=1)
alone = lzma.compress(b'abcdef' * 1000, format=lzma.FORMAT_ALONE, preset=1)
for label, original, fmt in [('xz', base, lzma.FORMAT_XZ), ('alone', alone, lzma.FORMAT_ALONE)]:
    for cut in [0, 1, 5, 10, len(original)//2, len(original)-2, len(original)-1]:
        show((label, 'cut', cut), lambda b=original[:cut], fmt=fmt: lzma.decompress(b, format=fmt))
    for pos in [0, 1, 5, 11, 12, 20, len(original)//2, len(original)-5, len(original)-1]:
        mutated = bytearray(original)
        mutated[pos] ^= 1 << (pos % 7 + 1)
        show((label, 'flip', pos), lambda b=bytes(mutated), fmt=fmt: lzma.decompress(b, format=fmt))

small = lzma.compress(b'abc' * 1000, preset=6)
def memworks(memlimit):
    try:
        d = lzma.LZMADecompressor(format=lzma.FORMAT_XZ, memlimit=memlimit)
        d.decompress(small)
        return True
    except lzma.LZMAError as e:
        if 'Memory usage' in str(e):
            return False
        raise
lo, hi = 0, 20000000
while lo + 1 < hi:
    mid = (lo + hi) // 2
    if memworks(mid):
        hi = mid
    else:
        lo = mid
# liblzma's accounting of memory differs between its versions: the
# threshold is compared where the reference has liblzma 5.8, orochi's
# (REF_LZMA: cpythonlibs_test.go), and the limits around it everywhere.
if REF_LZMA[:2] == (5, 8):
    print('memthreshold', hi)
for name, memlimit in [(0, 0), (1, 1), (1000, 1000), ('threshold - 1', hi - 1), ('threshold', hi), (2**64 - 1, 2**64 - 1)]:
    show(('memlimit', name), lambda m=memlimit: lzma.LZMADecompressor(format=lzma.FORMAT_XZ, memlimit=m).decompress(small))

for path in sorted(glob.glob('../../third_party/xz/tests/files/*')):
    if not path.endswith(('.xz', '.lzma', '.lz')):
        continue
    payload = open(path, 'rb').read()
    try:
        result = lzma.decompress(payload)
        print('xzfile', os.path.basename(path), 'ok', len(result), hashlib.sha256(result).hexdigest())
    except Exception as e:
        print('xzfile', os.path.basename(path), 'err', type(e).__name__, str(e))
`)
}

// TestLZMAFilterSpecsSameAsCPython covers exact filter-spec validation,
// property encoding and decoding, dict-like objects, filter-chain rules,
// and integer conversion errors.
func TestLZMAFilterSpecsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import lzma, collections

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__, str(e))

def enc(spec):
    return lzma._encode_filter_properties(spec).hex()

def rawchain(chain):
    c = lzma.LZMACompressor(format=lzma.FORMAT_RAW, filters=chain)
    return len(c.compress(b'x') + c.flush())

def alonechain(chain):
    c = lzma.LZMACompressor(format=lzma.FORMAT_ALONE, filters=chain)
    return len(c.compress(b'x') + c.flush())

cases = [
    ('noid', {}), ('badid', {'id': 999}), ('negid', {'id': -1}),
    ('strid', {'id': 'x'}), ('hugeid', {'id': 2**64}), ('floatid', {'id': 33.0}),
    ('lzextra', {'id': 33, 'extra': 1}), ('lznonum', {'id': 33, 'dict_size': 'x'}),
    ('lzneg', {'id': 33, 'dict_size': -1}), ('lzhuge', {'id': 33, 'dict_size': 2**32}),
    ('lzlc5', {'id': 33, 'lc': 5}), ('lzlc4lp1', {'id': 33, 'lc': 4, 'lp': 1}),
    ('lzpb5', {'id': 33, 'pb': 5}), ('lzmode0', {'id': 33, 'mode': 0}),
    ('lzmode3', {'id': 33, 'mode': 3}), ('lzmf0', {'id': 33, 'mf': 0}),
    ('lzmf999', {'id': 33, 'mf': 999}), ('lznice1', {'id': 33, 'nice_len': 1}),
    ('lznice274', {'id': 33, 'nice_len': 274}), ('lzdictlow', {'id': 33, 'dict_size': 4095}),
    ('lzdictbig', {'id': 33, 'dict_size': 2**32-1}),
    ('lzpresetbad', {'id': 33, 'preset': 99}), ('lzpresetneg', {'id': 33, 'preset': -1}),
    ('lzpresetext', {'id': 33, 'preset': 6 | lzma.PRESET_EXTREME}),
    ('dextra', {'id': 3, 'extra': 1}), ('dneg', {'id': 3, 'dist': -1}),
    ('dzero', {'id': 3, 'dist': 0}), ('d257', {'id': 3, 'dist': 257}),
    ('dstr', {'id': 3, 'dist': 'x'}),
    ('bextra', {'id': 4, 'extra': 1}), ('bneg', {'id': 4, 'start_offset': -1}),
    ('balignx86', {'id': 4, 'start_offset': 1}),
    ('balignppc', {'id': 5, 'start_offset': 3}),
]
for name, spec in cases:
    show((name, 'enc'), lambda spec=spec: enc(spec))

chains = [
    ('empty', []), ('twolzma', [{'id': 33}, {'id': 33}]),
    ('lznotlast', [{'id': 33}, {'id': 3}]), ('deltalast', [{'id': 33}, {'id': 3}]),
    ('many', [{'id': 3}] * 5), ('gooddelta', [{'id': 3}, {'id': 33}]),
    ('goodbcj', [{'id': 4}, {'id': 33}]), ('lonebcj', [{'id': 4}]),
]
for name, chain in chains:
    show((name, 'raw'), lambda chain=chain: rawchain(chain))
for name, chain in [
    ('emptyalone', []), ('lz2alone', [{'id': 33}]),
    ('lz1alone', [{'id': lzma.FILTER_LZMA1}]),
    ('twoalone', [{'id': lzma.FILTER_LZMA1}, {'id': lzma.FILTER_LZMA1}]),
]:
    show((name, 'alone'), lambda chain=chain: alonechain(chain))

class Mapping:
    def __init__(self, d): self.d = d
    def keys(self): return self.d.keys()
    def __getitem__(self, key): return self.d[key]
class BadKeys(Mapping):
    def keys(self): raise RuntimeError('keys broke')
class BadGet(Mapping):
    def __getitem__(self, key): raise RuntimeError('get broke')
class DictSub(dict): pass
for obj in [Mapping({'id': 33}), Mapping({'id': 33, 'extra': 1}), BadKeys({'id': 33}),
            BadGet({'id': 33}), DictSub({'id': 33}), collections.UserDict({'id': 33})]:
    show(('mapping', type(obj).__name__), lambda obj=obj: enc(obj))

props_cases = [
    {'id': 33}, {'id': lzma.FILTER_LZMA1, 'lc': 0, 'lp': 0, 'pb': 0,
                 'dict_size': 4096, 'mode': 1, 'nice_len': 2, 'mf': 3, 'depth': 1},
    {'id': 3, 'dist': 256}, {'id': 4, 'start_offset': 4},
]
for spec in props_cases:
    show(('props', tuple(sorted(spec))), lambda spec=spec: enc(spec))
for fid, props in [
    (lzma.FILTER_LZMA1, b'\x5d\x00\x00\x80\x00'), (lzma.FILTER_LZMA2, b'\x0f'),
    (lzma.FILTER_DELTA, b'\x03'), (lzma.FILTER_X86, b'\x04\x00\x00\x00'),
    (999, b''), (lzma.FILTER_LZMA2, b''), (lzma.FILTER_DELTA, b''),
]:
    show(('dprops', fid, props.hex()), lambda fid=fid, props=props: lzma._decode_filter_properties(fid, props))
`)
}

// TestLZMAObjectProtocolSameAsCPython covers constructor and method argument
// errors, buffer-like inputs, object state errors, constants, type exposure,
// and pickle/copy behavior.
func TestLZMAObjectProtocolSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import lzma, pickle, copy
import _lzma

def show(label, f):
    try:
        result = f()
        if isinstance(result, bytes):
            result = (len(result), result[:40].hex())
        print(label, repr(result))
    except Exception as e:
        print(label, type(e).__name__, str(e))

print('const', lzma.FORMAT_AUTO, lzma.FORMAT_XZ, lzma.FORMAT_ALONE, lzma.FORMAT_RAW,
      lzma.CHECK_NONE, lzma.CHECK_CRC32, lzma.CHECK_CRC64, lzma.CHECK_SHA256,
      lzma.CHECK_ID_MAX, lzma.CHECK_UNKNOWN)
print('filters', lzma.FILTER_LZMA1, lzma.FILTER_LZMA2, lzma.FILTER_DELTA,
      lzma.FILTER_X86, lzma.FILTER_POWERPC, lzma.FILTER_IA64, lzma.FILTER_ARM,
      lzma.FILTER_ARMTHUMB, lzma.FILTER_SPARC, lzma.MF_HC3, lzma.MF_HC4,
      lzma.MF_BT2, lzma.MF_BT3, lzma.MF_BT4, lzma.MODE_FAST, lzma.MODE_NORMAL,
      lzma.PRESET_DEFAULT, lzma.PRESET_EXTREME)
print('docs', lzma.LZMAError.__doc__, repr(lzma.LZMACompressor.compress.__doc__),
      repr(lzma.LZMADecompressor.decompress.__doc__))
print('type-docs', repr(lzma.LZMACompressor.__doc__), repr(lzma.LZMADecompressor.__doc__))
print('module-docs', repr(_lzma.__doc__), repr(_lzma.is_check_supported.__doc__),
      repr(_lzma._encode_filter_properties.__doc__), repr(_lzma._decode_filter_properties.__doc__))
print('member-docs', repr(lzma.LZMADecompressor.check.__doc__),
      repr(lzma.LZMADecompressor.eof.__doc__), repr(lzma.LZMADecompressor.unused_data.__doc__),
      repr(lzma.LZMADecompressor.needs_input.__doc__))
for check in [-1, 0, 1, 4, 10, 15, 16]:
    print('check-supported', check, lzma.is_check_supported(check))
show('check-type', lambda: lzma.is_check_supported('x'))

for kwargs in [
    dict(format=99), dict(format=lzma.FORMAT_ALONE, check=lzma.CHECK_CRC32),
    dict(preset=1, filters=[]), dict(preset=99), dict(preset=-1), dict(format='x'),
    dict(filters=1), dict(format=lzma.FORMAT_RAW),
]:
    show(('cnew', tuple(sorted((str(k), str(v)) for k, v in kwargs.items()))),
         lambda kwargs=kwargs: lzma.LZMACompressor(**kwargs))
for kwargs in [
    dict(format=99), dict(format=lzma.FORMAT_RAW),
    dict(format=lzma.FORMAT_RAW, memlimit=1000, filters=[]),
    dict(format=lzma.FORMAT_XZ, filters=[]), dict(format=lzma.FORMAT_XZ, memlimit=-1),
    dict(format='x'),
]:
    show(('dnew', tuple(sorted((str(k), str(v)) for k, v in kwargs.items()))),
         lambda kwargs=kwargs: lzma.LZMADecompressor(**kwargs))

for label, call in [
    ('many', lambda: lzma.LZMACompressor(1, 2, 3, 4, 5)),
    ('kwbad', lambda: lzma.LZMACompressor(foo=1)),
    ('dup', lambda: lzma.LZMACompressor(1, format=1)),
    ('dmany', lambda: lzma.LZMADecompressor(1, 2, 3, 4)),
    ('dkwbad', lambda: lzma.LZMADecompressor(foo=1)),
    ('ddup', lambda: lzma.LZMADecompressor(1, format=1)),
    ('methno', lambda: lzma.LZMACompressor().compress()),
    ('methmany', lambda: lzma.LZMACompressor().compress(b'x', 1)),
    ('methkw', lambda: lzma.LZMACompressor().compress(data=b'x')),
    ('flusharg', lambda: lzma.LZMACompressor().flush(1)),
    ('dmethno', lambda: lzma.LZMADecompressor().decompress()),
    ('dmethkw', lambda: lzma.LZMADecompressor().decompress(data=b'', max_length=1)),
    ('dmethbadkw', lambda: lzma.LZMADecompressor().decompress(b'', foo=1)),
    ('dmethpos3', lambda: lzma.LZMADecompressor().decompress(b'', 1, 2)),
]:
    show(label, call)

for obj in [b'abc', bytearray(b'abc'), memoryview(b'abc'), 'abc', None, 1, 3.2]:
    show(('buf-comp', type(obj).__name__), lambda obj=obj: lzma.LZMACompressor().compress(obj))
    show(('buf-decomp', type(obj).__name__), lambda obj=obj: lzma.LZMADecompressor().decompress(obj))

c = lzma.LZMACompressor()
show('flush2', lambda: (c.flush(), c.flush()))
show('comp-after-flush', lambda: c.compress(b'x'))
d = lzma.LZMADecompressor()
blob = lzma.compress(b'hello') + b'junk'
out = d.decompress(blob)
print('unused', out, d.unused_data, d.eof, d.needs_input, d.check)
show('decomp-after-eof', lambda: d.decompress(b''))

for base in [lzma.LZMACompressor, lzma.LZMADecompressor]:
    def subclass(base=base):
        class X(base):
            pass
        return X
    show(('subclass', base.__name__), subclass)

for obj in [lzma.LZMACompressor(), lzma.LZMADecompressor()]:
    for label, f in [('pickle', lambda obj=obj: pickle.dumps(obj)),
                     ('copy', lambda obj=obj: copy.copy(obj)),
                     ('deepcopy', lambda obj=obj: copy.deepcopy(obj))]:
        show((label, type(obj).__name__), f)
`)
}

// TestLZMADictSpecsAndInputBufferSameAsCPython covers two places where the
// C code reads memory directly: the filter spec is parsed by
// PyArg_ParseTupleAndKeywords, which reads a dict subclass as the plain dict
// it is (no __getitem__, keys or __missing__), and the decompressor appends
// new input to its input buffer in place, moving or growing it only when C
// does.
func TestLZMADictSpecsAndInputBufferSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import lzma, _lzma, collections, random

LOG = []
class DS(dict):
    def __getitem__(self, k):
        LOG.append(('getitem', k)); return dict.__getitem__(self, k)
    def keys(self):
        LOG.append(('keys',)); return dict.keys(self)
    def get(self, k, d=None):
        LOG.append(('get', k)); return dict.get(self, k, d)
    def __contains__(self, k):
        LOG.append(('contains', k)); return dict.__contains__(self, k)
    def __iter__(self):
        LOG.append(('iter',)); return dict.__iter__(self)
class DSMissing(dict):
    def __missing__(self, k):
        LOG.append(('missing', k)); return 5

def enc(spec):
    LOG.clear()
    try:
        r = lzma._encode_filter_properties(spec).hex()
    except Exception as e:
        r = (type(e).__name__, str(e))
    return r, tuple(LOG), dict(spec) if isinstance(spec, dict) else None

for spec in [
    DS({'id': 33}), DS({'id': 33, 'dict_size': 65536}), DS({'id': 3, 'dist': 2}),
    DS({'id': 4, 'start_offset': 16}), DSMissing({'id': 33}), DSMissing({'id': 3}),
    DSMissing({'id': 4}), collections.defaultdict(int, {'id': 33}),
    collections.defaultdict(int, {'id': 3}), collections.OrderedDict(id=33, dict_size=65536),
    collections.UserDict({'id': 33}),
]:
    print('spec', type(spec).__name__, enc(spec))

print('constants', [k for k in vars(_lzma) if k.isupper()])

# Input buffer: feed the stream in pieces of varying size with small
# max_length, so that the unconsumed tail is appended to, compacted and
# regrown.
r = random.Random(77)
data = r.randbytes(30000) + bytes(range(256)) * 200 + r.randbytes(5000)
blob = lzma.compress(data, preset=1) + b'trailing'
for seed in range(40):
    rr = random.Random(seed)
    d = lzma.LZMADecompressor()
    pos = 0
    out = []
    states = []
    try:
        while not d.eof:
            n = rr.choice([0, 0, 1, 3, 50, 700, 4000, 20000])
            chunk = blob[pos:pos + n]
            pos += n
            ml = rr.choice([-1, 1, 10, 333, 5000])
            o = d.decompress(chunk, ml)
            out.append(o)
            states.append((len(o), d.needs_input, d.eof))
            if pos >= len(blob) and d.needs_input:
                break
            while not d.needs_input and not d.eof:
                o = d.decompress(b'', rr.choice([1, 77, 3000]))
                out.append(o)
                states.append((len(o), d.needs_input, d.eof))
    except Exception as e:
        states.append((type(e).__name__, str(e)))
    joined = b''.join(out)
    print('seq', seed, len(joined), joined == data[:len(joined)], d.eof, d.unused_data, len(states), hash(tuple(states)) == hash(tuple(states)), states[-3:])
`)
}

// TestLZMALzipSameAsCPython: FORMAT_AUTO decodes .lz (lzip) data, as
// liblzma 5.4 and later do, in one call, byte by byte and in max_length
// chunks, with the CRC32 check reported, the memory limit and a first byte
// 'L' after another stream.
func TestLZMALzipSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, refLibsPrelude(t)+`
import lzma, glob, os

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__, str(e))

def attrs(d):
    return (d.eof, d.unused_data, d.check, d.needs_input)

files = sorted(glob.glob('../../third_party/xz/tests/files/*.lz'))
print(len(files))
for path in files:
    name = os.path.basename(path)
    data = open(path, 'rb').read()
    show((name, 'decompress'), lambda: lzma.decompress(data))
    show((name, 'xz'), lambda: lzma.decompress(data, format=lzma.FORMAT_XZ))
    show((name, 'alone'), lambda: lzma.decompress(data, format=lzma.FORMAT_ALONE))
    def one():
        d = lzma.LZMADecompressor()
        return d.decompress(data), attrs(d)
    show((name, 'one'), one)
    def bytewise():
        d = lzma.LZMADecompressor()
        out, checks = [], []
        for i in range(len(data)):
            if d.eof:
                break
            out.append(d.decompress(data[i:i+1]))
            checks.append(d.check)
        return b''.join(out), checks[:6], attrs(d)
    show((name, 'bytewise'), bytewise)
    def chunked():
        d = lzma.LZMADecompressor()
        out = [d.decompress(data, max_length=3)]
        while not d.eof and not d.needs_input:
            out.append(d.decompress(b'', max_length=3))
        return out, attrs(d)
    show((name, 'chunked'), chunked)

good = open('../../third_party/xz/tests/files/good-1-v1.lz', 'rb').read()
def ok(m):
    try:
        lzma.LZMADecompressor(memlimit=m).decompress(good)
        return True
    except lzma.LZMAError:
        return False
lo, hi = 1, 1 << 30
while lo + 1 < hi:
    mid = (lo + hi) // 2
    if ok(mid):
        hi = mid
    else:
        lo = mid
# The threshold is liblzma's, compared where the reference has liblzma 5.8
# (see the memthreshold of TestLZMAIncrementalAndContainerSameAsCPython).
if REF_LZMA[:2] == (5, 8):
    print('lzip memthreshold', hi)
for name, m in [(1, 1), ('threshold - 1', hi - 1), ('threshold', hi)]:
    show(('memlimit', name), lambda m=m: lzma.LZMADecompressor(memlimit=m).decompress(good))

xz = lzma.compress(b'hello')
alone = lzma.compress(b'hello', format=lzma.FORMAT_ALONE)
for tail in [b'L', b'LZ', b'LZIP', b'LZIP\x01', b'LZIP\x01\x0c', b'LZIX', b'X']:
    def f(tail=tail):
        d = lzma.LZMADecompressor()
        return d.decompress(xz + tail), attrs(d)
    show(('xz+tail', tail), f)
    show(('decompress xz+tail', tail), lambda tail=tail: lzma.decompress(xz + tail))
    show(('decompress alone+tail', tail), lambda tail=tail: lzma.decompress(alone + tail))
    show(('decompress lz+tail', tail), lambda tail=tail: lzma.decompress(good + tail))
show('lz+xz', lambda: lzma.decompress(good + xz))
show('xz+lz', lambda: lzma.decompress(xz + good))
show('L', lambda: lzma.decompress(b'L'))
show('first byte L', lambda: lzma.decompress(b'L' + xz[1:]))
`)
}
