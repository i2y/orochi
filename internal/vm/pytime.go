// Translates Python/pytime.c of CPython 3.14.6 with the declarations of
// Include/cpython/pytime.h and Include/internal/pycore_time.h: PyTime_t, a
// time in nanoseconds, and its conversions with their rounding modes and
// overflow checks; the conversions of Python objects to time_t, timespec
// and timeval; the system clock, the monotonic clock and the performance
// counter; localtime and gmtime; and the deadlines. pytime_unix.go
// (darwin and linux), pytime_darwin.go, pytime_linux.go and
// pytime_windows.go hold C's #ifdef branches of each platform:
// _PyTime_Init, py_get_system_clock, py_get_monotonic_clock,
// _PyTime_localtime and _PyTime_gmtime.
//
// orochi: how this differs from CPython:
//   - time_t and C's long are int64 (SIZEOF_TIME_T and SIZEOF_LONG are 8
//     on the 64-bit platforms orochi supports), except that the long of
//     Windows, 32 bits wide, still bounds _PyTime_AsCLong and the tv_sec of
//     a Windows timeval. struct timespec, struct timeval and struct tm are
//     the Go structs timespec, timeval and tm.
//   - C's volatile doubles keep values in double precision, and keep the
//     compilers from fusing the multiplication stored in them with the
//     operations that follow; Go's float64 operations have no excess
//     precision, and an explicit float64 conversion of a product keeps Go
//     from fusing it (Go fuses a multiplication and an addition into one
//     instruction where the processor has one, arm64).
//   - _PyRuntime.time, the time base of the monotonic clock, is the package
//     variable _PyRuntime_time, which the package's initialization sets up.
//   - On darwin and linux, _PyTime_localtime and _PyTime_gmtime use Go's
//     time package for the C library's localtime_r and gmtime_r (see
//     pytime_unix.go).
//   - Functions that C declares without a thread state but that raise
//     take one; the Raw functions, which need none, take none.

package vm

import "math"

// PyTime_t is a time in nanoseconds (Include/cpython/pytime.h).
type PyTime_t = int64

const (
	PyTime_MIN PyTime_t = math.MinInt64
	PyTime_MAX PyTime_t = math.MaxInt64
)

// time_t is the C library's time in seconds.
type time_t = int64

// timespec is C's struct timespec.
type timespec struct {
	tv_sec  time_t
	tv_nsec int64 // long
}

// timeval is C's struct timeval. orochi: tv_sec is a long on Windows,
// which pytime_as_timeval_struct keeps to 32 bits there.
type timeval struct {
	tv_sec  time_t
	tv_usec int64
}

// _PyTime_round_t is a rounding mode.
type _PyTime_round_t int

const (
	// Round towards minus infinity (-inf).
	// For example, used to read a clock.
	_PyTime_ROUND_FLOOR _PyTime_round_t = 0
	// Round towards infinity (+inf).
	// For example, used for timeout to wait "at least" N seconds.
	_PyTime_ROUND_CEILING _PyTime_round_t = 1
	// Round to nearest with ties going to nearest even integer.
	// For example, used to round from a Python float.
	_PyTime_ROUND_HALF_EVEN _PyTime_round_t = 2
	// Round away from zero
	// For example, used for timeout. _PyTime_ROUND_CEILING rounds
	// -1e-9 to 0 milliseconds which causes bpo-31786 issue.
	// _PyTime_ROUND_UP rounds -1e-9 to -1 millisecond which keeps
	// the timeout sign as expected. select.poll(timeout) must block
	// for negative values.
	_PyTime_ROUND_UP _PyTime_round_t = 3
	// _PyTime_ROUND_TIMEOUT (an alias for _PyTime_ROUND_UP) should be
	// used for timeouts.
	_PyTime_ROUND_TIMEOUT = _PyTime_ROUND_UP
)

// _PyTimeFraction is the fraction numer/denom, which converts clock ticks
// to nanoseconds.
type _PyTimeFraction struct {
	numer PyTime_t
	denom PyTime_t
}

// _Py_clock_info_t is the structure used by time.get_clock_info().
type _Py_clock_info_t struct {
	implementation string
	monotonic      int
	adjustable     int
	resolution     float64
}

// _Py_time_runtime_state is the runtime's state of the clocks
// (_PyRuntime.time): the time base of the monotonic clock on Windows and
// on macOS.
type _Py_time_runtime_state struct {
	base _PyTimeFraction
}

// _PyRuntime_time is _PyRuntime.time.
var _PyRuntime_time _Py_time_runtime_state

