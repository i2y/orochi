//go:build testcapi

// Translates Modules/_testcapi/heaptype.c of CPython 3.15.3: the heap types
// of _testcapi, and the functions that make some.
//
// orochi: how this differs from CPython:
//   - The instances have memory of their own (typeslots_testcapi.go), which
//     the functions read and write at the offsets of the C structs.
//   - The functions tp_dealloc, which only free the instance, are left out:
//     heapgcctype_dealloc, heapctype_dealloc, heapctypewithdict_dealloc,
//     heapmanaged_dealloc, heapctypewithmanagedweakref_dealloc,
//     heapctypewithweakref_dealloc, heapctypesetattr_dealloc and
//     HeapCCollection_dealloc. So PyType_GetSlot gives no Py_tp_dealloc for
//     these types. The functions tp_traverse and tp_clear are kept, and
//     nothing calls them.
//   - heapctypesubclasswithfinalizer_finalize runs when Go's collector has
//     found the object, and the reference counts that it stores are one less
//     than those of sys.getrefcount, which counts its argument, and which
//     orochi does not really count (sys_getrefcount_impl).
//   - test_type_from_ephemeral_spec does not free the memory of its spec: it
//     overwrites the spec and its slots.
//   - An assert of C that fails panics; those of the _DuringGC twins of a
//     function that is one in orochi are left out.
//   - The specs HeapCTypeWithBasesSlot_spec, HeapCTypeWithBasesSlotNone_spec
//     and MinimalType_spec, which C completes at run time, are made by the
//     function that uses them.

package vm

import "unsafe"

// testtype_assert is the assert of the C files about types.
func testtype_assert(ok bool) {
	if !ok {
		panic("orochi: an assertion of a test module failed")
	}
}

/* Tests for heap types (PyType_From*) */

func pytype_fromspec_meta(ts *ThreadState, self, meta Value) Value {
	if !PyType_Check(meta) {
		PyErr_SetString(ts,
			PyExc_TypeError,
			"pytype_fromspec_meta: must be invoked with a type argument!")
		return NULL
	}

	HeapCTypeViaMetaclass_spec := PyType_SlotSpec{
		Name:      "_testcapi.HeapCTypeViaMetaclass",
		Basicsize: sizeofPyObject,
		Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		Slots:     testcapi_empty_type_slots,
	}

	return PyType_FromMetaclass(ts,
		asType(meta), NULL, &HeapCTypeViaMetaclass_spec, NULL)
}

// The sizes of C's structs.
const (
	sizeofPyObject         = 16
	sizeofPyVarObject      = 24
	sizeofPyLongObject     = 32 // PyObject_HEAD, lv_tag and one digit
	sizeofPyHeapTypeObject = 944
	sizeofPyMemberDef      = 40
)

var testcapi_empty_type_slots = []PyType_Slot{
	{0, nil},
}

var testcapi_MinimalMetaclass_spec = PyType_SlotSpec{
	Name:      "_testcapi.MinimalMetaclass",
	Basicsize: sizeofPyHeapTypeObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots:     testcapi_empty_type_slots,
}

// testcapi_MinimalType_spec returns MinimalType_spec, whose basicsize a test
// updates.
func testcapi_MinimalType_spec(basicsize int) *PyType_SlotSpec {
	return &PyType_SlotSpec{
		Name:      "_testcapi.MinimalSpecType",
		Basicsize: basicsize,
		Flags:     Py_TPFLAGS_DEFAULT,
		Slots:     testcapi_empty_type_slots,
	}
}

// testcapi_new_class is PyObject_CallFunction(metaclass, "s(){}", name).
func testcapi_new_class(ts *ThreadState, metaclass Value, name string) Value {
	return PyObject_CallFunctionObjArgs(ts, metaclass, PyUnicode_FromString(name), PyTuple_Pack(), PyDict_New())
}

func test_from_spec_metatype_inheritance(ts *ThreadState, self Value) Value {
	metaclass := PyType_FromSpecWithBases(ts, &testcapi_MinimalMetaclass_spec, typeValue(&PyType_Type))
	if metaclass.IsNULL() {
		return NULL
	}
	class := testcapi_new_class(ts, metaclass, "TestClass")
	if class.IsNULL() {
		return NULL
	}

	new := PyType_FromSpecWithBases(ts, testcapi_MinimalType_spec(asType(class).TpBasicsize), class)
	if new.IsNULL() {
		return NULL
	}
	if Py_TYPE(new) != asType(metaclass) {
		PyErr_SetString(ts, PyExc_AssertionError,
			"Metaclass not set properly!")
		return NULL
	}

	/* Assert that __subclasses__ is updated */
	subclasses := PyObject_CallMethodNoArgs(ts, class, PyUnicode_FromString("__subclasses__"))
	if subclasses.IsNULL() {
		return NULL
	}
	r := PySequence_Contains(ts, subclasses, new)
	if r < 0 {
		return NULL
	}
	if r == 0 {
		PyErr_SetString(ts, PyExc_AssertionError,
			"subclasses not set properly!")
		return NULL
	}

	return Py_None
}

