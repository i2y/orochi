// Translates Modules/cjkcodecs/_codecs_jp.c of CPython 3.14.6: the
// Japanese codecs shift_jis, cp932, euc_jp, shift_jis_2004, euc_jis_2004,
// euc_jisx0213 and shift_jisx0213. orochi: CPython is built without
// STRICT_BUILD, so the non-strict branches are compiled in here.

package vm

const EMPBASE = 0x20000

/* CP932 codec */

func cp932_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
	for *inpos < inlen {
		c := cjk_inchar1(kind, data, *inpos)

		if c <= 0x80 {
			if !out.require(1) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(c))
			cjk_next(inpos, out, 1, 1)
			continue
		} else if c >= 0xff61 && c <= 0xff9f {
			if !out.require(1) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(c-0xfec0))
			cjk_next(inpos, out, 1, 1)
			continue
		} else if c >= 0xf8f0 && c <= 0xf8f3 {
			// Windows compatibility
			if !out.require(1) {
				return MBERR_TOOSMALL
			}
			if c == 0xf8f0 {
				out.outbyte(0, 0xa0)
			} else {
				out.outbyte(0, int(c-0xf8f1+0xfd))
			}
			cjk_next(inpos, out, 1, 1)
			continue
		}

		if c > 0xffff {
			return 1
		}
		if !out.require(2) {
			return MBERR_TOOSMALL
		}

		if code, ok := trymap_enc(&cp932ext_encmap, c); ok {
			out.outbyte(0, int(code>>8))
			out.outbyte(1, int(code&0xff))
		} else if code, ok := trymap_enc(&jisxcommon_encmap, c); ok {
			if code&0x8000 != 0 { // MSB set: JIS X 0212
				return 1
			}
			// JIS X 0208
			c1 := int(code >> 8)
			c2 := int(code & 0xff)
			if (c1-0x21)&1 != 0 {
				c2 = 0x5e + (c2 - 0x21)
			} else {
				c2 = c2 - 0x21
			}
			c1 = (c1 - 0x21) >> 1
			if c1 < 0x1f {
				out.outbyte(0, c1+0x81)
			} else {
				out.outbyte(0, c1+0xc1)
			}
			if c2 < 0x3f {
				out.outbyte(1, c2+0x40)
			} else {
				out.outbyte(1, c2+0x41)
			}
		} else if c >= 0xe000 && c < 0xe758 {
			// User-defined area
			c1 := int(c-0xe000) / 188
			c2 := int(c-0xe000) % 188
			out.outbyte(0, c1+0xf0)
			if c2 < 0x3f {
				out.outbyte(1, c2+0x40)
			} else {
				out.outbyte(1, c2+0x41)
			}
		} else {
			return 1
		}
		cjk_next(inpos, out, 1, 2)
	}
	return 0
}

