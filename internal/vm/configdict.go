// Translates the _PyConfig_AsDict and _PyConfig_FromDict parts of
// Python/initconfig.c of CPython 3.15.3: the conversion of PyConfig to and
// from a dict, which Modules/getpath.c uses to run Modules/getpath.py.
//
// orochi: PyConfig_Get and PyConfig_Set, which only extension modules call,
// are in capi_config_testcapi.go; the spec table is here for the two internal
// conversions. The global_var column of the table, which ties a member to
// a legacy process-wide variable such as Py_BytesWarningFlag, is left out:
// orochi has no such variables. Reflection reaches the fields of PyConfig, whose Go names
// are CamelCase, by the names in the table. The members of builds that
// orochi is not (Py_STATS, Py_DEBUG and the free-threaded build) have no
// entries, as in initconfig.go. xoptions converts between the -X strings
// and sys._xoptions' dict, as in CPython.

package vm

import (
	"fmt"
	"reflect"
)

// PyConfigMemberType is CPython's enum PyConfigMemberType.
type PyConfigMemberType int

const (
	PyConfig_MEMBER_INT PyConfigMemberType = iota
	PyConfig_MEMBER_UINT
	PyConfig_MEMBER_BOOL
	PyConfig_MEMBER_ULONG
	PyConfig_MEMBER_WSTR
	PyConfig_MEMBER_WSTR_OPT
	PyConfig_MEMBER_WSTR_LIST
)

// PyConfigMemberVisibility is CPython's enum PyConfigMemberVisibility.
type PyConfigMemberVisibility int

const (
	// Option which cannot be get or set by PyConfig_Get() and PyConfig_Set()
	PyConfig_MEMBER_INIT_ONLY PyConfigMemberVisibility = iota
	// Option which cannot be set by PyConfig_Set()
	PyConfig_MEMBER_READ_ONLY
	// Public option: can be get and set by PyConfig_Get() and PyConfig_Set()
	PyConfig_MEMBER_PUBLIC
)

// PyConfigSpec describes a member of PyConfig (CPython's struct
// PyConfigSpec, without the sys attribute of config_get).
type PyConfigSpec struct {
	name       string
	field      string
	typ        PyConfigMemberType
	visibility PyConfigMemberVisibility
}

// SPEC is the entry of member in PYCONFIG_SPEC.
func SPEC(member, field string, typ PyConfigMemberType, visibility PyConfigMemberVisibility) PyConfigSpec {
	return PyConfigSpec{name: member, field: field, typ: typ, visibility: visibility}
}

