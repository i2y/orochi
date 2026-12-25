//go:build testcapi

// Translates Modules/_testinternalcapi.c of CPython 3.15.3: the functions
// and the constants of _testinternalcapi that the C file itself has. The
// files of Modules/_testinternalcapi are in internalcapi_*_testcapi.go.
//
// orochi: left out are
//   - what tests the memory of C objects: check_pyobject_*_is_freed,
//     pymem_getallocatorsname, new_invalid_str (a str whose memory holds
//     code points above U+10FFFF), is_static_immortal,
//     has_deferred_refcount, incref_decref_delayed, get_tracked_heap_size,
//     get_object_dict_values, module_get_gc_hooks (the addresses of three C
//     functions);
//   - the C stack: get_stack_pointer,
//     get_stack_margin, classify_stack_addresses, gnu_backtrace_unwind,
//     manual_frame_pointer_unwind, test_threadstate_set_stack_protection,
//     as Go's stacks grow;
//   - the bytecode and the flow graph of CPython's compiler, which
//     orochi's compiler for a register machine does not have:
//     new_instruction_sequence, compiler_codegen, optimize_cfg,
//     assemble_code_object;
//   - the frame evaluation function of PEP 523: set_eval_frame_default,
//     set_eval_frame_interp, set_eval_frame_record, get_eval_frame_stats,
//     is_specialization_enabled;
//   - the optimizer: get_rare_event_counters, reset_rare_event_counters,
//     and what a build without
//     _Py_TIER2 does not have either (add_executor_dependency,
//     invalidate_executors, clear_executor_deletion_list,
//     get_exit_executor, uop_symbols_test);
//   - perf support: write_perf_map_entry, perf_map_state_teardown,
//     compile_perf_trampoline_entry,
//     perf_trampoline_set_persist_after_fork;
//   - functions of C that orochi takes from Go's library or does not need:
//     test_bswap, test_popcount (math/bits), test_hashtable
//     (_Py_hashtable_t is a Go map), reset_path_config (there is no global
//     path configuration, see getpath.go), _PyTraceMalloc_GetTraceback
//     (the traces are of C pointers), the PyInterpreterGuard API
//     (test_interp_guard_countdown, test_interp_view_countdown,
//     test_thread_state_ensure_from_view_interp_switch: it is for threads
//     that C code makes);
//   - the free-threaded build's functions (Py_GIL_DISABLED) and
//     Emscripten's;
//   - the files interpreter.c and testbytecodes.c (an evaluation loop of
//     CPython's bytecode), test_lock.c (PyMutex and its parking lot, for
//     which orochi has Go's sync package) and test_critical_sections.c
//     (which do nothing with the GIL).
//
// What exists here with another meaning says so at the function.

package vm

import (
	"math"

	"github.com/i2y/orochi/internal/compiler"
)

/* module functions *********************************************************/

// testinternalcapi_get_configs is get_configs: _Py_GetConfigsAsDict of
// Python/initconfig.c. orochi: there is no "global_config"
// (_Py_GetGlobalVariablesAsDict), as the global configuration variables of
// C (Py_VerboseFlag, ...) do not exist.
func testinternalcapi_get_configs(ts *ThreadState, self Value) Value {
	result := PyDict_New()

	/* pre config */
	interp := ts.interp
	pre_config := &interp.runtime.preconfig
	dict := testinternalcapi_PyPreConfig_AsDict(ts, pre_config)
	if dict.IsNULL() {
		return NULL
	}
	if PyDict_SetItemString(ts, result, "pre_config", dict) < 0 {
		return NULL
	}

	/* core config */
	config := _PyInterpreterState_GetConfig(interp)
	dict = _PyConfig_AsDict(ts, config)
	if dict.IsNULL() {
		return NULL
	}
	if PyDict_SetItemString(ts, result, "config", dict) < 0 {
		return NULL
	}
	return result
}

// testinternalcapi_PyPreConfig_AsDict is _PyPreConfig_AsDict of
// Python/preconfig.c. orochi: PyPreConfig has no allocator.
func testinternalcapi_PyPreConfig_AsDict(ts *ThreadState, config *PyPreConfig) Value {
	dict := PyDict_New()
	for _, item := range []struct {
		name string
		attr int
	}{
		{"_config_init", int(config.ConfigInit)},
		{"parse_argv", config.ParseArgv},
		{"isolated", config.Isolated},
		{"use_environment", config.UseEnvironment},
		{"configure_locale", config.ConfigureLocale},
		{"coerce_c_locale", config.CoerceCLocale},
		{"coerce_c_locale_warn", config.CoerceCLocaleWarn},
		{"utf8_mode", config.Utf8Mode},
		{"dev_mode", config.DevMode},
	} {
		if PyDict_SetItemString(ts, dict, item.name, PyLong_FromLong(int64(item.attr))) < 0 {
			return NULL
		}
	}
	return dict
}

// testinternalcapi_get_c_recursion_remaining is get_c_recursion_remaining.
// orochi: the calls are counted, where C divides the rest of its stack by
// the size of a frame.
func testinternalcapi_get_c_recursion_remaining(ts *ThreadState, self Value) Value {
	return MakeInt(int64(ts.cRecursionRemaining))
}

func testinternalcapi_get_recursion_depth(ts *ThreadState, self Value) Value {
	return PyLong_FromLong(int64(ts.interp.recursionLimit) - int64(ts.pyRecursionRemaining))
}

const testinternalcapi_stop_the_world_doc = "stop_the_world($module, duration=0, /)\n" +
	"--\n" +
	"\n" +
	"Stop the world, wait for duration seconds, then restart it.\n" +
	"Does nothing in GIL-enabled builds."

func testinternalcapi_stop_the_world(ts *ThreadState, self Value, args *TupleObject) Value {
	var duration_obj Value
	var duration PyTime_t
	if !PyArg_ParseTuple(ts, args, "|O:stop_the_world", &duration_obj) {
		return NULL
	}
	if !duration_obj.IsNULL() &&
		_PyTime_FromSecondsObject(ts, &duration, duration_obj,
			_PyTime_ROUND_TIMEOUT) < 0 {
		return NULL
	}
	if duration < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "duration must be non-negative")
		return NULL
	}
	return Py_None
}

func testinternalcapi_test_stop_the_world(ts *ThreadState, self Value) Value {
	return Py_None
}

func testinternalcapi_get_jit_code_ranges(ts *ThreadState, self Value) Value {
	return PyList_New(0).value()
}

func testinternalcapi_get_jit_backend(ts *ThreadState, self Value) Value {
	return Py_None
}

func testinternalcapi_check_bit_length(ts *ThreadState, x uint64, expected int) int {
	len := _Py_bit_length(x)
	if len != expected {
		PyErr_Format(ts, PyExc_AssertionError,
			"_Py_bit_length(%lu) returns %i, expected %i",
			x, len, expected)
		return -1
	}
	return 0
}

func testinternalcapi_test_bit_length(ts *ThreadState, self Value) Value {
	for _, c := range []struct {
		x      uint64
		result int
	}{
		{0, 0},
		{1, 1},
		{0x1000, 13},
		{0x1234, 13},
		{0x54321, 19},
		{0x7FFFFFFF, 31},
		{0xFFFFFFFF, 32},
	} {
		if testinternalcapi_check_bit_length(ts, c.x, c.result) < 0 {
			return NULL
		}
	}
	return Py_None
}

func testinternalcapi_check_edit_cost(ts *ThreadState, a, b string, expected int) int {
	a_obj := PyUnicode_FromString(a)
	b_obj := PyUnicode_FromString(b)
	result := _Py_UTF8_Edit_Cost(ts, a_obj, b_obj, -1)
	if result != expected {
		PyErr_Format(ts, PyExc_AssertionError,
			"Edit cost from '%s' to '%s' returns %zd, expected %zd",
			a, b, result, expected)
		return -1
	}
	// Check that smaller max_edits thresholds are exceeded.
	max_edits := result
	for max_edits > 0 {
		max_edits /= 2
		result2 := _Py_UTF8_Edit_Cost(ts, a_obj, b_obj, max_edits)
		if result2 <= max_edits {
			PyErr_Format(ts, PyExc_AssertionError,
				"Edit cost from '%s' to '%s' (threshold %zd) "+
					"returns %zd, expected greater than %zd",
				a, b, max_edits, result2, max_edits)
			return -1
		}
	}
	// Check that bigger max_edits thresholds don't change anything
	result3 := _Py_UTF8_Edit_Cost(ts, a_obj, b_obj, result*2+1)
	if result3 != result {
		PyErr_Format(ts, PyExc_AssertionError,
			"Edit cost from '%s' to '%s' (threshold %zd) "+
				"returns %zd, expected %zd",
			a, b, result*2, result3, result)
		return -1
	}
	return 0
}

