package vm

import (
	"math"
	"math/bits"
)

// The builtins min, max, any and all over the items of an iterable, and round,
// pow with three arguments and isinstance with a builtin type. As in
// aot_iter.go, nothing here runs Python code or raises, and ok is false, with
// nothing done, where the interpreter could: it makes the call then.
//
// orochi: none of this is CPython's.

// aotAllItems returns the items of an iterable that is no iterator, in their
// order. The caller does not keep the slice.
func aotAllItems(ts *ThreadState, v Value) ([]Value, bool) {
	if v.O == nil || v.O == smallIntObject || v.O == floatObject || ts.visitsLook.Load() {
		return nil, false
	}
	if t := v.O.ObType; t != &PyList_Type && t != &PyTuple_Type {
		if aotIsIter(v) {
			return nil, false
		}
		l, ok := AOTListOf(ts, v)
		if !ok {
			return nil, false
		}
		v = l
	}
	return aotItems(v), true
}

// AOTMinOf is min(v, default=other) of an iterable: the first item that no
// other is less than, as min_max compares them, and other when there are none.
// ok is false for no items and a NULL other.
func AOTMinOf(ts *ThreadState, v, other Value) (Value, bool) { return aotExtreme(ts, v, other, Py_LT) }

// AOTMaxOf is max(v, default=other), the first item that no other is greater
// than.
func AOTMaxOf(ts *ThreadState, v, other Value) (Value, bool) { return aotExtreme(ts, v, other, Py_GT) }

func aotExtreme(ts *ThreadState, v, other Value, op int) (Value, bool) {
	items, ok := aotAllItems(ts, v)
	if !ok || len(items) == 0 {
		return other, ok && !other.IsNULL()
	}
	best := items[0]
	for _, x := range items[1:] {
		better, ok := AOTCompareSafe(ts, op, x, best)
		if !ok {
			return NULL, false
		}
		if better {
			best = x
		}
	}
	return best, true
}

// AOTAnyOf is any(v) of an iterable.
func AOTAnyOf(ts *ThreadState, v Value) (r, ok bool) { return aotFindTruth(ts, v, true) }

// AOTAllOf is all(v) of an iterable.
func AOTAllOf(ts *ThreadState, v Value) (r, ok bool) {
	found, ok := aotFindTruth(ts, v, false)
	return !found, ok
}

// aotFindTruth reports whether an item of v is as true as want. The builtins
// look at no item after the first such one, so what it is does not matter.
func aotFindTruth(ts *ThreadState, v Value, want bool) (found, ok bool) {
	items, ok := aotAllItems(ts, v)
	if !ok {
		return false, false
	}
	for _, x := range items {
		truth, ok := AOTQuickTruth(x)
		if !ok {
			if aotClassOf(x) == aotOther && aotClassOfRest(x) != aotFrozenset {
				return false, false // it can have a __bool__ or a __len__
			}
			// An int beyond int64, a bytes or a frozenset.
			truth = PyObject_IsTrue(ts, x) > 0
		}
		if truth == want {
			return true, true
		}
	}
	return false, true
}

// AOTSumRange is sum(range(lo, hi, step), start). ok is false where that, or
// the sum of the first and the last item, is no int64.
func AOTSumRange(lo, hi, step, start int64) (int64, bool) {
	if step == 0 {
		return 0, false
	}
	n, ok := range_iter_length(lo, hi, step)
	if !ok || n == 0 {
		return start, ok
	}
	ends, ok := aotAddInt(lo, lo+(n-1)*step)
	if !ok {
		return 0, false
	}
	// One of n and ends is even.
	if n%2 == 0 {
		n /= 2
	} else {
		ends /= 2
	}
	sum, ok := mulInt64(n, ends)
	if !ok {
		return 0, false
	}
	return aotAddInt(sum, start)
}

// aotAddInt is a + b, when it fits in an int64.
func aotAddInt(a, b int64) (int64, bool) {
	c := a + b
	return c, (c > a) == (b > 0)
}

// AOTRound is round(x) of a float: the nearest int, of two the even one. ok is
// false where that is no int64.
func AOTRound(x float64) (int64, bool) { return AOTFloatToInt(math.RoundToEven(x)) }

