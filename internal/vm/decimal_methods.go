// Decimal and Context method wrappers of _decimal.c.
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
// method parser describes, as _PyArg_UnpackKeywordsTo does.
func decUnpack(ts *ThreadState, parser *_PyArg_Parser, args *TupleObject, kwargs *DictObject, minpos, maxpos int, out ...*Value) bool {
	return _PyArg_UnpackKeywordsTo(ts, parser, args.ObItem, len(args.ObItem), kwargs, nil, minpos, maxpos, 0, out...)
}

// decMethodCtx resolves the optional context argument shared by most
// Decimal methods (C's clinic-generated unpackers of the context
// parameter).
func decMethodCtx(ts *ThreadState, parser *_PyArg_Parser, args *TupleObject, kwargs *DictObject, positional int, outs ...*Value) Value {
	var context Value
	ptrs := make([]*Value, positional+1)
	copy(ptrs, outs)
	ptrs[positional] = &context
	if !decUnpack(ts, parser, args, kwargs, positional, positional+1, ptrs...) {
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
	return context
}

// decNoargs wraps a method of no parameters with the hand-written check of
// the clinic wrappers of radix, copy_abs and the like: any argument at all
// is a TypeError of "NAME() takes no arguments".
func decNoargs(fname string, f func(ts *ThreadState, self Value) Value) methVarargsKw {
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		if len(args.ObItem) != 0 || (kwargs != nil && PyDict_GET_SIZE(kwargs) != 0) {
			PyErr_SetString(ts, PyExc_TypeError, fname+"() takes no arguments")
			return NULL
		}
		return f(ts, self)
	}
}

// decToEngString is the to_eng_string method of Decimal.
func decToEngString() methVarargsKw {
	parser := decParser("to_eng_string", "context")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		context := decMethodCtx(ts, parser, args, kwargs, 0)
		if context.IsNULL() {
			return NULL
		}
		caps := asDecContext(context).capitals
		return PyUnicode_FromString(mpdec.ToEng(&asDecimal(self).dec, caps != 0))
	}
}

// decPosonlyOne parses the single positional-only argument of from_float
// and from_number.
func decPosonlyOne(ts *ThreadState, parser *_PyArg_Parser, args *TupleObject, kwargs *DictObject, out *Value) bool {
	return decUnpack(ts, parser, args, kwargs, 1, 1, out)
}