func test_from_spec_invalid_metatype_inheritance(ts *ThreadState, self Value) Value {
	metaclass_a := PyType_FromSpecWithBases(ts, &testcapi_MinimalMetaclass_spec, typeValue(&PyType_Type))
	if metaclass_a.IsNULL() {
		return NULL
	}
	metaclass_b := PyType_FromSpecWithBases(ts, &testcapi_MinimalMetaclass_spec, typeValue(&PyType_Type))
	if metaclass_b.IsNULL() {
		return NULL
	}
	class_a := testcapi_new_class(ts, metaclass_a, "TestClassA")
	if class_a.IsNULL() {
		return NULL
	}

	class_b := testcapi_new_class(ts, metaclass_b, "TestClassB")
	if class_b.IsNULL() {
		return NULL
	}

	bases := PyTuple_Pack(class_a, class_b)

	/*
	 * The following should raise a TypeError due to a MetaClass conflict.
	 */
	new := PyType_FromSpecWithBases(ts, testcapi_MinimalType_spec(0), bases)
	if !new.IsNULL() {
		PyErr_SetString(ts, PyExc_AssertionError,
			"MetaType conflict not recognized by PyType_FromSpecWithBases")
		return NULL
	}

	// Assert that the correct exception was raised
	if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
		exc := PyErr_GetRaisedException(ts)
		args := PyException_GetArgs(exc)
		if !PyTuple_Check(args) || len(asTuple(args).ObItem) != 1 {
			PyErr_SetString(ts, PyExc_AssertionError,
				"TypeError args are not a one-tuple")
			return NULL
		}
		message := asTuple(args).ObItem[0]
		meta_error_string := PyUnicode_FromString("metaclass conflict:")
		res := PyUnicode_Contains(ts, message, meta_error_string)
		if res < 0 {
			return NULL
		}
		if res == 0 {
			PyErr_SetString(ts, PyExc_AssertionError,
				"TypeError did not include expected message.")
			return NULL
		}
		return Py_None
	}
	return NULL
}

func testcapi_simple_str(ts *ThreadState, self Value) Value {
	return PyUnicode_FromString("<test>")
}

func test_type_from_ephemeral_spec(ts *ThreadState, self Value) Value {
	// Test that a heap type can be created from a spec that's later deleted
	// (along with all its contents).
	// All necessary data must be copied and held by the class
	slots := []PyType_Slot{
		{Py_tp_str, testcapi_simple_str},
		{Py_tp_doc, "a test class"},
		{0, nil},
	}
	spec := &PyType_SlotSpec{
		Name:      "testcapi._Test",
		Basicsize: sizeofPyObject,
		Itemsize:  0,
		Flags:     Py_TPFLAGS_DEFAULT,
		Slots:     slots,
	}

	/* create the class */

	class := PyType_FromSpec(ts, spec)
	if class.IsNULL() {
		return NULL
	}

	/* deallocate the spec (and all contents) */

	*spec = PyType_SlotSpec{}
	clear(slots)

	/* check that everything works */

	class_tp := asType(class)
	testtype_assert(class_tp.TpName == "testcapi._Test")
	testtype_assert(PyUnicode_AsUTF8(class_tp.HtName) == "_Test")
	testtype_assert(PyUnicode_AsUTF8(class_tp.HtQualname) == "_Test")
	testtype_assert(class_tp.TpDoc == "a test class")

	// call and check __str__
	instance := PyObject_CallNoArgs(ts, class)
	if instance.IsNULL() {
		return NULL
	}
	obj := PyObject_Str(ts, instance)
	if obj.IsNULL() {
		return NULL
	}
	testtype_assert(PyUnicode_AsUTF8(asStr(obj)) == "<test>")

	return Py_None
}

var testcapi_repeated_doc_slots_spec = PyType_SlotSpec{
	Name:      "RepeatedDocSlotClass",
	Basicsize: sizeofPyObject,
	Slots: []PyType_Slot{
		{Py_tp_doc, "A class used for tests·"},
		{Py_tp_doc, "A class used for tests"},
		{0, nil},
	},
}

// (offsetof(HeapCTypeWithDataObject, data) is 16.)
var testcapi_members_to_repeat = []PyMemberDef{
	PyMember_Def("Py_T_INT", Py_T_INT, 16, 0, ""),
}

var testcapi_repeated_members_slots_spec = PyType_SlotSpec{
	Name:      "RepeatedMembersSlotClass",
	Basicsize: 24,
	Slots: []PyType_Slot{
		{Py_tp_members, testcapi_members_to_repeat},
		{Py_tp_members, testcapi_members_to_repeat},
		{0, nil},
	},
}

func create_type_from_repeated_slots(ts *ThreadState, self, variant_obj Value) Value {
	class := NULL
	variant := int32(PyLong_AsLong(ts, variant_obj))
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	switch variant {
	case 0:
		class = PyType_FromSpec(ts, &testcapi_repeated_doc_slots_spec)
	case 1:
		class = PyType_FromSpec(ts, &testcapi_repeated_members_slots_spec)
	default:
		PyErr_SetString(ts, PyExc_ValueError, "bad test variant")
	}
	return class
}

func make_immutable_type_with_base(ts *ThreadState, self, base Value) Value {
	testtype_assert(PyType_Check(base))
	return PyType_FromSpecWithBases(ts, &PyType_SlotSpec{
		Name:      "ImmutableSubclass",
		Basicsize: asType(base).TpBasicsize,
		Slots:     testcapi_empty_type_slots,
		Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE,
	}, base)
}

func make_type_with_base(ts *ThreadState, self, base Value) Value {
	testtype_assert(PyType_Check(base))
	return PyType_FromSpecWithBases(ts, &PyType_SlotSpec{
		Name:      "_testcapi.Subclass",
		Basicsize: asType(base).TpBasicsize,
		Slots:     testcapi_empty_type_slots,
		Flags:     Py_TPFLAGS_DEFAULT,
	}, base)
}

