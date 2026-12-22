//go:build testcapi

// Translates Modules/_testlimitedcapi/unicode.c of CPython 3.15.3.
//
// orochi: how this differs from CPython:
//   - Left out are the functions that C has on Windows only:
//     unicode_decodembcs, unicode_decodembcsstateful,
//     unicode_decodecodepagestateful, unicode_asmbcsstring and
//     unicode_encodecodepage.
//   - The functions of the C API that only this file uses are in
//     unicodeobject_testcapi.go, with what they do in another way there.
//   - unicode_resize gives the reference count of sys.getrefcount, less
//     the reference of its argument, for Py_REFCNT.
//   - The size of a decoder's data is the length of the Go string.
//   - test_string_from_format has a table for the calls of its macros. A
//     wchar_t string, for %ls and %lV, is a Go string.

package vm

func testlimitedcapi_codec_incrementalencoder(ts *ThreadState, self Value, args *TupleObject) Value {
	var encoding, errors string
	if !PyArg_ParseTuple(ts, args, "s|s:test_incrementalencoder",
		&encoding, &errors) {
		return NULL
	}
	if len(args.ObItem) < 2 { // errors is still NULL
		return PyCodec_IncrementalEncoder(ts, cstr(encoding), cstring{})
	}
	return PyCodec_IncrementalEncoder(ts, cstr(encoding), cstr(errors))
}

func testlimitedcapi_codec_incrementaldecoder(ts *ThreadState, self Value, args *TupleObject) Value {
	var encoding, errors string
	if !PyArg_ParseTuple(ts, args, "s|s:test_incrementaldecoder",
		&encoding, &errors) {
		return NULL
	}
	if len(args.ObItem) < 2 { // errors is still NULL
		return PyCodec_IncrementalDecoder(ts, cstr(encoding), cstring{})
	}
	return PyCodec_IncrementalDecoder(ts, cstr(encoding), cstr(errors))
}

func testlimitedcapi_test_unicode_compare_with_ascii(ts *ThreadState, self Value) Value {
	py_s := PyUnicode_FromStringAndSize(ts, cstr("str\x00"), 4)
	if py_s.IsNULL() {
		return NULL
	}
	result := PyUnicode_CompareWithASCIIString(asStr(py_s), "str")
	if result == 0 {
		PyErr_SetString(ts, PyExc_AssertionError, "Python string ending in NULL "+
			"should not compare equal to c string.")
		return NULL
	}
	return Py_None
}

func testlimitedcapi_test_widechar(ts *ThreadState, self Value) Value {
	wtext := make([]byte, 8)
	wtextlen := 1
	if array_SIZEOF_WCHAR_T == 4 {
		array_wchar_set(wtext, 0, 0x10ABCD)
	} else {
		array_wchar_set(wtext, 0, 0xDBEA)
		array_wchar_set(wtext, 1, 0xDFCD)
		wtextlen = 2
	}

	wide := testcapi_PyUnicode_FromWideChar(ts, wtext, wtextlen)
	if wide.IsNULL() {
		return NULL
	}

	utf8 := testcapi_PyUnicode_FromString(ts, cstr("\xf4\x8a\xaf\x8d"))
	if utf8.IsNULL() {
		return NULL
	}

	if PyUnicode_GetLength(ts, wide) != PyUnicode_GetLength(ts, utf8) {
		PyErr_SetString(ts, PyExc_AssertionError,
			"test_widechar: "+
				"wide string and utf8 string "+
				"have different length")
		return NULL
	}
	if PyUnicode_Compare(ts, wide, utf8) != 0 {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		PyErr_SetString(ts, PyExc_AssertionError,
			"test_widechar: "+
				"wide string and utf8 string "+
				"are different")
		return NULL
	}

	if array_SIZEOF_WCHAR_T == 4 {
		invalid := make([]byte, 4)
		array_wchar_set(invalid, 0, 0x110000)
		wide = testcapi_PyUnicode_FromWideChar(ts, invalid, 1)
		if wide.IsNULL() {
			PyErr_Clear(ts)
		} else {
			PyErr_SetString(ts, PyExc_AssertionError,
				"test_widechar: "+
					"PyUnicode_FromWideChar(L\"\\U00110000\", 1) didn't fail")
			return NULL
		}
	}
	return Py_None
}

// testlimitedcapi_unicode_copy returns a new str equal to unicode.
// orochi: testcapi_unicode_fresh gives it memory of its own, which a str
// decoded from ASCII shares with the bytes.
func testlimitedcapi_unicode_copy(ts *ThreadState, unicode Value) Value {
	if unicode.IsNULL() {
		return NULL
	}
	if !PyUnicode_Check(unicode) {
		return unicode
	}

	// Create a new string by encoding to UTF-8 and then decode from UTF-8
	utf8 := PyUnicode_AsUTF8String(ts, unicode)
	if utf8.IsNULL() {
		return NULL
	}

	copy := PyUnicode_DecodeUTF8(ts, string(bytesData(utf8)), cstring{})
	if copy.IsNULL() {
		return NULL
	}
	return strValueOrNULL(testcapi_unicode_fresh(ts, asStr(copy)))
}

/* Test PyUnicode_WriteChar() */
func testlimitedcapi_unicode_writechar(ts *ThreadState, self Value, args *TupleObject) Value {
	var to Value
	var index int
	var character uint32
	if !PyArg_ParseTuple(ts, args, "OnI", &to, &index, &character) {
		return NULL
	}
	testcapi_NULLABLE(&to)
	to_copy := testlimitedcapi_unicode_copy(ts, to)
	if to_copy.IsNULL() && !to.IsNULL() {
		return NULL
	}
	result := PyUnicode_WriteChar(ts, to_copy, index, testcapi_ucs4(character))
	if result == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyTuple_Pack(to_copy, PyLong_FromLong(int64(result)))
}

func testlimitedcapi_unicode_fill(ts *ThreadState, str Value, start, end int, ch rune) {
	testcapi_assert(0 <= start)
	testcapi_assert(end <= PyUnicode_GetLength(ts, str))
	for i := start; i < end; i++ {
		res := PyUnicode_WriteChar(ts, str, i, ch)
		testcapi_assert(res == 0)
	}
}

/* Test PyUnicode_Resize() */
func testlimitedcapi_unicode_resize(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var length int
	new := 1
	compute_hash := 0
	if !PyArg_ParseTuple(ts, args, "On|pp", &obj, &length, &new, &compute_hash) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	old_len := 0
	if !obj.IsNULL() {
		old_len = PyUnicode_GetLength(ts, obj)
	}
	if !obj.IsNULL() && new != 0 {
		copy := testlimitedcapi_unicode_copy(ts, obj)
		if copy.IsNULL() {
			return NULL
		}
		obj = copy
	}

	if compute_hash != 0 && !obj.IsNULL() {
		if PyObject_Hash(ts, obj) == -1 {
			return NULL
		}
	}

	old_obj := obj
	result := PyUnicode_Resize(ts, &obj, length)
	if result == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if !obj.IsNULL() && PyUnicode_Check(obj) && length > old_len {
		testlimitedcapi_unicode_fill(ts, obj, old_len, length, 0)
	}
	refcnt := sys_getrefcount_impl(ts, NULL, obj) - 1 // Py_REFCNT(obj)
	return PyTuple_Pack(obj, PyLong_FromLong(int64(result)), PyLong_FromSsize_t(refcnt),
		PyBool_FromLong(!Is(obj, old_obj)))
}

// Test PyUnicode_Resize(NULL, length)
func testlimitedcapi_unicode_resize_null(ts *ThreadState, self Value, args *TupleObject) Value {
	var length int
	if !PyArg_ParseTuple(ts, args, "n", &length) {
		return NULL
	}

	if PyUnicode_Resize(ts, nil, length) != 0 {
		return NULL
	}
	return Py_None
}

/* Test PyUnicode_Append() */
func testlimitedcapi_unicode_append(ts *ThreadState, self Value, args *TupleObject) Value {
	var left, right Value
	if !PyArg_ParseTuple(ts, args, "OO", &left, &right) {
		return NULL
	}
	testcapi_NULLABLE(&left)
	testcapi_NULLABLE(&right)
	left_copy := testlimitedcapi_unicode_copy(ts, left)
	if left_copy.IsNULL() && !left.IsNULL() {
		return NULL
	}
	PyUnicode_Append(ts, &left_copy, right)
	return left_copy
}

/* Test PyUnicode_AppendAndDel() */
func testlimitedcapi_unicode_appendanddel(ts *ThreadState, self Value, args *TupleObject) Value {
	var left, right Value
	if !PyArg_ParseTuple(ts, args, "OO", &left, &right) {
		return NULL
	}
	testcapi_NULLABLE(&left)
	testcapi_NULLABLE(&right)
	left_copy := testlimitedcapi_unicode_copy(ts, left)
	if left_copy.IsNULL() && !left.IsNULL() {
		return NULL
	}
	PyUnicode_AppendAndDel(ts, &left_copy, right)
	return left_copy
}

