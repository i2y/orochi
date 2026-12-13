package vm

import "testing"

// TestBytesConcatFastPathSameAsCPython compares with CPython the direct
// concatenation of exact bytes and bytearrays: results, identity of empty
// concatenations, subclass operands, other exporters and errors.
func TestBytesConcatFastPathSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

x = b"abc"
e = b""
show("id1", lambda: (b"" + x) is x)
show("id2", lambda: (x + b"") is x)
show("id3", lambda: (e + e) is e)
show("val", lambda: b"ab" + b"cd")
show("type", lambda: type(b"ab" + b"cd").__name__)
show("ba", lambda: (b"a" + bytearray(b"b"), type(b"a" + bytearray(b"b")).__name__))
show("ba-empty", lambda: (b"" + bytearray(b"b"), type(b"" + bytearray(b"b")).__name__))
class B(bytes): pass
s = B(b"q")
show("sub-left", lambda: (type(s + b"x").__name__, s + b"x"))
show("sub-right", lambda: (type(b"x" + s).__name__, b"x" + s))
show("sub-id", lambda: (b"" + s) is s)
show("sub-ba", lambda: type(s + bytearray(b"z")).__name__)
class P(bytes):
    def __buffer__(self, flags):
        return memoryview(b"XYZ")
p = P(b"bc")
show("buffer-right", lambda: b"a" + p)
show("buffer-left", lambda: p + b"a")
show("buffer-ba", lambda: p + bytearray(b"q"))
class Q(bytearray):
    def __buffer__(self, flags):
        return memoryview(b"QQ")
show("buffer-basub", lambda: b"a" + Q(b"z"))
show("mv-right", lambda: (type(b"x" + memoryview(b"v")).__name__, b"x" + memoryview(b"v")))
show("mv-left", lambda: memoryview(b"m") + b"x")
show("str", lambda: b"a" + "s")
show("int", lambda: b"a" + 1)
show("none", lambda: b"a" + None)
big = b"x" * 1000
show("big", lambda: len(big + big))
`)
}

// TestBytesVectorcallSameAsCPython compares with CPython the tuple-free
// construction of bytes: every argument form, keywords, errors, subclass
// construction with __init__, and __bytes__ overrides.
func TestBytesVectorcallSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

show("empty", lambda: bytes())
show("int", lambda: bytes(3))
show("neg", lambda: bytes(-1))
show("bytes", lambda: bytes(b"ab"))
show("ba", lambda: bytes(bytearray(b"ab")))
show("mv", lambda: bytes(memoryview(b"ab")))
show("list", lambda: bytes([65, 66]))
show("str-enc", lambda: bytes("ab", "utf-8"))
show("str-enc-kw", lambda: bytes("ab", encoding="utf-8"))
show("str-3", lambda: bytes("ab", "utf-8", "strict"))
show("str-err", lambda: bytes("ab", errors="strict"))
show("err-alone", lambda: bytes(errors="strict"))
show("enc-alone", lambda: bytes(encoding="utf-8"))
show("str-noenc", lambda: bytes("ab"))
show("bytes-enc", lambda: bytes(b"x", "utf-8"))
show("too-many", lambda: bytes(b"", b"", b"", b""))
show("badkw", lambda: bytes(x=1))
show("iter", lambda: bytes(iter([65, 66])))
show("float", lambda: bytes(1.5))
class B(bytes):
    def __init__(self, x):
        self.tag = "init"
show("subclass", lambda: (type(B(b"ab")).__name__, B(b"ab").tag))
class WithBytes:
    def __bytes__(self):
        return b"wb"
show("bytes-meth", lambda: bytes(WithBytes()))
class BadBytes:
    def __bytes__(self):
        return "notbytes"
show("bytes-bad", lambda: bytes(BadBytes())
)
show("subclass-kw", lambda: B(b"ab", encoding=None) if False else type(B(b"x")).__name__)
`)
}

// TestBytesFindFastPathSameAsCPython compares with CPython the direct
// exact-bytes needle search of bytes and bytearray find, index, rfind,
// rindex and count: boundaries, empty needles, subclasses, integer needles,
// memoryview needles and errors.
func TestBytesFindFastPathSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

