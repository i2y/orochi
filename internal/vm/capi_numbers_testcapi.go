//go:build testcapi

// Translates Modules/_testcapi/numbers.c of CPython 3.15.3.

package vm

func init() {
	testcapi_module.add(testcapi_numbers_methods, nil)
}

func testcapi_number_check(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyNumber_Check(obj))))
}

func testcapi_number_add(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_Add(ts, o1, o2)
}

func testcapi_number_subtract(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_Subtract(ts, o1, o2)
}

func testcapi_number_multiply(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_Multiply(ts, o1, o2)
}

func testcapi_number_matrixmultiply(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_MatrixMultiply(ts, o1, o2)
}

func testcapi_number_floordivide(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_FloorDivide(ts, o1, o2)
}

func testcapi_number_truedivide(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_TrueDivide(ts, o1, o2)
}

func testcapi_number_remainder(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_Remainder(ts, o1, o2)
}

func testcapi_number_divmod(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_Divmod(ts, o1, o2)
}

func testcapi_number_power(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value
	o3 := Py_None

	if !PyArg_ParseTuple(ts, args, "OO|O", &o1, &o2, &o3) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_Power(ts, o1, o2, o3)
}

func testcapi_number_negative(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyNumber_Negative(ts, obj)
}

func testcapi_number_positive(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyNumber_Positive(ts, obj)
}

func testcapi_number_absolute(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyNumber_Absolute(ts, obj)
}

func testcapi_number_invert(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyNumber_Invert(ts, obj)
}

func testcapi_number_lshift(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_Lshift(ts, o1, o2)
}

func testcapi_number_rshift(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_Rshift(ts, o1, o2)
}

func testcapi_number_and(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_And(ts, o1, o2)
}

func testcapi_number_xor(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_Xor(ts, o1, o2)
}

func testcapi_number_or(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_Or(ts, o1, o2)
}

func testcapi_number_inplaceadd(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlaceAdd(ts, o1, o2)
}

func testcapi_number_inplacesubtract(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlaceSubtract(ts, o1, o2)
}

func testcapi_number_inplacemultiply(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlaceMultiply(ts, o1, o2)
}

func testcapi_number_inplacematrixmultiply(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlaceMatrixMultiply(ts, o1, o2)
}

func testcapi_number_inplacefloordivide(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlaceFloorDivide(ts, o1, o2)
}

func testcapi_number_inplacetruedivide(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlaceTrueDivide(ts, o1, o2)
}

func testcapi_number_inplaceremainder(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlaceRemainder(ts, o1, o2)
}

func testcapi_number_inplacepower(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value
	o3 := Py_None

	if !PyArg_ParseTuple(ts, args, "OO|O", &o1, &o2, &o3) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlacePower(ts, o1, o2, o3)
}

func testcapi_number_inplacelshift(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlaceLshift(ts, o1, o2)
}

func testcapi_number_inplacershift(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlaceRshift(ts, o1, o2)
}

func testcapi_number_inplaceand(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlaceAnd(ts, o1, o2)
}

func testcapi_number_inplacexor(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlaceXor(ts, o1, o2)
}

func testcapi_number_inplaceor(ts *ThreadState, module Value, args *TupleObject) Value {
	var o1, o2 Value

	if !PyArg_ParseTuple(ts, args, "OO", &o1, &o2) {
		return NULL
	}

	testcapi_NULLABLE(&o1)
	testcapi_NULLABLE(&o2)
	return PyNumber_InPlaceOr(ts, o1, o2)
}

func testcapi_number_long(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyNumber_Long(ts, obj)
}

func testcapi_number_float(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyNumber_Float(ts, obj)
}

func testcapi_number_index(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyNumber_Index(ts, obj)
}

func testcapi_number_tobase(ts *ThreadState, module Value, args *TupleObject) Value {
	var n Value
	var base int

	if !PyArg_ParseTuple(ts, args, "Oi", &n, &base) {
		return NULL
	}

	testcapi_NULLABLE(&n)
	return PyNumber_ToBase(ts, n, base)
}

func testcapi_number_asssizet(ts *ThreadState, module Value, args *TupleObject) Value {
	var o, exc Value
	var ret int

	if !PyArg_ParseTuple(ts, args, "OO", &o, &exc) {
		return NULL
	}

	testcapi_NULLABLE(&o)
	testcapi_NULLABLE(&exc)
	var err *TypeObject
	if !exc.IsNULL() {
		err = asType(exc)
	}
	ret = PyNumber_AsSsize_t(ts, o, err)

	if ret == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	return PyLong_FromSsize_t(ret)
}

