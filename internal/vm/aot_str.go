package vm

import "math"

// The operations of compiled code on exact strs. They run no Python code: a
// str of exactly the type str has no method that a program can replace, and
// the functions of the interpreter that are called here take the characters
// alone. They raise nothing either: where the interpreter would (an index out
// of range, a result that is too large), ok is false with nothing done, and
// compiled code leaves the instruction to the interpreter. So frameless code
// may use all of them. An operation returns the object that the interpreter's
// returns: one of the operands, the empty str or the shared str of a Latin-1
// character where the interpreter does, and a new one otherwise.
//
// None of them looks at the eval breaker, as the interpreter's own do not.
//
// orochi: none of this is CPython's.

// AOTStrEmpty is the empty str, the constant that LOAD_COMMON_CONSTANT loads.
func AOTStrEmpty() Value { return unicode_empty.value() }

// AOTStrLen is len(v).
func AOTStrLen(v Value) int64 { return int64(PyUnicode_GET_LENGTH(asStr(v))) }

// AOTStrTruth is bool(v).
func AOTStrTruth(v Value) bool { return len(asStr(v).data) != 0 }

// AOTStrItem is v[index]; ok is false for an index out of range.
func AOTStrItem(ts *ThreadState, v Value, index int64) (r Value, ok bool) {
	if s := asStr(v); s.kind == PyUnicode_1BYTE_KIND && uint64(index) < uint64(len(s.data)) {
		return latin1[s.data[index]].value(), true
	}
	return aotStrItem(ts, v, index)
}

// aotStrItem is AOTStrItem for a negative index and for the other kinds.
func aotStrItem(ts *ThreadState, v Value, index int64) (Value, bool) {
	s := asStr(v)
	n := int64(PyUnicode_GET_LENGTH(s))
	if index < 0 {
		index += n
	}
	if uint64(index) >= uint64(n) {
		return NULL, false
	}
	// The character of a str is never past the last code point, the one case
	// in which unicode_char raises.
	return unicode_char(ts, PyUnicode_READ_CHAR(s, int(index))).value(), true
}

// AOTStrNext is the step of the iterator of v whose next character is at
// index, or -1 when it is exhausted: ok is false at the end.
func AOTStrNext(ts *ThreadState, v Value, index int64) (r Value, ok bool) {
	s := asStr(v)
	if s.kind != PyUnicode_1BYTE_KIND {
		return aotStrNext(ts, s, index)
	}
	if uint64(index) >= uint64(len(s.data)) {
		return NULL, false
	}
	return latin1[s.data[index]].value(), true
}

// aotStrNext is AOTStrNext for the strs of two or four bytes per character.
func aotStrNext(ts *ThreadState, s *StrObject, index int64) (Value, bool) {
	if uint64(index) >= uint64(PyUnicode_GET_LENGTH(s)) {
		return NULL, false
	}
	return unicode_char(ts, PyUnicode_READ_CHAR(s, int(index))).value(), true
}

// AOTStrIter is a new iterator of the str seq whose next character is at
// index; index -1 is the exhausted iterator, which has dropped the str.
func AOTStrIter(seq Value, index int64) Value {
	it := &unicodeiterobject{Object: Object{ObType: &PyUnicodeIter_Type}, it_seq: asStr(seq)}
	if PyUnicode_IS_COMPACT_ASCII(it.it_seq) {
		it.ObType = &_PyUnicodeASCIIIter_Type
	}
	AOTSetStrIterIndex(valueOf(it), index)
	return valueOf(it)
}

// AOTStrIterFields returns the str of the iterator v and the index of its
// next character, or NULL and -1 when it is exhausted; ok is false when v is
// not the iterator of an exact str.
func AOTStrIterFields(v Value) (seq Value, index int64, ok bool) {
	if v.O == nil || v.O.ObType != &PyUnicodeIter_Type && v.O.ObType != &_PyUnicodeASCIIIter_Type {
		return NULL, 0, false
	}
	it := cast[unicodeiterobject](v.O)
	switch {
	case it.it_seq == nil:
		return NULL, -1, true
	case it.it_seq.ObType != &PyUnicode_Type:
		return NULL, 0, false
	}
	return it.it_seq.value(), int64(it.it_index), true
}

// AOTSetStrIterIndex writes back into the iterator v the index of its next
// character; -1 when a step found it exhausted.
func AOTSetStrIterIndex(v Value, index int64) {
	it := cast[unicodeiterobject](v.O)
	if index < 0 {
		// The step at the end leaves the index at the length.
		if it.it_seq != nil {
			it.it_index = PyUnicode_GET_LENGTH(it.it_seq)
		}
		it.it_seq = nil
		return
	}
	it.it_index = int(index)
}

// AOTSetStrIter writes AOTStrIter to register i of frame.
func AOTSetStrIter(frame *AOTFrame, i int, seq Value, index int64) {
	frame.localsplus[i] = AOTStrIter(seq, index)
}

// StrIter writes to register reg of the record a new iterator of the str seq
// (AOTStrIter).
func (r *AOTRec) StrIter(reg int, seq Value, index int64) { r.Value(reg, AOTStrIter(seq, index)) }

