//go:build testcapi

// Translates Modules/_testmultiphase.c of CPython 3.15.3: the test modules
// of the library _testmultiphase, with multi-phase initialization (PEP 489)
// or an export function (PEP 793).
//
// orochi: how this differs from CPython:
//   - The state of a module is an array of bytes, as C's is, whose first four
//     are the int of meth_state and of the module _test_from_modexport_smoke
//     (testmultiphase_int_state): a StateAccessType reads either.
//   - The definitions whose functions name the definition get their slots in
//     the init function at the end, as Go has no initialization cycles.
//   - Str_Type_slots has its base from the start; C fills it in when a module
//     is executed.
//   - An assert of C that fails panics. The asserts of
//     PyType_GetModuleState_DuringGC and PyModule_GetState_DuringGC are left
//     out: orochi has one function for both.
//   - Example_traverse and modexport_smoke_free are kept, and nothing calls
//     them. Example_finalize clears a field, when Go's collector finds the
//     object.
//   - testmultiphase_state, a type that C does not use, and
//     PyUnstable_Module_SetGIL, of the free-threaded build, are left out.

package vm

import "unsafe"

func testmultiphase_assert(ok bool) {
	if !ok {
		panic("orochi: an assertion of _testmultiphase failed")
	}
}

// testmultiphase_int_state returns the int at the start of the state of a
// module, or nil for a NULL state.
func testmultiphase_int_state(state any) *int32 {
	b, _ := state.(*[]byte)
	if b == nil {
		return nil
	}
	return (*int32)(unsafe.Pointer(&(*b)[0]))
}

/* State for testing module state access from methods */

const sizeof_meth_state = 4 // int counter

/* Example objects */

type testmultiphase_ExampleObject struct {
	Object
	x_attr Value /* Attributes dictionary */
}

/* Example methods */

func testmultiphase_Example_traverse(op Value, visit func(Value) int) int {
	self := cast[testmultiphase_ExampleObject](op.O)
	if !self.x_attr.IsNULL() {
		return visit(self.x_attr)
	}
	return 0
}

func testmultiphase_Example_finalize(ts *ThreadState, op Value) {
	self := cast[testmultiphase_ExampleObject](op.O)
	self.x_attr = NULL
}

func testmultiphase_Example_demo(ts *ThreadState, op Value, args *TupleObject) Value {
	o := NULL
	if !PyArg_ParseTuple(ts, args, "|O:demo", &o) {
		return NULL
	}
	if !o.IsNULL() && PyUnicode_Check(o) {
		return o
	}
	return Py_None
}

var testmultiphase_Example_methods = []PyMethodDef{
	{MlName: "demo", MlMeth: methVarargs(testmultiphase_Example_demo), MlFlags: METH_VARARGS,
		MlDoc: "demo() -> None"},
}

func testmultiphase_Example_getattro(ts *ThreadState, op Value, name *StrObject) Value {
	self := cast[testmultiphase_ExampleObject](op.O)
	if !self.x_attr.IsNULL() {
		v := PyDict_GetItemWithError(ts, self.x_attr, name.value())
		if !v.IsNULL() {
			return v
		} else if PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return PyObject_GenericGetAttr(ts, op, name)
}

func testmultiphase_Example_setattr(ts *ThreadState, op Value, name string, v Value) int {
	self := cast[testmultiphase_ExampleObject](op.O)
	if self.x_attr.IsNULL() {
		self.x_attr = PyDict_New()
	}
	if v.IsNULL() {
		rv := PyDict_DelItemString(ts, self.x_attr, name)
		if rv < 0 && PyErr_ExceptionMatches(ts, PyExc_KeyError) {
			PyErr_SetString(ts, PyExc_AttributeError,
				"delete non-existing Example attribute")
		}
		return rv
	}
	return PyDict_SetItemString(ts, self.x_attr, name, v)
}

var testmultiphase_Example_Type_spec = PyType_SlotSpec{
	Name:      "_testimportexec.Example",
	Basicsize: 24,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
	Slots: []PyType_Slot{
		{Py_tp_doc, "The Example type"},
		{Py_tp_finalize, testmultiphase_Example_finalize},
		{Py_tp_traverse, testmultiphase_Example_traverse},
		{Py_tp_getattro, testmultiphase_Example_getattro},
		{Py_tp_setattr, testmultiphase_Example_setattr},
		{Py_tp_methods, testmultiphase_Example_methods},
	},
	Layout: layoutOf[testmultiphase_ExampleObject](0),
}

const testmultiphase_StateAccessType_get_defining_module__doc__ = "get_defining_module($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the module of the defining class.\n" +
	"\n" +
	"Also tests that result of PyType_GetModuleByDef matches\n" +
	"defining_class's module."

func testmultiphase_StateAccessType_get_defining_module(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if len(args) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "get_defining_module() takes no arguments")
		return NULL
	}
	return testmultiphase_StateAccessType_get_defining_module_impl(ts, self, cls)
}

