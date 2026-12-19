package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// logfEdges are the inputs at the edges of logf's paths and of the range of
// float32.
var logfEdges = []float32{
	0, math.Float32frombits(0x80000000), 1, -1, 2, 0.5, float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN()),
	math.Nextafter32(1, 2), math.Nextafter32(1, 0),
	math.MaxFloat32, -math.MaxFloat32, math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32,
	0x1p-126, -0x1p-126, math.Float32frombits(0x007fffff), math.Float32frombits(0x807fffff),
}

func TestLogf(t *testing.T) {
	xs := append([]float32{}, logfEdges...)
	xs = append(xs, binary32Edges()...)
	checkUnary32(t, "Logf", Logf, ref.Logf, xs)
	checkAll32(t, "Logf", Logf, Log, ref.Logf)
}

func wantLogfFlags(x float32) int {
	switch {
	case math.IsNaN(float64(x)):
		if math.Float32bits(x)&0x400000 == 0 {
			return fpstatus.FPE_INVALID
		}
		return 0
	case x == 0:
		return fpstatus.FPE_DIVIDEBYZERO
	case x < 0:
		return fpstatus.FPE_INVALID
	case math.IsInf(float64(x), 1):
		return 0
	default:
		return wantRangeFlags32Conv(ref.LogfBig(x, 128))
	}
}

func TestLogfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(15, 16))
	xs := append([]float32{}, logfEdges...)
	for range 1000 {
		bits := r.Uint32()
		if bits&0x7f800000 == 0x7f800000 && bits&0x7fffff != 0 {
			bits = 0x7fc00000 // keep NaNs rare in the domain sample
		}
		xs = append(xs,
			math.Float32frombits(bits),
			math.Float32frombits(r.Uint32()&0x7fffffff),
			1+(r.Float32()-0.5)*0x1p-3,
			math.Float32frombits(uint32(r.IntN(0x7f7fffff))+1),
		)
	}
	for _, x := range xs {
		if got, want := flagsOf32(Logf, x), wantLogfFlags(x); got != want {
			t.Errorf("Logf(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkLogf(b *testing.B) {
	r := rand.New(rand.NewPCG(17, 18))
	xs := make([]float32, 4096)
	for i := range xs {
		xs[i] = 0x1p-20 + 4*r.Float32()
	}
	mathLogf := func(x float32) float32 { return float32(math.Log(float64(x))) }
	for _, f := range []struct {
		name string
		f    func(float32) float32
	}{{"coremath", Logf}, {"math", mathLogf}} {
		b.Run(f.name, func(b *testing.B) {
			s := float32(0)
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink32 = s
		})
	}
}
