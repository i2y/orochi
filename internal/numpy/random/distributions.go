// Translation of numpy/random/src/distributions/distributions.c and the API of
// numpy/_core/include/numpy/random/distributions.h in NumPy 2.5.5.
//
// Copyright (c) 2005-2025, NumPy Developers.
// All rights reserved. The ziggurat methods were derived from Julia and are
// distributed under the licenses in LICENSE.txt and LICENSE.md and Julia's in
// section 3.8 of THIRD_PARTY_NOTICES.md.

package random

import "math"

const betaTinyThreshold = 3e-103

// StandardUniformF translates random_standard_uniform_f.
func StandardUniformF(bitgenState BitGen) float32 {
	return nextFloat(bitgenState)
}

// StandardUniform translates random_standard_uniform.
func StandardUniform(bitgenState BitGen) float64 {
	return nextDouble(bitgenState)
}

// StandardUniformFill translates random_standard_uniform_fill.
func StandardUniformFill(bitgenState BitGen, out []float64) {
	for i := range out {
		out[i] = nextDouble(bitgenState)
	}
}

// StandardUniformFillF translates random_standard_uniform_fill_f.
func StandardUniformFillF(bitgenState BitGen, out []float32) {
	for i := range out {
		out[i] = nextFloat(bitgenState)
	}
}

func standardExponentialUnlikely(bitgenState BitGen, idx uint8, x float64) float64 {
	if idx == 0 {
		// Switch to 1.0 - U to avoid log(0.0), see GH 13361.
		return zigguratExpR - npy_log1p(-nextDouble(bitgenState))
	} else if math.FMA(fe_double[idx-1]-fe_double[idx], nextDouble(bitgenState), fe_double[idx]) < npy_exp(-x) {
		return x
	}
	return StandardExponential(bitgenState)
}

// StandardExponential translates random_standard_exponential.
func StandardExponential(bitgenState BitGen) float64 {
	ri := nextUint64(bitgenState)
	ri >>= 3
	idx := uint8(ri & 0xff)
	ri >>= 8
	x := float64(float64(ri) * we_double[idx])
	if ri < ke_double[idx] {
		return x // 98.9% of the time we return here 1st try
	}
	return standardExponentialUnlikely(bitgenState, idx, x)
}

// StandardExponentialFill translates random_standard_exponential_fill.
func StandardExponentialFill(bitgenState BitGen, out []float64) {
	for i := range out {
		out[i] = StandardExponential(bitgenState)
	}
}

func standardExponentialUnlikelyF(bitgenState BitGen, idx uint8, x float32) float32 {
	if idx == 0 {
		// Switch to 1.0 - U to avoid log(0.0), see GH 13361.
		return zigguratExpRF - npy_log1pf(-nextFloat(bitgenState))
	} else if fma32(fe_float[idx-1]-fe_float[idx], nextFloat(bitgenState), fe_float[idx]) < npy_expf(-x) {
		return x
	}
	return StandardExponentialF(bitgenState)
}

// StandardExponentialF translates random_standard_exponential_f.
func StandardExponentialF(bitgenState BitGen) float32 {
	ri := nextUint32(bitgenState)
	ri >>= 1
	idx := uint8(ri & 0xff)
	ri >>= 8
	x := float32(float32(ri) * we_float[idx])
	if ri < ke_float[idx] {
		return x // 98.9% of the time we return here 1st try
	}
	return standardExponentialUnlikelyF(bitgenState, idx, x)
}

// StandardExponentialFillF translates random_standard_exponential_fill_f.
func StandardExponentialFillF(bitgenState BitGen, out []float32) {
	for i := range out {
		out[i] = StandardExponentialF(bitgenState)
	}
}

// StandardExponentialInvFill translates random_standard_exponential_inv_fill.
func StandardExponentialInvFill(bitgenState BitGen, out []float64) {
	for i := range out {
		out[i] = -npy_log1p(-nextDouble(bitgenState))
	}
}

// StandardExponentialInvFillF translates random_standard_exponential_inv_fill_f.
func StandardExponentialInvFillF(bitgenState BitGen, out []float32) {
	for i := range out {
		out[i] = float32(-npy_log1p(float64(-nextFloat(bitgenState))))
	}
}

