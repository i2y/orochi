// Module initialization of _decimal.c.
package vm

import (
	"github.com/i2y/orochi/internal/mpdec"
)

// decimal_init_type_dicts records "decimal" as the __module__ in the dicts
// of the types of the module, once, when the static types are ready: the
// types are static and the interpreters copy their dicts, which are not
// changed afterwards.
func decimal_init_type_dicts(ts *ThreadState) int {
	module := PyUnicode_FromString("decimal")
	for _, t := range []*TypeObject{&PyDec_Type, &PyDecContext_Type, &PyDecSignalDictMixin_Type, &PyDecContextManager_Type} {
		if PyDict_SetItemString(ts, _PyType_GetDict(ts, t).value(), "__module__", module) < 0 {
			return -1
		}
	}
	return 0
}

func ctxManagerEnter(ts *ThreadState, self Value) Value {
	m := cast[PyDecContextManagerObject](self.O)
	state := decimal_get_state(ts)
	if state == nil {
		return NULL
	}
	if PyContextVar_Set(ts, state.currentContextVar, m.local).IsNULL() {
		return NULL
	}
	return m.local
}

func ctxManagerExit(ts *ThreadState, self Value, args *TupleObject) Value {
	m := cast[PyDecContextManagerObject](self.O)
	state := decimal_get_state(ts)
	if state == nil {
		return NULL
	}
	if PyContextVar_Set(ts, state.currentContextVar, m.global).IsNULL() {
		return NULL
	}
	return Py_None
}

func ctxManagerNew(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	v := PyType_GenericAlloc(ts, typ, 0)
	return v
}

func decimalLocalcontext(ts *ThreadState, module Value, args *TupleObject, kwargs *DictObject) Value {
	// ctxmanager_new(): capture the global context at construction time,
	// copy it and apply the optional attribute overrides.
	kwlist := []string{"ctx", "prec", "rounding", "Emin", "Emax", "capitals", "clamp", "flags", "traps"}
	local := Py_None
	prec, rounding, emin, emax := Py_None, Py_None, Py_None, Py_None
	capitals, clamp, status, traps := Py_None, Py_None, Py_None, Py_None
	if !parseObjectArgs(ts, args, kwargs, "|OOOOOOOOO", kwlist,
		&local, &prec, &rounding, &emin, &emax, &capitals, &clamp, &status, &traps) {
		return NULL
	}
	global := decimalCurrentContext(ts)
	if global.IsNULL() {
		return NULL
	}
	if Is(local, Py_None) {
		local = global
	} else if !PyDecContext_Check(local) {
		PyErr_SetString(ts, PyExc_TypeError, "optional argument must be a context")
		return NULL
	}
	localCopy := contextCopy(ts, local)
	if localCopy.IsNULL() {
		return NULL
	}
	if contextSetattrs(ts, localCopy, prec, rounding, emin, emax, capitals, clamp, status, traps) < 0 {
		return NULL
	}
	obj := ctxManagerNew(ts, &PyDecContextManager_Type, emptyTuple, nil)
	if obj.IsNULL() {
		return NULL
	}
	m := cast[PyDecContextManagerObject](obj.O)
	m.local = localCopy
	m.global = global
	return obj
}

func init() {
	_init_global_state()
	PyDecContextManager_Type = TypeObject{
		TpName:      "decimal.ContextManager",
		TpBasicsize: 32,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpMethods: []PyMethodDef{
			{MlName: "__enter__", MlMeth: methNoargs(ctxManagerEnter), MlFlags: METH_NOARGS},
			{MlName: "__exit__", MlMeth: methVarargs(ctxManagerExit), MlFlags: METH_VARARGS},
		},
		// orochi: no TpNew/TpInit — the type cannot be instantiated
		// from Python, as in CPython.
		layout: layoutOf[PyDecContextManagerObject](0),
	}
	registerStaticType(&PyDecContextManager_Type)
	registerStaticTypeInit(decimal_init_type_dicts)
}