func pyobject_getitemdata(ts *ThreadState, self, o Value) Value {
	pointer := PyObject_GetItemData(ts, o)
	if pointer == nil {
		return NULL
	}
	return PyLong_FromVoidPtr(pointer)
}

// testcapi_DefaultTokenTest_spec is the static spec of
// create_type_with_token.
var testcapi_DefaultTokenTest_spec = PyType_SlotSpec{
	Name:  "_testcapi.DefaultTokenTest",
	Flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots: []PyType_Slot{
		{Py_tp_token, Py_TP_USE_SPEC},
		{0, nil},
	},
}

func create_type_with_token(ts *ThreadState, module Value, args *TupleObject) Value {
	var name string
	var py_token Value
	if !PyArg_ParseTuple(ts, args, "sO", &name, &py_token) {
		return NULL
	}
	var token any = PyLong_AsVoidPtr(ts, py_token)
	if voidPtr(token) == voidPtr(Py_TP_USE_SPEC) {
		// Py_TP_USE_SPEC requires the spec that at least outlives the class
		spec := &testcapi_DefaultTokenTest_spec
		typ := PyType_FromMetaclass(ts, nil, NULL, spec, NULL)
		if typ.IsNULL() {
			return NULL
		}
		token = PyType_GetSlot(asType(typ), Py_tp_token)
		testtype_assert(PyErr_Occurred(ts) == nil)
		if voidPtr(token) != voidPtr(spec) {
			PyErr_SetString(ts, PyExc_AssertionError,
				"failed to convert token from Py_TP_USE_SPEC")
			return NULL
		}
	}
	// Test non-NULL token that must also outlive the class
	return PyType_FromMetaclass(ts, nil, module, &PyType_SlotSpec{
		Name:  name,
		Flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		Slots: []PyType_Slot{
			{Py_tp_token, token},
			{0, nil},
		},
	}, NULL)
}

func get_tp_token(ts *ThreadState, self, typ Value) Value {
	token := PyType_GetSlot(asType(typ), Py_tp_token)
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromVoidPtr(token)
}

func pytype_getbasebytoken(ts *ThreadState, self Value, args *TupleObject) Value {
	var typ, py_token, use_mro, need_result Value
	if !PyArg_ParseTuple(ts, args, "OOOO",
		&typ, &py_token, &use_mro, &need_result) {
		return NULL
	}

	if !Is(use_mro, Py_True) {
		// Test internal detail: PyType_GetBaseByToken works even with
		// types that are only partially initialized (or torn down):
		// if tp_mro=NULL we fall back to tp_bases.
		testtype_assert(PyType_Check(typ))
		mro_save := asType(typ).TpMro
		asType(typ).TpMro = nil
		defer func() { asType(typ).TpMro = mro_save }()
	}
	token := PyLong_AsVoidPtr(ts, py_token)
	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	var result_duringgc *TypeObject
	ret_duringgc := PyType_GetBaseByToken_DuringGC(
		typ, token, &result_duringgc)
	testtype_assert(PyErr_Occurred(ts) == nil)

	var result *TypeObject
	var ret int
	if Is(need_result, Py_True) {
		ret = PyType_GetBaseByToken(ts, typ, token, &result)
		testtype_assert(result == result_duringgc)
	} else {
		ret = PyType_GetBaseByToken(ts, typ, token, nil)
	}
	testtype_assert(ret == ret_duringgc)

	if ret < 0 {
		testtype_assert(result == nil)
		return NULL
	}
	py_result := Py_None
	if result != nil {
		py_result = typeValue(result)
	}
	return PyTuple_Pack(PyLong_FromLong(int64(ret)), py_result)
}

func pytype_getmodulebydef(ts *ThreadState, self, typ Value) Value {
	mod := PyType_GetModuleByDef(ts, asType(typ), &testcapi_module.def)
	testtype_assert(Is(mod, PyType_GetModuleByToken_DuringGC(asType(typ), &testcapi_module.def)))
	return mod
}

func pytype_getmodulebytoken(ts *ThreadState, self Value, args *TupleObject) Value {
	var typ, py_token Value
	if !PyArg_ParseTuple(ts, args, "OO", &typ, &py_token) {
		return NULL
	}
	token := PyLong_AsVoidPtr(ts, py_token)
	if token == 0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	result := PyType_GetModuleByToken(ts, asType(typ), token)
	testtype_assert(Is(result, PyType_GetModuleByToken_DuringGC(asType(typ), token)))
	return result
}

func create_heapctype_with_none_bases_slot(ts *ThreadState, self Value) Value {
	return PyType_FromSpec(ts, &PyType_SlotSpec{
		Name:      "_testcapi.HeapCTypeWithBasesSlotNone",
		Basicsize: sizeofPyObject,
		Flags:     Py_TPFLAGS_DEFAULT,
		Slots: []PyType_Slot{
			{Py_tp_bases, Py_None},
			{0, nil},
		},
	})
}

const testcapi_heapdocctype__doc__ = "HeapDocCType(arg1, arg2)\n" +
	"--\n" +
	"\n" +
	"somedoc"