func cp932_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
	for inleft > 0 {
		c := in.byte(0)

		if c <= 0x80 {
			if r := cjk_outchar(writer, rune(c)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		} else if c >= 0xa0 && c <= 0xdf {
			var outc rune
			if c == 0xa0 {
				outc = 0xf8f0 // half-width katakana
			} else {
				outc = 0xfec0 + rune(c)
			}
			if r := cjk_outchar(writer, outc); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		} else if c >= 0xfd { // && c <= 0xff
			// Windows compatibility
			if r := cjk_outchar(writer, 0xf8f1-0xfd+rune(c)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		}

		if inleft < 2 {
			return MBERR_TOOFEW
		}
		c2 := in.byte(1)

		if decoded, ok := trymap_dec(&cp932ext_decmap, c, c2); ok {
			if r := cjk_outchar(writer, decoded); r != 0 {
				return r
			}
		} else if (c >= 0x81 && c <= 0x9f) || (c >= 0xe0 && c <= 0xea) {
			if c2 < 0x40 || (c2 > 0x7e && c2 < 0x80) || c2 > 0xfc {
				return 1
			}
			if c < 0xe0 {
				c -= 0x81
			} else {
				c -= 0xc1
			}
			if c2 < 0x80 {
				c2 -= 0x40
			} else {
				c2 -= 0x41
			}
			c = 2*c + b2u8(c2 >= 0x5e) + 0x21
			if c2 < 0x5e {
				c2 += 0x21
			} else {
				c2 = c2 - 0x5e + 0x21
			}
			if decoded, ok := trymap_dec(&jisx0208_decmap, c, c2); ok {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
			} else {
				return 1
			}
		} else if c >= 0xf0 && c <= 0xf9 {
			if (c2 >= 0x40 && c2 <= 0x7e) || (c2 >= 0x80 && c2 <= 0xfc) {
				var lo int
				if c2 < 0x80 {
					lo = int(c2) - 0x40
				} else {
					lo = int(c2) - 0x41
				}
				if r := cjk_outchar(writer, 0xe000+188*rune(c-0xf0)+rune(lo)); r != 0 {
					return r
				}
			} else {
				return 1
			}
		} else {
			return 1
		}
		cjk_nextIn(in, &inleft, 2)
	}
	return 0
}

func b2u8(b bool) byte {
	if b {
		return 1
	}
	return 0
}

/* EUC-JIS-2004 codec (shared by euc_jis_2004 and euc_jisx0213) */

func euc_jis_2004_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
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

		insize := 1

		if c <= 0xffff {
			mapped := false
			if codecIs2000(codec) && (c == 0x9b1c || c == 0x4ff1 || c == 0x525d ||
				c == 0x541e || c == 0x5653 || c == 0x59f8 || c == 0x5c5b ||
				c == 0x5e77 || c == 0x7626 || c == 0x7e6b) {
				return 1
			}
			if codecIs2000(codec) && c == 0x9b1d {
				code = 0x8000 | 0x7d3b
				mapped = true
			}
			if !mapped {
				if mcode, ok := trymap_enc(&jisx0213_bmp_encmap, c); ok {
					code = mcode
					if code == MULTIC {
						if inlen-*inpos < 2 {
							if flags&MBENC_FLUSH != 0 {
								code = find_pairencmap(ucs2_t(c), 0, jisx0213_pair_encmap[:])
								if code == DBCINV {
									return 1
								}
							} else {
								return MBERR_TOOFEW
							}
						} else {
							c2 := cjk_inchar2(kind, data, *inpos)
							code = find_pairencmap(ucs2_t(c), ucs2_t(c2), jisx0213_pair_encmap[:])
							if code == DBCINV {
								code = find_pairencmap(ucs2_t(c), 0, jisx0213_pair_encmap[:])
								if code == DBCINV {
									return 1
								}
							} else if c2 != 0 {
								// Don't consume null char as part of pair
								insize = 2
							}
						}
					}
				} else if mcode, ok := trymap_enc(&jisxcommon_encmap, c); ok {
					code = mcode
				} else if c >= 0xff61 && c <= 0xff9f {
					// JIS X 0201 half-width katakana
					if !out.require(2) {
						return MBERR_TOOSMALL
					}
					out.outbyte(0, 0x8e)
					out.outbyte(1, int(c-0xfec0))
					cjk_next(inpos, out, 1, 2)
					continue
				} else if c == 0xff3c {
					// F/W REVERSE SOLIDUS (see NOTES)
					code = 0x2140
				} else if c == 0xff5e {
					// F/W TILDE (see NOTES)
					code = 0x2232
				} else {
					return 1
				}
			}
		} else if c>>16 == EMPBASE>>16 {
			if codecIs2000(codec) && c == 0x20b9f {
				return 1
			}
			if mcode, ok := trymap_enc(&jisx0213_emp_encmap, c&0xffff); ok {
				code = mcode
			} else {
				return insize
			}
		} else {
			return insize
		}

		if code&0x8000 != 0 {
			// Codeset 2
			if !out.require(3) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, 0x8f)
			out.outbyte(1, int(code>>8))
			out.outbyte(2, int(code&0xff)|0x80)
			cjk_next(inpos, out, insize, 3)
		} else {
			// Codeset 1
			if !out.require(2) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(code>>8)|0x80)
			out.outbyte(1, int(code&0xff)|0x80)
			cjk_next(inpos, out, insize, 2)
		}
	}
	return 0
}

