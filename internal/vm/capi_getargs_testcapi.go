//go:build testcapi

// Translates Modules/_testcapi/getargs.c of CPython 3.15.3: the tests of
// Python/getargs.c and Python/modsupport.c, the APIs that parse and build
// arguments.
//
// orochi: how this differs from CPython:
//   - A pointer to parse into has the Go type of its unit (getargs.go), so
//     parse_tuple_and_keywords, whose format is an argument, makes the
//     pointers by its units (testcapi_buffers). As C's zeroed buffers are,
//     the encoding of es and et is "".
//   - es# and et# do not copy into a buffer of the caller's: with one,
//     getargs_es_hash and getargs_et_hash make C's check of its size and
//     copy the string (testcapi_encoded_hash).

package vm

import "strings"

// testcapi_buffers returns the pointers that a parse of format stores
// through.
func testcapi_buffers(format string) []any {
	var ptrs []any
	if i := strings.IndexAny(format, ":;"); i >= 0 {
		format = format[:i]
	}
	next := func(i int) byte { return formatAt(format, i+1) }
	for i := 0; i < len(format); i++ {
		switch c := format[i]; c {
		case 'b', 'B', 'c':
			ptrs = append(ptrs, new(uint8))
		case 'h':
			ptrs = append(ptrs, new(int16))
		case 'H':
			ptrs = append(ptrs, new(uint16))
		case 'i', 'n', 'p', 'C':
			ptrs = append(ptrs, new(int))
		case 'I':
			ptrs = append(ptrs, new(uint32))
		case 'l', 'L':
			ptrs = append(ptrs, new(int64))
		case 'k', 'K':
			ptrs = append(ptrs, new(uint64))
		case 'f':
			ptrs = append(ptrs, new(float32))
		case 'd':
			ptrs = append(ptrs, new(float64))
		case 'D':
			ptrs = append(ptrs, new(Py_complex))
		case 'O', 'S', 'U', 'Y':
			ptrs = append(ptrs, new(Value))
		case 'e':
			i++ // s or t
			ptrs = append(ptrs, cstr(""), new(string))
			if next(i) == '#' {
				i++
				ptrs = append(ptrs, new(int))
			}
		case 's', 'y', 'z', 'w':
			switch {
			case next(i) == '*':
				i++
				ptrs = append(ptrs, new(Py_buffer))
				continue
			case c == 'z':
				ptrs = append(ptrs, new(cstring))
			default:
				ptrs = append(ptrs, new(string))
			}
			if next(i) == '#' {
				i++
				ptrs = append(ptrs, new(int))
			}
		}
	}
	return ptrs
}

func testcapi_parse_tuple_and_keywords(ts *ThreadState, self Value, args *TupleObject) Value {
	var sub_args, sub_kwargs, sub_keywords Value
	var sub_format string
	const MAX_PARAMS = 8

	if !PyArg_ParseTuple(ts, args, "OOsO:parse_tuple_and_keywords",
		&sub_args, &sub_kwargs, &sub_format, &sub_keywords) {
		return NULL
	}

	if !(PyList_CheckExact(sub_keywords) ||
		PyTuple_CheckExact(sub_keywords)) {
		PyErr_SetString(ts, PyExc_ValueError,
			"parse_tuple_and_keywords: "+
				"sub_keywords must be either list or tuple")
		return NULL
	}

	keywords := []string{}
	items := PySequence_Fast_ITEMS(sub_keywords)
	if len(items) > MAX_PARAMS {
		PyErr_SetString(ts, PyExc_ValueError,
			"parse_tuple_and_keywords: too many keywords in sub_keywords")
		return NULL
	}

	for _, o := range items {
		var keyword string
		if PyUnicode_Check(o) {
			var ok bool
			keyword, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(o))
			if !ok {
				return NULL
			}
		} else if PyBytes_Check(o) {
			keyword, _ = PyBytes_AsString(ts, o)
		} else {
			PyErr_SetString(ts, PyExc_ValueError,
				"parse_tuple_and_keywords: "+
					"keywords must be str or bytes")
			return NULL
		}
		keywords = append(keywords, testcapi_strz(keyword))
	}

	// orochi: the checks of PyArg_ParseTupleAndKeywords that the Go types of
	// its arguments make
	if !PyTuple_Check(sub_args) || !PyDict_Check(sub_kwargs) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	buffers := testcapi_buffers(sub_format)
	result := PyArg_ParseTupleAndKeywords(ts, asTuple(sub_args), asDict(sub_kwargs),
		sub_format, keywords, buffers...)

	if !result {
		return NULL
	}
	var objects []Value
	for _, buffer := range buffers {
		obj, ok := buffer.(*Value)
		if !ok { // not objects only
			return Py_None
		}
		arg := *obj
		if arg.IsNULL() {
			arg = Py_None
		}
		objects = append(objects, arg)
	}
	return PyTuple_Pack(objects...)
}