/* Test PyUnicode_FromStringAndSize() */
func testlimitedcapi_unicode_fromstringandsize(ts *ThreadState, self Value, args *TupleObject) Value {
	var s cstring
	var bsize int
	size := -100
	if !PyArg_ParseTuple(ts, args, "z#|n", &s, &bsize, &size) {
		return NULL
	}

	if size == -100 {
		size = bsize
	}
	return PyUnicode_FromStringAndSize(ts, s, size)
}

/* Test PyUnicode_FromString() */
func testlimitedcapi_unicode_fromstring(ts *ThreadState, self, arg Value) Value {
	var s cstring
	var size int
	if !PyArg_Parse(ts, arg, "z#", &s, &size) {
		return NULL
	}
	return testcapi_PyUnicode_FromString(ts, s)
}

/* Test PyUnicode_Substring() */
func testlimitedcapi_unicode_substring(ts *ThreadState, self Value, args *TupleObject) Value {
	var str Value
	var start, end int
	if !PyArg_ParseTuple(ts, args, "Onn", &str, &start, &end) {
		return NULL
	}
	testcapi_NULLABLE(&str)
	return testcapi_PyUnicode_Substring(ts, str, start, end)
}

/* Test PyUnicode_GetLength() */
func testlimitedcapi_unicode_getlength(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return testcapi_RETURN_SIZE(ts, PyUnicode_GetLength(ts, arg))
}

/* Test PyUnicode_ReadChar() */
func testlimitedcapi_unicode_readchar(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	var index int
	if !PyArg_ParseTuple(ts, args, "On", &unicode, &index) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)
	result := PyUnicode_ReadChar(ts, unicode, index)
	if result == -1 {
		return NULL
	}
	return PyLong_FromUnsignedLong(uint64(result))
}

/* Test PyUnicode_FromEncodedObject() */
func testlimitedcapi_unicode_fromencodedobject(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj Value
	var encoding, errors cstring
	if !PyArg_ParseTuple(ts, args, "Oz|z", &obj, &encoding, &errors) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	return PyUnicode_FromEncodedObject(ts, obj, encoding, errors)
}

/* Test PyUnicode_FromObject() */
func testlimitedcapi_unicode_fromobject(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyUnicode_FromObject(ts, arg)
}

/* Test PyUnicode_InternInPlace() */
func testlimitedcapi_unicode_interninplace(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyUnicode_InternMortal(ts, asStr(arg)).value()
}

/* Test PyUnicode_InternFromString() */
func testlimitedcapi_unicode_internfromstring(ts *ThreadState, self, arg Value) Value {
	var s cstring
	var size int
	if !PyArg_Parse(ts, arg, "z#", &s, &size) {
		return NULL
	}
	str := testcapi_PyUnicode_FromString(ts, s)
	if str.IsNULL() {
		return NULL
	}
	return PyUnicode_InternMortal(ts, asStr(str)).value()
}

/* Test PyUnicode_FromWideChar() */
func testlimitedcapi_unicode_fromwidechar(ts *ThreadState, self Value, args *TupleObject) Value {
	var s cstring
	var bsize int
	size := -100
	if !PyArg_ParseTuple(ts, args, "z#|n", &s, &bsize, &size) {
		return NULL
	}
	if size == -100 {
		if bsize%array_SIZEOF_WCHAR_T != 0 {
			PyErr_SetString(ts, PyExc_AssertionError,
				"invalid size in unicode_fromwidechar()")
			return NULL
		}
		size = bsize / array_SIZEOF_WCHAR_T
	}
	return testcapi_PyUnicode_FromWideChar(ts, testcapi_wchars(s), size)
}

/* Test PyUnicode_AsWideChar() */
func testlimitedcapi_unicode_aswidechar(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	var buflen int
	if !PyArg_ParseTuple(ts, args, "On", &unicode, &buflen) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)
	// PyMem_New(wchar_t, buflen)
	if uint(buflen) > uint(maxSsize/array_SIZEOF_WCHAR_T) {
		return PyErr_NoMemory(ts)
	}
	buffer := array_PyMem_Malloc(uint(buflen * array_SIZEOF_WCHAR_T))
	if buffer == nil {
		return PyErr_NoMemory(ts)
	}

	size := array_PyUnicode_AsWideChar(ts, unicode, buffer, buflen)
	if size == -1 {
		return NULL
	}

	if size < buflen {
		buflen = size + 1
	} else {
		buflen = size
	}
	result := testcapi_PyUnicode_FromWideChar(ts, buffer, buflen)
	if result.IsNULL() {
		return NULL
	}

	return PyTuple_Pack(result, PyLong_FromSsize_t(size))
}

/* Test PyUnicode_AsWideCharString() with NULL as buffer */
func testlimitedcapi_unicode_aswidechar_null(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	var buflen int
	if !PyArg_ParseTuple(ts, args, "On", &unicode, &buflen) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)
	return testcapi_RETURN_SIZE(ts, array_PyUnicode_AsWideChar(ts, unicode, nil, buflen))
}

/* Test PyUnicode_AsWideCharString() */
func testlimitedcapi_unicode_aswidecharstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	size := testcapi_UNINITIALIZED_SIZE
	if !PyArg_ParseTuple(ts, args, "O", &unicode) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)
	buffer := array_PyUnicode_AsWideCharString(ts, unicode, &size)
	if buffer == nil {
		testcapi_assert(size == testcapi_UNINITIALIZED_SIZE)
		return NULL
	}

	result := testcapi_PyUnicode_FromWideChar(ts, buffer, size+1)
	if result.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(result, PyLong_FromSsize_t(size))
}

/* Test PyUnicode_AsWideCharString() with NULL as the size address */
func testlimitedcapi_unicode_aswidecharstring_null(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	if !PyArg_ParseTuple(ts, args, "O", &unicode) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)
	buffer := array_PyUnicode_AsWideCharString(ts, unicode, nil)
	if buffer == nil {
		return NULL
	}

	return testcapi_PyUnicode_FromWideChar(ts, buffer, -1)
}

/* Test PyUnicode_FromOrdinal() */
func testlimitedcapi_unicode_fromordinal(ts *ThreadState, self Value, args *TupleObject) Value {
	var ordinal int
	if !PyArg_ParseTuple(ts, args, "i", &ordinal) {
		return NULL
	}
	return PyUnicode_FromOrdinal(ts, rune(ordinal))
}

/* Test PyUnicode_AsUTF8AndSize() */
func testlimitedcapi_unicode_asutf8andsize(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	var buflen int
	size := testcapi_UNINITIALIZED_SIZE
	if !PyArg_ParseTuple(ts, args, "On", &unicode, &buflen) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)
	s := PyUnicode_AsUTF8AndSize(ts, unicode, &size)
	if s.isNULL() {
		testcapi_assert(size == -1)
		return NULL
	}

	bytes := testlimitedcapi_PyBytes_FromStringAndSize(ts, s, buflen)
	if bytes.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(bytes, PyLong_FromSsize_t(size))
}

/* Test PyUnicode_AsUTF8AndSize() with NULL as the size address */
func testlimitedcapi_unicode_asutf8andsize_null(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	var buflen int
	if !PyArg_ParseTuple(ts, args, "On", &unicode, &buflen) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)
	s := PyUnicode_AsUTF8AndSize(ts, unicode, nil)
	if s.isNULL() {
		return NULL
	}

	return testlimitedcapi_PyBytes_FromStringAndSize(ts, s, buflen)
}

/* Test PyUnicode_GetDefaultEncoding() */
func testlimitedcapi_unicode_getdefaultencoding(ts *ThreadState, self Value) Value {
	return PyBytes_FromString(PyUnicode_GetDefaultEncoding())
}

/* Test PyUnicode_Decode() */
func testlimitedcapi_unicode_decode(ts *ThreadState, self Value, args *TupleObject) Value {
	var s string
	var size int
	var encoding, errors cstring
	if !PyArg_ParseTuple(ts, args, "y#z|z", &s, &size, &encoding, &errors) {
		return NULL
	}
	return PyUnicode_Decode(ts, s, encoding, errors)
}

/* Test PyUnicode_AsEncodedString() */
func testlimitedcapi_unicode_asencodedstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	var encoding, errors cstring
	if !PyArg_ParseTuple(ts, args, "Oz|z", &unicode, &encoding, &errors) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)
	return PyUnicode_AsEncodedString(ts, unicode, encoding, errors)
}

/* Test PyUnicode_BuildEncodingMap() */
func testlimitedcapi_unicode_buildencodingmap(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyUnicode_BuildEncodingMap(ts, arg)
}

/* Test PyUnicode_DecodeUTF7() */
func testlimitedcapi_unicode_decodeutf7(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	if !PyArg_ParseTuple(ts, args, "y#|z", &data, &size, &errors) {
		return NULL
	}
	return PyUnicode_DecodeUTF7(ts, data, errors)
}

/* Test PyUnicode_DecodeUTF7Stateful() */
func testlimitedcapi_unicode_decodeutf7stateful(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	consumed := testcapi_UNINITIALIZED_SIZE
	if !PyArg_ParseTuple(ts, args, "y#|z", &data, &size, &errors) {
		return NULL
	}
	result := PyUnicode_DecodeUTF7Stateful(ts, data, errors, &consumed)
	if result.IsNULL() {
		testcapi_assert(consumed == testcapi_UNINITIALIZED_SIZE)
		return NULL
	}
	return PyTuple_Pack(result, PyLong_FromSsize_t(consumed))
}

