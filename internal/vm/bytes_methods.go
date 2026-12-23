// Translates Objects/bytes_methods.c of CPython 3.15.3 and the byte string
// instances of the stringlib templates that Objects/bytesobject.c and
// Objects/bytearrayobject.c compile: Objects/stringlib/join.h,
// partition.h, split.h, ctype.h and transmogrify.h (with the Argument
// Clinic code of Objects/stringlib/clinic/transmogrify.h.h before the
// functions it parses for).
//
// orochi: C compiles each template once per type, with the STRINGLIB_*
// macros of the type; here the templates are generic functions whose type
// parameter implements stringlibBytes (bytesStringlib for bytes,
// bytearrayobject.go's bytearrayStringlib for bytearray). fastsearch.h,
// find.h, count.h and find_max_char.h, which bytes_methods.c and the
// templates use, are the ucslib_ functions of stringlib.go with uint8
// code units: their byte instance is the same code (memchr and memrchr
// are bytes.IndexByte and bytes.LastIndexByte there). A C pointer and
// length pair (cptr, len) is a []byte of length len, and a pointer into
// it an int offset. The character classes of pyctype.h are those of
// pyctype.go, pystrtod.go and unicode_codecs.go.

package vm

import (
	"bytes"
	"unsafe"
)

// --- Objects/bytes_methods.c ------------------------------------------------

const _Py_isspace__doc__ = "B.isspace() -> bool\n" +
	"\n" +
	"Return True if all characters in B are whitespace\n" +
	"and there is at least one character in B, False otherwise."

// _Py_bytes_isspace is B.isspace() of the bytes cptr.
func _Py_bytes_isspace(cptr []byte) Value {
	len := len(cptr)
	p := 0
	var e int

	/* Shortcut for single character strings */
	if len == 1 && Py_ISSPACE(cptr[p]) {
		return Py_True
	}

	/* Special case for empty strings */
	if len == 0 {
		return Py_False
	}

	e = p + len
	for ; p < e; p++ {
		if !Py_ISSPACE(cptr[p]) {
			return Py_False
		}
	}
	return Py_True
}

const _Py_isalpha__doc__ = "B.isalpha() -> bool\n" +
	"\n" +
	"Return True if all characters in B are alphabetic\n" +
	"and there is at least one character in B, False otherwise."

// _Py_bytes_isalpha is B.isalpha() of the bytes cptr.
func _Py_bytes_isalpha(cptr []byte) Value {
	len := len(cptr)
	p := 0
	var e int

	/* Shortcut for single character strings */
	if len == 1 && Py_ISALPHA(cptr[p]) {
		return Py_True
	}

	/* Special case for empty strings */
	if len == 0 {
		return Py_False
	}

	e = p + len
	for ; p < e; p++ {
		if !Py_ISALPHA(cptr[p]) {
			return Py_False
		}
	}
	return Py_True
}

const _Py_isalnum__doc__ = "B.isalnum() -> bool\n" +
	"\n" +
	"Return True if all characters in B are alphanumeric\n" +
	"and there is at least one character in B, False otherwise."

// _Py_bytes_isalnum is B.isalnum() of the bytes cptr.
func _Py_bytes_isalnum(cptr []byte) Value {
	len := len(cptr)
	p := 0
	var e int

	/* Shortcut for single character strings */
	if len == 1 && Py_ISALNUM(cptr[p]) {
		return Py_True
	}

	/* Special case for empty strings */
	if len == 0 {
		return Py_False
	}

	e = p + len
	for ; p < e; p++ {
		if !Py_ISALNUM(cptr[p]) {
			return Py_False
		}
	}
	return Py_True
}

const _Py_isdigit__doc__ = "B.isdigit() -> bool\n" +
	"\n" +
	"Return True if all characters in B are digits\n" +
	"and there is at least one character in B, False otherwise."

// _Py_bytes_isdigit is B.isdigit() of the bytes cptr.
func _Py_bytes_isdigit(cptr []byte) Value {
	len := len(cptr)
	p := 0
	var e int

	/* Shortcut for single character strings */
	if len == 1 && Py_ISDIGIT(cptr[p]) {
		return Py_True
	}

	/* Special case for empty strings */
	if len == 0 {
		return Py_False
	}

	e = p + len
	for ; p < e; p++ {
		if !Py_ISDIGIT(cptr[p]) {
			return Py_False
		}
	}
	return Py_True
}

const _Py_islower__doc__ = "B.islower() -> bool\n" +
	"\n" +
	"Return True if all cased characters in B are lowercase and there is\n" +
	"at least one cased character in B, False otherwise."

// _Py_bytes_islower is B.islower() of the bytes cptr.
func _Py_bytes_islower(cptr []byte) Value {
	len := len(cptr)
	p := 0
	var e int
	var cased int

	/* Shortcut for single character strings */
	if len == 1 {
		return PyBool_FromLong(Py_ISLOWER(cptr[p]))
	}

	/* Special case for empty strings */
	if len == 0 {
		return Py_False
	}

	e = p + len
	cased = 0
	for ; p < e; p++ {
		if Py_ISUPPER(cptr[p]) {
			return Py_False
		} else if cased == 0 && Py_ISLOWER(cptr[p]) {
			cased = 1
		}
	}
	return PyBool_FromLong(cased != 0)
}

const _Py_isupper__doc__ = "B.isupper() -> bool\n" +
	"\n" +
	"Return True if all cased characters in B are uppercase and there is\n" +
	"at least one cased character in B, False otherwise."

// _Py_bytes_isupper is B.isupper() of the bytes cptr.
func _Py_bytes_isupper(cptr []byte) Value {
	len := len(cptr)
	p := 0
	var e int
	var cased int

	/* Shortcut for single character strings */
	if len == 1 {
		return PyBool_FromLong(Py_ISUPPER(cptr[p]))
	}

	/* Special case for empty strings */
	if len == 0 {
		return Py_False
	}

	e = p + len
	cased = 0
	for ; p < e; p++ {
		if Py_ISLOWER(cptr[p]) {
			return Py_False
		} else if cased == 0 && Py_ISUPPER(cptr[p]) {
			cased = 1
		}
	}
	return PyBool_FromLong(cased != 0)
}

const _Py_istitle__doc__ = "B.istitle() -> bool\n" +
	"\n" +
	"Return True if B is a titlecased string and there is at least one\n" +
	"character in B, i.e. uppercase characters may only follow uncased\n" +
	"characters and lowercase characters only cased ones. Return False\n" +
	"otherwise."

// _Py_bytes_istitle is B.istitle() of the bytes cptr.
func _Py_bytes_istitle(cptr []byte) Value {
	len := len(cptr)
	p := 0
	var e int
	var cased, previous_is_cased int

	if len == 1 {
		if Py_ISUPPER(cptr[p]) {
			return Py_True
		}
		return Py_False
	}

	/* Special case for empty strings */
	if len == 0 {
		return Py_False
	}

	e = p + len
	cased = 0
	previous_is_cased = 0
	for ; p < e; p++ {
		ch := cptr[p]

		if Py_ISUPPER(ch) {
			if previous_is_cased != 0 {
				return Py_False
			}
			previous_is_cased = 1
			cased = 1
		} else if Py_ISLOWER(ch) {
			if previous_is_cased == 0 {
				return Py_False
			}
			previous_is_cased = 1
			cased = 1
		} else {
			previous_is_cased = 0
		}
	}
	return PyBool_FromLong(cased != 0)
}

const _Py_lower__doc__ = "B.lower() -> copy of B\n" +
	"\n" +
	"Return a copy of B with all ASCII characters converted to lowercase."

// _Py_bytes_lower writes the bytes cptr converted to lowercase to result.
func _Py_bytes_lower(result []byte, cptr []byte) {
	for i := asciiCaseWords(result, cptr, 'A'); i < len(cptr); i++ {
		result[i] = Py_TOLOWER(cptr[i])
	}
}

const _Py_upper__doc__ = "B.upper() -> copy of B\n" +
	"\n" +
	"Return a copy of B with all ASCII characters converted to uppercase."

// _Py_bytes_upper writes the bytes cptr converted to uppercase to result.
func _Py_bytes_upper(result []byte, cptr []byte) {
	for i := asciiCaseWords(result, cptr, 'a'); i < len(cptr); i++ {
		result[i] = Py_TOUPPER(cptr[i])
	}
}

// asciiCaseWords writes the bytes of s to result, which is as long, with the
// case of the 26 letters from first on changed, eight at a time, and returns
// how many it has written (orochi's own).
func asciiCaseWords(result, s []byte, first uint64) int {
	n := min(len(s), len(result)) &^ 7
	in, out := unsafe.Pointer(unsafe.SliceData(s)), unsafe.Pointer(unsafe.SliceData(result))
	for i := 0; i < n; i += 8 {
		w := wordAt(in, i)
		letters := asciiLetters(w&^wordHighs, first*wordOnes) &^ w
		putWord(out, i, w^letters>>2)
	}
	return n
}

const _Py_title__doc__ = "B.title() -> copy of B\n" +
	"\n" +
	"Return a titlecased version of B, i.e. ASCII words start with\n" +
	"uppercase characters, all remaining cased characters have lowercase."

