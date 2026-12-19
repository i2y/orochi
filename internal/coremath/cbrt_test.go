package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// The C's code for the directed rounding modes (rm > 0), which the
	// translation drops (doc.go): the list wlist of its hard cases and the
	// 0x1p-52 that it adds to them, and the constants 0x100 and 0x200 of the
	// code that reads the rounding mode from the MXCSR of Windows.
	literalExceptions["cbrt.go"] = append(literalExceptions["cbrt.go"],
		"-0x1.0a2014f62987cp+01", "-0x1.1236160ba9b93p+00", "-0x1.23115e657e49cp+00", "-0x1.388fb44cdcf5ap+00",
		"-0x1.3a9ccd7f022dbp+00", "-0x1.46bcbf47dc1e8p+00", "-0x1.7845d2faac6fep+00", "-0x1.95decfec9c904p+00",
		"-0x1.a6bb8c803147bp+02", "-0x1.ac8538a031cbdp+02", "-0x1.d1ef81cbbbe71p+00", "-0x1.e05335a6401dep+00",
		"-0x1.e281d87098de8p+00", "-0x1.fe18a044a5501p+01", "-0x1p-52", "-0x100", "-0x200")
}

// cbrtEdges are the inputs at the edges of cbrt's paths and of the range of
// float64.
var cbrtEdges = []float64{
	0, math.Copysign(0, -1), 1, -1, 8, -8, 27, -27, 64, 125, 0.125, 1000, 1e6, 0x1p3, 0x1p30, 0x1p-30, 0x1p-1074,
	0x1p-1022, -0x1p-1022, 0x1.fffffffffffffp-1023, 0x1p-1073, math.MaxFloat64, -math.MaxFloat64,
	math.Inf(1), math.Inf(-1), math.NaN(), 2, -2, 3, 0.5, 0.1,
	math.Nextafter(1, 2), math.Nextafter(1, 0), math.Nextafter(8, 9), math.Nextafter(8, 0), math.Nextafter(27, 28),
	0x1.9b78223aa307cp+1, 0x1.a202bfc89ddffp+2, -0x1.9b78223aa307cp+1, -0x1.a202bfc89ddffp+2, // the C's special cases
}

func cbrtInputs(n int, seed uint64) []float64 {
	r := rand.New(rand.NewPCG(seed, seed+1))
	xs := append([]float64{}, cbrtEdges...)
	for k := 1; k < 1000; k++ { // the cubes, exact
		c := float64(k)
		xs = append(xs, c*c*c, -c*c*c, c*c*c*0x1p-300, c*c*c*0x1p600)
	}
	for j := 1; j <= 1000; j++ { // subnormal and near-subnormal cubes, exact
		c := float64(j)
		xs = append(xs, c*c*c*0x1p-1074, -c*c*c*0x1p-1074, c*c*c*0x1p-1040, c*c*c*0x1p-1022)
	}
	for range n {
		xs = append(xs,
			math.Float64frombits(r.Uint64()),              // any float64
			1+7*r.Float64(),                               // [1, 8)
			math.Ldexp(1+r.Float64(), r.IntN(2098)-1074),  // any binade
			math.Ldexp(r.Float64(), -1022-r.IntN(52)),     // subnormals
			-math.Ldexp(1+r.Float64(), r.IntN(2098)-1074), // negative
			math.Cbrt(1+7*r.Float64()),                    // around a cube root
		)
		c := math.Ldexp(1+r.Float64(), r.IntN(300)-150) // the cube of a float64 near the cube, rounded
		xs = append(xs, c*c*c, math.Nextafter(c*c*c, 0), math.Nextafter(c*c*c, math.Inf(1)))
	}
	return xs
}

func TestCbrt(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	checkUnary(t, "Cbrt", Cbrt, ref.Cbrt, cbrtInputs(n, 1))
	checkUnary(t, "Cbrt on the hard cases", Cbrt, ref.Cbrt, column(hardCases(t, "binary64", "cbrt", 1), 0))
}

func TestCbrtFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range cbrtInputs(2000, 3) {
		want := 0
		if math.IsNaN(x) && math.Float64bits(x)&(1<<51) == 0 { // a signaling NaN
			want = fpstatus.FPE_INVALID
		}
		// No other input raises overflow, underflow, invalid or divide-by-zero.
		if got := flagsOf(Cbrt, x); got != want {
			t.Errorf("Cbrt(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Cbrt, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Cbrt(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkCbrt(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = math.Ldexp(1+r.Float64(), r.IntN(40)-20)
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Cbrt}, {"math", math.Cbrt}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