// orochi: _PyRuntimeState_Init calls _PyTime_Init in CPython, at the
// start of the process; the time base belongs to the process, not to a
// run (the runtime state of orochi), so the package's initialization
// calls it, and its failure is fatal, as Py_Initialize's would be.
func init() {
	status := _PyTime_Init(&_PyRuntime_time)
	if _PyStatus_EXCEPTION(status) {
		Py_FatalError(status.ErrMsg)
	}
}

// _PYTIME_FROMSECONDS creates a timestamp from a number of seconds, with
// no integer overflow. Only use it for small values, prefer
// _PyTime_FromSeconds().
func _PYTIME_FROMSECONDS(seconds int64) PyTime_t {
	return PyTime_t(seconds) * (1000 * 1000 * 1000)
}

const (
	/* To millisecond (10^-3) */
	SEC_TO_MS = 1000

	/* To microseconds (10^-6) */
	MS_TO_US  = 1000
	SEC_TO_US = (SEC_TO_MS * MS_TO_US)

	/* To nanoseconds (10^-9) */
	US_TO_NS  = 1000
	MS_TO_NS  = (MS_TO_US * US_TO_NS)
	SEC_TO_NS = (SEC_TO_MS * MS_TO_NS)

	/* Conversion from nanoseconds */
	NS_TO_MS    = (1000 * 1000)
	NS_TO_US    = (1000)
	NS_TO_100NS = (100)
)

const (
	PY_TIME_T_MAX time_t = math.MaxInt64 // LLONG_MAX
	PY_TIME_T_MIN time_t = math.MinInt64 // LLONG_MIN
)

// _PyTime_GCD returns the greatest common divisor of x and y.
func _PyTime_GCD(x, y PyTime_t) PyTime_t {
	// Euclidean algorithm
	for y != 0 {
		tmp := y
		y = x % y
		x = tmp
	}
	return x
}

// _PyTimeFraction_Set sets *frac to numer/denom reduced, returning 0, or
// -1 if a term is below 1.
func _PyTimeFraction_Set(frac *_PyTimeFraction, numer, denom PyTime_t) int {
	if numer < 1 || denom < 1 {
		return -1
	}

	gcd := _PyTime_GCD(numer, denom)
	frac.numer = numer / gcd
	frac.denom = denom / gcd
	return 0
}

// _PyTimeFraction_Resolution returns the resolution in seconds of a clock
// whose ticks frac converts to nanoseconds.
func _PyTimeFraction_Resolution(frac *_PyTimeFraction) float64 {
	return float64(frac.numer) / float64(frac.denom) / 1e9
}

// pytime_time_t_overflow raises the OverflowError of a time_t overflow.
func pytime_time_t_overflow(ts *ThreadState) {
	PyErr_SetString(ts, PyExc_OverflowError,
		"timestamp out of range for platform time_t")
}

// pytime_overflow raises the OverflowError of a PyTime_t overflow.
func pytime_overflow(ts *ThreadState) {
	PyErr_SetString(ts, PyExc_OverflowError,
		"timestamp too large to convert to C PyTime_t")
}

// Compute t1 + t2. Clamp to [PyTime_MIN; PyTime_MAX] on overflow.
func pytime_add(t1 *PyTime_t, t2 PyTime_t) int {
	if t2 > 0 && *t1 > PyTime_MAX-t2 {
		*t1 = PyTime_MAX
		return -1
	} else if t2 < 0 && *t1 < PyTime_MIN-t2 {
		*t1 = PyTime_MIN
		return -1
	} else {
		*t1 += t2
		return 0
	}
}

// _PyTime_Add computes t1 + t2. Clamp to [PyTime_MIN; PyTime_MAX] on
// overflow.
func _PyTime_Add(t1, t2 PyTime_t) PyTime_t {
	_ = pytime_add(&t1, t2)
	return t1
}

// pytime_mul_check_overflow reports whether a * b overflows (b >= 0).
func pytime_mul_check_overflow(a, b PyTime_t) bool {
	if b != 0 {
		return ((a < PyTime_MIN/b) || (PyTime_MAX/b < a))
	} else {
		return false
	}
}

// Compute t * k. Clamp to [PyTime_MIN; PyTime_MAX] on overflow.
func pytime_mul(t *PyTime_t, k PyTime_t) int {
	if pytime_mul_check_overflow(*t, k) {
		if *t >= 0 {
			*t = PyTime_MAX
		} else {
			*t = PyTime_MIN
		}
		return -1
	} else {
		*t *= k
		return 0
	}
}

