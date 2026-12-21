// Translates Python/interpconfig.c of CPython 3.15.3, the PyInterpreterConfig
// API (the dict form of the configuration of an interpreter, and the
// configuration an interpreter runs with), with PyInterpreterConfig and its
// presets of Include/cpython/pylifecycle.h, the feature flags of an
// interpreter (Py_RTFLAGS_*) of Include/internal/pycore_interp.h, and
// _config_dict_get of Python/config_common.h (config_dict_get and
// config_dict_invalid_type are configdict.go's).
//
// orochi: the fields of PyInterpreterConfig are exported in Go's style, as
// PyConfig's are (UseMainObmalloc is use_main_obmalloc, and so on), and the
// presets are functions that return a configuration. There is no obmalloc:
// use_main_obmalloc is kept, and checked, as a setting of the interpreter
// (Py_RTFLAGS_USE_MAIN_OBMALLOC), as CPython checks it, but it changes no
// allocator. The free-threaded build's preset (check_multi_interp_extensions
// set in the legacy configuration) is left out.

package vm

/* --- Include/cpython/pylifecycle.h ------------------------------------- */

/* --- PyInterpreterConfig ------------------------------------ */

// The values of PyInterpreterConfig.Gil.
const (
	PyInterpreterConfig_DEFAULT_GIL = 0
	PyInterpreterConfig_SHARED_GIL  = 1
	PyInterpreterConfig_OWN_GIL     = 2
)

// PyInterpreterConfig configures a new interpreter
// (Py_NewInterpreterFromConfig, pylifecycle.go).
type PyInterpreterConfig struct {
	// XXX "allow_object_sharing"?  "own_objects"?
	UseMainObmalloc            int
	AllowFork                  int
	AllowExec                  int
	AllowThreads               int
	AllowDaemonThreads         int
	CheckMultiInterpExtensions int
	Gil                        int
}

// _PyInterpreterConfig_INIT is the configuration of an isolated
// interpreter: the default of concurrent.interpreters.
func _PyInterpreterConfig_INIT() PyInterpreterConfig {
	return PyInterpreterConfig{
		UseMainObmalloc:            0,
		AllowFork:                  0,
		AllowExec:                  0,
		AllowThreads:               1,
		AllowDaemonThreads:         0,
		CheckMultiInterpExtensions: 1,
		Gil:                        PyInterpreterConfig_OWN_GIL,
	}
}

// gh-117649: The free-threaded build does not currently support single-phase
// init extensions in subinterpreters. For now, we ensure that
// `check_multi_interp_extensions` is always `1`, even in the legacy config.
// orochi: the build with the GIL's value.
const _PyInterpreterConfig_LEGACY_CHECK_MULTI_INTERP_EXTENSIONS = 0

// _PyInterpreterConfig_LEGACY_INIT is the configuration of the interpreters
// of Py_NewInterpreter, and of the main interpreter (with its own GIL).
func _PyInterpreterConfig_LEGACY_INIT() PyInterpreterConfig {
	return PyInterpreterConfig{
		UseMainObmalloc:            1,
		AllowFork:                  1,
		AllowExec:                  1,
		AllowThreads:               1,
		AllowDaemonThreads:         1,
		CheckMultiInterpExtensions: _PyInterpreterConfig_LEGACY_CHECK_MULTI_INTERP_EXTENSIONS,
		Gil:                        PyInterpreterConfig_SHARED_GIL,
	}
}

/* --- Include/internal/pycore_interp.h ---------------------------------- */

// The feature flags of an interpreter (Interpreter.featureFlags).
const (
	/* Set if the interpreter share obmalloc runtime state
	   with the main interpreter. */
	Py_RTFLAGS_USE_MAIN_OBMALLOC = 1 << 5

	/* Set if import should check a module for subinterpreter support. */
	Py_RTFLAGS_MULTI_INTERP_EXTENSIONS = 1 << 8

	/* Set if threads are allowed. */
	Py_RTFLAGS_THREADS = 1 << 10

	/* Set if daemon threads are allowed. */
	Py_RTFLAGS_DAEMON_THREADS = 1 << 11

	/* Set if os.fork() is allowed. */
	Py_RTFLAGS_FORK = 1 << 15

	/* Set if os.exec*() is allowed. */
	Py_RTFLAGS_EXEC = 1 << 16
)

// _PyInterpreterState_HasFeature reports whether interp has feature, one of
// the Py_RTFLAGS_* (Python/pystate.c).
func _PyInterpreterState_HasFeature(interp *Interpreter, feature uint64) bool {
	return (interp.featureFlags & feature) != 0
}

/* --- Python/config_common.h -------------------------------------------- */

