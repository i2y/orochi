// Translates Modules/mathmodule.c of CPython 3.14.6, with the argument
// parsing of Modules/clinic/mathmodule.c.h before each function it parses
// for, Modules/_math.h (_Py_log1p), and Py_MATH_PI, Py_MATH_E and
// Py_MATH_TAU of Include/pymath.h and _Py_bit_length of
// Include/internal/pycore_bitutils.h, which nothing else translates yet:
// the built-in module math. Python/pymath.c and
// Include/internal/pycore_pymath.h hold nothing the module uses on
// orochi's targets (the x87 control word, and the errno adjustments of
// float and complex).
//
// orochi: how this differs from CPython:
//   - The functions of the C library's libm are libm.go's, which return
//     what macOS's libm returns for special values, exactly what it returns
//     for the functions that are exact (sqrt, fmod, frexp, ldexp, modf,
//     floor, ceil, fabs, copysign, fma, nextafter), and the others rounded
//     correctly. macOS's arm64 libm is not correctly rounded and its
//     algorithms are not published, so the results of those differ from
//     CPython's on macOS in a fraction of the arguments that libm.go gives
//     for each function, measured on random arguments: under 1% for exp,
//     exp2, expm1, log, log2, log10, log1p, pow, sinh, cosh and tanh (and
//     for gamma and lgamma, made of them), 2.5% to 8% for sin, cos, asin,
//     atan and cbrt, 14% to 21% for acos, asinh, acosh and atanh, and 34%
//     to 42% for tan, erf and erfc, by 1 ulp but for erfc (up to 5 ulps),
//     erf and tan (2), where macOS's results are that far from the correct
//     ones, and gamma (3) and lgamma (8 near its zeros, from 1 ulp of cos),
//     which compute with several of them.
//   - C's errno is ts.errno (see the top of fileutils.go), so the functions
//     that math_1, math_1a and loghelper call take the thread state
//     (math_func). macOS's libm never sets errno (its math_errhandling is
//     MATH_ERREXCEPT), and the libm functions leave it as it is
//     (math_func_of); the module's own functions set it as in C.
//   - Where clang contracts a multiplication and an addition of one
//     expression into a fused multiply-add in CPython's macOS arm64 build
//     (lanczos_sum, m_tgamma, m_lgamma, m_remainder, loghelper), the Go
//     code calls math.FMA, so that the results are the same; a build of
//     CPython that does not contract (x86-64 Linux, for one) rounds the
//     product first. Everywhere else, an explicit float64 conversion keeps
//     Go from fusing a product into a later addition.
//   - The module has no state (m_size is 0) and no types.
//   - The C static module_doc is math_module_doc (the package is one
//     namespace). _fsum_realloc grows a Go slice, so its MemoryError
//     ("math.fsum partials") comes only past PY_SSIZE_T_MAX / 8 partials.
//   - Py_BuildValue("(di)", ...) and Py_BuildValue("(dd)", ...) are
//     PyTuple_Pack of the floats and ints.

package vm

import (
	"math"
	"math/bits"
)

// The mathematical constants of Include/pymath.h.
const (
	// Py_MATH_PI is pi.
	Py_MATH_PI = 3.14159265358979323846
	// Py_MATH_E is e.
	Py_MATH_E = 2.7182818284590452354
	// Py_MATH_TAU is 2pi (C's is a long double literal).
	Py_MATH_TAU = 6.2831853071795864769252867665590057683943
)

// _Py_bit_length returns the number of bits of x: 0 for 0, else
// floor(log2(x)) + 1 (Include/internal/pycore_bitutils.h).
func _Py_bit_length(x uint64) int {
	return bits.Len64(x)
}

/* --- Modules/_math.h ------------------------------------------------- */

/* log1p(x) = log(1+x).  The log1p function is designed to avoid the
   significant loss of precision that arises from direct evaluation when x is
   small. Use the substitute from _math.h on all platforms: it includes
   workarounds for buggy handling of zeros.
*/

// _Py_log1p is log1p(x), with the sign of a zero argument kept.
func _Py_log1p(x float64) float64 {
	/* Some platforms (e.g. MacOS X 10.8, see gh-59682) supply a log1p function
	   but don't respect the sign of zero:  log1p(-0.0) gives 0.0 instead of
	   the correct result of -0.0.

	   To save fiddling with configure tests and platform checks, we handle the
	   special case of zero input directly on all platforms.
	*/
	if x == 0.0 {
		return x
	} else {
		return libm_log1p(x)
	}
}

// m_log1p is _Py_log1p.
var m_log1p = _Py_log1p

/* --- Modules/mathmodule.c ------------------------------------------- */

/* Math module -- standard C math library functions, pi and e */

/* Here are some comments from Tim Peters, extracted from the
   discussion attached to http://bugs.python.org/issue1640.  They
   describe the general aims of the math module with respect to
   special values, IEEE-754 floating-point exceptions, and Python
   exceptions.

These are the "spirit of 754" rules:

1. If the mathematical result is a real number, but of magnitude too
large to approximate by a machine float, overflow is signaled and the
result is an infinity (with the appropriate sign).

2. If the mathematical result is a real number, but of magnitude too
small to approximate by a machine float, underflow is signaled and the
result is a zero (with the appropriate sign).

3. At a singularity (a value x such that the limit of f(y) as y
approaches x exists and is an infinity), "divide by zero" is signaled
and the result is an infinity (with the appropriate sign).  This is
complicated a little by that the left-side and right-side limits may
not be the same; e.g., 1/x approaches +inf or -inf as x approaches 0
from the positive or negative directions.  In that specific case, the
sign of the zero determines the result of 1/0.

4. At a point where a function has no defined result in the extended
reals (i.e., the reals plus an infinity or two), invalid operation is
signaled and a NaN is returned.

And these are what Python has historically /tried/ to do (but not
always successfully, as platform libm behavior varies a lot):

For #1, raise OverflowError.

For #2, return a zero (with the appropriate sign if that happens by
accident ;-)).

For #3 and #4, raise ValueError.  It may have made sense to raise
Python's ZeroDivisionError in #3, but historically that's only been
raised for division by zero and mod by zero.

*/

/*
   In general, on an IEEE-754 platform the aim is to follow the C99
   standard, including Annex 'F', whenever possible.  Where the
   standard recommends raising the 'divide-by-zero' or 'invalid'
   floating-point exceptions, Python should raise a ValueError.  Where
   the standard recommends raising 'overflow', Python should raise an
   OverflowError.  In all other circumstances a value should be
   returned.
*/

/*
Double and triple length extended precision algorithms from:

  Accurate Sum and Dot Product
  by Takeshi Ogita, Siegfried M. Rump, and Shin’Ichi Oishi
  https://doi.org/10.1137/030601818
  https://www.tuhh.de/ti3/paper/rump/OgRuOi05.pdf

*/

// DoubleLength is a double-length number hi + lo.
type DoubleLength struct{ hi, lo float64 }

// dl_fast_sum returns a + b and its rounding error, for |a| >= |b|.
func dl_fast_sum(a, b float64) DoubleLength {
	/* Algorithm 1.1. Compensated summation of two floating-point numbers. */
	x := a + b
	y := (a - x) + b
	return DoubleLength{x, y}
}

// dl_sum returns a + b and its rounding error.
func dl_sum(a, b float64) DoubleLength {
	/* Algorithm 3.1 Error-free transformation of the sum */
	x := a + b
	z := x - a
	y := (a - (x - z)) + (b - z)
	return DoubleLength{x, y}
}

// dl_mul returns x * y and its rounding error. orochi: the fma() branch;
// UNRELIABLE_FMA's Dekker splitting is left out, as Go's math.FMA is
// exact on every target.
func dl_mul(x, y float64) DoubleLength {
	/* Algorithm 3.5. Error-free transformation of a product */
	z := float64(x * y)
	zz := math.FMA(x, y, -z)
	return DoubleLength{z, zz}
}

// TripleLength is a triple-length number hi + lo + tiny.
type TripleLength struct{ hi, lo, tiny float64 }

// tl_zero is the TripleLength 0.
var tl_zero = TripleLength{0.0, 0.0, 0.0}

// tl_fma returns x * y + total.
func tl_fma(x, y float64, total TripleLength) TripleLength {
	/* Algorithm 5.10 with SumKVert for K=3 */
	pr := dl_mul(x, y)
	sm := dl_sum(total.hi, pr.hi)
	r1 := dl_sum(total.lo, pr.lo)
	r2 := dl_sum(r1.hi, sm.lo)
	return TripleLength{sm.hi, r2.hi, total.tiny + r1.lo + r2.lo}
}

// tl_to_d returns total rounded to a double.
func tl_to_d(total TripleLength) float64 {
	last := dl_sum(total.lo, total.hi)
	return total.tiny + last.lo + last.hi
}

/*
   sin(pi*x), giving accurate results for all finite x (especially x
   integral or close to an integer).  This is here for use in the
   reflection formula for the gamma function.  It conforms to IEEE
   754-2008 for finite arguments, but not for infinities or nans.
*/

const (
	pi    = 3.141592653589793238462643383279502884197
	logpi = 1.144729885849400174143427351353058711647
)

/* Version of PyFloat_AsDouble() with in-line fast paths
   for exact floats and integers.  Gives a substantial
   speed improvement for extracting float arguments.
*/

// ASSIGN_DOUBLE is the macro: it returns obj as a double, and false with
// an exception set where C jumps to error_label.
func ASSIGN_DOUBLE(ts *ThreadState, obj Value) (float64, bool) {
	var target_var float64
	if PyFloat_CheckExact(obj) {
		target_var = PyFloat_AS_DOUBLE(obj)
	} else if PyLong_CheckExact(obj) {
		target_var = PyLong_AsDouble(ts, obj)
		if target_var == -1.0 && PyErr_Occurred(ts) != nil {
			return target_var, false
		}
	} else {
		target_var = PyFloat_AsDouble(ts, obj)
		if target_var == -1.0 && PyErr_Occurred(ts) != nil {
			return target_var, false
		}
	}
	return target_var, true
}

