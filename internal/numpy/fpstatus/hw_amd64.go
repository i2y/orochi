// The amd64 side of the floating-point exception status: the flags are the sticky
// bits of MXCSR, which the SSE instructions that Go uses for float32 and float64 set
// (Go does not use the x87 unit on amd64). numpy/_core/src/npymath/ieee754.cpp reaches
// them through fetestexcept, feclearexcept and feraiseexcept of the C library; glibc
// and the macOS libm read and write MXCSR (and the x87 status word, which Go code
// never changes). NumPy 2.5.5.

package fpstatus

const supported = true

// The bits of MXCSR (Intel SDM, Vol. 1, 10.2.3): IE, ZE, OE and UE. DE (denormal
// operand, bit 1) and PE (precision, bit 5) are not among the flags NumPy reads.
const (
	rawInvalid   = 1 << 0
	rawDivbyzero = 1 << 2
	rawOverflow  = 1 << 3
	rawUnderflow = 1 << 4
	rawAll       = rawInvalid | rawDivbyzero | rawOverflow | rawUnderflow
)

// rawGet returns the flag bits of MXCSR.
func rawGet() uint64

// rawClear clears the bits of mask in MXCSR.
func rawClear(mask uint64)

// rawRaise sets the bits of bits in MXCSR.
func rawRaise(bits uint64)
