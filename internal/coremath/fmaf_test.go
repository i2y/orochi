package coremath

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

// TestFmaf32 checks fmaf32 against math/big on values whose sum is hard: of
// different exponents, cancelling, subnormal, and near the midpoints.
func TestFmaf32(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	rf := func() float32 {
		switch r.IntN(4) {
		case 0:
			return math.Float32frombits(r.Uint32())
		case 1:
			return float32(math.Ldexp(2*r.Float64()-1, r.IntN(60)-30))
		case 2:
			return math.Float32frombits(r.Uint32() & 0x807fffff) // subnormal
		}
		return float32(math.Ldexp(r.Float64(), -r.IntN(160)))
	}
	n := 300000
	if testing.Short() {
		n = 30000
	}
	for range n {
		x, y, z := rf(), rf(), rf()
		if r.IntN(3) == 0 { // make z cancel the product
			z = -float32(float64(x) * float64(y))
			if r.IntN(2) == 0 {
				z = math.Nextafter32(z, 0)
			}
		}
		if math.IsNaN(float64(x)) || math.IsNaN(float64(y)) || math.IsNaN(float64(z)) ||
			math.IsInf(float64(x), 0) || math.IsInf(float64(y), 0) || math.IsInf(float64(z), 0) {
			continue
		}
		v := new(big.Float).SetPrec(300).Mul(big.NewFloat(float64(x)), big.NewFloat(float64(y)))
		v.Add(v, big.NewFloat(float64(z)))
		want, _ := v.Float32()
		if v.Sign() == 0 {
			want = float32(float64(x)*float64(y) + float64(z)) // the sign of an exact zero
		}
		if got := fmaf32(x, y, z); !sameFloat32(got, want) {
			t.Fatalf("fmaf32(%x, %x, %x) = %x, want %x", x, y, z, got, want)
		}
	}
}

// TestFmaf32Special checks the infinities, the NaNs and the overflow.
func TestFmaf32Special(t *testing.T) {
	inf, nan := fmaf_inf32(), float32(math.NaN())
	for _, c := range []struct{ x, y, z, want float32 }{
		{inf, 2, 1, inf}, {inf, -2, 1, -inf}, {2, 3, inf, inf}, {inf, 0, 1, nan}, {inf, 1, -inf, nan},
		{nan, 1, 1, nan}, {1, 1, nan, nan}, {math.MaxFloat32, 2, 0, inf}, {math.MaxFloat32, 2, -math.MaxFloat32, math.MaxFloat32},
	} {
		if got := fmaf32(c.x, c.y, c.z); !sameFloat32(got, c.want) {
			t.Errorf("fmaf32(%v, %v, %v) = %v, want %v", c.x, c.y, c.z, got, c.want)
		}
	}
}

func fmaf_inf32() float32 { return float32(math.Inf(1)) }
