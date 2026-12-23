// Translates Objects/stringlib/unicode_format.h of CPython 3.15.3, the
// implementation of str.format() and str.format_map(), with the _string
// module of Objects/unicodeobject.c, which exports its parsers to
// string.Formatter.

package vm

import (
	"unsafe"

	"github.com/i2y/orochi/internal/pyunicode"
)

/************************************************************************/
/***********   Global data structures and forward declarations  *********/
/************************************************************************/

// A SubString consists of the characters between two string or unicode
// pointers. orochi: str is nil where C's is NULL.
type SubString struct {
	str        *StrObject // borrowed reference
	start, end int
}

// AutoNumberState keeps track if we're auto-numbering fields.
type AutoNumberState int

// The auto-numbering states.
const (
	ANS_INIT AutoNumberState = iota
	ANS_AUTO
	ANS_MANUAL
)

// AutoNumber keeps track of our auto-numbering state, and which number
// field we're on.
type AutoNumber struct {
	an_state        AutoNumberState
	an_field_number int
}

/************************************************************************/
/**************************  Utility  functions  ************************/
/************************************************************************/

// AutoNumber_Init starts auto_number.
func AutoNumber_Init(auto_number *AutoNumber) {
	auto_number.an_state = ANS_INIT
	auto_number.an_field_number = 0
}

// SubString_init fills in a SubString from a pointer and length.
func SubString_init(str *SubString, s *StrObject, start, end int) {
	str.str = s
	str.start = start
	str.end = end
}

// SubString_new_object returns a new string. if str->str is NULL, return
// None.
func SubString_new_object(str *SubString) Value {
	if str.str == nil {
		return Py_None
	}
	return PyUnicode_Substring(str.str, str.start, str.end).value()
}

// SubString_new_object_or_empty returns a new string. if str->str is NULL,
// return a new empty string.
func SubString_new_object_or_empty(str *SubString) Value {
	if str.str == nil {
		return unicode_empty.value()
	}
	return SubString_new_object(str)
}

// autonumber_state_error returns 1 if an error has been detected switching
// between automatic field numbering and manual field specification, else
// return 0. Set ValueError on error.
func autonumber_state_error(ts *ThreadState, state AutoNumberState, field_name_is_empty bool) int {
	if state == ANS_MANUAL {
		if field_name_is_empty {
			PyErr_SetString(ts, PyExc_ValueError, "cannot switch from "+
				"manual field specification to "+
				"automatic field numbering")
			return 1
		}
	} else {
		if !field_name_is_empty {
			PyErr_SetString(ts, PyExc_ValueError, "cannot switch from "+
				"automatic field numbering to "+
				"manual field specification")
			return 1
		}
	}
	return 0
}

/************************************************************************/
/***********  Format string parsing -- integers and identifiers *********/
/************************************************************************/

// get_integer_SubString returns the integer of the decimal digits str, or
// -1 (with an exception set on overflow). orochi: C's get_integer, whose
// name Python/formatter_unicode.c's get_integer (formatter_unicode.go)
// has.
func get_integer_SubString(ts *ThreadState, str *SubString) int {
	accumulator := 0
	var digitval int

	// empty string is an error
	if str.start >= str.end {
		return -1
	}

	for i := str.start; i < str.end; i++ {
		digitval = pyunicode.ToDecimalDigit(PyUnicode_READ_CHAR(str.str, i))
		if digitval < 0 {
			return -1
		}
		// Detect possible overflow before it happens:
		//
		//    accumulator * 10 + digitval > PY_SSIZE_T_MAX if and only if
		//    accumulator > (PY_SSIZE_T_MAX - digitval) / 10.
		if accumulator > (maxSsize-digitval)/10 {
			PyErr_Format(ts, PyExc_ValueError,
				"Too many decimal digits in format string")
			return -1
		}
		accumulator = accumulator*10 + digitval
	}
	return accumulator
}

/************************************************************************/
/******** Functions to get field objects and specification strings ******/
/************************************************************************/

// getattr does the equivalent of obj.name.
func getattr(ts *ThreadState, obj Value, name *SubString) Value {
	str := SubString_new_object(name)
	if str.IsNULL() {
		return NULL
	}
	return PyObject_GetAttr(ts, obj, str)
}

// getitem_sequence does the equivalent of obj[idx], where obj is a
// sequence.
func getitem_sequence(ts *ThreadState, obj Value, idx int) Value {
	return PySequence_GetItem(ts, obj, idx)
}

// getitem_idx does the equivalent of obj[idx], where obj is not a
// sequence.
func getitem_idx(ts *ThreadState, obj Value, idx int) Value {
	idx_obj := PyLong_FromSsize_t(idx)
	if idx_obj.IsNULL() {
		return NULL
	}
	return PyObject_GetItem(ts, obj, idx_obj)
}

// getitem_str does the equivalent of obj[name].
func getitem_str(ts *ThreadState, obj Value, name *SubString) Value {
	str := SubString_new_object(name)
	if str.IsNULL() {
		return NULL
	}
	return PyObject_GetItem(ts, obj, str)
}

