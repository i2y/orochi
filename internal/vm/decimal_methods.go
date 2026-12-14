// Decimal and Context method wrappers of _decimal.c.
package vm

import "github.com/i2y/orochi/internal/mpdec"

// decMethodCtx resolves the optional context argument shared by most
// Decimal methods (C's Dec_UnaryFuncVA/Dec_BinaryFuncVA machinery).
func decMethodCtx(ts *ThreadState, args *TupleObject, kwargs *DictObject, name string, positional int, outs ...*Value) Value {
	names := []string{"other", "third"}
	kwlist := make([]string, positional+1)
	for i := 0; i < positional; i++ {
		kwlist[i] = names[i]
	}
	kwlist[positional] = "context"
	fmt := ""
	for i := 0; i < positional; i++ {
		fmt += "O"
	}
	fmt += "|O"
	ptrs := make([]any, 0, positional+1)
	for _, p := range outs {
		ptrs = append(ptrs, p)
	}
	var context Value
	ptrs = append(ptrs, &context)
	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs, fmt+":"+name, kwlist, ptrs...) {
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
	} else if !PyDecContext_Check(context) {
		PyErr_SetString(ts, PyExc_TypeError, "optional argument must be a context")
		return NULL
	}
	return context
}

func decUnaryVA(f func(*mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd, name string) methVarargsKw {
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		context := decMethodCtx(ts, args, kwargs, name, 0)
		if context.IsNULL() {
			return NULL
		}
		status := uint32(0)
		x := f(&asDecimal(self).dec, &asDecContext(context).ctx, &status)
		return decFinishUnary(ts, x, context, status)
	}
}

