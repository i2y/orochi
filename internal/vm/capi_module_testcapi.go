//go:build testcapi

// Translates Modules/_testcapi/module.c of CPython 3.15.3: the test of the
// PyModule_* API. The unittest cases that use these functions are in
// Lib/test/test_capi/test_module.py.
//
// orochi: how this differs from CPython:
//   - The functions noop_traverse, noop_clear and noop_free are compared, and
//     nothing calls them.
//   - An assert of C that fails panics. The asserts of
//     PyModule_GetToken_DuringGC are left out: orochi has one function for
//     both.
//   - module_from_null_def_slot makes a definition for each call, where C
//     changes a static one.

package vm

var testcapi_module_abi_info = PyABIInfo_DEFAULT()

// testcapi_module_slots returns the slots Py_mod_abi, slots, and, when gil is
// set, Py_mod_multiple_interpreters and Py_mod_gil, which most functions end
// their array with.
func testcapi_module_slots(gil bool, slots ...PySlot) []PySlot {
	all := append([]PySlot{
		PySlot_DATA(Py_mod_abi, testcapi_module_abi_info),
	}, slots...)
	if gil {
		all = append(all,
			PySlot_DATA(Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED),
			PySlot_DATA(Py_mod_gil, Py_MOD_GIL_NOT_USED),
		)
	}
	return append(all, PySlot{}) // PySlot_END
}

func module_from_slots_empty(ts *ThreadState, self, spec Value) Value {
	slots := []PySlot{
		{}, // PySlot_END
	}
	return PyModule_FromSlotsAndSpec(ts, slots, spec)
}

func module_from_slots_minimal(ts *ThreadState, self, spec Value) Value {
	return PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(false), spec)
}

func module_from_slots_null(ts *ThreadState, self, spec Value) Value {
	return PyModule_FromSlotsAndSpec(ts, nil, spec)
}

func module_from_slots_name(ts *ThreadState, self, spec Value) Value {
	return PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(true,
		PySlot_DATA(Py_mod_name, "currently ignored..."),
	), spec)
}

func module_from_slots_doc(ts *ThreadState, self, spec Value) Value {
	return PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(true,
		PySlot_DATA(Py_mod_doc, "the docstring"),
	), spec)
}

func module_from_slots_size(ts *ThreadState, self, spec Value) Value {
	return PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(true,
		PySlot_SIZE(Py_mod_state_size, 123),
	), spec)
}

func testcapi_a_method(ts *ThreadState, self, arg Value) Value {
	return PyTuple_Pack(self, arg)
}

var testcapi_a_methoddef_array = []PyMethodDef{
	{MlName: "a_method", MlMeth: methO(testcapi_a_method), MlFlags: METH_O},
}

func module_from_slots_methods(ts *ThreadState, self, spec Value) Value {
	return PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(true,
		PySlot_STATIC_DATA(Py_mod_methods, testcapi_a_methoddef_array),
	), spec)
}

func testcapi_noop_traverse(self Value, visit func(Value) int) int { return 0 }
func testcapi_noop_clear(self Value) int                           { return 0 }
func testcapi_noop_free(self Value)                                {}

func module_from_slots_gc(ts *ThreadState, self, spec Value) Value {
	mod := PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(true,
		PySlot_FUNC(Py_mod_state_traverse, testcapi_noop_traverse),
		PySlot_FUNC(Py_mod_state_clear, testcapi_noop_clear),
		PySlot_FUNC(Py_mod_state_free, testcapi_noop_free),
	), spec)
	if mod.IsNULL() {
		return NULL
	}
	if PyModule_Add(ts, mod, "traverse", PyLong_FromVoidPtr(testcapi_noop_traverse)) < 0 {
		return NULL
	}
	if PyModule_Add(ts, mod, "clear", PyLong_FromVoidPtr(testcapi_noop_clear)) < 0 {
		return NULL
	}
	if PyModule_Add(ts, mod, "free", PyLong_FromVoidPtr(testcapi_noop_free)) < 0 {
		return NULL
	}
	return mod
}

var testcapi_module_test_token byte

func module_from_slots_token(ts *ThreadState, self, spec Value) Value {
	mod := PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(true,
		PySlot_DATA(Py_mod_token, &testcapi_module_test_token),
	), spec)
	if mod.IsNULL() {
		return NULL
	}
	var got_token any
	if PyModule_GetToken(ts, mod, &got_token) < 0 {
		return NULL
	}
	testtype_assert(got_token == any(&testcapi_module_test_token))
	return mod
}

