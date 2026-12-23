package vm

import (
	"encoding/binary"
	"math/rand"
	"runtime"
	"testing"
)

// binasciiCodecsPrelude has the codecs of binascii with their options, and
// tell, which prints short results and the checksum of long ones.
const binasciiCodecsPrelude = `
import binascii, random
random.seed(20151)

def r(f, *a, **k):
    try:
        v = f(*a, **k)
    except Exception as e:
        return type(e).__name__ + ':' + str(e)
    return v

def tell(tag, results):
    s = repr(results)
    print(tag, s if len(s) < 300 else (len(s), binascii.crc32(s.encode())))

B = binascii
ROT85 = B.BASE85_ALPHABET[9:] + B.BASE85_ALPHABET[:9]
b64 = (B.b2a_base64, B.a2b_base64)
b32 = (B.b2a_base32, B.a2b_base32)
a85 = (B.b2a_ascii85, B.a2b_ascii85)
b85 = (B.b2a_base85, B.a2b_base85)
CANON = {'canonical': True}
IGN = {'ignorechars': b' \n\xff'}
CODECS = [
    ('b64', *b64, [{'newline': False}, {}, {'padded': False}, {'wrapcol': 8}, {'wrapcol': 77, 'newline': False}],
     [{}, {'strict_mode': True}, {'padded': False}, CANON, IGN, {'ignorechars': b''}, {'ignorechars': b'=', 'strict_mode': False}]),
    ('b64url', *b64, [{'alphabet': B.URLSAFE_BASE64_ALPHABET, 'newline': False}],
     [{'alphabet': B.URLSAFE_BASE64_ALPHABET}, {'alphabet': B.URLSAFE_BASE64_ALPHABET, 'strict_mode': True}]),
    ('b32', *b32, [{}, {'padded': False}, {'wrapcol': 8}, {'wrapcol': 77}],
     [{}, {'padded': False}, CANON, IGN]),
    ('b32hex', *b32, [{'alphabet': B.BASE32HEX_ALPHABET}], [{'alphabet': B.BASE32HEX_ALPHABET}]),
    ('a85', *a85, [{}, {'pad': True}, {'foldspaces': True}, {'wrapcol': 7}, {'wrapcol': 76}],
     [{}, {'foldspaces': True}, CANON, IGN, {'canonical': True, 'foldspaces': True, 'ignorechars': b'\n'}]),
    ('a85adobe', *a85, [{'adobe': True}, {'adobe': True, 'wrapcol': 9, 'pad': True}], [{'adobe': True}, {'adobe': True, **IGN}]),
    ('b85', *b85, [{}, {'pad': True}, {'wrapcol': 5}, {'wrapcol': 77}], [{}, CANON, IGN]),
    ('z85', *b85, [{'alphabet': B.Z85_ALPHABET}, {'alphabet': B.Z85_ALPHABET, 'pad': True}],
     [{'alphabet': B.Z85_ALPHABET}, {'alphabet': B.Z85_ALPHABET, **CANON}]),
    ('rot85', *b85, [{'alphabet': ROT85}], [{'alphabet': ROT85}, {'alphabet': ROT85, **IGN}]),
]

def data(n):
    # random bytes, with some words of zeros and of spaces on the borders of 4
    d = bytearray(random.randbytes(n))
    for i in range(0, n - 3, 4):
        k = random.randrange(8)
        if k < 2:
            d[i:i + 4] = (b'\0\0\0\0', b'    ')[k]
    return bytes(d)
`

// TestBinasciiCodecsRandom compares the encoders and decoders of binascii with
// CPython on random data of many lengths, with every option, and on texts that
// are damaged in one place.
func TestBinasciiCodecsRandom(t *testing.T) {
	checkSameAsCPython(t, binasciiCodecsPrelude+`
def damaged(e):
    yield e
    if not e: return
    i = random.randrange(len(e))
    for c in b' \n~zy=\x00\x80\xff"':
        yield e[:i] + bytes([c]) + e[i + 1:]
    for c in b' \nz=\xffA':
        yield e[:i] + bytes([c]) + e[i:]
    yield e[:i] + e[i + 1:]
    yield e[:-1]
    yield e[:-2]
    yield b'\n' * 7 + e + b' ' * 9
    yield b' '.join(e[j:j + 1] for j in range(len(e)))

for n in [*range(81), 255, 256, 1000, 1001, 1002, 1003, 4099]:
    for name, enc, dec, encopts, decopts in CODECS:
        for d in (data(n), random.randbytes(n), bytes(n), b' ' * n):
            for i, kw in enumerate(encopts):
                e = r(enc, d, **kw)
                tell((name, n, i), e)
                for j, dkw in enumerate(decopts):
                    if n > 24 and (i + j + n) % 3: continue
                    tell((name, n, i, j), [r(dec, s, **dkw) for s in damaged(e)])
            assert r(dec, bytearray(e), **decopts[0]) == r(dec, memoryview(e), **decopts[0]) == r(dec, e.decode(), **decopts[0])
`)
}

