package vm

import (
	"math"
	"math/bits"
	"strconv"
	"strings"
)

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

// IntStr writes str(i) to register reg of the record.
func (r *AOTRec) IntStr(reg int, i int64) { r.Value(reg, AOTIntStr(i)) }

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

// AOTStrFirst is the first character of v, or -1 of the empty str.
func AOTStrFirst(v Value) int32 {
	if s := asStr(v); s.kind == PyUnicode_1BYTE_KIND && len(s.data) != 0 {
		return int32(s.data[0])
	}
	return aotStrFirst(v)
}

// aotStrFirst is AOTStrFirst of the empty str and of the wide ones.
func aotStrFirst(v Value) int32 {
	if s := asStr(v); len(s.data) != 0 {
		return PyUnicode_READ_CHAR(s, 0)
	}
	return -1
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

// Numbers and strs.
//
// The conversions between them, and the formats of int, float, bool, str and
// None. None of these types can be changed by a program, so that what the
// interpreter looks up on the way (__str__, __repr__, __format__, __int__) is
// always the function that is called here. The interpreter counts the C
// recursion there, and compiled code tests AOTStrRoom before.

// AOTStrRoom reports whether str, repr, ascii, format and % of values of these
// types raise no RecursionError now. The interpreter counts at most three
// calls, one inside the other: that of the builtin, of the type's method, and
// of the str that the method makes.
func AOTStrRoom(ts *ThreadState) bool { return ts.cRecursionRemaining > 8 }

// AOTIntStr is str(i), a new str.
func AOTIntStr(i int64) Value {
	s := newStrAlloc(aotDigits(i), PyUnicode_1BYTE_KIND, true)
	strconv.AppendInt(PyUnicode_1BYTE_DATA(s)[:0], i, 10)
	return s.value()
}

// aotPowers are the powers of 10 that a uint64 holds.
var aotPowers = func() (p [20]uint64) {
	p[0] = 1
	for i := 1; i < len(p); i++ {
		p[i] = 10 * p[i-1]
	}
	return p
}()

// aotDigits is the length of the decimal form of i.
func aotDigits(i int64) int {
	u, n := absUint64(i)|1, 1 // 0 has one digit too
	if i < 0 {
		n = 2
	}
	log := bits.Len64(u) * 1233 >> 12 // the logarithm, or one more
	if u >= aotPowers[log] {
		return n + log
	}
	return n + log - 1
}

// AOTFloatStr is str(x); ok is false when there is no memory for it.
func AOTFloatStr(ts *ThreadState, x float64) (Value, bool) {
	return aotDone(ts, float_repr(ts, MakeFloat(x)))
}

// AOTBoolStr is str(b), a shared str.
func AOTBoolStr(b bool) Value {
	if b {
		return _Py_ID.True.value()
	}
	return _Py_ID.False.value()
}

// AOTNoneStr is str(None), a shared str.
func AOTNoneStr() Value { return _Py_ID.None.value() }

// AOTStrRepr is repr(v) of a str; ok is false where the result is too large.
func AOTStrRepr(ts *ThreadState, v Value) (Value, bool) { return aotDone(ts, unicode_repr(ts, v)) }

// AOTStrASCII is ascii(v) of a str; ok is false where the result is too large.
func AOTStrASCII(ts *ThreadState, v Value) (Value, bool) { return aotDone(ts, PyObject_ASCII(ts, v)) }

// AOTFormatSpec is format(v, spec) of an int, a float, a bool, a str or None;
// ok is false where the interpreter raises: it reads spec again and does.
func AOTFormatSpec(ts *ThreadState, v, spec Value) (Value, bool) {
	empty := len(asStr(spec).data) == 0
	if s := asStr(spec); s.ascii && !empty {
		if p, ok := aotParseSpec(s.data); ok {
			if r, ok := p.format(v); ok {
				return r, true
			}
		}
	}
	switch {
	case PyUnicode_CheckExact(v):
		if empty {
			return v, true
		}
		return aotDone(ts, unicode___format___impl(ts, v, spec))
	case PyLong_CheckExact(v) && empty:
		return aotDone(ts, long_to_decimal_string(ts, v))
	case PyLong_Check(v):
		return aotDone(ts, int___format___impl(ts, v, spec))
	case PyFloat_CheckExact(v):
		return aotDone(ts, float___format___impl(ts, v, spec))
	case empty:
		return AOTNoneStr(), true
	}
	return NULL, false
}

// aotSpec are the parts of the common format specifications: an alignment, a
// width, a precision and a type, each of which can be missing.
type aotSpec struct {
	align     byte // '<', '>', '^' or 0
	zero      bool // zeros between the sign and the digits
	width     int
	precision int // or -1
	typ       byte
}

// aotParseSpec returns the parts of the ASCII format specification s. ok is
// false for one that has more, or a width or a precision of more than two
// digits, and for a wrong one.
func aotParseSpec(s string) (p aotSpec, ok bool) {
	i := 0
	number := func() (n int, ok bool) {
		start := i
		for ; i < len(s) && s[i]-'0' <= 9; i++ {
			n = 10*n + int(s[i]-'0')
		}
		return n, i-start <= 2 && i > start
	}
	if s[0] == '<' || s[0] == '>' || s[0] == '^' {
		p.align = s[0]
		i++
	}
	if i < len(s) && s[i] == '0' {
		p.zero = true
		i++
	}
	if i < len(s) && s[i]-'0' <= 9 {
		if p.width, ok = number(); !ok {
			return p, false
		}
	}
	p.precision = -1
	if i < len(s) && s[i] == '.' {
		i++
		if p.precision, ok = number(); !ok {
			return p, false
		}
	}
	if i < len(s) {
		p.typ = s[i]
		i++
	}
	return p, i == len(s) && !(p.zero && p.align != 0)
}

// format is format(v, p) of an int in decimal, of a float with the type f, or
// of an ASCII str; ok is false for everything else. The digits of the floats
// are those of _Py_dg_dtoa, which takes them from strconv too.
func (p *aotSpec) format(v Value) (r Value, ok bool) {
	var buf [48]byte
	digits, text := buf[:0], ""
	switch {
	case PyLong_CheckExact(v) && (p.typ == 0 || p.typ == 'd') && p.precision < 0:
		i, large := longValue(v)
		if large != nil {
			return NULL, false
		}
		digits = strconv.AppendInt(digits, i, 10)
	case PyFloat_CheckExact(v) && p.typ == 'f' && p.precision <= 20:
		x := PyFloat_AS_DOUBLE(v)
		if !(math.Abs(x) < 1e20) {
			return NULL, false
		}
		precision := p.precision
		if precision < 0 {
			precision = 6
		}
		digits = strconv.AppendFloat(digits, x, 'f', precision, 64)
	case PyUnicode_CheckExact(v) && asStr(v).ascii && (p.typ == 0 || p.typ == 's') && p.precision < 0 && !p.zero:
		if text = asStr(v).data; text == "" || len(text) >= p.width {
			return NULL, false // a shared str can be the result
		}
	default:
		return NULL, false
	}
	n := len(digits) + len(text) // one of them is empty
	size := max(n, p.width)
	if size == 1 {
		return latin1[digits[0]].value(), true
	}
	s := newStrAlloc(size, PyUnicode_1BYTE_KIND, true)
	to := PyUnicode_1BYTE_DATA(s)
	left, fill := size-n, byte(' ')
	switch {
	case p.zero:
		if fill = '0'; digits[0] == '-' {
			to[0] = '-'
			to, digits = to[1:], digits[1:]
			n--
		}
	case p.align == '<' || p.align == 0 && text != "":
		left = 0
	case p.align == '^':
		left /= 2
	}
	for i := range to {
		if i < left || i >= left+n {
			to[i] = fill
		}
	}
	copy(to[left:], digits)
	copy(to[left:], text)
	return s.value(), true
}

// AOTStrPercent is format % args of a str and an int, a float, a bool, a str,
// None or a tuple; ok is false where the interpreter raises, and for a tuple
// with an item of another type, whose methods can be Python code.
func AOTStrPercent(ts *ThreadState, format, args Value) (Value, bool) {
	one := [1]Value{args}
	items := one[:]
	if PyTuple_CheckExact(args) {
		items = asTuple(args).ObItem
		for _, x := range items {
			switch Py_TYPE(x) {
			case &PyLong_Type, &PyFloat_Type, &PyBool_Type, &PyUnicode_Type, &_PyNone_Type:
			default:
				return NULL, false
			}
		}
	}
	if s := asStr(format); s.ascii {
		if r, ok := aotPercent(s.data, items); ok {
			return r, true
		}
	}
	return aotDone(ts, PyUnicode_Format(ts, format, args))
}

// aotPercent is format % args for the common conversions of an ASCII format: d,
// i, s, f, e, g, x, X, o and r, with - or 0, a width and a precision of at most two digits. ok
// is false for all others, for wrong ones, where the result can be a str that is
// there already, and where the memory limit is near: the general code raises.
func aotPercent(format string, args []Value) (r Value, ok bool) {
	if len(args) == 0 {
		return NULL, false
	}
	isInt := PyLong_CheckExact(args[0])
	room := memLargeAlloc // out can have as many bytes without a question
	if len(format) >= room {
		if room = roomFor(len(format)); room == 0 {
			return NULL, false
		}
	}
	var buf [128]byte
	out, made := buf[:0], false // made: the result is not one of the strs
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			out, made = append(out, format[i]), true
			continue
		}
		i++
		if i < len(format) && format[i] == '%' {
			out, made = append(out, '%'), true
			continue
		}
		p := aotSpec{precision: -1}
		if i < len(format) && (format[i] == '-' || format[i] == '0') {
			p.align, p.zero = '<', format[i] == '0'
			i++
		}
		start := i
		for ; i < len(format) && format[i]-'0' <= 9; i++ {
			p.width = 10*p.width + int(format[i]-'0')
		}
		if i-start > 2 {
			return NULL, false
		}
		if i < len(format) && format[i] == '.' {
			i++
			start, p.precision = i, 0
			for ; i < len(format) && format[i]-'0' <= 9; i++ {
				p.precision = 10*p.precision + int(format[i]-'0')
			}
			if n := i - start; n == 0 || n > 2 {
				return NULL, false
			}
		}
		if i == len(format) || len(args) == 0 {
			return NULL, false
		}
		from, x := len(out), args[0]
		args = args[1:]
		if from >= room {
			if room = roomFor(from); room == 0 {
				return NULL, false
			}
		}
		switch p.typ = format[i]; {
		case PyLong_CheckExact(x) && (p.typ == 'd' || p.typ == 'i' || p.typ == 's' && !p.zero) && p.precision < 0:
			n, large := longValue(x)
			if large != nil {
				return NULL, false
			}
			out, made = strconv.AppendInt(out, n, 10), true
		case PyLong_CheckExact(x) && (p.typ == 'x' || p.typ == 'X' || p.typ == 'o') && p.precision < 0:
			n, large := longValue(x)
			if large != nil {
				return NULL, false
			}
			base := 16
			if p.typ == 'o' {
				base = 8
			}
			out, made = strconv.AppendInt(out, n, base), true
			if p.typ == 'X' {
				for k, c := range out[from:] {
					if c >= 'a' {
						out[from+k] = c - ('a' - 'A')
					}
				}
			}
		case PyUnicode_CheckExact(x) && asStr(x).ascii && p.typ == 'r' && !p.zero && p.precision < 0:
			text := asStr(x).data
			if len(text) >= room-from {
				if room = roomFor(from + len(text)); room == 0 {
					return NULL, false
				}
			}
			for k := range len(text) {
				if c := text[k]; c < ' ' || c == '\'' || c == '\\' || c == 0x7f {
					return NULL, false
				}
			}
			out, made = append(append(append(out, '\''), text...), '\''), true
		case PyFloat_CheckExact(x) && (p.typ == 'f' || p.typ == 'e' || p.typ == 'g') && p.precision <= 20:
			f := PyFloat_AS_DOUBLE(x)
			if !(math.Abs(f) < 1e20) {
				return NULL, false
			}
			if p.precision < 0 {
				p.precision = 6
			}
			if p.typ == 'g' {
				p.precision = max(p.precision, 1)
			}
			out, made = strconv.AppendFloat(out, f, p.typ, p.precision, 64), true
		case PyUnicode_CheckExact(x) && asStr(x).ascii && p.typ == 's' && !p.zero && p.precision < 0:
			text := asStr(x).data
			if len(text) >= room-from {
				if room = roomFor(from + len(text)); room == 0 {
					return NULL, false
				}
			}
			out = append(out, text...)
			made = made || from > 0 && len(out) > from
		default:
			return NULL, false
		}
		if fill := p.width - (len(out) - from); fill > 0 {
			made = true
			out = append(out, aotSpaces[:fill]...)
			switch text := out[from : len(out)-fill]; {
			case p.zero:
				if text[0] == '-' {
					from++
					text = text[1:]
				}
				copy(out[from+fill:], text)
				for k := range fill {
					out[from+k] = '0'
				}
			case p.align == 0:
				copy(out[from+fill:], text)
				copy(out[from:from+fill], aotSpaces)
			}
		}
	}
	if len(args) != 0 || !made || len(out) == 0 {
		return NULL, false
	}
	if len(out) == 1 && (len(format) != 2 || !isInt) {
		return NULL, false // whether it is the shared str depends on the way it is made
	}
	if len(out) >= memLargeAlloc && allocTooLarge(len(out)) {
		return NULL, false
	}
	return newStrPiece(ucsString(out), true).value(), true
}

