// Translates Modules/getpath.c of CPython 3.15.3: the helper functions
// and the glue that evaluates the frozen Modules/getpath.py to compute
// the path configuration. getpath.py itself is internal/frozen/lib's
// unmodified copy. The build constants are the string variables of
// getpathdefs_*.go, which -ldflags -X can set.
//
// orochi: how this differs from CPython:
//   - CPython freezes marshaled bytecode (_Py_M__getpath) and unmarshals
//     it for every call. orochi embeds the source in internal/frozen
//     and compiles it as "<frozen getpath>"; the compiled code is not
//     cached in the frozen-module table, because getpath is not an
//     importable module.
//   - Paths are generalized UTF-8 strings (initconfig.go). stat() and
//     the other file operations are Go's os package rather than the C
//     library's; on darwin and linux the paths are encoded with
//     Py_EncodeLocale, so non-UTF-8 bytes survive as in CPython.
//   - realpath() follows a chain of symbolic links with os.Readlink on
//     Windows too, where CPython uses GetFinalPathNameByHandleW. The
//     Windows registry (winreg) is None, as it is on POSIX; the Windows
//     branches of getpath.py that need it cannot find an installation.
//   - The C library's stderr is the run's configured standard error.
//   - There is no Py_SetPath, Py_SetProgramName or Py_SetPythonHome, so
//     py_setpath is always None and the global path configuration of
//     Python/pathconfig.c does not exist.
//   - WITH_NEXT_FRAMEWORK is 0: orochi is never a macOS framework
//     build.

package vm

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/i2y/orochi/internal/frozen"
)

/* HELPER FUNCTIONS for getpath.py */

// getpathParseStr parses the one str argument of a helper function.
func getpathParseStr(ts *ThreadState, args *TupleObject) (path Value, ok bool) {
	if !PyArg_ParseTuple(ts, args, "U", &path) {
		return NULL, false
	}
	return path, true
}

// getpath_abspath makes relative paths absolute against the current
// directory.
func getpath_abspath(ts *ThreadState, self Value, args *TupleObject) Value {
	pathobj, ok := getpathParseStr(ts, args)
	if !ok {
		return NULL
	}
	path := PyUnicode_AsUTF8(asStr(pathobj))
	abs, ok := _Py_abspath(ts.interp.config.runtime, _Py_normpath(path))
	if !ok {
		PyErr_SetString(ts, PyExc_OSError, "failed to make path absolute")
		return NULL
	}
	return PyUnicode_FromString(abs)
}

// getpath_basename returns the filename of path.
func getpath_basename(ts *ThreadState, self Value, args *TupleObject) Value {
	path, ok := getpathParseStr(ts, args)
	if !ok {
		return NULL
	}
	end := PyUnicode_GET_LENGTH(asStr(path))
	pos := PyUnicode_FindChar(asStr(path), SEP, 0, end, -1)
	if pos < 0 {
		return path
	}
	substr := PyUnicode_Substring(asStr(path), pos+1, end)
	if substr == nil {
		return NULL
	}
	return substr.value()
}

// getpath_dirname returns the directory name of path.
func getpath_dirname(ts *ThreadState, self Value, args *TupleObject) Value {
	path, ok := getpathParseStr(ts, args)
	if !ok {
		return NULL
	}
	end := PyUnicode_GET_LENGTH(asStr(path))
	pos := PyUnicode_FindChar(asStr(path), SEP, 0, end, -1)
	if pos < 0 {
		return unicode_empty.value()
	}
	substr := PyUnicode_Substring(asStr(path), 0, pos)
	if substr == nil {
		return NULL
	}
	return substr.value()
}

// getpath_isabs reports whether path is absolute.
func getpath_isabs(ts *ThreadState, self Value, args *TupleObject) Value {
	pathobj, ok := getpathParseStr(ts, args)
	if !ok {
		return NULL
	}
	return PyBool_FromLong(_Py_isabs(PyUnicode_AsUTF8(asStr(pathobj))))
}

