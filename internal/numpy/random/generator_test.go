package random

import (
	"math/big"
	"testing"
)

func newGeneratorMT19937(tb testing.TB, seed any) *MT19937 {
	tb.Helper()
	m, err := NewMT19937(seed)
	if err != nil {
		tb.Fatalf("NewMT19937: %v", err)
	}
	return m
}

func fill6Gen(f func(BitGen) float64) []float64 {
	m, err := NewMT19937(1234567890)
	if err != nil {
		panic(err)
	}
	out := make([]float64, 6)
	for i := range out {
		out[i] = f(m)
	}
	return out
}

func TestGeneratorRandom(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := make([]float64, 6)
	StandardUniformFill(m, got)
	want := []float64{
		0.096999199829214, 0.707517457682192,
		0.084364834598269, 0.767731206553125,
		0.665069021359413, 0.715487190596693,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorIntegers(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	out := make([]uint64, 6)
	low := int64(-99)
	BoundedUint64Fill(m, uint64(low), uint64(98-low), false, out)
	got := make([]int64, 6)
	for i := range out {
		got[i] = int64(out[i])
	}
	requireInt64sEqual(t, got, []int64{-80, -56, 41, 37, -83, -16})
}

func TestGeneratorIntegersMasked(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	// Generator uses Lemire even though this Python test is named "masked";
	// the uint32 output dtype exercises the 32-bit fill.
	out := make([]uint32, 6)
	BoundedUint32Fill(m, 0, 98, false, out)
	want := []uint32{9, 21, 70, 68, 8, 41}
	for i := range out {
		if out[i] != want[i] {
			t.Fatalf("index %d: got %d want %d (all %v)", i, out[i], want[i], out)
		}
	}
}

func TestGeneratorIntegersClosed(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	out := make([]uint64, 6)
	low := int64(-99)
	BoundedUint64Fill(m, uint64(low), uint64(99-low), false, out)
	got := make([]int64, 6)
	for i := range out {
		got[i] = int64(out[i])
	}
	requireInt64sEqual(t, got, []int64{-80, -56, 41, 38, -83, -15})
}

func TestGeneratorStandardNormal(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return StandardNormal(b) })
	want := []float64{
		-1.870934851846581, 1.25613495182354,
		-1.120190126006621, 0.342002097029821,
		0.661545174124296, 1.181113712443012,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorUniform(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Uniform(b, 1.23, 9.309999999999999) })
	want := []float64{
		2.13306255040998, 7.816987531021207,
		2.015436610109887, 8.377577533009589,
		7.421792588856135, 7.891185744455209,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorNormal(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Normal(b, .123456789, 2.0) })
	want := []float64{
		-3.618412914693162, 2.635726692647081,
		-2.116923463013243, 0.807460983059643,
		1.446547137248593, 2.485684213886024,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorBeta(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Beta(b, .1, .9) })
	want := []float64{
		1.083029353267698e-10, 2.449965303168024e-11,
		2.397085162969853e-02, 3.590779671820755e-08,
		2.830254190078299e-04, 1.744709918330393e-01,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorBinomial(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	state := &BinomialState{}
	got := make([]int64, 6)
	for i := range got {
		got[i] = Binomial(m, .456, 100, state)
	}
	requireInt64sEqual(t, got, []int64{42, 41, 42, 48, 44, 50})
}

func TestGeneratorChisquare(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Chisquare(b, 50) })
	want := []float64{
		32.9850547060149, 39.0219480493301,
		56.2006134779419, 57.3474165711485,
		55.4243733880198, 55.4209797925213,
	}
	requireFloat64sAlmostEqual(t, got, want, 13)
}

