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
// than, equal to or greater than b. StrFirst is the first character of v, or
// -1 of the empty str.
func StrEq(a, b Value) bool             { return vm.AOTStrEq(a, b) }
func StrIs(v Value, latin1 string) bool { return vm.AOTStrIs(v, latin1) }
func StrCompare(a, b Value) int         { return vm.AOTStrCompare(a, b) }
func StrFirst(v Value) int32            { return vm.AOTStrFirst(v) }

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

// Numbers and strs. The interpreter counts the recursion of C code in what
// follows: StrRoom reports whether it would not raise RecursionError now
// (StopCRecursion), and is tested before.
func StrRoom(ts *Thread) bool { return vm.AOTStrRoom(ts) }

// IntStr, FloatStr, BoolStr and NoneStr are str(x), repr(x), ascii(x) and
// format(x) of an int, a float, a bool and None. StrRepr and StrASCII are
// repr(v) and ascii(v) of a str.
func IntStr(i int64) Value                              { return vm.AOTIntStr(i) }
func FloatStr(ts *Thread, x float64) (r Value, ok bool) { return vm.AOTFloatStr(ts, x) }
func BoolStr(b bool) Value                              { return vm.AOTBoolStr(b) }
func NoneStr() Value                                    { return vm.AOTNoneStr() }
func StrRepr(ts *Thread, v Value) (r Value, ok bool)    { return vm.AOTStrRepr(ts, v) }
func StrASCII(ts *Thread, v Value) (r Value, ok bool)   { return vm.AOTStrASCII(ts, v) }

// SetIntStr writes str(i) to register r of f.
func SetIntStr(f *Frame, r int, i int64) { vm.AOTSetValue(f, r, vm.AOTIntStr(i)) }

// FormatSpec is format(v, spec) of an int, a float, a bool, a str or None, and
// StrPercent format % args of a str and one of these or a tuple of them; ok
// is false where the format is wrong or not for the value.
func FormatSpec(ts *Thread, v, spec Value) (r Value, ok bool) { return vm.AOTFormatSpec(ts, v, spec) }
func StrPercent(ts *Thread, format, args Value) (r Value, ok bool) {
	return vm.AOTStrPercent(ts, format, args)
}

// StrBuild is the str of an f-string of two or more items: strs, and ints that
// stand for their digits.
func StrBuild(ts *Thread, items []Value) (r Value, ok bool) { return vm.AOTStrBuild(ts, items) }

// StrInt is int(v), StrIntBase int(v, base) and StrFloat float(v); ok is false
// where v has no such number, or the int is past int64.
func StrInt(ts *Thread, v Value) (i int64, ok bool) { return vm.AOTStrInt(ts, v) }
func StrIntBase(ts *Thread, v Value, base int64) (i int64, ok bool) {
	return vm.AOTStrIntBase(ts, v, base)
}
func StrFloat(ts *Thread, v Value) (x float64, ok bool) { return vm.AOTStrFloat(ts, v) }

// The methods of str. The arguments are exact strs, ints, None and containers
// of these. ok is false where the method raises.

// The tests of StrTest, the methods isalpha to isascii.
const (
	IsAlpha      = vm.AOTIsAlpha
	IsAlnum      = vm.AOTIsAlnum
	IsDigit      = vm.AOTIsDigit
	IsDecimal    = vm.AOTIsDecimal
	IsNumeric    = vm.AOTIsNumeric
	IsSpace      = vm.AOTIsSpace
	IsUpper      = vm.AOTIsUpper
	IsLower      = vm.AOTIsLower
	IsTitle      = vm.AOTIsTitle
	IsPrintable  = vm.AOTIsPrintable
	IsIdentifier = vm.AOTIsIdentifier
	IsASCII      = vm.AOTIsASCII
)

// StrTest reports whether v passes the test, one of the constants above.
func StrTest(ts *Thread, v Value, test uint16) bool { return vm.AOTStrTest(ts, v, test) }

// StrUpper to StrSwapCase are the methods that change the case.
func StrUpper(ts *Thread, v Value) (r Value, ok bool)      { return vm.AOTStrUpper(ts, v) }
func StrLower(ts *Thread, v Value) (r Value, ok bool)      { return vm.AOTStrLower(ts, v) }
func StrTitle(ts *Thread, v Value) (r Value, ok bool)      { return vm.AOTStrTitle(ts, v) }
func StrCapitalize(ts *Thread, v Value) (r Value, ok bool) { return vm.AOTStrCapitalize(ts, v) }
func StrCaseFold(ts *Thread, v Value) (r Value, ok bool)   { return vm.AOTStrCaseFold(ts, v) }
func StrSwapCase(ts *Thread, v Value) (r Value, ok bool)   { return vm.AOTStrSwapCase(ts, v) }

