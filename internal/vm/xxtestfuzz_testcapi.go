//go:build testcapi

// Translates Modules/_xxtestfuzz/_xxtestfuzz.c and
// Modules/_xxtestfuzz/fuzzer.c of CPython 3.15.3: the module _xxtestfuzz,
// whose function run(data) gives data to every fuzz test.
//
// orochi: how this differs from CPython:
//   - A function that C declares static has the prefix testfuzz_.
//   - data and size are a Go string, and a C string that ends at the first
//     null byte is the part before it.
//   - PyErr_Print() and abort() are testfuzz_abort.
//   - Left out: LLVMFuzzerInitialize and __lsan_is_turned_off, which only
//     libFuzzer and the leak sanitizer call, and the _Py_FUZZ_ONE build
//     with a single test.

package vm

import "strings"

func testfuzz_run(ts *ThreadState, self Value, args *TupleObject) Value {
	var buf string
	var size int
	if !PyArg_ParseTuple(ts, args, "s#", &buf, &size) {
		return NULL
	}
	rv := LLVMFuzzerTestOneInput(ts, buf)
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	if rv != 0 {
		// Nonzero return codes are reserved for future use.
		PyErr_Format(ts,
			PyExc_RuntimeError, "Nonzero return code from fuzzer: %d", rv)
		return NULL
	}
	return Py_None
}

var testfuzz_module_methods = []PyMethodDef{
	{MlName: "run", MlMeth: methVarargs(testfuzz_run), MlFlags: METH_VARARGS, MlDoc: ""},
}

var _fuzzmodule = PyModuleDef{
	MName:    "_fuzz",
	MMethods: testfuzz_module_methods,
	moduleDefTestcapi: moduleDefTestcapi{MSlotsAny: []PyModuleDef_SlotAny{
		{Py_mod_abi, PyABIInfo_DEFAULT()},
		{Py_mod_gil, Py_MOD_GIL_NOT_USED},
	}},
}

func PyInit__xxtestfuzz(ts *ThreadState) Value {
	return PyModuleDef_Init(ts, &_fuzzmodule)
}

func init() {
	testcapiLibrary("_xxtestfuzz", map[string]any{
		"PyInit__xxtestfuzz": PyInit__xxtestfuzz,
	})
}

/* A fuzz test for CPython.

The only exposed function is LLVMFuzzerTestOneInput, which is called by
fuzzers and by the _fuzz module for smoke tests. */

// testfuzz_abort is C's PyErr_Print() and abort().
func testfuzz_abort(ts *ThreadState) {
	PyErr_Print(ts)
	panic("orochi: _xxtestfuzz: abort")
}

/*  Fuzz PyFloat_FromString as a proxy for float(str). */
func testfuzz_fuzz_builtin_float(ts *ThreadState, data string) int {
	s := PyBytes_FromStringAndSize(data)
	PyFloat_FromString(ts, s)
	if PyErr_Occurred(ts) != nil && PyErr_ExceptionMatches(ts, PyExc_ValueError) {
		PyErr_Clear(ts)
	}
	return 0
}

const testfuzz_MAX_INT_TEST_SIZE = 0x10000

/* Fuzz PyLong_FromUnicodeObject as a proxy for int(str). */
func testfuzz_fuzz_builtin_int(ts *ThreadState, data string) int {
	/* Ignore test cases with very long ints to avoid timeouts
	   int("9" * 1000000) is not a very interesting test caase */
	if len(data) < 1 || len(data) > testfuzz_MAX_INT_TEST_SIZE {
		return 0
	}
	// Use the first byte to pick a base
	base := int(data[0]) % 37
	if base == 1 {
		// 1 is the only number between 0 and 36 that is not a valid base.
		base = 0
	}

	data = data[1:]

	s := PyUnicode_DecodeUTF8(ts, data, cstring{}) // PyUnicode_FromStringAndSize
	if s.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_UnicodeDecodeError) {
			PyErr_Clear(ts)
		}
		return 0
	}
	l := PyLong_FromUnicodeObject(ts, s, base)
	if l.IsNULL() && PyErr_ExceptionMatches(ts, PyExc_ValueError) {
		PyErr_Clear(ts)
	}
	PyErr_Clear(ts)
	return 0
}

