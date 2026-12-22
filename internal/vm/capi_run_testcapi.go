//go:build testcapi

// Translates Modules/_testcapi/run.c of CPython 3.15.3: the tests of the C
// API that runs and compiles source.
//
// orochi: how this differs from CPython:
//   - The functions without flags or closeit, which are the longer ones with
//     NULL and 0 (PyRun_SimpleFile and PyRun_AnyFile of pythonrun.c, ...), are
//     those here: run_simplefile and run_simplefileexflags differ only in the
//     arguments that they take.
//   - stdin is the C stream of the run (cStdin), which has no descriptor of
//     its own to check.
//   - The interactive functions read a file through a buffer
//     (pythonrun_interactive.go).
//   - The filename NULL of the functions run_file*, with which C's fopen
//     fails, raises OSError with EFAULT.
//   - A NULL source crashes C; run_stringflags raises SystemError.

package vm

import (
	"bufio"
	"io"
	"os"
	"syscall"

	"github.com/i2y/orochi/internal/tokenizer"
)

// testcapi_run_flags returns the flags of a function, or nil without any.
func testcapi_run_flags(cf_flags, cf_feature_version int) *PyCompilerFlags {
	if cf_flags == 0 && cf_feature_version == 0 {
		return nil
	}
	flags := _PyCompilerFlags_INIT()
	if cf_flags != 0 {
		flags.CfFlags = cf_flags
	}
	if cf_feature_version != 0 {
		flags.CfFeatureVersion = cf_feature_version
	}
	return &flags
}

// Test PyRun_String()
func testcapi_run_string(ts *ThreadState, mod Value, args *TupleObject) Value {
	var str string
	var start int
	var globals, locals Value

	if !PyArg_ParseTuple(ts, args, "yi|OO", &str, &start, &globals, &locals) {
		return NULL
	}
	testcapimodule_NULLABLE(&globals)
	testcapimodule_NULLABLE(&locals)

	return PyRun_StringFlags(ts, []byte(str), start, globals, locals, nil)
}

// Test PyRun_StringFlags()
func testcapi_run_stringflags(ts *ThreadState, mod Value, args *TupleObject) Value {
	var str cstring
	var size, start int
	var globals, locals Value
	cf_flags := 0
	cf_feature_version := 0

	if !PyArg_ParseTuple(ts, args, "z#iO|Oii",
		&str, &size, &start, &globals, &locals,
		&cf_flags, &cf_feature_version) {
		return NULL
	}
	testcapimodule_NULLABLE(&globals)
	testcapimodule_NULLABLE(&locals)
	if str.isNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}

	return PyRun_StringFlags(ts, []byte(testcapi_strz(str.s)), start, globals, locals,
		testcapi_run_flags(cf_flags, cf_feature_version))
}

// testcapi_run_open is open_file: it returns the file filename, or C's stdin
// for "<stdin>", for which it clears *closeit, or nil with an exception.
func testcapi_run_open(ts *ThreadState, filename Value, closeit *int) io.Reader {
	if PyUnicode_Check(filename) && PyUnicode_EqualToUTF8(filename, "<stdin>") {
		*closeit = 0 // override closeit
		return cStdin(ts.interp.config.runtime)
	}
	if f := testcapimodule_fopen(ts, filename, "r"); f != nil {
		return f
	}
	return nil
}

// testcapi_run_close is close_fd: it checks that the file is closed with
// closeit, unless failed is set, and open without, and closes it.
func testcapi_run_close(ts *ThreadState, fp io.Reader, closeit int, failed bool) int {
	f, ok := fp.(*os.File)
	if !ok {
		return 0 // stdin
	}
	_, err := f.Stat()
	valid := err == nil // _Py_IsValidFD
	if closeit != 0 && !failed && valid {
		PyErr_SetString(ts, PyExc_AssertionError, "File was not closed after execution")
		f.Close()
		return -1
	}
	if closeit == 0 && !valid {
		PyErr_SetString(ts, PyExc_AssertionError, "Bad file descriptor after execution")
		return -1
	}
	if closeit == 0 {
		f.Close()
	}
	return 0
}

