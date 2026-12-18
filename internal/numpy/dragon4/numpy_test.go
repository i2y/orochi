// The formatters against the strings of NumPy 2.5.5's np.format_float_positional and
// np.format_float_scientific (testdata/gen_numpy_format.py).

package dragon4

import (
	"bufio"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestAgainstNumPy(t *testing.T) {
	f, err := os.Open("testdata/numpy_format.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	trims := map[string]TrimMode{"k": TrimModeNone, ".": TrimModeZeros, "0": TrimModeLeaveOneZero, "-": TrimModeDptZeros}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	n := 0
	for sc.Scan() {
		p := strings.SplitN(sc.Text(), "\t", 13)
		if len(p) != 13 {
			t.Fatalf("line %d: %d fields", n+1, len(p))
		}
		num := func(s string) int32 {
			v, err := strconv.Atoi(s)
			if err != nil {
				t.Fatalf("line %d: %v", n+1, err)
			}
			return int32(v)
		}
		bits, err := strconv.ParseUint(p[1], 16, 64)
		if err != nil {
			t.Fatalf("line %d: %v", n+1, err)
		}
		trim, ok := trims[p[6]]
		if !ok {
			t.Fatalf("line %d: trim %q", n+1, p[6])
		}
		sci := p[2] == "1"
		opt := Options{
			Scientific: sci, DigitMode: DigitModeExact, CutoffMode: CutoffModeTotalLength,
			Precision: num(p[4]), MinDigits: num(p[11]), Sign: p[7] == "1", TrimMode: trim,
			DigitsLeft: num(p[8]), DigitsRight: num(p[9]), ExpDigits: num(p[10]),
		}
		if p[3] == "1" {
			opt.DigitMode = DigitModeUnique
		}
		// format_float_positional's fractional=True; format_float_scientific always
		// cuts off by total length.
		if !sci && p[5] == "1" {
			opt.CutoffMode = CutoffModeFractionLength
		}
		var got string
		switch {
		case p[0] == "f2" && sci:
			got = ScientificHalf(uint16(bits), &opt)
		case p[0] == "f2":
			got = PositionalHalf(uint16(bits), &opt)
		case p[0] == "f4" && sci:
			got = ScientificFloat32(math.Float32frombits(uint32(bits)), &opt)
		case p[0] == "f4":
			got = PositionalFloat32(math.Float32frombits(uint32(bits)), &opt)
		case p[0] == "f8" && sci:
			got = ScientificFloat64(math.Float64frombits(bits), &opt)
		case p[0] == "f8":
			got = PositionalFloat64(math.Float64frombits(bits), &opt)
		default:
			t.Fatalf("line %d: kind %q", n+1, p[0])
		}
		if got != p[12] {
			t.Errorf("line %d: %s: got %q, NumPy %q", n+1, strings.Join(p[:12], " "), got, p[12])
		}
		n++
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if n < 3000 {
		t.Fatalf("only %d cases", n)
	}
}
