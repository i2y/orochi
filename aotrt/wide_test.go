package aotrt

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

func (w Wide) big() *big.Int {
	b := new(big.Int).Lsh(big.NewInt(w.Hi), 64)
	return b.Add(b, new(big.Int).SetUint64(w.Lo))
}

// TestWide does what the compiler joins with ints of any size too.
func TestWide(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	edges := []int64{0, 1, -1, 2, -2, math.MaxInt64, math.MinInt64, math.MaxInt64 - 1, math.MinInt64 + 1, 1 << 32, -1 << 32, 1<<61 - 1}
	pick := func() int64 {
		if rng.IntN(4) == 0 {
			return edges[rng.IntN(len(edges))]
		}
		return int64(rng.Uint64()) >> rng.IntN(64)
	}
	for range 200000 {
		a, b, c, m, n := pick(), pick(), pick(), pick(), rng.Int64N(64)
		A, B, C := big.NewInt(a), big.NewInt(b), big.NewInt(c)
		product := new(big.Int).Mul(A, B)
		w := WideMul(a, b)
		check := func(what string, got Wide, want *big.Int) {
			t.Helper()
			if got.big().Cmp(want) != 0 {
				t.Fatalf("%s of %d, %d, %d, %d: %v, not %v", what, a, b, c, n, got.big(), want)
			}
			if i, ok := got.Int(); ok != want.IsInt64() || ok && i != want.Int64() {
				t.Fatalf("Int of %v: %d, %v", want, i, ok)
			}
		}
		check("WideInt", WideInt(a), A)
		check("WideMul", w, product)
		check("Add", w.Add(c), new(big.Int).Add(product, C))
		check("Sub", w.Sub(c), new(big.Int).Sub(product, C))
		check("Neg", w.Neg(), new(big.Int).Neg(product))
		check("Lsh", WideInt(a).Lsh(n), new(big.Int).Lsh(A, uint(n)))
		check("Rsh", w.Rsh(n), new(big.Int).Rsh(product, uint(n)))
		check("And", w.And(c), new(big.Int).And(product, C))
		check("Or", w.Or(c), new(big.Int).Or(product, C))
		check("Xor", w.Xor(c), new(big.Int).Xor(product, C))
		if m != 0 {
			M := big.NewInt(m)
			want := new(big.Int).Mod(product, M) // from 0 to |m|-1
			if m < 0 && want.Sign() != 0 {
				want.Add(want, M)
			}
			if got := w.Mod(m); got != want.Int64() {
				t.Fatalf("%d * %d %% %d: %d, not %v", a, b, m, got, want)
			}
		}
	}
}
