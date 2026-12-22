//go:build testcapi

// Translates the parts of Objects/moduleobject.c of CPython 3.15.3 that
// only extension modules use, with PyABIInfo_Check of Python/modsupport.c:
// modules made from a PyModuleDef with any slots, or from a PySlot array
// (PyModule_FromDefAndSpec, PyModule_FromSlotsAndSpec), their state, their
// token and their execution.
//
// orochi: how this differs from CPython:
//   - The modules of the runtime are made by PyModule_FromDef
//     (moduleobject.go), which runs their exec function at once: these
//     functions are for the test modules, and only in the testcapi build.
//   - The slots of a definition (m_slots) are MSlotsAny here:
//     moduleobject.go's MSlots holds only small integers. PyModuleDef_Init
//     sets MSlots, to an empty slice, when there are any, as PyState_*
//     asks whether a definition has slots.
//   - m_size is MSize; the memory of the state is what MNewState returns,
//     a pointer to a zeroed Go struct, or an array of m_size bytes.
//   - m_traverse, m_clear and m_free are kept and compared, and never
//     called: Go's collector frees a module and its state.

package vm

import "strings"

// moduleDefTestcapi are the fields of PyModuleDef that the test modules
// use. It is the first field, as C's m_base is, so that a definition is an
// object (PyModuleDef_Type).
type moduleDefTestcapi struct {
	Object
	/* The function used to re-initialize the module.
	   This is only set for legacy (single-phase init) extension modules
	   and only used for those that support multiple initializations
	   (m_size >= 0). */
	mInit PyModInitFunction
	/* A copy of the module's __dict__ after the first time it was loaded.
	   This is only set/used for legacy modules that do not support
	   multiple initializations. */
	mCopy Value

	MSize     int
	MSlotsAny []PyModuleDef_SlotAny
	MTraverse any
	MClear    any
	MFree     any
	// MNewState returns the zeroed state of a module.
	MNewState func() any
}

// moduleTestcapi are the fields of PyModuleObject that the test modules
// use.
type moduleTestcapi struct {
	mdStateSize     int
	mdStateTraverse any
	mdStateClear    any
	mdStateFree     any
	mdNewState      func() any
	mdToken         any /* for a module of a definition, the definition */
	mdExec          _Py_modexecfunc
}

// _Py_modexecfunc is the exec function of a module.
type _Py_modexecfunc = func(ts *ThreadState, module Value) int

// createfunc_t is the function of a Py_mod_create slot.
type createfunc_t = func(ts *ThreadState, spec Value, def *PyModuleDef) Value

// PyModuleDef_Type is the type of the module definitions.
var PyModuleDef_Type TypeObject

// PyModuleDef_Init makes def an object, and gives it its module index the
// first time.
func PyModuleDef_Init(ts *ThreadState, def *PyModuleDef) Value {
	if def.ObType == nil {
		def.ObType = &PyModuleDef_Type
	}
	if def.MSlotsAny != nil && def.MSlots == nil {
		def.MSlots = []PyModuleDef_Slot{}
	}
	_get_module_index_from_def(def) // def->m_base.m_index
	return valueOf(def)
}

// PyABIInfo describes the ABI that an extension module was built for.
type PyABIInfo struct {
	abiinfo_major_version uint8
	abiinfo_minor_version uint8
	flags                 uint16
	build_version         uint32
	abi_version           uint32
}

const (
	PyABIInfo_STABLE                 = 0x0001
	PyABIInfo_GIL                    = 0x0002
	PyABIInfo_FREETHREADED           = 0x0004
	PyABIInfo_INTERNAL               = 0x0008
	PyABIInfo_FREETHREADING_AGNOSTIC = PyABIInfo_GIL | PyABIInfo_FREETHREADED
)

// PyABIInfo_DEFAULT is what PyABIInfo_VAR(name) makes in a module built
// against the whole C API (without Py_BUILD_CORE).
func PyABIInfo_DEFAULT() *PyABIInfo {
	return &PyABIInfo{1, 0, PyABIInfo_GIL, PY_VERSION_HEX, PY_VERSION_HEX}
}

func _abiinfo_raise(ts *ThreadState, module_name cstring, format string, args ...any) int {
	message := PyUnicode_FromFormat(ts, format, args...)
	if message.IsNULL() {
		return -1
	}
	if !module_name.isNULL() {
		message = PyUnicode_FromFormat(ts, "%s: %U", module_name.s, message)
		if message.IsNULL() {
			return -1
		}
	}
	PyErr_SetObject(ts, PyExc_ImportError, message)
	return -1
}

