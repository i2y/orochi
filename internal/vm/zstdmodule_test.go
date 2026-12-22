package vm

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/zstd"
)

// checkZstdSameAsCPython is checkSameAsCPython for programs that print what
// depends on the version of zstd (compressed bytes, dictionaries, bounds): it
// skips the test when the reference CPython links another version than the one
// that internal/zstd translates.
func checkZstdSameAsCPython(t *testing.T, src string) {
	t.Helper()
	needZstdReference(t)
	checkSameAsCPython(t, zstdPrelude+src)
}

func needZstdReference(t *testing.T) {
	t.Helper()
	out, _, status := runCPythonFull(t, "import _zstd; print(_zstd.zstd_version)")
	if status != 0 {
		t.Skip("the reference CPython has no _zstd")
	}
	if v := strings.TrimSpace(out); v != zstd.VersionString() {
		t.Skipf("the reference CPython links zstd %s, not %s", v, zstd.VersionString())
	}
}

const zstdPrelude = `
import _zstd, hashlib, random
from _zstd import ZstdCompressor as C, ZstdDecompressor as D, ZstdDict

r = random.Random(7)

def make(kind, n):
    if kind == 'zero':
        return bytes(n)
    if kind == 'rand':
        return r.randbytes(n)
    if kind == 'text':
        words = [b'%x' % (r.getrandbits(20)) for _ in range(300)]
        out = bytearray()
        while len(out) < n:
            out += words[min(r.randrange(300), r.randrange(300))] + b' '
        return bytes(out[:n])
    out = bytearray()
    while len(out) < n:
        k = r.randrange(4)
        if k == 0:
            out += r.randbytes(r.randrange(1, 300))
        elif k == 1:
            out += bytes([65 + len(out) % 20]) * r.randrange(3, 600)
        elif out:
            p = r.randrange(len(out))
            out += out[p:p + r.randrange(4, 900)]
    return bytes(out[:n])

def h(b):
    return len(b), hashlib.sha256(b).hexdigest()[:16]

def T(f, *a, **k):
    try:
        v = f(*a, **k)
    except BaseException as e:
        print(type(e).__name__, e)
    else:
        print(v)

def unzstd(b, **k):
    out = b''
    while b:
        d = D(**k)
        out += d.decompress(b)
        if not d.eof:
            raise EOFError
        b = d.unused_data
    return out
`

