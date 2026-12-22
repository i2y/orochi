//go:build testcapi

// Translates Modules/_testlimitedcapi/long.c and testcapi_long.h of
// CPython 3.15.3.
//
// orochi:
//   - pylong_asvoidptr is left out: it takes the number that it reads for
//     the address of an object and returns that object. Go has no way to
//     make a pointer that the garbage collector knows of a number;
//   - PyLong_FromVoidPtr is builtin_id_of, the function of id(): an int or
//     a float that a value holds has no address;
//   - long and long long are the same type. PyLong_AsLongAndOverflow of
//     longobject.go takes an int only, and returns the overflow, so
//     testlimitedcapi_PyLong_AsLongAndOverflow does C's first steps.

package vm

import "math"

func init() {
	testlimitedcapi_module.add(testlimitedcapi_long_methods, nil)
}

/* Tests of PyLong_{As, From}{Unsigned,}Long(), and
   PyLong_{As, From}{Unsigned,}LongLong().

   Note that the meat of the test is contained in testcapi_long.h.
   This is revolting, but delicate code duplication is worse:  "almost
   exactly the same" code is needed to test long long, but the ubiquitous
   dependence on type names makes it impossible to use a parameterized
   function.  A giant macro would be even worse than this.  A C++ template
   would be perfect.

   The "report an error" functions are deliberately not part of the #include
   file:  if the test fails, you can set a breakpoint in the appropriate
   error function directly, and crawl back from there in the debugger.
*/

// testlimitedcapi_PyLong_AsLongAndOverflow is PyLong_AsLongAndOverflow of
// Objects/longobject.c.
func testlimitedcapi_PyLong_AsLongAndOverflow(ts *ThreadState, vv Value) (int64, int) {
	if vv.IsNULL() {
		PyErr_BadInternalCall(ts)
		return -1, 0
	}
	if !PyLong_Check(vv) {
		vv = _PyNumber_Index(ts, vv)
		if vv.IsNULL() {
			return -1, 0
		}
	}
	return PyLong_AsLongAndOverflow(vv)
}