func PyABIInfo_Check(ts *ThreadState, info *PyABIInfo, module_name cstring) int {
	if info == nil {
		return _abiinfo_raise(ts, module_name, "NULL PyABIInfo")
	}

	/* abiinfo_major_version */
	if info.abiinfo_major_version == 0 {
		return 0
	}
	if info.abiinfo_major_version > 1 {
		return _abiinfo_raise(ts, module_name, "PyABIInfo version too high")
	}

	/* Internal ABI */
	if info.flags&PyABIInfo_INTERNAL != 0 {
		if info.abi_version != 0 && (info.abi_version != PY_VERSION_HEX) {
			return _abiinfo_raise(ts,
				module_name,
				"incompatible internal ABI (0x%x != 0x%x)",
				info.abi_version, uint32(PY_VERSION_HEX))
		}
	}

	const XY_MASK = 0xffff0000
	if info.flags&PyABIInfo_STABLE != 0 {
		/* Greater-than major.minor version check */
		if info.abi_version != 0 {
			if (info.abi_version & XY_MASK) > (PY_VERSION_HEX & XY_MASK) {
				return _abiinfo_raise(ts,
					module_name,
					"incompatible future stable ABI version (%d.%d)",
					int(((info.abi_version)>>24)&0xff),
					int(((info.abi_version)>>16)&0xff))
			}
			if info.abi_version < 3<<24|2<<16 {
				return _abiinfo_raise(ts,
					module_name,
					"invalid stable ABI version (%d.%d)",
					int(((info.abi_version)>>24)&0xff),
					int(((info.abi_version)>>16)&0xff))
			}
		}
		if info.flags&PyABIInfo_INTERNAL != 0 {
			return _abiinfo_raise(ts, module_name,
				"cannot use both internal and stable ABI")
		}
	} else {
		/* Exact major.minor version check */
		if info.abi_version != 0 {
			if (info.abi_version & XY_MASK) != (PY_VERSION_HEX & XY_MASK) {
				return _abiinfo_raise(ts,
					module_name,
					"incompatible ABI version (%d.%d)",
					int(((info.abi_version)>>24)&0xff),
					int(((info.abi_version)>>16)&0xff))
			}
		}
	}

	/* Free-threading/GIL */
	gilflags := info.flags & (PyABIInfo_GIL | PyABIInfo_FREETHREADED)
	if gilflags == PyABIInfo_FREETHREADED {
		return _abiinfo_raise(ts, module_name,
			"only compatible with free-threaded CPython")
	}

	return 0
}

/* Check API/ABI version
 * Issues a warning on mismatch, which is usually not fatal.
 * Returns 0 if an exception is raised.
 */
func check_api_version(ts *ThreadState, name string, module_api_version int) int {
	if module_api_version != PYTHON_API_VERSION && module_api_version != PYTHON_ABI_VERSION {
		err := PyErr_WarnFormat(ts, PyExc_RuntimeWarning, 1,
			"Python C API version mismatch for module %.100s: "+
				"This Python has API version %d, module %.100s has version %d.",
			name,
			PYTHON_API_VERSION, name, module_api_version)
		if err != 0 {
			return 0
		}
	}
	return 1
}

// PYTHON_ABI_VERSION is the version of the stable ABI
// (Include/modsupport.h).
const PYTHON_ABI_VERSION = 3

func module_copy_members_from_deflike(md *PyModuleObject, def_like *PyModuleDef) {
	md.mdStateSize = def_like.MSize
	md.mdStateTraverse = def_like.MTraverse
	md.mdStateClear = def_like.MClear
	md.mdStateFree = def_like.MFree
	md.mdNewState = def_like.MNewState
}

// module_new_state returns the zeroed state of a module of def_like (C's
// PyMem_Malloc(m_size) and memset).
func module_new_state(size int, newState func() any) any {
	if newState != nil {
		return newState()
	}
	b := make([]byte, size)
	return &b
}

// PyModule_Create makes a single-phase module from its definition.
func PyModule_Create(ts *ThreadState, module *PyModuleDef) Value {
	return PyModule_Create2(ts, module, PYTHON_API_VERSION)
}

