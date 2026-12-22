package coremath

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

// These tests check the 128-bit arithmetic of the two copies of dint.h (log_
// and log10_, which differ only in a prefix and one constant) against math/big,
// including every shift count and the values whose carries cross the two
// halves, as the C compiles them with unsigned __int128.

var two128 = new(big.Int).Lsh(big.NewInt(1), 128)

// u128 is the common form of log_uint128_t and log10_uint128_t.
type logU128 struct{ l, h uint64 }

func (a logU128) big() *big.Int {
	return new(big.Int).Or(new(big.Int).Lsh(new(big.Int).SetUint64(a.h), 64), new(big.Int).SetUint64(a.l))
}

func logU128From(x *big.Int) logU128 {
	x = new(big.Int).Mod(x, two128)
	m64 := new(big.Int).SetUint64(math.MaxUint64)
	return logU128{l: new(big.Int).And(x, m64).Uint64(), h: new(big.Int).Rsh(x, 64).Uint64()}
}

// logDint is the common form of log_dint64_t and log10_dint64_t.
type logDint struct {
	hi, lo uint64
	ex     int64
	sgn    uint64
}

// logDintOps are the operations of one copy of dint.h.
type logDintOps struct {
	name             string
	add, shl, shr    func(a, b logU128, n uint) logU128
	addu, subu       func(a, b logU128) (logU128, int)
	mul64            func(a, b uint64) logU128
	addDint, mulDint func(a, b logDint) logDint
	mulDint2         func(b int64, a logDint) logDint
}

var logDintCopies = []logDintOps{{
	name: "log",
	add: func(a, b logU128, _ uint) logU128 {
		r := log_uint128_t{l: a.l, h: a.h}.add(log_uint128_t{l: b.l, h: b.h})
		return logU128{r.l, r.h}
	},
	shl: func(a, _ logU128, n uint) logU128 {
		r := log_uint128_t{l: a.l, h: a.h}.shl(n)
		return logU128{r.l, r.h}
	},
	shr: func(a, _ logU128, n uint) logU128 {
		r := log_uint128_t{l: a.l, h: a.h}.shr(n)
		return logU128{r.l, r.h}
	},
	addu: func(a, b logU128) (logU128, int) {
		r, c := log_addu_128(log_uint128_t{l: a.l, h: a.h}, log_uint128_t{l: b.l, h: b.h})
		return logU128{r.l, r.h}, c
	},
	subu: func(a, b logU128) (logU128, int) {
		r, c := log_subu_128(log_uint128_t{l: a.l, h: a.h}, log_uint128_t{l: b.l, h: b.h})
		return logU128{r.l, r.h}, c
	},
	mul64: func(a, b uint64) logU128 { r := log_mul64(a, b); return logU128{r.l, r.h} },
	addDint: func(a, b logDint) logDint {
		var r log_dint64_t
		x, y := log_dint64_t(a), log_dint64_t(b)
		log_add_dint(&r, &x, &y)
		return logDint(r)
	},
	mulDint: func(a, b logDint) logDint {
		var r log_dint64_t
		x, y := log_dint64_t(a), log_dint64_t(b)
		log_mul_dint(&r, &x, &y)
		return logDint(r)
	},
	mulDint2: func(b int64, a logDint) logDint {
		var r log_dint64_t
		x := log_dint64_t(a)
		log_mul_dint_2(&r, b, &x)
		return logDint(r)
	},
}, {
	name: "log10",
	add: func(a, b logU128, _ uint) logU128 {
		r := log10_uint128_t{l: a.l, h: a.h}.add(log10_uint128_t{l: b.l, h: b.h})
		return logU128{r.l, r.h}
	},
	shl: func(a, _ logU128, n uint) logU128 {
		r := log10_uint128_t{l: a.l, h: a.h}.shl(n)
		return logU128{r.l, r.h}
	},
	shr: func(a, _ logU128, n uint) logU128 {
		r := log10_uint128_t{l: a.l, h: a.h}.shr(n)
		return logU128{r.l, r.h}
	},
	addu: func(a, b logU128) (logU128, int) {
		r, c := log10_addu_128(log10_uint128_t{l: a.l, h: a.h}, log10_uint128_t{l: b.l, h: b.h})
		return logU128{r.l, r.h}, c
	},
	subu: func(a, b logU128) (logU128, int) {
		r, c := log10_subu_128(log10_uint128_t{l: a.l, h: a.h}, log10_uint128_t{l: b.l, h: b.h})
		return logU128{r.l, r.h}, c
	},
	mul64: func(a, b uint64) logU128 { r := log10_mul64(a, b); return logU128{r.l, r.h} },
	addDint: func(a, b logDint) logDint {
		var r log10_dint64_t
		x, y := log10_dint64_t(a), log10_dint64_t(b)
		log10_add_dint(&r, &x, &y)
		return logDint(r)
	},
	mulDint: func(a, b logDint) logDint {
		var r log10_dint64_t
		x, y := log10_dint64_t(a), log10_dint64_t(b)
		log10_mul_dint(&r, &x, &y)
		return logDint(r)
	},
	mulDint2: func(b int64, a logDint) logDint {
		var r log10_dint64_t
		x := log10_dint64_t(a)
		log10_mul_dint_2(&r, b, &x)
		return logDint(r)
	},
}}

