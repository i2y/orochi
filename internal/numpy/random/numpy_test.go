// The bit generators and the distributions against the outputs of numpy.random in NumPy
// 2.5.5 (testdata/gen_numpy_random.py): the raw streams, Generator's methods (which call
// the C functions once per value with scalar parameters), float32 and the small integer
// types, the legacy RandomState, SeedSequence, advance and jumped, multinomial and the
// multivariate hypergeometric distribution.

package random

import (
	"bufio"
	"fmt"
	"math"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
)

// exactFloats are the methods whose values involve no elementary function: they are
// NumPy's bit for bit. The values of the others go through npy_math.go, which calls
// internal/coremath, correctly rounded, where NumPy calls the C library, whose results
// differ from the correctly rounded ones in the last place for some arguments, so they
// are compared within a relative 1e-12. (6073 of the 6080 values of testdata are NumPy's
// bit for bit; the others are 7 of vonmises, which takes the acos of macOS's libm,
// not correctly rounded for about 15% of arguments. With Go's math, 5721 were.)
// Integers are always compared exactly.
var exactFloats = map[string]bool{
	"random": true, "uniform": true, "triangular": true,
	"f32:random": true, "legacy:random_sample": true,
}

type numpyCall struct {
	line                 int
	bitgen, seed, method string
	params               []string
	kind                 string
	want                 []string
}

func readNumPyCalls(t *testing.T) []numpyCall {
	f, err := os.Open("testdata/numpy_random.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var calls []numpyCall
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<16), 1<<22)
	for n := 1; sc.Scan(); n++ {
		p := strings.Split(sc.Text(), "\t")
		if len(p) != 6 {
			t.Fatalf("line %d: %d fields", n, len(p))
		}
		calls = append(calls, numpyCall{n, p[0], p[1], p[2], strings.Fields(p[3]), p[4], strings.Fields(p[5])})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return calls
}

func bigOf(t *testing.T, s string) *big.Int {
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		t.Fatalf("not an integer: %q", s)
	}
	return v
}

func TestAgainstNumPy(t *testing.T) {
	calls := readNumPyCalls(t)
	if len(calls) < 400 {
		t.Fatalf("only %d calls", len(calls))
	}
	exact, close := 0, 0
	for _, c := range calls {
		got, err := runNumPyCall(t, c)
		if err != nil {
			t.Errorf("line %d: %s %s %s(%s): %v", c.line, c.bitgen, c.seed, c.method, strings.Join(c.params, " "), err)
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("line %d: %s(%s): %d values, NumPy %d", c.line, c.method, strings.Join(c.params, " "), len(got), len(c.want))
			continue
		}
		for i := range got {
			if got[i] == c.want[i] {
				exact++
				continue
			}
			if c.kind != "i" && !exactFloats[c.method] && nearlyEqual(t, c.kind, got[i], c.want[i]) {
				close++
				continue
			}
			t.Errorf("line %d: %s seed %s %s(%s): value %d is %s, NumPy's %s", c.line, c.bitgen, c.seed, c.method,
				strings.Join(c.params, " "), i, got[i], c.want[i])
			break
		}
	}
	t.Logf("%d calls: %d values the same as NumPy's, %d within 1e-12", len(calls), exact, close)
}

func nearlyEqual(t *testing.T, kind, a, b string) bool {
	x, y := floatOf(t, kind, a), floatOf(t, kind, b)
	if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
		return false
	}
	return math.Abs(x-y) <= 1e-12*math.Max(math.Abs(x), math.Abs(y))
}

func floatOf(t *testing.T, kind, s string) float64 {
	bits, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		t.Fatal(err)
	}
	if kind == "h" {
		return float64(math.Float32frombits(uint32(bits)))
	}
	return math.Float64frombits(bits)
}

func newNumPyBitGen(t *testing.T, name, seed string) BitGen {
	s := bigOf(t, seed)
	var bg BitGen
	var err error
	switch name {
	case "MT19937":
		bg, err = NewMT19937(s)
	case "PCG64":
		bg, err = NewPCG64(s)
	case "PCG64DXSM":
		bg, err = NewPCG64DXSM(s)
	case "Philox":
		bg, err = NewPhilox(s)
	case "SFC64":
		bg, err = NewSFC64(s)
	default:
		t.Fatalf("bit generator %q", name)
	}
	if err != nil {
		t.Fatal(err)
	}
	return bg
}

