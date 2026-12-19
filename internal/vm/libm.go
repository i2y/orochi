// The functions of the C library's libm that float, complex and the math
// modules call (moved here from floatobject.go, where they were written).

package vm

import (
	"math"

	"github.com/i2y/orochi/internal/coremath"
)

// orochi: CPython's results are those of the platform's libm, which Go
// does not have, and whose results Go's math package does not reproduce
// (measured against macOS's libm on random arguments, math.Pow differs in
// 86% of the results, by up to 35 ulps, math.Cos near multiples of pi/2 by
// many ulps). These functions return what macOS's libm returns for special
// values (NaN payloads and signs included), and otherwise the correctly
// rounded results (ties to even) of internal/coremath, the translation of
// CORE-MATH's functions: macOS's and glibc's pow, exp, log, sin, cos and
// atan2 round correctly for all but a small fraction of arguments. On random arguments, macOS's results differ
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

// libm_atan2 is atan2(y, x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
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
	return coremath.Atan2(y, x)
}

// libm_cos is cos(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_cos(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(math.Abs(x))
	}
	if math.IsInf(x, 0) {
		return Py_NAN
	}
	return coremath.Cos(x)
}

// libm_sin is sin(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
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
	return coremath.Sin(x)
}

// libm_exp is exp(x), correctly rounded: internal/coremath's, the
// translation of CORE-MATH. orochi: the double-double exp that libm_pow uses
// is 1 ulp off for some arguments (TestLibmMatchesCoremath).
func libm_exp(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	return coremath.Exp(x)
}

// libm_log is log(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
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
	return coremath.Log(x)
}

// libm_pow is pow(x, y), correctly rounded: internal/coremath's, with C99's
// special cases and the special values of macOS's libm.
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
	case x < 0 && y != math.Trunc(y):
		// domain error
		return Py_NAN
	}
	return coremath.Pow(x, y)
}

// The functions below were added for the math module (mathmodule.go).
// orochi: they return what macOS's libm returns for special values: the
// NaN of a NaN argument, quieted (log1p, log2, log10 and cbrt return it
// as it is, and acos and cosh change its sign as macOS's do), NaN with no
// payload (Py_NAN) for an argument outside the domain (with the sign of
// the argument for asin), and C99's values for zeros and infinities.
// Other results are internal/coremath's, rounded correctly: macOS's arm64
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

// libm_sincos returns libm_sin(x) and libm_cos(x).
func libm_sincos(x float64) (float64, float64) {
	return libm_sin(x), libm_cos(x)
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

// libm_cbrt is cbrt(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_cbrt(x float64) float64 {
	if math.IsNaN(x) || x == 0 || math.IsInf(x, 0) {
		return x
	}
	return coremath.Cbrt(x)
}

// libm_exp2 is exp2(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_exp2(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	return coremath.Exp2(x)
}

// libm_expm1 is expm1(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_expm1(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	return coremath.Expm1(x)
}

// libm_log1p is log1p(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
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
	}
	return coremath.Log1p(x)
}

// libm_log2 is log2(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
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
	return coremath.Log2(x)
}

// libm_log10 is log10(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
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
	return coremath.Log10(x)
}

// libm_tan is tan(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_tan(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case math.IsInf(x, 0):
		return Py_NAN
	}
	return coremath.Tan(x)
}

// libm_atan is atan(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_atan(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	return coremath.Atan(x)
}

// libm_asin is asin(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_asin(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case math.Abs(x) > 1:
		return math.Copysign(Py_NAN, x)
	}
	return coremath.Asin(x)
}

// libm_acos is acos(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_acos(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(-x)
	case math.Abs(x) > 1:
		return Py_NAN
	}
	return coremath.Acos(x)
}

// libm_sinh is sinh(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_sinh(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	return coremath.Sinh(x)
}

// libm_cosh is cosh(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_cosh(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(math.Abs(x))
	}
	return coremath.Cosh(x)
}

// libm_tanh is tanh(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_tanh(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	return coremath.Tanh(x)
}

// libm_asinh is asinh(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_asinh(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	return coremath.Asinh(x)
}

// libm_acosh is acosh(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_acosh(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case x < 1:
		return Py_NAN
	}
	return coremath.Acosh(x)
}

// libm_atanh is atanh(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_atanh(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return libm_quiet(x)
	case math.Abs(x) > 1:
		return Py_NAN
	}
	return coremath.Atanh(x)
}

// libm_erf is erf(x), correctly rounded: internal/coremath's, with
// the special values of macOS's libm.
func libm_erf(x float64) float64 {
	if math.IsNaN(x) {
		return libm_quiet(x)
	}
	return coremath.Erf(x)
}

// libm_erfc is erfc(x), correctly rounded: internal/coremath's, with the
// special values of macOS's libm, and 0 from 27.2 up as macOS's.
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
	}
	return coremath.Erfc(x)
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
