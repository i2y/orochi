package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// acosEdges are the inputs at the edges of acos's paths and of its domain.
var acosEdges = []float64{
	0, math.Copysign(0, -1), 1, -1, 0.5, math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-1074, -0x1p-1074, 0x1p-1022, 0x1p-54, 0x1p-53, 0x1p-27,
	0x1.cb3b3869747f3p-55, 0x1.cb3b3869747f4p-55, 0x1.cb3b3869747f5p-55, // the end of the path without the cubic term
	0x1.fffffffffffffp-16, 0x1p-15, 0x1.0000000000001p-15, // the end of the path with the cubic term
	0x1.fffffffffffffp-2, 0x1p-1, 0x1.0000000000001p-1, // 0.5
	0x1.fffffffffffffp-1, 0x1.ffffffffffffep-1, 0x1.0000000000001p+0, 0x1.0000000000002p+0, // 1
	math.MaxFloat64, 2, 1e300,
	0x1.3e827a2cd6d51p-1, 0x1.fda6fee396f8p-2, 0x1.7cb54339263fbp-12, 0x1.52f06359672cdp-2, // cases of the comments
	0x1.ffffffffffdc0p-1, 0x1.53ea6c7255e88p-4, 0x1.fd737be914578p-11, 0x1.fffffffffff70p-1, 0x1.390e6939cd1a6p-5, // the exceptional cases
}

func TestAcos(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	r := rand.New(rand.NewPCG(1, 2))
	xs := append([]float64{}, acosEdges...)
	for _, x := range acosEdges {
		xs = append(xs, -x)
	}
	for range n {
		xs = append(xs,
			2*r.Float64()-1,                                                   // the whole domain
			math.Ldexp(2*r.Float64()-1, -r.IntN(64)),                          // near 0
			math.Ldexp(2*r.Float64()-1, -r.IntN(1074)),                        // near 0, subnormals included
			(1-math.Ldexp(r.Float64(), -r.IntN(53)))*float64(1-2*(r.Int()&1)), // near 1
			float64(1-2*(r.Int()&1))*(1+math.Ldexp(r.Float64(), -r.IntN(40))), // just outside the domain
			math.Float64frombits(r.Uint64()),                                  // any float64
			math.Ldexp(2*r.Float64()-1, -15-r.IntN(3)),                        // around 2^-15
		)
	}
	checkUnary(t, "Acos", Acos, ref.Acos, xs)
	checkUnary(t, "Acos on the hard cases", Acos, ref.Acos, column(hardCases(t, "binary64", "acos", 1), 0))
}

func TestAcosFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(3, 4))
	xs := append([]float64{}, acosEdges...)
	for range count(2000, 300) {
		xs = append(xs, 2*r.Float64()-1, math.Ldexp(2*r.Float64()-1, -r.IntN(1074)), math.Float64frombits(r.Uint64()),
			1+2*r.Float64())
	}
	for _, x := range xs {
		for _, x := range []float64{x, -x} {
			// The results are never tiny nor huge: acos(x) is in [0, pi].
			want := 0
			switch {
			case math.IsNaN(x):
				if math.Float64bits(x)&(1<<51) == 0 { // a signaling NaN
					want = fpstatus.FPE_INVALID
				}
			case math.Abs(x) > 1: // also the infinities
				want = fpstatus.FPE_INVALID
			}
			if got := flagsOf(Acos, x); got != want {
				t.Errorf("Acos(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
			}
		}
	}
}

func BenchmarkAcos(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = 2*r.Float64() - 1
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Acos}, {"math", math.Acos}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
