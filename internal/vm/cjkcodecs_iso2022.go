// Translates Modules/cjkcodecs/_codecs_iso2022.c of CPython 3.15.3: the
// ISO-2022 codecs iso2022_kr, iso2022_jp, iso2022_jp_1, iso2022_jp_2,
// iso2022_jp_2004, iso2022_jp_3 and iso2022_jp_ext.
//
// orochi: C imports the charset mapping tables of _codecs_kr, _codecs_jp
// and _codecs_cn through capsules in each designation initializer; here
// they are the static generated tables, so the initializers are no-ops.

package vm

/* STATE

   state->c[0-3]

    00000000
    ||^^^^^|
    |+-----+----  G0-3 Character Set
    +-----------  Is G0-3 double byte?

   state->c[4]

    00000000
          ||
          |+----  Locked-Shift?
          +-----  ESC Throughout
*/

const (
	isoESC = 0x1b
	isoSO  = 0x0e
	isoSI  = 0x0f
	isoLF  = 0x0a
)

const MAX_ESCSEQLEN = 16

const (
	CHARSET_ISO8859_1       = 'A'
	CHARSET_ASCII           = 'B'
	CHARSET_ISO8859_7       = 'F'
	CHARSET_JISX0201_K      = 'I'
	CHARSET_JISX0201_R      = 'J'
	CHARSET_GB2312          = 'A' | CHARSET_DBCS
	CHARSET_JISX0208        = 'B' | CHARSET_DBCS
	CHARSET_KSX1001         = 'C' | CHARSET_DBCS
	CHARSET_JISX0212        = 'D' | CHARSET_DBCS
	CHARSET_GB2312_8565     = 'E' | CHARSET_DBCS
	CHARSET_CNS11643_1      = 'G' | CHARSET_DBCS
	CHARSET_CNS11643_2      = 'H' | CHARSET_DBCS
	CHARSET_JISX0213_2000_1 = 'O' | CHARSET_DBCS
	CHARSET_JISX0213_2      = 'P' | CHARSET_DBCS
	CHARSET_JISX0213_2004_1 = 'Q' | CHARSET_DBCS
	CHARSET_JISX0208_O      = '@' | CHARSET_DBCS

	CHARSET_DBCS = 0x80
)

func ESCMARK(mark byte) byte { return mark & 0x7f }

func IS_ESCEND(c byte) bool { return c >= 'A' && c <= 'Z' || c == '@' }
func IS_ISO2022ESC(c2 byte) bool {
	return c2 == '(' || c2 == ')' || c2 == '$' || c2 == '.' || c2 == '&'
}

const (
	MAP_UNMAPPABLE     = 0xFFFF
	MAP_MULTIPLE_AVAIL = 0xFFFE // for JIS X 0213
)

const (
	F_SHIFTED       = 0x01
	F_ESCTHROUGHOUT = 0x02
)

// iso2022 config flags.
const (
	NO_SHIFT         = 0x01
	USE_G2           = 0x02
	USE_JISX0208_EXT = 0x04
)

type iso2022Designation struct {
	mark    byte
	plane   byte
	width   byte
	decoder func(codec *MultibyteCodec, data []byte) rune
	encoder func(codec *MultibyteCodec, data []rune, length *int) DBCHAR
}

type iso2022Config struct {
	flags        int
	designations []*iso2022Designation
}

func iso2022conf(codec *MultibyteCodec) *iso2022Config {
	return codec.config.(*iso2022Config)
}

/* iso-2022 codec implementation */

func iso2022_encode_init(state *MultibyteCodec_State, codec *MultibyteCodec) int {
	state.c[4] = 0 // STATE_CLEARFLAGS
	state.c[0] = CHARSET_ASCII
	state.c[1] = CHARSET_ASCII
	return 0
}

func iso2022_encode_reset(state *MultibyteCodec_State, codec *MultibyteCodec, out *cjkOut) int {
	if state.c[4]&F_SHIFTED != 0 {
		if !out.require(1) {
			return MBERR_TOOSMALL
		}
		out.outbyte(0, isoSI)
		out.advance(1)
		state.c[4] &^= F_SHIFTED
	}
	if state.c[0] != CHARSET_ASCII {
		if !out.require(3) {
			return MBERR_TOOSMALL
		}
		out.outbyte(0, isoESC)
		out.outbyte(1, '(')
		out.outbyte(2, 'B')
		out.advance(3)
	}
	return iso2022_encode_init(state, codec)
}

