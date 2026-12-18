// Translation of numpy/random/src/distributions/random_mvhg_count.c and
// random_mvhg_marginals.c in NumPy 2.5.5.
//
// Copyright (c) 2005-2025, NumPy Developers.
// All rights reserved. Distributed under the 3-clause BSD license in
// LICENSE.txt and the licenses in LICENSE.md.

package random

import "errors"

// MultivariateHypergeometricCount translates
// random_multivariate_hypergeometric_count. Preconditions match C: colors are
// non-negative, total is their sum, 0 <= nsample <= total, and variates has
// length at least numVariates*numColors and is zero initialized. Unlike C,
// allocation failure is not representable as a return value in Go; malformed
// sizes are reported as errors instead of invoking undefined behavior.
func MultivariateHypergeometricCount(bitgenState BitGen, total int64, colors []int64, nsample int64, numVariates int, variates []int64) error {
	numColors := len(colors)
	if total == 0 || nsample == 0 || numVariates == 0 {
		// Nothing to do.
		return nil
	}
	if total < 0 || numVariates < 0 || len(variates) < numVariates*numColors {
		return errors.New("invalid multivariate hypergeometric sizes")
	}

	choices := make([]int, total)

	// If colors contains, for example, [3 2 5], then choices will contain
	// [0 0 0 1 1 2 2 2 2 2].
	k := 0
	for i := 0; i < numColors; i++ {
		for j := int64(0); j < colors[i]; j++ {
			choices[k] = i
			k++
		}
	}

	moreThanHalf := nsample > total/2
	if moreThanHalf {
		nsample = total - nsample
	}

	for i := 0; i < numVariates*numColors; i += numColors {
		// Fisher-Yates shuffle, but only loop through the first nsample
		// entries of choices.
		for j := int64(0); j < nsample; j++ {
			kk := j + int64(Interval(bitgenState, uint64(total-j-1)))
			tmp := choices[kk]
			choices[kk] = choices[j]
			choices[j] = tmp
		}
		// Count the number of occurrences of each value in choices[:nsample].
		for j := int64(0); j < nsample; j++ {
			variates[i+choices[j]]++
		}

		if moreThanHalf {
			for kk := 0; kk < numColors; kk++ {
				variates[i+kk] = colors[kk] - variates[i+kk]
			}
		}
	}

	return nil
}

// MultivariateHypergeometricMarginals translates
// random_multivariate_hypergeometric_marginals. Preconditions match C:
// numColors > 0, colors are non-negative, total is their sum,
// 0 <= nsample <= total, and variates has length at least
// numVariates*numColors and is zero initialized.
func MultivariateHypergeometricMarginals(bitgenState BitGen, total int64, colors []int64, nsample int64, numVariates int, variates []int64) {
	numColors := len(colors)
	if total == 0 || nsample == 0 || numVariates == 0 {
		// Nothing to do.
		return
	}

	moreThanHalf := nsample > total/2
	if moreThanHalf {
		nsample = total - nsample
	}

	for i := 0; i < numVariates*numColors; i += numColors {
		numToSample := nsample
		remaining := total
		for j := 0; numToSample > 0 && j+1 < numColors; j++ {
			remaining -= colors[j]
			r := Hypergeometric(bitgenState, colors[j], remaining, numToSample)
			variates[i+j] = r
			numToSample -= r
		}

		if numToSample > 0 {
			variates[i+numColors-1] = numToSample
		}

		if moreThanHalf {
			for k := 0; k < numColors; k++ {
				variates[i+k] = colors[k] - variates[i+k]
			}
		}
	}
}
