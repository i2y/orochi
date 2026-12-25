// Translates the part of Objects/typeobject.c of CPython 3.15.3 that
// readies types (PyType_Ready): the dict of descriptors, inheritance of
// slots and flags, __hash__ and __new__; and the docstring signatures.

package vm

import (
	"slices"
	"strings"
)

// find_signature returns the offset of the introspection signature of doc
// (its first '('), or -1.
func find_signature(name, doc string) int {
	if doc == "" {
		return -1
	}
	// for dotted names like classes, only use the last component
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		name = name[dot+1:]
	}
	if !strings.HasPrefix(doc, name) {
		return -1
	}
	if len(doc) == len(name) || doc[len(name)] != '(' {
		return -1
	}
	return len(name)
}

const SIGNATURE_END_MARKER = ")\n--\n\n"

// skip_signature returns the offset in doc past the end of the
// introspection signature that starts at start, or -1.
func skip_signature(doc string, start int) int {
	for i := start; i < len(doc); i++ {
		if strings.HasPrefix(doc[i:], SIGNATURE_END_MARKER) {
			return i + len(SIGNATURE_END_MARKER)
		}
		if doc[i] == '\n' && i+1 < len(doc) && doc[i+1] == '\n' {
			return -1
		}
	}
	return -1
}

// _PyType_DocWithoutSignature returns internalDoc without its
// introspection signature.
func _PyType_DocWithoutSignature(name, internalDoc string) string {
	if start := find_signature(name, internalDoc); start >= 0 {
		if end := skip_signature(internalDoc, start); end >= 0 {
			return internalDoc[end:]
		}
	}
	return internalDoc
}

// _PyType_GetDocFromInternalDoc returns __doc__ for internalDoc: None when
// it is empty.
func _PyType_GetDocFromInternalDoc(name, internalDoc string) Value {
	doc := _PyType_DocWithoutSignature(name, internalDoc)
	if doc == "" {
		return Py_None
	}
	return PyUnicode_FromString(doc)
}

func signature_from_flags(flags int) string {
	switch flags &^ METH_COEXIST {
	case METH_NOARGS:
		return "($self, /)"
	case METH_NOARGS | METH_CLASS:
		return "($type, /)"
	case METH_NOARGS | METH_STATIC:
		return "()"
	case METH_O:
		return "($self, object, /)"
	case METH_O | METH_CLASS:
		return "($type, object, /)"
	case METH_O | METH_STATIC:
		return "(object, /)"
	}
	return ""
}

// _PyType_GetTextSignatureFromInternalDoc returns __text_signature__ for
// internalDoc.
func _PyType_GetTextSignatureFromInternalDoc(name, internalDoc string, flags int) Value {
	start := find_signature(name, internalDoc)
	end := -1
	if start >= 0 {
		end = skip_signature(internalDoc, start)
	}
	if end < 0 {
		if sig := signature_from_flags(flags); sig != "" {
			return PyUnicode_FromString(sig)
		}
		return Py_None
	}
	// back "end" up until it points just past the final ')'
	end -= len(SIGNATURE_END_MARKER) - 1
	return PyUnicode_FromString(internalDoc[start:end])
}

// type_add_method adds the descriptor of meth to the dict of type.
func type_add_method(ts *ThreadState, t *TypeObject, meth *PyMethodDef) int {
	var descr Value
	isdescr := true
	if meth.MlFlags&METH_CLASS != 0 {
		if meth.MlFlags&METH_STATIC != 0 {
			PyErr_SetString(ts, PyExc_ValueError, "method cannot be both class and static")
			return -1
		}
		descr = PyDescr_NewClassMethod(ts, t, meth)
	} else if meth.MlFlags&METH_STATIC != 0 {
		mod := type_module(ts, t)
		if mod.IsNULL() {
			if !PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
				return -1
			}
			PyErr_Clear(ts)
		}
		cfunc := PyCFunction_NewEx(meth, typeValue(t), mod)
		if cfunc.IsNULL() {
			return -1
		}
		descr = PyStaticMethod_New(ts, cfunc)
		isdescr = false // PyStaticMethod is not PyDescrObject
	} else {
		descr = PyDescr_NewMethod(ts, t, meth)
	}
	if descr.IsNULL() {
		return -1
	}
	var name Value
	if isdescr {
		name = asDescr(descr).dName.value()
	} else {
		name = PyUnicode_InternFromString(ts, meth.MlName).value()
	}
	dict := t.TpDict.value()
	if meth.MlFlags&METH_COEXIST == 0 {
		if PyDict_SetDefaultRef(ts, dict, name, descr, nil) < 0 {
			return -1
		}
	} else if PyDict_SetItem(ts, dict, name, descr) < 0 {
		return -1
	}
	return 0
}

