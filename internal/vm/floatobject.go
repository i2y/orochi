// Translates Objects/floatobject.c and Objects/clinic/floatobject.c.h of
// CPython 3.15.3: float.
//
// orochi: an exact float is held in a Value (floatObject); FloatObject is
// an instance of a subclass of float. PyFloat_GetInfo and its
// FloatInfoType (sys.float_info) are in sysmodule.go, with the other
// structseqs of sys. Left out: float.__format__, whose
// _PyFloat_FormatAdvancedWriter is Python/formatter_unicode.c's; the
// freelist and the debug allocator statistics; the branches of
// PyFloat_Pack4/8 and PyFloat_Unpack4/8 for platforms whose floats are not
// IEEE 754 (Go's are). The C library's functions that set errno return it
// here; see _Py_ADJUST_ERANGE1 and float_pow.

package vm

import (
	"math"
	"math/big"
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyunicode"
)

// FloatObject is an instance of a subclass of float.
type FloatObject struct {
	Object
	obFval float64
}

// PyFloat_Type is float.
var PyFloat_Type TypeObject

// PyFloat_Check reports whether v is a float.
func PyFloat_Check(v Value) bool {
	return v.O == floatObject || PyType_IsSubtype(Py_TYPE(v), &PyFloat_Type)
}

// PyFloat_CheckExact reports whether v is an exact float.
func PyFloat_CheckExact(v Value) bool { return v.O == floatObject }

// PyFloat_AS_DOUBLE returns the value of the float v.
func PyFloat_AS_DOUBLE(v Value) float64 {
	if v.O == floatObject {
		return math.Float64frombits(v.N)
	}
	return cast[FloatObject](v.O).obFval
}

// _Py_ADJUST_ERANGE1 (Include/internal/pycore_pymath.h) returns errno,
// the errno after a libm function that returned x, adjusted: (A) If it
// looks like the platform libm set errno=ERANGE due to underflow, clear
// errno. (B) If it looks like the platform libm overflowed but didn't set
// errno, force errno to ERANGE.
func _Py_ADJUST_ERANGE1(errno int, x float64) int {
	if errno == 0 {
		if math.IsInf(x, 0) {
			errno = ERANGE
		}
	} else if errno == ERANGE && x == 0.0 {
		errno = 0
	}
	return errno
}

// _Py_ADJUST_ERANGE2 is _Py_ADJUST_ERANGE1 for a complex result x+yj.
func _Py_ADJUST_ERANGE2(errno int, x, y float64) int {
	if math.IsInf(x, 0) || math.IsInf(y, 0) {
		if errno == 0 {
			errno = ERANGE
		}
	} else if errno == ERANGE {
		errno = 0
	}
	return errno
}

// PyFloat_GetMax returns DBL_MAX.
func PyFloat_GetMax() float64 {
	return math.MaxFloat64
}

// PyFloat_GetMin returns DBL_MIN.
func PyFloat_GetMin() float64 {
	return 0x1p-1022
}

// orochi: PyFloat_GetInfo (sys.float_info) is in sysmodule.go.

// PyFloat_FromDouble returns the float fval.
func PyFloat_FromDouble(fval float64) Value { return MakeFloat(fval) }

// float_from_string_inner converts the bytes s of the str or bytes obj to
// a float; s may have leading and trailing whitespace.
func float_from_string_inner(ts *ThreadState, s string, arg any) Value {
	// orochi: arg is the *Object of the str or the bytes-like object, which
	// has no N: a Value in an interface is an allocation for each float(str).
	obj := Value{O: arg.(*Object)}
	i := 0
	last := len(s)
	// strip leading whitespace
	for i < last && Py_ISSPACE(s[i]) {
		i++
	}
	if i == last {
		return PyErr_Format(ts, PyExc_ValueError,
			"could not convert string to float: "+
				"%R", obj)
	}

	// strip trailing whitespace
	for i < last-1 && Py_ISSPACE(s[last-1]) {
		last--
	}

	// We don't care about overflow or underflow. If the platform supports
	// them, infinities and signed zeroes (on underflow) are fine.
	var end int
	x := PyOS_string_to_double(ts, s[i:], &end, nil)
	if i+end != last {
		return PyErr_Format(ts, PyExc_ValueError,
			"could not convert string to float: "+
				"%R", obj)
	} else if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyFloat_FromDouble(x)
}

// PyFloat_FromString is float(v) for a str, or a bytes-like object v.
// orochi: the bytes of a bytearray or of another buffer are a copy (C
// points into a bytearray, and copies a buffer to NUL-terminate it).
func PyFloat_FromString(ts *ThreadState, v Value) Value {
	var s string
	if PyUnicode_Check(v) {
		s_buffer := _PyUnicode_TransformDecimalAndSpaceToASCII(ts, v)
		if s_buffer.IsNULL() {
			return NULL
		}
		// Simply get a pointer to existing ASCII characters.
		s = asStr(s_buffer).data
	} else if PyBytes_Check(v) {
		s = asBytes(v).obSval
	} else if PyByteArray_Check(v) {
		s = string(PyByteArray_AS_STRING(v))
	} else {
		return floatFromBuffer(ts, v)
	}
	return _Py_string_to_number_with_underscores(ts, s, "float", v, v.O,
		float_from_string_inner)
}

// floatFromBuffer is PyFloat_FromString of an object that is neither a str,
// a bytes nor a bytearray. orochi: a function of its own, so that the
// Py_buffer, which escapes to the heap when its address is passed on, is not
// allocated for float of a str.
func floatFromBuffer(ts *ThreadState, v Value) Value {
	var view Py_buffer
	if PyObject_GetBuffer(ts, v, &view, PyBUF_SIMPLE) != 0 {
		return PyErr_Format(ts, PyExc_TypeError,
			"float() argument must be a string or a real number, not '%.200s'",
			Py_TYPE(v).TpName)
	}
	/* Copy to NUL-terminated buffer. */
	s := string(view.Buf[:view.Len]) // PyBytes_FromStringAndSize(s, len)
	result := _Py_string_to_number_with_underscores(ts, s, "float", v, v.O,
		float_from_string_inner)
	PyBuffer_Release(ts, &view)
	return result
}

// _PyUnicode_TransformDecimalAndSpaceToASCII converts a Unicode object
// holding a decimal value to an ASCII string for using in int, float and
// complex parsers. Transforms code points that have decimal digit property
// to the corresponding ASCII digit code points. Transforms spaces to
// ASCII. Transforms code points starting from the first non-ASCII code
// point that is neither a decimal digit nor a space to the end into '?'.
// orochi: Objects/unicodeobject.c's; here until unicodeobject.go has it.
func _PyUnicode_TransformDecimalAndSpaceToASCII(ts *ThreadState, unicode Value) Value {
	if !PyUnicode_Check(unicode) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	u := asStr(unicode)
	if PyUnicode_IS_ASCII(u) {
		// If the string is already ASCII, just return the same string
		return unicode
	}

	length := PyUnicode_GET_LENGTH(u)
	out := make([]byte, 0, length)
	kind := int(u.kind)
	for i := 0; i < length; i++ {
		ch := PyUnicode_READ(kind, u.data, i)
		if ch < 127 {
			out = append(out, byte(ch))
		} else if pyunicode.IsWhitespace(ch) {
			out = append(out, ' ')
		} else {
			decimal := pyunicode.ToDecimalDigit(ch)
			if decimal < 0 {
				out = append(out, '?')
				break
			}
			out = append(out, byte('0'+decimal))
		}
	}
	return unicodeFromString(string(out)).value()
}

// PyFloat_AsDouble returns op as a C double: a float's value, else through
// __float__ or __index__; -1 with an exception on failure.
func PyFloat_AsDouble(ts *ThreadState, op Value) float64 {
	if op.IsNULL() {
		PyErr_BadArgument(ts)
		return -1
	}

	if PyFloat_Check(op) {
		return PyFloat_AS_DOUBLE(op)
	}

	nb := Py_TYPE(op)
	if nb.NbFloat == nil {
		if nb.NbIndex != nil {
			res := _PyNumber_Index(ts, op)
			if res.IsNULL() {
				return -1
			}
			return PyLong_AsDouble(ts, res)
		}
		PyErr_Format(ts, PyExc_TypeError, "must be real number, not %.50s",
			Py_TYPE(op).TpName)
		return -1
	}

	res := nb.NbFloat(ts, op)
	if res.IsNULL() {
		return -1
	}
	if !PyFloat_CheckExact(res) {
		if !PyFloat_Check(res) {
			PyErr_Format(ts, PyExc_TypeError,
				"%T.__float__() must return a float, not %T",
				op, res)
			return -1
		}
		if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
			"%T.__float__() must return a float, not %T.  "+
				"The ability to return an instance of a strict subclass of float "+
				"is deprecated, and may be removed in a future version of Python.",
			op, res) != 0 {
			return -1
		}
	}

	return PyFloat_AS_DOUBLE(res)
}

