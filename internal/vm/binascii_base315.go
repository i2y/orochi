// Translates the base encodings added to Modules/binascii.c of CPython
// 3.15.3, and the 3.15 forms of its base64 and hexadecimal decoders.

package vm

import "encoding/binary"

const table_b2a_base85 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz!#$%&()*+-;<=>?@^_`{|}~"
const table_b2a_base85_a85 = "!\"#$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_`abcdefghijklmnopqrstu"
const table_b2a_base32 = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

const BASE85_A85_PREFIX = '<'
const BASE85_A85_AFFIX = '~'
const BASE85_A85_SUFFIX = '>'
const BASE85_A85_Z = 0x00000000
const BASE85_A85_Y = 0x20202020
const BASE32_PAD = '='

var pow85 = [5]uint32{1, 85, 7225, 614125, 52200625}

// reverseAlphabetTable makes C's 256-byte reverse table of alphabet.
func reverseAlphabetTable(alphabet string, padchar int) [256]byte {
	var out [256]byte
	for i := range out {
		out[i] = 0xff
	}
	for i := 0; i < len(alphabet); i++ {
		out[alphabet[i]] = byte(i)
	}
	if padchar >= 0 {
		out[byte(padchar)] = byte(len(alphabet))
	}
	return out
}

var table_a2b_base85 = reverseAlphabetTable(table_b2a_base85, -1)
var table_a2b_base85_a85 = reverseAlphabetTable(table_b2a_base85_a85, -1)
var table_a2b_base32 = reverseAlphabetTable(table_b2a_base32, BASE32_PAD)

// table_b2a_base32_bytes is table_b2a_base32 as the array that the
// encoder indexes with a masked 5-bit value, without a bounds check.
var table_b2a_base32_bytes = [32]byte([]byte(table_b2a_base32))

// get_reverse_table is get_reverse_table of binascii.c: the cached reverse
// table of alphabet, whose length must be size.
func get_reverse_table(ts *ThreadState, module Value, alphabet Value, size int, padchar int) Value {
	state := get_binascii_state(ts, module)
	if state == nil {
		return NULL
	}
	if PyBytes_GET_SIZE(alphabet) != size {
		PyErr_Format(ts, PyExc_ValueError, "alphabet must have length %d", size)
		return NULL
	}
	var reverse_table Value
	if PyDict_GetItemRef(ts, state.reverse_table_cache, alphabet, &reverse_table) < 0 {
		return NULL
	}
	if reverse_table.IsNULL() {
		in := PyBytes_AS_STRING(alphabet)
		var out [256]byte
		for i := range out {
			out[i] = 0xff
		}
		for i := 0; i < size; i++ {
			out[in[i]] = byte(i)
		}
		if padchar >= 0 {
			out[byte(padchar)] = byte(size)
		}
		reverse_table = PyBytes_FromStringAndSizeNULL(ts, 256)
		if reverse_table.IsNULL() {
			return NULL
		}
		copy(bytesData(reverse_table), out[:])
		if PyDict_SetItem(ts, state.reverse_table_cache, alphabet, reverse_table) < 0 {
			return NULL
		}
	} else if !PyBytes_Check(reverse_table) || PyBytes_GET_SIZE(reverse_table) != 256 {
		PyErr_SetString(ts, PyExc_RuntimeError, "Broken binascii cache")
		return NULL
	}
	return reverse_table
}

type ignorecache_t [32]byte

// ignorechar reports whether c is in ignorechars, with ignorecache_t's
// bit-cache of binascii.c.
func ignorechar(c byte, ignorechars *Py_buffer, ignorecache *ignorecache_t) bool {
	if ignorechars == nil {
		return false
	}
	bit := byte(1 << (c & 7))
	if ignorecache[c>>3]&bit != 0 {
		return true
	}
	for i := 0; i < ignorechars.Len; i++ {
		if ignorechars.Buf[i] == c {
			ignorecache[c>>3] |= bit
			return true
		}
	}
	return false
}

// wraplines inserts '\n' each width characters in data[:size], which must
// have room for the newlines, and returns the size including them.
func wraplines(data []byte, size int, width uint) int {
	if width == 0 || uint(size) <= width {
		return size
	}
	w := int(width)
	src := size
	newlines := (size - 1) / w
	n := size - newlines*w
	size += newlines
	dst := size
	for {
		src -= n
		if src == 0 {
			break
		}
		dst -= n
		copy(data[dst:dst+n], data[src:src+n])
		dst--
		data[dst] = '\n'
		n = w
	}
	return size
}

// binasciiWriter is the fixed-up output buffer of one of these encoders or
// decoders: CPython 3.15's PyBytesWriter, in orochi's positions-in-a-slice
// representation. The caller keeps it as a local value (var out
// binasciiWriter) and calls init, so that a call makes no heap object for
// it: its small buffer is part of the value, as C's is on the stack.
type binasciiWriter struct {
	writer _PyBytesWriter
	pos    int
}

// init is PyBytesWriter_Create(size) and PyBytesWriter_GetData: it makes
// the buffer of w for size bytes. It reports false with an exception set
// when it cannot.
func (w *binasciiWriter) init(ts *ThreadState, size int) bool {
	_PyBytesWriter_Init(&w.writer)
	pos := _PyBytesWriter_Alloc(ts, &w.writer, size)
	if pos < 0 {
		return false
	}
	w.pos = pos
	return true
}

// data is PyBytesWriter_GetData: the memory of the buffer, which the
// caller keeps in a local slice (a slice of the writer kept in the writer
// would make the writer escape to the heap).
func (w *binasciiWriter) data() []byte {
	return _PyBytesWriter_AsString(&w.writer)
}

func (w *binasciiWriter) finish(ts *ThreadState) Value {
	return _PyBytesWriter_Finish(ts, &w.writer, w.pos)
}

func (w *binasciiWriter) discard() {
	_PyBytesWriter_Dealloc(&w.writer)
}

/*
 * Fast base64 encoding/decoding helpers.
 *
 * Process complete groups without loop-carried dependencies.
 */

// base64_encode_fast encodes multiple complete 3-byte groups. It returns
// the number of input bytes processed (always a multiple of 3).
//
// orochi: base64_encode_trio and base64_decode_quad, static inline functions
// that Go does not inline, are written out in the loops.
func base64_encode_fast(in []byte, out []byte, table *[64]byte) int {
	n := len(in)
	// orochi: 6 bytes, the upper ones of a word, and their 8 characters at once.
	for len(in) >= 8 && len(out) >= 8 {
		v := binary.BigEndian.Uint64(in)
		binary.LittleEndian.PutUint64(out, uint64(table[v>>58])|uint64(table[v>>52&0x3f])<<8|
			uint64(table[v>>46&0x3f])<<16|uint64(table[v>>40&0x3f])<<24|
			uint64(table[v>>34&0x3f])<<32|uint64(table[v>>28&0x3f])<<40|
			uint64(table[v>>22&0x3f])<<48|uint64(table[v>>16&0x3f])<<56)
		in, out = in[6:], out[8:]
	}
	for len(in) >= 3 && len(out) >= 4 {
		// base64_encode_trio encodes 3 bytes into 4 base64 characters.
		trio, chars := (*[3]byte)(in), (*[4]byte)(out)
		combined := uint32(trio[0])<<16 | uint32(trio[1])<<8 | uint32(trio[2])
		chars[0] = table[(combined>>18)&0x3f]
		chars[1] = table[(combined>>12)&0x3f]
		chars[2] = table[(combined>>6)&0x3f]
		chars[3] = table[combined&0x3f]
		in, out = in[3:], out[4:]
	}
	return n - len(in)
}

