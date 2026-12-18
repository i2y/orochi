// Translation of numpy/random/src/distributions/random_hypergeometric.c in
// NumPy 2.5.5.
//
// Copyright (c) 2005-2025, NumPy Developers.
// All rights reserved. Distributed under the 3-clause BSD license in
// LICENSE.txt and the licenses in LICENSE.md.

package random

import "math"

func hypergeometricSample(bitgenState BitGen, good, bad, sample int64) int64 {
	total := good + bad
	var computedSample int64
	if sample > total/2 {
		computedSample = total - sample
	} else {
		computedSample = sample
	}

	remainingTotal := total
	remainingGood := good

	for (computedSample > 0) && (remainingGood > 0) && (remainingTotal > remainingGood) {
		// random_interval returns an integer in [0, max] inclusive, so
		// decrement remainingTotal before passing it.
		remainingTotal--
		if int64(Interval(bitgenState, uint64(remainingTotal))) < remainingGood {
			// Selected a "good" one, so decrement remainingGood.
			remainingGood--
		}
		computedSample--
	}

	if remainingTotal == remainingGood {
		// Only "good" choices are left.
		remainingGood -= computedSample
	}

	var result int64
	if sample > total/2 {
		result = remainingGood
	} else {
		result = good - remainingGood
	}
	return result
}

const (
	hypergeometricD1 = 1.7155277699214135 // 2*sqrt(2/e)
	hypergeometricD2 = 0.8989161620588988 // 3 - 2*sqrt(3/e)
)

func hypergeometricHRUA(bitgenState BitGen, good, bad, sample int64) int64 {
	popsize := good + bad
	computedSample := minInt64(sample, popsize-sample)
	mingoodbad := minInt64(good, bad)
	maxgoodbad := maxInt64(good, bad)

	// Variables that do not match Stadlober (1989):
	//   here          Stadlober
	//   mingoodbad    M
	//   popsize       N
	//   computedSample n
	p := float64(mingoodbad) / float64(popsize)
	q := float64(maxgoodbad) / float64(popsize)

	// mu is the mean of the distribution.
	mu := float64(float64(computedSample) * p)

	a := mu + 0.5

	// var is the variance of the distribution.
	variance := (float64(float64(float64(float64(popsize-computedSample)*
		float64(computedSample))*p)*q) / float64(popsize-1))

	c := npy_sqrt(variance + 0.5)

	// h is 2*s_hat (Stadlober's thesis (1989), Eq. (5.17); or Stadlober
	// (1990), Eq. 8).
	h := math.FMA(hypergeometricD1, c, hypergeometricD2)

	m := int64(npy_floor(float64(float64(computedSample+1)*float64(mingoodbad+1)) /
		float64(popsize+2)))

	g := Logfactorial(m) +
		Logfactorial(mingoodbad-m) +
		Logfactorial(computedSample-m) +
		Logfactorial(maxgoodbad-computedSample+m)

	// b is the upper bound for random samples.
	b := minFloat64(float64(minInt64(computedSample, mingoodbad)+1), npy_floor(math.FMA(16, c, a)))

	var K int64
	for {
		U := nextDouble(bitgenState)
		V := nextDouble(bitgenState) // "U star" in Stadlober (1989)
		X := a + float64(h*(V-0.5))/U

		// fast rejection:
		if (X < 0.0) || (X >= b) {
			continue
		}

		K = int64(npy_floor(X))

		gp := Logfactorial(K) +
			Logfactorial(mingoodbad-K) +
			Logfactorial(computedSample-K) +
			Logfactorial(maxgoodbad-computedSample+K)

		T := g - gp

		// fast acceptance:
		if math.FMA(U, float64(4.0-U), -3.0) <= T {
			break
		}

		// fast rejection:
		if float64(U*(U-T)) >= 1 {
			continue
		}

		if float64(2.0*npy_log(U)) <= T {
			// acceptance
			break
		}
	}

	if good > bad {
		K = computedSample - K
	}

	if computedSample < sample {
		K = good - K
	}

	return K
}

// Hypergeometric translates random_hypergeometric. Preconditions match the C
// implementation: good, bad and sample are non-negative, good+bad does not
// overflow, and sample <= good+bad.
func Hypergeometric(bitgenState BitGen, good, bad, sample int64) int64 {
	if (sample >= 10) && (sample <= good+bad-10) {
		// This will use the ratio-of-uniforms method.
		return hypergeometricHRUA(bitgenState, good, bad, sample)
	}
	// The simpler implementation is faster for small samples.
	return hypergeometricSample(bitgenState, good, bad, sample)
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