/* Fuzz PyUnicode_FromStringAndSize as a proxy for unicode(str). */
func testfuzz_fuzz_builtin_unicode(ts *ThreadState, data string) int {
	s := PyUnicode_DecodeUTF8(ts, data, cstring{}) // PyUnicode_FromStringAndSize
	if s.IsNULL() && PyErr_ExceptionMatches(ts, PyExc_UnicodeDecodeError) {
		PyErr_Clear(ts)
	}
	return 0
}

var (
	testfuzz_struct_unpack_method Value
	testfuzz_struct_error         Value
)

/* Called by LLVMFuzzerTestOneInput for initialization */
func testfuzz_init_struct_unpack(ts *ThreadState) bool {
	/* Import struct.unpack */
	struct_module := PyImport_ImportModule(ts, "struct")
	if struct_module.IsNULL() {
		return false
	}
	testfuzz_struct_error = PyObject_GetAttrString(ts, struct_module, "error")
	if testfuzz_struct_error.IsNULL() {
		return false
	}
	testfuzz_struct_unpack_method = PyObject_GetAttrString(ts, struct_module, "unpack")
	return !testfuzz_struct_unpack_method.IsNULL()
}

/* Fuzz struct.unpack(x, y) */
func testfuzz_fuzz_struct_unpack(ts *ThreadState, data string) int {
	/* Everything up to the first null byte is considered the
	   format. Everything after is the buffer */
	first_null := strings.IndexByte(data, 0)
	if first_null < 0 {
		return 0
	}

	pattern := PyBytes_FromStringAndSize(data[:first_null])
	buffer := PyBytes_FromStringAndSize(data[first_null+1:])

	unpacked := PyObject_CallFunctionObjArgs(ts,
		testfuzz_struct_unpack_method, pattern, buffer)
	/* Ignore any overflow errors, these are easily triggered accidentally */
	if unpacked.IsNULL() && PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
		PyErr_Clear(ts)
	}
	/* The pascal format string will throw a negative size when passing 0
	   like: struct.unpack('0p', b'') */
	if unpacked.IsNULL() && PyErr_ExceptionMatches(ts, PyExc_SystemError) {
		PyErr_Clear(ts)
	}
	/* Ignore any ValueError, these are triggered by non-ASCII format. */
	if unpacked.IsNULL() && PyErr_ExceptionMatches(ts, PyExc_ValueError) {
		PyErr_Clear(ts)
	}
	/* Ignore any struct.error exceptions, these can be caused by invalid
	   formats or incomplete buffers both of which are common. */
	if unpacked.IsNULL() && PyErr_ExceptionMatches(ts, asType(testfuzz_struct_error)) {
		PyErr_Clear(ts)
	}
	return 0
}

const testfuzz_MAX_JSON_TEST_SIZE = 0x100000

var testfuzz_json_loads_method Value

/* Called by LLVMFuzzerTestOneInput for initialization */
func testfuzz_init_json_loads(ts *ThreadState) bool {
	/* Import json.loads */
	json_module := PyImport_ImportModule(ts, "json")
	if json_module.IsNULL() {
		return false
	}
	testfuzz_json_loads_method = PyObject_GetAttrString(ts, json_module, "loads")
	return !testfuzz_json_loads_method.IsNULL()
}

/* Fuzz json.loads(x) */
func testfuzz_fuzz_json_loads(ts *ThreadState, data string) int {
	/* Since python supports arbitrarily large ints in JSON,
	   long inputs can lead to timeouts on boring inputs like
	   `json.loads("9" * 100000)` */
	if len(data) > testfuzz_MAX_JSON_TEST_SIZE {
		return 0
	}
	input_bytes := PyBytes_FromStringAndSize(data)
	parsed := PyObject_CallOneArg(ts, testfuzz_json_loads_method, input_bytes)
	if parsed.IsNULL() {
		/* Ignore ValueError as the fuzzer will more than likely
		   generate some invalid json and values */
		if PyErr_ExceptionMatches(ts, PyExc_ValueError) ||
			/* Ignore RecursionError as the fuzzer generates long sequences of
			   arrays such as `[[[...` */
			PyErr_ExceptionMatches(ts, PyExc_RecursionError) ||
			/* Ignore unicode errors, invalid byte sequences are common */
			PyErr_ExceptionMatches(ts, PyExc_UnicodeDecodeError) {
			PyErr_Clear(ts)
		}
	}
	return 0
}

