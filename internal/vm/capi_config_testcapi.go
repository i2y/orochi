//go:build testcapi

// Translates Modules/_testcapi/config.c of CPython 3.15.3, with the part of
// Python/initconfig.c that only it uses: PyConfig_Get, PyConfig_GetInt,
// PyConfig_Names and PyConfig_Set.
//
// orochi: how this differs from CPython:
//   - The attribute of sys, or the field of sys.flags, of a member of PyConfig
//     (the column sys of PYCONFIG_SPEC) is in pyconfig_sys_spec here; and there
//     are no legacy process-wide variables to set (configdict.go).
//   - The members that orochi has on each platform, and C on one, are names
//     only where C has them (pyconfig_spec_exists).

package vm

import "runtime"

// pyconfigSysSpec is C's PyConfigSysSpec.
type pyconfigSysSpec struct {
	attr        string // "" is NULL
	flag_index  int
	flag_setter func(value int) Value
}

func pyconfig_SYS_ATTR(name string) pyconfigSysSpec { return pyconfigSysSpec{name, -1, nil} }

func pyconfig_SYS_FLAG(index int) pyconfigSysSpec {
	return pyconfigSysSpec{"", index, func(value int) Value { return PyLong_FromLong(int64(value)) }}
}

func pyconfig_SYS_FLAG_NOT(index int) pyconfigSysSpec {
	return pyconfigSysSpec{"", index, func(value int) Value { return PyLong_FromLong(int64(b2i(value == 0))) }}
}

// pyconfig_sys_spec are the members of PyConfig that sys shows.
var pyconfig_sys_spec = map[string]pyconfigSysSpec{
	"argv":                pyconfig_SYS_ATTR("argv"),
	"base_exec_prefix":    pyconfig_SYS_ATTR("base_exec_prefix"),
	"base_executable":     pyconfig_SYS_ATTR("_base_executable"),
	"base_prefix":         pyconfig_SYS_ATTR("base_prefix"),
	"bytes_warning":       pyconfig_SYS_FLAG(9),
	"exec_prefix":         pyconfig_SYS_ATTR("exec_prefix"),
	"executable":          pyconfig_SYS_ATTR("executable"),
	"inspect":             pyconfig_SYS_FLAG(1),
	"interactive":         pyconfig_SYS_FLAG(2),
	"module_search_paths": pyconfig_SYS_ATTR("path"),
	"optimization_level":  pyconfig_SYS_FLAG(3),
	"parser_debug":        pyconfig_SYS_FLAG(0),
	"platlibdir":          pyconfig_SYS_ATTR("platlibdir"),
	"prefix":              pyconfig_SYS_ATTR("prefix"),
	"pycache_prefix":      pyconfig_SYS_ATTR("pycache_prefix"),
	"quiet":               pyconfig_SYS_FLAG(10),
	"stdlib_dir":          pyconfig_SYS_ATTR("_stdlib_dir"),
	"use_environment":     pyconfig_SYS_FLAG_NOT(7),
	"verbose":             pyconfig_SYS_FLAG(8),
	"warnoptions":         pyconfig_SYS_ATTR("warnoptions"),
	"write_bytecode":      pyconfig_SYS_FLAG_NOT(4),
	"xoptions":            pyconfig_SYS_ATTR("_xoptions"),
	"orig_argv":           pyconfig_SYS_ATTR("orig_argv"),
}

// pyconfig_sys returns the column sys of the member name.
func pyconfig_sys(name string) pyconfigSysSpec {
	if sys, ok := pyconfig_sys_spec[name]; ok {
		return sys
	}
	return pyconfig_SYS_ATTR("") // NO_SYS
}

// pyconfig_spec_exists reports whether C's PyConfig has the member name on
// this platform.
func pyconfig_spec_exists(name string) bool {
	switch name {
	case "legacy_windows_stdio":
		return runtime.GOOS == "windows"
	case "use_system_logger":
		return runtime.GOOS == "darwin"
	}
	return true
}

// pypreconfigSpec is a member of PyPreConfig.
type pypreconfigSpec struct {
	name string
	bool bool
	get  func(preconfig *PyPreConfig) int
}

// pyconfig_PYPRECONFIG_SPEC are the read-only options of PYPRECONFIG_SPEC;
// its init-only ones cannot be read.
var pyconfig_PYPRECONFIG_SPEC = []pypreconfigSpec{
	{"allocator", false, func(p *PyPreConfig) int { return p.Allocator }},
	{"coerce_c_locale", true, func(p *PyPreConfig) int { return p.CoerceCLocale }},
	{"coerce_c_locale_warn", true, func(p *PyPreConfig) int { return p.CoerceCLocaleWarn }},
	{"configure_locale", true, func(p *PyPreConfig) int { return p.ConfigureLocale }},
	{"utf8_mode", true, func(p *PyPreConfig) int { return p.Utf8Mode }},
}

// --- PyConfig_Get() -------------------------------------------------------