func testcapi_simple_exec(ts *ThreadState, module Value) int {
	return PyModule_AddIntConstant(ts, module, "a_number", 456)
}

func module_from_slots_exec(ts *ThreadState, self, spec Value) Value {
	mod := PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(true,
		PySlot_FUNC(Py_mod_exec, testcapi_simple_exec),
	), spec)
	if mod.IsNULL() {
		return NULL
	}
	res := PyObject_HasAttrWithError(ts, mod, PyUnicode_FromString("a_number"))
	if res < 0 {
		return NULL
	}
	testtype_assert(res == 0)
	if PyModule_Exec(ts, mod) < 0 {
		return NULL
	}
	return mod
}

func testcapi_create_attr_from_spec(ts *ThreadState, spec Value, def *PyModuleDef) Value {
	testtype_assert(def == nil)
	return PyObject_GetAttrString(ts, spec, "_gimme_this")
}

func module_from_slots_create(ts *ThreadState, self, spec Value) Value {
	return PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(true,
		PySlot_FUNC(Py_mod_create, testcapi_create_attr_from_spec),
	), spec)
}

func testcapi_slot_from_object(ts *ThreadState, obj Value) int {
	slot_id_obj := PyObject_GetAttrString(ts, obj, "_test_slot_id")
	if slot_id_obj.IsNULL() {
		return -1
	}
	slot_id := PyLong_AsInt(ts, slot_id_obj)
	if PyErr_Occurred(ts) != nil {
		return -1
	}
	return slot_id
}

func module_from_slots_repeat_slot(ts *ThreadState, self, spec Value) Value {
	slot_id := testcapi_slot_from_object(ts, spec)
	if slot_id < 0 {
		return NULL
	}
	return PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(true,
		PySlot_PTR_STATIC(uint16(slot_id), "anything"),
		PySlot_PTR_STATIC(uint16(slot_id), "anything_else"),
	), spec)
}

func module_from_slots_null_slot(ts *ThreadState, self, spec Value) Value {
	slot_id := testcapi_slot_from_object(ts, spec)
	if slot_id < 0 {
		return NULL
	}
	return PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(true,
		PySlot_PTR_STATIC(uint16(slot_id), nil),
	), spec)
}

