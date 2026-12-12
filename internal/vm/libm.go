// The functions of the C library's libm that float, complex and the math
// modules call (moved here from floatobject.go, where they were written).

package vm

import (
	"math"
	"math/big"
	"math/bits"
	"sync"
)

// orochi: CPython's results are those of the platform's libm, which Go
// does not have, and whose results Go's math package does not reproduce
// (measured against macOS's libm on random arguments, math.Pow differs in
// 86% of the results, by up to 35 ulps, math.Cos near multiples of pi/2 by
// many ulps). These functions return what macOS's libm returns for special
// values (NaN payloads and signs included), and otherwise round correctly
// (ties to even) through double-double arithmetic and, for the arguments of
// sin and cos, an exact reduction modulo pi/2 with math/big: macOS's and
// glibc's pow, exp, log, sin, cos and atan2 round correctly for all but a
// small fraction of arguments. On random arguments, macOS's results differ
// from the correctly rounded ones, by 1 ulp, for 2.4% of sin and cos, 0.35%
// of atan2, 0.14% of exp, 0.1% of pow (exact ties included: its 9.0**17
// rounds the halfway 9**17 up) and 0.005% of log; CPython's macOS build
// also computes the cos and sin of _Py_c_pow with one __sincos_stret call,
// which differs from them in 0.17% of arguments. libm_hypot is macOS's
// algorithm, and its results are macOS's.

// Py_NAN is Include/pymath.h's NaN, (double)NAN: the quiet NaN with no
// payload and the sign bit clear. orochi: Go's math.NaN() has a payload.
var Py_NAN = math.Float64frombits(0x7ff8000000000000)

// libm_fmod is fmod(x, y), exact as fmod is.
func libm_fmod(x, y float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case math.IsNaN(y):
		return y
	case math.IsInf(x, 0) || y == 0:
		return Py_NAN
	}
	return math.Mod(x, y)
}

// libm_hypot is hypot(x, y): sqrt(x*x + y*y) without undue overflow or
// underflow. orochi: macOS's algorithm, sqrt(fma(b, b, a*a)) with a and b
// the larger and the smaller of |x| and |y|, which matched macOS's libm on
// all of 200000 random arguments (Go's math.Hypot differs on 38% of them;
// glibc's hypot is correctly rounded, which differs on 16%). Arguments
// whose squares would overflow or underflow are scaled by a power of two,
// which only changes results that are subnormal.
func libm_hypot(x, y float64) float64 {
	if math.IsInf(x, 0) || math.IsInf(y, 0) {
		return math.Inf(1)
	}
	if math.IsNaN(x) {
		return math.Abs(x)
	}
	if math.IsNaN(y) {
		return math.Abs(y)
	}
	a, b := math.Abs(x), math.Abs(y)
	if a < b {
		a, b = b, a
	}
	if a == 0 {
		return 0
	}
	scale := 1.0
	if a > 0x1p500 {
		a *= 0x1p-600
		b *= 0x1p-600
		scale = 0x1p600
	} else if a < 0x1p-500 {
		a *= 0x1p600
		b *= 0x1p600
		scale = 0x1p-600
	}
	return scale * math.Sqrt(math.FMA(b, b, float64(a*a)))
}

// libm_atan2 is atan2(y, x), correctly rounded.
func libm_atan2(y, x float64) float64 {
	switch {
	case math.IsNaN(y):
		return y
	case math.IsNaN(x):
		return x
	case y == 0 || x == 0 || math.IsInf(y, 0) || math.IsInf(x, 0):
		// math.Atan2's results for these are C99's (Annex F.9.1.4).
		return math.Atan2(y, x)
	}
	ay, ax := math.Abs(y), math.Abs(x)
	var a libm_dd
	if ay <= ax {
		a = libm_dd_atan(libm_dd{ay, 0}.div(libm_dd{ax, 0}))
	} else {
		a = libm_pio2.add(libm_dd_atan(libm_dd{ax, 0}.div(libm_dd{ay, 0})).neg())
	}
	if x < 0 {
		a = libm_pi.add(a.neg())
	}
	return math.Copysign(a.hi+a.lo, y)
}

// libm_cos is cos(x), correctly rounded.
func libm_cos(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(math.Abs(x))
	}
	if math.IsInf(x, 0) {
		return Py_NAN
	}
	k, r := libm_reduce_pio2(math.Abs(x))
	var v libm_dd
	switch k {
	case 0:
		v = libm_dd_cos_quick(r)
	case 1:
		v = libm_dd_sin_quick(r).neg()
	case 2:
		v = libm_dd_cos_quick(r).neg()
	case 3:
		v = libm_dd_sin_quick(r)
	}
	if libm_dd_round_certain(v) {
		return v.hi + v.lo
	}
	switch k {
	case 0:
		v = libm_dd_cos(r)
	case 1:
		v = libm_dd_sin(r).neg()
	case 2:
		v = libm_dd_cos(r).neg()
	case 3:
		v = libm_dd_sin(r)
	}
	return v.hi + v.lo
}

// libm_sin is sin(x), correctly rounded.
func libm_sin(x float64) float64 {
	if math.IsInf(x, 0) {
		return Py_NAN
	}
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	if x == 0 {
		return x
	}
	k, r := libm_reduce_pio2(math.Abs(x))
	var v libm_dd
	switch k {
	case 0:
		v = libm_dd_sin_quick(r)
	case 1:
		v = libm_dd_cos_quick(r)
	case 2:
		v = libm_dd_sin_quick(r).neg()
	case 3:
		v = libm_dd_cos_quick(r).neg()
	}
	if libm_dd_round_certain(v) {
		return math.Copysign(1, x) * (v.hi + v.lo)
	}
	switch k {
	case 0:
		v = libm_dd_sin(r)
	case 1:
		v = libm_dd_cos(r)
	case 2:
		v = libm_dd_sin(r).neg()
	case 3:
		v = libm_dd_cos(r).neg()
	}
	return math.Copysign(1, x) * (v.hi + v.lo)
}

// libm_exp is exp(x), correctly rounded.
func libm_exp(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case x > 710:
		return math.Inf(1)
	case x < -746:
		return 0
	}
	return libm_dd_exp_round(libm_dd{x, 0})
}

// libm_log is log(x), correctly rounded.
func libm_log(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case x < 0:
		return Py_NAN
	case x == 0:
		return math.Inf(-1)
	case math.IsInf(x, 1):
		return x
	}
	l := libm_dd_log(x)
	return l.hi + l.lo
}

// libm_pow is pow(x, y), correctly rounded, with C99's special cases.
func libm_pow(x, y float64) float64 {
	switch {
	case y == 0 || x == 1:
		return 1
	case math.IsNaN(y):
		return y
	case math.IsNaN(x):
		return x
	case x == 0 || math.IsInf(x, 0) || math.IsInf(y, 0):
		// math.Pow's results for these are C99's (Annex F.9.4.4).
		return math.Pow(x, y)
	case x < 0:
		if y != math.Trunc(y) {
			// domain error
			return Py_NAN
		}
		r := libm_pow_positive(-x, y)
		if math.Abs(y) < 0x1p53 && math.Mod(y, 2) != 0 {
			r = -r
		}
		return r
	}
	return libm_pow_positive(x, y)
}