func testinternalcapi_test_edit_cost(ts *ThreadState, self Value) Value {
	for _, c := range []struct {
		a, b string
		n    int
	}{
		{"", "", 0},
		{"", "a", 2},
		{"a", "A", 1},
		{"Apple", "Aple", 2},
		{"Banana", "B@n@n@", 6},
		{"Cherry", "Cherry!", 2},
		{"---0---", "------", 2},
		{"abc", "y", 6},
		{"aa", "bb", 4},
		{"aaaaa", "AAAAA", 5},
		{"wxyz", "wXyZ", 2},
		{"wxyz", "wXyZ123", 8},
		{"Python", "Java", 12},
		{"Java", "C#", 8},
		{"AbstractFoobarManager", "abstract_foobar_manager", 3 + 2*2},
		{"CPython", "PyPy", 10},
		{"CPython", "pypy", 11},
		{"AttributeError", "AttributeErrop", 2},
		{"AttributeError", "AttributeErrorTests", 10},
	} {
		if testinternalcapi_check_edit_cost(ts, c.a, c.b, c.n) < 0 {
			return NULL
		}
	}
	return Py_None
}

func testinternalcapi_check_bytes_find(ts *ThreadState, haystack0, needle0 string, offset, expected int) int {
	result_1 := _PyBytes_Find([]byte(haystack0), []byte(needle0), offset)
	if result_1 != expected {
		PyErr_Format(ts, PyExc_AssertionError,
			"Incorrect result_1: '%s' in '%s' (offset=%zd)",
			needle0, haystack0, offset)
		return -1
	}
	// orochi: C's second check has new buffers without a NUL at the end,
	// which a Go slice never has.
	return 0
}

func testinternalcapi_check_bytes_find_large(ts *ThreadState, len_haystack, len_needle int, needle string) int {
	zeros := make([]byte, len_haystack)
	res := _PyBytes_Find(zeros, []byte(needle)[:len_needle], 0)
	if res != -1 {
		PyErr_Format(ts, PyExc_AssertionError,
			"check_bytes_find_large(%zd, %zd) found %zd",
			len_haystack, len_needle, res)
		return -1
	}
	return 0
}

func testinternalcapi_test_bytes_find(ts *ThreadState, self Value) Value {
	for _, c := range []struct {
		haystack, needle string
		offset, expected int
	}{
		{"", "", 0, 0},
		{"Python", "", 0, 0},
		{"Python", "", 3, 3},
		{"Python", "", 6, 6},
		{"Python", "yth", 0, 1},
		{"ython", "yth", 1, 1},
		{"thon", "yth", 2, -1},
		{"Python", "thon", 0, 2},
		{"ython", "thon", 1, 2},
		{"thon", "thon", 2, 2},
		{"hon", "thon", 3, -1},
		{"Pytho", "zz", 0, -1},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "ab", 0, -1},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "ba", 0, -1},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bb", 0, -1},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaab", "ab", 0, 30},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaba", "ba", 0, 30},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaabb", "bb", 0, 30},
	} {
		if testinternalcapi_check_bytes_find(ts, c.haystack, c.needle, c.offset, c.expected) < 0 {
			return NULL
		}
	}

	// Hunt for segfaults
	// n, m chosen here so that (n - m) % (m + 1) == 0
	// This would make default_find in fastsearch.h access haystack[n].
	for _, c := range []struct {
		len_haystack, len_needle int
		needle                   string
	}{
		{2048, 2, "ab"},
		{4096, 16, "0123456789abcdef"},
		{8192, 2, "ab"},
		{16384, 4, "abcd"},
		{32768, 2, "ab"},
	} {
		if testinternalcapi_check_bytes_find_large(ts, c.len_haystack, c.len_needle, c.needle) < 0 {
			return NULL
		}
	}
	return Py_None
}

// testinternalcapi_AsWideCharString is PyUnicode_AsWideCharString: the text
// of the str unicode. A NULL size of C (check) refuses a null character.
func testinternalcapi_AsWideCharString(ts *ThreadState, unicode Value, check bool) (string, bool) {
	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return "", false
	}
	text := PyUnicode_AsUTF8(asStr(unicode))
	if check && strlen(text) != len(text) {
		PyErr_SetString(ts, PyExc_ValueError,
			"embedded null character")
		return "", false
	}
	return text, true
}

func testinternalcapi_normalize_path(ts *ThreadState, self, filename Value) Value {
	encoded, ok := testinternalcapi_AsWideCharString(ts, filename, false)
	if !ok {
		return NULL
	}

	result := _Py_normpath(encoded)
	return PyUnicode_FromString(result[:strlen(result)])
}

func testinternalcapi_get_getpath_codeobject(ts *ThreadState, self Value) Value {
	return _Py_Get_Getpath_CodeObject(ts)
}

func testinternalcapi_encode_locale_ex(ts *ThreadState, self Value, args *TupleObject) Value {
	var unicode Value
	current_locale := 0
	var errors cstring

	if !PyArg_ParseTuple(ts, args, "U|iz", &unicode, &current_locale, &errors) {
		return NULL
	}
	wstr, ok := testinternalcapi_AsWideCharString(ts, unicode, true)
	if !ok {
		return NULL
	}
	error_handler := _Py_GetErrorHandler(errors)

	var str string
	var error_pos int
	var reason string
	ret := _Py_EncodeLocaleEx(ts, wstr,
		&str, &error_pos, &reason,
		current_locale, error_handler)

	switch ret {
	case 0:
		return PyBytes_FromString(str)
	case -1:
		return PyErr_NoMemory(ts)
	case -2:
		PyErr_Format(ts, PyExc_RuntimeError, "encode error: pos=%zu, reason=%s",
			error_pos, reason)
	case -3:
		PyErr_SetString(ts, PyExc_ValueError, "unsupported error handler")
	default:
		PyErr_SetString(ts, PyExc_ValueError, "unknown error code")
	}
	return NULL
}

func testinternalcapi_decode_locale_ex(ts *ThreadState, self Value, args *TupleObject) Value {
	var str string
	current_locale := 0
	var errors cstring

	if !PyArg_ParseTuple(ts, args, "y|iz", &str, &current_locale, &errors) {
		return NULL
	}
	error_handler := _Py_GetErrorHandler(errors)

	var wstr string
	var wlen int
	var reason string
	ret := _Py_DecodeLocaleEx(ts, str,
		&wstr, &wlen, &reason,
		current_locale, error_handler)

	switch ret {
	case 0:
		return PyUnicode_FromString(wstr)
	case -1:
		return PyErr_NoMemory(ts)
	case -2:
		PyErr_Format(ts, PyExc_RuntimeError, "decode error: pos=%zu, reason=%s",
			wlen, reason)
	case -3:
		PyErr_SetString(ts, PyExc_ValueError, "unsupported error handler")
	default:
		PyErr_SetString(ts, PyExc_ValueError, "unknown error code")
	}
	return NULL
}

const _testinternalcapi_compiler_cleandoc__doc__ = "compiler_cleandoc($module, /, doc)\n" +
	"--\n" +
	"\n" +
	"C implementation of inspect.cleandoc()."

var _testinternalcapi_compiler_cleandoc_parser = _PyArg_Parser{keywords: []string{"doc"}, fname: "compiler_cleandoc"}

func _testinternalcapi_compiler_cleandoc(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var doc Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= PyTuple_GET_SIZE(kwnames)
	}
	if !_PyArg_UnpackKeywordsTo(ts, &_testinternalcapi_compiler_cleandoc_parser, args, nargs, nil, kwnames,
		1, 1, 0, &doc) {
		return NULL
	}
	if !PyUnicode_Check(doc) {
		_PyArg_BadArgument(ts, "compiler_cleandoc", "argument 'doc'", "str", doc)
		return NULL
	}
	return PyUnicode_FromString(compiler.CleanDoc(PyUnicode_AsUTF8(asStr(doc))))
}

