// Translates Python/pystrhex.c of CPython 3.15.3: the hexadecimal
// formatting of bytes (bytes.hex, bytearray.hex, memoryview.hex, binascii
// and hashlib), with the declarations of Include/internal/pycore_strhex.h.
//
// orochi: argbuf and arglen are a []byte. bytes_per_sep_group is C's
// Py_ssize_t (an int in 3.14). Py_hexdigits is bytesobject.go's (C's is in
// Python/codecs.c). The hexlify with vector instructions is one that works
// on 64-bit words.

package vm

import "encoding/binary"

/* Format bytes as hexadecimal */

func _Py_strhex_impl(ts *ThreadState, argbuf []byte,
	sep Value, bytes_per_sep_group int,
	return_bytes int) Value {
	arglen := len(argbuf)

	var sep_char byte = 0 // Py_UCS1
	if !sep.IsNULL() {
		seplen := PyObject_Length(ts, sep)
		if seplen < 0 {
			return NULL
		}
		if seplen != 1 {
			PyErr_SetString(ts, PyExc_ValueError, "sep must be length 1.")
			return NULL
		}
		if PyUnicode_Check(sep) {
			if PyUnicode_KIND(asStr(sep)) != PyUnicode_1BYTE_KIND {
				PyErr_SetString(ts, PyExc_ValueError, "sep must be ASCII.")
				return NULL
			}
			sep_char = byte(PyUnicode_READ_CHAR(asStr(sep), 0))
		} else if PyBytes_Check(sep) {
			sep_char = PyBytes_AS_STRING(sep)[0]
		} else {
			PyErr_SetString(ts, PyExc_TypeError, "sep must be str or bytes.")
			return NULL
		}
		if sep_char > 127 && return_bytes == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "sep must be ASCII.")
			return NULL
		}
	} else {
		bytes_per_sep_group = 0
	}
	// _Py_ABS_CAST(size_t, bytes_per_sep_group)
	var abs_bytes_per_sep uint64
	if bytes_per_sep_group < 0 {
		abs_bytes_per_sep = uint64(0) - uint64(bytes_per_sep_group)
	} else {
		abs_bytes_per_sep = uint64(bytes_per_sep_group)
	}
	resultlen := 0
	if bytes_per_sep_group != 0 && arglen > 0 {
		/* How many sep characters we'll be inserting. */
		resultlen = int(uint64(arglen-1) / abs_bytes_per_sep)
	}
	/* Bounds checking for our Py_ssize_t indices. */
	if arglen >= maxSsize/2-resultlen {
		return PyErr_NoMemory(ts)
	}
	resultlen += arglen * 2

	if abs_bytes_per_sep >= uint64(arglen) {
		bytes_per_sep_group = 0
		abs_bytes_per_sep = 0
	}

	var retval Value
	var retbuf []byte // Py_UCS1 *
	if return_bytes != 0 {
		/* If _PyBytes_FromSize() were public we could avoid malloc+copy. */
		retval = PyBytes_FromStringAndSizeNULL(ts, resultlen)
		if retval.IsNULL() {
			return NULL
		}
		retbuf = bytesData(retval)
	} else {
		u := PyUnicode_New(ts, resultlen, 127)
		if u == nil {
			return NULL
		}
		retval = u.value()
		retbuf = PyUnicode_1BYTE_DATA(u)
	}

	/* Hexlify */
	var i, j int
	var c byte

	if bytes_per_sep_group == 0 {
		_Py_hexlify(argbuf, retbuf)
	} else {
		/* The number of complete chunk+sep periods */
		chunks := int(uint64(arglen-1) / abs_bytes_per_sep)
		var chunk int
		var k uint64

		if bytes_per_sep_group < 0 {
			i, j = 0, 0
			for chunk = 0; chunk < chunks; chunk++ {
				for k = 0; k < abs_bytes_per_sep; k++ {
					c = argbuf[i]
					i++
					retbuf[j] = Py_hexdigits[c>>4]
					j++
					retbuf[j] = Py_hexdigits[c&0x0f]
					j++
				}
				retbuf[j] = sep_char
				j++
			}
			for i < arglen {
				c = argbuf[i]
				i++
				retbuf[j] = Py_hexdigits[c>>4]
				j++
				retbuf[j] = Py_hexdigits[c&0x0f]
				j++
			}
		} else {
			i = arglen - 1
			j = resultlen - 1
			for chunk = 0; chunk < chunks; chunk++ {
				for k = 0; k < abs_bytes_per_sep; k++ {
					c = argbuf[i]
					i--
					retbuf[j] = Py_hexdigits[c&0x0f]
					j--
					retbuf[j] = Py_hexdigits[c>>4]
					j--
				}
				retbuf[j] = sep_char
				j--
			}
			for i >= 0 {
				c = argbuf[i]
				i--
				retbuf[j] = Py_hexdigits[c&0x0f]
				j--
				retbuf[j] = Py_hexdigits[c>>4]
				j--
			}
		}
	}

	return retval
}

