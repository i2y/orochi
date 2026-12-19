package coremath

import (
	"math"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

var acosfEdges = []float32{
	0x1p-12, 0x1p-25, 0x1p-60, 0x1p-63, 0x1.fffffep-64, 0x1p-64, 0x1p-126, 0x1p-130, // small |x|
	0x1.c2a1dcp-1, 0x1.c2a1dap-1, 0x1.c2a1dep-1, 0x1.fffffep-1, 0.5, 0x1.fffffep-2, 0x1.000002p-1, 1, 0.25,
	math.Float32frombits(0x328885a3), math.Float32frombits(0x39826222), -math.Float32frombits(0x328885a3), -math.Float32frombits(0x39826222), // the C's database
	-1, -0.5, -0x1.fffffep-1, -0x1.c2a1dcp-1, 2, -2, 0x1.000002p+0, -0x1.000002p+0,
}

func TestAcosf(t *testing.T) {
	checkAll32(t, "Acosf", Acosf, Acos, ref.Acosf)
	checkUnary32(t, "Acosf on the edges", Acosf, ref.Acosf, inputs32(count(5000, 500), 1, acosfEdges))
}

func TestAcosfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range inputs32(count(20000, 2000), 3, acosfEdges) {
		want := 0
		switch {
		case x != x:
			if math.Float32bits(x)&(1<<22) == 0 { // a signaling NaN
				want = fpstatus.FPE_INVALID
			}
		case math.IsInf(float64(x), 0), math.Abs(float64(x)) > 1:
			want = fpstatus.FPE_INVALID
		case x == 1:
		case x == -1:
			// pi rounded is inexact, which the flags tests do not track
		default:
			want = wantRangeFlags32(ref.AcosBig(float64(x), 64))
		}
		if got := flagsOf32(Acosf, x); got != want {
			t.Errorf("Acosf(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkAcosf(b *testing.B) {
	benchmark32(b, Acosf, func(x float32) float32 { return float32(math.Acos(float64(x))) }, -1, 1)
}
