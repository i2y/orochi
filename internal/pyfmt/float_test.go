package pyfmt

import (
	"bufio"
	"bytes"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

func TestRepr(t *testing.T) {
	for _, c := range []struct {
		d    float64
		want string
	}{
		{0, "0.0"}, {math.Copysign(0, -1), "-0.0"}, {1, "1.0"}, {-2.5, "-2.5"}, {0.1, "0.1"},
		{1e16, "1e+16"}, {1e15, "1000000000000000.0"}, {1e22, "1e+22"}, {123456789012345678, "1.2345678901234568e+17"},
		{0.0001, "0.0001"}, {0.00001, "1e-05"}, {1.5e-7, "1.5e-07"}, {math.Inf(1), "inf"}, {math.Inf(-1), "-inf"},
		{math.NaN(), "nan"}, {5e-324, "5e-324"}, {1.7976931348623157e308, "1.7976931348623157e+308"},
		{2e16 + 8, "2.000000000000001e+16"}, {9999999999999998, "9999999999999998.0"}, {0.3, "0.3"}, {1 / 3.0, "0.3333333333333333"},
	} {
		if got := Repr(c.d); got != c.want {
			t.Errorf("Repr(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

func TestComplexRepr(t *testing.T) {
	for _, c := range []struct {
		re, im float64
		want   string
	}{
		{0, 1, "1j"}, {0, 1.5, "1.5j"}, {0, 0, "0j"}, {1, 2, "(1+2j)"}, {-1, -2, "(-1-2j)"},
		{math.Copysign(0, -1), 1, "(-0+1j)"}, {0, math.Inf(1), "infj"}, {1, math.NaN(), "(1+nanj)"}, {0, 1e16, "1e+16j"},
	} {
		if got := ComplexRepr(c.re, c.im); got != c.want {
			t.Errorf("ComplexRepr(%v, %v) = %q, want %q", c.re, c.im, got, c.want)
		}
	}
}

// TestReprCPython compares Repr and ComplexRepr with CPython for random bit
// patterns and for numbers near the switch to exponents.
func TestReprCPython(t *testing.T) {
	const script = `
import random, struct, sys
random.seed(20261209)
out = []
vals = [random.getrandbits(64) for _ in range(100000)]
for e in range(-30, 30):
    for m in (1, 9.999999999999998, 5, 1.0000000000000002):
        vals.append(struct.unpack('<Q', struct.pack('<d', m * 10.0 ** e))[0])
for bits in vals:
    d = struct.unpack('<d', struct.pack('<Q', bits))[0]
    out.append('%x %s %s' % (bits, repr(d), repr(complex(d, d))))
sys.stdout.write('\n'.join(out))
`
	out, err := cpytest.Command(t, "-c", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), " ", 3)
		bits, err := strconv.ParseUint(f[0], 16, 64)
		if err != nil {
			t.Fatal(err)
		}
		d := math.Float64frombits(bits)
		if got := Repr(d); got != f[1] {
			t.Errorf("Repr(%x) = %q, CPython %q", bits, got, f[1])
		}
		if got := ComplexRepr(d, d); got != f[2] {
			t.Errorf("ComplexRepr(%x) = %q, CPython %q", bits, got, f[2])
		}
		n++
	}
	if n < 100000 {
		t.Fatalf("compared only %d values", n)
	}
}
