// Translates Modules/binascii.c of CPython 3.14.6 with
// Modules/clinic/binascii.c.h: the built-in module binascii, the
// conversions between binary data and ASCII (uuencode, base64,
// quoted-printable and hexadecimal) and the CRC-CCITT and CRC-32
// checksums, with binascii.Error and binascii.Incomplete.
//
// orochi: how this differs from CPython:
//   - CPython's configure defines USE_ZLIB_CRC32 for binascii when it finds
//     zlib, and binascii_crc32_impl then calls zlib's crc32. orochi
//     translates that branch with Go's hash/crc32: zlib's crc32(crc, buf,
//     len) is crc32.Update(crc, crc32.IEEETable, buf[:len]), the same
//     polynomial with the same inversion of crc before and after, so the
//     same values. The branch without zlib (crc_32_tab and internal_crc32,
//     Gary S. Brown's table-driven CRC-32 with its long comment, which gives
//     the same values) is left out.
//   - The state of the module (binascii_state) is a Go struct that
//     binascii_exec makes for each module object and keeps with it
//     (PyModule_SetState), where C allocates m_size bytes of state with the
//     module object. binascii_traverse, binascii_clear and binascii_free
//     disappear with reference counting and GC traversal; the slots
//     Py_mod_multiple_interpreters and Py_mod_gil have no counterpart in
//     orochi's PyModuleDef. get_binascii_state takes the thread state, as
//     PyModule_GetState does.
//   - Pointers into the buffer of a _PyBytesWriter are positions in it
//     (bytesobject.go's convention), and so are the pointers into the input
//     data and into a new bytes object (the buffer is data.Buf, the bytes
//     object's memory bytesData's). The output buffers of a2b_qp and b2a_qp
//     (PyMem_Calloc and PyMem_Free) are Go slices, made after a check that
//     raises MemoryError past allocTooLarge, as C's failed allocation does;
//     the bytes object is a copy of the bytes written
//     (PyBytes_FromStringAndSize).
//   - table_a2b_base64 is a table of int8, so that it reads as C's, whose
//     -1 entries C stores as the unsigned char 255; the code converts an
//     entry to a byte, as C reads it.
//   - Py_BEGIN_ALLOW_THREADS and Py_END_ALLOW_THREADS are PyEval_SaveThread
//     and PyEval_RestoreThread (ceval_gil.go).
//   - The code of Modules/clinic/binascii.c.h, which binascii.c includes
//     after ascii_buffer_converter, is at the end of the file.
package vm

import (
	"bytes"
	"hash/crc32"
)

/*
** Routines to represent binary data in ASCII and vice-versa
**
** This module currently supports the following encodings:
** uuencode:
**      each line encodes 45 bytes (except possibly the last)
**      First char encodes (binary) length, rest data
**      each char encodes 6 bits, as follows:
**      binary: 01234567 abcdefgh ijklmnop
**      ascii:  012345 67abcd efghij klmnop
**      ASCII encoding method is "excess-space": 000000 is encoded as ' ', etc.
**      short binary data is zero-extended (so the bits are always in the
**      right place), this does *not* reflect in the length.
** base64:
**      Line breaks are insignificant, but lines are at most 76 chars
**      each char encodes 6 bits, in similar order as uucode/hqx. Encoding
**      is done via a table.
**      Short binary data is filled (in ASCII) with '='.
** hqx:
**      File starts with introductory text, real data starts and ends
**      with colons.
**      Data consists of three similar parts: info, datafork, resourcefork.
**      Each part is protected (at the end) with a 16-bit crc
**      The binary data is run-length encoded, and then ascii-fied:
**      binary: 01234567 abcdefgh ijklmnop
**      ascii:  012345 67abcd efghij klmnop
**      ASCII encoding is table-driven, see the code.
**      Short binary data results in the runt ascii-byte being output with
**      the bits in the right place.
**
** While I was reading dozens of programs that encode or decode the formats
** here (documentation? hihi:-) I have formulated Jansen's Observation:
**
**      Programs that encode binary data in ASCII are written in
**      such a style that they are as unreadable as possible. Devices used
**      include unnecessary global variables, burying important tables
**      in unrelated sourcefiles, putting functions in include files,
**      using seemingly-descriptive variable names for different purposes,
**      calls to empty subroutines and a host of others.
**
** I have attempted to break with this tradition, but I guess that that
** does make the performance sub-optimal. Oh well, too bad...
**
** Jack Jansen, CWI, July 1995.
**
** Added support for quoted-printable encoding, based on rfc 1521 et al
** quoted-printable encoding specifies that non printable characters (anything
** below 32 and above 126) be encoded as =XX where XX is the hexadecimal value
** of the character.  It also specifies some other behavior to enable 8bit data
** in a mail message with little difficulty (maximum line sizes, protecting
** some cases of whitespace, etc).
**
** Brandon Long, September 2001.
 */

// binascii_state is the state of the binascii module.
type binascii_state struct {
	Error      Value
	Incomplete Value
}

// get_binascii_state returns the state of the binascii module module.
func get_binascii_state(ts *ThreadState, module Value) *binascii_state {
	state, _ := PyModule_GetState(ts, module).(*binascii_state)
	return state
}

// table_a2b_base64 maps the characters of base64 to their values (-1, the
// unsigned char 255, for the others). orochi: see the header.
var table_a2b_base64 = [256]int8{
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, 62, -1, -1, -1, 63,
	52, 53, 54, 55, 56, 57, 58, 59, 60, 61, -1, -1, -1, 0, -1, -1, /* Note PAD->0 */
	-1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14,
	15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, -1, -1, -1, -1, -1,
	-1, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40,
	41, 42, 43, 44, 45, 46, 47, 48, 49, 50, 51, -1, -1, -1, -1, -1,

	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
	-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
}

const BASE64_PAD = '='

/* Max binary chunk size; limited only by available memory */
const BASE64_MAXBIN = ((maxSsize - 3) / 2)