func testcapi_get_args(ts *ThreadState, self Value, args *TupleObject) Value {
	return args.value()
}

func testcapi_get_kwargs(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	if kwargs == nil {
		return Py_None
	}
	return kwargs.value()
}

// testcapi_star returns the bytes of buffer, whose first and last bytes it
// changes, and releases it.
func testcapi_star(ts *ThreadState, buffer *Py_buffer) Value {
	if 2 <= buffer.Len {
		buffer.Buf[0] = '['
		buffer.Buf[buffer.Len-1] = ']'
	}

	result := PyBytes_FromStringAndSize(string(buffer.Buf[:buffer.Len]))
	PyBuffer_Release(ts, buffer)
	return result
}

func testcapi_getargs_w_star(ts *ThreadState, self Value, args *TupleObject) Value {
	var buffer Py_buffer

	if !PyArg_ParseTuple(ts, args, "w*:getargs_w_star", &buffer) {
		return NULL
	}
	return testcapi_star(ts, &buffer)
}

func testcapi_getargs_w_star_opt(ts *ThreadState, self Value, args *TupleObject) Value {
	var buffer, buf2 Py_buffer
	number := 1

	if !PyArg_ParseTuple(ts, args, "w*|w*i:getargs_w_star",
		&buffer, &buf2, &number) {
		return NULL
	}
	return testcapi_star(ts, &buffer)
}

/* Test the old w and w# codes that no longer work */
func testcapi_test_w_code_invalid(ts *ThreadState, self Value) Value {
	keywords := []string{"a", "b", "c", "d"}
	formats_3 := []string{"O|w#$O",
		"O|w$O",
		"O|w#O",
		"O|wO"}
	formats_4 := []string{"O|w#O$O",
		"O|wO$O",
		"O|Ow#O",
		"O|OwO",
		"O|Ow#$O",
		"O|Ow$O"}

	args := asTuple(PyTuple_Pack(Py_None))
	kwargs := PyDict_New()
	if PyDict_SetItemString(ts, kwargs, "c", Py_None) != 0 {
		return NULL
	}

	check := func(format string) bool {
		if PyArg_ParseTupleAndKeywords(ts, args, asDict(kwargs), format,
			keywords,
			testcapi_buffers(format)...) {
			PyErr_Format(ts, PyExc_AssertionError,
				"test_w_code_invalid_suffix: %s",
				format)
			return false
		}
		if !PyErr_ExceptionMatches(ts, PyExc_SystemError) {
			return false
		}
		PyErr_Clear(ts)
		return true
	}
	for _, format := range formats_3 {
		if !check(format) {
			return NULL
		}
	}

	if PyDict_DelItemString(ts, kwargs, "c") != 0 ||
		PyDict_SetItemString(ts, kwargs, "d", Py_None) != 0 {
		return NULL
	}

	for _, format := range formats_4 {
		if !check(format) {
			return NULL
		}
	}

	return Py_None
}

func testcapi_getargs_empty(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	/* Test that formats can begin with '|'. See issue #4720. */
	var result bool
	if kwargs != nil && PyDict_GET_SIZE(kwargs) > 0 {
		result = PyArg_ParseTupleAndKeywords(ts, args, kwargs, "|:getargs_empty",
			[]string{})
	} else {
		result = PyArg_ParseTuple(ts, args, "|:getargs_empty")
	}
	if !result {
		return NULL
	}
	return PyLong_FromLong(1)
}

/* Test tuple argument processing */
func testcapi_getargs_tuple(ts *ThreadState, self Value, args *TupleObject) Value {
	var a, b, c int
	if !PyArg_ParseTuple(ts, args, "i(ii)", &a, &b, &c) {
		return NULL
	}
	return Py_BuildValue(ts, "iii", a, b, c)
}

/* test PyArg_ParseTupleAndKeywords */
func testcapi_getargs_keywords(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	keywords := []string{"arg1", "arg2", "arg3", "arg4", "arg5"}
	fmt := "(ii)i|(i(ii))(iii)i"
	int_args := [10]int{-1, -1, -1, -1, -1, -1, -1, -1, -1, -1}

	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, fmt, keywords,
		&int_args[0], &int_args[1], &int_args[2], &int_args[3], &int_args[4],
		&int_args[5], &int_args[6], &int_args[7], &int_args[8], &int_args[9]) {
		return NULL
	}
	return Py_BuildValue(ts, "iiiiiiiiii",
		int_args[0], int_args[1], int_args[2], int_args[3], int_args[4],
		int_args[5], int_args[6], int_args[7], int_args[8], int_args[9])
}

