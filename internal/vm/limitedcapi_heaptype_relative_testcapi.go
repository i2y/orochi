//go:build testcapi

// Translates Modules/_testlimitedcapi/heaptype_relative.c of CPython 3.15.3:
// heap types whose size and whose members are relative to those of their
// base.
//
// orochi: how this differs from CPython:
//   - The instances have memory of their own (typeslots_testcapi.go). An
//     instance without it, of a type of the size of object, gets the address
//     that C's would have, after the instance (testlimitedcapi_data_ptr).
//   - heapctypewithrelativedict_dealloc and
//     heapctypewithrelativeweakref_dealloc, which only free the instance, are
//     left out.
//   - An assert of C that fails panics. The asserts of the _DuringGC twins of
//     a function that is one in orochi are left out, and so are those of
//     test_alignof_max_align_t about the types of the C compiler.

package vm

import "unsafe"

var testlimitedcapi_empty_slots = []PyType_Slot{
	{0, nil},
}

// testlimitedcapi_data_ptr is the address that PyObject_GetTypeData gives,
// as a number.
func testlimitedcapi_data_ptr(instance Value, cls *TypeObject) uintptr {
	if p := PyObject_GetTypeData(instance, cls); p != nil {
		return uintptr(p)
	}
	return uintptr(unsafe.Pointer(instance.O)) + uintptr(typeDataOffset(cls))
}

func make_sized_heaptypes(ts *ThreadState, module Value, args *TupleObject) Value {
	var extra_base_size, basicsize int
	if !PyArg_ParseTuple(ts, args, "ii", &extra_base_size, &basicsize) {
		return NULL
	}

	base := PyType_FromMetaclass(ts, nil, module, &PyType_SlotSpec{
		Name:      "_testcapi.Base",
		Basicsize: sizeofPyObject + extra_base_size,
		Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		Slots:     testlimitedcapi_empty_slots,
	}, NULL)
	if base.IsNULL() {
		return NULL
	}
	sub := PyType_FromMetaclass(ts, nil, module, &PyType_SlotSpec{
		Name:      "_testcapi.Sub",
		Basicsize: basicsize,
		Flags:     Py_TPFLAGS_DEFAULT,
		Slots:     testlimitedcapi_empty_slots,
	}, base)
	if sub.IsNULL() {
		return NULL
	}
	instance := PyObject_CallNoArgs(ts, sub)
	if instance.IsNULL() {
		return NULL
	}
	data_ptr := testlimitedcapi_data_ptr(instance, asType(sub))
	data_size := PyType_GetTypeDataSize(asType(sub))
	if data_size < 0 {
		return NULL
	}

	// orochi: data_ptr - (char*)instance
	data_offset := typeDataOffset(asType(sub))

	return PyTuple_Pack(base, sub, instance,
		PyLong_FromUnsignedLongLong(uint64(data_ptr)),
		PyLong_FromSsize_t(data_offset),
		PyLong_FromSsize_t(data_size))
}

// testlimitedcapi_type_data returns the data of defining_class in self,
// PyType_GetTypeDataSize(defining_class) bytes.
// orochi: an instance without memory has no data; the size is 0 then.
func testlimitedcapi_type_data(self Value, defining_class *TypeObject) []byte {
	data_size := PyType_GetTypeDataSize(defining_class)
	data_ptr := typeDataAt(self, typeDataOffset(defining_class), data_size)
	if data_ptr == nil {
		testtype_assert(data_size == 0)
		return nil
	}
	return unsafe.Slice((*byte)(data_ptr), data_size)
}

func var_heaptype_set_data_to_3s(ts *ThreadState,
	self Value, defining_class *TypeObject,
	args []Value, kwnames *TupleObject) Value {
	data := testlimitedcapi_type_data(self, defining_class)
	for i := range data {
		data[i] = 3
	}
	return Py_None
}

func var_heaptype_get_data(ts *ThreadState, self Value, defining_class *TypeObject,
	args []Value, kwnames *TupleObject) Value {
	data := testlimitedcapi_type_data(self, defining_class)
	return PyBytes_FromStringAndSize(string(data))
}

