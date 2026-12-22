//go:build testcapi

// Translates Modules/_testcapi/unicode.c of CPython 3.15.3.
//
// orochi: how this differs from CPython:
//   - Left out are:
//     unicode_equal, whose format "OnI" writes a Py_ssize_t to a PyObject *
//     and an int past its arguments (the tests use that of
//     _testlimitedcapi);
//     unicode_is_compact and unicode_is_compact_ascii, as a str has one
//     layout here;
//     test_py_identifier, for the deprecated _Py_Identifier, which orochi
//     does not have;
//     corrupt_unicode, which writes into a str that is in use: the bytes of
//     a str are a Go string, which other strings may share and which may
//     be in read-only memory.
//   - The functions of the C API that only this file and unicode.c of
//     _testlimitedcapi use are in unicodeobject_testcapi.go.
//   - The writer has no writer_dealloc: Go's collector frees it.

package vm

import "unsafe"

// Test PyUnicode_New()
func testcapi_unicode_new(ts *ThreadState, self Value, args *TupleObject) Value {
	var size int
	var maxchar uint32
	if !PyArg_ParseTuple(ts, args, "nI", &size, &maxchar) {
		return NULL
	}

	result := PyUnicode_New(ts, size, testcapi_ucs4(maxchar))
	if result == nil {
		return NULL
	}
	if size > 0 && maxchar <= 0x10ffff &&
		PyUnicode_Fill(ts, result.value(), 0, size, rune(maxchar)) < 0 {
		return NULL
	}
	return result.value()
}

func testcapi_unicode_copy(ts *ThreadState, unicode Value) Value {
	if unicode.IsNULL() {
		return NULL
	}
	if !PyUnicode_Check(unicode) {
		return unicode
	}

	s := asStr(unicode)
	copy := PyUnicode_New(ts, PyUnicode_GET_LENGTH(s),
		PyUnicode_MAX_CHAR_VALUE(s))
	if copy == nil {
		return NULL
	}
	if PyUnicode_CopyCharacters(ts, copy.value(), 0, unicode,
		0, PyUnicode_GET_LENGTH(s)) < 0 {
		return NULL
	}
	return copy.value()
}

// Test PyUnicode_Fill()
func testcapi_unicode_fill(ts *ThreadState, self Value, args *TupleObject) Value {
	var to Value
	var start, length int
	var fill_char uint32
	if !PyArg_ParseTuple(ts, args, "OnnI", &to, &start, &length, &fill_char) {
		return NULL
	}
	testcapi_NULLABLE(&to)
	to_copy := testcapi_unicode_copy(ts, to)
	if to_copy.IsNULL() && !to.IsNULL() {
		return NULL
	}

	filled := PyUnicode_Fill(ts, to_copy, start, length, testcapi_ucs4(fill_char))
	if filled == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyTuple_Pack(to_copy, PyLong_FromSsize_t(filled))
}

// Test PyUnicode_FromKindAndData()
func testcapi_unicode_fromkindanddata(ts *ThreadState, self Value, args *TupleObject) Value {
	var kind int
	var buffer cstring
	var bsize int
	size := -100
	if !PyArg_ParseTuple(ts, args, "iz#|n", &kind, &buffer, &bsize, &size) {
		return NULL
	}

	if size == -100 {
		size = bsize
	}
	if kind != 0 && size%kind != 0 {
		PyErr_SetString(ts, PyExc_AssertionError,
			"invalid size in unicode_fromkindanddata()")
		return NULL
	}
	if kind != 0 {
		size = size / kind
	} else {
		size = 0
	}
	// The checks of PyUnicode_FromKindAndData for a size and a kind that
	// orochi's callers do not pass.
	if size < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "size must be positive")
		return NULL
	}
	var data any
	switch kind {
	case PyUnicode_1BYTE_KIND, PyUnicode_2BYTE_KIND, PyUnicode_4BYTE_KIND:
		units := testcapi_wchars(buffer)[:size*kind]
		switch kind {
		case PyUnicode_1BYTE_KIND:
			data = units
		case PyUnicode_2BYTE_KIND:
			data = array_items[uint16](units)
		default:
			data = array_items[uint32](units)
		}
	}
	return PyUnicode_FromKindAndData(ts, kind, data)
}

