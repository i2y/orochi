package ref

import (
	"bufio"
	"math"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestMPFR compares the functions of big.go, rounded, with the values of
// testdata/mpfr.txt, which MPFR 4.2.2 computed: pi and log(2) to 320 bits, and
// the others rounded to nearest to 53 bits with the exponent range of float64
// (mpfr_subnormalize). The inputs are random finite float64s, random ones in
// the ranges where each function is used most, multiples of pi/2 rounded, and
// a few at the edges, such as the float64 closest to a multiple of pi/2.
func TestMPFR(t *testing.T) {
	f, err := os.Open("testdata/mpfr.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	counts := map[string]int{}
	for line := 1; sc.Scan(); line++ {
		fields := strings.Fields(sc.Text())
		name := fields[0]
		counts[name]++
		if name == "pi" || name == "ln2" {
			want, _, err := big.ParseFloat(fields[1], 0, 400, big.ToNearestEven)
			if err != nil {
				t.Fatalf("line %d: %v", line, err)
			}
			got := piBig(320)
			if name == "ln2" {
				got = ln2(320)
			}
			// MPFR's value is within 2^-321 times it, and ours within 2^-328.
			diff := new(big.Float).SetPrec(400).Sub(got, want)
			if diff.Sign() != 0 && diff.MantExp(nil)-want.MantExp(nil) > -320 {
				t.Errorf("%s = %s, want %s", name, got.Text('p', 0), want.Text('p', 0))
			}
			continue
		}
		x, err1 := strconv.ParseFloat(fields[1], 64)
		want, err2 := strconv.ParseFloat(fields[2], 64)
		if err1 != nil || err2 != nil {
			t.Fatalf("line %d: %v %v", line, err1, err2)
		}
		xb := new(big.Float).SetFloat64(x)
		var fn approx
		switch name {
		case "exp":
			fn = func(prec uint) (*big.Float, bool) { return expBig(x, prec), false }
		case "log":
			fn = func(prec uint) (*big.Float, bool) { return logBig(xb, prec), false }
		case "atan":
			fn = func(prec uint) (*big.Float, bool) { return atanBig(xb, prec), false }
		case "sin":
			fn = func(prec uint) (*big.Float, bool) { s, _ := sinCosBig(x, prec); return s, false }
		case "cos":
			fn = func(prec uint) (*big.Float, bool) { _, c := sinCosBig(x, prec); return c, false }
		default:
			t.Fatalf("line %d: unknown function %q", line, name)
		}
		if got := round(fn); math.Float64bits(got) != math.Float64bits(want) {
			t.Errorf("%s(%x) = %x, want %x", name, x, got, want)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	t.Logf("compared %v", counts)
}

// TestRound32 checks round32 on values whose float32 rounding is known: a
// value just above a midpoint between two float32s rounds up, one just below
// rounds down, and an exact midpoint reported exact rounds to even.
func TestRound32(t *testing.T) {
	mid := new(big.Float).SetPrec(200).SetFloat64(1 + 0x1p-24) // between 1 and 1 + 2^-23
	for _, c := range []struct {
		delta float64
		exact bool
		want  float32
	}{{0x1p-80, false, 1 + 0x1p-23}, {-0x1p-80, false, 1}, {0, true, 1}} {
		v := new(big.Float).SetPrec(200).Add(mid, big.NewFloat(c.delta))
		got := round32(func(prec uint) (*big.Float, bool) { return v, c.exact })
		if got != c.want {
			t.Errorf("round32(1 + 2^-24 + %g) = %x, want %x", c.delta, got, c.want)
		}
	}
}
