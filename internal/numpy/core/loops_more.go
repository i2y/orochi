// Translates, of NumPy 2.5.5 built with -Ddisable-optimization=true (the
// baseline build: NPY_SIMD is 0 and NPY_DISABLE_OPTIMIZATION is defined,
// so the scalar unrolls are left out), more inner loops of bool, long
// (int64) and double (float64):
//   - numpy/_core/src/umath/loops_unary.dispatch.c.src: LONG_negative,
//     DOUBLE_negative;
//   - loops_unary_fp.dispatch.c.src: DOUBLE_sqrt, DOUBLE_absolute,
//     DOUBLE_square, DOUBLE_reciprocal (c_sqrt_f64 and the others);
//   - loops_autovec.dispatch.c.src: LONG_positive, LONG_square,
//     LONG_reciprocal, LONG_left_shift, LONG_right_shift, LONG_absolute,
//     LONG_sign, LONG_bitwise_and/or/xor, LONG_logical_and/or/xor,
//     LONG_logical_not, LONG_invert, LONG_conjugate;
//   - loops_logical.dispatch.cpp: BOOL_logical_not and BOOL_absolute
//     (BOOL_func_wrapper);
//   - loops_arithmetic.dispatch.c.src: floor_div_LONG, LONG_divide;
//   - loops_modulo.dispatch.c.src: LONG_fmod, LONG_remainder, LONG_divmod;
//   - loops_minmax.dispatch.c.src: LONG_maximum, LONG_minimum,
//     DOUBLE_maximum, DOUBLE_minimum, DOUBLE_fmax, DOUBLE_fmin;
//   - loops_umath_fp.dispatch.c.src: DOUBLE_power;
//   - loops.c.src: LONG_power (with its helpers), LONG_fmax and LONG_fmin
//     (#define'd to maximum and minimum), and DOUBLE_logical_and/or/xor,
//     DOUBLE_logical_not, DOUBLE_floor_divide, DOUBLE_remainder,
//     DOUBLE_divmod, DOUBLE_positive, DOUBLE_conjugate, DOUBLE_sign.
//
// orochi: how this differs from NumPy:
//   - The loop macros are the generic functions of fast_loop_macros.go;
//     the repeat blocks are written out for LONG and DOUBLE.
//   - npy_clear_floatstatus_barrier((char*)dimensions) is
//     fpstatus.ClearFloatstatusBarrier(nil) (see loops_comparison.go).
//   - npy_gil_error sets the error on the thread state: orochi's loops may
//     set an error without the GIL.
//   - The operands are addressed by byte offsets from their first element
//     (see loops.go).

package core

import (
	"math"
	"unsafe"

	"github.com/i2y/orochi/internal/numpy/fpstatus"
	"github.com/i2y/orochi/internal/vm"
)

const (
	NPY_MIN_LONG = math.MinInt64
	NPY_MAX_LONG = math.MaxInt64
)

/*
 *****************************************************************************
 **                      loops_unary.dispatch.c.src                        **
 *****************************************************************************
 */

func LONG_negative(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in int64) int64 { return -in })
}

func DOUBLE_negative(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in float64) float64 { return -in })
	fpstatus.ClearFloatstatusBarrier(nil)
}

/*
 *****************************************************************************
 **                     loops_unary_fp.dispatch.c.src                      **
 *****************************************************************************
 */

func c_recip_f64(a float64) float64  { return 1.0 / a }
func c_abs_f64(a float64) float64    { return npy_fabs(a) }
func c_square_f64(a float64) float64 { return a * a }
func c_sqrt_f64(a float64) float64   { return npy_sqrt(a) }

func DOUBLE_sqrt(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, c_sqrt_f64)
}

func DOUBLE_absolute(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, c_abs_f64)
	fpstatus.ClearFloatstatusBarrier(nil)
}

func DOUBLE_square(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, c_square_f64)
}

func DOUBLE_reciprocal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, c_recip_f64)
}

