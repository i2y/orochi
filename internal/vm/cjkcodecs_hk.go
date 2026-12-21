// Translates Modules/cjkcodecs/_codecs_hk.c of CPython 3.15.3: Hong
// Kong's big5hkscs codec. orochi: the big5 maps that C imports from
// _codecs_tw are the static tables of cjkcodecs_tw.go.

package vm

func big5hkscs_codec_init(codec *MultibyteCodec) int {
	return 0
}

// There are four possible pair unicode -> big5hkscs maps as in HKSCS
// 2004.
var big5hkscs_pairenc_table = [4]DBCHAR{0x8862, 0x8864, 0x88a3, 0x88a5}

func big5hkscs_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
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

		insize := 1
		if !out.require(2) {
			return MBERR_TOOSMALL
		}
		var code DBCHAR
		if c < 0x10000 {
			mapped, ok := trymap_enc(&big5hkscs_bmp_encmap, c)
			if ok {
				code = mapped
				if code == MULTIC {
					var c2 rune
					if inlen-*inpos >= 2 {
						c2 = cjk_inchar2(kind, data, *inpos)
					} else {
						c2 = 0
					}
					if inlen-*inpos >= 2 && c2 <= 0xffff && (c&0xffdf) == 0x00ca && (c2&0xfff7) == 0x0304 {
						code = big5hkscs_pairenc_table[((c>>4)|(c2>>3))&3]
						insize = 2
					} else if inlen-*inpos < 2 && flags&MBENC_FLUSH == 0 {
						return MBERR_TOOFEW
					} else {
						if c == 0xca {
							code = 0x8866
						} else { // c == 0xea
							code = 0x88a7
						}
					}
				}
			} else if mapped, ok = trymap_enc(&big5_encmap, c); ok {
				code = mapped
			} else {
				return 1
			}
		} else if c < 0x20000 {
			return insize
		} else if c < 0x30000 {
			mapped, ok := trymap_enc(&big5hkscs_nonbmp_encmap, c&0xffff)
			if !ok {
				return insize
			}
			code = mapped
		} else {
			return insize
		}

		out.outbyte(0, int(code>>8))
		out.outbyte(1, int(code&0xff))
		cjk_next(inpos, out, insize, 2)
	}
	return 0
}

func BH2S(c1, c2 byte) int { return (int(c1)-0x87)*(0xfe-0x40+1) + (int(c2) - 0x40) }

func big5hkscs_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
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
		if 0xc6 > c || c > 0xc8 || (c < 0xc7 && c2 < 0xa1) {
			if decoded, ok := trymap_dec(&big5_decmap, c, c2); ok {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
				cjk_nextIn(in, &inleft, 2)
				continue
			}
		}

		if decoded, ok := trymap_dec(&big5hkscs_decmap, c, c2); ok {
			s := BH2S(c, c2)
			var hintbase []byte
			if BH2S(0x87, 0x40) <= s && s <= BH2S(0xa0, 0xfe) {
				hintbase = big5hkscs_phint_0[:]
				s -= BH2S(0x87, 0x40)
			} else if BH2S(0xc6, 0xa1) <= s && s <= BH2S(0xc8, 0xfe) {
				hintbase = big5hkscs_phint_12130[:]
				s -= BH2S(0xc6, 0xa1)
			} else if BH2S(0xf9, 0xd6) <= s && s <= BH2S(0xfe, 0xfe) {
				hintbase = big5hkscs_phint_21924[:]
				s -= BH2S(0xf9, 0xd6)
			} else {
				return MBERR_INTERNAL
			}
			if hintbase[s>>3]&(1<<(s&7)) != 0 {
				if r := cjk_outchar(writer, decoded|0x20000); r != 0 {
					return r
				}
			} else {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
			}
			cjk_nextIn(in, &inleft, 2)
			continue
		}

		switch (int(c) << 8) | int(c2) {
		case 0x8862:
			if r := cjk_outchar2(writer, 0x00ca, 0x0304); r != 0 {
				return r
			}
		case 0x8864:
			if r := cjk_outchar2(writer, 0x00ca, 0x030c); r != 0 {
				return r
			}
		case 0x88a3:
			if r := cjk_outchar2(writer, 0x00ea, 0x0304); r != 0 {
				return r
			}
		case 0x88a5:
			if r := cjk_outchar2(writer, 0x00ea, 0x030c); r != 0 {
				return r
			}
		default:
			return 1
		}
		cjk_nextIn(in, &inleft, 2) // all decoded code points are pairs, above
	}
	return 0
}

var cjkCodecBig5HKSCS = &MultibyteCodec{
	encoding: "big5hkscs", codecinit: big5hkscs_codec_init,
	encode: big5hkscs_encode, decode: big5hkscs_decode,
}

func init() {
	cjkCodecLists["_codecs_hk"] = []*MultibyteCodec{cjkCodecBig5HKSCS}
	cjkMappingLists["_codecs_hk"] = []*dbcs_map{
		{charset: "big5hkscs", decmap: &big5hkscs_decmap},
		{charset: "big5hkscs_bmp", encmap: &big5hkscs_bmp_encmap},
		{charset: "big5hkscs_nonbmp", encmap: &big5hkscs_nonbmp_encmap},
	}
	PyImport_AppendInittab("_codecs_hk", cjkModuleInit("_codecs_hk"))
}
