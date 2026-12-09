// Translates Objects/complexobject.c and Objects/clinic/complexobject.c.h
// of CPython 3.14.6: complex, and the complex arithmetic of the _Py_c_*
// functions.
//
// orochi: complex.__format__ and its _PyComplex_FormatAdvancedWriter are
// in formatter_unicode.go, with Python/formatter_unicode.c. Functions that
// set errno in C return it as a second result.
//
// orochi: a C compiler may contract a*b+c within one expression into a
// fused multiply-add, and clang and GCC do so by default where the
// hardware has one (arm64, not baseline x86-64), as the results of
// CPython's arm64 builds show. Go fuses such expressions on the same
// architectures, so the expressions are C's; but Go may also fuse a
// product into an addition of a later statement, so where C computes a
// product in a statement of its own, Go converts it with float64(), which
// keeps the compiler from fusing it.

package vm

import (
	"math"
)

// Py_complex is a complex number as two C doubles.
type Py_complex struct {
	real float64
	imag float64
}

// PyComplexObject is a complex.
type PyComplexObject struct {
	Object
	cval Py_complex
}

// PyComplex_Type is complex.
var PyComplex_Type TypeObject

// PyComplex_Check reports whether v is a complex.
func PyComplex_Check(v Value) bool {
	// orochi: an int or float held in a Value is not a complex.
	if v.O == smallIntObject || v.O == floatObject {
		return false
	}
	return PyObject_TypeCheck(v, &PyComplex_Type)
}

// PyComplex_CheckExact reports whether v is an exact complex.
func PyComplex_CheckExact(v Value) bool { return Py_IS_TYPE(v, &PyComplex_Type) }

// asComplex returns the PyComplexObject v refers to.
func asComplex(v Value) *PyComplexObject { return cast[PyComplexObject](v.O) }

// elementary operations on complex numbers

var c_1 = Py_complex{1., 0.}

func _Py_c_sum(a, b Py_complex) Py_complex {
	var r Py_complex
	r.real = a.real + b.real
	r.imag = a.imag + b.imag
	return r
}

func _Py_cr_sum(a Py_complex, b float64) Py_complex {
	r := a
	r.real += b
	return r
}

func _Py_rc_sum(a float64, b Py_complex) Py_complex {
	return _Py_cr_sum(b, a)
}

func _Py_c_diff(a, b Py_complex) Py_complex {
	var r Py_complex
	r.real = a.real - b.real
	r.imag = a.imag - b.imag
	return r
}

func _Py_cr_diff(a Py_complex, b float64) Py_complex {
	r := a
	r.real -= b
	return r
}

func _Py_rc_diff(a float64, b Py_complex) Py_complex {
	var r Py_complex
	r.real = a - b.real
	r.imag = -b.imag
	return r
}

func _Py_c_neg(a Py_complex) Py_complex {
	var r Py_complex
	r.real = -a.real
	r.imag = -a.imag
	return r
}

func _Py_c_prod(z, w Py_complex) Py_complex {
	a, b, c, d := z.real, z.imag, w.real, w.imag
	ac, bd, ad, bc := float64(a*c), float64(b*d), float64(a*d), float64(b*c)
	r := Py_complex{ac - bd, ad + bc}

	// Recover infinities that computed as nan+nanj. See e.g. the C11,
	// Annex G.5.1, routine _Cmultd().
	if math.IsNaN(r.real) && math.IsNaN(r.imag) {
		recalc := false

		if math.IsInf(a, 0) || math.IsInf(b, 0) { // z is infinite
			// "Box" the infinity and change nans in the other factor to 0
			a = math.Copysign(boxInf(a), a)
			b = math.Copysign(boxInf(b), b)
			if math.IsNaN(c) {
				c = math.Copysign(0.0, c)
			}
			if math.IsNaN(d) {
				d = math.Copysign(0.0, d)
			}
			recalc = true
		}
		if math.IsInf(c, 0) || math.IsInf(d, 0) { // w is infinite
			// "Box" the infinity and change nans in the other factor to 0
			c = math.Copysign(boxInf(c), c)
			d = math.Copysign(boxInf(d), d)
			if math.IsNaN(a) {
				a = math.Copysign(0.0, a)
			}
			if math.IsNaN(b) {
				b = math.Copysign(0.0, b)
			}
			recalc = true
		}
		if !recalc && (math.IsInf(ac, 0) || math.IsInf(bd, 0) || math.IsInf(ad, 0) || math.IsInf(bc, 0)) {
			// Recover infinities from overflow by changing nans to 0
			if math.IsNaN(a) {
				a = math.Copysign(0.0, a)
			}
			if math.IsNaN(b) {
				b = math.Copysign(0.0, b)
			}
			if math.IsNaN(c) {
				c = math.Copysign(0.0, c)
			}
			if math.IsNaN(d) {
				d = math.Copysign(0.0, d)
			}
			recalc = true
		}
		if recalc {
			r.real = math.Inf(1) * (a*c - b*d)
			r.imag = math.Inf(1) * (a*d + b*c)
		}
	}

	return r
}

// boxInf is C's "isinf(x) ? 1.0 : 0.0".
func boxInf(x float64) float64 {
	if math.IsInf(x, 0) {
		return 1.0
	}
	return 0.0
}

func _Py_cr_prod(a Py_complex, b float64) Py_complex {
	r := a
	r.real *= b
	r.imag *= b
	return r
}