// base64_decode_fast decodes multiple complete 4-character groups (no
// padding allowed). It returns the number of input characters processed.
// It stops at the first invalid character, padding, or incomplete group.
func base64_decode_fast(in []byte, out []byte, table *[256]byte) int {
	n := len(in)
	// orochi: 8 characters and their 6 bytes, the upper ones of a word, at once.
	// The two bytes behind them are written again by what follows, or are not
	// part of the result.
	for len(in) >= 8 && len(out) >= 8 {
		c := binary.LittleEndian.Uint64(in)
		v0, v1, v2, v3 := table[byte(c)], table[byte(c>>8)], table[byte(c>>16)], table[byte(c>>24)]
		v4, v5, v6, v7 := table[byte(c>>32)], table[byte(c>>40)], table[byte(c>>48)], table[byte(c>>56)]
		if (v0|v1|v2|v3|v4|v5|v6|v7)&0xc0 != 0 {
			break
		}
		binary.BigEndian.PutUint64(out, uint64(v0)<<58|uint64(v1)<<52|uint64(v2)<<46|uint64(v3)<<40|
			uint64(v4)<<34|uint64(v5)<<28|uint64(v6)<<22|uint64(v7)<<16)
		in, out = in[8:], out[6:]
	}
	for len(in) >= 4 && len(out) >= 3 {
		// base64_decode_quad decodes 4 base64 characters into 3 bytes.
		quad, bytes := (*[4]byte)(in), (*[3]byte)(out)
		v0, v1, v2, v3 := table[quad[0]], table[quad[1]], table[quad[2]], table[quad[3]]
		if (v0|v1|v2|v3)&0xc0 != 0 {
			break
		}
		bytes[0] = (v0 << 2) | (v1 >> 4)
		bytes[1] = (v1 << 4) | (v2 >> 2)
		bytes[2] = (v2 << 6) | v3
		in, out = in[4:], out[3:]
	}
	return n - len(in)
}

// binascii_a2b_base64_impl decodes a line of base64 data.
func binascii_a2b_base64_impl(ts *ThreadState, module Value, data *Py_buffer, strict_mode int,
	padded int, alphabet Value, ignorechars *Py_buffer, canonical int) Value {
	ascii := data.Buf[:data.Len] // C's ascii_data and ascii_len
	var state *binascii_state
	table_a2b := &table_a2b_base64_bytes
	var out binasciiWriter
	var bin_data int // C's pointer into the buffer, as a position
	var bin_data_start int
	var quad_pos int
	var leftchar byte
	var pads int
	var this_ch, v byte

	if strict_mode == -1 {
		if ignorechars.Len != 0 || ignorechars.Buf != nil {
			strict_mode = 1
		} else {
			strict_mode = 0
		}
	}
	if strict_mode == 0 || ignorechars.Len == 0 {
		ignorechars = nil
	}
	var ignorecache ignorecache_t

	if !alphabet.IsNULL() {
		table_obj := get_reverse_table(ts, module, alphabet, 64, BASE64_PAD)
		if table_obj.IsNULL() {
			return NULL
		}
		// get_reverse_table makes the table 256 bytes, or fails.
		table_a2b = (*[256]byte)(bytesData(table_obj))
	}

	/* Allocate the buffer */
	bin_len := (len(ascii) + 3) / 4 * 3 /* Upper bound, corrected later */
	if !out.init(ts, bin_len) {
		return NULL
	}
	buf := out.data()
	bin_data = out.pos
	bin_data_start = out.pos

fastpath:
	/* Fast path: use optimized decoder for complete quads.
	 * This works for both strict and non-strict mode for valid input.
	 * The fast path stops at padding, invalid chars, or incomplete groups.
	 */
	if len(ascii) >= 4 {
		fast_chars := base64_decode_fast(ascii, buf[bin_data:], table_a2b)
		if fast_chars > 0 {
			ascii = ascii[fast_chars:]
			bin_data += fast_chars / 4 * 3
		}
	}

	/* Slow path: handle remaining input (padding, invalid chars, partial groups) */
	quad_pos = 0
	leftchar = 0
	pads = 0
	for ; len(ascii) != 0; ascii = ascii[1:] {
		this_ch = ascii[0]

		/* Check for pad sequences and ignore
		** the invalid ones.
		 */
		if padded != 0 && this_ch == BASE64_PAD {
			pads++
			if quad_pos >= 2 && quad_pos+pads <= 4 {
				continue
			}
			// See RFC 4648, section 3.3: "specifications MAY ignore the
			// pad character, "=", treating it as non-alphabet data, if
			// it is present before the end of the encoded data" and
			// "the excess pad characters MAY also be ignored."
			if strict_mode == 0 || ignorechar(BASE64_PAD, ignorechars, &ignorecache) {
				continue
			}
			if quad_pos == 1 {
				/* Set an error below. */
				break
			}
			state = get_binascii_state(ts, module)
			if state != nil {
				msg := "Excess padding not allowed"
				if quad_pos == 0 && bin_data == bin_data_start {
					msg = "Leading padding not allowed"
				}
				PyErr_SetString(ts, asType(state.Error), msg)
			}
			goto error_end
		}

		v = table_a2b[this_ch]
		if v >= 64 {
			// See RFC 4648, section 3.3.
			if strict_mode != 0 && !ignorechar(this_ch, ignorechars, &ignorecache) {
				state = get_binascii_state(ts, module)
				if state != nil {
					msg := "Only base64 data is allowed"
					if this_ch == BASE64_PAD {
						msg = "Padding not allowed"
					}
					PyErr_SetString(ts, asType(state.Error), msg)
				}
				goto error_end
			}
			continue
		}

		// Characters that are not '=', in the middle of the padding, are
		// not allowed (except when they are). See RFC 4648, section 3.3.
		if pads != 0 && strict_mode != 0 &&
			!ignorechar(BASE64_PAD, ignorechars, &ignorecache) {
			state = get_binascii_state(ts, module)
			if state != nil {
				msg := "Discontinuous padding not allowed"
				if quad_pos+pads == 4 {
					msg = "Excess data after padding"
				}
				PyErr_SetString(ts, asType(state.Error), msg)
			}
			goto error_end
		}
		pads = 0

		switch quad_pos {
		case 0:
			quad_pos = 1
			leftchar = v
		case 1:
			quad_pos = 2
			buf[bin_data] = (leftchar << 2) | (v >> 4)
			bin_data++
			leftchar = v & 0x0f
		case 2:
			quad_pos = 3
			buf[bin_data] = (leftchar << 4) | (v >> 2)
			bin_data++
			leftchar = v & 0x03
		case 3:
			quad_pos = 0
			buf[bin_data] = (leftchar << 6) | v
			bin_data++
			leftchar = 0
			ascii = ascii[1:]
			goto fastpath
		}
	}

	if quad_pos == 1 {
		/* There is exactly one extra valid, non-padding, base64 character.
		** This is an invalid length, as there is no possible input that
		** could encoded into such a base64 string.
		 */
		state = get_binascii_state(ts, module)
		if state != nil {
			PyErr_Format(ts, asType(state.Error),
				"Invalid base64-encoded string: "+
					"number of data characters (%zd) cannot be 1 more "+
					"than a multiple of 4",
				(bin_data-bin_data_start)/3*4+1)
		}
		goto error_end
	}

	if padded != 0 && quad_pos != 0 && quad_pos+pads < 4 {
		state = get_binascii_state(ts, module)
		if state != nil {
			PyErr_SetString(ts, asType(state.Error), "Incorrect padding")
		}
		goto error_end
	}

	/* https://datatracker.ietf.org/doc/html/rfc4648.html#section-3.5
	 * Decoders MAY reject non-zero padding bits. */
	if canonical != 0 && leftchar != 0 {
		state = get_binascii_state(ts, module)
		if state != nil {
			PyErr_SetString(ts, asType(state.Error), "Non-zero padding bits")
		}
		goto error_end
	}

	out.pos = bin_data
	return out.finish(ts)

error_end:
	out.discard()
	return NULL
}

