// Translates, of NumPy 2.5.5, the parts of
// numpy/_core/src/npymath/npy_math_internal.h.src and
// numpy/_core/include/numpy/npy_math.h that the loops of bool, long
// (int64) and double (float64) use: npy_sqrt, npy_pow, npy_fmod, npy_floor,
// npy_fabs, npy_copysign, npy_isnan, the C99 fmax and fmin, npy_divmod,
// npy_floor_divide, npy_remainder, npy_lshiftl and npy_rshiftl.
//
// orochi: how this differs from NumPy:
//   - The libm functions (sqrt, fmod, floor, fabs, copysign, fmax, fmin) are
//     Go's math functions, and pow is internal/coremath's, the translation of
//     CORE-MATH's correctly rounded pow. sqrt is one instruction in both, and
//     fmod, floor, fabs and copysign are exact, so their values and flags
//     are those of macOS's libm. macOS's pow rounds correctly for all but
//     about 0.1% of arguments (internal/vm/libm.go), where coremath's differs
//     from it by an ulp. coremath's pow raises the flags of IEEE 754, which
//     differ from macOS's in places: npy_pow puts back the flags that were
//     set before the call and raises those that macOS's libm raises
//     (measured in internal/numpy/fpstatus/libm_test.go): invalid for a NaN
//     from non-NaN arguments, divide-by-zero for an infinity from a zero
//     base, overflow for another infinity from finite arguments, underflow
//     for a zero or subnormal result from finite nonzero arguments.
//   - IS_ARM64_CLANG && sizeof(double) == sizeof(long double) is
//     npy_double_is_arm64_clang_longdouble: true on darwin/arm64, where
//     long double is double and NumPy is built with clang.

package core