// _Py_bytes_title writes the titlecased version of the bytes s to result.
func _Py_bytes_title(result []byte, s []byte) {
	len := len(s)
	var i int
	previous_is_cased := 0

	for i = 0; i < len; i++ {
		c := s[i] // Py_CHARMASK(*s++)
		if Py_ISLOWER(c) {
			if previous_is_cased == 0 {
				c = Py_TOUPPER(c)
			}
			previous_is_cased = 1
		} else if Py_ISUPPER(c) {
			if previous_is_cased != 0 {
				c = Py_TOLOWER(c)
			}
			previous_is_cased = 1
		} else {
			previous_is_cased = 0
		}
		result[i] = c // *result++ = c
	}
}

const _Py_capitalize__doc__ = "B.capitalize() -> copy of B\n" +
	"\n" +
	"Return a copy of B with only its first character capitalized (ASCII)\n" +
	"and the rest lower-cased."

// _Py_bytes_capitalize writes the bytes s with the first one in uppercase
// and the rest in lowercase to result.
func _Py_bytes_capitalize(result []byte, s []byte) {
	len := len(s)
	if len > 0 {
		result[0] = Py_TOUPPER(s[0])
		_Py_bytes_lower(result[1:], s[1:len])
	}
}

const _Py_swapcase__doc__ = "B.swapcase() -> copy of B\n" +
	"\n" +
	"Return a copy of B with uppercase ASCII characters converted\n" +
	"to lowercase ASCII and vice versa."

// _Py_bytes_swapcase writes the bytes s with the case of each ASCII letter
// swapped to result.
func _Py_bytes_swapcase(result []byte, s []byte) {
	len := len(s)
	var i int

	for i = 0; i < len; i++ {
		c := s[i] // Py_CHARMASK(*s++)
		if Py_ISLOWER(c) {
			result[i] = Py_TOUPPER(c)
		} else if Py_ISUPPER(c) {
			result[i] = Py_TOLOWER(c)
		} else {
			result[i] = c
		}
	}
}

const _Py_maketrans__doc__ = "B.maketrans(frm, to) -> translation table\n" +
	"\n" +
	"Return a translation table (a bytes object of length 256) suitable\n" +
	"for use in the bytes or bytearray translate method where each byte\n" +
	"in frm is mapped to the byte at the same position in to.\n" +
	"The bytes objects frm and to must be of the same length."

// _Py_bytes_maketrans returns the translation table that maps each byte of
// frm to the byte at the same position in to.
func _Py_bytes_maketrans(ts *ThreadState, frm *Py_buffer, to *Py_buffer) Value {
	var res Value
	var i int
	var p []byte

	if frm.Len != to.Len {
		PyErr_Format(ts, PyExc_ValueError,
			"maketrans arguments must have same length")
		return NULL
	}
	res = PyBytes_FromStringAndSizeNULL(ts, 256)
	if res.IsNULL() {
		return NULL
	}
	p = bytesData(res)
	for i = 0; i < 256; i++ {
		p[i] = byte(i)
	}
	for i = 0; i < frm.Len; i++ {
		p[frm.Buf[i]] = to.Buf[i]
	}

	return res
}

/*
Wraps stringlib_parse_args_finds() and additionally checks the first
argument type.

In case the first argument is a bytes-like object, sets it to subobj,
and doesn't touch the byte parameter.
In case it is an integer in range(0, 256), writes the integer value
to byte, and sets subobj to NULL.

The other parameters are similar to those of
stringlib_parse_args_finds().
*/

// parse_args_finds_byte accepts *subobj, a bytes-like object or an int in
// range(256); for an int it sets *subobj to NULL and *pbyte to the int. It
// returns 0 with an exception set for anything else.
func parse_args_finds_byte(ts *ThreadState, function_name string, subobj *Value, pbyte *byte) int {
	if PyObject_CheckBuffer(*subobj) {
		return 1
	}

	if !_PyIndex_Check(*subobj) {
		PyErr_Format(ts, PyExc_TypeError,
			"argument should be integer or bytes-like object, "+
				"not '%.200s'",
			Py_TYPE(*subobj).TpName)
		return 0
	}

	ival := PyNumber_AsSsize_t(ts, *subobj, nil)
	if ival == -1 && PyErr_Occurred(ts) != nil {
		return 0
	}
	if ival < 0 || ival > 255 {
		PyErr_SetString(ts, PyExc_ValueError, "byte must be in range(0, 256)")
		return 0
	}

	*subobj = NULL
	*pbyte = byte(ival)
	return 1
}

// find_internal returns the index of the first (dir > 0) or last subobj,
// a bytes-like object or a byte, in str[start:end], -1 if there is none,
// or -2 with an exception set. ADJUST_INDICES is unicode_methods.go's.
func find_internal(ts *ThreadState, str []byte,
	function_name string, subobj Value,
	start int, end int,
	dir int) int {
	len := len(str)
	var byte_ byte
	var subbuf Py_buffer
	var sub []byte
	var sub_len int
	var res int

	if parse_args_finds_byte(ts, function_name, &subobj, &byte_) == 0 {
		return -2
	}

	if !subobj.IsNULL() {
		if getSimpleBuffer(ts, subobj, &subbuf) != 0 {
			return -2
		}

		sub = subbuf.Buf
		sub_len = subbuf.Len
	} else {
		sub = []byte{byte_} // &byte
		sub_len = 1
	}

	ADJUST_INDICES(&start, &end, len)
	if end-start < sub_len {
		res = -1
	} else if sub_len == 1 {
		if dir > 0 {
			res = ucslib_find_char(
				str[start:end],
				sub[0])
		} else {
			res = ucslib_rfind_char(
				str[start:end],
				sub[0])
		}
		if res >= 0 {
			res += start
		}
	} else {
		if dir > 0 {
			res = ucslib_find_slice(
				str,
				sub[:sub_len], start, end)
		} else {
			res = ucslib_rfind_slice(
				str,
				sub[:sub_len], start, end)
		}
	}

	if !subobj.IsNULL() {
		releaseSimpleBuffer(ts, &subbuf)
	}

	return res
}

// find_exact_bytes is find_internal for an exact bytes subobject, which
// needs neither the conversion checks nor an exported buffer.
func find_exact_bytes(str []byte, sub Value, start int, end int, dir int) int {
	subb := ucsSlice[uint8](PyBytes_AS_STRING(sub))
	sub_len := len(subb)
	len := len(str)
	var res int

	ADJUST_INDICES(&start, &end, len)
	if end-start < sub_len {
		res = -1
	} else if sub_len == 1 {
		if dir > 0 {
			res = ucslib_find_char(str[start:end], subb[0])
		} else {
			res = ucslib_rfind_char(str[start:end], subb[0])
		}
		if res >= 0 {
			res += start
		}
	} else {
		if dir > 0 {
			res = ucslib_find_slice(str, subb, start, end)
		} else {
			res = ucslib_rfind_slice(str, subb, start, end)
		}
	}
	return res
}

// find_small_int is find_internal for an int in range(256) that needs no
// conversion, from the left; ok is false for anything else.
func find_small_int(str []byte, sub Value, start int, end int) (res int, ok bool) {
	if !sub.isSmallInt() || uint64(sub.smallInt()) > 255 {
		return 0, false
	}
	ADJUST_INDICES(&start, &end, len(str))
	if start >= end {
		return -1, true
	}
	res = bytes.IndexByte(str[start:end], byte(sub.smallInt()))
	if res >= 0 {
		res += start
	}
	return res, true
}

// _Py_bytes_find is B.find(sub, start, end) of the bytes str.
func _Py_bytes_find(ts *ThreadState, str []byte, sub Value,
	start int, end int) Value {
	if PyBytes_CheckExact(sub) {
		return PyLong_FromSsize_t(find_exact_bytes(str, sub, start, end, +1))
	}
	if i, ok := find_small_int(str, sub, start, end); ok {
		return PyLong_FromSsize_t(i)
	}
	result := find_internal(ts, str, "find", sub, start, end, +1)
	if result == -2 {
		return NULL
	}
	return PyLong_FromSsize_t(result)
}

// _Py_bytes_index is B.index(sub, start, end) of the bytes str.
func _Py_bytes_index(ts *ThreadState, str []byte, sub Value,
	start int, end int) Value {
	if PyBytes_CheckExact(sub) {
		result := find_exact_bytes(str, sub, start, end, +1)
		if result == -1 {
			PyErr_SetString(ts, PyExc_ValueError,
				"subsection not found")
			return NULL
		}
		return PyLong_FromSsize_t(result)
	}
	result := find_internal(ts, str, "index", sub, start, end, +1)
	if result == -2 {
		return NULL
	}
	if result == -1 {
		PyErr_SetString(ts, PyExc_ValueError,
			"subsection not found")
		return NULL
	}
	return PyLong_FromSsize_t(result)
}

// _Py_bytes_rfind is B.rfind(sub, start, end) of the bytes str.
func _Py_bytes_rfind(ts *ThreadState, str []byte, sub Value,
	start int, end int) Value {
	if PyBytes_CheckExact(sub) {
		return PyLong_FromSsize_t(find_exact_bytes(str, sub, start, end, -1))
	}
	result := find_internal(ts, str, "rfind", sub, start, end, -1)
	if result == -2 {
		return NULL
	}
	return PyLong_FromSsize_t(result)
}

// _Py_bytes_rindex is B.rindex(sub, start, end) of the bytes str.
func _Py_bytes_rindex(ts *ThreadState, str []byte, sub Value,
	start int, end int) Value {
	if PyBytes_CheckExact(sub) {
		result := find_exact_bytes(str, sub, start, end, -1)
		if result == -1 {
			PyErr_SetString(ts, PyExc_ValueError,
				"subsection not found")
			return NULL
		}
		return PyLong_FromSsize_t(result)
	}
	result := find_internal(ts, str, "rindex", sub, start, end, -1)
	if result == -2 {
		return NULL
	}
	if result == -1 {
		PyErr_SetString(ts, PyExc_ValueError,
			"subsection not found")
		return NULL
	}
	return PyLong_FromSsize_t(result)
}

