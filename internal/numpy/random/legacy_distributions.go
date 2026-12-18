// Translation of numpy/random/src/legacy/legacy-distributions.c and
// numpy/random/include/legacy-distributions.h in NumPy 2.5.5.
//
// This file preserves generation code for distributions that have been
// modified since Generator was introduced, using identical code to what was in
// NumPy 1.16 so that RandomState streams do not change.
//
// Copyright (c) 2005-2025, NumPy Developers.
// All rights reserved. Distributed under the 3-clause BSD license in
// LICENSE.txt and the licenses in LICENSE.md.

package random

import "math"

// AugBitGen translates aug_bitgen_t. It carries the cached second polar-method
// normal deviate used only by RandomState's legacy distributions.
type AugBitGen struct {
	BitGenerator BitGen
	HasGauss     bool
	Gauss        float64
}

func legacyDouble(augState *AugBitGen) float64 {
	return augState.BitGenerator.NextDouble()
}

// LegacyGauss translates legacy_gauss.
func LegacyGauss(augState *AugBitGen) float64 {
	if augState.HasGauss {
		temp := augState.Gauss
		augState.HasGauss = false
		augState.Gauss = 0.0
		return temp
	}

	for {
		x1 := math.FMA(2.0, legacyDouble(augState), -1.0)
		x2 := math.FMA(2.0, legacyDouble(augState), -1.0)
		r2 := math.FMA(x1, x1, float64(x2*x2))
		if r2 >= 1.0 || r2 == 0.0 {
			continue
		}

		// Polar method, a more efficient version of the Box-Muller approach.
		f := npy_sqrt(float64(-2.0*npy_log(r2)) / r2)
		// Keep for next call.
		augState.Gauss = float64(f * x1)
		augState.HasGauss = true
		return float64(f * x2)
	}
}

// LegacyStandardExponential translates legacy_standard_exponential.
func LegacyStandardExponential(augState *AugBitGen) float64 {
	// We use -log(1-U) since U is [0, 1).
	return -npy_log(1.0 - legacyDouble(augState))
}

// LegacyStandardGamma translates legacy_standard_gamma.
func LegacyStandardGamma(augState *AugBitGen, shape float64) float64 {
	if shape == 1.0 {
		return LegacyStandardExponential(augState)
	} else if shape == 0.0 {
		return 0.0
	} else if shape < 1.0 {
		for {
			U := legacyDouble(augState)
			V := LegacyStandardExponential(augState)
			if U <= 1.0-shape {
				X := npy_pow(U, 1./shape)
				if X <= V {
					return X
				}
			} else {
				Y := -npy_log((1 - U) / shape)
				X := npy_pow(math.FMA(shape, Y, float64(1.0-shape)), 1./shape)
				if X <= (V + Y) {
					return X
				}
			}
		}
	} else {
		b := shape - 1./3.
		c := 1. / npy_sqrt(float64(9*b))
		for {
			var X, V float64
			for {
				X = LegacyGauss(augState)
				V = math.FMA(c, X, 1.0)
				if V > 0.0 {
					break
				}
			}

			V = float64(float64(V*V) * V)
			U := legacyDouble(augState)
			if U < math.FMA(-float64(0.0331*(float64(X*X))), float64(X*X), 1.0) {
				return float64(b * V)
			}
			if npy_log(U) < math.FMA(float64(0.5*X), X, float64(b*(1.-V+npy_log(V)))) {
				return float64(b * V)
			}
		}
	}
}

// LegacyGamma translates legacy_gamma.
func LegacyGamma(augState *AugBitGen, shape, scale float64) float64 {
	return float64(scale * LegacyStandardGamma(augState, shape))
}

// LegacyPareto translates legacy_pareto.
func LegacyPareto(augState *AugBitGen, a float64) float64 {
	return npy_exp(LegacyStandardExponential(augState)/a) - 1
}

// LegacyWeibull translates legacy_weibull.
func LegacyWeibull(augState *AugBitGen, a float64) float64 {
	if a == 0.0 {
		return 0.0
	}
	return npy_pow(LegacyStandardExponential(augState), 1./a)
}

