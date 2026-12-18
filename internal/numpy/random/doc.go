// Package random is the C core of numpy.random in NumPy 2.5.5, translated to Go: the bit
// generators, SeedSequence, and the distributions that numpy.random.Generator and the
// legacy RandomState call.
//
//   - The bit generators MT19937, PCG64, PCG64DXSM, Philox and SFC64, and SplitMix64,
//     with NumPy's seeding, advance and jumped. Their streams are NumPy's bit for bit.
//   - SeedSequence (bit_generator.pyx), with generate_state and spawn.
//   - The distributions of distributions.c, random_hypergeometric.c and the
//     multivariate hypergeometric files, the bounded integers of
//     _bounded_integers.pyx.in, and the legacy distributions of RandomState
//     (legacy-distributions.c), which take an AugBitGen.
//
// There is one Go function for each C function, called once for each value as
// Generator's methods call the C ones. Where clang (-ffp-contract=on, NumPy's build)
// fuses a multiplication into an addition or a subtraction, the Go code calls math.FMA
// or fma32; elsewhere a conversion rounds the product, so that the results do not depend
// on the fusing of the Go compiler.
//
// The elementary functions (exp, log, pow and the others) go through npymath.go, which
// calls Go's math. Its results differ from the C library's in the last places for some
// arguments, so the values of the distributions that use them can too, and so, rarely,
// can an integer distribution that compares such a value. The bit generators, the
// integers and the distributions without elementary functions give NumPy's values bit
// for bit (numpy_test.go).
//
// C's long is int64 here, as on macOS and Linux. NumPy's long has 32 bits on Windows, so
// there a legacy distribution whose value does not fit in 32 bits gives other values.
package random