// convertToDouble is CPython's CONVERT_TO_DOUBLE macro: the value of the
// float or int obj and true, or the value the caller returns
// (NotImplemented for an obj that is neither, NULL when the conversion
// raised).
func convertToDouble(ts *ThreadState, obj Value) (float64, Value, bool) {
	if obj.O == floatObject {
		return math.Float64frombits(obj.N), NULL, true
	}
	if PyFloat_Check(obj) {
		return PyFloat_AS_DOUBLE(obj), NULL, true
	}
	return _Py_convert_int_to_double(ts, obj)
}

// _Py_convert_int_to_double converts the int v to a float: ok, or the value
// to return (NotImplemented for a v that is not an int, NULL on overflow).
func _Py_convert_int_to_double(ts *ThreadState, v Value) (float64, Value, bool) {
	if PyLong_Check(v) {
		dbl := PyLong_AsDouble(ts, v)
		if dbl == -1.0 && PyErr_Occurred(ts) != nil {
			return 0, NULL, false
		}
		return dbl, NULL, true
	}
	return 0, Py_NotImplemented, false
}

// float_repr is repr(float).
func float_repr(ts *ThreadState, op Value) Value {
	buf, ok := PyOS_double_to_string(ts, PyFloat_AS_DOUBLE(op),
		'r', 0,
		Py_DTSF_ADD_DOT_0,
		nil)
	if !ok {
		return PyErr_NoMemory(ts)
	}
	return PyUnicode_FromString(buf)
}

// Comparison is pretty much a nightmare. When comparing float to float, we
// do it as straightforwardly (and long-windedly) as conceivable, so that,
// e.g., Python x == y delivers the same result as the platform C x == y
// when x and/or y is a NaN. When mixing float with an integer type,
// there's no good *uniform* approach. Converting the double to an integer
// obviously doesn't work, since we may lose info from fractional bits.
// Converting the integer to a double also has two failure modes: (1) an
// int may trigger overflow (too large to fit in the dynamic range of a C
// double); (2) even a C long may have more bits than fit in a C double
// (e.g., on a 64-bit box long may have 63 bits of precision, but a C
// double probably has only 53), and then we can falsely claim equality
// when low-order integer bits are lost by coercion to double. So this part
// is painful too.
func float_richcompare(ts *ThreadState, v, w Value, op int) Value {
	var i, j float64
	var r bool

	i = PyFloat_AS_DOUBLE(v)

	// Switch on the type of w. Set i and j to doubles to be compared, and
	// op to the richcomp to use.
	if PyFloat_Check(w) {
		j = PyFloat_AS_DOUBLE(w)
	} else if !isfinite(i) {
		if PyLong_Check(w) {
			// If i is an infinity, its magnitude exceeds any finite
			// integer, so it doesn't matter which int we compare i with.
			// If i is a NaN, similarly.
			j = 0.0
		} else {
			goto Unimplemented
		}
	} else if PyLong_Check(w) {
		vsign := 0
		if i == 0.0 {
			vsign = 0
		} else if i < 0.0 {
			vsign = -1
		} else {
			vsign = 1
		}
		var wsign int
		var exponent int

		_ = PyLong_GetSign(ts, w, &wsign)
		if vsign != wsign {
			// Magnitudes are irrelevant -- the signs alone determine the
			// outcome.
			i = float64(vsign)
			j = float64(wsign)
			goto Compare
		}
		// The signs are the same.
		// Convert w to a double if it fits. In particular, 0 fits.
		nbits64 := _PyLong_NumBits(w)
		if nbits64 > DBL_MAX_EXP {
			// This Python integer is larger than any finite C double.
			// Replace with little doubles that give the same outcome -- w
			// is so large that its magnitude must exceed the magnitude of
			// any finite float.
			i = float64(vsign)
			j = float64(wsign) * 2.0
			goto Compare
		}
		nbits := int(nbits64)
		if nbits <= 48 {
			j = PyLong_AsDouble(ts, w)
			// It's impossible that <= 48 bits overflowed.
			goto Compare
		}
		_, exponent = math.Frexp(i)
		// exponent is the # of bits in v before the radix point; we know
		// that nbits (the # of bits in w) > 48 at this point
		if exponent < nbits {
			j = i
			i = 0.0
			goto Compare
		}
		if exponent > nbits {
			j = 0.0
			goto Compare
		}
		// v and w have the same number of bits before the radix point.
		// Construct an int from the integer part of v and update op if
		// necessary, so comparing two ints has the same outcome.
		{
			intpart, fracpart := math.Modf(i)
			if fracpart != 0.0 {
				switch op {
				// Non-integer float never equals to an int.
				case Py_EQ:
					return Py_False
				case Py_NE:
					return Py_True
				// For non-integer float, v <= w <=> v < w.
				// If v > 0: trunc(v) < v < trunc(v) + 1
				//   v < w => trunc(v) < w
				//   trunc(v) < w => trunc(v) + 1 <= w => v < w
				// If v < 0: trunc(v) - 1 < v < trunc(v)
				//   v < w => trunc(v) - 1 < w => trunc(v) <= w
				//   trunc(v) <= w => v < w
				case Py_LT, Py_LE:
					if vsign > 0 {
						op = Py_LT
					} else {
						op = Py_LE
					}
				// The same as above, but with opposite directions.
				case Py_GT, Py_GE:
					if vsign > 0 {
						op = Py_GE
					} else {
						op = Py_GT
					}
				}
			}

			vv := PyLong_FromDouble(ts, intpart)
			if vv.IsNULL() {
				return NULL
			}

			if PyLong_CheckExact(w) {
				return PyBool_FromLong(compareTruth(bytecode.Op(op), intOrder(int64(long_compare(vv, w)), 0)))
			}
			r := PyObject_RichCompareBool(ts, vv, w, op)
			if r < 0 {
				return NULL
			}
			return PyBool_FromLong(r != 0)
		}
	} else { // w isn't float or int
		goto Unimplemented
	}

Compare:
	switch op {
	case Py_EQ:
		r = i == j
	case Py_NE:
		r = i != j
	case Py_LE:
		r = i <= j
	case Py_GE:
		r = i >= j
	case Py_LT:
		r = i < j
	case Py_GT:
		r = i > j
	}
	return PyBool_FromLong(r)

Unimplemented:
	return Py_NotImplemented
}

// float_hash is hash(float).
func float_hash(ts *ThreadState, op Value) Py_hash_t {
	return _Py_HashDouble(op, PyFloat_AS_DOUBLE(op))
}

// float_add is float + float.
func float_add(ts *ThreadState, v, w Value) Value {
	a, r, ok := convertToDouble(ts, v)
	if !ok {
		return r
	}
	b, r, ok := convertToDouble(ts, w)
	if !ok {
		return r
	}
	a = a + b
	return PyFloat_FromDouble(a)
}

// float_sub is float - float.
func float_sub(ts *ThreadState, v, w Value) Value {
	a, r, ok := convertToDouble(ts, v)
	if !ok {
		return r
	}
	b, r, ok := convertToDouble(ts, w)
	if !ok {
		return r
	}
	a = a - b
	return PyFloat_FromDouble(a)
}

// float_mul is float * float.
func float_mul(ts *ThreadState, v, w Value) Value {
	a, r, ok := convertToDouble(ts, v)
	if !ok {
		return r
	}
	b, r, ok := convertToDouble(ts, w)
	if !ok {
		return r
	}
	a = a * b
	return PyFloat_FromDouble(a)
}

// float_div is float / float.
func float_div(ts *ThreadState, v, w Value) Value {
	a, r, ok := convertToDouble(ts, v)
	if !ok {
		return r
	}
	b, r, ok := convertToDouble(ts, w)
	if !ok {
		return r
	}
	if b == 0.0 {
		PyErr_SetString(ts, PyExc_ZeroDivisionError,
			"division by zero")
		return NULL
	}
	a = a / b
	return PyFloat_FromDouble(a)
}

// float_rem is float % float.
func float_rem(ts *ThreadState, v, w Value) Value {
	vx, r, ok := convertToDouble(ts, v)
	if !ok {
		return r
	}
	wx, r, ok := convertToDouble(ts, w)
	if !ok {
		return r
	}
	if wx == 0.0 {
		PyErr_SetString(ts, PyExc_ZeroDivisionError,
			"division by zero")
		return NULL
	}
	mod := libm_fmod(vx, wx)
	if mod != 0 {
		// ensure the remainder has the same sign as the denominator
		if (wx < 0) != (mod < 0) {
			mod += wx
		}
	} else {
		// the remainder is zero, and in the presence of signed zeroes fmod
		// returns different results across platforms; ensure it has the
		// same sign as the denominator.
		mod = math.Copysign(0.0, wx)
	}
	return PyFloat_FromDouble(mod)
}

