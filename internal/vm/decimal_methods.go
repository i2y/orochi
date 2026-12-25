// Decimal and Context method wrappers of _decimal.c.
//
// The functions that build a methMethod are the code Argument Clinic
// generates for the methods of Modules/_decimal/_decimal.c
// (clinic/_decimal.c.h): each takes the parameters of the method as the
// generated wrapper does, with its parser, its counts and its messages, and
// calls the body of the method, C's _impl function, with them.
//
// orochi: the types of the module are static and its state belongs to the
// interpreter, so the bodies get that state from the thread state and ignore
// the cls argument (C's PyType_GetModuleState(cls)).
package vm

import (
	"strings"

	"github.com/i2y/orochi/internal/mpdec"
)

// decParser builds the clinic argument parser of a method named fname.
func decParser(fname string, keywords ...string) *_PyArg_Parser {
	return &_PyArg_Parser{keywords: keywords, fname: fname}
}

// decUnpack parses args and kwargs as the clinic-generated wrapper of the
// method parser describes, as _PyArg_UnpackKeywordsTo does. orochi: it is
// for the slots that take an args tuple and a kwargs dict (tp_new, tp_init).
func decUnpack(ts *ThreadState, parser *_PyArg_Parser, args *TupleObject, kwargs *DictObject, minpos, maxpos int, out ...*Value) bool {
	return _PyArg_UnpackKeywordsTo(ts, parser, args.ObItem, len(args.ObItem), kwargs, nil, minpos, maxpos, 0, out...)
}

// decContextCheckVA is C's CONTEXT_CHECK_VA: the context to use, which is
// the current one for None, or NULL with an exception set.
func decContextCheckVA(ts *ThreadState, context Value) Value {
	if Is(context, Py_None) {
		return decimalCurrentContext(ts)
	}
	if !PyDecContext_Check(context) {
		PyErr_SetString(ts, PyExc_TypeError, "optional argument must be a context")
		return NULL
	}
	return context
}

// decNoArgs wraps a method that takes no arguments, as the wrappers of the
// methods with only cls: defining_class do.
func decNoArgs(fname string, impl func(ts *ThreadState, self Value) Value) methMethod {
	message := fname + "() takes no arguments"
	return func(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
		nargs := builtinNargs(args, kwnames)
		if nargs != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
			PyErr_SetString(ts, PyExc_TypeError, message)
			return NULL
		}
		return impl(ts, self)
	}
}

// decPosonly1 wraps a method of one positional-only parameter.
func decPosonly1(fname string, impl func(ts *ThreadState, self, x Value) Value) methMethod {
	parser := decParser(fname, "")
	return func(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
		nargs := builtinNargs(args, kwnames)
		var argsbuf [1]Value

		args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
			/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
		if args == nil {
			return NULL
		}
		return impl(ts, self, args[0])
	}
}

// decPosonly2 wraps a method of two positional-only parameters.
func decPosonly2(fname string, impl func(ts *ThreadState, self, x, y Value) Value) methMethod {
	parser := decParser(fname, "", "")
	return func(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
		nargs := builtinNargs(args, kwnames)
		var argsbuf [2]Value

		args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
			/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
		if args == nil {
			return NULL
		}
		return impl(ts, self, args[0], args[1])
	}
}

// decPosonly3 wraps a method of three positional-only parameters.
func decPosonly3(fname string, impl func(ts *ThreadState, self, x, y, z Value) Value) methMethod {
	parser := decParser(fname, "", "", "")
	return func(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
		nargs := builtinNargs(args, kwnames)
		var argsbuf [3]Value

		args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
			/*minpos*/ 3 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
		if args == nil {
			return NULL
		}
		return impl(ts, self, args[0], args[1], args[2])
	}
}

// decCtxParam wraps a method of the parameter context=None.
func decCtxParam(fname string, impl func(ts *ThreadState, self, context Value) Value) methMethod {
	parser := decParser(fname, "context")
	return func(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
		nargs := builtinNargs(args, kwnames)
		var argsbuf [1]Value
		noptargs := len(args) // nargs + len(kwnames) - 0
		context := Py_None

		args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
			/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
		if args == nil {
			return NULL
		}
		if noptargs != 0 {
			context = args[0]
		}
		return impl(ts, self, context)
	}
}

// decOtherCtxParam wraps a method of the parameters other, context=None.
func decOtherCtxParam(fname string, impl func(ts *ThreadState, self, other, context Value) Value) methMethod {
	parser := decParser(fname, "other", "context")
	return func(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
		nargs := builtinNargs(args, kwnames)
		var argsbuf [2]Value
		noptargs := len(args) - 1 // nargs + len(kwnames) - 1
		context := Py_None

		args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
			/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
		if args == nil {
			return NULL
		}
		other := args[0]
		if noptargs != 0 {
			context = args[1]
		}
		return impl(ts, self, other, context)
	}
}

// decOtherThirdCtxParam wraps a method of the parameters other, third,
// context=None.
func decOtherThirdCtxParam(fname string, impl func(ts *ThreadState, self, other, third, context Value) Value) methMethod {
	parser := decParser(fname, "other", "third", "context")
	return func(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
		nargs := builtinNargs(args, kwnames)
		var argsbuf [3]Value
		noptargs := len(args) - 2 // nargs + len(kwnames) - 2
		context := Py_None

		args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
			/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
		if args == nil {
			return NULL
		}
		other := args[0]
		third := args[1]
		if noptargs != 0 {
			context = args[2]
		}
		return impl(ts, self, other, third, context)
	}
}

