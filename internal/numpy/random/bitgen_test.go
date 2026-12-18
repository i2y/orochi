package random

import (
	"bufio"
	"errors"
	"io/fs"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

func readRawTestset(t *testing.T, name string) (seed []uint64, data []uint64) {
	t.Helper()
	f, err := os.Open("../../../third_party/numpy-src/numpy/random/tests/data/" + name)
	if errors.Is(err, fs.ErrNotExist) {
		t.Skipf("NumPy's sources are not in third_party/numpy-src (run tools/fetch-numpy.sh): %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		t.Fatal("missing seed line")
	}
	parts := strings.Split(sc.Text(), ",")
	for _, part := range parts[1:] {
		v, err := strconv.ParseUint(strings.TrimSpace(part), 0, 64)
		if err != nil {
			t.Fatalf("seed parse %q: %v", part, err)
		}
		seed = append(seed, v)
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		part := strings.Split(line, ",")
		v, err := strconv.ParseUint(strings.TrimSpace(part[len(part)-1]), 0, 64)
		if err != nil {
			t.Fatalf("data parse %q: %v", line, err)
		}
		data = append(data, v)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return seed, data
}

func seedArgs(seed []uint64) any {
	if len(seed) == 1 {
		return seed[0]
	}
	return seed
}

func checkRawStream(t *testing.T, name string, makeGen func(any) (BitGen, error)) {
	t.Helper()
	for _, suffix := range []string{"1", "2"} {
		seed, want := readRawTestset(t, name+"-testset-"+suffix+".csv")
		if len(want) != 1000 {
			t.Fatalf("%s testset %s: got %d values, want 1000", name, suffix, len(want))
		}
		bg, err := makeGen(seedArgs(seed))
		if err != nil {
			t.Fatalf("%s testset %s constructor: %v", name, suffix, err)
		}
		for i := range want {
			got := bg.NextRaw()
			if got != want[i] {
				t.Fatalf("%s testset %s value %d: got %#x, want %#x", name, suffix, i, got, want[i])
			}
		}
	}
}

func TestMT19937RawStream(t *testing.T) {
	checkRawStream(t, "mt19937", func(seed any) (BitGen, error) { return NewMT19937(seed) })
}

func TestPCG64RawStream(t *testing.T) {
	checkRawStream(t, "pcg64", func(seed any) (BitGen, error) { return NewPCG64(seed) })
}

func TestPCG64DXSMRawStream(t *testing.T) {
	checkRawStream(t, "pcg64dxsm", func(seed any) (BitGen, error) { return NewPCG64DXSM(seed) })
}

func TestPhiloxRawStream(t *testing.T) {
	checkRawStream(t, "philox", func(seed any) (BitGen, error) { return NewPhilox(seed) })
}

func TestSFC64RawStream(t *testing.T) {
	checkRawStream(t, "sfc64", func(seed any) (BitGen, error) { return NewSFC64(seed) })
}

func checkUint32Buffering(t *testing.T, name string, makeGen func(any) (BitGen, error)) {
	t.Helper()
	seed, raw := readRawTestset(t, name+"-testset-1.csv")
	bg, err := makeGen(seedArgs(seed))
	if err != nil {
		t.Fatal(err)
	}
	for i, x := range raw {
		lo := uint32(x)
		hi := uint32(x >> 32)
		if got := bg.NextUint32(); got != lo {
			t.Fatalf("%s uint32 low half %d: got %#x, want %#x", name, i, got, lo)
		}
		if got := bg.NextUint32(); got != hi {
			t.Fatalf("%s uint32 high half %d: got %#x, want %#x", name, i, got, hi)
		}
	}
}

func checkNextDouble(t *testing.T, name string, makeGen func(any) (BitGen, error), mt19937 bool) {
	t.Helper()
	seed, raw := readRawTestset(t, name+"-testset-1.csv")
	bg, err := makeGen(seedArgs(seed))
	if err != nil {
		t.Fatal(err)
	}
	if mt19937 {
		for i := 0; i+1 < len(raw); i += 2 {
			a := uint32(raw[i]) >> 5
			b := uint32(raw[i+1]) >> 6
			want := (float64(a)*67108864.0 + float64(b)) / 9007199254740992.0
			if got := bg.NextDouble(); math.Float64bits(got) != math.Float64bits(want) {
				t.Fatalf("%s double %d: got %x, want %x", name, i/2, math.Float64bits(got), math.Float64bits(want))
			}
		}
		return
	}
	for i, x := range raw {
		want := float64(x>>11) * (1.0 / 9007199254740992.0)
		if got := bg.NextDouble(); math.Float64bits(got) != math.Float64bits(want) {
			t.Fatalf("%s double %d: got %x, want %x", name, i, math.Float64bits(got), math.Float64bits(want))
		}
	}
}

func TestUint32BufferingAndDoubleConversion(t *testing.T) {
	constructors := []struct {
		name    string
		makeGen func(any) (BitGen, error)
	}{
		{"pcg64", func(seed any) (BitGen, error) { return NewPCG64(seed) }},
		{"pcg64dxsm", func(seed any) (BitGen, error) { return NewPCG64DXSM(seed) }},
		{"philox", func(seed any) (BitGen, error) { return NewPhilox(seed) }},
		{"sfc64", func(seed any) (BitGen, error) { return NewSFC64(seed) }},
	}
	for _, test := range constructors {
		t.Run(test.name, func(t *testing.T) {
			checkUint32Buffering(t, test.name, test.makeGen)
			checkNextDouble(t, test.name, test.makeGen, false)
		})
	}
	t.Run("mt19937", func(t *testing.T) {
		checkNextDouble(t, "mt19937", func(seed any) (BitGen, error) { return NewMT19937(seed) }, true)
	})
}