// libm_pow_half is x**(n/2) as a double-double, computed algebraically
// rather than through log and exp. n is -3, -1, 1 or 3. The caller handles
// inputs near overflow or underflow of the result, where the final rounding
// needs the scaling logic of the general path.
func libm_pow_half(x float64, n int) libm_dd {
	s := libm_dd{x, 0}.sqrt()
	switch n {
	case -3:
		return libm_dd{1, 0}.div(s.mulf(x))
	case -1:
		return libm_dd{1, 0}.div(s)
	case 1:
		return s
	case 3:
		return s.mulf(x)
	}
	panic("orochi: bad half-integer power")
}

// libm_pow_half_round is x**(n/2) rounded once for results comfortably in
// the normal range.
func libm_pow_half_round(x float64, n int) float64 {
	z := libm_pow_half(x, n)
	return z.hi + z.lo
}

// libm_pow_positive is pow(x, y) for a finite x > 0 other than 1 and a
// finite nonzero y.
func libm_pow_positive(x, y float64) float64 {
	switch y {
	case 1:
		return x
	case 2:
		return x * x
	case 0.5:
		return math.Sqrt(x)
	case 1.5:
		if x >= 0x1p-600 && x <= 0x1p600 {
			return libm_pow_half_round(x, 3)
		}
	case -0.5:
		if x >= 0x1p-1022 {
			return libm_pow_half_round(x, -1)
		}
	case -1.5:
		if x >= 0x1p-600 && x <= 0x1p600 {
			return libm_pow_half_round(x, -3)
		}
	case -1:
		return 1 / x
	}
	l := libm_dd_log(x)
	// y*log(x) > 710 overflows and < -746 underflows (also when the
	// product is infinite, where the double-double one would be a NaN).
	if p := y * l.hi; p > 710 {
		return math.Inf(1)
	} else if p < -746 {
		return 0
	}
	th, tl := libm_two_prod(y, l.hi)
	tl += y * l.lo
	th, tl = libm_fast_two_sum(th, tl)
	r, tie := libm_dd_exp(libm_dd{th, tl})
	if tie && y > 0 && y == math.Trunc(y) && y <= 64 {
		// The result may be a midpoint between two doubles, which only an
		// exact power can decide.
		if e, ok := libm_pow_exact(x, int(y)); ok {
			return e
		}
	}
	return r
}

// libm_pow_exact is x**n rounded correctly for an x > 0 whose odd
// significand's n-th power has at most 128 bits; false otherwise.
func libm_pow_exact(x float64, n int) (float64, bool) {
	m, e := math.Frexp(x)
	mi := uint64(m * 0x1p53)
	e -= 53
	tz := bits.TrailingZeros64(mi)
	mi >>= tz
	e += tz
	if bits.Len64(mi)*n > 128 {
		return 0, false
	}
	z := new(big.Int).Exp(new(big.Int).SetUint64(mi), big.NewInt(int64(n)), nil)
	f := new(big.Float).SetInt(z)
	f.SetMantExp(f, e*n)
	r, _ := f.Float64()
	return r, true
}

// libm_dd is a double-double number hi + lo with |lo| <= ulp(hi)/2.
type libm_dd struct{ hi, lo float64 }

// libm_two_sum returns a + b and its rounding error.
func libm_two_sum(a, b float64) (s, e float64) {
	s = a + b
	bb := s - a
	e = (a - (s - bb)) + (b - bb)
	return s, e
}

// libm_fast_two_sum returns a + b and its rounding error, for |a| >= |b|.
func libm_fast_two_sum(a, b float64) (s, e float64) {
	s = a + b
	e = b - (s - a)
	return s, e
}

// libm_two_prod returns a * b and its rounding error. The conversion keeps
// Go from fusing the rounded product into a later addition.
func libm_two_prod(a, b float64) (p, e float64) {
	p = float64(a * b)
	e = math.FMA(a, b, -p)
	return p, e
}

func (a libm_dd) add(b libm_dd) libm_dd {
	s, e := libm_two_sum(a.hi, b.hi)
	t, f := libm_two_sum(a.lo, b.lo)
	e += t
	s, e = libm_fast_two_sum(s, e)
	e += f
	s, e = libm_fast_two_sum(s, e)
	return libm_dd{s, e}
}

func (a libm_dd) neg() libm_dd { return libm_dd{-a.hi, -a.lo} }

func (a libm_dd) mul(b libm_dd) libm_dd {
	p, e := libm_two_prod(a.hi, b.hi)
	e += a.hi*b.lo + a.lo*b.hi
	p, e = libm_fast_two_sum(p, e)
	return libm_dd{p, e}
}

func (a libm_dd) mulf(b float64) libm_dd {
	p, e := libm_two_prod(a.hi, b)
	e += a.lo * b
	p, e = libm_fast_two_sum(p, e)
	return libm_dd{p, e}
}

func (a libm_dd) div(b libm_dd) libm_dd {
	q1 := a.hi / b.hi
	r := a.add(b.mulf(-q1))
	q2 := r.hi / b.hi
	r = r.add(b.mulf(-q2))
	q3 := r.hi / b.hi
	q1, q2 = libm_fast_two_sum(q1, q2)
	return libm_dd{q1, q2}.add(libm_dd{q3, 0})
}

// libm_ln2 is log(2).
var libm_ln2 = libm_dd{0x1.62e42fefa39efp-1, 0x1.abc9e3b39803fp-56}

// libm_pi and libm_pio2 are pi and pi/2.
var (
	libm_pi   = libm_dd{0x1.921fb54442d18p+1, 0x1.1a62633145c07p-53}
	libm_pio2 = libm_dd{0x1.921fb54442d18p+0, 0x1.1a62633145c07p-54}
)

// libm_log_coeffs are 1/3, 1/5, ..., 1/45: atanh(s)/s = 1 + s**2/3 + ...
// libm_exp_coeffs are 1/2!, 1/3!, ..., 1/31!.
var (
	libm_log_coeffs [22]libm_dd
	libm_exp_coeffs [30]libm_dd
)

func init() {
	for i := range libm_log_coeffs {
		libm_log_coeffs[i] = libm_dd{1, 0}.div(libm_dd{float64(2*i + 3), 0})
	}
	f := libm_dd{1, 0}
	for i := range libm_exp_coeffs {
		f = f.div(libm_dd{float64(i + 2), 0})
		libm_exp_coeffs[i] = f
	}
}

// libm_dd_log returns log(x) for a finite x > 0, within about 2**-104
// relatively.
func libm_dd_log(x float64) libm_dd {
	// x = m * 2**k with sqrt(1/2) <= m < sqrt(2)
	m, k := math.Frexp(x)
	if m < math.Sqrt2/2 {
		m *= 2
		k--
	}
	// log(m) = 2 * atanh(s) with s = (m - 1) / (m + 1)
	dh, dl := libm_two_sum(m, 1)
	s := libm_dd{m - 1, 0}.div(libm_dd{dh, dl})
	t := s.mul(s)
	p := libm_log_coeffs[len(libm_log_coeffs)-1]
	for i := len(libm_log_coeffs) - 2; i >= 0; i-- {
		p = p.mul(t).add(libm_log_coeffs[i])
	}
	p = p.mul(t).add(libm_dd{1, 0})
	r := s.mul(p)
	r = libm_dd{2 * r.hi, 2 * r.lo}
	if k != 0 {
		kh, kl := libm_two_prod(float64(k), libm_ln2.hi)
		r = r.add(libm_dd{kh, kl}).add(libm_dd{float64(k) * libm_ln2.lo, 0})
	}
	return r
}

