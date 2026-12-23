// Go translation of CPython 3.15.3 Modules/expat/xmltok.c and xmltok_ns.c
// (encodings and their primitive operations). See COPYING.

// The notice of Modules/expat/xmltok.c:
//                             __  __            _
//                          ___\ \/ /_ __   __ _| |_
//                         / _ \\  /| '_ \ / _` | __|
//                        |  __//  \| |_) | (_| | |_
//                         \___/_/\_\ .__/ \__,_|\__|
//                                  |_| XML parser
//
//    Copyright (c) 1997-2000 Thai Open Source Software Center Ltd
//    Copyright (c) 2000      Clark Cooper <coopercc@users.sourceforge.net>
//    Copyright (c) 2001-2003 Fred L. Drake, Jr. <fdrake@users.sourceforge.net>
//    Copyright (c) 2002      Greg Stein <gstein@users.sourceforge.net>
//    Copyright (c) 2002-2016 Karl Waclawek <karl@waclawek.net>
//    Copyright (c) 2005-2009 Steven Solie <steven@solie.ca>
//    Copyright (c) 2016-2024 Sebastian Pipping <sebastian@pipping.org>
//    Copyright (c) 2016      Pascal Cuoq <cuoq@trust-in-soft.com>
//    Copyright (c) 2016      Don Lewis <truckman@apache.org>
//    Copyright (c) 2017      Rhodri James <rhodri@wildebeest.org.uk>
//    Copyright (c) 2017      Alexander Bluhm <alexander.bluhm@gmx.net>
//    Copyright (c) 2017      Benbuck Nason <bnason@netflix.com>
//    Copyright (c) 2017      José Gutiérrez de la Concha <jose@zeroc.com>
//    Copyright (c) 2019      David Loffredo <loffredo@steptools.com>
//    Copyright (c) 2021      Donghee Na <donghee.na@python.org>
//    Copyright (c) 2022      Martin Ettl <ettl.martin78@googlemail.com>
//    Copyright (c) 2022      Sean McBride <sean@rogue-research.com>
//    Copyright (c) 2023      Hanno Böck <hanno@gentoo.org>
//    Copyright (c) 2025      Alfonso Gregory <gfunni234@gmail.com>
//    Licensed under the MIT license:
//
//    Permission is  hereby granted,  free of charge,  to any  person obtaining
//    a  copy  of  this  software   and  associated  documentation  files  (the
//    "Software"),  to  deal in  the  Software  without restriction,  including
//    without  limitation the  rights  to use,  copy,  modify, merge,  publish,
//    distribute, sublicense, and/or sell copies of the Software, and to permit
//    persons  to whom  the Software  is  furnished to  do so,  subject to  the
//    following conditions:
//
//    The above copyright  notice and this permission notice  shall be included
//    in all copies or substantial portions of the Software.
//
//    THE  SOFTWARE  IS  PROVIDED  "AS  IS",  WITHOUT  WARRANTY  OF  ANY  KIND,
//    EXPRESS  OR IMPLIED,  INCLUDING  BUT  NOT LIMITED  TO  THE WARRANTIES  OF
//    MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN
//    NO EVENT SHALL THE AUTHORS OR  COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM,
//    DAMAGES OR  OTHER LIABILITY, WHETHER  IN AN  ACTION OF CONTRACT,  TORT OR
//    OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE
//    USE OR OTHER DEALINGS IN THE SOFTWARE.

