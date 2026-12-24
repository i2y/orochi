// Decimal object construction and conversion of _decimal.c.
package vm

import (
	"math"
	"math/big"
	"math/bits"
	"strings"

	"github.com/i2y/orochi/internal/mpdec"
)

func newDecimalObject(ts *ThreadState, typ *TypeObject) Value {
	v := PyType_GenericAlloc(ts, typ, 0)
	if v.IsNULL() {
		return v
	}
	d := asDecimal(v)
	d.hash = -1
	d.dec = mpdec.NewZero()
	return v
}

// PyDec_FromMpd returns an exact Decimal holding x. It does not apply a
// context; callers apply conversion or arithmetic status themselves.
func PyDec_FromMpd(ts *ThreadState, x mpdec.Mpd, ctx *mpdec.Context) Value {
	_ = ctx
	// PyType_GenericAlloc of a type without a finalizer.
	d := &PyDecObject{Object: Object{ObType: &PyDec_Type}, hash: -1, dec: x}
	return Value{O: &d.Object}
}

func PyDec_FromMpdType(ts *ThreadState, typ *TypeObject, x mpdec.Mpd) Value {
	v := newDecimalObject(ts, typ)
	if v.IsNULL() {
		return v
	}
	asDecimal(v).dec = x
	return v
}

// decNumericAsASCII is numeric_as_ascii. ok is false when an exception is set.
func decNumericAsASCII(ts *ThreadState, u Value, stripWS, ignoreUnderscores bool) (text string, ok bool) {
	// orochi: an ASCII string is its own result, unless something is taken
	// out of its middle.
	if s := asStr(u); PyUnicode_IS_ASCII(s) {
		data := s.data
		if stripWS {
			for len(data) > 0 && _Py_ascii_whitespace[data[len(data)-1]] != 0 {
				data = data[:len(data)-1]
			}
			for len(data) > 0 && _Py_ascii_whitespace[data[0]] != 0 {
				data = data[1:]
			}
		}
		if strings.IndexByte(data, 0) < 0 && !(ignoreUnderscores && strings.IndexByte(data, '_') >= 0) {
			return data, true
		}
	}
	runes := asStr(u).runes()
	if stripWS {
		for len(runes) > 0 && Py_UNICODE_ISSPACE(runes[len(runes)-1]) {
			runes = runes[:len(runes)-1]
		}
		for len(runes) > 0 && Py_UNICODE_ISSPACE(runes[0]) {
			runes = runes[1:]
		}
	}
	var b strings.Builder
	b.Grow(len(runes))
	for i, ch := range runes {
		if i%decCheckItems == decCheckItems-1 && PyErr_CheckSignals(ts) != 0 {
			return "", false
		}
		if ignoreUnderscores && ch == '_' {
			continue
		}
		if 0 < ch && ch <= 127 {
			b.WriteByte(byte(ch))
			continue
		}
		if Py_UNICODE_ISSPACE(ch) {
			b.WriteByte(' ')
			continue
		}
		d := Py_UNICODE_TODECIMAL(ch)
		if d < 0 {
			return "", true
		}
		b.WriteByte(byte('0' + d))
	}
	return b.String(), true
}

func PyDecType_FromCString(ts *ThreadState, typ *TypeObject, s string, context Value) Value {
	v := newDecimalObject(ts, typ)
	if v.IsNULL() {
		return v
	}
	c := asDecContext(context)
	x, status, ok := decSetString(ts, s, &c.ctx)
	if !ok {
		return NULL
	}
	asDecimal(v).dec = x
	if decAddstatus(ts, context, status) != 0 {
		return NULL
	}
	return v
}

func PyDecType_FromCStringExact(ts *ThreadState, typ *TypeObject, s string, context Value) Value {
	v := newDecimalObject(ts, typ)
	if v.IsNULL() {
		return v
	}
	maxctx := mpdec.Maxcontext()
	x, status, ok := decSetString(ts, s, &maxctx)
	if !ok {
		return NULL
	}
	asDecimal(v).dec = x
	if status&(mpdec.MPD_Inexact|mpdec.MPD_Rounded|mpdec.MPD_Clamped) != 0 {
		st := uint32(0)
		asDecimal(v).dec = mpdec.Seterror(mpdec.MPD_Invalid_operation, &st)
		status |= st
	}
	status &= mpdec.MPD_Errors
	if decAddstatus(ts, context, status) != 0 {
		return NULL
	}
	return v
}

func PyDecType_FromUnicodeExactWS(ts *ThreadState, typ *TypeObject, u Value, context Value) Value {
	s, ok := decNumericAsASCII(ts, u, true, true)
	if !ok {
		return NULL
	}
	return PyDecType_FromCStringExact(ts, typ, s, context)
}

