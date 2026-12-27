package aotrt

import (
	"math"
	"math/big"
	"math/rand"
	"testing"
)

func TestMulIntWide(t *testing.T) {
	vals := []int64{0, 1, -1, 2, -2, 3, 1 << 31, -1 << 31, 1<<31 - 1, -1<<31 - 1, 1 << 32, -1 << 32, 3037000499, 3037000500, -3037000500, math.MaxInt64, math.MinInt64, math.MaxInt64 - 1, math.MinInt64 + 1, 1 << 62, -1 << 62}
	for range 4000 {
		vals = append(vals, int64(rand.Uint64())>>(rand.Intn(64)))
	}
	n, over := 0, 0
	for _, a := range vals {
		for _, b := range vals {
			p := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
			r, ok := MulInt(a, b)
			if ok != p.IsInt64() || ok && r != p.Int64() {
				t.Fatalf("%d * %d = %d, %t; want %s", a, b, r, ok, p)
			}
			n++
			if !ok {
				over++
			}
		}
	}
	t.Log(n, "products,", over, "too wide")
}
