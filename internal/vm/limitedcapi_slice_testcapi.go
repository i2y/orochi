//go:build testcapi

// Translates Modules/_testlimitedcapi/slice.c of CPython 3.15.3.
//
// orochi: PySlice_GetIndices has no caller in orochi, and PySlice_GetIndicesEx
// is the function, not the macro: PySlice_GetIndices and the macro are here.
// Py_BuildValue is PyTuple_Pack.

package vm

func init() {
	testlimitedcapi_module.add(testlimitedcapi_slice_methods, nil)
}

// Need limited C API 3.6.1 for PySlice_Unpack() and PySlice_AdjustIndices()
// and for PySlice_GetIndicesEx() implemented as a macro.

// testlimitedcapi_Py_SIZE is Py_SIZE for a list too, which orochi's Py_SIZE
// leaves out, as a list does not hold its items in the object.
func testlimitedcapi_Py_SIZE(seq Value) int {
	if PyList_Check(seq) {
		return PyList_GET_SIZE(asList(seq))
	}
	return Py_SIZE(seq)
}

// testlimitedcapi_PySlice_GetIndicesEx is the macro PySlice_GetIndicesEx of
// Include/sliceobject.h. orochi: length is a function, as the macro
// evaluates it after PySlice_Unpack.
func testlimitedcapi_PySlice_GetIndicesEx(ts *ThreadState, slice Value, length func() int, start, stop, step, slicelen *int) int {
	if PySlice_Unpack(ts, slice, start, stop, step) < 0 {
		*slicelen = 0
		return -1
	}
	*slicelen = PySlice_AdjustIndices(length(), start, stop, *step)
	return 0
}

// testlimitedcapi_PySlice_GetIndices is PySlice_GetIndices of
// Objects/sliceobject.c.
func testlimitedcapi_PySlice_GetIndices(ts *ThreadState, _r Value, length int, start, stop, step *int) int {
	r := asSlice(_r)
	/* XXX support long ints */
	if Is(r.step, Py_None) {
		*step = 1
	} else {
		if !PyLong_Check(r.step) {
			return -1
		}
		*step = PyLong_AsSsize_t(ts, r.step)
	}
	if Is(r.start, Py_None) {
		if *step < 0 {
			*start = length - 1
		} else {
			*start = 0
		}
	} else {
		if !PyLong_Check(r.start) {
			return -1
		}
		*start = PyLong_AsSsize_t(ts, r.start)
		if *start < 0 {
			*start += length
		}
	}
	if Is(r.stop, Py_None) {
		if *step < 0 {
			*stop = -1
		} else {
			*stop = length
		}
	} else {
		if !PyLong_Check(r.stop) {
			return -1
		}
		*stop = PyLong_AsSsize_t(ts, r.stop)
		if *stop < 0 {
			*stop += length
		}
	}
	if *stop > length {
		return -1
	}
	if *start >= length {
		return -1
	}
	if *step == 0 {
		return -1
	}
	return 0
}

func testlimitedcapi_slice_check(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PySlice_Check(obj))))
}

func testlimitedcapi_slice_new(ts *ThreadState, module Value, args *TupleObject) Value {
	var start, stop, step Value

	if !PyArg_ParseTuple(ts, args, "OOO", &start, &stop, &step) {
		return NULL
	}
	testcapi_NULLABLE(&start)
	testcapi_NULLABLE(&stop)
	testcapi_NULLABLE(&step)
	return PySlice_New(start, stop, step)
}

/* Returns the (start, stop, step) triple on success.  If PySlice_GetIndices()
 * fails without setting an exception, returns None. */
func testlimitedcapi_slice_getindices(ts *ThreadState, module Value, args *TupleObject) Value {
	var slice Value
	var length int
	start := testcapi_UNINITIALIZED_SIZE
	stop := testcapi_UNINITIALIZED_SIZE
	step := testcapi_UNINITIALIZED_SIZE

	if !PyArg_ParseTuple(ts, args, "On", &slice, &length) {
		return NULL
	}
	testcapi_NULLABLE(&slice)
	if testlimitedcapi_PySlice_GetIndices(ts, slice, length, &start, &stop, &step) < 0 {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return Py_None
	}
	testcapi_assert(PyErr_Occurred(ts) == nil)
	testcapi_assert(start != testcapi_UNINITIALIZED_SIZE)
	testcapi_assert(stop != testcapi_UNINITIALIZED_SIZE)
	testcapi_assert(step != testcapi_UNINITIALIZED_SIZE)
	// Py_BuildValue("nnn", ...)
	return PyTuple_Pack(PyLong_FromSsize_t(start), PyLong_FromSsize_t(stop), PyLong_FromSsize_t(step))
}