func euc_jis_2004_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
	for inleft > 0 {
		c := in.byte(0)

		if c < 0x80 {
			if r := cjk_outchar(writer, rune(c)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		}

		if c == 0x8e {
			// JIS X 0201 half-width katakana
			if inleft < 2 {
				return MBERR_TOOFEW
			}
			c2 := in.byte(1)
			if c2 >= 0xa1 && c2 <= 0xdf {
				if r := cjk_outchar(writer, 0xfec0+rune(c2)); r != 0 {
					return r
				}
				cjk_nextIn(in, &inleft, 2)
			} else {
				return 1
			}
		} else if c == 0x8f {
			if inleft < 3 {
				return MBERR_TOOFEW
			}
			c2 := in.byte(1) ^ 0x80
			c3 := in.byte(2) ^ 0x80

			// JIS X 0213 Plane 2 or JIS X 0212 (see NOTES)
			if codecIs2000(codec) && c2 == 0x7d && c3 == 0x3b {
				if r := cjk_outchar(writer, 0x9b1d); r != 0 {
					return r
				}
			} else if decoded, ok := trymap_dec(&jisx0213_2_bmp_decmap, c2, c3); ok {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
			} else if code, ok := trymap_dec(&jisx0213_2_emp_decmap, c2, c3); ok {
				if r := cjk_outchar(writer, EMPBASE|code); r != 0 {
					return r
				}
				cjk_nextIn(in, &inleft, 3)
				continue
			} else if decoded, ok := trymap_dec(&jisx0212_decmap, c2, c3); ok {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
			} else {
				return 1
			}
			cjk_nextIn(in, &inleft, 3)
		} else {
			if inleft < 2 {
				return MBERR_TOOFEW
			}
			c ^= 0x80
			c2 := in.byte(1) ^ 0x80

			// JIS X 0213 Plane 1
			if codecIs2000(codec) && ((c == 0x2e && c2 == 0x21) ||
				(c == 0x2f && c2 == 0x7e) || (c == 0x4f && c2 == 0x54) ||
				(c == 0x4f && c2 == 0x7e) || (c == 0x74 && c2 == 0x27) ||
				(c == 0x7e && c2 == 0x7a) || (c == 0x7e && c2 == 0x7b) ||
				(c == 0x7e && c2 == 0x7c) || (c == 0x7e && c2 == 0x7d) ||
				(c == 0x7e && c2 == 0x7e)) {
				return 2
			} else if c == 0x21 && c2 == 0x40 {
				if r := cjk_outchar(writer, 0xff3c); r != 0 {
					return r
				}
			} else if c == 0x22 && c2 == 0x32 {
				if r := cjk_outchar(writer, 0xff5e); r != 0 {
					return r
				}
			} else if decoded, ok := trymap_dec(&jisx0208_decmap, c, c2); ok {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
			} else if decoded, ok := trymap_dec(&jisx0213_1_bmp_decmap, c, c2); ok {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
			} else if code, ok := trymap_dec(&jisx0213_1_emp_decmap, c, c2); ok {
				if r := cjk_outchar(writer, EMPBASE|code); r != 0 {
					return r
				}
				cjk_nextIn(in, &inleft, 2)
				continue
			} else if code, ok := trymap_dec_wide(&jisx0213_pair_decmap, c, c2); ok {
				if r := cjk_outchar2(writer, code>>16, code&0xffff); r != 0 {
					return r
				}
				cjk_nextIn(in, &inleft, 2)
				continue
			} else {
				return 1
			}
			cjk_nextIn(in, &inleft, 2)
		}
	}
	return 0
}

/* EUC-JP codec */

func euc_jp_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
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

		if mcode, ok := trymap_enc(&jisxcommon_encmap, c); ok {
			code = mcode
		} else if c >= 0xff61 && c <= 0xff9f {
			// JIS X 0201 half-width katakana
			if !out.require(2) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, 0x8e)
			out.outbyte(1, int(c-0xfec0))
			cjk_next(inpos, out, 1, 2)
			continue
		} else if c == 0xff3c { // FULL-WIDTH REVERSE SOLIDUS
			code = 0x2140
		} else if c == 0xa5 { // YEN SIGN
			if !out.require(1) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, 0x5c)
			cjk_next(inpos, out, 1, 1)
			continue
		} else if c == 0x203e { // OVERLINE
			if !out.require(1) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, 0x7e)
			cjk_next(inpos, out, 1, 1)
			continue
		} else {
			return 1
		}

		if code&0x8000 != 0 {
			// JIS X 0212
			if !out.require(3) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, 0x8f)
			out.outbyte(1, int(code>>8))
			out.outbyte(2, int(code&0xff)|0x80)
			cjk_next(inpos, out, 1, 3)
		} else {
			// JIS X 0208
			if !out.require(2) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(code>>8)|0x80)
			out.outbyte(1, int(code&0xff)|0x80)
			cjk_next(inpos, out, 1, 2)
		}
	}
	return 0
}

