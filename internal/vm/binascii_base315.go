// Translates the base encodings added to Modules/binascii.c of CPython
// 3.15.3, and the 3.15 forms of its base64 and hexadecimal decoders.

package vm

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
	old := append([]byte(nil), data[:size]...)
	out := 0
	for pos := 0; pos < size; pos += w {
		n := w
		if size-pos < n {
			n = size - pos
		}
		copy(data[out:], old[pos:pos+n])
		out += n
		if pos+n < size {
			data[out] = '\n'
			out++
		}
	}
	return out
}

// binasciiWriter is the fixed-up output buffer of one of these encoders or
// decoders: CPython 3.15's PyBytesWriter, in orochi's positions-in-a-slice
// representation.
type binasciiWriter struct {
	writer _PyBytesWriter
	data   []byte
	pos    int
}

func newBinasciiWriter(ts *ThreadState, size int) (*binasciiWriter, bool) {
	out := new(binasciiWriter)
	_PyBytesWriter_Init(&out.writer)
	pos := _PyBytesWriter_Alloc(ts, &out.writer, size)
	if pos < 0 {
		return out, false
	}
	out.data = _PyBytesWriter_AsString(&out.writer)
	out.pos = pos
	return out, true
}

func (w *binasciiWriter) finish(ts *ThreadState) Value {
	return _PyBytesWriter_Finish(ts, &w.writer, w.pos)
}

func (w *binasciiWriter) discard() {
	_PyBytesWriter_Dealloc(&w.writer)
}