var testcapi_numbers_methods = []PyMethodDef{
	{MlName: "number_check", MlMeth: methO(testcapi_number_check), MlFlags: METH_O},
	{MlName: "number_add", MlMeth: methVarargs(testcapi_number_add), MlFlags: METH_VARARGS},
	{MlName: "number_subtract", MlMeth: methVarargs(testcapi_number_subtract), MlFlags: METH_VARARGS},
	{MlName: "number_multiply", MlMeth: methVarargs(testcapi_number_multiply), MlFlags: METH_VARARGS},
	{MlName: "number_matrixmultiply", MlMeth: methVarargs(testcapi_number_matrixmultiply), MlFlags: METH_VARARGS},
	{MlName: "number_floordivide", MlMeth: methVarargs(testcapi_number_floordivide), MlFlags: METH_VARARGS},
	{MlName: "number_truedivide", MlMeth: methVarargs(testcapi_number_truedivide), MlFlags: METH_VARARGS},
	{MlName: "number_remainder", MlMeth: methVarargs(testcapi_number_remainder), MlFlags: METH_VARARGS},
	{MlName: "number_divmod", MlMeth: methVarargs(testcapi_number_divmod), MlFlags: METH_VARARGS},
	{MlName: "number_power", MlMeth: methVarargs(testcapi_number_power), MlFlags: METH_VARARGS},
	{MlName: "number_negative", MlMeth: methO(testcapi_number_negative), MlFlags: METH_O},
	{MlName: "number_positive", MlMeth: methO(testcapi_number_positive), MlFlags: METH_O},
	{MlName: "number_absolute", MlMeth: methO(testcapi_number_absolute), MlFlags: METH_O},
	{MlName: "number_invert", MlMeth: methO(testcapi_number_invert), MlFlags: METH_O},
	{MlName: "number_lshift", MlMeth: methVarargs(testcapi_number_lshift), MlFlags: METH_VARARGS},
	{MlName: "number_rshift", MlMeth: methVarargs(testcapi_number_rshift), MlFlags: METH_VARARGS},
	{MlName: "number_and", MlMeth: methVarargs(testcapi_number_and), MlFlags: METH_VARARGS},
	{MlName: "number_xor", MlMeth: methVarargs(testcapi_number_xor), MlFlags: METH_VARARGS},
	{MlName: "number_or", MlMeth: methVarargs(testcapi_number_or), MlFlags: METH_VARARGS},
	{MlName: "number_inplaceadd", MlMeth: methVarargs(testcapi_number_inplaceadd), MlFlags: METH_VARARGS},
	{MlName: "number_inplacesubtract", MlMeth: methVarargs(testcapi_number_inplacesubtract), MlFlags: METH_VARARGS},
	{MlName: "number_inplacemultiply", MlMeth: methVarargs(testcapi_number_inplacemultiply), MlFlags: METH_VARARGS},
	{MlName: "number_inplacematrixmultiply", MlMeth: methVarargs(testcapi_number_inplacematrixmultiply), MlFlags: METH_VARARGS},
	{MlName: "number_inplacefloordivide", MlMeth: methVarargs(testcapi_number_inplacefloordivide), MlFlags: METH_VARARGS},
	{MlName: "number_inplacetruedivide", MlMeth: methVarargs(testcapi_number_inplacetruedivide), MlFlags: METH_VARARGS},
	{MlName: "number_inplaceremainder", MlMeth: methVarargs(testcapi_number_inplaceremainder), MlFlags: METH_VARARGS},
	{MlName: "number_inplacepower", MlMeth: methVarargs(testcapi_number_inplacepower), MlFlags: METH_VARARGS},
	{MlName: "number_inplacelshift", MlMeth: methVarargs(testcapi_number_inplacelshift), MlFlags: METH_VARARGS},
	{MlName: "number_inplacershift", MlMeth: methVarargs(testcapi_number_inplacershift), MlFlags: METH_VARARGS},
	{MlName: "number_inplaceand", MlMeth: methVarargs(testcapi_number_inplaceand), MlFlags: METH_VARARGS},
	{MlName: "number_inplacexor", MlMeth: methVarargs(testcapi_number_inplacexor), MlFlags: METH_VARARGS},
	{MlName: "number_inplaceor", MlMeth: methVarargs(testcapi_number_inplaceor), MlFlags: METH_VARARGS},
	{MlName: "number_long", MlMeth: methO(testcapi_number_long), MlFlags: METH_O},
	{MlName: "number_float", MlMeth: methO(testcapi_number_float), MlFlags: METH_O},
	{MlName: "number_index", MlMeth: methO(testcapi_number_index), MlFlags: METH_O},
	{MlName: "number_tobase", MlMeth: methVarargs(testcapi_number_tobase), MlFlags: METH_VARARGS},
	{MlName: "number_asssizet", MlMeth: methVarargs(testcapi_number_asssizet), MlFlags: METH_VARARGS},
}
