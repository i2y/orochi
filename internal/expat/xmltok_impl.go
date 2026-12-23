// Go translation of CPython 3.15.3 Modules/expat/xmltok_impl.c.
// C pointers into the input are offsets in data; nextTokPtr is the returned
// next offset (-1 when C does not set it). See COPYING.

// The notice of Modules/expat/xmltok_impl.c:
//                             __  __            _
//                          ___\ \/ /_ __   __ _| |_
//                         / _ \\  /| '_ \ / _` | __|
//                        |  __//  \| |_) | (_| | |_
//                         \___/_/\_\ .__/ \__,_|\__|
//                                  |_| XML parser
//
//    Copyright (c) 1997-2000 Thai Open Source Software Center Ltd
//    Copyright (c) 2000      Clark Cooper <coopercc@users.sourceforge.net>
//    Copyright (c) 2002      Fred L. Drake, Jr. <fdrake@users.sourceforge.net>
//    Copyright (c) 2002-2016 Karl Waclawek <karl@waclawek.net>
//    Copyright (c) 2016-2022 Sebastian Pipping <sebastian@pipping.org>
//    Copyright (c) 2017      Rhodri James <rhodri@wildebeest.org.uk>
//    Copyright (c) 2018      Benjamin Peterson <benjamin@python.org>
//    Copyright (c) 2018      Anton Maklakov <antmak.pub@gmail.com>
//    Copyright (c) 2019      David Loffredo <loffredo@steptools.com>
//    Copyright (c) 2020      Boris Kolpackov <boris@codesynthesis.com>
//    Copyright (c) 2022      Martin Ettl <ettl.martin78@googlemail.com>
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

import (
	"bytes"
	"encoding/binary"
	"math/bits"
)

func hasChars(dataLen, ptr, end, count, minbpc int) bool {
	return end-ptr >= count*minbpc
}

func hasChar(enc *encoding, ptr, end int) bool {
	return end-ptr >= enc.minBytesPerChar
}

// invalidLead implements INVALID_LEAD_CASE: result is (advanced pointer,
// token, error position). token is XML_TOK_PARTIAL_CHAR or XML_TOK_INVALID
// when the scan must return; otherwise token is 1 and the pointer advanced.
func invalidLead(enc *encoding, data []byte, ptr, end, n int) (int, int, int) {
	if end-ptr < n {
		return ptr, XML_TOK_PARTIAL_CHAR, -1
	}
	if enc.isInvalidChar(data, ptr, n) {
		return ptr, XML_TOK_INVALID, ptr
	}
	return ptr + n, 1, -1
}

// checkNameLead implements CHECK_NAME_CASE.
func checkNameLead(enc *encoding, data []byte, ptr, end, n int) (int, int, int) {
	if end-ptr < n {
		return ptr, XML_TOK_PARTIAL_CHAR, -1
	}
	if enc.isInvalidChar(data, ptr, n) || !enc.isNameChar(data, ptr, n) {
		return ptr, XML_TOK_INVALID, ptr
	}
	return ptr + n, 1, -1
}

// checkNmstrtLead implements CHECK_NMSTRT_CASE.
func checkNmstrtLead(enc *encoding, data []byte, ptr, end, n int) (int, int, int) {
	if end-ptr < n {
		return ptr, XML_TOK_PARTIAL_CHAR, -1
	}
	if enc.isInvalidChar(data, ptr, n) || !enc.isNmstrtChar(data, ptr, n) {
		return ptr, XML_TOK_INVALID, ptr
	}
	return ptr + n, 1, -1
}

// checkNameCases implements CHECK_NAME_CASES for one byte type. It returns
// the new pointer and whether the case matched and may continue. If tok is
// not 1, the caller returns (tok, errPos).
func checkNameCases(enc *encoding, data []byte, ptr, end int, bt byteType) (int, int, int, bool) {
	switch bt {
	case BT_NONASCII:
		if !enc.isNameCharMinBPC(data, ptr) {
			return ptr, XML_TOK_INVALID, ptr, true
		}
		return ptr + enc.minBytesPerChar, 1, -1, true
	case BT_NMSTRT, BT_HEX, BT_DIGIT, BT_NAME, BT_MINUS:
		return ptr + enc.minBytesPerChar, 1, -1, true
	case BT_LEAD2:
		p, tok, err := checkNameLead(enc, data, ptr, end, 2)
		return p, tok, err, true
	case BT_LEAD3:
		p, tok, err := checkNameLead(enc, data, ptr, end, 3)
		return p, tok, err, true
	case BT_LEAD4:
		p, tok, err := checkNameLead(enc, data, ptr, end, 4)
		return p, tok, err, true
	}
	return ptr, 0, -1, false
}

func checkNmstrtCases(enc *encoding, data []byte, ptr, end int, bt byteType) (int, int, int, bool) {
	switch bt {
	case BT_NONASCII:
		if !enc.isNmstrtCharMinBPC(data, ptr) {
			return ptr, XML_TOK_INVALID, ptr, true
		}
		return ptr + enc.minBytesPerChar, 1, -1, true
	case BT_NMSTRT, BT_HEX:
		return ptr + enc.minBytesPerChar, 1, -1, true
	case BT_LEAD2:
		p, tok, err := checkNmstrtLead(enc, data, ptr, end, 2)
		return p, tok, err, true
	case BT_LEAD3:
		p, tok, err := checkNmstrtLead(enc, data, ptr, end, 3)
		return p, tok, err, true
	case BT_LEAD4:
		p, tok, err := checkNmstrtLead(enc, data, ptr, end, 4)
		return p, tok, err, true
	}
	return ptr, 0, -1, false
}

func invalidCases(enc *encoding, data []byte, ptr, end int, bt byteType) (int, int, int, bool) {
	switch bt {
	case BT_LEAD2:
		p, tok, err := invalidLead(enc, data, ptr, end, 2)
		return p, tok, err, true
	case BT_LEAD3:
		p, tok, err := invalidLead(enc, data, ptr, end, 3)
		return p, tok, err, true
	case BT_LEAD4:
		p, tok, err := invalidLead(enc, data, ptr, end, 4)
		return p, tok, err, true
	case BT_NONXML, BT_MALFORM, BT_TRAIL:
		return ptr, XML_TOK_INVALID, ptr, true
	}
	return ptr, 0, -1, false
}

// scanComment; ptr points to the character following "<!-".
func scanComment(enc *encoding, data []byte, ptr, end int) (int, int) {
	if hasChar(enc, ptr, end) {
		if !enc.charMatches(data, ptr, '-') {
			return XML_TOK_INVALID, ptr
		}
		ptr += enc.minBytesPerChar
		for hasChar(enc, ptr, end) {
			bt := enc.byteTypeAt(data, ptr)
			if np, tok, err, ok := invalidCases(enc, data, ptr, end, bt); ok {
				if tok != 1 {
					return tok, err
				}
				ptr = np
				continue
			}
			switch bt {
			case BT_MINUS:
				ptr += enc.minBytesPerChar
				if !hasChar(enc, ptr, end) {
					return XML_TOK_PARTIAL, -1
				}
				if enc.charMatches(data, ptr, '-') {
					ptr += enc.minBytesPerChar
					if !hasChar(enc, ptr, end) {
						return XML_TOK_PARTIAL, -1
					}
					if !enc.charMatches(data, ptr, '>') {
						return XML_TOK_INVALID, ptr
					}
					return XML_TOK_COMMENT, ptr + enc.minBytesPerChar
				}
			default:
				ptr += enc.minBytesPerChar
			}
		}
	}
	return XML_TOK_PARTIAL, -1
}