// StandardNormal translates random_standard_normal.
func StandardNormal(bitgenState BitGen) float64 {
	for {
		// r = e3n52sb8
		r := nextUint64(bitgenState)
		idx := int(r & 0xff)
		r >>= 8
		sign := r & 0x1
		rabs := (r >> 1) & 0x000fffffffffffff
		x := float64(float64(rabs) * wi_double[idx])
		if sign&0x1 != 0 {
			x = -x
		}
		if rabs < ki_double[idx] {
			return x // 99.3% of the time return here
		}
		if idx == 0 {
			for {
				// Switch to 1.0 - U to avoid log(0.0), see GH 13361.
				xx := float64(-zigguratNorInvR * npy_log1p(-nextDouble(bitgenState)))
				yy := -npy_log1p(-nextDouble(bitgenState))
				if yy+yy > float64(xx*xx) {
					if (rabs>>8)&0x1 != 0 {
						return -(zigguratNorR + xx)
					}
					return zigguratNorR + xx
				}
			}
		} else {
			if math.FMA(fi_double[idx-1]-fi_double[idx], nextDouble(bitgenState), fi_double[idx]) < npy_exp(float64(float64(-0.5*x)*x)) {
				return x
			}
		}
	}
}

// StandardNormalFill translates random_standard_normal_fill.
func StandardNormalFill(bitgenState BitGen, out []float64) {
	for i := range out {
		out[i] = StandardNormal(bitgenState)
	}
}

// StandardNormalF translates random_standard_normal_f.
func StandardNormalF(bitgenState BitGen) float32 {
	for {
		// r = n23sb8
		r := nextUint32(bitgenState)
		idx := int(r & 0xff)
		sign := (r >> 8) & 0x1
		rabs := (r >> 9) & 0x0007fffff
		x := float32(float32(rabs) * wi_float[idx])
		if sign&0x1 != 0 {
			x = -x
		}
		if rabs < ki_float[idx] {
			return x // 99.3% of the time return here
		}
		if idx == 0 {
			for {
				// Switch to 1.0 - U to avoid log(0.0), see GH 13361.
				xx := float32(-zigguratNorInvRF * npy_log1pf(-nextFloat(bitgenState)))
				yy := -npy_log1pf(-nextFloat(bitgenState))
				if yy+yy > float32(xx*xx) {
					if (rabs>>8)&0x1 != 0 {
						return -(zigguratNorRF + xx)
					}
					return zigguratNorRF + xx
				}
			}
		} else {
			if float64(fma32(fi_float[idx-1]-fi_float[idx], nextFloat(bitgenState), fi_float[idx])) < npy_exp(float64(float64(-0.5*float64(x))*float64(x))) {
				return x
			}
		}
	}
}

// StandardNormalFillF translates random_standard_normal_fill_f.
func StandardNormalFillF(bitgenState BitGen, out []float32) {
	for i := range out {
		out[i] = StandardNormalF(bitgenState)
	}
}

// StandardGamma translates random_standard_gamma. The caller must supply a
// non-negative shape; NumPy performs parameter validation in its Python layer.
func StandardGamma(bitgenState BitGen, shape float64) float64 {
	if shape == 1.0 {
		return StandardExponential(bitgenState)
	} else if shape == 0.0 {
		return 0.0
	} else if shape < 1.0 {
		for {
			U := nextDouble(bitgenState)
			V := StandardExponential(bitgenState)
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
				X = StandardNormal(bitgenState)
				V = math.FMA(c, X, 1.0)
				if V > 0.0 {
					break
				}
			}

			V = float64(float64(V*V) * V)
			U := nextDouble(bitgenState)
			if U < math.FMA(-float64(0.0331*(float64(X*X))), float64(X*X), 1.0) {
				return float64(b * V)
			}
			// log(0.0) ok here.
			if npy_log(U) < math.FMA(float64(0.5*X), X, float64(b*(1.-V+npy_log(V)))) {
				return float64(b * V)
			}
		}
	}
}