// logU128Values are 128-bit values with carries and borrows across the halves.
func logU128Values(r *rand.Rand, n int) []logU128 {
	edge := []uint64{0, 1, 2, 1 << 63, 1<<63 - 1, 1<<63 + 1, math.MaxUint64, math.MaxUint64 - 1, 0x8000000000000001}
	var vs []logU128
	for _, h := range edge {
		for _, l := range edge {
			vs = append(vs, logU128{l, h})
		}
	}
	for range n {
		vs = append(vs, logU128{r.Uint64(), r.Uint64()}, logU128{r.Uint64() >> r.UintN(64), r.Uint64() >> r.UintN(64)})
	}
	return vs
}

func TestLogDint128(t *testing.T) {
	r := rand.New(rand.NewPCG(41, 42))
	vs := logU128Values(r, 300)
	for _, c := range logDintCopies {
		for i, a := range vs {
			b := vs[(i*7+3)%len(vs)]
			ab, bb := a.big(), b.big()
			if got, want := c.add(a, b, 0), logU128From(new(big.Int).Add(ab, bb)); got != want {
				t.Fatalf("%s: %x + %x = %x, want %x", c.name, a, b, got, want)
			}
			sum, carry := c.addu(a, b)
			full := new(big.Int).Add(ab, bb)
			if want := logU128From(full); sum != want || carry != int(new(big.Int).Rsh(full, 128).Int64()) {
				t.Fatalf("%s: addu(%x, %x) = %x, %d, want %x, %v", c.name, a, b, sum, carry, want, full.Cmp(two128) >= 0)
			}
			diff, under := c.subu(a, b)
			d := new(big.Int).Sub(ab, bb)
			wantUnder := 0
			if d.Sign() < 0 {
				wantUnder = 1
			}
			if want := logU128From(d); diff != want || under != wantUnder {
				t.Fatalf("%s: subu(%x, %x) = %x, %d, want %x, %d", c.name, a, b, diff, under, want, wantUnder)
			}
		}
		for _, a := range vs {
			for n := uint(0); n < 128; n++ {
				if got, want := c.shl(a, a, n), logU128From(new(big.Int).Lsh(a.big(), n)); got != want {
					t.Fatalf("%s: %x << %d = %x, want %x", c.name, a, n, got, want)
				}
				if got, want := c.shr(a, a, n), logU128From(new(big.Int).Rsh(a.big(), n)); got != want {
					t.Fatalf("%s: %x >> %d = %x, want %x", c.name, a, n, got, want)
				}
			}
		}
		for i := range 2000 {
			a, b := vs[i%len(vs)].l, vs[(i*13+5)%len(vs)].h
			if got, want := c.mul64(a, b), logU128From(new(big.Int).Mul(new(big.Int).SetUint64(a), new(big.Int).SetUint64(b))); got != want {
				t.Fatalf("%s: mul64(%x, %x) = %x, want %x", c.name, a, b, got, want)
			}
		}
	}
}

// big returns the value of a dint64_t: (-1)^sgn (hi + lo/2^64) 2^(ex-63), exactly.
func (d logDint) big() *big.Float {
	m := new(big.Int).Or(new(big.Int).Lsh(new(big.Int).SetUint64(d.hi), 64), new(big.Int).SetUint64(d.lo))
	v := new(big.Float).SetPrec(400).SetInt(m)
	v.SetMantExp(v, int(d.ex)-127)
	if d.sgn != 0 {
		v.Neg(v)
	}
	return v
}

