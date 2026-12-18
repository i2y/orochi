// The platforms without a reader of the floating-point exception flags in this
// package: see Supported. NumPy 2.5.5 (ieee754.cpp defines FE_DIVBYZERO and the
// others as 0 where fenv.h lacks them).

//go:build !arm64 && !amd64

package fpstatus

const supported = false

const (
	rawInvalid   = 1
	rawDivbyzero = 2
	rawOverflow  = 4
	rawUnderflow = 8
	rawAll       = 15
)

func rawGet() uint64  { return 0 }
func rawClear(uint64) {}
func rawRaise(uint64) {}