func _Py_rc_prod(a float64, b Py_complex) Py_complex {
	return _Py_cr_prod(b, a)
}

// _Py_c_quot is a / b; errno is EDOM on a division by zero.
func _Py_c_quot(a, b Py_complex) (r Py_complex, errno int) {
	// This was the original algorithm. It's grossly prone to spurious
	// overflow and underflow errors. It also merrily divides by 0 despite
	// checking for that(!). The code still serves a doc purpose here, as
	// the algorithm following is a simple by-cases transformation of this
	// one:
	//
	// Py_complex r;
	// double d = b.real*b.real + b.imag*b.imag;
	// if (d == 0.)
	//     errno = EDOM;
	// r.real = (a.real*b.real + a.imag*b.imag)/d;
	// r.imag = (a.imag*b.real - a.real*b.imag)/d;
	// return r;

	// This algorithm is better, and is pretty obvious: first divide the
	// numerators and denominator by whichever of {b.real, b.imag} has
	// larger magnitude. The earliest reference I found was to CACM
	// Algorithm 116 (Complex Division, Robert L. Smith, Stanford
	// University).
	abs_breal := b.real
	if b.real < 0 {
		abs_breal = -b.real
	}
	abs_bimag := b.imag
	if b.imag < 0 {
		abs_bimag = -b.imag
	}

	if abs_breal >= abs_bimag {
		// divide tops and bottom by b.real
		if abs_breal == 0.0 {
			errno = EDOM
			r.real, r.imag = 0.0, 0.0
		} else {
			ratio := b.imag / b.real
			denom := b.real + b.imag*ratio
			r.real = (a.real + a.imag*ratio) / denom
			r.imag = (a.imag - a.real*ratio) / denom
		}
	} else if abs_bimag >= abs_breal {
		// divide tops and bottom by b.imag
		ratio := b.real / b.imag
		denom := b.real*ratio + b.imag
		r.real = (a.real*ratio + a.imag) / denom
		r.imag = (a.imag*ratio - a.real) / denom
	} else {
		// At least one of b.real or b.imag is a NaN
		r.real, r.imag = Py_NAN, Py_NAN
	}

	// Recover infinities and zeros that computed as nan+nanj. See e.g.
	// the C11, Annex G.5.2, routine _Cdivd().
	if math.IsNaN(r.real) && math.IsNaN(r.imag) {
		if (math.IsInf(a.real, 0) || math.IsInf(a.imag, 0)) &&
			isfinite(b.real) && isfinite(b.imag) {
			x := math.Copysign(boxInf(a.real), a.real)
			y := math.Copysign(boxInf(a.imag), a.imag)
			r.real = math.Inf(1) * (x*b.real + y*b.imag)
			r.imag = math.Inf(1) * (y*b.real - x*b.imag)
		} else if (math.IsInf(abs_breal, 0) || math.IsInf(abs_bimag, 0)) &&
			isfinite(a.real) && isfinite(a.imag) {
			x := math.Copysign(boxInf(b.real), b.real)
			y := math.Copysign(boxInf(b.imag), b.imag)
			r.real = 0.0 * (a.real*x + a.imag*y)
			r.imag = 0.0 * (a.imag*x - a.real*y)
		}
	}

	return r, errno
}

// isfinite is C's isfinite(x).
func isfinite(x float64) bool { return !math.IsInf(x, 0) && !math.IsNaN(x) }

// _Py_cr_quot is a / b; errno is EDOM on a division by zero.
func _Py_cr_quot(a Py_complex, b float64) (Py_complex, int) {
	r := a
	errno := 0
	if b != 0 {
		r.real /= b
		r.imag /= b
	} else {
		errno = EDOM
		r.real, r.imag = 0.0, 0.0
	}
	return r, errno
}

// _Py_rc_quot is an equivalent of _Py_c_quot() function, when 1st argument
// is real.
func _Py_rc_quot(a float64, b Py_complex) (r Py_complex, errno int) {
	abs_breal := b.real
	if b.real < 0 {
		abs_breal = -b.real
	}
	abs_bimag := b.imag
	if b.imag < 0 {
		abs_bimag = -b.imag
	}

	if abs_breal >= abs_bimag {
		if abs_breal == 0.0 {
			errno = EDOM
			r.real, r.imag = 0.0, 0.0
		} else {
			ratio := b.imag / b.real
			denom := b.real + b.imag*ratio
			r.real = a / denom
			r.imag = (-a * ratio) / denom
		}
	} else if abs_bimag >= abs_breal {
		ratio := b.real / b.imag
		denom := b.real*ratio + b.imag
		r.real = (a * ratio) / denom
		r.imag = (-a) / denom
	} else {
		r.real, r.imag = Py_NAN, Py_NAN
	}

	if math.IsNaN(r.real) && math.IsNaN(r.imag) && isfinite(a) &&
		(math.IsInf(abs_breal, 0) || math.IsInf(abs_bimag, 0)) {
		x := math.Copysign(boxInf(b.real), b.real)
		y := math.Copysign(boxInf(b.imag), b.imag)
		r.real = 0.0 * (a * x)
		r.imag = 0.0 * (-a * y)
	}

	return r, errno
}

