// Translates the methods of str of Objects/unicodeobject.c of CPython
// 3.15.3 (from "Helpers" to the iterators), with their Argument Clinic
// parsing of Objects/clinic/unicodeobject.c.h: search, case operations,
// join, padding, split, replace, strip, the predicates, the sequence and
// mapping slots, str() and the str type, and the str iterators.
//
// orochi: left out are the C-only parts: PyUnicode_AppendAndDel's
// reference stealing is a plain call, the _PyUnicode_InsertThousandsGrouping
// helpers live with the formatter (formatter_unicode.go), and
// unicode_modifiable's in-place resizing (PyUnicode_Append on a string
// nothing else refers to) is unicode_concat.go's appending into spare
// capacity, since Go code cannot see reference counts; the result is the
// same str.

package vm

import (
	"strings"
	"unsafe"
)

// --- Helpers ------------------------------------------------------------

// ADJUST_INDICES fixes up the start/end slice values *start and *end of a
// string of length len.
func ADJUST_INDICES(start, end *int, len int) {
	if *end > len {
		*end = len
	} else if *end < 0 {
		*end += len
		if *end < 0 {
			*end = 0
		}
	}
	if *start < 0 {
		*start += len
		if *start < 0 {
			*start = 0
		}
	}
}

// any_find_slice returns the index of the first (direction > 0) or last s2
// in s1[start:end], or -1.
func any_find_slice(s1, s2 *StrObject, start, end int, direction int) int {
	var kind1, kind2 int
	var buf1, buf2 string
	var len1, len2, result int

	kind1 = PyUnicode_KIND(s1)
	kind2 = PyUnicode_KIND(s2)
	if kind1 < kind2 {
		return -1
	}

	len1 = PyUnicode_GET_LENGTH(s1)
	len2 = PyUnicode_GET_LENGTH(s2)
	ADJUST_INDICES(&start, &end, len1)
	if end-start < len2 {
		return -1
	}

	buf1 = s1.data
	buf2 = s2.data
	if kind1 == PyUnicode_1BYTE_KIND && len2 != 0 {
		// orochi: the searches of strsearch.go.
		if direction > 0 {
			result = indexStr(buf1[start:end], buf2)
		} else {
			result = lastIndexStr(buf1[start:end], buf2)
		}
		if result < 0 {
			return -1
		}
		return start + result
	}
	if len2 == 1 {
		ch := PyUnicode_READ(kind2, buf2, 0)
		result = findchar(buf1[kind1*start:], kind1, end-start, ch, direction)
		if result == -1 {
			return -1
		} else {
			return start + result
		}
	}

	if kind2 != kind1 {
		buf2 = unicode_askind(kind2, buf2, len2, kind1)
	}

	// orochi: asciilib_ and ucs1lib_ functions are the same uint8
	// instantiation (stringlib.go), so the PyUnicode_IS_ASCII checks that
	// choose between them are gone.
	if direction > 0 {
		switch kind1 {
		case PyUnicode_1BYTE_KIND:
			result = ucslib_find_slice(ucsSlice[uint8](buf1), ucsSlice[uint8](buf2), start, end)
		case PyUnicode_2BYTE_KIND:
			result = ucslib_find_slice(ucsSlice[uint16](buf1), ucsSlice[uint16](buf2), start, end)
		case PyUnicode_4BYTE_KIND:
			result = ucslib_find_slice(ucsSlice[uint32](buf1), ucsSlice[uint32](buf2), start, end)
		default:
			panic("unreachable") // Py_UNREACHABLE()
		}
	} else {
		switch kind1 {
		case PyUnicode_1BYTE_KIND:
			result = ucslib_rfind_slice(ucsSlice[uint8](buf1), ucsSlice[uint8](buf2), start, end)
		case PyUnicode_2BYTE_KIND:
			result = ucslib_rfind_slice(ucsSlice[uint16](buf1), ucsSlice[uint16](buf2), start, end)
		case PyUnicode_4BYTE_KIND:
			result = ucslib_rfind_slice(ucsSlice[uint32](buf1), ucsSlice[uint32](buf2), start, end)
		default:
			panic("unreachable") // Py_UNREACHABLE()
		}
	}

	return result
}

// PyUnicode_Count returns the number of non-overlapping substr in
// str[start:end], or -1 with an exception set.
func PyUnicode_Count(ts *ThreadState, str, substr Value, start, end int) int {
	if ensure_unicode(ts, str) < 0 || ensure_unicode(ts, substr) < 0 {
		return -1
	}

	return unicode_count_impl(asStr(str), asStr(substr), start, end)
}

// PyUnicode_Find returns the index of the first (direction > 0) or last
// substr in str[start:end], -1 when there is none, or -2 with an exception
// set.
func PyUnicode_Find(ts *ThreadState, str, substr Value, start, end int, direction int) int {
	if ensure_unicode(ts, str) < 0 || ensure_unicode(ts, substr) < 0 {
		return -2
	}

	return any_find_slice(asStr(str), asStr(substr), start, end, direction)
}

// PyUnicode_FindChar returns the index of the first (direction > 0) or
// last (direction < 0) ch in str[start:end], or -1.
func PyUnicode_FindChar(str *StrObject, ch rune, start, end int, direction int) int {
	var kind int
	var len, result int
	len = PyUnicode_GET_LENGTH(str)
	ADJUST_INDICES(&start, &end, len)
	if end-start < 1 {
		return -1
	}
	kind = PyUnicode_KIND(str)
	result = findchar(str.data[kind*start:], kind, end-start, ch, direction)
	if result == -1 {
		return -1
	} else {
		return start + result
	}
}

// tailmatch reports whether self[start:end] starts (direction < 0) or
// ends (direction > 0) with substring: 1 or 0.
func tailmatch(self, substring *StrObject, start, end int, direction int) int {
	var kind_self int
	var kind_sub int
	var data_self string
	var data_sub string
	var offset int
	var i int
	var end_sub int

	ADJUST_INDICES(&start, &end, PyUnicode_GET_LENGTH(self))
	end -= PyUnicode_GET_LENGTH(substring)
	if end < start {
		return 0
	}

	if PyUnicode_GET_LENGTH(substring) == 0 {
		return 1
	}

	if direction > 0 {
		offset = end
	} else {
		offset = start
	}

	kind_self = PyUnicode_KIND(self)
	data_self = self.data
	kind_sub = PyUnicode_KIND(substring)
	data_sub = substring.data
	// If both are of the same kind, memcmp is sufficient. orochi: the
	// comparison of Go's strings is short enough to need no look at the
	// first and the last character before it.
	if kind_self == kind_sub {
		return boolInt(data_self[offset*kind_self:offset*kind_self+len(data_sub)] == data_sub)
	}
	end_sub = PyUnicode_GET_LENGTH(substring) - 1

	if PyUnicode_READ(kind_self, data_self, offset) ==
		PyUnicode_READ(kind_sub, data_sub, 0) &&
		PyUnicode_READ(kind_self, data_self, offset+end_sub) ==
			PyUnicode_READ(kind_sub, data_sub, end_sub) {
		// otherwise we have to compare each character by first
		// accessing it

		// We do not need to compare 0 and len(substring)-1 because
		// the if statement above ensured already that they are equal
		// when we end up here.
		for i = 1; i < end_sub; i++ {
			if PyUnicode_READ(kind_self, data_self, offset+i) !=
				PyUnicode_READ(kind_sub, data_sub, i) {
				return 0
			}
		}
		return 1
	}

	return 0
}

// unicodeHasEnd is tailmatch of the whole self.
func unicodeHasEnd(self, substring *StrObject, direction int) bool {
	n := len(self.data) - len(substring.data)
	if self.kind != substring.kind || n < 0 {
		return tailmatch(self, substring, 0, maxSsize, direction) != 0
	}
	if direction < 0 {
		return self.data[:len(substring.data)] == substring.data
	}
	return self.data[n:] == substring.data
}

// PyUnicode_Tailmatch is tailmatch for objects that may not be strs: 1, 0,
// or -1 with an exception set.
func PyUnicode_Tailmatch(ts *ThreadState, str, substr Value, start, end int, direction int) int {
	if ensure_unicode(ts, str) < 0 || ensure_unicode(ts, substr) < 0 {
		return -1
	}

	return tailmatch(asStr(str), asStr(substr), start, end, direction)
}

// ascii_upper_or_lower returns the ASCII str self lowercased (lower) or
// uppercased.
func ascii_upper_or_lower(ts *ThreadState, self *StrObject, lower bool) Value {
	if lower {
		return asciiSwapCase(ts, self, 'A'*wordOnes, 'A'*wordOnes)
	}
	return asciiSwapCase(ts, self, 'a'*wordOnes, 'a'*wordOnes)
}

// asciiSwapCase returns the ASCII str self with the letters of the alphabets
// that start with the characters that first and second repeat in the other
// case. orochi: eight characters at a time, as the loops of _Py_bytes_lower
// and _Py_bytes_upper (Objects/bytes_methods.c) after vectorization.
func asciiSwapCase(ts *ThreadState, self *StrObject, first, second uint64) Value {
	n := len(self.data)
	res := PyUnicode_New(ts, n, 127)
	if res == nil {
		return NULL
	}
	from, to := unsafe.Pointer(unsafe.StringData(self.data)), unsafe.Pointer(unsafe.StringData(res.data))
	if n < 8 {
		// The object has room for a word (strWordSize), which is 0 after the
		// characters.
		if n > 0 {
			w := shortWord(from, n)
			putWord(to, 0, w^(asciiLetters(w, first)|asciiLetters(w, second))>>2)
		}
		return res.value()
	}
	for i := 0; ; i += 8 {
		if i > n-8 {
			if i == n {
				return res.value()
			}
			i = n - 8 // the last eight, some of them again
		}
		w := wordAt(from, i)
		putWord(to, i, w^(asciiLetters(w, first)|asciiLetters(w, second))>>2)
		if i == n-8 {
			return res.value()
		}
	}
}

// asciiLetters returns a word with the high bit of each byte of the ASCII
// characters w that is one of the 26 letters from the one on that first
// repeats.
func asciiLetters(w, first uint64) uint64 {
	from := w + 0x80*wordOnes - first
	past := w + (0x80-26)*wordOnes - first
	return from &^ past & wordHighs
}

// asciiTitle returns the ASCII str self with each letter in lower case, or in
// upper case after a character that is no letter; only at the start of self
// with capitalize.
func asciiTitle(ts *ThreadState, self *StrObject, capitalize bool) Value {
	res := PyUnicode_New(ts, len(self.data), 127)
	if res == nil {
		return NULL
	}
	to := PyUnicode_DATA(res)
	upper := true
	for i := range to {
		c := self.data[i]
		if letter := c | 0x20; letter-'a' < 26 {
			if c = letter; upper {
				c = letter &^ 0x20
			}
			upper = false
		} else {
			upper = !capitalize
		}
		to[i] = c
	}
	return res.value()
}

// latin1Cases has the lowercase and the uppercase of each character below
// U+0100, 0 in the uppercase where it is not one such character.
var latin1Cases [2][256]uint8

func init() {
	for c := range 256 {
		var mapped [3]rune
		latin1Cases[0][c] = uint8(Py_UNICODE_TOLOWER(rune(c)))
		if _PyUnicode_ToUpperFull(rune(c), mapped[:]) == 1 && mapped[0] < 256 {
			latin1Cases[1][c] = uint8(mapped[0])
		}
	}
}

// latin1Case returns self, of one-byte characters that are not all ASCII, in
// the case of latin1Cases[to], or NULL with no exception set when a character
// has no such case there. No character changes into an ASCII one.
func latin1Case(ts *ThreadState, self *StrObject, to int) Value {
	cases := &latin1Cases[to]
	for i := 0; to == 1 && i < len(self.data); i++ {
		if cases[self.data[i]] == 0 && self.data[i] != 0 {
			return NULL
		}
	}
	res := PyUnicode_New(ts, len(self.data), 255)
	if res == nil {
		return NULL
	}
	data := PyUnicode_DATA(res)
	for i := range data {
		data[i] = cases[self.data[i]]
	}
	return res.value()
}

// handle_capital_sigma returns the lowercase of the U+03A3 at index i of
// the length code units of kind kind at data.
func handle_capital_sigma(kind int, data string, length int, i int) rune {
	var j int
	var final_sigma bool
	var c rune = 0 // initialize to prevent gcc warning
	// U+03A3 is in the Final_Sigma context when, it is found like this:
	//
	//  \p{cased}\p{case-ignorable}*U+03A3!(\p{case-ignorable}*\p{cased})
	//
	// where ! is a negation and \p{xxx} is a character with property xxx.
	for j = i - 1; j >= 0; j-- {
		c = PyUnicode_READ(kind, data, j)
		if !_PyUnicode_IsCaseIgnorable(c) {
			break
		}
	}
	final_sigma = j >= 0 && _PyUnicode_IsCased(c)
	if final_sigma {
		for j = i + 1; j < length; j++ {
			c = PyUnicode_READ(kind, data, j)
			if !_PyUnicode_IsCaseIgnorable(c) {
				break
			}
		}
		final_sigma = j == length || !_PyUnicode_IsCased(c)
	}
	if final_sigma {
		return 0x3C2
	}
	return 0x3C3
}

// lower_ucs4 stores the lowercase of c, at index i of data, in mapped and
// returns its length.
func lower_ucs4(kind int, data string, length int, i int, c rune, mapped []rune) int {
	// Obscure special case.
	if c == 0x3A3 {
		mapped[0] = handle_capital_sigma(kind, data, length, i)
		return 1
	}
	return _PyUnicode_ToLowerFull(c, mapped)
}

// A case operation: it stores the mapping of the length code units of kind
// kind at data in res, raises *maxchar to the largest code point it
// stores, and returns the number of code points stored.
type case_perform func(kind int, data string, length int, res []rune, maxchar *rune) int

func do_capitalize(kind int, data string, length int, res []rune, maxchar *rune) int {
	var i, k int = 0, 0
	var n_res, j int
	var c rune
	var mapped [3]rune

	c = PyUnicode_READ(kind, data, 0)
	n_res = _PyUnicode_ToTitleFull(c, mapped[:])
	for j = 0; j < n_res; j++ {
		*maxchar = max(*maxchar, mapped[j])
		res[k] = mapped[j]
		k++
	}
	for i = 1; i < length; i++ {
		c = PyUnicode_READ(kind, data, i)
		n_res = lower_ucs4(kind, data, length, i, c, mapped[:])
		for j = 0; j < n_res; j++ {
			*maxchar = max(*maxchar, mapped[j])
			res[k] = mapped[j]
			k++
		}
	}
	return k
}

func do_swapcase(kind int, data string, length int, res []rune, maxchar *rune) int {
	k := 0

	for i := 0; i < length; i++ {
		c := PyUnicode_READ(kind, data, i)
		var mapped [3]rune
		var n_res int
		if Py_UNICODE_ISUPPER(c) {
			n_res = lower_ucs4(kind, data, length, i, c, mapped[:])
		} else if Py_UNICODE_ISLOWER(c) {
			n_res = _PyUnicode_ToUpperFull(c, mapped[:])
		} else {
			n_res = 1
			mapped[0] = c
		}
		for j := 0; j < n_res; j++ {
			*maxchar = max(*maxchar, mapped[j])
			res[k] = mapped[j]
			k++
		}
	}
	return k
}

func do_upper_or_lower(kind int, data string, length int, res []rune, maxchar *rune, lower bool) int {
	k := 0

	for i := 0; i < length; i++ {
		c := PyUnicode_READ(kind, data, i)
		var mapped [3]rune
		var n_res int
		if lower {
			n_res = lower_ucs4(kind, data, length, i, c, mapped[:])
		} else {
			n_res = _PyUnicode_ToUpperFull(c, mapped[:])
		}
		for j := 0; j < n_res; j++ {
			*maxchar = max(*maxchar, mapped[j])
			res[k] = mapped[j]
			k++
		}
	}
	return k
}

func do_upper(kind int, data string, length int, res []rune, maxchar *rune) int {
	return do_upper_or_lower(kind, data, length, res, maxchar, false)
}

func do_lower(kind int, data string, length int, res []rune, maxchar *rune) int {
	return do_upper_or_lower(kind, data, length, res, maxchar, true)
}

func do_casefold(kind int, data string, length int, res []rune, maxchar *rune) int {
	k := 0

	for i := 0; i < length; i++ {
		c := PyUnicode_READ(kind, data, i)
		var mapped [3]rune
		n_res := _PyUnicode_ToFoldedFull(c, mapped[:])
		for j := 0; j < n_res; j++ {
			*maxchar = max(*maxchar, mapped[j])
			res[k] = mapped[j]
			k++
		}
	}
	return k
}

func do_title(kind int, data string, length int, res []rune, maxchar *rune) int {
	k := 0
	var previous_is_cased bool

	previous_is_cased = false
	for i := 0; i < length; i++ {
		c := PyUnicode_READ(kind, data, i)
		var mapped [3]rune
		var n_res int

		if previous_is_cased {
			n_res = lower_ucs4(kind, data, length, i, c, mapped[:])
		} else {
			n_res = _PyUnicode_ToTitleFull(c, mapped[:])
		}

		for j := 0; j < n_res; j++ {
			*maxchar = max(*maxchar, mapped[j])
			res[k] = mapped[j]
			k++
		}

		previous_is_cased = _PyUnicode_IsCased(c)
	}
	return k
}

