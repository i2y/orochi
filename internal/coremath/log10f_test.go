package coremath

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// The inputs at the edges of Log10f's paths and of the range of float32: the
// powers of 10 that a float32 holds (10^0 to 10^10, whose results are the exact
// integers 0 to 10) with their neighbors, and the other powers of 10.
var log10fEdges = func() []float32 {
	xs := []float32{
		0, float32(math.Copysign(0, -1)), 1, -1, 2, 0.5, 10, 0.1, float32(math.Inf(1)), float32(math.Inf(-1)),
		float32(math.NaN()), math.Float32frombits(0x7fa00000), math.Float32frombits(0xffc00000),
		math.SmallestNonzeroFloat32, 0x1p-148, 0x1.fffffep-127, 0x1p-126, 0x1.000002p-126, math.MaxFloat32, -math.MaxFloat32,
		-math.SmallestNonzeroFloat32,
	}
	for k := -45; k <= 38; k++ {
		x := float32(math.Pow10(k))
		xs = append(xs, x, math.Nextafter32(x, 0), math.Nextafter32(x, math.MaxFloat32))
	}
	for k := 0; k <= 10; k++ {
		xs = append(xs, float32(math.Pow10(k)))
	}
	return xs
}()

func TestLog10f(t *testing.T) {
	checkAll32(t, "Log10f", Log10f, Log10, ref.Log10f)
	checkUnary32(t, "Log10f on the edges", Log10f, ref.Log10f, log10fEdges)
	// The exact results.
	for k := 0; k <= 10; k++ {
		if got := Log10f(float32(math.Pow10(k))); got != float32(k) {
			t.Errorf("Log10f(1e%d) = %v, want %d", k, got, k)
		}
	}
}

func TestLog10fFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(33, 34))
	xs := append([]float32{}, log10fEdges...)
	for range 100000 {
		xs = append(xs, math.Float32frombits(r.Uint32()))
	}
	for _, x := range xs {
		want := 0
		switch {
		case x != x:
			if math.Float32bits(x)&(1<<22) == 0 { // a signaling NaN
				want = fpstatus.FPE_INVALID
			}
		case x == 0:
			want = fpstatus.FPE_DIVIDEBYZERO
		case x < 0:
			want = fpstatus.FPE_INVALID
		case math.IsInf(float64(x), 1):
		default:
			// The result is finite and normal, or exact, so it raises neither
			// overflow nor underflow.
			want = wantRangeFlags32(new(big.Float).SetFloat64(math.Log10(float64(x))))
		}
		if got := flagsOf32(Log10f, x); got != want {
			t.Errorf("Log10f(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkLog10f(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float32, 4096)
	for i := range xs {
		xs[i] = float32(math.Exp(-80 + 160*r.Float64()))
	}
	for _, f := range []struct {
		name string
		f    func(float32) float32
	}{{"coremath", Log10f}, {"math", func(x float32) float32 { return float32(math.Log10(float64(x))) }}} {
		b.Run(f.name, func(b *testing.B) {
			var s float32
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink32 = s
		})
	}
}
