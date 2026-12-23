package vm

import (
	"testing"
	"unsafe"
)

// A bytearray that extend filled from a large bytes object has the memory of
// that object until something wants its bytes (PyByteArrayObject.lent). After
// each step, whatever it is, the object holds what it held.
func TestByteArrayLentSameAsCPython(t *testing.T) {
	withoutCompiledFunctions(t)
	checkSameAsCPython(t, `
import array, binascii, functools, hashlib, io, operator, pickle, random, re, struct, sys, zlib
def fresh(n, seed): return bytes(random.Random(seed).choices(b'ab \n,XYz0\x00\xff', k=n))
def digest(x):
    if isinstance(x, (bytes, bytearray)): return type(x).__name__, len(x), hashlib.md5(x).hexdigest()[:12]
    if isinstance(x, (list, tuple)): return type(x).__name__, len(x), hashlib.md5(repr(x).encode()).hexdigest()[:12]
    if isinstance(x, str) and len(x) > 60: return 'str', len(x), hashlib.md5(x.encode('utf-8', 'surrogatepass')).hexdigest()[:12]
    return x if isinstance(x, (int, str, type(None), bool, float)) else type(x).__name__
def dele(b, i): del b[i]
def view(b):
    with memoryview(b) as m: m[3] = 200; m[-1] = 7; return bytes(m[:9])
def views(b):
    m = memoryview(b)
    try: b.append(1)
    except BufferError as e: r = str(e)
    m[0] = 99; m.release(); b.append(2); return r
def pack(b): struct.pack_into('<IQ', b, 5, 0xffffffff, 1); return struct.unpack_from('<IQ', b, 5)
def readinto(b): return io.BytesIO(b'QQQQ' * 10).readinto(b)
def pickled(b):
    bufs = []; s = pickle.dumps(pickle.PickleBuffer(b), protocol=5, buffer_callback=bufs.append)
    r = pickle.loads(s, buffers=bufs); r[1] = 77; return r is b, digest(pickle.loads(pickle.dumps(b)))
def iterate(b):
    n = 0
    for i, x in enumerate(b):
        n = (n * 31 + x) % 1000003
        if i == 10: b[12] = 201
        if i == 40: break
    return n
def bad(b): b[2:4] = 5
def setself(b): b[5:9] = b
def concat(b): b += b; return len(b)
def fill(b):
    for i in range(0, 300): b[i] = i % 256
def reads(b): return b[0], b[-1], b[len(b) // 2], len(b), bool(b), b == b, b != b'x'
def getsize(b): return sys.getsizeof(b), b.__alloc__()
OPS = {
 'reads': reads, 'set0': lambda b: operator.setitem(b, 0, 65), 'setneg': lambda b: b.__setitem__(-1, 66), 'fill': fill, 'del0': lambda b: dele(b, 0),
 'delend': lambda b: dele(b, -1), 'delslice': lambda b: dele(b, slice(0, 5000)), 'delmid': lambda b: dele(b, slice(100, 200)), 'delstep': lambda b: dele(b, slice(None, None, 3)),
 'delall': lambda b: dele(b, slice(None)), 'setslice': lambda b: operator.setitem(b, slice(3, 6), b'12345678'), 'setsame': lambda b: operator.setitem(b, slice(3, 6), b'123'),
 'setless': lambda b: operator.setitem(b, slice(0, 100), b'1'), 'setstep': lambda b: operator.setitem(b, slice(0, 20, 2), b'0123456789'), 'setself': setself, 'bad': bad,
 'append': lambda b: b.append(5), 'extend': lambda b: b.extend(b'tail'), 'extendbig': lambda b: b.extend(b'T' * 20000), 'extendself': lambda b: b.extend(b), 'extenditer': lambda b: b.extend(range(200)),
 'extendlist': lambda b: b.extend([1, 2, 3]), 'extendbad': lambda b: b.extend([1, 2, 300]), 'iadd': lambda b: digest(operator.iadd(b, b'plus')), 'concat': concat, 'imul': lambda b: digest(operator.imul(b, 2)),
 'imul0': lambda b: digest(operator.imul(b, 0)), 'imul1': lambda b: digest(operator.imul(b, 1)), 'mul': lambda b: b * 2, 'add': lambda b: b + b'x', 'radd': lambda b: b'x' + b,
 'insert0': lambda b: b.insert(0, 1), 'insertmid': lambda b: b.insert(500, 1), 'pop': lambda b: b.pop(), 'pop0': lambda b: b.pop(0), 'popmid': lambda b: b.pop(77), 'remove': lambda b: b.remove(97),
 'reverse': lambda b: b.reverse(), 'clear': lambda b: b.clear(), 'resize_up': lambda b: b.resize(len(b) + 10), 'resize_down': lambda b: b.resize(len(b) - 10), 'resize_far': lambda b: b.resize(20),
 'resize0': lambda b: b.resize(0), 'resize_same': lambda b: b.resize(len(b)), 'take': lambda b: b.take_bytes(), 'taken': lambda b: b.take_bytes(len(b)), 'take10': lambda b: b.take_bytes(10),
 'takemost': lambda b: b.take_bytes(max(len(b) - 10, 0)), 'takeneg': lambda b: b.take_bytes(-10), 'take0': lambda b: b.take_bytes(0), 'takebad': lambda b: b.take_bytes(len(b) + 1),
 'view': view, 'views': views, 'pack': pack, 'readinto': readinto, 'pickled': pickled, 'iterate': iterate, 'sum': lambda b: sum(b), 'list': lambda b: list(b), 'rev': lambda b: list(reversed(b)),
 'upper': lambda b: b.upper(), 'title': lambda b: b.title(), 'swapcase': lambda b: b.swapcase(), 'capitalize': lambda b: b.capitalize(), 'expandtabs': lambda b: b.expandtabs(), 'zfill': lambda b: b.zfill(len(b) + 3),
 'center': lambda b: b.center(len(b) + 5), 'ljust': lambda b: b.ljust(1), 'strip': lambda b: b.strip(b'ab '), 'split': lambda b: b.split(b','), 'splitlines': lambda b: b.splitlines(), 'partition': lambda b: b.partition(b'X'),
 'rpartition': lambda b: b.rpartition(b'nothing'), 'replace': lambda b: b.replace(b'a', b'bb'), 'replace1': lambda b: b.replace(b'a', b'c'), 'translate': lambda b: b.translate(None, b'a'), 'find': lambda b: (b.find(b'zz'), b.rfind(b'a'), b.index(b'X'), b.count(b'\n')),
 'in': lambda b: (97 in b, b'Xz' in b), 'starts': lambda b: (b.startswith(b'a'), b.endswith(b'a')), 'decode': lambda b: b.decode('latin-1'), 'hex': lambda b: b.hex(), 'repr': lambda b: repr(b), 'copy': lambda b: b.copy(),
 'slice': lambda b: b[10:-10], 'slicestep': lambda b: b[::7], 'bytes': lambda b: bytes(b), 'bytearray': lambda b: bytearray(b), 'join': lambda b: b.join([b'1', b'2', b'3']), 'joined': lambda b: b''.join([b, b]), 'cmp': lambda b: (b < b'b', b == bytes(b), b'a' >= b),
 'crc': lambda b: (zlib.crc32(b), binascii.crc32(b)), 'b64': lambda b: binascii.b2a_base64(b), 're': lambda b: len(re.findall(rb'a+', b)), 'resub': lambda b: re.sub(rb'a', b'', b), 'mod': lambda b: digest(bytearray(b'%s') % b), 'array': lambda b: array.array('B', b).tobytes(),
 'getsize': getsize, 'init': lambda b: b.__init__(b'new'), 'initn': lambda b: b.__init__(4), 'int': lambda b: int(b), 'reduce': lambda b: digest(b.__reduce_ex__(2)[1]), 'isalpha': lambda b: (b.isalpha(), b.isascii(), b.islower(), b.isspace()), 'removeprefix': lambda b: b.removeprefix(b'a'),
}
class Sub(bytearray): pass
def run(cls, n, names, seed):
    src = fresh(n, seed); want = fresh(n, seed); h = hash(src)
    b = cls(); b.extend(src); out = []; kept = []; again = random.Random(seed)
    for name in names:
        try: r = OPS[name](b)
        except Exception as e: r = type(e).__name__ + str(e)[:80]
        if isinstance(r, bytes): kept.append((r, bytes(bytearray(r))))
        out.append((name, digest(r), digest(b)))
        assert src == want, ('the source has changed', name)
        for x, y in kept: assert x == y, ('a result has changed', name)
        # digest has read b, which has its own memory now: start again.
        if again.random() < .6: b.clear(); b.extend(src)
    assert hash(bytes(bytearray(src))) == h
    return out
# Each operation alone, on sizes around the limit, then before and after each kind of others.
for name in OPS:
    for n in (16383, 16384, 40001): print(name, n, run(bytearray, n, [name, 'append', name, 'take'], n))
    print('Sub', run(Sub, 20000, [name, 'take', name], 5))
rnd = random.Random(1)
for seed in range(150):
    names = rnd.choices(list(OPS), k=12); r = run(bytearray, rnd.choice((16384, 17000, 65536)), names, seed)
    print(seed, names, hashlib.md5(repr(r).encode()).hexdigest(), r[-1])
# The object that take_bytes gives is another one.
x = fresh(50000, 3); b = bytearray(); b.extend(x); y = b.take_bytes(); print(y is x, y == x, len(b), b, b.take_bytes())
b.extend(x); b.extend(x); print(digest(b), digest(b.take_bytes(50000)), digest(b.take_bytes()), b)
class B(bytes): pass
b.extend(B(x)); b[0] ^= 255; print(digest(b), B(x) == x)
i = iter(b); b.clear(); b.extend(x); b[1] ^= 255; b.clear(); b.extend(x); print([next(i) for _ in range(5)], next(i) == x[5])
`)
}