/* test PyArg_ParseTupleAndKeywords keyword-only arguments */
func testcapi_getargs_keyword_only(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	keywords := []string{"required", "optional", "keyword_only"}
	required := -1
	optional := -1
	keyword_only := -1

	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, "i|i$i", keywords,
		&required, &optional, &keyword_only) {
		return NULL
	}
	return Py_BuildValue(ts, "iii", required, optional, keyword_only)
}

/* test PyArg_ParseTupleAndKeywords positional-only arguments */
func testcapi_getargs_positional_only_and_keywords(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	keywords := []string{"", "", "keyword"}
	required := -1
	optional := -1
	keyword := -1

	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, "i|ii", keywords,
		&required, &optional, &keyword) {
		return NULL
	}
	return Py_BuildValue(ts, "iii", required, optional, keyword)
}

/* Functions to call PyArg_ParseTuple with integer format codes,
   and return the result.
*/

// testcapi_getargs returns the function getargs_<unit>, which parses its
// argument with unit and returns what build makes of the value.
func testcapi_getargs[T any](unit string, build func(value T) Value) PyMethodDef {
	return PyMethodDef{MlName: "getargs_" + unit, MlFlags: METH_VARARGS,
		MlMeth: methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value {
			var value T
			if !PyArg_ParseTuple(ts, args, unit, &value) {
				return NULL
			}
			return build(value)
		})}
}

// testcapi_getargs_star returns the function getargs_<c>_star.
func testcapi_getargs_star(c string) PyMethodDef {
	return PyMethodDef{MlName: "getargs_" + c + "_star", MlFlags: METH_VARARGS,
		MlMeth: methVarargs(func(ts *ThreadState, self Value, args *TupleObject) Value {
			var buffer Py_buffer
			if !PyArg_ParseTuple(ts, args, c+"*", &buffer) {
				return NULL
			}
			var bytes Value
			if c == "z" && buffer.Buf == nil && buffer.Obj.IsNULL() {
				bytes = Py_None
			} else {
				bytes = PyBytes_FromStringAndSize(string(buffer.Buf[:buffer.Len]))
			}
			PyBuffer_Release(ts, &buffer)
			return bytes
		})}
}

func testcapi_getargs_s_hash(ts *ThreadState, self Value, args *TupleObject) Value {
	var str string
	var size int
	if !PyArg_ParseTuple(ts, args, "s#", &str, &size) {
		return NULL
	}
	return PyBytes_FromStringAndSize(str[:size])
}

func testcapi_getargs_y_hash(ts *ThreadState, self Value, args *TupleObject) Value {
	var str string
	var size int
	if !PyArg_ParseTuple(ts, args, "y#", &str, &size) {
		return NULL
	}
	return PyBytes_FromStringAndSize(str[:size])
}

func testcapi_getargs_z_hash(ts *ThreadState, self Value, args *TupleObject) Value {
	var str cstring
	var size int
	if !PyArg_ParseTuple(ts, args, "z#", &str, &size) {
		return NULL
	}
	if !str.isNULL() {
		return PyBytes_FromStringAndSize(str.s[:size])
	}
	return Py_None
}

// testcapi_encoded returns getargs_es or getargs_et, by the unit.
func testcapi_encoded(unit string) methVarargs {
	return func(ts *ThreadState, self Value, args *TupleObject) Value {
		var arg Value
		var encoding cstring
		var str string

		if !testcapi_encoding_args(ts, args, "O|s", &arg, &encoding) {
			return NULL
		}
		if !PyArg_Parse(ts, arg, unit, encoding, &str) {
			return NULL
		}
		return PyBytes_FromString(str)
	}
}

// testcapi_encoding_args parses args with format, "O|s" or "O|sY".
// encoding, a const char * that is NULL without the argument, is set only
// with it.
func testcapi_encoding_args(ts *ThreadState, args *TupleObject, format string, arg *Value, encoding *cstring, rest ...any) bool {
	var s string
	if !PyArg_ParseTuple(ts, args, format, append([]any{arg, &s}, rest...)...) {
		return false
	}
	if PyTuple_GET_SIZE(args) > 1 {
		*encoding = cstr(s)
	}
	return true
}

// testcapi_encoded_hash returns getargs_es_hash or getargs_et_hash, by the
// unit.
func testcapi_encoded_hash(unit string) methVarargs {
	return func(ts *ThreadState, self Value, args *TupleObject) Value {
		var arg, buffer Value
		var encoding cstring
		var str string
		var size int

		if !testcapi_encoding_args(ts, args, "O|sY", &arg, &encoding, &buffer) {
			return NULL
		}
		if !PyArg_Parse(ts, arg, unit, encoding, &str, &size) {
			return NULL
		}
		if !buffer.IsNULL() {
			memory := PyByteArray_AS_STRING(buffer)
			if size+1 > len(memory) {
				PyErr_Format(ts, PyExc_ValueError,
					"encoded string too long "+
						"(%zd, maximum length %zd)",
					size, len(memory)-1)
				return NULL
			}
			copy(memory, str[:size])
			memory[size] = 0
		}
		return PyBytes_FromStringAndSize(str[:size])
	}
}