func testmultiphase_StateAccessType_get_defining_module_impl(ts *ThreadState, self Value, cls *TypeObject) Value {
	retval := PyType_GetModule(ts, cls)
	testmultiphase_assert(Is(retval, PyType_GetModule_DuringGC(cls)))
	if retval.IsNULL() {
		return NULL
	}
	testmultiphase_assert(Is(PyType_GetModuleByDef(ts, Py_TYPE(self), &testmultiphase_def_meth_state_access), retval))
	testmultiphase_assert(Is(PyType_GetModuleByToken_DuringGC(Py_TYPE(self), &testmultiphase_def_meth_state_access),
		retval))
	return retval
}

const testmultiphase_StateAccessType_getmodulebydef_bad_def__doc__ = "getmodulebydef_bad_def($self, /)\n" +
	"--\n" +
	"\n" +
	"Test that result of PyType_GetModuleByDef with a bad def is NULL."

func testmultiphase_StateAccessType_getmodulebydef_bad_def(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if len(args) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "getmodulebydef_bad_def() takes no arguments")
		return NULL
	}
	return testmultiphase_StateAccessType_getmodulebydef_bad_def_impl(ts, self, cls)
}

func testmultiphase_StateAccessType_getmodulebydef_bad_def_impl(ts *ThreadState, self Value, cls *TypeObject) Value {
	// DuringGC: does not raise
	testmultiphase_assert(PyType_GetModuleByToken_DuringGC(Py_TYPE(self), &testmultiphase_def_nonmodule).IsNULL())
	testmultiphase_assert(PyErr_Occurred(ts) == nil)
	// should raise:
	m := PyType_GetModuleByDef(ts, Py_TYPE(self), &testmultiphase_def_nonmodule)
	testmultiphase_assert(PyErr_Occurred(ts) != nil)
	testmultiphase_assert(m.IsNULL())
	return m
}

const testmultiphase_StateAccessType_increment_count_clinic__doc__ = "increment_count_clinic($self, /, n=1, *, twice=False)\n" +
	"--\n" +
	"\n" +
	"Add 'n' from the module-state counter.\n" +
	"\n" +
	"Pass 'twice' to double that amount.\n" +
	"\n" +
	"This tests Argument Clinic support for defining_class."

var testmultiphase_StateAccessType_increment_count_clinic_parser = _PyArg_Parser{
	keywords: []string{"n", "twice"},
	fname:    "increment_count_clinic",
}

func testmultiphase_StateAccessType_increment_count_clinic(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var argsbuf [2]Value
	nargs := builtinNargs(args, kwnames)
	noptargs := len(args)
	n := 1
	twice := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &testmultiphase_StateAccessType_increment_count_clinic_parser,
		0, 1, 0, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		n = PyLong_AsInt(ts, args[0])
		if n == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	twice = PyObject_IsTrue(ts, args[1])
	if twice < 0 {
		return NULL
	}
skip_optional_kwonly:
	return testmultiphase_StateAccessType_increment_count_clinic_impl(ts, self, cls, int32(n), twice)
}

func testmultiphase_StateAccessType_increment_count_clinic_impl(ts *ThreadState, self Value, cls *TypeObject, n int32, twice int) Value {
	counter := testmultiphase_int_state(PyType_GetModuleState(ts, cls))
	if twice != 0 {
		n *= 2
	}
	*counter += n

	return Py_None
}

const testmultiphase_StateAccessType_decrement_count__doc__ = "decrement_count($self, /, n=1, *, twice=None)\n" +
	"--\n" +
	"\n" +
	"Add 'n' from the module-state counter.\n" +
	"Pass 'twice' to double that amount.\n" +
	"(This is to test both positional and keyword arguments."

// Intentionally does not use Argument Clinic
func testmultiphase_StateAccessType_increment_count_noclinic(ts *ThreadState, self Value,
	defining_class *TypeObject,
	args []Value,
	kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	if !_PyArg_CheckPositional(ts, "StateAccessTypeObject.decrement_count", nargs, 0, 1) {
		return NULL
	}
	var n int64 = 1
	if nargs != 0 {
		n = PyLong_AsLong(ts, args[0])
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if kwnames != nil {
		if len(kwnames.ObItem) > 1 ||
			PyUnicode_CompareWithASCIIString(
				asStr(kwnames.ObItem[0]),
				"twice",
			) != 0 {
			PyErr_SetString(ts,
				PyExc_TypeError,
				"decrement_count only takes 'twice' keyword argument",
			)
			return NULL
		}
		n *= 2
	}
	counter := testmultiphase_int_state(PyType_GetModuleState(ts, defining_class))
	*counter += int32(n)

	return Py_None
}

const testmultiphase_StateAccessType_get_count__doc__ = "get_count($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the value of the module-state counter."

func testmultiphase_StateAccessType_get_count(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if len(args) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "get_count() takes no arguments")
		return NULL
	}
	return testmultiphase_StateAccessType_get_count_impl(ts, self, cls)
}

func testmultiphase_StateAccessType_get_count_impl(ts *ThreadState, self Value, cls *TypeObject) Value {
	counter := testmultiphase_int_state(PyType_GetModuleState(ts, cls))
	return PyLong_FromLong(int64(*counter))
}