// FieldNameIterator iterates over the attribute and item lookups of a
// field name.
type FieldNameIterator struct {
	// the entire string we're parsing. we assume that someone else is
	// managing its lifetime, and that it will exist for the lifetime of
	// the iterator. can be empty
	str SubString

	// index to where we are inside field_name
	index int
}

// FieldNameIterator_init starts self at s[start:end].
func FieldNameIterator_init(self *FieldNameIterator, s *StrObject,
	start, end int) int {
	SubString_init(&self.str, s, start, end)
	self.index = start
	return 1
}

// _FieldNameIterator_attr sets name to the attribute name at the
// iterator.
func _FieldNameIterator_attr(self *FieldNameIterator, name *SubString) int {
	var c rune

	name.str = self.str.str
	name.start = self.index

	// return everything until '.' or '['
	for self.index < self.str.end {
		c = PyUnicode_READ_CHAR(self.str.str, self.index)
		self.index++
		switch c {
		case '[', '.':
			// backup so that we this character will be seen next time
			self.index--
		default:
			continue
		}
		break
	}
	// end of string is okay
	name.end = self.index
	return 1
}

// _FieldNameIterator_item sets name to the item key at the iterator.
func _FieldNameIterator_item(ts *ThreadState, self *FieldNameIterator, name *SubString) int {
	bracket_seen := false
	var c rune

	name.str = self.str.str
	name.start = self.index

	// return everything until ']'
	for self.index < self.str.end {
		c = PyUnicode_READ_CHAR(self.str.str, self.index)
		self.index++
		switch c {
		case ']':
			bracket_seen = true
		default:
			continue
		}
		break
	}
	// make sure we ended with a ']'
	if !bracket_seen {
		PyErr_SetString(ts, PyExc_ValueError, "Missing ']' in format string")
		return 0
	}

	// end of string is okay
	// don't include the ']'
	name.end = self.index - 1
	return 1
}

// FieldNameIterator_next returns 0 on error, 1 on non-error termination,
// and 2 if it returns a value.
func FieldNameIterator_next(ts *ThreadState, self *FieldNameIterator, is_attribute *bool,
	name_idx *int, name *SubString) int {
	// check at end of input
	if self.index >= self.str.end {
		return 1
	}

	c := PyUnicode_READ_CHAR(self.str.str, self.index)
	self.index++
	switch c {
	case '.':
		*is_attribute = true
		if _FieldNameIterator_attr(self, name) == 0 {
			return 0
		}
		*name_idx = -1
	case '[':
		*is_attribute = false
		if _FieldNameIterator_item(ts, self, name) == 0 {
			return 0
		}
		*name_idx = get_integer_SubString(ts, name)
		if *name_idx == -1 && PyErr_Occurred(ts) != nil {
			return 0
		}
	default:
		// Invalid character follows ']'
		PyErr_SetString(ts, PyExc_ValueError, "Only '.' or '[' may "+
			"follow ']' in format field specifier")
		return 0
	}

	// empty string is an error
	if name.start == name.end {
		PyErr_SetString(ts, PyExc_ValueError, "Empty attribute in format string")
		return 0
	}

	return 2
}

// field_name_split splits the field name str[start:end].
//
// input: field_name
// output: 'first' points to the part before the first '[' or '.'
//
//	'first_idx' is -1 if 'first' is not an integer, otherwise
//	            it's the value of first converted to an integer
//	'rest' is an iterator to return the rest
func field_name_split(ts *ThreadState, str *StrObject, start, end int, first *SubString,
	first_idx *int, rest *FieldNameIterator,
	auto_number *AutoNumber) int {
	var c rune
	i := start
	var field_name_is_empty bool
	var using_numeric_index bool

	// find the part up until the first '.' or '['
	for i < end {
		c = PyUnicode_READ_CHAR(str, i)
		i++
		switch c {
		case '[', '.':
			// backup so that we this character is available to the
			// "rest" iterator
			i--
		default:
			continue
		}
		break
	}

	// set up the return values
	SubString_init(first, str, start, i)
	FieldNameIterator_init(rest, str, i, end)

	// see if "first" is an integer, in which case it's used as an index
	*first_idx = get_integer_SubString(ts, first)
	if *first_idx == -1 && PyErr_Occurred(ts) != nil {
		return 0
	}

	field_name_is_empty = first.start >= first.end

	// If the field name is omitted or if we have a numeric index
	// specified, then we're doing numeric indexing into args.
	using_numeric_index = field_name_is_empty || *first_idx != -1

	// We always get here exactly one time for each field we're
	// processing. And we get here in field order (counting by left
	// braces). So this is the perfect place to handle automatic field
	// numbering if the field name is omitted.

	// Check if we need to do the auto-numbering. It's not needed if we're
	// called from string.Format routines, because it's handled in that
	// class by itself.
	if auto_number != nil {
		// Initialize our auto numbering state if this is the first time
		// we're either auto-numbering or manually numbering.
		if auto_number.an_state == ANS_INIT && using_numeric_index {
			if field_name_is_empty {
				auto_number.an_state = ANS_AUTO
			} else {
				auto_number.an_state = ANS_MANUAL
			}
		}

		// Make sure our state is consistent with what we're doing this
		// time through. Only check if we're using a numeric index.
		if using_numeric_index {
			if autonumber_state_error(ts, auto_number.an_state,
				field_name_is_empty) != 0 {
				return 0
			}
		}
		// Zero length field means we want to do auto-numbering of the
		// fields.
		if field_name_is_empty {
			*first_idx = auto_number.an_field_number
			auto_number.an_field_number++
		}
	}

	return 1
}