// _Py_c_pow is a ** b; errno is EDOM for zero to a negative or complex
// power, ERANGE on overflow.
func _Py_c_pow(a, b Py_complex) (r Py_complex, errno int) {
	if b.real == 0. && b.imag == 0. {
		r.real = 1.
		r.imag = 0.
	} else if a.real == 0. && a.imag == 0. {
		if b.imag != 0. || b.real < 0. {
			errno = EDOM
		}
		r.real = 0.
		r.imag = 0.
	} else {
		vabs := libm_hypot(a.real, a.imag)
		len := libm_pow(vabs, b.real)
		at := libm_atan2(a.imag, a.real)
		phase := float64(at * b.real)
		if b.imag != 0.0 {
			len *= libm_exp(-at * b.imag)
			phase += b.imag * libm_log(vabs)
		}
		r.real = len * libm_cos(phase)
		r.imag = len * libm_sin(phase)

		errno = _Py_ADJUST_ERANGE2(errno, r.real, r.imag)
	}
	return r, errno
}

func c_powu(x Py_complex, n int64) Py_complex {
	var mask int64 = 1
	r := c_1
	p := x
	for mask > 0 && n >= mask {
		if n&mask != 0 {
			r = _Py_c_prod(r, p)
		}
		mask <<= 1
		p = _Py_c_prod(p, p)
	}
	return r
}

func c_powi(x Py_complex, n int64) (Py_complex, int) {
	if n > 0 {
		return c_powu(x, n), 0
	}
	return _Py_c_quot(c_1, c_powu(x, -n))
}

// _Py_c_abs is abs(z); errno is ERANGE on overflow, otherwise 0.
func _Py_c_abs(z Py_complex) (float64, int) {
	// sets errno = ERANGE on overflow; otherwise errno = 0
	var result float64

	if !isfinite(z.real) || !isfinite(z.imag) {
		// C99 rules: if either the real or the imaginary part is an
		// infinity, return infinity, even if the other part is a NaN.
		if math.IsInf(z.real, 0) {
			result = math.Abs(z.real)
			return result, 0
		}
		if math.IsInf(z.imag, 0) {
			result = math.Abs(z.imag)
			return result, 0
		}
		// either the real or imaginary part is a NaN, and neither is
		// infinite. Result should be NaN.
		// orochi: C leaves errno as it was; its callers set it to 0.
		return Py_NAN, 0
	}
	result = libm_hypot(z.real, z.imag)
	if !isfinite(result) {
		return result, ERANGE
	}
	return result, 0
}

func complex_subtype_from_c_complex(ts *ThreadState, typ *TypeObject, cval Py_complex) Value {
	op := PyType_GenericAlloc(ts, typ, 0)
	if !op.IsNULL() {
		asComplex(op).cval = cval
	}
	return op
}

// PyComplex_FromCComplex returns the complex cval.
func PyComplex_FromCComplex(cval Py_complex) Value {
	// Inline PyObject_New
	op := &PyComplexObject{Object: Object{ObType: &PyComplex_Type}}
	op.cval = cval
	return valueOf(op)
}

func complex_subtype_from_doubles(ts *ThreadState, typ *TypeObject, real, imag float64) Value {
	var c Py_complex
	c.real = real
	c.imag = imag
	return complex_subtype_from_c_complex(ts, typ, c)
}

// PyComplex_FromDoubles returns the complex real+imag*j.
func PyComplex_FromDoubles(real, imag float64) Value {
	var c Py_complex
	c.real = real
	c.imag = imag
	return PyComplex_FromCComplex(c)
}

// PyComplex_RealAsDouble returns the real part of op: a complex, an object
// with __complex__, or a real number; -1 with an exception on failure.
func PyComplex_RealAsDouble(ts *ThreadState, op Value) float64 {
	real := -1.0

	if PyComplex_Check(op) {
		real = asComplex(op).cval.real
	} else {
		newop := try_complex_special_method(ts, op)
		if !newop.IsNULL() {
			real = asComplex(newop).cval.real
		} else if PyErr_Occurred(ts) == nil {
			real = PyFloat_AsDouble(ts, op)
		}
	}

	return real
}

// PyComplex_ImagAsDouble returns the imaginary part of op, as
// PyComplex_RealAsDouble does the real part (0.0 for a real number).
func PyComplex_ImagAsDouble(ts *ThreadState, op Value) float64 {
	imag := -1.0

	if PyComplex_Check(op) {
		imag = asComplex(op).cval.imag
	} else {
		newop := try_complex_special_method(ts, op)
		if !newop.IsNULL() {
			imag = asComplex(newop).cval.imag
		} else if PyErr_Occurred(ts) == nil {
			PyFloat_AsDouble(ts, op)
			if PyErr_Occurred(ts) == nil {
				imag = 0.0
			}
		}
	}

	return imag
}

// try_complex_special_method returns op.__complex__(), a complex, or NULL:
// with an exception, or without one when op has no __complex__.
func try_complex_special_method(ts *ThreadState, op Value) Value {
	f := _PyObject_LookupSpecial(ts, op, internedStr(ts, "__complex__"))
	if !f.IsNULL() {
		res := _PyObject_CallNoArgs(ts, f)
		if res.IsNULL() || PyComplex_CheckExact(res) {
			return res
		}
		if !PyComplex_Check(res) {
			PyErr_Format(ts, PyExc_TypeError,
				"__complex__ returned non-complex (type %.200s)",
				Py_TYPE(res).TpName)
			return NULL
		}
		// Issue #29894: warn if 'res' not of exact type complex.
		if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
			"__complex__ returned non-complex (type %.200s).  "+
				"The ability to return an instance of a strict subclass of complex "+
				"is deprecated, and may be removed in a future version of Python.",
			Py_TYPE(res).TpName) != 0 {
			return NULL
		}
		return res
	}
	return NULL
}

