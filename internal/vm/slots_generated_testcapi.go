//go:build testcapi

// Translates Include/slots_generated.h, Include/internal/pycore_slots_generated.h
// and Python/slots_generated.c of CPython 3.15.3 (made there by
// Tools/build/generate_slots.py): the slot IDs of types and modules, their
// names and properties. orochi: only the test modules define types and
// modules from slots, so this is in the testcapi build. The IDs 1 to 4 have
// an old meaning too (_Py_SLOT_COMPAT_VALUE); moduleobject.go has the old
// Py_mod_* constants, so that the new values are called Py_mod_*_slot here.
// _PySlot_type_getslot is in typeslots_testcapi.go.

package vm

const (
	Py_slot_end                       = 0
	Py_mp_subscript                   = 5
	Py_nb_absolute                    = 6
	Py_nb_add                         = 7
	Py_nb_and                         = 8
	Py_nb_bool                        = 9
	Py_nb_divmod                      = 10
	Py_nb_float                       = 11
	Py_nb_floor_divide                = 12
	Py_nb_index                       = 13
	Py_nb_inplace_add                 = 14
	Py_nb_inplace_and                 = 15
	Py_nb_inplace_floor_divide        = 16
	Py_nb_inplace_lshift              = 17
	Py_nb_inplace_multiply            = 18
	Py_nb_inplace_or                  = 19
	Py_nb_inplace_power               = 20
	Py_nb_inplace_remainder           = 21
	Py_nb_inplace_rshift              = 22
	Py_nb_inplace_subtract            = 23
	Py_nb_inplace_true_divide         = 24
	Py_nb_inplace_xor                 = 25
	Py_nb_int                         = 26
	Py_nb_invert                      = 27
	Py_nb_lshift                      = 28
	Py_nb_multiply                    = 29
	Py_nb_negative                    = 30
	Py_nb_or                          = 31
	Py_nb_positive                    = 32
	Py_nb_power                       = 33
	Py_nb_remainder                   = 34
	Py_nb_rshift                      = 35
	Py_nb_subtract                    = 36
	Py_nb_true_divide                 = 37
	Py_nb_xor                         = 38
	Py_sq_ass_item                    = 39
	Py_sq_concat                      = 40
	Py_sq_contains                    = 41
	Py_sq_inplace_concat              = 42
	Py_sq_inplace_repeat              = 43
	Py_sq_item                        = 44
	Py_sq_length                      = 45
	Py_sq_repeat                      = 46
	Py_tp_alloc                       = 47
	Py_tp_base                        = 48
	Py_tp_bases                       = 49
	Py_tp_call                        = 50
	Py_tp_clear                       = 51
	Py_tp_dealloc                     = 52
	Py_tp_del                         = 53
	Py_tp_descr_get                   = 54
	Py_tp_descr_set                   = 55
	Py_tp_doc                         = 56
	Py_tp_getattr                     = 57
	Py_tp_getattro                    = 58
	Py_tp_hash                        = 59
	Py_tp_init                        = 60
	Py_tp_is_gc                       = 61
	Py_tp_iter                        = 62
	Py_tp_iternext                    = 63
	Py_tp_methods                     = 64
	Py_tp_new                         = 65
	Py_tp_repr                        = 66
	Py_tp_richcompare                 = 67
	Py_tp_setattr                     = 68
	Py_tp_setattro                    = 69
	Py_tp_str                         = 70
	Py_tp_traverse                    = 71
	Py_tp_members                     = 72
	Py_tp_getset                      = 73
	Py_tp_free                        = 74
	Py_nb_matrix_multiply             = 75
	Py_nb_inplace_matrix_multiply     = 76
	Py_am_await                       = 77
	Py_am_aiter                       = 78
	Py_am_anext                       = 79
	Py_tp_finalize                    = 80
	Py_am_send                        = 81
	Py_tp_vectorcall                  = 82
	Py_tp_token                       = 83
	Py_mod_create_slot                = 84
	Py_mod_exec_slot                  = 85
	Py_mod_multiple_interpreters_slot = 86
	Py_mod_gil_slot                   = 87
	Py_bf_getbuffer                   = 88
	Py_bf_releasebuffer               = 89
	Py_mp_ass_subscript               = 90
	Py_mp_length                      = 91
	Py_slot_subslots                  = 92
	Py_tp_slots                       = 93
	Py_mod_slots                      = 94
	Py_tp_name                        = 95
	Py_tp_basicsize                   = 96
	Py_tp_extra_basicsize             = 97
	Py_tp_itemsize                    = 98
	Py_tp_flags                       = 99
	Py_mod_name                       = 100
	Py_mod_doc                        = 101
	Py_mod_state_size                 = 102
	Py_mod_methods                    = 103
	Py_mod_state_traverse             = 104
	Py_mod_state_clear                = 105
	Py_mod_state_free                 = 106
	Py_tp_metaclass                   = 107
	Py_tp_module                      = 108
	Py_mod_abi                        = 109
	Py_mod_token                      = 110
	_Py_slot_COUNT                    = 111
	Py_slot_invalid                   = 0xffff
)

