// Operations on large Decimals that a signal can interrupt.
//
// CPython runs an operation of libmpdec to its end. orochi: one that may take
// longer than about a millisecond (the functions of mpdec whose names start
// with Long) runs with a mpdec.Work, which checks the signals about once in
// a millisecond. An operation that the exception of a check ends has no
// effect: it returns before its status reaches the context.

package vm

import (
	"math/big"

	"github.com/i2y/orochi/internal/mpdec"
)

// decCheckItems is the number of digits of a tuple or characters of a str
// between two checks.
const decCheckItems = 1 << 16

type (
	decUnaryOp   = func(a *mpdec.Mpd, ctx *mpdec.Context, status *uint32) mpdec.Mpd
	decBinaryOp  = func(a, b *mpdec.Mpd, ctx *mpdec.Context, status *uint32) mpdec.Mpd
	decTernaryOp = func(a, b, c *mpdec.Mpd, ctx *mpdec.Context, status *uint32) mpdec.Mpd
)

// decInterruptible calls f, a long operation, and reports whether it
// returned. If not, the exception of a signal's handler or of an interrupt is
// set.
func decInterruptible(ts *ThreadState, f func(wk *mpdec.Work)) bool {
	return mpdec.Interruptible(func() bool { return PyErr_CheckSignals(ts) == 0 }, f)
}

// decLongOperation is a long operation with the context ctx, and
// decLongResult one whose status goes to context and whose result is
// returned.
func decLongOperation(ts *ThreadState, ctx *mpdec.Context, f func(ctx *mpdec.Context, status *uint32) mpdec.Mpd) (x mpdec.Mpd, status uint32, ok bool) {
	// A copy, as the handler of a signal may change the context.
	work := *ctx
	ok = decInterruptible(ts, func(wk *mpdec.Work) {
		work.Work = wk
		x = f(&work, &status)
	})
	return x, status, ok
}

func decLongResult(ts *ThreadState, context Value, ctx *mpdec.Context, f func(ctx *mpdec.Context, status *uint32) mpdec.Mpd) Value {
	x, status, ok := decLongOperation(ts, ctx, f)
	if !ok {
		return NULL
	}
	return decFinishUnary(ts, x, context, status)
}

func decLongUnary(ts *ThreadState, f decUnaryOp, a *mpdec.Mpd, context Value, ctx *mpdec.Context) Value {
	return decLongResult(ts, context, ctx, func(ctx *mpdec.Context, status *uint32) mpdec.Mpd { return f(a, ctx, status) })
}

func decLongBinary(ts *ThreadState, f decBinaryOp, a, b *mpdec.Mpd, context Value) Value {
	return decLongResult(ts, context, &asDecContext(context).ctx,
		func(ctx *mpdec.Context, status *uint32) mpdec.Mpd { return f(a, b, ctx, status) })
}

func decLongTernary(ts *ThreadState, f decTernaryOp, a, b, c *mpdec.Mpd, context Value) Value {
	return decLongResult(ts, context, &asDecContext(context).ctx,
		func(ctx *mpdec.Context, status *uint32) mpdec.Mpd { return f(a, b, c, ctx, status) })
}

// decLongQuantize is mpd_qquantize with the context ctx, whose status goes to
// context.
func decLongQuantize(ts *ThreadState, a, b *mpdec.Mpd, context Value, ctx *mpdec.Context) Value {
	return decLongResult(ts, context, ctx,
		func(ctx *mpdec.Context, status *uint32) mpdec.Mpd { return mpdec.Qquantize(a, b, ctx, status) })
}

// decDivmod is mpd_qdivmod with the tuple of its results.
func decDivmod(ts *ThreadState, a, b *mpdec.Mpd, context Value) Value {
	ctx := &asDecContext(context).ctx
	var q, r mpdec.Mpd
	status := uint32(0)
	if mpdec.LongDivmod(a, b, ctx) {
		var ok bool
		if q, r, status, ok = decLongDivmod(ts, a, b, ctx); !ok {
			return NULL
		}
	} else {
		q, r = mpdec.Qdivmod(a, b, ctx, &status)
	}
	if decAddstatus(ts, context, status) != 0 {
		return NULL
	}
	return PyTuple_Pack(PyDec_FromMpd(ts, q, nil), PyDec_FromMpd(ts, r, nil))
}