func iso2022_encode(state *MultibyteCodec_State, codec *MultibyteCodec, kind int, data string, inpos *int, inlen int, out *cjkOut, flags int) int {
	config := iso2022conf(codec)
	for *inpos < inlen {
		c := cjk_inchar1(kind, data, *inpos)

		if c < 0x80 {
			if state.c[0] != CHARSET_ASCII {
				if !out.require(3) {
					return MBERR_TOOSMALL
				}
				out.outbyte(0, isoESC)
				out.outbyte(1, '(')
				out.outbyte(2, 'B')
				state.c[0] = CHARSET_ASCII
				out.advance(3)
			}
			if state.c[4]&F_SHIFTED != 0 {
				if !out.require(1) {
					return MBERR_TOOSMALL
				}
				out.outbyte(0, isoSI)
				state.c[4] &^= F_SHIFTED
				out.advance(1)
			}
			if !out.require(1) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(c))
			cjk_next(inpos, out, 1, 1)
			continue
		}

		insize := 1
		encoded := DBCHAR(MAP_UNMAPPABLE)
		var dsg *iso2022Designation
		for _, d := range config.designations {
			buf := []rune{c, 0}
			length := 1
			encoded = d.encoder(codec, buf, &length)
			if encoded == MAP_MULTIPLE_AVAIL {
				// this implementation won't work for pair
				// of non-bmp characters.
				if inlen-*inpos < 2 {
					if flags&MBENC_FLUSH == 0 {
						return MBERR_TOOFEW
					}
					length = -1
				} else {
					buf[1] = cjk_inchar2(kind, data, *inpos)
					length = 2
				}
				encoded = d.encoder(codec, buf, &length)
				if encoded != MAP_UNMAPPABLE {
					insize = length
					dsg = d
					break
				}
			} else if encoded != MAP_UNMAPPABLE {
				dsg = d
				break
			}
		}
		if dsg == nil {
			return 1
		}

		switch dsg.plane {
		case 0: // G0
			if state.c[4]&F_SHIFTED != 0 {
				if !out.require(1) {
					return MBERR_TOOSMALL
				}
				out.outbyte(0, isoSI)
				state.c[4] &^= F_SHIFTED
				out.advance(1)
			}
			if state.c[0] != dsg.mark {
				if dsg.width == 1 {
					if !out.require(3) {
						return MBERR_TOOSMALL
					}
					out.outbyte(0, isoESC)
					out.outbyte(1, '(')
					out.outbyte(2, int(ESCMARK(dsg.mark)))
					state.c[0] = dsg.mark
					out.advance(3)
				} else if dsg.mark == CHARSET_JISX0208 {
					if !out.require(3) {
						return MBERR_TOOSMALL
					}
					out.outbyte(0, isoESC)
					out.outbyte(1, '$')
					out.outbyte(2, int(ESCMARK(dsg.mark)))
					state.c[0] = dsg.mark
					out.advance(3)
				} else {
					if !out.require(4) {
						return MBERR_TOOSMALL
					}
					out.outbyte(0, isoESC)
					out.outbyte(1, '$')
					out.outbyte(2, '(')
					out.outbyte(3, int(ESCMARK(dsg.mark)))
					state.c[0] = dsg.mark
					out.advance(4)
				}
			}
		case 1: // G1
			if state.c[1] != dsg.mark {
				if dsg.width == 1 {
					if !out.require(3) {
						return MBERR_TOOSMALL
					}
					out.outbyte(0, isoESC)
					out.outbyte(1, ')')
					out.outbyte(2, int(ESCMARK(dsg.mark)))
					state.c[1] = dsg.mark
					out.advance(3)
				} else {
					if !out.require(4) {
						return MBERR_TOOSMALL
					}
					out.outbyte(0, isoESC)
					out.outbyte(1, '$')
					out.outbyte(2, ')')
					out.outbyte(3, int(ESCMARK(dsg.mark)))
					state.c[1] = dsg.mark
					out.advance(4)
				}
			}
			if state.c[4]&F_SHIFTED == 0 {
				if !out.require(1) {
					return MBERR_TOOSMALL
				}
				out.outbyte(0, isoSO)
				state.c[4] |= F_SHIFTED
				out.advance(1)
			}
		default: // G2 and G3 is not supported: no encoding in
			// CJKCodecs are using them yet
			return MBERR_INTERNAL
		}

		if dsg.width == 1 {
			if !out.require(1) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(encoded))
			out.advance(1)
		} else {
			if !out.require(2) {
				return MBERR_TOOSMALL
			}
			out.outbyte(0, int(encoded>>8))
			out.outbyte(1, int(encoded&0xff))
			out.advance(2)
		}
		*inpos += insize
	}
	return 0
}

