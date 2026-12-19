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
	literalExceptions["tanf.go"] = append(literalExceptions["tanf.go"], "-0x1p-126")
}

var tanfEdges = []float32{
	0x1p-13, 0x1.fffffep-14, 0x1.000002p-13, 0x1p-26, 0x1.fffffep-27, 0x1.000002p-26, // paths of small |x|
	0x1p+28, 0x1.fffffep+27, 0x1.000002p+28, 0x1p+60, 0x1p+127, // |x| >= 2^28: rbig
	0x1.143ec4p+0, 0x1.ada6aap+27, 0x1.af61dap+48, 0x1.0088bcp+52, 0x1.f90dfcp+72, 0x1.cc4e22p+85, // the C's database
	0x1.a6ce12p+86, 0x1.6a0b76p+102, -0x1.143ec4p+0, -0x1.ada6aap+27, -0x1.6a0b76p+102,
	math.Float32frombits(0x3f490fdb), math.Float32frombits(0x3fc90fdb), math.Float32frombits(0x40490fdb), // near multiples of pi/4
	1, -1, 2, 3, 0.5,
}

func TestTanf(t *testing.T) {
	checkAll32(t, "Tanf", Tanf, Tan, ref.Tanf)
	checkUnary32(t, "Tanf on the edges", Tanf, ref.Tanf, inputs32(count(5000, 500), 1, tanfEdges))
}

func TestTanfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range inputs32(count(20000, 2000), 3, tanfEdges) {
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
			want = wantRangeFlags32(ref.TanBig(float64(x), 64))
		}
		if got := flagsOf32(Tanf, x); got != want {
			t.Errorf("Tanf(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkTanf(b *testing.B) {
	benchmark32(b, Tanf, func(x float32) float32 { return float32(math.Tan(float64(x))) }, -10, 10)
}