/*
 *****************************************************************************
 **                     loops_autovec.dispatch.c.src                       **
 *****************************************************************************
 */

func LONG_positive(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in int64) int64 { return +in })
}

func LONG_square(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in int64) int64 { return in * in })
}

func LONG_reciprocal(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in int64) int64 { return int64(1.0 / float64(in)) })
}

func LONG_left_shift(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, npy_lshiftl)
	// For some reason, our macOS CI sets an "invalid" flag here, but only
	// for some types.
	fpstatus.ClearFloatstatusBarrier(nil)
}

func LONG_right_shift(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, npy_rshiftl)
}

func LONG_absolute(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in int64) int64 {
		if in >= 0 {
			return in
		}
		return -in
	})
}

func LONG_sign(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in int64) int64 {
		if in > 0 {
			return 1
		} else if in < 0 {
			return -1
		}
		return 0
	})
}

// The signed kinds below call the unsigned ones (ULONG_@kind@), which do the
// same on the bits.

func LONG_bitwise_and(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	if IS_BINARY_REDUCE(args, dimensions, steps) {
		BINARY_REDUCE_LOOP(args, dimensions, steps, func(io1, in2 int64) int64 { return io1 & in2 })
	} else {
		BINARY_LOOP(args, dimensions, steps, func(in1, in2 int64) int64 { return in1 & in2 })
	}
}

func LONG_bitwise_or(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	if IS_BINARY_REDUCE(args, dimensions, steps) {
		BINARY_REDUCE_LOOP(args, dimensions, steps, func(io1, in2 int64) int64 { return io1 | in2 })
	} else {
		BINARY_LOOP(args, dimensions, steps, func(in1, in2 int64) int64 { return in1 | in2 })
	}
}

func LONG_bitwise_xor(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	if IS_BINARY_REDUCE(args, dimensions, steps) {
		BINARY_REDUCE_LOOP(args, dimensions, steps, func(io1, in2 int64) int64 { return io1 ^ in2 })
	} else {
		BINARY_LOOP(args, dimensions, steps, func(in1, in2 int64) int64 { return in1 ^ in2 })
	}
}

func LONG_logical_and(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, func(in1, in2 int64) npy_bool { return npy_bool_of(in1 != 0 && in2 != 0) })
}

func LONG_logical_or(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, func(in1, in2 int64) npy_bool { return npy_bool_of(in1 != 0 || in2 != 0) })
}

func LONG_logical_xor(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, func(in1, in2 int64) npy_bool { return npy_bool_of((in1 != 0) != (in2 != 0)) })
}

func LONG_logical_not(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in int64) npy_bool { return npy_bool_of(in == 0) })
}

func LONG_invert(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in int64) int64 { return ^in })
}

func LONG_conjugate(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in int64) int64 { return in })
}

/*
 *****************************************************************************
 **                       loops_logical.dispatch.cpp                       **
 *****************************************************************************
 */

// BOOL_func_wrapper<logical_not_t>: scalar_op is std::equal_to<bool>.
func BOOL_logical_not(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in1 npy_bool) npy_bool { return npy_bool_of((in1 != 0) == false) })
}

// BOOL_func_wrapper<absolute_t>: scalar_op is std::not_equal_to<bool>.
func BOOL_absolute(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in1 npy_bool) npy_bool { return npy_bool_of((in1 != 0) != false) })
}

/*
 *****************************************************************************
 **                   loops_arithmetic.dispatch.c.src                      **
 *****************************************************************************
 */

func floor_div_LONG(n, d int64) int64 {
	/*
	 * FIXME: On x86 at least, dividing the smallest representable integer
	 * by -1 causes a SIFGPE (division overflow). We treat this case here
	 * (to avoid a SIGFPE crash at python level), but a good solution would
	 * be to treat integer division problems separately from FPU exceptions
	 * (i.e. a different approach than npy_set_floatstatus_divbyzero()).
	 */
	if d == 0 || (n == NPY_MIN_LONG && d == -1) {
		if d == 0 {
			fpstatus.SetFloatstatusDivbyzero()
			return 0
		} else {
			fpstatus.SetFloatstatusOverflow()
			return NPY_MIN_LONG
		}
	}
	r := n / d
	// Negative quotients needs to be rounded down
	if ((n > 0) != (d > 0)) && ((r * d) != n) {
		r--
	}
	return r
}

