// Translates Modules/cmathmodule.c of CPython 3.14.6, with the argument
// parsing of Modules/clinic/cmathmodule.c.h before each function it parses
// for: the built-in module cmath. Modules/_math.h's _Py_log1p is
// mathmodule.go's m_log1p. Python/pymath.c and
// Include/internal/pycore_pymath.h hold nothing the module uses on
// orochi's targets.
//
// orochi: how this differs from CPython:
//   - The functions of the C library's libm are libm.go's, which return
//     what macOS's libm returns for special values, exactly what it returns
//     for the exact functions, and the others rounded correctly. macOS's
//     arm64 libm is not correctly rounded (see the top comments of libm.go
//     and mathmodule.go), so results of cmath's functions can differ from
//     CPython's on macOS by the small number of ulps that the different
//     last bits of its elementary functions cause.
//   - C's errno is ts.errno (see the top of fileutils.go). macOS's libm
//     never sets errno, and the libm functions leave it as it is; the
//     module's own functions set it as in C.
//   - Where clang contracts a multiplication and an addition or subtraction
//     of one expression into a fused multiply-add in CPython's macOS arm64
//     build (the sums and differences of two products in acos, acosh,
//     asinh, atanh, c_log and tanh), the Go code calls math.FMA. In each
//     such expression clang fuses the first product and rounds the second
//     one first; an explicit float64 conversion keeps Go from fusing the
//     second. Everywhere else, an explicit float64 conversion keeps Go
//     from fusing a product into a later addition.
//   - CM_SQRT_LARGE_DOUBLE, CM_LOG_LARGE_DOUBLE and CM_SQRT_DBL_MIN are
//     constants with the values that the C macros' sqrt and log calls
//     have for their constant arguments on macOS (the same values the
//     correctly rounded functions give). Making them calls through
//     libm.go in package-variable initializers would use libm.go's tables
//     before its init function fills them.
//   - SPECIAL_VALUE is a function that returns the value and whether the
//     argument was special, where C's macro returns the value from the
//     enclosing function. NEGZERO is C's -0. in the tables: Go's
//     floating-point constants have no signed zero.
//   - _Py_c_quot and _Py_c_abs return the errno they set as a second
//     result (complexobject.go); their callers here merge it into
//     ts.errno as C's writes to the errno variable do.
//   - The module has no state (m_size is 0) and no types. The slots
//     Py_mod_multiple_interpreters and Py_mod_gil are left out: orochi's
//     PyModuleDef has no slots, and its modules support every interpreter.
//   - The C static module_doc is cmath_module_doc (the package is one
//     namespace). Py_BuildValue("dd", ...) is PyTuple_Pack of the floats.

package vm

import "math"

/* Complex math module */

/* much code borrowed from mathmodule.c */

/* we need DBL_MAX, DBL_MIN, DBL_EPSILON, DBL_MANT_DIG and FLT_RADIX from
   float.h.  We assume that FLT_RADIX is either 2 or 16. */

// DBL_MAX and DBL_MIN are float.h's largest finite double and smallest
// positive normal double. DBL_MANT_DIG (53) is pystrtod.go's.
const (
	DBL_MAX = math.MaxFloat64
	DBL_MIN = 0x1p-1022
)

// M_LN2 is the natural log of 2; M_LN10, of 10.
const (
	M_LN2  = 0.6931471805599453094
	M_LN10 = 2.302585092994045684
)

/*
   CM_LARGE_DOUBLE is used to avoid spurious overflow in the sqrt, log,
   inverse trig and inverse hyperbolic trig functions.  Its log is used in the
   evaluation of exp, cos, cosh, sin, sinh, tan, and tanh to avoid unnecessary
   overflow.
*/

const (
	CM_LARGE_DOUBLE      = DBL_MAX / 4.
	CM_SQRT_LARGE_DOUBLE = 0x1.fffffffffffffp+510 // sqrt(CM_LARGE_DOUBLE)
	CM_LOG_LARGE_DOUBLE  = 0x1.6232bdd7abcd2p+9   // log(CM_LARGE_DOUBLE)
	CM_SQRT_DBL_MIN      = 0x1p-511               // sqrt(DBL_MIN)
)

/*
   CM_SCALE_UP is an odd integer chosen such that multiplication by
   2**CM_SCALE_UP is sufficient to turn a subnormal into a normal.
   CM_SCALE_DOWN is (-(CM_SCALE_UP+1)/2).  These scalings are used to compute
   square roots accurately when the real and imaginary parts of the argument
   are subnormal.
*/

// FLT_RADIX is 2 on orochi's targets.
const (
	CM_SCALE_UP   = 2*(DBL_MANT_DIG/2) + 1
	CM_SCALE_DOWN = -(CM_SCALE_UP + 1) / 2
)

/* Code to deal with special values (infinities, NaNs, etc.). */

/* special_type takes a double and returns an integer code indicating
   the type of the double as follows:
*/

type special_types int

const (
	ST_NINF  special_types = iota /* 0, negative infinity */
	ST_NEG                        /* 1, negative finite number (nonzero) */
	ST_NZERO                      /* 2, -0. */
	ST_PZERO                      /* 3, +0. */
	ST_POS                        /* 4, positive finite number (nonzero) */
	ST_PINF                       /* 5, positive infinity */
	ST_NAN                        /* 6, Not a Number */
)

func special_type(d float64) special_types {
	if isfinite(d) {
		if d != 0 {
			if libm_copysign(1., d) == 1. {
				return ST_POS
			} else {
				return ST_NEG
			}
		} else {
			if libm_copysign(1., d) == 1. {
				return ST_PZERO
			} else {
				return ST_NZERO
			}
		}
	}
	if math.IsNaN(d) {
		return ST_NAN
	}
	if libm_copysign(1., d) == 1. {
		return ST_PINF
	} else {
		return ST_NINF
	}
}

// SPECIAL_VALUE is the macro: the table entry for z and true when either
// part of z is not finite, with errno set to 0 as the macro sets it.
func SPECIAL_VALUE(ts *ThreadState, z Py_complex, table [7][7]Py_complex) (Py_complex, bool) {
	if !isfinite(z.real) || !isfinite(z.imag) {
		ts.errno = 0
		return table[special_type(z.real)][special_type(z.imag)], true
	}
	return Py_complex{}, false
}

const (
	P   = Py_MATH_PI
	P14 = 0.25 * Py_MATH_PI
	P12 = 0.5 * Py_MATH_PI
	P34 = 0.75 * Py_MATH_PI
	U   = -9.5426319407711027e33 /* unlikely value, used as placeholder */
)

var (
	INF = math.Inf(1)
	N   = Py_NAN
	// NEGZERO is C's -0.: Go's floating-point constants have no signed
	// zero, so a -0. literal in a composite literal is +0.
	NEGZERO = math.Copysign(0, -1)
)

/* First, the C functions that do the real work.  Each of the c_*
   functions computes and returns the C99 Annex G recommended result
   and also sets errno as follows: errno = 0 if no floating-point
   exception is associated with the result; errno = EDOM if C99 Annex
   G recommends raising divide-by-zero or invalid for this result; and
   errno = ERANGE where the overflow floating-point signal should be
   raised.
*/