// float_rem_value is float_rem of two doubles, without the boxing; wx is
// not zero. orochi: compiled code (aot.go) calls it. float_rem makes the
// computation itself, as CPython's does: Go does not inline this function,
// and a call of it would cost each float % float a call.
func float_rem_value(vx, wx float64) float64 {
	mod := libm_fmod(vx, wx)
	if mod != 0 {
		// ensure the remainder has the same sign as the denominator
		if (wx < 0) != (mod < 0) {
			mod += wx
		}
	} else {
		// the remainder is zero, and in the presence of signed zeroes fmod
		// returns different results across platforms; ensure it has the
		// same sign as the denominator.
		mod = math.Copysign(0.0, wx)
	}
	return mod
}

// _float_div_mod returns the floor quotient and the remainder of vx and wx.
func _float_div_mod(vx, wx float64) (floordiv, mod float64) {
	mod = libm_fmod(vx, wx)
	// fmod is typically exact, so vx-mod is *mathematically* an exact
	// multiple of wx. But this is fp arithmetic, and fp vx - mod is an
	// approximation; the result is that div may not be an exact integral
	// value after the division, although it will always be very close to
	// one.
	div := (vx - mod) / wx
	if mod != 0 {
		// ensure the remainder has the same sign as the denominator
		if (wx < 0) != (mod < 0) {
			mod += wx
			div -= 1.0
		}
	} else {
		// the remainder is zero, and in the presence of signed zeroes fmod
		// returns different results across platforms; ensure it has the
		// same sign as the denominator.
		mod = math.Copysign(0.0, wx)
	}
	// snap quotient to nearest integral value
	if div != 0 {
		floordiv = math.Floor(div)
		if div-floordiv > 0.5 {
			floordiv += 1.0
		}
	} else {
		// div is zero - get the same sign as the true quotient
		floordiv = math.Copysign(0.0, vx/wx) // zero w/ sign of vx/wx
	}
	return floordiv, mod
}

// float_divmod is divmod(float, float).
func float_divmod(ts *ThreadState, v, w Value) Value {
	vx, r, ok := convertToDouble(ts, v)
	if !ok {
		return r
	}
	wx, r, ok := convertToDouble(ts, w)
	if !ok {
		return r
	}
	if wx == 0.0 {
		PyErr_SetString(ts, PyExc_ZeroDivisionError, "division by zero")
		return NULL
	}
	floordiv, mod := _float_div_mod(vx, wx)
	return PyTuple_Pack(PyFloat_FromDouble(floordiv), PyFloat_FromDouble(mod))
}

// float_floor_div is float // float.
func float_floor_div(ts *ThreadState, v, w Value) Value {
	vx, r, ok := convertToDouble(ts, v)
	if !ok {
		return r
	}
	wx, r, ok := convertToDouble(ts, w)
	if !ok {
		return r
	}
	if wx == 0.0 {
		PyErr_SetString(ts, PyExc_ZeroDivisionError, "division by zero")
		return NULL
	}
	floordiv, _ := _float_div_mod(vx, wx)
	return PyFloat_FromDouble(floordiv)
}

// DOUBLE_IS_ODD_INTEGER determines whether x is an odd integer or not;
// assumes that x is not an infinity or nan.
func DOUBLE_IS_ODD_INTEGER(x float64) bool { return libm_fmod(math.Abs(x), 2.0) == 1.0 }

// float_pow is pow(float, float).
func float_pow(ts *ThreadState, v, w, z Value) Value {
	negate_result := false

	if !Is(z, Py_None) {
		PyErr_SetString(ts, PyExc_TypeError, "pow() 3rd argument not "+
			"allowed unless all arguments are integers")
		return NULL
	}

	iv, r, ok := convertToDouble(ts, v)
	if !ok {
		return r
	}
	iw, r, ok := convertToDouble(ts, w)
	if !ok {
		return r
	}

	// Sort out special cases here instead of relying on pow()
	if iw == 0 { // v**0 is 1, even 0**0
		return PyFloat_FromDouble(1.0)
	}
	if math.IsNaN(iv) { // nan**w = nan, unless w == 0
		return PyFloat_FromDouble(iv)
	}
	if math.IsNaN(iw) { // v**nan = nan, unless v == 1; 1**nan = 1
		if iv == 1.0 {
			return PyFloat_FromDouble(1.0)
		}
		return PyFloat_FromDouble(iw)
	}
	if math.IsInf(iw, 0) {
		// v**inf is: 0.0 if abs(v) < 1; 1.0 if abs(v) == 1; inf if
		//     abs(v) > 1 (including case where v infinite)
		//
		// v**-inf is: inf if abs(v) < 1; 1.0 if abs(v) == 1; 0.0 if
		//     abs(v) > 1 (including case where v infinite)
		iv = math.Abs(iv)
		if iv == 1.0 {
			return PyFloat_FromDouble(1.0)
		} else if (iw > 0.0) == (iv > 1.0) {
			return PyFloat_FromDouble(math.Abs(iw)) // return inf
		} else {
			return PyFloat_FromDouble(0.0)
		}
	}
	if math.IsInf(iv, 0) {
		// (+-inf)**w is: inf for w positive, 0 for w negative; in both
		//     cases, we need to add the appropriate sign if w is an odd
		//     integer.
		iw_is_odd := DOUBLE_IS_ODD_INTEGER(iw)
		if iw > 0.0 {
			if iw_is_odd {
				return PyFloat_FromDouble(iv)
			}
			return PyFloat_FromDouble(math.Abs(iv))
		}
		if iw_is_odd {
			return PyFloat_FromDouble(math.Copysign(0.0, iv))
		}
		return PyFloat_FromDouble(0.0)
	}
	if iv == 0.0 { // 0**w is: 0 for w positive, 1 for w zero (already
		// dealt with above), and an error if w is negative.
		iw_is_odd := DOUBLE_IS_ODD_INTEGER(iw)
		if iw < 0.0 {
			PyErr_SetString(ts, PyExc_ZeroDivisionError,
				"zero to a negative power")
			return NULL
		}
		// use correct sign if iw is odd
		if iw_is_odd {
			return PyFloat_FromDouble(iv)
		}
		return PyFloat_FromDouble(0.0)
	}

	if iv < 0.0 {
		// Whether this is an error is a mess, and bumps into libm bugs so
		// we have to figure it out ourselves.
		if iw != math.Floor(iw) {
			// Negative numbers raised to fractional powers become complex.
			return complex_pow(ts, v, w, z)
		}
		// iw is an exact integer, albeit perhaps a very large one.
		// Replace iv by its absolute value and remember to negate the pow
		// result if iw is odd.
		iv = -iv
		negate_result = DOUBLE_IS_ODD_INTEGER(iw)
	}

	if iv == 1.0 { // 1**w is 1, even 1**inf and 1**nan
		// (-1) ** large_integer also ends up here. Here's an extract from
		// the comments for the previous implementation explaining why
		// this special case is necessary:
		//
		// -1 raised to an exact integer should never be exceptional.
		// Alas, some libms (chiefly glibc as of early 2003) return NaN and
		// set EDOM on pow(-1, large_int) if the int doesn't happen to be
		// representable in a *C* integer. That's a bug.
		if negate_result {
			return PyFloat_FromDouble(-1.0)
		}
		return PyFloat_FromDouble(1.0)
	}

	// Now iv and iw are finite, iw is nonzero, and iv is positive and not
	// equal to 1.0. We finally allow the platform pow to step in and do
	// the rest.
	errno := 0
	ix := libm_pow(iv, iw)
	errno = _Py_ADJUST_ERANGE1(errno, ix)
	if negate_result {
		ix = -ix
	}

	if errno != 0 {
		// We don't expect any errno value other than ERANGE, but the
		// range of libm bugs appears unbounded.
		exc := PyExc_ValueError
		if errno == ERANGE {
			exc = PyExc_OverflowError
		}
		return PyErr_SetFromErrno(ts, exc, errno)
	}
	return PyFloat_FromDouble(ix)
}

// How float_pow_value ends: with its result, or where float_pow returns a
// complex or raises.
const (
	floatPowResult       = iota
	floatPowComplex      // a negative base and a finite exponent that is not an integer
	floatPowZeroNegative // ZeroDivisionError: zero to a negative power
	floatPowErrno        // libm's pow set errno (ERANGE: OverflowError)
)

