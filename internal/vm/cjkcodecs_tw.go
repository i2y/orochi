// Translates Modules/cjkcodecs/_codecs_tw.c of CPython 3.15.3: the
// Taiwan codecs big5 and cp950.

package vm

/* BIG5 codec */

func big5_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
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
		code, ok := trymap_enc(&big5_encmap, c)
		if !ok {
			return 1
		}
		out.outbyte(0, int(code>>8))
		out.outbyte(1, int(code&0xff))
		cjk_next(inpos, out, 1, 2)
	}
	return 0
}

func big5_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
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
		if decoded, ok := trymap_dec(&big5_decmap, c, in.byte(1)); ok {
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

/* CP950 codec */

func cp950_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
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
		code, ok := trymap_enc(&cp950ext_encmap, c)
		if !ok {
			code, ok = trymap_enc(&big5_encmap, c)
		}
		if !ok {
			return 1
		}
		out.outbyte(0, int(code>>8))
		out.outbyte(1, int(code&0xff))
		cjk_next(inpos, out, 1, 2)
	}
	return 0
}

func cp950_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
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
		if decoded, ok = trymap_dec(&cp950ext_decmap, c, in.byte(1)); !ok {
			decoded, ok = trymap_dec(&big5_decmap, c, in.byte(1))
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

var (
	cjkCodecBig5  = &MultibyteCodec{encoding: "big5", encode: big5_encode, decode: big5_decode}
	cjkCodecCP950 = &MultibyteCodec{encoding: "cp950", encode: cp950_encode, decode: cp950_decode}
)

func init() {
	cjkCodecLists["_codecs_tw"] = []*MultibyteCodec{cjkCodecBig5, cjkCodecCP950}
	cjkMappingLists["_codecs_tw"] = []*dbcs_map{
		{charset: "big5", encmap: &big5_encmap, decmap: &big5_decmap},
		{charset: "cp950ext", encmap: &cp950ext_encmap, decmap: &cp950ext_decmap},
	}
	PyImport_AppendInittab("_codecs_tw", cjkModuleInit("_codecs_tw"))
}
