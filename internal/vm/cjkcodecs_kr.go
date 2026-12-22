// Translates Modules/cjkcodecs/_codecs_kr.c of CPython 3.15.3: the
// Korean codecs euc_kr, cp949 and johab.

package vm

/* EUC-KR codec */

const (
	EUCKR_JAMO_FIRSTBYTE = 0xA4
	EUCKR_JAMO_FILLER    = 0xD4
)

var u2cgk_choseong = [19]byte{
	0xa1, 0xa2, 0xa4, 0xa7, 0xa8, 0xa9, 0xb1, 0xb2,
	0xb3, 0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xbb,
	0xbc, 0xbd, 0xbe,
}

var u2cgk_jungseong = [21]byte{
	0xbf, 0xc0, 0xc1, 0xc2, 0xc3, 0xc4, 0xc5, 0xc6,
	0xc7, 0xc8, 0xc9, 0xca, 0xcb, 0xcc, 0xcd, 0xce,
	0xcf, 0xd0, 0xd1, 0xd2, 0xd3,
}

var u2cgk_jongseong = [28]byte{
	0xd4, 0xa1, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0xa7,
	0xa9, 0xaa, 0xab, 0xac, 0xad, 0xae, 0xaf, 0xb0,
	0xb1, 0xb2, 0xb4, 0xb5, 0xb6, 0xb7, 0xb8, 0xba,
	0xbb, 0xbc, 0xbd, 0xbe,
}

func euc_kr_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
	for *inpos < inlen {
		c := cjk_inchar1(kind, data, *inpos)
		if c < 0x80 {
			if !out.require(1) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(c))
			cjk_next(inpos, out, 1, 1)
			continue
		}
		if c > 0xffff {
			return 1
		}
		if !out.require(2) {
			return MBERR_TOOSMALL
		}
		code, ok := trymap_enc(&cp949_encmap, c)
		if !ok {
			return 1
		}
		if code&0x8000 == 0 {
			// KS X 1001 coded character
			out.outbyte(0, int(code>>8)|0x80)
			out.outbyte(1, int(code&0xff)|0x80)
			cjk_next(inpos, out, 1, 2)
		} else {
			// Mapping is found in CP949 extension, but encode it in the
			// KS X 1001:1998 make-up sequence for EUC-KR.
			if !out.require(8) {
				return MBERR_TOOSMALL
			}
			// syllable composition precedence
			out.outbyte(0, EUCKR_JAMO_FIRSTBYTE)
			out.outbyte(1, EUCKR_JAMO_FILLER)
			// All code points in CP949 extension are in unicode Hangul
			// Syllable area.
			c -= 0xac00
			out.outbyte(2, EUCKR_JAMO_FIRSTBYTE)
			out.outbyte(3, int(u2cgk_choseong[c/588]))
			out.advance(4)
			out.outbyte(0, EUCKR_JAMO_FIRSTBYTE)
			out.outbyte(1, int(u2cgk_jungseong[(c/28)%21]))
			out.outbyte(2, EUCKR_JAMO_FIRSTBYTE)
			out.outbyte(3, int(u2cgk_jongseong[c%28]))
			cjk_next(inpos, out, 1, 4)
		}
	}
	return 0
}

const cgk_NONE = 127

var cgk2u_choseong = []byte{ // [A1, BE]
	0, 1, cgk_NONE, 2, cgk_NONE, cgk_NONE, 3, 4,
	5, cgk_NONE, cgk_NONE, cgk_NONE, cgk_NONE, cgk_NONE, cgk_NONE, cgk_NONE,
	6, 7, 8, cgk_NONE, 9, 10, 11, 12,
	13, 14, 15, 16, 17, 18,
}

var cgk2u_jongseong = []byte{ // [A1, BE]
	1, 2, 3, 4, 5, 6, 7, cgk_NONE,
	8, 9, 10, 11, 12, 13, 14, 15,
	16, 17, cgk_NONE, 18, 19, 20, 21, 22,
	cgk_NONE, 23, 24, 25, 26, 27,
}