// LegacyPower translates legacy_power.
func LegacyPower(augState *AugBitGen, a float64) float64 {
	return npy_pow(1-npy_exp(-LegacyStandardExponential(augState)), 1./a)
}

// LegacyChisquare translates legacy_chisquare.
func LegacyChisquare(augState *AugBitGen, df float64) float64 {
	return float64(2.0 * LegacyStandardGamma(augState, df/2.0))
}

// LegacyRayleigh translates legacy_rayleigh.
func LegacyRayleigh(bitgenState BitGen, mode float64) float64 {
	return float64(mode * npy_sqrt(float64(-2.0*npy_log1p(-nextDouble(bitgenState)))))
}

// LegacyNoncentralChisquare translates legacy_noncentral_chisquare.
func LegacyNoncentralChisquare(augState *AugBitGen, df, nonc float64) float64 {
	if nonc == 0 {
		return LegacyChisquare(augState, df)
	}
	if 1 < df {
		chi2 := LegacyChisquare(augState, df-1)
		n := LegacyGauss(augState) + npy_sqrt(nonc)
		return math.FMA(n, n, chi2)
	}
	i := Poisson(augState.BitGenerator, nonc/2.0)
	out := LegacyChisquare(augState, df+float64(2*i))
	// Insert nan guard here to avoid changing the stream.
	if npy_isnan(nonc) {
		return math.NaN()
	}
	return out
}

// LegacyNoncentralF translates legacy_noncentral_f.
func LegacyNoncentralF(augState *AugBitGen, dfnum, dfden, nonc float64) float64 {
	t := float64(LegacyNoncentralChisquare(augState, dfnum, nonc) * dfden)
	return t / (float64(LegacyChisquare(augState, dfden) * dfnum))
}

// LegacyWald translates legacy_wald.
func LegacyWald(augState *AugBitGen, mean, scale float64) float64 {
	mu2l := mean / (float64(2 * scale))
	Y := LegacyGauss(augState)
	Y = float64(float64(mean*Y) * Y)
	X := math.FMA(mu2l, Y-npy_sqrt(math.FMA(float64(4*scale), Y, float64(Y*Y))), mean)
	U := legacyDouble(augState)
	if U <= mean/(mean+X) {
		return X
	}
	return float64(mean*mean) / X
}

// LegacyNormal translates legacy_normal.
func LegacyNormal(augState *AugBitGen, loc, scale float64) float64 {
	return math.FMA(scale, LegacyGauss(augState), loc)
}

// LegacyLognormal translates legacy_lognormal.
func LegacyLognormal(augState *AugBitGen, mean, sigma float64) float64 {
	return npy_exp(LegacyNormal(augState, mean, sigma))
}

// LegacyStandardT translates legacy_standard_t.
func LegacyStandardT(augState *AugBitGen, df float64) float64 {
	num := LegacyGauss(augState)
	denom := LegacyStandardGamma(augState, df/2)
	return float64(npy_sqrt(df/2)*num) / npy_sqrt(denom)
}

// LegacyNegativeBinomial translates legacy_negative_binomial.
func LegacyNegativeBinomial(augState *AugBitGen, n, p float64) int64 {
	Y := LegacyGamma(augState, n, (1-p)/p)
	return Poisson(augState.BitGenerator, Y)
}

// LegacyStandardCauchy translates legacy_standard_cauchy.
func LegacyStandardCauchy(augState *AugBitGen) float64 {
	return LegacyGauss(augState) / LegacyGauss(augState)
}

// LegacyBeta translates legacy_beta. As in C, a and b must be non-zero;
// validation belongs to the caller.
func LegacyBeta(augState *AugBitGen, a, b float64) float64 {
	if (a <= 1.0) && (b <= 1.0) {
		// Use Johnk's algorithm.
		for {
			U := legacyDouble(augState)
			V := legacyDouble(augState)
			X := npy_pow(U, 1.0/a)
			Y := npy_pow(V, 1.0/b)

			if (X + Y) <= 1.0 {
				if X+Y > 0 {
					return X / (X + Y)
				}
				logX := npy_log(U) / a
				logY := npy_log(V) / b
				logM := logX
				if logY > logX {
					logM = logY
				}
				logX -= logM
				logY -= logM

				return npy_exp(logX - npy_log(npy_exp(logX)+npy_exp(logY)))
			}
		}
	}
	Ga := LegacyStandardGamma(augState, a)
	Gb := LegacyStandardGamma(augState, b)
	return Ga / (Ga + Gb)
}

