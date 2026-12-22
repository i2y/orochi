//go:build testcapi

// Translates Modules/_testlimitedcapi/slots.c of CPython 3.15.3: types and
// modules made from arrays of slots, for Lib/test/test_capi/test_slots.py.
//
// orochi: how this differs from CPython:
//   - The macros CASE and ENDCASE, with the slots that each case starts and
//     ends with, are a switch.
//   - PySlot_SIZE(Py_mod_exec, demo_exec), a size that holds a function, is a
//     slot with the function.
//   - An assert of C that fails panics.

package vm

var testlimitedcapi_slots_abi_info = PyABIInfo_DEFAULT()

/* Define a bunch of (mostly nonsensical) functions to put in slots, so
 * Lib/test/test_capi/test_slots.py can verify they've been assigned to
 * the right slots.

 * This module is full of "magic constants" which simply need to match
 * between the C and Python part of the tests.
 */

// getbufferproc: export buffer; increment a counter
func testlimitedcapi_demo_getbuffer(ts *ThreadState, exporter Value, view *Py_buffer, flags int) int {
	// PyObject_GetTypeData & Py_TYPE: safe on non-subclassable type
	data := (*int32)(PyObject_GetTypeData(exporter, Py_TYPE(exporter)))
	if data == nil {
		return -1
	}
	*data++
	return PyBuffer_FillInfo(ts, view, exporter, []byte("buf\x00"), 1, flags)
}

// releasebufferproc: release buffer; decrement a counter
func testlimitedcapi_demo_releasebuffer(ts *ThreadState, exporter Value, view *Py_buffer) {
	// PyObject_GetTypeData & Py_TYPE: safe on non-subclassable type
	data := (*int32)(PyObject_GetTypeData(exporter, Py_TYPE(exporter)))
	if data == nil {
		PyErr_WriteUnraisable(ts, exporter)
		return
	}
	*data--
}

// objobjargproc: raise KeyError
func testlimitedcapi_demo_ass_subscript(ts *ThreadState, o, key, v Value) int {
	PyErr_Format(ts, PyExc_KeyError, "I don't like that key")
	return -1
}

// lenfunc: report 456
func testlimitedcapi_demo_length(ts *ThreadState, o Value) int {
	return 456
}

// binaryfunc; return constant value
func testlimitedcapi_binop_123(ts *ThreadState, a, b Value) Value { return PyLong_FromLong(123) }
func testlimitedcapi_binop_234(ts *ThreadState, a, b Value) Value { return PyLong_FromLong(234) }
func testlimitedcapi_binop_345(ts *ThreadState, a, b Value) Value { return PyLong_FromLong(345) }
func testlimitedcapi_binop_456(ts *ThreadState, a, b Value) Value { return PyLong_FromLong(456) }
func testlimitedcapi_binop_567(ts *ThreadState, a, b Value) Value { return PyLong_FromLong(567) }
func testlimitedcapi_binop_678(ts *ThreadState, a, b Value) Value { return PyLong_FromLong(678) }

