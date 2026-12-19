// The floating-point exception status of NumPy 2.5.5:
// numpy/_core/src/npymath/ieee754.cpp (npy_get_floatstatus_barrier,
// npy_clear_floatstatus_barrier, npy_get_floatstatus, npy_clear_floatstatus,
// npy_set_floatstatus_*), the NPY_FPE_* values of numpy/_core/include/numpy/npy_math.h,
// and the FloatStatus class of numpy/_core/src/common/float_status.hpp.
//
// NumPy reports floating-point errors from the hardware status flags. It clears
// them before the loops of a ufunc (or of a cast, a dot, an assignment, a scalar
// operation) and reads them after, and the loops set them on purpose (integer
// division by zero, integer overflow, the conversions to half precision). Go has no
// fenv, and a goroutine moves between OS threads, so this package reads and writes the
// flags of the thread that runs the caller (FPSR on arm64, MXCSR on amd64) and keeps
// the goroutine on that thread for as long as a bracket is open.
//
// A bracket is opened by ClearFloatstatusBarrier and closed by
// GetFloatstatusBarrier, both given the same *Barrier. NumPy's C functions take a
// char* that only keeps the compiler from moving the loop across the call; here the
// argument is the bracket's state, and the call sites stay as in C:
//
//	var b fpstatus.Barrier
//	fpstatus.ClearFloatstatusBarrier(&b)
//	... the loops ...
//	fpes := fpstatus.GetFloatstatusBarrier(&b)
//
// A caller that leaves the bracket without reading the status (an error path) calls
// b.Release. The calls are safe to repeat: clearing an open bracket does not lock the
// thread a second time, and reading or releasing a closed one does nothing more than
// read.
//
// orochi: the status is the hardware's flags, read under runtime.LockOSThread,
// because the loops of NumPy call npy_set_floatstatus_* from anywhere, with no context
// argument, and because the flags the hardware raises are the flags NumPy's own build
// on that platform raises. A bracket costs about 15 ns (Apple M4 Max), whatever the
// length of the loops; a software mechanism (software_test.go) costs in every element
// and needs a rule of its own for each operation. Where the CPU has no FMA instruction
// (amd64 below GOAMD64=v3, on such a CPU), math.FMA computes in software and raises no
// flags; and x86's FMA instruction does not raise invalid for 0 * inf + a quiet NaN,
// which ARM's does (IEEE 754 leaves it to the implementation).

package fpstatus

import "runtime"

// The flags, NPY_FPE_* of numpy/_core/include/numpy/npy_math.h (UFUNC_FPE_* are the
// same values).
const (
	FPE_DIVIDEBYZERO = 1
	FPE_OVERFLOW     = 2
	FPE_UNDERFLOW    = 4
	FPE_INVALID      = 8
)

// Supported reports whether the platform has floating-point exception flags that
// this package can read. orochi: where it is false (not arm64 and not amd64) every
// read returns 0 and every set does nothing, as NumPy's own code does where fenv.h
// does not define FE_DIVBYZERO and the others: "NumPy will not report these
// correctly, but we should still allow compiling".
const Supported = supported

// Barrier is the state of one bracket, the Go form of the char* of the
// *_floatstatus_barrier functions. The zero value is a closed bracket. A Barrier
// belongs to the goroutine that opened it and must not be copied while open.
type Barrier struct {
	locked bool
}

// ClearFloatstatusBarrier is npy_clear_floatstatus_barrier: it returns the flags that
// were set and clears them. orochi: with a non-nil b it also opens the bracket, the
// goroutine keeps its OS thread until b is closed by GetFloatstatusBarrier or
// Release. As in NumPy, the flags are tested first and cleared only when one is set
// (on x86 testing is much faster than clearing).
func ClearFloatstatusBarrier(b *Barrier) int {
	if b != nil && !b.locked {
		runtime.LockOSThread()
		b.locked = true
	}
	raw := rawGet() & rawAll
	if raw != 0 {
		rawClear(rawAll)
	}
	return decode(raw)
}