// AOTStrSub is v[start:stop], where a bound that is left out is 0 or
// math.MaxInt64. It cannot fail: the result is no longer than v.
func AOTStrSub(v Value, start, stop int64) Value {
	i, j := int(start), int(stop)
	n := PySlice_AdjustIndices(PyUnicode_GET_LENGTH(asStr(v)), &i, &j, 1)
	if n <= 0 {
		return unicode_empty.value()
	}
	return PyUnicode_Substring(asStr(v), i, i+n).value()
}

// AOTSliceStart and AOTSliceStop are what stands for a bound that is left out
// of a slice with the step step (PySlice_Unpack).
func AOTSliceStart(step int64) int64 {
	if step < 0 {
		return math.MaxInt64
	}
	return 0
}

func AOTSliceStop(step int64) int64 {
	if step < 0 {
		return math.MinInt64
	}
	return math.MaxInt64
}

// AOTSetSlice writes slice(start, stop, step) to register i of frame.
func AOTSetSlice(frame *AOTFrame, i int, start, stop, step int64) {
	frame.localsplus[i] = PySlice_New(MakeInt(start), MakeInt(stop), MakeInt(step))
}

// Slice writes slice(start, stop, step) to register reg of the record.
func (r *AOTRec) Slice(reg int, start, stop, step int64) {
	r.Value(reg, PySlice_New(MakeInt(start), MakeInt(stop), MakeInt(step)))
}

// AOTStrSlice is v[start:stop:step], where the bounds that are left out are
// those of AOTSliceStart and AOTSliceStop; ok is false for a step of 0, and
// where there is no memory.
func AOTStrSlice(ts *ThreadState, v Value, start, stop, step int64) (Value, bool) {
	switch step {
	case 0:
		return NULL, false
	case 1:
		return AOTStrSub(v, start, stop), true
	}
	s := asStr(v)
	if !s.ascii {
		return aotDone(ts, unicode_subscript(ts, v, PySlice_New(MakeInt(start), MakeInt(stop), MakeInt(step))))
	}
	// As PySlice_Unpack, so that -step is an int.
	step = max(step, -math.MaxInt64)
	i, j := int(start), int(stop)
	n := PySlice_AdjustIndices(PyUnicode_GET_LENGTH(s), &i, &j, int(step))
	if n <= 0 {
		return unicode_empty.value(), true
	}
	r := PyUnicode_New(ts, n, 127)
	if r == nil {
		return aotDone(ts, NULL)
	}
	to := PyUnicode_DATA(r)
	for k := range to[:n] {
		to[k] = s.data[i]
		i += int(step)
	}
	return r.value(), true
}

// AOTStrConcat is a + b and a += b of two strs; ok is false where the result
// is too large. As in the interpreter, it may write b into memory after a that
// no str uses yet (unicode_concat.go).
func AOTStrConcat(ts *ThreadState, a, b Value) (Value, bool) {
	return aotDone(ts, PyUnicode_Concat(ts, a, b))
}

// AOTStrRepeat is v * n; ok is false where the result is too large.
func AOTStrRepeat(ts *ThreadState, v Value, n int64) (Value, bool) {
	return aotDone(ts, unicode_repeat(ts, v, int(n)))
}

// AOTStrEq is a == b of two strs.
func AOTStrEq(a, b Value) bool { return unicode_eq(asStr(a), asStr(b)) }

// AOTStrIs is v == c for a constant str c whose characters are all Latin-1,
// given as the bytes of these.
func AOTStrIs(v Value, latin1 string) bool {
	s := asStr(v)
	return s.data == latin1 && s.kind == PyUnicode_1BYTE_KIND
}

// AOTStrCompare is negative, 0 or positive as a is less than, equal to or
// greater than b, by code points.
func AOTStrCompare(a, b Value) int {
	if Is(a, b) {
		return 0
	}
	return unicode_compare(asStr(a), asStr(b))
}

// AOTStrHas is sub in v of two strs. PyUnicode_Contains raises only for an
// operand that is no str.
func AOTStrHas(ts *ThreadState, v, sub Value) bool { return PyUnicode_Contains(ts, v, sub) > 0 }

// AOTStrHasByte is AOTStrHas for a constant v that is ASCII: the bits of lo and
// hi are the characters that it has.
func AOTStrHasByte(ts *ThreadState, v, sub Value, lo, hi uint64) bool {
	if s := asStr(sub); len(s.data) == 1 {
		// One byte is one character of a Latin-1 str.
		c := s.data[0]
		if c < 64 {
			return lo>>c&1 != 0
		}
		return c < 128 && hi>>(c-64)&1 != 0
	}
	return AOTStrHas(ts, v, sub)
}

// AOTChr is chr(i); ok is false where i is no code point.
func AOTChr(ts *ThreadState, i int64) (Value, bool) {
	if uint64(i) > MAX_UNICODE {
		return NULL, false
	}
	return unicode_char(ts, rune(i)).value(), true
}
