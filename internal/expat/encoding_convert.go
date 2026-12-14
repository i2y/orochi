// Go translation of CPython 3.14.6 Modules/expat/xmltok.c (the encoding
// conversion and unknown-encoding functions). See COPYING.

package expat

func trimToCompleteUTF8Characters(from []byte, fromLim int) int {
	walked := 0
	for ; fromLim > 0; fromLim, walked = fromLim-1, walked+1 {
		prev := from[fromLim-1]
		if prev&0xf8 == 0xf0 {
			if walked+1 >= 4 {
				fromLim += 3
				break
			}
			walked = 0
		} else if prev&0xf0 == 0xe0 {
			if walked+1 >= 3 {
				fromLim += 2
				break
			}
			walked = 0
		} else if prev&0xe0 == 0xc0 {
			if walked+1 >= 2 {
				fromLim++
				break
			}
			walked = 0
		} else if prev&0x80 == 0 {
			break
		}
	}
	return fromLim
}

// utf8Convert is ENCODING.utf8Convert. It returns the updated input and
// output offsets and the conversion result.
func (e *encoding) utf8Convert(src []byte, from, fromLim int, dst []byte, to int) (int, int, xmlConvertResult) {
	switch e.kind {
	case encKindUTF8:
		inputIncomplete := false
		outputExhausted := false
		bytesAvailable := fromLim - from
		bytesStorable := len(dst) - to
		if bytesAvailable > bytesStorable {
			fromLim = from + bytesStorable
			outputExhausted = true
		}
		before := fromLim
		fromLim = trimToCompleteUTF8Characters(src[from:fromLim], before-from) + from
		if fromLim < before {
			inputIncomplete = true
		}
		n := copy(dst[to:], src[from:fromLim])
		from += n
		to += n
		if outputExhausted {
			return from, to, XML_CONVERT_OUTPUT_EXHAUSTED
		}
		if inputIncomplete {
			return from, to, XML_CONVERT_INPUT_INCOMPLETE
		}
		return from, to, XML_CONVERT_COMPLETED

	case encKindASCII:
		for from < fromLim && to < len(dst) {
			dst[to] = src[from]
			from++
			to++
		}
		if to == len(dst) && from < fromLim {
			return from, to, XML_CONVERT_OUTPUT_EXHAUSTED
		}
		return from, to, XML_CONVERT_COMPLETED

	case encKindLatin1:
		for {
			if from == fromLim {
				return from, to, XML_CONVERT_COMPLETED
			}
			c := src[from]
			if c&0x80 != 0 {
				if len(dst)-to < 2 {
					return from, to, XML_CONVERT_OUTPUT_EXHAUSTED
				}
				dst[to] = (c >> 6) | utf8Cval2
				to++
				dst[to] = (c & 0x3f) | 0x80
				to++
				from++
			} else {
				if to == len(dst) {
					return from, to, XML_CONVERT_OUTPUT_EXHAUSTED
				}
				dst[to] = c
				to++
				from++
			}
		}

	case encKindUTF16LE, encKindUTF16BE:
		// xmltok.c's DEFINE_UTF16_TO_UTF8, with GET_LO/GET_HI selected by kind.
		origFrom := from
		_ = origFrom
		fromLim = from + (((fromLim - from) >> 1) << 1)
		for from < fromLim {
			var lo, hi byte
			if e.kind == encKindUTF16LE {
				lo, hi = src[from], src[from+1]
			} else {
				lo, hi = src[from+1], src[from]
			}
			switch hi {
			case 0:
				if lo < 0x80 {
					if to == len(dst) {
						return from, to, XML_CONVERT_OUTPUT_EXHAUSTED
					}
					dst[to] = lo
					to++
					break
				}
				fallthrough
			case 1, 2, 3, 4, 5, 6, 7:
				if len(dst)-to < 2 {
					return from, to, XML_CONVERT_OUTPUT_EXHAUSTED
				}
				dst[to] = (lo >> 6) | (hi << 2) | utf8Cval2
				to++
				dst[to] = (lo & 0x3f) | 0x80
				to++
			case 0xd8, 0xd9, 0xda, 0xdb:
				if len(dst)-to < 4 {
					return from, to, XML_CONVERT_OUTPUT_EXHAUSTED
				}
				if fromLim-from < 4 {
					return from, to, XML_CONVERT_INPUT_INCOMPLETE
				}
				plane := int(((hi&0x3)<<2)|((lo>>6)&0x3)) + 1
				dst[to] = byte(plane>>2) | utf8Cval4
				to++
				dst[to] = ((lo >> 2) & 0xf) | byte((plane&0x3)<<4) | 0x80
				to++
				from += 2
				var lo2, hi2 byte
				if e.kind == encKindUTF16LE {
					lo2, hi2 = src[from], src[from+1]
				} else {
					lo2, hi2 = src[from+1], src[from]
				}
				dst[to] = ((lo & 0x3) << 4) | ((hi2 & 0x3) << 2) | (lo2 >> 6) | 0x80
				to++
				dst[to] = (lo2 & 0x3f) | 0x80
				to++
			default:
				if len(dst)-to < 3 {
					return from, to, XML_CONVERT_OUTPUT_EXHAUSTED
				}
				dst[to] = (hi >> 4) | utf8Cval3
				to++
				dst[to] = ((hi & 0xf) << 2) | (lo >> 6) | 0x80
				to++
				dst[to] = (lo & 0x3f) | 0x80
				to++
			}
			from += 2
		}
		if from < fromLim {
			return from, to, XML_CONVERT_INPUT_INCOMPLETE
		}
		return from, to, XML_CONVERT_COMPLETED

	case encKindUnknown:
		var buf [xmlutf8EncodeMax]byte
		for {
			if from == fromLim {
				return from, to, XML_CONVERT_COMPLETED
			}
			u8 := e.unknownUTF8[src[from]]
			n := int(u8[0])
			var seq []byte
			if n == 0 {
				c := e.unknownConvert(e.unknownUserData, src, from)
				n = xmlUTF8Encode(c, buf[:])
				if n > len(dst)-to {
					return from, to, XML_CONVERT_OUTPUT_EXHAUSTED
				}
				seq = buf[:n]
				from += int(e.types[src[from]]) - (int(BT_LEAD2) - 2)
			} else {
				if n > len(dst)-to {
					return from, to, XML_CONVERT_OUTPUT_EXHAUSTED
				}
				seq = u8[1 : 1+n]
				from++
			}
			copy(dst[to:], seq)
			to += n
		}
	}
	return from, to, XML_CONVERT_COMPLETED
}

