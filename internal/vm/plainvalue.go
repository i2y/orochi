// The values of class attributes whose own type can change. A cache of an
// attribute rests on what the value found in the class is: with a __set__ it comes
// before an attribute of the instance, and with a __get__ it is called. The type of
// a function or of a str cannot get either of them, and CPython caches nothing for
// a value of another type (SPEC_FAIL_ATTR_MUTABLE_CLASS): an enum member, a
// functools.cached_property, any instance of a class written in Python. orochi
// assumes that such a type stays as it is, marks it, and drops the versions of all
// classes when a marked one gets a __get__ or a __set__ after all.

package vm

// plainValueChanges is how often that may happen to an interpreter before it
// assumes no more: each time costs every class one of its MAX_VERSIONS_PER_CLASS.
const plainValueChanges = 50

// assumePlainValue reports whether a cache for the instances of tp may rest on
// value, which is no data descriptor and of a mutable type, staying as it is.
func assumePlainValue(ts *ThreadState, tp *TypeObject, value Value) bool {
	dt := Py_TYPE(value)
	if dt.TpDescrSet != nil || tp.TpFlags&Py_TPFLAGS_IMMUTABLETYPE != 0 || ts.interp.plainValueChanges >= plainValueChanges {
		return false
	}
	dt.assumedPlain = true
	return true
}

// plainValuesChanged ends every assumption: the versions of the classes that the
// program can change are gone, and with them all the caches for their instances.
func plainValuesChanged(ts *ThreadState) {
	ts.interp.plainValueChanges++
	dropMutableTypeVersions(ts, &PyBaseObject_Type)
}

func dropMutableTypeVersions(ts *ThreadState, t *TypeObject) {
	if t.TpFlags&Py_TPFLAGS_IMMUTABLETYPE == 0 {
		type_modified_unlocked(ts, t)
		return
	}
	for _, s := range subclassesOf(ts, t) {
		dropMutableTypeVersions(ts, s)
	}
}