func module_from_def_slot(ts *ThreadState, self, spec Value) Value {
	slot_id := testcapi_slot_from_object(ts, spec)
	if slot_id < 0 {
		return NULL
	}
	def := &PyModuleDef{
		MName: "currently ignored",
		moduleDefTestcapi: moduleDefTestcapi{MSlotsAny: []PyModuleDef_SlotAny{
			{slot_id, "anything"},
			{Py_mod_abi, testcapi_module_abi_info},
			{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
			{Py_mod_gil, Py_MOD_GIL_NOT_USED},
			{0, nil},
		}},
	}
	result := PyModule_FromDefAndSpec(ts, def, spec)
	testtype_assert(result.IsNULL())
	return result
}

const (
	testcapi_parrot_name = "test_capi/parrot"
	testcapi_parrot_doc  = "created from redundant information"
)

// (Its slots are set in module_from_def_slot_parrot.)
var testcapi_parrot_def = PyModuleDef{
	MName: testcapi_parrot_name,
	MDoc:  testcapi_parrot_doc,
	moduleDefTestcapi: moduleDefTestcapi{
		MSize:     123,
		MTraverse: testcapi_noop_traverse,
		MClear:    testcapi_noop_clear,
		MFree:     testcapi_noop_free,
	},
	MMethods: testcapi_a_methoddef_array,
}

var testcapi_parrot_slots = []PyModuleDef_SlotAny{
	{Py_mod_abi, testcapi_module_abi_info},
	{Py_mod_name, testcapi_parrot_name},
	{Py_mod_doc, testcapi_parrot_doc},
	{Py_mod_state_size, 123},
	{Py_mod_methods, testcapi_a_methoddef_array},
	{Py_mod_state_traverse, testcapi_noop_traverse},
	{Py_mod_state_clear, testcapi_noop_clear},
	{Py_mod_state_free, testcapi_noop_free},
	{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
	{Py_mod_token, &testcapi_parrot_def},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
	{0, nil},
}

func module_from_def_slot_parrot(ts *ThreadState, self, spec Value) Value {
	testcapi_parrot_def.MSlotsAny = testcapi_parrot_slots
	module := PyModule_FromDefAndSpec(ts, &testcapi_parrot_def, spec)
	if module.IsNULL() || (PyModule_Exec(ts, module) < 0) {
		return NULL
	}
	var size int
	testtype_assert(PyModule_GetStateSize(ts, module, &size) == 0)
	testtype_assert(size == 123)
	def := PyModule_GetDef(ts, module)
	testtype_assert(def == &testcapi_parrot_def)
	return module
}

func module_from_bad_abiinfo(ts *ThreadState, self, spec Value) Value {
	bad_abi_info := &PyABIInfo{
		abiinfo_major_version: 1, abiinfo_minor_version: 0,
		abi_version: 0x02080000,
	}
	return PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(true,
		PySlot_DATA(Py_mod_abi, bad_abi_info),
	), spec)
}

func module_from_multiple_abiinfo(ts *ThreadState, self, spec Value) Value {
	extra_abi_info := &PyABIInfo{
		abiinfo_major_version: 1, abiinfo_minor_version: 0,
		flags:       PyABIInfo_STABLE | PyABIInfo_FREETHREADING_AGNOSTIC,
		abi_version: 0x03040000,
	}
	return PyModule_FromSlotsAndSpec(ts, testcapi_module_slots(true,
		PySlot_DATA(Py_mod_abi, testcapi_module_abi_info),
		PySlot_DATA(Py_mod_abi, extra_abi_info),
		PySlot_DATA(Py_mod_abi, extra_abi_info),
	), spec)
}

func testcapi_another_exec(ts *ThreadState, module Value) int {
	/* Make sure simple_exec was called */
	testtype_assert(PyObject_HasAttrWithError(ts, module, PyUnicode_FromString("a_number")) > 0)

	/* Add or negate a global called 'another_number'  */
	var another_number Value
	if PyObject_GetOptionalAttrString(ts, module, "another_number",
		&another_number) < 0 {
		return -1
	}
	if another_number.IsNULL() {
		return PyModule_AddIntConstant(ts, module, "another_number", 789)
	}
	neg_number := PyNumber_Negative(ts, another_number)
	if neg_number.IsNULL() {
		return -1
	}
	return PyObject_SetAttrString(ts, module, "another_number",
		neg_number)
}

var testcapi_def_multiple_exec = PyModuleDef{
	MName: "currently ignored",
	moduleDefTestcapi: moduleDefTestcapi{MSlotsAny: []PyModuleDef_SlotAny{
		{Py_mod_abi, testcapi_module_abi_info},
		{Py_mod_exec, testcapi_simple_exec},
		{Py_mod_exec, testcapi_another_exec},
		{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
		{Py_mod_gil, Py_MOD_GIL_NOT_USED},
		{0, nil},
	}},
}

func module_from_def_multiple_exec(ts *ThreadState, self, spec Value) Value {
	return PyModule_FromDefAndSpec(ts, &testcapi_def_multiple_exec, spec)
}

func pymodule_exec(ts *ThreadState, self, module Value) Value {
	if PyModule_Exec(ts, module) < 0 {
		return NULL
	}
	return Py_None
}

func pymodule_get_token(ts *ThreadState, self, module Value) Value {
	var token any
	if PyModule_GetToken(ts, module, &token) < 0 {
		return NULL
	}
	return PyLong_FromVoidPtr(token)
}

func pymodule_get_def(ts *ThreadState, self, module Value) Value {
	def := PyModule_GetDef(ts, module)
	if def == nil && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromVoidPtr(def)
}

func pymodule_get_state_size(ts *ThreadState, self, module Value) Value {
	var size int
	if PyModule_GetStateSize(ts, module, &size) < 0 {
		return NULL
	}
	return PyLong_FromSsize_t(size)
}

func module_from_null_def_slot(ts *ThreadState, module Value, args *TupleObject) Value {
	var slot_number int64
	var spec Value
	if !PyArg_ParseTuple(ts, args, "lO", &slot_number, &spec) {
		return NULL
	}
	def := &PyModuleDef{
		MName: "mymod",
		moduleDefTestcapi: moduleDefTestcapi{MSlotsAny: []PyModuleDef_SlotAny{
			{int(slot_number), nil},
			{0, nil},
		}},
	}
	return PyModule_FromDefAndSpec(ts, def, spec)
}

var testcapi_def_nonstatic_nested = PyModuleDef{
	MName: "mymod",
	moduleDefTestcapi: moduleDefTestcapi{MSlotsAny: []PyModuleDef_SlotAny{
		{Py_slot_subslots, []PySlot{
			PySlot_DATA(Py_mod_slots, []PyModuleDef_SlotAny{
				{Py_mod_gil, Py_MOD_GIL_NOT_USED},
				{0, nil},
			}),
			{}, // PySlot_END
		}},
		{0, nil},
	}},
}

func module_from_def_nonstatic_nested(ts *ThreadState, module, spec Value) Value {
	return PyModule_FromDefAndSpec(ts, &testcapi_def_nonstatic_nested, spec)
}

func _PyTestCapi_Init_Module(ts *ThreadState, m Value) int {
	for _, c := range []struct {
		name  string
		value int64
	}{
		{"Py_mod_create", Py_mod_create_slot},
		{"Py_mod_exec", Py_mod_exec_slot},
		{"Py_mod_multiple_interpreters", Py_mod_multiple_interpreters_slot},
		{"Py_mod_gil", Py_mod_gil_slot},
		{"Py_mod_name", Py_mod_name},
		{"Py_mod_doc", Py_mod_doc},
		{"Py_mod_state_size", Py_mod_state_size},
		{"Py_mod_methods", Py_mod_methods},
		{"Py_mod_state_traverse", Py_mod_state_traverse},
		{"Py_mod_state_clear", Py_mod_state_clear},
		{"Py_mod_state_free", Py_mod_state_free},
		{"Py_mod_token", Py_mod_token},
	} {
		if PyModule_AddIntConstant(ts, m, c.name, c.value) < 0 {
			return -1
		}
	}
	return PyModule_Add(ts, m, "module_test_token",
		PyLong_FromVoidPtr(&testcapi_module_test_token))
}

func init() {
	testcapi_module.add([]PyMethodDef{
		{MlName: "module_from_slots_empty", MlMeth: methO(module_from_slots_empty), MlFlags: METH_O},
		{MlName: "module_from_slots_minimal", MlMeth: methO(module_from_slots_minimal), MlFlags: METH_O},
		{MlName: "module_from_slots_null", MlMeth: methO(module_from_slots_null), MlFlags: METH_O},
		{MlName: "module_from_slots_name", MlMeth: methO(module_from_slots_name), MlFlags: METH_O},
		{MlName: "module_from_slots_doc", MlMeth: methO(module_from_slots_doc), MlFlags: METH_O},
		{MlName: "module_from_slots_size", MlMeth: methO(module_from_slots_size), MlFlags: METH_O},
		{MlName: "module_from_slots_methods", MlMeth: methO(module_from_slots_methods), MlFlags: METH_O},
		{MlName: "module_from_slots_gc", MlMeth: methO(module_from_slots_gc), MlFlags: METH_O},
		{MlName: "module_from_slots_token", MlMeth: methO(module_from_slots_token), MlFlags: METH_O},
		{MlName: "module_from_slots_exec", MlMeth: methO(module_from_slots_exec), MlFlags: METH_O},
		{MlName: "module_from_slots_create", MlMeth: methO(module_from_slots_create), MlFlags: METH_O},
		{MlName: "module_from_slots_repeat_slot", MlMeth: methO(module_from_slots_repeat_slot), MlFlags: METH_O},
		{MlName: "module_from_slots_null_slot", MlMeth: methO(module_from_slots_null_slot), MlFlags: METH_O},
		{MlName: "module_from_def_multiple_exec", MlMeth: methO(module_from_def_multiple_exec), MlFlags: METH_O},
		{MlName: "module_from_def_slot", MlMeth: methO(module_from_def_slot), MlFlags: METH_O},
		{MlName: "module_from_def_slot_parrot", MlMeth: methO(module_from_def_slot_parrot), MlFlags: METH_O},
		{MlName: "module_from_bad_abiinfo", MlMeth: methO(module_from_bad_abiinfo), MlFlags: METH_O},
		{MlName: "module_from_multiple_abiinfo", MlMeth: methO(module_from_multiple_abiinfo), MlFlags: METH_O},
		{MlName: "pymodule_get_token", MlMeth: methO(pymodule_get_token), MlFlags: METH_O},
		{MlName: "pymodule_get_def", MlMeth: methO(pymodule_get_def), MlFlags: METH_O},
		{MlName: "pymodule_get_state_size", MlMeth: methO(pymodule_get_state_size), MlFlags: METH_O},
		{MlName: "pymodule_exec", MlMeth: methO(pymodule_exec), MlFlags: METH_O},
		{MlName: "module_from_null_def_slot", MlMeth: methVarargs(module_from_null_def_slot), MlFlags: METH_VARARGS},
		{MlName: "module_from_def_nonstatic_nested", MlMeth: methO(module_from_def_nonstatic_nested), MlFlags: METH_O},
	}, _PyTestCapi_Init_Module)
}