func testlimitedcapi_type_from_slots(ts *ThreadState, module Value, args *TupleObject) Value {
	var case_name string
	if !PyArg_ParseTuple(ts, args, "s", &case_name) {
		return NULL
	}
	var slots []PySlot
	switch case_name {
	case "basic":
	case "foreign_slot":
		slots = []PySlot{
			PySlot_DATA(Py_mod_name, "this is not a module"),
		}
	case "basicsize":
		slots = []PySlot{
			PySlot_SIZE(Py_tp_basicsize, 256),
		}
	case "extra_basicsize":
		slots = []PySlot{
			PySlot_SIZE(Py_tp_extra_basicsize, 256),
		}
	case "itemsize":
		slots = []PySlot{
			PySlot_SIZE(Py_tp_itemsize, 16),
		}
	case "flags":
		slots = []PySlot{
			PySlot_UINT64(Py_tp_flags,
				Py_TPFLAGS_IMMUTABLETYPE|Py_TPFLAGS_BASETYPE),
		}
	case "matmul_123":
		slots = []PySlot{
			PySlot_FUNC(Py_nb_matrix_multiply, testlimitedcapi_binop_123),
		}
	case "optional_end":
		slots = []PySlot{
			{SlFlags: PySlot_OPTIONAL},
		}
	case "invalid":
		slots = []PySlot{
			{SlId: Py_slot_invalid},
		}
	case "invalid_fbad":
		slots = []PySlot{
			{SlId: 0xfbad},
		}
	case "optional_invalid":
		slots = []PySlot{
			{SlId: Py_slot_invalid, SlFlags: PySlot_OPTIONAL},
			PySlot_SIZE(Py_tp_extra_basicsize, 256),
		}
	case "optional_invalid_fbad":
		slots = []PySlot{
			{SlId: 0xfbad, SlFlags: PySlot_OPTIONAL},
			PySlot_SIZE(Py_tp_extra_basicsize, 256),
		}
	case "old_slot_numbers":
		slots = []PySlot{
			PySlot_FUNC(1, testlimitedcapi_demo_getbuffer),
			PySlot_FUNC(2, testlimitedcapi_demo_releasebuffer),
			PySlot_FUNC(3, testlimitedcapi_demo_ass_subscript),
			PySlot_FUNC(4, testlimitedcapi_demo_length),
			PySlot_SIZE(Py_tp_extra_basicsize, 4),
			PySlot_STATIC_DATA(Py_tp_members, []PyMemberDef{
				PyMember_Def("buf_counter", Py_T_INT, 0, Py_READONLY|Py_RELATIVE_OFFSET, ""),
				{},
			}),
		}
	case "new_slot_numbers":
		slots = []PySlot{
			PySlot_FUNC(88, testlimitedcapi_demo_getbuffer),
			PySlot_FUNC(89, testlimitedcapi_demo_releasebuffer),
			PySlot_FUNC(90, testlimitedcapi_demo_ass_subscript),
			PySlot_FUNC(91, testlimitedcapi_demo_length),
			PySlot_SIZE(Py_tp_extra_basicsize, 4),
			PySlot_STATIC_DATA(Py_tp_members, []PyMemberDef{
				PyMember_Def("buf_counter", Py_T_INT, 0, Py_READONLY|Py_RELATIVE_OFFSET, ""),
				{},
			}),
		}
	case "nonstatic_tp_members":
		slots = []PySlot{
			PySlot_SIZE(Py_tp_extra_basicsize, 4),
			PySlot_DATA(Py_tp_members, []PyMemberDef{
				PyMember_Def("buf_counter", Py_T_INT, 0, Py_READONLY|Py_RELATIVE_OFFSET, ""),
				{},
			}),
		}
	case "intptr_flags_macro":
		slots = []PySlot{
			PySlot_PTR(Py_tp_flags, uintptr(Py_TPFLAGS_IMMUTABLETYPE)),
		}
	case "intptr_flags_struct":
		slots = []PySlot{
			{SlId: Py_tp_flags, SlFlags: PySlot_INTPTR, SlValue: uintptr(Py_TPFLAGS_IMMUTABLETYPE)},
		}
	case "intptr_static":
		slots = []PySlot{
			PySlot_SIZE(Py_tp_extra_basicsize, 4),
			PySlot_PTR_STATIC(Py_tp_members, []PyMemberDef{
				PyMember_Def("attribute", Py_T_INT, 0, Py_READONLY|Py_RELATIVE_OFFSET, ""),
				{},
			}),
		}
	case "nested":
		slots = []PySlot{
			PySlot_FUNC(Py_nb_add, testlimitedcapi_binop_123),
			PySlot_DATA(Py_slot_subslots, []PySlot{
				PySlot_FUNC(Py_nb_subtract, testlimitedcapi_binop_234),
				{}, // PySlot_END
			}),
		}
	case "nested_max":
		slots = []PySlot{
			PySlot_FUNC(Py_nb_add, testlimitedcapi_binop_123),
			PySlot_DATA(Py_slot_subslots, []PySlot{
				PySlot_FUNC(Py_nb_subtract, testlimitedcapi_binop_234),
				PySlot_DATA(Py_slot_subslots, []PySlot{
					PySlot_FUNC(Py_nb_multiply, testlimitedcapi_binop_345),
					PySlot_DATA(Py_slot_subslots, []PySlot{
						PySlot_FUNC(Py_nb_true_divide, testlimitedcapi_binop_456),
						PySlot_DATA(Py_slot_subslots, []PySlot{
							PySlot_FUNC(Py_nb_remainder, testlimitedcapi_binop_567),
							{}, // PySlot_END
						}),
						{}, // PySlot_END
					}),
					{}, // PySlot_END
				}),
				{}, // PySlot_END
			}),
		}
	case "nested_over_limit":
		slots = []PySlot{
			PySlot_FUNC(Py_nb_add, testlimitedcapi_binop_123),
			PySlot_DATA(Py_slot_subslots, []PySlot{
				PySlot_FUNC(Py_nb_subtract, testlimitedcapi_binop_234),
				PySlot_DATA(Py_slot_subslots, []PySlot{
					PySlot_FUNC(Py_nb_multiply, testlimitedcapi_binop_345),
					PySlot_DATA(Py_slot_subslots, []PySlot{
						PySlot_FUNC(Py_nb_true_divide, testlimitedcapi_binop_456),
						PySlot_DATA(Py_slot_subslots, []PySlot{
							PySlot_FUNC(Py_nb_remainder, testlimitedcapi_binop_567),
							PySlot_DATA(Py_slot_subslots, []PySlot{
								PySlot_FUNC(Py_nb_xor, testlimitedcapi_binop_678),
								{}, // PySlot_END
							}),
							{}, // PySlot_END
						}),
						{}, // PySlot_END
					}),
					{}, // PySlot_END
				}),
				{}, // PySlot_END
			}),
		}
	case "nested_old":
		slots = []PySlot{
			PySlot_FUNC(Py_nb_add, testlimitedcapi_binop_123),
			PySlot_DATA(Py_tp_slots, []PyType_Slot{
				{Py_nb_subtract, testlimitedcapi_binop_234},
				{0, nil},
			}),
		}
	case "nested_old_max":
		slots = []PySlot{
			PySlot_FUNC(Py_nb_add, testlimitedcapi_binop_123),
			PySlot_DATA(Py_tp_slots, []PyType_Slot{
				{Py_nb_subtract, testlimitedcapi_binop_234},
				{Py_tp_slots, []PyType_Slot{
					{Py_nb_multiply, testlimitedcapi_binop_345},
					{Py_tp_slots, []PyType_Slot{
						{Py_nb_true_divide, testlimitedcapi_binop_456},
						{Py_tp_slots, []PyType_Slot{
							{Py_nb_remainder, testlimitedcapi_binop_567},
							{0, nil},
						}},
						{0, nil},
					}},
					{0, nil},
				}},
				{0, nil},
			}),
		}
	case "nested_old_over_limit":
		slots = []PySlot{
			PySlot_FUNC(Py_nb_add, testlimitedcapi_binop_123),
			PySlot_DATA(Py_tp_slots, []PyType_Slot{
				{Py_nb_subtract, testlimitedcapi_binop_234},
				{Py_tp_slots, []PyType_Slot{
					{Py_nb_multiply, testlimitedcapi_binop_345},
					{Py_tp_slots, []PyType_Slot{
						{Py_nb_true_divide, testlimitedcapi_binop_456},
						{Py_tp_slots, []PyType_Slot{
							{Py_nb_remainder, testlimitedcapi_binop_567},
							{Py_tp_slots, []PyType_Slot{
								{Py_nb_xor, testlimitedcapi_binop_678},
								{0, nil},
							}},
							{0, nil},
						}},
						{0, nil},
					}},
					{0, nil},
				}},
				{0, nil},
			}),
		}
	case "nested_pingpong":
		slots = []PySlot{
			PySlot_FUNC(Py_nb_add, testlimitedcapi_binop_123),
			PySlot_DATA(Py_tp_slots, []PyType_Slot{
				{Py_nb_subtract, testlimitedcapi_binop_234},
				{Py_slot_subslots, []PySlot{
					PySlot_FUNC(Py_nb_multiply, testlimitedcapi_binop_345),
					PySlot_DATA(Py_tp_slots, []PyType_Slot{
						{Py_nb_true_divide, testlimitedcapi_binop_456},
						{Py_slot_subslots, []PySlot{
							PySlot_FUNC(Py_nb_remainder, testlimitedcapi_binop_567),
							{}, // PySlot_END
						}},
						{0, nil},
					}),
					{}, // PySlot_END
				}},
				{0, nil},
			}),
		}
	case "repeat_add":
		slots = []PySlot{
			PySlot_FUNC(Py_nb_add, testlimitedcapi_binop_123),
			PySlot_FUNC(Py_nb_add, testlimitedcapi_binop_456),
		}
	case "repeat_module":
		slots = []PySlot{
			PySlot_DATA(Py_tp_module, Py_True),
			PySlot_DATA(Py_tp_module, Py_False),
		}
	default:
		PyErr_Format(ts, PyExc_SystemError, "bad case: %s", case_name)
		return NULL
	}
	return PyType_FromSlots(ts, append([]PySlot{
		PySlot_DATA(Py_tp_name, "_testlimitedcapi.MyType"),
		PySlot_DATA(Py_tp_module, module),
	}, slots...))
}