// Compute t * k. Clamp to [PyTime_MIN; PyTime_MAX] on overflow.
func _PyTime_Mul(t, k PyTime_t) PyTime_t {
	_ = pytime_mul(&t, k)
	return t
}

// _PyTimeFraction_Mul returns ticks * frac, clamped to [PyTime_MIN;
// PyTime_MAX] on overflow.
func _PyTimeFraction_Mul(ticks PyTime_t, frac *_PyTimeFraction) PyTime_t {
	mul := frac.numer
	div := frac.denom

	if div == 1 {
		// Fast-path taken by mach_absolute_time() with 1/1 time base.
		return _PyTime_Mul(ticks, mul)
	}

	/* Compute (ticks * mul / div) in two parts to reduce the risk of integer
	   overflow: compute the integer part, and then the remaining part.

	   (ticks * mul) / div == (ticks / div) * mul + (ticks % div) * mul / div
	*/
	var intpart, remaining PyTime_t
	intpart = ticks / div
	ticks %= div
	remaining = _PyTime_Mul(ticks, mul) / div
	// intpart * mul + remaining
	return _PyTime_Add(_PyTime_Mul(intpart, mul), remaining)
}

// _PyLong_AsTime_t converts the int obj to a time_t, or returns -1 with
// an exception.
func _PyLong_AsTime_t(ts *ThreadState, obj Value) time_t {
	val := PyLong_AsLongLong(ts, obj)
	if val == -1 && PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			pytime_time_t_overflow(ts)
		}
		return -1
	}
	return time_t(val)
}

// _PyLong_FromTime_t converts a time_t to an int.
func _PyLong_FromTime_t(t time_t) Value {
	return PyLong_FromLongLong(int64(t))
}

// Convert PyTime_t to time_t.
// Return 0 on success. Return -1 and clamp the value on overflow.
func _PyTime_AsTime_t(t PyTime_t, t2 *time_t) int {
	// orochi: SIZEOF_TIME_T == _SIZEOF_PYTIME_T, so it cannot overflow.
	*t2 = time_t(t)
	return 0
}

// LONG_MAX and LONG_MIN are the bounds of C's long on Windows, the only
// platform where _PyTime_AsCLong is used.
const (
	win_LONG_MAX = math.MaxInt32
	win_LONG_MIN = math.MinInt32
)

// Convert PyTime_t to long.
// Return 0 on success. Return -1 and clamp the value on overflow.
// orochi: on Windows only, where long has 32 bits.
func _PyTime_AsCLong(t PyTime_t, t2 *int64) int {
	if PyTime_t(win_LONG_MAX) < t {
		*t2 = win_LONG_MAX
		return -1
	}
	if t < PyTime_t(win_LONG_MIN) {
		*t2 = win_LONG_MIN
		return -1
	}
	*t2 = int64(t)
	return 0
}

// Round to nearest with ties going to nearest even integer
// (_PyTime_ROUND_HALF_EVEN)
func pytime_round_half_even(x float64) float64 {
	rounded := math.Round(x) // round(x)
	if math.Abs(x-rounded) == 0.5 {
		/* halfway case: round to even */
		rounded = 2.0 * math.Round(x/2.0)
	}
	return rounded
}

// pytime_round rounds x with the rounding mode round.
func pytime_round(x float64, round _PyTime_round_t) float64 {
	/* volatile avoids optimization changing how numbers are rounded */
	var d float64

	d = x
	if round == _PyTime_ROUND_HALF_EVEN {
		d = pytime_round_half_even(d)
	} else if round == _PyTime_ROUND_CEILING {
		d = math.Ceil(d)
	} else if round == _PyTime_ROUND_FLOOR {
		d = math.Floor(d)
	} else {
		if d >= 0.0 {
			d = math.Ceil(d)
		} else {
			d = math.Floor(d)
		}
	}
	return d
}

// pytime_modf is the C library's modf: it returns the fractional part of x
// and stores its integral part in *intpart, both with the sign of x.
// orochi: Go's math.Modf returns a NaN fractional part for the
// infinities, where C returns a zero.
func pytime_modf(x float64, intpart *float64) float64 {
	if math.IsInf(x, 0) {
		*intpart = x
		return math.Copysign(0, x)
	}
	i, frac := math.Modf(x)
	*intpart = i
	return frac
}