// _Py_bytes_count is B.count(sub, start, end) of the bytes str.
func _Py_bytes_count(ts *ThreadState, str []byte, sub_obj Value,
	start int, end int) Value {
	len := len(str)
	var sub []byte
	var sub_len int
	var byte_ byte

	var vsub Py_buffer
	var count_obj Value

	if PyBytes_CheckExact(sub_obj) {
		ADJUST_INDICES(&start, &end, len)
		count := 0
		if end-start >= 0 {
			count = ucslib_count(str[start:end], ucsSlice[uint8](PyBytes_AS_STRING(sub_obj)), maxSsize)
		}
		return PyLong_FromSsize_t(count)
	}
	if sub_obj.isSmallInt() && uint64(sub_obj.smallInt()) <= 255 {
		ADJUST_INDICES(&start, &end, len)
		count := 0
		if end > start {
			count = bytes.Count(str[start:end], []byte{byte(sub_obj.smallInt())})
		}
		return PyLong_FromSsize_t(count)
	}
	if parse_args_finds_byte(ts, "count", &sub_obj, &byte_) == 0 {
		return NULL
	}

	if !sub_obj.IsNULL() {
		if getSimpleBuffer(ts, sub_obj, &vsub) != 0 {
			return NULL
		}

		sub = vsub.Buf
		sub_len = vsub.Len
	} else {
		sub = []byte{byte_} // &byte
		sub_len = 1
	}

	ADJUST_INDICES(&start, &end, len)

	// orochi: C passes end - start as the length of str + start, and
	// stringlib_count returns 0 for a negative one (start > len(str));
	// a Go slice cannot have a negative length, so the test is here.
	var count int
	if end-start < 0 {
		count = 0
	} else {
		count = ucslib_count(str[start:end], sub[:sub_len], maxSsize)
	}
	count_obj = PyLong_FromSsize_t(
		count,
	)

	if !sub_obj.IsNULL() {
		releaseSimpleBuffer(ts, &vsub)
	}

	return count_obj
}

// _Py_bytes_contains is arg in B for the bytes str: 1, 0, or -1 with an
// exception set.
func _Py_bytes_contains(ts *ThreadState, str []byte, arg Value) int {
	if PyBytes_CheckExact(arg) { // orochi: no index, and no buffer to export
		return b2i(ucslib_find(str, ucsSlice[uint8](PyBytes_AS_STRING(arg)), 0) >= 0)
	}
	if arg.isSmallInt() && uint64(arg.smallInt()) <= 255 {
		return b2i(bytes.IndexByte(str, byte(arg.smallInt())) >= 0)
	}
	ival := PyNumber_AsSsize_t(ts, arg, nil)
	if ival == -1 && PyErr_Occurred(ts) != nil {
		var varg Py_buffer
		var pos int
		PyErr_Clear(ts)
		if getSimpleBuffer(ts, arg, &varg) != 0 {
			return -1
		}
		pos = ucslib_find(str,
			varg.Buf[:varg.Len], 0)
		releaseSimpleBuffer(ts, &varg)
		return b2i(pos >= 0)
	}
	if ival < 0 || ival >= 256 {
		PyErr_SetString(ts, PyExc_ValueError, "byte must be in range(0, 256)")
		return -1
	}

	return b2i(bytes.IndexByte(str, byte(ival)) >= 0) // memchr(str, (int) ival, len) != NULL
}

/* Matches the end (direction >= 0) or start (direction < 0) of the buffer
 * against substr, using the start and end arguments. Returns
 * -1 on error, 0 if not found and 1 if found.
 */

// bytes_tailmatch is C's static tailmatch (orochi: renamed, as str has
// its own in unicode_methods.go).
func bytes_tailmatch(ts *ThreadState, str []byte, substr Value,
	start int, end int, direction int) int {
	if PyBytes_Check(substr) {
		return tailmatch_data(str, bytesData(substr)[:PyBytes_GET_SIZE(substr)], start, end, direction)
	}
	return bytes_tailmatch_slow(ts, str, substr, start, end, direction)
}

// bytes_tailmatch_slow is bytes_tailmatch for a non-bytes subobject,
// whose buffer the comparison exports and releases.
func bytes_tailmatch_slow(ts *ThreadState, str []byte, substr Value,
	start int, end int, direction int) int {
	var sub_view Py_buffer // {NULL, NULL}
	if getSimpleBuffer(ts, substr, &sub_view) != 0 {
		return -1
	}
	res := tailmatch_data(str, sub_view.Buf[:sub_view.Len], start, end, direction)
	releaseSimpleBuffer(ts, &sub_view)
	return res
}

// tailmatch_data is the comparison of bytes_tailmatch with the needle's
// bytes at hand.
func tailmatch_data(str []byte, sub []byte, start int, end int, direction int) int {
	length := len(str)
	slen := len(sub)

	ADJUST_INDICES(&start, &end, length)

	if direction < 0 {
		/* startswith */
		if start > length-slen {
			return 0
		}
	} else {
		/* endswith */
		if end-start < slen || start > length {
			return 0
		}

		if end-slen > start {
			start = end - slen
		}
	}
	if end-start < slen {
		return 0
	}
	if !bytes.Equal(str[start:start+slen], sub[:slen]) { // memcmp(str + start, sub, slen) != 0
		return 0
	}
	return 1
}

// _Py_bytes_tailmatch is startswith (direction < 0) and endswith of the
// bytes str for subobj, a bytes-like object or a tuple of them.
func _Py_bytes_tailmatch(ts *ThreadState, str []byte,
	function_name string, subobj Value,
	start int, end int,
	direction int) Value {
	if PyTuple_Check(subobj) {
		var i int
		for i = 0; i < PyTuple_GET_SIZE(asTuple(subobj)); i++ {
			item := PyTuple_GET_ITEM(asTuple(subobj), i)
			result := bytes_tailmatch(ts, str, item, start, end, direction)
			if result < 0 {
				return NULL
			} else if result != 0 {
				return Py_True
			}
		}
		return Py_False
	}
	result := bytes_tailmatch(ts, str, subobj, start, end, direction)
	if result == -1 {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_Format(ts, PyExc_TypeError,
				"%s first arg must be bytes or a tuple of bytes, "+
					"not %s",
				function_name, Py_TYPE(subobj).TpName)
		}
		return NULL
	}
	return PyBool_FromLong(result != 0)
}

// _Py_bytes_startswith is B.startswith(subobj, start, end) of the bytes
// str.
func _Py_bytes_startswith(ts *ThreadState, str []byte, subobj Value,
	start int, end int) Value {
	return _Py_bytes_tailmatch(ts, str, "startswith", subobj, start, end, -1)
}

// _Py_bytes_endswith is B.endswith(subobj, start, end) of the bytes str.
func _Py_bytes_endswith(ts *ThreadState, str []byte, subobj Value,
	start int, end int) Value {
	return _Py_bytes_tailmatch(ts, str, "endswith", subobj, start, end, +1)
}

const _Py_isascii__doc__ = "B.isascii() -> bool\n" +
	"\n" +
	"Return True if B is empty or all characters in B are ASCII,\n" +
	"False otherwise."

// _Py_bytes_isascii is B.isascii() of the bytes cptr.
func _Py_bytes_isascii(cptr []byte) Value {
	max_char := ucs1lib_find_max_char(cptr) // stringlib_find_max_char(cptr, end)
	if max_char > 127 {
		return Py_False
	}
	return Py_True
}

// --- The stringlib templates ----------------------------------------------

// stringlibBytes holds the STRINGLIB_* macros of a byte string type
// (Objects/stringlib/stringdefs.h for bytes, the defines before the
// stringlib includes of Objects/bytearrayobject.c for bytearray).
// STRINGLIB_CHAR is byte, STRINGLIB_ISSPACE is Py_ISSPACE and
// STRINGLIB_ISLINEBREAK is a test for '\n' and '\r' for both.
type stringlibBytes interface {
	// STR returns the bytes of op (STRINGLIB_STR). Only the code that has
	// just made op with NEW_NULL writes to them.
	STR(op Value) []byte
	// LEN returns the length of op (STRINGLIB_LEN).
	LEN(op Value) int
	// NEW returns a new object holding a copy of s (STRINGLIB_NEW(s, n)).
	NEW(ts *ThreadState, s []byte) Value
	// NEW_NULL returns a new object of n bytes for the caller to fill in
	// (STRINGLIB_NEW(NULL, n)).
	NEW_NULL(ts *ThreadState, n int) Value
	// CHECK_EXACT reports whether op is exactly of the type
	// (STRINGLIB_CHECK_EXACT).
	CHECK_EXACT(op Value) bool
	// MUTABLE reports whether the type is mutable (STRINGLIB_MUTABLE).
	MUTABLE() bool
	// GET_EMPTY returns the empty singleton of the type
	// (STRINGLIB_GET_EMPTY), or NULL for a type that has none (where C
	// leaves STRINGLIB_GET_EMPTY undefined).
	GET_EMPTY() Value
}

// bytesStringlib is the stringlib instance of bytes (Objects/bytesobject.c
// with Objects/stringlib/stringdefs.h).
type bytesStringlib struct{}