// type_add_methods adds the methods from tp_methods to the __dict__ in a
// type object.
func type_add_methods(ts *ThreadState, t *TypeObject) int {
	for i := range t.TpMethods {
		if type_add_method(ts, t, &t.TpMethods[i]) < 0 {
			return -1
		}
	}
	return 0
}

func type_add_members(ts *ThreadState, t *TypeObject) int {
	dict := t.TpDict.value()
	for i := range t.TpMembers {
		descr := PyDescr_NewMember(ts, t, &t.TpMembers[i])
		if PyDict_SetDefaultRef(ts, dict, asDescr(descr).dName.value(), descr, nil) < 0 {
			return -1
		}
	}
	return 0
}

func type_add_getset(ts *ThreadState, t *TypeObject) int {
	dict := t.TpDict.value()
	for i := range t.TpGetset {
		descr := PyDescr_NewGetSet(ts, t, &t.TpGetset[i])
		if PyDict_SetDefaultRef(ts, dict, asDescr(descr).dName.value(), descr, nil) < 0 {
			return -1
		}
	}
	return 0
}

// inherit_special inherits the flags and sizes of base.
func inherit_special(t, base *TypeObject) {
	// Copying tp_traverse and tp_clear is connected to the GC flags
	if t.TpFlags&Py_TPFLAGS_HAVE_GC == 0 && base.TpFlags&Py_TPFLAGS_HAVE_GC != 0 {
		t.TpFlags |= Py_TPFLAGS_HAVE_GC
	}
	t.TpFlags |= base.TpFlags & Py_TPFLAGS_PREHEADER
	if t.TpBasicsize == 0 {
		t.TpBasicsize = base.TpBasicsize
	}
	// Copy other non-function slots
	if t.TpItemsize == 0 {
		t.TpItemsize = base.TpItemsize
	}
	if t.TpWeaklistoffset == 0 {
		t.TpWeaklistoffset = base.TpWeaklistoffset
	}
	if t.TpDictoffset == 0 {
		t.TpDictoffset = base.TpDictoffset
	}
	if t.layout == nil {
		t.layout = base.layout
	}
	// Setup fast subclass flags
	mro := base.TpMro
	var flags uint64
	switch {
	case is_subtype_with_mro(mro, base, &PyExc_BaseException_Type):
		flags |= Py_TPFLAGS_BASE_EXC_SUBCLASS
	case is_subtype_with_mro(mro, base, &PyType_Type):
		flags |= Py_TPFLAGS_TYPE_SUBCLASS
	case is_subtype_with_mro(mro, base, &PyLong_Type):
		flags |= Py_TPFLAGS_LONG_SUBCLASS
	case is_subtype_with_mro(mro, base, &PyBytes_Type):
		flags |= Py_TPFLAGS_BYTES_SUBCLASS
	case is_subtype_with_mro(mro, base, &PyUnicode_Type):
		flags |= Py_TPFLAGS_UNICODE_SUBCLASS
	case is_subtype_with_mro(mro, base, &PyTuple_Type):
		flags |= Py_TPFLAGS_TUPLE_SUBCLASS
	case is_subtype_with_mro(mro, base, &PyList_Type):
		flags |= Py_TPFLAGS_LIST_SUBCLASS
	case is_subtype_with_mro(mro, base, &PyDict_Type):
		flags |= Py_TPFLAGS_DICT_SUBCLASS
	}
	// Setup some inheritable flags
	if PyType_HasFeature(base, _Py_TPFLAGS_MATCH_SELF) {
		flags |= _Py_TPFLAGS_MATCH_SELF
	}
	if PyType_HasFeature(base, Py_TPFLAGS_ITEMS_AT_END) {
		flags |= Py_TPFLAGS_ITEMS_AT_END
	}
	t.TpFlags |= flags
}

