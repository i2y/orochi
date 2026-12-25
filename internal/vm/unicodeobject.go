// Translates the core of Objects/unicodeobject.c of CPython 3.15.3: the
// PEP 393 representation of str, creation, access, hashing, comparison,
// concatenation and interning.

// The notice of Objects/unicodeobject.c:
/*

Unicode implementation based on original code by Fredrik Lundh,
modified by Marc-Andre Lemburg <mal@lemburg.com>.

Major speed upgrades to the method implementations at the Reykjavik
NeedForSpeed sprint, by Fredrik Lundh and Andrew Dalke.

Copyright (c) Corporation for National Research Initiatives.

--------------------------------------------------------------------
The original string type implementation is:

  Copyright (c) 1999 by Secret Labs AB
  Copyright (c) 1999 by Fredrik Lundh

By obtaining, using, and/or copying this software and/or its
associated documentation, you agree that you have read, understood,
and will comply with the following terms and conditions:

Permission to use, copy, modify, and distribute this software and its
associated documentation for any purpose and without fee is hereby
granted, provided that the above copyright notice appears in all
copies, and that both that copyright notice and this permission notice
appear in supporting documentation, and that the name of Secret Labs
AB or the author not be used in advertising or publicity pertaining to
distribution of the software without specific, written prior
permission.

SECRET LABS AB AND THE AUTHOR DISCLAIMS ALL WARRANTIES WITH REGARD TO
THIS SOFTWARE, INCLUDING ALL IMPLIED WARRANTIES OF MERCHANTABILITY AND
FITNESS.  IN NO EVENT SHALL SECRET LABS AB OR THE AUTHOR BE LIABLE FOR
ANY SPECIAL, INDIRECT OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN
ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT
OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
--------------------------------------------------------------------

*/

package vm

import (
	"strings"
	"unicode/utf8"
	"unsafe"
	"weak"

	"github.com/i2y/orochi/internal/gutf8"
	"github.com/i2y/orochi/internal/pyunicode"
)

// StrObject is a str (CPython's PyUnicodeObject, PEP 393): its code points
// in one, two or four bytes each, the smallest width that holds the largest
// (so equal strings have equal representations).
type StrObject struct {
	Object

	// data holds the code units, kind bytes each, in native (little-endian)
	// order. An ASCII string's data is its UTF-8, shared with Go code.
	data string

	// hash is the hash of the string, or -1 until it is computed.
	hash Py_hash_t

	// kind is PyUnicode_1BYTE_KIND, PyUnicode_2BYTE_KIND or
	// PyUnicode_4BYTE_KIND.
	kind uint8

	ascii bool

	// interned is one of the SSTATE_ states.
	interned uint8

	// cat is catNone, catResult, catSpent or catShared (unicode_concat.go):
	// what the code units are, for the in-place concatenation. It is a hint
	// that only concatenation reads and writes; it never changes a byte
	// that the str views.
	cat uint8

	// inlineData backs short strings. One allocation then makes both the
	// object and its code units; Go's allocator otherwise makes every small
	// str as two allocations. uint64 keeps the data aligned for all kinds.
	// Objects with more room (newStrShort, newStrRoom) go on after it. In a str
	// whose data is elsewhere it holds no characters: it is then the size of the
	// memory that a part of another str keeps (strMemory), or 0.
	inlineData [1]uint64
}

// strWordSize is the size in bytes of the data that inlineData can hold.
const strWordSize = int(unsafe.Sizeof(StrObject{}.inlineData))

// strInlineSize is the most bytes of data that an object of newStrShort holds.
const strInlineSize = 24

// String kinds.
const (
	PyUnicode_1BYTE_KIND = 1
	PyUnicode_2BYTE_KIND = 2
	PyUnicode_4BYTE_KIND = 4
)

// Interning states. orochi: the strings interned at start-up, which all
// interpreters share, are SSTATE_INTERNED_IMMORTAL_STATIC; no string is
// SSTATE_INTERNED_IMMORTAL.
const (
	SSTATE_NOT_INTERNED             = 0
	SSTATE_INTERNED_MORTAL          = 1
	SSTATE_INTERNED_IMMORTAL        = 2
	SSTATE_INTERNED_IMMORTAL_STATIC = 3
)

// PyUnicode_Check reports whether v is a str.
func PyUnicode_Check(v Value) bool {
	return PyType_FastSubclass(Py_TYPE(v), Py_TPFLAGS_UNICODE_SUBCLASS)
}

// PyUnicode_CheckExact reports whether v is an exact str.
func PyUnicode_CheckExact(v Value) bool { return Py_IS_TYPE(v, &PyUnicode_Type) }

// asStr returns the str v refers to, which must be a str.
func asStr(v Value) *StrObject { return cast[StrObject](v.O) }

// value returns the Value that refers to s.
func (s *StrObject) value() Value { return Value{O: &s.Object} }

// PyUnicode_GET_LENGTH returns the number of code points of s.
func PyUnicode_GET_LENGTH(s *StrObject) int {
	return len(s.data) >> (s.kind >> 1)
}

// PyUnicode_KIND returns the kind of s.
func PyUnicode_KIND(s *StrObject) int { return int(s.kind) }

// PyUnicode_IS_ASCII reports whether every code point of s is ASCII.
func PyUnicode_IS_ASCII(s *StrObject) bool { return s.ascii }

// PyUnicode_READ_CHAR returns the code point at index i of s.
func PyUnicode_READ_CHAR(s *StrObject, i int) rune {
	return PyUnicode_READ(int(s.kind), s.data, i)
}

// PyUnicode_READ returns the code point at index i of data of kind kind.
func PyUnicode_READ(kind int, data string, i int) rune {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		return rune(data[i])
	case PyUnicode_2BYTE_KIND:
		return rune(*(*uint16)(unsafe.Add(unsafe.Pointer(unsafe.StringData(data)), 2*i)))
	}
	return rune(*(*uint32)(unsafe.Add(unsafe.Pointer(unsafe.StringData(data)), 4*i)))
}

// PyUnicode_MAX_CHAR_VALUE returns the largest code point s's kind holds.
func PyUnicode_MAX_CHAR_VALUE(s *StrObject) rune {
	if s.ascii {
		return 0x7f
	}
	switch s.kind {
	case PyUnicode_1BYTE_KIND:
		return 0xff
	case PyUnicode_2BYTE_KIND:
		return 0xffff
	}
	return 0x10ffff
}

// kindOf returns the kind and ASCII flag of a string whose largest code
// point is maxchar.
func kindOf(maxchar rune) (kind uint8, ascii bool) {
	switch {
	case maxchar < 128:
		return PyUnicode_1BYTE_KIND, true
	case maxchar < 256:
		return PyUnicode_1BYTE_KIND, false
	case maxchar < 0x10000:
		return PyUnicode_2BYTE_KIND, false
	}
	return PyUnicode_4BYTE_KIND, false
}