func config_find_spec(name string) *PyConfigSpec {
	for i := range PYCONFIG_SPEC {
		spec := &PYCONFIG_SPEC[i]
		if spec.visibility == PyConfig_MEMBER_INIT_ONLY || !pyconfig_spec_exists(spec.name) {
			continue
		}
		if name == spec.name {
			return spec
		}
	}
	return nil
}

func preconfig_find_spec(name string) *pypreconfigSpec {
	for i := range pyconfig_PYPRECONFIG_SPEC {
		if spec := &pyconfig_PYPRECONFIG_SPEC[i]; name == spec.name {
			return spec
		}
	}
	return nil
}

func config_get_sys_write_bytecode(ts *ThreadState, value *int) int {
	attr := _PySys_GetRequiredAttrString(ts, "dont_write_bytecode") // PySys_GetAttrString
	if attr.IsNULL() {
		return -1
	}

	is_true := PyObject_IsTrue(ts, attr)
	if is_true < 0 {
		return -1
	}
	*value = b2i(is_true == 0)
	return 0
}

// config_get_use_sys is config_get with use_sys.
func config_get_use_sys(ts *ThreadState, config *PyConfig, spec *PyConfigSpec) Value {
	if sys := pyconfig_sys(spec.name); sys.attr != "" {
		return _PySys_GetRequiredAttrString(ts, sys.attr)
	}

	if spec.name == "write_bytecode" {
		var value int
		if config_get_sys_write_bytecode(ts, &value) < 0 {
			return NULL
		}
		return PyBool_FromLong(value != 0)
	}

	if spec.name == "int_max_str_digits" {
		return PyLong_FromLong(int64(ts.interp.intMaxStrDigits))
	}

	return config_get(ts, config, *spec)
}

func config_unknown_name_error(ts *ThreadState, name string) {
	PyErr_Format(ts, PyExc_ValueError, "unknown config option name: %s", name)
}

// PyConfig_Get returns the current value of the option name.
func PyConfig_Get(ts *ThreadState, name string) Value {
	if spec := config_find_spec(name); spec != nil {
		return config_get_use_sys(ts, _Py_GetConfig(ts), spec)
	}

	if spec := preconfig_find_spec(name); spec != nil {
		value := spec.get(&ts.interp.runtime.preconfig)
		if spec.bool {
			return PyBool_FromLong(value != 0)
		}
		return PyLong_FromLong(int64(value))
	}

	config_unknown_name_error(ts, name)
	return NULL
}

// PyConfig_GetInt stores the current value of the option name, an int.
func PyConfig_GetInt(ts *ThreadState, name string, value *int) int {
	obj := PyConfig_Get(ts, name)
	if obj.IsNULL() {
		return -1
	}

	if !PyLong_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError, "config option %s is not an int", name)
		return -1
	}

	as_int := PyLong_AsInt(ts, obj)
	if as_int == -1 && PyErr_Occurred(ts) != nil {
		PyErr_Format(ts, PyExc_OverflowError,
			"config option %s value does not fit into a C int", name)
		return -1
	}

	*value = as_int
	return 0
}

// PyConfig_Names returns the names of the options, a frozenset.
func PyConfig_Names(ts *ThreadState) Value {
	names := PyList_New(0).value()
	for _, spec := range PYCONFIG_SPEC {
		if spec.visibility == PyConfig_MEMBER_INIT_ONLY || !pyconfig_spec_exists(spec.name) {
			continue
		}
		if PyList_Append(ts, names, PyUnicode_FromString(spec.name)) < 0 {
			return NULL
		}
	}
	for _, spec := range pyconfig_PYPRECONFIG_SPEC {
		if PyList_Append(ts, names, PyUnicode_FromString(spec.name)) < 0 {
			return NULL
		}
	}
	return PyFrozenSet_New(ts, names)
}

// --- PyConfig_Set() -------------------------------------------------------

func config_set_sys_flag(ts *ThreadState, spec *PyConfigSpec, sys pyconfigSysSpec, int_value int) int {
	config := _Py_GetConfig(ts)

	if spec.typ == PyConfig_MEMBER_BOOL {
		if int_value != 0 {
			// convert values < 0 and values > 1 to 1
			int_value = 1
		}
	}

	value := sys.flag_setter(int_value)
	if value.IsNULL() {
		return -1
	}

	// Set sys.flags.FLAG
	if _PySys_SetFlagObj(ts, sys.flag_index, value) < 0 {
		return -1
	}

	// Set PyConfig.ATTR
	configSpecField(config, *spec).SetInt(int64(int_value))

	// Set sys.dont_write_bytecode attribute
	if spec.name == "write_bytecode" {
		if PySys_SetObject(ts, "dont_write_bytecode", value) < 0 {
			return -1
		}
	}
	return 0
}

