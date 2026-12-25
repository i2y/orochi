//go:build testcapi

// Translates the parts of Objects/typeobject.c of CPython 3.15.3 that make a
// heap type from a description (PyType_FromMetaclass, PyType_FromSpec and its
// variants, PyType_FromSlots), and the functions that extension modules call
// on such a type: PyType_GetSlot, PyType_GetModule, PyType_GetModuleState,
// PyType_GetModuleByToken, PyType_GetBaseByToken,
// PyObject_GetTypeData, PyType_GetTypeDataSize and PyObject_GetItemData; with
// _PySlot_type_getslot and _PySlot_heaptype_apply_field_slot of
// Include/internal/pycore_slots_generated.h.
//
// # The instances
//
// C describes an instance by a size, tp_basicsize, and by offsets into it. An
// instance of orochi is a Go struct, whose layout (layout in typeobject.go)
// the type keeps. A type gets its layout in one of three ways:
//
//  1. PyType_SlotSpec.Layout gives it: layoutOf[T], or layoutOfWeak[T], of the Go
//     struct T, which starts with Object, and stands for the C struct. The
//     functions of the module cast the instance to T. Its members are
//     PyMember_Field, or a PyMemberDef with its own Get and Set. Basicsize is
//     sizeof of the C struct. This is the way for most types: the fields may be
//     anything.
//  2. Without a Layout, and with a basicsize that differs from the base's, or
//     an itemsize, the instances have memory of their own, tp_basicsize bytes:
//     instTypeData, which PyObject_GetTypeData and typeDataAt read and
//     write at the offsets of C, and members (PyMember_Def) with a type and an
//     offset, relative or not, as in C. The memory holds numbers and chars; an
//     object, or a string, is not in the bytes but in a table by its offset,
//     so that Go's collector sees it.
//  3. With neither, the instances are those of the base.
//
// The memory belongs to the instances of classes derived from the type too.
//
// The dict at tp_dictoffset and the weak references at tp_weaklistoffset
// (__dictoffset__, __weaklistoffset__, or the MANAGED flags) are those of
// the instances of classes (instExt), unless the Layout of the type has
// its own (layoutOf[T](offset), layoutOfWeak); a member of type
// _Py_T_OBJECT at the same offset gives them.
//
// # What cannot be represented
//
//   - The object header is not in the memory: the bytes below the
//     basicsize of the built-in base read as zeros, and the fields of a
//     built-in base are not there.
//   - The functions of Py_tp_dealloc, Py_tp_free, Py_tp_alloc, Py_tp_del,
//     Py_tp_is_gc, Py_tp_traverse and Py_tp_clear are kept, PyType_GetSlot
//     returns them, and nothing calls them: Go's collector allocates, scans and
//     frees. A type without one does not inherit its base's, and
//     PyType_GetSlot gives nil where C gives subtype_dealloc,
//     PyType_GenericAlloc and the like. What a dealloc does beyond freeing
//     must be a Py_tp_finalize, whose function must be registered
//     (testtype_finalizer).
//   - tp_alloc with a number of items is typeAlloc, and the items are
//     Values (PyObject_GetItemData returns a slice). PyVarObject's ob_size is
//     the length of the slice; Py_SIZE does not know it.
//   - tp_vectorcall_offset: the type keeps it, and calls do not use it. A
//     type with Py_TPFLAGS_HAVE_VECTORCALL gives Py_tp_call the function that
//     calls the vectorcall function of the instance.
//   - Py_tp_getattr and Py_tp_setattr are called through tp_getattro and
//     tp_setattro.
//   - Reference counts, the free-threaded build's unique id, and the copies of
//     the name and of the docstring: Go strings do not change.
//   - A type whose instances would take more than typeDataMax bytes raises
//     MemoryError when it is made, where C raises it for an instance.
//
// The value of a slot is a Go function with the parameters of the field's type
// in object_h.go (named or not), the thread state first; Py_tp_call takes
// also a function of a tuple and a dict, as C's ternaryfunc. The value of
// Py_tp_base is a *TypeObject or an object, that of Py_tp_members a
// []PyMemberDef, of Py_tp_methods a []PyMethodDef, of Py_tp_getset a
// []PyGetSetDef, of Py_tp_doc a string.
//
// A void pointer that is only compared, or shown to Python as an int, such as
// a token, is any: a Go pointer, function or slice, or a uintptr, its address
// (PyLong_AsVoidPtr). voidPtr gives the address of each. Two tokens are the
// same when their addresses are.

package vm

import (
	"reflect"
	"runtime"
	"strings"
	"unsafe"
)

// PyType_SlotSpec is C's PyType_Spec, the description of a type by an array
// of slots. orochi: the PyType_Spec and the PyType_FromModuleAndSpec of
// typefromspec.go, with which orochi's own modules make their heap types,
// have a Go function for the slots, and none of the checks that the test
// modules are there to test.
type PyType_SlotSpec struct {
	Name      string // "" is NULL
	Basicsize int
	Itemsize  int
	Flags     uint64
	Slots     []PyType_Slot /* terminated by slot==0, or by its end. */

	// Layout is the layout of the instances (see the top of the file), or
	// nil.
	Layout *layout
}

// Py_TP_USE_SPEC, the value of the slot Py_tp_token, makes the spec the token.
var Py_TP_USE_SPEC any = nil

// typeTestcapi are the fields of a type that the test modules use.
type typeTestcapi struct {
	// tpSlots are the slots that orochi's types do not have, by slot ID.
	tpSlots            map[uint16]any
	tpVectorcallOffset int
	// htToken is the token (ht_token).
	htToken any
}

// instExtTestcapi is the field of instExt for the types of the test
// modules.
type instExtTestcapi struct{ data *instTypeData }

// instTypeData is the memory of an instance whose type has no Go struct.
type instTypeData struct {
	mem     []uint64         // tp_basicsize bytes, and at least two words more
	objects map[int]*Value   // the PyObject * at an offset
	strings map[int]*cstring // the char * at an offset
	items   []Value          // the items at the end
}

// typeDataMax is the most bytes of an instance.
const typeDataMax = 1 << 28

// ALIGNOF_MAX_ALIGN_T is the alignment of C's max_align_t: 8 on darwin/arm64,
// and 16 where long double has 16 bytes.
var ALIGNOF_MAX_ALIGN_T = func() int {
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		return 8
	}
	return 16
}()

/* Align up to the alignment of max_align_t */

func _align_up(size int) int {
	return (size + ALIGNOF_MAX_ALIGN_T - 1) &^ (ALIGNOF_MAX_ALIGN_T - 1)
}

/* ----- void pointers */

