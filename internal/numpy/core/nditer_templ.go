// Translates numpy/_core/src/multiarray/nditer_templ.c.src of NumPy 2.5.5:
// the iternext functions of the array iterator and NpyIter_GetIterNext.
//
// See nditer_impl.go for the representation of NpyIter.
//
// orochi: how this differs from NumPy:
//   - C's template writes out the unbuffered iternext for each of the five
//     itflags cases (none, HASINDEX, EXLOOP, RANGE, RANGE|HASINDEX) and for
//     ndim 1, 2 and any times nop 1, 2 and any, and the buffered reduce
//     iternext for nop 1 to 4 and any; the constants only let the C
//     compiler unroll. Here each itflags case is one function that reads
//     ndim and nop from the iterator (npyiter_iternext_itflags0, ...IND,
//     ...NOINN, ...RNG, ...RNGuIND), and there is one buffered reduce
//     iternext. Specializing on ndim and nop is left for when a benchmark
//     shows it pays.
//   - NpyIter_GetGetMultiIndex is not translated yet (no caller).

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

/* SPECIALIZED iternext functions that handle the non-buffering part */

// npyiter_iternext_body is the body of the specialized iternext
// functions for the itflags const_itflags.
func npyiter_iternext_body(iter *NpyIter, const_itflags uint32) int {
	itflags := const_itflags
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)

	nstrides := NAD_NSTRIDES(itflags, nop)

	if const_itflags&NPY_ITFLAG_RANGE != 0 {
		/* When ranged iteration is enabled, use the iterindex */
		iter.iterindex++
		if iter.iterindex >= NIT_ITEREND(iter) {
			return 0
		}
	}

	ptrs := NIT_DATAPTRS(iter)
	ad := 0 // orochi: the index of C's axisdata pointer

	if const_itflags&NPY_ITFLAG_EXLOOP != 0 {
		/* If an external loop is used, the first dimension never changes. */
		ad++
		ndim--
	}

	/*
	 * Unroll the first dimension.
	 */
	axisdata := NIT_INDEX_AXISDATA(iter, ad)
	axisdata.index += 1
	for istrides := 0; istrides < nstrides; istrides++ {
		ptrs[istrides] = ptrs[istrides].add(NAD_STRIDES(axisdata)[istrides])
		if const_itflags&NPY_ITFLAG_EXLOOP != 0 {
			NIT_USERPTRS(iter)[istrides] = ptrs[istrides]
		}
	}

	if NAD_INDEX(axisdata) < NAD_SHAPE(axisdata) {
		return 1
	}

	/*
	 * Now continue (with resetting)
	 */
	for idim := 1; idim < ndim; idim++ {
		/* reset index and pointers on this dimension to 0 */
		axisdata.index = 0
		for istrides := 0; istrides < nstrides; istrides++ {
			ptrs[istrides] = ptrs[istrides].add(-NAD_SHAPE(axisdata) * NAD_STRIDES(axisdata)[istrides])
		}

		/* And continue with the next dimension. */
		ad++
		axisdata = NIT_INDEX_AXISDATA(iter, ad)

		/* Increment index and pointers */
		axisdata.index += 1
		for istrides := 0; istrides < nstrides; istrides++ {
			ptrs[istrides] = ptrs[istrides].add(NAD_STRIDES(axisdata)[istrides])
			if const_itflags&NPY_ITFLAG_EXLOOP != 0 {
				NIT_USERPTRS(iter)[istrides] = ptrs[istrides]
			}
		}

		if NAD_INDEX(axisdata) < NAD_SHAPE(axisdata) {
			return 1
		}
	}
	/* If the loop terminated, ran out of dimensions (end of array) */

	return 0
}

func npyiter_iternext_itflags0(ts *vm.ThreadState, iter *NpyIter) int {
	return npyiter_iternext_body(iter, 0)
}

func npyiter_iternext_itflagsIND(ts *vm.ThreadState, iter *NpyIter) int {
	return npyiter_iternext_body(iter, NPY_ITFLAG_HASINDEX)
}

func npyiter_iternext_itflagsNOINN(ts *vm.ThreadState, iter *NpyIter) int {
	return npyiter_iternext_body(iter, NPY_ITFLAG_EXLOOP)
}

func npyiter_iternext_itflagsRNG(ts *vm.ThreadState, iter *NpyIter) int {
	return npyiter_iternext_body(iter, NPY_ITFLAG_RANGE)
}

func npyiter_iternext_itflagsRNGuIND(ts *vm.ThreadState, iter *NpyIter) int {
	return npyiter_iternext_body(iter, NPY_ITFLAG_RANGE|NPY_ITFLAG_HASINDEX)
}

/*
 * Iternext function that handles the reduction buffering part.  This
 * is done with a double loop to avoid frequent re-buffering.
 */
