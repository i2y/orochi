//go:build testcapi

// Translates Modules/_testcapi/bytes.c of CPython 3.15.3, with the
// PyBytesWriter API of Objects/bytesobject.c, which only it uses here.
//
// orochi: bytesobject.go builds its results with the writer of CPython 3.14
// (_PyBytesWriter), so the public PyBytesWriter is translated in this file. Its
// buffers are those of orochi's bytes and bytearray, and PyBytesWriter_Format
// writes what PyBytes_FromFormatV makes. A pointer into the buffer is the offset
// of its byte. There is no freelist of writers, and nothing checks the
// consistency of a writer (byteswriter_check_consistency, which debug builds
// have).
//
// orochi: bytes_resize gives the reference count that sys.getrefcount gives for
// the object, less the reference of the argument: orochi counts none.

package vm

/* Test _PyBytes_Resize() */
func testcapi_bytes_resize(ts *ThreadState, module Value, args *TupleObject, kwargs *DictObject) Value {
	kwlist := []string{"obj", "newsize", "new", "compute_hash"}
	var obj Value
	var newsize int
	var new int
	compute_hash := 0

	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs,
		"Onp|p", kwlist,
		&obj, &newsize, &new, &compute_hash) {
		return NULL
	}

	testcapi_NULLABLE(&obj)
	if new != 0 {
		newobj := PyBytes_FromStringAndSizeNULL(ts, PyBytes_GET_SIZE(obj))
		if newobj.IsNULL() {
			return NULL
		}
		copy(bytesData(newobj), PyBytes_AS_STRING(obj))
		obj = newobj
	}

	if compute_hash != 0 {
		if PyObject_Hash(ts, obj) == -1 {
			return NULL
		}
	}

	old_obj := obj
	if _PyBytes_Resize(ts, &obj, newsize) < 0 {
		return NULL
	}

	refcnt := sys_getrefcount_impl(ts, NULL, obj) - 1
	return PyTuple_Pack(obj, PyLong_FromSsize_t(refcnt), PyBool_FromLong(!Is(obj, old_obj)))
}

/* Test PyBytes_Join() */
func testcapi_bytes_join(ts *ThreadState, module Value, args *TupleObject) Value {
	var sep, iterable Value
	if !PyArg_ParseTuple(ts, args, "OO", &sep, &iterable) {
		return NULL
	}
	testcapi_NULLABLE(&sep)
	testcapi_NULLABLE(&iterable)
	return PyBytes_Join(ts, sep, iterable)
}

// --- PyBytesWriter API -----------------------------------------------------

// PyBytesWriter is struct PyBytesWriter (Include/internal/pycore_bytesobject.h).
type PyBytesWriter struct {
	small_buffer  [256]byte
	obj           Value
	size          int
	use_bytearray bool
	overallocate  bool
}

func byteswriter_data(writer *PyBytesWriter) []byte {
	if writer.obj.IsNULL() {
		return writer.small_buffer[:]
	} else if writer.use_bytearray {
		return PyByteArray_AS_STRING(writer.obj)
	} else {
		return bytesData(writer.obj)
	}
}

func byteswriter_allocated(writer *PyBytesWriter) int {
	if writer.obj.IsNULL() {
		return len(writer.small_buffer)
	} else if writer.use_bytearray {
		return PyByteArray_GET_SIZE(writer.obj)
	} else {
		return PyBytes_GET_SIZE(writer.obj)
	}
}

func byteswriter_resize(ts *ThreadState, writer *PyBytesWriter, size int, resize bool) int {
	old_allocated := byteswriter_allocated(writer)
	if size <= old_allocated {
		// Do not shrink the buffer before PyBytesWriter_FinishWithSize()
		return 0
	}

	if resize && writer.overallocate {
		if size <= maxSsize-size/OVERALLOCATE_FACTOR {
			size += size / OVERALLOCATE_FACTOR
		}
	}

	if !writer.obj.IsNULL() {
		if writer.use_bytearray {
			if PyByteArray_Resize(ts, writer.obj, size) != 0 {
				return -1
			}
		} else {
			// Can raise MemoryError or OverflowError
			// orochi: _PyBytes_ResizeKeepOnError, which leaves the
			// object of the writer as it is on error.
			obj := writer.obj
			if _PyBytes_Resize(ts, &obj, size) != 0 {
				return -1
			}
			writer.obj = obj
		}
	} else {
		var obj Value
		if writer.use_bytearray {
			obj = PyByteArray_FromStringAndSize(ts, nil, size)
		} else {
			obj = PyBytes_FromStringAndSizeNULL(ts, size)
		}
		if obj.IsNULL() {
			return -1
		}
		writer.obj = obj
		if resize {
			copy(byteswriter_data(writer), writer.small_buffer[:])
		}
	}
	return 0
}