// Maybe this could be replaced by get_interpreter_config()?
func testinternalcapi_get_interp_settings(ts *ThreadState, self Value, args *TupleObject) Value {
	interpid := -1
	if !PyArg_ParseTuple(ts, args, "|i:get_interp_settings", &interpid) {
		return NULL
	}

	var interp *Interpreter
	if interpid < 0 {
		interp = ts.interp
	} else if interpid == 0 {
		interp = _PyInterpreterState_Main(ts.interp.runtime)
	} else {
		PyErr_Format(ts, PyExc_NotImplementedError,
			"%d", interpid)
		return NULL
	}

	settings := PyDict_New()

	/* Add the feature flags. */
	flags := PyLong_FromUnsignedLong(uint64(interp.featureFlags))
	if PyDict_SetItemString(ts, settings, "feature_flags", flags) != 0 {
		return NULL
	}

	/* "own GIL" */
	own_gil := Py_False
	if interp.ceval.ownGil != 0 {
		own_gil = Py_True
	}
	if PyDict_SetItemString(ts, settings, "own_gil", own_gil) != 0 {
		return NULL
	}

	return settings
}

func testinternalcapi_clear_extension(ts *ThreadState, self Value, args *TupleObject) Value {
	var name, filename Value
	if !PyArg_ParseTuple(ts, args, "OO:clear_extension", &name, &filename) {
		return NULL
	}
	if _PyImport_ClearExtension(ts, name, filename) < 0 {
		return NULL
	}
	return Py_None
}

func testinternalcapi_iframe_getcode(ts *ThreadState, self, frame Value) Value {
	if !PyFrame_Check(frame) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a frame")
		return NULL
	}
	f := asFrame(frame).fFrame
	return PyUnstable_InterpreterFrame_GetCode(f)
}

func testinternalcapi_iframe_getline(ts *ThreadState, self, frame Value) Value {
	if !PyFrame_Check(frame) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a frame")
		return NULL
	}
	f := asFrame(frame).fFrame
	return PyLong_FromLong(int64(PyUnstable_InterpreterFrame_GetLine(f)))
}

func testinternalcapi_iframe_getlasti(ts *ThreadState, self, frame Value) Value {
	if !PyFrame_Check(frame) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a frame")
		return NULL
	}
	f := asFrame(frame).fFrame
	return PyLong_FromLong(int64(PyUnstable_InterpreterFrame_GetLasti(ts, f)))
}

func testinternalcapi_code_returns_only_none(ts *ThreadState, self, arg Value) Value {
	if !PyCode_Check(arg) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a code object")
		return NULL
	}
	return PyBool_FromLong(_PyCode_ReturnsOnlyNone(asCode(arg)))
}

// testinternalcapi_get_co_framesize is get_co_framesize. orochi: the
// frame has the registers of orochi's code, not CPython's stack.
func testinternalcapi_get_co_framesize(ts *ThreadState, self, arg Value) Value {
	if !PyCode_Check(arg) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a code object")
		return NULL
	}
	return PyLong_FromLong(int64(asCode(arg).coFramesize))
}

func testinternalcapi_get_co_localskinds(ts *ThreadState, self, arg Value) Value {
	if !PyCode_Check(arg) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a code object")
		return NULL
	}
	co := asCode(arg)

	kinds := PyDict_New()
	for offset := 0; offset < co.coNlocalsplus; offset++ {
		name := co.coLocalsplusnames.ObItem[offset]
		k := _PyLocals_GetKind(co.coLocalspluskinds, offset)
		if PyDict_SetItem(ts, kinds, name, PyLong_FromLong(int64(k))) < 0 {
			return NULL
		}
	}
	return kinds
}

// testinternalcapi_code_of returns the code object of codearg, a code
// object or a function, with *globalsns and *builtinsns, unless they are
// given, those of the function (the common part of get_code_var_counts and
// verify_stateless_code).
func testinternalcapi_code_of(ts *ThreadState, codearg Value, globalsns, builtinsns *Value) *PyCodeObject {
	if PyFunction_Check(codearg) {
		fn := asFunction(codearg)
		if globalsns.IsNULL() {
			*globalsns = fn.funcGlobals.value()
		}
		if builtinsns.IsNULL() {
			*builtinsns = fn.funcBuiltins.value()
		}
		codearg = PyFunction_GET_CODE(codearg)
	} else if !PyCode_Check(codearg) {
		PyErr_SetString(ts, PyExc_TypeError,
			"argument must be a code object or a function")
		return nil
	}
	return asCode(codearg)
}

func testinternalcapi_get_code_var_counts(ts *ThreadState, self Value, _args *TupleObject, _kwargs *DictObject) Value {
	var codearg, globalnames, attrnames, globalsns, builtinsns Value
	kwlist := []string{"code", "globalnames", "attrnames", "globalsns",
		"builtinsns"}
	if !PyArg_ParseTupleAndKeywords(ts, _args, _kwargs,
		"O|OOO!O!:get_code_var_counts", kwlist,
		&codearg, &globalnames, &attrnames,
		&PyDict_Type, &globalsns, &PyDict_Type, &builtinsns) {
		return NULL
	}
	code := testinternalcapi_code_of(ts, codearg, &globalsns, &builtinsns)
	if code == nil {
		return NULL
	}

	var counts _PyCode_var_counts_t
	_PyCode_GetVarCounts(code, &counts)
	if _PyCode_SetUnboundVarCounts(
		ts, code, &counts, globalnames, attrnames,
		globalsns, builtinsns) < 0 {
		return NULL
	}

	// newDict is a dict of the counts and dicts of items (C's SET_COUNT).
	type item struct {
		name  string
		value any
	}
	newDict := func(items ...item) Value {
		dict := PyDict_New()
		for _, it := range items {
			v, ok := it.value.(Value)
			if !ok {
				v = PyLong_FromLong(int64(it.value.(int)))
			}
			if v.IsNULL() || PyDict_SetItemString(ts, dict, it.name, v) < 0 {
				return NULL
			}
		}
		return dict
	}

	return newDict(
		item{"total", counts.total},
		item{"locals", newDict(
			item{"total", counts.locals.total},
			item{"args", newDict(
				item{"total", counts.locals.args.total},
				item{"numposonly", counts.locals.args.numposonly},
				item{"numposorkw", counts.locals.args.numposorkw},
				item{"numkwonly", counts.locals.args.numkwonly},
				item{"varargs", counts.locals.args.varargs},
				item{"varkwargs", counts.locals.args.varkwargs})},
			item{"numpure", counts.locals.numpure},
			item{"cells", newDict(
				item{"total", counts.locals.cells.total},
				item{"numargs", counts.locals.cells.numargs},
				item{"numothers", counts.locals.cells.numothers})},
			item{"hidden", newDict(
				item{"total", counts.locals.hidden.total},
				item{"numpure", counts.locals.hidden.numpure},
				item{"numcells", counts.locals.hidden.numcells})})},
		item{"numfree", counts.numfree},
		item{"unbound", newDict(
			item{"total", counts.unbound.total},
			item{"numattrs", counts.unbound.numattrs},
			item{"numunknown", counts.unbound.numunknown},
			item{"globals", newDict(
				item{"total", counts.unbound.globals.total},
				item{"numglobal", counts.unbound.globals.numglobal},
				item{"numbuiltin", counts.unbound.globals.numbuiltin},
				item{"numunknown", counts.unbound.globals.numunknown})})})
}

func testinternalcapi_verify_stateless_code(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var codearg, globalnames, globalsns, builtinsns Value
	kwlist := []string{"code", "globalnames",
		"globalsns", "builtinsns"}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs,
		"O|O!O!O!:get_code_var_counts", kwlist,
		&codearg, &PySet_Type, &globalnames,
		&PyDict_Type, &globalsns, &PyDict_Type, &builtinsns) {
		return NULL
	}
	code := testinternalcapi_code_of(ts, codearg, &globalsns, &builtinsns)
	if code == nil {
		return NULL
	}

	if _PyCode_VerifyStateless(
		ts, code, globalnames, globalsns, builtinsns) < 0 {
		return NULL
	}
	return Py_None
}

func testinternalcapi_pending_callback(ts *ThreadState, arg any) int {
	/* we assume the argument is callable object to which we own a reference */
	callable := arg.(Value)
	r := PyObject_CallNoArgs(ts, callable)
	if !r.IsNULL() {
		return 0
	}
	return -1
}