func testlimitedcapi_type_from_null_slot(ts *ThreadState, module Value, args *TupleObject) Value {
	var slot_number int64
	if !PyArg_ParseTuple(ts, args, "l", &slot_number) {
		return NULL
	}
	return PyType_FromSlots(ts, []PySlot{
		PySlot_DATA(Py_tp_name, "_testlimitedcapi.MyType"),
		PySlot_DATA(Py_tp_module, module),
		PySlot_PTR_STATIC(uint16(slot_number), nil),
		{}, // PySlot_END
	})
}

func testlimitedcapi_type_from_null_spec_slot(ts *ThreadState, module Value, args *TupleObject) Value {
	var slot_number int64
	if !PyArg_ParseTuple(ts, args, "l", &slot_number) {
		return NULL
	}
	return PyType_FromSpec(ts, &PyType_SlotSpec{
		Name: "_testlimitedcapi.MyType",
		Slots: []PyType_Slot{
			{int(slot_number), nil},
			{0, nil},
		},
	})
}

func testlimitedcapi_demo_create(ts *ThreadState, spec Value, def *PyModuleDef) Value {
	testtype_assert(def == nil)
	return spec
}

func testlimitedcapi_demo_exec(ts *ThreadState, mod Value) int {
	return PyModule_AddStringConstant(ts, mod, "exec_done", "yes")
}