// binascii_b2a_base64_impl base64-codes a line of data.
func binascii_b2a_base64_impl(ts *ThreadState, module Value, data *Py_buffer, padded int,
	wrapcol uint, newline int, alphabet *Py_buffer) Value {
	table_b2a := &table_b2a_base64_bytes
	bin_data := data.Buf[:data.Len]
	bin_len := len(bin_data)

	if alphabet.Len != 0 || alphabet.Buf != nil {
		if alphabet.Len != 64 {
			PyErr_SetString(ts, PyExc_ValueError, "alphabet must have length 64")
			return NULL
		}
		table_b2a = (*[64]byte)(alphabet.Buf[:64])
	}
	/* Each group of 3 bytes (rounded up) gets encoded as 4 characters,
	 * not counting newlines.
	 * Note that 'b' gets encoded as 'Yg==' (1 in, 4 out).
	 *
	 * Use unsigned integer arithmetic to avoid signed integer overflow.
	 */
	out_len := (uint64(bin_len) + 2) / 3 * 4
	pads := (3 - bin_len%3) % 3 * 4 / 3
	if padded == 0 {
		out_len -= uint64(pads)
		pads = 0
	}
	if wrapcol != 0 && out_len != 0 {
		/* Each line should encode a whole number of bytes. */
		if wrapcol < 4 {
			wrapcol = 4
		} else {
			wrapcol = wrapcol / 4 * 4
		}
		out_len += (out_len - 1) / uint64(wrapcol)
	}
	if newline != 0 {
		out_len++
	}
	if out_len > uint64(maxSsize) {
		state := get_binascii_state(ts, module)
		if state == nil {
			return NULL
		}
		PyErr_SetString(ts, asType(state.Error), "Too much data for base64")
		return NULL
	}
	var out binasciiWriter
	if !out.init(ts, int(out_len)) {
		return NULL
	}
	buf := out.data()
	ascii_data := out.pos

	/* Use the optimized fast path for complete 3-byte groups */
	fast_bytes := base64_encode_fast(bin_data, buf[ascii_data:], table_b2a)
	bin_data = bin_data[fast_bytes:]
	ascii_data += (fast_bytes / 3) * 4
	bin_len -= fast_bytes

	/* Handle remaining 0-2 bytes */
	if bin_len == 1 {
		/* 1 byte remaining: produces 2 base64 chars + 2 padding */
		val := uint32(bin_data[0])
		buf[ascii_data] = table_b2a[(val>>2)&0x3f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val<<4)&0x3f]
		ascii_data++
	} else if bin_len == 2 {
		/* 2 bytes remaining: produces 3 base64 chars + 1 padding */
		val := uint32(bin_data[0])<<8 | uint32(bin_data[1])
		buf[ascii_data] = table_b2a[(val>>10)&0x3f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val>>4)&0x3f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val<<2)&0x3f]
		ascii_data++
	}
	for ; pads != 0; pads-- {
		buf[ascii_data] = BASE64_PAD
		ascii_data++
	}

	if wrapcol != 0 {
		start := out.pos
		ascii_data = start + wraplines(buf[start:], ascii_data-start, wrapcol)
	}
	if newline != 0 {
		buf[ascii_data] = '\n' /* Append a courtesy newline */
		ascii_data++
	}

	out.pos = ascii_data
	return out.finish(ts)
}

/*
 * Fast base32 encoding/decoding helpers.
 *
 * Analogous to the helpers for base64.
 */

// base32_encode_quint encodes 5 bytes into 8 base32 characters.
func base32_encode_quint(in []byte, out []byte, table *[32]byte) {
	_ = in[4]
	_ = out[7]
	combined := uint64(in[0])<<32 |
		uint64(in[1])<<24 |
		uint64(in[2])<<16 |
		uint64(in[3])<<8 |
		uint64(in[4])
	out[0] = table[(combined>>35)&0x1f]
	out[1] = table[(combined>>30)&0x1f]
	out[2] = table[(combined>>25)&0x1f]
	out[3] = table[(combined>>20)&0x1f]
	out[4] = table[(combined>>15)&0x1f]
	out[5] = table[(combined>>10)&0x1f]
	out[6] = table[(combined>>5)&0x1f]
	out[7] = table[combined&0x1f]
}

// base32_encode_fast encodes multiple complete 5-byte groups. It returns
// the number of input bytes processed (always a multiple of 5).
func base32_encode_fast(in []byte, out []byte, table *[32]byte) int {
	n_quints := len(in) / 5
	in_end := n_quints * 5

	in_pos, out_pos := 0, 0
	for in_pos < in_end {
		base32_encode_quint(in[in_pos:], out[out_pos:], table)
		in_pos += 5
		out_pos += 8
	}

	return n_quints * 5
}

// base32_decode_octa decodes 8 base32 characters into 5 bytes. It returns
// true on success, false if any character is invalid.
func base32_decode_octa(in []byte, out []byte, table *[256]byte) bool {
	_ = in[7]
	_ = out[4]
	v0 := table[in[0]]
	v1 := table[in[1]]
	v2 := table[in[2]]
	v3 := table[in[3]]
	v4 := table[in[4]]
	v5 := table[in[5]]
	v6 := table[in[6]]
	v7 := table[in[7]]

	if (v0|v1|v2|v3|v4|v5|v6|v7)&0xe0 != 0 {
		return false
	}

	out[0] = (v0 << 3) | (v1 >> 2)
	out[1] = (v1 << 6) | (v2 << 1) | (v3 >> 4)
	out[2] = (v3 << 4) | (v4 >> 1)
	out[3] = (v4 << 7) | (v5 << 2) | (v6 >> 3)
	out[4] = (v6 << 5) | v7
	return true
}

// base32_decode_fast decodes multiple complete 8-character groups (no
// padding allowed). It returns the number of input characters processed.
// It stops at the first invalid character, padding, or incomplete group.
func base32_decode_fast(in []byte, out []byte, table *[256]byte) int {
	n_quints := len(in) / 8
	var i int

	for i = 0; i < n_quints; i++ {
		if !base32_decode_octa(in[i*8:], out[i*5:], table) {
			break
		}
	}

	return i * 8
}

// binascii_a2b_base32_impl decodes a line of base32 data.
func binascii_a2b_base32_impl(ts *ThreadState, module Value, data *Py_buffer, padded int,
	alphabet Value, ignorechars *Py_buffer, canonical int) Value {
	ascii := data.Buf[:data.Len] // C's ascii_data and ascii_len
	var state *binascii_state
	table_a2b := &table_a2b_base32
	var out binasciiWriter
	var bin_data int // C's pointer into the buffer, as a position
	var bin_data_start int
	var leftchar byte
	var octa_pos int
	var pads int
	var this_ch, v byte

	if !alphabet.IsNULL() {
		table_obj := get_reverse_table(ts, module, alphabet, 32, BASE32_PAD)
		if table_obj.IsNULL() {
			return NULL
		}
		// get_reverse_table makes the table 256 bytes, or fails.
		table_a2b = (*[256]byte)(bytesData(table_obj))
	}

	if ignorechars.Len == 0 {
		ignorechars = nil
	}
	var ignorecache ignorecache_t

	/* Allocate output buffer. */
	bin_len := (len(ascii) + 7) / 8 * 5
	if !out.init(ts, bin_len) {
		return NULL
	}
	buf := out.data()
	bin_data = out.pos
	bin_data_start = out.pos

fastpath:
	/*
	 * Fast path: use optimized decoder for complete octas (groups of 8 bytes).
	 * The fast path stops at padding, invalid chars, or incomplete octas.
	 */
	if len(ascii) >= 8 {
		fast_chars := base32_decode_fast(ascii, buf[bin_data:], table_a2b)
		if fast_chars > 0 {
			ascii = ascii[fast_chars:]
			bin_data += fast_chars / 8 * 5
		}
	}

	/* Slow path: handle remaining input (padding, invalid chars, incomplete octas). */
	leftchar = 0
	octa_pos = 0
	pads = 0
	for ; len(ascii) != 0; ascii = ascii[1:] {
		this_ch = ascii[0]

		/* Check for pad sequences. They may only occur at certain positions. */
		if padded != 0 && this_ch == BASE32_PAD {
			pads++

			if (octa_pos == 2 || octa_pos == 4 || octa_pos == 5 || octa_pos == 7) &&
				octa_pos+pads <= 8 {
				continue
			}
			// See RFC 4648, section 3.3: "specifications MAY ignore the
			// pad character, "=", treating it as non-alphabet data, if
			// it is present before the end of the encoded data" and
			// "the excess pad characters MAY also be ignored."
			if ignorechar(BASE32_PAD, ignorechars, &ignorecache) {
				continue
			}
			if octa_pos == 1 || octa_pos == 3 || octa_pos == 6 {
				/* Set an error below. */
				break
			}
			state = get_binascii_state(ts, module)
			if state != nil {
				msg := "Excess padding not allowed"
				if octa_pos == 0 && bin_data == bin_data_start {
					msg = "Leading padding not allowed"
				}
				PyErr_SetString(ts, asType(state.Error), msg)
			}
			goto error
		}

		v = table_a2b[this_ch]
		if v >= 32 {
			// See RFC 4648, section 3.3.
			if !ignorechar(this_ch, ignorechars, &ignorecache) {
				state = get_binascii_state(ts, module)
				if state != nil {
					msg := "Only base32 data is allowed"
					if this_ch == BASE32_PAD {
						msg = "Padding not allowed"
					}
					PyErr_SetString(ts, asType(state.Error), msg)
				}
				goto error
			}
			continue
		}

		// Characters that are not '=', in the middle of the padding, are
		// not allowed (except when they are). See RFC 4648, section 3.3.
		if pads != 0 && !ignorechar(BASE32_PAD, ignorechars, &ignorecache) {
			state = get_binascii_state(ts, module)
			if state != nil {
				msg := "Discontinuous padding not allowed"
				if octa_pos+pads == 8 {
					msg = "Excess data after padding"
				}
				PyErr_SetString(ts, asType(state.Error), msg)
			}
			goto error
		}

		switch octa_pos {
		case 0:
			octa_pos = 1
			leftchar = v
		case 1:
			octa_pos = 2
			buf[bin_data] = (leftchar << 3) | (v >> 2)
			bin_data++
			leftchar = v & 0x03
		case 2:
			octa_pos = 3
			leftchar = (leftchar << 5) | v
		case 3:
			octa_pos = 4
			buf[bin_data] = (leftchar << 1) | (v >> 4)
			bin_data++
			leftchar = v & 0x0f
		case 4:
			octa_pos = 5
			buf[bin_data] = (leftchar << 4) | (v >> 1)
			bin_data++
			leftchar = v & 0x01
		case 5:
			octa_pos = 6
			leftchar = (leftchar << 5) | v
		case 6:
			octa_pos = 7
			buf[bin_data] = (leftchar << 2) | (v >> 3)
			bin_data++
			leftchar = v & 0x07
		case 7:
			octa_pos = 0
			buf[bin_data] = (leftchar << 5) | v
			bin_data++
			leftchar = 0
			ascii = ascii[1:]
			goto fastpath
		}
	}

	if octa_pos == 1 || octa_pos == 3 || octa_pos == 6 {
		state = get_binascii_state(ts, module)
		if state != nil {
			PyErr_Format(ts, asType(state.Error),
				"Invalid base32-encoded string: "+
					"number of data characters (%zd) "+
					"cannot be 1, 3, or 6 more than a multiple of 8",
				(bin_data-bin_data_start)/5*8+octa_pos)
		}
		goto error
	}

	if padded != 0 && octa_pos != 0 && octa_pos+pads < 8 {
		state = get_binascii_state(ts, module)
		if state != nil {
			PyErr_SetString(ts, asType(state.Error), "Incorrect padding")
		}
		goto error
	}

	/* https://datatracker.ietf.org/doc/html/rfc4648.html#section-3.5
	 * Decoders MAY reject non-zero padding bits. */
	if canonical != 0 && leftchar != 0 {
		state = get_binascii_state(ts, module)
		if state != nil {
			PyErr_SetString(ts, asType(state.Error), "Non-zero padding bits")
		}
		goto error
	}

	out.pos = bin_data
	return out.finish(ts)

error:
	out.discard()
	return NULL
}

