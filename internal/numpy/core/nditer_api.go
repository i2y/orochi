// Translates numpy/_core/src/multiarray/nditer_api.c of NumPy 2.5.5: the
// iterator API that the ufunc machinery uses (NpyIter_Reset, the
// accessors of the data pointers, strides, inner loop size, operands and
// descriptors, NpyIter_IsFirstVisit, the transfer flags) and the internal
// functions shared with construction and iternext (npyiter_coalesce_axes,
// npyiter_allocate_buffers, npyiter_goto_iterindex and the buffer copies).
//
// See nditer_impl.go for the representation of NpyIter.
//
// orochi: not translated yet: NpyIter_RemoveAxis, NpyIter_RemoveMultiIndex,
// NpyIter_EnableExternalLoop, NpyIter_ResetBasePointers,
// NpyIter_ResetToIterIndexRange, the Goto*/GetIterIndex/GetShape/
// CreateCompatibleStrides/GetIterView/GetAxisStrideArray functions and
// NpyIter_DebugPrint (added with their callers); and the copies between
// operands and buffers (PyArray_TransferNDimToStrided and friends), which
// cannot be reached yet because an operand that needs a buffer raises
// at construction (npyiter_allocate_transfer_functions).

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

/*NUMPY_API
 * Resets the iterator to its initial state
 *
 * The use of errmsg is discouraged, it cannot be guaranteed that the GIL
 * will not be grabbed on casting errors even when this is passed.
 *
 * If errmsg is non-NULL, it should point to a variable which will
 * receive the error message, and no Python exception will be set.
 * This is so that the function can be called from code not holding
 * the GIL. Note that cast errors may still lead to the GIL being
 * grabbed temporarily.
 */
func NpyIter_Reset(ts *vm.ThreadState, iter *NpyIter, errmsg *string) int {
	itflags := NIT_ITFLAGS(iter)
	nop := NIT_NOP(iter)

	if itflags&NPY_ITFLAG_BUFFER != 0 {
		/* If buffer allocation was delayed, do it now */
		if itflags&NPY_ITFLAG_DELAYBUF != 0 {
			if !npyiter_allocate_buffers(ts, iter, errmsg) {
				if errmsg != nil {
					*errmsg = _reset_cast_error
				}
				return NPY_FAIL
			}
			iter.itflags &^= NPY_ITFLAG_DELAYBUF
		} else {
			/*
			 * If the iterindex is already right, no need to
			 * do anything (and no cast error has previously occurred).
			 */
			bufferdata := NIT_BUFFERDATA(iter)
			if NIT_ITERINDEX(iter) == NIT_ITERSTART(iter) &&
				bufferdata.bufiterend <= NIT_ITEREND(iter) &&
				bufferdata.size > 0 {
				return NPY_SUCCEED
			}
			if npyiter_copy_from_buffers(ts, iter) < 0 {
				if errmsg != nil {
					*errmsg = _reset_cast_error
				}
				return NPY_FAIL
			}
		}
	}

	npyiter_goto_iterindex(iter, NIT_ITERSTART(iter))

	if itflags&NPY_ITFLAG_BUFFER != 0 {
		/* Prepare the next buffers and set iterend/size */
		if npyiter_copy_to_buffers(ts, iter, nil) < 0 {
			if errmsg != nil {
				*errmsg = _reset_cast_error
			}
			return NPY_FAIL
		}
	} else if itflags&NPY_ITFLAG_EXLOOP != 0 {
		/* make sure to update the user pointers (buffer copy does it above). */
		copy(NIT_USERPTRS(iter)[:nop], NIT_DATAPTRS(iter)[:nop])
	}

	return NPY_SUCCEED
}

const _reset_cast_error = "Iterator reset failed due to a casting failure. " +
	"This error is set as a Python error."

/*NUMPY_API
 * Checks to see whether this is the first time the elements
 * of the specified reduction operand which the iterator points at are
 * being seen for the first time. The function returns
 * a reasonable answer for reduction operands and when buffering is
 * disabled. The answer may be incorrect for buffered non-reduction
 * operands.
 *
 * This function is intended to be used in EXTERNAL_LOOP mode only,
 * and will produce some wrong answers when that mode is not enabled.
 *
 * If this function returns true, the caller should also
 * check the inner loop stride of the operand, because if
 * that stride is 0, then only the first element of the innermost
 * external loop is being visited for the first time.
 *
 * WARNING: For performance reasons, 'iop' is not bounds-checked,
 *          it is not confirmed that 'iop' is actually a reduction
 *          operand, and it is not confirmed that EXTERNAL_LOOP
 *          mode is enabled. These checks are the responsibility of
 *          the caller, and should be done outside of any inner loops.
 */