// runNumPyCall makes the values of the call c, as strings in the format of the file.
func runNumPyCall(t *testing.T, c numpyCall) ([]string, error) {
	n := len(c.want)
	f64 := func(v float64) string { return fmt.Sprintf("%016x", math.Float64bits(v)) }
	f32 := func(v float32) string { return fmt.Sprintf("%08x", math.Float32bits(v)) }
	i64 := func(v int64) string { return strconv.FormatInt(v, 10) }
	u64 := func(v uint64) string { return strconv.FormatUint(v, 10) }
	num := func(k int) float64 {
		v, err := strconv.ParseFloat(c.params[k], 64)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	out := make([]string, 0, n)
	switch {
	case c.bitgen == "SS":
		return seedSequenceCall(t, c)
	case strings.HasPrefix(c.method, "legacy:"):
		return legacyCall(t, c)
	}
	bg := newNumPyBitGen(t, c.bitgen, c.seed)
	var bin BinomialState
	switch c.method {
	case "raw":
		for range n {
			out = append(out, u64(bg.NextRaw()))
		}
	case "advance", "jumped":
		return advanceCall(t, c)
	case "random", "standard_normal", "standard_exponential":
		v := make([]float64, n)
		switch c.method {
		case "random":
			StandardUniformFill(bg, v)
		case "standard_normal":
			StandardNormalFill(bg, v)
		default:
			StandardExponentialFill(bg, v)
		}
		for _, x := range v {
			out = append(out, f64(x))
		}
	case "f32:random", "f32:standard_normal", "f32:standard_exponential":
		v := make([]float32, n)
		switch c.method {
		case "f32:random":
			StandardUniformFillF(bg, v)
		case "f32:standard_normal":
			StandardNormalFillF(bg, v)
		default:
			StandardExponentialFillF(bg, v)
		}
		for _, x := range v {
			out = append(out, f32(x))
		}
	case "f32:standard_gamma":
		for range n {
			out = append(out, f32(StandardGammaF(bg, float32(num(0)))))
		}
	case "integers", "u64:integers", "i64:integers":
		lo, hi := bigOf(t, c.params[0]), bigOf(t, c.params[1])
		if c.method == "u64:integers" {
			v := make([]uint64, n)
			if err := RandUint64Fill(bg, lo, hi, false, false, v); err != nil {
				return nil, err
			}
			for _, x := range v {
				out = append(out, u64(x))
			}
			break
		}
		v := make([]int64, n)
		if err := RandInt64Fill(bg, lo, hi, false, c.method == "i64:integers", v); err != nil {
			return nil, err
		}
		for _, x := range v {
			out = append(out, i64(x))
		}
	case "int8:integers", "int16:integers", "int32:integers", "uint8:integers", "uint16:integers", "uint32:integers", "bool:integers":
		return smallIntegers(t, bg, c, false)
	case "multinomial":
		return multinomialCall(t, bg, c, false)
	case "mvhg_count", "mvhg_marginals":
		nsample := bigOf(t, c.params[0]).Int64()
		var colors []int64
		var total int64
		for _, s := range c.params[1:] {
			colors = append(colors, bigOf(t, s).Int64())
			total += colors[len(colors)-1]
		}
		v := make([]int64, n)
		if c.method == "mvhg_count" {
			if err := MultivariateHypergeometricCount(bg, total, colors, nsample, n/len(colors), v); err != nil {
				return nil, err
			}
		} else {
			MultivariateHypergeometricMarginals(bg, total, colors, nsample, n/len(colors), v)
		}
		for _, x := range v {
			out = append(out, i64(x))
		}
	default:
		for range n {
			switch c.method {
			case "standard_gamma":
				out = append(out, f64(StandardGamma(bg, num(0))))
			case "normal":
				out = append(out, f64(Normal(bg, num(0), num(1))))
			case "uniform":
				// Generator.uniform passes high - low, computed in double.
				out = append(out, f64(Uniform(bg, num(0), num(1)-num(0))))
			case "exponential":
				out = append(out, f64(Exponential(bg, num(0))))
			case "gamma":
				out = append(out, f64(Gamma(bg, num(0), num(1))))
			case "beta":
				out = append(out, f64(Beta(bg, num(0), num(1))))
			case "chisquare":
				out = append(out, f64(Chisquare(bg, num(0))))
			case "f":
				out = append(out, f64(F(bg, num(0), num(1))))
			case "noncentral_chisquare":
				out = append(out, f64(NoncentralChisquare(bg, num(0), num(1))))
			case "noncentral_f":
				out = append(out, f64(NoncentralF(bg, num(0), num(1), num(2))))
			case "standard_cauchy":
				out = append(out, f64(StandardCauchy(bg)))
			case "standard_t":
				out = append(out, f64(StandardT(bg, num(0))))
			case "vonmises":
				out = append(out, f64(Vonmises(bg, num(0), num(1))))
			case "pareto":
				out = append(out, f64(Pareto(bg, num(0))))
			case "weibull":
				out = append(out, f64(Weibull(bg, num(0))))
			case "power":
				out = append(out, f64(Power(bg, num(0))))
			case "laplace":
				out = append(out, f64(Laplace(bg, num(0), num(1))))
			case "gumbel":
				out = append(out, f64(Gumbel(bg, num(0), num(1))))
			case "logistic":
				out = append(out, f64(Logistic(bg, num(0), num(1))))
			case "lognormal":
				out = append(out, f64(Lognormal(bg, num(0), num(1))))
			case "rayleigh":
				out = append(out, f64(Rayleigh(bg, num(0))))
			case "wald":
				out = append(out, f64(Wald(bg, num(0), num(1))))
			case "triangular":
				out = append(out, f64(Triangular(bg, num(0), num(1), num(2))))
			case "binomial":
				out = append(out, i64(Binomial(bg, num(1), int64(num(0)), &bin)))
			case "negative_binomial":
				out = append(out, i64(NegativeBinomial(bg, num(0), num(1))))
			case "poisson":
				out = append(out, i64(Poisson(bg, num(0))))
			case "zipf":
				out = append(out, i64(Zipf(bg, num(0))))
			case "geometric":
				out = append(out, i64(Geometric(bg, num(0))))
			case "hypergeometric":
				out = append(out, i64(Hypergeometric(bg, int64(num(0)), int64(num(1)), int64(num(2)))))
			case "logseries":
				out = append(out, i64(Logseries(bg, num(0))))
			default:
				t.Fatalf("line %d: method %q", c.line, c.method)
			}
		}
	}
	return out, nil
}

func seedSequenceCall(t *testing.T, c numpyCall) ([]string, error) {
	var entropy any
	if strings.Contains(c.seed, ",") {
		var l []*big.Int
		for _, s := range strings.Split(c.seed, ",") {
			l = append(l, bigOf(t, s))
		}
		entropy = l
	} else {
		entropy = bigOf(t, c.seed)
	}
	ss, err := NewSeedSequence(entropy, nil, 4, 0)
	if err != nil {
		return nil, err
	}
	var out []string
	add := func(v []uint64) {
		for _, x := range v {
			out = append(out, strconv.FormatUint(x, 10))
		}
	}
	switch c.method {
	case "ss:state32":
		v, err := ss.GenerateState32(8)
		if err != nil {
			return nil, err
		}
		for _, x := range v {
			out = append(out, strconv.FormatUint(uint64(x), 10))
		}
	case "ss:state64":
		v, err := ss.GenerateState64(8)
		if err != nil {
			return nil, err
		}
		add(v)
	case "ss:spawn", "ss:spawn2":
		kids, err := ss.Spawn(3)
		if c.method == "ss:spawn2" {
			if kids, err = ss.Spawn(0); err == nil {
				// a new SeedSequence, as gen_numpy_random.py makes one for each spawn
				ss, err = NewSeedSequence(entropy, nil, 4, 0)
				if err == nil {
					kids, err = ss.Spawn(2)
				}
				if err == nil {
					kids, err = kids[1].Spawn(2)
				}
			}
		}
		if err != nil {
			return nil, err
		}
		for _, k := range kids {
			v, err := k.GenerateState64(4)
			if err != nil {
				return nil, err
			}
			add(v)
		}
	default:
		t.Fatalf("line %d: method %q", c.line, c.method)
	}
	return out, nil
}

func advanceCall(t *testing.T, c numpyCall) ([]string, error) {
	seed := bigOf(t, c.seed)
	raw := func(bg BitGen) []string {
		out := make([]string, len(c.want))
		for i := range out {
			out[i] = strconv.FormatUint(bg.NextRaw(), 10)
		}
		return out
	}
	mask := new(big.Int).SetUint64(math.MaxUint64)
	word := func(d *big.Int, i int) uint64 {
		return new(big.Int).And(new(big.Int).Rsh(d, uint(64*i)), mask).Uint64()
	}
	if c.method == "jumped" {
		j, err := strconv.Atoi(c.params[0])
		if err != nil {
			t.Fatal(err)
		}
		switch c.bitgen {
		case "PCG64":
			bg, err := NewPCG64(seed)
			if err != nil {
				return nil, err
			}
			return raw(bg.Jumped(j)), nil
		case "PCG64DXSM":
			bg, err := NewPCG64DXSM(seed)
			if err != nil {
				return nil, err
			}
			return raw(bg.Jumped(j)), nil
		case "MT19937":
			bg, err := NewMT19937(seed)
			if err != nil {
				return nil, err
			}
			return raw(bg.Jumped(j)), nil
		case "Philox":
			bg, err := NewPhilox(seed)
			if err != nil {
				return nil, err
			}
			return raw(bg.Jumped(j)), nil
		}
	} else {
		d := bigOf(t, c.params[0])
		switch c.bitgen {
		case "PCG64":
			bg, err := NewPCG64(seed)
			if err != nil {
				return nil, err
			}
			bg.Advance(Uint128{High: word(d, 1), Low: word(d, 0)})
			return raw(bg), nil
		case "PCG64DXSM":
			bg, err := NewPCG64DXSM(seed)
			if err != nil {
				return nil, err
			}
			bg.Advance(Uint128{High: word(d, 1), Low: word(d, 0)})
			return raw(bg), nil
		case "Philox":
			bg, err := NewPhilox(seed)
			if err != nil {
				return nil, err
			}
			bg.Advance([4]uint64{word(d, 0), word(d, 1), word(d, 2), word(d, 3)})
			return raw(bg), nil
		}
	}
	t.Fatalf("line %d: %s of %s", c.line, c.method, c.bitgen)
	return nil, nil
}

func smallIntegers(t *testing.T, bg BitGen, c numpyCall, masked bool) ([]string, error) {
	n := len(c.want)
	lo, hi := bigOf(t, c.params[0]), bigOf(t, c.params[1])
	closed := len(c.params) > 2 && c.params[2] == "1"
	dtype := c.method[:strings.IndexByte(c.method, ':')]
	if strings.HasPrefix(c.method, "legacy:randint_") {
		dtype = strings.TrimPrefix(c.method, "legacy:randint_")
	}
	var out []string
	var err error
	switch dtype {
	case "int8":
		v := make([]int8, n)
		err = RandInt8Fill(bg, lo, hi, masked, closed, v)
		for _, x := range v {
			out = append(out, strconv.Itoa(int(x)))
		}
	case "int16":
		v := make([]int16, n)
		err = RandInt16Fill(bg, lo, hi, masked, closed, v)
		for _, x := range v {
			out = append(out, strconv.Itoa(int(x)))
		}
	case "int32":
		v := make([]int32, n)
		err = RandInt32Fill(bg, lo, hi, masked, closed, v)
		for _, x := range v {
			out = append(out, strconv.Itoa(int(x)))
		}
	case "int64":
		v := make([]int64, n)
		err = RandInt64Fill(bg, lo, hi, masked, closed, v)
		for _, x := range v {
			out = append(out, strconv.FormatInt(x, 10))
		}
	case "uint8":
		v := make([]uint8, n)
		err = RandUint8Fill(bg, lo, hi, masked, closed, v)
		for _, x := range v {
			out = append(out, strconv.Itoa(int(x)))
		}
	case "uint16":
		v := make([]uint16, n)
		err = RandUint16Fill(bg, lo, hi, masked, closed, v)
		for _, x := range v {
			out = append(out, strconv.Itoa(int(x)))
		}
	case "uint32":
		v := make([]uint32, n)
		err = RandUint32Fill(bg, lo, hi, masked, closed, v)
		for _, x := range v {
			out = append(out, strconv.FormatUint(uint64(x), 10))
		}
	case "uint64":
		v := make([]uint64, n)
		err = RandUint64Fill(bg, lo, hi, masked, closed, v)
		for _, x := range v {
			out = append(out, strconv.FormatUint(x, 10))
		}
	case "bool":
		v := make([]bool, n)
		err = RandBoolFill(bg, lo, hi, masked, closed, v)
		for _, x := range v {
			if x {
				out = append(out, "1")
			} else {
				out = append(out, "0")
			}
		}
	default:
		t.Fatalf("line %d: dtype %q", c.line, dtype)
	}
	return out, err
}

func multinomialCall(t *testing.T, bg BitGen, c numpyCall, legacy bool) ([]string, error) {
	n := bigOf(t, c.params[0]).Int64()
	var pix []float64
	for _, s := range c.params[1:] {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			t.Fatal(err)
		}
		pix = append(pix, v)
	}
	d := len(pix)
	mnix := make([]int64, len(c.want))
	var bin BinomialState
	for i := 0; i+d <= len(mnix); i += d {
		if legacy {
			LegacyMultinomial(bg, n, mnix[i:], pix, d, &bin)
		} else {
			Multinomial(bg, n, mnix[i:], pix, d, &bin)
		}
	}
	out := make([]string, len(mnix))
	for i, x := range mnix {
		out[i] = strconv.FormatInt(x, 10)
	}
	return out, nil
}

