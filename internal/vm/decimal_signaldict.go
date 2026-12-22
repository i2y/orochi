// Signal dictionaries and exception/flag mapping of _decimal.c.
package vm

const invalidSignaldictErrorMsg = "invalid signal dict"
const invalidSignalsErr = "valid values for signals are:\n" +
	"  [InvalidOperation, FloatOperation, DivisionByZero,\n" +
	"   Overflow, Underflow, Subnormal, Inexact, Rounded,\n" +
	"   Clamped]"

func decFlagsAsException(state *decimalState, flags uint32) Value {
	for i := range state.signalMap {
		cm := &state.signalMap[i]
		if flags&cm.flag != 0 {
			return cm.ex
		}
	}
	return NULL
}

func decExceptionAsFlag(state *decimalState, ts *ThreadState, ex Value) uint32 {
	for i := range state.signalMap {
		if Is(state.signalMap[i].ex, ex) {
			return state.signalMap[i].flag
		}
	}
	PyErr_SetString(ts, PyExc_KeyError, invalidSignalsErr)
	return decInvalidSignals
}

func decFlagsAsList(ts *ThreadState, state *decimalState, flags uint32) Value {
	list := PyList_New(0)
	for i := range state.condMap {
		if flags&state.condMap[i].flag != 0 {
			if PyList_Append(ts, valueOf(list), state.condMap[i].ex) < 0 {
				return NULL
			}
		}
	}
	for i := 1; i < len(state.signalMap); i++ {
		if flags&state.signalMap[i].flag != 0 {
			if PyList_Append(ts, valueOf(list), state.signalMap[i].ex) < 0 {
				return NULL
			}
		}
	}
	return valueOf(list)
}

func decListAsFlags(ts *ThreadState, state *decimalState, list Value) uint32 {
	flags := uint32(0)
	l := asList(list)
	for _, item := range l.ObItem {
		x := decExceptionAsFlag(state, ts, item)
		if x&decErrors != 0 {
			return x
		}
		flags |= x
	}
	return flags
}

func decFlagsAsDict(ts *ThreadState, state *decimalState, flags uint32) Value {
	dict := PyDict_New()
	for i := range state.signalMap {
		b := Py_False
		if flags&state.signalMap[i].flag != 0 {
			b = Py_True
		}
		if PyDict_SetItem(ts, dict, state.signalMap[i].ex, b) < 0 {
			return NULL
		}
	}
	return dict
}

func decDictAsFlags(ts *ThreadState, state *decimalState, val Value) uint32 {
	if !PyAnyDict_Check(val) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a signal dict")
		return decInvalidSignals
	}
	if PyDict_Size(ts, val) != signalMapLen {
		PyErr_SetString(ts, PyExc_KeyError, "invalid signal dict")
		return decInvalidSignals
	}
	flags := uint32(0)
	for i := range state.signalMap {
		cm := &state.signalMap[i]
		b := PyDict_GetItemWithError(ts, val, cm.ex)
		if b.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return decErrOccurred
			}
			PyErr_SetString(ts, PyExc_KeyError, "invalid signal dict")
			return decInvalidSignals
		}
		x := PyObject_IsTrue(ts, b)
		if x < 0 {
			return decErrOccurred
		}
		if x == 1 {
			flags |= cm.flag
		}
	}
	return flags
}

func signaldictLen(ts *ThreadState, self Value) int {
	if asSignalDict(self).flags == nil {
		PyErr_SetString(ts, PyExc_ValueError, invalidSignaldictErrorMsg)
		return -1
	}
	return signalMapLen
}

func signaldictIter(ts *ThreadState, self Value) Value {
	sd := asSignalDict(self)
	if sd.flags == nil {
		PyErr_SetString(ts, PyExc_ValueError, invalidSignaldictErrorMsg)
		return NULL
	}
	return PyObject_GetIter(ts, sd.state.signalTuple)
}

func signaldictGetitem(ts *ThreadState, self, key Value) Value {
	sd := asSignalDict(self)
	if sd.flags == nil {
		PyErr_SetString(ts, PyExc_ValueError, invalidSignaldictErrorMsg)
		return NULL
	}
	flag := decExceptionAsFlag(sd.state, ts, key)
	if flag&decErrors != 0 {
		return NULL
	}
	return PyBool_FromLong(*sd.flags&flag != 0)
}