// m_sinpi returns sin(pi*x) for a finite x.
func m_sinpi(x float64) float64 {
	var y, r float64
	var n int
	/* this function should only ever be called for finite arguments */
	y = libm_fmod(math.Abs(x), 2.0)
	n = int(math.Round(2.0 * y))
	switch n {
	case 0:
		r = libm_sin(pi * y)
	case 1:
		r = libm_cos(pi * (y - 0.5))
	case 2:
		/* N.B. -sin(pi*(y-1.0)) is *not* equivalent: it would give
		   -0.0 instead of 0.0 when y == 1.0. */
		r = libm_sin(pi * (1.0 - y))
	case 3:
		r = -libm_cos(pi * (y - 1.5))
	case 4:
		r = libm_sin(pi * (y - 2.0))
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
	return math.Copysign(1.0, x) * r
}

/* Implementation of the real gamma function.  Kept here to work around
   issues (see e.g. gh-70309) with quality of libm's tgamma/lgamma implementations
   on various platforms (Windows, MacOS).  In extensive but non-exhaustive
   random tests, this function proved accurate to within <= 10 ulps across the
   entire float domain.  Note that accuracy may depend on the quality of the
   system math functions, the pow function in particular.  Special cases
   follow C99 annex F.  The parameters and method are tailored to platforms
   whose double format is the IEEE 754 binary64 format.

   Method: for x > 0.0 we use the Lanczos approximation with parameters N=13
   and g=6.024680040776729583740234375; these parameters are amongst those
   used by the Boost library.  Following Boost (again), we re-express the
   Lanczos sum as a rational function, and compute it that way.  The
   coefficients below were computed independently using MPFR, and have been
   double-checked against the coefficients in the Boost source code.

   For x < 0.0 we use the reflection formula.

   There's one minor tweak that deserves explanation: Lanczos' formula for
   Gamma(x) involves computing pow(x+g-0.5, x-0.5) / exp(x+g-0.5).  For many x
   values, x+g-0.5 can be represented exactly.  However, in cases where it
   can't be represented exactly the small error in x+g-0.5 can be magnified
   significantly by the pow and exp calls, especially for large x.  A cheap
   correction is to multiply by (1 + e*g/(x+g-0.5)), where e is the error
   involved in the computation of x+g-0.5 (that is, e = computed value of
   x+g-0.5 - exact value of x+g-0.5).  Here's the proof:

   Correction factor
   -----------------
   Write x+g-0.5 = y-e, where y is exactly representable as an IEEE 754
   double, and e is tiny.  Then:

     pow(x+g-0.5,x-0.5)/exp(x+g-0.5) = pow(y-e, x-0.5)/exp(y-e)
     = pow(y, x-0.5)/exp(y) * C,

   where the correction_factor C is given by

     C = pow(1-e/y, x-0.5) * exp(e)

   Since e is tiny, pow(1-e/y, x-0.5) ~ 1-(x-0.5)*e/y, and exp(x) ~ 1+e, so:

     C ~ (1-(x-0.5)*e/y) * (1+e) ~ 1 + e*(y-(x-0.5))/y

   But y-(x-0.5) = g+e, and g+e ~ g.  So we get C ~ 1 + e*g/y, and

     pow(x+g-0.5,x-0.5)/exp(x+g-0.5) ~ pow(y, x-0.5)/exp(y) * (1 + e*g/y),

   Note that for accuracy, when computing r*C it's better to do

     r + e*g/y*r;

   than

     r * (1 + e*g/y);

   since the addition in the latter throws away most of the bits of
   information in e*g/y.
*/

const (
	LANCZOS_N            = 13
	lanczos_g            = 6.024680040776729583740234375
	lanczos_g_minus_half = 5.524680040776729583740234375
)

var lanczos_num_coeffs = [LANCZOS_N]float64{
	23531376880.410759688572007674451636754734846804940,
	42919803642.649098768957899047001988850926355848959,
	35711959237.355668049440185451547166705960488635843,
	17921034426.037209699919755754458931112671403265390,
	6039542586.3520280050642916443072979210699388420708,
	1439720407.3117216736632230727949123939715485786772,
	248874557.86205415651146038641322942321632125127801,
	31426415.585400194380614231628318205362874684987640,
	2876370.6289353724412254090516208496135991145378768,
	186056.26539522349504029498971604569928220784236328,
	8071.6720023658162106380029022722506138218516325024,
	210.82427775157934587250973392071336271166969580291,
	2.5066282746310002701649081771338373386264310793408,
}

/* denominator is x*(x+1)*...*(x+LANCZOS_N-2) */
var lanczos_den_coeffs = [LANCZOS_N]float64{
	0.0, 39916800.0, 120543840.0, 150917976.0, 105258076.0, 45995730.0,
	13339535.0, 2637558.0, 357423.0, 32670.0, 1925.0, 66.0, 1.0}

/* gamma values for small positive integers, 1 though NGAMMA_INTEGRAL */
const NGAMMA_INTEGRAL = 23

var gamma_integral = [NGAMMA_INTEGRAL]float64{
	1.0, 1.0, 2.0, 6.0, 24.0, 120.0, 720.0, 5040.0, 40320.0, 362880.0,
	3628800.0, 39916800.0, 479001600.0, 6227020800.0, 87178291200.0,
	1307674368000.0, 20922789888000.0, 355687428096000.0,
	6402373705728000.0, 121645100408832000.0, 2432902008176640000.0,
	51090942171709440000.0, 1124000727777607680000.0,
}

/* Lanczos' sum L_g(x), for positive x */

// lanczos_sum returns the Lanczos sum L_g(x) for x > 0.
func lanczos_sum(x float64) float64 {
	num, den := 0.0, 0.0
	/* evaluate the rational function lanczos_sum(x).  For large
	   x, the obvious algorithm risks overflow, so we instead
	   rescale the denominator and numerator of the rational
	   function by x**(1-LANCZOS_N) and treat this as a
	   rational function in 1/x.  This also reduces the error for
	   larger x values.  The choice of cutoff point (5.0 below) is
	   somewhat arbitrary; in tests, smaller cutoff values than
	   this resulted in lower accuracy. */
	if x < 5.0 {
		for i := LANCZOS_N - 1; i >= 0; i-- {
			// orochi: num * x + lanczos_num_coeffs[i] and the same for
			// den, contracted as clang does (see the header).
			num = math.FMA(num, x, lanczos_num_coeffs[i])
			den = math.FMA(den, x, lanczos_den_coeffs[i])
		}
	} else {
		for i := 0; i < LANCZOS_N; i++ {
			num = num/x + lanczos_num_coeffs[i]
			den = den/x + lanczos_den_coeffs[i]
		}
	}
	return num / den
}

// math_func is C's double (*func)(double), the type of the functions that
// math_1, math_1a and loghelper call. orochi: it takes the thread state,
// whose errno (C's errno) the function may set.
type math_func = func(ts *ThreadState, x float64) float64

// math_func_of returns f, which leaves errno as it is (as the functions of
// macOS's libm do), as a math_func.
func math_func_of(f func(float64) float64) math_func {
	return func(ts *ThreadState, x float64) float64 { return f(x) }
}

// math_sin_cached and math_cos_cached compute sin(x) and cos(x), together
// when the workload has been using them as a pair at the same angle. The
// cache is per thread and keyed by the exact input bits, so it is invisible
// except in speed. Its score is deliberately small and saturating: unpaired
// angles quickly return the calls to their separate polynomials.
func math_sin_cached(ts *ThreadState, x float64) float64 {
	bits := math.Float64bits(x)
	same := ts.trigCacheValid && bits == ts.trigCacheX
	if same && ts.trigCacheMask&1 != 0 {
		return ts.trigCacheSin
	}
	if !same {
		ts.trigCacheX = bits
		ts.trigCacheMask = 0
	}
	paired := same && ts.trigCacheMask&2 != 0
	if paired && ts.trigPairScore < 8 {
		ts.trigPairScore += 2
	}
	if paired || ts.trigPairScore >= 2 {
		s, c := libm_sincos(x)
		ts.trigCacheSin = s
		ts.trigCacheCos = c
		ts.trigCacheMask = 3
		ts.trigCacheValid = true
		return s
	}
	s := libm_sin(x)
	ts.trigCacheSin = s
	ts.trigCacheMask |= 1
	ts.trigCacheValid = true
	return s
}

func math_cos_cached(ts *ThreadState, x float64) float64 {
	bits := math.Float64bits(x)
	same := ts.trigCacheValid && bits == ts.trigCacheX
	if same && ts.trigCacheMask&2 != 0 {
		return ts.trigCacheCos
	}
	if !same {
		// A cosine at another angle immediately after a sine is evidence
		// against the paired-angle pattern. A new sine angle is not: paired
		// workloads advance both angles together.
		if ts.trigPairScore > 0 {
			ts.trigPairScore--
		}
		ts.trigCacheX = bits
		ts.trigCacheMask = 0
	}
	paired := same && ts.trigCacheMask&1 != 0
	if paired && ts.trigPairScore < 8 {
		ts.trigPairScore += 2
	}
	if paired || ts.trigPairScore >= 2 {
		s, c := libm_sincos(x)
		ts.trigCacheSin = s
		ts.trigCacheCos = c
		ts.trigCacheMask = 3
		ts.trigCacheValid = true
		return c
	}
	c := libm_cos(x)
	ts.trigCacheCos = c
	ts.trigCacheMask |= 2
	ts.trigCacheValid = true
	return c
}

// m_tgamma is the gamma function at x.
func m_tgamma(ts *ThreadState, x float64) float64 {
	var absx, r, y, z, sqrtpow float64

	/* special cases */
	if !isfinite(x) {
		if math.IsNaN(x) || x > 0.0 {
			return x /* tgamma(nan) = nan, tgamma(inf) = inf */
		} else {
			ts.errno = EDOM
			return Py_NAN /* tgamma(-inf) = nan, invalid */
		}
	}
	if x == 0.0 {
		ts.errno = EDOM
		/* tgamma(+-0.0) = +-inf, divide-by-zero */
		return math.Copysign(math.Inf(1), x)
	}

	/* integer arguments */
	if x == math.Floor(x) {
		if x < 0.0 {
			ts.errno = EDOM /* tgamma(n) = nan, invalid for */
			return Py_NAN   /* negative integers n */
		}
		if x <= NGAMMA_INTEGRAL {
			return gamma_integral[int(x)-1]
		}
	}
	absx = math.Abs(x)

	/* tiny arguments:  tgamma(x) ~ 1/x for x near 0 */
	if absx < 1e-20 {
		r = 1.0 / x
		if math.IsInf(r, 0) {
			ts.errno = ERANGE
		}
		return r
	}

	/* large arguments: assuming IEEE 754 doubles, tgamma(x) overflows for
	   x > 200, and underflows to +-0.0 for x < -200, not a negative
	   integer. */
	if absx > 200.0 {
		if x < 0.0 {
			return 0.0 / m_sinpi(x)
		} else {
			ts.errno = ERANGE
			return math.Inf(1)
		}
	}

	y = absx + lanczos_g_minus_half
	/* compute error in sum */
	if absx > lanczos_g_minus_half {
		/* note: the correction can be foiled by an optimizing
		   compiler that (incorrectly) thinks that an expression like
		   a + b - a - b can be optimized to 0.0.  This shouldn't
		   happen in a standards-conforming compiler. */
		q := y - absx
		z = q - lanczos_g_minus_half
	} else {
		q := y - lanczos_g_minus_half
		z = q - absx
	}
	z = z * lanczos_g / y
	if x < 0.0 {
		r = -pi / m_sinpi(absx) / absx * libm_exp(y) / lanczos_sum(absx)
		// orochi: r -= z * r, contracted as clang does (see the header).
		r = math.FMA(-z, r, r)
		if absx < 140.0 {
			r /= libm_pow(y, absx-0.5)
		} else {
			sqrtpow = libm_pow(y, absx/2.0-0.25)
			r /= sqrtpow
			r /= sqrtpow
		}
	} else {
		r = lanczos_sum(absx) / libm_exp(y)
		// orochi: r += z * r, contracted as clang does (see the header).
		r = math.FMA(z, r, r)
		if absx < 140.0 {
			r *= libm_pow(y, absx-0.5)
		} else {
			sqrtpow = libm_pow(y, absx/2.0-0.25)
			r *= sqrtpow
			r *= sqrtpow
		}
	}
	if math.IsInf(r, 0) {
		ts.errno = ERANGE
	}
	return r
}

/*
   lgamma:  natural log of the absolute value of the Gamma function.
   For large arguments, Lanczos' formula works extremely well here.
*/

// m_lgamma is the natural logarithm of the absolute value of the gamma
// function at x.
func m_lgamma(ts *ThreadState, x float64) float64 {
	var r float64
	var absx float64

	/* special cases */
	if !isfinite(x) {
		if math.IsNaN(x) {
			return x /* lgamma(nan) = nan */
		} else {
			return math.Inf(1) /* lgamma(+-inf) = +inf */
		}
	}

	/* integer arguments */
	if x == math.Floor(x) && x <= 2.0 {
		if x <= 0.0 {
			ts.errno = EDOM    /* lgamma(n) = inf, divide-by-zero for */
			return math.Inf(1) /* integers n <= 0 */
		} else {
			return 0.0 /* lgamma(1) = lgamma(2) = 0.0 */
		}
	}

	absx = math.Abs(x)
	/* tiny arguments: lgamma(x) ~ -log(fabs(x)) for small x */
	if absx < 1e-20 {
		return -libm_log(absx)
	}

	/* Lanczos' formula.  We could save a fraction of a ulp in accuracy by
	   having a second set of numerator coefficients for lanczos_sum that
	   absorbed the exp(-lanczos_g) term, and throwing out the lanczos_g
	   subtraction below; it's probably not worth it. */
	r = libm_log(lanczos_sum(absx)) - lanczos_g
	// orochi: r += (absx - 0.5) * (log(absx + lanczos_g - 0.5) - 1),
	// contracted as clang does (see the header).
	r = math.FMA(absx-0.5, libm_log(absx+lanczos_g-0.5)-1, r)
	if x < 0.0 {
		/* Use reflection formula to get value for negative x. */
		r = logpi - libm_log(math.Abs(m_sinpi(absx))) - libm_log(absx) - r
	}
	if math.IsInf(r, 0) {
		ts.errno = ERANGE
	}
	return r
}

/* IEEE 754-style remainder operation: x - n*y where n*y is the nearest
   multiple of y to x, taking n even in the case of a tie. Assuming an IEEE 754
   binary floating-point format, the result is always exact. */

// m_remainder is remainder(x, y).
func m_remainder(x, y float64) float64 {
	/* Deal with most common case first. */
	if isfinite(x) && isfinite(y) {
		var absx, absy, c, m, r float64

		if y == 0.0 {
			return Py_NAN
		}

		absx = math.Abs(x)
		absy = math.Abs(y)
		m = libm_fmod(absx, absy)

		/*
		   Warning: some subtlety here. What we *want* to know at this point is
		   whether the remainder m is less than, equal to, or greater than half
		   of absy. However, we can't do that comparison directly because we
		   can't be sure that 0.5*absy is representable (the multiplication
		   might incur precision loss due to underflow). So instead we compare
		   m with the complement c = absy - m: m < 0.5*absy if and only if m <
		   c, and so on. The catch is that absy - m might also not be
		   representable, but it turns out that it doesn't matter:

		   - if m > 0.5*absy then absy - m is exactly representable, by
		     Sterbenz's lemma, so m > c
		   - if m == 0.5*absy then again absy - m is exactly representable
		     and m == c
		   - if m < 0.5*absy then either (i) 0.5*absy is exactly representable,
		     in which case 0.5*absy < absy - m, so 0.5*absy <= c and hence m <
		     c, or (ii) absy is tiny, either subnormal or in the lowest normal
		     binade. Then absy - m is exactly representable and again m < c.
		*/

		c = absy - m
		if m < c {
			r = m
		} else if m > c {
			r = -c
		} else {
			/*
			   Here absx is exactly halfway between two multiples of absy,
			   and we need to choose the even multiple. x now has the form

			       absx = n * absy + m

			   for some integer n (recalling that m = 0.5*absy at this point).
			   If n is even we want to return m; if n is odd, we need to
			   return -m.

			   So

			       0.5 * (absx - m) = (n/2) * absy

			   and now reducing modulo absy gives us:

			                                      | m, if n is odd
			       fmod(0.5 * (absx - m), absy) = |
			                                      | 0, if n is even

			   Now m - 2.0 * fmod(...) gives the desired result: m
			   if n is even, -m if m is odd.

			   Note that all steps in fmod(0.5 * (absx - m), absy)
			   will be computed exactly, with no rounding error
			   introduced.
			*/
			// orochi: contracted as clang does (see the header); the
			// product is exact, so this changes nothing.
			r = math.FMA(libm_fmod(0.5*(absx-m), absy), -2.0, m)
		}
		return math.Copysign(1.0, x) * r
	}

	/* Special values. */
	if math.IsNaN(x) {
		return x
	}
	if math.IsNaN(y) {
		return y
	}
	if math.IsInf(x, 0) {
		return Py_NAN
	}
	return x
}

/*
   Various platforms (Solaris, OpenBSD) do nonstandard things for log(0),
   log(-ve), log(NaN).  Here are wrappers for log and log10 that deal with
   special values directly, passing positive non-special values through to
   the system log/log10.
*/

// m_log is log(x) with C99's special cases.
func m_log(ts *ThreadState, x float64) float64 {
	if isfinite(x) {
		if x > 0.0 {
			return libm_log(x)
		}
		ts.errno = EDOM
		if x == 0.0 {
			return math.Inf(-1) /* log(0) = -inf */
		} else {
			return Py_NAN /* log(-ve) = nan */
		}
	} else if math.IsNaN(x) {
		return x /* log(nan) = nan */
	} else if x > 0.0 {
		return x /* log(inf) = inf */
	} else {
		ts.errno = EDOM
		return Py_NAN /* log(-inf) = nan */
	}
}

/*
   log2: log to base 2.

   Uses an algorithm that should:

     (a) produce exact results for powers of 2, and
     (b) give a monotonic log2 (for positive finite floats),
         assuming that the system log is monotonic.
*/

// m_log2 is log2(x) with C99's special cases.
func m_log2(ts *ThreadState, x float64) float64 {
	if !isfinite(x) {
		if math.IsNaN(x) {
			return x /* log2(nan) = nan */
		} else if x > 0.0 {
			return x /* log2(+inf) = +inf */
		} else {
			ts.errno = EDOM
			return Py_NAN /* log2(-inf) = nan, invalid-operation */
		}
	}

	if x > 0.0 {
		return libm_log2(x)
	} else if x == 0.0 {
		ts.errno = EDOM
		return math.Inf(-1) /* log2(0) = -inf, divide-by-zero */
	} else {
		ts.errno = EDOM
		return Py_NAN /* log2(-inf) = nan, invalid-operation */
	}
}

// m_log10 is log10(x) with C99's special cases.
func m_log10(ts *ThreadState, x float64) float64 {
	if isfinite(x) {
		if x > 0.0 {
			return libm_log10(x)
		}
		ts.errno = EDOM
		if x == 0.0 {
			return math.Inf(-1) /* log10(0) = -inf */
		} else {
			return Py_NAN /* log10(-ve) = nan */
		}
	} else if math.IsNaN(x) {
		return x /* log10(nan) = nan */
	} else if x > 0.0 {
		return x /* log10(inf) = inf */
	} else {
		ts.errno = EDOM
		return Py_NAN /* log10(-inf) = nan */
	}
}

const math_gcd__doc__ = "gcd($module, /, *integers)\n" +
	"--\n" +
	"\n" +
	"Greatest Common Divisor."

// math_gcd is the parsing of gcd's arguments that Argument Clinic
// generates.
func math_gcd(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var __clinic_args []Value
	var args_length int

	__clinic_args = args
	args_length = len(args)
	return_value = math_gcd_impl(ts, module, __clinic_args, args_length)

	return return_value
}

/*[clinic input]
math.gcd

    *integers as args: array

Greatest Common Divisor.
[clinic start generated code]*/

func math_gcd_impl(ts *ThreadState, module Value, args []Value, args_length int) Value {
	// Fast-path for the common case: gcd(int, int)
	if args_length == 2 && PyLong_CheckExact(args[0]) && PyLong_CheckExact(args[1]) {
		return _PyLong_GCD(ts, args[0], args[1])
	}

	if args_length == 0 {
		return PyLong_FromLong(0)
	}

	res := PyNumber_Index(ts, args[0])
	if res.IsNULL() {
		return NULL
	}
	if args_length == 1 {
		res = PyNumber_Absolute(ts, res)
		return res
	}

	one := _PyLong_GetOne() // borrowed ref
	for i := 1; i < args_length; i++ {
		x := _PyNumber_Index(ts, args[i])
		if x.IsNULL() {
			return NULL
		}
		if Is(res, one) {
			/* Fast path: just check arguments.
			   It is okay to use identity comparison here. */
			continue
		}
		res = _PyLong_GCD(ts, res, x)
		if res.IsNULL() {
			return NULL
		}
	}
	return res
}

// long_lcm returns the least common multiple of the ints a and b.
func long_lcm(ts *ThreadState, a, b Value) Value {
	var g, m, f, ab Value

	if _PyLong_IsZero(a) || _PyLong_IsZero(b) {
		return PyLong_FromLong(0)
	}
	g = _PyLong_GCD(ts, a, b)
	if g.IsNULL() {
		return NULL
	}
	f = PyNumber_FloorDivide(ts, a, g)
	if f.IsNULL() {
		return NULL
	}
	m = PyNumber_Multiply(ts, f, b)
	if m.IsNULL() {
		return NULL
	}
	ab = PyNumber_Absolute(ts, m)
	return ab
}

const math_lcm__doc__ = "lcm($module, /, *integers)\n" +
	"--\n" +
	"\n" +
	"Least Common Multiple."

// math_lcm is the parsing of lcm's arguments that Argument Clinic
// generates.
func math_lcm(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var __clinic_args []Value
	var args_length int

	__clinic_args = args
	args_length = len(args)
	return_value = math_lcm_impl(ts, module, __clinic_args, args_length)

	return return_value
}

/*[clinic input]
math.lcm

    *integers as args: array

Least Common Multiple.
[clinic start generated code]*/

func math_lcm_impl(ts *ThreadState, module Value, args []Value, args_length int) Value {
	var res, x Value

	if args_length == 0 {
		return PyLong_FromLong(1)
	}
	res = PyNumber_Index(ts, args[0])
	if res.IsNULL() {
		return NULL
	}
	if args_length == 1 {
		res = PyNumber_Absolute(ts, res)
		return res
	}

	zero := _PyLong_GetZero() // borrowed ref
	for i := 1; i < args_length; i++ {
		x = PyNumber_Index(ts, args[i])
		if x.IsNULL() {
			return NULL
		}
		if Is(res, zero) {
			/* Fast path: just check arguments.
			   It is okay to use identity comparison here. */
			continue
		}
		res = long_lcm(ts, res, x)
		if res.IsNULL() {
			return NULL
		}
	}
	return res
}

/* Call is_error when errno != 0, and where x is the result libm
 * returned.  is_error will usually set up an exception and return
 * true (1), but may return false (0) without setting up an exception.
 */

// is_error_value reports whether is_error returns true (1) for the result x
// and the nonzero errno, without its exception. orochi: compiled code
// (aot.go) checks the results of libm through the cores below, which read
// it.
func is_error_value(errno int, x float64) bool {
	return errno != ERANGE || math.Abs(x) >= 1.5
}

func is_error(ts *ThreadState, x float64, raise_edom int) int {
	result := 1 /* presumption of guilt */
	if ts.errno == EDOM {
		if raise_edom != 0 {
			PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		}
	} else if ts.errno == ERANGE {
		/* ANSI C generally requires libm functions to set ERANGE
		 * on overflow, but also generally *allows* them to set
		 * ERANGE on underflow too.  There's no consistency about
		 * the latter across platforms.
		 * Alas, C99 never requires that errno be set.
		 * Here we suppress the underflow errors (libm functions
		 * should return a zero on underflow, and +- HUGE_VAL on
		 * overflow, so testing the result for zero suffices to
		 * distinguish the cases).
		 *
		 * On some platforms (Ubuntu/ia64) it seems that errno can be
		 * set to ERANGE for subnormal results that do *not* underflow
		 * to zero.  So to be safe, we'll ignore ERANGE whenever the
		 * function result is less than 1.5 in absolute value.
		 *
		 * bpo-46018: Changed to 1.5 to ensure underflows in expm1()
		 * are correctly detected, since the function may underflow
		 * toward -1.0 rather than 0.0.
		 */
		if math.Abs(x) < 1.5 {
			result = 0
		} else {
			PyErr_SetString(ts, PyExc_OverflowError,
				"math range error")
		}
	} else {
		/* Unexpected math error */
		PyErr_SetFromErrno(ts, PyExc_ValueError, ts.errno)
	}
	return result
}

/*
   math_1 is used to wrap a libm function f that takes a double
   argument and returns a double.

   The error reporting follows these rules, which are designed to do
   the right thing on C89/C99 platforms and IEEE 754/non IEEE 754
   platforms.

   - a NaN result from non-NaN inputs causes ValueError to be raised
   - an infinite result from finite inputs causes OverflowError to be
     raised if can_overflow is 1, or raises ValueError if can_overflow
     is 0.
   - if the result is finite and errno == EDOM then ValueError is
     raised
   - if the result is finite and nonzero and errno == ERANGE then
     OverflowError is raised

   The last rule is used to catch overflow on platforms which follow
   C89 but for which HUGE_VAL is not an infinity.

   For the majority of one-argument functions these rules are enough
   to ensure that Python's functions behave as specified in 'Annex F'
   of the C99 standard, with the 'invalid' and 'divide-by-zero'
   floating-point exceptions mapping to Python's ValueError and the
   'overflow' floating-point exception mapping to OverflowError.
   math_1 only works for functions that don't have singularities *and*
   the possibility of overflow; fortunately, that covers everything we
   care about right now.
*/

// math_1_value is the computation and the checks of math_1 on the double
// x, without the boxing: the result, and whether math_1 returns it. Where
// ok is false math_1 raises, from x, the result and ts.errno. orochi:
// compiled code (aot.go) calls it. math_1 makes the computation and the
// checks itself, as CPython's does: Go does not inline this function, and
// a call of it would cost each math function that math_1 wraps a call.
func math_1_value(ts *ThreadState, x float64, func_ math_func) (r float64, ok bool) {
	ts.errno = 0
	r = func_(ts, x)
	if math.IsNaN(r) && !math.IsNaN(x) {
		return r, false
	}
	if math.IsInf(r, 0) && isfinite(x) {
		return r, false
	}
	if isfinite(r) && ts.errno != 0 && is_error_value(ts.errno, r) {
		return r, false
	}
	return r, true
}

// math_1 calls func_ on arg as a double. err_msg, a format with one %s
// for repr(x), is the message of the ValueError of a domain error ("" is
// C's NULL: "math domain error").
func math_1(ts *ThreadState, arg Value, func_ math_func, can_overflow int, err_msg string) Value {
	var x, r float64
	x = PyFloat_AsDouble(ts, arg)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	ts.errno = 0
	r = func_(ts, x)
	if math.IsNaN(r) && !math.IsNaN(x) {
		goto domain_err /* domain error */
	}
	if math.IsInf(r, 0) && isfinite(x) {
		if can_overflow != 0 {
			PyErr_SetString(ts, PyExc_OverflowError,
				"math range error") /* overflow */
		} else {
			goto domain_err /* singularity */
		}
		return NULL
	}
	if isfinite(r) && ts.errno != 0 && is_error(ts, r, 1) != 0 {
		/* this branch unnecessary on most platforms */
		return NULL
	}

	return PyFloat_FromDouble(r)

domain_err:
	if err_msg != "" {
		buf, ok := PyOS_double_to_string(ts, x, 'r', 0, Py_DTSF_ADD_DOT_0, nil)
		if ok {
			PyErr_Format(ts, PyExc_ValueError, err_msg, buf)
		}
	} else {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
	}
	return NULL
}

/* variant of math_1, to be used when the function being wrapped is known to
   set errno properly (that is, errno = EDOM for invalid or divide-by-zero,
   errno = ERANGE for overflow). */

// math_1a_value is math_1_value for math_1a.
func math_1a_value(ts *ThreadState, x float64, func_ math_func) (r float64, ok bool) {
	ts.errno = 0
	r = func_(ts, x)
	return r, ts.errno == 0 || !is_error_value(ts.errno, r)
}

// math_1a calls func_ on arg as a double; err_msg is as for math_1.
func math_1a(ts *ThreadState, arg Value, func_ math_func, err_msg string) Value {
	var x, r float64
	x = PyFloat_AsDouble(ts, arg)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	r, ok := math_1a_value(ts, x, func_)
	raise_edom := 1
	if err_msg != "" {
		raise_edom = 0
	}
	if !ok {
		is_error(ts, r, raise_edom)
		if err_msg != "" && ts.errno == EDOM {
			/* exception is not set by is_error() */
			buf, ok := PyOS_double_to_string(ts, x, 'r', 0, Py_DTSF_ADD_DOT_0, nil)
			if ok {
				PyErr_Format(ts, PyExc_ValueError, err_msg, buf)
			}
		}
		return NULL
	}
	return PyFloat_FromDouble(r)
}

/*
   math_2 is used to wrap a libm function f that takes two double
   arguments and returns a double.

   The error reporting follows these rules, which are designed to do
   the right thing on C89/C99 platforms and IEEE 754/non IEEE 754
   platforms.

   - a NaN result from non-NaN inputs causes ValueError to be raised
   - an infinite result from finite inputs causes OverflowError to be
     raised.
   - if the result is finite and errno == EDOM then ValueError is
     raised
   - if the result is finite and nonzero and errno == ERANGE then
     OverflowError is raised

   The last rule is used to catch overflow on platforms which follow
   C89 but for which HUGE_VAL is not an infinity.

   For most two-argument functions (copysign, fmod, hypot, atan2)
   these rules are enough to ensure that Python's functions behave as
   specified in 'Annex F' of the C99 standard, with the 'invalid' and
   'divide-by-zero' floating-point exceptions mapping to Python's
   ValueError and the 'overflow' floating-point exception mapping to
   OverflowError.
*/

// math_2 calls func_ on the two arguments as doubles.
func math_2(ts *ThreadState, args []Value, func_ func(x, y float64) float64, funcname string) Value {
	nargs := len(args)
	var x, y, r float64
	if !_PyArg_CheckPositional(ts, funcname, nargs, 2, 2) {
		return NULL
	}
	x = PyFloat_AsDouble(ts, args[0])
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	y = PyFloat_AsDouble(ts, args[1])
	if y == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	ts.errno = 0
	r = func_(x, y)
	if math.IsNaN(r) {
		if !math.IsNaN(x) && !math.IsNaN(y) {
			ts.errno = EDOM
		} else {
			ts.errno = 0
		}
	} else if math.IsInf(r, 0) {
		if isfinite(x) && isfinite(y) {
			ts.errno = ERANGE
		} else {
			ts.errno = 0
		}
	}
	if ts.errno != 0 && is_error(ts, r, 1) != 0 {
		return NULL
	} else {
		return PyFloat_FromDouble(r)
	}
}

// math_2_value is math_1_value for math_2. orochi: compiled code (aot.go)
// calls it; math_2 makes the computation and the checks itself, as
// CPython's does, since Go does not inline this function.
func math_2_value(ts *ThreadState, x, y float64, func_ func(x, y float64) float64) (r float64, ok bool) {
	ts.errno = 0
	r = func_(x, y)
	if math.IsNaN(r) {
		if !math.IsNaN(x) && !math.IsNaN(y) {
			ts.errno = EDOM
		} else {
			ts.errno = 0
		}
	} else if math.IsInf(r, 0) {
		if isfinite(x) && isfinite(y) {
			ts.errno = ERANGE
		} else {
			ts.errno = 0
		}
	}
	return r, ts.errno == 0 || !is_error_value(ts.errno, r)
}

// The functions that the macros FUNC1, FUNC1D, FUNC1A, FUNC1AD and FUNC2
// define, with their docs.

const math_acos_doc = "acos($module, x, /)\n--\n\n" +
	"Return the arc cosine (measured in radians) of x.\n\n" +
	"The result is between 0 and pi."

// math_acos is FUNC1D(acos, acos, 0, ...).
func math_acos(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_acos), 0,
		"expected a number in range from -1 up to 1, got %s")
}