// getpath_hassuffix reports whether path has suffix (case-insensitively
// on Windows).
func getpath_hassuffix(ts *ThreadState, self Value, args *TupleObject) Value {
	var pathobj, suffixobj Value
	if !PyArg_ParseTuple(ts, args, "UU", &pathobj, &suffixobj) {
		return NULL
	}
	if MS_WINDOWS {
		path := PyUnicode_AsUTF8(asStr(pathobj))
		suffix := PyUnicode_AsUTF8(asStr(suffixobj))
		return PyBool_FromLong(len(suffix) <= len(path) && strings.EqualFold(path[len(path)-len(suffix):], suffix))
	}
	match := PyUnicode_Tailmatch(ts, pathobj, suffixobj, 0, maxSsize, 1)
	if match < 0 {
		return NULL
	}
	return PyBool_FromLong(match != 0)
}

// getpathStat stats the path of pathobj, encoded as the file system
// encoding encodes it.
func getpathStat(ts *ThreadState, pathobj Value) (os.FileInfo, bool) {
	path := Py_EncodeLocale(ts.interp.config.runtime, PyUnicode_AsUTF8(asStr(pathobj)), nil)
	if path == nil {
		return nil, false
	}
	st, err := os.Stat(*path)
	return st, err == nil
}

// getpath_isdir reports whether path exists and is a directory.
func getpath_isdir(ts *ThreadState, self Value, args *TupleObject) Value {
	pathobj, ok := getpathParseStr(ts, args)
	if !ok {
		return NULL
	}
	st, ok := getpathStat(ts, pathobj)
	if ok {
		return PyBool_FromLong(st.IsDir())
	}
	path := PyUnicode_AsUTF8(asStr(pathobj))
	return PyBool_FromLong(embeddedVirtualIsDir(&ts.interp.config.PyConfig, path))
}

// getpath_isfile reports whether path exists and is a file.
func getpath_isfile(ts *ThreadState, self Value, args *TupleObject) Value {
	pathobj, ok := getpathParseStr(ts, args)
	if !ok {
		return NULL
	}
	st, ok := getpathStat(ts, pathobj)
	if ok {
		if MS_WINDOWS {
			return PyBool_FromLong(!st.IsDir())
		}
		return PyBool_FromLong(st.Mode().IsRegular())
	}
	path := PyUnicode_AsUTF8(asStr(pathobj))
	return PyBool_FromLong(embeddedVirtualIsFile(&ts.interp.config.PyConfig, path))
}

// getpath_isxfile reports whether path exists and is an executable file.
func getpath_isxfile(ts *ThreadState, self Value, args *TupleObject) Value {
	pathobj, ok := getpathParseStr(ts, args)
	if !ok {
		return NULL
	}
	st, ok := getpathStat(ts, pathobj)
	if !ok {
		return Py_False
	}
	if MS_WINDOWS {
		path := PyUnicode_AsUTF8(asStr(pathobj))
		return PyBool_FromLong(!st.IsDir() && len(path) >= 4 && strings.EqualFold(path[len(path)-4:], ".exe"))
	}
	return PyBool_FromLong(st.Mode().IsRegular() && st.Mode()&0111 != 0)
}

// getpath_joinpath_go joins the paths a and b with SEP, starting over at
// b when it is absolute: the two-part case of joinpath().
func getpath_joinpath_go(a, b string) string {
	if _Py_isabs(b) || a == "" {
		return b
	}
	if len(a) > 1 && a[len(a)-1] != SEP {
		return a + string(SEP) + b
	}
	return a + b
}