// pytime_double_to_denominator splits the number of seconds d into *sec
// and *numerator/idenominator, rounded with round.
func pytime_double_to_denominator(ts *ThreadState, d float64, sec *time_t, numerator *int64,
	idenominator int64, round _PyTime_round_t) int {
	denominator := float64(idenominator)
	var intpart float64
	/* volatile avoids optimization changing how numbers are rounded */
	var floatpart float64

	floatpart = pytime_modf(d, &intpart)

	floatpart = float64(floatpart * denominator) // floatpart *= denominator
	floatpart = pytime_round(floatpart, round)
	if floatpart >= denominator {
		floatpart -= denominator
		intpart += 1.0
	} else if floatpart < 0 {
		floatpart += denominator
		intpart -= 1.0
	}

	/*
	   Conversion of an out-of-range value to time_t gives undefined behaviour
	   (C99 §6.3.1.4p1), so we must guard against it. However, checking that
	   `intpart` is in range is delicate: the obvious expression `intpart <=
	   PY_TIME_T_MAX` will first convert the value `PY_TIME_T_MAX` to a double,
	   potentially changing its value and leading to us failing to catch some
	   UB-inducing values. The code below works correctly under the mild
	   assumption that time_t is a two's complement integer type with no trap
	   representation, and that `PY_TIME_T_MIN` is within the representable
	   range of a C double.

	   Note: we want the `if` condition below to be true for NaNs; therefore,
	   resist any temptation to simplify by applying De Morgan's laws.
	*/
	if !(float64(PY_TIME_T_MIN) <= intpart && intpart < -float64(PY_TIME_T_MIN)) {
		pytime_time_t_overflow(ts)
		return -1
	}
	*sec = time_t(intpart)
	*numerator = int64(floatpart)
	return 0
}

// pytime_object_to_denominator splits the number of seconds obj, an int or
// a float, into *sec and *numerator/denominator.
func pytime_object_to_denominator(ts *ThreadState, obj Value, sec *time_t, numerator *int64,
	denominator int64, round _PyTime_round_t) int {
	if PyFloat_Check(obj) {
		d := PyFloat_AsDouble(ts, obj)
		if math.IsNaN(d) {
			*numerator = 0
			PyErr_SetString(ts, PyExc_ValueError, "Invalid value NaN (not a number)")
			return -1
		}
		return pytime_double_to_denominator(ts, d, sec, numerator,
			denominator, round)
	} else {
		*sec = _PyLong_AsTime_t(ts, obj)
		*numerator = 0
		if *sec == -1 && PyErr_Occurred(ts) != nil {
			if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				PyErr_Format(ts, PyExc_TypeError,
					"argument must be int or float, not %T", obj)
			}
			return -1
		}
		return 0
	}
}

// _PyTime_ObjectToTime_t converts a number of seconds, int or float, to
// time_t.
func _PyTime_ObjectToTime_t(ts *ThreadState, obj Value, sec *time_t, round _PyTime_round_t) int {
	if PyFloat_Check(obj) {
		var intpart float64
		/* volatile avoids optimization changing how numbers are rounded */
		var d float64

		d = PyFloat_AsDouble(ts, obj)
		if math.IsNaN(d) {
			PyErr_SetString(ts, PyExc_ValueError, "Invalid value NaN (not a number)")
			return -1
		}

		d = pytime_round(d, round)
		_ = pytime_modf(d, &intpart)

		/* See comments in pytime_double_to_denominator */
		if !(float64(PY_TIME_T_MIN) <= intpart && intpart < -float64(PY_TIME_T_MIN)) {
			pytime_time_t_overflow(ts)
			return -1
		}
		*sec = time_t(intpart)
		return 0
	} else {
		*sec = _PyLong_AsTime_t(ts, obj)
		if *sec == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		return 0
	}
}

// _PyTime_ObjectToTimespec converts a number of seconds, int or float, to
// a timespec structure. nsec is in the range [0; 999999999] and rounded
// towards zero. For example, -1.2 is converted to (-2, 800000000).
func _PyTime_ObjectToTimespec(ts *ThreadState, obj Value, sec *time_t, nsec *int64,
	round _PyTime_round_t) int {
	return pytime_object_to_denominator(ts, obj, sec, nsec, SEC_TO_NS, round)
}

// _PyTime_ObjectToTimeval converts a number of seconds, int or float, to a
// timeval structure. usec is in the range [0; 999999] and rounded towards
// zero. For example, -1.2 is converted to (-2, 800000).
func _PyTime_ObjectToTimeval(ts *ThreadState, obj Value, sec *time_t, usec *int64,
	round _PyTime_round_t) int {
	return pytime_object_to_denominator(ts, obj, sec, usec, SEC_TO_US, round)
}