// LegacyF translates legacy_f.
func LegacyF(augState *AugBitGen, dfnum, dfden float64) float64 {
	return (float64(LegacyChisquare(augState, dfnum) * dfden)) /
		(float64(LegacyChisquare(augState, dfden) * dfnum))
}

// LegacyExponential translates legacy_exponential.
func LegacyExponential(augState *AugBitGen, scale float64) float64 {
	return float64(scale * LegacyStandardExponential(augState))
}

func legacyRandomBinomialInversion(bitgenState BitGen, n int64, p float64, binomial *BinomialState) int64 {
	var q, qn, np, px, U float64
	var X, bound int64

	if binomial.HasBinomial == 0 || binomial.NSave != n || binomial.PSave != p {
		binomial.NSave = n
		binomial.PSave = p
		binomial.HasBinomial = 1
		q = 1.0 - p
		binomial.Q = q
		qn = npy_exp(float64(float64(n) * npy_log(q)))
		binomial.R = qn
		np = float64(float64(n) * p)
		binomial.C = np
		bound = int64(minInt64Float(n, math.FMA(10.0, npy_sqrt(math.FMA(np, q, 1.0)), np)))
		binomial.M = bound
	} else {
		q = binomial.Q
		qn = binomial.R
		np = binomial.C
		bound = binomial.M
	}
	X = 0
	px = qn
	U = nextDouble(bitgenState)
	for U > px {
		X++
		if X > bound {
			X = 0
			px = qn
			U = nextDouble(bitgenState)
		} else {
			U -= px
			px = (float64(float64(float64(n-X+1)*p) * px)) / (float64(float64(X) * q))
		}
	}
	return X
}