// legacyCall runs a method of RandomState(seed): MT19937 with the legacy seeding, and the
// legacy functions that mtrand.pyx calls.
func legacyCall(t *testing.T, c numpyCall) ([]string, error) {
	mt, err := NewMT19937(0)
	if err != nil {
		return nil, err
	}
	if err := mt.LegacySeed(bigOf(t, c.seed)); err != nil {
		return nil, err
	}
	aug := &AugBitGen{BitGenerator: mt}
	method := strings.TrimPrefix(c.method, "legacy:")
	n := len(c.want)
	num := func(k int) float64 {
		v, err := strconv.ParseFloat(c.params[k], 64)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	f64 := func(v float64) string { return fmt.Sprintf("%016x", math.Float64bits(v)) }
	i64 := func(v int64) string { return strconv.FormatInt(v, 10) }
	switch {
	case strings.HasPrefix(method, "randint_"):
		return smallIntegers(t, mt, c, true)
	case method == "multinomial":
		return multinomialCall(t, mt, c, true)
	case method == "random_sample":
		v := make([]float64, n)
		StandardUniformFill(mt, v)
		out := make([]string, n)
		for i, x := range v {
			out[i] = f64(x)
		}
		return out, nil
	case method == "randint":
		v := make([]int64, n)
		if err := RandInt64Fill(mt, bigOf(t, c.params[0]), bigOf(t, c.params[1]), true, false, v); err != nil {
			return nil, err
		}
		out := make([]string, n)
		for i, x := range v {
			out[i] = i64(x)
		}
		return out, nil
	}
	var bin BinomialState
	out := make([]string, 0, n)
	for range n {
		switch method {
		case "standard_normal":
			out = append(out, f64(LegacyGauss(aug)))
		case "normal":
			out = append(out, f64(LegacyNormal(aug, num(0), num(1))))
		case "standard_exponential":
			out = append(out, f64(LegacyStandardExponential(aug)))
		case "exponential":
			out = append(out, f64(LegacyExponential(aug, num(0))))
		case "standard_gamma":
			out = append(out, f64(LegacyStandardGamma(aug, num(0))))
		case "gamma":
			out = append(out, f64(LegacyGamma(aug, num(0), num(1))))
		case "beta":
			out = append(out, f64(LegacyBeta(aug, num(0), num(1))))
		case "chisquare":
			out = append(out, f64(LegacyChisquare(aug, num(0))))
		case "f":
			out = append(out, f64(LegacyF(aug, num(0), num(1))))
		case "noncentral_chisquare":
			out = append(out, f64(LegacyNoncentralChisquare(aug, num(0), num(1))))
		case "noncentral_f":
			out = append(out, f64(LegacyNoncentralF(aug, num(0), num(1), num(2))))
		case "standard_t":
			out = append(out, f64(LegacyStandardT(aug, num(0))))
		case "standard_cauchy":
			out = append(out, f64(LegacyStandardCauchy(aug)))
		case "pareto":
			out = append(out, f64(LegacyPareto(aug, num(0))))
		case "weibull":
			out = append(out, f64(LegacyWeibull(aug, num(0))))
		case "power":
			out = append(out, f64(LegacyPower(aug, num(0))))
		case "lognormal":
			out = append(out, f64(LegacyLognormal(aug, num(0), num(1))))
		case "rayleigh":
			out = append(out, f64(LegacyRayleigh(mt, num(0))))
		case "wald":
			out = append(out, f64(LegacyWald(aug, num(0), num(1))))
		case "vonmises":
			out = append(out, f64(LegacyVonmises(mt, num(0), num(1))))
		case "binomial":
			out = append(out, i64(LegacyBinomial(mt, num(1), int64(num(0)), &bin)))
		case "negative_binomial":
			out = append(out, i64(LegacyNegativeBinomial(aug, num(0), num(1))))
		case "poisson":
			out = append(out, i64(LegacyPoisson(mt, num(0))))
		case "hypergeometric":
			out = append(out, i64(LegacyHypergeometric(mt, int64(num(0)), int64(num(1)), int64(num(2)))))
		case "zipf":
			out = append(out, i64(LegacyZipf(mt, num(0))))
		case "geometric":
			out = append(out, i64(LegacyGeometric(mt, num(0))))
		case "logseries":
			out = append(out, i64(LegacyLogseries(mt, num(0))))
		default:
			t.Fatalf("line %d: method %q", c.line, c.method)
		}
	}
	return out, nil
}
