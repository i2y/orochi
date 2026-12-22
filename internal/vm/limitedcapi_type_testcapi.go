//go:build testcapi

// Translates Modules/_testlimitedcapi/type.c of CPython 3.15.3: thin
// wrappers to PyType functions of the limited API.
//
// orochi: how this differs from CPython:
//   - An argument that is not a type raises SystemError (testcapi_type_arg).
//   - type_ready calls testcapimodule_PyType_Ready.
//   - GetModuleByTokenInDealloc finds its module in a finalizer, as nothing
//     calls a tp_dealloc.

package vm

// Test PyType_FromSpec() with a minimum PyType_SlotSpec
func testlimitedcapi_get_heaptype_for_name(ts *ThreadState, self Value) Value {
	return PyType_FromSpec(ts, &testcapi_HeapTypeNameType_Spec)
}

// Test PyType_GetFullyQualifiedName()
func testlimitedcapi_get_type_fullyqualname(ts *ThreadState, typ *TypeObject) Value {
	return _PyType_GetFullyQualifiedName(ts, typ, '.')
}

// Test PyType_Modified()
func testlimitedcapi_type_modified(ts *ThreadState, typ *TypeObject) Value {
	PyType_Modified(ts, typ)
	return Py_None
}

// Test PyType_Ready()
func testlimitedcapi_type_ready(ts *ThreadState, typ *TypeObject) Value {
	if testcapimodule_PyType_Ready(ts, typ) < 0 {
		return NULL
	}
	return Py_None
}

// Test PyType_Freeze()
func testlimitedcapi_type_freeze(ts *ThreadState, typ *TypeObject) Value {
	if PyType_Freeze(ts, typ) < 0 {
		return NULL
	}
	return Py_None
}

// Test PyType_ClearCache()
func testlimitedcapi_type_clearcache(ts *ThreadState, module Value) Value {
	version_tag := PyType_ClearCache(ts)
	return PyLong_FromUnsignedLong(uint64(version_tag))
}

// Test PyType_GetFlags()
func testlimitedcapi_type_getflags(ts *ThreadState, typ *TypeObject) Value {
	return PyLong_FromUnsignedLong(PyType_GetFlags(typ))
}

// Test PyType_IsSubtype()
func testlimitedcapi_type_issubtype(ts *ThreadState, module Value, args *TupleObject) Value {
	var type1, type2 Value
	if !PyArg_ParseTuple(ts, args, "O!O!",
		&PyType_Type, &type1,
		&PyType_Type, &type2) {
		return NULL
	}
	return PyLong_FromLong(int64(b2i(PyType_IsSubtype(asType(type1), asType(type2)))))
}

// Type whose tp_dealloc calls PyType_GetModuleByToken() (gh-160840)

func testlimitedcapi_getmodulebytoken_dealloc_finalize(ts *ThreadState, op Value) {
	mod := PyType_GetModuleByDef(ts, Py_TYPE(op), &testlimitedcapi_module.def)
	if mod.IsNULL() {
		PyErr_WriteUnraisable(ts, NULL)
	}
}

var testlimitedcapi_getmodulebytoken_dealloc_spec = PyType_SlotSpec{
	Name:  "_testlimitedcapi.GetModuleByTokenInDealloc",
	Flags: Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
	Slots: []PyType_Slot{
		{Py_tp_traverse, func(op Value, visit func(Value) int) int {
			return visit(typeValue(Py_TYPE(op)))
		}},
		{Py_tp_finalize, testlimitedcapi_getmodulebytoken_dealloc_finalize},
		{0, nil},
	},
}

