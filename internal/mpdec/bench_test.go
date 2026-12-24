package mpdec

import (
	"math/rand"
	"testing"
)

func benchMul(b *testing.B, n int, f func(wk *Work, u, v []uint64) []uint64) {
	r := rand.New(rand.NewSource(1))
	u := randWords(r, n, 1)
	v := randWords(r, n, 1)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f(nil, u, v)
	}
}

func BenchmarkMul(b *testing.B) {
	for _, n := range []int{256, 512, 1024, 2048, 3072, 4096, 8192} {
		b.Run("kar/"+itoa(n), func(b *testing.B) { benchMul(b, n, mulWordsKaratsuba) })
		b.Run("fnt/"+itoa(n), func(b *testing.B) { benchMul(b, n, mulWordsFNT) })
		if n <= 1024 {
			b.Run("base/"+itoa(n), func(b *testing.B) {
				benchMul(b, n, func(wk *Work, u, v []uint64) []uint64 {
					w := make([]uint64, len(u)+len(v))
					baseMul(wk, w, u, v)
					return w
				})
			})
		}
	}
}

func itoa(n int) string { return u64String(uint64(n)) }

func benchUnary(b *testing.B, in string, prec int64, f func(a *Mpd, ctx *Context, st *uint32) Mpd) {
	ctx := Defaultcontext()
	ctx.Prec = prec
	st := uint32(0)
	a := QsetStringExact(in, &st)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st = 0
		f(&a, &ctx, &st)
	}
}

func BenchmarkExp28(b *testing.B)  { benchUnary(b, "1.5", 28, Qexp) }
func BenchmarkLn28(b *testing.B)   { benchUnary(b, "1.5", 28, Qln) }
func BenchmarkSqrt28(b *testing.B) { benchUnary(b, "2", 28, Qsqrt) }
