package vm

// Tests of the database-dependent behavior of Objects/unicodeobject.c
// that the move to CPython 3.15.3 and Unicode 17.0.0 changes: the
// \N{...} escapes that the compiler decodes in string literals, and
// str.isidentifier. orochi's compiler decodes \N escapes with
// internal/pyunicode's name database, where CPython uses the capsule
// of the unicodedata module; both must give what CPython 3.15 gives.
// The programs run with orochi and with CPython 3.15 and their
// standard output, standard error and exit status must be the same.

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// TestUnicodeNameEscapes315 compares the \N{...} escapes of string
// literals: derived names of every prefix of Unicode 17 (CJK unified
// and compatibility ideographs, Tangut ideographs, Egyptian
// hieroglyphs, Khitan small script characters and Nushu characters),
// Hangul syllables, names of the DAWG and aliases, in upper, lower
// and mixed case; and the escapes that are malformed, unknown, out
// of their range or named sequences, whose compile errors must be
// the same, positions included.
func TestUnicodeNameEscapes315(t *testing.T) {
	checkSameAsCPython(t, `
print(ascii("\N{TANGUT IDEOGRAPH-17000}"))
print(ascii("\N{TANGUT IDEOGRAPH-18D08}"))
print(ascii("\N{TANGUT IDEOGRAPH-18D09}"))
print(ascii("\N{TANGUT IDEOGRAPH-18D00}"))
print(ascii("\N{TANGUT IDEOGRAPH-18D1E}"))
print(ascii("\N{tangut ideograph-17000}"))
print(ascii("\N{Tangut Ideograph-18D09}"))
print(ascii("\N{CJK UNIFIED IDEOGRAPH-4E00}"))
print(ascii("\N{cjk unified ideograph-4e00}"))
print(ascii("\N{CJK UNIFIED IDEOGRAPH-323AF}"))
print(ascii("\N{CJK COMPATIBILITY IDEOGRAPH-2F800}"))
print(ascii("\N{CJK COMPATIBILITY IDEOGRAPH-F900}"))
print(ascii("\N{EGYPTIAN HIEROGLYPH-13460}"))
print(ascii("\N{egyptian hieroglyph-143fa}"))
print(ascii("\N{KHITAN SMALL SCRIPT CHARACTER-18B00}"))
print(ascii("\N{khitan small script character-18cd5}"))
print(ascii("\N{NUSHU CHARACTER-1B170}"))
print(ascii("\N{nushu character-1b2fb}"))
print(ascii("\N{HANGUL SYLLABLE GA}"))
print(ascii("\N{hangul syllable gag}"))
print(ascii("\N{Hangul Syllable Hih}"))
print(ascii("\N{LATIN SMALL LETTER A}"))
print(ascii("\N{latin small letter a}"))
print(ascii("\N{LATIN SMALL LETTER E WITH ACUTE}"))
print(ascii("\N{NULL}"))
print(ascii("\N{byte order mark}"))
print(ascii("\N{BEL}"))
print(ascii("\N{LINE FEED}"))
print(ascii("\N{VARIATION SELECTOR-251}"))
print(ascii("\N{variation selector-252}"))
print(ascii("\N{TULU-TIGALARI LETTER A}"))
print(ascii("\N{SIDETIC LETTER N01}"))
print(ascii("\N{GARAY HYPHEN}"))
print(ascii("\N{TODHRI LETTER A}"))
print(ascii("\N{MYANMAR PAO DIGIT ZERO}"))
print(ascii("\N{SUNUWAR DIGIT ZERO}"))
print(ascii("\N{GRINNING FACE}"))
print(ascii("\N{EURO SIGN}"))

for src in (
    '"\\N{NO SUCH NAME}"',
    '"\\N{KEYCAP NUMBER SIGN}"',
    '"\\N{}"',
    '"\\N{TANGUT IDEOGRAPH-18D1F}"',
    '"\\N{TANGUT IDEOGRAPH-18CFF}"',
    '"\\N{CJK UNIFIED IDEOGRAPH-110000}"',
    '"\\N{CJK UNIFIED IDEOGRAPH-}"',
    '"\\N{CJK UNIFIED IDEOGRAPH-4E0}"',
    '"\\N{CJK UNIFIED IDEOGRAPH-4E0000}"',
    '"\\N{HANGUL SYLLABLE GAX}"',
    '"\\N{HANGUL SYLLABLE }"',
    '"\\N{HANGUL SYLLABLE}"',
    '"\\N{EGYPTIAN HIEROGLYPH-13000}"',
    '"\\N{nushu character-1b16f}"',
    '"\\N"',
    '"\\N{"',
    '"\\N{SPACE"',
    '"\\N{VARIATION SELECTOR-247}"',
):
    try:
        print(ascii(src), ascii(eval(compile(src, '<s>', 'eval'))))
    except SyntaxError as e:
        print(ascii(src), type(e).__name__, ascii(str(e)))
`)
}

