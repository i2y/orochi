// What src/validators/decimal.rs and src/validators/fraction.rs have in
// common: the bounds, and helpers for calls and comparisons as pyo3 makes them.

package pydantic

import "github.com/i2y/orochi/internal/vm"

// numericBounds are the constraints le, lt, ge and gt with their objects; NULL
// is None.
type numericBounds struct {
	le, lt, ge, gt Value
}

// build reads the bounds from schema with the function convert, which is
// validate_as_decimal or validate_as_fraction.
func (b *numericBounds) build(ts *TS, schema Value, convert func(*TS, Value, internedString) (Value, bool)) (ok bool) {
	if b.le, ok = convert(ts, schema, strLe); !ok {
		return false
	}
	if b.lt, ok = convert(ts, schema, strLt); !ok {
		return false
	}
	if b.ge, ok = convert(ts, schema, strGe); !ok {
		return false
	}
	b.gt, ok = convert(ts, schema, strGt)
	return ok
}

// check compares v with the bounds. mayBeNaN says that v can be a NaN: that
// satisfies no bound, and its comparison raises.
func (b *numericBounds) check(ts *TS, v Value, in input, mayBeNaN bool) *valError {
	bounds := [...]struct {
		bound Value
		op    int
		key   internedString
		typ   func(number) errorType
	}{
		{b.le, vm.Py_LE, strLe, errLessThanEqual},
		{b.lt, vm.Py_LT, strLt, errLessThan},
		{b.ge, vm.Py_GE, strGe, errGreaterThanEqual},
		{b.gt, vm.Py_GT, strGt, errGreaterThan},
	}
	for i := range bounds {
		c := &bounds[i]
		if c.bound.IsNULL() {
			continue
		}
		fits, ok := true, true
		if mayBeNaN {
			var nan bool
			if nan, ok = callBool(ts, v, strIsNan); !ok {
				return errInternal
			}
			fits = !nan
			mayBeNaN = false
		}
		if fits {
			if fits, ok = compareObjects(ts, v, c.bound, c.op); !ok {
				return errInternal
			}
		}
		if !fits {
			return newBoundError(ts, c.typ, c.key, c.bound, in)
		}
	}
	return nil
}

// debugFields are the fields of the bounds in a repr.
func (b *numericBounds) debugFields() []debugField {
	return []debugField{
		{"le", debugOptional(b.le)}, {"lt", debugOptional(b.lt)},
		{"ge", debugOptional(b.ge)}, {"gt", debugOptional(b.gt)},
	}
}

// newBoundError makes the error of a constraint whose value is the object
// bound: the message has its text, the context itself.
func newBoundError(ts *TS, typ func(number) errorType, key internedString, bound Value, in input) *valError {
	t := typ(number{kind: numberString, text: displayObject(ts, bound)})
	context := vm.PyDict_New()
	if vm.PyDict_SetItem(ts, context, key.value(ts), bound) < 0 {
		return errInternal
	}
	t.data.context = context
	return newValError(t, in)
}

// compareObjects is pyo3's v.lt(w) and the like: the truth of the comparison.
func compareObjects(ts *TS, v, w Value, op int) (result, ok bool) {
	r := vm.PyObject_RichCompare(ts, v, w, op)
	if r.IsNULL() {
		return false, false
	}
	truth := vm.PyObject_IsTrue(ts, r)
	return truth > 0, truth >= 0
}

// callBool calls a method of v without arguments that returns a bool.
func callBool(ts *TS, v Value, method internedString) (result, ok bool) {
	r := vm.PyObject_CallMethodNoArgs(ts, v, method.value(ts))
	if r.IsNULL() {
		return false, false
	}
	return extractBool(ts, r)
}

// qualNameOr returns the __qualname__ of t, or def when it has none.
func qualNameOr(ts *TS, t *vm.TypeObject, def string) string {
	name, ok := qualName(ts, t)
	if !ok {
		vm.X_PyErr_Clear(ts)
		return def
	}
	return name
}