func TestGeneratorDirichlet(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	alpha := []float64{51.72840233779265162, 39.74494232180943953}
	got := make([]float64, 12)
	for i := 0; i < len(got); i += len(alpha) {
		acc := 0.0
		for j := range alpha {
			got[i+j] = StandardGamma(m, alpha[j])
			acc += got[i+j]
		}
		invacc := 1 / acc
		for j := range alpha {
			got[i+j] *= invacc
		}
	}
	want := []float64{
		0.5439892869558927, 0.45601071304410745,
		0.5588917345860708, 0.4411082654139292,
		0.5632074165063435, 0.43679258349365657,
		0.54862581112627, 0.45137418887373015,
		0.49961831357047226, 0.5003816864295278,
		0.52374806183482, 0.47625193816517997,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorExponential(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Exponential(b, 1.1234) })
	want := []float64{
		0.098845481066258, 1.560752510746964,
		0.075730916041636, 1.769098974710777,
		1.488602544592235, 2.49684815275751,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorF(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return F(b, 12, 77) })
	want := []float64{
		0.461720027077085, 1.100441958872451,
		1.100337455217484, 0.91421736740018,
		0.500811891303113, 0.826802454552058,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorGamma(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Gamma(b, 5, 3) })
	want := []float64{
		5.03850858902096, 7.9228656732049,
		18.73983605132985, 19.57961681699238,
		18.17897755150825, 18.17653912505234,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestGeneratorGeometric(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := make([]int64, 6)
	for i := range got {
		got[i] = Geometric(m, .123456789)
	}
	requireInt64sEqual(t, got, []int64{1, 11, 1, 12, 11, 17})
}

func TestGeneratorGumbel(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Gumbel(b, .123456789, 2.0) })
	want := []float64{
		4.688397515056245, -0.289514845417841,
		4.981176042584683, -0.633224272589149,
		-0.055915275687488, -0.333962478257953,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorHypergeometric(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := make([]int64, 6)
	for i := range got {
		got[i] = Hypergeometric(m, 10, 5, 14)
	}
	requireInt64sEqual(t, got, []int64{9, 9, 9, 9, 10, 9})
}

func TestGeneratorLaplace(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Laplace(b, .123456789, 2.0) })
	want := []float64{
		-3.156353949272393, 1.195863024830054,
		-3.435458081645966, 1.656882398925444,
		0.924824032467446, 1.251116432209336,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorLogistic(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Logistic(b, .123456789, 2.0) })
	want := []float64{
		-4.338584631510999, 1.890171436749954,
		-4.64547787337966, 2.514545562919217,
		1.495389489198666, 1.967827627577474,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorLognormal(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Lognormal(b, .123456789, 2.0) })
	want := []float64{
		0.0268252166335, 13.9534486483053,
		0.1204014788936, 2.2422077497792,
		4.2484199496128, 12.0093343977523,
	}
	requireFloat64sAlmostEqual(t, got, want, 13)
}

func TestGeneratorLogseries(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := make([]int64, 6)
	for i := range got {
		got[i] = Logseries(m, .923456789)
	}
	requireInt64sEqual(t, got, []int64{14, 17, 3, 18, 5, 1})
}

func TestGeneratorMultinomial(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	state := &BinomialState{}
	pix := make([]float64, 6)
	for i := range pix {
		pix[i] = 1.0 / 6.0
	}
	flat := make([]int64, 36)
	for off := 0; off < len(flat); off += 6 {
		Multinomial(m, 20, flat[off:off+6], pix, 6, state)
	}
	want := []int64{
		1, 5, 1, 6, 4, 3,
		4, 2, 6, 2, 4, 2,
		5, 3, 2, 6, 3, 1,
		4, 4, 0, 2, 3, 7,
		6, 3, 1, 5, 3, 2,
		5, 5, 3, 1, 2, 4,
	}
	requireInt64sEqual(t, flat, want)
}

func TestGeneratorNegativeBinomial(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := make([]int64, 6)
	for i := range got {
		got[i] = NegativeBinomial(m, 100, .12345)
	}
	requireInt64sEqual(t, got, []int64{543, 727, 775, 760, 600, 674})
}