// testlimitedcapi_test_long_api_inner is TESTNAME of testcapi_long.h, the
// poor man's template that long.c includes twice, for long and for long
// long. Its parameters are the macros of the C file:
//
//	F_S_TO_PY    convert signed to pylong; TYPENAME -> PyObject*
//	F_PY_TO_S    convert pylong to signed; PyObject* -> TYPENAME
//	F_U_TO_PY    convert unsigned to pylong; unsigned TYPENAME -> PyObject*
//	F_PY_TO_U    convert pylong to unsigned; PyObject* -> unsigned TYPENAME
func testlimitedcapi_test_long_api_inner(ts *ThreadState, error func(ts *ThreadState, msg string) Value,
	F_S_TO_PY func(int64) Value, F_PY_TO_S func(*ThreadState, Value) int64,
	F_U_TO_PY func(uint64) Value, F_PY_TO_U func(*ThreadState, Value) uint64) Value {
	const NBITS = 64
	var base uint64
	var pyresult Value

	/* Note:  This test lets PyObjects leak if an error is raised.  Since
	   an error should never be raised, leaks are impossible <wink>. */

	/* Test native -> PyLong -> native roundtrip identity.
	 * Generate all powers of 2, and test them and their negations,
	 * plus the numbers +-1 off from them.
	 */
	base = 1
	for i := 0; i < NBITS+1; i, base = i+1, base<<1 { /* on last, base overflows to 0 */
		for j := 0; j < 6; j++ {
			var in, out int64
			var uin, uout uint64

			/* For 0, 1, 2 use base; for 3, 4, 5 use -base */
			uin = base
			if j >= 3 {
				uin = 0 - base
			}

			/* For 0 & 3, subtract 1.
			 * For 1 & 4, leave alone.
			 * For 2 & 5, add 1.
			 */
			uin += uint64(int64(j%3 - 1))

			pyresult = F_U_TO_PY(uin)
			if pyresult.IsNULL() {
				return error(ts, "unsigned unexpected null result")
			}

			uout = F_PY_TO_U(ts, pyresult)
			if uout == math.MaxUint64 && PyErr_Occurred(ts) != nil {
				return error(ts, "unsigned unexpected -1 result")
			}
			if uout != uin {
				return error(ts, "unsigned output != input")
			}

			in = int64(uin)
			pyresult = F_S_TO_PY(in)
			if pyresult.IsNULL() {
				return error(ts, "signed unexpected null result")
			}

			out = F_PY_TO_S(ts, pyresult)
			if out == -1 && PyErr_Occurred(ts) != nil {
				return error(ts, "signed unexpected -1 result")
			}
			if out != in {
				return error(ts, "signed output != input")
			}
		}
	}

	/* Overflow tests.  The loop above ensured that all limit cases that
	 * should not overflow don't overflow, so all we need to do here is
	 * provoke one-over-the-limit cases (not exhaustive, but sharp).
	 */
	{
		var one, x, y Value
		var out int64
		var uout uint64

		one = PyLong_FromLong(1)
		if one.IsNULL() {
			return error(ts, "unexpected NULL from PyLong_FromLong")
		}

		/* Unsigned complains about -1? */
		x = PyNumber_Negative(ts, one)
		if x.IsNULL() {
			return error(ts, "unexpected NULL from PyNumber_Negative")
		}

		uout = F_PY_TO_U(ts, x)
		if uout != math.MaxUint64 || PyErr_Occurred(ts) == nil {
			return error(ts, "PyLong_AsUnsignedXXX(-1) didn't complain")
		}
		if !PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return error(ts, "PyLong_AsUnsignedXXX(-1) raised something other than OverflowError")
		}
		PyErr_Clear(ts)

		/* Unsigned complains about 2**NBITS? */
		y = PyLong_FromLong(NBITS)
		if y.IsNULL() {
			return error(ts, "unexpected NULL from PyLong_FromLong")
		}

		x = PyNumber_Lshift(ts, one, y) /* 1L << NBITS, == 2**NBITS */
		if x.IsNULL() {
			return error(ts, "unexpected NULL from PyNumber_Lshift")
		}

		uout = F_PY_TO_U(ts, x)
		if uout != math.MaxUint64 || PyErr_Occurred(ts) == nil {
			return error(ts, "PyLong_AsUnsignedXXX(2**NBITS) didn't complain")
		}
		if !PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return error(ts, "PyLong_AsUnsignedXXX(2**NBITS) raised something other than OverflowError")
		}
		PyErr_Clear(ts)

		/* Signed complains about 2**(NBITS-1)?
		   x still has 2**NBITS. */
		y = PyNumber_Rshift(ts, x, one) /* 2**(NBITS-1) */
		if y.IsNULL() {
			return error(ts, "unexpected NULL from PyNumber_Rshift")
		}

		out = F_PY_TO_S(ts, y)
		if out != -1 || PyErr_Occurred(ts) == nil {
			return error(ts, "PyLong_AsXXX(2**(NBITS-1)) didn't complain")
		}
		if !PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return error(ts, "PyLong_AsXXX(2**(NBITS-1)) raised something other than OverflowError")
		}
		PyErr_Clear(ts)

		/* Signed complains about -2**(NBITS-1)-1?
		   y still has 2**(NBITS-1). */
		x = PyNumber_Negative(ts, y) /* -(2**(NBITS-1)) */
		if x.IsNULL() {
			return error(ts, "unexpected NULL from PyNumber_Negative")
		}

		y = PyNumber_Subtract(ts, x, one) /* -(2**(NBITS-1))-1 */
		if y.IsNULL() {
			return error(ts, "unexpected NULL from PyNumber_Subtract")
		}

		out = F_PY_TO_S(ts, y)
		if out != -1 || PyErr_Occurred(ts) == nil {
			return error(ts, "PyLong_AsXXX(-2**(NBITS-1)-1) didn't complain")
		}
		if !PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return error(ts, "PyLong_AsXXX(-2**(NBITS-1)-1) raised something other than OverflowError")
		}
		PyErr_Clear(ts)

	}

	/* Test F_PY_TO_{S,U} on non-pylong input. This should raise a TypeError. */
	{
		var out int64
		var uout uint64

		out = F_PY_TO_S(ts, Py_None)
		if out != -1 || PyErr_Occurred(ts) == nil {
			return error(ts, "PyLong_AsXXX(None) didn't complain")
		}
		if !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			return error(ts, "PyLong_AsXXX(None) raised something other than TypeError")
		}
		PyErr_Clear(ts)

		uout = F_PY_TO_U(ts, Py_None)
		if uout != math.MaxUint64 || PyErr_Occurred(ts) == nil {
			return error(ts, "PyLong_AsXXX(None) didn't complain")
		}
		if !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			return error(ts, "PyLong_AsXXX(None) raised something other than TypeError")
		}
		PyErr_Clear(ts)

	}

	return Py_None
}