var testcapi_HeapDocCType_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapDocCType",
	Basicsize: sizeofPyObject,
	Flags:     Py_TPFLAGS_DEFAULT,
	Slots: []PyType_Slot{
		{Py_tp_doc, testcapi_heapdocctype__doc__},
		{0, nil},
	},
}

var testcapi_NullTpDocType_spec = PyType_SlotSpec{
	Name:      "_testcapi.NullTpDocType",
	Basicsize: sizeofPyObject,
	Flags:     Py_TPFLAGS_DEFAULT,
	Slots: []PyType_Slot{
		{Py_tp_doc, nil},
		{0, nil},
	},
}

const testcapi_heapgctype__doc__ = "A heap type with GC, and with overridden dealloc.\n\n" +
	"The 'value' attribute is set to 10 in __init__."

// HeapCTypeObject is {PyObject_HEAD; int value;}.
const (
	sizeofHeapCTypeObject        = 24
	offsetof_HeapCTypeObject_val = 16
)

// testcapi_int is the int at offset of the memory of op.
func testcapi_int(op Value, offset int) *int32 { return (*int32)(typeDataAt(op, offset, 4)) }

// testcapi_long is the long at offset of the memory of op.
func testcapi_long(op Value, offset int) *int64 { return (*int64)(typeDataAt(op, offset, 8)) }

var testcapi_heapctype_members = []PyMemberDef{
	PyMember_Def("value", Py_T_INT, offsetof_HeapCTypeObject_val, 0, ""),
}

func testcapi_heapctype_init(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	*testcapi_int(self, offsetof_HeapCTypeObject_val) = 10
	return 0
}

func testcapi_heapgcctype_traverse(op Value, visit func(Value) int) int {
	return visit(typeValue(Py_TYPE(op)))
}

var testcapi_HeapGcCType_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapGcCType",
	Basicsize: sizeofHeapCTypeObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
	Slots: []PyType_Slot{
		{Py_tp_init, testcapi_heapctype_init},
		{Py_tp_members, testcapi_heapctype_members},
		{Py_tp_traverse, testcapi_heapgcctype_traverse},
		{Py_tp_doc, testcapi_heapgctype__doc__},
		{0, nil},
	},
}

const testcapi_heapctype__doc__ = "A heap type without GC, but with overridden dealloc.\n\n" +
	"The 'value' attribute is set to 10 in __init__."

var testcapi_HeapCType_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCType",
	Basicsize: sizeofHeapCTypeObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots: []PyType_Slot{
		{Py_tp_init, testcapi_heapctype_init},
		{Py_tp_members, testcapi_heapctype_members},
		{Py_tp_doc, testcapi_heapctype__doc__},
		{0, nil},
	},
}

const testcapi_heapctypesubclass__doc__ = "Subclass of HeapCType, without GC.\n\n" +
	"__init__ sets the 'value' attribute to 10 and 'value2' to 20."

// HeapCTypeSubclassObject is {HeapCTypeObject base; int value2;}.
const (
	sizeofHeapCTypeSubclassObject           = 32
	offsetof_HeapCTypeSubclassObject_value2 = 24
)

func testcapi_heapctypesubclass_init(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	/* Call __init__ of the superclass */
	if testcapi_heapctype_init(ts, self, args, kwargs) < 0 {
		return -1
	}
	/* Initialize additional element */
	*testcapi_int(self, offsetof_HeapCTypeSubclassObject_value2) = 20
	return 0
}

var testcapi_heapctypesubclass_members = []PyMemberDef{
	PyMember_Def("value2", Py_T_INT, offsetof_HeapCTypeSubclassObject_value2, 0, ""),
}

var testcapi_HeapCTypeSubclass_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeSubclass",
	Basicsize: sizeofHeapCTypeSubclassObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots: []PyType_Slot{
		{Py_tp_init, testcapi_heapctypesubclass_init},
		{Py_tp_members, testcapi_heapctypesubclass_members},
		{Py_tp_doc, testcapi_heapctypesubclass__doc__},
		{0, nil},
	},
}

const testcapi_heapctypewithbuffer__doc__ = "Heap type with buffer support.\n\n" +
	"The buffer is set to [b'1', b'2', b'3', b'4']"

// HeapCTypeWithBufferObject is {HeapCTypeObject base; char buffer[4];}.
const (
	sizeofHeapCTypeWithBufferObject           = 32
	offsetof_HeapCTypeWithBufferObject_buffer = 24
)

func testcapi_heapctypewithbuffer_getbuffer(ts *ThreadState, op Value, view *Py_buffer, flags int) int {
	buffer := (*[4]byte)(typeDataAt(op, offsetof_HeapCTypeWithBufferObject_buffer, 4))
	*buffer = [4]byte{'1', '2', '3', '4'}
	return PyBuffer_FillInfo(ts,
		view, op, buffer[:], 1, flags)
}

func testcapi_heapctypewithbuffer_releasebuffer(ts *ThreadState, op Value, view *Py_buffer) {
	testtype_assert(Is(view.Obj, op))
}

var testcapi_HeapCTypeWithBuffer_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeWithBuffer",
	Basicsize: sizeofHeapCTypeWithBufferObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots: []PyType_Slot{
		{Py_bf_getbuffer, testcapi_heapctypewithbuffer_getbuffer},
		{Py_bf_releasebuffer, testcapi_heapctypewithbuffer_releasebuffer},
		{Py_tp_doc, testcapi_heapctypewithbuffer__doc__},
		{0, nil},
	},
}