// _PySlot_names are the names of the slot IDs.
var _PySlot_names = [...]string{
	"Py_slot_end",
	"Py_bf_getbuffer/Py_mod_create",
	"Py_bf_releasebuffer/Py_mod_exec",
	"Py_mp_ass_subscript/Py_mod_multiple_interpreters",
	"Py_mp_length/Py_mod_gil",
	"Py_mp_subscript",
	"Py_nb_absolute",
	"Py_nb_add",
	"Py_nb_and",
	"Py_nb_bool",
	"Py_nb_divmod",
	"Py_nb_float",
	"Py_nb_floor_divide",
	"Py_nb_index",
	"Py_nb_inplace_add",
	"Py_nb_inplace_and",
	"Py_nb_inplace_floor_divide",
	"Py_nb_inplace_lshift",
	"Py_nb_inplace_multiply",
	"Py_nb_inplace_or",
	"Py_nb_inplace_power",
	"Py_nb_inplace_remainder",
	"Py_nb_inplace_rshift",
	"Py_nb_inplace_subtract",
	"Py_nb_inplace_true_divide",
	"Py_nb_inplace_xor",
	"Py_nb_int",
	"Py_nb_invert",
	"Py_nb_lshift",
	"Py_nb_multiply",
	"Py_nb_negative",
	"Py_nb_or",
	"Py_nb_positive",
	"Py_nb_power",
	"Py_nb_remainder",
	"Py_nb_rshift",
	"Py_nb_subtract",
	"Py_nb_true_divide",
	"Py_nb_xor",
	"Py_sq_ass_item",
	"Py_sq_concat",
	"Py_sq_contains",
	"Py_sq_inplace_concat",
	"Py_sq_inplace_repeat",
	"Py_sq_item",
	"Py_sq_length",
	"Py_sq_repeat",
	"Py_tp_alloc",
	"Py_tp_base",
	"Py_tp_bases",
	"Py_tp_call",
	"Py_tp_clear",
	"Py_tp_dealloc",
	"Py_tp_del",
	"Py_tp_descr_get",
	"Py_tp_descr_set",
	"Py_tp_doc",
	"Py_tp_getattr",
	"Py_tp_getattro",
	"Py_tp_hash",
	"Py_tp_init",
	"Py_tp_is_gc",
	"Py_tp_iter",
	"Py_tp_iternext",
	"Py_tp_methods",
	"Py_tp_new",
	"Py_tp_repr",
	"Py_tp_richcompare",
	"Py_tp_setattr",
	"Py_tp_setattro",
	"Py_tp_str",
	"Py_tp_traverse",
	"Py_tp_members",
	"Py_tp_getset",
	"Py_tp_free",
	"Py_nb_matrix_multiply",
	"Py_nb_inplace_matrix_multiply",
	"Py_am_await",
	"Py_am_aiter",
	"Py_am_anext",
	"Py_tp_finalize",
	"Py_am_send",
	"Py_tp_vectorcall",
	"Py_tp_token",
	"Py_mod_create",
	"Py_mod_exec",
	"Py_mod_multiple_interpreters",
	"Py_mod_gil",
	"Py_bf_getbuffer",
	"Py_bf_releasebuffer",
	"Py_mp_ass_subscript",
	"Py_mp_length",
	"Py_slot_subslots",
	"Py_tp_slots",
	"Py_mod_slots",
	"Py_tp_name",
	"Py_tp_basicsize",
	"Py_tp_extra_basicsize",
	"Py_tp_itemsize",
	"Py_tp_flags",
	"Py_mod_name",
	"Py_mod_doc",
	"Py_mod_state_size",
	"Py_mod_methods",
	"Py_mod_state_traverse",
	"Py_mod_state_clear",
	"Py_mod_state_free",
	"Py_tp_metaclass",
	"Py_tp_module",
	"Py_mod_abi",
	"Py_mod_token",
}

