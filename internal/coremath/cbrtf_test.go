package coremath

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// The C's save and restore of the flags, under CORE_MATH_CHECK_INEXACT, which
	// the translation drops (inexact is not checked: doc.go): the mask of the
	// bits of the result.
	literalExceptions["cbrtf.go"] = append(literalExceptions["cbrtf.go"], "-0x1fffff")
}

// The inputs at the edges of Cbrtf's paths and of the range of float32, and the
// exact cases: the cubes of the integers up to 2^8 (those of float32 with a
// significand of 8 bits or less, which have a cube of 24 bits or less).
var cbrtfEdges = func() []float32 {
	xs := []float32{
		0, float32(math.Copysign(0, -1)), 1, -1, 8, -8, 27, 0.125, math.MaxFloat32, -math.MaxFloat32,
		float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN()), math.Float32frombits(0x7fa00000),
		math.SmallestNonzeroFloat32, 0x1p-126, 0x1.fffffep-127, -0x1p-126, 2, 0.5,
	}
	for k := 1; k <= 256; k++ {
		c := float32(k * k * k)
		xs = append(xs, c, -c, c*0x1p-100, c*0x1p-140, c*0x1p80)
	}
	return xs
}()

func TestCbrtf(t *testing.T) {
	checkAll32(t, "Cbrtf", Cbrtf, Cbrt, ref.Cbrtf)
	checkUnary32(t, "Cbrtf on the edges", Cbrtf, ref.Cbrtf, cbrtfEdges)
	for k := 1; k <= 256; k++ {
		if got, want := Cbrtf(float32(k*k*k)), float32(k); got != want {
			t.Errorf("Cbrtf(%d^3) = %v, want %d", k, got, k)
		}
	}
}

func TestCbrtfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(31, 32))
	xs := append([]float32{}, cbrtfEdges...)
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
		case math.IsInf(float64(x), 0) || x == 0:
		default:
			want = wantRangeFlags32(new(big.Float).SetFloat64(math.Cbrt(float64(x))))
		}
		if got := flagsOf32(Cbrtf, x); got != want {
			t.Errorf("Cbrtf(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkCbrtf(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float32, 4096)
	for i := range xs {
		xs[i] = float32(math.Ldexp(1+r.Float64(), r.IntN(40)-20))
	}
	for _, f := range []struct {
		name string
		f    func(float32) float32
	}{{"coremath", Cbrtf}, {"math", func(x float32) float32 { return float32(math.Cbrt(float64(x))) }}} {
		b.Run(f.name, func(b *testing.B) {
			var s float32
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink32 = s
		})
	}
}