// TestZstdArguments covers the signatures, doc strings, constants and
// argument errors of the module.
func TestZstdArguments(t *testing.T) {
	checkZstdSameAsCPython(t, `
import inspect
print(_zstd.__doc__)
for k, v in _zstd.__dict__.items():
    if not k.startswith('__'):
        print(k, v if isinstance(v, (int, str, type)) else type(v).__name__, repr(v.__doc__) if callable(v) else '')
for t in ZstdDict, C, D, _zstd.ZstdError:
    print(t, t.__basicsize__, t.__module__, t.__mro__, repr(t.__doc__))
    for k, v in t.__dict__.items():
        if k != '__module__':
            print(k, type(v).__name__, repr(getattr(v, '__doc__', None)), getattr(v, '__text_signature__', None))
    T(inspect.signature, t)

for a in [(), (1,), (b'', 1, 1), (b'', (), 1, 1), (b'', (), 'a'), (b'', (), 0), (b'ab', (1,), 5),
          (b'ab', (1, -1), 5), (b'ab', (1 << 70,), 5), (b'ab', ('x',), 5), (b'ab', (3,), 5),
          (b'ab', (1, 2), 5), (bytearray(3), (3,), 5), (b'', (), 2**70), (b'', (), 100), (b'ab', (1, 1), 1000)]:
    T(_zstd.train_dict, *a)
for a in [(), (b'', '', (), 1, 1), ('', b'', (), 1, 1), (b'', b'', [], 1, 1), (b'', b'', (), 1, 2**40),
          (b'', b'', (), 1, 'a'), (b'', b'', (), -1, 1), (b'', b'x', (), 1, 1), (b'', b'x', (1,), 1, 1),
          (bytes(100), b'x', (1,), 1000, 1), (bytes(100), b'', (), 1000, 1)]:
    T(lambda *a: h(_zstd.finalize_dict(*a)), *a)
T(_zstd.get_param_bounds)
T(_zstd.get_param_bounds, 1)
T(_zstd.get_param_bounds, 'a', 1)
T(_zstd.get_param_bounds, 1, 1, 1)
T(_zstd.get_param_bounds, parameter=1, x=2)
for p in [-1, 0, *range(95, 110), 130, 160, 161, 162, 163, 164, 165, 200, 201, 202, 400, 401, 402, 500, 1000]:
    T(_zstd.get_param_bounds, p, True)
    T(_zstd.get_param_bounds, parameter=p, is_compress=False)
T(_zstd.get_frame_size)
T(_zstd.get_frame_info, 1)
T(_zstd.set_parameter_types, 1, 2)
T(_zstd.set_parameter_types, int, 2)

T(ZstdDict)
T(ZstdDict, 1)
T(ZstdDict, b'1234567')
T(ZstdDict, b'12345678')
T(ZstdDict, b'12345678', True)
T(ZstdDict, b'12345678', is_raw=1, x=2)
d = ZstdDict(bytearray(b'12345678'), is_raw=True)
print(d, len(d), d.dict_id, d.dict_content, d.as_prefix[0] is d)
print(d.as_prefix[1], d.as_digested_dict[1], d.as_undigested_dict[1])
class E:
    def __bool__(self):
        1/0
T(ZstdDict, b'12345678', is_raw=E())
bad = ZstdDict(b'\x37\xa4\x30\xec' + bytes(range(40)))
print(bad)

for k in [dict(level=1, options={}), dict(level='a'), dict(level=2**40), dict(level=23), dict(level=-131073),
          dict(options=1), dict(zstd_dict=1), dict(zstd_dict=(d, 3)), dict(zstd_dict=(d, 2**40)),
          dict(zstd_dict=(d, 'a')), dict(zstd_dict=(1, 1)), dict(zstd_dict=[d, 1]), dict(x=1),
          dict(options={'a': 1}), dict(options={1: 'a'}), dict(options={1: 2**40}), dict(options={1: 1}),
          dict(options={100: 23}), dict(options={101: 99}), dict(options={107: -5}), dict(options={400: 999}),
          dict(options={201: 5, 100: 1}), dict(zstd_dict=bad), dict(zstd_dict=bad.as_digested_dict)]:
    T(lambda: C(**k) and None)
for k in [dict(options=1), dict(zstd_dict=1), dict(zstd_dict=[d, 1]), dict(x=1), dict(options={'a': 1}),
          dict(options={100: 99}), dict(options={100: 1}), dict(options={101: 1}), dict(options={1000: 1}),
          dict(options={100: 2**31}), dict(zstd_dict=bad), dict(zstd_dict=bad.as_undigested_dict)]:
    T(lambda: D(**k) and None)
c = C()
print(c.last_mode)
T(c.compress)
T(c.compress, 'a')
T(c.compress, b'', 3)
T(c.compress, b'', -1)
T(c.compress, b'', 'a')
T(c.flush, 0)
T(c.flush, 1, 2)
T(c.flush, mode='a')
for v in -1, 'a', 2**64 - 2, 2**64 - 1, 2**64, 2**65, 1.5:
    T(c.set_pledged_input_size, v)
x = D()
print(x.eof, x.needs_input, x.unused_data)
T(x.decompress)
T(x.decompress, 'a')
T(x.decompress, b'', 'a')
for o, a in (c, 'last_mode'), (d, 'dict_id'), (d, 'dict_content'), (x, 'eof'), (x, 'unused_data'):
    T(setattr, o, a, 1)
T(type, 'S', (C,), {})
T(setattr, C, 'x', 1)

class CP(int): pass
class DP(int): pass
_zstd.set_parameter_types(CP, d_parameter_type=DP)
T(C, options={DP(100): 1})
T(D, options={CP(100): 1})
T(lambda: C(options={CP(100): 1}) and D(options={DP(100): 20}) and None)
`)
}