// _config_dict_get stores the member name of dict in *p_item and returns 0,
// or returns -1, with an exception set only when looking it up raised.
func _config_dict_get(ts *ThreadState, dict Value, name string, p_item *Value) int {
	var item Value
	if PyDict_GetItemStringRef(ts, dict, name, &item) < 0 {
		return -1
	}
	if item.IsNULL() {
		// We do not set an exception.
		return -1
	}
	*p_item = item
	return 0
}

/* --- Python/interpconfig.c --------------------------------------------- */

// gil_flag_to_str returns the name of the GIL setting flag, or "" with
// SystemError set. orochi: C's NULL is "".
func gil_flag_to_str(ts *ThreadState, flag int) string {
	switch flag {
	case PyInterpreterConfig_DEFAULT_GIL:
		return "default"
	case PyInterpreterConfig_SHARED_GIL:
		return "shared"
	case PyInterpreterConfig_OWN_GIL:
		return "own"
	default:
		PyErr_SetString(ts, PyExc_SystemError,
			"invalid interpreter config 'gil' value")
		return ""
	}
}

// gil_flag_from_str stores in *p_flag the GIL setting named str (nil: the
// default) and returns 0, or returns -1 with ValueError set.
func gil_flag_from_str(ts *ThreadState, str *string, p_flag *int) int {
	var flag int
	if str == nil {
		flag = PyInterpreterConfig_DEFAULT_GIL
	} else if *str == "default" {
		flag = PyInterpreterConfig_DEFAULT_GIL
	} else if *str == "shared" {
		flag = PyInterpreterConfig_SHARED_GIL
	} else if *str == "own" {
		flag = PyInterpreterConfig_OWN_GIL
	} else {
		PyErr_Format(ts, PyExc_ValueError,
			"unsupported interpreter config .gil value '%s'", *str)
		return -1
	}
	*p_flag = flag
	return 0
}

// _PyInterpreterConfig_AsDict returns the dict form of config, or NULL with
// an exception set.
func _PyInterpreterConfig_AsDict(ts *ThreadState, config *PyInterpreterConfig) Value {
	dict := PyDict_New()
	if dict.IsNULL() {
		return NULL
	}

	// orochi: C's macros ADD, ADD_BOOL and ADD_STR.
	ADD := func(name string, obj Value) bool {
		return PyDict_SetItemString(ts, dict, name, obj) >= 0
	}
	ADD_BOOL := func(name string, field int) bool {
		if field != 0 {
			return ADD(name, Py_True)
		}
		return ADD(name, Py_False)
	}

	if !ADD_BOOL("use_main_obmalloc", config.UseMainObmalloc) ||
		!ADD_BOOL("allow_fork", config.AllowFork) ||
		!ADD_BOOL("allow_exec", config.AllowExec) ||
		!ADD_BOOL("allow_threads", config.AllowThreads) ||
		!ADD_BOOL("allow_daemon_threads", config.AllowDaemonThreads) ||
		!ADD_BOOL("check_multi_interp_extensions", config.CheckMultiInterpExtensions) {
		return NULL
	}

	// ADD_STR(gil, gil_flag_to_str(config->gil))
	str := gil_flag_to_str(ts, config.Gil)
	if str == "" {
		return NULL
	}
	obj := PyUnicode_FromString(str)
	if obj.IsNULL() {
		return NULL
	}
	if !ADD("gil", obj) {
		return NULL
	}

	return dict
}

// _config_dict_get_bool stores the member name of dict, True or False, in
// *p_flag and returns 0, or returns -1 (with TypeError set for another
// value, and no exception for a missing member).
func _config_dict_get_bool(ts *ThreadState, dict Value, name string, p_flag *int) int {
	var item Value
	if _config_dict_get(ts, dict, name, &item) < 0 {
		return -1
	}
	// For now we keep things strict, rather than using PyObject_IsTrue().
	flag := 0
	if Is(item, Py_True) {
		flag = 1
	}
	if flag == 0 && !Is(item, Py_False) {
		config_dict_invalid_type(ts, name)
		return -1
	}
	*p_flag = flag
	return 0
}

// _config_dict_copy_str stores the str member name of dict in *buf, cut to
// bufsize-1 bytes as C's strncpy into a buffer of bufsize does, and
// returns 0, or returns -1 (with TypeError set for another value, and no
// exception for a missing member).
func _config_dict_copy_str(ts *ThreadState, dict Value, name string, buf *string, bufsize int) int {
	var item Value
	if _config_dict_get(ts, dict, name, &item) < 0 {
		return -1
	}
	if !PyUnicode_Check(item) {
		config_dict_invalid_type(ts, name)
		return -1
	}
	s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(item))
	if !ok {
		return -1
	}
	// orochi: strncpy(buf, s, bufsize-1) and the NUL at bufsize-1, which
	// also ends the string at an embedded NUL.
	if i := indexNUL(s); i >= 0 {
		s = s[:i]
	}
	if len(s) > bufsize-1 {
		s = s[:bufsize-1]
	}
	*buf = s
	return 0
}