func iso2022_decode_init(state *MultibyteCodec_State, codec *MultibyteCodec) int {
	state.c[4] = 0
	state.c[0] = CHARSET_ASCII
	state.c[1] = CHARSET_ASCII
	state.c[2] = CHARSET_ASCII
	return 0
}

func iso2022_decode_reset(state *MultibyteCodec_State, codec *MultibyteCodec) int {
	return iso2022_decode_init(state, codec)
}

// iso2022processesc is iso2022processesc. It returns 0 when the escape
// sequence was consumed, or the error code.
func iso2022processesc(codec *MultibyteCodec, state *MultibyteCodec_State,
	in *cjkIn, inleft *int) int {
	config := iso2022conf(codec)
	var charset, designation byte
	esclen := 0

	for i := 1; i < MAX_ESCSEQLEN; i++ {
		if i >= *inleft {
			return MBERR_TOOFEW
		}
		if IS_ESCEND(in.byte(i)) {
			esclen = i + 1
			break
		} else if config.flags&USE_JISX0208_EXT != 0 && i+1 < *inleft &&
			in.byte(i) == '&' && in.byte(i+1) == '@' {
			i += 2
		}
	}

	switch esclen {
	case 0:
		return 1 // unterminated escape sequence
	case 3:
		if in.byte(1) == '$' {
			charset = in.byte(2) | CHARSET_DBCS
			designation = 0
		} else {
			charset = in.byte(2)
			if in.byte(1) == '(' {
				designation = 0
			} else if in.byte(1) == ')' {
				designation = 1
			} else if config.flags&USE_G2 != 0 && in.byte(1) == '.' {
				designation = 2
			} else {
				return 3
			}
		}
	case 4:
		if in.byte(1) != '$' {
			return 4
		}
		charset = in.byte(3) | CHARSET_DBCS
		if in.byte(2) == '(' {
			designation = 0
		} else if in.byte(2) == ')' {
			designation = 1
		} else {
			return 4
		}
	case 6: // designation with prefix
		if config.flags&USE_JISX0208_EXT != 0 &&
			in.byte(3) == isoESC && in.byte(4) == '$' &&
			in.byte(5) == 'B' {
			charset = 'B' | CHARSET_DBCS
			designation = 0
		} else {
			return 6
		}
	default:
		return esclen
	}

	// raise error when the charset is not designated to this plane for
	// this encoding (ASCII is only ever designated to G0)
	if charset != CHARSET_ASCII {
		found := false
		for _, dsg := range config.designations {
			if dsg.mark == charset && dsg.plane == designation {
				found = true
				break
			}
		}
		if !found {
			return esclen
		}
	} else if designation != 0 {
		return esclen
	}

	state.c[designation] = charset
	*inleft -= esclen
	in.advance(esclen)
	return 0
}

// iso8859_7_decode is the ISO8859_7_DECODE macro: it decodes c or reports
// no mapping.
func iso8859_7_decode(c byte) (rune, bool) {
	if c < 0xa0 {
		return rune(c), true
	} else if c < 0xc0 && (0x288f3bc9&(1<<(c-0xa0))) != 0 {
		return rune(c), true
	} else if c >= 0xb4 && c <= 0xfe && (c >= 0xd4 || (0xbffffd77&(1<<(c-0xb4))) != 0) {
		return 0x02d0 + rune(c), true
	} else if c == 0xa1 {
		return 0x2018, true
	} else if c == 0xa2 {
		return 0x2019, true
	} else if c == 0xaf {
		return 0x2015, true
	}
	return 0, false
}

