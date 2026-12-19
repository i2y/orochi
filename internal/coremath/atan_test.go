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
	// the translation does not set (doc.go): two uses of 0x1p-1022.
	literalExceptions["atan.go"] = append(literalExceptions["atan.go"], "-0x1p-1022", "-0x1p-1022")
}

// atanEdges are the inputs at the edges of atan's paths and of the range of
// float64.
var atanEdges = []float64{
	0, math.Copysign(0, -1), 1, -1, 0.5, math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-1074, -0x1p-1074, 0x1p-1022, 0x1.fffffffffffffp-1023, 0x1p-54, 0x1p-28, 0x1p-27, 0x1.fffffffffffffp-28, 0x1.0000000000001p-27,
	0x1.b21c475e6362ap-8, 0x1.b21c475e62629p-8, 0x1.b21c475e6362bp-8, // the end of the small path
	0x1.2ded8e34a9035p+7, 0x1.2ded8e34a9036p+7, 0x1.2ded8e34a9034p+7, // the start of the large path
	0x1.d02967c31cdb5p+53, 0x1.d02967c31cdb4p+53, 0x1.d02967c31cdb6p+53,
	math.MaxFloat64, -math.MaxFloat64, 0x1p1000, 0x1p100,
	0x1.0dc89a3b5501p-7, 0x1.e3fb41d2d226p-8, 0x1.7ba49f739829fp-1, 0x1.a933fe176b375p-3, // the entries of the table of exceptions
	0x1.bb04a79820063p-8, 0x1.cd30a9499618bp-8, 0x1.f44aa37b8e66bp-7, 0x1.fd2ac95e57ef9p-8,
	0x1.6419079bbf601p-6, 0x1.d768804487b07p-3,
}

func TestAtan(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	r := rand.New(rand.NewPCG(1, 2))
	xs := append([]float64{}, atanEdges...)
	for _, x := range atanEdges {
		xs = append(xs, -x)
	}
	for range n {
		xs = append(xs,
			math.Ldexp(2*r.Float64()-1, r.IntN(130)-64),                                                   // from 2^-64 to 2^66
			math.Ldexp(2*r.Float64()-1, -r.IntN(1074)),                                                    // near 0, subnormals included
			math.Float64frombits(r.Uint64()),                                                              // any float64
			(2*r.Float64()-1)*0x1.b21c475e6362ap-8*1.01,                                                   // around the small path
			(2*r.Float64()-1)*0x1.2ded8e34a9035p+7*1.01,                                                   // around the large path
			math.Ldexp(2*r.Float64()-1, -r.IntN(5)-23),                                                    // around 2^-27
			math.Float64frombits(0x3e40000000000000+r.Uint64()%0x20000000000000)*float64(1-2*(r.Int()&1)), // 2^-27 to 2^-14
		)
	}
	checkUnary(t, "Atan", Atan, ref.Atan, xs)
	checkUnary(t, "Atan on the hard cases", Atan, ref.Atan, column(hardCases(t, "binary64", "atan", 1), 0))
}

func TestAtanFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(3, 4))
	xs := append([]float64{}, atanEdges...)
	for range count(2000, 300) {
		xs = append(xs, math.Ldexp(2*r.Float64()-1, -r.IntN(1074)), math.Float64frombits(r.Uint64()),
			math.Ldexp(2*r.Float64()-1, r.IntN(130)-64))
	}
	for _, x := range xs {
		for _, x := range []float64{x, -x} {
			// |x| = 2^-1022 raises underflow on ARM (tininess is detected before
			// rounding) and not on x86 (after rounding): the C's fma gives the
			// hardware's flag, wantRangeFlags the rule after rounding.
			if math.Abs(x) == 0x1p-1022 {
				continue
			}
			want := 0
			switch {
			case math.IsNaN(x):
				if math.Float64bits(x)&(1<<51) == 0 { // a signaling NaN
					want = fpstatus.FPE_INVALID
				}
			case math.IsInf(x, 0) || x == 0:
			default:
				want = wantRangeFlags(ref.AtanBig(x, 128))
			}
			if got := flagsOf(Atan, x); got != want {
				t.Errorf("Atan(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
			}
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Atan, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Atan(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkAtan(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = -20 + 40*r.Float64()
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Atan}, {"math", math.Atan}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