// testcapi_run_fp returns the METH_VARARGS function name(open_filename,
// filename, ...), whose format is format, "Oy" and what it has of closeit and
// cf_flags. It opens a file and returns the result of run, whose filename is
// a string for a format with y, and an object for one with O.
func testcapi_run_fp(name, format string, run func(ts *ThreadState, fp io.Reader, filename string, filename_obj Value, closeit int, pflags *PyCompilerFlags) int) PyMethodDef {
	return PyMethodDef{MlName: name, MlFlags: METH_VARARGS,
		MlMeth: testcapimodule_varargsAsserting(func(ts *ThreadState, mod Value, args *TupleObject) Value {
			var open_filename, filename_obj Value
			var filename string
			closeit := 0
			cf_flags := 0

			ptrs := []any{&open_filename, &filename}
			if format[1] == 'O' {
				ptrs[1] = &filename_obj
			}
			switch format[2:] {
			case "|i": // cf_flags
				ptrs = append(ptrs, &cf_flags)
			case "|c": // closeit
				ptrs = append(ptrs, &closeit)
			case "|ci": // closeit, cf_flags
				ptrs = append(ptrs, &closeit, &cf_flags)
			}
			if !PyArg_ParseTuple(ts, args, testcapi_run_format(format), ptrs...) {
				return NULL
			}

			fp := testcapi_run_open(ts, open_filename, &closeit)
			if fp == nil {
				return NULL
			}

			res := run(ts, fp, filename, filename_obj, closeit, testcapi_run_flags(cf_flags, 0))
			if testcapi_run_close(ts, fp, closeit, false) < 0 {
				return NULL
			}
			testcapimodule_assert(PyErr_Occurred(ts) == nil, "!PyErr_Occurred()")
			return PyLong_FromLong(int64(res))
		})}
}

// testcapi_run_format returns the format of PyArg_ParseTuple for format,
// which has c for closeit, an int.
func testcapi_run_format(format string) string {
	b := []byte(format)
	for i, c := range b {
		if c == 'c' {
			b[i] = 'i'
		}
	}
	return string(b)
}

// Test PyRun_SimpleFile(), PyRun_SimpleFileEx() and PyRun_SimpleFileExFlags()
func testcapi_run_simplefile(ts *ThreadState, fp io.Reader, filename string, _ Value, closeit int, pflags *PyCompilerFlags) int {
	return PyRun_SimpleFileExFlags(ts, fp, filename, closeit != 0, pflags)
}

// Test PyRun_AnyFile(), PyRun_AnyFileFlags(), PyRun_AnyFileEx() and
// PyRun_AnyFileExFlags()
func testcapi_run_anyfile(ts *ThreadState, fp io.Reader, filename string, _ Value, closeit int, pflags *PyCompilerFlags) int {
	return PyRun_AnyFileExFlags(ts, fp, filename, closeit, pflags)
}

// testcapi_run_buffer returns the reader of the interactive functions for fp.
func testcapi_run_buffer(fp io.Reader) io.Reader {
	return bufio.NewReaderSize(fp, tokenizer.BUFSIZ) // C's stdin is large enough
}

// Test PyRun_InteractiveOne() and PyRun_InteractiveOneFlags()
func testcapi_run_interactiveone(ts *ThreadState, fp io.Reader, filename string, _ Value, _ int, pflags *PyCompilerFlags) int {
	return PyRun_InteractiveOneFlags(ts, testcapi_run_buffer(fp), filename, pflags)
}

// Test PyRun_InteractiveOneObject()
func testcapi_run_interactiveoneobject(ts *ThreadState, fp io.Reader, _ string, filename Value, _ int, pflags *PyCompilerFlags) int {
	return PyRun_InteractiveOneObject(ts, testcapi_run_buffer(fp), filename, pflags)
}