// _PyTime_FromSeconds creates a timestamp from a number of seconds.
func _PyTime_FromSeconds(seconds int32) PyTime_t {
	/* ensure that integer overflow cannot happen, int type should have 32
	   bits, whereas PyTime_t type has at least 64 bits (SEC_TO_NS takes 30
	   bits). */
	t := PyTime_t(seconds)
	t *= SEC_TO_NS
	return t
}

// _PyTime_FromMicrosecondsClamp creates a timestamp from a number of
// microseconds. Clamp to [PyTime_MIN; PyTime_MAX] on overflow.
func _PyTime_FromMicrosecondsClamp(us PyTime_t) PyTime_t {
	ns := _PyTime_Mul(us, US_TO_NS)
	return ns
}

// _PyTime_FromLong creates a timestamp from a Python int object (number of
// nanoseconds).
func _PyTime_FromLong(ts *ThreadState, tp *PyTime_t, obj Value) int {
	if !PyLong_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError, "expect int, got %s",
			Py_TYPE(obj).TpName)
		return -1
	}

	nsec := PyLong_AsLongLong(ts, obj)
	if nsec == -1 && PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			pytime_overflow(ts)
		}
		return -1
	}

	t := PyTime_t(nsec)
	*tp = t
	return 0
}

// pytime_fromtimespec converts *tsp to a timestamp in *tp, raising the
// OverflowError of an overflow when raise_exc is set.
func pytime_fromtimespec(ts *ThreadState, tp *PyTime_t, tsp *timespec, raise_exc bool) int {
	var t, tv_nsec PyTime_t

	t = PyTime_t(tsp.tv_sec)
	res1 := pytime_mul(&t, SEC_TO_NS)

	tv_nsec = tsp.tv_nsec
	res2 := pytime_add(&t, tv_nsec)

	*tp = t

	if raise_exc && (res1 < 0 || res2 < 0) {
		pytime_overflow(ts)
		return -1
	}
	return 0
}

// _PyTime_FromTimespec creates a timestamp from a timespec structure.
// Raise an exception and return -1 on overflow, return 0 on success.
func _PyTime_FromTimespec(ts *ThreadState, tp *PyTime_t, tsp *timespec) int {
	return pytime_fromtimespec(ts, tp, tsp, true)
}

// pytime_fromtimeval converts *tv to a timestamp in *tp, raising the
// OverflowError of an overflow when raise_exc is set.
func pytime_fromtimeval(ts *ThreadState, tp *PyTime_t, tv *timeval, raise_exc bool) int {
	t := PyTime_t(tv.tv_sec)
	res1 := pytime_mul(&t, SEC_TO_NS)

	usec := PyTime_t(tv.tv_usec) * US_TO_NS
	res2 := pytime_add(&t, usec)

	*tp = t

	if raise_exc && (res1 < 0 || res2 < 0) {
		pytime_overflow(ts)
		return -1
	}
	return 0
}

// _PyTime_FromTimeval creates a timestamp from a timeval structure.
// Raise an exception and return -1 on overflow, return 0 on success.
func _PyTime_FromTimeval(ts *ThreadState, tp *PyTime_t, tv *timeval) int {
	return pytime_fromtimeval(ts, tp, tv, true)
}

// pytime_from_double converts the number of units value to a timestamp
// in *tp, rounded with round.
func pytime_from_double(ts *ThreadState, tp *PyTime_t, value float64, round _PyTime_round_t,
	unit_to_ns int64) int {
	/* volatile avoids optimization changing how numbers are rounded */
	var d float64

	/* convert to a number of nanoseconds */
	d = value
	d = float64(d * float64(unit_to_ns)) // d *= (double)unit_to_ns
	d = pytime_round(d, round)

	/* See comments in pytime_double_to_denominator */
	if !(float64(PyTime_MIN) <= d && d < -float64(PyTime_MIN)) {
		pytime_time_t_overflow(ts)
		*tp = 0
		return -1
	}
	ns := PyTime_t(d)

	*tp = ns
	return 0
}

// pytime_from_object converts the number of units obj, an int or a
// float, to a timestamp in *tp.
func pytime_from_object(ts *ThreadState, tp *PyTime_t, obj Value, round _PyTime_round_t,
	unit_to_ns int64) int {
	if PyFloat_Check(obj) {
		var d float64
		d = PyFloat_AsDouble(ts, obj)
		if math.IsNaN(d) {
			PyErr_SetString(ts, PyExc_ValueError, "Invalid value NaN (not a number)")
			return -1
		}
		return pytime_from_double(ts, tp, d, round, unit_to_ns)
	}

	sec := PyLong_AsLongLong(ts, obj)
	if sec == -1 && PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			pytime_overflow(ts)
		} else if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_Format(ts, PyExc_TypeError,
				"'%T' object cannot be interpreted as an integer or float",
				obj)
		}
		return -1
	}

	ns := PyTime_t(sec)
	if pytime_mul(&ns, unit_to_ns) < 0 {
		pytime_overflow(ts)
		return -1
	}

	*tp = ns
	return 0
}