const math_acosh_doc = "acosh($module, x, /)\n--\n\n" +
	"Return the inverse hyperbolic cosine of x."

// math_acosh is FUNC1D(acosh, acosh, 0, ...).
func math_acosh(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_acosh), 0,
		"expected argument value not less than 1, got %s")
}

const math_asin_doc = "asin($module, x, /)\n--\n\n" +
	"Return the arc sine (measured in radians) of x.\n\n" +
	"The result is between -pi/2 and pi/2."

// math_asin is FUNC1D(asin, asin, 0, ...).
func math_asin(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_asin), 0,
		"expected a number in range from -1 up to 1, got %s")
}

const math_asinh_doc = "asinh($module, x, /)\n--\n\n" +
	"Return the inverse hyperbolic sine of x."

// math_asinh is FUNC1(asinh, asinh, 0, ...).
func math_asinh(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_asinh), 0, "")
}

const math_atan_doc = "atan($module, x, /)\n--\n\n" +
	"Return the arc tangent (measured in radians) of x.\n\n" +
	"The result is between -pi/2 and pi/2."

// math_atan is FUNC1(atan, atan, 0, ...).
func math_atan(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_atan), 0, "")
}

const math_atan2_doc = "atan2($module, y, x, /)\n--\n\n" +
	"Return the arc tangent (measured in radians) of y/x.\n\n" +
	"Unlike atan(y/x), the signs of both x and y are considered."

// math_atan2 is FUNC2(atan2, atan2, ...).
func math_atan2(ts *ThreadState, self Value, args []Value) Value {
	return math_2(ts, args, libm_atan2, "atan2")
}

const math_atanh_doc = "atanh($module, x, /)\n--\n\n" +
	"Return the inverse hyperbolic tangent of x."

// math_atanh is FUNC1D(atanh, atanh, 0, ...).
func math_atanh(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_atanh), 0,
		"expected a number between -1 and 1, got %s")
}

const math_cbrt_doc = "cbrt($module, x, /)\n--\n\n" +
	"Return the cube root of x."

// math_cbrt is FUNC1(cbrt, cbrt, 0, ...).
func math_cbrt(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_cbrt), 0, "")
}

const math_ceil__doc__ = "ceil($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Return the ceiling of x as an Integral.\n" +
	"\n" +
	"This is the smallest integer >= x."

/*[clinic input]
math.ceil

    x as number: object
    /

Return the ceiling of x as an Integral.

This is the smallest integer >= x.
[clinic start generated code]*/

func math_ceil(ts *ThreadState, module, number Value) Value {
	var x float64

	if PyFloat_CheckExact(number) {
		x = PyFloat_AS_DOUBLE(number)
	} else {
		result := _PyObject_MaybeCallSpecialNoArgs(ts, number, _Py_ID.__ceil__)
		if !result.IsNULL() {
			return result
		} else if PyErr_Occurred(ts) != nil {
			return NULL
		}
		x = PyFloat_AsDouble(ts, number)
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return PyLong_FromDouble(ts, math.Ceil(x))
}

const math_copysign_doc = "copysign($module, x, y, /)\n--\n\n" +
	"Return a float with the magnitude (absolute value) of x but the sign of y.\n\n" +
	"On platforms that support signed zeros, copysign(1.0, -0.0)\n" +
	"returns -1.0.\n"

// math_copysign is FUNC2(copysign, copysign, ...).
func math_copysign(ts *ThreadState, self Value, args []Value) Value {
	return math_2(ts, args, math.Copysign, "copysign")
}

const math_cos_doc = "cos($module, x, /)\n--\n\n" +
	"Return the cosine of x (measured in radians)."

// math_cos is FUNC1D(cos, cos, 0, ...).
func math_cos(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_cos_cached, 0,
		"expected a finite input, got %s")
}

const math_cosh_doc = "cosh($module, x, /)\n--\n\n" +
	"Return the hyperbolic cosine of x."

// math_cosh is FUNC1(cosh, cosh, 1, ...).
func math_cosh(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_cosh), 1, "")
}

const math_erf_doc = "erf($module, x, /)\n--\n\n" +
	"Error function at x."

// math_erf is FUNC1A(erf, erf, ...).
func math_erf(ts *ThreadState, self, args Value) Value {
	return math_1a(ts, args, math_func_of(libm_erf), "")
}

const math_erfc_doc = "erfc($module, x, /)\n--\n\n" +
	"Complementary error function at x."

// math_erfc is FUNC1A(erfc, erfc, ...).
func math_erfc(ts *ThreadState, self, args Value) Value {
	return math_1a(ts, args, math_func_of(libm_erfc), "")
}

const math_exp_doc = "exp($module, x, /)\n--\n\n" +
	"Return e raised to the power of x."

// math_exp is FUNC1(exp, exp, 1, ...).
func math_exp(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_exp), 1, "")
}

const math_exp2_doc = "exp2($module, x, /)\n--\n\n" +
	"Return 2 raised to the power of x."

// math_exp2 is FUNC1(exp2, exp2, 1, ...).
func math_exp2(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_exp2), 1, "")
}

const math_expm1_doc = "expm1($module, x, /)\n--\n\n" +
	"Return exp(x)-1.\n\n" +
	"This function avoids the loss of precision involved in the direct " +
	"evaluation of exp(x)-1 for small x."

// math_expm1 is FUNC1(expm1, expm1, 1, ...).
func math_expm1(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_expm1), 1, "")
}

const math_fabs_doc = "fabs($module, x, /)\n--\n\n" +
	"Return the absolute value of the float x."

// math_fabs is FUNC1(fabs, fabs, 0, ...).
func math_fabs(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(math.Abs), 0, "")
}

const math_floor__doc__ = "floor($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Return the floor of x as an Integral.\n" +
	"\n" +
	"This is the largest integer <= x."

/*[clinic input]
math.floor

    x as number: object
    /

Return the floor of x as an Integral.

This is the largest integer <= x.
[clinic start generated code]*/

func math_floor(ts *ThreadState, module, number Value) Value {
	var x float64

	if PyFloat_CheckExact(number) {
		x = PyFloat_AS_DOUBLE(number)
	} else {
		result := _PyObject_MaybeCallSpecialNoArgs(ts, number, _Py_ID.__floor__)
		if !result.IsNULL() {
			return result
		} else if PyErr_Occurred(ts) != nil {
			return NULL
		}
		x = PyFloat_AsDouble(ts, number)
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return PyLong_FromDouble(ts, math.Floor(x))
}

const math_gamma_doc = "gamma($module, x, /)\n--\n\n" +
	"Gamma function at x."

// math_gamma is FUNC1AD(gamma, m_tgamma, ...).
func math_gamma(ts *ThreadState, self, args Value) Value {
	return math_1a(ts, args, m_tgamma,
		"expected a noninteger or positive integer, got %s")
}

const math_lgamma_doc = "lgamma($module, x, /)\n--\n\n" +
	"Natural logarithm of absolute value of Gamma function at x."

// math_lgamma is FUNC1AD(lgamma, m_lgamma, ...).
func math_lgamma(ts *ThreadState, self, args Value) Value {
	return math_1a(ts, args, m_lgamma,
		"expected a noninteger or positive integer, got %s")
}

const math_log1p_doc = "log1p($module, x, /)\n--\n\n" +
	"Return the natural logarithm of 1+x (base e).\n\n" +
	"The result is computed in a way which is accurate for x near zero."

// math_log1p is FUNC1D(log1p, m_log1p, 0, ...).
func math_log1p(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(m_log1p), 0,
		"expected argument value > -1, got %s")
}

const math_remainder_doc = "remainder($module, x, y, /)\n--\n\n" +
	"Difference between x and the closest integer multiple of y.\n\n" +
	"Return x - n*y where n*y is the closest integer multiple of y.\n" +
	"In the case where x is exactly halfway between two multiples of\n" +
	"y, the nearest even value of n is used. The result is always exact."

// math_remainder is FUNC2(remainder, m_remainder, ...).
func math_remainder(ts *ThreadState, self Value, args []Value) Value {
	return math_2(ts, args, m_remainder, "remainder")
}

const math_sin_doc = "sin($module, x, /)\n--\n\n" +
	"Return the sine of x (measured in radians)."

// math_sin is FUNC1D(sin, sin, 0, ...).
func math_sin(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_sin_cached, 0,
		"expected a finite input, got %s")
}

const math_sinh_doc = "sinh($module, x, /)\n--\n\n" +
	"Return the hyperbolic sine of x."

// math_sinh is FUNC1(sinh, sinh, 1, ...).
func math_sinh(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_sinh), 1, "")
}

const math_sqrt_doc = "sqrt($module, x, /)\n--\n\n" +
	"Return the square root of x."

// math_sqrt is FUNC1D(sqrt, sqrt, 0, ...).
func math_sqrt(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_sqrt), 0,
		"expected a nonnegative input, got %s")
}

const math_tan_doc = "tan($module, x, /)\n--\n\n" +
	"Return the tangent of x (measured in radians)."

// math_tan is FUNC1D(tan, tan, 0, ...).
func math_tan(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_tan), 0,
		"expected a finite input, got %s")
}

const math_tanh_doc = "tanh($module, x, /)\n--\n\n" +
	"Return the hyperbolic tangent of x."

// math_tanh is FUNC1(tanh, tanh, 0, ...).
func math_tanh(ts *ThreadState, self, args Value) Value {
	return math_1(ts, args, math_func_of(libm_tanh), 0, "")
}

/* Precision summation function as msum() by Raymond Hettinger in
   <https://code.activestate.com/recipes/393090-binary-floating-point-summation-accurate-to-full-p/>,
   enhanced with the exact partials sum and roundoff from Mark
   Dickinson's post at <http://bugs.python.org/file10357/msum4.py>.
   See those links for more details, proofs and other references.

   Note 1: IEEE 754 floating-point semantics with a rounding mode of
   roundTiesToEven are assumed.

   Note 2: No provision is made for intermediate overflow handling;
   therefore, fsum([1e+308, -1e+308, 1e+308]) returns 1e+308 while
   fsum([1e+308, 1e+308, -1e+308]) raises an OverflowError due to the
   overflow of the first partial sum.

   Note 3: The algorithm has two potential sources of fragility. First, C
   permits arithmetic operations on `double`s to be performed in an
   intermediate format whose range and precision may be greater than those of
   `double` (see for example C99 §5.2.4.2.2, paragraph 8). This can happen for
   example on machines using the now largely historical x87 FPUs. In this case,
   `fsum` can produce incorrect results. If `FLT_EVAL_METHOD` is `0` or `1`, or
   `FLT_EVAL_METHOD` is `2` and `long double` is identical to `double`, then we
   should be safe from this source of errors. Second, an aggressively
   optimizing compiler can re-associate operations so that (for example) the
   statement `yr = hi - x;` is treated as `yr = (x + y) - x` and then
   re-associated as `yr = y + (x - x)`, giving `y = yr` and `lo = 0.0`. That
   re-association would be in violation of the C standard, and should not occur
   except possibly in the presence of unsafe optimizations (e.g., -ffast-math,
   -fassociative-math). Such optimizations should be avoided for this module.

   Note 4: The signature of math.fsum() differs from builtins.sum()
   because the start argument doesn't make sense in the context of
   accurate summation.  Since the partials table is collapsed before
   returning a result, sum(seq2, start=sum(seq1)) may not equal the
   accurate result returned by sum(itertools.chain(seq1, seq2)).
*/

const NUM_PARTIALS = 32 /* initial partials array size, on stack */

/* Extend the partials array p[] by doubling its size. */

// _fsum_realloc doubles the size *m_ptr of the partials *p_ptr, of which
// the first n are in use; it returns non-zero with MemoryError on error.
func _fsum_realloc(ts *ThreadState, p_ptr *[]float64, n int, m_ptr *int) int {
	var v []float64
	m := *m_ptr

	m += m                                       /* double */
	if n < m && uint64(m) < uint64(maxSsize)/8 { // sizeof(double)
		v = make([]float64, m)
		copy(v, (*p_ptr)[:n])
	}
	if v == nil { /* size overflow or no memory */
		PyErr_SetString(ts, PyExc_MemoryError, "math.fsum partials")
		return 1
	}
	*p_ptr = v
	*m_ptr = m
	return 0
}

/* Full precision summation of a sequence of floats.

   def msum(iterable):
       partials = []  # sorted, non-overlapping partial sums
       for x in iterable:
           i = 0
           for y in partials:
               if abs(x) < abs(y):
                   x, y = y, x
               hi = x + y
               lo = y - (hi - x)
               if lo:
                   partials[i] = lo
                   i += 1
               x = hi
           partials[i:] = [x]
       return sum_exact(partials)

   Rounded x+y stored in hi with the roundoff stored in lo.  Together hi+lo
   are exactly equal to x+y.  The inner loop applies hi/lo summation to each
   partial so that the list of partial sums remains exact.

   Sum_exact() adds the partial sums exactly and correctly rounds the final
   result (using the round-half-to-even rule).  The items in partials remain
   non-zero, non-special, non-overlapping and strictly increasing in
   magnitude, but possibly not all having the same sign.

   Depends on IEEE 754 arithmetic guarantees and half-even rounding.
*/

const math_fsum__doc__ = "fsum($module, seq, /)\n" +
	"--\n" +
	"\n" +
	"Return an accurate floating-point sum of values in the iterable seq.\n" +
	"\n" +
	"Assumes IEEE-754 floating-point arithmetic."

/*[clinic input]
math.fsum

    seq: object
    /

Return an accurate floating-point sum of values in the iterable seq.

Assumes IEEE-754 floating-point arithmetic.
[clinic start generated code]*/

func math_fsum(ts *ThreadState, module, seq Value) Value {
	var item, iter, sum Value
	var i, j, n int
	m := NUM_PARTIALS
	var x, y, t float64
	var ps [NUM_PARTIALS]float64
	p := ps[:]
	var xsave, special_sum, inf_sum float64
	var hi, yr, lo float64

	iter = PyObject_GetIter(ts, seq)
	if iter.IsNULL() {
		return NULL
	}

	for { /* for x in iterable */
		var ok bool
		item = PyIter_Next(ts, iter)
		if item.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				goto _fsum_error
			}
			break
		}
		x, ok = ASSIGN_DOUBLE(ts, item)
		if !ok {
			goto error_with_item
		}

		xsave = x
		for i, j = 0, 0; j < n; j++ { /* for y in partials */
			y = p[j]
			if math.Abs(x) < math.Abs(y) {
				t = x
				x = y
				y = t
			}
			hi = x + y
			yr = hi - x
			lo = y - yr
			if lo != 0.0 {
				p[i] = lo
				i++
			}
			x = hi
		}

		n = i /* ps[i:] = [x] */
		if x != 0.0 {
			if !isfinite(x) {
				/* a nonfinite x could arise either as
				   a result of intermediate overflow, or
				   as a result of a nan or inf in the
				   summands */
				if isfinite(xsave) {
					PyErr_SetString(ts, PyExc_OverflowError,
						"intermediate overflow in fsum")
					goto _fsum_error
				}
				if math.IsInf(xsave, 0) {
					inf_sum += xsave
				}
				special_sum += xsave
				/* reset partials */
				n = 0
			} else if n >= m && _fsum_realloc(ts, &p, n, &m) != 0 {
				goto _fsum_error
			} else {
				p[n] = x
				n++
			}
		}
	}

	if special_sum != 0.0 {
		if math.IsNaN(inf_sum) {
			PyErr_SetString(ts, PyExc_ValueError,
				"-inf + inf in fsum")
		} else {
			sum = PyFloat_FromDouble(special_sum)
		}
		goto _fsum_error
	}

	hi = 0.0
	if n > 0 {
		n--
		hi = p[n]
		/* sum_exact(ps, hi) from the top, stop when the sum becomes
		   inexact. */
		for n > 0 {
			x = hi
			n--
			y = p[n]
			hi = x + y
			yr = hi - x
			lo = y - yr
			if lo != 0.0 {
				break
			}
		}
		/* Make half-even rounding work across multiple partials.
		   Needed so that sum([1e-16, 1, 1e16]) will round-up the last
		   digit to two instead of down to zero (the 1e-16 makes the 1
		   slightly closer to two).  With a potential 1 ULP rounding
		   error fixed-up, math.fsum() can guarantee commutativity. */
		if n > 0 && ((lo < 0.0 && p[n-1] < 0.0) ||
			(lo > 0.0 && p[n-1] > 0.0)) {
			y = float64(lo * 2.0)
			x = hi + y
			yr = x - hi
			if y == yr {
				hi = x
			}
		}
	}
	sum = PyFloat_FromDouble(hi)

_fsum_error:
	return sum

error_with_item:
	goto _fsum_error
}

// count_set_bits returns the number of bits set in n.
func count_set_bits(n uint64) uint64 {
	var count uint64
	for n != 0 {
		count++
		n &= n - 1 /* clear least significant bit */
	}
	return count
}

/* Integer square root

Given a nonnegative integer `n`, we want to compute the largest integer
`a` for which `a * a <= n`, or equivalently the integer part of the exact
square root of `n`.

We use an adaptive-precision pure-integer version of Newton's iteration. Given
a positive integer `n`, the algorithm produces at each iteration an integer
approximation `a` to the square root of `n >> s` for some even integer `s`,
with `s` decreasing as the iterations progress. On the final iteration, `s` is
zero and we have an approximation to the square root of `n` itself.

At every step, the approximation `a` is strictly within 1.0 of the true square
root, so we have

    (a - 1)**2 < (n >> s) < (a + 1)**2

After the final iteration, a check-and-correct step is needed to determine
whether `a` or `a - 1` gives the desired integer square root of `n`.

The algorithm is remarkable in its simplicity. There's no need for a
per-iteration check-and-correct step, and termination is straightforward: the
number of iterations is known in advance (it's exactly `floor(log2(log2(n)))`
for `n > 1`). The only tricky part of the correctness proof is in establishing
that the bound `(a - 1)**2 < (n >> s) < (a + 1)**2` is maintained from one
iteration to the next. A sketch of the proof of this is given below.

In addition to the proof sketch, a formal, computer-verified proof
of correctness (using Lean) of an equivalent recursive algorithm can be found
here:

    https://github.com/mdickinson/snippets/blob/master/proofs/isqrt/src/isqrt.lean


Here's Python code equivalent to the C implementation below:

    def isqrt(n):
        """
        Return the integer part of the square root of the input.
        """
        n = operator.index(n)

        if n < 0:
            raise ValueError("isqrt() argument must be nonnegative")
        if n == 0:
            return 0

        c = (n.bit_length() - 1) // 2
        a = 1
        d = 0
        for s in reversed(range(c.bit_length())):
            # Loop invariant: (a-1)**2 < (n >> 2*(c - d)) < (a+1)**2
            e = d
            d = c >> s
            a = (a << d - e - 1) + (n >> 2*c - e - d + 1) // a

        return a - (a*a > n)


Sketch of proof of correctness
------------------------------

The delicate part of the correctness proof is showing that the loop invariant
is preserved from one iteration to the next. That is, just before the line

    a = (a << d - e - 1) + (n >> 2*c - e - d + 1) // a

is executed in the above code, we know that

    (1)  (a - 1)**2 < (n >> 2*(c - e)) < (a + 1)**2.

(since `e` is always the value of `d` from the previous iteration). We must
prove that after that line is executed, we have

    (a - 1)**2 < (n >> 2*(c - d)) < (a + 1)**2

To facilitate the proof, we make some changes of notation. Write `m` for
`n >> 2*(c-d)`, and write `b` for the new value of `a`, so

    b = (a << d - e - 1) + (n >> 2*c - e - d + 1) // a

or equivalently:

    (2)  b = (a << d - e - 1) + (m >> d - e + 1) // a

Then we can rewrite (1) as:

    (3)  (a - 1)**2 < (m >> 2*(d - e)) < (a + 1)**2

and we must show that (b - 1)**2 < m < (b + 1)**2.

From this point on, we switch to mathematical notation, so `/` means exact
division rather than integer division and `^` is used for exponentiation. We
use the `√` symbol for the exact square root. In (3), we can remove the
implicit floor operation to give:

    (4)  (a - 1)^2 < m / 4^(d - e) < (a + 1)^2

Taking square roots throughout (4), scaling by `2^(d-e)`, and rearranging gives

    (5)  0 <= | 2^(d-e)a - √m | < 2^(d-e)

Squaring and dividing through by `2^(d-e+1) a` gives

    (6)  0 <= 2^(d-e-1) a + m / (2^(d-e+1) a) - √m < 2^(d-e-1) / a

We'll show below that `2^(d-e-1) <= a`. Given that, we can replace the
right-hand side of (6) with `1`, and now replacing the central
term `m / (2^(d-e+1) a)` with its floor in (6) gives

    (7) -1 < 2^(d-e-1) a + m // 2^(d-e+1) a - √m < 1

Or equivalently, from (2):

    (7) -1 < b - √m < 1

and rearranging gives that `(b-1)^2 < m < (b+1)^2`, which is what we needed
to prove.

We're not quite done: we still have to prove the inequality `2^(d - e - 1) <=
a` that was used to get line (7) above. From the definition of `c`, we have
`4^c <= n`, which implies

    (8)  4^d <= m

also, since `e == d >> 1`, `d` is at most `2e + 1`, from which it follows
that `2d - 2e - 1 <= d` and hence that

    (9)  4^(2d - 2e - 1) <= m

Dividing both sides by `4^(d - e)` gives

    (10)  4^(d - e - 1) <= m / 4^(d - e)

But we know from (4) that `m / 4^(d-e) < (a + 1)^2`, hence

    (11)  4^(d - e - 1) < (a + 1)^2

Now taking square roots of both sides and observing that both `2^(d-e-1)` and
`a` are integers gives `2^(d - e - 1) <= a`, which is what we needed. This
completes the proof sketch.

*/