var testmultiphase_StateAccessType_methods = []PyMethodDef{
	{MlName: "get_defining_module", MlMeth: methMethod(testmultiphase_StateAccessType_get_defining_module),
		MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: testmultiphase_StateAccessType_get_defining_module__doc__},
	{MlName: "getmodulebydef_bad_def", MlMeth: methMethod(testmultiphase_StateAccessType_getmodulebydef_bad_def),
		MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: testmultiphase_StateAccessType_getmodulebydef_bad_def__doc__},
	{MlName: "get_count", MlMeth: methMethod(testmultiphase_StateAccessType_get_count),
		MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: testmultiphase_StateAccessType_get_count__doc__},
	{MlName: "increment_count_clinic", MlMeth: methMethod(testmultiphase_StateAccessType_increment_count_clinic),
		MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: testmultiphase_StateAccessType_increment_count_clinic__doc__},
	{MlName: "increment_count_noclinic", MlMeth: methMethod(testmultiphase_StateAccessType_increment_count_noclinic),
		MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: testmultiphase_StateAccessType_decrement_count__doc__},
}

var testmultiphase_StateAccessType_spec = PyType_SlotSpec{
	Name:      "_testimportexec.StateAccessType",
	Basicsize: 16,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_FINALIZE | Py_TPFLAGS_BASETYPE,
	Slots: []PyType_Slot{
		{Py_tp_doc, "Type for testing per-module state access from methods."},
		{Py_tp_methods, testmultiphase_StateAccessType_methods},
	},
}

/* Function of two integers returning integer */

const testexport_foo_doc = "foo(i,j)\n\nReturn the sum of i and j."

func testexport_foo(ts *ThreadState, self Value, args *TupleObject) Value {
	var i, j int64
	if !PyArg_ParseTuple(ts, args, "ll:foo", &i, &j) {
		return NULL
	}
	return PyLong_FromLong(i + j)
}

/* Test that PyState registration fails  */

const call_state_registration_func_doc = "register_state(0): call PyState_FindModule()\n" +
	"register_state(1): call PyState_AddModule()\n" +
	"register_state(2): call PyState_RemoveModule()"

func call_state_registration_func(ts *ThreadState, mod Value, args *TupleObject) Value {
	var i int
	def := PyModule_GetDef(ts, mod)
	if def == nil {
		return NULL
	}
	if !PyArg_ParseTuple(ts, args, "i:call_state_registration_func", &i) {
		return NULL
	}
	switch i {
	case 0:
		mod = PyState_FindModule(ts, def)
		if mod.IsNULL() {
			return Py_None
		}
		return mod
	case 1:
		if PyState_AddModule(ts, mod, def) != 0 {
			return NULL
		}
	case 2:
		if PyState_RemoveModule(ts, def) != 0 {
			return NULL
		}
	}
	return Py_None
}

var testmultiphase_Str_Type_spec = PyType_SlotSpec{
	Name:  "_testimportexec.Str",
	Flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots: []PyType_Slot{
		{Py_tp_base, &PyUnicode_Type},
	},
}

var testexport_methods = []PyMethodDef{
	{MlName: "foo", MlMeth: methVarargs(testexport_foo), MlFlags: METH_VARARGS,
		MlDoc: testexport_foo_doc},
	{MlName: "call_state_registration_func", MlMeth: methVarargs(call_state_registration_func),
		MlFlags: METH_VARARGS, MlDoc: call_state_registration_func_doc},
}

func testmultiphase_execfunc(ts *ThreadState, m Value) int {
	/* Add a custom type */
	temp := PyType_FromSpec(ts, &testmultiphase_Example_Type_spec)
	if PyModule_Add(ts, m, "Example", temp) != 0 {
		return -1
	}

	/* Add an exception type */
	temp = PyErr_NewException(ts, "_testimportexec.error", NULL, nil)
	if PyModule_Add(ts, m, "error", temp) != 0 {
		return -1
	}

	/* Add Str */
	temp = PyType_FromSpec(ts, &testmultiphase_Str_Type_spec)
	if PyModule_Add(ts, m, "Str", temp) != 0 {
		return -1
	}

	if PyModule_AddIntConstant(ts, m, "int_const", 1969) != 0 {
		return -1
	}

	if PyModule_AddStringConstant(ts, m, "str_const", "something different") != 0 {
		return -1
	}

	return 0
}

// testmultiphase_abi_info is what _Py_ABI_SLOT and PyABIInfo_VAR(abi_info)
// give.
var testmultiphase_abi_info = PyABIInfo_DEFAULT()

/* Helper for module definitions; there'll be a lot of them */

func TEST_MODULE_DEF(name string, slots []PyModuleDef_SlotAny, methods []PyMethodDef) PyModuleDef {
	return PyModuleDef{
		MName:             name,
		MDoc:              "Test module " + name,
		moduleDefTestcapi: moduleDefTestcapi{MSlotsAny: slots},
		MMethods:          methods,
	}
}

// testmultiphase_def_init is an init function that returns def.
func testmultiphase_def_init(def *PyModuleDef) PyModInitFunction {
	return func(ts *ThreadState) Value { return PyModuleDef_Init(ts, def) }
}