func euc_kr_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
	for inleft > 0 {
		c := in.byte(0)
		if c < 0x80 {
			if r := cjk_outchar(writer, rune(c)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		}
		if inleft < 2 {
			return MBERR_TOOFEW
		}
		if c == EUCKR_JAMO_FIRSTBYTE && in.byte(1) == EUCKR_JAMO_FILLER {
			// KS X 1001:1998 make-up sequence
			if inleft < 8 {
				return MBERR_TOOFEW
			}
			if in.byte(2) != EUCKR_JAMO_FIRSTBYTE || in.byte(4) != EUCKR_JAMO_FIRSTBYTE || in.byte(6) != EUCKR_JAMO_FIRSTBYTE {
				return 1
			}
			var cho, jung, jong DBCHAR
			c = in.byte(3)
			if 0xa1 <= c && c <= 0xbe {
				cho = DBCHAR(cgk2u_choseong[c-0xa1])
			} else {
				cho = cgk_NONE
			}
			c = in.byte(5)
			if 0xbf <= c && c <= 0xd3 {
				jung = DBCHAR(c - 0xbf)
			} else {
				jung = cgk_NONE
			}
			c = in.byte(7)
			if c == EUCKR_JAMO_FILLER {
				jong = 0
			} else if 0xa1 <= c && c <= 0xbe {
				jong = DBCHAR(cgk2u_jongseong[c-0xa1])
			} else {
				jong = cgk_NONE
			}
			if cho == cgk_NONE || jung == cgk_NONE || jong == cgk_NONE {
				return 1
			}
			if r := cjk_outchar(writer, 0xac00+rune(cho)*588+rune(jung)*28+rune(jong)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 8)
		} else if decoded, ok := trymap_dec(&ksx1001_decmap, c^0x80, in.byte(1)^0x80); ok {
			if r := cjk_outchar(writer, decoded); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 2)
		} else {
			return 1
		}
	}
	return 0
}

/* CP949 codec */

func cp949_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
	for *inpos < inlen {
		c := cjk_inchar1(kind, data, *inpos)
		if c < 0x80 {
			if !out.require(1) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(c))
			cjk_next(inpos, out, 1, 1)
			continue
		}
		if c > 0xffff {
			return 1
		}
		if !out.require(2) {
			return MBERR_TOOSMALL
		}
		code, ok := trymap_enc(&cp949_encmap, c)
		if !ok {
			return 1
		}
		out.outbyte(0, int(code>>8)|0x80)
		if code&0x8000 != 0 {
			out.outbyte(1, int(code&0xff)) // MSB set: CP949
		} else {
			out.outbyte(1, int(code&0xff)|0x80) // MSB unset: ks x 1001
		}
		cjk_next(inpos, out, 1, 2)
	}
	return 0
}

func cp949_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
	for inleft > 0 {
		c := in.byte(0)
		if c < 0x80 {
			if r := cjk_outchar(writer, rune(c)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		}
		if inleft < 2 {
			return MBERR_TOOFEW
		}
		var decoded rune
		var ok bool
		if decoded, ok = trymap_dec(&ksx1001_decmap, c^0x80, in.byte(1)^0x80); !ok {
			decoded, ok = trymap_dec(&cp949ext_decmap, c, in.byte(1))
		}
		if !ok {
			return 1
		}
		if r := cjk_outchar(writer, decoded); r != 0 {
			return r
		}
		cjk_nextIn(in, &inleft, 2)
	}
	return 0
}

/* JOHAB codec */

var u2johabidx_choseong = [32]byte{
	0x02, 0x03, 0x04, 0x05, 0x06, 0x07,
	0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f,
	0x10, 0x11, 0x12, 0x13, 0x14,
}

var u2johabidx_jungseong = [32]byte{
	0x03, 0x04, 0x05, 0x06, 0x07,
	0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f,
	0x12, 0x13, 0x14, 0x15, 0x16, 0x17,
	0x1a, 0x1b, 0x1c, 0x1d,
}

var u2johabidx_jongseong = [32]byte{
	0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07,
	0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f,
	0x10, 0x11, 0x13, 0x14, 0x15, 0x16, 0x17,
	0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d,
}

var u2johabjamo = []DBCHAR{
	0x8841, 0x8c41, 0x8444, 0x9041, 0x8446, 0x8447, 0x9441,
	0x9841, 0x9c41, 0x844a, 0x844b, 0x844c, 0x844d, 0x844e, 0x844f,
	0x8450, 0xa041, 0xa441, 0xa841, 0x8454, 0xac41, 0xb041, 0xb441,
	0xb841, 0xbc41, 0xc041, 0xc441, 0xc841, 0xcc41, 0xd041, 0x8461,
	0x8481, 0x84a1, 0x84c1, 0x84e1, 0x8541, 0x8561, 0x8581, 0x85a1,
	0x85c1, 0x85e1, 0x8641, 0x8661, 0x8681, 0x86a1, 0x86c1, 0x86e1,
	0x8741, 0x8761, 0x8781, 0x87a1,
}

