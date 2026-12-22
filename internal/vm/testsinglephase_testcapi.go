//go:build testcapi

// Translates Modules/_testsinglephase.c of CPython 3.15.3: the module
// _testsinglephase, whose library holds several modules with single-phase
// initialization. The long comment at the top of the C file describes
// them.
//
// orochi: the state of the module is a Go struct, which MNewState makes
// (C's m_size is the size of the C struct). The process-global state is
// guarded by no lock: C relies on the GIL of the main interpreter, in
// which the init functions run.

package vm

// singlephase_module_state is module_state of the C file.
type singlephase_module_state struct {
	initialized PyTime_t
	error       Value
	int_const   Value
	str_const   Value
}

const singlephase_NOT_INITIALIZED = -1

/* Process-global state is only used by _testsinglephase
   since it's the only one that does not support re-init. */

var singlephase_global_state = struct {
	initialized_count int
	module            singlephase_module_state
}{initialized_count: singlephase_NOT_INITIALIZED}

func singlephase_clear_global_state() {
	singlephase_clear_state(&singlephase_global_state.module)
	singlephase_global_state.initialized_count = singlephase_NOT_INITIALIZED
}

func singlephase_get_module_state(ts *ThreadState, module Value) *singlephase_module_state {
	def := PyModule_GetDef(ts, module)

	if def.MSize == -1 {
		return &singlephase_global_state.module
	} else if def.MSize == 0 {
		return nil
	}
	return PyModule_GetState(ts, module).(*singlephase_module_state)
}

func singlephase_clear_state(state *singlephase_module_state) {
	*state = singlephase_module_state{}
}

func singlephase_set_initialized(ts *ThreadState, initialized *PyTime_t) {
	/* We go strictly monotonic to ensure each time is unique. */
	var prev, t PyTime_t
	PyTime_Monotonic(ts, &prev)
	/* We do a busy sleep since the interval should be super short. */
	for {
		PyTime_Monotonic(ts, &t)
		if t != prev {
			break
		}
	}
	*initialized = t
}

func singlephase_init_state(ts *ThreadState, state *singlephase_module_state) int {
	singlephase_set_initialized(ts, &state.initialized)

	/* Add an exception type */
	state.error = PyErr_NewException(ts, "_testsinglephase.error", NULL, nil)
	if state.error.IsNULL() {
		singlephase_clear_state(state)
		return -1
	}

	state.int_const = PyLong_FromLong(1969)
	state.str_const = PyUnicode_FromString("something different")
	return 0
}

func singlephase_init_module(ts *ThreadState, module Value, state *singlephase_module_state) int {
	if PyModule_AddObjectRef(ts, module, "error", state.error) != 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "int_const", state.int_const) != 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "str_const", state.str_const) != 0 {
		return -1
	}

	d := PyTime_AsSecondsDouble(state.initialized)
	if PyModule_Add(ts, module, "_module_initialized", PyFloat_FromDouble(d)) < 0 {
		return -1
	}

	return 0
}

const common_state_initialized_doc = "state_initialized()\n" +
	"\n" +
	"Return the seconds-since-epoch when the module state was initialized."

func common_state_initialized(ts *ThreadState, self Value) Value {
	state := singlephase_get_module_state(ts, self)
	if state == nil {
		return Py_None
	}
	d := PyTime_AsSecondsDouble(state.initialized)
	return PyFloat_FromDouble(d)
}

var STATE_INITIALIZED_METHODDEF = PyMethodDef{MlName: "state_initialized", MlMeth: methNoargs(common_state_initialized),
	MlFlags: METH_NOARGS, MlDoc: common_state_initialized_doc}

const common_look_up_self_doc = "look_up_self()\n" +
	"\n" +
	"Return the module associated with this module's def.m_base.m_index."

func common_look_up_self(ts *ThreadState, self Value) Value {
	def := PyModule_GetDef(ts, self)
	if def == nil {
		return NULL
	}
	return PyState_FindModule(ts, def)
}

var LOOK_UP_SELF_METHODDEF = PyMethodDef{MlName: "look_up_self", MlMeth: methNoargs(common_look_up_self),
	MlFlags: METH_NOARGS, MlDoc: common_look_up_self_doc}