const testcapi_heapctypesubclasswithfinalizer__doc__ = "Subclass of HeapCType with a finalizer that reassigns __class__.\n\n" +
	"__class__ is set to plain HeapCTypeSubclass during finalization.\n" +
	"__init__ sets the 'value' attribute to 10 and 'value2' to 20."

func testcapi_heapctypesubclasswithfinalizer_init(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	base := PyType_GetSlot(Py_TYPE(self), Py_tp_base).(*TypeObject)
	base_init := PyType_GetSlot(base, Py_tp_init).(initproc)
	base_init(ts, self, args, kwargs)
	return 0
}

func testcapi_heapctypesubclasswithfinalizer_finalize(ts *ThreadState, self Value) {
	/* Save the current exception, if any. */
	exc := PyErr_GetRaisedException(ts)

	func() {
		m := PyType_GetModule(ts, Py_TYPE(self))
		if m.IsNULL() {
			return
		}
		oldtype := PyObject_GetAttrString(ts, m, "HeapCTypeSubclassWithFinalizer")
		if oldtype.IsNULL() {
			return
		}
		newtype := PyObject_GetAttrString(ts, m, "HeapCTypeSubclass")
		if newtype.IsNULL() {
			return
		}

		if PyObject_SetAttrString(ts, self, "__class__", newtype) < 0 {
			return
		}
		for _, typ := range [2]Value{oldtype, newtype} {
			refcnt := PyLong_FromSsize_t(sys_getrefcount_impl(ts, NULL, typ) - 1)
			if PyObject_SetAttrString(ts, typ, "refcnt_in_del", refcnt) < 0 {
				return
			}
		}
	}()

	/* Restore the saved exception. */
	PyErr_SetRaisedException(ts, exc)
}

var testcapi_HeapCTypeSubclassWithFinalizer_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeSubclassWithFinalizer",
	Basicsize: sizeofHeapCTypeSubclassObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_FINALIZE,
	Slots: []PyType_Slot{
		{Py_tp_init, testcapi_heapctypesubclasswithfinalizer_init},
		{Py_tp_members, testcapi_heapctypesubclass_members},
		{Py_tp_finalize, testcapi_heapctypesubclasswithfinalizer_finalize},
		{Py_tp_doc, testcapi_heapctypesubclasswithfinalizer__doc__},
		{0, nil},
	},
}

var testcapi_HeapCTypeMetaclass_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeMetaclass",
	Basicsize: sizeofPyHeapTypeObject,
	Itemsize:  sizeofPyMemberDef,
	Flags:     Py_TPFLAGS_DEFAULT,
	Slots:     testcapi_empty_type_slots,
}

func testcapi_heap_ctype_metaclass_custom_tp_new(ts *ThreadState, tp *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return PyType_Type.TpNew(ts, tp, args, kwargs)
}

var testcapi_HeapCTypeMetaclassCustomNew_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeMetaclassCustomNew",
	Basicsize: sizeofPyHeapTypeObject,
	Itemsize:  sizeofPyMemberDef,
	Flags:     Py_TPFLAGS_DEFAULT,
	Slots: []PyType_Slot{
		{Py_tp_new, testcapi_heap_ctype_metaclass_custom_tp_new},
		{0, nil},
	},
}

var testcapi_HeapCTypeMetaclassNullNew_spec = PyType_SlotSpec{
	Name:  "_testcapi.HeapCTypeMetaclassNullNew",
	Flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION,
	Slots: testcapi_empty_type_slots,
}

// HeapCTypeWithDictObject is {PyObject_HEAD; PyObject *dict;}.
const (
	sizeofHeapCTypeWithDictObject         = 24
	offsetof_HeapCTypeWithDictObject_dict = 16
)

var testcapi_heapctypewithdict_getsetlist = []PyGetSetDef{
	{Name: "__dict__", Get: PyObject_GenericGetDict, Set: PyObject_GenericSetDict},
}

var testcapi_HeapCTypeWithDict_slots = []PyType_Slot{
	{Py_tp_members, []PyMemberDef{
		PyMember_Def("dictobj", _Py_T_OBJECT, offsetof_HeapCTypeWithDictObject_dict, 0, ""),
		PyMember_Def("__dictoffset__", Py_T_PYSSIZET, offsetof_HeapCTypeWithDictObject_dict, Py_READONLY, ""),
	}},
	{Py_tp_getset, testcapi_heapctypewithdict_getsetlist},
	{0, nil},
}

var testcapi_HeapCTypeWithDict_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeWithDict",
	Basicsize: sizeofHeapCTypeWithDictObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots:     testcapi_HeapCTypeWithDict_slots,
}

var testcapi_HeapCTypeWithDict2_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeWithDict2",
	Basicsize: sizeofHeapCTypeWithDictObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots:     testcapi_HeapCTypeWithDict_slots,
}

func testcapi_heapmanaged_traverse(self Value, visit func(Value) int) int {
	if r := visit(typeValue(Py_TYPE(self))); r != 0 {
		return r
	}
	// PyObject_VisitManagedDict
	if dictptr := _PyObject_GetDictPtr(self); dictptr != nil && *dictptr != nil {
		return visit((*dictptr).value())
	}
	return 0
}

func testcapi_heapmanaged_clear(self Value) int {
	// PyObject_ClearManagedDict
	if dictptr := _PyObject_GetDictPtr(self); dictptr != nil {
		*dictptr = nil
	}
	return 0
}