// TestZstdCompressedBytes compares the bytes that every level and the
// parameters make, for one-shot and incremental compression.
func TestZstdCompressedBytes(t *testing.T) {
	checkZstdSameAsCPython(t, `
inputs = [(k, n, make(k, n)) for k, n in [('zero', 0), ('rand', 1), ('zero', 300000), ('rand', 70000),
    ('text', 500), ('text', 20000), ('text', 300000), ('mixed', 5000), ('mixed', 300000)]]
for kind, n, data in inputs:
    for level in [-131072, -7, -1, 0, 1, 2, 3, 5, 6, 8, 11, 13, 16, 18, 19, 22]:
        z = C(level).compress(data, C.FLUSH_FRAME)
        print(kind, n, level, h(z), unzstd(z, options={100: 27}) == data)

data = inputs[-1][2]
text = inputs[6][2]
for options in [{201: 1}, {200: 0}, {202: 0}, {101: 10}, {101: 24, 160: 1}, {160: 1, 161: 10, 162: 20, 163: 2, 164: 1},
                {100: 19, 101: 27}, {107: 1}, {107: 9, 102: 20, 103: 21, 104: 6}, {105: 7}, {105: 3, 106: 999},
                {107: 5, 104: 9}, {200: 0, 201: 1, 100: 6}]:
    for b in data, text:
        z = C(options=options).compress(b, C.FLUSH_FRAME)
        print(options, h(z), _zstd.get_frame_info(z), _zstd.get_frame_size(z), unzstd(z) == b)

for level in 1, 3, 7, 14, 19:
    c = C(level)
    parts = []
    for step in 1, 10, 1000, 131072, 20000, 3:
        for i, p in enumerate(range(0, min(len(data), step * 9), step)):
            m = [C.CONTINUE, C.CONTINUE, C.FLUSH_BLOCK, C.CONTINUE, C.FLUSH_FRAME][i % 5]
            parts.append(c.compress(data[p:p + step], m))
            print(end='%d.%d ' % (len(parts[-1]), c.last_mode))
        parts.append(c.flush(C.FLUSH_BLOCK))
        parts.append(c.flush())
        parts.append(c.flush())
        print(len(parts[-1]), h(b''.join(parts)))
    print(h(unzstd(b''.join(parts))))

c = C()
c.set_pledged_input_size(10)
T(c.compress, b'x' * 11, c.FLUSH_FRAME)
print(c.last_mode)
c.set_pledged_input_size(None)
print(c.compress(b'x' * 11, c.FLUSH_FRAME))
c.set_pledged_input_size(10)
print(c.compress(b'x' * 9))
T(c.set_pledged_input_size, 10)
T(c.flush)
c.set_pledged_input_size(10)
print(c.compress(b'x' * 10, c.FLUSH_FRAME))
`)
}

// TestZstdExperimentalKeys passes the keys of zstd's experimental parameters,
// which have no name in compression.zstd: the module hands every int key to
// the library.
func TestZstdExperimentalKeys(t *testing.T) {
	for _, c := range []struct {
		name   string
		key    int
		values string
	}{
		{"rsyncable", 500, "[0, 1]"},
		{"format", 10, "[0, 1]"},
		{"targetCBlockSize", 130, "[0, 1, 1339, 1340, 5000, 131072]"},
		{"forceMaxWindow", 1000, "[0, 1, 5]"},
		{"forceAttachDict", 1001, "[0, 1, 2, 3]"},
		{"literalCompressionMode", 1002, "[0, 1, 2]"},
		{"key1003", 1003, "[0, 1]"},
		{"srcSizeHint", 1004, "[0, 1, 5000, 1000000, 2**31 - 1]"},
		{"enableDedicatedDictSearch", 1005, "[0, 1]"},
		{"stableInBuffer", 1006, "[0, 1]"},
		{"stableOutBuffer", 1007, "[0, 1]"},
		{"blockDelimiters", 1008, "[0, 1]"},
		{"validateSequences", 1009, "[0, 1]"},
		{"splitAfterSequences", 1010, "[0, 1, 2]"},
		{"useRowMatchFinder", 1011, "[0, 1, 2]"},
		{"deterministicRefPrefix", 1012, "[0, 1]"},
		{"prefetchCDictTables", 1013, "[0, 1, 2]"},
		{"enableSeqProducerFallback", 1014, "[0, 1]"},
		{"maxBlockSize", 1015, "[0, 1024, 5000, 131072]"},
		{"repcodeResolution", 1016, "[0, 1, 2]"},
		{"blockSplitterLevel", 1017, "[0, 1, 2, 4, 6]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			checkZstdSameAsCPython(t, fmt.Sprintf("KEY, VALUES = %d, %s\n", c.key, c.values)+zstdExperimentalProgram)
		})
	}
}