func decUnaryVA(fname string, f func(*mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd) methVarargsKw {
	parser := decParser(fname, "context")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		context := decMethodCtx(ts, parser, args, kwargs, 0)
		if context.IsNULL() {
			return NULL
		}
		status := uint32(0)
		x := f(&asDecimal(self).dec, &asDecContext(context).ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
}

func decBinaryVA(fname string, f func(*mpdec.Mpd, *mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd) methVarargsKw {
	parser := decParser(fname, "other", "context")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		var other Value
		context := decMethodCtx(ts, parser, args, kwargs, 1, &other)
		if context.IsNULL() {
			return NULL
		}
		b := decConvertOp(ts, other, context, true)
		if b.IsNULL() {
			return NULL
		}
		status := uint32(0)
		x := f(&asDecimal(self).dec, &asDecimal(b).dec, &asDecContext(context).ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
}

func decTernaryVA(fname string, f func(*mpdec.Mpd, *mpdec.Mpd, *mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd) methVarargsKw {
	parser := decParser(fname, "other", "third", "context")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		var other, third Value
		context := decMethodCtx(ts, parser, args, kwargs, 2, &other, &third)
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
		status := uint32(0)
		x := f(&asDecimal(self).dec, &asDecimal(b).dec, &asDecimal(c).dec, &asDecContext(context).ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
}

// Context methods apply an operation with the context itself.
// ctxUnary adapts a function of one positional-only operand to the varargs
// calling convention, parsing arguments as the clinic wrappers of the
// Context methods do.
func ctxUnary(fname string, f func(ts *ThreadState, self, v Value) Value) methVarargsKw {
	parser := decParser(fname, "")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		var av Value
		if !decUnpack(ts, parser, args, kwargs, 1, 1, &av) {
			return NULL
		}
		return f(ts, self, av)
	}
}

// ctxBinary adapts a function of two positional-only operands likewise.
func ctxBinary(fname string, f func(ts *ThreadState, self, x, y Value) Value) methVarargsKw {
	parser := decParser(fname, "", "")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		var av, bv Value
		if !decUnpack(ts, parser, args, kwargs, 2, 2, &av, &bv) {
			return NULL
		}
		return f(ts, self, av, bv)
	}
}

func ctxUnaryMethod(fname string, f func(*mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd) methVarargsKw {
	return ctxUnary(fname, func(ts *ThreadState, self, v Value) Value {
		a := decConvertOp(ts, v, self, true)
		if a.IsNULL() {
			return NULL
		}
		status := uint32(0)
		x := f(&asDecimal(a).dec, &asDecContext(self).ctx, &status)
		return decFinishUnary(ts, x, self, status)
	})
}

func ctxBinaryMethod(fname string, f func(*mpdec.Mpd, *mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd) methVarargsKw {
	return ctxBinary(fname, func(ts *ThreadState, self, x, y Value) Value {
		a := decConvertOp(ts, x, self, true)
		if a.IsNULL() {
			return NULL
		}
		b := decConvertOp(ts, y, self, true)
		if b.IsNULL() {
			return NULL
		}
		status := uint32(0)
		r := f(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(self).ctx, &status)
		return decFinishUnary(ts, r, self, status)
	})
}

func ctxTernaryMethod(fname string, f func(*mpdec.Mpd, *mpdec.Mpd, *mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd) methVarargsKw {
	parser := decParser(fname, "", "", "")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		var av, bv, cv Value
		if !decUnpack(ts, parser, args, kwargs, 3, 3, &av, &bv, &cv) {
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
		c := decConvertOp(ts, cv, self, true)
		if c.IsNULL() {
			return NULL
		}
		status := uint32(0)
		x := f(&asDecimal(a).dec, &asDecimal(b).dec, &asDecimal(c).dec, &asDecContext(self).ctx, &status)
		return decFinishUnary(ts, x, self, status)
	}
}

func decMethodNumberClass() methVarargsKw {
	parser := decParser("number_class", "context")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		context := decMethodCtx(ts, parser, args, kwargs, 0)
		if context.IsNULL() {
			return NULL
		}
		return PyUnicode_FromString(mpdec.Class(&asDecimal(self).dec, &asDecContext(context).ctx))
	}
}

func decMethodCompareSignal() methVarargsKw {
	parser := decParser("compare_signal", "other", "context")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		var other Value
		context := decMethodCtx(ts, parser, args, kwargs, 1, &other)
		if context.IsNULL() {
			return NULL
		}
		b := decConvertOp(ts, other, context, true)
		if b.IsNULL() {
			return NULL
		}
		status := uint32(0)
		r, _ := mpdec.QcompareSignal(&asDecimal(self).dec, &asDecimal(b).dec, &asDecContext(context).ctx, &status)
		return decFinishUnary(ts, r, context, status)
	}
}

func decMethodCompareTotal() methVarargsKw {
	parser := decParser("compare_total", "other", "context")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		var other Value
		context := decMethodCtx(ts, parser, args, kwargs, 1, &other)
		if context.IsNULL() {
			return NULL
		}
		b := decConvertOp(ts, other, context, true)
		if b.IsNULL() {
			return NULL
		}
		r, _ := mpdec.CompareTotal(&asDecimal(self).dec, &asDecimal(b).dec)
		return r_toDecimal(ts, r)
	}
}

func decMethodCompareTotalMag() methVarargsKw {
	parser := decParser("compare_total_mag", "other", "context")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		var other Value
		context := decMethodCtx(ts, parser, args, kwargs, 1, &other)
		if context.IsNULL() {
			return NULL
		}
		b := decConvertOp(ts, other, context, true)
		if b.IsNULL() {
			return NULL
		}
		r, _ := mpdec.CompareTotalMag(&asDecimal(self).dec, &asDecimal(b).dec)
		return r_toDecimal(ts, r)
	}
}

func r_toDecimal(ts *ThreadState, r mpdec.Mpd) Value {
	return PyDec_FromMpd(ts, r, nil)
}

func decMethodCopySign() methVarargsKw {
	parser := decParser("copy_sign", "other", "context")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		var other Value
		context := decMethodCtx(ts, parser, args, kwargs, 1, &other)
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
}

func decMethodLogb(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	return decUnaryVA("logb", mpdec.Qlogb)(ts, self, args, kwargs)
}

func decPredicateCtx(fname string, f func(*mpdec.Mpd, *mpdec.Context) bool) methVarargsKw {
	parser := decParser(fname, "context")
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		context := decMethodCtx(ts, parser, args, kwargs, 0)
		if context.IsNULL() {
			return NULL
		}
		return PyBool_FromLong(f(&asDecimal(self).dec, &asDecContext(context).ctx))
	}
}

func ctxUnaryPred(fname string, f func(*mpdec.Mpd) bool) methVarargsKw {
	return ctxUnary(fname, func(ts *ThreadState, self, v Value) Value {
		a := decConvertOp(ts, v, self, true)
		if a.IsNULL() {
			return NULL
		}
		return PyBool_FromLong(f(&asDecimal(a).dec))
	})
}

func ctxApply(ts *ThreadState, self, v Value) Value {
	a := decConvertOp(ts, v, self, true)
	if a.IsNULL() {
		return NULL
	}
	return decApply(ts, a, self)
}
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
		digitsStr = d.CoeffString()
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
		items[i] = PyLong_FromInt64(int64(digitsStr[i] - '0'))
	}
	coeff := PyTuple_Pack(items...)
	return PyObject_CallFunctionObjArgs(ts, typeValue(st.decimalTuple), signv, coeff, expt)
}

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
	num := d.CoeffBig()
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
		denominator = PyNumber_FloorDivide(ts, denominator, g)
	}
	return PyTuple_Pack(numerator, denominator)
}