const testfuzz_MAX_RE_TEST_SIZE = 0x10000

var (
	testfuzz_re_compile_method  Value
	testfuzz_re_error_exception Value
	testfuzz_RE_FLAG_DEBUG      int
)

/* Called by LLVMFuzzerTestOneInput for initialization */
func testfuzz_init_sre_compile(ts *ThreadState) bool {
	/* Import sre_compile.compile and sre.error */
	re_module := PyImport_ImportModule(ts, "re")
	if re_module.IsNULL() {
		return false
	}
	testfuzz_re_compile_method = PyObject_GetAttrString(ts, re_module, "compile")
	if testfuzz_re_compile_method.IsNULL() {
		return false
	}

	testfuzz_re_error_exception = PyObject_GetAttrString(ts, re_module, "error")
	if testfuzz_re_error_exception.IsNULL() {
		return false
	}
	debug_flag := PyObject_GetAttrString(ts, re_module, "DEBUG")
	if debug_flag.IsNULL() {
		return false
	}
	testfuzz_RE_FLAG_DEBUG = int(PyLong_AsLong(ts, debug_flag))
	return true
}

/* Fuzz re.compile(x) */
func testfuzz_fuzz_sre_compile(ts *ThreadState, data string) int {
	/* Ignore really long regex patterns that will timeout the fuzzer */
	if len(data) > testfuzz_MAX_RE_TEST_SIZE {
		return 0
	}
	/* We treat the first 2 bytes of the input as a number for the flags */
	if len(data) < 2 {
		return 0
	}
	flags := uint16(data[0]) | uint16(data[1])<<8
	/* We remove the SRE_FLAG_DEBUG if present. This is because it
	   prints to stdout which greatly decreases fuzzing speed */
	flags &^= uint16(testfuzz_RE_FLAG_DEBUG)

	/* Pull the pattern from the remaining bytes */
	pattern_bytes := PyBytes_FromStringAndSize(data[2:])
	flags_obj := PyLong_FromUnsignedLong(uint64(flags))

	/* compiled = re.compile(data[2:], data[0:2] */
	compiled := PyObject_CallFunctionObjArgs(ts,
		testfuzz_re_compile_method, pattern_bytes, flags_obj)
	/* Ignore ValueError as the fuzzer will more than likely
	   generate some invalid combination of flags */
	if compiled.IsNULL() && PyErr_ExceptionMatches(ts, PyExc_ValueError) {
		PyErr_Clear(ts)
	}
	/* Ignore some common errors thrown by sre_parse:
	   Overflow, Assertion, Recursion and Index */
	if compiled.IsNULL() && (PyErr_ExceptionMatches(ts, PyExc_OverflowError) ||
		PyErr_ExceptionMatches(ts, PyExc_AssertionError) ||
		PyErr_ExceptionMatches(ts, PyExc_RecursionError) ||
		PyErr_ExceptionMatches(ts, PyExc_IndexError)) {
		PyErr_Clear(ts)
	}
	/* Ignore re.error */
	if compiled.IsNULL() && PyErr_ExceptionMatches(ts, asType(testfuzz_re_error_exception)) {
		PyErr_Clear(ts)
	}
	return 0
}

/*
Some random patterns used to test re.match.

	Be careful not to add catostraphically slow regexes here, we want to
	exercise the matching code without causing timeouts.
*/
var testfuzz_regex_patterns = [...]string{
	".", "^", "abc", "abc|def", "^xxx$", "\\b", "()", "[a-zA-Z0-9]",
	"abc+", "[^A-Z]", "[x]", "(?=)", "a{z}", "a+b", "a*?", "a??", "a+?",
	"{}", "a{,}", "{", "}", "^\\(*\\d{3}\\)*( |-)*\\d{3}( |-)*\\d{4}$",
	"(?:a*)*", "a{1,2}?",
}

var testfuzz_compiled_patterns [len(testfuzz_regex_patterns)]Value