func johab_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
	for *inpos < inlen {
		c := cjk_inchar1(kind, data, *inpos)
		var code DBCHAR
		if c < 0x80 {
			if !out.require(1) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(c))
			cjk_next(inpos, out, 1, 1)
			continue
		}
		if c > 0xffff {
			return 1
		}
		if !out.require(2) {
			return MBERR_TOOSMALL
		}
		if c >= 0xac00 && c <= 0xd7a3 {
			c -= 0xac00
			code = 0x8000 |
				DBCHAR(u2johabidx_choseong[c/588])<<10 |
				DBCHAR(u2johabidx_jungseong[(c/28)%21])<<5 |
				DBCHAR(u2johabidx_jongseong[c%28])
		} else if c >= 0x3131 && c <= 0x3163 {
			code = u2johabjamo[c-0x3131]
		} else if mapped, ok := trymap_enc(&cp949_encmap, c); ok {
			code = mapped
			if code&0x8000 != 0 {
				return 1
			}
			c1 := byte(code >> 8)
			c2 := byte(code & 0xff)
			if ((c1 >= 0x21 && c1 <= 0x2c) || (c1 >= 0x4a && c1 <= 0x7d)) && c2 >= 0x21 && c2 <= 0x7e {
				var t1 uint16
				if c1 < 0x4a {
					t1 = uint16(c1) - 0x21 + 0x1b2
				} else {
					t1 = uint16(c1) - 0x21 + 0x197
				}
				t2 := int(c2 - 0x21)
				if t1&1 != 0 {
					t2 += 0x5e
				}
				out.outbyte(0, int(t1>>1))
				if t2 < 0x4e {
					out.outbyte(1, t2+0x31)
				} else {
					out.outbyte(1, t2+0x43)
				}
				cjk_next(inpos, out, 1, 2)
				continue
			}
			return 1
		} else {
			return 1
		}
		out.outbyte(0, int(code>>8))
		out.outbyte(1, int(code&0xff))
		cjk_next(inpos, out, 1, 2)
	}
	return 0
}

const (
	johab_FILL = 0xfd
	johab_NONE = 0xff
)

var johabidx_choseong = [32]byte{
	johab_NONE, johab_FILL, 0x00, 0x01, 0x02, 0x03, 0x04, 0x05,
	0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d,
	0x0e, 0x0f, 0x10, 0x11, 0x12, johab_NONE, johab_NONE, johab_NONE,
	johab_NONE, johab_NONE, johab_NONE, johab_NONE, johab_NONE, johab_NONE, johab_NONE, johab_NONE,
}

var johabidx_jungseong = [32]byte{
	johab_NONE, johab_NONE, johab_FILL, 0x00, 0x01, 0x02, 0x03, 0x04,
	johab_NONE, johab_NONE, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a,
	johab_NONE, johab_NONE, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10,
	johab_NONE, johab_NONE, 0x11, 0x12, 0x13, 0x14, johab_NONE, johab_NONE,
}

var johabidx_jongseong = [32]byte{
	johab_NONE, johab_FILL, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06,
	0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e,
	0x0f, 0x10, johab_NONE, 0x11, 0x12, 0x13, 0x14, 0x15,
	0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, johab_NONE, johab_NONE,
}

var johabjamo_choseong = [32]byte{
	johab_NONE, johab_FILL, 0x31, 0x32, 0x34, 0x37, 0x38, 0x39,
	0x41, 0x42, 0x43, 0x45, 0x46, 0x47, 0x48, 0x49,
	0x4a, 0x4b, 0x4c, 0x4d, 0x4e, johab_NONE, johab_NONE, johab_NONE,
	johab_NONE, johab_NONE, johab_NONE, johab_NONE, johab_NONE, johab_NONE, johab_NONE, johab_NONE,
}

var johabjamo_jungseong = [32]byte{
	johab_NONE, johab_NONE, johab_FILL, 0x4f, 0x50, 0x51, 0x52, 0x53,
	johab_NONE, johab_NONE, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59,
	johab_NONE, johab_NONE, 0x5a, 0x5b, 0x5c, 0x5d, 0x5e, 0x5f,
	johab_NONE, johab_NONE, 0x60, 0x61, 0x62, 0x63, johab_NONE, johab_NONE,
}