func (bytesStringlib) STR(op Value) []byte { return bytesData(op) }
func (bytesStringlib) LEN(op Value) int    { return PyBytes_GET_SIZE(op) }
func (bytesStringlib) NEW(ts *ThreadState, s []byte) Value {
	return bytesCopy(s)
}
func (bytesStringlib) NEW_NULL(ts *ThreadState, n int) Value {
	return PyBytes_FromStringAndSizeNULL(ts, n)
}
func (bytesStringlib) CHECK_EXACT(op Value) bool { return PyBytes_CheckExact(op) }
func (bytesStringlib) MUTABLE() bool             { return false }
func (bytesStringlib) GET_EMPTY() Value          { return bytes_get_empty() }

/* stringlib: bytes joining implementation */

const (
	NB_STATIC_BUFFERS = 10
	GIL_THRESHOLD     = 1048576
)

// stringlib_bytes_join returns the items of iterable, bytes-like objects,
// joined by sep (STRINGLIB(bytes_join) of Objects/stringlib/join.h).
func stringlib_bytes_join[L stringlibBytes](ts *ThreadState, sep, iterable Value) Value {
	var lib L
	sepstr := lib.STR(sep)
	seplen := lib.LEN(sep)
	var res Value
	var p int
	seqlen := 0
	sz := 0
	var i int
	var seq, item Value

	seq = PySequence_Fast(ts, iterable, "can only join an iterable")
	if seq.IsNULL() {
		return NULL
	}

	seqlen = len(PySequence_Fast_ITEMS(seq))
	if seqlen == 0 {
		return lib.NEW_NULL(ts, 0)
	}
	if !lib.MUTABLE() {
		if seqlen == 1 {
			item = PySequence_Fast_ITEMS(seq)[0]
			if lib.CHECK_EXACT(item) {
				return item
			}
		}
	}
	// When every item is exact bytes, their memory needs no exported
	// buffer: the join can skip the buffers array that the general case
	// allocates, and no Python code runs between the scan and the copy,
	// so the sequence cannot change in between either. A result of
	// GIL_THRESHOLD bytes or more takes the general case, which copies
	// with the GIL released: there the buffers array holds the items, as
	// another thread may change the sequence meanwhile.
	exact := true
	sz = 0
	for i = 0; i < seqlen; i++ {
		item = PySequence_Fast_ITEMS(seq)[i]
		if !PyBytes_CheckExact(item) {
			exact = false
			break
		}
		itemlen := PyBytes_GET_SIZE(item)
		if itemlen > maxSsize-sz {
			PyErr_SetString(ts, PyExc_OverflowError,
				"join() result is too long")
			return NULL
		}
		sz += itemlen
		if i != 0 {
			if seplen > maxSsize-sz {
				PyErr_SetString(ts, PyExc_OverflowError,
					"join() result is too long")
				return NULL
			}
			sz += seplen
		}
	}
	if exact && sz < GIL_THRESHOLD {
		res = lib.NEW_NULL(ts, sz)
		if res.IsNULL() {
			return NULL
		}
		dst := lib.STR(res)
		p = 0
		for i = 0; i < seqlen; i++ {
			if i != 0 {
				copy(dst[p:p+seplen], sepstr[:seplen])
				p += seplen
			}
			item = PySequence_Fast_ITEMS(seq)[i]
			n := PyBytes_GET_SIZE(item)
			copy(dst[p:p+n], bytesData(item)[:n])
			p += n
		}
		return res
	}
	return bytes_join_buffers[L](ts, sep, seq, seqlen)
}

// bytes_join_buffers is the general case of stringlib_bytes_join: the items
// need not be bytes objects.
//
// orochi: a function of its own, because the ten buffers of static_buffers cost
// more than the join of a few short bytes objects, which does not use them.
func bytes_join_buffers[L stringlibBytes](ts *ThreadState, sep, seq Value, seqlen int) Value {
	var lib L
	sepstr := lib.STR(sep)
	seplen := lib.LEN(sep)
	var res Value
	var p int
	sz := 0
	var i, nbufs int
	var item Value
	var buffers []Py_buffer
	var static_buffers [NB_STATIC_BUFFERS]Py_buffer
	drop_gil := 1
	var save *ThreadState

	if seqlen > NB_STATIC_BUFFERS {
		if largeRefused(ts, seqlen*int(unsafe.Sizeof(Py_buffer{}))) {
			return NULL
		}
		buffers = make([]Py_buffer, seqlen)
	} else {
		buffers = static_buffers[:]
	}

	/* Here is the general case.  Do a pre-pass to figure out the total
	 * amount of space we'll need (sz), and see whether all arguments are
	 * bytes-like.
	 */
	for i, nbufs = 0, 0; i < seqlen; i++ {
		var itemlen int
		item = PySequence_Fast_ITEMS(seq)[i]
		if PyBytes_CheckExact(item) {
			/* Fast path. */
			buffers[i].Obj = item
			buffers[i].Buf = bytesData(item)
			buffers[i].Len = PyBytes_GET_SIZE(item)
		} else {
			if PyObject_GetBuffer(ts, item, &buffers[i], PyBUF_SIMPLE) != 0 {
				PyErr_Format(ts, PyExc_TypeError,
					"sequence item %zd: expected a bytes-like object, "+
						"%.80s found",
					i, Py_TYPE(item).TpName)
				goto error
			}
			/* If the backing objects are mutable, then dropping the GIL
			 * opens up race conditions where another thread tries to modify
			 * the object which we hold a buffer on it. Such code has data
			 * races anyway, but this is a conservative approach that avoids
			 * changing the behaviour of that data race.
			 */
			drop_gil = 0
		}
		nbufs = i + 1 /* for error cleanup */
		itemlen = buffers[i].Len
		if itemlen > maxSsize-sz {
			PyErr_SetString(ts, PyExc_OverflowError,
				"join() result is too long")
			goto error
		}
		sz += itemlen
		if i != 0 {
			if seplen > maxSsize-sz {
				PyErr_SetString(ts, PyExc_OverflowError,
					"join() result is too long")
				goto error
			}
			sz += seplen
		}
		if seqlen != len(PySequence_Fast_ITEMS(seq)) {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"sequence changed size during iteration")
			goto error
		}
	}

	/* Allocate result space. */
	res = lib.NEW_NULL(ts, sz)
	if res.IsNULL() {
		goto error
	}

	/* Catenate everything. */
	p = 0
	if sz < GIL_THRESHOLD {
		drop_gil = 0 /* Benefits are likely outweighed by the overheads */
	}
	if drop_gil != 0 {
		save = PyEval_SaveThread(ts)
	}
	{
		dst := lib.STR(res)
		if seplen == 0 {
			/* fast path */
			for i = 0; i < nbufs; i++ {
				n := buffers[i].Len
				q := buffers[i].Buf
				copy(dst[p:p+n], q[:n])
				p += n
			}
		} else {
			for i = 0; i < nbufs; i++ {
				var n int
				var q []byte
				if i != 0 {
					copy(dst[p:p+seplen], sepstr[:seplen])
					p += seplen
				}
				n = buffers[i].Len
				q = buffers[i].Buf
				copy(dst[p:p+n], q[:n])
				p += n
			}
		}
	}
	if drop_gil != 0 {
		PyEval_RestoreThread(save)
	}
	goto done

error:
	res = NULL
done:
	for i = 0; i < nbufs; i++ {
		PyBuffer_Release(ts, &buffers[i])
	}
	return res
}

/* stringlib: partition implementation */

// stringlib_partition is str_obj.partition(sep_obj) of the bytes str of
// str_obj and sep of sep_obj.
func stringlib_partition[L stringlibBytes](ts *ThreadState, str_obj Value,
	str []byte,
	sep_obj Value,
	sep []byte) Value {
	var lib L
	var out *TupleObject
	var pos int
	str_len, sep_len := len(str), len(sep)

	if sep_len == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "empty separator")
		return NULL
	}

	out = PyTuple_New(3)

	pos = ucslib_fastsearch(str, sep, -1, FAST_SEARCH)

	if pos < 0 {
		if lib.MUTABLE() {
			out.ObItem[0] = lib.NEW(ts, str[:str_len])
			out.ObItem[1] = lib.NEW_NULL(ts, 0)
			out.ObItem[2] = lib.NEW_NULL(ts, 0)

			if PyErr_Occurred(ts) != nil {
				return NULL
			}
		} else {
			out.ObItem[0] = str_obj
			empty := lib.GET_EMPTY()
			out.ObItem[1] = empty
			out.ObItem[2] = empty
		}
		return valueOf(out)
	}

	out.ObItem[0] = lib.NEW(ts, str[:pos])
	out.ObItem[1] = sep_obj
	pos += sep_len
	out.ObItem[2] = lib.NEW(ts, str[pos:str_len])

	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	return valueOf(out)
}

