//go:build testcapi

// Translates Modules/_testcapi/type.c of CPython 3.15.3: thin wrappers to
// PyType functions.
//
// orochi: an argument that is not a type raises SystemError
// (testcapi_type_arg), where C would read the memory of another object. The
// functions of Objects/typeobject.c that only these wrappers call are here:
// PyType_GetDict, PyUnstable_Type_AssignVersionTag and PyType_Freeze.

package vm

// PyType_GetDict returns the dict of the type self.
func PyType_GetDict(ts *ThreadState, self *TypeObject) Value {
	return lookup_tp_dict(ts, self).value()
}

// PyUnstable_Type_AssignVersionTag gives typ a version tag, and returns 1, or
// 0 when it cannot.
func PyUnstable_Type_AssignVersionTag(ts *ThreadState, typ *TypeObject) int {
	return b2i(assign_version_tag(ts, typ))
}

// PyType_Freeze makes typ immutable.
func PyType_Freeze(ts *ThreadState, typ *TypeObject) int {
	// gh-121654: Check the __mro__ instead of __bases__
	mro := type_get_mro(ts, typeValue(typ), nil)
	if !PyTuple_Check(mro) {
		PyErr_SetString(ts, PyExc_TypeError, "unable to get the type MRO")
		return -1
	}

	check := check_immutable_bases(ts, typ.TpName, asTuple(mro), true)
	if check < 0 {
		return -1
	}

	typ.TpFlags |= Py_TPFLAGS_IMMUTABLETYPE
	PyType_Modified(ts, typ)

	return 0
}

// testcapi_type_arg returns the type arg, or nil with an exception.
func testcapi_type_arg(ts *ThreadState, arg Value) *TypeObject {
	if !PyType_Check(arg) {
		PyErr_BadInternalCall(ts)
		return nil
	}
	return asType(arg)
}

// testcapi_type_method returns the METH_O function name, which calls fn with
// the type that is its argument.
func testcapi_type_method(name, doc string, fn func(ts *ThreadState, typ *TypeObject) Value) PyMethodDef {
	return PyMethodDef{MlName: name, MlFlags: METH_O, MlDoc: doc,
		MlMeth: methO(func(ts *ThreadState, self Value, arg Value) Value {
			typ := testcapi_type_arg(ts, arg)
			if typ == nil {
				return NULL
			}
			return fn(ts, typ)
		})}
}

var testcapi_HeapTypeNameType_Spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapTypeNameType",
	Basicsize: sizeofPyObject,
	Flags:     Py_TPFLAGS_DEFAULT,
	Slots:     testcapi_empty_type_slots,
}

// Test for PyType_GetDict()
func testcapi_test_get_type_dict(ts *ThreadState, self Value) Value {
	// Assert ints have a `to_bytes` method
	long_dict := PyType_GetDict(ts, &PyLong_Type)
	testcapimodule_assert(!long_dict.IsNULL(), "long_dict")
	testcapimodule_assert(!PyDict_GetItemString(ts, long_dict, "to_bytes").IsNULL(),
		`PyDict_GetItemString(long_dict, "to_bytes")`)

	// Make a new type, add an attribute to it and assert it's there
	HeapTypeNameType := PyType_FromSpec(ts, &testcapi_HeapTypeNameType_Spec)
	testcapimodule_assert(!HeapTypeNameType.IsNULL(), "HeapTypeNameType")
	testcapimodule_assert(PyObject_SetAttrString(ts,
		HeapTypeNameType, "new_attr", Py_None) >= 0, "PyObject_SetAttrString(...) >= 0")
	type_dict := PyType_GetDict(ts, asType(HeapTypeNameType))
	testcapimodule_assert(!type_dict.IsNULL(), "type_dict")
	testcapimodule_assert(!PyDict_GetItemString(ts, type_dict, "new_attr").IsNULL(),
		`PyDict_GetItemString(type_dict, "new_attr")`)
	return Py_None
}

