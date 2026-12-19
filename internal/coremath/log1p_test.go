package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// log1p.c has 0x1p-1022 twice, in its code under CORE_MATH_SUPPORT_ERRNO
	// (the test of the underflow that sets errno), which the Go leaves out
	// (doc.go: errno is not set).
	literalExceptions["log1p.go"] = append(literalExceptions["log1p.go"], "-0x1p-1022", "-0x1p-1022")
}

// log1pEdges are the inputs at the edges of Log1p's paths and of the range of
// float64.
var log1pEdges = append([]float64{
	0, math.Copysign(0, -1), 1, -1, 2, 0.5, -0.5, math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-1074, 0x1p-1073, 0x1.fffffffffffffp-1023, 0x1p-1022, 0x1.0000000000001p-1022, math.MaxFloat64,
	-0x1p-1074, -0x1p-1073, -0x1.fffffffffffffp-1023, -0x1p-1022, -0x1.0000000000001p-1022, -math.MaxFloat64,
	0x1p-53, 0x1p-12, 0x1.19bp-21, 0x1p-4, 0x1p-10, 0x1p53, 0x1p106, 0x1p1023, 0x1.fffffffffffffp1023,
	-0x1p-53, -0x1p-12, -0x1.19bp-21, -0x1p-4, -0x1p-10, -0x1p-53 - 0x1p-106,
	-0x1.fffffffffffffp-1, -1 + 0x1p-53, -1 + 0x1p-52, -0x1.ffp-1, -0x1p-1 - 0x1p-53,
	-2, -1.5, -math.MaxFloat64,
}, append(append(logNeighbors(0x1p-53, 0x1p-12, 0x1.19bp-21, 0x1p-4, 0x1p-10, 0x1p53, 0x1p106, 0x1p1023, 0.5, -0.5, 0x1p-1022),
	logNeighbors(-0x1p-53, -0x1p-12, -0x1.19bp-21, -0x1p-4, -0x1p-10, -0x1p-1022)...),
	// the hardest to round of CORE-MATH's comments (none) and the x with 1+x near a power of 2
	logNeighbors(0x1.6a09e667f3bcdp-1, 0x1.6a09e667f3bcdp+0, 1.0000000000000002, 0x1.7p-1)...)...)

func TestLog1p(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	r := rand.New(rand.NewPCG(31, 32))
	xs := append([]float64{}, log1pEdges...)
	for range n {
		xs = append(xs,
			math.Ldexp(2*r.Float64()-1, -r.IntN(70)),             // near 0
			math.Ldexp(2*r.Float64()-1, -r.IntN(1075)),           // near 0, down to the subnormals
			-1+math.Ldexp(r.Float64(), -r.IntN(53)),              // near -1
			-1+2*r.Float64(),                                     // (-1, 1)
			math.Ldexp(1+r.Float64(), r.IntN(1100)-60),           // positive, any exponent
			math.Float64frombits(r.Uint64()),                     // any float64
			math.Float64frombits(r.Uint64N(0x0010000000000000)),  // subnormal
			-math.Float64frombits(r.Uint64N(0x0010000000000000)), // negative subnormal
			-0x1p-10*(1+0x1p-20*(2*r.Float64()-1))*r.Float64(),   // the threshold of the refine path
			math.Ldexp(1+r.Float64(), r.IntN(10)+1020),           // je near 1022
		)
	}
	checkUnary(t, "Log1p", Log1p, ref.Log1p, xs)
	checkUnary(t, "Log1p on the hard cases", Log1p, ref.Log1p, column(hardCases(t, "binary64", "log1p", 1), 0))
}

func TestLog1pFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(33, 34))
	xs := append([]float64{}, log1pEdges...)
	for range count(2000, 300) {
		xs = append(xs, math.Ldexp(2*r.Float64()-1, -r.IntN(1075)), -1+2*r.Float64(), -1-r.Float64(),
			math.Float64frombits(r.Uint64()), math.Float64frombits(r.Uint64N(0x0010000000000000)))
	}
	// For x = 2^-1022 the C computes fma(|x|, -2^-54, x), a value just below 2^-1022
	// that rounds to 2^-1022: tiny before rounding, and not tiny after. IEEE 754 lets
	// the hardware choose where it detects tininess (x86 after rounding, arm64
	// before), so the flag of this x is that of a product with the same exact
	// value, 2^-1022 (1 - 2^-53) = 2^-1022 - 2^-1075, which rounds to 2^-1022 too.
	tinyBefore := flagsOf(func(z float64) float64 { return float64(z * volatile64(1-0x1p-53)) }, 0x1p-1022) == fpstatus.FPE_UNDERFLOW
	for _, x := range xs {
		want := 0
		switch {
		case math.IsNaN(x):
			want = logNaNFlags(x)
		case math.IsInf(x, 1), x == 0:
			// +Inf and +-0 raise nothing
		case x < -1:
			want = fpstatus.FPE_INVALID // also -Inf
		case x == -1:
			want = fpstatus.FPE_DIVIDEBYZERO
		default:
			want = wantRangeFlags(ref.Log1pBig(x, 128))
			if x == 0x1p-1022 && tinyBefore {
				want = fpstatus.FPE_UNDERFLOW
			}
		}
		if got := flagsOf(Log1p, x); got != want {
			t.Errorf("Log1p(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Log1p, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Log1p(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkLog1p(b *testing.B) {
	r := rand.New(rand.NewPCG(35, 36))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = -0.9 + 20*r.Float64()
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Log1p}, {"math", math.Log1p}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