var testmultiphase_main_slots = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_exec, testmultiphase_execfunc},
	{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

var testmultiphase_main_def = TEST_MODULE_DEF("main", testmultiphase_main_slots, testexport_methods)

/**** Importing a non-module object ****/

/* Create a SimpleNamespace(three=3) */
func testmultiphase_createfunc_nonmodule(ts *ThreadState, spec Value, def *PyModuleDef) Value {
	if def != &testmultiphase_def_nonmodule && def != &testmultiphase_def_nonmodule_with_methods {
		PyErr_SetString(ts, PyExc_SystemError, "def does not match")
		return NULL
	}

	dct := PyDict_New()
	PyDict_SetItemString(ts, dct, "three", PyLong_FromLong(3))

	return _PyNamespace_New(ts, dct)
}

// (The slots of these two are slots_create_nonmodule; see init.)

var testmultiphase_def_nonmodule = TEST_MODULE_DEF("_testmultiphase_nonmodule", nil, nil)

const testmultiphase_nonmodule_bar_doc = "bar(i,j)\n\nReturn the difference of i - j."

func testmultiphase_nonmodule_bar(ts *ThreadState, self Value, args *TupleObject) Value {
	var i, j int64
	if !PyArg_ParseTuple(ts, args, "ll:bar", &i, &j) {
		return NULL
	}
	return PyLong_FromLong(i - j)
}

var testmultiphase_nonmodule_methods = []PyMethodDef{
	{MlName: "bar", MlMeth: methVarargs(testmultiphase_nonmodule_bar), MlFlags: METH_VARARGS,
		MlDoc: testmultiphase_nonmodule_bar_doc},
}

var testmultiphase_def_nonmodule_with_methods = TEST_MODULE_DEF("_testmultiphase_nonmodule_with_methods", nil, testmultiphase_nonmodule_methods)

var testmultiphase_slots_create_nonmodule = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_create, testmultiphase_createfunc_nonmodule},
}

/**** Non-ASCII-named modules ****/

var testmultiphase_nonascii_slots = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

var testmultiphase_def_nonascii_latin = PyModuleDef{
	MName:             "_testmultiphase_nonascii_latin",
	MDoc:              "Module named in Czech",
	moduleDefTestcapi: moduleDefTestcapi{MSize: 0, MSlotsAny: testmultiphase_nonascii_slots},
}

var testmultiphase_def_nonascii_kana = PyModuleDef{
	MName:             "_testmultiphase_nonascii_kana",
	MDoc:              "Module named in Japanese",
	moduleDefTestcapi: moduleDefTestcapi{MSize: 0, MSlotsAny: testmultiphase_nonascii_slots},
}

/**** Testing NULL slots ****/

var testmultiphase_null_slots_def = TEST_MODULE_DEF("_testmultiphase_null_slots", nil, nil)

/**** Problematic modules ****/

var testmultiphase_slots_bad_large = []PyModuleDef_SlotAny{
	{Py_slot_invalid, nil},
}

var testmultiphase_def_bad_large = TEST_MODULE_DEF("_testmultiphase_bad_slot_large", testmultiphase_slots_bad_large, nil)

var testmultiphase_slots_bad_negative = []PyModuleDef_SlotAny{
	{-1, nil},
}

var testmultiphase_def_bad_negative = TEST_MODULE_DEF("_testmultiphase_bad_slot_negative", testmultiphase_slots_bad_negative, nil)

var testmultiphase_def_create_int_with_state = PyModuleDef{
	MName:             "create_with_state",
	MDoc:              "Not a PyModuleObject object, but requests per-module state",
	moduleDefTestcapi: moduleDefTestcapi{MSize: 10, MSlotsAny: testmultiphase_slots_create_nonmodule},
}

var testmultiphase_def_negative_size = PyModuleDef{
	MName:             "negative_size",
	MDoc:              "PyModuleDef with negative m_size",
	moduleDefTestcapi: moduleDefTestcapi{MSize: -1, MSlotsAny: testmultiphase_slots_create_nonmodule},
}

var testmultiphase_uninitialized_def = TEST_MODULE_DEF("main", testmultiphase_main_slots, testexport_methods)

func PyInit__testmultiphase_export_uninitialized(ts *ThreadState) Value {
	return valueOf(&testmultiphase_uninitialized_def)
}

func PyInit__testmultiphase_export_null(ts *ThreadState) Value {
	return NULL
}

func PyInit__testmultiphase_export_raise(ts *ThreadState) Value {
	PyErr_SetString(ts, PyExc_SystemError, "bad export function")
	return NULL
}

func PyInit__testmultiphase_export_unreported_exception(ts *ThreadState) Value {
	PyErr_SetString(ts, PyExc_SystemError, "bad export function")
	return PyModuleDef_Init(ts, &testmultiphase_main_def)
}

func testmultiphase_createfunc_noop(ts *ThreadState, spec Value, def *PyModuleDef) Value {
	return PyModule_New(ts, "spam")
}