func testlimitedcapi_raise_test_long_error(ts *ThreadState, msg string) Value {
	return testlimitedcapi_raiseTestError(ts, "test_long_api", msg)
}

// Test PyLong_FromLong()/PyLong_AsLong()
// and PyLong_FromUnsignedLong()/PyLong_AsUnsignedLong().

func testlimitedcapi_test_long_api(ts *ThreadState, module Value) Value {
	return testlimitedcapi_test_long_api_inner(ts, testlimitedcapi_raise_test_long_error,
		PyLong_FromLong, PyLong_AsLong, PyLong_FromUnsignedLong, PyLong_AsUnsignedLong)
}

// Test PyLong_FromLongLong()/PyLong_AsLongLong()
// and PyLong_FromUnsignedLongLong()/PyLong_AsUnsignedLongLong().

func testlimitedcapi_raise_test_longlong_error(ts *ThreadState, msg string) Value {
	return testlimitedcapi_raiseTestError(ts, "test_longlong_api", msg)
}

func testlimitedcapi_test_longlong_api(ts *ThreadState, module Value) Value {
	return testlimitedcapi_test_long_api_inner(ts, testlimitedcapi_raise_test_longlong_error,
		PyLong_FromLongLong, PyLong_AsLongLong, PyLong_FromUnsignedLongLong, PyLong_AsUnsignedLongLong)
}

