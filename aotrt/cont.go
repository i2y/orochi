package aotrt

import "github.com/i2y/orochi/internal/vm"

// The operations of compiled code on containers. The arguments that the
// comments call a list, a tuple, a dict or a set are of exactly that type.
//
// None of them runs Python code, raises or lets another thread run. Where the
// interpreter would do one of the three, the result ok (or the only result)
// is false and nothing is done, and compiled code stops before the
// instruction. So both kinds of compiled functions use them.

// Same is what an operation on a container finds for two items or keys:
// whether they are one object or equal.
func Same(ts *Thread, a, b Value) (eq, ok bool) { return vm.AOTSame(ts, a, b) }

// CompareSafe is the comparison op (CmpLt, ...) of a and b, where ok is false
// when one of them is no exact int, float, bool, None, str, bytes, or tuple
// or list of these.
func CompareSafe(ts *Thread, op int, a, b Value) (r, ok bool) {
	return vm.AOTCompareSafe(ts, op, a, b)
}

// ListPush is v.append(x) of the list v.
func ListPush(ts *Thread, v, x Value) bool { return vm.AOTListPush(ts, v, x) }

// ListPop removes item index of the list v, which v.pop(index) returns.
func ListPop(ts *Thread, v Value, index int64) bool { return vm.AOTListPop(ts, v, index) }

// ListDelete is del v[index] of the list v.
func ListDelete(ts *Thread, v Value, index int64) bool { return vm.AOTListDelete(ts, v, index) }

// ListInsert is v.insert(index, x) of the list v.
func ListInsert(ts *Thread, v Value, index int64, x Value) bool {
	return vm.AOTListInsert(ts, v, index, x)
}

// ListExtend is v.extend(seq) of the list v and a list or tuple.
func ListExtend(ts *Thread, v, seq Value) bool { return vm.AOTListExtend(ts, v, seq) }

// ListClear is v.clear() of the list v.
func ListClear(v Value) { vm.AOTListClear(v) }

// ListReverse is v.reverse() of the list v.
func ListReverse(v Value) { vm.AOTListReverse(v) }

// ListRemove is v.remove(x) of the list v.
func ListRemove(ts *Thread, v, x Value) bool { return vm.AOTListRemove(ts, v, x) }

// ListSort is v.sort(reverse=reverse) of the list v, whose items are all
// numbers, strs or bytes, or all tuples of these.
func ListSort(ts *Thread, v Value, reverse bool) bool { return vm.AOTListSort(ts, v, reverse) }

// The iterables of the functions below are lists, tuples, dicts, sets,
// frozensets and strs, the views of dicts, ranges, and the iterators of Next.

// Sorted is sorted(seq, reverse=reverse) of an iterable that is no iterator;
// see ListSort.
func Sorted(ts *Thread, seq Value, reverse bool) (Value, bool) {
	return vm.AOTSorted(ts, seq, reverse)
}

// ListOf is list(v) of an iterable.
func ListOf(ts *Thread, v Value) (Value, bool) { return vm.AOTListOf(ts, v) }

// TupleFrom is tuple(v) of an iterable.
func TupleFrom(ts *Thread, v Value) (Value, bool) { return vm.AOTTupleOf(ts, v) }

// Sum is sum(v, start) of an iterable that is no iterator, whose items are
// ints, floats and bools, and an int or a float.
func Sum(ts *Thread, v, start Value) (Value, bool) { return vm.AOTSum(ts, v, start) }

// Enumerate is enumerate(v, start) of an iterable.
func Enumerate(ts *Thread, v Value, start int64) (Value, bool) { return vm.AOTEnumerate(ts, v, start) }

// Zip is zip(vs...) of iterables.
func Zip(ts *Thread, vs ...Value) (Value, bool) { return vm.AOTZip(ts, vs...) }

// ListReversed is reversed(v) of the list v.
func ListReversed(ts *Thread, v Value) Value { return vm.AOTListReversed(ts, v) }

// ListSlice is v[start:stop:step] of the list v. The bounds that a slice
// leaves out are 0 and MaxInt64, or MaxInt64 and MinInt64 with a negative
// step.
func ListSlice(ts *Thread, v Value, start, stop, step int64) (Value, bool) {
	return vm.AOTListSlice(ts, v, start, stop, step)
}

// ListSetSlice is v[start:stop] = seq of the list v and a list or tuple.
func ListSetSlice(ts *Thread, v Value, start, stop int64, seq Value) bool {
	return vm.AOTListSetSlice(ts, v, start, stop, seq)
}

// ListSetSteps is v[start:stop:step] = seq.
func ListSetSteps(ts *Thread, v Value, start, stop, step int64, seq Value) bool {
	return vm.AOTListSetSteps(ts, v, start, stop, step, seq)
}