// (Set in init, as module_from_slots uses it.)
var testlimitedcapi_slots_TestMethods []PyMethodDef

func testlimitedcapi_module_from_slots(ts *ThreadState, module Value, args *TupleObject) Value {
	var spec Value
	var case_name string
	if !PyArg_ParseTuple(ts, args, "sO", &case_name, &spec) {
		return NULL
	}
	var slots []PySlot
	switch case_name {
	case "basic":
	case "foreign_slot":
		slots = []PySlot{
			PySlot_DATA(Py_tp_name, "this is not a type"),
		}
	case "state_size":
		slots = []PySlot{
			PySlot_SIZE(Py_mod_state_size, 42),
		}
	case "multi_interp":
		slots = []PySlot{
			PySlot_DATA(Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED),
		}
	case "exec":
		slots = []PySlot{
			PySlot_FUNC(Py_mod_exec, testlimitedcapi_demo_exec),
		}
	case "optional_end":
		slots = []PySlot{
			{SlFlags: PySlot_OPTIONAL},
		}
	case "invalid":
		slots = []PySlot{
			{SlId: Py_slot_invalid},
		}
	case "invalid_fbad":
		slots = []PySlot{
			{SlId: 0xfbad},
		}
	case "optional_invalid":
		slots = []PySlot{
			{SlId: Py_slot_invalid, SlFlags: PySlot_OPTIONAL},
			{SlId: Py_mod_exec, SlValue: testlimitedcapi_demo_exec},
		}
	case "optional_invalid_fbad":
		slots = []PySlot{
			{SlId: 0xfbad, SlFlags: PySlot_OPTIONAL},
			{SlId: Py_mod_exec, SlValue: testlimitedcapi_demo_exec},
		}
	case "old_slot_numbers":
		slots = []PySlot{
			// 1: see old_slot_number_create case
			PySlot_FUNC(2, testlimitedcapi_demo_exec),
			PySlot_DATA(3, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED),
			// 4: see module_from_gil_slot function
		}
	case "new_slot_numbers":
		slots = []PySlot{
			// 84: see new_slot_number_create case
			PySlot_FUNC(85, testlimitedcapi_demo_exec),
			PySlot_FUNC(86, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED),
			// 87: see module_from_gil_slot function
		}
	case "old_slot_number_create":
		slots = []PySlot{
			PySlot_FUNC(1, testlimitedcapi_demo_create),
		}
	case "new_slot_number_create":
		slots = []PySlot{
			PySlot_FUNC(84, testlimitedcapi_demo_create),
		}
	case "nonstatic_mod_methods":
		slots = []PySlot{
			PySlot_DATA(Py_mod_methods, testlimitedcapi_slots_TestMethods),
		}
	case "intptr_methods":
		slots = []PySlot{
			PySlot_PTR_STATIC(Py_mod_methods, testlimitedcapi_slots_TestMethods),
		}
	case "nested":
		slots = []PySlot{
			PySlot_FUNC(Py_mod_exec, testlimitedcapi_demo_exec),
			PySlot_DATA(Py_slot_subslots, []PySlot{
				PySlot_DATA(Py_mod_doc, "doc"),
				{}, // PySlot_END
			}),
		}
	case "nested_max":
		slots = []PySlot{
			PySlot_FUNC(Py_mod_exec, testlimitedcapi_demo_exec),
			PySlot_DATA(Py_slot_subslots, []PySlot{
				PySlot_DATA(Py_slot_subslots, []PySlot{
					PySlot_DATA(Py_slot_subslots, []PySlot{
						PySlot_SIZE(Py_mod_state_size, 53),
						PySlot_DATA(Py_slot_subslots, []PySlot{
							PySlot_DATA(Py_mod_doc, "doc"),
							{}, // PySlot_END
						}),
						{}, // PySlot_END
					}),
					{}, // PySlot_END
				}),
				{}, // PySlot_END
			}),
		}
	case "nested_over_limit":
		slots = []PySlot{
			PySlot_FUNC(Py_mod_exec, testlimitedcapi_demo_exec),
			PySlot_DATA(Py_slot_subslots, []PySlot{
				PySlot_DATA(Py_slot_subslots, []PySlot{
					PySlot_DATA(Py_slot_subslots, []PySlot{
						PySlot_SIZE(Py_mod_state_size, 53),
						PySlot_DATA(Py_slot_subslots, []PySlot{
							PySlot_DATA(Py_mod_doc, "doc"),
							PySlot_DATA(Py_slot_subslots, []PySlot{
								{}, // PySlot_END
							}),
							{}, // PySlot_END
						}),
						{}, // PySlot_END
					}),
					{}, // PySlot_END
				}),
				{}, // PySlot_END
			}),
		}
	case "nested_old":
		slots = []PySlot{
			PySlot_FUNC(Py_mod_exec, testlimitedcapi_demo_exec),
			PySlot_DATA(Py_mod_slots, []PyModuleDef_SlotAny{
				{Py_mod_doc, "doc"},
				{0, nil},
			}),
		}
	case "nested_old_max":
		slots = []PySlot{
			PySlot_FUNC(Py_mod_exec, testlimitedcapi_demo_exec),
			PySlot_DATA(Py_mod_slots, []PyModuleDef_SlotAny{
				{Py_mod_slots, []PyModuleDef_SlotAny{
					{Py_mod_state_size, uintptr(53)},
					{Py_mod_slots, []PyModuleDef_SlotAny{
						{Py_mod_slots, []PyModuleDef_SlotAny{
							{Py_mod_doc, "doc"},
							{0, nil},
						}},
						{0, nil},
					}},
					{0, nil},
				}},
				{0, nil},
			}),
		}
	case "nested_old_over_limit":
		slots = []PySlot{
			PySlot_FUNC(Py_mod_exec, testlimitedcapi_demo_exec),
			PySlot_DATA(Py_mod_slots, []PyModuleDef_SlotAny{
				{Py_mod_slots, []PyModuleDef_SlotAny{
					{Py_mod_state_size, uintptr(53)},
					{Py_mod_slots, []PyModuleDef_SlotAny{
						{Py_mod_slots, []PyModuleDef_SlotAny{
							{Py_mod_slots, []PyModuleDef_SlotAny{
								{Py_mod_doc, "doc"},
								{0, nil},
							}},
							{0, nil},
						}},
						{0, nil},
					}},
					{0, nil},
				}},
				{0, nil},
			}),
		}
	case "nested_pingpong":
		slots = []PySlot{
			PySlot_FUNC(Py_mod_exec, testlimitedcapi_demo_exec),
			PySlot_DATA(Py_mod_slots, []PyModuleDef_SlotAny{
				{Py_slot_subslots, []PySlot{
					PySlot_DATA(Py_mod_slots, []PyModuleDef_SlotAny{
						{Py_mod_state_size, uintptr(53)},
						{Py_slot_subslots, []PySlot{
							PySlot_DATA(Py_mod_doc, "doc"),
							{}, // PySlot_END
						}},
						{0, nil},
					}),
					{}, // PySlot_END
				}},
				{0, nil},
			}),
		}
	case "repeat_create":
		slots = []PySlot{
			PySlot_DATA(Py_mod_create, testlimitedcapi_demo_create),
			PySlot_DATA(Py_mod_create, testlimitedcapi_demo_create),
			PySlot_DATA(Py_mod_create, testlimitedcapi_demo_create),
		}
	case "repeat_gil":
		slots = []PySlot{
			PySlot_DATA(Py_mod_gil, Py_MOD_GIL_NOT_USED),
			PySlot_DATA(Py_mod_gil, Py_MOD_GIL_NOT_USED),
			PySlot_DATA(Py_mod_gil, Py_MOD_GIL_NOT_USED),
		}
	case "repeat_exec":
		slots = []PySlot{
			PySlot_FUNC(Py_mod_exec, testlimitedcapi_demo_exec),
			PySlot_FUNC(Py_mod_exec, testlimitedcapi_demo_exec),
		}
	default:
		PyErr_Format(ts, PyExc_SystemError, "bad case: %s", case_name)
		return NULL
	}
	mod := PyModule_FromSlotsAndSpec(ts, append([]PySlot{
		PySlot_DATA(Py_mod_abi, testlimitedcapi_slots_abi_info),
		PySlot_DATA(Py_mod_gil, Py_MOD_GIL_NOT_USED),
	}, slots...), spec)
	if mod.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			PyErr_Format(ts, PyExc_SystemError, "bad case: %s", case_name)
			return NULL
		}
		return NULL
	}
	if PyModule_Check(mod) {
		var size int
		if PyModule_GetStateSize(ts, mod, &size) < 0 {
			return NULL
		}
		if PyModule_AddIntConstant(ts, mod, "state_size", int64(size)) < 0 {
			return NULL
		}
		if PyModule_Exec(ts, mod) < 0 {
			return NULL
		}
	}
	return mod
}

