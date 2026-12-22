package pyfmt

import (
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
)

func TestParseFloat(t *testing.T) {
	zeros := func(n int) string { return strings.Repeat("0", n) }
	const half = "9007199254740993" // half way between two floats
	for _, c := range []struct {
		text string
		want float64
	}{
		{"0", 0}, {"-0.0", math.Copysign(0, -1)}, {"1.5", 1.5}, {".5", .5}, {"5.", 5}, {"+1e3", 1000}, {"1e-400", 0}, {"-1e400", math.Inf(-1)},
		{"1e99999999999999999999", math.Inf(1)}, {"1e-99999999999999999999", 0}, {"1e9223372036854775807", math.Inf(1)}, {"0e99999", 0},
		{half + zeros(780) + ".5e-780", 9007199254740994}, {half + zeros(790) + ".5e-790", 9007199254740994},
		{half + zeros(1000) + ".5e-1000", 9007199254740994}, {half + zeros(1000) + "e-1000", 9007199254740992},
		{"-" + half + zeros(9999) + ".5e-9999", -9007199254740994}, {half + zeros(200000) + ".5E-200000", 9007199254740994},
		{"0." + zeros(200000) + half + "1e+200016", 9007199254740994}, {"." + zeros(1000) + "25e1000", .25}, {zeros(900) + "1.5", 1.5},
		{"1" + zeros(900), math.Inf(1)}, {"1" + zeros(900) + "e-9223372036854775808", 0}, {"." + zeros(900) + "1e9223372036854775807", math.Inf(1)},
		{"1" + zeros(900) + "e-99999999999999999999", 0}, {zeros(900) + "e5", 0}, {"-" + zeros(900) + ".0", math.Copysign(0, -1)},
		{"1" + zeros(900) + "e-000000000900", 1}, {half + "." + zeros(2000) + "1", 9007199254740994}, {half + "." + zeros(2000), 9007199254740992},
	} {
		if got := ParseFloat(c.text); got != c.want || math.Signbit(got) != math.Signbit(c.want) {
			t.Errorf("ParseFloat(%.30q..., %d bytes) = %v, want %v", c.text, len(c.text), got, c.want)
		}
	}
	// The place of the point does not change a value.
	r := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		digits := strconv.FormatUint(r.Uint64(), 10)
		n := r.IntN(5000)
		exp := r.IntN(660) - 340
		want := ParseFloat(digits + "e" + strconv.Itoa(exp))
		for _, text := range []string{
			digits + zeros(n) + "e" + strconv.Itoa(exp-n),
			digits + zeros(n) + "." + zeros(r.IntN(900)) + "e" + strconv.Itoa(exp-n),
			"0." + zeros(n) + digits + "e" + strconv.Itoa(exp+n+len(digits)),
		} {
			if got := ParseFloat(text); got != want {
				t.Fatalf("ParseFloat(%s, %d zeros, %d) = %v, want %v", digits, n, exp, got, want)
			}
		}
	}
}