var testcapi_HeapCTypeWithManagedDict_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeWithManagedDict",
	Basicsize: sizeofPyObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_MANAGED_DICT,
	Slots: []PyType_Slot{
		{Py_tp_traverse, testcapi_heapmanaged_traverse},
		{Py_tp_getset, testcapi_heapctypewithdict_getsetlist},
		{Py_tp_clear, testcapi_heapmanaged_clear},
		{0, nil},
	},
}

var testcapi_HeapCTypeWithManagedWeakref_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeWithManagedWeakref",
	Basicsize: sizeofPyObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_MANAGED_WEAKREF,
	Slots: []PyType_Slot{
		{Py_tp_traverse, testcapi_heapgcctype_traverse},
		{Py_tp_getset, testcapi_heapctypewithdict_getsetlist},
		{0, nil},
	},
}

var testcapi_HeapCTypeWithNegativeDict_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeWithNegativeDict",
	Basicsize: sizeofHeapCTypeWithDictObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots: []PyType_Slot{
		{Py_tp_members, []PyMemberDef{
			PyMember_Def("dictobj", _Py_T_OBJECT, offsetof_HeapCTypeWithDictObject_dict, 0, ""),
			PyMember_Def("__dictoffset__", Py_T_PYSSIZET, -pointerSize, Py_READONLY, ""),
		}},
		{Py_tp_getset, testcapi_heapctypewithdict_getsetlist},
		{0, nil},
	},
}

// HeapCTypeWithWeakrefObject is {PyObject_HEAD; PyObject *weakreflist;}.
const (
	sizeofHeapCTypeWithWeakrefObject                = 24
	offsetof_HeapCTypeWithWeakrefObject_weakreflist = 16
)

var testcapi_HeapCTypeWithWeakref_slots = []PyType_Slot{
	{Py_tp_members, []PyMemberDef{
		PyMember_Def("weakreflist", _Py_T_OBJECT, offsetof_HeapCTypeWithWeakrefObject_weakreflist, 0, ""),
		PyMember_Def("__weaklistoffset__", Py_T_PYSSIZET,
			offsetof_HeapCTypeWithWeakrefObject_weakreflist, Py_READONLY, ""),
	}},
	{0, nil},
}

var testcapi_HeapCTypeWithWeakref_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeWithWeakref",
	Basicsize: sizeofHeapCTypeWithWeakrefObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots:     testcapi_HeapCTypeWithWeakref_slots,
}

var testcapi_HeapCTypeWithWeakref2_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeWithWeakref2",
	Basicsize: sizeofHeapCTypeWithWeakrefObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots:     testcapi_HeapCTypeWithWeakref_slots,
}

const testcapi_heapctypesetattr__doc__ = "A heap type without GC, but with overridden __setattr__.\n\n" +
	"The 'value' attribute is set to 10 in __init__ and updated via attribute setting."

// HeapCTypeSetattrObject is {PyObject_HEAD; long value;}.
const (
	sizeofHeapCTypeSetattrObject          = 24
	offsetof_HeapCTypeSetattrObject_value = 16
)

func testcapi_heapctypesetattr_init(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	*testcapi_long(self, offsetof_HeapCTypeSetattrObject_value) = 10
	return 0
}

func testcapi_heapctypesetattr_setattro(ts *ThreadState, op Value, attr *StrObject, value Value) int {
	self_value := testcapi_long(op, offsetof_HeapCTypeSetattrObject_value)
	svalue := PyUnicode_FromString("value")
	eq := PyObject_RichCompareBool(ts, svalue, attr.value(), Py_EQ)
	if eq < 0 {
		return -1
	}
	if eq == 0 {
		return PyObject_GenericSetAttr(ts, op, attr, value)
	}
	if value.IsNULL() {
		*self_value = 0
		return 0
	}
	ivalue := PyNumber_Long(ts, value)
	if ivalue.IsNULL() {
		return -1
	}
	v := PyLong_AsLong(ts, ivalue)
	if v == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	*self_value = v
	return 0
}

var testcapi_HeapCTypeSetattr_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeSetattr",
	Basicsize: sizeofHeapCTypeSetattrObject,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots: []PyType_Slot{
		{Py_tp_init, testcapi_heapctypesetattr_init},
		{Py_tp_members, []PyMemberDef{
			PyMember_Def("pvalue", Py_T_LONG, offsetof_HeapCTypeSetattrObject_value, 0, ""),
		}},
		{Py_tp_setattro, testcapi_heapctypesetattr_setattro},
		{Py_tp_doc, testcapi_heapctypesetattr__doc__},
		{0, nil},
	},
}

/*
 * The code below is for a test that uses PyType_FromSpec API to create a heap
 * type that simultaneously exposes
 *
 * - A regular __new__ / __init__ constructor pair
 * - A vector call handler in the type object
 *
 * A general requirement of vector call implementations is that they should
 * behave identically (except being potentially faster). The example below
 * deviates from this rule by initializing the instance with a different value.
 * This is only done here only so that we can see which path was taken and is
 * strongly discouraged in other cases.
 */

// HeapCTypeVectorcallObject is {PyObject_HEAD; long value;}.
const (
	sizeofHeapCTypeVectorcallObject          = 24
	offsetof_HeapCTypeVectorcallObject_value = 16
)