// The notice of Modules/expat/xmltok_ns.c:
//                             __  __            _
//                          ___\ \/ /_ __   __ _| |_
//                         / _ \\  /| '_ \ / _` | __|
//                        |  __//  \| |_) | (_| | |_
//                         \___/_/\_\ .__/ \__,_|\__|
//                                  |_| XML parser
//
//    Copyright (c) 1997-2000 Thai Open Source Software Center Ltd
//    Copyright (c) 2000      Clark Cooper <coopercc@users.sourceforge.net>
//    Copyright (c) 2002      Greg Stein <gstein@users.sourceforge.net>
//    Copyright (c) 2002      Fred L. Drake, Jr. <fdrake@users.sourceforge.net>
//    Copyright (c) 2002-2006 Karl Waclawek <karl@waclawek.net>
//    Copyright (c) 2017-2021 Sebastian Pipping <sebastian@pipping.org>
//    Copyright (c) 2025      Alfonso Gregory <gfunni234@gmail.com>
//    Licensed under the MIT license:
//
//    Permission is  hereby granted,  free of charge,  to any  person obtaining
//    a  copy  of  this  software   and  associated  documentation  files  (the
//    "Software"),  to  deal in  the  Software  without restriction,  including
//    without  limitation the  rights  to use,  copy,  modify, merge,  publish,
//    distribute, sublicense, and/or sell copies of the Software, and to permit
//    persons  to whom  the Software  is  furnished to  do so,  subject to  the
//    following conditions:
//
//    The above copyright  notice and this permission notice  shall be included
//    in all copies or substantial portions of the Software.
//
//    THE  SOFTWARE  IS  PROVIDED  "AS  IS",  WITHOUT  WARRANTY  OF  ANY  KIND,
//    EXPRESS  OR IMPLIED,  INCLUDING  BUT  NOT LIMITED  TO  THE WARRANTIES  OF
//    MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN
//    NO EVENT SHALL THE AUTHORS OR  COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM,
//    DAMAGES OR  OTHER LIABILITY, WHETHER  IN AN  ACTION OF CONTRACT,  TORT OR
//    OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE
//    USE OR OTHER DEALINGS IN THE SOFTWARE.

package expat

const (
	utf8Cval1 = 0x00
	utf8Cval2 = 0xc0
	utf8Cval3 = 0xe0
	utf8Cval4 = 0xf0
)

type encKind byte

const (
	encKindUTF8 encKind = iota
	encKindLatin1
	encKindASCII
	encKindUTF16LE
	encKindUTF16BE
	encKindUnknown
)

type unknownConverter func(userData any, p []byte, pos int) int

// encoding is xmltok.c's ENCODING. Pointers into input are Go offsets;
// the scanner entries of C's vtable are the xmltokImpl.go functions,
// selected by state in xmlTok.
type encoding struct {
	types           [256]byteType
	minBytesPerChar int
	isUtf8          bool
	isUtf16         bool
	kind            encKind

	unknownConvert  unknownConverter
	unknownUserData any
	unknownUTF16    [256]uint16
	unknownUTF8     [256][4]byte
}

func makeTypes(low *[128]byte, high *[128]byte, ns bool) (out [256]byteType) {
	for i := 0; i < 128; i++ {
		out[i] = byteType(low[i])
	}
	if high != nil {
		for i := 0; i < 128; i++ {
			out[128+i] = byteType(high[i])
		}
	}
	if !ns {
		out[':'] = BT_NMSTRT
	}
	return out
}

func makeEncoding(kind encKind, ns bool, internal bool) *encoding {
	e := &encoding{kind: kind, minBytesPerChar: 1}
	low := &asciiTypes
	if internal {
		low = &iasciiTypes
	}
	var high *[128]byte
	switch kind {
	case encKindUTF8:
		high = &utf8Types
		e.isUtf8 = true
	case encKindLatin1:
		high = &latin1Types
	case encKindASCII:
		high = nil
		e.isUtf8 = true // C marks ascii_encoding isUtf8=1: ASCII is already UTF-8.
	case encKindUTF16LE, encKindUTF16BE:
		high = &latin1Types
		e.minBytesPerChar = 2
	}
	e.types = makeTypes(low, high, ns)
	return e
}

var (
	latin1EncodingNS  = makeEncoding(encKindLatin1, true, false)
	asciiEncodingNS   = makeEncoding(encKindASCII, true, false)
	utf8EncodingNS    = makeEncoding(encKindUTF8, true, false)
	big2EncodingNS    = makeEncoding(encKindUTF16BE, true, false)
	little2EncodingNS = makeEncoding(encKindUTF16LE, true, false)

	latin1Encoding  = makeEncoding(encKindLatin1, false, false)
	asciiEncoding   = makeEncoding(encKindASCII, false, false)
	utf8Encoding    = makeEncoding(encKindUTF8, false, false)
	big2Encoding    = makeEncoding(encKindUTF16BE, false, false)
	little2Encoding = makeEncoding(encKindUTF16LE, false, false)

	internalUTF8EncodingNS = makeEncoding(encKindUTF8, true, true)
	internalUTF8Encoding   = makeEncoding(encKindUTF8, false, true)

	// initialScanEncoding* are UTF-8-compatible stand-ins for C's INIT_ENCODING
	// vtable. Scanner calls are intercepted and delegated to initEncoding.scan.
	initialScanEncodingNS = makeEncoding(encKindUTF8, true, false)
	initialScanEncoding   = makeEncoding(encKindUTF8, false, false)
)