// float_pow_value is float_pow of two doubles, without the boxing: the
// result when end is floatPowResult, and the errno of floatPowErrno.
// orochi: compiled code (aot.go) calls it. float_pow makes the computation
// itself, as CPython's does: Go does not inline this function, and a call
// of it would cost each float ** float a call.
func float_pow_value(iv, iw float64) (ix float64, end int, errno int) {
	negate_result := false

	// Sort out special cases here instead of relying on pow()
	if iw == 0 { // v**0 is 1, even 0**0
		return 1.0, floatPowResult, 0
	}
	if math.IsNaN(iv) { // nan**w = nan, unless w == 0
		return iv, floatPowResult, 0
	}
	if math.IsNaN(iw) { // v**nan = nan, unless v == 1; 1**nan = 1
		if iv == 1.0 {
			return 1.0, floatPowResult, 0
		}
		return iw, floatPowResult, 0
	}
	if math.IsInf(iw, 0) {
		// v**inf is: 0.0 if abs(v) < 1; 1.0 if abs(v) == 1; inf if
		//     abs(v) > 1 (including case where v infinite)
		//
		// v**-inf is: inf if abs(v) < 1; 1.0 if abs(v) == 1; 0.0 if
		//     abs(v) > 1 (including case where v infinite)
		iv = math.Abs(iv)
		if iv == 1.0 {
			return 1.0, floatPowResult, 0
		} else if (iw > 0.0) == (iv > 1.0) {
			return math.Abs(iw), floatPowResult, 0 // return inf
		} else {
			return 0.0, floatPowResult, 0
		}
	}
	if math.IsInf(iv, 0) {
		// (+-inf)**w is: inf for w positive, 0 for w negative; in both
		//     cases, we need to add the appropriate sign if w is an odd
		//     integer.
		iw_is_odd := DOUBLE_IS_ODD_INTEGER(iw)
		if iw > 0.0 {
			if iw_is_odd {
				return iv, floatPowResult, 0
			}
			return math.Abs(iv), floatPowResult, 0
		}
		if iw_is_odd {
			return math.Copysign(0.0, iv), floatPowResult, 0
		}
		return 0.0, floatPowResult, 0
	}
	if iv == 0.0 { // 0**w is: 0 for w positive, 1 for w zero (already
		// dealt with above), and an error if w is negative.
		iw_is_odd := DOUBLE_IS_ODD_INTEGER(iw)
		if iw < 0.0 {
			return 0, floatPowZeroNegative, 0
		}
		// use correct sign if iw is odd
		if iw_is_odd {
			return iv, floatPowResult, 0
		}
		return 0.0, floatPowResult, 0
	}

	if iv < 0.0 {
		// Whether this is an error is a mess, and bumps into libm bugs so
		// we have to figure it out ourselves.
		if iw != math.Floor(iw) {
			// Negative numbers raised to fractional powers become complex.
			return 0, floatPowComplex, 0
		}
		// iw is an exact integer, albeit perhaps a very large one.
		// Replace iv by its absolute value and remember to negate the pow
		// result if iw is odd.
		iv = -iv
		negate_result = DOUBLE_IS_ODD_INTEGER(iw)
	}

	if iv == 1.0 { // 1**w is 1, even 1**inf and 1**nan
		// (-1) ** large_integer also ends up here. Here's an extract from
		// the comments for the previous implementation explaining why
		// this special case is necessary:
		//
		// -1 raised to an exact integer should never be exceptional.
		// Alas, some libms (chiefly glibc as of early 2003) return NaN and
		// set EDOM on pow(-1, large_int) if the int doesn't happen to be
		// representable in a *C* integer. That's a bug.
		if negate_result {
			return -1.0, floatPowResult, 0
		}
		return 1.0, floatPowResult, 0
	}

	// Now iv and iw are finite, iw is nonzero, and iv is positive and not
	// equal to 1.0. We finally allow the platform pow to step in and do
	// the rest.
	errno = 0
	ix = libm_pow(iv, iw)
	errno = _Py_ADJUST_ERANGE1(errno, ix)
	if negate_result {
		ix = -ix
	}

	if errno != 0 {
		return ix, floatPowErrno, errno
	}
	return ix, floatPowResult, 0
}

// float_neg is -float.
func float_neg(ts *ThreadState, op Value) Value {
	return PyFloat_FromDouble(-PyFloat_AS_DOUBLE(op))
}

// float_abs is abs(float).
func float_abs(ts *ThreadState, op Value) Value {
	return PyFloat_FromDouble(math.Abs(PyFloat_AS_DOUBLE(op)))
}

// float_bool is bool(float).
func float_bool(ts *ThreadState, op Value) int {
	if PyFloat_AS_DOUBLE(op) != 0.0 {
		return 1
	}
	return 0
}

// float_is_integer is float.is_integer(): Return True if the float is an
// integer.
func float_is_integer(ts *ThreadState, self Value) Value {
	x := PyFloat_AsDouble(ts, self)

	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if math.IsInf(x, 0) || math.IsNaN(x) {
		return Py_False
	}
	// orochi: C sets errno = 0 and checks it after floor(), which does
	// not set it.
	return PyBool_FromLong(math.Floor(x) == x)
}

// float___trunc__ is float.__trunc__() and float's nb_int: Return the
// Integral closest to x between 0 and x.
func float___trunc__(ts *ThreadState, self Value) Value {
	return PyLong_FromDouble(ts, PyFloat_AS_DOUBLE(self))
}

// float___floor__ is float.__floor__(): Return the floor as an Integral.
func float___floor__(ts *ThreadState, self Value) Value {
	x := PyFloat_AS_DOUBLE(self)
	return PyLong_FromDouble(ts, math.Floor(x))
}

// float___ceil__ is float.__ceil__(): Return the ceiling as an Integral.
func float___ceil__(ts *ThreadState, self Value) Value {
	x := PyFloat_AS_DOUBLE(self)
	return PyLong_FromDouble(ts, math.Ceil(x))
}

// longFromDoubleSmall is the cheap way out of PyLong_FromDouble: the C long
// of dval, truncated, when -2**63 < dval < 2**63. orochi: compiled code
// (aot.go) calls it too.
func longFromDoubleSmall(dval float64) (int64, bool) {
	const int_max = 9223372036854775808.0 // (unsigned long)LONG_MAX + 1
	if -int_max < dval && dval < int_max {
		return int64(dval), true
	}
	return 0, false
}

// PyLong_FromDouble returns int(dval), or raises for an infinity or NaN.
// orochi: Objects/longobject.c's; here until longobject.go has it.
func PyLong_FromDouble(ts *ThreadState, dval float64) Value {
	// Try to get out cheap if this fits in a long.
	if v, ok := longFromDoubleSmall(dval); ok {
		return PyLong_FromLong(v)
	}
	if math.IsInf(dval, 0) {
		PyErr_SetString(ts, PyExc_OverflowError,
			"cannot convert float infinity to integer")
		return NULL
	}
	if math.IsNaN(dval) {
		PyErr_SetString(ts, PyExc_ValueError,
			"cannot convert float NaN to integer")
		return NULL
	}
	b, _ := new(big.Float).SetFloat64(math.Trunc(dval)).Int(nil)
	return PyLong_FromBig(b)
}

// double_round rounds a finite double to the closest multiple of
// 10**-ndigits; here ndigits is within reasonable bounds (typically, -308
// <= ndigits <= 323). Returns a Python float, or sets a Python error and
// returns NULL on failure (OverflowError and memory errors are possible).
// This is the version of double_round that uses the correctly-rounded
// string<->double conversions from Python/dtoa.c.
func double_round(ts *ThreadState, x float64, ndigits int) Value {
	// round to a decimal string
	buf, decpt, sign := _Py_dg_dtoa(x, 3, ndigits)

	// copy buf to mybuf, adding exponent, sign and leading 0
	mybuf := make([]byte, 0, len(buf)+16)
	if sign != 0 {
		mybuf = append(mybuf, '-')
	}
	mybuf = append(mybuf, '0')
	mybuf = append(mybuf, buf...)
	mybuf = append(mybuf, 'e')
	mybuf = appendInt(mybuf, decpt-len(buf))

	// and convert the resulting string back to a double
	rounded, _, errno := _Py_dg_strtod(string(mybuf))
	if errno == ERANGE && math.Abs(rounded) >= 1. {
		PyErr_SetString(ts, PyExc_OverflowError,
			"rounded value too large to represent")
		return NULL
	}
	return PyFloat_FromDouble(rounded)
}

// appendInt appends the decimal form of i to b (C's "%d").
func appendInt(b []byte, i int) []byte {
	if i < 0 {
		b = append(b, '-')
		i = -i
	}
	var d [20]byte
	n := len(d)
	for {
		n--
		d[n] = byte('0' + i%10)
		i /= 10
		if i == 0 {
			break
		}
	}
	return append(b, d[n:]...)
}

// float___round__ is float.__round__(ndigits=None, /): Return the
// Integral closest to x, rounding half toward even. When an argument is
// passed, work like built-in round(x, ndigits).
func float___round__(ts *ThreadState, self Value, args []Value) Value {
	o_ndigits := Py_None

	if !_PyArg_CheckPositional(ts, "__round__", len(args), 0, 1) {
		return NULL
	}
	if len(args) >= 1 {
		o_ndigits = args[0]
	}
	return float___round___impl(ts, self, o_ndigits)
}