/* Test PyUnicode_DecodeUTF8() */
func testlimitedcapi_unicode_decodeutf8(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	if !PyArg_ParseTuple(ts, args, "y#|z", &data, &size, &errors) {
		return NULL
	}
	return PyUnicode_DecodeUTF8(ts, data, errors)
}

/* Test PyUnicode_DecodeUTF8Stateful() */
func testlimitedcapi_unicode_decodeutf8stateful(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	consumed := testcapi_UNINITIALIZED_SIZE
	if !PyArg_ParseTuple(ts, args, "y#|z", &data, &size, &errors) {
		return NULL
	}
	result := PyUnicode_DecodeUTF8Stateful(ts, data, errors, &consumed)
	if result.IsNULL() {
		testcapi_assert(consumed == testcapi_UNINITIALIZED_SIZE)
		return NULL
	}
	return PyTuple_Pack(result, PyLong_FromSsize_t(consumed))
}

/* Test PyUnicode_AsUTF8String() */
func testlimitedcapi_unicode_asutf8string(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyUnicode_AsUTF8String(ts, arg)
}

/* Test PyUnicode_DecodeUTF16() */
func testlimitedcapi_unicode_decodeutf16(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	byteorder := testcapi_UNINITIALIZED_INT
	if !PyArg_ParseTuple(ts, args, "iy#|z", &byteorder, &data, &size, &errors) {
		return NULL
	}
	result := PyUnicode_DecodeUTF16(ts, data, errors, &byteorder)
	if result.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(PyLong_FromLong(int64(byteorder)), result)
}

/* Test PyUnicode_DecodeUTF16Stateful() */
func testlimitedcapi_unicode_decodeutf16stateful(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	byteorder := testcapi_UNINITIALIZED_INT
	consumed := testcapi_UNINITIALIZED_SIZE
	if !PyArg_ParseTuple(ts, args, "iy#|z", &byteorder, &data, &size, &errors) {
		return NULL
	}
	result := PyUnicode_DecodeUTF16Stateful(ts, data, errors, &byteorder, &consumed)
	if result.IsNULL() {
		testcapi_assert(consumed == testcapi_UNINITIALIZED_SIZE)
		return NULL
	}
	return PyTuple_Pack(PyLong_FromLong(int64(byteorder)), result, PyLong_FromSsize_t(consumed))
}

/* Test PyUnicode_AsUTF16String() */
func testlimitedcapi_unicode_asutf16string(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyUnicode_AsUTF16String(ts, arg)
}

/* Test PyUnicode_DecodeUTF32() */
func testlimitedcapi_unicode_decodeutf32(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	byteorder := testcapi_UNINITIALIZED_INT
	if !PyArg_ParseTuple(ts, args, "iy#|z", &byteorder, &data, &size, &errors) {
		return NULL
	}
	result := PyUnicode_DecodeUTF32(ts, data, errors, &byteorder)
	if result.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(PyLong_FromLong(int64(byteorder)), result)
}

/* Test PyUnicode_DecodeUTF32Stateful() */
func testlimitedcapi_unicode_decodeutf32stateful(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	byteorder := testcapi_UNINITIALIZED_INT
	consumed := testcapi_UNINITIALIZED_SIZE
	if !PyArg_ParseTuple(ts, args, "iy#|z", &byteorder, &data, &size, &errors) {
		return NULL
	}
	result := PyUnicode_DecodeUTF32Stateful(ts, data, errors, &byteorder, &consumed)
	if result.IsNULL() {
		testcapi_assert(consumed == testcapi_UNINITIALIZED_SIZE)
		return NULL
	}
	return PyTuple_Pack(PyLong_FromLong(int64(byteorder)), result, PyLong_FromSsize_t(consumed))
}

/* Test PyUnicode_AsUTF32String() */
func testlimitedcapi_unicode_asutf32string(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyUnicode_AsUTF32String(ts, arg)
}

/* Test PyUnicode_DecodeUnicodeEscape() */
func testlimitedcapi_unicode_decodeunicodeescape(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	if !PyArg_ParseTuple(ts, args, "y#|z", &data, &size, &errors) {
		return NULL
	}
	return PyUnicode_DecodeUnicodeEscape(ts, data, errors)
}

/* Test PyUnicode_AsUnicodeEscapeString() */
func testlimitedcapi_unicode_asunicodeescapestring(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyUnicode_AsUnicodeEscapeString(ts, arg)
}

/* Test PyUnicode_DecodeRawUnicodeEscape() */
func testlimitedcapi_unicode_decoderawunicodeescape(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	if !PyArg_ParseTuple(ts, args, "y#|z", &data, &size, &errors) {
		return NULL
	}
	return PyUnicode_DecodeRawUnicodeEscape(ts, data, errors)
}

/* Test PyUnicode_AsRawUnicodeEscapeString() */
func testlimitedcapi_unicode_asrawunicodeescapestring(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyUnicode_AsRawUnicodeEscapeString(ts, arg)
}

/* Test PyUnicode_DecodeLatin1() */
func testlimitedcapi_unicode_decodelatin1(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	if !PyArg_ParseTuple(ts, args, "y#|z", &data, &size, &errors) {
		return NULL
	}
	return PyUnicode_DecodeLatin1(ts, data, errors)
}

/* Test PyUnicode_AsLatin1String() */
func testlimitedcapi_unicode_aslatin1string(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyUnicode_AsLatin1String(ts, arg)
}

/* Test PyUnicode_DecodeASCII() */
func testlimitedcapi_unicode_decodeascii(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	if !PyArg_ParseTuple(ts, args, "y#|z", &data, &size, &errors) {
		return NULL
	}
	return PyUnicode_DecodeASCII(ts, data, errors)
}

/* Test PyUnicode_AsASCIIString() */
func testlimitedcapi_unicode_asasciistring(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyUnicode_AsASCIIString(ts, arg)
}

/* Test PyUnicode_DecodeCharmap() */
func testlimitedcapi_unicode_decodecharmap(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var mapping Value
	var errors cstring
	if !PyArg_ParseTuple(ts, args, "y#O|z", &data, &size, &mapping, &errors) {
		return NULL
	}
	testcapi_NULLABLE(&mapping)
	return PyUnicode_DecodeCharmap(ts, data, mapping, errors)
}

/* Test PyUnicode_AsCharmapString() */
func testlimitedcapi_unicode_ascharmapstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode, mapping Value
	if !PyArg_ParseTuple(ts, args, "OO", &unicode, &mapping) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)
	testcapi_NULLABLE(&mapping)
	return PyUnicode_AsCharmapString(ts, unicode, mapping)
}

/* Test PyUnicode_DecodeLocaleAndSize() */
func testlimitedcapi_unicode_decodelocaleandsize(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	if !PyArg_ParseTuple(ts, args, "y#|z", &data, &size, &errors) {
		return NULL
	}
	return PyUnicode_DecodeLocaleAndSize(ts, data, errors)
}

/* Test PyUnicode_DecodeLocale() */
func testlimitedcapi_unicode_decodelocale(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	var errors cstring
	if !PyArg_ParseTuple(ts, args, "y#|z", &data, &size, &errors) {
		return NULL
	}
	return PyUnicode_DecodeLocale(ts, data, errors)
}

/* Test PyUnicode_EncodeLocale() */
func testlimitedcapi_unicode_encodelocale(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	var errors cstring
	if !PyArg_ParseTuple(ts, args, "O|z", &unicode, &errors) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)
	return PyUnicode_EncodeLocale(ts, unicode, errors)
}

/* Test PyUnicode_DecodeFSDefault() */
func testlimitedcapi_unicode_decodefsdefault(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	if !PyArg_ParseTuple(ts, args, "y#", &data, &size) {
		return NULL
	}
	return PyUnicode_DecodeFSDefault(ts, testcapi_cstr(cstr(data)))
}

/* Test PyUnicode_DecodeFSDefaultAndSize() */
func testlimitedcapi_unicode_decodefsdefaultandsize(ts *ThreadState, self Value, args *TupleObject) Value {
	var data string
	var size int
	if !PyArg_ParseTuple(ts, args, "y#|n", &data, &size, &size) {
		return NULL
	}
	return PyUnicode_DecodeFSDefaultAndSize(ts, testcapi_chars(data, size))
}

/* Test PyUnicode_EncodeFSDefault() */
func testlimitedcapi_unicode_encodefsdefault(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyUnicode_EncodeFSDefault(ts, arg)
}

/* Test PyUnicode_Concat() */
func testlimitedcapi_unicode_concat(ts *ThreadState, self Value, args *TupleObject) Value {
	var left, right Value
	if !PyArg_ParseTuple(ts, args, "OO", &left, &right) {
		return NULL
	}
	testcapi_NULLABLE(&left)
	testcapi_NULLABLE(&right)
	return PyUnicode_Concat(ts, left, right)
}

/* Test PyUnicode_Splitlines() */
func testlimitedcapi_unicode_splitlines(ts *ThreadState, self Value, args *TupleObject) Value {
	var s Value
	keepends := 0
	if !PyArg_ParseTuple(ts, args, "O|i", &s, &keepends) {
		return NULL
	}
	testcapi_NULLABLE(&s)
	return PyUnicode_Splitlines(ts, s, keepends != 0)
}