// newStrFromRunes returns a str of the code points cps, which are
// canonical: the caller gives the largest of them.
func newStrFromRunes(cps []rune, maxchar rune) *StrObject {
	kind, ascii := kindOf(maxchar)
	s := &StrObject{Object: Object{ObType: &PyUnicode_Type}, hash: -1, kind: kind, ascii: ascii}
	n := len(cps)
	switch kind {
	case PyUnicode_1BYTE_KIND:
		b := make([]byte, n)
		for i, c := range cps {
			b[i] = byte(c)
		}
		s.data = unsafe.String(unsafe.SliceData(b), n)
	case PyUnicode_2BYTE_KIND:
		b := make([]uint16, n)
		for i, c := range cps {
			b[i] = uint16(c)
		}
		s.data = unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(b))), 2*n)
	default:
		b := make([]uint32, n)
		for i, c := range cps {
			b[i] = uint32(c)
		}
		s.data = unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(b))), 4*n)
	}
	return s
}

// newStrData returns a str of kind kind over data, which the caller does
// not change afterwards.
func newStrData(data string, kind uint8, ascii bool) *StrObject {
	return &StrObject{Object: Object{ObType: &PyUnicode_Type}, data: data, hash: -1, kind: kind, ascii: ascii}
}

// MAX_UNICODE is the largest code point.
const MAX_UNICODE = 0x10ffff

// ucs is the type of the code units of a kind: Py_UCS1, Py_UCS2 or
// Py_UCS4. The stringlib functions are generic over it (orochi: C
// instantiates them once per kind, as asciilib_, ucs1lib_, ucs2lib_ and
// ucs4lib_ functions).
type ucs interface{ ~uint8 | ~uint16 | ~uint32 }

// ucsSlice returns the code units in data as a []T sharing its memory (C's
// typed pointers to the data of a str).
func ucsSlice[T ucs](data string) []T {
	if len(data) == 0 {
		return nil
	}
	var t T
	return unsafe.Slice((*T)(unsafe.Pointer(unsafe.StringData(data))), len(data)/int(unsafe.Sizeof(t)))
}

// ucsString returns the memory of the code units s as a string that shares it.
func ucsString[T ucs](s []T) string {
	var t T
	return unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(s))), len(s)*int(unsafe.Sizeof(t)))
}

// PyUnicode_1BYTE_DATA, PyUnicode_2BYTE_DATA and PyUnicode_4BYTE_DATA return
// the code units of s, which must be of that kind.
func PyUnicode_1BYTE_DATA(s *StrObject) []uint8  { return ucsSlice[uint8](s.data) }
func PyUnicode_2BYTE_DATA(s *StrObject) []uint16 { return ucsSlice[uint16](s.data) }
func PyUnicode_4BYTE_DATA(s *StrObject) []uint32 { return ucsSlice[uint32](s.data) }

// PyUnicode_DATA returns the bytes of the code units of s. orochi: only
// code that fills in a str it has just made with PyUnicode_New writes
// through it (C's "modifiable" strings, which nothing else refers to yet).
func PyUnicode_DATA(s *StrObject) []byte {
	if len(s.data) == 0 {
		return nil
	}
	return unsafe.Slice(unsafe.StringData(s.data), len(s.data))
}

// PyUnicode_WRITE stores the code point value at index of the code units
// data of kind kind.
func PyUnicode_WRITE(kind int, data []byte, index int, value rune) {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		data[index] = byte(value)
	case PyUnicode_2BYTE_KIND:
		*(*uint16)(unsafe.Pointer(&data[2*index])) = uint16(value)
	default:
		*(*uint32)(unsafe.Pointer(&data[4*index])) = uint32(value)
	}
}

// Fast detection of the most frequent whitespace characters
var _Py_ascii_whitespace = [128]uint8{
	0, 0, 0, 0, 0, 0, 0, 0,
	//     case 0x0009: * CHARACTER TABULATION
	//     case 0x000A: * LINE FEED
	//     case 0x000B: * LINE TABULATION
	//     case 0x000C: * FORM FEED
	//     case 0x000D: * CARRIAGE RETURN
	0, 1, 1, 1, 1, 1, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	//     case 0x001C: * FILE SEPARATOR
	//     case 0x001D: * GROUP SEPARATOR
	//     case 0x001E: * RECORD SEPARATOR
	//     case 0x001F: * UNIT SEPARATOR
	0, 0, 0, 0, 1, 1, 1, 1,
	//     case 0x0020: * SPACE
	1, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,

	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
}

// Same for linebreaks
var ascii_linebreak = [128]uint8{
	0, 0, 0, 0, 0, 0, 0, 0,
	//         0x000A, * LINE FEED
	//         0x000B, * LINE TABULATION
	//         0x000C, * FORM FEED
	//         0x000D, * CARRIAGE RETURN
	0, 0, 1, 1, 1, 1, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	//         0x001C, * FILE SEPARATOR
	//         0x001D, * GROUP SEPARATOR
	//         0x001E, * RECORD SEPARATOR
	0, 0, 0, 0, 1, 1, 1, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,

	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
}

// The character predicates and mappings of Include/cpython/unicodeobject.h
// over the database of Objects/unicodectype.c (internal/pyunicode).

// Py_UNICODE_ISSPACE reports whether ch is whitespace. Since splitting on
// whitespace is an important use case, and whitespace in most situations
// is solely ASCII whitespace, we optimize for the common case by using a
// quick look-up table _Py_ascii_whitespace with an inlined check.
func Py_UNICODE_ISSPACE(ch rune) bool {
	if uint32(ch) < 128 {
		return _Py_ascii_whitespace[ch] != 0
	}
	return pyunicode.IsWhitespace(ch) // _PyUnicode_IsWhitespace
}

// Py_UNICODE_IS_SURROGATE reports whether ch is a surrogate code point
// (Include/cpython/unicodeobject.h).
func Py_UNICODE_IS_SURROGATE(ch rune) bool { return 0xD800 <= ch && ch <= 0xDFFF }

func Py_UNICODE_ISLOWER(ch rune) bool     { return pyunicode.IsLowercase(ch) }
func Py_UNICODE_ISUPPER(ch rune) bool     { return pyunicode.IsUppercase(ch) }
func Py_UNICODE_ISTITLE(ch rune) bool     { return pyunicode.IsTitlecase(ch) }
func Py_UNICODE_ISLINEBREAK(ch rune) bool { return pyunicode.IsLinebreak(ch) }

func Py_UNICODE_TOLOWER(ch rune) rune { return pyunicode.ToLowercase(ch) }
func Py_UNICODE_TOUPPER(ch rune) rune { return pyunicode.ToUppercase(ch) }
func Py_UNICODE_TOTITLE(ch rune) rune { return pyunicode.ToTitlecase(ch) }

