package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	literalExceptions["cos.go"] = []string{
		// In the C's code under CORE_MATH_SUPPORT_ERRNO, which sets errno
		// (doc.go): the test of an infinity, t.u == 0x7ffull<<52.
		"-0x7ff",
		// The low parts of the four results of exceptions(), h + l, an
		// expression of constants that the C evaluates at run time: the Go
		// writes its value rounded to nearest, h.
		"-0x1.b56666666666cp-143", "-0x1.b56666666667ep-137", "-0x1.b5666666666c4p-131",
		"-0x1.37642666666fdp-127",
	}
}

func TestCos(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	checkUnary(t, "Cos", Cos, ref.Cos, sinCosInputs(11, n))
	checkUnary(t, "Cos on the hard cases", Cos, ref.Cos, column(hardCases(t, "binary64", "cos", 1), 0))

	// The accurate path alone, which the fast paths rarely reach, on random
	// inputs of its range (x >= 2^-27): it rounds correctly too.
	r := rand.New(rand.NewPCG(9, 10))
	var large []float64
	for range n / 4 {
		large = append(large, math.Ldexp(1+r.Float64(), -27+r.IntN(1051)), 2*math.Pi*r.Float64())
	}
	large = append(large, piMultiples(r, n/16)...)
	large = append(large, 0x1.8000000000009p-23, 0x1.8000000000024p-22, 0x1.800000000009p-21, 0x1.20000000000f3p-20)
	for i, x := range large {
		large[i] = max(math.Abs(x), 0x1p-27)
	}
	checkUnary(t, "cos_cos_large_accurate", cos_cos_large_accurate, ref.Cos, large)

	// The NaNs that the C returns: x with its quiet bit set.
	for _, c := range [][2]uint64{
		{0x7ff0000000000000, 0x7ff8000000000000}, {0xfff0000000000000, 0xfff8000000000000},
		{0x7ff0000000000001, 0x7ff8000000000001}, {0xfff8000000000123, 0xfff8000000000123},
	} {
		if got := math.Float64bits(Cos(math.Float64frombits(c[0]))); got != c[1] {
			t.Errorf("Cos(%#x) = %#x, want %#x", c[0], got, c[1])
		}
	}
}

func TestCosFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(13, 14))
	xs := sinCosEdges()
	for range count(2000, 300) {
		xs = append(xs, math.Float64frombits(r.Uint64()), math.Ldexp(2*r.Float64()-1, -1000-r.IntN(80)))
	}
	for _, x := range xs {
		want := 0
		switch {
		case x == 0 || math.IsNaN(x) && !isSignaling(x):
		case math.IsInf(x, 0) || math.IsNaN(x):
			want = fpstatus.FPE_INVALID
		default:
			want = wantRangeFlags(ref.CosBig(x, 128))
		}
		if got := flagsOf(Cos, x); got != want {
			t.Errorf("Cos(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Cos, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Cos(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkCos(b *testing.B) {
	fs := []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Cos}, {"math", math.Cos}}
	b.Run("moderate", func(b *testing.B) { benchmarkUnary(b, fs, sinCosBenchInputs(false)) })
	b.Run("large", func(b *testing.B) { benchmarkUnary(b, fs, sinCosBenchInputs(true)) })
}