func decLongDivmod(ts *ThreadState, a, b *mpdec.Mpd, ctx *mpdec.Context) (q, r mpdec.Mpd, status uint32, ok bool) {
	q, status, ok = decLongOperation(ts, ctx, func(ctx *mpdec.Context, status *uint32) (q mpdec.Mpd) {
		q, r = mpdec.Qdivmod(a, b, ctx, status)
		return q
	})
	return q, r, status, ok
}

// decText is the str of a that write, mpdec.ToSci or mpdec.ToEng, makes; or
// NULL with an exception set. decLongText is that of a long one, with prefix
// and suffix around it.
func decText(ts *ThreadState, write func(a *mpdec.Mpd, upper bool, wk *mpdec.Work) string, a *mpdec.Mpd, upper bool) Value {
	if !mpdec.LongText(a) {
		return PyUnicode_FromString(write(a, upper, nil))
	}
	return decLongText(ts, write, a, upper, "", "")
}

func decLongText(ts *ThreadState, write func(a *mpdec.Mpd, upper bool, wk *mpdec.Work) string, a *mpdec.Mpd, upper bool, prefix, suffix string) Value {
	var s string
	if !decInterruptible(ts, func(wk *mpdec.Work) { s = write(a, upper, wk) }) {
		return NULL
	}
	return newStrData(prefix+s+suffix, PyUnicode_1BYTE_KIND, true).value()
}

// decSetString is mpd_qset_string. ok is false when an exception is set.
func decSetString(ts *ThreadState, s string, ctx *mpdec.Context) (x mpdec.Mpd, status uint32, ok bool) {
	if !mpdec.LongString(s) {
		x = mpdec.QsetString(s, ctx, &status)
		return x, status, true
	}
	return decLongOperation(ts, ctx, func(ctx *mpdec.Context, status *uint32) mpdec.Mpd { return mpdec.QsetString(s, ctx, status) })
}

// decCoeffBig returns the coefficient of a, or nil with an exception set.
func decCoeffBig(ts *ThreadState, a *mpdec.Mpd) *big.Int {
	w := &longWork{ts: ts}
	x := w.fromRadix(a.CoeffWords())
	if w.failed {
		return nil
	}
	return x
}

// longPieceRadix is the number of words in the radix 10**19 that is one
// piece.
const longPieceRadix = 1 << 11

// fromRadix returns the number whose words in the radix 10**19 are x, the
// least significant first.
func (w *longWork) fromRadix(x []uint64) *big.Int {
	if len(x) <= longPieceRadix {
		return mpdec.WordsBig(x)
	}
	// The powers of the radix without their factors of 2, which are a shift:
	// that is a third less to multiply.
	const twos = 19 * longPieceRadix // in the first one: the radix is 10**19
	p := new(big.Int).Exp(big.NewInt(5), big.NewInt(twos), nil)
	ps := []*big.Int{p}
	for words := longPieceRadix; !w.failed && 2*words < len(x); words *= 2 {
		p = w.mul(p, p)
		ps = append(ps, p)
	}
	var read func(x []uint64, i int) *big.Int
	read = func(x []uint64, i int) *big.Int {
		if i < 0 {
			if !w.check() {
				return new(big.Int)
			}
			return mpdec.WordsBig(x)
		}
		low := longPieceRadix << i
		if len(x) <= low {
			return read(x, i-1)
		}
		z := w.mul(read(x[low:], i-1), ps[i])
		z.Lsh(z, twos<<i)
		return z.Add(z, read(x[:low], i-1))
	}
	return read(x, len(ps)-1)
}