// Test PyRun_InteractiveLoop() and PyRun_InteractiveLoopFlags()
func testcapi_run_interactiveloop(ts *ThreadState, fp io.Reader, filename string, _ Value, _ int, pflags *PyCompilerFlags) int {
	return PyRun_InteractiveLoopFlags(ts, testcapi_run_buffer(fp), filename, pflags)
}

// testcapi_run_file returns the METH_VARARGS function name(filename, start,
// globals, locals, ...), whose format after them is rest, and what it has of
// closeit, cf_flags and cf_feature_version: the tests of PyRun_File(),
// PyRun_FileEx(), PyRun_FileFlags() and PyRun_FileExFlags().
func testcapi_run_file(name, rest string) PyMethodDef {
	return PyMethodDef{MlName: name, MlFlags: METH_VARARGS,
		MlMeth: methVarargs(func(ts *ThreadState, mod Value, args *TupleObject) Value {
			var filename cstring
			var filename_size, start int
			var globals, locals Value
			closeit := 0
			cf_flags := 0
			cf_feature_version := 0

			ptrs := []any{&filename, &filename_size, &start, &globals, &locals}
			switch rest {
			case "c": // closeit
				ptrs = append(ptrs, &closeit)
			case "ii": // cf_flags, cf_feature_version
				ptrs = append(ptrs, &cf_flags, &cf_feature_version)
			case "cii":
				ptrs = append(ptrs, &closeit, &cf_flags, &cf_feature_version)
			}
			if !PyArg_ParseTuple(ts, args, "z#iO|O"+testcapi_run_format(rest), ptrs...) {
				return NULL
			}
			testcapimodule_NULLABLE(&globals)
			testcapimodule_NULLABLE(&locals)
			if filename.isNULL() {
				PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, int(syscall.EFAULT), NULL)
				return NULL
			}
			path := testcapi_strz(filename.s)

			fp := testcapimodule_fopen(ts, PyBytes_FromString(path), "r")
			if fp == nil {
				return NULL
			}

			result := PyRun_FileExFlags(ts, fp, path, start, globals, locals,
				closeit != 0, testcapi_run_flags(cf_flags, cf_feature_version))
			if testcapi_run_close(ts, fp, closeit, result.IsNULL()) < 0 {
				return NULL
			}
			return result
		})}
}

func testcapi_run_simplestring(ts *ThreadState, mod Value, args *TupleObject) Value {
	var str string

	if !PyArg_ParseTuple(ts, args, "y", &str) {
		return NULL
	}

	res := PyRun_SimpleStringFlags(ts, []byte(str), nil)
	testcapimodule_assert(PyErr_Occurred(ts) == nil, "!PyErr_Occurred()")
	return PyLong_FromLong(int64(res))
}

func testcapi_run_simplestringflags(ts *ThreadState, mod Value, args *TupleObject) Value {
	var str string
	cf_flags := 0

	// orochi: C parses the flags into the struct, and does not use them
	if !PyArg_ParseTuple(ts, args, "y|i", &str, &cf_flags) {
		return NULL
	}

	res := PyRun_SimpleStringFlags(ts, []byte(str), nil)
	testcapimodule_assert(PyErr_Occurred(ts) == nil, "!PyErr_Occurred()")
	return PyLong_FromLong(int64(res))
}

// Test Py_CompileStringFlags()
func testcapi_run_compilestringflags(ts *ThreadState, mod Value, args *TupleObject) Value {
	var str, filename string
	var start int
	cf_flags := 0
	cf_feature_version := 0

	if !PyArg_ParseTuple(ts, args, "yyi|ii", &str, &filename, &start,
		&cf_flags, &cf_feature_version) {
		return NULL
	}

	return Py_CompileStringExFlags(ts, []byte(str), filename, start,
		testcapi_run_flags(cf_flags, cf_feature_version), -1)
}