// indexNUL returns the index of the first NUL byte of s, or -1.
func indexNUL(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return i
		}
	}
	return -1
}

// interp_config_from_dict sets config from the dict form origdict. A
// member that origdict lacks keeps its value in config when missing_allowed
// is set, and is an error otherwise; a member that config has not is an
// error. It returns 0, or -1 with an exception set.
func interp_config_from_dict(ts *ThreadState, origdict Value, config *PyInterpreterConfig,
	missing_allowed bool) int {
	dict := PyDict_New()
	if dict.IsNULL() {
		return -1
	}
	if PyDict_Update(ts, dict, origdict) < 0 {
		return -1
	}

	// orochi: C's macros CHECK and COPY_BOOL; check reports whether the
	// error of a member that could not be read stands (C's goto error).
	check := func(name string) bool {
		if PyErr_Occurred(ts) != nil {
			return true
		}
		if !missing_allowed {
			config_dict_get(ts, dict, name)
			return true
		}
		return false
	}
	copyBool := func(name string, field *int) bool {
		var flag int
		if _config_dict_get_bool(ts, dict, name, &flag) < 0 {
			return !check(name)
		}
		*field = flag
		PyDict_PopString(ts, dict, name, nil)
		return true
	}

	if !copyBool("use_main_obmalloc", &config.UseMainObmalloc) ||
		!copyBool("allow_fork", &config.AllowFork) ||
		!copyBool("allow_exec", &config.AllowExec) ||
		!copyBool("allow_threads", &config.AllowThreads) ||
		!copyBool("allow_daemon_threads", &config.AllowDaemonThreads) ||
		!copyBool("check_multi_interp_extensions", &config.CheckMultiInterpExtensions) {
		return -1
	}

	// PyInterpreterConfig.gil
	var buf string
	if _config_dict_copy_str(ts, dict, "gil", &buf, 20) < 0 {
		if check("gil") {
			return -1
		}
	} else {
		var flag int
		if gil_flag_from_str(ts, &buf, &flag) < 0 {
			return -1
		}
		config.Gil = flag
		PyDict_PopString(ts, dict, "gil", nil)
	}

	unused := PyDict_GET_SIZE(asDict(dict))
	if unused == 1 {
		PyErr_Format(ts, PyExc_ValueError,
			"config dict has 1 extra item (%R)", dict)
		return -1
	} else if unused > 0 {
		PyErr_Format(ts, PyExc_ValueError,
			"config dict has %zd extra items (%R)", unused, dict)
		return -1
	}

	return 0
}

// _PyInterpreterConfig_InitFromDict sets config from dict, which must have
// every member. It returns 0, or -1 with an exception set.
func _PyInterpreterConfig_InitFromDict(ts *ThreadState, config *PyInterpreterConfig, dict Value) int {
	if !PyDict_Check(dict) {
		PyErr_SetString(ts, PyExc_TypeError, "dict expected")
		return -1
	}
	if interp_config_from_dict(ts, dict, config, false) < 0 {
		return -1
	}
	return 0
}

// _PyInterpreterConfig_UpdateFromDict sets the members of config that dict
// has. It returns 0, or -1 with an exception set.
func _PyInterpreterConfig_UpdateFromDict(ts *ThreadState, config *PyInterpreterConfig, dict Value) int {
	if !PyDict_Check(dict) {
		PyErr_SetString(ts, PyExc_TypeError, "dict expected")
		return -1
	}
	if interp_config_from_dict(ts, dict, config, true) < 0 {
		return -1
	}
	return 0
}

// _PyInterpreterConfig_InitFromState sets config to the configuration that
// interp runs with. It returns 0.
func _PyInterpreterConfig_InitFromState(config *PyInterpreterConfig, interp *Interpreter) int {
	// Populate the config by re-constructing the values from the interpreter.
	// orochi: C's FLAG gives the flag's bit, which every reader takes as
	// true; here it is 1.
	FLAG := func(flag uint64) int {
		if interp.featureFlags&flag != 0 {
			return 1
		}
		return 0
	}
	gil := PyInterpreterConfig_SHARED_GIL
	if interp.ceval.ownGil != 0 {
		gil = PyInterpreterConfig_OWN_GIL
	}
	*config = PyInterpreterConfig{
		UseMainObmalloc:            FLAG(Py_RTFLAGS_USE_MAIN_OBMALLOC),
		AllowFork:                  FLAG(Py_RTFLAGS_FORK),
		AllowExec:                  FLAG(Py_RTFLAGS_EXEC),
		AllowThreads:               FLAG(Py_RTFLAGS_THREADS),
		AllowDaemonThreads:         FLAG(Py_RTFLAGS_DAEMON_THREADS),
		CheckMultiInterpExtensions: FLAG(Py_RTFLAGS_MULTI_INTERP_EXTENSIONS),
		Gil:                        gil,
	}
	return 0
}
