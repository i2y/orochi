// Context objects of _decimal.c.
package vm

import (
	"fmt"

	"github.com/i2y/orochi/internal/mpdec"
)

const invalidRoundingErr = "valid values for rounding are:\n" +
	"  [ROUND_CEILING, ROUND_FLOOR, ROUND_UP, ROUND_DOWN,\n" +
	"   ROUND_HALF_UP, ROUND_HALF_DOWN, ROUND_HALF_EVEN,\n" +
	"   ROUND_05UP]"

func decAddstatus(ts *ThreadState, context Value, status uint32) int {
	c := asDecContext(context)
	state := c.state
	c.ctx.Status |= status
	if status&(c.ctx.Traps|mpdec.MPD_Malloc_error) != 0 {
		if status&mpdec.MPD_Malloc_error != 0 {
			PyErr_NoMemory(ts)
			return 1
		}
		ex := decFlagsAsException(state, c.ctx.Traps&status)
		if ex.IsNULL() {
			return 1
		}
		siglist := decFlagsAsList(ts, state, c.ctx.Traps&status)
		if siglist.IsNULL() {
			return 1
		}
		PyErr_SetObject(ts, asType(ex), siglist)
		return 1
	}
	return 0
}

func decGetRound(ts *ThreadState, state *decimalState, v Value) int {
	if PyUnicode_Check(v) {
		s := PyUnicode_AsUTF8(asStr(v))
		for i := range state.roundMap {
			if s == PyUnicode_AsUTF8(asStr(state.roundMap[i])) {
				return i
			}
		}
	}
	PyErr_SetString(ts, PyExc_TypeError, invalidRoundingErr)
	return -1
}

func newSignalDict(ts *ThreadState, state *decimalState, flags *uint32) Value {
	typ := state.signalDictType
	if typ == nil {
		typ = &PyDecSignalDictMixin_Type
	}
	v := PyType_GenericAlloc(ts, typ, 0)
	if v.IsNULL() {
		return v
	}
	sd := asSignalDict(v)
	sd.flags = flags
	sd.state = state
	return v
}

func newDecimalContext(ts *ThreadState, state *decimalState, typ *TypeObject) Value {
	v := PyType_GenericAlloc(ts, typ, 0)
	if v.IsNULL() {
		return v
	}
	c := asDecContext(v)
	if !state.defaultContextTemplate.IsNULL() {
		c.ctx = asDecContext(state.defaultContextTemplate).ctx
	} else {
		c.ctx = mpdec.Defaultcontext()
	}
	c.capitals = 1
	c.state = state
	c.traps = newSignalDict(ts, state, &c.ctx.Traps)
	if c.traps.IsNULL() {
		return NULL
	}
	c.flags = newSignalDict(ts, state, &c.ctx.Status)
	if c.flags.IsNULL() {
		return NULL
	}
	return v
}

func contextNew(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	state := decimal_get_state(ts)
	if state == nil {
		return NULL
	}
	return newDecimalContext(ts, state, typ)
}

func contextSetPrec(ts *ThreadState, self, value Value) int {
	x := PyLong_AsSsize_t(ts, value)
	if x == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	if !asDecContext(self).ctx.Qsetprec(int64(x)) {
		PyErr_SetString(ts, PyExc_ValueError, "valid range for prec is [1, MAX_PREC]")
		return -1
	}
	return 0
}

func contextSetEmin(ts *ThreadState, self, value Value) int {
	x := PyLong_AsSsize_t(ts, value)
	if x == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	if !asDecContext(self).ctx.Qsetemin(int64(x)) {
		PyErr_SetString(ts, PyExc_ValueError, "valid range for Emin is [MIN_EMIN, 0]")
		return -1
	}
	return 0
}

func contextSetEmax(ts *ThreadState, self, value Value) int {
	x := PyLong_AsSsize_t(ts, value)
	if x == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	if !asDecContext(self).ctx.Qsetemax(int64(x)) {
		PyErr_SetString(ts, PyExc_ValueError, "valid range for Emax is [0, MAX_EMAX]")
		return -1
	}
	return 0
}

