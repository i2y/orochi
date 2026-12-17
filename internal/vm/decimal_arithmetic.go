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

// decUnaryOperand is the start of C's Dec_UnaryNumberMethod: the current
// context, with ok false when the method returns res, an error (NULL) or
// NotImplemented.
func decUnaryOperand(ts *ThreadState, v Value) (context, res Value, ok bool) {
	context = decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL, NULL, false
	}
	if !PyDec_Check(v) {
		return NULL, Py_NotImplemented, false
	}
	return context, NULL, true
}

// decBinaryOperands is the start of C's Dec_BinaryNumberMethod: the current
// context and the operands as Decimals, with ok false when the method
// returns res, an error (NULL) or NotImplemented.
func decBinaryOperands(ts *ThreadState, v, w Value) (context, a, b, res Value, ok bool) {
	context = decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL, NULL, NULL, NULL, false
	}
	a = decConvertOp(ts, v, context, false)
	if a.IsNULL() || Is(a, Py_NotImplemented) {
		return NULL, NULL, NULL, a, false
	}
	b = decConvertOp(ts, w, context, false)
	if b.IsNULL() || Is(b, Py_NotImplemented) {
		return NULL, NULL, NULL, b, false
	}
	return context, a, b, NULL, true
}

// The number methods are those that C's Dec_BinaryNumberMethod and
// Dec_UnaryNumberMethod make, one for each operation, which they call
// directly. orochi: so the status, which the operation takes by address,
// stays in the frame; through a function value, Go's escape analysis would
// move it to the heap at every operation.

func nmDecAdd(ts *ThreadState, v, w Value) Value {
	context, a, b, res, ok := decBinaryOperands(ts, v, w)
	if !ok {
		return res
	}
	status := uint32(0)
	x := mpdec.Qadd(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func nmDecSub(ts *ThreadState, v, w Value) Value {
	context, a, b, res, ok := decBinaryOperands(ts, v, w)
	if !ok {
		return res
	}
	status := uint32(0)
	x := mpdec.Qsub(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func nmDecMul(ts *ThreadState, v, w Value) Value {
	context, a, b, res, ok := decBinaryOperands(ts, v, w)
	if !ok {
		return res
	}
	status := uint32(0)
	x := mpdec.Qmul(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func nmDecDiv(ts *ThreadState, v, w Value) Value {
	context, a, b, res, ok := decBinaryOperands(ts, v, w)
	if !ok {
		return res
	}
	status := uint32(0)
	x := mpdec.Qdiv(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func nmDecRem(ts *ThreadState, v, w Value) Value {
	context, a, b, res, ok := decBinaryOperands(ts, v, w)
	if !ok {
		return res
	}
	status := uint32(0)
	x := mpdec.Qrem(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func nmDecFloorDiv(ts *ThreadState, v, w Value) Value {
	context, a, b, res, ok := decBinaryOperands(ts, v, w)
	if !ok {
		return res
	}
	status := uint32(0)
	x := mpdec.Qdivint(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func nmDecNegative(ts *ThreadState, v Value) Value {
	context, res, ok := decUnaryOperand(ts, v)
	if !ok {
		return res
	}
	status := uint32(0)
	x := mpdec.Qminus(&asDecimal(v).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func nmDecPositive(ts *ThreadState, v Value) Value {
	context, res, ok := decUnaryOperand(ts, v)
	if !ok {
		return res
	}
	status := uint32(0)
	x := mpdec.Qplus(&asDecimal(v).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func nmDecAbsolute(ts *ThreadState, v Value) Value {
	context, res, ok := decUnaryOperand(ts, v)
	if !ok {
		return res
	}
	status := uint32(0)
	x := mpdec.Qabs(&asDecimal(v).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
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
	if !parseObjectArgs(ts, args, kwargs, "O|OO", kwlist, &expv, &rounding, &context) {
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
	workctx := asDecContext(context).ctx
	if !rounding.IsNULL() && !Is(rounding, Py_None) {
		r := decGetRound(ts, asDecContext(context).state, rounding)
		if r < 0 {
			return NULL
		}
		workctx.Round = r
	}
	b := decConvertOp(ts, expv, context, true)
	if b.IsNULL() {
		return NULL
	}
	status := uint32(0)
	x := mpdec.Qquantize(&asDecimal(self).dec, &asDecimal(b).dec, &workctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func ctxQuantize(ts *ThreadState, self Value, args *TupleObject) Value {
	var av, bv Value
	if !parseObjectArgs(ts, args, nil, "OO", nil, &av, &bv) {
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
	var av, bv Value
	cv := Py_None
	kwlist := []string{"a", "b", "modulo"}
	if !parseObjectArgs(ts, args, kwargs, "OO|O", kwlist, &av, &bv, &cv) {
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
	if !Is(cv, Py_None) {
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