func PyDecType_FromUnicode(ts *ThreadState, typ *TypeObject, u Value, context Value) Value {
	s, ok := decNumericAsASCII(ts, u, false, false)
	if !ok {
		return NULL
	}
	return PyDecType_FromCString(ts, typ, s, context)
}

// mpdFromPythonLong is the conversion of dec_from_long: an int that
// PyLong_Export gives as a value, one that fits in an int64, is set with
// mpd_qset_i64, and any other from its digits. orochi: ok is false, with an
// exception set, when a signal's handler or the cancellation of a Run
// interrupts the conversion of a large one (longWork).
func mpdFromPythonLong(ts *ThreadState, v Value, ctx *mpdec.Context, status *uint32) (d mpdec.Mpd, ok bool) {
	if small, b := longValue(v); b == nil {
		return mpdec.QsetI64(small, ctx, status), true
	}
	x := longBig(v)
	if x.BitLen() > 3*longPieceDigits {
		w := &longWork{ts: ts}
		digits := w.decimal(x)
		if w.failed {
			return mpdec.Mpd{}, false
		}
		d, st, ok := decSetString(ts, digits, ctx)
		*status |= st
		return d, ok
	}
	sign := uint8(mpdec.MPD_POS)
	abs := x
	if x.Sign() < 0 {
		sign = mpdec.MPD_NEG
		abs = new(big.Int).Neg(x)
	}
	return mpdec.QsetBig(abs, sign, ctx, status), true
}

func PyDecType_FromLong(ts *ThreadState, typ *TypeObject, v Value, context Value) Value {
	if !PyLong_Check(v) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be an integer")
		return NULL
	}
	status := uint32(0)
	out := newDecimalObject(ts, typ)
	if out.IsNULL() {
		return out
	}
	c := asDecContext(context)
	x, ok := mpdFromPythonLong(ts, v, &c.ctx, &status)
	if !ok {
		return NULL
	}
	asDecimal(out).dec = x
	if decAddstatus(ts, context, status) != 0 {
		return NULL
	}
	return out
}

func PyDecType_FromLongExact(ts *ThreadState, typ *TypeObject, v Value, context Value) Value {
	if !PyLong_Check(v) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be an integer")
		return NULL
	}
	status := uint32(0)
	maxctx := mpdec.Maxcontext()
	x, ok := mpdFromPythonLong(ts, v, &maxctx, &status)
	if !ok {
		return NULL
	}
	if status&(mpdec.MPD_Inexact|mpdec.MPD_Rounded|mpdec.MPD_Clamped) != 0 {
		st := uint32(0)
		x = mpdec.Seterror(mpdec.MPD_Invalid_operation, &st)
		status |= st
	}
	status &= mpdec.MPD_Errors
	if decAddstatus(ts, context, status) != 0 {
		return NULL
	}
	return PyDec_FromMpdType(ts, typ, x)
}

func mpdFromFloat(x float64) mpdec.Mpd {
	sign := uint8(mpdec.MPD_POS)
	if math.Signbit(x) {
		sign = mpdec.MPD_NEG
	}
	if math.IsNaN(x) {
		return mpdec.Setspecial(mpdec.MPD_POS, mpdec.MPD_NAN)
	}
	if math.IsInf(x, 0) {
		return mpdec.Setspecial(sign, mpdec.MPD_INF)
	}
	if x == 0 {
		return mpdec.Settriple(sign, 0, 0)
	}
	ax := math.Abs(x)
	frac, exp := math.Frexp(ax) // ax = frac * 2**exp, frac in [1/2,1)
	mant := uint64(frac * (1 << 53))
	exp -= 53
	// orochi: CPython uses float.as_integer_ratio(), which reduces the
	// fraction; the denominator is then the minimal power of two. Shifting
	// out trailing zero bits here is the same reduction.
	tz := bits.TrailingZeros64(mant)
	mant >>= uint(tz)
	exp += tz
	coeff := new(big.Int).SetUint64(mant)
	decimalExp := int64(0)
	if exp >= 0 {
		coeff.Lsh(coeff, uint(exp))
	} else {
		k := uint(-exp)
		mul := new(big.Int).Exp(big.NewInt(5), big.NewInt(int64(k)), nil)
		coeff.Mul(coeff, mul)
		decimalExp = -int64(k)
	}
	ctx := mpdec.Maxcontext()
	st := uint32(0)
	r := mpdec.QsetBig(coeff, sign, &ctx, &st)
	r.Exp = decimalExp
	return r
}

func PyDecType_FromFloatExact(ts *ThreadState, typ *TypeObject, v Value, context Value) Value {
	if PyLong_Check(v) {
		return PyDecType_FromLongExact(ts, typ, v, context)
	}
	if !PyFloat_Check(v) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be int or float")
		return NULL
	}
	x := PyFloat_AsDouble(ts, v)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyDec_FromMpdType(ts, typ, mpdFromFloat(x))
}