// scanDecl; ptr points to the character following "<!".
func scanDecl(enc *encoding, data []byte, ptr, end int) (int, int) {
	if !hasChar(enc, ptr, end) {
		return XML_TOK_PARTIAL, -1
	}
	switch enc.byteTypeAt(data, ptr) {
	case BT_MINUS:
		return scanComment(enc, data, ptr+enc.minBytesPerChar, end)
	case BT_LSQB:
		return XML_TOK_COND_SECT_OPEN, ptr + enc.minBytesPerChar
	case BT_NMSTRT, BT_HEX:
		ptr += enc.minBytesPerChar
	default:
		return XML_TOK_INVALID, ptr
	}
	for hasChar(enc, ptr, end) {
		switch enc.byteTypeAt(data, ptr) {
		case BT_PERCNT:
			if end-ptr < 2*enc.minBytesPerChar {
				return XML_TOK_PARTIAL, -1
			}
			switch enc.byteTypeAt(data, ptr+enc.minBytesPerChar) {
			case BT_S, BT_CR, BT_LF, BT_PERCNT:
				return XML_TOK_INVALID, ptr
			}
			return XML_TOK_DECL_OPEN, ptr
		case BT_S, BT_CR, BT_LF:
			return XML_TOK_DECL_OPEN, ptr
		case BT_NMSTRT, BT_HEX:
			ptr += enc.minBytesPerChar
		default:
			return XML_TOK_INVALID, ptr
		}
	}
	return XML_TOK_PARTIAL, -1
}

func checkPiTarget(enc *encoding, data []byte, ptr, end int) (bool, int) {
	upper := false
	tok := XML_TOK_PI
	if end-ptr != enc.minBytesPerChar*3 {
		return true, tok
	}
	switch enc.byteToASCII(data, ptr) {
	case 'x':
	case 'X':
		upper = true
	default:
		return true, tok
	}
	ptr += enc.minBytesPerChar
	switch enc.byteToASCII(data, ptr) {
	case 'm':
	case 'M':
		upper = true
	default:
		return true, tok
	}
	ptr += enc.minBytesPerChar
	switch enc.byteToASCII(data, ptr) {
	case 'l':
	case 'L':
		upper = true
	default:
		return true, tok
	}
	if upper {
		return false, tok
	}
	return true, XML_TOK_XML_DECL
}

// scanPi; ptr points to the character following "<?".
func scanPi(enc *encoding, data []byte, ptr, end int) (int, int) {
	tok := XML_TOK_PI
	target := ptr
	if !hasChar(enc, ptr, end) {
		return XML_TOK_PARTIAL, -1
	}
	if np, t, err, ok := checkNmstrtCases(enc, data, ptr, end, enc.byteTypeAt(data, ptr)); ok {
		if t != 1 {
			return t, err
		}
		ptr = np
	} else {
		return XML_TOK_INVALID, ptr
	}
	for hasChar(enc, ptr, end) {
		bt := enc.byteTypeAt(data, ptr)
		if np, t, err, ok := checkNameCases(enc, data, ptr, end, bt); ok {
			if t != 1 {
				return t, err
			}
			ptr = np
			continue
		}
		switch bt {
		case BT_S, BT_CR, BT_LF:
			var ok bool
			ok, tok = checkPiTarget(enc, data, target, ptr)
			if !ok {
				return XML_TOK_INVALID, ptr
			}
			ptr += enc.minBytesPerChar
			for hasChar(enc, ptr, end) {
				bt = enc.byteTypeAt(data, ptr)
				if np, t, err, ok := invalidCases(enc, data, ptr, end, bt); ok {
					if t != 1 {
						return t, err
					}
					ptr = np
					continue
				}
				switch bt {
				case BT_QUEST:
					ptr += enc.minBytesPerChar
					if !hasChar(enc, ptr, end) {
						return XML_TOK_PARTIAL, -1
					}
					if enc.charMatches(data, ptr, '>') {
						return tok, ptr + enc.minBytesPerChar
					}
				default:
					ptr += enc.minBytesPerChar
				}
			}
			return XML_TOK_PARTIAL, -1
		case BT_QUEST:
			var ok bool
			ok, tok = checkPiTarget(enc, data, target, ptr)
			if !ok {
				return XML_TOK_INVALID, ptr
			}
			ptr += enc.minBytesPerChar
			if !hasChar(enc, ptr, end) {
				return XML_TOK_PARTIAL, -1
			}
			if enc.charMatches(data, ptr, '>') {
				return tok, ptr + enc.minBytesPerChar
			}
			return XML_TOK_INVALID, ptr
		default:
			return XML_TOK_INVALID, ptr
		}
	}
	return XML_TOK_PARTIAL, -1
}

// scanCdataSection; ptr points to the character following "<![" in C's
// caller (the CDATA test starts there).
func scanCdataSection(enc *encoding, data []byte, ptr, end int) (int, int) {
	const cdata = "CDATA["
	if end-ptr < 6*enc.minBytesPerChar {
		return XML_TOK_PARTIAL, -1
	}
	for i := 0; i < 6; i++ {
		if !enc.charMatches(data, ptr, cdata[i]) {
			return XML_TOK_INVALID, ptr
		}
		ptr += enc.minBytesPerChar
	}
	return XML_TOK_CDATA_SECT_OPEN, ptr
}

func cdataSectionTok(enc *encoding, data []byte, ptr, end int) (int, int) {
	if ptr >= end {
		return XML_TOK_NONE, -1
	}
	if enc.minBytesPerChar > 1 {
		n := end - ptr
		if n&(enc.minBytesPerChar-1) != 0 {
			n &^= enc.minBytesPerChar - 1
			if n == 0 {
				return XML_TOK_PARTIAL, -1
			}
			end = ptr + n
		}
	}

initial:
	switch enc.byteTypeAt(data, ptr) {
	case BT_RSQB:
		ptr += enc.minBytesPerChar
		if !hasChar(enc, ptr, end) {
			return XML_TOK_PARTIAL, -1
		}
		if !enc.charMatches(data, ptr, ']') {
			break initial
		}
		ptr += enc.minBytesPerChar
		if !hasChar(enc, ptr, end) {
			return XML_TOK_PARTIAL, -1
		}
		if !enc.charMatches(data, ptr, '>') {
			ptr -= enc.minBytesPerChar
			break initial
		}
		return XML_TOK_CDATA_SECT_CLOSE, ptr + enc.minBytesPerChar
	case BT_CR:
		ptr += enc.minBytesPerChar
		if !hasChar(enc, ptr, end) {
			return XML_TOK_PARTIAL, -1
		}
		if enc.byteTypeAt(data, ptr) == BT_LF {
			ptr += enc.minBytesPerChar
		}
		return XML_TOK_DATA_NEWLINE, ptr
	case BT_LF:
		return XML_TOK_DATA_NEWLINE, ptr + enc.minBytesPerChar
	case BT_LEAD2, BT_LEAD3, BT_LEAD4, BT_NONXML, BT_MALFORM, BT_TRAIL:
		np, tok, err, _ := invalidCases(enc, data, ptr, end, enc.byteTypeAt(data, ptr))
		if tok != 1 {
			return tok, err
		}
		ptr = np
	default:
		ptr += enc.minBytesPerChar
	}

	for hasChar(enc, ptr, end) {
		bt := enc.byteTypeAt(data, ptr)
		switch bt {
		case BT_LEAD2, BT_LEAD3, BT_LEAD4:
			n := int(bt - BT_LEAD2 + 2)
			if end-ptr < n || enc.isInvalidChar(data, ptr, n) {
				return XML_TOK_DATA_CHARS, ptr
			}
			ptr += n
		case BT_NONXML, BT_MALFORM, BT_TRAIL, BT_CR, BT_LF, BT_RSQB:
			return XML_TOK_DATA_CHARS, ptr
		default:
			ptr += enc.minBytesPerChar
		}
	}
	return XML_TOK_DATA_CHARS, ptr
}