// float___round___impl rounds the float v to the closest multiple of
// 10**-ndigits.
func float___round___impl(ts *ThreadState, self Value, o_ndigits Value) Value {
	x := PyFloat_AsDouble(ts, self)
	if Is(o_ndigits, Py_None) {
		// single-argument round or with None ndigits: round to nearest
		// integer
		rounded := math.Round(x)
		if math.Abs(x-rounded) == 0.5 {
			// halfway case: round to even
			rounded = 2.0 * math.Round(x/2.0)
		}
		return PyLong_FromDouble(ts, rounded)
	}

	// interpret second argument as a Py_ssize_t; clips on overflow
	ndigits := PyNumber_AsSsize_t(ts, o_ndigits, nil)
	if ndigits == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	// nans and infinities round to themselves
	if math.IsInf(x, 0) || math.IsNaN(x) {
		return PyFloat_FromDouble(x)
	}

	// Deal with extreme values for ndigits. For ndigits > NDIGITS_MAX, x
	// always rounds to itself. For ndigits < NDIGITS_MIN, x always rounds
	// to +-0.0. Here 0.30103 is an upper bound for log10(2).
	// NDIGITS_MAX is (int)((DBL_MANT_DIG-DBL_MIN_EXP) * 0.30103), and
	// NDIGITS_MIN is (-(int)((DBL_MAX_EXP + 1) * 0.30103)).
	const NDIGITS_MAX = 323
	const NDIGITS_MIN = -308
	if ndigits > NDIGITS_MAX {
		// return x
		return PyFloat_FromDouble(x)
	} else if ndigits < NDIGITS_MIN {
		// return 0.0, but with sign of x
		return PyFloat_FromDouble(0.0 * x)
	}
	// finite x, and ndigits is not unreasonably large
	return double_round(ts, x, ndigits)
}

// float_float is float.__float__ (nb_float and nb_positive): the float
// itself, or an exact float of a subclass's value.
func float_float(ts *ThreadState, v Value) Value {
	if PyFloat_CheckExact(v) {
		return v
	}
	return PyFloat_FromDouble(cast[FloatObject](v.O).obFval)
}

// float_conjugate is float.conjugate(): Return self, the complex conjugate
// of any float.
func float_conjugate(ts *ThreadState, self Value) Value {
	return float_float(ts, self)
}

// turn ASCII hex characters into integer values and vice versa

func char_from_hex(x int) byte {
	return Py_hexdigits[x]
}

// This table maps characters to their hexadecimal values, only works with
// encodings whose lower half is ASCII (like UTF-8). '0' maps to 0, ...,
// '9' maps to 9. 'a' and 'A' map to 10, ..., 'f' and 'F' map to 15. All
// other indices map to -1.
var _CHAR_TO_HEX = func() (t [256]int8) {
	for i := range t {
		t[i] = -1
	}
	for i := 0; i < 10; i++ {
		t['0'+i] = int8(i)
	}
	for i := 0; i < 6; i++ {
		t['a'+i] = int8(10 + i)
		t['A'+i] = int8(10 + i)
	}
	return t
}()

// hex_from_char converts a character to its hexadecimal value, or -1 if
// it's not a valid hexadecimal character, only works with encodings whose
// lower half is ASCII (like UTF-8).
func hex_from_char(c byte) int {
	return int(_CHAR_TO_HEX[c])
}

// TOHEX_NBITS is DBL_MANT_DIG rounded up to the next integer of the form
// 4k+1.
const TOHEX_NBITS = DBL_MANT_DIG + 3 - (DBL_MANT_DIG+2)%4

// float_hex is float.hex(): Return a hexadecimal representation of a
// floating-point number.
func float_hex(ts *ThreadState, self Value) Value {
	// Space for 1+(TOHEX_NBITS-1)/4 digits, a decimal point, and the
	// trailing NUL byte.
	var s [(TOHEX_NBITS-1)/4 + 3]byte

	x, r, ok := convertToDouble(ts, self)
	if !ok {
		return r
	}

	if math.IsNaN(x) || math.IsInf(x, 0) {
		return float_repr(ts, self)
	}

	if x == 0.0 {
		if math.Copysign(1.0, x) == -1.0 {
			return PyUnicode_FromString("-0x0.0p+0")
		}
		return PyUnicode_FromString("0x0.0p+0")
	}

	m, e := math.Frexp(math.Abs(x))
	shift := 1 - max(DBL_MIN_EXP-e, 0)
	m = math.Ldexp(m, shift)
	e -= shift

	si := 0
	s[si] = char_from_hex(int(m))
	si++
	m -= float64(int(m))
	s[si] = '.'
	si++
	for i := 0; i < (TOHEX_NBITS-1)/4; i++ {
		m *= 16.0
		s[si] = char_from_hex(int(m))
		si++
		m -= float64(int(m))
	}

	var esign int
	if e < 0 {
		esign = '-'
		e = -e
	} else {
		esign = '+'
	}

	if x < 0.0 {
		return PyUnicode_FromFormat(ts, "-0x%sp%c%d", string(s[:si]), esign, e)
	}
	return PyUnicode_FromFormat(ts, "0x%sp%c%d", string(s[:si]), esign, e)
}

// strtol is C's strtol(s + i, NULL, 10) for the characters at i (no
// leading whitespace there): an optional sign and decimal digits,
// clamped to the range of a C long. orochi: a long has 64 bits, as on
// Linux and macOS (Windows's has 32).
func strtol(s string, i int) int64 {
	neg := false
	switch cAt(s, i) {
	case '-':
		neg = true
		fallthrough
	case '+':
		i++
	}
	var acc uint64
	overflow := false
	for c := cAt(s, i); '0' <= c && c <= '9'; c = cAt(s, i) {
		if acc > (math.MaxUint64-9)/10 {
			overflow = true
		} else {
			acc = acc*10 + uint64(c-'0')
		}
		i++
	}
	if neg {
		if overflow || acc > 1<<63 {
			return math.MinInt64
		}
		return -int64(acc)
	}
	if overflow || acc > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(acc)
}

// float_fromhex is float.fromhex(string, /), a class method: Create a
// floating-point number from a hexadecimal string.
func float_fromhex(ts *ThreadState, typ, string_ Value) Value {
	return float_fromhex_impl(ts, asType(typ), string_)
}