/* Test PyUnicode_Split() */
func testlimitedcapi_unicode_split(ts *ThreadState, self Value, args *TupleObject) Value {
	var s, sep Value
	maxsplit := -1
	if !PyArg_ParseTuple(ts, args, "OO|n", &s, &sep, &maxsplit) {
		return NULL
	}
	testcapi_NULLABLE(&s)
	testcapi_NULLABLE(&sep)
	return PyUnicode_Split(ts, s, sep, maxsplit)
}

/* Test PyUnicode_RSplit() */
func testlimitedcapi_unicode_rsplit(ts *ThreadState, self Value, args *TupleObject) Value {
	var s, sep Value
	maxsplit := -1
	if !PyArg_ParseTuple(ts, args, "OO|n", &s, &sep, &maxsplit) {
		return NULL
	}
	testcapi_NULLABLE(&s)
	testcapi_NULLABLE(&sep)
	return PyUnicode_RSplit(ts, s, sep, maxsplit)
}

/* Test PyUnicode_Partition() */
func testlimitedcapi_unicode_partition(ts *ThreadState, self Value, args *TupleObject) Value {
	var s, sep Value
	if !PyArg_ParseTuple(ts, args, "OO", &s, &sep) {
		return NULL
	}
	testcapi_NULLABLE(&s)
	testcapi_NULLABLE(&sep)
	return PyUnicode_Partition(ts, s, sep)
}

/* Test PyUnicode_RPartition() */
func testlimitedcapi_unicode_rpartition(ts *ThreadState, self Value, args *TupleObject) Value {
	var s, sep Value
	if !PyArg_ParseTuple(ts, args, "OO", &s, &sep) {
		return NULL
	}
	testcapi_NULLABLE(&s)
	testcapi_NULLABLE(&sep)
	return PyUnicode_RPartition(ts, s, sep)
}

/* Test PyUnicode_Translate() */
func testlimitedcapi_unicode_translate(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, table Value
	var errors cstring
	if !PyArg_ParseTuple(ts, args, "OO|z", &obj, &table, &errors) {
		return NULL
	}
	testcapi_NULLABLE(&obj)
	testcapi_NULLABLE(&table)
	return PyUnicode_Translate(ts, obj, table, errors)
}

/* Test PyUnicode_Join() */
func testlimitedcapi_unicode_join(ts *ThreadState, self Value, args *TupleObject) Value {
	var sep, seq Value
	if !PyArg_ParseTuple(ts, args, "OO", &sep, &seq) {
		return NULL
	}
	testcapi_NULLABLE(&sep)
	testcapi_NULLABLE(&seq)
	return PyUnicode_Join(ts, sep, seq)
}

/* Test PyUnicode_Count() */
func testlimitedcapi_unicode_count(ts *ThreadState, self Value, args *TupleObject) Value {
	var str, substr Value
	var start, end int
	if !PyArg_ParseTuple(ts, args, "OOnn", &str, &substr, &start, &end) {
		return NULL
	}
	testcapi_NULLABLE(&str)
	testcapi_NULLABLE(&substr)
	return testcapi_RETURN_SIZE(ts, PyUnicode_Count(ts, str, substr, start, end))
}

/* Test PyUnicode_Tailmatch() */
func testlimitedcapi_unicode_tailmatch(ts *ThreadState, self Value, args *TupleObject) Value {
	var str, substr Value
	var start, end, direction int
	if !PyArg_ParseTuple(ts, args, "OOnni", &str, &substr, &start, &end, &direction) {
		return NULL
	}
	testcapi_NULLABLE(&str)
	testcapi_NULLABLE(&substr)
	return testcapi_RETURN_SIZE(ts, PyUnicode_Tailmatch(ts, str, substr, start, end, direction))
}

/* Test PyUnicode_Find() */
func testlimitedcapi_unicode_find(ts *ThreadState, self Value, args *TupleObject) Value {
	var str, substr Value
	var start, end, direction int
	if !PyArg_ParseTuple(ts, args, "OOnni", &str, &substr, &start, &end, &direction) {
		return NULL
	}
	testcapi_NULLABLE(&str)
	testcapi_NULLABLE(&substr)
	result := PyUnicode_Find(ts, str, substr, start, end, direction)
	if result == -2 {
		testcapi_assert(PyErr_Occurred(ts) != nil)
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) == nil)
	return PyLong_FromSsize_t(result)
}

/* Test PyUnicode_FindChar() */
func testlimitedcapi_unicode_findchar(ts *ThreadState, self Value, args *TupleObject) Value {
	var str Value
	var direction int
	var ch uint32
	var start, end int
	if !PyArg_ParseTuple(ts, args, "OInni:unicode_findchar", &str, &ch, &start, &end, &direction) {
		return NULL
	}
	testcapi_NULLABLE(&str)
	result := PyUnicode_FindChar(asStr(str), testcapi_ucs4(ch), start, end, direction)
	if result == -2 {
		testcapi_assert(PyErr_Occurred(ts) != nil)
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) == nil)
	return PyLong_FromSsize_t(result)
}

/* Test PyUnicode_Replace() */
func testlimitedcapi_unicode_replace(ts *ThreadState, self Value, args *TupleObject) Value {
	var str, substr, replstr Value
	maxcount := -1
	if !PyArg_ParseTuple(ts, args, "OOO|n", &str, &substr, &replstr, &maxcount) {
		return NULL
	}
	testcapi_NULLABLE(&str)
	testcapi_NULLABLE(&substr)
	testcapi_NULLABLE(&replstr)
	return PyUnicode_Replace(ts, str, substr, replstr, maxcount)
}

/* Test PyUnicode_Compare() */
func testlimitedcapi_unicode_compare(ts *ThreadState, self Value, args *TupleObject) Value {
	var left, right Value
	if !PyArg_ParseTuple(ts, args, "OO", &left, &right) {
		return NULL
	}
	testcapi_NULLABLE(&left)
	testcapi_NULLABLE(&right)
	result := PyUnicode_Compare(ts, left, right)
	if result == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) == nil)
	return PyLong_FromLong(int64(result))
}

/* Test PyUnicode_CompareWithASCIIString() */
func testlimitedcapi_unicode_comparewithasciistring(ts *ThreadState, self Value, args *TupleObject) Value {
	var left Value
	var right string
	var right_len int
	if !PyArg_ParseTuple(ts, args, "O|y#", &left, &right, &right_len) {
		return NULL
	}
	testcapi_NULLABLE(&left)
	result := PyUnicode_CompareWithASCIIString(asStr(left), right)
	if result == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(result))
}

/* Test PyUnicode_EqualToUTF8() */
func testlimitedcapi_unicode_equaltoutf8(ts *ThreadState, self Value, args *TupleObject) Value {
	var left Value
	var right cstring
	var right_len int
	if !PyArg_ParseTuple(ts, args, "Oz#", &left, &right, &right_len) {
		return NULL
	}
	testcapi_NULLABLE(&left)
	result := b2i(PyUnicode_EqualToUTF8(left, testcapi_cstr(right)))
	testcapi_assert(PyErr_Occurred(ts) == nil)
	return PyLong_FromLong(int64(result))
}

/* Test PyUnicode_EqualToUTF8AndSize() */
func testlimitedcapi_unicode_equaltoutf8andsize(ts *ThreadState, self Value, args *TupleObject) Value {
	var left Value
	var right cstring
	var right_len int
	size := -100
	if !PyArg_ParseTuple(ts, args, "Oz#|n", &left, &right, &right_len, &size) {
		return NULL
	}
	testcapi_NULLABLE(&left)
	if size == -100 {
		size = right_len
	}
	result := PyUnicode_EqualToUTF8AndSize(left, right, size)
	testcapi_assert(PyErr_Occurred(ts) == nil)
	return PyLong_FromLong(int64(result))
}

/* Test PyUnicode_RichCompare() */
func testlimitedcapi_unicode_richcompare(ts *ThreadState, self Value, args *TupleObject) Value {
	var left, right Value
	var op int
	if !PyArg_ParseTuple(ts, args, "OOi", &left, &right, &op) {
		return NULL
	}
	testcapi_NULLABLE(&left)
	testcapi_NULLABLE(&right)
	return PyUnicode_RichCompare(ts, left, right, op)
}

/* Test PyUnicode_Format() */
func testlimitedcapi_unicode_format(ts *ThreadState, self Value, args *TupleObject) Value {
	var format, fargs Value
	if !PyArg_ParseTuple(ts, args, "OO", &format, &fargs) {
		return NULL
	}
	testcapi_NULLABLE(&format)
	testcapi_NULLABLE(&fargs)
	return PyUnicode_Format(ts, format, fargs)
}

/* Test PyUnicode_Contains() */
func testlimitedcapi_unicode_contains(ts *ThreadState, self Value, args *TupleObject) Value {
	var container, element Value
	if !PyArg_ParseTuple(ts, args, "OO", &container, &element) {
		return NULL
	}
	testcapi_NULLABLE(&container)
	testcapi_NULLABLE(&element)
	return testcapi_RETURN_INT(ts, PyUnicode_Contains(ts, container, element))
}