// scanEndTag; ptr points to the character following "</".
func scanEndTag(enc *encoding, data []byte, ptr, end int) (int, int) {
	if !hasChar(enc, ptr, end) {
		return XML_TOK_PARTIAL, -1
	}
	if np, tok, err, ok := checkNmstrtCases(enc, data, ptr, end, enc.byteTypeAt(data, ptr)); ok {
		if tok != 1 {
			return tok, err
		}
		ptr = np
	} else {
		return XML_TOK_INVALID, ptr
	}
	for ptr = enc.skip(data, ptr, end, nameTypes); hasChar(enc, ptr, end); {
		bt := enc.byteTypeAt(data, ptr)
		if np, tok, err, ok := checkNameCases(enc, data, ptr, end, bt); ok {
			if tok != 1 {
				return tok, err
			}
			ptr = np
			continue
		}
		switch bt {
		case BT_S, BT_CR, BT_LF:
			for ptr += enc.minBytesPerChar; hasChar(enc, ptr, end); ptr += enc.minBytesPerChar {
				switch enc.byteTypeAt(data, ptr) {
				case BT_S, BT_CR, BT_LF:
				case BT_GT:
					return XML_TOK_END_TAG, ptr + enc.minBytesPerChar
				default:
					return XML_TOK_INVALID, ptr
				}
			}
			return XML_TOK_PARTIAL, -1
		case BT_COLON:
			// No need to check qname syntax here, since an end-tag must
			// match exactly.
			ptr += enc.minBytesPerChar
		case BT_GT:
			return XML_TOK_END_TAG, ptr + enc.minBytesPerChar
		default:
			return XML_TOK_INVALID, ptr
		}
	}
	return XML_TOK_PARTIAL, -1
}

// scanHexCharRef; ptr points to the character following "&#x".
func scanHexCharRef(enc *encoding, data []byte, ptr, end int) (int, int) {
	if hasChar(enc, ptr, end) {
		switch enc.byteTypeAt(data, ptr) {
		case BT_DIGIT, BT_HEX:
		default:
			return XML_TOK_INVALID, ptr
		}
		for ptr += enc.minBytesPerChar; hasChar(enc, ptr, end); ptr += enc.minBytesPerChar {
			switch enc.byteTypeAt(data, ptr) {
			case BT_DIGIT, BT_HEX:
			case BT_SEMI:
				return XML_TOK_CHAR_REF, ptr + enc.minBytesPerChar
			default:
				return XML_TOK_INVALID, ptr
			}
		}
	}
	return XML_TOK_PARTIAL, -1
}

// scanCharRef; ptr points to the character following "&#".
func scanCharRef(enc *encoding, data []byte, ptr, end int) (int, int) {
	if hasChar(enc, ptr, end) {
		if enc.charMatches(data, ptr, 'x') {
			return scanHexCharRef(enc, data, ptr+enc.minBytesPerChar, end)
		}
		switch enc.byteTypeAt(data, ptr) {
		case BT_DIGIT:
		default:
			return XML_TOK_INVALID, ptr
		}
		for ptr += enc.minBytesPerChar; hasChar(enc, ptr, end); ptr += enc.minBytesPerChar {
			switch enc.byteTypeAt(data, ptr) {
			case BT_DIGIT:
			case BT_SEMI:
				return XML_TOK_CHAR_REF, ptr + enc.minBytesPerChar
			default:
				return XML_TOK_INVALID, ptr
			}
		}
	}
	return XML_TOK_PARTIAL, -1
}

// scanRef; ptr points to the character following "&".
func scanRef(enc *encoding, data []byte, ptr, end int) (int, int) {
	if !hasChar(enc, ptr, end) {
		return XML_TOK_PARTIAL, -1
	}
	bt := enc.byteTypeAt(data, ptr)
	if bt == BT_NUM {
		return scanCharRef(enc, data, ptr+enc.minBytesPerChar, end)
	}
	if np, tok, err, ok := checkNmstrtCases(enc, data, ptr, end, bt); ok {
		if tok != 1 {
			return tok, err
		}
		ptr = np
	} else {
		return XML_TOK_INVALID, ptr
	}
	for hasChar(enc, ptr, end) {
		bt = enc.byteTypeAt(data, ptr)
		if np, tok, err, ok := checkNameCases(enc, data, ptr, end, bt); ok {
			if tok != 1 {
				return tok, err
			}
			ptr = np
			continue
		}
		if bt == BT_SEMI {
			return XML_TOK_ENTITY_REF, ptr + enc.minBytesPerChar
		}
		return XML_TOK_INVALID, ptr
	}
	return XML_TOK_PARTIAL, -1
}

// scanAtts; ptr points to the character following the first character of
// an attribute name.
func scanAtts(enc *encoding, data []byte, ptr, end int) (int, int) {
	hadColon := false
	for hasChar(enc, ptr, end) {
		if ptr = enc.skip(data, ptr, end, nameTypes); !hasChar(enc, ptr, end) {
			break
		}
		bt := enc.byteTypeAt(data, ptr)
		if np, tok, err, ok := checkNameCases(enc, data, ptr, end, bt); ok {
			if tok != 1 {
				return tok, err
			}
			ptr = np
			continue
		}

		equalCase := false
		switch bt {
		case BT_COLON:
			if hadColon {
				return XML_TOK_INVALID, ptr
			}
			hadColon = true
			ptr += enc.minBytesPerChar
			if !hasChar(enc, ptr, end) {
				return XML_TOK_PARTIAL, -1
			}
			if np, tok, err, ok := checkNmstrtCases(enc, data, ptr, end, enc.byteTypeAt(data, ptr)); ok {
				if tok != 1 {
					return tok, err
				}
				ptr = np
			} else {
				return XML_TOK_INVALID, ptr
			}
			continue
		case BT_S, BT_CR, BT_LF:
			for {
				ptr += enc.minBytesPerChar
				if !hasChar(enc, ptr, end) {
					return XML_TOK_PARTIAL, -1
				}
				t := enc.byteTypeAt(data, ptr)
				if t == BT_EQUALS {
					break
				}
				switch t {
				case BT_S, BT_LF, BT_CR:
				default:
					return XML_TOK_INVALID, ptr
				}
			}
			equalCase = true
		case BT_EQUALS:
			equalCase = true
		default:
			return XML_TOK_INVALID, ptr
		}

		if equalCase {
			hadColon = false
			var open byteType
			for {
				ptr += enc.minBytesPerChar
				if !hasChar(enc, ptr, end) {
					return XML_TOK_PARTIAL, -1
				}
				open = enc.byteTypeAt(data, ptr)
				if open == BT_QUOT || open == BT_APOS {
					break
				}
				switch open {
				case BT_S, BT_LF, BT_CR:
				default:
					return XML_TOK_INVALID, ptr
				}
			}
			ptr += enc.minBytesPerChar

			// In the attribute value.
			for {
				ptr = enc.skip(data, ptr, end, plainValueTypes)
				if !hasChar(enc, ptr, end) {
					return XML_TOK_PARTIAL, -1
				}
				t := enc.byteTypeAt(data, ptr)
				if t == open {
					break
				}
				if np, tok, err, ok := invalidCases(enc, data, ptr, end, t); ok {
					if tok != 1 {
						return tok, err
					}
					ptr = np
					continue
				}
				switch t {
				case BT_AMP:
					tok, np := scanRef(enc, data, ptr+enc.minBytesPerChar, end)
					ptr = np
					if tok <= 0 {
						if tok == XML_TOK_INVALID {
							return tok, ptr
						}
						return tok, -1
					}
					ptr = np
				case BT_LT:
					return XML_TOK_INVALID, ptr
				default:
					ptr += enc.minBytesPerChar
				}
			}
			ptr += enc.minBytesPerChar
			if !hasChar(enc, ptr, end) {
				return XML_TOK_PARTIAL, -1
			}

			bt = enc.byteTypeAt(data, ptr)
			immediate := false
			switch bt {
			case BT_S, BT_CR, BT_LF:
			case BT_SOL, BT_GT:
				immediate = true
			default:
				return XML_TOK_INVALID, ptr
			}

			if immediate {
				if bt == BT_GT {
					return XML_TOK_START_TAG_WITH_ATTS, ptr + enc.minBytesPerChar
				}
				ptr += enc.minBytesPerChar
				if !hasChar(enc, ptr, end) {
					return XML_TOK_PARTIAL, -1
				}
				if !enc.charMatches(data, ptr, '>') {
					return XML_TOK_INVALID, ptr
				}
				return XML_TOK_EMPTY_ELEMENT_WITH_ATTS, ptr + enc.minBytesPerChar
			}

			// The byte at ptr is the first whitespace after the closing
			// quote. Skip it and look for another attribute or the tag end.
			nextAttribute := false
			for {
				ptr += enc.minBytesPerChar
				if !hasChar(enc, ptr, end) {
					return XML_TOK_PARTIAL, -1
				}
				bt = enc.byteTypeAt(data, ptr)
				if np, tok, err, ok := checkNmstrtCases(enc, data, ptr, end, bt); ok {
					if tok != 1 {
						return tok, err
					}
					ptr = np
					nextAttribute = true
					break
				}
				switch bt {
				case BT_S, BT_CR, BT_LF:
					continue
				case BT_GT:
					return XML_TOK_START_TAG_WITH_ATTS, ptr + enc.minBytesPerChar
				case BT_SOL:
					ptr += enc.minBytesPerChar
					if !hasChar(enc, ptr, end) {
						return XML_TOK_PARTIAL, -1
					}
					if !enc.charMatches(data, ptr, '>') {
						return XML_TOK_INVALID, ptr
					}
					return XML_TOK_EMPTY_ELEMENT_WITH_ATTS, ptr + enc.minBytesPerChar
				default:
					return XML_TOK_INVALID, ptr
				}
			}
			if nextAttribute {
				continue
			}
		}
	}
	return XML_TOK_PARTIAL, -1
}