// libm_dd_exp returns exp(t) rounded correctly, for -746 <= t.hi <= 710,
// and whether the double-double approximation of it was too close to a
// midpoint between two doubles to round surely.
func libm_dd_exp(t libm_dd) (float64, bool) {
	// t = k*log(2) + r with |r| <= log(2)/2
	k := math.Round(t.hi / libm_ln2.hi)
	ph, pl := libm_two_prod(k, libm_ln2.hi)
	qh, ql := libm_two_prod(k, libm_ln2.lo)
	r := t.add(libm_dd{-ph, -pl}).add(libm_dd{-qh, -ql})
	// exp(r) - 1 = (exp(r/256) - 1) squared 8 times as (1+e)**2 - 1 = 2e + e*e
	r = libm_dd{r.hi * 0x1p-8, r.lo * 0x1p-8}
	p := libm_exp_coeffs[10]
	for i := 9; i >= 0; i-- {
		p = p.mul(r).add(libm_exp_coeffs[i])
	}
	e := p.mul(r).add(libm_dd{1, 0}).mul(r)
	for i := 0; i < 8; i++ {
		e = libm_dd{2 * e.hi, 2 * e.lo}.add(e.mul(e))
	}
	f := libm_dd{1, 0}.add(e)
	ki := int(k)
	if ki < -1020 {
		// The result may be subnormal: round f * 2**k once.
		z := new(big.Float).SetPrec(256).SetFloat64(f.hi)
		z.Add(z, new(big.Float).SetFloat64(f.lo))
		z.SetMantExp(z, ki)
		v, _ := z.Float64()
		return v, false
	}
	h, l := libm_two_sum(f.hi, f.lo)
	half := math.Ldexp(1, math.Ilogb(h)-53) // half an ulp of h
	tie := math.Abs(math.Abs(l)-half) <= half*0x1p-20
	return math.Ldexp(h, ki), tie
}

// libm_dd_exp_round is exp(t) rounded correctly.
func libm_dd_exp_round(t libm_dd) float64 {
	v, _ := libm_dd_exp(t)
	return v
}

func (a libm_dd) sqrt() libm_dd {
	s := math.Sqrt(a.hi)
	p, e := libm_two_prod(s, s)
	d := a.add(libm_dd{-p, -e})
	h, l := libm_fast_two_sum(s, d.hi/(2*s))
	return libm_dd{h, l}
}

// libm_dd_atan returns atan(z) for 0 <= z <= 1.
func libm_dd_atan(z libm_dd) libm_dd {
	// atan(z) = 2*atan(z / (1 + sqrt(1 + z*z))), at most three times,
	// leaves z <= tan(pi/32); then atan(z) = z * (1 - z**2/3 + z**4/5 -
	// ...). A small z is not halved, which would lose bits of a subnormal.
	one := libm_dd{1, 0}
	scale := 1.0
	for z.hi > 0.1 {
		z = z.div(one.add(one.add(z.mul(z)).sqrt()))
		scale *= 2
	}
	t := z.mul(z)
	const n = 18
	p := libm_log_coeffs[n-1]
	if n%2 == 1 {
		p = p.neg()
	}
	for i := n - 2; i >= 0; i-- {
		c := libm_log_coeffs[i]
		if i%2 == 0 {
			c = c.neg()
		}
		p = p.mul(t).add(c)
	}
	r := z.mul(p.mul(t).add(one))
	return libm_dd{scale * r.hi, scale * r.lo}
}

// The trigonometric polynomials below deliberately use a lower-precision
// double-double Horner step than the full library operations. Their result
// is accurate to a small fraction of one double ulp; libm_dd_round_certain
// accepts it only when that uncertainty cannot change the final rounding,
// and the caller otherwise recomputes it with the full high-degree
// arithmetic below. The fast path is therefore only a shortcut to the same
// correctly rounded result, never a different approximation.

// libm_dd_add_quick is a double-double addition for operands whose low
// parts need no exact sum of their own. It keeps the error of the high
// addition exactly and carries the low parts into one renormalization.
func libm_dd_add_quick(a, b libm_dd) libm_dd {
	s, e := libm_two_sum(a.hi, b.hi)
	e += a.lo + b.lo
	s, e = libm_fast_two_sum(s, e)
	return libm_dd{s, e}
}

// libm_dd_mul_quick is a double-double multiplication whose cross products
// share one rounding. math.FMA both shortens the dependency chain and makes
// the omitted error smaller than the deliberately conservative acceptance
// bound of libm_dd_round_certain.
func libm_dd_mul_quick(a, b libm_dd) libm_dd {
	p, e := libm_two_prod(a.hi, b.hi)
	e = math.FMA(a.hi, b.lo, math.FMA(a.lo, b.hi, e))
	p, e = libm_fast_two_sum(p, e)
	return libm_dd{p, e}
}

// libm_sin_coef returns (-1)**n/(2n+1)!, for n >= 1. The n = 0 term is
// the final 1 of the factored sine series.
func libm_sin_coef(n int) libm_dd {
	c := libm_exp_coeffs[2*n-1]
	if n%2 == 1 {
		c = c.neg()
	}
	return c
}

// libm_cos_coef returns (-1)**n/(2n)!, for n >= 1. The n = 0 term is the
// final 1 of the cosine series.
func libm_cos_coef(n int) libm_dd {
	c := libm_exp_coeffs[2*n-2]
	if n%2 == 1 {
		c = c.neg()
	}
	return c
}

// libm_dd_sin_quick returns sin(r) for |r| <= pi/4 to a small fraction of
// an output ulp. Terms from 1/9! upwards are a small tail and are evaluated
// in one double; the error this adds is below the truncation error of
// stopping at 1/19!, itself below 2**-72 at pi/4.
func libm_dd_sin_quick(r libm_dd) libm_dd {
	t := libm_dd_mul_quick(r, r)
	pf := libm_sin_coef(9).hi
	for n := 8; n >= 4; n-- {
		pf = math.FMA(pf, t.hi, libm_sin_coef(n).hi)
	}
	p := libm_dd{pf, 0}
	for n := 3; n >= 1; n-- {
		p = libm_dd_add_quick(libm_dd_mul_quick(p, t), libm_sin_coef(n))
	}
	return libm_dd_mul_quick(r, libm_dd_add_quick(libm_dd_mul_quick(p, t), libm_dd{1, 0}))
}

// libm_dd_cos_quick returns cos(r) for |r| <= pi/4 to a small fraction of
// an output ulp. Its double-double terms run through 1/8! and its double
// tail through 1/20!.
func libm_dd_cos_quick(r libm_dd) libm_dd {
	t := libm_dd_mul_quick(r, r)
	pf := libm_cos_coef(10).hi
	for n := 9; n >= 5; n-- {
		pf = math.FMA(pf, t.hi, libm_cos_coef(n).hi)
	}
	p := libm_dd{pf, 0}
	for n := 4; n >= 1; n-- {
		p = libm_dd_add_quick(libm_dd_mul_quick(p, t), libm_cos_coef(n))
	}
	return libm_dd_add_quick(libm_dd_mul_quick(p, t), libm_dd{1, 0})
}