// get_field_object returns the object inside {}, before the format_spec.
// It handles getindex and getattr lookups and consumes the entire input
// string.
func get_field_object(ts *ThreadState, input *SubString, args, kwargs Value,
	auto_number *AutoNumber) Value {
	var obj Value
	var ok int
	var is_attribute bool
	var name SubString
	var first SubString
	var index int
	var rest FieldNameIterator

	if field_name_split(ts, input.str, input.start, input.end, &first,
		&index, &rest, auto_number) == 0 {
		goto error
	}

	if index == -1 {
		// look up in kwargs
		key := SubString_new_object(&first)
		if key.IsNULL() {
			goto error
		}
		if kwargs.IsNULL() {
			PyErr_SetObject(ts, PyExc_KeyError, key)
			goto error
		}
		// Use PyObject_GetItem instead of PyDict_GetItem because this code
		// is no longer just used with kwargs. It might be passed a
		// non-dict when called through format_map.
		obj = PyObject_GetItem(ts, kwargs, key)
		if obj.IsNULL() {
			goto error
		}
	} else {
		// If args is NULL, we have a format string with a positional field
		// with only kwargs to retrieve it from. This can only happen when
		// used with format_map(), where positional arguments are not
		// allowed.
		if args.IsNULL() {
			PyErr_SetString(ts, PyExc_ValueError, "Format string contains "+
				"positional fields")
			goto error
		}

		// look up in args
		obj = PySequence_GetItem(ts, args, index)
		if obj.IsNULL() {
			PyErr_Format(ts, PyExc_IndexError,
				"Replacement index %zd out of range for positional "+
					"args tuple",
				index)
			goto error
		}
	}

	// iterate over the rest of the field_name
	for {
		ok = FieldNameIterator_next(ts, &rest, &is_attribute, &index,
			&name)
		if ok != 2 {
			break
		}
		var tmp Value

		if is_attribute {
			// getattr lookup "."
			tmp = getattr(ts, obj, &name)
		} else
		// getitem lookup "[]"
		if index == -1 {
			tmp = getitem_str(ts, obj, &name)
		} else if PySequence_Check(obj) {
			tmp = getitem_sequence(ts, obj, index)
		} else {
			// not a sequence
			tmp = getitem_idx(ts, obj, index)
		}
		if tmp.IsNULL() {
			goto error
		}

		// assign to obj
		obj = tmp
	}
	// end of iterator, this is the non-error case
	if ok == 1 {
		return obj
	}
error:
	return NULL
}

/************************************************************************/
/*****************  Field rendering functions  **************************/
/************************************************************************/

// render_field is the main function in this section. It takes the field
// object and field specification string generated by get_field_and_spec,
// and renders the field into the output string.
//
// render_field calls fieldobj.__format__(format_spec) method, and appends
// to the output.
func render_field(ts *ThreadState, fieldobj Value, format_spec *SubString, writer *PyUnicodeWriter) int {
	ok := 0
	var result Value
	var format_spec_object Value
	var formatter func(ts *ThreadState, writer *PyUnicodeWriter, obj Value, format_spec Value, start, end int) int
	var err int

	// If we know the type exactly, skip the lookup of __format__ and just
	// call the formatter directly.
	if PyUnicode_CheckExact(fieldobj) {
		formatter = _PyUnicode_FormatAdvancedWriter
	} else if PyLong_CheckExact(fieldobj) {
		formatter = _PyLong_FormatAdvancedWriter
	} else if PyFloat_CheckExact(fieldobj) {
		formatter = _PyFloat_FormatAdvancedWriter
	} else if PyComplex_CheckExact(fieldobj) {
		formatter = _PyComplex_FormatAdvancedWriter
	}

	if s := format_spec.str; formatter != nil && s != nil && s.ascii && format_spec.start < format_spec.end {
		// orochi: the usual specifications.
		var p shortSpec
		if p.parse(s.data[format_spec.start:format_spec.end]) {
			var buf [128]byte
			if PyUnicode_CheckExact(fieldobj) && p.whole(asStr(fieldobj)) {
				return b2i(_PyUnicodeWriter_WriteStr(ts, writer, asStr(fieldobj)) == 0)
			} else if out, ok := p.append(buf[:0], fieldobj); ok {
				return b2i(writer.WriteASCII(ts, unsafe.String(unsafe.SliceData(out), len(out))) == 0)
			}
		}
	}

	if formatter != nil {
		// we know exactly which formatter will be called when __format__
		// is looked up, so call it directly, instead.
		var spec Value
		if format_spec.str != nil {
			spec = format_spec.str.value()
		}
		err = formatter(ts, writer, fieldobj, spec,
			format_spec.start, format_spec.end)
		if err == 0 {
			return 1
		}
		return 0
	} else {
		// We need to create an object out of the pointers we have, because
		// __format__ takes a string/unicode object for format_spec.
		if format_spec.str != nil {
			format_spec_object = PyUnicode_Substring(format_spec.str,
				format_spec.start,
				format_spec.end).value()
		} else {
			format_spec_object = unicode_empty.value()
		}

		result = PyObject_Format(ts, fieldobj, format_spec_object)
	}
	if result.IsNULL() {
		goto done
	}

	if _PyUnicodeWriter_WriteStr(ts, writer, asStr(result)) == -1 {
		goto done
	}
	ok = 1

done:
	return ok
}