// _PyTime_FromSecondsObject converts a number of seconds (Python float or
// int) to a timestamp. Raise an exception and return -1 on error, return 0
// on success.
func _PyTime_FromSecondsObject(ts *ThreadState, tp *PyTime_t, obj Value, round _PyTime_round_t) int {
	return pytime_from_object(ts, tp, obj, round, SEC_TO_NS)
}

// _PyTime_FromMillisecondsObject converts a number of milliseconds (Python
// float or int, 10^-3) to a timestamp. Raise an exception and return -1 on
// error, return 0 on success.
func _PyTime_FromMillisecondsObject(ts *ThreadState, tp *PyTime_t, obj Value, round _PyTime_round_t) int {
	return pytime_from_object(ts, tp, obj, round, MS_TO_NS)
}

// PyTime_AsSecondsDouble converts a timestamp to a number of seconds.
func PyTime_AsSecondsDouble(ns PyTime_t) float64 {
	/* volatile avoids optimization changing how numbers are rounded */
	var d float64

	if ns%SEC_TO_NS == 0 {
		/* Divide using integers to avoid rounding issues on the integer part.
		   1e-9 cannot be stored exactly in IEEE 64-bit. */
		secs := ns / SEC_TO_NS
		d = float64(secs)
	} else {
		d = float64(ns)
		d /= 1e9
	}
	return d
}

// _PyTime_AsLong converts a timestamp (number of nanoseconds) to a Python
// int object.
func _PyTime_AsLong(ns PyTime_t) Value {
	return PyLong_FromLongLong(int64(ns))
}

// _PyTime_FromSecondsDouble creates a timestamp from a number of seconds
// in double.
func _PyTime_FromSecondsDouble(ts *ThreadState, seconds float64, round _PyTime_round_t, result *PyTime_t) int {
	return pytime_from_double(ts, result, seconds, round, SEC_TO_NS)
}

// pytime_divide_round_up returns t / k rounded away from zero.
func pytime_divide_round_up(t, k PyTime_t) PyTime_t {
	if t >= 0 {
		// Don't use (t + k - 1) / k to avoid integer overflow
		// if t is equal to PyTime_MAX
		q := t / k
		if t%k != 0 {
			q += 1
		}
		return q
	} else {
		// Don't use (t - (k - 1)) / k to avoid integer overflow
		// if t is equals to PyTime_MIN.
		q := t / k
		if t%k != 0 {
			q -= 1
		}
		return q
	}
}

// pytime_divide returns t / k rounded with round.
func pytime_divide(t, k PyTime_t, round _PyTime_round_t) PyTime_t {
	if round == _PyTime_ROUND_HALF_EVEN {
		x := t / k
		r := t % k
		abs_r := r
		if abs_r < 0 { // Py_ABS(r)
			abs_r = -abs_r
		}
		abs_x := x
		if abs_x < 0 { // Py_ABS(x)
			abs_x = -abs_x
		}
		if abs_r > k/2 || (abs_r == k/2 && (abs_x&1) != 0) {
			if t >= 0 {
				x++
			} else {
				x--
			}
		}
		return x
	} else if round == _PyTime_ROUND_CEILING {
		if t >= 0 {
			return pytime_divide_round_up(t, k)
		} else {
			return t / k
		}
	} else if round == _PyTime_ROUND_FLOOR {
		if t >= 0 {
			return t / k
		} else {
			return pytime_divide_round_up(t, k)
		}
	} else {
		return pytime_divide_round_up(t, k)
	}
}

// Compute (t / k, t % k) in (pq, pr).
// Make sure that 0 <= pr < k.
// Return 0 on success.
// Return -1 on underflow and store (PyTime_MIN, 0) in (pq, pr).
func pytime_divmod(t, k PyTime_t, pq, pr *PyTime_t) int {
	q := t / k
	r := t % k
	if r < 0 {
		if q == PyTime_MIN {
			*pq = PyTime_MIN
			*pr = 0
			return -1
		}
		r += k
		q -= 1
	}

	*pq = q
	*pr = r
	return 0
}

// _PyTime_As100Nanoseconds converts a timestamp to a number of 100
// nanoseconds (10^-7 seconds). orochi: Windows uses it.
func _PyTime_As100Nanoseconds(ns PyTime_t, round _PyTime_round_t) PyTime_t {
	return pytime_divide(ns, NS_TO_100NS, round)
}