func NpyIter_IsFirstVisit(iter *NpyIter, iop int) bool {
	itflags := NIT_ITFLAGS(iter)
	ndim := NIT_NDIM(iter)

	for idim := 0; idim < ndim; idim++ {
		axisdata := NIT_INDEX_AXISDATA(iter, idim)
		coord := NAD_INDEX(axisdata)
		stride := NAD_STRIDES(axisdata)[iop]

		/*
		 * If this is a reduction dimension and the coordinate
		 * is not at the start, it's definitely not the first visit
		 */
		if stride == 0 && coord != 0 {
			return false
		}
	}

	/*
	 * In reduction buffering mode, there's a double loop being
	 * tracked in the buffer part of the iterator data structure.
	 * We only need to check the outer level of this two-level loop,
	 * because of the requirement that EXTERNAL_LOOP be enabled.
	 */
	if itflags&NPY_ITFLAG_BUFFER != 0 {
		bufferdata := NIT_BUFFERDATA(iter)
		/* The outer reduce loop */
		if bufferdata.reduce_pos != 0 &&
			NBF_REDUCE_OUTERSTRIDES(bufferdata)[iop] == 0 {
			return false
		}
	}

	return true
}

/*NUMPY_API
 * Whether the iteration could be done with no buffering.
 *
 * Note that the iterator may use buffering to increase the inner loop size
 * even when buffering is not required.
 */
func NpyIter_RequiresBuffering(iter *NpyIter) bool {
	itflags := NIT_ITFLAGS(iter)
	nop := NIT_NOP(iter)

	if itflags&NPY_ITFLAG_BUFFER == 0 {
		return false
	}

	op_itflags := NIT_OPITFLAGS(iter)

	/* If any operand requires a cast, buffering is mandatory */
	for iop := 0; iop < nop; iop++ {
		if op_itflags[iop]&NPY_OP_ITFLAG_CAST != 0 {
			return true
		}
	}

	return false
}

/*NUMPY_API
 * Whether the iteration loop, and in particular the iternext()
 * function, needs API access.  If this is true, the GIL must
 * be retained while iterating.
 *
 * NOTE: Internally (currently), `NpyIter_GetTransferFlags` will
 *       additionally provide information on whether floating point errors
 *       may be given during casts.  The flags only require the API use
 *       necessary for buffering though.  So an iterate which does not require
 *       buffering may indicate `NpyIter_IterationNeedsAPI`, but not include
 *       the flag in `NpyIter_GetTransferFlags`.
 */
func NpyIter_IterationNeedsAPI(iter *NpyIter) bool {
	nop := NIT_NOP(iter)
	/* If any of the buffer filling need the API, flag it as well. */
	if NpyIter_GetTransferFlags(iter)&NPY_METH_REQUIRES_PYAPI != 0 {
		return true
	}

	for iop := 0; iop < nop; iop++ {
		rdt := NIT_DTYPES(iter)[iop]
		if rdt.Flags&(NPY_ITEM_REFCOUNT|NPY_ITEM_IS_POINTER|NPY_NEEDS_PYAPI) != 0 {
			/* Iteration needs API access */
			return true
		}
	}

	return false
}

/*NUMPY_API
 * Fetch the NPY_ARRAYMETHOD_FLAGS (runtime) flags for all "transfer functions'
 * (i.e. copy to buffer/casts).
 *
 * It is the preferred way to check whether the iteration requires to hold the
 * GIL or may set floating point errors during buffer copies.
 *
 * I.e. use `NpyIter_GetTransferFlags(iter) & NPY_METH_REQUIRES_PYAPI` to check
 * if you cannot release the GIL.
 */
// orochi: NPY_ARRAYMETHOD_FLAGS is an int here.
func NpyIter_GetTransferFlags(iter *NpyIter) int {
	return int(NIT_ITFLAGS(iter) >> NPY_ITFLAG_TRANSFERFLAGS_SHIFT)
}

/*NUMPY_API
 * Gets the number of dimensions being iterated
 */
func NpyIter_GetNDim(iter *NpyIter) int { return NIT_NDIM(iter) }

/*NUMPY_API
 * Gets the number of operands being iterated
 */
func NpyIter_GetNOp(iter *NpyIter) int { return NIT_NOP(iter) }

/*NUMPY_API
 * Gets the number of elements being iterated
 */
func NpyIter_GetIterSize(iter *NpyIter) npy_intp { return NIT_ITERSIZE(iter) }

/*NUMPY_API
 * Whether the iterator is buffered
 */
func NpyIter_IsBuffered(iter *NpyIter) bool { return NIT_ITFLAGS(iter)&NPY_ITFLAG_BUFFER != 0 }

