package vm

import (
	"bytes"
	"sync/atomic"
	"unicode/utf8"
)

// The operations of compiled code on exact bytes and bytearrays. As those on
// strs (aot_str.go) they run no Python code and raise nothing: where the
// interpreter would raise, or call an object that is neither, ok is false with
// nothing done, and compiled code leaves the instruction to the interpreter. A
// result is the object that the interpreter's is, the shared ones too.
//
// None of them looks at the eval breaker, as those on lists do not
// (aot_cont.go).
//
// orochi: none of this is CPython's.

// aotOctets returns the bytes of v, which the caller reads before anything else
// happens.
func aotOctets(v Value) []byte {
	if v.O.ObType == &PyBytes_Type {
		return ucsSlice[uint8](asBytes(v).obSval)
	}
	return PyByteArray_AS_STRING(v)
}

// aotIsBytes reports whether v is an exact bytes or bytearray.
func aotIsBytes(v Value) bool { return PyBytes_CheckExact(v) || PyByteArray_CheckExact(v) }

// AOTBytesLen is len(v) of bytes and AOTByteArrayLen that of a bytearray.
func AOTBytesLen(v Value) int64     { return int64(len(asBytes(v).obSval)) }
func AOTByteArrayLen(v Value) int64 { return int64(_PyByteArray_CAST(v).ob_size) }

// AOTBytesItem is v[index] of bytes and AOTByteArrayItem that of a bytearray;
// ok is false for an index out of range. The interpreter has to do what
// AOTByteArrayItem and AOTByteArrayStore are asked for when the bytearray has
// no memory of its own (lent), where ok is false too: the bounds check of
// ob_bytes, which Go makes in any case, finds that out. It is rare, since
// extend lends nothing in a program with compiled functions.
func AOTBytesItem(v Value, index int64) (i int64, ok bool) {
	s := asBytes(v).obSval
	if index < 0 {
		index += int64(len(s))
	}
	if uint64(index) >= uint64(len(s)) {
		return 0, false
	}
	return int64(s[index]), true
}
func AOTByteArrayItem(v Value, index int64) (i int64, ok bool) {
	b := _PyByteArray_CAST(v)
	if index < 0 {
		index += int64(b.ob_size)
	}
	p := b.ob_start + int(index)
	if uint64(index) >= uint64(b.ob_size) || uint(p) >= uint(len(b.ob_bytes)) {
		return 0, false
	}
	return int64(b.ob_bytes[p]), true
}

// AOTByteArrayStore is v[index] = i; ok is false for an index out of range and
// for an i that is no byte.
func AOTByteArrayStore(v Value, index, i int64) bool {
	b := _PyByteArray_CAST(v)
	if index < 0 {
		index += int64(b.ob_size)
	}
	p := b.ob_start + int(index)
	if uint64(index) >= uint64(b.ob_size) || uint64(i) > 255 || uint(p) >= uint(len(b.ob_bytes)) {
		return false
	}
	b.ob_bytes[p] = byte(i)
	return true
}

// AOTBytesSlice is v[start:stop:step] of bytes or a bytearray, where the bounds
// that are left out are those of AOTSliceStart and AOTSliceStop; ok is false
// for a step of 0, and where there is no memory.
func AOTBytesSlice(ts *ThreadState, v Value, start, stop, step int64) (Value, bool) {
	if step == 0 {
		return NULL, false
	}
	from, to, by := int(start), int(stop), max(int(step), -maxSsize)
	data := aotOctets(v)
	n := PySlice_AdjustIndices(len(data), &from, &to, by)
	if PyByteArray_CheckExact(v) {
		if n <= 0 {
			return aotDone(ts, PyByteArray_FromStringAndSize(ts, nil, 0))
		}
		if by == 1 {
			return aotDone(ts, PyByteArray_FromStringAndSize(ts, data[from:], n))
		}
		r, ok := aotDone(ts, PyByteArray_FromStringAndSize(ts, nil, n))
		if ok {
			aotEach(PyByteArray_AS_STRING(r), data, from, by)
		}
		return r, ok
	}
	switch {
	case n <= 0:
		return bytes_get_empty(), true
	case n == len(data) && by == 1:
		return v, true
	case by == 1:
		return bytesCopy(data[from : from+n]), true
	}
	r, ok := aotDone(ts, PyBytes_FromStringAndSizeNULL(ts, n))
	if ok {
		aotEach(bytesData(r), data, from, by)
	}
	return r, ok
}

