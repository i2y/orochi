// The arm64 side of the floating-point exception status: the flags are the
// cumulative bits of FPSR, which the hardware sets when a floating-point instruction
// of the thread raises an exception (the traps are off, as in every Go program).
// numpy/_core/src/npymath/ieee754.cpp reaches them through fetestexcept,
// feclearexcept and feraiseexcept of the C library, which read and write the same
// register. NumPy 2.5.5.

package fpstatus

const supported = true

// The bits of FPSR (Arm ARM, FPSR): IOC, DZC, OFC and UFC. IXC (inexact, bit 4) and
// IDC (input denormal, bit 7) are not among the flags NumPy reads.
const (
	rawInvalid   = 1 << 0
	rawDivbyzero = 1 << 1
	rawOverflow  = 1 << 2
	rawUnderflow = 1 << 3
	rawAll       = rawInvalid | rawDivbyzero | rawOverflow | rawUnderflow
)

// rawGet returns FPSR.
func rawGet() uint64

// rawClear clears the bits of mask in FPSR.
func rawClear(mask uint64)

// rawRaise sets the bits of bits in FPSR.
func rawRaise(bits uint64)