// TestUnicodeIsidentifier315 compares str.isidentifier on strings of
// the code points that Unicode 17 adds to or keeps out of XID_Start
// and XID_Continue, alone and in combinations that exercise the
// first-character and continue rules.
func TestUnicodeIsidentifier315(t *testing.T) {
	checkSameAsCPython(t, `
chars = [chr(c) for c in (
    0x61, 0x5f, 0x31, 0x300, 0x200d, 0x200c,
    0x11380, 0x11bf0, 0x105c0, 0x10940, 0x116d0, 0x18b00, 0x1b170,
    0x2f800, 0x4e00, 0xac00, 0x17000, 0x10d6e, 0xd800, 0x10ffff,
)]
for c in chars:
    print(ascii(c), c.isidentifier())
print(ascii(''), ''.isidentifier())
for c in chars:
    for d in (chars[0], chars[1], chars[2], chars[3], chars[6], chars[8], chars[9]):
        s = c + d
        print(ascii(s), s.isidentifier())
print(ascii('_a1'), '_a1'.isidentifier(), ascii('1a'), '1a'.isidentifier())
`)
}

// TestUnicodeFromFormatInvalidUTF8 compares what %s of PyUnicode_FromFormat
// makes of bytes that are not UTF-8 and of UTF-8 that the precision cuts in
// the middle of a character. The CPython side calls it through ctypes.
func TestUnicodeFromFormatInvalidUTF8(t *testing.T) {
	want := runCPython(t, `
import ctypes
f = ctypes.pythonapi.PyUnicode_FromFormat
f.argtypes = [ctypes.c_char_p]
f.restype = ctypes.py_object
for s in ['e38182e38184', '61ff62e282', 'eda08078', 'f09f9880f09f98', 'f4908080', 'c080e080']:
    for format in '%s', '%.0s', '%.1s', '%.2s', '%.3s', '%.4s', '%.5s', '%.6s', '%.7s', '%.8s', '%9s', '%-9.4s|':
        print(s, format, ascii(f(format.encode(), ctypes.c_char_p(bytes.fromhex(s)))))
`)
	ts := newInitializedThreadState(t)
	var out strings.Builder
	for _, s := range []string{"\u3042\u3044", "a\xffb\xe2\x82", "\xed\xa0\x80x", "\U0001f600\xf0\x9f\x98", "\xf4\x90\x80\x80", "\xc0\x80\xe0\x80"} {
		for _, format := range []string{"%s", "%.0s", "%.1s", "%.2s", "%.3s", "%.4s", "%.5s", "%.6s", "%.7s", "%.8s", "%9s", "%-9.4s|"} {
			fmt.Fprintf(&out, "%x %s %s\n", s, format, asStr(PyObject_ASCII(ts, PyUnicode_FromFormat(ts, format, s))).goString())
		}
	}
	if got := out.String(); got != want {
		t.Errorf("PyUnicode_FromFormat:\n%s", lineDiff(got, want))
	}
}