// _PyTime_AsMicroseconds converts a timestamp to a number of microseconds
// (10^-6 seconds).
func _PyTime_AsMicroseconds(ns PyTime_t, round _PyTime_round_t) PyTime_t {
	return pytime_divide(ns, NS_TO_US, round)
}

// _PyTime_AsMilliseconds converts a timestamp to a number of milliseconds
// (10^-3 seconds).
func _PyTime_AsMilliseconds(ns PyTime_t, round _PyTime_round_t) PyTime_t {
	return pytime_divide(ns, NS_TO_MS, round)
}

// pytime_as_timeval splits ns into seconds and microseconds, rounded with
// round.
func pytime_as_timeval(ns PyTime_t, ptv_sec *PyTime_t, ptv_usec *int,
	round _PyTime_round_t) int {
	us := pytime_divide(ns, US_TO_NS, round)

	var tv_sec, tv_usec PyTime_t
	res := pytime_divmod(us, SEC_TO_US, &tv_sec, &tv_usec)
	*ptv_sec = tv_sec
	*ptv_usec = int(tv_usec)
	return res
}

// pytime_as_timeval_struct converts t to *tv, raising the OverflowError
// of an overflow when raise_exc is set.
func pytime_as_timeval_struct(ts *ThreadState, t PyTime_t, tv *timeval,
	round _PyTime_round_t, raise_exc bool) int {
	var tv_sec PyTime_t
	var tv_usec int
	res := pytime_as_timeval(t, &tv_sec, &tv_usec, round)
	var res2 int
	if MS_WINDOWS {
		// On Windows, timeval.tv_sec type is long
		res2 = _PyTime_AsCLong(tv_sec, &tv.tv_sec)
	} else {
		res2 = _PyTime_AsTime_t(tv_sec, &tv.tv_sec)
	}
	if res2 < 0 {
		tv_usec = 0
	}
	tv.tv_usec = int64(tv_usec)

	if raise_exc && (res < 0 || res2 < 0) {
		pytime_time_t_overflow(ts)
		return -1
	}
	return 0
}

// _PyTime_AsTimeval converts a timestamp to a timeval structure
// (microsecond resolution). tv_usec is always positive. Raise an exception
// and return -1 if the conversion overflowed, return 0 on success.
func _PyTime_AsTimeval(ts *ThreadState, t PyTime_t, tv *timeval, round _PyTime_round_t) int {
	return pytime_as_timeval_struct(ts, t, tv, round, true)
}

// _PyTime_AsTimeval_clamp is _PyTime_AsTimeval without the exception: on
// overflow, it clamps tv_sec to the PyTime_t min/max.
func _PyTime_AsTimeval_clamp(t PyTime_t, tv *timeval, round _PyTime_round_t) {
	_ = pytime_as_timeval_struct(nil, t, tv, round, false)
}

// _PyTime_AsTimevalTime_t converts a timestamp to a number of seconds
// (secs) and microseconds (us). us is always positive. Raise an exception
// and return -1 if the conversion overflowed, return 0 on success.
func _PyTime_AsTimevalTime_t(ts *ThreadState, t PyTime_t, p_secs *time_t, us *int,
	round _PyTime_round_t) int {
	var secs PyTime_t
	if pytime_as_timeval(t, &secs, us, round) < 0 {
		pytime_time_t_overflow(ts)
		return -1
	}

	if _PyTime_AsTime_t(secs, p_secs) < 0 {
		pytime_time_t_overflow(ts)
		return -1
	}
	return 0
}

// pytime_as_timespec converts ns to *tsp, raising the OverflowError of an
// overflow when raise_exc is set.
func pytime_as_timespec(ts *ThreadState, ns PyTime_t, tsp *timespec, raise_exc bool) int {
	var tv_sec, tv_nsec PyTime_t
	res := pytime_divmod(ns, SEC_TO_NS, &tv_sec, &tv_nsec)

	res2 := _PyTime_AsTime_t(tv_sec, &tsp.tv_sec)
	if res2 < 0 {
		tv_nsec = 0
	}
	tsp.tv_nsec = tv_nsec

	if raise_exc && (res < 0 || res2 < 0) {
		pytime_time_t_overflow(ts)
		return -1
	}
	return 0
}

// _PyTime_AsTimespec_clamp is _PyTime_AsTimespec without the exception:
// on overflow, it clamps tv_sec to the PyTime_t min/max.
func _PyTime_AsTimespec_clamp(t PyTime_t, tsp *timespec) {
	_ = pytime_as_timespec(nil, t, tsp, false)
}

