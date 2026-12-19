package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// expm1Edges are the inputs at the edges of expm1's paths and of the range of
// float64.
var expm1Edges = []float64{
	0, math.Copysign(0, -1), 1, -1, 0.5, -0.5, 0.25, -0.25, 0x1.fffffffffffffp-3, -0x1.fffffffffffffp-3,
	math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-53, -0x1p-53, 0x1.fffffffffffffp-54, -0x1.fffffffffffffp-54, // the path of |x| < 2^-53
	0x1.0000000000001p-53, -0x1.0000000000001p-53,
	0x1p-1074, -0x1p-1074, 0x1p-1022, -0x1p-1022, 0x1p-1023, -0x1p-1023,
	math.MaxFloat64, -math.MaxFloat64,
	0x1.62e42fefa39efp+9, 0x1.62e42fefa39fp+9, // the largest finite result, and overflow
	-0x1.25e4f7b2737f9p+5, -0x1.25e4f7b2737fap+5, -0x1.25e4f7b2737fbp+5, // the formula near -1
	-0x1.2b708872320e1p+5, -0x1.2b708872320e2p+5, -0x1.2b708872320e3p+5, // -1
	0x1.2p+5, 0x1.4p+5, 0x1.2cp+5, 0x1.7p+5, 0x1.8p+5, 0x1.ap+5, // ie = 53 and 75 in the fast path
}

func init() {
	// The C raises errno for underflow in an #ifdef CORE_MATH_SUPPORT_ERRNO block,
	// which the translation drops (doc.go): its comparisons with 2^52 and
	// 2^-1022 have no Go counterpart.
	literalExceptions["expm1.go"] = append(literalExceptions["expm1.go"], "-0x10000000000000", "-0x1p-1022")
}

func expm1Inputs(n int, seed uint64) []float64 {
	r := rand.New(rand.NewPCG(seed, seed+1))
	xs := append([]float64{}, expm1Edges...)
	for range n {
		xs = append(xs,
			-40+750*r.Float64(),                                // the whole range
			math.Ldexp(2*r.Float64()-1, -r.IntN(64)),           // near 0
			math.Ldexp(2*r.Float64()-1, -r.IntN(1075)),         // down to the subnormals
			math.Float64frombits(r.Uint64()),                   // any float64
			0.25*(2*r.Float64()-1)*(1+0x1p-10*r.Float64()),     // the polynomial path
			0.25*(1+0x1p-20*(2*r.Float64()-1)),                 // the edge of |x| < 0.25
			-0x1.25e4f7b2737fap+5*(1+0x1p-6*(2*r.Float64()-1)), // the end of the fast path for negative x
			0x1.62e42fefa39fp+9*(1+0x1p-20*(2*r.Float64()-1)),  // near overflow
		)
	}
	return xs
}

func TestExpm1(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	checkUnary(t, "Expm1", Expm1, ref.Expm1, expm1Inputs(n, 1))
	checkUnary(t, "Expm1 on the hard cases", Expm1, ref.Expm1, column(hardCases(t, "binary64", "expm1", 1), 0))
}

func TestExpm1Flags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range expm1Inputs(2000, 3) {
		want := 0
		switch {
		case math.IsNaN(x):
			if math.Float64bits(x)&(1<<51) == 0 { // a signaling NaN
				want = fpstatus.FPE_INVALID
			}
		case math.IsInf(x, 0) || x == 0:
		case x >= 0x1.62e42fefa39fp+9:
			want = fpstatus.FPE_OVERFLOW
		case x < -60:
		default:
			want = wantRangeFlags(ref.Expm1Big(x, 128))
		}
		if x == -0x1p-1022 {
			// fma(2^-54, |x|, x) is 2^-1022 (1 - 2^-54), which rounds to -2^-1022:
			// tiny before rounding, not after. Whether it raises underflow depends
			// on where the hardware detects tininess: arm64 raises it, as the C's
			// comment on errno says.
			if got := flagsOf(Expm1, x); got != 0 && got != fpstatus.FPE_UNDERFLOW {
				t.Errorf("Expm1(%x) raised %s, want none or underflow", x, flagNames(got))
			}
			continue
		}
		if got := flagsOf(Expm1, x); got != want {
			t.Errorf("Expm1(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Expm1, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Expm1(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkExpm1(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = -20 + 40*r.Float64()
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Expm1}, {"math", math.Expm1}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