var testlimitedcapi_var_heaptype_methods = []PyMethodDef{
	{MlName: "set_data_to_3s", MlMeth: methMethod(var_heaptype_set_data_to_3s),
		MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS},
	{MlName: "get_data", MlMeth: methMethod(var_heaptype_get_data),
		MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS},
}

func subclass_var_heaptype(ts *ThreadState, module Value, args *TupleObject) Value {
	var base Value
	var basicsize, itemsize int
	var pfunc int64

	if !PyArg_ParseTuple(ts, args, "Oiil", &base, &basicsize, &itemsize, &pfunc) {
		return NULL
	}

	return PyType_FromMetaclass(ts, nil, module, &PyType_SlotSpec{
		Name:      "_testcapi.Sub",
		Basicsize: basicsize,
		Itemsize:  itemsize,
		Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_ITEMS_AT_END,
		Slots: []PyType_Slot{
			{Py_tp_methods, testlimitedcapi_var_heaptype_methods},
			{0, nil},
		},
	}, base)
}

func subclass_heaptype(ts *ThreadState, module Value, args *TupleObject) Value {
	var base Value
	var basicsize, itemsize int

	if !PyArg_ParseTuple(ts, args, "Oii", &base, &basicsize, &itemsize) {
		return NULL
	}

	return PyType_FromMetaclass(ts, nil, module, &PyType_SlotSpec{
		Name:      "_testcapi.Sub",
		Basicsize: basicsize,
		Itemsize:  itemsize,
		Flags:     Py_TPFLAGS_DEFAULT,
		Slots: []PyType_Slot{
			{Py_tp_methods, testlimitedcapi_var_heaptype_methods},
			{0, nil},
		},
	}, base)
}

func heaptype_with_member_extract_and_check_memb(ts *ThreadState, self Value) *PyMemberDef {
	def, _ := PyType_GetSlot(Py_TYPE(self), Py_tp_members).([]PyMemberDef)
	if def == nil {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_ValueError, "tp_members is NULL")
		}
		return nil
	}
	if len(def) == 0 || def[0].Name == "" {
		PyErr_SetString(ts, PyExc_ValueError, "tp_members[0] is NULL")
		return nil
	}
	if len(def) > 1 && def[1].Name != "" {
		PyErr_SetString(ts, PyExc_ValueError, "tp_members[1] is not NULL")
		return nil
	}
	if def[0].Name != "memb" {
		PyErr_SetString(ts, PyExc_ValueError, "tp_members[0] is not for `memb`")
		return nil
	}
	if def[0].Flags != 0 {
		PyErr_SetString(ts, PyExc_ValueError, "tp_members[0] has flags set")
		return nil
	}
	return &def[0]
}

func heaptype_with_member_get_memb(ts *ThreadState, self Value) Value {
	def := heaptype_with_member_extract_and_check_memb(ts, self)
	if def == nil {
		return NULL // orochi: C crashes
	}
	return PyMember_GetOne(ts, self, def)
}

func heaptype_with_member_set_memb(ts *ThreadState, self, value Value) Value {
	def := heaptype_with_member_extract_and_check_memb(ts, self)
	if def == nil {
		return NULL // orochi: C crashes
	}
	r := PyMember_SetOne(ts, self, def, value)
	if r < 0 {
		return NULL
	}
	return Py_None
}

func get_memb_offset(ts *ThreadState, self Value) Value {
	def := heaptype_with_member_extract_and_check_memb(ts, self)
	if def == nil {
		return NULL // orochi: C crashes
	}
	return PyLong_FromSsize_t(def.Offset)
}

func heaptype_with_member_get_memb_relative(ts *ThreadState, self Value) Value {
	def := PyMember_Def("memb", Py_T_BYTE, sizeofPyObject, Py_RELATIVE_OFFSET, "")
	return PyMember_GetOne(ts, self, &def)
}