// case_operation returns the str that perform maps self to.
func case_operation(ts *ThreadState, self *StrObject, perform case_perform) Value {
	var res *StrObject
	var length, newlength int = 0, 0
	var kind, outkind int
	var data string
	var outdata []byte
	var maxchar rune = 0
	var tmp []rune

	kind = PyUnicode_KIND(self)
	data = self.data
	length = PyUnicode_GET_LENGTH(self)
	if uint(length) > uint(maxSsize)/(3*4) {
		PyErr_SetString(ts, PyExc_OverflowError, "string is too long")
		return NULL
	}
	// orochi: the failure of PyMem_Malloc (see allocTooLarge).
	if allocTooLarge(4 * 3 * length) {
		return PyErr_NoMemory(ts)
	}
	tmp = make([]rune, 3*length)
	newlength = perform(kind, data, length, tmp, &maxchar)
	res = PyUnicode_New(ts, newlength, maxchar)
	if res == nil {
		return NULL
	}
	tmp = tmp[:newlength]
	outdata = PyUnicode_DATA(res)
	outkind = PyUnicode_KIND(res)
	switch outkind {
	case PyUnicode_1BYTE_KIND:
		// _PyUnicode_CONVERT_BYTES(Py_UCS4, Py_UCS1, tmp, tmpend, outdata)
		for i, c := range tmp {
			outdata[i] = uint8(c)
		}
	case PyUnicode_2BYTE_KIND:
		out := ucsSlice[uint16](res.data)
		for i, c := range tmp {
			out[i] = uint16(c)
		}
	case PyUnicode_4BYTE_KIND:
		out := ucsSlice[uint32](res.data)
		for i, c := range tmp {
			out[i] = uint32(c)
		}
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
	return res.value()
}

// PyUnicode_Join returns separator.join(seq).
func PyUnicode_Join(ts *ThreadState, separator, seq Value) Value {
	var res Value
	var fseq Value
	var items []Value

	fseq = PySequence_Fast(ts, seq, "can only join an iterable")
	if fseq.IsNULL() {
		return NULL
	}

	items = PySequence_Fast_ITEMS(fseq)
	res = _PyUnicode_JoinArray(ts, separator, items)

	return res
}

// _PyUnicode_JoinArray returns separator.join(items); a NULL separator is
// a space.
func _PyUnicode_JoinArray(ts *ThreadState, separator Value, items []Value) Value {
	var res *StrObject // the result
	var sep *StrObject
	var seplen int
	var item *StrObject
	var sz, i, res_offset int
	var maxchar rune
	var item_maxchar rune
	var use_memcpy bool
	var res_data []byte
	var sep_data string
	var last_obj *StrObject
	kind := 0
	seqlen := len(items)

	// If empty sequence, return u"".
	if seqlen == 0 {
		return unicode_empty.value() // _Py_RETURN_UNICODE_EMPTY()
	}

	// If singleton sequence with an exact Unicode, return that.
	last_obj = nil
	if seqlen == 1 {
		if PyUnicode_CheckExact(items[0]) {
			return items[0]
		}
		seplen = 0
		maxchar = 0
	} else {
		// Set up sep and seplen
		if separator.IsNULL() {
			// fall back to a blank space separator
			sep = asStr(PyUnicode_FromOrdinal(ts, ' '))
			seplen = 1
			maxchar = 32
		} else {
			if !PyUnicode_Check(separator) {
				PyErr_Format(ts, PyExc_TypeError,
					"separator: expected str instance,"+
						" %.80s found",
					Py_TYPE(separator).TpName)
				return NULL // goto onError
			}
			sep = asStr(separator)
			seplen = PyUnicode_GET_LENGTH(sep)
			maxchar = PyUnicode_MAX_CHAR_VALUE(sep)
		}
		last_obj = sep
	}

	if res = strJoin(sep, items); res != nil {
		return res.value()
	}

	// There are at least two things to join, or else we have a subclass
	// of str in the sequence.
	// Do a pre-pass to figure out the total amount of space we'll
	// need (sz), and see whether all argument are strings.
	sz = 0
	use_memcpy = true
	for i = 0; i < seqlen; i++ {
		var add_sz int
		if !PyUnicode_Check(items[i]) {
			PyErr_Format(ts, PyExc_TypeError,
				"sequence item %zd: expected str instance,"+
					" %.80s found",
				i, Py_TYPE(items[i]).TpName)
			return NULL // goto onError
		}
		item = asStr(items[i])
		add_sz = PyUnicode_GET_LENGTH(item)
		item_maxchar = PyUnicode_MAX_CHAR_VALUE(item)
		maxchar = max(maxchar, item_maxchar)
		if i != 0 {
			add_sz += seplen
		}
		if uint(add_sz) > uint(maxSsize-sz) {
			PyErr_SetString(ts, PyExc_OverflowError,
				"join() result is too long for a Python string")
			return NULL // goto onError
		}
		sz += add_sz
		if use_memcpy && last_obj != nil {
			if PyUnicode_KIND(last_obj) != PyUnicode_KIND(item) {
				use_memcpy = false
			}
		}
		last_obj = item
	}

	res = PyUnicode_New(ts, sz, maxchar)
	if res == nil {
		return NULL // goto onError
	}

	// Catenate everything.
	if use_memcpy {
		res_data = PyUnicode_1BYTE_DATA(res)
		kind = PyUnicode_KIND(res)
		if seplen != 0 {
			sep_data = sep.data
		}
	}
	if use_memcpy {
		for i = 0; i < seqlen; i++ {
			var itemlen int
			item = asStr(items[i])

			// Copy item, and maybe the separator.
			if i != 0 && seplen != 0 {
				copy(res_data, sep_data[:kind*seplen])
				res_data = res_data[kind*seplen:]
			}

			itemlen = PyUnicode_GET_LENGTH(item)
			if itemlen != 0 {
				copy(res_data, item.data[:kind*itemlen])
				res_data = res_data[kind*itemlen:]
			}
		}
	} else {
		for i, res_offset = 0, 0; i < seqlen; i++ {
			var itemlen int
			item = asStr(items[i])

			// Copy item, and maybe the separator.
			if i != 0 && seplen != 0 {
				_PyUnicode_FastCopyCharacters(res, res_offset, sep, 0, seplen)
				res_offset += seplen
			}

			itemlen = PyUnicode_GET_LENGTH(item)
			if itemlen != 0 {
				_PyUnicode_FastCopyCharacters(res, res_offset, item, 0, itemlen)
				res_offset += itemlen
			}
		}
	}

	return res.value()
}

// orochi: PyUnicode_Fill, a C API that fills a string nothing else refers
// to yet (unicode_check_modifiable), is left out: Go code fills the strings
// it makes with _PyUnicode_FastFill.

// pad returns self with left and right fill characters around it.
func pad(ts *ThreadState, self Value, left, right int, fill rune) Value {
	var u *StrObject
	var maxchar rune
	var kind int
	var data []byte
	s := asStr(self)

	if left < 0 {
		left = 0
	}
	if right < 0 {
		right = 0
	}

	if left == 0 && right == 0 {
		return unicode_result_unchanged(self)
	}

	if left > maxSsize-PyUnicode_GET_LENGTH(s) ||
		right > maxSsize-(left+PyUnicode_GET_LENGTH(s)) {
		PyErr_SetString(ts, PyExc_OverflowError, "padded string is too long")
		return NULL
	}
	maxchar = PyUnicode_MAX_CHAR_VALUE(s)
	maxchar = max(maxchar, fill)
	u = PyUnicode_New(ts, left+PyUnicode_GET_LENGTH(s)+right, maxchar)
	if u == nil {
		return NULL
	}

	kind = PyUnicode_KIND(u)
	data = PyUnicode_DATA(u)
	if left != 0 {
		unicode_fill(kind, data, fill, 0, left)
	}
	if right != 0 {
		unicode_fill(kind, data, fill, left+PyUnicode_GET_LENGTH(s), right)
	}
	_PyUnicode_FastCopyCharacters(u, left, s, 0, PyUnicode_GET_LENGTH(s))
	return u.value()
}

// PyUnicode_Splitlines returns string.splitlines(keepends).
func PyUnicode_Splitlines(ts *ThreadState, string Value, keepends bool) Value {
	var list Value

	if ensure_unicode(ts, string) < 0 {
		return NULL
	}

	s := asStr(string)
	switch PyUnicode_KIND(s) {
	case PyUnicode_1BYTE_KIND:
		// asciilib_splitlines or ucs1lib_splitlines
		list = strSplitlines(ts, s, keepends)
	case PyUnicode_2BYTE_KIND:
		list = ucslib_splitlines(ts,
			string, PyUnicode_2BYTE_DATA(s), keepends)
	case PyUnicode_4BYTE_KIND:
		list = ucslib_splitlines(ts,
			string, PyUnicode_4BYTE_DATA(s), keepends)
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
	return list
}

// split returns self.split(substring, maxcount); a NULL substring splits
// at whitespace.
func split(ts *ThreadState, self Value, substring Value, maxcount int) Value {
	var kind1, kind2 int
	var buf1, buf2 string
	var len1, len2 int
	var out Value
	s := asStr(self)

	len1 = PyUnicode_GET_LENGTH(s)
	kind1 = PyUnicode_KIND(s)

	if substring.IsNULL() {
		if maxcount < 0 {
			maxcount = (len1-1)/2 + 1
		}
		switch kind1 {
		case PyUnicode_1BYTE_KIND:
			// asciilib_split_whitespace or ucs1lib_split_whitespace
			return strSplitWhitespace(ts, s, maxcount)
		case PyUnicode_2BYTE_KIND:
			return ucslib_split_whitespace(ts,
				self, PyUnicode_2BYTE_DATA(s),
				maxcount,
			)
		case PyUnicode_4BYTE_KIND:
			return ucslib_split_whitespace(ts,
				self, PyUnicode_4BYTE_DATA(s),
				maxcount,
			)
		default:
			panic("unreachable") // Py_UNREACHABLE()
		}
	}

	sub := asStr(substring)
	kind2 = PyUnicode_KIND(sub)
	len2 = PyUnicode_GET_LENGTH(sub)
	if maxcount < 0 {
		// if len2 == 0, it will raise ValueError.
		if len2 == 0 {
			maxcount = 0
		} else {
			maxcount = (len1 / len2) + 1
		}
		// handle expected overflow case: (Py_SSIZE_T_MAX / 1) + 1
		if maxcount < 0 {
			maxcount = len1
		}
	}
	if kind1 < kind2 || len1 < len2 {
		return listFromSlice([]Value{self}).value()
	}

	buf1 = s.data
	buf2 = sub.data
	if kind2 != kind1 {
		buf2 = unicode_askind(kind2, buf2, len2, kind1)
	}

	switch kind1 {
	case PyUnicode_1BYTE_KIND:
		// asciilib_split or ucs1lib_split
		if len2 == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "empty separator")
			return NULL
		}
		out = strSplit(ts, s, buf2, maxcount)
	case PyUnicode_2BYTE_KIND:
		out = ucslib_split(ts,
			self, ucsSlice[uint16](buf1), ucsSlice[uint16](buf2), maxcount)
	case PyUnicode_4BYTE_KIND:
		out = ucslib_split(ts,
			self, ucsSlice[uint32](buf1), ucsSlice[uint32](buf2), maxcount)
	default:
		out = NULL
	}
	return out
}

// rsplit returns self.rsplit(substring, maxcount); a NULL substring splits
// at whitespace.
func rsplit(ts *ThreadState, self Value, substring Value, maxcount int) Value {
	var kind1, kind2 int
	var buf1, buf2 string
	var len1, len2 int
	var out Value
	s := asStr(self)

	len1 = PyUnicode_GET_LENGTH(s)
	kind1 = PyUnicode_KIND(s)

	if substring.IsNULL() {
		if maxcount < 0 {
			maxcount = (len1-1)/2 + 1
		}
		switch kind1 {
		case PyUnicode_1BYTE_KIND:
			// asciilib_rsplit_whitespace or ucs1lib_rsplit_whitespace
			return strRSplitWhitespace(ts, s, maxcount)
		case PyUnicode_2BYTE_KIND:
			return ucslib_rsplit_whitespace(ts,
				self, PyUnicode_2BYTE_DATA(s),
				maxcount,
			)
		case PyUnicode_4BYTE_KIND:
			return ucslib_rsplit_whitespace(ts,
				self, PyUnicode_4BYTE_DATA(s),
				maxcount,
			)
		default:
			panic("unreachable") // Py_UNREACHABLE()
		}
	}

	sub := asStr(substring)
	kind2 = PyUnicode_KIND(sub)
	len2 = PyUnicode_GET_LENGTH(sub)
	if maxcount < 0 {
		// if len2 == 0, it will raise ValueError.
		if len2 == 0 {
			maxcount = 0
		} else {
			maxcount = (len1 / len2) + 1
		}
		// handle expected overflow case: (Py_SSIZE_T_MAX / 1) + 1
		if maxcount < 0 {
			maxcount = len1
		}
	}
	if kind1 < kind2 || len1 < len2 {
		return listFromSlice([]Value{self}).value()
	}

	buf1 = s.data
	buf2 = sub.data
	if kind2 != kind1 {
		buf2 = unicode_askind(kind2, buf2, len2, kind1)
	}

	switch kind1 {
	case PyUnicode_1BYTE_KIND:
		// asciilib_rsplit or ucs1lib_rsplit
		if len2 == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "empty separator")
			return NULL
		}
		out = strRSplit(ts, s, buf2, maxcount)
	case PyUnicode_2BYTE_KIND:
		out = ucslib_rsplit(ts,
			self, ucsSlice[uint16](buf1), ucsSlice[uint16](buf2), maxcount)
	case PyUnicode_4BYTE_KIND:
		out = ucslib_rsplit(ts,
			self, ucsSlice[uint32](buf1), ucsSlice[uint32](buf2), maxcount)
	default:
		out = NULL
	}
	return out
}

// anylib_find returns the index of the len2 code units buf2 in the len1
// code units buf1 of kind kind, plus offset, or -1.
func anylib_find(kind int, str1 *StrObject, buf1 string, len1 int,
	str2 *StrObject, buf2 string, len2 int, offset int) int {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		// asciilib_find or ucs1lib_find
		return ucslib_find(ucsSlice[uint8](buf1)[:len1], ucsSlice[uint8](buf2)[:len2], offset)
	case PyUnicode_2BYTE_KIND:
		return ucslib_find(ucsSlice[uint16](buf1)[:len1], ucsSlice[uint16](buf2)[:len2], offset)
	case PyUnicode_4BYTE_KIND:
		return ucslib_find(ucsSlice[uint32](buf1)[:len1], ucsSlice[uint32](buf2)[:len2], offset)
	}
	panic("unreachable") // Py_UNREACHABLE()
}

// anylib_count returns the number of the len1 code units buf1 in the slen
// code units sbuf of kind kind, at most maxcount.
func anylib_count(kind int, sstr *StrObject, sbuf string, slen int,
	str1 *StrObject, buf1 string, len1 int, maxcount int) int {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		return ucslib_count(ucsSlice[uint8](sbuf)[:slen], ucsSlice[uint8](buf1)[:len1], maxcount)
	case PyUnicode_2BYTE_KIND:
		return ucslib_count(ucsSlice[uint16](sbuf)[:slen], ucsSlice[uint16](buf1)[:len1], maxcount)
	case PyUnicode_4BYTE_KIND:
		return ucslib_count(ucsSlice[uint32](sbuf)[:slen], ucsSlice[uint32](buf1)[:len1], maxcount)
	}
	panic("unreachable") // Py_UNREACHABLE()
}

// replace_1char_inplace replaces u1 with u2 in u, which is being made, up
// to maxcount times from pos, where u has u1.
func replace_1char_inplace(u *StrObject, pos int, u1, u2 rune, maxcount int) {
	kind := PyUnicode_KIND(u)
	len := PyUnicode_GET_LENGTH(u)
	if kind == PyUnicode_1BYTE_KIND {
		ucslib_replace_1char_inplace(ucsSlice[uint8](u.data)[pos:len],
			u1, u2, maxcount)
	} else if kind == PyUnicode_2BYTE_KIND {
		ucslib_replace_1char_inplace(ucsSlice[uint16](u.data)[pos:len],
			u1, u2, maxcount)
	} else {
		ucslib_replace_1char_inplace(ucsSlice[uint32](u.data)[pos:len],
			u1, u2, maxcount)
	}
}

// replace returns self with up to maxcount (all when negative) str1
// replaced by str2.
func replace(ts *ThreadState, self Value, str1, str2 Value, maxcount int) Value {
	var u *StrObject
	s, s1, s2 := asStr(self), asStr(str1), asStr(str2)
	sbuf := s.data
	buf1 := s1.data
	buf2 := s2.data
	skind := PyUnicode_KIND(s)
	kind1 := PyUnicode_KIND(s1)
	kind2 := PyUnicode_KIND(s2)
	slen := PyUnicode_GET_LENGTH(s)
	len1 := PyUnicode_GET_LENGTH(s1)
	len2 := PyUnicode_GET_LENGTH(s2)
	var mayshrink bool
	var maxchar, maxchar_str1, maxchar_str2 rune

	// orochi: the buffers that C widens with unicode_askind are Go
	// memory, so the srelease/release1/release2 bookkeeping and the frees
	// at nothing, error and done are gone; "goto nothing" returns
	// unicode_result_unchanged(self) and "goto error" NULL.
	nothing := func() Value {
		// nothing to replace; return original string (when possible)
		return unicode_result_unchanged(self)
	}

	if slen < len1 {
		return nothing()
	}

	if maxcount < 0 {
		maxcount = maxSsize
	} else if maxcount == 0 {
		return nothing()
	}

	if Is(str1, str2) {
		return nothing()
	}

	if skind == PyUnicode_1BYTE_KIND && kind1 == skind && kind2 == skind && len1 != 0 {
		if u, done := strReplace(ts, s, s1, s2, maxcount, indexStr(sbuf, buf1)); done {
			if u == nil {
				return NULL
			}
			return u.value()
		}
	}

	maxchar = PyUnicode_MAX_CHAR_VALUE(s)
	maxchar_str1 = PyUnicode_MAX_CHAR_VALUE(s1)
	if maxchar < maxchar_str1 {
		// substring too wide to be present
		return nothing()
	}
	maxchar_str2 = PyUnicode_MAX_CHAR_VALUE(s2)
	// Replacing str1 with str2 may cause a maxchar reduction in the
	// result string.
	mayshrink = (maxchar_str2 < maxchar_str1) && (maxchar == maxchar_str1)
	maxchar = max(maxchar, maxchar_str2)

	if len1 == len2 {
		// same length
		if len1 == 0 {
			return nothing()
		}
		if len1 == 1 {
			// replace characters
			var u1, u2 rune
			var pos int

			u1 = PyUnicode_READ(kind1, buf1, 0)
			pos = findchar(sbuf, skind, slen, u1, 1)
			if pos < 0 {
				return nothing()
			}
			u2 = PyUnicode_READ(kind2, buf2, 0)
			u = PyUnicode_New(ts, slen, maxchar)
			if u == nil {
				return NULL
			}
			_PyUnicode_FastCopyCharacters(u, 0, s, 0, slen)
			replace_1char_inplace(u, pos, u1, u2, maxcount)
		} else {
			rkind := skind
			var res []byte
			var i int

			if kind1 < rkind {
				// widen substring
				buf1 = unicode_askind(kind1, buf1, len1, rkind)
			}
			i = anylib_find(rkind, s, sbuf, slen, s1, buf1, len1, 0)
			if i < 0 {
				return nothing()
			}
			if rkind > kind2 {
				// widen replacement
				buf2 = unicode_askind(kind2, buf2, len2, rkind)
			} else if rkind < kind2 {
				// widen self and buf1
				rkind = kind2
				buf1 = s1.data
				sbuf = unicode_askind(skind, sbuf, slen, rkind)
				buf1 = unicode_askind(kind1, buf1, len1, rkind)
			}
			u = PyUnicode_New(ts, slen, maxchar)
			if u == nil {
				return NULL
			}
			res = PyUnicode_DATA(u)

			copy(res, sbuf[:rkind*slen])
			// change everything in-place, starting with this one
			copy(res[rkind*i:],
				buf2[:rkind*len2])
			i += len1

			for maxcount--; maxcount > 0; maxcount-- {
				i = anylib_find(rkind, s,
					sbuf[rkind*i:], slen-i,
					s1, buf1, len1, i)
				if i == -1 {
					break
				}
				copy(res[rkind*i:],
					buf2[:rkind*len2])
				i += len1
			}
		}
	} else {
		var n, i, j, ires int
		var new_size int
		rkind := skind
		var res []byte

		if kind1 < rkind {
			// widen substring
			buf1 = unicode_askind(kind1, buf1, len1, rkind)
		}
		n = anylib_count(rkind, s, sbuf, slen, s1, buf1, len1, maxcount)
		if n == 0 {
			return nothing()
		}
		if kind2 < rkind {
			// widen replacement
			buf2 = unicode_askind(kind2, buf2, len2, rkind)
		} else if kind2 > rkind {
			// widen self and buf1
			rkind = kind2
			sbuf = unicode_askind(skind, sbuf, slen, rkind)
			buf1 = s1.data
			buf1 = unicode_askind(kind1, buf1, len1, rkind)
		}
		// new_size = PyUnicode_GET_LENGTH(self) + n * (PyUnicode_GET_LENGTH(str2) -
		// PyUnicode_GET_LENGTH(str1));
		if len1 < len2 && len2-len1 > (maxSsize-slen)/n {
			PyErr_SetString(ts, PyExc_OverflowError,
				"replace string is too long")
			return NULL
		}
		new_size = slen + n*(len2-len1)
		if new_size == 0 {
			return unicode_empty.value() // u = unicode_get_empty(); goto done
		}
		if new_size > (maxSsize / rkind) {
			PyErr_SetString(ts, PyExc_OverflowError,
				"replace string is too long")
			return NULL
		}
		u = PyUnicode_New(ts, new_size, maxchar)
		if u == nil {
			return NULL
		}
		res = PyUnicode_DATA(u)
		ires, i = 0, 0
		if len1 > 0 {
			for ; n > 0; n-- {
				// look for next match
				j = anylib_find(rkind, s,
					sbuf[rkind*i:], slen-i,
					s1, buf1, len1, i)
				if j == -1 {
					break
				} else if j > i {
					// copy unchanged part [i:j]
					copy(res[rkind*ires:],
						sbuf[rkind*i:rkind*j])
					ires += j - i
				}
				// copy substitution string
				if len2 > 0 {
					copy(res[rkind*ires:],
						buf2[:rkind*len2])
					ires += len2
				}
				i = j + len1
			}
			if i < slen {
				// copy tail [i:]
				copy(res[rkind*ires:],
					sbuf[rkind*i:rkind*slen])
			}
		} else {
			// interleave
			for n > 0 {
				copy(res[rkind*ires:],
					buf2[:rkind*len2])
				ires += len2
				n--
				if n <= 0 {
					break
				}
				copy(res[rkind*ires:],
					sbuf[rkind*i:rkind*(i+1)])
				ires++
				i++
			}
			copy(res[rkind*ires:],
				sbuf[rkind*i:rkind*slen])
		}
	}

	if mayshrink {
		unicode_adjust_maxchar(ts, &u)
		if u == nil {
			return NULL
		}
	}

	return u.value()
}

// --- Unicode Object Methods ---------------------------------------------

// unicode_title_impl is str.title().
func unicode_title_impl(ts *ThreadState, self Value) Value {
	if PyUnicode_IS_ASCII(asStr(self)) {
		return asciiTitle(ts, asStr(self), false)
	}
	return case_operation(ts, asStr(self), do_title)
}

// unicode_capitalize_impl is str.capitalize().
func unicode_capitalize_impl(ts *ThreadState, self Value) Value {
	if PyUnicode_GET_LENGTH(asStr(self)) == 0 {
		return unicode_result_unchanged(self)
	}
	if PyUnicode_IS_ASCII(asStr(self)) {
		return asciiTitle(ts, asStr(self), true)
	}
	return case_operation(ts, asStr(self), do_capitalize)
}

// unicode_casefold_impl is str.casefold().
func unicode_casefold_impl(ts *ThreadState, self Value) Value {
	if PyUnicode_IS_ASCII(asStr(self)) {
		return ascii_upper_or_lower(ts, asStr(self), true)
	}
	return case_operation(ts, asStr(self), do_casefold)
}

// Argument converter. Accepts a single Unicode character.
func convert_uc(ts *ThreadState, obj Value, fillcharloc *rune) int {
	if !PyUnicode_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError,
			"The fill character must be a unicode character, "+
				"not %.100s", Py_TYPE(obj).TpName)
		return 0
	}
	if PyUnicode_GET_LENGTH(asStr(obj)) != 1 {
		PyErr_SetString(ts, PyExc_TypeError,
			"The fill character must be exactly one character long")
		return 0
	}
	*fillcharloc = PyUnicode_READ_CHAR(asStr(obj), 0)
	return 1
}

// unicode_center is the Argument Clinic wrapper of str.center(width,
// fillchar=' ', /).
func unicode_center(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	var width int
	var fillchar rune = ' '

	if !_PyArg_CheckPositional(ts, "center", nargs, 1, 2) {
		return NULL
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		width = ival
	}
	if nargs >= 2 {
		if convert_uc(ts, args[1], &fillchar) == 0 {
			return NULL
		}
	}
	return unicode_center_impl(ts, self, width, fillchar)
}

func unicode_center_impl(ts *ThreadState, self Value, width int, fillchar rune) Value {
	var marg, left int

	if PyUnicode_GET_LENGTH(asStr(self)) >= width {
		return unicode_result_unchanged(self)
	}

	marg = width - PyUnicode_GET_LENGTH(asStr(self))
	left = marg/2 + (marg & width & 1)

	return pad(ts, self, left, marg-left, fillchar)
}

