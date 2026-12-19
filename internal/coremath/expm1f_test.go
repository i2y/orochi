package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// expm1fEdges are the inputs at the edges of expm1f's paths and of the range
// of float32.
var expm1fEdges = []float32{
	0, math.Float32frombits(0x80000000), 1, -1, 0.5, -0.5, float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN()),
	0x1.6a09e8p-24, -0x1.6a09e8p-24,
	math.Nextafter32(0x1.6a09e8p-24, 1), math.Nextafter32(-0x1.6a09e8p-24, -1),
	0x1.4p-3, -0x1.4p-3, math.Nextafter32(0x1.4p-3, 1), math.Nextafter32(-0x1.4p-3, -1),
	0x1.62e43p+6, math.Nextafter32(0x1.62e43p+6, 100),
	-0x1.62e43p+6, math.Nextafter32(-0x1.62e43p+6, -100),
	math.Float32frombits(0xc18aa123), math.Nextafter32(math.Float32frombits(0xc18aa123), -100),
	math.MaxFloat32, -math.MaxFloat32, math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32,
	0x1p-126, -0x1p-126, math.Float32frombits(0x007fffff), math.Float32frombits(0x807fffff),
}

func TestExpm1f(t *testing.T) {
	xs := append([]float32{}, expm1fEdges...)
	xs = append(xs, binary32Edges()...)
	checkUnary32(t, "Expm1f", Expm1f, ref.Expm1f, xs)
	checkAll32(t, "Expm1f", Expm1f, Expm1, ref.Expm1f)
}

func wantExpm1fFlags(x float32) int {
	switch {
	case math.IsNaN(float64(x)):
		if math.Float32bits(x)&0x400000 == 0 {
			return fpstatus.FPE_INVALID
		}
		return 0
	case math.IsInf(float64(x), 0) || x == 0:
		return 0
	case x > 89:
		return fpstatus.FPE_OVERFLOW
	case x < -30:
		return 0 // rounds to -1, a normal result
	case x == -0x1p-126 && tinyBeforeRounding:
		// The C's fmaf(|x|, 0x1p-25, x) of the tiny path is -2^-126 (1 -
		// 2^-25), tiny before rounding, and rounds to -2^-126.
		return fpstatus.FPE_UNDERFLOW
	default:
		return wantRangeFlags32Conv(ref.Expm1fBig(x, 128))
	}
}

func TestExpm1fFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(31, 32))
	xs := append([]float32{}, expm1fEdges...)
	for range 1000 {
		xs = append(xs,
			math.Float32frombits(r.Uint32()),
			-35+130*r.Float32(),
			float32(math.Ldexp(float64(2*r.Float32()-1), -r.IntN(150))),
			88+2*r.Float32(),
			-20+40*r.Float32(),
		)
	}
	for _, x := range xs {
		if got, want := flagsOf32(Expm1f, x), wantExpm1fFlags(x); got != want {
			t.Errorf("Expm1f(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkExpm1f(b *testing.B) {
	r := rand.New(rand.NewPCG(33, 34))
	xs := make([]float32, 4096)
	for i := range xs {
		xs[i] = -5 + 10*r.Float32()
	}
	mathExpm1f := func(x float32) float32 { return float32(math.Expm1(float64(x))) }
	for _, f := range []struct {
		name string
		f    func(float32) float32
	}{{"coremath", Expm1f}, {"math", mathExpm1f}} {
		b.Run(f.name, func(b *testing.B) {
			s := float32(0)
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink32 = s
		})
	}
}
