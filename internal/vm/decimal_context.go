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
	return newDecimalContext(ts, decimal_get_state(ts), typ)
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

// ctxDivmod is _decimal_Context_divmod: a fastcall method without keywords
// of exactly two positional arguments.
func ctxDivmod(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	if kwargs != nil && PyDict_GET_SIZE(kwargs) != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "Context.divmod() takes no keyword arguments")
		return NULL
	}
	nargs := len(args.ObItem)
	if !_PyArg_CheckPositional(ts, "divmod", nargs, 2, 2) {
		return NULL
	}
	a := decConvertOp(ts, args.ObItem[0], self, true)
	if a.IsNULL() {
		return NULL
	}
	b := decConvertOp(ts, args.ObItem[1], self, true)
	if b.IsNULL() {
		return NULL
	}
	status := uint32(0)
	q, r := mpdec.Qdivmod(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(self).ctx, &status)
	if decAddstatus(ts, self, status) != 0 {
		return NULL
	}
	return PyTuple_Pack(PyDec_FromMpd(ts, q, nil), PyDec_FromMpd(ts, r, nil))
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
		TpName:      "decimal.Context",
		TpDoc:       doc_context,
		TpBasicsize: 104,
		TpRepr:      contextRepr,
		TpGetattro:  contextGetAttr,
		TpSetattro:  contextSetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpMethods: []PyMethodDef{
			{MlName: "clear_flags", MlMeth: methNoargs(contextClearFlags), MlFlags: METH_NOARGS, MlDoc: doc_ctx_clear_flags},
			{MlName: "clear_traps", MlMeth: methNoargs(contextClearTraps), MlFlags: METH_NOARGS, MlDoc: doc_ctx_clear_traps},
			{MlName: "copy", MlMeth: methVarargsKw(decNoargs("copy", contextCopy)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_copy},
			{MlName: "__copy__", MlMeth: methNoargs(contextCopy), MlFlags: METH_NOARGS},
			{MlName: "Etiny", MlMeth: methNoargs(contextGetEtiny), MlFlags: METH_NOARGS, MlDoc: doc_ctx_Etiny},
			{MlName: "Etop", MlMeth: methNoargs(contextGetEtop), MlFlags: METH_NOARGS, MlDoc: doc_ctx_Etop},
			{MlName: "radix", MlMeth: methVarargsKw(decNoargs("radix", contextRadix)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_radix},
			{MlName: "add", MlMeth: methVarargsKw(ctxBinaryMethod("add", mpdec.Qadd)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_add},
			{MlName: "subtract", MlMeth: methVarargsKw(ctxBinaryMethod("subtract", mpdec.Qsub)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_subtract},
			{MlName: "multiply", MlMeth: methVarargsKw(ctxBinaryMethod("multiply", mpdec.Qmul)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_multiply},
			{MlName: "divide", MlMeth: methVarargsKw(ctxBinaryMethod("divide", mpdec.Qdiv)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_divide},
			{MlName: "divide_int", MlMeth: methVarargsKw(ctxBinaryMethod("divide_int", mpdec.Qdivint)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_divide_int},
			{MlName: "remainder", MlMeth: methVarargsKw(ctxBinaryMethod("remainder", mpdec.Qrem)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_remainder},
			{MlName: "remainder_near", MlMeth: methVarargsKw(ctxBinaryMethod("remainder_near", mpdec.QremNear)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_remainder_near},
			{MlName: "max", MlMeth: methVarargsKw(ctxBinaryMethod("max", mpdec.Qmax)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_max},
			{MlName: "min", MlMeth: methVarargsKw(ctxBinaryMethod("min", mpdec.Qmin)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_min},
			{MlName: "max_mag", MlMeth: methVarargsKw(ctxBinaryMethod("max_mag", mpdec.QmaxMag)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_max_mag},
			{MlName: "min_mag", MlMeth: methVarargsKw(ctxBinaryMethod("min_mag", mpdec.QminMag)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_min_mag},
			{MlName: "next_toward", MlMeth: methVarargsKw(ctxBinaryMethod("next_toward", mpdec.QnextToward)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_next_toward},
			{MlName: "logical_and", MlMeth: methVarargsKw(ctxBinaryMethod("logical_and", mpdec.Qand)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_logical_and},
			{MlName: "logical_or", MlMeth: methVarargsKw(ctxBinaryMethod("logical_or", mpdec.Qor)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_logical_or},
			{MlName: "logical_xor", MlMeth: methVarargsKw(ctxBinaryMethod("logical_xor", mpdec.Qxor)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_logical_xor},
			{MlName: "rotate", MlMeth: methVarargsKw(ctxBinaryMethod("rotate", mpdec.Qrotate)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_rotate},
			{MlName: "shift", MlMeth: methVarargsKw(ctxBinaryMethod("shift", mpdec.Qshift)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_shift},
			{MlName: "scaleb", MlMeth: methVarargsKw(ctxBinaryMethod("scaleb", mpdec.Qscaleb)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_scaleb},
			{MlName: "fma", MlMeth: methVarargsKw(ctxTernaryMethod("fma", mpdec.Qfma)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_fma},
			{MlName: "plus", MlMeth: methVarargsKw(ctxUnaryMethod("plus", mpdec.Qplus)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_plus},
			{MlName: "minus", MlMeth: methVarargsKw(ctxUnaryMethod("minus", mpdec.Qminus)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_minus},
			{MlName: "abs", MlMeth: methVarargsKw(ctxUnaryMethod("abs", mpdec.Qabs)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_abs},
			{MlName: "sqrt", MlMeth: methVarargsKw(ctxUnaryMethod("sqrt", mpdec.Qsqrt)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_sqrt},
			{MlName: "next_plus", MlMeth: methVarargsKw(ctxUnaryMethod("next_plus", mpdec.QnextPlus)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_next_plus},
			{MlName: "next_minus", MlMeth: methVarargsKw(ctxUnaryMethod("next_minus", mpdec.QnextMinus)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_next_minus},
			{MlName: "normalize", MlMeth: methVarargsKw(ctxUnaryMethod("normalize", mpdec.Qreduce)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_normalize},
			{MlName: "exp", MlMeth: methVarargsKw(ctxUnaryMethod("exp", mpdec.Qexp)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_exp},
			{MlName: "ln", MlMeth: methVarargsKw(ctxUnaryMethod("ln", mpdec.Qln)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_ln},
			{MlName: "log10", MlMeth: methVarargsKw(ctxUnaryMethod("log10", mpdec.Qlog10)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_log10},
			{MlName: "power", MlMeth: methVarargsKw(ctxPower), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_power},
			{MlName: "logical_invert", MlMeth: methVarargsKw(ctxUnaryMethod("logical_invert", mpdec.Qinvert)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_logical_invert},
			{MlName: "logb", MlMeth: methVarargsKw(ctxUnaryMethod("logb", mpdec.Qlogb)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_logb},
			{MlName: "to_integral", MlMeth: methVarargsKw(ctxUnaryMethod("to_integral", mpdec.QroundToInt)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_to_integral},
			{MlName: "to_integral_value", MlMeth: methVarargsKw(ctxUnaryMethod("to_integral_value", mpdec.QroundToInt)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_to_integral_value},
			{MlName: "to_integral_exact", MlMeth: methVarargsKw(ctxUnaryMethod("to_integral_exact", mpdec.QroundToIntx)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_to_integral_exact},
			{MlName: "to_sci_string", MlMeth: methVarargsKw(ctxUnary("to_sci_string", func(ts *ThreadState, self, v Value) Value {
				a := decConvertOp(ts, v, self, true)
				if a.IsNULL() {
					return NULL
				}
				return PyUnicode_FromString(mpdec.ToSci(&asDecimal(a).dec, asDecContext(self).capitals != 0))
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_to_sci_string},
			{MlName: "compare", MlMeth: methVarargsKw(ctxBinary("compare", func(ts *ThreadState, self, av, bv Value) Value {
				a := decConvertOp(ts, av, self, true)
				if a.IsNULL() {
					return NULL
				}
				b := decConvertOp(ts, bv, self, true)
				if b.IsNULL() {
					return NULL
				}
				status := uint32(0)
				r, _ := mpdec.Qcompare(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(self).ctx, &status)
				return decFinishUnary(ts, r, self, status)
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_compare},
			{MlName: "compare_signal", MlMeth: methVarargsKw(ctxBinary("compare_signal", func(ts *ThreadState, self, av, bv Value) Value {
				a := decConvertOp(ts, av, self, true)
				if a.IsNULL() {
					return NULL
				}
				b := decConvertOp(ts, bv, self, true)
				if b.IsNULL() {
					return NULL
				}
				status := uint32(0)
				r, _ := mpdec.QcompareSignal(&asDecimal(a).dec, &asDecimal(b).dec, &asDecContext(self).ctx, &status)
				return decFinishUnary(ts, r, self, status)
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_compare_signal},
			{MlName: "divmod", MlMeth: methVarargsKw(ctxDivmod), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_divmod},
			{MlName: "number_class", MlMeth: methVarargsKw(ctxUnary("number_class", func(ts *ThreadState, self, v Value) Value {
				a := decConvertOp(ts, v, self, true)
				if a.IsNULL() {
					return NULL
				}
				return PyUnicode_FromString(mpdec.Class(&asDecimal(a).dec, &asDecContext(self).ctx))
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_number_class},
			{MlName: "same_quantum", MlMeth: methVarargsKw(ctxBinary("same_quantum", func(ts *ThreadState, self, av, bv Value) Value {
				a := decConvertOp(ts, av, self, true)
				if a.IsNULL() {
					return NULL
				}
				b := decConvertOp(ts, bv, self, true)
				if b.IsNULL() {
					return NULL
				}
				return PyBool_FromLong(mpdec.SameQuantum(&asDecimal(a).dec, &asDecimal(b).dec))
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_same_quantum},
			{MlName: "is_finite", MlMeth: methVarargsKw(ctxUnaryPred("is_finite", func(d *mpdec.Mpd) bool { return d.Isfinite() })), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_is_finite},
			{MlName: "is_infinite", MlMeth: methVarargsKw(ctxUnaryPred("is_infinite", func(d *mpdec.Mpd) bool { return d.Isinfinite() })), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_is_infinite},
			{MlName: "is_nan", MlMeth: methVarargsKw(ctxUnaryPred("is_nan", func(d *mpdec.Mpd) bool { return d.Isnan() })), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_is_nan},
			{MlName: "is_qnan", MlMeth: methVarargsKw(ctxUnaryPred("is_qnan", func(d *mpdec.Mpd) bool { return d.Isqnan() })), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_is_qnan},
			{MlName: "is_snan", MlMeth: methVarargsKw(ctxUnaryPred("is_snan", func(d *mpdec.Mpd) bool { return d.Issnan() })), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_is_snan},
			{MlName: "is_signed", MlMeth: methVarargsKw(ctxUnaryPred("is_signed", func(d *mpdec.Mpd) bool { return d.Isnegative() })), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_is_signed},
			{MlName: "is_zero", MlMeth: methVarargsKw(ctxUnaryPred("is_zero", func(d *mpdec.Mpd) bool { return d.Iszero() })), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_is_zero},
			{MlName: "is_canonical", MlMeth: methVarargsKw(ctxUnary("is_canonical", func(ts *ThreadState, self, v Value) Value {
				if !PyDec_Check(v) {
					PyErr_SetString(ts, PyExc_TypeError, "argument must be a Decimal")
					return NULL
				}
				return Py_True
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_is_canonical},
			{MlName: "canonical", MlMeth: methVarargsKw(ctxUnary("canonical", func(ts *ThreadState, self, v Value) Value {
				// ctx_canonical: no conversion, the argument must be a Decimal.
				if !PyDec_Check(v) {
					PyErr_SetString(ts, PyExc_TypeError, "argument must be a Decimal")
					return NULL
				}
				return v
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_canonical},
			{MlName: "copy_abs", MlMeth: methVarargsKw(ctxUnary("copy_abs", func(ts *ThreadState, self, v Value) Value {
				a := decConvertOp(ts, v, self, true)
				if a.IsNULL() {
					return NULL
				}
				st := uint32(0)
				return PyDec_FromMpd(ts, mpdec.QcopyAbs(&asDecimal(a).dec, &st), nil)
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_copy_abs},
			{MlName: "copy_negate", MlMeth: methVarargsKw(ctxUnary("copy_negate", func(ts *ThreadState, self, v Value) Value {
				a := decConvertOp(ts, v, self, true)
				if a.IsNULL() {
					return NULL
				}
				st := uint32(0)
				return PyDec_FromMpd(ts, mpdec.QcopyNegate(&asDecimal(a).dec, &st), nil)
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_copy_negate},
			{MlName: "copy_sign", MlMeth: methVarargsKw(ctxBinary("copy_sign", func(ts *ThreadState, self, av, bv Value) Value {
				a := decConvertOp(ts, av, self, true)
				if a.IsNULL() {
					return NULL
				}
				b := decConvertOp(ts, bv, self, true)
				if b.IsNULL() {
					return NULL
				}
				st := uint32(0)
				return PyDec_FromMpd(ts, mpdec.QcopySign(&asDecimal(a).dec, &asDecimal(b).dec, &st), nil)
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_copy_sign},
			{MlName: "_apply", MlMeth: methVarargsKw(ctxUnary("_apply", ctxApply)), MlFlags: METH_VARARGS | METH_KEYWORDS},
			{MlName: "copy_decimal", MlMeth: methVarargsKw(ctxUnary("copy_decimal", func(ts *ThreadState, self, v Value) Value {
				return decConvertOp(ts, v, self, true)
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_copy_decimal},
			{MlName: "to_eng_string", MlMeth: methVarargsKw(ctxUnary("to_eng_string", func(ts *ThreadState, self, v Value) Value {
				a := decConvertOp(ts, v, self, true)
				if a.IsNULL() {
					return NULL
				}
				return PyUnicode_FromString(mpdec.ToEng(&asDecimal(a).dec, asDecContext(self).capitals != 0))
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_to_eng_string},
			{MlName: "compare_total", MlMeth: methVarargsKw(ctxBinary("compare_total", func(ts *ThreadState, self, av, bv Value) Value {
				a := decConvertOp(ts, av, self, true)
				if a.IsNULL() {
					return NULL
				}
				b := decConvertOp(ts, bv, self, true)
				if b.IsNULL() {
					return NULL
				}
				r, _ := mpdec.CompareTotal(&asDecimal(a).dec, &asDecimal(b).dec)
				return PyDec_FromMpd(ts, r, nil)
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_compare_total},
			{MlName: "compare_total_mag", MlMeth: methVarargsKw(ctxBinary("compare_total_mag", func(ts *ThreadState, self, av, bv Value) Value {
				a := decConvertOp(ts, av, self, true)
				if a.IsNULL() {
					return NULL
				}
				b := decConvertOp(ts, bv, self, true)
				if b.IsNULL() {
					return NULL
				}
				r, _ := mpdec.CompareTotalMag(&asDecimal(a).dec, &asDecimal(b).dec)
				return PyDec_FromMpd(ts, r, nil)
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_compare_total_mag},
			{MlName: "create_decimal_from_float", MlMeth: methVarargsKw(ctxUnary("create_decimal_from_float", ctxFromFloat)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_create_decimal_from_float},
			{MlName: "is_normal", MlMeth: methVarargsKw(ctxUnary("is_normal", func(ts *ThreadState, self, v Value) Value {
				a := decConvertOp(ts, v, self, true)
				if a.IsNULL() {
					return NULL
				}
				return PyBool_FromLong(asDecimal(a).dec.Isfinite() && !asDecimal(a).dec.Iszero() && asDecimal(a).dec.Isnormal(&asDecContext(self).ctx))
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_is_normal},
			{MlName: "is_subnormal", MlMeth: methVarargsKw(ctxUnary("is_subnormal", func(ts *ThreadState, self, v Value) Value {
				a := decConvertOp(ts, v, self, true)
				if a.IsNULL() {
					return NULL
				}
				return PyBool_FromLong(asDecimal(a).dec.Issubnormal(&asDecContext(self).ctx))
			})), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_is_subnormal},
			{MlName: "quantize", MlMeth: methVarargsKw(ctxBinary("quantize", ctxQuantizeImpl)), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_quantize},
			{MlName: "create_decimal", MlMeth: methVarargsKw(ctxCreateDecimal), MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: doc_ctx_create_decimal},
			{MlName: "__reduce__", MlMeth: methNoargs(contextReduce), MlFlags: METH_NOARGS},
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