func heaptype_with_member_set_memb_relative(ts *ThreadState, self, value Value) Value {
	def := PyMember_Def("memb", Py_T_BYTE, sizeofPyObject, Py_RELATIVE_OFFSET, "")
	r := PyMember_SetOne(ts, self, &def, value)
	if r < 0 {
		return NULL
	}
	return Py_None
}

// HeapCTypeWithDictStruct is {int padding; PyObject *dict;}, and
// HeapCTypeWithWeakrefStruct {char padding; PyObject *weakreflist;}.
const (
	sizeofHeapCTypeWithDictStruct                   = 16
	offsetof_HeapCTypeWithDictStruct_dict           = 8
	sizeofHeapCTypeWithWeakrefStruct                = 16
	offsetof_HeapCTypeWithWeakrefStruct_weakreflist = 8
)

var testlimitedcapi_HeapCTypeWithRelativeDict_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeWithRelativeDict",
	Basicsize: -sizeofHeapCTypeWithDictStruct,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots: []PyType_Slot{
		{Py_tp_getset, []PyGetSetDef{
			{Name: "__dict__", Get: PyObject_GenericGetDict, Set: PyObject_GenericSetDict},
		}},
		{Py_tp_members, []PyMemberDef{
			PyMember_Def("dictobj", _Py_T_OBJECT,
				offsetof_HeapCTypeWithDictStruct_dict,
				Py_RELATIVE_OFFSET, ""),
			PyMember_Def("__dictoffset__", Py_T_PYSSIZET,
				offsetof_HeapCTypeWithDictStruct_dict,
				Py_READONLY|Py_RELATIVE_OFFSET, ""),
		}},
		{0, nil},
	},
}

var testlimitedcapi_HeapCTypeWithRelativeWeakref_spec = PyType_SlotSpec{
	Name:      "_testcapi.HeapCTypeWithRelativeWeakref",
	Basicsize: -sizeofHeapCTypeWithWeakrefStruct,
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Slots: []PyType_Slot{
		{Py_tp_members, []PyMemberDef{
			PyMember_Def("weakreflist", _Py_T_OBJECT,
				offsetof_HeapCTypeWithWeakrefStruct_weakreflist,
				Py_RELATIVE_OFFSET, ""),
			PyMember_Def("__weaklistoffset__", Py_T_PYSSIZET,
				offsetof_HeapCTypeWithWeakrefStruct_weakreflist,
				Py_READONLY|Py_RELATIVE_OFFSET, ""),
		}},
		{0, nil},
	},
}

var testlimitedcapi_heaptype_with_member_methods = []PyMethodDef{
	{MlName: "get_memb", MlMeth: methNoargs(heaptype_with_member_get_memb), MlFlags: METH_NOARGS},
	{MlName: "set_memb", MlMeth: methO(heaptype_with_member_set_memb), MlFlags: METH_O},
	{MlName: "get_memb_offset", MlMeth: methNoargs(get_memb_offset), MlFlags: METH_NOARGS},
	{MlName: "get_memb_relative", MlMeth: methNoargs(heaptype_with_member_get_memb_relative), MlFlags: METH_NOARGS},
	{MlName: "set_memb_relative", MlMeth: methO(heaptype_with_member_set_memb_relative), MlFlags: METH_O},
}

const make_heaptype_with_member__doc__ = "make_heaptype_with_member($module, /, extra_base_size=0, basicsize=0,\n" +
	"                          member_offset=0, add_relative_flag=False, *,\n" +
	"                          member_name='memb', member_flags=0,\n" +
	"                          member_type=-1)\n" +
	"--\n" +
	"\n"

func make_heaptype_with_member(ts *ThreadState, module Value, args *TupleObject, kwargs *DictObject) Value {
	extra_base_size := 0
	basicsize := 0
	member_offset := 0
	add_relative_flag := 0
	member_name := "memb"
	member_flags := 0
	member_type := Py_T_BYTE

	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, "|iiip$sii:make_heaptype_with_member",
		[]string{"extra_base_size", "basicsize", "member_offset", "add_relative_flag", "member_name", "member_flags", "member_type"},
		&extra_base_size, &basicsize, &member_offset, &add_relative_flag, &member_name, &member_flags, &member_type) {
		return NULL
	}
	return make_heaptype_with_member_impl(ts, module, extra_base_size, basicsize, member_offset, add_relative_flag, member_name, member_flags, member_type)
}