func Py_UNICODE_ISDECIMAL(ch rune) bool   { return pyunicode.IsDecimalDigit(ch) }
func Py_UNICODE_ISDIGIT(ch rune) bool     { return pyunicode.IsDigit(ch) }
func Py_UNICODE_ISNUMERIC(ch rune) bool   { return pyunicode.IsNumeric(ch) }
func Py_UNICODE_ISPRINTABLE(ch rune) bool { return pyunicode.IsPrintable(ch) }

func Py_UNICODE_TODECIMAL(ch rune) int     { return pyunicode.ToDecimalDigit(ch) }
func Py_UNICODE_TODIGIT(ch rune) int       { return pyunicode.ToDigit(ch) }
func Py_UNICODE_TONUMERIC(ch rune) float64 { return pyunicode.ToNumeric(ch) }

func Py_UNICODE_ISALPHA(ch rune) bool { return pyunicode.IsAlpha(ch) }

func Py_UNICODE_ISALNUM(ch rune) bool {
	return Py_UNICODE_ISALPHA(ch) ||
		Py_UNICODE_ISDECIMAL(ch) ||
		Py_UNICODE_ISDIGIT(ch) ||
		Py_UNICODE_ISNUMERIC(ch)
}

// The functions of Objects/unicodectype.c that unicodeobject.c calls by
// name.

func _PyUnicode_IsCased(ch rune) bool         { return pyunicode.IsCased(ch) }
func _PyUnicode_IsCaseIgnorable(ch rune) bool { return pyunicode.IsCaseIgnorable(ch) }
func _PyUnicode_IsXidStart(ch rune) bool      { return pyunicode.IsXIDStart(ch) }
func _PyUnicode_IsXidContinue(ch rune) bool   { return pyunicode.IsXIDContinue(ch) }

func _PyUnicode_ToLowerFull(ch rune, res []rune) int  { return pyunicode.ToLowerFull(ch, res) }
func _PyUnicode_ToTitleFull(ch rune, res []rune) int  { return pyunicode.ToTitleFull(ch, res) }
func _PyUnicode_ToUpperFull(ch rune, res []rune) int  { return pyunicode.ToUpperFull(ch, res) }
func _PyUnicode_ToFoldedFull(ch rune, res []rune) int { return pyunicode.ToFoldedFull(ch, res) }

// --- Bloom Filters -----------------------------------------------------

// stuff to implement simple "bloom filters" for Unicode characters.
// to keep things simple, we use a single bitmask, using the least 5
// bits from each unicode characters as the bit index.

// the linebreak mask is set up by _PyUnicode_Init() below

// BLOOM_WIDTH is LONG_BIT of 64-bit builds.
const BLOOM_WIDTH = 64

// BLOOM_MASK is C's unsigned long.
type BLOOM_MASK = uint64

var bloom_linebreak = ^BLOOM_MASK(0)

// BLOOM reports whether ch may be in mask.
func BLOOM(mask BLOOM_MASK, ch rune) bool {
	return mask&(1<<(uint32(ch)&(BLOOM_WIDTH-1))) != 0
}

// BLOOM_LINEBREAK reports whether ch is a line break.
func BLOOM_LINEBREAK(ch rune) bool {
	if uint32(ch) < 128 {
		return ascii_linebreak[ch] != 0
	}
	return BLOOM(bloom_linebreak, ch) && Py_UNICODE_ISLINEBREAK(ch)
}

// make_bloom_mask returns the bloom mask of the len code units of kind
// kind at ptr.
func make_bloom_mask(kind int, ptr string, len int) BLOOM_MASK {
	// calculate simple bloom-style bitmask for a given unicode string

	var mask BLOOM_MASK

	mask = 0
	switch kind {
	case PyUnicode_1BYTE_KIND:
		// BLOOM_UPDATE(Py_UCS1, mask, ptr, len)
		for _, ch := range ucsSlice[uint8](ptr)[:len] {
			mask |= 1 << (uint32(ch) & (BLOOM_WIDTH - 1))
		}
	case PyUnicode_2BYTE_KIND:
		for _, ch := range ucsSlice[uint16](ptr)[:len] {
			mask |= 1 << (uint32(ch) & (BLOOM_WIDTH - 1))
		}
	case PyUnicode_4BYTE_KIND:
		for _, ch := range ucsSlice[uint32](ptr)[:len] {
			mask |= 1 << (ch & (BLOOM_WIDTH - 1))
		}
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
	return mask
}

func init() {
	// _init_global_state: initialize the linebreak bloom filter
	linebreak := [...]uint16{
		0x000A, // LINE FEED
		0x000D, // CARRIAGE RETURN
		0x001C, // FILE SEPARATOR
		0x001D, // GROUP SEPARATOR
		0x001E, // RECORD SEPARATOR
		0x0085, // NEXT LINE
		0x2028, // LINE SEPARATOR
		0x2029, // PARAGRAPH SEPARATOR
	}
	bloom_linebreak = make_bloom_mask(
		PyUnicode_2BYTE_KIND, unsafe.String((*byte)(unsafe.Pointer(&linebreak[0])), 2*len(linebreak)),
		len(linebreak))
}

// ensure_unicode returns 0 when obj is a str, else -1 with TypeError.
func ensure_unicode(ts *ThreadState, obj Value) int {
	if !PyUnicode_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError,
			"must be str, not %T", obj)
		return -1
	}
	return 0
}

// --- Unicode Object ----------------------------------------------------

// findchar returns the index of the first (direction > 0) or last ch in
// the size code units of kind kind at s, or -1.
func findchar(s string, kind int, size int, ch rune, direction int) int {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		if rune(uint8(ch)) != ch {
			return -1
		}
		if direction > 0 {
			return ucslib_find_char(ucsSlice[uint8](s)[:size], uint8(ch))
		} else {
			return ucslib_rfind_char(ucsSlice[uint8](s)[:size], uint8(ch))
		}
	case PyUnicode_2BYTE_KIND:
		if rune(uint16(ch)) != ch {
			return -1
		}
		if direction > 0 {
			return ucslib_find_char(ucsSlice[uint16](s)[:size], uint16(ch))
		} else {
			return ucslib_rfind_char(ucsSlice[uint16](s)[:size], uint16(ch))
		}
	case PyUnicode_4BYTE_KIND:
		if direction > 0 {
			return ucslib_find_char(ucsSlice[uint32](s)[:size], uint32(ch))
		} else {
			return ucslib_rfind_char(ucsSlice[uint32](s)[:size], uint32(ch))
		}
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
}

// The sizes of CPython's str structures, for PyUnicode_New's overflow
// check and str.__sizeof__ (64-bit builds).
const (
	sizeofPyASCIIObject          = 40
	sizeofPyCompactUnicodeObject = 56
	sizeofPyUnicodeObject        = 64
)