// overrides_hash reports whether the dict of type defines __eq__ or
// __hash__.
func overrides_hash(ts *ThreadState, t *TypeObject) int {
	dict := t.TpDict.value()
	r := PyDict_Contains(ts, dict, _Py_ID.__eq__.value())
	if r == 0 {
		r = PyDict_Contains(ts, dict, _Py_ID.__hash__.value())
	}
	return r
}

// inherit_slots copies the slots of base that type does not define. A
// slot is copied only when base defines it (it differs from base's base).
//
// orochi: every type has the number, sequence, mapping and async suites,
// which CPython's static types may lack (and then do not inherit). suites
// are those that t gets when all bases have been here (type_ready_inherit).
func inherit_slots(ts *ThreadState, t, base *TypeObject, suites *TypeSlots) int {
	basebase := base.TpBase
	copySlot := func(off uintptr) {
		if slotAt(t, off) == nil {
			b := slotAt(base, off)
			if b != nil && (basebase == nil || b != slotAt(basebase, off)) {
				setSlotAt(t, off, b)
			}
		}
	}
	inheritSuites(suites, base)
	if t.TpGetattro == nil {
		t.TpGetattro = base.TpGetattro
	}
	if t.TpSetattro == nil {
		t.TpSetattro = base.TpSetattro
	}
	copySlot(offTpRepr)
	// tp_hash see tp_richcompare
	{
		// Inherit Py_TPFLAGS_HAVE_VECTORCALL if tp_call is not overridden
		if t.TpCall == nil && _PyType_HasFeature(base, Py_TPFLAGS_HAVE_VECTORCALL) {
			t.TpFlags |= Py_TPFLAGS_HAVE_VECTORCALL
		}
		copySlot(offTpCall)
	}
	copySlot(offTpStr)
	{
		// Copy comparison-related slots only when not overriding them
		// anywhere
		if t.TpRichcompare == nil && t.TpHash == nil {
			// orochi: a key of the dict can have an __eq__ in Python, which can
			// know t from its __class__ cell, so t gets what it has inherited.
			code := !DK_IS_UNICODE(t.TpDict.maKeys)
			if code {
				setInheritedSuites(t, suites)
			}
			r := overrides_hash(ts, t)
			if code {
				*suites = *t.TypeSlots
			}
			if r < 0 {
				return -1
			}
			if r == 0 {
				t.TpRichcompare = base.TpRichcompare
				t.TpHash = base.TpHash
			}
		}
	}
	copySlot(offTpIter)
	copySlot(offTpIternext)
	copySlot(offTpDescrGet)
	// Inherit Py_TPFLAGS_METHOD_DESCRIPTOR if tp_descr_get was inherited,
	// but only for extension types
	if base.TpDescrGet != nil && isFunc(t.TpDescrGet, base.TpDescrGet) &&
		_PyType_HasFeature(t, Py_TPFLAGS_IMMUTABLETYPE) && _PyType_HasFeature(base, Py_TPFLAGS_METHOD_DESCRIPTOR) {
		t.TpFlags |= Py_TPFLAGS_METHOD_DESCRIPTOR
	}
	copySlot(offTpDescrSet)
	if t.TpDictoffset == 0 && base.TpDictoffset != 0 && (basebase == nil || base.TpDictoffset != basebase.TpDictoffset) {
		t.TpDictoffset = base.TpDictoffset
	}
	copySlot(offTpInit)
	copySlot(offTpFinalize)
	return 0
}

const COLLECTION_FLAGS = Py_TPFLAGS_SEQUENCE | Py_TPFLAGS_MAPPING

// tp_name_is_null reports whether C's t->tp_name would be NULL. orochi: a Go
// string has no NULL, and type("", (), {}) makes a type whose name is empty;
// such a heap type has its ht_name.
func tp_name_is_null(t *TypeObject) bool { return t.TpName == "" && t.HtName == nil }