var johabjamo_jongseong = [32]byte{
	johab_NONE, johab_FILL, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36,
	0x37, 0x39, 0x3a, 0x3b, 0x3c, 0x3d, 0x3e, 0x3f,
	0x40, 0x41, johab_NONE, 0x42, 0x44, 0x45, 0x46, 0x47,
	0x48, 0x4a, 0x4b, 0x4c, 0x4d, 0x4e, johab_NONE, johab_NONE,
}

func johab_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
	for inleft > 0 {
		c := in.byte(0)
		if c < 0x80 {
			if r := cjk_outchar(writer, rune(c)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		}
		if inleft < 2 {
			return MBERR_TOOFEW
		}
		c2 := in.byte(1)
		if c < 0xd8 {
			// johab hangul
			c_cho := (c >> 2) & 0x1f
			c_jung := ((c << 3) | (c2 >> 5)) & 0x1f
			c_jong := c2 & 0x1f
			i_cho := johabidx_choseong[c_cho]
			i_jung := johabidx_jungseong[c_jung]
			i_jong := johabidx_jongseong[c_jong]
			if i_cho == johab_NONE || i_jung == johab_NONE || i_jong == johab_NONE {
				return 1
			}
			var outc rune
			if i_cho == johab_FILL {
				if i_jung == johab_FILL {
					if i_jong == johab_FILL {
						outc = 0x3000
					} else {
						outc = 0x3100 | rune(johabjamo_jongseong[c_jong])
					}
				} else {
					if i_jong == johab_FILL {
						outc = 0x3100 | rune(johabjamo_jungseong[c_jung])
					} else {
						return 1
					}
				}
			} else {
				if i_jung == johab_FILL {
					if i_jong == johab_FILL {
						outc = 0x3100 | rune(johabjamo_choseong[c_cho])
					} else {
						return 1
					}
				} else {
					jong := rune(i_jong)
					if i_jong == johab_FILL {
						jong = 0
					}
					outc = 0xac00 + rune(i_cho)*588 + rune(i_jung)*28 + jong
				}
			}
			if r := cjk_outchar(writer, outc); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 2)
		} else {
			// KS X 1001 except hangul jamos and syllables
			if c == 0xdf || c > 0xf9 || c2 < 0x31 || (c2 >= 0x80 && c2 < 0x91) || (c2&0x7f) == 0x7f || (c == 0xda && c2 >= 0xa1 && c2 <= 0xd3) {
				return 1
			}
			var t1i int
			if c < 0xe0 {
				t1i = 2 * int(c-0xd9)
			} else {
				t1i = 2*int(c) - 0x197
			}
			var t2i int
			if c2 < 0x91 {
				t2i = int(c2 - 0x31)
			} else {
				t2i = int(c2 - 0x43)
			}
			if t2i >= 0x5e {
				t1i++
			}
			t1i += 0x21
			if t2i >= 0x5e {
				t2i -= 0x5e
			}
			t2i += 0x21
			t1, t2 := byte(t1i), byte(t2i)
			if decoded, ok := trymap_dec(&ksx1001_decmap, t1, t2); ok {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
				cjk_nextIn(in, &inleft, 2)
			} else {
				return 1
			}
		}
	}
	return 0
}

var (
	cjkCodecEucKR = &MultibyteCodec{encoding: "euc_kr", encode: euc_kr_encode, decode: euc_kr_decode}
	cjkCodecCP949 = &MultibyteCodec{encoding: "cp949", encode: cp949_encode, decode: cp949_decode}
	cjkCodecJohab = &MultibyteCodec{encoding: "johab", encode: johab_encode, decode: johab_decode}
)

func init() {
	cjkCodecLists["_codecs_kr"] = []*MultibyteCodec{cjkCodecEucKR, cjkCodecCP949, cjkCodecJohab}
	cjkMappingLists["_codecs_kr"] = []*dbcs_map{
		{charset: "ksx1001", decmap: &ksx1001_decmap},
		{charset: "cp949", encmap: &cp949_encmap},
		{charset: "cp949ext", decmap: &cp949ext_decmap},
	}
	PyImport_AppendInittab("_codecs_kr", cjkModuleInit("_codecs_kr"))
}