// decRoundingCtxParam wraps a method of the parameters rounding=None,
// context=None.
func decRoundingCtxParam(fname string, impl func(ts *ThreadState, self, rounding, context Value) Value) methMethod {
	parser := decParser(fname, "rounding", "context")
	return func(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
		nargs := builtinNargs(args, kwnames)
		var argsbuf [2]Value
		noptargs := len(args) // nargs + len(kwnames) - 0
		rounding := Py_None
		context := Py_None

		args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
			/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
		if args == nil {
			return NULL
		}
		if noptargs == 0 {
			goto skip_optional_pos
		}
		if !args[0].IsNULL() {
			rounding = args[0]
			noptargs--
			if noptargs == 0 {
				goto skip_optional_pos
			}
		}
		context = args[1]
	skip_optional_pos:
		return impl(ts, self, rounding, context)
	}
}

// The functions that make the methods of an operation f take long too, the
// function of mpdec that tells whether f may take long.

// decUnaryFuncVA is C's Dec_UnaryFuncVA of the function f.
func decUnaryFuncVA(fname string, f decUnaryOp, long func(a *mpdec.Mpd, ctx *mpdec.Context) bool) methMethod {
	return decCtxParam(fname, func(ts *ThreadState, self, context Value) Value {
		context = decContextCheckVA(ts, context)
		if context.IsNULL() {
			return NULL
		}
		da, ctx := &asDecimal(self).dec, &asDecContext(context).ctx
		if long(da, ctx) {
			return decLongUnary(ts, f, da, context, ctx)
		}
		status := uint32(0)
		x := f(da, ctx, &status)
		return decFinishUnary(ts, x, context, status)
	})
}

// decBinaryFuncVA is C's Dec_BinaryFuncVA of the function f.
func decBinaryFuncVA(fname string, f decBinaryOp, long func(a, b *mpdec.Mpd, ctx *mpdec.Context) bool) methMethod {
	return decOtherCtxParam(fname, func(ts *ThreadState, self, other, context Value) Value {
		context = decContextCheckVA(ts, context)
		if context.IsNULL() {
			return NULL
		}
		b := decConvertOp(ts, other, context, true)
		if b.IsNULL() {
			return NULL
		}
		da, db, ctx := &asDecimal(self).dec, &asDecimal(b).dec, &asDecContext(context).ctx
		if long(da, db, ctx) {
			return decLongBinary(ts, f, da, db, context)
		}
		status := uint32(0)
		x := f(da, db, ctx, &status)
		return decFinishUnary(ts, x, context, status)
	})
}

// decCompare and decCompareSignal adapt mpd_qcompare and
// mpd_qcompare_signal, which also return the comparison as an integer, to
// the function type of Dec_BinaryFuncVA.
func decCompare(a, b *mpdec.Mpd, ctx *mpdec.Context, status *uint32) mpdec.Mpd {
	r, _ := mpdec.Qcompare(a, b, ctx, status)
	return r
}

func decCompareSignal(a, b *mpdec.Mpd, ctx *mpdec.Context, status *uint32) mpdec.Mpd {
	r, _ := mpdec.QcompareSignal(a, b, ctx, status)
	return r
}

// decCompareTotal and decCompareTotalMag adapt mpd_compare_total and
// mpd_compare_total_mag, which take no context, likewise.
func decCompareTotal(a, b *mpdec.Mpd, wk *mpdec.Work) mpdec.Mpd {
	r, _ := mpdec.CompareTotal(a, b, wk)
	return r
}

func decCompareTotalMag(a, b *mpdec.Mpd, wk *mpdec.Work) mpdec.Mpd {
	r, _ := mpdec.CompareTotalMag(a, b, wk)
	return r
}

// decBinaryFuncVANoCtx is C's Dec_BinaryFuncVA_NO_CTX of the function f,
// which takes no context.
func decBinaryFuncVANoCtx(fname string, f func(a, b *mpdec.Mpd, wk *mpdec.Work) mpdec.Mpd) methMethod {
	return decOtherCtxParam(fname, func(ts *ThreadState, self, other, context Value) Value {
		context = decContextCheckVA(ts, context)
		if context.IsNULL() {
			return NULL
		}
		b := decConvertOp(ts, other, context, true)
		if b.IsNULL() {
			return NULL
		}
		return decComparison(ts, f, &asDecimal(self).dec, &asDecimal(b).dec)
	})
}

// decComparison returns the result of f, a comparison without a context.
func decComparison(ts *ThreadState, f func(a, b *mpdec.Mpd, wk *mpdec.Work) mpdec.Mpd, a, b *mpdec.Mpd) Value {
	if !mpdec.LongCompare(a, b) {
		return PyDec_FromMpd(ts, f(a, b, nil), nil)
	}
	var x mpdec.Mpd
	if !decInterruptible(ts, func(wk *mpdec.Work) { x = f(a, b, wk) }) {
		return NULL
	}
	return PyDec_FromMpd(ts, x, nil)
}

// decTernaryFuncVA is C's Dec_TernaryFuncVA of the function f.
func decTernaryFuncVA(fname string, f decTernaryOp, long func(a, b, c *mpdec.Mpd, ctx *mpdec.Context) bool) methMethod {
	return decOtherThirdCtxParam(fname, func(ts *ThreadState, self, other, third, context Value) Value {
		context = decContextCheckVA(ts, context)
		if context.IsNULL() {
			return NULL
		}
		b := decConvertOp(ts, other, context, true)
		if b.IsNULL() {
			return NULL
		}
		c := decConvertOp(ts, third, context, true)
		if c.IsNULL() {
			return NULL
		}
		da, db, dc, ctx := &asDecimal(self).dec, &asDecimal(b).dec, &asDecimal(c).dec, &asDecContext(context).ctx
		if long(da, db, dc, ctx) {
			return decLongTernary(ts, f, da, db, dc, context)
		}
		status := uint32(0)
		x := f(da, db, dc, ctx, &status)
		return decFinishUnary(ts, x, context, status)
	})
}