const zstdExperimentalProgram = `
data = make('mixed', 140000)
text = make('text', 140000)
raw = ZstdDict(text[:30000], is_raw=True)
def unz(z, d):
    options = {1000: 1} if KEY == 10 and value == 1 else {}
    x = D(d, options=options)
    out = x.decompress(z)
    return x.eof, x.unused_data == b'', out
for bad in -1, max(VALUES) + 1, 2**31, True, 'a', 1.5:
    if bad == 2**31 or type(bad) is not int or KEY not in (1004,):
        T(lambda: C(options={KEY: bad}) and None)
for value in VALUES:
    for level in 1, 7, 19:
        for d in None, raw, raw.as_digested_dict, raw.as_prefix:
            for extra in {}, {400: 2, 401: 1 << 19}, {160: 1, 101: 20}:
                if extra and (level != (1 if 400 in extra else 7) or d is raw):
                    continue
                print(value, level, d and (d is raw or d[1]), extra)
                # More than a job for the worker threads.
                b = data * 4 if 400 in extra else data
                try:
                    c = C(options={100: level, KEY: value, **extra}, zstd_dict=d)
                    z = c.compress(b, c.FLUSH_FRAME)
                    print(h(z), c.last_mode)
                    use = d.as_prefix if d is raw else d
                    if d is not None:
                        use = raw.as_prefix if d is not raw and d[1] == 2 else raw
                    eof, end, out = unz(z, use)
                    print(eof, end, out == b)
                except _zstd.ZstdError as e:
                    print(e)
                except ValueError as e:
                    print(e)
    if KEY == 1003:
        continue
    # Flushes and small calls. With a stable input buffer, C never returns
    # from a first small call (see TestMaxStepsStops).
    c = C(options={100: 3, KEY: value})
    parts = [(text[:100], 0), (text[:70000], 1), (b'', 1), (text, 0), (b'', 2), (text[:50], 2)]
    for part, mode in parts[KEY == 1006 and value == 1:]:
        try:
            print(h(c.compress(part, mode)), c.last_mode)
        except _zstd.ZstdError as e:
            print(e, c.last_mode)
`

// TestZstdExperimentalDecompression is the same for the decompressor.
func TestZstdExperimentalDecompression(t *testing.T) {
	checkZstdSameAsCPython(t, `
data = make('mixed', 260000)
raws = [ZstdDict(make('text', 3000), is_raw=True) for _ in range(2)]
plain = C(options={201: 1}).compress(data, C.FLUSH_FRAME)
bad = bytearray(plain)
bad[-1] ^= 1
magicless = plain[4:]
known = C(3).compress(data[:5000], C.FLUSH_FRAME)
for key in range(998, 1008):
    for value in -1, 0, 1, 2, 1023, 1024, 4000, 131072, 131073:
        try:
            D(options={key: value})
        except (ValueError, _zstd.ZstdError) as e:
            print(e)
            continue
        for z in plain, bad, magicless, known, b'junk' * 9:
            for d in None, raws[0], raws[0].as_undigested_dict, raws[1].as_prefix:
                for limit in -1, 1000, len(data):
                    x = D(d, options={key: value})
                    try:
                        out = x.decompress(z, limit)
                        print(h(out), x.eof, x.needs_input)
                        out = x.decompress(b'', limit)
                        print(h(out), x.eof, x.needs_input)
                    except (EOFError, _zstd.ZstdError) as e:
                        print(e, x.eof, x.needs_input)
        x = D(options={key: value})
        try:
            for p in range(0, len(plain), 3000):
                print(end='%d ' % len(x.decompress(plain[p:p + 3000])))
        except _zstd.ZstdError as e:
            print(e)
        print()
`)
}

// TestZstdOptionKeys covers the types and ranges of the keys and values.
func TestZstdOptionKeys(t *testing.T) {
	checkZstdSameAsCPython(t, `
class I(int): pass
class X:
    def __init__(self, v): self.v = v
    def __index__(self): return self.v
    def __repr__(self): return 'X'
class CP(int): pass
class DP(int): pass
for types in (int, bool), (CP, DP):
    if types[0] is CP:
        _zstd.set_parameter_types(*types)
    for t in C, D:
        for k in (True, False, I(100), I(101), I(3), X(100), X(3), 2**31 - 1, -2**31, 2**31, -2**31 - 1, 2**70, 1.0,
                  None, '100', b'd', (), CP(100), DP(100), CP(99), DP(99), 1003, 99, -1):
            for v in 0, 1, 20, True, I(10), X(11), 2**31 - 1, -2**31, 2**31, 2**70, 1.0, None, '1', 27, 31, 32:
                print(t.__name__, type(k).__name__, k, type(v).__name__, v, end=' ')
                T(lambda: t(options={k: v}) and None)
        # The first bad item, in the order of the dict, is the one reported.
        T(t, options={100: 20, 5: 1, 6: 1})
        T(t, options={100: 999, 5: 1})
`)
}

