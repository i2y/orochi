// orochi: the operations of _decimal.c that calls for money and measurements
// are made of, for coefficients of one word (mpdec.Word): the result is
// computed in registers and written into its object once. What mpdec refuses
// goes on to the function that translates the one of _decimal.c.

package vm

import "github.com/i2y/orochi/internal/mpdec"

// decWord returns the value of a Decimal, or of an int held in a value, that is
// a Word.
func decWord(v Value) (w mpdec.Word, ok bool) {
	if v.O == smallIntObject {
		return mpdec.WordI64(int64(v.N)), true
	}
	if v.O.ObType != &PyDec_Type {
		return mpdec.Word{}, false
	}
	return asDecimal(v).dec.Word()
}

// decFromWord is PyDec_FromMpd for a Word.
func decFromWord(w mpdec.Word) Value {
	d := &PyDecObject{Object: Object{ObType: &PyDec_Type}, hash: -1, dec: w.Mpd()}
	return Value{O: &d.Object}
}

// nmDecAddWord, nmDecSubWord and nmDecMulWord are the number methods of the
// type, before nmDecAdd, nmDecSub and nmDecMul. A result that is a Word is exact:
// it adds nothing to the status of the context.
func nmDecAddWord(ts *ThreadState, v, w Value) Value {
	if a, ok := decWord(v); ok {
		if b, ok := decWord(w); ok {
			context := decimalCurrentContext(ts)
			if context.IsNULL() {
				return NULL
			}
			if r, ok := mpdec.AddWord(a, b, &asDecContext(context).ctx); ok {
				return decFromWord(r)
			}
		}
	}
	return nmDecAdd(ts, v, w)
}

func nmDecSubWord(ts *ThreadState, v, w Value) Value {
	if a, ok := decWord(v); ok {
		if b, ok := decWord(w); ok {
			context := decimalCurrentContext(ts)
			if context.IsNULL() {
				return NULL
			}
			b.Flags ^= mpdec.MPD_NEG // mpd_qsub
			if r, ok := mpdec.AddWord(a, b, &asDecContext(context).ctx); ok {
				return decFromWord(r)
			}
		}
	}
	return nmDecSub(ts, v, w)
}

func nmDecMulWord(ts *ThreadState, v, w Value) Value {
	if a, ok := decWord(v); ok {
		if b, ok := decWord(w); ok {
			context := decimalCurrentContext(ts)
			if context.IsNULL() {
				return NULL
			}
			if r, ok := mpdec.MulWord(a, b, &asDecContext(context).ctx); ok {
				return decFromWord(r)
			}
		}
	}
	return nmDecMul(ts, v, w)
}

// decQuantizeWord is mpd_qquantize for v and exp with context, and what
// _decimal.c does with the result. done is false when mpdec refuses.
func decQuantizeWord(ts *ThreadState, v, exp, context Value) (res Value, done bool) {
	a, ok := decWord(v)
	if !ok {
		return NULL, false
	}
	b, ok := decWord(exp)
	if !ok {
		return NULL, false
	}
	r, status, ok := mpdec.QuantizeWord(a, b.Exp, &asDecContext(context).ctx)
	if !ok {
		return NULL, false
	}
	if decAddstatus(ts, context, status) != 0 {
		return NULL, true
	}
	return decFromWord(r), true
}

// ctxQuantize is the quantize method of a context, before the one that
// ctxBinaryMethod makes.
func ctxQuantize(ts *ThreadState, self, x, y Value) Value {
	if res, done := decQuantizeWord(ts, x, y, self); done {
		return res
	}
	return decCtxBinary(ts, self, x, y, mpdec.Qquantize, mpdec.LongAdd)
}