// aotSpaces are as many spaces as the longest width of aotPercent.
var aotSpaces = strings.Repeat(" ", 99)

// AOTStrBuild is the str that BUILD_STRING makes of two or more items: exact
// strs, and exact ints, each of which stands for the str of its digits, which
// is then not made. ok is false where the result is too large.
func AOTStrBuild(ts *ThreadState, items []Value) (Value, bool) {
	n, kind, ascii := 0, uint8(PyUnicode_1BYTE_KIND), true
	for i := range items {
		size := 0
		if PyLong_CheckExact(items[i]) {
			small, _ := longValue(items[i])
			size = aotDigits(small)
		} else {
			s := asStr(items[i])
			size = PyUnicode_GET_LENGTH(s)
			kind, ascii = max(kind, s.kind), ascii && s.ascii
		}
		if size > maxSsize-n {
			return NULL, false
		}
		n += size
	}
	if kind != PyUnicode_1BYTE_KIND {
		return aotStrBuildWide(ts, items)
	}
	var most rune = 127
	if !ascii {
		most = 255
	}
	r := PyUnicode_New(ts, n, most)
	if r == nil {
		PyErr_Clear(ts)
		return NULL, false
	}
	data := PyUnicode_1BYTE_DATA(r)
	for i := range items {
		if PyLong_CheckExact(items[i]) {
			small, _ := longValue(items[i])
			data = data[len(strconv.AppendInt(data[:0], small, 10)):]
		} else {
			data = data[copy(data, asStr(items[i]).data):]
		}
	}
	return r.value(), true
}