func PyModule_Create2(ts *ThreadState, module *PyModuleDef, module_api_version int) Value {
	if !_PyImport_IsInitialized(ts.interp) {
		PyErr_SetString(ts, PyExc_SystemError,
			"Python import machinery not initialized")
		return NULL
	}

	// orochi: the rest is _PyModule_CreateInitialized of C, of which
	// moduleobject.go has the part for sys and builtins.
	if PyModuleDef_Init(ts, module).IsNULL() {
		return NULL
	}
	name := module.MName
	if check_api_version(ts, name, module_api_version) == 0 {
		return NULL
	}
	if module.MSlotsAny != nil {
		PyErr_Format(ts,
			PyExc_SystemError,
			"module %s: PyModule_Create is incompatible with m_slots", name)
		return NULL
	}
	name = _PyImport_ResolveNameWithPackageContext(ts, name)

	mv := PyModule_New(ts, name)
	if mv.IsNULL() {
		return NULL
	}
	m := asModule(mv)

	if module.MSize > 0 {
		m.mdState = module_new_state(module.MSize, module.MNewState)
	}

	if module.MMethods != nil {
		if PyModule_AddFunctions(ts, mv, module.MMethods) != 0 {
			return NULL
		}
	}
	if module.MDoc != "" {
		if PyModule_SetDocString(ts, mv, module.MDoc) != 0 {
			return NULL
		}
	}
	m.mdToken = module
	m.mdDef = module // md_token_is_def
	module_copy_members_from_deflike(m, module)
	return mv
}