// unicodeAlloc returns zeroed memory for size code units of kind kind,
// aligned for the kind, as a string (orochi: the data part of C's
// compact str allocation).
func unicodeAlloc(size int, kind int) string {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		b := make([]byte, size)
		return unsafe.String(unsafe.SliceData(b), size)
	case PyUnicode_2BYTE_KIND:
		b := make([]uint16, size)
		return unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(b))), 2*size)
	}
	b := make([]uint32, size)
	return unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(b))), 4*size)
}

// newStrAlloc returns a new str object with uninitialized zeroed data of
// size code units, in the object's own memory when they fit there.
func newStrAlloc(size int, kind int, ascii bool) *StrObject {
	n := size * kind
	if n > strInlineSize {
		return newStrAllocLong(size, kind, ascii)
	}
	s := newStrShort(n)
	s.ObType = &PyUnicode_Type
	s.hash = -1
	s.kind = uint8(kind)
	s.ascii = ascii
	s.data = unsafe.String((*byte)(unsafe.Pointer(&s.inlineData[0])), n)
	return s
}

// newStrShort returns a zeroed object with room for n bytes of data after its
// header, at most strInlineSize: for one word of them, or for three.
func newStrShort(n int) *StrObject {
	if n <= strWordSize {
		return new(StrObject)
	}
	return &new(strWith[[2]uint64]).StrObject
}

// A strWith is a str object with more room after inlineData, so that strings of
// medium length are one allocation too: of the size classes of Go's allocator
// from 64 to 256 bytes. The array has no other use than its size.
type strWith[T any] struct {
	StrObject
	_ T
}

// strInlineMost is the most bytes of data that a str object has room for.
const strInlineMost = 256 - strHeader

// strHeader is the size of a str object without inlineData.
const strHeader = int(unsafe.Offsetof(StrObject{}.inlineData))

// strRoom returns how many bytes of data the object that newStrRoom(n) makes
// has room for: up to the next size class.
func strRoom(n int) int {
	if n += strHeader; n <= 128 {
		return (n+15)&^15 - strHeader
	}
	return (n+31)&^31 - strHeader
}

// newStrRoom returns a zeroed object with room for n bytes of data after its
// header, more than strInlineSize and at most strInlineMost.
func newStrRoom(n int) *StrObject {
	switch strRoom(n) + strHeader {
	case 80:
		return &new(strWith[[4]uint64]).StrObject
	case 96:
		return &new(strWith[[6]uint64]).StrObject
	case 112:
		return &new(strWith[[8]uint64]).StrObject
	case 128:
		return &new(strWith[[10]uint64]).StrObject
	case 160:
		return &new(strWith[[14]uint64]).StrObject
	case 192:
		return &new(strWith[[18]uint64]).StrObject
	case 224:
		return &new(strWith[[22]uint64]).StrObject
	}
	return &new(strWith[[26]uint64]).StrObject
}

// newStrAllocLong is newStrAlloc of more than strInlineSize bytes.
func newStrAllocLong(size int, kind int, ascii bool) *StrObject {
	var s *StrObject
	if n := size * kind; n <= strInlineMost {
		s = newStrRoom(n)
		s.data = unsafe.String((*byte)(unsafe.Pointer(&s.inlineData[0])), n)
	} else {
		s = &StrObject{data: unicodeAlloc(size, kind)}
	}
	s.ObType = &PyUnicode_Type
	s.hash = -1
	s.kind = uint8(kind)
	s.ascii = ascii
	return s
}

// PyUnicode_New returns a new str of size code points, all 0, of the kind
// that holds maxchar, which the caller fills in through PyUnicode_DATA
// before anything else sees it. It returns nil with an exception set on
// error.
func PyUnicode_New(ts *ThreadState, size int, maxchar rune) *StrObject {
	// Optimization for empty strings
	if size == 0 {
		return unicode_empty
	}

	var kind int
	isASCII := false
	charSize := 0
	structSize := sizeofPyCompactUnicodeObject
	if maxchar < 128 {
		kind = PyUnicode_1BYTE_KIND
		charSize = 1
		isASCII = true
		structSize = sizeofPyASCIIObject
	} else if maxchar < 256 {
		kind = PyUnicode_1BYTE_KIND
		charSize = 1
	} else if maxchar < 65536 {
		kind = PyUnicode_2BYTE_KIND
		charSize = 2
	} else {
		if maxchar > MAX_UNICODE {
			PyErr_SetString(ts, PyExc_SystemError, "invalid maximum character passed to PyUnicode_New")
			return nil
		}
		kind = PyUnicode_4BYTE_KIND
		charSize = 4
	}

	// Ensure we won't overflow the size.
	if size < 0 {
		PyErr_SetString(ts, PyExc_SystemError, "Negative size passed to PyUnicode_New")
		return nil
	}
	if size > ((maxSsize-structSize)/charSize - 1) {
		PyErr_NoMemory(ts)
		return nil
	}
	// orochi: the failure of PyObject_Malloc (see allocTooLarge).
	if allocTooLarge(structSize + (size+1)*charSize) {
		PyErr_NoMemory(ts)
		return nil
	}

	return newStrAlloc(size, kind, isASCII)
}

// unicode_fill stores value at length code units from start of data.
func unicode_fill(kind int, data []byte, value rune, start, length int) {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		ch := byte(value)
		to := data[start : start+length]
		for i := range to {
			to[i] = ch
		}
	case PyUnicode_2BYTE_KIND:
		ch := uint16(value)
		to := unsafe.Slice((*uint16)(unsafe.Pointer(unsafe.SliceData(data))), len(data)/2)[start : start+length]
		for i := range to {
			to[i] = ch
		}
	default:
		ch := uint32(value)
		to := unsafe.Slice((*uint32)(unsafe.Pointer(unsafe.SliceData(data))), len(data)/4)[start : start+length]
		for i := range to {
			to[i] = ch
		}
	}
}

// _PyUnicode_FastFill fills length code points of unicode from start with
// fill_char, which unicode's kind holds.
func _PyUnicode_FastFill(unicode *StrObject, start, length int, fill_char rune) {
	if length <= 0 {
		return
	}
	unicode_fill(int(unicode.kind), PyUnicode_DATA(unicode), fill_char, start, length)
}