/*
   The _approximate_isqrt_tab table provides approximate square roots for
   16-bit integers. For any n in the range 2**14 <= n < 2**16, the value

       a = _approximate_isqrt_tab[(n >> 8) - 64]

   is an approximate square root of n, satisfying (a - 1)**2 < n < (a + 1)**2.

   The table was computed in Python using the expression:

       [min(round(sqrt(256*n + 128)), 255) for n in range(64, 256)]
*/

var _approximate_isqrt_tab = [192]uint8{
	128, 129, 130, 131, 132, 133, 134, 135, 136, 137, 138, 139,
	140, 141, 142, 143, 144, 144, 145, 146, 147, 148, 149, 150,
	151, 151, 152, 153, 154, 155, 156, 156, 157, 158, 159, 160,
	160, 161, 162, 163, 164, 164, 165, 166, 167, 167, 168, 169,
	170, 170, 171, 172, 173, 173, 174, 175, 176, 176, 177, 178,
	179, 179, 180, 181, 181, 182, 183, 183, 184, 185, 186, 186,
	187, 188, 188, 189, 190, 190, 191, 192, 192, 193, 194, 194,
	195, 196, 196, 197, 198, 198, 199, 200, 200, 201, 201, 202,
	203, 203, 204, 205, 205, 206, 206, 207, 208, 208, 209, 210,
	210, 211, 211, 212, 213, 213, 214, 214, 215, 216, 216, 217,
	217, 218, 219, 219, 220, 220, 221, 221, 222, 223, 223, 224,
	224, 225, 225, 226, 227, 227, 228, 228, 229, 229, 230, 230,
	231, 232, 232, 233, 233, 234, 234, 235, 235, 236, 237, 237,
	238, 238, 239, 239, 240, 240, 241, 241, 242, 242, 243, 243,
	244, 244, 245, 246, 246, 247, 247, 248, 248, 249, 249, 250,
	250, 251, 251, 252, 252, 253, 253, 254, 254, 255, 255, 255,
}

/* Approximate square root of a large 64-bit integer.

   Given `n` satisfying `2**62 <= n < 2**64`, return `a`
   satisfying `(a - 1)**2 < n < (a + 1)**2`. */

func _approximate_isqrt(n uint64) uint32 {
	u := uint32(_approximate_isqrt_tab[(n>>56)-64])
	u = (u << 7) + uint32(n>>41)/u
	return (u << 15) + uint32((n>>17)/uint64(u))
}

const math_isqrt__doc__ = "isqrt($module, n, /)\n" +
	"--\n" +
	"\n" +
	"Return the integer part of the square root of the input."

/*[clinic input]
math.isqrt

    n: object
    /

Return the integer part of the square root of the input.
[clinic start generated code]*/

func math_isqrt(ts *ThreadState, module, n Value) Value {
	var a_too_large, c_bit_length int
	var c, d int64
	var m uint64
	var u uint32
	var a, b Value

	n = _PyNumber_Index(ts, n)
	if n.IsNULL() {
		return NULL
	}

	if _PyLong_IsNegative(n) {
		PyErr_SetString(ts,
			PyExc_ValueError,
			"isqrt() argument must be nonnegative")
		goto error
	}
	if _PyLong_IsZero(n) {
		return PyLong_FromLong(0)
	}

	/* c = (n.bit_length() - 1) // 2 */
	c = _PyLong_NumBits(n)
	c = (c - 1) / 2

	/* Fast path: if c <= 31 then n < 2**64 and we can compute directly with a
	   fast, almost branch-free algorithm. */
	if c <= 31 {
		shift := 31 - int(c)
		m = PyLong_AsUnsignedLongLong(ts, n)
		if m == math.MaxUint64 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		u = _approximate_isqrt(m<<(2*shift)) >> shift
		if uint64(u)*uint64(u) > m {
			u--
		}
		return PyLong_FromUnsignedLong(uint64(u))
	}

	/* Slow path: n >= 2**64. We perform the first five iterations in C integer
	   arithmetic, then switch to using Python long integers. */

	/* From n >= 2**64 it follows that c.bit_length() >= 6. */
	c_bit_length = 6
	for (c >> c_bit_length) > 0 {
		c_bit_length++
	}

	/* Initialise d and a. */
	d = c >> (c_bit_length - 5)
	b = _PyLong_Rshift(ts, n, 2*c-62)
	if b.IsNULL() {
		goto error
	}
	m = PyLong_AsUnsignedLongLong(ts, b)
	if m == math.MaxUint64 && PyErr_Occurred(ts) != nil {
		goto error
	}
	u = _approximate_isqrt(m) >> (31 - d)
	a = PyLong_FromUnsignedLong(uint64(u))

	for s := c_bit_length - 6; s >= 0; s-- {
		var q Value
		e := d

		d = c >> s

		/* q = (n >> 2*c - e - d + 1) // a */
		q = _PyLong_Rshift(ts, n, 2*c-d-e+1)
		if q.IsNULL() {
			goto error
		}
		q = PyNumber_FloorDivide(ts, q, a)
		if q.IsNULL() {
			goto error
		}

		/* a = (a << d - 1 - e) + q */
		a = _PyLong_Lshift(ts, a, d-1-e)
		if a.IsNULL() {
			goto error
		}
		a = PyNumber_Add(ts, a, q)
		if a.IsNULL() {
			goto error
		}
	}

	/* The correct result is either a or a - 1. Figure out which, and
	   decrement a if necessary. */

	/* a_too_large = n < a * a */
	b = PyNumber_Multiply(ts, a, a)
	if b.IsNULL() {
		goto error
	}
	a_too_large = PyObject_RichCompareBool(ts, n, b, Py_LT)
	if a_too_large == -1 {
		goto error
	}

	if a_too_large != 0 {
		a = PyNumber_Subtract(ts, a, _PyLong_GetOne())
	}
	return a

error:
	return NULL
}

/* Divide-and-conquer factorial algorithm
 *
 * Based on the formula and pseudo-code provided at:
 * http://www.luschny.de/math/factorial/binarysplitfact.html
 *
 * Faster algorithms exist, but they're more complicated and depend on
 * a fast prime factorization algorithm.
 *
 * Notes on the algorithm
 * ----------------------
 *
 * factorial(n) is written in the form 2**k * m, with m odd.  k and m are
 * computed separately, and then combined using a left shift.
 *
 * The function factorial_odd_part computes the odd part m (i.e., the greatest
 * odd divisor) of factorial(n), using the formula:
 *
 *   factorial_odd_part(n) =
 *
 *        product_{i >= 0} product_{0 < j <= n / 2**i, j odd} j
 *
 * Example: factorial_odd_part(20) =
 *
 *        (1) *
 *        (1) *
 *        (1 * 3 * 5) *
 *        (1 * 3 * 5 * 7 * 9) *
 *        (1 * 3 * 5 * 7 * 9 * 11 * 13 * 15 * 17 * 19)
 *
 * Here i goes from large to small: the first term corresponds to i=4 (any
 * larger i gives an empty product), and the last term corresponds to i=0.
 * Each term can be computed from the last by multiplying by the extra odd
 * numbers required: e.g., to get from the penultimate term to the last one,
 * we multiply by (11 * 13 * 15 * 17 * 19).
 *
 * To see a hint of why this formula works, here are the same numbers as above
 * but with the even parts (i.e., the appropriate powers of 2) included.  For
 * each subterm in the product for i, we multiply that subterm by 2**i:
 *
 *   factorial(20) =
 *
 *        (16) *
 *        (8) *
 *        (4 * 12 * 20) *
 *        (2 * 6 * 10 * 14 * 18) *
 *        (1 * 3 * 5 * 7 * 9 * 11 * 13 * 15 * 17 * 19)
 *
 * The factorial_partial_product function computes the product of all odd j in
 * range(start, stop) for given start and stop.  It's used to compute the
 * partial products like (11 * 13 * 15 * 17 * 19) in the example above.  It
 * operates recursively, repeatedly splitting the range into two roughly equal
 * pieces until the subranges are small enough to be computed using only C
 * integer arithmetic.
 *
 * The two-valuation k (i.e., the exponent of the largest power of 2 dividing
 * the factorial) is computed independently in the main math_factorial
 * function.  By standard results, its value is:
 *
 *    two_valuation = n//2 + n//4 + n//8 + ....
 *
 * It can be shown (e.g., by complete induction on n) that two_valuation is
 * equal to n - count_set_bits(n), where count_set_bits(n) gives the number of
 * '1'-bits in the binary expansion of n.
 */

/* factorial_partial_product: Compute product(range(start, stop, 2)) using
 * divide and conquer.  Assumes start and stop are odd and stop > start.
 * max_bits must be >= bit_length(stop - 2). */

func factorial_partial_product(ts *ThreadState, start, stop, max_bits uint64) Value {
	const SIZEOF_LONG = 8
	var midpoint, num_operands uint64
	var left, right, result Value

	/* If the return value will fit an unsigned long, then we can
	 * multiply in a tight, fast loop where each multiply is O(1).
	 * Compute an upper bound on the number of bits required to store
	 * the answer.
	 *
	 * Storing some integer z requires floor(lg(z))+1 bits, which is
	 * conveniently the value returned by bit_length(z).  The
	 * product x*y will require at most
	 * bit_length(x) + bit_length(y) bits to store, based
	 * on the idea that lg product = lg x + lg y.
	 *
	 * We know that stop - 2 is the largest number to be multiplied.  From
	 * there, we have: bit_length(answer) <= num_operands *
	 * bit_length(stop - 2)
	 */

	num_operands = (stop - start) / 2
	/* The "num_operands <= 8 * SIZEOF_LONG" check guards against the
	 * unlikely case of an overflow in num_operands * max_bits. */
	if num_operands <= 8*SIZEOF_LONG &&
		num_operands*max_bits <= 8*SIZEOF_LONG {
		var j, total uint64
		for total, j = start, start+2; j < stop; j += 2 {
			total *= j
		}
		return PyLong_FromUnsignedLong(total)
	}

	// orochi: the interrupt of the Run and the memory limit (_Py_CheckVisit)
	// stop the products of small ints, of which a large n has very many.
	if _Py_CheckVisit(ts) != 0 {
		return NULL
	}

	/* find midpoint of range(start, stop), rounded up to next odd number. */
	midpoint = (start + num_operands) | 1
	left = factorial_partial_product(ts, start, midpoint,
		uint64(_Py_bit_length(midpoint-2)))
	if left.IsNULL() {
		goto error
	}
	right = factorial_partial_product(ts, midpoint, stop, max_bits)
	if right.IsNULL() {
		goto error
	}
	result = PyNumber_Multiply(ts, left, right)

error:
	return result
}

/* factorial_odd_part:  compute the odd part of factorial(n). */

func factorial_odd_part(ts *ThreadState, n uint64) Value {
	var i int
	var v, lower, upper uint64
	var partial, tmp, inner, outer Value

	inner = PyLong_FromLong(1)
	outer = inner

	upper = 3
	for i = _Py_bit_length(n) - 2; i >= 0; i-- {
		v = n >> i
		if v <= 2 {
			continue
		}
		lower = upper
		/* (v + 1) | 1 = least odd integer strictly larger than n / 2**i */
		upper = (v + 1) | 1
		/* Here inner is the product of all odd integers j in the range (0,
		   n/2**(i+1)].  The factorial_partial_product call below gives the
		   product of all odd integers j in the range (n/2**(i+1), n/2**i]. */
		partial = factorial_partial_product(ts, lower, upper, uint64(_Py_bit_length(upper-2)))
		/* inner *= partial */
		if partial.IsNULL() {
			goto error
		}
		tmp = PyNumber_Multiply(ts, inner, partial)
		if tmp.IsNULL() {
			goto error
		}
		inner = tmp
		/* Now inner is the product of all odd integers j in the range (0,
		   n/2**i], giving the inner product in the formula above. */

		/* outer *= inner; */
		tmp = PyNumber_Multiply(ts, outer, inner)
		if tmp.IsNULL() {
			goto error
		}
		outer = tmp
	}
	return outer

error:
	return NULL
}

/* Lookup table for small factorial values */

var SmallFactorials = [...]uint64{
	1, 1, 2, 6, 24, 120, 720, 5040, 40320,
	362880, 3628800, 39916800, 479001600,
	// SIZEOF_LONG >= 8
	6227020800, 87178291200, 1307674368000,
	20922789888000, 355687428096000, 6402373705728000,
	121645100408832000, 2432902008176640000,
}

const math_factorial__doc__ = "factorial($module, n, /)\n" +
	"--\n" +
	"\n" +
	"Find n!."

/*[clinic input]
math.factorial

    n as arg: object
    /

Find n!.
[clinic start generated code]*/

func math_factorial(ts *ThreadState, module, arg Value) Value {
	var x, two_valuation int64
	var overflow int
	var result, odd_part Value

	// orochi: PyLong_AsLongLongAndOverflow, as C's long is long long on
	// orochi's targets (and that one takes __index__ objects).
	x, overflow = PyLong_AsLongLongAndOverflow(ts, arg)
	if x == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	} else if overflow == 1 {
		PyErr_Format(ts, PyExc_OverflowError,
			"factorial() argument should not exceed %ld",
			int64(math.MaxInt64)) // LONG_MAX
		return NULL
	} else if overflow == -1 || x < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"factorial() not defined for negative values")
		return NULL
	}

	/* use lookup table if x is small */
	if x < int64(len(SmallFactorials)) {
		return PyLong_FromUnsignedLong(SmallFactorials[x])
	}

	/* else express in the form odd_part * 2**two_valuation, and compute as
	   odd_part << two_valuation. */
	odd_part = factorial_odd_part(ts, uint64(x))
	if odd_part.IsNULL() {
		return NULL
	}
	two_valuation = x - int64(count_set_bits(uint64(x)))
	result = _PyLong_Lshift(ts, odd_part, two_valuation)
	return result
}

const math_trunc__doc__ = "trunc($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Truncates the Real x to the nearest Integral toward 0.\n" +
	"\n" +
	"Uses the __trunc__ magic method."

/*[clinic input]
math.trunc

    x: object
    /

Truncates the Real x to the nearest Integral toward 0.

Uses the __trunc__ magic method.
[clinic start generated code]*/

func math_trunc(ts *ThreadState, module, x Value) Value {
	if PyFloat_CheckExact(x) {
		return PyFloat_Type.NbInt(ts, x)
	}

	result := _PyObject_MaybeCallSpecialNoArgs(ts, x, _Py_ID.__trunc__)
	if !result.IsNULL() {
		return result
	} else if PyErr_Occurred(ts) == nil {
		PyErr_Format(ts, PyExc_TypeError,
			"type %.100s doesn't define __trunc__ method",
			Py_TYPE(x).TpName)
	}
	return NULL
}

const math_frexp__doc__ = "frexp($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Return the mantissa and exponent of x, as pair (m, e).\n" +
	"\n" +
	"If x is a finite nonzero number, then m is a float with\n" +
	"0.5 <= abs(m) < 1.0 and an integer e is such that\n" +
	"x == m * 2**e exactly.  Else, return (x, 0)."