func euc_jp_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
	for inleft > 0 {
		c := in.byte(0)

		if c < 0x80 {
			if r := cjk_outchar(writer, rune(c)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		}

		if c == 0x8e {
			// JIS X 0201 half-width katakana
			if inleft < 2 {
				return MBERR_TOOFEW
			}
			c2 := in.byte(1)
			if c2 >= 0xa1 && c2 <= 0xdf {
				if r := cjk_outchar(writer, 0xfec0+rune(c2)); r != 0 {
					return r
				}
				cjk_nextIn(in, &inleft, 2)
			} else {
				return 1
			}
		} else if c == 0x8f {
			if inleft < 3 {
				return MBERR_TOOFEW
			}
			c2 := in.byte(1)
			c3 := in.byte(2)
			// JIS X 0212
			if decoded, ok := trymap_dec(&jisx0212_decmap, c2^0x80, c3^0x80); ok {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
				cjk_nextIn(in, &inleft, 3)
			} else {
				return 1
			}
		} else {
			if inleft < 2 {
				return MBERR_TOOFEW
			}
			c2 := in.byte(1)
			// JIS X 0208
			if c == 0xa1 && c2 == 0xc0 {
				// FULL-WIDTH REVERSE SOLIDUS
				if r := cjk_outchar(writer, 0xff3c); r != 0 {
					return r
				}
			} else if decoded, ok := trymap_dec(&jisx0208_decmap, c^0x80, c2^0x80); ok {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
			} else {
				return 1
			}
			cjk_nextIn(in, &inleft, 2)
		}
	}
	return 0
}

/* SHIFT_JIS codec */

func shift_jis_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
	for *inpos < inlen {
		c := cjk_inchar1(kind, data, *inpos)
		var code DBCHAR

		if c < 0x80 {
			code = DBCHAR(c)
		} else if c == 0x00a5 {
			code = 0x5c // YEN SIGN
		} else if c == 0x203e {
			code = 0x7e // OVERLINE
		} else if c >= 0xff61 && c <= 0xff9f {
			code = DBCHAR(c - 0xfec0)
		} else if c > 0xffff {
			return 1
		} else {
			code = NOCHAR
		}

		if code < 0x80 || (code >= 0xa1 && code <= 0xdf) {
			if !out.require(1) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(code))
			cjk_next(inpos, out, 1, 1)
			continue
		}

		if !out.require(2) {
			return MBERR_TOOSMALL
		}

		if code == NOCHAR {
			var ok bool
			if code, ok = trymap_enc(&jisxcommon_encmap, c); !ok {
				if c == 0xff3c {
					code = 0x2140 // FULL-WIDTH REVERSE SOLIDUS
				} else {
					return 1
				}
			} else if code&0x8000 != 0 { // MSB set: JIS X 0212
				return 1
			}
		}

		c1 := int(code >> 8)
		c2 := int(code & 0xff)
		if (c1-0x21)&1 != 0 {
			c2 = 0x5e + (c2 - 0x21)
		} else {
			c2 = c2 - 0x21
		}
		c1 = (c1 - 0x21) >> 1
		if c1 < 0x1f {
			out.outbyte(0, c1+0x81)
		} else {
			out.outbyte(0, c1+0xc1)
		}
		if c2 < 0x3f {
			out.outbyte(1, c2+0x40)
		} else {
			out.outbyte(1, c2+0x41)
		}
		cjk_next(inpos, out, 1, 2)
	}
	return 0
}