func testlimitedcapi_test_long_and_overflow(ts *ThreadState, module Value) Value {
	var num, one, temp Value
	var value int64
	var overflow int

	/* Test that overflow is set properly for a large value. */
	/* num is a number larger than LONG_MAX even on 64-bit platforms */
	num, _ = PyLong_FromString(ts, "FFFFFFFFFFFFFFFFFFFFFFFF", 16)
	if num.IsNULL() {
		return NULL
	}
	overflow = 1234
	value, overflow = testlimitedcapi_PyLong_AsLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != -1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "return value was not set to -1")
	}
	if overflow != 1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "overflow was not set to 1")
	}

	/* Same again, with num = LONG_MAX + 1 */
	num = PyLong_FromLong(math.MaxInt64)
	if num.IsNULL() {
		return NULL
	}
	one = PyLong_FromLong(1)
	if one.IsNULL() {
		return NULL
	}
	temp = PyNumber_Add(ts, num, one)
	num = temp
	if num.IsNULL() {
		return NULL
	}
	overflow = 0
	value, overflow = testlimitedcapi_PyLong_AsLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != -1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "return value was not set to -1")
	}
	if overflow != 1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "overflow was not set to 1")
	}

	/* Test that overflow is set properly for a large negative value. */
	/* num is a number smaller than LONG_MIN even on 64-bit platforms */
	num, _ = PyLong_FromString(ts, "-FFFFFFFFFFFFFFFFFFFFFFFF", 16)
	if num.IsNULL() {
		return NULL
	}
	overflow = 1234
	value, overflow = testlimitedcapi_PyLong_AsLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != -1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "return value was not set to -1")
	}
	if overflow != -1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "overflow was not set to -1")
	}

	/* Same again, with num = LONG_MIN - 1 */
	num = PyLong_FromLong(math.MinInt64)
	if num.IsNULL() {
		return NULL
	}
	one = PyLong_FromLong(1)
	if one.IsNULL() {
		return NULL
	}
	temp = PyNumber_Subtract(ts, num, one)
	num = temp
	if num.IsNULL() {
		return NULL
	}
	overflow = 0
	value, overflow = testlimitedcapi_PyLong_AsLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != -1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "return value was not set to -1")
	}
	if overflow != -1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "overflow was not set to -1")
	}

	/* Test that overflow is cleared properly for small values. */
	num, _ = PyLong_FromString(ts, "FF", 16)
	if num.IsNULL() {
		return NULL
	}
	overflow = 1234
	value, overflow = testlimitedcapi_PyLong_AsLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != 0xFF {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "expected return value 0xFF")
	}
	if overflow != 0 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "overflow was not cleared")
	}

	num, _ = PyLong_FromString(ts, "-FF", 16)
	if num.IsNULL() {
		return NULL
	}
	overflow = 0
	value, overflow = testlimitedcapi_PyLong_AsLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != -0xFF {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "expected return value 0xFF")
	}
	if overflow != 0 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "overflow was set incorrectly")
	}

	num = PyLong_FromLong(math.MaxInt64)
	if num.IsNULL() {
		return NULL
	}
	overflow = 1234
	value, overflow = testlimitedcapi_PyLong_AsLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != math.MaxInt64 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "expected return value LONG_MAX")
	}
	if overflow != 0 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "overflow was not cleared")
	}

	num = PyLong_FromLong(math.MinInt64)
	if num.IsNULL() {
		return NULL
	}
	overflow = 0
	value, overflow = testlimitedcapi_PyLong_AsLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != math.MinInt64 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "expected return value LONG_MIN")
	}
	if overflow != 0 {
		return testlimitedcapi_raiseTestError(ts, "test_long_and_overflow", "overflow was not cleared")
	}

	return Py_None
}

