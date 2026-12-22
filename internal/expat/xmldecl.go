// Go translation of CPython 3.15.3 Modules/expat/xmltok.c and xmltok_ns.c
// (XML declaration parsing and initial encoding detection). See COPYING.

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

import "strings"

const (
	unknownEnc  = -1
	iso88591Enc = iota - 1
	usASCIIEnc
	utf8Enc
	utf16Enc
	utf16BEEnc
	utf16LEEnc
	noEnc
)

func getEncodingIndex(name string) int {
	if name == "" {
		return noEnc
	}
	switch strings.ToUpper(name) {
	case "ISO-8859-1":
		return iso88591Enc
	case "US-ASCII":
		return usASCIIEnc
	case "UTF-8":
		return utf8Enc
	case "UTF-16":
		return utf16Enc
	case "UTF-16BE":
		return utf16BEEnc
	case "UTF-16LE":
		return utf16LEEnc
	}
	return unknownEnc
}

func encodingsForNS(ns bool) []*encoding {
	if ns {
		return []*encoding{latin1EncodingNS, asciiEncodingNS, utf8EncodingNS, big2EncodingNS, big2EncodingNS, little2EncodingNS, utf8EncodingNS}
	}
	return []*encoding{latin1Encoding, asciiEncoding, utf8Encoding, big2Encoding, big2Encoding, little2Encoding, utf8Encoding}
}

// initEncoding is xmltok.h's INIT_ENCODING. encPtr points at the parser's
// current encoding, which initScan replaces after auto-detection.
type initEncoding struct {
	index  int
	encPtr **encoding
	ns     bool
}

func xmlInitEncoding(ns bool, encPtr **encoding, name string) (*initEncoding, bool) {
	i := getEncodingIndex(name)
	if i == unknownEnc {
		return nil, false
	}
	p := &initEncoding{index: i, encPtr: encPtr, ns: ns}
	*encPtr = nil // nil means that initScan is still resolving the encoding.
	return p, true
}

// initScan scans through an initEncoding. It is a method rather than a
// separate scanner vtable entry as in C.
func (e *initEncoding) scan(state int, data []byte, ptr, end int) (int, int) {
	encodingTable := encodingsForNS(e.ns)
	if ptr >= end {
		return XML_TOK_NONE, -1
	}
	if ptr+1 == end {
		// Only a single byte available for auto-detection. A document
		// entity must have more than one byte; in an external text entity,
		// UTF-16 needs at least two.
		switch e.index {
		case utf16Enc, utf16LEEnc, utf16BEEnc:
			return XML_TOK_PARTIAL, -1
		}
		switch data[ptr] {
		case 0xfe, 0xff, 0xef:
			if e.index == iso88591Enc && state == XML_CONTENT_STATE {
				break
			}
			fallthrough
		case 0x00, 0x3c:
			return XML_TOK_PARTIAL, -1
		}
	} else {
		switch int(data[ptr])<<8 | int(data[ptr+1]) {
		case 0xfeff:
			if e.index == iso88591Enc && state == XML_CONTENT_STATE {
				break
			}
			*e.encPtr = encodingTable[utf16BEEnc]
			return XML_TOK_BOM, ptr + 2
		case 0x3c00:
			if (e.index == utf16BEEnc || e.index == utf16Enc) && state == XML_CONTENT_STATE {
				break
			}
			*e.encPtr = encodingTable[utf16LEEnc]
			return xmlTok(*e.encPtr, state, data, ptr, end)
		case 0xfffe:
			if e.index == iso88591Enc && state == XML_CONTENT_STATE {
				break
			}
			*e.encPtr = encodingTable[utf16LEEnc]
			return XML_TOK_BOM, ptr + 2
		case 0xefbb:
			// Maybe a UTF-8 BOM (EF BB BF). Do not look for it in an
			// external text entity with ISO-8859-1 or UTF-16 externally
			// specified, where it can be legal data.
			skipBOM := false
			if state == XML_CONTENT_STATE {
				switch e.index {
				case iso88591Enc, utf16BEEnc, utf16LEEnc, utf16Enc:
					skipBOM = true
				}
			}
			if !skipBOM {
				if ptr+2 == end {
					return XML_TOK_PARTIAL, -1
				}
				if data[ptr+2] == 0xbf {
					*e.encPtr = encodingTable[utf8Enc]
					return XML_TOK_BOM, ptr + 3
				}
			}
		default:
			if data[ptr] == 0 {
				if state == XML_CONTENT_STATE && e.index == utf16LEEnc {
					break
				}
				*e.encPtr = encodingTable[utf16BEEnc]
				return xmlTok(*e.encPtr, state, data, ptr, end)
			} else if data[ptr+1] == 0 {
				if state == XML_CONTENT_STATE {
					break
				}
				*e.encPtr = encodingTable[utf16LEEnc]
				return xmlTok(*e.encPtr, state, data, ptr, end)
			}
		}
	}
	*e.encPtr = encodingTable[e.index]
	return xmlTok(*e.encPtr, state, data, ptr, end)
}

