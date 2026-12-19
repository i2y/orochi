package coremath

import (
	"math"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// 0x1.8p+25 is in the C's code for x86 only, as in sinh.go. 0x1p-1022 is in
	// the C's code of errno, which is dropped, twice. The C has 2*0x1.3p-55, a
	// constant expression, which the Go writes as its value 0x1.3p-54.
	literalExceptions["tanh.go"] = append(literalExceptions["tanh.go"],
		"-0x1.8p+25", "-0x1p-1022", "-0x1p-1022", "-0x1.3p-55", "+0x1.3p-54")
}

var tanhEdges = []float64{
	0, math.Copysign(0, -1), 1, -1, 0.5, 2, math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-1074, -0x1p-1074, 0x1p-1022, -0x1p-1022, 0x1.fffffffffffffp-1023, 0x1p-60, 0x1p-30,
	0x1.d12ed0af1a27ep-27, 0x1.d12ed0af1a27fp-27, 0x1.d12ed0af1a280p-27, // the path of x - x/2^55
	0x1.fffffffffffffp-3, 0.25, 0x1.0000000000001p-2, 0x1.ac343b179fec4p-3, -0x1.ac343b179fec4p-3,
	0x1.d76c8b439580fp+1, 0x1.d76c8b4395810p+1, 0x1.d76c8b4395811p+1, 3.683, // the formulas for large |x|
	0x1.30fc1931f09c9p+4, 0x1.30fc1931f09cap+4, 0x1.30fc1931f09cbp+4, // the result rounds to 1
	20, 22, 40, 710, math.MaxFloat64, -math.MaxFloat64,
	0x1.27a0e7f47f0fap-4, 0x1.a0112a16e9318p+1, 0x1.a0bd10af4ac2bp+1, 0x1.09cc2de69e78cp+2, // the C's comments
}

func TestTanh(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	checkUnary(t, "Tanh", Tanh, ref.Tanh, hyperbolicInputs(tanhEdges, n, 1))
	checkUnary(t, "Tanh on the hard cases", Tanh, ref.Tanh, column(hardCases(t, "binary64", "tanh", 1), 0))
}

func TestTanhFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range hyperbolicInputs(tanhEdges, 2000, 3) {
		want := 0
		switch {
		case math.IsNaN(x):
			if math.Float64bits(x)&(1<<51) == 0 { // a signaling NaN
				want = fpstatus.FPE_INVALID
			}
		case math.IsInf(x, 0) || x == 0 || math.Abs(x) >= 22:
		default:
			want = wantRangeFlags(ref.TanhBig(x, 128))
		}
		if math.Abs(x) == 0x1p-1022 {
			// fma(x, -2^-55, x) is |x| (1 - 2^-55) times the sign, tiny before
			// rounding and not after, which rounds to |x|. Whether it raises
			// underflow depends on where the hardware detects tininess (arm64
			// does), as for expm1.
			if got := flagsOf(Tanh, x); got != 0 && got != fpstatus.FPE_UNDERFLOW {
				t.Errorf("Tanh(%x) raised %s, want none or underflow", x, flagNames(got))
			}
			continue
		}
		if got := flagsOf(Tanh, x); got != want {
			t.Errorf("Tanh(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Tanh, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Tanh(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkTanh(b *testing.B) { benchmarkHyperbolic(b, Tanh, math.Tanh) }