/* The following requests n callbacks to _pending_callback.  It can be
 * run from any python thread.
 */
func testinternalcapi_pending_threadfunc(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var callable Value
	var num uint32 = 1
	blocking := 0
	ensure_added := 0
	kwlist := []string{"callback", "num",
		"blocking", "ensure_added"}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs,
		"O|I$pp:pending_threadfunc", kwlist,
		&callable, &num, &blocking, &ensure_added) {
		return NULL
	}
	interp := ts.interp

	var save_tstate *ThreadState
	if blocking == 0 {
		save_tstate = PyEval_SaveThread(ts)
	}

	var num_added uint32
	for ; num_added < num; num_added++ {
		if ensure_added != 0 {
			for _PyEval_AddPendingCall(interp, testinternalcapi_pending_callback, callable, 0) == _Py_ADD_PENDING_FULL {
			}
		} else {
			if _PyEval_AddPendingCall(interp, testinternalcapi_pending_callback, callable, 0) < 0 {
				break
			}
		}
	}

	if blocking == 0 {
		PyEval_RestoreThread(save_tstate)
	}

	/* The callable is decref'ed in _pending_callback() above. */
	return PyLong_FromUnsignedLong(uint64(num_added))
}

func testinternalcapi_pending_identify(ts *ThreadState, self Value, args *TupleObject) Value {
	var interpid Value
	if !PyArg_ParseTuple(ts, args, "O:pending_identify", &interpid) {
		return NULL
	}
	interp := _PyInterpreterState_LookUpIDObject(ts, interpid)
	if interp == nil {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_ValueError, "interpreter not found")
		}
		return NULL
	}

	// orochi: C's lock, which _pending_identify_callback releases, and its
	// static pending_identify_result are a channel.
	result := make(chan int64, 1)
	callback := func(tstate *ThreadState, arg any) int {
		result <- PyInterpreterState_GetID(tstate, tstate.interp)
		return 0
	}

	for {
		save := PyEval_SaveThread(ts)
		r := _PyEval_AddPendingCall(interp, callback, nil, 0)
		PyEval_RestoreThread(save)
		if r != _Py_ADD_PENDING_FULL {
			break
		}
	}

	/* Wait for the pending call to complete. */
	// orochi: C keeps the GIL while it waits for the lock, and its caller
	// makes sure that interp has another GIL.
	return PyLong_FromLongLong(<-result)
}

// Test PyThreadState C API
func testinternalcapi_test_tstate_capi(ts *ThreadState, self Value) Value {
	// test _PyThreadState_GetDict()
	dict := PyThreadState_GetDict(ts)
	dict2 := _PyThreadState_GetDict(ts)
	if dict.IsNULL() || !Is(dict2, dict) {
		PyErr_SetString(ts, PyExc_AssertionError, "dict2 == dict")
		return NULL
	}
	return Py_None
}

/* Test _PyUnicode_TransformDecimalAndSpaceToASCII() */
func testinternalcapi_unicode_transformdecimalandspacetoascii(ts *ThreadState, self, arg Value) Value {
	if Is(arg, Py_None) {
		arg = NULL
	}
	return _PyUnicode_TransformDecimalAndSpaceToASCII(ts, arg)
}

func testinternalcapi_new_hamt(ts *ThreadState, self Value) Value {
	return _PyContext_NewHamtForTests(ts)
}

func testinternalcapi_dict_getitem_knownhash(ts *ThreadState, self Value, args *TupleObject) Value {
	var mp, key Value
	var hash int

	if !PyArg_ParseTuple(ts, args, "OOn:dict_getitem_knownhash",
		&mp, &key, &hash) {
		return NULL
	}

	result := _PyDict_GetItem_KnownHash(ts, mp, key, Py_hash_t(hash))
	if result.IsNULL() && PyErr_Occurred(ts) == nil {
		_PyErr_SetKeyError(ts, key)
		return NULL
	}

	return result
}

func testinternalcapi_init_interp_config_from_object(ts *ThreadState, config *PyInterpreterConfig, obj Value) int {
	if obj.IsNULL() {
		*config = _PyInterpreterConfig_INIT()
		return 0
	}

	dict := PyObject_GetAttrString(ts, obj, "__dict__")
	if dict.IsNULL() {
		PyErr_Format(ts, PyExc_TypeError, "bad config %R", obj)
		return -1
	}
	return _PyInterpreterConfig_InitFromDict(ts, config, dict)
}

func testinternalcapi_new_interpreter(ts *ThreadState, config *PyInterpreterConfig, whence int) *Interpreter {
	if whence == _PyInterpreterState_WHENCE_XI {
		return _PyXI_NewInterpreter(ts, config, &whence, nil, nil)
	}
	var exc Value
	var interp *Interpreter
	if whence == _PyInterpreterState_WHENCE_UNKNOWN {
		// PyInterpreterState_New() of Python/pystate.c
		status := _PyInterpreterState_New(ts, ts.interp.runtime, ts, &interp)
		if interp != nil {
			interp.starting.Store(false) // orochi: nothing makes it further.
		}
		if _PyStatus_EXCEPTION(status) {
			_PyErr_SetFromPyStatus(ts, status)
			exc = PyErr_GetRaisedException(ts)
		}
	} else if whence == _PyInterpreterState_WHENCE_CAPI ||
		whence == _PyInterpreterState_WHENCE_LEGACY_CAPI {
		// orochi: Py_NewInterpreter swaps out ts itself, its caller, and
		// C's saved thread state is ts.
		var tstate *ThreadState
		if whence == _PyInterpreterState_WHENCE_LEGACY_CAPI {
			PyThreadState_Swap(ts, nil)
			tstate = Py_NewInterpreter(ts)
			PyThreadState_Swap(tstate, ts)
		} else {
			PyThreadState_Swap(ts, nil)
			status := Py_NewInterpreterFromConfig(ts, &tstate, config)
			PyThreadState_Swap(tstate, ts)
			if _PyStatus_EXCEPTION(status) {
				_PyErr_SetFromPyStatus(ts, status)
				exc = PyErr_GetRaisedException(ts)
			}
		}
		if tstate != nil {
			interp = PyThreadState_GetInterpreter(tstate)
			// Throw away the initial tstate.
			PyThreadState_Swap(ts, tstate)
			PyThreadState_Clear(tstate)
			PyThreadState_Swap(tstate, ts)
			PyThreadState_Delete(tstate)
		}
	} else {
		PyErr_Format(ts, PyExc_ValueError,
			"unsupported whence %ld", whence)
		return nil
	}

	if interp == nil {
		PyErr_SetString(ts, PyExc_InterpreterError,
			"sub-interpreter creation failed")
		if !exc.IsNULL() {
			_PyErr_ChainExceptions1(ts, exc)
		}
	}
	return interp
}

// This exists mostly for testing the _interpreters module, as an
// alternative to _interpreters.create()
func testinternalcapi_create_interpreter(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	kwlist := []string{"config", "whence"}
	var configobj Value
	whence64 := int64(_PyInterpreterState_WHENCE_XI)
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs,
		"|O$l:create_interpreter", kwlist,
		&configobj, &whence64) {
		return NULL
	}
	whence := int(whence64)
	if Is(configobj, Py_None) {
		configobj = NULL
	}

	// Resolve the config.
	var config *PyInterpreterConfig
	if whence == _PyInterpreterState_WHENCE_UNKNOWN ||
		whence == _PyInterpreterState_WHENCE_LEGACY_CAPI {
		if !configobj.IsNULL() {
			PyErr_SetString(ts, PyExc_ValueError, "got unexpected config")
			return NULL
		}
	} else {
		config = &PyInterpreterConfig{}
		if testinternalcapi_init_interp_config_from_object(ts, config, configobj) < 0 {
			return NULL
		}
	}

	// Create the interpreter.
	interp := testinternalcapi_new_interpreter(ts, config, whence)
	if interp == nil {
		return NULL
	}

	// Return the ID.
	idobj := _PyInterpreterState_GetIDObject(interp)
	if idobj.IsNULL() {
		_PyXI_EndInterpreter(ts, interp, nil, nil)
		return NULL
	}

	return idobj
}

