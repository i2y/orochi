package vm

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

// Tests of the in-place concatenation of strs (unicode_concat.go): a result
// may live in the spare capacity of its left operand's buffer. What a
// program can see must stay CPython's: no str ever changes, and sizes,
// hashes, kinds and the dunder dispatch are the same. The programs run on
// CPython and on orochi and must print the same.

// TestStrConcatChainSameAsCPython grows strings by appending, keeping every
// intermediate value, and checks all of them at the end: appending into a
// buffer must not change what an earlier string, or a string made from the
// same prefix, shows.
func TestStrConcatChainSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def chain(piece, n):
    s = ""
    snaps = []
    for i in range(n):
        s += piece(i)
        snaps.append(s)
    return s, snaps

def check(name, piece, n):
    s, snaps = chain(piece, n)
    parts = [piece(i) for i in range(n)]
    ok = True
    acc = ""
    for i, snap in enumerate(snaps):
        acc = "".join(parts[:i + 1])
        if snap != acc or len(snap) != len(acc) or hash(snap) != hash(acc):
            ok = False
            print(name, "mismatch at", i)
            break
    print(name, ok, len(s), sys.getsizeof(s), s.isascii(), hash(s) == hash("".join(parts)), s == "".join(parts))

check("x", lambda i: "x", 300)
check("digits", lambda i: str(i), 400)
check("pieces", lambda i: "ab" * (i % 7), 300)
check("latin1", lambda i: "\xe9" if i % 5 == 0 else "a", 300)
check("ucs2", lambda i: "€" if i % 9 == 0 else "a", 300)
check("ucs4", lambda i: "\U0001f600" if i % 11 == 0 else "b", 300)
check("mixed", lambda i: ["a", "\xe9", "€", "\U0001f600", "z"][i % 5], 300)
check("big", lambda i: "0123456789" * 30, 40)

# forks: several results from one prefix, each extended on
base = ""
for i in range(100):
    base += "base%d;" % i
forks = []
for k in range(20):
    f = base + "fork%d" % k
    for j in range(10):
        f += "|%d.%d" % (k, j)
    forks.append(f)
print(all(f.startswith(base) and f.endswith("|%d.9" % k) for k, f in enumerate(forks)), len(base), len(set(forks)))
b2 = base + "A"
b3 = base + "B"
b4 = b2 + "C"
b5 = b2 + "D"
print(b2[-3:], b3[-3:], b4[-3:], b5[-3:], len(b2), len(b3), len(b4), len(b5), base[-4:])
# the left operand's own value is the same after being extended
t = "q" * 40
t1 = t + "1"; t2 = t1 + "2"; t3 = t2 + "3"; t4 = t3 + "4"
print(t, t1[40:], t2[40:], t3[40:], t4[40:])
u = t3 + "x"
v = t3 + "y"
print(u[40:], v[40:], t3[40:], t4[40:])
`)
}

// TestStrConcatKindsSameAsCPython appends across the kinds of PEP 393:
// widening, ASCII and Latin-1 results, and surrogates.
func TestStrConcatKindsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def info(s):
    return (len(s), sys.getsizeof(s), s.isascii(), max(s), min(s), len(s.encode("utf-8", "surrogatepass")), s.count("a"))

s = "a" * 30
for piece in ["b" * 5, "\xe9", "c", "\xe0\xe1", "d" * 20, "€", "e", "中文", "f" * 33, "\U0001f600", "g", "h" * 70]:
    s += piece
    print(info(s), repr(s[-6:]), hash(s) == hash("".join(list(s))))

# a UCS2 buffer extended with ASCII, Latin-1 and UCS2, then UCS4
s = "€" + "x" * 30
for piece in ["abc", "\xff", "Ā" * 3, "z" * 40, "€" * 2]:
    s += piece
    print(info(s), repr(s[-5:]))
t = s + "\U0010ffff"
print(info(t), info(s))
# a UCS4 buffer
u = "\U0001f600" * 8
for piece in ["a", "\xe9", "€", "\U0001f601", "k" * 50]:
    u += piece
    print(info(u))
# Latin-1 buffer, ASCII result becomes non-ASCII and back is impossible
v = "q" * 30
w = v + "r"
x = w + "\xe9"
y = w + "s"
print(v.isascii(), w.isascii(), x.isascii(), y.isascii(), x == y, x[:31] == y[:31], sys.getsizeof(w), sys.getsizeof(x), sys.getsizeof(y))
# surrogates are not combined
a = "\ud83d" * 30
b = a + "\ude00"
c = b + "\ud83d"
print(len(a), len(b), len(c), repr(b[-2:]), repr(c[-2:]), (a + "\ude00").encode("utf-16", "surrogatepass") == (b.encode("utf-16", "surrogatepass")))
try:
    (a + "\ude00").encode("utf-8")
except UnicodeEncodeError as e:
    print("UnicodeEncodeError", e.start, e.end)
`)
}

