package coremath

import "testing"

// quick reports whether the tests use their reduced sets of random inputs: in
// the default run, whose time is a part of the project's test suite, and with
// -short. With -coremath.full the tests use the full sets (and every hard case
// of CORE-MATH, and all the float32s for the float32 functions). The edge
// cases and the sampled hard cases of testdata/*.wc are in every run.
func quick() bool { return testing.Short() || !*full }

// count returns the size of a random set: n with -coremath.full, and the
// smaller reduced in the default run and with -short.
func count(n, reduced int) int {
	if quick() {
		return reduced
	}
	return n
}