// parse_field parses the field str (after its '{') into its field name,
// format spec and conversion.
func parse_field(ts *ThreadState, str *SubString, field_name *SubString, format_spec *SubString,
	format_spec_needs_expanding *bool, conversion *rune) int {
	// Note this function works if the field name is zero length, which is
	// good. Zero length field names are handled later, in
	// field_name_split.

	var c rune

	// initialize these, as they may be empty
	*conversion = 0
	SubString_init(format_spec, nil, 0, 0)

	// Search for the field name. it's terminated by the end of the
	// string, or a ':' or '!'
	field_name.str = str.str
	field_name.start = str.start
	for str.start < str.end {
		c = PyUnicode_READ_CHAR(str.str, str.start)
		str.start++
		switch c {
		case '{':
			PyErr_SetString(ts, PyExc_ValueError, "unexpected '{' in field name")
			return 0
		case '[':
			for ; str.start < str.end; str.start++ {
				if PyUnicode_READ_CHAR(str.str, str.start) == ']' {
					break
				}
			}
			continue
		case '}', ':', '!':
		default:
			continue
		}
		break
	}

	field_name.end = str.start - 1
	if c == '!' || c == ':' {
		var count int
		// we have a format specifier and/or a conversion
		// don't include the last character

		// see if there's a conversion specifier
		if c == '!' {
			// there must be another character present
			if str.start >= str.end {
				PyErr_SetString(ts, PyExc_ValueError,
					"end of string while looking for conversion "+
						"specifier")
				return 0
			}
			*conversion = PyUnicode_READ_CHAR(str.str, str.start)
			str.start++

			if str.start < str.end {
				c = PyUnicode_READ_CHAR(str.str, str.start)
				str.start++
				if c == '}' {
					return 1
				}
				if c != ':' {
					PyErr_SetString(ts, PyExc_ValueError,
						"expected ':' after conversion specifier")
					return 0
				}
			}
		}
		format_spec.str = str.str
		format_spec.start = str.start
		count = 1
		for str.start < str.end {
			c = PyUnicode_READ_CHAR(str.str, str.start)
			str.start++
			switch c {
			case '{':
				*format_spec_needs_expanding = true
				count++
			case '}':
				count--
				if count == 0 {
					format_spec.end = str.start - 1
					return 1
				}
			default:
			}
		}

		PyErr_SetString(ts, PyExc_ValueError, "unmatched '{' in format spec")
		return 0
	} else if c != '}' {
		PyErr_SetString(ts, PyExc_ValueError, "expected '}' before end of string")
		return 0
	}

	return 1
}

/************************************************************************/
/******* Output string allocation and escape-to-markup processing  ******/
/************************************************************************/

// MarkupIterator breaks the string into pieces of either literal text, or
// things inside {} that need to be marked up. it is designed to make it
// easy to wrap a Python iterator around it, for use with the Formatter
// class
type MarkupIterator struct {
	str SubString
}

// MarkupIterator_init starts self at str[start:end].
func MarkupIterator_init(self *MarkupIterator, str *StrObject,
	start, end int) int {
	SubString_init(&self.str, str, start, end)
	return 1
}

