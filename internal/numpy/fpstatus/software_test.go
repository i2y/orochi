// A prototype of the software mechanism, kept here to measure it and to show what it
// has to do (see the report of the lane): the loops compute the flags from their
// operands and results, the way the hardware would have raised them. It is not used
// by the package.

package fpstatus

import "math"

const minNormal = 0x1p-1022

// swState is what a software mechanism has to thread through every loop, because the
// loops of NumPy call npy_set_floatstatus_* with no context argument.
type swState struct{ flags int }

// swAdd: the flags of a+b are invalid (inf-inf), overflow (an infinity from finite
// operands). A sum is exact when it is subnormal, so it never underflows.
func swAddSlow(s *swState, a, b, r float64) {
	if r != r {
		if a == a && b == b {
			s.flags |= FPE_INVALID
		}
	} else if math.IsInf(r, 0) && !math.IsInf(a, 0) && !math.IsInf(b, 0) {
		s.flags |= FPE_OVERFLOW
	}
}

func swAdd(s *swState, out, a, b []float64) {
	for i := range out {
		r := a[i] + b[i]
		if r-r != 0 { // NaN or infinity
			swAddSlow(s, a[i], b[i], r)
		}
		out[i] = r
	}
}

// swMul: invalid (0*inf), overflow, and underflow, which needs the inexact test: the
// product is tiny and not exact. Whether a result that rounds up to the smallest
// normal number was tiny is the "tininess before or after rounding" choice, which
// differs between arm64 (before) and amd64 (after rounding to the destination
// precision); a software mechanism has to pick one for all platforms.
func swMulSlow(s *swState, a, b, r float64) {
	switch {
	case r != r:
		if a == a && b == b {
			s.flags |= FPE_INVALID
		}
	case math.IsInf(r, 0):
		if !math.IsInf(a, 0) && !math.IsInf(b, 0) {
			s.flags |= FPE_OVERFLOW
		}
	default: // |r| < minNormal
		if a != 0 && b != 0 && math.FMA(a, b, -r) != 0 {
			s.flags |= FPE_UNDERFLOW
		}
	}
}

func swMul(s *swState, out, a, b []float64) {
	for i := range out {
		r := a[i] * b[i]
		if r-r != 0 || math.Abs(r) < minNormal {
			swMulSlow(s, a[i], b[i], r)
		}
		out[i] = r
	}
}

func swDivSlow(s *swState, a, b, r float64) {
	switch {
	case r != r:
		if a == a && b == b {
			s.flags |= FPE_INVALID
		}
	case math.IsInf(r, 0):
		if b == 0 {
			s.flags |= FPE_DIVIDEBYZERO
		} else if !math.IsInf(a, 0) {
			s.flags |= FPE_OVERFLOW
		}
	default:
		if a != 0 && !math.IsInf(b, 0) && math.FMA(r, b, -a) != 0 {
			s.flags |= FPE_UNDERFLOW
		}
	}
}

func swDiv(s *swState, out, a, b []float64) {
	for i := range out {
		r := a[i] / b[i]
		if r-r != 0 || math.Abs(r) < minNormal {
			swDivSlow(s, a[i], b[i], r)
		}
		out[i] = r
	}
}

func swSqrt(s *swState, out, a []float64) {
	for i := range out {
		r := math.Sqrt(a[i])
		if r != r && a[i] == a[i] {
			s.flags |= FPE_INVALID
		}
		out[i] = r
	}
}

// swExp: Go's math.Exp raises nothing for the overflow, so the loop must. C's libm
// raises overflow for an infinite result of a finite argument and underflow for a
// tiny one (macOS's does not for exp(-745), see the report).
func swExp(s *swState, out, a []float64) {
	for i := range out {
		x := a[i]
		r := math.Exp(x)
		if r-r != 0 || r < minNormal {
			if math.IsInf(r, 1) && !math.IsInf(x, 1) {
				s.flags |= FPE_OVERFLOW
			} else if r < minNormal && !math.IsInf(x, -1) && x == x {
				s.flags |= FPE_UNDERFLOW
			}
		}
		out[i] = r
	}
}

func swLog(s *swState, out, a []float64) {
	for i := range out {
		x := a[i]
		r := math.Log(x)
		if r-r != 0 {
			if x == 0 {
				s.flags |= FPE_DIVIDEBYZERO
			} else if x < 0 {
				s.flags |= FPE_INVALID
			}
		}
		out[i] = r
	}
}

// swPow: pow(x, y) has overflow, underflow, divide-by-zero (0 ** negative) and invalid
// (negative ** non-integer) cases, each a rule on x, y and the result.
func swPow(s *swState, out, a, b []float64) {
	for i := range out {
		x, y := a[i], b[i]
		r := math.Pow(x, y)
		if r-r != 0 || math.Abs(r) < minNormal {
			switch {
			case r != r:
				if x == x && y == y {
					s.flags |= FPE_INVALID
				}
			case math.IsInf(r, 0):
				if x == 0 {
					s.flags |= FPE_DIVIDEBYZERO
				} else if !math.IsInf(x, 0) && !math.IsInf(y, 0) {
					s.flags |= FPE_OVERFLOW
				}
			case r == 0 && x != 0 && !math.IsInf(x, 0) && !math.IsInf(y, 0):
				s.flags |= FPE_UNDERFLOW
			case r != 0 && !math.IsInf(x, 0) && !math.IsInf(y, 0):
				s.flags |= FPE_UNDERFLOW // C: only if inexact; the exact test needs a second pow
			}
		}
		out[i] = r
	}
}

// swFloorDivide follows npy_floor_divide/npy_divmod: fmod, then a division.
func swFloorDivide(s *swState, out, a, b []float64) {
	for i := range out {
		x, y := a[i], b[i]
		if y == 0 {
			r := x / y
			if r != r {
				if x == x && y == y { // y == 0 is never NaN
					s.flags |= FPE_INVALID
				}
			} else {
				s.flags |= FPE_DIVIDEBYZERO
			}
			out[i] = r
			continue
		}
		mod := math.Mod(x, y)
		if mod != mod && x == x && y == y {
			s.flags |= FPE_INVALID // fmod(inf, y)
		}
		div := (x - mod) / y
		if mod != 0 {
			if (y < 0) != (mod < 0) {
				div -= 1
			}
		}
		var fd float64
		if div != 0 {
			fd = math.Floor(div)
			if div-fd > 0.5 {
				fd++
			}
		} else {
			fd = math.Copysign(0, x/y)
		}
		out[i] = fd
	}
}
