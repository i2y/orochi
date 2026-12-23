// The short ways of the UTF-8 codec (orochi's own): for bytes that are UTF-8
// and strs without surrogates, where no error handler has a part. Each looks
// at its input first and then makes the result at its size. unicode_codecs.go
// has the translation of Objects/stringlib/codecs.h for all other input.

package vm

import (
	"math/bits"
	"unsafe"
)

// encodingOf returns the encoding that the shortcuts of PyUnicode_Decode and
// PyUnicode_AsEncodedString have for the name encoding, after the comparison
// with the usual spellings, which need no _Py_normalize_encoding.
func encodingOf(encoding string) int {
	switch encoding {
	case "utf-8", "utf8", "UTF-8", "utf_8", "UTF8":
		return encodingUTF8
	case "ascii", "ASCII", "us-ascii":
		return encodingASCII
	case "latin-1", "latin1", "iso-8859-1", "ISO-8859-1", "latin_1":
		return encodingLatin1
	}
	// (strlen("iso_8859_1\0") == 11, longest shortcut)
	lower, ok := _Py_normalize_encoding(encoding, 10, true)
	if !ok {
		return encodingOther
	}
	switch lower {
	case "utf8", "utf_8":
		return encodingUTF8
	case "utf16", "utf_16":
		return encodingUTF16
	case "utf32", "utf_32":
		return encodingUTF32
	case "ascii", "us_ascii":
		return encodingASCII
	case "latin1", "latin_1", "iso_8859_1", "iso8859_1":
		return encodingLatin1
	}
	return encodingOther
}

const (
	encodingOther = iota // the codec registry has it
	encodingUTF8
	encodingUTF16
	encodingUTF32
	encodingASCII
	encodingLatin1
)

// find_first_nonascii returns the index of the first byte of s from 0x80,
// or len(s). orochi: words at a time, as CPython's scan of unicodeobject.c does
// with ASCII_CHAR_MASK. The loads are unaligned, which arm64 and amd64 (the
// architectures orochi runs on) allow; C reads aligned words after a byte
// prologue, but a Go string has no alignment to rely on.
func find_first_nonascii(s string) int {
	n := len(s)
	p := unsafe.Pointer(unsafe.StringData(s))
	if n < 8 {
		if m := shortWord(p, n) & wordHighs; m != 0 {
			return bits.TrailingZeros64(m) >> 3
		}
		return n
	}
	i := 0
	for ; i+32 <= n; i += 32 {
		if (wordAt(p, i)|wordAt(p, i+8)|wordAt(p, i+16)|wordAt(p, i+24))&wordHighs != 0 {
			break
		}
	}
	for ; i+8 <= n; i += 8 {
		if m := wordAt(p, i) & wordHighs; m != 0 {
			return i + bits.TrailingZeros64(m)>>3
		}
	}
	if m := wordAt(p, n-8) & wordHighs; m != 0 {
		return n - 8 + bits.TrailingZeros64(m)>>3
	}
	return n
}

// decodeUTF8 returns the str of s, UTF-8 that is not ASCII, or nil when it has
// a sequence that the codec refuses or is too long for a look at all of it
// before the check of its size.
func decodeUTF8(ts *ThreadState, s string) *StrObject {
	if len(s) >= memLargeAlloc && allocTooLarge(len(s)) {
		return nil
	}
	// If s is right, the characters are the bytes that do not continue one,
	// and the largest first byte tells the kind.
	size, maxchar := 0, rune(0xff)
	p := unsafe.Pointer(unsafe.StringData(s))
	var wide, wider uint64
	count := func(w uint64) {
		size += 8 - bits.OnesCount64(w&^(w<<1)&wordHighs)
		first := w & (w << 1)
		wide |= first & (w<<2 | w<<3 | w<<4 | w<<5) // from 0xC4 on
		wider |= first & (w << 2) & (w << 3)        // from 0xF0 on
	}
	i := 0
	for ; i+8 <= len(s); i += 8 {
		count(wordAt(p, i))
	}
	if rest := len(s) - i; rest > 0 {
		count(shortWord(unsafe.Add(p, i), rest))
		size -= 8 - rest // the bytes past the end counted as characters
	}
	if wider&wordHighs != 0 {
		maxchar = MAX_UNICODE
	} else if wide&wordHighs != 0 {
		maxchar = 0xffff
	}
	if size <= 1 {
		return nil // the shared strs
	}
	u := PyUnicode_New(ts, size, maxchar)
	if u == nil {
		PyErr_Clear(ts) // the caller raises it again
		return nil
	}
	right := false
	switch u.kind {
	case PyUnicode_1BYTE_KIND:
		right = decodeUnits(PyUnicode_1BYTE_DATA(u), s)
	case PyUnicode_2BYTE_KIND:
		right = decodeUnits(PyUnicode_2BYTE_DATA(u), s)
	default:
		right = decodeUnits(PyUnicode_4BYTE_DATA(u), s)
	}
	if !right {
		return nil
	}
	return u
}

// spreadBytes returns the four low bytes of w, each in two bytes.
func spreadBytes(w uint64) uint64 {
	w &= 0xffffffff
	w = (w | w<<16) & 0x0000ffff0000ffff
	return (w | w<<8) & 0x00ff00ff00ff00ff
}