// StandardGammaF translates random_standard_gamma_f. The caller must supply a
// non-negative shape; NumPy performs parameter validation in its Python layer.
func StandardGammaF(bitgenState BitGen, shape float32) float32 {
	if shape == 1.0 {
		return StandardExponentialF(bitgenState)
	} else if shape == 0.0 {
		return 0.0
	} else if shape < 1.0 {
		for {
			U := nextFloat(bitgenState)
			V := StandardExponentialF(bitgenState)
			if U <= 1.0-shape {
				X := npy_powf(U, 1.0/shape)
				if X <= V {
					return X
				}
			} else {
				Y := -npy_logf((1.0 - U) / shape)
				X := npy_powf(fma32(shape, Y, 1.0-shape), 1.0/shape)
				if X <= (V + Y) {
					return X
				}
			}
		}
	} else {
		b := shape - 1.0/3.0
		c := 1.0 / npy_sqrtf(float32(9.0*b))
		for {
			var X, V float32
			for {
				X = StandardNormalF(bitgenState)
				V = fma32(c, X, 1.0)
				if V > 0.0 {
					break
				}
			}

			V = float32(float32(V*V) * V)
			U := nextFloat(bitgenState)
			if U < fma32(-float32(0.0331*(float32(X*X))), float32(X*X), 1.0) {
				return float32(b * V)
			}
			// logf(0.0) ok here.
			if npy_logf(U) < fma32(float32(0.5*X), X, float32(b*(1.0-V+npy_logf(V)))) {
				return float32(b * V)
			}
		}
	}
}

// PositiveInt64 translates random_positive_int64.
func PositiveInt64(bitgenState BitGen) int64 {
	return int64(nextUint64(bitgenState) >> 1)
}

// PositiveInt32 translates random_positive_int32.
func PositiveInt32(bitgenState BitGen) int32 {
	return int32(nextUint32(bitgenState) >> 1)
}

// PositiveInt translates random_positive_int on a 64-bit LP64 platform.
func PositiveInt(bitgenState BitGen) int64 {
	return int64(nextUint64(bitgenState) >> 1)
}

// Uint translates random_uint on a 64-bit LP64 platform.
func Uint(bitgenState BitGen) uint64 {
	return nextUint64(bitgenState)
}

// Loggam translates random_loggam. If random_loggam(k+1) is being used to
// compute log(k!) for an integer k, NumPy recommends logfactorial(k) instead.
func Loggam(x float64) float64 {
	a := [10]float64{8.333333333333333e-02, -2.777777777777778e-03,
		7.936507936507937e-04, -5.952380952380952e-04,
		8.417508417508418e-04, -1.917526917526918e-03,
		6.410256410256410e-03, -2.955065359477124e-02,
		1.796443723688307e-01, -1.39243221690590e+00}

	var n int64
	if (x == 1.0) || (x == 2.0) {
		return 0.0
	} else if x < 7.0 {
		n = int64(7.0 - x)
	} else {
		n = 0
	}
	x0 := x + float64(n)
	x2 := float64((1.0 / x0) * (1.0 / x0))
	// log(2 * M_PI)
	lg2pi := 1.8378770664093453e+00
	gl0 := a[9]
	for k := 8; k >= 0; k-- {
		gl0 = float64(gl0 * x2)
		gl0 += a[k]
	}
	gl := gl0/x0 + float64(0.5*lg2pi)
	gl = math.FMA(x0-0.5, npy_log(x0), gl) - x0
	if x < 7.0 {
		for k := int64(1); k <= n; k++ {
			gl -= npy_log(x0 - 1.0)
			x0 -= 1.0
		}
	}
	return gl
}

// Normal translates random_normal.
func Normal(bitgenState BitGen, loc, scale float64) float64 {
	return math.FMA(scale, StandardNormal(bitgenState), loc)
}

// Exponential translates random_exponential.
func Exponential(bitgenState BitGen, scale float64) float64 {
	return float64(scale * StandardExponential(bitgenState))
}

// Uniform translates random_uniform. range is the width, not the upper end.
func Uniform(bitgenState BitGen, lower, rangeWidth float64) float64 {
	return math.FMA(rangeWidth, nextDouble(bitgenState), lower)
}

// Gamma translates random_gamma.
func Gamma(bitgenState BitGen, shape, scale float64) float64 {
	return float64(scale * StandardGamma(bitgenState, shape))
}