// binascii_b2a_base32_impl base32-codes a line of data.
func binascii_b2a_base32_impl(ts *ThreadState, module Value, data *Py_buffer, padded int,
	wrapcol uint, alphabet *Py_buffer) Value {
	table_b2a := &table_b2a_base32_bytes
	bin_data := data.Buf[:data.Len]
	bin_len := len(bin_data)
	var state *binascii_state

	if alphabet.Len != 0 || alphabet.Buf != nil {
		if alphabet.Len != 32 {
			PyErr_SetString(ts, PyExc_ValueError, "alphabet must have length 32")
			return NULL
		}
		table_b2a = (*[32]byte)(alphabet.Buf[:32])
	}

	/*
	 * Each group of 5 bytes (rounded up) gets encoded as 8 characters.
	 * Use unsigned integer arithmetic to avoid signed integer overflow.
	 */
	ascii_len := (uint64(bin_len) + 4) / 5 * 8
	pads := (5 - bin_len%5) % 5 * 8 / 5
	if padded == 0 {
		ascii_len -= uint64(pads)
		pads = 0
	}
	if wrapcol != 0 && ascii_len != 0 {
		/* Each line should encode a whole number of bytes. */
		if wrapcol < 8 {
			wrapcol = 8
		} else {
			wrapcol = wrapcol / 8 * 8
		}
		ascii_len += (ascii_len - 1) / uint64(wrapcol)
	}
	if ascii_len > uint64(maxSsize) {
		state = get_binascii_state(ts, module)
		if state != nil {
			PyErr_SetString(ts, asType(state.Error), "Too much data for base32")
		}
		return NULL
	}
	var out binasciiWriter
	if !out.init(ts, int(ascii_len)) {
		return NULL
	}
	buf := out.data()
	ascii_data := out.pos

	/* Use the optimized fast path for complete 5-byte groups. */
	fast_bytes := base32_encode_fast(bin_data, buf[ascii_data:], table_b2a)
	bin_data = bin_data[fast_bytes:]
	ascii_data += (fast_bytes / 5) * 8
	bin_len -= fast_bytes

	/* Handle the remaining 0-4 bytes. */
	if bin_len == 1 {
		/* 1 byte remaining: produces 2 encoded + 6 padding chars. */
		val := uint32(bin_data[0])
		buf[ascii_data] = table_b2a[(val>>3)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val<<2)&0x1f]
		ascii_data++
	} else if bin_len == 2 {
		/* 2 bytes remaining: produces 4 encoded + 4 padding chars. */
		val := uint32(bin_data[0])<<8 | uint32(bin_data[1])
		buf[ascii_data] = table_b2a[(val>>11)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val>>6)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val>>1)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val<<4)&0x1f]
		ascii_data++
	} else if bin_len == 3 {
		/* 3 bytes remaining: produces 5 encoded + 3 padding chars. */
		val := uint32(bin_data[0])<<16 |
			uint32(bin_data[1])<<8 |
			uint32(bin_data[2])
		buf[ascii_data] = table_b2a[(val>>19)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val>>14)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val>>9)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val>>4)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val<<1)&0x1f]
		ascii_data++
	} else if bin_len == 4 {
		/* 4 bytes remaining: produces 7 encoded + 1 padding chars. */
		val := uint32(bin_data[0])<<24 |
			uint32(bin_data[1])<<16 |
			uint32(bin_data[2])<<8 |
			uint32(bin_data[3])
		buf[ascii_data] = table_b2a[(val>>27)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val>>22)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val>>17)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val>>12)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val>>7)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val>>2)&0x1f]
		ascii_data++
		buf[ascii_data] = table_b2a[(val<<3)&0x1f]
		ascii_data++
	}
	for ; pads != 0; pads-- {
		buf[ascii_data] = BASE32_PAD
		ascii_data++
	}

	if wrapcol != 0 && ascii_len != 0 {
		start := out.pos
		ascii_data = start + wraplines(buf[start:], ascii_data-start, wrapcol)
	}

	out.pos = ascii_data
	return out.finish(ts)
}

