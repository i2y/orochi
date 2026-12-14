// Decimal numeric operations of _decimal.c.
package vm

import "github.com/i2y/orochi/internal/mpdec"

func decConvertOp(ts *ThreadState, v Value, context Value, typeErr bool) Value {
	if PyDec_Check(v) {
		return v
	}
	if PyLong_Check(v) {
		return PyDecType_FromLongExact(ts, &PyDec_Type, v, context)
	}
	if typeErr {
		PyErr_Format(ts, PyExc_TypeError, "conversion from %s to Decimal is not supported", Py_TYPE(v).TpName)
		return NULL
	}
	return Py_NotImplemented
}

func decFinishUnary(ts *ThreadState, x mpdec.Mpd, context Value, status uint32) Value {
	if decAddstatus(ts, context, status) != 0 {
		return NULL
	}
	return PyDec_FromMpd(ts, x, &asDecContext(context).ctx)
}

func decUnaryOp(ts *ThreadState, v Value, f func(*mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	if !PyDec_Check(v) {
		return Py_NotImplemented
	}
	status := uint32(0)
	x := f(&asDecimal(v).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func decBinaryOp(ts *ThreadState, v, w Value, f func(*mpdec.Mpd, *mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	a := decConvertOp(ts, v, context, false)
	if a.IsNULL() || Is(a, Py_NotImplemented) {
		return a
	}
	b := decConvertOp(ts, w, context, false)
	if b.IsNULL() || Is(b, Py_NotImplemented) {
		return b
	}
	status := uint32(0)
	x := f(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func nmDecAdd(ts *ThreadState, a, b Value) Value {
	return decBinaryOp(ts, a, b, mpdec.Qadd)
}
func nmDecSub(ts *ThreadState, a, b Value) Value {
	return decBinaryOp(ts, a, b, mpdec.Qsub)
}
func nmDecMul(ts *ThreadState, a, b Value) Value {
	return decBinaryOp(ts, a, b, mpdec.Qmul)
}
func nmDecDiv(ts *ThreadState, a, b Value) Value {
	return decBinaryOp(ts, a, b, mpdec.Qdiv)
}
func nmDecRem(ts *ThreadState, a, b Value) Value {
	return decBinaryOp(ts, a, b, mpdec.Qrem)
}
func nmDecFloorDiv(ts *ThreadState, a, b Value) Value {
	return decBinaryOp(ts, a, b, mpdec.Qdivint)
}

func nmDecNegative(ts *ThreadState, a Value) Value {
	return decUnaryOp(ts, a, mpdec.Qminus)
}
func nmDecPositive(ts *ThreadState, a Value) Value {
	return decUnaryOp(ts, a, mpdec.Qplus)
}
func nmDecAbsolute(ts *ThreadState, a Value) Value {
	return decUnaryOp(ts, a, mpdec.Qabs)
}

func nmDecBool(ts *ThreadState, a Value) int {
	d := asDecimal(a).dec
	if d.Isnan() {
		return 1
	}
	return boolToInt(!d.Iszero())
}

func nmDecDivmod(ts *ThreadState, a, b Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	aa := decConvertOp(ts, a, context, false)
	if aa.IsNULL() || Is(aa, Py_NotImplemented) {
		return aa
	}
	bb := decConvertOp(ts, b, context, false)
	if bb.IsNULL() || Is(bb, Py_NotImplemented) {
		return bb
	}
	status := uint32(0)
	q, r := mpdec.Qdivmod(&asDecimal(aa).dec, &asDecimal(bb).dec, &asDecContext(context).ctx, &status)
	if decAddstatus(ts, context, status) != 0 {
		return NULL
	}
	return PyTuple_Pack(PyDec_FromMpd(ts, q, nil), PyDec_FromMpd(ts, r, nil))
}

func decMethodQuantize(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	kwlist := []string{"exp", "rounding", "context"}
	var expv, rounding, context Value
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, "O|OO:quantize", kwlist, &expv, &rounding, &context) {
		return NULL
	}
	if context.IsNULL() || Is(context, Py_None) {
		context = decimalCurrentContext(ts)
		if context.IsNULL() {
			return NULL
		}
	} else if !PyDecContext_Check(context) {
		PyErr_SetString(ts, PyExc_TypeError, "optional argument must be a context")
		return NULL
	}
	b := decConvertOp(ts, expv, context, true)
	if b.IsNULL() {
		return NULL
	}
	workctx := asDecContext(context).ctx
	if !rounding.IsNULL() && !Is(rounding, Py_None) {
		r := decGetRound(ts, asDecContext(context).state, rounding)
		if r < 0 {
			return NULL
		}
		workctx.Round = r
	}
	status := uint32(0)
	x := mpdec.Qquantize(&asDecimal(self).dec, &asDecimal(b).dec, &workctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func ctxQuantize(ts *ThreadState, self Value, args *TupleObject) Value {
	var av, bv Value
	if !PyArg_ParseTuple(ts, args, "OO:quantize", &av, &bv) {
		return NULL
	}
	a := decConvertOp(ts, av, self, true)
	if a.IsNULL() {
		return NULL
	}
	b := decConvertOp(ts, bv, self, true)
	if b.IsNULL() {
		return NULL
	}
	status := uint32(0)
	x := mpdec.Qquantize(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(self).ctx, &status)
	return decFinishUnary(ts, x, self, status)
}

func nmDecPower(ts *ThreadState, base, exp, mod Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	a := decConvertOp(ts, base, context, false)
	if a.IsNULL() || Is(a, Py_NotImplemented) {
		return a
	}
	b := decConvertOp(ts, exp, context, false)
	if b.IsNULL() || Is(b, Py_NotImplemented) {
		return b
	}
	if !Is(mod, Py_None) {
		c := decConvertOp(ts, mod, context, false)
		if c.IsNULL() || Is(c, Py_NotImplemented) {
			return c
		}
		status := uint32(0)
		x := mpdec.Qpowmod(&asDecimal(a).dec, &asDecimal(b).dec, &asDecimal(c).dec, &asDecContext(context).ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
	status := uint32(0)
	x := mpdec.Qpow(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func ctxPower(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var av, bv, cv Value
	kwlist := []string{"a", "b", "modulo"}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, "OO|O:power", kwlist, &av, &bv, &cv) {
		return NULL
	}
	a := decConvertOp(ts, av, self, true)
	if a.IsNULL() {
		return NULL
	}
	b := decConvertOp(ts, bv, self, true)
	if b.IsNULL() {
		return NULL
	}
	status := uint32(0)
	if !cv.IsNULL() {
		c := decConvertOp(ts, cv, self, true)
		if c.IsNULL() {
			return NULL
		}
		x := mpdec.Qpowmod(&asDecimal(a).dec, &asDecimal(b).dec, &asDecimal(c).dec, &asDecContext(self).ctx, &status)
		return decFinishUnary(ts, x, self, status)
	}
	x := mpdec.Qpow(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(self).ctx, &status)
	return decFinishUnary(ts, x, self, status)
}