// TestZstdWorkers compares the output of the worker threads, whose bytes
// depend on the sizes of the jobs, not on the time that they take.
func TestZstdWorkers(t *testing.T) {
	checkZstdSameAsCPython(t, `
data = make('mixed', 1 << 20) + make('text', 700000)
for options in [{400: 1}, {400: 3, 401: 1 << 19}, {400: 2, 401: 600000, 402: 9, 100: 1}, {400: 2, 160: 1, 100: 5}]:
    c = C(options=options)
    print(options, h(c.compress(data, c.FLUSH_FRAME)))
    parts = [c.compress(data[p:p + 100001]) for p in range(0, len(data), 100001)]
    parts.append(c.flush(c.FLUSH_BLOCK))
    parts.append(c.compress(data[:99999]))
    parts.append(c.flush())
    z = b''.join(parts)
    print(h(z), unzstd(z) == data + data[:99999])
`)
}

// TestZstdDictionaries compares dictionaries byte for byte and uses each of
// their kinds.
func TestZstdDictionaries(t *testing.T) {
	checkZstdSameAsCPython(t, `
words = [b'key%d' % i for i in range(90)]
samples = []
for i in range(1200):
    samples.append(b'{' + b','.join(b'"%s": %d' % (r.choice(words), r.randrange(500)) for _ in range(r.randrange(2, 20))) + b'}')
raw = b''.join(samples)
sizes = tuple(map(len, samples))
dicts = []
for size in 256, 1000, 5000, 30000, 112640:
    b = _zstd.train_dict(raw, sizes, size)
    dicts.append(b)
    print(size, h(b), ZstdDict(b))
for size, level in (256, 0), (1000, 1), (4000, 3), (20000, 19), (20000, -5):
    T(lambda: h(_zstd.finalize_dict(raw[:3000], raw, sizes, size, level)))
T(_zstd.train_dict, raw[:sizes[0]], sizes[:1], 1000)
T(_zstd.train_dict, raw, sizes, 100)
T(lambda: h(_zstd.finalize_dict(dicts[1], raw, sizes, 3000, 3)))

big = make('mixed', 200000)
for b in dicts[1], dicts[3], big:
    d = ZstdDict(b, is_raw=b is big)
    for level in -3, 1, 2, 4, 6, 10, 13, 17, 20:
        for zd in d, d.as_digested_dict, d.as_undigested_dict, d.as_prefix:
            for data in samples[5], raw[:40000], big[1000:150000]:
                z = C(level, zstd_dict=zd).compress(data, C.FLUSH_FRAME)
                print(level, h(z), _zstd.get_frame_info(z))
                use = d.as_prefix if zd is not d and zd[1] == 2 else d
                x = D(use)
                assert x.decompress(z) == data and x.eof
                if use is d:
                    assert D(d.as_undigested_dict).decompress(z) == data
    c = C(3, zstd_dict=d)
    print(h(c.compress(raw[:5000])), h(c.flush()), h(c.compress(raw[:5000], c.FLUSH_FRAME)))
    c = C(3, zstd_dict=d.as_prefix)
    print(h(c.compress(raw[:5000], c.FLUSH_FRAME)), h(c.compress(raw[:5000], c.FLUSH_FRAME)))

z = C(zstd_dict=ZstdDict(dicts[1])).compress(samples[3], C.FLUSH_FRAME)
T(D().decompress, z)
T(D(ZstdDict(dicts[2])).decompress, z)
`)
}