func type_ready_pre_checks(ts *ThreadState, t *TypeObject) int {
	if tp_name_is_null(t) {
		PyErr_Format(ts, PyExc_SystemError, "Type does not define the tp_name field.")
		return -1
	}
	return 0
}

// type_ready_set_base initializes tp_base (defaults to object unless
// that's us).
func type_ready_set_base(ts *ThreadState, t *TypeObject) int {
	base := t.TpBase
	if base == nil && t != &PyBaseObject_Type {
		base = &PyBaseObject_Type
		t.TpBase = base
	}
	// Initialize the base class
	if base != nil && !_PyType_IsReady(base) {
		if PyType_Ready(ts, base) < 0 {
			return -1
		}
	}
	return 0
}

// type_ready_set_type initializes ob_type if NULL.
func type_ready_set_type(t *TypeObject) {
	base := t.TpBase
	if t.ObType == nil && base != nil {
		t.ObType = base.ObType
	}
}

func type_ready_set_bases(ts *ThreadState, t *TypeObject) int {
	if t.TpBases == nil {
		base := t.TpBase
		if base == nil {
			t.TpBases = emptyTuple
		} else {
			t.TpBases = asTuple(PyTuple_Pack(typeValue(base)))
		}
	}
	return 0
}

func type_ready_set_dict(t *TypeObject) {
	if t.TpDict == nil {
		t.TpDict = newDict()
		setHeapTypeDict(t, t.TpDict)
	}
}

// type_dict_set_doc sets __doc__ from tp_doc if the type dictionary
// doesn't contain a __doc__.
func type_dict_set_doc(ts *ThreadState, t *TypeObject) int {
	dict := t.TpDict.value()
	r := PyDict_Contains(ts, dict, _Py_ID.__doc__.value())
	if r < 0 {
		return -1
	}
	if r > 0 {
		return 0
	}
	if t.TpDoc != "" {
		docStr := _PyType_DocWithoutSignature(t.TpName, t.TpDoc)
		return PyDict_SetItem(ts, dict, _Py_ID.__doc__.value(), PyUnicode_FromString(docStr))
	}
	return PyDict_SetItem(ts, dict, _Py_ID.__doc__.value(), Py_None)
}

// type_ready_fill_dict adds type-specific descriptors to tp_dict.
func type_ready_fill_dict(ts *ThreadState, t *TypeObject) int {
	if add_operators(ts, t) < 0 {
		return -1
	}
	if type_add_methods(ts, t) < 0 {
		return -1
	}
	if type_add_members(ts, t) < 0 {
		return -1
	}
	if type_add_getset(ts, t) < 0 {
		return -1
	}
	if type_dict_set_doc(ts, t) < 0 {
		return -1
	}
	return 0
}

func type_ready_preheader(ts *ThreadState, t *TypeObject) int {
	if t.TpFlags&Py_TPFLAGS_MANAGED_DICT != 0 {
		if t.TpDictoffset > 0 || t.TpDictoffset < -1 {
			PyErr_Format(ts, PyExc_TypeError, "type %s has the Py_TPFLAGS_MANAGED_DICT flag but tp_dictoffset is set", t.TpName)
			return -1
		}
		t.TpDictoffset = -1
	}
	if t.TpFlags&Py_TPFLAGS_MANAGED_WEAKREF != 0 {
		if t.TpWeaklistoffset != 0 && t.TpWeaklistoffset != MANAGED_WEAKREF_OFFSET {
			PyErr_Format(ts, PyExc_TypeError, "type %s has the Py_TPFLAGS_MANAGED_WEAKREF flag but tp_weaklistoffset is set", t.TpName)
			return -1
		}
		t.TpWeaklistoffset = MANAGED_WEAKREF_OFFSET
	}
	return 0
}

// type_ready_mro calculates the method resolution order.
func type_ready_mro(ts *ThreadState, t *TypeObject) int {
	if mro_internal(ts, t, nil) < 0 {
		return -1
	}
	// All bases of statically allocated type should be statically
	// allocated, and static builtin types must have static builtin bases.
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
		for _, b := range t.TpMro.ObItem {
			base := asType(b)
			if base.TpFlags&Py_TPFLAGS_HEAPTYPE != 0 {
				PyErr_Format(ts, PyExc_TypeError, "type '%.100s' is not dynamically allocated but its base type '%.100s' is dynamically allocated",
					t.TpName, base.TpName)
				return -1
			}
		}
	}
	return 0
}