/* Test PySlice_GetIndicesEx() implemented as a macro using PySlice_Unpack()
 * and PySlice_AdjustIndices(). */
func testlimitedcapi_slice_getindicesex_macro(ts *ThreadState, module Value, args *TupleObject) Value {
	var slice Value
	length := testcapi_UNINITIALIZED_SIZE
	start := testcapi_UNINITIALIZED_SIZE
	stop := testcapi_UNINITIALIZED_SIZE
	step := testcapi_UNINITIALIZED_SIZE
	slicelength := testcapi_UNINITIALIZED_SIZE

	if !PyArg_ParseTuple(ts, args, "On", &slice, &length) {
		return NULL
	}
	testcapi_NULLABLE(&slice)
	if testlimitedcapi_PySlice_GetIndicesEx(ts, slice, func() int { return length }, &start, &stop, &step, &slicelength) < 0 {
		testcapi_assert(PyErr_Occurred(ts) != nil)
		/* The macro sets the slice length to 0 on error. */
		testcapi_assert(slicelength == 0)
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) == nil)
	testcapi_assert(start != testcapi_UNINITIALIZED_SIZE)
	testcapi_assert(stop != testcapi_UNINITIALIZED_SIZE)
	testcapi_assert(step != testcapi_UNINITIALIZED_SIZE)
	testcapi_assert(slicelength != testcapi_UNINITIALIZED_SIZE)
	// Py_BuildValue("nnnn", ...)
	return PyTuple_Pack(PyLong_FromSsize_t(start), PyLong_FromSsize_t(stop), PyLong_FromSsize_t(step), PyLong_FromSsize_t(slicelength))
}

/* Same as slice_getindicesex_macro(), but the length is the size of a sequence.
 * The macro evaluates it after calling PySlice_Unpack(), which can execute
 * arbitrary Python code and resize the sequence. */
func testlimitedcapi_slice_getindicesex_seq_macro(ts *ThreadState, module Value, args *TupleObject) Value {
	var slice, seq Value
	start := testcapi_UNINITIALIZED_SIZE
	stop := testcapi_UNINITIALIZED_SIZE
	step := testcapi_UNINITIALIZED_SIZE
	slicelength := testcapi_UNINITIALIZED_SIZE

	if !PyArg_ParseTuple(ts, args, "OO", &slice, &seq) {
		return NULL
	}
	testcapi_NULLABLE(&slice)
	testcapi_NULLABLE(&seq)
	if testlimitedcapi_PySlice_GetIndicesEx(ts, slice, func() int { return testlimitedcapi_Py_SIZE(seq) }, &start, &stop, &step, &slicelength) < 0 {
		testcapi_assert(PyErr_Occurred(ts) != nil)
		testcapi_assert(slicelength == 0)
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) == nil)
	// Py_BuildValue("nnnn", ...)
	return PyTuple_Pack(PyLong_FromSsize_t(start), PyLong_FromSsize_t(stop), PyLong_FromSsize_t(step), PyLong_FromSsize_t(slicelength))
}

func testlimitedcapi_slice_unpack(ts *ThreadState, module Value, slice Value) Value {
	start := testcapi_UNINITIALIZED_SIZE
	stop := testcapi_UNINITIALIZED_SIZE
	step := testcapi_UNINITIALIZED_SIZE

	testcapi_NULLABLE(&slice)
	if PySlice_Unpack(ts, slice, &start, &stop, &step) < 0 {
		testcapi_assert(PyErr_Occurred(ts) != nil)
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) == nil)
	testcapi_assert(start != testcapi_UNINITIALIZED_SIZE)
	testcapi_assert(stop != testcapi_UNINITIALIZED_SIZE)
	testcapi_assert(step != testcapi_UNINITIALIZED_SIZE)
	// Py_BuildValue("nnn", ...)
	return PyTuple_Pack(PyLong_FromSsize_t(start), PyLong_FromSsize_t(stop), PyLong_FromSsize_t(step))
}

func testlimitedcapi_slice_adjustindices(ts *ThreadState, module Value, args *TupleObject) Value {
	var length, start, stop, step int

	if !PyArg_ParseTuple(ts, args, "nnnn", &length, &start, &stop, &step) {
		return NULL
	}
	slicelength := PySlice_AdjustIndices(length, &start, &stop, step)
	testcapi_assert(PyErr_Occurred(ts) == nil)
	// Py_BuildValue("nnn", ...)
	return PyTuple_Pack(PyLong_FromSsize_t(slicelength), PyLong_FromSsize_t(start), PyLong_FromSsize_t(stop))
}

