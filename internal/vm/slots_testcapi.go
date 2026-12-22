//go:build testcapi

// Translates Python/slots.c of CPython 3.15.3 with Include/slots.h and
// Include/internal/pycore_slots.h: the iterator over the slots that define
// a type (PyType_FromSlots) or a module (PyModule_FromSlotsAndSpec).
//
// orochi: how this differs from CPython:
//   - Only the test modules define types and modules from slots: the types
//     and modules of the runtime are Go values. So the file is in the
//     testcapi build.
//   - The union of a slot's value (sl_ptr, sl_func, sl_size, sl_int64,
//     sl_uint64) is one Go value, SlValue: nil for a NULL pointer, a Go
//     function for sl_func, an int for sl_size, an int64 and a uint64 for
//     the others. _PySlot_as_size and _PySlot_as_uint64 read a number of
//     any of these types, which is what C's cast from an intptr
//     (PySlot_INTPTR) does.
//   - An array of slots ends with its last element: the end marker
//     (Py_slot_end) may be left out. A nil array is NULL.

package vm

import (
	"reflect"
)

// PySlot is a slot of a type or of a module.
type PySlot struct {
	SlId    uint16
	SlFlags uint16
	SlValue any
}

// The flags of a slot.
const (
	PySlot_OPTIONAL = 0x0001
	PySlot_STATIC   = 0x0002
	PySlot_INTPTR   = 0x0004
)

// PySlot_DATA is the slot name with the pointer or the number value.
func PySlot_DATA(name uint16, value any) PySlot {
	return PySlot{SlId: name, SlFlags: PySlot_INTPTR, SlValue: value}
}

// PySlot_FUNC is the slot name with the function value.
func PySlot_FUNC(name uint16, value any) PySlot { return PySlot{SlId: name, SlValue: value} }

// PySlot_SIZE is the slot name with the size value.
func PySlot_SIZE(name uint16, value int) PySlot { return PySlot{SlId: name, SlValue: value} }

// PySlot_INT64 is the slot name with the int64 value.
func PySlot_INT64(name uint16, value int64) PySlot { return PySlot{SlId: name, SlValue: value} }

// PySlot_UINT64 is the slot name with the uint64 value.
func PySlot_UINT64(name uint16, value uint64) PySlot { return PySlot{SlId: name, SlValue: value} }

// PySlot_STATIC_DATA is the slot name with the static data value.
func PySlot_STATIC_DATA(name uint16, value any) PySlot {
	return PySlot{SlId: name, SlFlags: PySlot_STATIC, SlValue: value}
}

// PySlot_PTR is the slot name with the pointer value.
func PySlot_PTR(name uint16, value any) PySlot {
	return PySlot{SlId: name, SlFlags: PySlot_INTPTR, SlValue: value}
}

// PySlot_PTR_STATIC is the slot name with the static pointer value.
func PySlot_PTR_STATIC(name uint16, value any) PySlot {
	return PySlot{SlId: name, SlFlags: PySlot_INTPTR | PySlot_STATIC, SlValue: value}
}

// PyType_Slot is a slot of the old array of slots of a type.
type PyType_Slot struct {
	Slot  int
	Pfunc any
}

// PyModuleDef_SlotAny is a slot of a module definition whose value is a
// function or a pointer (C's struct PyModuleDef_Slot; moduleobject.go's
// PyModuleDef_Slot holds only small integers).
type PyModuleDef_SlotAny struct {
	Slot  int
	Value any
}

/* Slot data type */

type _PySlot_DTYPE int

const (
	_PySlot_DTYPE_VOID _PySlot_DTYPE = iota
	_PySlot_DTYPE_FUNC
	_PySlot_DTYPE_PTR
	_PySlot_DTYPE_SIZE
	_PySlot_DTYPE_INT64
	_PySlot_DTYPE_UINT64
)

/* Slot kind, used to identify:
 * - the thing the slot initializes (type/module/special)
 * - the struct type (PySlot/PyType_Slot/PyModuleDef_Slot)
 */

type _PySlot_KIND int

const (
	_PySlot_KIND_TYPE _PySlot_KIND = iota
	_PySlot_KIND_MOD
	_PySlot_KIND_COMPAT
	_PySlot_KIND_SLOT
)

type _PySlot_PROBLEM_HANDLING int

const (
	_PySlot_PROBLEM_ALLOW _PySlot_PROBLEM_HANDLING = iota
	_PySlot_PROBLEM_DEPRECATED
	_PySlot_PROBLEM_REJECT
)