func byteswriter_create(ts *ThreadState, size int, use_bytearray bool) *PyBytesWriter {
	if size < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "size must be >= 0")
		return nil
	}

	writer := &PyBytesWriter{use_bytearray: use_bytearray, overallocate: !use_bytearray}

	if size >= 1 {
		if byteswriter_resize(ts, writer, size, false) < 0 {
			return nil
		}
		writer.size = size
	}
	return writer
}

func PyBytesWriter_Create(ts *ThreadState, size int) *PyBytesWriter {
	return byteswriter_create(ts, size, false)
}

func _PyBytesWriter_CreateByteArray(ts *ThreadState, size int) *PyBytesWriter {
	return byteswriter_create(ts, size, true)
}

func PyBytesWriter_FinishWithSize(ts *ThreadState, writer *PyBytesWriter, size int) Value {
	// Check for negative size here to raise ValueError in all cases, rather
	// than having a different exception depending on the code path. For
	// example, _PyBytes_Resize() raises SystemError on negative size.
	if size < 0 {
		PyErr_Format(ts, PyExc_ValueError, "size must be positive")
		return NULL
	}

	if size > writer.size {
		PyErr_SetString(ts, PyExc_ValueError, "size larger than allocated size")
		return NULL
	}

	var result Value
	if size == 0 && !writer.use_bytearray {
		result = bytes_get_empty()
	} else if !writer.obj.IsNULL() {
		if writer.use_bytearray {
			if size != PyByteArray_GET_SIZE(writer.obj) {
				if PyByteArray_Resize(ts, writer.obj, size) != 0 {
					return NULL
				}
			}
		} else {
			if size != PyBytes_GET_SIZE(writer.obj) {
				if _PyBytes_Resize(ts, &writer.obj, size) != 0 {
					return NULL
				}
			}
		}
		result = writer.obj
		writer.obj = NULL
	} else if writer.use_bytearray {
		result = PyByteArray_FromStringAndSize(ts, writer.small_buffer[:], size)
	} else {
		result = bytesCopy(writer.small_buffer[:size])
	}
	return result
}

func PyBytesWriter_Finish(ts *ThreadState, writer *PyBytesWriter) Value {
	return PyBytesWriter_FinishWithSize(ts, writer, writer.size)
}

func PyBytesWriter_FinishWithPointer(ts *ThreadState, writer *PyBytesWriter, buf int) Value {
	return PyBytesWriter_FinishWithSize(ts, writer, buf)
}

func PyBytesWriter_GetData(writer *PyBytesWriter) []byte { return byteswriter_data(writer) }

func PyBytesWriter_GetSize(writer *PyBytesWriter) int { return writer.size }

func PyBytesWriter_Resize(ts *ThreadState, writer *PyBytesWriter, size int) int {
	if size < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "size must be >= 0")
		return -1
	}
	if writer.size < size {
		if byteswriter_resize(ts, writer, size, true) < 0 {
			return -1
		}
	} else {
		// The buffer is already large enough. Never shrink the buffer.
	}
	writer.size = size
	return 0
}

func PyBytesWriter_Grow(ts *ThreadState, writer *PyBytesWriter, grow int) int {
	if grow == 0 {
		// Nothing to do
		return 0
	}

	if grow >= 0 {
		if grow > maxSsize-writer.size {
			PyErr_NoMemory(ts)
			return -1
		}
	} else {
		if writer.size+grow < 0 {
			PyErr_SetString(ts, PyExc_ValueError, "invalid size")
			return -1
		}
	}
	size := writer.size + grow

	if byteswriter_resize(ts, writer, size, true) < 0 {
		return -1
	}
	writer.size = size
	return 0
}

// PyBytesWriter_GrowAndUpdatePointer returns -1 for C's NULL.
func PyBytesWriter_GrowAndUpdatePointer(ts *ThreadState, writer *PyBytesWriter, size int, buf int) int {
	if PyBytesWriter_Grow(ts, writer, size) < 0 {
		return -1
	}
	return buf
}