func inherit_patma_flags(t, base *TypeObject) {
	if t.TpFlags&COLLECTION_FLAGS == 0 {
		t.TpFlags |= base.TpFlags & COLLECTION_FLAGS
	}
}

func type_ready_inherit(ts *ThreadState, t *TypeObject) int {
	// Inherit special flags from dominant base
	base := t.TpBase
	if base != nil {
		inherit_special(t, base)
	}
	// Inherit slots
	suites := *t.TypeSlots
	mro := t.TpMro.ObItem
	for i := 1; i < len(mro); i++ {
		b := mro[i]
		if PyType_Check(b) {
			if inherit_slots(ts, t, asType(b), &suites) < 0 {
				return -1
			}
			inherit_patma_flags(t, asType(b))
		}
	}
	setInheritedSuites(t, &suites)
	return 0
}

// type_ready_set_hash: if after all that, tp_hash is still NULL, and
// __hash__ is not in tp_dict, set tp_hash to PyObject_HashNotImplemented
// and tp_dict['__hash__'] equal to None. This signals that __hash__ is not
// inherited.
func type_ready_set_hash(ts *ThreadState, t *TypeObject) int {
	if t.TpHash != nil {
		return 0
	}
	dict := t.TpDict.value()
	r := PyDict_Contains(ts, dict, _Py_ID.__hash__.value())
	if r < 0 {
		return -1
	}
	if r > 0 {
		return 0
	}
	if PyDict_SetItem(ts, dict, _Py_ID.__hash__.value(), Py_None) < 0 {
		return -1
	}
	t.TpHash = PyObject_HashNotImplemented
	return 0
}

// type_ready_add_subclasses links type into each base class's list of
// subclasses.
func type_ready_add_subclasses(ts *ThreadState, t *TypeObject) int {
	if t.listedEarly {
		// orochi: C's tp_subclasses is a dict, in which t is only once.
		t.listedEarly = false
		remove_all_subclasses(ts, t, t.TpBases)
	}
	for i, b := range t.TpBases.ObItem {
		if slices.ContainsFunc(t.TpBases.ObItem[:i], func(o Value) bool { return Is(o, b) }) {
			continue // see add_all_subclasses
		}
		if PyType_Check(b) && add_subclass(ts, asType(b), t) < 0 {
			return -1
		}
	}
	return 0
}

// type_ready_set_new sets tp_new and the "__new__" key in the type
// dictionary, following Py_TPFLAGS_DISALLOW_INSTANTIATION.
func type_ready_set_new(ts *ThreadState, t *TypeObject) int {
	base := t.TpBase
	// It appears that tp_new is not inherited for static types whose base
	// class is 'object'; this seems to be a precaution so that old
	// extension types don't suddenly become callable (object.__new__
	// wouldn't insure the invariants that the extension type's own factory
	// function ensures).
	//
	// Heap types, of course, are under our control, so they do inherit
	// tp_new; static extension types that specify some other built-in type
	// as the default also inherit object.__new__.
	//
	// orochi: a static type that stands for a heap type of a spec
	// (specSlots) inherits tp_new as that heap type does.
	if t.TpNew == nil && base == &PyBaseObject_Type && !_PyType_IsHeapType(t) {
		t.TpFlags |= Py_TPFLAGS_DISALLOW_INSTANTIATION
	}
	if t.TpFlags&Py_TPFLAGS_DISALLOW_INSTANTIATION == 0 {
		if t.TpNew != nil {
			// If "__new__" key does not exists in the type dictionary, set
			// it to tp_new_wrapper().
			if add_tp_new_wrapper(ts, t) < 0 {
				return -1
			}
		} else {
			// tp_new is NULL: inherit tp_new from base
			t.TpNew = base.TpNew
		}
	} else {
		// Py_TPFLAGS_DISALLOW_INSTANTIATION sets tp_new to NULL
		t.TpNew = nil
	}
	return 0
}