// TestBinasciiCodecsEveryByte puts each of the 256 bytes at each position of
// the first groups of a text, and groups around the greatest value into each
// place: what the loops for complete groups accept has to be what the loops
// for single characters accept.
func TestBinasciiCodecsEveryByte(t *testing.T) {
	checkSameAsCPython(t, binasciiCodecsPrelude+`
for name, enc, dec, encopts, decopts in CODECS:
    e = enc(random.randbytes(40), **encopts[0])
    for i in range(26):
        for j, dkw in enumerate(decopts):
            tell((name, i, j), [r(dec, e[:i] + bytes([c]) + e[i + 1:], **dkw) for c in range(256)])

for name, dec, alphabet, opts in [
    ('a85', B.a2b_ascii85, B.ASCII85_ALPHABET, [{}, CANON, IGN]),
    ('b85', B.a2b_base85, B.BASE85_ALPHABET, [{}, CANON, IGN]),
    ('z85', B.a2b_base85, B.Z85_ALPHABET, [{'alphabet': B.Z85_ALPHABET}]),
]:
    def group(v):
        out = []
        for _ in range(5):
            v, m = divmod(v, 85)
            out.append(alphabet[m])
        return bytes(reversed(out))
    good = group(0x01020304)
    for v in (0, 1, 84, 85, 7224, 7225, 0x20202020, 2**31 - 1, 2**31, 2**32 - 2, 2**32 - 1, 2**32, 2**32 + 1, 2**32 + 84, 85**5 - 1):
        for before in range(4):
            for after in range(3):
                for tail in (b'', alphabet[5:6], alphabet[5:7], alphabet[5:9], b' '):
                    for j, kw in enumerate(opts):
                        print(name, v, before, after, tail, j, r(dec, good * before + group(v) + good * after + tail, **kw))
    for s in (b'z', b'zz', b'zzzzz', b'zzzzzz', b'zzzzzzzzzz!', b'zzzzzyzzzz', good + b'z', good + b'z' + good, good + b'zzzz' + good + b'!!!!!z'):
        for cut in range(len(s) + 1):
            for j, kw in enumerate(opts + ([{'foldspaces': True}] if name == 'a85' else [])):
                print(name, s[cut:], j, r(dec, s[cut:], **kw), r(dec, s[:cut], **kw))
`)
}

