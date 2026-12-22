package aotrt

import "github.com/i2y/orochi/internal/vm"

// Operations on exact strs. They run no Python code and raise nothing: ok is
// false, with nothing done, where the interpreter raises, which then does the
// instruction. They need no frame.

// StrEmpty is the empty str.
func StrEmpty() Value { return vm.AOTStrEmpty() }

// StrLen is len(v), and StrTruth whether v is not empty.
func StrLen(v Value) int64  { return vm.AOTStrLen(v) }
func StrTruth(v Value) bool { return vm.AOTStrTruth(v) }

// StrItem is v[index]; ok is false for an index out of range.
func StrItem(ts *Thread, v Value, index int64) (r Value, ok bool) {
	return vm.AOTStrItem(ts, v, index)
}

// StrSub is v[start:stop], and StrSlice v[start:stop:step] where the
// bounds that are left out are those of SliceStart and SliceStop. ok is false
// for a step of 0, and where there is no memory.
func StrSub(v Value, start, stop int64) Value { return vm.AOTStrSub(v, start, stop) }
func StrSlice(ts *Thread, v Value, start, stop, step int64) (r Value, ok bool) {
	return vm.AOTStrSlice(ts, v, start, stop, step)
}

// SliceStart and SliceStop are what stands for a bound that is left out of a
// slice with the step step. SetSlice writes slice(start, stop, step) to
// register i of f.
func SliceStart(step int64) int64 { return vm.AOTSliceStart(step) }
func SliceStop(step int64) int64  { return vm.AOTSliceStop(step) }
func SetSlice(f *Frame, i int, start, stop, step int64) {
	vm.AOTSetSlice(f, i, start, stop, step)
}

// StrConcat is a + b and a += b, and StrRepeat v * n; ok is false where the
// result is too large.
func StrConcat(ts *Thread, a, b Value) (r Value, ok bool) { return vm.AOTStrConcat(ts, a, b) }
func StrRepeat(ts *Thread, v Value, n int64) (r Value, ok bool) {
	return vm.AOTStrRepeat(ts, v, n)
}

// StrEq is a == b. StrIs is v == c for a constant c of Latin-1 characters,
// given as their bytes. StrCompare is negative, 0 or positive as a is less
// than, equal to or greater than b.
func StrEq(a, b Value) bool             { return vm.AOTStrEq(a, b) }
func StrIs(v Value, latin1 string) bool { return vm.AOTStrIs(v, latin1) }
func StrCompare(a, b Value) int         { return vm.AOTStrCompare(a, b) }

// StrHas is sub in v. StrHasByte is the same for a constant v of ASCII
// characters: the characters 0 to 63 and 64 to 127 that it has are the bits of
// lo and hi.
func StrHas(ts *Thread, v, sub Value) bool { return vm.AOTStrHas(ts, v, sub) }
func StrHasByte(ts *Thread, v, sub Value, lo, hi uint64) bool {
	return vm.AOTStrHasByte(ts, v, sub, lo, hi)
}

// Chr is chr(i); ok is false where i is no code point.
func Chr(ts *Thread, i int64) (r Value, ok bool) { return vm.AOTChr(ts, i) }

// StrNext is the step of the iterator of the str v whose next character is at
// index, or -1 when it is exhausted: the character, or ok false at the end.
func StrNext(ts *Thread, v Value, index int64) (r Value, ok bool) { return vm.AOTStrNext(ts, v, index) }

// StrIter, StrIterFields and SetStrIterIndex are for a str what ListIter,
// ListIterFields and SetListIterIndex are for a list. SetStrIter writes the
// iterator to register i of f.
func StrIter(seq Value, index int64) Value { return vm.AOTStrIter(seq, index) }
func StrIterFields(v Value) (seq Value, index int64, ok bool) {
	return vm.AOTStrIterFields(v)
}
func SetStrIterIndex(v Value, index int64) { vm.AOTSetStrIterIndex(v, index) }
func SetStrIter(f *Frame, i int, seq Value, index int64) {
	vm.AOTSetStrIter(f, i, seq, index)
}