// _Py_hexlify writes the hex digits of the bytes of src to dst, which is
// twice as long.
//
// orochi: _Py_hexlify_simd of C makes the digits of 16 bytes at once with
// vector instructions; here they are made for 4 bytes at once in a uint64.
func _Py_hexlify(src, dst []byte) {
	for len(src) >= 8 && len(dst) >= 16 {
		binary.LittleEndian.PutUint64(dst, hexlify4(binary.LittleEndian.Uint32(src)))
		binary.LittleEndian.PutUint64(dst[8:], hexlify4(binary.LittleEndian.Uint32(src[4:])))
		src, dst = src[8:], dst[16:]
	}
	for i, c := range src {
		dst[2*i] = Py_hexdigits[c>>4]
		dst[2*i+1] = Py_hexdigits[c&0x0f]
	}
}

// hexlify4 returns the 8 hex digits of the 4 bytes of v, the lowest byte
// first in both.
func hexlify4(v uint32) uint64 {
	const ones = 0x0101010101010101
	x := uint64(v)
	x = (x | x<<16) & 0x0000ffff0000ffff
	x = (x | x<<8) & 0x00ff00ff00ff00ff
	// Interleave the high and low digits.
	x = x>>4&0x000f000f000f000f | x&0x000f000f000f000f<<8
	letters := (x + 6*ones) >> 4 & ones // 1 for a digit over 9
	return x + '0'*ones + letters*('a'-'0'-10)
}

// _Py_strhex returns a str() containing the hex representation of argbuf.
func _Py_strhex(ts *ThreadState, argbuf []byte) Value {
	return _Py_strhex_impl(ts, argbuf, NULL, 0, 0)
}

/* Same as above but returns a bytes() instead of str() to avoid the
 * need to decode the str() when bytes are needed. */

// _Py_strhex_bytes returns a bytes() containing the ASCII hex
// representation of argbuf.
func _Py_strhex_bytes(ts *ThreadState, argbuf []byte) Value {
	return _Py_strhex_impl(ts, argbuf, NULL, 0, 1)
}

/* These variants include support for a separator between every N bytes: */

// _Py_strhex_with_sep is _Py_strhex with sep between every bytes_per_group
// bytes (counted from the right, or from the left when negative).
func _Py_strhex_with_sep(ts *ThreadState, argbuf []byte,
	sep Value, bytes_per_group int) Value {
	return _Py_strhex_impl(ts, argbuf, sep, bytes_per_group, 0)
}

/* Same as above but returns a bytes() instead of str() to avoid the
 * need to decode the str() when bytes are needed. */

// _Py_strhex_bytes_with_sep is _Py_strhex_bytes with sep between every
// bytes_per_group bytes.
func _Py_strhex_bytes_with_sep(ts *ThreadState, argbuf []byte,
	sep Value, bytes_per_group int) Value {
	return _Py_strhex_impl(ts, argbuf, sep, bytes_per_group, 1)
}