// getpath_joinpath combines paths.
func getpath_joinpath(ts *ThreadState, self Value, args *TupleObject) Value {
	n := PyTuple_GET_SIZE(args)
	if n == 0 {
		return unicode_empty.value()
	}
	parts := make([]string, n)
	hasPart := make([]bool, n)
	first := 0
	for i := 0; i < n; i++ {
		s := PyTuple_GET_ITEM(args, i)
		if Is(s, Py_None) {
			continue
		}
		if !PyUnicode_Check(s) {
			PyErr_SetString(ts, PyExc_TypeError, "all arguments to joinpath() must be str or None")
			return NULL
		}
		parts[i] = PyUnicode_AsUTF8(asStr(s))
		hasPart[i] = true
		if _Py_isabs(parts[i]) {
			first = i
		}
	}

	final := ""
	for i := first; i < n; i++ {
		if !hasPart[i] {
			continue
		}
		if final == "" {
			final = parts[i]
		} else {
			final = getpath_joinpath_go(final, parts[i])
		}
	}
	return PyUnicode_FromString(_Py_normpath(final))
}

// getpathOSError returns the exception for a failed file operation.
func getpathOSError(ts *ThreadState, err error) Value {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return PyErr_SetFromErrno(ts, PyExc_OSError, int(errno))
	}
	PyErr_SetString(ts, PyExc_OSError, err.Error())
	return NULL
}

// getpath_readlines returns a list of each line of text in the UTF-8
// encoded file path.
func getpath_readlines(ts *ThreadState, self Value, args *TupleObject) Value {
	pathobj, ok := getpathParseStr(ts, args)
	if !ok {
		return NULL
	}
	path := Py_EncodeLocale(ts.interp.config.runtime, PyUnicode_AsUTF8(asStr(pathobj)), nil)
	if path == nil {
		PyErr_NoMemory(ts)
		return NULL
	}
	fp, err := os.Open(*path)
	if err != nil {
		return getpathOSError(ts, err)
	}
	const maxFile = 32 * 1024
	buffer, err := io.ReadAll(io.LimitReader(fp, maxFile))
	fp.Close()
	if err != nil {
		return getpathOSError(ts, err)
	}
	r := PyList_New(0).value()
	if len(buffer) == 0 {
		return r
	}
	if len(buffer) >= maxFile {
		PyErr_SetString(ts, PyExc_MemoryError,
			"cannot read file larger than 32KB during initialization")
		return NULL
	}
	wbuffer := PyUnicode_DecodeUTF8(ts, string(buffer), cstr("surrogateescape"))
	if wbuffer.IsNULL() {
		return NULL
	}

	text := asStr(wbuffer)
	length := PyUnicode_GET_LENGTH(text)
	p1 := 0
	for {
		p2 := PyUnicode_FindChar(text, '\n', p1, length, 1)
		if p2 < 0 {
			break
		}
		cb := p2 - p1
		for cb >= 0 {
			ch := PyUnicode_READ_CHAR(text, p1+cb)
			if ch != '\n' && ch != '\r' {
				break
			}
			cb--
		}
		lineLen := 0
		if cb >= 0 {
			lineLen = cb + 1
		}
		u := PyUnicode_Substring(text, p1, p1+lineLen)
		if u == nil || PyList_Append(ts, r, u.value()) < 0 {
			return NULL
		}
		p1 = p2 + 1
	}
	if p1 < length {
		u := PyUnicode_Substring(text, p1, length)
		if u == nil || PyList_Append(ts, r, u.value()) < 0 {
			return NULL
		}
	}
	return r
}

// getpath_noreadlines is getpath_readlines where no file exists
// (PyConfig.NoPathFiles).
func getpath_noreadlines(ts *ThreadState, self Value, args *TupleObject) Value {
	return PyErr_SetFromErrno(ts, PyExc_OSError, int(syscall.ENOENT))
}

var getpathNoreadlinesMethod = PyMethodDef{MlName: "readlines", MlMeth: methVarargs(getpath_noreadlines), MlFlags: METH_VARARGS}