// MarkupIterator_next returns 0 on error, 1 on non-error termination, and
// 2 if it got a string (or something to be expanded).
func MarkupIterator_next(ts *ThreadState, self *MarkupIterator, literal *SubString,
	field_present *bool, field_name *SubString,
	format_spec *SubString, conversion *rune,
	format_spec_needs_expanding *bool) int {
	var at_end bool
	var c rune
	var start int
	var length int
	markup_follows := false

	// initialize all of the output variables
	SubString_init(literal, nil, 0, 0)
	SubString_init(field_name, nil, 0, 0)
	SubString_init(format_spec, nil, 0, 0)
	*conversion = 0
	*format_spec_needs_expanding = false
	*field_present = false

	// No more input, end of iterator. This is the normal exit path.
	if self.str.start >= self.str.end {
		return 1
	}

	start = self.str.start

	// First read any literal text. Read until the end of string, an
	// escaped '{' or '}', or an unescaped '{'. In order to never allocate
	// memory and so I can just pass pointers around, if there's an escaped
	// '{' or '}' then we'll return the literal including the brace, but no
	// format object. The next time through, we'll return the rest of the
	// literal, skipping past the second consecutive brace.
	for self.str.start < self.str.end {
		c = PyUnicode_READ_CHAR(self.str.str, self.str.start)
		self.str.start++
		switch c {
		case '{', '}':
			markup_follows = true
		default:
			continue
		}
		break
	}

	at_end = self.str.start >= self.str.end
	length = self.str.start - start

	if (c == '}') && (at_end ||
		(c != PyUnicode_READ_CHAR(self.str.str,
			self.str.start))) {
		PyErr_SetString(ts, PyExc_ValueError, "Single '}' encountered "+
			"in format string")
		return 0
	}
	if at_end && c == '{' {
		PyErr_SetString(ts, PyExc_ValueError, "Single '{' encountered "+
			"in format string")
		return 0
	}
	if !at_end {
		if c == PyUnicode_READ_CHAR(self.str.str, self.str.start) {
			// escaped } or {, skip it in the input. there is no markup
			// object following us, just this literal text
			self.str.start++
			markup_follows = false
		} else {
			length--
		}
	}

	// record the literal text
	literal.str = self.str.str
	literal.start = start
	literal.end = start + length

	if !markup_follows {
		return 2
	}

	// this is markup; parse the field
	*field_present = true
	if parse_field(ts, &self.str, field_name, format_spec,
		format_spec_needs_expanding, conversion) == 0 {
		return 0
	}
	return 2
}

// do_conversion does the !r or !s conversion on obj.
func do_conversion(ts *ThreadState, obj Value, conversion rune) Value {
	// XXX in pre-3.0, do we need to convert this to unicode, since it
	// might have returned a string?
	switch conversion {
	case 'r':
		return PyObject_Repr(ts, obj)
	case 's':
		return PyObject_Str(ts, obj)
	case 'a':
		return PyObject_ASCII(ts, obj)
	default:
		if conversion > 32 && conversion < 127 {
			// It's the ASCII subrange; casting to char is safe (assuming
			// the execution character set is an ASCII superset).
			PyErr_Format(ts, PyExc_ValueError,
				"Unknown conversion specifier %c",
				int(conversion))
		} else {
			PyErr_Format(ts, PyExc_ValueError,
				"Unknown conversion specifier \\x%x",
				uint32(conversion))
		}
		return NULL
	}
}

// output_markup, given:
//
//	{field_name!conversion:format_spec}
//
// computes the result and writes it to output. format_spec_needs_expanding
// is an optimization. if it's false, just output the string directly,
// otherwise recursively expand the format_spec string.
//
// field_name is allowed to be zero length, in which case we are doing auto
// field numbering.
func output_markup(ts *ThreadState, field_name *SubString, format_spec *SubString,
	format_spec_needs_expanding bool, conversion rune,
	writer *PyUnicodeWriter, args, kwargs Value,
	recursion_depth int, auto_number *AutoNumber) int {
	var tmp Value
	var fieldobj Value
	var expanded_format_spec SubString
	var actual_format_spec *SubString
	result := 0

	// convert field_name to an object
	fieldobj = get_field_object(ts, field_name, args, kwargs, auto_number)
	if fieldobj.IsNULL() {
		goto done
	}

	if conversion != 0 {
		tmp = do_conversion(ts, fieldobj, conversion)
		if tmp.IsNULL() {
			goto done
		}

		// do the assignment, transferring ownership: fieldobj = tmp
		fieldobj = tmp
		tmp = NULL
	}

	// if needed, recursively compute the format_spec
	if format_spec_needs_expanding {
		tmp = build_string(ts, format_spec, args, kwargs, recursion_depth-1,
			auto_number)
		if tmp.IsNULL() {
			goto done
		}

		// note that in the case we're expanding the format string, tmp
		// must be kept around until after the call to render_field.
		SubString_init(&expanded_format_spec, asStr(tmp), 0, PyUnicode_GET_LENGTH(asStr(tmp)))
		actual_format_spec = &expanded_format_spec
	} else {
		actual_format_spec = format_spec
	}

	if render_field(ts, fieldobj, actual_format_spec, writer) == 0 {
		goto done
	}

	result = 1

done:
	return result
}