// Test Py_CompileStringExFlags()
func testcapi_run_compilestringexflags(ts *ThreadState, mod Value, args *TupleObject) Value {
	var str, filename string
	var start int
	cf_flags := 0
	cf_feature_version := 0
	optimize := -1

	if !PyArg_ParseTuple(ts, args, "yyi|iii", &str, &filename, &start,
		&cf_flags, &cf_feature_version, &optimize) {
		return NULL
	}

	return Py_CompileStringExFlags(ts, []byte(str), filename, start,
		testcapi_run_flags(cf_flags, cf_feature_version), optimize)
}

// Test Py_CompileStringObject()
func testcapi_run_compilestringobject(ts *ThreadState, mod Value, args *TupleObject) Value {
	var str string
	var filename Value
	var start int
	cf_flags := 0
	cf_feature_version := 0
	optimize := -1

	if !PyArg_ParseTuple(ts, args, "yOi|iii", &str, &filename, &start,
		&cf_flags, &cf_feature_version, &optimize) {
		return NULL
	}

	return Py_CompileStringObject(ts, []byte(str), filename, start,
		testcapi_run_flags(cf_flags, cf_feature_version), optimize)
}

func testcapi_init_run(ts *ThreadState, mod Value) int {
	if PyModule_AddIntConstant(ts, mod, "PyCF_ONLY_AST", PyCF_ONLY_AST) < 0 {
		return -1
	}
	return PyModule_AddIntConstant(ts, mod, "PyCF_IGNORE_COOKIE", PyCF_IGNORE_COOKIE)
}

func init() {
	testcapi_module.add([]PyMethodDef{
		{MlName: "run_string", MlMeth: methVarargs(testcapi_run_string), MlFlags: METH_VARARGS},
		{MlName: "run_stringflags", MlMeth: methVarargs(testcapi_run_stringflags), MlFlags: METH_VARARGS},
		testcapi_run_fp("run_simplefile", "Oy", testcapi_run_simplefile),
		testcapi_run_fp("run_simplefileex", "Oy|c", testcapi_run_simplefile),
		testcapi_run_fp("run_simplefileexflags", "Oy|ci", testcapi_run_simplefile),
		testcapi_run_fp("run_anyfile", "Oy", testcapi_run_anyfile),
		testcapi_run_fp("run_anyfileflags", "Oy|i", testcapi_run_anyfile),
		testcapi_run_fp("run_anyfileex", "Oy|c", testcapi_run_anyfile),
		testcapi_run_fp("run_anyfileexflags", "Oy|ci", testcapi_run_anyfile),
		testcapi_run_fp("run_interactiveone", "Oy", testcapi_run_interactiveone),
		testcapi_run_fp("run_interactiveoneflags", "Oy|i", testcapi_run_interactiveone),
		testcapi_run_fp("run_interactiveoneobject", "OO|i", testcapi_run_interactiveoneobject),
		testcapi_run_file("run_file", ""),
		testcapi_run_file("run_fileex", "c"),
		testcapi_run_file("run_fileflags", "ii"),
		testcapi_run_file("run_fileexflags", "cii"),
		{MlName: "run_simplestring", MlMeth: testcapimodule_varargsAsserting(testcapi_run_simplestring), MlFlags: METH_VARARGS},
		{MlName: "run_simplestringflags", MlMeth: testcapimodule_varargsAsserting(testcapi_run_simplestringflags), MlFlags: METH_VARARGS},
		testcapi_run_fp("run_interactiveloop", "Oy", testcapi_run_interactiveloop),
		testcapi_run_fp("run_interactiveloopflags", "Oy|i", testcapi_run_interactiveloop),
		{MlName: "run_compilestringflags", MlMeth: methVarargs(testcapi_run_compilestringflags), MlFlags: METH_VARARGS},
		{MlName: "run_compilestringexflags", MlMeth: methVarargs(testcapi_run_compilestringexflags), MlFlags: METH_VARARGS},
		{MlName: "run_compilestringobject", MlMeth: methVarargs(testcapi_run_compilestringobject), MlFlags: METH_VARARGS},
	}, testcapi_init_run)
}