func float_fromhex_impl(ts *ThreadState, typ *TypeObject, string_ Value) Value {
	var result Value
	var x float64
	var exp, top_exp, lsb, key_digit int64
	var s, coeff_start, s_store, coeff_end, exp_start, s_end int
	var half_eps, digit int
	var round_up bool
	negate := false
	var ndigits, fdigits, i int
	var str string

	// For the sake of simplicity and correctness, we impose an artificial
	// limit on ndigits, the total number of hex digits in the coefficient
	// The limit is chosen to ensure that, writing exp for the exponent,
	//
	//   (1) if exp > LONG_MAX/2 then the value of the hex string is
	//   guaranteed to overflow (provided it's nonzero)
	//
	//   (2) if exp < LONG_MIN/2 then the value of the hex string is
	//   guaranteed to underflow to 0.
	//
	//   (3) if LONG_MIN/2 <= exp <= LONG_MAX/2 then there's no danger of
	//   overflow in the calculation of exp and top_exp below.
	//
	// More specifically, ndigits is assumed to satisfy the following
	// inequalities:
	//
	//   4*ndigits <= DBL_MIN_EXP - DBL_MANT_DIG - LONG_MIN/2
	//   4*ndigits <= LONG_MAX/2 + 1 - DBL_MAX_EXP
	//
	// If either of these inequalities is not satisfied, a ValueError is
	// raised. Otherwise, write x for the value of the hex string, and
	// assume x is nonzero. Then
	//
	//   2**(exp-4*ndigits) <= |x| < 2**(exp+4*ndigits).
	//
	// Now if exp > LONG_MAX/2 then:
	//
	//   exp - 4*ndigits >= LONG_MAX/2 + 1 - (LONG_MAX/2 + 1 - DBL_MAX_EXP)
	//                    = DBL_MAX_EXP
	//
	// so |x| >= 2**DBL_MAX_EXP, which is too large to be stored in C
	// double, so overflows. If exp < LONG_MIN/2, then
	//
	//   exp + 4*ndigits <= LONG_MIN/2 - 1 + (
	//                      DBL_MIN_EXP - DBL_MANT_DIG - LONG_MIN/2)
	//                    = DBL_MIN_EXP - DBL_MANT_DIG - 1
	//
	// and so |x| < 2**(DBL_MIN_EXP-DBL_MANT_DIG-1), hence underflows to 0
	// when converted to a C double.
	//
	// It's easy to show that if LONG_MIN/2 <= exp <= LONG_MAX/2 then both
	// exp+4*ndigits and exp-4*ndigits are within the range of a long.
	const LONG_MAX, LONG_MIN = math.MaxInt64, math.MinInt64

	// s = PyUnicode_AsUTF8AndSize(string, &length)
	if !PyUnicode_Check(string_) {
		PyErr_BadArgument(ts)
		return NULL
	}
	str, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(string_))
	if !ok {
		return NULL
	}
	s_end = len(str)

	// HEX_DIGIT(j), for 0 <= j < ndigits, gives the jth most significant
	// digit
	HEX_DIGIT := func(j int) int {
		if j < fdigits {
			return hex_from_char(cAt(str, coeff_end-j))
		}
		return hex_from_char(cAt(str, coeff_end-1-j))
	}

	//********************
	// Parse the string *
	//********************

	// leading whitespace
	for Py_ISSPACE(cAt(str, s)) {
		s++
	}

	// infinities and nans
	{
		var n int
		x, n = _Py_parse_inf_or_nan(str[s:])
		coeff_end = s + n
	}
	if coeff_end != s {
		s = coeff_end
		goto finished
	}

	// optional sign
	if cAt(str, s) == '-' {
		s++
		negate = true
	} else if cAt(str, s) == '+' {
		s++
	}

	// [0x]
	s_store = s
	if cAt(str, s) == '0' {
		s++
		if cAt(str, s) == 'x' || cAt(str, s) == 'X' {
			s++
		} else {
			s = s_store
		}
	}

	// coefficient: <integer> [. <fraction>]
	coeff_start = s
	for hex_from_char(cAt(str, s)) >= 0 {
		s++
	}
	s_store = s
	if cAt(str, s) == '.' {
		s++
		for hex_from_char(cAt(str, s)) >= 0 {
			s++
		}
		coeff_end = s - 1
	} else {
		coeff_end = s
	}

	// ndigits = total # of hex digits; fdigits = # after point
	ndigits = coeff_end - coeff_start
	fdigits = coeff_end - s_store
	if ndigits == 0 {
		goto parse_error
	}
	if int64(ndigits) > min(DBL_MIN_EXP-DBL_MANT_DIG-LONG_MIN/2,
		LONG_MAX/2+1-DBL_MAX_EXP)/4 {
		goto insane_length_error
	}

	// [p <exponent>]
	if cAt(str, s) == 'p' || cAt(str, s) == 'P' {
		s++
		exp_start = s
		if cAt(str, s) == '-' || cAt(str, s) == '+' {
			s++
		}
		if !('0' <= cAt(str, s) && cAt(str, s) <= '9') {
			goto parse_error
		}
		s++
		for '0' <= cAt(str, s) && cAt(str, s) <= '9' {
			s++
		}
		exp = strtol(str, exp_start)
	} else {
		exp = 0
	}

	//*******************************************
	// Compute rounded value of the hex string *
	//*******************************************

	// Discard leading zeros, and catch extreme overflow and underflow
	for ndigits > 0 && HEX_DIGIT(ndigits-1) == 0 {
		ndigits--
	}
	if ndigits == 0 || exp < LONG_MIN/2 {
		x = 0.0
		goto finished
	}
	if exp > LONG_MAX/2 {
		goto overflow_error
	}

	// Adjust exponent for fractional part.
	exp = exp - 4*int64(fdigits)

	// top_exp = 1 more than exponent of most sig. bit of coefficient
	top_exp = exp + 4*(int64(ndigits)-1)
	for digit = HEX_DIGIT(ndigits - 1); digit != 0; digit /= 2 {
		top_exp++
	}

	// catch almost all nonextreme cases of overflow and underflow here
	if top_exp < DBL_MIN_EXP-DBL_MANT_DIG {
		x = 0.0
		goto finished
	}
	if top_exp > DBL_MAX_EXP {
		goto overflow_error
	}

	// lsb = exponent of least significant bit of the *rounded* value. This
	// is top_exp - DBL_MANT_DIG unless result is subnormal.
	lsb = max(top_exp, int64(DBL_MIN_EXP)) - DBL_MANT_DIG

	x = 0.0
	if exp >= lsb {
		// no rounding required
		for i = ndigits - 1; i >= 0; i-- {
			x = 16.0*x + float64(HEX_DIGIT(i))
		}
		x = math.Ldexp(x, int(exp))
		goto finished
	}
	// rounding required. key_digit is the index of the hex digit
	// containing the first bit to be rounded away.
	half_eps = 1 << int((lsb-exp-1)%4)
	key_digit = (lsb - exp - 1) / 4
	for i = ndigits - 1; int64(i) > key_digit; i-- {
		x = 16.0*x + float64(HEX_DIGIT(i))
	}
	digit = HEX_DIGIT(int(key_digit))
	x = 16.0*x + float64(digit&(16-2*half_eps))

	// round-half-even: round up if bit lsb-1 is 1 and at least one of bits
	// lsb, lsb-2, lsb-3, lsb-4, ... is 1.
	if (digit & half_eps) != 0 {
		round_up = false
		if (digit&(3*half_eps-1)) != 0 || (half_eps == 8 &&
			int(key_digit)+1 < ndigits && (HEX_DIGIT(int(key_digit)+1)&1) != 0) {
			round_up = true
		} else {
			for i = int(key_digit) - 1; i >= 0; i-- {
				if HEX_DIGIT(i) != 0 {
					round_up = true
					break
				}
			}
		}
		if round_up {
			x += float64(2 * half_eps)
			if top_exp == DBL_MAX_EXP &&
				x == math.Ldexp(float64(2*half_eps), DBL_MANT_DIG) {
				// overflow corner case: pre-rounded value <
				// 2**DBL_MAX_EXP; rounded=2**DBL_MAX_EXP.
				goto overflow_error
			}
		}
	}
	x = math.Ldexp(x, int(exp+4*key_digit))

finished:
	// optional trailing whitespace leading to the end of the string
	for Py_ISSPACE(cAt(str, s)) {
		s++
	}
	if s != s_end {
		goto parse_error
	}
	if negate {
		result = PyFloat_FromDouble(-x)
	} else {
		result = PyFloat_FromDouble(x)
	}
	if typ != &PyFloat_Type && !result.IsNULL() {
		result = PyObject_CallOneArg(ts, typeValue(typ), result)
	}
	return result

overflow_error:
	PyErr_SetString(ts, PyExc_OverflowError,
		"hexadecimal value too large to represent as a float")
	return NULL

parse_error:
	PyErr_SetString(ts, PyExc_ValueError,
		"invalid hexadecimal floating-point string")
	return NULL

insane_length_error:
	PyErr_SetString(ts, PyExc_ValueError,
		"hexadecimal string too long to convert")
	return NULL
}

// float_as_integer_ratio is float.as_integer_ratio(): Return a pair of
// integers, whose ratio is exactly equal to the original float.
func float_as_integer_ratio(ts *ThreadState, self Value) Value {
	self_double, r, ok := convertToDouble(ts, self)
	if !ok {
		return r
	}

	if math.IsInf(self_double, 0) {
		PyErr_SetString(ts, PyExc_OverflowError,
			"cannot convert Infinity to integer ratio")
		return NULL
	}
	if math.IsNaN(self_double) {
		PyErr_SetString(ts, PyExc_ValueError,
			"cannot convert NaN to integer ratio")
		return NULL
	}

	float_part, exponent := math.Frexp(self_double) // self_double == float_part * 2**exponent exactly

	for i := 0; i < 300 && float_part != math.Floor(float_part); i++ {
		float_part *= 2.0
		exponent--
	}
	// self == float_part * 2**exponent exactly and float_part is integral.
	// If FLT_RADIX != 2, the 300 steps may leave a tiny fractional part to
	// be truncated by PyLong_FromDouble().

	numerator := PyLong_FromDouble(ts, float_part)
	if numerator.IsNULL() {
		return NULL
	}
	denominator := PyLong_FromLong(1)
	py_exponent := PyLong_FromLong(int64(max(exponent, -exponent)))

	// fold in 2**exponent
	// orochi: C calls long_lshift through PyLong_Type's nb_lshift.
	if exponent > 0 {
		numerator = long_lshift(ts, numerator, py_exponent)
		if numerator.IsNULL() {
			return NULL
		}
	} else {
		denominator = long_lshift(ts, denominator, py_exponent)
		if denominator.IsNULL() {
			return NULL
		}
	}

	return PyTuple_Pack(numerator, denominator)
}

const float_new__doc__ = "float(x=0, /)\n" +
	"--\n" +
	"\n" +
	"Convert a string or number to a floating-point number, if possible."

// float_new is float.__new__(x=0, /), Argument Clinic's parsing.
func float_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	base_tp := &PyFloat_Type
	var x Value

	if (typ == base_tp || isFunc(typ.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "float", kwargs) {
		return NULL
	}
	if !_PyArg_CheckPositional(ts, "float", PyTuple_GET_SIZE(args), 0, 1) {
		return NULL
	}
	if PyTuple_GET_SIZE(args) >= 1 {
		x = args.ObItem[0]
	}
	return float_new_impl(ts, typ, x)
}

// float_new_impl converts a string or number to a floating-point number,
// if possible.
func float_new_impl(ts *ThreadState, typ *TypeObject, x Value) Value {
	if typ != &PyFloat_Type {
		if x.IsNULL() {
			x = MakeInt(0) // _PyLong_GetZero()
		}
		return float_subtype_new(ts, typ, x) // Wimp out
	}

	if x.IsNULL() {
		return PyFloat_FromDouble(0.0)
	}
	// If it's a string, but not a string subclass, use PyFloat_FromString.
	if PyUnicode_CheckExact(x) {
		return PyFloat_FromString(ts, x)
	}
	return PyNumber_Float(ts, x)
}