func testcapi_gh_99240_clear_args(ts *ThreadState, self Value, args *TupleObject) Value {
	var a, b string

	if !PyArg_ParseTuple(ts, args, "eses", cstr("idna"), &a, cstr("idna"), &b) {
		if a != "" || b != "" {
			PyErr_Clear(ts)
			PyErr_SetString(ts, PyExc_AssertionError, "Arguments are not cleared.")
		}
		return NULL
	}
	return Py_None
}

func testcapi_getargs_methods() []PyMethodDef {
	varargs := func(name string, fn methVarargs) PyMethodDef {
		return PyMethodDef{MlName: name, MlMeth: fn, MlFlags: METH_VARARGS}
	}
	keywords := func(name string, fn methVarargsKw) PyMethodDef {
		return PyMethodDef{MlName: name, MlMeth: fn, MlFlags: METH_VARARGS | METH_KEYWORDS}
	}
	object := func(value Value) Value { return value }
	from_int := func(value int) Value { return PyLong_FromLong(int64(value)) }
	from_uchar := func(value uint8) Value { return PyLong_FromUnsignedLong(uint64(value)) }
	return []PyMethodDef{
		varargs("get_args", testcapi_get_args),
		keywords("get_kwargs", testcapi_get_kwargs),
		testcapi_getargs("B", from_uchar),
		testcapi_getargs("C", from_int),
		testcapi_getargs("D", PyComplex_FromCComplex),
		testcapi_getargs("H", func(value uint16) Value { return PyLong_FromUnsignedLong(uint64(value)) }),
		testcapi_getargs("I", func(value uint32) Value { return PyLong_FromUnsignedLong(uint64(value)) }),
		testcapi_getargs("K", func(value uint64) Value { return PyLong_FromUnsignedLongLong(value) }),
		testcapi_getargs("L", func(value int64) Value { return PyLong_FromLong(value) }),
		testcapi_getargs("S", object),
		testcapi_getargs("U", object),
		testcapi_getargs("Y", object),
		testcapi_getargs("b", from_uchar),
		testcapi_getargs("c", from_uchar),
		testcapi_getargs("d", func(value float64) Value { return PyFloat_FromDouble(value) }),
		varargs("getargs_es", testcapi_encoded("es")),
		varargs("getargs_es_hash", testcapi_encoded_hash("es#")),
		varargs("getargs_et", testcapi_encoded("et")),
		varargs("getargs_et_hash", testcapi_encoded_hash("et#")),
		testcapi_getargs("f", func(value float32) Value { return PyFloat_FromDouble(float64(value)) }),
		testcapi_getargs("h", func(value int16) Value { return PyLong_FromLong(int64(value)) }),
		testcapi_getargs("i", from_int),
		testcapi_getargs("k", func(value uint64) Value { return PyLong_FromUnsignedLong(value) }),
		keywords("getargs_keyword_only", testcapi_getargs_keyword_only),
		keywords("getargs_keywords", testcapi_getargs_keywords),
		testcapi_getargs("l", func(value int64) Value { return PyLong_FromLong(value) }),
		testcapi_getargs("n", from_int),
		testcapi_getargs("p", from_int),
		keywords("getargs_positional_only_and_keywords", testcapi_getargs_positional_only_and_keywords),
		testcapi_getargs("s", func(value string) Value { return PyBytes_FromString(value) }),
		varargs("getargs_s_hash", testcapi_getargs_s_hash),
		testcapi_getargs_star("s"),
		varargs("getargs_tuple", testcapi_getargs_tuple),
		varargs("getargs_w_star", testcapi_getargs_w_star),
		varargs("getargs_w_star_opt", testcapi_getargs_w_star_opt),
		keywords("getargs_empty", testcapi_getargs_empty),
		testcapi_getargs("y", func(value string) Value { return PyBytes_FromString(value) }),
		varargs("getargs_y_hash", testcapi_getargs_y_hash),
		testcapi_getargs_star("y"),
		testcapi_getargs("z", func(value cstring) Value {
			if !value.isNULL() {
				return PyBytes_FromString(value.s)
			}
			return Py_None
		}),
		varargs("getargs_z_hash", testcapi_getargs_z_hash),
		testcapi_getargs_star("z"),
		varargs("parse_tuple_and_keywords", testcapi_parse_tuple_and_keywords),
		varargs("gh_99240_clear_args", testcapi_gh_99240_clear_args),
		{MlName: "test_w_code_invalid", MlMeth: methNoargs(testcapi_test_w_code_invalid), MlFlags: METH_NOARGS},
	}
}

func init() {
	testcapi_module.add(testcapi_getargs_methods(), nil)
}