// voidPtr returns the address that the void pointer p holds.
func voidPtr(p any) uintptr {
	switch p := p.(type) {
	case nil:
		return 0
	case uintptr:
		return p
	case Value:
		return uintptr(unsafe.Pointer(p.O))
	case string:
		return uintptr(unsafe.Pointer(unsafe.StringData(p)))
	}
	switch v := reflect.ValueOf(p); v.Kind() {
	case reflect.Pointer, reflect.Func, reflect.Slice, reflect.UnsafePointer, reflect.Map:
		return v.Pointer()
	}
	panic("orochi: voidPtr: not a pointer")
}

// PyLong_FromVoidPtr returns the int of the address p.
func PyLong_FromVoidPtr(p any) Value { return PyLong_FromUnsignedLong(uint64(voidPtr(p))) }

// PyLong_AsVoidPtr returns the address that the int vv is, or 0 with an
// exception.
func PyLong_AsVoidPtr(ts *ThreadState, vv Value) uintptr {
	var x uint64
	if PyLong_Check(vv) && _PyLong_IsNegative(vv) {
		x = uint64(PyLong_AsLongLong(ts, vv))
	} else {
		x = PyLong_AsUnsignedLongLong(ts, vv)
	}
	if x == 1<<64-1 && PyErr_Occurred(ts) != nil {
		return 0
	}
	return uintptr(x)
}

/* ----- the memory of the instances */

// typeDataOf returns the memory of obj, or nil when it has none.
func typeDataOf(obj Value) *instTypeData {
	l := Py_TYPE(obj).layout
	if l == nil || l.extOffset == 0 || obj.isSmallInt() || obj.isInlineFloat() {
		return nil
	}
	return instExtOf(obj, l).data
}

// newInstTypeData returns the memory of an instance of basicsize bytes,
// aligned as C's allocator aligns an instance.
func newInstTypeData(basicsize int) *instTypeData {
	mem := make([]uint64, basicsize/8+3)
	if uintptr(unsafe.Pointer(&mem[0]))&uintptr(ALIGNOF_MAX_ALIGN_T-1) != 0 {
		mem = mem[1:]
	}
	return &instTypeData{mem: mem}
}

// typeDataAt returns the address of the size bytes at offset of the memory
// of obj, or nil when they are not in it.
func typeDataAt(obj Value, offset, size int) unsafe.Pointer {
	d := typeDataOf(obj)
	if d == nil || offset < 0 || size < 0 || offset+size > len(d.mem)*8 {
		return nil
	}
	return unsafe.Add(unsafe.Pointer(&d.mem[0]), offset)
}

// typeDataObject returns the address of the PyObject * at offset of the
// memory of obj, or nil when obj has none.
func typeDataObject(obj Value, offset int) *Value {
	d := typeDataOf(obj)
	if d == nil {
		return nil
	}
	p := d.objects[offset]
	if p == nil {
		p = new(Value)
		if d.objects == nil {
			d.objects = map[int]*Value{}
		}
		d.objects[offset] = p
	}
	return p
}

// typeDataString is typeDataObject for a char *.
func typeDataString(obj Value, offset int) *cstring {
	d := typeDataOf(obj)
	if d == nil {
		return nil
	}
	p := d.strings[offset]
	if p == nil {
		p = new(cstring)
		if d.strings == nil {
			d.strings = map[int]*cstring{}
		}
		d.strings[offset] = p
	}
	return p
}

// typeAlloc is tp->tp_alloc(tp, nitems): a new instance with room for nitems
// items.
func typeAlloc(ts *ThreadState, tp *TypeObject, nitems int) Value {
	if nitems < 0 || tp.TpItemsize > 0 && nitems > typeDataMax/tp.TpItemsize {
		return PyErr_NoMemory(ts)
	}
	obj := PyType_GenericAlloc(ts, tp, nitems)
	if d := typeDataOf(obj); d != nil && nitems > 0 {
		d.items = make([]Value, nitems)
	}
	return obj
}

// typeDataLayout returns the layout of the instances of a type made from l,
// the layout of its base or the one of its spec: with memory of basicsize
// bytes when mem is set, and with a dict and weak references when need_dict
// and need_weak are set and l has none.
func typeDataLayout(l *layout, basicsize int, mem, need_dict, need_weak bool) *layout {
	need_dict = need_dict && l.dictOffset == 0
	need_weak = need_weak && l.weaklistOffset == 0
	if !mem && !need_dict && !need_weak {
		return l
	}
	n := *l
	if l.extOffset == 0 {
		n = *l.extended
		n.dictOffset = l.dictOffset
		n.weaklistOffset = l.weaklistOffset
	}
	n.extended = nil
	if need_dict {
		n.dictOffset = n.extOffset + unsafe.Offsetof(instExt{}.dict)
	}
	if need_weak {
		n.weaklistOffset = n.extOffset + unsafe.Offsetof(instExt{}.weaklist)
	}
	if mem {
		newObject, extOffset := n.newObject, n.extOffset
		n.newObject = func() *Object {
			o := newObject()
			ext := (*instExt)(unsafe.Add(unsafe.Pointer(o), extOffset))
			ext.data = newInstTypeData(basicsize)
			return o
		}
	}
	return &n
}

// typeDictWord returns the offset in the memory of an instance of tp of its
// dict, or 0 when it is not there.
func typeDictWord(tp *TypeObject) int {
	if tp.TpFlags&Py_TPFLAGS_MANAGED_DICT != 0 {
		return 0
	}
	if tp.TpDictoffset < 0 {
		return tp.TpDictoffset + tp.TpBasicsize
	}
	return tp.TpDictoffset
}