func toASCII(enc *encoding, data []byte, ptr, end int) int {
	var buf [1]byte
	_, to, _ := enc.utf8Convert(data, ptr, end, buf[:], 0)
	if to == 0 {
		return -1
	}
	return int(buf[0])
}

func isSpace(c int) bool {
	return c == 0x20 || c == 0x0d || c == 0x0a || c == 0x09
}

// parsePseudoAttribute returns name==-1 when only whitespace remains. next
// is C's nextTokPtr (the character after the closing quote on success, the
// offending character on failure, else the ptr it was given).
func parsePseudoAttribute(enc *encoding, data []byte, ptr, end int) (ok bool, name, nameEnd, val, next int) {
	name, nameEnd, val = -1, -1, -1
	// C's nextTokPtr is the caller's ptr itself, which stays what it was
	// where the function returns without assigning it.
	next = ptr
	if ptr == end {
		return true, name, nameEnd, val, next
	}
	if !isSpace(toASCII(enc, data, ptr, end)) {
		return false, name, nameEnd, val, ptr
	}
	for {
		ptr += enc.minBytesPerChar
		if !isSpace(toASCII(enc, data, ptr, end)) {
			break
		}
	}
	if ptr == end {
		return true, name, nameEnd, val, next
	}
	name = ptr
	for {
		c := toASCII(enc, data, ptr, end)
		if c == -1 {
			return false, name, nameEnd, val, ptr
		}
		if c == '=' {
			nameEnd = ptr
			break
		}
		if isSpace(c) {
			nameEnd = ptr
			for {
				ptr += enc.minBytesPerChar
				c = toASCII(enc, data, ptr, end)
				if !isSpace(c) {
					break
				}
			}
			if c != '=' {
				return false, name, nameEnd, val, ptr
			}
			break
		}
		ptr += enc.minBytesPerChar
	}
	if ptr == name {
		return false, name, nameEnd, val, ptr
	}
	ptr += enc.minBytesPerChar
	c := toASCII(enc, data, ptr, end)
	for isSpace(c) {
		ptr += enc.minBytesPerChar
		c = toASCII(enc, data, ptr, end)
	}
	if c != '"' && c != '\'' {
		return false, name, nameEnd, val, ptr
	}
	open := c
	ptr += enc.minBytesPerChar
	val = ptr
	for ; ; ptr += enc.minBytesPerChar {
		c = toASCII(enc, data, ptr, end)
		if c == open {
			break
		}
		if !('a' <= c && c <= 'z') && !('A' <= c && c <= 'Z') &&
			!('0' <= c && c <= '9') && c != '.' && c != '-' && c != '_' {
			return false, name, nameEnd, val, ptr
		}
	}
	return true, name, nameEnd, val, ptr + enc.minBytesPerChar
}

type encodingFinderFunc func(enc *encoding, data []byte, ptr, end int) *encoding

func findEncoding(ns bool, enc *encoding, data []byte, ptr, end int) *encoding {
	const encodingMax = 128
	buf := make([]byte, encodingMax-1)
	from, to, _ := enc.utf8Convert(data, ptr, end, buf, 0)
	if from != end {
		return nil
	}
	s := string(buf[:to])
	if strings.EqualFold(s, "UTF-16") && enc.minBytesPerChar == 2 {
		return enc
	}
	i := getEncodingIndex(s)
	if i == unknownEnc {
		return nil
	}
	return encodingsForNS(ns)[i]
}