// libm_dd_sincos_quick evaluates the quick sine and cosine polynomials of
// the same reduced argument together. The sine runs through 1/21! here so
// that the two Horner chains have the same number of independent steps.
func libm_dd_sincos_quick(r libm_dd) (sin, cos libm_dd) {
	t := libm_dd_mul_quick(r, r)

	spf := libm_sin_coef(9).hi
	for n := 8; n >= 4; n-- {
		spf = math.FMA(spf, t.hi, libm_sin_coef(n).hi)
	}
	cpf := libm_cos_coef(10).hi
	for n := 9; n >= 5; n-- {
		cpf = math.FMA(cpf, t.hi, libm_cos_coef(n).hi)
	}

	sp := libm_dd{spf, 0}
	cp := libm_dd{cpf, 0}
	for n := 4; n >= 1; n-- {
		if n <= 3 {
			sp = libm_dd_add_quick(libm_dd_mul_quick(sp, t), libm_sin_coef(n))
		}
		cp = libm_dd_add_quick(libm_dd_mul_quick(cp, t), libm_cos_coef(n))
	}
	one := libm_dd{1, 0}
	sin = libm_dd_mul_quick(r, libm_dd_add_quick(libm_dd_mul_quick(sp, t), one))
	cos = libm_dd_add_quick(libm_dd_mul_quick(cp, t), one)
	return sin, cos
}

// libm_dd_round_certain reports whether rounding v.hi+v.lo cannot depend
// on the quick polynomial's remaining uncertainty. The quick result is
// within a few millionths of an output ulp of the full double-double
// result. Requiring the unrounded value to be at least 1/1000 ulp from
// either rounding boundary leaves a wide margin; rarer inputs fall back to
// the full arithmetic. Floating-point values near a boundary occur in only
// about one in five hundred ordinary arguments even with this conservative
// margin.
func libm_dd_round_certain(v libm_dd) bool {
	h := math.Abs(v.hi)
	if h == 0 || math.IsInf(h, 0) || math.IsNaN(h) || math.IsNaN(v.lo) {
		return false
	}
	up := math.Nextafter(h, math.Inf(1)) - h
	down := h - math.Nextafter(h, math.Inf(-1))
	if up <= 0 || down <= 0 || math.IsInf(up, 0) {
		return false
	}
	// ml is v.lo as a change of |v.hi|: the sign of the high part decides
	// whether a positive low part moves the unrounded value up or down in
	// magnitude.
	ml := math.Copysign(v.lo, v.hi)
	du := math.Abs(up/2-ml) / up
	dl := math.Abs(-down/2-ml) / down
	return min(du, dl) > 1e-3
}

// libm_dd_sincos returns sin(r) and cos(r) for |r| <= pi/4 or a little
// more. The two independent Horner chains advance together: they contain
// exactly as many double-double steps, and interleaving them lets the CPU
// overlap their latencies without changing either chain's arithmetic.
func libm_dd_sincos(r libm_dd) (sin, cos libm_dd) {
	t := r.mul(r)
	sp := libm_exp_coeffs[29].neg() // -1/31!
	cp := libm_exp_coeffs[28].neg() // -1/30!
	si, ci := 27, 26
	for si >= 1 {
		sc := libm_exp_coeffs[si] // 1/(si+2)!
		if (si+1)/2%2 == 1 {
			sc = sc.neg()
		}
		cc := libm_exp_coeffs[ci] // 1/(ci+2)!
		if ci/2%2 == 0 {
			cc = cc.neg()
		}
		sp = sp.mul(t).add(sc)
		cp = cp.mul(t).add(cc)
		si -= 2
		ci -= 2
	}
	one := libm_dd{1, 0}
	sin = r.mul(sp.mul(t).add(one))
	cos = cp.mul(t).add(one)
	return sin, cos
}

// libm_sincos returns sin(x) and cos(x), each rounded as libm_sin and
// libm_cos round it.
func libm_sincos(x float64) (float64, float64) {
	if math.IsNaN(x) {
		return libm_quiet(x), libm_quiet(math.Abs(x))
	}
	if math.IsInf(x, 0) {
		return Py_NAN, Py_NAN
	}
	k, r := libm_reduce_pio2(math.Abs(x))
	sv, cv := libm_dd_sincos_quick(r)
	if !libm_dd_round_certain(sv) || !libm_dd_round_certain(cv) {
		sv, cv = libm_dd_sincos(r)
	}
	sin, cos := sv.hi+sv.lo, cv.hi+cv.lo
	switch k {
	case 1:
		sin, cos = cos, -sin
	case 2:
		sin, cos = -sin, -cos
	case 3:
		sin, cos = -cos, sin
	}
	return math.Copysign(1, x) * sin, cos
}

// libm_dd_sin returns sin(r) for |r| <= pi/4 or a little more.
func libm_dd_sin(r libm_dd) libm_dd {
	// sin(r) = r * (1 - r**2/3! + r**4/5! - ...)
	t := r.mul(r)
	p := libm_exp_coeffs[29].neg() // -1/31!
	for i := 27; i >= 1; i -= 2 {
		c := libm_exp_coeffs[i] // 1/(i+2)!
		if (i+1)/2%2 == 1 {
			c = c.neg()
		}
		p = p.mul(t).add(c)
	}
	return r.mul(p.mul(t).add(libm_dd{1, 0}))
}

// libm_dd_cos returns cos(r) for |r| <= pi/4 or a little more.
func libm_dd_cos(r libm_dd) libm_dd {
	// cos(r) = 1 - r**2/2! + r**4/4! - ...
	t := r.mul(r)
	p := libm_exp_coeffs[28].neg() // -1/30!
	for i := 26; i >= 0; i -= 2 {
		c := libm_exp_coeffs[i] // 1/(i+2)!
		if i/2%2 == 0 {
			c = c.neg()
		}
		p = p.mul(t).add(c)
	}
	return p.mul(t).add(libm_dd{1, 0})
}

// libm_reduce_pio2_big is the exact reduction used when the fast path
// cannot represent k exactly (and as its reference in tests).
func libm_reduce_pio2_big(x float64) (int, libm_dd) {
	prec := uint(max(0, math.Ilogb(x))) + 320
	pio2 := new(big.Float).SetPrec(prec).Set(libm_big_pi())
	pio2.SetMantExp(pio2, -1)
	bx := new(big.Float).SetPrec(prec).SetFloat64(x)
	q := new(big.Float).SetPrec(prec).Quo(bx, pio2)
	q.Add(q, big.NewFloat(0.5))
	k, _ := q.Int(nil)
	r := new(big.Float).SetPrec(prec).SetInt(k)
	r.Mul(r, pio2)
	r.Sub(bx, r)
	hi, _ := r.Float64()
	r.Sub(r, new(big.Float).SetFloat64(hi))
	lo, _ := r.Float64()
	return int(k.Bits()[0] & 3), libm_dd{hi, lo}
}

var (
	libm_pio2_split_once sync.Once
	libm_pio2_hi         float64
	libm_pio2_lo         float64
	libm_pio2_lo2        float64
)

// libm_pio2_split returns pi/2 as three doubles. Their sum is pi/2 with a
// relative error below 2**-156.
func libm_pio2_split() (hi, lo, lo2 float64) {
	libm_pio2_split_once.Do(func() {
		p := new(big.Float).SetPrec(256).Set(libm_big_pi())
		p.SetMantExp(p, -1)
		hi, _ = p.Float64()
		rem := new(big.Float).SetPrec(256).Sub(p, new(big.Float).SetPrec(256).SetFloat64(hi))
		lo, _ = rem.Float64()
		rem.Sub(rem, new(big.Float).SetPrec(256).SetFloat64(lo))
		lo2, _ = rem.Float64()
		libm_pio2_hi, libm_pio2_lo, libm_pio2_lo2 = hi, lo, lo2
	})
	return libm_pio2_hi, libm_pio2_lo, libm_pio2_lo2
}