func testlimitedcapi_test_long_long_and_overflow(ts *ThreadState, module Value) Value {
	var num, one, temp Value
	var value int64
	var overflow int

	/* Test that overflow is set properly for a large value. */
	/* num is a number larger than LLONG_MAX on a typical machine. */
	num, _ = PyLong_FromString(ts, "FFFFFFFFFFFFFFFFFFFFFFFF", 16)
	if num.IsNULL() {
		return NULL
	}
	overflow = 1234
	value, overflow = PyLong_AsLongLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != -1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "return value was not set to -1")
	}
	if overflow != 1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "overflow was not set to 1")
	}

	/* Same again, with num = LLONG_MAX + 1 */
	num = PyLong_FromLongLong(math.MaxInt64)
	if num.IsNULL() {
		return NULL
	}
	one = PyLong_FromLong(1)
	if one.IsNULL() {
		return NULL
	}
	temp = PyNumber_Add(ts, num, one)
	num = temp
	if num.IsNULL() {
		return NULL
	}
	overflow = 0
	value, overflow = PyLong_AsLongLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != -1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "return value was not set to -1")
	}
	if overflow != 1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "overflow was not set to 1")
	}

	/* Test that overflow is set properly for a large negative value. */
	/* num is a number smaller than LLONG_MIN on a typical platform */
	num, _ = PyLong_FromString(ts, "-FFFFFFFFFFFFFFFFFFFFFFFF", 16)
	if num.IsNULL() {
		return NULL
	}
	overflow = 1234
	value, overflow = PyLong_AsLongLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != -1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "return value was not set to -1")
	}
	if overflow != -1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "overflow was not set to -1")
	}

	/* Same again, with num = LLONG_MIN - 1 */
	num = PyLong_FromLongLong(math.MinInt64)
	if num.IsNULL() {
		return NULL
	}
	one = PyLong_FromLong(1)
	if one.IsNULL() {
		return NULL
	}
	temp = PyNumber_Subtract(ts, num, one)
	num = temp
	if num.IsNULL() {
		return NULL
	}
	overflow = 0
	value, overflow = PyLong_AsLongLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != -1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "return value was not set to -1")
	}
	if overflow != -1 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "overflow was not set to -1")
	}

	/* Test that overflow is cleared properly for small values. */
	num, _ = PyLong_FromString(ts, "FF", 16)
	if num.IsNULL() {
		return NULL
	}
	overflow = 1234
	value, overflow = PyLong_AsLongLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != 0xFF {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "expected return value 0xFF")
	}
	if overflow != 0 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "overflow was not cleared")
	}

	num, _ = PyLong_FromString(ts, "-FF", 16)
	if num.IsNULL() {
		return NULL
	}
	overflow = 0
	value, overflow = PyLong_AsLongLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != -0xFF {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "expected return value 0xFF")
	}
	if overflow != 0 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "overflow was set incorrectly")
	}

	num = PyLong_FromLongLong(math.MaxInt64)
	if num.IsNULL() {
		return NULL
	}
	overflow = 1234
	value, overflow = PyLong_AsLongLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != math.MaxInt64 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "expected return value LLONG_MAX")
	}
	if overflow != 0 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "overflow was not cleared")
	}

	num = PyLong_FromLongLong(math.MinInt64)
	if num.IsNULL() {
		return NULL
	}
	overflow = 0
	value, overflow = PyLong_AsLongLongAndOverflow(ts, num)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if value != math.MinInt64 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "expected return value LLONG_MIN")
	}
	if overflow != 0 {
		return testlimitedcapi_raiseTestError(ts, "test_long_long_and_overflow", "overflow was not cleared")
	}

	return Py_None
}

func testlimitedcapi_test_long_as_size_t(ts *ThreadState, module Value) Value {
	var out_u uint
	var out_s int

	out_u = PyLong_AsSize_t(ts, Py_None)
	if out_u != math.MaxUint64 || PyErr_Occurred(ts) == nil {
		return testlimitedcapi_raiseTestError(ts, "test_long_as_size_t", "PyLong_AsSize_t(None) didn't complain")
	}
	if !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
		return testlimitedcapi_raiseTestError(ts, "test_long_as_size_t", "PyLong_AsSize_t(None) raised something other than TypeError")
	}
	PyErr_Clear(ts)

	out_s = PyLong_AsSsize_t(ts, Py_None)
	if out_s != -1 || PyErr_Occurred(ts) == nil {
		return testlimitedcapi_raiseTestError(ts, "test_long_as_size_t", "PyLong_AsSsize_t(None) didn't complain")
	}
	if !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
		return testlimitedcapi_raiseTestError(ts, "test_long_as_size_t", "PyLong_AsSsize_t(None) raised something other than TypeError")
	}
	PyErr_Clear(ts)

	/* Py_INCREF(Py_None) omitted - we already have a reference to it. */
	return Py_None
}

func testlimitedcapi_test_long_as_unsigned_long_long_mask(ts *ThreadState, module Value) Value {
	res := PyLong_AsUnsignedLongLongMask(ts, NULL)

	if res != math.MaxUint64 || PyErr_Occurred(ts) == nil {
		return testlimitedcapi_raiseTestError(ts, "test_long_as_unsigned_long_long_mask", "PyLong_AsUnsignedLongLongMask(NULL) didn't complain")
	}
	if !PyErr_ExceptionMatches(ts, PyExc_SystemError) {
		return testlimitedcapi_raiseTestError(ts, "test_long_as_unsigned_long_long_mask", "PyLong_AsUnsignedLongLongMask(NULL) raised something other than SystemError")
	}
	PyErr_Clear(ts)
	return Py_None
}

