// Translates asyncpg/protocol/codecs/array.pyx, textutils.pyx and range.pyx.
//
// orochi: the lists grow with what is read, as the counts in a message are not
// trusted, and the sizes of the values are written behind marks.

package asyncpg

import (
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

const arrayMaxdim = 6 // defined in postgresql/src/includes/c.h

/* ----- encoding */

// isArrayIterable is _is_array_iterable: 1, 0, or -1 with an exception set.
func isArrayIterable(ts *TS, obj Value) int {
	if vm.PyList_CheckExact(obj) || vm.PyTuple_CheckExact(obj) {
		return 1
	}
	if vm.PyLong_CheckExact(obj) || vm.Is(obj, vm.Py_None) || vm.PyFloat_CheckExact(obj) {
		return 0
	}
	st := stateOf(ts)
	for _, abc := range [...]Value{st.abcIterable, st.abcSized} {
		if r := vm.PyObject_IsInstance(ts, obj, abc); r <= 0 {
			return r
		}
	}
	if vm.PyUnicode_Check(obj) || vm.PyBytes_Check(obj) || vm.PyByteArray_Check(obj) || vm.PyMemoryView_Check(obj) {
		return 0
	}
	r := vm.PyObject_IsInstance(ts, obj, st.abcMapping)
	if r < 0 {
		return -1
	}
	return 1 - r
}

// isSubArrayIterable is _is_sub_array_iterable. Nested tuples are records.
func isSubArrayIterable(ts *TS, obj Value) int {
	if vm.PyTuple_Check(obj) || vm.PyUnicode_CheckExact(obj) {
		return 0
	}
	return isArrayIterable(ts, obj)
}

// arrayShape is dims and ndims of _get_array_shape.
type arrayShape struct {
	dims  [arrayMaxdim]int32
	ndims int
}

func (s *arrayShape) measure(ts *TS, obj Value) bool {
	n := vm.PyObject_Size(ts, obj)
	if n < 0 {
		return false
	}
	if n > maxInt32 {
		valueError(ts, "too many elements in array value")
		return false
	}
	if s.ndims > arrayMaxdim {
		valueError(ts, "number of array dimensions (%d) exceed the maximum expected (%d)", s.ndims, arrayMaxdim)
		return false
	}
	s.dims[s.ndims-1] = int32(n)

	size := -2
	return forEach(ts, obj, func(_ int, elem Value) bool {
		switch isSubArrayIterable(ts, elem) {
		case -1:
			return false
		case 0:
			if size >= 0 {
				valueError(ts, "non-homogeneous array")
				return false
			}
			size = -1
			return true
		}
		n := vm.PyObject_Size(ts, elem)
		switch {
		case n < 0:
			return false
		case size != -2:
			if n != size {
				valueError(ts, "non-homogeneous array")
				return false
			}
			return true
		}
		if size = n; n > maxInt32 {
			valueError(ts, "too many elements in array value")
			return false
		}
		s.ndims++
		return s.measure(ts, elem)
	})
}

// checkArray says whether obj can be an array, and measures it.
func (s *arrayShape) checkArray(ts *TS, obj Value) bool {
	switch isArrayIterable(ts, obj) {
	case -1:
		return false
	case 0:
		typeError(ts, "a sized iterable container expected (got type %R)", str(typeName(obj)))
		return false
	}
	s.ndims = 1
	return s.measure(ts, obj)
}

// invalidElement replaces a TypeError by ValueError. index is -1 in a nested
// array.
func invalidElement(ts *TS, index int) {
	exc, caught := catch(ts, vm.PyExc_TypeError)
	if !caught {
		return
	}
	if arg := firstArg(ts, exc); arg.IsNULL() {
		raiseWithin(ts, exc, vm.NULL)
		return
	} else if index < 0 {
		valueError(ts, "invalid array element: %S", arg)
	} else {
		valueError(ts, "invalid array element at index %d: %S", index, arg)
	}
	raiseWithin(ts, exc, vm.Py_None)
}

func arrayEncode(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value, elemOID uint32, encode encodeFunc) bool {
	var s arrayShape
	if !s.checkArray(ts, obj) {
		return false
	}
	mark := buf.lengthMark()
	buf.int32(int32(s.ndims))
	buf.int32(0) // flags
	buf.int32(int32(elemOID))
	for _, n := range s.dims[:s.ndims] { // upper / lower bounds
		buf.int32(n)
		buf.int32(1)
	}
	return writeArrayData(ts, st, buf, obj, s.ndims, 0, encode) && buf.setLength(ts, mark)
}

func writeArrayData(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value, ndims, dim int, encode encodeFunc) bool {
	if dim < ndims-1 {
		return forEach(ts, obj, func(_ int, v Value) bool {
			return writeArrayData(ts, st, buf, v, ndims, dim+1, encode)
		})
	}
	return forEach(ts, obj, func(i int, v Value) bool {
		if vm.Is(v, vm.Py_None) {
			buf.int32(-1)
			return true
		}
		if encode(ts, st, buf, v) {
			return true
		}
		if ndims > 1 {
			i = -1
		}
		invalidElement(ts, i)
		return false
	})
}

func isSpace(c uint32) bool { return c == ' ' || c >= '\t' && c <= '\r' }

func textArrayEncode(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value, encode encodeFunc, delim uint32) bool {
	var s arrayShape
	if !s.checkArray(ts, obj) {
		return false
	}
	mark := buf.lengthMark()
	return writeTextArrayData(ts, st, buf, &writeBuffer{}, obj, s.ndims, 0, encode, byte(delim)) && buf.setLength(ts, mark)
}

// writeTextArrayData is _write_textarray_data. elem is a buffer for the
// elements.
func writeTextArrayData(ts *TS, st *connectionSettings, buf, elem *writeBuffer, obj Value, ndims, dim int, encode encodeFunc, delim byte) bool {
	buf.byte('{')
	ok := forEach(ts, obj, func(i int, v Value) bool {
		if i > 0 {
			buf.byte(delim)
			buf.byte(' ')
		}
		if dim < ndims-1 {
			return writeTextArrayData(ts, st, buf, elem, v, ndims, dim+1, encode, delim)
		}
		if vm.Is(v, vm.Py_None) {
			return buf.write(ts, "NULL")
		}
		elem.buf = elem.buf[:0]
		if !encode(ts, st, elem, v) {
			invalidElement(ts, -1)
			return false
		}
		// The first four bytes are the encoded length.
		return writeQuoted(ts, buf, elem.buf[min(4, len(elem.buf)):], delim)
	})
	buf.byte('}')
	return ok
}

func writeQuoted(ts *TS, buf *writeBuffer, text []byte, delim byte) bool {
	quote, escape := len(text) == 0 || len(text) == 4 && strings.EqualFold(string(text), "NULL"), false
	for _, c := range text {
		if c == '"' || c == '\\' {
			quote, escape = true, true
		} else if c == '{' || c == '}' || c == delim || isSpace(uint32(c)) {
			quote = true
		}
	}
	if !quote {
		return buf.writeBytes(ts, text)
	}
	buf.byte('"')
	if !escape {
		if !buf.writeBytes(ts, text) {
			return false
		}
	} else {
		if !vm.X_PyMem_Fits(len(buf.buf) + 2*len(text)) {
			vm.PyErr_NoMemory(ts)
			return false
		}
		for _, c := range text {
			if c == '"' || c == '\\' {
				buf.byte('\\')
			}
			buf.byte(c)
		}
	}
	buf.byte('"')
	return true
}

/* ----- decoding of the binary format */

func protocolError(ts *TS, format string, args ...any) Value {
	raiseError(ts, strProtocolError, format, args...)
	return vm.NULL
}

// decodeElement reads the length and the value of an element.
func decodeElement(ts *TS, st *connectionSettings, buf *frBuffer, decode decodeFunc) Value {
	n, ok := buf.int32(ts)
	if !ok || vm.X_Py_CheckVisit(ts) {
		return vm.NULL
	}
	if n == -1 {
		return vm.Py_None
	}
	b := buf.read(ts, int(n))
	if b == nil {
		return vm.NULL
	}
	return decode(ts, st, &frBuffer{b})
}

func arrayDecode(ts *TS, st *connectionSettings, buf *frBuffer, decode decodeFunc) Value {
	ndims, ok := buf.int32(ts)
	if !ok || buf.read(ts, 8) == nil { // flags and the type of the elements
		return vm.NULL
	}
	switch {
	case ndims == 0:
		return vm.PyList_FromSlice(nil)
	case ndims > arrayMaxdim:
		return protocolError(ts, "number of array dimensions (%d) exceed the maximum expected (%d)", int(ndims), arrayMaxdim)
	case ndims < 0:
		return protocolError(ts, "unexpected array dimensions value: %d", int(ndims))
	}
	dims := make([]int, ndims)
	total := int64(1)
	for i := range dims {
		n, ok := buf.int32(ts)
		if !ok {
			return vm.NULL
		}
		if n < 0 {
			return protocolError(ts, "unexpected array dimension size: %d", int(n))
		}
		// Ignore the lower bound information
		if buf.read(ts, 4) == nil {
			return vm.NULL
		}
		dims[i] = int(n)
		total = saturatedProduct(total, int64(n))
	}
	if total == 0 {
		return vm.PyList_FromSlice(nil)
	}
	if ndims > 1 && total < 0 {
		return protocolError(ts, "array length overflow")
	}
	if !buf.holds(ts, total, 4) {
		return vm.NULL
	}
	return decodeLevel(ts, st, buf, dims, decode)
}

// saturatedProduct returns a*b, or -1 when a is -1 or the product is too large
// for an int64. A factor of zero makes 0 of each.
func saturatedProduct(a, b int64) int64 {
	switch {
	case a == 0 || b == 0:
		return 0
	case a < 0 || a > (1<<63-1)/b:
		return -1
	}
	return a * b
}

// decodeLevel reads the list of the first of dims, with the lists in it. There
// are arrayMaxdim levels at most.
func decodeLevel(ts *TS, st *connectionSettings, buf *frBuffer, dims []int, decode decodeFunc) Value {
	items := make([]Value, 0, dims[0])
	for range dims[0] {
		var v Value
		if len(dims) == 1 {
			v = decodeElement(ts, st, buf, decode)
		} else {
			v = decodeLevel(ts, st, buf, dims[1:], decode)
		}
		if v.IsNULL() {
			return vm.NULL
		}
		items = append(items, v)
	}
	return vm.PyList_FromSlice(items)
}

/* ----- decoding of the text format */

func textArrayDecode(ts *TS, st *connectionSettings, buf *frBuffer, decode decodeFunc, delim uint32) Value {
	s := textDecode(ts, st, buf)
	if s.IsNULL() {
		return vm.NULL
	}
	if !vm.PyUnicode_Check(s) {
		typeError(ts, "Expected str, got %s", typeName(s))
		return vm.NULL
	}
	text := vm.PyUnicode_AsUCS4Copy(ts, s) // with a NUL at the end
	if text == nil {
		return vm.NULL
	}
	p := textArray{text: text, delim: delim}
	v := p.decode(ts, st, decode)
	if !v.IsNULL() {
		return v
	}
	exc, caught := catch(ts, vm.PyExc_ValueError)
	if !caught {
		return vm.NULL
	}
	if arg := firstArg(ts, exc); !arg.IsNULL() {
		protocolError(ts, "malformed array literal %R: %S", s, arg)
	}
	raiseWithin(ts, exc, vm.NULL)
	return vm.NULL
}

// textArray parses an array literal. text ends with a NUL.
type textArray struct {
	text  []uint32
	pos   int
	delim uint32
}

func (p *textArray) skipSpaces() {
	for isSpace(p.text[p.pos]) {
		p.pos++
	}
}

// int32 is apg_parse_int32.
func (p *textArray) int32(ts *TS) (int32, bool) {
	neg := p.text[p.pos] == '-'
	if neg || p.text[p.pos] == '+' {
		p.pos++
	}
	start := p.pos
	n := int32(0)
	for ; p.text[p.pos] >= '0' && p.text[p.pos] <= '9'; p.pos++ {
		n = 10*n - int32(p.text[p.pos]-'0')
	}
	if p.pos == start {
		valueError(ts, "missing array dimension value")
		return 0, false
	}
	if !neg {
		n = -n
	}
	return n, true
}

// dimensions parses the specification in front of an array literal.
func (p *textArray) dimensions(ts *TS) ([]int32, bool) {
	var dims []int32
	for {
		p.skipSpaces()
		if p.text[p.pos] != '[' {
			// Finished parsing dimensions spec.
			return dims, true
		}
		p.pos++
		if len(dims) > arrayMaxdim {
			valueError(ts, "number of array dimensions (%d) exceed the maximum expected (%d)", len(dims), arrayMaxdim)
			return nil, false
		}
		upper, ok := p.int32(ts)
		if !ok {
			return nil, false
		}
		lower := int32(1)
		if p.text[p.pos] == ':' {
			p.pos++
			// [lower:upper] spec. We disregard the lbound for decoding.
			lower = upper
			if upper, ok = p.int32(ts); !ok {
				return nil, false
			}
		}
		if p.text[p.pos] != ']' {
			valueError(ts, "missing ']' after array dimensions")
			return nil, false
		}
		p.pos++
		dims = append(dims, upper-lower+1)
	}
}

// The states of inferDims (_ArrayParseState).
const (
	apsStart = iota
	apsStrideStarted
	apsStrideDone
	apsStrideDelimited
	apsElemStarted
	apsElemDelimited
)

func unexpectedCharacter(ts *TS, text []uint32, i int) bool {
	c := vm.PyUnicode_FromOrdinal(ts, rune(text[i]))
	if !c.IsNULL() {
		valueError(ts, "unexpected character %R at position %d", c, i+1)
	}
	return false
}

// inferDims is _infer_array_dims: the dimensions from the brace structure in
// the array literal. It also validates that the array literal is sane.
func (p *textArray) inferDims(ts *TS) (dims [arrayMaxdim]int32, ndims int, ok bool) {
	text := p.text[p.pos:]
	var strideLen, prevStrideLen [arrayMaxdim]int32
	for i := range strideLen {
		strideLen[i] = 1
	}
	nest, i := 0, 0
	inQuotes, empty := false, true
	state := apsStart
	for end := false; !end; i++ {
		item := false // the end of an item
		for !item {
			if i&0xfff == 0 && vm.X_Py_CheckVisits(ts, 0x1000) {
				return dims, 0, false
			}
			c := text[i]
			switch {
			case c == 0:
				valueError(ts, "unexpected end of string")
				return dims, 0, false
			case c == '"':
				if state != apsStrideStarted && state != apsElemDelimited && !(state == apsElemStarted && inQuotes) {
					return dims, 0, unexpectedCharacter(ts, text, i)
				}
				if inQuotes = !inQuotes; inQuotes {
					state, empty = apsElemStarted, false
				}
			case c == '\\':
				if state != apsStrideStarted && state != apsElemStarted && state != apsElemDelimited {
					return dims, 0, unexpectedCharacter(ts, text, i)
				}
				state, empty = apsElemStarted, false
				if text[i+1] == 0 {
					valueError(ts, "unexpected end of string")
					return dims, 0, false
				}
				i++
			case inQuotes:
				// Ignore everything inside the quotes.
			case c == '{':
				if state != apsStart && state != apsStrideStarted && state != apsStrideDelimited {
					return dims, 0, unexpectedCharacter(ts, text, i)
				}
				state = apsStrideStarted
				if nest >= arrayMaxdim {
					valueError(ts, "number of array dimensions (%d) exceed the maximum expected (%d)", nest, arrayMaxdim)
					return dims, 0, false
				}
				dims[nest] = 0
				nest++
				ndims = max(ndims, nest)
			case c == '}':
				if state != apsElemStarted && state != apsStrideDone && !(nest == 1 && state == apsStrideStarted) || nest == 0 {
					return dims, 0, unexpectedCharacter(ts, text, i)
				}
				state = apsStrideDone
				nest--
				if prevStrideLen[nest] != 0 && strideLen[nest] != prevStrideLen[nest] {
					valueError(ts, "inconsistent sub-array dimensions at position %d", i+1)
					return dims, 0, false
				}
				prevStrideLen[nest], strideLen[nest] = strideLen[nest], 1
				if nest == 0 {
					end, item = true, true
				} else {
					dims[nest-1]++
				}
			case c == p.delim:
				if state != apsElemStarted && state != apsStrideDone || nest == 0 {
					return dims, 0, unexpectedCharacter(ts, text, i)
				}
				if state == apsStrideDone {
					state = apsStrideDelimited
				} else {
					state = apsElemDelimited
				}
				item = true
				strideLen[nest-1]++
			case !isSpace(c):
				if state != apsStrideStarted && state != apsElemStarted && state != apsElemDelimited {
					return dims, 0, unexpectedCharacter(ts, text, i)
				}
				state, empty = apsElemStarted, false
			}
			if !item {
				i++
			}
		}
		if !empty {
			dims[ndims-1]++
		}
	}
	// only whitespace is allowed after the closing brace
	for ; text[i] != 0; i++ {
		if !isSpace(text[i]) {
			return dims, 0, unexpectedCharacter(ts, text, i)
		}
	}
	if empty {
		ndims = 0
	}
	return dims, ndims, true
}

func (p *textArray) decode(ts *TS, st *connectionSettings, decode decodeFunc) Value {
	given, ok := p.dimensions(ts)
	if !ok {
		return vm.NULL
	}
	if len(given) != 0 {
		// If dimensions were given, the '=' token is expected.
		if p.text[p.pos] != '=' {
			valueError(ts, "missing '=' after array dimensions")
			return vm.NULL
		}
		p.pos++
		p.skipSpaces()
	}
	dims, ndims, ok := p.inferDims(ts)
	if !ok {
		return vm.NULL
	}
	if len(given) != 0 {
		same := len(given) == ndims
		for i := 0; same && i < ndims; i++ {
			same = given[i] == dims[i]
		}
		if !same {
			valueError(ts, "specified array dimensions do not match array content")
			return vm.NULL
		}
	}

	// We iterate over the literal character by character, folding the escapes
	// in place and determining the boundaries of each element. inferDims has
	// seen that the braces and the quotes are balanced.
	text := p.text
	ptr := p.pos
	var strides [arrayMaxdim]*vm.ListObject
	var indexes [arrayMaxdim]int
	nest := 0
	for end := false; !end; {
		quoting, inQuotes, strip := false, false, true
		start, itemEnd, itemPtr := ptr, ptr, ptr
		level := 0
		for item := false; !item; ptr++ {
			if ptr&0xfff == 0 && vm.X_Py_CheckVisits(ts, 0x1000) {
				return vm.NULL
			}
			c := text[ptr]
			switch {
			case c == 0:
				valueError(ts, "unexpected end of string")
				return vm.NULL
			case c == '"':
				if inQuotes = !inQuotes; inQuotes {
					strip = false
				} else {
					itemEnd = itemPtr
				}
				quoting = true
			case c == '\\':
				// Quoted character, collapse the backslash.
				ptr++
				text[itemPtr] = text[ptr]
				itemPtr++
				quoting, strip, itemEnd = true, false, itemPtr
			case inQuotes:
				// Consume the string until we see the closing quote.
				text[itemPtr] = c
				itemPtr++
			case c == '{':
				// Nesting level increase.
				size := int(dims[nest])
				if !vm.X_PyMem_Fits(size * 16) {
					return vm.PyErr_NoMemory(ts)
				}
				list := vm.PyList_New(size)
				for i := range list.ObItem {
					list.ObItem[i] = vm.Py_None
				}
				if nest > 0 && !place(ts, strides[nest-1], indexes[nest-1], vm.ValueOf(list)) {
					return vm.NULL
				}
				strides[nest], indexes[nest] = list, 0
				nest++
			case c == '}':
				if level == 0 {
					// Make sure we keep track of which nesting level the item
					// belongs to, as the loop will continue to consume closing
					// braces until the delimiter or the end of input.
					level = nest
				}
				if nest--; nest == 0 {
					end, item = true, true
				}
			case c == p.delim:
				// Array element delimiter
				item = true
				if level == 0 {
					level = nest
				}
			case isSpace(c):
				if !strip {
					text[itemPtr] = c
					itemPtr++
				}
			default:
				text[itemPtr] = c
				itemPtr++
				strip, itemEnd = false, itemPtr
			}
		}
		if itemEnd == start && !quoting {
			// Empty array. The original leaves out "" here, too, and the list
			// then has a NULL in it, which ends the process.
			continue
		}
		v := vm.Py_None
		if s := text[start:itemEnd]; quoting || !isNull(s) {
			t := vm.PyUnicode_FromKindAndData(ts, 4, s)
			if t.IsNULL() {
				return vm.NULL
			}
			b, ok := pgString(ts, st, t)
			if !ok {
				return vm.NULL
			}
			if v = decode(ts, st, &frBuffer{bytesOf(b)}); v.IsNULL() {
				return vm.NULL
			}
		}
		if !place(ts, strides[level-1], indexes[level-1], v) {
			return vm.NULL
		}
		if nest > 0 {
			indexes[nest-1]++
		}
	}
	return vm.ValueOf(strides[0])
}

func isNull(s []uint32) bool {
	if len(s) != 4 {
		return false
	}
	for i, c := range "null" {
		if s[i]|0x20 != uint32(c) {
			return false
		}
	}
	return true
}

func place(ts *TS, list *vm.ListObject, i int, v Value) bool {
	if i >= len(list.ObItem) {
		valueError(ts, "array dimensions do not match array content")
		return false
	}
	list.ObItem[i] = v
	return true
}

/* ----- range.pyx */

// defined in postgresql/src/include/utils/rangetypes.h
const (
	rangeEmpty = 0x01 // range is empty
	rangeLbInc = 0x02 // lower bound is inclusive
	rangeUbInc = 0x04 // upper bound is inclusive
	rangeLbInf = 0x08 // lower bound is -infinity
	rangeUbInf = 0x10 // upper bound is +infinity
)

// rangeBounds returns the flags and the bounds of obj, a tuple, a list or a
// Range.
func rangeBounds(ts *TS, obj Value) (flags byte, lower, upper Value, ok bool) {
	lower, upper = vm.Py_None, vm.Py_None
	if vm.PyTuple_Check(obj) || vm.PyList_Check(obj) {
		n := vm.PyObject_Size(ts, obj)
		switch n {
		case -1:
			return
		case 0:
			return rangeEmpty, lower, upper, true
		case 1, 2:
		default:
			valueError(ts, "expected 0, 1 or 2 elements in range (got %d)", n)
			return
		}
		if lower = item(ts, obj, 0); lower.IsNULL() {
			return
		}
		if n == 1 {
			return rangeLbInc | rangeUbInf, lower, upper, true
		}
		if upper = item(ts, obj, 1); upper.IsNULL() {
			return
		}
		flags = rangeLbInc | rangeUbInc
		if vm.Is(lower, vm.Py_None) {
			flags |= rangeLbInf
		}
		if vm.Is(upper, vm.Py_None) {
			flags |= rangeUbInf
		}
		return flags, lower, upper, true
	}
	class := attr(ts, stateOf(ts).apgTypes, strRange)
	if class.IsNULL() {
		return
	}
	switch vm.PyObject_IsInstance(ts, obj, class) {
	case -1:
		return
	case 0:
		typeError(ts, "list, tuple or Range object expected (got type %S)", vm.TypeValue(vm.Py_TYPE(obj)))
		return
	}
	truth := func(name internedString) (bool, bool) {
		v := attr(ts, obj, name)
		if v.IsNULL() {
			return false, false
		}
		r := vm.PyObject_IsTrue(ts, v)
		return r > 0, r >= 0
	}
	empty, valid := truth(strIsempty)
	if !valid {
		return
	}
	if empty {
		return rangeEmpty, lower, upper, true
	}
	if lower = attr(ts, obj, strLower); lower.IsNULL() {
		return
	}
	if upper = attr(ts, obj, strUpper); upper.IsNULL() {
		return
	}
	for _, b := range [...]struct {
		name     internedString
		bound    Value
		inc, inf byte
	}{{strLowerInc, lower, rangeLbInc, rangeLbInf}, {strUpperInc, upper, rangeUbInc, rangeUbInf}} {
		inclusive, valid := truth(b.name)
		switch {
		case !valid:
			return
		case inclusive:
			flags |= b.inc
		case vm.Is(b.bound, vm.Py_None):
			flags |= b.inf
		}
	}
	return flags, lower, upper, true
}

func rangeEncode(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value, elem *codec) bool {
	flags, lower, upper, ok := rangeBounds(ts, obj)
	if !ok {
		return false
	}
	mark := buf.lengthMark()
	buf.byte(flags)
	if flags&(rangeEmpty|rangeLbInf) == 0 && !elem.encode(ts, st, buf, lower) {
		return false
	}
	if flags&(rangeEmpty|rangeUbInf) == 0 && !elem.encode(ts, st, buf, upper) {
		return false
	}
	return buf.setLength(ts, mark)
}

func rangeDecode(ts *TS, st *connectionSettings, buf *frBuffer, elem *codec) Value {
	flags, ok := buf.byte(ts)
	if !ok {
		return vm.NULL
	}
	lower, upper := vm.Py_None, vm.Py_None
	if flags&(rangeEmpty|rangeLbInf) == 0 {
		if lower = decodeElement(ts, st, buf, elem.decode); lower.IsNULL() {
			return vm.NULL
		}
	}
	if flags&(rangeEmpty|rangeUbInf) == 0 {
		if upper = decodeElement(ts, st, buf, elem.decode); upper.IsNULL() {
			return vm.NULL
		}
	}
	class := attr(ts, stateOf(ts).apgTypes, strRange)
	if class.IsNULL() {
		return vm.NULL
	}
	return callKw(ts, class, nil, keyword{strLower, lower}, keyword{strUpper, upper},
		keyword{strLowerInc, vm.PyBool_FromLong(flags&rangeLbInc != 0)},
		keyword{strUpperInc, vm.PyBool_FromLong(flags&rangeUbInc != 0)},
		keyword{strEmpty, vm.PyBool_FromLong(flags&rangeEmpty != 0)})
}

func multirangeEncode(ts *TS, st *connectionSettings, buf *writeBuffer, obj Value, elem *codec) bool {
	switch vm.PyObject_IsInstance(ts, obj, stateOf(ts).abcSequence) {
	case -1:
		return false
	case 0:
		typeError(ts, "expected a sequence (got type %R)", str(typeName(obj)))
		return false
	}
	mark := buf.lengthMark()
	buf.int32(0) // the number of elements
	if !forEach(ts, obj, func(_ int, v Value) bool { return rangeEncode(ts, st, buf, v, elem) }) {
		return false
	}
	n := vm.PyObject_Size(ts, obj)
	if n < 0 {
		return false
	}
	if n > maxInt32 {
		vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "too many elements in multirange value")
		return false
	}
	if len(buf.buf)-mark > maxInt32 {
		vm.PyErr_Format(ts, vm.PyExc_OverflowError, "size of encoded multirange datum exceeds the maximum allowed %d bytes", maxInt32-4)
		return false
	}
	end := len(buf.buf)
	buf.buf = buf.buf[:mark]
	buf.int32(int32(n))
	buf.buf = buf.buf[:end]
	return buf.setLength(ts, mark)
}

func multirangeDecode(ts *TS, st *connectionSettings, buf *frBuffer, elem *codec) Value {
	n, ok := buf.int32(ts)
	if !ok {
		return vm.NULL
	}
	if n < 0 {
		return protocolError(ts, "unexpected multirange size value: %d", int(n))
	}
	if !buf.holds(ts, int64(n), 4) {
		return vm.NULL
	}
	items := make([]Value, 0, n)
	for range n {
		size, ok := buf.int32(ts)
		if !ok || vm.X_Py_CheckVisit(ts) {
			return vm.NULL
		}
		if size == -1 {
			return protocolError(ts, "unexpected NULL element in multirange value")
		}
		b := buf.read(ts, int(size))
		if b == nil {
			return vm.NULL
		}
		v := rangeDecode(ts, st, &frBuffer{b}, elem)
		if v.IsNULL() {
			return vm.NULL
		}
		items = append(items, v)
	}
	return vm.PyList_FromSlice(items)
}
