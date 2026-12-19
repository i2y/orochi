package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// 0x1.8p+26 is in the C's code for x86 only (the SSE intrinsics), which has
	// the same constant as the portable code that the translation follows
	// (doc.go). 0x1p-1022 is in the C's code of errno, which is dropped.
	literalExceptions["sinh.go"] = append(literalExceptions["sinh.go"], "-0x1.8p+26", "-0x1p-1022")
}

// hyperbolicInputs are the inputs for sinh, cosh and tanh, which have the
// same paths: the edges are the argument of each function's thresholds.
func hyperbolicInputs(edges []float64, n int, seed uint64) []float64 {
	r := rand.New(rand.NewPCG(seed, seed+1))
	xs := append([]float64{}, edges...)
	for range n {
		x := r.Float64()
		xs = append(xs,
			math.Float64frombits(r.Uint64()),        // any float64
			math.Ldexp(2*x-1, -r.IntN(64)),          // near 0
			math.Ldexp(2*x-1, -r.IntN(1075)),        // down to the subnormals
			-8+16*x,                                 // |x| < 8
			-40+80*x,                                // |x| < 40
			-712+1424*x,                             // the whole range
			0.25*(1+0x1p-20*(2*r.Float64()-1)),      // near 1/4
			5*(1+0x1p-20*(2*r.Float64()-1)),         // near 5
			36.736801*(1+0x1p-10*(2*r.Float64()-1)), // near the path of e^-|x| negligible
			710.4758*(1+0x1p-20*(2*r.Float64()-1)),  // near overflow
			-710.4758*(1+0x1p-20*(2*r.Float64()-1)), // near overflow, negative
		)
	}
	return xs
}

var sinhEdges = []float64{
	0, math.Copysign(0, -1), 1, -1, 0.5, 2, math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-1074, -0x1p-1074, 0x1p-1022, -0x1p-1022, 0x1.fffffffffffffp-1023, 0x1p-60, 0x1p-27, 0x1p-26,
	0x1.7137449123ef6p-26, 0x1.7137449123ef7p-26, 0x1.7137449123ef8p-26, // the polynomial path
	0x1.fffffffffffffp-3, 0.25, 0x1.0000000000001p-2, // 1/4
	5, 0x1.4000000000001p+2, 0x1.3ffffffffffffp+2, 36.7, 0x1.25e4f7b2737f9p+5, 0x1.25e4f7b2737fap+5, 0x1.25e4f7b2737fbp+5,
	31.4, 0x1.f666666666666p+4, 0x1.f666666666667p+4,
	math.MaxFloat64, -math.MaxFloat64, 0x1.633ce8fb9f87cp+9, 0x1.633ce8fb9f87dp+9, 0x1.633ce8fb9f87ep+9, // the largest finite result, and overflow
	-0x1.633ce8fb9f87dp+9, -0x1.633ce8fb9f87ep+9, 710, 711,
	0x1.c13876341b62ep-1, 0x1.4971fd7b64137p+2, 0x1.71c5b3515d069p-8, // the C's comments
}

func TestSinh(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	checkUnary(t, "Sinh", Sinh, ref.Sinh, hyperbolicInputs(sinhEdges, n, 1))
	checkUnary(t, "Sinh on the hard cases", Sinh, ref.Sinh, column(hardCases(t, "binary64", "sinh", 1), 0))
}

func TestSinhFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range hyperbolicInputs(sinhEdges, 2000, 3) {
		want := 0
		switch {
		case math.IsNaN(x):
			if math.Float64bits(x)&(1<<51) == 0 { // a signaling NaN
				want = fpstatus.FPE_INVALID
			}
		case math.IsInf(x, 0) || x == 0:
		case math.Abs(x) > 711:
			want = fpstatus.FPE_OVERFLOW
		default:
			want = wantRangeFlags(ref.SinhBig(x, 128))
		}
		if got := flagsOf(Sinh, x); got != want {
			t.Errorf("Sinh(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Sinh, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Sinh(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func benchmarkHyperbolic(b *testing.B, f, g func(float64) float64) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = -8 + 16*r.Float64()
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", f}, {"math", g}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}

func BenchmarkSinh(b *testing.B) { benchmarkHyperbolic(b, Sinh, math.Sinh) }