// aotStrBuildWide is AOTStrBuild of items with a character past Latin-1.
func aotStrBuildWide(ts *ThreadState, items []Value) (Value, bool) {
	strs := make([]Value, len(items))
	for i, v := range items {
		if PyLong_CheckExact(v) {
			v = long_to_decimal_string(ts, v)
		}
		strs[i] = v
	}
	return aotDone(ts, _PyUnicode_JoinArray(ts, unicode_empty.value(), strs))
}

// AOTStrInt is int(v); ok is false where the interpreter raises, or its result
// is past int64.
func AOTStrInt(ts *ThreadState, v Value) (int64, bool) {
	digits := asStr(v).data
	if !asStr(v).ascii {
		return AOTStrIntBase(ts, v, 10)
	}
	negative := false
	if len(digits) > 1 && (digits[0] == '-' || digits[0] == '+') {
		negative = digits[0] == '-'
		digits = digits[1:]
	}
	// Up to 18 digits are in int64; spaces and _ are for the interpreter's
	// function.
	if len(digits) == 0 || len(digits) > 18 {
		return AOTStrIntBase(ts, v, 10)
	}
	var i int64
	for k := range len(digits) {
		c := digits[k] - '0'
		if c > 9 {
			return AOTStrIntBase(ts, v, 10)
		}
		i = 10*i + int64(c)
	}
	if negative {
		i = -i
	}
	return i, true
}

