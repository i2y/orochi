// The dicts of the static types, per interpreter, and the objects that the
// interpreters share: the parts of CPython 3.15.3's Objects/typeobject.c
// (managed_static_type_state's tp_dict, lookup_tp_dict,
// _PyStaticType_InitBuiltin for an interpreter other than the main one)
// that orochi needs for interpreters that run at once.
//
// orochi: how this differs from CPython:
//   - The static types are readied once per process (initStaticTypes) and
//     their dict then is a template, which no interpreter uses. CPython
//     readies a static builtin type in each interpreter, making a new dict
//     of new descriptors (type_ready with initial false); here an
//     interpreter's dict of a static type is made from the template the
//     first time the interpreter looks the dict up (lookup_tp_dict): a copy
//     whose descriptors, built-in functions and static methods are new
//     objects of the interpreter (cloneStaticDictValue), and whose other
//     values, which nothing can change (str, int, tuple, types, ...), are
//     the template's. The values of the copy are what CPython's own readying
//     would give: equal descriptors of the same type and slot.
//   - What the interpreters share has its lazy caches filled in once, when
//     the static types are ready (freezeSharedObjects): the hashes of str,
//     bytes, tuple and frozenset objects, so that no interpreter writes an
//     object that another reads (Go's memory model has no benign data
//     races).
//   - The method suites of the static types are shared from then on
//     (TypeSlots.shared): a heap class takes them from its static base without
//     writing to them.
//   - A value of a template of a kind that cloneStaticDictValue does not
//     copy and that is not known to be unchangeable stops the start-up
//     (checkStaticDictValue), so that a new kind of value is not shared
//     unnoticed.

package vm

import "fmt"

// staticTypeInits are what modules put in the dicts of their static types,
// run when the static types are ready, before they get their version tags
// (registerStaticTypeInit).
var staticTypeInits []func(ts *ThreadState) int

// registerStaticTypeInit adds init to what initStaticTypes runs once the
// static types are ready. orochi: a module whose C code fills in the dict
// of its type in its exec function (CPython's types are then heap types of
// the module, or static types that each interpreter readies) does it here,
// once, as the dicts of static types are templates that no interpreter
// changes.
func registerStaticTypeInit(init func(ts *ThreadState) int) {
	staticTypeInits = append(staticTypeInits, init)
}

// staticDictTypes are the static types that interpreters share, by their
// staticIndex less one.
var staticDictTypes []*TypeObject

// lookup_tp_dict returns the dict of t in the interpreter of ts: for a
// static type the interpreter's own (staticDictOf), else the type's.
func lookup_tp_dict(ts *ThreadState, t *TypeObject) *DictObject {
	if i := t.staticIndex; i != 0 {
		if dicts := ts.interp.staticDicts; dicts != nil {
			if d := dicts[i-1]; d != nil {
				return d
			}
			return staticDictOf(ts, t)
		}
	}
	return t.TpDict
}

// _PyType_GetDict returns the dict of the type t in the interpreter of ts.
func _PyType_GetDict(ts *ThreadState, t *TypeObject) *DictObject {
	return lookup_tp_dict(ts, t)
}

// interpObjreduce returns object.__dict__['__reduce__'] in the interpreter
// of ts.
func interpObjreduce(ts *ThreadState) Value {
	interp := ts.interp
	if interp.objreduce.IsNULL() {
		interp.objreduce = dictGetStr(ts, lookup_tp_dict(ts, &PyBaseObject_Type), _Py_ID.__reduce__)
		if interp.objreduce.IsNULL() {
			panic("orochi: Can't get __reduce__ from base object")
		}
	}
	return interp.objreduce
}

// staticDictOf makes the dict of the static type t for the interpreter of
// ts from the type's template.
func staticDictOf(ts *ThreadState, t *TypeObject) *DictObject {
	tmpl := t.TpDict
	d := asDict(new_dict(clone_combined_dict_keys(tmpl), tmpl.maUsed))
	for i := range int(d.maKeys.dkNentries) {
		e := d.maKeys.slot(i)
		e.meValue = cloneStaticDictValue(ts, e.meValue)
	}
	// orochi: changes of the copy keep what it held (typeDictOwner).
	d.maOwner = &typeDictOwner{kept: map[*Object]struct{}{}}
	ts.interp.staticDicts[t.staticIndex-1] = d
	return d
}

// cloneStaticDictValue returns the value of an interpreter's dict of a static
// type for v, a value of the type's template: a new object for the kinds of
// objects that Python code can change or that hold lazy state, else v.
func cloneStaticDictValue(ts *ThreadState, v Value) Value {
	if v.O == nil {
		return v
	}
	switch Py_TYPE(v) {
	case &PyMethodDescr_Type, &PyClassMethodDescr_Type:
		c := *cast[PyMethodDescrObject](v.O)
		c.dQualname = nil
		return Value{O: &c.Object}
	case &PyMemberDescr_Type:
		c := *cast[PyMemberDescrObject](v.O)
		c.dQualname = nil
		return Value{O: &c.Object}
	case &PyGetSetDescr_Type:
		c := *cast[PyGetSetDescrObject](v.O)
		c.dQualname = nil
		return Value{O: &c.Object}
	case &PyWrapperDescr_Type:
		c := *cast[PyWrapperDescrObject](v.O)
		c.dQualname = nil
		return Value{O: &c.Object}
	case &PyCFunction_Type, &PyCMethod_Type:
		c := *cast[PyCFunctionObject](v.O)
		c.mWeakreflist = nil
		return Value{O: &c.Object}
	case &PyStaticMethod_Type:
		sm := cast[staticmethod](v.O)
		c := &staticmethod{Object: sm.Object, smCallable: cloneStaticDictValue(ts, sm.smCallable)}
		if sm.smDict != nil {
			c.smDict = asDict(PyDict_Copy(ts, sm.smDict.value()))
		}
		return Value{O: &c.Object}
	}
	return v
}