// GetFloatstatusBarrier is npy_get_floatstatus_barrier: it returns the flags that
// are set, and does not clear them. orochi: it closes the bracket of b, if one is
// open.
func GetFloatstatusBarrier(b *Barrier) int {
	fpstatus := decode(rawGet() & rawAll)
	b.Release()
	return fpstatus
}

// Release closes the bracket of b without reading the flags: the goroutine may move
// to another thread again. A nil or closed Barrier is left as it is.
func (b *Barrier) Release() {
	if b != nil && b.locked {
		b.locked = false
		runtime.UnlockOSThread()
	}
}

// ClearFloatstatus is npy_clear_floatstatus. orochi: it opens no bracket, so the flags
// it reads are those of the thread that happens to run the caller, which is the
// thread of the goroutine's open bracket if it has one. Use ClearFloatstatusBarrier.
func ClearFloatstatus() int {
	return ClearFloatstatusBarrier(nil)
}

// GetFloatstatus is npy_get_floatstatus. orochi: it opens no bracket (see
// ClearFloatstatus).
func GetFloatstatus() int {
	return GetFloatstatusBarrier(nil)
}

// ClearFloatstatusFlags is feclearexcept of C: it clears the flags of flags (FPE_*
// values, or-ed) and leaves the others as they are. It returns nothing, as the
// flags are not read.
//
// orochi: NumPy has no such function (it clears all four flags together), and
// internal/coremath uses it for the feclearexcept, feholdexcept and
// fesetexceptflag of CORE-MATH's code. It opens no bracket (see ClearFloatstatus).
// As in ClearFloatstatusBarrier, the flags are tested first and cleared only if
// one of them is set.
func ClearFloatstatusFlags(flags int) {
	mask := encode(flags)
	if rawGet()&mask != 0 {
		rawClear(mask)
	}
}

// SetFloatstatusDivbyzero is npy_set_floatstatus_divbyzero (feraiseexcept(FE_DIVBYZERO)).
// The four Set functions set the flag on the thread that runs them: inside a bracket,
// that is the bracket's thread. Outside a bracket they set a flag that the next
// ClearFloatstatusBarrier of that thread throws away.
func SetFloatstatusDivbyzero() { rawRaise(rawDivbyzero) }

// SetFloatstatusOverflow is npy_set_floatstatus_overflow.
func SetFloatstatusOverflow() { rawRaise(rawOverflow) }

// SetFloatstatusUnderflow is npy_set_floatstatus_underflow.
func SetFloatstatusUnderflow() { rawRaise(rawUnderflow) }

// SetFloatstatusInvalid is npy_set_floatstatus_invalid.
func SetFloatstatusInvalid() { rawRaise(rawInvalid) }

// decode is the return statement of npy_get_floatstatus_barrier: the platform's
// flags (FE_*) as NPY_FPE_*.
func decode(raw uint64) int {
	fpstatus := 0
	if raw&rawDivbyzero != 0 {
		fpstatus |= FPE_DIVIDEBYZERO
	}
	if raw&rawOverflow != 0 {
		fpstatus |= FPE_OVERFLOW
	}
	if raw&rawUnderflow != 0 {
		fpstatus |= FPE_UNDERFLOW
	}
	if raw&rawInvalid != 0 {
		fpstatus |= FPE_INVALID
	}
	return fpstatus
}

// encode is the inverse of decode: NPY_FPE_* flags as the platform's flags
// (FE_*). Bits that are not NPY_FPE_* flags are ignored.
func encode(fpstatus int) uint64 {
	var raw uint64
	if fpstatus&FPE_DIVIDEBYZERO != 0 {
		raw |= rawDivbyzero
	}
	if fpstatus&FPE_OVERFLOW != 0 {
		raw |= rawOverflow
	}
	if fpstatus&FPE_UNDERFLOW != 0 {
		raw |= rawUnderflow
	}
	if fpstatus&FPE_INVALID != 0 {
		raw |= rawInvalid
	}
	return raw
}