// binascii_a2b_ascii85_impl decodes Ascii85 data.
func binascii_a2b_ascii85_impl(ts *ThreadState, module Value, data *Py_buffer, foldspaces int,
	adobe int, ignorechars *Py_buffer, canonical int) Value {
	ascii := data.Buf[:data.Len]
	asciiPos := 0
	asciiLen := len(ascii)

	if adobe != 0 {
		if asciiLen < 2 || ascii[asciiLen-2] != BASE85_A85_AFFIX || ascii[asciiLen-1] != BASE85_A85_SUFFIX {
			if state := get_binascii_state(ts, module); state != nil {
				PyErr_SetString(ts, asType(state.Error),
					"Ascii85 encoded byte sequences must end with b'~>'")
			}
			return NULL
		}
		asciiLen -= 2
		if asciiLen >= 2 && ascii[0] == BASE85_A85_PREFIX && ascii[1] == BASE85_A85_AFFIX {
			asciiPos += 2
			asciiLen -= 2
		}
	}
	var ignorecache ignorecache_t

	countYZ := 0
	for i := 0; i < asciiLen; i++ {
		ch := ascii[asciiPos+i]
		if ch == 'y' || ch == 'z' {
			countYZ++
		}
	}
	binLen64 := (uint64(asciiLen-countYZ) + 4) / 5 * 4
	if uint64(countYZ) > (uint64(maxSsize)-binLen64)/4 {
		if state := get_binascii_state(ts, module); state != nil {
			PyErr_SetString(ts, asType(state.Error), "Too much Ascii85 data")
		}
		return NULL
	}
	binLen64 += uint64(countYZ) * 4
	var out binasciiWriter
	if !out.init(ts, int(binLen64)) {
		return NULL
	}
	buf := out.data()
	binPos := out.pos

	var leftchar uint32
	groupPos := 0
	fromZ := 0
	failed := false
	for asciiLen > 0 || groupPos != 0 {
		var thisCh byte
		var thisDigit byte
		if asciiLen > 0 {
			thisCh = ascii[asciiPos]
			thisDigit = table_a2b_base85_a85[thisCh]
		} else {
			thisDigit = 84
		}
		if thisDigit < 85 {
			if groupPos == 4 && (leftchar > uint32(^uint32(0))/85 || leftchar*85 > uint32(^uint32(0))-uint32(thisDigit)) {
				if state := get_binascii_state(ts, module); state != nil {
					PyErr_SetString(ts, asType(state.Error), "Ascii85 overflow")
				}
				failed = true
				break
			}
			leftchar = leftchar*85 + uint32(thisDigit)
			groupPos++
		} else if (thisCh == 'y' && foldspaces != 0) || thisCh == 'z' {
			if groupPos != 0 {
				if state := get_binascii_state(ts, module); state != nil {
					PyErr_Format(ts, asType(state.Error), "'%c' inside Ascii85 5-tuple", int(thisCh))
				}
				failed = true
				break
			}
			if thisCh == 'y' {
				leftchar = BASE85_A85_Y
			} else {
				leftchar = BASE85_A85_Z
			}
			if thisCh == 'z' {
				fromZ = 1
			}
			groupPos = 5
		} else if !ignorechar(thisCh, ignorechars, &ignorecache) {
			if state := get_binascii_state(ts, module); state != nil {
				PyErr_Format(ts, asType(state.Error), "Non-Ascii85 digit found: %c", int(thisCh))
			}
			failed = true
			break
		}

		if groupPos != 5 {
			asciiPos++
			asciiLen--
			continue
		}

		chunkLen := 4
		if asciiLen < 1 {
			chunkLen = 3 + asciiLen
		}
		if chunkLen == 0 {
			if state := get_binascii_state(ts, module); state != nil {
				PyErr_SetString(ts, asType(state.Error), "Incomplete Ascii85 group")
			}
			failed = true
			break
		}
		for i := 0; i < chunkLen; i++ {
			buf[binPos] = byte(leftchar >> (24 - 8*i))
			binPos++
		}

		if canonical != 0 {
			if chunkLen == 4 && leftchar == 0 && fromZ == 0 {
				if state := get_binascii_state(ts, module); state != nil {
					PyErr_SetString(ts, asType(state.Error),
						"Non-canonical encoding, use 'z' for all-zero groups")
				}
				failed = true
				break
			}
			if chunkLen < 4 {
				nPad := 4 - chunkLen
				canonicalTop := (leftchar >> (nPad * 8)) << (nPad * 8)
				if canonicalTop/pow85[nPad] != leftchar/pow85[nPad] {
					if state := get_binascii_state(ts, module); state != nil {
						PyErr_SetString(ts, asType(state.Error), "Non-zero padding bits")
					}
					failed = true
					break
				}
			}
		}

		fromZ = 0
		groupPos = 0
		leftchar = 0
		asciiPos++
		asciiLen--
	}

	if failed {
		out.discard()
		return NULL
	}
	out.pos = binPos
	return out.finish(ts)
}

// binascii_b2a_ascii85_impl Ascii85-encodes data.
func binascii_b2a_ascii85_impl(ts *ThreadState, module Value, data *Py_buffer, foldspaces int,
	wrapcol uint, pad int, adobe int) Value {
	input := data.Buf[:data.Len]
	binLen := len(input)
	if adobe != 0 && wrapcol == 1 {
		wrapcol = 2
	}

	outLen64 := (uint64(binLen) + 3) / 4 * 5
	if adobe != 0 {
		outLen64 += 4
	}
	if pad == 0 && binLen%4 != 0 {
		outLen64 -= uint64(4 - binLen%4)
	}
	if wrapcol != 0 && outLen64 != 0 && outLen64 <= uint64(maxSsize) {
		outLen64 += (outLen64 - 1) / uint64(wrapcol)
	}
	if outLen64 > uint64(maxSsize) {
		if state := get_binascii_state(ts, module); state != nil {
			PyErr_SetString(ts, asType(state.Error), "Too much data for Ascii85")
		}
		return NULL
	}
	var out binasciiWriter
	if !out.init(ts, int(outLen64)) {
		return NULL
	}
	buf := out.data()
	pos := out.pos

	if adobe != 0 {
		buf[pos] = BASE85_A85_PREFIX
		buf[pos+1] = BASE85_A85_AFFIX
		pos += 2
	}

	for len(input) >= 4 {
		leftchar := uint32(input[0])<<24 | uint32(input[1])<<16 | uint32(input[2])<<8 | uint32(input[3])
		if leftchar == BASE85_A85_Z {
			buf[pos] = 'z'
			pos++
		} else if foldspaces != 0 && leftchar == BASE85_A85_Y {
			buf[pos] = 'y'
			pos++
		} else {
			for i := 4; i >= 0; i-- {
				buf[pos+i] = table_b2a_base85_a85[leftchar%85]
				leftchar /= 85
			}
			pos += 5
		}
		input = input[4:]
	}

	if len(input) > 0 {
		var leftchar uint32
		for i := 0; i < 4; i++ {
			leftchar <<= 8
			if i < len(input) {
				leftchar |= uint32(input[i])
			}
		}
		if pad != 0 && leftchar == BASE85_A85_Z {
			buf[pos] = 'z'
			pos++
		} else {
			groupLen := len(input) + 1
			if pad != 0 {
				groupLen = 5
			}
			for i := 4; i >= 0; i-- {
				if i < groupLen {
					buf[pos+i] = table_b2a_base85_a85[leftchar%85]
				}
				leftchar /= 85
			}
			pos += groupLen
		}
	}

	if adobe != 0 {
		buf[pos] = BASE85_A85_AFFIX
		buf[pos+1] = BASE85_A85_SUFFIX
		pos += 2
	}
	if wrapcol != 0 && outLen64 != 0 {
		pos = wraplines(buf, pos, wrapcol)
		if adobe != 0 && buf[pos-2] == '\n' {
			buf[pos-3] = '\n'
			buf[pos-2] = BASE85_A85_AFFIX
		}
	}
	out.pos = pos
	return out.finish(ts)
}

// binascii_a2b_base85_impl decodes a line of Base85 data.
func binascii_a2b_base85_impl(ts *ThreadState, module Value, data *Py_buffer,
	alphabet Value, ignorechars *Py_buffer, canonical int) Value {
	ascii := data.Buf[:data.Len]
	asciiLen := len(ascii)
	asciiPos := 0
	tableA2B := table_a2b_base85[:]
	if !alphabet.IsNULL() {
		tableObj := get_reverse_table(ts, module, alphabet, 85, -1)
		if tableObj.IsNULL() {
			return NULL
		}
		tableA2B = []byte(PyBytes_AS_STRING(tableObj))
	}
	if ignorechars.Len == 0 {
		ignorechars = nil
	}
	var ignorecache ignorecache_t

	var out binasciiWriter
	if !out.init(ts, (asciiLen+4)/5*4) {
		return NULL
	}
	buf := out.data()
	binPos := out.pos
	var leftchar uint32
	groupPos := 0
	failed := false
	for asciiLen > 0 || groupPos != 0 {
		var thisCh byte
		var thisDigit byte
		if asciiLen > 0 {
			thisCh = ascii[asciiPos]
			thisDigit = tableA2B[thisCh]
		} else {
			thisDigit = 84
		}
		if thisDigit < 85 {
			if groupPos == 4 && (leftchar > uint32(^uint32(0))/85 || leftchar*85 > uint32(^uint32(0))-uint32(thisDigit)) {
				if state := get_binascii_state(ts, module); state != nil {
					PyErr_Format(ts, asType(state.Error),
						"Base85 overflow in hunk starting at byte %zd",
						(data.Len-asciiLen)/5*5)
				}
				failed = true
				break
			}
			leftchar = leftchar*85 + uint32(thisDigit)
			groupPos++
		} else if !ignorechar(thisCh, ignorechars, &ignorecache) {
			if state := get_binascii_state(ts, module); state != nil {
				PyErr_Format(ts, asType(state.Error), "bad Base85 character at position %zd",
					data.Len-asciiLen)
			}
			failed = true
			break
		}

		if groupPos != 5 {
			asciiPos++
			asciiLen--
			continue
		}
		chunkLen := 4
		if asciiLen < 1 {
			chunkLen = 3 + asciiLen
		}
		if chunkLen == 0 {
			if state := get_binascii_state(ts, module); state != nil {
				PyErr_SetString(ts, asType(state.Error), "Incomplete Base85 group")
			}
			failed = true
			break
		}
		for i := 0; i < chunkLen; i++ {
			buf[binPos] = byte(leftchar >> (24 - 8*i))
			binPos++
		}

		if canonical != 0 && chunkLen < 4 {
			nPad := 4 - chunkLen
			canonicalTop := (leftchar >> (nPad * 8)) << (nPad * 8)
			if canonicalTop/pow85[nPad] != leftchar/pow85[nPad] {
				if state := get_binascii_state(ts, module); state != nil {
					PyErr_SetString(ts, asType(state.Error), "Non-zero padding bits")
				}
				failed = true
				break
			}
		}
		groupPos = 0
		leftchar = 0
		asciiPos++
		asciiLen--
	}

	if failed {
		out.discard()
		return NULL
	}
	out.pos = binPos
	return out.finish(ts)
}