// typeDataMember gives the member memb, whose offset is one in the memory of
// the instances, its Get and Set.
func typeDataMember(memb *PyMemberDef) {
	if memb.Get != nil {
		return // a member of a Go struct
	}
	name, type_, offset := memb.Name, memb.Type, memb.Offset
	if (type_ == _Py_T_OBJECT || type_ == Py_T_OBJECT_EX) && offset > 0 {
		// The dict and the weak references are those of the layout.
		// orochi: the member shows the dict that Python code would see.
		memb.Get = func(ts *ThreadState, obj Value) Value {
			switch offset {
			case typeDictWord(Py_TYPE(obj)):
				if dictptr := _PyObject_GetDictPtr(obj); *dictptr == nil {
					if ext, ok := instanceShapeStorage(obj); !ok || len(ext.shapeValues) == 0 {
						return member_get_one(ts, obj, name, type_, unsafe.Pointer(new(Value)))
					}
				}
				return PyObject_GenericGetDict(ts, obj, nil)
			case Py_TYPE(obj).TpWeaklistoffset:
				v := weakrefListHead(ts, obj)
				return member_get_one(ts, obj, name, type_, unsafe.Pointer(&v))
			}
			p := typeDataObject(obj, offset)
			if p == nil {
				return typeDataMissing(ts, name)
			}
			return member_get_one(ts, obj, name, type_, unsafe.Pointer(p))
		}
		memb.Set = func(ts *ThreadState, obj, v Value) int {
			switch offset {
			case typeDictWord(Py_TYPE(obj)):
				return PyObject_GenericSetDict(ts, obj, v, nil)
			case Py_TYPE(obj).TpWeaklistoffset:
				PyErr_SetString(ts, PyExc_AttributeError, "readonly attribute")
				return -1
			}
			p := typeDataObject(obj, offset)
			if p == nil {
				typeDataMissing(ts, name)
				return -1
			}
			return member_set_one(ts, name, type_, unsafe.Pointer(p), v)
		}
		return
	}
	addr := func(ts *ThreadState, obj Value) unsafe.Pointer {
		var p unsafe.Pointer
		if type_ == Py_T_STRING {
			p = unsafe.Pointer(typeDataString(obj, offset))
		} else {
			p = typeDataAt(obj, offset, 8)
		}
		if p == nil {
			typeDataMissing(ts, name)
		}
		return p
	}
	memb.Get = func(ts *ThreadState, obj Value) Value {
		p := addr(ts, obj)
		if p == nil {
			return NULL
		}
		return member_get_one(ts, obj, name, type_, p)
	}
	memb.Set = func(ts *ThreadState, obj, v Value) int {
		p := addr(ts, obj)
		if p == nil {
			return -1
		}
		return member_set_one(ts, name, type_, p, v)
	}
}

// typeDataMissing raises the error of a member of an instance that does not
// have the memory for it. orochi: C reads and writes outside the instance.
func typeDataMissing(ts *ThreadState, name string) Value {
	return PyErr_Format(ts, PyExc_SystemError, "member %s is not in the memory of its object", name)
}

// testtype_finalizer registers f, the Py_tp_finalize of a type of a test
// module: only the objects whose tp_finalize is known get a finalizer
// (finalize.go). The Go file of a module calls it from an init function.
func testtype_finalizer(f destructor) { finalizerKinds[funcPtr(f)] = finOther }

/* ----- the slots of a type */

// typeSlotField returns a pointer to the field of tp of the slot slot_id, or
// nil when tp has none.
func typeSlotField(tp *TypeObject, slot_id uint16) any {
	switch slot_id {
	case Py_mp_subscript:
		return &tp.MpSubscript
	case Py_nb_absolute:
		return &tp.NbAbsolute
	case Py_nb_add:
		return &tp.NbAdd
	case Py_nb_and:
		return &tp.NbAnd
	case Py_nb_bool:
		return &tp.NbBool
	case Py_nb_divmod:
		return &tp.NbDivmod
	case Py_nb_float:
		return &tp.NbFloat
	case Py_nb_floor_divide:
		return &tp.NbFloorDivide
	case Py_nb_index:
		return &tp.NbIndex
	case Py_nb_inplace_add:
		return &tp.NbInplaceAdd
	case Py_nb_inplace_and:
		return &tp.NbInplaceAnd
	case Py_nb_inplace_floor_divide:
		return &tp.NbInplaceFloorDivide
	case Py_nb_inplace_lshift:
		return &tp.NbInplaceLshift
	case Py_nb_inplace_multiply:
		return &tp.NbInplaceMultiply
	case Py_nb_inplace_or:
		return &tp.NbInplaceOr
	case Py_nb_inplace_power:
		return &tp.NbInplacePower
	case Py_nb_inplace_remainder:
		return &tp.NbInplaceRemainder
	case Py_nb_inplace_rshift:
		return &tp.NbInplaceRshift
	case Py_nb_inplace_subtract:
		return &tp.NbInplaceSubtract
	case Py_nb_inplace_true_divide:
		return &tp.NbInplaceTrueDivide
	case Py_nb_inplace_xor:
		return &tp.NbInplaceXor
	case Py_nb_int:
		return &tp.NbInt
	case Py_nb_invert:
		return &tp.NbInvert
	case Py_nb_lshift:
		return &tp.NbLshift
	case Py_nb_multiply:
		return &tp.NbMultiply
	case Py_nb_negative:
		return &tp.NbNegative
	case Py_nb_or:
		return &tp.NbOr
	case Py_nb_positive:
		return &tp.NbPositive
	case Py_nb_power:
		return &tp.NbPower
	case Py_nb_remainder:
		return &tp.NbRemainder
	case Py_nb_rshift:
		return &tp.NbRshift
	case Py_nb_subtract:
		return &tp.NbSubtract
	case Py_nb_true_divide:
		return &tp.NbTrueDivide
	case Py_nb_xor:
		return &tp.NbXor
	case Py_sq_ass_item:
		return &tp.SqAssItem
	case Py_sq_concat:
		return &tp.SqConcat
	case Py_sq_contains:
		return &tp.SqContains
	case Py_sq_inplace_concat:
		return &tp.SqInplaceConcat
	case Py_sq_inplace_repeat:
		return &tp.SqInplaceRepeat
	case Py_sq_item:
		return &tp.SqItem
	case Py_sq_length:
		return &tp.SqLength
	case Py_sq_repeat:
		return &tp.SqRepeat
	case Py_tp_base:
		return &tp.TpBase
	case Py_tp_bases:
		return &tp.TpBases
	case Py_tp_call:
		return &tp.TpCall
	case Py_tp_descr_get:
		return &tp.TpDescrGet
	case Py_tp_descr_set:
		return &tp.TpDescrSet
	case Py_tp_doc:
		return &tp.TpDoc
	case Py_tp_getattro:
		return &tp.TpGetattro
	case Py_tp_hash:
		return &tp.TpHash
	case Py_tp_init:
		return &tp.TpInit
	case Py_tp_iter:
		return &tp.TpIter
	case Py_tp_iternext:
		return &tp.TpIternext
	case Py_tp_methods:
		return &tp.TpMethods
	case Py_tp_new:
		return &tp.TpNew
	case Py_tp_repr:
		return &tp.TpRepr
	case Py_tp_richcompare:
		return &tp.TpRichcompare
	case Py_tp_setattro:
		return &tp.TpSetattro
	case Py_tp_str:
		return &tp.TpStr
	case Py_tp_members:
		return &tp.TpMembers
	case Py_tp_getset:
		return &tp.TpGetset
	case Py_nb_matrix_multiply:
		return &tp.NbMatrixMultiply
	case Py_nb_inplace_matrix_multiply:
		return &tp.NbInplaceMatrixMultiply
	case Py_am_await:
		return &tp.AmAwait
	case Py_am_aiter:
		return &tp.AmAiter
	case Py_am_anext:
		return &tp.AmAnext
	case Py_tp_finalize:
		return &tp.TpFinalize
	case Py_am_send:
		return &tp.AmSend
	case Py_tp_vectorcall:
		return &tp.TpVectorcall
	case Py_bf_getbuffer:
		return &tp.BfGetbuffer
	case Py_bf_releasebuffer:
		return &tp.BfReleasebuffer
	case Py_mp_ass_subscript:
		return &tp.MpAssSubscript
	case Py_mp_length:
		return &tp.MpLength
	}
	return nil
}