var acos_special_values = [7][7]Py_complex{
	{{P34, INF}, {P, INF}, {P, INF}, {P, -INF}, {P, -INF}, {P34, -INF}, {N, INF}},
	{{P12, INF}, {U, U}, {U, U}, {U, U}, {U, U}, {P12, -INF}, {N, N}},
	{{P12, INF}, {U, U}, {P12, 0.}, {P12, NEGZERO}, {U, U}, {P12, -INF}, {P12, N}},
	{{P12, INF}, {U, U}, {P12, 0.}, {P12, NEGZERO}, {U, U}, {P12, -INF}, {P12, N}},
	{{P12, INF}, {U, U}, {U, U}, {U, U}, {U, U}, {P12, -INF}, {N, N}},
	{{P14, INF}, {0., INF}, {0., INF}, {0., -INF}, {0., -INF}, {P14, -INF}, {N, INF}},
	{{N, INF}, {N, N}, {N, N}, {N, N}, {N, N}, {N, -INF}, {N, N}},
}

const cmath_acos__doc__ = "acos($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the arc cosine of z."

// cmath_acos is the parsing of acos's argument and the errno handling
// that Argument Clinic generates.
func cmath_acos(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_acos_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.acos -> Py_complex_protected

    z: Py_complex_protected
    /

Return the arc cosine of z.
[clinic start generated code]*/

func cmath_acos_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	var s1, s2, r Py_complex

	if r, special := SPECIAL_VALUE(ts, z, acos_special_values); special {
		return r
	}

	if libm_fabs(z.real) > CM_LARGE_DOUBLE || libm_fabs(z.imag) > CM_LARGE_DOUBLE {
		/* avoid unnecessary overflow for large arguments */
		r.real = libm_atan2(libm_fabs(z.imag), z.real)
		r.imag = -libm_copysign(libm_log(libm_hypot(z.real/2., z.imag/2.))+
			M_LN2*2., z.imag)
	} else {
		s1.real = 1. - z.real
		s1.imag = -z.imag
		s1 = cmath_sqrt_impl(ts, module, s1)
		s2.real = 1. + z.real
		s2.imag = z.imag
		s2 = cmath_sqrt_impl(ts, module, s2)
		r.real = 2. * libm_atan2(s1.real, s2.real)
		// orochi: the first product and the subtraction are contracted
		// as clang does; the second product is rounded first.
		r.imag = libm_asinh(math.FMA(s2.real, s1.imag, -float64(s2.imag*s1.real)))
	}
	ts.errno = 0
	return r
}

var acosh_special_values = [7][7]Py_complex{
	{{INF, -P34}, {INF, -P}, {INF, -P}, {INF, P}, {INF, P}, {INF, P34}, {INF, N}},
	{{INF, -P12}, {U, U}, {U, U}, {U, U}, {U, U}, {INF, P12}, {N, N}},
	{{INF, -P12}, {U, U}, {0., -P12}, {0., P12}, {U, U}, {INF, P12}, {N, P12}},
	{{INF, -P12}, {U, U}, {0., -P12}, {0., P12}, {U, U}, {INF, P12}, {N, P12}},
	{{INF, -P12}, {U, U}, {U, U}, {U, U}, {U, U}, {INF, P12}, {N, N}},
	{{INF, -P14}, {INF, NEGZERO}, {INF, NEGZERO}, {INF, 0.}, {INF, 0.}, {INF, P14}, {INF, N}},
	{{INF, N}, {N, N}, {N, N}, {N, N}, {N, N}, {INF, N}, {N, N}},
}

const cmath_acosh__doc__ = "acosh($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the inverse hyperbolic cosine of z."

// cmath_acosh is the parsing of acosh's argument and the errno handling
// that Argument Clinic generates.
func cmath_acosh(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_acosh_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.acosh = cmath.acos

Return the inverse hyperbolic cosine of z.
[clinic start generated code]*/

func cmath_acosh_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	var s1, s2, r Py_complex

	if r, special := SPECIAL_VALUE(ts, z, acosh_special_values); special {
		return r
	}

	if libm_fabs(z.real) > CM_LARGE_DOUBLE || libm_fabs(z.imag) > CM_LARGE_DOUBLE {
		/* avoid unnecessary overflow for large arguments */
		r.real = libm_log(libm_hypot(z.real/2., z.imag/2.)) + M_LN2*2.
		r.imag = libm_atan2(z.imag, z.real)
	} else {
		s1.real = z.real - 1.
		s1.imag = z.imag
		s1 = cmath_sqrt_impl(ts, module, s1)
		s2.real = z.real + 1.
		s2.imag = z.imag
		s2 = cmath_sqrt_impl(ts, module, s2)
		// orochi: the first product and the addition are contracted as
		// clang does; the second product is rounded first.
		r.real = libm_asinh(math.FMA(s1.real, s2.real, float64(s1.imag*s2.imag)))
		r.imag = 2. * libm_atan2(s1.imag, s2.real)
	}
	ts.errno = 0
	return r
}

const cmath_asin__doc__ = "asin($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the arc sine of z."

// cmath_asin is the parsing of asin's argument and the errno handling
// that Argument Clinic generates.
func cmath_asin(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_asin_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.asin = cmath.acos

Return the arc sine of z.
[clinic start generated code]*/

func cmath_asin_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	/* asin(z) = -i asinh(iz) */
	var s, r Py_complex
	s.real = -z.imag
	s.imag = z.real
	s = cmath_asinh_impl(ts, module, s)
	r.real = s.imag
	r.imag = -s.real
	return r
}

var asinh_special_values = [7][7]Py_complex{
	{{-INF, -P14}, {-INF, NEGZERO}, {-INF, NEGZERO}, {-INF, 0.}, {-INF, 0.}, {-INF, P14}, {-INF, N}},
	{{-INF, -P12}, {U, U}, {U, U}, {U, U}, {U, U}, {-INF, P12}, {N, N}},
	{{-INF, -P12}, {U, U}, {NEGZERO, NEGZERO}, {NEGZERO, 0.}, {U, U}, {-INF, P12}, {N, N}},
	{{INF, -P12}, {U, U}, {0., NEGZERO}, {0., 0.}, {U, U}, {INF, P12}, {N, N}},
	{{INF, -P12}, {U, U}, {U, U}, {U, U}, {U, U}, {INF, P12}, {N, N}},
	{{INF, -P14}, {INF, NEGZERO}, {INF, NEGZERO}, {INF, 0.}, {INF, 0.}, {INF, P14}, {INF, N}},
	{{INF, N}, {N, N}, {N, NEGZERO}, {N, 0.}, {N, N}, {INF, N}, {N, N}},
}

const cmath_asinh__doc__ = "asinh($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the inverse hyperbolic sine of z."

// cmath_asinh is the parsing of asinh's argument and the errno handling
// that Argument Clinic generates.
func cmath_asinh(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_asinh_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.asinh = cmath.acos

Return the inverse hyperbolic sine of z.
[clinic start generated code]*/

func cmath_asinh_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	var s1, s2, r Py_complex

	if r, special := SPECIAL_VALUE(ts, z, asinh_special_values); special {
		return r
	}

	if libm_fabs(z.real) > CM_LARGE_DOUBLE || libm_fabs(z.imag) > CM_LARGE_DOUBLE {
		if z.imag >= 0. {
			r.real = libm_copysign(libm_log(libm_hypot(z.real/2., z.imag/2.))+
				M_LN2*2., z.real)
		} else {
			r.real = -libm_copysign(libm_log(libm_hypot(z.real/2., z.imag/2.))+
				M_LN2*2., -z.real)
		}
		r.imag = libm_atan2(z.imag, libm_fabs(z.real))
	} else {
		s1.real = 1. + z.imag
		s1.imag = -z.real
		s1 = cmath_sqrt_impl(ts, module, s1)
		s2.real = 1. - z.imag
		s2.imag = z.real
		s2 = cmath_sqrt_impl(ts, module, s2)
		// orochi: the first product and the subtraction are contracted
		// as clang does; the second product is rounded first.
		r.real = libm_asinh(math.FMA(s1.real, s2.imag, -float64(s2.real*s1.imag)))
		r.imag = libm_atan2(z.imag, math.FMA(s1.real, s2.real, -float64(s1.imag*s2.imag)))
	}
	ts.errno = 0
	return r
}