// COMPARE compares the first len code units of p1 and p2: -1 or 1 at the
// first difference, else 0 (C's COMPARE macro of unicode_compare, which
// returns from unicode_compare).
func COMPARE[T1, T2 ucs](p1 []T1, p2 []T2, len int) int {
	for i := 0; i < len; i++ {
		c1 := rune(p1[i])
		c2 := rune(p2[i])
		if c1 != c2 {
			if c1 < c2 {
				return -1
			}
			return 1
		}
	}
	return 0
}

// unicode_compare compares str1 and str2 by code points: -1, 0 or 1.
func unicode_compare(str1, str2 *StrObject) int {
	var kind1, kind2 int
	var data1, data2 string
	var len1, len2, len int
	var cmp int

	kind1 = PyUnicode_KIND(str1)
	kind2 = PyUnicode_KIND(str2)
	data1 = str1.data
	data2 = str2.data
	len1 = PyUnicode_GET_LENGTH(str1)
	len2 = PyUnicode_GET_LENGTH(str2)
	len = min(len1, len2)

	switch kind1 {
	case PyUnicode_1BYTE_KIND:
		switch kind2 {
		case PyUnicode_1BYTE_KIND:
			// memcmp; normalize result of memcmp() into the range [-1; 1]
			cmp = strings.Compare(data1[:len], data2[:len])
		case PyUnicode_2BYTE_KIND:
			cmp = COMPARE(ucsSlice[uint8](data1), ucsSlice[uint16](data2), len)
		case PyUnicode_4BYTE_KIND:
			cmp = COMPARE(ucsSlice[uint8](data1), ucsSlice[uint32](data2), len)
		default:
			panic("unreachable") // Py_UNREACHABLE()
		}
	case PyUnicode_2BYTE_KIND:
		switch kind2 {
		case PyUnicode_1BYTE_KIND:
			cmp = COMPARE(ucsSlice[uint16](data1), ucsSlice[uint8](data2), len)
		case PyUnicode_2BYTE_KIND:
			cmp = COMPARE(ucsSlice[uint16](data1), ucsSlice[uint16](data2), len)
		case PyUnicode_4BYTE_KIND:
			cmp = COMPARE(ucsSlice[uint16](data1), ucsSlice[uint32](data2), len)
		default:
			panic("unreachable") // Py_UNREACHABLE()
		}
	case PyUnicode_4BYTE_KIND:
		switch kind2 {
		case PyUnicode_1BYTE_KIND:
			cmp = COMPARE(ucsSlice[uint32](data1), ucsSlice[uint8](data2), len)
		case PyUnicode_2BYTE_KIND:
			cmp = COMPARE(ucsSlice[uint32](data1), ucsSlice[uint16](data2), len)
		case PyUnicode_4BYTE_KIND:
			cmp = COMPARE(ucsSlice[uint32](data1), ucsSlice[uint32](data2), len)
		default:
			panic("unreachable") // Py_UNREACHABLE()
		}
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
	if cmp != 0 {
		return cmp
	}

	if len1 == len2 {
		return 0
	}
	if len1 < len2 {
		return -1
	} else {
		return 1
	}
}

// _PyUnicode_Equal reports whether the strs str1 and str2 are equal.
func _PyUnicode_Equal(str1, str2 *StrObject) bool {
	if str1 == str2 {
		return true
	}
	return unicode_eq(str1, str2)
}

// PyUnicode_Equal is _PyUnicode_Equal for objects that may not be strs: 1,
// 0, or -1 with TypeError.
func PyUnicode_Equal(ts *ThreadState, str1, str2 Value) int {
	if !PyUnicode_Check(str1) {
		PyErr_Format(ts, PyExc_TypeError,
			"first argument must be str, not %T", str1)
		return -1
	}
	if !PyUnicode_Check(str2) {
		PyErr_Format(ts, PyExc_TypeError,
			"second argument must be str, not %T", str2)
		return -1
	}
	if _PyUnicode_Equal(asStr(str1), asStr(str2)) {
		return 1
	}
	return 0
}

// PyUnicode_Compare compares the strs left and right: -1, 0 or 1, or -1
// with TypeError when one is not a str.
func PyUnicode_Compare(ts *ThreadState, left, right Value) int {
	if PyUnicode_Check(left) && PyUnicode_Check(right) {
		// a string is equal to itself
		if Is(left, right) {
			return 0
		}

		return unicode_compare(asStr(left), asStr(right))
	}
	PyErr_Format(ts, PyExc_TypeError,
		"Can't compare %.100s and %.100s",
		Py_TYPE(left).TpName,
		Py_TYPE(right).TpName)
	return -1
}

// PyUnicode_CompareWithASCIIString compares uni with the Latin-1 C string
// str (which ends at its first NUL): -1, 0 or 1.
func PyUnicode_CompareWithASCIIString(uni *StrObject, str string) int {
	var i int
	var kind int
	var chr rune

	// orochi: str is a Go string; C's ends at its first NUL.
	if n := strings.IndexByte(str, 0); n >= 0 {
		str = str[:n]
	}
	kind = PyUnicode_KIND(uni)
	if kind == PyUnicode_1BYTE_KIND {
		data := uni.data
		len1 := PyUnicode_GET_LENGTH(uni)
		len2 := len(str)
		var cmp int

		l := min(len1, len2)
		cmp = strings.Compare(data[:l], str[:l])
		if cmp != 0 {
			if cmp < 0 {
				return -1
			} else {
				return 1
			}
		}
		if len1 > len2 {
			return 1 // uni is longer
		}
		if len1 < len2 {
			return -1 // str is longer
		}
		return 0
	} else {
		data := uni.data
		n := PyUnicode_GET_LENGTH(uni)
		// Compare Unicode string and source character set string
		// orochi: C reads the code point at index len(uni), the
		// terminating NUL of its data; here that NUL is read as 0.
		read := func(i int) rune {
			if i < n {
				return PyUnicode_READ(kind, data, i)
			}
			return 0
		}
		strAt := func(i int) byte {
			if i < len(str) {
				return str[i]
			}
			return 0
		}
		for i = 0; ; i++ {
			chr = read(i)
			if chr == 0 || strAt(i) == 0 {
				break
			}
			if chr != rune(strAt(i)) {
				if chr < rune(strAt(i)) {
					return -1
				}
				return 1
			}
		}
		// This check keeps Python strings that end in '\0' from comparing
		// equal to C strings identical up to that point.
		if PyUnicode_GET_LENGTH(uni) != i || chr != 0 {
			return 1 // uni is longer
		}
		if strAt(i) != 0 {
			return -1 // str is longer
		}
		return 0
	}
}

// PyUnicode_RichCompare is str's tp_richcompare.
func PyUnicode_RichCompare(ts *ThreadState, left, right Value, op int) Value {
	var result bool

	if !PyUnicode_Check(left) || !PyUnicode_Check(right) {
		return Py_NotImplemented // Py_RETURN_NOTIMPLEMENTED
	}

	if Is(left, right) {
		switch op {
		case Py_EQ, Py_LE, Py_GE:
			// a string is equal to itself
			return Py_True
		case Py_NE, Py_LT, Py_GT:
			return Py_False
		default:
			PyErr_BadArgument(ts)
			return NULL
		}
	} else if op == Py_EQ || op == Py_NE {
		result = unicode_eq(asStr(left), asStr(right))
		result = result != (op == Py_NE)
		return PyBool_FromLong(result)
	} else {
		cmp := unicode_compare(asStr(left), asStr(right))
		return Py_RETURN_RICHCOMPARE(cmp, 0, op)
	}
}

// PyUnicode_Contains reports whether substr is in str: 1, 0, or -1 with
// an exception set.
func PyUnicode_Contains(ts *ThreadState, str, substr Value) int {
	var kind1, kind2 int
	var buf1, buf2 string
	var len1, len2 int
	var result bool

	if !PyUnicode_Check(substr) {
		PyErr_Format(ts, PyExc_TypeError,
			"'in <string>' requires string as left operand, not %.100s",
			Py_TYPE(substr).TpName)
		return -1
	}
	if ensure_unicode(ts, str) < 0 {
		return -1
	}
	s, sub := asStr(str), asStr(substr)

	kind1 = PyUnicode_KIND(s)
	kind2 = PyUnicode_KIND(sub)
	if kind1 < kind2 {
		return 0
	}
	len1 = PyUnicode_GET_LENGTH(s)
	len2 = PyUnicode_GET_LENGTH(sub)
	if len1 < len2 {
		return 0
	}
	buf1 = s.data
	buf2 = sub.data
	if kind1 == PyUnicode_1BYTE_KIND && len2 != 0 {
		return boolInt(indexStr(buf1, buf2) >= 0) // orochi: strsearch.go
	}
	if len2 == 1 {
		ch := PyUnicode_READ(kind2, buf2, 0)
		result = findchar(buf1, kind1, len1, ch, 1) != -1
		return boolInt(result)
	}
	if kind2 != kind1 {
		buf2 = unicode_askind(kind2, buf2, len2, kind1)
	}

	switch kind1 {
	case PyUnicode_1BYTE_KIND:
		result = ucslib_find(ucsSlice[uint8](buf1), ucsSlice[uint8](buf2), 0) != -1
	case PyUnicode_2BYTE_KIND:
		result = ucslib_find(ucsSlice[uint16](buf1), ucsSlice[uint16](buf2), 0) != -1
	case PyUnicode_4BYTE_KIND:
		result = ucslib_find(ucsSlice[uint32](buf1), ucsSlice[uint32](buf2), 0) != -1
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}

	return boolInt(result)
}

// Concat to string or Unicode object giving a new Unicode object.
func PyUnicode_Concat(ts *ThreadState, left, right Value) Value {
	var left_len, right_len int

	if ensure_unicode(ts, left) < 0 {
		return NULL
	}

	if !PyUnicode_Check(right) {
		PyErr_Format(ts, PyExc_TypeError,
			"can only concatenate str (not \"%.200s\") to str",
			Py_TYPE(right).TpName)
		return NULL
	}

	// Shortcuts
	empty := unicode_empty // Borrowed reference
	if left.O == &empty.Object {
		return PyUnicode_FromObject(ts, right)
	}
	if right.O == &empty.Object {
		return PyUnicode_FromObject(ts, left)
	}

	left_len = PyUnicode_GET_LENGTH(asStr(left))
	right_len = PyUnicode_GET_LENGTH(asStr(right))
	if left_len > maxSsize-right_len {
		PyErr_SetString(ts, PyExc_OverflowError,
			"strings are too large to concat")
		return NULL
	}

	// Concat the two Unicode strings. orochi: the result may share the
	// spare capacity of left's memory (unicode_concat.go).
	result := unicodeConcatStrs(ts, asStr(left), asStr(right))
	if result == nil {
		return NULL
	}
	return result.value()
}

// PyUnicode_Append sets *p_left to *p_left + right, or to NULL with an
// exception set on error. orochi: CPython resizes *p_left in place when
// nothing else refers to it (unicode_modifiable); Go code cannot know
// that, so the result is a new string, as CPython makes when the left
// string is shared, which writes into left's spare capacity when nothing
// else claimed it (unicode_concat.go).
func PyUnicode_Append(ts *ThreadState, p_left *Value, right Value) {
	var left Value
	var left_len, right_len int

	if p_left == nil {
		if PyErr_Occurred(ts) == nil {
			PyErr_BadInternalCall(ts)
		}
		return
	}
	left = *p_left
	if right.IsNULL() || left.IsNULL() ||
		!PyUnicode_Check(left) || !PyUnicode_Check(right) {
		if PyErr_Occurred(ts) == nil {
			PyErr_BadInternalCall(ts)
		}
		*p_left = NULL // goto error
		return
	}

	// Shortcuts
	empty := unicode_empty // Borrowed reference
	if left.O == &empty.Object {
		*p_left = right
		return
	}
	if right.O == &empty.Object {
		return
	}

	left_len = PyUnicode_GET_LENGTH(asStr(left))
	right_len = PyUnicode_GET_LENGTH(asStr(right))
	if left_len > maxSsize-right_len {
		PyErr_SetString(ts, PyExc_OverflowError,
			"strings are too large to concat")
		*p_left = NULL // goto error
		return
	}

	r := unicodeConcatStrs(ts, asStr(left), asStr(right))
	if r == nil {
		*p_left = NULL // goto error
		return
	}
	*p_left = r.value()
}

// PyUnicode_AppendAndDel is PyUnicode_Append (orochi: without reference
// counts, there is no reference to right to release).
func PyUnicode_AppendAndDel(ts *ThreadState, pleft *Value, right Value) {
	PyUnicode_Append(ts, pleft, right)
}

// unicode_count is the Argument Clinic wrapper of str.count(sub[, start[,
// end]], /).
func unicode_count(ts *ThreadState, str Value, args []Value) Value {
	nargs := len(args)
	var substr Value
	start := 0
	end := maxSsize
	var _return_value int

	if !_PyArg_CheckPositional(ts, "count", nargs, 1, 3) {
		return NULL
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "count", "argument 1", "str", args[0])
		return NULL
	}
	substr = args[0]
	if nargs >= 2 {
		if !_PyEval_SliceIndex(ts, args[1], &start) {
			return NULL
		}
		if nargs >= 3 {
			if !_PyEval_SliceIndex(ts, args[2], &end) {
				return NULL
			}
		}
	}
	_return_value = unicode_count_impl(asStr(str), asStr(substr), start, end)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromSsize_t(_return_value)
}

func unicode_count_impl(str, substr *StrObject, start, end int) int {
	var result int
	var kind1, kind2 int
	var buf1, buf2 string
	var len1, len2 int

	kind1 = PyUnicode_KIND(str)
	kind2 = PyUnicode_KIND(substr)
	if kind1 < kind2 {
		return 0
	}

	len1 = PyUnicode_GET_LENGTH(str)
	len2 = PyUnicode_GET_LENGTH(substr)
	ADJUST_INDICES(&start, &end, len1)
	if end-start < len2 {
		return 0
	}

	buf1 = str.data
	buf2 = substr.data
	if kind2 != kind1 {
		buf2 = unicode_askind(kind2, buf2, len2, kind1)
	}

	// We don't reuse `anylib_count` here because of the explicit casts.
	switch kind1 {
	case PyUnicode_1BYTE_KIND:
		result = ucslib_count(
			ucsSlice[uint8](buf1)[start:end],
			ucsSlice[uint8](buf2), maxSsize,
		)
	case PyUnicode_2BYTE_KIND:
		result = ucslib_count(
			ucsSlice[uint16](buf1)[start:end],
			ucsSlice[uint16](buf2), maxSsize,
		)
	case PyUnicode_4BYTE_KIND:
		result = ucslib_count(
			ucsSlice[uint32](buf1)[start:end],
			ucsSlice[uint32](buf2), maxSsize,
		)
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}

	return result
}

var unicode_encode_parser = _PyArg_Parser{keywords: []string{"encoding", "errors"}, fname: "encode"}

// unicode_encode is the Argument Clinic wrapper of
// str.encode(encoding='utf-8', errors='strict').
func unicode_encode(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args)
	encoding := cstring{} // NULL
	errors := cstring{}   // NULL
	var argsbuf [2]Value

	if kwnames == nil && nargs <= 2 {
		copy(argsbuf[:], args) // orochi: the usual calls, without the parser
	} else if !_PyArg_UnpackKeywordsTo(ts, &unicode_encode_parser, args, nargs, nil, kwnames,
		0, 2, 0, &argsbuf[0], &argsbuf[1]) {
		return NULL
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !argsbuf[0].IsNULL() {
		if !arg_as_cstr(ts, "encode", "argument 'encoding'", argsbuf[0], &encoding) {
			return NULL
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !arg_as_cstr(ts, "encode", "argument 'errors'", argsbuf[1], &errors) {
		return NULL
	}
skip_optional_pos:
	return unicode_encode_impl(ts, self, encoding, errors)
}

// arg_as_str is Argument Clinic's conversion of a str argument to a C
// string: a str without embedded null characters, in UTF-8.
func arg_as_str(ts *ThreadState, fname, displayname string, arg Value, out *string) bool {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, fname, displayname, "str", arg)
		return false
	}
	s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg)) // PyUnicode_AsUTF8AndSize
	if !ok {
		return false
	}
	if strings.IndexByte(s, 0) >= 0 { // strlen(s) != (size_t)length
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return false
	}
	*out = s
	return true
}

// unicode_encode_impl is str.encode().
func unicode_encode_impl(ts *ThreadState, self Value, encoding, errors cstring) Value {
	return PyUnicode_AsEncodedString(ts, self, encoding, errors)
}

var unicode_expandtabs_parser = _PyArg_Parser{keywords: []string{"tabsize"}, fname: "expandtabs"}

// unicode_expandtabs is the Argument Clinic wrapper of
// str.expandtabs(tabsize=8).
func unicode_expandtabs(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args)
	tabsize := 8
	var argsbuf [1]Value

	if !_PyArg_UnpackKeywordsTo(ts, &unicode_expandtabs_parser, args, nargs, nil, kwnames,
		0, 1, 0, &argsbuf[0]) {
		return NULL
	}
	if noptargs != 0 {
		tabsize = PyLong_AsInt(ts, argsbuf[0])
		if tabsize == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return unicode_expandtabs_impl(ts, self, tabsize)
}

func unicode_expandtabs_impl(ts *ThreadState, self Value, tabsize int) Value {
	var i, j, line_pos, src_len, incr int
	var ch rune
	var u *StrObject
	var src_data string
	var dest_data []byte
	var kind int
	var found bool
	s := asStr(self)

	// First pass: determine size of output string
	src_len = PyUnicode_GET_LENGTH(s)
	i, j, line_pos = 0, 0, 0
	kind = PyUnicode_KIND(s)
	src_data = s.data
	found = false
	for ; i < src_len; i++ {
		ch = PyUnicode_READ(kind, src_data, i)
		if ch == '\t' {
			found = true
			if tabsize > 0 {
				incr = tabsize - (line_pos % tabsize) // cannot overflow
				if j > maxSsize-incr {
					goto overflow
				}
				line_pos += incr
				j += incr
			}
		} else {
			if j > maxSsize-1 {
				goto overflow
			}
			line_pos++
			j++
			if ch == '\n' || ch == '\r' {
				line_pos = 0
			}
		}
	}
	if !found {
		return unicode_result_unchanged(self)
	}

	// Second pass: create output string and fill it
	u = PyUnicode_New(ts, j, PyUnicode_MAX_CHAR_VALUE(s))
	if u == nil {
		return NULL
	}
	dest_data = PyUnicode_DATA(u)

	i, j, line_pos = 0, 0, 0

	for ; i < src_len; i++ {
		ch = PyUnicode_READ(kind, src_data, i)
		if ch == '\t' {
			if tabsize > 0 {
				incr = tabsize - (line_pos % tabsize)
				line_pos += incr
				unicode_fill(kind, dest_data, ' ', j, incr)
				j += incr
			}
		} else {
			line_pos++
			PyUnicode_WRITE(kind, dest_data, j, ch)
			j++
			if ch == '\n' || ch == '\r' {
				line_pos = 0
			}
		}
	}
	return unicode_result(u).value()

overflow:
	PyErr_SetString(ts, PyExc_OverflowError, "new string is too long")
	return NULL
}

// unicode_find is the Argument Clinic wrapper of str.find(sub[, start[,
// end]], /).
func unicode_find(ts *ThreadState, str Value, args []Value) Value {
	return unicode_find_or_index(ts, str, args, "find", unicode_find_impl)
}

// unicode_find_or_index is the Argument Clinic wrapper that str.find,
// str.index, str.rfind and str.rindex share (orochi: C has one generated
// copy for each, which differ only in the name).
func unicode_find_or_index(ts *ThreadState, str Value, args []Value, name string,
	impl func(ts *ThreadState, str, substr *StrObject, start, end int) int) Value {
	nargs := len(args)
	var substr Value
	start := 0
	end := maxSsize
	var _return_value int

	if !_PyArg_CheckPositional(ts, name, nargs, 1, 3) {
		return NULL
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, name, "argument 1", "str", args[0])
		return NULL
	}
	substr = args[0]
	if nargs >= 2 {
		if !_PyEval_SliceIndex(ts, args[1], &start) {
			return NULL
		}
		if nargs >= 3 {
			if !_PyEval_SliceIndex(ts, args[2], &end) {
				return NULL
			}
		}
	}
	_return_value = impl(ts, asStr(str), asStr(substr), start, end)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromSsize_t(_return_value)
}

func unicode_find_impl(ts *ThreadState, str, substr *StrObject, start, end int) int {
	result := any_find_slice(str, substr, start, end, 1)
	if result < 0 {
		return -1
	}
	return result
}

// unicode_getitem is str's sq_item.
func unicode_getitem(ts *ThreadState, self Value, index int) Value {
	var data string
	var kind int
	var ch rune

	if !PyUnicode_Check(self) {
		PyErr_BadArgument(ts)
		return NULL
	}
	s := asStr(self)
	if index < 0 || index >= PyUnicode_GET_LENGTH(s) {
		PyErr_SetString(ts, PyExc_IndexError, "string index out of range")
		return NULL
	}
	kind = PyUnicode_KIND(s)
	data = s.data
	ch = PyUnicode_READ(kind, data, index)
	char := unicode_char(ts, ch)
	if char == nil {
		return NULL
	}
	return char.value()
}

// Believe it or not, this produces the same value for ASCII strings
// as bytes_hash().
func unicode_hash(ts *ThreadState, self Value) Py_hash_t {
	return unicodeHash(asStr(self))
}