// GammaF translates random_gamma_f.
func GammaF(bitgenState BitGen, shape, scale float32) float32 {
	return float32(scale * StandardGammaF(bitgenState, shape))
}

// Beta translates random_beta. The C implementation assumes a != 0 and b != 0;
// validation belongs to the caller.
func Beta(bitgenState BitGen, a, b float64) float64 {
	if (a <= 1.0) && (b <= 1.0) {
		if a < betaTinyThreshold && b < betaTinyThreshold {
			// When a and b are this small, the probability that the sample
			// would be a double precision float that is not 0 or 1 is less
			// than approx. 1e-100.
			U := nextDouble(bitgenState)
			if float64((a+b)*U) < a {
				return 1.0
			}
			return 0.0
		}

		// Use Johnk's algorithm.
		for {
			U := nextDouble(bitgenState)
			V := nextDouble(bitgenState)
			X := npy_pow(U, 1.0/a)
			Y := npy_pow(V, 1.0/b)
			XpY := X + Y
			// Reject if both U and V are 0.0, which is approx 1 in 10^106.
			if (XpY <= 1.0) && (U+V > 0.0) {
				if (X > 0) && (Y > 0) {
					return X / XpY
				}
				// Either X or Y underflowed to 0, so work with logarithms.
				logX := npy_log(U) / a
				logY := npy_log(V) / b
				delta := logX - logY
				if delta > 0 {
					return npy_exp(-npy_log1p(npy_exp(-delta)))
				}
				return npy_exp(delta - npy_log1p(npy_exp(delta)))
			}
		}
	}
	Ga := StandardGamma(bitgenState, a)
	Gb := StandardGamma(bitgenState, b)
	return Ga / (Ga + Gb)
}

// Chisquare translates random_chisquare.
func Chisquare(bitgenState BitGen, df float64) float64 {
	return float64(2.0 * StandardGamma(bitgenState, df/2.0))
}

// F translates random_f.
func F(bitgenState BitGen, dfnum, dfden float64) float64 {
	subexpr1 := float64(Chisquare(bitgenState, dfnum) * dfden)
	subexpr2 := float64(Chisquare(bitgenState, dfden) * dfnum)
	return subexpr1 / subexpr2
}

// StandardCauchy translates random_standard_cauchy.
func StandardCauchy(bitgenState BitGen) float64 {
	subexpr1 := StandardNormal(bitgenState)
	subexpr2 := StandardNormal(bitgenState)
	return subexpr1 / subexpr2
}

// Pareto translates random_pareto.
func Pareto(bitgenState BitGen, a float64) float64 {
	return npy_expm1(StandardExponential(bitgenState) / a)
}

// Weibull translates random_weibull.
func Weibull(bitgenState BitGen, a float64) float64 {
	if a == 0.0 {
		return 0.0
	}
	return npy_pow(StandardExponential(bitgenState), 1./a)
}

// Power translates random_power.
func Power(bitgenState BitGen, a float64) float64 {
	return npy_pow(-npy_expm1(-StandardExponential(bitgenState)), 1./a)
}

// Laplace translates random_laplace.
func Laplace(bitgenState BitGen, loc, scale float64) float64 {
	U := nextDouble(bitgenState)
	if U >= 0.5 {
		U = math.FMA(-scale, npy_log(2.0-U-U), loc)
	} else if U > 0.0 {
		U = math.FMA(scale, npy_log(U+U), loc)
	} else {
		// Reject U == 0.0 and call again to get next value.
		U = Laplace(bitgenState, loc, scale)
	}
	return U
}

// Gumbel translates random_gumbel.
func Gumbel(bitgenState BitGen, loc, scale float64) float64 {
	U := 1.0 - nextDouble(bitgenState)
	if U < 1.0 {
		return math.FMA(-scale, npy_log(-npy_log(U)), loc)
	}
	// Reject U == 1.0 and call again to get next value.
	return Gumbel(bitgenState, loc, scale)
}

