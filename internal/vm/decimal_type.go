// Decimal type: string conversion, hashing, comparisons and slots of
// _decimal.c.
package vm

import (
	"math"
	"math/big"
	"unsafe"

	"github.com/i2y/orochi/internal/mpdec"
)

// decStr is dec_str: the default module context is only used for the
// value of 'capitals'.
func decStr(ts *ThreadState, self Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	if w, ok := asDecimal(self).dec.Word(); ok {
		var buf [32]byte
		if text := mpdec.WordText(w, &buf); len(text) != 0 {
			return newStrPiece(unsafe.String(&text[0], len(text)), true).value()
		}
	}
	d, upper := &asDecimal(self).dec, asDecContext(context).capitals != 0
	if mpdec.LongText(d) {
		return decLongText(ts, mpdec.ToSci, d, upper, "", "")
	}
	return PyUnicode_FromString(mpdec.ToSci(d, upper, nil))
}

func decRepr(ts *ThreadState, self Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	d, upper := &asDecimal(self).dec, asDecContext(context).capitals != 0
	if mpdec.LongText(d) {
		return decLongText(ts, mpdec.ToSci, d, upper, "Decimal('", "')")
	}
	return PyUnicode_FromString("Decimal('" + mpdec.ToSci(d, upper, nil) + "')")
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
	coeff := new(big.Int)
	if !mpdec.LongText(d) {
		coeff.SetUint64(d.CoeffMod(p.Uint64(), nil))
	} else if !decInterruptible(ts, func(wk *mpdec.Work) { coeff.SetUint64(d.CoeffMod(p.Uint64(), wk)) }) {
		return -1
	}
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

// decIntegralValue returns the int of a finite integral Mpd, or NULL with
// MemoryError when it is too large, or with the exception of a signal
// handler.
func decIntegralValue(ts *ThreadState, d *mpdec.Mpd) Value {
	var x Value
	if u, ok := d.CoeffWord(); ok {
		x = PyLong_FromUnsignedLong(u)
	} else if coeff := decCoeffBig(ts, d); coeff != nil {
		x = PyLong_FromBig(coeff)
	} else {
		return NULL
	}
	if d.Exp != 0 && !_PyLong_IsZero(x) {
		scale := long_pow(ts, PyLong_FromLong(10), PyLong_FromInt64(max(d.Exp, -d.Exp)), Py_None)
		if scale.IsNULL() {
			return NULL
		}
		if d.Exp > 0 {
			x = _PyLong_Multiply(ts, x, scale)
		} else {
			x = long_div(ts, x, scale)
		}
		if x.IsNULL() {
			return NULL
		}
	}
	if d.Isnegative() {
		x = long_neg(ts, x)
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
	var x mpdec.Mpd
	if mpdec.LongUnary(d, &workctx) {
		var ok bool
		if x, status, ok = decLongRound(ts, d, &workctx); !ok {
			return NULL
		}
	} else {
		x = mpdec.QroundToInt(d, &workctx, &status)
	}
	if decAddstatus(ts, context, status) != 0 {
		return NULL
	}
	return decIntegralValue(ts, &x)
}

func decLongRound(ts *ThreadState, d *mpdec.Mpd, ctx *mpdec.Context) (x mpdec.Mpd, status uint32, ok bool) {
	return decLongOperation(ts, ctx, func(ctx *mpdec.Context, status *uint32) mpdec.Mpd { return mpdec.QroundToInt(d, ctx, status) })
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
		if s.IsNULL() {
			return NULL
		}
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
				var vr mpdec.Mpd
				if d := &asDecimal(denv).dec; mpdec.LongMul(&vv, d, &maxctx) {
					var ok bool
					vr, st, ok = decLongOperation(ts, &maxctx, func(ctx *mpdec.Context, status *uint32) mpdec.Mpd { return mpdec.Qmul(&vv, d, ctx, status) })
					if !ok {
						return NULL, NULL, false
					}
				} else {
					vr = mpdec.Qmul(&vv, d, &maxctx, &st)
				}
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

func decLongCmp(ts *ThreadState, a, b *mpdec.Mpd) (r int, status uint32, ok bool) {
	ok = decInterruptible(ts, func(wk *mpdec.Work) { r = mpdec.Qcmp(a, b, wk, &status) })
	return r, status, ok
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
	status := uint32(0)
	var r int
	if !mpdec.LongCompare(da, db) {
		r = mpdec.Qcmp(da, db, nil, &status)
	} else {
		var ok bool
		if r, status, ok = decLongCmp(ts, da, db); !ok {
			return NULL
		}
	}
	if r == math.MaxInt {
		if da.Issnan() || db.Issnan() || (op != Py_EQ && op != Py_NE) {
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

var dec_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbAdd:         nmDecAddWord,
		NbSubtract:    nmDecSubWord,
		NbMultiply:    nmDecMulWord,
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

func init() {
	_init_global_state()
	PyDec_Type = TypeObject{
		TpName: "decimal.Decimal",
		// The spec of the type in C sets its slots, so the heap type has
		// the wrapper of each of them in its dict, those that equal the
		// slots of the base too (see specSlots).
		specSlots:     true,
		TpDoc:         dec_new__doc__,
		TpBasicsize:   104,
		TpRepr:        decRepr,
		TpStr:         decStr,
		TpHash:        decHash,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
		TpRichcompare: decRichcompare,
		TpMethods: []PyMethodDef{
			// Unary arithmetic functions, optional context arg
			{MlName: "exp", MlMeth: decUnaryFuncVA("exp", mpdec.Qexp, mpdec.LongExp), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_exp__doc__},
			{MlName: "ln", MlMeth: decUnaryFuncVA("ln", mpdec.Qln, mpdec.LongExp), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_ln__doc__},
			{MlName: "log10", MlMeth: decUnaryFuncVA("log10", mpdec.Qlog10, mpdec.LongExp), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_log10__doc__},
			{MlName: "next_minus", MlMeth: decUnaryFuncVA("next_minus", mpdec.QnextMinus, mpdec.LongPadded), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_next_minus__doc__},
			{MlName: "next_plus", MlMeth: decUnaryFuncVA("next_plus", mpdec.QnextPlus, mpdec.LongPadded), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_next_plus__doc__},
			{MlName: "normalize", MlMeth: decUnaryFuncVA("normalize", mpdec.Qreduce, mpdec.LongUnary), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_normalize__doc__},
			{MlName: "to_integral", MlMeth: decRoundingCtxParam("to_integral", decToIntegralValueImpl), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_to_integral__doc__},
			{MlName: "to_integral_exact", MlMeth: decRoundingCtxParam("to_integral_exact", decToIntegralExactImpl), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_to_integral_exact__doc__},
			{MlName: "to_integral_value", MlMeth: decRoundingCtxParam("to_integral_value", decToIntegralValueImpl), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_to_integral_value__doc__},
			{MlName: "sqrt", MlMeth: decUnaryFuncVA("sqrt", mpdec.Qsqrt, mpdec.LongSqrt), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_sqrt__doc__},

			// Binary arithmetic functions, optional context arg
			{MlName: "compare", MlMeth: decBinaryFuncVA("compare", decCompare, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_compare__doc__},
			{MlName: "compare_signal", MlMeth: decBinaryFuncVA("compare_signal", decCompareSignal, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_compare_signal__doc__},
			{MlName: "max", MlMeth: decBinaryFuncVA("max", mpdec.Qmax, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_max__doc__},
			{MlName: "max_mag", MlMeth: decBinaryFuncVA("max_mag", mpdec.QmaxMag, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_max_mag__doc__},
			{MlName: "min", MlMeth: decBinaryFuncVA("min", mpdec.Qmin, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_min__doc__},
			{MlName: "min_mag", MlMeth: decBinaryFuncVA("min_mag", mpdec.QminMag, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_min_mag__doc__},
			{MlName: "next_toward", MlMeth: decBinaryFuncVA("next_toward", mpdec.QnextToward, mpdec.LongPadded2), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_next_toward__doc__},
			{MlName: "quantize", MlMeth: methMethod(decQuantize), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_quantize__doc__},
			{MlName: "remainder_near", MlMeth: decBinaryFuncVA("remainder_near", mpdec.QremNear, mpdec.LongDivmod), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_remainder_near__doc__},

			// Ternary arithmetic functions, optional context arg
			{MlName: "fma", MlMeth: decTernaryFuncVA("fma", mpdec.Qfma, mpdec.LongFma), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_fma__doc__},

			// Boolean functions, no context arg
			{MlName: "is_canonical", MlMeth: methNoargs(func(ts *ThreadState, self Value) Value { return Py_True }), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal_is_canonical__doc__},
			{MlName: "is_finite", MlMeth: decBoolFunc(func(d *mpdec.Mpd) bool { return d.Isfinite() }), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal_is_finite__doc__},
			{MlName: "is_infinite", MlMeth: decBoolFunc(func(d *mpdec.Mpd) bool { return d.Isinfinite() }), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal_is_infinite__doc__},
			{MlName: "is_nan", MlMeth: decBoolFunc(func(d *mpdec.Mpd) bool { return d.Isnan() }), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal_is_nan__doc__},
			{MlName: "is_qnan", MlMeth: decBoolFunc(func(d *mpdec.Mpd) bool { return d.Isqnan() }), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal_is_qnan__doc__},
			{MlName: "is_snan", MlMeth: decBoolFunc(func(d *mpdec.Mpd) bool { return d.Issnan() }), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal_is_snan__doc__},
			{MlName: "is_signed", MlMeth: decBoolFunc(func(d *mpdec.Mpd) bool { return d.Isnegative() }), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal_is_signed__doc__},
			{MlName: "is_zero", MlMeth: decBoolFunc(func(d *mpdec.Mpd) bool { return d.Iszero() }), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal_is_zero__doc__},

			// Boolean functions, optional context arg
			{MlName: "is_normal", MlMeth: decBoolFuncVA("is_normal", func(d *mpdec.Mpd, c *mpdec.Context) bool {
				return d.Isfinite() && !d.Iszero() && d.Isnormal(c)
			}), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_is_normal__doc__},
			{MlName: "is_subnormal", MlMeth: decBoolFuncVA("is_subnormal", func(d *mpdec.Mpd, c *mpdec.Context) bool {
				return d.Issubnormal(c)
			}), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_is_subnormal__doc__},

			// Unary functions, no context arg
			{MlName: "adjusted", MlMeth: methNoargs(decAdjusted), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal_adjusted__doc__},
			{MlName: "canonical", MlMeth: methNoargs(decReturnSelf), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal_canonical__doc__},
			{MlName: "conjugate", MlMeth: methNoargs(decReturnSelf), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal_conjugate__doc__},
			{MlName: "radix", MlMeth: decNoArgs("radix", decRadix), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_radix__doc__},

			// Unary functions, optional context arg for conversion errors
			{MlName: "copy_abs", MlMeth: decNoArgs("copy_abs", decCopyAbs), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_copy_abs__doc__},
			{MlName: "copy_negate", MlMeth: decNoArgs("copy_negate", decCopyNegate), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_copy_negate__doc__},

			// Unary functions, optional context arg
			{MlName: "logb", MlMeth: decUnaryFuncVA("logb", mpdec.Qlogb, mpdec.LongUnary), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_logb__doc__},
			{MlName: "logical_invert", MlMeth: decUnaryFuncVA("logical_invert", mpdec.Qinvert, mpdec.LongPadded), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_logical_invert__doc__},
			{MlName: "number_class", MlMeth: decCtxParam("number_class", decNumberClass), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_number_class__doc__},
			{MlName: "to_eng_string", MlMeth: decCtxParam("to_eng_string", decToEngString), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_to_eng_string__doc__},

			// Binary functions, optional context arg for conversion errors
			{MlName: "compare_total", MlMeth: decBinaryFuncVANoCtx("compare_total", decCompareTotal), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_compare_total__doc__},
			{MlName: "compare_total_mag", MlMeth: decBinaryFuncVANoCtx("compare_total_mag", decCompareTotalMag), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_compare_total_mag__doc__},
			{MlName: "copy_sign", MlMeth: decOtherCtxParam("copy_sign", decCopySign), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_copy_sign__doc__},
			{MlName: "same_quantum", MlMeth: decOtherCtxParam("same_quantum", decSameQuantum), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_same_quantum__doc__},

			// Binary functions, optional context arg
			{MlName: "logical_and", MlMeth: decBinaryFuncVA("logical_and", mpdec.Qand, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_logical_and__doc__},
			{MlName: "logical_or", MlMeth: decBinaryFuncVA("logical_or", mpdec.Qor, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_logical_or__doc__},
			{MlName: "logical_xor", MlMeth: decBinaryFuncVA("logical_xor", mpdec.Qxor, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_logical_xor__doc__},
			{MlName: "rotate", MlMeth: decBinaryFuncVA("rotate", mpdec.Qrotate, mpdec.LongPadded2), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_rotate__doc__},
			{MlName: "scaleb", MlMeth: decBinaryFuncVA("scaleb", mpdec.Qscaleb, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_scaleb__doc__},
			{MlName: "shift", MlMeth: decBinaryFuncVA("shift", mpdec.Qshift, mpdec.LongPadded2), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_shift__doc__},

			// Miscellaneous
			{MlName: "from_float", MlMeth: decPosonly1("from_float", decFromFloat), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS | METH_CLASS, MlDoc: _decimal_Decimal_from_float__doc__},
			{MlName: "from_number", MlMeth: decPosonly1("from_number", decFromNumber), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS | METH_CLASS, MlDoc: _decimal_Decimal_from_number__doc__},
			{MlName: "as_tuple", MlMeth: decNoArgs("as_tuple", decAsTuple), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_as_tuple__doc__},
			{MlName: "as_integer_ratio", MlMeth: decNoArgs("as_integer_ratio", decAsIntegerRatio), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal_as_integer_ratio__doc__},

			// Special methods
			{MlName: "__copy__", MlMeth: methNoargs(decReturnSelf), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal___copy____doc__},
			{MlName: "__deepcopy__", MlMeth: methO(func(ts *ThreadState, self, memo Value) Value { return self }), MlFlags: METH_O, MlDoc: _decimal_Decimal___deepcopy____doc__},
			{MlName: "__format__", MlMeth: methMethod(decFormatMethod), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal___format____doc__},
			{MlName: "__reduce__", MlMeth: methNoargs(decReduce), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal___reduce____doc__},
			{MlName: "__round__", MlMeth: methMethod(decRoundMethod), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal___round____doc__},
			{MlName: "__ceil__", MlMeth: decNoArgs("__ceil__", decCeil), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal___ceil____doc__},
			{MlName: "__floor__", MlMeth: decNoArgs("__floor__", decFloor), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal___floor____doc__},
			{MlName: "__trunc__", MlMeth: decNoArgs("__trunc__", decTrunc), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Decimal___trunc____doc__},
			{MlName: "__complex__", MlMeth: methNoargs(decComplex), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal___complex____doc__},
			{MlName: "__sizeof__", MlMeth: methNoargs(decSizeof), MlFlags: METH_NOARGS, MlDoc: _decimal_Decimal___sizeof____doc__},
		},
		TpGetset: []PyGetSetDef{
			{Name: "real", Get: func(ts *ThreadState, self Value, closure any) Value { return self }},
			{Name: "imag", Get: func(ts *ThreadState, self Value, closure any) Value {
				// dec_imag allocates an exact Decimal, whatever the type of self.
				return PyDec_FromMpd(ts, mpdec.Settriple(mpdec.MPD_POS, 0, 0), nil)
			}},
		},
		TpNew:     decNew,
		layout:    layoutOf[PyDecObject](0),
		TypeSlots: &dec_slots,
	}
	registerStaticType(&PyDec_Type)
}