// ListDelSlice is del v[start:stop] of the list v.
func ListDelSlice(ts *Thread, v Value, start, stop int64) bool {
	return vm.AOTListDelSlice(ts, v, start, stop)
}

// ListConcat is a + b of two lists.
func ListConcat(ts *Thread, a, b Value) (Value, bool) { return vm.AOTListConcat(ts, a, b) }

// ListRepeat is v * n of the list v.
func ListRepeat(ts *Thread, v Value, n int64) (Value, bool) { return vm.AOTListRepeat(ts, v, n) }

// ListRepeatInPlace is v *= n of the list v.
func ListRepeatInPlace(ts *Thread, v Value, n int64) bool {
	return vm.AOTListRepeatInPlace(ts, v, n)
}

// TupleSlice is v[start:stop:step] of the tuple v; see ListSlice.
func TupleSlice(ts *Thread, v Value, start, stop, step int64) (Value, bool) {
	return vm.AOTTupleSlice(ts, v, start, stop, step)
}

// TupleConcat is a + b of two tuples.
func TupleConcat(ts *Thread, a, b Value) (Value, bool) { return vm.AOTTupleConcat(ts, a, b) }

// TupleRepeat is v * n of the tuple v.
func TupleRepeat(ts *Thread, v Value, n int64) (Value, bool) { return vm.AOTTupleRepeat(ts, v, n) }

// SeqHas is x in seq of a list or tuple.
func SeqHas(ts *Thread, seq, x Value) (r, ok bool) { return vm.AOTSeqHas(ts, seq, x) }

// SeqIndex is seq.index(x) of a list or tuple.
func SeqIndex(ts *Thread, seq, x Value) (index int64, ok bool) { return vm.AOTSeqIndex(ts, seq, x) }

// SeqCount is seq.count(x) of a list or tuple.
func SeqCount(ts *Thread, seq, x Value) (n int64, ok bool) { return vm.AOTSeqCount(ts, seq, x) }

// DictFind looks key up in the dict d: its value, and whether d has it.
func DictFind(ts *Thread, d, key Value) (v Value, found, ok bool) { return vm.AOTDictFind(ts, d, key) }

// DictLen is len(d) of the dict d.
func DictLen(d Value) int64 { return vm.AOTDictLen(d) }

// DictStore is d[key] = v of the dict d.
func DictStore(ts *Thread, d, key, v Value) bool { return vm.AOTDictStore(ts, d, key, v) }

// DictDelete is del d[key] of the dict d.
func DictDelete(ts *Thread, d, key Value) bool { return vm.AOTDictDelete(ts, d, key) }

// DictUpdate is d.update(e) of two dicts.
func DictUpdate(ts *Thread, d, e Value) bool { return vm.AOTDictUpdate(ts, d, e) }

// DictClear is d.clear() of the dict d.
func DictClear(d Value) bool { return vm.AOTDictClear(d) }

// DictCopy is d.copy() of the dict d.
func DictCopy(ts *Thread, d Value) (Value, bool) { return vm.AOTDictCopy(ts, d) }

// DictFrom is dict(d) of the dict d.
func DictFrom(ts *Thread, d Value) (Value, bool) { return vm.AOTDictFrom(ts, d) }

// DictKeys, DictValues and DictItems are the views of the dict d.
func DictKeys(ts *Thread, d Value) Value   { return vm.AOTDictKeys(ts, d) }
func DictValues(ts *Thread, d Value) Value { return vm.AOTDictValues(ts, d) }
func DictItems(ts *Thread, d Value) Value  { return vm.AOTDictItems(ts, d) }

// DictOf is the dict of items: a key, its value, the next key and so on.
func DictOf(ts *Thread, items ...Value) (Value, bool) { return vm.AOTDictOf(ts, items...) }

// SetHas is key in s of a set or frozenset.
func SetHas(ts *Thread, s, key Value) (r, ok bool) { return vm.AOTSetHas(ts, s, key) }

// SetPut is s.add(key) of the set s.
func SetPut(ts *Thread, s, key Value) bool { return vm.AOTSetPut(ts, s, key) }

// SetUpdate is s.update(v) of the set s and a list, tuple, set or frozenset.
func SetUpdate(ts *Thread, s, v Value) bool { return vm.AOTSetUpdate(ts, s, v) }

// SetLen is len(s) of a set or frozenset.
func SetLen(s Value) int64 { return vm.AOTSetLen(s) }

// SetDiscard is s.discard(key) of the set s.
func SetDiscard(ts *Thread, s, key Value) bool {
	_, ok := vm.AOTSetDiscard(ts, s, key)
	return ok
}

// SetRemove is s.remove(key) of the set s, false where s does not have the key.
func SetRemove(ts *Thread, s, key Value) bool {
	found, ok := vm.AOTSetDiscard(ts, s, key)
	return found && ok
}

