package aotrt

import "github.com/i2y/orochi/internal/vm"

// The operations of compiled code on exact bytes and bytearrays
// (internal/vm/aot_bytes.go). None runs Python code; ok is false, with nothing
// done, where the interpreter raises, and for a bytearray that changes its size
// while memoryviews of it are there.

// AsBytes returns v and whether v is an exact bytes, and AsByteArray an exact
// bytearray. ArgBytes and ArgByteArray are the guards of parameters of these
// types (Func.Args).
func AsBytes(v Value) (Value, bool)     { return vm.AOTAsBytes(v) }
func AsByteArray(v Value) (Value, bool) { return vm.AOTAsByteArray(v) }

const (
	ArgBytes     = vm.AOTArgBytes
	ArgByteArray = vm.AOTArgByteArray
)

// BytesLen is len(v) of bytes, and ByteArrayLen of a bytearray. In the
// functions of both types v can be either.
func BytesLen(v Value) int64     { return vm.AOTBytesLen(v) }
func ByteArrayLen(v Value) int64 { return vm.AOTByteArrayLen(v) }

// BytesItem and ByteArrayItem are v[index], and ByteArrayStore is v[index] = i,
// false for an index out of range and an i that is no byte.
func BytesItem(v Value, index int64) (i int64, ok bool)     { return vm.AOTBytesItem(v, index) }
func ByteArrayItem(v Value, index int64) (i int64, ok bool) { return vm.AOTByteArrayItem(v, index) }
func ByteArrayStore(v Value, index, i int64) bool           { return vm.AOTByteArrayStore(v, index, i) }

// BytesSlice is v[start:stop:step], where SliceStart and SliceStop stand for
// the bounds that are left out.
func BytesSlice(ts *Thread, v Value, start, stop, step int64) (r Value, ok bool) {
	return vm.AOTBytesSlice(ts, v, start, stop, step)
}

// BytesConcat is a + b, of the type of a, and BytesRepeat v * n.
func BytesConcat(ts *Thread, a, b Value) (r Value, ok bool)       { return vm.AOTBytesConcat(ts, a, b) }
func BytesRepeat(ts *Thread, v Value, n int64) (r Value, ok bool) { return vm.AOTBytesRepeat(ts, v, n) }

// ByteArrayExtend is v += b and v.extend(b), ByteArrayAppend v.append(i),
// ByteArrayPop v.pop(index) and ByteArrayClear v.clear().
func ByteArrayExtend(ts *Thread, v, b Value) bool       { return vm.AOTByteArrayExtend(ts, v, b) }
func ByteArrayAppend(ts *Thread, v Value, i int64) bool { return vm.AOTByteArrayAppend(ts, v, i) }
func ByteArrayPop(ts *Thread, v Value, index int64) bool {
	return vm.AOTByteArrayPop(ts, v, index)
}
func ByteArrayClear(ts *Thread, v Value) bool { return vm.AOTByteArrayClear(ts, v) }

// BytesEq is a == b, and BytesCompare is negative, 0 or positive as a is less
// than, equal to or greater than b.
func BytesEq(a, b Value) bool     { return vm.AOTBytesEq(a, b) }
func BytesCompare(a, b Value) int { return vm.AOTBytesCompare(a, b) }

// BytesHas is sub in v, and BytesHasInt i in v, where ok is false for an i that
// is no byte.
func BytesHas(v, sub Value) bool                { return vm.AOTBytesHas(v, sub) }
func BytesHasInt(v Value, i int64) (r, ok bool) { return vm.AOTBytesHasInt(v, i) }

// BytesNext and ByteArrayNext are the step of the iterator of v whose next byte
// is at index, or -1 when it is exhausted: ok is false at the end. BytesIter,
// SetBytesIter, BytesIterFields and SetBytesIterIndex are for both types what
// ListIter, SetListIter, ListIterFields and SetListIterIndex are for a list.
func BytesNext(v Value, index int64) (i int64, ok bool)     { return vm.AOTBytesNext(v, index) }
func ByteArrayNext(v Value, index int64) (i int64, ok bool) { return vm.AOTByteArrayNext(v, index) }
func BytesIter(seq Value, index int64) Value                { return vm.AOTBytesIter(seq, index) }
func SetBytesIter(f *Frame, i int, seq Value, index int64)  { vm.AOTSetBytesIter(f, i, seq, index) }
func BytesIterFields(v Value) (seq Value, index int64, ok bool) {
	return vm.AOTBytesIterFields(v)
}
func SetBytesIterIndex(v Value, index int64) { vm.AOTSetBytesIterIndex(v, index) }