// _PySlot_type_getslot returns the slot slot_id of tp, or nil when it is not
// set.
func _PySlot_type_getslot(tp *TypeObject, slot_id uint16) any {
	if slot_id == Py_tp_token {
		if tp.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
			return nil
		}
		return tp.htToken
	}
	if p := typeSlotField(tp, slot_id); p != nil {
		v := reflect.ValueOf(p).Elem()
		if v.IsZero() {
			return nil
		}
		return v.Interface()
	}
	return tp.tpSlots[slot_id]
}

// _PySlot_heaptype_apply_field_slot sets the field of the slot slot of tp.
func _PySlot_heaptype_apply_field_slot(tp *TypeObject, slot PySlot) {
	value := slot.SlValue
	is_null := _PySlot_isNULL(value)
	tp.OwnSlots() // the field can be one of them
	if p := typeSlotField(tp, slot.SlId); p != nil {
		field := reflect.ValueOf(p).Elem()
		if is_null {
			field.SetZero()
			return
		}
		if call, ok := value.(func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value); ok && slot.SlId == Py_tp_call {
			value = func(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
				return callTupleDict(ts, call, self, args, kwnames)
			}
		}
		v := reflect.ValueOf(value)
		if !v.CanConvert(field.Type()) {
			panic("orochi: the value of the slot " + _PySlot_GetName(slot.SlId) + " of " + tp.TpName +
				" is a " + v.Type().String() + ", not a " + field.Type().String())
		}
		field.Set(v.Convert(field.Type()))
		return
	}
	switch slot.SlId {
	case Py_tp_getattr, Py_tp_setattr, Py_tp_alloc, Py_tp_clear, Py_tp_dealloc, Py_tp_del, Py_tp_free, Py_tp_is_gc, Py_tp_traverse:
		if tp.tpSlots == nil {
			tp.tpSlots = map[uint16]any{}
		}
		if is_null {
			delete(tp.tpSlots, slot.SlId)
		} else {
			tp.tpSlots[slot.SlId] = value
		}
	}
}

// (The types of Py_tp_getattr and Py_tp_setattr.)
type (
	getattrfunc = func(ts *ThreadState, o Value, name string) Value
	setattrfunc = func(ts *ThreadState, o Value, name string, v Value) int
)

// typeSlotsGetattr sets tp_getattro and tp_setattro of tp, which have no
// value, to functions that call its tp_getattr and tp_setattr, as
// PyObject_GetAttr and PyObject_SetAttr do. It returns the special methods
// whose slot wrappers the dict of tp must not get: C has none for these slots.
func typeSlotsGetattr(tp *TypeObject) []string {
	var names []string
	if get, ok := tp.tpSlots[Py_tp_getattr].(getattrfunc); ok && tp.TpGetattro == nil {
		tp.TpGetattro = func(ts *ThreadState, o Value, name *StrObject) Value {
			s, ok := module_AsUTF8(ts, name.value())
			if !ok {
				return NULL
			}
			return get(ts, o, s)
		}
		names = append(names, "__getattribute__")
	}
	if set, ok := tp.tpSlots[Py_tp_setattr].(setattrfunc); ok && tp.TpSetattro == nil {
		tp.TpSetattro = func(ts *ThreadState, o Value, name *StrObject, v Value) int {
			s, ok := module_AsUTF8(ts, name.value())
			if !ok {
				return -1
			}
			return set(ts, o, s, v)
		}
		names = append(names, "__setattr__", "__delattr__")
	}
	return names
}

/* ----- types from slots */

func check_basicsize_includes_size_and_offsets(ts *ThreadState, typ *TypeObject) bool {
	if typ.tpSlots[Py_tp_alloc] != nil {
		// Custom allocators can ignore tp_basicsize
		return true
	}
	max := typ.TpBasicsize

	if typ.TpBase != nil && typ.TpBase.TpBasicsize > typ.TpBasicsize {
		PyErr_Format(ts, PyExc_TypeError,
			"tp_basicsize for type '%s' (%zd) is too small for base '%s' (%zd)",
			typ.TpName, typ.TpBasicsize,
			typ.TpBase.TpName, typ.TpBase.TpBasicsize)
		return false
	}
	if typ.TpWeaklistoffset+pointerSize > max {
		PyErr_Format(ts, PyExc_TypeError,
			"weaklist offset %zd is out of bounds for type '%s' (tp_basicsize = %zd)",
			typ.TpWeaklistoffset,
			typ.TpName, typ.TpBasicsize)
		return false
	}
	if typ.TpDictoffset+pointerSize > max {
		PyErr_Format(ts, PyExc_TypeError,
			"dict offset %zd is out of bounds for type '%s' (tp_basicsize = %zd)",
			typ.TpDictoffset,
			typ.TpName, typ.TpBasicsize)
		return false
	}
	if typ.tpVectorcallOffset+pointerSize > max {
		PyErr_Format(ts, PyExc_TypeError,
			"vectorcall offset %zd is out of bounds for type '%s' (tp_basicsize = %zd)",
			typ.tpVectorcallOffset,
			typ.TpName, typ.TpBasicsize)
		return false
	}
	return true
}

func check_immutable_bases(ts *ThreadState, type_name string, bases *TupleObject, skip_first bool) int {
	items := bases.ObItem
	if skip_first {
		// When testing the MRO, skip the type itself
		items = items[1:]
	}
	for _, item := range items {
		// orochi: C casts an item that is not a type.
		if !PyType_Check(item) || !_PyType_HasFeature(asType(item), Py_TPFLAGS_IMMUTABLETYPE) {
			PyErr_Format(ts,
				PyExc_TypeError,
				"Creating immutable type %s from mutable base %N",
				type_name, item)
			return -1
		}
	}
	return 0
}

/* Set *dest to the offset specified by a special "__*offset__" member.
 * Return 0 on success, -1 on failure.
 */