// AOTStrIntBase is int(v, base), as AOTStrInt.
func AOTStrIntBase(ts *ThreadState, v Value, base int64) (int64, bool) {
	if base != 0 && base < 2 || base > 36 {
		return 0, false
	}
	r := PyLong_FromUnicodeObject(ts, v, int(base))
	if r.IsNULL() {
		PyErr_Clear(ts)
		return 0, false
	}
	small, large := longValue(r)
	return small, large == nil
}

// AOTStrFloat is float(v); ok is false where the interpreter raises.
func AOTStrFloat(ts *ThreadState, v Value) (float64, bool) {
	r := PyFloat_FromString(ts, v)
	if r.IsNULL() {
		PyErr_Clear(ts)
		return 0, false
	}
	return PyFloat_AS_DOUBLE(r), true
}

// The methods of str. The arguments are exact strs, ints, None and lists,
// tuples, dicts and sets of these exact types: nothing here looks at a type
// that a program can change. Where a function has ok, it is false where the
// method raises.

// The tests of AOTStrTest, the methods isalpha to istitle.
const (
	AOTIsAlpha = 1 << iota
	AOTIsAlnum
	AOTIsDigit
	AOTIsDecimal
	AOTIsNumeric
	AOTIsSpace
	AOTIsUpper
	AOTIsLower
	AOTIsTitle
	AOTIsPrintable
	AOTIsIdentifier
	AOTIsASCII
)