func testlimitedcapi_module_from_gil_slot(ts *ThreadState, module Value, args *TupleObject) Value {
	var slot_number int64
	var spec Value
	if !PyArg_ParseTuple(ts, args, "lO", &slot_number, &spec) {
		return NULL
	}
	return PyModule_FromSlotsAndSpec(ts, []PySlot{
		PySlot_DATA(Py_mod_abi, testlimitedcapi_slots_abi_info),
		PySlot_PTR_STATIC(uint16(slot_number), Py_MOD_GIL_NOT_USED),
		{}, // PySlot_END
	}, spec)
}

func testlimitedcapi_module_from_null_slot(ts *ThreadState, module Value, args *TupleObject) Value {
	var slot_number int64
	var spec Value
	if !PyArg_ParseTuple(ts, args, "lO", &slot_number, &spec) {
		return NULL
	}
	var maybe_gil_slot uint16 = Py_mod_gil
	if (slot_number == 4) || (slot_number == 87) {
		// Do not repeat the GIL slot
		maybe_gil_slot = Py_slot_invalid
	}
	return PyModule_FromSlotsAndSpec(ts, []PySlot{
		PySlot_DATA(Py_mod_abi, testlimitedcapi_slots_abi_info),
		PySlot_DATA(Py_mod_name, "mymod"),
		PySlot_PTR_STATIC(uint16(slot_number), nil),
		{
			SlId:    maybe_gil_slot,
			SlFlags: PySlot_OPTIONAL,
			SlValue: Py_MOD_GIL_NOT_USED,
		},
		{}, // PySlot_END
	}, spec)
}