func TestGeneratorNoncentralChisquare(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := make([]float64, 6)
	for i := range got {
		got[i] = NoncentralChisquare(m, 5, 5)
	}
	want := []float64{
		1.70561552362133, 15.97378184942111,
		13.71483425173724, 20.17859633310629,
		11.3615477156643, 3.67891108738029,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)

	for i := range got {
		got[i] = NoncentralChisquare(m, .5, .2)
	}
	want = []float64{
		9.41427665607629e-04, 1.70473157518850e-04,
		1.14554372041263e+00, 1.38187755933435e-03,
		1.90659181905387e+00, 1.21772577941822e+00,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)

	m = newGeneratorMT19937(t, 1234567890)
	for i := range got {
		got[i] = NoncentralChisquare(m, 5, 0)
	}
	want = []float64{
		0.82947954590419, 1.80139670767078,
		6.58720057417794, 7.00491463609814,
		6.31101879073157, 6.30982307753005,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestGeneratorNoncentralF(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return NoncentralF(b, 5, 2, 1) })
	want := []float64{
		0.060310671139, 0.23866058175939,
		0.86860246709073, 0.2668510459738,
		0.23375780078364, 1.88922102885943,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestGeneratorPareto(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Pareto(b, .123456789) })
	want := []float64{
		1.0394926776069018e+00, 7.7142534343505773e+04,
		7.2640150889064703e-01, 3.4650454783825594e+05,
		4.5852344481994740e+04, 6.5851383009539105e+07,
	}
	requireFloat64sAlmostEqual(t, got, want, 12)
}

func TestGeneratorPoisson(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := make([]int64, 6)
	for i := range got {
		got[i] = Poisson(m, .123456789)
	}
	requireInt64sEqual(t, got, []int64{0, 0, 0, 0, 0, 0})
}