func npyiter_buffered_reduce_iternext_itersANY(ts *vm.ThreadState, iter *NpyIter) int {
	itflags := NIT_ITFLAGS(iter)
	nop := NIT_NOP(iter)

	bufferdata := NIT_BUFFERDATA(iter)

	ptrs := NIT_USERPTRS(iter)

	/*
	 * If the iterator handles the inner loop, need to increment all
	 * the indices and pointers
	 */
	if itflags&NPY_ITFLAG_EXLOOP == 0 {
		/* Increment within the buffer */
		iter.iterindex++
		if iter.iterindex < bufferdata.bufiterend {
			strides := NBF_STRIDES(bufferdata)
			for iop := 0; iop < nop; iop++ {
				ptrs[iop] = ptrs[iop].add(strides[iop])
			}
			return 1
		}
	} else {
		iter.iterindex += bufferdata.size
	}

	/* The outer increment for the reduce double loop */
	bufferdata.reduce_pos++
	if bufferdata.reduce_pos < bufferdata.outersize {
		reduce_outerstrides := NBF_REDUCE_OUTERSTRIDES(bufferdata)
		reduce_outerptrs := NBF_REDUCE_OUTERPTRS(bufferdata)
		for iop := 0; iop < nop; iop++ {
			ptr := reduce_outerptrs[iop].add(reduce_outerstrides[iop])
			ptrs[iop] = ptr
			reduce_outerptrs[iop] = ptr
		}
		bufferdata.bufiterend = NIT_ITERINDEX(iter) + bufferdata.size
		return 1
	}

	/* Save the previously used data pointers in the user pointers */
	copy(ptrs[:nop], NIT_DATAPTRS(iter)[:nop])

	/* Write back to the arrays */
	if npyiter_copy_from_buffers(ts, iter) < 0 {
		npyiter_clear_buffers(ts, iter)
		return 0
	}

	/* Check if we're past the end */
	if NIT_ITERINDEX(iter) >= NIT_ITEREND(iter) {
		bufferdata.size = 0
		return 0
	} else {
		/* Increment to the next buffer */
		npyiter_goto_iterindex(iter, NIT_ITERINDEX(iter))
	}

	/* Prepare the next buffers and set iterend/size */
	if npyiter_copy_to_buffers(ts, iter, ptrs) < 0 {
		npyiter_clear_buffers(ts, iter)
		return 0
	}

	return 1
}

/* iternext function that handles the buffering part */
func npyiter_buffered_iternext(ts *vm.ThreadState, iter *NpyIter) int {
	itflags := NIT_ITFLAGS(iter)
	nop := NIT_NOP(iter)

	bufferdata := NIT_BUFFERDATA(iter)

	/*
	 * If the iterator handles the inner loop, need to increment all
	 * the indices and pointers
	 */
	if itflags&NPY_ITFLAG_EXLOOP == 0 {
		/* Increment within the buffer */
		iter.iterindex++
		if iter.iterindex < bufferdata.bufiterend {
			strides := NBF_STRIDES(bufferdata)
			ptrs := NIT_USERPTRS(iter)
			for iop := 0; iop < nop; iop++ {
				ptrs[iop] = ptrs[iop].add(strides[iop])
			}
			return 1
		}
	} else {
		iter.iterindex += bufferdata.size
	}

	/* Write back to the arrays */
	if npyiter_copy_from_buffers(ts, iter) < 0 {
		npyiter_clear_buffers(ts, iter)
		return 0
	}

	/* Check if we're past the end */
	if NIT_ITERINDEX(iter) >= NIT_ITEREND(iter) {
		bufferdata.size = 0
		return 0
	} else {
		/* Increment to the next buffer */
		npyiter_goto_iterindex(iter, NIT_ITERINDEX(iter))
	}

	/* Prepare the next buffers and set iterend/size */
	if npyiter_copy_to_buffers(ts, iter, nil) < 0 {
		npyiter_clear_buffers(ts, iter)
		return 0
	}

	return 1
}

/* Specialization of iternext for when the iteration size is 1 */
func npyiter_iternext_sizeone(ts *vm.ThreadState, iter *NpyIter) int {
	return 0
}

/*NUMPY_API
 * Compute the specialized iteration function for an iterator
 *
 * If errmsg is non-NULL, it should point to a variable which will
 * receive the error message, and no Python exception will be set.
 * This is so that the function can be called from code not holding
 * the GIL.
 */
func NpyIter_GetIterNext(ts *vm.ThreadState, iter *NpyIter, errmsg *string) NpyIter_IterNextFunc {
	itflags := NIT_ITFLAGS(iter)
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)

	if NIT_ITERSIZE(iter) < 0 {
		if errmsg == nil {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, "iterator is too large")
		} else {
			*errmsg = "iterator is too large"
		}
		return nil
	}

	/*
	 * When there is just one iteration and buffering is disabled
	 * the iternext function is very simple.
	 */
	if itflags&NPY_ITFLAG_ONEITERATION != 0 {
		return npyiter_iternext_sizeone
	}

	/*
	 * If buffering is enabled.
	 */
	if itflags&NPY_ITFLAG_BUFFER != 0 {
		if itflags&NPY_ITFLAG_REDUCE != 0 {
			return npyiter_buffered_reduce_iternext_itersANY
		}
		return npyiter_buffered_iternext
	}

	/*
	 * Ignore all the flags that don't affect the iterator memory
	 * layout or the iternext function.  Currently only HASINDEX,
	 * EXLOOP, and RANGE affect them here.
	 */
	itflags &= NPY_ITFLAG_HASINDEX | NPY_ITFLAG_EXLOOP | NPY_ITFLAG_RANGE

	/* Switch statements let the compiler optimize this most effectively */
	switch itflags {
	/*
	 * The combinations HASINDEX|EXLOOP and RANGE|EXLOOP are excluded
	 * by the New functions
	 */
	case 0:
		return npyiter_iternext_itflags0
	case NPY_ITFLAG_HASINDEX:
		return npyiter_iternext_itflagsIND
	case NPY_ITFLAG_EXLOOP:
		return npyiter_iternext_itflagsNOINN
	case NPY_ITFLAG_RANGE:
		return npyiter_iternext_itflagsRNG
	case NPY_ITFLAG_RANGE | NPY_ITFLAG_HASINDEX:
		return npyiter_iternext_itflagsRNGuIND
	}
	/* The switch above should have caught all the possibilities. */
	if errmsg == nil {
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"GetIterNext internal iterator error - unexpected "+
				"itflags/ndim/nop combination (%04x/%d/%d)",
			int(itflags), ndim, nop)
	} else {
		*errmsg = "GetIterNext internal iterator error - unexpected " +
			"itflags/ndim/nop combination"
	}
	return nil
}