import (
	"math"
	"runtime"

	"github.com/i2y/orochi/internal/coremath"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// npy_double_is_arm64_clang_longdouble is the condition
// IS_ARM64_CLANG && sizeof(npy_double) == sizeof(long double) of
// npy_remainder and npy_floor_divide.
const npy_double_is_arm64_clang_longdouble = runtime.GOARCH == "arm64" && runtime.GOOS == "darwin"

func npy_isnan(x float64) bool { return x != x }

func npy_sqrt(x float64) float64 { return math.Sqrt(x) }

func npy_fmod(x, y float64) float64 { return math.Mod(x, y) }

func npy_floor(x float64) float64 { return math.Floor(x) }

func npy_fabs(x float64) float64 { return math.Abs(x) }

func npy_copysign(x, y float64) float64 { return math.Copysign(x, y) }

// fmax is C99's fmax: a NaN argument is ignored. Of two zeros, +0 is the
// larger (as arm64's FMAXNM, which macOS's libm uses).
func fmax(x, y float64) float64 {
	if npy_isnan(x) {
		return y
	}
	if npy_isnan(y) {
		return x
	}
	return math.Max(x, y)
}

// fmin is C99's fmin (see fmax).
func fmin(x, y float64) float64 {
	if npy_isnan(x) {
		return y
	}
	if npy_isnan(y) {
		return x
	}
	return math.Min(x, y)
}

// npy_pow is libm's pow (see the header).
func npy_pow(x, y float64) float64 {
	before := fpstatus.GetFloatstatus()
	r := coremath.Pow(x, y)
	fpstatus.ClearFloatstatus()
	raise := before
	finite := !math.IsInf(x, 0) && !npy_isnan(x) && !math.IsInf(y, 0) && !npy_isnan(y)
	switch {
	case npy_isnan(r):
		if !npy_isnan(x) && !npy_isnan(y) {
			raise |= fpstatus.FPE_INVALID
		}
	case math.IsInf(r, 0):
		if finite {
			if x == 0 {
				raise |= fpstatus.FPE_DIVIDEBYZERO
			} else {
				raise |= fpstatus.FPE_OVERFLOW
			}
		}
	case math.Abs(r) < 0x1p-1022:
		if finite && x != 0 {
			raise |= fpstatus.FPE_UNDERFLOW
		}
	}
	npy_raise_floatstatus(raise)
	return r
}

// npy_raise_floatstatus raises the NPY_FPE_* flags of f.
func npy_raise_floatstatus(f int) {
	if f&fpstatus.FPE_DIVIDEBYZERO != 0 {
		fpstatus.SetFloatstatusDivbyzero()
	}
	if f&fpstatus.FPE_OVERFLOW != 0 {
		fpstatus.SetFloatstatusOverflow()
	}
	if f&fpstatus.FPE_UNDERFLOW != 0 {
		fpstatus.SetFloatstatusUnderflow()
	}
	if f&fpstatus.FPE_INVALID != 0 {
		fpstatus.SetFloatstatusInvalid()
	}
}

/*
 * Wrapper function for remainder edge cases
 * Internally calls npy_divmod*
 */
func npy_remainder(a, b float64) float64 {
	var mod float64

	if b == 0 ||
		(npy_double_is_arm64_clang_longdouble && (npy_isnan(a) || npy_isnan(b))) {
		/*
		 * Handle two cases:
		 * 1. in2 == 0 (and not NaN): normal fmod will give the correct
		 *    result (always NaN). `divmod` may set additional FPE for the
		 *    division by zero creating an inf.
		 * 2. ARM64 with Clang: Special handling to avoid FPE with float128
		 *    TODO: This is a workaround for a known Clang issue on ARM64 where
		 *    float128 operations trigger incorrect FPE behavior. This can be
		 *    removed once fixed:
		 *    https://github.com/llvm/llvm-project/issues/59924
		 */
		return npy_fmod(a, b)
	}

	npy_divmod(a, b, &mod)
	return mod
}

func npy_floor_divide(a, b float64) float64 {
	var div, mod float64

	if b == 0 ||
		(npy_double_is_arm64_clang_longdouble && (npy_isnan(a) || npy_isnan(b))) {
		/*
		 * Handle two cases:
		 * 1. in2 == 0 (and not NaN): normal division will give the correct
		 *    result (Inf or NaN). `divmod` may set additional FPE for the modulo
		 *    evaluating to NaN.
		 * 2. ARM64 with Clang: Special handling to avoid FPE with float128
		 *    TODO: This is a workaround for a known Clang issue on ARM64 where
		 *    float128 operations trigger incorrect FPE behavior. This can be
		 *    removed once fixed:
		 *    https://github.com/llvm/llvm-project/issues/59924
		 */
		return a / b
	}

	div = npy_divmod(a, b, &mod)
	return div
}

/*
 * Python version of divmod.
 *
 * The implementation is mostly copied from cpython 3.5.
 */
func npy_divmod(a, b float64, modulus *float64) float64 {
	var div, mod, floordiv float64

	mod = npy_fmod(a, b)
	if b == 0 {
		/* b == 0 (not NaN): return result of fmod. For IEEE is nan */
		*modulus = mod
		return a / b
	}

	/* a - mod should be very nearly an integer multiple of b */
	div = (a - mod) / b

	/* adjust fmod result to conform to Python convention of remainder */
	if mod != 0 {
		if (b < 0) != (mod < 0) {
			mod += b
			div -= 1.0
		}
	} else {
		/* if mod is zero ensure correct sign */
		mod = npy_copysign(0, b)
	}

	/* snap quotient to nearest integral value */
	if div != 0 {
		floordiv = npy_floor(div)
		if div-floordiv > 0.5 {
			floordiv += 1.0
		}
	} else {
		/* if div is zero ensure correct sign */
		floordiv = npy_copysign(0, a/b)
	}

	*modulus = mod
	return floordiv
}

// npy_lshiftl is npy_lshift for npy_long.
func npy_lshiftl(a, b int64) int64 {
	if uint64(b) < 64 {
		return a << uint64(b)
	}
	return 0
}

// npy_rshiftl is npy_rshift for npy_long.
func npy_rshiftl(a, b int64) int64 {
	if uint64(b) < 64 {
		return a >> uint64(b)
	} else if a < 0 {
		return -1 /* preserve the sign bit */
	}
	return 0
}