func special_offset_from_member(ts *ThreadState,
	memb *PyMemberDef, /* may be NULL */
	type_data_offset int,
	dest *int) int {
	if memb == nil {
		*dest = 0
		return 0
	}
	if memb.Type != Py_T_PYSSIZET {
		PyErr_Format(ts,
			PyExc_SystemError,
			"type of %s must be Py_T_PYSSIZET",
			memb.Name)
		return -1
	}
	if memb.Flags == Py_READONLY {
		*dest = memb.Offset
		return 0
	} else if memb.Flags == (Py_READONLY | Py_RELATIVE_OFFSET) {
		*dest = memb.Offset + type_data_offset
		return 0
	}
	PyErr_Format(ts,
		PyExc_SystemError,
		"flags for %s must be Py_READONLY or (Py_READONLY | Py_RELATIVE_OFFSET)",
		memb.Name)
	return -1
}

// slotObject returns the object that a slot holds: an object or a type.
func slotObject(v any) Value {
	switch v := v.(type) {
	case nil:
		return NULL
	case Value:
		return v
	case *TypeObject:
		if v == nil {
			return NULL
		}
		return typeValue(v)
	}
	panic("orochi: the value of a slot is not an object")
}

// type_ready_checks are the checks of type_ready of C that concern a type
// made by an extension module, on typ, which is not ready yet, and base.
// orochi: C makes them while it readies the type (type_ready_preheader,
// type_ready_post_checks); the types of the runtime always pass them.
func type_ready_checks(ts *ThreadState, typ, base *TypeObject) int {
	// inherit_special
	flags := typ.TpFlags
	traverse := typ.tpSlots[Py_tp_traverse] != nil
	if flags&Py_TPFLAGS_HAVE_GC == 0 && base.TpFlags&Py_TPFLAGS_HAVE_GC != 0 &&
		!traverse && typ.tpSlots[Py_tp_clear] == nil {
		flags |= Py_TPFLAGS_HAVE_GC
		traverse = true
	}
	flags |= base.TpFlags & Py_TPFLAGS_PREHEADER

	// type_ready_preheader
	if flags&Py_TPFLAGS_MANAGED_DICT != 0 {
		if typ.TpDictoffset > 0 || typ.TpDictoffset < -1 {
			PyErr_Format(ts, PyExc_TypeError,
				"type %s has the Py_TPFLAGS_MANAGED_DICT flag "+
					"but tp_dictoffset is set",
				typ.TpName)
			return -1
		}
		if flags&Py_TPFLAGS_HAVE_GC == 0 {
			PyErr_Format(ts, PyExc_SystemError,
				"type %s has the Py_TPFLAGS_MANAGED_DICT flag "+
					"but not Py_TPFLAGS_HAVE_GC flag",
				typ.TpName)
			return -1
		}
	}
	if flags&Py_TPFLAGS_MANAGED_WEAKREF != 0 {
		if typ.TpWeaklistoffset != 0 &&
			typ.TpWeaklistoffset != MANAGED_WEAKREF_OFFSET {
			PyErr_Format(ts, PyExc_TypeError,
				"type %s has the Py_TPFLAGS_MANAGED_WEAKREF flag "+
					"but tp_weaklistoffset is set",
				typ.TpName)
			return -1
		}
		if flags&Py_TPFLAGS_HAVE_GC == 0 {
			PyErr_Format(ts, PyExc_SystemError,
				"type %s has the Py_TPFLAGS_MANAGED_WEAKREF flag "+
					"but not Py_TPFLAGS_HAVE_GC flag",
				typ.TpName)
			return -1
		}
	}

	// type_ready_post_checks
	// bpo-44263: tp_traverse is required if Py_TPFLAGS_HAVE_GC is set.
	// Note: tp_clear is optional.
	if flags&Py_TPFLAGS_HAVE_GC != 0 && !traverse {
		PyErr_Format(ts, PyExc_SystemError,
			"type %s has the Py_TPFLAGS_HAVE_GC flag "+
				"but has no traverse function",
			typ.TpName)
		return -1
	}
	if flags&Py_TPFLAGS_MANAGED_DICT == 0 && typ.TpDictoffset < pointerSize*2 {
		if typ.TpDictoffset+typ.TpBasicsize <= 0 {
			PyErr_Format(ts, PyExc_SystemError,
				"type %s has a tp_dictoffset that is too small",
				typ.TpName)
			return -1
		}
	}
	return 0
}

