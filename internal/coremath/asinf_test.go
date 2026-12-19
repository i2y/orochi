package coremath

import (
	"math"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// The C's code of errno, which the translation drops (doc.go), compares
	// with 0x1p-126f.
	literalExceptions["asinf.go"] = append(literalExceptions["asinf.go"], "-0x1p-126")
}

var asinfEdges = []float32{
	0x1p-12, 0x1.fffffep-13, 0x1.000002p-12, 0x1p-25, 0x1p-60, 0x1p-126, 0x1p-130, // small |x|
	0x1.7d83a6p+0, 0x1.c2a1dcp-1, 0x1.7d83a4p-1, 0x1.7d83a8p-1, 0x1.fffffep-1, 0.5, 0x1.fffffep-2, 0x1.000002p-1, 1, 0.25,
	0x1.55688ap-1, 0x1.1f4b64p-1, 0x1.75b8a2p-1, // arguments of the C's database
	math.Float32frombits(0x3f2ab445), math.Float32frombits(0x3f083a1a), math.Float32frombits(0x3f2ab446), math.Float32frombits(0x3f083a19),
	-1, -0.5, -0x1.fffffep-1, 2, -2, 0x1.000002p+0, -0x1.000002p+0,
}

func TestAsinf(t *testing.T) {
	checkAll32(t, "Asinf", Asinf, Asin, ref.Asinf)
	checkUnary32(t, "Asinf on the edges", Asinf, ref.Asinf, inputs32(count(5000, 500), 1, asinfEdges))
}

func TestAsinfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range inputs32(count(20000, 2000), 3, asinfEdges) {
		want := 0
		switch {
		case x != x:
			if math.Float32bits(x)&(1<<22) == 0 { // a signaling NaN
				want = fpstatus.FPE_INVALID
			}
		case math.IsInf(float64(x), 0), math.Abs(float64(x)) > 1:
			want = fpstatus.FPE_INVALID
		case x == 0:
		case math.Abs(float64(x)) == 1:
			// +-pi/2 rounded is inexact, which the flags tests do not track
		default:
			want = wantRangeFlags32(ref.AsinBig(float64(x), 64))
		}
		if got := flagsOf32(Asinf, x); got != want {
			t.Errorf("Asinf(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkAsinf(b *testing.B) {
	benchmark32(b, Asinf, func(x float32) float32 { return float32(math.Asin(float64(x))) }, -1, 1)
}