func contextSetRound(ts *ThreadState, self, value Value) int {
	c := asDecContext(self)
	x := decGetRound(ts, c.state, value)
	if x < 0 {
		return -1
	}
	if !c.ctx.Qsetround(x) {
		PyErr_SetString(ts, PyExc_RuntimeError, "internal error in context_setround")
		return -1
	}
	return 0
}

func contextSetCapitals(ts *ThreadState, self, value Value) int {
	x := PyLong_AsSsize_t(ts, value)
	if x == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	if x != 0 && x != 1 {
		PyErr_SetString(ts, PyExc_ValueError, "valid values for capitals are 0 or 1")
		return -1
	}
	asDecContext(self).capitals = x
	return 0
}

func contextSetClamp(ts *ThreadState, self, value Value) int {
	x := PyLong_AsSsize_t(ts, value)
	if x == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	if !asDecContext(self).ctx.Qsetclamp(x) {
		PyErr_SetString(ts, PyExc_ValueError, "valid values for clamp are 0 or 1")
		return -1
	}
	return 0
}

func contextSetTrapsDict(ts *ThreadState, self, value Value) int {
	c := asDecContext(self)
	var flags uint32
	if PyDecSignalDict_Check(value) {
		if asSignalDict(value).flags == nil {
			PyErr_SetString(ts, PyExc_ValueError, invalidSignaldictErrorMsg)
			return -1
		}
		flags = *asSignalDict(value).flags
	} else {
		flags = decDictAsFlags(ts, c.state, value)
		if flags&decErrors != 0 {
			return -1
		}
	}
	if !c.ctx.Qsettraps(flags) {
		PyErr_SetString(ts, PyExc_RuntimeError, "internal error in context_settraps_dict")
		return -1
	}
	return 0
}

func contextSetStatusDict(ts *ThreadState, self, value Value) int {
	c := asDecContext(self)
	var flags uint32
	if PyDecSignalDict_Check(value) {
		if asSignalDict(value).flags == nil {
			PyErr_SetString(ts, PyExc_ValueError, invalidSignaldictErrorMsg)
			return -1
		}
		flags = *asSignalDict(value).flags
	} else {
		flags = decDictAsFlags(ts, c.state, value)
		if flags&decErrors != 0 {
			return -1
		}
	}
	if !c.ctx.Qsetstatus(flags) {
		PyErr_SetString(ts, PyExc_RuntimeError, "internal error in context_setstatus_dict")
		return -1
	}
	return 0
}

func contextSetTrapsList(ts *ThreadState, self, value Value) int {
	c := asDecContext(self)
	flags := decListAsFlags(ts, c.state, value)
	if flags&decErrors != 0 {
		return -1
	}
	c.ctx.Traps = flags
	return 0
}

func contextSetStatusList(ts *ThreadState, self, value Value) int {
	c := asDecContext(self)
	flags := decListAsFlags(ts, c.state, value)
	if flags&decErrors != 0 {
		return -1
	}
	c.ctx.Status = flags
	return 0
}

func contextSetattrs(ts *ThreadState, self Value, prec, rounding, emin, emax, capitals, clamp, status, traps Value) int {
	if !Is(prec, Py_None) && contextSetPrec(ts, self, prec) < 0 {
		return -1
	}
	if !Is(rounding, Py_None) && contextSetRound(ts, self, rounding) < 0 {
		return -1
	}
	if !Is(emin, Py_None) && contextSetEmin(ts, self, emin) < 0 {
		return -1
	}
	if !Is(emax, Py_None) && contextSetEmax(ts, self, emax) < 0 {
		return -1
	}
	if !Is(capitals, Py_None) && contextSetCapitals(ts, self, capitals) < 0 {
		return -1
	}
	if !Is(clamp, Py_None) && contextSetClamp(ts, self, clamp) < 0 {
		return -1
	}
	if !Is(traps, Py_None) {
		var ret int
		if PyList_Check(traps) {
			ret = contextSetTrapsList(ts, self, traps)
		} else {
			ret = contextSetTrapsDict(ts, self, traps)
		}
		if ret < 0 {
			return ret
		}
	}
	if !Is(status, Py_None) {
		var ret int
		if PyList_Check(status) {
			ret = contextSetStatusList(ts, self, status)
		} else {
			ret = contextSetStatusDict(ts, self, status)
		}
		if ret < 0 {
			return ret
		}
	}
	return 0
}

