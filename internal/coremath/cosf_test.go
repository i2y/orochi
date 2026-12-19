package coremath

import (
	"math"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

var cosfEdges = []float32{
	0x1p-11, 0x1.fffffep-12, 0x1.000002p-11, 0x1p-12, 0x1p-25, 0x1p-60, // the path of small |x|
	0x1p+26, 0x1.fffffep+25, 0x1.000002p+26, 0x1p+28, 0x1.fffffep+27, 0x1p+60, 0x1p+127, // large |x|, rbig
	0x1.2d97c8p+2, 0x1.4555p+51, 0x1.48a858p+54, 0x1.3170fp+63, 0x1.2b9622p+67, // the C's database
	-0x1.2d97c8p+2, -0x1.4555p+51, -0x1.48a858p+54, -0x1.3170fp+63, -0x1.2b9622p+67,
	math.Float32frombits(0x812d97c8), math.Float32frombits(0x82a41896), math.Float32frombits(0x82a41897),
	math.Float32frombits(0x3f490fdb), math.Float32frombits(0x3fc90fdb), math.Float32frombits(0x40490fdb), // near multiples of pi/4
	1, -1, 2, 3, 0.5,
}

func TestCosf(t *testing.T) {
	checkAll32(t, "Cosf", Cosf, Cos, ref.Cosf)
	checkUnary32(t, "Cosf on the edges", Cosf, ref.Cosf, inputs32(count(5000, 500), 1, cosfEdges))
}

func TestCosfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range inputs32(count(20000, 2000), 3, cosfEdges) {
		want := 0
		switch {
		case x != x:
			if math.Float32bits(x)&(1<<22) == 0 { // a signaling NaN
				want = fpstatus.FPE_INVALID
			}
		case math.IsInf(float64(x), 0):
			want = fpstatus.FPE_INVALID
		case x == 0:
		default:
			want = wantRangeFlags32(ref.CosBig(float64(x), 64))
		}
		if got := flagsOf32(Cosf, x); got != want {
			t.Errorf("Cosf(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkCosf(b *testing.B) {
	benchmark32(b, Cosf, func(x float32) float32 { return float32(math.Cos(float64(x))) }, -10, 10)
}