// BTPE implementation preserved for compatibility. The last two error terms of
// the Stirling approximation are incorrectly added.
func legacyRandomBinomialBTPE(bitgenState BitGen, n int64, p float64, binomial *BinomialState) int64 {
	var r, q, fm, p1, xm, xl, xr, c, laml, lamr, p2, p3, p4 float64
	var a, u, v, s, F, rho, t, A, nrq, x1, x2, f1, f2, z, z2, w, w2, x, kf, e1, e2, e3, e4, btpeLogThreshold float64
	var m, y, k, i int64

	if binomial.HasBinomial == 0 || binomial.NSave != n || binomial.PSave != p {
		// initialize
		binomial.NSave = n
		binomial.PSave = p
		binomial.HasBinomial = 1
		r = minFloat64(p, 1.0-p)
		binomial.R = r
		q = 1.0 - r
		binomial.Q = q
		fm = math.FMA(float64(n), r, r)
		binomial.FM = fm
		m = int64(npy_floor(binomial.FM))
		binomial.M = m
		p1 = npy_floor(math.FMA(2.195, npy_sqrt(float64(float64(float64(n)*r)*q)), float64(-4.6*q))) + 0.5
		binomial.P1 = p1
		xm = float64(m) + 0.5
		binomial.XM = xm
		xl = xm - p1
		binomial.XL = xl
		xr = xm + p1
		binomial.XR = xr
		c = 0.134 + 20.5/(15.3+float64(m))
		binomial.C = c
		a = (fm - xl) / math.FMA(-xl, r, fm)
		laml = float64(a * (1.0 + float64(a/2.0)))
		binomial.Laml = laml
		a = (xr - fm) / (float64(xr * q))
		lamr = float64(a * (1.0 + float64(a/2.0)))
		binomial.Lamr = lamr
		p2 = float64(p1 * math.FMA(2.0, c, 1.0))
		binomial.P2 = p2
		p3 = p2 + c/laml
		binomial.P3 = p3
		p4 = p3 + c/lamr
		binomial.P4 = p4
	} else {
		r = binomial.R
		q = binomial.Q
		fm = binomial.FM
		m = binomial.M
		p1 = binomial.P1
		xm = binomial.XM
		xl = binomial.XL
		xr = binomial.XR
		c = binomial.C
		laml = binomial.Laml
		lamr = binomial.Lamr
		p2 = binomial.P2
		p3 = binomial.P3
		p4 = binomial.P4
	}

Step10:
	nrq = float64(float64(float64(n)*r) * q)
	u = float64(nextDouble(bitgenState) * p4)
	v = nextDouble(bitgenState)
	if u <= p1 {
		y = int64(npy_floor(math.FMA(-p1, v, xm) + u))
		goto Step60
	}

	if u <= p2 {
		x = xl + (u-p1)/c
		v = math.FMA(v, c, 1.0) - npy_fabs(float64(m)-x+0.5)/p1
		if v > 1.0 {
			goto Step10
		}
		y = int64(npy_floor(x))
		goto Step50
	}

	if u <= p3 {
		y = int64(npy_floor(xl + npy_log(v)/laml))
		if (y < 0) || (v == 0.0) {
			goto Step10
		}
		v = float64(float64(v*(u-p2)) * laml)
		goto Step50
	}

	y = int64(npy_floor(xr - npy_log(v)/lamr))
	if (y > n) || (v == 0.0) {
		goto Step10
	}
	v = float64(float64(v*(u-p3)) * lamr)

Step50:
	k = absInt64(y - m)
	if (k > 20) && (float64(k) < (float64(nrq/2.0) - 1)) {
		goto Step52
	}

	s = r / q
	a = float64(s * float64(n+1))
	F = 1.0
	if m < y {
		for i = m + 1; i <= y; i++ {
			F = float64(F * (a/float64(i) - s))
		}
	} else if m > y {
		for i = y + 1; i <= m; i++ {
			F /= (a/float64(i) - s)
		}
	}
	if v > F {
		goto Step10
	}
	goto Step60

Step52:
	kf = float64(k)
	rho = float64((kf / nrq) * ((math.FMA(kf, float64(kf/3.0+0.625), 0.16666666666666666))/nrq + 0.5))
	t = float64(-k*k) / (float64(2 * nrq))
	A = npy_log(v)
	if A < (t - rho) {
		goto Step60
	}
	if A > (t + rho) {
		goto Step10
	}

	x1 = float64(y) + 1
	f1 = float64(m) + 1
	z = float64(n) + 1 - float64(m)
	w = float64(n) - float64(y) + 1
	x2 = float64(x1 * x1)
	f2 = float64(f1 * f1)
	z2 = float64(z * z)
	w2 = float64(w * w)
	// The last two terms are subtracted in the corrected version.
	e1 = (13680. - (462.-(132.-(99.-140./f2)/f2)/f2)/f2) / f1 /
		166320.
	e2 = (13680. - (462.-(132.-(99.-140./z2)/z2)/z2)/z2) / z /
		166320.
	e3 = (13680. - (462.-(132.-(99.-140./x2)/x2)/x2)/x2) / x1 /
		166320.
	e4 = (13680. - (462.-(132.-(99.-140./w2)/w2)/w2)/w2) / w /
		166320.
	btpeLogThreshold = math.FMA(xm, npy_log(f1/x1), float64((float64(n-m)+0.5)*npy_log(z/w)))
	btpeLogThreshold = math.FMA(float64(y-m), npy_log(float64(w*r)/(float64(x1*q))), btpeLogThreshold)
	btpeLogThreshold = btpeLogThreshold + e1 + e2 + e3 + e4
	if A > btpeLogThreshold {
		goto Step10
	}

Step60:
	if p > 0.5 {
		y = n - y
	}

	return y
}

func legacyRandomBinomialOriginal(bitgenState BitGen, p float64, n int64, binomial *BinomialState) int64 {
	if p <= 0.5 {
		if float64(p*float64(n)) <= 30.0 {
			return legacyRandomBinomialInversion(bitgenState, n, p, binomial)
		}
		return legacyRandomBinomialBTPE(bitgenState, n, p, binomial)
	}
	q := 1.0 - p
	if float64(q*float64(n)) <= 30.0 {
		return n - legacyRandomBinomialInversion(bitgenState, n, q, binomial)
	}
	return n - legacyRandomBinomialBTPE(bitgenState, n, q, binomial)
}