// _copy_characters copies how_many code points of from from from_start to
// to at to_start. With check_maxchar, it returns -1 when a code point does
// not fit to's kind.
func _copy_characters(to *StrObject, to_start int, from *StrObject, from_start, how_many int, check_maxchar bool) int {
	if how_many == 0 {
		return 0
	}
	from_kind := int(from.kind)
	from_data := from.data
	to_kind := int(to.kind)
	to_data := PyUnicode_DATA(to)

	if from_kind == to_kind {
		if check_maxchar && !PyUnicode_IS_ASCII(from) && PyUnicode_IS_ASCII(to) {
			// Writing Latin-1 characters into an ASCII string requires to
			// check that all written characters are pure ASCII
			max_char := ucs1lib_find_max_char(ucsSlice[uint8](from_data)[from_start : from_start+how_many])
			if max_char >= 128 {
				return -1
			}
		}
		copy(to_data[to_kind*to_start:], from_data[from_kind*from_start:from_kind*(from_start+how_many)])
		return 0
	}
	if !check_maxchar || from_kind < to_kind {
		// _PyUnicode_CONVERT_BYTES for each pair of kinds
		switch {
		case from_kind == PyUnicode_1BYTE_KIND && to_kind == PyUnicode_2BYTE_KIND:
			widenUnits(ucsSlice[uint16](to.data)[to_start:], ucsSlice[uint8](from_data)[from_start:from_start+how_many])
			return 0
		case from_kind == PyUnicode_1BYTE_KIND && to_kind == PyUnicode_4BYTE_KIND:
			widenUnits(ucsSlice[uint32](to.data)[to_start:], ucsSlice[uint8](from_data)[from_start:from_start+how_many])
			return 0
		case from_kind == PyUnicode_2BYTE_KIND && to_kind == PyUnicode_4BYTE_KIND:
			widenUnits(ucsSlice[uint32](to.data)[to_start:], ucsSlice[uint16](from_data)[from_start:from_start+how_many])
			return 0
		}
		// orochi: a narrower kind that holds the characters, as when a
		// str is made smaller.
		for i := 0; i < how_many; i++ {
			PyUnicode_WRITE(to_kind, to_data, to_start+i, PyUnicode_READ(from_kind, from_data, from_start+i))
		}
		return 0
	}
	to_maxchar := PyUnicode_MAX_CHAR_VALUE(to)
	for i := 0; i < how_many; i++ {
		ch := PyUnicode_READ(from_kind, from_data, from_start+i)
		if ch > to_maxchar {
			return -1
		}
		PyUnicode_WRITE(to_kind, to_data, to_start+i, ch)
	}
	return 0
}

// _PyUnicode_FastCopyCharacters copies how_many code points of from from
// from_start to to at to_start, which the caller made able to hold them.
func _PyUnicode_FastCopyCharacters(to *StrObject, to_start int, from *StrObject, from_start, how_many int) {
	_copy_characters(to, to_start, from, from_start, how_many, false)
}

// unicode_adjust_maxchar replaces *p_unicode, a str being made, with a str
// of the smallest kind that holds its code points, when that is smaller.
func unicode_adjust_maxchar(ts *ThreadState, p_unicode **StrObject) {
	var unicode, copy *StrObject
	var max_char rune
	var len int
	var kind int

	unicode = *p_unicode
	if PyUnicode_IS_ASCII(unicode) {
		return
	}

	len = PyUnicode_GET_LENGTH(unicode)
	kind = PyUnicode_KIND(unicode)
	if kind == PyUnicode_1BYTE_KIND {
		u := PyUnicode_1BYTE_DATA(unicode)
		max_char = ucs1lib_find_max_char(u[:len])
		if max_char >= 128 {
			return
		}
	} else if kind == PyUnicode_2BYTE_KIND {
		u := PyUnicode_2BYTE_DATA(unicode)
		max_char = ucslib_find_max_char(u[:len])
		if max_char >= 256 {
			return
		}
	} else if kind == PyUnicode_4BYTE_KIND {
		u := PyUnicode_4BYTE_DATA(unicode)
		max_char = ucslib_find_max_char(u[:len])
		if max_char >= 0x10000 {
			return
		}
	} else {
		panic("unreachable") // Py_UNREACHABLE()
	}

	copy = PyUnicode_New(ts, len, max_char)
	if copy != nil {
		_PyUnicode_FastCopyCharacters(copy, 0, unicode, 0, len)
	}
	*p_unicode = copy
}

// unicode_askind widens the len code units of kind skind at data to kind
// kind. Don't write terminating null character. orochi: the result is
// the data of the new kind, allocated aligned for it (C's PyMem_New, freed
// by the caller with PyMem_Free).
func unicode_askind(skind int, data string, len int, kind int) string {
	switch kind {
	case PyUnicode_2BYTE_KIND:
		result := make([]uint16, len)
		// _PyUnicode_CONVERT_BYTES(Py_UCS1, Py_UCS2, ...)
		for i, c := range ucsSlice[uint8](data)[:len] {
			result[i] = uint16(c)
		}
		return unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(result))), 2*len)
	case PyUnicode_4BYTE_KIND:
		result := make([]uint32, len)
		if skind == PyUnicode_2BYTE_KIND {
			for i, c := range ucsSlice[uint16](data)[:len] {
				result[i] = uint32(c)
			}
		} else {
			for i, c := range ucsSlice[uint8](data)[:len] {
				result[i] = uint32(c)
			}
		}
		return unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(result))), 4*len)
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
}

// ucs1lib_find_max_char returns 255 when s has a non-ASCII byte, else 127.
func ucs1lib_find_max_char(s []uint8) rune {
	if find_first_nonascii(ucsString(s)) != len(s) {
		return 255
	}
	return 127
}

// ucslib_find_max_char returns the largest of 0x7f, 0xff, 0xffff and 0x10ffff
// that the code units s need (stringlib/find_max_char.h; orochi: without
// its word-at-a-time loops).
func ucslib_find_max_char[T ucs](s []T) rune {
	var t T
	const (
		MASK_ASCII = 0xFFFFFF80
		MASK_UCS1  = 0xFFFFFF00
		MASK_UCS2  = 0xFFFF0000
	)
	var mask_limit uint32
	var max_char_limit rune
	switch unsafe.Sizeof(t) {
	case 1:
		for _, c := range s {
			if c&0x80 != 0 {
				return 255
			}
		}
		return 127
	case 2:
		mask_limit = MASK_UCS1
		max_char_limit = 0xffff
	default:
		mask_limit = MASK_UCS2
		max_char_limit = MAX_UNICODE
	}
	mask := uint32(MASK_ASCII)
	max_char := rune(0x7f)
	for i := 0; i < len(s); {
		if uint32(s[i])&mask != 0 {
			if mask == mask_limit {
				// Limit reached
				return max_char_limit
			}
			if mask == MASK_ASCII {
				max_char = 0xff
				mask = MASK_UCS1
			} else {
				max_char = 0xffff
				mask = MASK_UCS2
			}
			continue
		}
		i++
	}
	return max_char
}

// kind_maxchar_limit returns the smallest code point a kind holds that a
// smaller kind does not.
func kind_maxchar_limit(kind int) rune {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		return 0x80
	case PyUnicode_2BYTE_KIND:
		return 0x100
	}
	return 0x10000
}