// TestZstdDecompress covers the decompressor's limits, input buffer and
// errors, and the frame functions.
func TestZstdDecompress(t *testing.T) {
	checkZstdSameAsCPython(t, `
data = make('mixed', 150000)
one = C(options={201: 1, 100: 4}).compress(data, C.FLUSH_FRAME)
small = C().compress(b'hello hello hello hello', C.FLUSH_FRAME)
blob = one + small + b'rest'

for limit in -1, 0, 1, 7, 4096, 33000, 150000, 150001:
    d = D()
    out = d.decompress(blob, limit)
    print(limit, h(out), d.eof, d.needs_input, h(d.unused_data))
    n = 0
    while not d.eof and n < 60:
        n += 1
        try:
            part = d.decompress(b'', limit)
        except _zstd.ZstdError as e:
            print(e, d.eof, d.needs_input)
            break
        out += part
        print(end='%d.%d.%d ' % (len(part), d.eof, d.needs_input))
    print(h(out), h(d.unused_data), d.unused_data is d.unused_data)
    if d.eof:
        T(d.decompress, b'')

for step in 1, 5, 1000, 50000:
    d = D()
    out = bytearray()
    states = []
    for p in range(0, len(blob), step):
        if d.eof:
            break
        out += d.decompress(blob[p:p + step], 3000)
        states.append((len(out), d.needs_input))
    print(step, h(bytes(out)), h(repr(states).encode()), d.eof, len(d.unused_data))

for i in list(range(0, 40)) + [r.randrange(len(one)) for _ in range(60)]:
    b = bytearray(one)
    b[i] ^= 1 << r.randrange(8)
    d = D(options={100: 20})
    T(lambda: h(d.decompress(b)))
    print(i, d.eof, d.needs_input, d.unused_data[:10])
for n in list(range(0, 24)) + [len(one) - 1, len(one) - 5]:
    d = D()
    T(lambda: h(d.decompress(one[:n])))
    T(_zstd.get_frame_size, one[:n])
    T(_zstd.get_frame_info, one[:n])
T(_zstd.get_frame_size, blob)
T(_zstd.get_frame_info, memoryview(blob))
skippable = b'\x53\x2a\x4d\x18\x05\x00\x00\x00abcde'
T(_zstd.get_frame_size, skippable)
T(_zstd.get_frame_info, skippable)
d = D()
print(d.decompress(skippable + small), d.eof, d.unused_data == small)
T(D().decompress, b'junk junk junk')

wide = C(options={101: 25, 100: 1})
z = wide.compress(data) + wide.flush()
T(lambda: h(D(options={100: 20}).decompress(z)))
T(lambda: h(D(options={100: 25}).decompress(z)))
d = D(options={100: 20})
T(d.decompress, z)
print(d.decompress(small), d.eof)
`)
}

// TestZstdLegacyFrames checks that the frames of the zstd versions before 0.8
// are refused with the errors of a CPython whose libzstd is built without
// ZSTD_LEGACY_SUPPORT, such as CPython's own build for Windows. The reference
// may link a libzstd that reads them.
func TestZstdLegacyFrames(t *testing.T) {
	out, stderr, status := runOrochi(`
import _zstd
magics = [0x1EB52FFD, *range(0xFD2FB522, 0xFD2FB528)]
got = set()
for m in magics:
    b = m.to_bytes(4, 'little') + bytes(range(60))
    d = _zstd.ZstdDecompressor()
    for f in d.decompress, _zstd.get_frame_size, _zstd.get_frame_info:
        try:
            f(b)
        except _zstd.ZstdError as e:
            got.add((f.__name__, str(e), d.eof, d.needs_input))
for x in sorted(got):
    print(*x)
`)
	want := "decompress Unable to decompress Zstandard data: Unknown frame descriptor False True\n" +
		"get_frame_info Error when getting information from the header of a Zstandard frame. Ensure the frame_buffer argument starts from the beginning of a frame, and its length is not less than the frame header (6~18 bytes). False True\n" +
		"get_frame_size Error when finding the compressed size of a Zstandard frame. Ensure the frame_buffer argument starts from the beginning of a frame, and its length is not less than this complete frame. Zstd error message: Unknown frame descriptor. False True\n"
	if status != 0 || out != want {
		t.Errorf("status %d, %s\ngot:\n%s\nwant:\n%s", status, stderr, out, want)
	}
}