const table_b2a_base64 = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// crctab_hqx is the table of CRC-CCITT.
var crctab_hqx = [256]uint16{
	0x0000, 0x1021, 0x2042, 0x3063, 0x4084, 0x50a5, 0x60c6, 0x70e7,
	0x8108, 0x9129, 0xa14a, 0xb16b, 0xc18c, 0xd1ad, 0xe1ce, 0xf1ef,
	0x1231, 0x0210, 0x3273, 0x2252, 0x52b5, 0x4294, 0x72f7, 0x62d6,
	0x9339, 0x8318, 0xb37b, 0xa35a, 0xd3bd, 0xc39c, 0xf3ff, 0xe3de,
	0x2462, 0x3443, 0x0420, 0x1401, 0x64e6, 0x74c7, 0x44a4, 0x5485,
	0xa56a, 0xb54b, 0x8528, 0x9509, 0xe5ee, 0xf5cf, 0xc5ac, 0xd58d,
	0x3653, 0x2672, 0x1611, 0x0630, 0x76d7, 0x66f6, 0x5695, 0x46b4,
	0xb75b, 0xa77a, 0x9719, 0x8738, 0xf7df, 0xe7fe, 0xd79d, 0xc7bc,
	0x48c4, 0x58e5, 0x6886, 0x78a7, 0x0840, 0x1861, 0x2802, 0x3823,
	0xc9cc, 0xd9ed, 0xe98e, 0xf9af, 0x8948, 0x9969, 0xa90a, 0xb92b,
	0x5af5, 0x4ad4, 0x7ab7, 0x6a96, 0x1a71, 0x0a50, 0x3a33, 0x2a12,
	0xdbfd, 0xcbdc, 0xfbbf, 0xeb9e, 0x9b79, 0x8b58, 0xbb3b, 0xab1a,
	0x6ca6, 0x7c87, 0x4ce4, 0x5cc5, 0x2c22, 0x3c03, 0x0c60, 0x1c41,
	0xedae, 0xfd8f, 0xcdec, 0xddcd, 0xad2a, 0xbd0b, 0x8d68, 0x9d49,
	0x7e97, 0x6eb6, 0x5ed5, 0x4ef4, 0x3e13, 0x2e32, 0x1e51, 0x0e70,
	0xff9f, 0xefbe, 0xdfdd, 0xcffc, 0xbf1b, 0xaf3a, 0x9f59, 0x8f78,
	0x9188, 0x81a9, 0xb1ca, 0xa1eb, 0xd10c, 0xc12d, 0xf14e, 0xe16f,
	0x1080, 0x00a1, 0x30c2, 0x20e3, 0x5004, 0x4025, 0x7046, 0x6067,
	0x83b9, 0x9398, 0xa3fb, 0xb3da, 0xc33d, 0xd31c, 0xe37f, 0xf35e,
	0x02b1, 0x1290, 0x22f3, 0x32d2, 0x4235, 0x5214, 0x6277, 0x7256,
	0xb5ea, 0xa5cb, 0x95a8, 0x8589, 0xf56e, 0xe54f, 0xd52c, 0xc50d,
	0x34e2, 0x24c3, 0x14a0, 0x0481, 0x7466, 0x6447, 0x5424, 0x4405,
	0xa7db, 0xb7fa, 0x8799, 0x97b8, 0xe75f, 0xf77e, 0xc71d, 0xd73c,
	0x26d3, 0x36f2, 0x0691, 0x16b0, 0x6657, 0x7676, 0x4615, 0x5634,
	0xd94c, 0xc96d, 0xf90e, 0xe92f, 0x99c8, 0x89e9, 0xb98a, 0xa9ab,
	0x5844, 0x4865, 0x7806, 0x6827, 0x18c0, 0x08e1, 0x3882, 0x28a3,
	0xcb7d, 0xdb5c, 0xeb3f, 0xfb1e, 0x8bf9, 0x9bd8, 0xabbb, 0xbb9a,
	0x4a75, 0x5a54, 0x6a37, 0x7a16, 0x0af1, 0x1ad0, 0x2ab3, 0x3a92,
	0xfd2e, 0xed0f, 0xdd6c, 0xcd4d, 0xbdaa, 0xad8b, 0x9de8, 0x8dc9,
	0x7c26, 0x6c07, 0x5c64, 0x4c45, 0x3ca2, 0x2c83, 0x1ce0, 0x0cc1,
	0xef1f, 0xff3e, 0xcf5d, 0xdf7c, 0xaf9b, 0xbfba, 0x8fd9, 0x9ff8,
	0x6e17, 0x7e36, 0x4e55, 0x5e74, 0x2e93, 0x3eb2, 0x0ed1, 0x1ef0,
}

/*[clinic input]
module binascii
[clinic start generated code]*/

/*[python input]

class ascii_buffer_converter(CConverter):
    type = 'Py_buffer'
    converter = 'ascii_buffer_converter'
    impl_by_reference = True
    c_default = "{NULL, NULL}"

    def cleanup(self):
        name = self.name
        return "".join(["if (", name, ".obj)\n   PyBuffer_Release(&", name, ");\n"])

[python start generated code]*/

// ascii_buffer_converter is the converter of the arguments that are bytes,
// a buffer or an ASCII str: it fills in buf with the bytes of arg and
// returns 1 (str) or Py_CLEANUP_SUPPORTED (buffer), or 0 with an exception
// set. A NULL arg releases buf.
func ascii_buffer_converter(ts *ThreadState, arg Value, buf *Py_buffer) int {
	if arg.IsNULL() {
		PyBuffer_Release(ts, buf)
		return 1
	}
	if PyUnicode_Check(arg) {
		if !PyUnicode_IS_ASCII(asStr(arg)) {
			PyErr_SetString(ts, PyExc_ValueError,
				"string argument should contain only ASCII characters")
			return 0
		}
		buf.Buf = PyUnicode_1BYTE_DATA(asStr(arg))
		buf.Len = PyUnicode_GET_LENGTH(asStr(arg))
		buf.Obj = NULL
		return 1
	}
	if PyObject_GetBuffer(ts, arg, buf, PyBUF_SIMPLE) != 0 {
		PyErr_Format(ts, PyExc_TypeError,
			"argument should be bytes, buffer or ASCII string, "+
				"not '%.100s'", Py_TYPE(arg).TpName)
		return 0
	}
	return Py_CLEANUP_SUPPORTED
}

/*[clinic input]
binascii.a2b_uu

    data: ascii_buffer
    /

Decode a line of uuencoded data.
[clinic start generated code]*/

// binascii_a2b_uu_impl decodes a line of uuencoded data.
func binascii_a2b_uu_impl(ts *ThreadState, module Value, data *Py_buffer) Value {
	var ascii_data int // const unsigned char *ascii_data (a position in data.Buf)
	var bin_data int   // unsigned char *bin_data (a position in the result)
	leftbits := 0
	var this_ch byte
	var leftchar uint32 = 0
	var rv Value
	var ascii_len, bin_len int
	var state *binascii_state

	ascii_data = 0
	ascii_len = data.Len

	/* First byte: binary data length (in bytes) */
	if ascii_len == 0 {
		state = get_binascii_state(ts, module)
		if state == nil {
			return NULL
		}
		PyErr_SetString(ts, asType(state.Error), "Missing length byte")
		return NULL
	}
	bin_len = int((data.Buf[ascii_data] - ' ') & 077)
	ascii_data++
	ascii_len--

	/* Allocate the buffer */
	if rv = PyBytes_FromStringAndSizeNULL(ts, bin_len); rv.IsNULL() {
		return NULL
	}
	bin_data = 0
	bin := bytesData(rv) // PyBytes_AS_STRING(rv)

	for ; bin_len > 0; ascii_len, ascii_data = ascii_len-1, ascii_data+1 {
		/* XXX is it really best to add NULs if there's no more data */
		this_ch = 0
		if ascii_len > 0 {
			this_ch = data.Buf[ascii_data]
		}
		if this_ch == '\n' || this_ch == '\r' || ascii_len <= 0 {
			/*
			 ** Whitespace. Assume some spaces got eaten at
			 ** end-of-line. (We check this later)
			 */
			this_ch = 0
		} else {
			/* Check the character for legality
			 ** The 64 in stead of the expected 63 is because
			 ** there are a few uuencodes out there that use
			 ** '`' as zero instead of space.
			 */
			if this_ch < ' ' || this_ch > (' '+64) {
				state = get_binascii_state(ts, module)
				if state == nil {
					return NULL
				}
				PyErr_SetString(ts, asType(state.Error), "Illegal char")
				return NULL
			}
			this_ch = (this_ch - ' ') & 077
		}
		/*
		 ** Shift it in on the low end, and see if there's
		 ** a byte ready for output.
		 */
		leftchar = (leftchar << 6) | uint32(this_ch)
		leftbits += 6
		if leftbits >= 8 {
			leftbits -= 8
			bin[bin_data] = byte((leftchar >> leftbits) & 0xff)
			bin_data++
			leftchar &= ((1 << leftbits) - 1)
			bin_len--
		}
	}
	/*
	 ** Finally, check that if there's anything left on the line
	 ** that it's whitespace only.
	 */
	for ascii_len > 0 {
		ascii_len--
		this_ch = data.Buf[ascii_data]
		ascii_data++
		/* Extra '`' may be written as padding in some cases */
		if this_ch != ' ' && this_ch != ' '+64 &&
			this_ch != '\n' && this_ch != '\r' {
			state = get_binascii_state(ts, module)
			if state == nil {
				return NULL
			}
			PyErr_SetString(ts, asType(state.Error), "Trailing garbage")
			return NULL
		}
	}
	return rv
}

