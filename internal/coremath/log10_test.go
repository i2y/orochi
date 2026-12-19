package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// log10Edges are the inputs at the edges of Log10's paths and of the range of
// float64: the powers of 10 that a float64 holds, with their neighbors, whose
// results are exact (the integers 0 to 22), and the other powers of 10.
var log10Edges = func() []float64 {
	xs := []float64{
		0, math.Copysign(0, -1), 1, -1, 2, 0.5, 10, 0.1, math.Inf(1), math.Inf(-1), math.NaN(),
		0x1p-1074, 0x1p-1073, 0x1.fffffffffffffp-1023, 0x1p-1022, 0x1.0000000000001p-1022, math.MaxFloat64,
		-0x1p-1074, -math.MaxFloat64,
		// the path where x > sqrt(2) is divided by 2
		0x1.6a09e667f3bcdp+0, 0x1.6a09e667f3bccp+0,
		// the case where the fast path fails, of CORE-MATH's comments
		0x1.8301ae420f027p+864,
	}
	for k := -30; k <= 330; k++ {
		xs = append(xs, math.Pow(10, float64(k)))
	}
	for k := 0; k <= 22; k++ {
		xs = append(xs, math.Pow10(k))
	}
	return append(xs, logNeighbors(1, 10, 100, 1e22, 1e23, 0x1.6a09e667f3bcdp+0, 0x1p-1022)...)
}()

func TestLog10(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	r := rand.New(rand.NewPCG(21, 22))
	xs := append([]float64{}, log10Edges...)
	for range n {
		xs = append(xs,
			math.Exp(-745+1455*r.Float64()),                         // the whole range
			1+math.Ldexp(2*r.Float64()-1, -r.IntN(53)),              // near 1
			0.5+1.5*r.Float64(),                                     // [0.5, 2)
			math.Abs(math.Float64frombits(r.Uint64())),              // any float64
			math.Float64frombits(r.Uint64N(0x0010000000000000)),     // subnormal
			math.Ldexp(1+r.Float64(), r.IntN(2046)-1022),            // any exponent
			math.Pow10(r.IntN(23))*(1+0x1p-52*float64(r.IntN(5)-2)), // around the powers of 10
		)
	}
	checkUnary(t, "Log10", Log10, ref.Log10, xs)
	checkUnary(t, "Log10 on the hard cases", Log10, ref.Log10, column(hardCases(t, "binary64", "log10", 1), 0))
	// The exact results.
	for k := 0; k <= 22; k++ {
		if got := Log10(math.Pow10(k)); got != float64(k) {
			t.Errorf("Log10(1e%d) = %v, want %d", k, got, k)
		}
	}
}

func TestLog10Flags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(23, 24))
	xs := append([]float64{}, log10Edges...)
	for range count(2000, 300) {
		xs = append(xs, math.Exp(-745+1455*r.Float64()), -math.Exp(-745+1455*r.Float64()),
			math.Float64frombits(r.Uint64()))
	}
	for _, x := range xs {
		want := 0
		switch {
		case math.IsNaN(x):
			want = logNaNFlags(x)
		case x < 0:
			want = fpstatus.FPE_INVALID // also -Inf
		case x == 0:
			want = fpstatus.FPE_DIVIDEBYZERO
		}
		// For x > 0 the result is finite and normal, or exact (an integer), so
		// it raises nothing.
		if got := flagsOf(Log10, x); got != want {
			t.Errorf("Log10(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Log10, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Log10(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkLog10(b *testing.B) {
	r := rand.New(rand.NewPCG(25, 26))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = math.Exp(-20 + 40*r.Float64())
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Log10}, {"math", math.Log10}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