/* Function of two integers returning integer */

const common_sum_doc = "sum(i,j)\n" +
	"\n" +
	"Return the sum of i and j."

func common_sum(ts *ThreadState, self Value, args *TupleObject) Value {
	var i, j int64
	if !PyArg_ParseTuple(ts, args, "ll:sum", &i, &j) {
		return NULL
	}
	res := i + j
	return PyLong_FromLong(res)
}

var SUM_METHODDEF = PyMethodDef{MlName: "sum", MlMeth: methVarargs(common_sum), MlFlags: METH_VARARGS, MlDoc: common_sum_doc}

const basic_initialized_count_doc = "initialized_count()\n" +
	"\n" +
	"Return how many times the module has been initialized."

func basic_initialized_count(ts *ThreadState, self Value) Value {
	return PyLong_FromLong(int64(singlephase_global_state.initialized_count))
}

var INITIALIZED_COUNT_METHODDEF = PyMethodDef{MlName: "initialized_count", MlMeth: methNoargs(basic_initialized_count),
	MlFlags: METH_NOARGS, MlDoc: basic_initialized_count_doc}

const basic__clear_globals_doc = "_clear_globals()\n" +
	"\n" +
	"Free all global state and set it to uninitialized."

func basic__clear_globals(ts *ThreadState, self Value) Value {
	singlephase_clear_global_state()
	return Py_None
}

var _CLEAR_GLOBALS_METHODDEF = PyMethodDef{MlName: "_clear_globals", MlMeth: methNoargs(basic__clear_globals),
	MlFlags: METH_NOARGS, MlDoc: basic__clear_globals_doc}

const basic__clear_module_state_doc = "_clear_module_state()\n" +
	"\n" +
	"Free the module state and set it to uninitialized."

func basic__clear_module_state(ts *ThreadState, self Value) Value {
	state := singlephase_get_module_state(ts, self)
	if state != nil {
		singlephase_clear_state(state)
	}
	return Py_None
}

var _CLEAR_MODULE_STATE_METHODDEF = PyMethodDef{MlName: "_clear_module_state", MlMeth: methNoargs(basic__clear_module_state),
	MlFlags: METH_NOARGS, MlDoc: basic__clear_module_state_doc}

/*********************************************/
/* the _testsinglephase module (and aliases) */
/*********************************************/

/* This ia more typical of legacy extensions in the wild:
   - single-phase init
   - no module state
   - does not support repeated initialization
    (so m_copy is used)
   - the module def is cached in _PyRuntime.extensions
     (by name/filename)

   Also note that, because the module has single-phase init,
   it is cached in interp->module_by_index (using mod->md_def->m_base.m_index).
*/

var singlephase_TestMethods_Basic = []PyMethodDef{
	LOOK_UP_SELF_METHODDEF,
	SUM_METHODDEF,
	STATE_INITIALIZED_METHODDEF,
	INITIALIZED_COUNT_METHODDEF,
	_CLEAR_GLOBALS_METHODDEF,
}

var _testsinglephase_basic = PyModuleDef{
	MName:             "_testsinglephase",
	MDoc:              "Test module _testsinglephase",
	moduleDefTestcapi: moduleDefTestcapi{MSize: -1}, // no module state
	MMethods:          singlephase_TestMethods_Basic,
}

func init__testsinglephase_basic(ts *ThreadState, def *PyModuleDef) Value {
	if singlephase_global_state.initialized_count == -1 {
		singlephase_global_state.initialized_count = 0
	}

	module := PyModule_Create(ts, def)
	if module.IsNULL() {
		return NULL
	}

	state := &singlephase_global_state.module
	// It may have been set by a previous run or under a different name.
	singlephase_clear_state(state)
	if singlephase_init_state(ts, state) < 0 {
		return NULL
	}

	if singlephase_init_module(ts, module, state) < 0 {
		return NULL
	}

	singlephase_global_state.initialized_count++

	return module
}

func PyInit__testsinglephase(ts *ThreadState) Value {
	return init__testsinglephase_basic(ts, &_testsinglephase_basic)
}

func PyInit__testsinglephase_basic_wrapper(ts *ThreadState) Value {
	return PyInit__testsinglephase(ts)
}