/* Test the deprecated PySlice_GetIndicesEx() function.  It is still exported
 * for the stable ABI and used if Py_LIMITED_API is older than 3.5.4. */
func testlimitedcapi_slice_getindicesex_func(ts *ThreadState, module Value, args *TupleObject) Value {
	var slice Value
	var length int
	start := testcapi_UNINITIALIZED_SIZE
	stop := testcapi_UNINITIALIZED_SIZE
	step := testcapi_UNINITIALIZED_SIZE
	slicelength := testcapi_UNINITIALIZED_SIZE

	if !PyArg_ParseTuple(ts, args, "On", &slice, &length) {
		return NULL
	}
	testcapi_NULLABLE(&slice)
	res := PySlice_GetIndicesEx(ts, slice, length, &start, &stop, &step, &slicelength)
	if res < 0 {
		testcapi_assert(PyErr_Occurred(ts) != nil)
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) == nil)
	testcapi_assert(start != testcapi_UNINITIALIZED_SIZE)
	testcapi_assert(stop != testcapi_UNINITIALIZED_SIZE)
	testcapi_assert(step != testcapi_UNINITIALIZED_SIZE)
	testcapi_assert(slicelength != testcapi_UNINITIALIZED_SIZE)
	// Py_BuildValue("nnnn", ...)
	return PyTuple_Pack(PyLong_FromSsize_t(start), PyLong_FromSsize_t(stop), PyLong_FromSsize_t(step), PyLong_FromSsize_t(slicelength))
}

/* Same as slice_getindicesex_seq_macro(), but using the deprecated function.
 * The length is evaluated before the call. */
func testlimitedcapi_slice_getindicesex_seq_func(ts *ThreadState, module Value, args *TupleObject) Value {
	var slice, seq Value
	start := testcapi_UNINITIALIZED_SIZE
	stop := testcapi_UNINITIALIZED_SIZE
	step := testcapi_UNINITIALIZED_SIZE
	slicelength := testcapi_UNINITIALIZED_SIZE

	if !PyArg_ParseTuple(ts, args, "OO", &slice, &seq) {
		return NULL
	}
	testcapi_NULLABLE(&slice)
	testcapi_NULLABLE(&seq)
	res := PySlice_GetIndicesEx(ts, slice, testlimitedcapi_Py_SIZE(seq), &start, &stop, &step, &slicelength)
	if res < 0 {
		testcapi_assert(PyErr_Occurred(ts) != nil)
		return NULL
	}
	testcapi_assert(PyErr_Occurred(ts) == nil)
	// Py_BuildValue("nnnn", ...)
	return PyTuple_Pack(PyLong_FromSsize_t(start), PyLong_FromSsize_t(stop), PyLong_FromSsize_t(step), PyLong_FromSsize_t(slicelength))
}

var testlimitedcapi_slice_methods = []PyMethodDef{
	{MlName: "slice_check", MlMeth: methO(testlimitedcapi_slice_check), MlFlags: METH_O},
	{MlName: "slice_new", MlMeth: methVarargs(testlimitedcapi_slice_new), MlFlags: METH_VARARGS},
	{MlName: "slice_getindices", MlMeth: methVarargs(testlimitedcapi_slice_getindices), MlFlags: METH_VARARGS},
	{MlName: "slice_getindicesex_macro", MlMeth: methVarargs(testlimitedcapi_slice_getindicesex_macro), MlFlags: METH_VARARGS},
	{MlName: "slice_getindicesex_seq_macro", MlMeth: methVarargs(testlimitedcapi_slice_getindicesex_seq_macro), MlFlags: METH_VARARGS},
	{MlName: "slice_getindicesex_func", MlMeth: methVarargs(testlimitedcapi_slice_getindicesex_func), MlFlags: METH_VARARGS},
	{MlName: "slice_getindicesex_seq_func", MlMeth: methVarargs(testlimitedcapi_slice_getindicesex_seq_func), MlFlags: METH_VARARGS},
	{MlName: "slice_unpack", MlMeth: methO(testlimitedcapi_slice_unpack), MlFlags: METH_O},
	{MlName: "slice_adjustindices", MlMeth: methVarargs(testlimitedcapi_slice_adjustindices), MlFlags: METH_VARARGS},
}