func type_from_slots_or_spec(ts *ThreadState,
	slots []PySlot, spec *PyType_SlotSpec,
	metaclass *TypeObject, module, bases_in Value) Value {
	/* First pass of slots */

	var tp_doc string
	nmembers := 0
	var weaklistoffset_member, dictoffset_member, vectorcalloffset_member *PyMemberDef
	basicsize := 0
	extra_basicsize := 0
	itemsize := 0
	var flags uint64
	var token any
	var spec_layout *layout

	have_relative_members := false
	max_relative_offset := 0

	bases_slot := NULL

	var it _PySlotIterator

	if spec != nil {
		if spec.Basicsize > 0 {
			basicsize = spec.Basicsize
		}
		if spec.Basicsize < 0 {
			extra_basicsize = -spec.Basicsize
		}
		itemsize = spec.Itemsize
		flags = spec.Flags
		spec_layout = spec.Layout
		_PySlotIterator_InitLegacy(&it, spec.Slots, _PySlot_KIND_TYPE)
		it.name = spec.Name
	} else {
		_PySlotIterator_Init(&it, slots, _PySlot_KIND_TYPE)
	}

	for _PySlotIterator_Next(ts, &it) {
		value := it.current.SlValue
		switch it.current.SlId {
		case Py_tp_name, Py_tp_metaclass, Py_tp_module, Py_tp_basicsize,
			Py_tp_extra_basicsize, Py_tp_itemsize, Py_tp_flags:
			// NO_SPEC
			if spec != nil {
				PyErr_Format(ts,
					PyExc_SystemError,
					"%s must not be used with PyType_Spec",
					_PySlot_GetName(it.current.SlId))
				return NULL
			}
		}
		switch it.current.SlId {
		case Py_slot_invalid:
			return NULL
		case Py_tp_name:
			it.name = value.(string)
		case Py_tp_metaclass:
			metaclass = asType(slotObject(value))
		case Py_tp_module:
			module = slotObject(value)
		case Py_tp_bases:
			bases_slot = slotObject(value)
		case Py_tp_base:
			if !_PySlotIterator_SawSlot(&it, Py_tp_bases) {
				bases_slot = slotObject(value)
			}
		case Py_tp_basicsize:
			basicsize = _PySlot_as_size(value)
			if basicsize <= 0 {
				PyErr_SetString(ts,
					PyExc_SystemError,
					"Py_tp_basicsize must be positive")
				return NULL
			}
		case Py_tp_extra_basicsize:
			extra_basicsize = _PySlot_as_size(value)
			if extra_basicsize <= 0 {
				PyErr_SetString(ts,
					PyExc_SystemError,
					"Py_tp_extra_basicsize must be positive")
				return NULL
			}
		case Py_tp_itemsize:
			itemsize = _PySlot_as_size(value)
			if itemsize <= 0 {
				PyErr_SetString(ts,
					PyExc_SystemError,
					"Py_tp_itemsize must be positive")
				return NULL
			}
		case Py_tp_flags:
			flags = _PySlot_as_uint64(value) & (1<<32 - 1)
		case Py_tp_members:
			members, _ := value.([]PyMemberDef)
			for i := range members {
				memb := &members[i]
				if memb.Name == "" {
					break
				}
				nmembers++
				if memb.Flags&Py_RELATIVE_OFFSET != 0 {
					if memb.Offset < 0 {
						PyErr_SetString(ts,
							PyExc_SystemError,
							"Member offset must not be negative")
						return NULL
					}
					have_relative_members = true
					max_relative_offset = max(max_relative_offset, memb.Offset)
				}
				switch memb.Name {
				case "__weaklistoffset__":
					weaklistoffset_member = memb
				case "__dictoffset__":
					dictoffset_member = memb
				case "__vectorcalloffset__":
					vectorcalloffset_member = memb
				}
			}
		case Py_tp_token:
			token = value
			if voidPtr(token) == 0 { // Py_TP_USE_SPEC
				if spec == nil {
					PyErr_SetString(ts,
						PyExc_SystemError,
						"Py_tp_token: Py_TP_USE_SPEC (NULL) can only be "+
							"used with PyType_Spec")
					return NULL
				}
				token = spec
			}
		case Py_tp_doc:
			tp_doc, _ = value.(string)
		}
	}

	/* Required slots & bad combinations */

	if it.name == "" {
		if spec != nil {
			PyErr_SetString(ts, PyExc_SystemError,
				"Type spec does not define the name field.")
		} else {
			PyErr_SetString(ts, PyExc_SystemError,
				"Py_tp_name slot is required.")
		}
		return NULL
	}

	if _PySlotIterator_SawSlot(&it, Py_tp_basicsize) &&
		_PySlotIterator_SawSlot(&it, Py_tp_extra_basicsize) {
		PyErr_Format(ts,
			PyExc_SystemError,
			"type %s: Py_tp_basicsize and Py_tp_extra_basicsize are "+
				"mutually exclusive",
			it.name)
		return NULL
	}

	if have_relative_members {
		if extra_basicsize == 0 {
			PyErr_SetString(ts,
				PyExc_SystemError,
				"With Py_RELATIVE_OFFSET, basicsize must be extended")
			return NULL
		}
		if max_relative_offset >= extra_basicsize {
			PyErr_SetString(ts,
				PyExc_SystemError,
				"Member offset out of range (0..extra_basicsize)")
			return NULL
		}
	}

	/* Prepare the type name and qualname */

	dot := strings.LastIndexByte(it.name, '.')
	ht_name := asStr(PyUnicode_FromString(it.name[dot+1:]))

	/* Get a tuple of bases.
	 * (This is convoluted for backwards compatibility -- preserving priority
	 * of the various ways to specify bases)
	 */
	var bases *TupleObject
	if bases_in.IsNULL() {
		bases_in = bases_slot
	}
	if !bases_in.IsNULL() {
		if PyTuple_Check(bases_in) {
			bases = asTuple(bases_in)
		} else {
			bases = asTuple(PyTuple_Pack(bases_in))
		}
	} else {
		bases = asTuple(PyTuple_Pack(typeValue(&PyBaseObject_Type)))
	}

	/* If this is an immutable type, check if all bases are also immutable.
	 * (This isn't necessary for static types: those can't have heap bases,
	 * and only heap types can be mutable.)
	 */
	if flags&Py_TPFLAGS_IMMUTABLETYPE != 0 {
		if check_immutable_bases(ts, it.name, bases, false) < 0 {
			return NULL
		}
	}

	/* Calculate best base, and check that all bases are type objects */
	base := find_best_base(ts, bases)
	if base == nil {
		return NULL
	}

	/* Calculate the metaclass */

	if metaclass == nil {
		metaclass = &PyType_Type
	}
	metaclass = _PyType_CalculateMetaclass(ts, metaclass, bases)
	if metaclass == nil {
		return NULL
	}
	if !PyType_Check(typeValue(metaclass)) {
		PyErr_Format(ts, PyExc_TypeError,
			"Metaclass '%R' is not a subclass of 'type'.",
			typeValue(metaclass))
		return NULL
	}
	if metaclass.TpNew != nil && !isFunc(metaclass.TpNew, PyType_Type.TpNew) {
		PyErr_SetString(ts,
			PyExc_TypeError,
			"Metaclasses with custom tp_new are not supported.")
		return NULL
	}

	/* Calculate sizes */

	type_data_offset := basicsize
	if extra_basicsize != 0 {
		/* Extend */
		type_data_offset = _align_up(base.TpBasicsize)
		basicsize = type_data_offset + _align_up(extra_basicsize)

		/* Inheriting variable-sized types is limited */
		if base.TpItemsize != 0 &&
			(base.TpFlags|flags)&Py_TPFLAGS_ITEMS_AT_END == 0 {
			PyErr_SetString(ts,
				PyExc_SystemError,
				"Cannot extend variable-size class without Py_TPFLAGS_ITEMS_AT_END.")
			return NULL
		}
	}
	if basicsize == 0 {
		/* Inherit */
		basicsize = base.TpBasicsize
	}
	if basicsize > typeDataMax {
		return PyErr_NoMemory(ts)
	}

	/* Compute special offsets */

	var weaklistoffset, dictoffset, vectorcalloffset int
	if special_offset_from_member(ts, weaklistoffset_member, type_data_offset,
		&weaklistoffset) < 0 {
		return NULL
	}
	if special_offset_from_member(ts, dictoffset_member, type_data_offset,
		&dictoffset) < 0 {
		return NULL
	}
	if special_offset_from_member(ts, vectorcalloffset_member, type_data_offset,
		&vectorcalloffset) < 0 {
		return NULL
	}

	/* Allocate the new type */

	res := PyType_GenericAlloc(ts, metaclass, nmembers) // tp_alloc
	if res.IsNULL() {
		return NULL
	}
	typ := asType(res)
	typ.TpFlags = flags | Py_TPFLAGS_HEAPTYPE

	typ.HtModule = valueRefOf(module)

	/* Set slots we have prepared */

	typ.TpBase = base
	typ.TpBases = bases
	typ.TpDoc = tp_doc
	typ.HtQualname = ht_name
	typ.HtName = ht_name
	typ.TpName = it.name
	typ.htToken = token

	/* Copy the sizes */

	typ.TpBasicsize = basicsize
	typ.TpItemsize = itemsize

	// orochi: the layout of the instances (see the top of the file).
	mem := spec_layout == nil &&
		(basicsize != base.TpBasicsize || itemsize != 0 && itemsize != base.TpItemsize)
	base_layout := spec_layout
	if base_layout == nil {
		base_layout = base.layout
	}
	typ.layout = typeDataLayout(base_layout, basicsize, mem,
		dictoffset != 0 || flags&Py_TPFLAGS_MANAGED_DICT != 0,
		weaklistoffset != 0 || flags&Py_TPFLAGS_MANAGED_WEAKREF != 0)

	/* Second pass of slots: copy most of them into the type */

	if spec != nil {
		_PySlotIterator_Rewind(&it, spec.Slots)
	} else {
		_PySlotIterator_Rewind(&it, slots)
	}
	for _PySlotIterator_Next(ts, &it) {
		switch it.current.SlId {
		case Py_slot_invalid:
			return NULL
		case Py_tp_base,
			Py_tp_bases,
			Py_tp_doc:
			/* Processed above */
		case Py_tp_members:
			/* Move the slots to the heap type itself */
			members, _ := it.current.SlValue.([]PyMemberDef)
			members = members[:nmembers]
			typ.TpMembers = append([]PyMemberDef(nil), members...)
			for i := range typ.TpMembers {
				memb := &typ.TpMembers[i]
				if memb.Flags&Py_RELATIVE_OFFSET != 0 {
					memb.Flags &^= Py_RELATIVE_OFFSET
					memb.Offset += type_data_offset
				}
				typeDataMember(memb)
			}
		default:
			_PySlot_heaptype_apply_field_slot(typ, it.current)
		}
	}
	if typ.TpFinalize != nil && finalizerKindOf(typ) == finNone {
		panic("orochi: the Py_tp_finalize of " + typ.TpName + " is not registered (testtype_finalizer)")
	}
	no_wrappers := typeSlotsGetattr(typ)

	/* Set up offsets */

	typ.tpVectorcallOffset = vectorcalloffset
	typ.TpWeaklistoffset = weaklistoffset
	typ.TpDictoffset = dictoffset

	/* Ready the type (which includes inheritance).
	 *
	 * After this call we should generally only touch up what's
	 * accessible to Python code, like __dict__.
	 */
	if type_ready_checks(ts, typ, base) < 0 {
		return NULL
	}
	if PyType_Ready(ts, typ) < 0 {
		return NULL
	}

	if !check_basicsize_includes_size_and_offsets(ts, typ) {
		return NULL
	}

	dict := lookup_tp_dict(ts, typ).value()
	if tp_doc != "" {
		doc := PyUnicode_FromString(_PyType_DocWithoutSignature(typ.TpName, typ.TpDoc))
		if PyDict_SetItem(ts, dict, _Py_ID.__doc__.value(), doc) < 0 {
			return NULL
		}
	}

	if weaklistoffset != 0 {
		if PyDict_DelItemString(ts, dict, "__weaklistoffset__") < 0 {
			return NULL
		}
	}
	if dictoffset != 0 {
		if PyDict_DelItemString(ts, dict, "__dictoffset__") < 0 {
			return NULL
		}
	}
	for _, name := range no_wrappers {
		if PyDict_DelItemString(ts, dict, name) < 0 {
			return NULL
		}
	}

	/* Set type.__module__ */
	r := PyDict_Contains(ts, dict, _Py_ID.__module__.value())
	if r < 0 {
		return NULL
	}
	if r == 0 {
		if dot >= 0 {
			modname := PyUnicode_FromString(it.name[:dot])
			if PyDict_SetItem(ts, dict, _Py_ID.__module__.value(), modname) != 0 {
				return NULL
			}
		} else {
			if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
				"builtin type %.200s has no __module__ attribute",
				it.name) != 0 {
				return NULL
			}
		}
	}

	return res
}