// decBoolFuncVA is C's Dec_BoolFuncVA of the function f.
func decBoolFuncVA(fname string, f func(*mpdec.Mpd, *mpdec.Context) bool) methMethod {
	return decCtxParam(fname, func(ts *ThreadState, self, context Value) Value {
		context = decContextCheckVA(ts, context)
		if context.IsNULL() {
			return NULL
		}
		return PyBool_FromLong(f(&asDecimal(self).dec, &asDecContext(context).ctx))
	})
}

// decBoolFunc is C's Dec_BoolFunc of the function f.
func decBoolFunc(f func(*mpdec.Mpd) bool) methNoargs {
	return func(ts *ThreadState, self Value) Value {
		return PyBool_FromLong(f(&asDecimal(self).dec))
	}
}

// decToIntegralValueImpl is _decimal_Decimal_to_integral_value_impl, which
// to_integral shares.
func decToIntegralValueImpl(ts *ThreadState, self, rounding, context Value) Value {
	context = decContextCheckVA(ts, context)
	if context.IsNULL() {
		return NULL
	}
	workctx := asDecContext(context).ctx
	if !Is(rounding, Py_None) {
		r := decGetRound(ts, asDecContext(context).state, rounding)
		if r < 0 {
			return NULL
		}
		workctx.Round = r
	}
	d := &asDecimal(self).dec
	if mpdec.LongUnary(d, &workctx) {
		return decLongUnary(ts, mpdec.QroundToInt, d, context, &workctx)
	}
	status := uint32(0)
	x := mpdec.QroundToInt(d, &workctx, &status)
	return decFinishUnary(ts, x, context, status)
}

// decToIntegralExactImpl is _decimal_Decimal_to_integral_exact_impl.
func decToIntegralExactImpl(ts *ThreadState, self, rounding, context Value) Value {
	context = decContextCheckVA(ts, context)
	if context.IsNULL() {
		return NULL
	}
	workctx := asDecContext(context).ctx
	if !Is(rounding, Py_None) {
		r := decGetRound(ts, asDecContext(context).state, rounding)
		if r < 0 {
			return NULL
		}
		workctx.Round = r
	}
	d := &asDecimal(self).dec
	if mpdec.LongUnary(d, &workctx) {
		return decLongUnary(ts, mpdec.QroundToIntx, d, context, &workctx)
	}
	status := uint32(0)
	x := mpdec.QroundToIntx(d, &workctx, &status)
	return decFinishUnary(ts, x, context, status)
}

var decQuantizeParser = decParser("quantize", "exp", "rounding", "context")

// decQuantize is _decimal_Decimal_quantize, whose parameters are exp,
// rounding=None and context=None.
func decQuantize(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	rounding := Py_None
	context := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, decQuantizeParser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	w := args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		rounding = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	context = args[2]
skip_optional_pos:
	return decQuantizeImpl(ts, self, w, rounding, context)
}

// decQuantizeImpl is _decimal_Decimal_quantize_impl.
func decQuantizeImpl(ts *ThreadState, self, w, rounding, context Value) Value {
	context = decContextCheckVA(ts, context)
	if context.IsNULL() {
		return NULL
	}
	if Is(rounding, Py_None) {
		if res, done := decQuantizeWord(ts, self, w, context); done {
			return res
		}
	}
	workctx := asDecContext(context).ctx
	if !Is(rounding, Py_None) {
		r := decGetRound(ts, asDecContext(context).state, rounding)
		if r < 0 {
			return NULL
		}
		workctx.Round = r
	}
	b := decConvertOp(ts, w, context, true)
	if b.IsNULL() {
		return NULL
	}
	da, db := &asDecimal(self).dec, &asDecimal(b).dec
	if mpdec.LongAdd(da, db, &workctx) {
		return decLongQuantize(ts, da, db, context, &workctx)
	}
	status := uint32(0)
	x := mpdec.Qquantize(da, db, &workctx, &status)
	return decFinishUnary(ts, x, context, status)
}

// decNumberClass is _decimal_Decimal_number_class_impl.
func decNumberClass(ts *ThreadState, self, context Value) Value {
	context = decContextCheckVA(ts, context)
	if context.IsNULL() {
		return NULL
	}
	return PyUnicode_FromString(mpdec.Class(&asDecimal(self).dec, &asDecContext(context).ctx))
}

// decToEngString is _decimal_Decimal_to_eng_string_impl.
func decToEngString(ts *ThreadState, self, context Value) Value {
	context = decContextCheckVA(ts, context)
	if context.IsNULL() {
		return NULL
	}
	caps := asDecContext(context).capitals
	return decText(ts, mpdec.ToEng, &asDecimal(self).dec, caps != 0)
}

// decCopySign is _decimal_Decimal_copy_sign_impl.
func decCopySign(ts *ThreadState, self, other, context Value) Value {
	context = decContextCheckVA(ts, context)
	if context.IsNULL() {
		return NULL
	}
	b := decConvertOp(ts, other, context, true)
	if b.IsNULL() {
		return NULL
	}
	status := uint32(0)
	return PyDec_FromMpd(ts, mpdec.QcopySign(&asDecimal(self).dec, &asDecimal(b).dec, &status), nil)
}