// scanLt; ptr points to the character following "<".
func scanLt(enc *encoding, data []byte, ptr, end int) (int, int) {
	if !hasChar(enc, ptr, end) {
		return XML_TOK_PARTIAL, -1
	}
	bt := enc.byteTypeAt(data, ptr)
	if np, tok, err, ok := checkNmstrtCases(enc, data, ptr, end, bt); ok {
		if tok != 1 {
			return tok, err
		}
		ptr = np
	} else {
		switch bt {
		case BT_EXCL:
			ptr += enc.minBytesPerChar
			if !hasChar(enc, ptr, end) {
				return XML_TOK_PARTIAL, -1
			}
			switch enc.byteTypeAt(data, ptr) {
			case BT_MINUS:
				return scanComment(enc, data, ptr+enc.minBytesPerChar, end)
			case BT_LSQB:
				return scanCdataSection(enc, data, ptr+enc.minBytesPerChar, end)
			}
			return XML_TOK_INVALID, ptr
		case BT_QUEST:
			return scanPi(enc, data, ptr+enc.minBytesPerChar, end)
		case BT_SOL:
			return scanEndTag(enc, data, ptr+enc.minBytesPerChar, end)
		default:
			return XML_TOK_INVALID, ptr
		}
	}

	hadColon := false
	// We have a start-tag.
	for hasChar(enc, ptr, end) {
		if ptr = enc.skip(data, ptr, end, nameTypes); !hasChar(enc, ptr, end) {
			break
		}
		bt = enc.byteTypeAt(data, ptr)
		if np, tok, err, ok := checkNameCases(enc, data, ptr, end, bt); ok {
			if tok != 1 {
				return tok, err
			}
			ptr = np
			continue
		}
		switch bt {
		case BT_COLON:
			if hadColon {
				return XML_TOK_INVALID, ptr
			}
			hadColon = true
			ptr += enc.minBytesPerChar
			if !hasChar(enc, ptr, end) {
				return XML_TOK_PARTIAL, -1
			}
			if np, tok, err, ok := checkNmstrtCases(enc, data, ptr, end, enc.byteTypeAt(data, ptr)); ok {
				if tok != 1 {
					return tok, err
				}
				ptr = np
			} else {
				return XML_TOK_INVALID, ptr
			}
		case BT_S, BT_CR, BT_LF:
			ptr += enc.minBytesPerChar
			for hasChar(enc, ptr, end) {
				bt = enc.byteTypeAt(data, ptr)
				if np, tok, err, ok := checkNmstrtCases(enc, data, ptr, end, bt); ok {
					if tok != 1 {
						return tok, err
					}
					ptr = np
					return scanAtts(enc, data, ptr, end)
				}
				switch bt {
				case BT_GT:
					return XML_TOK_START_TAG_NO_ATTS, ptr + enc.minBytesPerChar
				case BT_SOL:
					ptr += enc.minBytesPerChar
					if !hasChar(enc, ptr, end) {
						return XML_TOK_PARTIAL, -1
					}
					if !enc.charMatches(data, ptr, '>') {
						return XML_TOK_INVALID, ptr
					}
					return XML_TOK_EMPTY_ELEMENT_NO_ATTS, ptr + enc.minBytesPerChar
				case BT_S, BT_CR, BT_LF:
					ptr += enc.minBytesPerChar
					continue
				default:
					return XML_TOK_INVALID, ptr
				}
			}
			return XML_TOK_PARTIAL, -1
		case BT_GT:
			return XML_TOK_START_TAG_NO_ATTS, ptr + enc.minBytesPerChar
		case BT_SOL:
			ptr += enc.minBytesPerChar
			if !hasChar(enc, ptr, end) {
				return XML_TOK_PARTIAL, -1
			}
			if !enc.charMatches(data, ptr, '>') {
				return XML_TOK_INVALID, ptr
			}
			return XML_TOK_EMPTY_ELEMENT_NO_ATTS, ptr + enc.minBytesPerChar
		default:
			return XML_TOK_INVALID, ptr
		}
	}
	return XML_TOK_PARTIAL, -1
}