// libm_reduce_pio2_fast reduces a moderate x with fdlibm's split of pi/2
// into 33-bit parts. In the first part's product every bit is exact for the
// quotients this path accepts. Cancellation decides whether the second and
// third parts are needed, for residuals good to about 85, 118 and 151 bits.
func libm_reduce_pio2_fast(x float64) (int, libm_dd) {
	const (
		invpio2 = 0.6366197723675814
		pio2_1  = 1.5707963267341256
		pio2_1t = 6.077100506506192e-11
		pio2_2  = 6.077100506303966e-11
		pio2_2t = 2.0222662487959506e-21
		pio2_3  = 2.0222662487111665e-21
		pio2_3t = 8.4784276603689e-32
	)
	fn := math.Round(x * invpio2)
	r := x - fn*pio2_1
	w := fn * pio2_1t
	if r-w < -math.Pi/4 {
		fn--
		r = x - fn*pio2_1
		w = fn * pio2_1t
	} else if r-w > math.Pi/4 {
		fn++
		r = x - fn*pio2_1
		w = fn * pio2_1t
	}
	y := r - w
	ex := math.Ilogb(x)
	ey := math.Ilogb(y)
	if y == 0 {
		ey = -1 << 30
	}
	if ex-ey > 16 {
		t := r
		w = fn * pio2_2
		r = t - w
		w = fn*pio2_2t - (t - r - w)
		y = r - w
		ey = math.Ilogb(y)
		if y == 0 {
			ey = -1 << 30
		}
		if ex-ey > 49 {
			t = r
			w = fn * pio2_3
			r = t - w
			w = fn*pio2_3t - (t - r - w)
			y = r - w
		}
	}
	lo := r - y - w
	return int(int64(fn) & 3), libm_dd{y, lo}
}

// libm_reduce_pio2 returns k mod 4 and r = x - k*pi/2 for the integer k
// nearest to x/(pi/2), for a finite x >= 0: |r| <= pi/4, within about
// 2**-110 relatively, however close x is to a multiple of pi/2.
func libm_reduce_pio2(x float64) (int, libm_dd) {
	if x <= math.Pi/4 {
		return 0, libm_dd{x, 0}
	}
	// Below 2**52 the quotient k and kf's products are exact in the
	// reduction above. Larger arguments are rare and take the exact
	// arbitrary-precision path.
	if x < 0x1p20*(math.Pi/2) {
		return libm_reduce_pio2_fast(x)
	}
	return libm_reduce_pio2_big(x)
}

var (
	libm_big_pi_once  sync.Once
	libm_big_pi_value *big.Float
)

// libm_big_pi returns pi to 1500 bits, computed once with Machin's formula
// pi = 16*atan(1/5) - 4*atan(1/239).
func libm_big_pi() *big.Float {
	libm_big_pi_once.Do(func() {
		const prec = 1500
		atanInv := func(n int64) *big.Float {
			// atan(1/n) = sum (-1)**k / ((2k+1) * n**(2k+1))
			sum := new(big.Float).SetPrec(prec)
			pow := new(big.Float).SetPrec(prec).Quo(big.NewFloat(1), new(big.Float).SetInt64(n))
			n2 := new(big.Float).SetPrec(prec).SetInt64(n * n)
			term := new(big.Float).SetPrec(prec)
			eps := new(big.Float).SetMantExp(big.NewFloat(1), -prec-8)
			for k := int64(0); ; k++ {
				term.Quo(pow, new(big.Float).SetInt64(2*k+1))
				if term.Cmp(eps) < 0 {
					break
				}
				if k%2 == 0 {
					sum.Add(sum, term)
				} else {
					sum.Sub(sum, term)
				}
				pow.Quo(pow, n2)
			}
			return sum
		}
		pi := new(big.Float).SetPrec(prec).Mul(big.NewFloat(16), atanInv(5))
		pi.Sub(pi, new(big.Float).SetPrec(prec).Mul(big.NewFloat(4), atanInv(239)))
		libm_big_pi_value = pi
	})
	return libm_big_pi_value
}

// The functions below were added for the math module (mathmodule.go).
// orochi: they return what macOS's libm returns for special values: the
// NaN of a NaN argument, quieted (log1p, log2, log10 and cbrt return it
// as it is, and acos and cosh change its sign as macOS's do), NaN with no
// payload (Py_NAN) for an argument outside the domain (with the sign of
// the argument for asin), and C99's values for zeros and infinities.
// Other results are rounded correctly, through double-double arithmetic
// (about 100 bits) and, for subnormal results, math/big: macOS's arm64
// libm has algorithms of its own, which are not published and which
// differ from fdlibm's (newlib's fdlibm compiled with clang differs from
// it in 2.6% to 40% of the results) and from formulas over its other
// functions, so its last bits cannot be reproduced, and for several
// functions it is far from correctly rounded. Measured on 4000 random
// arguments a function (TestMathLibmRates in mathmodule_test.go, from the
// ranges where each is defined and their edges), CPython 3.14.6's results
// on macOS differ from these functions' in this fraction of the arguments,
// by at most this many ulps:
//
//	tan    41.9%  2      asinh  19.2%  1      exp2   0.18%  1
//	erf    42.0%  2      acosh  20.8%  1      expm1  0.35%  1
//	erfc   33.9%  5      atanh  14.4%  1      log10  0.03%  1
//	acos   14.8%  1      cbrt    8.0%  1      log2   0      -
//	asin    2.5%  1      cosh    0.2%  1      log1p  0      -
//	atan    2.6%  1      sinh   0.13%  1      sqrt   0      -
//	                     tanh   0.13%  1
//
// On the same arguments, the functions above this section differ in 3.6%
// (sin), 4.3% (cos), 0.13% (exp), 0.03% (log), 0.1% (pow) and 0.5% (atan2)
// of the results, by 1 ulp, and fmod and hypot in none. The differences of
// more than 1 ulp are macOS's errors: its erfc is off by up to 5 ulps here
// (near 3; 6 in another sample), its erf and tan by 2 (erf by 3 in another
// sample). The math module's gamma and lgamma, computed from exp, pow, log,
// sin and cos, differ in 0.9% (by up to 3 ulps) and 0.25% (by up to 8
// ulps: lgamma of a negative argument subtracts terms larger than the
// result, one of them the log of a sin or cos, so that near its zeros a 1
// ulp difference of cos becomes several ulps of the result).

// libm_quiet returns the NaN x quieted, as an arithmetic operation of the
// FPU quiets a signaling NaN.
func libm_quiet(x float64) float64 {
	return math.Float64frombits(math.Float64bits(x) | 1<<51)
}

// libm_ln10 is log(10).
var libm_ln10 = libm_dd{0x1.26bb1bbb55516p+1, -0x1.f48ad494ea3e9p-53}

// libm_2_sqrtpi and libm_1_sqrtpi are 2/sqrt(pi) and 1/sqrt(pi).
var (
	libm_2_sqrtpi = libm_dd{0x1.20dd750429b6dp+0, 0x1.1ae3a914fed80p-56}
	libm_1_sqrtpi = libm_dd{0x1.20dd750429b6dp-1, 0x1.1ae3a914fed80p-57}
)

