// DecimalTuple conversion and current-context management of _decimal.c.
package vm

import (
	"strconv"
	"strings"
)

func decSequenceAsTuple(ts *ThreadState, v Value, ex *TypeObject, mesg string) Value {
	if PyTuple_Check(v) {
		return v
	}
	if PyList_Check(v) {
		return PyList_AsTuple(ts, v)
	}
	PyErr_SetString(ts, ex, mesg)
	return NULL
}

func decTupleAsString(ts *ThreadState, dectuple Value) string {
	t := asTuple(dectuple)
	if len(t.ObItem) != 3 {
		PyErr_SetString(ts, PyExc_ValueError, "argument must be a sequence of length 3")
		return ""
	}
	signv := t.ObItem[0]
	if !PyLong_Check(signv) {
		PyErr_SetString(ts, PyExc_ValueError, "sign must be an integer with the value 0 or 1")
		return ""
	}
	sign := PyLong_AsLong(ts, signv)
	if sign == -1 && PyErr_Occurred(ts) != nil {
		return ""
	}
	if sign != 0 && sign != 1 {
		PyErr_SetString(ts, PyExc_ValueError, "sign must be an integer with the value 0 or 1")
		return ""
	}
	prefix := "+"
	if sign != 0 {
		prefix = "-"
	}
	isInfinite := false
	isNumeric := true
	exp := int64(0)
	expv := t.ObItem[2]
	if PyUnicode_Check(expv) {
		s := PyUnicode_AsUTF8(asStr(expv))
		switch s {
		case "F":
			prefix += "Inf"
			isInfinite = true
		case "n":
			prefix += "NaN"
		case "N":
			prefix += "sNaN"
		default:
			PyErr_SetString(ts, PyExc_ValueError, "string argument in the third position must be 'F', 'n' or 'N'")
			return ""
		}
		isNumeric = false
	} else {
		if !PyLong_Check(expv) {
			PyErr_SetString(ts, PyExc_ValueError, "exponent must be an integer")
			return ""
		}
		exp = int64(PyLong_AsSsize_t(ts, expv))
		if exp == -1 && PyErr_Occurred(ts) != nil {
			return ""
		}
	}

	digitsv := decSequenceAsTuple(ts, t.ObItem[1], PyExc_ValueError, "coefficient must be a tuple of digits")
	if digitsv.IsNULL() {
		return ""
	}
	digits := asTuple(digitsv)
	var b strings.Builder
	b.WriteString(prefix)
	if len(digits.ObItem) == 0 && isNumeric {
		b.WriteByte('0')
	}
	for i, digitv := range digits.ObItem {
		if i%decCheckItems == decCheckItems-1 && PyErr_CheckSignals(ts) != 0 {
			return ""
		}
		if !PyLong_Check(digitv) {
			PyErr_SetString(ts, PyExc_ValueError, "coefficient must be a tuple of digits")
			return ""
		}
		d := PyLong_AsLong(ts, digitv)
		if d == -1 && PyErr_Occurred(ts) != nil {
			return ""
		}
		if d < 0 || d > 9 {
			PyErr_SetString(ts, PyExc_ValueError, "coefficient must be a tuple of digits")
			return ""
		}
		if isInfinite {
			continue
		}
		b.WriteByte(byte('0' + d))
	}
	if isNumeric {
		b.WriteByte('E')
		b.WriteString(strconv.FormatInt(exp, 10))
	}
	return b.String()
}

func PyDecType_FromSequence(ts *ThreadState, typ *TypeObject, v Value, context Value) Value {
	tuple := decSequenceAsTuple(ts, v, PyExc_TypeError, "argument must be a tuple or list")
	if tuple.IsNULL() {
		return NULL
	}
	s := decTupleAsString(ts, tuple)
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyDecType_FromCString(ts, typ, s, context)
}

func PyDecType_FromSequenceExact(ts *ThreadState, typ *TypeObject, v Value, context Value) Value {
	tuple := decSequenceAsTuple(ts, v, PyExc_TypeError, "argument must be a tuple or list")
	if tuple.IsNULL() {
		return NULL
	}
	s := decTupleAsString(ts, tuple)
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyDecType_FromCStringExact(ts, typ, s, context)
}

func decimalCurrentContext(ts *ThreadState) Value {
	state := decimal_get_state(ts)
	if state == nil {
		return NULL
	}
	context := contextVarCached(ts, state.currentContextVar)
	if context.IsNULL() && PyContextVar_Get(ts, state.currentContextVar, NULL, &context) < 0 {
		return NULL
	}
	if !context.IsNULL() {
		if !Py_IS_TYPE(context, &PyDecContext_Type) && !PyDecContext_Check(context) {
			// current_context() of 3.15.
			PyErr_Format(ts, PyExc_TypeError, "current decimal context must be a Context instance, got %T", context)
			return NULL
		}
		return context
	}
	context = contextCopy(ts, state.defaultContextTemplate)
	if context.IsNULL() {
		return NULL
	}
	asDecContext(context).ctx.Status = 0
	if PyContextVar_Set(ts, state.currentContextVar, context).IsNULL() {
		return NULL
	}
	return context
}

func decimalGetContext(ts *ThreadState, module Value) Value {
	return decimalCurrentContext(ts)
}

func decimalSetContext(ts *ThreadState, module, v Value) Value {
	state := getDecimalModuleState(module)
	if !PyDecContext_Check(v) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a context")
		return NULL
	}
	// If the new context is one of the templates, make a copy (the
	// behavior of decimal.py).
	if Is(v, state.defaultContextTemplate) || Is(v, state.basicContextTemplate) || Is(v, state.extendedContextTemplate) {
		v = contextCopy(ts, v)
		if v.IsNULL() {
			return NULL
		}
		asDecContext(v).ctx.Status = 0
	}
	if PyContextVar_Set(ts, state.currentContextVar, v).IsNULL() {
		return NULL
	}
	return Py_None
}