/* Test PyUnicode_IsIdentifier() */
func testlimitedcapi_unicode_isidentifier(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return testcapi_RETURN_INT(ts, b2i(PyUnicode_IsIdentifier(asStr(arg))))
}

func testlimitedcapi_check_raised_systemerror(ts *ThreadState, result Value, msg string) bool {
	if !result.IsNULL() {
		// no exception
		PyErr_Format(ts, PyExc_AssertionError,
			"SystemError not raised: %s",
			msg)
		return false
	}
	if PyErr_ExceptionMatches(ts, PyExc_SystemError) {
		// expected exception
		PyErr_Clear(ts)
		return true
	}
	// unexpected exception
	return false
}

func testlimitedcapi_test_string_from_format(ts *ThreadState, self Value) Value {
	unicode := PyUnicode_FromString("None")

	// CHECK_FORMAT_2, CHECK_FORMAT_1 and CHECK_FORMAT_0: a NULL expected is
	// for a SystemError.
	for _, c := range []struct {
		format     string
		expected   cstring
		arg1, arg2 any
	}{
		// Unrecognized
		{"%u %? %u", cstring{}, 1, 2},

		// "%%" (options are rejected)
		{"%%", cstr("%"), 0, 0},
		{"%0%", cstring{}, 0, 0},
		{"%00%", cstring{}, 0, 0},
		{"%2%", cstring{}, 0, 0},
		{"%02%", cstring{}, 0, 0},
		{"%.0%", cstring{}, 0, 0},
		{"%.2%", cstring{}, 0, 0},

		// "%c"
		{"%c", cstr("c"), 'c', 0},
		{"%0c", cstr("c"), 'c', 0},
		{"%00c", cstr("c"), 'c', 0},
		{"%2c", cstring{}, 'c', 0},
		{"%02c", cstring{}, 'c', 0},
		{"%.0c", cstring{}, 'c', 0},
		{"%.2c", cstring{}, 'c', 0},

		// Integers
		{"%d", cstr("123"), int32(123), 0},
		{"%i", cstr("123"), int32(123), 0},
		{"%u", cstr("123"), uint32(123), 0},
		{"%x", cstr("7b"), uint32(123), 0},
		{"%X", cstr("7B"), uint32(123), 0},
		{"%o", cstr("173"), uint32(123), 0},
		{"%ld", cstr("123"), int64(123), 0},
		{"%li", cstr("123"), int64(123), 0},
		{"%lu", cstr("123"), uint64(123), 0},
		{"%lx", cstr("7b"), uint64(123), 0},
		{"%lX", cstr("7B"), uint64(123), 0},
		{"%lo", cstr("173"), uint64(123), 0},
		{"%lld", cstr("123"), int64(123), 0},
		{"%lli", cstr("123"), int64(123), 0},
		{"%llu", cstr("123"), uint64(123), 0},
		{"%llx", cstr("7b"), uint64(123), 0},
		{"%llX", cstr("7B"), uint64(123), 0},
		{"%llo", cstr("173"), uint64(123), 0},
		{"%zd", cstr("123"), int(123), 0},
		{"%zi", cstr("123"), int(123), 0},
		{"%zu", cstr("123"), uint(123), 0},
		{"%zx", cstr("7b"), uint(123), 0},
		{"%zX", cstr("7B"), uint(123), 0},
		{"%zo", cstr("173"), uint(123), 0},
		{"%td", cstr("123"), int(123), 0},
		{"%ti", cstr("123"), int(123), 0},
		{"%tu", cstr("123"), int(123), 0},
		{"%tx", cstr("7b"), int(123), 0},
		{"%tX", cstr("7B"), int(123), 0},
		{"%to", cstr("173"), int(123), 0},
		{"%jd", cstr("123"), int64(123), 0},
		{"%ji", cstr("123"), int64(123), 0},
		{"%ju", cstr("123"), uint64(123), 0},
		{"%jx", cstr("7b"), uint64(123), 0},
		{"%jX", cstr("7B"), uint64(123), 0},
		{"%jo", cstr("173"), uint64(123), 0},

		{"%d", cstr("-123"), int32(-123), 0},
		{"%i", cstr("-123"), int32(-123), 0},
		{"%ld", cstr("-123"), int64(-123), 0},
		{"%li", cstr("-123"), int64(-123), 0},
		{"%lld", cstr("-123"), int64(-123), 0},
		{"%lli", cstr("-123"), int64(-123), 0},
		{"%zd", cstr("-123"), int(-123), 0},
		{"%zi", cstr("-123"), int(-123), 0},
		{"%td", cstr("-123"), int(-123), 0},
		{"%ti", cstr("-123"), int(-123), 0},
		{"%jd", cstr("-123"), int64(-123), 0},
		{"%ji", cstr("-123"), int64(-123), 0},

		// Integers: width < length
		{"%1d", cstr("123"), int32(123), 0},
		{"%1i", cstr("123"), int32(123), 0},
		{"%1u", cstr("123"), uint32(123), 0},
		{"%1ld", cstr("123"), int64(123), 0},
		{"%1li", cstr("123"), int64(123), 0},
		{"%1lu", cstr("123"), uint64(123), 0},
		{"%1lld", cstr("123"), int64(123), 0},
		{"%1lli", cstr("123"), int64(123), 0},
		{"%1llu", cstr("123"), uint64(123), 0},
		{"%1zd", cstr("123"), int(123), 0},
		{"%1zi", cstr("123"), int(123), 0},
		{"%1zu", cstr("123"), uint(123), 0},
		{"%1x", cstr("7b"), int32(123), 0},

		{"%1d", cstr("-123"), int32(-123), 0},
		{"%1i", cstr("-123"), int32(-123), 0},
		{"%1ld", cstr("-123"), int64(-123), 0},
		{"%1li", cstr("-123"), int64(-123), 0},
		{"%1lld", cstr("-123"), int64(-123), 0},
		{"%1lli", cstr("-123"), int64(-123), 0},
		{"%1zd", cstr("-123"), int(-123), 0},
		{"%1zi", cstr("-123"), int(-123), 0},

		// Integers: width > length
		{"%5d", cstr("  123"), int32(123), 0},
		{"%5i", cstr("  123"), int32(123), 0},
		{"%5u", cstr("  123"), uint32(123), 0},
		{"%5ld", cstr("  123"), int64(123), 0},
		{"%5li", cstr("  123"), int64(123), 0},
		{"%5lu", cstr("  123"), uint64(123), 0},
		{"%5lld", cstr("  123"), int64(123), 0},
		{"%5lli", cstr("  123"), int64(123), 0},
		{"%5llu", cstr("  123"), uint64(123), 0},
		{"%5zd", cstr("  123"), int(123), 0},
		{"%5zi", cstr("  123"), int(123), 0},
		{"%5zu", cstr("  123"), uint(123), 0},
		{"%5x", cstr("   7b"), int32(123), 0},

		{"%5d", cstr(" -123"), int32(-123), 0},
		{"%5i", cstr(" -123"), int32(-123), 0},
		{"%5ld", cstr(" -123"), int64(-123), 0},
		{"%5li", cstr(" -123"), int64(-123), 0},
		{"%5lld", cstr(" -123"), int64(-123), 0},
		{"%5lli", cstr(" -123"), int64(-123), 0},
		{"%5zd", cstr(" -123"), int(-123), 0},
		{"%5zi", cstr(" -123"), int(-123), 0},

		// Integers: width > length, 0-flag
		{"%05d", cstr("00123"), int32(123), 0},
		{"%05i", cstr("00123"), int32(123), 0},
		{"%05u", cstr("00123"), uint32(123), 0},
		{"%05ld", cstr("00123"), int64(123), 0},
		{"%05li", cstr("00123"), int64(123), 0},
		{"%05lu", cstr("00123"), uint64(123), 0},
		{"%05lld", cstr("00123"), int64(123), 0},
		{"%05lli", cstr("00123"), int64(123), 0},
		{"%05llu", cstr("00123"), uint64(123), 0},
		{"%05zd", cstr("00123"), int(123), 0},
		{"%05zi", cstr("00123"), int(123), 0},
		{"%05zu", cstr("00123"), uint(123), 0},
		{"%05x", cstr("0007b"), int32(123), 0},

		{"%05d", cstr("-0123"), int32(-123), 0},
		{"%05i", cstr("-0123"), int32(-123), 0},
		{"%05ld", cstr("-0123"), int64(-123), 0},
		{"%05li", cstr("-0123"), int64(-123), 0},
		{"%05lld", cstr("-0123"), int64(-123), 0},
		{"%05lli", cstr("-0123"), int64(-123), 0},
		{"%05zd", cstr("-0123"), int(-123), 0},
		{"%05zi", cstr("-0123"), int(-123), 0},

		// Integers: precision < length
		{"%.1d", cstr("123"), int32(123), 0},
		{"%.1i", cstr("123"), int32(123), 0},
		{"%.1u", cstr("123"), uint32(123), 0},
		{"%.1ld", cstr("123"), int64(123), 0},
		{"%.1li", cstr("123"), int64(123), 0},
		{"%.1lu", cstr("123"), uint64(123), 0},
		{"%.1lld", cstr("123"), int64(123), 0},
		{"%.1lli", cstr("123"), int64(123), 0},
		{"%.1llu", cstr("123"), uint64(123), 0},
		{"%.1zd", cstr("123"), int(123), 0},
		{"%.1zi", cstr("123"), int(123), 0},
		{"%.1zu", cstr("123"), uint(123), 0},
		{"%.1x", cstr("7b"), int32(123), 0},

		{"%.1d", cstr("-123"), int32(-123), 0},
		{"%.1i", cstr("-123"), int32(-123), 0},
		{"%.1ld", cstr("-123"), int64(-123), 0},
		{"%.1li", cstr("-123"), int64(-123), 0},
		{"%.1lld", cstr("-123"), int64(-123), 0},
		{"%.1lli", cstr("-123"), int64(-123), 0},
		{"%.1zd", cstr("-123"), int(-123), 0},
		{"%.1zi", cstr("-123"), int(-123), 0},

		// Integers: precision > length
		{"%.5d", cstr("00123"), int32(123), 0},
		{"%.5i", cstr("00123"), int32(123), 0},
		{"%.5u", cstr("00123"), uint32(123), 0},
		{"%.5ld", cstr("00123"), int64(123), 0},
		{"%.5li", cstr("00123"), int64(123), 0},
		{"%.5lu", cstr("00123"), uint64(123), 0},
		{"%.5lld", cstr("00123"), int64(123), 0},
		{"%.5lli", cstr("00123"), int64(123), 0},
		{"%.5llu", cstr("00123"), uint64(123), 0},
		{"%.5zd", cstr("00123"), int(123), 0},
		{"%.5zi", cstr("00123"), int(123), 0},
		{"%.5zu", cstr("00123"), uint(123), 0},
		{"%.5x", cstr("0007b"), int32(123), 0},

		{"%.5d", cstr("-00123"), int32(-123), 0},
		{"%.5i", cstr("-00123"), int32(-123), 0},
		{"%.5ld", cstr("-00123"), int64(-123), 0},
		{"%.5li", cstr("-00123"), int64(-123), 0},
		{"%.5lld", cstr("-00123"), int64(-123), 0},
		{"%.5lli", cstr("-00123"), int64(-123), 0},
		{"%.5zd", cstr("-00123"), int(-123), 0},
		{"%.5zi", cstr("-00123"), int(-123), 0},

		// Integers: width > precision > length
		{"%7.5d", cstr("  00123"), int32(123), 0},
		{"%7.5i", cstr("  00123"), int32(123), 0},
		{"%7.5u", cstr("  00123"), uint32(123), 0},
		{"%7.5ld", cstr("  00123"), int64(123), 0},
		{"%7.5li", cstr("  00123"), int64(123), 0},
		{"%7.5lu", cstr("  00123"), uint64(123), 0},
		{"%7.5lld", cstr("  00123"), int64(123), 0},
		{"%7.5lli", cstr("  00123"), int64(123), 0},
		{"%7.5llu", cstr("  00123"), uint64(123), 0},
		{"%7.5zd", cstr("  00123"), int(123), 0},
		{"%7.5zi", cstr("  00123"), int(123), 0},
		{"%7.5zu", cstr("  00123"), uint(123), 0},
		{"%7.5x", cstr("  0007b"), int32(123), 0},

		{"%7.5d", cstr(" -00123"), int32(-123), 0},
		{"%7.5i", cstr(" -00123"), int32(-123), 0},
		{"%7.5ld", cstr(" -00123"), int64(-123), 0},
		{"%7.5li", cstr(" -00123"), int64(-123), 0},
		{"%7.5lld", cstr(" -00123"), int64(-123), 0},
		{"%7.5lli", cstr(" -00123"), int64(-123), 0},
		{"%7.5zd", cstr(" -00123"), int(-123), 0},
		{"%7.5zi", cstr(" -00123"), int(-123), 0},

		// Integers: width > precision > length, 0-flag
		{"%07.5d", cstr("0000123"), int32(123), 0},
		{"%07.5i", cstr("0000123"), int32(123), 0},
		{"%07.5u", cstr("0000123"), uint32(123), 0},
		{"%07.5ld", cstr("0000123"), int64(123), 0},
		{"%07.5li", cstr("0000123"), int64(123), 0},
		{"%07.5lu", cstr("0000123"), uint64(123), 0},
		{"%07.5lld", cstr("0000123"), int64(123), 0},
		{"%07.5lli", cstr("0000123"), int64(123), 0},
		{"%07.5llu", cstr("0000123"), uint64(123), 0},
		{"%07.5zd", cstr("0000123"), int(123), 0},
		{"%07.5zi", cstr("0000123"), int(123), 0},
		{"%07.5zu", cstr("0000123"), uint(123), 0},
		{"%07.5x", cstr("000007b"), int32(123), 0},

		{"%07.5d", cstr("-000123"), int32(-123), 0},
		{"%07.5i", cstr("-000123"), int32(-123), 0},
		{"%07.5ld", cstr("-000123"), int64(-123), 0},
		{"%07.5li", cstr("-000123"), int64(-123), 0},
		{"%07.5lld", cstr("-000123"), int64(-123), 0},
		{"%07.5lli", cstr("-000123"), int64(-123), 0},
		{"%07.5zd", cstr("-000123"), int(-123), 0},
		{"%07.5zi", cstr("-000123"), int(-123), 0},

		// Integers: precision > width > length
		{"%5.7d", cstr("0000123"), int32(123), 0},
		{"%5.7i", cstr("0000123"), int32(123), 0},
		{"%5.7u", cstr("0000123"), uint32(123), 0},
		{"%5.7ld", cstr("0000123"), int64(123), 0},
		{"%5.7li", cstr("0000123"), int64(123), 0},
		{"%5.7lu", cstr("0000123"), uint64(123), 0},
		{"%5.7lld", cstr("0000123"), int64(123), 0},
		{"%5.7lli", cstr("0000123"), int64(123), 0},
		{"%5.7llu", cstr("0000123"), uint64(123), 0},
		{"%5.7zd", cstr("0000123"), int(123), 0},
		{"%5.7zi", cstr("0000123"), int(123), 0},
		{"%5.7zu", cstr("0000123"), uint(123), 0},
		{"%5.7x", cstr("000007b"), int32(123), 0},

		{"%5.7d", cstr("-0000123"), int32(-123), 0},
		{"%5.7i", cstr("-0000123"), int32(-123), 0},
		{"%5.7ld", cstr("-0000123"), int64(-123), 0},
		{"%5.7li", cstr("-0000123"), int64(-123), 0},
		{"%5.7lld", cstr("-0000123"), int64(-123), 0},
		{"%5.7lli", cstr("-0000123"), int64(-123), 0},
		{"%5.7zd", cstr("-0000123"), int(-123), 0},
		{"%5.7zi", cstr("-0000123"), int(-123), 0},

		// Integers: precision > width > length, 0-flag
		{"%05.7d", cstr("0000123"), int32(123), 0},
		{"%05.7i", cstr("0000123"), int32(123), 0},
		{"%05.7u", cstr("0000123"), uint32(123), 0},
		{"%05.7ld", cstr("0000123"), int64(123), 0},
		{"%05.7li", cstr("0000123"), int64(123), 0},
		{"%05.7lu", cstr("0000123"), uint64(123), 0},
		{"%05.7lld", cstr("0000123"), int64(123), 0},
		{"%05.7lli", cstr("0000123"), int64(123), 0},
		{"%05.7llu", cstr("0000123"), uint64(123), 0},
		{"%05.7zd", cstr("0000123"), int(123), 0},
		{"%05.7zi", cstr("0000123"), int(123), 0},
		{"%05.7zu", cstr("0000123"), uint(123), 0},
		{"%05.7x", cstr("000007b"), int32(123), 0},

		{"%05.7d", cstr("-0000123"), int32(-123), 0},
		{"%05.7i", cstr("-0000123"), int32(-123), 0},
		{"%05.7ld", cstr("-0000123"), int64(-123), 0},
		{"%05.7li", cstr("-0000123"), int64(-123), 0},
		{"%05.7lld", cstr("-0000123"), int64(-123), 0},
		{"%05.7lli", cstr("-0000123"), int64(-123), 0},
		{"%05.7zd", cstr("-0000123"), int(-123), 0},
		{"%05.7zi", cstr("-0000123"), int(-123), 0},

		// Integers: precision = 0, arg = 0 (empty string in C)
		{"%.0d", cstr("0"), int32(0), 0},
		{"%.0i", cstr("0"), int32(0), 0},
		{"%.0u", cstr("0"), uint32(0), 0},
		{"%.0ld", cstr("0"), int64(0), 0},
		{"%.0li", cstr("0"), int64(0), 0},
		{"%.0lu", cstr("0"), uint64(0), 0},
		{"%.0lld", cstr("0"), int64(0), 0},
		{"%.0lli", cstr("0"), int64(0), 0},
		{"%.0llu", cstr("0"), uint64(0), 0},
		{"%.0zd", cstr("0"), int(0), 0},
		{"%.0zi", cstr("0"), int(0), 0},
		{"%.0zu", cstr("0"), uint(0), 0},
		{"%.0x", cstr("0"), int32(0), 0},

		// Strings
		{"%s", cstr("None"), "None", 0},
		{"%ls", cstr("None"), "None", 0},
		{"%U", cstr("None"), unicode, 0},
		{"%A", cstr("None"), Py_None, 0},
		{"%S", cstr("None"), Py_None, 0},
		{"%R", cstr("None"), Py_None, 0},
		{"%V", cstr("None"), unicode, "ignored"},
		{"%V", cstr("None"), NULL, "None"},
		{"%lV", cstr("None"), NULL, "None"},

		// Strings: width < length
		{"%1s", cstr("None"), "None", 0},
		{"%1ls", cstr("None"), "None", 0},
		{"%1U", cstr("None"), unicode, 0},
		{"%1A", cstr("None"), Py_None, 0},
		{"%1S", cstr("None"), Py_None, 0},
		{"%1R", cstr("None"), Py_None, 0},
		{"%1V", cstr("None"), unicode, "ignored"},
		{"%1V", cstr("None"), NULL, "None"},
		{"%1lV", cstr("None"), NULL, "None"},

		// Strings: width > length
		{"%5s", cstr(" None"), "None", 0},
		{"%5ls", cstr(" None"), "None", 0},
		{"%5U", cstr(" None"), unicode, 0},
		{"%5A", cstr(" None"), Py_None, 0},
		{"%5S", cstr(" None"), Py_None, 0},
		{"%5R", cstr(" None"), Py_None, 0},
		{"%5V", cstr(" None"), unicode, "ignored"},
		{"%5V", cstr(" None"), NULL, "None"},
		{"%5lV", cstr(" None"), NULL, "None"},

		// Strings: precision < length
		{"%.1s", cstr("N"), "None", 0},
		{"%.1ls", cstr("N"), "None", 0},
		{"%.1U", cstr("N"), unicode, 0},
		{"%.1A", cstr("N"), Py_None, 0},
		{"%.1S", cstr("N"), Py_None, 0},
		{"%.1R", cstr("N"), Py_None, 0},
		{"%.1V", cstr("N"), unicode, "ignored"},
		{"%.1V", cstr("N"), NULL, "None"},
		{"%.1lV", cstr("N"), NULL, "None"},

		// Strings: precision > length
		{"%.5s", cstr("None"), "None", 0},
		{"%.5ls", cstr("None"), "None", 0},
		{"%.5U", cstr("None"), unicode, 0},
		{"%.5A", cstr("None"), Py_None, 0},
		{"%.5S", cstr("None"), Py_None, 0},
		{"%.5R", cstr("None"), Py_None, 0},
		{"%.5V", cstr("None"), unicode, "ignored"},
		{"%.5V", cstr("None"), NULL, "None"},
		{"%.5lV", cstr("None"), NULL, "None"},

		// Strings: precision < length, width > length
		{"%5.1s", cstr("    N"), "None", 0},
		{"%5.1ls", cstr("    N"), "None", 0},
		{"%5.1U", cstr("    N"), unicode, 0},
		{"%5.1A", cstr("    N"), Py_None, 0},
		{"%5.1S", cstr("    N"), Py_None, 0},
		{"%5.1R", cstr("    N"), Py_None, 0},
		{"%5.1V", cstr("    N"), unicode, "ignored"},
		{"%5.1V", cstr("    N"), NULL, "None"},
		{"%5.1lV", cstr("    N"), NULL, "None"},

		// Strings: width < length, precision > length
		{"%1.5s", cstr("None"), "None", 0},
		{"%1.5ls", cstr("None"), "None", 0},
		{"%1.5U", cstr("None"), unicode, 0},
		{"%1.5A", cstr("None"), Py_None, 0},
		{"%1.5S", cstr("None"), Py_None, 0},
		{"%1.5R", cstr("None"), Py_None, 0},
		{"%1.5V", cstr("None"), unicode, "ignored"},
		{"%1.5V", cstr("None"), NULL, "None"},
		{"%1.5lV", cstr("None"), NULL, "None"},
	} {
		result := PyUnicode_FromFormat(ts, c.format, c.arg1, c.arg2)
		if c.expected.isNULL() {
			if !testlimitedcapi_check_raised_systemerror(ts, result, c.format) {
				return NULL
			}
		} else if result.IsNULL() {
			return NULL
		} else if PyUnicode_CompareWithASCIIString(asStr(result), c.expected.s) != 0 {
			PyErr_Format(ts, PyExc_AssertionError,
				"test_string_from_format: failed at \"%s\" "+
					"expected \"%s\" got \"%s\"",
				c.format, c.expected.s, PyUnicode_AsUTF8(asStr(result)))
			return NULL
		}
	}

	return Py_None
}