// Logistic translates random_logistic.
func Logistic(bitgenState BitGen, loc, scale float64) float64 {
	U := nextDouble(bitgenState)
	if U > 0.0 {
		return math.FMA(scale, npy_log(U/(1.0-U)), loc)
	}
	// Reject U == 0.0 and call again to get next value.
	return Logistic(bitgenState, loc, scale)
}

// Lognormal translates random_lognormal.
func Lognormal(bitgenState BitGen, mean, sigma float64) float64 {
	return npy_exp(Normal(bitgenState, mean, sigma))
}

// Rayleigh translates random_rayleigh.
func Rayleigh(bitgenState BitGen, mode float64) float64 {
	return float64(mode * npy_sqrt(float64(2.0*StandardExponential(bitgenState))))
}

// StandardT translates random_standard_t.
func StandardT(bitgenState BitGen, df float64) float64 {
	num := StandardNormal(bitgenState)
	denom := StandardGamma(bitgenState, df/2)
	return float64(npy_sqrt(df/2)*num) / npy_sqrt(denom)
}

func randomPoissonMult(bitgenState BitGen, lam float64) int64 {
	enlam := npy_exp(-lam)
	X := int64(0)
	prod := 1.0
	for {
		U := nextDouble(bitgenState)
		prod = float64(prod * U)
		if prod > enlam {
			X++
		} else {
			return X
		}
	}
}

const (
	ls2pi   = 0.91893853320467267
	twelfth = 0.083333333333333333333333
)

func randomPoissonPTRS(bitgenState BitGen, lam float64) int64 {
	slam := npy_sqrt(lam)
	loglam := npy_log(lam)
	b := math.FMA(2.53, slam, 0.931)
	a := math.FMA(0.02483, b, -0.059)
	invalpha := 1.1239 + 1.1328/(b-3.4)
	vr := 0.9277 - 3.6224/(b-2)

	for {
		U := nextDouble(bitgenState) - 0.5
		V := nextDouble(bitgenState)
		us := 0.5 - npy_fabs(U)
		term := float64(2*a)/us + b
		k := int64(npy_floor(math.FMA(term, U, lam) + 0.43))
		if (us >= 0.07) && (V <= vr) {
			return k
		}
		if (k < 0) || ((us < 0.013) && (V > us)) {
			continue
		}
		// log(V) == log(0.0) ok here. If U==0.0 so that us==0.0, log is ok
		// since execution always returns before this point.
		if (npy_log(V) + npy_log(invalpha) - npy_log(a/(float64(us*us))+b)) <=
			(math.FMA(float64(k), loglam, -lam) - Loggam(float64(k)+1)) {
			return k
		}
	}
}

// Poisson translates random_poisson.
func Poisson(bitgenState BitGen, lam float64) int64 {
	if lam >= 10 {
		return randomPoissonPTRS(bitgenState, lam)
	} else if lam == 0 {
		return 0
	}
	return randomPoissonMult(bitgenState, lam)
}

// NegativeBinomial translates random_negative_binomial.
func NegativeBinomial(bitgenState BitGen, n, p float64) int64 {
	Y := Gamma(bitgenState, n, (1-p)/p)
	return Poisson(bitgenState, Y)
}

// BinomialState translates binomial_t. On the supported 64-bit LP64 target,
// NumPy's legacy long and non-legacy int64_t integer types have the same width.
type BinomialState struct {
	HasBinomial int
	PSave       float64
	NSave       int64
	R           float64
	Q           float64
	FM          float64
	M           int64
	P1          float64
	XM          float64
	XL          float64
	XR          float64
	C           float64
	Laml        float64
	Lamr        float64
	P2          float64
	P3          float64
	P4          float64
}