func iso2022processg2(codec *MultibyteCodec, state *MultibyteCodec_State,
	in *cjkIn, inleft *int, writer *PyUnicodeWriter) int {
	// not written to use encoder, decoder functions because only few
	// encodings use G2 designations in CJKCodecs
	c3 := in.byte(2)
	if state.c[2] == CHARSET_ISO8859_1 {
		if c3 < 0x80 {
			if r := cjk_outchar(writer, rune(c3)+0x80); r != 0 {
				return r
			}
		} else {
			return 3
		}
	} else if state.c[2] == CHARSET_ISO8859_7 {
		if decoded, ok := iso8859_7_decode(c3 ^ 0x80); ok {
			if r := cjk_outchar(writer, decoded); r != 0 {
				return r
			}
		} else {
			return 3
		}
	} else if state.c[2] == CHARSET_ASCII {
		if c3&0x80 != 0 {
			return 3
		} else {
			if r := cjk_outchar(writer, rune(c3)); r != 0 {
				return r
			}
		}
	} else {
		return MBERR_INTERNAL
	}

	in.advance(3)
	*inleft -= 3
	return 0
}

func iso2022_decode(state *MultibyteCodec_State, codec *MultibyteCodec, in *cjkIn, inleft int, writer *PyUnicodeWriter) int {
	config := iso2022conf(codec)
	var dsgcache *iso2022Designation

	for inleft > 0 {
		c := in.byte(0)

		if state.c[4]&F_ESCTHROUGHOUT != 0 {
			// ESC throughout mode:
			// for non-iso2022 escape sequences
			if r := cjk_outchar(writer, rune(c)); r != 0 { // assume as ISO-8859-1
				return r
			}
			cjk_nextIn(in, &inleft, 1)
			if IS_ESCEND(c) {
				state.c[4] &^= F_ESCTHROUGHOUT
			}
			continue
		}

		bypass := false
		switch c {
		case isoESC:
			if inleft < 2 {
				return MBERR_TOOFEW
			}
			if IS_ISO2022ESC(in.byte(1)) {
				err := iso2022processesc(codec, state, in, &inleft)
				if err != 0 {
					return err
				}
			} else if config.flags&USE_G2 != 0 && in.byte(1) == 'N' { // SS2
				if inleft < 3 {
					return MBERR_TOOFEW
				}
				err := iso2022processg2(codec, state, in, &inleft, writer)
				if err != 0 {
					return err
				}
			} else {
				if r := cjk_outchar(writer, isoESC); r != 0 {
					return r
				}
				state.c[4] |= F_ESCTHROUGHOUT
				cjk_nextIn(in, &inleft, 1)
			}
		case isoSI:
			if config.flags&NO_SHIFT != 0 {
				bypass = true
				break
			}
			state.c[4] &^= F_SHIFTED
			cjk_nextIn(in, &inleft, 1)
		case isoSO:
			if config.flags&NO_SHIFT != 0 {
				bypass = true
				break
			}
			state.c[4] |= F_SHIFTED
			cjk_nextIn(in, &inleft, 1)
		case isoLF:
			state.c[4] &^= F_SHIFTED
			if r := cjk_outchar(writer, isoLF); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
		default:
			if c < 0x20 { // C0
				bypass = true
				break
			} else if c >= 0x80 {
				return 1
			}
			var charset byte
			if state.c[4]&F_SHIFTED != 0 {
				charset = state.c[1]
			} else {
				charset = state.c[0]
			}

			if charset == CHARSET_ASCII {
				bypass = true
				break
			}

			var dsg *iso2022Designation
			if dsgcache != nil && dsgcache.mark == charset {
				dsg = dsgcache
			} else {
				for _, d := range config.designations {
					if d.mark == charset {
						dsg = d
						break
					}
				}
				dsgcache = dsg
			}
			if dsg == nil {
				return 1
			}

			if inleft < int(dsg.width) {
				return MBERR_TOOFEW
			}
			decoded := dsg.decoder(codec, in.buf[in.pos:])
			if decoded == MAP_UNMAPPABLE {
				return int(dsg.width)
			}

			if decoded < 0x10000 {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
			} else if decoded < 0x30000 {
				if r := cjk_outchar(writer, decoded); r != 0 {
					return r
				}
			} else { // JIS X 0213 pairs
				if r := cjk_outchar2(writer, decoded>>16, decoded&0xffff); r != 0 {
					return r
				}
			}
			cjk_nextIn(in, &inleft, int(dsg.width))
		}
		if bypass {
			if r := cjk_outchar(writer, rune(c)); r != 0 {
				return r
			}
			cjk_nextIn(in, &inleft, 1)
		}
	}
	return 0
}

/* mapping access functions */