// This exists mostly for testing the _interpreters module, as an
// alternative to _interpreters.destroy()
func testinternalcapi_destroy_interpreter(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	kwlist := []string{"id", "basic"}
	var idobj Value
	basic := 0
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs,
		"O|p:destroy_interpreter", kwlist,
		&idobj, &basic) {
		return NULL
	}

	interp := _PyInterpreterState_LookUpIDObject(ts, idobj)
	if interp == nil {
		return NULL
	}

	if basic != 0 {
		// Test the basic Py_EndInterpreter with weird out of order thread states
		t1 := interp.threads.head
		if t1 == nil {
			t1 = PyThreadState_New(interp)
		}
		t2 := _PyThreadState_NewBoundTo(interp, _PyThreadState_WHENCE_UNKNOWN, ts)
		prev := PyThreadState_Swap(ts, t2)
		PyThreadState_Clear(t1)
		PyThreadState_Delete(t1)
		Py_EndInterpreter(t2)
		PyThreadState_Swap(nil, prev)
	} else {
		// use the cross interpreter _PyXI_EndInterpreter normally
		_PyXI_EndInterpreter(ts, interp, nil, nil)
	}
	return Py_None
}

// This exists mostly for testing the _interpreters module, as an
// alternative to _interpreters.destroy()
func testinternalcapi_exec_interpreter(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	kwlist := []string{"id", "code", "main"}
	var idobj Value
	var code string
	runningmain := 0
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs,
		"Os|$p:exec_interpreter", kwlist,
		&idobj, &code, &runningmain) {
		return NULL
	}

	interp := _PyInterpreterState_LookUpIDObject(ts, idobj)
	if interp == nil {
		return NULL
	}

	var res Value
	tstate := _PyThreadState_NewBoundTo(interp, _PyThreadState_WHENCE_EXEC, ts)

	save_tstate := PyThreadState_Swap(ts, tstate)

	if runningmain == 0 || _PyInterpreterState_SetRunningMain(tstate, interp) >= 0 {
		/* only initialise 'cflags.cf_flags' to test backwards compatibility */
		cflags := PyCompilerFlags{}
		r := PyRun_SimpleStringFlags(tstate, []byte(code), &cflags)
		if PyErr_Occurred(tstate) != nil {
			PyErr_PrintEx(tstate, 0)
		}

		if runningmain != 0 {
			_PyInterpreterState_SetNotRunningMain(interp)
		}

		res = PyLong_FromLong(int64(r))
	}

	PyThreadState_Clear(tstate)
	PyThreadState_Swap(tstate, save_tstate)
	PyThreadState_Delete(tstate)
	return res
}

/*
	To run some code in a sub-interpreter.

Generally you can use the interpreters module,
but we keep this helper as a distinct implementation.
That's especially important for testing the interpreters module.
*/
func testinternalcapi_run_in_subinterp_with_config(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var code string
	var configobj Value
	xi := 0
	kwlist := []string{"code", "config", "xi"}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs,
		"sO|$p:run_in_subinterp_with_config", kwlist,
		&code, &configobj, &xi) {
		return NULL
	}

	var config PyInterpreterConfig
	if testinternalcapi_init_interp_config_from_object(ts, &config, configobj) < 0 {
		return NULL
	}

	/* only initialise 'cflags.cf_flags' to test backwards compatibility */
	cflags := PyCompilerFlags{}

	var r int
	if xi != 0 {
		var save_tstate *ThreadState
		var tstate *ThreadState

		/* Create an interpreter, staying switched to it. */
		interp := _PyXI_NewInterpreter(ts, &config, nil, &tstate, &save_tstate)
		if interp == nil {
			return NULL
		}

		/* Exec the code in the new interpreter. */
		r = PyRun_SimpleStringFlags(tstate, []byte(code), &cflags)

		/* clean up post-exec. */
		_PyXI_EndInterpreter(tstate, interp, tstate, &save_tstate)
	} else {
		var substate *ThreadState
		mainstate := PyThreadState_Swap(ts, nil)

		/* Create an interpreter, staying switched to it. */
		status := Py_NewInterpreterFromConfig(ts, &substate, &config)
		if _PyStatus_EXCEPTION(status) {
			/* Since no new thread state was created, there is no exception to
			   propagate; raise a fresh one after swapping in the old thread
			   state. */
			PyThreadState_Swap(nil, mainstate)
			_PyErr_SetFromPyStatus(ts, status)
			exc := PyErr_GetRaisedException(ts)
			PyErr_SetString(ts, PyExc_InterpreterError,
				"sub-interpreter creation failed")
			_PyErr_ChainExceptions1(ts, exc)
			return NULL
		}

		/* Exec the code in the new interpreter. */
		r = PyRun_SimpleStringFlags(substate, []byte(code), &cflags)

		/* clean up post-exec. */
		Py_EndInterpreter(substate)
		PyThreadState_Swap(nil, mainstate)
	}

	return PyLong_FromLong(int64(r))
}

func testinternalcapi_normalize_interp_id(ts *ThreadState, self, idobj Value) Value {
	interpid := _PyInterpreterState_ObjectToID(ts, idobj)
	if interpid < 0 {
		return NULL
	}
	return PyLong_FromLongLong(interpid)
}

func testinternalcapi_next_interpreter_id(ts *ThreadState, self Value) Value {
	interpid := ts.interp.runtime.interpreters.next_id
	return PyLong_FromLongLong(interpid)
}

func testinternalcapi_unused_interpreter_id(ts *ThreadState, self Value) Value {
	return PyLong_FromLongLong(math.MaxInt64)
}

func testinternalcapi_interpreter_exists(ts *ThreadState, self, idobj Value) Value {
	interp := _PyInterpreterState_LookUpIDObject(ts, idobj)
	if interp == nil {
		if PyErr_ExceptionMatches(ts, PyExc_InterpreterNotFoundError) {
			PyErr_Clear(ts)
			return Py_False
		}
		return NULL
	}
	return Py_True
}

func testinternalcapi_get_interpreter_refcount(ts *ThreadState, self, idobj Value) Value {
	interp := _PyInterpreterState_LookUpIDObject(ts, idobj)
	if interp == nil {
		return NULL
	}
	return PyLong_FromLongLong(interp.idRefcount.Load())
}

func testinternalcapi_link_interpreter_refcount(ts *ThreadState, self, idobj Value) Value {
	interp := _PyInterpreterState_LookUpIDObject(ts, idobj)
	if interp == nil {
		return NULL
	}
	_PyInterpreterState_RequireIDRef(interp, true)
	return Py_None
}

func testinternalcapi_unlink_interpreter_refcount(ts *ThreadState, self, idobj Value) Value {
	interp := _PyInterpreterState_LookUpIDObject(ts, idobj)
	if interp == nil {
		return NULL
	}
	_PyInterpreterState_RequireIDRef(interp, false)
	return Py_None
}

func testinternalcapi_interpreter_refcount_linked(ts *ThreadState, self, idobj Value) Value {
	interp := _PyInterpreterState_LookUpIDObject(ts, idobj)
	if interp == nil {
		return NULL
	}
	return PyBool_FromLong(_PyInterpreterState_RequiresIDRef(interp))
}

// testinternalcapi_xid_capsule_destructor is _xid_capsule_destructor.
func testinternalcapi_xid_capsule_destructor(ts *ThreadState, capsule Value) {
	if xidata, ok := PyCapsule_GetPointer(ts, capsule, cstring{}).(*_PyXIData_t); ok && xidata != nil {
		_PyXIData_Release(ts, xidata)
	}
}

func testinternalcapi_get_crossinterp_data(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var obj, modeobj Value
	kwlist := []string{"obj", "mode"}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs,
		"O|O:get_crossinterp_data", kwlist,
		&obj, &modeobj) {
		return NULL
	}
	mode := "xidata"
	if modeobj.IsNULL() || Is(modeobj, Py_None) {
	} else if !PyUnicode_Check(modeobj) {
		PyErr_Format(ts, PyExc_TypeError, "expected mode str, got %R", modeobj)
		return NULL
	} else {
		m, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(modeobj))
		if !ok {
			return NULL
		}
		if m != "" {
			mode = m
		}
	}

	xidata := _PyXIData_New()
	var res int
	switch mode {
	case "xidata":
		res = _PyObject_GetXIDataNoFallback(ts, obj, xidata)
	case "fallback":
		res = _PyObject_GetXIData(ts, obj, _PyXIDATA_FULL_FALLBACK, xidata)
	case "pickle":
		res = _PyPickle_GetXIData(ts, obj, xidata)
	case "marshal":
		res = _PyMarshal_GetXIData(ts, obj, xidata)
	case "code":
		res = _PyCode_GetXIData(ts, obj, xidata)
	case "func":
		res = _PyFunction_GetXIData(ts, obj, xidata)
	case "script":
		res = _PyCode_GetScriptXIData(ts, obj, xidata)
	case "script-pure":
		res = _PyCode_GetPureScriptXIData(ts, obj, xidata)
	default:
		PyErr_Format(ts, PyExc_ValueError, "unsupported mode %R", modeobj)
		return NULL
	}
	if res != 0 {
		return NULL
	}
	return PyCapsule_New(ts, xidata, cstring{}, testinternalcapi_xid_capsule_destructor)
}