func xmlGetUtf8InternalEncoding(ns bool) *encoding {
	if ns {
		return internalUTF8EncodingNS
	}
	return internalUTF8Encoding
}

func ucs2GetNaming(pages *[256]uint32, hi, lo byte) bool {
	return namingBitmap[(pages[hi]<<3)+uint32(lo>>5)]&(1<<(lo&0x1f)) != 0
}

func utf8GetNaming2(pages *[256]uint32, p []byte, pos int) bool {
	return namingBitmap[(uint32(pages[(p[pos]>>2)&7])<<3)+uint32((p[pos]&3)<<1)+uint32((p[pos+1]>>5)&1)]&(1<<(p[pos+1]&0x1f)) != 0
}

func utf8GetNaming3(pages *[256]uint32, p []byte, pos int) bool {
	return namingBitmap[(uint32(pages[((p[pos]&0xf)<<4)+((p[pos+1]>>2)&0xf)])<<3)+uint32((p[pos+1]&3)<<1)+uint32((p[pos+2]>>5)&1)]&(1<<(p[pos+2]&0x1f)) != 0
}

func utf8Invalid2(p []byte, pos int) bool {
	return p[pos] < 0xc2 || (p[pos+1]&0x80) == 0 || (p[pos+1]&0xc0) == 0xc0
}

func utf8Invalid3(p []byte, pos int) bool {
	return (p[pos+2]&0x80) == 0 ||
		(func() bool {
			if p[pos] == 0xef && p[pos+1] == 0xbf {
				return p[pos+2] > 0xbd
			}
			return (p[pos+2] & 0xc0) == 0xc0
		}()) ||
		(func() bool {
			if p[pos] == 0xe0 {
				return p[pos+1] < 0xa0 || (p[pos+1]&0xc0) == 0xc0
			}
			if (p[pos+1] & 0x80) == 0 {
				return true
			}
			if p[pos] == 0xed {
				return p[pos+1] > 0x9f
			}
			return (p[pos+1] & 0xc0) == 0xc0
		}())
}

func utf8Invalid4(p []byte, pos int) bool {
	return (p[pos+3]&0x80) == 0 || (p[pos+3]&0xc0) == 0xc0 ||
		(p[pos+2]&0x80) == 0 || (p[pos+2]&0xc0) == 0xc0 ||
		(func() bool {
			if p[pos] == 0xf0 {
				return p[pos+1] < 0x90 || (p[pos+1]&0xc0) == 0xc0
			}
			if (p[pos+1] & 0x80) == 0 {
				return true
			}
			if p[pos] == 0xf4 {
				return p[pos+1] > 0x8f
			}
			return (p[pos+1] & 0xc0) == 0xc0
		}())
}

// utf8IsNmstrt4 is utf8_isNmstrt4 (also utf8_isName4): a four-byte UTF-8
// character is a name character when its code point is in U+10000..U+EFFFF.
func utf8IsNmstrt4(p []byte, pos int) bool {
	// This is a four-byte-unit UTF-8 decoder but only the two upper bytes
	// are needed; malformed continuation bytes have been rejected before.
	codepoint := (uint32(p[pos]&0x07) << 18) | (uint32(p[pos+1]&0x3f) << 12)
	return codepoint >= 0x10000 && codepoint <= 0xEFFFF
}

// little2IsNmstrtChar is LITTLE2_IS_NMSTRT_CHAR (also LITTLE2_IS_NAME_CHAR),
// called for a surrogate pair.
func little2IsNmstrtChar(p []byte, pos int) bool {
	high := int32(p[pos+1])<<8 | int32(p[pos])
	low := int32(p[pos+3])<<8 | int32(p[pos+2])
	codepoint := uint32((high-0xD800)*0x400 + (low - 0xDC00) + 0x10000)
	return codepoint >= 0x10000 && codepoint <= 0xEFFFF
}

// big2IsNmstrtChar is BIG2_IS_NMSTRT_CHAR (also BIG2_IS_NAME_CHAR).
func big2IsNmstrtChar(p []byte, pos int) bool {
	high := int32(p[pos])<<8 | int32(p[pos+1])
	low := int32(p[pos+2])<<8 | int32(p[pos+3])
	codepoint := uint32((high-0xD800)*0x400 + (low - 0xDC00) + 0x10000)
	return codepoint >= 0x10000 && codepoint <= 0xEFFFF
}