// libm_dd_ldexp returns (f.hi + f.lo) * 2**k, for a finite f, rounded
// once: also when the result is subnormal.
func libm_dd_ldexp(f libm_dd, k int) float64 {
	h, l := libm_two_sum(f.hi, f.lo)
	if h == 0 || math.Ilogb(h)+k >= -1022 {
		return math.Ldexp(h, k)
	}
	// A precision that holds h + l exactly.
	z := new(big.Float).SetPrec(2200).SetFloat64(h)
	z.Add(z, new(big.Float).SetFloat64(l))
	z.SetMantExp(z, k)
	v, _ := z.Float64()
	return v
}

// libm_dd_atanh2 returns 2*atanh(s) = log((1+s)/(1-s)) for |s| <= 0.1716.
func libm_dd_atanh2(s libm_dd) libm_dd {
	t := s.mul(s)
	p := libm_log_coeffs[len(libm_log_coeffs)-1]
	for i := len(libm_log_coeffs) - 2; i >= 0; i-- {
		p = p.mul(t).add(libm_log_coeffs[i])
	}
	p = p.mul(t).add(libm_dd{1, 0})
	r := s.mul(p)
	return libm_dd{2 * r.hi, 2 * r.lo}
}

// libm_dd_log_dd returns log(a) for a > 0 whose high part is finite.
func libm_dd_log_dd(a libm_dd) libm_dd {
	r := libm_dd_log(a.hi)
	if a.lo != 0 {
		// log(a) = log(a.hi) + log1p(u), u = a.lo/a.hi, |u| <= 2**-53:
		// log1p(u) = u - u**2/2 (+ u**3/3, below 2**-159)
		u := libm_dd{a.lo, 0}.div(libm_dd{a.hi, 0})
		r = r.add(u).add(libm_dd{-0.5 * u.hi * u.hi, 0})
	}
	return r
}

// libm_dd_log1p returns log(1 + w) for w > -1.
func libm_dd_log1p(w libm_dd) libm_dd {
	if -0.29 <= w.hi && w.hi <= 0.41 {
		// log1p(w) = 2*atanh(w/(2 + w)), |w/(2 + w)| <= 0.1716
		dh, dl := libm_two_sum(2, w.hi)
		d := libm_dd{dh, dl}.add(libm_dd{w.lo, 0})
		return libm_dd_atanh2(w.div(d))
	}
	return libm_dd_log_dd(libm_dd{1, 0}.add(w))
}

// libm_dd_expm1_small returns exp(r) - 1 for |r| <= 0.35.
func libm_dd_expm1_small(r libm_dd) libm_dd {
	// As libm_dd_exp: (exp(r/256) - 1) squared 8 times as (1+e)**2 - 1.
	r = libm_dd{r.hi * 0x1p-8, r.lo * 0x1p-8}
	p := libm_exp_coeffs[10]
	for i := 9; i >= 0; i-- {
		p = p.mul(r).add(libm_exp_coeffs[i])
	}
	e := p.mul(r).add(libm_dd{1, 0}).mul(r)
	for i := 0; i < 8; i++ {
		e = libm_dd{2 * e.hi, 2 * e.lo}.add(e.mul(e))
	}
	return e
}

// libm_dd_exp_parts returns f and k with exp(t) = f * 2**k and f within
// [0.7, 1.42], for |t.hi| <= 1100.
func libm_dd_exp_parts(t libm_dd) (libm_dd, int) {
	k := math.Round(t.hi / libm_ln2.hi)
	ph, pl := libm_two_prod(k, libm_ln2.hi)
	qh, ql := libm_two_prod(k, libm_ln2.lo)
	r := t.add(libm_dd{-ph, -pl}).add(libm_dd{-qh, -ql})
	return libm_dd{1, 0}.add(libm_dd_expm1_small(r)), int(k)
}

// libm_dd_expm1 returns exp(x) - 1 for 2**-60 <= |x| <= 80.
func libm_dd_expm1(x float64) libm_dd {
	k := math.Round(x / libm_ln2.hi)
	if k == 0 {
		return libm_dd_expm1_small(libm_dd{x, 0})
	}
	ph, pl := libm_two_prod(k, libm_ln2.hi)
	qh, ql := libm_two_prod(k, libm_ln2.lo)
	r := libm_dd{x, 0}.add(libm_dd{-ph, -pl}).add(libm_dd{-qh, -ql})
	e := libm_dd_expm1_small(r)
	// exp(x) - 1 = 2**k * e + (2**k - 1)
	s := math.Ldexp(1, int(k))
	bh, bl := libm_two_sum(s, -1)
	return libm_dd{e.hi * s, e.lo * s}.add(libm_dd{bh, bl})
}

// libm_sqrt is sqrt(x), which IEEE 754 rounds correctly.
func libm_sqrt(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case x < 0:
		return Py_NAN
	}
	return math.Sqrt(x)
}

// libm_fma is fma(x, y, z), rounded once, as the arm64 instruction FMADD
// computes it. orochi: Go's compiler gives the instruction the factors in
// the other order than clang does, so when both are NaNs it returns the
// other one; math.FMA(y, x, z) returns what clang's fma(x, y, z) does, NaN
// payloads included.
func libm_fma(x, y, z float64) float64 {
	return math.FMA(y, x, z)
}

// libm_nextafter is nextafter(x, y): the double next to x in the direction
// of y, y if x == y, and a NaN if x or y is one (macOS's, which is x + y's
// NaN). orochi: math.Nextafter returns x when x == y, so that
// nextafter(-0.0, 0.0) is -0.0 where C's is 0.0.
func libm_nextafter(x, y float64) float64 {
	switch {
	case math.IsNaN(x) || math.IsNaN(y):
		return x + y
	case x == y:
		return y
	case x == 0:
		return math.Copysign(math.Float64frombits(1), y)
	}
	b := math.Float64bits(x)
	if (y > x) == (x > 0) {
		b++
	} else {
		b--
	}
	return math.Float64frombits(b)
}

// libm_cbrt is cbrt(x), correctly rounded.
func libm_cbrt(x float64) float64 {
	if math.IsNaN(x) || x == 0 || math.IsInf(x, 0) {
		return x
	}
	a, scale := math.Abs(x), 1.0
	if a < 0x1p-900 {
		a, scale = a*0x1p300, 0x1p-100
	} else if a > 0x1p900 {
		a, scale = a*0x1p-300, 0x1p100
	}
	// One Newton step from math.Cbrt's (within 1 ulp): y - (y**3 - a)/(3y**2)
	y := math.Cbrt(a)
	ph, pl := libm_two_prod(y, y)
	d := libm_dd{ph, pl}.mulf(y).add(libm_dd{-a, 0})
	c := d.hi / float64(3*ph)
	r := libm_dd{y, 0}.add(libm_dd{-c, 0})
	return math.Copysign(float64(r.hi+r.lo)*scale, x)
}

// libm_exp2 is exp2(x), correctly rounded.
func libm_exp2(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case x >= 1024:
		return math.Inf(1)
	case x < -1080:
		return 0
	}
	n := math.Round(x)
	f := x - n
	if f == 0 {
		return math.Ldexp(1, int(n))
	}
	// 2**x = exp(f*log(2)) * 2**n, |f| <= 1/2
	th, tl := libm_two_prod(f, libm_ln2.hi)
	t := libm_dd{th, tl}.add(libm_dd{f * libm_ln2.lo, 0})
	return libm_dd_ldexp(libm_dd{1, 0}.add(libm_dd_expm1_small(t)), int(n))
}