const _PySlot_MAX_NESTING = 5

/* State for one nesting level of a slots iterator */

type _PySlotIterator_state struct {
	// tagged by slot_struct_kind; C has a pointer to the current slot and
	// one member of the union, which the tag names
	slot             []PySlot              // with _PySlot_KIND_SLOT
	tp_slot          []PyType_Slot         // with _PySlot_KIND_TYPE
	mod_slot         []PyModuleDef_SlotAny // with _PySlot_KIND_MOD
	null             bool                  // the pointer is NULL
	slot_struct_kind _PySlot_KIND
}

/* State for a slots iterator */

type _PySlotIterator struct {
	state           *_PySlotIterator_state
	states          [_PySlot_MAX_NESTING]_PySlotIterator_state
	seen            [_Py_slot_COUNT]bool
	kind            _PySlot_KIND
	recursion_level int
	is_at_end       bool
	is_first_run    bool

	// Name of the object (type/module) being defined, NULL if unknown.
	// Must be set by the callers as soon as it's known.
	name string

	/* Output information: */

	// The slot. Always a copy; may be modified by caller of the iterator.
	current PySlot
}

// _PySlot_isNULL reports whether the value of a slot is a NULL pointer: no
// value, or a nil pointer, function or slice.
func _PySlot_isNULL(v any) bool {
	if v == nil {
		return true
	}
	if o, ok := v.(Value); ok {
		return o.IsNULL()
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Func, reflect.Slice, reflect.Map:
		return rv.IsNil()
	}
	return false
}

// _PySlot_as_uint64 returns the number that a slot holds.
func _PySlot_as_uint64(v any) uint64 {
	switch v := v.(type) {
	case int:
		return uint64(v)
	case int64:
		return uint64(v)
	case uint64:
		return v
	case uintptr:
		return uint64(v)
	case uint32:
		return uint64(v)
	}
	return uint64(voidPtr(v)) // the address of a pointer
}

// _PySlot_as_size returns the size that a slot holds.
func _PySlot_as_size(v any) int { return int(_PySlot_as_uint64(v)) }

// _PySlot_GetName returns the name of the slot ID id.
func _PySlot_GetName(id uint16) string {
	if id >= _Py_slot_COUNT {
		return "<unknown_slot>"
	}
	if id == Py_slot_invalid {
		return "Py_slot_invalid"
	}
	return _PySlot_names[id]
}

func _PySlot_err_bad_slot(ts *ThreadState, kind string, id uint16) {
	if id < _Py_slot_COUNT {
		PyErr_Format(ts, PyExc_SystemError, "invalid %s slot %d (%s)",
			kind, int(id), _PySlot_names[id])
	} else if id == Py_slot_invalid {
		PyErr_Format(ts, PyExc_SystemError, "invalid slot (Py_slot_invalid, %u)",
			uint32(id))
	} else {
		PyErr_Format(ts, PyExc_SystemError, "unknown %s slot ID %u",
			kind, uint32(id))
	}
}

func kind_name(kind _PySlot_KIND) string {
	switch kind {
	case _PySlot_KIND_TYPE:
		return "type"
	case _PySlot_KIND_MOD:
		return "module"
	case _PySlot_KIND_COMPAT:
		return "compat"
	case _PySlot_KIND_SLOT:
		return "generic slot"
	}
	panic("unreachable")
}

// setAnySlot points the state at the array slots (C's any_slot).
func (state *_PySlotIterator_state) setAnySlot(slots any) {
	state.slot, state.tp_slot, state.mod_slot = nil, nil, nil
	switch s := slots.(type) {
	case []PySlot:
		state.slot = s
	case []PyType_Slot:
		state.tp_slot = s
	case []PyModuleDef_SlotAny:
		state.mod_slot = s
	}
	state.null = _PySlot_isNULL(slots)
}

func init_with_kind(it *_PySlotIterator, slots any, result_kind, slot_struct_kind _PySlot_KIND) {
	*it = _PySlotIterator{}
	it.state = &it.states[0]
	it.state.setAnySlot(slots)
	it.state.slot_struct_kind = slot_struct_kind
	it.kind = result_kind
	it.name = ""
	it.recursion_level = 0
	it.is_at_end = false
	it.is_first_run = true
	it.current.SlId = 0
}

/* Initialize an iterator using a PySlot array */