func PyBytesWriter_WriteBytes(ts *ThreadState, writer *PyBytesWriter, bytes string, size int) int {
	if size < 0 {
		size = strlen(bytes)
	}

	pos := writer.size
	if PyBytesWriter_Grow(ts, writer, size) < 0 {
		return -1
	}
	copy(byteswriter_data(writer)[pos:], testcapi_chars(bytes, size))
	return 0
}

func PyBytesWriter_Format(ts *ThreadState, writer *PyBytesWriter, format string, vargs ...any) int {
	v := PyBytes_FromFormatV(ts, format, vargs)
	if v.IsNULL() {
		return -1
	}
	return PyBytesWriter_WriteBytes(ts, writer, PyBytes_AS_STRING(v), PyBytes_GET_SIZE(v))
}

// --- PyBytesWriter type ---------------------------------------------------

type testcapi_BytesWriterObject struct {
	Object
	writer *PyBytesWriter
}

var testcapi_byteswriter_layout = layoutOf[testcapi_BytesWriterObject](0)

func testcapi_byteswriter_init(ts *ThreadState, self_raw Value, args *TupleObject, kwargs *DictObject) int {
	if kwargs != nil && PyDict_GET_SIZE(kwargs) != 0 {
		PyErr_Format(ts, PyExc_TypeError,
			"PyBytesWriter() takes exactly no keyword arguments")
		return -1
	}

	var size int
	use_bytearray := 0
	if !PyArg_ParseTuple(ts, args, "n|i", &size, &use_bytearray) {
		return -1
	}

	self := cast[testcapi_BytesWriterObject](self_raw.O)

	if use_bytearray != 0 {
		self.writer = _PyBytesWriter_CreateByteArray(ts, size)
	} else {
		self.writer = PyBytesWriter_Create(ts, size)
	}
	if self.writer == nil {
		return -1
	}

	return 0
}

// testcapi_byteswriter_check is writer_check: it returns the writer of the
// object, or nil with an exception set.
func testcapi_byteswriter_check(ts *ThreadState, self_raw Value) *testcapi_BytesWriterObject {
	self := cast[testcapi_BytesWriterObject](self_raw.O)
	if self.writer == nil {
		PyErr_SetString(ts, PyExc_ValueError, "operation on finished writer")
		return nil
	}
	return self
}

func testcapi_byteswriter_write(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_byteswriter_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var pos, size int
	var str string
	if !PyArg_ParseTuple(ts, args, "ny#", &pos, &str, &size) {
		return NULL
	}

	if pos < 0 || (pos+size) > PyBytesWriter_GetSize(self.writer) {
		PyErr_SetString(ts, PyExc_ValueError, "invalid position or size")
		return NULL
	}

	copy(PyBytesWriter_GetData(self.writer)[pos:], str)

	return Py_None
}

