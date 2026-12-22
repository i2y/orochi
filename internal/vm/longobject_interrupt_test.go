package vm

import (
	"math/big"
	"math/bits"
	"math/rand/v2"
	"strings"
	"testing"
)

// randomNat returns a random number of n words. Some have words of zeros and
// of ones, which carry.
func randomNat(r *rand.Rand, n int) *big.Int {
	if n == 0 {
		return new(big.Int)
	}
	b := make([]big.Word, n)
	kind := r.IntN(3)
	for i := range b {
		b[i] = big.Word(r.Uint64())
		if kind != 0 && r.IntN(8) != 0 {
			b[i] = 0
			if kind == 2 {
				b[i] = ^b[i]
			}
		}
	}
	b[n-1] = big.Word(r.Uint64()>>r.IntN(bits.UintSize)) | 1
	return new(big.Int).SetBits(b)
}

// TestLongWork: the operations of longWork give the results of math/big.
func TestLongWork(t *testing.T) {
	ts := newTestThreadState(t)
	r := rand.New(rand.NewPCG(1, 2))
	same := func(what string, got, want *big.Int) {
		t.Helper()
		if got == nil || want == nil {
			if got != want {
				t.Errorf("%s: %v, want %v", what, got == nil, want == nil)
			}
			return
		}
		if got.Cmp(want) != 0 {
			t.Errorf("%s: a number of %d bits, want another one of %d bits", what, got.BitLen(), want.BitLen())
		}
	}
	signed := func(x *big.Int) *big.Int {
		if r.IntN(2) != 0 {
			return new(big.Int).Neg(x)
		}
		return x
	}
	const p = longPieceWords
	sizes := [][2]int{
		{1, 1}, {p, p}, {p + 1, p}, {p + 1, p + 1}, {2 * p, p}, {2*p + 1, p + 1}, {2*p + 2, p + 1}, {3 * p, 2*p - 1},
		{5*p + 3, 5*p + 3}, {4*p + 1, 2*p + 1}, {9 * p, 40}, {longPieceWork + 5, 1}, {longPieceWork/3 + 7, 3}, {9 * p, 4*p + 5}, {40, 9 * p},
	}
	for _, size := range sizes {
		for range 2 {
			w := &longWork{ts: ts}
			x, y := signed(randomNat(r, size[0])), signed(randomNat(r, size[1]))
			x0, y0 := new(big.Int).Set(x), new(big.Int).Set(y)
			xy := new(big.Int).Mul(x, y)
			same("mul", w.mul(x, y), xy)
			for _, a := range []*big.Int{x, xy, new(big.Int).Add(xy, signed(randomNat(r, 1))), new(big.Int).Lsh(xy, 17)} {
				q, m := w.quoRem(a, y)
				wantQ, wantM := new(big.Int).QuoRem(a, y, new(big.Int))
				same("quotient", q, wantQ)
				same("remainder", m, wantM)
			}
			same("operand", x, x0)
			same("operand", y, y0)
			if w.failed {
				t.Fatal("the work failed")
			}
		}
	}
	for _, n := range []int{p, p + 1, 3 * p, 4*p + 3} {
		x := randomNat(r, n)
		w := &longWork{ts: ts}
		same("square", w.mul(x, x), new(big.Int).Mul(x, x))
	}

	for _, c := range []struct{ words, exp int }{{1, 200000}, {3, 40}, {p, 3}, {p + 1, 2}, {40, 200}} {
		x, e := signed(randomNat(r, c.words)), big.NewInt(int64(c.exp))
		want := new(big.Int).Exp(x, e, nil)
		w := &longWork{ts: ts}
		same("pow", w.pow(x, e, float64(want.BitLen())), want)
	}
	for _, c := range []struct{ x, e, m int }{
		{1, longPowWork/65 + 2, 1}, {40, longPowWork/(40*40+64)*2 + 1, 40}, {600, longPowWork/(600*600) + 1, 600},
		{3, longPowWork/(300*300) + 5, 300}, {p + 9, 1, p + 5}, {longBarrettWords, longPowWork / (longBarrettWords * longBarrettWords), longBarrettWords},
	} {
		x, e, m := randomNat(r, c.x), randomNat(r, c.e), randomNat(r, c.m)
		if r.IntN(2) != 0 {
			m.Add(m, big.NewInt(1)) // an even one
		}
		w := &longWork{ts: ts}
		same("pow with a modulus", w.powMod(x, e, m), new(big.Int).Exp(x, e, m))
	}

	for _, size := range [][2]int{{longGCDWords + 1, longGCDWords + 1}, {3 * longGCDWords, 2 * longGCDWords}, {2 * longGCDWords, 3}, {5, 2 * longGCDWords}, {2 * longGCDWords, 0}, {0, 2 * longGCDWords}} {
		for _, common := range []int{0, 1, 40} {
			a, b := randomNat(r, size[0]), randomNat(r, size[1])
			if common != 0 {
				g := randomNat(r, common)
				a, b = new(big.Int).Mul(a, g), new(big.Int).Mul(b, g)
			}
			w := &longWork{ts: ts}
			g, _ := w.gcd(a, b, false)
			same("gcd", g, new(big.Int).GCD(nil, nil, a, b))
			if b.Sign() != 0 && a.Sign() != 0 {
				x := signed(a)
				same("inverse", w.modInverse(x, b), new(big.Int).ModInverse(x, b))
			}
			if a.Sign() != 0 && b.Sign() != 0 {
				g, u := w.gcd(a, b, true)
				same("the gcd of a cofactor", new(big.Int).Mod(new(big.Int).Mul(u, a), b), new(big.Int).Mod(g, b))
			}
		}
	}

	power := new(big.Int).Exp(big.NewInt(10), big.NewInt(2*longPieceDigits), nil)
	for _, x := range []*big.Int{
		randomNat(r, 385), randomNat(r, 1000), signed(randomNat(r, 5000)), power, new(big.Int).Neg(power), new(big.Int).Sub(power, big.NewInt(1)),
		new(big.Int).Mul(power, power), new(big.Int).Mul(power, big.NewInt(7)),
	} {
		w := &longWork{ts: ts}
		if w.decimal(x) != x.Text(10) {
			t.Errorf("the decimal digits of a number of %d bits are wrong", x.BitLen())
		}
		abs := new(big.Int).Abs(x)
		for _, base := range []int{2, 3, 7, 8, 10, 16, 32, 36} {
			same("parse", w.parse("000"+abs.Text(base), base), abs)
		}
	}
	w := &longWork{ts: ts}
	same("parse of zeros", w.parse(strings.Repeat("0", 3*longPieceDigits), 10), new(big.Int))
}