// binascii_a2b_base64_impl decodes a line of base64 data.
func binascii_a2b_base64_impl(ts *ThreadState, module Value, data *Py_buffer, strict_mode int,
	padded int, alphabet Value, ignorechars *Py_buffer, canonical int) Value {
	ascii := data.Buf[:data.Len]
	asciiLen := len(ascii)
	asciiPos := 0
	var table_a2b []byte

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

	defaultTable := make([]byte, 256)
	for i := range defaultTable {
		defaultTable[i] = byte(table_a2b_base64[i])
	}
	table_a2b = defaultTable
	if !alphabet.IsNULL() {
		table_obj := get_reverse_table(ts, module, alphabet, 64, BASE64_PAD)
		if table_obj.IsNULL() {
			return NULL
		}
		table_a2b = []byte(PyBytes_AS_STRING(table_obj))
	}

	binLen := (asciiLen + 3) / 4 * 3
	out, ok := newBinasciiWriter(ts, binLen)
	if !ok {
		return NULL
	}
	binPos := out.pos

	quadPos := 0
	var leftchar byte
	pads := 0
	var v byte
	failed := false
	for asciiLen != 0 {
		thisCh := ascii[asciiPos]

		if padded != 0 && thisCh == BASE64_PAD {
			pads++
			if quadPos >= 2 && quadPos+pads <= 4 {
				goto next
			}
			if strict_mode == 0 || ignorechar(BASE64_PAD, ignorechars, &ignorecache) {
				goto next
			}
			if quadPos == 1 {
				break
			}
			if state := get_binascii_state(ts, module); state != nil {
				msg := "Excess padding not allowed"
				if quadPos == 0 && binPos == out.pos {
					msg = "Leading padding not allowed"
				}
				PyErr_SetString(ts, asType(state.Error), msg)
			}
			failed = true
			break
		}

		v = table_a2b[thisCh]
		if v >= 64 {
			if strict_mode != 0 && !ignorechar(thisCh, ignorechars, &ignorecache) {
				if state := get_binascii_state(ts, module); state != nil {
					msg := "Only base64 data is allowed"
					if thisCh == BASE64_PAD {
						msg = "Padding not allowed"
					}
					PyErr_SetString(ts, asType(state.Error), msg)
				}
				failed = true
				break
			}
			goto next
		}

		if pads != 0 && strict_mode != 0 && !ignorechar(BASE64_PAD, ignorechars, &ignorecache) {
			if state := get_binascii_state(ts, module); state != nil {
				msg := "Discontinuous padding not allowed"
				if quadPos+pads == 4 {
					msg = "Excess data after padding"
				}
				PyErr_SetString(ts, asType(state.Error), msg)
			}
			failed = true
			break
		}
		pads = 0

		switch quadPos {
		case 0:
			quadPos = 1
			leftchar = v
		case 1:
			quadPos = 2
			out.data[binPos] = (leftchar << 2) | (v >> 4)
			binPos++
			leftchar = v & 0x0f
		case 2:
			quadPos = 3
			out.data[binPos] = (leftchar << 4) | (v >> 2)
			binPos++
			leftchar = v & 0x03
		case 3:
			quadPos = 0
			out.data[binPos] = (leftchar << 6) | v
			binPos++
			leftchar = 0
		}
	next:
		asciiPos++
		asciiLen--
	}

	if !failed && quadPos == 1 {
		if state := get_binascii_state(ts, module); state != nil {
			PyErr_Format(ts, asType(state.Error),
				"Invalid base64-encoded string: "+
					"number of data characters (%zd) cannot be 1 more "+
					"than a multiple of 4",
				(binPos-out.pos)/3*4+1)
		}
		failed = true
	}

	if !failed && padded != 0 && quadPos != 0 && quadPos+pads < 4 {
		if state := get_binascii_state(ts, module); state != nil {
			PyErr_SetString(ts, asType(state.Error), "Incorrect padding")
		}
		failed = true
	}

	if !failed && canonical != 0 && leftchar != 0 {
		if state := get_binascii_state(ts, module); state != nil {
			PyErr_SetString(ts, asType(state.Error), "Non-zero padding bits")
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

// binascii_b2a_base64_impl base64-codes a line of data.
func binascii_b2a_base64_impl(ts *ThreadState, module Value, data *Py_buffer, padded int,
	wrapcol uint, newline int, alphabet *Py_buffer) Value {
	tableB2a := table_b2a_base64
	if alphabet.Len != 0 || alphabet.Buf != nil {
		if alphabet.Len != 64 {
			PyErr_SetString(ts, PyExc_ValueError, "alphabet must have length 64")
			return NULL
		}
		tableB2a = string(alphabet.Buf[:alphabet.Len])
	}
	input := data.Buf[:data.Len]
	binLen := len(input)
	outLen64 := (uint64(binLen) + 2) / 3 * 4
	pads := (3 - binLen%3) % 3 * 4 / 3
	if padded == 0 {
		outLen64 -= uint64(pads)
		pads = 0
	}
	if wrapcol != 0 && outLen64 != 0 {
		if wrapcol < 4 {
			wrapcol = 4
		} else {
			wrapcol = wrapcol / 4 * 4
		}
		outLen64 += (outLen64 - 1) / uint64(wrapcol)
	}
	if newline != 0 {
		outLen64++
	}
	if outLen64 > uint64(maxSsize) {
		if state := get_binascii_state(ts, module); state != nil {
			PyErr_SetString(ts, asType(state.Error), "Too much data for base64")
		}
		return NULL
	}
	out, ok := newBinasciiWriter(ts, int(outLen64))
	if !ok {
		return NULL
	}
	pos := out.pos

	for len(input) >= 3 {
		combined := uint32(input[0])<<16 | uint32(input[1])<<8 | uint32(input[2])
		out.data[pos] = tableB2a[(combined>>18)&0x3f]
		out.data[pos+1] = tableB2a[(combined>>12)&0x3f]
		out.data[pos+2] = tableB2a[(combined>>6)&0x3f]
		out.data[pos+3] = tableB2a[combined&0x3f]
		input = input[3:]
		pos += 4
	}
	if len(input) == 1 {
		val := uint32(input[0])
		out.data[pos] = tableB2a[(val>>2)&0x3f]
		out.data[pos+1] = tableB2a[(val<<4)&0x3f]
		pos += 2
	} else if len(input) == 2 {
		val := uint32(input[0])<<8 | uint32(input[1])
		out.data[pos] = tableB2a[(val>>10)&0x3f]
		out.data[pos+1] = tableB2a[(val>>4)&0x3f]
		out.data[pos+2] = tableB2a[(val<<2)&0x3f]
		pos += 3
	}
	for ; pads != 0; pads-- {
		out.data[pos] = BASE64_PAD
		pos++
	}
	if wrapcol != 0 {
		pos = wraplines(out.data, pos, wrapcol)
	}
	if newline != 0 {
		out.data[pos] = '\n'
		pos++
	}
	out.pos = pos
	return out.finish(ts)
}

// binascii_a2b_base32_impl decodes a line of base32 data.
func binascii_a2b_base32_impl(ts *ThreadState, module Value, data *Py_buffer, padded int,
	alphabet Value, ignorechars *Py_buffer, canonical int) Value {
	ascii := data.Buf[:data.Len]
	asciiLen := len(ascii)
	asciiPos := 0
	tableA2B := table_a2b_base32[:]
	if !alphabet.IsNULL() {
		tableObj := get_reverse_table(ts, module, alphabet, 32, BASE32_PAD)
		if tableObj.IsNULL() {
			return NULL
		}
		tableA2B = []byte(PyBytes_AS_STRING(tableObj))
	}
	if ignorechars.Len == 0 {
		ignorechars = nil
	}
	var ignorecache ignorecache_t

	out, ok := newBinasciiWriter(ts, (asciiLen+7)/8*5)
	if !ok {
		return NULL
	}
	binPos := out.pos
	var leftchar byte
	octaPos := 0
	pads := 0
	var v byte
	failed := false
	for asciiLen != 0 {
		thisCh := ascii[asciiPos]

		if padded != 0 && thisCh == BASE32_PAD {
			pads++
			if (octaPos == 2 || octaPos == 4 || octaPos == 5 || octaPos == 7) && octaPos+pads <= 8 {
				goto next32
			}
			if ignorechar(BASE32_PAD, ignorechars, &ignorecache) {
				goto next32
			}
			if octaPos == 1 || octaPos == 3 || octaPos == 6 {
				break
			}
			if state := get_binascii_state(ts, module); state != nil {
				msg := "Excess padding not allowed"
				if octaPos == 0 && binPos == out.pos {
					msg = "Leading padding not allowed"
				}
				PyErr_SetString(ts, asType(state.Error), msg)
			}
			failed = true
			break
		}

		v = tableA2B[thisCh]
		if v >= 32 {
			if !ignorechar(thisCh, ignorechars, &ignorecache) {
				if state := get_binascii_state(ts, module); state != nil {
					msg := "Only base32 data is allowed"
					if thisCh == BASE32_PAD {
						msg = "Padding not allowed"
					}
					PyErr_SetString(ts, asType(state.Error), msg)
				}
				failed = true
				break
			}
			goto next32
		}

		if pads != 0 && !ignorechar(BASE32_PAD, ignorechars, &ignorecache) {
			if state := get_binascii_state(ts, module); state != nil {
				msg := "Discontinuous padding not allowed"
				if octaPos+pads == 8 {
					msg = "Excess data after padding"
				}
				PyErr_SetString(ts, asType(state.Error), msg)
			}
			failed = true
			break
		}

		switch octaPos {
		case 0:
			octaPos = 1
			leftchar = v
		case 1:
			octaPos = 2
			out.data[binPos] = (leftchar << 3) | (v >> 2)
			binPos++
			leftchar = v & 0x03
		case 2:
			octaPos = 3
			leftchar = (leftchar << 5) | v
		case 3:
			octaPos = 4
			out.data[binPos] = (leftchar << 1) | (v >> 4)
			binPos++
			leftchar = v & 0x0f
		case 4:
			octaPos = 5
			out.data[binPos] = (leftchar << 4) | (v >> 1)
			binPos++
			leftchar = v & 0x01
		case 5:
			octaPos = 6
			leftchar = (leftchar << 5) | v
		case 6:
			octaPos = 7
			out.data[binPos] = (leftchar << 2) | (v >> 3)
			binPos++
			leftchar = v & 0x07
		case 7:
			octaPos = 0
			out.data[binPos] = (leftchar << 5) | v
			binPos++
			leftchar = 0
			// C returns to its fast path here; falling through it
			// initializes the state of the next octet, pads included.
			pads = 0
		}
	next32:
		asciiPos++
		asciiLen--
	}

	if !failed && (octaPos == 1 || octaPos == 3 || octaPos == 6) {
		if state := get_binascii_state(ts, module); state != nil {
			PyErr_Format(ts, asType(state.Error),
				"Invalid base32-encoded string: "+
					"number of data characters (%zd) "+
					"cannot be 1, 3, or 6 more than a multiple of 8",
				(binPos-out.pos)/5*8+octaPos)
		}
		failed = true
	}
	if !failed && padded != 0 && octaPos != 0 && octaPos+pads < 8 {
		if state := get_binascii_state(ts, module); state != nil {
			PyErr_SetString(ts, asType(state.Error), "Incorrect padding")
		}
		failed = true
	}
	if !failed && canonical != 0 && leftchar != 0 {
		if state := get_binascii_state(ts, module); state != nil {
			PyErr_SetString(ts, asType(state.Error), "Non-zero padding bits")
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

// binascii_b2a_base32_impl base32-codes a line of data.
func binascii_b2a_base32_impl(ts *ThreadState, module Value, data *Py_buffer, padded int,
	wrapcol uint, alphabet *Py_buffer) Value {
	tableB2a := table_b2a_base32
	if alphabet.Len != 0 || alphabet.Buf != nil {
		if alphabet.Len != 32 {
			PyErr_SetString(ts, PyExc_ValueError, "alphabet must have length 32")
			return NULL
		}
		tableB2a = string(alphabet.Buf[:alphabet.Len])
	}
	input := data.Buf[:data.Len]
	binLen := len(input)
	asciiLen64 := (uint64(binLen) + 4) / 5 * 8
	pads := (5 - binLen%5) % 5 * 8 / 5
	if padded == 0 {
		asciiLen64 -= uint64(pads)
		pads = 0
	}
	if wrapcol != 0 && asciiLen64 != 0 {
		if wrapcol < 8 {
			wrapcol = 8
		} else {
			wrapcol = wrapcol / 8 * 8
		}
		asciiLen64 += (asciiLen64 - 1) / uint64(wrapcol)
	}
	if asciiLen64 > uint64(maxSsize) {
		if state := get_binascii_state(ts, module); state != nil {
			PyErr_SetString(ts, asType(state.Error), "Too much data for base32")
		}
		return NULL
	}
	out, ok := newBinasciiWriter(ts, int(asciiLen64))
	if !ok {
		return NULL
	}
	pos := out.pos

	for len(input) >= 5 {
		combined := uint64(input[0])<<32 | uint64(input[1])<<24 | uint64(input[2])<<16 | uint64(input[3])<<8 | uint64(input[4])
		for i := 0; i < 8; i++ {
			out.data[pos+i] = tableB2a[(combined>>uint(35-5*i))&0x1f]
		}
		input = input[5:]
		pos += 8
	}
	if len(input) == 1 {
		val := uint32(input[0])
		out.data[pos] = tableB2a[(val>>3)&0x1f]
		out.data[pos+1] = tableB2a[(val<<2)&0x1f]
		pos += 2
	} else if len(input) == 2 {
		val := uint32(input[0])<<8 | uint32(input[1])
		out.data[pos] = tableB2a[(val>>11)&0x1f]
		out.data[pos+1] = tableB2a[(val>>6)&0x1f]
		out.data[pos+2] = tableB2a[(val>>1)&0x1f]
		out.data[pos+3] = tableB2a[(val<<4)&0x1f]
		pos += 4
	} else if len(input) == 3 {
		val := uint32(input[0])<<16 | uint32(input[1])<<8 | uint32(input[2])
		out.data[pos] = tableB2a[(val>>19)&0x1f]
		out.data[pos+1] = tableB2a[(val>>14)&0x1f]
		out.data[pos+2] = tableB2a[(val>>9)&0x1f]
		out.data[pos+3] = tableB2a[(val>>4)&0x1f]
		out.data[pos+4] = tableB2a[(val<<1)&0x1f]
		pos += 5
	} else if len(input) == 4 {
		val := uint32(input[0])<<24 | uint32(input[1])<<16 | uint32(input[2])<<8 | uint32(input[3])
		out.data[pos] = tableB2a[(val>>27)&0x1f]
		out.data[pos+1] = tableB2a[(val>>22)&0x1f]
		out.data[pos+2] = tableB2a[(val>>17)&0x1f]
		out.data[pos+3] = tableB2a[(val>>12)&0x1f]
		out.data[pos+4] = tableB2a[(val>>7)&0x1f]
		out.data[pos+5] = tableB2a[(val>>2)&0x1f]
		out.data[pos+6] = tableB2a[(val<<3)&0x1f]
		pos += 7
	}
	for ; pads != 0; pads-- {
		out.data[pos] = BASE32_PAD
		pos++
	}
	if wrapcol != 0 {
		pos = wraplines(out.data, pos, wrapcol)
	}
	out.pos = pos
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
	out, ok := newBinasciiWriter(ts, int(binLen64))
	if !ok {
		return NULL
	}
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
			out.data[binPos] = byte(leftchar >> (24 - 8*i))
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
	out, ok := newBinasciiWriter(ts, int(outLen64))
	if !ok {
		return NULL
	}
	pos := out.pos

	if adobe != 0 {
		out.data[pos] = BASE85_A85_PREFIX
		out.data[pos+1] = BASE85_A85_AFFIX
		pos += 2
	}

	for len(input) >= 4 {
		leftchar := uint32(input[0])<<24 | uint32(input[1])<<16 | uint32(input[2])<<8 | uint32(input[3])
		if leftchar == BASE85_A85_Z {
			out.data[pos] = 'z'
			pos++
		} else if foldspaces != 0 && leftchar == BASE85_A85_Y {
			out.data[pos] = 'y'
			pos++
		} else {
			for i := 4; i >= 0; i-- {
				out.data[pos+i] = table_b2a_base85_a85[leftchar%85]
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
			out.data[pos] = 'z'
			pos++
		} else {
			groupLen := len(input) + 1
			if pad != 0 {
				groupLen = 5
			}
			for i := 4; i >= 0; i-- {
				if i < groupLen {
					out.data[pos+i] = table_b2a_base85_a85[leftchar%85]
				}
				leftchar /= 85
			}
			pos += groupLen
		}
	}

	if adobe != 0 {
		out.data[pos] = BASE85_A85_AFFIX
		out.data[pos+1] = BASE85_A85_SUFFIX
		pos += 2
	}
	if wrapcol != 0 && outLen64 != 0 {
		pos = wraplines(out.data, pos, wrapcol)
		if adobe != 0 && out.data[pos-2] == '\n' {
			out.data[pos-3] = '\n'
			out.data[pos-2] = BASE85_A85_AFFIX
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

	out, ok := newBinasciiWriter(ts, (asciiLen+4)/5*4)
	if !ok {
		return NULL
	}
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
			out.data[binPos] = byte(leftchar >> (24 - 8*i))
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
	out, ok := newBinasciiWriter(ts, int(outLen64))
	if !ok {
		return NULL
	}
	pos := out.pos

	for len(input) >= 4 {
		leftchar := uint32(input[0])<<24 | uint32(input[1])<<16 | uint32(input[2])<<8 | uint32(input[3])
		for i := 4; i >= 0; i-- {
			out.data[pos+i] = tableB2a[leftchar%85]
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
				out.data[pos+i] = tableB2a[leftchar%85]
			}
			leftchar /= 85
		}
		pos += groupLen
	}
	if wrapcol != 0 && outLen64 != 0 {
		pos = wraplines(out.data, pos, wrapcol)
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
	var ignorecache ignorecache_t
	out, ok := newBinasciiWriter(ts, len(ascii)/2)
	if !ok {
		return NULL
	}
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
			out.data[binPos] = (leftchar << 4) | thisDigit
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

// binascii_unhexlify_impl is the binary data of the hexadecimal
// representation hexstr.
func binascii_unhexlify_impl(ts *ThreadState, module Value, hexstr *Py_buffer, ignorechars *Py_buffer) Value {
	return binascii_a2b_hex_impl(ts, module, hexstr, ignorechars)
}

/* Modules/clinic/binascii.c.h, in the form CPython 3.15.3 generates it. */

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
	var ignorechars Py_buffer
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
		if PyObject_GetBuffer(ts, args[4], &ignorechars, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		binasciiNonNullBuffer(&ignorechars)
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
	return_value = binascii_a2b_base64_impl(ts, module, &data, strict_mode, padded, alphabet, &ignorechars, canonical)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !ignorechars.Obj.IsNULL() {
		PyBuffer_Release(ts, &ignorechars)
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
	var alphabet Py_buffer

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
	if PyObject_GetBuffer(ts, args[4], &alphabet, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	binasciiNonNullBuffer(&alphabet)
skip_optional_kwonly:
	return_value = binascii_b2a_base64_impl(ts, module, &data, padded, wrapcol, newline, &alphabet)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !alphabet.Obj.IsNULL() {
		PyBuffer_Release(ts, &alphabet)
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
	var ignorechars Py_buffer

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_a2b_hex_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if ascii_buffer_converter(ts, args[0], &hexstr) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if PyObject_GetBuffer(ts, args[1], &ignorechars, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	binasciiNonNullBuffer(&ignorechars)
skip_optional_kwonly:
	return_value = binascii_a2b_hex_impl(ts, module, &hexstr, &ignorechars)

exit:
	if !hexstr.Obj.IsNULL() {
		PyBuffer_Release(ts, &hexstr)
	}
	if !ignorechars.Obj.IsNULL() {
		PyBuffer_Release(ts, &ignorechars)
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
	var ignorechars Py_buffer

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_unhexlify_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if ascii_buffer_converter(ts, args[0], &hexstr) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if PyObject_GetBuffer(ts, args[1], &ignorechars, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	binasciiNonNullBuffer(&ignorechars)
skip_optional_kwonly:
	return_value = binascii_unhexlify_impl(ts, module, &hexstr, &ignorechars)

exit:
	if !hexstr.Obj.IsNULL() {
		PyBuffer_Release(ts, &hexstr)
	}
	if !ignorechars.Obj.IsNULL() {
		PyBuffer_Release(ts, &ignorechars)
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
	var ignorechars Py_buffer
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
		if PyObject_GetBuffer(ts, args[3], &ignorechars, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		binasciiNonNullBuffer(&ignorechars)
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
	return_value = binascii_a2b_ascii85_impl(ts, module, &data, foldspaces, adobe, &ignorechars, canonical)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !ignorechars.Obj.IsNULL() {
		PyBuffer_Release(ts, &ignorechars)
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
	var ignorechars Py_buffer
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
		if PyObject_GetBuffer(ts, args[2], &ignorechars, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		binasciiNonNullBuffer(&ignorechars)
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
	return_value = binascii_a2b_base85_impl(ts, module, &data, alphabet, &ignorechars, canonical)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !ignorechars.Obj.IsNULL() {
		PyBuffer_Release(ts, &ignorechars)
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
	var alphabet Py_buffer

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
	if PyObject_GetBuffer(ts, args[3], &alphabet, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	binasciiNonNullBuffer(&alphabet)
skip_optional_kwonly:
	return_value = binascii_b2a_base85_impl(ts, module, &data, pad, wrapcol, &alphabet)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !alphabet.Obj.IsNULL() {
		PyBuffer_Release(ts, &alphabet)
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
	var ignorechars Py_buffer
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
		if PyObject_GetBuffer(ts, args[3], &ignorechars, PyBUF_SIMPLE) != 0 {
			goto exit
		}
		binasciiNonNullBuffer(&ignorechars)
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
	return_value = binascii_a2b_base32_impl(ts, module, &data, padded, alphabet, &ignorechars, canonical)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !ignorechars.Obj.IsNULL() {
		PyBuffer_Release(ts, &ignorechars)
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
	var alphabet Py_buffer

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
	if PyObject_GetBuffer(ts, args[3], &alphabet, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	binasciiNonNullBuffer(&alphabet)
skip_optional_kwonly:
	return_value = binascii_b2a_base32_impl(ts, module, &data, padded, wrapcol, &alphabet)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	if !alphabet.Obj.IsNULL() {
		PyBuffer_Release(ts, &alphabet)
	}
	return return_value
}