// TestStrConcatObservablesSameAsCPython checks hashes and dict keys,
// interning, getsizeof, subclasses and the dunder dispatch of +.
func TestStrConcatObservablesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, operator, functools

s = ""
for i in range(2000):
    s += chr(97 + i % 26)
    if i % 400 == 0:
        _ = hash(s)
    if i == 500:
        h500 = hash(s)
        s500 = s
ref = "".join(chr(97 + i % 26) for i in range(2000))
print(s == ref, hash(s) == hash(ref), hash(s500) == hash(ref[:501]), h500 == hash(ref[:501]))
d = {s: 1, s500: 2}
print(d[ref], d[ref[:501]], ref in d, len(d))
print(sys.intern(s) is sys.intern(ref), sys.intern(s500) is sys.intern(ref[:501]))
print(sys.getsizeof(s), sys.getsizeof(ref), sys.getsizeof(s500), sys.getsizeof(ref[:501]))
print(sorted([s, ref, s500]) == sorted([ref, ref, ref[:501]]), s < s500, s500 < s, s > s500, ref.find("xyz"), s.find("xyz"), s.rfind("abc"), s.split("a")[:3] == ref.split("a")[:3])
print(s[::-1] == ref[::-1], s[100:200] == ref[100:200], s.upper() == ref.upper(), (s * 2) == (ref * 2), s.replace("a", "A") == ref.replace("a", "A"))
import pickle, copy
print(pickle.loads(pickle.dumps(s)) == ref, copy.copy(s) == ref, str(s) == ref, repr(s) == repr(ref), "%s" % s == ref, f"{s}" == ref, "{}".format(s) == ref)
print(len(s.encode()), s.encode() == ref.encode(), bytes(s, "ascii")[:5], s.__sizeof__() == ref.__sizeof__())

# operator.add, str.__add__, reduce, sum of one
parts = [str(i) * 3 for i in range(300)]
print(functools.reduce(operator.add, parts) == "".join(parts), functools.reduce(str.__add__, parts) == "".join(parts))
acc = parts[0]
for p in parts[1:]:
    acc = operator.add(acc, p)
print(acc == "".join(parts), len(acc))
acc = parts[0]
for p in parts[1:]:
    acc = acc.__add__(p)
print(acc == "".join(parts), len(acc))
acc = parts[0]
for p in parts[1:]:
    acc = acc + p + "-"
print(len(acc), acc[:20], acc[-20:])
print(len("".join(["a", "b"]) + "c" * 30 + "d"))

# targets other than a local: global, attribute, item, closure cell
g = ""
def addg(x):
    global g
    g += x
for i in range(300):
    addg(str(i))
print(len(g), g[:10], g[-10:], g == "".join(str(i) for i in range(300)))
class O:
    s = ""
o = O()
for i in range(300):
    o.s += str(i)
    O.s += "-"
print(len(o.s), len(O.s), o.s[-10:])
dd = {"k": ""}
for i in range(300):
    dd["k"] += str(i)
lst = [""]
for i in range(300):
    lst[0] = lst[0] + str(i)
print(dd["k"] == o.s, lst[0] == o.s)
def clos():
    c = ""
    def inner(x):
        nonlocal c
        c += x
        return c
    r = [inner(str(i)) for i in range(200)]
    return r
r = clos()
print(r[0], r[1], r[10], len(r[-1]), r[-1][-5:], all(r[i + 1].startswith(r[i]) for i in range(len(r) - 1)))

# the left operand stays what it was
def tails():
    a = "left" * 10
    xs = [a + "1"]
    for i in range(30):
        xs.append(xs[-1] + chr(65 + i))
    ys = [a + "2" + c for c in "xyz"]
    return a, xs, ys
a, xs, ys = tails()
print(a == "left" * 10, xs[0][-3:], xs[1][-3:], xs[-1][-5:], ys, [len(x) for x in xs[:5]])
`)
}

// TestStrConcatSubclassesSameAsCPython checks that str subclasses and their
// __add__ and __radd__ are still dispatched as CPython does, next to
// strings that have spare capacity.
func TestStrConcatSubclassesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
class S(str):
    pass

class SA(str):
    def __add__(self, o):
        return ("SA.add", str.__add__(self, o)[-4:])

class SR(str):
    def __radd__(self, o):
        return ("SR.radd", len(o), str(self))

class Y:
    def __radd__(self, o):
        return ("Y.radd", len(o))

s = ""
for i in range(100):
    s += "chain%d" % i
print(type(s).__name__, len(s))
x = s + "tail"
print(type(x).__name__, len(x), type(S("abc") + "d").__name__, type("d" + S("abc")).__name__)
big = S(s)
for k in range(5):
    big += "+"
print(type(big).__name__, len(big), big[-8:], big == s + "+++++")
big2 = S(s) + S("tail")
print(type(big2).__name__, big2[-6:])
print(s + SA("zz"), SA("q") + "r", SA(s) + s)
print(s + SR("zz"), SR("q") + "r", ("r" * 30) + SR("tt"))
print(s + Y() if False else (s + Y()), "k" * 30 + Y())
try:
    s + 1
except TypeError as e:
    print(e)
try:
    s += None
except TypeError as e:
    print(e)
try:
    "a" * 40 + b"x"
except TypeError as e:
    print(e)
# in-place on a subclass instance with the same data as a chain result
base = "m" * 50
base2 = base + "n"
sub = S(base2)
r1 = base2 + "o"
r2 = sub + "p"
r3 = base2 + "q"
print(r1[-3:], r2[-3:], r3[-3:], type(sub).__name__, sub[-2:], base2[-2:], len(sub))
`)
}

