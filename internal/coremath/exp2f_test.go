package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// exp2fEdges are the inputs at the edges of exp2f's paths and of the range of
// float32.
var exp2fEdges = []float32{
	0, math.Float32frombits(0x80000000), 1, -1, 2, -2, 0.5, float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN()),
	0x1p-26, -0x1p-26, math.Nextafter32(0x1p-26, 1), math.Nextafter32(-0x1p-26, -1),
	127, 128, 129, -126, -127, -128, -149, -150, -151,
	math.Nextafter32(128, 127), math.Nextafter32(-149, -150),
	math.Float32frombits(0x3b429d37), math.Float32frombits(0xbcf3a937), math.Float32frombits(0xb8d3d026),
	math.MaxFloat32, -math.MaxFloat32, math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32,
}

func TestExp2f(t *testing.T) {
	xs := append([]float32{}, exp2fEdges...)
	xs = append(xs, binary32Edges()...)
	checkUnary32(t, "Exp2f", Exp2f, ref.Exp2f, xs)
	checkAll32(t, "Exp2f", Exp2f, Exp2, ref.Exp2f)
}

func wantExp2fFlags(x float32) int {
	xf := float64(x)
	switch {
	case math.IsNaN(xf):
		if math.Float32bits(x)&0x400000 == 0 {
			return fpstatus.FPE_INVALID
		}
		return 0
	case math.IsInf(xf, 0):
		return 0
	case math.Trunc(xf) == xf && xf >= -149 && xf <= 127:
		return 0 // an exact finite power of 2, possibly subnormal
	case x >= 128:
		return fpstatus.FPE_OVERFLOW
	case x < -149:
		return fpstatus.FPE_UNDERFLOW
	default:
		return wantRangeFlags32Conv(ref.Exp2fBig(x, 128))
	}
}

func TestExp2fFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(27, 28))
	xs := append([]float32{}, exp2fEdges...)
	for range 1000 {
		xs = append(xs,
			math.Float32frombits(r.Uint32()),
			-160+300*r.Float32(),
			126+3*r.Float32(),
			-150+25*r.Float32(),
			float32(r.IntN(320)-170),
		)
	}
	for _, x := range xs {
		if got, want := flagsOf32(Exp2f, x), wantExp2fFlags(x); got != want {
			t.Errorf("Exp2f(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkExp2f(b *testing.B) {
	r := rand.New(rand.NewPCG(29, 30))
	xs := make([]float32, 4096)
	for i := range xs {
		xs[i] = -30 + 60*r.Float32()
	}
	mathExp2f := func(x float32) float32 { return float32(math.Exp2(float64(x))) }
	for _, f := range []struct {
		name string
		f    func(float32) float32
	}{{"coremath", Exp2f}, {"math", mathExp2f}} {
		b.Run(f.name, func(b *testing.B) {
			s := float32(0)
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink32 = s
		})
	}
}