// Test PyType_GetSlot()
func testcapi_test_get_statictype_slots(ts *ThreadState, self Value) Value {
	for _, slot := range []struct {
		id   int
		want any
		name string
	}{
		{Py_tp_new, PyLong_Type.TpNew, "tp_new"},
		{Py_tp_repr, PyLong_Type.TpRepr, "tp_repr"},
		{Py_tp_call, nil, "tp_call"},
		{Py_nb_add, PyLong_Type.NbAdd, "nb_add"},
		{Py_mp_length, nil, "mp_length"},
		{Py_mod_name + 1, nil, "mod_name"},
	} {
		if voidPtr(PyType_GetSlot(&PyLong_Type, slot.id)) != voidPtr(slot.want) {
			PyErr_SetString(ts, PyExc_AssertionError, "mismatch: "+slot.name+" of long")
			return NULL
		}
	}

	if PyType_GetSlot(&PyLong_Type, 0) != nil {
		PyErr_SetString(ts, PyExc_AssertionError, "mismatch: slot 0 of long")
		return NULL
	}
	// orochi: PyType_GetSlot does not raise the SystemError of slot 0: it
	// does not know the thread state.
	return Py_None
}

// Get type->tp_version_tag
func testcapi_type_get_version(ts *ThreadState, typ *TypeObject) Value {
	return PyLong_FromUnsignedLong(uint64(typ.TpVersionTag))
}

// Test PyUnstable_Type_AssignVersionTag()
func testcapi_type_assign_version(ts *ThreadState, typ *TypeObject) Value {
	return PyLong_FromLong(int64(PyUnstable_Type_AssignVersionTag(ts, typ)))
}

// Get PyTypeObject.tp_bases
func testcapi_type_get_tp_bases(ts *ThreadState, typ *TypeObject) Value {
	if typ.TpBases == nil {
		return Py_None
	}
	return typ.TpBases.value()
}

// Get PyTypeObject.tp_mro
func testcapi_type_get_tp_mro(ts *ThreadState, typ *TypeObject) Value {
	if typ.TpMro == nil {
		return Py_None
	}
	return typ.TpMro.value()
}

// testcapi_add_flags adds the constants of flags to m.
func testcapi_add_flags(ts *ThreadState, m Value, flags []testcapi_flag) int {
	for _, flag := range flags {
		if PyModule_AddIntConstant(ts, m, flag.name, flag.value) < 0 {
			return -1
		}
	}
	return 0
}

type testcapi_flag struct {
	name  string
	value int64
}

func testcapi_init_type(ts *ThreadState, m Value) int {
	// Flags excluded from the limited C API
	return testcapi_add_flags(ts, m, []testcapi_flag{
		{"_Py_TPFLAGS_STATIC_BUILTIN", _Py_TPFLAGS_STATIC_BUILTIN},
		{"Py_TPFLAGS_INLINE_VALUES", Py_TPFLAGS_INLINE_VALUES},
		{"Py_TPFLAGS_MANAGED_WEAKREF", Py_TPFLAGS_MANAGED_WEAKREF},
		{"Py_TPFLAGS_MANAGED_DICT", Py_TPFLAGS_MANAGED_DICT},
		{"Py_TPFLAGS_SEQUENCE", Py_TPFLAGS_SEQUENCE},
		{"Py_TPFLAGS_MAPPING", Py_TPFLAGS_MAPPING},
	})
}

func init() {
	testcapi_module.add([]PyMethodDef{
		{MlName: "test_get_type_dict", MlMeth: testcapimodule_asserting(testcapi_test_get_type_dict), MlFlags: METH_NOARGS},
		{MlName: "test_get_statictype_slots", MlMeth: methNoargs(testcapi_test_get_statictype_slots), MlFlags: METH_NOARGS},
		testcapi_type_method("type_get_version", "type->tp_version_tag", testcapi_type_get_version),
		testcapi_type_method("type_assign_version", "PyUnstable_Type_AssignVersionTag", testcapi_type_assign_version),
		testcapi_type_method("type_get_tp_bases", "", testcapi_type_get_tp_bases),
		testcapi_type_method("type_get_tp_mro", "", testcapi_type_get_tp_mro),
	}, testcapi_init_type)
}