/*NUMPY_API
 * Whether the inner loop can grow if buffering is unneeded
 */
func NpyIter_IsGrowInner(iter *NpyIter) bool { return NIT_ITFLAGS(iter)&NPY_ITFLAG_GROWINNER != 0 }

/*NUMPY_API
 * Gets the size of the buffer, or 0 if buffering is not enabled
 */
func NpyIter_GetBufferSize(iter *NpyIter) npy_intp {
	itflags := NIT_ITFLAGS(iter)

	if itflags&NPY_ITFLAG_BUFFER != 0 {
		return NIT_BUFFERDATA(iter).buffersize
	}
	return 0
}

/*NUMPY_API
 * Whether the buffer allocation is being delayed
 */
func NpyIter_HasDelayedBufAlloc(iter *NpyIter) bool {
	return NIT_ITFLAGS(iter)&NPY_ITFLAG_DELAYBUF != 0
}

/*NUMPY_API
 * Whether the iterator handles the inner loop
 */
func NpyIter_HasExternalLoop(iter *NpyIter) bool {
	return NIT_ITFLAGS(iter)&NPY_ITFLAG_EXLOOP != 0
}

/*NUMPY_API
 * Get the array of data pointers (1 per object being iterated)
 *
 * This function may be safely called without holding the Python GIL.
 */
// orochi: the slice shares the iterator's storage, as C's char ** does:
// iternext updates what it holds.
func NpyIter_GetDataPtrArray(iter *NpyIter) []dataptr {
	itflags := NIT_ITFLAGS(iter)

	if itflags&(NPY_ITFLAG_BUFFER|NPY_ITFLAG_EXLOOP) != 0 {
		return NIT_USERPTRS(iter)
	}
	return NIT_DATAPTRS(iter)
}

/*NUMPY_API
 * Get the array of data pointers (1 per object being iterated),
 * directly into the arrays (never pointing to a buffer), for starting
 * unbuffered iteration. This always returns the addresses for the
 * iterator position as reset to iterator index 0.
 *
 * These pointers are different from the pointers accepted by
 * NpyIter_ResetBasePointers, because the direction along some
 * axes may have been reversed, requiring base offsets.
 *
 * This function may be safely called without holding the Python GIL.
 */
func NpyIter_GetInitialDataPtrArray(iter *NpyIter) []dataptr {
	return NIT_RESETDATAPTR(iter)
}

/*NUMPY_API
 * Get the array of data type pointers (1 per object being iterated)
 */
func NpyIter_GetDescrArray(iter *NpyIter) []*PyArray_Descr {
	return NIT_DTYPES(iter)
}

/*NUMPY_API
 * Get the array of objects being iterated
 */
func NpyIter_GetOperandArray(iter *NpyIter) []*PyArrayObject {
	return NIT_OPERANDS(iter)
}

/*NUMPY_API
 * Get the array of strides for the inner loop (when HasExternalLoop is true)
 *
 * This function may be safely called without holding the Python GIL.
 */
func NpyIter_GetInnerStrideArray(iter *NpyIter) []npy_intp {
	itflags := NIT_ITFLAGS(iter)

	if itflags&NPY_ITFLAG_BUFFER != 0 {
		data := NIT_BUFFERDATA(iter)
		return NBF_STRIDES(data)
	}
	axisdata := NIT_AXISDATA(iter)
	return NAD_STRIDES(axisdata)
}

/*NUMPY_API
 * Get an array of strides which are fixed.  Any strides which may
 * change during iteration receive the value NPY_MAX_INTP
 * (as of NumPy 2.3, `NPY_MAX_INTP` will never happen but must be supported;
 * we could guarantee this, but not sure if we should).
 * Once the iterator is ready to iterate, call this to get the strides
 * which will always be fixed in the inner loop, then choose optimized
 * inner loop functions which take advantage of those fixed strides.
 *
 * This function may be safely called without holding the Python GIL.
 */
func NpyIter_GetInnerFixedStrideArray(iter *NpyIter, out_strides []npy_intp) {
	itflags := NIT_ITFLAGS(iter)
	nop := NIT_NOP(iter)

	axisdata0 := NIT_AXISDATA(iter)

	if itflags&NPY_ITFLAG_BUFFER != 0 {
		/* If there is buffering we wrote the strides into the bufferdata. */
		copy(out_strides[:nop], NBF_STRIDES(NIT_BUFFERDATA(iter))[:nop])
	} else {
		/* If there's no buffering, the strides come from the operands. */
		copy(out_strides[:nop], NAD_STRIDES(axisdata0)[:nop])
	}
}