// aotEach fills to with the bytes of data at start, start+step and so on.
func aotEach(to, data []byte, start, step int) {
	for i := range to {
		to[i] = data[start]
		start += step
	}
}

// AOTBytesConcat is a + b of two of bytes and bytearrays; ok is false where
// the result is too large.
func AOTBytesConcat(ts *ThreadState, a, b Value) (Value, bool) {
	if PyBytes_CheckExact(a) {
		return aotDone(ts, bytes_concat(ts, a, b))
	}
	return aotDone(ts, PyByteArray_Concat(ts, a, b))
}

// AOTBytesRepeat is v * n of bytes or a bytearray; ok is false where the
// result is too large.
func AOTBytesRepeat(ts *ThreadState, v Value, n int64) (Value, bool) {
	if PyBytes_CheckExact(v) {
		return aotDone(ts, bytes_repeat(ts, v, int(n)))
	}
	return aotDone(ts, bytearray_repeat(ts, v, int(n)))
}

// aotResize makes the bytearray v n bytes long. It is false where the
// interpreter raises, since there is no memory, and where it looks for the
// memoryviews of v: it asks the frames which of them the program still holds,
// and compiled code does not hold its variables there.
func aotResize(ts *ThreadState, v Value, n int) bool {
	return atomic.LoadInt64(&_PyByteArray_CAST(v).ob_exports) == 0 && aotDid(ts, bytearray_resize_lock_held(ts, v, n))
}

// AOTByteArrayExtend is v += b and v.extend(b) of bytes or a bytearray b; it is
// false as aotResize, and where v is b, whose own memory the interpreter holds
// then.
func AOTByteArrayExtend(ts *ThreadState, v, b Value) bool {
	more, n := aotOctets(b), PyByteArray_GET_SIZE(v)
	if v.O == b.O || n > pyByteArraySizeMax-len(more) || !aotResize(ts, v, n+len(more)) {
		return false
	}
	copy(PyByteArray_AS_STRING(v)[n:], more)
	return true
}

// AOTByteArrayAppend is v.append(i); it is false for an i that is no byte and
// where v cannot grow.
func AOTByteArrayAppend(ts *ThreadState, v Value, i int64) bool {
	n := PyByteArray_GET_SIZE(v)
	if uint64(i) > 255 || !aotResize(ts, v, n+1) {
		return false
	}
	PyByteArray_AS_STRING(v)[n] = byte(i)
	return true
}

// AOTByteArrayPop is v.pop(index) without its result, which is
// AOTByteArrayItem before; it is false where the interpreter raises, or as
// aotResize.
func AOTByteArrayPop(ts *ThreadState, v Value, index int64) bool {
	if atomic.LoadInt64(&_PyByteArray_CAST(v).ob_exports) != 0 {
		return false
	}
	_, ok := aotDone(ts, bytearray_pop_impl(ts, v, int(index)))
	return ok
}

// AOTByteArrayClear is v.clear(); it is false as aotResize.
func AOTByteArrayClear(ts *ThreadState, v Value) bool { return aotResize(ts, v, 0) }

// AOTBytesEq is a == b of two of bytes and bytearrays, and AOTBytesCompare is
// negative, 0 or positive as a is less than, equal to or greater than b.
func AOTBytesEq(a, b Value) bool     { return bytes.Equal(aotOctets(a), aotOctets(b)) }
func AOTBytesCompare(a, b Value) int { return bytes.Compare(aotOctets(a), aotOctets(b)) }

// AOTBytesHas is sub in v of two of bytes and bytearrays, and AOTBytesHasInt i
// in v, where ok is false for an i that is no byte.
func AOTBytesHas(v, sub Value) bool { return bytes.Contains(aotOctets(v), aotOctets(sub)) }
func AOTBytesHasInt(v Value, i int64) (r, ok bool) {
	return uint64(i) <= 255 && bytes.IndexByte(aotOctets(v), byte(i)) >= 0, uint64(i) <= 255
}

// AOTBytesNext is the step of the iterator of the bytes v whose next byte is
// at index, or -1 when it is exhausted: ok is false at the end.
// AOTByteArrayNext is that of a bytearray, whose length can change between the
// steps.
func AOTBytesNext(v Value, index int64) (i int64, ok bool) {
	s := asBytes(v).obSval
	if uint64(index) >= uint64(len(s)) {
		return 0, false
	}
	return int64(s[index]), true
}
func AOTByteArrayNext(v Value, index int64) (i int64, ok bool) {
	b := _PyByteArray_CAST(v)
	if uint64(index) >= uint64(b.ob_size) {
		return 0, false
	}
	if p := b.ob_start + int(index); uint(p) < uint(len(b.ob_bytes)) {
		return int64(b.ob_bytes[p]), true
	}
	return int64(b.lent.obSval[index]), true
}