// AOTRoundDigits is round(x, n) of a float.
func AOTRoundDigits(ts *ThreadState, x float64, n int64) (float64, bool) {
	r, ok := aotDone(ts, float___round___impl(ts, MakeFloat(x), MakeInt(n)))
	if !ok {
		return 0, false
	}
	return AOTAsFloat(r)
}

// AOTDivmod is divmod(a, b) of ints, floats and bools.
func AOTDivmod(ts *ThreadState, a, b Value) (Value, bool) {
	if aotClassOf(a) != aotNumber || aotClassOf(b) != aotNumber {
		return NULL, false
	}
	return aotDone(ts, PyNumber_Divmod(ts, a, b))
}

// AOTPowMod is pow(a, b, m) of ints, for b >= 0 and m > 0.
func AOTPowMod(a, b, m int64) (int64, bool) {
	if b < 0 || m <= 0 {
		return 0, false
	}
	base, mod := a%m, uint64(m)
	if base < 0 {
		base += m
	}
	x, r := uint64(base), 1%mod
	for ; b != 0; b >>= 1 {
		if b&1 != 0 {
			r = aotMulMod(r, x, mod)
		}
		x = aotMulMod(x, x, mod)
	}
	return int64(r), true
}

// aotMulMod is a * b % m, for a and b less than m.
func aotMulMod(a, b, m uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	_, rem := bits.Div64(hi, lo, m)
	return rem
}

// AOTIsInstance is isinstance(v, t) of a builtin type t. ok is false where
// Python code can answer for the __class__ of v.
func AOTIsInstance(ts *ThreadState, v Value, t AOTBuiltin) (r, ok bool) {
	class := aotBuiltinType(t)
	if class == nil {
		return false, false
	}
	if PyObject_TypeCheck(v, class) {
		return true, true
	}
	return false, aotClassIsType(ts, Py_TYPE(v))
}

// AOTIsInstanceOf is isinstance(v, cls) of any object cls. ok is false, with
// nothing done, where cls is neither a class whose metaclass is type nor a tuple
// of such classes, and where Python code can answer for the __class__ of v.
func AOTIsInstanceOf(ts *ThreadState, v, cls Value) (r, ok bool) {
	tp := Py_TYPE(v)
	switch {
	case PyType_CheckExact(cls):
		if PyType_IsSubtype(tp, asType(cls)) {
			return true, true
		}
	case PyTuple_CheckExact(cls) && AOTCallRoom(ts):
		for i, item := range asTuple(cls).ObItem {
			if !PyType_CheckExact(item) {
				return false, false
			}
			if PyType_IsSubtype(tp, asType(item)) {
				// For each class before, v was asked for its __class__.
				return true, i == 0 || aotClassIsType(ts, tp)
			}
		}
	default:
		return false, false
	}
	return false, aotClassIsType(ts, tp)
}

// aotClassIsType reports whether the __class__ of the objects of the type tp is
// tp. object_isinstance asks it where the type is no subclass, and a class can
// have one of its own.
func aotClassIsType(ts *ThreadState, tp *TypeObject) bool {
	return isFunc(tp.TpGetattro, PyObject_GenericGetAttr) &&
		Is(_PyType_Lookup(ts, tp, _Py_ID.__class__), _PyType_Lookup(ts, &PyBaseObject_Type, _Py_ID.__class__))
}

// AOTID is id(v). ok is false, with nothing done, where an audit hook sees the
// call, and at the recursion limit.
func AOTID(ts *ThreadState, v Value) (r Value, ok bool) {
	if should_audit(ts.interp) != 0 || !AOTCallRoom(ts) {
		return NULL, false
	}
	return builtin_id_of(v), true
}

// aotBuiltinType returns the type that is the builtin b, or nil.
func aotBuiltinType(b AOTBuiltin) *TypeObject {
	switch b {
	case AOTBuiltinBool:
		return &PyBool_Type
	case AOTBuiltinFloat:
		return &PyFloat_Type
	case AOTBuiltinInt:
		return &PyLong_Type
	case AOTBuiltinRange:
		return &PyRange_Type
	case AOTBuiltinStr:
		return &PyUnicode_Type
	case AOTBuiltinSuper:
		return &PySuper_Type
	}
	return nil
}