// BytesOf is bytes(x) and ByteArrayOf bytearray(x) of an int, a bytes, a
// bytearray, or a list or a tuple of ints.
func BytesOf(ts *Thread, x Value) (r Value, ok bool)     { return vm.AOTBytesOf(ts, x) }
func ByteArrayOf(ts *Thread, x Value) (r Value, ok bool) { return vm.AOTByteArrayOf(ts, x) }

// BytesFind, BytesFindLast, BytesCount, BytesStarts and BytesEnds are find,
// rfind, count, startswith and endswith of bytes or a bytearray between two
// bounds.
func BytesFind(v, sub Value, start, stop int64) int64 { return vm.AOTBytesFind(v, sub, start, stop) }
func BytesFindLast(v, sub Value, start, stop int64) int64 {
	return vm.AOTBytesFindLast(v, sub, start, stop)
}
func BytesCount(v, sub Value, start, stop int64) int64 { return vm.AOTBytesCount(v, sub, start, stop) }
func BytesStarts(v, sub Value, start, stop int64) bool { return vm.AOTBytesStarts(v, sub, start, stop) }
func BytesEnds(v, sub Value, start, stop int64) bool   { return vm.AOTBytesEnds(v, sub, start, stop) }

// BytesJoin is v.join(items) of bytes and a list or a tuple.
func BytesJoin(ts *Thread, v, items Value) (r Value, ok bool) { return vm.AOTBytesJoin(ts, v, items) }

// BytesUpper to BytesReplace are the methods of these names of exact bytes,
// whose arguments are exact bytes too: BytesStrip, BytesSplit and
// BytesSplitRight also take None for white space, and most is -1 for all. ok is
// false for an empty separator and a result that is too large.
func BytesUpper(ts *Thread, v Value) (r Value, ok bool)     { return vm.AOTBytesUpper(ts, v) }
func BytesLower(ts *Thread, v Value) (r Value, ok bool)     { return vm.AOTBytesLower(ts, v) }
func BytesHex(ts *Thread, v Value) (r Value, ok bool)       { return vm.AOTBytesHex(ts, v) }
func BytesStrip(ts *Thread, v, set Value) Value             { return vm.AOTBytesStrip(ts, v, set) }
func BytesStripLeft(ts *Thread, v, set Value) Value         { return vm.AOTBytesStripLeft(ts, v, set) }
func BytesStripRight(ts *Thread, v, set Value) Value        { return vm.AOTBytesStripRight(ts, v, set) }
func BytesRemovePrefix(ts *Thread, v, sub Value) Value      { return vm.AOTBytesRemovePrefix(ts, v, sub) }
func BytesRemoveSuffix(ts *Thread, v, sub Value) Value      { return vm.AOTBytesRemoveSuffix(ts, v, sub) }
func BytesPartition(ts *Thread, v, sep Value) (Value, bool) { return vm.AOTBytesPartition(ts, v, sep) }
func BytesPartitionRight(ts *Thread, v, sep Value) (Value, bool) {
	return vm.AOTBytesPartitionRight(ts, v, sep)
}
func BytesSplit(ts *Thread, v, sep Value, most int64) (r Value, ok bool) {
	return vm.AOTBytesSplit(ts, v, sep, most)
}
func BytesSplitRight(ts *Thread, v, sep Value, most int64) (r Value, ok bool) {
	return vm.AOTBytesSplitRight(ts, v, sep, most)
}
func BytesSplitLines(ts *Thread, v Value, ends bool) (r Value, ok bool) {
	return vm.AOTBytesSplitLines(ts, v, ends)
}
func BytesReplace(ts *Thread, v, old, new Value, most int64) (r Value, ok bool) {
	return vm.AOTBytesReplace(ts, v, old, new, most)
}

// The encodings of StrEncode, encode of a str, and BytesDecode, decode of bytes
// or a bytearray, whose errors are the interpreter's.
const (
	UTF8   = vm.AOTUTF8
	ASCII  = vm.AOTASCII
	Latin1 = vm.AOTLatin1
)

func StrEncode(ts *Thread, v Value, encoding int) (r Value, ok bool) {
	return vm.AOTStrEncode(ts, v, encoding)
}
func BytesDecode(ts *Thread, v Value, encoding int) (r Value, ok bool) {
	return vm.AOTBytesDecode(ts, v, encoding)
}
