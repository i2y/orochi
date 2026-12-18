package random

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

// fma32Exact is fma32 in exact arithmetic, rounded once: the reference of TestFMA32.
func fma32Exact(x, y, z float32) float32 {
	a, b, c := float64(x), float64(y), float64(z)
	if math.IsNaN(a) || math.IsNaN(b) || math.IsNaN(c) || math.IsInf(a, 0) || math.IsInf(b, 0) || math.IsInf(c, 0) {
		return float32(a*b + c) // big.Float has no NaN; these are IEEE 754's cases
	}
	r := new(big.Float).SetPrec(2048).SetFloat64(a)
	r.Mul(r, new(big.Float).SetPrec(2048).SetFloat64(b))
	r.Add(r, new(big.Float).SetPrec(2048).SetFloat64(c))
	if r.Sign() == 0 {
		return float32(a*b + c) // the sign of an exact zero, as IEEE 754 gives it
	}
	f, _ := r.Float32()
	return f
}

func TestFMA32(t *testing.T) {
	inf := float32(math.Inf(1))
	nan := float32(math.NaN())
	special := []float32{0, float32(math.Copysign(0, -1)), 1, -1, 0.5, 3, inf, -inf, nan,
		math.MaxFloat32, -math.MaxFloat32, math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32,
		0x1p-126, 0x1.fffffep-127, 1 + 0x1p-23, 1 - 0x1p-24, 0x1p64, 0x1p-64}
	check := func(x, y, z float32) {
		got, want := fma32(x, y, z), fma32Exact(x, y, z)
		if math.Float32bits(got) != math.Float32bits(want) && !(got != got && want != want) {
			t.Fatalf("fma32(%g, %g, %g) = %g (%#x), want %g (%#x)", x, y, z, got, math.Float32bits(got), want, math.Float32bits(want))
		}
	}
	for _, x := range special {
		for _, y := range special {
			for _, z := range special {
				check(x, y, z)
			}
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	n := 1_000_000
	if testing.Short() {
		n = 100_000
	}
	for range n {
		// Any bits, and close cancellations: z near -x*y.
		x, y := math.Float32frombits(r.Uint32()), math.Float32frombits(r.Uint32())
		check(x, y, math.Float32frombits(r.Uint32()))
		x, y = float32(r.NormFloat64()), float32(r.NormFloat64())
		z := -float32(float64(x) * float64(y))
		check(x, y, math.Float32frombits(math.Float32bits(z)+uint32(r.IntN(5))-2))
	}
}

func BenchmarkFMA32(b *testing.B) {
	x, y, z := float32(1.1), float32(2.3), float32(-0.7)
	var s float32
	for range b.N {
		s += fma32(x, y, z)
		x += 1e-7
	}
	_ = s
}