const cmath_atan__doc__ = "atan($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the arc tangent of z."

// cmath_atan is the parsing of atan's argument and the errno handling
// that Argument Clinic generates.
func cmath_atan(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_atan_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.atan = cmath.acos

Return the arc tangent of z.
[clinic start generated code]*/

func cmath_atan_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	/* atan(z) = -i atanh(iz) */
	var s, r Py_complex
	s.real = -z.imag
	s.imag = z.real
	s = cmath_atanh_impl(ts, module, s)
	r.real = s.imag
	r.imag = -s.real
	return r
}

var atanh_special_values = [7][7]Py_complex{
	{{NEGZERO, -P12}, {NEGZERO, -P12}, {NEGZERO, -P12}, {NEGZERO, P12}, {NEGZERO, P12}, {NEGZERO, P12}, {NEGZERO, N}},
	{{NEGZERO, -P12}, {U, U}, {U, U}, {U, U}, {U, U}, {NEGZERO, P12}, {N, N}},
	{{NEGZERO, -P12}, {U, U}, {NEGZERO, NEGZERO}, {NEGZERO, 0.}, {U, U}, {NEGZERO, P12}, {NEGZERO, N}},
	{{0., -P12}, {U, U}, {0., NEGZERO}, {0., 0.}, {U, U}, {0., P12}, {0., N}},
	{{0., -P12}, {U, U}, {U, U}, {U, U}, {U, U}, {0., P12}, {N, N}},
	{{0., -P12}, {0., -P12}, {0., -P12}, {0., P12}, {0., P12}, {0., P12}, {0., N}},
	{{0., -P12}, {N, N}, {N, N}, {N, N}, {N, N}, {0., P12}, {N, N}},
}

const cmath_atanh__doc__ = "atanh($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the inverse hyperbolic tangent of z."

// cmath_atanh is the parsing of atanh's argument and the errno handling
// that Argument Clinic generates.
func cmath_atanh(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_atanh_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.atanh = cmath.acos

Return the inverse hyperbolic tangent of z.
[clinic start generated code]*/

func cmath_atanh_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	var r Py_complex
	var ay, h float64

	if r, special := SPECIAL_VALUE(ts, z, atanh_special_values); special {
		return r
	}

	/* Reduce to case where z.real >= 0., using atanh(z) = -atanh(-z). */
	if z.real < 0. {
		return _Py_c_neg(cmath_atanh_impl(ts, module, _Py_c_neg(z)))
	}

	ay = libm_fabs(z.imag)
	if z.real > CM_SQRT_LARGE_DOUBLE || ay > CM_SQRT_LARGE_DOUBLE {
		/*
		   if abs(z) is large then we use the approximation
		   atanh(z) ~ 1/z +/- i*pi/2 (+/- depending on the sign
		   of z.imag)
		*/
		h = libm_hypot(z.real/2., z.imag/2.) /* safe from overflow */
		r.real = z.real / 4. / h / h
		r.imag = libm_copysign(Py_MATH_PI/2., z.imag)
		ts.errno = 0
	} else if z.real == 1. && ay < CM_SQRT_DBL_MIN {
		/* C99 standard says:  atanh(1+/-0.) should be inf +/- 0i */
		if ay == 0. {
			r.real = INF
			r.imag = z.imag
			ts.errno = EDOM
		} else {
			r.real = -libm_log(libm_sqrt(ay) / libm_sqrt(libm_hypot(ay, 2.)))
			r.imag = libm_copysign(libm_atan2(2., -ay)/2, z.imag)
			ts.errno = 0
		}
	} else {
		// orochi: the product of 1-z.real and itself and the addition
		// are contracted as clang does; ay*ay is rounded first.
		den := math.FMA(1-z.real, 1-z.real, float64(ay*ay))
		r.real = m_log1p(4.*z.real/den) / 4.
		// orochi: the first product and the subtraction are contracted
		// as clang does; ay*ay is rounded first.
		r.imag = -libm_atan2(-2.*z.imag, math.FMA(1-z.real, 1+z.real, -float64(ay*ay))) / 2.
		ts.errno = 0
	}
	return r
}

const cmath_cos__doc__ = "cos($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the cosine of z."

// cmath_cos is the parsing of cos's argument and the errno handling
// that Argument Clinic generates.
func cmath_cos(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_cos_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.cos = cmath.acos

Return the cosine of z.
[clinic start generated code]*/

func cmath_cos_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	/* cos(z) = cosh(iz) */
	var r Py_complex
	r.real = -z.imag
	r.imag = z.real
	r = cmath_cosh_impl(ts, module, r)
	return r
}

/* cosh(infinity + i*y) needs to be dealt with specially */
var cosh_special_values = [7][7]Py_complex{
	{{INF, N}, {U, U}, {INF, 0.}, {INF, NEGZERO}, {U, U}, {INF, N}, {INF, N}},
	{{N, N}, {U, U}, {U, U}, {U, U}, {U, U}, {N, N}, {N, N}},
	{{N, 0.}, {U, U}, {1., 0.}, {1., NEGZERO}, {U, U}, {N, 0.}, {N, 0.}},
	{{N, 0.}, {U, U}, {1., NEGZERO}, {1., 0.}, {U, U}, {N, 0.}, {N, 0.}},
	{{N, N}, {U, U}, {U, U}, {U, U}, {U, U}, {N, N}, {N, N}},
	{{INF, N}, {U, U}, {INF, NEGZERO}, {INF, 0.}, {U, U}, {INF, N}, {INF, N}},
	{{N, N}, {N, N}, {N, 0.}, {N, 0.}, {N, N}, {N, N}, {N, N}},
}

const cmath_cosh__doc__ = "cosh($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the hyperbolic cosine of z."

// cmath_cosh is the parsing of cosh's argument and the errno handling
// that Argument Clinic generates.
func cmath_cosh(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_cosh_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.cosh = cmath.acos

Return the hyperbolic cosine of z.
[clinic start generated code]*/

func cmath_cosh_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	var r Py_complex
	var x_minus_one float64

	/* special treatment for cosh(+/-inf + iy) if y is not a NaN */
	if !isfinite(z.real) || !isfinite(z.imag) {
		if math.IsInf(z.real, 0) && isfinite(z.imag) && z.imag != 0. {
			if z.real > 0 {
				r.real = libm_copysign(INF, libm_cos(z.imag))
				r.imag = libm_copysign(INF, libm_sin(z.imag))
			} else {
				r.real = libm_copysign(INF, libm_cos(z.imag))
				r.imag = -libm_copysign(INF, libm_sin(z.imag))
			}
		} else {
			r = cosh_special_values[special_type(z.real)][special_type(z.imag)]
		}
		/* need to set errno = EDOM if y is +/- infinity and x is not
		   a NaN */
		if math.IsInf(z.imag, 0) && !math.IsNaN(z.real) {
			ts.errno = EDOM
		} else {
			ts.errno = 0
		}
		return r
	}

	if libm_fabs(z.real) > CM_LOG_LARGE_DOUBLE {
		/* deal correctly with cases where cosh(z.real) overflows but
		   cosh(z) does not. */
		x_minus_one = z.real - libm_copysign(1., z.real)
		r.real = libm_cos(z.imag) * libm_cosh(x_minus_one) * Py_MATH_E
		r.imag = libm_sin(z.imag) * libm_sinh(x_minus_one) * Py_MATH_E
	} else {
		r.real = libm_cos(z.imag) * libm_cosh(z.real)
		r.imag = libm_sin(z.imag) * libm_sinh(z.real)
	}
	/* detect overflow, and set errno accordingly */
	if math.IsInf(r.real, 0) || math.IsInf(r.imag, 0) {
		ts.errno = ERANGE
	} else {
		ts.errno = 0
	}
	return r
}

