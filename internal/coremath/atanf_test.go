package coremath

import (
	"math"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// The C's code of errno, which the translation drops (doc.go), compares
	// with 0x1p-126f twice.
	literalExceptions["atanf.go"] = append(literalExceptions["atanf.go"], "-0x1p-126", "-0x1p-126")
}

var atanfEdges = []float32{
	0x1p-13, 0x1.fffffep-14, 0x1.000002p-13, 0x1p-25, 0x1.fffffep-26, 0x1.000002p-25, 0x1p-60, 0x1p-126, 0x1p-130, // small |x|
	0x1.e00a3p+25, 0x1.e00a2ep+25, 0x1.e00a32p+25, 0x1p+60, 0x1p+127, // large |x|
	0x1.1ad646p-4, 0x1.98c252p+12, 0x1.ddf9f6p+0, // exceptional cases that the C's comments name
	1, -1, 0x1.fffffep-1, 0x1.000002p+0, 0.5, 2,
}

func TestAtanf(t *testing.T) {
	checkAll32(t, "Atanf", Atanf, Atan, ref.Atanf)
	checkUnary32(t, "Atanf on the edges", Atanf, ref.Atanf, inputs32(count(5000, 500), 1, atanfEdges))
}

func TestAtanfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range inputs32(count(20000, 2000), 3, atanfEdges) {
		want := 0
		switch {
		case x != x:
			if math.Float32bits(x)&(1<<22) == 0 { // a signaling NaN
				want = fpstatus.FPE_INVALID
			}
		case math.IsInf(float64(x), 0):
			// +-pi/2 rounded is inexact, which the flags tests do not track
		case x == 0:
		default:
			want = wantRangeFlags32(ref.AtanBig(float64(x), 64))
		}
		if math.Abs(float64(x)) == 0x1p-126 {
			// fmaf(-x, |x|, x) is |x| (1 - 2^-126) times the sign, tiny before
			// rounding and not after: the hardware decides whether it raises
			// underflow (arm64 does).
			if got := flagsOf32(Atanf, x); got != 0 && got != fpstatus.FPE_UNDERFLOW {
				t.Errorf("Atanf(%x) raised %s, want none or underflow", x, flagNames(got))
			}
			continue
		}
		if got := flagsOf32(Atanf, x); got != want {
			t.Errorf("Atanf(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkAtanf(b *testing.B) {
	benchmark32(b, Atanf, func(x float32) float32 { return float32(math.Atan(float64(x))) }, -10, 10)
}