// decSameQuantum is _decimal_Decimal_same_quantum_impl.
func decSameQuantum(ts *ThreadState, self, other, context Value) Value {
	context = decContextCheckVA(ts, context)
	if context.IsNULL() {
		return NULL
	}
	b := decConvertOp(ts, other, context, true)
	if b.IsNULL() {
		return NULL
	}
	return PyBool_FromLong(mpdec.SameQuantum(&asDecimal(self).dec, &asDecimal(b).dec))
}

// decAdjusted is _decimal_Decimal_adjusted_impl.
func decAdjusted(ts *ThreadState, self Value) Value {
	d := &asDecimal(self).dec
	if d.Isspecial() {
		return MakeInt(0)
	}
	return MakeInt(d.Adjexp())
}

// decReturnSelf is _decimal_Decimal_canonical_impl, which conjugate and
// __copy__ share as they return self.
func decReturnSelf(ts *ThreadState, self Value) Value { return self }

// decRadix is _decimal_Decimal_radix_impl.
func decRadix(ts *ThreadState, self Value) Value {
	return PyDec_FromMpd(ts, mpdec.Settriple(mpdec.MPD_POS, 10, 0), nil)
}

// decCopyAbs is _decimal_Decimal_copy_abs_impl.
func decCopyAbs(ts *ThreadState, self Value) Value {
	status := uint32(0)
	return PyDec_FromMpd(ts, mpdec.QcopyAbs(&asDecimal(self).dec, &status), nil)
}

// decCopyNegate is _decimal_Decimal_copy_negate_impl.
func decCopyNegate(ts *ThreadState, self Value) Value {
	status := uint32(0)
	return PyDec_FromMpd(ts, mpdec.QcopyNegate(&asDecimal(self).dec, &status), nil)
}

// decAsTuple is _decimal_Decimal_as_tuple_impl.
func decAsTuple(ts *ThreadState, self Value) Value {
	st := decimal_get_state(ts)
	if st == nil {
		return NULL
	}
	d := &asDecimal(self).dec
	signv := PyLong_FromInt64(int64(d.Sign()))

	var expt Value
	var digitsStr string
	coeffIsZero := d.CoeffIsZero()
	if d.Isinfinite() {
		expt = PyUnicode_FromString("F")
		digitsStr = "0"
	} else {
		if d.Isnan() {
			if d.Isqnan() {
				expt = PyUnicode_FromString("n")
			} else {
				expt = PyUnicode_FromString("N")
			}
		} else {
			expt = PyLong_FromInt64(d.Exp)
		}
		if !mpdec.LongText(d) {
			digitsStr = d.CoeffString(nil)
		} else if !decInterruptible(ts, func(wk *mpdec.Work) { digitsStr = d.CoeffString(wk) }) {
			return NULL
		}
		if d.Isnan() && coeffIsZero {
			digitsStr = ""
		}
	}
	if d.Isinfinite() {
		// decimal.py has non-compliant infinity payloads: (0,)
		digitsStr = "0"
	}
	items := make([]Value, len(digitsStr))
	for i := range digitsStr {
		if i%decCheckItems == decCheckItems-1 && PyErr_CheckSignals(ts) != 0 {
			return NULL
		}
		items[i] = PyLong_FromInt64(int64(digitsStr[i] - '0'))
	}
	coeff := PyTuple_Pack(items...)
	return PyObject_CallFunctionObjArgs(ts, typeValue(st.decimalTuple), signv, coeff, expt)
}

// decAsIntegerRatio is _decimal_Decimal_as_integer_ratio_impl.
func decAsIntegerRatio(ts *ThreadState, self Value) Value {
	d := &asDecimal(self).dec
	if d.Isnan() {
		PyErr_SetString(ts, PyExc_ValueError, "cannot convert NaN to integer ratio")
		return NULL
	}
	if d.Isinfinite() {
		PyErr_SetString(ts, PyExc_OverflowError, "cannot convert Infinity to integer ratio")
		return NULL
	}
	exp := d.Exp
	if d.CoeffIsZero() {
		exp = 0
	}
	num := decCoeffBig(ts, d)
	if num == nil {
		return NULL
	}
	if d.Sign() != 0 {
		num.Neg(num)
	}
	numerator := PyLong_FromBig(num)
	var denominator Value
	if exp >= 0 {
		ten := PyLong_FromInt64(10)
		e := PyLong_FromInt64(exp)
		pow := PyNumber_Power(ts, ten, e, Py_None)
		if pow.IsNULL() {
			return NULL
		}
		numerator = PyNumber_Multiply(ts, numerator, pow)
		if numerator.IsNULL() {
			return NULL
		}
		denominator = PyLong_FromInt64(1)
	} else {
		ten := PyLong_FromInt64(10)
		e := PyLong_FromInt64(-exp)
		denominator = PyNumber_Power(ts, ten, e, Py_None)
		if denominator.IsNULL() {
			return NULL
		}
		g := _PyLong_GCD(ts, numerator, denominator)
		if g.IsNULL() {
			return NULL
		}
		numerator = PyNumber_FloorDivide(ts, numerator, g)
		if numerator.IsNULL() {
			return NULL
		}
		denominator = PyNumber_FloorDivide(ts, denominator, g)
		if denominator.IsNULL() {
			return NULL
		}
	}
	return PyTuple_Pack(numerator, denominator)
}

// decFromFloat is _decimal_Decimal_from_float_impl: typ is the class it is
// called on.
func decFromFloat(ts *ThreadState, typ Value, v Value) Value {
	st := decimal_get_state(ts)
	if st == nil {
		return NULL
	}
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	result := PyDecType_FromFloatExact(ts, &PyDec_Type, v, context)
	if result.IsNULL() {
		return NULL
	}
	if asType(typ) != &PyDec_Type {
		return PyObject_CallFunctionObjArgs(ts, typ, result)
	}
	return result
}