func ksx1001_decoder(codec *MultibyteCodec, data []byte) rune {
	if u, ok := trymap_dec(&ksx1001_decmap, data[0], data[1]); ok {
		return u
	}
	return MAP_UNMAPPABLE
}

func ksx1001_encoder(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	if data[0] < 0x10000 {
		if coded, ok := trymap_enc(&cp949_encmap, data[0]); ok {
			if coded&0x8000 == 0 {
				return coded
			}
		}
	}
	return MAP_UNMAPPABLE
}

func jisx0208_decoder(codec *MultibyteCodec, data []byte) rune {
	if data[0] == 0x21 && data[1] == 0x40 { // F/W REVERSE SOLIDUS
		return 0xff3c
	} else if u, ok := trymap_dec(&jisx0208_decmap, data[0], data[1]); ok {
		return u
	}
	return MAP_UNMAPPABLE
}

func jisx0208_encoder(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	if data[0] < 0x10000 {
		if data[0] == 0xff3c { // F/W REVERSE SOLIDUS
			return 0x2140
		} else if coded, ok := trymap_enc(&jisxcommon_encmap, data[0]); ok {
			if coded&0x8000 == 0 {
				return coded
			}
		}
	}
	return MAP_UNMAPPABLE
}

func jisx0212_decoder(codec *MultibyteCodec, data []byte) rune {
	if u, ok := trymap_dec(&jisx0212_decmap, data[0], data[1]); ok {
		return u
	}
	return MAP_UNMAPPABLE
}

func jisx0212_encoder(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	if data[0] < 0x10000 {
		if coded, ok := trymap_enc(&jisxcommon_encmap, data[0]); ok {
			if coded&0x8000 != 0 {
				return coded & 0x7fff
			}
		}
	}
	return MAP_UNMAPPABLE
}

func jisx0213_2000_1_decoder(codec *MultibyteCodec, data []byte) rune {
	c1, c2 := data[0], data[1]
	// EMULATE_JISX0213_2000_DECODE_PLANE1
	if (c1 == 0x2e && c2 == 0x21) || (c1 == 0x2f && c2 == 0x7e) ||
		(c1 == 0x4f && c2 == 0x54) || (c1 == 0x4f && c2 == 0x7e) ||
		(c1 == 0x74 && c2 == 0x27) || (c1 == 0x7e && c2 == 0x7a) ||
		(c1 == 0x7e && c2 == 0x7b) || (c1 == 0x7e && c2 == 0x7c) ||
		(c1 == 0x7e && c2 == 0x7d) || (c1 == 0x7e && c2 == 0x7e) {
		return MAP_UNMAPPABLE
	}
	if c1 == 0x21 && c2 == 0x40 { // F/W REVERSE SOLIDUS
		return 0xff3c
	} else if u, ok := trymap_dec(&jisx0208_decmap, c1, c2); ok {
		return u
	} else if u, ok := trymap_dec(&jisx0213_1_bmp_decmap, c1, c2); ok {
		return u
	} else if u, ok := trymap_dec(&jisx0213_1_emp_decmap, c1, c2); ok {
		return u | 0x20000
	} else if u, ok := trymap_dec_wide(&jisx0213_pair_decmap, c1, c2); ok {
		return u
	}
	return MAP_UNMAPPABLE
}

func jisx0213_2000_2_decoder(codec *MultibyteCodec, data []byte) rune {
	c1, c2 := data[0], data[1]
	// EMULATE_JISX0213_2000_DECODE_PLANE2_CHAR has no effect: C sets u to
	// U+9B1D for 0x7d3b, and then the map overwrites it.
	if u, ok := trymap_dec(&jisx0213_2_bmp_decmap, c1, c2); ok {
		return u
	} else if u, ok := trymap_dec(&jisx0213_2_emp_decmap, c1, c2); ok {
		return u | 0x20000
	}
	return MAP_UNMAPPABLE
}

func jisx0213_2004_1_decoder(codec *MultibyteCodec, data []byte) rune {
	c1, c2 := data[0], data[1]
	if c1 == 0x21 && c2 == 0x40 { // F/W REVERSE SOLIDUS
		return 0xff3c
	} else if u, ok := trymap_dec(&jisx0208_decmap, c1, c2); ok {
		return u
	} else if u, ok := trymap_dec(&jisx0213_1_bmp_decmap, c1, c2); ok {
		return u
	} else if u, ok := trymap_dec(&jisx0213_1_emp_decmap, c1, c2); ok {
		return u | 0x20000
	} else if u, ok := trymap_dec_wide(&jisx0213_pair_decmap, c1, c2); ok {
		return u
	}
	return MAP_UNMAPPABLE
}