func shift_jis_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
	for inleft > 0 {
		c := in.byte(0)

		if c < 0x80 {
			if r := cjk_outchar(writer, rune(c)); r != 0 {
				return r
			}
		} else if c >= 0xa1 && c <= 0xdf {
			if r := cjk_outchar(writer, 0xfec0+rune(c)); r != 0 {
				return r
			}
		} else if (c >= 0x81 && c <= 0x9f) || (c >= 0xe0 && c <= 0xea) {
			if inleft < 2 {
				return MBERR_TOOFEW
			}
			c2 := in.byte(1)
			if c2 < 0x40 || (c2 > 0x7e && c2 < 0x80) || c2 > 0xfc {
				return 1
			}
			var c1 byte
			if c < 0xe0 {
				c1 = c - 0x81
			} else {
				c1 = c - 0xc1
			}
			if c2 < 0x80 {
				c2 -= 0x40
			} else {
				c2 -= 0x41
			}
			c1 = 2*c1 + b2u8(c2 >= 0x5e) + 0x21
			if c2 < 0x5e {
				c2 += 0x21
			} else {
				c2 = c2 - 0x5e + 0x21
			}

			if c1 == 0x21 && c2 == 0x40 {
				// FULL-WIDTH REVERSE SOLIDUS
				if r := cjk_outchar(writer, 0xff3c); r != 0 {
					return r
				}
				cjk_nextIn(in, &inleft, 2)
				continue
			}
			if decoded, ok := trymap_dec(&jisx0208_decmap, c1, c2); ok {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
				cjk_nextIn(in, &inleft, 2)
				continue
			}
			return 1
		} else {
			return 1
		}
		cjk_nextIn(in, &inleft, 1) // JIS X 0201
	}
	return 0
}

/* SHIFT_JIS-2004 codec (shared by shift_jis_2004 and shift_jisx0213) */

func shift_jis_2004_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
	for *inpos < inlen {
		c := cjk_inchar1(kind, data, *inpos)
		code := DBCHAR(NOCHAR)

		// JISX0201_ENCODE
		if c < 0x80 && c != 0x5c && c != 0x7e {
			code = DBCHAR(c)
		} else if c == 0x00a5 {
			code = 0x5c
		} else if c == 0x203e {
			code = 0x7e
		} else if c >= 0xff61 && c <= 0xff9f {
			code = DBCHAR(c - 0xfec0)
		}

		if code < 0x80 || (code >= 0xa1 && code <= 0xdf) {
			if !out.require(1) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(code))
			cjk_next(inpos, out, 1, 1)
			continue
		}

		if !out.require(2) {
			return MBERR_TOOSMALL
		}
		insize := 1

		if code == NOCHAR {
			if c <= 0xffff {
				mapped := false
				if codecIs2000(codec) && (c == 0x9b1c || c == 0x4ff1 || c == 0x525d ||
					c == 0x541e || c == 0x5653 || c == 0x59f8 || c == 0x5c5b ||
					c == 0x5e77 || c == 0x7626 || c == 0x7e6b) {
					return 1
				}
				if codecIs2000(codec) && c == 0x9b1d {
					code = 0x8000 | 0x7d3b
					mapped = true
				}
				if !mapped {
					if mcode, ok := trymap_enc(&jisx0213_bmp_encmap, c); ok {
						code = mcode
						if code == MULTIC {
							if inlen-*inpos < 2 {
								if flags&MBENC_FLUSH != 0 {
									code = find_pairencmap(ucs2_t(c), 0, jisx0213_pair_encmap[:])
									if code == DBCINV {
										return 1
									}
								} else {
									return MBERR_TOOFEW
								}
							} else {
								ch2 := cjk_inchar2(kind, data, *inpos)
								code = find_pairencmap(ucs2_t(c), ucs2_t(ch2), jisx0213_pair_encmap[:])
								if code == DBCINV {
									code = find_pairencmap(ucs2_t(c), 0, jisx0213_pair_encmap[:])
									if code == DBCINV {
										return 1
									}
								} else if ch2 != 0 {
									// Don't consume null char as part of pair
									insize = 2
								}
							}
						}
					} else if mcode, ok := trymap_enc(&jisxcommon_encmap, c); ok {
						// abandon JIS X 0212 codes
						if mcode&0x8000 != 0 {
							return 1
						}
						code = mcode
					} else {
						return 1
					}
				}
			} else if c>>16 == EMPBASE>>16 {
				if codecIs2000(codec) && c == 0x20b9f {
					return 1
				}
				if mcode, ok := trymap_enc(&jisx0213_emp_encmap, c&0xffff); ok {
					code = mcode
				} else {
					return insize
				}
			} else {
				return insize
			}
		}

		c1 := int(code >> 8)
		c2 := int(code&0xff) - 0x21

		if c1&0x80 != 0 {
			// Plane 2
			if c1 >= 0xee {
				c1 -= 0x87
			} else if c1 >= 0xac || c1 == 0xa8 {
				c1 -= 0x49
			} else {
				c1 -= 0x43
			}
		} else {
			// Plane 1
			c1 -= 0x21
		}

		if c1&1 != 0 {
			c2 += 0x5e
		}
		c1 >>= 1
		if c1 < 0x1f {
			out.outbyte(0, c1+0x81)
		} else {
			out.outbyte(0, c1+0xc1)
		}
		if c2 < 0x3f {
			out.outbyte(1, c2+0x40)
		} else {
			out.outbyte(1, c2+0x41)
		}
		cjk_next(inpos, out, insize, 2)
	}
	return 0
}

