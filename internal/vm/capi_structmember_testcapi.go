//go:build testcapi

// Translates Modules/_testcapi/structmember.c of CPython 3.15.3: types with
// a member of each simple member type.
//
// orochi: a field of a member has the Go type of its size
// (structmember_testcapi.go), int64 for Py_ssize_t. The format of new() has
// L for the member T_PYSSIZET, whose C format n converts as l does.

package vm

/* --- Modules/_testcapi/structmember.c ----------------------------------- */

// This defines two classes that contain all the simple member types, one
// using "new" Py_-prefixed API, and the other using "old" <structmember.h>.
// They should behave identically in Python.

type testcapi_all_structmembers struct {
	bool_member      int8
	byte_member      int8
	ubyte_member     uint8
	short_member     int16
	ushort_member    uint16
	int_member       int32
	uint_member      uint32
	long_member      int64
	ulong_member     uint64
	pyssizet_member  int64
	float_member     float32
	double_member    float64
	inplace_member   [6]byte
	longlong_member  int64
	ulonglong_member uint64
	char_member      int8
}

type test_structmembers struct {
	Object
	structmembers testcapi_all_structmembers
}

func test_structmembers_members() []PyMemberDef {
	return []PyMemberDef{
		PyMember_Field("T_BOOL", Py_T_BOOL, func(o *test_structmembers) *int8 { return &o.structmembers.bool_member }, 0, ""),
		PyMember_Field("T_BYTE", Py_T_BYTE, func(o *test_structmembers) *int8 { return &o.structmembers.byte_member }, 0, ""),
		PyMember_Field("T_UBYTE", Py_T_UBYTE, func(o *test_structmembers) *uint8 { return &o.structmembers.ubyte_member }, 0, ""),
		PyMember_Field("T_SHORT", Py_T_SHORT, func(o *test_structmembers) *int16 { return &o.structmembers.short_member }, 0, ""),
		PyMember_Field("T_USHORT", Py_T_USHORT, func(o *test_structmembers) *uint16 { return &o.structmembers.ushort_member }, 0, ""),
		PyMember_Field("T_INT", Py_T_INT, func(o *test_structmembers) *int32 { return &o.structmembers.int_member }, 0, ""),
		PyMember_Field("T_UINT", Py_T_UINT, func(o *test_structmembers) *uint32 { return &o.structmembers.uint_member }, 0, ""),
		PyMember_Field("T_LONG", Py_T_LONG, func(o *test_structmembers) *int64 { return &o.structmembers.long_member }, 0, ""),
		PyMember_Field("T_ULONG", Py_T_ULONG, func(o *test_structmembers) *uint64 { return &o.structmembers.ulong_member }, 0, ""),
		PyMember_Field("T_PYSSIZET", Py_T_PYSSIZET, func(o *test_structmembers) *int64 { return &o.structmembers.pyssizet_member }, 0, ""),
		PyMember_Field("T_FLOAT", Py_T_FLOAT, func(o *test_structmembers) *float32 { return &o.structmembers.float_member }, 0, ""),
		PyMember_Field("T_DOUBLE", Py_T_DOUBLE, func(o *test_structmembers) *float64 { return &o.structmembers.double_member }, 0, ""),
		PyMember_Field("T_STRING_INPLACE", Py_T_STRING_INPLACE, func(o *test_structmembers) *[6]byte { return &o.structmembers.inplace_member }, 0, ""),
		PyMember_Field("T_LONGLONG", Py_T_LONGLONG, func(o *test_structmembers) *int64 { return &o.structmembers.longlong_member }, 0, ""),
		PyMember_Field("T_ULONGLONG", Py_T_ULONGLONG, func(o *test_structmembers) *uint64 { return &o.structmembers.ulonglong_member }, 0, ""),
		PyMember_Field("T_CHAR", Py_T_CHAR, func(o *test_structmembers) *int8 { return &o.structmembers.char_member }, 0, ""),
	}
}

func test_structmembers_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	keywords := []string{
		"T_BOOL", "T_BYTE", "T_UBYTE", "T_SHORT", "T_USHORT",
		"T_INT", "T_UINT", "T_LONG", "T_ULONG", "T_PYSSIZET",
		"T_FLOAT", "T_DOUBLE", "T_STRING_INPLACE",
		"T_LONGLONG", "T_ULONGLONG", "T_CHAR",
	}
	fmt := "|bbBhHiIlkLfds#LKc"
	var s string
	string_len := -1
	ob := PyType_GenericAlloc(ts, typ, 0)
	if ob.IsNULL() {
		return NULL
	}
	m := &cast[test_structmembers](ob.O).structmembers
	var bool_member, byte_member, char_member uint8
	var int_member int
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, fmt, keywords,
		&bool_member,
		&byte_member,
		&m.ubyte_member,
		&m.short_member,
		&m.ushort_member,
		&int_member,
		&m.uint_member,
		&m.long_member,
		&m.ulong_member,
		&m.pyssizet_member,
		&m.float_member,
		&m.double_member,
		&s, &string_len,
		&m.longlong_member,
		&m.ulonglong_member,
		&char_member) {
		return NULL
	}
	m.bool_member, m.byte_member, m.char_member = int8(bool_member), int8(byte_member), int8(char_member)
	m.int_member = int32(int_member)
	if string_len >= 0 { // s != NULL
		if string_len > 5 {
			PyErr_SetString(ts, PyExc_ValueError, "string too long")
			return NULL
		}
		copy(m.inplace_member[:], testcapi_strz(s)) // strcpy
	}
	return ob
}

var test_structmembers_slots = []PyType_Slot{
	{Py_tp_new, test_structmembers_new},
	{Py_tp_members, test_structmembers_members()},
	{0, nil},
}

var test_structmembers_spec = PyType_SlotSpec{
	Name:      "_testcapi._test_structmembersType_NewAPI",
	Flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	Basicsize: 112,
	Slots:     test_structmembers_slots,
	Layout:    layoutOf[test_structmembers](0),
}

/* Designated initializers would work too, but this does test the *old* API */
var test_structmembersType_OldAPI = TypeObject{
	TpName:      "test_structmembersType_OldAPI",
	TpBasicsize: 112,                     /* tp_basicsize */
	TpGetattro:  PyObject_GenericGetAttr, /* tp_getattro */
	TpSetattro:  PyObject_GenericSetAttr, /* tp_setattro */
	TpDoc:       "Type containing all structmember types",
	TpMembers:   test_structmembers_members(), /* tp_members */
	TpNew:       test_structmembers_new,       /* tp_new */
	layout:      layoutOf[test_structmembers](0),
}

func testcapi_init_structmember(ts *ThreadState, m Value) int {
	res := PyType_FromModuleAndSlotSpec(ts, m, &test_structmembers_spec, NULL)
	if res.IsNULL() || PyModule_AddType(ts, m, asType(res)) < 0 {
		return -1
	}
	if testcapimodule_PyType_Ready(ts, &test_structmembersType_OldAPI) < 0 {
		return -1
	}
	return PyModule_AddObjectRef(ts,
		m,
		"_test_structmembersType_OldAPI",
		typeValue(&test_structmembersType_OldAPI))
}

func init() {
	testcapi_module.add(nil, testcapi_init_structmember)
}