func module_from_slots_and_spec(ts *ThreadState,
	slots []PySlot,
	spec Value,
	module_api_version int,
	original_def *PyModuleDef /* NULL if not defined by a def */) Value {
	var create createfunc_t
	var m Value
	var multiple_interpreters uint64 = Py_MOD_MULTIPLE_INTERPRETERS_SUPPORTED
	var token any
	var m_exec _Py_modexecfunc
	has_exec := false
	interp := ts.interp

	nameobj := PyObject_GetAttrString(ts, spec, "name")
	if nameobj.IsNULL() {
		return NULL
	}
	name, ok := module_AsUTF8(ts, nameobj)
	if !ok {
		return NULL
	}

	if check_api_version(ts, name, module_api_version) == 0 {
		return NULL
	}

	var it _PySlotIterator

	_dummy_def := &PyModuleDef{}
	var def_like *PyModuleDef
	if slots != nil {
		def_like = _dummy_def
		_PySlotIterator_Init(&it, slots, _PySlot_KIND_MOD)
	} else {
		def_like = original_def
		_PySlotIterator_InitLegacy(&it, def_like.MSlotsAny, _PySlot_KIND_MOD)
	}
	it.name = name

	// conflict raises the error of a slot that repeats a member of the
	// definition with another value (C's DEF_SLOT_CASE).
	conflict := func(member string) Value {
		PyErr_Format(ts,
			PyExc_SystemError,
			"module %s: %s conflicts with "+
				"PyModuleDef."+member,
			name, _PySlot_GetName(it.current.SlId))
		return NULL
	}
	defMethodsNULL, defDocNULL := false, false

	for _PySlotIterator_Next(ts, &it) {
		v := it.current.SlValue
		switch it.current.SlId {
		case Py_slot_invalid:
			return NULL
		case Py_mod_create_slot:
			create, _ = v.(createfunc_t)
		case Py_mod_exec_slot:
			if original_def == nil {
				if has_exec { // C: if (m_exec)
					PyErr_Format(ts,
						PyExc_SystemError,
						"module %s has multiple Py_mod_exec slots",
						name)
					return NULL
				}
				m_exec, _ = v.(_Py_modexecfunc)
				has_exec = !_PySlot_isNULL(v)
			}
		case Py_mod_multiple_interpreters_slot:
			multiple_interpreters = _PySlot_as_uint64(v)
		case Py_mod_gil_slot:
			// requires_gil: the GIL of the free-threaded build
		case Py_mod_abi:
			info, _ := v.(*PyABIInfo)
			if PyABIInfo_Check(ts, info, cstr(name)) < 0 {
				return NULL
			}
		case Py_mod_token:
			if original_def != nil && any(original_def) != v {
				PyErr_Format(ts,
					PyExc_SystemError,
					"module %s: arbitrary Py_mod_token not "+
						"allowed with PyModuleDef",
					name)
				return NULL
			}
			token = v
		// Common case: Copy a PEP 793 slot to def_like
		// orochi: strings are equal when their text is, where C compares
		// the pointers; a test gives equal strings only from one variable.
		case Py_mod_name:
			s, _ := v.(string)
			if original_def != nil && original_def.MName != s {
				return conflict("m_name")
			}
			def_like.MName = s
		case Py_mod_doc:
			s, _ := v.(string)
			if original_def != nil && original_def.MDoc != s {
				return conflict("m_doc")
			}
			def_like.MDoc = s
			defDocNULL = v == nil
		case Py_mod_state_size:
			if original_def != nil && original_def.MSize != _PySlot_as_size(v) {
				return conflict("m_size")
			}
			def_like.MSize = _PySlot_as_size(v)
		case Py_mod_methods:
			s, ok := v.([]PyMethodDef)
			if original_def != nil && (!ok && !_PySlot_isNULL(v) || !sameSlice(original_def.MMethods, s)) {
				return conflict("m_methods")
			}
			def_like.MMethods = s
			defMethodsNULL = s == nil
		case Py_mod_state_traverse:
			if original_def != nil && !sameSlotFunc(original_def.MTraverse, v) {
				return conflict("m_traverse")
			}
			def_like.MTraverse = v
		case Py_mod_state_clear:
			if original_def != nil && !sameSlotFunc(original_def.MClear, v) {
				return conflict("m_clear")
			}
			def_like.MClear = v
		case Py_mod_state_free:
			if original_def != nil && !sameSlotFunc(original_def.MFree, v) {
				return conflict("m_free")
			}
			def_like.MFree = v
		}
	}
	if original_def == nil && !_PySlotIterator_SawSlot(&it, Py_mod_abi) {
		PyErr_Format(ts,
			PyExc_SystemError,
			"module %s does not define Py_mod_abi,"+
				" which is mandatory for modules defined from slots only.",
			name)
		return NULL
	}

	if def_like.MSize < 0 {
		PyErr_Format(ts,
			PyExc_SystemError,
			"module %s: m_size may not be negative for multi-phase initialization",
			name)
		return NULL
	}

	/* By default, multi-phase init modules are expected
	   to work under multiple interpreters. */
	if multiple_interpreters == Py_MOD_MULTIPLE_INTERPRETERS_NOT_SUPPORTED {
		if !_Py_IsMainInterpreter(interp) &&
			_PyImport_CheckSubinterpIncompatibleExtensionAllowed(ts, name) < 0 {
			return NULL
		}
	} else if multiple_interpreters != Py_MOD_PER_INTERPRETER_GIL_SUPPORTED &&
		interp.ceval.ownGil != 0 &&
		!_Py_IsMainInterpreter(interp) &&
		_PyImport_CheckSubinterpIncompatibleExtensionAllowed(ts, name) < 0 {
		return NULL
	}

	if create != nil {
		m = create(ts, spec, original_def)
		if m.IsNULL() {
			if PyErr_Occurred(ts) == nil {
				PyErr_Format(ts,
					PyExc_SystemError,
					"creation of module %s failed without setting an exception",
					name)
			}
			return NULL
		} else {
			if PyErr_Occurred(ts) != nil {
				_PyErr_FormatFromCause(ts,
					PyExc_SystemError,
					"creation of module %s raised unreported exception",
					name)
				return NULL
			}
		}
	} else {
		m = PyModule_NewObject(ts, nameobj)
		if m.IsNULL() {
			return NULL
		}
	}

	if PyModule_Check(m) {
		mod := asModule(m)
		mod.mdState = nil
		module_copy_members_from_deflike(mod, def_like)
		if original_def != nil {
			mod.mdToken = original_def
			mod.mdDef = original_def // md_token_is_def
		} else {
			mod.mdToken = token
		}
		mod.mdExec = m_exec
	} else {
		if def_like.MSize > 0 || !_PySlot_isNULL(def_like.MTraverse) || !_PySlot_isNULL(def_like.MClear) ||
			!_PySlot_isNULL(def_like.MFree) {
			PyErr_Format(ts,
				PyExc_SystemError,
				"module %s is not a module object, but requests module state",
				name)
			return NULL
		}
		if _PySlotIterator_SawSlot(&it, Py_mod_exec_slot) {
			PyErr_Format(ts,
				PyExc_SystemError,
				"module %s specifies execution slots, but did not create "+
					"a ModuleType instance",
				name)
			return NULL
		}
		if token != nil {
			PyErr_Format(ts,
				PyExc_SystemError,
				"module %s specifies a token, but did not create "+
					"a ModuleType instance",
				name)
			return NULL
		}
	}

	if def_like.MMethods != nil && !defMethodsNULL {
		ret := _add_methods_to_object(ts, m, nameobj, def_like.MMethods)
		if ret != 0 {
			return NULL
		}
	}

	// orochi: an empty m_doc is NULL; a Py_mod_doc slot can give "".
	if def_like.MDoc != "" || original_def == nil && !defDocNULL && _PySlotIterator_SawSlot(&it, Py_mod_doc) {
		ret := PyModule_SetDocString(ts, m, def_like.MDoc)
		if ret != 0 {
			return NULL
		}
	}

	return m
}