// _PySlot_resolve_type_slot: see the C function of the same name.
func _PySlot_resolve_type_slot(slot_id uint16) uint16 {
	switch slot_id {
	case 1:
		return Py_bf_getbuffer
	case 2:
		return Py_bf_releasebuffer
	case 3:
		return Py_mp_ass_subscript
	case 4:
		return Py_mp_length
	case Py_slot_end,
		Py_mp_subscript,
		Py_nb_absolute,
		Py_nb_add,
		Py_nb_and,
		Py_nb_bool,
		Py_nb_divmod,
		Py_nb_float,
		Py_nb_floor_divide,
		Py_nb_index,
		Py_nb_inplace_add,
		Py_nb_inplace_and,
		Py_nb_inplace_floor_divide,
		Py_nb_inplace_lshift,
		Py_nb_inplace_multiply,
		Py_nb_inplace_or,
		Py_nb_inplace_power,
		Py_nb_inplace_remainder,
		Py_nb_inplace_rshift,
		Py_nb_inplace_subtract,
		Py_nb_inplace_true_divide,
		Py_nb_inplace_xor,
		Py_nb_int,
		Py_nb_invert,
		Py_nb_lshift,
		Py_nb_multiply,
		Py_nb_negative,
		Py_nb_or,
		Py_nb_positive,
		Py_nb_power,
		Py_nb_remainder,
		Py_nb_rshift,
		Py_nb_subtract,
		Py_nb_true_divide,
		Py_nb_xor,
		Py_sq_ass_item,
		Py_sq_concat,
		Py_sq_contains,
		Py_sq_inplace_concat,
		Py_sq_inplace_repeat,
		Py_sq_item,
		Py_sq_length,
		Py_sq_repeat,
		Py_tp_alloc,
		Py_tp_base,
		Py_tp_bases,
		Py_tp_call,
		Py_tp_clear,
		Py_tp_dealloc,
		Py_tp_del,
		Py_tp_descr_get,
		Py_tp_descr_set,
		Py_tp_doc,
		Py_tp_getattr,
		Py_tp_getattro,
		Py_tp_hash,
		Py_tp_init,
		Py_tp_is_gc,
		Py_tp_iter,
		Py_tp_iternext,
		Py_tp_methods,
		Py_tp_new,
		Py_tp_repr,
		Py_tp_richcompare,
		Py_tp_setattr,
		Py_tp_setattro,
		Py_tp_str,
		Py_tp_traverse,
		Py_tp_members,
		Py_tp_getset,
		Py_tp_free,
		Py_nb_matrix_multiply,
		Py_nb_inplace_matrix_multiply,
		Py_am_await,
		Py_am_aiter,
		Py_am_anext,
		Py_tp_finalize,
		Py_am_send,
		Py_tp_vectorcall,
		Py_tp_token,
		Py_bf_getbuffer,
		Py_bf_releasebuffer,
		Py_mp_ass_subscript,
		Py_mp_length,
		Py_slot_subslots,
		Py_tp_slots,
		Py_tp_name,
		Py_tp_basicsize,
		Py_tp_extra_basicsize,
		Py_tp_itemsize,
		Py_tp_flags,
		Py_tp_metaclass,
		Py_tp_module:
		return slot_id
	default:
		return Py_slot_invalid
	}
}