func contentTok(enc *encoding, data []byte, ptr, end int) (int, int) {
	if ptr >= end {
		return XML_TOK_NONE, -1
	}
	if enc.minBytesPerChar > 1 {
		n := end - ptr
		if n&(enc.minBytesPerChar-1) != 0 {
			n &^= enc.minBytesPerChar - 1
			if n == 0 {
				return XML_TOK_PARTIAL, -1
			}
			end = ptr + n
		}
	}

initial:
	switch enc.byteTypeAt(data, ptr) {
	case BT_LT:
		return scanLt(enc, data, ptr+enc.minBytesPerChar, end)
	case BT_AMP:
		return scanRef(enc, data, ptr+enc.minBytesPerChar, end)
	case BT_CR:
		ptr += enc.minBytesPerChar
		if !hasChar(enc, ptr, end) {
			return XML_TOK_TRAILING_CR, -1
		}
		if enc.byteTypeAt(data, ptr) == BT_LF {
			ptr += enc.minBytesPerChar
		}
		return XML_TOK_DATA_NEWLINE, ptr
	case BT_LF:
		return XML_TOK_DATA_NEWLINE, ptr + enc.minBytesPerChar
	case BT_RSQB:
		ptr += enc.minBytesPerChar
		if !hasChar(enc, ptr, end) {
			return XML_TOK_TRAILING_RSQB, -1
		}
		if !enc.charMatches(data, ptr, ']') {
			break initial
		}
		ptr += enc.minBytesPerChar
		if !hasChar(enc, ptr, end) {
			return XML_TOK_TRAILING_RSQB, -1
		}
		if !enc.charMatches(data, ptr, '>') {
			ptr -= enc.minBytesPerChar
			break initial
		}
		return XML_TOK_INVALID, ptr
	case BT_LEAD2, BT_LEAD3, BT_LEAD4, BT_NONXML, BT_MALFORM, BT_TRAIL:
		np, tok, err, _ := invalidCases(enc, data, ptr, end, enc.byteTypeAt(data, ptr))
		if tok != 1 {
			return tok, err
		}
		ptr = np
	default:
		ptr += enc.minBytesPerChar
	}

	for hasChar(enc, ptr, end) {
		if ptr = enc.skip(data, ptr, end, plainTypes); !hasChar(enc, ptr, end) {
			break
		}
		bt := enc.byteTypeAt(data, ptr)
		switch bt {
		case BT_LEAD2, BT_LEAD3, BT_LEAD4:
			n := int(bt - BT_LEAD2 + 2)
			if end-ptr < n || enc.isInvalidChar(data, ptr, n) {
				return XML_TOK_DATA_CHARS, ptr
			}
			ptr += n
		case BT_RSQB:
			if end-ptr >= 2*enc.minBytesPerChar {
				if !enc.charMatches(data, ptr+enc.minBytesPerChar, ']') {
					ptr += enc.minBytesPerChar
					continue
				}
				if end-ptr >= 3*enc.minBytesPerChar {
					if !enc.charMatches(data, ptr+2*enc.minBytesPerChar, '>') {
						ptr += enc.minBytesPerChar
						continue
					}
					return XML_TOK_INVALID, ptr + 2*enc.minBytesPerChar
				}
			}
			return XML_TOK_DATA_CHARS, ptr
		case BT_AMP, BT_LT, BT_NONXML, BT_MALFORM, BT_TRAIL, BT_CR, BT_LF:
			return XML_TOK_DATA_CHARS, ptr
		default:
			ptr += enc.minBytesPerChar
		}
	}
	return XML_TOK_DATA_CHARS, ptr
}

// scanPercent; ptr points to the character following "%".
func scanPercent(enc *encoding, data []byte, ptr, end int) (int, int) {
	if !hasChar(enc, ptr, end) {
		return XML_TOK_PARTIAL, -1
	}
	if np, tok, err, ok := checkNmstrtCases(enc, data, ptr, end, enc.byteTypeAt(data, ptr)); ok {
		if tok != 1 {
			return tok, err
		}
		ptr = np
	} else {
		switch enc.byteTypeAt(data, ptr) {
		case BT_S, BT_LF, BT_CR, BT_PERCNT:
			return XML_TOK_PERCENT, ptr
		default:
			return XML_TOK_INVALID, ptr
		}
	}
	for hasChar(enc, ptr, end) {
		bt := enc.byteTypeAt(data, ptr)
		if np, tok, err, ok := checkNameCases(enc, data, ptr, end, bt); ok {
			if tok != 1 {
				return tok, err
			}
			ptr = np
			continue
		}
		if bt == BT_SEMI {
			return XML_TOK_PARAM_ENTITY_REF, ptr + enc.minBytesPerChar
		}
		return XML_TOK_INVALID, ptr
	}
	return XML_TOK_PARTIAL, -1
}

func scanPoundName(enc *encoding, data []byte, ptr, end int) (int, int) {
	if !hasChar(enc, ptr, end) {
		return XML_TOK_PARTIAL, -1
	}
	if np, tok, err, ok := checkNmstrtCases(enc, data, ptr, end, enc.byteTypeAt(data, ptr)); ok {
		if tok != 1 {
			return tok, err
		}
		ptr = np
	} else {
		return XML_TOK_INVALID, ptr
	}
	for hasChar(enc, ptr, end) {
		bt := enc.byteTypeAt(data, ptr)
		if np, tok, err, ok := checkNameCases(enc, data, ptr, end, bt); ok {
			if tok != 1 {
				return tok, err
			}
			ptr = np
			continue
		}
		switch bt {
		case BT_CR, BT_LF, BT_S, BT_RPAR, BT_GT, BT_PERCNT, BT_VERBAR:
			return XML_TOK_POUND_NAME, ptr
		default:
			return XML_TOK_INVALID, ptr
		}
	}
	return -XML_TOK_POUND_NAME, -1
}

func scanLit(open byteType, enc *encoding, data []byte, ptr, end int) (int, int) {
	for hasChar(enc, ptr, end) {
		t := enc.byteTypeAt(data, ptr)
		if np, tok, err, ok := invalidCases(enc, data, ptr, end, t); ok {
			if tok != 1 {
				return tok, err
			}
			ptr = np
			continue
		}
		switch t {
		case BT_QUOT, BT_APOS:
			ptr += enc.minBytesPerChar
			if t != open {
				continue
			}
			if !hasChar(enc, ptr, end) {
				return -XML_TOK_LITERAL, -1
			}
			switch enc.byteTypeAt(data, ptr) {
			case BT_S, BT_CR, BT_LF, BT_GT, BT_PERCNT, BT_LSQB:
				return XML_TOK_LITERAL, ptr
			default:
				return XML_TOK_INVALID, ptr
			}
		default:
			ptr += enc.minBytesPerChar
		}
	}
	return XML_TOK_PARTIAL, -1
}