// decodeUnits writes the characters of s, UTF-8, to dest, whose units can hold
// all that the first bytes in s announce, and reports whether s is right and
// dest full.
func decodeUnits[T ucs](dest []T, s string) bool {
	var t T
	p, to := unsafe.Pointer(unsafe.StringData(s)), unsafe.Pointer(unsafe.SliceData(dest))
	i, k := 0, 0
	for i < len(s) && k < len(dest) {
		var w uint32 // the next four bytes, 0 past the end
		if i+4 <= len(s) {
			w = uint32(halfAt(p, i))
		} else {
			w = uint32(shortWord(unsafe.Add(p, i), len(s)-i))
		}
		var ch uint32
		switch {
		case w&0x80 == 0:
			if unsafe.Sizeof(t) == 1 && i+8 <= len(s) && k+8 <= len(dest) {
				// The ASCII characters of eight bytes; what is written
				// after them is written again.
				w := wordAt(p, i)
				putWord(to, k, w)
				n := bits.TrailingZeros64(w&wordHighs) >> 3
				i += n
				k += n
				continue
			}
			if unsafe.Sizeof(t) == 2 && !bigEndian && w&0x8080 == 0 && i+8 <= len(s) && k+8 <= len(dest) {
				// The same, each byte in a unit of two.
				w := wordAt(p, i)
				putWord(to, 2*k, spreadBytes(w))
				putWord(to, 2*k+8, spreadBytes(w>>32))
				n := bits.TrailingZeros64(w&wordHighs) >> 3
				i += n
				k += n
				continue
			}
			ch = w & 0x7f
			i++
		case unsafe.Sizeof(t) > 1 && w&0xc0c0f0 == 0x8080e0:
			ch = w<<12&0xf000 | w>>2&0xfc0 | w>>16&0x3f
			if ch < 0x800 || ch&^0x7ff == 0xd800 {
				return false
			}
			i += 3
		case w&0xc0e0 == 0x80c0:
			ch = w<<6&0x7c0 | w>>8&0x3f
			if ch < 0x80 {
				return false
			}
			i += 2
		case unsafe.Sizeof(t) > 2 && w&0xc0c0c0f8 == 0x808080f0:
			ch = w<<18&0x1c0000 | w<<4&0x3f000 | w>>10&0xfc0 | w>>24&0x3f
			if ch < 0x10000 || ch > MAX_UNICODE {
				return false
			}
			i += 4
		default:
			return false
		}
		dest[k] = T(ch)
		k++
	}
	return i == len(s) && k == len(dest)
}

// encodeUTF8 returns the UTF-8 of s, which is not ASCII, or false when s has a
// surrogate or is large.
func encodeUTF8(s *StrObject) ([]byte, bool) {
	if len(s.data) >= memLargeAlloc/4 {
		return nil, false
	}
	switch s.kind {
	case PyUnicode_1BYTE_KIND:
		return encodeUnits(PyUnicode_1BYTE_DATA(s))
	case PyUnicode_2BYTE_KIND:
		return encodeUnits(PyUnicode_2BYTE_DATA(s))
	}
	return encodeUnits(PyUnicode_4BYTE_DATA(s))
}

func encodeUnits[T ucs](s []T) ([]byte, bool) {
	var t T
	size, surrogates := len(s), 0
	for _, u := range s {
		c := uint32(u)
		// One byte more from each of these limits on.
		size += int((0x7f - c) >> 31)
		if unsafe.Sizeof(t) > 1 {
			size += int((0x7ff - c) >> 31)
			if c&^0x7ff == 0xd800 {
				surrogates++
			}
		}
		if unsafe.Sizeof(t) > 2 {
			size += int((0xffff - c) >> 31)
		}
	}
	if surrogates != 0 {
		return nil, false
	}
	out := make([]byte, size)
	p := unsafe.Pointer(unsafe.SliceData(out))
	i := 0
	put := func(at int, c uint32) { *(*uint8)(unsafe.Add(p, at)) = uint8(c) }
	for _, u := range s {
		switch c := uint32(u); {
		case c < 0x80:
			put(i, c)
			i++
		case c < 0x800 || unsafe.Sizeof(t) == 1:
			put(i, 0xc0|c>>6)
			put(i+1, 0x80|c&0x3f)
			i += 2
		case (c < 0x10000 || unsafe.Sizeof(t) == 2) && i+4 <= size:
			// The fourth byte is written again.
			putHalf(p, i, 0x8080e0|c>>12|c<<2&0x3f00|c<<16&0x3f0000)
			i += 3
		case c < 0x10000 || unsafe.Sizeof(t) == 2:
			put(i, 0xe0|c>>12)
			put(i+1, 0x80|c>>6&0x3f)
			put(i+2, 0x80|c&0x3f)
			i += 3
		default:
			put(i, 0xf0|c>>18)
			put(i+1, 0x80|c>>12&0x3f)
			put(i+2, 0x80|c>>6&0x3f)
			put(i+3, 0x80|c&0x3f)
			i += 4
		}
	}
	return out, true
}
