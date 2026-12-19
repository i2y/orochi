package coremath

// volatile64 returns x, which the compiler cannot know as it does not inline the
// function: the C's volatile double, so that an operation on it, such as
// z * z to raise overflow or underflow, runs instead of being folded at compile
// time.
//
//go:noinline
func volatile64(x float64) float64 { return x }

// volatile32 is volatile64 for float32.
//
//go:noinline
func volatile32(x float32) float32 { return x }

// fenvSink receives the results of the operations that raise flags, so that
// they are not removed.
var fenvSink float64

// raiseUnderflow is feraiseexcept(FE_UNDERFLOW): a multiplication whose result
// is tiny and inexact (an exact subnormal result raises nothing), which raises
// underflow, and inexact, which the C callers have raised already as their
// results are inexact.
func raiseUnderflow() {
	z := volatile64(0x1p-1022)
	fenvSink = float64(z * z)
}