/*
exp(infinity + i*y) and exp(-infinity + i*y) need special treatment for

	finite y
*/
var exp_special_values = [7][7]Py_complex{
	{{0., 0.}, {U, U}, {0., NEGZERO}, {0., 0.}, {U, U}, {0., 0.}, {0., 0.}},
	{{N, N}, {U, U}, {U, U}, {U, U}, {U, U}, {N, N}, {N, N}},
	{{N, N}, {U, U}, {1., NEGZERO}, {1., 0.}, {U, U}, {N, N}, {N, N}},
	{{N, N}, {U, U}, {1., NEGZERO}, {1., 0.}, {U, U}, {N, N}, {N, N}},
	{{N, N}, {U, U}, {U, U}, {U, U}, {U, U}, {N, N}, {N, N}},
	{{INF, N}, {U, U}, {INF, NEGZERO}, {INF, 0.}, {U, U}, {INF, N}, {INF, N}},
	{{N, N}, {N, N}, {N, NEGZERO}, {N, 0.}, {N, N}, {N, N}, {N, N}},
}

const cmath_exp__doc__ = "exp($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the exponential value e**z."

// cmath_exp is the parsing of exp's argument and the errno handling
// that Argument Clinic generates.
func cmath_exp(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_exp_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.exp = cmath.acos

Return the exponential value e**z.
[clinic start generated code]*/

func cmath_exp_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	var r Py_complex
	var l float64

	if !isfinite(z.real) || !isfinite(z.imag) {
		if math.IsInf(z.real, 0) && isfinite(z.imag) && z.imag != 0. {
			if z.real > 0 {
				r.real = libm_copysign(INF, libm_cos(z.imag))
				r.imag = libm_copysign(INF, libm_sin(z.imag))
			} else {
				r.real = libm_copysign(0., libm_cos(z.imag))
				r.imag = libm_copysign(0., libm_sin(z.imag))
			}
		} else {
			r = exp_special_values[special_type(z.real)][special_type(z.imag)]
		}
		/* need to set errno = EDOM if y is +/- infinity and x is not
		   a NaN and not -infinity */
		if math.IsInf(z.imag, 0) && (isfinite(z.real) || (math.IsInf(z.real, 0) && z.real > 0)) {
			ts.errno = EDOM
		} else {
			ts.errno = 0
		}
		return r
	}

	if z.real > CM_LOG_LARGE_DOUBLE {
		l = libm_exp(z.real - 1.)
		r.real = l * libm_cos(z.imag) * Py_MATH_E
		r.imag = l * libm_sin(z.imag) * Py_MATH_E
	} else {
		l = libm_exp(z.real)
		r.real = l * libm_cos(z.imag)
		r.imag = l * libm_sin(z.imag)
	}
	/* detect overflow, and set errno accordingly */
	if math.IsInf(r.real, 0) || math.IsInf(r.imag, 0) {
		ts.errno = ERANGE
	} else {
		ts.errno = 0
	}
	return r
}

var log_special_values = [7][7]Py_complex{
	{{INF, -P34}, {INF, -P}, {INF, -P}, {INF, P}, {INF, P}, {INF, P34}, {INF, N}},
	{{INF, -P12}, {U, U}, {U, U}, {U, U}, {U, U}, {INF, P12}, {N, N}},
	{{INF, -P12}, {U, U}, {-INF, -P}, {-INF, P}, {U, U}, {INF, P12}, {N, N}},
	{{INF, -P12}, {U, U}, {-INF, NEGZERO}, {-INF, 0.}, {U, U}, {INF, P12}, {N, N}},
	{{INF, -P12}, {U, U}, {U, U}, {U, U}, {U, U}, {INF, P12}, {N, N}},
	{{INF, -P14}, {INF, NEGZERO}, {INF, NEGZERO}, {INF, 0.}, {INF, 0.}, {INF, P14}, {INF, N}},
	{{INF, N}, {N, N}, {N, N}, {N, N}, {N, N}, {INF, N}, {N, N}},
}

func c_log(ts *ThreadState, z Py_complex) Py_complex {
	/*
	   The usual formula for the real part is log(hypot(z.real, z.imag)).
	   There are four situations where this formula is potentially
	   problematic:

	   (1) the absolute value of z is subnormal.  Then hypot is subnormal,
	   so has fewer than the usual number of bits of accuracy, hence may
	   have large relative error.  This then gives a large absolute error
	   in the log.  This can be solved by rescaling z by a suitable power
	   of 2.

	   (2) the absolute value of z is greater than DBL_MAX (e.g. when both
	   z.real and z.imag are within a factor of 1/sqrt(2) of DBL_MAX)
	   Again, rescaling solves this.

	   (3) the absolute value of z is close to 1.  In this case it's
	   difficult to achieve good accuracy, at least in part because a
	   change of 1ulp in the real or imaginary part of z can result in a
	   change of billions of ulps in the correctly rounded answer.

	   (4) z = 0.  The simplest thing to do here is to call the
	   floating-point log with an argument of 0, and let its behaviour
	   (returning -infinity, signaling a floating-point exception, setting
	   errno, or whatever) determine that of c_log.  So the usual formula
	   is fine here.

	*/

	var r Py_complex
	var ax, ay, am, an, h float64

	if r, special := SPECIAL_VALUE(ts, z, log_special_values); special {
		return r
	}

	ax = libm_fabs(z.real)
	ay = libm_fabs(z.imag)

	if ax > CM_LARGE_DOUBLE || ay > CM_LARGE_DOUBLE {
		r.real = libm_log(libm_hypot(ax/2., ay/2.)) + M_LN2
	} else if ax < DBL_MIN && ay < DBL_MIN {
		if ax > 0. || ay > 0. {
			/* catch cases where hypot(ax, ay) is subnormal */
			r.real = libm_log(libm_hypot(libm_ldexp(ax, DBL_MANT_DIG),
				libm_ldexp(ay, DBL_MANT_DIG))) - DBL_MANT_DIG*M_LN2
		} else {
			/* log(+/-0. +/- 0i) */
			r.real = -INF
			r.imag = libm_atan2(z.imag, z.real)
			ts.errno = EDOM
			return r
		}
	} else {
		h = libm_hypot(ax, ay)
		if 0.71 <= h && h <= 1.73 {
			if ax > ay {
				am, an = ax, ay
			} else {
				am, an = ay, ax
			}
			// orochi: the product of am-1 and am+1 and the addition are
			// contracted as clang does; an*an is rounded first.
			r.real = m_log1p(math.FMA(am-1, am+1, float64(an*an))) / 2.
		} else {
			r.real = libm_log(h)
		}
	}
	r.imag = libm_atan2(z.imag, z.real)
	ts.errno = 0
	return r
}

const cmath_log10__doc__ = "log10($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the base-10 logarithm of z."

