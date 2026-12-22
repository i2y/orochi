package aotrt

import (
	"math"

	"github.com/i2y/orochi/internal/vm"
)

// The math functions of frameless code. Its closure has checked that the name
// holds the function (GlobalMath), so they take no frame, whose CALL Math1 and
// the others look at. ok is false where the math module raises: the code
// stops before the CALL.

// FastSqrt is math.sqrt(x).
func FastSqrt(x float64) (r float64, ok bool) {
	if x >= 0 {
		return math.Sqrt(x), true
	}
	return vm.AOTFastSqrt(x)
}

// FastMath1 is m(x) for a math function of one float argument and a float
// result (Math1).
func FastMath1(ts *Thread, m Math, x float64) (r float64, ok bool) { return vm.AOTFastMath1(ts, m, x) }

// FastMathLogInt is FastMath1 for log, log2 and log10 of an int, a bool as 0
// or 1 (MathLogInt).
func FastMathLogInt(ts *Thread, m Math, i int64) (r float64, ok bool) {
	return vm.AOTFastMathLogInt(ts, m, i)
}

// FastMath2 is m(x, y) for atan2, copysign, fmod and pow (Math2).
func FastMath2(ts *Thread, m Math, x, y float64) (r float64, ok bool) {
	return vm.AOTFastMath2(ts, m, x, y)
}

// FastMathTest is isfinite(x), isinf(x) or isnan(x) (MathTest).
func FastMathTest(m Math, x float64) (r, ok bool) { return vm.AOTFastMathTest(m, x) }

// FastMathToInt is floor(x) or ceil(x) of a float, when it fits an int64
// (MathToInt).
func FastMathToInt(m Math, x float64) (r int64, ok bool) { return vm.AOTFastMathToInt(m, x) }
