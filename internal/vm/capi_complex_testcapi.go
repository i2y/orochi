//go:build testcapi

// Translates Modules/_testcapi/complex.c of CPython 3.15.3.

package vm

func init() {
	testcapi_module.add(testcapi_complex_methods, nil)
}

func testcapi_complex_fromccomplex(ts *ThreadState, module Value, obj Value) Value {
	var complex Py_complex

	if !PyArg_Parse(ts, obj, "D", &complex) {
		return NULL
	}

	return PyComplex_FromCComplex(complex)
}

func testcapi_complex_asccomplex(ts *ThreadState, module Value, obj Value) Value {
	var complex Py_complex

	testcapi_NULLABLE(&obj)
	complex = PyComplex_AsCComplex(ts, obj)

	if complex.real == -1. && PyErr_Occurred(ts) != nil {
		return NULL
	}

	return PyComplex_FromCComplex(complex)
}

func testcapi__py_c_neg(ts *ThreadState, module Value, num Value) Value {
	var complex Py_complex

	complex = PyComplex_AsCComplex(ts, num)
	if complex.real == -1. && PyErr_Occurred(ts) != nil {
		return NULL
	}

	return PyComplex_FromCComplex(_Py_c_neg(complex))
}

// testcapi__PY_C_FUNC2 is the body of the functions that the macro
// _PY_C_FUNC2 defines. orochi: errno is the second result of the functions
// that set it.
func testcapi__PY_C_FUNC2(ts *ThreadState, args *TupleObject, f func(a, b Py_complex) (Py_complex, int)) Value {
	var a, b Py_complex

	if !PyArg_ParseTuple(ts, args, "DD", &a, &b) {
		return NULL
	}

	res, errno := f(a, b)
	return PyTuple_Pack(PyComplex_FromCComplex(res), PyLong_FromLong(int64(errno)))
}

func testcapi__py_c_sum(ts *ThreadState, module Value, args *TupleObject) Value {
	return testcapi__PY_C_FUNC2(ts, args, func(a, b Py_complex) (Py_complex, int) {
		return _Py_c_sum(a, b), 0
	})
}

func testcapi__py_c_diff(ts *ThreadState, module Value, args *TupleObject) Value {
	return testcapi__PY_C_FUNC2(ts, args, func(a, b Py_complex) (Py_complex, int) {
		return _Py_c_diff(a, b), 0
	})
}

func testcapi__py_c_prod(ts *ThreadState, module Value, args *TupleObject) Value {
	return testcapi__PY_C_FUNC2(ts, args, func(a, b Py_complex) (Py_complex, int) {
		return _Py_c_prod(a, b), 0
	})
}

func testcapi__py_c_quot(ts *ThreadState, module Value, args *TupleObject) Value {
	return testcapi__PY_C_FUNC2(ts, args, _Py_c_quot)
}

func testcapi__py_c_pow(ts *ThreadState, module Value, args *TupleObject) Value {
	return testcapi__PY_C_FUNC2(ts, args, _Py_c_pow)
}

func testcapi__py_c_abs(ts *ThreadState, module Value, obj Value) Value {
	var complex Py_complex

	testcapi_NULLABLE(&obj)
	complex = PyComplex_AsCComplex(ts, obj)

	if complex.real == -1. && PyErr_Occurred(ts) != nil {
		return NULL
	}

	res, errno := _Py_c_abs(complex)
	return PyTuple_Pack(PyFloat_FromDouble(res), PyLong_FromLong(int64(errno)))
}

var testcapi_complex_methods = []PyMethodDef{
	{MlName: "complex_fromccomplex", MlMeth: methO(testcapi_complex_fromccomplex), MlFlags: METH_O},
	{MlName: "complex_asccomplex", MlMeth: methO(testcapi_complex_asccomplex), MlFlags: METH_O},
	{MlName: "_py_c_sum", MlMeth: methVarargs(testcapi__py_c_sum), MlFlags: METH_VARARGS},
	{MlName: "_py_c_diff", MlMeth: methVarargs(testcapi__py_c_diff), MlFlags: METH_VARARGS},
	{MlName: "_py_c_neg", MlMeth: methO(testcapi__py_c_neg), MlFlags: METH_O},
	{MlName: "_py_c_prod", MlMeth: methVarargs(testcapi__py_c_prod), MlFlags: METH_VARARGS},
	{MlName: "_py_c_quot", MlMeth: methVarargs(testcapi__py_c_quot), MlFlags: METH_VARARGS},
	{MlName: "_py_c_pow", MlMeth: methVarargs(testcapi__py_c_pow), MlFlags: METH_VARARGS},
	{MlName: "_py_c_abs", MlMeth: methO(testcapi__py_c_abs), MlFlags: METH_O},
}