func jisx0213_2004_2_decoder(codec *MultibyteCodec, data []byte) rune {
	c1, c2 := data[0], data[1]
	if u, ok := trymap_dec(&jisx0213_2_bmp_decmap, c1, c2); ok {
		return u
	} else if u, ok := trymap_dec(&jisx0213_2_emp_decmap, c1, c2); ok {
		return u | 0x20000
	}
	return MAP_UNMAPPABLE
}

// jisx0213_encoder is jisx0213_encoder; is2000 is the config == 2000 test
// of the emulation macros.
func jisx0213_encoder(data []rune, length *int, is2000 bool) DBCHAR {
	switch *length {
	case 1: // first character
		if data[0] >= 0x10000 {
			if data[0]>>16 == 0x20000>>16 {
				// EMULATE_JISX0213_2000_ENCODE_EMP
				if is2000 && data[0] == 0x20b9f {
					return MAP_UNMAPPABLE
				}
				if coded, ok := trymap_enc(&jisx0213_emp_encmap, data[0]&0xffff); ok {
					return coded
				}
			}
			return MAP_UNMAPPABLE
		}

		// EMULATE_JISX0213_2000_ENCODE_BMP
		if is2000 && (data[0] == 0x9b1c || data[0] == 0x4ff1 || data[0] == 0x525d ||
			data[0] == 0x541e || data[0] == 0x5653 || data[0] == 0x59f8 ||
			data[0] == 0x5c5b || data[0] == 0x5e77 || data[0] == 0x7626 ||
			data[0] == 0x7e6b) {
			return MAP_UNMAPPABLE
		}
		if is2000 && data[0] == 0x9b1d {
			return 0x8000 | 0x7d3b
		}
		if coded, ok := trymap_enc(&jisx0213_bmp_encmap, data[0]); ok {
			if coded == MULTIC {
				return MAP_MULTIPLE_AVAIL
			}
			return coded
		} else if coded, ok := trymap_enc(&jisxcommon_encmap, data[0]); ok {
			if coded&0x8000 != 0 {
				return MAP_UNMAPPABLE
			}
			return coded
		}
		return MAP_UNMAPPABLE

	case 2: // second character of unicode pair
		if data[1] != 0 { // Don't consume null char as part of pair
			coded := find_pairencmap(ucs2_t(data[0]), data[1], jisx0213_pair_encmap[:])
			if coded != DBCINV {
				return coded
			}
		}
		fallthrough

	case -1: // flush unterminated
		*length = 1
		coded := find_pairencmap(ucs2_t(data[0]), 0, jisx0213_pair_encmap[:])
		if coded == DBCINV {
			return MAP_UNMAPPABLE
		}
		return coded
	}
	return MAP_UNMAPPABLE
}

func jisx0213_2000_1_encoder(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	coded := jisx0213_encoder(data, length, true)
	if coded == MAP_UNMAPPABLE || coded == MAP_MULTIPLE_AVAIL {
		return coded
	} else if coded&0x8000 != 0 {
		return MAP_UNMAPPABLE
	}
	return coded
}

func jisx0213_2000_1_encoder_paironly(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	ilength := *length
	coded := jisx0213_encoder(data, length, true)
	switch ilength {
	case 1:
		if coded == MAP_MULTIPLE_AVAIL {
			return MAP_MULTIPLE_AVAIL
		}
		return MAP_UNMAPPABLE
	case 2:
		if *length != 2 {
			return MAP_UNMAPPABLE
		}
		return coded
	}
	return MAP_UNMAPPABLE
}

func jisx0213_2000_2_encoder(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	coded := jisx0213_encoder(data, length, true)
	if coded == MAP_UNMAPPABLE || coded == MAP_MULTIPLE_AVAIL {
		return coded
	} else if coded&0x8000 != 0 {
		return coded & 0x7fff
	}
	return MAP_UNMAPPABLE
}

func jisx0213_2004_1_encoder(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	coded := jisx0213_encoder(data, length, false)
	if coded == MAP_UNMAPPABLE || coded == MAP_MULTIPLE_AVAIL {
		return coded
	} else if coded&0x8000 != 0 {
		return MAP_UNMAPPABLE
	}
	return coded
}