func testlimitedcapi_test_long_as_double(ts *ThreadState, module Value) Value {
	var out float64

	out = PyLong_AsDouble(ts, Py_None)
	if out != -1.0 || PyErr_Occurred(ts) == nil {
		return testlimitedcapi_raiseTestError(ts, "test_long_as_double", "PyLong_AsDouble(None) didn't complain")
	}
	if !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
		return testlimitedcapi_raiseTestError(ts, "test_long_as_double", "PyLong_AsDouble(None) raised something other than TypeError")
	}
	PyErr_Clear(ts)

	/* Py_INCREF(Py_None) omitted - we already have a reference to it. */
	return Py_None
}

func testlimitedcapi_pylong_check(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyLong_Check(obj))))
}

func testlimitedcapi_pylong_checkexact(ts *ThreadState, module Value, obj Value) Value {
	testcapi_NULLABLE(&obj)
	return PyLong_FromLong(int64(b2i(PyLong_CheckExact(obj))))
}

func testlimitedcapi_pylong_fromdouble(ts *ThreadState, module Value, arg Value) Value {
	var value float64
	if !PyArg_Parse(ts, arg, "d", &value) {
		return NULL
	}
	return PyLong_FromDouble(ts, value)
}

func testlimitedcapi_pylong_fromstring(ts *ThreadState, module Value, args *TupleObject) Value {
	var str cstring
	var len int
	var base int
	if !PyArg_ParseTuple(ts, args, "z#i", &str, &len, &base) {
		return NULL
	}

	result, end := PyLong_FromString(ts, testcapi_cstr(str), base)
	if result.IsNULL() {
		// XXX 'end' is not always set.
		return NULL
	}
	return PyTuple_Pack(result, PyLong_FromSsize_t(end)) // end - str
}

func testlimitedcapi_pylong_fromvoidptr(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	if arg.IsNULL() {
		return PyLong_FromUnsignedLong(0)
	}
	return builtin_id_of(arg)
}

func testlimitedcapi_PyLong_AsInt(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	testcapi_assert(PyErr_Occurred(ts) == nil)
	value := PyLong_AsInt(ts, arg)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(value))
}

func testlimitedcapi_pylong_aslong(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value := PyLong_AsLong(ts, arg)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(value)
}

func testlimitedcapi_pylong_aslongandoverflow(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value, overflow := testlimitedcapi_PyLong_AsLongAndOverflow(ts, arg)
	if value == -1 && PyErr_Occurred(ts) != nil {
		testcapi_assert(overflow == 0)
		return NULL
	}
	return PyTuple_Pack(PyLong_FromLong(value), PyLong_FromLong(int64(overflow)))
}

func testlimitedcapi_pylong_asunsignedlong(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value := PyLong_AsUnsignedLong(ts, arg)
	if value == math.MaxUint64 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromUnsignedLong(value)
}

func testlimitedcapi_pylong_asunsignedlongmask(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value := PyLong_AsUnsignedLongMask(ts, arg)
	if value == math.MaxUint64 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromUnsignedLong(value)
}

func testlimitedcapi_pylong_aslonglong(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value := PyLong_AsLongLong(ts, arg)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLongLong(value)
}

func testlimitedcapi_pylong_aslonglongandoverflow(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value, overflow := PyLong_AsLongLongAndOverflow(ts, arg)
	if value == -1 && PyErr_Occurred(ts) != nil {
		testcapi_assert(overflow == 0)
		return NULL
	}
	return PyTuple_Pack(PyLong_FromLongLong(value), PyLong_FromLong(int64(overflow)))
}

func testlimitedcapi_pylong_asunsignedlonglong(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value := PyLong_AsUnsignedLongLong(ts, arg)
	if value == math.MaxUint64 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromUnsignedLongLong(value)
}

func testlimitedcapi_pylong_asunsignedlonglongmask(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value := PyLong_AsUnsignedLongLongMask(ts, arg)
	if value == math.MaxUint64 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromUnsignedLongLong(value)
}