// unicodeHash is unicode_hash of the str self. orochi: the cached hash is
// returned here, where Go inlines it; unicodeHashCompute hashes the str the
// first time.
func unicodeHash(self *StrObject) Py_hash_t {
	if self.hash != -1 { // PyUnicode_HASH(self)
		return self.hash
	}
	return unicodeHashCompute(self)
}

// unicodeHashCompute is unicode_hash past the cached hash: it hashes self
// and caches the hash. It is not inlined, which would make unicodeHash too
// big for Go to inline.
//
//go:noinline
func unicodeHashCompute(self *StrObject) Py_hash_t {
	x := Py_HashBuffer(&_Py_HashSecret, self.data)
	self.hash = x // PyUnicode_SET_HASH(self, x)
	return x
}

// unicode_index is the Argument Clinic wrapper of str.index(sub[, start[,
// end]], /).
func unicode_index(ts *ThreadState, str Value, args []Value) Value {
	return unicode_find_or_index(ts, str, args, "index", unicode_index_impl)
}

func unicode_index_impl(ts *ThreadState, str, substr *StrObject, start, end int) int {
	result := any_find_slice(str, substr, start, end, 1)
	if result == -1 {
		PyErr_SetString(ts, PyExc_ValueError, "substring not found")
	} else if result < 0 {
		return -1
	}
	return result
}

// latin1Tests has, for each character below U+0100, the tests of str (the
// AOTIs constants) that it passes as a str of its own, and latin1XIDContinue
// when it can stand in an identifier past the first place. orochi: the
// methods below look at this table for strings of one-byte characters, where C
// asks the Unicode database for each.
var latin1Tests [256]uint16

const latin1XIDContinue = 1 << 15

func init() {
	for c := range latin1Tests {
		ch := rune(c)
		pass := func(test uint16, is bool) {
			if is {
				latin1Tests[c] |= test
			}
		}
		pass(AOTIsAlpha, Py_UNICODE_ISALPHA(ch))
		pass(AOTIsAlnum, Py_UNICODE_ISALNUM(ch))
		pass(AOTIsDigit, Py_UNICODE_ISDIGIT(ch))
		pass(AOTIsDecimal, Py_UNICODE_ISDECIMAL(ch))
		pass(AOTIsNumeric, Py_UNICODE_ISNUMERIC(ch))
		pass(AOTIsSpace, Py_UNICODE_ISSPACE(ch))
		pass(AOTIsUpper, Py_UNICODE_ISUPPER(ch))
		pass(AOTIsLower, Py_UNICODE_ISLOWER(ch))
		pass(AOTIsTitle, Py_UNICODE_ISTITLE(ch) || Py_UNICODE_ISUPPER(ch))
		pass(AOTIsPrintable, Py_UNICODE_ISPRINTABLE(ch))
		pass(AOTIsIdentifier, _PyUnicode_IsXidStart(ch) || ch == '_')
		pass(AOTIsASCII, ch < 128)
		pass(latin1XIDContinue, _PyUnicode_IsXidContinue(ch))
	}
}

// latin1All reports whether s has one-byte characters that all pass test.
func latin1All(s string, test uint16) bool {
	for i := 0; i < len(s); i++ {
		if latin1Tests[s[i]]&test == 0 {
			return false
		}
	}
	return true
}

// unicode_isascii_impl is str.isascii().
func unicode_isascii_impl(ts *ThreadState, self Value) Value {
	return PyBool_FromLong(PyUnicode_IS_ASCII(asStr(self)))
}

// unicode_islower_impl is str.islower().
func unicode_islower_impl(ts *ThreadState, self Value) Value {
	var i, length int
	var kind int
	var data string
	var cased bool
	s := asStr(self)

	length = PyUnicode_GET_LENGTH(s)
	kind = PyUnicode_KIND(s)
	data = s.data

	// Shortcut for single character strings
	if length == 1 {
		return PyBool_FromLong(
			Py_UNICODE_ISLOWER(PyUnicode_READ(kind, data, 0)))
	}

	// Special case for empty strings
	if length == 0 {
		return Py_False
	}

	if kind == PyUnicode_1BYTE_KIND { // none is titlecase
		var all uint16
		for i = 0; i < len(data); i++ {
			if all |= latin1Tests[data[i]]; all&AOTIsUpper != 0 {
				return Py_False
			}
		}
		return PyBool_FromLong(all&AOTIsLower != 0)
	}

	cased = false
	for i = 0; i < length; i++ {
		ch := PyUnicode_READ(kind, data, i)

		if Py_UNICODE_ISUPPER(ch) || Py_UNICODE_ISTITLE(ch) {
			return Py_False
		} else if !cased && Py_UNICODE_ISLOWER(ch) {
			cased = true
		}
	}
	return PyBool_FromLong(cased)
}

// unicode_isupper_impl is str.isupper().
func unicode_isupper_impl(ts *ThreadState, self Value) Value {
	var i, length int
	var kind int
	var data string
	var cased bool
	s := asStr(self)

	length = PyUnicode_GET_LENGTH(s)
	kind = PyUnicode_KIND(s)
	data = s.data

	// Shortcut for single character strings
	if length == 1 {
		return PyBool_FromLong(
			Py_UNICODE_ISUPPER(PyUnicode_READ(kind, data, 0)))
	}

	// Special case for empty strings
	if length == 0 {
		return Py_False
	}

	if kind == PyUnicode_1BYTE_KIND { // none is titlecase
		var all uint16
		for i = 0; i < len(data); i++ {
			if all |= latin1Tests[data[i]]; all&AOTIsLower != 0 {
				return Py_False
			}
		}
		return PyBool_FromLong(all&AOTIsUpper != 0)
	}

	cased = false
	for i = 0; i < length; i++ {
		ch := PyUnicode_READ(kind, data, i)

		if Py_UNICODE_ISLOWER(ch) || Py_UNICODE_ISTITLE(ch) {
			return Py_False
		} else if !cased && Py_UNICODE_ISUPPER(ch) {
			cased = true
		}
	}
	return PyBool_FromLong(cased)
}

// unicode_istitle_impl is str.istitle().
func unicode_istitle_impl(ts *ThreadState, self Value) Value {
	var i, length int
	var kind int
	var data string
	var cased, previous_is_cased bool
	s := asStr(self)

	length = PyUnicode_GET_LENGTH(s)
	kind = PyUnicode_KIND(s)
	data = s.data

	// Shortcut for single character strings
	if length == 1 {
		ch := PyUnicode_READ(kind, data, 0)
		return PyBool_FromLong(Py_UNICODE_ISTITLE(ch) ||
			Py_UNICODE_ISUPPER(ch))
	}

	// Special case for empty strings
	if length == 0 {
		return Py_False
	}

	cased = false
	previous_is_cased = false
	for i = 0; i < length; i++ {
		ch := PyUnicode_READ(kind, data, i)

		// orochi: most characters are below U+0100.
		if ch < 256 && latin1Tests[ch]&(AOTIsUpper|AOTIsLower) == 0 {
			previous_is_cased = false
		} else if Py_UNICODE_ISUPPER(ch) || Py_UNICODE_ISTITLE(ch) {
			if previous_is_cased {
				return Py_False
			}
			previous_is_cased = true
			cased = true
		} else if Py_UNICODE_ISLOWER(ch) {
			if !previous_is_cased {
				return Py_False
			}
			previous_is_cased = true
			cased = true
		} else {
			previous_is_cased = false
		}
	}
	return PyBool_FromLong(cased)
}

// unicode_isspace_impl is str.isspace().
func unicode_isspace_impl(ts *ThreadState, self Value) Value {
	return unicode_is_all(asStr(self), AOTIsSpace, Py_UNICODE_ISSPACE)
}

// unicode_is_all is the body that str.isspace, isalpha, isalnum,
// isdecimal, isdigit and isnumeric share (orochi: C repeats it in each):
// whether the string is not empty and pred holds for every code point; test
// is pred in latin1Tests.
func unicode_is_all(s *StrObject, test uint16, pred func(rune) bool) Value {
	var i, length int
	var kind int
	var data string

	if s.kind == PyUnicode_1BYTE_KIND {
		return PyBool_FromLong(len(s.data) != 0 && latin1All(s.data, test))
	}

	length = PyUnicode_GET_LENGTH(s)
	kind = PyUnicode_KIND(s)
	data = s.data

	// Shortcut for single character strings
	if length == 1 {
		return PyBool_FromLong(
			pred(PyUnicode_READ(kind, data, 0)))
	}

	// Special case for empty strings
	if length == 0 {
		return Py_False
	}

	for i = 0; i < length; i++ {
		ch := PyUnicode_READ(kind, data, i)
		if !pred(ch) {
			return Py_False
		}
	}
	return Py_True
}

// unicode_isalpha_impl is str.isalpha().
func unicode_isalpha_impl(ts *ThreadState, self Value) Value {
	return unicode_is_all(asStr(self), AOTIsAlpha, Py_UNICODE_ISALPHA)
}

// unicode_isalnum_impl is str.isalnum().
func unicode_isalnum_impl(ts *ThreadState, self Value) Value {
	return unicode_is_all(asStr(self), AOTIsAlnum, Py_UNICODE_ISALNUM)
}

// unicode_isdecimal_impl is str.isdecimal().
func unicode_isdecimal_impl(ts *ThreadState, self Value) Value {
	return unicode_is_all(asStr(self), AOTIsDecimal, Py_UNICODE_ISDECIMAL)
}

// unicode_isdigit_impl is str.isdigit().
func unicode_isdigit_impl(ts *ThreadState, self Value) Value {
	return unicode_is_all(asStr(self), AOTIsDigit, Py_UNICODE_ISDIGIT)
}

// unicode_isnumeric_impl is str.isnumeric().
func unicode_isnumeric_impl(ts *ThreadState, self Value) Value {
	return unicode_is_all(asStr(self), AOTIsNumeric, Py_UNICODE_ISNUMERIC)
}

// _PyUnicode_ScanIdentifier returns the length of the identifier that
// self starts with.
func _PyUnicode_ScanIdentifier(self *StrObject) int {
	var i int
	len := PyUnicode_GET_LENGTH(self)
	if len == 0 {
		// an empty string is not a valid identifier
		return 0
	}

	kind := PyUnicode_KIND(self)
	data := self.data
	if kind == PyUnicode_1BYTE_KIND { // orochi
		if latin1Tests[data[0]]&AOTIsIdentifier == 0 {
			return 0
		}
		for i = 1; i < len && latin1Tests[data[i]]&latin1XIDContinue != 0; i++ {
		}
		return i
	}
	ch := PyUnicode_READ(kind, data, 0)
	// PEP 3131 says that the first character must be in
	// XID_Start and subsequent characters in XID_Continue,
	// and for the ASCII range, the 2.x rules apply (i.e
	// start with letters and underscore, continue with
	// letters, digits, underscore). However, given the current
	// definition of XID_Start and XID_Continue, it is sufficient
	// to check just for these, except that _ must be allowed
	// as starting an identifier.
	if !_PyUnicode_IsXidStart(ch) && ch != 0x5F /* LOW LINE */ {
		return 0
	}

	for i = 1; i < len; i++ {
		ch = PyUnicode_READ(kind, data, i)
		if !_PyUnicode_IsXidContinue(ch) {
			return i
		}
	}
	return i
}

// PyUnicode_IsIdentifier reports whether self is a valid identifier.
func PyUnicode_IsIdentifier(self *StrObject) bool {
	i := _PyUnicode_ScanIdentifier(self)
	len := PyUnicode_GET_LENGTH(self)
	// an empty string is not a valid identifier
	return len != 0 && i == len
}

// unicode_isidentifier_impl is str.isidentifier().
func unicode_isidentifier_impl(ts *ThreadState, self Value) Value {
	return PyBool_FromLong(PyUnicode_IsIdentifier(asStr(self)))
}

// unicode_isprintable_impl is str.isprintable().
func unicode_isprintable_impl(ts *ThreadState, self Value) Value {
	var i, length int
	var kind int
	var data string
	s := asStr(self)

	length = PyUnicode_GET_LENGTH(s)
	kind = PyUnicode_KIND(s)
	data = s.data

	if kind == PyUnicode_1BYTE_KIND { // orochi
		return PyBool_FromLong(latin1All(data, AOTIsPrintable))
	}

	// Shortcut for single character strings
	if length == 1 {
		return PyBool_FromLong(
			Py_UNICODE_ISPRINTABLE(PyUnicode_READ(kind, data, 0)))
	}

	for i = 0; i < length; i++ {
		if !Py_UNICODE_ISPRINTABLE(PyUnicode_READ(kind, data, i)) {
			return Py_False
		}
	}
	return Py_True
}

// unicode_join is str.join(iterable, /).
func unicode_join(ts *ThreadState, self, iterable Value) Value {
	return PyUnicode_Join(ts, self, iterable)
}

// unicode_length is str's sq_length and mp_length.
func unicode_length(ts *ThreadState, self Value) int {
	return PyUnicode_GET_LENGTH(asStr(self))
}

// unicode_ljust is the Argument Clinic wrapper of str.ljust(width,
// fillchar=' ', /).
func unicode_ljust(ts *ThreadState, self Value, args []Value) Value {
	return unicode_just(ts, self, args, "ljust", unicode_ljust_impl)
}

// unicode_just is the Argument Clinic wrapper that str.ljust and str.rjust
// share (orochi: C has one generated copy for each, which differ only in
// the name).
func unicode_just(ts *ThreadState, self Value, args []Value, name string,
	impl func(ts *ThreadState, self Value, width int, fillchar rune) Value) Value {
	nargs := len(args)
	var width int
	var fillchar rune = ' '

	if !_PyArg_CheckPositional(ts, name, nargs, 1, 2) {
		return NULL
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		width = ival
	}
	if nargs >= 2 {
		if convert_uc(ts, args[1], &fillchar) == 0 {
			return NULL
		}
	}
	return impl(ts, self, width, fillchar)
}

func unicode_ljust_impl(ts *ThreadState, self Value, width int, fillchar rune) Value {
	if PyUnicode_GET_LENGTH(asStr(self)) >= width {
		return unicode_result_unchanged(self)
	}

	return pad(ts, self, 0, width-PyUnicode_GET_LENGTH(asStr(self)), fillchar)
}

// unicode_lower_impl is str.lower().
func unicode_lower_impl(ts *ThreadState, self Value) Value {
	if PyUnicode_IS_ASCII(asStr(self)) {
		return ascii_upper_or_lower(ts, asStr(self), true)
	}
	if PyUnicode_KIND(asStr(self)) == PyUnicode_1BYTE_KIND {
		if res := latin1Case(ts, asStr(self), 0); !res.IsNULL() {
			return res
		}
	}
	return case_operation(ts, asStr(self), do_lower)
}

const (
	LEFTSTRIP  = 0
	RIGHTSTRIP = 1
	BOTHSTRIP  = 2
)

// Arrays indexed by above
var stripfuncnames = [...]string{"lstrip", "rstrip", "strip"}

func STRIPNAME(i int) string { return stripfuncnames[i] }

// externally visible for str.strip(unicode)
func _PyUnicode_XStrip(self *StrObject, striptype int, sepobj *StrObject) Value {
	var data string
	var kind int
	var i, j, len int
	var sepmask BLOOM_MASK
	var seplen int

	kind = PyUnicode_KIND(self)
	data = self.data
	len = PyUnicode_GET_LENGTH(self)
	seplen = PyUnicode_GET_LENGTH(sepobj)
	if kind == PyUnicode_1BYTE_KIND {
		// orochi: a set of the characters needs no search for each.
		var set [4]uint64
		for i = 0; i < seplen; i++ {
			if ch := PyUnicode_READ_CHAR(sepobj, i); ch < 256 {
				set[ch>>6] |= 1 << (ch & 63)
			}
		}
		i, j = 0, len
		if striptype != RIGHTSTRIP {
			for i < j && set[data[i]>>6]>>(data[i]&63)&1 != 0 {
				i++
			}
		}
		if striptype != LEFTSTRIP {
			for i < j && set[data[j-1]>>6]>>(data[j-1]&63)&1 != 0 {
				j--
			}
		}
		return PyUnicode_Substring(self, i, j).value()
	}
	sepmask = make_bloom_mask(PyUnicode_KIND(sepobj),
		sepobj.data,
		seplen)

	i = 0
	if striptype != RIGHTSTRIP {
		for i < len {
			ch := PyUnicode_READ(kind, data, i)
			if !BLOOM(sepmask, ch) {
				break
			}
			if PyUnicode_FindChar(sepobj, ch, 0, seplen, 1) < 0 {
				break
			}
			i++
		}
	}

	j = len
	if striptype != LEFTSTRIP {
		j--
		for j >= i {
			ch := PyUnicode_READ(kind, data, j)
			if !BLOOM(sepmask, ch) {
				break
			}
			if PyUnicode_FindChar(sepobj, ch, 0, seplen, 1) < 0 {
				break
			}
			j--
		}

		j++
	}

	return PyUnicode_Substring(self, i, j).value()
}

// PyUnicode_Substring returns self[start:end] for 0 <= start and 0 <= end
// (an end past the string is its length). orochi: C raises IndexError
// for a negative start or end, which no caller passes; without a thread
// state to raise it in, that is a panic here.
func PyUnicode_Substring(self *StrObject, start, end int) *StrObject {
	var data string
	var kind int
	var length int

	length = PyUnicode_GET_LENGTH(self)
	end = min(end, length)

	if start == 0 && end == length {
		return asStr(unicode_result_unchanged(self.value()))
	}

	if start < 0 || end < 0 {
		panic("PyUnicode_Substring: string index out of range")
	}
	if start >= length || end < start {
		return unicode_empty // _Py_RETURN_UNICODE_EMPTY()
	}

	length = end - start
	if PyUnicode_IS_ASCII(self) {
		if length <= strInlineSize {
			// orochi: the object has room for a copy, which does not
			// keep self's memory alive.
			return asciiPiece(self, start, length)
		}
		return newStrPart(self, start, length)
	} else {
		kind = PyUnicode_KIND(self)
		data = self.data
		switch kind {
		case PyUnicode_1BYTE_KIND:
			return _PyUnicode_FromUCS1(ucsSlice[uint8](data)[start : start+length])
		case PyUnicode_2BYTE_KIND:
			return _PyUnicode_FromUCS2(ucsSlice[uint16](data)[start : start+length])
		}
		return _PyUnicode_FromUCS4(ucsSlice[uint32](data)[start : start+length])
	}
}

// as_ucs4 copies the code points of string into target, followed by a 0
// when copy_null is set, and returns target; with a nil target it returns
// a new buffer. It returns nil with an exception set on error.
// orochi: C's target and targetsize are the slice target, a view of the
// caller's buffer; a nil target is C's NULL. string_ is C's string.
func as_ucs4(ts *ThreadState, string_ Value, target []uint32, targetsize int,
	copy_null int) []uint32 {
	var kind int
	var data string
	var len_, targetlen int
	kind = PyUnicode_KIND(asStr(string_))
	data = asStr(string_).data
	len_ = PyUnicode_GET_LENGTH(asStr(string_))
	targetlen = len_
	if copy_null != 0 {
		targetlen++
	}
	if target == nil {
		// PyMem_New
		if allocTooLarge(targetlen * 4) {
			PyErr_NoMemory(ts)
			return nil
		}
		target = make([]uint32, targetlen)
	} else {
		if targetsize < targetlen {
			PyErr_Format(ts, PyExc_SystemError,
				"string is longer than the buffer")
			if copy_null != 0 && 0 < targetsize {
				target[0] = 0
			}
			return nil
		}
	}
	if kind == PyUnicode_1BYTE_KIND {
		start := ucsSlice[uint8](data)
		for i, c := range start[:len_] { // _PyUnicode_CONVERT_BYTES
			target[i] = uint32(c)
		}
	} else if kind == PyUnicode_2BYTE_KIND {
		start := ucsSlice[uint16](data)
		for i, c := range start[:len_] { // _PyUnicode_CONVERT_BYTES
			target[i] = uint32(c)
		}
	} else if kind == PyUnicode_4BYTE_KIND {
		copy(target, ucsSlice[uint32](data)[:len_]) // memcpy
	} else {
		panic("Py_UNREACHABLE")
	}
	if copy_null != 0 {
		target[len_] = 0
	}
	return target
}

// PyUnicode_AsUCS4 copies the code points of string into target (of
// len(target) code points, C's targetsize), followed by a 0 when
// copy_null is set. It returns target, or nil with an exception set.
func PyUnicode_AsUCS4(ts *ThreadState, string_ Value, target []uint32,
	copy_null int) []uint32 {
	if target == nil {
		PyErr_BadInternalCall(ts)
		return nil
	}
	return as_ucs4(ts, string_, target, len(target), copy_null)
}

// PyUnicode_AsUCS4Copy returns a new buffer with the code points of string
// followed by a 0, or nil with an exception set.
func PyUnicode_AsUCS4Copy(ts *ThreadState, string_ Value) []uint32 {
	return as_ucs4(ts, string_, nil, 0, 1)
}

