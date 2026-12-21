package vm

import "testing"

// TestPy315BinasciiFastPaths compares the base64 and base32 codecs of
// binascii with CPython 3.15 on inputs that cross the boundary between the
// fast path (complete groups) and the slow path (padding, invalid
// characters, partial groups): every length, a stray character at every
// position, every option, custom alphabets, the messages of the failures,
// and round trips of bytes from a fixed generator.
func TestPy315BinasciiFastPaths(t *testing.T) {
	checkSameAsCPython315(t, `
import binascii

def r(f, *a, **k):
    try:
        v = f(*a, **k)
    except Exception as e:
        return type(e).__name__ + ":" + str(e)
    return v.hex() if isinstance(v, bytes) else repr(v)

seed = 12345
def rnd(n):
    global seed
    out = bytearray()
    for _ in range(n):
        seed = (seed * 1103515245 + 12345) & 0x7fffffff
        out.append((seed >> 16) & 255)
    return bytes(out)

def show(tag, *parts):
    print(tag, *parts)

MODES = [
    ("def", {}),
    ("strict", {"strict_mode": True}),
    ("nopad", {"padded": False}),
    ("canon", {"canonical": True}),
    ("ign_sp", {"ignorechars": b" \n"}),
    ("ign_eq", {"ignorechars": b"="}),
    ("ign_bang", {"ignorechars": b"!", "strict_mode": True}),
    ("strict_nopad", {"strict_mode": True, "padded": False}),
]
MODES32 = [(n, {k: v for k, v in kw.items() if k != "strict_mode"}) for n, kw in MODES]

STD64 = binascii.BASE64_ALPHABET
URL64 = STD64[:62] + b"-_"
ROT64 = STD64[5:] + STD64[:5]
STD32 = binascii.BASE32_ALPHABET
HEX32 = b"0123456789ABCDEFGHIJKLMNOPQRSTUV"
ROT32 = STD32[7:] + STD32[:7]

# ---- base64: every length, whole and cut
for n in range(41):
    d = rnd(n)
    e = binascii.b2a_base64(d, newline=False)
    show("b64len", n, e.decode(), r(binascii.b2a_base64, d), r(binascii.b2a_base64, d, padded=False),
         r(binascii.b2a_base64, d, wrapcol=8, newline=False), r(binascii.b2a_base64, d, wrapcol=1))
    for cut, s in (("full", e), ("nopad", e.rstrip(b"=")), ("drop1", e[:-1]), ("drop2", e[:-2]), ("pad3", e + b"=")):
        for name, kw in MODES:
            show("a64", n, cut, name, r(binascii.a2b_base64, s, **kw))

# ---- base64: a stray character at every position
base = binascii.b2a_base64(bytes(range(16)), newline=False)
for c in b"=! \nA":
    ch = bytes([c])
    for pos in range(len(base) + 1):
        s = base[:pos] + ch + base[pos:]
        for name, kw in MODES:
            show("a64ins", repr(ch), pos, name, r(binascii.a2b_base64, s, **kw))
    for pos in range(len(base)):
        s = base[:pos] + ch + base[pos + 1:]
        for name, kw in MODES[:4]:
            show("a64sub", repr(ch), pos, name, r(binascii.a2b_base64, s, **kw))

# ---- base64: padding in the middle and at the end
for s in (b"QQ==QQ==", b"QQ=QQ", b"QQ===", b"====", b"=QQ=", b"Q=", b"QUJD=", b"QUJDRA=", b"QUJDRA==", b"QUJDRA===",
          b"QQ==\nQQ==", b"QQ= =", b"QUI=QUI=", b"QUJDQQ==QUJD", b"QUJD=QUJD", b"A", b"AAAAA", b"AAAAAAAAA", b"AB", b"ABC",
          b"ABCD ABCD", b"ABCD\nABCD=", b"ABCD=ABCD", b"AAAA====", b"AAA=====", b"AA======", b"\xff\xfeAAAA", b"AAAA\x80"):
    for name, kw in MODES:
        show("a64pad", s, name, r(binascii.a2b_base64, s, **kw))

# ---- base64: custom alphabets
for an, alpha in (("std", STD64), ("url", URL64), ("rot", ROT64)):
    for n in range(0, 41, 3):
        d = rnd(n)
        e = binascii.b2a_base64(d, alphabet=alpha, newline=False)
        show("b64alpha", an, n, e.decode(), r(binascii.b2a_base64, d, alphabet=alpha, padded=False, newline=False))
        for cut, s in (("full", e), ("drop1", e[:-1]), ("bad", e + b"+"), ("ins", e[:5] + b"!" + e[5:])):
            for name, kw in MODES[:5]:
                show("a64alpha", an, n, cut, name, r(binascii.a2b_base64, s, alphabet=alpha, **kw))
for bad in (STD64[:63], STD64 + b"A", b"", bytearray(STD64), memoryview(STD64), "x" * 64, None):
    show("a64badalpha", type(bad).__name__, len(bad) if bad is not None else -1, r(binascii.a2b_base64, b"QUJD", alphabet=bad))
    show("b64badalpha", type(bad).__name__, len(bad) if bad is not None else -1, r(binascii.b2a_base64, b"ABC", alphabet=bad))
show("b64alpha_ba", r(binascii.b2a_base64, b"hello", alphabet=bytearray(URL64)), r(binascii.b2a_base64, b"hello", alphabet=memoryview(ROT64)))

# ---- base64: round trips, with lines and wrapping
for n in (0, 1, 2, 3, 4, 5, 47, 48, 49, 90, 255, 256, 1000, 1400, 1401, 1402):
    d = rnd(n)
    for wrapcol in (0, 1, 4, 5, 8, 76, 100):
        for nl in (True, False):
            for padded in (True, False):
                e = binascii.b2a_base64(d, wrapcol=wrapcol, newline=nl, padded=padded)
                back = r(binascii.a2b_base64, e, padded=padded)
                strict = r(binascii.a2b_base64, e, strict_mode=True, ignorechars=b"\n", padded=padded)
                show("b64rt", n, wrapcol, nl, padded, len(e), back == d.hex() or back, strict == d.hex() or strict)
    e = binascii.b2a_base64(d, alphabet=URL64)
    show("b64rt_alpha", n, r(binascii.a2b_base64, e, alphabet=URL64) == d.hex())

# ---- base32: every length, whole and cut
for n in range(41):
    d = rnd(n)
    e = binascii.b2a_base32(d)
    show("b32len", n, e.decode(), r(binascii.b2a_base32, d, padded=False), r(binascii.b2a_base32, d, wrapcol=8),
         r(binascii.b2a_base32, d, wrapcol=1))
    for cut, s in (("full", e), ("nopad", e.rstrip(b"=")), ("drop1", e[:-1]), ("drop2", e[:-2]), ("pad9", e + b"=")):
        for name, kw in MODES32:
            show("a32", n, cut, name, r(binascii.a2b_base32, s, **kw))

# ---- base32: a stray character at every position
base = binascii.b2a_base32(bytes(range(16)))
for c in b"=! \nA1":
    ch = bytes([c])
    for pos in range(len(base) + 1):
        s = base[:pos] + ch + base[pos:]
        for name, kw in MODES32:
            show("a32ins", repr(ch), pos, name, r(binascii.a2b_base32, s, **kw))
    for pos in range(len(base)):
        s = base[:pos] + ch + base[pos + 1:]
        for name, kw in MODES32[:4]:
            show("a32sub", repr(ch), pos, name, r(binascii.a2b_base32, s, **kw))

# ---- base32: padding in the middle and at the end
for s in (b"MY======MY======", b"MY=====MY", b"MY=======", b"========", b"=MY=====", b"M=", b"MZXQ====", b"MZXQ===",
          b"MZXQ=====", b"MZXW6===", b"MZXW6YQ=", b"MZXW6YQ==", b"MZXW6YTB", b"MZXW6YTBOI======", b"MZXW6YTB=MZXW6YTB",
          b"MZXW6YTBMZXW6YTB\n", b"A", b"AAAAAAAAA", b"AAAAAAAAAAA", b"AAAAAAAAAAAAAA", b"AB", b"ABC",
          b"AAAAAAAA ======", b"AAAAAAAA========", b"AAAAAA==", b"AAAA====AAAA====", b"\xff\xfeAAAAAAAA", b"AAAAAAAA\x80"):
    for name, kw in MODES32:
        show("a32pad", s, name, r(binascii.a2b_base32, s, **kw))

# ---- base32: custom alphabets
for an, alpha in (("std", STD32), ("hex", HEX32), ("rot", ROT32)):
    for n in range(0, 41, 3):
        d = rnd(n)
        e = binascii.b2a_base32(d, alphabet=alpha)
        show("b32alpha", an, n, e.decode(), r(binascii.b2a_base32, d, alphabet=alpha, padded=False))
        for cut, s in (("full", e), ("drop1", e[:-1]), ("bad", e + b"!"), ("ins", e[:5] + b" " + e[5:])):
            for name, kw in MODES32[:5]:
                show("a32alpha", an, n, cut, name, r(binascii.a2b_base32, s, alphabet=alpha, **kw))
for bad in (STD32[:31], STD32 + b"A", b"", bytearray(STD32), memoryview(STD32), "x" * 32, None):
    show("a32badalpha", type(bad).__name__, len(bad) if bad is not None else -1, r(binascii.a2b_base32, b"MZXW6===", alphabet=bad))
    show("b32badalpha", type(bad).__name__, len(bad) if bad is not None else -1, r(binascii.b2a_base32, b"ABC", alphabet=bad))

# ---- base32: round trips
for n in (0, 1, 2, 3, 4, 5, 6, 39, 40, 41, 255, 256, 875, 1000, 1400):
    d = rnd(n)
    for wrapcol in (0, 1, 8, 9, 16, 76, 100):
        for padded in (True, False):
            e = binascii.b2a_base32(d, wrapcol=wrapcol, padded=padded)
            back = r(binascii.a2b_base32, e, padded=padded, ignorechars=b"\n")
            show("b32rt", n, wrapcol, padded, len(e), back == d.hex() or back)
    e = binascii.b2a_base32(d, alphabet=HEX32)
    show("b32rt_alpha", n, r(binascii.a2b_base32, e, alphabet=HEX32) == d.hex())

# ---- the argument checks of the wrappers
show("args", r(binascii.a2b_base64, "QUJD"), r(binascii.a2b_base64, "QUJD\xe9"), r(binascii.a2b_base64, 5),
     r(binascii.a2b_base32, "MZXW6==="), r(binascii.a2b_base32, "MZXW6\xe9"), r(binascii.b2a_base64, "x"),
     r(binascii.b2a_base32, 5), r(binascii.a2b_base64, bytearray(b"QUJD")), r(binascii.a2b_base64, memoryview(b"QUJD")),
     r(binascii.a2b_base64, b"QUJD", strict_mode=True, ignorechars=b""), r(binascii.a2b_base64, b"QUJD", ignorechars="x"))
`)
}
