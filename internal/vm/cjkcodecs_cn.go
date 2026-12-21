// Translates Modules/cjkcodecs/_codecs_cn.c of CPython 3.15.3: the
// Mainland Chinese codecs gb2312, gbk, gb18030 and hz.

package vm

const CN_STATE_OFFSET = 0

// GBK_DECODE of _codecs_cn.c.
func cjkGBKDecode(dc1, dc2 byte, writer *PyUnicodeWriter) (rune, bool, int) {
	if dc1 == 0xa1 && dc2 == 0xaa {
		return 0x2014, true, 0
	}
	if dc1 == 0xa8 && dc2 == 0x44 {
		return 0x2015, true, 0
	}
	if dc1 == 0xa1 && dc2 == 0xa4 {
		return 0x00b7, true, 0
	}
	if decoded, ok := trymap_dec(&gb2312_decmap, dc1^0x80, dc2^0x80); ok {
		return decoded, true, 0
	}
	if decoded, ok := trymap_dec(&gbkext_decmap, dc1, dc2); ok {
		return decoded, true, 0
	}
	return 0, false, 0
}

// GBK_ENCODE of _codecs_cn.c.
func cjkGBKEncode(c rune) (DBCHAR, bool) {
	switch c {
	case 0x2014:
		return 0xa1aa, true
	case 0x2015:
		return 0xa844, true
	case 0x00b7:
		return 0xa1a4, true
	}
	if c != 0x30fb {
		return trymap_enc(&gbcommon_encmap, c)
	}
	return 0, false
}

/* GB2312 codec */

func gb2312_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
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
		var ok bool
		if code, ok = trymap_enc(&gbcommon_encmap, c); !ok {
			return 1
		}
		if code&0x8000 != 0 { // MSB set: GBK
			return 1
		}
		out.outbyte(0, int(code>>8)|0x80)
		out.outbyte(1, int(code&0xff)|0x80)
		cjk_next(inpos, out, 1, 2)
	}
	return 0
}

func gb2312_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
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
		if decoded, ok := trymap_dec(&gb2312_decmap, c^0x80, in.byte(1)^0x80); ok {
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

/* GBK codec */

func gbk_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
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
		code, ok := cjkGBKEncode(c)
		if !ok {
			return 1
		}
		out.outbyte(0, int(code>>8)|0x80)
		if code&0x8000 != 0 {
			out.outbyte(1, int(code&0xff)) // MSB set: GBK
		} else {
			out.outbyte(1, int(code&0xff)|0x80) // MSB unset: GB2312
		}
		cjk_next(inpos, out, 1, 2)
	}
	return 0
}

func gbk_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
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
		if decoded, ok, _ := cjkGBKDecode(c, in.byte(1), writer); ok {
			if r := cjk_outchar(writer, decoded); r != 0 {
				return r
			}
		} else {
			return 1
		}
		cjk_nextIn(in, &inleft, 2)
	}
	return 0
}

/* GB18030 codec */

func gb18030_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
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
		if c >= 0x10000 {
			tc := c - 0x10000
			if !out.require(4) {
				return MBERR_TOOSMALL
			}
			out.outbyte(3, int(tc%10)+0x30)
			tc /= 10
			out.outbyte(2, int(tc%126)+0x81)
			tc /= 126
			out.outbyte(1, int(tc%10)+0x30)
			tc /= 10
			out.outbyte(0, int(tc+0x90))
			cjk_next(inpos, out, 1, 4)
			continue
		}
		if !out.require(2) {
			return MBERR_TOOSMALL
		}
		code, ok := cjkGBKEncode(c)
		if !ok {
			code, ok = trymap_enc(&gb18030ext_encmap, c)
		}
		if !ok {
			if !out.require(4) {
				return MBERR_TOOSMALL
			}
			found := false
			for _, utrrange := range gb18030_to_unibmp_ranges {
				if utrrange.first == 0 {
					break
				}
				if utrrange.first <= c && c <= utrrange.last {
					tc := c - utrrange.first + rune(utrrange.base)
					out.outbyte(3, int(tc%10)+0x30)
					tc /= 10
					out.outbyte(2, int(tc%126)+0x81)
					tc /= 126
					out.outbyte(1, int(tc%10)+0x30)
					tc /= 10
					out.outbyte(0, int(tc)+0x81)
					cjk_next(inpos, out, 1, 4)
					found = true
					break
				}
			}
			if !found {
				return 1
			}
			continue
		}
		out.outbyte(0, int(code>>8)|0x80)
		if code&0x8000 != 0 {
			out.outbyte(1, int(code&0xff)) // MSB set: GBK or GB18030ext
		} else {
			out.outbyte(1, int(code&0xff)|0x80) // MSB unset: GB2312
		}
		cjk_next(inpos, out, 1, 2)
	}
	return 0
}