// PYCONFIG_SPEC is CPython's table. orochi: the sys attribute is not
// here (config_get with use_sys is not translated).
var PYCONFIG_SPEC = []PyConfigSpec{
	// --- Public options -----------

	SPEC("argv", "Argv", PyConfig_MEMBER_WSTR_LIST, PyConfig_MEMBER_PUBLIC),
	SPEC("base_exec_prefix", "BaseExecPrefix", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_PUBLIC),
	SPEC("base_executable", "BaseExecutable", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_PUBLIC),
	SPEC("base_prefix", "BasePrefix", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_PUBLIC),
	SPEC("bytes_warning", "BytesWarning", PyConfig_MEMBER_UINT, PyConfig_MEMBER_PUBLIC),
	SPEC("cpu_count", "CpuCount", PyConfig_MEMBER_INT, PyConfig_MEMBER_PUBLIC),
	SPEC("lazy_imports", "LazyImports", PyConfig_MEMBER_INT, PyConfig_MEMBER_PUBLIC),
	SPEC("exec_prefix", "ExecPrefix", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_PUBLIC),
	SPEC("executable", "Executable", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_PUBLIC),
	SPEC("inspect", "Inspect", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_PUBLIC),
	SPEC("int_max_str_digits", "IntMaxStrDigits", PyConfig_MEMBER_UINT, PyConfig_MEMBER_PUBLIC),
	SPEC("interactive", "Interactive", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_PUBLIC),
	SPEC("module_search_paths", "ModuleSearchPaths", PyConfig_MEMBER_WSTR_LIST, PyConfig_MEMBER_PUBLIC),
	SPEC("optimization_level", "OptimizationLevel", PyConfig_MEMBER_UINT, PyConfig_MEMBER_PUBLIC),
	SPEC("parser_debug", "ParserDebug", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_PUBLIC),
	SPEC("platlibdir", "Platlibdir", PyConfig_MEMBER_WSTR, PyConfig_MEMBER_PUBLIC),
	SPEC("prefix", "Prefix", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_PUBLIC),
	SPEC("pycache_prefix", "PycachePrefix", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_PUBLIC),
	SPEC("quiet", "Quiet", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_PUBLIC),
	SPEC("stdlib_dir", "StdlibDir", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_PUBLIC),
	SPEC("use_environment", "UseEnvironment", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_PUBLIC),
	SPEC("verbose", "Verbose", PyConfig_MEMBER_UINT, PyConfig_MEMBER_PUBLIC),
	SPEC("warnoptions", "Warnoptions", PyConfig_MEMBER_WSTR_LIST, PyConfig_MEMBER_PUBLIC),
	SPEC("write_bytecode", "WriteBytecode", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_PUBLIC),
	SPEC("xoptions", "Xoptions", PyConfig_MEMBER_WSTR_LIST, PyConfig_MEMBER_PUBLIC),

	// --- Read-only options -----------

	SPEC("buffered_stdio", "BufferedStdio", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("check_hash_pycs_mode", "CheckHashPycsMode", PyConfig_MEMBER_WSTR, PyConfig_MEMBER_READ_ONLY),
	SPEC("code_debug_ranges", "CodeDebugRanges", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("configure_c_stdio", "ConfigureCStdio", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("dev_mode", "DevMode", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("dump_refs", "DumpRefs", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("dump_refs_file", "DumpRefsFile", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_READ_ONLY),
	SPEC("faulthandler", "Faulthandler", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("filesystem_encoding", "FilesystemEncoding", PyConfig_MEMBER_WSTR, PyConfig_MEMBER_READ_ONLY),
	SPEC("filesystem_errors", "FilesystemErrors", PyConfig_MEMBER_WSTR, PyConfig_MEMBER_READ_ONLY),
	SPEC("hash_seed", "HashSeed", PyConfig_MEMBER_ULONG, PyConfig_MEMBER_READ_ONLY),
	SPEC("home", "Home", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_READ_ONLY),
	SPEC("thread_inherit_context", "ThreadInheritContext", PyConfig_MEMBER_INT, PyConfig_MEMBER_READ_ONLY),
	SPEC("context_aware_warnings", "ContextAwareWarnings", PyConfig_MEMBER_INT, PyConfig_MEMBER_READ_ONLY),
	SPEC("import_time", "ImportTime", PyConfig_MEMBER_UINT, PyConfig_MEMBER_READ_ONLY),
	SPEC("install_signal_handlers", "InstallSignalHandlers", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("isolated", "Isolated", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	// MS_WINDOWS only in CPython: orochi keeps it on every platform, as
	// PyConfig does (initconfig.go).
	SPEC("legacy_windows_stdio", "LegacyWindowsStdio", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("malloc_stats", "MallocStats", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("pymalloc_hugepages", "PymallocHugepages", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("orig_argv", "OrigArgv", PyConfig_MEMBER_WSTR_LIST, PyConfig_MEMBER_READ_ONLY),
	SPEC("parse_argv", "ParseArgv", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("pathconfig_warnings", "PathconfigWarnings", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("perf_profiling", "PerfProfiling", PyConfig_MEMBER_UINT, PyConfig_MEMBER_READ_ONLY),
	SPEC("remote_debug", "RemoteDebug", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("program_name", "ProgramName", PyConfig_MEMBER_WSTR, PyConfig_MEMBER_READ_ONLY),
	SPEC("run_command", "RunCommand", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_READ_ONLY),
	SPEC("run_filename", "RunFilename", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_READ_ONLY),
	SPEC("run_module", "RunModule", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_READ_ONLY),
	SPEC("safe_path", "SafePath", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("show_ref_count", "ShowRefCount", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("site_import", "SiteImport", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("skip_source_first_line", "SkipSourceFirstLine", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("stdio_encoding", "StdioEncoding", PyConfig_MEMBER_WSTR, PyConfig_MEMBER_READ_ONLY),
	SPEC("stdio_errors", "StdioErrors", PyConfig_MEMBER_WSTR, PyConfig_MEMBER_READ_ONLY),
	SPEC("tracemalloc", "Tracemalloc", PyConfig_MEMBER_UINT, PyConfig_MEMBER_READ_ONLY),
	SPEC("use_frozen_modules", "UseFrozenModules", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("use_hash_seed", "UseHashSeed", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	// __APPLE__ only in CPython: orochi keeps it on every platform, as
	// PyConfig does.
	SPEC("use_system_logger", "UseSystemLogger", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("user_site_directory", "UserSiteDirectory", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),
	SPEC("warn_default_encoding", "WarnDefaultEncoding", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_READ_ONLY),

	// --- Init-only options -----------

	SPEC("_config_init", "ConfigInit", PyConfig_MEMBER_UINT, PyConfig_MEMBER_INIT_ONLY),
	SPEC("_init_main", "InitMain", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_INIT_ONLY),
	SPEC("_install_importlib", "InstallImportlib", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_INIT_ONLY),
	SPEC("_is_python_build", "IsPythonBuild", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_INIT_ONLY),
	SPEC("module_search_paths_set", "ModuleSearchPathsSet", PyConfig_MEMBER_BOOL, PyConfig_MEMBER_INIT_ONLY),
	SPEC("pythonpath_env", "PythonpathEnv", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_INIT_ONLY),
	SPEC("sys_path_0", "SysPath0", PyConfig_MEMBER_WSTR_OPT, PyConfig_MEMBER_INIT_ONLY),
}

// configSpecField returns the field of config that spec describes.
func configSpecField(config *PyConfig, spec PyConfigSpec) reflect.Value {
	field := reflect.ValueOf(config).Elem().FieldByName(spec.field)
	if !field.IsValid() {
		panic(fmt.Sprintf("orochi: PyConfig has no field %s", spec.field))
	}
	return field
}

// config_get returns the value of the member spec of config.
func config_get(ts *ThreadState, config *PyConfig, spec PyConfigSpec) Value {
	field := configSpecField(config, spec)
	switch spec.typ {
	case PyConfig_MEMBER_INT, PyConfig_MEMBER_UINT:
		return PyLong_FromLong(int64(field.Int()))
	case PyConfig_MEMBER_BOOL:
		return PyBool_FromLong(field.Int() != 0)
	case PyConfig_MEMBER_ULONG:
		return PyLong_FromUnsignedLong(field.Uint())
	case PyConfig_MEMBER_WSTR, PyConfig_MEMBER_WSTR_OPT:
		if field.IsNil() {
			return Py_None
		}
		return PyUnicode_FromString(field.Elem().String())
	case PyConfig_MEMBER_WSTR_LIST:
		if spec.name == "xoptions" {
			return _PyConfig_CreateXOptionsDict(ts, config)
		}
		return _PyWideStringList_AsTuple(field.Interface().([]string))
	}
	panic("orochi: bad PyConfig member type")
}

// _PyConfig_AsDict returns config as a dict.
func _PyConfig_AsDict(ts *ThreadState, config *PyConfig) Value {
	dict := PyDict_New()
	if dict.IsNULL() {
		return NULL
	}
	for _, spec := range PYCONFIG_SPEC {
		obj := config_get(ts, config, spec)
		if obj.IsNULL() {
			return NULL
		}
		if PyDict_SetItemString(ts, dict, spec.name, obj) < 0 {
			return NULL
		}
	}
	return dict
}

// config_dict_invalid_type raises the TypeError of a config member of the
// wrong type.
func config_dict_invalid_type(ts *ThreadState, name string) {
	PyErr_Format(ts, PyExc_TypeError, "invalid config type: %s", name)
}

// config_dict_invalid_value raises the ValueError of a bad config member.
func config_dict_invalid_value(ts *ThreadState, name string) {
	PyErr_Format(ts, PyExc_ValueError, "invalid config value: %s", name)
}

// config_dict_get returns the member name of dict, or NULL with an
// exception set: ValueError for a missing member (Python/config_common.h,
// with _config_dict_get in interpconfig.go).
func config_dict_get(ts *ThreadState, dict Value, name string) Value {
	var item Value
	if _config_dict_get(ts, dict, name, &item) < 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_Format(ts, PyExc_ValueError, "missing config key: %s", name)
		}
		return NULL
	}
	return item
}

// config_dict_get_int returns the int member name of dict.
func config_dict_get_int(ts *ThreadState, dict Value, name string, result *int) int {
	item := config_dict_get(ts, dict, name)
	if item.IsNULL() {
		return -1
	}
	value := PyLong_AsInt(ts, item)
	if value == -1 && PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			config_dict_invalid_type(ts, name)
		} else if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			config_dict_invalid_value(ts, name)
		}
		return -1
	}
	*result = value
	return 0
}

// config_dict_get_ulong returns the unsigned long member name of dict.
func config_dict_get_ulong(ts *ThreadState, dict Value, name string, result *uint64) int {
	item := config_dict_get(ts, dict, name)
	if item.IsNULL() {
		return -1
	}
	value := PyLong_AsUnsignedLong(ts, item)
	if value == ^uint64(0) && PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			config_dict_invalid_type(ts, name)
		} else if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			config_dict_invalid_value(ts, name)
		}
		return -1
	}
	*result = value
	return 0
}

// config_dict_get_wstr returns the string member name of dict, nil for
// None.
func config_dict_get_wstr(ts *ThreadState, dict Value, name string, result **string) int {
	item := config_dict_get(ts, dict, name)
	if item.IsNULL() {
		return -1
	}
	if Is(item, Py_None) {
		*result = nil
		return 0
	}
	if !PyUnicode_Check(item) {
		config_dict_invalid_type(ts, name)
		return -1
	}
	str := PyUnicode_AsUTF8(asStr(item))
	*result = &str
	return 0
}

// config_dict_get_wstrlist returns the string list member name of dict.
func config_dict_get_wstrlist(ts *ThreadState, dict Value, name string, result *[]string) int {
	list := config_dict_get(ts, dict, name)
	if list.IsNULL() {
		return -1
	}
	isList := PyList_CheckExact(list)
	if !isList && !PyTuple_CheckExact(list) {
		config_dict_invalid_type(ts, name)
		return -1
	}
	var items []Value
	if isList {
		items = asList(list).ObItem
	} else {
		items = asTuple(list).ObItem
	}
	wstrlist := make([]string, 0, len(items))
	for _, item := range items {
		if Is(item, Py_None) {
			config_dict_invalid_value(ts, name)
			return -1
		}
		if !PyUnicode_Check(item) {
			config_dict_invalid_type(ts, name)
			return -1
		}
		wstrlist = append(wstrlist, PyUnicode_AsUTF8(asStr(item)))
	}
	*result = wstrlist
	return 0
}

// config_dict_get_xoptions returns the xoptions member name of dict.
func config_dict_get_xoptions(ts *ThreadState, dict Value, name string, result *[]string) int {
	xoptions := config_dict_get(ts, dict, name)
	if xoptions.IsNULL() {
		return -1
	}
	if !PyDict_CheckExact(xoptions) {
		config_dict_invalid_type(ts, name)
		return -1
	}
	var wstrlist []string
	pos := 0
	var key, value Value
	for PyDict_Next(xoptions, &pos, &key, &value) {
		var item Value
		if !Is(value, Py_True) {
			item = PyUnicode_FromFormat(ts, "%S=%S", key, value)
		} else {
			item = key
		}
		if item.IsNULL() || !PyUnicode_Check(item) {
			if PyErr_Occurred(ts) == nil {
				config_dict_invalid_type(ts, name)
			}
			return -1
		}
		wstrlist = append(wstrlist, PyUnicode_AsUTF8(asStr(item)))
	}
	*result = wstrlist
	return 0
}

// _PyConfig_FromDict reads config from dict. It returns -1 with an
// exception set on error.
func _PyConfig_FromDict(ts *ThreadState, config *PyConfig, dict Value) int {
	if !PyDict_Check(dict) {
		PyErr_SetString(ts, PyExc_TypeError, "dict expected")
		return -1
	}
	for _, spec := range PYCONFIG_SPEC {
		field := configSpecField(config, spec)
		switch spec.typ {
		case PyConfig_MEMBER_INT, PyConfig_MEMBER_UINT, PyConfig_MEMBER_BOOL:
			var value int
			if config_dict_get_int(ts, dict, spec.name, &value) < 0 {
				return -1
			}
			if (spec.typ == PyConfig_MEMBER_BOOL || spec.typ == PyConfig_MEMBER_UINT) && value < 0 {
				config_dict_invalid_value(ts, spec.name)
				return -1
			}
			field.SetInt(int64(value))
		case PyConfig_MEMBER_ULONG:
			var value uint64
			if config_dict_get_ulong(ts, dict, spec.name, &value) < 0 {
				return -1
			}
			field.SetUint(value)
		case PyConfig_MEMBER_WSTR, PyConfig_MEMBER_WSTR_OPT:
			var wstr *string
			if config_dict_get_wstr(ts, dict, spec.name, &wstr) < 0 {
				return -1
			}
			if spec.typ == PyConfig_MEMBER_WSTR && wstr == nil {
				config_dict_invalid_value(ts, spec.name)
				return -1
			}
			if wstr == nil {
				field.SetZero()
			} else {
				field.Set(reflect.ValueOf(wstr))
			}
		case PyConfig_MEMBER_WSTR_LIST:
			var wstrlist []string
			if spec.name == "xoptions" {
				if config_dict_get_xoptions(ts, dict, spec.name, &wstrlist) < 0 {
					return -1
				}
			} else {
				if config_dict_get_wstrlist(ts, dict, spec.name, &wstrlist) < 0 {
					return -1
				}
			}
			field.Set(reflect.ValueOf(wstrlist))
		}
	}

	if !(config.ConfigInit == _PyConfig_INIT_COMPAT ||
		config.ConfigInit == _PyConfig_INIT_PYTHON ||
		config.ConfigInit == _PyConfig_INIT_ISOLATED) {
		config_dict_invalid_value(ts, "_config_init")
		return -1
	}
	if config.HashSeed > MAX_HASH_SEED {
		config_dict_invalid_value(ts, "hash_seed")
		return -1
	}
	return 0
}
