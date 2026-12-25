package mpdec

import (
	"math"
	"math/rand"
	"testing"
)

// sameMpd reports whether the finite numbers a and b have the same parts.
func sameMpd(a, b Mpd) bool {
	return a.Flags == b.Flags && a.Exp == b.Exp && a.Digits == b.Digits && a.Coeff.small == b.Coeff.small && len(a.Coeff.w) == len(b.Coeff.w)
}

// TestWord compares the operations of a Word with those of an Mpd, on
// coefficients around the powers of ten and the limits of a word, and checks that
// each has taken many of the operands and left many.
func TestWord(t *testing.T) {
	r := rand.New(rand.NewSource(20261225))
	word := func(near int64) Word {
		var c uint64
		switch r.Intn(4) {
		case 0:
			c = uint64(r.Intn(1000))
		case 1:
			c = mpdPow10[r.Intn(19)] + uint64(r.Intn(4)) - 2
		case 2:
			c = radix - 1 - uint64(r.Intn(3))
		default:
			c = r.Uint64() % mpdPow10[1+r.Intn(18)]
			c -= c % mpdPow10[r.Intn(4)]
		}
		if c >= radix {
			c = 0
		}
		return Word{uint8(r.Intn(2)) * MPD_NEG, near + int64(r.Intn(24)-12), smallDigits(c), c}
	}
	taken := map[string][2]int{}
	const n = 400000
	for range n {
		ctx := Maxcontext()
		ctx.Traps = 0
		ctx.Prec = []int64{1, 2, 5, 17, 18, 19, 20, 28}[r.Intn(8)]
		ctx.Emin = []int64{0, -5, -30, -999999}[r.Intn(4)]
		ctx.Emax = []int64{0, 5, 30, 999999}[r.Intn(4)]
		ctx.Round = r.Intn(MPD_ROUND_GUARD)
		ctx.Clamp = r.Intn(8) / 7
		near := []int64{0, 0, -5, -30, 20}[r.Intn(5)]
		a, b := word(near), word(near)
		x, y := a.Mpd(), b.Mpd()
		check := func(name string, got Word, status uint32, ok bool, f func(a, b *Mpd, ctx *Context, status *uint32) Mpd) {
			count := taken[name]
			if !ok {
				count[1]++
				taken[name] = count
				return
			}
			count[0]++
			taken[name] = count
			want := uint32(0)
			if w := f(&x, &y, &ctx, &want); !sameMpd(got.Mpd(), w) || status != want {
				t.Fatalf("%s of %v and %v with %+v is %+v, status %#x; want %+v, %#x", name, a, b, ctx, got.Mpd(), status, w, want)
			}
		}
		sum, ok := AddWord(a, b, &ctx)
		check("sum", sum, 0, ok, Qadd)
		product, ok := MulWord(a, b, &ctx)
		check("product", product, 0, ok, Qmul)
		q, status, ok := QuantizeWord(a, b.Exp, &ctx)
		check("quantize", q, status, ok, Qquantize)

		var buf [32]byte
		text, want := string(WordText(a, &buf)), ToSci(&x, true, nil)
		count := taken["text"]
		if text != "" {
			count[0]++
			if text != want {
				t.Fatalf("the text of %v is %q, want %q", a, text, want)
			}
		} else {
			count[1]++
		}
		taken["text"] = count
	}
	for name, count := range taken {
		if count[0] < n/20 || count[1] < n/20 {
			t.Errorf("%s: %d taken, %d left", name, count[0], count[1])
		}
	}
	ctx := Maxcontext()
	for _, x := range []int64{0, 1, -1, 9, 10, -10, 1e18 - 1, 1e18, math.MaxInt64, math.MinInt64, math.MinInt64 + 1} {
		status := uint32(0)
		if got, want := WordI64(x).Mpd(), QsetI64(x, &ctx, &status); !sameMpd(got, want) {
			t.Errorf("WordI64(%d) is %+v, want %+v", x, got, want)
		}
	}
}