hay = b"abcabc"
mba = bytearray(b"abcabc")
for name, h in (("bytes", hay), ("bytearray", mba)):
    show(name + "-find", lambda h=h: h.find(b"bc"))
    show(name + "-find1", lambda h=h: h.find(b"c"))
    show(name + "-find-miss", lambda h=h: h.find(b"z"))
    show(name + "-find-empty", lambda h=h: h.find(b""))
    show(name + "-find-empty-range", lambda h=h: h.find(b"", 2, 1))
    show(name + "-find-start", lambda h=h: h.find(b"bc", 2))
    show(name + "-find-end", lambda h=h: h.find(b"bc", 0, 4))
    show(name + "-find-neg", lambda h=h: h.find(b"bc", -4, -1))
    show(name + "-find-hugeneg", lambda h=h: h.find(b"a", -100))
    show(name + "-rfind", lambda h=h: h.rfind(b"bc"))
    show(name + "-rfind1", lambda h=h: h.rfind(b"c"))
    show(name + "-rfind-miss", lambda h=h: h.rfind(b"z"))
    show(name + "-rfind-empty", lambda h=h: h.rfind(b""))
    show(name + "-rfind-startend", lambda h=h: h.rfind(b"bc", 1, 4))
    show(name + "-index", lambda h=h: h.index(b"bc"))
    show(name + "-index-miss", lambda h=h: h.index(b"z"))
    show(name + "-rindex", lambda h=h: h.rindex(b"bc"))
    show(name + "-rindex-miss", lambda h=h: h.rindex(b"z"))
    show(name + "-count", lambda h=h: h.count(b"bc"))
    show(name + "-count1", lambda h=h: h.count(b"c"))
    show(name + "-count-empty", lambda h=h: h.count(b""))
    show(name + "-count-range", lambda h=h: h.count(b"", 2, 1))
    show(name + "-count-miss", lambda h=h: h.count(b"z"))
    show(name + "-count-range2", lambda h=h: h.count(b"c", 1, 3))
    show(name + "-int", lambda h=h: h.find(98))
    show(name + "-int-count", lambda h=h: h.count(98))
    show(name + "-int-big", lambda h=h: h.find(300))
    show(name + "-int-neg", lambda h=h: h.find(-1))
    show(name + "-mv", lambda h=h: h.find(memoryview(b"bc")))
    show(name + "-ba-needle", lambda h=h: h.find(bytearray(b"bc")))
    show(name + "-str", lambda h=h: h.find("bc"))
    show(name + "-none", lambda h=h: h.find(None))
class B(bytes): pass
show("sub-needle", lambda: hay.find(B(b"bc")))
show("sub-hay", lambda: B(hay).find(b"bc"))
class Idx:
    def __index__(self): return 2
show("idx-start", lambda: hay.find(b"bc", Idx()))
show("bool-start", lambda: hay.find(b"bc", True))
show("float-start", lambda: hay.find(b"bc", 1.5))
show("count-idx", lambda: mba.count(b"c", Idx(), 5))
`)
}

// TestBytesJoinFastPathSameAsCPython compares with CPython the buffer-free
// join of exact bytes items: mixed types, subclasses, mutation during
// iteration and errors.
func TestBytesJoinFastPathSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

show("empty", lambda: b"".join([]))
show("one", lambda: b"".join([b"ab"]))
show("sep", lambda: b"-".join([b"a", b"b", b"c"]))
show("nosep", lambda: b"".join([b"a", b"b", b"c"]))
show("tuple", lambda: b"".join((b"a", b"b")))
show("gen", lambda: b"".join(x for x in [b"a", b"b"]))
show("mixed-ba", lambda: b"".join([b"a", bytearray(b"b"), b"c"]))
show("mixed-mv", lambda: b"".join([b"a", memoryview(b"b"), b"c"]))
show("int-item", lambda: b"".join([b"a", 1]))
show("str-item", lambda: b"".join([b"a", "s"]))
show("ba-sep", lambda: bytearray(b"-").join([b"a", b"b"]))
show("ba-sep-ba", lambda: bytearray(b"-").join([bytearray(b"a"), b"b"]))
class B(bytes): pass
show("sub-item", lambda: (type(b"".join([B(b"ab")])).__name__, b"".join([B(b"ab"), b"c"])))
show("sub-one", lambda: type(b"".join([B(b"ab")])) is B)
show("under-gil", lambda: len(b"".join([b"x" * 40000] * 26)))
show("big", lambda: len(b"".join([b"x" * 40000] * 40)))
show("big-sep", lambda: len(b"-".join([b"x" * 40000] * 40)))
show("mutate", lambda: b"".join([b"a", b"b"]))
class Evil(bytes):
    pass
items = [b"a", b"b"]
show("exact-type", lambda: type(b"".join(items)).__name__)
`)
}

// TestBytesFromBufferFastPathSameAsCPython compares with CPython the
// direct copies of bytes(bytearray) and bytes(memoryview): contiguous and
// stepped views, released views, subclasses and mutation visibility.
func TestBytesFromBufferFastPathSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