// cmath_log10 is the parsing of log10's argument and the errno handling
// that Argument Clinic generates.
func cmath_log10(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_log10_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.log10 = cmath.acos

Return the base-10 logarithm of z.
[clinic start generated code]*/

func cmath_log10_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	var r Py_complex
	var errno_save int

	r = c_log(ts, z)
	errno_save = ts.errno /* just in case the divisions affect errno */
	r.real = r.real / M_LN10
	r.imag = r.imag / M_LN10
	ts.errno = errno_save
	return r
}

const cmath_sin__doc__ = "sin($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the sine of z."

// cmath_sin is the parsing of sin's argument and the errno handling
// that Argument Clinic generates.
func cmath_sin(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_sin_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.sin = cmath.acos

Return the sine of z.
[clinic start generated code]*/

func cmath_sin_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	/* sin(z) = -i sin(iz) */
	var s, r Py_complex
	s.real = -z.imag
	s.imag = z.real
	s = cmath_sinh_impl(ts, module, s)
	r.real = s.imag
	r.imag = -s.real
	return r
}

/* sinh(infinity + i*y) needs to be dealt with specially */
var sinh_special_values = [7][7]Py_complex{
	{{INF, N}, {U, U}, {-INF, NEGZERO}, {-INF, 0.}, {U, U}, {INF, N}, {INF, N}},
	{{N, N}, {U, U}, {U, U}, {U, U}, {U, U}, {N, N}, {N, N}},
	{{0., N}, {U, U}, {NEGZERO, NEGZERO}, {NEGZERO, 0.}, {U, U}, {0., N}, {0., N}},
	{{0., N}, {U, U}, {0., NEGZERO}, {0., 0.}, {U, U}, {0., N}, {0., N}},
	{{N, N}, {U, U}, {U, U}, {U, U}, {U, U}, {N, N}, {N, N}},
	{{INF, N}, {U, U}, {INF, NEGZERO}, {INF, 0.}, {U, U}, {INF, N}, {INF, N}},
	{{N, N}, {N, N}, {N, NEGZERO}, {N, 0.}, {N, N}, {N, N}, {N, N}},
}

const cmath_sinh__doc__ = "sinh($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the hyperbolic sine of z."

// cmath_sinh is the parsing of sinh's argument and the errno handling
// that Argument Clinic generates.
func cmath_sinh(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_sinh_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.sinh = cmath.acos

Return the hyperbolic sine of z.
[clinic start generated code]*/

func cmath_sinh_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	var r Py_complex
	var x_minus_one float64

	/* special treatment for sinh(+/-inf + iy) if y is finite and
	   nonzero */
	if !isfinite(z.real) || !isfinite(z.imag) {
		if math.IsInf(z.real, 0) && isfinite(z.imag) && z.imag != 0. {
			if z.real > 0 {
				r.real = libm_copysign(INF, libm_cos(z.imag))
				r.imag = libm_copysign(INF, libm_sin(z.imag))
			} else {
				r.real = -libm_copysign(INF, libm_cos(z.imag))
				r.imag = libm_copysign(INF, libm_sin(z.imag))
			}
		} else {
			r = sinh_special_values[special_type(z.real)][special_type(z.imag)]
		}
		/* need to set errno = EDOM if y is +/- infinity and x is not
		   a NaN */
		if math.IsInf(z.imag, 0) && !math.IsNaN(z.real) {
			ts.errno = EDOM
		} else {
			ts.errno = 0
		}
		return r
	}

	if libm_fabs(z.real) > CM_LOG_LARGE_DOUBLE {
		x_minus_one = z.real - libm_copysign(1., z.real)
		r.real = libm_cos(z.imag) * libm_sinh(x_minus_one) * Py_MATH_E
		r.imag = libm_sin(z.imag) * libm_cosh(x_minus_one) * Py_MATH_E
	} else {
		r.real = libm_cos(z.imag) * libm_sinh(z.real)
		r.imag = libm_sin(z.imag) * libm_cosh(z.real)
	}
	/* detect overflow, and set errno accordingly */
	if math.IsInf(r.real, 0) || math.IsInf(r.imag, 0) {
		ts.errno = ERANGE
	} else {
		ts.errno = 0
	}
	return r
}

var sqrt_special_values = [7][7]Py_complex{
	{{INF, -INF}, {0., -INF}, {0., -INF}, {0., INF}, {0., INF}, {INF, INF}, {N, INF}},
	{{INF, -INF}, {U, U}, {U, U}, {U, U}, {U, U}, {INF, INF}, {N, N}},
	{{INF, -INF}, {U, U}, {0., NEGZERO}, {0., 0.}, {U, U}, {INF, INF}, {N, N}},
	{{INF, -INF}, {U, U}, {0., NEGZERO}, {0., 0.}, {U, U}, {INF, INF}, {N, N}},
	{{INF, -INF}, {U, U}, {U, U}, {U, U}, {U, U}, {INF, INF}, {N, N}},
	{{INF, -INF}, {INF, NEGZERO}, {INF, NEGZERO}, {INF, 0.}, {INF, 0.}, {INF, INF}, {INF, N}},
	{{INF, -INF}, {N, N}, {N, N}, {N, N}, {N, N}, {INF, INF}, {N, N}},
}

const cmath_sqrt__doc__ = "sqrt($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the square root of z."

// cmath_sqrt is the parsing of sqrt's argument and the errno handling
// that Argument Clinic generates.
func cmath_sqrt(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_sqrt_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.sqrt = cmath.acos

Return the square root of z.
[clinic start generated code]*/

func cmath_sqrt_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	/*
	   Method: use symmetries to reduce to the case when x = z.real and y
	   = z.imag are nonnegative.  Then the real part of the result is
	   given by

	     s = sqrt((x + hypot(x, y))/2)

	   and the imaginary part is

	     d = (y/2)/s

	   If either x or y is very large then there's a risk of overflow in
	   computation of the expression x + hypot(x, y).  We can avoid this
	   by rewriting the formula for s as:

	     s = 2*sqrt(x/8 + hypot(x/8, y/8))

	   This costs us two extra multiplications/divisions, but avoids the
	   overhead of checking for x and y large.

	   If both x and y are subnormal then hypot(x, y) may also be
	   subnormal, so will lack full precision.  We solve this by rescaling
	   x and y by a sufficiently large power of 2 to ensure that x and y
	   are normal.
	*/

	var r Py_complex
	var s, d float64
	var ax, ay float64

	if r, special := SPECIAL_VALUE(ts, z, sqrt_special_values); special {
		return r
	}

	if z.real == 0. && z.imag == 0. {
		r.real = 0.
		r.imag = z.imag
		return r
	}

	ax = libm_fabs(z.real)
	ay = libm_fabs(z.imag)

	if ax < DBL_MIN && ay < DBL_MIN {
		/* here we catch cases where hypot(ax, ay) is subnormal */
		ax = libm_ldexp(ax, CM_SCALE_UP)
		s = libm_ldexp(libm_sqrt(ax+libm_hypot(ax, libm_ldexp(ay, CM_SCALE_UP))),
			CM_SCALE_DOWN)
	} else {
		ax /= 8.
		s = 2. * libm_sqrt(ax+libm_hypot(ax, ay/8.))
	}
	d = ay / (2. * s)

	if z.real >= 0. {
		r.real = s
		r.imag = libm_copysign(d, z.imag)
	} else {
		r.real = d
		r.imag = libm_copysign(s, z.imag)
	}
	ts.errno = 0
	return r
}

const cmath_tan__doc__ = "tan($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the tangent of z."