// getpath_realpath resolves symlinks in path. As CPython's HAVE_READLINK
// implementation, it resolves the final component and does not resolve
// the other path segments.
func getpath_realpath(ts *ThreadState, self Value, args *TupleObject) Value {
	pathobj, ok := getpathParseStr(ts, args)
	if !ok {
		return NULL
	}
	path := PyUnicode_AsUTF8(asStr(pathobj))
	nlink := 0
	for {
		cpath := Py_EncodeLocale(ts.interp.config.runtime, path, nil)
		if cpath == nil {
			PyErr_NoMemory(ts)
			return NULL
		}
		link, err := os.Readlink(*cpath)
		if err != nil {
			return PyUnicode_FromString(path)
		}
		resolved := Py_DecodeLocale(ts.interp.config.runtime, link)
		if _Py_isabs(resolved) {
			path = resolved
		} else {
			if s := strings.LastIndexByte(path, SEP); s >= 0 {
				path = path[:s]
			}
			path = _Py_normpath(getpath_joinpath_go(path, resolved))
		}
		nlink++
		// 40 is the Linux kernel 4.2 limit.
		if nlink >= 40 {
			PyErr_SetString(ts, PyExc_OSError, "maximum number of symbolic links reached")
			return NULL
		}
	}
}

// getpathMethods are the helper functions of getpath.py.
var getpathMethods = []PyMethodDef{
	{MlName: "abspath", MlMeth: methVarargs(getpath_abspath), MlFlags: METH_VARARGS},
	{MlName: "basename", MlMeth: methVarargs(getpath_basename), MlFlags: METH_VARARGS},
	{MlName: "dirname", MlMeth: methVarargs(getpath_dirname), MlFlags: METH_VARARGS},
	{MlName: "hassuffix", MlMeth: methVarargs(getpath_hassuffix), MlFlags: METH_VARARGS},
	{MlName: "isabs", MlMeth: methVarargs(getpath_isabs), MlFlags: METH_VARARGS},
	{MlName: "isdir", MlMeth: methVarargs(getpath_isdir), MlFlags: METH_VARARGS},
	{MlName: "isfile", MlMeth: methVarargs(getpath_isfile), MlFlags: METH_VARARGS},
	{MlName: "isxfile", MlMeth: methVarargs(getpath_isxfile), MlFlags: METH_VARARGS},
	{MlName: "joinpath", MlMeth: methVarargs(getpath_joinpath), MlFlags: METH_VARARGS},
	{MlName: "readlines", MlMeth: methVarargs(getpath_readlines), MlFlags: METH_VARARGS},
	{MlName: "realpath", MlMeth: methVarargs(getpath_realpath), MlFlags: METH_VARARGS},
}

/* Two implementations of warn() to use depending on whether warnings
   are enabled or not. */

// getpath_warn prints a warning.
func getpath_warn(ts *ThreadState, self Value, args *TupleObject) Value {
	msgobj, ok := getpathParseStr(ts, args)
	if !ok {
		return NULL
	}
	msg, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(msgobj))
	if !ok {
		return NULL
	}
	if runtime := ts.interp.config.runtime; runtime != nil && runtime.stderr != nil {
		fmt.Fprintln(cStdioWriter(runtime, runtime.stderr), msg)
	}
	return Py_None
}

// getpath_nowarn ignores a warning.
func getpath_nowarn(ts *ThreadState, self Value, args *TupleObject) Value {
	return Py_None
}

var getpathWarnMethod = PyMethodDef{MlName: "warn", MlMeth: methVarargs(getpath_warn), MlFlags: METH_VARARGS}
var getpathNowarnMethod = PyMethodDef{MlName: "warn", MlMeth: methVarargs(getpath_nowarn), MlFlags: METH_VARARGS}