// LegacyBinomial translates legacy_random_binomial.
func LegacyBinomial(bitgenState BitGen, p float64, n int64, binomial *BinomialState) int64 {
	return legacyRandomBinomialOriginal(bitgenState, p, n, binomial)
}

func legacyRandomHypergeometricHyp(bitgenState BitGen, good, bad, sample int64) int64 {
	d1 := bad + good - sample
	d2 := float64(minInt64(bad, good))

	y := d2
	k := sample
	for y > 0.0 {
		u := nextDouble(bitgenState)
		y -= float64(int64(npy_floor(u + y/float64(d1+k))))
		k--
		if k == 0 {
			break
		}
	}
	z := int64(d2 - y)
	if good > bad {
		z = sample - z
	}
	return z
}

func legacyRandomHypergeometricHRUA(bitgenState BitGen, good, bad, sample int64) int64 {
	mingoodbad := minInt64(good, bad)
	popsize := good + bad
	maxgoodbad := maxInt64(good, bad)
	m := minInt64(sample, popsize-sample)
	d4 := float64(mingoodbad) / float64(popsize)
	d5 := 1.0 - d4
	d6 := math.FMA(float64(m), d4, 0.5)
	d7 := npy_sqrt(float64(float64(float64(float64(popsize-m)*float64(sample))*d4)*d5)/float64(popsize-1) + 0.5)
	d8 := math.FMA(hypergeometricD1, d7, hypergeometricD2)
	d9 := int64(npy_floor(float64(float64(m+1)*float64(mingoodbad+1)) / float64(popsize+2)))
	d10 := Loggam(float64(d9)+1) + Loggam(float64(mingoodbad-d9)+1) +
		Loggam(float64(m-d9)+1) + Loggam(float64(maxgoodbad-m+d9)+1)
	d11 := minFloat64(float64(minInt64(m, mingoodbad))+1.0, npy_floor(math.FMA(16, d7, d6)))
	// 16 for 16-decimal-digit precision in D1 and D2.

	var Z int64
	for {
		X := nextDouble(bitgenState)
		Y := nextDouble(bitgenState)
		W := d6 + float64(d8*(Y-0.5))/X

		// fast rejection:
		if (W < 0.0) || (W >= d11) {
			continue
		}

		Z = int64(npy_floor(W))
		T := d10 - (Loggam(float64(Z)+1) + Loggam(float64(mingoodbad-Z)+1) +
			Loggam(float64(m-Z)+1) + Loggam(float64(maxgoodbad-m+Z)+1))

		// fast acceptance:
		if math.FMA(X, float64(4.0-X), -3.0) <= T {
			break
		}

		// fast rejection:
		if float64(X*(X-T)) >= 1 {
			continue
		}
		// log(0.0) is ok here, since execution always accepts.
		if float64(2.0*npy_log(X)) <= T {
			break // acceptance
		}
	}

	// This is a correction to HRUA* by Ivan Frohne in rv.py.
	if good > bad {
		Z = m - Z
	}

	// Another fix from rv.py to allow sample to exceed popsize/2.
	if m < sample {
		Z = good - Z
	}

	return Z
}

func legacyRandomHypergeometricOriginal(bitgenState BitGen, good, bad, sample int64) int64 {
	if sample > 10 {
		return legacyRandomHypergeometricHRUA(bitgenState, good, bad, sample)
	} else if sample > 0 {
		return legacyRandomHypergeometricHyp(bitgenState, good, bad, sample)
	}
	return 0
}

// LegacyHypergeometric translates legacy_random_hypergeometric.
func LegacyHypergeometric(bitgenState BitGen, good, bad, sample int64) int64 {
	return legacyRandomHypergeometricOriginal(bitgenState, good, bad, sample)
}

// LegacyPoisson translates legacy_random_poisson.
func LegacyPoisson(bitgenState BitGen, lam float64) int64 {
	return Poisson(bitgenState, lam)
}