// cmath_tan is the parsing of tan's argument and the errno handling
// that Argument Clinic generates.
func cmath_tan(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_tan_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.tan = cmath.acos

Return the tangent of z.
[clinic start generated code]*/

func cmath_tan_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	/* tan(z) = -i tanh(iz) */
	var s, r Py_complex
	s.real = -z.imag
	s.imag = z.real
	s = cmath_tanh_impl(ts, module, s)
	r.real = s.imag
	r.imag = -s.real
	return r
}

/* tanh(infinity + i*y) needs to be dealt with specially */
var tanh_special_values = [7][7]Py_complex{
	{{-1., 0.}, {U, U}, {-1., NEGZERO}, {-1., 0.}, {U, U}, {-1., 0.}, {-1., 0.}},
	{{N, N}, {U, U}, {U, U}, {U, U}, {U, U}, {N, N}, {N, N}},
	{{NEGZERO, N}, {U, U}, {NEGZERO, NEGZERO}, {NEGZERO, 0.}, {U, U}, {NEGZERO, N}, {NEGZERO, N}},
	{{0.0, N}, {U, U}, {0., NEGZERO}, {0., 0.}, {U, U}, {0.0, N}, {0., N}},
	{{N, N}, {U, U}, {U, U}, {U, U}, {U, U}, {N, N}, {N, N}},
	{{1., 0.}, {U, U}, {1., NEGZERO}, {1., 0.}, {U, U}, {1., 0.}, {1., 0.}},
	{{N, N}, {N, N}, {N, NEGZERO}, {N, 0.}, {N, N}, {N, N}, {N, N}},
}

const cmath_tanh__doc__ = "tanh($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return the hyperbolic tangent of z."

// cmath_tanh is the parsing of tanh's argument and the errno handling
// that Argument Clinic generates.
func cmath_tanh(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex
	var _return_value Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	/* modifications for z */
	ts.errno = 0
	_return_value = cmath_tanh_impl(ts, module, z)
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
		goto exit
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
		goto exit
	} else {
		return_value = PyComplex_FromCComplex(_return_value)
	}

exit:
	return return_value
}

/*[clinic input]
cmath.tanh = cmath.acos

Return the hyperbolic tangent of z.
[clinic start generated code]*/

func cmath_tanh_impl(ts *ThreadState, module Value, z Py_complex) Py_complex {
	/* Formula:

	   tanh(x+iy) = (tanh(x)(1+tan(y)^2) + i tan(y)(1-tanh(x))^2) /
	   (1+tan(y)^2 tanh(x)^2)

	   To avoid excessive roundoff error, 1-tanh(x)^2 is better computed
	   as 1/cosh(x)^2.  When abs(x) is large, we approximate 1-tanh(x)^2
	   by 4 exp(-2*x) instead, to avoid possible overflow in the
	   computation of cosh(x).

	*/

	var r Py_complex
	var tx, ty, cx, txty, denom float64

	/* special treatment for tanh(+/-inf + iy) if y is finite and
	   nonzero */
	if !isfinite(z.real) || !isfinite(z.imag) {
		if math.IsInf(z.real, 0) && isfinite(z.imag) && z.imag != 0. {
			if z.real > 0 {
				r.real = 1.0
				r.imag = libm_copysign(0., 2.*libm_sin(z.imag)*libm_cos(z.imag))
			} else {
				r.real = -1.0
				r.imag = libm_copysign(0., 2.*libm_sin(z.imag)*libm_cos(z.imag))
			}
		} else {
			r = tanh_special_values[special_type(z.real)][special_type(z.imag)]
		}
		/* need to set errno = EDOM if z.imag is +/-infinity and
		   z.real is finite */
		if math.IsInf(z.imag, 0) && isfinite(z.real) {
			ts.errno = EDOM
		} else {
			ts.errno = 0
		}
		return r
	}

	/* danger of overflow in 2.*z.imag !*/
	if libm_fabs(z.real) > CM_LOG_LARGE_DOUBLE {
		r.real = libm_copysign(1., z.real)
		r.imag = 4. * libm_sin(z.imag) * libm_cos(z.imag) * libm_exp(-2.*libm_fabs(z.real))
	} else {
		tx = libm_tanh(z.real)
		ty = libm_tan(z.imag)
		cx = 1. / libm_cosh(z.real)
		txty = tx * ty
		// orochi: contracted as clang does.
		denom = math.FMA(txty, txty, 1.)
		r.real = tx * math.FMA(ty, ty, 1.) / denom
		r.imag = ((ty / denom) * cx) * cx
	}
	ts.errno = 0
	return r
}

const cmath_log__doc__ = "log($module, z, base=<unrepresentable>, /)\n" +
	"--\n" +
	"\n" +
	"log(z[, base]) -> the logarithm of z to the given base.\n" +
	"\n" +
	"If the base is not specified, returns the natural logarithm (base e)\n" +
	"of z."

// cmath_log is the parsing of log's arguments that Argument Clinic
// generates.
func cmath_log(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var x Py_complex
	y_obj := NULL

	if !_PyArg_CheckPositional(ts, "log", nargs, 1, 2) {
		goto exit
	}
	x = PyComplex_AsCComplex(ts, args[0])
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	y_obj = args[1]
skip_optional:
	return_value = cmath_log_impl(ts, module, x, y_obj)

exit:
	return return_value
}

/*[clinic input]
cmath.log

    z as x: Py_complex
    base as y_obj: object = NULL
    /

log(z[, base]) -> the logarithm of z to the given base.

If the base is not specified, returns the natural logarithm (base e)
of z.
[clinic start generated code]*/

func cmath_log_impl(ts *ThreadState, module Value, x Py_complex, y_obj Value) Value {
	var y Py_complex

	ts.errno = 0
	x = c_log(ts, x)
	if !y_obj.IsNULL() {
		y = PyComplex_AsCComplex(ts, y_obj)
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		y = c_log(ts, y)
		var qerrno int
		x, qerrno = _Py_c_quot(x, y)
		// orochi: C's _Py_c_quot writes EDOM to errno and leaves it
		// unchanged otherwise.
		if qerrno != 0 {
			ts.errno = qerrno
		}
	}
	if ts.errno != 0 {
		return math_error(ts)
	}
	return PyComplex_FromCComplex(x)
}

/* And now the glue to make them available from Python: */

func math_error(ts *ThreadState) Value {
	if ts.errno == EDOM {
		PyErr_SetString(ts, PyExc_ValueError, "math domain error")
	} else if ts.errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError, "math range error")
	} else { /* Unexpected math error */
		PyErr_SetFromErrno(ts, PyExc_ValueError, ts.errno)
	}
	return NULL
}

const cmath_phase__doc__ = "phase($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return argument, also known as the phase angle, of a complex."

// cmath_phase is the parsing of phase's argument that Argument Clinic
// generates.
func cmath_phase(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = cmath_phase_impl(ts, module, z)

exit:
	return return_value
}

/*[clinic input]
cmath.phase

    z: Py_complex
    /

Return argument, also known as the phase angle, of a complex.
[clinic start generated code]*/

func cmath_phase_impl(ts *ThreadState, module Value, z Py_complex) Value {
	var phi float64

	ts.errno = 0
	phi = libm_atan2(z.imag, z.real) /* should not cause any exception */
	if ts.errno != 0 {
		return math_error(ts)
	} else {
		return PyFloat_FromDouble(phi)
	}
}

const cmath_polar__doc__ = "polar($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Convert a complex from rectangular coordinates to polar coordinates.\n" +
	"\n" +
	"r is the distance from 0 and phi the phase angle."

// cmath_polar is the parsing of polar's argument that Argument Clinic
// generates.
func cmath_polar(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = cmath_polar_impl(ts, module, z)

exit:
	return return_value
}