// aotTests are the methods of the tests, by the number of the bit.
var aotTests = [...]func(ts *ThreadState, v Value) Value{
	unicode_isalpha_impl, unicode_isalnum_impl, unicode_isdigit_impl, unicode_isdecimal_impl, unicode_isnumeric_impl, unicode_isspace_impl,
	unicode_isupper_impl, unicode_islower_impl, unicode_istitle_impl, unicode_isprintable_impl, unicode_isidentifier_impl, unicode_isascii_impl,
}

// AOTStrTest reports whether v passes the test, one of the constants above.
func AOTStrTest(ts *ThreadState, v Value, test uint16) bool {
	if s := asStr(v); len(s.data) == 1 {
		return latin1Tests[s.data[0]]&test != 0
	}
	return aotStrTest(ts, v, test)
}

// aotStrTest is AOTStrTest of a str that is not one Latin-1 character.
func aotStrTest(ts *ThreadState, v Value, test uint16) bool {
	return Is(aotTests[bits.TrailingZeros16(test)](ts, v), Py_True)
}

// AOTStrUpper to AOTStrSwapCase are the methods that change the case. ok is
// false where there is no memory for the result.
func AOTStrUpper(ts *ThreadState, v Value) (Value, bool) {
	return aotDone(ts, unicode_upper_impl(ts, v))
}
func AOTStrLower(ts *ThreadState, v Value) (Value, bool) {
	return aotDone(ts, unicode_lower_impl(ts, v))
}
func AOTStrTitle(ts *ThreadState, v Value) (Value, bool) {
	return aotDone(ts, unicode_title_impl(ts, v))
}
func AOTStrCapitalize(ts *ThreadState, v Value) (Value, bool) {
	return aotDone(ts, unicode_capitalize_impl(ts, v))
}
func AOTStrCaseFold(ts *ThreadState, v Value) (Value, bool) {
	return aotDone(ts, unicode_casefold_impl(ts, v))
}
func AOTStrSwapCase(ts *ThreadState, v Value) (Value, bool) {
	return aotDone(ts, unicode_swapcase_impl(ts, v))
}