func type_ready_managed_dict(ts *ThreadState, t *TypeObject) int {
	if t.TpFlags&Py_TPFLAGS_MANAGED_DICT == 0 {
		return 0
	}
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
		PyErr_Format(ts, PyExc_SystemError, "type %s has the Py_TPFLAGS_MANAGED_DICT flag but not Py_TPFLAGS_HEAPTYPE flag", t.TpName)
		return -1
	}
	if t.TpItemsize == 0 {
		t.TpFlags |= Py_TPFLAGS_INLINE_VALUES
	}
	return 0
}

// type_ready readies t: its dict, bases, MRO, inherited slots and flags.
func type_ready(ts *ThreadState, t *TypeObject) int {
	start_readying(t)
	defer stop_readying(t)
	if type_ready_pre_checks(ts, t) < 0 {
		return -1
	}
	if t.TypeSlots == nil {
		t.TypeSlots = &emptyTypeSlots
	}
	// Initialize tp_dict: _PyType_IsReady() tests if tp_dict != NULL
	type_ready_set_dict(t)
	if type_ready_set_base(ts, t) < 0 {
		return -1
	}
	type_ready_set_type(t)
	if type_ready_set_bases(ts, t) < 0 {
		return -1
	}
	if type_ready_mro(ts, t) < 0 {
		return -1
	}
	if type_ready_set_new(ts, t) < 0 {
		return -1
	}
	if type_ready_fill_dict(ts, t) < 0 {
		return -1
	}
	if type_ready_inherit(ts, t) < 0 {
		return -1
	}
	if type_ready_preheader(ts, t) < 0 {
		return -1
	}
	if type_ready_set_hash(ts, t) < 0 {
		return -1
	}
	if type_ready_add_subclasses(ts, t) < 0 {
		return -1
	}
	if type_ready_managed_dict(ts, t) < 0 {
		return -1
	}
	// All done -- set the ready flag
	t.TpFlags |= Py_TPFLAGS_READY
	return 0
}

// PyType_Ready readies t, once.
func PyType_Ready(ts *ThreadState, t *TypeObject) int {
	if t.TpFlags&Py_TPFLAGS_READY != 0 {
		return 0
	}
	// Historically, all static types were immutable. See bpo-43908
	if t.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
		// orochi: the static types are readied once, before any
		// interpreter runs, and each interpreter copies their dicts
		// (static_shared.go); a static type readied later would be
		// shared with a dict that the interpreters change.
		if staticTypesReady {
			panic("orochi: the static type " + t.TpName + " is not registered with registerStaticType")
		}
		t.TpFlags |= Py_TPFLAGS_IMMUTABLETYPE | _Py_TPFLAGS_STATIC_BUILTIN
	}
	if type_ready(ts, t) < 0 {
		return -1
	}
	if t.specSlots {
		return type_set_spec_module(ts, t)
	}
	return 0
}

// type_set_spec_module sets type.__module__ of a static type that stands
// for a heap type of a spec, as type_from_slots_or_spec does for the heap
// type once it is ready.
func type_set_spec_module(ts *ThreadState, t *TypeObject) int {
	dict := t.TpDict.value()
	r := PyDict_Contains(ts, dict, _Py_ID.__module__.value())
	if r != 0 {
		return min(r, 0)
	}
	if i := strings.LastIndexByte(t.TpName, '.'); i >= 0 {
		return PyDict_SetItem(ts, dict, _Py_ID.__module__.value(), PyUnicode_InternFromString(ts, t.TpName[:i]).value())
	}
	return 0
}

// tp_new_wrapper is the __new__ of types whose tp_new is Go: it checks
// that the call is safe and calls tp_new.
func tp_new_wrapper(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	if self.IsNULL() || !PyType_Check(self) {
		return PyErr_Format(ts, PyExc_SystemError, "__new__() called with non-type 'self'")
	}
	t := asType(self)
	if len(args.ObItem) < 1 {
		return PyErr_Format(ts, PyExc_TypeError, "%s.__new__(): not enough arguments", t.TpName)
	}
	subtype := newWrapperSubtype(ts, t, args.ObItem[0])
	if subtype == nil {
		return NULL
	}
	return t.TpNew(ts, subtype, tupleFromSlice(args.ObItem[1:]), kwds)
}