/*[clinic input]
cmath.polar

    z: Py_complex
    /

Convert a complex from rectangular coordinates to polar coordinates.

r is the distance from 0 and phi the phase angle.
[clinic start generated code]*/

func cmath_polar_impl(ts *ThreadState, module Value, z Py_complex) Value {
	var r, phi float64

	ts.errno = 0
	phi = libm_atan2(z.imag, z.real) /* should not cause any exception */
	r, ts.errno = _Py_c_abs(z)       /* sets errno to ERANGE on overflow */
	if ts.errno != 0 {
		return math_error(ts)
	} else {
		return PyTuple_Pack(PyFloat_FromDouble(r), PyFloat_FromDouble(phi))
	}
}

/*
  rect() isn't covered by the C99 standard, but it's not too hard to
  figure out 'spirit of C99' rules for special value handing:

    rect(x, t) should behave like exp(log(x) + it) for positive-signed x
    rect(x, t) should behave like -exp(log(-x) + it) for negative-signed x
    rect(nan, t) should behave like exp(nan + it), except that rect(nan, 0)
      gives nan +- i0 with the sign of the imaginary part unspecified.

*/

var rect_special_values = [7][7]Py_complex{
	{{INF, N}, {U, U}, {-INF, 0.}, {-INF, NEGZERO}, {U, U}, {INF, N}, {INF, N}},
	{{N, N}, {U, U}, {U, U}, {U, U}, {U, U}, {N, N}, {N, N}},
	{{0., 0.}, {U, U}, {NEGZERO, 0.}, {NEGZERO, NEGZERO}, {U, U}, {0., 0.}, {0., 0.}},
	{{0., 0.}, {U, U}, {0., NEGZERO}, {0., 0.}, {U, U}, {0., 0.}, {0., 0.}},
	{{N, N}, {U, U}, {U, U}, {U, U}, {U, U}, {N, N}, {N, N}},
	{{INF, N}, {U, U}, {INF, NEGZERO}, {INF, 0.}, {U, U}, {INF, N}, {INF, N}},
	{{N, N}, {N, N}, {N, 0.}, {N, 0.}, {N, N}, {N, N}, {N, N}},
}

const cmath_rect__doc__ = "rect($module, r, phi, /)\n" +
	"--\n" +
	"\n" +
	"Convert from polar coordinates to rectangular coordinates."