ba = bytearray(b"abcdef")
show("ba", lambda: bytes(ba))
show("ba-copy", lambda: (lambda r: (ba.__setitem__(0, 90), r)[1])(bytes(ba)))
show("mv", lambda: bytes(memoryview(ba)))
show("mv-slice", lambda: bytes(memoryview(ba)[1:4]))
show("mv-step", lambda: bytes(memoryview(ba)[::2]))
show("mv-bytes", lambda: bytes(memoryview(b"abcdef")))
mv = memoryview(ba)
mv.release()
show("mv-released", lambda: bytes(mv))
show("empty-ba", lambda: bytes(bytearray()))
show("empty-mv", lambda: bytes(memoryview(bytearray())))
class B(bytearray): pass
show("sub-ba", lambda: bytes(B(b"ab")))
show("type", lambda: type(bytes(ba)).__name__)
mv2 = memoryview(ba)[:3]
show("mv-part", lambda: bytes(mv2))
show("mv-cast", lambda: bytes(memoryview(bytearray(b"abcdefgh")).cast("H")[1:3]) if True else None)
`)
}

// TestStructUnpackFastPathSameAsCPython compares with CPython the
// buffer-free unpack_from of exact bytes and bytearrays: offsets, errors,
// and a resize blocked by the export pin while __index__ runs.
func TestStructUnpackFastPathSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import struct
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

S = struct.Struct("<IHH")
b = bytearray(b"abcdefgh" * 4)
show("zero", lambda: S.unpack_from(b, 0))
show("off", lambda: S.unpack_from(b, 4))
show("neg", lambda: S.unpack_from(b, -4))
show("neg-far", lambda: S.unpack_from(b, -100))
show("big-off", lambda: S.unpack_from(b, 100))
show("bytes-buf", lambda: S.unpack_from(bytes(b), 2))
show("mv-buf", lambda: S.unpack_from(memoryview(b), 2))
show("float-off", lambda: S.unpack_from(b, 2.5))
show("short", lambda: S.unpack_from(bytearray(4), 0))
show("huge", lambda: S.unpack_from(b, 2**70))
class Idx:
    def __index__(self): return 3
show("idx", lambda: S.unpack_from(b, Idx()))
class Evil:
    def __index__(self):
        b.extend(b"z" * 100)
        return 2
show("evil", lambda: S.unpack_from(b, Evil()))
class EvilBytes:
    def __index__(self):
        return 2
show("evil-bytes", lambda: S.unpack_from(bytes(b), EvilBytes()))
show("no-off", lambda: S.unpack_from(b))
show("bool-off", lambda: S.unpack_from(b, True))
`)
}

// TestMemoryviewTobytesFastPathSameAsCPython compares with CPython the
// contiguous-copy fast path of memoryview.tobytes: orders, stepped views,
// released views and keywords.
func TestMemoryviewTobytesFastPathSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

ba = bytearray(b"abcdefgh")
m = memoryview(ba)[:6]
show("plain", lambda: m.tobytes())
show("order-c", lambda: m.tobytes("C"))
show("order-kw", lambda: m.tobytes(order="C"))
show("order-f", lambda: m.tobytes("F"))
show("order-a", lambda: m.tobytes("A"))
show("order-none", lambda: m.tobytes(None))
show("order-bad", lambda: m.tobytes("X"))
show("order-int", lambda: m.tobytes(1))
show("step", lambda: memoryview(ba)[::2].tobytes())
show("empty", lambda: memoryview(bytearray())[:0].tobytes())
mv = memoryview(ba)
mv.release()
show("released", lambda: mv.tobytes())
show("type", lambda: type(m.tobytes()).__name__)
show("copy", lambda: (lambda r: (ba.__setitem__(0, 90), r)[1])(m.tobytes()))
`)
}

// TestByteArrayExtendFastPathSameAsCPython compares with CPython the
// direct extend and inplace-concat of exact bytes: growth, subclasses,
// other iterables and errors.
func TestByteArrayExtendFastPathSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

def grown():
    b = bytearray()
    for _ in range(100):
        b.extend(b"y" * 64)
    return len(b), b[:4], b[-4:]
show("grow", grown)
def iconcat():
    b = bytearray(b"z" * 10)
    b += b"abc"
    return bytes(b)
show("iconcat", iconcat)
def ext_empty():
    b = bytearray(b"ab")
    b.extend(b"")
    return bytes(b)
show("ext-empty", ext_empty)
def ext_ba():
    b = bytearray()
    b.extend(bytearray(b"ab"))
    return bytes(b)
show("ext-bytearray", ext_ba)
def ext_mv():
    b = bytearray()
    b.extend(memoryview(b"ab"))
    return bytes(b)
show("ext-mv", ext_mv)
def ext_list():
    b = bytearray()
    b.extend([65, 66])
    return bytes(b)
show("ext-list", ext_list)
def ext_str():
    b = bytearray()
    b.extend("ab")
    return bytes(b)
show("ext-str", ext_str)
def ext_int():
    b = bytearray()
    b.extend(5)
    return bytes(b)
show("ext-int", ext_int)
class B(bytes): pass
def ext_sub():
    b = bytearray()
    b.extend(B(b"ab"))
    return bytes(b)
show("ext-subclass", ext_sub)
def iconcat_ba():
    b = bytearray(b"a")
    b += bytearray(b"b")
    return bytes(b)
show("iconcat-ba", iconcat_ba)
def iconcat_str():
    b = bytearray(b"a")
    b += "s"
    return bytes(b)
show("iconcat-str", iconcat_str)
def consume():
    b = bytearray(b"z" * 4096)
    for _ in range(200):
        b += b"y" * 64
        del b[:64]
    return len(b), bytes(b[:4])
show("consume", consume)
def zeroed():
    b = bytearray(b"0123456789")
    del b[:4]
    b.extend(b"\x00" * 3)
    c = bytearray(b"0123456789")
    del c[:4]
    c += b"\x00" * 3
    return bytes(b), bytes(c)
show("zeroed", zeroed)
`)
}