// TestLargeIntConversions: the literals of large ints, and the Decimals made
// from them, are those of CPython.
func TestLargeIntConversions(t *testing.T) {
	checkSameAsCPython(t, `
import sys, decimal, hashlib
def show(*a):
    print(*[hashlib.sha256(str(x).encode()).hexdigest()[:16] if len(str(x)) > 200 else x for x in a])
try: eval('7' * 9000)
except SyntaxError as e: print(e)
sys.set_int_max_str_digits(0)
for n in 4000, 8191, 8192, 8193, 20000, 70001:
    text = '123456789' * (n // 9) + '1' * (n % 9)
    x = eval(text)
    show(n, x, x == int(text), eval('-' + text) == -x, eval('1_' + text) == 10 ** n + x, eval('0x' + text) == int(text, 16))
    print(eval(text + ' if 0 else 5'), eval('1' + '0' * n) == 10 ** n)
    for y in x, -x, 10 ** n, -10 ** n, 10 ** n - 1:
        d = decimal.Decimal(y)
        show(d, d == decimal.Decimal(str(y)), d.adjusted(), int(d) == y)
        with decimal.localcontext(prec=20) as c:
            show(c.create_decimal(y), c.flags[decimal.Rounded], c.flags[decimal.Inexact], +d)
        with decimal.localcontext(prec=20, Emax=1000) as c:
            try: show(c.create_decimal(y))
            except decimal.Overflow as e: print(repr(e))
for bad in '7' * 9000 + 'x', '0' + '7' * 9000, '7' * 9000 + '_':
    try: eval(bad)
    except SyntaxError as e: print(e.msg, e.offset)
`)
}

func BenchmarkLongWork(b *testing.B) {
	ts := newTestThreadState(b)
	r := rand.New(rand.NewPCG(5, 6))
	for _, n := range []int{1, 100, 3000, 20000, 200000} {
		x, y := randomNat(r, n), randomNat(r, n)
		xy := new(big.Int).Mul(x, y)
		name := big.NewInt(int64(n)).String()
		b.Run("mul/"+name, func(b *testing.B) {
			for range b.N {
				(&longWork{ts: ts}).mul(x, y)
			}
		})
		b.Run("mul_big/"+name, func(b *testing.B) {
			for range b.N {
				new(big.Int).Mul(x, y)
			}
		})
		b.Run("quoRem/"+name, func(b *testing.B) {
			for range b.N {
				(&longWork{ts: ts}).quoRem(xy, y)
			}
		})
		b.Run("quoRem_big/"+name, func(b *testing.B) {
			for range b.N {
				new(big.Int).QuoRem(xy, y, new(big.Int))
			}
		})
		b.Run("decimal/"+name, func(b *testing.B) {
			for range b.N {
				(&longWork{ts: ts}).decimal(x)
			}
		})
		b.Run("decimal_big/"+name, func(b *testing.B) {
			for range b.N {
				x.Text(10)
			}
		})
		if n > 1 && n < 200000 {
			b.Run("gcd/"+name, func(b *testing.B) {
				for range b.N {
					(&longWork{ts: ts}).gcd(x, y, false)
				}
			})
			b.Run("gcd_big/"+name, func(b *testing.B) {
				for range b.N {
					new(big.Int).GCD(nil, nil, x, y)
				}
			})
			digits := x.Text(10)
			b.Run("parse/"+name, func(b *testing.B) {
				for range b.N {
					(&longWork{ts: ts}).parse(digits, 10)
				}
			})
			b.Run("parse_big/"+name, func(b *testing.B) {
				for range b.N {
					longParse(digits, 10)
				}
			})
		}
	}
	for _, c := range [][2]int{{128, 128}, {8, 60000}, {47, 1500}, {48, 1500}, {64, 1000}, {100, 400}, {300, 100}, {600, 600}} {
		x, m, e := randomNat(r, c[0]), randomNat(r, c[0]), randomNat(r, c[1])
		m.SetBit(m, 0, 1)
		name := big.NewInt(int64(c[0])).String() + "_" + big.NewInt(int64(c[1])).String()
		b.Run("powMod/"+name, func(b *testing.B) {
			for range b.N {
				(&longWork{ts: ts}).powMod(x, e, m)
			}
		})
		b.Run("powMod_big/"+name, func(b *testing.B) {
			for range b.N {
				new(big.Int).Exp(x, e, m)
			}
		})
	}
}