/* Called by LLVMFuzzerTestOneInput for initialization */
func testfuzz_init_sre_match(ts *ThreadState) bool {
	re_module := PyImport_ImportModule(ts, "re")
	if re_module.IsNULL() {
		return false
	}

	/* Precompile all the regex patterns on the first run for faster fuzzing */
	for i, pattern := range testfuzz_regex_patterns {
		compiled := PyObject_CallMethodOneArg(ts,
			re_module, PyUnicode_FromString("compile"), PyBytes_FromString(pattern))
		/* Bail if any of the patterns fail to compile */
		if compiled.IsNULL() {
			return false
		}
		testfuzz_compiled_patterns[i] = compiled
	}
	return true
}

/* Fuzz re.match(x) */
func testfuzz_fuzz_sre_match(ts *ThreadState, data string) int {
	if len(data) < 1 || len(data) > testfuzz_MAX_RE_TEST_SIZE {
		return 0
	}
	/* Use the first byte as a uint8_t specifying the index of the
	   regex to use */
	idx := int(data[0]) % len(testfuzz_regex_patterns)

	/* Pull the string to match from the remaining bytes */
	to_match := PyBytes_FromStringAndSize(data[1:])

	pattern := testfuzz_compiled_patterns[idx]
	match_callable := PyObject_GetAttrString(ts, pattern, "match")
	if match_callable.IsNULL() {
		return 0
	}

	PyObject_CallOneArg(ts, match_callable, to_match)
	return 0
}

const testfuzz_MAX_CSV_TEST_SIZE = 0x100000

var (
	testfuzz_csv_module Value
	testfuzz_csv_error  Value
)

/* Called by LLVMFuzzerTestOneInput for initialization */
func testfuzz_init_csv_reader(ts *ThreadState) bool {
	/* Import csv and csv.Error */
	testfuzz_csv_module = PyImport_ImportModule(ts, "csv")
	if testfuzz_csv_module.IsNULL() {
		return false
	}
	testfuzz_csv_error = PyObject_GetAttrString(ts, testfuzz_csv_module, "Error")
	return !testfuzz_csv_error.IsNULL()
}

/* Fuzz csv.reader([x]) */
func testfuzz_fuzz_csv_reader(ts *ThreadState, data string) int {
	if len(data) < 1 || len(data) > testfuzz_MAX_CSV_TEST_SIZE {
		return 0
	}
	/* Ignore non null-terminated strings since _csv can't handle
	   embedded nulls */
	null := strings.IndexByte(data, 0)
	if null < 0 {
		return 0
	}

	s := PyUnicode_DecodeUTF8(ts, data[:null], cstring{}) // PyUnicode_FromString
	/* Ignore exceptions until we have a valid string */
	if s.IsNULL() {
		PyErr_Clear(ts)
		return 0
	}

	/* Split on \n so we can test multiple lines */
	lines := PyObject_CallMethodOneArg(ts, s, PyUnicode_FromString("split"), PyUnicode_FromString("\n"))
	if lines.IsNULL() {
		return 0
	}

	reader := PyObject_CallMethodOneArg(ts, testfuzz_csv_module, PyUnicode_FromString("reader"), lines)
	if !reader.IsNULL() {
		/* Consume all of the reader as an iterator */
		for !PyIter_Next(ts, reader).IsNULL() {
		}
	}

	/* Ignore csv.Error because we're probably going to generate
	   some bad files (embedded new-lines, unterminated quotes etc) */
	if PyErr_ExceptionMatches(ts, asType(testfuzz_csv_error)) {
		PyErr_Clear(ts)
	}
	return 0
}

const testfuzz_MAX_AST_LITERAL_EVAL_TEST_SIZE = 0x100000

var testfuzz_ast_literal_eval_method Value

/* Called by LLVMFuzzerTestOneInput for initialization */
func testfuzz_init_ast_literal_eval(ts *ThreadState) bool {
	ast_module := PyImport_ImportModule(ts, "ast")
	if ast_module.IsNULL() {
		return false
	}
	testfuzz_ast_literal_eval_method = PyObject_GetAttrString(ts, ast_module, "literal_eval")
	return !testfuzz_ast_literal_eval_method.IsNULL()
}