// funcs_to_dict adds the helper functions to dict.
func funcs_to_dict(ts *ThreadState, dict Value, config *PyConfig) int {
	for i := range getpathMethods {
		m := &getpathMethods[i]
		if config.NoPathFiles && m.MlName == getpathNoreadlinesMethod.MlName {
			m = &getpathNoreadlinesMethod
		}
		f := PyCFunction_NewEx(m, NULL, NULL)
		if f.IsNULL() {
			return 0
		}
		if PyDict_SetItemString(ts, dict, m.MlName, f) < 0 {
			return 0
		}
	}
	m := &getpathNowarnMethod
	if config.PathconfigWarnings != 0 {
		m = &getpathWarnMethod
	}
	f := PyCFunction_NewEx(m, NULL, NULL)
	if f.IsNULL() {
		return 0
	}
	if PyDict_SetItemString(ts, dict, m.MlName, f) < 0 {
		return 0
	}
	return 1
}

// decode_to_dict decodes s and stores it in dict under key.
func decode_to_dict(ts *ThreadState, dict Value, key string, s *string) bool {
	var v Value
	if s == nil || *s == "" {
		v = Py_None
	} else {
		v = PyUnicode_FromString(*s)
	}
	if v.IsNULL() {
		return false
	}
	return PyDict_SetItemString(ts, dict, key, v) >= 0
}

// decode_to_dict_str stores the non-NULL string s in dict under key.
func decode_to_dict_str(ts *ThreadState, dict Value, key, s string) bool {
	v := PyUnicode_FromString(s)
	if v.IsNULL() {
		return false
	}
	return PyDict_SetItemString(ts, dict, key, v) >= 0
}

// decode_to_dict_int stores v in dict under key.
func decode_to_dict_int(ts *ThreadState, dict Value, key string, v int) bool {
	return PyDict_SetItemString(ts, dict, key, PyLong_FromLong(int64(v))) >= 0
}

// env_to_dict stores the environment variable key of config in dict
// under key, or None when it is not set.
func env_to_dict(ts *ThreadState, dict Value, config *PyConfig, key string) bool {
	if config.UseEnvironment == 0 {
		return decode_to_dict(ts, dict, key, nil)
	}
	name := strings.TrimPrefix(key, "ENV_")
	if v, ok := getenv(config.Environ, name); ok {
		return decode_to_dict(ts, dict, key, &v)
	}
	return decode_to_dict(ts, dict, key, nil)
}

// config_to_dict stores config in dict as the member "config".
func config_to_dict(ts *ThreadState, dict Value, config *PyConfig) bool {
	obj := _PyConfig_AsDict(ts, config)
	if obj.IsNULL() {
		return false
	}
	if PyDict_SetItemString(ts, dict, "config", obj) < 0 {
		return false
	}
	return true
}