/*[clinic input]
binascii.b2a_uu

    data: Py_buffer
    /
    *
    backtick: bool = False

Uuencode line of data.
[clinic start generated code]*/

// binascii_b2a_uu_impl uuencodes a line of data.
func binascii_b2a_uu_impl(ts *ThreadState, module Value, data *Py_buffer, backtick int) Value {
	var ascii_data int // unsigned char *ascii_data (a position in the writer's buffer)
	var bin_data int   // const unsigned char *bin_data (a position in data.Buf)
	leftbits := 0
	var this_ch byte
	var leftchar uint32 = 0
	var state *binascii_state
	var bin_len, out_len int
	var writer _PyBytesWriter

	_PyBytesWriter_Init(&writer)
	bin_data = 0
	bin_len = data.Len
	if bin_len > 45 {
		/* The 45 is a limit that appears in all uuencode's */
		state = get_binascii_state(ts, module)
		if state == nil {
			return NULL
		}
		PyErr_SetString(ts, asType(state.Error), "At most 45 bytes at once")
		return NULL
	}

	/* We're lazy and allocate to much (fixed up later) */
	out_len = 2 + (bin_len+2)/3*4
	ascii_data = _PyBytesWriter_Alloc(ts, &writer, out_len)
	if ascii_data < 0 {
		return NULL
	}
	ascii := _PyBytesWriter_AsString(&writer)

	/* Store the length */
	if backtick != 0 && bin_len == 0 {
		ascii[ascii_data] = '`'
	} else {
		ascii[ascii_data] = ' ' + byte(bin_len)
	}
	ascii_data++

	for ; bin_len > 0 || leftbits != 0; bin_len, bin_data = bin_len-1, bin_data+1 {
		/* Shift the data (or padding) into our buffer */
		if bin_len > 0 { /* Data */
			leftchar = (leftchar << 8) | uint32(data.Buf[bin_data])
		} else { /* Padding */
			leftchar <<= 8
		}
		leftbits += 8

		/* See if there are 6-bit groups ready */
		for leftbits >= 6 {
			this_ch = byte((leftchar >> (leftbits - 6)) & 0x3f)
			leftbits -= 6
			if backtick != 0 && this_ch == 0 {
				ascii[ascii_data] = '`'
			} else {
				ascii[ascii_data] = this_ch + ' '
			}
			ascii_data++
		}
	}
	ascii[ascii_data] = '\n' /* Append a courtesy newline */
	ascii_data++

	return _PyBytesWriter_Finish(ts, &writer, ascii_data)
}

/*[clinic input]
binascii.a2b_base64

    data: ascii_buffer
    /
    *
    strict_mode: bool = False

Decode a line of base64 data.

  strict_mode
    When set to True, bytes that are not part of the base64 standard are not allowed.
    The same applies to excess data after padding (= / ==).
[clinic start generated code]*/

