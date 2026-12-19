package ref

import (
	"math"
	"math/big"
	"math/bits"
)

// Pow returns x**y rounded correctly, with the special cases of C99 Annex F
// (F.10.4.4) and of IEEE 754-2019 (9.2.1), as CORE-MATH's pow.c defines them:
//
//   - pow(x, +-0) is 1 for any x, even a quiet NaN, and pow(+1, y) is 1 for
//     any y, even a quiet NaN; a signaling NaN gives a NaN (pow.c returns
//     x + y, which raises invalid, so pow(sNaN, 0) and pow(1, sNaN) are NaNs).
//   - pow(-1, +-inf) is 1; pow(x, -inf) is +inf for |x| < 1 (x = +-0
//     included, with no divide-by-zero) and +0 for |x| > 1; pow(x, +inf) is +0
//     for |x| < 1 and +inf for |x| > 1.
//   - pow(+-0, y) is +-inf for an odd integer y < 0, +inf for any other y < 0
//     (both raise divide-by-zero), +-0 for an odd integer y > 0, and +0 for
//     any other y > 0.
//   - pow(-inf, y) is -0 for an odd integer y < 0, +0 for any other y < 0, -inf
//     for an odd integer y > 0 and +inf for any other y > 0; pow(+inf, y) is +0
//     for y < 0 and +inf for y > 0.
//   - pow(x, y) is a NaN (and raises invalid) for a finite x < 0 and a finite
//     y that is not an integer.
//
// Otherwise the result is (-1)^y |x|^y, the sign negative only for x < 0 and
// an odd integer y, and |x|^y = exp(y log|x|) (powPos).
func Pow(x, y float64) float64 {
	switch {
	case math.IsNaN(x):
		if y == 0 && !isSignaling(x) {
			return 1
		}
		return math.NaN()
	case math.IsNaN(y):
		if x == 1 && !isSignaling(y) {
			return 1
		}
		return math.NaN()
	case y == 0, x == 1:
		return 1
	case math.IsInf(y, 0):
		ax := math.Abs(x)
		switch {
		case ax == 1:
			return 1
		case (ax < 1) == (y > 0): // |x| < 1 and y = +inf, or |x| > 1 and y = -inf
			return 0
		}
		return math.Inf(1)
	}
	// y is finite and not 0.
	odd := isOddInt(y)
	switch {
	case math.IsInf(x, 1):
		if y < 0 {
			return 0
		}
		return x
	case math.IsInf(x, -1):
		r := math.Inf(1)
		if y < 0 {
			r = 0
		}
		if odd {
			r = -r
		}
		return r
	case x == 0:
		if y < 0 {
			if odd {
				return math.Copysign(math.Inf(1), x)
			}
			return math.Inf(1)
		}
		if odd {
			return x
		}
		return 0
	case x < 0 && !isInt(y):
		return math.NaN()
	}
	// Rounding to nearest is symmetric: the result for x < 0 is that for |x|
	// with the sign of (-1)^y.
	r := powPos(math.Abs(x), y)
	if x < 0 && odd {
		r = -r
	}
	return r
}

// PowBig returns x**y for a finite x != 0, x > 0 or y an integer, and a finite
// y, to prec bits, or exactly with exact true when the value is a float64 or
// a midpoint between two (powExact), for the tests that need the value, such
// as those of the flags. |y log2|x|| must be below 1100.
func PowBig(x, y float64, prec uint) (v *big.Float, exact bool) {
	v, exact = powApprox(math.Abs(x), y, prec)
	if x < 0 && isOddInt(y) {
		v.Neg(v)
	}
	return v, exact
}

// isSignaling reports whether the NaN x is a signaling NaN: its quiet bit, the
// most significant bit of the significand, is 0.
func isSignaling(x float64) bool { return math.Float64bits(x)&(1<<51) == 0 }

// isInt reports whether the finite x is an integer.
func isInt(x float64) bool { return x == math.Trunc(x) }

// isOddInt reports whether the finite x is an odd integer: every float64 of
// magnitude 2^53 or more is an even integer.
func isOddInt(x float64) bool {
	return isInt(x) && math.Abs(x) < 1<<53 && int64(x)%2 != 0
}