var decFromFloatParser = decParser("from_float", "")
var decFromNumberParser = decParser("from_number", "")

func decFromFloatKw(ts *ThreadState, typ Value, args *TupleObject, kwargs *DictObject) Value {
	var v Value
	if !decUnpack(ts, decFromFloatParser, args, kwargs, 1, 1, &v) {
		return NULL
	}
	return decFromFloat(ts, typ, v)
}

func decFromNumberKw(ts *ThreadState, typ Value, args *TupleObject, kwargs *DictObject) Value {
	var v Value
	if !decUnpack(ts, decFromNumberParser, args, kwargs, 1, 1, &v) {
		return NULL
	}
	return decFromNumber(ts, typ, v)
}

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

func decFormat(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	var fmtarg, override Value
	if !decUnpack(ts, decFormatParser, args, kwargs, 1, 2, &fmtarg, &override) {
		return NULL
	}
	if !PyUnicode_Check(fmtarg) {
		_PyArg_BadArgument(ts, "__format__", "argument 1", "str", fmtarg)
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

	spec, ok := mpdec.ParseFmtStr(fmt, asDecContext(context).capitals)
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
		if !decValidateLconv(&spec) {
			PyErr_SetString(ts, PyExc_ValueError, "invalid override dict")
			return NULL
		}
	}
	// orochi: the interpreter runs in the C locale, so the decimal point
	// and thousands separator of the 'n' type are ASCII and need no
	// conversion (dotsep_as_utf8).

	status := uint32(0)
	out, ok := mpdec.QformatSpec(&asDecimal(self).dec, &spec, &asDecContext(context).ctx, &status)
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

// decValidateLconv is mpd_validate_lconv.
func decValidateLconv(spec *mpdec.Spec) bool {
	for i := 0; i < len(spec.Grouping); i++ {
		if spec.Grouping[i] >= 0x80 { // a negative char
			return false
		}
	}
	if n := len(spec.Dot); n == 0 || n > 4 {
		return false
	}
	return len(spec.Sep) <= 4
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