// float_subtype_new is the wimpy, slow approach to tp_new calls for
// subtypes of float: first create a regular float from whatever arguments
// we got, then allocate a subtype instance and initialize its ob_fval
// from the regular float. The regular float is then thrown away.
func float_subtype_new(ts *ThreadState, typ *TypeObject, x Value) Value {
	tmp := float_new_impl(ts, &PyFloat_Type, x)
	if tmp.IsNULL() {
		return NULL
	}
	newobj := PyType_GenericAlloc(ts, typ, 0)
	if newobj.IsNULL() {
		return NULL
	}
	cast[FloatObject](newobj.O).obFval = PyFloat_AS_DOUBLE(tmp)
	return newobj
}

// float_vectorcall is float's tp_vectorcall.
func float_vectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	if !_PyArg_NoKwnames(ts, "float", kwnames) {
		return NULL
	}

	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	if !_PyArg_CheckPositional(ts, "float", nargs, 0, 1) {
		return NULL
	}

	var x Value
	if nargs >= 1 {
		x = args[0]
	}
	return float_new_impl(ts, asType(typ), x)
}

// float_from_number is float.from_number(number, /), a class method:
// Convert real number to a floating-point number.
func float_from_number(ts *ThreadState, typ, number Value) Value {
	return float_from_number_impl(ts, asType(typ), number)
}

func float_from_number_impl(ts *ThreadState, typ *TypeObject, number Value) Value {
	if PyFloat_CheckExact(number) && typ == &PyFloat_Type {
		return number
	}
	x := PyFloat_AsDouble(ts, number)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	result := PyFloat_FromDouble(x)
	if typ != &PyFloat_Type && !result.IsNULL() {
		result = PyObject_CallOneArg(ts, typeValue(typ), result)
	}
	return result
}

// float___getnewargs__ is float.__getnewargs__().
func float___getnewargs__(ts *ThreadState, self Value) Value {
	return PyTuple_Pack(PyFloat_FromDouble(PyFloat_AS_DOUBLE(self)))
}

// this is for the benefit of the pack/unpack routines below
type float_format_type int

const (
	unknown_format float_format_type = iota
	ieee_big_endian_format
	ieee_little_endian_format
)

// float_format and double_format are _PyRuntime.float_state's.
var float_format, double_format float_format_type

// float___getformat__ is float.__getformat__(typestr, /), a class method:
// You probably don't want to use this function. It exists mainly to be
// used in Python's test suite.
func float___getformat__(ts *ThreadState, typ, arg Value) Value {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "__getformat__", "argument", "str", arg)
		return NULL
	}
	typestr, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
	if !ok {
		return NULL
	}
	if len(cString(typestr)) != len(typestr) {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL
	}
	return float___getformat___impl(ts, asType(typ), typestr)
}

func float___getformat___impl(ts *ThreadState, typ *TypeObject, typestr string) Value {
	var r float_format_type

	if typestr == "double" {
		r = double_format
	} else if typestr == "float" {
		r = float_format
	} else {
		PyErr_SetString(ts, PyExc_ValueError,
			"__getformat__() argument 1 must be "+
				"'double' or 'float'")
		return NULL
	}

	switch r {
	case unknown_format:
		return PyUnicode_FromString("unknown")
	case ieee_little_endian_format:
		return PyUnicode_FromString("IEEE, little-endian")
	case ieee_big_endian_format:
		return PyUnicode_FromString("IEEE, big-endian")
	default:
		PyErr_SetString(ts, PyExc_RuntimeError,
			"insane float_format or double_format")
		return NULL
	}
}

// float_getreal is float.real.
func float_getreal(ts *ThreadState, v Value, closure any) Value {
	return float_float(ts, v)
}

// float_getimag is float.imag.
func float_getimag(ts *ThreadState, v Value, closure any) Value {
	return PyFloat_FromDouble(0.0)
}

// _init_global_state determines whether this machine uses IEEE
// floating-point formats by peering at the bits of some carefully chosen
// values.
func _init_global_state() {
	var detected_double_format, detected_float_format float_format_type

	{
		x := 9006104071832581.0
		b := *(*[8]byte)(unsafe.Pointer(&x))
		if b == [8]byte{0x43, 0x3f, 0xff, 0x01, 0x02, 0x03, 0x04, 0x05} {
			detected_double_format = ieee_big_endian_format
		} else if b == [8]byte{0x05, 0x04, 0x03, 0x02, 0x01, 0xff, 0x3f, 0x43} {
			detected_double_format = ieee_little_endian_format
		} else {
			detected_double_format = unknown_format
		}
	}

	{
		y := float32(16711938.0)
		b := *(*[4]byte)(unsafe.Pointer(&y))
		if b == [4]byte{0x4b, 0x7f, 0x01, 0x02} {
			detected_float_format = ieee_big_endian_format
		} else if b == [4]byte{0x02, 0x01, 0x7f, 0x4b} {
			detected_float_format = ieee_little_endian_format
		} else {
			detected_float_format = unknown_format
		}
	}

	double_format = detected_double_format
	float_format = detected_float_format
}

// PyFloat_Pack2 packs x as an IEEE 754 binary16 into data[0:2], little
// endian when le is nonzero. To match the NPY_HALF_ROUND_TIES_TO_EVEN
// behavior in numpy's halffloat.c, we use:
//
//	bits = (unsigned short)f;    Note the truncation
//	if ((f - bits > 0.5) || (f - bits == 0.5 && bits % 2)) {
//	    bits++;
//	}
func PyFloat_Pack2(ts *ThreadState, x float64, data []byte, le int) int {
	var sign uint16
	var e int
	var f float64
	var bits uint16

	if x == 0.0 {
		if math.Copysign(1.0, x) == -1.0 {
			sign = 1
		}
		e = 0
		bits = 0
	} else if math.IsInf(x, 0) {
		if x < 0.0 {
			sign = 1
		}
		e = 0x1f
		bits = 0
	} else if math.IsNaN(x) {
		if math.Copysign(1.0, x) == -1.0 {
			sign = 1
		}
		e = 0x1f

		v := math.Float64bits(x)
		v &= 0xffc0000000000
		bits = uint16(v >> 42) // NaN's type & payload
		// set qNaN if no payload
		if bits == 0 {
			bits |= 1 << 9
		}
	} else {
		if x < 0.0 {
			sign = 1
			x = -x
		}

		f, e = math.Frexp(x)
		if f < 0.5 || f >= 1.0 {
			PyErr_SetString(ts, PyExc_SystemError,
				"frexp() result out of range")
			return -1
		}

		// Normalize f to be in the range [1.0, 2.0)
		f *= 2.0
		e--

		if e >= 16 {
			goto Overflow
		} else if e < -25 {
			// |x| < 2**-25. Underflow to zero.
			f = 0.0
			e = 0
		} else if e < -14 {
			// |x| < 2**-14. Gradual underflow
			f = math.Ldexp(f, 14+e)
			e = 0
		} else /* if (!(e == 0 && f == 0.0)) */ {
			e += 15
			f -= 1.0 // Get rid of leading 1
		}

		f *= 1024.0 // 2**10
		// Round to even
		bits = uint16(f) // Note the truncation
		if (f-float64(bits) > 0.5) || ((f-float64(bits) == 0.5) && (bits%2 == 1)) {
			bits++
			if bits == 1024 {
				// The carry propagated out of a string of 10 1 bits.
				bits = 0
				e++
				if e == 31 {
					goto Overflow
				}
			}
		}
	}

	bits |= uint16(e<<10) | (sign << 15)

	// Write out result.
	if le != 0 {
		data[1] = byte(bits >> 8)
		data[0] = byte(bits)
	} else {
		data[0] = byte(bits >> 8)
		data[1] = byte(bits)
	}
	return 0

Overflow:
	PyErr_SetString(ts, PyExc_OverflowError,
		"float too large to pack with e format")
	return -1
}

// PyFloat_Pack4 packs x as an IEEE 754 binary32 into data[0:4], little
// endian when le is nonzero.
func PyFloat_Pack4(ts *ThreadState, x float64, data []byte, le int) int {
	y := float32(x)

	if math.IsInf(float64(y), 0) && !math.IsInf(x, 0) {
		PyErr_SetString(ts, PyExc_OverflowError,
			"float too large to pack with f format")
		return -1
	}

	u32 := math.Float32bits(y)
	// correct y if x was a sNaN, transformed to qNaN by conversion
	if math.IsNaN(x) {
		v := math.Float64bits(x)
		// orochi: the bits of (float)x as C computes it (the sign, the
		// quiet bit and the top of the payload), made explicitly since
		// Go's conversion of a NaN is the hardware's.
		u32 = uint32(v>>63)<<31 | 0x7fc00000 | uint32((v&0x7ffffffffffff)>>29)
		if (v & (1 << 51)) == 0 {
			// if have payload, make sNaN
			if u32&0x3fffff != 0 {
				u32 &^= 1 << 22
			}
		}
	}

	if le != 0 {
		data[0], data[1], data[2], data[3] = byte(u32), byte(u32>>8), byte(u32>>16), byte(u32>>24)
	} else {
		data[0], data[1], data[2], data[3] = byte(u32>>24), byte(u32>>16), byte(u32>>8), byte(u32)
	}
	return 0
}