// AOTBytesIter is a new iterator of the bytes or bytearray seq whose next byte
// is at index; index -1 is the exhausted iterator, which has dropped it.
func AOTBytesIter(seq Value, index int64) Value {
	if PyByteArray_CheckExact(seq) {
		it := &bytesiterobject{Object: Object{ObType: &PyByteArrayIter_Type}, it_index: int(index)}
		if index >= 0 {
			it.it_seq = _PyByteArray_CAST(seq)
		}
		return valueOf(it)
	}
	it := &striterobject{Object: Object{ObType: &PyBytesIter_Type}, itIndex: int(index), itSeq: asBytes(seq)}
	if index < 0 {
		// The step at the end leaves the index at the length.
		it.itIndex, it.itSeq = len(it.itSeq.obSval), nil
	}
	return valueOf(it)
}

// AOTSetBytesIter writes AOTBytesIter to register i of frame, and BytesIter to
// register reg of a record.
func AOTSetBytesIter(frame *AOTFrame, i int, seq Value, index int64) {
	frame.localsplus[i] = AOTBytesIter(seq, index)
}
func (r *AOTRec) BytesIter(reg int, seq Value, index int64) { r.Value(reg, AOTBytesIter(seq, index)) }

// AOTBytesIterFields returns the bytes or bytearray of the iterator v and the
// index of its next byte, or NULL and -1 when it is exhausted; ok is false
// when v is no iterator of an exact one.
func AOTBytesIterFields(v Value) (seq Value, index int64, ok bool) {
	switch {
	case v.O == nil:
		return NULL, 0, false
	case v.O.ObType == &PyBytesIter_Type:
		it := cast[striterobject](v.O)
		if it.itSeq == nil {
			return NULL, -1, true
		}
		return valueOf(it.itSeq), int64(it.itIndex), it.itSeq.ObType == &PyBytes_Type
	case v.O.ObType == &PyByteArrayIter_Type:
		it := cast[bytesiterobject](v.O)
		if it.it_seq == nil {
			return NULL, -1, true
		}
		return it.it_seq.value(), int64(it.it_index), it.it_seq.ObType == &PyByteArray_Type
	}
	return NULL, 0, false
}

// AOTSetBytesIterIndex writes back into the iterator v the index of its next
// byte; -1 when a step found it exhausted.
func AOTSetBytesIterIndex(v Value, index int64) {
	if v.O.ObType == &PyByteArrayIter_Type {
		it := cast[bytesiterobject](v.O)
		if it.it_index = int(index); index < 0 {
			it.it_seq = nil
		}
		return
	}
	it := cast[striterobject](v.O)
	if index < 0 {
		if it.itSeq != nil {
			it.itIndex = len(it.itSeq.obSval)
		}
		it.itSeq = nil
		return
	}
	it.itIndex = int(index)
}

// The constructors.

// AOTBytesOf is bytes(x) of an int, bytes, a bytearray, or a list or a tuple of
// ints, and AOTByteArrayOf bytearray(x) of these; ok is false where the
// interpreter raises, or would call a method of an item.
func AOTBytesOf(ts *ThreadState, x Value) (Value, bool) {
	switch {
	case PyBytes_CheckExact(x):
		return x, true
	case PyLong_Check(x):
		n, large := longValue(x)
		if large != nil || n < 0 {
			return NULL, false
		}
		return aotDone(ts, _PyBytes_FromSize(ts, int(n), 1))
	case !PyByteArray_CheckExact(x) && !aotAllInts(x):
		return NULL, false
	}
	return aotDone(ts, PyBytes_FromObject(ts, x))
}
func AOTByteArrayOf(ts *ThreadState, x Value) (Value, bool) {
	if aotIsBytes(x) {
		data := aotOctets(x)
		return aotDone(ts, PyByteArray_FromStringAndSize(ts, data, len(data)))
	}
	if PyLong_Check(x) {
		n, large := longValue(x)
		if large != nil || n < 0 {
			return NULL, false
		}
		return aotDone(ts, PyByteArray_FromStringAndSize(ts, nil, int(n)))
	}
	b, ok := AOTBytesOf(ts, x)
	if !ok {
		return NULL, false
	}
	return AOTByteArrayOf(ts, b)
}

