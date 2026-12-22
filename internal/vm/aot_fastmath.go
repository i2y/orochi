package vm

import "math"

// The math functions for frameless compiled code (aot_fast.go), whose closure
// has checked that the name holds the function m of the math module
// (AOTGlobalMath). There is no CALL whose inline cache could say so, as for
// AOTMath1 and the others in aot.go, which compute with these.
//
// ok is false where the math module raises: the interpreter then makes the
// call.

// AOTFastMath1 is m(x) for a math function of one float argument and a float
// result: the checks of math_1 or math_1a, or loghelper's of a float, on
// libm.go's function.
func AOTFastMath1(ts *ThreadState, m AOTMath, x float64) (float64, bool) {
	if x-x == 0 {
		// The commonest functions of a finite number, which raise nothing but
		// where they are tested for it, without the calls through the table.
		switch m {
		case AOTMathSin:
			return math_sin_cached(ts, x), true
		case AOTMathCos:
			return math_cos_cached(ts, x), true
		case AOTMathExp:
			if r := libm_exp(x); r <= math.MaxFloat64 {
				return r, true
			}
		case AOTMathLog:
			if x > 0 {
				return libm_log(x), true
			}
		case AOTMathAtan:
			return libm_atan(x), true
		case AOTMathFabs:
			return math.Abs(x), true
		}
	}
	e := &aotMathTable[m]
	switch e.how {
	case aotMath1, aotMathLog1:
		return math_1_value(ts, x, e.f1)
	case aotMath1a:
		return math_1a_value(ts, x, e.f1)
	}
	return 0, false
}

// AOTFastSqrt is math.sqrt(x) for the x that AOTSqrt's fast way out leaves: a
// NaN, or a negative number, which raises.
func AOTFastSqrt(x float64) (float64, bool) { return libm_sqrt(x), math.IsNaN(x) }

// AOTFastMathLogInt is AOTFastMath1 for log, log2 and log10 of an int i (a
// bool as 0 or 1): loghelper's path of an int, which raises for one that is
// not positive and otherwise computes the function of its double.
func AOTFastMathLogInt(ts *ThreadState, m AOTMath, i int64) (float64, bool) {
	e := &aotMathTable[m]
	if e.how != aotMathLog1 || i <= 0 {
		return 0, false
	}
	return e.f1(ts, float64(i)), true
}

// AOTFastMath2 is AOTFastMath1 for atan2, copysign, fmod and pow of the doubles
// x and y: math_2, math_fmod_impl and math_pow_impl.
func AOTFastMath2(ts *ThreadState, m AOTMath, x, y float64) (float64, bool) {
	e := &aotMathTable[m]
	switch e.how {
	case aotMath2:
		return math_2_value(ts, x, y, e.f2)
	case aotMathFmod:
		return math_fmod_value(ts, x, y)
	case aotMathPow:
		return math_pow_value(ts, x, y)
	}
	return 0, false
}

// AOTFastMathTest is isfinite(x), isinf(x) or isnan(x), which do not raise.
func AOTFastMathTest(m AOTMath, x float64) (r, ok bool) {
	e := &aotMathTable[m]
	if e.how != aotMathTest {
		return false, false
	}
	return e.test(x), true
}

// AOTFastMathToInt is floor(x) or ceil(x) of a float: the int of
// PyLong_FromDouble's cheap way out. ok is false otherwise (a NaN, an
// infinity, or an int that the interpreter makes through a big int).
func AOTFastMathToInt(m AOTMath, x float64) (int64, bool) {
	switch aotMathTable[m].how {
	case aotMathFloor:
		return longFromDoubleSmall(math.Floor(x))
	case aotMathCeil:
		return longFromDoubleSmall(math.Ceil(x))
	}
	return 0, false
}