func testinternalcapi_restore_crossinterp_data(ts *ThreadState, self Value, args *TupleObject) Value {
	var capsule Value
	if !PyArg_ParseTuple(ts, args, "O:restore_crossinterp_data", &capsule) {
		return NULL
	}

	xidata, _ := PyCapsule_GetPointer(ts, capsule, cstring{}).(*_PyXIData_t)
	if xidata == nil {
		return NULL
	}
	return _PyXIData_NewObject(ts, xidata)
}

func testinternalcapi_raiseTestError(ts *ThreadState, test_name, msg string) Value {
	PyErr_Format(ts, PyExc_AssertionError, "%s: %s", test_name, msg)
	return NULL
}

func testinternalcapi_test_long_numbits(ts *ThreadState, self Value) Value {
	testcases := []struct {
		input int64
		nbits int64
		sign  int
	}{{0, 0, 0},
		{1, 1, 1},
		{-1, 1, -1},
		{2, 2, 1},
		{-2, 2, -1},
		{3, 2, 1},
		{-3, 2, -1},
		{4, 3, 1},
		{-4, 3, -1},
		{0x7fff, 15, 1}, /* one Python int digit */
		{-0x7fff, 15, -1},
		{0xffff, 16, 1},
		{-0xffff, 16, -1},
		{0xfffffff, 28, 1},
		{-0xfffffff, 28, -1}}

	for i := range testcases {
		sign := -7

		plong := PyLong_FromLong(testcases[i].input)
		nbits := _PyLong_NumBits(plong)
		PyLong_GetSign(ts, plong, &sign)

		if nbits != testcases[i].nbits {
			return testinternalcapi_raiseTestError(ts, "test_long_numbits",
				"wrong result for _PyLong_NumBits")
		}
		if sign != testcases[i].sign {
			return testinternalcapi_raiseTestError(ts, "test_long_numbits",
				"wrong result for PyLong_GetSign()")
		}
	}
	return Py_None
}

// testinternalcapi_has_inline_values is has_inline_values. orochi: shape
// storage (shapeobject.go) is what orochi has for the inline values of an
// instance: its attributes without a dict. It ends when the __dict__ is
// asked for, where C's values can stay inline.
func testinternalcapi_has_inline_values(ts *ThreadState, self, obj Value) Value {
	if Py_TYPE(obj).TpFlags&Py_TPFLAGS_INLINE_VALUES != 0 {
		if _, ok := instanceShapeStorage(obj); ok {
			return Py_True
		}
	}
	return Py_False
}

// testinternalcapi_has_split_table is has_split_table. orochi: no dict has
// a split table (see dictobject.go).
func testinternalcapi_has_split_table(ts *ThreadState, self, obj Value) Value {
	return Py_False
}

var gh_119213_getargs_parser = _PyArg_Parser{keywords: []string{"spam"}, fname: "gh_119213_getargs"}

const gh_119213_getargs__doc__ = "gh_119213_getargs($module, /, spam=None)\n" +
	"--\n" +
	"\n" +
	"Test _PyArg_Parser.kwtuple"

func gh_119213_getargs(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	spam := Py_None
	nargs := len(args)
	if kwnames != nil {
		nargs -= PyTuple_GET_SIZE(kwnames)
	}
	if !_PyArg_UnpackKeywordsTo(ts, &gh_119213_getargs_parser, args, nargs, nil, kwnames,
		0, 1, 0, &spam) {
		return NULL
	}
	return spam
}

const get_next_dict_keys_version__doc__ = "get_next_dict_keys_version($module, /)\n" +
	"--\n" +
	"\n"

// get_next_dict_keys_version is the function of the same name. orochi: the
// versions of the keys of a dict count in the dict (maVersion), so that an
// interpreter has no counter of them that runs out: this is the value that
// C's counter starts with.
func get_next_dict_keys_version(ts *ThreadState, self Value) Value {
	return PyLong_FromLong(2)
}

// testinternalcapi_get_static_builtin_types is get_static_builtin_types:
// _PyStaticType_GetBuiltins of Objects/typeobject.c. orochi: the types that
// orochi has of C's: static_types of Objects/object.c, the exceptions
// (static_exceptions of Objects/exceptions.c and those of
// Python/crossinterp_exceptions.h) and the types that the C files make with
// _PyStructSequence_InitBuiltin and _PyStaticType_InitBuiltin. Not among
// them are the types of C that orochi does not have
// (PyStdPrinter_Type, _PyInstructionSequence_Type,
// _PyLegacyEventHandler_Type, _PyLineIterator, _PyPositionsIterator).
func testinternalcapi_get_static_builtin_types(ts *ThreadState, self Value) Value {
	results := PyList_New(0)
	for _, t := range testinternalcapi_static_types {
		if PyList_Append(ts, results.value(), typeValue(t)) < 0 {
			return NULL
		}
	}
	for _, e := range staticExceptions {
		if PyList_Append(ts, results.value(), typeValue(e.exc)) < 0 {
			return NULL
		}
	}
	for _, t := range []*TypeObject{PyExc_InterpreterError, PyExc_InterpreterNotFoundError} {
		if PyList_Append(ts, results.value(), typeValue(t)) < 0 {
			return NULL
		}
	}
	return results.value()
}

var testinternalcapi_static_types = []*TypeObject{
	&PyBaseObject_Type,
	&PyType_Type,
	&PyStaticMethod_Type,
	&PyCFunction_Type,
	&PyAsyncGen_Type,
	&PyByteArrayIter_Type,
	&PyByteArray_Type,
	&PyBytesIter_Type,
	&PyBytes_Type,
	&PyCallIter_Type,
	&PyCapsule_Type,
	&PyCell_Type,
	&PyClassMethodDescr_Type,
	&PyClassMethod_Type,
	&PyCode_Type,
	&PyComplex_Type,
	&PyContextToken_Type,
	&PyContextVar_Type,
	&PyContext_Type,
	&PyCoro_Type,
	&PyDictItems_Type,
	&PyDictIterItem_Type,
	&PyDictIterKey_Type,
	&PyDictIterValue_Type,
	&PyDictKeys_Type,
	&PyDictProxy_Type,
	&PyDictRevIterItem_Type,
	&PyDictRevIterKey_Type,
	&PyDictRevIterValue_Type,
	&PyDictValues_Type,
	&PyDict_Type,
	&PyEllipsis_Type,
	&PyEnum_Type,
	&PyFilter_Type,
	&PyFloat_Type,
	&PyFrameLocalsProxy_Type,
	&PyFrame_Type,
	&PyFrozenDict_Type,
	&PyFrozenSet_Type,
	&PyFunction_Type,
	&PyGen_Type,
	&PyGetSetDescr_Type,
	&PyInstanceMethod_Type,
	&PyLazyImport_Type,
	&PyListIter_Type,
	&PyListRevIter_Type,
	&PyList_Type,
	&PyLongRangeIter_Type,
	&PyLong_Type,
	&PyMap_Type,
	&PyMemberDescr_Type,
	&PyMemoryView_Type,
	&PyMethodDescr_Type,
	&PyMethod_Type,
	&PyModuleDef_Type,
	&PyModule_Type,
	&PyODictIter_Type,
	&PyPickleBuffer_Type,
	&PyProperty_Type,
	&PyRangeIter_Type,
	&PyRange_Type,
	&PyReversed_Type,
	&PySTEntry_Type,
	&PySentinel_Type,
	&PySeqIter_Type,
	&PySetIter_Type,
	&PySet_Type,
	&PySlice_Type,
	&PySuper_Type,
	&PyTraceBack_Type,
	&PyTupleIter_Type,
	&PyTuple_Type,
	&PyUnicodeIter_Type,
	&PyUnicode_Type,
	&PyWrapperDescr_Type,
	&PyZip_Type,
	&Py_GenericAliasType,
	&_PyAnextAwaitable_Type,
	&_PyAsyncGenASend_Type,
	&_PyAsyncGenAThrow_Type,
	&_PyAsyncGenWrappedValue_Type,
	&_PyBufferWrapper_Type,
	&_PyContextTokenMissing_Type,
	&_PyCoroWrapper_Type,
	&_Py_GenericAliasIterType,
	&_PyHamtItems_Type,
	&_PyHamtKeys_Type,
	&_PyHamtValues_Type,
	&_PyHamt_ArrayNode_Type,
	&_PyHamt_BitmapNode_Type,
	&_PyHamt_CollisionNode_Type,
	&_PyHamt_Type,
	&_PyInterpolation_Type,
	&_PyManagedBuffer_Type,
	&_PyMemoryIter_Type,
	&_PyMethodWrapper_Type,
	&_PyNamespace_Type,
	&_PyNone_Type,
	&_PyNotImplemented_Type,
	&_PyTemplate_Type,
	&_PyTemplateIter_Type,
	&_PyUnicodeASCIIIter_Type,
	&_PyUnion_Type,
	&_PyWeakref_CallableProxyType,
	&_PyWeakref_ProxyType,
	&_PyWeakref_RefType,
	&_PyTypeAlias_Type,
	&_PyNoDefault_Type,
	&PyBool_Type,
	&PyCMethod_Type,
	&PyODictItems_Type,
	&PyODictKeys_Type,
	&PyODictValues_Type,
	&PyODict_Type,
	&Int_InfoType,
	&FloatInfoType,
	&ThreadInfoType,
	&Hash_InfoType,
	&AsyncGenHooksType,
	&UnraisableHookArgsType,
	&FlagsType,
	&VersionInfoType,
	&EncodingMapType,
	&PyFieldNameIter_Type,
	&PyFormatterIter_Type,
}

