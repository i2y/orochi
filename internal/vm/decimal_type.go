// Decimal type: string conversion, hashing, comparisons and slots of
// _decimal.c.
package vm

import (
	"math"
	"math/big"

	"github.com/i2y/orochi/internal/mpdec"
)

// decStr is dec_str: the default module context is only used for the
// value of 'capitals'.
func decStr(ts *ThreadState, self Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	return PyUnicode_FromString(mpdec.ToSci(&asDecimal(self).dec, asDecContext(context).capitals != 0))
}

func decRepr(ts *ThreadState, self Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	return PyUnicode_FromString("Decimal('" + mpdec.ToSci(&asDecimal(self).dec, asDecContext(context).capitals != 0) + "')")
}

// decReduce is dec_reduce: (type(self), (str(self),)), where str uses the
// current context's capitals.
func decReduce(ts *ThreadState, self Value) Value {
	str := decStr(ts, self)
	if str.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(typeValue(Py_TYPE(self)), PyTuple_Pack(str))
}

// decHashValue implements _dec_hash: the numeric-tower hash modulo
// 2**61-1, identical for numerically equal int, float, Fraction and
// Decimal values.
func decHashValue(ts *ThreadState, self Value) int64 {
	d := &asDecimal(self).dec
	if d.Isspecial() {
		if d.Issnan() {
			PyErr_SetString(ts, PyExc_TypeError, "Cannot hash a signaling NaN value")
			return -1
		}
		if d.Isnan() {
			return PyObject_GenericHash(ts, self)
		}
		if d.Isnegative() {
			return -314159
		}
		return 314159
	}

	p := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 61), big.NewInt(1)) // 2**61-1
	inv10 := big.NewInt(2075258708292324556)                                  // inverse of 10 mod p
	coeff := d.Coeff.Big()
	exp := d.Exp

	expHash := new(big.Int)
	if exp >= 0 {
		expHash.Exp(big.NewInt(10), big.NewInt(exp), p)
	} else {
		expHash.Exp(inv10, big.NewInt(-exp), p)
	}
	result := new(big.Int).Mul(coeff, expHash)
	result.Mod(result, p)
	h := result.Int64()
	if d.Isnegative() {
		h = -h
	}
	if h == -1 {
		h = -2
	}
	return h
}

func decHash(ts *ThreadState, self Value) int64 {
	d := asDecimal(self)
	if d.hash == -1 {
		d.hash = decHashValue(ts, self)
	}
	return d.hash
}

// decIntegralValue returns the exact integer of a finite integral Mpd as a
// big.Int.
func decIntegralValue(d *mpdec.Mpd) *big.Int {
	x := new(big.Int).Set(d.Coeff.Big())
	if d.Exp >= 0 {
		x.Mul(x, new(big.Int).Exp(big.NewInt(10), big.NewInt(d.Exp), nil))
	} else {
		x.Quo(x, new(big.Int).Exp(big.NewInt(10), big.NewInt(-d.Exp), nil))
	}
	if d.Isnegative() {
		x.Neg(x)
	}
	return x
}

func decAsLong(ts *ThreadState, self Value, context Value, round int) Value {
	d := &asDecimal(self).dec
	if d.Isspecial() {
		if d.Isnan() {
			PyErr_SetString(ts, PyExc_ValueError, "cannot convert NaN to integer")
		} else {
			PyErr_SetString(ts, PyExc_OverflowError, "cannot convert Infinity to integer")
		}
		return NULL
	}
	status := uint32(0)
	workctx := asDecContext(context).ctx
	workctx.Round = round
	workctx.Traps = 0
	x := mpdec.QroundToInt(d, &workctx, &status)
	if decAddstatus(ts, context, status) != 0 {
		return NULL
	}
	return PyLong_FromBig(decIntegralValue(&x))
}

func nmDecAsLong(ts *ThreadState, self Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	return decAsLong(ts, self, context, mpdec.MPD_ROUND_DOWN)
}

func decAsFloat(ts *ThreadState, self Value) Value {
	d := &asDecimal(self).dec
	var s Value
	if d.Isnan() {
		if d.Issnan() {
			PyErr_SetString(ts, PyExc_ValueError, "cannot convert signaling NaN to float")
			return NULL
		}
		if d.Isnegative() {
			s = PyUnicode_FromString("-nan")
		} else {
			s = PyUnicode_FromString("nan")
		}
	} else {
		s = decStr(ts, self)
	}
	return PyFloat_FromString(ts, s)
}