// isNewWrapper reports whether the builtin function callable is the __new__ of
// a type whose tp_new is Go.
func isNewWrapper(callable Value) bool {
	return Py_IS_TYPE(callable, &PyCFunction_Type) && cast[PyCFunctionObject](callable.O).mMl == &tp_new_methoddef
}

// callNewWrapper is tp_new_wrapper for a call without keywords, which needs no
// tuple of its arguments. orochi: object and tuple, which classes of Python code
// call most, get none for their tp_new either.
func callNewWrapper(ts *ThreadState, self Value, args []Value) Value {
	if self.IsNULL() || !PyType_Check(self) || len(args) < 1 {
		return tp_new_wrapper(ts, self, _PyTuple_FromArray(args), nil)
	}
	t := asType(self)
	subtype := newWrapperSubtype(ts, t, args[0])
	if subtype == nil {
		return NULL
	}
	args = args[1:]
	if len(args) == 0 {
		return t.TpNew(ts, subtype, tuple_get_empty(), nil)
	}
	if len(args) == 1 && slotIs(&t.TpNew, tuple_new) {
		return tuple_new_impl(ts, subtype, args[0])
	}
	return t.TpNew(ts, subtype, _PyTuple_FromArray(args), nil)
}

// newWrapperSubtype returns the type arg0 of the call t.__new__(arg0, ...) after
// the checks of tp_new_wrapper, or nil with an exception set.
func newWrapperSubtype(ts *ThreadState, t *TypeObject, arg0 Value) *TypeObject {
	if !PyType_Check(arg0) {
		PyErr_Format(ts, PyExc_TypeError, "%s.__new__(X): X is not a type object (%s)", t.TpName, Py_TYPE(arg0).TpName)
		return nil
	}
	subtype := asType(arg0)
	if !PyType_IsSubtype(subtype, t) {
		PyErr_Format(ts, PyExc_TypeError, "%s.__new__(%s): %s is not a subtype of %s",
			t.TpName, subtype.TpName, subtype.TpName, t.TpName)
		return nil
	}
	// Check that the use doesn't do something silly and unsafe like
	// object.__new__(dict). To do this, we check that the most derived
	// base that's not a heap type is this type.
	staticbase := subtype
	for staticbase != nil && isFunc(staticbase.TpNew, slot_tp_new) {
		staticbase = staticbase.TpBase
	}
	// If staticbase is NULL now, it is a really weird type. In the spirit
	// of backwards compatibility (?), just shut up.
	if staticbase != nil && !isFunc(staticbase.TpNew, t.TpNew) {
		if staticbase.TpNew == nil {
			PyErr_Format(ts, PyExc_TypeError, "cannot create '%s' instances", subtype.TpName)
			return nil
		}
		PyErr_Format(ts, PyExc_TypeError, "%s.__new__(%s) is not safe, use %s.__new__()",
			t.TpName, subtype.TpName, staticbase.TpName)
		return nil
	}
	return subtype
}

var tp_new_methoddef PyMethodDef

func init() {
	tp_new_methoddef = PyMethodDef{
		MlName:  "__new__",
		MlMeth:  methVarargsKw(tp_new_wrapper),
		MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc: "__new__($type, *args, **kwargs)\n--\n\n" +
			"Create and return a new object.  See help(type) for accurate signature.",
	}
}

// add_tp_new_wrapper sets __new__ in the dict of type to the wrapper of
// its tp_new, unless it has one.
func add_tp_new_wrapper(ts *ThreadState, t *TypeObject) int {
	dict := t.TpDict.value()
	r := PyDict_Contains(ts, dict, _Py_ID.__new__.value())
	if r > 0 {
		return 0
	}
	if r < 0 {
		return -1
	}
	fn := PyCFunction_NewEx(&tp_new_methoddef, typeValue(t), NULL)
	return PyDict_SetItem(ts, dict, _Py_ID.__new__.value(), fn)
}
