package random

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
	"testing"
)

func newLegacyMT19937(tb testing.TB, seed uint32) (*MT19937, *AugBitGen) {
	tb.Helper()
	m := &MT19937{}
	if err := m.LegacySeed(seed); err != nil {
		tb.Fatalf("LegacySeed: %v", err)
	}
	return m, &AugBitGen{BitGenerator: m}
}

func requireFloat64sAlmostEqual(tb testing.TB, got, want []float64, decimal int) {
	tb.Helper()
	if len(got) != len(want) {
		tb.Fatalf("length mismatch: got %d want %d", len(got), len(want))
	}
	tol := math.Pow(10, -float64(decimal))
	for i := range got {
		if math.Abs(got[i]-want[i]) > tol {
			tb.Fatalf("index %d: got %.17g want %.17g (all got %#v)", i, got[i], want[i], got)
		}
	}
}

func requireInt64sEqual(tb testing.TB, got, want []int64) {
	tb.Helper()
	if len(got) != len(want) {
		tb.Fatalf("length mismatch: got %d want %d", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			tb.Fatalf("index %d: got %d want %d (all got %v)", i, got[i], want[i], got)
		}
	}
}

func TestRandomStateRand(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	got := make([]float64, 6)
	StandardUniformFill(m, got)
	want := []float64{
		0.61879477158567997, 0.59162362775974664,
		0.88868358904449662, 0.89165480011560816,
		0.4575674820298663, 0.7781880808593471,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateRandn(t *testing.T) {
	_, aug := newLegacyMT19937(t, 1234567890)
	got := make([]float64, 6)
	for i := range got {
		got[i] = LegacyGauss(aug)
	}
	want := []float64{
		1.34016345771863121, 1.73759122771936081,
		1.498988344300628, -0.2286433324536169,
		2.031033998682787, 2.17032494605655257,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateRandint(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	// randint(-99, 99, size=(3, 2)), dtype long on LP64: the scalar path of
	// _rand_int64 subtracts 1 from high, then uses off=-99 and rng=197.
	out := make([]uint64, 6)
	low := int64(-99)
	BoundedUint64Fill(m, uint64(low), uint64(98-low), true, out)
	got := make([]int64, len(out))
	for i := range out {
		got[i] = int64(out[i])
	}
	want := []int64{31, 3, -52, 41, -48, -66}
	requireInt64sEqual(t, got, want)
}

func fill6Legacy(f func(*AugBitGen) float64) []float64 {
	m := &MT19937{}
	_ = m.LegacySeed(1234567890)
	aug := &AugBitGen{BitGenerator: m}
	out := make([]float64, 6)
	for i := range out {
		out[i] = f(aug)
	}
	return out
}

func fill6BitGen(f func(BitGen) float64) []float64 {
	m := &MT19937{}
	_ = m.LegacySeed(1234567890)
	out := make([]float64, 6)
	for i := range out {
		out[i] = f(m)
	}
	return out
}

func TestRandomStateBeta(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyBeta(a, .1, .9) })
	want := []float64{
		1.45341850513746058e-02, 5.31297615662868145e-04,
		1.85366619058432324e-06, 4.19214516800110563e-03,
		1.58405155108498093e-04, 1.26252891949397652e-04,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateBinomial(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	state := &BinomialState{}
	got := make([]int64, 6)
	for i := range got {
		got[i] = LegacyBinomial(m, .456, 100, state)
	}
	want := []int64{37, 43, 42, 48, 46, 45}
	requireInt64sEqual(t, got, want)
}

func TestRandomStateChisquare(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyChisquare(a, 50) })
	want := []float64{
		63.87858175501090585, 68.68407748911370447,
		65.77116116901505904, 47.09686762438974483,
		72.3828403199695174, 74.18408615260374006,
	}
	requireFloat64sAlmostEqual(t, got, want, 13)
}

func TestRandomStateDirichlet(t *testing.T) {
	_, aug := newLegacyMT19937(t, 1234567890)
	alpha := []float64{51.72840233779265162, 39.74494232180943953}
	got := make([]float64, 12)
	for i := 0; i < len(got); i += len(alpha) {
		acc := 0.0
		for j := range alpha {
			got[i+j] = LegacyStandardGamma(aug, alpha[j])
			acc += got[i+j]
		}
		invacc := 1 / acc
		for j := range alpha {
			got[i+j] *= invacc
		}
	}
	want := []float64{
		0.54539444573611562, 0.45460555426388438,
		0.62345816822039413, 0.37654183177960598,
		0.55206000085785778, 0.44793999914214233,
		0.58964023305154301, 0.41035976694845688,
		0.59266909280647828, 0.40733090719352177,
		0.56974431743975207, 0.43025568256024799,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateExponential(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyExponential(a, 1.1234) })
	want := []float64{
		1.08342649775011624, 1.00607889924557314,
		2.46628830085216721, 2.49668106809923884,
		0.68717433461363442, 1.69175666993575979,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateF(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyF(a, 12, 77) })
	want := []float64{
		1.21975394418575878, 1.75135759791559775,
		1.44803115017146489, 1.22108959480396262,
		1.02176975757740629, 1.34431827623300415,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateGamma(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyGamma(a, 5, 3) })
	want := []float64{
		24.60509188649287182, 28.54993563207210627,
		26.13476110204064184, 12.56988482927716078,
		31.71863275789960568, 33.30143302795922011,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestRandomStateGeometric(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	got := make([]int64, 6)
	for i := range got {
		got[i] = LegacyGeometric(m, .123456789)
	}
	want := []int64{8, 7, 17, 17, 5, 12}
	requireInt64sEqual(t, got, want)
}

func TestRandomStateGumbel(t *testing.T) {
	got := fill6BitGen(func(b BitGen) float64 { return Gumbel(b, .123456789, 2.0) })
	want := []float64{
		0.19591898743416816, 0.34405539668096674,
		-1.4492522252274278, -1.47374816298446865,
		1.10651090478803416, -0.69535848626236174,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateHypergeometric(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	got := make([]int64, 6)
	for i := range got {
		got[i] = LegacyHypergeometric(m, 10, 5, 14)
	}
	want := []int64{10, 10, 10, 10, 9, 9}
	requireInt64sEqual(t, got, want)
}

func TestRandomStateLaplace(t *testing.T) {
	got := fill6BitGen(func(b BitGen) float64 { return Laplace(b, .123456789, 2.0) })
	want := []float64{
		0.66599721112760157, 0.52829452552221945,
		3.12791959514407125, 3.18202813572992005,
		-0.05391065675859356, 1.74901336242837324,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateLogistic(t *testing.T) {
	got := fill6BitGen(func(b BitGen) float64 { return Logistic(b, .123456789, 2.0) })
	want := []float64{
		1.09232835305011444, 0.8648196662399954,
		4.27818590694950185, 4.33897006346929714,
		-0.21682183359214885, 2.63373365386060332,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateLognormal(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyLognormal(a, .123456789, 2.0) })
	want := []float64{
		16.50698631688883822, 36.54846706092654784,
		22.67886599981281748, 0.71617561058995771,
		65.72798501792723869, 86.84341601437161273,
	}
	requireFloat64sAlmostEqual(t, got, want, 13)
}

func TestRandomStateLogseries(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	got := make([]int64, 6)
	for i := range got {
		got[i] = LegacyLogseries(m, .923456789)
	}
	want := []int64{2, 2, 6, 17, 3, 6}
	requireInt64sEqual(t, got, want)
}

func TestRandomStateMultinomial(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	state := &BinomialState{}
	pix := make([]float64, 6)
	for i := range pix {
		pix[i] = 1.0 / 6.0
	}
	flat := make([]int64, 36)
	for off := 0; off < len(flat); off += 6 {
		LegacyMultinomial(m, 20, flat[off:off+6], pix, 6, state)
	}
	want := []int64{
		4, 3, 5, 4, 2, 2,
		5, 2, 8, 2, 2, 1,
		3, 4, 3, 6, 0, 4,
		2, 1, 4, 3, 6, 4,
		4, 4, 2, 5, 2, 3,
		4, 3, 4, 2, 3, 4,
	}
	requireInt64sEqual(t, flat, want)
}

func TestRandomStateNegativeBinomial(t *testing.T) {
	_, aug := newLegacyMT19937(t, 1234567890)
	got := make([]int64, 6)
	for i := range got {
		got[i] = LegacyNegativeBinomial(aug, 100, .12345)
	}
	want := []int64{848, 841, 892, 611, 779, 647}
	requireInt64sEqual(t, got, want)
}

func TestRandomStateNoncentralChisquare(t *testing.T) {
	_, augNC := newLegacyMT19937(t, 1234567890)
	got := make([]float64, 6)
	for i := range got {
		got[i] = LegacyNoncentralChisquare(augNC, 5, 5)
	}
	want := []float64{
		23.91905354498517511, 13.35324692733826346,
		31.22452661329736401, 16.60047399466177254,
		5.03461598262724586, 17.94973089023519464,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)

	for i := range got {
		got[i] = LegacyNoncentralChisquare(augNC, .5, .2)
	}
	want = []float64{
		1.47145377828516666, 0.15052899268012659,
		0.00943803056963588, 1.02647251615666169,
		0.332334982684171, 0.15451287602753125,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)

	_, augNC = newLegacyMT19937(t, 1234567890)
	for i := range got {
		got[i] = LegacyNoncentralChisquare(augNC, 5, 0)
	}
	want = []float64{
		9.597154162763948, 11.725484450296079,
		10.413711048138335, 3.694475922923986,
		13.484222138963087, 14.377255424602957,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestRandomStateNoncentralF(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyNoncentralF(a, 5, 2, 1) })
	want := []float64{
		1.40598099674926669, 0.34207973179285761,
		3.57715069265772545, 7.92632662577829805,
		0.43741599463544162, 1.1774208752428319,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestRandomStateNormal(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyNormal(a, .123456789, 2.0) })
	want := []float64{
		2.80378370443726244, 3.59863924443872163,
		3.121433477601256, -0.33382987590723379,
		4.18552478636557357, 4.46410668111310471,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStatePareto(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyPareto(a, .123456789) })
	want := []float64{
		2.46852460439034849e+03, 1.41286880810518346e+03,
		5.28287797029485181e+07, 6.57720981047328785e+07,
		1.40840323350391515e+02, 1.98390255135251704e+05,
	}
	// The Python test uses assert_array_almost_equal_nulp(..., nulp=30).
	for i := range got {
		if math.Abs(got[i]-want[i]) > 30*math.Nextafter(want[i], math.Inf(1))-want[i] && got[i] != want[i] {
			t.Fatalf("index %d: got %.17g want %.17g", i, got[i], want[i])
		}
	}
}

func TestRandomStatePoisson(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	got := make([]int64, 6)
	for i := range got {
		got[i] = LegacyPoisson(m, .123456789)
	}
	want := []int64{0, 0, 1, 0, 0, 0}
	requireInt64sEqual(t, got, want)
}

func TestRandomStatePower(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyPower(a, .123456789) })
	want := []float64{
		0.02048932883240791, 0.01424192241128213,
		0.38446073748535298, 0.39499689943484395,
		0.00177699707563439, 0.13115505880863756,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateRayleigh(t *testing.T) {
	got := fill6BitGen(func(b BitGen) float64 { return LegacyRayleigh(b, 10) })
	want := []float64{
		13.8882496494248393, 13.383318339044731,
		20.95413364294492098, 21.08285015800712614,
		11.06066537006854311, 17.35468505778271009,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestRandomStateStandardCauchy(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyStandardCauchy(a) })
	want := []float64{
		0.77127660196445336, -6.55601161955910605,
		0.93582023391158309, -2.07479293013759447,
		-4.74601644297011926, 0.18338989290760804,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateStandardExponential(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyStandardExponential(a) })
	want := []float64{
		0.96441739162374596, 0.89556604882105506,
		2.1953785836319808, 2.22243285392490542,
		0.6116915921431676, 1.50592546727413201,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateStandardGamma(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyStandardGamma(a, 3) })
	want := []float64{
		5.50841531318455058, 6.62953470301903103,
		5.93988484943779227, 2.31044849402133989,
		7.54838614231317084, 8.012756093271868,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestRandomStateStandardT(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyStandardT(a, 10) })
	want := []float64{
		0.97140611862659965, -0.08830486548450577,
		1.36311143689505321, -0.55317463909867071,
		-0.18473749069684214, 0.61181537341755321,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateTriangular(t *testing.T) {
	got := fill6BitGen(func(b BitGen) float64 { return Triangular(b, 5.12, 10.23, 20.34) })
	want := []float64{
		12.68117178949215784, 12.4129206149193152,
		16.20131377335158263, 16.25692138747600524,
		11.20400690911820263, 14.4978144835829923,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestRandomStateUniform(t *testing.T) {
	got := fill6BitGen(func(b BitGen) float64 { return Uniform(b, 1.23, 9.309999999999999) })
	want := []float64{
		6.99097932346268003, 6.73801597444323974,
		9.50364421400426274, 9.53130618907631089,
		5.48995325769805476, 8.47493103280052118,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateVonmises(t *testing.T) {
	got := fill6BitGen(func(b BitGen) float64 { return LegacyVonmises(b, 1.23, 1.54) })
	want := []float64{
		2.28567572673902042, 2.89163838442285037,
		0.38198375564286025, 2.57638023113890746,
		1.19153771588353052, 1.83509849681825354,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateVonmisesLarge(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	got := make([]float64, 3)
	for i := range got {
		got[i] = LegacyVonmises(m, 0, 1e7)
	}
	want := []float64{
		4.634253748521111e-04,
		3.558873596114509e-04,
		-2.337119622577433e-04,
	}
	requireFloat64sAlmostEqual(t, got, want, 8)
}

func TestRandomStateWald(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyWald(a, 1.23, 1.54) })
	want := []float64{
		3.82935265715889983, 5.13125249184285526,
		0.35045403618358717, 1.50832396872003538,
		0.24124319895843183, 0.22031101461955038,
	}
	requireFloat64sAlmostEqual(t, got, want, 14)
}

func TestRandomStateWeibull(t *testing.T) {
	got := fill6Legacy(func(a *AugBitGen) float64 { return LegacyWeibull(a, 1.23) })
	want := []float64{
		0.97097342648766727, 0.91422896443565516,
		1.89517770034962929, 1.91414357960479564,
		0.67057783752390987, 1.39494046635066793,
	}
	requireFloat64sAlmostEqual(t, got, want, 15)
}

func TestRandomStateZipf(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	got := make([]int64, 6)
	for i := range got {
		got[i] = LegacyZipf(m, 1.23)
	}
	want := []int64{66, 29, 1, 1, 3, 13}
	requireInt64sEqual(t, got, want)
}

func legacyShuffleInts(m *MT19937, x []int64) {
	for i := len(x) - 1; i >= 1; i-- {
		j := int(Interval(m, uint64(i)))
		x[i], x[j] = x[j], x[i]
	}
}

func searchsortedRight(sorted []float64, x float64) int {
	lo, hi := 0, len(sorted)
	for lo < hi {
		mid := (lo + hi) / 2
		if x < sorted[mid] {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo
}

func legacyChoiceReplaceP(m *MT19937, p []float64, n int) []int64 {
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

func legacyChoiceNoReplaceP(m *MT19937, pvals []float64, size int) []int64 {
	p := append([]float64(nil), pvals...)
	found := make([]int64, size)
	nUniq := 0
	for nUniq < size {
		x := make([]float64, size-nUniq)
		for i := range x {
			x[i] = m.NextDouble()
		}
		if nUniq > 0 {
			for i := 0; i < nUniq; i++ {
				p[found[i]] = 0
			}
		}
		cdf := make([]float64, len(p))
		acc := 0.0
		for i, v := range p {
			acc += v
			cdf[i] = acc
		}
		for i := range cdf {
			cdf[i] /= cdf[len(cdf)-1]
		}
		newv := make([]int64, len(x))
		for i, xv := range x {
			newv[i] = int64(searchsortedRight(cdf, xv))
		}
		// np.unique(new, return_index=True) returns the first occurrence of
		// each distinct value, ordered by the distinct value. The index list is
		// then sorted before taking entries from new.
		first := make(map[int64]int)
		for i, v := range newv {
			if _, ok := first[v]; !ok {
				first[v] = i
			}
		}
		indices := make([]int, 0, len(first))
		for _, idx := range first {
			indices = append(indices, idx)
		}
		for i := 1; i < len(indices); i++ {
			for j := i; j > 0 && indices[j] < indices[j-1]; j-- {
				indices[j], indices[j-1] = indices[j-1], indices[j]
			}
		}
		uniqueNew := make([]int64, len(indices))
		for i, idx := range indices {
			uniqueNew[i] = newv[idx]
		}
		copy(found[nUniq:], uniqueNew)
		nUniq += len(uniqueNew)
	}
	return found
}

func TestRandomStateChoiceUniformReplace(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	out := make([]uint64, 4)
	BoundedUint64Fill(m, 0, 3, true, out)
	got := make([]int64, 4)
	for i := range out {
		got[i] = int64(out[i])
	}
	requireInt64sEqual(t, got, []int64{2, 3, 2, 3})
}

func TestRandomStateChoiceNonuniformReplace(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	got := legacyChoiceReplaceP(m, []float64{0.4, 0.4, 0.1, 0.1}, 4)
	requireInt64sEqual(t, got, []int64{1, 1, 2, 2})
}

func TestRandomStateChoiceUniformNoReplace(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	x := []int64{0, 1, 2, 3}
	legacyShuffleInts(m, x)
	requireInt64sEqual(t, x[:3], []int64{0, 1, 3})
}

func TestRandomStateChoiceNonuniformNoReplace(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	got := legacyChoiceNoReplaceP(m, []float64{0.1, 0.3, 0.5, 0.1}, 3)
	requireInt64sEqual(t, got, []int64{2, 3, 1})
}

func TestRandomStateBytes(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	out := make([]uint32, 3)
	// randint(0, 4294967296, dtype=uint32): the open endpoint is reduced to
	// rng=0xffffffff, which the fill handles as a raw uint32 stream.
	BoundedUint32Fill(m, 0, 0xffffffff, true, out)
	got := make([]byte, 0, 10)
	for _, v := range out[:3] {
		got = append(got, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
	}
	got = got[:10]
	want := []byte{0x82, 0x55, 0x69, 0x9e, 0xff, 0x97, 0x2b, 0x57, 0x66, 0xa5}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("index %d: got %x want %x (all %x)", i, got[i], want[i], got)
		}
	}
}

func TestRandomStateShuffle(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	got := []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 0}
	legacyShuffleInts(m, got)
	requireInt64sEqual(t, got, []int64{0, 1, 9, 6, 2, 4, 5, 8, 7, 3})
}

func TestRandomStatePermutation(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	got := []int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	legacyShuffleInts(m, got)
	requireInt64sEqual(t, got, []int64{9, 0, 8, 5, 1, 3, 4, 7, 6, 2})
}

func TestRandomStateRandintRepeatabilityHashes(t *testing.T) {
	want := map[string]string{
		"bool":   "509aea74d792fb931784c4b0135392c65aec64beee12b0cc167548a2c3d31e71",
		"int16":  "7b07f1a920e46f6d0fe02314155a2330bcfd7635e708da50e536c5ebb631a7d4",
		"int32":  "e577bfed6c935de944424667e3da285012e741892dcb7051a8f1ce68ab05c92f",
		"int64":  "0fbead0b06759df2cfb55e43148822d4a1ff953c7eb19a5b08445a63bb64fa9e",
		"int8":   "001aac3a5acb935a9b186cbe14a1ca064b8bb2dd0b045d48abeacf74d0203404",
		"uint16": "7b07f1a920e46f6d0fe02314155a2330bcfd7635e708da50e536c5ebb631a7d4",
		"uint32": "e577bfed6c935de944424667e3da285012e741892dcb7051a8f1ce68ab05c92f",
		"uint64": "0fbead0b06759df2cfb55e43148822d4a1ff953c7eb19a5b08445a63bb64fa9e",
		"uint8":  "001aac3a5acb935a9b186cbe14a1ca064b8bb2dd0b045d48abeacf74d0203404",
	}

	check := func(name string, bits int, fill func(*MT19937, []byte)) {
		m, _ := newLegacyMT19937(t, 1234)
		buf := make([]byte, 1000*(bits/8))
		fill(m, buf)
		got := fmt.Sprintf("%x", sha256.Sum256(buf))
		if got != want[name] {
			t.Fatalf("%s sha256: got %s want %s", name, got, want[name])
		}
	}

	check("uint64", 64, func(m *MT19937, buf []byte) {
		out := make([]uint64, 1000)
		BoundedUint64Fill(m, 0, 5, true, out)
		for i, v := range out {
			binary.LittleEndian.PutUint64(buf[i*8:], v)
		}
	})
	check("int64", 64, func(m *MT19937, buf []byte) {
		out := make([]uint64, 1000)
		BoundedUint64Fill(m, 0, 5, true, out)
		for i, v := range out {
			binary.LittleEndian.PutUint64(buf[i*8:], uint64(int64(v)))
		}
	})
	check("uint32", 32, func(m *MT19937, buf []byte) {
		out := make([]uint32, 1000)
		BoundedUint32Fill(m, 0, 5, true, out)
		for i, v := range out {
			binary.LittleEndian.PutUint32(buf[i*4:], v)
		}
	})
	check("int32", 32, func(m *MT19937, buf []byte) {
		out := make([]uint32, 1000)
		BoundedUint32Fill(m, 0, 5, true, out)
		for i, v := range out {
			binary.LittleEndian.PutUint32(buf[i*4:], uint32(int32(v)))
		}
	})
	check("uint16", 16, func(m *MT19937, buf []byte) {
		out := make([]uint16, 1000)
		BoundedUint16Fill(m, 0, 5, true, out)
		for i, v := range out {
			binary.LittleEndian.PutUint16(buf[i*2:], v)
		}
	})
	check("int16", 16, func(m *MT19937, buf []byte) {
		out := make([]uint16, 1000)
		BoundedUint16Fill(m, 0, 5, true, out)
		for i, v := range out {
			binary.LittleEndian.PutUint16(buf[i*2:], uint16(int16(v)))
		}
	})
	check("uint8", 8, func(m *MT19937, buf []byte) {
		out := make([]uint8, 1000)
		BoundedUint8Fill(m, 0, 5, true, out)
		copy(buf, out)
	})
	check("int8", 8, func(m *MT19937, buf []byte) {
		out := make([]uint8, 1000)
		BoundedUint8Fill(m, 0, 5, true, out)
		copy(buf, out)
	})

	m, _ := newLegacyMT19937(t, 1234)
	out := make([]bool, 1000)
	BoundedBoolFill(m, false, true, true, out)
	buf := make([]byte, 1000)
	for i, v := range out {
		if v {
			buf[i] = 1
		}
	}
	got := fmt.Sprintf("%x", sha256.Sum256(buf))
	if got != want["bool"] {
		t.Fatalf("bool sha256: got %s want %s", got, want["bool"])
	}
}

func TestRandInt64FillScalarRange(t *testing.T) {
	m, _ := newLegacyMT19937(t, 1234567890)
	out := make([]int64, 6)
	err := RandInt64Fill(m, big.NewInt(-99), big.NewInt(99), true, false, out)
	if err != nil {
		t.Fatal(err)
	}
	requireInt64sEqual(t, out, []int64{31, 3, -52, 41, -48, -66})
}