func shift_jis_2004_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
	for inleft > 0 {
		c := in.byte(0)

		// JISX0201_DECODE
		if c < 0x5c {
			if r := cjk_outchar(writer, rune(c)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		} else if c == 0x5c {
			if r := cjk_outchar(writer, 0x00a5); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		} else if c < 0x7e {
			if r := cjk_outchar(writer, rune(c)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		} else if c == 0x7e {
			if r := cjk_outchar(writer, 0x203e); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		} else if c == 0x7f {
			if r := cjk_outchar(writer, 0x7f); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		} else if c >= 0xa1 && c <= 0xdf {
			if r := cjk_outchar(writer, 0xfec0+rune(c)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			continue
		} else if (c >= 0x81 && c <= 0x9f) || (c >= 0xe0 && c <= 0xfc) {
			if inleft < 2 {
				return MBERR_TOOFEW
			}
			c2 := in.byte(1)
			if c2 < 0x40 || (c2 > 0x7e && c2 < 0x80) || c2 > 0xfc {
				return 1
			}
			var c1 byte
			if c < 0xe0 {
				c1 = c - 0x81
			} else {
				c1 = c - 0xc1
			}
			if c2 < 0x80 {
				c2 -= 0x40
			} else {
				c2 -= 0x41
			}
			c1 = 2*c1 + b2u8(c2 >= 0x5e)
			if c2 < 0x5e {
				c2 += 0x21
			} else {
				c2 = c2 - 0x5e + 0x21
			}

			if c1 < 0x5e { // Plane 1
				c1 += 0x21
				if codecIs2000(codec) && ((c1 == 0x2e && c2 == 0x21) ||
					(c1 == 0x2f && c2 == 0x7e) || (c1 == 0x4f && c2 == 0x54) ||
					(c1 == 0x4f && c2 == 0x7e) || (c1 == 0x74 && c2 == 0x27) ||
					(c1 == 0x7e && c2 == 0x7a) || (c1 == 0x7e && c2 == 0x7b) ||
					(c1 == 0x7e && c2 == 0x7c) || (c1 == 0x7e && c2 == 0x7d) ||
					(c1 == 0x7e && c2 == 0x7e)) {
					return 2
				} else if decoded, ok := trymap_dec(&jisx0208_decmap, c1, c2); ok {
					if r := cjk_outchar(writer, decoded); r != 0 {
						return r
					}
				} else if decoded, ok := trymap_dec(&jisx0213_1_bmp_decmap, c1, c2); ok {
					if r := cjk_outchar(writer, decoded); r != 0 {
						return r
					}
				} else if code, ok := trymap_dec(&jisx0213_1_emp_decmap, c1, c2); ok {
					if r := cjk_outchar(writer, EMPBASE|code); r != 0 {
						return r
					}
				} else if code, ok := trymap_dec_wide(&jisx0213_pair_decmap, c1, c2); ok {
					if r := cjk_outchar2(writer, code>>16, code&0xffff); r != 0 {
						return r
					}
				} else {
					return 1
				}
				cjk_nextIn(in, &inleft, 2)
			} else { // Plane 2
				if c1 >= 0x67 {
					c1 += 0x07
				} else if c1 >= 0x63 || c1 == 0x5f {
					c1 -= 0x37
				} else {
					c1 -= 0x3d
				}

				if codecIs2000(codec) && c1 == 0x7d && c2 == 0x3b {
					if r := cjk_outchar(writer, 0x9b1d); r != 0 {
						return r
					}
				} else if decoded, ok := trymap_dec(&jisx0213_2_bmp_decmap, c1, c2); ok {
					if r := cjk_outchar(writer, decoded); r != 0 {
						return r
					}
				} else if code, ok := trymap_dec(&jisx0213_2_emp_decmap, c1, c2); ok {
					if r := cjk_outchar(writer, EMPBASE|code); r != 0 {
						return r
					}
					cjk_nextIn(in, &inleft, 2)
					continue
				} else {
					return 1
				}
				cjk_nextIn(in, &inleft, 2)
			}
			continue
		} else {
			return 1
		}
	}
	return 0
}

// codecIs2000 reports whether the codec config is the 2000 emulation
// config of CODEC_CUSTOM("euc_jisx0213", 2000, ...).
func codecIs2000(codec *MultibyteCodec) bool {
	v, ok := codec.config.(int)
	return ok && v == 2000
}

var (
	cjkCodecShiftJIS      = &MultibyteCodec{encoding: "shift_jis", encode: shift_jis_encode, decode: shift_jis_decode}
	cjkCodecCP932         = &MultibyteCodec{encoding: "cp932", encode: cp932_encode, decode: cp932_decode}
	cjkCodecEucJP         = &MultibyteCodec{encoding: "euc_jp", encode: euc_jp_encode, decode: euc_jp_decode}
	cjkCodecShiftJIS2004  = &MultibyteCodec{encoding: "shift_jis_2004", encode: shift_jis_2004_encode, decode: shift_jis_2004_decode}
	cjkCodecEucJIS2004    = &MultibyteCodec{encoding: "euc_jis_2004", encode: euc_jis_2004_encode, decode: euc_jis_2004_decode}
	cjkCodecEucJISX0213   = &MultibyteCodec{encoding: "euc_jisx0213", config: 2000, encode: euc_jis_2004_encode, decode: euc_jis_2004_decode}
	cjkCodecShiftJISX0213 = &MultibyteCodec{encoding: "shift_jisx0213", config: 2000, encode: shift_jis_2004_encode, decode: shift_jis_2004_decode}
)

func init() {
	cjkCodecLists["_codecs_jp"] = []*MultibyteCodec{
		cjkCodecShiftJIS, cjkCodecCP932, cjkCodecEucJP,
		cjkCodecShiftJIS2004, cjkCodecEucJIS2004,
		cjkCodecEucJISX0213, cjkCodecShiftJISX0213,
	}
	cjkMappingLists["_codecs_jp"] = []*dbcs_map{
		{charset: "jisx0208", decmap: &jisx0208_decmap},
		{charset: "jisx0212", decmap: &jisx0212_decmap},
		{charset: "jisxcommon", encmap: &jisxcommon_encmap},
		{charset: "jisx0213_1_bmp", decmap: &jisx0213_1_bmp_decmap},
		{charset: "jisx0213_2_bmp", decmap: &jisx0213_2_bmp_decmap},
		{charset: "jisx0213_bmp", encmap: &jisx0213_bmp_encmap},
		{charset: "jisx0213_1_emp", decmap: &jisx0213_1_emp_decmap},
		{charset: "jisx0213_2_emp", decmap: &jisx0213_2_emp_decmap},
		{charset: "jisx0213_emp", encmap: &jisx0213_emp_encmap},
		{charset: "jisx0213_pair", encmap: &jisx0213_pair_encmap, decmap: &jisx0213_pair_decmap},
		{charset: "cp932ext", encmap: &cp932ext_encmap, decmap: &cp932ext_decmap},
	}
	PyImport_AppendInittab("_codecs_jp", cjkModuleInit("_codecs_jp"))
}