// lent is what the test above is about: extend uses it, and only without a
// memory limit.
func TestByteArrayLentIsUsed(t *testing.T) {
	withoutCompiledFunctions(t)
	ts := newInitializedThreadState(t)
	src := PyBytes_FromStringAndSize(string(make([]byte, bytearrayLendMin)))
	b := PyByteArray_FromStringAndSize(ts, nil, 0)
	if bytearray_extend(ts, b, src).IsNULL() || _PyByteArray_CAST(b).lent == nil {
		t.Fatal("extend made a copy")
	}
	PyByteArray_AS_STRING(b)[0] = 1
	if _PyByteArray_CAST(b).lent != nil || PyBytes_AS_STRING(src)[0] != 0 || PyByteArray_AS_STRING(b)[0] != 1 {
		t.Error("the bytearray has no memory of its own after PyByteArray_AS_STRING")
	}
	if n := unsafe.Sizeof(PyByteArrayObject{}); n > 120 {
		t.Errorf("a bytearray has %d bytes, which makes each new one dearer", n)
	}
	prev := PyMem_SetMemoryLimit(1 << 40)
	defer PyMem_SetMemoryLimit(prev)
	b = PyByteArray_FromStringAndSize(ts, nil, 0)
	if bytearray_extend(ts, b, src).IsNULL() || _PyByteArray_CAST(b).lent != nil {
		t.Error("extend made no copy under a memory limit")
	}
}