func jisx0213_2004_1_encoder_paironly(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	ilength := *length
	coded := jisx0213_encoder(data, length, false)
	switch ilength {
	case 1:
		if coded == MAP_MULTIPLE_AVAIL {
			return MAP_MULTIPLE_AVAIL
		}
		return MAP_UNMAPPABLE
	case 2:
		if *length != 2 {
			return MAP_UNMAPPABLE
		}
		return coded
	}
	return MAP_UNMAPPABLE
}

func jisx0213_2004_2_encoder(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	coded := jisx0213_encoder(data, length, false)
	if coded == MAP_UNMAPPABLE || coded == MAP_MULTIPLE_AVAIL {
		return coded
	} else if coded&0x8000 != 0 {
		return coded & 0x7fff
	}
	return MAP_UNMAPPABLE
}

func jisx0201_r_decoder(codec *MultibyteCodec, data []byte) rune {
	c := data[0]
	if c < 0x5c {
		return rune(c)
	} else if c == 0x5c {
		return 0x00a5
	} else if c < 0x7e {
		return rune(c)
	} else if c == 0x7e {
		return 0x203e
	} else if c == 0x7f {
		return 0x7f
	}
	return MAP_UNMAPPABLE
}

func jisx0201_r_encoder(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	c := data[0]
	if c < 0x80 && c != 0x5c && c != 0x7e {
		return DBCHAR(c)
	} else if c == 0x00a5 {
		return 0x5c
	} else if c == 0x203e {
		return 0x7e
	}
	return MAP_UNMAPPABLE
}

func jisx0201_k_decoder(codec *MultibyteCodec, data []byte) rune {
	c := data[0] ^ 0x80
	if c >= 0xa1 && c <= 0xdf {
		return 0xfec0 + rune(c)
	}
	return MAP_UNMAPPABLE
}

func jisx0201_k_encoder(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	c := data[0]
	if c >= 0xff61 && c <= 0xff9f {
		return DBCHAR(c-0xfec0) - 0x80
	}
	return MAP_UNMAPPABLE
}

func gb2312_decoder_iso(codec *MultibyteCodec, data []byte) rune {
	if u, ok := trymap_dec(&gb2312_decmap, data[0], data[1]); ok {
		return u
	}
	return MAP_UNMAPPABLE
}

func gb2312_encoder_iso(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	if data[0] < 0x10000 {
		if coded, ok := trymap_enc(&gbcommon_encmap, data[0]); ok {
			if coded&0x8000 == 0 {
				return coded
			}
		}
	}
	return MAP_UNMAPPABLE
}

func dummy_decoder(codec *MultibyteCodec, data []byte) rune {
	return MAP_UNMAPPABLE
}

func dummy_encoder(codec *MultibyteCodec, data []rune, length *int) DBCHAR {
	return MAP_UNMAPPABLE
}

/* registry tables */

var (
	regKSX1001_G0      = &iso2022Designation{CHARSET_KSX1001, 0, 2, ksx1001_decoder, ksx1001_encoder}
	regKSX1001_G1      = &iso2022Designation{CHARSET_KSX1001, 1, 2, ksx1001_decoder, ksx1001_encoder}
	regJISX0201_R      = &iso2022Designation{CHARSET_JISX0201_R, 0, 1, jisx0201_r_decoder, jisx0201_r_encoder}
	regJISX0201_K      = &iso2022Designation{CHARSET_JISX0201_K, 0, 1, jisx0201_k_decoder, jisx0201_k_encoder}
	regJISX0208        = &iso2022Designation{CHARSET_JISX0208, 0, 2, jisx0208_decoder, jisx0208_encoder}
	regJISX0208_O      = &iso2022Designation{CHARSET_JISX0208_O, 0, 2, jisx0208_decoder, jisx0208_encoder}
	regJISX0212        = &iso2022Designation{CHARSET_JISX0212, 0, 2, jisx0212_decoder, jisx0212_encoder}
	regJISX0213_2000_1 = &iso2022Designation{CHARSET_JISX0213_2000_1, 0, 2,
		jisx0213_2000_1_decoder, jisx0213_2000_1_encoder}
	regJISX0213_2000_1_PAIRONLY = &iso2022Designation{CHARSET_JISX0213_2000_1, 0, 2,
		jisx0213_2000_1_decoder, jisx0213_2000_1_encoder_paironly}
	regJISX0213_2000_2 = &iso2022Designation{CHARSET_JISX0213_2, 0, 2,
		jisx0213_2000_2_decoder, jisx0213_2000_2_encoder}
	regJISX0213_2004_1 = &iso2022Designation{CHARSET_JISX0213_2004_1, 0, 2,
		jisx0213_2004_1_decoder, jisx0213_2004_1_encoder}
	regJISX0213_2004_1_PAIRONLY = &iso2022Designation{CHARSET_JISX0213_2004_1, 0, 2,
		jisx0213_2004_1_decoder, jisx0213_2004_1_encoder_paironly}
	regJISX0213_2004_2 = &iso2022Designation{CHARSET_JISX0213_2, 0, 2,
		jisx0213_2004_2_decoder, jisx0213_2004_2_encoder}
	regGB2312    = &iso2022Designation{CHARSET_GB2312, 0, 2, gb2312_decoder_iso, gb2312_encoder_iso}
	regISO8859_1 = &iso2022Designation{CHARSET_ISO8859_1, 2, 1, dummy_decoder, dummy_encoder}
	regISO8859_7 = &iso2022Designation{CHARSET_ISO8859_7, 2, 1, dummy_decoder, dummy_encoder}
)