// PyType_FromSlots returns a new heap type made from slots, or NULL.
func PyType_FromSlots(ts *ThreadState, slots []PySlot) Value {
	return type_from_slots_or_spec(ts, slots, nil, nil, NULL, NULL)
}

// PyType_FromMetaclass returns a new heap type made from spec, with the
// metaclass metaclass (nil for the one of the bases), the module module and
// the bases bases, a type or a tuple of types (NULL for none), or NULL.
func PyType_FromMetaclass(ts *ThreadState,
	metaclass *TypeObject, module Value,
	spec *PyType_SlotSpec, bases Value) Value {
	return type_from_slots_or_spec(ts, nil, spec, metaclass, module, bases)
}

// PyType_FromModuleAndSlotSpec is C's PyType_FromModuleAndSpec.
func PyType_FromModuleAndSlotSpec(ts *ThreadState, module Value, spec *PyType_SlotSpec, bases Value) Value {
	return type_from_slots_or_spec(ts, nil, spec, nil, module, bases)
}

func PyType_FromSpecWithBases(ts *ThreadState, spec *PyType_SlotSpec, bases Value) Value {
	return type_from_slots_or_spec(ts, nil, spec, nil, NULL, bases)
}

func PyType_FromSpec(ts *ThreadState, spec *PyType_SlotSpec) Value {
	return type_from_slots_or_spec(ts, nil, spec, nil, NULL, NULL)
}

// PyType_GetSlot returns the slot slot_in of typ, or nil: a function has the
// type of its field in object_h.go.
func PyType_GetSlot(typ *TypeObject, slot_in int) any {
	slot := _PySlot_resolve_type_slot(uint16(slot_in))
	return _PySlot_type_getslot(typ, slot)
}

// PyType_GetModule_DuringGC returns the module of typ, or NULL.
func PyType_GetModule_DuringGC(typ *TypeObject) Value {
	if !_PyType_HasFeature(typ, Py_TPFLAGS_HEAPTYPE) {
		return NULL
	}
	return typ.HtModule.value()
}

// PyType_GetModule returns the module of typ, or NULL with an exception.
func PyType_GetModule(ts *ThreadState, typ *TypeObject) Value {
	if !_PyType_HasFeature(typ, Py_TPFLAGS_HEAPTYPE) {
		PyErr_Format(ts,
			PyExc_TypeError,
			"PyType_GetModule: Type '%s' is not a heap type",
			typ.TpName)
		return NULL
	}

	if typ.HtModule.isNULL() {
		PyErr_Format(ts,
			PyExc_TypeError,
			"PyType_GetModule: Type '%s' has no associated module",
			typ.TpName)
		return NULL
	}
	return typ.HtModule.value()
}