// _PySlot_resolve_mod_slot: see the C function of the same name.
func _PySlot_resolve_mod_slot(slot_id uint16) uint16 {
	switch slot_id {
	case 1:
		return Py_mod_create_slot
	case 2:
		return Py_mod_exec_slot
	case 3:
		return Py_mod_multiple_interpreters_slot
	case 4:
		return Py_mod_gil_slot
	case Py_slot_end,
		Py_mod_create_slot,
		Py_mod_exec_slot,
		Py_mod_multiple_interpreters_slot,
		Py_mod_gil_slot,
		Py_slot_subslots,
		Py_mod_slots,
		Py_mod_name,
		Py_mod_doc,
		Py_mod_state_size,
		Py_mod_methods,
		Py_mod_state_traverse,
		Py_mod_state_clear,
		Py_mod_state_free,
		Py_mod_abi,
		Py_mod_token:
		return slot_id
	default:
		return Py_slot_invalid
	}
}

// _PySlot_get_dtype: see the C function of the same name.
func _PySlot_get_dtype(slot_id uint16) _PySlot_DTYPE {
	switch slot_id {
	case Py_slot_end:
		return _PySlot_DTYPE_VOID
	case Py_mp_subscript,
		Py_nb_absolute,
		Py_nb_add,
		Py_nb_and,
		Py_nb_bool,
		Py_nb_divmod,
		Py_nb_float,
		Py_nb_floor_divide,
		Py_nb_index,
		Py_nb_inplace_add,
		Py_nb_inplace_and,
		Py_nb_inplace_floor_divide,
		Py_nb_inplace_lshift,
		Py_nb_inplace_multiply,
		Py_nb_inplace_or,
		Py_nb_inplace_power,
		Py_nb_inplace_remainder,
		Py_nb_inplace_rshift,
		Py_nb_inplace_subtract,
		Py_nb_inplace_true_divide,
		Py_nb_inplace_xor,
		Py_nb_int,
		Py_nb_invert,
		Py_nb_lshift,
		Py_nb_multiply,
		Py_nb_negative,
		Py_nb_or,
		Py_nb_positive,
		Py_nb_power,
		Py_nb_remainder,
		Py_nb_rshift,
		Py_nb_subtract,
		Py_nb_true_divide,
		Py_nb_xor,
		Py_sq_ass_item,
		Py_sq_concat,
		Py_sq_contains,
		Py_sq_inplace_concat,
		Py_sq_inplace_repeat,
		Py_sq_item,
		Py_sq_length,
		Py_sq_repeat,
		Py_tp_alloc,
		Py_tp_call,
		Py_tp_clear,
		Py_tp_dealloc,
		Py_tp_del,
		Py_tp_descr_get,
		Py_tp_descr_set,
		Py_tp_getattr,
		Py_tp_getattro,
		Py_tp_hash,
		Py_tp_init,
		Py_tp_is_gc,
		Py_tp_iter,
		Py_tp_iternext,
		Py_tp_new,
		Py_tp_repr,
		Py_tp_richcompare,
		Py_tp_setattr,
		Py_tp_setattro,
		Py_tp_str,
		Py_tp_traverse,
		Py_tp_free,
		Py_nb_matrix_multiply,
		Py_nb_inplace_matrix_multiply,
		Py_am_await,
		Py_am_aiter,
		Py_am_anext,
		Py_tp_finalize,
		Py_am_send,
		Py_tp_vectorcall,
		Py_mod_create_slot,
		Py_mod_exec_slot,
		Py_bf_getbuffer,
		Py_bf_releasebuffer,
		Py_mp_ass_subscript,
		Py_mp_length,
		Py_mod_state_traverse,
		Py_mod_state_clear,
		Py_mod_state_free:
		return _PySlot_DTYPE_FUNC
	case Py_tp_base,
		Py_tp_bases,
		Py_tp_doc,
		Py_tp_methods,
		Py_tp_members,
		Py_tp_getset,
		Py_tp_token,
		Py_slot_subslots,
		Py_tp_slots,
		Py_mod_slots,
		Py_tp_name,
		Py_mod_name,
		Py_mod_doc,
		Py_mod_methods,
		Py_tp_metaclass,
		Py_tp_module,
		Py_mod_abi,
		Py_mod_token:
		return _PySlot_DTYPE_PTR
	case Py_mod_multiple_interpreters_slot,
		Py_mod_gil_slot,
		Py_tp_flags:
		return _PySlot_DTYPE_UINT64
	case Py_tp_basicsize,
		Py_tp_extra_basicsize,
		Py_tp_itemsize,
		Py_mod_state_size:
		return _PySlot_DTYPE_SIZE
	}
	return _PySlot_DTYPE_VOID
}