// TestStrConcatErrorsSameAsCPython checks the exceptions of + on str.
func TestStrConcatErrorsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
s = "a" * 40
for bad in (1, 1.5, None, b"b", ["c"], ("d",), object, bytearray(b"x"), memoryview(b"m")):
    try:
        s + bad
    except TypeError as e:
        print(type(bad).__name__, e)
    try:
        t = s
        t += bad
    except TypeError as e:
        print(type(bad).__name__, e)
for i in range(3):
    s += "b" * 40
try:
    s + 5
except TypeError as e:
    print(e, len(s))
print(len(s + "x"), len(s), s[-1])
e = ""
print(e + s == s, s + e == s, (e + e) == "", len(e + e))
print((s + "") is s, ("" + s) is s)
`)
}

// TestStrConcatMemoryBounded checks that a buffer never holds more than the
// growth policy of Go's append allows, and that results of one-time
// concatenations take no spare room.
func TestStrConcatMemoryBounded(t *testing.T) {
	// A chain's buffer: capacity at most 2x for small, 1.25x+192 for large.
	for _, final := range []int{25, 100, 255, 256, 1000, 100000} {
		s := newStrFromRunes([]rune(strings.Repeat("x", 3)), 'x')
		s.cat = catResult
		pieces := 0
		for PyUnicode_GET_LENGTH(s) < final {
			piece := newStrFromRunes([]rune("y"), 'y')
			s = unicodeConcatStrs(nil, s, piece)
			pieces++
		}
		if s.cat != catShared {
			if final > catInlineBytes+1 {
				t.Errorf("final %d: result is not in a buffer (cat %d)", final, s.cat)
			}
			continue
		}
		h := catBufOf(s)
		n := len(s.data)
		// Go's growth, which the buffer's memory then rounds up to a size
		// class (an eighth) and, past 32 KiB, to a multiple of 8 KiB.
		limit := n + (n+3*256)/4
		if n < 256 {
			limit = 2 * n
		}
		limit += limit/8 + 16
		if limit > 32768 {
			limit += 8192
		}
		if int(h.capBytes) > limit {
			t.Errorf("final %d: buffer holds %d bytes for %d, limit %d", final, h.capBytes, n, limit)
		}
		if int(h.used) != n {
			t.Errorf("final %d: high-water mark %d, want %d", final, h.used, n)
		}
	}
	// A concatenation that is not part of a chain keeps exact data.
	a := newStrFromRunes([]rune(strings.Repeat("a", 100)), 'a')
	b := newStrFromRunes([]rune(strings.Repeat("b", 10)), 'b')
	r := unicodeConcatStrs(nil, a, b)
	if r.cat != catResult {
		t.Errorf("first result has cat %d, want catResult", r.cat)
	}
	// Results of a prefix that several results share are exact except for
	// the first.
	grown := unicodeConcatStrs(nil, r, b) // r is a link: gets a buffer
	if grown.cat != catShared || r.cat != catSpent {
		t.Errorf("cats %d, %d, want catShared, catSpent", grown.cat, r.cat)
	}
	again := unicodeConcatStrs(nil, r, b)
	if again.cat != catResult {
		t.Errorf("second result of a spent prefix has cat %d, want catResult", again.cat)
	}
	// The strings keep their values.
	if r.data != strings.Repeat("a", 100)+strings.Repeat("b", 10) ||
		grown.data != r.data+strings.Repeat("b", 10) || again.data != grown.data {
		t.Errorf("wrong values after forks")
	}
}

// TestStrConcatInPlaceInvariants checks the claim rule on the buffer: a
// result extends the left operand's buffer only when the left operand ends
// at the high-water mark, and no byte a str views changes.
func TestStrConcatInPlaceInvariants(t *testing.T) {
	mk := func(s string) *StrObject { return newStrFromRunes([]rune(s), 'x') }
	s := mk(strings.Repeat("a", 30))
	s.cat = catResult
	s1 := unicodeConcatStrs(nil, s, mk("b")) // buffer
	if s1.cat != catShared {
		t.Fatalf("cat %d", s1.cat)
	}
	base := unsafe.StringData(s1.data)
	s2 := unicodeConcatStrs(nil, s1, mk("c")) // in place
	if unsafe.StringData(s2.data) != base {
		t.Errorf("s1+c did not extend the buffer")
	}
	// s1 no longer ends at the high-water mark: a fork gets its own data.
	f := unicodeConcatStrs(nil, s1, mk("d"))
	if unsafe.StringData(f.data) == base || f.cat != catResult {
		t.Errorf("a fork of s1 shares the buffer or has cat %d", f.cat)
	}
	if s1.data != strings.Repeat("a", 30)+"b" || s2.data != s1.data+"c" || f.data != s1.data+"d" {
		t.Errorf("values changed: %q %q %q", s1.data, s2.data, f.data)
	}
	// The bytes after s2 are still unclaimed: s2 extends on.
	s3 := unicodeConcatStrs(nil, s2, mk("e"))
	if unsafe.StringData(s3.data) != base || s3.data != s2.data+"e" {
		t.Errorf("s2+e did not extend the buffer")
	}
	// A wider right operand makes a result of another kind: a new buffer.
	w := newStrFromRunes([]rune("€"), 0x20ac)
	s4 := unicodeConcatStrs(nil, s3, w)
	if s4.kind != PyUnicode_2BYTE_KIND || unsafe.StringData(s4.data) == base {
		t.Errorf("widening result kind %d shares the buffer", s4.kind)
	}
	if s3.data != s2.data+"e" {
		t.Errorf("s3 changed to %q", s3.data)
	}
	// A narrower right operand is widened into a wider buffer.
	n := unicodeConcatStrs(nil, s4, mk("q"))
	if n.kind != PyUnicode_2BYTE_KIND || n.data[len(n.data)-2:] != "q\x00" {
		t.Errorf("narrow into wide: kind %d, tail %q", n.kind, n.data[len(n.data)-2:])
	}
	// The unclaimed bytes of a full buffer are not written: a string whose
	// length equals the capacity gets a new buffer.
	for PyUnicode_GET_LENGTH(n) < 5000 {
		n = unicodeConcatStrs(nil, n, mk("z"))
	}
	h := catBufOf(n)
	if int(h.used) != len(n.data) || h.capBytes < h.used {
		t.Errorf("header used %d cap %d for %d bytes", h.used, h.capBytes, len(n.data))
	}
}

// TestStrConcatLinear checks that appending to a str one piece at a time does
// work proportional to the length: 10 times the appends allocate far less than
// 100 times as many bytes, which a copy of the whole string at each append
// would.
func TestStrConcatLinear(t *testing.T) {
	// The bytes that a program allocates, unlike its time, do not depend on
	// the load of the machine, and each copy of a str is an allocation.
	allocated := func(n int) float64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		out, errOut, status := runOrochi(fmt.Sprintf(`