// little2IsInvalidChar is LITTLE2_IS_INVALID_CHAR: a 4-byte UTF-16 character
// is a surrogate pair, invalid unless the second unit is a low surrogate.
func little2IsInvalidChar(p []byte, pos, n int) bool {
	return n == 4 && p[pos+3]&0xFC != 0xDC
}

// big2IsInvalidChar is BIG2_IS_INVALID_CHAR.
func big2IsInvalidChar(p []byte, pos, n int) bool {
	return n == 4 && p[pos+2]&0xFC != 0xDC
}

func unicodeByteType(hi, lo byte) byteType {
	switch hi {
	case 0xd8, 0xd9, 0xda, 0xdb:
		return BT_LEAD4
	case 0xdc, 0xdd, 0xde, 0xdf:
		return BT_TRAIL
	case 0xff:
		if lo == 0xff || lo == 0xfe {
			return BT_NONXML
		}
	}
	return BT_NONASCII
}

// oneByte reports whether the characters that matter to the scanner are one
// byte each: every encoding but UTF-16. orochi: C has a copy of the scanner for
// each encoding, whose macros read the type of a byte in place. Here the
// functions below do so for these encodings, small enough that Go's compiler
// puts them in place, and call another one for UTF-16.
func (e *encoding) oneByte() bool { return e.kind-encKindUTF16LE > 1 }

func (e *encoding) byteTypeAt(p []byte, pos int) byteType {
	if e.oneByte() {
		return e.types[p[pos]]
	}
	return e.byteTypeAt16(p, pos)
}

//go:noinline
func (e *encoding) byteTypeAt16(p []byte, pos int) byteType {
	hi, lo := e.unit16(p, pos)
	if hi == 0 {
		return e.types[lo]
	}
	return unicodeByteType(hi, lo)
}

// unit16 returns the high and the low byte of the UTF-16 unit at pos.
func (e *encoding) unit16(p []byte, pos int) (hi, lo byte) {
	if e.kind == encKindUTF16LE {
		return p[pos+1], p[pos]
	}
	return p[pos], p[pos+1]
}

func (e *encoding) byteToASCII(p []byte, pos int) int {
	if e.oneByte() {
		return int(p[pos])
	}
	return e.byteToASCII16(p, pos)
}

//go:noinline
func (e *encoding) byteToASCII16(p []byte, pos int) int {
	if hi, lo := e.unit16(p, pos); hi == 0 {
		return int(lo)
	}
	return -1
}

func (e *encoding) charMatches(p []byte, pos int, c byte) bool {
	if e.oneByte() {
		return p[pos] == c
	}
	return e.charMatches16(p, pos, c)
}

//go:noinline
func (e *encoding) charMatches16(p []byte, pos int, c byte) bool {
	hi, lo := e.unit16(p, pos)
	return hi == 0 && lo == c
}

// byteTypeSet is a set of byte types.
type byteTypeSet [256]bool

func makeByteTypeSet(types ...byteType) *byteTypeSet {
	var s byteTypeSet
	for _, t := range types {
		s[t] = true
	}
	return &s
}

// but returns the set of the types that are not in s.
func (s *byteTypeSet) but() *byteTypeSet {
	var r byteTypeSet
	for i := range r {
		r[i] = !s[i]
	}
	return &r
}

var (
	// nameTypes are the types of the one-byte characters of a name
	// (checkNameCases).
	nameTypes = makeByteTypeSet(BT_NMSTRT, BT_HEX, BT_DIGIT, BT_NAME, BT_MINUS)
	// plainTypes are those that character data contain without any meaning
	// (contentTok), and plainValueTypes those that attribute values do
	// (scanAtts, getAtts).
	plainTypes = makeByteTypeSet(BT_NONXML, BT_MALFORM, BT_TRAIL, BT_LEAD2, BT_LEAD3, BT_LEAD4,
		BT_CR, BT_LF, BT_LT, BT_AMP, BT_RSQB).but()
	plainValueTypes = makeByteTypeSet(BT_NONXML, BT_MALFORM, BT_TRAIL, BT_LEAD2, BT_LEAD3, BT_LEAD4,
		BT_CR, BT_LF, BT_S, BT_LT, BT_AMP, BT_QUOT, BT_APOS).but()
)

// skip returns the position of the first byte at or after pos whose type is not
// in set, or end. It skips nothing in UTF-16. The loops over names and text
// call it before they look at a character.
func (e *encoding) skip(p []byte, pos, end int, set *byteTypeSet) int {
	if e.oneByte() {
		for pos < end && set[e.types[p[pos]]] {
			pos++
		}
	}
	return pos
}

