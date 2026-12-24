package mpdec

import (
	"math/big"
	"math/rand"
	"strconv"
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

		s := addCoeff(nil, a, b)
		checkNormalized(t, s)
		if bigOf(s).Cmp(new(big.Int).Add(ba, bb)) != 0 {
			t.Fatalf("add %s %s", a, b)
		}
		x, y := a, b
		if x.cmp(y) < 0 {
			x, y = y, x
		}
		d := subCoeff(nil, x, y)
		checkNormalized(t, d)
		if bigOf(d).Cmp(new(big.Int).Sub(bigOf(x), bigOf(y))) != 0 {
			t.Fatalf("sub %s %s", x, y)
		}
		p := mulCoeff(nil, a, b)
		checkNormalized(t, p)
		if bigOf(p).Cmp(new(big.Int).Mul(ba, bb)) != 0 {
			t.Fatalf("mul %s %s", a, b)
		}
		if a.cmp(b) != ba.Cmp(bb) {
			t.Fatalf("cmp %s %s", a, b)
		}
		if !b.isZero() {
			q, rem := quoRemCoeff(nil, a, b)
			checkNormalized(t, q)
			checkNormalized(t, rem)
			bq, br := new(big.Int).QuoRem(ba, bb, new(big.Int))
			if bigOf(q).Cmp(bq) != 0 || bigOf(rem).Cmp(br) != 0 {
				t.Fatalf("divmod %s %s", a, b)
			}
			if quo, exact := quoCoeff(nil, a, b); quo.cmp(q) != 0 || exact != rem.isZero() {
				t.Fatalf("quotient %s %s", a, b)
			}
		}
		if got := coeffDigits(a); got != int64(len(ba.String())) {
			t.Fatalf("digits %s: %d", a, got)
		}
		if bigOf(coeffFromDigits(nil, a.String())).Cmp(ba) != 0 {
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

// TestTwoWordProducts: the products of two words by two, with the carries of
// the largest words.
func TestTwoWordProducts(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	words := []uint64{0, 1, 2, radix / 2, radix/2 + 1, 1 << 63, radix - 2, radix - 1}
	word := func() uint64 {
		if r.Intn(3) == 0 {
			return r.Uint64() % radix
		}
		return words[r.Intn(len(words))]
	}
	for range 200000 {
		a := coefficient{w: []uint64{word(), max(word(), 1)}}
		b := coefficient{w: []uint64{word(), max(word(), 1)}}
		p := mulCoeff(nil, a, b)
		checkNormalized(t, p)
		if p.toBig().Cmp(new(big.Int).Mul(a.toBig(), b.toBig())) != 0 {
			t.Fatalf("mul %s %s", a, b)
		}
	}
}

// TestTwoWordQuotients: the quotients and remainders of two words by two, with
// remainders of 0, 1 and one less than the divisor, and divisors below 2**64.
func TestTwoWordQuotients(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	one, limit := big.NewInt(1), new(big.Int).Exp(big.NewInt(10), big.NewInt(38), nil)
	words := []uint64{0, 1, 2, radix / 2, radix/2 + 1, 1 << 63, radix - 2, radix - 1}
	word := func() uint64 {
		switch r.Intn(4) {
		case 0:
			return words[r.Intn(len(words))]
		case 1:
			return r.Uint64() >> (1 + r.Intn(63))
		}
		return r.Uint64() % radix
	}
	below := func(n *big.Int) *big.Int { // a random number of any size up to n - 1
		x := new(big.Int).Rand(r, n)
		return x.Rsh(x, uint(r.Intn(n.BitLen()+1)))
	}
	for range 200000 {
		b := coefficient{w: []uint64{word(), max(word(), 1)}}
		bb := b.toBig()
		most := new(big.Int).Quo(new(big.Int).Sub(limit, one), bb)
		quo := below(new(big.Int).Add(most, one))
		if r.Intn(4) == 0 {
			quo = most
		}
		rem := below(bb)
		switch r.Intn(4) {
		case 0:
			rem = big.NewInt(int64(r.Intn(2)))
		case 1:
			rem = new(big.Int).Sub(bb, one)
		}
		ba := new(big.Int).Mul(quo, bb)
		if ba.Add(ba, rem); ba.Cmp(limit) >= 0 {
			ba.Sub(limit, one)
			quo, rem = new(big.Int).QuoRem(ba, bb, new(big.Int))
		}
		a := coeffBig(ba)
		q, m := quoRemCoeff(nil, a, b)
		checkNormalized(t, q)
		checkNormalized(t, m)
		if q.toBig().Cmp(quo) != 0 || m.toBig().Cmp(rem) != 0 {
			t.Fatalf("divmod %s %s = %s, %s, want %s, %s", a, b, q, m, quo, rem)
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
		q, rem := quoRemCoeff(nil, a, b)
		bq, br := new(big.Int).QuoRem(bigOf(a), bigOf(b), new(big.Int))
		if bigOf(q).Cmp(bq) != 0 || bigOf(rem).Cmp(br) != 0 {
			t.Fatalf("divmod %s / %s", a, b)
		}
		p := mulCoeff(nil, a, b)
		if quo, exact := quoCoeff(nil, p, b); quo.cmp(a) != 0 || !exact {
			t.Fatalf("exact quotient %s / %s", p, b)
		}
		if quo, exact := quoCoeff(nil, addCoeff(nil, p, coeffSmall(1)), b); quo.cmp(a) != 0 || exact {
			t.Fatalf("quotient of %s + 1 / %s", p, b)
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
		l, ok := shiftlCoeff(nil, a, n)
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
		sr, rnd := shiftrCoeff(nil, a, digs, m)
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
		sub := subCoeff(nil, p, coefficient{small: 1})
		if bigOf(sub).Cmp(bigOf(c)) != 0 {
			t.Fatalf("p-1 == nines %d", n)
		}
		if bigOf(c.modPow10(n/2)).Cmp(bigOf(coeffNines(n/2))) != 0 && n/2 > 0 {
			t.Fatalf("modPow10 %d", n)
		}
	}
	a := coeffFromDigits(nil, "100000000000000000000000000000000000012345")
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

func randWords(r *rand.Rand, n int, mode int) []uint64 {
	w := make([]uint64, n)
	for i := range w {
		switch mode {
		case 0:
			w[i] = radix - 1
		case 1:
			w[i] = r.Uint64() % radix
		default:
			if r.Intn(4) == 0 {
				w[i] = radix - 1
			} else {
				w[i] = r.Uint64() % radix
			}
		}
	}
	if w[n-1] == 0 {
		w[n-1] = 1
	}
	return w
}

func TestFntConstants(t *testing.T) {
	crtConst.once.Do(initCrt)
	// The transform kernels have the exact order n.
	for modnum := 0; modnum < 3; modnum++ {
		mo := fntMont[modnum]
		for _, n := range []int{4, 8, 1024, 1 << 17} {
			tb := getFntTable(nil, modnum, n)
			omega := tb.w[1]
			if mo.powMont(omega, uint64(n)) != mo.one {
				t.Fatalf("omega**n != 1 for modulus %d n %d", modnum, n)
			}
			if mo.powMont(omega, uint64(n/2)) == mo.one {
				t.Fatalf("omega is not primitive for modulus %d n %d", modnum, n)
			}
			if mo.mul(omega, tb.wi[1]) != mo.one {
				t.Fatalf("inverse table")
			}
		}
	}
	// INV_P1_MOD_P2 and INV_P1P2_MOD_P3 of constants.c.
	if fntMont[1].fromMont(crtConst.invP1ModP2) != 18446744055098026669 {
		t.Fatal("INV_P1_MOD_P2")
	}
	if fntMont[2].fromMont(crtConst.invP1P2ModP3) != 287064143708160 {
		t.Fatal("INV_P1P2_MOD_P3")
	}
	if crtConst.p12lo != 18446744052234715137 || crtConst.p12hi != 18446744052234715141 {
		t.Fatal("P1*P2")
	}
}

func TestMultiplicationPathsAgree(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	cases := [][2]int{{2, 2}, {3, 40}, {16, 16}, {17, 100}, {40, 40}, {100, 3000}, {300, 300}, {513, 600}, {1000, 1000}, {1500, 70}, {2100, 2100}}
	for _, c := range cases {
		for mode := 0; mode < 3; mode++ {
			u := randWords(r, c[0], mode)
			v := randWords(r, c[1], (mode+1)%3)
			want := make([]uint64, len(u)+len(v))
			a, b := u, v
			if len(a) < len(b) {
				a, b = b, a
			}
			baseMul(nil, want, a, b)
			got := mulWordsFNT(nil, u, v)
			if cmpWords(trimWords(got), trimWords(want)) != 0 {
				t.Fatalf("FNT %v mode %d", c, mode)
			}
			if len(a) >= karatsubaCutoff && len(b) >= karatsubaCutoff {
				k := mulWordsKaratsuba(nil, u, v)
				if cmpWords(trimWords(k), trimWords(want)) != 0 {
					t.Fatalf("Karatsuba %v mode %d", c, mode)
				}
			}
		}
	}
}

func TestMulCoeffLarge(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	for _, c := range [][2]int{{150, 150}, {400, 900}, {1500, 1500}, {1600, 4000}, {3000, 3000}, {200, 6000}} {
		for mode := 0; mode < 3; mode++ {
			u := coeffFromWords(randWords(r, c[0], mode))
			v := coeffFromWords(randWords(r, c[1], (mode+2)%3))
			got := mulCoeff(nil, u, v)
			want := new(big.Int).Mul(bigOf(u), bigOf(v))
			if got.toBig().Cmp(want) != 0 {
				t.Fatalf("mulCoeff %v mode %d", c, mode)
			}
			// divide back
			q, rem := quoRemCoeff(nil, got, v)
			if q.cmp(u) != 0 || !rem.isZero() {
				t.Fatalf("exact division %v mode %d", c, mode)
			}
		}
	}
}

func TestDivisionLarge(t *testing.T) {
	r := rand.New(rand.NewSource(13))
	sizes := [][2]int{{200, 100}, {400, 97}, {500, 200}, {700, 301}, {1000, 500}, {1200, 1199}, {2000, 777}, {3000, 1500}, {5000, 100}, {101, 100}, {1000, 100}}
	for _, c := range sizes {
		for mode := 0; mode < 6; mode++ {
			u := coeffFromWords(randWords(r, c[0], mode%3))
			v := coeffFromWords(randWords(r, c[1], (mode+1)%3))
			if mode >= 3 {
				// divisor with a small top word, so that normalization scales
				w := append([]uint64(nil), v.w...)
				w[len(w)-1] = 1 + uint64(r.Intn(3))
				v = coeffFromWords(w)
			}
			q, rem := quoRemCoeff(nil, u, v)
			checkNormalized(t, q)
			checkNormalized(t, rem)
			bq, br := new(big.Int).QuoRem(bigOf(u), bigOf(v), new(big.Int))
			if bigOf(q).Cmp(bq) != 0 || bigOf(rem).Cmp(br) != 0 {
				t.Fatalf("divmod %v mode %d", c, mode)
			}
		}
	}
}

func TestDivisionLargeBoundaries(t *testing.T) {
	r := rand.New(rand.NewSource(17))
	for iter := 0; iter < 60; iter++ {
		nv := 100 + r.Intn(700)
		v := coeffFromWords(randWords(r, nv, iter%3))
		nq := 1 + r.Intn(300)
		qw := make([]uint64, nq)
		for i := range qw {
			if iter%2 == 0 {
				qw[i] = radix - 1
			} else {
				qw[i] = uint64(r.Intn(2)) * (radix - 1)
			}
		}
		qw[nq-1] = radix - 1
		qq := coeffFromWords(qw)
		rem := subCoeff(nil, v, coefficient{small: 1})
		if iter%3 == 1 {
			rem = coefficient{}
		}
		u := addCoeff(nil, mulCoeff(nil, v, qq), rem)
		q, rr := quoRemCoeff(nil, u, v)
		if q.cmp(qq) != 0 || rr.cmp(rem) != 0 {
			t.Fatalf("boundary division nv=%d nq=%d iter %d", nv, nq, iter)
		}
	}
}

func TestSmallDigits(t *testing.T) {
	check := func(x uint64) {
		if got, want := smallDigits(x), int64(len(strconv.FormatUint(x, 10))); got != want {
			t.Errorf("smallDigits(%d) = %d, want %d", x, got, want)
		}
	}
	for n := range 64 {
		for d := range uint64(5) {
			check(1<<n + d - 2)
		}
	}
	for _, p := range mpdPow10 {
		for d := range uint64(5) {
			check(p + d - 2)
		}
	}
}
