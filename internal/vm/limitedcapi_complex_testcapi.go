//go:build testcapi

// Translates Modules/_testlimitedcapi/complex.c of CPython 3.15.3.

package vm

func init() {
	testlimitedcapi_module.add(testlimitedcapi_complex_methods, nil)
}

func testlimitedcapi_complex_check(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyComplex_Check(obj))))
}

func testlimitedcapi_complex_checkexact(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyComplex_CheckExact(obj))))
}

func testlimitedcapi_complex_fromdoubles(ts *ThreadState, module Value, args *TupleObject) Value {
	var real, imag float64

	if !PyArg_ParseTuple(ts, args, "dd", &real, &imag) {
		return NULL
	}

	return PyComplex_FromDoubles(real, imag)
}

func testlimitedcapi_complex_realasdouble(ts *ThreadState, module Value, obj Value) Value {
	var real float64

	testcapi_NULLABLE(&obj)
	real = PyComplex_RealAsDouble(ts, obj)

	if real == -1. && PyErr_Occurred(ts) != nil {
		return NULL
	}

	return PyFloat_FromDouble(real)
}

func testlimitedcapi_complex_imagasdouble(ts *ThreadState, module Value, obj Value) Value {
	var imag float64

	testcapi_NULLABLE(&obj)
	imag = PyComplex_ImagAsDouble(ts, obj)

	if imag == -1. && PyErr_Occurred(ts) != nil {
		return NULL
	}

	return PyFloat_FromDouble(imag)
}

var testlimitedcapi_complex_methods = []PyMethodDef{
	{MlName: "complex_check", MlMeth: methO(testlimitedcapi_complex_check), MlFlags: METH_O},
	{MlName: "complex_checkexact", MlMeth: methO(testlimitedcapi_complex_checkexact), MlFlags: METH_O},
	{MlName: "complex_fromdoubles", MlMeth: methVarargs(testlimitedcapi_complex_fromdoubles), MlFlags: METH_VARARGS},
	{MlName: "complex_realasdouble", MlMeth: methO(testlimitedcapi_complex_realasdouble), MlFlags: METH_O},
	{MlName: "complex_imagasdouble", MlMeth: methO(testlimitedcapi_complex_imagasdouble), MlFlags: METH_O},
}