// TestZstdThreads uses one compressor, one decompressor and one dictionary
// from several threads.
func TestZstdThreads(t *testing.T) {
	checkZstdSameAsCPython(t, `
import threading
block = make('text', 1500)
d = ZstdDict(make('text', 20000), is_raw=True)
for options in {}, {400: 2}:
    c = C(options=options)
    parts = []
    def run():
        for _ in range(40):
            parts.append(c.compress(block))
    ts = [threading.Thread(target=run) for _ in range(6)]
    for t in ts: t.start()
    for t in ts: t.join()
    # The order of the parts is not known: only that each call ran alone.
    print(len(parts), c.last_mode)
    c.flush()
    z = c.compress(block, c.FLUSH_FRAME)
    print(D().decompress(z) == block)

z = C(zstd_dict=d).compress(block * 30, C.FLUSH_FRAME)
ok = []
def use():
    for level in range(1, 8):
        for zd in d, d.as_digested_dict:
            x = C(level, zstd_dict=zd).compress(block * 3, C.FLUSH_FRAME)
            ok.append(D(d).decompress(x) == block * 3)
ts = [threading.Thread(target=use) for _ in range(5)]
for t in ts: t.start()
for t in ts: t.join()
print(len(ok), all(ok))

x = D(d)
got = []
def pull():
    while not x.eof:
        try:
            got.append(len(x.decompress(b'', 100)))
        except EOFError:
            break
got.append(len(x.decompress(z, 100)))
ts = [threading.Thread(target=pull) for _ in range(4)]
for t in ts: t.start()
for t in ts: t.join()
print(sum(got) == len(block) * 30, x.eof)
`)
}

// TestZstdLibrary covers compression.zstd over the module: its functions and
// ZstdFile, shutil's archives, tarfile and zipfile.
func TestZstdLibrary(t *testing.T) {
	checkZstdSameAsCPython(t, `
import io, os, shutil, tarfile, tempfile, zipfile
from compression import zstd
data = make('text', 100000)
z = zstd.compress(data) + zstd.compress(data[:10], level=10)
print(h(z), zstd.decompress(z) == data + data[:10])
T(zstd.decompress, z[:-1])
print(zstd.CompressionParameter.window_log.bounds(), zstd.DecompressionParameter.window_log_max.bounds())
T(zstd.compress, b'', options={zstd.DecompressionParameter.window_log_max: 20})
print(zstd.get_frame_info(z))
f = io.BytesIO()
with zstd.open(f, 'wb', level=5) as g:
    for p in range(0, len(data), 7777):
        g.write(data[p:p + 7777])
    g.flush(g.FLUSH_FRAME)
print(h(f.getvalue()))
with zstd.open(io.BytesIO(f.getvalue())) as g:
    g.seek(5000)
    print(g.read(10) == data[5000:5010], g.readline() == data[5010:])
samples = [data[i:i + 100] for i in range(0, len(data), 100)]
d = zstd.train_dict(samples, 2000)
print(d, h(d.dict_content), h(zstd.finalize_dict(d, samples, 3000, 4).dict_content))

b = io.BytesIO()
with zipfile.ZipFile(b, 'w', zipfile.ZIP_ZSTANDARD, compresslevel=9) as f:
    f.writestr(zipfile.ZipInfo('a.txt'), data)
with zipfile.ZipFile(b) as f:
    print(f.read('a.txt') == data, f.infolist()[0].compress_size)
b = io.BytesIO()
with tarfile.open(fileobj=b, mode='w:zst') as f:
    ti = tarfile.TarInfo('a')
    ti.size = len(data)
    f.addfile(ti, io.BytesIO(data))
b.seek(0)
with tarfile.open(fileobj=b) as f:
    print(h(b.getvalue()), f.extractfile('a').read() == data)
print([n for n, _ in shutil.get_archive_formats()])
`)
}

// TestZstdFreesContexts drops many compressors and decompressors, whose
// tables take megabytes each: the memory of the dropped ones is used again.
func TestZstdFreesContexts(t *testing.T) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	out, stderr, status := runOrochi(`
from _zstd import ZstdCompressor as C, ZstdDecompressor as D
data = b'spam and eggs ' * 1000
for i in range(150):
    c = C(options={100: 9, 400: i % 2})
    z = c.compress(data, c.FLUSH_FRAME)
    c.compress(data)
    d = D()
    d.decompress(z, 100)
    d = D()
    assert d.decompress(z) == data
del c, d
print('ok')
`)
	if out != "ok\n" || status != 0 {
		t.Fatalf("status %d, output %q, %s", status, out, stderr)
	}
	for range 5 {
		runtime.GC()
	}
	runtime.ReadMemStats(&after)
	if after.HeapInuse > before.HeapInuse+64<<20 {
		t.Errorf("heap in use grew from %d to %d bytes", before.HeapInuse, after.HeapInuse)
	}
}