// math_frexp is the parsing of frexp's argument that Argument Clinic
// generates.
func math_frexp(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var x float64

	if PyFloat_CheckExact(arg) {
		x = PyFloat_AS_DOUBLE(arg)
	} else {
		x = PyFloat_AsDouble(ts, arg)
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = math_frexp_impl(ts, module, x)

exit:
	return return_value
}

/*[clinic input]
math.frexp

    x: double
    /

Return the mantissa and exponent of x, as pair (m, e).

If x is a finite nonzero number, then m is a float with
0.5 <= abs(m) < 1.0 and an integer e is such that
x == m * 2**e exactly.  Else, return (x, 0).
[clinic start generated code]*/

func math_frexp_impl(ts *ThreadState, module Value, x float64) Value {
	var i int
	/* deal with special cases directly, to sidestep platform
	   differences */
	if math.IsNaN(x) || math.IsInf(x, 0) || x == 0 {
		i = 0
	} else {
		x, i = math.Frexp(x)
	}
	return PyTuple_Pack(PyFloat_FromDouble(x), PyLong_FromLong(int64(i)))
}

const math_ldexp__doc__ = "ldexp($module, x, i, /)\n" +
	"--\n" +
	"\n" +
	"Return x * (2**i).\n" +
	"\n" +
	"This is essentially the inverse of frexp()."

// math_ldexp is the parsing of ldexp's arguments that Argument Clinic
// generates.
func math_ldexp(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var x float64
	var i Value

	if !_PyArg_CheckPositional(ts, "ldexp", nargs, 2, 2) {
		goto exit
	}
	if PyFloat_CheckExact(args[0]) {
		x = PyFloat_AS_DOUBLE(args[0])
	} else {
		x = PyFloat_AsDouble(ts, args[0])
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	i = args[1]
	return_value = math_ldexp_impl(ts, module, x, i)

exit:
	return return_value
}

/*[clinic input]
math.ldexp

    x: double
    i: object
    /

Return x * (2**i).

This is essentially the inverse of frexp().
[clinic start generated code]*/

func math_ldexp_impl(ts *ThreadState, module Value, x float64, i Value) Value {
	const INT_MAX, INT_MIN = math.MaxInt32, math.MinInt32
	var r float64
	var exp int64
	var overflow int

	if PyLong_Check(i) {
		/* on overflow, replace exponent with either LONG_MAX
		   or LONG_MIN, depending on the sign. */
		exp, overflow = PyLong_AsLongAndOverflow(i)
		if exp == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if overflow != 0 {
			if overflow < 0 {
				exp = math.MinInt64 // LONG_MIN
			} else {
				exp = math.MaxInt64 // LONG_MAX
			}
		}
	} else {
		PyErr_SetString(ts, PyExc_TypeError,
			"Expected an int as second argument to ldexp.")
		return NULL
	}

	if x == 0. || !isfinite(x) {
		/* NaNs, zeros and infinities are returned unchanged */
		r = x
		ts.errno = 0
	} else if exp > INT_MAX {
		/* overflow */
		r = math.Copysign(math.Inf(1), x)
		ts.errno = ERANGE
	} else if exp < INT_MIN {
		/* underflow to +-0 */
		r = math.Copysign(0., x)
		ts.errno = 0
	} else {
		ts.errno = 0
		r = math.Ldexp(x, int(exp))
		if math.IsInf(r, 0) {
			ts.errno = ERANGE
		}
	}

	if ts.errno != 0 && is_error(ts, r, 1) != 0 {
		return NULL
	}
	return PyFloat_FromDouble(r)
}

const math_modf__doc__ = "modf($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Return the fractional and integer parts of x.\n" +
	"\n" +
	"Both results carry the sign of x and are floats."

// math_modf is the parsing of modf's argument that Argument Clinic
// generates.
func math_modf(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var x float64

	if PyFloat_CheckExact(arg) {
		x = PyFloat_AS_DOUBLE(arg)
	} else {
		x = PyFloat_AsDouble(ts, arg)
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = math_modf_impl(ts, module, x)

exit:
	return return_value
}

/*[clinic input]
math.modf

    x: double
    /

Return the fractional and integer parts of x.

Both results carry the sign of x and are floats.
[clinic start generated code]*/

func math_modf_impl(ts *ThreadState, module Value, x float64) Value {
	var y float64
	/* some platforms don't do the right thing for NaNs and
	   infinities, so we take care of special cases directly. */
	if math.IsInf(x, 0) {
		return PyTuple_Pack(PyFloat_FromDouble(math.Copysign(0., x)), PyFloat_FromDouble(x))
	} else if math.IsNaN(x) {
		return PyTuple_Pack(PyFloat_FromDouble(x), PyFloat_FromDouble(x))
	}

	y, x = math.Modf(x)
	return PyTuple_Pack(PyFloat_FromDouble(x), PyFloat_FromDouble(y))
}

/* A decent logarithm is easy to compute even for huge ints, but libm can't
   do that by itself -- loghelper can.  func is log or log10, and name is
   "log" or "log10".  Note that overflow of the result isn't possible: an int
   can contain no more than INT_MAX * SHIFT bits, so has value certainly less
   than 2**(2**64 * 2**16) == 2**2**80, and log2 of that is 2**80, which is
   small enough to fit in an IEEE single.  log and log10 are even smaller.
   However, intermediate overflow is possible for an int if the number of bits
   in that int is larger than PY_SSIZE_T_MAX. */

func loghelper(ts *ThreadState, arg Value, func_ math_func) Value {
	/* If it is int, do it ourselves. */
	if PyLong_Check(arg) {
		var x, result float64
		var e int64

		/* Negative or zero inputs give a ValueError. */
		if !_PyLong_IsPositive(arg) {
			/* The input can be an arbitrary large integer, so we
			   don't include it's value in the error message. */
			PyErr_SetString(ts, PyExc_ValueError,
				"expected a positive input")
			return NULL
		}

		x = PyLong_AsDouble(ts, arg)
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			if !PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
				return NULL
			}
			/* Here the conversion to double overflowed, but it's possible
			   to compute the log anyway.  Clear the exception and continue. */
			PyErr_Clear(ts)
			x = _PyLong_Frexp(arg, &e)
			/* Value is ~= x * 2**e, so the log ~= log(x) + log(2) * e. */
			// orochi: func(x) + func(2.0) * e, contracted as clang does
			// (see the header). clang also folds func(2.0) into a
			// constant, the correctly rounded log(2) or log10(2), which
			// is what libm.go's functions return.
			result = math.FMA(func_(ts, 2.0), float64(e), func_(ts, x))
		} else {
			/* Successfully converted x to a double. */
			result = func_(ts, x)
		}
		return PyFloat_FromDouble(result)
	}

	/* Else let libm handle it by itself. */
	return math_1(ts, arg, func_, 0, "expected a positive input, got %s")
}

/* AC: cannot convert yet, see gh-102839 and gh-89381, waiting
   for support of multiple signatures */

// math_log is log(x[, base]).
func math_log(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var num, den Value
	var ans Value

	if !_PyArg_CheckPositional(ts, "log", nargs, 1, 2) {
		return NULL
	}

	num = loghelper(ts, args[0], m_log)
	if num.IsNULL() || nargs == 1 {
		return num
	}

	den = loghelper(ts, args[1], m_log)
	if den.IsNULL() {
		return NULL
	}

	ans = PyNumber_TrueDivide(ts, num, den)
	return ans
}

const math_log_doc = "log(x, [base=math.e])\n" +
	"Return the logarithm of x to the given base.\n\n" +
	"If the base is not specified, returns the natural logarithm (base e) of x."

const math_log2__doc__ = "log2($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Return the base 2 logarithm of x."

/*[clinic input]
math.log2

    x: object
    /

Return the base 2 logarithm of x.
[clinic start generated code]*/

func math_log2(ts *ThreadState, module, x Value) Value {
	return loghelper(ts, x, m_log2)
}

const math_log10__doc__ = "log10($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Return the base 10 logarithm of x."

/*[clinic input]
math.log10

    x: object
    /

Return the base 10 logarithm of x.
[clinic start generated code]*/

func math_log10(ts *ThreadState, module, x Value) Value {
	return loghelper(ts, x, m_log10)
}

const math_fma__doc__ = "fma($module, x, y, z, /)\n" +
	"--\n" +
	"\n" +
	"Fused multiply-add operation.\n" +
	"\n" +
	"Compute (x * y) + z with a single round."

// math_fma is the parsing of fma's arguments that Argument Clinic
// generates.
func math_fma(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var x, y, z float64

	if !_PyArg_CheckPositional(ts, "fma", nargs, 3, 3) {
		goto exit
	}
	if PyFloat_CheckExact(args[0]) {
		x = PyFloat_AS_DOUBLE(args[0])
	} else {
		x = PyFloat_AsDouble(ts, args[0])
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if PyFloat_CheckExact(args[1]) {
		y = PyFloat_AS_DOUBLE(args[1])
	} else {
		y = PyFloat_AsDouble(ts, args[1])
		if y == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if PyFloat_CheckExact(args[2]) {
		z = PyFloat_AS_DOUBLE(args[2])
	} else {
		z = PyFloat_AsDouble(ts, args[2])
		if z == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = math_fma_impl(ts, module, x, y, z)

exit:
	return return_value
}

/*[clinic input]
math.fma

    x: double
    y: double
    z: double
    /

Fused multiply-add operation.

Compute (x * y) + z with a single round.
[clinic start generated code]*/

func math_fma_impl(ts *ThreadState, module Value, x, y, z float64) Value {
	r := libm_fma(x, y, z)

	/* Fast path: if we got a finite result, we're done. */
	if isfinite(r) {
		return PyFloat_FromDouble(r)
	}

	/* Non-finite result. Raise an exception if appropriate, else return r. */
	if math.IsNaN(r) {
		if !math.IsNaN(x) && !math.IsNaN(y) && !math.IsNaN(z) {
			/* NaN result from non-NaN inputs. */
			PyErr_SetString(ts, PyExc_ValueError, "invalid operation in fma")
			return NULL
		}
	} else if isfinite(x) && isfinite(y) && isfinite(z) {
		/* Infinite result from finite inputs. */
		PyErr_SetString(ts, PyExc_OverflowError, "overflow in fma")
		return NULL
	}

	return PyFloat_FromDouble(r)
}

const math_fmod__doc__ = "fmod($module, x, y, /)\n" +
	"--\n" +
	"\n" +
	"Return fmod(x, y), according to platform C.\n" +
	"\n" +
	"x % y may differ."

// math_fmod is the parsing of fmod's arguments that Argument Clinic
// generates.
func math_fmod(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var x, y float64

	if !_PyArg_CheckPositional(ts, "fmod", nargs, 2, 2) {
		goto exit
	}
	if PyFloat_CheckExact(args[0]) {
		x = PyFloat_AS_DOUBLE(args[0])
	} else {
		x = PyFloat_AsDouble(ts, args[0])
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if PyFloat_CheckExact(args[1]) {
		y = PyFloat_AS_DOUBLE(args[1])
	} else {
		y = PyFloat_AsDouble(ts, args[1])
		if y == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = math_fmod_impl(ts, module, x, y)

exit:
	return return_value
}

/*[clinic input]
math.fmod

    x: double
    y: double
    /

Return fmod(x, y), according to platform C.

x % y may differ.
[clinic start generated code]*/

func math_fmod_impl(ts *ThreadState, module Value, x, y float64) Value {
	var r float64
	/* fmod(x, +/-Inf) returns x for finite x. */
	if math.IsInf(y, 0) && isfinite(x) {
		return PyFloat_FromDouble(x)
	}
	ts.errno = 0
	r = libm_fmod(x, y)
	if math.IsNaN(r) {
		if !math.IsNaN(x) && !math.IsNaN(y) {
			ts.errno = EDOM
		} else {
			ts.errno = 0
		}
	}
	if ts.errno != 0 && is_error(ts, r, 1) != 0 {
		return NULL
	} else {
		return PyFloat_FromDouble(r)
	}
}

// math_fmod_value is math_1_value for math_fmod_impl. orochi: compiled
// code (aot.go) calls it; math_fmod_impl makes the computation and the
// checks itself, as CPython's does, since Go does not inline this function.
func math_fmod_value(ts *ThreadState, x, y float64) (r float64, ok bool) {
	/* fmod(x, +/-Inf) returns x for finite x. */
	if math.IsInf(y, 0) && isfinite(x) {
		return x, true
	}
	ts.errno = 0
	r = libm_fmod(x, y)
	if math.IsNaN(r) {
		if !math.IsNaN(x) && !math.IsNaN(y) {
			ts.errno = EDOM
		} else {
			ts.errno = 0
		}
	}
	return r, ts.errno == 0 || !is_error_value(ts.errno, r)
}

/*
Given a *vec* of values, compute the vector norm:

    sqrt(sum(x ** 2 for x in vec))

The *max* variable should be equal to the largest fabs(x).
The *n* variable is the length of *vec*.
If n==0, then *max* should be 0.0.
If an infinity is present in the vec, *max* should be INF.
The *found_nan* variable indicates whether some member of
the *vec* is a NaN.

To avoid overflow/underflow and to achieve high accuracy giving results
that are almost always correctly rounded, four techniques are used:

* lossless scaling using a power-of-two scaling factor
* accurate squaring using Veltkamp-Dekker splitting [1]
  or an equivalent with an fma() call
* compensated summation using a variant of the Neumaier algorithm [2]
* differential correction of the square root [3]

The usual presentation of the Neumaier summation algorithm has an
expensive branch depending on which operand has the larger
magnitude.  We avoid this cost by arranging the calculation so that
fabs(csum) is always as large as fabs(x).

To establish the invariant, *csum* is initialized to 1.0 which is
always larger than x**2 after scaling or after division by *max*.
After the loop is finished, the initial 1.0 is subtracted out for a
net zero effect on the final sum.  Since *csum* will be greater than
1.0, the subtraction of 1.0 will not cause fractional digits to be
dropped from *csum*.

To get the full benefit from compensated summation, the largest
addend should be in the range: 0.5 <= |x| <= 1.0.  Accordingly,
scaling or division by *max* should not be skipped even if not
otherwise needed to prevent overflow or loss of precision.

The assertion that hi*hi <= 1.0 is a bit subtle.  Each vector element
gets scaled to a magnitude below 1.0.  The Veltkamp-Dekker splitting
algorithm gives a *hi* value that is correctly rounded to half
precision.  When a value at or below 1.0 is correctly rounded, it
never goes above 1.0.  And when values at or below 1.0 are squared,
they remain at or below 1.0, thus preserving the summation invariant.

Another interesting assertion is that csum+lo*lo == csum. In the loop,
each scaled vector element has a magnitude less than 1.0.  After the
Veltkamp split, *lo* has a maximum value of 2**-27.  So the maximum
value of *lo* squared is 2**-54.  The value of ulp(1.0)/2.0 is 2**-53.
Given that csum >= 1.0, we have:
    lo**2 <= 2**-54 < 2**-53 == 1/2*ulp(1.0) <= ulp(csum)/2
Since lo**2 is less than 1/2 ulp(csum), we have csum+lo*lo == csum.

To minimize loss of information during the accumulation of fractional
values, each term has a separate accumulator.  This also breaks up
sequential dependencies in the inner loop so the CPU can maximize
floating-point throughput. [4]  On an Apple M1 Max, hypot(*vec)
takes only 3.33 µsec when len(vec) == 1000.

The square root differential correction is needed because a
correctly rounded square root of a correctly rounded sum of
squares can still be off by as much as one ulp.

The differential correction starts with a value *x* that is
the difference between the square of *h*, the possibly inaccurately
rounded square root, and the accurately computed sum of squares.
The correction is the first order term of the Maclaurin series
expansion of sqrt(h**2 + x) == h + x/(2*h) + O(x**2). [5]

Essentially, this differential correction is equivalent to one
refinement step in Newton's divide-and-average square root
algorithm, effectively doubling the number of accurate bits.
This technique is used in Dekker's SQRT2 algorithm and again in
Borges' ALGORITHM 4 and 5.

The hypot() function is faithfully rounded (less than 1 ulp error)
and usually correctly rounded (within 1/2 ulp).  The squaring
step is exact.  The Neumaier summation computes as if in doubled
precision (106 bits) and has the advantage that its input squares
are non-negative so that the condition number of the sum is one.
The square root with a differential correction is likewise computed
as if in doubled precision.

For n <= 1000, prior to the final addition that rounds the overall
result, the internal accuracy of "h" together with its correction of
"x / (2.0 * h)" is at least 100 bits. [6] Also, hypot() was tested
against a Decimal implementation with prec=300.  After 100 million
trials, no incorrectly rounded examples were found.  In addition,
perfect commutativity (all permutations are exactly equal) was
verified for 1 billion random inputs with n=5. [7]

References:

1. Veltkamp-Dekker splitting: http://csclub.uwaterloo.ca/~pbarfuss/dekker1971.pdf
2. Compensated summation:  http://www.ti3.tu-harburg.de/paper/rump/Ru08b.pdf
3. Square root differential correction:  https://arxiv.org/pdf/1904.09481.pdf
4. Data dependency graph:  https://bugs.python.org/file49439/hypot.png
5. https://www.wolframalpha.com/input/?i=Maclaurin+series+sqrt%28h**2+%2B+x%29+at+x%3D0
6. Analysis of internal accuracy:  https://bugs.python.org/file49484/best_frac.py
7. Commutativity test:  https://bugs.python.org/file49448/test_hypot_commutativity.py

*/

func vector_norm(n int, vec []float64, max float64, found_nan int) float64 {
	const DBL_MIN = 0x1p-1022
	var x, h, scale, frac1, frac2 float64
	csum := 1.0
	var pr, sm DoubleLength
	var max_e int

	if math.IsInf(max, 0) {
		return max
	}
	if found_nan != 0 {
		return Py_NAN
	}
	if max == 0.0 || n <= 1 {
		return max
	}
	_, max_e = math.Frexp(max)
	if max_e < -1023 {
		/* When max_e < -1023, ldexp(1.0, -max_e) would overflow. */
		for i := 0; i < n; i++ {
			vec[i] /= DBL_MIN // convert subnormals to normals
		}
		return DBL_MIN * vector_norm(n, vec, max/DBL_MIN, found_nan)
	}
	scale = math.Ldexp(1.0, -max_e)
	for i := 0; i < n; i++ {
		x = vec[i]
		x *= scale                    // lossless scaling
		pr = dl_mul(x, x)             // lossless squaring
		sm = dl_fast_sum(csum, pr.hi) // lossless addition
		csum = sm.hi
		frac1 += pr.lo // lossy addition
		frac2 += sm.lo // lossy addition
	}
	h = libm_sqrt(csum - 1.0 + (frac1 + frac2))
	pr = dl_mul(-h, h)
	sm = dl_fast_sum(csum, pr.hi)
	csum = sm.hi
	frac1 += pr.lo
	frac2 += sm.lo
	x = csum - 1.0 + (frac1 + frac2)
	h += x / (2.0 * h) // differential correction
	return h / scale
}

const NUM_STACK_ELEMS = 16

const math_dist__doc__ = "dist($module, p, q, /)\n" +
	"--\n" +
	"\n" +
	"Return the Euclidean distance between two points p and q.\n" +
	"\n" +
	"The points should be specified as sequences (or iterables) of\n" +
	"coordinates.  Both inputs must have the same dimension.\n" +
	"\n" +
	"Roughly equivalent to:\n" +
	"    sqrt(sum((px - qx) ** 2.0 for px, qx in zip(p, q)))"

// math_dist is the parsing of dist's arguments that Argument Clinic
// generates.
func math_dist(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var p, q Value

	if !_PyArg_CheckPositional(ts, "dist", nargs, 2, 2) {
		goto exit
	}
	p = args[0]
	q = args[1]
	return_value = math_dist_impl(ts, module, p, q)

exit:
	return return_value
}

/*[clinic input]
math.dist

    p: object
    q: object
    /

Return the Euclidean distance between two points p and q.

The points should be specified as sequences (or iterables) of
coordinates.  Both inputs must have the same dimension.

Roughly equivalent to:
    sqrt(sum((px - qx) ** 2.0 for px, qx in zip(p, q)))
[clinic start generated code]*/

func math_dist_impl(ts *ThreadState, module, p, q Value) Value {
	var item Value
	max := 0.0
	var x, px, qx, result float64
	var i, m, n int
	found_nan := 0
	var diffs_on_stack [NUM_STACK_ELEMS]float64
	diffs := diffs_on_stack[:]

	if !PyTuple_Check(p) {
		p = PySequence_Tuple(ts, p)
		if p.IsNULL() {
			return NULL
		}
	}
	if !PyTuple_Check(q) {
		q = PySequence_Tuple(ts, q)
		if q.IsNULL() {
			return NULL
		}
	}

	m = PyTuple_GET_SIZE(asTuple(p))
	n = PyTuple_GET_SIZE(asTuple(q))
	if m != n {
		PyErr_SetString(ts, PyExc_ValueError,
			"both points must have the same number of dimensions")
		return NULL
	}
	if n > NUM_STACK_ELEMS {
		diffs = make([]float64, n)
	}
	for i = 0; i < n; i++ {
		var ok bool
		item = PyTuple_GET_ITEM(asTuple(p), i)
		px, ok = ASSIGN_DOUBLE(ts, item)
		if !ok {
			return NULL
		}
		item = PyTuple_GET_ITEM(asTuple(q), i)
		qx, ok = ASSIGN_DOUBLE(ts, item)
		if !ok {
			return NULL
		}
		x = math.Abs(px - qx)
		diffs[i] = x
		if math.IsNaN(x) {
			found_nan |= 1
		}
		if x > max {
			max = x
		}
	}
	result = vector_norm(n, diffs, max, found_nan)
	return PyFloat_FromDouble(result)
}

const math_hypot__doc__ = "hypot($module, /, *coordinates)\n" +
	"--\n" +
	"\n" +
	"Multidimensional Euclidean distance from the origin to a point.\n" +
	"\n" +
	"Roughly equivalent to:\n" +
	"    sqrt(sum(x**2 for x in coordinates))\n" +
	"\n" +
	"For a two dimensional point (x, y), gives the hypotenuse\n" +
	"using the Pythagorean theorem:  sqrt(x*x + y*y).\n" +
	"\n" +
	"For example, the hypotenuse of a 3/4/5 right triangle is:\n" +
	"\n" +
	"    >>> hypot(3.0, 4.0)\n" +
	"    5.0"

// math_hypot is the parsing of hypot's arguments that Argument Clinic
// generates.
func math_hypot(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var __clinic_args []Value
	var args_length int

	__clinic_args = args
	args_length = len(args)
	return_value = math_hypot_impl(ts, module, __clinic_args, args_length)

	return return_value
}

/*[clinic input]
math.hypot

    *coordinates as args: array

Multidimensional Euclidean distance from the origin to a point.

Roughly equivalent to:
    sqrt(sum(x**2 for x in coordinates))

For a two dimensional point (x, y), gives the hypotenuse
using the Pythagorean theorem:  sqrt(x*x + y*y).

For example, the hypotenuse of a 3/4/5 right triangle is:

    >>> hypot(3.0, 4.0)
    5.0
[clinic start generated code]*/

func math_hypot_impl(ts *ThreadState, module Value, args []Value, args_length int) Value {
	var i int
	var item Value
	max := 0.0
	var x, result float64
	found_nan := 0
	var coord_on_stack [NUM_STACK_ELEMS]float64
	coordinates := coord_on_stack[:]

	if args_length > NUM_STACK_ELEMS {
		coordinates = make([]float64, args_length)
	}
	for i = 0; i < args_length; i++ {
		var ok bool
		item = args[i]
		x, ok = ASSIGN_DOUBLE(ts, item)
		if !ok {
			return NULL
		}
		x = math.Abs(x)
		coordinates[i] = x
		if math.IsNaN(x) {
			found_nan |= 1
		}
		if x > max {
			max = x
		}
	}
	result = vector_norm(args_length, coordinates, max, found_nan)
	return PyFloat_FromDouble(result)
}

/** sumprod() ***************************************************************/

// long_add_would_overflow reports whether a + b overflows a C long.
func long_add_would_overflow(a, b int64) bool {
	const LONG_MAX, LONG_MIN = math.MaxInt64, math.MinInt64
	if a > 0 {
		return b > LONG_MAX-a
	}
	return b < LONG_MIN-a
}

const math_sumprod__doc__ = "sumprod($module, p, q, /)\n" +
	"--\n" +
	"\n" +
	"Return the sum of products of values from two iterables p and q.\n" +
	"\n" +
	"Roughly equivalent to:\n" +
	"\n" +
	"    sum(map(operator.mul, p, q, strict=True))\n" +
	"\n" +
	"For float and mixed int/float inputs, the intermediate products\n" +
	"and sums are computed with extended precision."

// math_sumprod is the parsing of sumprod's arguments that Argument Clinic
// generates.
func math_sumprod(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var p, q Value

	if !_PyArg_CheckPositional(ts, "sumprod", nargs, 2, 2) {
		goto exit
	}
	p = args[0]
	q = args[1]
	return_value = math_sumprod_impl(ts, module, p, q)

exit:
	return return_value
}

/*[clinic input]
math.sumprod

    p: object
    q: object
    /

Return the sum of products of values from two iterables p and q.

Roughly equivalent to:

    sum(map(operator.mul, p, q, strict=True))

For float and mixed int/float inputs, the intermediate products
and sums are computed with extended precision.
[clinic start generated code]*/

func math_sumprod_impl(ts *ThreadState, module, p, q Value) Value {
	var p_i, q_i, term_i, new_total Value
	var p_it, q_it, total Value
	var p_next, q_next iternextfunc
	p_stopped, q_stopped := false, false
	int_path_enabled, int_total_in_use := true, false
	flt_path_enabled, flt_total_in_use := true, false
	var int_total int64
	flt_total := tl_zero

	p_it = PyObject_GetIter(ts, p)
	if p_it.IsNULL() {
		return NULL
	}
	q_it = PyObject_GetIter(ts, q)
	if q_it.IsNULL() {
		return NULL
	}
	total = PyLong_FromLong(0)
	p_next = Py_TYPE(p_it).TpIternext
	q_next = Py_TYPE(q_it).TpIternext
	for {
		var finished bool

		p_i = p_next(ts, p_it)
		if p_i.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
					goto err_exit
				}
				PyErr_Clear(ts)
			}
			p_stopped = true
		}
		q_i = q_next(ts, q_it)
		if q_i.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
					goto err_exit
				}
				PyErr_Clear(ts)
			}
			q_stopped = true
		}
		if p_stopped != q_stopped {
			PyErr_Format(ts, PyExc_ValueError, "Inputs are not the same length")
			goto err_exit
		}
		finished = p_stopped && q_stopped

		if int_path_enabled {
			if !finished && PyLong_CheckExact(p_i) && PyLong_CheckExact(q_i) {
				var overflow int
				var int_p, int_q, int_prod int64

				int_p, overflow = PyLong_AsLongAndOverflow(p_i)
				if overflow != 0 {
					goto finalize_int_path
				}
				int_q, overflow = PyLong_AsLongAndOverflow(q_i)
				if overflow != 0 {
					goto finalize_int_path
				}
				if _check_long_mult_overflow(int_p, int_q) != 0 {
					goto finalize_int_path
				}
				int_prod = int_p * int_q
				if long_add_would_overflow(int_total, int_prod) {
					goto finalize_int_path
				}
				int_total += int_prod
				int_total_in_use = true
				p_i = NULL
				q_i = NULL
				continue
			}

		finalize_int_path:
			// We're finished, overflowed, or have a non-int
			int_path_enabled = false
			if int_total_in_use {
				term_i = PyLong_FromLong(int_total)
				new_total = PyNumber_Add(ts, total, term_i)
				if new_total.IsNULL() {
					goto err_exit
				}
				total = new_total
				new_total = NULL
				term_i = NULL
				int_total = 0 // An ounce of prevention, ...
				int_total_in_use = false
			}
		}

		if flt_path_enabled {
			if !finished {
				var flt_p, flt_q float64
				var new_flt_total TripleLength
				p_type_float := PyFloat_CheckExact(p_i)
				q_type_float := PyFloat_CheckExact(q_i)
				if p_type_float && q_type_float {
					flt_p = PyFloat_AS_DOUBLE(p_i)
					flt_q = PyFloat_AS_DOUBLE(q_i)
				} else if p_type_float && (PyLong_CheckExact(q_i) || PyBool_Check(q_i)) {
					/* We care about float/int pairs and int/float pairs because
					   they arise naturally in several use cases such as price
					   times quantity, measurements with integer weights, or
					   data selected by a vector of bools. */
					flt_p = PyFloat_AS_DOUBLE(p_i)
					flt_q = PyLong_AsDouble(ts, q_i)
					if flt_q == -1.0 && PyErr_Occurred(ts) != nil {
						PyErr_Clear(ts)
						goto finalize_flt_path
					}
				} else if q_type_float && (PyLong_CheckExact(p_i) || PyBool_Check(p_i)) {
					flt_q = PyFloat_AS_DOUBLE(q_i)
					flt_p = PyLong_AsDouble(ts, p_i)
					if flt_p == -1.0 && PyErr_Occurred(ts) != nil {
						PyErr_Clear(ts)
						goto finalize_flt_path
					}
				} else {
					goto finalize_flt_path
				}
				new_flt_total = tl_fma(flt_p, flt_q, flt_total)
				if isfinite(new_flt_total.hi) {
					flt_total = new_flt_total
					flt_total_in_use = true
					p_i = NULL
					q_i = NULL
					continue
				}
			}

		finalize_flt_path:
			// We're finished, overflowed, have a non-float, or got a non-finite value
			flt_path_enabled = false
			if flt_total_in_use {
				term_i = PyFloat_FromDouble(tl_to_d(flt_total))
				new_total = PyNumber_Add(ts, total, term_i)
				if new_total.IsNULL() {
					goto err_exit
				}
				total = new_total
				new_total = NULL
				term_i = NULL
				flt_total = tl_zero
				flt_total_in_use = false
			}
		}

		if finished {
			goto normal_exit
		}
		term_i = PyNumber_Multiply(ts, p_i, q_i)
		if term_i.IsNULL() {
			goto err_exit
		}
		new_total = PyNumber_Add(ts, total, term_i)
		if new_total.IsNULL() {
			goto err_exit
		}
		total = new_total
		new_total = NULL
		p_i = NULL
		q_i = NULL
		term_i = NULL
	}

normal_exit:
	return total

err_exit:
	return NULL
}

