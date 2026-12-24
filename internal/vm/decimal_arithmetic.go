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
// context and the operands, with ok false when the method returns res, an
// error (NULL) or NotImplemented.
func decBinaryOperands(ts *ThreadState, v, w Value) (context Value, a, b *mpdec.Mpd, res Value, ok bool) {
	context = decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL, nil, nil, NULL, false
	}
	if PyDec_CheckExact(v) && PyDec_CheckExact(w) {
		return context, &asDecimal(v).dec, &asDecimal(w).dec, NULL, true
	}
	left := decConvertOp(ts, v, context, false)
	if left.IsNULL() || Is(left, Py_NotImplemented) {
		return NULL, nil, nil, left, false
	}
	right := decConvertOp(ts, w, context, false)
	if right.IsNULL() || Is(right, Py_NotImplemented) {
		return NULL, nil, nil, right, false
	}
	return context, &asDecimal(left).dec, &asDecimal(right).dec, NULL, true
}

// The number methods are those that C's Dec_BinaryNumberMethod and
// Dec_UnaryNumberMethod make, one for each operation, which they call
// directly. orochi: so the status, which the operation takes by address,
// stays in the frame; through a function value, Go's escape analysis would
// move it to the heap at every operation. The short operation comes first, on
// the line that cmd/orochi/default.pgo has for it: moved, it is not inlined.

func nmDecAdd(ts *ThreadState, v, w Value) Value {
	context, a, b, res, ok := decBinaryOperands(ts, v, w)
	if !ok {
		return res
	}
	if ctx, status := &asDecContext(context).ctx, uint32(0); !mpdec.LongAdd(a, b, ctx) {
		x := mpdec.Qadd(a, b, ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
	return decLongBinary(ts, mpdec.Qadd, a, b, context)
}

func nmDecSub(ts *ThreadState, v, w Value) Value {
	context, a, b, res, ok := decBinaryOperands(ts, v, w)
	if !ok {
		return res
	}
	if ctx, status := &asDecContext(context).ctx, uint32(0); !mpdec.LongAdd(a, b, ctx) {
		x := mpdec.Qsub(a, b, ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
	return decLongBinary(ts, mpdec.Qsub, a, b, context)
}

func nmDecMul(ts *ThreadState, v, w Value) Value {
	context, a, b, res, ok := decBinaryOperands(ts, v, w)
	if !ok {
		return res
	}
	if ctx, status := &asDecContext(context).ctx, uint32(0); !mpdec.LongMul(a, b, ctx) {
		x := mpdec.Qmul(a, b, ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
	return decLongBinary(ts, mpdec.Qmul, a, b, context)
}

func nmDecDiv(ts *ThreadState, v, w Value) Value {
	context, a, b, res, ok := decBinaryOperands(ts, v, w)
	if !ok {
		return res
	}
	if ctx, status := &asDecContext(context).ctx, uint32(0); !mpdec.LongDiv(a, b, ctx) {
		x := mpdec.Qdiv(a, b, ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
	return decLongBinary(ts, mpdec.Qdiv, a, b, context)
}

func nmDecRem(ts *ThreadState, v, w Value) Value {
	context, a, b, res, ok := decBinaryOperands(ts, v, w)
	if !ok {
		return res
	}
	if ctx, status := &asDecContext(context).ctx, uint32(0); !mpdec.LongDivmod(a, b, ctx) {
		x := mpdec.Qrem(a, b, ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
	return decLongBinary(ts, mpdec.Qrem, a, b, context)
}

func nmDecFloorDiv(ts *ThreadState, v, w Value) Value {
	context, a, b, res, ok := decBinaryOperands(ts, v, w)
	if !ok {
		return res
	}
	if ctx, status := &asDecContext(context).ctx, uint32(0); !mpdec.LongDivmod(a, b, ctx) {
		x := mpdec.Qdivint(a, b, ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
	return decLongBinary(ts, mpdec.Qdivint, a, b, context)
}

func nmDecNegative(ts *ThreadState, v Value) Value {
	context, res, ok := decUnaryOperand(ts, v)
	if !ok {
		return res
	}
	d, ctx := &asDecimal(v).dec, &asDecContext(context).ctx
	if mpdec.LongUnary(d, ctx) {
		return decLongUnary(ts, mpdec.Qminus, d, context, ctx)
	}
	status := uint32(0)
	x := mpdec.Qminus(d, ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func nmDecPositive(ts *ThreadState, v Value) Value {
	context, res, ok := decUnaryOperand(ts, v)
	if !ok {
		return res
	}
	d, ctx := &asDecimal(v).dec, &asDecContext(context).ctx
	if mpdec.LongUnary(d, ctx) {
		return decLongUnary(ts, mpdec.Qplus, d, context, ctx)
	}
	status := uint32(0)
	x := mpdec.Qplus(d, ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func nmDecAbsolute(ts *ThreadState, v Value) Value {
	context, res, ok := decUnaryOperand(ts, v)
	if !ok {
		return res
	}
	d, ctx := &asDecimal(v).dec, &asDecContext(context).ctx
	if mpdec.LongUnary(d, ctx) {
		return decLongUnary(ts, mpdec.Qabs, d, context, ctx)
	}
	status := uint32(0)
	x := mpdec.Qabs(d, ctx, &status)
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
	return decDivmod(ts, &asDecimal(aa).dec, &asDecimal(bb).dec, context)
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
		return decPowmod(ts, &asDecimal(a).dec, &asDecimal(b).dec, &asDecimal(c).dec, context)
	}
	return decPow(ts, &asDecimal(a).dec, &asDecimal(b).dec, context)
}

// decPow is mpd_qpow, and decPowmod mpd_qpowmod.
func decPow(ts *ThreadState, a, b *mpdec.Mpd, context Value) Value {
	ctx := &asDecContext(context).ctx
	if mpdec.LongPow(a, b, ctx) {
		return decLongBinary(ts, mpdec.Qpow, a, b, context)
	}
	status := uint32(0)
	x := mpdec.Qpow(a, b, ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func decPowmod(ts *ThreadState, a, b, c *mpdec.Mpd, context Value) Value {
	ctx := &asDecContext(context).ctx
	if mpdec.LongPowmod(a, b, c, ctx) {
		return decLongTernary(ts, mpdec.Qpowmod, a, b, c, context)
	}
	status := uint32(0)
	x := mpdec.Qpowmod(a, b, c, ctx, &status)
	return decFinishUnary(ts, x, context, status)
}