// PyComplex_AsCComplex returns op as a Py_complex: a complex's value, its
// __complex__, or a real number with imaginary part 0; {-1, 0} with an
// exception on failure.
func PyComplex_AsCComplex(ts *ThreadState, op Value) Py_complex {
	var cv Py_complex

	// If op is already of type PyComplex_Type, return its value
	if PyComplex_Check(op) {
		return asComplex(op).cval
	}
	// If not, use op's __complex__  method, if it exists

	// return -1 on failure
	cv.real = -1.
	cv.imag = 0.

	newop := try_complex_special_method(ts, op)

	if !newop.IsNULL() {
		cv = asComplex(newop).cval
		return cv
	} else if PyErr_Occurred(ts) != nil {
		return cv
	}
	// If neither of the above works, interpret op as a float giving the
	// real part of the result, and fill in the imaginary part as 0.
	// PyFloat_AsDouble will return -1 on failure
	cv.real = PyFloat_AsDouble(ts, op)
	return cv
}

// complex_repr is repr(complex).
func complex_repr(ts *ThreadState, op Value) Value {
	precision := 0
	format_code := byte('r')
	v := asComplex(op)

	// re is either an alias for pre or a constant. lead and tail are
	// constants.
	var re, im string
	lead := ""
	tail := ""
	var ok bool

	if v.cval.real == 0. && math.Copysign(1.0, v.cval.real) == 1.0 {
		// Real part is +0: just output the imaginary part and do not
		// include parens.
		re = ""
		im, ok = PyOS_double_to_string(ts, v.cval.imag, format_code,
			precision, 0, nil)
		if !ok {
			return PyErr_NoMemory(ts)
		}
	} else {
		// Format imaginary part with sign, real part without. Include
		// parens in the result.
		re, ok = PyOS_double_to_string(ts, v.cval.real, format_code,
			precision, 0, nil)
		if !ok {
			return PyErr_NoMemory(ts)
		}

		im, ok = PyOS_double_to_string(ts, v.cval.imag, format_code,
			precision, Py_DTSF_SIGN, nil)
		if !ok {
			return PyErr_NoMemory(ts)
		}
		lead = "("
		tail = ")"
	}
	return PyUnicode_FromFormat(ts, "%s%s%sj%s", lead, re, im, tail)
}

// complex_hash is hash(complex).
func complex_hash(ts *ThreadState, op Value) Py_hash_t {
	v := asComplex(op)
	// orochi: Py_uhash_t is uint64.
	hashreal := uint64(_Py_HashDouble(op, v.cval.real))
	if hashreal == math.MaxUint64 { // (Py_uhash_t)-1
		return -1
	}
	hashimag := uint64(_Py_HashDouble(op, v.cval.imag))
	if hashimag == math.MaxUint64 {
		return -1
	}
	// Note: if the imaginary part is 0, hashimag is 0 now, so the
	// following returns hashreal unchanged. This is important because
	// numbers of different types that compare equal must have the same
	// hash value, so that hash(x + 0*j) must equal hash(x).
	combined := hashreal + _PyHASH_IMAG*hashimag
	if combined == math.MaxUint64 {
		combined = math.MaxUint64 - 1 // (Py_uhash_t)-2
	}
	return Py_hash_t(combined)
}

// TO_COMPLEX is the macro that converts obj to a Py_complex: the value and
// true, or the value the caller returns (NotImplemented or NULL).
func TO_COMPLEX(ts *ThreadState, obj Value) (Py_complex, Value, bool) {
	if PyComplex_Check(obj) {
		return asComplex(obj).cval, NULL, true
	}
	return real_to_complex(ts, obj)
}

// real_to_double converts the float or int obj to a double: the value and
// true, or the value the caller returns (NotImplemented or NULL).
func real_to_double(ts *ThreadState, obj Value) (float64, Value, bool) {
	if PyFloat_Check(obj) {
		return PyFloat_AS_DOUBLE(obj), NULL, true
	}
	return _Py_convert_int_to_double(ts, obj)
}

// real_to_complex is real_to_double with an imaginary part of 0.
func real_to_complex(ts *ThreadState, obj Value) (Py_complex, Value, bool) {
	var pc Py_complex
	pc.imag = 0.0
	real, res, ok := real_to_double(ts, obj)
	pc.real = real
	return pc, res, ok
}

// Complex arithmetic rules implement special mixed-mode case where
// combining a pure-real (float or int) value and a complex value is
// performed directly without first coercing the real value to a complex
// value.
//
// Let us consider the addition as an example, assuming that ints are
// implicitly converted to floats. We have the following rules (up to
// variants with changed order of operands):
//
//	complex(a, b) + complex(c, d) = complex(a + c, b + d)
//	float(a) + complex(b, c) = complex(a + b, c)
//
// Similar rules are implemented for subtraction, multiplication and
// division. See C11's Annex G, sections G.5.1 and G.5.2.