// _PyUnicode_FromASCII returns the str of the ASCII bytes buffer.
func _PyUnicode_FromASCII(buffer string) *StrObject {
	size := len(buffer)
	if size == 0 {
		// orochi: PyUnicode_New(0) returns the empty string.
		return unicode_empty
	}
	if size == 1 {
		return latin1[buffer[0]]
	}
	return newStrData(buffer, PyUnicode_1BYTE_KIND, true)
}

// _PyUnicode_FromUCS1 returns the str of the Latin-1 code units u.
func _PyUnicode_FromUCS1(u []uint8) *StrObject {
	return newStrPiece(ucsString(u), false)
}

// _PyUnicode_FromUCS2 returns the str of the UCS-2 code units u.
func _PyUnicode_FromUCS2(u []uint16) *StrObject {
	size := len(u)
	if size == 0 {
		return unicode_empty
	}
	if size == 1 {
		return unicode_char(nil, rune(u[0]))
	}
	max_char := ucslib_find_max_char(u)
	res := newStrAlloc(size, kindOfMax(max_char), max_char < 128)
	if max_char >= 256 {
		copy(PyUnicode_2BYTE_DATA(res), u)
	} else {
		d := PyUnicode_1BYTE_DATA(res)
		for i, c := range u {
			d[i] = uint8(c)
		}
	}
	return res
}

// _PyUnicode_FromUCS4 returns the str of the UCS-4 code units u.
func _PyUnicode_FromUCS4(u []uint32) *StrObject {
	size := len(u)
	if size == 0 {
		return unicode_empty
	}
	if size == 1 {
		// orochi: there is no thread state to raise SystemError for an
		// invalid character, which PyUnicode_FromKindAndData does; a slice
		// of a str that holds one is a str of it.
		return unicode_char(nil, rune(u[0]))
	}
	max_char := ucslib_find_max_char(u)
	kind := kindOfMax(max_char)
	res := newStrAlloc(size, kind, max_char < 128)
	switch {
	case max_char < 256:
		d := PyUnicode_1BYTE_DATA(res)
		for i, c := range u {
			d[i] = uint8(c)
		}
	case max_char < 0x10000:
		d := PyUnicode_2BYTE_DATA(res)
		for i, c := range u {
			d[i] = uint16(c)
		}
	default:
		copy(PyUnicode_4BYTE_DATA(res), u)
	}
	return res
}

// kindOfMax returns the kind of a str whose largest code point is maxchar.
func kindOfMax(maxchar rune) int {
	k, _ := kindOf(maxchar)
	return int(k)
}

// PyUnicode_FromKindAndData returns the str of the code units buffer of
// kind kind ([]uint8, []uint16 or []uint32).
func PyUnicode_FromKindAndData(ts *ThreadState, kind int, buffer any) Value {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		return _PyUnicode_FromUCS1(buffer.([]uint8)).value()
	case PyUnicode_2BYTE_KIND:
		return _PyUnicode_FromUCS2(buffer.([]uint16)).value()
	case PyUnicode_4BYTE_KIND:
		u := buffer.([]uint32)
		if len(u) == 1 {
			// Raise SystemError if the character is invalid
			char := unicode_char(ts, rune(u[0]))
			if char == nil {
				return NULL
			}
			return char.value()
		}
		return _PyUnicode_FromUCS4(u).value()
	}
	PyErr_SetString(ts, PyExc_SystemError, "invalid kind")
	return NULL
}

// STRINGLIB_NEW is the STRINGLIB_NEW of the unicode instantiations of stringlib:
// the str of the code units data. orochi: asciilib's
// _PyUnicode_FromASCII makes the same str of ASCII data as ucs1lib's
// _PyUnicode_FromUCS1, which the uint8 instantiation uses.
func STRINGLIB_NEW[T ucs](data []T) *StrObject {
	var t T
	if unsafe.Sizeof(t) == 1 {
		return newStrPiece(ucsString(data), false)
	}
	switch d := any(data).(type) {
	case []uint16:
		return _PyUnicode_FromUCS2(d)
	case []uint32:
		return _PyUnicode_FromUCS4(d)
	}
	panic("unreachable")
}

// _PyUnicode_FindMaxChar returns the largest code point class (0x7f, 0xff,
// 0xffff or 0x10ffff) of unicode[start:end].
func _PyUnicode_FindMaxChar(unicode *StrObject, start, end int) rune {
	if start == 0 && end == PyUnicode_GET_LENGTH(unicode) {
		return PyUnicode_MAX_CHAR_VALUE(unicode)
	}
	if start == end {
		return 127
	}
	if PyUnicode_IS_ASCII(unicode) {
		return 127
	}
	switch unicode.kind {
	case PyUnicode_1BYTE_KIND:
		return ucs1lib_find_max_char(PyUnicode_1BYTE_DATA(unicode)[start:end])
	case PyUnicode_2BYTE_KIND:
		return ucslib_find_max_char(PyUnicode_2BYTE_DATA(unicode)[start:end])
	}
	return ucslib_find_max_char(PyUnicode_4BYTE_DATA(unicode)[start:end])
}

// unicode_result returns unicode, or the shared str equal to it when it is
// empty or a single Latin-1 character.
func unicode_result(unicode *StrObject) *StrObject {
	length := PyUnicode_GET_LENGTH(unicode)
	if length == 0 {
		return unicode_empty
	}
	if length == 1 {
		if unicode.kind == PyUnicode_1BYTE_KIND {
			return latin1[unicode.data[0]]
		}
	}
	return unicode
}

// unicode_result_unchanged returns unicode when it is an exact str, else
// an exact str with the same value.
func unicode_result_unchanged(unicode Value) Value {
	if PyUnicode_CheckExact(unicode) {
		return unicode
	}
	// Subtype -- return genuine unicode string with the same value.
	return _PyUnicode_Copy(asStr(unicode)).value()
}

// resize_compact returns unicode with length code points: its first ones,
// then zeros. orochi: unicode is a str being written that nothing else
// refers to, as C's realloc requires; the result shares its memory when it
// is shorter.
func resize_compact(ts *ThreadState, unicode *StrObject, length int) *StrObject {
	char_size := int(unicode.kind)
	struct_size := sizeofPyCompactUnicodeObject
	if PyUnicode_IS_ASCII(unicode) {
		struct_size = sizeofPyASCIIObject
	}
	if length > ((maxSsize-struct_size)/char_size - 1) {
		PyErr_NoMemory(ts)
		return nil
	}
	// orochi: the failure of PyObject_Realloc (see allocTooLarge).
	if allocTooLarge(struct_size + (length+1)*char_size) {
		PyErr_NoMemory(ts)
		return nil
	}
	if length*char_size <= len(unicode.data) {
		unicode.data = unicode.data[:length*char_size]
		return unicode
	}
	data := unicodeAlloc(length, char_size)
	copy(unsafe.Slice(unsafe.StringData(data), len(data)), unicode.data)
	unicode.data = data
	unicode.inlineData[0] = 0 // no characters any more (see strMemory)
	return unicode
}