// decFromNumber is _decimal_Decimal_from_number_impl.
func decFromNumber(ts *ThreadState, typ Value, v Value) Value {
	st := decimal_get_state(ts)
	if st == nil {
		return NULL
	}
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	var result Value
	if PyDec_Check(v) {
		result = PyDecType_FromDecimalExact(ts, &PyDec_Type, v, context)
	} else if PyLong_Check(v) {
		result = PyDecType_FromLongExact(ts, &PyDec_Type, v, context)
	} else if PyFloat_Check(v) {
		if decAddstatus(ts, context, mpdec.MPD_Not_implemented) != 0 {
			return NULL
		}
		result = PyDecType_FromFloatExact(ts, &PyDec_Type, v, context)
	} else {
		PyErr_Format(ts, PyExc_TypeError, "conversion from %s to Decimal is not supported", Py_TYPE(v).TpName)
		return NULL
	}
	if result.IsNULL() {
		return NULL
	}
	if asType(typ) != &PyDec_Type {
		return PyObject_CallFunctionObjArgs(ts, typ, result)
	}
	return result
}

func signalsAsList(ts *ThreadState, state *decimalState, flags uint32) Value {
	lv := valueOf(PyList_New(0))
	for i := range state.signalMap {
		cm := &state.signalMap[i]
		if flags&cm.flag != 0 {
			if PyList_Append(ts, lv, cm.ex) < 0 {
				return NULL
			}
		}
	}
	return lv
}

// contextReduce is _decimal_Context___reduce___impl.
func contextReduce(ts *ThreadState, self Value) Value {
	c := asDecContext(self)
	flags := signalsAsList(ts, c.state, c.ctx.Status)
	traps := signalsAsList(ts, c.state, c.ctx.Traps)
	rounding := PyUnicode_FromString(mpdec.RoundString[c.ctx.Round])
	args := PyTuple_Pack(
		PyLong_FromInt64(c.ctx.Prec),
		rounding,
		PyLong_FromInt64(c.ctx.Emin),
		PyLong_FromInt64(c.ctx.Emax),
		PyLong_FromInt64(int64(c.capitals)),
		PyLong_FromInt64(int64(c.ctx.Clamp)),
		flags,
		traps,
	)
	return PyTuple_Pack(typeValue(Py_TYPE(self)), args)
}

var decFormatParser = decParser("__format__", "", "")

// decFormatMethod is _decimal_Decimal___format__, whose parameters are
// format_spec: unicode and override=NULL, both positional-only.
func decFormatMethod(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	var override Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, decFormatParser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "__format__", "argument 1", "str", args[0])
		return NULL
	}
	fmtarg := args[0]
	if nargs >= 2 {
		override = args[1]
	}
	return decFormat(ts, self, fmtarg, override)
}

// decFormat is _decimal_Decimal___format___impl.
func decFormat(ts *ThreadState, self, fmtarg, override Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	fmt, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(fmtarg))
	if !ok {
		return NULL
	}
	if len(fmt) > 0 && fmt[len(fmt)-1] == 'N' {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"Format specifier 'N' is deprecated and slated for removal in Python 3.18", 1) < 0 {
			return NULL
		}
	}
	replaceFillchar := false
	if len(fmt) > 0 && fmt[0] == 0 {
		// NUL fill character: must be replaced with a valid UTF-8 char
		// before calling mpd_parse_fmt_str().
		replaceFillchar = true
		fmt = "_" + fmt[1:]
	}
	// mpd_parse_fmt_str() reads a C string, which ends at an embedded NUL.
	fmt = decCString(fmt)

	lconv := libc_localeconv_numeric(ts)
	if lconv == nil {
		lconv = &libc_C_numeric
	}
	spec, ok := mpdec.ParseFmtStr(fmt, asDecContext(context).capitals,
		lconv.decimal_point, lconv.thousands_sep, lconv.grouping)
	if !ok {
		return decFormatFallback(ts, self, context, fmtarg)
	}
	if replaceFillchar {
		// In order to avoid clobbering parts of UTF-8 thousands
		// separators or decimal points when the substitution is reversed
		// later, the actual placeholder must be an invalid UTF-8 byte.
		spec.Fill = "\xff"
	}
	if !override.IsNULL() {
		// Values for decimal_point, thousands_sep and grouping can be
		// explicitly specified in the override dict. These values take
		// precedence over the values obtained from localeconv() in
		// mpd_parse_fmt_str(). The feature is not documented and is only
		// used in test_decimal.
		if !PyDict_Check(override) {
			PyErr_SetString(ts, PyExc_TypeError, "optional argument must be a dict")
			return NULL
		}
		if !decDictGetItemString(ts, override, "decimal_point", &spec.Dot) ||
			!decDictGetItemString(ts, override, "thousands_sep", &spec.Sep) ||
			!decDictGetItemString(ts, override, "grouping", &spec.Grouping) {
			return NULL
		}
		if !mpdec.ValidateLconv(&spec) {
			PyErr_SetString(ts, PyExc_ValueError, "invalid override dict")
			return NULL
		}
	} else if !decDotsepAsUTF8(ts, &spec.Dot) || !decDotsepAsUTF8(ts, &spec.Sep) {
		return NULL
	}

	d, ctx := &asDecimal(self).dec, &asDecContext(context).ctx
	var out string
	status := uint32(0)
	if !mpdec.LongFormat(d, &spec) {
		out, ok = mpdec.QformatSpec(d, &spec, ctx, &status)
	} else if out, status, ok = decLongFormat(ts, d, spec, *ctx); PyErr_Occurred(ts) != nil {
		return NULL
	}
	if !ok {
		if status&mpdec.MPD_Malloc_error != 0 {
			PyErr_NoMemory(ts)
		} else {
			PyErr_SetString(ts, PyExc_ValueError, "format specification exceeds internal limits of _decimal")
		}
		return NULL
	}
	out = decCString(out)
	if replaceFillchar {
		out = strings.ReplaceAll(out, "\xff", "\x00")
	}
	return PyUnicode_DecodeUTF8(ts, out, cstring{})
}