// COMPLEX_BINOP is the body that the macro of that name gives complex_add,
// complex_mul, complex_sub and complex_div, with the _Py_c_, _Py_rc_ and
// _Py_cr_ functions of the operation.
func COMPLEX_BINOP(ts *ThreadState, v, w Value,
	c_func func(Py_complex, Py_complex) (Py_complex, int),
	rc_func func(float64, Py_complex) (Py_complex, int),
	cr_func func(Py_complex, float64) (Py_complex, int)) Value {
	var a Py_complex
	errno := 0
	if PyComplex_Check(w) {
		b := asComplex(w).cval
		if PyComplex_Check(v) {
			a = asComplex(v).cval
			a, errno = c_func(a, b)
		} else if real, res, ok := real_to_double(ts, v); !ok {
			return res
		} else {
			a, errno = rc_func(real, b)
		}
	} else if !PyComplex_Check(v) {
		return Py_NotImplemented
	} else {
		a = asComplex(v).cval
		b, res, ok := real_to_double(ts, w)
		if !ok {
			return res
		}
		a, errno = cr_func(a, b)
	}
	if errno == EDOM {
		PyErr_SetString(ts, PyExc_ZeroDivisionError,
			"division by zero")
		return NULL
	}
	return PyComplex_FromCComplex(a)
}

// complex_add is complex + complex: COMPLEX_BINOP(add, sum).
func complex_add(ts *ThreadState, v, w Value) Value {
	return COMPLEX_BINOP(ts, v, w,
		func(a, b Py_complex) (Py_complex, int) { return _Py_c_sum(a, b), 0 },
		func(a float64, b Py_complex) (Py_complex, int) { return _Py_rc_sum(a, b), 0 },
		func(a Py_complex, b float64) (Py_complex, int) { return _Py_cr_sum(a, b), 0 })
}

// complex_mul is complex * complex: COMPLEX_BINOP(mul, prod).
func complex_mul(ts *ThreadState, v, w Value) Value {
	return COMPLEX_BINOP(ts, v, w,
		func(a, b Py_complex) (Py_complex, int) { return _Py_c_prod(a, b), 0 },
		func(a float64, b Py_complex) (Py_complex, int) { return _Py_rc_prod(a, b), 0 },
		func(a Py_complex, b float64) (Py_complex, int) { return _Py_cr_prod(a, b), 0 })
}

// complex_sub is complex - complex: COMPLEX_BINOP(sub, diff).
func complex_sub(ts *ThreadState, v, w Value) Value {
	return COMPLEX_BINOP(ts, v, w,
		func(a, b Py_complex) (Py_complex, int) { return _Py_c_diff(a, b), 0 },
		func(a float64, b Py_complex) (Py_complex, int) { return _Py_rc_diff(a, b), 0 },
		func(a Py_complex, b float64) (Py_complex, int) { return _Py_cr_diff(a, b), 0 })
}

// complex_div is complex / complex: COMPLEX_BINOP(div, quot).
func complex_div(ts *ThreadState, v, w Value) Value {
	return COMPLEX_BINOP(ts, v, w, _Py_c_quot, _Py_rc_quot, _Py_cr_quot)
}

// complex_pow is pow(complex, complex) (and float's for a negative number
// to a fractional power).
func complex_pow(ts *ThreadState, v, w, z Value) Value {
	var p Py_complex
	a, res, ok := TO_COMPLEX(ts, v)
	if !ok {
		return res
	}
	b, res, ok := TO_COMPLEX(ts, w)
	if !ok {
		return res
	}

	if !Is(z, Py_None) {
		PyErr_SetString(ts, PyExc_ValueError, "complex modulo")
		return NULL
	}
	errno := 0
	// Check whether the exponent has a small integer value, and if so use
	// a faster and more accurate algorithm.
	if b.imag == 0.0 && b.real == math.Floor(b.real) && math.Abs(b.real) <= 100.0 {
		p, errno = c_powi(a, int64(b.real))
		errno = _Py_ADJUST_ERANGE2(errno, p.real, p.imag)
	} else {
		p, errno = _Py_c_pow(a, b)
	}

	if errno == EDOM {
		PyErr_SetString(ts, PyExc_ZeroDivisionError,
			"zero to a negative or complex power")
		return NULL
	} else if errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError,
			"complex exponentiation")
		return NULL
	}
	return PyComplex_FromCComplex(p)
}

// complex_neg is -complex.
func complex_neg(ts *ThreadState, op Value) Value {
	v := asComplex(op)
	var neg Py_complex
	neg.real = -v.cval.real
	neg.imag = -v.cval.imag
	return PyComplex_FromCComplex(neg)
}

// complex_pos is +complex.
func complex_pos(ts *ThreadState, op Value) Value {
	if PyComplex_CheckExact(op) {
		return op
	}
	return PyComplex_FromCComplex(asComplex(op).cval)
}

// complex_abs is abs(complex).
func complex_abs(ts *ThreadState, op Value) Value {
	v := asComplex(op)
	result, errno := _Py_c_abs(v.cval)
	if errno == ERANGE {
		PyErr_SetString(ts, PyExc_OverflowError,
			"absolute value too large")
		return NULL
	}
	return PyFloat_FromDouble(result)
}

// complex_bool is bool(complex).
func complex_bool(ts *ThreadState, op Value) int {
	v := asComplex(op)
	if v.cval.real != 0.0 || v.cval.imag != 0.0 {
		return 1
	}
	return 0
}