var testmultiphase_slots_multiple_create_slots = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_create, testmultiphase_createfunc_noop},
	{Py_mod_create, testmultiphase_createfunc_noop},
}

var testmultiphase_def_multiple_create_slots = TEST_MODULE_DEF("_testmultiphase_multiple_create_slots", testmultiphase_slots_multiple_create_slots, nil)

func testmultiphase_createfunc_null(ts *ThreadState, spec Value, def *PyModuleDef) Value {
	return NULL
}

var testmultiphase_slots_create_null = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_create, testmultiphase_createfunc_null},
}

var testmultiphase_def_create_null = TEST_MODULE_DEF("_testmultiphase_create_null", testmultiphase_slots_create_null, nil)

func testmultiphase_createfunc_raise(ts *ThreadState, spec Value, def *PyModuleDef) Value {
	PyErr_SetString(ts, PyExc_SystemError, "bad create function")
	return NULL
}

var testmultiphase_slots_create_raise = []PyModuleDef_SlotAny{
	{Py_mod_create, testmultiphase_createfunc_raise},
}

var testmultiphase_def_create_raise = TEST_MODULE_DEF("_testmultiphase_create_null", testmultiphase_slots_create_raise, nil)

func testmultiphase_createfunc_unreported_exception(ts *ThreadState, spec Value, def *PyModuleDef) Value {
	PyErr_SetString(ts, PyExc_SystemError, "bad create function")
	return PyModule_New(ts, "foo")
}

var testmultiphase_slots_create_unreported_exception = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_create, testmultiphase_createfunc_unreported_exception},
}

var testmultiphase_def_create_unreported_exception = TEST_MODULE_DEF("_testmultiphase_create_unreported_exception", testmultiphase_slots_create_unreported_exception, nil)

var testmultiphase_slots_nonmodule_with_exec_slots = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_create, testmultiphase_createfunc_nonmodule},
	{Py_mod_exec, testmultiphase_execfunc},
	{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

var testmultiphase_def_nonmodule_with_exec_slots = TEST_MODULE_DEF("_testmultiphase_nonmodule_with_exec_slots", testmultiphase_slots_nonmodule_with_exec_slots, nil)

func testmultiphase_execfunc_err(ts *ThreadState, mod Value) int {
	return -1
}

var testmultiphase_slots_exec_err = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_exec, testmultiphase_execfunc_err},
	{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

var testmultiphase_def_exec_err = TEST_MODULE_DEF("_testmultiphase_exec_err", testmultiphase_slots_exec_err, nil)

func testmultiphase_execfunc_raise(ts *ThreadState, spec Value) int {
	PyErr_SetString(ts, PyExc_SystemError, "bad exec function")
	return -1
}

var testmultiphase_slots_exec_raise = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_exec, testmultiphase_execfunc_raise},
	{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

var testmultiphase_def_exec_raise = TEST_MODULE_DEF("_testmultiphase_exec_raise", testmultiphase_slots_exec_raise, nil)

func testmultiphase_execfunc_unreported_exception(ts *ThreadState, mod Value) int {
	PyErr_SetString(ts, PyExc_SystemError, "bad exec function")
	return 0
}

var testmultiphase_slots_exec_unreported_exception = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_exec, testmultiphase_execfunc_unreported_exception},
	{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

var testmultiphase_def_exec_unreported_exception = TEST_MODULE_DEF("_testmultiphase_exec_unreported_exception", testmultiphase_slots_exec_unreported_exception, nil)

func testmultiphase_execfn_a1(ts *ThreadState, m Value) int {
	return PyModule_AddIntConstant(ts, m, "a", 1)
}
func testmultiphase_execfn_b2(ts *ThreadState, m Value) int {
	return PyModule_AddIntConstant(ts, m, "b", 2)
}
func testmultiphase_execfn_c3(ts *ThreadState, m Value) int {
	return PyModule_AddIntConstant(ts, m, "c", 3)
}

var testmultiphase_def_exec_multiple = PyModuleDef{
	MName: "_testmultiphase_exec_multiple",
	moduleDefTestcapi: moduleDefTestcapi{MSlotsAny: []PyModuleDef_SlotAny{
		{Py_mod_exec, testmultiphase_execfn_a1},
		{Py_mod_exec, testmultiphase_execfn_b2},
		{Py_mod_exec, testmultiphase_execfn_c3},
		{Py_mod_gil, Py_MOD_GIL_NOT_USED},
	}},
}

func testmultiphase_meth_state_access_exec(ts *ThreadState, m Value) int {
	if PyModule_GetState(ts, m) == nil {
		return -1
	}

	temp := PyType_FromModuleAndSlotSpec(ts, m, &testmultiphase_StateAccessType_spec, NULL)
	if PyModule_Add(ts, m, "StateAccessType", temp) != 0 {
		return -1
	}

	return 0
}

// (Its slots are in init.)
var testmultiphase_def_meth_state_access = PyModuleDef{
	MName: "_testmultiphase_meth_state_access",
	MDoc: "Module testing access" +
		" to state from methods.",
	moduleDefTestcapi: moduleDefTestcapi{MSize: sizeof_meth_state},
}

var testmultiphase_def_module_state_shared = PyModuleDef{
	MName:             "_test_module_state_shared",
	MDoc:              "Regression Test module for single-phase init.",
	moduleDefTestcapi: moduleDefTestcapi{MSize: -1},
}

func PyInit__test_module_state_shared(ts *ThreadState) Value {
	module := PyModule_Create(ts, &testmultiphase_def_module_state_shared)
	if module.IsNULL() {
		return NULL
	}

	if PyModule_AddObjectRef(ts, module, "Error", typeValue(PyExc_Exception)) < 0 {
		return NULL
	}
	return module
}

/* multiple interpreters support */

var testmultiphase_slots_multiple_multiple_interpreters_slots = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
	{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

var testmultiphase_def_multiple_multiple_interpreters_slots = TEST_MODULE_DEF("_testmultiphase_multiple_multiple_interpreters_slots", testmultiphase_slots_multiple_multiple_interpreters_slots, nil)

var testmultiphase_non_isolated_slots = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_exec, testmultiphase_execfunc},
	{Py_mod_multiple_interpreters, Py_MOD_MULTIPLE_INTERPRETERS_NOT_SUPPORTED},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

var testmultiphase_non_isolated_def = TEST_MODULE_DEF("_test_non_isolated", testmultiphase_non_isolated_slots, testexport_methods)

var testmultiphase_shared_gil_only_slots = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_exec, testmultiphase_execfunc},
	/* Note that Py_MOD_MULTIPLE_INTERPRETERS_SUPPORTED is the default.
	   We put it here explicitly to draw attention to the contrast
	   with Py_MOD_PER_INTERPRETER_GIL_SUPPORTED. */
	{Py_mod_multiple_interpreters, Py_MOD_MULTIPLE_INTERPRETERS_SUPPORTED},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