func LONG_divide(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	if IS_BINARY_REDUCE(args, dimensions, steps) {
		BINARY_REDUCE_LOOP(args, dimensions, steps, floor_div_LONG)
	} else {
		BINARY_LOOP(args, dimensions, steps, floor_div_LONG)
	}
}

/*
 *****************************************************************************
 **                     loops_modulo.dispatch.c.src                        **
 *****************************************************************************
 */

// DIVIDEBYZERO_OVERFLOW_CHECK(x, y, NPY_MIN_LONG, NPY_TRUE)
func DIVIDEBYZERO_OVERFLOW_CHECK_LONG(x, y int64) bool {
	return (y == 0) || ((x == NPY_MIN_LONG) && (y == -1))
}

func FLAG_IF_DIVIDEBYZERO(x int64) {
	if x == 0 {
		fpstatus.SetFloatstatusDivbyzero()
	}
}

func LONG_fmod(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, func(in1, in2 int64) int64 {
		if DIVIDEBYZERO_OVERFLOW_CHECK_LONG(in1, in2) {
			FLAG_IF_DIVIDEBYZERO(in2)
			return 0
		}
		return in1 % in2
	})
}

func LONG_remainder(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, func(in1, in2 int64) int64 {
		if DIVIDEBYZERO_OVERFLOW_CHECK_LONG(in1, in2) {
			FLAG_IF_DIVIDEBYZERO(in2)
			return 0
		}
		/* handle mixed case the way Python does */
		rem := in1 % in2
		if (in1 > 0) == (in2 > 0) || rem == 0 {
			return rem
		}
		return rem + in2
	})
}

func LONG_divmod(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP_TWO_OUT(args, dimensions, steps, func(in1, in2 int64) (int64, int64) {
		/* see FIXME note for divide above */
		if DIVIDEBYZERO_OVERFLOW_CHECK_LONG(in1, in2) {
			if in2 == 0 {
				fpstatus.SetFloatstatusDivbyzero()
				return 0, 0
			}
			fpstatus.SetFloatstatusOverflow()
			return NPY_MIN_LONG, 0
		}
		/* handle mixed case the way Python does */
		quo := in1 / in2
		rem := in1 % in2
		if (in1 > 0) == (in2 > 0) || rem == 0 {
			return quo, rem
		}
		return quo - 1, rem + in2
	})
}

/*
 *****************************************************************************
 **                     loops_minmax.dispatch.c.src                        **
 *****************************************************************************
 */

// signed/unsigned int
func scalar_max_i(A, B int64) int64 {
	if A > B {
		return A
	}
	return B
}

func scalar_min_i(A, B int64) int64 {
	if A < B {
		return A
	}
	return B
}

// fp, propagates NaNs
func scalar_max_d(A, B float64) float64 {
	if A >= B || npy_isnan(A) {
		return A
	}
	return B
}

func scalar_min_d(A, B float64) float64 {
	if A <= B || npy_isnan(A) {
		return A
	}
	return B
}

// fp, ignores NaNs
func scalar_maxp_d(A, B float64) float64 { return fmax(A, B) }
func scalar_minp_d(A, B float64) float64 { return fmin(A, B) }

func LONG_maximum(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, scalar_max_i)
}

func LONG_minimum(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, scalar_min_i)
}

func DOUBLE_maximum(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, scalar_max_d)
	fpstatus.ClearFloatstatusBarrier(nil)
}

func DOUBLE_minimum(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, scalar_min_d)
	fpstatus.ClearFloatstatusBarrier(nil)
}

func DOUBLE_fmax(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, scalar_maxp_d)
	fpstatus.ClearFloatstatusBarrier(nil)
}