/*NUMPY_API
 * Get a pointer to the size of the inner loop  (when HasExternalLoop is true)
 *
 * This function may be safely called without holding the Python GIL.
 */
func NpyIter_GetInnerLoopSizePtr(iter *NpyIter) *npy_intp {
	itflags := NIT_ITFLAGS(iter)

	if itflags&NPY_ITFLAG_BUFFER != 0 {
		data := NIT_BUFFERDATA(iter)
		return &data.size
	}
	axisdata := NIT_AXISDATA(iter)
	return &axisdata.shape
}

func npyiter_coalesce_axes(iter *NpyIter) {
	itflags := NIT_ITFLAGS(iter)
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)

	nstrides := NAD_NSTRIDES(itflags, nop)
	ad := 0          // orochi: the index of C's axisdata pointer
	ad_compress := 0 // and of ad_compress
	new_ndim := 1

	/* The HASMULTIINDEX or IDENTPERM flags do not apply after coalescing */
	iter.itflags &^= NPY_ITFLAG_IDENTPERM | NPY_ITFLAG_HASMULTIINDEX

	for idim := 0; idim < ndim-1; idim++ {
		can_coalesce := true
		shape0 := NAD_SHAPE(NIT_INDEX_AXISDATA(iter, ad_compress))
		shape1 := NAD_SHAPE(NIT_INDEX_AXISDATA(iter, ad+1))
		strides0 := NAD_STRIDES(NIT_INDEX_AXISDATA(iter, ad_compress))
		strides1 := NAD_STRIDES(NIT_INDEX_AXISDATA(iter, ad+1))

		/* Check that all the axes can be coalesced */
		for istrides := 0; istrides < nstrides; istrides++ {
			if !((shape0 == 1 && strides0[istrides] == 0) ||
				(shape1 == 1 && strides1[istrides] == 0)) &&
				(strides0[istrides]*shape0 != strides1[istrides]) {
				can_coalesce = false
				break
			}
		}

		if can_coalesce {
			strides := NAD_STRIDES(NIT_INDEX_AXISDATA(iter, ad_compress))

			ad++
			axisdata := NIT_INDEX_AXISDATA(iter, ad)
			NIT_INDEX_AXISDATA(iter, ad_compress).shape *= NAD_SHAPE(axisdata)
			for istrides := 0; istrides < nstrides; istrides++ {
				if strides[istrides] == 0 {
					strides[istrides] = NAD_STRIDES(axisdata)[istrides]
				}
			}
		} else {
			ad++
			ad_compress++
			if ad_compress != ad {
				npyiter_copy_axisdata(NIT_INDEX_AXISDATA(iter, ad_compress), NIT_INDEX_AXISDATA(iter, ad))
			}
			new_ndim++
		}
	}

	/*
	 * If the number of axes shrunk, reset the perm and
	 * compress the data into the new layout.
	 */
	if new_ndim < ndim {
		perm := NIT_PERM(iter)

		/* Reset to an identity perm */
		for idim := 0; idim < new_ndim; idim++ {
			perm[idim] = int8(idim)
		}
		iter.ndim = new_ndim
	}
}

/*
 * If errmsg is non-NULL, it should point to a variable which will
 * receive the error message, and no Python exception will be set.
 * This is so that the function can be called from code not holding
 * the GIL.
 */
func npyiter_allocate_buffers(ts *vm.ThreadState, iter *NpyIter, errmsg *string) bool {
	nop := NIT_NOP(iter)

	op_itflags := NIT_OPITFLAGS(iter)
	bufferdata := NIT_BUFFERDATA(iter)
	op_dtype := NIT_DTYPES(iter)
	buffersize := bufferdata.buffersize
	buffers := NBF_BUFFERS(bufferdata)

	for iop := 0; iop < nop; iop++ {
		flags := op_itflags[iop]

		/*
		 * If we have determined that a buffer may be needed,
		 * allocate one.
		 */
		if flags&NPY_OP_ITFLAG_BUFNEVER == 0 {
			itemsize := op_dtype[iop].Elsize
			var alloc_size npy_intp
			if npy_mul_sizes_with_overflow(&alloc_size, itemsize, buffersize) {
				if errmsg == nil {
					vm.PyErr_NoMemory(ts)
				} else {
					*errmsg = "out of memory"
				}
				for i := 0; i < iop; i++ {
					buffers[i] = nullptr
				}
				return false
			}
			// orochi: Go's memory is zeroed, which NPY_NEEDS_INIT asks for.
			buffers[iop] = PyDataMem_UserNEW(alloc_size, op_dtype[iop])
		}
	}

	return true
}