// do_markup is the top-level loop for the format() method. It searches
// through the format string for escapes to markup codes, and calls other
// functions to move non-markup text to the output, and to perform the
// markup to the output.
func do_markup(ts *ThreadState, input *SubString, args, kwargs Value,
	writer *PyUnicodeWriter, recursion_depth int, auto_number *AutoNumber) int {
	var iter MarkupIterator
	var format_spec_needs_expanding bool
	var result int
	var field_present bool
	var literal SubString
	var field_name SubString
	var format_spec SubString
	var conversion rune

	MarkupIterator_init(&iter, input.str, input.start, input.end)
	for {
		result = MarkupIterator_next(ts, &iter, &literal, &field_present,
			&field_name, &format_spec,
			&conversion,
			&format_spec_needs_expanding)
		if result != 2 {
			break
		}
		if literal.end != literal.start {
			if !field_present && iter.str.start == iter.str.end {
				writer.overallocate = false
			}
			if _PyUnicodeWriter_WriteSubstring(ts, writer, literal.str,
				literal.start, literal.end) < 0 {
				return 0
			}
		}

		if field_present {
			if iter.str.start == iter.str.end {
				writer.overallocate = false
			}
			if output_markup(ts, &field_name, &format_spec,
				format_spec_needs_expanding, conversion, writer,
				args, kwargs, recursion_depth, auto_number) == 0 {
				return 0
			}
		}
	}
	return result
}

// build_string allocates the output string and then calls do_markup to do
// the heavy lifting.
func build_string(ts *ThreadState, input *SubString, args, kwargs Value,
	recursion_depth int, auto_number *AutoNumber) Value {
	var writer PyUnicodeWriter

	// check the recursion level
	if recursion_depth <= 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"Max string recursion exceeded")
		return NULL
	}

	_PyUnicodeWriter_Init(&writer)
	writer.overallocate = true
	// As in PyUnicode_Format, CPython's +100 is only an allocation-size
	// heuristic. A smaller one lets short results use their inline backing;
	// geometric growth still bounds copying for large results.
	writer.min_length = PyUnicode_GET_LENGTH(input.str) + 16

	if do_markup(ts, input, args, kwargs, &writer, recursion_depth,
		auto_number) == 0 {
		_PyUnicodeWriter_Dealloc(&writer)
		return NULL
	}

	return _PyUnicodeWriter_Finish(ts, &writer)
}

/************************************************************************/
/*********** main routine ***********************************************/
/************************************************************************/

// fastSimpleFormatASCII handles format strings whose replacement fields are
// only the automatically numbered empty field "{}", with no escapes, nested
// specifications or conversions. That is the common machine-generated
// formatting case. Anything more interesting returns hit=false for the full
// parser, which also owns every error case. Only exact str arguments and
// inline ints are inserted here; other objects can have their own
// __format__, so they go to the full parser too.
func fastSimpleFormatASCII(ts *ThreadState, self, args Value) (res Value, hit bool) {
	format := asStr(self)
	if !format.ascii {
		return NULL, false
	}
	data := format.data
	fields := 0
	literalBytes := 0
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '{':
			if i+1 >= len(data) || data[i+1] != '}' {
				return NULL, false
			}
			fields++
			i++
		case '}':
			return NULL, false
		default:
			literalBytes++
		}
	}
	if len(data) == 0 {
		return unicode_empty.value(), true
	}
	if fields == 0 {
		return self, true
	}
	if args.IsNULL() || !PyTuple_CheckExact(args) || fields > len(asTuple(args).ObItem) {
		return NULL, false
	}

	if n := fields * int(unsafe.Sizeof(0)); n >= memLargeAlloc && allocTooLarge(n) {
		return NULL, false // the full parser raises
	}
	argvals := asTuple(args).ObItem
	total := literalBytes
	intDigits := make([]int, fields)
	for i := 0; i < fields; i++ {
		arg := argvals[i]
		if PyUnicode_CheckExact(arg) {
			s := asStr(arg)
			if !s.ascii {
				return NULL, false
			}
			total += len(s.data)
		} else if arg.isSmallInt() {
			v := arg.smallInt()
			n := 1
			for u := absUint64(v); u >= 10; u /= 10 {
				n++
			}
			if v < 0 {
				n++
			}
			intDigits[i] = n
			total += n
		} else {
			return NULL, false
		}
		if total < 0 || total > maxSsize {
			return NULL, false
		}
	}

	if last := argvals[fields-1]; total > 0 && data[len(data)-1] == '}' && PyUnicode_CheckExact(last) && len(asStr(last).data) == total {
		// The writer takes the str of the last field when it has nothing before.
		return last, true
	}
	if total >= memLargeAlloc && allocTooLarge(total) {
		return NULL, false
	}
	out := newStrAlloc(total, PyUnicode_1BYTE_KIND, true)
	buf := PyUnicode_DATA(out)
	pos := 0
	field := 0
	for i := 0; i < len(data); i++ {
		if data[i] != '{' {
			buf[pos] = data[i]
			pos++
			continue
		}
		i++ // the closing brace of a field certified above
		arg := argvals[field]
		field++
		if PyUnicode_CheckExact(arg) {
			s := asStr(arg)
			pos += copy(buf[pos:], s.data)
			continue
		}
		v := arg.smallInt()
		end := pos + intDigits[field-1]
		u := absUint64(v)
		for j := end - 1; j >= pos; j-- {
			buf[j] = byte('0' + u%10)
			u /= 10
		}
		if v < 0 {
			buf[pos] = '-'
		}
		pos = end
	}
	if pos != total {
		return NULL, false
	}
	return unicode_result(out).value(), true
}

