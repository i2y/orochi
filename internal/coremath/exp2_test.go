package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// exp2Edges are the inputs at the edges of exp2's paths and of the range of
// float64.
var exp2Edges = []float64{
	0, math.Copysign(0, -1), 1, -1, 0.5, -0.5, 2, 3, 10, -10, 52, 53, 1023, -1022, -1023, -1074, -1075, -1076,
	math.Inf(1), math.Inf(-1), math.NaN(),
	0x1.71547652b82fep-54, -0x1.71547652b82fep-54, 0x1.71547652b82fdp-54, -0x1.71547652b82fdp-54, // 2^x rounds to 1
	0x1.71547652b82fdp-53, 0x1.71547652b82fep-53, -0x1.71547652b82ffp-54,
	0x1p-1074, -0x1p-1074, 0x1p-1022, -0x1p-1022, 0x1p-60, -0x1p-60,
	math.MaxFloat64, -math.MaxFloat64,
	0x1.fffffffffffffp+9, 0x1p+10, 0x1.0000000000001p+10, // the largest finite result, and overflow
	-0x1.ff8p+9, -0x1.0ccp+10, -0x1.0cbffffffffffp+10, -0x1.0cc0000000001p+10, // the last results, and underflow
	-0x1.fffffffffffffp+9, -0x1.0000000000001p+10, -0x1.ffffffffffffep+9, // around -1024
	-0x1.ff00000000001p+9, -0x1.ffp+9, -0x1.fefffffffffffp+9, // around -1022: the subnormal path
	0x1p-12, 0x1.8p-12, -0x1p-12, 0x1p-13, 0x1.0000000000001p-13, // 4096 x is near an integer
	0x1.fc0ddfffabb51p+6, -0x1.fc0ddfffabb51p+6,
}

func exp2Inputs(n int, seed uint64) []float64 {
	r := rand.New(rand.NewPCG(seed, seed+1))
	xs := append([]float64{}, exp2Edges...)
	for range n {
		x := -1080 + 2110*r.Float64() // the whole range
		xs = append(xs,
			x,
			math.Ldexp(2*r.Float64()-1, -r.IntN(64)), // near 0
			math.Float64frombits(r.Uint64()),         // any float64
			math.Round(x)+math.Ldexp(2*r.Float64()-1, -r.IntN(53)),              // near an integer
			math.Round(x*4096)/4096+math.Ldexp(2*r.Float64()-1, -r.IntN(30)-13), // 4096 x near an integer
			-1022-r.Float64()*53,         // the subnormal results
			1024*(1-0x1p-20*r.Float64()), // near overflow
			float64(r.IntN(2100)-1075),   // integers, the exact results
		)
	}
	return xs
}

func TestExp2(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	checkUnary(t, "Exp2", Exp2, ref.Exp2, exp2Inputs(n, 1))
	checkUnary(t, "Exp2 on the hard cases", Exp2, ref.Exp2, column(hardCases(t, "binary64", "exp2", 1), 0))
}

func TestExp2Flags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range exp2Inputs(2000, 3) {
		want := 0
		switch {
		case math.IsNaN(x):
			if math.Float64bits(x)&(1<<51) == 0 { // a signaling NaN
				want = fpstatus.FPE_INVALID
			}
		case math.IsInf(x, 0) || x == 0:
		case x >= 1024:
			want = fpstatus.FPE_OVERFLOW
		case x <= -1075:
			want = fpstatus.FPE_UNDERFLOW
		case x == math.Trunc(x): // exact, even when subnormal
		default:
			want = wantRangeFlags(ref.Exp2Big(x, 128))
		}
		if got := flagsOf(Exp2, x); got != want {
			t.Errorf("Exp2(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Exp2, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Exp2(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkExp2(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = -20 + 40*r.Float64()
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Exp2}, {"math", math.Exp2}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