func gb18030_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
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
		if c2 >= 0x30 && c2 <= 0x39 { // 4 bytes seq
			if inleft < 4 {
				return MBERR_TOOFEW
			}
			c3, c4 := in.byte(2), in.byte(3)
			if c < 0x81 || c > 0xfe || c3 < 0x81 || c3 > 0xfe || c4 < 0x30 || c4 > 0x39 {
				return 1
			}
			c -= 0x81
			c2 -= 0x30
			c3 -= 0x81
			c4 -= 0x30
			if c < 4 { // U+0080 - U+FFFF
				lseq := (rune(c)*10+rune(c2))*1260 + rune(c3)*10 + rune(c4)
				if lseq < 39420 {
					var utr _gb18030_to_unibmp_ranges
					i := 0
					for i+1 < len(gb18030_to_unibmp_ranges) && lseq >= rune(gb18030_to_unibmp_ranges[i+1].base) {
						i++
					}
					utr = gb18030_to_unibmp_ranges[i]
					if r := cjk_outchar(writer, utr.first-rune(utr.base)+lseq); r != 0 {
						return r
					}
					cjk_nextIn(in, &inleft, 4)
					continue
				}
			} else if c >= 15 { // U+10000 - U+10FFFF
				lseq := 0x10000 + ((rune(c)-15)*10+rune(c2))*1260 + rune(c3)*10 + rune(c4)
				if lseq <= 0x10ffff {
					if r := cjk_outchar(writer, lseq); r != 0 {
						return r
					}
					cjk_nextIn(in, &inleft, 4)
					continue
				}
			}
			return 1
		}
		decoded, ok, _ := cjkGBKDecode(c, c2, writer)
		if !ok {
			decoded, ok = trymap_dec(&gb18030ext_decmap, c, c2)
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

/* HZ codec */

func hz_encode_init(state *MultibyteCodec_State, codec *MultibyteCodec) int {
	state.c[CN_STATE_OFFSET] = 0
	return 0
}

func hz_encode_reset(state *MultibyteCodec_State, codec *MultibyteCodec, out *cjkOut) int {
	if state.c[CN_STATE_OFFSET] != 0 {
		if !out.require(2) {
			return MBERR_TOOSMALL
		}
		out.outbyte(0, '~')
		out.outbyte(1, '}')
		state.c[CN_STATE_OFFSET] = 0
		out.advance(2)
	}
	return 0
}

func hz_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
	for *inpos < inlen {
		c := cjk_inchar1(kind, data, *inpos)
		if c < 0x80 {
			if state.c[CN_STATE_OFFSET] != 0 {
				if !out.require(2) {
					return MBERR_TOOSMALL
				}
				out.outbyte(0, '~')
				out.outbyte(1, '}')
				out.advance(2)
				state.c[CN_STATE_OFFSET] = 0
			}
			if c == '~' {
				if !out.require(2) {
					return MBERR_TOOSMALL
				}
				out.outbyte(0, '~')
				out.outbyte(1, '~')
				cjk_next(inpos, out, 1, 2)
			} else {
				if !out.require(1) {
					return MBERR_TOOSMALL
				}
				out.outbyte(0, int(c))
				cjk_next(inpos, out, 1, 1)
			}
			continue
		}
		if c > 0xffff {
			return 1
		}
		code, ok := trymap_enc(&gbcommon_encmap, c)
		if !ok {
			return 1
		}
		if code&0x8000 != 0 { // MSB set: GBK
			return 1
		}
		if state.c[CN_STATE_OFFSET] == 0 {
			if !out.require(4) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, '~')
			out.outbyte(1, '{')
			out.outbyte(2, int(code>>8))
			out.outbyte(3, int(code&0xff))
			cjk_next(inpos, out, 1, 4)
			state.c[CN_STATE_OFFSET] = 1
		} else {
			if !out.require(2) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(code>>8))
			out.outbyte(1, int(code&0xff))
			cjk_next(inpos, out, 1, 2)
		}
	}
	return 0
}