func testlimitedcapi_init_type(ts *ThreadState, m Value) int {
	typ := PyType_FromModuleAndSlotSpec(ts,
		m, &testlimitedcapi_getmodulebytoken_dealloc_spec, NULL)
	if PyModule_Add(ts, m, "GetModuleByTokenInDealloc", typ) < 0 {
		return -1
	}

	return testcapi_add_flags(ts, m, []testcapi_flag{
		{"Py_TPFLAGS_DEFAULT", Py_TPFLAGS_DEFAULT},
		{"Py_TPFLAGS_HAVE_FINALIZE", Py_TPFLAGS_HAVE_FINALIZE},
		{"Py_TPFLAGS_HAVE_GC", Py_TPFLAGS_HAVE_GC},
		{"Py_TPFLAGS_HAVE_VERSION_TAG", Py_TPFLAGS_HAVE_VERSION_TAG},
		{"Py_TPFLAGS_HAVE_VECTORCALL", Py_TPFLAGS_HAVE_VECTORCALL},
		{"Py_TPFLAGS_DISALLOW_INSTANTIATION", Py_TPFLAGS_DISALLOW_INSTANTIATION},
		{"Py_TPFLAGS_IMMUTABLETYPE", Py_TPFLAGS_IMMUTABLETYPE},
		{"Py_TPFLAGS_HEAPTYPE", Py_TPFLAGS_HEAPTYPE},
		{"Py_TPFLAGS_BASETYPE", Py_TPFLAGS_BASETYPE},
		{"Py_TPFLAGS_READY", Py_TPFLAGS_READY},
		{"Py_TPFLAGS_READYING", Py_TPFLAGS_READYING},
		{"Py_TPFLAGS_METHOD_DESCRIPTOR", Py_TPFLAGS_METHOD_DESCRIPTOR},
		{"Py_TPFLAGS_VALID_VERSION_TAG", Py_TPFLAGS_VALID_VERSION_TAG},
		{"Py_TPFLAGS_IS_ABSTRACT", Py_TPFLAGS_IS_ABSTRACT},
		{"_Py_TPFLAGS_MATCH_SELF", _Py_TPFLAGS_MATCH_SELF},
		{"Py_TPFLAGS_ITEMS_AT_END", Py_TPFLAGS_ITEMS_AT_END},
		{"Py_TPFLAGS_LONG_SUBCLASS", Py_TPFLAGS_LONG_SUBCLASS},
		{"Py_TPFLAGS_LIST_SUBCLASS", Py_TPFLAGS_LIST_SUBCLASS},
		{"Py_TPFLAGS_TUPLE_SUBCLASS", Py_TPFLAGS_TUPLE_SUBCLASS},
		{"Py_TPFLAGS_BYTES_SUBCLASS", Py_TPFLAGS_BYTES_SUBCLASS},
		{"Py_TPFLAGS_UNICODE_SUBCLASS", Py_TPFLAGS_UNICODE_SUBCLASS},
		{"Py_TPFLAGS_DICT_SUBCLASS", Py_TPFLAGS_DICT_SUBCLASS},
		{"Py_TPFLAGS_BASE_EXC_SUBCLASS", Py_TPFLAGS_BASE_EXC_SUBCLASS},
		{"Py_TPFLAGS_TYPE_SUBCLASS", Py_TPFLAGS_TYPE_SUBCLASS},
	})
}

func init() {
	testtype_finalizer(testlimitedcapi_getmodulebytoken_dealloc_finalize)
	testlimitedcapi_module.add([]PyMethodDef{
		{MlName: "get_heaptype_for_name", MlMeth: methNoargs(testlimitedcapi_get_heaptype_for_name), MlFlags: METH_NOARGS},
		testcapi_type_method("get_type_name", "", PyType_GetName),
		testcapi_type_method("get_type_qualname", "", PyType_GetQualName),
		testcapi_type_method("get_type_fullyqualname", "", testlimitedcapi_get_type_fullyqualname),
		testcapi_type_method("get_type_module_name", "", PyType_GetModuleName),
		testcapi_type_method("type_ready", "", testlimitedcapi_type_ready),
		testcapi_type_method("type_modified", "", testlimitedcapi_type_modified),
		testcapi_type_method("type_freeze", "", testlimitedcapi_type_freeze),
		{MlName: "type_clearcache", MlMeth: methNoargs(testlimitedcapi_type_clearcache), MlFlags: METH_NOARGS},
		testcapi_type_method("type_getflags", "", testlimitedcapi_type_getflags),
		{MlName: "type_issubtype", MlMeth: methVarargs(testlimitedcapi_type_issubtype), MlFlags: METH_VARARGS},
	}, testlimitedcapi_init_type)
}