func TestGeneratorPower(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Power(b, .123456789) })
	want := []float64{
		1.977857368842754e-09, 9.806792196620341e-02,
		2.482442984543471e-10, 1.527108843266079e-01,
		8.188283434244285e-02, 3.950547209346948e-01,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorRayleigh(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Rayleigh(b, 10) })
	want := []float64{
		4.19494429102666, 16.66920198906598,
		3.67184544902662, 17.74695521962917,
		16.27935397855501, 21.08355560691792,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestGeneratorStandardCauchy(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return StandardCauchy(b) })
	want := []float64{
		-1.489437778266206, -3.275389641569784,
		0.560102864910406, -0.680780916282552,
		-1.314912905226277, 0.295852965660225,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorStandardExponentialInverse(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := make([]float64, 6)
	StandardExponentialInvFill(m, got)
	want := []float64{
		0.102031839440643, 1.229350298474972,
		0.088137284693098, 1.459859985522667,
		1.093830802293668, 1.256977002164613,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorStandardGamma(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return StandardGamma(b, 3) })
	want := []float64{
		0.62970724056362, 1.22379851271008,
		3.899412530884, 4.12479964250139,
		3.74994102464584, 3.74929307690815,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestGeneratorStandardT(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return StandardT(b, 10) })
	want := []float64{
		-1.484666193042647, 0.30597891831161,
		1.056684299648085, -0.407312602088507,
		0.130704414281157, -2.038053410490321,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorTriangular(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Triangular(b, 5.12, 10.23, 20.34) })
	want := []float64{
		7.86664070590917, 13.6313848513185,
		7.68152445215983, 14.36169131136546,
		13.16105603911429, 13.72341621856971,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestGeneratorVonmises(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Vonmises(b, 1.23, 1.54) })
	want := []float64{
		1.107972248690106, 2.841536476232361,
		1.832602376042457, 1.945511926976032,
		-0.260147475776542, 2.058047492231698,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorWald(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Wald(b, 1.23, 1.54) })
	want := []float64{
		0.26871721804551, 3.2233942732115,
		2.20328374987066, 2.40958405189353,
		2.07093587449261, 0.73073890064369,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestGeneratorWeibull(t *testing.T) {
	got := fill6Gen(func(b BitGen) float64 { return Weibull(b, 1.23) })
	want := []float64{
		0.138613914769468, 1.306463419753191,
		0.111623365934763, 1.446570494646721,
		1.257145775276011, 1.914247725027957,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestGeneratorZipf(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := make([]int64, 6)
	for i := range got {
		got[i] = Zipf(m, 1.23)
	}
	requireInt64sEqual(t, got, []int64{1, 1, 10, 867, 354, 2})
}

func TestGeneratorMultivariateHypergeometricCount(t *testing.T) {
	m := newGeneratorMT19937(t, 8675309)
	got := make([]int64, 15)
	err := MultivariateHypergeometricCount(m, 12, []int64{3, 4, 5}, 5, 5, got)
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{
		2, 1, 2,
		2, 1, 2,
		1, 1, 3,
		2, 0, 3,
		2, 1, 2,
	}
	requireInt64sEqual(t, got, want)
}

func TestGeneratorMultivariateHypergeometricMarginals(t *testing.T) {
	m := newGeneratorMT19937(t, 8675309)
	got := make([]int64, 15)
	MultivariateHypergeometricMarginals(m, 100, []int64{20, 30, 50}, 50, 5, got)
	want := []int64{
		9, 17, 24,
		7, 13, 30,
		9, 15, 26,
		9, 17, 24,
		12, 14, 24,
	}
	requireInt64sEqual(t, got, want)

	m = newGeneratorMT19937(t, 8675309)
	for i := range got {
		got[i] = 0
	}
	MultivariateHypergeometricMarginals(m, 100, []int64{20, 30, 50}, 12, 5, got)
	want = []int64{
		2, 3, 7,
		5, 3, 4,
		2, 5, 5,
		5, 3, 4,
		1, 5, 6,
	}
	requireInt64sEqual(t, got, want)
}

func generatorShuffleInts(m *MT19937, x []int64, first int) {
	for i := len(x) - 1; i >= first; i-- {
		j := int(Interval(m, uint64(i)))
		x[i], x[j] = x[j], x[i]
	}
}

func generatorChoiceUniformNoReplace(m *MT19937, popSize, size int, shuffle bool) []int64 {
	idx := make([]int64, size)
	setSize := uint64(1.2 * float64(size))
	mask := genMask(setSize)
	hashSet := make([]uint64, 1+mask)
	for i := range hashSet {
		hashSet[i] = ^uint64(0)
	}
	for j := popSize - size; j < popSize; j++ {
		val := BoundedUint64(m, 0, uint64(j), 0, false)
		loc := val & mask
		for hashSet[loc] != ^uint64(0) && hashSet[loc] != val {
			loc = (loc + 1) & mask
		}
		outIdx := j - popSize + size
		if hashSet[loc] == ^uint64(0) {
			hashSet[loc] = val
			idx[outIdx] = int64(val)
		} else {
			loc = uint64(j) & mask
			for hashSet[loc] != ^uint64(0) {
				loc = (loc + 1) & mask
			}
			hashSet[loc] = uint64(j)
			idx[outIdx] = int64(j)
		}
	}
	if shuffle {
		generatorShuffleInts(m, idx, 1)
	}
	return idx
}

func generatorChoiceReplaceP(m *MT19937, p []float64, n int) []int64 {
	cdf := make([]float64, len(p))
	acc := 0.0
	for i, v := range p {
		acc += v
		cdf[i] = acc
	}
	for i := range cdf {
		cdf[i] /= cdf[len(cdf)-1]
	}
	out := make([]int64, n)
	for i := range out {
		out[i] = int64(searchsortedRight(cdf, m.NextDouble()))
	}
	return out
}

func TestGeneratorChoiceUniformReplace(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	out := make([]int64, 4)
	err := RandInt64Fill(m, big.NewInt(0), big.NewInt(4), false, false, out)
	if err != nil {
		t.Fatal(err)
	}
	requireInt64sEqual(t, out, []int64{0, 0, 2, 2})
}

func TestGeneratorChoiceNonuniformReplace(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := generatorChoiceReplaceP(m, []float64{0.4, 0.4, 0.1, 0.1}, 4)
	requireInt64sEqual(t, got, []int64{0, 1, 0, 1})
}

func TestGeneratorChoiceUniformNoReplace(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := generatorChoiceUniformNoReplace(m, 4, 3, true)
	requireInt64sEqual(t, got, []int64{2, 0, 3})
}

func TestGeneratorChoiceNonuniformNoReplace(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	// This is the same scalar-resampling probability algorithm as RandomState,
	// but consumes Generator.random's uniforms from the SeedSequence stream.
	got := legacyChoiceNoReplaceP(m, []float64{0.1, 0.3, 0.5, 0.1}, 3)
	requireInt64sEqual(t, got, []int64{0, 2, 3})
}

func TestGeneratorBytes(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	out := make([]uint32, 3)
	err := RandUint32Fill(m, big.NewInt(0), big.NewInt(4294967296), false, false, out)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 0, 10)
	for _, v := range out {
		got = append(got, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
	}
	got = got[:10]
	want := []byte{0x86, 0xf0, 0xd4, 0x18, 0xe1, 0x81, 0x09, 0x38, 0x25, 0xdd}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("index %d: got %x want %x (all %x)", i, got[i], want[i], got)
		}
	}
}

func TestGeneratorShuffle(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 0}
	generatorShuffleInts(m, got, 1)
	requireInt64sEqual(t, got, []int64{4, 1, 9, 8, 0, 5, 3, 6, 2, 7})
}

func TestGeneratorPermutation(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := []int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	generatorShuffleInts(m, got, 1)
	requireInt64sEqual(t, got, []int64{3, 0, 8, 7, 9, 4, 2, 5, 1, 6})
}

func requireFloat32sAlmostEqual(tb testing.TB, got, want []float32, decimal int) {
	tb.Helper()
	if len(got) != len(want) {
		tb.Fatalf("length mismatch: got %d want %d", len(got), len(want))
	}
	tol := float32(mathPow10(-decimal))
	for i := range got {
		if abs32(got[i]-want[i]) > tol {
			tb.Fatalf("index %d: got %.9g want %.9g (all got %#v)", i, got[i], want[i], got)
		}
	}
}

func mathPow10(n int) float64 {
	if n >= 0 {
		v := 1.0
		for i := 0; i < n; i++ {
			v *= 10
		}
		return v
	}
	v := 1.0
	for i := 0; i < -n; i++ {
		v /= 10
	}
	return v
}

func abs32(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

func TestGeneratorRandomFloat32(t *testing.T) {
	// test_random_float in test_generator_mt19937.py does not pass dtype;
	// despite its name it checks float64 output at decimal=7.
	m := newGeneratorMT19937(t, 1234567890)
	got := make([]float64, 6)
	StandardUniformFill(m, got)
	want := []float64{
		0.0969992, 0.70751746,
		0.08436483, 0.76773121,
		0.66506902, 0.71548719,
	}
	requireFloat64sAlmostEqual(t, got, want, 7)

	m = newGeneratorMT19937(t, 1234567890)
	got32 := make([]float32, 1)
	StandardUniformFillF(m, got32)
	if abs32(got32[0]-0.0969992) > 5e-8 {
		t.Fatalf("float32 scalar: got %.9g want %.9g", got32[0], 0.0969992)
	}
}

func TestGeneratorStandardGammaFloat32Scalar(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := StandardGammaF(m, 3)
	want := float32(2.9242148399353027)
	if abs32(got-want) > 5e-7 {
		t.Fatalf("got %.9g want %.9g", got, want)
	}
}

func TestGeneratorStandardGammaFloat32(t *testing.T) {
	m := newGeneratorMT19937(t, 1234567890)
	got := make([]float32, 6)
	for i := range got {
		got[i] = StandardGammaF(m, 10.0)
	}
	want := []float32{
		10.14987, 7.87012,
		9.46284, 12.56832,
		13.82495, 7.81533,
	}
	requireFloat32sAlmostEqual(t, got, want, 5)
}