func testlimitedcapi_pylong_as_ssize_t(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value := PyLong_AsSsize_t(ts, arg)
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromSsize_t(value)
}

func testlimitedcapi_pylong_as_size_t(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value := PyLong_AsSize_t(ts, arg)
	if value == math.MaxUint64 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromSize_t(value)
}

func testlimitedcapi_pylong_asdouble(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value := PyLong_AsDouble(ts, arg)
	if value == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyFloat_FromDouble(value)
}

func testlimitedcapi_pylong_aspid(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	value := PyLong_AsInt(ts, arg) // PyLong_AsPid
	if value == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(value)) // PyLong_FromPid
}

func testlimitedcapi_pylong_asint32(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	var value int32 = testcapi_UNINITIALIZED_INT
	if PyLong_AsInt32(ts, arg, &value) < 0 {
		testcapi_assert(value == testcapi_UNINITIALIZED_INT)
		return NULL
	}
	return PyLong_FromInt32(value)
}

func testlimitedcapi_pylong_asuint32(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	var value uint32 = testcapi_UNINITIALIZED_INT
	if PyLong_AsUInt32(ts, arg, &value) < 0 {
		testcapi_assert(value == testcapi_UNINITIALIZED_INT)
		return NULL
	}
	return PyLong_FromUInt32(value)
}

func testlimitedcapi_pylong_asint64(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	var value int64 = testcapi_UNINITIALIZED_INT
	if PyLong_AsInt64(ts, arg, &value) < 0 {
		testcapi_assert(value == testcapi_UNINITIALIZED_INT)
		return NULL
	}
	return PyLong_FromInt64(value)
}

func testlimitedcapi_pylong_asuint64(ts *ThreadState, module Value, arg Value) Value {
	testcapi_NULLABLE(&arg)
	var value uint64 = testcapi_UNINITIALIZED_INT
	if PyLong_AsUInt64(ts, arg, &value) < 0 {
		testcapi_assert(value == testcapi_UNINITIALIZED_INT)
		return NULL
	}
	return PyLong_FromUInt64(value)
}