// testinternalcapi_identify_type_slot_wrappers is
// identify_type_slot_wrappers: _PyType_GetSlotWrapperNames of
// Objects/typeobject.c.
func testinternalcapi_identify_type_slot_wrappers(ts *ThreadState, self Value) Value {
	names := PyList_New(0)
	for i := range slotdefs {
		if PyList_Append(ts, names.value(), PyUnicode_FromString(slotdefs[i].name)) < 0 {
			return NULL
		}
	}
	return names.value()
}

// testinternalcapi_type_assign_specific_version_unsafe is
// type_assign_specific_version_unsafe: _PyType_SetVersion of
// Objects/typeobject.c. orochi: there is no table of the types by their
// versions, and no limit of the versions that a type has used.
func testinternalcapi_type_assign_specific_version_unsafe(ts *ThreadState, self Value, args *TupleObject) Value {
	var typ Value
	var version int
	if !PyArg_ParseTuple(ts, args, "Oi:type_assign_specific_version_unsafe", &typ, &version) {
		return NULL
	}
	if !PyType_Check(typ) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a type")
		return NULL
	}
	asType(typ).TpVersionTag = uint32(version)
	return Py_None
}

func testinternalcapi_simple_pending_call(ts *ThreadState, self, callable Value) Value {
	if _PyEval_AddPendingCall(ts.interp, testinternalcapi_pending_callback, callable, 0) < 0 {
		return NULL
	}

	return Py_None
}

func testinternalcapi_vectorcall_nop(ts *ThreadState, callable Value, args []Value,
	kwnames *TupleObject) Value {
	return Py_None
}

func testinternalcapi_set_vectorcall_nop(ts *ThreadState, self, fn Value) Value {
	if !PyFunction_Check(fn) {
		PyErr_SetString(ts, PyExc_TypeError, "expected function")
		return NULL
	}

	asFunction(fn).withRare().vectorcall = testinternalcapi_vectorcall_nop
	return Py_None
}

func testinternalcapi_pyerr_setkeyerror(ts *ThreadState, self, arg Value) Value {
	// Test that _PyErr_SetKeyError() overrides the current exception
	// if an exception is set
	PyErr_NoMemory(ts)

	_PyErr_SetKeyError(ts, arg)

	return NULL
}

/* Self interrupting context manager */

type SelfInterruptingContextManagerObject struct {
	Object
	within int
}

func testinternalcapi_new_self_interrupting(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	self := &SelfInterruptingContextManagerObject{Object: Object{ObType: typ}}
	return valueOf(self)
}

func testinternalcapi_self_interrupting_enter(ts *ThreadState, op Value) Value {
	cast[SelfInterruptingContextManagerObject](op.O).within = 1
	ki := typeValue(PyExc_KeyboardInterrupt)
	ts.asyncExc.Swap(&ki)
	_Py_set_eval_breaker_bit(ts, _PY_ASYNC_EXCEPTION_BIT)

	return op
}

func testinternalcapi_self_interrupting_within(ts *ThreadState, op Value) Value {
	return PyBool_FromLong(cast[SelfInterruptingContextManagerObject](op.O).within != 0)
}

func testinternalcapi_self_interrupting_exit(ts *ThreadState, op Value, args *TupleObject) Value {
	cast[SelfInterruptingContextManagerObject](op.O).within = 0
	return Py_None
}

var SelfInterruptingContextManager_Type TypeObject