func DOUBLE_fmin(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, scalar_minp_d)
	fpstatus.ClearFloatstatusBarrier(nil)
}

/*
 *****************************************************************************
 **                    loops_umath_fp.dispatch.c.src                       **
 *****************************************************************************
 */

func DOUBLE_power(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	stride_zero := steps[1] == 0
	n := dimensions[0]
	if n == 0 {
		return
	}
	if stride_zero {
		// BINARY_DEFS
		ip1, op1 := args[0].raw(), args[2].raw()
		is1, os1 := steps[0], steps[2]
		in2 := *(*float64)(args[1].raw())
		fastop_found := true
		var o1, oo npy_intp
		// BINARY_LOOP_SLIDING
		for i := npy_intp(0); i < n; i, o1, oo = i+1, o1+is1, oo+os1 {
			in1 := *(*float64)(unsafe.Add(ip1, o1))
			out := (*float64)(unsafe.Add(op1, oo))
			if in2 == -1.0 {
				*out = 1.0 / in1
			} else if in2 == 0.0 {
				*out = 1.0
			} else if in2 == 0.5 {
				*out = npy_sqrt(in1)
			} else if in2 == 1.0 {
				*out = in1
			} else if in2 == 2.0 {
				*out = in1 * in1
			} else {
				fastop_found = false
				break
			}
		}
		if fastop_found {
			return
		}
	}
	BINARY_LOOP(args, dimensions, steps, npy_pow)
}

/*
 *****************************************************************************
 **                              loops.c.src                               **
 *****************************************************************************
 */

// LONG_fmax is #define'd to LONG_maximum.
func LONG_fmax(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, data any) {
	LONG_maximum(ts, args, dimensions, steps, data)
}

// LONG_fmin is #define'd to LONG_minimum.
func LONG_fmin(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, data any) {
	LONG_minimum(ts, args, dimensions, steps, data)
}

func _LONG_squared_exponentiation_helper(base, exponent_two int64, first_bit int64) int64 {
	// Helper method to calculate power using squared exponentiation
	// The algorithm is partly unrolled. The second and third argument are the exponent//2 and the first bit of the exponent
	out := int64(1)
	if first_bit != 0 {
		out = base
	}
	for exponent_two > 0 {
		base *= base
		if exponent_two&1 != 0 {
			out *= base
		}
		exponent_two >>= 1
	}
	return out
}

func _LONG_power_fast_path_helper(in1, in2 int64, op1 *int64) int {
	// Fast path for power calculation
	if in2 == 0 || in1 == 1 {
		*op1 = 1
	} else if in2 == 1 {
		*op1 = in1
	} else if in2 == 2 {
		*op1 = in1 * in1
	} else {
		return 1
	}
	return 0
}

func npy_gil_error(ts *vm.ThreadState, exc *vm.TypeObject, msg string) {
	vm.PyErr_SetString(ts, exc, msg)
}

func LONG_power(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	n := dimensions[0]
	if n == 0 {
		return
	}
	ip1, ip2, op1 := args[0].raw(), args[1].raw(), args[2].raw()
	is1, is2, os1 := steps[0], steps[1], steps[2]
	var o1, o2, oo npy_intp
	if steps[1] == 0 {
		// stride for second argument is 0
		in2 := *(*int64)(ip2)

		if in2 < 0 {
			npy_gil_error(ts, vm.PyExc_ValueError,
				"Integers to negative integer powers are not allowed.")
			return
		}

		first_bit := in2 & 1
		in2start := in2 >> 1

		fastop_exists := (in2 == 0) || (in2 == 1) || (in2 == 2)

		// BINARY_LOOP_SLIDING
		for i := npy_intp(0); i < n; i, o1, oo = i+1, o1+is1, oo+os1 {
			in1 := *(*int64)(unsafe.Add(ip1, o1))
			out := (*int64)(unsafe.Add(op1, oo))
			if fastop_exists {
				_LONG_power_fast_path_helper(in1, in2, out)
			} else {
				*out = _LONG_squared_exponentiation_helper(in1, in2start, first_bit)
			}
		}
		return
	}
	// BINARY_LOOP
	for i := npy_intp(0); i < n; i, o1, o2, oo = i+1, o1+is1, o2+is2, oo+os1 {
		in1 := *(*int64)(unsafe.Add(ip1, o1))
		in2 := *(*int64)(unsafe.Add(ip2, o2))

		if in2 < 0 {
			npy_gil_error(ts, vm.PyExc_ValueError,
				"Integers to negative integer powers are not allowed.")
			return
		}

		out := (*int64)(unsafe.Add(op1, oo))
		if _LONG_power_fast_path_helper(in1, in2, out) != 0 {
			first_bit := in2 & 1
			in2 >>= 1
			*out = _LONG_squared_exponentiation_helper(in1, in2, first_bit)
		}
	}
}