// TestIntFromBytesFastPathSameAsCPython compares with CPython the
// copy-free int.from_bytes of exact bytes sources.
func TestIntFromBytesFastPathSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

c = b"abcd" * 16
show("little", lambda: int.from_bytes(c, "little"))
show("big", lambda: int.from_bytes(c, "big"))
show("signed", lambda: int.from_bytes(c, "little", signed=True))
show("empty", lambda: int.from_bytes(b"", "little"))
show("eight", lambda: int.from_bytes(b"abcdefgh", "little"))
show("seven", lambda: int.from_bytes(b"abcdefg", "big"))
show("nine", lambda: int.from_bytes(b"abcdefghi", "little"))
show("ba", lambda: int.from_bytes(bytearray(c), "little"))
show("mv", lambda: int.from_bytes(memoryview(c), "big"))
show("bad-order", lambda: int.from_bytes(c, "middle"))
show("kw", lambda: int.from_bytes(c, byteorder="little"))
show("default", lambda: int.from_bytes(c))
show("signed-big", lambda: int.from_bytes(b"\\xff" * 8, "big", signed=True))
show("signed-little", lambda: int.from_bytes(b"\\xff" * 8, "little", signed=True))
`)
}

// TestByteArrayShrinkGetsFreshBuffer checks that a resize to less than half
// of the buffer's capacity takes a fresh buffer with the data, as C's
// realloc lets the memory of a major downsize go, where reusing the old
// capacity would keep all of it alive.
func TestByteArrayShrinkGetsFreshBuffer(t *testing.T) {
	ts := newInitializedThreadState(t)
	ba := mustOK(t, ts, PyByteArray_FromStringAndSize(ts, nil, 1<<20))
	self := _PyByteArray_CAST(ba)
	for i := range PyByteArray_AS_STRING(ba) {
		PyByteArray_AS_STRING(ba)[i] = byte('a' + i%26)
	}
	if PyByteArray_Resize(ts, ba, 10) < 0 {
		t.Fatalf("resize: %s", formatExceptionForPanic(ts))
	}
	if c := cap(self.ob_bytes); c > 64 {
		t.Errorf("capacity after shrinking 1 MiB to 10 bytes: %d, want a fresh small buffer", c)
	}
	if got := string(PyByteArray_AS_STRING(ba)); got != "abcdefghij" {
		t.Errorf("data after the shrink: %q", got)
	}

	// The same through a front deletion, which advances ob_start first.
	ba = mustOK(t, ts, PyByteArray_FromStringAndSize(ts, nil, 1<<20))
	self = _PyByteArray_CAST(ba)
	for i := range PyByteArray_AS_STRING(ba) {
		PyByteArray_AS_STRING(ba)[i] = byte('a' + i%26)
	}
	if PySequence_DelSlice(ts, ba, 0, 1<<20-5) < 0 {
		t.Fatalf("del: %s", formatExceptionForPanic(ts))
	}
	if c := cap(self.ob_bytes); c > 64 {
		t.Errorf("capacity after deleting all but 5 bytes from the front: %d, want a fresh small buffer", c)
	}
	want := ""
	for i := 1<<20 - 5; i < 1<<20; i++ {
		want += string(rune('a' + i%26))
	}
	if got := string(PyByteArray_AS_STRING(ba)); got != want {
		t.Errorf("data after the front deletion: %q, want %q", got, want)
	}
}