// unicode_empty is the empty string.
var unicode_empty = &StrObject{hash: -1, kind: PyUnicode_1BYTE_KIND, ascii: true}

// latin1 holds the one-character strings of the code points below 256.
var latin1 [256]*StrObject

//go:generate python3 -I ../../scripts/globalstringsgen

func init() {
	unicode_empty.ObType = &PyUnicode_Type
	var b [256]byte
	for i := range b {
		b[i] = byte(i)
	}
	data := string(b[:])
	strs := make([]StrObject, len(latin1)+len(globalStrings))
	for i := range latin1 {
		s := &strs[i]
		s.ObType, s.data, s.hash, s.kind, s.ascii = &PyUnicode_Type, data[i:i+1], -1, PyUnicode_1BYTE_KIND, i < 128
		latin1[i] = s
	}
	// The strings of _Py_ID and _Py_STR, which C allocates statically: they
	// are ASCII and have more than one character.
	for i := range globalStrings {
		g := &globalStrings[i]
		s := &strs[len(latin1)+i]
		s.ObType, s.data, s.hash, s.kind, s.ascii = &PyUnicode_Type, g.s, -1, PyUnicode_1BYTE_KIND, true
		*g.field = s
	}
}

// PyUnicode_FromObject returns obj when it is an exact str, a str equal to
// it when it is an instance of a subclass of str, else NULL with
// TypeError.
func PyUnicode_FromObject(ts *ThreadState, obj Value) Value {
	// XXX Perhaps we should make this API an alias of
	// PyObject_Str() instead ?!
	if PyUnicode_CheckExact(obj) {
		return obj
	}
	if PyUnicode_Check(obj) {
		// For a Unicode subtype that's not a Unicode object,
		// return a true Unicode object with the same data.
		return _PyUnicode_Copy(asStr(obj)).value()
	}
	PyErr_Format(ts, PyExc_TypeError,
		"Can't convert '%.100s' object to str implicitly",
		Py_TYPE(obj).TpName)
	return NULL
}

// PyUnicode_FromString returns the str of s, a string in generalized UTF-8
// (internal/gutf8: lone surrogates encoded on their own).
func PyUnicode_FromString(s string) Value {
	return unicodeFromString(s).value()
}

// unicodeFromString returns the str of the generalized UTF-8 s.
func unicodeFromString(s string) *StrObject {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		switch len(s) {
		case 0:
			return unicode_empty
		case 1:
			return latin1[s[0]]
		}
		return newStrData(s, PyUnicode_1BYTE_KIND, true)
	}
	cps := make([]rune, 0, len(s))
	var maxchar rune
	for i := 0; i < len(s); {
		r, size := gutf8.DecodeRuneInString(s[i:])
		cps = append(cps, r)
		maxchar = max(maxchar, r)
		i += size
	}
	if len(cps) == 1 && maxchar < 256 {
		return latin1[maxchar]
	}
	return newStrFromRunes(cps, maxchar)
}

// PyUnicode_FromOrdinal returns chr(ordinal).
func PyUnicode_FromOrdinal(ts *ThreadState, ordinal rune) Value {
	if ordinal < 0 || ordinal > 0x10ffff {
		PyErr_SetString(ts, PyExc_ValueError, "chr() arg not in range(0x110000)")
		return NULL
	}
	return unicode_char(ts, ordinal).value()
}

// unicode_char returns the one-character string of ch, or nil with
// SystemError set when ch is no character, which a str that an extension
// module made can hold. orochi: with a nil ts it does not check ch.
func unicode_char(ts *ThreadState, ch rune) *StrObject {
	if uint32(ch) < 256 {
		return latin1[ch]
	}
	return unicode_char_new(ts, ch)
}

// unicode_char_new is unicode_char for the characters that are not Latin-1
// (orochi: a function of its own, so that unicode_char is inlined).
func unicode_char_new(ts *ThreadState, ch rune) *StrObject {
	// Raise SystemError if the character is not in range [U+0000; MAX_UNICODE]
	if uint32(ch) > MAX_UNICODE && ts != nil {
		PyErr_SetString(ts, PyExc_SystemError, "invalid maximum character passed to PyUnicode_New")
		return nil
	}
	if uint32(ch) < 0x10000 {
		unicode := newStrAlloc(1, PyUnicode_2BYTE_KIND, false)
		PyUnicode_2BYTE_DATA(unicode)[0] = uint16(ch)
		return unicode
	}
	unicode := newStrAlloc(1, PyUnicode_4BYTE_KIND, false)
	PyUnicode_4BYTE_DATA(unicode)[0] = uint32(ch)
	return unicode
}

// PyUnicode_FromRunes returns the str of the code points cps.
func PyUnicode_FromRunes(cps []rune) Value {
	var maxchar rune
	for _, c := range cps {
		maxchar = max(maxchar, c)
	}
	if len(cps) == 0 {
		return unicode_empty.value()
	}
	if len(cps) == 1 && maxchar < 256 {
		return latin1[maxchar].value()
	}
	return newStrFromRunes(cps, maxchar).value()
}

// runes returns the code points of s.
func (s *StrObject) runes() []rune {
	n := PyUnicode_GET_LENGTH(s)
	cps := make([]rune, n)
	for i := range cps {
		cps[i] = PyUnicode_READ(int(s.kind), s.data, i)
	}
	return cps
}

// PyUnicode_AsUTF8 returns s in generalized UTF-8 (lone surrogates
// encoded on their own). orochi: CPython's raises for a lone surrogate;
// callers that need that check use PyUnicode_AsUTF8AndCheck.
func PyUnicode_AsUTF8(s *StrObject) string {
	if s.ascii {
		return s.data
	}
	n := PyUnicode_GET_LENGTH(s)
	b := make([]byte, 0, n*2)
	for i := 0; i < n; i++ {
		b = gutf8.AppendRune(b, PyUnicode_READ(int(s.kind), s.data, i))
	}
	return unsafe.String(unsafe.SliceData(b), len(b))
}

// PyUnicode_AsUTF8AndCheck returns the UTF-8 of s and true, or raises
// UnicodeEncodeError("surrogates not allowed") over the first run of
// surrogates of s and returns false: CPython's PyUnicode_AsUTF8AndSize and
// PyUnicode_AsUTF8 (unicode_ensure_utf8, unicode_fill_utf8). orochi: C's
// take any object and raise for one that is not a str
// (PyErr_BadArgument); this takes a str, and returns the length with the
// UTF-8 (a Go string). orochi's PyUnicode_AsUTF8 does not raise.
func PyUnicode_AsUTF8AndCheck(ts *ThreadState, s *StrObject) (string, bool) {
	// unicode_ensure_utf8
	if PyUnicode_IS_ASCII(s) { // PyUnicode_UTF8(unicode) != NULL
		return s.data, true
	}
	var utf8 string
	if unicode_fill_utf8(ts, s, &utf8) == -1 {
		return "", false
	}
	return utf8, true
}