var (
	iso2022_kr_config = &iso2022Config{
		flags:        0,
		designations: []*iso2022Designation{regKSX1001_G1},
	}
	iso2022_jp_config = &iso2022Config{
		flags:        NO_SHIFT | USE_JISX0208_EXT,
		designations: []*iso2022Designation{regJISX0208, regJISX0201_R, regJISX0208_O},
	}
	iso2022_jp_1_config = &iso2022Config{
		flags:        NO_SHIFT | USE_JISX0208_EXT,
		designations: []*iso2022Designation{regJISX0208, regJISX0212, regJISX0201_R, regJISX0208_O},
	}
	iso2022_jp_2_config = &iso2022Config{
		flags: NO_SHIFT | USE_G2 | USE_JISX0208_EXT,
		designations: []*iso2022Designation{regJISX0208, regJISX0212, regKSX1001_G0,
			regGB2312, regJISX0201_R, regJISX0208_O, regISO8859_1, regISO8859_7},
	}
	iso2022_jp_2004_config = &iso2022Config{
		flags: NO_SHIFT | USE_JISX0208_EXT,
		designations: []*iso2022Designation{regJISX0213_2004_1_PAIRONLY, regJISX0208,
			regJISX0213_2004_1, regJISX0213_2004_2},
	}
	iso2022_jp_3_config = &iso2022Config{
		flags: NO_SHIFT | USE_JISX0208_EXT,
		designations: []*iso2022Designation{regJISX0213_2000_1_PAIRONLY, regJISX0208,
			regJISX0213_2000_1, regJISX0213_2000_2},
	}
	iso2022_jp_ext_config = &iso2022Config{
		flags:        NO_SHIFT | USE_JISX0208_EXT,
		designations: []*iso2022Designation{regJISX0208, regJISX0212, regJISX0201_R, regJISX0201_K, regJISX0208_O},
	}
)

func iso2022codec(encoding string, config *iso2022Config) *MultibyteCodec {
	return &MultibyteCodec{
		encoding: encoding,
		config:   config,
		encode:   iso2022_encode,
		encinit:  iso2022_encode_init,
		encreset: iso2022_encode_reset,
		decode:   iso2022_decode,
		decinit:  iso2022_decode_init,
		decreset: iso2022_decode_reset,
	}
}

func init() {
	cjkCodecLists["_codecs_iso2022"] = []*MultibyteCodec{
		iso2022codec("iso2022_kr", iso2022_kr_config),
		iso2022codec("iso2022_jp", iso2022_jp_config),
		iso2022codec("iso2022_jp_1", iso2022_jp_1_config),
		iso2022codec("iso2022_jp_2", iso2022_jp_2_config),
		iso2022codec("iso2022_jp_2004", iso2022_jp_2004_config),
		iso2022codec("iso2022_jp_3", iso2022_jp_3_config),
		iso2022codec("iso2022_jp_ext", iso2022_jp_ext_config),
	}
	cjkMappingLists["_codecs_iso2022"] = nil // no mapping table here
	PyImport_AppendInittab("_codecs_iso2022", cjkModuleInit("_codecs_iso2022"))
}
