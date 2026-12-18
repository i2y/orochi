// The flags of the libm functions, which numpy/_core/src/npymath/npy_math_internal.h.src
// reaches through fenv (NumPy 2.5.5), against what Go's math raises.

package fpstatus

import (
	"math"
	"testing"
)

var (
	negZero = math.Copysign(0, -1)
)

// libmCases are the flags that the C library of macOS 27 (arm64, measured with a C
// program compiled by clang: feclearexcept, the call on a volatile argument,
// fetestexcept) raised for each call, the flags NumPy would see from npy_exp and the
// others. y is the second argument of the binary functions. The other platforms'
// libms differ in places (glibc's fmod(1, 0) raises invalid, macOS's does not).
var libmCases = []struct {
	fn   string
	x, y float64
	c    int
}{
	{"exp", 1000.0, 0, 2},
	{"exp", -1000.0, 0, 4},
	{"exp", 710.0, 0, 2},
	{"exp", -745.0, 0, 0},
	{"exp", 800.0, 0, 2},
	{"log", 0.0, 0, 1},
	{"log", -1.0, 0, 8},
	{"log", inf, 0, 0},
	{"sqrt", -1.0, 0, 8},
	{"sqrt", 0.0, 0, 0},
	{"sqrt", negZero, 0, 0},
	{"sin", inf, 0, 8},
	{"sin", 1e-300, 0, 4},
	{"sin", 1e-310, 0, 4},
	{"cos", inf, 0, 8},
	{"tan", inf, 0, 8},
	{"tan", 1e-300, 0, 4},
	{"expm1", 1000.0, 0, 2},
	{"expm1", -1000.0, 0, 0},
	{"expm1", 1e-310, 0, 0},
	{"log1p", -1.0, 0, 1},
	{"log1p", -1000.0, 0, 8},
	{"log1p", 1e-310, 0, 4},
	{"cosh", 1000.0, 0, 2},
	{"cosh", -1000.0, 0, 2},
	{"sinh", 1000.0, 0, 2},
	{"sinh", -1000.0, 0, 2},
	{"sinh", 1e-300, 0, 0},
	{"pow", 0.0, -1.0, 1},
	{"pow", 2.0, 1e+308, 2},
	{"pow", 2.0, -1e+308, 4},
	{"pow", 0.5, 1e+308, 4},
	{"pow", -1.0, 0.5, 8},
	{"pow", 1000.0, -1000.0, 4},
	{"pow", 2.0, -1075.0, 4},
	{"arctan2", 1.0, 1e-320, 0},
	{"arctan2", 1.0, -1e+308, 0},
	{"arctan2", 2.0, 1e-308, 0},
	{"hypot", 1.0, 1e+308, 0},
	{"hypot", 1e-310, 1e+308, 0},
	{"hypot", 1e+300, 1e-308, 0},
	{"hypot", 1.0, 1.0, 0},
}

var goMath1 = map[string]func(float64) float64{
	"exp": math.Exp, "log": math.Log, "sqrt": math.Sqrt, "sin": math.Sin, "cos": math.Cos,
	"tan": math.Tan, "expm1": math.Expm1, "log1p": math.Log1p, "cosh": math.Cosh, "sinh": math.Sinh,
}

var goMath2 = map[string]func(float64, float64) float64{
	"pow": math.Pow, "arctan2": math.Atan2, "hypot": math.Hypot,
}

func names(f int) string {
	s := ""
	for _, p := range []struct {
		bit  int
		name string
	}{{FPE_DIVIDEBYZERO, "divide"}, {FPE_OVERFLOW, "overflow"}, {FPE_UNDERFLOW, "underflow"}, {FPE_INVALID, "invalid"}} {
		if f&p.bit != 0 {
			s += p.name + " "
		}
	}
	if s == "" {
		return "none"
	}
	return s
}

// Go's math package, called as the NumPy loops will call it, raises the hardware
// flags of the operations it computes with, not those of C's libm: exp(1000) is +Inf
// from a branch, not from an overflowing operation. The test reports the differences
// (go test -v) and fails only where the wrappers of the core can rely on Go:
// sqrt, which is one instruction.
func TestGoMathFlagsAgainstLibm(t *testing.T) {
	skipUnsupported(t)
	differ := 0
	for _, c := range libmCases {
		x, y := c.x, c.y
		var f func()
		if g, ok := goMath1[c.fn]; ok {
			f = func() { sink = g(x) }
		} else if g, ok := goMath2[c.fn]; ok {
			f = func() { sink = g(x, y) }
		} else {
			t.Fatalf("no function %s", c.fn)
		}
		got := flagsOf(f)
		if got != c.c {
			differ++
			t.Logf("%s(%g, %g): macOS libm raises %s; Go's math raises %s", c.fn, x, y, names(c.c), names(got))
		}
		if c.fn == "sqrt" && got != c.c {
			t.Errorf("sqrt(%g): %s, want %s", x, names(got), names(c.c))
		}
	}
	t.Logf("%d of %d calls differ", differ, len(libmCases))
}