// binascii_a2b_base64_impl decodes a line of base64 data.
func binascii_a2b_base64_impl(ts *ThreadState, module Value, data *Py_buffer, strict_mode int) Value {
	ascii_data := data.Buf // const unsigned char *ascii_data
	ascii_len := uint(data.Len)
	var state *binascii_state

	/* Allocate the buffer */
	bin_len := int((ascii_len + 3) / 4 * 3) /* Upper bound, corrected later */
	var writer _PyBytesWriter
	_PyBytesWriter_Init(&writer)
	bin_data := _PyBytesWriter_Alloc(ts, &writer, bin_len)
	if bin_data < 0 {
		return NULL
	}
	bin_data_start := bin_data
	bin := _PyBytesWriter_AsString(&writer)

	quad_pos := 0
	var leftchar byte = 0
	pads := 0
	for i := uint(0); i < ascii_len; i++ {
		this_ch := ascii_data[i]

		/* Check for pad sequences and ignore
		 ** the invalid ones.
		 */
		if this_ch == BASE64_PAD {
			pads++
			if quad_pos >= 2 && quad_pos+pads <= 4 {
				continue
			}
			// See RFC 4648, section-3.3: "specifications MAY ignore the
			// pad character, "=", treating it as non-alphabet data, if
			// it is present before the end of the encoded data" and
			// "the excess pad characters MAY also be ignored."
			if strict_mode == 0 {
				continue
			}
			if quad_pos == 1 {
				/* Set an error below. */
				break
			}
			state = get_binascii_state(ts, module)
			if state != nil {
				msg := "Excess padding not allowed"
				if quad_pos == 0 && i == 0 {
					msg = "Leading padding not allowed"
				}
				PyErr_SetString(ts, asType(state.Error), msg)
			}
			goto error_end
		}

		this_ch = byte(table_a2b_base64[this_ch])
		if this_ch >= 64 {
			// See RFC 4648, section-3.3.
			if strict_mode != 0 {
				state = get_binascii_state(ts, module)
				if state != nil {
					PyErr_SetString(ts, asType(state.Error), "Only base64 data is allowed")
				}
				goto error_end
			}
			continue
		}

		// Characters that are not '=', in the middle of the padding, are
		// not allowed (except when they are). See RFC 4648, section-3.3.
		if pads != 0 && strict_mode != 0 {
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
			leftchar = this_ch
		case 1:
			quad_pos = 2
			bin[bin_data] = (leftchar << 2) | (this_ch >> 4)
			bin_data++
			leftchar = this_ch & 0x0f
		case 2:
			quad_pos = 3
			bin[bin_data] = (leftchar << 4) | (this_ch >> 2)
			bin_data++
			leftchar = this_ch & 0x03
		case 3:
			quad_pos = 0
			bin[bin_data] = (leftchar << 6) | (this_ch)
			bin_data++
			leftchar = 0
		}
	}

	if quad_pos == 1 {
		/* There is exactly one extra valid, non-padding, base64 character.
		 * * This is an invalid length, as there is no possible input that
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

	if quad_pos != 0 && quad_pos+pads < 4 {
		state = get_binascii_state(ts, module)
		if state != nil {
			PyErr_SetString(ts, asType(state.Error), "Incorrect padding")
		}
		goto error_end
	}

	return _PyBytesWriter_Finish(ts, &writer, bin_data)

error_end:
	_PyBytesWriter_Dealloc(&writer)
	return NULL
}

/*[clinic input]
binascii.b2a_base64

    data: Py_buffer
    /
    *
    newline: bool = True

Base64-code line of data.
[clinic start generated code]*/

// binascii_b2a_base64_impl base64-codes a line of data.
func binascii_b2a_base64_impl(ts *ThreadState, module Value, data *Py_buffer, newline int) Value {
	var ascii_data int // unsigned char *ascii_data (a position in the writer's buffer)
	var bin_data int   // const unsigned char *bin_data (a position in data.Buf)
	leftbits := 0
	var this_ch byte
	var leftchar uint32 = 0
	var bin_len, out_len int
	var writer _PyBytesWriter
	var state *binascii_state

	bin_data = 0
	bin_len = data.Len
	_PyBytesWriter_Init(&writer)

	if bin_len > BASE64_MAXBIN {
		state = get_binascii_state(ts, module)
		if state == nil {
			return NULL
		}
		PyErr_SetString(ts, asType(state.Error), "Too much data for base64 line")
		return NULL
	}

	/* We're lazy and allocate too much (fixed up later).
	   "+2" leaves room for up to two pad characters.
	   Note that 'b' gets encoded as 'Yg==\n' (1 in, 5 out). */
	out_len = bin_len*2 + 2
	if newline != 0 {
		out_len++
	}
	ascii_data = _PyBytesWriter_Alloc(ts, &writer, out_len)
	if ascii_data < 0 {
		return NULL
	}
	ascii := _PyBytesWriter_AsString(&writer)

	for ; bin_len > 0; bin_len, bin_data = bin_len-1, bin_data+1 {
		/* Shift the data into our buffer */
		leftchar = (leftchar << 8) | uint32(data.Buf[bin_data])
		leftbits += 8

		/* See if there are 6-bit groups ready */
		for leftbits >= 6 {
			this_ch = byte((leftchar >> (leftbits - 6)) & 0x3f)
			leftbits -= 6
			ascii[ascii_data] = table_b2a_base64[this_ch]
			ascii_data++
		}
	}
	if leftbits == 2 {
		ascii[ascii_data] = table_b2a_base64[(leftchar&3)<<4]
		ascii_data++
		ascii[ascii_data] = BASE64_PAD
		ascii_data++
		ascii[ascii_data] = BASE64_PAD
		ascii_data++
	} else if leftbits == 4 {
		ascii[ascii_data] = table_b2a_base64[(leftchar&0xf)<<2]
		ascii_data++
		ascii[ascii_data] = BASE64_PAD
		ascii_data++
	}
	if newline != 0 {
		ascii[ascii_data] = '\n' /* Append a courtesy newline */
		ascii_data++
	}

	return _PyBytesWriter_Finish(ts, &writer, ascii_data)
}

/*[clinic input]
binascii.crc_hqx

    data: Py_buffer
    crc: unsigned_int(bitwise=True)
    /

Compute CRC-CCITT incrementally.
[clinic start generated code]*/

// binascii_crc_hqx_impl computes CRC-CCITT incrementally.
func binascii_crc_hqx_impl(ts *ThreadState, module Value, data *Py_buffer, crc uint32) Value {
	var bin_data int // const unsigned char *bin_data (a position in data.Buf)
	var len int

	crc &= 0xffff
	bin_data = 0
	len = data.Len

	for len > 0 {
		len--
		crc = ((crc << 8) & 0xff00) ^ uint32(crctab_hqx[(crc>>8)^uint32(data.Buf[bin_data])])
		bin_data++
	}

	return PyLong_FromUnsignedLong(uint64(crc))
}

/*[clinic input]
binascii.crc32 -> unsigned_int

    data: Py_buffer
    crc: unsigned_int(bitwise=True) = 0
    /

Compute CRC-32 incrementally.
[clinic start generated code]*/

// binascii_crc32_impl computes CRC-32 incrementally. orochi: the branch of
// USE_ZLIB_CRC32, with Go's hash/crc32 for zlib's crc32 (see the header).
func binascii_crc32_impl(ts *ThreadState, module Value, data *Py_buffer, crc uint32) uint32 {
	/* This is the same as zlibmodule.c zlib_crc32_impl. It exists in two
	 * modules for historical reasons. */
	/* Releasing the GIL for very small buffers is inefficient
	   and may lower performance */
	if data.Len > 1024*5 {
		buf := data.Buf
		len := data.Len

		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		/* Avoid truncation of length for very large buffers. crc32() takes
		   length as an unsigned int, which may be narrower than Py_ssize_t.
		   We further limit size due to bugs in Apple's macOS zlib.
		   See https://github.com/python/cpython/issues/105967
		*/
		const ZLIB_CRC_CHUNK_SIZE = 0x40000000
		for uint(len) > ZLIB_CRC_CHUNK_SIZE {
			crc = crc32.Update(crc, crc32.IEEETable, buf[:ZLIB_CRC_CHUNK_SIZE])
			buf = buf[ZLIB_CRC_CHUNK_SIZE:]
			len -= ZLIB_CRC_CHUNK_SIZE
		}
		crc = crc32.Update(crc, crc32.IEEETable, buf[:len])
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	} else {
		crc = crc32.Update(crc, crc32.IEEETable, data.Buf[:data.Len])
	}
	return crc & 0xffffffff
}

/*[clinic input]
binascii.b2a_hex

    data: Py_buffer
    sep: object = NULL
        An optional single character or byte to separate hex bytes.
    bytes_per_sep: int = 1
        How many bytes between separators.  Positive values count from the
        right, negative values count from the left.

Hexadecimal representation of binary data.

The return value is a bytes object.  This function is also
available as "hexlify()".

Example:
>>> binascii.b2a_hex(b'\xb9\x01\xef')
b'b901ef'
>>> binascii.hexlify(b'\xb9\x01\xef', ':')
b'b9:01:ef'
>>> binascii.b2a_hex(b'\xb9\x01\xef', b'_', 2)
b'b9_01ef'
[clinic start generated code]*/

// binascii_b2a_hex_impl is the hexadecimal representation of data.
func binascii_b2a_hex_impl(ts *ThreadState, module Value, data *Py_buffer, sep Value,
	bytes_per_sep int) Value {
	return _Py_strhex_bytes_with_sep(ts, data.Buf[:data.Len],
		sep, bytes_per_sep)
}

/*[clinic input]
binascii.hexlify = binascii.b2a_hex

Hexadecimal representation of binary data.

The return value is a bytes object.  This function is also
available as "b2a_hex()".
[clinic start generated code]*/

// binascii_hexlify_impl is the hexadecimal representation of data.
func binascii_hexlify_impl(ts *ThreadState, module Value, data *Py_buffer, sep Value,
	bytes_per_sep int) Value {
	return _Py_strhex_bytes_with_sep(ts, data.Buf[:data.Len],
		sep, bytes_per_sep)
}

/*[clinic input]
binascii.a2b_hex

    hexstr: ascii_buffer
    /

Binary data of hexadecimal representation.

hexstr must contain an even number of hex digits (upper or lower case).
This function is also available as "unhexlify()".
[clinic start generated code]*/

// binascii_a2b_hex_impl is the binary data of the hexadecimal
// representation hexstr.
func binascii_a2b_hex_impl(ts *ThreadState, module Value, hexstr *Py_buffer) Value {
	var argbuf []byte
	var arglen int
	var retval Value
	var retbuf []byte
	var i, j int
	var state *binascii_state

	argbuf = hexstr.Buf
	arglen = hexstr.Len

	/* XXX What should we do about strings with an odd length?  Should
	 * we add an implicit leading zero, or a trailing zero?  For now,
	 * raise an exception.
	 */
	if arglen%2 != 0 {
		state = get_binascii_state(ts, module)
		if state == nil {
			return NULL
		}
		PyErr_SetString(ts, asType(state.Error), "Odd-length string")
		return NULL
	}

	retval = PyBytes_FromStringAndSizeNULL(ts, (arglen / 2))
	if retval.IsNULL() {
		return NULL
	}
	retbuf = bytesData(retval)

	for i, j = 0, 0; i < arglen; i += 2 {
		top := uint(_PyLong_DigitValue[argbuf[i]])
		bot := uint(_PyLong_DigitValue[argbuf[i+1]])
		if top >= 16 || bot >= 16 {
			state = get_binascii_state(ts, module)
			if state == nil {
				return NULL
			}
			PyErr_SetString(ts, asType(state.Error),
				"Non-hexadecimal digit found")
			goto finally
		}
		retbuf[j] = byte((top << 4) + bot)
		j++
	}
	return retval

finally:
	return NULL
}

/*[clinic input]
binascii.unhexlify = binascii.a2b_hex

Binary data of hexadecimal representation.

hexstr must contain an even number of hex digits (upper or lower case).
[clinic start generated code]*/

// binascii_unhexlify_impl is the binary data of the hexadecimal
// representation hexstr.
func binascii_unhexlify_impl(ts *ThreadState, module Value, hexstr *Py_buffer) Value {
	return binascii_a2b_hex_impl(ts, module, hexstr)
}

const MAXLINESIZE = 76

/*[clinic input]
binascii.a2b_qp

    data: ascii_buffer
    header: bool = False

Decode a string of qp-encoded data.
[clinic start generated code]*/

// binascii_a2b_qp_impl decodes a string of qp-encoded data.
func binascii_a2b_qp_impl(ts *ThreadState, module Value, data *Py_buffer, header int) Value {
	var in, out int
	var ch byte
	var ascii_data []byte
	var odata []byte
	var datalen int = 0
	var rv Value

	ascii_data = data.Buf
	datalen = data.Len

	/* We allocate the output same size as input, this is overkill.
	 */
	// orochi: PyMem_Calloc(1, datalen) (see the header).
	if allocTooLarge(datalen) {
		PyErr_NoMemory(ts)
		return NULL
	}
	odata = make([]byte, datalen)

	in, out = 0, 0
	for in < datalen {
		if ascii_data[in] == '=' {
			in++
			if in >= datalen {
				break
			}
			/* Soft line breaks */
			if (ascii_data[in] == '\n') || (ascii_data[in] == '\r') {
				if ascii_data[in] != '\n' {
					for in < datalen && ascii_data[in] != '\n' {
						in++
					}
				}
				if in < datalen {
					in++
				}
			} else if ascii_data[in] == '=' {
				/* broken case from broken python qp */
				odata[out] = '='
				out++
				in++
			} else if (in+1 < datalen) &&
				((ascii_data[in] >= 'A' && ascii_data[in] <= 'F') ||
					(ascii_data[in] >= 'a' && ascii_data[in] <= 'f') ||
					(ascii_data[in] >= '0' && ascii_data[in] <= '9')) &&
				((ascii_data[in+1] >= 'A' && ascii_data[in+1] <= 'F') ||
					(ascii_data[in+1] >= 'a' && ascii_data[in+1] <= 'f') ||
					(ascii_data[in+1] >= '0' && ascii_data[in+1] <= '9')) {
				/* hexval */
				ch = _PyLong_DigitValue[ascii_data[in]] << 4
				in++
				ch |= _PyLong_DigitValue[ascii_data[in]]
				in++
				odata[out] = ch
				out++
			} else {
				odata[out] = '='
				out++
			}
		} else if header != 0 && ascii_data[in] == '_' {
			odata[out] = ' '
			out++
			in++
		} else {
			odata[out] = ascii_data[in]
			in++
			out++
		}
	}
	rv = bytesCopy(odata[:out])
	// PyMem_Free(odata)
	return rv
}

// to_hex writes the two uppercase hexadecimal digits of ch to s[0] and
// s[1].
func to_hex(ch byte, s []byte) int {
	uvalue := uint(ch)

	s[1] = "0123456789ABCDEF"[uvalue%16]
	uvalue = (uvalue / 16)
	s[0] = "0123456789ABCDEF"[uvalue%16]
	return 0
}

/* XXX: This is ridiculously complicated to be backward compatible
 * (mostly) with the quopri module.  It doesn't re-create the quopri
 * module bug where text ending in CRLF has the CR encoded */

/*[clinic input]
binascii.b2a_qp

    data: Py_buffer
    quotetabs: bool = False
    istext: bool = True
    header: bool = False

Encode a string using quoted-printable encoding.

On encoding, when istext is set, newlines are not encoded, and white
space at end of lines is.  When istext is not set, \r and \n (CR/LF)
are both encoded.  When quotetabs is set, space and tabs are encoded.
[clinic start generated code]*/

// binascii_b2a_qp_impl encodes a string using quoted-printable encoding.
func binascii_b2a_qp_impl(ts *ThreadState, module Value, data *Py_buffer, quotetabs int,
	istext int, header int) Value {
	var in, out int
	var databuf []byte
	var odata []byte
	var datalen, odatalen int = 0, 0
	var rv Value
	var linelen uint = 0
	var ch byte
	crlf := 0
	var p int // const unsigned char *p (a position in databuf, -1 for NULL)

	databuf = data.Buf[:data.Len]
	datalen = data.Len

	/* See if this string is using CRLF line ends */
	/* XXX: this function has the side effect of converting all of
	 * the end of lines to be the same depending on this detection
	 * here */
	p = bytes.IndexByte(databuf, '\n') // memchr(databuf, '\n', datalen)
	if (p != -1) && (p > 0) && (databuf[p-1] == '\r') {
		crlf = 1
	}

	/* First, scan to see how many characters need to be encoded */
	in = 0
	for in < datalen {
		delta := 0
		if (databuf[in] > 126) ||
			(databuf[in] == '=') ||
			(header != 0 && databuf[in] == '_') ||
			((databuf[in] == '.') && (linelen == 0) &&
				(in+1 == datalen || databuf[in+1] == '\n' ||
					databuf[in+1] == '\r' || databuf[in+1] == 0)) ||
			(istext == 0 && ((databuf[in] == '\r') || (databuf[in] == '\n'))) ||
			((databuf[in] == '\t' || databuf[in] == ' ') && (in+1 == datalen)) ||
			((databuf[in] < 33) &&
				(databuf[in] != '\r') && (databuf[in] != '\n') &&
				(quotetabs != 0 || ((databuf[in] != '\t') && (databuf[in] != ' ')))) {
			if (linelen + 3) >= MAXLINESIZE {
				linelen = 0
				if crlf != 0 {
					delta += 3
				} else {
					delta += 2
				}
			}
			linelen += 3
			delta += 3
			in++
		} else {
			if istext != 0 &&
				((databuf[in] == '\n') ||
					((in+1 < datalen) && (databuf[in] == '\r') &&
						(databuf[in+1] == '\n'))) {
				linelen = 0
				/* Protect against whitespace on end of line */
				if in != 0 && ((databuf[in-1] == ' ') || (databuf[in-1] == '\t')) {
					delta += 2
				}
				if crlf != 0 {
					delta += 2
				} else {
					delta += 1
				}
				if databuf[in] == '\r' {
					in += 2
				} else {
					in++
				}
			} else {
				if (in+1 != datalen) &&
					(databuf[in+1] != '\n') &&
					(linelen+1) >= MAXLINESIZE {
					linelen = 0
					if crlf != 0 {
						delta += 3
					} else {
						delta += 2
					}
				}
				linelen++
				delta++
				in++
			}
		}
		if maxSsize-delta < odatalen {
			PyErr_NoMemory(ts)
			return NULL
		}
		odatalen += delta
	}

	/* We allocate the output same size as input, this is overkill.
	 */
	// orochi: PyMem_Calloc(1, odatalen) (see the header).
	if allocTooLarge(odatalen) {
		PyErr_NoMemory(ts)
		return NULL
	}
	odata = make([]byte, odatalen)

	in, out, linelen = 0, 0, 0
	for in < datalen {
		if (databuf[in] > 126) ||
			(databuf[in] == '=') ||
			(header != 0 && databuf[in] == '_') ||
			((databuf[in] == '.') && (linelen == 0) &&
				(in+1 == datalen || databuf[in+1] == '\n' ||
					databuf[in+1] == '\r' || databuf[in+1] == 0)) ||
			(istext == 0 && ((databuf[in] == '\r') || (databuf[in] == '\n'))) ||
			((databuf[in] == '\t' || databuf[in] == ' ') && (in+1 == datalen)) ||
			((databuf[in] < 33) &&
				(databuf[in] != '\r') && (databuf[in] != '\n') &&
				(quotetabs != 0 || ((databuf[in] != '\t') && (databuf[in] != ' ')))) {
			if (linelen + 3) >= MAXLINESIZE {
				odata[out] = '='
				out++
				if crlf != 0 {
					odata[out] = '\r'
					out++
				}
				odata[out] = '\n'
				out++
				linelen = 0
			}
			odata[out] = '='
			out++
			to_hex(databuf[in], odata[out:])
			out += 2
			in++
			linelen += 3
		} else {
			if istext != 0 &&
				((databuf[in] == '\n') ||
					((in+1 < datalen) && (databuf[in] == '\r') &&
						(databuf[in+1] == '\n'))) {
				linelen = 0
				/* Protect against whitespace on end of line */
				if out != 0 && ((odata[out-1] == ' ') || (odata[out-1] == '\t')) {
					ch = odata[out-1]
					odata[out-1] = '='
					to_hex(ch, odata[out:])
					out += 2
				}

				if crlf != 0 {
					odata[out] = '\r'
					out++
				}
				odata[out] = '\n'
				out++
				if databuf[in] == '\r' {
					in += 2
				} else {
					in++
				}
			} else {
				if (in+1 != datalen) &&
					(databuf[in+1] != '\n') &&
					(linelen+1) >= MAXLINESIZE {
					odata[out] = '='
					out++
					if crlf != 0 {
						odata[out] = '\r'
						out++
					}
					odata[out] = '\n'
					out++
					linelen = 0
				}
				linelen++
				if header != 0 && databuf[in] == ' ' {
					odata[out] = '_'
					out++
					in++
				} else {
					odata[out] = databuf[in]
					out++
					in++
				}
			}
		}
	}
	rv = bytesCopy(odata[:out])
	// PyMem_Free(odata)
	return rv
}

/* List of functions defined in the module */

// binascii_module_methods are the functions of the binascii module.
var binascii_module_methods = []PyMethodDef{
	BINASCII_A2B_UU_METHODDEF,
	BINASCII_B2A_UU_METHODDEF,
	BINASCII_A2B_BASE64_METHODDEF,
	BINASCII_B2A_BASE64_METHODDEF,
	BINASCII_A2B_HEX_METHODDEF,
	BINASCII_B2A_HEX_METHODDEF,
	BINASCII_HEXLIFY_METHODDEF,
	BINASCII_UNHEXLIFY_METHODDEF,
	BINASCII_CRC_HQX_METHODDEF,
	BINASCII_CRC32_METHODDEF,
	BINASCII_A2B_QP_METHODDEF,
	BINASCII_B2A_QP_METHODDEF,
}

/* Initialization function for the module (*must* be called PyInit_binascii) */
const doc_binascii = "Conversion between binary data and ASCII"

// binascii_exec fills in the binascii module: its state and the exceptions
// Error and Incomplete.
func binascii_exec(ts *ThreadState, module Value) int {
	// orochi: C allocates the state (m_size bytes, zeroed) with the module
	// object; here it is made for the module object (see the header).
	PyModule_SetState(module, &binascii_state{})
	state := get_binascii_state(ts, module)
	if state == nil {
		return -1
	}

	state.Error = PyErr_NewException(ts, "binascii.Error", typeValue(PyExc_ValueError), nil)
	if PyModule_AddObjectRef(ts, module, "Error", state.Error) < 0 {
		return -1
	}

	state.Incomplete = PyErr_NewException(ts, "binascii.Incomplete", NULL, nil)
	if PyModule_AddObjectRef(ts, module, "Incomplete", state.Incomplete) < 0 {
		return -1
	}

	return 0
}

// binasciimodule is the definition of the binascii module.
var binasciimodule = PyModuleDef{
	MName:    "binascii",
	MDoc:     doc_binascii,
	MMethods: binascii_module_methods,
	MExec:    binascii_exec,
}

// PyInit_binascii makes the binascii module.
func PyInit_binascii(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &binasciimodule)
}

/* Modules/clinic/binascii.c.h */

const binascii_a2b_uu__doc__ = "a2b_uu($module, data, /)\n" +
	"--\n" +
	"\n" +
	"Decode a line of uuencoded data."

// binascii_a2b_uu is binascii.a2b_uu(data) as Argument Clinic generates it.
func binascii_a2b_uu(ts *ThreadState, module Value, arg Value) Value {
	return_value := NULL
	var data Py_buffer // {NULL, NULL}

	if ascii_buffer_converter(ts, arg, &data) == 0 {
		goto exit
	}
	return_value = binascii_a2b_uu_impl(ts, module, &data)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

const binascii_b2a_uu__doc__ = "b2a_uu($module, data, /, *, backtick=False)\n" +
	"--\n" +
	"\n" +
	"Uuencode line of data."

var binascii_b2a_uu_parser = _PyArg_Parser{keywords: []string{"", "backtick"}, fname: "b2a_uu"}

// binascii_b2a_uu is the parsing of binascii.b2a_uu's arguments that
// Argument Clinic generates.
func binascii_b2a_uu(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var data Py_buffer        // {NULL, NULL}
	backtick := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_b2a_uu_parser,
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
	backtick = PyObject_IsTrue(ts, args[1])
	if backtick < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = binascii_b2a_uu_impl(ts, module, &data, backtick)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

const binascii_a2b_base64__doc__ = "a2b_base64($module, data, /, *, strict_mode=False)\n" +
	"--\n" +
	"\n" +
	"Decode a line of base64 data.\n" +
	"\n" +
	"  strict_mode\n" +
	"    When set to True, bytes that are not part of the base64 standard are not allowed.\n" +
	"    The same applies to excess data after padding (= / ==)."

var binascii_a2b_base64_parser = _PyArg_Parser{keywords: []string{"", "strict_mode"}, fname: "a2b_base64"}

// binascii_a2b_base64 is the parsing of binascii.a2b_base64's arguments
// that Argument Clinic generates.
func binascii_a2b_base64(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var data Py_buffer        // {NULL, NULL}
	strict_mode := 0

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
	strict_mode = PyObject_IsTrue(ts, args[1])
	if strict_mode < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = binascii_a2b_base64_impl(ts, module, &data, strict_mode)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

const binascii_b2a_base64__doc__ = "b2a_base64($module, data, /, *, newline=True)\n" +
	"--\n" +
	"\n" +
	"Base64-code line of data."

var binascii_b2a_base64_parser = _PyArg_Parser{keywords: []string{"", "newline"}, fname: "b2a_base64"}

// binascii_b2a_base64 is the parsing of binascii.b2a_base64's arguments
// that Argument Clinic generates.
func binascii_b2a_base64(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var data Py_buffer        // {NULL, NULL}
	newline := 1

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
	newline = PyObject_IsTrue(ts, args[1])
	if newline < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = binascii_b2a_base64_impl(ts, module, &data, newline)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

const binascii_crc_hqx__doc__ = "crc_hqx($module, data, crc, /)\n" +
	"--\n" +
	"\n" +
	"Compute CRC-CCITT incrementally."

// binascii_crc_hqx is the parsing of binascii.crc_hqx's arguments that
// Argument Clinic generates.
func binascii_crc_hqx(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer // {NULL, NULL}
	var crc uint32

	if !_PyArg_CheckPositional(ts, "crc_hqx", nargs, 2, 2) {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	crc = uint32(PyLong_AsUnsignedLongMask(ts, args[1]))
	if crc == ^uint32(0) /* (unsigned int)-1 */ && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = binascii_crc_hqx_impl(ts, module, &data, crc)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

const binascii_crc32__doc__ = "crc32($module, data, crc=0, /)\n" +
	"--\n" +
	"\n" +
	"Compute CRC-32 incrementally."

// binascii_crc32 is the parsing of binascii.crc32's arguments that Argument
// Clinic generates.
func binascii_crc32(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer // {NULL, NULL}
	var crc uint32 = 0
	var _return_value uint32

	if !_PyArg_CheckPositional(ts, "crc32", nargs, 1, 2) {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	crc = uint32(PyLong_AsUnsignedLongMask(ts, args[1]))
	if crc == ^uint32(0) /* (unsigned int)-1 */ && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	_return_value = binascii_crc32_impl(ts, module, &data, crc)
	if (_return_value == ^uint32(0)) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromUnsignedLong(uint64(_return_value))

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

const binascii_b2a_hex__doc__ = "b2a_hex($module, /, data, sep=<unrepresentable>, bytes_per_sep=1)\n" +
	"--\n" +
	"\n" +
	"Hexadecimal representation of binary data.\n" +
	"\n" +
	"  sep\n" +
	"    An optional single character or byte to separate hex bytes.\n" +
	"  bytes_per_sep\n" +
	"    How many bytes between separators.  Positive values count from the\n" +
	"    right, negative values count from the left.\n" +
	"\n" +
	"The return value is a bytes object.  This function is also\n" +
	"available as \"hexlify()\".\n" +
	"\n" +
	"Example:\n" +
	">>> binascii.b2a_hex(b'\\xb9\\x01\\xef')\n" +
	"b'b901ef'\n" +
	">>> binascii.hexlify(b'\\xb9\\x01\\xef', ':')\n" +
	"b'b9:01:ef'\n" +
	">>> binascii.b2a_hex(b'\\xb9\\x01\\xef', b'_', 2)\n" +
	"b'b9_01ef'"

var binascii_b2a_hex_parser = _PyArg_Parser{keywords: []string{"data", "sep", "bytes_per_sep"}, fname: "b2a_hex"}

// binascii_b2a_hex is the parsing of binascii.b2a_hex's arguments that
// Argument Clinic generates.
func binascii_b2a_hex(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var data Py_buffer        // {NULL, NULL}
	sep := NULL
	bytes_per_sep := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_b2a_hex_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		sep = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	bytes_per_sep = PyLong_AsInt(ts, args[2])
	if bytes_per_sep == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_pos:
	return_value = binascii_b2a_hex_impl(ts, module, &data, sep, bytes_per_sep)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

const binascii_hexlify__doc__ = "hexlify($module, /, data, sep=<unrepresentable>, bytes_per_sep=1)\n" +
	"--\n" +
	"\n" +
	"Hexadecimal representation of binary data.\n" +
	"\n" +
	"  sep\n" +
	"    An optional single character or byte to separate hex bytes.\n" +
	"  bytes_per_sep\n" +
	"    How many bytes between separators.  Positive values count from the\n" +
	"    right, negative values count from the left.\n" +
	"\n" +
	"The return value is a bytes object.  This function is also\n" +
	"available as \"b2a_hex()\"."

var binascii_hexlify_parser = _PyArg_Parser{keywords: []string{"data", "sep", "bytes_per_sep"}, fname: "hexlify"}

// binascii_hexlify is the parsing of binascii.hexlify's arguments that
// Argument Clinic generates.
func binascii_hexlify(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var data Py_buffer        // {NULL, NULL}
	sep := NULL
	bytes_per_sep := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_hexlify_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		sep = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	bytes_per_sep = PyLong_AsInt(ts, args[2])
	if bytes_per_sep == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_pos:
	return_value = binascii_hexlify_impl(ts, module, &data, sep, bytes_per_sep)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

const binascii_a2b_hex__doc__ = "a2b_hex($module, hexstr, /)\n" +
	"--\n" +
	"\n" +
	"Binary data of hexadecimal representation.\n" +
	"\n" +
	"hexstr must contain an even number of hex digits (upper or lower case).\n" +
	"This function is also available as \"unhexlify()\"."

// binascii_a2b_hex is binascii.a2b_hex(hexstr) as Argument Clinic
// generates it.
func binascii_a2b_hex(ts *ThreadState, module Value, arg Value) Value {
	return_value := NULL
	var hexstr Py_buffer // {NULL, NULL}

	if ascii_buffer_converter(ts, arg, &hexstr) == 0 {
		goto exit
	}
	return_value = binascii_a2b_hex_impl(ts, module, &hexstr)

exit:
	/* Cleanup for hexstr */
	if !hexstr.Obj.IsNULL() {
		PyBuffer_Release(ts, &hexstr)
	}

	return return_value
}

const binascii_unhexlify__doc__ = "unhexlify($module, hexstr, /)\n" +
	"--\n" +
	"\n" +
	"Binary data of hexadecimal representation.\n" +
	"\n" +
	"hexstr must contain an even number of hex digits (upper or lower case)."

// binascii_unhexlify is binascii.unhexlify(hexstr) as Argument Clinic
// generates it.
func binascii_unhexlify(ts *ThreadState, module Value, arg Value) Value {
	return_value := NULL
	var hexstr Py_buffer // {NULL, NULL}

	if ascii_buffer_converter(ts, arg, &hexstr) == 0 {
		goto exit
	}
	return_value = binascii_unhexlify_impl(ts, module, &hexstr)

exit:
	/* Cleanup for hexstr */
	if !hexstr.Obj.IsNULL() {
		PyBuffer_Release(ts, &hexstr)
	}

	return return_value
}

const binascii_a2b_qp__doc__ = "a2b_qp($module, /, data, header=False)\n" +
	"--\n" +
	"\n" +
	"Decode a string of qp-encoded data."

var binascii_a2b_qp_parser = _PyArg_Parser{keywords: []string{"data", "header"}, fname: "a2b_qp"}

// binascii_a2b_qp is the parsing of binascii.a2b_qp's arguments that
// Argument Clinic generates.
func binascii_a2b_qp(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var data Py_buffer        // {NULL, NULL}
	header := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_a2b_qp_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if ascii_buffer_converter(ts, args[0], &data) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	header = PyObject_IsTrue(ts, args[1])
	if header < 0 {
		goto exit
	}
skip_optional_pos:
	return_value = binascii_a2b_qp_impl(ts, module, &data, header)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

const binascii_b2a_qp__doc__ = "b2a_qp($module, /, data, quotetabs=False, istext=True, header=False)\n" +
	"--\n" +
	"\n" +
	"Encode a string using quoted-printable encoding.\n" +
	"\n" +
	"On encoding, when istext is set, newlines are not encoded, and white\n" +
	"space at end of lines is.  When istext is not set, \\r and \\n (CR/LF)\n" +
	"are both encoded.  When quotetabs is set, space and tabs are encoded."

var binascii_b2a_qp_parser = _PyArg_Parser{keywords: []string{"data", "quotetabs", "istext", "header"}, fname: "b2a_qp"}

// binascii_b2a_qp is the parsing of binascii.b2a_qp's arguments that
// Argument Clinic generates.
func binascii_b2a_qp(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var data Py_buffer        // {NULL, NULL}
	quotetabs := 0
	istext := 1
	header := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &binascii_b2a_qp_parser,
		/*minpos*/ 1 /*maxpos*/, 4 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		quotetabs = PyObject_IsTrue(ts, args[1])
		if quotetabs < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[2].IsNULL() {
		istext = PyObject_IsTrue(ts, args[2])
		if istext < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	header = PyObject_IsTrue(ts, args[3])
	if header < 0 {
		goto exit
	}
skip_optional_pos:
	return_value = binascii_b2a_qp_impl(ts, module, &data, quotetabs, istext, header)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

var (
	BINASCII_A2B_UU_METHODDEF = PyMethodDef{MlName: "a2b_uu", MlMeth: methO(binascii_a2b_uu),
		MlFlags: METH_O, MlDoc: binascii_a2b_uu__doc__}
	BINASCII_B2A_UU_METHODDEF = PyMethodDef{MlName: "b2a_uu", MlMeth: methFastcallKw(binascii_b2a_uu),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: binascii_b2a_uu__doc__}
	BINASCII_A2B_BASE64_METHODDEF = PyMethodDef{MlName: "a2b_base64", MlMeth: methFastcallKw(binascii_a2b_base64),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: binascii_a2b_base64__doc__}
	BINASCII_B2A_BASE64_METHODDEF = PyMethodDef{MlName: "b2a_base64", MlMeth: methFastcallKw(binascii_b2a_base64),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: binascii_b2a_base64__doc__}
	BINASCII_CRC_HQX_METHODDEF = PyMethodDef{MlName: "crc_hqx", MlMeth: methFastcall(binascii_crc_hqx),
		MlFlags: METH_FASTCALL, MlDoc: binascii_crc_hqx__doc__}
	BINASCII_CRC32_METHODDEF = PyMethodDef{MlName: "crc32", MlMeth: methFastcall(binascii_crc32),
		MlFlags: METH_FASTCALL, MlDoc: binascii_crc32__doc__}
	BINASCII_B2A_HEX_METHODDEF = PyMethodDef{MlName: "b2a_hex", MlMeth: methFastcallKw(binascii_b2a_hex),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: binascii_b2a_hex__doc__}
	BINASCII_HEXLIFY_METHODDEF = PyMethodDef{MlName: "hexlify", MlMeth: methFastcallKw(binascii_hexlify),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: binascii_hexlify__doc__}
	BINASCII_A2B_HEX_METHODDEF = PyMethodDef{MlName: "a2b_hex", MlMeth: methO(binascii_a2b_hex),
		MlFlags: METH_O, MlDoc: binascii_a2b_hex__doc__}
	BINASCII_UNHEXLIFY_METHODDEF = PyMethodDef{MlName: "unhexlify", MlMeth: methO(binascii_unhexlify),
		MlFlags: METH_O, MlDoc: binascii_unhexlify__doc__}
	BINASCII_A2B_QP_METHODDEF = PyMethodDef{MlName: "a2b_qp", MlMeth: methFastcallKw(binascii_a2b_qp),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: binascii_a2b_qp__doc__}
	BINASCII_B2A_QP_METHODDEF = PyMethodDef{MlName: "b2a_qp", MlMeth: methFastcallKw(binascii_b2a_qp),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: binascii_b2a_qp__doc__}
)

func init() {
	PyImport_AppendInittab("binascii", PyInit_binascii)
}