// StrStrip, StrStripLeft and StrStripRight are strip, lstrip and rstrip of the
// characters of chars, a str or None for white space.
func StrStrip(v, chars Value) Value      { return vm.AOTStrStrip(v, chars) }
func StrStripLeft(v, chars Value) Value  { return vm.AOTStrStripLeft(v, chars) }
func StrStripRight(v, chars Value) Value { return vm.AOTStrStripRight(v, chars) }

// StrFind, StrFindLast, StrCount, StrStarts and StrEnds are find, rfind, count,
// startswith and endswith of a str between two bounds; StrStartsAny and
// StrEndsAny are the last two for a tuple.
func StrFind(v, sub Value, start, stop int64) int64 { return vm.AOTStrFind(v, sub, start, stop) }
func StrFindLast(v, sub Value, start, stop int64) int64 {
	return vm.AOTStrFindLast(v, sub, start, stop)
}
func StrCount(v, sub Value, start, stop int64) int64 { return vm.AOTStrCount(v, sub, start, stop) }
func StrStarts(v, sub Value, start, stop int64) bool { return vm.AOTStrStarts(v, sub, start, stop) }
func StrEnds(v, sub Value, start, stop int64) bool   { return vm.AOTStrEnds(v, sub, start, stop) }
func StrStartsAny(ts *Thread, v, subs Value, start, stop int64) (r, ok bool) {
	return vm.AOTStrStartsAny(ts, v, subs, start, stop)
}
func StrEndsAny(ts *Thread, v, subs Value, start, stop int64) (r, ok bool) {
	return vm.AOTStrEndsAny(ts, v, subs, start, stop)
}

// StrSplit and StrSplitRight are split and rsplit with a separator that is a
// str or None, and at most most cuts, or any number for a most below 0.
// StrSplitLines is splitlines(ends), and StrPartition and StrPartitionRight
// partition and rpartition.
func StrSplit(ts *Thread, v, sep Value, most int64) (r Value, ok bool) {
	return vm.AOTStrSplit(ts, v, sep, most)
}
func StrSplitRight(ts *Thread, v, sep Value, most int64) (r Value, ok bool) {
	return vm.AOTStrSplitRight(ts, v, sep, most)
}
func StrSplitLines(ts *Thread, v Value, ends bool) (r Value, ok bool) {
	return vm.AOTStrSplitLines(ts, v, ends)
}
func StrPartition(ts *Thread, v, sep Value) (r Value, ok bool) {
	return vm.AOTStrPartition(ts, v, sep)
}
func StrPartitionRight(ts *Thread, v, sep Value) (r Value, ok bool) {
	return vm.AOTStrPartitionRight(ts, v, sep)
}

// StrJoin is v.join(items) of a list, a tuple, a dict, a set or a str.
func StrJoin(ts *Thread, v, items Value) (r Value, ok bool) { return vm.AOTStrJoin(ts, v, items) }

// StrReplace is v.replace(old, new, most), where a most below 0 replaces all.
func StrReplace(ts *Thread, v, old, new Value, most int64) (r Value, ok bool) {
	return vm.AOTStrReplace(ts, v, old, new, most)
}

// StrRemovePrefix and StrRemoveSuffix are removeprefix and removesuffix.
func StrRemovePrefix(ts *Thread, v, sub Value) Value { return vm.AOTStrRemovePrefix(ts, v, sub) }
func StrRemoveSuffix(ts *Thread, v, sub Value) Value { return vm.AOTStrRemoveSuffix(ts, v, sub) }

// StrZeroFill is zfill(width); StrLeft, StrRight and StrCenter are ljust, rjust
// and center(width, fill), and Space is the fill that is left out.
func StrZeroFill(ts *Thread, v Value, width int64) (r Value, ok bool) {
	return vm.AOTStrZeroFill(ts, v, width)
}
func StrLeft(ts *Thread, v Value, width int64, fill Value) (r Value, ok bool) {
	return vm.AOTStrLeft(ts, v, width, fill)
}
func StrRight(ts *Thread, v Value, width int64, fill Value) (r Value, ok bool) {
	return vm.AOTStrRight(ts, v, width, fill)
}
func StrCenter(ts *Thread, v Value, width int64, fill Value) (r Value, ok bool) {
	return vm.AOTStrCenter(ts, v, width, fill)
}
func Space() Value { return vm.AOTSpace() }

// StrExpandTabs is expandtabs(size), and StrTranslate translate(table) of a
// dict.
func StrExpandTabs(ts *Thread, v Value, size int64) (r Value, ok bool) {
	return vm.AOTStrExpandTabs(ts, v, size)
}
func StrTranslate(ts *Thread, v, table Value) (r Value, ok bool) {
	return vm.AOTStrTranslate(ts, v, table)
}

// StrFormat is format.format(*args) of ints, floats, bools, None and strs; ok
// is also false for a format with the names, attributes or items of a field.
func StrFormat(ts *Thread, format Value, args ...Value) (r Value, ok bool) {
	return vm.AOTStrFormat(ts, format, args...)
}