// binascii_b2a_base85_impl Base85-codes a line of data.
func binascii_b2a_base85_impl(ts *ThreadState, module Value, data *Py_buffer, pad int,
	wrapcol uint, alphabet *Py_buffer) Value {
	input := data.Buf[:data.Len]
	binLen := len(input)
	tableB2a := table_b2a_base85
	if alphabet.Len != 0 || alphabet.Buf != nil {
		if alphabet.Len != 85 {
			PyErr_SetString(ts, PyExc_ValueError, "alphabet must have length 85")
			return NULL
		}
		tableB2a = string(alphabet.Buf[:alphabet.Len])
	}

	outLen64 := (uint64(binLen) + 3) / 4 * 5
	if pad == 0 && binLen%4 != 0 {
		outLen64 -= uint64(4 - binLen%4)
	}
	if wrapcol != 0 && outLen64 != 0 {
		if wrapcol < 5 {
			wrapcol = 5
		} else {
			wrapcol = wrapcol / 5 * 5
		}
		outLen64 += (outLen64 - 1) / uint64(wrapcol)
	}
	if outLen64 > uint64(maxSsize) {
		if state := get_binascii_state(ts, module); state != nil {
			PyErr_SetString(ts, asType(state.Error), "Too much data for Base85")
		}
		return NULL
	}
	var out binasciiWriter
	if !out.init(ts, int(outLen64)) {
		return NULL
	}
	buf := out.data()
	pos := out.pos

	for len(input) >= 4 {
		leftchar := uint32(input[0])<<24 | uint32(input[1])<<16 | uint32(input[2])<<8 | uint32(input[3])
		for i := 4; i >= 0; i-- {
			buf[pos+i] = tableB2a[leftchar%85]
			leftchar /= 85
		}
		pos += 5
		input = input[4:]
	}
	if len(input) > 0 {
		var leftchar uint32
		for i := 0; i < 4; i++ {
			leftchar <<= 8
			if i < len(input) {
				leftchar |= uint32(input[i])
			}
		}
		groupLen := len(input) + 1
		if pad != 0 {
			groupLen = 5
		}
		for i := 4; i >= 0; i-- {
			if i < groupLen {
				buf[pos+i] = tableB2a[leftchar%85]
			}
			leftchar /= 85
		}
		pos += groupLen
	}
	if wrapcol != 0 && outLen64 != 0 {
		pos = wraplines(buf, pos, wrapcol)
	}
	out.pos = pos
	return out.finish(ts)
}

// binascii_a2b_hex_impl is the binary data of the hexadecimal
// representation hexstr.
func binascii_a2b_hex_impl(ts *ThreadState, module Value, hexstr *Py_buffer, ignorechars *Py_buffer) Value {
	ascii := hexstr.Buf[:hexstr.Len]
	if ignorechars.Len == 0 {
		ignorechars = nil
	}
	if ignorechars == nil && len(ascii)%2 == 0 && len(ascii) >= 4 {
		return binascii_a2b_hex_pairs(ts, module, ascii)
	}
	var ignorecache ignorecache_t
	var out binasciiWriter
	if !out.init(ts, len(ascii)/2) {
		return NULL
	}
	buf := out.data()
	binPos := out.pos
	pairPos := 0
	var leftchar byte
	failed := false
	for _, thisCh := range ascii {
		thisDigit := _PyLong_DigitValue[thisCh]
		if thisDigit >= 16 {
			if !ignorechar(thisCh, ignorechars, &ignorecache) {
				if state := get_binascii_state(ts, module); state != nil {
					PyErr_SetString(ts, asType(state.Error), "Non-hexadecimal digit found")
				}
				failed = true
				break
			}
			continue
		}
		if pairPos == 0 {
			pairPos = 1
			leftchar = thisDigit
		} else {
			pairPos = 0
			buf[binPos] = (leftchar << 4) | thisDigit
			binPos++
		}
	}
	if !failed && pairPos != 0 {
		if state := get_binascii_state(ts, module); state != nil {
			PyErr_SetString(ts, asType(state.Error), "Odd number of hexadecimal digits")
		}
		failed = true
	}
	if failed {
		out.discard()
		return NULL
	}
	out.pos = binPos
	return out.finish(ts)
}

// binascii_a2b_hex_pairs is binascii_a2b_hex_impl for an even number of
// characters, all of which must be digits. orochi: the length of the result
// is known, so the digits go in pairs right into the bytes object, with no
// writer.
func binascii_a2b_hex_pairs(ts *ThreadState, module Value, ascii []byte) Value {
	result := PyBytes_FromStringAndSizeNULL(ts, len(ascii)/2)
	if result.IsNULL() {
		return NULL
	}
	bin_data := bytesData(result)
	for i := range bin_data {
		if len(ascii) < 2 {
			break
		}
		top, bot := _PyLong_DigitValue[ascii[0]], _PyLong_DigitValue[ascii[1]]
		if top >= 16 || bot >= 16 {
			if state := get_binascii_state(ts, module); state != nil {
				PyErr_SetString(ts, asType(state.Error), "Non-hexadecimal digit found")
			}
			return NULL
		}
		bin_data[i] = top<<4 | bot
		ascii = ascii[2:]
	}
	return result
}

// binascii_unhexlify_impl is the binary data of the hexadecimal
// representation hexstr.
func binascii_unhexlify_impl(ts *ThreadState, module Value, hexstr *Py_buffer, ignorechars *Py_buffer) Value {
	return binascii_a2b_hex_impl(ts, module, hexstr, ignorechars)
}

/* Modules/clinic/binascii.c.h, in the form CPython 3.15.3 generates it. */

// binasciiNoBuffer is the {NULL, NULL} of an optional buffer argument that
// is not given; nothing writes to it. orochi: a Py_buffer that an object
// fills is allocated on the heap, so only an argument that is given has one
// of its own.
var binasciiNoBuffer Py_buffer

func binasciiNonNullBuffer(buf *Py_buffer) {
	if buf.Buf == nil {
		buf.Buf = []byte{}
	}
}

const binascii_a2b_base64__doc__ = "a2b_base64($module, data, /, *, strict_mode=<unrepresentable>,\n" +
	"           padded=True, alphabet=BASE64_ALPHABET,\n" +
	"           ignorechars=<unrepresentable>, canonical=False)\n" +
	"--\n" +
	"\n" +
	"Decode a line of base64 data.\n" +
	"\n" +
	"  strict_mode\n" +
	"    When set to true, bytes that are not part of the base64 standard are\n" +
	"    not allowed.  The same applies to excess data after padding (= / ==).\n" +
	"    Set to True by default if ignorechars is specified, False otherwise.\n" +
	"  padded\n" +
	"    When set to false, padding in input is not required.\n" +
	"  ignorechars\n" +
	"    A byte string containing characters to ignore from the input when\n" +
	"    strict_mode is true.\n" +
	"  canonical\n" +
	"    When set to true, reject non-zero padding bits per RFC 4648 section 3.5."

var binascii_a2b_base64_parser = _PyArg_Parser{keywords: []string{"", "strict_mode", "padded", "alphabet", "ignorechars", "canonical"}, fname: "a2b_base64"}

