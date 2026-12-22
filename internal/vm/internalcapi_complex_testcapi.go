//go:build testcapi

// Translates Modules/_testinternalcapi/complex.c of CPython 3.15.3.
//
// orochi: C's errno is a result of the functions that can set it.

package vm

// testinternalcapi_cr_func2 is _PY_CR_FUNC2 of the C file.
func testinternalcapi_cr_func2(fn func(a Py_complex, b float64) (Py_complex, int)) func(ts *ThreadState, self Value, args *TupleObject) Value {
	return func(ts *ThreadState, self Value, args *TupleObject) Value {
		var a Py_complex
		var b float64

		if !PyArg_ParseTuple(ts, args, "Dd", &a, &b) {
			return NULL
		}

		res, errno := fn(a, b)
		return PyTuple_Pack(PyComplex_FromCComplex(res), PyLong_FromLong(int64(errno)))
	}
}

// testinternalcapi_rc_func2 is _PY_RC_FUNC2 of the C file.
func testinternalcapi_rc_func2(fn func(a float64, b Py_complex) (Py_complex, int)) func(ts *ThreadState, self Value, args *TupleObject) Value {
	return func(ts *ThreadState, self Value, args *TupleObject) Value {
		var b Py_complex
		var a float64

		if !PyArg_ParseTuple(ts, args, "dD", &a, &b) {
			return NULL
		}

		res, errno := fn(a, b)
		return PyTuple_Pack(PyComplex_FromCComplex(res), PyLong_FromLong(int64(errno)))
	}
}

func init() {
	testinternalcapi_module.add([]PyMethodDef{
		{MlName: "_py_cr_sum", MlMeth: methVarargs(testinternalcapi_cr_func2(func(a Py_complex, b float64) (Py_complex, int) {
			return _Py_cr_sum(a, b), 0
		})), MlFlags: METH_VARARGS},
		{MlName: "_py_cr_diff", MlMeth: methVarargs(testinternalcapi_cr_func2(func(a Py_complex, b float64) (Py_complex, int) {
			return _Py_cr_diff(a, b), 0
		})), MlFlags: METH_VARARGS},
		{MlName: "_py_rc_diff", MlMeth: methVarargs(testinternalcapi_rc_func2(func(a float64, b Py_complex) (Py_complex, int) {
			return _Py_rc_diff(a, b), 0
		})), MlFlags: METH_VARARGS},
		{MlName: "_py_cr_prod", MlMeth: methVarargs(testinternalcapi_cr_func2(func(a Py_complex, b float64) (Py_complex, int) {
			return _Py_cr_prod(a, b), 0
		})), MlFlags: METH_VARARGS},
		{MlName: "_py_cr_quot", MlMeth: methVarargs(testinternalcapi_cr_func2(_Py_cr_quot)), MlFlags: METH_VARARGS},
		{MlName: "_py_rc_quot", MlMeth: methVarargs(testinternalcapi_rc_func2(_Py_rc_quot)), MlFlags: METH_VARARGS},
	}, nil)
}