// powPos returns x**y rounded correctly for a finite x > 0, x != 1, and a
// finite y != 0.
//
// The results past the range of float64 are those of the estimate
// t = y log(x) / log(2) in float64 (powLog2): math.Log has a relative error
// below 1 ulp also near x = 1 (where math.Log2, which adds the exponent to
// the logarithm of the fraction, cancels), so that with the product and the
// division the relative error is below 2^-50, an error below 2^-39 for
// |t| < 1100, and for a larger |t| the true value is larger than 1077 too. For t > 1025 the value
// x^y = 2^t exceeds 2^1024 and rounds to +inf; for t < -1077 it is below
// 2^-1076, less than half the smallest subnormal 2^-1074, and rounds to 0.
// In between, |y log(x)| < 1077 log(2) < 747, which expBigF accepts.
func powPos(x, y float64) float64 {
	t := PowLog2(x, y)
	switch {
	case t > 1025:
		return math.Inf(1)
	case t < -1077:
		return 0
	}
	return round(func(prec uint) (*big.Float, bool) { return powApprox(x, y, prec) })
}

// PowLog2 returns y log2(x) for a finite x > 0, with a relative error below
// 2^-50 (powPos).
func PowLog2(x, y float64) float64 { return y * math.Log(x) / math.Ln2 }

// powApprox returns x^y for a finite x > 0 and a finite y, with
// |y log2(x)| < 1100: exactly when the value has at most 54 significant bits
// (powExact), else to prec bits.
//
// The error: L = log(x) (1 + d1) with |d1| <= 2^-(prec+32) (logBig, whose
// error is relative also near x = 1), and p = y L (1 + d2) with
// |d2| <= 2^-(prec+96), so that p = y log(x) + d with
// |d| <= |y log(x)| 2^-(prec+31.9) < 2^(9.6-prec-31.9) < 2^-(prec+22) as
// |y log(x)| < 1100 log(2) < 2^9.6. Thus exp(p) = x^y e^d, a relative error
// below 2^-(prec+21.9), and expBigF adds its own, below 2^-(prec+2): the total
// is below 2^-(prec+1), so that |v - x^y| <= |v| 2^-prec.
func powApprox(x, y float64, prec uint) (*big.Float, bool) {
	wp := prec + 32
	xb := new(big.Float).SetFloat64(x)
	yb := new(big.Float).SetFloat64(y)
	var v *big.Float
	if x == 1 {
		v = newFloat(prec, 1)
	} else {
		l := logBig(xb, wp)
		p := new(big.Float).SetPrec(wp+64).Mul(l, yb)
		v = expBigF(p, prec+2)
	}
	if z, ok := powExact(x, y, v); ok {
		return z, true
	}
	return v, false
}

// oddPart returns m odd and e with |x| = m 2^e, for a finite x != 0.
func oddPart(x float64) (m uint64, e int) {
	fr, ex := math.Frexp(math.Abs(x)) // |x| = fr 2^ex, 1/2 <= fr < 1
	m = uint64(math.Ldexp(fr, 53))    // exact: fr has at most 53 bits
	e = ex - 53
	tz := bits.TrailingZeros64(m)
	return m >> tz, e + tz
}