/* Test PyUnicode_Equal() */
func testlimitedcapi_unicode_equal(ts *ThreadState, self Value, args *TupleObject) Value {
	var str1, str2 Value
	if !PyArg_ParseTuple(ts, args, "OO", &str1, &str2) {
		return NULL
	}
	testcapi_NULLABLE(&str1)
	testcapi_NULLABLE(&str2)
	return testcapi_RETURN_INT(ts, PyUnicode_Equal(ts, str1, str2))
}

/* Test PyUnicode_Check() */
func testlimitedcapi_unicode_check(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyLong_FromLong(int64(b2i(PyUnicode_Check(arg))))
}

/* Test PyUnicode_CheckExact() */
func testlimitedcapi_unicode_checkexact(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyLong_FromLong(int64(b2i(PyUnicode_CheckExact(arg))))
}

var testlimitedcapi_unicode_methods = []PyMethodDef{
	{MlName: "codec_incrementalencoder", MlMeth: methVarargs(testlimitedcapi_codec_incrementalencoder), MlFlags: METH_VARARGS},
	{MlName: "codec_incrementaldecoder", MlMeth: methVarargs(testlimitedcapi_codec_incrementaldecoder), MlFlags: METH_VARARGS},
	{MlName: "test_unicode_compare_with_ascii", MlMeth: methNoargs(testlimitedcapi_test_unicode_compare_with_ascii), MlFlags: METH_NOARGS},
	{MlName: "test_string_from_format", MlMeth: methNoargs(testlimitedcapi_test_string_from_format), MlFlags: METH_NOARGS},
	{MlName: "test_widechar", MlMeth: methNoargs(testlimitedcapi_test_widechar), MlFlags: METH_NOARGS},
	{MlName: "unicode_writechar", MlMeth: methVarargs(testlimitedcapi_unicode_writechar), MlFlags: METH_VARARGS},
	{MlName: "unicode_resize", MlMeth: methVarargs(testlimitedcapi_unicode_resize), MlFlags: METH_VARARGS},
	{MlName: "unicode_resize_null", MlMeth: methVarargs(testlimitedcapi_unicode_resize_null), MlFlags: METH_VARARGS},
	{MlName: "unicode_append", MlMeth: methVarargs(testlimitedcapi_unicode_append), MlFlags: METH_VARARGS},
	{MlName: "unicode_appendanddel", MlMeth: methVarargs(testlimitedcapi_unicode_appendanddel), MlFlags: METH_VARARGS},
	{MlName: "unicode_fromstringandsize", MlMeth: methVarargs(testlimitedcapi_unicode_fromstringandsize), MlFlags: METH_VARARGS},
	{MlName: "unicode_fromstring", MlMeth: methO(testlimitedcapi_unicode_fromstring), MlFlags: METH_O},
	{MlName: "unicode_substring", MlMeth: methVarargs(testlimitedcapi_unicode_substring), MlFlags: METH_VARARGS},
	{MlName: "unicode_getlength", MlMeth: methO(testlimitedcapi_unicode_getlength), MlFlags: METH_O},
	{MlName: "unicode_readchar", MlMeth: methVarargs(testlimitedcapi_unicode_readchar), MlFlags: METH_VARARGS},
	{MlName: "unicode_fromencodedobject", MlMeth: methVarargs(testlimitedcapi_unicode_fromencodedobject), MlFlags: METH_VARARGS},
	{MlName: "unicode_fromobject", MlMeth: methO(testlimitedcapi_unicode_fromobject), MlFlags: METH_O},
	{MlName: "unicode_interninplace", MlMeth: methO(testlimitedcapi_unicode_interninplace), MlFlags: METH_O},
	{MlName: "unicode_internfromstring", MlMeth: methO(testlimitedcapi_unicode_internfromstring), MlFlags: METH_O},
	{MlName: "unicode_fromwidechar", MlMeth: methVarargs(testlimitedcapi_unicode_fromwidechar), MlFlags: METH_VARARGS},
	{MlName: "unicode_aswidechar", MlMeth: methVarargs(testlimitedcapi_unicode_aswidechar), MlFlags: METH_VARARGS},
	{MlName: "unicode_aswidechar_null", MlMeth: methVarargs(testlimitedcapi_unicode_aswidechar_null), MlFlags: METH_VARARGS},
	{MlName: "unicode_aswidecharstring", MlMeth: methVarargs(testlimitedcapi_unicode_aswidecharstring), MlFlags: METH_VARARGS},
	{MlName: "unicode_aswidecharstring_null", MlMeth: methVarargs(testlimitedcapi_unicode_aswidecharstring_null), MlFlags: METH_VARARGS},
	{MlName: "unicode_fromordinal", MlMeth: methVarargs(testlimitedcapi_unicode_fromordinal), MlFlags: METH_VARARGS},
	{MlName: "unicode_asutf8andsize", MlMeth: methVarargs(testlimitedcapi_unicode_asutf8andsize), MlFlags: METH_VARARGS},
	{MlName: "unicode_asutf8andsize_null", MlMeth: methVarargs(testlimitedcapi_unicode_asutf8andsize_null), MlFlags: METH_VARARGS},
	{MlName: "unicode_getdefaultencoding", MlMeth: methNoargs(testlimitedcapi_unicode_getdefaultencoding), MlFlags: METH_NOARGS},
	{MlName: "unicode_decode", MlMeth: methVarargs(testlimitedcapi_unicode_decode), MlFlags: METH_VARARGS},
	{MlName: "unicode_asencodedstring", MlMeth: methVarargs(testlimitedcapi_unicode_asencodedstring), MlFlags: METH_VARARGS},
	{MlName: "unicode_buildencodingmap", MlMeth: methO(testlimitedcapi_unicode_buildencodingmap), MlFlags: METH_O},
	{MlName: "unicode_decodeutf7", MlMeth: methVarargs(testlimitedcapi_unicode_decodeutf7), MlFlags: METH_VARARGS},
	{MlName: "unicode_decodeutf7stateful", MlMeth: methVarargs(testlimitedcapi_unicode_decodeutf7stateful), MlFlags: METH_VARARGS},
	{MlName: "unicode_decodeutf8", MlMeth: methVarargs(testlimitedcapi_unicode_decodeutf8), MlFlags: METH_VARARGS},
	{MlName: "unicode_decodeutf8stateful", MlMeth: methVarargs(testlimitedcapi_unicode_decodeutf8stateful), MlFlags: METH_VARARGS},
	{MlName: "unicode_asutf8string", MlMeth: methO(testlimitedcapi_unicode_asutf8string), MlFlags: METH_O},
	{MlName: "unicode_decodeutf16", MlMeth: methVarargs(testlimitedcapi_unicode_decodeutf16), MlFlags: METH_VARARGS},
	{MlName: "unicode_decodeutf16stateful", MlMeth: methVarargs(testlimitedcapi_unicode_decodeutf16stateful), MlFlags: METH_VARARGS},
	{MlName: "unicode_asutf16string", MlMeth: methO(testlimitedcapi_unicode_asutf16string), MlFlags: METH_O},
	{MlName: "unicode_decodeutf32", MlMeth: methVarargs(testlimitedcapi_unicode_decodeutf32), MlFlags: METH_VARARGS},
	{MlName: "unicode_decodeutf32stateful", MlMeth: methVarargs(testlimitedcapi_unicode_decodeutf32stateful), MlFlags: METH_VARARGS},
	{MlName: "unicode_asutf32string", MlMeth: methO(testlimitedcapi_unicode_asutf32string), MlFlags: METH_O},
	{MlName: "unicode_decodeunicodeescape", MlMeth: methVarargs(testlimitedcapi_unicode_decodeunicodeescape), MlFlags: METH_VARARGS},
	{MlName: "unicode_asunicodeescapestring", MlMeth: methO(testlimitedcapi_unicode_asunicodeescapestring), MlFlags: METH_O},
	{MlName: "unicode_decoderawunicodeescape", MlMeth: methVarargs(testlimitedcapi_unicode_decoderawunicodeescape), MlFlags: METH_VARARGS},
	{MlName: "unicode_asrawunicodeescapestring", MlMeth: methO(testlimitedcapi_unicode_asrawunicodeescapestring), MlFlags: METH_O},
	{MlName: "unicode_decodelatin1", MlMeth: methVarargs(testlimitedcapi_unicode_decodelatin1), MlFlags: METH_VARARGS},
	{MlName: "unicode_aslatin1string", MlMeth: methO(testlimitedcapi_unicode_aslatin1string), MlFlags: METH_O},
	{MlName: "unicode_decodeascii", MlMeth: methVarargs(testlimitedcapi_unicode_decodeascii), MlFlags: METH_VARARGS},
	{MlName: "unicode_asasciistring", MlMeth: methO(testlimitedcapi_unicode_asasciistring), MlFlags: METH_O},
	{MlName: "unicode_decodecharmap", MlMeth: methVarargs(testlimitedcapi_unicode_decodecharmap), MlFlags: METH_VARARGS},
	{MlName: "unicode_ascharmapstring", MlMeth: methVarargs(testlimitedcapi_unicode_ascharmapstring), MlFlags: METH_VARARGS},
	{MlName: "unicode_decodelocaleandsize", MlMeth: methVarargs(testlimitedcapi_unicode_decodelocaleandsize), MlFlags: METH_VARARGS},
	{MlName: "unicode_decodelocale", MlMeth: methVarargs(testlimitedcapi_unicode_decodelocale), MlFlags: METH_VARARGS},
	{MlName: "unicode_encodelocale", MlMeth: methVarargs(testlimitedcapi_unicode_encodelocale), MlFlags: METH_VARARGS},
	{MlName: "unicode_decodefsdefault", MlMeth: methVarargs(testlimitedcapi_unicode_decodefsdefault), MlFlags: METH_VARARGS},
	{MlName: "unicode_decodefsdefaultandsize", MlMeth: methVarargs(testlimitedcapi_unicode_decodefsdefaultandsize), MlFlags: METH_VARARGS},
	{MlName: "unicode_encodefsdefault", MlMeth: methO(testlimitedcapi_unicode_encodefsdefault), MlFlags: METH_O},
	{MlName: "unicode_concat", MlMeth: methVarargs(testlimitedcapi_unicode_concat), MlFlags: METH_VARARGS},
	{MlName: "unicode_splitlines", MlMeth: methVarargs(testlimitedcapi_unicode_splitlines), MlFlags: METH_VARARGS},
	{MlName: "unicode_split", MlMeth: methVarargs(testlimitedcapi_unicode_split), MlFlags: METH_VARARGS},
	{MlName: "unicode_rsplit", MlMeth: methVarargs(testlimitedcapi_unicode_rsplit), MlFlags: METH_VARARGS},
	{MlName: "unicode_partition", MlMeth: methVarargs(testlimitedcapi_unicode_partition), MlFlags: METH_VARARGS},
	{MlName: "unicode_rpartition", MlMeth: methVarargs(testlimitedcapi_unicode_rpartition), MlFlags: METH_VARARGS},
	{MlName: "unicode_translate", MlMeth: methVarargs(testlimitedcapi_unicode_translate), MlFlags: METH_VARARGS},
	{MlName: "unicode_join", MlMeth: methVarargs(testlimitedcapi_unicode_join), MlFlags: METH_VARARGS},
	{MlName: "unicode_count", MlMeth: methVarargs(testlimitedcapi_unicode_count), MlFlags: METH_VARARGS},
	{MlName: "unicode_tailmatch", MlMeth: methVarargs(testlimitedcapi_unicode_tailmatch), MlFlags: METH_VARARGS},
	{MlName: "unicode_find", MlMeth: methVarargs(testlimitedcapi_unicode_find), MlFlags: METH_VARARGS},
	{MlName: "unicode_findchar", MlMeth: methVarargs(testlimitedcapi_unicode_findchar), MlFlags: METH_VARARGS},
	{MlName: "unicode_replace", MlMeth: methVarargs(testlimitedcapi_unicode_replace), MlFlags: METH_VARARGS},
	{MlName: "unicode_compare", MlMeth: methVarargs(testlimitedcapi_unicode_compare), MlFlags: METH_VARARGS},
	{MlName: "unicode_comparewithasciistring", MlMeth: methVarargs(testlimitedcapi_unicode_comparewithasciistring), MlFlags: METH_VARARGS},
	{MlName: "unicode_equaltoutf8", MlMeth: methVarargs(testlimitedcapi_unicode_equaltoutf8), MlFlags: METH_VARARGS},
	{MlName: "unicode_equaltoutf8andsize", MlMeth: methVarargs(testlimitedcapi_unicode_equaltoutf8andsize), MlFlags: METH_VARARGS},
	{MlName: "unicode_richcompare", MlMeth: methVarargs(testlimitedcapi_unicode_richcompare), MlFlags: METH_VARARGS},
	{MlName: "unicode_format", MlMeth: methVarargs(testlimitedcapi_unicode_format), MlFlags: METH_VARARGS},
	{MlName: "unicode_contains", MlMeth: methVarargs(testlimitedcapi_unicode_contains), MlFlags: METH_VARARGS},
	{MlName: "unicode_isidentifier", MlMeth: methO(testlimitedcapi_unicode_isidentifier), MlFlags: METH_O},
	{MlName: "unicode_equal", MlMeth: methVarargs(testlimitedcapi_unicode_equal), MlFlags: METH_VARARGS},
	{MlName: "unicode_check", MlMeth: methO(testlimitedcapi_unicode_check), MlFlags: METH_O},
	{MlName: "unicode_checkexact", MlMeth: methO(testlimitedcapi_unicode_checkexact), MlFlags: METH_O},
}

func init() { testlimitedcapi_module.add(testlimitedcapi_unicode_methods, nil) }