func testcapi_heapctype_vectorcall_vectorcall(ts *ThreadState, self Value,
	args_in []Value,
	kwargs_in *TupleObject) Value {
	if kwargs_in != nil || len(args_in) != 0 {
		return PyErr_Format(ts, PyExc_IndexError, "HeapCTypeVectorcall() takes no arguments!")
	}

	r := typeAlloc(ts, asType(self), 0) // PyObject_New

	if r.IsNULL() {
		return NULL
	}

	*testcapi_long(r, offsetof_HeapCTypeVectorcallObject_value) = 1

	return r
}

func testcapi_heapctype_vectorcall_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	if len(args.ObItem) != 0 || kwargs != nil {
		return PyErr_Format(ts, PyExc_IndexError, "HeapCTypeVectorcall() takes no arguments!")
	}

	return typeAlloc(ts, typ, 0) // PyObject_New
}

func testcapi_heapctype_vectorcall_init(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	if len(args.ObItem) != 0 || kwargs != nil {
		PyErr_Format(ts, PyExc_IndexError, "HeapCTypeVectorcall() takes no arguments!")
		return -1
	}

	*testcapi_long(self, offsetof_HeapCTypeVectorcallObject_value) = 2
	return 0
}

var testcapi_HeapCTypeVectorcall_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeVectorcall",
	Basicsize: sizeofHeapCTypeVectorcallObject,
	Flags:     Py_TPFLAGS_DEFAULT,
	Slots: []PyType_Slot{
		{Py_tp_new, testcapi_heapctype_vectorcall_new},
		{Py_tp_init, testcapi_heapctype_vectorcall_init},
		{Py_tp_vectorcall, testcapi_heapctype_vectorcall_vectorcall},
		{Py_tp_members, []PyMemberDef{
			PyMember_Def("value", Py_T_LONG, offsetof_HeapCTypeVectorcallObject_value, 0, ""),
		}},
		{0, nil},
	},
}

const testcapi_HeapCCollection_doc = "Tuple-like heap type that uses PyObject_GetItemData for items."

func testcapi_HeapCCollection_new(ts *ThreadState, subtype *TypeObject, args *TupleObject, kwds *DictObject) Value {
	size := len(args.ObItem)
	self := typeAlloc(ts, subtype, size) // subtype->tp_alloc
	if self.IsNULL() {
		return NULL
	}
	data := PyObject_GetItemData(ts, self)
	if data == nil {
		return NULL
	}

	copy(*data, args.ObItem)

	return self
}

func testcapi_HeapCCollection_length(ts *ThreadState, op Value) int {
	return len(typeDataOf(op).items) // Py_SIZE
}

func testcapi_HeapCCollection_item(ts *ThreadState, self Value, i int) Value {
	if i < 0 || i >= len(typeDataOf(self).items) {
		return PyErr_Format(ts, PyExc_IndexError, "index %zd out of range", i)
	}
	data := PyObject_GetItemData(ts, self)
	if data == nil {
		return NULL
	}
	return (*data)[i]
}

func testcapi_HeapCCollection_traverse(self Value, visit func(Value) int) int {
	for _, item := range typeDataOf(self).items {
		if r := visit(item); r != 0 {
			return r
		}
	}
	return 0
}

func testcapi_HeapCCollection_clear(self Value) int {
	typeDataOf(self).items = nil
	return 0
}

var testcapi_HeapCCollection_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCCollection",
	Basicsize: sizeofPyVarObject,
	Itemsize:  int(unsafe.Sizeof(uintptr(0))),
	Flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
		Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_ITEMS_AT_END,
	Slots: []PyType_Slot{
		{Py_tp_new, testcapi_HeapCCollection_new},
		{Py_sq_length, testcapi_HeapCCollection_length},
		{Py_sq_item, testcapi_HeapCCollection_item},
		{Py_tp_traverse, testcapi_HeapCCollection_traverse},
		{Py_tp_clear, testcapi_HeapCCollection_clear},
		{Py_tp_doc, testcapi_HeapCCollection_doc},
		{0, nil},
	},
}

