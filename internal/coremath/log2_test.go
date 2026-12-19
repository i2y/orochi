package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// log2Edges are the inputs at the edges of log2's paths and of the range of
// float64.
var log2Edges = []float64{
	0, math.Copysign(0, -1), 1, -1, 2, 0.5, 4, 8, 3, 10, 0x1p52, 0x1p-52, 0x1p1023, 0x1p-1022, 0x1p-1074,
	0x1p-1073, 0x1p-1060, 0x1.8p-1074, 0x1.fffffffffffffp-1, 0x1.0000000000001p+0, 0x1.fffffffffffffp+1023,
	math.Inf(1), math.Inf(-1), math.NaN(), -2, -0x1p-1074, -math.MaxFloat64,
	math.MaxFloat64, math.Nextafter(1, 2), math.Nextafter(1, 0), 0x1.6a09e667f3bcdp+0, 0x1.6a09e667f3bccp+0,
	0x1.6a09e667f3bcdp-1, 0x1.6a09e667f3bcep-1, 0x1.0000000000001p-1022, 0x1.fffffffffffffp-1023,
}

func log2Inputs(n int, seed uint64) []float64 {
	r := rand.New(rand.NewPCG(seed, seed+1))
	xs := append([]float64{}, log2Edges...)
	for k := -1074; k <= 1023; k++ { // every power of 2, which is exact
		xs = append(xs, math.Ldexp(1, k))
	}
	for range n {
		xs = append(xs,
			math.Float64frombits(r.Uint64()),                                          // any float64
			math.Ldexp(1+r.Float64(), r.IntN(2098)-1074),                              // any binade
			1+math.Ldexp(2*r.Float64()-1, -r.IntN(53)),                                // near 1
			math.Ldexp(0.5+r.Float64()/2, 1+r.IntN(4)-2),                              // around 1, the table's range
			math.Ldexp(r.Float64(), -1022-r.IntN(52)),                                 // subnormals
			math.Ldexp(1+math.Ldexp(2*r.Float64()-1, -r.IntN(30)), r.IntN(2098)-1074), // near a power of 2
		)
	}
	return xs
}

func TestLog2(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	checkUnary(t, "Log2", Log2, ref.Log2, log2Inputs(n, 1))
	checkUnary(t, "Log2 on the hard cases", Log2, ref.Log2, column(hardCases(t, "binary64", "log2", 1), 0))
}

func TestLog2Flags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range log2Inputs(2000, 3) {
		want := 0
		switch {
		case math.IsNaN(x):
			if math.Float64bits(x)&(1<<51) == 0 { // a signaling NaN
				want = fpstatus.FPE_INVALID
			}
		case x == 0:
			want = fpstatus.FPE_DIVIDEBYZERO
		case x < 0:
			want = fpstatus.FPE_INVALID
		}
		// The results of the other inputs are neither huge nor tiny: no flag.
		if got := flagsOf(Log2, x); got != want {
			t.Errorf("Log2(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Log2, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Log2(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkLog2(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = math.Ldexp(1+r.Float64(), r.IntN(40)-20)
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Log2}, {"math", math.Log2}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