// AOTStrStrip is v.strip(), AOTStrStripLeft v.lstrip() and AOTStrStripRight
// v.rstrip(), of white space or of the characters of chars, a str or None.
func AOTStrStrip(v, chars Value) Value      { return aotStrStrip(v, chars, BOTHSTRIP) }
func AOTStrStripLeft(v, chars Value) Value  { return aotStrStrip(v, chars, LEFTSTRIP) }
func AOTStrStripRight(v, chars Value) Value { return aotStrStrip(v, chars, RIGHTSTRIP) }

func aotStrStrip(v, chars Value, side int) Value {
	if Is(chars, Py_None) {
		return do_strip(v, side)
	}
	return _PyUnicode_XStrip(asStr(v), side, asStr(chars))
}

// AOTStrFind is v.find(sub, start, stop) and AOTStrFindLast v.rfind of these:
// -1 where sub is not there. AOTStrCount is v.count(sub, start, stop).
func AOTStrFind(v, sub Value, start, stop int64) int64 {
	return int64(max(any_find_slice(asStr(v), asStr(sub), int(start), int(stop), 1), -1))
}
func AOTStrFindLast(v, sub Value, start, stop int64) int64 {
	return int64(max(any_find_slice(asStr(v), asStr(sub), int(start), int(stop), -1), -1))
}
func AOTStrCount(v, sub Value, start, stop int64) int64 {
	return int64(unicode_count_impl(asStr(v), asStr(sub), int(start), int(stop)))
}

// AOTStrStarts is v.startswith(sub, start, stop) and AOTStrEnds v.endswith of
// these. AOTStrStartsAny and AOTStrEndsAny are the same for a tuple; ok is
// false where one of its items is no str.
func AOTStrStarts(v, sub Value, start, stop int64) bool {
	return tailmatch(asStr(v), asStr(sub), int(start), int(stop), -1) != 0
}
func AOTStrEnds(v, sub Value, start, stop int64) bool {
	return tailmatch(asStr(v), asStr(sub), int(start), int(stop), 1) != 0
}
func AOTStrStartsAny(ts *ThreadState, v, subs Value, start, stop int64) (r, ok bool) {
	x, ok := aotDone(ts, unicode_startswith_impl(ts, v, subs, int(start), int(stop)))
	return Is(x, Py_True), ok
}
func AOTStrEndsAny(ts *ThreadState, v, subs Value, start, stop int64) (r, ok bool) {
	x, ok := aotDone(ts, unicode_endswith_impl(ts, v, subs, int(start), int(stop)))
	return Is(x, Py_True), ok
}

// AOTStrSplit is v.split(sep, most) and AOTStrSplitRight v.rsplit(sep, most),
// for a sep that is a str or None: a list. ok is false for an empty sep.
func AOTStrSplit(ts *ThreadState, v, sep Value, most int64) (Value, bool) {
	return aotDone(ts, unicode_split_impl(ts, v, sep, int(most)))
}
func AOTStrSplitRight(ts *ThreadState, v, sep Value, most int64) (Value, bool) {
	return aotDone(ts, unicode_rsplit_impl(ts, v, sep, int(most)))
}

// AOTStrSplitLines is v.splitlines(ends).
func AOTStrSplitLines(ts *ThreadState, v Value, ends bool) (Value, bool) {
	return aotDone(ts, PyUnicode_Splitlines(ts, v, ends))
}

// AOTStrPartition is v.partition(sep) and AOTStrPartitionRight
// v.rpartition(sep), tuples of three strs. ok is false for an empty sep.
func AOTStrPartition(ts *ThreadState, v, sep Value) (Value, bool) {
	return aotDone(ts, PyUnicode_Partition(ts, v, sep))
}
func AOTStrPartitionRight(ts *ThreadState, v, sep Value) (Value, bool) {
	return aotDone(ts, PyUnicode_RPartition(ts, v, sep))
}

// AOTStrJoin is v.join(items) for a list, a tuple, a dict, a set or a str,
// whose iterators run no Python code; ok is false where an item is no str or
// the result is too large. A list and a tuple can hold strs of a subclass,
// whose characters are taken as they are.
func AOTStrJoin(ts *ThreadState, v, items Value) (Value, bool) {
	return aotDone(ts, PyUnicode_Join(ts, v, items))
}