// do_string_format is str.format(*args, **kwargs): this is the main entry
// point. args and kwargs are nil when there are none.
func do_string_format(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var argsObj, kwargsObj Value
	if args != nil {
		argsObj = args.value()
	}
	if kwargs != nil {
		kwargsObj = kwargs.value()
	}
	return do_string_format_obj(ts, self, argsObj, kwargsObj)
}

// do_string_format_obj is C's do_string_format(self, args, kwargs), whose
// args and kwargs are objects or NULL. orochi: the method do_string_format
// takes them as a tuple and a dict, and do_string_format_map passes any
// mapping in kwargs.
func do_string_format_obj(ts *ThreadState, self Value, args, kwargs Value) Value {
	if kwargs.IsNULL() {
		if res, hit := fastSimpleFormatASCII(ts, self, args); hit {
			return res
		}
	}
	var input SubString

	// PEP 3101 says only 2 levels, so that
	//     "{0:{1}}".format('abc', 's')            # works
	//     "{0:{1:{2}}}".format('abc', 's', '')    # fails
	recursion_depth := 2

	var auto_number AutoNumber
	AutoNumber_Init(&auto_number)
	SubString_init(&input, asStr(self), 0, PyUnicode_GET_LENGTH(asStr(self)))
	return build_string(ts, &input, args, kwargs, recursion_depth, &auto_number)
}

// do_string_format_map is str.format_map(mapping).
func do_string_format_map(ts *ThreadState, self Value, obj Value) Value {
	return do_string_format_obj(ts, self, NULL, obj)
}

/************************************************************************/
/*********** formatteriterator ******************************************/
/************************************************************************/

// This is used to implement string.Formatter.vparse(). It exists so
// Formatter can share code with the built in unicode.format() method.
// It's really just a wrapper around MarkupIterator that is callable from
// Python.

// formatteriterobject is the iterator formatter_parser returns.
type formatteriterobject struct {
	Object
	str       Value
	it_markup MarkupIterator
}

// formatteriter_next returns a tuple:
//
//	(literal, field_name, format_spec, conversion)
//
// literal is any literal text to output. might be zero length field_name
// is the string before the ':'. might be None format_spec is the string
// after the ':'. mibht be None conversion is either None, or the string
// after the '!'
func formatteriter_next(ts *ThreadState, op Value) Value {
	it := cast[formatteriterobject](op.O)
	var literal SubString
	var field_name SubString
	var format_spec SubString
	var conversion rune
	var format_spec_needs_expanding bool
	var field_present bool
	result := MarkupIterator_next(ts, &it.it_markup, &literal, &field_present,
		&field_name, &format_spec, &conversion,
		&format_spec_needs_expanding)

	// all of the SubString objects point into it->str, so no memory
	// management needs to be done on them
	if result == 0 || result == 1 {
		// if 0, error has already been set, if 1, iterator is empty
		return NULL
	} else {
		var literal_str Value
		var field_name_str Value
		var format_spec_str Value
		var conversion_str Value
		var tuple Value

		literal_str = SubString_new_object(&literal)
		if literal_str.IsNULL() {
			goto done
		}

		field_name_str = SubString_new_object(&field_name)
		if field_name_str.IsNULL() {
			goto done
		}

		// if field_name is non-zero length, return a string for
		// format_spec (even if zero length), else return None
		if field_present {
			format_spec_str = SubString_new_object_or_empty(&format_spec)
		} else {
			format_spec_str = SubString_new_object(&format_spec)
		}
		if format_spec_str.IsNULL() {
			goto done
		}

		// if the conversion is not specified, return a None, otherwise
		// create a one length string with the conversion character
		if conversion == 0 {
			conversion_str = Py_None
		} else {
			conversion_str = PyUnicode_FromKindAndData(ts, PyUnicode_4BYTE_KIND,
				[]uint32{uint32(conversion)})
		}
		if conversion_str.IsNULL() {
			goto done
		}

		tuple = PyTuple_Pack(literal_str, field_name_str, format_spec_str,
			conversion_str)
	done:
		return tuple
	}
}

// PyFormatterIter_Type is the type of the iterators formatter_parser
// returns.
var PyFormatterIter_Type TypeObject

// formatter_parser is _string.formatter_parser(str): it is used to
// implement string.Formatter.vformat. it parses a string and returns
// tuples describing the parsed elements. It's a wrapper around
// stringlib/string_format.h's MarkupIterator
func formatter_parser(ts *ThreadState, module Value, self Value) Value {
	if !PyUnicode_Check(self) {
		PyErr_Format(ts, PyExc_TypeError, "expected str, got %s", Py_TYPE(self).TpName)
		return NULL
	}

	it := &formatteriterobject{Object: Object{ObType: &PyFormatterIter_Type}}

	// take ownership, give the object to the iterator
	it.str = self

	// initialize the contained MarkupIterator
	MarkupIterator_init(&it.it_markup, asStr(self), 0, PyUnicode_GET_LENGTH(asStr(self)))
	return valueOf(it)
}

/************************************************************************/
/*********** fieldnameiterator ******************************************/
/************************************************************************/