// libm_expm1 is expm1(x), correctly rounded.
func libm_expm1(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case math.Abs(x) < 0x1p-54:
		// x + x**2/2 rounds to x (zeros and subnormals included).
		return x
	case x < -38:
		// exp(x) < 2**-54 leaves -1.
		return -1
	case x > 80:
		// exp(x) > 2**115, which 1 does not change.
		return libm_exp(x)
	}
	e := libm_dd_expm1(x)
	return e.hi + e.lo
}

// libm_log1p is log1p(x), correctly rounded.
func libm_log1p(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case x == -1:
		return math.Inf(-1)
	case x < -1:
		return Py_NAN
	case math.IsInf(x, 1):
		return x
	case math.Abs(x) < 0x1p-54:
		// x - x**2/2 rounds to x (zeros and subnormals included).
		return x
	}
	if -0.29 <= x && x <= 0.41 {
		dh, dl := libm_two_sum(2, x)
		r := libm_dd_atanh2(libm_dd{x, 0}.div(libm_dd{dh, dl}))
		return r.hi + r.lo
	}
	sh, sl := libm_two_sum(1, x)
	r := libm_dd_log_dd(libm_dd{sh, sl})
	return r.hi + r.lo
}

// libm_log2 is log2(x), correctly rounded.
func libm_log2(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case x < 0:
		return Py_NAN
	case x == 0:
		return math.Inf(-1)
	case math.IsInf(x, 1):
		return x
	}
	if m, e := math.Frexp(x); m == 0.5 {
		return float64(e - 1)
	}
	r := libm_dd_log(x).div(libm_ln2)
	return r.hi + r.lo
}

// libm_log10 is log10(x), correctly rounded.
func libm_log10(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return x
	case x < 0:
		return Py_NAN
	case x == 0:
		return math.Inf(-1)
	case math.IsInf(x, 1):
		return x
	}
	r := libm_dd_log(x).div(libm_ln10)
	return r.hi + r.lo
}

// libm_tan is tan(x), correctly rounded.
func libm_tan(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case math.IsInf(x, 0):
		return Py_NAN
	}
	a := math.Abs(x)
	if a < 0x1p-27 {
		// x + x**3/3 rounds to x.
		return x
	}
	k, r := libm_reduce_pio2(a)
	s, c := libm_dd_sin(r), libm_dd_cos(r)
	var t libm_dd
	if k%2 == 0 {
		t = s.div(c)
	} else {
		t = c.div(s).neg()
	}
	if x < 0 {
		t = t.neg()
	}
	return t.hi + t.lo
}

// libm_atan is atan(x), correctly rounded.
func libm_atan(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case math.IsInf(x, 0):
		return math.Copysign(libm_pio2.hi, x)
	}
	a := math.Abs(x)
	if a < 0x1p-27 {
		// x - x**3/3 rounds to x.
		return x
	}
	var r libm_dd
	if a <= 1 {
		r = libm_dd_atan(libm_dd{a, 0})
	} else {
		r = libm_pio2.add(libm_dd_atan(libm_dd{1, 0}.div(libm_dd{a, 0})).neg())
	}
	return math.Copysign(r.hi+r.lo, x)
}

// libm_dd_sqrt1m2 returns sqrt(1 - a**2) = sqrt((1 - a)(1 + a)) for
// 0 <= a <= 1.
func libm_dd_sqrt1m2(a float64) libm_dd {
	mh, ml := libm_two_sum(1, -a)
	ph, pl := libm_two_sum(1, a)
	return libm_dd{mh, ml}.mul(libm_dd{ph, pl}).sqrt()
}

// libm_asin is asin(x), correctly rounded.
func libm_asin(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	a := math.Abs(x)
	switch {
	case a > 1:
		return math.Copysign(Py_NAN, x)
	case a == 1:
		return math.Copysign(libm_pio2.hi, x)
	case a < 0x1p-27:
		// x + x**3/6 rounds to x.
		return x
	}
	// asin(a) = atan(a / sqrt(1 - a**2))
	c := libm_dd_sqrt1m2(a)
	var r libm_dd
	if a <= c.hi {
		r = libm_dd_atan(libm_dd{a, 0}.div(c))
	} else {
		r = libm_pio2.add(libm_dd_atan(c.div(libm_dd{a, 0})).neg())
	}
	return math.Copysign(r.hi+r.lo, x)
}

// libm_acos is acos(x), correctly rounded.
func libm_acos(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(-x)
	}
	a := math.Abs(x)
	switch {
	case a > 1:
		return Py_NAN
	case x == 1:
		return 0
	case x == -1:
		return libm_pi.hi
	}
	// acos(a) = atan(sqrt(1 - a**2) / a), acos(-a) = pi - acos(a)
	c := libm_dd_sqrt1m2(a)
	var r libm_dd
	if c.hi <= a {
		r = libm_dd_atan(c.div(libm_dd{a, 0}))
	} else {
		r = libm_pio2.add(libm_dd_atan(libm_dd{a, 0}.div(c)).neg())
	}
	if x < 0 {
		r = libm_pi.add(r.neg())
	}
	return r.hi + r.lo
}

// libm_sinh is sinh(x), correctly rounded.
func libm_sinh(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	a := math.Abs(x)
	var r float64
	switch {
	case a < 0x1p-28 || math.IsInf(x, 0):
		// x + x**3/6 rounds to x.
		return x
	case a > 711:
		r = math.Inf(1)
	case a > 40:
		// sinh(a) = exp(a)/2, exp(-a)/2 being below 2**-115 of it.
		f, k := libm_dd_exp_parts(libm_dd{a, 0})
		r = libm_dd_ldexp(f, k-1)
	default:
		// sinh(a) = (e + e/(e + 1))/2, e = exp(a) - 1
		e := libm_dd_expm1(a)
		s := e.add(e.div(e.add(libm_dd{1, 0})))
		r = (s.hi + s.lo) * 0.5
	}
	return math.Copysign(r, x)
}

// libm_cosh is cosh(x), correctly rounded.
func libm_cosh(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(math.Abs(x))
	}
	a := math.Abs(x)
	switch {
	case a < 0x1p-26:
		// 1 + x**2/2 rounds to 1.
		return 1
	case a > 711:
		return math.Inf(1)
	case a > 40:
		// cosh(a) = exp(a)/2, exp(-a)/2 being below 2**-115 of it.
		f, k := libm_dd_exp_parts(libm_dd{a, 0})
		return libm_dd_ldexp(f, k-1)
	}
	// cosh(a) = (E + 1/E)/2, E = exp(a)
	E := libm_dd_expm1(a).add(libm_dd{1, 0})
	s := E.add(libm_dd{1, 0}.div(E))
	return (s.hi + s.lo) * 0.5
}

// libm_tanh is tanh(x), correctly rounded.
func libm_tanh(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case math.IsInf(x, 0):
		return math.Copysign(1, x)
	}
	a := math.Abs(x)
	var r float64
	switch {
	case a < 0x1p-27:
		// x - x**3/3 rounds to x.
		return x
	case a > 22:
		// 1 - 2/(exp(2a) + 1) rounds to 1.
		r = 1
	default:
		// tanh(a) = e/(e + 2), e = exp(2a) - 1
		e := libm_dd_expm1(2 * a)
		q := e.div(e.add(libm_dd{2, 0}))
		r = q.hi + q.lo
	}
	return math.Copysign(r, x)
}