/*
 * This sets the AXISDATA portion of the iterator to the specified
 * iterindex, updating the pointers as well.  This function does
 * no error checking.
 */
func npyiter_goto_iterindex(iter *NpyIter, iterindex npy_intp) {
	itflags := NIT_ITFLAGS(iter)
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)

	dataptrs := NIT_DATAPTRS(iter)

	nstrides := NAD_NSTRIDES(itflags, nop)

	iter.iterindex = iterindex

	if ndim == 0 {
		ndim = 1
	}

	for istrides := 0; istrides < nstrides; istrides++ {
		dataptrs[istrides] = NIT_RESETDATAPTR(iter)[istrides]
	}

	if iterindex == 0 {
		for idim := 0; idim < ndim; idim++ {
			NIT_INDEX_AXISDATA(iter, idim).index = 0
		}
	} else {
		/*
		 * Set the multi-index, from the fastest-changing to the
		 * slowest-changing.
		 */
		for idim := 0; idim < ndim; idim++ {
			axisdata := NIT_INDEX_AXISDATA(iter, idim)
			shape := NAD_SHAPE(axisdata)
			i := iterindex
			iterindex /= shape
			axisdata.index = i - iterindex*shape

			strides := NAD_STRIDES(axisdata)
			for istrides := 0; istrides < nstrides; istrides++ {
				dataptrs[istrides] = dataptrs[istrides].add(NAD_INDEX(axisdata) * strides[istrides])
			}
		}
	}

	if itflags&NPY_ITFLAG_BUFFER != 0 {
		/* Find the remainder if chunking to the buffers coresize */
		fact := NIT_ITERINDEX(iter) / NIT_BUFFERDATA(iter).coresize
		offset := NIT_ITERINDEX(iter) - fact*NIT_BUFFERDATA(iter).coresize
		NIT_BUFFERDATA(iter).coreoffset = offset
	} else if itflags&NPY_ITFLAG_EXLOOP != 0 {
		/* If buffered, user pointers are updated during buffer copy. */
		copy(NIT_USERPTRS(iter)[:nstrides], dataptrs[:nstrides])
	}
}

/*
 * This helper fills the bufferdata copy information for an operand.  It
 * is very specific to copy from and to buffers.
 *
 * orochi: C returns pointers into the axis data (stepped through with
 * axisdata_incr) or to op_transfersize; op_strides, op_shape and op_coords
 * are slices gathered from the axis data instead, to be stepped through
 * with an increment of 1. op_shape of a 1-D copy is op_transfersize as it
 * is when the function returns, which is what C's pointer reads.
 */
func npyiter_fill_buffercopy_params(
	nop, iop, ndim int, opitflags npyiter_opitflags, transfersize npy_intp,
	bufferdata *NpyIter_BufferData,
	iter *NpyIter,
	outer_axisdata *NpyIter_AxisData,
	ndim_transfer *int,
	op_transfersize *npy_intp,
	buf_stride *npy_intp,
	op_strides, op_shape, op_coords *[]npy_intp) {
	/*
	 * Set up if we had to do the full generic copy.
	 * NOTE: Except the transfersize itself everything here is fixed
	 *       and we could create it once early on.
	 */
	*ndim_transfer = ndim
	*op_transfersize = transfersize

	if (opitflags&NPY_OP_ITFLAG_REDUCE) != 0 && (NAD_STRIDES(outer_axisdata)[iop] != 0) {
		/*
		 * Reduce with all inner strides ==0 (outer !=0).  We buffer the outer
		 * stride which also means buffering only outersize items.
		 * (If the outer stride is 0, some inner ones are guaranteed nonzero.)
		 */
		*ndim_transfer = 1
		*op_transfersize = bufferdata.outersize
		*buf_stride = NBF_REDUCE_OUTERSTRIDES(bufferdata)[iop]

		*op_shape = []npy_intp{*op_transfersize}
		*op_strides = []npy_intp{NAD_STRIDES(outer_axisdata)[iop]}
		return
	}

	/*
	 * The copy is now a typical copy into a contiguous buffer.
	 * If it is a reduce, we only copy the inner part (i.e. less).
	 * The buffer strides are now always contiguous.
	 */
	*buf_stride = NBF_STRIDES(bufferdata)[iop]

	if opitflags&NPY_OP_ITFLAG_REDUCE != 0 {
		/* Outer dim is reduced, so omit it from copying */
		*ndim_transfer -= 1
		if *op_transfersize > bufferdata.coresize {
			*op_transfersize = bufferdata.coresize
		}
		/* copy setup is identical to non-reduced now. */
	}

	if opitflags&NPY_OP_ITFLAG_BUF_SINGLESTRIDE != 0 {
		*ndim_transfer = 1
		*op_strides = []npy_intp{NAD_STRIDES(&iter.axisdata[0])[iop]}
		if (*op_strides)[0] == 0 && (opitflags&NPY_OP_ITFLAG_CONTIG == 0 ||
			opitflags&NPY_OP_ITFLAG_WRITE != 0) {
			/*
			 * If the user didn't force contig, optimize single element.
			 * (Unless CONTIG was requested and this is not a write/reduce!)
			 */
			*op_transfersize = 1
			*buf_stride = 0
		}
		*op_shape = []npy_intp{*op_transfersize}
	} else {
		/* We do a full multi-dimensional copy */
		*op_shape = make([]npy_intp, ndim)
		*op_coords = make([]npy_intp, ndim)
		*op_strides = make([]npy_intp, ndim)
		for idim := 0; idim < ndim; idim++ {
			ad := &iter.axisdata[idim]
			(*op_shape)[idim] = NAD_SHAPE(ad)
			(*op_coords)[idim] = NAD_INDEX(ad)
			(*op_strides)[idim] = NAD_STRIDES(ad)[iop]
		}
	}
}