// checkXmlDeclVersionNum checks a version pseudo-attribute value against the
// VersionNum production: "1." followed by one or more digits. val and valEnd
// bound the value itself.
func checkXmlDeclVersionNum(enc *encoding, data []byte, val, valEnd int) bool {
	if valEnd-val < 2*enc.minBytesPerChar ||
		!nameMatchesASCII(enc, data, val, val+2*enc.minBytesPerChar, "1.") {
		return false
	}
	val += 2 * enc.minBytesPerChar
	if val == valEnd {
		return false
	}
	for ; val != valEnd; val += enc.minBytesPerChar {
		c := toASCII(enc, data, val, valEnd)
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// xmlParseXmlDecl is XmlParseXmlDecl. All positions are offsets in data;
// absent positions are -1. standalone is unchanged when the pseudo-attribute
// is absent.
func xmlParseXmlDecl(ns bool, isGeneralTextEntity bool, enc *encoding, data []byte, ptr, end int) (ok bool, badPtr, versionPtr, versionEndPtr, encodingName int, encoding *encoding, standalone int) {
	versionPtr, versionEndPtr, encodingName, badPtr = -1, -1, -1, -1
	standalone = -1
	val := -1
	name := -1
	nameEnd := -1
	ptr += 5 * enc.minBytesPerChar
	end -= 2 * enc.minBytesPerChar
	var next int
	ok, name, nameEnd, val, next = parsePseudoAttribute(enc, data, ptr, end)
	ptr = next
	if !ok || name == -1 {
		return false, ptr, versionPtr, versionEndPtr, encodingName, encoding, standalone
	}
	if !nameMatchesASCII(enc, data, name, nameEnd, "version") {
		if !isGeneralTextEntity {
			return false, name, versionPtr, versionEndPtr, encodingName, encoding, standalone
		}
	} else {
		versionPtr = val
		versionEndPtr = ptr
		// The version number must not be empty; VersionNum requires at
		// least one character.
		if val == ptr-enc.minBytesPerChar {
			return false, val, versionPtr, versionEndPtr, encodingName, encoding, standalone
		}
		// Expat implements XML 1.0 only, so any version outside the
		// "1.0"/"1.x" family is rejected (the Fifth Edition's VersionNum).
		if !checkXmlDeclVersionNum(enc, data, val, ptr-enc.minBytesPerChar) {
			return false, val, versionPtr, versionEndPtr, encodingName, encoding, standalone
		}
		ok, name, nameEnd, val, next = parsePseudoAttribute(enc, data, ptr, end)
		ptr = next
		if !ok {
			return false, ptr, versionPtr, versionEndPtr, encodingName, encoding, standalone
		}
		if name == -1 {
			if isGeneralTextEntity {
				return false, ptr, versionPtr, versionEndPtr, encodingName, encoding, standalone
			}
			return true, -1, versionPtr, versionEndPtr, encodingName, encoding, standalone
		}
	}
	if nameMatchesASCII(enc, data, name, nameEnd, "encoding") {
		c := toASCII(enc, data, val, end)
		if !('a' <= c && c <= 'z') && !('A' <= c && c <= 'Z') {
			return false, val, versionPtr, versionEndPtr, encodingName, encoding, standalone
		}
		encodingName = val
		encoding = findEncoding(ns, enc, data, val, ptr-enc.minBytesPerChar)
		ok, name, nameEnd, val, next = parsePseudoAttribute(enc, data, ptr, end)
		ptr = next
		if !ok {
			return false, ptr, versionPtr, versionEndPtr, encodingName, encoding, standalone
		}
		if name == -1 {
			return true, -1, versionPtr, versionEndPtr, encodingName, encoding, standalone
		}
	}
	if !nameMatchesASCII(enc, data, name, nameEnd, "standalone") || isGeneralTextEntity {
		return false, name, versionPtr, versionEndPtr, encodingName, encoding, standalone
	}
	if nameMatchesASCII(enc, data, val, ptr-enc.minBytesPerChar, "yes") {
		standalone = 1
	} else if nameMatchesASCII(enc, data, val, ptr-enc.minBytesPerChar, "no") {
		standalone = 0
	} else {
		return false, val, versionPtr, versionEndPtr, encodingName, encoding, standalone
	}
	for isSpace(toASCII(enc, data, ptr, end)) {
		ptr += enc.minBytesPerChar
	}
	if ptr != end {
		return false, ptr, versionPtr, versionEndPtr, encodingName, encoding, standalone
	}
	return true, -1, versionPtr, versionEndPtr, encodingName, encoding, standalone
}