func make_heaptype_with_member_impl(ts *ThreadState, module Value, extra_base_size,
	basicsize, member_offset,
	add_relative_flag int,
	member_name string, member_flags,
	member_type int) Value {
	base := PyType_FromMetaclass(ts, nil, module, &PyType_SlotSpec{
		Name:      "_testcapi.Base",
		Basicsize: sizeofPyObject + extra_base_size,
		Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		Slots:     testlimitedcapi_empty_slots,
	}, NULL)
	if base.IsNULL() {
		return NULL
	}

	if add_relative_flag != 0 {
		member_flags |= Py_RELATIVE_OFFSET
	}
	members := []PyMemberDef{
		PyMember_Def(member_name, member_type, member_offset,
			member_flags, ""),
		{},
	}

	return PyType_FromMetaclass(ts, nil, module, &PyType_SlotSpec{
		Name:      "_testcapi.Sub",
		Basicsize: basicsize,
		Flags:     Py_TPFLAGS_DEFAULT,
		Slots: []PyType_Slot{
			{Py_tp_members, members},
			{Py_tp_methods, testlimitedcapi_heaptype_with_member_methods},
			{0, nil},
		},
	}, base)
}

func test_alignof_max_align_t(ts *ThreadState, module Value) Value {
	// We define ALIGNOF_MAX_ALIGN_T even if the compiler doesn't support
	// max_align_t. Double-check that it's correct.
	testtype_assert(ALIGNOF_MAX_ALIGN_T > 0)
	testtype_assert(ALIGNOF_MAX_ALIGN_T >= pointerSize)

	// Ensure it's a power of two
	testtype_assert((ALIGNOF_MAX_ALIGN_T & (ALIGNOF_MAX_ALIGN_T - 1)) == 0)

	return Py_None
}

func _PyTestLimitedCAPI_Init_HeaptypeRelative(ts *ThreadState, m Value) int {
	if PyModule_AddIntConstant(ts, m, "ALIGNOF_MAX_ALIGN_T", int64(ALIGNOF_MAX_ALIGN_T)) < 0 {
		return -1
	}

	for _, spec := range []*PyType_SlotSpec{
		&testlimitedcapi_HeapCTypeWithRelativeDict_spec,
		&testlimitedcapi_HeapCTypeWithRelativeWeakref_spec,
	} {
		tp := PyType_FromSpec(ts, spec)
		if tp.IsNULL() {
			return -1
		}
		if PyModule_AddType(ts, m, asType(tp)) < 0 {
			return -1
		}
	}

	if PyModule_AddIntConstant(ts, m, "Py_T_PYSSIZET", Py_T_PYSSIZET) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, m, "Py_READONLY", Py_READONLY) < 0 {
		return -1
	}

	return 0
}

func init() {
	testlimitedcapi_module.add([]PyMethodDef{
		{MlName: "make_sized_heaptypes", MlMeth: methVarargs(make_sized_heaptypes), MlFlags: METH_VARARGS},
		{MlName: "subclass_var_heaptype", MlMeth: methVarargs(subclass_var_heaptype), MlFlags: METH_VARARGS},
		{MlName: "subclass_heaptype", MlMeth: methVarargs(subclass_heaptype), MlFlags: METH_VARARGS},
		{MlName: "make_heaptype_with_member", MlMeth: methVarargsKw(make_heaptype_with_member),
			MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: make_heaptype_with_member__doc__},
		{MlName: "test_alignof_max_align_t", MlMeth: methNoargs(test_alignof_max_align_t), MlFlags: METH_NOARGS},
	}, _PyTestLimitedCAPI_Init_HeaptypeRelative)
}