// SetClear is s.clear() of the set s.
func SetClear(s Value) { vm.AOTSetClear(s) }

// SetOf is the set of items.
func SetOf(ts *Thread, items ...Value) (Value, bool) { return vm.AOTSetOf(ts, items...) }

// SetFrom is set(v) of an iterable that is no iterator.
func SetFrom(ts *Thread, v Value) (Value, bool) { return vm.AOTSetFrom(ts, v) }

// The results of a step of an iterator.
const (
	IterItem = vm.AOTIterItem // there is an item
	IterEnd  = vm.AOTIterEnd  // the iterator is exhausted
	IterStop = vm.AOTIterStop // the interpreter has to make the step
)

// IterOf is iter(v) of a dict, a view of a dict, a set, a frozenset, a str, a
// list or a tuple: the iterator object of the interpreter.
func IterOf(ts *Thread, v Value) (Value, bool) { return vm.AOTIterOf(ts, v) }

// Next is the step of an iterator that IterOf returned, of a range_iterator,
// or of an enumerate or a zip of these.
func Next(ts *Thread, it Value) (v Value, state int) { return vm.AOTNext(ts, it) }

// PairNext is Next for an enumerate, a zip of two iterators and the iterator
// of the items of a dict. It returns the two items of the tuple.
func PairNext(ts *Thread, it Value) (a, b Value, state int) { return vm.AOTPairNext(ts, it) }

// DictNext is the step of an iterator of a dict, over its keys, values or
// items: the next key and its value.
func DictNext(it Value) (k, v Value, state int) { return vm.AOTDictNext(it) }

// SetNext is the step of the iterator of a set or a frozenset.
func SetNext(it Value) (v Value, state int) { return vm.AOTSetNext(it) }

// KeyNext and ValueNext are DictNext for an iterator over keys and one over
// values.
func KeyNext(it Value) (k Value, state int) {
	k, _, state = vm.AOTDictNext(it)
	return k, state
}
func ValueNext(it Value) (v Value, state int) {
	_, v, state = vm.AOTDictNext(it)
	return v, state
}

// SeqNext is the next item of the iterator of the list or tuple seq at index;
// ok is false at its end.
func SeqNext(seq Value, index int64) (x Value, ok bool) { return vm.AOTSeqNext(seq, index) }

// EnumOf is the enumerate at the number n of the iterator of the list or tuple
// seq at index, and SetEnum writes it to register i of the frame.
func EnumOf(n int64, seq Value, index int64) Value { return vm.AOTEnumOf(n, seq, index) }
func SetEnum(f *Frame, i int, n int64, seq Value, index int64) {
	vm.AOTSetValue(f, i, vm.AOTEnumOf(n, seq, index))
}

// ZipOf is the zip of the iterators of the lists or tuples a at i and b at j,
// and SetZip writes it to register reg of the frame.
func ZipOf(a Value, i int64, b Value, j int64) Value { return vm.AOTZipOf(a, i, b, j) }
func SetZip(f *Frame, reg int, a Value, i int64, b Value, j int64) {
	vm.AOTSetValue(f, reg, vm.AOTZipOf(a, i, b, j))
}

// IterOfAny is iter(v) of any object; ok is false where the interpreter has to
// make the iterator.
func IterOfAny(ts *Thread, v Value) (Value, bool) { return vm.AOTIterOfAny(ts, v) }

// SetPair writes the tuple of a and b to register i of the frame.
func SetPair(f *Frame, i int, a, b Value) { vm.AOTSetValue(f, i, vm.AOTBuildTuple(a, b)) }

// RangeOf is the range of the ints start, stop and step.
func RangeOf(ts *Thread, start, stop, step int64) Value { return vm.AOTRangeOf(ts, start, stop, step) }

// RangeIterOf is the iterator of a range whose next int is next, with length
// ints left.
func RangeIterOf(next, step, length int64) Value { return vm.AOTRangeIterOf(next, step, length) }

// RangeReversed is the next int, the step and the length of the iterator of
// reversed(range(start, stop, step)).
func RangeReversed(ts *Thread, start, stop, step int64) (next, by, length int64, ok bool) {
	return vm.AOTRangeReversed(ts, start, stop, step)
}

// DictOfPairs is dict(v) of an iterable of pairs, tuples or lists.
func DictOfPairs(ts *Thread, v Value) (Value, bool) { return vm.AOTDictOfPairs(ts, v) }

// IterBack takes the last step of the iterator it, of a dict, a set or
// ListReversed, back: the item that DictNext, SetNext or Next returned is the
// next one again.
func IterBack(it Value) { vm.AOTIterBack(it) }

// MethodOf returns the method of the type list, tuple, dict or set, as
// LoadMethod puts it into its register.
func MethodOf(ts *Thread, typ, name string) Value { return vm.AOTMethodOf(ts, typ, name) }