// do_strip strips whitespace from self.
func do_strip(self Value, striptype int) Value {
	var len, i, j int
	s := asStr(self)

	len = PyUnicode_GET_LENGTH(s)

	if PyUnicode_IS_ASCII(s) {
		data := s.data

		i = 0
		if striptype != RIGHTSTRIP {
			for i < len {
				ch := data[i]
				if _Py_ascii_whitespace[ch] == 0 {
					break
				}
				i++
			}
		}

		j = len
		if striptype != LEFTSTRIP {
			j--
			for j >= i {
				ch := data[j]
				if _Py_ascii_whitespace[ch] == 0 {
					break
				}
				j--
			}
			j++
		}
	} else {
		kind := PyUnicode_KIND(s)
		data := s.data

		i = 0
		if striptype != RIGHTSTRIP {
			for i < len {
				ch := PyUnicode_READ(kind, data, i)
				if !Py_UNICODE_ISSPACE(ch) {
					break
				}
				i++
			}
		}

		j = len
		if striptype != LEFTSTRIP {
			j--
			for j >= i {
				ch := PyUnicode_READ(kind, data, j)
				if !Py_UNICODE_ISSPACE(ch) {
					break
				}
				j--
			}
			j++
		}
	}

	return PyUnicode_Substring(s, i, j).value()
}

// do_argstrip strips sep (None for whitespace) from self.
func do_argstrip(ts *ThreadState, self Value, striptype int, sep Value) Value {
	if !Is(sep, Py_None) {
		if PyUnicode_Check(sep) {
			return _PyUnicode_XStrip(asStr(self), striptype, asStr(sep))
		} else {
			PyErr_Format(ts, PyExc_TypeError,
				"%s arg must be None or str",
				STRIPNAME(striptype))
			return NULL
		}
	}

	return do_strip(self, striptype)
}

// unicode_strip_args is the Argument Clinic wrapper that str.strip,
// str.lstrip and str.rstrip share (orochi: C has one generated copy for
// each, which differ only in the name).
func unicode_strip_args(ts *ThreadState, self Value, args []Value, striptype int) Value {
	nargs := len(args)
	chars := Py_None

	if !_PyArg_CheckPositional(ts, STRIPNAME(striptype), nargs, 0, 1) {
		return NULL
	}
	if nargs >= 1 {
		chars = args[0]
	}
	return do_argstrip(ts, self, striptype, chars)
}

// unicode_strip is str.strip(chars=None, /).
func unicode_strip(ts *ThreadState, self Value, args []Value) Value {
	if len(args) == 0 {
		return do_strip(self, BOTHSTRIP)
	}
	return unicode_strip_args(ts, self, args, BOTHSTRIP) // unicode_strip_impl
}

// unicode_lstrip is str.lstrip(chars=None, /).
func unicode_lstrip(ts *ThreadState, self Value, args []Value) Value {
	if len(args) == 0 {
		return do_strip(self, LEFTSTRIP)
	}
	return unicode_strip_args(ts, self, args, LEFTSTRIP) // unicode_lstrip_impl
}

// unicode_rstrip is str.rstrip(chars=None, /).
func unicode_rstrip(ts *ThreadState, self Value, args []Value) Value {
	if len(args) == 0 {
		return do_strip(self, RIGHTSTRIP)
	}
	return unicode_strip_args(ts, self, args, RIGHTSTRIP) // unicode_rstrip_impl
}

// unicode_repeat is str's sq_repeat: str * len.
func unicode_repeat(ts *ThreadState, str Value, len int) Value {
	var u *StrObject
	var nchars, n int
	s := asStr(str)

	if len < 1 {
		return unicode_empty.value() // _Py_RETURN_UNICODE_EMPTY()
	}

	// no repeat, return original string
	if len == 1 {
		return unicode_result_unchanged(str)
	}

	if PyUnicode_GET_LENGTH(s) > maxSsize/len {
		PyErr_SetString(ts, PyExc_OverflowError,
			"repeated string is too long")
		return NULL
	}
	nchars = len * PyUnicode_GET_LENGTH(s)

	u = PyUnicode_New(ts, nchars, PyUnicode_MAX_CHAR_VALUE(s))
	if u == nil {
		return NULL
	}

	if PyUnicode_GET_LENGTH(s) == 1 {
		kind := PyUnicode_KIND(s)
		fill_char := PyUnicode_READ(kind, s.data, 0)
		if kind == PyUnicode_1BYTE_KIND {
			to := unsafe.Pointer(unsafe.SliceData(PyUnicode_DATA(u)))
			w := uint64(fill_char) * wordOnes
			for n = 0; n+8 <= len; n += 8 { // memset
				*(*uint64)(unsafe.Add(to, n)) = w
			}
			for ; n < len; n++ {
				*(*byte)(unsafe.Add(to, n)) = byte(fill_char)
			}
		} else if kind == PyUnicode_2BYTE_KIND {
			ucs2 := PyUnicode_2BYTE_DATA(u)
			for n = 0; n < len; n++ {
				ucs2[n] = uint16(fill_char)
			}
		} else {
			ucs4 := PyUnicode_4BYTE_DATA(u)
			for n = 0; n < len; n++ {
				ucs4[n] = uint32(fill_char)
			}
		}
	} else {
		char_size := PyUnicode_KIND(s)
		to := PyUnicode_DATA(u)
		// _PyBytes_Repeat(to, nchars * char_size, PyUnicode_DATA(str),
		// PyUnicode_GET_LENGTH(str) * char_size)
		len_dest := nchars * char_size
		copied := copy(to[:len_dest], s.data[:PyUnicode_GET_LENGTH(s)*char_size])
		for copied < len_dest {
			copied += copy(to[copied:len_dest], to[:copied])
		}
	}

	return u.value()
}

// PyUnicode_Replace returns str with up to maxcount (all when negative)
// substr replaced by replstr.
func PyUnicode_Replace(ts *ThreadState, str, substr, replstr Value, maxcount int) Value {
	if ensure_unicode(ts, str) < 0 || ensure_unicode(ts, substr) < 0 ||
		ensure_unicode(ts, replstr) < 0 {
		return NULL
	}
	return replace(ts, str, substr, replstr, maxcount)
}

var unicode_replace_parser = _PyArg_Parser{keywords: []string{"", "", "count"}, fname: "replace"}

// unicode_replace is the Argument Clinic wrapper of str.replace(old, new,
// /, count=-1).
func unicode_replace(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 2
	var old, new Value
	count := -1
	var argsbuf [3]Value

	if kwnames == nil && len(args) >= 2 && len(args) <= 3 {
		copy(argsbuf[:], args)
	} else if !_PyArg_UnpackKeywordsTo(ts, &unicode_replace_parser, args, nargs, nil, kwnames,
		2, 3, 0, &argsbuf[0], &argsbuf[1], &argsbuf[2]) {
		return NULL
	}
	if !PyUnicode_Check(argsbuf[0]) {
		_PyArg_BadArgument(ts, "replace", "argument 1", "str", argsbuf[0])
		return NULL
	}
	old = argsbuf[0]
	if !PyUnicode_Check(argsbuf[1]) {
		_PyArg_BadArgument(ts, "replace", "argument 2", "str", argsbuf[1])
		return NULL
	}
	new = argsbuf[1]
	if noptargs != 0 {
		ival := -1
		iobj := _PyNumber_Index(ts, argsbuf[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		count = ival
	} else if s, o, n := asStr(self), asStr(old), asStr(new); len(o.data) == 1 && s.kind == PyUnicode_1BYTE_KIND && s.ObType == &PyUnicode_Type {
		// orochi: most of the replacements that escape a text find nothing.
		i := indexChar(s.data, o.data[0])
		if i < 0 {
			return self
		}
		if n.kind == PyUnicode_1BYTE_KIND && o != n {
			if u, done := strReplace(ts, s, o, n, maxSsize, i); done {
				if u == nil {
					return NULL
				}
				return u.value()
			}
		}
	}
	return unicode_replace_impl(ts, self, old, new, count)
}

func unicode_replace_impl(ts *ThreadState, self, old, new Value, count int) Value {
	return replace(ts, self, old, new, count)
}

// unicode_removeprefix is str.removeprefix(prefix, /).
func unicode_removeprefix(ts *ThreadState, self, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "removeprefix", "argument", "str", arg)
		return NULL
	}
	return unicode_removeprefix_impl(ts, self, arg)
}

func unicode_removeprefix_impl(ts *ThreadState, self, prefix Value) Value {
	match := tailmatch(asStr(self), asStr(prefix), 0, maxSsize, -1)
	if match == -1 {
		return NULL
	}
	if match != 0 {
		return PyUnicode_Substring(asStr(self), PyUnicode_GET_LENGTH(asStr(prefix)),
			PyUnicode_GET_LENGTH(asStr(self))).value()
	}
	return unicode_result_unchanged(self)
}

// unicode_removesuffix is str.removesuffix(suffix, /).
func unicode_removesuffix(ts *ThreadState, self, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "removesuffix", "argument", "str", arg)
		return NULL
	}
	return unicode_removesuffix_impl(ts, self, arg)
}

func unicode_removesuffix_impl(ts *ThreadState, self, suffix Value) Value {
	match := tailmatch(asStr(self), asStr(suffix), 0, maxSsize, +1)
	if match == -1 {
		return NULL
	}
	if match != 0 {
		return PyUnicode_Substring(asStr(self), 0, PyUnicode_GET_LENGTH(asStr(self))-
			PyUnicode_GET_LENGTH(asStr(suffix))).value()
	}
	return unicode_result_unchanged(self)
}

// unicode_repr is repr(str).
func unicode_repr(ts *ThreadState, unicode Value) Value {
	u := asStr(unicode)
	isize := PyUnicode_GET_LENGTH(u)
	idata := u.data

	// Compute length of output, quote characters, and
	// maximum character
	osize := 0
	var maxch rune = 127
	squote := 0
	dquote := 0
	ikind := PyUnicode_KIND(u)
	for i := 0; i < isize; i++ {
		ch := PyUnicode_READ(ikind, idata, i)
		incr := 1
		switch ch {
		case '\'':
			squote++
		case '"':
			dquote++
		case '\\', '\t', '\r', '\n':
			incr = 2
		default:
			// Fast-path ASCII
			if ch < ' ' || ch == 0x7f {
				incr = 4 // \xHH
			} else if ch < 0x7f {
			} else if Py_UNICODE_ISPRINTABLE(ch) {
				maxch = max(ch, maxch)
			} else if ch < 0x100 {
				incr = 4 // \xHH
			} else if ch < 0x10000 {
				incr = 6 // \uHHHH
			} else {
				incr = 10 // \uHHHHHHHH
			}
		}
		if osize > maxSsize-incr {
			PyErr_SetString(ts, PyExc_OverflowError,
				"string is too long to generate repr")
			return NULL
		}
		osize += incr
	}

	var quote rune = '\''
	changed := osize != isize
	if squote != 0 {
		changed = true
		if dquote != 0 {
			// Both squote and dquote present. Use squote,
			// and escape them
			osize += squote
		} else {
			quote = '"'
		}
	}
	osize += 2 // quotes

	repr := PyUnicode_New(ts, osize, maxch)
	if repr == nil {
		return NULL
	}
	okind := PyUnicode_KIND(repr)
	odata := PyUnicode_DATA(repr)

	if !changed {
		PyUnicode_WRITE(okind, odata, 0, quote)

		_PyUnicode_FastCopyCharacters(repr, 1,
			u, 0,
			isize)

		PyUnicode_WRITE(okind, odata, osize-1, quote)
	} else {
		switch okind {
		case PyUnicode_1BYTE_KIND:
			ucslib_repr(u, quote, ucsSlice[uint8](repr.data))
		case PyUnicode_2BYTE_KIND:
			ucslib_repr(u, quote, ucsSlice[uint16](repr.data))
		default:
			ucslib_repr(u, quote, ucsSlice[uint32](repr.data))
		}
	}

	return repr.value()
}

// unicode_rfind is the Argument Clinic wrapper of str.rfind(sub[, start[,
// end]], /).
func unicode_rfind(ts *ThreadState, str Value, args []Value) Value {
	return unicode_find_or_index(ts, str, args, "rfind", unicode_rfind_impl)
}

func unicode_rfind_impl(ts *ThreadState, str, substr *StrObject, start, end int) int {
	result := any_find_slice(str, substr, start, end, -1)
	if result < 0 {
		return -1
	}
	return result
}

// unicode_rindex is the Argument Clinic wrapper of str.rindex(sub[,
// start[, end]], /).
func unicode_rindex(ts *ThreadState, str Value, args []Value) Value {
	return unicode_find_or_index(ts, str, args, "rindex", unicode_rindex_impl)
}

func unicode_rindex_impl(ts *ThreadState, str, substr *StrObject, start, end int) int {
	result := any_find_slice(str, substr, start, end, -1)
	if result == -1 {
		PyErr_SetString(ts, PyExc_ValueError, "substring not found")
	} else if result < 0 {
		return -1
	}
	return result
}

// unicode_rjust is the Argument Clinic wrapper of str.rjust(width,
// fillchar=' ', /).
func unicode_rjust(ts *ThreadState, self Value, args []Value) Value {
	return unicode_just(ts, self, args, "rjust", unicode_rjust_impl)
}

func unicode_rjust_impl(ts *ThreadState, self Value, width int, fillchar rune) Value {
	if PyUnicode_GET_LENGTH(asStr(self)) >= width {
		return unicode_result_unchanged(self)
	}

	return pad(ts, self, width-PyUnicode_GET_LENGTH(asStr(self)), 0, fillchar)
}

// PyUnicode_Split returns s.split(sep, maxsplit); a NULL sep splits at
// whitespace.
func PyUnicode_Split(ts *ThreadState, s, sep Value, maxsplit int) Value {
	if ensure_unicode(ts, s) < 0 || (!sep.IsNULL() && ensure_unicode(ts, sep) < 0) {
		return NULL
	}

	return split(ts, s, sep, maxsplit)
}

var unicode_split_parser = _PyArg_Parser{keywords: []string{"sep", "maxsplit"}, fname: "split"}

// unicode_split is the Argument Clinic wrapper of str.split(sep=None,
// maxsplit=-1).
func unicode_split(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return unicode_split_args(ts, self, args, kwnames, &unicode_split_parser, unicode_split_impl)
}