func decimal_exec(ts *ThreadState, mod Value) int {
	state := decimal_get_state(ts)
	if state == nil {
		return -1
	}
	PyModule_SetState(mod, state)

	// In _decimal.c the types are created from specs, which leaves
	// __module__ in their dicts; Decimal and Context are also given it
	// explicitly. orochi: decimal_init_type_dicts has put it there.

	if PyModule_AddType(ts, mod, &PyDec_Type) < 0 {
		return -1
	}
	if PyModule_AddType(ts, mod, &PyDecContext_Type) < 0 {
		return -1
	}

	// Exceptions in signal order, then condition exceptions. Names are
	// unique across both maps, so no deduplication is needed.
	for i := range state.signalMap {
		if PyModule_AddObjectRef(ts, mod, state.signalMap[i].name, state.signalMap[i].ex) < 0 {
			return -1
		}
	}
	if PyModule_AddObjectRef(ts, mod, "DecimalException", state.decimalException) < 0 {
		return -1
	}
	for i := 1; i < len(state.condMap); i++ {
		if PyModule_AddObjectRef(ts, mod, state.condMap[i].name, state.condMap[i].ex) < 0 {
			return -1
		}
	}

	// Rounding constants.
	for i := range state.roundMap {
		if mpdec.RoundString[i] == "ROUND_TRUNC" {
			continue // EXTRA_FUNCTIONALITY is off in CPython's build
		}
		if PyModule_AddObjectRef(ts, mod, mpdec.RoundString[i], state.roundMap[i]) < 0 {
			return -1
		}
	}

	// Context templates.
	if PyModule_AddObjectRef(ts, mod, "DefaultContext", state.defaultContextTemplate) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, mod, "BasicContext", state.basicContextTemplate) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, mod, "ExtendedContext", state.extendedContextTemplate) < 0 {
		return -1
	}

	if PyModule_AddIntConstant(ts, mod, "MAX_PREC", mpdec.MPD_MAX_PREC) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, mod, "MAX_EMAX", mpdec.MPD_MAX_EMAX) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, mod, "MIN_EMIN", mpdec.MPD_MIN_EMIN) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, mod, "MIN_ETINY", mpdec.MPD_MIN_ETINY) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, mod, "IEEE_CONTEXT_MAX_BITS", mpdec.MPD_IEEE_CONTEXT_MAX_BITS) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, mod, "HAVE_CONTEXTVAR", Py_True) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, mod, "HAVE_THREADS", Py_True) < 0 {
		return -1
	}
	if PyModule_AddStringConstant(ts, mod, "__version__", "1.70") < 0 {
		return -1
	}
	if PyModule_AddStringConstant(ts, mod, "__libmpdec_version__", mpdec.Version()) < 0 {
		return -1
	}

	// numbers.Rational for comparisons, and registration with Number.
	numbers := PyImport_ImportModule(ts, "numbers")
	if numbers.IsNULL() {
		return -1
	}
	number := PyObject_GetAttrString(ts, numbers, "Number")
	if number.IsNULL() {
		return -1
	}
	reg := callMethodOneArg(ts, number, "register", typeValue(&PyDec_Type))
	if reg.IsNULL() {
		return -1
	}
	state.rational = PyObject_GetAttrString(ts, numbers, "Rational")
	if state.rational.IsNULL() {
		return -1
	}

	// DecimalTuple and the dynamic SignalDict subclass are created in
	// makeDecimalState once per interpreter; fresh re-imports reuse them.
	nt := typeValue(state.decimalTuple)
	if PyModule_AddObjectRef(ts, mod, "DecimalTuple", nt) < 0 {
		return -1
	}

	return 0
}

func decimalIEEEContext(ts *ThreadState, module Value, v Value) Value {
	bits := PyLong_AsSsize_t(ts, v)
	if bits == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	state := decimal_get_state(ts)
	if state == nil {
		return NULL
	}
	context := newDecimalContext(ts, state, &PyDecContext_Type)
	if context.IsNULL() {
		return NULL
	}
	ctx, ok := mpdec.IEEEContext(int(bits))
	if !ok {
		PyErr_SetString(ts, PyExc_ValueError,
			"argument must be a multiple of 32, with a maximum of 512")
		return NULL
	}
	asDecContext(context).ctx = ctx
	return context
}

var decimal_methods = []PyMethodDef{
	{MlName: "getcontext", MlMeth: methNoargs(decimalGetContext), MlFlags: METH_NOARGS, MlDoc: doc_getcontext},
	{MlName: "setcontext", MlMeth: methO(decimalSetContext), MlFlags: METH_O, MlDoc: doc_setcontext},
	{MlName: "localcontext", MlMeth: methVarargsKw(decimalLocalcontext), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_localcontext},
	{MlName: "IEEEContext", MlMeth: methO(decimalIEEEContext), MlFlags: METH_O, MlDoc: doc_ieee_context},
}

var decimalmoduledef = PyModuleDef{
	MName:    "_decimal",
	MDoc:     doc__decimal,
	MMethods: decimal_methods,
	MExec:    decimal_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__decimal makes the _decimal module.
func PyInit__decimal(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &decimalmoduledef)
}

func init() {
	PyImport_AppendInittab("_decimal", PyInit__decimal)
}
