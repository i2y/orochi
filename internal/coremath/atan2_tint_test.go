package coremath

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

// The tests of the 192-bit arithmetic of tint.h, against math/big: the shifts
// by every count, and the sums, the products and the quotients with the error
// bounds that the C's comments give, on operands of every size of overlap.

var atan2_tint_mod = new(big.Int).Lsh(big.NewInt(1), 192)

// tintMant returns the 192-bit integer h:m:l of a.
func tintMant(a *atan2_tint_t) *big.Int {
	v := new(big.Int).SetUint64(a.h)
	v.Lsh(v, 64).Or(v, new(big.Int).SetUint64(a.m))
	v.Lsh(v, 64).Or(v, new(big.Int).SetUint64(a.l))
	return v
}

func tintFromMant(v *big.Int) (h, m, l uint64) {
	w := new(big.Int).Set(v)
	mask := new(big.Int).SetUint64(math.MaxUint64)
	l = new(big.Int).And(w, mask).Uint64()
	w.Rsh(w, 64)
	m = new(big.Int).And(w, mask).Uint64()
	w.Rsh(w, 64)
	h = new(big.Int).And(w, mask).Uint64()
	return
}

// tintValue returns the exact value of a.
func tintValue(a *atan2_tint_t) *big.Float {
	f := new(big.Float).SetPrec(1000).SetInt(tintMant(a))
	f.SetMantExp(f, int(a.ex)-192)
	if a.sgn != 0 {
		f.Neg(f)
	}
	return f
}

func randTint(r *rand.Rand, ex int64) atan2_tint_t {
	return atan2_tint_t{h: r.Uint64() | 1<<63, m: r.Uint64(), l: r.Uint64(), ex: ex, sgn: r.Uint64() & 1}
}

// randLimb returns a limb that is often 0, 1, all ones or a power of 2.
func randLimb(r *rand.Rand) uint64 {
	switch r.IntN(6) {
	case 0:
		return 0
	case 1:
		return math.MaxUint64
	case 2:
		return 1 << r.IntN(64)
	case 3:
		return math.MaxUint64 - uint64(r.IntN(3))
	}
	return r.Uint64()
}

func TestAtan2TintShifts(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	mask := new(big.Int).Sub(atan2_tint_mod, big.NewInt(1))
	for range 300 {
		b := atan2_tint_t{h: randLimb(r), m: randLimb(r), l: randLimb(r), ex: 5, sgn: 1}
		for k := 0; k < 200; k++ {
			var a atan2_tint_t
			atan2_rshift(&a, &b, k)
			want := new(big.Int).Rsh(tintMant(&b), uint(k))
			if got := tintMant(&a); got.Cmp(want) != 0 {
				t.Fatalf("rshift(%x:%x:%x, %d) = %x, want %x", b.h, b.m, b.l, k, got, want)
			}
			atan2_lshift(&a, &b, k)
			want = new(big.Int).Lsh(tintMant(&b), uint(k))
			want.And(want, mask)
			if got := tintMant(&a); got.Cmp(want) != 0 {
				t.Fatalf("lshift(%x:%x:%x, %d) = %x, want %x", b.h, b.m, b.l, k, got, want)
			}
		}
	}
}

// tintErr returns |got - want| in units of 2^(ex-192), ex the exponent of got.
func tintErr(got *atan2_tint_t, want *big.Float) float64 {
	d := new(big.Float).SetPrec(1000).Sub(tintValue(got), want)
	d.Abs(d)
	d.SetMantExp(d, 192-int(got.ex))
	f, _ := d.Float64()
	return f
}

func TestAtan2TintMul(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for i := range 20000 {
		a, b := randTint(r, int64(r.IntN(40)-20)), randTint(r, int64(r.IntN(40)-20))
		if i%4 == 0 { // limbs with carries
			a.m, a.l, b.m, b.l = randLimb(r), randLimb(r), randLimb(r), randLimb(r)
		}
		want := new(big.Float).SetPrec(1000).Mul(tintValue(&a), tintValue(&b))
		var p atan2_tint_t
		atan2_mul_tint(&p, &a, &b)
		if p.h>>63 == 0 {
			t.Fatalf("mul(%+v, %+v) = %+v is not normalized", a, b, p)
		}
		if e := tintErr(&p, want); e >= 10 {
			t.Fatalf("mul(%+v, %+v) = %+v, error %g ulps", a, b, p, e)
		}
		// r may be a or b
		q := a
		atan2_mul_tint(&q, &q, &b)
		if q != p {
			t.Fatalf("mul(a, a, b) = %+v, want %+v", q, p)
		}
		q = b
		atan2_mul_tint(&q, &a, &q)
		if q != p {
			t.Fatalf("mul(b, a, b) = %+v, want %+v", q, p)
		}
	}
	// zero
	a := randTint(r, 3)
	var p atan2_tint_t
	atan2_mul_tint(&p, &a, &atan2_ZERO)
	if p.h != 0 || p.m != 0 || p.l != 0 {
		t.Errorf("a * 0 = %+v", p)
	}
}