var testmultiphase_shared_gil_only_def = TEST_MODULE_DEF("_test_shared_gil_only", testmultiphase_shared_gil_only_slots, testexport_methods)

var testmultiphase_no_multiple_interpreter_slot_slots = []PyModuleDef_SlotAny{
	{Py_mod_abi, testmultiphase_abi_info},
	{Py_mod_exec, testmultiphase_execfunc},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

var testmultiphase_no_multiple_interpreter_slot_def = TEST_MODULE_DEF("_test_no_multiple_interpreter_slot", testmultiphase_no_multiple_interpreter_slot_slots, testexport_methods)

/* PyModExport_* hooks */

var testmultiphase_modexport_slots = []PySlot{
	PySlot_DATA(Py_mod_abi, testmultiphase_abi_info),
	PySlot_DATA(Py_mod_name, "_test_from_modexport"),
	PySlot_DATA(Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED),
	PySlot_DATA(Py_mod_gil, Py_MOD_GIL_NOT_USED),
}

func PyModExport__test_from_modexport(ts *ThreadState) []PySlot {
	return testmultiphase_modexport_slots
}

var testmultiphase_modexport_gil_used_slots = []PySlot{
	PySlot_DATA(Py_mod_abi, testmultiphase_abi_info),
	PySlot_DATA(Py_mod_name, "_test_from_modexport_gil_used"),
	PySlot_DATA(Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED),
	PySlot_DATA(Py_mod_gil, Py_MOD_GIL_USED),
}

func PyModExport__test_from_modexport_gil_used(ts *ThreadState) []PySlot {
	return testmultiphase_modexport_gil_used_slots
}

func PyModExport__test_from_modexport_null(ts *ThreadState) []PySlot {
	return nil
}

func PyModInit__test_from_modexport_null(ts *ThreadState) Value {
	// This is not called as fallback for failed PyModExport_*
	panic("orochi: PyInit_ fallback called") // assert(0)
}

func PyModExport__test_from_modexport_exception(ts *ThreadState) []PySlot {
	PyErr_SetString(ts, PyExc_ValueError, "failed as requested")
	return nil
}

func PyModInit__test_from_modexport_exception(ts *ThreadState) Value {
	// This is not called as fallback for failed PyModExport_*
	panic("orochi: PyInit_ fallback called") // assert(0)
}

func testmultiphase_modexport_create_string(ts *ThreadState, spec Value, def *PyModuleDef) Value {
	testmultiphase_assert(def == nil)
	return PyUnicode_FromString("is this \U0001f98b... a module?")
}

var testmultiphase_modexport_create_nonmodule_slots = []PySlot{
	PySlot_DATA(Py_mod_abi, testmultiphase_abi_info),
	PySlot_DATA(Py_mod_name, "_test_from_modexport_create_nonmodule"),
	PySlot_FUNC(Py_mod_create, testmultiphase_modexport_create_string),
	PySlot_DATA(Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED),
	PySlot_DATA(Py_mod_gil, Py_MOD_GIL_NOT_USED),
}

func PyModExport__test_from_modexport_create_nonmodule(ts *ThreadState) []PySlot {
	return testmultiphase_modexport_create_nonmodule_slots
}

var testmultiphase_modexport_create_nonmodule_gil_used_slots = []PySlot{
	PySlot_DATA(Py_mod_abi, testmultiphase_abi_info),
	PySlot_DATA(Py_mod_name, "_test_from_modexport_create_nonmodule"),
	PySlot_FUNC(Py_mod_create, testmultiphase_modexport_create_string),
	PySlot_DATA(Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED),
	PySlot_DATA(Py_mod_gil, Py_MOD_GIL_USED),
}

func PyModExport__test_from_modexport_create_nonmodule_gil_used(ts *ThreadState) []PySlot {
	return testmultiphase_modexport_create_nonmodule_gil_used_slots
}

var testmultiphase_modexport_empty_slots_slots = []PySlot{
	{},
}

func PyModExport__test_from_modexport_empty_slots(ts *ThreadState) []PySlot {
	return testmultiphase_modexport_empty_slots_slots
}

var testmultiphase_modexport_minimal_slots_slots = []PySlot{
	PySlot_DATA(Py_mod_abi, testmultiphase_abi_info),
}

func PyModExport__test_from_modexport_minimal_slots(ts *ThreadState) []PySlot {
	return testmultiphase_modexport_minimal_slots_slots
}

func testmultiphase_modexport_smoke_exec(ts *ThreadState, mod Value) int {
	// "magic" values 147 & 258 are expected in the test
	if PyModule_AddIntConstant(ts, mod, "number", 147) < 0 {
		return 0
	}
	state := testmultiphase_int_state(PyModule_GetState(ts, mod))
	if state == nil {
		return -1
	}
	*state = 258

	tp := PyType_FromModuleAndSlotSpec(ts, mod, &testmultiphase_StateAccessType_spec, NULL)
	if PyModule_Add(ts, mod, "Example", tp) < 0 {
		return -1
	}

	return 0
}

func testmultiphase_modexport_smoke_get_state_int(ts *ThreadState, mod Value) Value {
	state := testmultiphase_int_state(PyModule_GetState(ts, mod))
	if state == nil {
		return NULL
	}
	return PyLong_FromLong(int64(*state))
}

var testmultiphase_modexport_smoke_test_token byte

func testmultiphase_modexport_smoke_get_test_token(ts *ThreadState, mod Value) Value {
	return PyLong_FromVoidPtr(&testmultiphase_modexport_smoke_test_token)
}

func testmultiphase_modexport_get_minimal_slots(ts *ThreadState, mod Value) Value {
	/* Get the address of modexport_empty_slots.
	 * This method would be in the `_test_from_modexport_minimal_slots` module,
	 * if it had a methods slot.
	 */
	return PyLong_FromVoidPtr(testmultiphase_modexport_minimal_slots_slots)
}

func testmultiphase_modexport_smoke_free(ts *ThreadState, mod Value) {
	state := testmultiphase_int_state(PyModule_GetState(ts, mod))
	if state == nil {
		PyErr_FormatUnraisable(ts, "Exception ignored in module %R free", mod)
	}
	testmultiphase_assert(*state == 258)
}

var testmultiphase_modexport_smoke_methods = []PyMethodDef{
	{MlName: "get_state_int", MlMeth: methNoargs(testmultiphase_modexport_smoke_get_state_int), MlFlags: METH_NOARGS},
	{MlName: "get_test_token", MlMeth: methNoargs(testmultiphase_modexport_smoke_get_test_token), MlFlags: METH_NOARGS},
	{MlName: "get_modexport_minimal_slots", MlMeth: methNoargs(testmultiphase_modexport_get_minimal_slots), MlFlags: METH_NOARGS},
}

var testmultiphase_modexport_smoke_slots = []PySlot{
	PySlot_DATA(Py_mod_abi, testmultiphase_abi_info),
	PySlot_DATA(Py_mod_name, "_test_from_modexport_smoke"),
	PySlot_DATA(Py_mod_doc, "the expected docstring"),
	PySlot_FUNC(Py_mod_exec, testmultiphase_modexport_smoke_exec),
	PySlot_SIZE(Py_mod_state_size, 4),
	PySlot_STATIC_DATA(Py_mod_methods, testmultiphase_modexport_smoke_methods),
	PySlot_FUNC(Py_mod_state_free, testmultiphase_modexport_smoke_free),
	PySlot_DATA(Py_mod_token, &testmultiphase_modexport_smoke_test_token),
	PySlot_DATA(Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED),
	PySlot_DATA(Py_mod_gil, Py_MOD_GIL_NOT_USED),
}

func PyModExport__test_from_modexport_smoke(ts *ThreadState) []PySlot {
	return testmultiphase_modexport_smoke_slots
}

func init() {
	testtype_finalizer(testmultiphase_Example_finalize)

	testmultiphase_def_nonmodule.MSlotsAny = testmultiphase_slots_create_nonmodule
	testmultiphase_def_nonmodule_with_methods.MSlotsAny = testmultiphase_slots_create_nonmodule
	testmultiphase_def_meth_state_access.MSlotsAny = []PyModuleDef_SlotAny{
		{Py_mod_abi, testmultiphase_abi_info},
		{Py_mod_exec, testmultiphase_meth_state_access_exec},
		{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
		{Py_mod_gil, Py_MOD_GIL_NOT_USED},
	}

	testcapiLibrary("_testmultiphase", map[string]any{
		"PyInit__testmultiphase":                                      testmultiphase_def_init(&testmultiphase_main_def),
		"PyInit__testmultiphase_nonmodule":                            testmultiphase_def_init(&testmultiphase_def_nonmodule),
		"PyInit__testmultiphase_nonmodule_with_methods":               testmultiphase_def_init(&testmultiphase_def_nonmodule_with_methods),
		"PyInitU__testmultiphase_zkouka_naten_evc07gi8e":              testmultiphase_def_init(&testmultiphase_def_nonascii_latin),
		"PyInitU_eckzbwbhc6jpgzcx415x":                                testmultiphase_def_init(&testmultiphase_def_nonascii_kana),
		"PyInit_x":                                                    testmultiphase_def_init(&testmultiphase_main_def), // Module with a single-character name
		"PyInit__testmultiphase_null_slots":                           testmultiphase_def_init(&testmultiphase_null_slots_def),
		"PyInit__testmultiphase_bad_slot_large":                       testmultiphase_def_init(&testmultiphase_def_bad_large),
		"PyInit__testmultiphase_bad_slot_negative":                    testmultiphase_def_init(&testmultiphase_def_bad_negative),
		"PyInit__testmultiphase_create_int_with_state":                testmultiphase_def_init(&testmultiphase_def_create_int_with_state),
		"PyInit__testmultiphase_negative_size":                        testmultiphase_def_init(&testmultiphase_def_negative_size),
		"PyInit__testmultiphase_export_uninitialized":                 PyInit__testmultiphase_export_uninitialized,
		"PyInit__testmultiphase_export_null":                          PyInit__testmultiphase_export_null,
		"PyInit__testmultiphase_export_raise":                         PyInit__testmultiphase_export_raise,
		"PyInit__testmultiphase_export_unreported_exception":          PyInit__testmultiphase_export_unreported_exception,
		"PyInit__testmultiphase_multiple_create_slots":                testmultiphase_def_init(&testmultiphase_def_multiple_create_slots),
		"PyInit__testmultiphase_create_null":                          testmultiphase_def_init(&testmultiphase_def_create_null),
		"PyInit__testmultiphase_create_raise":                         testmultiphase_def_init(&testmultiphase_def_create_raise),
		"PyInit__testmultiphase_create_unreported_exception":          testmultiphase_def_init(&testmultiphase_def_create_unreported_exception),
		"PyInit__testmultiphase_nonmodule_with_exec_slots":            testmultiphase_def_init(&testmultiphase_def_nonmodule_with_exec_slots),
		"PyInit__testmultiphase_exec_err":                             testmultiphase_def_init(&testmultiphase_def_exec_err),
		"PyInit__testmultiphase_exec_raise":                           testmultiphase_def_init(&testmultiphase_def_exec_raise),
		"PyInit__testmultiphase_exec_unreported_exception":            testmultiphase_def_init(&testmultiphase_def_exec_unreported_exception),
		"PyInit__testmultiphase_exec_multiple":                        testmultiphase_def_init(&testmultiphase_def_exec_multiple),
		"PyInit__testmultiphase_meth_state_access":                    testmultiphase_def_init(&testmultiphase_def_meth_state_access),
		"PyInit__test_module_state_shared":                            PyInit__test_module_state_shared,
		"PyInit__testmultiphase_multiple_multiple_interpreters_slots": testmultiphase_def_init(&testmultiphase_def_multiple_multiple_interpreters_slots),
		"PyInit__test_non_isolated":                                   testmultiphase_def_init(&testmultiphase_non_isolated_def),
		"PyInit__test_shared_gil_only":                                testmultiphase_def_init(&testmultiphase_shared_gil_only_def),
		"PyInit__test_no_multiple_interpreter_slot":                   testmultiphase_def_init(&testmultiphase_no_multiple_interpreter_slot_def),
		"PyModExport__test_from_modexport":                            PyModExport__test_from_modexport,
		"PyModExport__test_from_modexport_gil_used":                   PyModExport__test_from_modexport_gil_used,
		"PyModExport__test_from_modexport_null":                       PyModExport__test_from_modexport_null,
		"PyModInit__test_from_modexport_null":                         PyModInit__test_from_modexport_null,
		"PyModExport__test_from_modexport_exception":                  PyModExport__test_from_modexport_exception,
		"PyModInit__test_from_modexport_exception":                    PyModInit__test_from_modexport_exception,
		"PyModExport__test_from_modexport_create_nonmodule":           PyModExport__test_from_modexport_create_nonmodule,
		"PyModExport__test_from_modexport_create_nonmodule_gil_used":  PyModExport__test_from_modexport_create_nonmodule_gil_used,
		"PyModExport__test_from_modexport_empty_slots":                PyModExport__test_from_modexport_empty_slots,
		"PyModExport__test_from_modexport_minimal_slots":              PyModExport__test_from_modexport_minimal_slots,
		"PyModExport__test_from_modexport_smoke":                      PyModExport__test_from_modexport_smoke,
	})
}