// powExact returns z = x^y exactly, with ok true, when z has at most 54
// significant bits, which is the case of every result that is a float64 (the
// subnormals included) or a midpoint between two (odd multiples of 2^-1075
// below 2^-1022, and 54-bit values above, up to the midpoint
// 2^1024 - 2^970 between the largest float64 and 2^1024). Any other z rounds
// correctly from an approximation close enough, so Ziv's strategy stops. v is
// an approximation of z, for x > 0, |y log2(x)| < 1100, with
// |v - z| <= |v| 2^-128 or better.
//
// Write x = m 2^e with m odd, and |y| = n 2^f with n odd (f >= 0 when y is an
// integer, and f = -k < 0 otherwise). A z with at most 54 bits is a dyadic
// rational: z = M 2^E with M odd and M < 2^54.
//
// m = 1, x = 2^e: z = 2^(e y). If e y is an integer, z is a power of 2, exact.
// If it is not, e y = p/q in lowest terms with q > 1, and 2^(p/q) is
// irrational (a rational power 2^(p/q) = a/b gives 2^p b^q = a^q, where the
// exponents of 2 on both sides, p + q v2(b) and q v2(a), differ modulo q).
//
// m >= 3 and y an integer:
//   - y > 0: z = m^y 2^(e y) with m^y odd, so z has exactly as many significant
//     bits as m^y, at least y log2(3) > 54 for y >= 35; for y <= 34, m^y is
//     computed exactly and its size decides.
//   - y < 0: z = 1 / (m^|y| 2^(e |y|)), whose denominator has the odd factor
//     m^|y| > 1: z is not dyadic.
//
// m >= 3 and y = +-n/2^k not an integer (k >= 1): if z = M 2^E, then
// z^(2^k) = x^(+-n) exactly.
//   - y < 0: x^(-n) = 1 / (m^n 2^(e n)) is not dyadic, but z^(2^k) is: no case.
//   - y > 0: M^(2^k) 2^(E 2^k) = m^n 2^(e n), so M^(2^k) = m^n, and for each
//     prime p, 2^k v_p(M) = n v_p(m) with n odd: 2^k divides every v_p(m), and
//     m = r^(2^k) with r >= 3 an odd integer. As m < 2^53, 3^(2^k) < 2^53 gives
//     2^k < 33.5, k <= 5. And M = r^n >= 3^n with M < 2^54 gives n <= 34. For
//     k <= 5 and n <= 34, the candidate is v rounded to 54 bits: if z has 54
//     bits or fewer, it is z, as |v - z| <= 2^-127 |z| is far below half the
//     spacing of the 54-bit numbers near z (2^-55 |z| or more). The candidate
//     c is raised to the power 2^k exactly (at most 54 * 32 bits) and compared
//     with x^n (at most 53 * 34 bits): they are equal if and only if c = z, as
//     the positive 2^k-th root is unique.
//
// The C's exact_pow and is_exact rest on the same set of cases (y an integer
// with 2 <= y <= 34, or y = n 2^F with -5 <= F < 0 and n <= 34, after [4] of
// pow.c), but this code is written from the argument above.
func powExact(x, y float64, v *big.Float) (*big.Float, bool) {
	m, e := oddPart(x)
	if m == 1 {
		ey := new(big.Rat).SetFloat64(y)
		ey.Mul(ey, new(big.Rat).SetInt64(int64(e)))
		if !ey.IsInt() {
			return nil, false
		}
		// |e y| < 1100 from the range of the callers.
		return new(big.Float).SetMantExp(big.NewFloat(1), int(ey.Num().Int64())), true
	}
	n, f := oddPart(y)
	if f >= 0 { // y is an integer
		if y < 0 || y > 34 {
			return nil, false
		}
		N := int64(y)
		mN := new(big.Int).Exp(new(big.Int).SetUint64(m), big.NewInt(N), nil)
		if mN.BitLen() > 54 {
			return nil, false
		}
		return new(big.Float).SetMantExp(new(big.Float).SetInt(mN), e*int(N)), true
	}
	k := -f
	if y < 0 || k > 5 || n > 34 {
		return nil, false
	}
	// The candidate c = mc 2^ec, with mc odd.
	c := new(big.Float).SetPrec(54).Set(v)
	mant := new(big.Float)
	ec := c.MantExp(mant) - 54 // c = mant 2^(ec+54), 1/2 <= mant < 1
	mc, _ := mant.SetMantExp(mant, 54).Int(nil)
	tz := mc.TrailingZeroBits()
	mc.Rsh(mc, tz)
	ec += int(tz)
	// c^(2^k) = mc^(2^k) 2^(ec 2^k) and x^n = m^n 2^(e n), with mc and m odd.
	if ec<<k != e*int(n) {
		return nil, false
	}
	lhs := new(big.Int).Exp(mc, big.NewInt(1<<k), nil)
	rhs := new(big.Int).Exp(new(big.Int).SetUint64(m), big.NewInt(int64(n)), nil)
	if lhs.Cmp(rhs) != 0 {
		return nil, false
	}
	return new(big.Float).SetMantExp(new(big.Float).SetInt(mc), ec), true
}