// Test PyUnicode_AsUCS4().
// Part of the limited C API, but the test needs PyUnicode_FromKindAndData().
func testcapi_unicode_asucs4(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	var copy_null int
	var str_len int
	if !PyArg_ParseTuple(ts, args, "Onp:unicode_asucs4", &unicode, &str_len, &copy_null) {
		return NULL
	}

	testcapi_NULLABLE(&unicode)
	buf_len := str_len + 1
	// PyMem_NEW(Py_UCS4, buf_len)
	if uint(buf_len) > uint(maxSsize/4) || allocTooLarge(4*buf_len) {
		return PyErr_NoMemory(ts)
	}
	buffer := make([]uint32, max(buf_len, 1))[:buf_len]
	buffer[str_len] = 0xffff

	if PyUnicode_AsUCS4(ts, unicode, buffer, copy_null) == nil {
		return NULL
	}

	return PyUnicode_FromKindAndData(ts, PyUnicode_4BYTE_KIND, buffer)
}

// Test PyUnicode_AsUCS4Copy().
// Part of the limited C API, but the test needs PyUnicode_FromKindAndData().
func testcapi_unicode_asucs4copy(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	if !PyArg_ParseTuple(ts, args, "O", &unicode) {
		return NULL
	}

	testcapi_NULLABLE(&unicode)
	buffer := PyUnicode_AsUCS4Copy(ts, unicode)
	if buffer == nil {
		return NULL
	}
	return PyUnicode_FromKindAndData(ts, PyUnicode_4BYTE_KIND,
		buffer[:PyUnicode_GET_LENGTH(asStr(unicode))+1])
}

// Test PyUnicode_AsUTF8()
func testcapi_unicode_asutf8(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	var buflen int
	if !PyArg_ParseTuple(ts, args, "On", &unicode, &buflen) {
		return NULL
	}

	testcapi_NULLABLE(&unicode)
	s := PyUnicode_AsUTF8AndSize(ts, unicode, nil) // PyUnicode_AsUTF8(unicode)
	if s.isNULL() {
		return NULL
	}

	return testlimitedcapi_PyBytes_FromStringAndSize(ts, s, buflen)
}

// Test PyUnicode_CopyCharacters()
func testcapi_unicode_copycharacters(ts *ThreadState, self Value, args *TupleObject) Value {
	var from, to Value
	var from_start, to_start, how_many int
	if !PyArg_ParseTuple(ts, args, "UnOnn", &to, &to_start, &from, &from_start, &how_many) {
		return NULL
	}

	testcapi_NULLABLE(&from)
	to_copy := strValueOrNULL(PyUnicode_New(ts, PyUnicode_GET_LENGTH(asStr(to)),
		PyUnicode_MAX_CHAR_VALUE(asStr(to))))
	if to_copy.IsNULL() {
		return NULL
	}
	if PyUnicode_Fill(ts, to_copy, 0, PyUnicode_GET_LENGTH(asStr(to_copy)), 0) < 0 {
		return NULL
	}

	copied := PyUnicode_CopyCharacters(ts, to_copy, to_start, from,
		from_start, how_many)
	if copied == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	return PyTuple_Pack(to_copy, PyLong_FromSsize_t(copied))
}

// Test PyUnstable_Unicode_GET_CACHED_HASH()
func testcapi_unicode_GET_CACHED_HASH(ts *ThreadState, self, arg Value) Value {
	return PyLong_FromSsize_t(int(asStr(arg).hash))
}

// testcapi_PyUnicode_READ_CHAR is PyUnicode_READ_CHAR, which reads the NUL after
// the characters of a str in C, and which a Go string does not have.
func testcapi_PyUnicode_READ_CHAR(unicode Value, index int) rune {
	if index == PyUnicode_GET_LENGTH(asStr(unicode)) {
		return 0
	}
	return PyUnicode_READ_CHAR(asStr(unicode), index)
}

// Test PyUnicode_READ_CHAR()
func testcapi_unicode_read_char(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	var index int
	if !PyArg_ParseTuple(ts, args, "On", &unicode, &index) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)

	result := testcapi_PyUnicode_READ_CHAR(unicode, index)
	return PyLong_FromUnsignedLong(uint64(result))
}