func PyDecType_FromFloat(ts *ThreadState, typ *TypeObject, v Value, context Value) Value {
	dec := PyDecType_FromFloatExact(ts, typ, v, context)
	if dec.IsNULL() {
		return dec
	}
	status := uint32(0)
	c := asDecContext(context)
	asDecimal(dec).dec = mpdec.Qfinalize(asDecimal(dec).dec, &c.ctx, &status)
	if decAddstatus(ts, context, status) != 0 {
		return NULL
	}
	return dec
}

func PyDecType_FromDecimalExact(ts *ThreadState, typ *TypeObject, v Value, context Value) Value {
	if typ == &PyDec_Type && PyDec_CheckExact(v) {
		return v
	}
	return PyDec_FromMpdType(ts, typ, asDecimal(v).dec)
}

func decApply(ts *ThreadState, v Value, context Value) Value {
	status := uint32(0)
	c := asDecContext(context)
	x := asDecimal(v).dec
	if mpdec.LongUnary(&x, &c.ctx) {
		return decLongApply(ts, x, context)
	}
	x = mpdec.Qfinalize(x, &c.ctx, &status)
	if decAddstatus(ts, context, status) != 0 {
		return NULL
	}
	return PyDec_FromMpd(ts, x, &c.ctx)
}

func decLongApply(ts *ThreadState, x mpdec.Mpd, context Value) Value {
	return decLongResult(ts, context, &asDecContext(context).ctx,
		func(ctx *mpdec.Context, status *uint32) mpdec.Mpd { return mpdec.Qfinalize(x, ctx, status) })
}

func PyDec_FromObject(ts *ThreadState, v Value, context Value) Value {
	state := asDecContext(context).state
	if v.IsNULL() {
		return PyDecType_FromLong(ts, &PyDec_Type, MakeInt(0), context)
	}
	if PyDec_Check(v) {
		ctx := &asDecContext(context).ctx
		d := asDecimal(v).dec
		if d.Isnan() && d.Digits > ctx.Prec-int64(ctx.Clamp) {
			if decAddstatus(ts, context, mpdec.MPD_Conversion_syntax) != 0 {
				return NULL
			}
			return PyDec_FromMpd(ts, mpdec.Setspecial(mpdec.MPD_POS, mpdec.MPD_NAN), ctx)
		}
		return decApply(ts, v, context)
	}
	if PyUnicode_Check(v) {
		return PyDecType_FromUnicode(ts, &PyDec_Type, v, context)
	}
	if PyLong_Check(v) {
		return PyDecType_FromLong(ts, &PyDec_Type, v, context)
	}
	if PyTuple_Check(v) || PyList_Check(v) {
		return PyDecType_FromSequence(ts, &PyDec_Type, v, context)
	}
	if PyFloat_Check(v) {
		if decAddstatus(ts, context, mpdec.MPD_Not_implemented) != 0 {
			return NULL
		}
		return PyDecType_FromFloat(ts, &PyDec_Type, v, context)
	}
	PyErr_Format(ts, PyExc_TypeError, "conversion from %s to Decimal is not supported", Py_TYPE(v).TpName)
	_ = state
	return NULL
}

func PyDecType_FromObjectExact(ts *ThreadState, typ *TypeObject, v Value, context Value) Value {
	if v.IsNULL() {
		return PyDecType_FromLongExact(ts, typ, MakeInt(0), context)
	}
	if PyDec_Check(v) {
		return PyDecType_FromDecimalExact(ts, typ, v, context)
	}
	if PyUnicode_Check(v) {
		return PyDecType_FromUnicodeExactWS(ts, typ, v, context)
	}
	if PyLong_Check(v) {
		return PyDecType_FromLongExact(ts, typ, v, context)
	}
	if PyTuple_Check(v) || PyList_Check(v) {
		return PyDecType_FromSequenceExact(ts, typ, v, context)
	}
	if PyFloat_Check(v) {
		if decAddstatus(ts, context, mpdec.MPD_Not_implemented) != 0 {
			return NULL
		}
		return PyDecType_FromFloatExact(ts, typ, v, context)
	}
	PyErr_Format(ts, PyExc_TypeError, "conversion from %s to Decimal is not supported", Py_TYPE(v).TpName)
	return NULL
}

var decNewParser = decParser("Decimal", "value", "context")

func decNew(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var v, context Value
	if !decUnpack(ts, decNewParser, args, kwds, 0, 2, &v, &context) {
		return NULL
	}
	if context.IsNULL() {
		context = decimalCurrentContext(ts)
		if context.IsNULL() {
			return NULL
		}
	} else if Is(context, Py_None) {
		context = decimalCurrentContext(ts)
		if context.IsNULL() {
			return NULL
		}
	} else if !PyDecContext_Check(context) {
		PyErr_SetString(ts, PyExc_TypeError, "optional argument must be a context")
		return NULL
	}
	return PyDecType_FromObjectExact(ts, typ, v, context)
}