func decBinaryVA(f func(*mpdec.Mpd, *mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd, name string) methVarargsKw {
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		var other Value
		context := decMethodCtx(ts, args, kwargs, name, 1, &other)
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

func decTernaryVA(f func(*mpdec.Mpd, *mpdec.Mpd, *mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd, name string) methVarargsKw {
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		var other, third Value
		context := decMethodCtx(ts, args, kwargs, name, 2, &other, &third)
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
func ctxUnaryMethod(f func(*mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd) func(ts *ThreadState, self, v Value) Value {
	return func(ts *ThreadState, self, v Value) Value {
		a := decConvertOp(ts, v, self, true)
		if a.IsNULL() {
			return NULL
		}
		status := uint32(0)
		x := f(&asDecimal(a).dec, &asDecContext(self).ctx, &status)
		return decFinishUnary(ts, x, self, status)
	}
}

func ctxBinaryMethod(f func(*mpdec.Mpd, *mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd) func(ts *ThreadState, self Value, args *TupleObject) Value {
	return func(ts *ThreadState, self Value, args *TupleObject) Value {
		var av, bv Value
		if !PyArg_ParseTuple(ts, args, "OO", &av, &bv) {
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
		x := f(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(self).ctx, &status)
		return decFinishUnary(ts, x, self, status)
	}
}

func ctxTernaryMethod(f func(*mpdec.Mpd, *mpdec.Mpd, *mpdec.Mpd, *mpdec.Context, *uint32) mpdec.Mpd) func(ts *ThreadState, self Value, args *TupleObject) Value {
	return func(ts *ThreadState, self Value, args *TupleObject) Value {
		var av, bv, cv Value
		if !PyArg_ParseTuple(ts, args, "OOO", &av, &bv, &cv) {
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

func decMethodNumberClass(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	context := decMethodCtx(ts, args, kwargs, "number_class", 0)
	if context.IsNULL() {
		return NULL
	}
	return PyUnicode_FromString(mpdec.Class(&asDecimal(self).dec, &asDecContext(context).ctx))
}

func decMethodCompareSignal(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var other Value
	context := decMethodCtx(ts, args, kwargs, "compare_signal", 1, &other)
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

func decMethodCompareTotal(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var other Value
	context := decMethodCtx(ts, args, kwargs, "compare_total", 1, &other)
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

func decMethodCompareTotalMag(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var other Value
	context := decMethodCtx(ts, args, kwargs, "compare_total_mag", 1, &other)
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

func r_toDecimal(ts *ThreadState, r mpdec.Mpd) Value {
	return PyDec_FromMpd(ts, r, nil)
}

func decMethodCopySign(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var other Value
	context := decMethodCtx(ts, args, kwargs, "copy_sign", 1, &other)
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

func decMethodLogb(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	return decUnaryVA(mpdec.Qlogb, "logb")(ts, self, args, kwargs)
}

func decPredicateCtx(f func(*mpdec.Mpd, *mpdec.Context) bool, name string) methVarargsKw {
	return func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
		context := decMethodCtx(ts, args, kwargs, name, 0)
		if context.IsNULL() {
			return NULL
		}
		return PyBool_FromLong(f(&asDecimal(self).dec, &asDecContext(context).ctx))
	}
}

func ctxUnaryPred(f func(*mpdec.Mpd) bool) func(ts *ThreadState, self, v Value) Value {
	return func(ts *ThreadState, self, v Value) Value {
		a := decConvertOp(ts, v, self, true)
		if a.IsNULL() {
			return NULL
		}
		return PyBool_FromLong(f(&asDecimal(a).dec))
	}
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
		g := decPyGCD(ts, numerator, denominator)
		if g.IsNULL() {
			return NULL
		}
		numerator = PyNumber_FloorDivide(ts, numerator, g)
		denominator = PyNumber_FloorDivide(ts, denominator, g)
	}
	return PyTuple_Pack(numerator, denominator)
}

func decPyGCD(ts *ThreadState, a, b Value) Value {
	x := PyNumber_Absolute(ts, a)
	y := PyNumber_Absolute(ts, b)
	zero := PyLong_FromInt64(0)
	for {
		if PyObject_RichCompareBool(ts, y, zero, Py_EQ) == 1 {
			return x
		}
		r := PyNumber_Remainder(ts, x, y)
		x = y
		y = r
	}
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

func decFormat(ts *ThreadState, self Value, args *TupleObject) Value {
	var fmtv, override Value
	if !PyArg_ParseTuple(ts, args, "O|O:__format__", &fmtv, &override) {
		return NULL
	}
	if !PyUnicode_Check(fmtv) {
		PyErr_SetString(ts, PyExc_TypeError, "format arg must be str")
		return NULL
	}
	fmtstr := PyUnicode_AsUTF8(asStr(fmtv))
	context := decimalCurrentContext(ts)
	if context.IsNULL() {
		return NULL
	}
	caps := 0
	if PyDecContext_Check(context) {
		caps = asDecContext(context).capitals
	}
	if len(fmtstr) > 0 && fmtstr[len(fmtstr)-1] == 'N' {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"Format specifier 'N' is deprecated and the output of the capitalized 'n' format type is now locale-dependent", 1) < 0 {
			return NULL
		}
	}
	spec, ok := mpdec.ParseFmtStr(fmtstr, caps)
	if !ok {
		return decFormatFallback(ts, self, context, fmtv)
	}
	if !override.IsNULL() {
		if !PyDict_Check(override) {
			PyErr_SetString(ts, PyExc_TypeError, "optional argument must be a dict")
			return NULL
		}
		if !decFormatOverride(ts, override, &spec) {
			return NULL
		}
	}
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
	return PyUnicode_FromString(out)
}

func decFormatOverride(ts *ThreadState, override Value, spec *mpdec.Spec) bool {
	get := func(key string) (Value, bool) {
		item := PyDict_GetItemString(ts, override, key)
		return item, !item.IsNULL()
	}
	if dot, ok := get("decimal_point"); ok {
		if !PyUnicode_Check(dot) {
			PyErr_SetString(ts, PyExc_ValueError, "invalid override dict")
			return false
		}
		spec.Dot = PyUnicode_AsUTF8(asStr(dot))
		// mpd_validate_lconv: non-empty, at most 4 bytes.
		if len(spec.Dot) == 0 || len(spec.Dot) > 4 {
			PyErr_SetString(ts, PyExc_ValueError, "invalid override dict")
			return false
		}
	}
	if sep, ok := get("thousands_sep"); ok {
		if !PyUnicode_Check(sep) {
			PyErr_SetString(ts, PyExc_ValueError, "invalid override dict")
			return false
		}
		spec.Sep = PyUnicode_AsUTF8(asStr(sep))
		if len(spec.Sep) > 4 {
			PyErr_SetString(ts, PyExc_ValueError, "invalid override dict")
			return false
		}
	}
	if grouping, ok := get("grouping"); ok {
		var gstr string
		if PyBytes_Check(grouping) {
			gstr = asBytes(grouping).obSval
		} else if PyUnicode_Check(grouping) {
			gstr = PyUnicode_AsUTF8(asStr(grouping))
		} else {
			PyErr_SetString(ts, PyExc_ValueError, "invalid override dict")
			return false
		}
		// mpd_validate_lconv with CHAR_MAX == SCHAR_MAX: grouping
		// bytes must not be negative as signed chars.
		for i := 0; i < len(gstr); i++ {
			if gstr[i] >= 0x80 {
				PyErr_SetString(ts, PyExc_ValueError, "invalid override dict")
				return false
			}
		}
		spec.Grouping = gstr
	}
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

// decSizeof is dec_sizeof: object size plus the coefficient words.
// orochi: coefficients are big.Int words; the CPython-compatible size
// relation the tests check is one mpd word (8 bytes) per 19 digits.
func decSizeof(ts *ThreadState, self Value) Value {
	d := &asDecimal(self).dec
	words := int64(0)
	if !d.Isspecial() {
		words = (d.Digits + 18) / 19
	}
	return PyLong_FromInt64(48 + words*8)
}