func DOUBLE_logical_and(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, func(in1, in2 float64) npy_bool { return npy_bool_of(in1 != 0 && in2 != 0) })
	fpstatus.ClearFloatstatusBarrier(nil)
}

func DOUBLE_logical_or(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, func(in1, in2 float64) npy_bool { return npy_bool_of(in1 != 0 || in2 != 0) })
	fpstatus.ClearFloatstatusBarrier(nil)
}

func DOUBLE_logical_xor(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, func(in1, in2 float64) npy_bool {
		t1 := in1 != 0
		t2 := in2 != 0
		return npy_bool_of(t1 != t2)
	})
}

func DOUBLE_logical_not(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in1 float64) npy_bool { return npy_bool_of(in1 == 0) })
}

func DOUBLE_floor_divide(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, npy_floor_divide)
}

func DOUBLE_remainder(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP(args, dimensions, steps, npy_remainder)
}

func DOUBLE_divmod(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	BINARY_LOOP_TWO_OUT(args, dimensions, steps, func(in1, in2 float64) (float64, float64) {
		var mod float64
		div := npy_divmod(in1, in2, &mod)
		return div, mod
	})
}

func DOUBLE_conjugate(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in1 float64) float64 { return in1 })
}

func DOUBLE_positive(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	UNARY_LOOP(args, dimensions, steps, func(in1 float64) float64 { return +in1 })
}

func DOUBLE_sign(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, _ any) {
	/* Sign of nan is nan */
	UNARY_LOOP(args, dimensions, steps, func(in1 float64) float64 {
		if in1 > 0 {
			return 1
		} else if in1 < 0 {
			return -1
		} else if in1 == 0 {
			return 0
		}
		return in1
	})
	fpstatus.ClearFloatstatusBarrier(nil)
}

/*
 *****************************************************************************
 **                 loops.c.src: GENERIC FLOAT LOOPS                       **
 *****************************************************************************
 */

/* direct loops using a suitable callback */

// PyUFunc_d_d: func is a func(float64) float64 (C's func_type *).
//
// orochi: a func that is not translated yet (notTranslatedData) raises.
func PyUFunc_d_d(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, fn any) {
	f, ok := fn.(func(float64) float64)
	if !ok {
		notTranslatedFunc(ts, fn)
		return
	}
	UNARY_LOOP(args, dimensions, steps, f)
}

// PyUFunc_dd_d: func is a func(float64, float64) float64.
func PyUFunc_dd_d(ts *vm.ThreadState, args []dataptr, dimensions []npy_intp, steps []npy_intp, fn any) {
	f, ok := fn.(func(float64, float64) float64)
	if !ok {
		notTranslatedFunc(ts, fn)
		return
	}
	BINARY_LOOP(args, dimensions, steps, f)
}

// notTranslatedFunc raises for the data of a generic loop that is not a
// translated function.
func notTranslatedFunc(ts *vm.ThreadState, fn any) {
	if d, ok := fn.(notTranslatedFuncData); ok {
		notTranslated(ts, d.name)
		return
	}
	notTranslated(ts, "a generic loop's function of another type")
}
