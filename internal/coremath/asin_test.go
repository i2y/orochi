package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// The C's test of underflow for errno, under CORE_MATH_SUPPORT_ERRNO, which
	// the translation does not set (doc.go).
	literalExceptions["asin.go"] = append(literalExceptions["asin.go"], "-0x1p-1022")
}

// asinEdges are the inputs at the edges of asin's paths and of its domain.
var asinEdges = []float64{
	0, math.Copysign(0, -1), 1, -1, 0.5, math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-1074, -0x1p-1074, 0x1p-1022, 0x1p-54, 0x1p-27,
	0x1.7137449123ef5p-26, 0x1.7137449123ef6p-26, 0x1.7137449123ef7p-26, // the end of the path where asin(x) rounds to x
	0x1.fffffffffffffp-2, 0x1p-1, 0x1.0000000000001p-1, // 0.5
	0x1.fffffffffffffp-1, 0x1.ffffffffffffep-1, 0x1.0000000000001p+0, 0x1.0000000000002p+0, // 1
	math.MaxFloat64, 2, 1e300,
	0x1.3f47056fc030ap-1, 0x1.e4bf4521f41acp-2, 0x1.c373ff4aad79bp-14, 0x1.da4e0e6c717a5p-2, // cases of the comments
	0x1.d12ed0af1a27ep-26, 0x1.51c4b960778f5p-23, 0x1.e9950730c4696p-2, 0x1.ceee68154d1c9p-2, // entries of the table of exceptions
}

func TestAsin(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	r := rand.New(rand.NewPCG(1, 2))
	xs := append([]float64{}, asinEdges...)
	for _, x := range asinEdges {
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
			(2*r.Float64()-1)*0x1p-24,                                         // around the path where asin(x) rounds to x
		)
	}
	checkUnary(t, "Asin", Asin, ref.Asin, xs)
	checkUnary(t, "Asin on the hard cases", Asin, ref.Asin, column(hardCases(t, "binary64", "asin", 1), 0))
}

func TestAsinFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(3, 4))
	xs := append([]float64{}, asinEdges...)
	for range count(2000, 300) {
		xs = append(xs, 2*r.Float64()-1, math.Ldexp(2*r.Float64()-1, -r.IntN(1074)), math.Float64frombits(r.Uint64()),
			1+2*r.Float64())
	}
	for _, x := range xs {
		for _, x := range []float64{x, -x} {
			want := 0
			switch {
			case math.IsNaN(x):
				if math.Float64bits(x)&(1<<51) == 0 { // a signaling NaN
					want = fpstatus.FPE_INVALID
				}
			case math.Abs(x) > 1: // also the infinities
				want = fpstatus.FPE_INVALID
			case math.Abs(x) == 1 || x == 0:
			default:
				want = wantRangeFlags(ref.AsinBig(x, 128))
			}
			if got := flagsOf(Asin, x); got != want {
				t.Errorf("Asin(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
			}
		}
	}
}

func BenchmarkAsin(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = 2*r.Float64() - 1
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Asin}, {"math", math.Asin}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
