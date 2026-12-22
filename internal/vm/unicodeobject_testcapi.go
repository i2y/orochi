//go:build testcapi

// Translates the functions of Objects/unicodeobject.c of CPython 3.15.3 that
// only extension modules use: those that change a str not used yet, and
// those that check what orochi's callers know.
//
// orochi: how these differ from CPython:
//   - Go has no reference counts, so _PyUnicode_IsModifiable does not ask
//     whether the str has one reference; it asks what else it can: the
//     type, the hash, the interned state, and whether the str is one of the
//     shared strings of zero and one characters. The callers here pass
//     strs that they have just made with testcapi_unicode_fresh, whose
//     memory nothing else views.
//   - unicode_resize always makes a new str, as Go cannot make the memory
//     of an object smaller or larger (_PyUnicode_ResizeCompact with a
//     realloc that moves the object).
//   - A Py_UCS4 is a rune in orochi's functions; testcapi_ucs4 gives them
//     one that is out of range whenever the Py_UCS4 is.
//   - A wchar_t string is the bytes of its memory, as in arraymodule.go,
//     whose translations of the wchar_t functions these use.

package vm

import "math"

// testcapi_ucs4 returns the Py_UCS4 ch as a rune: a value past the largest
// rune becomes the largest rune, which is no character either.
func testcapi_ucs4(ch uint32) rune {
	return rune(min(ch, math.MaxInt32))
}

// testcapi_unicode_fresh returns a copy of unicode, with its own memory, that
// the caller can change, or unicode itself when it is one of the shared
// strings, as CPython's functions that make a str return them.
func testcapi_unicode_fresh(ts *ThreadState, unicode *StrObject) *StrObject {
	if unicode_is_singleton(unicode) {
		return unicode
	}
	length := PyUnicode_GET_LENGTH(unicode)
	copy := PyUnicode_New(ts, length, PyUnicode_MAX_CHAR_VALUE(unicode))
	if copy != nil {
		_PyUnicode_FastCopyCharacters(copy, 0, unicode, 0, length)
	}
	return copy
}

// unicode_is_singleton reports whether unicode is the empty string or one of
// the strings of a Latin-1 character.
func unicode_is_singleton(unicode *StrObject) bool {
	if unicode == unicode_empty {
		return true
	}
	if PyUnicode_GET_LENGTH(unicode) == 1 {
		ch := PyUnicode_READ_CHAR(unicode, 0)
		if ch < 256 && latin1[ch] == unicode {
			return true
		}
	}
	return false
}

// _PyUnicode_IsModifiable reports whether nothing else uses unicode yet
// (orochi: see the header).
func _PyUnicode_IsModifiable(unicode *StrObject) bool {
	if !PyUnicode_CheckExact(unicode.value()) {
		return false
	}
	if unicode.hash != -1 { // PyUnicode_HASH(unicode)
		return false
	}
	if unicode.interned != SSTATE_NOT_INTERNED { // PyUnicode_CHECK_INTERNED(unicode)
		return false
	}
	return !unicode_is_singleton(unicode)
}

func unicode_check_modifiable(ts *ThreadState, unicode *StrObject) int {
	if !_PyUnicode_IsModifiable(unicode) {
		PyErr_SetString(ts, PyExc_SystemError,
			"Cannot modify a string currently used")
		return -1
	}
	return 0
}

func resize_copy(ts *ThreadState, unicode *StrObject, length int) *StrObject {
	copy := PyUnicode_New(ts, length, PyUnicode_MAX_CHAR_VALUE(unicode))
	if copy == nil {
		return nil
	}

	copy_length := min(length, PyUnicode_GET_LENGTH(unicode))
	_PyUnicode_FastCopyCharacters(copy, 0, unicode, 0, copy_length)
	return copy
}

func unicode_resize(ts *ThreadState, p_unicode *Value, length int) int {
	unicode := asStr(*p_unicode)

	old_length := PyUnicode_GET_LENGTH(unicode)
	if old_length == length {
		return 0
	}

	if length == 0 {
		*p_unicode = unicode_empty.value()
		return 0
	}

	copy := resize_copy(ts, unicode, length)
	if copy == nil {
		return -1
	}
	*p_unicode = copy.value()
	return 0
}