// stringlib_rpartition is str_obj.rpartition(sep_obj) of the bytes str of
// str_obj and sep of sep_obj.
func stringlib_rpartition[L stringlibBytes](ts *ThreadState, str_obj Value,
	str []byte,
	sep_obj Value,
	sep []byte) Value {
	var lib L
	var out *TupleObject
	var pos int
	str_len, sep_len := len(str), len(sep)

	if sep_len == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "empty separator")
		return NULL
	}

	out = PyTuple_New(3)

	pos = ucslib_fastsearch(str, sep, -1, FAST_RSEARCH)

	if pos < 0 {
		if lib.MUTABLE() {
			out.ObItem[0] = lib.NEW_NULL(ts, 0)
			out.ObItem[1] = lib.NEW_NULL(ts, 0)
			out.ObItem[2] = lib.NEW(ts, str[:str_len])

			if PyErr_Occurred(ts) != nil {
				return NULL
			}
		} else {
			empty := lib.GET_EMPTY()
			out.ObItem[0] = empty
			out.ObItem[1] = empty
			out.ObItem[2] = str_obj
		}
		return valueOf(out)
	}

	out.ObItem[0] = lib.NEW(ts, str[:pos])
	out.ObItem[1] = sep_obj
	pos += sep_len
	out.ObItem[2] = lib.NEW(ts, str[pos:str_len])

	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	return valueOf(out)
}

/* stringlib: split implementation */

// MAX_PREALLOC, PREALLOC_SIZE and FIX_PREALLOC_SIZE are stringlib.go's.

// stringlib_SPLIT_APPEND appends the object of data[left:right] to list
// (C's SPLIT_APPEND; orochi: stringlib.go's SPLIT_APPEND makes a str). It
// returns -1 with an exception set on error.
func stringlib_SPLIT_APPEND[L stringlibBytes](ts *ThreadState, list *ListObject, data []byte, left, right int) int {
	var lib L
	sub := lib.NEW(ts, data[left:right])
	if sub.IsNULL() {
		return -1
	}
	if PyList_Append(ts, list.value(), sub) != 0 {
		return -1
	}
	return 0
}

// stringlib_SPLIT_ADD stores the object of data[left:right] as item
// *count of list, whose first PREALLOC_SIZE items were allocated as NULL,
// appending it once they are used up, and counts it (C's SPLIT_ADD;
// orochi: stringlib.go's SPLIT_ADD makes a str). It returns -1 with an
// exception set on error.
func stringlib_SPLIT_ADD[L stringlibBytes](ts *ThreadState, list *ListObject, data []byte, left, right int, count *int) int {
	var lib L
	sub := lib.NEW(ts, data[left:right])
	if sub.IsNULL() {
		return -1
	}
	if *count < MAX_PREALLOC {
		PyList_SET_ITEM(list, *count, sub)
	} else {
		if PyList_Append(ts, list.value(), sub) != 0 {
			return -1
		}
	}
	*count++
	return 0
}

// stringlib_ISLINEBREAK is STRINGLIB_ISLINEBREAK of the byte string types.
func stringlib_ISLINEBREAK(x byte) bool { return (x == '\n') || (x == '\r') }

// stringlib_split_whitespace is str_obj.split(None, maxcount) of the bytes
// str of str_obj.
func stringlib_split_whitespace[L stringlibBytes](ts *ThreadState, str_obj Value,
	str []byte,
	maxcount int) Value {
	var lib L
	str_len := len(str)
	var i, j int
	count := 0
	list := PyList_New(PREALLOC_SIZE(maxcount))

	i, j = 0, 0
	for ; maxcount > 0; maxcount-- {
		for i < str_len && Py_ISSPACE(str[i]) {
			i++
		}
		if i == str_len {
			break
		}
		j = i
		i++
		for i < str_len && !Py_ISSPACE(str[i]) {
			i++
		}
		if !lib.MUTABLE() {
			if j == 0 && i == str_len && lib.CHECK_EXACT(str_obj) {
				/* No whitespace in str_obj, so just use it as list[0] */
				PyList_SET_ITEM(list, 0, str_obj)
				count++
				break
			}
		}
		if stringlib_SPLIT_ADD[L](ts, list, str, j, i, &count) < 0 {
			return NULL
		}
	}

	if i < str_len {
		/* Only occurs when maxcount was reached */
		/* Skip any remaining whitespace and copy to end of string */
		for i < str_len && Py_ISSPACE(str[i]) {
			i++
		}
		if i != str_len {
			if stringlib_SPLIT_ADD[L](ts, list, str, i, str_len, &count) < 0 {
				return NULL
			}
		}
	}
	FIX_PREALLOC_SIZE(list, count)
	return list.value()
}

// stringlib_split_char is str_obj.split(ch, maxcount) of the bytes str of
// str_obj.
func stringlib_split_char[L stringlibBytes](ts *ThreadState, str_obj Value,
	str []byte,
	ch byte,
	maxcount int) Value {
	var lib L
	str_len := len(str)
	var i, j int
	count := 0
	list := PyList_New(PREALLOC_SIZE(maxcount))

	i, j = 0, 0
	for j < str_len && maxcount > 0 {
		maxcount--
		for ; j < str_len; j++ {
			/* I found that using memchr makes no difference */
			if str[j] == ch {
				if stringlib_SPLIT_ADD[L](ts, list, str, i, j, &count) < 0 {
					return NULL
				}
				j = j + 1
				i = j
				break
			}
		}
	}
	if !lib.MUTABLE() && count == 0 && lib.CHECK_EXACT(str_obj) {
		/* ch not in str_obj, so just use str_obj as list[0] */
		PyList_SET_ITEM(list, 0, str_obj)
		count++
	} else if i <= str_len {
		if stringlib_SPLIT_ADD[L](ts, list, str, i, str_len, &count) < 0 {
			return NULL
		}
	}
	FIX_PREALLOC_SIZE(list, count)
	return list.value()
}

// stringlib_split is str_obj.split(sep, maxcount) of the bytes str of
// str_obj and sep, or NULL with ValueError for an empty sep.
func stringlib_split[L stringlibBytes](ts *ThreadState, str_obj Value,
	str []byte,
	sep []byte,
	maxcount int) Value {
	var lib L
	str_len, sep_len := len(str), len(sep)
	var i, j, pos int
	count := 0
	var list *ListObject

	if sep_len == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "empty separator")
		return NULL
	} else if sep_len == 1 {
		return stringlib_split_char[L](ts, str_obj, str, sep[0], maxcount)
	}

	list = PyList_New(PREALLOC_SIZE(maxcount))

	i, j = 0, 0
	for ; maxcount > 0; maxcount-- {
		pos = ucslib_fastsearch(str[i:str_len], sep, -1, FAST_SEARCH)
		if pos < 0 {
			break
		}
		j = i + pos
		if stringlib_SPLIT_ADD[L](ts, list, str, i, j, &count) < 0 {
			return NULL
		}
		i = j + sep_len
	}
	if !lib.MUTABLE() && count == 0 && lib.CHECK_EXACT(str_obj) {
		/* No match in str_obj, so just use it as list[0] */
		PyList_SET_ITEM(list, 0, str_obj)
		count++
	} else {
		if stringlib_SPLIT_ADD[L](ts, list, str, i, str_len, &count) < 0 {
			return NULL
		}
	}
	FIX_PREALLOC_SIZE(list, count)
	return list.value()
}

// stringlib_rsplit_whitespace is str_obj.rsplit(None, maxcount) of the
// bytes str of str_obj.
func stringlib_rsplit_whitespace[L stringlibBytes](ts *ThreadState, str_obj Value,
	str []byte,
	maxcount int) Value {
	var lib L
	str_len := len(str)
	var i, j int
	count := 0
	list := PyList_New(PREALLOC_SIZE(maxcount))

	i = str_len - 1
	j = i
	for ; maxcount > 0; maxcount-- {
		for i >= 0 && Py_ISSPACE(str[i]) {
			i--
		}
		if i < 0 {
			break
		}
		j = i
		i--
		for i >= 0 && !Py_ISSPACE(str[i]) {
			i--
		}
		if !lib.MUTABLE() {
			if j == str_len-1 && i < 0 && lib.CHECK_EXACT(str_obj) {
				/* No whitespace in str_obj, so just use it as list[0] */
				PyList_SET_ITEM(list, 0, str_obj)
				count++
				break
			}
		}
		if stringlib_SPLIT_ADD[L](ts, list, str, i+1, j+1, &count) < 0 {
			return NULL
		}
	}

	if i >= 0 {
		/* Only occurs when maxcount was reached */
		/* Skip any remaining whitespace and copy to beginning of string */
		for i >= 0 && Py_ISSPACE(str[i]) {
			i--
		}
		if i >= 0 {
			if stringlib_SPLIT_ADD[L](ts, list, str, 0, i+1, &count) < 0 {
				return NULL
			}
		}
	}
	FIX_PREALLOC_SIZE(list, count)
	if PyList_Reverse(ts, list.value()) < 0 {
		return NULL
	}
	return list.value()
}

// stringlib_rsplit_char is str_obj.rsplit(ch, maxcount) of the bytes str
// of str_obj.
func stringlib_rsplit_char[L stringlibBytes](ts *ThreadState, str_obj Value,
	str []byte,
	ch byte,
	maxcount int) Value {
	var lib L
	str_len := len(str)
	var i, j int
	count := 0
	list := PyList_New(PREALLOC_SIZE(maxcount))

	i = str_len - 1
	j = i
	for i >= 0 && maxcount > 0 {
		maxcount--
		for ; i >= 0; i-- {
			if str[i] == ch {
				if stringlib_SPLIT_ADD[L](ts, list, str, i+1, j+1, &count) < 0 {
					return NULL
				}
				i = i - 1
				j = i
				break
			}
		}
	}
	if !lib.MUTABLE() && count == 0 && lib.CHECK_EXACT(str_obj) {
		/* ch not in str_obj, so just use str_obj as list[0] */
		PyList_SET_ITEM(list, 0, str_obj)
		count++
	} else if j >= -1 {
		if stringlib_SPLIT_ADD[L](ts, list, str, 0, j+1, &count) < 0 {
			return NULL
		}
	}
	FIX_PREALLOC_SIZE(list, count)
	if PyList_Reverse(ts, list.value()) < 0 {
		return NULL
	}
	return list.value()
}