func testcapi_byteswriter_write_bytes(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_byteswriter_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var bytes string
	var unused_size, size int
	if !PyArg_ParseTuple(ts, args, "y#n", &bytes, &unused_size, &size) {
		return NULL
	}

	if PyBytesWriter_WriteBytes(ts, self.writer, bytes, size) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_byteswriter_format_i(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_byteswriter_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var format string
	var value int
	if !PyArg_ParseTuple(ts, args, "yi", &format, &value) {
		return NULL
	}

	if PyBytesWriter_Format(ts, self.writer, format, value) < 0 {
		return NULL
	}
	return Py_None
}

// PyBytesWriter_Resize
func testcapi_byteswriter_format_s(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_byteswriter_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var format, str string
	if !PyArg_ParseTuple(ts, args, "yy", &format, &str) {
		return NULL
	}

	if PyBytesWriter_Format(ts, self.writer, format, str) < 0 {
		return NULL
	}
	return Py_None
}

// PyBytesWriter_Resize
func testcapi_byteswriter_resize_method(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_byteswriter_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var size int
	if !PyArg_ParseTuple(ts, args, "n", &size) {
		return NULL
	}

	if PyBytesWriter_Resize(ts, self.writer, size) < 0 {
		return NULL
	}
	return Py_None
}

// Test PyBytesWriter_Grow()
func testcapi_byteswriter_grow(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_byteswriter_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var size int
	if !PyArg_ParseTuple(ts, args, "n", &size) {
		return NULL
	}

	if PyBytesWriter_Grow(ts, self.writer, size) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_byteswriter_get_data(ts *ThreadState, self_raw Value) Value {
	self := testcapi_byteswriter_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	data := PyBytesWriter_GetData(self.writer)
	size := PyBytesWriter_GetSize(self.writer)
	return bytesCopy(data[:size])
}

func testcapi_byteswriter_get_size(ts *ThreadState, self_raw Value) Value {
	self := testcapi_byteswriter_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	size := PyBytesWriter_GetSize(self.writer)
	return PyLong_FromSsize_t(size)
}

func testcapi_byteswriter_finish(ts *ThreadState, self_raw Value) Value {
	self := testcapi_byteswriter_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	str := PyBytesWriter_Finish(ts, self.writer)
	self.writer = nil
	return str
}

func testcapi_byteswriter_finish_with_size(ts *ThreadState, self_raw Value, args *TupleObject) Value {
	self := testcapi_byteswriter_check(ts, self_raw)
	if self == nil {
		return NULL
	}

	var size int
	if !PyArg_ParseTuple(ts, args, "n", &size) {
		return NULL
	}

	str := PyBytesWriter_FinishWithSize(ts, self.writer, size)
	self.writer = nil
	return str
}

var testcapi_byteswriter_type_methods = []PyMethodDef{
	{MlName: "write", MlMeth: methVarargs(testcapi_byteswriter_write), MlFlags: METH_VARARGS},
	{MlName: "write_bytes", MlMeth: methVarargs(testcapi_byteswriter_write_bytes), MlFlags: METH_VARARGS},
	{MlName: "format_i", MlMeth: methVarargs(testcapi_byteswriter_format_i), MlFlags: METH_VARARGS},
	{MlName: "format_s", MlMeth: methVarargs(testcapi_byteswriter_format_s), MlFlags: METH_VARARGS},
	{MlName: "resize", MlMeth: methVarargs(testcapi_byteswriter_resize_method), MlFlags: METH_VARARGS},
	{MlName: "grow", MlMeth: methVarargs(testcapi_byteswriter_grow), MlFlags: METH_VARARGS},
	{MlName: "get_data", MlMeth: methNoargs(testcapi_byteswriter_get_data), MlFlags: METH_NOARGS},
	{MlName: "get_size", MlMeth: methNoargs(testcapi_byteswriter_get_size), MlFlags: METH_NOARGS},
	{MlName: "finish", MlMeth: methNoargs(testcapi_byteswriter_finish), MlFlags: METH_NOARGS},
	{MlName: "finish_with_size", MlMeth: methVarargs(testcapi_byteswriter_finish_with_size), MlFlags: METH_VARARGS},
}

func testcapi_byteswriter_abc(ts *ThreadState, module Value) Value {
	writer := PyBytesWriter_Create(ts, 3)
	if writer == nil {
		return NULL
	}

	copy(PyBytesWriter_GetData(writer), "abc")

	return PyBytesWriter_Finish(ts, writer)
}

func testcapi_byteswriter_resize(ts *ThreadState, module Value) Value {
	// Allocate 10 bytes
	writer := PyBytesWriter_Create(ts, 10)
	if writer == nil {
		return NULL
	}
	buf := 0

	// Write some bytes
	buf += copy(PyBytesWriter_GetData(writer)[buf:], "Hello ")

	// Allocate 10 more bytes
	buf = PyBytesWriter_GrowAndUpdatePointer(ts, writer, 10, buf)
	if buf < 0 {
		return NULL
	}

	// Write more bytes
	buf += copy(PyBytesWriter_GetData(writer)[buf:], "World")

	// Truncate to the exact size and create a bytes object
	return PyBytesWriter_FinishWithPointer(ts, writer, buf)
}

func testcapi_byteswriter_highlevel(ts *ThreadState, module Value) Value {
	writer := PyBytesWriter_Create(ts, 0)
	if writer == nil {
		return NULL
	}
	if PyBytesWriter_WriteBytes(ts, writer, "Hello", -1) < 0 {
		return NULL
	}
	if PyBytesWriter_Format(ts, writer, " %s!", "World") < 0 {
		return NULL
	}
	return PyBytesWriter_Finish(ts, writer)
}

func testcapi_pybyteswriter_small_buffer_size() int {
	return len(PyBytesWriter{}.small_buffer)
}

// Test the "Pointer" API of PyBytesWriter
func testcapi_test_byteswriter_ptr(ts *ThreadState, module Value) Value {
	// Test PyBytesWriter_FinishWithPointer(): create the string "abc"
	writer := PyBytesWriter_Create(ts, 3)
	if writer == nil {
		return NULL
	}
	str := copy(PyBytesWriter_GetData(writer), "abc")
	result := PyBytesWriter_FinishWithPointer(ts, writer, str)
	if result.IsNULL() {
		return NULL
	}
	testcapi_assert(PyBytes_AS_STRING(result) == "abc")

	// Test PyBytesWriter_GrowAndUpdatePointer().
	// Start by using the small buffer, and then resize to use a bytes object.
	writer = PyBytesWriter_Create(ts, 0)
	if writer == nil {
		return NULL
	}

	str = PyBytesWriter_GrowAndUpdatePointer(ts, writer, 100, 0)
	if str < 0 {
		return NULL
	}
	for range 100 {
		PyBytesWriter_GetData(writer)[str] = 'x'
		str++
	}

	// make sure that the test switchs to a bytes object
	testcapi_assert((100 + 200) > testcapi_pybyteswriter_small_buffer_size())
	old_str := &PyBytesWriter_GetData(writer)[str]
	str = PyBytesWriter_GrowAndUpdatePointer(ts, writer, 200, str)
	if str < 0 {
		return NULL
	}
	// make sure that we moved from the small buffer to a bytes object
	testcapi_assert(&PyBytesWriter_GetData(writer)[str] != old_str)
	for range 200 {
		PyBytesWriter_GetData(writer)[str] = 'y'
		str++
	}

	result = PyBytesWriter_FinishWithPointer(ts, writer, str)
	if result.IsNULL() {
		return NULL
	}
	testcapi_assert(PyBytes_GET_SIZE(result) == 300)
	for i, c := range []byte(PyBytes_AS_STRING(result)) {
		testcapi_assert(i < 100 && c == 'x' || i >= 100 && c == 'y')
	}

	// Check that PyBytesWriter_FinishWithPointer() rejects pointer
	// after the buffer end (create a string larger than the allocated size)
	writer = PyBytesWriter_Create(ts, 3)
	if writer == nil {
		return NULL
	}
	copy(PyBytesWriter_GetData(writer), "abc")
	str = 4 // off-by-one bug on purpose
	result = PyBytesWriter_FinishWithPointer(ts, writer, str)
	testcapi_assert(result.IsNULL())
	testcapi_assert(PyErr_ExceptionMatches(ts, PyExc_ValueError))
	PyErr_Clear(ts)

	// Check that PyBytesWriter_FinishWithPointer() rejects pointer
	// before the buffer start (negative size)
	writer = PyBytesWriter_Create(ts, 3)
	if writer == nil {
		return NULL
	}
	str = -1 // bug on purpose: go before the buffer start
	result = PyBytesWriter_FinishWithPointer(ts, writer, str)
	testcapi_assert(result.IsNULL())
	testcapi_assert(PyErr_ExceptionMatches(ts, PyExc_ValueError))
	PyErr_Clear(ts)

	return Py_None
}

var testcapi_bytes_methods = []PyMethodDef{
	{MlName: "bytes_resize", MlMeth: methVarargsKw(testcapi_bytes_resize), MlFlags: METH_VARARGS | METH_KEYWORDS},
	{MlName: "bytes_join", MlMeth: methVarargs(testcapi_bytes_join), MlFlags: METH_VARARGS},
	{MlName: "byteswriter_abc", MlMeth: methNoargs(testcapi_byteswriter_abc), MlFlags: METH_NOARGS},
	{MlName: "byteswriter_resize", MlMeth: methNoargs(testcapi_byteswriter_resize), MlFlags: METH_NOARGS},
	{MlName: "byteswriter_highlevel", MlMeth: methNoargs(testcapi_byteswriter_highlevel), MlFlags: METH_NOARGS},
	{MlName: "test_byteswriter_ptr", MlMeth: methNoargs(testcapi_test_byteswriter_ptr), MlFlags: METH_NOARGS},
}

// testcapi_init_bytes is _PyTestCapi_Init_Bytes.
func testcapi_init_bytes(ts *ThreadState, m Value) int {
	writer_type := testcapi_type_from_spec(ts, "_testcapi.PyBytesWriter", 24, testcapi_byteswriter_layout,
		func(t *TypeObject) {
			t.TpNew = PyType_GenericNew // writer_new
			t.TpInit = testcapi_byteswriter_init
			t.TpMethods = testcapi_byteswriter_type_methods
		})
	if writer_type == nil {
		return -1
	}
	if PyModule_AddType(ts, m, writer_type) < 0 {
		return -1
	}

	size := testcapi_pybyteswriter_small_buffer_size()
	return PyModule_AddIntConstant(ts, m, "PyBytesWriter_small_buffer", int64(size))
}

func init() { testcapi_module.add(testcapi_bytes_methods, testcapi_init_bytes) }