func decLongFormat(ts *ThreadState, d *mpdec.Mpd, spec mpdec.Spec, ctx mpdec.Context) (out string, status uint32, ok bool) {
	decInterruptible(ts, func(wk *mpdec.Work) {
		ctx.Work = wk
		out, ok = mpdec.QformatSpec(d, &spec, &ctx, &status)
	})
	return out, status, ok
}

// decCString returns s up to its first NUL, as C code reading it would.
func decCString(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return s[:i]
	}
	return s
}

// decDictGetItemString is dict_get_item_string: it sets *dst to the UTF-8
// of the str under key (as a C string) when the key is present.
func decDictGetItemString(ts *ThreadState, dict Value, key string, dst *string) bool {
	value := PyDict_GetItemWithError(ts, dict, PyUnicode_FromString(key))
	if value.IsNULL() {
		return PyErr_Occurred(ts) == nil
	}
	encoded := PyUnicode_AsUTF8String(ts, value)
	if encoded.IsNULL() {
		return false
	}
	*dst = decCString(PyBytes_AS_STRING(encoded))
	return true
}

// decDotsepAsUTF8 is dotsep_as_utf8: the UTF-8 of *s, a decimal point or
// thousands separator in the encoding of the LC_CTYPE locale. ASCII ones
// stay as they are.
func decDotsepAsUTF8(ts *ThreadState, s *string) bool {
	if n := len(*s); n == 0 || n == 1 && (*s)[0] < 0x80 {
		return true
	}
	utf8, ok := libc_dotsep_as_utf8(ts, *s)
	if !ok { /* Issue #7442 */
		PyErr_SetString(ts, PyExc_ValueError,
			"invalid decimal point or unsupported "+
				"combination of LC_CTYPE and LC_NUMERIC")
		return false
	}
	*s = utf8
	return true
}

func decFormatFallback(ts *ThreadState, self, context, fmtv Value) Value {
	st := decimal_get_state(ts)
	if st == nil {
		return NULL
	}
	mod := PyImport_ImportModule(ts, "_pydecimal")
	if mod.IsNULL() {
		return NULL
	}
	pydecType := PyObject_GetAttrString(ts, mod, "Decimal")
	if pydecType.IsNULL() {
		return NULL
	}
	u := decStr(ts, self)
	if u.IsNULL() {
		return NULL
	}
	pydec := PyObject_CallOneArg(ts, pydecType, u)
	if pydec.IsNULL() {
		return NULL
	}
	result := PyObject_CallMethodObjArgs(ts, pydec, PyUnicode_FromString("__format__"), fmtv, context)
	if result.IsNULL() && PyErr_ExceptionMatches(ts, PyExc_ValueError) {
		PyErr_Clear(ts)
		PyErr_SetString(ts, PyExc_ValueError, "invalid format string")
	}
	return result
}

// decSizeof is dec_sizeof: the size of the type's instances plus the
// coefficient words that do not fit the object's four static words.
// orochi: coefficients are Go values, not mpd_t data, so the dynamic words
// are counted as one 8-byte word per 19 digits, which is the allocation of
// a coefficient parsed from a string or computed by arithmetic.
func decSizeof(ts *ThreadState, self Value) Value {
	d := &asDecimal(self).dec
	res := int64(Py_TYPE(self).TpBasicsize)
	if !d.Isspecial() {
		if words := (d.Digits + 18) / 19; words > 4 {
			res += words * 8
		}
	}
	return PyLong_FromInt64(res)
}

var decRoundParser = decParser("__round__", "")

// decRoundMethod is _decimal_Decimal___round__, whose parameter is
// ndigits=NULL, positional-only.
func decRoundMethod(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var ndigits Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, decRoundParser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if nargs >= 1 {
		ndigits = args[0]
	}
	return decRound(ts, self, ndigits)
}