func testlimitedcapi_type_from_base_slots(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var base, bases Value
	if !PyArg_ParseTupleAndKeywords(ts,
		args, kwargs, "|OO",
		[]string{"base", "bases"},
		&base, &bases) {
		return NULL
	}

	var base_slots, bases_slots []PySlot // empty_slots
	if !base.IsNULL() {
		base_slots = []PySlot{PySlot_DATA(Py_tp_base, base)}
	}
	if !bases.IsNULL() {
		bases_slots = []PySlot{PySlot_DATA(Py_tp_bases, bases)}
	}

	return PyType_FromSlots(ts, []PySlot{
		PySlot_STATIC_DATA(Py_tp_name, "_testcapi.HeapCTypeWithBases"),
		PySlot_UINT64(Py_tp_flags, Py_TPFLAGS_BASETYPE),
		PySlot_DATA(Py_slot_subslots, base_slots),
		PySlot_DATA(Py_slot_subslots, bases_slots),
		{}, // PySlot_END
	})
}

func init() {
	testlimitedcapi_slots_TestMethods = []PyMethodDef{
		{MlName: "type_from_slots", MlMeth: methVarargs(testlimitedcapi_type_from_slots), MlFlags: METH_VARARGS},
		{MlName: "module_from_gil_slot", MlMeth: methVarargs(testlimitedcapi_module_from_gil_slot), MlFlags: METH_VARARGS},
		{MlName: "type_from_null_slot", MlMeth: methVarargs(testlimitedcapi_type_from_null_slot), MlFlags: METH_VARARGS},
		{MlName: "type_from_null_spec_slot", MlMeth: methVarargs(testlimitedcapi_type_from_null_spec_slot), MlFlags: METH_VARARGS},
		{MlName: "module_from_slots", MlMeth: methVarargs(testlimitedcapi_module_from_slots), MlFlags: METH_VARARGS},
		{MlName: "module_from_null_slot", MlMeth: methVarargs(testlimitedcapi_module_from_null_slot), MlFlags: METH_VARARGS},
		{MlName: "type_from_base_slots", MlMeth: methVarargsKw(testlimitedcapi_type_from_base_slots),
			MlFlags: METH_VARARGS | METH_KEYWORDS},
	}
	testlimitedcapi_module.add(testlimitedcapi_slots_TestMethods, nil)
}