// unicode_split_args is the Argument Clinic wrapper that str.split and
// str.rsplit share (orochi: C has one generated copy for each, which
// differ only in the name).
func unicode_split_args(ts *ThreadState, self Value, args []Value, kwnames *TupleObject,
	parser *_PyArg_Parser, impl func(ts *ThreadState, self, sep Value, maxsplit int) Value) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args)
	sep := Py_None
	maxsplit := -1
	var argsbuf [2]Value

	if kwnames == nil && nargs <= 1 {
		// orochi: the usual calls, without the parser.
		if nargs == 1 {
			sep = args[0]
		}
		return impl(ts, self, sep, maxsplit)
	}

	if !_PyArg_UnpackKeywordsTo(ts, parser, args, nargs, nil, kwnames,
		0, 2, 0, &argsbuf[0], &argsbuf[1]) {
		return NULL
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !argsbuf[0].IsNULL() {
		sep = argsbuf[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, argsbuf[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		maxsplit = ival
	}
skip_optional_pos:
	return impl(ts, self, sep, maxsplit)
}

func unicode_split_impl(ts *ThreadState, self, sep Value, maxsplit int) Value {
	if Is(sep, Py_None) {
		return split(ts, self, NULL, maxsplit)
	}
	if PyUnicode_Check(sep) {
		return split(ts, self, sep, maxsplit)
	}

	PyErr_Format(ts, PyExc_TypeError,
		"must be str or None, not %.100s",
		Py_TYPE(sep).TpName)
	return NULL
}

// PyUnicode_Partition returns str_obj.partition(sep_obj).
func PyUnicode_Partition(ts *ThreadState, str_obj, sep_obj Value) Value {
	var out Value
	var kind1, kind2 int
	var buf1, buf2 string
	var len1, len2 int

	if ensure_unicode(ts, str_obj) < 0 || ensure_unicode(ts, sep_obj) < 0 {
		return NULL
	}
	s, sep := asStr(str_obj), asStr(sep_obj)

	kind1 = PyUnicode_KIND(s)
	kind2 = PyUnicode_KIND(sep)
	len1 = PyUnicode_GET_LENGTH(s)
	len2 = PyUnicode_GET_LENGTH(sep)
	if kind1 < kind2 || len1 < len2 {
		empty := unicode_empty.value() // Borrowed reference
		return PyTuple_Pack(str_obj, empty, empty)
	}
	buf1 = s.data
	buf2 = sep.data
	if kind2 != kind1 {
		buf2 = unicode_askind(kind2, buf2, len2, kind1)
	}

	switch kind1 {
	case PyUnicode_1BYTE_KIND:
		// asciilib_partition or ucs1lib_partition
		out = ucslib_partition(ts, str_obj, ucsSlice[uint8](buf1), sep_obj, ucsSlice[uint8](buf2))
	case PyUnicode_2BYTE_KIND:
		out = ucslib_partition(ts, str_obj, ucsSlice[uint16](buf1), sep_obj, ucsSlice[uint16](buf2))
	case PyUnicode_4BYTE_KIND:
		out = ucslib_partition(ts, str_obj, ucsSlice[uint32](buf1), sep_obj, ucsSlice[uint32](buf2))
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}

	return out
}

// PyUnicode_RPartition returns str_obj.rpartition(sep_obj).
func PyUnicode_RPartition(ts *ThreadState, str_obj, sep_obj Value) Value {
	var out Value
	var kind1, kind2 int
	var buf1, buf2 string
	var len1, len2 int

	if ensure_unicode(ts, str_obj) < 0 || ensure_unicode(ts, sep_obj) < 0 {
		return NULL
	}
	s, sep := asStr(str_obj), asStr(sep_obj)

	kind1 = PyUnicode_KIND(s)
	kind2 = PyUnicode_KIND(sep)
	len1 = PyUnicode_GET_LENGTH(s)
	len2 = PyUnicode_GET_LENGTH(sep)
	if kind1 < kind2 || len1 < len2 {
		empty := unicode_empty.value() // Borrowed reference
		return PyTuple_Pack(empty, empty, str_obj)
	}
	buf1 = s.data
	buf2 = sep.data
	if kind2 != kind1 {
		buf2 = unicode_askind(kind2, buf2, len2, kind1)
	}

	switch kind1 {
	case PyUnicode_1BYTE_KIND:
		// asciilib_rpartition or ucs1lib_rpartition
		out = ucslib_rpartition(ts, str_obj, ucsSlice[uint8](buf1), sep_obj, ucsSlice[uint8](buf2))
	case PyUnicode_2BYTE_KIND:
		out = ucslib_rpartition(ts, str_obj, ucsSlice[uint16](buf1), sep_obj, ucsSlice[uint16](buf2))
	case PyUnicode_4BYTE_KIND:
		out = ucslib_rpartition(ts, str_obj, ucsSlice[uint32](buf1), sep_obj, ucsSlice[uint32](buf2))
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}

	return out
}

// unicode_partition is str.partition(sep, /).
func unicode_partition(ts *ThreadState, self, sep Value) Value {
	return PyUnicode_Partition(ts, self, sep)
}

// unicode_rpartition is str.rpartition(sep, /).
func unicode_rpartition(ts *ThreadState, self, sep Value) Value {
	return PyUnicode_RPartition(ts, self, sep)
}

// PyUnicode_RSplit returns s.rsplit(sep, maxsplit); a NULL sep splits at
// whitespace.
func PyUnicode_RSplit(ts *ThreadState, s, sep Value, maxsplit int) Value {
	if ensure_unicode(ts, s) < 0 || (!sep.IsNULL() && ensure_unicode(ts, sep) < 0) {
		return NULL
	}

	return rsplit(ts, s, sep, maxsplit)
}

var unicode_rsplit_parser = _PyArg_Parser{keywords: []string{"sep", "maxsplit"}, fname: "rsplit"}

// unicode_rsplit is the Argument Clinic wrapper of str.rsplit(sep=None,
// maxsplit=-1).
func unicode_rsplit(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return unicode_split_args(ts, self, args, kwnames, &unicode_rsplit_parser, unicode_rsplit_impl)
}

func unicode_rsplit_impl(ts *ThreadState, self, sep Value, maxsplit int) Value {
	if Is(sep, Py_None) {
		return rsplit(ts, self, NULL, maxsplit)
	}
	if PyUnicode_Check(sep) {
		return rsplit(ts, self, sep, maxsplit)
	}

	PyErr_Format(ts, PyExc_TypeError,
		"must be str or None, not %.100s",
		Py_TYPE(sep).TpName)
	return NULL
}

var unicode_splitlines_parser = _PyArg_Parser{keywords: []string{"keepends"}, fname: "splitlines"}

// unicode_splitlines is the Argument Clinic wrapper of
// str.splitlines(keepends=False).
func unicode_splitlines(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args)
	keepends := 0
	var argsbuf [1]Value

	if !_PyArg_UnpackKeywordsTo(ts, &unicode_splitlines_parser, args, nargs, nil, kwnames,
		0, 1, 0, &argsbuf[0]) {
		return NULL
	}
	if noptargs != 0 {
		keepends = PyObject_IsTrue(ts, argsbuf[0])
		if keepends < 0 {
			return NULL
		}
	}
	return unicode_splitlines_impl(ts, self, keepends != 0)
}

func unicode_splitlines_impl(ts *ThreadState, self Value, keepends bool) Value {
	return PyUnicode_Splitlines(ts, self, keepends)
}

// unicode_str is str's tp_str.
func unicode_str(ts *ThreadState, self Value) Value {
	return unicode_result_unchanged(self)
}

// unicode_swapcase_impl is str.swapcase().
func unicode_swapcase_impl(ts *ThreadState, self Value) Value {
	if PyUnicode_IS_ASCII(asStr(self)) {
		return asciiSwapCase(ts, asStr(self), 'A'*wordOnes, 'a'*wordOnes)
	}
	return case_operation(ts, asStr(self), do_swapcase)
}

func unicode_maketrans_from_dict(ts *ThreadState, x, newdict Value) int {
	var key, value Value
	i := 0
	var res int
	for PyDict_Next(x, &i, &key, &value) {
		if PyUnicode_Check(key) {
			var newkey Value
			var kind int
			var data string
			if PyUnicode_GET_LENGTH(asStr(key)) != 1 {
				PyErr_SetString(ts, PyExc_ValueError, "string keys in translate"+
					"table must be of length 1")
				return -1
			}
			kind = PyUnicode_KIND(asStr(key))
			data = asStr(key).data
			newkey = PyLong_FromLong(int64(PyUnicode_READ(kind, data, 0)))
			res = PyDict_SetItem(ts, newdict, newkey, value)
			if res < 0 {
				return -1
			}
		} else if PyLong_Check(key) {
			if PyDict_SetItem(ts, newdict, key, value) < 0 {
				return -1
			}
		} else {
			PyErr_SetString(ts, PyExc_TypeError, "keys in translate table must"+
				"be strings or integers")
			return -1
		}
	}
	return 0
}

// unicode_maketrans is the Argument Clinic wrapper of the static method
// str.maketrans(x, y=<unrepresentable>, z=<unrepresentable>, /).
func unicode_maketrans(ts *ThreadState, null Value, args []Value) Value {
	nargs := len(args)
	var x Value
	y := NULL
	z := NULL

	if !_PyArg_CheckPositional(ts, "maketrans", nargs, 1, 3) {
		return NULL
	}
	x = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if !PyUnicode_Check(args[1]) {
		_PyArg_BadArgument(ts, "maketrans", "argument 2", "str", args[1])
		return NULL
	}
	y = args[1]
	if nargs < 3 {
		goto skip_optional
	}
	if !PyUnicode_Check(args[2]) {
		_PyArg_BadArgument(ts, "maketrans", "argument 3", "str", args[2])
		return NULL
	}
	z = args[2]
skip_optional:
	return unicode_maketrans_impl(ts, x, y, z)
}

func unicode_maketrans_impl(ts *ThreadState, x, y, z Value) Value {
	var new, key, value Value
	var i int
	var res int

	new = PyDict_New()
	if !y.IsNULL() {
		var x_kind, y_kind, z_kind int
		var x_data, y_data, z_data string

		// x must be a string too, of equal length
		if !PyUnicode_Check(x) {
			PyErr_SetString(ts, PyExc_TypeError, "first maketrans argument must "+
				"be a string if there is a second argument")
			return NULL // goto err
		}
		if PyUnicode_GET_LENGTH(asStr(x)) != PyUnicode_GET_LENGTH(asStr(y)) {
			PyErr_SetString(ts, PyExc_ValueError, "the first two maketrans "+
				"arguments must have equal length")
			return NULL // goto err
		}
		// create entries for translating chars in x to those in y
		x_kind = PyUnicode_KIND(asStr(x))
		y_kind = PyUnicode_KIND(asStr(y))
		x_data = asStr(x).data
		y_data = asStr(y).data
		for i = 0; i < PyUnicode_GET_LENGTH(asStr(x)); i++ {
			key = PyLong_FromLong(int64(PyUnicode_READ(x_kind, x_data, i)))
			value = PyLong_FromLong(int64(PyUnicode_READ(y_kind, y_data, i)))
			res = PyDict_SetItem(ts, new, key, value)
			if res < 0 {
				return NULL // goto err
			}
		}
		// create entries for deleting chars in z
		if !z.IsNULL() {
			z_kind = PyUnicode_KIND(asStr(z))
			z_data = asStr(z).data
			for i = 0; i < PyUnicode_GET_LENGTH(asStr(z)); i++ {
				key = PyLong_FromLong(int64(PyUnicode_READ(z_kind, z_data, i)))
				res = PyDict_SetItem(ts, new, key, Py_None)
				if res < 0 {
					return NULL // goto err
				}
			}
		}
	} else {
		// x must be a dict
		if !PyAnyDict_CheckExact(x) {
			PyErr_SetString(ts, PyExc_TypeError, "if you give only one argument "+
				"to maketrans it must be a dict")
			return NULL // goto err
		}
		// copy entries into the new dict, converting string keys to int keys
		errcode := unicode_maketrans_from_dict(ts, x, new)
		if errcode < 0 {
			return NULL // goto err
		}
	}
	return new
}

// make_translate_exception creates or adjusts a UnicodeTranslateError.
func make_translate_exception(ts *ThreadState, exceptionObject *Value,
	unicode Value, startpos, endpos int, reason string) {
	if exceptionObject.IsNULL() {
		*exceptionObject = _PyUnicodeTranslateError_Create(ts,
			unicode, startpos, endpos, reason)
	} else {
		if PyUnicodeTranslateError_SetStart(ts, *exceptionObject, startpos) != 0 {
			goto onError
		}
		if PyUnicodeTranslateError_SetEnd(ts, *exceptionObject, endpos) != 0 {
			goto onError
		}
		if PyUnicodeTranslateError_SetReason(ts, *exceptionObject, reason) != 0 {
			goto onError
		}
		return
	onError:
		*exceptionObject = NULL // Py_CLEAR(*exceptionObject)
	}
}

// error handling callback helper:
// build arguments, call the callback and check the arguments,
// put the result into newpos and return the replacement string, which
// has to be freed by the caller
func unicode_translate_call_errorhandler(ts *ThreadState, errors cstring,
	errorHandler *Value, reason string,
	unicode Value, exceptionObject *Value,
	startpos, endpos int, newpos *int) Value {
	const argparse = "translating error handler must return (str, int) tuple"

	var i_newpos int
	var restuple Value
	var resunicode Value

	if errorHandler.IsNULL() {
		*errorHandler = PyCodec_LookupError(ts, errors)
		if errorHandler.IsNULL() {
			return NULL
		}
	}

	make_translate_exception(ts, exceptionObject,
		unicode, startpos, endpos, reason)
	if exceptionObject.IsNULL() {
		return NULL
	}

	restuple = PyObject_CallOneArg(ts, *errorHandler, *exceptionObject)
	if restuple.IsNULL() {
		return NULL
	}
	if !PyTuple_Check(restuple) {
		PyErr_SetString(ts, PyExc_TypeError, argparse)
		return NULL
	}
	if !PyArg_ParseTuple(ts, asTuple(restuple), "Un;"+argparse,
		&resunicode, &i_newpos) {
		return NULL
	}
	if i_newpos < 0 {
		*newpos = PyUnicode_GET_LENGTH(asStr(unicode)) + i_newpos
	} else {
		*newpos = i_newpos
	}
	if *newpos < 0 || *newpos > PyUnicode_GET_LENGTH(asStr(unicode)) {
		PyErr_Format(ts, PyExc_IndexError, "position %zd from error handler out of bounds", *newpos)
		return NULL
	}
	return resunicode
}

// charmapItem is PyMapping_GetOptionalItem for charmaptranslate_lookup: found is
// false when mapping has no w, and x is NULL with an exception set on error.
func charmapItem(ts *ThreadState, mapping, w Value) (x Value, found bool) {
	rc := PyMapping_GetOptionalItem(ts, mapping, w, &x)
	return x, rc != 0
}

// Lookup the character c in the mapping and put the result in result.
// The result can be PyLong, PyUnicode, None or NULL.
// If the result is PyLong, put its value in replace.
// Return 0 on success, -1 on error
func charmaptranslate_lookup(ts *ThreadState, c rune, mapping Value, result *Value, replace *rune) int {
	w := PyLong_FromLong(int64(c))
	x, found := NULL, true
	if PyDict_CheckExact(mapping) {
		// orochi: without the address of x, which would make it an allocation.
		x = PyDict_GetItemWithError(ts, mapping, w)
		found = !x.IsNULL() || PyErr_Occurred(ts) != nil
	} else {
		x, found = charmapItem(ts, mapping, w)
	}
	if !found {
		// No mapping found means: use 1:1 mapping.
		*result = NULL
		return 0
	}
	if x.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_LookupError) {
			// No mapping found means: use 1:1 mapping.
			PyErr_Clear(ts)
			*result = NULL
			return 0
		} else {
			return -1
		}
	} else if Is(x, Py_None) {
		*result = x
		return 0
	} else if PyLong_Check(x) {
		value := PyLong_AsLong(ts, x)
		if value < 0 || value > MAX_UNICODE {
			// orochi: also when PyLong_AsLong raised OverflowError
			// (value -1), as C does, replacing it.
			PyErr_Format(ts, PyExc_ValueError,
				"character mapping must be in range(0x%lx)",
				MAX_UNICODE+1)
			return -1
		}
		*result = x
		*replace = rune(value)
		return 0
	} else if PyUnicode_Check(x) {
		*result = x
		return 0
	} else {
		// wrong return value
		PyErr_SetString(ts, PyExc_TypeError,
			"character mapping must return integer, None or str")
		return -1
	}
}

// lookup the character, write the result into the writer.
// Return 1 if the result was written into the writer, return 0 if the
// mapping was undefined, raise an exception return -1 on error.
func charmaptranslate_output(ts *ThreadState, ch rune, mapping Value, writer *PyUnicodeWriter) int {
	var item Value
	var replace rune

	if charmaptranslate_lookup(ts, ch, mapping, &item, &replace) != 0 {
		return -1
	}

	if item.IsNULL() {
		// not found => default to 1:1 mapping
		if _PyUnicodeWriter_WriteChar(ts, writer, ch) < 0 {
			return -1
		}
		return 1
	}

	if Is(item, Py_None) {
		return 0
	}

	if PyLong_Check(item) {
		if _PyUnicodeWriter_WriteChar(ts, writer, replace) < 0 {
			return -1
		}
		return 1
	}

	if !PyUnicode_Check(item) {
		return -1
	}

	if _PyUnicodeWriter_WriteStr(ts, writer, asStr(item)) < 0 {
		return -1
	}

	return 1
}

func unicode_fast_translate_lookup(ts *ThreadState, mapping Value, ch uint8, translate *[128]uint8) int {
	var item Value
	var replace rune
	ret := 0

	if charmaptranslate_lookup(ts, rune(ch), mapping, &item, &replace) != 0 {
		return -1
	}

	if Is(item, Py_None) {
		// deletion
		translate[ch] = 0xfe
	} else if item.IsNULL() {
		// not found => default to 1:1 mapping
		translate[ch] = ch
		return 1
	} else if PyLong_Check(item) {
		if replace > 127 {
			// invalid character or character outside ASCII:
			// skip the fast translate
			goto exit
		}
		translate[ch] = uint8(replace)
	} else if PyUnicode_Check(item) {
		if PyUnicode_GET_LENGTH(asStr(item)) != 1 {
			goto exit
		}

		replace = PyUnicode_READ_CHAR(asStr(item), 0)
		if replace > 127 {
			goto exit
		}
		translate[ch] = uint8(replace)
	} else {
		// not None, NULL, long or unicode
		goto exit
	}
	ret = 1

exit:
	return ret
}

// Fast path for ascii => ascii translation. Return 1 if the whole string
// was translated into writer, return 0 if the input string was partially
// translated into writer, raise an exception and return -1 on error.
func unicode_fast_translate(ts *ThreadState, input *StrObject, mapping Value,
	writer *PyUnicodeWriter, ignore bool, input_pos *int) int {
	var ascii_table [128]uint8
	var ch, ch2 uint8
	var len int
	res := 0

	len = PyUnicode_GET_LENGTH(input)

	for k := 0; k < 128; k += 8 { // memset(ascii_table, 0xff, 128)
		putWord(unsafe.Pointer(&ascii_table), k, ^uint64(0))
	}

	// orochi: in and out index the code units of input and of the
	// writer's buffer.
	in_ := PyUnicode_1BYTE_DATA(input)
	end := len
	in := 0

	out_ := PyUnicode_1BYTE_DATA(writer.buffer)
	out := 0

	for ; in < end; in++ {
		ch = in_[in]
		ch2 = ascii_table[ch]
		if ch2 == 0xff {
			translate := unicode_fast_translate_lookup(ts, mapping, ch,
				&ascii_table)
			if translate < 0 {
				return -1
			}
			if translate == 0 {
				goto exit
			}
			ch2 = ascii_table[ch]
		}
		if ch2 == 0xfe {
			if ignore {
				continue
			}
			goto exit
		}
		out_[out] = ch2
		out++
	}
	res = 1

exit:
	writer.pos = out
	*input_pos = in
	return res
}

// _PyUnicode_TranslateCharmap returns input translated by mapping, with
// the error handler errors for characters that map to None.
func _PyUnicode_TranslateCharmap(ts *ThreadState, input Value, mapping Value, errors cstring) Value {
	// input object
	var data string
	var size, i int
	var kind int
	// output buffer
	var writer PyUnicodeWriter
	// error handler
	reason := "character maps to <undefined>"
	var errorHandler Value
	var exc Value
	var ignore bool
	var res int
	in := asStr(input)

	if mapping.IsNULL() {
		PyErr_BadArgument(ts)
		return NULL
	}

	data = in.data
	kind = PyUnicode_KIND(in)
	size = PyUnicode_GET_LENGTH(in)

	if size == 0 {
		return PyUnicode_FromObject(ts, input)
	}

	// allocate enough for a simple 1:1 translation without
	// replacements, if we need more, we'll resize
	_PyUnicodeWriter_Init(&writer)
	if _PyUnicodeWriter_Prepare(ts, &writer, size, 127) == -1 {
		goto onError
	}

	ignore = (!errors.isNULL() && errors.s == "ignore")

	if PyUnicode_IS_ASCII(in) {
		res = unicode_fast_translate(ts, in, mapping, &writer, ignore, &i)
		if res < 0 {
			_PyUnicodeWriter_Dealloc(&writer)
			return NULL
		}
		if res == 1 {
			return _PyUnicodeWriter_Finish(ts, &writer)
		}
	} else {
		i = 0
	}

	for i < size {
		// try to encode it
		var translate int
		var repunicode Value
		var newpos int
		// startpos for collecting untranslatable chars
		var collstart int
		var collend int
		var ch rune

		ch = PyUnicode_READ(kind, data, i)
		translate = charmaptranslate_output(ts, ch, mapping, &writer)
		if translate < 0 {
			goto onError
		}

		if translate != 0 {
			// it worked => adjust input pointer
			i++
			continue
		}

		// untranslatable character
		collstart = i
		collend = i + 1

		// find all untranslatable characters
		for collend < size {
			var x Value
			var replace rune
			ch = PyUnicode_READ(kind, data, collend)
			if charmaptranslate_lookup(ts, ch, mapping, &x, &replace) != 0 {
				goto onError
			}
			if !Is(x, Py_None) {
				break
			}
			collend++
		}

		if ignore {
			i = collend
		} else {
			repunicode = unicode_translate_call_errorhandler(ts, errors, &errorHandler,
				reason, input, &exc,
				collstart, collend, &newpos)
			if repunicode.IsNULL() {
				goto onError
			}
			if _PyUnicodeWriter_WriteStr(ts, &writer, asStr(repunicode)) < 0 {
				goto onError
			}
			i = newpos
		}
	}
	return _PyUnicodeWriter_Finish(ts, &writer)

onError:
	_PyUnicodeWriter_Dealloc(&writer)
	return NULL
}

// PyUnicode_Translate returns str translated by mapping, with the error
// handler errors (NULL is strict).
func PyUnicode_Translate(ts *ThreadState, str, mapping Value, errors cstring) Value {
	if ensure_unicode(ts, str) < 0 {
		return NULL
	}
	return _PyUnicode_TranslateCharmap(ts, str, mapping, errors)
}

// unicode_translate is str.translate(table, /).
func unicode_translate(ts *ThreadState, self, table Value) Value {
	return _PyUnicode_TranslateCharmap(ts, self, table, cstr("ignore"))
}

// unicode_upper_impl is str.upper().
func unicode_upper_impl(ts *ThreadState, self Value) Value {
	if PyUnicode_IS_ASCII(asStr(self)) {
		return ascii_upper_or_lower(ts, asStr(self), false)
	}
	if PyUnicode_KIND(asStr(self)) == PyUnicode_1BYTE_KIND {
		if res := latin1Case(ts, asStr(self), 1); !res.IsNULL() {
			return res
		}
	}
	return case_operation(ts, asStr(self), do_upper)
}

// unicode_zfill is the Argument Clinic wrapper of str.zfill(width, /).
func unicode_zfill(ts *ThreadState, self, arg Value) Value {
	var width int

	{
		ival := -1
		iobj := _PyNumber_Index(ts, arg)
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		width = ival
	}
	return unicode_zfill_impl(ts, self, width)
}

func unicode_zfill_impl(ts *ThreadState, self Value, width int) Value {
	var fill int
	var u Value
	var kind int
	var data []byte
	var chr rune

	if PyUnicode_GET_LENGTH(asStr(self)) >= width {
		return unicode_result_unchanged(self)
	}

	fill = width - PyUnicode_GET_LENGTH(asStr(self))

	u = pad(ts, self, fill, 0, '0')

	if u.IsNULL() {
		return NULL
	}

	kind = PyUnicode_KIND(asStr(u))
	data = PyUnicode_DATA(asStr(u))
	// orochi: C reads the terminating NUL of u when self is empty
	// (fill is then the length of u); a str has no terminator here.
	if fill < PyUnicode_GET_LENGTH(asStr(u)) {
		chr = PyUnicode_READ(kind, asStr(u).data, fill)
	}

	if chr == '+' || chr == '-' {
		// move sign to beginning of string
		PyUnicode_WRITE(kind, data, 0, chr)
		PyUnicode_WRITE(kind, data, fill, '0')
	}

	return u
}

// unicode_startswith is the Argument Clinic wrapper of
// str.startswith(prefix[, start[, end]], /).
func unicode_startswith(ts *ThreadState, self Value, args []Value) Value {
	if len(args) == 1 && PyUnicode_CheckExact(args[0]) {
		// orochi: the usual call, without what the others need.
		return PyBool_FromLong(unicodeHasEnd(asStr(self), asStr(args[0]), -1))
	}
	return unicode_tailmatch_args(ts, self, args, "startswith", unicode_startswith_impl)
}

// unicode_tailmatch_args is the Argument Clinic wrapper that
// str.startswith and str.endswith share (orochi: C has one generated copy
// for each, which differ only in the name).
func unicode_tailmatch_args(ts *ThreadState, self Value, args []Value, name string,
	impl func(ts *ThreadState, self, subobj Value, start, end int) Value) Value {
	nargs := len(args)
	var subobj Value
	start := 0
	end := maxSsize

	if !_PyArg_CheckPositional(ts, name, nargs, 1, 3) {
		return NULL
	}
	subobj = args[0]
	if nargs >= 2 {
		if !_PyEval_SliceIndex(ts, args[1], &start) {
			return NULL
		}
		if nargs >= 3 {
			if !_PyEval_SliceIndex(ts, args[2], &end) {
				return NULL
			}
		}
	}
	return impl(ts, self, subobj, start, end)
}

func unicode_startswith_impl(ts *ThreadState, self, subobj Value, start, end int) Value {
	if PyTuple_Check(subobj) {
		var i int
		for i = 0; i < PyTuple_GET_SIZE(asTuple(subobj)); i++ {
			substring := asTuple(subobj).ObItem[i]
			if !PyUnicode_Check(substring) {
				PyErr_Format(ts, PyExc_TypeError,
					"tuple for startswith must only contain str, "+
						"not %.100s",
					Py_TYPE(substring).TpName)
				return NULL
			}
			result := tailmatch(asStr(self), asStr(substring), start, end, -1)
			if result < 0 {
				return NULL
			}
			if result != 0 {
				return Py_True
			}
		}
		// nothing matched
		return Py_False
	}
	if !PyUnicode_Check(subobj) {
		PyErr_Format(ts, PyExc_TypeError,
			"startswith first arg must be str or "+
				"a tuple of str, not %.100s", Py_TYPE(subobj).TpName)
		return NULL
	}
	result := tailmatch(asStr(self), asStr(subobj), start, end, -1)
	if result < 0 {
		return NULL
	}
	return PyBool_FromLong(result != 0)
}

// unicode_endswith is the Argument Clinic wrapper of str.endswith(suffix[,
// start[, end]], /).
func unicode_endswith(ts *ThreadState, self Value, args []Value) Value {
	if len(args) == 1 && PyUnicode_CheckExact(args[0]) {
		return PyBool_FromLong(unicodeHasEnd(asStr(self), asStr(args[0]), +1))
	}
	return unicode_tailmatch_args(ts, self, args, "endswith", unicode_endswith_impl)
}

func unicode_endswith_impl(ts *ThreadState, self, subobj Value, start, end int) Value {
	if PyTuple_Check(subobj) {
		var i int
		for i = 0; i < PyTuple_GET_SIZE(asTuple(subobj)); i++ {
			substring := asTuple(subobj).ObItem[i]
			if !PyUnicode_Check(substring) {
				PyErr_Format(ts, PyExc_TypeError,
					"tuple for endswith must only contain str, "+
						"not %.100s",
					Py_TYPE(substring).TpName)
				return NULL
			}
			result := tailmatch(asStr(self), asStr(substring), start, end, +1)
			if result < 0 {
				return NULL
			}
			if result != 0 {
				return Py_True
			}
		}
		return Py_False
	}
	if !PyUnicode_Check(subobj) {
		PyErr_Format(ts, PyExc_TypeError,
			"endswith first arg must be str or "+
				"a tuple of str, not %.100s", Py_TYPE(subobj).TpName)
		return NULL
	}
	result := tailmatch(asStr(self), asStr(subobj), start, end, +1)
	if result < 0 {
		return NULL
	}
	return PyBool_FromLong(result != 0)
}

