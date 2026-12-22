// Per-interpreter module state of _decimal.c.
package vm

import "github.com/i2y/orochi/internal/mpdec"

func makeDecimalException(ts *ThreadState, fqname string, bases ...Value) Value {
	base := PyTuple_Pack(bases...)
	if len(bases) == 1 {
		base = bases[0]
	}
	return PyErr_NewException(ts, fqname, base, nil)
}

func makeDecimalState(ts *ThreadState) *decimalState {
	state := &decimalState{}
	state.signalMap = append([]decCondMap(nil), decSignalMapTemplate...)
	state.condMap = append([]decCondMap(nil), decCondMapTemplate...)

	state.decimalException = makeDecimalException(ts, "decimal.DecimalException", typeValue(PyExc_ArithmeticError))
	if state.decimalException.IsNULL() {
		return nil
	}

	for i := len(state.signalMap) - 1; i >= 0; i-- {
		cm := &state.signalMap[i]
		var bases []Value
		switch cm.flag {
		case mpdec.MPD_Not_implemented: // MPD_Float_operation in _decimal.c
			bases = []Value{state.decimalException, typeValue(PyExc_TypeError)}
		case mpdec.MPD_Division_by_zero:
			bases = []Value{state.decimalException, typeValue(PyExc_ZeroDivisionError)}
		case mpdec.MPD_Overflow:
			bases = []Value{state.signalMap[6].ex, state.signalMap[7].ex}
		case mpdec.MPD_Underflow:
			bases = []Value{state.signalMap[6].ex, state.signalMap[7].ex, state.signalMap[5].ex}
		default:
			bases = []Value{state.decimalException}
		}
		cm.ex = makeDecimalException(ts, cm.fqname, bases...)
		if cm.ex.IsNULL() {
			return nil
		}
	}

	state.signalTuple = PyTuple_Pack(
		state.signalMap[0].ex, state.signalMap[1].ex, state.signalMap[2].ex,
		state.signalMap[3].ex, state.signalMap[4].ex, state.signalMap[5].ex,
		state.signalMap[6].ex, state.signalMap[7].ex, state.signalMap[8].ex,
	)
	state.condMap[0].ex = state.signalMap[0].ex
	for i := 1; i < len(state.condMap); i++ {
		cm := &state.condMap[i]
		bases := []Value{state.signalMap[0].ex}
		if cm.flag == mpdec.MPD_Division_undefined {
			bases = append(bases, typeValue(PyExc_ZeroDivisionError))
		}
		cm.ex = makeDecimalException(ts, cm.fqname, bases...)
		if cm.ex.IsNULL() {
			return nil
		}
	}

	for i := range state.roundMap {
		// orochi: interned, so the rounding constants are identical
		// objects across fresh module copies, as test_decimal requires.
		state.roundMap[i] = PyUnicode_InternFromString(ts, mpdec.RoundString[i]).value()
	}

	// SignalDict = type("SignalDict", (SignalDictMixin, MutableMapping), {}).
	// orochi: created here rather than in the module init so that the
	// context templates' signal dicts already have the dynamic type and
	// fresh re-imports of the built-in module reuse it.
	collectionsAbc := PyImport_ImportModule(ts, "collections.abc")
	if collectionsAbc.IsNULL() {
		return nil
	}
	mutableMapping := PyObject_GetAttrString(ts, collectionsAbc, "MutableMapping")
	if mutableMapping.IsNULL() {
		return nil
	}
	sigdict := PyObject_CallObject(ts, typeValue(&PyType_Type),
		PyTuple_Pack(PyUnicode_FromString("SignalDict"),
			PyTuple_Pack(typeValue(&PyDecSignalDictMixin_Type), mutableMapping),
			PyDict_New()))
	if sigdict.IsNULL() {
		return nil
	}
	if !PyType_Check(sigdict) {
		PyErr_Format(ts, PyExc_TypeError, "SignalDict must be a type, not %.200s", Py_TYPE(sigdict).TpName)
		return nil
	}
	state.signalDictType = asType(sigdict)

	// DecimalTuple = collections.namedtuple("DecimalTuple", "sign digits exponent")
	collections := PyImport_ImportModule(ts, "collections")
	if collections.IsNULL() {
		return nil
	}
	namedtuple := PyObject_GetAttrString(ts, collections, "namedtuple")
	if namedtuple.IsNULL() {
		return nil
	}
	if !PyCallable_Check(namedtuple) { // PyObject_CallMethod's error
		PyErr_Format(ts, PyExc_TypeError, "attribute of type '%.200s' is not callable", Py_TYPE(namedtuple).TpName)
		return nil
	}
	nt := PyObject_CallFunctionObjArgs(ts, namedtuple,
		PyUnicode_FromString("DecimalTuple"), PyUnicode_FromString("sign digits exponent"))
	if nt.IsNULL() {
		return nil
	}
	if !PyType_Check(nt) {
		PyErr_Format(ts, PyExc_TypeError, "collections.namedtuple() must return a type, not %.200s", Py_TYPE(nt).TpName)
		return nil
	}
	state.decimalTuple = asType(nt)
	if PyDict_SetItemString(ts, _PyType_GetDict(ts, asType(nt)).value(), "__module__", PyUnicode_FromString("decimal")) < 0 {
		return nil
	}

	state.defaultContextTemplate = newDecimalContext(ts, state, &PyDecContext_Type)
	if state.defaultContextTemplate.IsNULL() {
		return nil
	}
	state.basicContextTemplate = newDecimalContext(ts, state, &PyDecContext_Type)
	if state.basicContextTemplate.IsNULL() {
		return nil
	}
	basic := asDecContext(state.basicContextTemplate)
	basic.ctx.Prec = 9
	basic.ctx.Traps |= mpdec.MPD_Underflow | mpdec.MPD_Clamped
	basic.ctx.Round = mpdec.MPD_ROUND_HALF_UP

	state.extendedContextTemplate = newDecimalContext(ts, state, &PyDecContext_Type)
	if state.extendedContextTemplate.IsNULL() {
		return nil
	}
	extended := asDecContext(state.extendedContextTemplate)
	extended.ctx.Prec = 9
	extended.ctx.Traps = 0

	state.currentContextVar = PyContextVar_New(ts, "decimal_context", NULL)
	if state.currentContextVar.IsNULL() {
		return nil
	}
	return state
}