func decCompareConvert(ts *ThreadState, v, w Value, op int, context Value) (Value, Value, bool) {
	state := asDecContext(context).state
	if PyDec_Check(w) {
		return v, w, true
	}
	if PyLong_Check(w) {
		b := PyDecType_FromLongExact(ts, &PyDec_Type, w, context)
		if b.IsNULL() {
			return NULL, NULL, false
		}
		return v, b, true
	}
	if PyFloat_Check(w) {
		if op != Py_EQ && op != Py_NE {
			if decAddstatus(ts, context, mpdec.MPD_Not_implemented) != 0 {
				return NULL, NULL, false
			}
		} else {
			asDecContext(context).ctx.Status |= mpdec.MPD_Not_implemented
		}
		b := PyDecType_FromFloatExact(ts, &PyDec_Type, w, context)
		if b.IsNULL() {
			return NULL, NULL, false
		}
		return v, b, true
	}
	if PyComplex_Check(w) && (op == Py_EQ || op == Py_NE) {
		c := PyComplex_AsCComplex(ts, w)
		if c.real == -1.0 && PyErr_Occurred(ts) != nil {
			return NULL, NULL, false
		}
		if c.imag == 0.0 {
			asDecContext(context).ctx.Status |= mpdec.MPD_Not_implemented
			f := PyFloat_FromDouble(c.real)
			b := PyDecType_FromFloatExact(ts, &PyDec_Type, f, context)
			if b.IsNULL() {
				return NULL, NULL, false
			}
			return v, b, true
		}
		return NULL, Py_NotImplemented, false
	}
	// Fractions: compare exactly by cross-multiplication.
	if !state.rational.IsNULL() {
		isRat := PyObject_IsInstance(ts, w, state.rational)
		if isRat < 0 {
			return NULL, NULL, false
		}
		if isRat > 0 {
			num := PyObject_GetAttrString(ts, w, "numerator")
			den := PyObject_GetAttrString(ts, w, "denominator")
			if num.IsNULL() || den.IsNULL() {
				return NULL, NULL, false
			}
			b := PyDecType_FromLongExact(ts, &PyDec_Type, num, context)
			if b.IsNULL() {
				return NULL, NULL, false
			}
			if !asDecimal(v).dec.Isspecial() {
				denv := PyDecType_FromLongExact(ts, &PyDec_Type, den, context)
				if denv.IsNULL() {
					return NULL, NULL, false
				}
				maxctx := mpdec.Maxcontext()
				st := uint32(0)
				// Prevent Overflow in the multiplication: the result is
				// only used in mpd_qcmp, which handles out-of-bounds
				// values. (libmpdec multiply_by_denominator)
				vv := asDecimal(v).dec
				vexp := vv.Exp
				vv.Exp = 0
				vr := mpdec.Qmul(&vv, &asDecimal(denv).dec, &maxctx, &st)
				vr.Exp = vexp
				if st != 0 {
					PyErr_SetString(ts, PyExc_ValueError, "exact conversion for comparison failed")
					return NULL, NULL, false
				}
				return PyDec_FromMpd(ts, vr, nil), b, true
			}
			return v, b, true
		}
	}
	return NULL, Py_NotImplemented, false
}

func decRichcompare(ts *ThreadState, v, w Value, op int) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	a, b, ok := decCompareConvert(ts, v, w, op, context)
	if !ok {
		if !b.IsNULL() && Is(b, Py_NotImplemented) {
			return Py_NotImplemented
		}
		return NULL
	}
	if Is(b, Py_NotImplemented) {
		return Py_NotImplemented
	}

	da := &asDecimal(a).dec
	db := &asDecimal(b).dec
	aIssnan, bIssnan := da.Issnan(), db.Issnan()
	status := uint32(0)
	r := mpdec.Qcmp(da, db, &status)
	if r == math.MaxInt {
		if aIssnan || bIssnan || (op != Py_EQ && op != Py_NE) {
			if decAddstatus(ts, context, status) != 0 {
				return NULL
			}
		}
		return PyBool_FromLong(op == Py_NE)
	}

	var res bool
	switch op {
	case Py_EQ:
		res = r == 0
	case Py_NE:
		res = r != 0
	case Py_LE:
		res = r <= 0
	case Py_GE:
		res = r >= 0
	case Py_LT:
		res = r == -1
	case Py_GT:
		res = r == 1
	}
	return PyBool_FromLong(res)
}