// logRelErr returns |got - want| / |want| as a power of 2 (log2), or -Inf if exact.
func logRelErr(got, want *big.Float, scale *big.Float) float64 {
	diff := new(big.Float).SetPrec(400).Sub(got, want)
	if diff.Sign() == 0 {
		return math.Inf(-1)
	}
	return float64(diff.MantExp(nil) - scale.MantExp(nil))
}

func logRandDint(r *rand.Rand, ex int64) logDint {
	d := logDint{hi: r.Uint64() | 1<<63, lo: r.Uint64(), ex: ex, sgn: r.Uint64() & 1}
	switch r.IntN(8) {
	case 0:
		d.lo = 0
	case 1:
		d.lo = math.MaxUint64
	case 2:
		d.hi = math.MaxUint64
	case 3:
		d.hi, d.lo = math.MaxUint64, math.MaxUint64
	case 4:
		d.hi = 1 << 63
	}
	return d
}

func TestLogDintArithmetic(t *testing.T) {
	r := rand.New(rand.NewPCG(43, 44))
	shifts := []int64{0, 1, 2, 3, 62, 63, 64, 65, 66, 100, 126, 127, 128, 129, 200}
	for _, c := range logDintCopies {
		for range 40000 {
			a := logRandDint(r, int64(r.IntN(40)-20))
			// b has the exponent of a, or a smaller one by a shift that crosses
			// the halves.
			sh := shifts[r.IntN(len(shifts))]
			b := logRandDint(r, a.ex-sh)
			if r.IntN(10) == 0 {
				b = logRandDint(r, a.ex+sh)
			}
			if r.IntN(20) == 0 {
				b.hi, b.lo = a.hi, a.lo // equal magnitudes: zero or doubling
			}
			want := new(big.Float).SetPrec(400).Add(a.big(), b.big())
			got := c.addDint(a, b)
			// The error is at most one unit of the 128 bits of the larger operand,
			// whatever the cancellation.
			larger := a
			if b.ex > a.ex {
				larger = b
			}
			smaller := b
			if b.ex > a.ex {
				smaller = a
			}
			if a.ex != b.ex && smaller.hi == math.MaxUint64 && smaller.lo == math.MaxUint64 && larger.ex-smaller.ex <= 128 {
				// The C rounds the shifted operand with B.r += 0x1 & (B.r >> (sh - 1)),
				// which wraps to 0 modulo 2^128 for B = 2^128 - 1: the sum is the
				// larger operand. The tables' values never have 128 bits of ones, and
				// the Go wraps as the C does, so this is the C's result.
				if got != larger {
					t.Fatalf("%s: add(%+v, %+v) = %+v, want the larger operand (the C's wrap of B.r += 1)", c.name, a, b, got)
				}
			} else {
				if e := logRelErr(got.big(), want, larger.big()); e > -126 {
					t.Fatalf("%s: add(%+v, %+v) = %+v, error 2^%v relative to the larger operand", c.name, a, b, got, e)
				}
				if want.Sign() != 0 && got.hi|got.lo != 0 && got.hi>>63 == 0 {
					t.Fatalf("%s: add(%+v, %+v) = %+v is not normalized", c.name, a, b, got)
				}
			}

			wantMul := new(big.Float).SetPrec(400).Mul(a.big(), b.big())
			gotMul := c.mulDint(a, b)
			if e := logRelErr(gotMul.big(), wantMul, wantMul); e > -125 {
				t.Fatalf("%s: mul(%+v, %+v) = %+v, relative error 2^%v", c.name, a, b, gotMul, e)
			}
			if gotMul.hi>>63 == 0 {
				t.Fatalf("%s: mul(%+v, %+v) = %+v is not normalized", c.name, a, b, gotMul)
			}

			k := int64(r.IntN(1<<12)) - 1<<11
			if r.IntN(4) == 0 {
				k = int64(r.IntN(3)) - 1
			}
			wantMul2 := new(big.Float).SetPrec(400).Mul(a.big(), new(big.Float).SetInt64(k))
			gotMul2 := c.mulDint2(k, a)
			if k == 0 {
				if gotMul2.hi|gotMul2.lo != 0 {
					t.Fatalf("%s: mul_2(0, %+v) = %+v, want 0", c.name, a, gotMul2)
				}
				continue
			}
			if e := logRelErr(gotMul2.big(), wantMul2, wantMul2); e > -124 {
				t.Fatalf("%s: mul_2(%d, %+v) = %+v, relative error 2^%v", c.name, k, a, gotMul2, e)
			}
		}
	}
}