const xmlutf8EncodeMax = 4

func (e *encoding) unknownIsName(p []byte, pos int) bool {
	if e.unknownConvert == nil {
		return false
	}
	c := e.unknownConvert(e.unknownUserData, p, pos)
	if c&^0xffff != 0 {
		return false
	}
	return ucs2GetNaming(&namePages, byte(c>>8), byte(c))
}

func (e *encoding) unknownIsNmstrt(p []byte, pos int) bool {
	if e.unknownConvert == nil {
		return false
	}
	c := e.unknownConvert(e.unknownUserData, p, pos)
	if c&^0xffff != 0 {
		return false
	}
	return ucs2GetNaming(&nmstrtPages, byte(c>>8), byte(c))
}

func (e *encoding) unknownIsInvalid(p []byte, pos int) bool {
	if e.unknownConvert == nil {
		return true
	}
	c := e.unknownConvert(e.unknownUserData, p, pos)
	return c&^0xffff != 0 || checkCharRefNumber(c) < 0
}

// xmlInitUnknownEncoding is XmlInitUnknownEncoding and, when ns is true,
// XmlInitUnknownEncodingNS. table is expat's 256-entry XML_Encoding.map.
func xmlInitUnknownEncoding(table [256]int, convert unknownConverter, userData any, ns bool) *encoding {
	e := &encoding{
		kind:            encKindUnknown,
		minBytesPerChar: 1,
		types:           latin1Encoding.types,
		unknownConvert:  convert,
		unknownUserData: userData,
	}
	for i := 0; i < 128; i++ {
		if latin1Encoding.types[i] != BT_OTHER && latin1Encoding.types[i] != BT_NONXML && table[i] != i {
			return nil
		}
	}
	for i := 0; i < 256; i++ {
		c := table[i]
		switch {
		case c == -1:
			e.types[i] = BT_MALFORM
			e.unknownUTF16[i] = 0xffff
			e.unknownUTF8[i][0] = 1
			e.unknownUTF8[i][1] = 0
		case c < 0:
			if c < -4 {
				return nil
			}
			if convert == nil {
				return nil
			}
			e.types[i] = byteType(int(BT_LEAD2) - (c + 2))
			e.unknownUTF8[i][0] = 0
			e.unknownUTF16[i] = 0
		case c < 0x80:
			if latin1Encoding.types[c] != BT_OTHER && latin1Encoding.types[c] != BT_NONXML && c != i {
				return nil
			}
			e.types[i] = latin1Encoding.types[c]
			e.unknownUTF8[i][0] = 1
			e.unknownUTF8[i][1] = byte(c)
			if c == 0 {
				e.unknownUTF16[i] = 0xffff
			} else {
				e.unknownUTF16[i] = uint16(c)
			}
		case checkCharRefNumber(c) < 0:
			e.types[i] = BT_NONXML
			e.unknownUTF16[i] = 0xffff
			e.unknownUTF8[i][0] = 1
			e.unknownUTF8[i][1] = 0
		default:
			if c > 0xffff {
				return nil
			}
			if ucs2GetNaming(&nmstrtPages, byte(c>>8), byte(c)) {
				e.types[i] = BT_NMSTRT
			} else if ucs2GetNaming(&namePages, byte(c>>8), byte(c)) {
				e.types[i] = BT_NAME
			} else {
				e.types[i] = BT_OTHER
			}
			e.unknownUTF8[i][0] = byte(xmlUTF8Encode(c, e.unknownUTF8[i][1:]))
			e.unknownUTF16[i] = uint16(c)
		}
	}
	// XmlInitUnknownEncodingNS sets the colon after XmlInitUnknownEncoding
	// has filled in the table.
	if ns {
		e.types[':'] = BT_COLON
	}
	return e
}