// aotAllInts reports whether x is an exact list or tuple of exact ints and
// bools.
func aotAllInts(x Value) bool {
	var items []Value
	switch {
	case PyList_CheckExact(x):
		items = PySequence_Fast_ITEMS(x)
	case PyTuple_CheckExact(x):
		items = asTuple(x).ObItem
	default:
		return false
	}
	for i := range items {
		if !PyLong_CheckExact(items[i]) && !PyBool_Check(items[i]) {
			return false
		}
	}
	return true
}

// The methods.

// AOTBytesFind to AOTBytesEnds are the methods find, rfind, count, startswith
// and endswith of v with another of bytes and bytearrays between two bounds.
func AOTBytesFind(v, sub Value, start, stop int64) int64 {
	return int64(aotBytesFind(v, sub, start, stop, 1))
}
func AOTBytesFindLast(v, sub Value, start, stop int64) int64 {
	return int64(aotBytesFind(v, sub, start, stop, -1))
}

func aotBytesFind(v, sub Value, start, stop int64, direction int) int {
	from, to := int(start), int(stop)
	data, what := aotOctets(v), aotOctets(sub)
	ADJUST_INDICES(&from, &to, len(data))
	if to-from < len(what) {
		return -1
	}
	i := 0
	if direction > 0 {
		i = bytes.Index(data[from:to], what)
	} else {
		i = bytes.LastIndex(data[from:to], what)
	}
	if i < 0 {
		return -1
	}
	return from + i
}

func AOTBytesCount(v, sub Value, start, stop int64) int64 {
	from, to := int(start), int(stop)
	data, what := aotOctets(v), aotOctets(sub)
	ADJUST_INDICES(&from, &to, len(data))
	switch {
	case to-from < len(what):
		return 0
	case len(what) == 0:
		return int64(to - from + 1)
	}
	return int64(bytes.Count(data[from:to], what))
}
func AOTBytesStarts(v, sub Value, start, stop int64) bool {
	from, to := int(start), int(stop)
	data, what := aotOctets(v), aotOctets(sub)
	ADJUST_INDICES(&from, &to, len(data))
	return to-from >= len(what) && bytes.HasPrefix(data[from:to], what)
}
func AOTBytesEnds(v, sub Value, start, stop int64) bool {
	from, to := int(start), int(stop)
	data, what := aotOctets(v), aotOctets(sub)
	ADJUST_INDICES(&from, &to, len(data))
	return to-from >= len(what) && bytes.HasSuffix(data[from:to], what)
}

// AOTBytesJoin is v.join(items) of bytes and a list or a tuple of bytes and
// bytearrays; ok is false for other items, and where the result is too large.
func AOTBytesJoin(ts *ThreadState, v, items Value) (Value, bool) {
	list := PySequence_Fast_ITEMS(items)
	n := 0
	for i := range list {
		if !aotIsBytes(list[i]) {
			return NULL, false
		}
		n += len(aotOctets(list[i]))
	}
	if n >= GIL_THRESHOLD || AOTBytesLen(v) > 0 && len(list) >= GIL_THRESHOLD {
		// The interpreter lets other threads run while it copies.
		return NULL, false
	}
	return aotDone(ts, PyBytes_Join(ts, v, items))
}

// The encodings of AOTStrEncode and AOTBytesDecode.
const (
	AOTUTF8 = iota
	AOTASCII
	AOTLatin1
)

// aotNoCodecs reports whether the interpreter looks up the codec of an encoding
// that it knows, which imports modules: in development mode.
func aotNoCodecs(ts *ThreadState) bool { return _Py_GetConfig(ts).DevMode == 0 }

// AOTStrEncode is v.encode(encoding) of a str; ok is false where a character
// has no bytes in the encoding, and the interpreter calls an error handler,
// which a program can replace.
func AOTStrEncode(ts *ThreadState, v Value, encoding int) (Value, bool) {
	s := asStr(v)
	if !aotNoCodecs(ts) {
		return NULL, false
	}
	switch encoding {
	case AOTUTF8:
		if s.kind != PyUnicode_1BYTE_KIND && aotHasSurrogate(s) {
			return NULL, false
		}
		return aotDone(ts, _PyUnicode_AsUTF8String(ts, v, cstring{}))
	case AOTASCII:
		if !s.ascii {
			return NULL, false
		}
		return aotDone(ts, _PyUnicode_AsASCIIString(ts, v, cstring{}))
	}
	if s.kind != PyUnicode_1BYTE_KIND {
		return NULL, false
	}
	return aotDone(ts, _PyUnicode_AsLatin1String(ts, v, cstring{}))
}

