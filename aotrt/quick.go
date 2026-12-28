package aotrt

import "github.com/i2y/orochi/internal/vm"

// Operations on values of unknown type that run no Python code, raise
// nothing and need no frame, for frameless code, and before a generic
// operation. ok is false, with nothing done, for the values that they do not
// cover.

// QuickBinary is a op b (OpAdd, ..., in-place ones too) of two ints of up to a
// thousand bits, of two floats, or of an int of 64 bits and a float. ok is
// false where the interpreter raises, for two NaNs, whose result depends on
// their order in the machine code, and for an int / int past 2**53.
func QuickBinary(op Op, a, b Value) (r Value, ok bool) { return vm.AOTQuickBinary(op, a, b) }

// QuickCompare is the comparison op (CmpLt, ...) of two ints, two floats, an
// int and a float, or, with CmpEq and CmpNe, two strs.
func QuickCompare(op int, a, b Value) (r, ok bool) { return vm.AOTQuickCompare(op, a, b) }

// AsNumber returns the float that v is, or the float that equals the int v, and
// whether v is one of these: of ints, one of at most 53 bits.
func AsNumber(v Value) (float64, bool) { return vm.AOTAsNumber(v) }

// QuickNegative is -v, and QuickAbs is abs(v), of an int and of a float.
func QuickNegative(v Value) (r Value, ok bool) { return vm.AOTQuickNegative(v) }
func QuickAbs(v Value) (r Value, ok bool)      { return vm.AOTQuickAbs(v) }

// QuickInt is int(v), and QuickFloat is float(v), of an int, a bool, a float
// and a str; ok is false where the interpreter raises, and for an int past
// int64.
func QuickInt(ts *Thread, v Value) (i int64, ok bool)     { return vm.AOTQuickInt(ts, v) }
func QuickFloat(ts *Thread, v Value) (x float64, ok bool) { return vm.AOTQuickFloat(ts, v) }

// QuickTruth is bool(v) of a bool, None, an int, a float, a str, an exact list,
// tuple, dict, set or frozenset, and an object whose class has no __bool__ and
// no __len__.
func QuickTruth(v Value) (r, ok bool) { return vm.AOTQuickTruth(v) }

// QuickLen is len(v) of a str and of an exact list, tuple, dict, set or
// frozenset.
func QuickLen(v Value) (n int64, ok bool) { return vm.AOTQuickLen(v) }

// QuickItem is o[k], and QuickStore o[k] = v, of an exact list or array with an
// int as the index and of an exact dict, QuickItem of an exact tuple and a str
// too.
func QuickItem(ts *Thread, o, k Value) (r Value, ok bool) { return vm.AOTQuickItem(ts, o, k) }
func QuickStore(ts *Thread, o, k, v Value) bool           { return vm.AOTQuickStore(ts, o, k, v) }

// QuickHas is x in o of an exact list, tuple, dict, set and frozenset, and of
// two strs.
func QuickHas(ts *Thread, o, x Value) (r, ok bool) { return vm.AOTQuickHas(ts, o, x) }

// QuickSeq reports whether o is an exact list or tuple of n items. QuickAt is
// the item i of such an o.
func QuickSeq(o Value, n int) bool { return vm.AOTQuickSeq(o, n) }
func QuickAt(o Value, i int) Value { return vm.AOTQuickAt(o, i) }

// QuickSetAdd adds v to an exact set.
func QuickSetAdd(ts *Thread, set, v Value) bool {
	set, ok := vm.AOTAsSet(set)
	return ok && vm.AOTSetPut(ts, set, v)
}

// QuickAttr is the LoadAttr at pc of f of the object obj, where its inline
// cache has the place of the value in the instance, or the attribute of the class
// that obj is.
func QuickAttr(f *Frame, pc int, obj Value) (v Value, ok bool) { return vm.AOTQuickAttr(f, pc, obj) }

// QuickMethod is the LoadMethod at pc of f, where its inline cache has the
// function; the object is the first argument of its call.
func QuickMethod(f *Frame, pc int, obj Value) (meth Value, ok bool) {
	return vm.AOTQuickMethod(f, pc, obj)
}

// QuickNext is Next for any object: IterStop for one whose step can run Python
// code or raise.
func QuickNext(ts *Thread, it Value) (v Value, state int) { return vm.AOTQuickNext(ts, it) }

// IsNull reports whether v is no object.
func IsNull(v Value) bool { return v.IsNULL() }

// The iterators of loops, by their fields.

// RangeIter returns a new iterator of a range of ints whose next item is
// start, followed by length-1 more, step apart (SetRangeIter).
func RangeIter(start, step, length int64) Value { return vm.AOTRangeIter(start, step, length) }

// RangeIterFields returns what RangeIter takes of the iterator v; ok is false
// when v is not an iterator of a range of int64s.
func RangeIterFields(v Value) (start, step, length int64, ok bool) {
	return vm.AOTRangeIterFields(v)
}

// SetRangeIterFields writes back into the iterator v the next item and the
// number of items that are left.
func SetRangeIterFields(v Value, start, length int64) { vm.AOTSetRangeIterFields(v, start, length) }

// ListIter returns a new iterator of the list seq whose next item is at
// index, or the exhausted one for index -1 (SetListIter).
func ListIter(seq Value, index int64) Value { return vm.AOTListIter(seq, index) }

// ListIterFields returns the list of the iterator v and the index of its next
// item (ListNext), or NULL and -1 when it is exhausted; ok is false when v
// is not the iterator of an exact list.
func ListIterFields(v Value) (seq Value, index int64, ok bool) { return vm.AOTListIterFields(v) }

// SetListIterIndex writes back into the iterator v the index of its next
// item; -1 when a step found it exhausted.
func SetListIterIndex(v Value, index int64) { vm.AOTSetListIterIndex(v, index) }

// TupleIter, TupleIterFields and SetTupleIterIndex are the same for tuples.
func TupleIter(seq Value, index int64) Value { return vm.AOTTupleIter(seq, index) }

// TupleIterFields is ListIterFields of the iterator of an exact tuple.
func TupleIterFields(v Value) (seq Value, index int64, ok bool) { return vm.AOTTupleIterFields(v) }

// SetTupleIterIndex is SetListIterIndex of the iterator of a tuple.
func SetTupleIterIndex(v Value, index int64) { vm.AOTSetTupleIterIndex(v, index) }

// AsStr returns v and whether v is an exact str.
func AsStr(v Value) (Value, bool) { return vm.AOTAsStr(v) }

// AsDict returns v and whether v is an exact dict.
func AsDict(v Value) (Value, bool) { return vm.AOTAsDict(v) }

// AsSet returns v and whether v is an exact set.
func AsSet(v Value) (Value, bool) { return vm.AOTAsSet(v) }