// This is used to implement string.Formatter.vparse(). It parses the
// field name into attribute and item values. It's a Python-callable
// wrapper around FieldNameIterator

// fieldnameiterobject is the iterator formatter_field_name_split returns.
type fieldnameiterobject struct {
	Object
	str      Value
	it_field FieldNameIterator
}

// fieldnameiter_next returns a tuple:
//
//	(is_attr, value)
//
// is_attr is true if we used attribute syntax (e.g., '.foo') false if we
// used index syntax (e.g., '[foo]') value is an integer or string
func fieldnameiter_next(ts *ThreadState, op Value) Value {
	it := cast[fieldnameiterobject](op.O)
	var result int
	var is_attr bool
	var idx int
	var name SubString

	result = FieldNameIterator_next(ts, &it.it_field, &is_attr,
		&idx, &name)
	if result == 0 || result == 1 {
		// if 0, error has already been set, if 1, iterator is empty
		return NULL
	} else {
		var result Value
		var is_attr_obj Value
		var obj Value

		is_attr_obj = PyBool_FromLong(is_attr)
		if is_attr_obj.IsNULL() {
			goto done
		}

		// either an integer or a string
		if idx != -1 {
			obj = PyLong_FromSsize_t(idx)
		} else {
			obj = SubString_new_object(&name)
		}
		if obj.IsNULL() {
			goto done
		}

		// return a tuple of values
		result = PyTuple_Pack(is_attr_obj, obj)

	done:
		return result
	}
}

// PyFieldNameIter_Type is the type of the iterators
// formatter_field_name_split returns.
var PyFieldNameIter_Type TypeObject

// formatter_field_name_split is _string.formatter_field_name_split(str):
// it is used to implement string.Formatter.vformat. it takes a PEP 3101
// "field name", and returns a tuple of (first, rest): "first", the part
// before the first '.' or '['; and "rest", an iterator for the rest of the
// field name. it's a wrapper around stringlib/string_format.h's
// field_name_split. The iterator it returns is a FieldNameIterator
func formatter_field_name_split(ts *ThreadState, module Value, self Value) Value {
	var first SubString
	var first_idx int
	var it *fieldnameiterobject

	var first_obj Value
	var result Value

	if !PyUnicode_Check(self) {
		PyErr_Format(ts, PyExc_TypeError, "expected str, got %s", Py_TYPE(self).TpName)
		return NULL
	}

	it = &fieldnameiterobject{Object: Object{ObType: &PyFieldNameIter_Type}}

	// take ownership, give the object to the iterator. this is just to
	// keep the field_name alive
	it.str = self

	// Pass in auto_number = NULL. We'll return an empty string for
	// first_obj in that case.
	if field_name_split(ts, asStr(self), 0, PyUnicode_GET_LENGTH(asStr(self)),
		&first, &first_idx, &it.it_field, nil) == 0 {
		goto done
	}

	// first becomes an integer, if possible; else a string
	if first_idx != -1 {
		first_obj = PyLong_FromSsize_t(first_idx)
	} else {
		// convert "first" into a string object
		first_obj = SubString_new_object(&first)
	}
	if first_obj.IsNULL() {
		goto done
	}

	// return a tuple of values
	result = PyTuple_Pack(first_obj, valueOf(it))

done:
	return result
}

/************************************************************************/
/*********** the _string module (Objects/unicodeobject.c) ***************/
/************************************************************************/

// A _string module, to export formatter_parser and
// formatter_field_name_split to the string.Formatter class implemented in
// Python.

var _string_methods = []PyMethodDef{
	{MlName: "formatter_field_name_split", MlMeth: methO(formatter_field_name_split),
		MlFlags: METH_O, MlDoc: "split the argument as a field name"},
	{MlName: "formatter_parser", MlMeth: methO(formatter_parser),
		MlFlags: METH_O, MlDoc: "parse the argument as a format string"},
}

var _string_module = PyModuleDef{
	MName:    "_string",
	MDoc:     "string helper module",
	MMethods: _string_methods,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__string makes the _string module.
func PyInit__string(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_string_module)
}

func init() {
	// The types of Objects/stringlib/unicode_format.h, which
	// _PyUnicode_InitTypes readies.
	PyFormatterIter_Type = TypeObject{
		TpName:      "formatteriterator",
		TpBasicsize: 48, // sizeof(formatteriterobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpIter:      PyObject_SelfIter,
		TpIternext:  formatteriter_next,
		layout:      layoutOf[formatteriterobject](0),
	}
	PyFieldNameIter_Type = TypeObject{
		TpName:      "fieldnameiterator",
		TpBasicsize: 56, // sizeof(fieldnameiterobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpIter:      PyObject_SelfIter,
		TpIternext:  fieldnameiter_next,
		layout:      layoutOf[fieldnameiterobject](0),
	}
	registerStaticType(&PyFormatterIter_Type)
	registerStaticType(&PyFieldNameIter_Type)

	PyImport_AppendInittab("_string", PyInit__string)
}
