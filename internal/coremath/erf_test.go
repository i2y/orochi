package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// The C's tests of underflow for errno, under CORE_MATH_SUPPORT_ERRNO, which
	// the translation does not set (doc.go): the constant X0 and 0x1p-53.
	literalExceptions["erf.go"] = append(literalExceptions["erf.go"], "-0x1.c5bf891b4ef6ap-1023", "-0x1p-53")
}

// erfEdges are the inputs at the edges of erf's paths and of the range of
// float64.
var erfEdges = []float64{
	0, math.Copysign(0, -1), 1, -1, 0.5, math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-1074, -0x1p-1074, 0x1p-1022, 0x1.c5bf891b4ef6ap-1023, 0x1.c5bf891b4ef69p-1023, 0x1.c5bf891b4ef6bp-1023,
	0x1p-62, 0x1.fffffffffffffp-62, 0x1p-61, 0x1.0000000000001p-61, // the path of tiny x
	0.0625, 0x1.fffffffffffffp-5, 0x1.0000000000001p-4, 0.125, 0x1.fffffffffffffp-4, 0.1875, 3.9375, 4, // the ends of the intervals
	0x1.ffb7b4d67a854p-5,                                             // a case of the comments
	0x1.7afb48dc96626p+2, 0x1.7afb48dc96625p+2, 0x1.7afb48dc96627p+2, // erf rounds to 1 above
	6, 7, 1e10, math.MaxFloat64,
	0x1.a7fbde5c5eb6bp-4, 0x1.ef3067c6cf276p-4, // the first and last cases of the exceptions of the tiny path
	0x1.bc466342a2296p-1, 0x1.589bbd3ae5489p+0, 0x1.f9a4a209ca0e4p+0, 0x1.6c196b0b4ae04p+1, // the exceptions of the accurate path
}

func TestErf(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	r := rand.New(rand.NewPCG(1, 2))
	xs := append([]float64{}, erfEdges...)
	for _, x := range erfEdges {
		xs = append(xs, -x)
	}
	for range n {
		xs = append(xs,
			12*r.Float64()-6,                                                  // the range where erf is not 1
			math.Ldexp(2*r.Float64()-1, -r.IntN(70)),                          // near 0
			math.Ldexp(2*r.Float64()-1, -r.IntN(1074)),                        // near 0, subnormals included
			math.Float64frombits(r.Uint64()),                                  // any float64
			float64(1-2*(r.Int()&1))*(5.8+0.3*r.Float64()),                    // around where erf rounds to 1
			float64(1-2*(r.Int()&1))*math.Ldexp(1+r.Float64(), -62+r.IntN(4)), // around 2^-61
		)
	}
	checkUnary(t, "Erf", Erf, ref.Erf, xs)
	checkUnary(t, "Erf on the hard cases", Erf, ref.Erf, column(hardCases(t, "binary64", "erf", 1), 0))
}

func TestErfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(3, 4))
	xs := append([]float64{}, erfEdges...)
	for range count(2000, 300) {
		xs = append(xs, 12*r.Float64()-6, math.Ldexp(2*r.Float64()-1, -r.IntN(1074)), math.Float64frombits(r.Uint64()))
	}
	for _, x := range xs {
		for _, x := range []float64{x, -x} {
			want := 0
			switch {
			case math.IsNaN(x):
				if math.Float64bits(x)&(1<<51) == 0 { // a signaling NaN
					want = fpstatus.FPE_INVALID
				}
			case math.IsInf(x, 0) || x == 0 || math.Abs(x) > 6:
			default:
				// A result that is 2^-1022 and is below it before rounding raises
				// underflow on ARM (tininess before rounding) and not on x86;
				// wantRangeFlags has the rule after rounding.
				if math.Abs(ref.Erf(x)) == 0x1p-1022 {
					continue
				}
				want = wantRangeFlags(ref.ErfBig(x, 128))
			}
			if got := flagsOf(Erf, x); got != want {
				t.Errorf("Erf(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
			}
		}
	}
}

func BenchmarkErf(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = -6 + 12*r.Float64()
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Erf}, {"math", math.Erf}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
