package aotrt

import "github.com/i2y/orochi/internal/vm"

// Operations on values of unknown type that run no Python code, raise
// nothing and need no frame, for frameless code, and before a generic
// operation. ok is false, with nothing done, for the values that they do not
// cover.

// QuickBinary is a op b (OpAdd, ..., in-place ones too) of two ints whose
// result fits in an int64, of two floats, or of an int and a float. ok is
// false where the interpreter raises, for two NaNs, whose result depends on
// their order in the machine code, and for an int / int past 2**53.
func QuickBinary(op Op, a, b Value) (r Value, ok bool) { return vm.AOTQuickBinary(op, a, b) }

// QuickCompare is the comparison op (CmpLt, ...) of two ints, two floats, an
// int and a float, or, with CmpEq and CmpNe, two strs.
func QuickCompare(op int, a, b Value) (r, ok bool) { return vm.AOTQuickCompare(op, a, b) }

// QuickTruth is bool(v) of a bool, None, an int, a float, a str, and an exact
// list, tuple, dict, set or frozenset.
func QuickTruth(v Value) (r, ok bool) { return vm.AOTQuickTruth(v) }

// QuickLen is len(v) of a str and of an exact list, tuple, dict, set or
// frozenset.
func QuickLen(v Value) (n int64, ok bool) { return vm.AOTQuickLen(v) }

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
