package mpdec

import (
	"math/big"
	"math/rand"
	"testing"
)

// randCoeff returns a coefficient with up to maxWords words; words are
// random, or edge values (0, 1, radix-1) to provoke carries and borrows.
func randCoeff(r *rand.Rand, maxWords int) coefficient {
	n := r.Intn(maxWords) + 1
	w := make([]uint64, n)
	mode := r.Intn(5)
	for i := range w {
		switch {
		case mode == 0:
			w[i] = radix - 1
		case mode == 1 && r.Intn(3) == 0:
			w[i] = 0
		case mode == 2 && r.Intn(2) == 0:
			w[i] = radix - 1
		case mode == 3:
			w[i] = uint64(r.Intn(3))
		default:
			w[i] = r.Uint64() % radix
		}
	}
	if w[n-1] == 0 {
		w[n-1] = 1 + uint64(r.Intn(9))
	}
	return coeffFromWords(w)
}

func bigOf(c coefficient) *big.Int {
	x, _ := new(big.Int).SetString(c.String(), 10)
	return x
}

func checkNormalized(t *testing.T, c coefficient) {
	t.Helper()
	if c.w == nil {
		if c.small >= radix {
			t.Fatalf("small word %d >= radix", c.small)
		}
		return
	}
	if len(c.w) < 2 || c.w[len(c.w)-1] == 0 {
		t.Fatalf("not normalized: %v", c.w)
	}
	for _, x := range c.w {
		if x >= radix {
			t.Fatalf("word %d >= radix", x)
		}
	}
}

func TestCoefficientArithmeticAgainstBig(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	sizes := []int{1, 2, 3, 5, 17, 40, 130}
	for iter := 0; iter < 4000; iter++ {
		a := randCoeff(r, sizes[r.Intn(len(sizes))])
		b := randCoeff(r, sizes[r.Intn(len(sizes))])
		ba, bb := bigOf(a), bigOf(b)

		s := addCoeff(a, b)
		checkNormalized(t, s)
		if bigOf(s).Cmp(new(big.Int).Add(ba, bb)) != 0 {
			t.Fatalf("add %s %s", a, b)
		}
		x, y := a, b
		if x.cmp(y) < 0 {
			x, y = y, x
		}
		d := subCoeff(x, y)
		checkNormalized(t, d)
		if bigOf(d).Cmp(new(big.Int).Sub(bigOf(x), bigOf(y))) != 0 {
			t.Fatalf("sub %s %s", x, y)
		}
		p := mulCoeff(a, b)
		checkNormalized(t, p)
		if bigOf(p).Cmp(new(big.Int).Mul(ba, bb)) != 0 {
			t.Fatalf("mul %s %s", a, b)
		}
		if a.cmp(b) != ba.Cmp(bb) {
			t.Fatalf("cmp %s %s", a, b)
		}
		if !b.isZero() {
			q, rem := quoRemCoeff(a, b)
			checkNormalized(t, q)
			checkNormalized(t, rem)
			bq, br := new(big.Int).QuoRem(ba, bb, new(big.Int))
			if bigOf(q).Cmp(bq) != 0 || bigOf(rem).Cmp(br) != 0 {
				t.Fatalf("divmod %s %s", a, b)
			}
		}
		if got := coeffDigits(a); got != int64(len(ba.String())) {
			t.Fatalf("digits %s: %d", a, got)
		}
		if bigOf(coeffFromDigits(a.String())).Cmp(ba) != 0 {
			t.Fatalf("fromDigits %s", a)
		}
		if a.toBig().Cmp(ba) != 0 {
			t.Fatalf("toBig %s", a)
		}
		if bigOf(coeffBig(ba)).Cmp(ba) != 0 {
			t.Fatalf("coeffBig %s", a)
		}
	}
}