func aotHasSurrogate(s *StrObject) bool {
	if s.kind == PyUnicode_2BYTE_KIND {
		for _, c := range PyUnicode_2BYTE_DATA(s) {
			if c&0xf800 == 0xd800 {
				return true
			}
		}
		return false
	}
	for _, c := range PyUnicode_4BYTE_DATA(s) {
		if c&^0x7ff == 0xd800 {
			return true
		}
	}
	return false
}

// AOTBytesDecode is v.decode(encoding) of bytes or a bytearray; ok is false for
// bytes that are wrong in the encoding, as in AOTStrEncode.
func AOTBytesDecode(ts *ThreadState, v Value, encoding int) (Value, bool) {
	if !aotNoCodecs(ts) {
		return NULL, false
	}
	data := aotOctets(v)
	switch encoding {
	case AOTUTF8:
		if !utf8.Valid(data) {
			return NULL, false
		}
		return aotDone(ts, PyUnicode_DecodeUTF8Bytes(ts, data, cstring{}))
	case AOTASCII:
		for _, c := range data {
			if c >= 0x80 {
				return NULL, false
			}
		}
		return aotDone(ts, PyUnicode_DecodeASCII(ts, string(data), cstring{}))
	}
	return aotDone(ts, PyUnicode_DecodeLatin1(ts, string(data), cstring{}))
}

// AOTAsBytes returns v and whether v is an exact bytes, and AOTAsByteArray an
// exact bytearray.
func AOTAsBytes(v Value) (Value, bool)     { return v, v.O != nil && v.O.ObType == &PyBytes_Type }
func AOTAsByteArray(v Value) (Value, bool) { return v, v.O != nil && v.O.ObType == &PyByteArray_Type }

// The methods of exact bytes that make other ones. The arguments are exact
// bytes too, whose buffer is there without a call of a method, or None for
// white space: no Python code runs. ok is false where the interpreter raises,
// which is for an empty separator and for a result that is too large.

func AOTBytesUpper(ts *ThreadState, v Value) (Value, bool) {
	return aotDone(ts, stringlib_upper[bytesStringlib](ts, v))
}
func AOTBytesLower(ts *ThreadState, v Value) (Value, bool) {
	return aotDone(ts, stringlib_lower[bytesStringlib](ts, v))
}

// AOTBytesHex is v.hex().
func AOTBytesHex(ts *ThreadState, v Value) (Value, bool) {
	return aotDone(ts, bytes_hex_impl(ts, v, NULL, 1))
}

func AOTBytesStrip(ts *ThreadState, v, set Value) Value { return bytes_strip_impl(ts, v, set) }
func AOTBytesStripLeft(ts *ThreadState, v, set Value) Value {
	return bytes_lstrip_impl(ts, v, set)
}
func AOTBytesStripRight(ts *ThreadState, v, set Value) Value {
	return bytes_rstrip_impl(ts, v, set)
}

func AOTBytesRemovePrefix(ts *ThreadState, v, sub Value) Value { return bytes_removeprefix(ts, v, sub) }
func AOTBytesRemoveSuffix(ts *ThreadState, v, sub Value) Value { return bytes_removesuffix(ts, v, sub) }

func AOTBytesSplit(ts *ThreadState, v, sep Value, most int64) (Value, bool) {
	return aotDone(ts, bytes_split_impl(ts, v, sep, int(most)))
}
func AOTBytesSplitRight(ts *ThreadState, v, sep Value, most int64) (Value, bool) {
	return aotDone(ts, bytes_rsplit_impl(ts, v, sep, int(most)))
}
func AOTBytesSplitLines(ts *ThreadState, v Value, ends bool) (Value, bool) {
	keep := 0
	if ends {
		keep = 1
	}
	return aotDone(ts, bytes_splitlines_impl(ts, v, keep))
}
func AOTBytesPartition(ts *ThreadState, v, sep Value) (Value, bool) {
	return aotDone(ts, bytes_partition(ts, v, sep))
}
func AOTBytesPartitionRight(ts *ThreadState, v, sep Value) (Value, bool) {
	return aotDone(ts, bytes_rpartition(ts, v, sep))
}

// AOTBytesReplace is v.replace(old, new, most).
func AOTBytesReplace(ts *ThreadState, v, old, new Value, most int64) (Value, bool) {
	return aotDone(ts, stringlib_replace[bytesStringlib](ts, v, aotOctets(old), aotOctets(new), int(most)))
}
