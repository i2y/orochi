package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// atanh.c has 0x1p-1022 in its code under CORE_MATH_SUPPORT_ERRNO (the test of
	// the underflow that sets errno), which the Go leaves out (doc.go: errno is
	// not set).
	literalExceptions["atanh.go"] = append(literalExceptions["atanh.go"], "-0x1p-1022")
}

// atanhEdges are the inputs at the edges of Atanh's paths and of the range of
// float64, and the exceptional cases of its database.
var atanhEdges = asinhNeg(append([]float64{
	0, 1, 2, 0.5, math.Inf(1), math.NaN(), math.MaxFloat64,
	0x1p-1074, 0x1p-1073, 0x1.fffffffffffffp-1023, 0x1p-1022, 0x1.0000000000001p-1022,
	// the thresholds of the branches
	0x1.d12ed0af1a27fp-27, 0x1p-24, 0x1p-2, 1 - 0x1p-53, 1 - 0x1p-52, 0x1.fffffffffffffp-1,
	0x1.2f67d96be6eafp-9, 0x1.ebf0bfefa727dp-1, 0x1.cc7092205cfafp-10,
	// the database of as_atanh_database and the values of as_atanh_refine's comment
	0x1.2dbb7b1c91363p-2, 0x1.c493dc899e4a5p-2, 0x1.110e96a6c2d96p-2, 0x1.dc3fe1b524821p-2, 0x1.64279e7c7064bp-1,
}, logNeighbors(0x1.d12ed0af1a27fp-27, 0x1p-24, 0x1p-2, 1, 0x1.2dbb7b1c91363p-2, 0x1.c493dc899e4a5p-2, 0x1p-1022)...))

func TestAtanh(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	r := rand.New(rand.NewPCG(71, 72))
	xs := append([]float64{}, atanhEdges...)
	for range n {
		xs = append(xs,
			math.Ldexp(2*r.Float64()-1, -r.IntN(1075)),             // near 0, down to the subnormals
			2*r.Float64()-1,                                        // (-1, 1)
			1-math.Ldexp(r.Float64(), -r.IntN(53)),                 // near 1
			-(1 - math.Ldexp(r.Float64(), -r.IntN(53))),            // near -1
			math.Float64frombits(r.Uint64()),                       // any float64
			-math.Float64frombits(r.Uint64N(0x0010000000000000)),   // subnormal
			(2*r.Float64()-1)*0x1p-2*(1+0x1p-20*(2*r.Float64()-1)), // around 1/4
			1+r.Float64()*8,                                        // the invalid inputs
		)
	}
	checkUnary(t, "Atanh", Atanh, ref.Atanh, xs)
	checkUnary(t, "Atanh on the hard cases", Atanh, ref.Atanh, column(hardCases(t, "binary64", "atanh", 1), 0))
}

func TestAtanhFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(73, 74))
	xs := append([]float64{}, atanhEdges...)
	for range count(2000, 300) {
		xs = append(xs, math.Ldexp(2*r.Float64()-1, -r.IntN(1075)), 2*r.Float64()-1, 1+r.Float64()*8,
			math.Float64frombits(r.Uint64()), math.Float64frombits(r.Uint64N(0x0010000000000000)))
	}
	for _, x := range xs {
		want := 0
		switch {
		case math.IsNaN(x):
			want = logNaNFlags(x)
		case x == 0:
		case math.Abs(x) == 1:
			want = fpstatus.FPE_DIVIDEBYZERO
		case math.Abs(x) > 1:
			want = fpstatus.FPE_INVALID // also +-Inf
		default:
			// underflow for a subnormal result, which is inexact
			want = wantRangeFlags(ref.AtanhBig(x, 128))
		}
		if got := flagsOf(Atanh, x); got != want {
			t.Errorf("Atanh(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Atanh, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Atanh(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkAtanh(b *testing.B) {
	r := rand.New(rand.NewPCG(75, 76))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = 2*r.Float64() - 1
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Atanh}, {"math", math.Atanh}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