// complex_richcompare is complex's tp_richcompare: == and != only.
func complex_richcompare(ts *ThreadState, v, w Value, op int) Value {
	var equal bool

	if op != Py_EQ && op != Py_NE {
		return Py_NotImplemented
	}

	i, res, ok := TO_COMPLEX(ts, v)
	if !ok {
		return res
	}

	if PyLong_Check(w) {
		// Check for 0.0 imaginary part first to avoid the rich comparison
		// when possible.
		if i.imag == 0.0 {
			j := PyFloat_FromDouble(i.real)
			sub_res := PyObject_RichCompare(ts, j, w, op)
			return sub_res
		}
		equal = false
	} else if PyFloat_Check(w) {
		equal = i.real == PyFloat_AsDouble(ts, w) && i.imag == 0.0
	} else if PyComplex_Check(w) {
		j, res, ok := TO_COMPLEX(ts, w)
		if !ok {
			return res
		}
		equal = i.real == j.real && i.imag == j.imag
	} else {
		return Py_NotImplemented
	}

	if equal == (op == Py_EQ) {
		return Py_True
	}
	return Py_False
}

// complex_conjugate is complex.conjugate(): Return the complex conjugate
// of its argument. (3-4j).conjugate() == 3+4j.
func complex_conjugate(ts *ThreadState, self Value) Value {
	c := asComplex(self).cval
	c.imag = -c.imag
	return PyComplex_FromCComplex(c)
}

// complex___getnewargs__ is complex.__getnewargs__().
func complex___getnewargs__(ts *ThreadState, self Value) Value {
	c := asComplex(self).cval
	return PyTuple_Pack(PyFloat_FromDouble(c.real), PyFloat_FromDouble(c.imag))
}

// complex___complex__ is complex.__complex__(): Convert this value to
// exact type complex.
func complex___complex__(ts *ThreadState, self Value) Value {
	if PyComplex_CheckExact(self) {
		return self
	}
	return PyComplex_FromCComplex(asComplex(self).cval)
}

// complex_from_string_inner parses the complex number in the ASCII string
// s for complex_subtype_from_string; arg is the type to make.
func complex_from_string_inner(ts *ThreadState, str string, arg any) Value {
	typ := arg.(*TypeObject)
	x, y := 0.0, 0.0
	var z float64
	got_bracket := false
	var end int
	length := len(str)

	// position on first nonblank
	start := 0
	s := start
	for Py_ISSPACE(cAt(str, s)) {
		s++
	}
	if cAt(str, s) == '(' {
		// Skip over possible bracket from repr().
		got_bracket = true
		s++
		for Py_ISSPACE(cAt(str, s)) {
			s++
		}
	}

	// a valid complex string usually takes one of the three forms:
	//
	//   <float>                  - real part only
	//   <float>j                 - imaginary part only
	//   <float><signed-float>j   - real and imaginary parts
	//
	// where <float> represents any numeric string that's accepted by the
	// float constructor (including 'nan', 'inf', 'infinity', etc.), and
	// <signed-float> is any string of the form <float> whose first
	// character is '+' or '-'.
	//
	// For backwards compatibility, the extra forms
	//
	//   <float><sign>j
	//   <sign>j
	//   j
	//
	// are also accepted, though support for these forms may be removed
	// from a future version of Python.

	// first look for forms starting with <float>
	z = PyOS_string_to_double(ts, str[s:], &end, nil)
	end += s
	if z == -1.0 && PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_ValueError) {
			PyErr_Clear(ts)
		} else {
			return NULL
		}
	}
	if end != s {
		// all 4 forms starting with <float> land here
		s = end
		if cAt(str, s) == '+' || cAt(str, s) == '-' {
			// <float><signed-float>j | <float><sign>j
			x = z
			y = PyOS_string_to_double(ts, str[s:], &end, nil)
			end += s
			if y == -1.0 && PyErr_Occurred(ts) != nil {
				if PyErr_ExceptionMatches(ts, PyExc_ValueError) {
					PyErr_Clear(ts)
				} else {
					return NULL
				}
			}
			if end != s {
				// <float><signed-float>j
				s = end
			} else {
				// <float><sign>j
				if cAt(str, s) == '+' {
					y = 1.0
				} else {
					y = -1.0
				}
				s++
			}
			if !(cAt(str, s) == 'j' || cAt(str, s) == 'J') {
				goto parse_error
			}
			s++
		} else if cAt(str, s) == 'j' || cAt(str, s) == 'J' {
			// <float>j
			s++
			y = z
		} else {
			// <float>
			x = z
		}
	} else {
		// not starting with <float>; must be <sign>j or j
		if cAt(str, s) == '+' || cAt(str, s) == '-' {
			// <sign>j
			if cAt(str, s) == '+' {
				y = 1.0
			} else {
				y = -1.0
			}
			s++
		} else {
			// j
			y = 1.0
		}
		if !(cAt(str, s) == 'j' || cAt(str, s) == 'J') {
			goto parse_error
		}
		s++
	}

	// trailing whitespace and closing bracket
	for Py_ISSPACE(cAt(str, s)) {
		s++
	}
	if got_bracket {
		// if there was an opening parenthesis, then the corresponding
		// closing parenthesis should be right here
		if cAt(str, s) != ')' {
			goto parse_error
		}
		s++
		for Py_ISSPACE(cAt(str, s)) {
			s++
		}
	}

	// we should now be at the end of the string
	if s-start != length {
		goto parse_error
	}

	return complex_subtype_from_doubles(ts, typ, x, y)

parse_error:
	PyErr_SetString(ts, PyExc_ValueError,
		"complex() arg is a malformed string")
	return NULL
}