func (e *encoding) isNameCharMinBPC(p []byte, pos int) bool {
	switch e.kind {
	case encKindUTF16LE:
		return ucs2GetNaming(&namePages, p[pos+1], p[pos])
	case encKindUTF16BE:
		return ucs2GetNaming(&namePages, p[pos], p[pos+1])
	case encKindUnknown:
		return e.unknownIsName(p, pos)
	default:
		// Single-byte encodings reach here only for BT_NONASCII. Latin-1's
		// table classifies those bytes directly, so this is unused there.
		return false
	}
}

func (e *encoding) isNmstrtCharMinBPC(p []byte, pos int) bool {
	switch e.kind {
	case encKindUTF16LE:
		return ucs2GetNaming(&nmstrtPages, p[pos+1], p[pos])
	case encKindUTF16BE:
		return ucs2GetNaming(&nmstrtPages, p[pos], p[pos+1])
	case encKindUnknown:
		return e.unknownIsNmstrt(p, pos)
	default:
		return false
	}
}

func (e *encoding) isNameChar(p []byte, pos, n int) bool {
	if e.kind == encKindUTF8 {
		switch n {
		case 2:
			return utf8GetNaming2(&namePages, p, pos)
		case 3:
			return utf8GetNaming3(&namePages, p, pos)
		case 4:
			return utf8IsNmstrt4(p, pos)
		default:
			return false
		}
	}
	switch e.kind {
	case encKindUTF16LE:
		return little2IsNmstrtChar(p, pos)
	case encKindUTF16BE:
		return big2IsNmstrtChar(p, pos)
	case encKindUnknown:
		return e.unknownIsName(p, pos)
	}
	return false
}

func (e *encoding) isNmstrtChar(p []byte, pos, n int) bool {
	if e.kind == encKindUTF8 {
		switch n {
		case 2:
			return utf8GetNaming2(&nmstrtPages, p, pos)
		case 3:
			return utf8GetNaming3(&nmstrtPages, p, pos)
		case 4:
			return utf8IsNmstrt4(p, pos)
		default:
			return false
		}
	}
	switch e.kind {
	case encKindUTF16LE:
		return little2IsNmstrtChar(p, pos)
	case encKindUTF16BE:
		return big2IsNmstrtChar(p, pos)
	case encKindUnknown:
		return e.unknownIsNmstrt(p, pos)
	}
	return false
}

func (e *encoding) isInvalidChar(p []byte, pos, n int) bool {
	if e.kind == encKindUTF8 {
		switch n {
		case 2:
			return utf8Invalid2(p, pos)
		case 3:
			return utf8Invalid3(p, pos)
		case 4:
			return utf8Invalid4(p, pos)
		}
		return false
	}
	switch e.kind {
	case encKindUTF16LE:
		return little2IsInvalidChar(p, pos, n)
	case encKindUTF16BE:
		return big2IsInvalidChar(p, pos, n)
	case encKindUnknown:
		return e.unknownIsInvalid(p, pos)
	}
	return false
}

func checkCharRefNumber(result int) int {
	switch result >> 8 {
	case 0xd8, 0xd9, 0xda, 0xdb, 0xdc, 0xdd, 0xde, 0xdf:
		return -1
	case 0:
		if result >= 0 && result < 256 && latin1Encoding.types[result] == BT_NONXML {
			return -1
		}
	case 0xff:
		if result == 0xfffe || result == 0xffff {
			return -1
		}
	}
	return result
}

func xmlUTF8Encode(c int, buf []byte) int {
	if c < 0 {
		return 0
	}
	if c < 0x80 {
		buf[0] = byte(c)
		return 1
	}
	if c < 0x800 {
		buf[0] = byte(c>>6) | utf8Cval2
		buf[1] = byte(c&0x3f) | 0x80
		return 2
	}
	if c < 0x10000 {
		buf[0] = byte(c>>12) | utf8Cval3
		buf[1] = byte((c>>6)&0x3f) | 0x80
		buf[2] = byte(c&0x3f) | 0x80
		return 3
	}
	if c < 0x110000 {
		buf[0] = byte(c>>18) | utf8Cval4
		buf[1] = byte((c>>12)&0x3f) | 0x80
		buf[2] = byte((c>>6)&0x3f) | 0x80
		buf[3] = byte(c&0x3f) | 0x80
		return 4
	}
	return 0
}