// binascii_a2b_base64 is the parsing of binascii.a2b_base64's arguments
// that Argument Clinic generates.
func binascii_a2b_base64(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [6]Value
	noptargs := len(args) - 1
	var data Py_buffer
	strict_mode := -1
	padded := 1
	alphabet := NULL
	ignorechars := &binasciiNoBuffer
	canonical := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_a2b_base64_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if ascii_buffer_converter(ts, args[0], &data) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[1].IsNULL() {
		strict_mode = PyObject_IsTrue(ts, args[1])
		if strict_mode < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[2].IsNULL() {
		padded = PyObject_IsTrue(ts, args[2])
		if padded < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[3].IsNULL() {
		if !PyBytes_Check(args[3]) {
			_PyArg_BadArgument(ts, "a2b_base64", "argument 'alphabet'", "bytes", args[3])
			goto exit
		}
		alphabet = args[3]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[4].IsNULL() {
		ignorechars = new(Py_buffer)
		if PyObject_GetBuffer(ts, args[4], ignorechars, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		binasciiNonNullBuffer(ignorechars)
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	canonical = PyObject_IsTrue(ts, args[5])
	if canonical < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = binascii_a2b_base64_impl(ts, module, &data, strict_mode, padded, alphabet, ignorechars, canonical)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !ignorechars.Obj.IsNULL() {
		PyBuffer_Release(ts, ignorechars)
	}
	return return_value
}

const binascii_b2a_base64__doc__ = "b2a_base64($module, data, /, *, padded=True, wrapcol=0, newline=True,\n" +
	"           alphabet=BASE64_ALPHABET)\n" +
	"--\n" +
	"\n" +
	"Base64-code line of data.\n" +
	"\n" +
	"  padded\n" +
	"    When set to false, omit padding in the output."

var binascii_b2a_base64_parser = _PyArg_Parser{keywords: []string{"", "padded", "wrapcol", "newline", "alphabet"}, fname: "b2a_base64"}

// binascii_b2a_base64 is the parsing of binascii.b2a_base64's arguments
// that Argument Clinic generates.
func binascii_b2a_base64(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	noptargs := len(args) - 1
	var data Py_buffer
	padded := 1
	var wrapcol uint
	newline := 1
	alphabet := &binasciiNoBuffer

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_b2a_base64_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[1].IsNULL() {
		padded = PyObject_IsTrue(ts, args[1])
		if padded < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[2].IsNULL() {
		if _PyLong_Size_t_Converter(ts, args[2], &wrapcol) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[3].IsNULL() {
		newline = PyObject_IsTrue(ts, args[3])
		if newline < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	alphabet = new(Py_buffer)
	if PyObject_GetBuffer(ts, args[4], alphabet, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	binasciiNonNullBuffer(alphabet)
skip_optional_kwonly:
	return_value = binascii_b2a_base64_impl(ts, module, &data, padded, wrapcol, newline, alphabet)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !alphabet.Obj.IsNULL() {
		PyBuffer_Release(ts, alphabet)
	}
	return return_value
}

const binascii_a2b_hex__doc__ = "a2b_hex($module, hexstr, /, *, ignorechars=b'')\n" +
	"--\n" +
	"\n" +
	"Binary data of hexadecimal representation.\n" +
	"\n" +
	"  ignorechars\n" +
	"    A byte string containing characters to ignore from the input.\n" +
	"\n" +
	"hexstr must contain an even number of hex digits (upper or lower case).\n" +
	"This function is also available as \"unhexlify()\"."

var binascii_a2b_hex_parser = _PyArg_Parser{keywords: []string{"", "ignorechars"}, fname: "a2b_hex"}

// binascii_a2b_hex is the parsing of binascii.a2b_hex's arguments that
// Argument Clinic generates.
func binascii_a2b_hex(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1
	var hexstr Py_buffer
	ignorechars := &binasciiNoBuffer

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_a2b_hex_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if ascii_buffer_converter(ts, args[0], &hexstr) == 0 {
		goto exit
	}
	if noptargs == 0 || (PyBytes_CheckExact(args[1]) && PyBytes_GET_SIZE(args[1]) == 0) {
		// orochi: b'' is the default, and needs no buffer.
		goto skip_optional_kwonly
	}
	ignorechars = new(Py_buffer)
	if PyObject_GetBuffer(ts, args[1], ignorechars, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	binasciiNonNullBuffer(ignorechars)
skip_optional_kwonly:
	return_value = binascii_a2b_hex_impl(ts, module, &hexstr, ignorechars)

exit:
	if !hexstr.Obj.IsNULL() {
		PyBuffer_Release(ts, &hexstr)
	}
	if !ignorechars.Obj.IsNULL() {
		PyBuffer_Release(ts, ignorechars)
	}
	return return_value
}

const binascii_unhexlify__doc__ = "unhexlify($module, hexstr, /, *, ignorechars=b'')\n" +
	"--\n" +
	"\n" +
	"Binary data of hexadecimal representation.\n" +
	"\n" +
	"  ignorechars\n" +
	"    A byte string containing characters to ignore from the input.\n" +
	"\n" +
	"hexstr must contain an even number of hex digits (upper or lower case)."

var binascii_unhexlify_parser = _PyArg_Parser{keywords: []string{"", "ignorechars"}, fname: "unhexlify"}

// binascii_unhexlify is the parsing of binascii.unhexlify's arguments that
// Argument Clinic generates.
func binascii_unhexlify(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1
	var hexstr Py_buffer
	ignorechars := &binasciiNoBuffer

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_unhexlify_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if ascii_buffer_converter(ts, args[0], &hexstr) == 0 {
		goto exit
	}
	if noptargs == 0 || (PyBytes_CheckExact(args[1]) && PyBytes_GET_SIZE(args[1]) == 0) {
		// orochi: b'' is the default, and needs no buffer.
		goto skip_optional_kwonly
	}
	ignorechars = new(Py_buffer)
	if PyObject_GetBuffer(ts, args[1], ignorechars, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	binasciiNonNullBuffer(ignorechars)
skip_optional_kwonly:
	return_value = binascii_unhexlify_impl(ts, module, &hexstr, ignorechars)

exit:
	if !hexstr.Obj.IsNULL() {
		PyBuffer_Release(ts, &hexstr)
	}
	if !ignorechars.Obj.IsNULL() {
		PyBuffer_Release(ts, ignorechars)
	}
	return return_value
}

const binascii_a2b_ascii85__doc__ = "a2b_ascii85($module, data, /, *, foldspaces=False, adobe=False,\n" +
	"            ignorechars=b'', canonical=False)\n" +
	"--\n" +
	"\n" +
	"Decode Ascii85 data.\n" +
	"\n" +
	"  foldspaces\n" +
	"    Allow 'y' as a short form encoding four spaces.\n" +
	"  adobe\n" +
	"    Expect data to be terminated with '~>' as in Adobe Ascii85, and\n" +
	"    optionally accept leading '<~'.\n" +
	"  ignorechars\n" +
	"    A byte string containing characters to ignore from the input.\n" +
	"  canonical\n" +
	"    When set to true, reject non-canonical encodings."

var binascii_a2b_ascii85_parser = _PyArg_Parser{keywords: []string{"", "foldspaces", "adobe", "ignorechars", "canonical"}, fname: "a2b_ascii85"}

// binascii_a2b_ascii85 is the parsing of binascii.a2b_ascii85's arguments
// that Argument Clinic generates.
func binascii_a2b_ascii85(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	noptargs := len(args) - 1
	var data Py_buffer
	foldspaces := 0
	adobe := 0
	ignorechars := &binasciiNoBuffer
	canonical := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_a2b_ascii85_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if ascii_buffer_converter(ts, args[0], &data) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[1].IsNULL() {
		foldspaces = PyObject_IsTrue(ts, args[1])
		if foldspaces < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[2].IsNULL() {
		adobe = PyObject_IsTrue(ts, args[2])
		if adobe < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[3].IsNULL() {
		ignorechars = new(Py_buffer)
		if PyObject_GetBuffer(ts, args[3], ignorechars, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		binasciiNonNullBuffer(ignorechars)
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	canonical = PyObject_IsTrue(ts, args[4])
	if canonical < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = binascii_a2b_ascii85_impl(ts, module, &data, foldspaces, adobe, ignorechars, canonical)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !ignorechars.Obj.IsNULL() {
		PyBuffer_Release(ts, ignorechars)
	}
	return return_value
}

const binascii_b2a_ascii85__doc__ = "b2a_ascii85($module, data, /, *, foldspaces=False, wrapcol=0,\n" +
	"            pad=False, adobe=False)\n" +
	"--\n" +
	"\n" +
	"Ascii85-encode data.\n" +
	"\n" +
	"  foldspaces\n" +
	"    Emit 'y' as a short form encoding four spaces.\n" +
	"  wrapcol\n" +
	"    Split result into lines of provided width.\n" +
	"  pad\n" +
	"    Retain zero-padding bytes at end of output.\n" +
	"  adobe\n" +
	"    Wrap result in '<~' and '~>' as in Adobe Ascii85."

var binascii_b2a_ascii85_parser = _PyArg_Parser{keywords: []string{"", "foldspaces", "wrapcol", "pad", "adobe"}, fname: "b2a_ascii85"}

// binascii_b2a_ascii85 is the parsing of binascii.b2a_ascii85's arguments
// that Argument Clinic generates.
func binascii_b2a_ascii85(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	noptargs := len(args) - 1
	var data Py_buffer
	foldspaces := 0
	var wrapcol uint
	pad := 0
	adobe := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_b2a_ascii85_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[1].IsNULL() {
		foldspaces = PyObject_IsTrue(ts, args[1])
		if foldspaces < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[2].IsNULL() {
		if _PyLong_Size_t_Converter(ts, args[2], &wrapcol) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[3].IsNULL() {
		pad = PyObject_IsTrue(ts, args[3])
		if pad < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	adobe = PyObject_IsTrue(ts, args[4])
	if adobe < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = binascii_b2a_ascii85_impl(ts, module, &data, foldspaces, wrapcol, pad, adobe)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	return return_value
}

const binascii_a2b_base85__doc__ = "a2b_base85($module, data, /, *, alphabet=BASE85_ALPHABET,\n" +
	"           ignorechars=b'', canonical=False)\n" +
	"--\n" +
	"\n" +
	"Decode a line of Base85 data.\n" +
	"\n" +
	"  ignorechars\n" +
	"    A byte string containing characters to ignore from the input.\n" +
	"  canonical\n" +
	"    When set to true, reject non-canonical encodings."

var binascii_a2b_base85_parser = _PyArg_Parser{keywords: []string{"", "alphabet", "ignorechars", "canonical"}, fname: "a2b_base85"}

// binascii_a2b_base85 is the parsing of binascii.a2b_base85's arguments
// that Argument Clinic generates.
func binascii_a2b_base85(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	noptargs := len(args) - 1
	var data Py_buffer
	alphabet := NULL
	ignorechars := &binasciiNoBuffer
	canonical := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_a2b_base85_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if ascii_buffer_converter(ts, args[0], &data) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[1].IsNULL() {
		if !PyBytes_Check(args[1]) {
			_PyArg_BadArgument(ts, "a2b_base85", "argument 'alphabet'", "bytes", args[1])
			goto exit
		}
		alphabet = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[2].IsNULL() {
		ignorechars = new(Py_buffer)
		if PyObject_GetBuffer(ts, args[2], ignorechars, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		binasciiNonNullBuffer(ignorechars)
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	canonical = PyObject_IsTrue(ts, args[3])
	if canonical < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = binascii_a2b_base85_impl(ts, module, &data, alphabet, ignorechars, canonical)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !ignorechars.Obj.IsNULL() {
		PyBuffer_Release(ts, ignorechars)
	}
	return return_value
}

const binascii_b2a_base85__doc__ = "b2a_base85($module, data, /, *, pad=False, wrapcol=0,\n" +
	"           alphabet=BASE85_ALPHABET)\n" +
	"--\n" +
	"\n" +
	"Base85-code line of data.\n" +
	"\n" +
	"  pad\n" +
	"    Retain zero-padding bytes at end of output."

var binascii_b2a_base85_parser = _PyArg_Parser{keywords: []string{"", "pad", "wrapcol", "alphabet"}, fname: "b2a_base85"}

// binascii_b2a_base85 is the parsing of binascii.b2a_base85's arguments
// that Argument Clinic generates.
func binascii_b2a_base85(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	noptargs := len(args) - 1
	var data Py_buffer
	pad := 0
	var wrapcol uint
	alphabet := &binasciiNoBuffer

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_b2a_base85_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[1].IsNULL() {
		pad = PyObject_IsTrue(ts, args[1])
		if pad < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[2].IsNULL() {
		if _PyLong_Size_t_Converter(ts, args[2], &wrapcol) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	alphabet = new(Py_buffer)
	if PyObject_GetBuffer(ts, args[3], alphabet, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	binasciiNonNullBuffer(alphabet)
skip_optional_kwonly:
	return_value = binascii_b2a_base85_impl(ts, module, &data, pad, wrapcol, alphabet)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !alphabet.Obj.IsNULL() {
		PyBuffer_Release(ts, alphabet)
	}
	return return_value
}

const binascii_a2b_base32__doc__ = "a2b_base32($module, data, /, *, padded=True, alphabet=BASE32_ALPHABET,\n" +
	"           ignorechars=b'', canonical=False)\n" +
	"--\n" +
	"\n" +
	"Decode a line of base32 data.\n" +
	"\n" +
	"  padded\n" +
	"    When set to false, padding in input is not required.\n" +
	"  ignorechars\n" +
	"    A byte string containing characters to ignore from the input.\n" +
	"  canonical\n" +
	"    When set to true, reject non-zero padding bits per RFC 4648 section 3.5."

var binascii_a2b_base32_parser = _PyArg_Parser{keywords: []string{"", "padded", "alphabet", "ignorechars", "canonical"}, fname: "a2b_base32"}

// binascii_a2b_base32 is the parsing of binascii.a2b_base32's arguments
// that Argument Clinic generates.
func binascii_a2b_base32(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	noptargs := len(args) - 1
	var data Py_buffer
	padded := 1
	alphabet := NULL
	ignorechars := &binasciiNoBuffer
	canonical := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_a2b_base32_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if ascii_buffer_converter(ts, args[0], &data) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[1].IsNULL() {
		padded = PyObject_IsTrue(ts, args[1])
		if padded < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[2].IsNULL() {
		if !PyBytes_Check(args[2]) {
			_PyArg_BadArgument(ts, "a2b_base32", "argument 'alphabet'", "bytes", args[2])
			goto exit
		}
		alphabet = args[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[3].IsNULL() {
		ignorechars = new(Py_buffer)
		if PyObject_GetBuffer(ts, args[3], ignorechars, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		binasciiNonNullBuffer(ignorechars)
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	canonical = PyObject_IsTrue(ts, args[4])
	if canonical < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = binascii_a2b_base32_impl(ts, module, &data, padded, alphabet, ignorechars, canonical)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !ignorechars.Obj.IsNULL() {
		PyBuffer_Release(ts, ignorechars)
	}
	return return_value
}

const binascii_b2a_base32__doc__ = "b2a_base32($module, data, /, *, padded=True, wrapcol=0,\n" +
	"           alphabet=BASE32_ALPHABET)\n" +
	"--\n" +
	"\n" +
	"Base32-code line of data.\n" +
	"\n" +
	"  padded\n" +
	"    When set to false, omit padding in the output."

var binascii_b2a_base32_parser = _PyArg_Parser{keywords: []string{"", "padded", "wrapcol", "alphabet"}, fname: "b2a_base32"}

// binascii_b2a_base32 is the parsing of binascii.b2a_base32's arguments
// that Argument Clinic generates.
func binascii_b2a_base32(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	noptargs := len(args) - 1
	var data Py_buffer
	padded := 1
	var wrapcol uint
	alphabet := &binasciiNoBuffer

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_b2a_base32_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[1].IsNULL() {
		padded = PyObject_IsTrue(ts, args[1])
		if padded < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !args[2].IsNULL() {
		if _PyLong_Size_t_Converter(ts, args[2], &wrapcol) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	alphabet = new(Py_buffer)
	if PyObject_GetBuffer(ts, args[3], alphabet, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	binasciiNonNullBuffer(alphabet)
skip_optional_kwonly:
	return_value = binascii_b2a_base32_impl(ts, module, &data, padded, wrapcol, alphabet)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !alphabet.Obj.IsNULL() {
		PyBuffer_Release(ts, alphabet)
	}
	return return_value
}