func complex_subtype_from_string(ts *ThreadState, typ *TypeObject, v Value) Value {
	var s string

	if PyUnicode_Check(v) {
		s_buffer := _PyUnicode_TransformDecimalAndSpaceToASCII(ts, v)
		if s_buffer.IsNULL() {
			return NULL
		}
		// Simply get a pointer to existing ASCII characters.
		s = asStr(s_buffer).data
	} else {
		return PyErr_Format(ts, PyExc_TypeError,
			"complex() argument must be a string or a number, not %T",
			v)
	}

	return _Py_string_to_number_with_underscores(ts, s, "complex", v, typ,
		complex_from_string_inner)
}

// actual_complex_new is complex's tp_new. The constructor should only
// accept a string as a positional argument, not as by the 'real' keyword.
// But Argument Clinic does not allow to distinguish between argument
// passed positionally and by keyword. So the constructor must be split
// into two parts: actual_complex_new() handles the case of no arguments
// and one positional argument, and calls complex_new(), implemented with
// Argument Clinic, to handle the remaining cases: 'real' and 'imag'
// arguments. This separation is well suited for different constructor
// roles: converting a string or number to a complex number and
// constructing a complex number from real and imaginary parts.
func actual_complex_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var res Value

	if PyTuple_GET_SIZE(args) > 1 || (kwargs != nil && PyDict_GET_SIZE(kwargs) != 0) {
		return complex_new(ts, typ, args, kwargs)
	}
	if PyTuple_GET_SIZE(args) == 0 {
		return complex_subtype_from_doubles(ts, typ, 0, 0)
	}

	arg := args.ObItem[0]
	// Special-case for a single argument when type(arg) is complex.
	if PyComplex_CheckExact(arg) && typ == &PyComplex_Type {
		// Note that we can't know whether it's safe to return a complex
		// *subclass* instance as-is, hence the restriction to exact
		// complexes here. If either the input or the output is a complex
		// subclass, it will be handled below as a non-orthogonal vector.
		return arg
	}
	if PyUnicode_Check(arg) {
		return complex_subtype_from_string(ts, typ, arg)
	}
	tmp := try_complex_special_method(ts, arg)
	if !tmp.IsNULL() {
		c := asComplex(tmp).cval
		res = complex_subtype_from_doubles(ts, typ, c.real, c.imag)
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	} else if PyComplex_Check(arg) {
		// Note that if arg is of a complex subtype, we're only retaining
		// its real & imag parts here, and the return value is (properly)
		// of the builtin complex type.
		c := asComplex(arg).cval
		res = complex_subtype_from_doubles(ts, typ, c.real, c.imag)
	} else if nbr := Py_TYPE(arg); nbr.NbFloat != nil || nbr.NbIndex != nil {
		// The argument really is entirely real, and contributes nothing in
		// the imaginary direction. Just treat it as a double.
		r := PyFloat_AsDouble(ts, arg)
		if r != -1.0 || PyErr_Occurred(ts) == nil {
			res = complex_subtype_from_doubles(ts, typ, r, 0)
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"complex() argument must be a string or a number, not %T",
			arg)
	}
	return res
}

const complex_new__doc__ = "complex(real=0, imag=0)\n" +
	"--\n" +
	"\n" +
	"Create a complex number from a string or numbers.\n" +
	"\n" +
	"If a string is given, parse it as a complex number.\n" +
	"If a single number is given, convert it to a complex number.\n" +
	"If the 'real' or 'imag' arguments are given, create a complex number\n" +
	"with the specified real and imaginary components."

var complexNewParser = _PyArg_Parser{keywords: []string{"real", "imag"}, fname: "complex"}

// complex_new is complex.__new__(real=0, imag=0), Argument Clinic's
// parsing.
func complex_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var r, i Value

	if !_PyArg_UnpackKeywordsTo(ts, &complexNewParser, args.ObItem, len(args.ObItem), kwargs, nil,
		0, 2, 0, &r, &i) {
		return NULL
	}
	return complex_new_impl(ts, typ, r, i)
}

