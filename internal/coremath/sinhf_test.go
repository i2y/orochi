package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// sinhf.c has 0x1p-126 in its code under CORE_MATH_SUPPORT_ERRNO (the test of
	// the underflow that sets errno), which the Go leaves out (doc.go: errno is
	// not set).
	literalExceptions["sinhf.go"] = append(literalExceptions["sinhf.go"], "-0x1p-126")
}

// hyperfInputs are the inputs for the flag tests of the float32 functions
// sinhf, coshf, tanhf, asinhf, acoshf and atanhf: the edges given, and n of
// each kind of float32 at random.
func hyperfInputs(edges []float32, n int, seed uint64) []float32 {
	r := rand.New(rand.NewPCG(seed, seed+1))
	xs := append([]float32{}, edges...)
	for range n {
		xs = append(xs,
			math.Float32frombits(r.Uint32()),                   // any float32
			float32(math.Ldexp(2*r.Float64()-1, -r.IntN(151))), // near 0, down to the subnormals
			float32(-1+2*r.Float64()),                          // (-1, 1)
			float32(-8+16*r.Float64()),                         // |x| < 8
			float32(-100+200*r.Float64()),                      // up to overflow
			float32(89.4*(1+0x1p-10*(2*r.Float64()-1))),        // near overflow
			float32(-89.4*(1+0x1p-10*(2*r.Float64()-1))),       // near overflow, negative
			float32(1+8*r.Float64()),                           // 1 to 9
			float32(1+0x1p-15*r.Float64()),                     // near 1
			float32(0.125*(1+0x1p-10*(2*r.Float64()-1))),       // near 1/8
		)
	}
	return xs
}

// hyperfNaNFlags is the flags that a NaN raises in an operation: invalid when it
// is signaling, which has the leading bit of its mantissa clear.
func hyperfNaNFlags(x float32) int {
	if math.Float32bits(x)&(1<<22) == 0 {
		return fpstatus.FPE_INVALID
	}
	return 0
}

// hyperfCheckFlags checks the flags that f raises for each x of xs against
// want(x).
func hyperfCheckFlags(t *testing.T, name string, f func(float32) float32, want func(x float32) int, xs []float32) {
	t.Helper()
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range xs {
		if got, w := flagsOf32(f, x), want(x); got != w {
			t.Errorf("%s(%x) raised %s, want %s", name, x, flagNames(got), flagNames(w))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float32frombits(0x7fa00000)
	if got := flagsOf32(f, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("%s(sNaN) raised %s, want invalid", name, flagNames(got))
	}
}

// hyperfBenchmark compares f with g, a function of float64 such as Go's, on 4096
// float32s of [lo, hi).
func hyperfBenchmark(b *testing.B, f func(float32) float32, g func(float64) float64, lo, hi float32) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float32, 4096)
	for i := range xs {
		xs[i] = lo + (hi-lo)*float32(r.Float64())
	}
	b.Run("coremath", func(b *testing.B) {
		s := float32(0)
		for i := 0; b.Loop(); i++ {
			s += f(xs[i&4095])
		}
		fenvSink32 = s
	})
	b.Run("math", func(b *testing.B) {
		s := float32(0)
		for i := 0; b.Loop(); i++ {
			s += float32(g(float64(xs[i&4095])))
		}
		fenvSink32 = s
	})
}

var sinhfEdges = []float32{
	0, float32(math.Copysign(0, -1)), 1, -1, 0.5, 2, float32(math.Inf(1)), float32(math.Inf(-1)), math.Float32frombits(0x7fc00000),
	math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32, 0x1p-126, -0x1p-126, 0x1.fffffcp-127, -0x1.fffffcp-127,
	0x1p-25, 0x1p-24, 0x1.fffffep-25, 0x1.000002p-24, // |x| < 0x1p-24
	0x1.250bfep-11, 0x1.250bffp-11, 0x1.250bfdp-11, // the exceptional case, and its neighbours
	0.125, 0x1.fffffep-4, 0x1.000002p-3,
	0x1.65a9f8p+6, 0x1.65a9fap+6, 0x1.65a9f6p+6, // the largest finite result and overflow
	-0x1.65a9f8p+6, -0x1.65a9fap+6, 89, 90,
	math.MaxFloat32, -math.MaxFloat32,
}

func TestSinhf(t *testing.T) {
	checkAll32(t, "Sinhf", Sinhf, Sinh, ref.Sinhf)
}

func TestSinhfFlags(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	hyperfCheckFlags(t, "Sinhf", Sinhf, func(x float32) int {
		d := float64(x)
		switch {
		case x != x:
			return hyperfNaNFlags(x)
		case math.IsInf(d, 0) || x == 0:
			return 0
		case math.Abs(d) > 100:
			return fpstatus.FPE_OVERFLOW
		}
		return wantRangeFlags32(ref.SinhBig(d, 128))
	}, hyperfInputs(sinhfEdges, n, 21))
}

func BenchmarkSinhf(b *testing.B) { hyperfBenchmark(b, Sinhf, math.Sinh, -8, 8) }

// hyperfNeighbors returns the float32s with the bit patterns given and their
// neighbours, and the negatives of all of them.
func hyperfNeighbors(patterns ...uint32) []float32 {
	var xs []float32
	for _, p := range patterns {
		for _, b := range []uint32{p - 1, p, p + 1} {
			x := math.Float32frombits(b)
			xs = append(xs, x, -x)
		}
	}
	return xs
}

// hyperfStandardEdges are the edges that every float32 function has.
var hyperfStandardEdges = []float32{
	0, float32(math.Copysign(0, -1)), 1, -1, 0.5, -0.5, 2, float32(math.Inf(1)), float32(math.Inf(-1)),
	math.Float32frombits(0x7fc00000), math.Float32frombits(0xffc00000),
	math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32, 0x1p-126, -0x1p-126, 0x1.fffffcp-127, -0x1.fffffcp-127,
	math.MaxFloat32, -math.MaxFloat32,
}
