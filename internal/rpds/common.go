package rpds

import (
	"fmt"

	"github.com/i2y/orochi/internal/pyo3"
	"github.com/i2y/orochi/internal/vm"
)

func setError(ts *TS, class *vm.TypeObject, format string, args ...any) Value {
	vm.PyErr_SetString(ts, class, fmt.Sprintf(format, args...))
	return vm.NULL
}

// notInstance raises the TypeError for v, which is no instance of the class.
func notInstance(ts *TS, v Value, class string) Value {
	what := "'" + pyo3.TypeName(v) + "' object"
	if vm.Is(v, vm.Py_None) {
		what = "'None'"
	}
	return setError(ts, vm.PyExc_TypeError, "%s is not an instance of '%s'", what, class)
}

// keyError raises KeyError(key). The original raises KeyError(*key) for a tuple.
func keyError(ts *TS, key Value) Value {
	if exc := vm.PyObject_CallOneArg(ts, vm.TypeValue(vm.PyExc_KeyError), key); !exc.IsNULL() {
		vm.PyErr_SetObject(ts, vm.PyExc_KeyError, exc)
	}
	return vm.NULL
}

// each calls f with each item of the iterable v until f returns false. It
// returns false with an exception set when f did or v raised.
func each(ts *TS, v Value, f func(item Value) bool) bool {
	it := vm.PyObject_GetIter(ts, v)
	if it.IsNULL() {
		return false
	}
	for {
		if vm.X_Py_CheckVisit(ts) {
			return false
		}
		var item Value
		switch vm.PyIter_NextItem(ts, it, &item) {
		case 0:
			return true
		case 1:
			if !f(item) {
				return false
			}
		default:
			return false
		}
	}
}

// reprOf returns before, the reprs of the items with ", " between them, and
// after. next returns NULL at the end.
func reprOf(ts *TS, before, after string, next func() Value, repr func(ts *TS, v Value) Value) Value {
	var parts []Value
	for v := next(); !v.IsNULL(); v = next() {
		if vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		if v = repr(ts, v); v.IsNULL() {
			return vm.NULL
		}
		parts = append(parts, v)
	}
	text := vm.PyUnicode_Join(ts, vm.PyUnicode_FromString(", "), vm.PyList_FromSlice(parts))
	if text.IsNULL() {
		return vm.NULL
	}
	if text = vm.PyUnicode_Concat(ts, vm.PyUnicode_FromString(before), text); text.IsNULL() {
		return vm.NULL
	}
	return vm.PyUnicode_Concat(ts, text, vm.PyUnicode_FromString(after))
}

// notHashable raises, for an item whose hash raised, the TypeError of the
// original, whose text is before and the repr of v. An interrupt and the errors
// of a limit stay.
func notHashable(ts *TS, before string, v Value) {
	if !vm.PyErr_ExceptionMatches(ts, vm.PyExc_Exception) || vm.PyErr_ExceptionMatches(ts, vm.PyExc_MemoryError) || vm.PyErr_ExceptionMatches(ts, vm.PyExc_RecursionError) {
		return
	}
	vm.PyErr_Clear(ts)
	if v = vm.PyObject_Repr(ts, v); v.IsNULL() {
		return
	}
	if text := vm.PyUnicode_Concat(ts, vm.PyUnicode_FromString(before), v); !text.IsNULL() {
		vm.PyErr_SetObject(ts, vm.PyExc_TypeError, text)
	}
}

// hashValue is h as a hash, which is never -1.
func hashValue(h uint64) vm.Py_hash_t {
	if int64(h) == -1 {
		return -2
	}
	return vm.Py_hash_t(h)
}

// mix makes of a hash one whose bits all depend on all of those of h.
func mix(h uint64) uint64 {
	h = (h ^ h>>32) * 0xd6e8feb86659fd93
	h = (h ^ h>>32) * 0xd6e8feb86659fd93
	return h ^ h>>32
}

// reduced returns the tuple of __reduce__: the class, and a list of the items as
// its argument.
func reduced(self Value, items []Value) Value {
	return vm.PyTuple_Pack(vm.TypeValue(vm.Py_TYPE(self)), vm.PyTuple_Pack(vm.PyList_FromSlice(items)))
}

// arrayNew returns the TpNew of a class that takes one iterable, or the items
// themselves when there are more: f gets the iterable, or else a tuple.
func arrayNew(k kind, f func(ts *TS, items Value) Value) vm.NewFunc {
	return func(ts *TS, _ *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
		if kwds != nil {
			for _, item := range vm.PyDict_AppendItems(vm.ValueOf(kwds), nil) {
				name, _ := vm.PyUnicode_AsGoString(item.Key)
				return setError(ts, vm.PyExc_TypeError, "%s.__new__() got an unexpected keyword argument '%s'", classes[k].name, name)
			}
		}
		if len(args.ObItem) == 1 {
			return f(ts, args.ObItem[0])
		}
		return f(ts, vm.ValueOf(args))
	}
}

// oneArg is a method with the one parameter param.
func oneArg(k kind, name, param string, f func(ts *TS, self, arg Value) Value) vm.PyMethodDef {
	return *pyo3.Method(pyo3.Sig(classes[k].name+"."+name, "($self, "+param+")", 0, param),
		func(ts *TS, self Value, args []Value) Value { return f(ts, self, args[0]) })
}