// cmath_rect is the parsing of rect's arguments that Argument Clinic
// generates.
func cmath_rect(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var r float64
	var phi float64

	if !_PyArg_CheckPositional(ts, "rect", nargs, 2, 2) {
		goto exit
	}
	if PyFloat_CheckExact(args[0]) {
		r = PyFloat_AS_DOUBLE(args[0])
	} else {
		r = PyFloat_AsDouble(ts, args[0])
		if r == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	if PyFloat_CheckExact(args[1]) {
		phi = PyFloat_AS_DOUBLE(args[1])
	} else {
		phi = PyFloat_AsDouble(ts, args[1])
		if phi == -1.0 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = cmath_rect_impl(ts, module, r, phi)

exit:
	return return_value
}

/*[clinic input]
cmath.rect

    r: double
    phi: double
    /

Convert from polar coordinates to rectangular coordinates.
[clinic start generated code]*/

func cmath_rect_impl(ts *ThreadState, module Value, r, phi float64) Value {
	var z Py_complex
	ts.errno = 0

	/* deal with special values */
	if !isfinite(r) || !isfinite(phi) {
		/* if r is +/-infinity and phi is finite but nonzero then
		   result is (+-INF +-INF i), but we need to compute cos(phi)
		   and sin(phi) to figure out the signs. */
		if math.IsInf(r, 0) && isfinite(phi) && phi != 0. {
			if r > 0 {
				z.real = libm_copysign(INF, libm_cos(phi))
				z.imag = libm_copysign(INF, libm_sin(phi))
			} else {
				z.real = -libm_copysign(INF, libm_cos(phi))
				z.imag = -libm_copysign(INF, libm_sin(phi))
			}
		} else {
			z = rect_special_values[special_type(r)][special_type(phi)]
		}
		/* need to set errno = EDOM if r is a nonzero number and phi
		   is infinite */
		if r != 0. && !math.IsNaN(r) && math.IsInf(phi, 0) {
			ts.errno = EDOM
		} else {
			ts.errno = 0
		}
	} else if phi == 0.0 {
		/* Workaround for buggy results with phi=-0.0 on OS X 10.8.  See
		   bugs.python.org/issue18513. */
		z.real = r
		z.imag = r * phi
		ts.errno = 0
	} else {
		z.real = r * libm_cos(phi)
		z.imag = r * libm_sin(phi)
		ts.errno = 0
	}

	if ts.errno != 0 {
		return math_error(ts)
	} else {
		return PyComplex_FromCComplex(z)
	}
}

const cmath_isfinite__doc__ = "isfinite($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Return True if both the real and imaginary parts of z are finite, else False."

// cmath_isfinite is the parsing of isfinite's argument that Argument Clinic
// generates.
func cmath_isfinite(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = cmath_isfinite_impl(ts, module, z)

exit:
	return return_value
}

/*[clinic input]
cmath.isfinite = cmath.polar

Return True if both the real and imaginary parts of z are finite, else False.
[clinic start generated code]*/

func cmath_isfinite_impl(ts *ThreadState, module Value, z Py_complex) Value {
	return PyBool_FromLong(isfinite(z.real) && isfinite(z.imag))
}

const cmath_isnan__doc__ = "isnan($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Checks if the real or imaginary part of z not a number (NaN)."

// cmath_isnan is the parsing of isnan's argument that Argument Clinic
// generates.
func cmath_isnan(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = cmath_isnan_impl(ts, module, z)

exit:
	return return_value
}

/*[clinic input]
cmath.isnan = cmath.polar

Checks if the real or imaginary part of z not a number (NaN).
[clinic start generated code]*/

func cmath_isnan_impl(ts *ThreadState, module Value, z Py_complex) Value {
	return PyBool_FromLong(math.IsNaN(z.real) || math.IsNaN(z.imag))
}

const cmath_isinf__doc__ = "isinf($module, z, /)\n" +
	"--\n" +
	"\n" +
	"Checks if the real or imaginary part of z is infinite."

// cmath_isinf is the parsing of isinf's argument that Argument Clinic
// generates.
func cmath_isinf(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var z Py_complex

	z = PyComplex_AsCComplex(ts, arg)
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = cmath_isinf_impl(ts, module, z)

exit:
	return return_value
}

/*[clinic input]
cmath.isinf = cmath.polar

Checks if the real or imaginary part of z is infinite.
[clinic start generated code]*/

func cmath_isinf_impl(ts *ThreadState, module Value, z Py_complex) Value {
	return PyBool_FromLong(math.IsInf(z.real, 0) || math.IsInf(z.imag, 0))
}

const cmath_isclose__doc__ = "isclose($module, /, a, b, *, rel_tol=1e-09, abs_tol=0.0)\n" +
	"--\n" +
	"\n" +
	"Determine whether two complex numbers are close in value.\n" +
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
	"For the values to be considered close, the difference between them must\n" +
	"be smaller than at least one of the tolerances.\n" +
	"\n" +
	"-inf, inf and NaN behave similarly to the IEEE 754 Standard.  That is,\n" +
	"NaN is not close to anything, even itself. inf and -inf are only close\n" +
	"to themselves."

var cmath_isclose_parser = _PyArg_Parser{
	keywords: []string{"a", "b", "rel_tol", "abs_tol"},
	fname:    "isclose",
}

// cmath_isclose is the parsing of isclose's arguments that Argument Clinic
// generates.
func cmath_isclose(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	noptargs := len(args) - 2 // nargs + len(kwnames) - 2
	var a, b Py_complex
	rel_tol := 1e-09
	abs_tol := 0.0
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &cmath_isclose_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = PyComplex_AsCComplex(ts, args[0])
	if PyErr_Occurred(ts) != nil {
		goto exit
	}
	b = PyComplex_AsCComplex(ts, args[1])
	if PyErr_Occurred(ts) != nil {
		goto exit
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
	_return_value = cmath_isclose_impl(ts, module, a, b, rel_tol, abs_tol)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyBool_FromLong(_return_value != 0)

exit:
	return return_value
}

/*[clinic input]
cmath.isclose -> bool

    a: Py_complex
    b: Py_complex
    *
    rel_tol: double = 1e-09
        maximum difference for being considered "close", relative to the
        magnitude of the input values
    abs_tol: double = 0.0
        maximum difference for being considered "close", regardless of the
        magnitude of the input values

Determine whether two complex numbers are close in value.

Return True if a is close in value to b, and False otherwise.

For the values to be considered close, the difference between them must
be smaller than at least one of the tolerances.

-inf, inf and NaN behave similarly to the IEEE 754 Standard.  That is,
NaN is not close to anything, even itself. inf and -inf are only close
to themselves.
[clinic start generated code]*/

func cmath_isclose_impl(ts *ThreadState, module Value, a, b Py_complex, rel_tol, abs_tol float64) int {
	var diff float64

	/* sanity check on the inputs */
	if rel_tol < 0.0 || abs_tol < 0.0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"tolerances must be non-negative")
		return -1
	}

	if (a.real == b.real) && (a.imag == b.imag) {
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

	if math.IsInf(a.real, 0) || math.IsInf(a.imag, 0) || math.IsInf(b.real, 0) || math.IsInf(b.imag, 0) {
		return 0
	}

	/* now do the regular computation
	   this is essentially the "weak" test from the Boost library
	*/

	diff, _ = _Py_c_abs(_Py_c_diff(a, b))
	abs_b, _ := _Py_c_abs(b)
	abs_a, _ := _Py_c_abs(a)

	return b2i(((diff <= rel_tol*abs_b) ||
		(diff <= rel_tol*abs_a)) ||
		(diff <= abs_tol))
}

// cmath_module_doc is the doc of the module (C's module_doc).
const cmath_module_doc = "This module provides access to mathematical functions for complex\n" +
	"numbers."

// cmath_methods are the functions of the cmath module.
var cmath_methods = []PyMethodDef{
	{MlName: "acos", MlMeth: methO(cmath_acos), MlFlags: METH_O, MlDoc: cmath_acos__doc__},
	{MlName: "acosh", MlMeth: methO(cmath_acosh), MlFlags: METH_O, MlDoc: cmath_acosh__doc__},
	{MlName: "asin", MlMeth: methO(cmath_asin), MlFlags: METH_O, MlDoc: cmath_asin__doc__},
	{MlName: "asinh", MlMeth: methO(cmath_asinh), MlFlags: METH_O, MlDoc: cmath_asinh__doc__},
	{MlName: "atan", MlMeth: methO(cmath_atan), MlFlags: METH_O, MlDoc: cmath_atan__doc__},
	{MlName: "atanh", MlMeth: methO(cmath_atanh), MlFlags: METH_O, MlDoc: cmath_atanh__doc__},
	{MlName: "cos", MlMeth: methO(cmath_cos), MlFlags: METH_O, MlDoc: cmath_cos__doc__},
	{MlName: "cosh", MlMeth: methO(cmath_cosh), MlFlags: METH_O, MlDoc: cmath_cosh__doc__},
	{MlName: "exp", MlMeth: methO(cmath_exp), MlFlags: METH_O, MlDoc: cmath_exp__doc__},
	{MlName: "isclose", MlMeth: methFastcallKw(cmath_isclose), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: cmath_isclose__doc__},
	{MlName: "isfinite", MlMeth: methO(cmath_isfinite), MlFlags: METH_O, MlDoc: cmath_isfinite__doc__},
	{MlName: "isinf", MlMeth: methO(cmath_isinf), MlFlags: METH_O, MlDoc: cmath_isinf__doc__},
	{MlName: "isnan", MlMeth: methO(cmath_isnan), MlFlags: METH_O, MlDoc: cmath_isnan__doc__},
	{MlName: "log", MlMeth: methFastcall(cmath_log), MlFlags: METH_FASTCALL, MlDoc: cmath_log__doc__},
	{MlName: "log10", MlMeth: methO(cmath_log10), MlFlags: METH_O, MlDoc: cmath_log10__doc__},
	{MlName: "phase", MlMeth: methO(cmath_phase), MlFlags: METH_O, MlDoc: cmath_phase__doc__},
	{MlName: "polar", MlMeth: methO(cmath_polar), MlFlags: METH_O, MlDoc: cmath_polar__doc__},
	{MlName: "rect", MlMeth: methFastcall(cmath_rect), MlFlags: METH_FASTCALL, MlDoc: cmath_rect__doc__},
	{MlName: "sin", MlMeth: methO(cmath_sin), MlFlags: METH_O, MlDoc: cmath_sin__doc__},
	{MlName: "sinh", MlMeth: methO(cmath_sinh), MlFlags: METH_O, MlDoc: cmath_sinh__doc__},
	{MlName: "sqrt", MlMeth: methO(cmath_sqrt), MlFlags: METH_O, MlDoc: cmath_sqrt__doc__},
	{MlName: "tan", MlMeth: methO(cmath_tan), MlFlags: METH_O, MlDoc: cmath_tan__doc__},
	{MlName: "tanh", MlMeth: methO(cmath_tanh), MlFlags: METH_O, MlDoc: cmath_tanh__doc__},
}

// cmath_exec adds the constants to the module.
func cmath_exec(ts *ThreadState, mod Value) int {
	if PyModule_Add(ts, mod, "pi", PyFloat_FromDouble(Py_MATH_PI)) < 0 {
		return -1
	}
	if PyModule_Add(ts, mod, "e", PyFloat_FromDouble(Py_MATH_E)) < 0 {
		return -1
	}
	// 2pi
	if PyModule_Add(ts, mod, "tau", PyFloat_FromDouble(Py_MATH_TAU)) < 0 {
		return -1
	}
	if PyModule_Add(ts, mod, "inf", PyFloat_FromDouble(math.Inf(1))) < 0 {
		return -1
	}

	infj := Py_complex{0.0, math.Inf(1)}
	if PyModule_Add(ts, mod, "infj", PyComplex_FromCComplex(infj)) < 0 {
		return -1
	}
	if PyModule_Add(ts, mod, "nan", PyFloat_FromDouble(libm_fabs(Py_NAN))) < 0 {
		return -1
	}
	nanj := Py_complex{0.0, libm_fabs(Py_NAN)}
	if PyModule_Add(ts, mod, "nanj", PyComplex_FromCComplex(nanj)) < 0 {
		return -1
	}

	return 0
}

// cmathmodule is the definition of the cmath module.
var cmathmodule = PyModuleDef{
	MName:    "cmath",
	MDoc:     cmath_module_doc,
	MMethods: cmath_methods,
	MExec:    cmath_exec,
}

// PyInit_cmath makes the cmath module.
func PyInit_cmath(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &cmathmodule)
}

func init() {
	PyImport_AppendInittab("cmath", PyInit_cmath)
}
