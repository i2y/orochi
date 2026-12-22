// What the validators of models, dataclasses and named tuples share with
// classes and their instances. Translates create_class, force_setattr and
// Revalidate of src/validators/model.rs, and input_as_python_instance of
// src/input/input_python.rs.

package pydantic

import (
	"strconv"

	"github.com/i2y/orochi/internal/vm"
)

// revalidate is Revalidate: which instances of the class are validated again.
type revalidate uint8

const (
	revalidateAlways revalidate = iota
	revalidateNever
	revalidateSubclassInstances
)

// revalidateFrom reads revalidate_instances from the schema or the config. It
// returns false with an exception set on failure.
func revalidateFrom(ts *TS, schema, config Value) (revalidate, bool) {
	v, ok := schemaOrConfig(ts, schema, config, strRevalidateInstances, strRevalidateInstances)
	if !ok || v.IsNULL() {
		return revalidateNever, ok
	}
	s, ok := extractStr(ts, v)
	if !ok {
		return revalidateNever, false
	}
	switch s {
	case "always":
		return revalidateAlways, true
	case "never":
		return revalidateNever, true
	case "subclass-instances":
		return revalidateSubclassInstances, true
	}
	return revalidateNever, raiseSchemaError(ts, "Invalid revalidate_instances value: %s", s)
}

// shouldRevalidate is should_revalidate, for an instance of cls or of a
// subclass.
func (r revalidate) shouldRevalidate(obj Value, cls *vm.TypeObject) bool {
	return r == revalidateAlways || r == revalidateSubclassInstances && vm.Py_TYPE(obj) != cls
}

func (r revalidate) debugNode() any {
	return debugRaw([]string{"Always", "Never", "SubclassInstances"}[r])
}

// asInstance is input_as_python_instance: the object, if it is an instance of
// cls. An error of __instancecheck__ is dropped, as in the crate.
func (in input) asInstance(ts *TS, cls *vm.TypeObject) (Value, bool) {
	if in.kind != inputPython {
		return in.py, false
	}
	r := vm.PyObject_IsInstance(ts, in.py, vm.TypeValue(cls))
	if r < 0 {
		vm.X_PyErr_Clear(ts)
	}
	return in.py, r > 0
}

// createClass is create_class: cls.__new__(cls), or NULL with an exception set.
func createClass(ts *TS, cls *vm.TypeObject) Value {
	if cls.TpNew == nil {
		setError(ts, vm.PyExc_TypeError, "base type without tp_new")
		return vm.NULL
	}
	return cls.TpNew(ts, cls, vm.PyTuple_New(0), nil)
}

// forceSetattr is force_setattr: it sets the attribute without a call of
// __setattr__. It returns false with an exception set on failure.
func forceSetattr(ts *TS, obj, name, value Value) bool {
	if !vm.PyUnicode_Check(name) {
		setError(ts, vm.PyExc_TypeError, "attribute name must be string, not '"+vm.Py_TYPE(name).TpName+"'")
		return false
	}
	return vm.PyObject_GenericSetAttr(ts, obj, vm.ObjectOf[vm.StrObject](name), value) == 0
}

// extractTuple is the extraction of a Rust tuple of n objects from v. It
// returns false with an exception set on failure.
func extractTuple(ts *TS, v Value, n int) ([]Value, bool) {
	if !vm.PyTuple_Check(v) {
		notInstance(ts, v, "tuple")
		return nil, false
	}
	items := vm.ObjectOf[vm.TupleObject](v).ObItem
	if len(items) != n {
		setError(ts, vm.PyExc_ValueError, "expected tuple of length "+strconv.Itoa(n)+", but got tuple of length "+strconv.Itoa(len(items)))
		return nil, false
	}
	return items, true
}