func TestAtan2TintAdd(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	diffs := []int64{0, 0, 0, 1, 1, 2, 3, 10, 63, 64, 65, 100, 127, 128, 129, 190, 191, 192, 193, 250}
	for i := range 60000 {
		a := randTint(r, int64(r.IntN(40)-20))
		b := randTint(r, a.ex-diffs[r.IntN(len(diffs))])
		if i%3 == 0 { // limbs with carries
			a.m, a.l, b.m, b.l = randLimb(r), randLimb(r), randLimb(r), randLimb(r)
		}
		if i%5 == 0 { // near cancellation, as in the Newton steps and the reduction by pi
			b = a
			b.sgn ^= 1
			b.ex -= int64(r.IntN(2))
			switch r.IntN(3) {
			case 0:
				b.l += uint64(r.IntN(100))
			case 1:
				b.m += uint64(r.IntN(100))
			default:
				b.h += uint64(r.IntN(100))
				b.h |= 1 << 63
			}
		}
		if r.IntN(2) == 0 {
			a, b = b, a
		}
		want := new(big.Float).SetPrec(1000).Add(tintValue(&a), tintValue(&b))
		var s atan2_tint_t
		atan2_add_tint(&s, &a, &b)
		if want.Sign() == 0 {
			if s.h != 0 || s.m != 0 || s.l != 0 {
				t.Fatalf("add(%+v, %+v) = %+v, want 0", a, b, s)
			}
			continue
		}
		if s.h>>63 == 0 {
			t.Fatalf("add(%+v, %+v) = %+v is not normalized", a, b, s)
		}
		if e := tintErr(&s, want); e > 2 {
			t.Fatalf("add(%+v, %+v) = %+v, error %g ulps", a, b, s, e)
		}
		// r may be a or b
		q := a
		atan2_add_tint(&q, &q, &b)
		if q != s {
			t.Fatalf("add(a, a, b) = %+v, want %+v", q, s)
		}
		q = b
		atan2_add_tint(&q, &a, &q)
		if q != s {
			t.Fatalf("add(b, a, b) = %+v, want %+v", q, s)
		}
	}
}

func TestAtan2TintFromTod(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for range 100000 {
		x := math.Float64frombits(r.Uint64())
		if r.IntN(4) == 0 {
			x = math.Float64frombits(r.Uint64() & (1<<63 | 1<<52 - 1)) // subnormal
		}
		if math.IsNaN(x) || math.IsInf(x, 0) || x == 0 {
			continue
		}
		var a atan2_tint_t
		atan2_tint_fromd(&a, x)
		if a.h>>63 == 0 {
			t.Fatalf("fromd(%x) = %+v is not normalized", x, a)
		}
		if v, _ := tintValue(&a).Float64(); v != x || tintValue(&a).Cmp(new(big.Float).SetFloat64(x)) != 0 {
			t.Fatalf("fromd(%x) = %+v is not exact", x, a)
		}
		if got := atan2_tint_tod(&a, 0, 0, 0); got != x {
			t.Fatalf("tod(fromd(%x)) = %x", x, got)
		}
	}
}

// TestAtan2TintTod checks the rounding of tint_tod, with an error bound of 1
// ulp of the low limb (the inputs are far from a midpoint and from a double),
// on the values with every exponent, subnormals and the results that
// overflow or underflow included.
func TestAtan2TintTod(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	for range 100000 {
		a := randTint(r, int64(r.IntN(2300)-1130))
		want, _ := tintValue(&a).Float64() // nearest, ties to even, with the exponent range of float64
		got := atan2_tint_tod(&a, 1, 1, 1)
		if math.Float64bits(got) != math.Float64bits(want) {
			t.Fatalf("tod(%+v) = %x, want %x", a, got, want)
		}
	}
}

func TestAtan2TintDiv(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	for range 30000 {
		x := math.Ldexp(1+r.Float64(), r.IntN(200)-100) * float64(1-2*(r.Int()&1))
		y := math.Ldexp(1+r.Float64(), r.IntN(200)-100) * float64(1-2*(r.Int()&1))
		if r.IntN(10) == 0 {
			y = math.Ldexp(r.Float64(), -1022) // subnormal
		}
		if y == 0 {
			continue
		}
		var q atan2_tint_t
		atan2_div_tint_d(&q, y, x)
		var yt, xt atan2_tint_t
		atan2_tint_fromd(&yt, y)
		atan2_tint_fromd(&xt, x)
		want := new(big.Float).SetPrec(1000).Quo(tintValue(&yt), tintValue(&xt))
		d := new(big.Float).SetPrec(1000).Sub(tintValue(&q), want)
		d.Quo(d, want)
		d.Abs(d)
		// relative error bounded by 2^-185.53
		if d.Sign() != 0 && d.MantExp(nil) > -185 {
			t.Fatalf("div_tint_d(%x, %x) = %+v, relative error 2^%d", y, x, q, d.MantExp(nil))
		}
	}
}
