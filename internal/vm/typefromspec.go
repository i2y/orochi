// Translates the part of Objects/typeobject.c of CPython 3.15.3 that makes a
// heap type from a spec (type_from_slots_or_spec, behind PyType_FromSpec and
// PyType_FromModuleAndSpec).
//
// orochi: most types that CPython makes from specs are static types here
// (_PyType_IsHeapType). A type is made with PyType_FromModuleAndSpec when each
// interpreter needs its own: a type without Py_TPFLAGS_IMMUTABLETYPE, whose
// attributes Python code can set, or one with a managed dict.

package vm

import "strings"

// PyType_Spec describes a heap type. orochi: slots sets the slots of the spec
// (C's PyType_Slot array, without Py_tp_dealloc, Py_tp_alloc, Py_tp_free,
// Py_tp_traverse and Py_tp_clear) on the new type, dictoffset and
// weaklistoffset are what the members __dictoffset__ and __weaklistoffset__
// of C's specs give, and layout says how Go lays out the instances (nil: as
// its base's). No spec has an itemsize.
type PyType_Spec struct {
	name           string
	basicsize      int // 0: the base's
	flags          uint64
	slots          func(t *TypeObject)
	dictoffset     int
	weaklistoffset int
	layout         *layout
}

// PyType_FromModuleAndSpec returns the heap type of spec with the one base
// base (nil: object), or nil with an exception set. orochi: module is NULL
// where C calls PyType_FromSpec. check_basicsize_includes_size_and_offsets is
// left out: the layout, not the basicsize, says how Go lays out the instances.
func PyType_FromModuleAndSpec(ts *ThreadState, module Value, spec *PyType_Spec, base *TypeObject) *TypeObject {
	// Prepare the type name and qualname
	dot := strings.LastIndexByte(spec.name, '.')
	ht_name := asStr(PyUnicode_FromString(spec.name[dot+1:]))

	// Get a tuple of bases.
	if base == nil {
		base = &PyBaseObject_Type
	}
	bases := asTuple(PyTuple_Pack(typeValue(base)))

	// Calculate best base, and check that all bases are type objects
	base = find_best_base(ts, bases)
	if base == nil {
		return nil
	}

	// Calculate the metaclass
	metaclass := _PyType_CalculateMetaclass(ts, &PyType_Type, bases)
	if metaclass == nil {
		return nil
	}

	// Calculate sizes
	basicsize := spec.basicsize
	if basicsize == 0 {
		// Inherit
		basicsize = base.TpBasicsize
	}

	// Allocate the new type
	//
	// orochi: with no room for the members, which the type holds in
	// TpMembers.
	resValue := PyType_GenericAlloc(ts, metaclass, 0)
	if resValue.IsNULL() {
		return nil
	}
	typ := asType(resValue)

	// The flags must be initialized early, before the GC traverses us
	typ.TpFlags = spec.flags | Py_TPFLAGS_HEAPTYPE
	typ.HtModule = valueRefOf(module)

	// Set slots we have prepared
	typ.TpBase = base
	typ.TpBases = bases
	typ.HtQualname = ht_name
	typ.HtName = ht_name
	typ.TpName = spec.name

	// Copy the sizes
	typ.TpBasicsize = basicsize
	typ.TpItemsize = 0

	// Copy all the ordinary slots
	//
	// orochi: the members are not copied: the PyMemberDefs of orochi's
	// types are never written to.
	if spec.slots != nil {
		spec.slots(typ)
	}
	typ.layout = spec.layout

	// Set up offsets
	typ.TpWeaklistoffset = spec.weaklistoffset
	typ.TpDictoffset = spec.dictoffset

	// Ready the type (which includes inheritance).
	//
	// After this call we should generally only touch up what's
	// accessible to Python code, like __dict__.
	if PyType_Ready(ts, typ) < 0 {
		return nil
	}

	dict := lookup_tp_dict(ts, typ).value()
	if typ.TpDoc != "" {
		__doc__ := PyUnicode_FromString(_PyType_DocWithoutSignature(typ.TpName, typ.TpDoc))
		if PyDict_SetItem(ts, dict, _Py_ID.__doc__.value(), __doc__) < 0 {
			return nil
		}
	}

	// Set type.__module__
	r := PyDict_Contains(ts, dict, _Py_ID.__module__.value())
	if r < 0 {
		return nil
	}
	if r == 0 {
		if dot >= 0 {
			modname := PyUnicode_FromString(spec.name[:dot])
			if PyDict_SetItem(ts, dict, _Py_ID.__module__.value(), modname) != 0 {
				return nil
			}
		} else {
			if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
				"builtin type %.200s has no __module__ attribute", spec.name) != 0 {
				return nil
			}
		}
	}

	return typ
}
