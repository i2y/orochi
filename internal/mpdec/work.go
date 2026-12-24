// The interruption of long operations.
//
// orochi: libmpdec runs an operation to its end. Here a caller that has to
// stop one, for a signal or a time limit, runs it with a Work (Interruptible),
// which the loops over the words of the coefficients ask for the size of
// their next piece. It calls the caller's check about once in a millisecond.

package mpdec

const (
	// workPiece is the work between two checks, in units of about a
	// nanosecond.
	workPiece = 1 << 20

	// loopPiece is the most steps of a loop over words that is one piece.
	loopPiece = 1 << 14

	// bytePiece is the most steps of a loop over digits that is one piece.
	bytePiece = 1 << 17
)

// The work of the loops for each word, in the units of workPiece: more than
// it takes on a fast machine.
const (
	copyCost      = 2  // a word of a new number that is copied
	addCost       = 2  // an addition or subtraction with carry
	mulCost       = 2  // a product of two words, added to a column
	divCost       = 12 // a product that is divided by the radix
	digitsCost    = 40 // the conversion of a word from or to its digits
	butterflyCost = 8  // a step of a transform
	crtCost       = 50 // the three residues of a word put together
	byteCost      = 2  // a digit
	groupCost     = 10 // a group of digits and its separator
	fillCost      = 4  // a fill character
	loopCost      = 50 // a round of a loop over operations
)

// Work is an operation that a check can stop. The nil Work, that of all short
// operations, never stops.
type Work struct {
	check func() bool
	left  int // the work until the next check
	// stopped is set when the check has ended the operation.
	stopped bool
}

// workStopped is the panic that unwinds an operation. Interruptible recovers
// it.
type workStopped struct{}

// Interruptible calls f with a Work whose check is check, and reports whether
// f returned. When check returns false, f ends where it is, and its results
// mean nothing. Nothing that f calls may hold a lock while it uses the Work,
// as check may wait for other goroutines.
func Interruptible(check func() bool, f func(wk *Work)) (ok bool) {
	wk := &Work{check: check, left: workPiece}
	defer func() {
		if wk.stopped {
			recover()
		}
	}()
	f(wk)
	return true
}

// did counts n units of work, and checks when it is time.
func (wk *Work) did(n int) {
	if wk != nil {
		if wk.left -= n; wk.left <= 0 {
			wk.look()
		}
	}
}

func (wk *Work) look() {
	wk.left = workPiece
	if !wk.check() {
		wk.stopped = true
		panic(workStopped{})
	}
}

// next returns the end of the piece that starts at step i of a loop of n
// steps, of which each is cost units of work.
func (wk *Work) next(i, n, cost int) int {
	if wk == nil {
		return n
	}
	return wk.piece(i, n, loopPiece, cost)
}

// nextBytes is next for a loop over digits.
func (wk *Work) nextBytes(i, n int) int {
	if wk == nil {
		return n
	}
	return wk.piece(i, n, bytePiece, byteCost)
}

func (wk *Work) piece(i, n, size, cost int) int {
	n = min(n, i+size)
	wk.did((n - i) * cost)
	return n
}

// The sizes, in digits, from which an operation may take longer than about a
// millisecond and is worth a Work.
const (
	longLinear  = 1 << 19 // operations whose time grows with the digits
	longSqrt    = 1 << 12
	longExp     = 1 << 9
	longProduct = 1 << 19 // the products of two words in a product or quotient
)

// far reports whether an exponent is so far from another one that a
// coefficient that is moved between them becomes long.
func far(x, y int64) bool { return uint64(x-y+longLinear) > 2*longLinear }

// longProductOf reports whether m by n digits are many products of words.
func longProductOf(m, n int64) bool {
	m, n = min(m, maxCoefficientDigits)/rdigits+1, min(n, maxCoefficientDigits)/rdigits+1
	return m*n >= longProduct
}

// pads reports whether a result with few digits may get as many as the
// precision, which is large.
func (ctx *Context) pads() bool {
	return ctx.Prec >= longLinear && (ctx.Clamp != 0 || ctx.Emax < MPD_MAX_EMAX/2)
}

// The functions whose names start with Long report whether an operation may
// take longer than about a millisecond, so that the caller runs it with
// Interruptible. An operation that they are wrong about is still right.

// LongString is for the conversion of s to a number.
func LongString(s string) bool { return len(s) >= longLinear }

// LongText is for the conversion of a to its digits.
func LongText(a *Mpd) bool { return a.Digits >= longLinear }

