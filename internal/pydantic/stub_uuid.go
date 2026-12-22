// Stand-ins for functions of src/validators/model.rs, until they are
// translated.

package pydantic

import "github.com/i2y/orochi/internal/vm"

func createClass(ts *TS, class *vm.TypeObject) Value {
	if class.TpNew == nil {
		setError(ts, vm.PyExc_TypeError, "base type without tp_new")
		return vm.NULL
	}
	return class.TpNew(ts, class, vm.PyTuple_New(0), nil)
}

func forceSetattr(ts *TS, obj, name, value Value) bool {
	return vm.PyObject_GenericSetAttr(ts, obj, vm.ObjectOf[vm.StrObject](name), value) >= 0
}