/* Fuzz ast.literal_eval(x) */
func testfuzz_fuzz_ast_literal_eval(ts *ThreadState, data string) int {
	if len(data) > testfuzz_MAX_AST_LITERAL_EVAL_TEST_SIZE {
		return 0
	}
	/* Ignore non null-terminated strings since ast can't handle
	   embedded nulls */
	null := strings.IndexByte(data, 0)
	if null < 0 {
		return 0
	}

	s := PyUnicode_DecodeUTF8(ts, data[:null], cstring{}) // PyUnicode_FromString
	/* Ignore exceptions until we have a valid string */
	if s.IsNULL() {
		PyErr_Clear(ts)
		return 0
	}

	literal := PyObject_CallOneArg(ts, testfuzz_ast_literal_eval_method, s)
	/* Ignore some common errors thrown by ast.literal_eval */
	if literal.IsNULL() && (PyErr_ExceptionMatches(ts, PyExc_ValueError) ||
		PyErr_ExceptionMatches(ts, PyExc_TypeError) ||
		PyErr_ExceptionMatches(ts, PyExc_SyntaxError) ||
		PyErr_ExceptionMatches(ts, PyExc_MemoryError) ||
		PyErr_ExceptionMatches(ts, PyExc_OverflowError) ||
		PyErr_ExceptionMatches(ts, PyExc_RecursionError)) {
		PyErr_Clear(ts)
	}
	return 0
}

const testfuzz_MAX_ELEMENTTREE_PARSEWHOLE_TEST_SIZE = 0x100000

var (
	testfuzz_xmlparser_type Value
	testfuzz_bytesio_type   Value
)

/* Called by LLVMFuzzerTestOneInput for initialization */
func testfuzz_init_elementtree_parsewhole(ts *ThreadState) bool {
	elementtree_module := PyImport_ImportModule(ts, "_elementtree")
	if elementtree_module.IsNULL() {
		return false
	}
	testfuzz_xmlparser_type = PyObject_GetAttrString(ts, elementtree_module, "XMLParser")
	if testfuzz_xmlparser_type.IsNULL() {
		return false
	}

	io_module := PyImport_ImportModule(ts, "io")
	if io_module.IsNULL() {
		return false
	}
	testfuzz_bytesio_type = PyObject_GetAttrString(ts, io_module, "BytesIO")
	return !testfuzz_bytesio_type.IsNULL()
}

/* Fuzz _elementtree.XMLParser._parse_whole(x) */
func testfuzz_fuzz_elementtree_parsewhole(ts *ThreadState, data string) int {
	if len(data) > testfuzz_MAX_ELEMENTTREE_PARSEWHOLE_TEST_SIZE {
		return 0
	}

	input := PyObject_CallOneArg(ts, testfuzz_bytesio_type, PyBytes_FromStringAndSize(data))
	if input.IsNULL() {
		testfuzz_abort(ts)
	}

	xmlparser_instance := PyObject_CallObject(ts, testfuzz_xmlparser_type, NULL)
	if xmlparser_instance.IsNULL() {
		testfuzz_abort(ts)
	}

	result := PyObject_CallMethodOneArg(ts, xmlparser_instance, PyUnicode_FromString("_parse_whole"), input)
	if result.IsNULL() {
		/* Ignore exception here, which can be caused by invalid XML input */
		PyErr_Clear(ts)
	}
	return 0
}

const testfuzz_MAX_PYCOMPILE_TEST_SIZE = 16384

var testfuzz_start_vals = [...]int{Py_eval_input, Py_single_input, Py_file_input}

var testfuzz_optimize_vals = [...]int{-1, 0, 1, 2}

/* Fuzz `PyCompileStringExFlags` using a variety of input parameters.
 * That function is essentially behind the `compile` builtin */
