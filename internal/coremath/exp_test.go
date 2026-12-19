package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// expEdges are the inputs at the edges of exp's paths and of the range of
// float64.
var expEdges = []float64{
	0, math.Copysign(0, -1), 1, -1, 0.5, math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-54, -0x1p-54, 0x1.0000000000001p-54, -0x1.0000000000001p-54, 0x1p-1074, -0x1p-1074,
	math.MaxFloat64, -math.MaxFloat64,
	0x1.62e42fefa39efp+9, 0x1.62e42fefa39fp+9, // the largest finite result, and overflow
	-0x1.6232bdd7abcd2p+9, -0x1.6232bdd7abcd3p+9, // the smallest normal result, and the subnormal path
	-0x1.74385446d71c3p+9, -0x1.74385446d71c4p+9, // 2^-1074 and 0
	-0x1.74910d52d3051p+9, -0x1.74910d52d3052p+9, // the end of the computed path
}

func TestExp(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	r := rand.New(rand.NewPCG(1, 2))
	xs := append([]float64{}, expEdges...)
	for range n {
		xs = append(xs,
			-746+1456*r.Float64(),                               // the whole range
			math.Ldexp(2*r.Float64()-1, -r.IntN(64)),            // near 0
			math.Float64frombits(r.Uint64()),                    // any float64
			0x1.62e42fefa39fp+9*(1+0x1p-20*(2*r.Float64()-1)),   // near overflow
			-0x1.6232bdd7abcd2p+9*(1+0x1p-12*(2*r.Float64()-1)), // near the subnormal results
		)
	}
	checkUnary(t, "Exp", Exp, ref.Exp, xs)
	checkUnary(t, "Exp on the hard cases", Exp, ref.Exp, column(hardCases(t, "binary64", "exp", 1), 0))
}

func TestExpFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(3, 4))
	xs := append([]float64{}, expEdges...)
	for range count(2000, 300) {
		xs = append(xs, -760+1490*r.Float64(), 0x1.62e42fefa39fp+9*(1+0x1p-40*(2*r.Float64()-1)),
			-0x1.6232bdd7abcd2p+9*(1+0x1p-40*(2*r.Float64()-1)))
	}
	for _, x := range xs {
		want := 0
		switch {
		case math.IsNaN(x) || math.IsInf(x, 0) || x == 0:
		case x > 710:
			want = fpstatus.FPE_OVERFLOW
		case x < -760:
			want = fpstatus.FPE_UNDERFLOW
		default:
			want = wantRangeFlags(ref.ExpBig(x, 128))
		}
		if got := flagsOf(Exp, x); got != want {
			t.Errorf("Exp(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Exp, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Exp(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkExp(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = -20 + 40*r.Float64()
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Exp}, {"math", math.Exp}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
