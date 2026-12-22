//go:build testcapi

// Translates Modules/_testlimitedcapi/vectorcall_limited.c of CPython
// 3.15.3: the tests of vectorcall in the limited API.
//
// orochi: the vectorcall function of an instance is a 1 in its memory, and
// TpCall of the types calls it (testcapi_vectorcall_slot).

package vm

func LimitedVectorCallClass_tpcall(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return PyUnicode_FromString("tp_call called")
}

func LimitedVectorCallClass_vectorcall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	return PyUnicode_FromString("vectorcall called")
}

func LimitedVectorCallClass_new(ts *ThreadState, tp *TypeObject, a *TupleObject, kw *DictObject) Value {
	self := typeAlloc(ts, tp, 0)
	if self.IsNULL() {
		return NULL
	}
	*(*uint64)(typeDataAt(self, sizeofPyObject, 8)) = 1
	return self
}

func testlimitedcapi_call_vectorcall(ts *ThreadState, module Value, callable Value) Value {
	kwnames := asTuple(PyTuple_Pack(PyUnicode_InternFromString(ts, "baz").value()))
	return PyObject_Vectorcall(ts,
		callable,
		[]Value{PyUnicode_FromString("foo"), PyUnicode_FromString("bar")},
		kwnames,
	)
}

func testlimitedcapi_call_vectorcall_method(ts *ThreadState, module Value, callable Value) Value {
	kwnames := asTuple(PyTuple_Pack(PyUnicode_InternFromString(ts, "baz").value()))
	return PyObject_VectorcallMethod(ts,
		PyUnicode_FromString("f"),
		[]Value{callable, PyUnicode_FromString("foo"), PyUnicode_FromString("bar")},
		kwnames,
	)
}

var LimitedVectorCallClass_spec = PyType_SlotSpec{
	Name:      "_testlimitedcapi.LimitedVectorCallClass",
	Basicsize: sizeofPyObject + 8,
	Flags: Py_TPFLAGS_DEFAULT |
		Py_TPFLAGS_HAVE_VECTORCALL |
		Py_TPFLAGS_BASETYPE,
	Slots: []PyType_Slot{
		{Py_tp_new, LimitedVectorCallClass_new},
		{Py_tp_call, testcapi_vectorcall_slot(LimitedVectorCallClass_vectorcall, LimitedVectorCallClass_tpcall)},
		{Py_tp_members, []PyMemberDef{
			PyMember_Def("__vectorcalloffset__", Py_T_PYSSIZET, sizeofPyObject, Py_READONLY, ""),
		}},
		{0, nil},
	},
}

func LimitedRelativeVectorCallClass_new(ts *ThreadState, tp *TypeObject, a *TupleObject, kw *DictObject) Value {
	self := typeAlloc(ts, tp, 0)
	if self.IsNULL() {
		return NULL
	}
	data := PyObject_GetTypeData(self, tp)
	*(*uint64)(data) = 1
	return self
}

var LimitedRelativeVectorCallClass_spec = PyType_SlotSpec{
	Name:      "_testlimitedcapi.LimitedRelativeVectorCallClass",
	Basicsize: -8,
	Flags: Py_TPFLAGS_DEFAULT |
		Py_TPFLAGS_HAVE_VECTORCALL,
	Slots: []PyType_Slot{
		{Py_tp_new, LimitedRelativeVectorCallClass_new},
		{Py_tp_call, testcapi_vectorcall_slot(LimitedVectorCallClass_vectorcall, LimitedVectorCallClass_tpcall)},
		{Py_tp_members, []PyMemberDef{
			PyMember_Def("__vectorcalloffset__", Py_T_PYSSIZET, 0, Py_READONLY|Py_RELATIVE_OFFSET, ""),
		}},
		{0, nil},
	},
}

func testlimitedcapi_init_vectorcall_limited(ts *ThreadState, m Value) int {
	for _, spec := range []*PyType_SlotSpec{&LimitedVectorCallClass_spec, &LimitedRelativeVectorCallClass_spec} {
		typ := PyType_FromModuleAndSlotSpec(ts, m, spec, NULL)
		if typ.IsNULL() || PyModule_AddType(ts, m, asType(typ)) < 0 {
			return -1
		}
	}
	return 0
}

var testlimitedcapi_vectorcall_limited_methods = []PyMethodDef{
	{MlName: "call_vectorcall", MlMeth: methO(testlimitedcapi_call_vectorcall), MlFlags: METH_O,
		MlDoc: "call_vectorcall($module, callable, /)\n--\n\n"},
	{MlName: "call_vectorcall_method", MlMeth: methO(testlimitedcapi_call_vectorcall_method), MlFlags: METH_O,
		MlDoc: "call_vectorcall_method($module, callable, /)\n--\n\n"},
}

func init() {
	testlimitedcapi_module.add(testlimitedcapi_vectorcall_limited_methods, testlimitedcapi_init_vectorcall_limited)
}