// PyConfig_Set sets the option name to value.
func PyConfig_Set(ts *ThreadState, name string, value Value) int {
	if PySys_Audit(ts, "cpython.PyConfig_Set", PyUnicode_FromString(name), value) < 0 {
		return -1
	}

	spec := config_find_spec(name)
	if spec == nil && preconfig_find_spec(name) == nil {
		config_unknown_name_error(ts, name)
		return -1
	}

	if spec == nil || spec.visibility != PyConfig_MEMBER_PUBLIC {
		PyErr_Format(ts, PyExc_ValueError, "cannot set read-only option %s",
			name)
		return -1
	}

	int_value := 0
	has_int_value := false

	switch spec.typ {
	case PyConfig_MEMBER_INT, PyConfig_MEMBER_UINT, PyConfig_MEMBER_BOOL:
		if !PyLong_Check(value) {
			PyErr_Format(ts, PyExc_TypeError, "expected int or bool, got %T", value)
			return -1
		}
		int_value = PyLong_AsInt(ts, value)
		if int_value == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		if int_value < 0 && spec.typ != PyConfig_MEMBER_INT {
			PyErr_Format(ts, PyExc_ValueError, "value must be >= 0")
			return -1
		}
		has_int_value = true

	case PyConfig_MEMBER_ULONG:
		// not implemented: only hash_seed uses this type, and it's read-only

	case PyConfig_MEMBER_WSTR:
		if !PyUnicode_CheckExact(value) {
			PyErr_Format(ts, PyExc_TypeError, "expected str, got %T", value)
			return -1
		}

	case PyConfig_MEMBER_WSTR_OPT:
		if !Is(value, Py_None) && !PyUnicode_CheckExact(value) {
			PyErr_Format(ts, PyExc_TypeError, "expected str or None, got %T", value)
			return -1
		}

	case PyConfig_MEMBER_WSTR_LIST:
		if spec.name != "xoptions" {
			if !PyList_Check(value) {
				PyErr_Format(ts, PyExc_TypeError, "expected list[str], got %T",
					value)
				return -1
			}
			for i := 0; i < PyList_GET_SIZE(asList(value)); i++ {
				item := PyList_GET_ITEM(asList(value), i)
				if !PyUnicode_Check(item) {
					PyErr_Format(ts, PyExc_TypeError,
						"expected str, list item %zd has type %T",
						i, item)
					return -1
				}
			}
		} else {
			// xoptions type is dict[str, str]
			if !PyDict_Check(value) {
				PyErr_Format(ts, PyExc_TypeError,
					"expected dict[str, str | bool], got %T",
					value)
				return -1
			}

			pos := 0
			var key, item Value
			for PyDict_Next(value, &pos, &key, &item) {
				if !PyUnicode_Check(key) {
					PyErr_Format(ts, PyExc_TypeError,
						"expected str, "+
							"got dict key type %T", key)
					return -1
				}
				if !PyUnicode_Check(item) && !PyBool_Check(item) {
					PyErr_Format(ts, PyExc_TypeError,
						"expected str or bool, "+
							"got dict value type %T", key)
					return -1
				}
			}
		}
	}

	if sys := pyconfig_sys(spec.name); sys.attr != "" {
		// Set the sys attribute, but don't set PyInterpreterState.config
		// to keep the code simple.
		return PySys_SetObject(ts, sys.attr, value)
	} else if has_int_value {
		if sys.flag_index >= 0 {
			return config_set_sys_flag(ts, spec, sys, int_value)
		} else if spec.name == "int_max_str_digits" {
			return _PySys_SetIntMaxStrDigits(ts, int_value)
		}
		// config_set_int_attr
		configSpecField(_Py_GetConfig(ts), *spec).SetInt(int64(int_value))
		return 0
	}

	PyErr_Format(ts, PyExc_ValueError, "cannot set option %s", name)
	return -1
}

/* --- Modules/_testcapi/config.c ----------------------------------------- */

func testcapi_config_get(ts *ThreadState, module Value, name_obj Value) Value {
	var name string
	if !PyArg_Parse(ts, name_obj, "s", &name) {
		return NULL
	}

	return PyConfig_Get(ts, name)
}

func testcapi_config_getint(ts *ThreadState, module Value, name_obj Value) Value {
	var name string
	if !PyArg_Parse(ts, name_obj, "s", &name) {
		return NULL
	}

	var value int
	if PyConfig_GetInt(ts, name, &value) < 0 {
		return NULL
	}
	return PyLong_FromLong(int64(value))
}

func testcapi_config_names(ts *ThreadState, module Value) Value {
	return PyConfig_Names(ts)
}

func testcapi_config_set(ts *ThreadState, module Value, args *TupleObject) Value {
	var name string
	var value Value
	if !PyArg_ParseTuple(ts, args, "sO", &name, &value) {
		return NULL
	}

	res := PyConfig_Set(ts, name, value)
	if res < 0 {
		return NULL
	}
	return Py_None
}

func init() {
	testcapi_module.add([]PyMethodDef{
		{MlName: "config_get", MlMeth: methO(testcapi_config_get), MlFlags: METH_O},
		{MlName: "config_getint", MlMeth: methO(testcapi_config_getint), MlFlags: METH_O},
		{MlName: "config_names", MlMeth: methNoargs(testcapi_config_names), MlFlags: METH_NOARGS},
		{MlName: "config_set", MlMeth: methVarargs(testcapi_config_set), MlFlags: METH_VARARGS},
	}, nil)
}