// Test PyUnicode_READ() macro
func testcapi_unicode_read(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	var index int
	if !PyArg_ParseTuple(ts, args, "On", &unicode, &index) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)

	result := testcapi_PyUnicode_READ_CHAR(unicode, index)
	return PyLong_FromUnsignedLong(uint64(result))
}

// Test PyUnicode_WRITE() macro
func testcapi_unicode_write(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	var index int
	var character uint32
	if !PyArg_ParseTuple(ts, args, "OnI", &unicode, &index, &character) {
		return NULL
	}
	testcapi_NULLABLE(&unicode)

	copy := testcapi_unicode_copy(ts, unicode)
	if copy.IsNULL() {
		return NULL
	}

	kind := PyUnicode_KIND(asStr(copy))
	data := PyUnicode_DATA(asStr(copy))
	PyUnicode_WRITE(kind, data, index, rune(character))
	// Same return value than _testlimitedcapi unicode_writechar():
	// always use 0 as the function result
	return PyTuple_Pack(copy, PyLong_FromLong(0))
}

// Test PyUnicode_KIND() macro
func testcapi_unicode_kind(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyLong_FromLong(int64(PyUnicode_KIND(asStr(arg))))
}

// Test PyUnicode_MAX_CHAR_VALUE() macro
func testcapi_unicode_max_char_value(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyLong_FromUnsignedLong(uint64(PyUnicode_MAX_CHAR_VALUE(asStr(arg))))
}

// Test PyUnicode_GET_LENGTH() macro
func testcapi_unicode_getlength_macro(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return PyLong_FromSsize_t(PyUnicode_GET_LENGTH(asStr(arg)))
}

// Test PyUnicode_CHECK_INTERNED() macro
func testcapi_unicode_check_interned(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return testcapi_RETURN_UINT(ts, uint32(asStr(arg).interned))
}

// Test PyUnicode_IS_ASCII() macro
func testcapi_unicode_is_ascii(ts *ThreadState, self, arg Value) Value {
	testcapi_NULLABLE(&arg)
	return testcapi_RETURN_UINT(ts, uint32(b2i(PyUnicode_IS_ASCII(asStr(arg)))))
}

// --- PyUnicodeWriter type -------------------------------------------------

type testcapi_WriterObject struct {
	Object
	writer *PyUnicodeWriter
}

var testcapi_writer_layout = layoutOf[testcapi_WriterObject](0)

func testcapi_writer_init(ts *ThreadState, self_raw Value, args *TupleObject, kwargs *DictObject) int {
	self := cast[testcapi_WriterObject](self_raw.O)

	var size int
	if !PyArg_ParseTuple(ts, args, "n", &size) {
		return -1
	}

	if self.writer != nil {
		PyUnicodeWriter_Discard(self.writer)
	}

	self.writer = PyUnicodeWriter_Create(ts, size)
	if self.writer == nil {
		return -1
	}
	return 0
}

// testcapi_writer_check is writer_check: it returns the object, or nil with an
// exception set when its writer is finished.
func testcapi_writer_check(ts *ThreadState, self_raw Value) *testcapi_WriterObject {
	self := cast[testcapi_WriterObject](self_raw.O)
	if self.writer == nil {
		PyErr_SetString(ts, PyExc_ValueError, "operation on finished writer")
		return nil
	}
	return self
}

// testcapi_writer_chars returns the size bytes at the C string str, or those
// before its first NUL for a negative size.
func testcapi_writer_chars(str cstring, size int) string {
	if size < 0 {
		return testcapi_cstr(str) // strlen(str)
	}
	return testcapi_chars(str.s, size)
}