func _PyTestCapi_Init_Heaptype(ts *ThreadState, m Value) int {
	type_type := typeValue(&PyType_Type)
	for _, t := range []struct {
		name  string
		spec  *PyType_SlotSpec
		base  string // the name in m of the base
		meta  bool   // PyType_FromMetaclass(&PyType_Type, m, spec, &PyType_Type)
		inmod bool   // PyType_FromModuleAndSpec
	}{
		{name: "HeapDocCType", spec: &testcapi_HeapDocCType_spec},

		/* bpo-41832: Add a new type to test PyType_FromSpec()
		   now can accept a NULL tp_doc slot. */
		{name: "NullTpDocType", spec: &testcapi_NullTpDocType_spec},

		{name: "HeapGcCType", spec: &testcapi_HeapGcCType_spec},
		{name: "HeapCTypeSubclass", spec: &testcapi_HeapCTypeSubclass_spec, base: "HeapCType"},
		{name: "HeapCTypeWithDict", spec: &testcapi_HeapCTypeWithDict_spec},
		{name: "HeapCTypeWithDict2", spec: &testcapi_HeapCTypeWithDict2_spec},
		{name: "HeapCTypeWithNegativeDict", spec: &testcapi_HeapCTypeWithNegativeDict_spec},
		{name: "HeapCTypeWithManagedDict", spec: &testcapi_HeapCTypeWithManagedDict_spec},
		{name: "HeapCTypeWithManagedWeakref", spec: &testcapi_HeapCTypeWithManagedWeakref_spec},
		{name: "HeapCTypeWithWeakref", spec: &testcapi_HeapCTypeWithWeakref_spec},
		{name: "HeapCTypeWithWeakref2", spec: &testcapi_HeapCTypeWithWeakref2_spec},
		{name: "HeapCTypeWithBuffer", spec: &testcapi_HeapCTypeWithBuffer_spec},
		{name: "HeapCTypeSetattr", spec: &testcapi_HeapCTypeSetattr_spec},
		{name: "HeapCTypeVectorcall", spec: &testcapi_HeapCTypeVectorcall_spec},
		{name: "HeapCTypeSubclassWithFinalizer", spec: &testcapi_HeapCTypeSubclassWithFinalizer_spec,
			base: "HeapCTypeSubclass", inmod: true},
		{name: "HeapCTypeMetaclass", spec: &testcapi_HeapCTypeMetaclass_spec, meta: true},
		{name: "HeapCTypeMetaclassCustomNew", spec: &testcapi_HeapCTypeMetaclassCustomNew_spec, meta: true},
		{name: "HeapCTypeMetaclassNullNew", spec: &testcapi_HeapCTypeMetaclassNullNew_spec, meta: true},
	} {
		var typ Value
		switch {
		case t.meta:
			typ = PyType_FromMetaclass(ts, &PyType_Type, m, t.spec, type_type)
		case t.base == "HeapCType": // not in the module
			HeapCType := PyType_FromSpec(ts, &testcapi_HeapCType_spec)
			if HeapCType.IsNULL() {
				return -1
			}
			typ = PyType_FromSpecWithBases(ts, t.spec, PyTuple_Pack(HeapCType))
		case t.inmod:
			base := PyObject_GetAttrString(ts, m, t.base)
			if base.IsNULL() {
				return -1
			}
			typ = PyType_FromModuleAndSlotSpec(ts, m, t.spec, PyTuple_Pack(base))
		default:
			typ = PyType_FromSpec(ts, t.spec)
		}
		if PyModule_Add(ts, m, t.name, typ) < 0 {
			return -1
		}
	}

	HeapCTypeWithBasesSlot := PyType_FromSpec(ts, &PyType_SlotSpec{
		Name:      "_testcapi.HeapCTypeWithBasesSlot",
		Basicsize: sizeofPyLongObject,
		Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		Slots: []PyType_Slot{
			{Py_tp_bases, PyTuple_Pack(typeValue(&PyLong_Type))},
			{0, nil},
		},
	})
	if PyModule_Add(ts, m, "HeapCTypeWithBasesSlot", HeapCTypeWithBasesSlot) < 0 {
		return -1
	}

	if PyModule_Add(ts, m, "Py_TP_USE_SPEC", PyLong_FromVoidPtr(Py_TP_USE_SPEC)) < 0 {
		return -1
	}

	HeapCCollection := PyType_FromMetaclass(ts,
		nil, m, &testcapi_HeapCCollection_spec, NULL)
	if HeapCCollection.IsNULL() {
		return -1
	}
	if PyModule_AddType(ts, m, asType(HeapCCollection)) < 0 {
		return -1
	}

	return 0
}

func init() {
	testtype_finalizer(testcapi_heapctypesubclasswithfinalizer_finalize)

	testcapi_module.add([]PyMethodDef{
		{MlName: "pytype_fromspec_meta", MlMeth: methO(pytype_fromspec_meta), MlFlags: METH_O},
		{MlName: "test_type_from_ephemeral_spec", MlMeth: methNoargs(test_type_from_ephemeral_spec), MlFlags: METH_NOARGS},
		{MlName: "create_type_from_repeated_slots",
			MlMeth: methO(create_type_from_repeated_slots), MlFlags: METH_O},
		{MlName: "test_from_spec_metatype_inheritance", MlMeth: methNoargs(test_from_spec_metatype_inheritance),
			MlFlags: METH_NOARGS},
		{MlName: "test_from_spec_invalid_metatype_inheritance",
			MlMeth:  methNoargs(test_from_spec_invalid_metatype_inheritance),
			MlFlags: METH_NOARGS},
		{MlName: "make_immutable_type_with_base", MlMeth: methO(make_immutable_type_with_base), MlFlags: METH_O},
		{MlName: "make_type_with_base", MlMeth: methO(make_type_with_base), MlFlags: METH_O},
		{MlName: "pyobject_getitemdata", MlMeth: methO(pyobject_getitemdata), MlFlags: METH_O},
		{MlName: "create_type_with_token", MlMeth: methVarargs(create_type_with_token), MlFlags: METH_VARARGS},
		{MlName: "get_tp_token", MlMeth: methO(get_tp_token), MlFlags: METH_O},
		{MlName: "pytype_getbasebytoken", MlMeth: methVarargs(pytype_getbasebytoken), MlFlags: METH_VARARGS},
		{MlName: "pytype_getmodulebydef", MlMeth: methO(pytype_getmodulebydef), MlFlags: METH_O},
		{MlName: "pytype_getmodulebytoken", MlMeth: methVarargs(pytype_getmodulebytoken), MlFlags: METH_VARARGS},
		{MlName: "create_heapctype_with_none_bases_slot",
			MlMeth: methNoargs(create_heapctype_with_none_bases_slot), MlFlags: METH_NOARGS},
	}, _PyTestCapi_Init_Heaptype)
}