var testinternalcapi_module_functions = []PyMethodDef{
	{MlName: "get_configs", MlMeth: methNoargs(testinternalcapi_get_configs), MlFlags: METH_NOARGS},
	{MlName: "get_c_recursion_remaining", MlMeth: methNoargs(testinternalcapi_get_c_recursion_remaining), MlFlags: METH_NOARGS},
	{MlName: "get_recursion_depth", MlMeth: methNoargs(testinternalcapi_get_recursion_depth), MlFlags: METH_NOARGS},
	{MlName: "stop_the_world", MlMeth: methVarargs(testinternalcapi_stop_the_world), MlFlags: METH_VARARGS, MlDoc: testinternalcapi_stop_the_world_doc},
	{MlName: "test_stop_the_world", MlMeth: methNoargs(testinternalcapi_test_stop_the_world), MlFlags: METH_NOARGS},
	{MlName: "get_jit_code_ranges", MlMeth: methNoargs(testinternalcapi_get_jit_code_ranges), MlFlags: METH_NOARGS},
	{MlName: "get_jit_backend", MlMeth: methNoargs(testinternalcapi_get_jit_backend), MlFlags: METH_NOARGS},
	{MlName: "test_bit_length", MlMeth: methNoargs(testinternalcapi_test_bit_length), MlFlags: METH_NOARGS},
	{MlName: "test_edit_cost", MlMeth: methNoargs(testinternalcapi_test_edit_cost), MlFlags: METH_NOARGS},
	{MlName: "test_bytes_find", MlMeth: methNoargs(testinternalcapi_test_bytes_find), MlFlags: METH_NOARGS},
	{MlName: "normalize_path", MlMeth: methO(testinternalcapi_normalize_path), MlFlags: METH_O},
	{MlName: "get_getpath_codeobject", MlMeth: methNoargs(testinternalcapi_get_getpath_codeobject), MlFlags: METH_NOARGS},
	{MlName: "EncodeLocaleEx", MlMeth: methVarargs(testinternalcapi_encode_locale_ex), MlFlags: METH_VARARGS},
	{MlName: "DecodeLocaleEx", MlMeth: methVarargs(testinternalcapi_decode_locale_ex), MlFlags: METH_VARARGS},
	{MlName: "compiler_cleandoc", MlMeth: methFastcallKw(_testinternalcapi_compiler_cleandoc), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _testinternalcapi_compiler_cleandoc__doc__},
	{MlName: "get_interp_settings", MlMeth: methVarargs(testinternalcapi_get_interp_settings), MlFlags: METH_VARARGS},
	{MlName: "clear_extension", MlMeth: methVarargs(testinternalcapi_clear_extension), MlFlags: METH_VARARGS},
	{MlName: "iframe_getcode", MlMeth: methO(testinternalcapi_iframe_getcode), MlFlags: METH_O},
	{MlName: "iframe_getline", MlMeth: methO(testinternalcapi_iframe_getline), MlFlags: METH_O},
	{MlName: "iframe_getlasti", MlMeth: methO(testinternalcapi_iframe_getlasti), MlFlags: METH_O},
	{MlName: "code_returns_only_none", MlMeth: methO(testinternalcapi_code_returns_only_none), MlFlags: METH_O},
	{MlName: "get_co_framesize", MlMeth: methO(testinternalcapi_get_co_framesize), MlFlags: METH_O},
	{MlName: "get_co_localskinds", MlMeth: methO(testinternalcapi_get_co_localskinds), MlFlags: METH_O},
	{MlName: "get_code_var_counts", MlMeth: methVarargsKw(testinternalcapi_get_code_var_counts), MlFlags: METH_VARARGS | METH_KEYWORDS},
	{MlName: "verify_stateless_code", MlMeth: methVarargsKw(testinternalcapi_verify_stateless_code), MlFlags: METH_VARARGS | METH_KEYWORDS},
	{MlName: "pending_threadfunc", MlMeth: methVarargsKw(testinternalcapi_pending_threadfunc), MlFlags: METH_VARARGS | METH_KEYWORDS},
	{MlName: "pending_identify", MlMeth: methVarargs(testinternalcapi_pending_identify), MlFlags: METH_VARARGS},
	{MlName: "test_tstate_capi", MlMeth: methNoargs(testinternalcapi_test_tstate_capi), MlFlags: METH_NOARGS},
	{MlName: "_PyUnicode_TransformDecimalAndSpaceToASCII", MlMeth: methO(testinternalcapi_unicode_transformdecimalandspacetoascii), MlFlags: METH_O},
	{MlName: "hamt", MlMeth: methNoargs(testinternalcapi_new_hamt), MlFlags: METH_NOARGS},
	{MlName: "dict_getitem_knownhash", MlMeth: methVarargs(testinternalcapi_dict_getitem_knownhash), MlFlags: METH_VARARGS},
	{MlName: "create_interpreter", MlMeth: methVarargsKw(testinternalcapi_create_interpreter), MlFlags: METH_VARARGS | METH_KEYWORDS},
	{MlName: "destroy_interpreter", MlMeth: methVarargsKw(testinternalcapi_destroy_interpreter), MlFlags: METH_VARARGS | METH_KEYWORDS},
	{MlName: "exec_interpreter", MlMeth: methVarargsKw(testinternalcapi_exec_interpreter), MlFlags: METH_VARARGS | METH_KEYWORDS},
	{MlName: "run_in_subinterp_with_config", MlMeth: methVarargsKw(testinternalcapi_run_in_subinterp_with_config), MlFlags: METH_VARARGS | METH_KEYWORDS},
	{MlName: "normalize_interp_id", MlMeth: methO(testinternalcapi_normalize_interp_id), MlFlags: METH_O},
	{MlName: "next_interpreter_id", MlMeth: methNoargs(testinternalcapi_next_interpreter_id), MlFlags: METH_NOARGS},
	{MlName: "unused_interpreter_id", MlMeth: methNoargs(testinternalcapi_unused_interpreter_id), MlFlags: METH_NOARGS},
	{MlName: "interpreter_exists", MlMeth: methO(testinternalcapi_interpreter_exists), MlFlags: METH_O},
	{MlName: "get_interpreter_refcount", MlMeth: methO(testinternalcapi_get_interpreter_refcount), MlFlags: METH_O},
	{MlName: "link_interpreter_refcount", MlMeth: methO(testinternalcapi_link_interpreter_refcount), MlFlags: METH_O},
	{MlName: "unlink_interpreter_refcount", MlMeth: methO(testinternalcapi_unlink_interpreter_refcount), MlFlags: METH_O},
	{MlName: "interpreter_refcount_linked", MlMeth: methO(testinternalcapi_interpreter_refcount_linked), MlFlags: METH_O},
	{MlName: "get_crossinterp_data", MlMeth: methVarargsKw(testinternalcapi_get_crossinterp_data), MlFlags: METH_VARARGS | METH_KEYWORDS},
	{MlName: "restore_crossinterp_data", MlMeth: methVarargs(testinternalcapi_restore_crossinterp_data), MlFlags: METH_VARARGS},
	{MlName: "test_long_numbits", MlMeth: methNoargs(testinternalcapi_test_long_numbits), MlFlags: METH_NOARGS,
		MlDoc: "test_long_numbits($module, /)\n--\n\n"},
	{MlName: "has_inline_values", MlMeth: methO(testinternalcapi_has_inline_values), MlFlags: METH_O},
	{MlName: "has_split_table", MlMeth: methO(testinternalcapi_has_split_table), MlFlags: METH_O},
	{MlName: "gh_119213_getargs", MlMeth: methFastcallKw(gh_119213_getargs), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: gh_119213_getargs__doc__},
	{MlName: "get_static_builtin_types", MlMeth: methNoargs(testinternalcapi_get_static_builtin_types), MlFlags: METH_NOARGS},
	{MlName: "identify_type_slot_wrappers", MlMeth: methNoargs(testinternalcapi_identify_type_slot_wrappers), MlFlags: METH_NOARGS},
	{MlName: "get_next_dict_keys_version", MlMeth: methNoargs(get_next_dict_keys_version), MlFlags: METH_NOARGS, MlDoc: get_next_dict_keys_version__doc__},
	{MlName: "type_assign_specific_version_unsafe", MlMeth: methVarargs(testinternalcapi_type_assign_specific_version_unsafe), MlFlags: METH_VARARGS},
	{MlName: "simple_pending_call", MlMeth: methO(testinternalcapi_simple_pending_call), MlFlags: METH_O},
	{MlName: "set_vectorcall_nop", MlMeth: methO(testinternalcapi_set_vectorcall_nop), MlFlags: METH_O},
	{MlName: "_pyerr_setkeyerror", MlMeth: methO(testinternalcapi_pyerr_setkeyerror), MlFlags: METH_O},
}

/* initialization function */

func testinternalcapi_module_exec(ts *ThreadState, module Value) int {
	for _, c := range []struct {
		name  string
		value int64
	}{
		// orochi: the sizes of C's structures in a 64-bit build with the
		// GIL, from which sys.getsizeof counts in orochi too.
		{"SIZEOF_PYGC_HEAD", 16},
		{"SIZEOF_MANAGED_PRE_HEADER", 16},
		{"SIZEOF_PYOBJECT", 16},
		{"SIZEOF_TIME_T", 8},
		// orochi: C's values. orochi's caches fill after no more calls.
		{"SPECIALIZATION_THRESHOLD", 2}, // ADAPTIVE_WARMUP_VALUE + 1
		{"SPECIALIZATION_COOLDOWN", 53}, // ADAPTIVE_COOLDOWN_VALUE + 1
		// orochi: there is no optimizer; test_capi.test_opt imports these.
		{"TIER2_THRESHOLD", 4002},        // JUMP_BACKWARD_INITIAL_VALUE + 2
		{"TIER2_RESUME_THRESHOLD", 8192}, // RESUME_INITIAL_VALUE + 2
		{"SHARED_KEYS_MAX_SIZE", SHARED_KEYS_MAX_SIZE},
		{"_PY_NSMALLPOSINTS", _PY_NSMALLPOSINTS},
		{"_Py_MAX_UNICODE", MAX_UNICODE},
	} {
		if PyModule_AddIntConstant(ts, module, c.name, c.value) < 0 {
			return -1
		}
	}
	if PyModule_AddObjectRef(ts, module, "SelfInterruptingContextManager",
		typeValue(&SelfInterruptingContextManager_Type)) < 0 {
		return -1
	}
	return 0
}

func init() {
	SelfInterruptingContextManager_Type = TypeObject{
		TpName:      "_testcapi.SelfInterruptingContextManager",
		TpBasicsize: 24, // sizeof(SelfInterruptingContextManagerObject)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE,
		TpNew:       testinternalcapi_new_self_interrupting,
		TpMethods: []PyMethodDef{
			{MlName: "__enter__", MlMeth: methNoargs(testinternalcapi_self_interrupting_enter), MlFlags: METH_NOARGS},
			{MlName: "within", MlMeth: methNoargs(testinternalcapi_self_interrupting_within), MlFlags: METH_NOARGS},
			{MlName: "__exit__", MlMeth: methVarargs(testinternalcapi_self_interrupting_exit), MlFlags: METH_VARARGS},
		},
		layout: layoutOf[SelfInterruptingContextManagerObject](0),
	}
	registerStaticType(&SelfInterruptingContextManager_Type)

	testinternalcapi_module.add(testinternalcapi_module_functions, testinternalcapi_module_exec)
}
