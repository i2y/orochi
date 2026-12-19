package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// expfEdges are the inputs at the edges of expf's paths and of the range of
// float32.
var expfEdges = []float32{
	0, math.Float32frombits(0x80000000), 1, -1, 0.5, float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN()),
	0x1.93813ep-16, -0x1.93813ep-16, // the small-input path
	math.Nextafter32(0x1.93813ep-16, 1), math.Nextafter32(-0x1.93813ep-16, -1),
	math.MaxFloat32, -math.MaxFloat32, math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32,
	0x1.62e42ep+6, math.Nextafter32(0x1.62e42ep+6, 100), // overflow
	-0x1.9d1d8p+6, math.Nextafter32(-0x1.9d1d8p+6, -104), // the underflow path
	-0x1.5d58ap+6, -0x1.5d58bp+6, -104, // subnormal results and zero
}

func TestExpf(t *testing.T) {
	xs := append([]float32{}, expfEdges...)
	xs = append(xs, binary32Edges()...)
	checkUnary32(t, "Expf", Expf, ref.Expf, xs)
	checkAll32(t, "Expf", Expf, Exp, ref.Expf)
}

func wantExpfFlags(x float32) int {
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
	case x < -104:
		return fpstatus.FPE_UNDERFLOW
	default:
		return wantRangeFlags32Conv(ref.ExpfBig(x, 128))
	}
}

func TestExpfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(11, 12))
	xs := append([]float32{}, expfEdges...)
	for range 1000 {
		xs = append(xs,
			math.Float32frombits(r.Uint32()),
			-110+200*r.Float32(),
			89-15*r.Float32(),
			-88-17*r.Float32(),
		)
	}
	for _, x := range xs {
		if got, want := flagsOf32(Expf, x), wantExpfFlags(x); got != want {
			t.Errorf("Expf(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkExpf(b *testing.B) {
	r := rand.New(rand.NewPCG(13, 14))
	xs := make([]float32, 4096)
	for i := range xs {
		xs[i] = -20 + 40*r.Float32()
	}
	mathExpf := func(x float32) float32 { return float32(math.Exp(float64(x))) }
	for _, f := range []struct {
		name string
		f    func(float32) float32
	}{{"coremath", Expf}, {"math", mathExpf}} {
		b.Run(f.name, func(b *testing.B) {
			s := float32(0)
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink32 = s
		})
	}
}