func TestCoefficientDivisionStress(t *testing.T) {
	// Divisors with a small top word and quotient estimates at the
	// correction boundaries.
	r := rand.New(rand.NewSource(2))
	for iter := 0; iter < 3000; iter++ {
		nv := 2 + r.Intn(8)
		v := make([]uint64, nv)
		for i := range v {
			switch r.Intn(3) {
			case 0:
				v[i] = radix - 1
			case 1:
				v[i] = uint64(r.Intn(4))
			default:
				v[i] = r.Uint64() % radix
			}
		}
		switch r.Intn(3) {
		case 0:
			v[nv-1] = 1 + uint64(r.Intn(3))
		case 1:
			v[nv-1] = radix/2 + uint64(r.Intn(3))
		default:
			v[nv-1] = radix - 1 - uint64(r.Intn(3))
		}
		nu := nv + r.Intn(10)
		u := make([]uint64, nu)
		for i := range u {
			switch r.Intn(3) {
			case 0:
				u[i] = radix - 1
			case 1:
				u[i] = 0
			default:
				u[i] = r.Uint64() % radix
			}
		}
		u[nu-1] = 1 + uint64(r.Intn(9))
		a, b := coeffFromWords(u), coeffFromWords(v)
		q, rem := quoRemCoeff(a, b)
		bq, br := new(big.Int).QuoRem(bigOf(a), bigOf(b), new(big.Int))
		if bigOf(q).Cmp(bq) != 0 || bigOf(rem).Cmp(br) != 0 {
			t.Fatalf("divmod %s / %s", a, b)
		}
	}
}

func TestCoefficientShifts(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	ten := big.NewInt(10)
	for iter := 0; iter < 4000; iter++ {
		a := randCoeff(r, 1+r.Intn(8))
		ba := bigOf(a)
		n := int64(r.Intn(90))
		l, ok := shiftlCoeff(a, n)
		if !ok {
			t.Fatal("shiftl failed")
		}
		checkNormalized(t, l)
		pw := new(big.Int).Exp(ten, big.NewInt(n), nil)
		if bigOf(l).Cmp(new(big.Int).Mul(ba, pw)) != 0 {
			t.Fatalf("shiftl %s %d", a, n)
		}
		digs := coeffDigits(a)
		m := int64(r.Intn(int(digs) + 3))
		sr, rnd := shiftrCoeff(a, digs, m)
		checkNormalized(t, sr)
		var wq, wr *big.Int
		wq, wr = new(big.Int).QuoRem(ba, new(big.Int).Exp(ten, big.NewInt(m), nil), new(big.Int))
		if m == 0 {
			if bigOf(sr).Cmp(ba) != 0 || rnd != 0 {
				t.Fatalf("shiftr 0")
			}
			continue
		}
		if m > digs {
			if sr.isZero() != true || rnd != 1 {
				t.Fatalf("shiftr beyond %s %d: %d", a, m, rnd)
			}
			continue
		}
		if bigOf(sr).Cmp(wq) != 0 {
			t.Fatalf("shiftr %s %d", a, m)
		}
		// rounding indicator from the discarded digits
		rs := wr.String()
		for int64(len(rs)) < m {
			rs = "0" + rs
		}
		first := uint64(rs[0] - '0')
		rest := false
		for i := 1; i < len(rs); i++ {
			if rs[i] != '0' {
				rest = true
			}
		}
		want := first
		if (first == 0 || first == 5) && rest {
			want++
		}
		if rnd != want {
			t.Fatalf("round indicator %s %d: %d want %d", a, m, rnd, want)
		}
	}
}

func TestCoefficientMisc(t *testing.T) {
	for _, n := range []int64{1, 5, 18, 19, 20, 37, 38, 39, 100} {
		c := coeffNines(n)
		if !c.isAllNines() || coeffDigits(c) != n {
			t.Fatalf("nines %d", n)
		}
		if c.isPow10() {
			t.Fatalf("pow10 nines %d", n)
		}
		p := pow10Coeff(n)
		if !p.isPow10() || coeffDigits(p) != n+1 {
			t.Fatalf("pow10 %d", n)
		}
		if tz := trailingZerosCoeff(p, n+1); tz != n {
			t.Fatalf("trailing zeros %d: %d", n, tz)
		}
		sub := subCoeff(p, coefficient{small: 1})
		if bigOf(sub).Cmp(bigOf(c)) != 0 {
			t.Fatalf("p-1 == nines %d", n)
		}
		if bigOf(c.modPow10(n/2)).Cmp(bigOf(coeffNines(n/2))) != 0 && n/2 > 0 {
			t.Fatalf("modPow10 %d", n)
		}
	}
	a := coeffFromDigits("100000000000000000000000000000000000012345")
	if a.digitAt(0) != 5 || a.digitAt(4) != 1 || a.digitAt(41) != 1 || a.digitAt(50) != 0 {
		t.Fatal("digitAt")
	}
	if !a.nonzeroBelow(5) || a.nonzeroBelow(0) {
		t.Fatal("nonzeroBelow")
	}
	if coeffSmall(18446744073709551615).String() != "18446744073709551615" {
		t.Fatal("coeffSmall max")
	}
}