func testfuzz_fuzz_pycompile(ts *ThreadState, data string) int {
	// Ignore overly-large inputs, and account for a NUL terminator
	if len(data) > testfuzz_MAX_PYCOMPILE_TEST_SIZE-1 {
		return 0
	}

	// Need 3 bytes for parameter selection
	if len(data) < 3 {
		return 0
	}

	// Use first byte to determine element of `start_vals` to use
	start := testfuzz_start_vals[int(data[0])%len(testfuzz_start_vals)]

	// Use second byte to determine element of `optimize_vals` to use
	optimize := testfuzz_optimize_vals[int(data[1])%len(testfuzz_optimize_vals)]

	// Use third byte to determine compiler flags to use.
	flags_byte := data[2]
	flags := _PyCompilerFlags_INIT()
	if flags_byte&0x01 != 0 {
		flags.CfFlags |= PyCF_DONT_IMPLY_DEDENT
	}
	if flags_byte&0x02 != 0 {
		flags.CfFlags |= PyCF_ONLY_AST
	}
	if flags_byte&0x04 != 0 {
		flags.CfFlags |= PyCF_IGNORE_COOKIE
	}
	if flags_byte&0x08 != 0 {
		flags.CfFlags |= PyCF_TYPE_COMMENTS
	}
	if flags_byte&0x10 != 0 {
		flags.CfFlags |= PyCF_ALLOW_TOP_LEVEL_AWAIT
	}
	if flags_byte&0x20 != 0 {
		flags.CfFlags |= PyCF_ALLOW_INCOMPLETE_INPUT
	}
	if flags_byte&0x40 != 0 {
		flags.CfFlags |= PyCF_OPTIMIZED_AST
	}

	// Create a NUL-terminated C string from the remaining input
	pycompile_scratch, _, _ := strings.Cut(data[3:], "\x00")

	result := Py_CompileStringExFlags(ts, []byte(pycompile_scratch), "<fuzz input>", start, &flags, optimize)
	if result.IsNULL() {
		/* Compilation failed, most likely from a syntax error. If it was a
		   SystemError we abort. There's no non-bug reason to raise a
		   SystemError. */
		if PyErr_Occurred(ts) != nil && PyErr_ExceptionMatches(ts, PyExc_SystemError) {
			testfuzz_abort(ts)
		}
		PyErr_Clear(ts)
	}
	return 0
}

/* Run fuzzer and abort on failure. */
func testfuzz__run_fuzz(ts *ThreadState, data string, fuzzer func(*ThreadState, string) int) int {
	rv := fuzzer(ts, data)
	if PyErr_Occurred(ts) != nil {
		/* Fuzz tests should handle expected errors for themselves.
		   This is last-ditch check in case they didn't. */
		testfuzz_abort(ts)
	}
	/* Someday the return value might mean something, propagate it. */
	return rv
}

// testfuzz_tests are the fuzz tests in the order in which
// LLVMFuzzerTestOneInput runs them. init is run before the first run of the
// test (C's static *_INITIALIZED variables).
var testfuzz_tests = []struct {
	init        func(*ThreadState) bool
	fuzzer      func(*ThreadState, string) int
	initialized bool
}{
	{fuzzer: testfuzz_fuzz_builtin_float},
	{fuzzer: testfuzz_fuzz_builtin_int},
	{fuzzer: testfuzz_fuzz_builtin_unicode},
	{init: testfuzz_init_struct_unpack, fuzzer: testfuzz_fuzz_struct_unpack},
	{init: testfuzz_init_json_loads, fuzzer: testfuzz_fuzz_json_loads},
	{init: testfuzz_init_sre_compile, fuzzer: testfuzz_fuzz_sre_compile},
	{init: testfuzz_init_sre_match, fuzzer: testfuzz_fuzz_sre_match},
	{init: testfuzz_init_csv_reader, fuzzer: testfuzz_fuzz_csv_reader},
	{init: testfuzz_init_ast_literal_eval, fuzzer: testfuzz_fuzz_ast_literal_eval},
	{init: testfuzz_init_elementtree_parsewhole, fuzzer: testfuzz_fuzz_elementtree_parsewhole},
	{fuzzer: testfuzz_fuzz_pycompile},
}

/*
Fuzz test interface.

	This returns the bitwise or of all fuzz test's return values.

	All fuzz tests must return 0, as all nonzero return codes are reserved for
	future use -- we propagate the return values for that future case.
	(And we bitwise or when running multiple tests to verify that normally we
	only return 0.)
*/
func LLVMFuzzerTestOneInput(ts *ThreadState, data string) int {
	rv := 0

	for i := range testfuzz_tests {
		t := &testfuzz_tests[i]
		if t.init != nil && !t.initialized && !t.init(ts) {
			testfuzz_abort(ts)
		}
		t.initialized = true
		rv |= testfuzz__run_fuzz(ts, data, t.fuzzer)
	}
	return rv
}