func prologTok(enc *encoding, data []byte, ptr, end int) (int, int) {
	var tok int
	if ptr >= end {
		return XML_TOK_NONE, -1
	}
	if enc.minBytesPerChar > 1 {
		n := end - ptr
		if n&(enc.minBytesPerChar-1) != 0 {
			n &^= enc.minBytesPerChar - 1
			if n == 0 {
				return XML_TOK_PARTIAL, -1
			}
			end = ptr + n
		}
	}

	bt := enc.byteTypeAt(data, ptr)
	switch bt {
	case BT_QUOT:
		return scanLit(BT_QUOT, enc, data, ptr+enc.minBytesPerChar, end)
	case BT_APOS:
		return scanLit(BT_APOS, enc, data, ptr+enc.minBytesPerChar, end)
	case BT_LT:
		ptr += enc.minBytesPerChar
		if !hasChar(enc, ptr, end) {
			return XML_TOK_PARTIAL, -1
		}
		switch enc.byteTypeAt(data, ptr) {
		case BT_EXCL:
			return scanDecl(enc, data, ptr+enc.minBytesPerChar, end)
		case BT_QUEST:
			return scanPi(enc, data, ptr+enc.minBytesPerChar, end)
		case BT_NMSTRT, BT_HEX, BT_NONASCII, BT_LEAD2, BT_LEAD3, BT_LEAD4:
			return XML_TOK_INSTANCE_START, ptr - enc.minBytesPerChar
		}
		return XML_TOK_INVALID, ptr
	case BT_CR:
		if ptr+enc.minBytesPerChar == end {
			return -XML_TOK_PROLOG_S, end
		}
		fallthrough
	case BT_S, BT_LF:
		for {
			ptr += enc.minBytesPerChar
			if !hasChar(enc, ptr, end) {
				break
			}
			switch enc.byteTypeAt(data, ptr) {
			case BT_S, BT_LF:
			case BT_CR:
				if ptr+enc.minBytesPerChar != end {
					continue
				}
				return XML_TOK_PROLOG_S, ptr
			default:
				return XML_TOK_PROLOG_S, ptr
			}
		}
		return XML_TOK_PROLOG_S, ptr
	case BT_PERCNT:
		return scanPercent(enc, data, ptr+enc.minBytesPerChar, end)
	case BT_COMMA:
		return XML_TOK_COMMA, ptr + enc.minBytesPerChar
	case BT_LSQB:
		return XML_TOK_OPEN_BRACKET, ptr + enc.minBytesPerChar
	case BT_RSQB:
		ptr += enc.minBytesPerChar
		if !hasChar(enc, ptr, end) {
			return -XML_TOK_CLOSE_BRACKET, -1
		}
		if enc.charMatches(data, ptr, ']') {
			if end-ptr < 2*enc.minBytesPerChar {
				return XML_TOK_PARTIAL, -1
			}
			if enc.charMatches(data, ptr+enc.minBytesPerChar, '>') {
				return XML_TOK_COND_SECT_CLOSE, ptr + 2*enc.minBytesPerChar
			}
		}
		return XML_TOK_CLOSE_BRACKET, ptr
	case BT_LPAR:
		return XML_TOK_OPEN_PAREN, ptr + enc.minBytesPerChar
	case BT_RPAR:
		ptr += enc.minBytesPerChar
		if !hasChar(enc, ptr, end) {
			return -XML_TOK_CLOSE_PAREN, -1
		}
		switch enc.byteTypeAt(data, ptr) {
		case BT_AST:
			return XML_TOK_CLOSE_PAREN_ASTERISK, ptr + enc.minBytesPerChar
		case BT_QUEST:
			return XML_TOK_CLOSE_PAREN_QUESTION, ptr + enc.minBytesPerChar
		case BT_PLUS:
			return XML_TOK_CLOSE_PAREN_PLUS, ptr + enc.minBytesPerChar
		case BT_CR, BT_LF, BT_S, BT_GT, BT_COMMA, BT_VERBAR, BT_RPAR:
			return XML_TOK_CLOSE_PAREN, ptr
		}
		return XML_TOK_INVALID, ptr
	case BT_VERBAR:
		return XML_TOK_OR, ptr + enc.minBytesPerChar
	case BT_GT:
		return XML_TOK_DECL_CLOSE, ptr + enc.minBytesPerChar
	case BT_NUM:
		return scanPoundName(enc, data, ptr+enc.minBytesPerChar, end)
	case BT_LEAD2, BT_LEAD3, BT_LEAD4:
		n := int(bt - BT_LEAD2 + 2)
		if end-ptr < n {
			return XML_TOK_PARTIAL_CHAR, -1
		}
		if enc.isInvalidChar(data, ptr, n) {
			return XML_TOK_INVALID, ptr
		}
		if enc.isNmstrtChar(data, ptr, n) {
			ptr += n
			tok = XML_TOK_NAME
		} else if enc.isNameChar(data, ptr, n) {
			ptr += n
			tok = XML_TOK_NMTOKEN
		} else {
			return XML_TOK_INVALID, ptr
		}
	case BT_NMSTRT, BT_HEX:
		tok = XML_TOK_NAME
		ptr += enc.minBytesPerChar
	case BT_DIGIT, BT_NAME, BT_MINUS, BT_COLON:
		tok = XML_TOK_NMTOKEN
		ptr += enc.minBytesPerChar
	case BT_NONASCII:
		if enc.isNmstrtCharMinBPC(data, ptr) {
			ptr += enc.minBytesPerChar
			tok = XML_TOK_NAME
		} else if enc.isNameCharMinBPC(data, ptr) {
			ptr += enc.minBytesPerChar
			tok = XML_TOK_NMTOKEN
		} else {
			return XML_TOK_INVALID, ptr
		}
	default:
		return XML_TOK_INVALID, ptr
	}

	for hasChar(enc, ptr, end) {
		bt = enc.byteTypeAt(data, ptr)
		if np, t, err, ok := checkNameCases(enc, data, ptr, end, bt); ok {
			if t != 1 {
				return t, err
			}
			ptr = np
			continue
		}
		switch bt {
		case BT_GT, BT_RPAR, BT_COMMA, BT_VERBAR, BT_LSQB, BT_PERCNT, BT_S, BT_CR, BT_LF:
			return tok, ptr
		case BT_COLON:
			ptr += enc.minBytesPerChar
			switch tok {
			case XML_TOK_NAME:
				if !hasChar(enc, ptr, end) {
					return XML_TOK_PARTIAL, -1
				}
				tok = XML_TOK_PREFIXED_NAME
				if np, t, err, ok := checkNameCases(enc, data, ptr, end, enc.byteTypeAt(data, ptr)); ok {
					if t != 1 {
						return t, err
					}
					ptr = np
				} else {
					tok = XML_TOK_NMTOKEN
				}
			case XML_TOK_PREFIXED_NAME:
				tok = XML_TOK_NMTOKEN
			}
		case BT_PLUS:
			if tok == XML_TOK_NMTOKEN {
				return XML_TOK_INVALID, ptr
			}
			return XML_TOK_NAME_PLUS, ptr + enc.minBytesPerChar
		case BT_AST:
			if tok == XML_TOK_NMTOKEN {
				return XML_TOK_INVALID, ptr
			}
			return XML_TOK_NAME_ASTERISK, ptr + enc.minBytesPerChar
		case BT_QUEST:
			if tok == XML_TOK_NMTOKEN {
				return XML_TOK_INVALID, ptr
			}
			return XML_TOK_NAME_QUESTION, ptr + enc.minBytesPerChar
		default:
			return XML_TOK_INVALID, ptr
		}
	}
	return -tok, -1
}

func attributeValueTok(enc *encoding, data []byte, ptr, end int) (int, int) {
	if ptr >= end {
		return XML_TOK_NONE, -1
	}
	if !hasChar(enc, ptr, end) {
		return XML_TOK_PARTIAL, -1
	}
	start := ptr
	for hasChar(enc, ptr, end) {
		bt := enc.byteTypeAt(data, ptr)
		switch bt {
		case BT_LEAD2, BT_LEAD3, BT_LEAD4:
			ptr += int(bt - BT_LEAD2 + 2)
		case BT_AMP:
			if ptr == start {
				return scanRef(enc, data, ptr+enc.minBytesPerChar, end)
			}
			return XML_TOK_DATA_CHARS, ptr
		case BT_LT:
			return XML_TOK_INVALID, ptr
		case BT_LF:
			if ptr == start {
				return XML_TOK_DATA_NEWLINE, ptr + enc.minBytesPerChar
			}
			return XML_TOK_DATA_CHARS, ptr
		case BT_CR:
			if ptr == start {
				ptr += enc.minBytesPerChar
				if !hasChar(enc, ptr, end) {
					return XML_TOK_TRAILING_CR, -1
				}
				if enc.byteTypeAt(data, ptr) == BT_LF {
					ptr += enc.minBytesPerChar
				}
				return XML_TOK_DATA_NEWLINE, ptr
			}
			return XML_TOK_DATA_CHARS, ptr
		case BT_S:
			if ptr == start {
				return XML_TOK_ATTRIBUTE_VALUE_S, ptr + enc.minBytesPerChar
			}
			return XML_TOK_DATA_CHARS, ptr
		default:
			ptr += enc.minBytesPerChar
		}
	}
	return XML_TOK_DATA_CHARS, ptr
}