// stringlib_rsplit is str_obj.rsplit(sep, maxcount) of the bytes str of
// str_obj and sep, or NULL with ValueError for an empty sep.
func stringlib_rsplit[L stringlibBytes](ts *ThreadState, str_obj Value,
	str []byte,
	sep []byte,
	maxcount int) Value {
	var lib L
	str_len, sep_len := len(str), len(sep)
	var j, pos int
	count := 0
	var list *ListObject

	if sep_len == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "empty separator")
		return NULL
	} else if sep_len == 1 {
		return stringlib_rsplit_char[L](ts, str_obj, str, sep[0], maxcount)
	}

	list = PyList_New(PREALLOC_SIZE(maxcount))

	j = str_len
	for ; maxcount > 0; maxcount-- {
		pos = ucslib_fastsearch(str[:j], sep, -1, FAST_RSEARCH)
		if pos < 0 {
			break
		}
		if stringlib_SPLIT_ADD[L](ts, list, str, pos+sep_len, j, &count) < 0 {
			return NULL
		}
		j = pos
	}
	if !lib.MUTABLE() && count == 0 && lib.CHECK_EXACT(str_obj) {
		/* No match in str_obj, so just use it as list[0] */
		PyList_SET_ITEM(list, 0, str_obj)
		count++
	} else {
		if stringlib_SPLIT_ADD[L](ts, list, str, 0, j, &count) < 0 {
			return NULL
		}
	}
	FIX_PREALLOC_SIZE(list, count)
	if PyList_Reverse(ts, list.value()) < 0 {
		return NULL
	}
	return list.value()
}

// stringlib_splitlines is str_obj.splitlines(keepends) of the bytes str
// of str_obj.
func stringlib_splitlines[L stringlibBytes](ts *ThreadState, str_obj Value,
	str []byte,
	keepends int) Value {
	/* This does not use the preallocated list because splitlines is
	   usually run with hundreds of newlines.  The overhead of
	   switching between PyList_SET_ITEM and append causes about a
	   2-3% slowdown for that common case.  A smarter implementation
	   could move the if check out, so the SET_ITEMs are done first
	   and the appends only done when the prealloc buffer is full.
	   That's too much work for little gain.*/

	var lib L
	str_len := len(str)
	var i int
	var j int
	list := PyList_New(0)

	for i, j = 0, 0; i < str_len; {
		var eol int

		/* Find a line and append it */
		for i < str_len && !stringlib_ISLINEBREAK(str[i]) {
			i++
		}

		/* Skip the line break reading CRLF as one line break */
		eol = i
		if i < str_len {
			if str[i] == '\r' && i+1 < str_len && str[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
			if keepends != 0 {
				eol = i
			}
		}
		if !lib.MUTABLE() {
			if j == 0 && eol == str_len && lib.CHECK_EXACT(str_obj) {
				/* No linebreak in str_obj, so just use it as list[0] */
				if PyList_Append(ts, list.value(), str_obj) != 0 {
					return NULL
				}
				break
			}
		}
		if stringlib_SPLIT_APPEND[L](ts, list, str, j, eol) < 0 {
			return NULL
		}
		j = i
	}
	return list.value()
}

/* stringlib: ctype.h, the methods that bytes_methods.c computes */

func stringlib_isspace[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	return _Py_bytes_isspace(lib.STR(self))
}

func stringlib_isalpha[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	return _Py_bytes_isalpha(lib.STR(self))
}

func stringlib_isalnum[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	return _Py_bytes_isalnum(lib.STR(self))
}

func stringlib_isascii[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	return _Py_bytes_isascii(lib.STR(self))
}

func stringlib_isdigit[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	return _Py_bytes_isdigit(lib.STR(self))
}

func stringlib_islower[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	return _Py_bytes_islower(lib.STR(self))
}

func stringlib_isupper[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	return _Py_bytes_isupper(lib.STR(self))
}

func stringlib_istitle[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	return _Py_bytes_istitle(lib.STR(self))
}

/* functions that return a new object partially translated by ctype funcs: */

func stringlib_lower[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	var newobj Value
	newobj = lib.NEW_NULL(ts, lib.LEN(self))
	if newobj.IsNULL() {
		return NULL
	}
	_Py_bytes_lower(lib.STR(newobj), lib.STR(self))
	return newobj
}

func stringlib_upper[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	var newobj Value
	newobj = lib.NEW_NULL(ts, lib.LEN(self))
	if newobj.IsNULL() {
		return NULL
	}
	_Py_bytes_upper(lib.STR(newobj), lib.STR(self))
	return newobj
}

func stringlib_title[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	var newobj Value
	newobj = lib.NEW_NULL(ts, lib.LEN(self))
	if newobj.IsNULL() {
		return NULL
	}
	_Py_bytes_title(lib.STR(newobj), lib.STR(self))
	return newobj
}

func stringlib_capitalize[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	var newobj Value
	newobj = lib.NEW_NULL(ts, lib.LEN(self))
	if newobj.IsNULL() {
		return NULL
	}
	_Py_bytes_capitalize(lib.STR(newobj), lib.STR(self))
	return newobj
}

func stringlib_swapcase[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	var newobj Value
	newobj = lib.NEW_NULL(ts, lib.LEN(self))
	if newobj.IsNULL() {
		return NULL
	}
	_Py_bytes_swapcase(lib.STR(newobj), lib.STR(self))
	return newobj
}

/* transmogrify.h: the more complicated methods.  parts of these should be
   pulled out into the shared code in bytes_methods.c to cut down on
   duplicate code bloat.  */

// return_self returns self for an immutable object of the exact type, else
// a copy of it.
func return_self[L stringlibBytes](ts *ThreadState, self Value) Value {
	var lib L
	if !lib.MUTABLE() {
		if lib.CHECK_EXACT(self) {
			return self
		}
	}
	return lib.NEW(ts, lib.STR(self))
}

const stringlib_expandtabs__doc__ = "expandtabs($self, /, tabsize=8)\n" +
	"--\n" +
	"\n" +
	"Return a copy where all tab characters are expanded using spaces.\n" +
	"\n" +
	"If tabsize is not given, a tab size of 8 characters is assumed."

var stringlib_expandtabs_parser = _PyArg_Parser{keywords: []string{"tabsize"}, fname: "expandtabs"}

func stringlib_expandtabs[L stringlibBytes](ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	var argsbuf [1]Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 0
	tabsize := 8

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &stringlib_expandtabs_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	tabsize = PyLong_AsInt(ts, args[0])
	if tabsize == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_pos:
	return_value = stringlib_expandtabs_impl[L](ts, self, tabsize)

exit:
	return return_value
}

func stringlib_expandtabs_impl[L stringlibBytes](ts *ThreadState, self Value, tabsize int) Value {
	var lib L
	var e, p, q int
	var i, j int
	var u Value
	var src, dst []byte

	/* First pass: determine size of output string */
	i, j = 0, 0
	src = lib.STR(self)
	e = lib.LEN(self)
	for p = 0; p < e; p++ {
		if src[p] == '\t' {
			if tabsize > 0 {
				incr := tabsize - (j % tabsize)
				if j > maxSsize-incr {
					goto overflow
				}
				j += incr
			}
		} else {
			if j > maxSsize-1 {
				goto overflow
			}
			j++
			if src[p] == '\n' || src[p] == '\r' {
				if i > maxSsize-j {
					goto overflow
				}
				i += j
				j = 0
			}
		}
	}

	if i > maxSsize-j {
		goto overflow
	}

	/* Second pass: create output string and fill it */
	u = lib.NEW_NULL(ts, i+j)
	if u.IsNULL() {
		return NULL
	}

	j = 0
	q = 0
	dst = lib.STR(u)

	for p = 0; p < e; p++ {
		if src[p] == '\t' {
			if tabsize > 0 {
				i = tabsize - (j % tabsize)
				j += i
				for ; i > 0; i-- { // while (i--)
					dst[q] = ' '
					q++
				}
			}
		} else {
			j++
			dst[q] = src[p]
			q++
			if src[p] == '\n' || src[p] == '\r' {
				j = 0
			}
		}
	}

	return u
overflow:
	PyErr_SetString(ts, PyExc_OverflowError, "result too long")
	return NULL
}

// stringlib_pad is C's static pad (orochi: renamed, as str has its own in
// unicode_methods.go).
func stringlib_pad[L stringlibBytes](ts *ThreadState, self Value, left int, right int, fill byte) Value {
	var lib L
	var u Value

	if left < 0 {
		left = 0
	}
	if right < 0 {
		right = 0
	}

	if left == 0 && right == 0 {
		return return_self[L](ts, self)
	}

	u = lib.NEW_NULL(ts, left+lib.LEN(self)+right)
	if !u.IsNULL() {
		dst := lib.STR(u)
		if left != 0 {
			memset(dst[:left], fill)
		}
		copy(dst[left:left+lib.LEN(self)],
			lib.STR(self))
		if right != 0 {
			memset(dst[left+lib.LEN(self):left+lib.LEN(self)+right],
				fill)
		}
	}

	return u
}

// memset sets every byte of s to c.
func memset(s []byte, c byte) {
	for i := range s {
		s[i] = c
	}
}

// stringlib_pad_args is the Argument Clinic code of ljust, rjust and
// center (orochi: C has a generated copy for each, which differ in the
// name and the impl).
func stringlib_pad_args(ts *ThreadState, self Value, args []Value, name string,
	impl func(ts *ThreadState, self Value, width int, fillchar byte) Value) Value {
	var return_value Value
	var width int
	fillchar := byte(' ')
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, name, nargs, 1, 2) {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		width = ival
	}
	if nargs < 2 {
		goto skip_optional
	}
	if PyBytes_Check(args[1]) {
		if PyBytes_GET_SIZE(args[1]) != 1 {
			PyErr_Format(ts, PyExc_TypeError,
				"%s(): argument 2 must be a byte string of length 1, "+
					"not a bytes object of length %zd",
				name, PyBytes_GET_SIZE(args[1]))
			goto exit
		}
		fillchar = PyBytes_AS_STRING(args[1])[0]
	} else if PyByteArray_Check(args[1]) {
		if PyByteArray_GET_SIZE(args[1]) != 1 {
			PyErr_Format(ts, PyExc_TypeError,
				"%s(): argument 2 must be a byte string of length 1, "+
					"not a bytearray object of length %zd",
				name, PyByteArray_GET_SIZE(args[1]))
			goto exit
		}
		fillchar = PyByteArray_AS_STRING(args[1])[0]
	} else {
		_PyArg_BadArgument(ts, name, "argument 2", "a byte string of length 1", args[1])
		goto exit
	}
skip_optional:
	return_value = impl(ts, self, width, fillchar)

exit:
	return return_value
}