func absInt64(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

func minInt64Float(a int64, b float64) float64 {
	if float64(a) < b {
		return float64(a)
	}
	return b
}

func randomBinomialBTPE(bitgenState BitGen, n int64, p float64, binomial *BinomialState) int64 {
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

	// sigh ...
Step10:
	nrq = float64(float64(float64(n)*r) * q)
	u = float64(nextDouble(bitgenState) * p4)
	v = nextDouble(bitgenState)
	if u <= p1 {
		y = int64(npy_floor(math.FMA(-p1, v, xm) + u))
		goto Step60
	}

	// Step20:
	if u <= p2 {
		x = xl + (u-p1)/c
		v = math.FMA(v, c, 1.0) - npy_fabs(float64(m)-x+0.5)/p1
		if v > 1.0 {
			goto Step10
		}
		y = int64(npy_floor(x))
		goto Step50
	}

	// Step30:
	if u <= p3 {
		y = int64(npy_floor(xl + npy_log(v)/laml))
		// Reject if v==0.0 since previous cast is undefined.
		if (y < 0) || (v == 0.0) {
			goto Step10
		}
		v = float64(float64(v*(u-p2)) * laml)
		goto Step50
	}

	// Step40:
	y = int64(npy_floor(xr - npy_log(v)/lamr))
	// Reject if v==0.0 since previous cast is undefined.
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
	// log(0.0) ok here.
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
	// The third and fourth error terms are subtracted. This is a correction
	// from the original 1988 paper (Kachitvichyanukul & Schmeiser), which
	// erroneously adds all four terms.
	e1 = (13860. - (462.-(132.-(99.-140./f2)/f2)/f2)/f2) / f1 /
		166320.
	e2 = (13860. - (462.-(132.-(99.-140./z2)/z2)/z2)/z2) / z /
		166320.
	e3 = (13860. - (462.-(132.-(99.-140./x2)/x2)/x2)/x2) / x1 /
		166320.
	e4 = (13860. - (462.-(132.-(99.-140./w2)/w2)/w2)/w2) / w /
		166320.
	btpeLogThreshold = math.FMA(xm, npy_log(f1/x1), float64((float64(n-m)+0.5)*npy_log(z/w)))
	btpeLogThreshold = math.FMA(float64(y-m), npy_log(float64(w*r)/(float64(x1*q))), btpeLogThreshold)
	btpeLogThreshold = btpeLogThreshold + e1 + e2 - e3 - e4
	if A > btpeLogThreshold {
		goto Step10
	}

Step60:
	if p > 0.5 {
		y = n - y
	}

	return y
}

func randomBinomialInversion(bitgenState BitGen, n int64, p float64, binomial *BinomialState) int64 {
	var q, qn, np, px, U float64
	var X, bound int64

	if binomial.HasBinomial == 0 || binomial.NSave != n || binomial.PSave != p {
		binomial.NSave = n
		binomial.PSave = p
		binomial.HasBinomial = 1
		q = 1.0 - p
		binomial.Q = q
		qn = npy_exp(float64(float64(n) * npy_log1p(-p)))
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

// Binomial translates random_binomial.
func Binomial(bitgenState BitGen, p float64, n int64, binomial *BinomialState) int64 {
	if (n == 0) || (p == 0.0) {
		return 0
	}

	if p <= 0.5 {
		if float64(p*float64(n)) <= 30.0 {
			return randomBinomialInversion(bitgenState, n, p, binomial)
		}
		return randomBinomialBTPE(bitgenState, n, p, binomial)
	}
	q := 1.0 - p
	if float64(q*float64(n)) <= 30.0 {
		return n - randomBinomialInversion(bitgenState, n, q, binomial)
	}
	return n - randomBinomialBTPE(bitgenState, n, q, binomial)
}

// NoncentralChisquare translates random_noncentral_chisquare.
func NoncentralChisquare(bitgenState BitGen, df, nonc float64) float64 {
	if npy_isnan(nonc) {
		return math.NaN()
	}
	if nonc == 0 {
		return Chisquare(bitgenState, df)
	}
	if 1 < df {
		chi2 := Chisquare(bitgenState, df-1)
		n := StandardNormal(bitgenState) + npy_sqrt(nonc)
		return math.FMA(n, n, chi2)
	}
	i := Poisson(bitgenState, nonc/2.0)
	return Chisquare(bitgenState, df+float64(2*i))
}

// NoncentralF translates random_noncentral_f.
func NoncentralF(bitgenState BitGen, dfnum, dfden, nonc float64) float64 {
	t := float64(NoncentralChisquare(bitgenState, dfnum, nonc) * dfden)
	return t / (float64(Chisquare(bitgenState, dfden) * dfnum))
}

// Wald translates random_wald.
func Wald(bitgenState BitGen, mean, scale float64) float64 {
	Y := StandardNormal(bitgenState)
	Y = float64(float64(mean*Y) * Y)
	d := 1 + npy_sqrt(1+float64(4*scale)/Y)
	X := float64(mean * (1 - 2/d))
	U := nextDouble(bitgenState)
	if U <= mean/(mean+X) {
		return X
	}
	return float64(mean*mean) / X
}

const npyPi = 3.14159265358979323846264338328

// Vonmises translates random_vonmises.
func Vonmises(bitgenState BitGen, mu, kappa float64) float64 {
	var s float64
	if npy_isnan(kappa) {
		return math.NaN()
	}
	if kappa < 1e-8 {
		// Use a uniform for very small values of kappa.
		return float64(npyPi * math.FMA(2, nextDouble(bitgenState), -1))
	}

	// With double precision rho is zero until 1.4e-8.
	if kappa < 1e-5 {
		// Second order taylor expansion around kappa = 0; precise until
		// relatively large kappas as second order is 0.
		s = 1./kappa + kappa
	} else {
		if kappa <= 1e6 {
			// Path for 1e-5 <= kappa <= 1e6.
			r := 1 + npy_sqrt(math.FMA(float64(4*kappa), kappa, 1))
			rho := (r - npy_sqrt(float64(2*r))) / (float64(2 * kappa))
			s = math.FMA(rho, rho, 1) / (float64(2 * rho))
		} else {
			// Fallback to wrapped normal distribution for kappa > 1e6.
			result := math.FMA(npy_sqrt(1./kappa), StandardNormal(bitgenState), mu)
			// Ensure result is within bounds.
			if result < -npyPi {
				result += float64(2 * npyPi)
			}
			if result > npyPi {
				result -= float64(2 * npyPi)
			}
			return result
		}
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

// Logseries translates random_logseries.
func Logseries(bitgenState BitGen, p float64) int64 {
	r := npy_log1p(-p)

	for {
		V := nextDouble(bitgenState)
		if V >= p {
			return 1
		}
		U := nextDouble(bitgenState)
		q := -npy_expm1(float64(r * U))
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

// GeometricSearch translates random_geometric_search.
func GeometricSearch(bitgenState BitGen, p float64) int64 {
	X := int64(1)
	sum := p
	prod := p
	q := 1.0 - p
	U := nextDouble(bitgenState)
	for U > sum {
		prod = float64(prod * q)
		sum += prod
		X++
	}
	return X
}

func randomGeometricInversion(bitgenState BitGen, p float64) int64 {
	z := npy_ceil(-StandardExponential(bitgenState) / npy_log1p(-p))
	// The constant 9.223372036854776e+18 is the smallest double that is
	// larger than INT64_MAX.
	if z >= 9.223372036854776e+18 {
		return math.MaxInt64
	}
	return int64(z)
}

// Geometric translates random_geometric.
func Geometric(bitgenState BitGen, p float64) int64 {
	if p >= 0.333333333333333333333333 {
		return GeometricSearch(bitgenState, p)
	}
	return randomGeometricInversion(bitgenState, p)
}

// Zipf translates random_zipf.
func Zipf(bitgenState BitGen, a float64) int64 {
	if a >= 1025 {
		// If a exceeds 1025, the calculation of b will overflow and the loop
		// will not terminate. It is safe to simply return 1 here.
		return 1
	}
	am1 := a - 1.0
	b := npy_pow(2.0, am1)
	// Values below Umin would result in X being rejected because it is too
	// large, so there is no point in including them in the distribution of U.
	Umin := npy_pow(float64(math.MaxInt64), -am1)
	for {
		U01 := nextDouble(bitgenState)
		U := math.FMA(U01, Umin, float64(1-U01))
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

// Triangular translates random_triangular.
func Triangular(bitgenState BitGen, left, mode, right float64) float64 {
	base := right - left
	leftbase := mode - left
	ratio := leftbase / base
	leftprod := float64(leftbase * base)
	rightprod := float64((right - mode) * base)

	U := nextDouble(bitgenState)
	if U <= ratio {
		return left + npy_sqrt(float64(U*leftprod))
	}
	return right - npy_sqrt(float64((1.0-U)*rightprod))
}

func minFloat64(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