// _PySlot_get_must_be_static: see the C function of the same name.
func _PySlot_get_must_be_static(slot_id uint16) bool {
	switch slot_id {
	case Py_tp_methods,
		Py_tp_members,
		Py_tp_getset,
		Py_mod_methods:
		return true
	}
	return false
}

// _PySlot_get_null_handling: see the C function of the same name.
func _PySlot_get_null_handling(slot_id uint16) _PySlot_PROBLEM_HANDLING {
	switch slot_id {
	case Py_slot_end,
		Py_tp_doc,
		Py_tp_token,
		Py_mod_multiple_interpreters_slot,
		Py_mod_gil_slot,
		Py_slot_subslots,
		Py_tp_slots,
		Py_mod_slots,
		Py_tp_basicsize,
		Py_tp_extra_basicsize,
		Py_tp_itemsize,
		Py_tp_flags,
		Py_mod_state_size:
		return _PySlot_PROBLEM_ALLOW
	case Py_mp_subscript,
		Py_nb_absolute,
		Py_nb_add,
		Py_nb_and,
		Py_nb_bool,
		Py_nb_divmod,
		Py_nb_float,
		Py_nb_floor_divide,
		Py_nb_index,
		Py_nb_inplace_add,
		Py_nb_inplace_and,
		Py_nb_inplace_floor_divide,
		Py_nb_inplace_lshift,
		Py_nb_inplace_multiply,
		Py_nb_inplace_or,
		Py_nb_inplace_power,
		Py_nb_inplace_remainder,
		Py_nb_inplace_rshift,
		Py_nb_inplace_subtract,
		Py_nb_inplace_true_divide,
		Py_nb_inplace_xor,
		Py_nb_int,
		Py_nb_invert,
		Py_nb_lshift,
		Py_nb_multiply,
		Py_nb_negative,
		Py_nb_or,
		Py_nb_positive,
		Py_nb_power,
		Py_nb_remainder,
		Py_nb_rshift,
		Py_nb_subtract,
		Py_nb_true_divide,
		Py_nb_xor,
		Py_sq_ass_item,
		Py_sq_concat,
		Py_sq_contains,
		Py_sq_inplace_concat,
		Py_sq_inplace_repeat,
		Py_sq_item,
		Py_sq_length,
		Py_sq_repeat,
		Py_tp_alloc,
		Py_tp_base,
		Py_tp_bases,
		Py_tp_call,
		Py_tp_clear,
		Py_tp_dealloc,
		Py_tp_del,
		Py_tp_descr_get,
		Py_tp_descr_set,
		Py_tp_getattr,
		Py_tp_getattro,
		Py_tp_hash,
		Py_tp_init,
		Py_tp_is_gc,
		Py_tp_iter,
		Py_tp_iternext,
		Py_tp_methods,
		Py_tp_new,
		Py_tp_repr,
		Py_tp_richcompare,
		Py_tp_setattr,
		Py_tp_setattro,
		Py_tp_str,
		Py_tp_traverse,
		Py_tp_getset,
		Py_tp_free,
		Py_nb_matrix_multiply,
		Py_nb_inplace_matrix_multiply,
		Py_am_await,
		Py_am_aiter,
		Py_am_anext,
		Py_tp_finalize,
		Py_am_send,
		Py_tp_vectorcall,
		Py_mod_create_slot,
		Py_bf_getbuffer,
		Py_bf_releasebuffer,
		Py_mp_ass_subscript,
		Py_mp_length:
		return _PySlot_PROBLEM_DEPRECATED
	default:
		return _PySlot_PROBLEM_REJECT
	}
}