// complex_new_impl creates a complex number from a string or numbers.
func complex_new_impl(ts *ThreadState, typ *TypeObject, r, i Value) Value {
	var cr, ci Py_complex
	// orochi: C's own_r only decides when to Py_DECREF(r).
	cr_is_complex := false
	ci_is_complex := false

	if r.IsNULL() {
		r = MakeInt(0) // _PyLong_GetZero()
	}
	orig_r := r

	// DEPRECATED: The call of try_complex_special_method() for the "real"
	// part will be dropped after the end of the deprecation period.
	tmp := try_complex_special_method(ts, r)
	if !tmp.IsNULL() {
		r = tmp
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	}

	nbr := Py_TYPE(r)
	if nbr.NbFloat == nil && nbr.NbIndex == nil && !PyComplex_Check(r) {
		return PyErr_Format(ts, PyExc_TypeError,
			"complex() argument 'real' must be a real number, not %T",
			r)
	}
	if !i.IsNULL() {
		nbi := Py_TYPE(i)
		if nbi.NbFloat == nil && nbi.NbIndex == nil && !PyComplex_Check(i) {
			return PyErr_Format(ts, PyExc_TypeError,
				"complex() argument 'imag' must be a real number, not %T",
				i)
		}
	}

	// If we get this far, then the "real" and "imag" parts should both be
	// treated as numbers, and the constructor should return a complex
	// number equal to (real + imag*1j).
	//
	// The following is DEPRECATED:
	// Note that we do NOT assume the input to already be in canonical
	// form; the "real" and "imag" parts might themselves be complex
	// numbers, which slightly complicates the code below.
	if PyComplex_Check(r) {
		// Note that if r is of a complex subtype, we're only retaining its
		// real & imag parts here, and the return value is (properly) of
		// the builtin complex type.
		cr = asComplex(r).cval
		cr_is_complex = true
		nbr = Py_TYPE(orig_r)
		if nbr.NbFloat == nil && nbr.NbIndex == nil {
			if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
				"complex() argument 'real' must be a real number, not %T",
				orig_r) != 0 {
				return NULL
			}
		}
	} else {
		// The "real" part really is entirely real, and contributes nothing
		// in the imaginary direction. Just treat it as a double.
		tmp = PyNumber_Float(ts, r)
		if tmp.IsNULL() {
			return NULL
		}
		cr.real = PyFloat_AsDouble(ts, tmp)
		cr.imag = 0.0
	}
	if i.IsNULL() {
		ci.real = cr.imag
	} else if PyComplex_Check(i) {
		if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
			"complex() argument 'imag' must be a real number, not %T",
			i) != 0 {
			return NULL
		}
		ci = asComplex(i).cval
		ci_is_complex = true
	} else {
		// The "imag" part really is entirely imaginary, and contributes
		// nothing in the real direction. Just treat it as a double.
		tmp = PyNumber_Float(ts, i)
		if tmp.IsNULL() {
			return NULL
		}
		ci.real = PyFloat_AsDouble(ts, tmp)
	}
	// If the input was in canonical form, then the "real" and "imag"
	// parts are real numbers, so that ci.imag and cr.imag are zero. We
	// need this correction in case they were not real numbers.

	if ci_is_complex {
		cr.real -= ci.imag
	}
	if cr_is_complex && !i.IsNULL() {
		ci.real += cr.imag
	}
	return complex_subtype_from_doubles(ts, typ, cr.real, ci.real)
}

// complex_from_number is complex.from_number(number, /), a class method:
// Convert number to a complex floating-point number.
func complex_from_number(ts *ThreadState, typ, number Value) Value {
	return complex_from_number_impl(ts, asType(typ), number)
}

func complex_from_number_impl(ts *ThreadState, typ *TypeObject, number Value) Value {
	if PyComplex_CheckExact(number) && typ == &PyComplex_Type {
		return number
	}
	cv := PyComplex_AsCComplex(ts, number)
	if cv.real == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	result := PyComplex_FromCComplex(cv)
	if typ != &PyComplex_Type && !result.IsNULL() {
		result = PyObject_CallOneArg(ts, typeValue(typ), result)
	}
	return result
}

// complexDoubleMember is a read-only member of type Py_T_DOUBLE of a
// complex.
func complexDoubleMember(name string, field func(*PyComplexObject) float64, doc string) PyMemberDef {
	return PyMemberDef{
		Name:     name,
		Get:      func(ts *ThreadState, obj Value) Value { return PyFloat_FromDouble(field(asComplex(obj))) },
		Flags:    Py_READONLY,
		Doc:      doc,
		ReadOnly: true,
	}
}

func init() {
	PyComplex_Type = TypeObject{
		TpName:      "complex",
		TpBasicsize: 32, // sizeof(PyComplexObject)
		TpRepr:      complex_repr,
		PyNumberMethods: PyNumberMethods{
			NbAdd:        complex_add,
			NbSubtract:   complex_sub,
			NbMultiply:   complex_mul,
			NbPower:      complex_pow,
			NbNegative:   complex_neg,
			NbPositive:   complex_pos,
			NbAbsolute:   complex_abs,
			NbBool:       complex_bool,
			NbTrueDivide: complex_div,
		},
		TpHash:        complex_hash,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		TpDoc:         complex_new__doc__,
		TpRichcompare: complex_richcompare,
		TpMethods: []PyMethodDef{
			{MlName: "from_number", MlMeth: methO(complex_from_number), MlFlags: METH_O | METH_CLASS,
				MlDoc: "from_number($type, number, /)\n--\n\nConvert number to a complex floating-point number."},
			{MlName: "conjugate", MlMeth: methNoargs(complex_conjugate), MlFlags: METH_NOARGS,
				MlDoc: "conjugate($self, /)\n--\n\nReturn the complex conjugate of its argument. (3-4j).conjugate() == 3+4j."},
			{MlName: "__complex__", MlMeth: methNoargs(complex___complex__), MlFlags: METH_NOARGS,
				MlDoc: "__complex__($self, /)\n--\n\nConvert this value to exact type complex."},
			{MlName: "__getnewargs__", MlMeth: methNoargs(complex___getnewargs__), MlFlags: METH_NOARGS,
				MlDoc: "__getnewargs__($self, /)\n--\n\n"},
			COMPLEX___FORMAT___METHODDEF,
		},
		TpMembers: []PyMemberDef{
			complexDoubleMember("real", func(c *PyComplexObject) float64 { return c.cval.real },
				"the real part of a complex number"),
			complexDoubleMember("imag", func(c *PyComplexObject) float64 { return c.cval.imag },
				"the imaginary part of a complex number"),
		},
		TpNew:  actual_complex_new,
		layout: layoutOf[PyComplexObject](0),
	}
	registerStaticType(&PyComplex_Type)
}