func _PySlotIterator_Init(it *_PySlotIterator, slots []PySlot, result_kind _PySlot_KIND) {
	init_with_kind(it, slots, result_kind, _PySlot_KIND_SLOT)
}

/* Initialize an iterator using a legacy slot array */

func _PySlotIterator_InitLegacy(it *_PySlotIterator, slots any, kind _PySlot_KIND) {
	init_with_kind(it, slots, kind, kind)
}

/* Reset a *successfully exhausted* iterator to the beginning.
 * The *slots* must be the same as for the previous
 * `_PySlotIterator_InitWithKind` call.
 * (Unlike creating a new iterator, we can skip some validation after Rewind.)
 */

func _PySlotIterator_Rewind(it *_PySlotIterator, slots any) {
	it.is_at_end = false
	it.state.setAnySlot(slots)
	it.is_first_run = false
}

/* Return 1 if given slot was "seen" by an earlier _PySlotIterator_Next call.
 * (This state is not reset by rewinding.)
 */

func _PySlotIterator_SawSlot(it *_PySlotIterator, id int) bool { return it.seen[id] }

// Advance `it` to the next entry. Currently cannot fail.
func slotiter_advance(it *_PySlotIterator) {
	switch it.state.slot_struct_kind {
	case _PySlot_KIND_SLOT:
		it.state.slot = it.state.slot[1:]
	case _PySlot_KIND_TYPE:
		it.state.tp_slot = it.state.tp_slot[1:]
	case _PySlot_KIND_MOD:
		it.state.mod_slot = it.state.mod_slot[1:]
	default:
		panic("unreachable")
	}
}

/* Iteration function.
 *
 * Return false at the end (when successfully exhausted).
 * Otherwise (even on error), fill output information in `it` and return true.
 *
 * On error, set an exception and set `it->current.sl_id` to `Py_slot_invalid`.
 */

func _PySlotIterator_Next(ts *ThreadState, it *_PySlotIterator) bool {
	it.current.SlId = 0xffff // -1

	for {
		if it.state.null {
			if it.recursion_level == 0 {
				it.is_at_end = true
				return false
			}
			it.recursion_level--
			it.state = &it.states[it.recursion_level]
			slotiter_advance(it)
			continue
		}

		// orochi: the end of the Go array stands for the end marker.
		it.current = PySlot{}
		switch it.state.slot_struct_kind {
		case _PySlot_KIND_SLOT:
			if len(it.state.slot) > 0 {
				it.current = it.state.slot[0]
			}
		case _PySlot_KIND_TYPE:
			if len(it.state.tp_slot) > 0 {
				it.current.SlId = uint16(it.state.tp_slot[0].Slot)
				it.current.SlFlags = PySlot_INTPTR
				it.current.SlValue = it.state.tp_slot[0].Pfunc
			}
		case _PySlot_KIND_MOD:
			if len(it.state.mod_slot) > 0 {
				it.current.SlId = uint16(it.state.mod_slot[0].Slot)
				it.current.SlFlags = PySlot_INTPTR
				it.current.SlValue = it.state.mod_slot[0].Value
			}
		default:
			panic("unreachable")
		}

		/* shorter local names */
		result := &it.current
		flags := result.SlFlags

		orig_id := result.SlId
		switch it.kind {
		case _PySlot_KIND_TYPE:
			result.SlId = _PySlot_resolve_type_slot(result.SlId)
		case _PySlot_KIND_MOD:
			result.SlId = _PySlot_resolve_mod_slot(result.SlId)
		default:
			panic("unreachable")
		}

		if result.SlId == Py_slot_invalid {
			if flags&PySlot_OPTIONAL != 0 {
				slotiter_advance(it)
				continue
			}
			_PySlot_err_bad_slot(ts, kind_name(it.kind), orig_id)
			goto error
		}
		if result.SlId == Py_slot_end {
			if flags&PySlot_OPTIONAL != 0 {
				PyErr_Format(ts, PyExc_SystemError,
					"invalid flags for Py_slot_end: 0x%x",
					uint32(flags))
				goto error
			}
			it.state.null = true
			continue
		}

		if result.SlId == Py_slot_subslots ||
			result.SlId == Py_tp_slots ||
			result.SlId == Py_mod_slots {
			if _PySlot_isNULL(result.SlValue) {
				slotiter_advance(it)
				continue
			}
			if (it.states[0].slot_struct_kind == _PySlot_KIND_MOD) &&
				(it.state.slot_struct_kind == _PySlot_KIND_SLOT) &&
				(result.SlFlags&PySlot_STATIC) == 0 {
				PyErr_Format(ts, PyExc_SystemError,
					"slots included from PyModuleDef must be static")
				goto error
			}
			it.recursion_level++
			if it.recursion_level >= _PySlot_MAX_NESTING {
				PyErr_Format(ts, PyExc_SystemError,
					"%s (slot %d): too many levels of nested slots",
					_PySlot_GetName(result.SlId), int(orig_id))
				goto error
			}
			it.state = &it.states[it.recursion_level]
			it.state.setAnySlot(result.SlValue)
			switch result.SlId {
			case Py_slot_subslots:
				it.state.slot_struct_kind = _PySlot_KIND_SLOT
			case Py_tp_slots:
				it.state.slot_struct_kind = _PySlot_KIND_TYPE
			case Py_mod_slots:
				it.state.slot_struct_kind = _PySlot_KIND_MOD
			}
			continue
		}

		if flags&PySlot_INTPTR != 0 {
			switch _PySlot_get_dtype(result.SlId) {
			case _PySlot_DTYPE_SIZE:
				result.SlValue = _PySlot_as_size(result.SlValue)
			case _PySlot_DTYPE_INT64:
				result.SlValue = int64(_PySlot_as_uint64(result.SlValue))
			case _PySlot_DTYPE_UINT64:
				result.SlValue = _PySlot_as_uint64(result.SlValue)
			case _PySlot_DTYPE_PTR,
				_PySlot_DTYPE_FUNC,
				_PySlot_DTYPE_VOID:
			}
		}

		slotiter_advance(it)
		if it.is_first_run && (slotiter_handle_first_run(ts, it) < 0) {
			goto error
		}
		return result.SlId != Py_slot_end
	}

error:
	it.current.SlId = Py_slot_invalid
	return true
}