// TestBinasciiCodecsResults looks at the objects that the codecs return: the
// one object of an empty result and of a result of one byte, the sizes, and
// the arguments that are objects of other types.
func TestBinasciiCodecsResults(t *testing.T) {
	checkSameAsCPython(t, binasciiCodecsPrelude+`
import sys
class S(bytes): pass
class Bad:
    def __buffer__(self, flags): raise ZeroDivisionError('no')
class View:
    def __init__(self, b): self.b = b
    def __buffer__(self, flags): print('get'); return memoryview(self.b)
    def __release_buffer__(self, view): print('release')
for f, a, kw in [
    (B.b2a_base64, b'', {'newline': False}), (B.b2a_base64, b'', {}), (B.a2b_base64, b'', {}), (B.a2b_base64, b'\n\n\n\n', {}),
    (B.a2b_base64, b'QQ==', {}), (B.a2b_base64, b'QUI=', {}), (B.a2b_base32, b'IE======', {}), (B.a2b_base32, b'', {}),
    (B.b2a_ascii85, bytes(1), {'pad': True}), (B.b2a_ascii85, bytes(4), {}), (B.b2a_ascii85, bytes(4000), {}), (B.b2a_ascii85, bytes(1600) + b'abcdefgh' * 300, {}),
    (B.a2b_ascii85, b'5l', {}), (B.a2b_ascii85, b'~>', {'adobe': True}), (B.a2b_base85, b'K>', {}), (B.a2b_base85, b'', {}),
    (B.a2b_hex, b'41', {}), (B.a2b_hex, b'4:1', {'ignorechars': b':'}), (B.a2b_hex, b'41' * 40 + b':' * 5000, {'ignorechars': b':'}),
    (B.a2b_base64, b'QUJD' + b'!' * 3000, {}), (B.a2b_base64, b'QUJD' * 900 + b'!' * 60, {}), (B.a2b_base64, b'QUJD' * 900 + b'QQ==', {}),
]:
    v = f(a, **kw)
    print(f.__name__, len(v), sys.getsizeof(v), v[:20], v[-20:], hash(v) == hash(bytes(bytearray(v))), len(v) > 1 or v is f(a, **kw), v == bytes(bytearray(v)))
for f, a in ((B.a2b_base64, b'QUJD QUJD'), (B.a2b_base32, b'ME====== '), (B.a2b_ascii85, b'5sd q,'), (B.a2b_base85, b'VPa !s'), (B.a2b_hex, b'41 41 ')):
    for ign in (b' ', b'', S(b' '), S(b''), bytearray(b' '), bytearray(), memoryview(b' x')[::1], memoryview(b' xx')[::2], View(b' '), View(b''), Bad(), ' ', None, 1):
        print(f.__name__, type(ign).__name__, r(f, a, ignorechars=ign))
        print(f.__name__, type(ign).__name__, r(f, View(a), ignorechars=ign))
for f, al in ((B.b2a_base64, B.URLSAFE_BASE64_ALPHABET), (B.b2a_base32, B.BASE32HEX_ALPHABET), (B.b2a_base85, B.Z85_ALPHABET)):
    for x in (al, S(al), bytearray(al), memoryview(al), View(al), View(b''), b'', al[1:], al + b'x', bytearray(), Bad(), 'x', None):
        print(f.__name__, type(x).__name__, r(f, bytes(range(200, 230)), alphabet=x))
b = bytearray(b'QUJD')
B.a2b_base64(b, ignorechars=b); B.b2a_base64(b); r(B.b2a_base64, b, alphabet=b); r(B.a2b_base85, b + b'~~~~~')
b += b'x' * 100
print(len(b))
`)
}

// TestBase85EncodeWords compares the digits of base85_encode_fast with the
// divisions of the C code, for words around the borders of its divisions.
func TestBase85EncodeWords(t *testing.T) {
	check := func(word uint32) {
		var in [4]byte
		var out, want [5]byte
		binary.BigEndian.PutUint32(in[:], word)
		if n, m := base85_encode_fast(in[:], out[:], &table_b2a_base85_digits, false, false); n != 4 || m != 5 {
			t.Fatalf("%#x: %d bytes, %d characters", word, n, m)
		}
		for i, v := 4, word; i >= 0; i-- {
			want[i] = table_b2a_base85[v%85]
			v /= 85
		}
		if out != want {
			t.Fatalf("%#x: %q, want %q", word, out[:], want[:])
		}
	}
	for v := uint32(0); v < 7225; v++ {
		check(v)
		check(v * 7225)
		check(v*7225 + v)
		check(^uint32(0) - v)
	}
	random := rand.New(rand.NewSource(1))
	for range 200000 {
		check(random.Uint32())
	}
}

// TestBinasciiCodecsMemoryLimit checks that each codec raises MemoryError for
// a result that does not fit into the memory limit, and works after that.
func TestBinasciiCodecsMemoryLimit(t *testing.T) {
	runtime.GC()
	prev := PyMem_SetMemoryLimit(noMemoryLimit)
	t.Cleanup(func() { PyMem_SetMemoryLimit(prev) })
	PyMem_SetMemoryLimit(PyMem_GetMemoryInUse() + 64<<20)
	stdout, stderr, status := runOrochi(`
import binascii
big = b'A' * (44 << 20)
for name in ('b2a_base64', 'a2b_base64', 'b2a_base32', 'a2b_base32', 'b2a_ascii85', 'a2b_ascii85', 'b2a_base85', 'a2b_base85'):
    f = getattr(binascii, name)
    try:
        print(name, len(f(big)))
    except MemoryError:
        print(name, 'MemoryError', len(f(b'A' * 40)))
`)
	const want = `b2a_base64 MemoryError 57
a2b_base64 MemoryError 30
b2a_base32 MemoryError 64
a2b_base32 MemoryError 25
b2a_ascii85 MemoryError 50
a2b_ascii85 MemoryError 32
b2a_base85 MemoryError 50
a2b_base85 MemoryError 32
`
	if stdout != want || stderr != "" || status != 0 {
		t.Errorf("status %d\nstdout:\n%s\nstderr:\n%s", status, stdout, stderr)
	}
}