/*
 * This gets called after the buffers have been exhausted, and
 * their data needs to be written back to the arrays.  The multi-index
 * must be positioned for the beginning of the buffer.
 */
func npyiter_copy_from_buffers(ts *vm.ThreadState, iter *NpyIter) int {
	itflags := NIT_ITFLAGS(iter)
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)
	maskop := NIT_MASKOP(iter)

	op_itflags := NIT_OPITFLAGS(iter)
	bufferdata := NIT_BUFFERDATA(iter)
	var outer_axisdata *NpyIter_AxisData

	dtypes := NIT_DTYPES(iter)
	strides := NBF_STRIDES(bufferdata)
	transfersize := bufferdata.size

	dataptrs := NIT_DATAPTRS(iter)
	buffers := NBF_BUFFERS(bufferdata)
	var buffer dataptr

	/* If we're past the end, nothing to copy */
	if bufferdata.size == 0 {
		return 0
	}

	if itflags&NPY_ITFLAG_REDUCE != 0 {
		outer_axisdata = NIT_INDEX_AXISDATA(iter, int(bufferdata.outerdim))
		transfersize *= bufferdata.outersize
	}

	transferinfo := NBF_TRANSFERINFO(bufferdata)
	for iop := 0; iop < nop; iop++ {
		if op_itflags[iop]&NPY_OP_ITFLAG_BUFNEVER != 0 {
			continue
		}

		/* Currently, we always trash the buffer if there are references */
		if PyDataType_REFCHK(dtypes[iop]) {
			NIT_OPITFLAGS(iter)[iop] &^= NPY_OP_ITFLAG_BUF_REUSABLE
		}

		buffer = buffers[iop]
		/*
		 * Copy the data back to the arrays.  If the type has refs,
		 * this function moves them so the buffer's refs are released.
		 *
		 * The flag USINGBUFFER is set when the buffer was used, so
		 * only copy back when this flag is on.
		 */
		if transferinfo[iop].write.Func != nil {
			zero := []npy_intp{0} /* used as coord for 1-D copies */
			var ndim_transfer int
			var op_transfersize npy_intp
			var src_stride npy_intp
			var dst_strides []npy_intp
			dst_coords := zero
			var dst_shape []npy_intp

			npyiter_fill_buffercopy_params(nop, iop, ndim, op_itflags[iop],
				transfersize, bufferdata, iter, outer_axisdata,
				&ndim_transfer, &op_transfersize, &src_stride,
				&dst_strides, &dst_shape, &dst_coords)

			/* WRITEMASKED operand */
			if op_itflags[iop]&NPY_OP_ITFLAG_WRITEMASKED != 0 {
				var maskptr dataptr

				/*
				 * The mask pointer may be in the buffer or in
				 * the array, detect which one.
				 */
				if op_itflags[maskop]&NPY_OP_ITFLAG_BUFNEVER != 0 {
					maskptr = dataptrs[maskop]
				} else {
					maskptr = buffers[maskop]
				}

				// orochi: PyArray_TransferMaskedStridedToNDim(ndim_transfer,
				// dataptrs[iop], dst_strides, 1, buffer, src_stride, maskptr,
				// strides[maskop], ...) is not translated yet; nothing gets
				// here, as PyArray_GetMaskedDTypeTransferFunction raises.
				_, _ = maskptr, strides[maskop]
				return notTranslated(ts, "PyArray_TransferMaskedStridedToNDim")
			} else {
				/* Regular operand */
				if PyArray_TransferStridedToNDim(ts, npy_intp(ndim_transfer),
					dataptrs[iop], dst_strides, 1,
					buffer, src_stride,
					dst_coords, 1,
					dst_shape, 1,
					op_transfersize, dtypes[iop].Elsize,
					&transferinfo[iop].write) < 0 {
					return -1
				}
			}
		} else if transferinfo[iop].clear.Func != nil {
			/* If there's no copy back, we may have to decrement refs.  In
			 * this case, the transfer is instead a function which clears
			 * (DECREFs) the single input.
			 *
			 * The flag USINGBUFFER is set when the buffer was used, so
			 * only decrement refs when this flag is on.
			 */
			buf_stride := dtypes[iop].Elsize
			// TODO: transfersize is too large for reductions
			if transferinfo[iop].clear.Func(ts,
				nil, transferinfo[iop].clear.Descr, buffer, transfersize,
				buf_stride, transferinfo[iop].clear.Auxdata) < 0 {
				/* Since this should only decrement, it should never error */
				return -1
			}
		}
	}

	return 0
}