// libm_asinh is asinh(x), correctly rounded.
func libm_asinh(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	a := math.Abs(x)
	var r libm_dd
	switch {
	case a < 0x1p-28 || math.IsInf(x, 0):
		// x - x**3/6 rounds to x.
		return x
	case a > 0x1p28:
		// asinh(a) = log(2a) + 1/(4a**2) (- 3/(32a**4), below 2**-117)
		r = libm_dd_log(a).add(libm_ln2).add(libm_dd{0.25 / a / a, 0})
	default:
		// asinh(a) = log1p(a + a**2/(1 + sqrt(1 + a**2)))
		ph, pl := libm_two_prod(a, a)
		a2 := libm_dd{ph, pl}
		s := libm_dd{1, 0}.add(a2).sqrt()
		r = libm_dd_log1p(libm_dd{a, 0}.add(a2.div(libm_dd{1, 0}.add(s))))
	}
	return math.Copysign(r.hi+r.lo, x)
}

// libm_acosh is acosh(x), correctly rounded.
func libm_acosh(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case x < 1:
		return Py_NAN
	case x == 1:
		return 0
	case math.IsInf(x, 1):
		return x
	}
	var r libm_dd
	if x > 0x1p28 {
		// acosh(x) = log(2x) - 1/(4x**2) (- 3/(32x**4), below 2**-117)
		r = libm_dd_log(x).add(libm_ln2).add(libm_dd{-0.25 / x / x, 0})
	} else {
		// acosh(x) = log1p(t + sqrt(2t + t**2)), t = x - 1 (exact)
		t := x - 1
		ph, pl := libm_two_prod(t, t)
		u := libm_dd{ph, pl}.add(libm_dd{2 * t, 0})
		r = libm_dd_log1p(libm_dd{t, 0}.add(u.sqrt()))
	}
	return r.hi + r.lo
}

// libm_atanh is atanh(x), correctly rounded.
func libm_atanh(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	a := math.Abs(x)
	switch {
	case a > 1:
		return Py_NAN
	case a == 1:
		return math.Copysign(math.Inf(1), x)
	case a < 0x1p-28:
		// x + x**3/3 rounds to x.
		return x
	}
	var r libm_dd
	if a <= 0.1716 {
		r = libm_dd_atanh2(libm_dd{a, 0})
	} else {
		// 2*atanh(a) = log((1 + a)/(1 - a))
		nh, nl := libm_two_sum(1, a)
		dh, dl := libm_two_sum(1, -a)
		r = libm_dd_log_dd(libm_dd{nh, nl}.div(libm_dd{dh, dl}))
	}
	return math.Copysign(0.5*(r.hi+r.lo), x)
}

// libm_dd_erf_series returns erf(a) for 2**-500 <= a <= 2: 2a/sqrt(pi) *
// exp(-a**2) * sum of (2a**2)**n / (1*3*...*(2n+1)), whose terms are
// positive.
func libm_dd_erf_series(a float64) libm_dd {
	ph, pl := libm_two_prod(a, a)
	z := libm_dd{2 * ph, 2 * pl}
	term, sum := libm_dd{1, 0}, libm_dd{1, 0}
	for n := 1; term.hi > sum.hi*0x1p-110; n++ {
		term = term.mul(z).div(libm_dd{float64(2*n + 1), 0})
		sum = sum.add(term)
	}
	f, k := libm_dd_exp_parts(libm_dd{-ph, -pl})
	r := f.mul(sum).mul(libm_2_sqrtpi).mulf(a)
	s := math.Ldexp(1, k)
	return libm_dd{r.hi * s, r.lo * s}
}

// libm_dd_erfc_cf returns f and k with erfc(a) = f * 2**k for 2 <= a <= 28,
// with Laplace's continued fraction erfc(a) = exp(-a**2)/sqrt(pi) /
// (a + (1/2)/(a + 1/(a + (3/2)/(a + 2/(a + ...))))), whose terms are
// positive.
func libm_dd_erfc_cf(a float64) (libm_dd, int) {
	n := libm_erfc_cf_terms(a)
	ad := libm_dd{a, 0}
	t := ad
	for i := n; i >= 1; i-- {
		t = ad.add(libm_dd{0.5 * float64(i), 0}.div(t))
	}
	ph, pl := libm_two_prod(a, a)
	f, k := libm_dd_exp_parts(libm_dd{-ph, -pl})
	return f.mul(libm_1_sqrtpi).div(t), k
}

// libm_erf is erf(x), correctly rounded.
func libm_erf(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case math.IsInf(x, 0):
		return math.Copysign(1, x)
	case x == 0:
		return x
	}
	a := math.Abs(x)
	var r float64
	switch {
	case a < 0x1p-500:
		// erf(a) = 2a/sqrt(pi) (* (1 - a**2/3), below 2**-1000), rounded
		// once also when it is subnormal.
		r = libm_dd_ldexp(libm_2_sqrtpi.mulf(a*0x1p600), -600)
	case a < 2:
		e := libm_dd_erf_series(a)
		r = e.hi + e.lo
	case a < 6:
		f, k := libm_dd_erfc_cf(a)
		s := math.Ldexp(1, k)
		e := libm_dd{1, 0}.add(libm_dd{-f.hi * s, -f.lo * s})
		r = e.hi + e.lo
	default:
		// erfc(a) < 2**-54 leaves 1.
		r = 1
	}
	return math.Copysign(r, x)
}

// libm_erfc is erfc(x), correctly rounded, but 0 from 27.2 up as macOS's.
func libm_erfc(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case x >= 27.2:
		// orochi: macOS's erfc returns 0 from 27.2 up (measured:
		// erfc(0x1.b333333333332p+4) is 0x1p-1073, erfc(27.2) is 0),
		// where the correctly rounded result stays subnormal up to about
		// 27.226.
		return 0
	case x < -6:
		// 2 - erfc(-x) rounds to 2.
		return 2
	}
	a := math.Abs(x)
	if a >= 2 {
		f, k := libm_dd_erfc_cf(a)
		if x > 0 {
			return libm_dd_ldexp(f, k)
		}
		s := math.Ldexp(1, k)
		e := libm_dd{2, 0}.add(libm_dd{-f.hi * s, -f.lo * s})
		return e.hi + e.lo
	}
	var e libm_dd
	if a >= 0x1p-500 {
		e = libm_dd_erf_series(a)
	} else {
		e = libm_dd{a * 0x1p600, 0}.mul(libm_2_sqrtpi)
		e = libm_dd{e.hi * 0x1p-600, e.lo * 0x1p-600}
	}
	if x > 0 {
		e = e.neg()
	}
	e = libm_dd{1, 0}.add(e)
	return e.hi + e.lo
}

// libm_erfc_cf_terms is the number of terms of libm_dd_erfc_cf's continued
// fraction that leaves its error below its other errors (2**-100 to
// 2**-108), measured against math/big at a from 1 to 28.
func libm_erfc_cf_terms(a float64) int {
	return int(750/(a*a)) + 25
}

// The functions below were added for the cmath module (cmathmodule.go).

// libm_fabs is fabs(x), exact as fabs is: the magnitude of x, with the
// payload of a NaN unchanged.
func libm_fabs(x float64) float64 {
	return math.Abs(x)
}

// libm_copysign is copysign(x, y), exact as copysign is: x with the sign
// of y, with the payload of a NaN x unchanged.
func libm_copysign(x, y float64) float64 {
	return math.Copysign(x, y)
}

// libm_ldexp is ldexp(x, exp), rounded correctly also when the result is
// subnormal; a zero, infinity or NaN x is unchanged.
func libm_ldexp(x float64, exp int) float64 {
	return math.Ldexp(x, exp)
}