// unicode___format__ is the Argument Clinic wrapper of
// str.__format__(format_spec, /).
func unicode___format__(ts *ThreadState, self, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "__format__", "argument", "str", arg)
		return NULL
	}
	return unicode___format___impl(ts, self, arg)
}

func unicode___format___impl(ts *ThreadState, self, format_spec Value) Value {
	var writer PyUnicodeWriter
	var ret int

	_PyUnicodeWriter_Init(&writer)
	ret = _PyUnicode_FormatAdvancedWriter(ts, &writer,
		self, format_spec, 0,
		PyUnicode_GET_LENGTH(asStr(format_spec)))
	if ret == -1 {
		_PyUnicodeWriter_Dealloc(&writer)
		return NULL
	}
	return _PyUnicodeWriter_Finish(ts, &writer)
}

// PyUnicode_IS_COMPACT reports whether the code units of s follow its
// structure in one block. orochi: the exact strs, which PyUnicode_New
// makes, are; the instances of subclasses of str, which unicode_subtype_new
// makes with a separate block, are not.
func PyUnicode_IS_COMPACT(s *StrObject) bool { return s.ObType == &PyUnicode_Type }

// PyUnicode_IS_COMPACT_ASCII reports whether s is compact and ASCII.
func PyUnicode_IS_COMPACT_ASCII(s *StrObject) bool { return s.ascii && PyUnicode_IS_COMPACT(s) }

// _PyUnicode_HAS_UTF8_MEMORY reports whether s holds its UTF-8 form apart
// from its code units. orochi: str does not cache its UTF-8 form, except
// that CPython's statically allocated one-character Latin-1 strings carry
// theirs, for which the non-ASCII strings of latin1 stand.
func _PyUnicode_HAS_UTF8_MEMORY(s *StrObject) bool {
	return !s.ascii && s.kind == PyUnicode_1BYTE_KIND && len(s.data) == 1 && latin1[s.data[0]] == s
}

// unicode_sizeof_impl is str.__sizeof__().
func unicode_sizeof_impl(ts *ThreadState, self Value) Value {
	var size int
	s := asStr(self)

	// If it's a compact object, account for base structure +
	// character data.
	if PyUnicode_IS_COMPACT_ASCII(s) {
		size = sizeofPyASCIIObject + PyUnicode_GET_LENGTH(s) + 1
	} else if PyUnicode_IS_COMPACT(s) {
		size = sizeofPyCompactUnicodeObject +
			(PyUnicode_GET_LENGTH(s)+1)*PyUnicode_KIND(s)
	} else {
		// If it is a two-block object, account for base object, and
		// for character block if present.
		size = sizeofPyUnicodeObject
		size += (PyUnicode_GET_LENGTH(s) + 1) *
			PyUnicode_KIND(s)
	}
	if _PyUnicode_HAS_UTF8_MEMORY(s) {
		size += 2 + 1 // PyUnicode_UTF8_LENGTH(self) + 1
	}

	return PyLong_FromSsize_t(size)
}

// unicode_getnewargs is str.__getnewargs__().
func unicode_getnewargs(ts *ThreadState, v Value) Value {
	copy := _PyUnicode_Copy(asStr(v))
	return PyTuple_Pack(copy.value()) // Py_BuildValue("(N)", copy)
}

// unicode_mod is str's nb_remainder: v % w.
func unicode_mod(ts *ThreadState, v, w Value) Value {
	if !PyUnicode_Check(v) {
		return Py_NotImplemented // Py_RETURN_NOTIMPLEMENTED
	}
	return PyUnicode_Format(ts, v, w)
}

// unicode_slice returns the n characters of s from start on, which are in range.
func unicode_slice(s *StrObject, start, n int) Value {
	if n <= 0 {
		return unicode_empty.value() // _Py_RETURN_UNICODE_EMPTY()
	}
	if n == PyUnicode_GET_LENGTH(s) {
		return unicode_result_unchanged(s.value())
	}
	if s.ascii && n <= strInlineSize {
		return asciiPiece(s, start, n).value()
	}
	return PyUnicode_Substring(s, start, start+n).value()
}

// unicode_subscript is str's mp_subscript: self[item].
func unicode_subscript(ts *ThreadState, self, item Value) Value {
	s := asStr(self)
	if _PyIndex_Check(item) {
		i := PyNumber_AsSsize_t(ts, item, PyExc_IndexError)
		if i == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if i < 0 {
			i += PyUnicode_GET_LENGTH(s)
		}
		return unicode_getitem(ts, self, i)
	} else if PySlice_Check(item) {
		var start, stop, step, slicelength, i int
		var cur int
		var result *StrObject
		var src_data string
		var dest_data []byte
		var src_kind, dest_kind int
		var ch, max_char, kind_limit rune

		if PySlice_Unpack(ts, item, &start, &stop, &step) < 0 {
			return NULL
		}
		slicelength = PySlice_AdjustIndices(PyUnicode_GET_LENGTH(s),
			&start, &stop, step)

		if slicelength <= 0 || step == 1 {
			return unicode_slice(s, start, slicelength)
		}
		// General case
		src_kind = PyUnicode_KIND(s)
		src_data = s.data
		if !PyUnicode_IS_ASCII(s) {
			kind_limit = kind_maxchar_limit(src_kind)
			max_char = 0
			for cur, i = start, 0; i < slicelength; cur, i = cur+step, i+1 {
				ch = PyUnicode_READ(src_kind, src_data, cur)
				if ch > max_char {
					max_char = ch
					if max_char >= kind_limit {
						break
					}
				}
			}
		} else {
			max_char = 127
		}
		result = PyUnicode_New(ts, slicelength, max_char)
		if result == nil {
			return NULL
		}
		dest_kind = PyUnicode_KIND(result)
		dest_data = PyUnicode_DATA(result)

		for cur, i = start, 0; i < slicelength; cur, i = cur+step, i+1 {
			ch := PyUnicode_READ(src_kind, src_data, cur)
			PyUnicode_WRITE(dest_kind, dest_data, i, ch)
		}
		return result.value()
	} else {
		PyErr_Format(ts, PyExc_TypeError, "string indices must be integers, not '%.200s'",
			Py_TYPE(item).TpName)
		return NULL
	}
}

var unicode_new_parser = _PyArg_Parser{keywords: []string{"object", "encoding", "errors"}, fname: "str"}

// unicode_new is the Argument Clinic wrapper of str.__new__, whose
// arguments object, encoding and errors are all optional.
func unicode_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	x := NULL
	// orochi: C's NULL encoding and errors are the absent ones here.
	var encoding, errors string
	haveEncoding, haveErrors := false, false
	var fastargs [3]Value

	if !_PyArg_UnpackKeywordsTo(ts, &unicode_new_parser, args.ObItem, nargs, kwargs, nil,
		0, 3, 0, &fastargs[0], &fastargs[1], &fastargs[2]) {
		return NULL
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		x = fastargs[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !fastargs[1].IsNULL() {
		if !arg_as_str(ts, "str", "argument 'encoding'", fastargs[1], &encoding) {
			return NULL
		}
		haveEncoding = true
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !arg_as_str(ts, "str", "argument 'errors'", fastargs[2], &errors) {
		return NULL
	}
	haveErrors = true
skip_optional_pos:
	return unicode_new_impl(ts, t, x, encoding, haveEncoding, errors, haveErrors)
}

// unicode_new_impl is str.__new__. orochi: haveEncoding and haveErrors
// say whether encoding and errors are given (not C's NULL).
func unicode_new_impl(ts *ThreadState, t *TypeObject, x Value,
	encoding string, haveEncoding bool, errors string, haveErrors bool) Value {
	var unicode Value

	if x.IsNULL() {
		unicode = unicode_empty.value() // unicode_get_empty()
	} else if !haveEncoding && !haveErrors {
		unicode = PyObject_Str(ts, x)
	} else {
		unicode = PyUnicode_FromEncodedObject(ts, x, cstring{encoding, haveEncoding}, cstring{errors, haveErrors})
	}

	if !unicode.IsNULL() && t != &PyUnicode_Type {
		unicode = unicode_subtype_new(ts, t, unicode)
	}
	return unicode
}

// arg_as_utf8 returns the str obj, the argument name of str(), in UTF-8.
func arg_as_utf8(ts *ThreadState, obj Value, name string, out *string) bool {
	if !PyUnicode_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError,
			"str() argument '%s' must be str, not %T",
			name, obj)
		return false
	}
	// _PyUnicode_AsUTF8NoNUL
	s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(obj))
	if !ok {
		return false
	}
	if strings.IndexByte(s, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return false
	}
	*out = s
	return true
}

// unicode_vectorcall is str's vectorcall.
func unicode_vectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	if kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0 {
		// Fallback to unicode_new()
		tuple := _PyTuple_FromArray(args[:nargs])
		dict := _PyStack_AsDict(ts, args[nargs:], kwnames)
		if dict == nil {
			return NULL
		}
		ret := unicode_new(ts, cast[TypeObject](typ.O), tuple, dict)
		return ret
	}
	if !_PyArg_CheckPositional(ts, "str", nargs, 0, 3) {
		return NULL
	}
	if nargs == 0 {
		return unicode_empty.value() // unicode_get_empty()
	}
	object := args[0]
	if nargs == 1 {
		return PyObject_Str(ts, object)
	}
	var encoding string
	if !arg_as_utf8(ts, args[1], "encoding", &encoding) {
		return NULL
	}
	errors := "" // NULL
	if nargs == 3 {
		if !arg_as_utf8(ts, args[2], "errors", &errors) {
			return NULL
		}
	}
	return PyUnicode_FromEncodedObject(ts, object, cstr(encoding), cstring{errors, nargs == 3})
}

// unicode_subtype_new returns an instance of the subclass type of str with
// the value of the str unicode.
func unicode_subtype_new(ts *ThreadState, t *TypeObject, unicode Value) Value {
	var self Value
	var length, char_size int
	var kind int
	u := asStr(unicode)

	self = PyType_GenericAlloc(ts, t, 0) // type->tp_alloc(type, 0)
	if self.IsNULL() {
		return NULL
	}
	s := asStr(self)
	kind = PyUnicode_KIND(u)
	length = PyUnicode_GET_LENGTH(u)

	s.hash = u.hash // _PyUnicode_HASH(self) = _PyUnicode_HASH(unicode)
	s.interned = 0
	s.kind = uint8(kind)
	s.ascii = u.ascii

	if kind == PyUnicode_1BYTE_KIND {
		char_size = 1
	} else if kind == PyUnicode_2BYTE_KIND {
		char_size = 2
	} else {
		char_size = 4
	}

	// Ensure we won't overflow the length.
	if length > (maxSsize/char_size - 1) {
		PyErr_NoMemory(ts)
		return NULL
	}
	// orochi: the code units of a str never change once it is made, so
	// the instance shares those of unicode (C's PyMem_Malloc and memcpy).
	s.data = u.data
	s.noteMemory(strMemory(u))

	return self
}

// The methods of str, in the order of unicode_methods.
var unicode_methods = []PyMethodDef{
	{MlName: "encode", MlMeth: methFastcallKw(unicode_encode), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: unicode_encode__doc__},
	{MlName: "replace", MlMeth: methFastcallKw(unicode_replace), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: unicode_replace__doc__},
	{MlName: "split", MlMeth: methFastcallKw(unicode_split), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: unicode_split__doc__},
	{MlName: "rsplit", MlMeth: methFastcallKw(unicode_rsplit), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: unicode_rsplit__doc__},
	{MlName: "join", MlMeth: methO(unicode_join), MlFlags: METH_O, MlDoc: unicode_join__doc__},
	{MlName: "capitalize", MlMeth: methNoargs(unicode_capitalize_impl), MlFlags: METH_NOARGS, MlDoc: unicode_capitalize__doc__},
	{MlName: "casefold", MlMeth: methNoargs(unicode_casefold_impl), MlFlags: METH_NOARGS, MlDoc: unicode_casefold__doc__},
	{MlName: "title", MlMeth: methNoargs(unicode_title_impl), MlFlags: METH_NOARGS, MlDoc: unicode_title__doc__},
	{MlName: "center", MlMeth: methFastcall(unicode_center), MlFlags: METH_FASTCALL, MlDoc: unicode_center__doc__},
	{MlName: "count", MlMeth: methFastcall(unicode_count), MlFlags: METH_FASTCALL, MlDoc: unicode_count__doc__},
	{MlName: "expandtabs", MlMeth: methFastcallKw(unicode_expandtabs), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: unicode_expandtabs__doc__},
	{MlName: "find", MlMeth: methFastcall(unicode_find), MlFlags: METH_FASTCALL, MlDoc: unicode_find__doc__},
	{MlName: "partition", MlMeth: methO(unicode_partition), MlFlags: METH_O, MlDoc: unicode_partition__doc__},
	{MlName: "index", MlMeth: methFastcall(unicode_index), MlFlags: METH_FASTCALL, MlDoc: unicode_index__doc__},
	{MlName: "ljust", MlMeth: methFastcall(unicode_ljust), MlFlags: METH_FASTCALL, MlDoc: unicode_ljust__doc__},
	{MlName: "lower", MlMeth: methNoargs(unicode_lower_impl), MlFlags: METH_NOARGS, MlDoc: unicode_lower__doc__},
	{MlName: "lstrip", MlMeth: methFastcall(unicode_lstrip), MlFlags: METH_FASTCALL, MlDoc: unicode_lstrip__doc__},
	{MlName: "rfind", MlMeth: methFastcall(unicode_rfind), MlFlags: METH_FASTCALL, MlDoc: unicode_rfind__doc__},
	{MlName: "rindex", MlMeth: methFastcall(unicode_rindex), MlFlags: METH_FASTCALL, MlDoc: unicode_rindex__doc__},
	{MlName: "rjust", MlMeth: methFastcall(unicode_rjust), MlFlags: METH_FASTCALL, MlDoc: unicode_rjust__doc__},
	{MlName: "rstrip", MlMeth: methFastcall(unicode_rstrip), MlFlags: METH_FASTCALL, MlDoc: unicode_rstrip__doc__},
	{MlName: "rpartition", MlMeth: methO(unicode_rpartition), MlFlags: METH_O, MlDoc: unicode_rpartition__doc__},
	{MlName: "splitlines", MlMeth: methFastcallKw(unicode_splitlines), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: unicode_splitlines__doc__},
	{MlName: "strip", MlMeth: methFastcall(unicode_strip), MlFlags: METH_FASTCALL, MlDoc: unicode_strip__doc__},
	{MlName: "swapcase", MlMeth: methNoargs(unicode_swapcase_impl), MlFlags: METH_NOARGS, MlDoc: unicode_swapcase__doc__},
	{MlName: "translate", MlMeth: methO(unicode_translate), MlFlags: METH_O, MlDoc: unicode_translate__doc__},
	{MlName: "upper", MlMeth: methNoargs(unicode_upper_impl), MlFlags: METH_NOARGS, MlDoc: unicode_upper__doc__},
	{MlName: "startswith", MlMeth: methFastcall(unicode_startswith), MlFlags: METH_FASTCALL, MlDoc: unicode_startswith__doc__},
	{MlName: "endswith", MlMeth: methFastcall(unicode_endswith), MlFlags: METH_FASTCALL, MlDoc: unicode_endswith__doc__},
	{MlName: "removeprefix", MlMeth: methO(unicode_removeprefix), MlFlags: METH_O, MlDoc: unicode_removeprefix__doc__},
	{MlName: "removesuffix", MlMeth: methO(unicode_removesuffix), MlFlags: METH_O, MlDoc: unicode_removesuffix__doc__},
	{MlName: "isascii", MlMeth: methNoargs(unicode_isascii_impl), MlFlags: METH_NOARGS, MlDoc: unicode_isascii__doc__},
	{MlName: "islower", MlMeth: methNoargs(unicode_islower_impl), MlFlags: METH_NOARGS, MlDoc: unicode_islower__doc__},
	{MlName: "isupper", MlMeth: methNoargs(unicode_isupper_impl), MlFlags: METH_NOARGS, MlDoc: unicode_isupper__doc__},
	{MlName: "istitle", MlMeth: methNoargs(unicode_istitle_impl), MlFlags: METH_NOARGS, MlDoc: unicode_istitle__doc__},
	{MlName: "isspace", MlMeth: methNoargs(unicode_isspace_impl), MlFlags: METH_NOARGS, MlDoc: unicode_isspace__doc__},
	{MlName: "isdecimal", MlMeth: methNoargs(unicode_isdecimal_impl), MlFlags: METH_NOARGS, MlDoc: unicode_isdecimal__doc__},
	{MlName: "isdigit", MlMeth: methNoargs(unicode_isdigit_impl), MlFlags: METH_NOARGS, MlDoc: unicode_isdigit__doc__},
	{MlName: "isnumeric", MlMeth: methNoargs(unicode_isnumeric_impl), MlFlags: METH_NOARGS, MlDoc: unicode_isnumeric__doc__},
	{MlName: "isalpha", MlMeth: methNoargs(unicode_isalpha_impl), MlFlags: METH_NOARGS, MlDoc: unicode_isalpha__doc__},
	{MlName: "isalnum", MlMeth: methNoargs(unicode_isalnum_impl), MlFlags: METH_NOARGS, MlDoc: unicode_isalnum__doc__},
	{MlName: "isidentifier", MlMeth: methNoargs(unicode_isidentifier_impl), MlFlags: METH_NOARGS, MlDoc: unicode_isidentifier__doc__},
	{MlName: "isprintable", MlMeth: methNoargs(unicode_isprintable_impl), MlFlags: METH_NOARGS, MlDoc: unicode_isprintable__doc__},
	{MlName: "zfill", MlMeth: methO(unicode_zfill), MlFlags: METH_O, MlDoc: unicode_zfill__doc__},
	{MlName: "format", MlMeth: methVarargsKw(do_string_format), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: format__doc__},
	{MlName: "format_map", MlMeth: methO(do_string_format_map), MlFlags: METH_O, MlDoc: format_map__doc__},
	{MlName: "__format__", MlMeth: methO(unicode___format__), MlFlags: METH_O, MlDoc: unicode___format____doc__},
	{MlName: "maketrans", MlMeth: methFastcall(unicode_maketrans), MlFlags: METH_FASTCALL | METH_STATIC, MlDoc: unicode_maketrans__doc__},
	{MlName: "__sizeof__", MlMeth: methNoargs(unicode_sizeof_impl), MlFlags: METH_NOARGS, MlDoc: unicode_sizeof__doc__},
	{MlName: "__getnewargs__", MlMeth: methNoargs(unicode_getnewargs), MlFlags: METH_NOARGS},
}

// PyUnicode_Type is str.
var PyUnicode_Type TypeObject

// --- Unicode Iterator ---------------------------------------------------

type unicodeiterobject struct {
	Object
	it_index int
	it_seq   *StrObject // Set to NULL when iterator is exhausted
}

func unicodeiter_next(ts *ThreadState, op Value) Value {
	it := cast[unicodeiterobject](op.O)
	var seq *StrObject

	seq = it.it_seq
	if seq == nil {
		return NULL
	}

	if it.it_index < PyUnicode_GET_LENGTH(seq) {
		kind := PyUnicode_KIND(seq)
		data := seq.data
		chr := PyUnicode_READ(kind, data, it.it_index)
		it.it_index++
		char := unicode_char(ts, chr)
		if char == nil {
			return NULL
		}
		return char.value()
	}

	it.it_seq = nil
	return NULL
}

func unicode_ascii_iter_next(ts *ThreadState, op Value) Value {
	it := cast[unicodeiterobject](op.O)
	seq := it.it_seq
	if seq == nil {
		return NULL
	}
	if it.it_index < PyUnicode_GET_LENGTH(seq) {
		chr := seq.data[it.it_index]
		it.it_index++
		return latin1[chr].value() // &_Py_SINGLETON(strings).ascii[chr]
	}
	it.it_seq = nil
	return NULL
}

func unicodeiter_len(ts *ThreadState, op Value) Value {
	it := cast[unicodeiterobject](op.O)
	len := 0
	if it.it_seq != nil {
		len = PyUnicode_GET_LENGTH(it.it_seq) - it.it_index
	}
	return PyLong_FromSsize_t(len)
}

// orochi: length_hint_doc, reduce_doc and setstate_doc, which have the
// same text here, are setobject.go's and rangeobject.go's.

func unicodeiter_reduce(ts *ThreadState, op Value) Value {
	it := cast[unicodeiterobject](op.O)
	iter := _PyEval_GetBuiltin(ts, _Py_ID.iter)
	if iter.IsNULL() {
		return NULL
	}

	// _PyEval_GetBuiltin can invoke arbitrary code,
	// call must be before access of iterator pointers.
	// see issue #101765

	if it.it_seq != nil {
		return PyTuple_Pack(iter, PyTuple_Pack(it.it_seq.value()), PyLong_FromSsize_t(it.it_index))
	} else {
		u := unicode_empty.value() // unicode_get_empty()
		return PyTuple_Pack(iter, PyTuple_Pack(u))
	}
}

func unicodeiter_setstate(ts *ThreadState, op, state Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	it := cast[unicodeiterobject](op.O)
	index := PyLong_AsSsize_t(ts, state)
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if it.it_seq != nil {
		if index < 0 {
			index = 0
		} else if index > PyUnicode_GET_LENGTH(it.it_seq) {
			index = PyUnicode_GET_LENGTH(it.it_seq) // iterator truncated
		}
		it.it_index = index
	}
	return Py_None
}

var unicodeiter_methods = []PyMethodDef{
	{MlName: "__length_hint__", MlMeth: methNoargs(unicodeiter_len), MlFlags: METH_NOARGS, MlDoc: length_hint_doc},
	{MlName: "__reduce__", MlMeth: methNoargs(unicodeiter_reduce), MlFlags: METH_NOARGS, MlDoc: reduce_doc},
	{MlName: "__setstate__", MlMeth: methO(unicodeiter_setstate), MlFlags: METH_O, MlDoc: setstate_doc},
}