/*
 * This gets called after the iterator has been positioned to a multi-index
 * for the start of a buffer.  It decides which operands need a buffer,
 * and copies the data into the buffers.
 *
 * If passed, this function expects `prev_dataptrs` to be `NIT_USERPTRS`
 * (they are reset after querying `prev_dataptrs`).
 */
func npyiter_copy_to_buffers(ts *vm.ThreadState, iter *NpyIter, prev_dataptrs []dataptr) int {
	itflags := NIT_ITFLAGS(iter)
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)

	op_itflags := NIT_OPITFLAGS(iter)
	bufferdata := NIT_BUFFERDATA(iter)

	operands := NIT_OPERANDS(iter)

	user_ptrs := NIT_USERPTRS(iter)
	dataptrs := NIT_DATAPTRS(iter)
	buffers := NBF_BUFFERS(bufferdata)

	/* Fetch the maximum size we may wish to copy (or use if unbuffered) */
	iterindex := NIT_ITERINDEX(iter)
	iterend := NIT_ITEREND(iter)
	transfersize := bufferdata.buffersize
	outer_axisdata := NIT_INDEX_AXISDATA(iter, int(bufferdata.outerdim))
	remaining_outersize := outer_axisdata.shape - outer_axisdata.index

	/*
	 * If there is a coreoffset just copy to the end of a single coresize
	 * NB: Also if the size is shrunk, we definitely won't set buffer re-use.
	 */
	if bufferdata.coreoffset != 0 {
		prev_dataptrs = nil /* No way we can re-use the buffers safely. */
		transfersize = bufferdata.coresize - bufferdata.coreoffset
	} else if transfersize > bufferdata.coresize*remaining_outersize {
		/*
		 * Shrink transfersize to not go beyond outer axis size.  If not
		 * a reduction, it is unclear that this is necessary.
		 */
		transfersize = bufferdata.coresize * remaining_outersize
	}

	/* And ensure that we don't go beyond the iterator end (if ranged) */
	if transfersize > iterend-iterindex {
		transfersize = iterend - iterindex
	}

	bufferdata.size = transfersize
	bufferdata.bufiterend = iterindex + transfersize

	if transfersize == 0 {
		return 0
	}

	if itflags&NPY_ITFLAG_REDUCE != 0 {
		bufferdata.outersize = transfersize / bufferdata.coresize
		if bufferdata.outersize > 1 {
			/* WARNING: bufferdata->size does not include reduce-outersize */
			bufferdata.size = bufferdata.coresize
			bufferdata.bufiterend = iterindex + bufferdata.coresize
		}
		bufferdata.reduce_pos = 0
	}

	transferinfo := NBF_TRANSFERINFO(bufferdata)
	for iop := 0; iop < nop; iop++ {
		if op_itflags[iop]&NPY_OP_ITFLAG_BUFNEVER != 0 {
			user_ptrs[iop] = dataptrs[iop]
			NBF_REDUCE_OUTERPTRS(bufferdata)[iop] = dataptrs[iop]
			continue
		}

		/*
		 * We may be able to reuse buffers if the pointer is unchanged and
		 * there is no coreoffset (which sets `prev_dataptrs = NULL` above).
		 * We re-use `user_ptrs` for `prev_dataptrs` to simplify `iternext()`.
		 */
		unchanged_ptr_and_no_offset := prev_dataptrs != nil && prev_dataptrs[iop] == dataptrs[iop]

		user_ptrs[iop] = buffers[iop]
		NBF_REDUCE_OUTERPTRS(bufferdata)[iop] = buffers[iop]

		if op_itflags[iop]&NPY_OP_ITFLAG_READ == 0 {
			continue
		}

		if unchanged_ptr_and_no_offset && op_itflags[iop]&NPY_OP_ITFLAG_BUF_REUSABLE != 0 {
			continue
		} else if transfersize == bufferdata.buffersize ||
			(transfersize >= bufferdata.coresize &&
				op_itflags[iop]&NPY_OP_ITFLAG_REDUCE != 0 &&
				NAD_STRIDES(outer_axisdata)[iop] == 0) {
			/*
			 * If we have a full copy or a reduce with 0 stride outer and
			 * a copy larger than the coresize, this is now re-usable.
			 * NB: With a core-offset, we always copy less than the core-size.
			 */
			NIT_OPITFLAGS(iter)[iop] |= NPY_OP_ITFLAG_BUF_REUSABLE
		} else {
			NIT_OPITFLAGS(iter)[iop] &^= NPY_OP_ITFLAG_BUF_REUSABLE
		}

		zero := []npy_intp{0} /* used as coord for 1-D copies */
		var ndim_transfer int
		var op_transfersize npy_intp
		var dst_stride npy_intp
		var src_strides []npy_intp
		src_coords := zero
		var src_shape []npy_intp
		src_itemsize := PyArray_DESCR(operands[iop]).Elsize

		npyiter_fill_buffercopy_params(nop, iop, ndim, op_itflags[iop],
			transfersize, bufferdata, iter, outer_axisdata,
			&ndim_transfer, &op_transfersize, &dst_stride,
			&src_strides, &src_shape, &src_coords)

		/*
		 * Copy data to the buffers if necessary.
		 *
		 * We always copy if the operand has references. In that case
		 * a "write" function must be in use that either copies or clears
		 * the buffer.
		 * This write from buffer call does not check for skip-transfer
		 * so we have to assume the buffer is cleared.  For dtypes that
		 * do not have references, we can assume that the write function
		 * will leave the source (buffer) unmodified.
		 */
		if PyArray_TransferNDimToStrided(ts,
			npy_intp(ndim_transfer), buffers[iop], dst_stride,
			dataptrs[iop], src_strides, 1,
			src_coords, 1,
			src_shape, 1,
			op_transfersize, src_itemsize,
			&transferinfo[iop].read) < 0 {
			return -1
		}
	}

	return 0
}

