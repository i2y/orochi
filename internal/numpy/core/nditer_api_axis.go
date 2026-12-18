// Translates NpyIter_RemoveAxis and NpyIter_RemoveMultiIndex of
// numpy/_core/src/multiarray/nditer_api.c of NumPy 2.5.5.

package core

import "github.com/i2y/orochi/internal/vm"

// NpyIter_RemoveAxis removes an axis from iteration. This requires that
// NPY_ITER_MULTI_INDEX was set for iterator creation, and does not work
// if buffering is enabled. This function also resets the iterator to its
// initial state.
//
// Returns NPY_SUCCEED or NPY_FAIL.
func NpyIter_RemoveAxis(ts *vm.ThreadState, iter *NpyIter, axis int) int {
	itflags := NIT_ITFLAGS(iter)
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)

	xdim := 0
	perm := NIT_PERM(iter)
	ad_del := 0 // orochi: the index of C's axisdata_del pointer

	baseoffsets := NIT_BASEOFFSETS(iter)
	resetdataptr := NIT_RESETDATAPTR(iter)

	if itflags&NPY_ITFLAG_HASMULTIINDEX == 0 {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
			"Iterator RemoveAxis may only be called "+
				"if a multi-index is being tracked")
		return NPY_FAIL
	} else if itflags&NPY_ITFLAG_HASINDEX != 0 {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
			"Iterator RemoveAxis may not be called on "+
				"an index is being tracked")
		return NPY_FAIL
	} else if itflags&NPY_ITFLAG_BUFFER != 0 {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
			"Iterator RemoveAxis may not be called on "+
				"a buffered iterator")
		return NPY_FAIL
	} else if axis < 0 || axis >= ndim {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"axis out of bounds in iterator RemoveAxis")
		return NPY_FAIL
	}

	/* Reverse axis, since the iterator treats them that way */
	axis = ndim - 1 - axis

	/* First find the axis in question */
	idim := 0
	for ; idim < ndim; idim++ {
		/* If this is it, and it's iterated forward, done */
		if int(perm[idim]) == axis {
			xdim = idim
			break
		} else if -1-int(perm[idim]) == axis {
			/* If this is it, but it's iterated backward, must reverse the axis */
			axisdata_del := NIT_INDEX_AXISDATA(iter, ad_del)
			strides := NAD_STRIDES(axisdata_del)
			shape := NAD_SHAPE(axisdata_del)

			xdim = idim

			/*
			 * Adjust baseoffsets and resetbaseptr back to the start of
			 * this axis.
			 */
			for iop := 0; iop < nop; iop++ {
				offset := (shape - 1) * strides[iop]
				baseoffsets[iop] += offset
				resetdataptr[iop] = resetdataptr[iop].add(offset)
			}
			break
		}

		ad_del++
	}

	if idim == ndim {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
			"internal error in iterator perm")
		return NPY_FAIL
	}

	/* Adjust the permutation */
	for idim = 0; idim < ndim-1; idim++ {
		var p int8
		if idim < xdim {
			p = perm[idim]
		} else {
			p = perm[idim+1]
		}
		if p >= 0 {
			if int(p) > axis {
				p--
			}
		} else {
			if int(p) < -1-axis {
				p++
			}
		}
		perm[idim] = p
	}

	/* Shift all the axisdata structures by one */
	for i := ad_del; i < ndim-1; i++ {
		npyiter_copy_axisdata(NIT_INDEX_AXISDATA(iter, i), NIT_INDEX_AXISDATA(iter, i+1))
	}

	/* Adjust the iteration size and reset iterend */
	iter.itersize = 1
	for idim = 0; idim < ndim-1; idim++ {
		if npy_mul_sizes_with_overflow(&iter.itersize,
			iter.itersize, NAD_SHAPE(NIT_INDEX_AXISDATA(iter, idim))) {
			iter.itersize = -1
			break
		}
	}
	iter.iterend = iter.itersize

	/* Shrink the iterator */
	iter.ndim = ndim - 1
	/* If it is now 0-d fill the singleton dimension */
	if ndim == 1 {
		axisdata_del := NIT_INDEX_AXISDATA(iter, ad_del)
		strides := NAD_STRIDES(axisdata_del)
		axisdata_del.shape = 1
		for iop := 0; iop < nop; iop++ {
			strides[iop] = 0
		}
		iter.itflags |= NPY_ITFLAG_ONEITERATION
	}

	return NpyIter_Reset(ts, iter, nil)
}

// NpyIter_RemoveMultiIndex removes multi-index support from an iterator.
//
// Returns NPY_SUCCEED or NPY_FAIL.
func NpyIter_RemoveMultiIndex(ts *vm.ThreadState, iter *NpyIter) int {
	/* Make sure the iterator is reset */
	if NpyIter_Reset(ts, iter, nil) != NPY_SUCCEED {
		return NPY_FAIL
	}

	itflags := NIT_ITFLAGS(iter)
	if itflags&NPY_ITFLAG_HASMULTIINDEX != 0 {
		if NIT_ITERSIZE(iter) < 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError, "iterator is too large")
			return NPY_FAIL
		}

		iter.itflags = itflags &^ NPY_ITFLAG_HASMULTIINDEX
		npyiter_coalesce_axes(iter)
	}

	return NPY_SUCCEED
}