// decRound is _decimal_Decimal___round___impl.
func decRound(ts *ThreadState, self, ndigits Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	if !ndigits.IsNULL() {
		if !PyLong_Check(ndigits) {
			PyErr_SetString(ts, PyExc_TypeError, "optional arg must be an integer")
			return NULL
		}
		y := PyLong_AsSsize_t(ts, ndigits)
		if y == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		exp := int64(-y)
		if y == -9223372036854775808 {
			exp = 9223372036854775807
		}
		q := mpdec.Settriple(mpdec.MPD_POS, 1, exp)
		d, ctx := &asDecimal(self).dec, &asDecContext(context).ctx
		if mpdec.LongAdd(d, &q, ctx) {
			b := q // the one that may go to the heap
			return decLongQuantize(ts, d, &b, context, ctx)
		}
		status := uint32(0)
		x := mpdec.Qquantize(d, &q, ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
	return decAsLong(ts, self, context, mpdec.MPD_ROUND_HALF_EVEN)
}

// decCeil, decFloor and decTrunc are _decimal_Decimal___ceil___impl and its
// two siblings.
func decCeil(ts *ThreadState, self Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	return decAsLong(ts, self, context, mpdec.MPD_ROUND_CEILING)
}

func decFloor(ts *ThreadState, self Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	return decAsLong(ts, self, context, mpdec.MPD_ROUND_FLOOR)
}

func decTrunc(ts *ThreadState, self Value) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	return decAsLong(ts, self, context, mpdec.MPD_ROUND_DOWN)
}

// decComplex is _decimal_Decimal___complex___impl: complex(float(self), 0).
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

// Context methods apply an operation with the context itself.

// ctxUnaryMethod is C's DecCtx_UnaryFunc of the function f.
func ctxUnaryMethod(fname string, f decUnaryOp, long func(a *mpdec.Mpd, ctx *mpdec.Context) bool) methMethod {
	return decPosonly1(fname, func(ts *ThreadState, self, v Value) Value {
		a := decConvertOp(ts, v, self, true)
		if a.IsNULL() {
			return NULL
		}
		da, ctx := &asDecimal(a).dec, &asDecContext(self).ctx
		if long(da, ctx) {
			return decLongUnary(ts, f, da, self, ctx)
		}
		status := uint32(0)
		x := f(da, ctx, &status)
		return decFinishUnary(ts, x, self, status)
	})
}

// ctxBinaryMethod is C's DecCtx_BinaryFunc of the function f.
func ctxBinaryMethod(fname string, f decBinaryOp, long func(a, b *mpdec.Mpd, ctx *mpdec.Context) bool) methMethod {
	return decPosonly2(fname, func(ts *ThreadState, self, x, y Value) Value {
		return decCtxBinary(ts, self, x, y, f, long)
	})
}

// decCtxBinary is DecCtx_BinaryFunc of f with its arguments.
func decCtxBinary(ts *ThreadState, self, x, y Value, f decBinaryOp, long func(a, b *mpdec.Mpd, ctx *mpdec.Context) bool) Value {
	a := decConvertOp(ts, x, self, true)
	if a.IsNULL() {
		return NULL
	}
	b := decConvertOp(ts, y, self, true)
	if b.IsNULL() {
		return NULL
	}
	da, db, ctx := &asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(self).ctx
	if long(da, db, ctx) {
		return decLongBinary(ts, f, da, db, self)
	}
	status := uint32(0)
	r := f(da, db, ctx, &status)
	return decFinishUnary(ts, r, self, status)
}

// ctxBinaryMethodNoCtx is C's DecCtx_BinaryFunc_NO_CTX of the function f.
func ctxBinaryMethodNoCtx(fname string, f func(a, b *mpdec.Mpd, wk *mpdec.Work) mpdec.Mpd) methMethod {
	return decPosonly2(fname, func(ts *ThreadState, self, x, y Value) Value {
		a := decConvertOp(ts, x, self, true)
		if a.IsNULL() {
			return NULL
		}
		b := decConvertOp(ts, y, self, true)
		if b.IsNULL() {
			return NULL
		}
		return decComparison(ts, f, &asDecimal(a).dec, &asDecimal(b).dec)
	})
}

// ctxTernaryMethod is C's DecCtx_TernaryFunc of the function f.
func ctxTernaryMethod(fname string, f decTernaryOp, long func(a, b, c *mpdec.Mpd, ctx *mpdec.Context) bool) methMethod {
	return decPosonly3(fname, func(ts *ThreadState, self, x, y, z Value) Value {
		a := decConvertOp(ts, x, self, true)
		if a.IsNULL() {
			return NULL
		}
		b := decConvertOp(ts, y, self, true)
		if b.IsNULL() {
			return NULL
		}
		c := decConvertOp(ts, z, self, true)
		if c.IsNULL() {
			return NULL
		}
		da, db, dc, ctx := &asDecimal(a).dec, &asDecimal(b).dec, &asDecimal(c).dec, &asDecContext(self).ctx
		if long(da, db, dc, ctx) {
			return decLongTernary(ts, f, da, db, dc, self)
		}
		status := uint32(0)
		r := f(da, db, dc, ctx, &status)
		return decFinishUnary(ts, r, self, status)
	})
}

// ctxBoolFunc is C's DecCtx_BoolFunc of the function f.
func ctxBoolFunc(fname string, f func(*mpdec.Mpd, *mpdec.Context) bool) methMethod {
	return decPosonly1(fname, func(ts *ThreadState, self, x Value) Value {
		a := decConvertOp(ts, x, self, true)
		if a.IsNULL() {
			return NULL
		}
		return PyBool_FromLong(f(&asDecimal(a).dec, &asDecContext(self).ctx))
	})
}

// ctxBoolFuncNoCtx is C's DecCtx_BoolFunc_NO_CTX of the function f.
func ctxBoolFuncNoCtx(fname string, f func(*mpdec.Mpd) bool) methMethod {
	return decPosonly1(fname, func(ts *ThreadState, self, x Value) Value {
		a := decConvertOp(ts, x, self, true)
		if a.IsNULL() {
			return NULL
		}
		return PyBool_FromLong(f(&asDecimal(a).dec))
	})
}

// ctxIsCanonical is _decimal_Context_is_canonical_impl.
func ctxIsCanonical(ts *ThreadState, self, x Value) Value {
	if !PyDec_Check(x) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a Decimal")
		return NULL
	}
	return Py_True
}

// ctxApply is _decimal_Context__apply_impl.
func ctxApply(ts *ThreadState, self, x Value) Value {
	a := decConvertOp(ts, x, self, true)
	if a.IsNULL() {
		return NULL
	}
	return decApply(ts, a, self)
}

// ctxCanonical is _decimal_Context_canonical_impl.
func ctxCanonical(ts *ThreadState, self, x Value) Value {
	if !PyDec_Check(x) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a Decimal")
		return NULL
	}
	return x
}

