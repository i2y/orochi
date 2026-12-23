package coremath

import "github.com/i2y/orochi/internal/numpy/fpstatus"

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

// raise64 takes the result of an operation that raises flags, so that the
// operation is not removed. It is not stored: interpreters run at once.
//
//go:noinline
func raise64(float64) {}

// raise32 is raise64 for float32.
//
//go:noinline
func raise32(float32) {}

// raiseUnderflow is feraiseexcept(FE_UNDERFLOW): a multiplication whose result
// is tiny and inexact (an exact subnormal result raises nothing), which raises
// underflow, and inexact, which the C callers have raised already as their
// results are inexact.
func raiseUnderflow() {
	z := volatile64(0x1p-1022)
	raise64(float64(z * z))
}

// The C's fenv.h, on the flags of internal/numpy/fpstatus (the hardware's, as
// NumPy reads them). This file is the only non-test file of the package that
// imports fpstatus: the translated code calls the functions below, as the C's
// portable branch calls those of fenv.h, and feraiseexcept stays an operation
// that raises the flag (raiseUnderflow, or the division or multiplication that
// the C's caller makes volatile).
//
// Inexact is not tracked (doc.go): there is no FE_INEXACT, and the C's
// fetestexcept(FE_INEXACT) and fegetexceptflag(..., FE_INEXACT | ...) are
// written without it, with a comment at the call.
//
// The flags are those of the thread that runs the call. A caller that reads
// flags it has set, or that holds an environment (feholdexcept ... feupdateenv),
// runs on one thread for the whole span: the thread of the caller's
// fpstatus bracket, or one held with runtime.LockOSThread.
//
// The order of the operations. The flags are raised by the operations of the
// code, so a call that reads or clears them has to stay between the operations
// the C puts it between. Go does not order a floating-point operation against a
// call that it does not depend on: the compiler may compute y / x after the
// call that reads the flags that y / x was to raise. Therefore the functions
// below are not inlined (a call to a function that is not inlined is ordered with
// the other calls, and with the memory), and a call site where an operation
// next to the call matters passes the operation's operands or result through
// fenvPass: the result of the operation that is before the call goes through it
// before the call (t = fenvPass(y / x); fetestexcept(FE_UNDERFLOW)), and the
// operands of the operation that is after the call go through it after the call
// (feholdexcept(); y = fenvPass(y); t := y / x), so that each operation
// depends on a call that is on the right side. A call site needs this when the
// operation is written inline in the function, as the call may be moved across
// it; an operation inside a function that is not inlined, such as pow_log_1, is
// ordered as the call to that function is, and needs nothing.

// The C's flags, as fpstatus's.
const (
	FE_DIVBYZERO  = fpstatus.FPE_DIVIDEBYZERO
	FE_OVERFLOW   = fpstatus.FPE_OVERFLOW
	FE_UNDERFLOW  = fpstatus.FPE_UNDERFLOW
	FE_INVALID    = fpstatus.FPE_INVALID
	FE_ALL_EXCEPT = FE_DIVBYZERO | FE_OVERFLOW | FE_UNDERFLOW | FE_INVALID
)

// fexcept_t is the C's fexcept_t: the state of some flags, as the or of the
// flags that are set.
type fexcept_t int

// fenv_t is the C's fenv_t: the flags (the other parts of the environment, the
// rounding mode and the traps, are fixed in Go).
type fenv_t int

// fenvPass returns x. It is not inlined, so that the compiler orders the
// operations that x depends on, or that depend on the result, with the calls
// of fetestexcept and the others: see the comment above.
//
//go:noinline
func fenvPass(x float64) float64 { return x }

// fenvPass2 is fenvPass for two operands.
//
//go:noinline
func fenvPass2(x, y float64) (float64, float64) { return x, y }

// fenvPass32 is fenvPass for float32.
//
//go:noinline
func fenvPass32(x float32) float32 { return x }

// raiseFlags sets the flags of excepts, which is what the C's
// fesetexceptflag and feupdateenv do (they raise no exception: the flags are
// set, with no trap).
func raiseFlags(excepts int) {
	if excepts&FE_DIVBYZERO != 0 {
		fpstatus.SetFloatstatusDivbyzero()
	}
	if excepts&FE_OVERFLOW != 0 {
		fpstatus.SetFloatstatusOverflow()
	}
	if excepts&FE_UNDERFLOW != 0 {
		fpstatus.SetFloatstatusUnderflow()
	}
	if excepts&FE_INVALID != 0 {
		fpstatus.SetFloatstatusInvalid()
	}
}

// fetestexcept returns those of the flags of excepts that are set.
//
//go:noinline
func fetestexcept(excepts int) int {
	return fpstatus.GetFloatstatus() & excepts
}

// feclearexcept clears the flags of excepts.
//
//go:noinline
func feclearexcept(excepts int) {
	fpstatus.ClearFloatstatusFlags(excepts)
}

// fegetexceptflag is fegetexceptflag(&flag, excepts): it returns the state of
// the flags of excepts.
//
//go:noinline
func fegetexceptflag(excepts int) fexcept_t {
	return fexcept_t(fpstatus.GetFloatstatus() & excepts)
}

// fesetexceptflag is fesetexceptflag(&flag, excepts): the flags of excepts are
// set as they are in flag, set if they are set there and cleared if not; the
// others are left as they are.
//
//go:noinline
func fesetexceptflag(flag fexcept_t, excepts int) {
	fpstatus.ClearFloatstatusFlags(excepts &^ int(flag))
	raiseFlags(excepts & int(flag))
}

// feholdexcept is feholdexcept(&env): it returns the environment, which is the
// flags that are set, and clears all of them. (The C's version also installs a
// non-stop mode, which is the only mode here.)
//
//go:noinline
func feholdexcept() fenv_t {
	return fenv_t(fpstatus.ClearFloatstatus())
}

// feupdateenv is feupdateenv(&env): the flags that are raised now are kept, and
// those of env are raised: the flags are those of env or those raised since.
//
//go:noinline
func feupdateenv(env fenv_t) {
	raiseFlags(int(env))
}
