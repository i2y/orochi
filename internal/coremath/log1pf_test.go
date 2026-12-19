package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// log1pfEdges are the inputs at the edges of log1pf's paths and of the range
// of float32.
var log1pfEdges = []float32{
	0, math.Float32frombits(0x80000000), 1, -1, 2, -0.5, float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN()),
	math.Nextafter32(-1, 0), math.Nextafter32(-1, -2),
	0x1p-25, -0x1p-25, math.Nextafter32(0x1p-25, 1), math.Nextafter32(-0x1p-25, -1),
	0x1.1p-6, -0x1.1p-6, math.Nextafter32(0x1.1p-6, 1), math.Nextafter32(-0x1.1p-6, -1),
	math.MaxFloat32, math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32,
	0x1p-126, -0x1p-126, math.Float32frombits(0x007fffff), math.Float32frombits(0x807fffff),
}

func TestLog1pf(t *testing.T) {
	xs := append([]float32{}, log1pfEdges...)
	xs = append(xs, binary32Edges()...)
	checkUnary32(t, "Log1pf", Log1pf, ref.Log1pf, xs)
	checkAll32(t, "Log1pf", Log1pf, Log1p, ref.Log1pf)
}

func wantLog1pfFlags(x float32) int {
	switch {
	case math.IsNaN(float64(x)):
		if math.Float32bits(x)&0x400000 == 0 {
			return fpstatus.FPE_INVALID
		}
		return 0
	case x == -1:
		return fpstatus.FPE_DIVIDEBYZERO
	case x < -1:
		return fpstatus.FPE_INVALID
	case math.IsInf(float64(x), 1) || x == 0:
		return 0
	case x == 0x1p-126 && tinyBeforeRounding:
		// The C's fmaf(x, -x, x) of the tiny path is 2^-126 - 2^-252, tiny
		// before rounding, and rounds to 2^-126.
		return fpstatus.FPE_UNDERFLOW
	default:
		return wantRangeFlags32Conv(ref.Log1pfBig(x, 128))
	}
}

func TestLog1pfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(23, 24))
	xs := append([]float32{}, log1pfEdges...)
	for range 1000 {
		xs = append(xs,
			math.Float32frombits(r.Uint32()),
			-0.5+2*r.Float32(),
			float32(math.Ldexp(float64(2*r.Float32()-1), -r.IntN(150))),
			-1+(r.Float32()-0.5)*0x1p-3,
		)
	}
	for _, x := range xs {
		if got, want := flagsOf32(Log1pf, x), wantLog1pfFlags(x); got != want {
			t.Errorf("Log1pf(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkLog1pf(b *testing.B) {
	r := rand.New(rand.NewPCG(25, 26))
	xs := make([]float32, 4096)
	for i := range xs {
		xs[i] = -0.9 + 10*r.Float32()
	}
	mathLog1pf := func(x float32) float32 { return float32(math.Log1p(float64(x))) }
	for _, f := range []struct {
		name string
		f    func(float32) float32
	}{{"coremath", Log1pf}, {"math", mathLog1pf}} {
		b.Run(f.name, func(b *testing.B) {
			s := float32(0)
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink32 = s
		})
	}
}