var _testsinglephase_basic_copy = PyModuleDef{
	MName:             "_testsinglephase_basic_copy",
	MDoc:              "Test module _testsinglephase_basic_copy",
	moduleDefTestcapi: moduleDefTestcapi{MSize: -1}, // no module state
	MMethods:          singlephase_TestMethods_Basic,
}

func PyInit__testsinglephase_basic_copy(ts *ThreadState) Value {
	return init__testsinglephase_basic(ts, &_testsinglephase_basic_copy)
}

/*******************************************/
/* the _testsinglephase_with_reinit module */
/*******************************************/

/* This ia less typical of legacy extensions in the wild:
   - single-phase init  (same as _testsinglephase above)
   - no module state
   - supports repeated initialization
     (so m_copy is not used)
   - the module def is not cached in _PyRuntime.extensions

   At this point most modules would reach for multi-phase init (PEP 489).
   However, module state has been around a while (PEP 3121),
   and most extensions predate multi-phase init.

   (This module is basically the same as _testsinglephase,
    but supports repeated initialization.)
*/

var _testsinglephase_with_reinit = PyModuleDef{
	MName:             "_testsinglephase_with_reinit",
	MDoc:              "Test module _testsinglephase_with_reinit",
	moduleDefTestcapi: moduleDefTestcapi{MSize: 0},
	MMethods: []PyMethodDef{
		LOOK_UP_SELF_METHODDEF,
		SUM_METHODDEF,
		STATE_INITIALIZED_METHODDEF,
	},
}

func PyInit__testsinglephase_with_reinit(ts *ThreadState) Value {
	/* We purposefully do not try PyState_FindModule() first here
	   since we want to check the behavior of re-loading the module. */
	module := PyModule_Create(ts, &_testsinglephase_with_reinit)
	if module.IsNULL() {
		return NULL
	}

	var state singlephase_module_state
	if singlephase_init_state(ts, &state) < 0 {
		return NULL
	}

	if singlephase_init_module(ts, module, &state) < 0 {
		return NULL
	}

	/* We only needed the module state for setting the module attrs. */
	return module
}

/******************************************/
/* the _testsinglephase_with_state module */
/******************************************/

/* This is less typical of legacy extensions in the wild:
   - single-phase init  (same as _testsinglephase above)
   - has some module state
   - supports repeated initialization
     (so m_copy is not used)
   - the module def is not cached in _PyRuntime.extensions

   At this point most modules would reach for multi-phase init (PEP 489).
   However, module state has been around a while (PEP 3121),
   and most extensions predate multi-phase init.
*/

var _testsinglephase_with_state = PyModuleDef{
	MName: "_testsinglephase_with_state",
	MDoc:  "Test module _testsinglephase_with_state",
	moduleDefTestcapi: moduleDefTestcapi{MSize: 32,
		MNewState: func() any { return &singlephase_module_state{} }},
	MMethods: []PyMethodDef{
		LOOK_UP_SELF_METHODDEF,
		SUM_METHODDEF,
		STATE_INITIALIZED_METHODDEF,
		_CLEAR_MODULE_STATE_METHODDEF,
	},
}

func PyInit__testsinglephase_with_state(ts *ThreadState) Value {
	/* We purposefully do not try PyState_FindModule() first here
	   since we want to check the behavior of re-loading the module. */
	module := PyModule_Create(ts, &_testsinglephase_with_state)
	if module.IsNULL() {
		return NULL
	}

	state := singlephase_get_module_state(ts, module)
	if singlephase_init_state(ts, state) < 0 {
		return NULL
	}

	if singlephase_init_module(ts, module, state) < 0 {
		singlephase_clear_state(state)
		return NULL
	}

	return module
}

/****************************************************/
/* the _testsinglephase_*_check_cache_first modules */
/****************************************************/

/* Each of these modules should only be freshly loaded.  That means
   clearing the caches and each module def's m_base after each load. */

var _testsinglephase_check_cache_first = PyModuleDef{
	MName:             "_testsinglephase_check_cache_first",
	MDoc:              "Test module _testsinglephase_check_cache_first",
	moduleDefTestcapi: moduleDefTestcapi{MSize: -1}, // no module state
}