var decCompareParser = decParser("compare", "other", "context")

func decMethodCompare(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var other, context Value
	if !decUnpack(ts, decCompareParser, args, kwargs, 1, 2, &other, &context) {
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
	b := decConvertOp(ts, other, context, true)
	if b.IsNULL() {
		return NULL
	}
	status := uint32(0)
	r, _ := mpdec.Qcompare(&asDecimal(self).dec, &asDecimal(b).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, r, context, status)
}

func decMethodCopyAbs(ts *ThreadState, self Value) Value {
	status := uint32(0)
	return PyDec_FromMpd(ts, mpdec.QcopyAbs(&asDecimal(self).dec, &status), nil)
}

func decMethodCopyNegate(ts *ThreadState, self Value) Value {
	status := uint32(0)
	return PyDec_FromMpd(ts, mpdec.QcopyNegate(&asDecimal(self).dec, &status), nil)
}

func decPredicate(f func(*mpdec.Mpd) bool) func(ts *ThreadState, self Value) Value {
	return func(ts *ThreadState, self Value) Value {
		return PyBool_FromLong(f(&asDecimal(self).dec))
	}
}

func decMethodAdjusted(ts *ThreadState, self Value) Value {
	d := &asDecimal(self).dec
	if d.Isspecial() {
		return MakeInt(0)
	}
	return MakeInt(d.Adjexp())
}

var decSameQuantumParser = decParser("same_quantum", "other", "context")

func decMethodSameQuantum(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var other, context Value
	if !decUnpack(ts, decSameQuantumParser, args, kwargs, 1, 2, &other, &context) {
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
	b := decConvertOp(ts, other, context, true)
	if b.IsNULL() {
		return NULL
	}
	return PyBool_FromLong(mpdec.SameQuantum(&asDecimal(self).dec, &asDecimal(b).dec))
}

var decNormalizeParser = decParser("normalize", "context")

func decMethodNormalize(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var context Value
	if !decUnpack(ts, decNormalizeParser, args, kwargs, 0, 1, &context) {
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
	status := uint32(0)
	x := mpdec.Qreduce(&asDecimal(self).dec, &asDecContext(context).ctx, &status)
	return decFinishUnary(ts, x, context, status)
}

func decMethodToIntegral(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject, parser *_PyArg_Parser, exact bool) Value {
	var rounding, context Value
	if !decUnpack(ts, parser, args, kwargs, 0, 2, &rounding, &context) {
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
	status := uint32(0)
	var x mpdec.Mpd
	if exact {
		x = mpdec.QroundToIntx(&asDecimal(self).dec, &workctx, &status)
	} else {
		x = mpdec.QroundToInt(&asDecimal(self).dec, &workctx, &status)
	}
	return decFinishUnary(ts, x, context, status)
}

// decToIntegral wraps decMethodToIntegral with its parser, as the clinic
// wrappers of the to_integral family do.
func decToIntegral(fname string, exact bool) methVarargsKw {
	parser := decParser(fname, "rounding", "context")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		return decMethodToIntegral(ts, self, args, kwargs, parser, exact)
	}
}

func decMethodFloor(ts *ThreadState, self Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	return decAsLong(ts, self, context, mpdec.MPD_ROUND_FLOOR)
}

func decMethodCeil(ts *ThreadState, self Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	return decAsLong(ts, self, context, mpdec.MPD_ROUND_CEILING)
}

func decMethodTrunc(ts *ThreadState, self Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	return decAsLong(ts, self, context, mpdec.MPD_ROUND_DOWN)
}

func decMethodCopy(ts *ThreadState, self Value) Value { return self }

var decRoundParser = decParser("__round__", "")

func decRound(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var xv Value
	if !decUnpack(ts, decRoundParser, args, kwargs, 0, 1, &xv) {
		return NULL
	}
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	if !xv.IsNULL() {
		if !PyLong_Check(xv) {
			PyErr_SetString(ts, PyExc_TypeError, "optional arg must be an integer")
			return NULL
		}
		y := PyLong_AsSsize_t(ts, xv)
		if y == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		exp := int64(-y)
		if y == -9223372036854775808 {
			exp = 9223372036854775807
		}
		q := mpdec.Settriple(mpdec.MPD_POS, 1, exp)
		status := uint32(0)
		x := mpdec.Qquantize(&asDecimal(self).dec, &q, &asDecContext(context).ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
	return decAsLong(ts, self, context, mpdec.MPD_ROUND_HALF_EVEN)
}

func decMethodFloat(ts *ThreadState, self Value) Value {
	return decAsFloat(ts, self)
}

// decComplex is dec_complex: complex(float(self), 0).
func decComplex(ts *ThreadState, self Value) Value {
	f := decAsFloat(ts, self)
	if f.IsNULL() {
		return NULL
	}
	x := PyFloat_AsDouble(ts, f)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyComplex_FromDoubles(x, 0)
}

func init() {
	_init_global_state()
	PyDec_Type = TypeObject{
		TpName:        "decimal.Decimal",
		TpDoc:         doc_decimal,
		TpBasicsize:   104,
		TpRepr:        decRepr,
		TpStr:         decStr,
		TpHash:        decHash,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpRichcompare: decRichcompare,
		TpMethods: []PyMethodDef{
			{MlName: "quantize", MlMeth: methVarargsKw(decMethodQuantize), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_quantize},
			{MlName: "compare", MlMeth: methVarargsKw(decMethodCompare), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_compare},
			{MlName: "copy_abs", MlMeth: methVarargsKw(decNoargs("copy_abs", decMethodCopyAbs)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_copy_abs},
			{MlName: "copy_negate", MlMeth: methVarargsKw(decNoargs("copy_negate", decMethodCopyNegate)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_copy_negate},
			{MlName: "is_finite", MlMeth: methNoargs(decPredicate(func(d *mpdec.Mpd) bool { return d.Isfinite() })), MlFlags: METH_NOARGS, MlDoc: doc_is_finite},
			{MlName: "is_infinite", MlMeth: methNoargs(decPredicate(func(d *mpdec.Mpd) bool { return d.Isinfinite() })), MlFlags: METH_NOARGS, MlDoc: doc_is_infinite},
			{MlName: "is_nan", MlMeth: methNoargs(decPredicate(func(d *mpdec.Mpd) bool { return d.Isnan() })), MlFlags: METH_NOARGS, MlDoc: doc_is_nan},
			{MlName: "is_qnan", MlMeth: methNoargs(decPredicate(func(d *mpdec.Mpd) bool { return d.Isqnan() })), MlFlags: METH_NOARGS, MlDoc: doc_is_qnan},
			{MlName: "is_snan", MlMeth: methNoargs(decPredicate(func(d *mpdec.Mpd) bool { return d.Issnan() })), MlFlags: METH_NOARGS, MlDoc: doc_is_snan},
			{MlName: "is_signed", MlMeth: methNoargs(decPredicate(func(d *mpdec.Mpd) bool { return d.Isnegative() })), MlFlags: METH_NOARGS, MlDoc: doc_is_signed},
			{MlName: "is_zero", MlMeth: methNoargs(decPredicate(func(d *mpdec.Mpd) bool { return d.Iszero() })), MlFlags: METH_NOARGS, MlDoc: doc_is_zero},
			{MlName: "is_canonical", MlMeth: methNoargs(func(ts *ThreadState, self Value) Value { return Py_True }), MlFlags: METH_NOARGS, MlDoc: doc_is_canonical},
			{MlName: "canonical", MlMeth: methNoargs(decMethodCopy), MlFlags: METH_NOARGS, MlDoc: doc_canonical},
			{MlName: "conjugate", MlMeth: methNoargs(decMethodCopy), MlFlags: METH_NOARGS, MlDoc: doc_conjugate},
			{MlName: "__copy__", MlMeth: methNoargs(decMethodCopy), MlFlags: METH_NOARGS},
			{MlName: "__deepcopy__", MlMeth: methO(func(ts *ThreadState, self, memo Value) Value { return self }), MlFlags: METH_O},
			{MlName: "adjusted", MlMeth: methNoargs(decMethodAdjusted), MlFlags: METH_NOARGS, MlDoc: doc_adjusted},
			{MlName: "same_quantum", MlMeth: methVarargsKw(decMethodSameQuantum), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_same_quantum},
			{MlName: "normalize", MlMeth: methVarargsKw(decMethodNormalize), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_normalize},
			{MlName: "to_integral", MlMeth: methVarargsKw(decToIntegral("to_integral", false)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_to_integral},
			{MlName: "to_integral_value", MlMeth: methVarargsKw(decToIntegral("to_integral_value", false)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_to_integral_value},
			{MlName: "to_integral_exact", MlMeth: methVarargsKw(decToIntegral("to_integral_exact", true)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_to_integral_exact},
			{MlName: "__floor__", MlMeth: methVarargsKw(decNoargs("__floor__", decMethodFloor)), MlFlags: METH_VARARGS | METH_KEYWORDS},
			{MlName: "__ceil__", MlMeth: methVarargsKw(decNoargs("__ceil__", decMethodCeil)), MlFlags: METH_VARARGS | METH_KEYWORDS},
			{MlName: "__trunc__", MlMeth: methVarargsKw(decNoargs("__trunc__", decMethodTrunc)), MlFlags: METH_VARARGS | METH_KEYWORDS},
			{MlName: "__round__", MlMeth: methVarargsKw(decRound), MlFlags: METH_VARARGS | METH_KEYWORDS},
			{MlName: "__complex__", MlMeth: methNoargs(decComplex), MlFlags: METH_NOARGS},
			{MlName: "__float__", MlMeth: methNoargs(decMethodFloat), MlFlags: METH_NOARGS},
			{MlName: "radix", MlMeth: methVarargsKw(decNoargs("radix", func(ts *ThreadState, self Value) Value {
				return PyDec_FromMpd(ts, mpdec.Settriple(mpdec.MPD_POS, 10, 0), nil)
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_radix},
			{MlName: "max", MlMeth: methVarargsKw(decBinaryVA("max", mpdec.Qmax)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_max},
			{MlName: "min", MlMeth: methVarargsKw(decBinaryVA("min", mpdec.Qmin)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_min},
			{MlName: "max_mag", MlMeth: methVarargsKw(decBinaryVA("max_mag", mpdec.QmaxMag)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_max_mag},
			{MlName: "min_mag", MlMeth: methVarargsKw(decBinaryVA("min_mag", mpdec.QminMag)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_min_mag},
			{MlName: "remainder_near", MlMeth: methVarargsKw(decBinaryVA("remainder_near", mpdec.QremNear)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_remainder_near},
			{MlName: "next_toward", MlMeth: methVarargsKw(decBinaryVA("next_toward", mpdec.QnextToward)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_next_toward},
			{MlName: "logical_and", MlMeth: methVarargsKw(decBinaryVA("logical_and", mpdec.Qand)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_logical_and},
			{MlName: "logical_or", MlMeth: methVarargsKw(decBinaryVA("logical_or", mpdec.Qor)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_logical_or},
			{MlName: "logical_xor", MlMeth: methVarargsKw(decBinaryVA("logical_xor", mpdec.Qxor)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_logical_xor},
			{MlName: "rotate", MlMeth: methVarargsKw(decBinaryVA("rotate", mpdec.Qrotate)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_rotate},
			{MlName: "shift", MlMeth: methVarargsKw(decBinaryVA("shift", mpdec.Qshift)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_shift},
			{MlName: "scaleb", MlMeth: methVarargsKw(decBinaryVA("scaleb", mpdec.Qscaleb)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_scaleb},
			{MlName: "fma", MlMeth: methVarargsKw(decTernaryVA("fma", mpdec.Qfma)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_fma},
			{MlName: "next_plus", MlMeth: methVarargsKw(decUnaryVA("next_plus", mpdec.QnextPlus)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_next_plus},
			{MlName: "next_minus", MlMeth: methVarargsKw(decUnaryVA("next_minus", mpdec.QnextMinus)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_next_minus},
			{MlName: "sqrt", MlMeth: methVarargsKw(decUnaryVA("sqrt", mpdec.Qsqrt)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_sqrt},
			{MlName: "logical_invert", MlMeth: methVarargsKw(decUnaryVA("logical_invert", mpdec.Qinvert)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_logical_invert},
			{MlName: "logb", MlMeth: methVarargsKw(decUnaryVA("logb", mpdec.Qlogb)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_logb},
			{MlName: "number_class", MlMeth: methVarargsKw(decMethodNumberClass()), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_number_class},
			{MlName: "compare_signal", MlMeth: methVarargsKw(decMethodCompareSignal()), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_compare_signal},
			{MlName: "compare_total", MlMeth: methVarargsKw(decMethodCompareTotal()), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_compare_total},
			{MlName: "compare_total_mag", MlMeth: methVarargsKw(decMethodCompareTotalMag()), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_compare_total_mag},
			{MlName: "exp", MlMeth: methVarargsKw(decUnaryVA("exp", mpdec.Qexp)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_exp},
			{MlName: "ln", MlMeth: methVarargsKw(decUnaryVA("ln", mpdec.Qln)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ln},
			{MlName: "log10", MlMeth: methVarargsKw(decUnaryVA("log10", mpdec.Qlog10)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_log10},
			{MlName: "to_eng_string", MlMeth: methVarargsKw(decToEngString()), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_to_eng_string},
			{MlName: "__format__", MlMeth: methVarargsKw(decFormat), MlFlags: METH_VARARGS | METH_KEYWORDS},
			{MlName: "__sizeof__", MlMeth: methNoargs(decSizeof), MlFlags: METH_NOARGS},
			{MlName: "__reduce__", MlMeth: methNoargs(decReduce), MlFlags: METH_NOARGS},
			{MlName: "as_tuple", MlMeth: methVarargsKw(decNoargs("as_tuple", decAsTuple)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_as_tuple},
			{MlName: "as_integer_ratio", MlMeth: methVarargsKw(decNoargs("as_integer_ratio", decAsIntegerRatio)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_as_integer_ratio},
			{MlName: "from_float", MlMeth: methVarargsKw(decFromFloatKw), MlFlags: METH_VARARGS | METH_KEYWORDS | METH_CLASS, MlDoc: doc_from_float},
			{MlName: "from_number", MlMeth: methVarargsKw(decFromNumberKw), MlFlags: METH_VARARGS | METH_KEYWORDS | METH_CLASS, MlDoc: doc_from_number},
			{MlName: "copy_sign", MlMeth: methVarargsKw(decMethodCopySign()), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_copy_sign},
			{MlName: "is_normal", MlMeth: methVarargsKw(decPredicateCtx("is_normal", func(d *mpdec.Mpd, c *mpdec.Context) bool {
				return d.Isfinite() && !d.Iszero() && d.Isnormal(c)
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_is_normal},
			{MlName: "is_subnormal", MlMeth: methVarargsKw(decPredicateCtx("is_subnormal", func(d *mpdec.Mpd, c *mpdec.Context) bool {
				return d.Issubnormal(c)
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_is_subnormal},
		},
		TpGetset: []PyGetSetDef{
			{Name: "real", Get: func(ts *ThreadState, self Value, closure any) Value { return self }},
			{Name: "imag", Get: func(ts *ThreadState, self Value, closure any) Value {
				// dec_imag allocates an exact Decimal, whatever the type of self.
				return PyDec_FromMpd(ts, mpdec.Settriple(mpdec.MPD_POS, 0, 0), nil)
			}},
		},
		TpNew:  decNew,
		layout: layoutOf[PyDecObject](0),
		PyNumberMethods: PyNumberMethods{
			NbAdd:         nmDecAdd,
			NbSubtract:    nmDecSub,
			NbMultiply:    nmDecMul,
			NbRemainder:   nmDecRem,
			NbDivmod:      nmDecDivmod,
			NbNegative:    nmDecNegative,
			NbPositive:    nmDecPositive,
			NbAbsolute:    nmDecAbsolute,
			NbBool:        nmDecBool,
			NbInt:         nmDecAsLong,
			NbFloat:       decAsFloat,
			NbFloorDivide: nmDecFloorDiv,
			NbTrueDivide:  nmDecDiv,
			NbPower:       nmDecPower,
		},
	}
	registerStaticType(&PyDec_Type)
}