var contextInitParser = decParser("Context", "prec", "rounding", "Emin", "Emax", "capitals", "clamp", "flags", "traps")

func contextInit(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	prec, rounding, emin, emax := Py_None, Py_None, Py_None, Py_None
	capitals, clamp, status, traps := Py_None, Py_None, Py_None, Py_None
	if !decUnpack(ts, contextInitParser, args, kwds, 0, 8,
		&prec, &rounding, &emin, &emax, &capitals, &clamp, &status, &traps) {
		return -1
	}
	// The clinic wrapper leaves unset optional parameters at their
	// defaults; decUnpack stores NULL for them instead.
	for _, p := range []*Value{&prec, &rounding, &emin, &emax, &capitals, &clamp, &status, &traps} {
		if p.IsNULL() {
			*p = Py_None
		}
	}
	return contextSetattrs(ts, self, prec, rounding, emin, emax, capitals, clamp, status, traps)
}

// decSignalBitNames is dec_signal_string: the repr name of each status bit
// in bit order, as mpd_lsnprint_signals prints them. The IEEE invalid
// operation group collapses to a single InvalidOperation.
var decSignalBitNames = [15]string{
	"Clamped",          // 0: MPD_Clamped
	"InvalidOperation", // 1: MPD_Conversion_syntax
	"DivisionByZero",   // 2: MPD_Division_by_zero
	"InvalidOperation", // 3: MPD_Division_impossible
	"InvalidOperation", // 4: MPD_Division_undefined
	"InvalidOperation", // 5: MPD_Fpu_error
	"Inexact",          // 6: MPD_Inexact
	"InvalidOperation", // 7: MPD_Invalid_context
	"InvalidOperation", // 8: MPD_Invalid_operation
	"InvalidOperation", // 9: MPD_Malloc_error
	"FloatOperation",   // 10: MPD_Not_implemented (MPD_Float_operation)
	"Overflow",         // 11: MPD_Overflow
	"Rounded",          // 12: MPD_Rounded
	"Subnormal",        // 13: MPD_Subnormal
	"Underflow",        // 14: MPD_Underflow
}

func signalNames(state *decimalState, flags uint32) string {
	s := "["
	first := true
	ieeeInvalidDone := false
	for j := 0; j < 15; j++ {
		f := flags & (1 << uint(j))
		if f == 0 {
			continue
		}
		if f&mpdec.MPD_IEEE_Invalid_operation != 0 {
			if ieeeInvalidDone {
				continue
			}
			ieeeInvalidDone = true
		}
		if !first {
			s += ", "
		}
		s += decSignalBitNames[j]
		first = false
	}
	return s + "]"
}

func contextRepr(ts *ThreadState, self Value) Value {
	c := asDecContext(self)
	return PyUnicode_FromString(fmt.Sprintf("Context(prec=%d, rounding=%s, Emin=%d, Emax=%d, capitals=%d, clamp=%d, flags=%s, traps=%s)",
		c.ctx.Prec, mpdec.RoundString[c.ctx.Round], c.ctx.Emin, c.ctx.Emax,
		c.capitals, c.ctx.Clamp, signalNames(c.state, c.ctx.Status), signalNames(c.state, c.ctx.Traps)))
}

func contextCopy(ts *ThreadState, self Value) Value {
	c := asDecContext(self)
	copyv := newDecimalContext(ts, c.state, &PyDecContext_Type)
	if copyv.IsNULL() {
		return NULL
	}
	cc := asDecContext(copyv)
	cc.ctx = c.ctx
	cc.ctx.Newtrap = 0
	cc.capitals = c.capitals
	return copyv
}