var testlimitedcapi_long_methods = []PyMethodDef{
	{MlName: "test_long_api", MlMeth: methNoargs(testlimitedcapi_test_long_api), MlFlags: METH_NOARGS, MlDoc: "test_long_api($module, /)\n" +
		"--\n" +
		"\n"},
	{MlName: "test_longlong_api", MlMeth: methNoargs(testlimitedcapi_test_longlong_api), MlFlags: METH_NOARGS, MlDoc: "test_longlong_api($module, /)\n" +
		"--\n" +
		"\n"},
	{MlName: "test_long_and_overflow", MlMeth: methNoargs(testlimitedcapi_test_long_and_overflow), MlFlags: METH_NOARGS, MlDoc: "test_long_and_overflow($module, /)\n" +
		"--\n" +
		"\n" +
		"Test the PyLong_AsLongAndOverflow API.\n" +
		"\n" +
		"General conversion to PY_LONG is tested by test_long_api_inner.\n" +
		"This test will concentrate on proper handling of overflow."},
	{MlName: "test_long_long_and_overflow", MlMeth: methNoargs(testlimitedcapi_test_long_long_and_overflow), MlFlags: METH_NOARGS, MlDoc: "test_long_long_and_overflow($module, /)\n" +
		"--\n" +
		"\n" +
		"Test the PyLong_AsLongLongAndOverflow API.\n" +
		"\n" +
		"General conversion to long long is tested by test_long_api_inner.\n" +
		"This test will concentrate on proper handling of overflow."},
	{MlName: "test_long_as_size_t", MlMeth: methNoargs(testlimitedcapi_test_long_as_size_t), MlFlags: METH_NOARGS, MlDoc: "test_long_as_size_t($module, /)\n" +
		"--\n" +
		"\n" +
		"Test the PyLong_As{Size,Ssize}_t API.\n" +
		"\n" +
		"At present this just tests that non-integer arguments are handled\n" +
		"correctly.  It should be extended to test overflow handling."},
	{MlName: "test_long_as_unsigned_long_long_mask", MlMeth: methNoargs(testlimitedcapi_test_long_as_unsigned_long_long_mask), MlFlags: METH_NOARGS, MlDoc: "test_long_as_unsigned_long_long_mask($module, /)\n" +
		"--\n" +
		"\n"},
	{MlName: "test_long_as_double", MlMeth: methNoargs(testlimitedcapi_test_long_as_double), MlFlags: METH_NOARGS, MlDoc: "test_long_as_double($module, /)\n" +
		"--\n" +
		"\n"},
	{MlName: "PyLong_AsInt", MlMeth: methO(testlimitedcapi_PyLong_AsInt), MlFlags: METH_O, MlDoc: "PyLong_AsInt($module, arg, /)\n" +
		"--\n" +
		"\n"},
	{MlName: "pylong_check", MlMeth: methO(testlimitedcapi_pylong_check), MlFlags: METH_O},
	{MlName: "pylong_checkexact", MlMeth: methO(testlimitedcapi_pylong_checkexact), MlFlags: METH_O},
	{MlName: "pylong_fromdouble", MlMeth: methO(testlimitedcapi_pylong_fromdouble), MlFlags: METH_O},
	{MlName: "pylong_fromstring", MlMeth: methVarargs(testlimitedcapi_pylong_fromstring), MlFlags: METH_VARARGS},
	{MlName: "pylong_fromvoidptr", MlMeth: methO(testlimitedcapi_pylong_fromvoidptr), MlFlags: METH_O},
	{MlName: "pylong_aslong", MlMeth: methO(testlimitedcapi_pylong_aslong), MlFlags: METH_O},
	{MlName: "pylong_aslongandoverflow", MlMeth: methO(testlimitedcapi_pylong_aslongandoverflow), MlFlags: METH_O},
	{MlName: "pylong_asunsignedlong", MlMeth: methO(testlimitedcapi_pylong_asunsignedlong), MlFlags: METH_O},
	{MlName: "pylong_asunsignedlongmask", MlMeth: methO(testlimitedcapi_pylong_asunsignedlongmask), MlFlags: METH_O},
	{MlName: "pylong_aslonglong", MlMeth: methO(testlimitedcapi_pylong_aslonglong), MlFlags: METH_O},
	{MlName: "pylong_aslonglongandoverflow", MlMeth: methO(testlimitedcapi_pylong_aslonglongandoverflow), MlFlags: METH_O},
	{MlName: "pylong_asunsignedlonglong", MlMeth: methO(testlimitedcapi_pylong_asunsignedlonglong), MlFlags: METH_O},
	{MlName: "pylong_asunsignedlonglongmask", MlMeth: methO(testlimitedcapi_pylong_asunsignedlonglongmask), MlFlags: METH_O},
	{MlName: "pylong_as_ssize_t", MlMeth: methO(testlimitedcapi_pylong_as_ssize_t), MlFlags: METH_O},
	{MlName: "pylong_as_size_t", MlMeth: methO(testlimitedcapi_pylong_as_size_t), MlFlags: METH_O},
	{MlName: "pylong_asdouble", MlMeth: methO(testlimitedcapi_pylong_asdouble), MlFlags: METH_O},
	{MlName: "pylong_aspid", MlMeth: methO(testlimitedcapi_pylong_aspid), MlFlags: METH_O},
	{MlName: "pylong_asint32", MlMeth: methO(testlimitedcapi_pylong_asint32), MlFlags: METH_O},
	{MlName: "pylong_asuint32", MlMeth: methO(testlimitedcapi_pylong_asuint32), MlFlags: METH_O},
	{MlName: "pylong_asint64", MlMeth: methO(testlimitedcapi_pylong_asint64), MlFlags: METH_O},
	{MlName: "pylong_asuint64", MlMeth: methO(testlimitedcapi_pylong_asuint64), MlFlags: METH_O},
}