/**
 * This function clears any references still held by the buffers and should
 * only be used to discard buffers if an error occurred.
 *
 * @param iter Iterator
 */
func npyiter_clear_buffers(ts *vm.ThreadState, iter *NpyIter) {
	nop := iter.nop
	bufferdata := NIT_BUFFERDATA(iter)

	if bufferdata.size == 0 {
		/* if the buffers are empty already, there is nothing to do */
		return
	}

	/*
	 * The iterator may be using a dtype with references (as of writing this
	 * means Python objects, but does not need to stay that way).
	 * In that case, further cleanup may be necessary and we clear buffers
	 * explicitly.
	 */
	// orochi: PyErr_Fetch/PyErr_Restore are the raised-exception pair.
	exc := vm.PyErr_GetRaisedException(ts)

	/* Cleanup any buffers with references */
	buffers := NBF_BUFFERS(bufferdata)

	transferinfo := NBF_TRANSFERINFO(bufferdata)
	dtypes := NIT_DTYPES(iter)
	op_itflags := NIT_OPITFLAGS(iter)
	for iop := 0; iop < nop; iop++ {
		if transferinfo[iop].clear.Func == nil {
			continue
		}
		if buffers[iop].isNULL() {
			continue
		}
		/* Buffer cannot be re-used (not that we should ever try!) */
		op_itflags[iop] &^= NPY_OP_ITFLAG_BUF_REUSABLE

		itemsize := dtypes[iop].Elsize
		if transferinfo[iop].clear.Func(ts, nil,
			dtypes[iop], buffers[iop], bufferdata.size, itemsize,
			transferinfo[iop].clear.Auxdata) < 0 {
			/* This should never fail; if it does write it out */
			vm.PyErr_WriteUnraisable(ts, vm.NULL)
		}
	}
	/* Signal that the buffers are empty */
	bufferdata.size = 0
	vm.PyErr_SetRaisedException(ts, exc)
}

func npyiter_has_writeback(iter *NpyIter) bool {
	if iter == nil {
		return false
	}
	nop := NIT_NOP(iter)
	op_itflags := NIT_OPITFLAGS(iter)

	for iop := 0; iop < nop; iop++ {
		if op_itflags[iop]&NPY_OP_ITFLAG_HAS_WRITEBACK != 0 {
			return true
		}
	}
	return false
}