func contextClearTraps(ts *ThreadState, self Value) Value {
	asDecContext(self).ctx.Traps = 0
	return Py_None
}

func contextClearFlags(ts *ThreadState, self Value) Value {
	asDecContext(self).ctx.Status = 0
	return Py_None
}

// contextOwnAttr reports whether contextGetAttr finds name itself. Every other
// attribute of a context is an ordinary one.
func contextOwnAttr(name *StrObject) bool {
	return _PyUnicode_EqualToASCIIString(name, "traps") || _PyUnicode_EqualToASCIIString(name, "flags")
}

func contextGetAttr(ts *ThreadState, self Value, name *StrObject) Value {
	if _PyUnicode_EqualToASCIIString(name, "traps") {
		return asDecContext(self).traps
	}
	if _PyUnicode_EqualToASCIIString(name, "flags") {
		return asDecContext(self).flags
	}
	return PyObject_GenericGetAttr(ts, self, name)
}

func contextSetAttr(ts *ThreadState, self Value, name *StrObject, value Value) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError, "context attributes cannot be deleted")
		return -1
	}
	if _PyUnicode_EqualToASCIIString(name, "traps") {
		return contextSetTrapsDict(ts, self, value)
	}
	if _PyUnicode_EqualToASCIIString(name, "flags") {
		return contextSetStatusDict(ts, self, value)
	}
	return PyObject_GenericSetAttr(ts, self, name, value)
}

func contextGetPrec(ts *ThreadState, self Value, closure any) Value {
	return MakeInt(asDecContext(self).ctx.Prec)
}
func contextGetEmax(ts *ThreadState, self Value, closure any) Value {
	return MakeInt(asDecContext(self).ctx.Emax)
}
func contextGetEmin(ts *ThreadState, self Value, closure any) Value {
	return MakeInt(asDecContext(self).ctx.Emin)
}
func contextGetRounding(ts *ThreadState, self Value, closure any) Value {
	c := asDecContext(self)
	return c.state.roundMap[c.ctx.Round]
}
func contextGetCapitals(ts *ThreadState, self Value, closure any) Value {
	return MakeInt(int64(asDecContext(self).capitals))
}
func contextGetClamp(ts *ThreadState, self Value, closure any) Value {
	return MakeInt(int64(asDecContext(self).ctx.Clamp))
}
func contextGetEtiny(ts *ThreadState, self Value) Value {
	return MakeInt(asDecContext(self).ctx.Etiny())
}
func contextGetEtop(ts *ThreadState, self Value) Value {
	return MakeInt(asDecContext(self).ctx.Etop())
}

func contextRadix(ts *ThreadState, self Value) Value {
	return PyDec_FromMpd(ts, mpdec.Settriple(mpdec.MPD_POS, 10, 0), &asDecContext(self).ctx)
}