func hz_decode_init(state *MultibyteCodec_State, codec *MultibyteCodec) int {
	state.c[CN_STATE_OFFSET] = 0
	return 0
}

func hz_decode_reset(state *MultibyteCodec_State, codec *MultibyteCodec) int {
	state.c[CN_STATE_OFFSET] = 0
	return 0
}

func hz_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
	for inleft > 0 {
		c := in.byte(0)
		if c == '~' {
			if inleft < 2 {
				return MBERR_TOOFEW
			}
			c2 := in.byte(1)
			if c2 == '~' && state.c[CN_STATE_OFFSET] == 0 {
				if r := cjk_outchar(writer, '~'); r != 0 {
					return r
				}
			} else if c2 == '{' && state.c[CN_STATE_OFFSET] == 0 {
				state.c[CN_STATE_OFFSET] = 1 // set GB
			} else if c2 == '\n' && state.c[CN_STATE_OFFSET] == 0 {
				// line-continuation
			} else if c2 == '}' && state.c[CN_STATE_OFFSET] == 1 {
				state.c[CN_STATE_OFFSET] = 0 // set ASCII
			} else {
				return 1
			}
			cjk_nextIn(in, &inleft, 2)
			continue
		}
		if c&0x80 != 0 {
			return 1
		}
		if state.c[CN_STATE_OFFSET] == 0 { // ASCII mode
			if r := cjk_outchar(writer, rune(c)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
		} else { // GB mode
			if inleft < 2 {
				return MBERR_TOOFEW
			}
			if decoded, ok := trymap_dec(&gb2312_decmap, c, in.byte(1)); ok {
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
	cjkCodecGB2312  = &MultibyteCodec{encoding: "gb2312", encode: gb2312_encode, decode: gb2312_decode}
	cjkCodecGBK     = &MultibyteCodec{encoding: "gbk", encode: gbk_encode, decode: gbk_decode}
	cjkCodecGB18030 = &MultibyteCodec{encoding: "gb18030", encode: gb18030_encode, decode: gb18030_decode}
	cjkCodecHZ      = &MultibyteCodec{encoding: "hz", encode: hz_encode, encinit: hz_encode_init, encreset: hz_encode_reset, decode: hz_decode, decinit: hz_decode_init, decreset: hz_decode_reset}
)

func init() {
	cjkCodecLists["_codecs_cn"] = []*MultibyteCodec{cjkCodecGB2312, cjkCodecGBK, cjkCodecGB18030, cjkCodecHZ}
	cjkMappingLists["_codecs_cn"] = []*dbcs_map{
		{charset: "gb2312", decmap: &gb2312_decmap},
		{charset: "gbkext", decmap: &gbkext_decmap},
		{charset: "gbcommon", encmap: &gbcommon_encmap},
		{charset: "gb18030ext", encmap: &gb18030ext_encmap, decmap: &gb18030ext_decmap},
	}
	PyImport_AppendInittab("_codecs_cn", cjkModuleInit("_codecs_cn"))
}