// checkStaticDictValue panics unless v, a value of the template of the
// dict of the static type t under key, is of a kind that
// cloneStaticDictValue copies (when top, for a value of the dict itself) or
// of one that nothing changes. The date, time, datetime, timedelta and
// timezone objects of _datetime (min, max, resolution, utc) are such: their
// fields are immutable and their hash caches are atomic, so the interpreters
// share them.
func checkStaticDictValue(t *TypeObject, key, v Value, top bool) {
	if v.O == nil {
		return
	}
	switch tp := Py_TYPE(v); {
	case top && (tp == &PyMethodDescr_Type || tp == &PyClassMethodDescr_Type || tp == &PyMemberDescr_Type ||
		tp == &PyGetSetDescr_Type || tp == &PyWrapperDescr_Type || tp == &PyCFunction_Type || tp == &PyCMethod_Type):
	case top && tp == &PyStaticMethod_Type:
		checkStaticDictValue(t, key, cast[staticmethod](v.O).smCallable, true)
	case tp == &PyUnicode_Type || tp == &PyBytes_Type || tp == &PyLong_Type || tp == &PyBool_Type ||
		tp == &PyFloat_Type || tp == &PyComplex_Type || tp == &_PyNone_Type || tp == &_PyNotImplemented_Type ||
		tp == &PyEllipsis_Type || tp == &_PyContextTokenMissing_Type:
	case tp == &PyTuple_Type:
		for _, item := range asTuple(v).ObItem {
			checkStaticDictValue(t, key, item, false)
		}
	case tp == &PyFrozenSet_Type:
		var pos int
		var item Value
		var hash Py_hash_t
		for _PySet_NextEntry(v, &pos, &item, &hash) {
			checkStaticDictValue(t, key, item, false)
		}
	case tp == &PyDateTime_DateType || tp == &PyDateTime_TimeType || tp == &PyDateTime_DateTimeType ||
		tp == &PyDateTime_DeltaType || tp == &PyDateTime_TimeZoneType:
	case PyType_Check(v) && asType(v).TpFlags&_Py_TPFLAGS_STATIC_BUILTIN != 0:
	default:
		panic(fmt.Sprintf("orochi: the dict of the static type %s holds a %s at %s, which the interpreters "+
			"would share (see static_shared.go)", t.TpName, tp.TpName, PyUnicode_AsUTF8(asStr(key))))
	}
}

// freezeSharedObjects fills in the lazy caches of the objects that the
// interpreters share: what the templates of the static types and the
// singletons reach. It runs once, when the static types are ready.
//
// A type is visited once, which its staticIndex records; every cycle of
// these objects goes through a type, since tuples and frozensets cannot
// hold themselves. Another object may be visited again where it is
// reached again, which fills in nothing new: that is cheaper than a set
// of the visited objects, which the start-up of every process would make.
func freezeSharedObjects(ts *ThreadState) {
	var freeze func(v Value)
	freeze = func(v Value) {
		if v.O == nil {
			return
		}
		switch {
		case PyUnicode_Check(v):
			s := asStr(v)
			s.cat = catNone
			unicodeHash(s)
		case PyBytes_Check(v):
			bytes_hash(ts, v)
		case PyTuple_Check(v):
			for _, item := range asTuple(v).ObItem {
				freeze(item)
			}
			if PyObject_Hash(ts, v) == -1 {
				PyErr_Clear(ts)
			}
		case PyFrozenSet_Check(v):
			var pos int
			var item Value
			var hash Py_hash_t
			for _PySet_NextEntry(v, &pos, &item, &hash) {
				freeze(item)
			}
			if PyObject_Hash(ts, v) == -1 {
				PyErr_Clear(ts)
			}
		case Py_IS_TYPE(v, &PyStaticMethod_Type):
			freeze(cast[staticmethod](v.O).smCallable)
		case PyType_Check(v):
			t := asType(v)
			if t.TpFlags&_Py_TPFLAGS_STATIC_BUILTIN == 0 || t.staticIndex != 0 {
				return
			}
			staticDictTypes = append(staticDictTypes, t)
			t.staticIndex = int32(len(staticDictTypes))
			t.TypeSlots.shared = true
			for _, sub := range staticTypeSubclasses[t] {
				freeze(typeValue(sub))
			}
			if t.TpMro != nil {
				freeze(t.TpMro.value())
			}
			if t.TpBases != nil {
				freeze(t.TpBases.value())
			}
			if t.TpDict != nil {
				var pos int
				var k, val Value
				for PyDict_Next(t.TpDict.value(), &pos, &k, &val) {
					checkStaticDictValue(t, k, val, true)
					freeze(k)
					freeze(val)
				}
			}
		}
	}
	for _, t := range staticTypes {
		freeze(typeValue(t))
	}
	freeze(unicode_empty.value())
	freeze(Value{O: &emptyBytes.Object})
	for _, c := range characters {
		freeze(Value{O: &c.Object})
	}
	freeze(emptyTuple.value())
	for _, s := range latin1 {
		freeze(s.value())
	}
}