// TestUnicodeFromFormatRandom compares the results of
// PyUnicode_FromFormat, their size in memory included, for formats of
// random pieces: %s, %U, %T and %zd with small widths and precisions, over
// strings of every kind, with a NUL and with bytes that are not UTF-8. The
// CPython side calls it through ctypes.
func TestUnicodeFromFormatRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 15))
	strs := []string{"", "a", "name", "attribute", strings.Repeat("long ", 40), "caf\u00e9", "\u65e5\u672c", "x\U0001f600", "a\x00b", "a\xffb", "\u00e9\u00e9\u00e9\u00e9", "\xe3\x81"}
	texts := []string{"", "'", "' object has no attribute '", " ", strings.Repeat("text ", 30), "%%"}
	ts := newInitializedThreadState(t)
	var src, out strings.Builder
	src.WriteString(`
import ctypes, sys
f = ctypes.pythonapi.PyUnicode_FromFormat
f.argtypes = [ctypes.c_char_p]
f.restype = ctypes.py_object
s, U, z = lambda h: ctypes.c_char_p(bytes.fromhex(h)), lambda h: ctypes.py_object(bytes.fromhex(h).decode()), ctypes.c_ssize_t
for format, *args in [
`)
	for range 1500 {
		var format strings.Builder
		var args []any
		var pyArgs strings.Builder
		for range 1 + r.IntN(4) {
			format.WriteString(texts[r.IntN(len(texts))])
			format.WriteByte('%')
			if r.IntN(4) == 0 {
				format.WriteByte('-')
			}
			if r.IntN(3) == 0 {
				fmt.Fprintf(&format, "%d", 1+r.IntN(30))
			}
			if r.IntN(3) == 0 {
				fmt.Fprintf(&format, ".%d", r.IntN(12))
			}
			s := strs[r.IntN(len(strs))]
			switch r.IntN(4) {
			case 0:
				format.WriteByte('s')
				args = append(args, s)
				fmt.Fprintf(&pyArgs, ", s('%x')", s)
			case 1:
				s = strings.ToValidUTF8(s, "?")
				format.WriteByte('U')
				args = append(args, PyUnicode_FromString(s))
				fmt.Fprintf(&pyArgs, ", U('%x')", s)
			case 2:
				format.WriteByte('T')
				args = append(args, PyUnicode_FromString(s))
				pyArgs.WriteString(", ctypes.py_object('')")
			default:
				n := r.IntN(1<<40) >> r.IntN(40) * (1 - 2*r.IntN(2))
				format.WriteString("zd")
				args = append(args, n)
				fmt.Fprintf(&pyArgs, ", z(%d)", n)
			}
		}
		if r.IntN(3) == 0 {
			c := []int{0, 'x', 127, 128, 0xe9, 0x65e5, 0x1f600}[r.IntN(7)]
			format.WriteString("%c")
			args = append(args, c)
			fmt.Fprintf(&pyArgs, ", %d", c)
		}
		format.WriteString(texts[r.IntN(len(texts))])
		fmt.Fprintf(&src, "    (b%q%s),\n", format.String(), pyArgs.String())
		v := mustOK(t, ts, PyUnicode_FromFormat(ts, format.String(), args...))
		size := mustOK(t, ts, unicode_sizeof_impl(ts, v))
		fmt.Fprintf(&out, "%s %s %s\n", format.String(), asStr(mustOK(t, ts, PyObject_ASCII(ts, v))).goString(), asStr(mustOK(t, ts, PyObject_Repr(ts, size))).goString())
	}
	src.WriteString("]:\n    v = f(format, *args)\n    print(format.decode(), ascii(v), v.__sizeof__())\n")
	if want := runCPython(t, src.String()); out.String() != want {
		t.Errorf("PyUnicode_FromFormat:\n%s", lineDiff(out.String(), want))
	}
}