// LongCompare is for the comparisons of a and b.
func LongCompare(a, b *Mpd) bool { return a.Digits|b.Digits >= longLinear }

// LongFormat is for the text of a in the format of spec.
func LongFormat(a *Mpd, spec *Spec) bool {
	return a.Digits|spec.MinWidth >= longLinear || spec.Prec >= longLinear || far(a.Exp, 0)
}

// LongUnary is for the operations that pass over the digits of a once or a
// few times.
func LongUnary(a *Mpd, ctx *Context) bool {
	return a.Digits|ctx.Prec >= longLinear && longUnary(a, ctx)
}

func longUnary(a *Mpd, ctx *Context) bool { return a.Digits >= longLinear || ctx.pads() }

// LongPadded is LongUnary for the operations whose result can have as many
// digits as the precision.
func LongPadded(a *Mpd, ctx *Context) bool { return a.Digits|ctx.Prec >= longLinear }

// LongAdd is for sums, differences and the other operations that pass over
// the digits of a and b once or a few times, after they have moved them to
// one exponent.
func LongAdd(a, b *Mpd, ctx *Context) bool {
	return a.Digits|b.Digits|ctx.Prec >= longLinear && longAdd(a, b, ctx) || far(a.Exp, b.Exp)
}

func longAdd(a, b *Mpd, ctx *Context) bool { return a.Digits|b.Digits >= longLinear || ctx.pads() }

// LongPadded2 is LongAdd for the operations whose result can have as many
// digits as the precision.
func LongPadded2(a, b *Mpd, ctx *Context) bool {
	return a.Digits|b.Digits|ctx.Prec >= longLinear || far(a.Exp, b.Exp)
}

// LongMul is for products.
func LongMul(a, b *Mpd, ctx *Context) bool {
	const short = 1 << 13 // two such numbers have fewer products than longProduct
	return a.Digits|b.Digits|ctx.Prec >= short && longMul(a, b, ctx)
}

func longMul(a, b *Mpd, ctx *Context) bool {
	return a.Digits|b.Digits >= longLinear || longProductOf(a.Digits, b.Digits) || ctx.pads()
}

// LongFma is for a product with a sum.
func LongFma(a, b, c *Mpd, ctx *Context) bool {
	return LongMul(a, b, ctx) || c.Digits >= longLinear || far(a.Exp+b.Exp, c.Exp)
}

// LongDiv is for quotients.
func LongDiv(a, b *Mpd, ctx *Context) bool {
	const short = 1 << 12
	return a.Digits|b.Digits|ctx.Prec >= short && longDiv(a, b, ctx)
}

func longDiv(a, b *Mpd, ctx *Context) bool {
	prec := ctx.Prec
	if b.Digits-a.Digits+prec >= maxCoefficientDigits {
		prec = min(prec, a.Digits+4*b.Digits) // Qdiv does it again
	}
	return a.Digits|b.Digits|prec >= longLinear || ctx.pads() ||
		longProductOf(prec, max(b.Digits, a.Digits-prec))
}

// LongDivmod is for quotients that are ints, and for remainders.
func LongDivmod(a, b *Mpd, ctx *Context) bool {
	const short = 1 << 12
	return a.Digits|b.Digits|ctx.Prec >= short && longDivmod(a, b, ctx) || far(a.Exp, b.Exp)
}

func longDivmod(a, b *Mpd, ctx *Context) bool {
	quotient := a.adjexp() - b.adjexp()
	if quotient < 0 || quotient > ctx.Prec {
		quotient = 0
	}
	return LongAdd(a, b, ctx) || longProductOf(quotient, b.Digits+max(0, b.Exp-a.Exp))
}

// LongSqrt is for square roots.
func LongSqrt(a *Mpd, ctx *Context) bool { return a.Digits|ctx.Prec >= longSqrt }

// LongExp is for exponential functions and logarithms.
func LongExp(a *Mpd, ctx *Context) bool { return a.Digits|ctx.Prec >= longExp }

// LongPow is for powers.
func LongPow(a, b *Mpd, ctx *Context) bool { return a.Digits|b.Digits|ctx.Prec >= longExp }

// LongPowmod is for powers with a modulus.
func LongPowmod(a, b, mod *Mpd, ctx *Context) bool {
	return a.Digits|b.Digits|mod.Digits >= longExp || b.Exp >= longExp || far(a.Exp, 0) || far(mod.Exp, 0) || ctx.pads()
}