func PyUnicode_Resize(ts *ThreadState, p_unicode *Value, length int) int {
	if p_unicode == nil {
		PyErr_BadInternalCall(ts)
		return -1
	}
	unicode := *p_unicode
	if unicode.IsNULL() || !PyUnicode_Check(unicode) || length < 0 {
		PyErr_BadInternalCall(ts)
		return -1
	}
	return unicode_resize(ts, p_unicode, length)
}

func PyUnicode_WriteChar(ts *ThreadState, unicode Value, index int, ch rune) int {
	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return -1
	}
	s := asStr(unicode)
	if index < 0 || index >= PyUnicode_GET_LENGTH(s) {
		PyErr_SetString(ts, PyExc_IndexError, "string index out of range")
		return -1
	}
	if unicode_check_modifiable(ts, s) != 0 {
		return -1
	}
	if ch > PyUnicode_MAX_CHAR_VALUE(s) {
		PyErr_SetString(ts, PyExc_ValueError, "character out of range")
		return -1
	}
	PyUnicode_WRITE(PyUnicode_KIND(s), PyUnicode_DATA(s), index, ch)
	return 0
}

// PyUnicode_ReadChar returns -1 with an exception set on failure.
func PyUnicode_ReadChar(ts *ThreadState, unicode Value, index int) rune {
	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return -1
	}
	s := asStr(unicode)
	if index < 0 || index >= PyUnicode_GET_LENGTH(s) {
		PyErr_SetString(ts, PyExc_IndexError, "string index out of range")
		return -1
	}
	return PyUnicode_READ_CHAR(s, index)
}

func PyUnicode_GetLength(ts *ThreadState, unicode Value) int {
	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return -1
	}
	return PyUnicode_GET_LENGTH(asStr(unicode))
}

func PyUnicode_Fill(ts *ThreadState, unicode Value, start, length int, fill_char rune) int {
	if !PyUnicode_Check(unicode) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	s := asStr(unicode)
	if unicode_check_modifiable(ts, s) != 0 {
		return -1
	}

	if start < 0 {
		PyErr_SetString(ts, PyExc_IndexError, "string index out of range")
		return -1
	}
	if fill_char > PyUnicode_MAX_CHAR_VALUE(s) {
		PyErr_SetString(ts, PyExc_ValueError,
			"fill character is bigger than "+
				"the string maximum character")
		return -1
	}

	maxlen := PyUnicode_GET_LENGTH(s) - start
	length = min(maxlen, length)
	if length <= 0 {
		return 0
	}

	_PyUnicode_FastFill(s, start, length, fill_char)
	return length
}

func unicode_kind_name(unicode *StrObject) string {
	/* don't check consistency: unicode_kind_name() is called from
	   _PyUnicode_Dump() */
	switch PyUnicode_KIND(unicode) {
	case PyUnicode_1BYTE_KIND:
		if PyUnicode_IS_ASCII(unicode) {
			return "ascii"
		}
		return "latin1"
	case PyUnicode_2BYTE_KIND:
		return "UCS2"
	case PyUnicode_4BYTE_KIND:
		return "UCS4"
	}
	return "<invalid compact kind>"
}

func PyUnicode_CopyCharacters(ts *ThreadState, to Value, to_start int,
	from Value, from_start int,
	how_many int) int {
	if !PyUnicode_Check(from) || !PyUnicode_Check(to) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	sfrom, sto := asStr(from), asStr(to)

	if uint(from_start) > uint(PyUnicode_GET_LENGTH(sfrom)) {
		PyErr_SetString(ts, PyExc_IndexError, "string index out of range")
		return -1
	}
	if uint(to_start) > uint(PyUnicode_GET_LENGTH(sto)) {
		PyErr_SetString(ts, PyExc_IndexError, "string index out of range")
		return -1
	}
	if how_many < 0 {
		PyErr_SetString(ts, PyExc_SystemError, "how_many cannot be negative")
		return -1
	}
	how_many = min(PyUnicode_GET_LENGTH(sfrom)-from_start, how_many)
	if to_start+how_many > PyUnicode_GET_LENGTH(sto) {
		PyErr_Format(ts, PyExc_SystemError,
			"Cannot write %zi characters at %zi "+
				"in a string of %zi characters",
			how_many, to_start, PyUnicode_GET_LENGTH(sto))
		return -1
	}

	if how_many == 0 {
		return 0
	}

	if unicode_check_modifiable(ts, sto) != 0 {
		return -1
	}

	err := _copy_characters(sto, to_start, sfrom, from_start, how_many, true)
	if err != 0 {
		PyErr_Format(ts, PyExc_SystemError,
			"Cannot copy %s characters "+
				"into a string of %s characters",
			unicode_kind_name(sfrom),
			unicode_kind_name(sto))
		return -1
	}
	return how_many
}