func entityValueTok(enc *encoding, data []byte, ptr, end int) (int, int) {
	if ptr >= end {
		return XML_TOK_NONE, -1
	}
	if !hasChar(enc, ptr, end) {
		return XML_TOK_PARTIAL, -1
	}
	start := ptr
	for hasChar(enc, ptr, end) {
		bt := enc.byteTypeAt(data, ptr)
		switch bt {
		case BT_LEAD2, BT_LEAD3, BT_LEAD4:
			ptr += int(bt - BT_LEAD2 + 2)
		case BT_AMP:
			if ptr == start {
				return scanRef(enc, data, ptr+enc.minBytesPerChar, end)
			}
			return XML_TOK_DATA_CHARS, ptr
		case BT_PERCNT:
			if ptr == start {
				tok, next := scanPercent(enc, data, ptr+enc.minBytesPerChar, end)
				if tok == XML_TOK_PERCENT {
					return XML_TOK_INVALID, next
				}
				return tok, next
			}
			return XML_TOK_DATA_CHARS, ptr
		case BT_LF:
			if ptr == start {
				return XML_TOK_DATA_NEWLINE, ptr + enc.minBytesPerChar
			}
			return XML_TOK_DATA_CHARS, ptr
		case BT_CR:
			if ptr == start {
				ptr += enc.minBytesPerChar
				if !hasChar(enc, ptr, end) {
					return XML_TOK_TRAILING_CR, -1
				}
				if enc.byteTypeAt(data, ptr) == BT_LF {
					ptr += enc.minBytesPerChar
				}
				return XML_TOK_DATA_NEWLINE, ptr
			}
			return XML_TOK_DATA_CHARS, ptr
		default:
			ptr += enc.minBytesPerChar
		}
	}
	return XML_TOK_DATA_CHARS, ptr
}

func ignoreSectionTok(enc *encoding, data []byte, ptr, end int) (int, int) {
	level := 0
	if enc.minBytesPerChar > 1 {
		n := end - ptr
		if n&(enc.minBytesPerChar-1) != 0 {
			n &^= enc.minBytesPerChar - 1
			end = ptr + n
		}
	}
	for hasChar(enc, ptr, end) {
		bt := enc.byteTypeAt(data, ptr)
		if np, tok, err, ok := invalidCases(enc, data, ptr, end, bt); ok {
			if tok != 1 {
				return tok, err
			}
			ptr = np
			continue
		}
		switch bt {
		case BT_LT:
			ptr += enc.minBytesPerChar
			if !hasChar(enc, ptr, end) {
				return XML_TOK_PARTIAL, -1
			}
			if enc.charMatches(data, ptr, '!') {
				ptr += enc.minBytesPerChar
				if !hasChar(enc, ptr, end) {
					return XML_TOK_PARTIAL, -1
				}
				if enc.charMatches(data, ptr, '[') {
					level++
					ptr += enc.minBytesPerChar
				}
			}
		case BT_RSQB:
			ptr += enc.minBytesPerChar
			if !hasChar(enc, ptr, end) {
				return XML_TOK_PARTIAL, -1
			}
			if enc.charMatches(data, ptr, ']') {
				ptr += enc.minBytesPerChar
				if !hasChar(enc, ptr, end) {
					return XML_TOK_PARTIAL, -1
				}
				if enc.charMatches(data, ptr, '>') {
					ptr += enc.minBytesPerChar
					if level == 0 {
						return XML_TOK_IGNORE_SECT, ptr
					}
					level--
				}
			}
		default:
			ptr += enc.minBytesPerChar
		}
	}
	return XML_TOK_PARTIAL, -1
}

func isPublicID(enc *encoding, data []byte, ptr, end int) (bool, int) {
	ptr += enc.minBytesPerChar
	end -= enc.minBytesPerChar
	for ; hasChar(enc, ptr, end); ptr += enc.minBytesPerChar {
		switch enc.byteTypeAt(data, ptr) {
		case BT_DIGIT, BT_HEX, BT_MINUS, BT_APOS, BT_LPAR, BT_RPAR,
			BT_PLUS, BT_COMMA, BT_SOL, BT_EQUALS, BT_QUEST, BT_CR, BT_LF,
			BT_SEMI, BT_EXCL, BT_AST, BT_PERCNT, BT_NUM, BT_COLON:
		case BT_S:
			if enc.charMatches(data, ptr, '\t') {
				return false, ptr
			}
		case BT_NAME, BT_NMSTRT:
			if enc.byteToASCII(data, ptr)&^0x7f == 0 {
				continue
			}
			fallthrough
		default:
			switch enc.byteToASCII(data, ptr) {
			case 0x24, 0x40:
			default:
				return false, ptr
			}
		}
	}
	return true, -1
}

// getAtts tokenizes the attributes of a tag already known to be well-formed.
func getAtts(enc *encoding, data []byte, ptr int, attsMax int, atts []xmlAttribute) int {
	const (
		other = iota
		inName
		inValue
	)
	state := inName
	nAtts := 0
	var open byteType

	startName := func() {
		if state == other {
			if nAtts < attsMax {
				atts[nAtts].name = ptr
				atts[nAtts].normalized = true
			}
			state = inName
		}
	}
	for ptr += enc.minBytesPerChar; ; ptr += enc.minBytesPerChar {
		switch state {
		case inName:
			ptr = enc.skip(data, ptr, len(data), nameTypes)
		case inValue:
			ptr = enc.skip(data, ptr, len(data), plainValueTypes)
		}
		bt := enc.byteTypeAt(data, ptr)
		switch bt {
		case BT_LEAD2, BT_LEAD3, BT_LEAD4:
			startName()
			ptr += int(bt-BT_LEAD2+2) - enc.minBytesPerChar
		case BT_NONASCII, BT_NMSTRT, BT_HEX:
			startName()
		case BT_QUOT:
			if state != inValue {
				if nAtts < attsMax {
					atts[nAtts].valuePtr = ptr + enc.minBytesPerChar
				}
				state = inValue
				open = BT_QUOT
			} else if open == BT_QUOT {
				state = other
				if nAtts < attsMax {
					atts[nAtts].valueEnd = ptr
				}
				nAtts++
			}
		case BT_APOS:
			if state != inValue {
				if nAtts < attsMax {
					atts[nAtts].valuePtr = ptr + enc.minBytesPerChar
				}
				state = inValue
				open = BT_APOS
			} else if open == BT_APOS {
				state = other
				if nAtts < attsMax {
					atts[nAtts].valueEnd = ptr
				}
				nAtts++
			}
		case BT_AMP:
			if nAtts < attsMax {
				atts[nAtts].normalized = false
			}
		case BT_S:
			if state == inName {
				state = other
			} else if state == inValue && nAtts < attsMax && atts[nAtts].normalized &&
				(ptr == atts[nAtts].valuePtr ||
					enc.byteToASCII(data, ptr) != ' ' ||
					enc.byteToASCII(data, ptr+enc.minBytesPerChar) == ' ' ||
					enc.byteTypeAt(data, ptr+enc.minBytesPerChar) == open) {
				atts[nAtts].normalized = false
			}
		case BT_CR, BT_LF:
			if state == inName {
				state = other
			} else if state == inValue && nAtts < attsMax {
				atts[nAtts].normalized = false
			}
		case BT_GT, BT_SOL:
			if state != inValue {
				return nAtts
			}
		}
	}
}

func charRefNumber(enc *encoding, data []byte, ptr int) int {
	result := 0
	ptr += 2 * enc.minBytesPerChar
	if enc.charMatches(data, ptr, 'x') {
		for ptr += enc.minBytesPerChar; !enc.charMatches(data, ptr, ';'); ptr += enc.minBytesPerChar {
			c := enc.byteToASCII(data, ptr)
			switch {
			case '0' <= c && c <= '9':
				result <<= 4
				result |= c - '0'
			case 'A' <= c && c <= 'F':
				result <<= 4
				result += 10 + c - 'A'
			case 'a' <= c && c <= 'f':
				result <<= 4
				result += 10 + c - 'a'
			}
			if result >= 0x110000 {
				return -1
			}
		}
	} else {
		for ; !enc.charMatches(data, ptr, ';'); ptr += enc.minBytesPerChar {
			c := enc.byteToASCII(data, ptr)
			result *= 10
			result += c - '0'
			if result >= 0x110000 {
				return -1
			}
		}
	}
	return checkCharRefNumber(result)
}