// _PySlot_get_duplicate_handling: see the C function of the same name.
func _PySlot_get_duplicate_handling(slot_id uint16) _PySlot_PROBLEM_HANDLING {
	switch slot_id {
	case Py_mp_subscript,
		Py_nb_absolute,
		Py_nb_add,
		Py_nb_and,
		Py_nb_bool,
		Py_nb_divmod,
		Py_nb_float,
		Py_nb_floor_divide,
		Py_nb_index,
		Py_nb_inplace_add,
		Py_nb_inplace_and,
		Py_nb_inplace_floor_divide,
		Py_nb_inplace_lshift,
		Py_nb_inplace_multiply,
		Py_nb_inplace_or,
		Py_nb_inplace_power,
		Py_nb_inplace_remainder,
		Py_nb_inplace_rshift,
		Py_nb_inplace_subtract,
		Py_nb_inplace_true_divide,
		Py_nb_inplace_xor,
		Py_nb_int,
		Py_nb_invert,
		Py_nb_lshift,
		Py_nb_multiply,
		Py_nb_negative,
		Py_nb_or,
		Py_nb_positive,
		Py_nb_power,
		Py_nb_remainder,
		Py_nb_rshift,
		Py_nb_subtract,
		Py_nb_true_divide,
		Py_nb_xor,
		Py_sq_ass_item,
		Py_sq_concat,
		Py_sq_contains,
		Py_sq_inplace_concat,
		Py_sq_inplace_repeat,
		Py_sq_item,
		Py_sq_length,
		Py_sq_repeat,
		Py_tp_alloc,
		Py_tp_base,
		Py_tp_bases,
		Py_tp_call,
		Py_tp_clear,
		Py_tp_dealloc,
		Py_tp_del,
		Py_tp_descr_get,
		Py_tp_descr_set,
		Py_tp_getattr,
		Py_tp_getattro,
		Py_tp_hash,
		Py_tp_init,
		Py_tp_is_gc,
		Py_tp_iter,
		Py_tp_iternext,
		Py_tp_methods,
		Py_tp_new,
		Py_tp_repr,
		Py_tp_richcompare,
		Py_tp_setattr,
		Py_tp_setattro,
		Py_tp_str,
		Py_tp_traverse,
		Py_tp_getset,
		Py_tp_free,
		Py_nb_matrix_multiply,
		Py_nb_inplace_matrix_multiply,
		Py_am_await,
		Py_am_aiter,
		Py_am_anext,
		Py_tp_finalize,
		Py_am_send,
		Py_tp_vectorcall,
		Py_tp_token,
		Py_bf_getbuffer,
		Py_bf_releasebuffer,
		Py_mp_ass_subscript,
		Py_mp_length:
		return _PySlot_PROBLEM_DEPRECATED
	case Py_mod_exec_slot,
		Py_mod_abi:
		return _PySlot_PROBLEM_ALLOW
	default:
		return _PySlot_PROBLEM_REJECT
	}
}