func PyInit__testsinglephase_check_cache_first(ts *ThreadState) Value {
	mod := PyState_FindModule(ts, &_testsinglephase_check_cache_first)
	if !mod.IsNULL() {
		return mod
	}
	return PyModule_Create(ts, &_testsinglephase_check_cache_first)
}

var _testsinglephase_with_reinit_check_cache_first = PyModuleDef{
	MName:             "_testsinglephase_with_reinit_check_cache_first",
	MDoc:              "Test module _testsinglephase_with_reinit_check_cache_first",
	moduleDefTestcapi: moduleDefTestcapi{MSize: 0}, // no module state
}

func PyInit__testsinglephase_with_reinit_check_cache_first(ts *ThreadState) Value {
	mod := PyState_FindModule(ts, &_testsinglephase_with_reinit_check_cache_first)
	if !mod.IsNULL() {
		return mod
	}
	return PyModule_Create(ts, &_testsinglephase_with_reinit_check_cache_first)
}

var _testsinglephase_with_state_check_cache_first = PyModuleDef{
	MName:             "_testsinglephase_with_state_check_cache_first",
	MDoc:              "Test module _testsinglephase_with_state_check_cache_first",
	moduleDefTestcapi: moduleDefTestcapi{MSize: 42}, // not used
}

func PyInit__testsinglephase_with_state_check_cache_first(ts *ThreadState) Value {
	mod := PyState_FindModule(ts, &_testsinglephase_with_state_check_cache_first)
	if !mod.IsNULL() {
		return mod
	}
	return PyModule_Create(ts, &_testsinglephase_with_state_check_cache_first)
}

/****************************************/
/* the _testsinglephase_circular module */
/****************************************/

var static_module_circular Value

func circularmod_clear_static_var(ts *ThreadState, self Value) Value {
	result := static_module_circular
	static_module_circular = NULL
	return result
}

var _testsinglephase_circular = PyModuleDef{
	MName: "_testsinglephase_circular",
	MDoc:  "Test module _testsinglephase_circular",
	MMethods: []PyMethodDef{
		{MlName: "clear_static_var", MlMeth: methNoargs(circularmod_clear_static_var), MlFlags: METH_NOARGS,
			MlDoc: "Clear the static variable and return its previous value."},
	},
}

func PyInit__testsinglephase_circular(ts *ThreadState) Value {
	if static_module_circular.IsNULL() {
		static_module_circular = PyModule_Create(ts, &_testsinglephase_circular)
		if static_module_circular.IsNULL() {
			return NULL
		}
	}
	const helper_mod_name = "test.test_import.data.circular_imports.singlephase"
	helper_mod := PyImport_ImportModule(ts, helper_mod_name)
	if helper_mod.IsNULL() {
		return NULL
	}
	if PyModule_AddStringConstant(ts, static_module_circular,
		"helper_mod_name",
		helper_mod_name) < 0 {
		return NULL
	}
	return static_module_circular
}

func PyInit__testsinglephase_raise_exception(ts *ThreadState) Value {
	PyErr_SetString(ts, PyExc_RuntimeError, "evil")
	return NULL
}

func init() {
	testcapiLibrary("_testsinglephase", map[string]any{
		"PyInit__testsinglephase":                               PyInit__testsinglephase,
		"PyInit__testsinglephase_basic_wrapper":                 PyInit__testsinglephase_basic_wrapper,
		"PyInit__testsinglephase_basic_copy":                    PyInit__testsinglephase_basic_copy,
		"PyInit__testsinglephase_with_reinit":                   PyInit__testsinglephase_with_reinit,
		"PyInit__testsinglephase_with_state":                    PyInit__testsinglephase_with_state,
		"PyInit__testsinglephase_check_cache_first":             PyInit__testsinglephase_check_cache_first,
		"PyInit__testsinglephase_with_reinit_check_cache_first": PyInit__testsinglephase_with_reinit_check_cache_first,
		"PyInit__testsinglephase_with_state_check_cache_first":  PyInit__testsinglephase_with_state_check_cache_first,
		"PyInit__testsinglephase_circular":                      PyInit__testsinglephase_circular,
		"PyInit__testsinglephase_raise_exception":               PyInit__testsinglephase_raise_exception,
	})
}