// extend lends nothing in a program with compiled functions. Where a bytearray
// is lent all the same, compiled code leaves its items and stores to the
// interpreter, and an iteration goes on.
func TestAOTByteArrayLent(t *testing.T) {
	ts := newInitializedThreadState(t)
	data := make([]byte, bytearrayLendMin)
	for i := range data {
		data[i] = byte(i * 7)
	}
	src := PyBytes_FromStringAndSize(string(data))
	lent := func() Value {
		b := PyByteArray_FromStringAndSize(ts, nil, 0)
		if bytearray_extend(ts, b, src).IsNULL() {
			t.Fatal("extend")
		}
		return b
	}
	aotRegistry.n.Add(1)
	b := lent()
	aotRegistry.n.Add(-1)
	if _PyByteArray_CAST(b).lent != nil {
		t.Error("extend made no copy in a program with compiled functions")
	}
	withoutCompiledFunctions(t)
	b = lent()
	n := int64(len(data))
	for _, i := range []int64{0, 1, n - 1, -1, -n, n, -n - 1} {
		if _, ok := AOTByteArrayItem(b, i); ok || AOTByteArrayStore(b, i, 1) {
			t.Errorf("item or store %d of a lent bytearray", i)
		}
		x, ok := AOTByteArrayNext(b, i)
		if in := i >= 0 && i < n; ok != in || in && x != int64(data[i]) {
			t.Errorf("next %d: %d %v", i, x, ok)
		}
	}
	if _PyByteArray_CAST(b).lent == nil {
		t.Error("the bytearray is not lent any more")
	}
	PyByteArray_AS_STRING(b)
	if !AOTByteArrayStore(b, -1, 200) || PyBytes_AS_STRING(src) != string(data) {
		t.Error("a store into a bytearray that was lent")
	}
	if x, ok := AOTByteArrayItem(b, n-1); !ok || x != 200 {
		t.Errorf("item after the store: %d %v", x, ok)
	}
}

// withoutCompiledFunctions lets extend lend during the test t: the tests of
// compiled code leave functions registered.
func withoutCompiledFunctions(t *testing.T) {
	n := aotRegistry.n.Load()
	aotRegistry.n.Add(-n)
	t.Cleanup(func() { aotRegistry.n.Add(n) })
}