def f(n):
    s = ""
    for i in range(n):
        s += "x"
    return len(s)
print(f(%d))
`, n))
		runtime.ReadMemStats(&after)
		if status != 0 || out != fmt.Sprintln(n) {
			t.Fatalf("status %d: %s%s", status, out, errOut)
		}
		return float64(after.TotalAlloc - before.TotalAlloc)
	}
	// The first runs in a process allocate more than the later ones.
	start := allocated(0)
	for range 5 {
		start = min(start, allocated(0))
	}
	small, large := allocated(20000)-start, allocated(200000)-start
	t.Logf("20000 appends: %.0f bytes, 200000 appends: %.0f bytes, an empty program: %.0f bytes", small, large, start)
	// Each append makes a str object. Linear: about 10x; quadratic: about
	// 100x, and 200 MB for the 20000 alone.
	if large > 20*small || small > 20e6 {
		t.Errorf("200000 appends allocate %.0f bytes, 20000 allocate %.0f", large, small)
	}
}

func benchConcat(b *testing.B, l, r string) {
	ts := &ThreadState{}
	left := newStrFromRunes([]rune(l), 'x').value()
	right := newStrFromRunes([]rune(r), 'x').value()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if PyUnicode_Concat(ts, left, right).IsNULL() {
			b.Fatal("concat failed")
		}
	}
}

// BenchmarkStrConcatSmall is the concatenation of two short strs, the result
// of which fits the object (the most common one).
func BenchmarkStrConcatSmall(b *testing.B) { benchConcat(b, "hello world", "hello world") }

// BenchmarkStrConcatMedium makes a result of its own memory (not a chain).
func BenchmarkStrConcatMedium(b *testing.B) {
	benchConcat(b, strings.Repeat("a", 60), strings.Repeat("b", 20))
}