// module_AsUTF8 is PyUnicode_AsUTF8 of an object that may not be a str.
func module_AsUTF8(ts *ThreadState, o Value) (string, bool) {
	if !PyUnicode_Check(o) {
		PyErr_BadArgument(ts)
		return "", false
	}
	b := PyUnicode_AsUTF8String(ts, o)
	if b.IsNULL() {
		return "", false
	}
	s := PyBytes_AS_STRING(b)
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i] // a C string
	}
	return s, true
}

// PyModule_FromDefAndSpec makes a multi-phase module from its definition.
func PyModule_FromDefAndSpec(ts *ThreadState, def *PyModuleDef, spec Value) Value {
	return PyModule_FromDefAndSpec2(ts, def, spec, PYTHON_API_VERSION)
}

func PyModule_FromDefAndSpec2(ts *ThreadState, def *PyModuleDef, spec Value, module_api_version int) Value {
	PyModuleDef_Init(ts, def)
	return module_from_slots_and_spec(ts, nil, spec, module_api_version, def)
}

func PyModule_FromSlotsAndSpec(ts *ThreadState, slots []PySlot, spec Value) Value {
	if slots == nil {
		PyErr_SetString(ts,
			PyExc_SystemError,
			"PyModule_FromSlotsAndSpec called with NULL slots")
		return NULL
	}

	return module_from_slots_and_spec(ts, slots, spec, PYTHON_API_VERSION,
		nil)
}

func run_exec_func(ts *ThreadState, module Value, exec _Py_modexecfunc) int {
	ret := exec(ts, module)
	if ret != 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_Format(ts,
				PyExc_SystemError,
				"execution of %R failed without setting an exception",
				module)
		}
		return -1
	}
	if PyErr_Occurred(ts) != nil {
		_PyErr_FormatFromCause(ts,
			PyExc_SystemError,
			"execution of module %R raised unreported exception",
			module)
		return -1
	}
	return 0
}

func alloc_state(ts *ThreadState, module Value) int {
	if !PyModule_Check(module) {
		PyErr_Format(ts, PyExc_TypeError, "expected module, got %T", module)
		return -1
	}
	md := asModule(module)

	if md.mdStateSize >= 0 {
		if md.mdState == nil {
			/* Always set a state pointer; this serves as a marker to skip
			 * multiple initialization (importlib.reload() is no-op) */
			md.mdState = module_new_state(md.mdStateSize, md.mdNewState)
		}
	}
	return 0
}

func PyModule_Exec(ts *ThreadState, module Value) int {
	if alloc_state(ts, module) < 0 {
		return -1
	}
	md := asModule(module)
	if md.mdExec != nil {
		return run_exec_func(ts, module, md.mdExec)
	}

	def := md.mdDef // _PyModule_GetDefOrNull(module)
	if def != nil {
		return PyModule_ExecSlots(ts, module, def)
	}
	return 0
}

// PyModule_ExecSlots is C's PyModule_ExecDef for a definition with
// MSlotsAny (moduleobject.go's runs MExec).
func PyModule_ExecSlots(ts *ThreadState, module Value, def *PyModuleDef) int {
	if alloc_state(ts, module) < 0 {
		return -1
	}

	if def.MSlotsAny == nil {
		return 0
	}

	var it _PySlotIterator
	_PySlotIterator_InitLegacy(&it, def.MSlotsAny, _PySlot_KIND_MOD)
	for _PySlotIterator_Next(ts, &it) {
		switch it.current.SlId {
		case Py_slot_invalid:
			return -1
		case Py_mod_exec_slot:
			fn := it.current.SlValue.(_Py_modexecfunc)
			if run_exec_func(ts, module, fn) < 0 {
				return -1
			}
		}
	}
	return 0
}

func PyModule_GetStateSize(ts *ThreadState, m Value, size_p *int) int {
	*size_p = -1
	if !PyModule_Check(m) {
		PyErr_Format(ts, PyExc_TypeError, "expected module, got %T", m)
		return -1
	}
	*size_p = asModule(m).mdStateSize
	return 0
}

func PyModule_GetToken(ts *ThreadState, m Value, token_p *any) int {
	*token_p = nil
	if !PyModule_Check(m) {
		PyErr_Format(ts, PyExc_TypeError, "expected module, got %T", m)
		return -1
	}
	*token_p = asModule(m).mdToken
	return 0
}

func init() {
	PyModuleDef_Type = TypeObject{
		TpName:      "moduledef",
		TpBasicsize: 104,
	}
	registerStaticType(&PyModuleDef_Type)
}