// LegacyZipf translates legacy_random_zipf.
func LegacyZipf(bitgenState BitGen, a float64) int64 {
	am1 := a - 1.0
	b := npy_pow(2.0, am1)
	for {
		U := 1.0 - nextDouble(bitgenState)
		V := nextDouble(bitgenState)
		X := npy_floor(npy_pow(U, -1.0/am1))
		// The real result may be above what can be represented in a signed
		// long. This is a rejection algorithm, so reject that value.
		if X > float64(math.MaxInt64) || X < 1.0 {
			continue
		}

		T := npy_pow(1.0+1.0/X, am1)
		if float64(float64(V*X)*(T-1.0))/(b-1.0) <= T/b {
			return int64(X)
		}
	}
}

func legacyGeometricInversion(bitgenState BitGen, p float64) int64 {
	return int64(npy_ceil(npy_log1p(-nextDouble(bitgenState)) / npy_log(1-p)))
}

// LegacyGeometric translates legacy_random_geometric.
func LegacyGeometric(bitgenState BitGen, p float64) int64 {
	if p >= 0.333333333333333333333333 {
		return GeometricSearch(bitgenState, p)
	}
	return legacyGeometricInversion(bitgenState, p)
}

// LegacyMultinomial translates legacy_random_multinomial. pix must have length
// d and mnix must have length at least d, as the C function trusts its caller.
func LegacyMultinomial(bitgenState BitGen, n int64, mnix []int64, pix []float64, d int, binomial *BinomialState) {
	// Mirrors random_multinomial but dispatches to legacy_random_binomial,
	// since bug fixes to random_binomial would otherwise change the
	// RandomState stream.
	remainingP := 1.0
	dn := n
	for j := 0; j < d-1; j++ {
		mnix[j] = LegacyBinomial(bitgenState, pix[j]/remainingP, dn, binomial)
		dn = dn - mnix[j]
		if dn <= 0 {
			break
		}
		remainingP -= pix[j]
	}
	if dn > 0 {
		mnix[d-1] = dn
	}
}

// LegacyVonmises translates legacy_vonmises.
func LegacyVonmises(bitgenState BitGen, mu, kappa float64) float64 {
	var s float64
	if npy_isnan(kappa) {
		return math.NaN()
	}
	if kappa < 1e-8 {
		return float64(npyPi * math.FMA(2, nextDouble(bitgenState), -1))
	}

	// With double precision rho is zero until 1.4e-8.
	if kappa < 1e-5 {
		// Second order taylor expansion around kappa = 0; precise until
		// relatively large kappas as second order is 0.
		s = 1./kappa + kappa
	} else {
		// Path for 1e-5 <= kappa.
		r := 1 + npy_sqrt(math.FMA(float64(4*kappa), kappa, 1))
		rho := (r - npy_sqrt(float64(2*r))) / (float64(2 * kappa))
		s = math.FMA(rho, rho, 1) / (float64(2 * rho))
	}

	var W float64
	for {
		U := nextDouble(bitgenState)
		Z := npy_cos(float64(npyPi * U))
		W = math.FMA(s, Z, 1) / (s + Z)
		Y := float64(kappa * (s - W))
		V := nextDouble(bitgenState)
		// V==0.0 is ok here since Y >= 0 always leads to accept, while
		// Y < 0 always rejects.
		if (math.FMA(Y, float64(2-Y), -V) >= 0) || (npy_log(Y/V)+1-Y >= 0) {
			break
		}
	}

	U := nextDouble(bitgenState)
	result := npy_acos(W)
	if U < 0.5 {
		result = -result
	}
	result += mu
	neg := result < 0
	mod := npy_fabs(result)
	mod = npy_fmod(mod+npyPi, float64(2*npyPi)) - npyPi
	if neg {
		mod *= -1
	}

	return mod
}

// LegacyLogseries translates legacy_logseries.
func LegacyLogseries(bitgenState BitGen, p float64) int64 {
	r := npy_log(1.0 - p)

	for {
		V := nextDouble(bitgenState)
		if V >= p {
			return 1
		}
		U := nextDouble(bitgenState)
		q := 1.0 - npy_exp(float64(r*U))
		if V <= float64(q*q) {
			result := int64(npy_floor(1 + npy_log(V)/npy_log(q)))
			if (result < 1) || (V == 0.0) {
				continue
			}
			return result
		}
		if V >= q {
			return 1
		}
		return 2
	}
}