func predefinedEntityName(enc *encoding, data []byte, ptr, end int) int {
	switch (end - ptr) / enc.minBytesPerChar {
	case 2:
		if enc.charMatches(data, ptr+enc.minBytesPerChar, 't') {
			switch enc.byteToASCII(data, ptr) {
			case 'l':
				return '<'
			case 'g':
				return '>'
			}
		}
	case 3:
		if enc.charMatches(data, ptr, 'a') {
			ptr += enc.minBytesPerChar
			if enc.charMatches(data, ptr, 'm') {
				ptr += enc.minBytesPerChar
				if enc.charMatches(data, ptr, 'p') {
					return '&'
				}
			}
		}
	case 4:
		switch enc.byteToASCII(data, ptr) {
		case 'q':
			ptr += enc.minBytesPerChar
			if enc.charMatches(data, ptr, 'u') {
				ptr += enc.minBytesPerChar
				if enc.charMatches(data, ptr, 'o') {
					ptr += enc.minBytesPerChar
					if enc.charMatches(data, ptr, 't') {
						return '"'
					}
				}
			}
		case 'a':
			ptr += enc.minBytesPerChar
			if enc.charMatches(data, ptr, 'p') {
				ptr += enc.minBytesPerChar
				if enc.charMatches(data, ptr, 'o') {
					ptr += enc.minBytesPerChar
					if enc.charMatches(data, ptr, 's') {
						return '\''
					}
				}
			}
		}
	}
	return 0
}

func nameMatchesASCII(enc *encoding, data []byte, ptr1, end1 int, s string) bool {
	for i := 0; i < len(s); i++ {
		if end1-ptr1 < enc.minBytesPerChar {
			return false
		}
		if !enc.charMatches(data, ptr1, s[i]) {
			return false
		}
		ptr1 += enc.minBytesPerChar
	}
	return ptr1 == end1
}

func nameLength(enc *encoding, data []byte, ptr int) int {
	start := ptr
	for {
		ptr = enc.skip(data, ptr, len(data), nameTypes)
		bt := enc.byteTypeAt(data, ptr)
		switch bt {
		case BT_LEAD2, BT_LEAD3, BT_LEAD4:
			ptr += int(bt - BT_LEAD2 + 2)
		case BT_NONASCII, BT_NMSTRT, BT_COLON, BT_HEX, BT_DIGIT, BT_NAME, BT_MINUS:
			ptr += enc.minBytesPerChar
		default:
			return ptr - start
		}
	}
}

func skipS(enc *encoding, data []byte, ptr int) int {
	for {
		switch enc.byteTypeAt(data, ptr) {
		case BT_LF, BT_CR, BT_S:
			ptr += enc.minBytesPerChar
		default:
			return ptr
		}
	}
}

func updatePosition(enc *encoding, data []byte, ptr, end int, pos *position) {
	switch enc.kind {
	case encKindUTF8, encKindLatin1, encKindASCII:
		updatePositionText(data, ptr, end, enc.kind == encKindUTF8, pos)
		return
	}
	if enc.minBytesPerChar == 1 {
		// The same walk over a one-byte unit, which keeps the position in
		// locals: a whole document is walked after it was parsed in place.
		line, col := pos.lineNumber, pos.columnNumber
		for ptr < end {
			bt := byteType(enc.types[data[ptr]])
			switch bt {
			case BT_LEAD2, BT_LEAD3, BT_LEAD4:
				ptr += int(bt - BT_LEAD2 + 2)
				col++
			case BT_LF:
				col = 0
				line++
				ptr++
			case BT_CR:
				line++
				ptr++
				if ptr < end && byteType(enc.types[data[ptr]]) == BT_LF {
					ptr++
				}
				col = 0
			default:
				ptr++
				col++
			}
		}
		pos.lineNumber, pos.columnNumber = line, col
		return
	}
	updatePositionWalk(enc, data, ptr, end, pos)
}

// updatePositionText is updatePosition for the encodings whose line breaks
// are the bytes 10 and 13 and whose characters are one byte (Latin-1,
// ASCII) or one lead byte and its trail bytes (UTF-8), the input being
// valid as the parser has accepted it. The line breaks are counted by the
// vectorized bytes functions, a carriage return followed by a line feed
// counting once, and the column is the number of characters after the last
// one.
func updatePositionText(data []byte, ptr, end int, utf8 bool, pos *position) {
	if ptr >= end {
		return
	}
	seg := data[ptr:end]
	lastLF, lastCR := bytes.LastIndexByte(seg, '\n'), bytes.LastIndexByte(seg, '\r')
	if i := max(lastLF, lastCR); i >= 0 {
		lines := bytes.Count(seg, lfByte)
		if lastCR >= 0 {
			lines += bytes.Count(seg, crByte) - bytes.Count(seg, crlfBytes)
		}
		pos.lineNumber += uint64(lines)
		pos.columnNumber = 0
		seg = seg[i+1:]
	}
	if utf8 {
		// All bytes but those that go on with a character, 0b10xxxxxx.
		n := len(seg)
		for ; len(seg) >= 8; seg = seg[8:] {
			w := binary.LittleEndian.Uint64(seg)
			n -= bits.OnesCount64(w >> 7 & ^(w >> 6) & 0x0101010101010101)
		}
		for _, b := range seg {
			if b&0xC0 == 0x80 {
				n--
			}
		}
		pos.columnNumber += uint64(n)
	} else {
		pos.columnNumber += uint64(len(seg))
	}
}

var (
	lfByte    = []byte{'\n'}
	crByte    = []byte{'\r'}
	crlfBytes = []byte{'\r', '\n'}
)

// updatePositionWalk is XmlUpdatePosition as C writes it.
func updatePositionWalk(enc *encoding, data []byte, ptr, end int, pos *position) {
	for hasChar(enc, ptr, end) {
		bt := enc.byteTypeAt(data, ptr)
		switch bt {
		case BT_LEAD2, BT_LEAD3, BT_LEAD4:
			ptr += int(bt - BT_LEAD2 + 2)
			pos.columnNumber++
		case BT_LF:
			pos.columnNumber = 0
			pos.lineNumber++
			ptr += enc.minBytesPerChar
		case BT_CR:
			pos.lineNumber++
			ptr += enc.minBytesPerChar
			if hasChar(enc, ptr, end) && enc.byteTypeAt(data, ptr) == BT_LF {
				ptr += enc.minBytesPerChar
			}
			pos.columnNumber = 0
		default:
			ptr += enc.minBytesPerChar
			pos.columnNumber++
		}
	}
}

func xmlTok(enc *encoding, state int, data []byte, ptr, end int) (int, int) {
	switch state {
	case XML_PROLOG_STATE:
		return prologTok(enc, data, ptr, end)
	case XML_CONTENT_STATE:
		return contentTok(enc, data, ptr, end)
	case XML_CDATA_SECTION_STATE:
		return cdataSectionTok(enc, data, ptr, end)
	case XML_IGNORE_SECTION_STATE:
		return ignoreSectionTok(enc, data, ptr, end)
	}
	return XML_TOK_INVALID, ptr
}

func xmlLiteralTok(enc *encoding, literalType int, data []byte, ptr, end int) (int, int) {
	if literalType == XML_ATTRIBUTE_VALUE_LITERAL {
		return attributeValueTok(enc, data, ptr, end)
	}
	return entityValueTok(enc, data, ptr, end)
}