/* Validate current slot, and do bookkeeping */

func slotiter_handle_first_run(ts *ThreadState, it *_PySlotIterator) int {
	id := it.current.SlId

	if _PySlot_get_must_be_static(id) {
		if (it.current.SlFlags&PySlot_STATIC) == 0 &&
			(it.state.slot_struct_kind == _PySlot_KIND_SLOT) {
			PyErr_Format(ts,
				PyExc_SystemError,
				"%s requires PySlot_STATIC",
				_PySlot_GetName(id))
			return -1
		}
	}

	null_handling := _PySlot_get_null_handling(id)
	if null_handling != _PySlot_PROBLEM_ALLOW {
		is_null := false
		switch _PySlot_get_dtype(id) {
		case _PySlot_DTYPE_PTR, _PySlot_DTYPE_FUNC:
			is_null = _PySlot_isNULL(it.current.SlValue)
		}
		if is_null {
			if null_handling == _PySlot_PROBLEM_REJECT {
				PyErr_Format(ts, PyExc_SystemError,
					"NULL not allowed for slot %s",
					_PySlot_GetName(id))
				return -1
			}
			if it.states[0].slot_struct_kind == _PySlot_KIND_SLOT {
				if PyErr_WarnFormat(ts,
					PyExc_DeprecationWarning,
					1,
					"NULL value in slot %s is deprecated",
					_PySlot_GetName(id)) < 0 {
					return -1
				}
			}
		}
	}

	duplicate_handling := _PySlot_get_duplicate_handling(id)
	if duplicate_handling != _PySlot_PROBLEM_ALLOW {
		if _PySlotIterator_SawSlot(it, int(id)) {
			space := ""
			if it.name != "" {
				space = " "
			}
			if duplicate_handling == _PySlot_PROBLEM_REJECT {
				PyErr_Format(ts,
					PyExc_SystemError,
					"%s%s%s has multiple %s (%d) slots",
					kind_name(it.kind),
					space,
					it.name,
					_PySlot_GetName(id),
					int(it.current.SlId))
				return -1
			}
			if it.states[0].slot_struct_kind == _PySlot_KIND_SLOT {
				if PyErr_WarnFormat(ts,
					PyExc_DeprecationWarning,
					0,
					"%s%s%s has multiple %s (%d) slots. This is deprecated.",
					kind_name(it.kind),
					space,
					it.name,
					_PySlot_GetName(id),
					int(it.current.SlId)) < 0 {
					return -1
				}
			}
		}
	}
	it.seen[id] = true
	return 0
}