func init() {
	_init_global_state()
	PyDecContext_Type = TypeObject{
		TpName: "decimal.Context",
		// The spec of the type in C sets its slots, so the heap type has
		// the wrapper of each of them in its dict, those that equal the
		// slots of the base too (see specSlots).
		specSlots:   true,
		TpDoc:       context_init__doc__,
		TpBasicsize: 104,
		TpRepr:      contextRepr,
		TpGetattro:  contextGetAttr,
		TpSetattro:  contextSetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
		TpMethods: []PyMethodDef{
			// Unary arithmetic functions
			{MlName: "abs", MlMeth: ctxUnaryMethod("abs", mpdec.Qabs, mpdec.LongUnary), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_abs__doc__},
			{MlName: "exp", MlMeth: ctxUnaryMethod("exp", mpdec.Qexp, mpdec.LongExp), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_exp__doc__},
			{MlName: "ln", MlMeth: ctxUnaryMethod("ln", mpdec.Qln, mpdec.LongExp), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_ln__doc__},
			{MlName: "log10", MlMeth: ctxUnaryMethod("log10", mpdec.Qlog10, mpdec.LongExp), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_log10__doc__},
			{MlName: "minus", MlMeth: ctxUnaryMethod("minus", mpdec.Qminus, mpdec.LongUnary), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_minus__doc__},
			{MlName: "next_minus", MlMeth: ctxUnaryMethod("next_minus", mpdec.QnextMinus, mpdec.LongPadded), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_next_minus__doc__},
			{MlName: "next_plus", MlMeth: ctxUnaryMethod("next_plus", mpdec.QnextPlus, mpdec.LongPadded), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_next_plus__doc__},
			{MlName: "normalize", MlMeth: ctxUnaryMethod("normalize", mpdec.Qreduce, mpdec.LongUnary), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_normalize__doc__},
			{MlName: "plus", MlMeth: ctxUnaryMethod("plus", mpdec.Qplus, mpdec.LongUnary), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_plus__doc__},
			{MlName: "to_integral", MlMeth: ctxUnaryMethod("to_integral", mpdec.QroundToInt, mpdec.LongUnary), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_to_integral__doc__},
			{MlName: "to_integral_exact", MlMeth: ctxUnaryMethod("to_integral_exact", mpdec.QroundToIntx, mpdec.LongUnary), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_to_integral_exact__doc__},
			{MlName: "to_integral_value", MlMeth: ctxUnaryMethod("to_integral_value", mpdec.QroundToInt, mpdec.LongUnary), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_to_integral_value__doc__},
			{MlName: "sqrt", MlMeth: ctxUnaryMethod("sqrt", mpdec.Qsqrt, mpdec.LongSqrt), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_sqrt__doc__},

			// Binary arithmetic functions
			{MlName: "add", MlMeth: ctxBinaryMethod("add", mpdec.Qadd, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_add__doc__},
			{MlName: "compare", MlMeth: ctxBinaryMethod("compare", decCompare, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_compare__doc__},
			{MlName: "compare_signal", MlMeth: ctxBinaryMethod("compare_signal", decCompareSignal, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_compare_signal__doc__},
			{MlName: "divide", MlMeth: ctxBinaryMethod("divide", mpdec.Qdiv, mpdec.LongDiv), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_divide__doc__},
			{MlName: "divide_int", MlMeth: ctxBinaryMethod("divide_int", mpdec.Qdivint, mpdec.LongDivmod), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_divide_int__doc__},
			{MlName: "divmod", MlMeth: methFastcall(ctxDivmod), MlFlags: METH_FASTCALL, MlDoc: _decimal_Context_divmod__doc__},
			{MlName: "max", MlMeth: ctxBinaryMethod("max", mpdec.Qmax, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_max__doc__},
			{MlName: "max_mag", MlMeth: ctxBinaryMethod("max_mag", mpdec.QmaxMag, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_max_mag__doc__},
			{MlName: "min", MlMeth: ctxBinaryMethod("min", mpdec.Qmin, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_min__doc__},
			{MlName: "min_mag", MlMeth: ctxBinaryMethod("min_mag", mpdec.QminMag, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_min_mag__doc__},
			{MlName: "multiply", MlMeth: ctxBinaryMethod("multiply", mpdec.Qmul, mpdec.LongMul), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_multiply__doc__},
			{MlName: "next_toward", MlMeth: ctxBinaryMethod("next_toward", mpdec.QnextToward, mpdec.LongPadded2), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_next_toward__doc__},
			{MlName: "quantize", MlMeth: ctxBinaryMethod("quantize", mpdec.Qquantize, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_quantize__doc__},
			{MlName: "remainder", MlMeth: ctxBinaryMethod("remainder", mpdec.Qrem, mpdec.LongDivmod), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_remainder__doc__},
			{MlName: "remainder_near", MlMeth: ctxBinaryMethod("remainder_near", mpdec.QremNear, mpdec.LongDivmod), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_remainder_near__doc__},
			{MlName: "subtract", MlMeth: ctxBinaryMethod("subtract", mpdec.Qsub, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_subtract__doc__},

			// Binary or ternary arithmetic functions
			{MlName: "power", MlMeth: methMethod(ctxPower), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_power__doc__},

			// Ternary arithmetic functions
			{MlName: "fma", MlMeth: ctxTernaryMethod("fma", mpdec.Qfma, mpdec.LongFma), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_fma__doc__},

			// No argument
			{MlName: "Etiny", MlMeth: methNoargs(contextGetEtiny), MlFlags: METH_NOARGS, MlDoc: _decimal_Context_Etiny__doc__},
			{MlName: "Etop", MlMeth: methNoargs(contextGetEtop), MlFlags: METH_NOARGS, MlDoc: _decimal_Context_Etop__doc__},
			{MlName: "radix", MlMeth: decNoArgs("radix", contextRadix), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_radix__doc__},

			// Boolean functions
			{MlName: "is_canonical", MlMeth: decPosonly1("is_canonical", ctxIsCanonical), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_is_canonical__doc__},
			{MlName: "is_finite", MlMeth: ctxBoolFuncNoCtx("is_finite", func(d *mpdec.Mpd) bool { return d.Isfinite() }), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_is_finite__doc__},
			{MlName: "is_infinite", MlMeth: ctxBoolFuncNoCtx("is_infinite", func(d *mpdec.Mpd) bool { return d.Isinfinite() }), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_is_infinite__doc__},
			{MlName: "is_nan", MlMeth: ctxBoolFuncNoCtx("is_nan", func(d *mpdec.Mpd) bool { return d.Isnan() }), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_is_nan__doc__},
			{MlName: "is_normal", MlMeth: ctxBoolFunc("is_normal", func(d *mpdec.Mpd, c *mpdec.Context) bool {
				return d.Isfinite() && !d.Iszero() && d.Isnormal(c)
			}), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_is_normal__doc__},
			{MlName: "is_qnan", MlMeth: ctxBoolFuncNoCtx("is_qnan", func(d *mpdec.Mpd) bool { return d.Isqnan() }), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_is_qnan__doc__},
			{MlName: "is_signed", MlMeth: ctxBoolFuncNoCtx("is_signed", func(d *mpdec.Mpd) bool { return d.Isnegative() }), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_is_signed__doc__},
			{MlName: "is_snan", MlMeth: ctxBoolFuncNoCtx("is_snan", func(d *mpdec.Mpd) bool { return d.Issnan() }), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_is_snan__doc__},
			{MlName: "is_subnormal", MlMeth: ctxBoolFunc("is_subnormal", func(d *mpdec.Mpd, c *mpdec.Context) bool { return d.Issubnormal(c) }), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_is_subnormal__doc__},
			{MlName: "is_zero", MlMeth: ctxBoolFuncNoCtx("is_zero", func(d *mpdec.Mpd) bool { return d.Iszero() }), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_is_zero__doc__},

			// Functions with a single decimal argument
			{MlName: "_apply", MlMeth: decPosonly1("_apply", ctxApply), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context__apply__doc__},
			{MlName: "canonical", MlMeth: decPosonly1("canonical", ctxCanonical), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_canonical__doc__},
			{MlName: "copy_abs", MlMeth: decPosonly1("copy_abs", ctxCopyAbs), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_copy_abs__doc__},
			{MlName: "copy_decimal", MlMeth: decPosonly1("copy_decimal", ctxCopyDecimal), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_copy_decimal__doc__},
			{MlName: "copy_negate", MlMeth: decPosonly1("copy_negate", ctxCopyNegate), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_copy_negate__doc__},
			{MlName: "logb", MlMeth: ctxUnaryMethod("logb", mpdec.Qlogb, mpdec.LongUnary), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_logb__doc__},
			{MlName: "logical_invert", MlMeth: ctxUnaryMethod("logical_invert", mpdec.Qinvert, mpdec.LongPadded), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_logical_invert__doc__},
			{MlName: "number_class", MlMeth: decPosonly1("number_class", ctxNumberClass), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_number_class__doc__},
			{MlName: "to_sci_string", MlMeth: decPosonly1("to_sci_string", ctxToSciString), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_to_sci_string__doc__},
			{MlName: "to_eng_string", MlMeth: decPosonly1("to_eng_string", ctxToEngString), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_to_eng_string__doc__},

			// Functions with two decimal arguments
			{MlName: "compare_total", MlMeth: ctxBinaryMethodNoCtx("compare_total", decCompareTotal), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_compare_total__doc__},
			{MlName: "compare_total_mag", MlMeth: ctxBinaryMethodNoCtx("compare_total_mag", decCompareTotalMag), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_compare_total_mag__doc__},
			{MlName: "copy_sign", MlMeth: decPosonly2("copy_sign", ctxCopySign), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_copy_sign__doc__},
			{MlName: "logical_and", MlMeth: ctxBinaryMethod("logical_and", mpdec.Qand, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_logical_and__doc__},
			{MlName: "logical_or", MlMeth: ctxBinaryMethod("logical_or", mpdec.Qor, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_logical_or__doc__},
			{MlName: "logical_xor", MlMeth: ctxBinaryMethod("logical_xor", mpdec.Qxor, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_logical_xor__doc__},
			{MlName: "rotate", MlMeth: ctxBinaryMethod("rotate", mpdec.Qrotate, mpdec.LongPadded2), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_rotate__doc__},
			{MlName: "same_quantum", MlMeth: decPosonly2("same_quantum", ctxSameQuantum), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_same_quantum__doc__},
			{MlName: "scaleb", MlMeth: ctxBinaryMethod("scaleb", mpdec.Qscaleb, mpdec.LongAdd), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_scaleb__doc__},
			{MlName: "shift", MlMeth: ctxBinaryMethod("shift", mpdec.Qshift, mpdec.LongPadded2), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_shift__doc__},

			// Set context values
			{MlName: "clear_flags", MlMeth: methNoargs(contextClearFlags), MlFlags: METH_NOARGS, MlDoc: _decimal_Context_clear_flags__doc__},
			{MlName: "clear_traps", MlMeth: methNoargs(contextClearTraps), MlFlags: METH_NOARGS, MlDoc: _decimal_Context_clear_traps__doc__},

			// Miscellaneous
			{MlName: "__copy__", MlMeth: decNoArgs("__copy__", contextCopy), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context___copy____doc__},
			{MlName: "__reduce__", MlMeth: decNoArgs("__reduce__", contextReduce), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context___reduce____doc__},
			{MlName: "copy", MlMeth: decNoArgs("copy", contextCopy), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_copy__doc__},
			{MlName: "create_decimal", MlMeth: methFastcall(ctxCreateDecimal), MlFlags: METH_FASTCALL, MlDoc: _decimal_Context_create_decimal__doc__},
			{MlName: "create_decimal_from_float", MlMeth: decPosonly1("create_decimal_from_float", ctxCreateDecimalFromFloat), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _decimal_Context_create_decimal_from_float__doc__},
		},
		TpGetset: []PyGetSetDef{
			{Name: "prec", Get: contextGetPrec, Set: func(ts *ThreadState, obj, value Value, closure any) int {
				return contextSetPrec(ts, obj, value)
			}},
			{Name: "Emax", Get: contextGetEmax, Set: func(ts *ThreadState, obj, value Value, closure any) int {
				return contextSetEmax(ts, obj, value)
			}},
			{Name: "Emin", Get: contextGetEmin, Set: func(ts *ThreadState, obj, value Value, closure any) int {
				return contextSetEmin(ts, obj, value)
			}},
			{Name: "rounding", Get: contextGetRounding, Set: func(ts *ThreadState, obj, value Value, closure any) int {
				return contextSetRound(ts, obj, value)
			}},
			{Name: "capitals", Get: contextGetCapitals, Set: func(ts *ThreadState, obj, value Value, closure any) int {
				return contextSetCapitals(ts, obj, value)
			}},
			{Name: "clamp", Get: contextGetClamp, Set: func(ts *ThreadState, obj, value Value, closure any) int {
				return contextSetClamp(ts, obj, value)
			}},
		},
		TpInit: contextInit,
		TpNew:  contextNew,
		layout: layoutOf[PyDecContextObject](0),
	}
	registerStaticType(&PyDecContext_Type)
}