func signaldictSetitem(ts *ThreadState, self, key, value Value) int {
	sd := asSignalDict(self)
	if sd.flags == nil {
		PyErr_SetString(ts, PyExc_ValueError, invalidSignaldictErrorMsg)
		return -1
	}
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError, "signal keys cannot be deleted")
		return -1
	}
	flag := decExceptionAsFlag(sd.state, ts, key)
	if flag&decErrors != 0 {
		return -1
	}
	x := PyObject_IsTrue(ts, value)
	if x < 0 {
		return -1
	}
	if sd.flags == nil {
		// orochi: the value's __bool__ called __init__ of the dict, which
		// drops the flags. C dereferences NULL.
		PyErr_SetString(ts, PyExc_ValueError, invalidSignaldictErrorMsg)
		return -1
	}
	if x == 1 {
		*sd.flags |= flag
	} else {
		*sd.flags &^= flag
	}
	return 0
}

func signaldictRepr(ts *ThreadState, self Value) Value {
	sd := asSignalDict(self)
	if sd.flags == nil {
		PyErr_SetString(ts, PyExc_ValueError, invalidSignaldictErrorMsg)
		return NULL
	}
	s := "{"
	for i := range sd.state.signalMap {
		if i != 0 {
			s += ", "
		}
		b := "False"
		if *sd.flags&sd.state.signalMap[i].flag != 0 {
			b = "True"
		}
		s += "<class '" + sd.state.signalMap[i].fqname + "'>:" + b
	}
	s += "}"
	return PyUnicode_FromString(s)
}

func signaldictRichcompare(ts *ThreadState, v, w Value, op int) Value {
	if !PyDecSignalDict_Check(v) {
		return Py_NotImplemented
	}
	sv := asSignalDict(v)
	if sv.flags == nil || !PyDecSignalDict_Check(w) && !PyAnyDict_Check(w) {
		// C only raises for a nil target or a valid comparison candidate.
		if PyDecSignalDict_Check(w) {
			PyErr_SetString(ts, PyExc_ValueError, invalidSignaldictErrorMsg)
			return NULL
		}
		return Py_NotImplemented
	}
	if op != Py_EQ && op != Py_NE {
		return Py_NotImplemented
	}
	var eq bool
	if PyDecSignalDict_Check(w) {
		sw := asSignalDict(w)
		if sw.flags == nil {
			PyErr_SetString(ts, PyExc_ValueError, invalidSignaldictErrorMsg)
			return NULL
		}
		eq = *sv.flags == *sw.flags
	} else {
		flags := decDictAsFlags(ts, sv.state, w)
		if flags&decErrors != 0 {
			if flags&decInvalidSignals != 0 {
				PyErr_Clear(ts)
				return Py_NotImplemented
			}
			return NULL
		}
		if sv.flags == nil {
			// orochi: a value's __bool__ called __init__ of the dict: see
			// signaldictSetitem.
			PyErr_SetString(ts, PyExc_ValueError, invalidSignaldictErrorMsg)
			return NULL
		}
		eq = *sv.flags == flags
	}
	if op == Py_NE {
		eq = !eq
	}
	return PyBool_FromLong(eq)
}

// signaldictInit is signaldict_init: the signal dict refers to no flags
// until a context sets them.
func signaldictInit(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	asSignalDict(self).flags = nil
	return 0
}

func signaldictCopy(ts *ThreadState, self Value) Value {
	sd := asSignalDict(self)
	if sd.flags == nil {
		PyErr_SetString(ts, PyExc_ValueError, invalidSignaldictErrorMsg)
		return NULL
	}
	return decFlagsAsDict(ts, sd.state, *sd.flags)
}

func init() {
	_init_global_state()
	PyDecSignalDictMixin_Type = TypeObject{
		TpName: "decimal.SignalDictMixin",
		// The spec of the type in C sets its slots, so the heap type has
		// the wrapper of each of them in its dict, those that equal the
		// slots of the base too (see specSlots).
		specSlots:     true,
		TpBasicsize:   24,
		TpRepr:        signaldictRepr,
		TpHash:        PyObject_HashNotImplemented,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
		TpRichcompare: signaldictRichcompare,
		TpIter:        signaldictIter,
		TpMethods:     []PyMethodDef{{MlName: "copy", MlMeth: methNoargs(signaldictCopy), MlFlags: METH_NOARGS}},
		TpInit:        signaldictInit,
		PyMappingMethods: PyMappingMethods{
			MpLength:       signaldictLen,
			MpSubscript:    signaldictGetitem,
			MpAssSubscript: signaldictSetitem,
		},
		layout: layoutOf[PyDecSignalDictObject](0),
	}
	registerStaticType(&PyDecSignalDictMixin_Type)
}