// PyUnicode_FromStringAndSize returns the str of the size bytes of UTF-8 at u.
func PyUnicode_FromStringAndSize(ts *ThreadState, u cstring, size int) Value {
	if size < 0 {
		PyErr_SetString(ts, PyExc_SystemError,
			"Negative size passed to PyUnicode_FromStringAndSize")
		return NULL
	}
	if !u.isNULL() {
		return PyUnicode_DecodeUTF8Stateful(ts, testcapi_chars(u.s, size), cstring{}, nil)
	}
	if size > 0 {
		PyErr_SetString(ts, PyExc_SystemError,
			"NULL string with positive size with NULL passed to PyUnicode_FromStringAndSize")
		return NULL
	}
	return unicode_empty.value() // _PyUnicode_GetEmpty()
}

// testcapi_PyUnicode_FromString is PyUnicode_FromString, which raises
// UnicodeDecodeError: orochi's is for strings of the runtime.
func testcapi_PyUnicode_FromString(ts *ThreadState, u cstring) Value {
	return PyUnicode_DecodeUTF8Stateful(ts, testcapi_cstr(u), cstring{}, nil)
}

// PyUnicode_AsUTF8AndSize returns the UTF-8 of unicode, or NULL with an
// exception set. orochi: psize is nil for NULL.
func PyUnicode_AsUTF8AndSize(ts *ThreadState, unicode Value, psize *int) cstring {
	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		if psize != nil {
			*psize = -1
		}
		return cstring{}
	}

	s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(unicode)) // unicode_ensure_utf8
	if !ok {
		if psize != nil {
			*psize = -1
		}
		return cstring{}
	}

	if psize != nil {
		*psize = len(s)
	}
	return cstr(s)
}

// PyUnicode_EqualToUTF8AndSize reports whether the str unicode is the size
// bytes of UTF-8 at str.
func PyUnicode_EqualToUTF8AndSize(unicode Value, str cstring, size int) int {
	testcapi_assert(!str.isNULL())
	s := asStr(unicode)
	if size < 0 {
		return 0 // no length is equal to it, or near it as a size_t
	}
	ends := testcapi_chars(str.s, size)
	if PyUnicode_IS_ASCII(s) {
		length := PyUnicode_GET_LENGTH(s)
		return b2i(size == length && s.data == ends)
	}
	length := PyUnicode_GET_LENGTH(s)
	if uint(length) >= uint(size) || uint(length) < uint(size)/4 {
		return 0
	}
	/* Compare Unicode string and UTF-8 string */
	p := 0
	for i := 0; i < length; i++ {
		ch := PyUnicode_READ_CHAR(s, i)
		if ch < 0x80 {
			if size == p || rune(ends[p]) != ch {
				return 0
			}
			p += 1
		} else if ch < 0x800 {
			if size-p < 2 ||
				ends[p] != byte(0xc0|(ch>>6)) ||
				ends[p+1] != byte(0x80|(ch&0x3f)) {
				return 0
			}
			p += 2
		} else if ch < 0x10000 {
			if Py_UNICODE_IS_SURROGATE(ch) ||
				size-p < 3 ||
				ends[p] != byte(0xe0|(ch>>12)) ||
				ends[p+1] != byte(0x80|((ch>>6)&0x3f)) ||
				ends[p+2] != byte(0x80|(ch&0x3f)) {
				return 0
			}
			p += 3
		} else {
			if size-p < 4 ||
				ends[p] != byte(0xf0|(ch>>18)) ||
				ends[p+1] != byte(0x80|((ch>>12)&0x3f)) ||
				ends[p+2] != byte(0x80|((ch>>6)&0x3f)) ||
				ends[p+3] != byte(0x80|(ch&0x3f)) {
				return 0
			}
			p += 4
		}
	}
	return b2i(p == size)
}

