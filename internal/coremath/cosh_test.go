package coremath

import (
	"math"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// 0x1.8p+26 is in the C's code for x86 only, as in sinh.go. The errno code of
	// cosh has no literal that the Go lacks.
	literalExceptions["cosh.go"] = append(literalExceptions["cosh.go"], "-0x1.8p+26")
}

var coshEdges = append([]float64{
	0x1p-26, 0x1.fffffffffffffp-27, 0x1.0000000000001p-26, // the path of 1 + x/2^55
	0.125, 0x1.fffffffffffffp-4, 0x1.0000000000001p-3, // the polynomial
	0x1.0f0a7d6ea89ep-14, 0x1.4173941572a71p+2, 0x1.dbf464fbc8795p+0, // the C's comments
}, sinhEdges...)

func TestCosh(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	checkUnary(t, "Cosh", Cosh, ref.Cosh, hyperbolicInputs(coshEdges, n, 1))
	checkUnary(t, "Cosh on the hard cases", Cosh, ref.Cosh, column(hardCases(t, "binary64", "cosh", 1), 0))
}

func TestCoshFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range hyperbolicInputs(coshEdges, 2000, 3) {
		want := 0
		switch {
		case math.IsNaN(x):
			if math.Float64bits(x)&(1<<51) == 0 { // a signaling NaN
				want = fpstatus.FPE_INVALID
			}
		case math.IsInf(x, 0) || x == 0:
		case math.Abs(x) > 711:
			want = fpstatus.FPE_OVERFLOW
		default:
			want = wantRangeFlags(ref.CoshBig(x, 128))
		}
		if got := flagsOf(Cosh, x); got != want {
			t.Errorf("Cosh(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Cosh, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Cosh(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkCosh(b *testing.B) { benchmarkHyperbolic(b, Cosh, math.Cosh) }