func testcapi_writer_write_char(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_writer_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var ch uint32
	if !PyArg_ParseTuple(ts, args, "I", &ch) {
		return NULL
	}

	if PyUnicodeWriter_WriteChar(ts, self.writer, testcapi_ucs4(ch)) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_writer_write_utf8(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_writer_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var str cstring
	var bsize, size int
	if !PyArg_ParseTuple(ts, args, "z#n", &str, &bsize, &size) {
		return NULL
	}

	if PyUnicodeWriter_WriteUTF8(ts, self.writer, testcapi_writer_chars(str, size)) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_writer_write_ascii(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_writer_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var str cstring
	var bsize, size int
	if !PyArg_ParseTuple(ts, args, "z#n", &str, &bsize, &size) {
		return NULL
	}

	if PyUnicodeWriter_WriteASCII(ts, self.writer, testcapi_writer_chars(str, size)) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_writer_write_widechar(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_writer_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var s cstring
	var bsize int
	size := -100

	if !PyArg_ParseTuple(ts, args, "z#|n", &s, &bsize, &size) {
		return NULL
	}
	if size == -100 {
		if bsize%array_SIZEOF_WCHAR_T != 0 {
			PyErr_SetString(ts, PyExc_AssertionError,
				"invalid size in writer.write_widechar()")
			return NULL
		}
		size = bsize / array_SIZEOF_WCHAR_T
	}

	if PyUnicodeWriter_WriteWideChar(ts, self.writer, testcapi_wchars(s), size) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_writer_write_ucs4(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_writer_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var s cstring
	var bsize int
	size := -100

	if !PyArg_ParseTuple(ts, args, "z#|n", &s, &bsize, &size) {
		return NULL
	}
	if size == -100 {
		if bsize%4 != 0 {
			PyErr_SetString(ts, PyExc_AssertionError,
				"invalid size in writer.write_ucs4()")
			return NULL
		}
		size = bsize / 4
	}

	if PyUnicodeWriter_WriteUCS4(ts, self.writer, array_items[uint32](testcapi_wchars(s)), size) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_writer_write_str(ts *ThreadState, self_raw, obj Value) Value {
	self := testcapi_writer_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	testcapi_NULLABLE(&obj)
	if PyUnicodeWriter_WriteStr(ts, self.writer, obj) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_writer_write_repr(ts *ThreadState, self_raw, obj Value) Value {
	self := testcapi_writer_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	testcapi_NULLABLE(&obj)
	if PyUnicodeWriter_WriteRepr(ts, self.writer, obj) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_writer_write_substring(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_writer_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var str Value
	var start, end int
	if !PyArg_ParseTuple(ts, args, "Onn", &str, &start, &end) {
		return NULL
	}
	testcapi_NULLABLE(&str)

	if PyUnicodeWriter_WriteSubstring(ts, self.writer, str, start, end) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_writer_write_latin1(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_writer_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var str cstring
	var bsize, size int
	if !PyArg_ParseTuple(ts, args, "z#n", &str, &bsize, &size) {
		return NULL
	}

	if _PyUnicodeWriter_WriteLatin1String(ts, self.writer, testcapi_writer_chars(str, size)) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_writer_decodeutf8stateful(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_writer_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var str cstring
	var bsize, length int
	var errors cstring
	use_consumed := 0
	if !PyArg_ParseTuple(ts, args, "z#nz#|p", &str, &bsize, &length, &errors, &bsize, &use_consumed) {
		return NULL
	}

	consumed := 12345
	var pconsumed *int
	if use_consumed != 0 {
		pconsumed = &consumed
	}
	if PyUnicodeWriter_DecodeUTF8Stateful(ts, self.writer, testcapi_writer_chars(str, length),
		errors, pconsumed) < 0 {
		if use_consumed != 0 {
			testcapi_assert(consumed == 0)
		}
		return NULL
	}

	if use_consumed != 0 {
		return PyLong_FromSsize_t(consumed)
	}
	return Py_None
}

func testcapi_writer_get_pointer(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_writer_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	return PyLong_FromUnsignedLong(uint64(uintptr(unsafe.Pointer(self.writer))))
}

func testcapi_writer_finish(ts *ThreadState, self_raw Value) Value {
	self := testcapi_writer_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	str := PyUnicodeWriter_Finish(ts, self.writer)
	self.writer = nil
	return str
}

var testcapi_writer_methods = []PyMethodDef{
	{MlName: "write_char", MlMeth: methVarargs(testcapi_writer_write_char), MlFlags: METH_VARARGS},
	{MlName: "write_utf8", MlMeth: methVarargs(testcapi_writer_write_utf8), MlFlags: METH_VARARGS},
	{MlName: "write_ascii", MlMeth: methVarargs(testcapi_writer_write_ascii), MlFlags: METH_VARARGS},
	{MlName: "write_widechar", MlMeth: methVarargs(testcapi_writer_write_widechar), MlFlags: METH_VARARGS},
	{MlName: "write_ucs4", MlMeth: methVarargs(testcapi_writer_write_ucs4), MlFlags: METH_VARARGS},
	{MlName: "write_str", MlMeth: methO(testcapi_writer_write_str), MlFlags: METH_O},
	{MlName: "write_repr", MlMeth: methO(testcapi_writer_write_repr), MlFlags: METH_O},
	{MlName: "write_substring", MlMeth: methVarargs(testcapi_writer_write_substring), MlFlags: METH_VARARGS},
	{MlName: "write_latin1", MlMeth: methVarargs(testcapi_writer_write_latin1), MlFlags: METH_VARARGS},
	{MlName: "decodeutf8stateful", MlMeth: methVarargs(testcapi_writer_decodeutf8stateful), MlFlags: METH_VARARGS},
	{MlName: "get_pointer", MlMeth: methVarargs(testcapi_writer_get_pointer), MlFlags: METH_VARARGS},
	{MlName: "finish", MlMeth: methNoargs(testcapi_writer_finish), MlFlags: METH_NOARGS},
}

var testcapi_unicode_methods = []PyMethodDef{
	{MlName: "unicode_new", MlMeth: methVarargs(testcapi_unicode_new), MlFlags: METH_VARARGS},
	{MlName: "unicode_fill", MlMeth: methVarargs(testcapi_unicode_fill), MlFlags: METH_VARARGS},
	{MlName: "unicode_fromkindanddata", MlMeth: methVarargs(testcapi_unicode_fromkindanddata), MlFlags: METH_VARARGS},
	{MlName: "unicode_asucs4", MlMeth: methVarargs(testcapi_unicode_asucs4), MlFlags: METH_VARARGS},
	{MlName: "unicode_asucs4copy", MlMeth: methVarargs(testcapi_unicode_asucs4copy), MlFlags: METH_VARARGS},
	{MlName: "unicode_asutf8", MlMeth: methVarargs(testcapi_unicode_asutf8), MlFlags: METH_VARARGS},
	{MlName: "unicode_copycharacters", MlMeth: methVarargs(testcapi_unicode_copycharacters), MlFlags: METH_VARARGS},
	{MlName: "unicode_GET_CACHED_HASH", MlMeth: methO(testcapi_unicode_GET_CACHED_HASH), MlFlags: METH_O},
	{MlName: "unicode_read_char", MlMeth: methVarargs(testcapi_unicode_read_char), MlFlags: METH_VARARGS},
	{MlName: "unicode_read", MlMeth: methVarargs(testcapi_unicode_read), MlFlags: METH_VARARGS},
	{MlName: "unicode_write", MlMeth: methVarargs(testcapi_unicode_write), MlFlags: METH_VARARGS},
	{MlName: "unicode_kind", MlMeth: methO(testcapi_unicode_kind), MlFlags: METH_O},
	{MlName: "unicode_max_char_value", MlMeth: methO(testcapi_unicode_max_char_value), MlFlags: METH_O},
	{MlName: "unicode_getlength_macro", MlMeth: methO(testcapi_unicode_getlength_macro), MlFlags: METH_O},
	{MlName: "unicode_check_interned", MlMeth: methO(testcapi_unicode_check_interned), MlFlags: METH_O},
	{MlName: "unicode_is_ascii", MlMeth: methO(testcapi_unicode_is_ascii), MlFlags: METH_O},
}

// testcapi_init_unicode is _PyTestCapi_Init_Unicode.
func testcapi_init_unicode(ts *ThreadState, m Value) int {
	writer_type := testcapi_type_from_spec(ts, "_testcapi.PyUnicodeWriter", 24, testcapi_writer_layout,
		func(t *TypeObject) {
			t.TpNew = PyType_GenericNew // writer_new
			t.TpInit = testcapi_writer_init
			t.TpMethods = testcapi_writer_methods
		})
	if writer_type == nil {
		return -1
	}
	if PyModule_AddType(ts, m, writer_type) < 0 {
		return -1
	}

	return 0
}

func init() { testcapi_module.add(testcapi_unicode_methods, testcapi_init_unicode) }