const stringlib_ljust__doc__ = "ljust($self, width, fillchar=b' ', /)\n" +
	"--\n" +
	"\n" +
	"Return a left-justified string of length width.\n" +
	"\n" +
	"Padding is done using the specified fill character."

func stringlib_ljust[L stringlibBytes](ts *ThreadState, self Value, args []Value) Value {
	return stringlib_pad_args(ts, self, args, "ljust", stringlib_ljust_impl[L])
}

func stringlib_ljust_impl[L stringlibBytes](ts *ThreadState, self Value, width int, fillchar byte) Value {
	var lib L
	if lib.LEN(self) >= width {
		return return_self[L](ts, self)
	}

	return stringlib_pad[L](ts, self, 0, width-lib.LEN(self), fillchar)
}

const stringlib_rjust__doc__ = "rjust($self, width, fillchar=b' ', /)\n" +
	"--\n" +
	"\n" +
	"Return a right-justified string of length width.\n" +
	"\n" +
	"Padding is done using the specified fill character."

func stringlib_rjust[L stringlibBytes](ts *ThreadState, self Value, args []Value) Value {
	return stringlib_pad_args(ts, self, args, "rjust", stringlib_rjust_impl[L])
}

func stringlib_rjust_impl[L stringlibBytes](ts *ThreadState, self Value, width int, fillchar byte) Value {
	var lib L
	if lib.LEN(self) >= width {
		return return_self[L](ts, self)
	}

	return stringlib_pad[L](ts, self, width-lib.LEN(self), 0, fillchar)
}

const stringlib_center__doc__ = "center($self, width, fillchar=b' ', /)\n" +
	"--\n" +
	"\n" +
	"Return a centered string of length width.\n" +
	"\n" +
	"Padding is done using the specified fill character."

func stringlib_center[L stringlibBytes](ts *ThreadState, self Value, args []Value) Value {
	return stringlib_pad_args(ts, self, args, "center", stringlib_center_impl[L])
}

func stringlib_center_impl[L stringlibBytes](ts *ThreadState, self Value, width int, fillchar byte) Value {
	var lib L
	var marg, left int

	if lib.LEN(self) >= width {
		return return_self[L](ts, self)
	}

	marg = width - lib.LEN(self)
	left = marg/2 + (marg & width & 1)

	return stringlib_pad[L](ts, self, left, marg-left, fillchar)
}

const stringlib_zfill__doc__ = "zfill($self, width, /)\n" +
	"--\n" +
	"\n" +
	"Pad a numeric string with zeros on the left, to fill a field of the given width.\n" +
	"\n" +
	"The original string is never truncated."

func stringlib_zfill[L stringlibBytes](ts *ThreadState, self Value, arg Value) Value {
	var return_value Value
	var width int

	{
		ival := -1
		iobj := _PyNumber_Index(ts, arg)
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		width = ival
	}
	return_value = stringlib_zfill_impl[L](ts, self, width)

exit:
	return return_value
}

func stringlib_zfill_impl[L stringlibBytes](ts *ThreadState, self Value, width int) Value {
	var lib L
	var fill int
	var s Value
	var p []byte

	if lib.LEN(self) >= width {
		return return_self[L](ts, self)
	}

	fill = width - lib.LEN(self)

	s = stringlib_pad[L](ts, self, fill, 0, '0')

	if s.IsNULL() {
		return NULL
	}

	p = lib.STR(s)
	// orochi: for an empty self, p[fill] is the NUL after the bytes in
	// C, which is neither sign; Go has no byte there.
	if fill < len(p) && (p[fill] == '+' || p[fill] == '-') {
		/* move sign to beginning of string */
		p[0] = p[fill]
		p[fill] = '0'
	}

	return s
}

/* find and count characters and substrings */

// stringlib_findchar is C's macro findchar for target[start:end]: the
// index of the first c there, or -1 (C's NULL). orochi: renamed, as str
// has a findchar of its own in unicodeobject.go.
func stringlib_findchar(target []byte, start, end int, c byte) int {
	i := indexChar(ucsString(target[start:end]), c) // memchr
	if i < 0 {
		return -1
	}
	return start + i
}

// countchar returns the number of c in target, up to maxcount.
func countchar(target []byte, c byte,
	maxcount int) int {
	if maxcount >= len(target) {
		return countChar(ucsString(target), c)
	}
	count := 0
	start := 0
	end := len(target)

	for {
		start = stringlib_findchar(target, start, end, c)
		if start < 0 {
			break
		}
		count++
		if count >= maxcount {
			break
		}
		start += 1
	}
	return count
}

/* Algorithms for different cases of string replacement */

/* len(self)>=1, from="", len(to)>=1, maxcount>=1 */
func stringlib_replace_interleave[L stringlibBytes](ts *ThreadState, self Value,
	to_s []byte,
	maxcount int) Value {
	var lib L
	var self_s, result_s int
	var self_len, result_len int
	var count, i int
	var result Value
	to_len := len(to_s)

	self_len = lib.LEN(self)

	/* 1 at the end plus 1 after every character;
	   count = min(maxcount, self_len + 1) */
	if maxcount <= self_len {
		count = maxcount
	} else {
		/* Can't overflow: self_len + 1 <= maxcount <= PY_SSIZE_T_MAX. */
		count = self_len + 1
	}

	/* Check for overflow */
	/*   result_len = count * to_len + self_len; */
	if to_len > (maxSsize-self_len)/count {
		PyErr_SetString(ts, PyExc_OverflowError,
			"replace bytes is too long")
		return NULL
	}
	result_len = count*to_len + self_len
	result = lib.NEW_NULL(ts, result_len)
	if result.IsNULL() {
		return NULL
	}

	src := lib.STR(self)
	dst := lib.STR(result)
	self_s = 0
	result_s = 0

	if to_len > 1 {
		/* Lay the first one down (guaranteed this will occur) */
		copy(dst[result_s:result_s+to_len], to_s)
		result_s += to_len
		count -= 1

		for i = 0; i < count; i++ {
			dst[result_s] = src[self_s]
			result_s++
			self_s++
			copy(dst[result_s:result_s+to_len], to_s)
			result_s += to_len
		}
	} else {
		dst[result_s] = to_s[0]
		result_s += to_len
		count -= 1
		for i = 0; i < count; i++ {
			dst[result_s] = src[self_s]
			result_s++
			self_s++
			dst[result_s] = to_s[0]
			result_s += to_len
		}
	}

	/* Copy the rest of the original string */
	copy(dst[result_s:result_s+self_len-i], src[self_s:self_s+self_len-i])

	return result
}

/* Special case for deleting a single character */
/* len(self)>=1, len(from)==1, to="", maxcount>=1 */
func stringlib_replace_delete_single_character[L stringlibBytes](ts *ThreadState, self Value,
	from_c byte, maxcount int) Value {
	var lib L
	var start, next, end int
	var self_s, result_s []byte
	var self_len, result_len int
	var count int
	var result Value
	var r int

	self_len = lib.LEN(self)
	self_s = lib.STR(self)

	count = countchar(self_s[:self_len], from_c, maxcount)
	if count == 0 {
		return return_self[L](ts, self)
	}

	result_len = self_len - count /* from_len == 1 */

	result = lib.NEW_NULL(ts, result_len)
	if result.IsNULL() {
		return NULL
	}
	result_s = lib.STR(result)

	start = 0
	end = self_len
	for ; count > 0; count-- {
		next = stringlib_findchar(self_s, start, end, from_c)
		if next < 0 {
			break
		}
		copy(result_s[r:r+(next-start)], self_s[start:next])
		r += (next - start)
		start = next + 1
	}
	copy(result_s[r:r+(end-start)], self_s[start:end])

	return result
}

/* len(self)>=1, len(from)>=2, to="", maxcount>=1 */

