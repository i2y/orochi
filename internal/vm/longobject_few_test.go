package vm

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

// fewInt returns an int of at most n words, whose words are often those at
// which a carry or a digit of a division goes wrong.
func fewInt(r *rand.Rand, n int) *big.Int {
	words := make([]big.Word, r.IntN(n+1))
	for i := range words {
		switch r.IntN(8) {
		case 0:
		case 1:
			words[i] = 1
		case 2:
			words[i] = math.MaxUint
		case 3:
			words[i] = math.MaxUint - 1
		case 4:
			words[i] = 1 << 63
		case 5:
			words[i] = 1<<63 - 1
		case 6:
			words[i] = big.Word(r.Uint64() >> r.IntN(64))
		default:
			words[i] = big.Word(r.Uint64())
		}
	}
	x := new(big.Int).SetBits(words)
	if r.IntN(2) == 0 {
		x.Neg(x)
	}
	return x
}

// checkFew checks that got is the int want, held as each int of its value is.
func checkFew(t *testing.T, what string, a, b *big.Int, got Value, want *big.Int) {
	t.Helper()
	small, words := longValue(got)
	switch {
	case !PyLong_CheckExact(got):
		t.Fatalf("%v %s %v is no int", a, what, b)
	case words == nil && !(want.IsInt64() && want.Int64() == small):
		t.Fatalf("%v %s %v = %d, want %v", a, what, b, small, want)
	case words != nil && (words.Cmp(want) != 0 || want.IsInt64()):
		t.Fatalf("%v %s %v = %v, want %v", a, what, b, words, want)
	case words != nil && words.Bits()[len(words.Bits())-1] == 0:
		t.Fatalf("%v %s %v has a highest word of 0", a, what, b)
	}
}

// TestLongFew compares the arithmetic on ints of a few words with that of
// math/big, for sizes on both sides of longFew.
func TestLongFew(t *testing.T) {
	ts := newTestThreadState(t)
	r := rand.New(rand.NewPCG(1, 2))
	rounds := 400_000
	if testing.Short() {
		rounds = 40_000
	}
	for i := range rounds {
		n := 1 + i%5
		if i%8 == 0 {
			n = longFew + 2
		}
		x, y := fewInt(r, n), fewInt(r, 1+r.IntN(n))
		if i%7 == 0 {
			y.Add(x, big.NewInt(int64(r.IntN(3)-1))) // nearly the same
		}
		if i%11 == 0 { // near a multiple
			x.Mul(y, fewInt(r, 2))
			x.Add(x, big.NewInt(int64(r.IntN(3)-1)))
		}
		x0, y0 := new(big.Int).Set(x), new(big.Int).Set(y)
		a, b := PyLong_FromBig(new(big.Int).Set(x)), PyLong_FromBig(new(big.Int).Set(y))
		checkFew(t, "+", x, y, _PyLong_Add(ts, a, b), new(big.Int).Add(x, y))
		checkFew(t, "-", x, y, _PyLong_Subtract(ts, a, b), new(big.Int).Sub(x, y))
		checkFew(t, "*", x, y, _PyLong_Multiply(ts, a, b), new(big.Int).Mul(x, y))
		checkFew(t, "&", x, y, long_and(ts, a, b), new(big.Int).And(x, y))
		checkFew(t, "|", x, y, long_or(ts, a, b), new(big.Int).Or(x, y))
		checkFew(t, "^", x, y, long_xor(ts, a, b), new(big.Int).Xor(x, y))
		if y.Sign() != 0 {
			var div, mod Value
			if l_divmod(ts, a, b, &div, &mod) != 0 {
				t.Fatalf("divmod(%v, %v) raised", x, y)
			}
			q, m := new(big.Int).QuoRem(x, y, new(big.Int))
			if m.Sign() != 0 && m.Sign() != y.Sign() {
				q.Sub(q, bigOne)
				m.Add(m, y)
			}
			checkFew(t, "//", x, y, div, q)
			checkFew(t, "%", x, y, mod, m)
			checkFew(t, "//", x, y, long_div(ts, a, b), q)
			checkFew(t, "%", x, y, long_mod(ts, a, b), m)
		}
		shift := r.IntN(260)
		if i%16 == 0 {
			shift = 64 * r.IntN(20)
		}
		by := big.NewInt(int64(shift))
		checkFew(t, "<<", x, by, long_lshift(ts, a, MakeInt(int64(shift))), new(big.Int).Lsh(x, uint(shift)))
		checkFew(t, ">>", x, by, long_rshift(ts, a, MakeInt(int64(shift))), new(big.Int).Rsh(x, uint(shift)))
		h := new(big.Int).Rem(x, big.NewInt(_PyHASH_MODULUS)).Int64()
		if h == -1 {
			h = -2
		}
		if got := long_hash(ts, a); int64(got) != h {
			t.Fatalf("hash(%v) = %d, want %d", x, got, h)
		}
		if longBig(a).Cmp(x0) != 0 || longBig(b).Cmp(y0) != 0 {
			t.Fatalf("an operation has changed %v or %v", x0, y0)
		}
	}
}

// TestLongFewMemory checks that the result of an operation on ints of a few
// words is one piece of memory.
func TestLongFewMemory(t *testing.T) {
	ts := newTestThreadState(t)
	a := PyLong_FromBig(new(big.Int).Lsh(bigOne, 200))
	b := PyLong_FromBig(new(big.Int).SetUint64(math.MaxUint64))
	var sink Value
	for name, op := range map[string]func() Value{
		"+":  func() Value { return _PyLong_Add(ts, a, b) },
		"-":  func() Value { return _PyLong_Subtract(ts, a, b) },
		"*":  func() Value { return _PyLong_Multiply(ts, a, b) },
		"//": func() Value { return long_div(ts, a, b) },
		"<<": func() Value { return long_lshift(ts, a, MakeInt(70)) },
		">>": func() Value { return long_rshift(ts, a, MakeInt(70)) },
		"|":  func() Value { return long_or(ts, a, b) },
	} {
		if n := testing.AllocsPerRun(100, func() { sink = op() }); n != 1 {
			t.Errorf("%s makes %v objects, want 1", name, n)
		}
	}
	if n := testing.AllocsPerRun(100, func() { long_hash(ts, a) }); n != 0 {
		t.Errorf("hash makes %v objects, want 0", n)
	}
	_ = sink
}

func BenchmarkLongFew(b *testing.B) {
	ts := newTestThreadState(b)
	x := PyLong_FromBig(new(big.Int).SetUint64(math.MaxUint64 - 12345))
	y := PyLong_FromBig(new(big.Int).SetBits([]big.Word{123456789, 987654321, 5}))
	z := PyLong_FromBig(new(big.Int).SetBits([]big.Word{math.MaxUint, 987654321987, 55, 1 << 40}))
	for _, c := range []struct {
		name string
		f    func() Value
	}{
		{"add1", func() Value { return _PyLong_Add(ts, x, x) }},
		{"add4", func() Value { return _PyLong_Add(ts, z, y) }},
		{"mul1", func() Value { return _PyLong_Multiply(ts, x, x) }},
		{"mul4x3", func() Value { return _PyLong_Multiply(ts, z, y) }},
		{"mod3x1", func() Value { return long_mod(ts, y, MakeInt(1000000007)) }},
		{"div4x3", func() Value { return long_div(ts, z, y) }},
		{"and", func() Value { return long_and(ts, y, x) }},
	} {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				c.f()
			}
		})
	}
}