// getpath_real_executable returns the path of the running program where
// the system tells it (macOS and Windows), else "": real_executable of
// getpath.py, which getpath.c reads with _NSGetExecutablePath and
// GetModuleFileNameW. orochi: Go's os.Executable.
func getpath_real_executable() string {
	if !isApple && !MS_WINDOWS {
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return Py_DecodeLocale(nil, exe)
}

// _Py_Get_Getpath_CodeObject returns the code object of getpath.py.
func _Py_Get_Getpath_CodeObject(ts *ThreadState) Value {
	if data, ok := embeddedMarshaledFrozenCode("getpath"); ok {
		return PyMarshal_ReadTrustedObjectFromString(ts, data, true)
	}
	source, ok := frozen.Source("getpath.py")
	if !ok {
		PyErr_SetString(ts, PyExc_SystemError, "missing frozen getpath.py")
		return NULL
	}
	noteFrozenSourceCompilation()
	return Py_CompileStringObject(ts, source, PyUnicode_FromString("<frozen getpath>"), Py_file_input, nil, 0)
}

// calculate_path_impl calculates the path configuration.
func calculate_path_impl(ts *ThreadState, config *PyConfig) int {
	dict := PyDict_New()
	if dict.IsNULL() {
		return -1
	}

	osName := "posix"
	if MS_WINDOWS {
		osName = "nt"
	} else if isApple {
		osName = "darwin"
	}
	withNextFramework := 0
	realExecutable := getpath_real_executable()
	library := (*string)(nil)
	executableDir := (*string)(nil)
	pySetPath := (*string)(nil)

	if !decode_to_dict_str(ts, dict, "os_name", osName) ||
		!decode_to_dict_int(ts, dict, "WITH_NEXT_FRAMEWORK", withNextFramework) ||
		!decode_to_dict(ts, dict, "PREFIX", &PREFIX) ||
		!decode_to_dict(ts, dict, "EXEC_PREFIX", &EXEC_PREFIX) ||
		!decode_to_dict(ts, dict, "PYTHONPATH", &PYTHONPATH) ||
		!decode_to_dict(ts, dict, "VPATH", &VPATH) ||
		!decode_to_dict_str(ts, dict, "PLATLIBDIR", PLATLIBDIR) ||
		!decode_to_dict(ts, dict, "PYDEBUGEXT", &PYDEBUGEXT) ||
		!decode_to_dict_int(ts, dict, "VERSION_MAJOR", PY_MAJOR_VERSION) ||
		!decode_to_dict_int(ts, dict, "VERSION_MINOR", PY_MINOR_VERSION) ||
		!decode_to_dict(ts, dict, "PYWINVER", &PYWINVER) ||
		!decode_to_dict(ts, dict, "EXE_SUFFIX", &EXE_SUFFIX) ||
		!env_to_dict(ts, dict, config, "ENV_PATH") ||
		!env_to_dict(ts, dict, config, "ENV_PYTHONHOME") ||
		!env_to_dict(ts, dict, config, "ENV_PYTHONEXECUTABLE") ||
		!env_to_dict(ts, dict, config, "ENV___PYVENV_LAUNCHER__") ||
		!decode_to_dict(ts, dict, "real_executable", &realExecutable) ||
		!decode_to_dict(ts, dict, "library", library) ||
		!decode_to_dict(ts, dict, "executable_dir", executableDir) ||
		!decode_to_dict(ts, dict, "py_setpath", pySetPath) ||
		!decode_to_dict(ts, dict, "ABI_THREAD", &ABI_THREAD) ||
		!decode_to_dict(ts, dict, "winreg", nil) {
		return -1
	}
	if !config_to_dict(ts, dict, config) {
		return -1
	}
	if funcs_to_dict(ts, dict, config) == 0 {
		return -1
	}
	builtins := PyEval_GetBuiltins(ts)
	if builtins.IsNULL() {
		return -1
	}
	if PyDict_SetItemString(ts, dict, "__builtins__", builtins) < 0 {
		return -1
	}

	co := _Py_Get_Getpath_CodeObject(ts)
	if co.IsNULL() {
		return -1
	}
	r := PyEval_EvalCode(ts, co, asDict(dict), dict)
	if r.IsNULL() {
		return -1
	}

	configDict := PyDict_GetItemString(ts, dict, "config")
	if configDict.IsNULL() {
		return -1
	}
	return _PyConfig_FromDict(ts, config, configDict)
}

// calculate_path calculates the path configuration with ts, the thread
// state of the interpreter whose configuration it is.
func calculate_path(ts *ThreadState, config *PyConfig) PyStatus {
	if calculate_path_impl(ts, config) < 0 {
		PyErr_FormatUnraisable(ts, "Exception ignored in getpath calculation")
		return _PyStatus_ERR("error in getpath calculation")
	}
	return _PyStatus_OK()
}

// _PyConfig_InitPathConfig computes the path configuration of config
// when compute_path_config is set, with ts, the thread state of the
// interpreter whose configuration it is. orochi: there is no current
// thread state: the caller passes it, nil when there is none.
func _PyConfig_InitPathConfig(ts *ThreadState, config *PyConfig, compute_path_config int) PyStatus {
	status := _PyStatus_OK() // _PyPathConfig_ReadGlobal(config)
	if _PyStatus_EXCEPTION(status) || compute_path_config == 0 {
		return status
	}

	if ts == nil {
		return PyStatus_Error("cannot calculate path configuration without GIL")
	}
	return calculate_path(ts, config)
}