// _PyTime_AsTimespec converts a timestamp to a timespec structure
// (nanosecond resolution). tv_nsec is always positive. Raise an exception
// and return -1 on error, return 0 on success.
func _PyTime_AsTimespec(ts *ThreadState, t PyTime_t, tsp *timespec) int {
	return pytime_as_timespec(ts, t, tsp, true)
}

// PyTime_Time gets the time of the system clock in *result, returning 0,
// or -1 with an exception.
func PyTime_Time(ts *ThreadState, result *PyTime_t) int {
	if py_get_system_clock(ts, result, nil, true) < 0 {
		*result = 0
		return -1
	}
	return 0
}

// PyTime_TimeRaw is PyTime_Time without an exception, which needs no
// thread state.
func PyTime_TimeRaw(result *PyTime_t) int {
	if py_get_system_clock(nil, result, nil, false) < 0 {
		*result = 0
		return -1
	}
	return 0
}

// _PyTime_TimeWithInfo gets the current time from the system clock. On
// success, set *t and *info (if not NULL), and return 0. On error, raise
// an exception and return -1.
func _PyTime_TimeWithInfo(ts *ThreadState, t *PyTime_t, info *_Py_clock_info_t) int {
	return py_get_system_clock(ts, t, info, true)
}

// PyTime_Monotonic gets the time of the monotonic clock in *result,
// returning 0, or -1 with an exception.
func PyTime_Monotonic(ts *ThreadState, result *PyTime_t) int {
	if py_get_monotonic_clock(ts, result, nil, true) < 0 {
		*result = 0
		return -1
	}
	return 0
}

// PyTime_MonotonicRaw is PyTime_Monotonic without an exception, which
// needs no thread state.
func PyTime_MonotonicRaw(result *PyTime_t) int {
	if py_get_monotonic_clock(nil, result, nil, false) < 0 {
		*result = 0
		return -1
	}
	return 0
}

// _PyTime_MonotonicWithInfo gets the time of a monotonic clock, i.e. a
// clock that cannot go backwards. The clock is not affected by system
// clock updates. The reference point of the returned value is undefined,
// so that only the difference between the results of consecutive calls is
// valid. Fill info (if set) with information of the function used to get
// the time. Return 0 on success, raise an exception and return -1 on error.
func _PyTime_MonotonicWithInfo(ts *ThreadState, tp *PyTime_t, info *_Py_clock_info_t) int {
	return py_get_monotonic_clock(ts, tp, info, true)
}

// _PyTime_PerfCounterWithInfo gets the performance counter: clock with the
// highest available resolution to measure a short duration.
func _PyTime_PerfCounterWithInfo(ts *ThreadState, t *PyTime_t, info *_Py_clock_info_t) int {
	return _PyTime_MonotonicWithInfo(ts, t, info)
}

// PyTime_PerfCounter gets the performance counter in *result, returning 0,
// or -1 with an exception.
func PyTime_PerfCounter(ts *ThreadState, result *PyTime_t) int {
	return PyTime_Monotonic(ts, result)
}

// PyTime_PerfCounterRaw is PyTime_PerfCounter without an exception.
func PyTime_PerfCounterRaw(result *PyTime_t) int {
	return PyTime_MonotonicRaw(result)
}

// tm is C's struct tm, with the tm_gmtoff and tm_zone fields of the BSD
// and GNU C libraries (Windows' struct tm has neither: they stay zero
// there). _PyTime_localtime and _PyTime_gmtime are in pytime_unix.go and
// pytime_windows.go.
type tm struct {
	tm_sec    int
	tm_min    int
	tm_hour   int
	tm_mday   int
	tm_mon    int
	tm_year   int
	tm_wday   int
	tm_yday   int
	tm_isdst  int
	tm_gmtoff int64
	tm_zone   string
}

// _PyDeadline_Init creates a deadline.
// Pseudo code: return PyTime_MonotonicRaw() + timeout
func _PyDeadline_Init(timeout PyTime_t) PyTime_t {
	var now PyTime_t
	// silently ignore error: cannot report error to the caller
	_ = PyTime_MonotonicRaw(&now)
	return _PyTime_Add(now, timeout)
}

// _PyDeadline_Get gets remaining time from a deadline.
// Pseudo code: return deadline - PyTime_MonotonicRaw()
func _PyDeadline_Get(deadline PyTime_t) PyTime_t {
	var now PyTime_t
	// silently ignore error: cannot report error to the caller
	_ = PyTime_MonotonicRaw(&now)
	return deadline - now
}