// PyFloat_Pack8 packs x as an IEEE 754 binary64 into data[0:8], little
// endian when le is nonzero.
func PyFloat_Pack8(ts *ThreadState, x float64, data []byte, le int) int {
	u64 := math.Float64bits(x)
	for i := 0; i < 8; i++ {
		b := byte(u64 >> (8 * i))
		if le != 0 {
			data[i] = b
		} else {
			data[7-i] = b
		}
	}
	return 0
}

// PyFloat_Unpack2 unpacks the IEEE 754 binary16 in data[0:2], little
// endian when le is nonzero.
func PyFloat_Unpack2(data []byte, le int) float64 {
	var p0, p1 byte
	if le != 0 {
		p0, p1 = data[1], data[0]
	} else {
		p0, p1 = data[0], data[1]
	}

	// First byte
	sign := (p0 >> 7) & 1
	e := int(p0&0x7C) >> 2
	f := uint(p0&0x03) << 8

	// Second byte
	f |= uint(p1)

	if e == 0x1f {
		if f == 0 {
			// Infinity
			if sign != 0 {
				return math.Inf(-1)
			}
			return math.Inf(1)
		}
		// NaN
		v := uint64(0x7ff0000000000000)
		if sign != 0 {
			v = 0xfff0000000000000
		}

		v += uint64(f) << 42 // add NaN's type & payload
		return math.Float64frombits(v)
	}

	x := float64(f) / 1024.0

	if e == 0 {
		e = -14
	} else {
		x += 1.0
		e -= 15
	}
	x = math.Ldexp(x, e)

	if sign != 0 {
		x = -x
	}

	return x
}

// PyFloat_Unpack4 unpacks the IEEE 754 binary32 in data[0:4], little
// endian when le is nonzero.
func PyFloat_Unpack4(data []byte, le int) float64 {
	var v uint32
	if le != 0 {
		v = uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16 | uint32(data[3])<<24
	} else {
		v = uint32(data[3]) | uint32(data[2])<<8 | uint32(data[1])<<16 | uint32(data[0])<<24
	}
	x := math.Float32frombits(v)

	// return sNaN double if x was sNaN float
	if x != x {
		// orochi: the bits of (double)x as C computes them, made
		// explicitly since Go's conversion of a NaN is the hardware's.
		u64 := uint64(v>>31)<<63 | 0x7ff8000000000000 | uint64(v&0x3fffff)<<29
		if (v & (1 << 22)) == 0 {
			u64 &^= 1 << 51 // make sNaN
		}
		return math.Float64frombits(u64)
	}

	return float64(x)
}

// PyFloat_Unpack8 unpacks the IEEE 754 binary64 in data[0:8], little
// endian when le is nonzero.
func PyFloat_Unpack8(data []byte, le int) float64 {
	var u64 uint64
	for i := 0; i < 8; i++ {
		if le != 0 {
			u64 |= uint64(data[i]) << (8 * i)
		} else {
			u64 |= uint64(data[7-i]) << (8 * i)
		}
	}
	return math.Float64frombits(u64)
}

var float_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbAdd:         float_add,
		NbSubtract:    float_sub,
		NbMultiply:    float_mul,
		NbRemainder:   float_rem,
		NbDivmod:      float_divmod,
		NbPower:       float_pow,
		NbNegative:    float_neg,
		NbPositive:    float_float,
		NbAbsolute:    float_abs,
		NbBool:        float_bool,
		NbInt:         float___trunc__,
		NbFloat:       float_float,
		NbFloorDivide: float_floor_div,
		NbTrueDivide:  float_div,
	},
}

func init() {
	_init_global_state()

	PyFloat_Type = TypeObject{
		TpName:      "float",
		TpBasicsize: 24, // sizeof(PyFloatObject)
		TpRepr:      float_repr,
		TypeSlots:   &float_slots,
		TpHash:      float_hash,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			_Py_TPFLAGS_MATCH_SELF,
		TpDoc:         float_new__doc__,
		TpRichcompare: float_richcompare,
		TpMethods: []PyMethodDef{
			{MlName: "from_number", MlMeth: methO(float_from_number), MlFlags: METH_O | METH_CLASS,
				MlDoc: "from_number($type, number, /)\n--\n\nConvert real number to a floating-point number."},
			{MlName: "conjugate", MlMeth: methNoargs(float_conjugate), MlFlags: METH_NOARGS,
				MlDoc: "conjugate($self, /)\n--\n\nReturn self, the complex conjugate of any float."},
			{MlName: "__trunc__", MlMeth: methNoargs(float___trunc__), MlFlags: METH_NOARGS,
				MlDoc: "__trunc__($self, /)\n--\n\nReturn the Integral closest to x between 0 and x."},
			{MlName: "__floor__", MlMeth: methNoargs(float___floor__), MlFlags: METH_NOARGS,
				MlDoc: "__floor__($self, /)\n--\n\nReturn the floor as an Integral."},
			{MlName: "__ceil__", MlMeth: methNoargs(float___ceil__), MlFlags: METH_NOARGS,
				MlDoc: "__ceil__($self, /)\n--\n\nReturn the ceiling as an Integral."},
			{MlName: "__round__", MlMeth: methFastcall(float___round__), MlFlags: METH_FASTCALL,
				MlDoc: "__round__($self, ndigits=None, /)\n--\n\n" +
					"Return the Integral closest to x, rounding half toward even.\n\n" +
					"When an argument is passed, work like built-in round(x, ndigits)."},
			{MlName: "as_integer_ratio", MlMeth: methNoargs(float_as_integer_ratio), MlFlags: METH_NOARGS,
				MlDoc: "as_integer_ratio($self, /)\n--\n\n" +
					"Return a pair of integers, whose ratio is exactly equal to the original float.\n\n" +
					"The ratio is in lowest terms and has a positive denominator.  Raise\n" +
					"OverflowError on infinities and a ValueError on NaNs.\n\n" +
					">>> (10.0).as_integer_ratio()\n(10, 1)\n" +
					">>> (0.0).as_integer_ratio()\n(0, 1)\n" +
					">>> (-.25).as_integer_ratio()\n(-1, 4)"},
			{MlName: "fromhex", MlMeth: methO(float_fromhex), MlFlags: METH_O | METH_CLASS,
				MlDoc: "fromhex($type, string, /)\n--\n\n" +
					"Create a floating-point number from a hexadecimal string.\n\n" +
					">>> float.fromhex('0x1.ffffp10')\n2047.984375\n" +
					">>> float.fromhex('-0x1p-1074')\n-5e-324"},
			{MlName: "hex", MlMeth: methNoargs(float_hex), MlFlags: METH_NOARGS,
				MlDoc: "hex($self, /)\n--\n\n" +
					"Return a hexadecimal representation of a floating-point number.\n\n" +
					">>> (-0.1).hex()\n'-0x1.999999999999ap-4'\n" +
					">>> 3.14159.hex()\n'0x1.921f9f01b866ep+1'"},
			{MlName: "is_integer", MlMeth: methNoargs(float_is_integer), MlFlags: METH_NOARGS,
				MlDoc: "is_integer($self, /)\n--\n\nReturn True if the float is an integer."},
			{MlName: "__getnewargs__", MlMeth: methNoargs(float___getnewargs__), MlFlags: METH_NOARGS,
				MlDoc: "__getnewargs__($self, /)\n--\n\n"},
			{MlName: "__getformat__", MlMeth: methO(float___getformat__), MlFlags: METH_O | METH_CLASS,
				MlDoc: "__getformat__($type, typestr, /)\n--\n\n" +
					"You probably don't want to use this function.\n\n" +
					"  typestr\n    Must be 'double' or 'float'.\n\n" +
					"It exists mainly to be used in Python's test suite.\n\n" +
					"This function returns whichever of 'IEEE, big-endian' or 'IEEE,\n" +
					"little-endian' best describes the format of floating-point numbers\n" +
					"used by the C type named by typestr."},
			FLOAT___FORMAT___METHODDEF,
		},
		TpGetset: []PyGetSetDef{
			{Name: "real", Get: float_getreal, Doc: "the real part of a complex number"},
			{Name: "imag", Get: float_getimag, Doc: "the imaginary part of a complex number"},
		},
		TpNew:        float_new,
		TpVectorcall: float_vectorcall,
		layout:       layoutOf[FloatObject](0),
	}
	floatObject.ObType = &PyFloat_Type
	registerStaticType(&PyFloat_Type)
}