/* pow can't use math_2, but needs its own wrapper: the problem is
   that an infinite result can arise either as a result of overflow
   (in which case OverflowError should be raised) or as a result of
   e.g. 0.**-5. (for which ValueError needs to be raised.)
*/

const math_pow__doc__ = "pow($module, x, y, /)\n" +
	"--\n" +
	"\n" +
	"Return x**y (x to the power of y)."

// math_pow is the parsing of pow's arguments that Argument Clinic
// generates.
func math_pow(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var x, y float64

	if !_PyArg_CheckPositional(ts, "pow", nargs, 2, 2) {
		goto exit
	}
	if PyFloat_CheckExact(args[0]) {
		x = PyFloat_AS_DOUBLE(args[0])
	} else {
		x = PyFloat_AsDouble(ts, args[0])
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if PyFloat_CheckExact(args[1]) {
		y = PyFloat_AS_DOUBLE(args[1])
	} else {
		y = PyFloat_AsDouble(ts, args[1])
		if y == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = math_pow_impl(ts, module, x, y)

exit:
	return return_value
}

/*[clinic input]
math.pow

    x: double
    y: double
    /

Return x**y (x to the power of y).
[clinic start generated code]*/

func math_pow_impl(ts *ThreadState, module Value, x, y float64) Value {
	var r float64
	var odd_y bool

	/* deal directly with IEEE specials, to cope with problems on various
	   platforms whose semantics don't exactly match C99 */
	r = 0. /* silence compiler warning */
	if !isfinite(x) || !isfinite(y) {
		ts.errno = 0
		if math.IsNaN(x) {
			if y == 0. {
				r = 1. /* NaN**0 = 1 */
			} else {
				r = x
			}
		} else if math.IsNaN(y) {
			if x == 1. {
				r = 1. /* 1**NaN = 1 */
			} else {
				r = y
			}
		} else if math.IsInf(x, 0) {
			odd_y = isfinite(y) && libm_fmod(math.Abs(y), 2.0) == 1.0
			if y > 0. {
				if odd_y {
					r = x
				} else {
					r = math.Abs(x)
				}
			} else if y == 0. {
				r = 1.
			} else { /* y < 0. */
				if odd_y {
					r = math.Copysign(0., x)
				} else {
					r = 0.
				}
			}
		} else {
			if math.Abs(x) == 1.0 {
				r = 1.
			} else if y > 0. && math.Abs(x) > 1.0 {
				r = y
			} else if y < 0. && math.Abs(x) < 1.0 {
				r = -y /* result is +inf */
			} else {
				r = 0.
			}
		}
	} else {
		/* let libm handle finite**finite */
		ts.errno = 0
		r = libm_pow(x, y)
		/* a NaN result should arise only from (-ve)**(finite
		   non-integer); in this case we want to raise ValueError. */
		if !isfinite(r) {
			if math.IsNaN(r) {
				ts.errno = EDOM
			} else if math.IsInf(r, 0) {
				/*
				   an infinite result here arises either from:
				   (A) (+/-0.)**negative (-> divide-by-zero)
				   (B) overflow of x**y with x and y finite
				*/
				if x == 0. {
					ts.errno = EDOM
				} else {
					ts.errno = ERANGE
				}
			}
		}
	}

	if ts.errno != 0 && is_error(ts, r, 1) != 0 {
		return NULL
	} else {
		return PyFloat_FromDouble(r)
	}
}

// math_pow_value is math_1_value for math_pow_impl. orochi: compiled code
// (aot.go) calls it; math_pow_impl makes the computation and the checks
// itself, as CPython's does, since Go does not inline this function.
func math_pow_value(ts *ThreadState, x, y float64) (r float64, ok bool) {
	var odd_y bool

	/* deal directly with IEEE specials, to cope with problems on various
	   platforms whose semantics don't exactly match C99 */
	r = 0. /* silence compiler warning */
	if !isfinite(x) || !isfinite(y) {
		ts.errno = 0
		if math.IsNaN(x) {
			if y == 0. {
				r = 1. /* NaN**0 = 1 */
			} else {
				r = x
			}
		} else if math.IsNaN(y) {
			if x == 1. {
				r = 1. /* 1**NaN = 1 */
			} else {
				r = y
			}
		} else if math.IsInf(x, 0) {
			odd_y = isfinite(y) && libm_fmod(math.Abs(y), 2.0) == 1.0
			if y > 0. {
				if odd_y {
					r = x
				} else {
					r = math.Abs(x)
				}
			} else if y == 0. {
				r = 1.
			} else { /* y < 0. */
				if odd_y {
					r = math.Copysign(0., x)
				} else {
					r = 0.
				}
			}
		} else {
			if math.Abs(x) == 1.0 {
				r = 1.
			} else if y > 0. && math.Abs(x) > 1.0 {
				r = y
			} else if y < 0. && math.Abs(x) < 1.0 {
				r = -y /* result is +inf */
			} else {
				r = 0.
			}
		}
	} else {
		/* let libm handle finite**finite */
		ts.errno = 0
		r = libm_pow(x, y)
		/* a NaN result should arise only from (-ve)**(finite
		   non-integer); in this case we want to raise ValueError. */
		if !isfinite(r) {
			if math.IsNaN(r) {
				ts.errno = EDOM
			} else if math.IsInf(r, 0) {
				/*
				   an infinite result here arises either from:
				   (A) (+/-0.)**negative (-> divide-by-zero)
				   (B) overflow of x**y with x and y finite
				*/
				if x == 0. {
					ts.errno = EDOM
				} else {
					ts.errno = ERANGE
				}
			}
		}
	}

	return r, ts.errno == 0 || !is_error_value(ts.errno, r)
}

// degToRad and radToDeg are the conversion factors, rounded as C rounds
// Py_MATH_PI / 180.0 and 180.0 / Py_MATH_PI: the quotients of the doubles.
var (
	degToRad = float64(Py_MATH_PI) / 180.0
	radToDeg = 180.0 / float64(Py_MATH_PI)
)

const math_degrees__doc__ = "degrees($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Convert angle x from radians to degrees."

// math_degrees is the parsing of degrees's argument that Argument Clinic
// generates.
func math_degrees(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var x float64

	if PyFloat_CheckExact(arg) {
		x = PyFloat_AS_DOUBLE(arg)
	} else {
		x = PyFloat_AsDouble(ts, arg)
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = math_degrees_impl(ts, module, x)

exit:
	return return_value
}

/*[clinic input]
math.degrees

    x: double
    /

Convert angle x from radians to degrees.
[clinic start generated code]*/

func math_degrees_impl(ts *ThreadState, module Value, x float64) Value {
	return PyFloat_FromDouble(x * radToDeg)
}

const math_radians__doc__ = "radians($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Convert angle x from degrees to radians."

// math_radians is the parsing of radians's argument that Argument Clinic
// generates.
func math_radians(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var x float64

	if PyFloat_CheckExact(arg) {
		x = PyFloat_AS_DOUBLE(arg)
	} else {
		x = PyFloat_AsDouble(ts, arg)
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = math_radians_impl(ts, module, x)

exit:
	return return_value
}

/*[clinic input]
math.radians

    x: double
    /

Convert angle x from degrees to radians.
[clinic start generated code]*/

func math_radians_impl(ts *ThreadState, module Value, x float64) Value {
	return PyFloat_FromDouble(x * degToRad)
}

const math_isfinite__doc__ = "isfinite($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Return True if x is neither an infinity nor a NaN, and False otherwise."

// math_isfinite is the parsing of isfinite's argument that Argument Clinic
// generates.
func math_isfinite(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var x float64

	if PyFloat_CheckExact(arg) {
		x = PyFloat_AS_DOUBLE(arg)
	} else {
		x = PyFloat_AsDouble(ts, arg)
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = math_isfinite_impl(ts, module, x)

exit:
	return return_value
}

/*[clinic input]
math.isfinite

    x: double
    /

Return True if x is neither an infinity nor a NaN, and False otherwise.
[clinic start generated code]*/

func math_isfinite_impl(ts *ThreadState, module Value, x float64) Value {
	return PyBool_FromLong(isfinite(x))
}

const math_isnan__doc__ = "isnan($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Return True if x is a NaN (not a number), and False otherwise."

// math_isnan is the parsing of isnan's argument that Argument Clinic
// generates.
func math_isnan(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var x float64

	if PyFloat_CheckExact(arg) {
		x = PyFloat_AS_DOUBLE(arg)
	} else {
		x = PyFloat_AsDouble(ts, arg)
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = math_isnan_impl(ts, module, x)

exit:
	return return_value
}

/*[clinic input]
math.isnan

    x: double
    /

Return True if x is a NaN (not a number), and False otherwise.
[clinic start generated code]*/

func math_isnan_impl(ts *ThreadState, module Value, x float64) Value {
	return PyBool_FromLong(math.IsNaN(x))
}

const math_isinf__doc__ = "isinf($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Return True if x is a positive or negative infinity, and False otherwise."

// math_isinf is the parsing of isinf's argument that Argument Clinic
// generates.
func math_isinf(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var x float64

	if PyFloat_CheckExact(arg) {
		x = PyFloat_AS_DOUBLE(arg)
	} else {
		x = PyFloat_AsDouble(ts, arg)
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = math_isinf_impl(ts, module, x)

exit:
	return return_value
}

/*[clinic input]
math.isinf

    x: double
    /

Return True if x is a positive or negative infinity, and False otherwise.
[clinic start generated code]*/

func math_isinf_impl(ts *ThreadState, module Value, x float64) Value {
	return PyBool_FromLong(math.IsInf(x, 0))
}

const math_isclose__doc__ = "isclose($module, /, a, b, *, rel_tol=1e-09, abs_tol=0.0)\n" +
	"--\n" +
	"\n" +
	"Determine whether two floating-point numbers are close in value.\n" +
	"\n" +
	"  rel_tol\n" +
	"    maximum difference for being considered \"close\", relative to the\n" +
	"    magnitude of the input values\n" +
	"  abs_tol\n" +
	"    maximum difference for being considered \"close\", regardless of the\n" +
	"    magnitude of the input values\n" +
	"\n" +
	"Return True if a is close in value to b, and False otherwise.\n" +
	"\n" +
	"For the values to be considered close, the difference between them\n" +
	"must be smaller than at least one of the tolerances.\n" +
	"\n" +
	"-inf, inf and NaN behave similarly to the IEEE 754 Standard.  That\n" +
	"is, NaN is not close to anything, even itself.  inf and -inf are\n" +
	"only close to themselves."

var math_isclose_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "rel_tol", "abs_tol"},
	fname:    "isclose",
}

// math_isclose is the parsing of isclose's arguments that Argument Clinic
// generates.
func math_isclose(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	var a, b float64
	rel_tol := 1e-09
	abs_tol := 0.0
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &math_isclose_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyFloat_CheckExact(args[0]) {
		a = PyFloat_AS_DOUBLE(args[0])
	} else {
		a = PyFloat_AsDouble(ts, args[0])
		if a == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if PyFloat_CheckExact(args[1]) {
		b = PyFloat_AS_DOUBLE(args[1])
	} else {
		b = PyFloat_AsDouble(ts, args[1])
		if b == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[2].IsNULL() {
		if PyFloat_CheckExact(args[2]) {
			rel_tol = PyFloat_AS_DOUBLE(args[2])
		} else {
			rel_tol = PyFloat_AsDouble(ts, args[2])
			if rel_tol == -1.0 && PyErr_Occurred(ts) != nil {
				goto exit
			}
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if PyFloat_CheckExact(args[3]) {
		abs_tol = PyFloat_AS_DOUBLE(args[3])
	} else {
		abs_tol = PyFloat_AsDouble(ts, args[3])
		if abs_tol == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
skip_optional_kwonly:
	_return_value = math_isclose_impl(ts, module, a, b, rel_tol, abs_tol)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

/*[clinic input]
math.isclose -> bool

    a: double
    b: double
    *
    rel_tol: double = 1e-09
        maximum difference for being considered "close", relative to the
        magnitude of the input values
    abs_tol: double = 0.0
        maximum difference for being considered "close", regardless of the
        magnitude of the input values

Determine whether two floating-point numbers are close in value.

Return True if a is close in value to b, and False otherwise.

For the values to be considered close, the difference between them
must be smaller than at least one of the tolerances.

-inf, inf and NaN behave similarly to the IEEE 754 Standard.  That
is, NaN is not close to anything, even itself.  inf and -inf are
only close to themselves.
[clinic start generated code]*/

func math_isclose_impl(ts *ThreadState, module Value, a, b, rel_tol, abs_tol float64) int {
	diff := 0.0

	/* sanity check on the inputs */
	if rel_tol < 0.0 || abs_tol < 0.0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"tolerances must be non-negative")
		return -1
	}

	if a == b {
		/* short circuit exact equality -- needed to catch two infinities of
		   the same sign. And perhaps speeds things up a bit sometimes.
		*/
		return 1
	}

	/* This catches the case of two infinities of opposite sign, or
	   one infinity and one finite number. Two infinities of opposite
	   sign would otherwise have an infinite relative tolerance.
	   Two infinities of the same sign are caught by the equality check
	   above.
	*/

	if math.IsInf(a, 0) || math.IsInf(b, 0) {
		return 0
	}

	/* now do the regular computation
	   this is essentially the "weak" test from the Boost library
	*/

	diff = math.Abs(b - a)

	return b2i(((diff <= math.Abs(rel_tol*b)) ||
		(diff <= math.Abs(rel_tol*a))) ||
		(diff <= abs_tol))
}

// _check_long_mult_overflow reports whether the C long product a * b
// overflows.
func _check_long_mult_overflow(a, b int64) int {

	/* From Python2's int_mul code:

	   Integer overflow checking for * is painful:  Python tried a couple ways, but
	   they didn't work on all platforms, or failed in endcases (a product of
	   -sys.maxint-1 has been a particular pain).

	   Here's another way:

	   The native long product x*y is either exactly right or *way* off, being
	   just the last n bits of the true product, where n is the number of bits
	   in a long (the delivered product is the true product plus i*2**n for
	   some integer i).

	   The native double product (double)x * (double)y is subject to three
	   rounding errors:  on a sizeof(long)==8 box, each cast to double can lose
	   info, and even on a sizeof(long)==4 box, the multiplication can lose info.
	   But, unlike the native long product, it's not in *range* trouble:  even
	   if sizeof(long)==32 (256-bit longs), the product easily fits in the
	   dynamic range of a double.  So the leading 50 (or so) bits of the double
	   product are correct.

	   We check these two ways against each other, and declare victory if they're
	   approximately the same.  Else, because the native long product is the only
	   one that can lose catastrophic amounts of information, it's the native long
	   product that must have overflowed.

	*/

	longprod := int64(uint64(a) * uint64(b))
	doubleprod := float64(float64(a) * float64(b))
	doubled_longprod := float64(longprod)

	if doubled_longprod == doubleprod {
		return 0
	}

	diff := doubled_longprod - doubleprod
	absdiff := diff
	if !(diff >= 0.0) {
		absdiff = -diff
	}
	absprod := doubleprod
	if !(doubleprod >= 0.0) {
		absprod = -doubleprod
	}

	if float64(32.0*absdiff) <= absprod {
		return 0
	}

	return 1
}

const math_prod__doc__ = "prod($module, iterable, /, *, start=1)\n" +
	"--\n" +
	"\n" +
	"Calculate the product of all the elements in the input iterable.\n" +
	"\n" +
	"The default start value for the product is 1.\n" +
	"\n" +
	"When the iterable is empty, return the start value.  This function is\n" +
	"intended specifically for use with numeric values and may reject\n" +
	"non-numeric types."

var math_prod_parser = _PyArg_Parser{
	keywords: []string{"", "start"},
	fname:    "prod",
}

// math_prod is the parsing of prod's arguments that Argument Clinic
// generates.
func math_prod(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var iterable Value
	start := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &math_prod_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	iterable = args[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	start = args[1]
skip_optional_kwonly:
	return_value = math_prod_impl(ts, module, iterable, start)

exit:
	return return_value
}

/*[clinic input]
math.prod

    iterable: object
    /
    *
    start: object(c_default="NULL") = 1

Calculate the product of all the elements in the input iterable.

The default start value for the product is 1.

When the iterable is empty, return the start value.  This function is
intended specifically for use with numeric values and may reject
non-numeric types.
[clinic start generated code]*/

func math_prod_impl(ts *ThreadState, module, iterable, start Value) Value {
	result := start
	var temp, item, iter Value

	iter = PyObject_GetIter(ts, iterable)
	if iter.IsNULL() {
		return NULL
	}

	if result.IsNULL() {
		result = _PyLong_GetOne()
	}
	// SLOW_PROD is not defined:
	/* Fast paths for integers keeping temporary products in C.
	 * Assumes all inputs are the same type.
	 * If the assumption fails, default to use PyObjects instead.
	 */
	if PyLong_CheckExact(result) {
		var overflow int
		i_result, overflow := PyLong_AsLongAndOverflow(result)
		/* If this already overflowed, don't even enter the loop. */
		if overflow == 0 {
			result = NULL
		}
		/* Loop over all the items in the iterable until we finish, we overflow
		 * or we found a non integer element */
		for result.IsNULL() {
			item = PyIter_Next(ts, iter)
			if item.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					return NULL
				}
				return PyLong_FromLong(i_result)
			}
			if PyLong_CheckExact(item) {
				b, overflow := PyLong_AsLongAndOverflow(item)
				if overflow == 0 && _check_long_mult_overflow(i_result, b) == 0 {
					x := i_result * b
					i_result = x
					continue
				}
			}
			/* Either overflowed or is not an int.
			 * Restore real objects and process normally */
			result = PyLong_FromLong(i_result)
			temp = PyNumber_Multiply(ts, result, item)
			result = temp
			if result.IsNULL() {
				return NULL
			}
		}
	}

	/* Fast paths for floats keeping temporary products in C.
	 * Assumes all inputs are the same type.
	 * If the assumption fails, default to use PyObjects instead.
	 */
	if PyFloat_CheckExact(result) {
		f_result := PyFloat_AS_DOUBLE(result)
		result = NULL
		for result.IsNULL() {
			item = PyIter_Next(ts, iter)
			if item.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					return NULL
				}
				return PyFloat_FromDouble(f_result)
			}
			if PyFloat_CheckExact(item) {
				f_result *= PyFloat_AS_DOUBLE(item)
				continue
			}
			if PyLong_CheckExact(item) {
				value, overflow := PyLong_AsLongAndOverflow(item)
				if overflow == 0 {
					f_result *= float64(value)
					continue
				}
			}
			result = PyFloat_FromDouble(f_result)
			temp = PyNumber_Multiply(ts, result, item)
			result = temp
			if result.IsNULL() {
				return NULL
			}
		}
	}
	/* Consume rest of the iterable (if any) that could not be handled
	 * by specialized functions above.*/
	for {
		item = PyIter_Next(ts, iter)
		if item.IsNULL() {
			/* error, or end-of-sequence */
			if PyErr_Occurred(ts) != nil {
				result = NULL
			}
			break
		}
		temp = PyNumber_Multiply(ts, result, item)
		result = temp
		if result.IsNULL() {
			break
		}
	}
	return result
}

/*
	least significant 64 bits of the odd part of factorial(n), for n in range(128).

Python code to generate the values:

	import math

	for n in range(128):
	    fac = math.factorial(n)
	    fac_odd_part = fac // (fac & -fac)
	    reduced_fac_odd_part = fac_odd_part % (2**64)
	    print(f"{reduced_fac_odd_part:#018x}u")
*/
var reduced_factorial_odd_part = [128]uint64{
	0x0000000000000001, 0x0000000000000001, 0x0000000000000001, 0x0000000000000003,
	0x0000000000000003, 0x000000000000000f, 0x000000000000002d, 0x000000000000013b,
	0x000000000000013b, 0x0000000000000b13, 0x000000000000375f, 0x0000000000026115,
	0x000000000007233f, 0x00000000005cca33, 0x0000000002898765, 0x00000000260eeeeb,
	0x00000000260eeeeb, 0x0000000286fddd9b, 0x00000016beecca73, 0x000001b02b930689,
	0x00000870d9df20ad, 0x0000b141df4dae31, 0x00079dd498567c1b, 0x00af2e19afc5266d,
	0x020d8a4d0f4f7347, 0x335281867ec241ef, 0x9b3093d46fdd5923, 0x5e1f9767cc5866b1,
	0x92dd23d6966aced7, 0xa30d0f4f0a196e5b, 0x8dc3e5a1977d7755, 0x2ab8ce915831734b,
	0x2ab8ce915831734b, 0x81d2a0bc5e5fdcab, 0x9efcac82445da75b, 0xbc8b95cf58cde171,
	0xa0e8444a1f3cecf9, 0x4191deb683ce3ffd, 0xddd3878bc84ebfc7, 0xcb39a64b83ff3751,
	0xf8203f7993fc1495, 0xbd2a2a78b35f4bdd, 0x84757be6b6d13921, 0x3fbbcfc0b524988b,
	0xbd11ed47c8928df9, 0x3c26b59e41c2f4c5, 0x677a5137e883fdb3, 0xff74e943b03b93dd,
	0xfe5ebbcb10b2bb97, 0xb021f1de3235e7e7, 0x33509eb2e743a58f, 0x390f9da41279fb7d,
	0xe5cb0154f031c559, 0x93074695ba4ddb6d, 0x81c471caa636247f, 0xe1347289b5a1d749,
	0x286f21c3f76ce2ff, 0x00be84a2173e8ac7, 0x1595065ca215b88b, 0xf95877595b018809,
	0x9c2efe3c5516f887, 0x373294604679382b, 0xaf1ff7a888adcd35, 0x18ddf279a2c5800b,
	0x18ddf279a2c5800b, 0x505a90e2542582cb, 0x5bacad2cd8d5dc2b, 0xfe3152bcbff89f41,
	0xe1467e88bf829351, 0xb8001adb9e31b4d5, 0x2803ac06a0cbb91f, 0x1904b5d698805799,
	0xe12a648b5c831461, 0x3516abbd6160cfa9, 0xac46d25f12fe036d, 0x78bfa1da906b00ef,
	0xf6390338b7f111bd, 0x0f25f80f538255d9, 0x4ec8ca55b8db140f, 0x4ff670740b9b30a1,
	0x8fd032443a07f325, 0x80dfe7965c83eeb5, 0xa3dc1714d1213afd, 0x205b7bbfcdc62007,
	0xa78126bbe140a093, 0x9de1dc61ca7550cf, 0x84f0046d01b492c5, 0x2d91810b945de0f3,
	0xf5408b7f6008aa71, 0x43707f4863034149, 0xdac65fb9679279d5, 0xc48406e7d1114eb7,
	0xa7dc9ed3c88e1271, 0xfb25b2efdb9cb30d, 0x1bebda0951c4df63, 0x5c85e975580ee5bd,
	0x1591bc60082cb137, 0x2c38606318ef25d7, 0x76ca72f7c5c63e27, 0xf04a75d17baa0915,
	0x77458175139ae30d, 0x0e6c1330bc1b9421, 0xdf87d2b5797e8293, 0xefa5c703e1e68925,
	0x2b6b1b3278b4f6e1, 0xceee27b382394249, 0xd74e3829f5dab91d, 0xfdb17989c26b5f1f,
	0xc1b7d18781530845, 0x7b4436b2105a8561, 0x7ba7c0418372a7d7, 0x9dbc5c67feb6c639,
	0x502686d7f6ff6b8f, 0x6101855406be7a1f, 0x9956afb5806930e7, 0xe1f0ee88af40f7c5,
	0x984b057bda5c1151, 0x9a49819acc13ea05, 0x8ef0dead0896ef27, 0x71f7826efe292b21,
	0xad80a480e46986ef, 0x01cdc0ebf5e0c6f7, 0x6e06f839968f68db, 0xdd5943ab56e76139,
	0xcdcf31bf8604c5e7, 0x7e2b4a847054a1cb, 0x0ca75697a4d3d0f5, 0x4703f53ac514a98b,
}

/*
	inverses of reduced_factorial_odd_part values modulo 2**64.

Python code to generate the values:

	import math

	for n in range(128):
	    fac = math.factorial(n)
	    fac_odd_part = fac // (fac & -fac)
	    inverted_fac_odd_part = pow(fac_odd_part, -1, 2**64)
	    print(f"{inverted_fac_odd_part:#018x}u")
*/
var inverted_factorial_odd_part = [128]uint64{
	0x0000000000000001, 0x0000000000000001, 0x0000000000000001, 0xaaaaaaaaaaaaaaab,
	0xaaaaaaaaaaaaaaab, 0xeeeeeeeeeeeeeeef, 0x4fa4fa4fa4fa4fa5, 0x2ff2ff2ff2ff2ff3,
	0x2ff2ff2ff2ff2ff3, 0x938cc70553e3771b, 0xb71c27cddd93e49f, 0xb38e3229fcdee63d,
	0xe684bb63544a4cbf, 0xc2f684917ca340fb, 0xf747c9cba417526d, 0xbb26eb51d7bd49c3,
	0xbb26eb51d7bd49c3, 0xb0a7efb985294093, 0xbe4b8c69f259eabb, 0x6854d17ed6dc4fb9,
	0xe1aa904c915f4325, 0x3b8206df131cead1, 0x79c6009fea76fe13, 0xd8c5d381633cd365,
	0x4841f12b21144677, 0x4a91ff68200b0d0f, 0x8f9513a58c4f9e8b, 0x2b3e690621a42251,
	0x4f520f00e03c04e7, 0x2edf84ee600211d3, 0xadcaa2764aaacdfd, 0x161f4f9033f4fe63,
	0x161f4f9033f4fe63, 0xbada2932ea4d3e03, 0xcec189f3efaa30d3, 0xf7475bb68330bf91,
	0x37eb7bf7d5b01549, 0x46b35660a4e91555, 0xa567c12d81f151f7, 0x4c724007bb2071b1,
	0x0f4a0cce58a016bd, 0xfa21068e66106475, 0x244ab72b5a318ae1, 0x366ce67e080d0f23,
	0xd666fdae5dd2a449, 0xd740ddd0acc06a0d, 0xb050bbbb28e6f97b, 0x70b003fe890a5c75,
	0xd03aabff83037427, 0x13ec4ca72c783bd7, 0x90282c06afdbd96f, 0x4414ddb9db4a95d5,
	0xa2c68735ae6832e9, 0xbf72d71455676665, 0xa8469fab6b759b7f, 0xc1e55b56e606caf9,
	0x40455630fc4a1cff, 0x0120a7b0046d16f7, 0xa7c3553b08faef23, 0x9f0bfd1b08d48639,
	0xa433ffce9a304d37, 0xa22ad1d53915c683, 0xcb6cbc723ba5dd1d, 0x547fb1b8ab9d0ba3,
	0x547fb1b8ab9d0ba3, 0x8f15a826498852e3, 0x32e1a03f38880283, 0x3de4cce63283f0c1,
	0x5dfe6667e4da95b1, 0xfda6eeeef479e47d, 0xf14de991cc7882df, 0xe68db79247630ca9,
	0xa7d6db8207ee8fa1, 0x255e1f0fcf034499, 0xc9a8990e43dd7e65, 0x3279b6f289702e0f,
	0xe7b5905d9b71b195, 0x03025ba41ff0da69, 0xb7df3d6d3be55aef, 0xf89b212ebff2b361,
	0xfe856d095996f0ad, 0xd6e533e9fdf20f9d, 0xf8c0e84a63da3255, 0xa677876cd91b4db7,
	0x07ed4f97780d7d9b, 0x90a8705f258db62f, 0xa41bbb2be31b1c0d, 0x6ec28690b038383b,
	0xdb860c3bb2edd691, 0x0838286838a980f9, 0x558417a74b36f77d, 0x71779afc3646ef07,
	0x743cda377ccb6e91, 0x7fdf9f3fe89153c5, 0xdc97d25df49b9a4b, 0x76321a778eb37d95,
	0x7cbb5e27da3bd487, 0x9cff4ade1a009de7, 0x70eb166d05c15197, 0xdcf0460b71d5fe3d,
	0x5ac1ee5260b6a3c5, 0xc922dedfdd78efe1, 0xe5d381dc3b8eeb9b, 0xd57e5347bafc6aad,
	0x86939040983acd21, 0x395b9d69740a4ff9, 0x1467299c8e43d135, 0x5fe440fcad975cdf,
	0xcaa9a39794a6ca8d, 0xf61dbd640868dea1, 0xac09d98d74843be7, 0x2b103b9e1a6b4809,
	0x2ab92d16960f536f, 0x6653323d5e3681df, 0xefd48c1c0624e2d7, 0xa496fefe04816f0d,
	0x1754a7b07bbdd7b1, 0x23353c829a3852cd, 0xbf831261abd59097, 0x57a8e656df0618e1,
	0x16e9206c3100680f, 0xadad4c6ee921dac7, 0x635f2b3860265353, 0xdd6d0059f44b3d09,
	0xac4dd6b894447dd7, 0x42ea183eeaa87be3, 0x15612d1550ee5b5d, 0x226fa19d656cb623,
}

/* exponent of the largest power of 2 dividing factorial(n), for n in range(68)

Python code to generate the values:

import math

for n in range(128):
    fac = math.factorial(n)
    fac_trailing_zeros = (fac & -fac).bit_length() - 1
    print(fac_trailing_zeros)
*/

var factorial_trailing_zeros = [128]uint8{
	0, 0, 1, 1, 3, 3, 4, 4, 7, 7, 8, 8, 10, 10, 11, 11, //  0-15
	15, 15, 16, 16, 18, 18, 19, 19, 22, 22, 23, 23, 25, 25, 26, 26, // 16-31
	31, 31, 32, 32, 34, 34, 35, 35, 38, 38, 39, 39, 41, 41, 42, 42, // 32-47
	46, 46, 47, 47, 49, 49, 50, 50, 53, 53, 54, 54, 56, 56, 57, 57, // 48-63
	63, 63, 64, 64, 66, 66, 67, 67, 70, 70, 71, 71, 73, 73, 74, 74, // 64-79
	78, 78, 79, 79, 81, 81, 82, 82, 85, 85, 86, 86, 88, 88, 89, 89, // 80-95
	94, 94, 95, 95, 97, 97, 98, 98, 101, 101, 102, 102, 104, 104, 105, 105, // 96-111
	109, 109, 110, 110, 112, 112, 113, 113, 116, 116, 117, 117, 119, 119, 120, 120, // 112-127
}

/* Number of permutations and combinations.
 * P(n, k) = n! / (n-k)!
 * C(n, k) = P(n, k) / k!
 */

/* Maps k to the maximal n so that 2*k-1 <= n <= 127 and C(n, k)
 * fits into a uint64_t.  Exclude k = 1, because the second fast
 * path is faster for this case.*/
var fast_comb_limits1 = [...]uint8{
	0, 0, 127, 127, 127, 127, 127, 127, // 0-7
	127, 127, 127, 127, 127, 127, 127, 127, // 8-15
	116, 105, 97, 91, 86, 82, 78, 76, // 16-23
	74, 72, 71, 70, 69, 68, 68, 67, // 24-31
	67, 67, 67, // 32-34
}

/* Maps k to the maximal n so that 2*k-1 <= n <= 127 and C(n, k)*k
 * fits into a long long (which is at least 64 bit).  Only contains
 * items larger than in fast_comb_limits1. */
var fast_comb_limits2 = [...]uint64{
	0, math.MaxUint64, 4294967296, 3329022, 102570, 13467, 3612, 1449, // 0-7
	746, 453, 308, 227, 178, 147, // 8-13
}

/* Maps k to the maximal n so that k <= n and P(n, k)
 * fits into a long long (which is at least 64 bit). */
var fast_perm_limits = [...]uint64{
	0, math.MaxUint64, 4294967296, 2642246, 65537, 7133, 1627, 568, // 0-7
	259, 142, 88, 61, 45, 36, 30, 26, // 8-15
	24, 22, 21, 20, 20, // 16-20
}

/* Calculate C(n, k) for n in the 63-bit range. */

// perm_comb_small returns C(n, k) if iscomb, else P(n, k), for n in the
// 63-bit range and k != 0. orochi: the static tables of its blocks are
// the package variables above.
func perm_comb_small(ts *ThreadState, n, k uint64, iscomb int) Value {
	var j uint64
	var a, b Value

	/* For small enough n and k the result fits in the 64-bit range and can
	 * be calculated without allocating intermediate PyLong objects. */
	if iscomb != 0 {
		if k < uint64(len(fast_comb_limits1)) && n <= uint64(fast_comb_limits1[k]) {
			/*
			   comb(n, k) fits into a uint64_t. We compute it as

			       comb_odd_part << shift

			   where 2**shift is the largest power of two dividing comb(n, k)
			   and comb_odd_part is comb(n, k) >> shift. comb_odd_part can be
			   calculated efficiently via arithmetic modulo 2**64, using three
			   lookups and two uint64_t multiplications.
			*/
			comb_odd_part := reduced_factorial_odd_part[n] *
				inverted_factorial_odd_part[k] *
				inverted_factorial_odd_part[n-k]
			shift := int(factorial_trailing_zeros[n]) -
				int(factorial_trailing_zeros[k]) -
				int(factorial_trailing_zeros[n-k])
			return PyLong_FromUnsignedLongLong(comb_odd_part << shift)
		}

		if k < uint64(len(fast_comb_limits2)) && n <= fast_comb_limits2[k] {
			/* C(n, k) = C(n, k-1) * (n-k+1) / k */
			result := n
			for i := uint64(1); i < k; {
				n--
				result *= n
				i++
				result /= i
			}
			return PyLong_FromUnsignedLongLong(result)
		}
	} else {
		if k < uint64(len(fast_perm_limits)) && n <= fast_perm_limits[k] {
			if n <= 127 {
				/* P(n, k) fits into a uint64_t. */
				perm_odd_part := reduced_factorial_odd_part[n] *
					inverted_factorial_odd_part[n-k]
				shift := int(factorial_trailing_zeros[n]) -
					int(factorial_trailing_zeros[n-k])
				return PyLong_FromUnsignedLongLong(perm_odd_part << shift)
			}

			/* P(n, k) = P(n, k-1) * (n-k+1) */
			result := n
			for i := uint64(1); i < k; {
				n--
				result *= n
				i++
			}
			return PyLong_FromUnsignedLongLong(result)
		}
	}

	/* For larger n use recursive formulas:
	 *
	 *   P(n, k) = P(n, j) * P(n-j, k-j)
	 *   C(n, k) = C(n, j) * C(n-j, k-j) // C(k, j)
	 */
	if _Py_CheckVisit(ts) != 0 { // orochi: see factorial_partial_product
		return NULL
	}
	j = k / 2
	a = perm_comb_small(ts, n, j, iscomb)
	if a.IsNULL() {
		return NULL
	}
	b = perm_comb_small(ts, n-j, k-j, iscomb)
	if b.IsNULL() {
		goto error
	}
	a = PyNumber_Multiply(ts, a, b)
	if iscomb != 0 && !a.IsNULL() {
		b = perm_comb_small(ts, k, j, 1)
		if b.IsNULL() {
			goto error
		}
		a = PyNumber_FloorDivide(ts, a, b)
	}
	return a

error:
	return NULL
}

/* Calculate P(n, k) or C(n, k) using recursive formulas.
 * It is more efficient than sequential multiplication thanks to
 * Karatsuba multiplication.
 */
func perm_comb(ts *ThreadState, n Value, k uint64, iscomb int) Value {
	if k == 0 {
		return PyLong_FromLong(1)
	}
	if k == 1 {
		return n
	}

	/* P(n, k) = P(n, j) * P(n-j, k-j) */
	/* C(n, k) = C(n, j) * C(n-j, k-j) // C(k, j) */
	j := k / 2
	var a, b Value
	var t Value
	a = perm_comb(ts, n, j, iscomb)
	if a.IsNULL() {
		return NULL
	}
	t = PyLong_FromUnsignedLongLong(j)
	n = PyNumber_Subtract(ts, n, t)
	if n.IsNULL() {
		goto error
	}
	b = perm_comb(ts, n, k-j, iscomb)
	if b.IsNULL() {
		goto error
	}
	a = PyNumber_Multiply(ts, a, b)
	if iscomb != 0 && !a.IsNULL() {
		b = perm_comb_small(ts, k, j, 1)
		if b.IsNULL() {
			goto error
		}
		a = PyNumber_FloorDivide(ts, a, b)
	}
	return a

error:
	return NULL
}

const math_perm__doc__ = "perm($module, n, k=None, /)\n" +
	"--\n" +
	"\n" +
	"Number of ways to choose k items from n items without repetition and with order.\n" +
	"\n" +
	"Evaluates to n! / (n - k)! when k <= n and evaluates\n" +
	"to zero when k > n.\n" +
	"\n" +
	"If k is not specified or is None, then k defaults to n\n" +
	"and the function returns n!.\n" +
	"\n" +
	"Raises TypeError if either of the arguments are not integers.\n" +
	"Raises ValueError if either of the arguments are negative."

// math_perm is the parsing of perm's arguments that Argument Clinic
// generates.
func math_perm(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var n Value
	k := Py_None

	if !_PyArg_CheckPositional(ts, "perm", nargs, 1, 2) {
		goto exit
	}
	n = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	k = args[1]
skip_optional:
	return_value = math_perm_impl(ts, module, n, k)

exit:
	return return_value
}

/*[clinic input]
math.perm

    n: object
    k: object = None
    /

Number of ways to choose k items from n items without repetition and with order.

Evaluates to n! / (n - k)! when k <= n and evaluates
to zero when k > n.

If k is not specified or is None, then k defaults to n
and the function returns n!.

Raises TypeError if either of the arguments are not integers.
Raises ValueError if either of the arguments are negative.
[clinic start generated code]*/

func math_perm_impl(ts *ThreadState, module, n, k Value) Value {
	const LLONG_MAX = math.MaxInt64
	result := NULL
	var overflow, cmp int
	var ki, ni int64

	if Is(k, Py_None) {
		return math_factorial(ts, module, n)
	}
	n = PyNumber_Index(ts, n)
	if n.IsNULL() {
		return NULL
	}
	k = PyNumber_Index(ts, k)
	if k.IsNULL() {
		return NULL
	}

	if _PyLong_IsNegative(n) {
		PyErr_SetString(ts, PyExc_ValueError,
			"n must be a non-negative integer")
		goto error
	}
	if _PyLong_IsNegative(k) {
		PyErr_SetString(ts, PyExc_ValueError,
			"k must be a non-negative integer")
		goto error
	}

	cmp = PyObject_RichCompareBool(ts, n, k, Py_LT)
	if cmp != 0 {
		if cmp > 0 {
			result = PyLong_FromLong(0)
			goto done
		}
		goto error
	}

	ki, overflow = PyLong_AsLongLongAndOverflow(ts, k)
	if overflow > 0 {
		PyErr_Format(ts, PyExc_OverflowError,
			"k must not exceed %lld",
			int64(LLONG_MAX))
		goto error
	}

	ni, overflow = PyLong_AsLongLongAndOverflow(ts, n)
	if overflow == 0 && ki > 1 {
		result = perm_comb_small(ts, uint64(ni), uint64(ki), 0)
	} else {
		result = perm_comb(ts, n, uint64(ki), 0)
	}

done:
	return result

error:
	return NULL
}

const math_comb__doc__ = "comb($module, n, k, /)\n" +
	"--\n" +
	"\n" +
	"Number of ways to choose k items from n items without repetition and without order.\n" +
	"\n" +
	"Evaluates to n! / (k! * (n - k)!) when k <= n and evaluates\n" +
	"to zero when k > n.\n" +
	"\n" +
	"Also called the binomial coefficient because it is equivalent\n" +
	"to the coefficient of k-th term in polynomial expansion of the\n" +
	"expression (1 + x)**n.\n" +
	"\n" +
	"Raises TypeError if either of the arguments are not integers.\n" +
	"Raises ValueError if either of the arguments are negative."

// math_comb is the parsing of comb's arguments that Argument Clinic
// generates.
func math_comb(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var n, k Value

	if !_PyArg_CheckPositional(ts, "comb", nargs, 2, 2) {
		goto exit
	}
	n = args[0]
	k = args[1]
	return_value = math_comb_impl(ts, module, n, k)

exit:
	return return_value
}

/*[clinic input]
math.comb

    n: object
    k: object
    /

Number of ways to choose k items from n items without repetition and without order.

Evaluates to n! / (k! * (n - k)!) when k <= n and evaluates
to zero when k > n.

Also called the binomial coefficient because it is equivalent
to the coefficient of k-th term in polynomial expansion of the
expression (1 + x)**n.

Raises TypeError if either of the arguments are not integers.
Raises ValueError if either of the arguments are negative.

[clinic start generated code]*/

func math_comb_impl(ts *ThreadState, module, n, k Value) Value {
	const LLONG_MAX = math.MaxInt64
	result := NULL
	var temp Value
	var overflow, cmp int
	var ki, ni int64

	n = PyNumber_Index(ts, n)
	if n.IsNULL() {
		return NULL
	}
	k = PyNumber_Index(ts, k)
	if k.IsNULL() {
		return NULL
	}

	if _PyLong_IsNegative(n) {
		PyErr_SetString(ts, PyExc_ValueError,
			"n must be a non-negative integer")
		goto error
	}
	if _PyLong_IsNegative(k) {
		PyErr_SetString(ts, PyExc_ValueError,
			"k must be a non-negative integer")
		goto error
	}

	ni, overflow = PyLong_AsLongLongAndOverflow(ts, n)
	if overflow == 0 {
		ki, overflow = PyLong_AsLongLongAndOverflow(ts, k)
		if overflow != 0 || ki > ni {
			result = PyLong_FromLong(0)
			goto done
		}

		ki = min(ki, ni-ki)
		if ki > 1 {
			result = perm_comb_small(ts, uint64(ni), uint64(ki), 1)
			goto done
		}
		/* For k == 1 just return the original n in perm_comb(). */
	} else {
		/* k = min(k, n - k) */
		temp = PyNumber_Subtract(ts, n, k)
		if temp.IsNULL() {
			goto error
		}
		if _PyLong_IsNegative(temp) {
			result = PyLong_FromLong(0)
			goto done
		}
		cmp = PyObject_RichCompareBool(ts, temp, k, Py_LT)
		if cmp > 0 {
			k = temp
		} else {
			if cmp < 0 {
				goto error
			}
		}

		ki, overflow = PyLong_AsLongLongAndOverflow(ts, k)
		if overflow != 0 {
			PyErr_Format(ts, PyExc_OverflowError,
				"min(n - k, k) must not exceed %lld",
				int64(LLONG_MAX))
			goto error
		}
	}

	result = perm_comb(ts, n, uint64(ki), 1)

done:
	return result

error:
	return NULL
}

const math_nextafter__doc__ = "nextafter($module, x, y, /, *, steps=None)\n" +
	"--\n" +
	"\n" +
	"Return the floating-point value the given number of steps after x towards y.\n" +
	"\n" +
	"If steps is not specified or is None, it defaults to 1.\n" +
	"\n" +
	"Raises a TypeError, if x or y is not a double, or if steps is not\n" +
	"an integer.  Raises ValueError if steps is negative."

var math_nextafter_parser = _PyArg_Parser{
	keywords: []string{"", "", "steps"},
	fname:    "nextafter",
}

// math_nextafter is the parsing of nextafter's arguments that Argument
// Clinic generates.
func math_nextafter(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	var x, y float64
	steps := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &math_nextafter_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyFloat_CheckExact(args[0]) {
		x = PyFloat_AS_DOUBLE(args[0])
	} else {
		x = PyFloat_AsDouble(ts, args[0])
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if PyFloat_CheckExact(args[1]) {
		y = PyFloat_AS_DOUBLE(args[1])
	} else {
		y = PyFloat_AsDouble(ts, args[1])
		if y == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	steps = args[2]
skip_optional_kwonly:
	return_value = math_nextafter_impl(ts, module, x, y, steps)

exit:
	return return_value
}

/*[clinic input]
math.nextafter

    x: double
    y: double
    /
    *
    steps: object = None

Return the floating-point value the given number of steps after x towards y.

If steps is not specified or is None, it defaults to 1.

Raises a TypeError, if x or y is not a double, or if steps is not
an integer.  Raises ValueError if steps is negative.
[clinic start generated code]*/

func math_nextafter_impl(ts *ThreadState, module Value, x, y float64, steps Value) Value {
	if Is(steps, Py_None) {
		// fast path: we default to one step.
		return PyFloat_FromDouble(libm_nextafter(x, y))
	}
	steps = PyNumber_Index(ts, steps)
	if steps.IsNULL() {
		return NULL
	}
	if _PyLong_IsNegative(steps) {
		PyErr_SetString(ts, PyExc_ValueError,
			"steps must be a non-negative integer")
		return NULL
	}

	usteps_ull := PyLong_AsUnsignedLongLong(ts, steps)
	// Conveniently, uint64_t and double have the same number of bits
	// on all the platforms we care about.
	// So if an overflow occurs, we can just use UINT64_MAX.
	if usteps_ull >= math.MaxUint64 {
		// This branch includes the case where an error occurred, since
		// (unsigned long long)(-1) = ULLONG_MAX >= UINT64_MAX. Note that
		// usteps_ull can be strictly larger than UINT64_MAX on a machine
		// where unsigned long long has width > 64 bits.
		if PyErr_Occurred(ts) != nil {
			if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
				PyErr_Clear(ts)
			} else {
				return NULL
			}
		}
		usteps_ull = math.MaxUint64
	}
	usteps := usteps_ull

	if usteps == 0 {
		return PyFloat_FromDouble(x)
	}
	if math.IsNaN(x) {
		return PyFloat_FromDouble(x)
	}
	if math.IsNaN(y) {
		return PyFloat_FromDouble(y)
	}

	// We assume that double and uint64_t have the same endianness.
	// This is not guaranteed by the C-standard, but it is true for
	// all platforms we care about. (The most likely form of violation
	// would be a "mixed-endian" double.)
	ux, uy := math.Float64bits(x), math.Float64bits(y)
	if ux == uy {
		return PyFloat_FromDouble(x)
	}

	const sign_bit = uint64(1) << 63

	ax := ux &^ sign_bit
	ay := uy &^ sign_bit

	// opposite signs
	if (ux^uy)&sign_bit != 0 {
		// NOTE: ax + ay can never overflow, because their most significant bit
		// ain't set.
		if ax+ay <= usteps {
			return PyFloat_FromDouble(math.Float64frombits(uy))
			// This comparison has to use <, because <= would get +0.0 vs -0.0
			// wrong.
		} else if ax < usteps {
			result := (uy & sign_bit) | (usteps - ax)
			return PyFloat_FromDouble(math.Float64frombits(result))
		} else {
			ux -= usteps
			return PyFloat_FromDouble(math.Float64frombits(ux))
		}
		// same sign
	} else if ax > ay {
		if ax-ay >= usteps {
			ux -= usteps
			return PyFloat_FromDouble(math.Float64frombits(ux))
		} else {
			return PyFloat_FromDouble(math.Float64frombits(uy))
		}
	} else {
		if ay-ax >= usteps {
			ux += usteps
			return PyFloat_FromDouble(math.Float64frombits(ux))
		} else {
			return PyFloat_FromDouble(math.Float64frombits(uy))
		}
	}
}

const math_ulp__doc__ = "ulp($module, x, /)\n" +
	"--\n" +
	"\n" +
	"Return the value of the least significant bit of the float x."

// math_ulp is the parsing of ulp's argument that Argument Clinic
// generates.
func math_ulp(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var x float64
	var _return_value float64

	if PyFloat_CheckExact(arg) {
		x = PyFloat_AS_DOUBLE(arg)
	} else {
		x = PyFloat_AsDouble(ts, arg)
		if x == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	_return_value = math_ulp_impl(ts, module, x)
	if (_return_value == -1.0) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyFloat_FromDouble(_return_value)

exit:
	return return_value
}

/*[clinic input]
math.ulp -> double

    x: double
    /

Return the value of the least significant bit of the float x.
[clinic start generated code]*/

func math_ulp_impl(ts *ThreadState, module Value, x float64) float64 {
	if math.IsNaN(x) {
		return x
	}
	x = math.Abs(x)
	if math.IsInf(x, 0) {
		return x
	}
	inf := math.Inf(1)
	x2 := libm_nextafter(x, inf)
	if math.IsInf(x2, 0) {
		/* special case: x is the largest positive representable float */
		x2 = libm_nextafter(x, -inf)
		return x - x2
	}
	return x2 - x
}

// math_exec adds the constants to the module.
func math_exec(ts *ThreadState, module Value) int {
	if PyModule_Add(ts, module, "pi", PyFloat_FromDouble(Py_MATH_PI)) < 0 {
		return -1
	}
	if PyModule_Add(ts, module, "e", PyFloat_FromDouble(Py_MATH_E)) < 0 {
		return -1
	}
	// 2pi
	if PyModule_Add(ts, module, "tau", PyFloat_FromDouble(Py_MATH_TAU)) < 0 {
		return -1
	}
	if PyModule_Add(ts, module, "inf", PyFloat_FromDouble(math.Inf(1))) < 0 {
		return -1
	}
	if PyModule_Add(ts, module, "nan", PyFloat_FromDouble(math.Abs(Py_NAN))) < 0 {
		return -1
	}
	return 0
}

// math_methods are the functions of the math module.
var math_methods = []PyMethodDef{
	{MlName: "acos", MlMeth: methO(math_acos), MlFlags: METH_O, MlDoc: math_acos_doc},
	{MlName: "acosh", MlMeth: methO(math_acosh), MlFlags: METH_O, MlDoc: math_acosh_doc},
	{MlName: "asin", MlMeth: methO(math_asin), MlFlags: METH_O, MlDoc: math_asin_doc},
	{MlName: "asinh", MlMeth: methO(math_asinh), MlFlags: METH_O, MlDoc: math_asinh_doc},
	{MlName: "atan", MlMeth: methO(math_atan), MlFlags: METH_O, MlDoc: math_atan_doc},
	{MlName: "atan2", MlMeth: methFastcall(math_atan2), MlFlags: METH_FASTCALL, MlDoc: math_atan2_doc},
	{MlName: "atanh", MlMeth: methO(math_atanh), MlFlags: METH_O, MlDoc: math_atanh_doc},
	{MlName: "cbrt", MlMeth: methO(math_cbrt), MlFlags: METH_O, MlDoc: math_cbrt_doc},
	{MlName: "ceil", MlMeth: methO(math_ceil), MlFlags: METH_O, MlDoc: math_ceil__doc__},
	{MlName: "copysign", MlMeth: methFastcall(math_copysign), MlFlags: METH_FASTCALL, MlDoc: math_copysign_doc},
	{MlName: "cos", MlMeth: methO(math_cos), MlFlags: METH_O, MlDoc: math_cos_doc},
	{MlName: "cosh", MlMeth: methO(math_cosh), MlFlags: METH_O, MlDoc: math_cosh_doc},
	{MlName: "degrees", MlMeth: methO(math_degrees), MlFlags: METH_O, MlDoc: math_degrees__doc__},
	{MlName: "dist", MlMeth: methFastcall(math_dist), MlFlags: METH_FASTCALL, MlDoc: math_dist__doc__},
	{MlName: "erf", MlMeth: methO(math_erf), MlFlags: METH_O, MlDoc: math_erf_doc},
	{MlName: "erfc", MlMeth: methO(math_erfc), MlFlags: METH_O, MlDoc: math_erfc_doc},
	{MlName: "exp", MlMeth: methO(math_exp), MlFlags: METH_O, MlDoc: math_exp_doc},
	{MlName: "exp2", MlMeth: methO(math_exp2), MlFlags: METH_O, MlDoc: math_exp2_doc},
	{MlName: "expm1", MlMeth: methO(math_expm1), MlFlags: METH_O, MlDoc: math_expm1_doc},
	{MlName: "fabs", MlMeth: methO(math_fabs), MlFlags: METH_O, MlDoc: math_fabs_doc},
	{MlName: "factorial", MlMeth: methO(math_factorial), MlFlags: METH_O, MlDoc: math_factorial__doc__},
	{MlName: "floor", MlMeth: methO(math_floor), MlFlags: METH_O, MlDoc: math_floor__doc__},
	{MlName: "fma", MlMeth: methFastcall(math_fma), MlFlags: METH_FASTCALL, MlDoc: math_fma__doc__},
	{MlName: "fmod", MlMeth: methFastcall(math_fmod), MlFlags: METH_FASTCALL, MlDoc: math_fmod__doc__},
	{MlName: "frexp", MlMeth: methO(math_frexp), MlFlags: METH_O, MlDoc: math_frexp__doc__},
	{MlName: "fsum", MlMeth: methO(math_fsum), MlFlags: METH_O, MlDoc: math_fsum__doc__},
	{MlName: "gamma", MlMeth: methO(math_gamma), MlFlags: METH_O, MlDoc: math_gamma_doc},
	{MlName: "gcd", MlMeth: methFastcall(math_gcd), MlFlags: METH_FASTCALL, MlDoc: math_gcd__doc__},
	{MlName: "hypot", MlMeth: methFastcall(math_hypot), MlFlags: METH_FASTCALL, MlDoc: math_hypot__doc__},
	{MlName: "isclose", MlMeth: methFastcallKw(math_isclose), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: math_isclose__doc__},
	{MlName: "isfinite", MlMeth: methO(math_isfinite), MlFlags: METH_O, MlDoc: math_isfinite__doc__},
	{MlName: "isinf", MlMeth: methO(math_isinf), MlFlags: METH_O, MlDoc: math_isinf__doc__},
	{MlName: "isnan", MlMeth: methO(math_isnan), MlFlags: METH_O, MlDoc: math_isnan__doc__},
	{MlName: "isqrt", MlMeth: methO(math_isqrt), MlFlags: METH_O, MlDoc: math_isqrt__doc__},
	{MlName: "lcm", MlMeth: methFastcall(math_lcm), MlFlags: METH_FASTCALL, MlDoc: math_lcm__doc__},
	{MlName: "ldexp", MlMeth: methFastcall(math_ldexp), MlFlags: METH_FASTCALL, MlDoc: math_ldexp__doc__},
	{MlName: "lgamma", MlMeth: methO(math_lgamma), MlFlags: METH_O, MlDoc: math_lgamma_doc},
	{MlName: "log", MlMeth: methFastcall(math_log), MlFlags: METH_FASTCALL, MlDoc: math_log_doc},
	{MlName: "log1p", MlMeth: methO(math_log1p), MlFlags: METH_O, MlDoc: math_log1p_doc},
	{MlName: "log10", MlMeth: methO(math_log10), MlFlags: METH_O, MlDoc: math_log10__doc__},
	{MlName: "log2", MlMeth: methO(math_log2), MlFlags: METH_O, MlDoc: math_log2__doc__},
	{MlName: "modf", MlMeth: methO(math_modf), MlFlags: METH_O, MlDoc: math_modf__doc__},
	{MlName: "pow", MlMeth: methFastcall(math_pow), MlFlags: METH_FASTCALL, MlDoc: math_pow__doc__},
	{MlName: "radians", MlMeth: methO(math_radians), MlFlags: METH_O, MlDoc: math_radians__doc__},
	{MlName: "remainder", MlMeth: methFastcall(math_remainder), MlFlags: METH_FASTCALL, MlDoc: math_remainder_doc},
	{MlName: "sin", MlMeth: methO(math_sin), MlFlags: METH_O, MlDoc: math_sin_doc},
	{MlName: "sinh", MlMeth: methO(math_sinh), MlFlags: METH_O, MlDoc: math_sinh_doc},
	{MlName: "sqrt", MlMeth: methO(math_sqrt), MlFlags: METH_O, MlDoc: math_sqrt_doc},
	{MlName: "tan", MlMeth: methO(math_tan), MlFlags: METH_O, MlDoc: math_tan_doc},
	{MlName: "tanh", MlMeth: methO(math_tanh), MlFlags: METH_O, MlDoc: math_tanh_doc},
	{MlName: "sumprod", MlMeth: methFastcall(math_sumprod), MlFlags: METH_FASTCALL, MlDoc: math_sumprod__doc__},
	{MlName: "trunc", MlMeth: methO(math_trunc), MlFlags: METH_O, MlDoc: math_trunc__doc__},
	{MlName: "prod", MlMeth: methFastcallKw(math_prod), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: math_prod__doc__},
	{MlName: "perm", MlMeth: methFastcall(math_perm), MlFlags: METH_FASTCALL, MlDoc: math_perm__doc__},
	{MlName: "comb", MlMeth: methFastcall(math_comb), MlFlags: METH_FASTCALL, MlDoc: math_comb__doc__},
	{MlName: "nextafter", MlMeth: methFastcallKw(math_nextafter), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: math_nextafter__doc__},
	{MlName: "ulp", MlMeth: methO(math_ulp), MlFlags: METH_O, MlDoc: math_ulp__doc__},
}

// math_module_doc is the doc of the module (C's module_doc).
const math_module_doc = "This module provides access to the mathematical functions\n" +
	"defined by the C standard."

// mathmodule is the definition of the math module.
var mathmodule = PyModuleDef{
	MName:    "math",
	MDoc:     math_module_doc,
	MMethods: math_methods,
	MExec:    math_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_math makes the math module.
func PyInit_math(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &mathmodule)
}

func init() {
	PyImport_AppendInittab("math", PyInit_math)
}