func stringlib_replace_delete_substring[L stringlibBytes](ts *ThreadState, self Value,
	from_s []byte,
	maxcount int) Value {
	var lib L
	var start, next, end int
	var self_s, result_s []byte
	var self_len, result_len int
	var count, offset int
	var result Value
	var r int
	from_len := len(from_s)

	self_len = lib.LEN(self)
	self_s = lib.STR(self)

	count = ucslib_count(self_s[:self_len],
		from_s,
		maxcount)

	if count == 0 {
		/* no matches */
		return return_self[L](ts, self)
	}

	result_len = self_len - (count * from_len)

	result = lib.NEW_NULL(ts, result_len)
	if result.IsNULL() {
		return NULL
	}
	result_s = lib.STR(result)

	start = 0
	end = self_len
	for ; count > 0; count-- {
		offset = ucslib_find(self_s[start:end],
			from_s,
			0)
		if offset == -1 {
			break
		}
		next = start + offset

		copy(result_s[r:r+(next-start)], self_s[start:next])

		r += (next - start)
		start = next + from_len
	}
	copy(result_s[r:r+(end-start)], self_s[start:end])
	return result
}

/* len(self)>=1, len(from)==len(to)==1, maxcount>=1 */
func stringlib_replace_single_character_in_place[L stringlibBytes](ts *ThreadState, self Value,
	from_c byte, to_c byte,
	maxcount int) Value {
	var lib L
	var self_s, result_s []byte
	var end, start, next int
	var self_len int
	var result Value

	/* The result string will be the same size */
	self_s = lib.STR(self)
	self_len = lib.LEN(self)

	next = stringlib_findchar(self_s, 0, self_len, from_c)

	if next < 0 {
		/* No matches; return the original bytes */
		return return_self[L](ts, self)
	}

	/* Need to make a new bytes */
	result = lib.NEW_NULL(ts, self_len)
	if result.IsNULL() {
		return NULL
	}
	result_s = lib.STR(result)
	if !lib.MUTABLE() && maxcount >= self_len {
		// orochi: a bytes object has room for a word (newBytesAlloc).
		replaceChar(unsafe.Pointer(unsafe.SliceData(result_s)), ucsString(self_s), from_c, to_c)
		return result
	}
	copy(result_s[:self_len], self_s[:self_len])

	/* change everything in-place, starting with this one */
	start = next
	result_s[start] = to_c
	start++
	end = self_len

	for {
		maxcount--
		if !(maxcount > 0) {
			break
		}
		next = stringlib_findchar(result_s, start, end, from_c)
		if next < 0 {
			break
		}
		result_s[next] = to_c
		start = next + 1
	}

	return result
}

/* len(self)>=1, len(from)==len(to)>=2, maxcount>=1 */
func stringlib_replace_substring_in_place[L stringlibBytes](ts *ThreadState, self Value,
	from_s []byte,
	to_s []byte,
	maxcount int) Value {
	var lib L
	var self_s, result_s []byte
	var end, start int
	var self_len, offset int
	var result Value
	from_len := len(from_s)

	/* The result bytes will be the same size */

	self_s = lib.STR(self)
	self_len = lib.LEN(self)

	offset = ucslib_find(self_s[:self_len],
		from_s,
		0)
	if offset == -1 {
		/* No matches; return the original bytes */
		return return_self[L](ts, self)
	}

	/* Need to make a new bytes */
	result = lib.NEW_NULL(ts, self_len)
	if result.IsNULL() {
		return NULL
	}
	result_s = lib.STR(result)
	copy(result_s[:self_len], self_s[:self_len])

	/* change everything in-place, starting with this one */
	start = offset
	copy(result_s[start:start+from_len], to_s[:from_len])
	start += from_len
	end = self_len

	for {
		maxcount--
		if !(maxcount > 0) {
			break
		}
		offset = ucslib_find(result_s[start:end],
			from_s,
			0)
		if offset == -1 {
			break
		}
		copy(result_s[start+offset:start+offset+from_len], to_s[:from_len])
		start += offset + from_len
	}

	return result
}

/* len(self)>=1, len(from)==1, len(to)>=2, maxcount>=1 */
func stringlib_replace_single_character[L stringlibBytes](ts *ThreadState, self Value,
	from_c byte,
	to_s []byte,
	maxcount int) Value {
	var lib L
	var start, next, end int
	var self_s, result_s []byte
	var self_len, result_len int
	var count int
	var result Value
	var r int
	to_len := len(to_s)

	self_s = lib.STR(self)
	self_len = lib.LEN(self)

	count = countchar(self_s[:self_len], from_c, maxcount)
	if count == 0 {
		/* no matches, return unchanged */
		return return_self[L](ts, self)
	}

	/* use the difference between current and new, hence the "-1" */
	/*   result_len = self_len + count * (to_len-1)  */
	if to_len-1 > (maxSsize-self_len)/count {
		PyErr_SetString(ts, PyExc_OverflowError, "replace bytes is too long")
		return NULL
	}
	result_len = self_len + count*(to_len-1)

	result = lib.NEW_NULL(ts, result_len)
	if result.IsNULL() {
		return NULL
	}
	result_s = lib.STR(result)

	start = 0
	end = self_len
	for ; count > 0; count-- {
		next = stringlib_findchar(self_s, start, end, from_c)
		if next < 0 {
			break
		}

		if next == start {
			/* replace with the 'to' */
			copy(result_s[r:r+to_len], to_s)
			r += to_len
			start += 1
		} else {
			/* copy the unchanged old then the 'to' */
			copy(result_s[r:r+(next-start)], self_s[start:next])
			r += (next - start)
			copy(result_s[r:r+to_len], to_s)
			r += to_len
			start = next + 1
		}
	}
	/* Copy the remainder of the remaining bytes */
	copy(result_s[r:r+(end-start)], self_s[start:end])

	return result
}

/* len(self)>=1, len(from)>=2, len(to)>=2, maxcount>=1 */
func stringlib_replace_substring[L stringlibBytes](ts *ThreadState, self Value,
	from_s []byte,
	to_s []byte,
	maxcount int) Value {
	var lib L
	var start, next, end int
	var self_s, result_s []byte
	var self_len, result_len int
	var count, offset int
	var result Value
	var r int
	from_len, to_len := len(from_s), len(to_s)

	self_s = lib.STR(self)
	self_len = lib.LEN(self)

	count = ucslib_count(self_s[:self_len],
		from_s,
		maxcount)

	if count == 0 {
		/* no matches, return unchanged */
		return return_self[L](ts, self)
	}

	/* Check for overflow */
	/*    result_len = self_len + count * (to_len-from_len) */
	if to_len-from_len > (maxSsize-self_len)/count {
		PyErr_SetString(ts, PyExc_OverflowError, "replace bytes is too long")
		return NULL
	}
	result_len = self_len + count*(to_len-from_len)

	result = lib.NEW_NULL(ts, result_len)
	if result.IsNULL() {
		return NULL
	}
	result_s = lib.STR(result)

	start = 0
	end = self_len
	for ; count > 0; count-- {
		offset = ucslib_find(self_s[start:end],
			from_s,
			0)
		if offset == -1 {
			break
		}
		next = start + offset
		if next == start {
			/* replace with the 'to' */
			copy(result_s[r:r+to_len], to_s)
			r += to_len
			start += from_len
		} else {
			/* copy the unchanged old then the 'to' */
			copy(result_s[r:r+(next-start)], self_s[start:next])
			r += (next - start)
			copy(result_s[r:r+to_len], to_s)
			r += to_len
			start = next + from_len
		}
	}
	/* Copy the remainder of the remaining bytes */
	copy(result_s[r:r+(end-start)], self_s[start:end])

	return result
}

// stringlib_replace is self.replace(from_s, to_s, maxcount) (all of them
// for a negative maxcount).
func stringlib_replace[L stringlibBytes](ts *ThreadState, self Value,
	from_s []byte,
	to_s []byte,
	maxcount int) Value {
	var lib L
	from_len, to_len := len(from_s), len(to_s)
	if lib.LEN(self) < from_len {
		/* nothing to do; return the original bytes */
		return return_self[L](ts, self)
	}
	if maxcount < 0 {
		maxcount = maxSsize
	} else if maxcount == 0 {
		/* nothing to do; return the original bytes */
		return return_self[L](ts, self)
	}

	/* Handle zero-length special cases */
	if from_len == 0 {
		if to_len == 0 {
			/* nothing to do; return the original bytes */
			return return_self[L](ts, self)
		}
		/* insert the 'to' bytes everywhere.    */
		/*    >>> b"Python".replace(b"", b".")  */
		/*    b'.P.y.t.h.o.n.'                  */
		return stringlib_replace_interleave[L](ts, self, to_s, maxcount)
	}

	if to_len == 0 {
		/* delete all occurrences of 'from' bytes */
		if from_len == 1 {
			return stringlib_replace_delete_single_character[L](ts,
				self, from_s[0], maxcount)
		} else {
			return stringlib_replace_delete_substring[L](ts,
				self, from_s, maxcount)
		}
	}

	/* Handle special case where both bytes have the same length */

	if from_len == to_len {
		if from_len == 1 {
			return stringlib_replace_single_character_in_place[L](ts,
				self, from_s[0], to_s[0], maxcount)
		} else {
			return stringlib_replace_substring_in_place[L](ts,
				self, from_s, to_s, maxcount)
		}
	}

	/* Otherwise use the more generic algorithms */
	if from_len == 1 {
		return stringlib_replace_single_character[L](ts,
			self, from_s[0], to_s, maxcount)
	} else {
		/* len('from')>=2, len('to')>=1 */
		return stringlib_replace_substring[L](ts,
			self, from_s, to_s, maxcount)
	}
}