// PyType_GetModuleState returns the state of the module of typ, or nil with an
// exception.
func PyType_GetModuleState(ts *ThreadState, typ *TypeObject) any {
	m := PyType_GetModule(ts, typ)
	if m.IsNULL() {
		return nil
	}
	return asModule(m).mdState // _PyModule_GetState
}

// typeModuleHasToken reports whether the module of typ has the token token.
func typeModuleHasToken(typ *TypeObject, token any) bool {
	module := typ.HtModule.value()
	// orochi: C casts a module of another type (a Py_tp_module slot can hold
	// any object).
	return !module.IsNULL() && PyModule_Check(module) && voidPtr(asModule(module).mdToken) == voidPtr(token)
}

func get_module_by_token_recursive(bases *TupleObject, token any) Value {
	for _, item := range bases.ObItem {
		base := asType(item)
		if !_PyType_HasFeature(base, Py_TPFLAGS_HEAPTYPE) {
			continue
		}
		if typeModuleHasToken(base, token) {
			return base.HtModule.value()
		}
		module := get_module_by_token_recursive(lookup_tp_bases(base), token)
		if !module.IsNULL() {
			return module
		}
	}
	return NULL
}

/* Return borrowed ref to the module of the first superclass where the module
 * has the given token.
 */
func PyType_GetModuleByToken_DuringGC(typ *TypeObject, token any) Value {
	if !_PyType_HasFeature(typ, Py_TPFLAGS_HEAPTYPE) {
		// type_ready_mro() ensures that no heap type is
		// contained in a static type MRO.
		return NULL
	}
	if typeModuleHasToken(typ, token) {
		return typ.HtModule.value()
	}

	mro := lookup_tp_mro(typ)
	if mro == nil {
		// If the MRO is already cleared during garbage collection, fall
		// back to walking tp_bases.
		return get_module_by_token_recursive(lookup_tp_bases(typ), token)
	}
	// mro_invoke() ensures that the type MRO cannot be empty.
	// Also, the first item in the MRO is the type itself, which
	// we already checked above. We skip it in the loop.
	for _, item := range mro.ObItem[1:] {
		super := asType(item)
		if !_PyType_HasFeature(super, Py_TPFLAGS_HEAPTYPE) {
			// Static types in the MRO need to be skipped
			continue
		}
		if typeModuleHasToken(super, token) {
			return super.HtModule.value()
		}
	}
	return NULL
}

func PyType_GetModuleByToken(ts *ThreadState, typ *TypeObject, token any) Value {
	mod := PyType_GetModuleByToken_DuringGC(typ, token)
	if mod.IsNULL() {
		PyErr_Format(ts,
			PyExc_TypeError,
			"PyType_GetModuleByDef: No superclass of '%s' has the given module",
			typ.TpName)
		return NULL
	}
	return mod
}

func get_base_by_token_recursive(bases *TupleObject, token any) *TypeObject {
	for _, item := range bases.ObItem {
		base := asType(item)
		if !_PyType_HasFeature(base, Py_TPFLAGS_HEAPTYPE) {
			continue
		}
		if voidPtr(base.htToken) == voidPtr(token) {
			return base
		}
		base = get_base_by_token_recursive(lookup_tp_bases(base), token)
		if base != nil {
			return base
		}
	}
	return nil
}

func PyType_GetBaseByToken_DuringGC(typ Value, token any, result **TypeObject) int {
	if result != nil {
		*result = nil
	}
	if voidPtr(token) == 0 {
		return -1
	}
	if !PyType_Check(typ) {
		return -1
	}
	t := asType(typ)

	if !_PyType_HasFeature(t, Py_TPFLAGS_HEAPTYPE) {
		// No static type has a heaptype superclass,
		// which is ensured by type_ready_mro().
		return 0
	}
	found := func(t *TypeObject) int {
		if result != nil {
			*result = t
		}
		return 1
	}
	if voidPtr(t.htToken) == voidPtr(token) {
		return found(t)
	}

	mro := t.TpMro // No lookup, following PyType_IsSubtype()
	if mro == nil {
		if base := get_base_by_token_recursive(lookup_tp_bases(t), token); base != nil {
			return found(base)
		}
		return 0
	}
	// mro_invoke() ensures that the type MRO cannot be empty.
	// Also, the first item in the MRO is the type itself, which
	// we already checked above. We skip it in the loop.
	for _, item := range mro.ObItem[1:] {
		base := asType(item)
		if _PyType_HasFeature(base, Py_TPFLAGS_HEAPTYPE) &&
			voidPtr(base.htToken) == voidPtr(token) {
			return found(base)
		}
	}
	return 0
}

func PyType_GetBaseByToken(ts *ThreadState, typ Value, token any, result **TypeObject) int {
	if result != nil {
		*result = nil
	}
	if voidPtr(token) == 0 {
		PyErr_Format(ts, PyExc_SystemError,
			"PyType_GetBaseByToken called with token=NULL")
		return -1
	}
	if !PyType_Check(typ) {
		PyErr_Format(ts, PyExc_TypeError,
			"expected a type, got a '%T' object", typ)
		return -1
	}
	return PyType_GetBaseByToken_DuringGC(typ, token, result)
}

// typeDataOffset is the offset of the data of cls in its instances.
func typeDataOffset(cls *TypeObject) int { return _align_up(cls.TpBase.TpBasicsize) }

// PyObject_GetTypeData returns the address of the data of cls in obj: numbers
// and chars, PyType_GetTypeDataSize(cls) bytes. orochi: it is nil when obj has
// no memory of its own (see the top of the file). An object in the data is
// typeDataObject(obj, typeDataOffset(cls)+offset).
func PyObject_GetTypeData(obj Value, cls *TypeObject) unsafe.Pointer {
	return typeDataAt(obj, typeDataOffset(cls), 0)
}

func PyType_GetTypeDataSize(cls *TypeObject) int {
	result := cls.TpBasicsize - _align_up(cls.TpBase.TpBasicsize)
	if result < 0 {
		return 0
	}
	return result
}

// PyObject_GetItemData returns the items of obj, or nil with an exception.
func PyObject_GetItemData(ts *ThreadState, obj Value) *[]Value {
	if !_PyType_HasFeature(Py_TYPE(obj), Py_TPFLAGS_ITEMS_AT_END) {
		PyErr_Format(ts, PyExc_TypeError,
			"type '%T' does not have Py_TPFLAGS_ITEMS_AT_END",
			obj)
		return nil
	}
	if d := typeDataOf(obj); d != nil {
		return &d.items
	}
	return new([]Value) // orochi: a type, whose items are its TpMembers
}