// goString returns s as a Go string, for messages and Go APIs. Lone
// surrogates become U+FFFD.
func (s *StrObject) goString() string {
	u := PyUnicode_AsUTF8(s)
	if s.ascii || utf8.ValidString(u) {
		return u
	}
	return strings.ToValidUTF8(u, "�")
}

// _Py_HashSecret is the key of str and bytes hashes, set when the first
// interpreter starts (orochi: process-wide, as in CPython).
var _Py_HashSecret hashSecret

// unicode_eq reports whether a and b are equal strings.
func unicode_eq(a, b *StrObject) bool {
	return a == b || a.kind == b.kind && a.data == b.data
}

// _PyUnicode_EqualToASCIIString reports whether s equals the ASCII string
// ascii.
func _PyUnicode_EqualToASCIIString(s *StrObject, ascii string) bool {
	return s.ascii && s.data == ascii
}

// Py_RETURN_RICHCOMPARE returns the bool of comparing a and b with op.
func Py_RETURN_RICHCOMPARE[T int | int64 | float64](a, b T, op int) Value {
	var r bool
	switch op {
	case Py_EQ:
		r = a == b
	case Py_NE:
		r = a != b
	case Py_LT:
		r = a < b
	case Py_GT:
		r = a > b
	case Py_LE:
		r = a <= b
	case Py_GE:
		r = a >= b
	}
	return PyBool_FromLong(r)
}

// unicodeJoin returns the concatenation of parts.
func unicodeJoin(parts []*StrObject) *StrObject {
	var kind uint8 = PyUnicode_1BYTE_KIND
	ascii := true
	n := 0
	for _, p := range parts {
		kind = max(kind, p.kind)
		ascii = ascii && p.ascii
		n += PyUnicode_GET_LENGTH(p)
	}
	if n == 0 {
		return unicode_empty
	}
	switch kind {
	case PyUnicode_1BYTE_KIND:
		var b strings.Builder
		b.Grow(n)
		for _, p := range parts {
			b.WriteString(p.data)
		}
		return newStrData(b.String(), kind, ascii)
	case PyUnicode_2BYTE_KIND:
		buf := make([]uint16, 0, n)
		for _, p := range parts {
			m := PyUnicode_GET_LENGTH(p)
			for i := 0; i < m; i++ {
				buf = append(buf, uint16(PyUnicode_READ(int(p.kind), p.data, i)))
			}
		}
		return newStrData(unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(buf))), 2*n), kind, false)
	}
	buf := make([]uint32, 0, n)
	for _, p := range parts {
		m := PyUnicode_GET_LENGTH(p)
		for i := 0; i < m; i++ {
			buf = append(buf, uint32(PyUnicode_READ(int(p.kind), p.data, i)))
		}
	}
	return newStrData(unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(buf))), 4*n), kind, false)
}

// PyUnicode_InternMortal returns the interned string equal to s, interning
// s if there is none (CPython's PyUnicode_InternInPlace). A str subclass
// is not interned.
func PyUnicode_InternMortal(ts *ThreadState, s *StrObject) *StrObject {
	if s.interned != SSTATE_NOT_INTERNED || s.ObType != &PyUnicode_Type {
		return s
	}
	return internStr(ts.interp, s)
}

// internedLookup returns the interned string whose generalized UTF-8 is key, or
// nil when there is none or it is one of the old ones (internedAge).
func internedLookup(interp *Interpreter, key string) *StrObject {
	if t, ok := interp.sharedInterned[key]; ok {
		return t
	}
	return interp.interned[key]
}

// internStr returns the string of interp's table equal to s.
func internStr(interp *Interpreter, s *StrObject) *StrObject {
	// The key is the generalized UTF-8, which is one-to-one.
	key := PyUnicode_AsUTF8(s)
	if t, ok := interp.sharedInterned[key]; ok {
		return t
	}
	if t, ok := interp.interned[key]; ok {
		return t
	}
	if len(interp.internedOld) != 0 {
		if t := interp.internedOld[key].Value(); t != nil {
			s = t
		}
	}
	if len(interp.interned) >= max(internedMin, len(interp.internedOld)) && !interp.keepsInterned {
		internedAge(interp)
	}
	s.interned = SSTATE_INTERNED_MORTAL
	interp.interned[key] = s
	return s
}

// internedMin is the number of strings in the table of the interned strings
// below which internedAge does not run.
const internedMin = 8192

// internedAge lets Go free the interned strings that nothing else refers to.
// orochi: C's unicode_dealloc removes a mortal interned string from the table,
// which holds no reference; here the table holds the strings that were interned
// lately, so that finding one costs nothing more, and each time it has got as
// many new ones as there are old ones, they become old: a weak pointer holds
// each until it is asked for again, or found freed here the next time.
func internedAge(interp *Interpreter) {
	old := make(map[string]weak.Pointer[StrObject], len(interp.interned))
	for key, p := range interp.internedOld {
		if p.Value() != nil {
			old[key] = p
		}
	}
	for key, s := range interp.interned {
		// A copy: the key can be the data inside s, which would keep s alive.
		old[strings.Clone(key)] = weak.Make(s)
	}
	interp.interned, interp.internedOld = make(map[string]*StrObject), old
}

// internedSize is the number of the interned strings of interp that are not
// static.
func internedSize(interp *Interpreter) int {
	n := len(interp.interned) + len(interp.sharedInterned) - len(staticInterned)
	for key, p := range interp.internedOld {
		if _, young := interp.interned[key]; !young && p.Value() != nil {
			n++
		}
	}
	return n
}

// PyUnicode_InternFromString returns the interned str of the generalized
// UTF-8 s.
func PyUnicode_InternFromString(ts *ThreadState, s string) *StrObject {
	if t, ok := ts.interp.sharedInterned[s]; ok {
		return t
	}
	if t, ok := ts.interp.interned[s]; ok {
		return t
	}
	if staticInterned == nil {
		return internStr(ts.interp, staticStr(s))
	}
	return internStr(ts.interp, unicodeFromString(s))
}

// internedValue returns the interned str of s as a Value.
func internedValue(ts *ThreadState, s string) Value {
	return PyUnicode_InternFromString(ts, s).value()
}

// maxSsize is PY_SSIZE_T_MAX.
const maxSsize = int(^uint(0) >> 1)

// PyUnicode_AsGoString returns v as a Go string and whether v is a str.
// Lone surrogates become U+FFFD, as goString does. It is for embedding
// APIs outside this package, which cannot use asStr or goString.
func PyUnicode_AsGoString(v Value) (string, bool) {
	if !PyUnicode_Check(v) {
		return "", false
	}
	return asStr(v).goString(), true
}