// PyUnicodeIter_Type is str_iterator.
var PyUnicodeIter_Type TypeObject

// _PyUnicodeASCIIIter_Type is str_ascii_iterator.
var _PyUnicodeASCIIIter_Type TypeObject

// unicode_iter is str's tp_iter.
func unicode_iter(ts *ThreadState, seq Value) Value {
	var it *unicodeiterobject

	if !PyUnicode_Check(seq) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if PyUnicode_IS_COMPACT_ASCII(asStr(seq)) {
		it = &unicodeiterobject{Object: Object{ObType: &_PyUnicodeASCIIIter_Type}}
	} else {
		it = &unicodeiterobject{Object: Object{ObType: &PyUnicodeIter_Type}}
	}
	it.it_index = 0
	it.it_seq = asStr(seq)
	return valueOf(it)
}

var unicode_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbRemainder: unicode_mod,
	},
	PySequenceMethods: PySequenceMethods{
		SqLength:   unicode_length,
		SqConcat:   PyUnicode_Concat,
		SqRepeat:   unicode_repeat,
		SqItem:     unicode_getitem,
		SqContains: PyUnicode_Contains,
	},
	PyMappingMethods: PyMappingMethods{
		MpLength:    unicode_length,
		MpSubscript: unicode_subscript,
	},
}

func init() {
	PyUnicode_Type = TypeObject{
		TpName:      "str",
		TpBasicsize: sizeofPyUnicodeObject,
		TpItemsize:  0,
		// Slots
		TpRepr:     unicode_repr,
		TpHash:     unicode_hash,
		TpStr:      unicode_str,
		TpGetattro: PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_UNICODE_SUBCLASS |
			_Py_TPFLAGS_MATCH_SELF,
		TpDoc:         unicode_doc,
		TpRichcompare: PyUnicode_RichCompare,
		TpIter:        unicode_iter,
		TpMethods:     unicode_methods,
		TpNew:         unicode_new,
		TpVectorcall:  unicode_vectorcall,
		TypeSlots:     &unicode_slots,
		layout:        layoutOf[StrObject](0),
	}
	PyUnicodeIter_Type = TypeObject{
		fastIter:    fastIterStr,
		TpName:      "str_iterator",
		TpBasicsize: 32, // sizeof(unicodeiterobject)
		TpItemsize:  0,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  unicodeiter_next,
		TpMethods:   unicodeiter_methods,
		layout:      layoutOf[unicodeiterobject](0),
	}
	_PyUnicodeASCIIIter_Type = TypeObject{
		fastIter:    fastIterStr,
		TpName:      "str_ascii_iterator",
		TpBasicsize: 32, // sizeof(unicodeiterobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  unicode_ascii_iter_next,
		TpMethods:   unicodeiter_methods,
		layout:      layoutOf[unicodeiterobject](0),
	}
	registerStaticType(&PyUnicode_Type)
	registerStaticType(&PyUnicodeIter_Type)
	registerStaticType(&_PyUnicodeASCIIIter_Type)
}

// --- Docstrings (Objects/clinic/unicodeobject.c.h and the PyDoc_STRVARs
// of Objects/unicodeobject.c) -------------------------------------------

const unicode_title__doc__ = "title($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a version of the string where each word is titlecased.\n" +
	"\n" +
	"More specifically, words start with uppercased characters and all\n" +
	"remaining cased characters have lower case."

const unicode_capitalize__doc__ = "capitalize($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a capitalized version of the string.\n" +
	"\n" +
	"More specifically, make the first character have upper case and the\n" +
	"rest lower case."

const unicode_casefold__doc__ = "casefold($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a version of the string suitable for caseless comparisons."

const unicode_center__doc__ = "center($self, width, fillchar=' ', /)\n" +
	"--\n" +
	"\n" +
	"Return a centered string of length width.\n" +
	"\n" +
	"Padding is done using the specified fill character (default is\n" +
	"a space)."

const unicode_count__doc__ = "count($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the number of non-overlapping occurrences of substring sub in string S[start:end].\n" +
	"\n" +
	"Optional arguments start and end are interpreted as in slice\n" +
	"notation."

const unicode_encode__doc__ = "encode($self, /, encoding='utf-8', errors='strict')\n" +
	"--\n" +
	"\n" +
	"Encode the string using the codec registered for encoding.\n" +
	"\n" +
	"  encoding\n" +
	"    The encoding in which to encode the string.\n" +
	"  errors\n" +
	"    The error handling scheme to use for encoding errors.\n" +
	"    The default is 'strict' meaning that encoding errors raise a\n" +
	"    UnicodeEncodeError.  Other possible values are 'ignore', 'replace'\n" +
	"    and 'xmlcharrefreplace' as well as any other name registered with\n" +
	"    codecs.register_error that can handle UnicodeEncodeErrors."

const unicode_expandtabs__doc__ = "expandtabs($self, /, tabsize=8)\n" +
	"--\n" +
	"\n" +
	"Return a copy where all tab characters are expanded using spaces.\n" +
	"\n" +
	"If tabsize is not given, a tab size of 8 characters is assumed."

const unicode_find__doc__ = "find($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the lowest index in S where substring sub is found, such that sub is contained within S[start:end].\n" +
	"\n" +
	"Optional arguments start and end are interpreted as in slice\n" +
	"notation.  Return -1 on failure."

const unicode_index__doc__ = "index($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the lowest index in S where substring sub is found, such that sub is contained within S[start:end].\n" +
	"\n" +
	"Optional arguments start and end are interpreted as in slice\n" +
	"notation.  Raises ValueError when the substring is not found."

const unicode_isascii__doc__ = "isascii($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if all characters in the string are ASCII, False otherwise.\n" +
	"\n" +
	"ASCII characters have code points in the range U+0000-U+007F.\n" +
	"Empty string is ASCII too."

const unicode_islower__doc__ = "islower($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the string is a lowercase string, False otherwise.\n" +
	"\n" +
	"A string is lowercase if all cased characters in the string are\n" +
	"lowercase and there is at least one cased character in the string."

const unicode_isupper__doc__ = "isupper($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the string is an uppercase string, False otherwise.\n" +
	"\n" +
	"A string is uppercase if all cased characters in the string are\n" +
	"uppercase and there is at least one cased character in the string."

const unicode_istitle__doc__ = "istitle($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the string is a title-cased string, False otherwise.\n" +
	"\n" +
	"In a title-cased string, upper- and title-case characters may only\n" +
	"follow uncased characters and lowercase characters only cased ones."

const unicode_isspace__doc__ = "isspace($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the string is a whitespace string, False otherwise.\n" +
	"\n" +
	"A string is whitespace if all characters in the string are\n" +
	"whitespace and there is at least one character in the string."

const unicode_isalpha__doc__ = "isalpha($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the string is an alphabetic string, False otherwise.\n" +
	"\n" +
	"A string is alphabetic if all characters in the string are\n" +
	"alphabetic and there is at least one character in the string."

const unicode_isalnum__doc__ = "isalnum($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the string is an alpha-numeric string, False otherwise.\n" +
	"\n" +
	"A string is alpha-numeric if all characters in the string are\n" +
	"alpha-numeric and there is at least one character in the string."

const unicode_isdecimal__doc__ = "isdecimal($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the string is a decimal string, False otherwise.\n" +
	"\n" +
	"A string is a decimal string if all characters in the string are\n" +
	"decimal and there is at least one character in the string."

const unicode_isdigit__doc__ = "isdigit($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the string is a digit string, False otherwise.\n" +
	"\n" +
	"A string is a digit string if all characters in the string are\n" +
	"digits and there is at least one character in the string."

const unicode_isnumeric__doc__ = "isnumeric($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the string is a numeric string, False otherwise.\n" +
	"\n" +
	"A string is numeric if all characters in the string are numeric and\n" +
	"there is at least one character in the string."

const unicode_isidentifier__doc__ = "isidentifier($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the string is a valid Python identifier, False otherwise.\n" +
	"\n" +
	"Call keyword.iskeyword(s) to test whether string s is a reserved\n" +
	"identifier, such as \"def\" or \"class\"."

const unicode_isprintable__doc__ = "isprintable($self, /)\n" +
	"--\n" +
	"\n" +
	"Return True if all characters in the string are printable, False otherwise.\n" +
	"\n" +
	"A character is printable if repr() may use it in its output."

const unicode_join__doc__ = "join($self, iterable, /)\n" +
	"--\n" +
	"\n" +
	"Concatenate any number of strings.\n" +
	"\n" +
	"The string whose method is called is inserted in between each given\n" +
	"string.  The result is returned as a new string.\n" +
	"\n" +
	"Example: '.'.join(['ab', 'pq', 'rs']) -> 'ab.pq.rs'"

const unicode_ljust__doc__ = "ljust($self, width, fillchar=' ', /)\n" +
	"--\n" +
	"\n" +
	"Return a left-justified string of length width.\n" +
	"\n" +
	"Padding is done using the specified fill character (default is\n" +
	"a space)."

const unicode_lower__doc__ = "lower($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the string converted to lowercase."

const unicode_strip__doc__ = "strip($self, chars=None, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the string with leading and trailing whitespace removed.\n" +
	"\n" +
	"If chars is given and not None, remove characters in chars instead."

const unicode_lstrip__doc__ = "lstrip($self, chars=None, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the string with leading whitespace removed.\n" +
	"\n" +
	"If chars is given and not None, remove characters in chars instead."

const unicode_rstrip__doc__ = "rstrip($self, chars=None, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the string with trailing whitespace removed.\n" +
	"\n" +
	"If chars is given and not None, remove characters in chars instead."

const unicode_replace__doc__ = "replace($self, old, new, /, count=-1)\n" +
	"--\n" +
	"\n" +
	"Return a copy with all occurrences of substring old replaced by new.\n" +
	"\n" +
	"  count\n" +
	"    Maximum number of occurrences to replace.\n" +
	"    -1 (the default value) means replace all occurrences.\n" +
	"\n" +
	"If count is given, only the first count occurrences are replaced.\n" +
	"If count is not specified or -1, then all occurrences are replaced."

const unicode_removeprefix__doc__ = "removeprefix($self, prefix, /)\n" +
	"--\n" +
	"\n" +
	"Return a str with the given prefix string removed if present.\n" +
	"\n" +
	"If the string starts with the prefix string, return\n" +
	"string[len(prefix):].  Otherwise, return a copy of the original\n" +
	"string."

const unicode_removesuffix__doc__ = "removesuffix($self, suffix, /)\n" +
	"--\n" +
	"\n" +
	"Return a str with the given suffix string removed if present.\n" +
	"\n" +
	"If the string ends with the suffix string and that suffix is not\n" +
	"empty, return string[:-len(suffix)].  Otherwise, return a copy of\n" +
	"the original string."

const unicode_rfind__doc__ = "rfind($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the highest index in S where substring sub is found, such that sub is contained within S[start:end].\n" +
	"\n" +
	"Optional arguments start and end are interpreted as in slice\n" +
	"notation.  Return -1 on failure."

const unicode_rindex__doc__ = "rindex($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the highest index in S where substring sub is found, such that sub is contained within S[start:end].\n" +
	"\n" +
	"Optional arguments start and end are interpreted as in slice\n" +
	"notation.  Raises ValueError when the substring is not found."

const unicode_rjust__doc__ = "rjust($self, width, fillchar=' ', /)\n" +
	"--\n" +
	"\n" +
	"Return a right-justified string of length width.\n" +
	"\n" +
	"Padding is done using the specified fill character (default is\n" +
	"a space)."

const unicode_split__doc__ = "split($self, /, sep=None, maxsplit=-1)\n" +
	"--\n" +
	"\n" +
	"Return a list of the substrings in the string, using sep as the separator string.\n" +
	"\n" +
	"  sep\n" +
	"    The separator used to split the string.\n" +
	"\n" +
	"    When set to None (the default value), will split on any\n" +
	"    whitespace character (including \\n \\r \\t \\f and spaces) and\n" +
	"    will discard empty strings from the result.\n" +
	"  maxsplit\n" +
	"    Maximum number of splits.\n" +
	"    -1 (the default value) means no limit.\n" +
	"\n" +
	"Splitting starts at the front of the string and works to the end.\n" +
	"\n" +
	"Note, str.split() is mainly useful for data that has been\n" +
	"intentionally delimited.  With natural text that includes\n" +
	"punctuation, consider using the regular expression module."

const unicode_partition__doc__ = "partition($self, sep, /)\n" +
	"--\n" +
	"\n" +
	"Partition the string into three parts using the given separator.\n" +
	"\n" +
	"This will search for the separator in the string.  If the separator\n" +
	"is found, returns a 3-tuple containing the part before the\n" +
	"separator, the separator itself, and the part after it.\n" +
	"\n" +
	"If the separator is not found, returns a 3-tuple containing\n" +
	"the original string and two empty strings."

const unicode_rpartition__doc__ = "rpartition($self, sep, /)\n" +
	"--\n" +
	"\n" +
	"Partition the string into three parts using the given separator.\n" +
	"\n" +
	"This will search for the separator in the string, starting at the\n" +
	"end.  If the separator is found, returns a 3-tuple containing the\n" +
	"part before the separator, the separator itself, and the part after\n" +
	"it.\n" +
	"\n" +
	"If the separator is not found, returns a 3-tuple containing two\n" +
	"empty strings and the original string."

const unicode_rsplit__doc__ = "rsplit($self, /, sep=None, maxsplit=-1)\n" +
	"--\n" +
	"\n" +
	"Return a list of the substrings in the string, using sep as the separator string.\n" +
	"\n" +
	"  sep\n" +
	"    The separator used to split the string.\n" +
	"\n" +
	"    When set to None (the default value), will split on any\n" +
	"    whitespace character (including \\n \\r \\t \\f and spaces) and\n" +
	"    will discard empty strings from the result.\n" +
	"  maxsplit\n" +
	"    Maximum number of splits.\n" +
	"    -1 (the default value) means no limit.\n" +
	"\n" +
	"Splitting starts at the end of the string and works to the front."

const unicode_splitlines__doc__ = "splitlines($self, /, keepends=False)\n" +
	"--\n" +
	"\n" +
	"Return a list of the lines in the string, breaking at line boundaries.\n" +
	"\n" +
	"Line breaks are not included in the resulting list unless keepends\n" +
	"is given and true."

const unicode_swapcase__doc__ = "swapcase($self, /)\n" +
	"--\n" +
	"\n" +
	"Convert uppercase characters to lowercase and lowercase characters to uppercase."

const unicode_maketrans__doc__ = "maketrans(x, y=<unrepresentable>, z=<unrepresentable>, /)\n" +
	"--\n" +
	"\n" +
	"Return a translation table usable for str.translate().\n" +
	"\n" +
	"If there is only one argument, it must be a dictionary mapping\n" +
	"Unicode ordinals (integers) or characters to Unicode ordinals,\n" +
	"strings or None.  Character keys will be then converted to ordinals.\n" +
	"If there are two arguments, they must be strings of equal length,\n" +
	"and in the resulting dictionary, each character in x will be mapped\n" +
	"to the character at the same position in y.  If there is a third\n" +
	"argument, it must be a string, whose characters will be mapped to\n" +
	"None in the result."

const unicode_translate__doc__ = "translate($self, table, /)\n" +
	"--\n" +
	"\n" +
	"Replace each character in the string using the given translation table.\n" +
	"\n" +
	"  table\n" +
	"    Translation table, which must be a mapping of Unicode ordinals\n" +
	"    to Unicode ordinals, strings, or None.\n" +
	"\n" +
	"The table must implement lookup/indexing via __getitem__, for\n" +
	"instance a dictionary or list.  If this operation raises\n" +
	"LookupError, the character is left untouched.  Characters mapped to\n" +
	"None are deleted."

const unicode_upper__doc__ = "upper($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the string converted to uppercase."

const unicode_zfill__doc__ = "zfill($self, width, /)\n" +
	"--\n" +
	"\n" +
	"Pad a numeric string with zeros on the left, to fill a field of the given width.\n" +
	"\n" +
	"The string is never truncated."

const unicode_startswith__doc__ = "startswith($self, prefix[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return True if the string starts with the specified prefix, False otherwise.\n" +
	"\n" +
	"  prefix\n" +
	"    A string or a tuple of strings to try.\n" +
	"  start\n" +
	"    Optional start position. Default: start of the string.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the string."

const unicode_endswith__doc__ = "endswith($self, suffix[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return True if the string ends with the specified suffix, False otherwise.\n" +
	"\n" +
	"  suffix\n" +
	"    A string or a tuple of strings to try.\n" +
	"  start\n" +
	"    Optional start position. Default: start of the string.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the string."

const unicode___format____doc__ = "__format__($self, format_spec, /)\n" +
	"--\n" +
	"\n" +
	"Return a formatted version of the string as described by format_spec."

const unicode_sizeof__doc__ = "__sizeof__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the size of the string in memory, in bytes."

const format__doc__ = "format($self, /, *args, **kwargs)\n" +
	"--\n" +
	"\n" +
	"Return a formatted version of the string, using substitutions from args and kwargs.\n" +
	"The substitutions are identified by braces ('{' and '}')."

const format_map__doc__ = "format_map($self, mapping, /)\n" +
	"--\n" +
	"\n" +
	"Return a formatted version of the string, using substitutions from mapping.\n" +
	"The substitutions are identified by braces ('{' and '}')."

const unicode_doc = "str(object='') -> str\n" +
	"str(bytes_or_buffer[, encoding[, errors]]) -> str\n" +
	"\n" +
	"Create a new string object from the given object. If encoding or\n" +
	"errors is specified, then the object must expose a data buffer\n" +
	"that will be decoded using the given encoding and error handler.\n" +
	"Otherwise, returns the result of object.__str__() (if defined)\n" +
	"or repr(object).\n" +
	"encoding defaults to 'utf-8'.\n" +
	"errors defaults to 'strict'."

// search_longest_common_leading_whitespace returns the length of the
// longest leading whitespace (spaces and tabs) that all lines of src with a
// character other than whitespace have in common, and stores where it
// starts in *output when the length is not 0.
func search_longest_common_leading_whitespace(src string, output *int) int {
	// [_start, _start + _len)
	// describes the current longest common leading whitespace
	_start := -1
	_len := 0

	end := len(src)
	for iter := 0; iter < end; iter++ {
		line_start := iter
		leading_whitespace_end := -1

		// scan the whole line
		for iter < end && src[iter] != '\n' {
			if leading_whitespace_end < 0 && src[iter] != ' ' && src[iter] != '\t' {
				/* `iter` points to the first non-whitespace character
				   in this line */
				if iter == line_start {
					// some line has no indent, fast exit!
					return 0
				}
				leading_whitespace_end = iter
			}
			iter++
		}

		// if this line has all white space, skip it
		if leading_whitespace_end < 0 {
			continue
		}

		if _start < 0 {
			// update the first leading whitespace
			_start = line_start
			_len = leading_whitespace_end - line_start
		} else {
			/* We then compare with the current longest leading whitespace.

			   [line_start, leading_whitespace_end) is the leading
			   whitespace of this line,

			   [_start, _start + _len) is the leading whitespace of the
			   current longest leading whitespace. */
			new_len := 0
			_iter, line_iter := _start, line_start

			for _iter < _start+_len && line_iter < leading_whitespace_end &&
				src[_iter] == src[line_iter] {
				_iter++
				line_iter++
				new_len++
			}

			_len = new_len
			if _len == 0 {
				// No common things now, fast exit!
				return 0
			}
		}
	}

	if _len > 0 {
		*output = _start
	}
	return _len
}

// _PyUnicode_Dedent dedents a string. Behaviour is expected to be an exact
// match of `textwrap.dedent`. It returns NULL with an exception set on
// error.
func _PyUnicode_Dedent(ts *ThreadState, unicode Value) Value {
	src, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(unicode))
	if !ok {
		return NULL
	}
	src_len := len(src)
	if src_len == 0 {
		return unicode
	}

	end := src_len

	// [whitespace_start, whitespace_start + whitespace_len)
	// describes the current longest common leading whitespace
	whitespace_start := -1
	whitespace_len := search_longest_common_leading_whitespace(src, &whitespace_start)

	if whitespace_len == 0 {
		return unicode
	}

	// now we should trigger a dedent
	dest := make([]byte, 0, src_len)

	for iter := 0; iter < end; iter++ {
		line_start := iter
		in_leading_space := true

		// iterate over a line to find the end of a line
		for iter < end && src[iter] != '\n' {
			if in_leading_space && src[iter] != ' ' && src[iter] != '\t' {
				in_leading_space = false
			}
			iter++
		}

		// invariant: *iter == '\n' or iter == end
		append_newline := iter < end

		// if this line has all white space, write '\n' and continue
		if in_leading_space && append_newline {
			dest = append(dest, '\n')
			continue
		}

		/* copy [new_line_start + whitespace_len, iter) to buffer, then
		   conditionally append '\n' */

		new_line_len := iter - line_start - whitespace_len
		// orochi: a last line of whitespace shorter than whitespace_len
		// with no newline after it makes this negative, where C's memcpy
		// would copy (size_t)new_line_len bytes; -c's command, the one
		// caller, always ends with a newline. Nothing is copied here.
		if new_line_len > 0 {
			dest = append(dest, src[line_start+whitespace_len:iter]...)
		}

		if append_newline {
			dest = append(dest, '\n')
		}
	}

	return PyUnicode_FromString(string(dest))
}