// AOTStrReplace is v.replace(old, new, most); ok is false where the result is
// too large.
func AOTStrReplace(ts *ThreadState, v, old, new Value, most int64) (Value, bool) {
	return aotDone(ts, replace(ts, v, old, new, int(most)))
}

// AOTStrRemovePrefix is v.removeprefix(sub) and AOTStrRemoveSuffix
// v.removesuffix(sub).
func AOTStrRemovePrefix(ts *ThreadState, v, sub Value) Value {
	return unicode_removeprefix_impl(ts, v, sub)
}
func AOTStrRemoveSuffix(ts *ThreadState, v, sub Value) Value {
	return unicode_removesuffix_impl(ts, v, sub)
}

// AOTStrZeroFill is v.zfill(width). AOTStrLeft, AOTStrRight and AOTStrCenter
// are v.ljust(width, fill), v.rjust(width, fill) and v.center(width, fill). ok
// is false where the result is too large or fill is not one character.
func AOTStrZeroFill(ts *ThreadState, v Value, width int64) (Value, bool) {
	return aotDone(ts, unicode_zfill_impl(ts, v, int(width)))
}
func AOTStrLeft(ts *ThreadState, v Value, width int64, fill Value) (Value, bool) {
	return aotStrPad(ts, v, width, fill, unicode_ljust_impl)
}
func AOTStrRight(ts *ThreadState, v Value, width int64, fill Value) (Value, bool) {
	return aotStrPad(ts, v, width, fill, unicode_rjust_impl)
}
func AOTStrCenter(ts *ThreadState, v Value, width int64, fill Value) (Value, bool) {
	return aotStrPad(ts, v, width, fill, unicode_center_impl)
}

// AOTSpace is the fill that is left out.
func AOTSpace() Value { return latin1[' '].value() }

func aotStrPad(ts *ThreadState, v Value, width int64, fill Value, pad func(ts *ThreadState, v Value, width int, fill rune) Value) (Value, bool) {
	if PyUnicode_GET_LENGTH(asStr(fill)) != 1 {
		return NULL, false
	}
	return aotDone(ts, pad(ts, v, int(width), PyUnicode_READ_CHAR(asStr(fill), 0)))
}

// AOTStrExpandTabs is v.expandtabs(size); ok is false where the result is too
// large, and for a size that is no C int.
func AOTStrExpandTabs(ts *ThreadState, v Value, size int64) (Value, bool) {
	if int64(int32(size)) != size {
		return NULL, false
	}
	return aotDone(ts, unicode_expandtabs_impl(ts, v, int(size)))
}

// AOTStrTranslate is v.translate(table) of a dict; ok is false where a value
// is not None, a str or a code point, and where a key is neither an int nor a
// str: the lookup would call its __eq__.
func AOTStrTranslate(ts *ThreadState, v, table Value) (Value, bool) {
	var key Value
	for pos := 0; PyDict_Next(table, &pos, &key, nil); {
		if !PyLong_CheckExact(key) && !PyUnicode_CheckExact(key) {
			return NULL, false
		}
	}
	return aotDone(ts, unicode_translate(ts, v, table))
}

// AOTStrFormat is format.format(*args) of ints, floats, bools, None and strs.
// ok is false where the interpreter raises, and for a field with a name, an
// attribute or an item, which could be any object.
func AOTStrFormat(ts *ThreadState, format Value, args ...Value) (Value, bool) {
	s := asStr(format)
	n := PyUnicode_GET_LENGTH(s)
	for i := 0; i < n; i++ {
		if PyUnicode_READ_CHAR(s, i) != '{' {
			continue
		}
		if i++; i < n && PyUnicode_READ_CHAR(s, i) == '{' {
			continue
		}
		for ; i < n; i++ {
			c := PyUnicode_READ_CHAR(s, i)
			if c == '}' || c == ':' || c == '!' {
				break
			}
			if c < '0' || c > '9' {
				return NULL, false
			}
		}
	}
	return aotDone(ts, do_string_format(ts, format, tupleFromRegs(args), nil))
}