// ctxCopyAbs is _decimal_Context_copy_abs_impl.
func ctxCopyAbs(ts *ThreadState, self, x Value) Value {
	a := decConvertOp(ts, x, self, true)
	if a.IsNULL() {
		return NULL
	}
	st := uint32(0)
	return PyDec_FromMpd(ts, mpdec.QcopyAbs(&asDecimal(a).dec, &st), nil)
}

// ctxCopyDecimal is _decimal_Context_copy_decimal_impl.
func ctxCopyDecimal(ts *ThreadState, self, x Value) Value {
	return decConvertOp(ts, x, self, true)
}

// ctxCopyNegate is _decimal_Context_copy_negate_impl.
func ctxCopyNegate(ts *ThreadState, self, x Value) Value {
	a := decConvertOp(ts, x, self, true)
	if a.IsNULL() {
		return NULL
	}
	st := uint32(0)
	return PyDec_FromMpd(ts, mpdec.QcopyNegate(&asDecimal(a).dec, &st), nil)
}

// ctxNumberClass is _decimal_Context_number_class_impl.
func ctxNumberClass(ts *ThreadState, self, x Value) Value {
	a := decConvertOp(ts, x, self, true)
	if a.IsNULL() {
		return NULL
	}
	return PyUnicode_FromString(mpdec.Class(&asDecimal(a).dec, &asDecContext(self).ctx))
}

// ctxToSciString is _decimal_Context_to_sci_string_impl.
func ctxToSciString(ts *ThreadState, self, x Value) Value {
	a := decConvertOp(ts, x, self, true)
	if a.IsNULL() {
		return NULL
	}
	return decText(ts, mpdec.ToSci, &asDecimal(a).dec, asDecContext(self).capitals != 0)
}

// ctxToEngString is _decimal_Context_to_eng_string_impl.
func ctxToEngString(ts *ThreadState, self, x Value) Value {
	a := decConvertOp(ts, x, self, true)
	if a.IsNULL() {
		return NULL
	}
	return decText(ts, mpdec.ToEng, &asDecimal(a).dec, asDecContext(self).capitals != 0)
}

// ctxCopySign is _decimal_Context_copy_sign_impl.
func ctxCopySign(ts *ThreadState, self, x, y Value) Value {
	a := decConvertOp(ts, x, self, true)
	if a.IsNULL() {
		return NULL
	}
	b := decConvertOp(ts, y, self, true)
	if b.IsNULL() {
		return NULL
	}
	st := uint32(0)
	return PyDec_FromMpd(ts, mpdec.QcopySign(&asDecimal(a).dec, &asDecimal(b).dec, &st), nil)
}

// ctxSameQuantum is _decimal_Context_same_quantum_impl.
func ctxSameQuantum(ts *ThreadState, self, x, y Value) Value {
	a := decConvertOp(ts, x, self, true)
	if a.IsNULL() {
		return NULL
	}
	b := decConvertOp(ts, y, self, true)
	if b.IsNULL() {
		return NULL
	}
	return PyBool_FromLong(mpdec.SameQuantum(&asDecimal(a).dec, &asDecimal(b).dec))
}

// ctxCreateDecimalFromFloat is _decimal_Context_create_decimal_from_float_impl.
func ctxCreateDecimalFromFloat(ts *ThreadState, self, f Value) Value {
	return PyDecType_FromFloat(ts, &PyDec_Type, f, self)
}

var ctxPowerParser = decParser("power", "a", "b", "modulo")

// ctxPower is _decimal_Context_power, whose parameters are a, b and
// modulo=None.
func ctxPower(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	mod := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, ctxPowerParser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	base := args[0]
	exp := args[1]
	if noptargs != 0 {
		mod = args[2]
	}
	return ctxPowerImpl(ts, self, base, exp, mod)
}

// ctxPowerImpl is _decimal_Context_power_impl.
func ctxPowerImpl(ts *ThreadState, context, base, exp, mod Value) Value {
	a := decConvertOp(ts, base, context, true)
	if a.IsNULL() {
		return NULL
	}
	b := decConvertOp(ts, exp, context, true)
	if b.IsNULL() {
		return NULL
	}
	if !Is(mod, Py_None) {
		c := decConvertOp(ts, mod, context, true)
		if c.IsNULL() {
			return NULL
		}
		return decPowmod(ts, &asDecimal(a).dec, &asDecimal(b).dec, &asDecimal(c).dec, context)
	}
	return decPow(ts, &asDecimal(a).dec, &asDecimal(b).dec, context)
}

// ctxDivmod is _decimal_Context_divmod, a METH_FASTCALL method of exactly
// two positional arguments.
func ctxDivmod(ts *ThreadState, context Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "divmod", nargs, 2, 2) {
		return NULL
	}
	x := args[0]
	y := args[1]
	return ctxDivmodImpl(ts, context, x, y)
}

// ctxDivmodImpl is _decimal_Context_divmod_impl.
func ctxDivmodImpl(ts *ThreadState, context, x, y Value) Value {
	a := decConvertOp(ts, x, context, true)
	if a.IsNULL() {
		return NULL
	}
	b := decConvertOp(ts, y, context, true)
	if b.IsNULL() {
		return NULL
	}
	return decDivmod(ts, &asDecimal(a).dec, &asDecimal(b).dec, context)
}

// ctxCreateDecimal is _decimal_Context_create_decimal, a METH_FASTCALL
// method of at most one positional argument.
func ctxCreateDecimal(ts *ThreadState, context Value, args []Value) Value {
	nargs := len(args)
	var num Value

	if !_PyArg_CheckPositional(ts, "create_decimal", nargs, 0, 1) {
		return NULL
	}
	if nargs >= 1 {
		num = args[0]
	}
	return PyDec_FromObject(ts, num, context)
}