// testcapi_PyUnicode_Substring is PyUnicode_Substring, which raises
// IndexError for a negative index: orochi's callers never pass one.
func testcapi_PyUnicode_Substring(ts *ThreadState, self Value, start, end int) Value {
	length := PyUnicode_GET_LENGTH(asStr(self))
	end = min(end, length)

	if (start < 0 || end < 0) && !(start == 0 && end == length) {
		PyErr_SetString(ts, PyExc_IndexError, "string index out of range")
		return NULL
	}
	return PyUnicode_Substring(asStr(self), start, end).value()
}

// testcapi_wcslen is wcslen of the wchar_t string w.
func testcapi_wcslen(w []byte) int {
	n := 0
	for array_wchar_get(w, n) != 0 {
		n++
	}
	return n
}

// testcapi_wchars returns the memory of the wchar_t string at the C string
// s, aligned and with a NUL after it, or nil for NULL.
func testcapi_wchars(s cstring) []byte {
	if s.isNULL() {
		return nil
	}
	n := len(s.s)/4 + 2
	w := array_bytes(make([]uint32, n))
	copy(w, s.s)
	return w
}

// testcapi_PyUnicode_FromWideChar is PyUnicode_FromWideChar with a size of
// -1, for a string that ends with a NUL, and its errors.
func testcapi_PyUnicode_FromWideChar(ts *ThreadState, u []byte, size int) Value {
	if u == nil && size != 0 {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if size == -1 {
		size = testcapi_wcslen(u)
	}
	if size < 0 {
		// find_maxchar_surrogates finds no character, and PyUnicode_New
		// refuses the size.
		return strValueOrNULL(PyUnicode_New(ts, size, 0))
	}
	return array_PyUnicode_FromWideChar(ts, u, size)
}

// strValueOrNULL returns the Value of unicode, or NULL for nil.
func strValueOrNULL(unicode *StrObject) Value {
	if unicode == nil {
		return NULL
	}
	return unicode.value()
}

func PyUnicodeWriter_WriteWideChar(ts *ThreadState, writer *PyUnicodeWriter,
	str []byte,
	size int) int {
	if size < 0 {
		size = testcapi_wcslen(str)
	}

	if size == 0 {
		return 0
	}

	var maxchar rune
	var num_surrogates int
	if array_find_maxchar_surrogates(ts, str, size,
		&maxchar, &num_surrogates) == -1 {
		return -1
	}

	if _PyUnicodeWriter_Prepare(ts, writer, size-num_surrogates, maxchar) < 0 {
		return -1
	}

	kind := writer.kind
	data := writer.data[writer.pos*kind:]
	array_unicode_write_widechar(kind, data, str, size, num_surrogates)

	writer.pos += size - num_surrogates
	return 0
}

func PyUnicodeWriter_WriteUCS4(ts *ThreadState, writer *PyUnicodeWriter,
	str []uint32,
	size int) int {
	if size < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"size must be positive")
		return -1
	}

	if size == 0 {
		return 0
	}

	// gh-158445: Return MAX_UNICODE even if the string contains invalid
	// characters. Checking for invalid characters would make the function
	// slower whereas it's unlikely in practice.
	maxchar := ucslib_find_max_char(str[:size])

	if _PyUnicodeWriter_Prepare(ts, writer, size, maxchar) < 0 {
		return -1
	}

	kind := writer.kind
	data := writer.data[writer.pos*kind:]
	for i, ch := range str[:size] { // _PyUnicode_CONVERT_BYTES
		PyUnicode_WRITE(kind, data, i, rune(ch))
	}
	writer.pos += size

	return 0
}
