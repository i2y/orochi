// Translates numpy/_core/src/multiarray/nditer_constr.c of NumPy 2.5.5: the
// construction of the array iterator (NpyIter_AdvancedNew and its helpers)
// and NpyIter_Deallocate.
//
// See nditer_impl.go for the representation of NpyIter.
//
// orochi: what is not translated yet (each raises NotImplementedError
// through notTranslated with the C function's name):
//   - npyiter_get_common_dtype's PyArray_ResultType, byte-swapped
//     operands with NPY_ITER_NBO (PyArray_DescrNewByteorder), output
//     subtypes of ndarray subclasses (PyArray_GetPriority), and
//     NPY_ITER_COMMON_DTYPE beyond identical dtypes.
//   - NpyIter_MultiNew and NpyIter_Copy are left out until a caller
//     needs them.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

/*NUMPY_API
 * Allocate a new iterator for multiple array objects, and advanced
 * options for controlling the broadcasting, shape, and buffer size.
 */
// orochi: op_in, op_flags and op_request_dtypes are slices of nop (nil
// op_request_dtypes is C's NULL); op_axes is nil or a slice of nop slices
// of oa_ndim (a nil entry is C's NULL); itershape is nil or oa_ndim long.
func NpyIter_AdvancedNew(ts *vm.ThreadState, nop int, op_in []*PyArrayObject, flags uint32,
	order NPY_ORDER, casting NPY_CASTING,
	op_flags []uint32,
	op_request_dtypes []*PyArray_Descr,
	oa_ndim int, op_axes [][]int, itershape []npy_intp,
	buffersize npy_intp) *NpyIter {
	var itflags uint32 = NPY_ITFLAG_IDENTPERM
	var idim, ndim int
	var iop int

	/* The iterator being constructed */
	var iter *NpyIter

	/* Per-operand values */
	var op []*PyArrayObject
	var op_dtype []*PyArray_Descr
	var op_itflags []npyiter_opitflags
	var op_dataptr []dataptr

	var perm []int8
	var bufferdata *NpyIter_BufferData
	any_allocate, any_missing_dtypes, need_subtype := false, false, false

	/* The subtype for automatically allocated outputs */
	subtype_priority := NPY_PRIORITY
	subtype := &PyArray_Type

	/*
	 * Before 1.8, if `oa_ndim == 0`, this meant `op_axes != NULL` was an error.
	 * With 1.8, `oa_ndim == -1` takes this role, while op_axes in that case
	 * enforces a 0-d iterator. Using `oa_ndim == 0` with `op_axes == NULL`
	 * is thus an error in 1.13 after deprecation.
	 */
	if oa_ndim == 0 && op_axes == nil {
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"Using `oa_ndim == 0` when `op_axes` is NULL. "+
				"Use `oa_ndim == -1` or the MultiNew "+
				"iterator for NumPy <1.8 compatibility")
		return nil
	}

	/* Error check 'oa_ndim' and 'op_axes', which must be used together */
	if !npyiter_check_op_axes(ts, nop, oa_ndim, op_axes, itershape) {
		return nil
	}

	/* Check the global iterator flags */
	if !npyiter_check_global_flags(ts, flags, &itflags) {
		return nil
	}

	/* Calculate how many dimensions the iterator should have */
	ndim = npyiter_calculate_ndim(nop, op_in, oa_ndim)

	/* Allocate memory for the iterator */
	iter = npyiter_alloc(itflags, ndim, nop)

	/* Fill in the basic data */
	iter.itflags = itflags
	iter.ndim = ndim
	iter.nop = nop
	iter.maskop = -1
	iter.iterindex = 0

	op = NIT_OPERANDS(iter)
	op_dtype = NIT_DTYPES(iter)
	op_itflags = NIT_OPITFLAGS(iter)
	op_dataptr = NIT_RESETDATAPTR(iter)

	/* Prepare all the operands */
	if !npyiter_prepare_operands(ts, nop, op_in, op, op_dataptr,
		op_request_dtypes, op_dtype,
		flags,
		op_flags, op_itflags,
		&iter.maskop) {
		return nil
	}
	/* Set resetindex to zero as well (it's just after the resetdataptr) */
	op_dataptr[nop] = dataptr{}

	/*
	 * Initialize buffer data (must set the buffers and transferdata
	 * to NULL before we might deallocate the iterator).
	 */
	if itflags&NPY_ITFLAG_BUFFER != 0 {
		bufferdata = NIT_BUFFERDATA(iter)
		bufferdata.size = 0
		// orochi: npyiter_alloc made the buffers NULL and the transfer
		// info empty.
	}

	/* Fill in the AXISDATA arrays and set the ITERSIZE field */
	if !npyiter_fill_axisdata(ts, iter, flags, op_itflags, op_dataptr,
		op_flags, op_axes, itershape) {
		NpyIter_Deallocate(ts, iter)
		return nil
	}

	/*
	 * If an index was requested, compute the strides for it.
	 * Note that we must do this before changing the order of the
	 * axes
	 */
	npyiter_compute_index_strides(iter, flags)

	/* Initialize the perm to the identity */
	perm = NIT_PERM(iter)
	for idim = 0; idim < ndim; idim++ {
		perm[idim] = int8(idim)
	}

	/*
	 * If an iteration order is being forced, apply it.
	 */
	npyiter_apply_forced_iteration_order(iter, order)
	itflags = NIT_ITFLAGS(iter)

	/* Set some flags for allocated outputs */
	for iop = 0; iop < nop; iop++ {
		if op[iop] == nil {
			/* Flag this so later we can avoid flipping axes */
			any_allocate = true
			/* If a subtype may be used, indicate so */
			if op_flags[iop]&NPY_ITER_NO_SUBTYPE == 0 {
				need_subtype = true
			}
			/*
			 * If the data type wasn't provided, will need to
			 * calculate it.
			 */
			if op_dtype[iop] == nil {
				any_missing_dtypes = true
			}
		}
	}

	/*
	 * If the ordering was not forced, reorder the axes
	 * and flip negative strides to find the best one.
	 */
	if itflags&NPY_ITFLAG_FORCEDORDER == 0 {
		if ndim > 1 {
			npyiter_find_best_axis_ordering(iter)
		}
		/*
		 * If there's an output being allocated, we must not negate
		 * any strides.
		 */
		if !any_allocate && flags&NPY_ITER_DONT_NEGATE_STRIDES == 0 {
			npyiter_flip_negative_strides(iter)
		}
		itflags = NIT_ITFLAGS(iter)
	}

	if need_subtype {
		if npyiter_get_priority_subtype(ts, nop, op, op_itflags,
			&subtype_priority, &subtype) < 0 {
			NpyIter_Deallocate(ts, iter)
			return nil
		}
	}

	/*
	 * If an automatically allocated output didn't have a specified
	 * dtype, we need to figure it out now, before allocating the outputs.
	 */
	if any_missing_dtypes || flags&NPY_ITER_COMMON_DTYPE != 0 {
		only_inputs := flags&NPY_ITER_COMMON_DTYPE == 0

		op = NIT_OPERANDS(iter)
		op_dtype = NIT_DTYPES(iter)

		dtype := npyiter_get_common_dtype(ts, nop, op,
			op_itflags, op_dtype,
			op_request_dtypes,
			only_inputs)
		if dtype == nil {
			NpyIter_Deallocate(ts, iter)
			return nil
		}
		if flags&NPY_ITER_COMMON_DTYPE != 0 {
			/* Replace all the data types */
			for iop = 0; iop < nop; iop++ {
				if op_dtype[iop] != dtype {
					op_dtype[iop] = dtype
				}
			}
		} else {
			/* Replace the NULL data types */
			for iop = 0; iop < nop; iop++ {
				if op_dtype[iop] == nil {
					op_dtype[iop] = dtype
				}
			}
		}
	}

	/*
	 * All of the data types have been settled, so it's time
	 * to check that data type conversions are following the
	 * casting rules.
	 */
	if !npyiter_check_casting(ts, nop, op, op_dtype, casting, op_itflags) {
		NpyIter_Deallocate(ts, iter)
		return nil
	}

	/*
	 * At this point, the iteration order has been finalized. so
	 * any allocation of ops that were NULL, or any temporary
	 * copying due to casting/byte order/alignment can be
	 * done now using a memory layout matching the iterator.
	 */
	if !npyiter_allocate_arrays(ts, iter, flags, op_dtype, subtype, op_flags,
		op_itflags, op_axes) {
		NpyIter_Deallocate(ts, iter)
		return nil
	}

	/*
	 * Finally, if a multi-index wasn't requested,
	 * it may be possible to coalesce some axes together.
	 */
	if ndim > 1 && itflags&NPY_ITFLAG_HASMULTIINDEX == 0 {
		npyiter_coalesce_axes(iter)
		/*
		 * The operation may have changed the layout, so we have to
		 * get the internal pointers again.
		 */
		itflags = NIT_ITFLAGS(iter)
		ndim = NIT_NDIM(iter)
		op = NIT_OPERANDS(iter)
		op_dtype = NIT_DTYPES(iter)
		op_itflags = NIT_OPITFLAGS(iter)
		op_dataptr = NIT_RESETDATAPTR(iter)
	}

	/*
	 * Now that the axes are finished, check whether we can apply
	 * the single iteration optimization to the iternext function.
	 */
	if itflags&NPY_ITFLAG_BUFFER == 0 {
		axisdata := NIT_AXISDATA(iter)
		if itflags&NPY_ITFLAG_EXLOOP != 0 {
			if NIT_ITERSIZE(iter) == NAD_SHAPE(axisdata) {
				iter.itflags |= NPY_ITFLAG_ONEITERATION
			}
		} else if NIT_ITERSIZE(iter) == 1 {
			iter.itflags |= NPY_ITFLAG_ONEITERATION
		}
	}

	/* If buffering is set prepare it */
	if itflags&NPY_ITFLAG_BUFFER != 0 {
		if npyiter_find_buffering_setup(iter, buffersize) < 0 {
			NpyIter_Deallocate(ts, iter)
			return nil
		}

		/*
		 * Initialize for use in FirstVisit, which may be called before
		 * the buffers are filled and the reduce pos is updated.
		 */
		bufferdata.reduce_pos = 0

		if !npyiter_allocate_transfer_functions(ts, iter) {
			NpyIter_Deallocate(ts, iter)
			return nil
		}
		if itflags&NPY_ITFLAG_DELAYBUF == 0 {
			/* Allocate the buffers if that is not delayed */
			if !npyiter_allocate_buffers(ts, iter, nil) {
				NpyIter_Deallocate(ts, iter)
				return nil
			}

			/* Prepare the next buffers and set iterend/size */
			if npyiter_copy_to_buffers(ts, iter, nil) < 0 {
				NpyIter_Deallocate(ts, iter)
				return nil
			}
		}
	} else if itflags&NPY_ITFLAG_EXLOOP != 0 {
		/* make sure to update the user pointers (when buffering, it does this). */
		copy(NIT_USERPTRS(iter)[:nop], NIT_DATAPTRS(iter)[:nop])
	}

	return iter
}

// NpyIter_Deallocate deallocates an iterator: it writes back any data
// still in the buffers and resolves the writeback copies. It returns
// NPY_SUCCEED, or NPY_FAIL when an error is set.
func NpyIter_Deallocate(ts *vm.ThreadState, iter *NpyIter) int {
	success := NPY_FAIL
	if vm.PyErr_Occurred(ts) == nil {
		success = NPY_SUCCEED
	}

	if iter == nil {
		return success
	}

	itflags := NIT_ITFLAGS(iter)
	nop := NIT_NOP(iter)
	op_itflags := NIT_OPITFLAGS(iter)

	/* Deallocate any buffers and buffering data */
	if itflags&NPY_ITFLAG_BUFFER != 0 {
		/* Ensure no data is held by the buffers before they are cleared */
		if success == NPY_SUCCEED {
			if npyiter_copy_from_buffers(ts, iter) < 0 {
				success = NPY_FAIL
			}
		} else {
			npyiter_clear_buffers(ts, iter)
		}

		bufferdata := NIT_BUFFERDATA(iter)
		// orochi: the buffers are Go's to free (PyArray_free).

		transferinfo := NBF_TRANSFERINFO(bufferdata)
		/* read bufferdata */
		for iop := 0; iop < nop; iop++ {
			NPY_cast_info_xfree(&transferinfo[iop].read)
			NPY_cast_info_xfree(&transferinfo[iop].write)
			NPY_traverse_info_xfree(&transferinfo[iop].clear)
		}
	}

	/*
	 * Deallocate all the dtypes and objects that were iterated and resolve
	 * any writeback buffers created by the iterator.
	 */
	for iop := 0; iop < nop; iop++ {
		if op_itflags[iop]&NPY_OP_ITFLAG_HAS_WRITEBACK != 0 {
			if success == NPY_SUCCEED && PyArray_ResolveWritebackIfCopy(ts, NIT_OPERANDS(iter)[iop]) < 0 {
				success = NPY_FAIL
			} else {
				PyArray_DiscardWritebackIfCopy(NIT_OPERANDS(iter)[iop])
			}
		}
	}
	return success
}

/* Checks 'flags' for (C|F)_ORDER_INDEX, MULTI_INDEX, and EXTERNAL_LOOP,
 * setting the appropriate internal flags in 'itflags'.
 *
 * Returns 1 on success, 0 on error.
 */
func npyiter_check_global_flags(ts *vm.ThreadState, flags uint32, itflags *uint32) bool {
	if flags&NPY_ITER_PER_OP_FLAGS != 0 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"A per-operand flag was passed as a global flag "+
				"to the iterator constructor")
		return false
	}

	/* Check for an index */
	if flags&(NPY_ITER_C_INDEX|NPY_ITER_F_INDEX) != 0 {
		if flags&(NPY_ITER_C_INDEX|NPY_ITER_F_INDEX) == NPY_ITER_C_INDEX|NPY_ITER_F_INDEX {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"Iterator flags C_INDEX and "+
					"F_INDEX cannot both be specified")
			return false
		}
		*itflags |= NPY_ITFLAG_HASINDEX
	}
	/* Check if a multi-index was requested */
	if flags&NPY_ITER_MULTI_INDEX != 0 {
		/*
		 * This flag primarily disables dimension manipulations that
		 * would produce an incorrect multi-index.
		 */
		*itflags |= NPY_ITFLAG_HASMULTIINDEX
	}
	/* Check if the caller wants to handle inner iteration */
	if flags&NPY_ITER_EXTERNAL_LOOP != 0 {
		if *itflags&(NPY_ITFLAG_HASINDEX|NPY_ITFLAG_HASMULTIINDEX) != 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"Iterator flag EXTERNAL_LOOP cannot be used "+
					"if an index or multi-index is being tracked")
			return false
		}
		*itflags |= NPY_ITFLAG_EXLOOP
	}
	/* Ranged */
	if flags&NPY_ITER_RANGED != 0 {
		*itflags |= NPY_ITFLAG_RANGE
		if flags&NPY_ITER_EXTERNAL_LOOP != 0 && flags&NPY_ITER_BUFFERED == 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"Iterator flag RANGED cannot be used with "+
					"the flag EXTERNAL_LOOP unless "+
					"BUFFERED is also enabled")
			return false
		}
	}
	/* Buffering */
	if flags&NPY_ITER_BUFFERED != 0 {
		*itflags |= NPY_ITFLAG_BUFFER
		if flags&NPY_ITER_GROWINNER != 0 {
			*itflags |= NPY_ITFLAG_GROWINNER
		}
		if flags&NPY_ITER_DELAY_BUFALLOC != 0 {
			*itflags |= NPY_ITFLAG_DELAYBUF
		}
	}

	return true
}

func npyiter_check_op_axes(ts *vm.ThreadState, nop, oa_ndim int, op_axes [][]int,
	itershape []npy_intp) bool {
	var axes_dupcheck [NPY_MAXDIMS]byte

	if oa_ndim < 0 {
		/*
		 * If `oa_ndim < 0`, `op_axes` and `itershape` are signalled to
		 * be unused and should be NULL. (Before NumPy 1.8 this was
		 * signalled by `oa_ndim == 0`.)
		 */
		if op_axes != nil || itershape != nil {
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"If 'op_axes' or 'itershape' is not NULL in the iterator "+
					"constructor, 'oa_ndim' must be zero or greater")
			return false
		}
		return true
	}
	if oa_ndim > NPY_MAXDIMS {
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"Cannot construct an iterator with more than %d dimensions "+
				"(%d were requested for op_axes)",
			NPY_MAXDIMS, oa_ndim)
		return false
	}
	if op_axes == nil {
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"If 'oa_ndim' is zero or greater in the iterator "+
				"constructor, then op_axes cannot be NULL")
		return false
	}

	/* Check that there are no duplicates in op_axes */
	for iop := 0; iop < nop; iop++ {
		axes := op_axes[iop]
		if axes != nil {
			axes_dupcheck = [NPY_MAXDIMS]byte{}
			for idim := 0; idim < oa_ndim; idim++ {
				i := npyiter_get_op_axis(axes[idim], nil)

				if i >= 0 {
					if i >= NPY_MAXDIMS {
						vm.PyErr_Format(ts, vm.PyExc_ValueError,
							"The 'op_axes' provided to the iterator "+
								"constructor for operand %d "+
								"contained invalid "+
								"values %d", iop, i)
						return false
					} else if axes_dupcheck[i] == 1 {
						vm.PyErr_Format(ts, vm.PyExc_ValueError,
							"The 'op_axes' provided to the iterator "+
								"constructor for operand %d "+
								"contained duplicate "+
								"value %d", iop, i)
						return false
					} else {
						axes_dupcheck[i] = 1
					}
				}
			}
		}
	}

	return true
}

func npyiter_calculate_ndim(nop int, op_in []*PyArrayObject, oa_ndim int) int {
	/* If 'op_axes' is being used, force 'ndim' */
	if oa_ndim >= 0 {
		return oa_ndim
	}
	/* Otherwise it's the maximum 'ndim' from the operands */
	ndim := 0
	for iop := 0; iop < nop; iop++ {
		if op_in[iop] != nil {
			ondim := PyArray_NDIM(op_in[iop])
			if ondim > ndim {
				ndim = ondim
			}
		}
	}
	return ndim
}

/*
 * Checks the per-operand input flags, and fills in op_itflags.
 *
 * Returns 1 on success, 0 on failure.
 */
func npyiter_check_per_op_flags(ts *vm.ThreadState, op_flags uint32, op_itflags *npyiter_opitflags) bool {
	if op_flags&NPY_ITER_GLOBAL_FLAGS != 0 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"A global iterator flag was passed as a per-operand flag "+
				"to the iterator constructor")
		return false
	}

	/* Check the read/write flags */
	if op_flags&NPY_ITER_READONLY != 0 {
		/* The read/write flags are mutually exclusive */
		if op_flags&(NPY_ITER_READWRITE|NPY_ITER_WRITEONLY) != 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"Only one of the iterator flags READWRITE, "+
					"READONLY, and WRITEONLY may be "+
					"specified for an operand")
			return false
		}

		*op_itflags = NPY_OP_ITFLAG_READ
	} else if op_flags&NPY_ITER_READWRITE != 0 {
		/* The read/write flags are mutually exclusive */
		if op_flags&NPY_ITER_WRITEONLY != 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"Only one of the iterator flags READWRITE, "+
					"READONLY, and WRITEONLY may be "+
					"specified for an operand")
			return false
		}

		*op_itflags = NPY_OP_ITFLAG_READ | NPY_OP_ITFLAG_WRITE
	} else if op_flags&NPY_ITER_WRITEONLY != 0 {
		*op_itflags = NPY_OP_ITFLAG_WRITE
	} else {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"None of the iterator flags READWRITE, "+
				"READONLY, or WRITEONLY were "+
				"specified for an operand")
		return false
	}

	/* Check the flags for temporary copies */
	if *op_itflags&NPY_OP_ITFLAG_WRITE != 0 &&
		op_flags&(NPY_ITER_COPY|NPY_ITER_UPDATEIFCOPY) == NPY_ITER_COPY {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"If an iterator operand is writeable, must use "+
				"the flag UPDATEIFCOPY instead of "+
				"COPY")
		return false
	}

	/* Check the flag for a write masked operands */
	if op_flags&NPY_ITER_WRITEMASKED != 0 {
		if *op_itflags&NPY_OP_ITFLAG_WRITE == 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"The iterator flag WRITEMASKED may only "+
					"be used with READWRITE or WRITEONLY")
			return false
		}
		if op_flags&NPY_ITER_ARRAYMASK != 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"The iterator flag WRITEMASKED may not "+
					"be used together with ARRAYMASK")
			return false
		}
		*op_itflags |= NPY_OP_ITFLAG_WRITEMASKED
	}

	if op_flags&NPY_ITER_VIRTUAL != 0 {
		if op_flags&NPY_ITER_READWRITE == 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"The iterator flag VIRTUAL should be "+
					"be used together with READWRITE")
			return false
		}
		*op_itflags |= NPY_OP_ITFLAG_VIRTUAL
	}

	if op_flags&NPY_ITER_CONTIG != 0 {
		*op_itflags |= NPY_OP_ITFLAG_CONTIG
	}

	return true
}

/*
 * Prepares a constructor operand.  Assumes a reference to 'op'
 * is owned, and that 'op' may be replaced.  Fills in 'op_dataptr',
 * 'op_dtype', and may modify 'op_itflags'.
 *
 * Returns 1 on success, 0 on failure.
 */
func npyiter_prepare_one_operand(ts *vm.ThreadState, op **PyArrayObject,
	op_dataptr *dataptr,
	op_request_dtype *PyArray_Descr,
	op_dtype **PyArray_Descr,
	flags uint32,
	op_flags uint32, op_itflags *npyiter_opitflags) bool {
	/* NULL operands must be automatically allocated outputs */
	if *op == nil {
		/* ALLOCATE or VIRTUAL should be enabled */
		if op_flags&(NPY_ITER_ALLOCATE|NPY_ITER_VIRTUAL) == 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"Iterator operand was NULL, but neither the "+
					"ALLOCATE nor the VIRTUAL flag was specified")
			return false
		}

		if op_flags&NPY_ITER_ALLOCATE != 0 {
			/* Writing should be enabled */
			if *op_itflags&NPY_OP_ITFLAG_WRITE == 0 {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError,
					"Automatic allocation was requested for an iterator "+
						"operand, but it wasn't flagged for writing")
				return false
			}
			/*
			 * Reading should be disabled if buffering is enabled without
			 * also enabling NPY_ITER_DELAY_BUFALLOC.  In all other cases,
			 * the caller may initialize the allocated operand to a value
			 * before beginning iteration.
			 */
			if flags&(NPY_ITER_BUFFERED|NPY_ITER_DELAY_BUFALLOC) == NPY_ITER_BUFFERED &&
				*op_itflags&NPY_OP_ITFLAG_READ != 0 {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError,
					"Automatic allocation was requested for an iterator "+
						"operand, and it was flagged as readable, but "+
						"buffering  without delayed allocation was enabled")
				return false
			}

			/* If a requested dtype was provided, use it, otherwise NULL */
			*op_dtype = op_request_dtype
		} else {
			*op_dtype = nil
		}

		/* Specify bool if no dtype was requested for the mask */
		if op_flags&NPY_ITER_ARRAYMASK != 0 {
			if *op_dtype == nil {
				*op_dtype = PyArray_DescrFromType(ts, NPY_BOOL)
				if *op_dtype == nil {
					return false
				}
			}
		}

		*op_dataptr = nullptr

		return true
	}

	/* VIRTUAL operands must be NULL */
	if op_flags&NPY_ITER_VIRTUAL != 0 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"Iterator operand flag VIRTUAL was specified, "+
				"but the operand was not NULL")
		return false
	}

	// orochi: C checks PyArray_Check(*op) here; Go's *PyArrayObject is
	// always an array, so the "Iterator inputs must be ndarrays" branch
	// cannot be reached.
	if *op_itflags&NPY_OP_ITFLAG_WRITE != 0 &&
		PyArray_FailUnlessWriteable(ts, *op, "operand array with iterator "+
			"write flag set") < 0 {
		return false
	}
	if flags&NPY_ITER_ZEROSIZE_OK == 0 && PyArray_SIZE(*op) == 0 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"Iteration of zero-sized operands is not enabled")
		return false
	}
	*op_dataptr = PyArray_BYTES(*op)

	/*
	 * Checking whether casts are valid is done later, once the
	 * final data types have been selected.  For now, just store the
	 * requested type.
	 */
	if op_request_dtype != nil && op_request_dtype != PyArray_DESCR(*op) {
		/* We just have a borrowed reference to op_request_dtype */
		*op_dtype = PyArray_AdaptDescriptorToArray(ts,
			*op, nil, op_request_dtype)
		if *op_dtype == nil {
			return false
		}
	} else {
		*op_dtype = PyArray_DESCR(*op)
	}

	/*
	 * If references weren't specifically allowed, make sure there
	 * are no references in the inputs or requested dtypes.
	 */
	if flags&NPY_ITER_REFS_OK == 0 {
		dt := PyArray_DESCR(*op)
		if dt.Flags&(NPY_ITEM_REFCOUNT|NPY_ITEM_IS_POINTER) != 0 ||
			(dt != *op_dtype &&
				(*op_dtype).Flags&(NPY_ITEM_REFCOUNT|NPY_ITEM_IS_POINTER) != 0) {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"Iterator operand or requested dtype holds "+
					"references, but the NPY_ITER_REFS_OK flag was not "+
					"enabled")
			return false
		}
	}

	/* Check if the operand is in the byte order requested */
	if op_flags&NPY_ITER_NBO != 0 {
		/* Check byte order */
		if !PyArray_ISNBO((*op_dtype).Byteorder) {
			/* Replace with a new descr which is in native byte order */
			notTranslated(ts, "PyArray_DescrNewByteorder (a byte-swapped iterator operand)")
			return false
		}
	}
	/* Check if the operand is aligned */
	if op_flags&NPY_ITER_ALIGNED != 0 {
		/* Check alignment */
		if !PyArray_ISALIGNED(*op) {
			/* Indicate that byte order or alignment needs fixing */
			*op_itflags |= NPY_OP_ITFLAG_CAST
		}
	}
	/*
	 * The check for NPY_ITER_CONTIG can only be done later,
	 * once the final iteration order is settled.
	 */

	return true
}

/*
 * Process all the operands, copying new references so further processing
 * can replace the arrays if copying is necessary.
 */
func npyiter_prepare_operands(ts *vm.ThreadState, nop int, op_in []*PyArrayObject,
	op []*PyArrayObject,
	op_dataptr []dataptr,
	op_request_dtypes []*PyArray_Descr,
	op_dtype []*PyArray_Descr,
	flags uint32,
	op_flags []uint32, op_itflags []npyiter_opitflags,
	out_maskop *int) bool {
	maskop := -1
	any_writemasked_ops := false

	/*
	 * Here we just prepare the provided operands.
	 */
	for iop := 0; iop < nop; iop++ {
		op[iop] = op_in[iop]
		op_dtype[iop] = nil

		/* Check the readonly/writeonly flags, and fill in op_itflags */
		if !npyiter_check_per_op_flags(ts, op_flags[iop], &op_itflags[iop]) {
			return false
		}

		/* Extract the operand which is for masked iteration */
		if op_flags[iop]&NPY_ITER_ARRAYMASK != 0 {
			if maskop != -1 {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError,
					"Only one iterator operand may receive an "+
						"ARRAYMASK flag")
				return false
			}

			maskop = iop
			*out_maskop = iop
		}

		if op_flags[iop]&NPY_ITER_WRITEMASKED != 0 {
			any_writemasked_ops = true
		}

		/*
		 * Prepare the operand.  This produces an op_dtype[iop] reference
		 * on success.
		 */
		var request *PyArray_Descr
		if op_request_dtypes != nil {
			request = op_request_dtypes[iop]
		}
		if !npyiter_prepare_one_operand(ts, &op[iop],
			&op_dataptr[iop],
			request,
			&op_dtype[iop],
			flags,
			op_flags[iop], &op_itflags[iop]) {
			return false
		}
	}

	if any_writemasked_ops && maskop < 0 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"An iterator operand was flagged as WRITEMASKED, "+
				"but no ARRAYMASK operand was given to supply "+
				"the mask")
		return false
	} else if !any_writemasked_ops && maskop >= 0 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"An iterator operand was flagged as the ARRAYMASK, "+
				"but no WRITEMASKED operands were given to use "+
				"the mask")
		return false
	}

	return true
}

func npyiter_casting_to_string(casting NPY_CASTING) string {
	switch casting {
	case NPY_NO_CASTING:
		return "'no'"
	case NPY_EQUIV_CASTING:
		return "'equiv'"
	case NPY_SAFE_CASTING:
		return "'safe'"
	case NPY_SAME_KIND_CASTING:
		return "'same_kind'"
	case NPY_UNSAFE_CASTING:
		return "'unsafe'"
	default:
		return "<unknown>"
	}
}

func npyiter_check_casting(ts *vm.ThreadState, nop int, op []*PyArrayObject,
	op_dtype []*PyArray_Descr,
	casting NPY_CASTING,
	op_itflags []npyiter_opitflags) bool {
	for iop := 0; iop < nop; iop++ {
		/* If the types aren't equivalent, a cast is necessary */
		view_offset := NPY_MIN_INTP
		if op[iop] != nil && !(PyArray_SafeCast(ts,
			PyArray_DESCR(op[iop]), op_dtype[iop], &view_offset,
			NPY_NO_CASTING, true) != 0 && view_offset == 0) {
			/* Check read (op -> temp) casting */
			if (op_itflags[iop]&NPY_OP_ITFLAG_READ) != 0 &&
				!PyArray_CanCastArrayTo(ts, op[iop],
					op_dtype[iop],
					casting) {
				vm.PyErr_Format(ts, vm.PyExc_TypeError,
					"Iterator operand %d dtype could not be cast from "+
						"%R to %R according to the rule %s",
					iop, descrValue(PyArray_DESCR(op[iop])), descrValue(op_dtype[iop]),
					npyiter_casting_to_string(casting))
				return false
			}
			/* Check write (temp -> op) casting */
			if (op_itflags[iop]&NPY_OP_ITFLAG_WRITE) != 0 &&
				!PyArray_CanCastTypeTo(ts, op_dtype[iop],
					PyArray_DESCR(op[iop]),
					casting) {
				vm.PyErr_Format(ts, vm.PyExc_TypeError,
					"Iterator requested dtype could not be cast from "+
						"%R to %R, the operand %d dtype, "+
						"according to the rule %s",
					descrValue(op_dtype[iop]), descrValue(PyArray_DESCR(op[iop])), iop,
					npyiter_casting_to_string(casting))
				return false
			}

			/* Indicate that this operand needs casting */
			op_itflags[iop] |= NPY_OP_ITFLAG_CAST
		}
	}

	return true
}

/*
 * Checks that the mask broadcasts to the WRITEMASK REDUCE
 * operand 'iop', but 'iop' never broadcasts to the mask.
 * If 'iop' broadcasts to the mask, the result would be more
 * than one mask value per reduction element, something which
 * is invalid.
 *
 * This check should only be called after all the operands
 * have been filled in.
 *
 * Returns 1 on success, 0 on error.
 */
func check_mask_for_writemasked_reduction(ts *vm.ThreadState, iter *NpyIter, iop int) bool {
	ndim := NIT_NDIM(iter)
	maskop := NIT_MASKOP(iter)

	for idim := 0; idim < ndim; idim++ {
		axisdata := NIT_INDEX_AXISDATA(iter, idim)
		istride := NAD_STRIDES(axisdata)[iop]
		maskstride := NAD_STRIDES(axisdata)[maskop]

		/*
		 * If 'iop' is being broadcast to 'maskop', we have
		 * the invalid situation described above.
		 */
		if maskstride != 0 && istride == 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"Iterator reduction operand is WRITEMASKED, "+
					"but also broadcasts to multiple mask values. "+
					"There can be only one mask value per WRITEMASKED "+
					"element.")
			return false
		}
	}

	return true
}

/*
 * Check whether a reduction is OK based on the flags and the operand being
 * readwrite. This path is deprecated, since usually only specific axes
 * should be reduced. If axes are specified explicitly, the flag is
 * unnecessary.
 */
func npyiter_check_reduce_ok_and_set_flags(ts *vm.ThreadState,
	iter *NpyIter, flags uint32, op_itflags []npyiter_opitflags,
	iop, maskop, dim int) bool {
	/* If it's writeable, this means a reduction */
	if op_itflags[iop]&NPY_OP_ITFLAG_WRITE != 0 {
		if flags&NPY_ITER_REDUCE_OK == 0 {
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"output operand requires a reduction along dimension %d, "+
					"but the reduction is not enabled. The dimension size of 1 "+
					"does not match the expected output shape.", dim)
			return false
		}
		if op_itflags[iop]&NPY_OP_ITFLAG_READ == 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"output operand requires a reduction, but is flagged as "+
					"write-only, not read-write")
			return false
		}
		/*
		 * The ARRAYMASK can't be a reduction, because
		 * it would be possible to write back to the
		 * array once when the ARRAYMASK says 'True',
		 * then have the reduction on the ARRAYMASK
		 * later flip to 'False', indicating that the
		 * write back should never have been done,
		 * and violating the strict masking semantics
		 */
		if iop == maskop {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"output operand requires a "+
					"reduction, but is flagged as "+
					"the ARRAYMASK operand which "+
					"is not permitted to be the "+
					"result of a reduction")
			return false
		}

		iter.itflags |= NPY_ITFLAG_REDUCE
		op_itflags[iop] |= NPY_OP_ITFLAG_REDUCE
	}
	return true
}

/**
 * Removes the (additive) NPY_ITER_REDUCTION_AXIS indication and sets
 * is_forced_broadcast to 1 if it is set. Otherwise to 0.
 *
 * @param axis The op_axes[i] to normalize.
 * @param reduction_axis Output 1 if a reduction axis, otherwise 0.
 * @returns The normalized axis (without reduce axis flag).
 */
func npyiter_get_op_axis(axis int, reduction_axis *bool) int {
	forced_broadcast := axis >= NPY_ITER_REDUCTION_AXIS(-1)

	if reduction_axis != nil {
		*reduction_axis = forced_broadcast
	}
	if forced_broadcast {
		return axis - NPY_ITER_REDUCTION_AXIS(0)
	}
	return axis
}

/*
 * Fills in the AXISDATA for the 'nop' operands, broadcasting
 * the dimensionas as necessary.  Also fills
 * in the ITERSIZE data member.
 *
 * If op_axes is not NULL, it should point to an array of ndim-sized
 * arrays, one for each op.
 *
 * Returns 1 on success, 0 on failure.
 */
func npyiter_fill_axisdata(ts *vm.ThreadState, iter *NpyIter, flags uint32, op_itflags []npyiter_opitflags,
	op_dataptr []dataptr,
	op_flags []uint32, op_axes [][]int,
	itershape []npy_intp) bool {
	itflags := NIT_ITFLAGS(iter)
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)
	maskop := NIT_MASKOP(iter)

	var ondim int
	op := NIT_OPERANDS(iter)
	var op_cur *PyArrayObject
	var broadcast_shape [NPY_MAXDIMS]npy_intp
	var idim, iop int

	/* First broadcast the shapes together */
	if itershape == nil {
		for idim = 0; idim < ndim; idim++ {
			broadcast_shape[idim] = 1
		}
	} else {
		for idim = 0; idim < ndim; idim++ {
			broadcast_shape[idim] = itershape[idim]
			/* Negative shape entries are deduced from the operands */
			if broadcast_shape[idim] < 0 {
				broadcast_shape[idim] = 1
			}
		}
	}
	for iop = 0; iop < nop; iop++ {
		op_cur = op[iop]
		if op_cur != nil {
			shape := PyArray_DIMS(op_cur)
			ondim = PyArray_NDIM(op_cur)

			if op_axes == nil || op_axes[iop] == nil {
				/*
				 * Possible if op_axes are being used, but
				 * op_axes[iop] is NULL
				 */
				if ondim > ndim {
					vm.PyErr_SetString(ts, vm.PyExc_ValueError,
						"input operand has more dimensions than allowed "+
							"by the axis remapping")
					return false
				}
				for idim = 0; idim < ondim; idim++ {
					bshape := broadcast_shape[idim+ndim-ondim]
					op_shape := shape[idim]

					if bshape == 1 {
						broadcast_shape[idim+ndim-ondim] = op_shape
					} else if bshape != op_shape && op_shape != 1 {
						return npyiter_fill_axisdata_broadcast_error(ts, iter, op_axes, itershape)
					}
				}
			} else {
				axes := op_axes[iop]
				for idim = 0; idim < ndim; idim++ {
					i := npyiter_get_op_axis(axes[idim], nil)

					if i >= 0 {
						if i < ondim {
							bshape := broadcast_shape[idim]
							op_shape := shape[i]

							if bshape == 1 {
								broadcast_shape[idim] = op_shape
							} else if bshape != op_shape && op_shape != 1 {
								return npyiter_fill_axisdata_broadcast_error(ts, iter, op_axes, itershape)
							}
						} else {
							vm.PyErr_Format(ts, vm.PyExc_ValueError,
								"Iterator input op_axes[%d][%d] (==%d) "+
									"is not a valid axis of op[%d], which "+
									"has %d dimensions ",
								iop, (ndim - idim - 1), i,
								iop, ondim)
							return false
						}
					}
				}
			}
		}
	}
	/*
	 * If a shape was provided with a 1 entry, make sure that entry didn't
	 * get expanded by broadcasting.
	 */
	if itershape != nil {
		for idim = 0; idim < ndim; idim++ {
			if itershape[idim] == 1 && broadcast_shape[idim] != 1 {
				return npyiter_fill_axisdata_broadcast_error(ts, iter, op_axes, itershape)
			}
		}
	}

	copy(NIT_DATAPTRS(iter)[:nop], op_dataptr[:nop])
	if ndim == 0 {
		/* Need to fill the first axisdata, even if the iterator is 0-d */
		axisdata := NIT_AXISDATA(iter)
		axisdata.shape = 1
		axisdata.index = 0
		clear(axisdata.strides[:nop])
	}

	/* Now process the operands, filling in the axisdata */
	for idim = 0; idim < ndim; idim++ {
		axisdata := NIT_INDEX_AXISDATA(iter, idim)
		bshape := broadcast_shape[ndim-idim-1]
		strides := NAD_STRIDES(axisdata)

		axisdata.shape = bshape
		axisdata.index = 0

		for iop = 0; iop < nop; iop++ {
			op_cur = op[iop]

			if op_axes == nil || op_axes[iop] == nil {
				if op_cur == nil {
					strides[iop] = 0
				} else {
					ondim = PyArray_NDIM(op_cur)
					if bshape == 1 {
						strides[iop] = 0
						if idim >= ondim &&
							op_flags[iop]&NPY_ITER_NO_BROADCAST != 0 {
							return npyiter_fill_axisdata_operand_different_than_broadcast(ts, iter,
								iop, op_flags, op_axes, broadcast_shape[:])
						}
					} else if idim >= ondim ||
						PyArray_DIM(op_cur, ondim-idim-1) == 1 {
						strides[iop] = 0
						if op_flags[iop]&NPY_ITER_NO_BROADCAST != 0 {
							return npyiter_fill_axisdata_operand_different_than_broadcast(ts, iter,
								iop, op_flags, op_axes, broadcast_shape[:])
						}
						/* If it's writeable, this means a reduction */
						if !npyiter_check_reduce_ok_and_set_flags(ts,
							iter, flags, op_itflags, iop, maskop, idim) {
							return false
						}
					} else {
						strides[iop] = PyArray_STRIDE(op_cur, ondim-idim-1)
					}
				}
			} else {
				axes := op_axes[iop]
				var reduction_axis bool
				i := npyiter_get_op_axis(axes[ndim-idim-1], &reduction_axis)

				if reduction_axis {
					/* This is explicitly a reduction axis */
					strides[iop] = 0
					iter.itflags |= NPY_ITFLAG_REDUCE
					op_itflags[iop] |= NPY_OP_ITFLAG_REDUCE

					if i >= 0 && op_cur != nil && PyArray_DIM(op_cur, i) != 1 {
						vm.PyErr_Format(ts, vm.PyExc_ValueError,
							"operand was set up as a reduction along axis "+
								"%d, but the length of the axis is %d "+
								"(it has to be 1)",
							i, PyArray_DIM(op_cur, i))
						return false
					}
				} else if bshape == 1 {
					/*
					 * If the full iterator shape is 1, zero always works.
					 * NOTE: We thus always allow broadcast dimensions (i = -1)
					 *       if the shape is 1.
					 */
					strides[iop] = 0
				} else if i >= 0 {
					if op_cur == nil {
						/* stride is filled later, shape will match `bshape` */
						strides[iop] = 0
					} else if PyArray_DIM(op_cur, i) == 1 {
						strides[iop] = 0
						if op_flags[iop]&NPY_ITER_NO_BROADCAST != 0 {
							return npyiter_fill_axisdata_operand_different_than_broadcast(ts, iter,
								iop, op_flags, op_axes, broadcast_shape[:])
						}
						if !npyiter_check_reduce_ok_and_set_flags(ts,
							iter, flags, op_itflags, iop, maskop, i) {
							return false
						}
					} else {
						strides[iop] = PyArray_STRIDE(op_cur, i)
					}
				} else {
					strides[iop] = 0
					/*
					 * If deleting this axis produces a reduction, but
					 * reduction wasn't enabled, throw an error.
					 * NOTE: We currently always allow new-axis if the iteration
					 *       size is 1 (thus allowing broadcasting sometimes).
					 */
					if !npyiter_check_reduce_ok_and_set_flags(ts,
						iter, flags, op_itflags, iop, maskop, i) {
						return false
					}
				}
			}
		}
	}

	/* Now fill in the ITERSIZE member */
	iter.itersize = 1
	for idim = 0; idim < ndim; idim++ {
		if npy_mul_sizes_with_overflow(&iter.itersize,
			iter.itersize, broadcast_shape[idim]) {
			if itflags&NPY_ITFLAG_HASMULTIINDEX != 0 &&
				itflags&NPY_ITFLAG_HASINDEX == 0 &&
				itflags&NPY_ITFLAG_BUFFER == 0 {
				/*
				 * If RemoveAxis may be called, the size check is delayed
				 * until either the multi index is removed, or GetIterNext
				 * is called.
				 */
				iter.itersize = -1
				break
			} else {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, "iterator is too large")
				return false
			}
		}
	}
	/* The range defaults to everything */
	iter.iterstart = 0
	iter.iterend = iter.itersize

	return true
}

// npyiter_fill_axisdata_broadcast_error is the broadcast_error label of
// npyiter_fill_axisdata.
func npyiter_fill_axisdata_broadcast_error(ts *vm.ThreadState, iter *NpyIter,
	op_axes [][]int, itershape []npy_intp) bool {
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)
	op := NIT_OPERANDS(iter)
	var remdims [NPY_MAXDIMS]npy_intp

	if op_axes == nil {
		shape1 := ""
		for iop := 0; iop < nop; iop++ {
			if op[iop] != nil {
				ndims := PyArray_NDIM(op[iop])
				dims := PyArray_DIMS(op[iop])
				shape1 += vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](convert_shape_to_string(ndims, dims, " ")))
			}
		}
		if itershape == nil {
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"operands could not be broadcast together with "+
					"shapes %s", shape1)
			return false
		} else {
			shape2 := convert_shape_to_string(ndim, itershape, "")
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"operands could not be broadcast together with "+
					"shapes %s and requested shape %s", shape1,
				vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](shape2)))
			return false
		}
	} else {
		shape1 := ""
		for iop := 0; iop < nop; iop++ {
			if op[iop] != nil {
				axes := op_axes[iop]
				ndims := PyArray_NDIM(op[iop])
				dims := PyArray_DIMS(op[iop])
				tmpstr := "->"
				if axes == nil {
					tmpstr = " "
				}

				shape1 += vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](convert_shape_to_string(ndims, dims, tmpstr)))

				if axes != nil {
					for idim := 0; idim < ndim; idim++ {
						i := npyiter_get_op_axis(axes[idim], nil)

						if i >= 0 && i < PyArray_NDIM(op[iop]) {
							remdims[idim] = PyArray_DIM(op[iop], i)
						} else {
							remdims[idim] = -1
						}
					}
					shape1 += vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](convert_shape_to_string(ndim, remdims[:], " ")))
				}
			}
		}
		if itershape == nil {
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"operands could not be broadcast together with "+
					"remapped shapes [original->remapped]: %s", shape1)
			return false
		} else {
			shape2 := convert_shape_to_string(ndim, itershape, "")
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"operands could not be broadcast together with "+
					"remapped shapes [original->remapped]: %s and "+
					"requested shape %s", shape1,
				vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](shape2)))
			return false
		}
	}
}

// npyiter_fill_axisdata_operand_different_than_broadcast is the
// operand_different_than_broadcast label of npyiter_fill_axisdata.
func npyiter_fill_axisdata_operand_different_than_broadcast(ts *vm.ThreadState, iter *NpyIter,
	iop int, op_flags []uint32, op_axes [][]int, broadcast_shape []npy_intp) bool {
	ndim := NIT_NDIM(iter)
	op := NIT_OPERANDS(iter)
	str := func(v vm.Value) string { return vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](v)) }

	/* operand shape */
	ndims := PyArray_NDIM(op[iop])
	dims := PyArray_DIMS(op[iop])
	shape1 := str(convert_shape_to_string(ndims, dims, ""))

	/* Broadcast shape */
	shape2 := str(convert_shape_to_string(ndim, broadcast_shape, ""))

	if op_axes == nil || op_axes[iop] == nil {
		/* operand shape not remapped */

		if op_flags[iop]&NPY_ITER_READONLY != 0 {
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"non-broadcastable operand with shape %s doesn't "+
					"match the broadcast shape %s", shape1, shape2)
		} else {
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"non-broadcastable output operand with shape %s doesn't "+
					"match the broadcast shape %s", shape1, shape2)
		}
		return false
	} else {
		/* operand shape remapped */

		var remdims [NPY_MAXDIMS]npy_intp
		axes := op_axes[iop]
		for idim := 0; idim < ndim; idim++ {
			i := axes[ndim-idim-1]
			if i >= 0 && i < PyArray_NDIM(op[iop]) {
				remdims[idim] = PyArray_DIM(op[iop], i)
			} else {
				remdims[idim] = -1
			}
		}

		shape3 := str(convert_shape_to_string(ndim, remdims[:], ""))

		if op_flags[iop]&NPY_ITER_READONLY != 0 {
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"non-broadcastable operand with shape %s "+
					"[remapped to %s] doesn't match the broadcast shape %s",
				shape1, shape3, shape2)
		} else {
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"non-broadcastable output operand with shape %s "+
					"[remapped to %s] doesn't match the broadcast shape %s",
				shape1, shape3, shape2)
		}
		return false
	}
}

/*
 * At this point we (presumably) use a buffered iterator and here we want
 * to find out the best way to buffer the iterator in a fashion that we don't
 * have to figure out a lot of things on every outer iteration.
 *
 * (The long explanation of the two modes of buffered iteration, the reduce
 * mode, and the cost model that picks the best core and buffer size is at
 * this function in nditer_constr.c.)
 */
func npyiter_find_buffering_setup(iter *NpyIter, buffersize npy_intp) int {
	nop := iter.nop
	ndim := iter.ndim
	itflags := iter.itflags
	bufferdata := NIT_BUFFERDATA(iter)

	/* Per operand space; could also reuse an iterator field initialized later */
	dim_scratch_space := make([]int, 2*nop)
	/*
	 * We check two things here, first how many operand dimensions can be
	 * iterated using a single stride (all dimensions are consistent),
	 * and second, whether we found a reduce dimension for the operand.
	 * That is an outer dimension a reduce would have to take place on.
	 */
	op_single_stride_dims := dim_scratch_space[:nop]
	op_reduce_outer_dim := dim_scratch_space[nop:]

	ad := 0 // orochi: the index of C's axisdata pointer
	axisdata := NIT_INDEX_AXISDATA(iter, ad)
	op_itflags := NIT_OPITFLAGS(iter)

	/*
	 * We can only continue as long as we are within the maximum allowed size.
	 * When no buffering is needed and GROWINNER is set, we don't have to
	 * worry about this maximum.
	 *
	 * If the user passed no buffersize, default to one small enough that it
	 * should be cache friendly and big enough to amortize overheads.
	 */
	maximum_size := buffersize
	if buffersize <= 0 {
		maximum_size = NPY_BUFSIZE
	}

	/* The cost factor defined by: (1 + n_buffered) */
	cost := 1

	for iop := 0; iop < nop; iop++ {
		op_single_stride_dims[iop] = 1
		op_reduce_outer_dim[iop] = 0
		if op_itflags[iop]&NPY_OP_ITFLAG_CAST != 0 {
			cost += 1
		}
	}

	/*
	 * Once a reduce operand reaches a ==0/!=0 stride flip, this dimension
	 * becomes the outer reduce dimension.
	 */
	outer_reduce_dim := 0

	size := axisdata.shape /* the current total size */

	/* Note that there is always one axidata that we use (even with ndim =0) */
	best_dim := 0
	best_cost := cost
	/* The size of the "outer" iteration and all previous dimensions: */
	best_size := size
	best_coresize := npy_intp(1)

	for idim := 1; idim < ndim; idim++ {
		if outer_reduce_dim != 0 {
			/* Cannot currently expand beyond reduce dim! */
			break
		}
		if size >= maximum_size &&
			(cost > 1 || itflags&NPY_ITFLAG_GROWINNER == 0) {
			/* Exceeded buffer size, can only improve without buffers and growinner. */
			break
		}

		prev_strides := NAD_STRIDES(axisdata)
		prev_shape := NAD_SHAPE(axisdata)
		ad++
		axisdata = NIT_INDEX_AXISDATA(iter, ad)
		strides := NAD_STRIDES(axisdata)

		for iop := 0; iop < nop; iop++ {
			/*
			 * Check that we set things up nicely so strides coalesc.  Except
			 * for index operands, which currently disrupts coalescing.
			 * NOTE(seberg): presumably `npyiter_compute_index_strides` should
			 * not set the strides to 0, but this was safer for backporting.
			 */
			if op_single_stride_dims[iop] == idim {
				/*  Best case: the strides still collapse for this operand. */
				if prev_strides[iop]*prev_shape == strides[iop] {
					op_single_stride_dims[iop] += 1
					continue
				}

				/*
				 * Operand now requires buffering (if it was not already).
				 * NOTE: This is technically not true since we may still use
				 *       an outer reduce at this point.
				 *       So it prefers a non-reduce setup, which seems not
				 *       ideal, but OK.
				 */
				if op_itflags[iop]&NPY_OP_ITFLAG_CAST == 0 {
					cost += 1
				}
			}

			/*
			 * If this operand is a reduction operand and the stride swapped
			 * between !=0 and ==0 then this is the `outer_reduce_dim` and
			 * we will never continue further (see break at start of op loop).
			 */
			if op_itflags[iop]&NPY_OP_ITFLAG_REDUCE != 0 &&
				(strides[iop] == 0 || prev_strides[iop] == 0) {
				op_reduce_outer_dim[iop] = idim
				outer_reduce_dim = idim
			}
			/* For clarity: op_reduce_outer_dim[iop] if set always matches. */
		}

		coresize := size /* if we iterate here, this is the core */
		size *= axisdata.shape
		if size == 0 {
			break /* Avoid a zero coresize. */
		}

		bufsize := float64(size)
		if size > maximum_size &&
			(cost > 1 || itflags&NPY_ITFLAG_GROWINNER == 0) {
			/* If we need buffering, limit size in cost calculation. */
			bufsize = float64(maximum_size)
		}

		/*
		 * Compare cost (use double to avoid overflows), as explained above
		 * the cost is compared via the other buffersize.
		 */
		// orochi: float64(...) keeps Go from fusing the products into the
		// comparison's operands (C does not contract a comparison).
		if float64(float64(cost)*float64(best_size)) <= float64(float64(best_cost)*bufsize) {
			/* This dimension is better! */
			best_cost = cost
			best_coresize = coresize
			best_size = size
			best_dim = idim
		}
	}

	using_reduce := outer_reduce_dim != 0 && best_dim == outer_reduce_dim
	iterator_must_buffer := false

	/* We found the best chunking store the information */
	NIT_BUFFERDATA(iter).coresize = best_coresize
	NIT_BUFFERDATA(iter).outerdim = best_dim

	/*
	 * We found the best dimensions to iterate on and now need to fill
	 * in all the buffer information related to the iteration.
	 * This includes filling in information about reduce outer dims
	 * (we do this even if it is not a reduce for simplicity).
	 */
	axisdata = NIT_AXISDATA(iter)
	reduce_axisdata := NIT_INDEX_AXISDATA(iter, outer_reduce_dim)

	/* If we are not using a reduce axes mark it and shrink. */
	if !using_reduce {
		iter.itflags &^= NPY_ITFLAG_REDUCE
	}

	for iop := 0; iop < nop; iop++ {
		/* We need to fill in the following information */
		var is_reduce_op bool
		op_is_buffered := op_itflags[iop]&NPY_OP_ITFLAG_CAST != 0

		/* If contig was requested and this is not writeable avoid zero strides */
		avoid_zero_strides := op_itflags[iop]&NPY_OP_ITFLAG_CONTIG != 0 &&
			op_itflags[iop]&NPY_OP_ITFLAG_WRITE == 0

		/*
		 * Figure out if this is iterated as a reduce op.  Even one marked
		 * for reduction may not be iterated as one.
		 */
		if !using_reduce {
			is_reduce_op = false
		} else if op_reduce_outer_dim[iop] == best_dim {
			/* This op *must* use reduce semantics. */
			is_reduce_op = true
		} else if op_single_stride_dims[iop] == best_dim && !op_is_buffered {
			/*
			 * Optimization: This operand is not buffered and we might as well
			 * iterate it as an unbuffered reduce operand.
			 */
			is_reduce_op = true
		} else if NAD_STRIDES(reduce_axisdata)[iop] == 0 &&
			op_single_stride_dims[iop] <= best_dim &&
			!avoid_zero_strides {
			/*
			 * Optimization: If the outer (reduce) stride is 0 on the operand
			 * then we can iterate this in a reduce way: buffer the core only
			 * and repeat it in the "outer" dimension.
			 * If user requested contig, we may have to avoid 0 strides, this
			 * is incompatible with the reduce path.
			 */
			is_reduce_op = true
		} else {
			is_reduce_op = false
		}

		/*
		 * See if the operand is a single stride (if we use reduce logic)
		 * we don't need to worry about the outermost dimension.
		 * If it is not a single stride, we must buffer the operand.
		 */
		is_reduce_int := 0
		if is_reduce_op {
			is_reduce_int = 1
		}
		if op_single_stride_dims[iop]+is_reduce_int > best_dim {
			NIT_OPITFLAGS(iter)[iop] |= NPY_OP_ITFLAG_BUF_SINGLESTRIDE
		} else {
			op_is_buffered = true
		}

		var inner_stride, reduce_outer_stride npy_intp
		if op_is_buffered {
			itemsize := NIT_DTYPES(iter)[iop].Elsize
			/*
			 * A buffered operand has a stride of itemsize unless we use
			 * reduce logic.  In that case, either the inner or outer stride
			 * is 0.
			 */
			if is_reduce_op {
				if NAD_STRIDES(reduce_axisdata)[iop] == 0 {
					inner_stride = itemsize
					reduce_outer_stride = 0
				} else {
					inner_stride = 0
					reduce_outer_stride = itemsize
				}
			} else {
				if NIT_OPITFLAGS(iter)[iop]&NPY_OP_ITFLAG_BUF_SINGLESTRIDE != 0 &&
					NAD_STRIDES(axisdata)[iop] == 0 &&
					!avoid_zero_strides {
					/* This op is always 0 strides, so even the buffer is that. */
					inner_stride = 0
					reduce_outer_stride = 0
				} else {
					/* normal buffered op */
					inner_stride = itemsize
					reduce_outer_stride = itemsize * best_coresize
				}
			}
		} else {
			inner_stride = NAD_STRIDES(axisdata)[iop]
			reduce_outer_stride = NAD_STRIDES(reduce_axisdata)[iop]
		}

		if !using_reduce {
			/* invalidate for now, since we should not use it */
			reduce_outer_stride = NPY_MIN_INTP
		}

		NBF_STRIDES(bufferdata)[iop] = inner_stride
		NBF_REDUCE_OUTERSTRIDES(bufferdata)[iop] = reduce_outer_stride

		/* The actual reduce usage may have changed! */
		if is_reduce_op {
			NIT_OPITFLAGS(iter)[iop] |= NPY_OP_ITFLAG_REDUCE
		} else {
			NIT_OPITFLAGS(iter)[iop] &^= NPY_OP_ITFLAG_REDUCE
		}

		if !op_is_buffered {
			NIT_OPITFLAGS(iter)[iop] |= NPY_OP_ITFLAG_BUFNEVER
		} else {
			iterator_must_buffer = true
		}
	}

	/*
	 * If we buffer or do not have grow-inner, make sure that the size is
	 * below the maximum_size, but a multiple of the coresize.
	 */
	if iterator_must_buffer || itflags&NPY_ITFLAG_GROWINNER == 0 {
		if maximum_size < best_size {
			best_size = best_coresize * (maximum_size / best_coresize)
		}
	}
	NIT_BUFFERDATA(iter).buffersize = best_size
	/* Core starts at 0 initially, if needed it is set in goto index. */
	NIT_BUFFERDATA(iter).coreoffset = 0

	return 0
}

/*
 * Replaces the AXISDATA for the iop'th operand, broadcasting
 * the dimensions as necessary.  Assumes the replacement array is
 * exactly the same shape as the original array used when
 * npy_fill_axisdata was called.
 *
 * If op_axes is not NULL, it should point to an ndim-sized
 * array.
 */
func npyiter_replace_axisdata(iter *NpyIter, iop int, op *PyArrayObject,
	orig_op_ndim int, op_axes []int) {
	ndim := NIT_NDIM(iter)
	op_dataptr := PyArray_DATA(op)
	baseoffset := npy_intp(0)

	perm := NIT_PERM(iter)

	/*
	 * Replace just the strides which were non-zero, and compute
	 * the base data address.
	 */
	if op_axes != nil {
		for idim := 0; idim < ndim; idim++ {
			axisdata := NIT_INDEX_AXISDATA(iter, idim)
			var axis_flipped bool

			/* Apply perm to get the original axis, and check if its flipped */
			i := npyiter_undo_iter_axis_perm(idim, ndim, perm, &axis_flipped)

			i = npyiter_get_op_axis(op_axes[i], nil)
			if i >= 0 {
				shape := PyArray_DIM(op, i)
				if shape != 1 {
					stride := PyArray_STRIDE(op, i)
					if axis_flipped {
						NAD_STRIDES(axisdata)[iop] = -stride
						baseoffset += stride * (shape - 1)
					} else {
						NAD_STRIDES(axisdata)[iop] = stride
					}
				}
			}
		}
	} else {
		for idim := 0; idim < ndim; idim++ {
			axisdata := NIT_INDEX_AXISDATA(iter, idim)
			var axis_flipped bool

			i := npyiter_undo_iter_axis_perm(
				idim, orig_op_ndim, perm, &axis_flipped)

			if i >= 0 {
				shape := PyArray_DIM(op, i)
				if shape != 1 {
					stride := PyArray_STRIDE(op, i)
					if axis_flipped {
						NAD_STRIDES(axisdata)[iop] = -stride
						baseoffset += stride * (shape - 1)
					} else {
						NAD_STRIDES(axisdata)[iop] = stride
					}
				}
			}
		}
	}

	op_dataptr = op_dataptr.add(baseoffset)

	/* Now the base data pointer is calculated, set it everywhere it's needed */
	NIT_RESETDATAPTR(iter)[iop] = op_dataptr
	NIT_BASEOFFSETS(iter)[iop] = baseoffset
	NIT_DATAPTRS(iter)[iop] = op_dataptr
}

/*
 * Computes the iterator's index strides and initializes the index values
 * to zero.
 *
 * This must be called before the axes (i.e. the AXISDATA array) may
 * be reordered.
 */
func npyiter_compute_index_strides(iter *NpyIter, flags uint32) {
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)

	NIT_DATAPTRS(iter)[nop] = dataptr{}
	/*
	 * If there is only one element being iterated, we just have
	 * to touch the first set the "dataptr".
	 * This also initializes the data for the 0-d case.
	 */
	if NIT_ITERSIZE(iter) == 1 {
		return
	}

	if flags&NPY_ITER_C_INDEX != 0 {
		indexstride := npy_intp(1)
		for idim := 0; idim < ndim; idim++ {
			axisdata := NIT_INDEX_AXISDATA(iter, idim)
			shape := NAD_SHAPE(axisdata)

			if shape == 1 {
				NAD_STRIDES(axisdata)[nop] = 0
			} else {
				NAD_STRIDES(axisdata)[nop] = indexstride
			}
			indexstride *= shape
		}
	} else if flags&NPY_ITER_F_INDEX != 0 {
		indexstride := npy_intp(1)
		for idim := 0; idim < ndim; idim++ {
			axisdata := NIT_INDEX_AXISDATA(iter, ndim-1-idim)
			shape := NAD_SHAPE(axisdata)

			if shape == 1 {
				NAD_STRIDES(axisdata)[nop] = 0
			} else {
				NAD_STRIDES(axisdata)[nop] = indexstride
			}
			indexstride *= shape
		}
	}
}

/*
 * If the order is NPY_KEEPORDER, lets the iterator find the best
 * iteration order, otherwise forces it.  Indicates in the itflags that
 * whether the iteration order was forced.
 */
func npyiter_apply_forced_iteration_order(iter *NpyIter, order NPY_ORDER) {
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)

	switch order {
	case NPY_CORDER:
		iter.itflags |= NPY_ITFLAG_FORCEDORDER
	case NPY_FORTRANORDER:
		iter.itflags |= NPY_ITFLAG_FORCEDORDER
		/* Only need to actually do something if there is more than 1 dim */
		if ndim > 1 {
			npyiter_reverse_axis_ordering(iter)
		}
	case NPY_ANYORDER:
		iter.itflags |= NPY_ITFLAG_FORCEDORDER
		/* Only need to actually do something if there is more than 1 dim */
		if ndim > 1 {
			op := NIT_OPERANDS(iter)
			forder := true

			/* Check that all the array inputs are fortran order */
			for iop := 0; iop < nop; iop++ {
				if op[iop] != nil && !PyArray_CHKFLAGS(op[iop], NPY_ARRAY_F_CONTIGUOUS) {
					forder = false
					break
				}
			}

			if forder {
				npyiter_reverse_axis_ordering(iter)
			}
		}
	case NPY_KEEPORDER:
		/* Don't set the forced order flag here... */
	}
}

/*
 * This function negates any strides in the iterator
 * which are negative.  When iterating more than one
 * object, it only flips strides when they are all
 * negative or zero.
 */
func npyiter_flip_negative_strides(iter *NpyIter) {
	itflags := NIT_ITFLAGS(iter)
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)

	nstrides := NAD_NSTRIDES(itflags, nop)
	baseoffsets := NIT_BASEOFFSETS(iter)
	any_flipped := false

	for idim := 0; idim < ndim; idim++ {
		axisdata := NIT_INDEX_AXISDATA(iter, idim)
		strides := NAD_STRIDES(axisdata)
		any_negative := false

		/*
		 * Check the signs of all the operand strides.
		 */
		iop := 0
		for ; iop < nop; iop++ {
			if strides[iop] < 0 {
				any_negative = true
			} else if strides[iop] != 0 {
				break
			}
		}
		/*
		 * If at least one stride is negative and none are positive,
		 * flip all the strides for this dimension.
		 */
		if any_negative && iop == nop {
			shapem1 := NAD_SHAPE(axisdata) - 1

			for istrides := 0; istrides < nstrides; istrides++ {
				stride := strides[istrides]

				/* Adjust the base pointers to start at the end */
				baseoffsets[istrides] += shapem1 * stride
				/* Flip the stride */
				strides[istrides] = -stride
			}
			/*
			 * Make the perm entry negative so get_multi_index
			 * knows it's flipped
			 */
			NIT_PERM(iter)[idim] = -1 - NIT_PERM(iter)[idim]

			any_flipped = true
		}
	}

	/*
	 * If any strides were flipped, the base pointers were adjusted
	 * in the first AXISDATA, and need to be copied to all the rest
	 */
	if any_flipped {
		resetdataptr := NIT_RESETDATAPTR(iter)

		for istrides := 0; istrides < nstrides; istrides++ {
			resetdataptr[istrides] = resetdataptr[istrides].add(baseoffsets[istrides])
			NIT_DATAPTRS(iter)[istrides] = resetdataptr[istrides]
		}
		/*
		 * Indicate that some of the perm entries are negative,
		 * and that it's not (strictly speaking) the identity perm.
		 */
		iter.itflags = (iter.itflags | NPY_ITFLAG_NEGPERM) &^ NPY_ITFLAG_IDENTPERM
	}
}

func npyiter_reverse_axis_ordering(iter *NpyIter) {
	ndim := NIT_NDIM(iter)

	/* This loop reverses the order of the AXISDATA array */
	// orochi: swapping the structs swaps their strides slices, which is
	// C's swap of the AXISDATA words.
	for first, last := 0, ndim-1; first < last; first, last = first+1, last-1 {
		iter.axisdata[first], iter.axisdata[last] = iter.axisdata[last], iter.axisdata[first]
	}

	/* Store the perm we applied */
	perm := NIT_PERM(iter)
	for i := ndim - 1; i >= 0; i-- {
		perm[ndim-1-i] = int8(i)
	}

	iter.itflags &^= NPY_ITFLAG_IDENTPERM
}

func intp_abs(x npy_intp) npy_intp {
	if x < 0 {
		return -x
	}
	return x
}

func npyiter_find_best_axis_ordering(iter *NpyIter) {
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)

	var ax_i0, ax_i1, ax_ipos int
	var ax_j0, ax_j1 int8
	permuted := false

	perm := NIT_PERM(iter)

	/*
	 * Do a custom stable insertion sort.  Note that because
	 * the AXISDATA has been reversed from C order, this
	 * is sorting from smallest stride to biggest stride.
	 */
	for ax_i0 = 1; ax_i0 < ndim; ax_i0++ {
		/* 'ax_ipos' is where perm[ax_i0] will get inserted */
		ax_ipos = ax_i0
		ax_j0 = perm[ax_i0]

		strides0 := NAD_STRIDES(NIT_INDEX_AXISDATA(iter, int(ax_j0)))
		for ax_i1 = ax_i0 - 1; ax_i1 >= 0; ax_i1-- {
			ambig, shouldswap := true, false

			ax_j1 = perm[ax_i1]

			strides1 := NAD_STRIDES(NIT_INDEX_AXISDATA(iter, int(ax_j1)))

			for iop := 0; iop < nop; iop++ {
				if strides0[iop] != 0 && strides1[iop] != 0 {
					if intp_abs(strides1[iop]) <= intp_abs(strides0[iop]) {
						/*
						 * Set swap even if it's not ambiguous already,
						 * because in the case of conflicts between
						 * different operands, C-order wins.
						 */
						shouldswap = false
					} else {
						/* Only set swap if it's still ambiguous */
						if ambig {
							shouldswap = true
						}
					}

					/*
					 * A comparison has been done, so it's
					 * no longer ambiguous
					 */
					ambig = false
				}
			}
			/*
			 * If the comparison was unambiguous, either shift
			 * 'ax_ipos' to 'ax_i1' or stop looking for an insertion
			 * point
			 */
			if !ambig {
				if shouldswap {
					ax_ipos = ax_i1
				} else {
					break
				}
			}
		}

		/* Insert perm[ax_i0] into the right place */
		if ax_ipos != ax_i0 {
			for ax_i1 = ax_i0; ax_i1 > ax_ipos; ax_i1-- {
				perm[ax_i1] = perm[ax_i1-1]
			}
			perm[ax_ipos] = ax_j0
			permuted = true
		}
	}

	/* Apply the computed permutation to the AXISDATA array */
	if permuted {
		// orochi: C follows the cycles of the permutation, copying the
		// AXISDATA word by word, and uses the index as a done flag
		// (leaving it 0). Moving the structs does the same:
		// axisdata[idim] gets the old axisdata[perm[idim]].
		old := make([]NpyIter_AxisData, ndim)
		copy(old, iter.axisdata[:ndim])
		for idim := 0; idim < ndim; idim++ {
			iter.axisdata[idim] = old[perm[idim]]
			iter.axisdata[idim].index = 0
		}
		/* Clear the identity perm flag */
		iter.itflags &^= NPY_ITFLAG_IDENTPERM
	}
}

/*
 * Calculates a dtype that all the types can be promoted to, using the
 * ufunc rules.  If only_inputs is 1, it leaves any operands that
 * are not read from out of the calculation.
 */
func npyiter_get_common_dtype(ts *vm.ThreadState, nop int, op []*PyArrayObject,
	op_itflags []npyiter_opitflags, op_dtype []*PyArray_Descr,
	op_request_dtypes []*PyArray_Descr,
	only_inputs bool) *PyArray_Descr {
	narrs, ndtypes := 0, 0
	arrs := make([]*PyArrayObject, nop)
	dtypes := make([]*PyArray_Descr, nop)

	for iop := 0; iop < nop; iop++ {
		if op_dtype[iop] != nil &&
			(!only_inputs || op_itflags[iop]&NPY_OP_ITFLAG_READ != 0) {
			/* If no dtype was requested and the op is a scalar, pass the op */
			if (op_request_dtypes == nil ||
				op_request_dtypes[iop] == nil) &&
				PyArray_NDIM(op[iop]) == 0 {
				arrs[narrs] = op[iop]
				narrs++
			} else {
				/* Otherwise just pass in the dtype */
				dtypes[ndtypes] = op_dtype[iop]
				ndtypes++
			}
		}
	}

	if narrs == 0 {
		ret := dtypes[0]
		i := 1
		for ; i < ndtypes; i++ {
			if ret != dtypes[i] {
				break
			}
		}
		if i == ndtypes {
			if ndtypes == 1 || PyArray_ISNBO(ret.Byteorder) {
				return ret
			}
			return notTranslatedDescr(ts, "PyArray_DescrNewByteorder (npyiter_get_common_dtype)")
		}
	}
	return notTranslatedDescr(ts, "PyArray_ResultType (npyiter_get_common_dtype)")
}

/*
 * Allocates a temporary array which can be used to replace op
 * in the iteration.  Its dtype will be op_dtype.
 *
 * The result array has a memory ordering which matches the iterator,
 * which may or may not match that of op.  The parameter 'shape' may be
 * NULL, in which case it is filled in from the iterator's shape.
 *
 * This function must be called before any axes are coalesced.
 */
func npyiter_new_temp_array(ts *vm.ThreadState, iter *NpyIter, subtype *vm.TypeObject,
	flags uint32, op_itflags *npyiter_opitflags,
	op_ndim int, shape []npy_intp,
	op_dtype *PyArray_Descr, op_axes []int) *PyArrayObject {
	ndim := NIT_NDIM(iter)
	var used_op_ndim int

	perm := NIT_PERM(iter)
	var new_shape, strides [NPY_MAXDIMS]npy_intp
	stride := op_dtype.Elsize
	var i int

	/*
	 * There is an interaction with array-dtypes here, which
	 * generally works. Let's say you make an nditer with an
	 * output dtype of a 2-double array. All-scalar inputs
	 * will result in a 1-dimensional output with shape (2).
	 * Everything still works out in the nditer, because the
	 * new dimension is always added on the end, and it cares
	 * about what happens at the beginning.
	 */

	/* If it's a scalar, don't need to check the axes */
	if op_ndim == 0 {
		ret := PyArray_NewFromDescr(ts, subtype, op_dtype, 0,
			nil, nil, nullptr, 0, vm.NULL)
		if ret.IsNULL() {
			return nil
		}
		return asArray(ret)
	}

	/* Initialize the strides to invalid values */
	for i = 0; i < op_ndim; i++ {
		strides[i] = NPY_MAX_INTP
	}

	if op_axes != nil {
		used_op_ndim = 0
		for idim := 0; idim < ndim; idim++ {
			axisdata := NIT_INDEX_AXISDATA(iter, idim)
			var reduction_axis bool

			/* Apply the perm to get the original axis */
			i = npyiter_undo_iter_axis_perm(idim, ndim, perm, nil)
			i = npyiter_get_op_axis(op_axes[i], &reduction_axis)

			/*
			 * If i < 0, this is a new axis (the operand does not have it)
			 * so we can ignore it here.  The iterator setup will have
			 * ensured already that a potential reduction/broadcast is valid.
			 */
			if i >= 0 {
				used_op_ndim += 1
				strides[i] = stride
				if shape == nil {
					if reduction_axis {
						/* reduction axes always have a length of 1 */
						new_shape[i] = 1
					} else {
						new_shape[i] = NAD_SHAPE(axisdata)
					}
					stride *= new_shape[i]
					if i >= ndim {
						vm.PyErr_Format(ts, vm.PyExc_ValueError,
							"automatically allocated output array "+
								"specified with an inconsistent axis mapping; "+
								"the axis mapping cannot include dimension %d "+
								"which is too large for the iterator dimension "+
								"of %d.", i, ndim)
						return nil
					}
				} else {
					stride *= shape[i]
				}
			}
		}
	} else {
		used_op_ndim = ndim
		for idim := 0; idim < ndim; idim++ {
			axisdata := NIT_INDEX_AXISDATA(iter, idim)
			/* Apply the perm to get the original axis */
			i = npyiter_undo_iter_axis_perm(idim, op_ndim, perm, nil)

			if i >= 0 {
				strides[i] = stride
				if shape == nil {
					new_shape[i] = NAD_SHAPE(axisdata)
					stride *= new_shape[i]
				} else {
					stride *= shape[i]
				}
			}
		}
	}

	if shape == nil {
		/* If shape was NULL, use the shape we calculated */
		op_ndim = used_op_ndim
		shape = new_shape[:]
		/*
		 * If there's a gap in the array's dimensions, it's an error.
		 * For instance, if op_axes [0, 2] is specified, there will a place
		 * in the strides array where the value is not set.
		 */
		for i = 0; i < op_ndim; i++ {
			if strides[i] == NPY_MAX_INTP {
				vm.PyErr_Format(ts, vm.PyExc_ValueError,
					"automatically allocated output array "+
						"specified with an inconsistent axis mapping; "+
						"the axis mapping is missing an entry for "+
						"dimension %d.", i)
				return nil
			}
		}
	} else if used_op_ndim < op_ndim {
		/*
		 * If custom axes were specified, some dimensions may not have
		 * been used. These are additional axes which are ignored in the
		 * iterator but need to be handled here.
		 */
		var new_strides [NPY_MAXDIMS]npy_intp

		/* Fill in the missing strides in C order */
		factor := npy_intp(1)
		itemsize := op_dtype.Elsize
		for i = op_ndim - 1; i >= 0; i-- {
			if strides[i] == NPY_MAX_INTP {
				new_strides[i] = factor * itemsize
				factor *= shape[i]
			}
		}

		/*
		 * Copy the missing strides, and multiply the existing strides
		 * by the calculated factor.  This way, the missing strides
		 * are tighter together in memory, which is good for nested
		 * loops.
		 */
		for i = 0; i < op_ndim; i++ {
			if strides[i] == NPY_MAX_INTP {
				strides[i] = new_strides[i]
			} else {
				strides[i] *= factor
			}
		}
	}

	/* Allocate the temporary array */
	retv := PyArray_NewFromDescr(ts, subtype, op_dtype, op_ndim,
		shape[:op_ndim], strides[:op_ndim], nullptr, 0, vm.NULL)
	if retv.IsNULL() {
		return nil
	}
	ret := asArray(retv)

	/* Double-check that the subtype didn't mess with the dimensions */
	if subtype != &PyArray_Type {
		/*
		 * TODO: the dtype could have a subarray, which adds new dimensions
		 *       to `ret`, that should typically be fine, but will break
		 *       in this branch.
		 */
		if PyArray_NDIM(ret) != op_ndim ||
			!PyArray_CompareLists(shape, PyArray_DIMS(ret), op_ndim) {
			vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
				"Iterator automatic output has an array subtype "+
					"which changed the dimensions of the output")
			return nil
		}
	}

	return ret
}

/*
 * Replace an iterator-owned dtype when `finalize_descr` realized a different
 * descriptor for its operand.  Other constructor changes, such as expanding a
 * subarray dtype into the operand shape, must retain the requested dtype here.
 */
// orochi: no translated DType has finalize_descr yet (NPY_DT_has_finalize
// is false for bool, int64 and float64), so this does nothing.
func npyiter_sync_finalized_op_dtype(op_dtype **PyArray_Descr, op *PyArrayObject) {}

func npyiter_allocate_arrays(ts *vm.ThreadState, iter *NpyIter,
	flags uint32,
	op_dtype []*PyArray_Descr, subtype *vm.TypeObject,
	op_flags []uint32, op_itflags []npyiter_opitflags,
	op_axes [][]int) bool {
	itflags := NIT_ITFLAGS(iter)
	ndim := NIT_NDIM(iter)
	nop := NIT_NOP(iter)

	check_writemasked_reductions := false

	op := NIT_OPERANDS(iter)
	op_axes_of := func(iop int) []int {
		if op_axes != nil {
			return op_axes[iop]
		}
		return nil
	}

	if flags&NPY_ITER_COPY_IF_OVERLAP != 0 {
		/*
		 * Perform operand memory overlap checks, if requested.
		 *
		 * If any write operand has memory overlap with any read operand,
		 * eliminate all overlap by making temporary copies, by enabling
		 * NPY_OP_ITFLAG_FORCECOPY for the write operand to force WRITEBACKIFCOPY.
		 *
		 * Operands with NPY_ITER_OVERLAP_ASSUME_ELEMENTWISE enabled are not
		 * considered overlapping if the arrays are exactly the same. In this
		 * case, the iterator loops through them in the same order element by
		 * element.  (As usual, the user-provided inner loop is assumed to be
		 * able to deal with this level of simple aliasing.)
		 */
		for iop := 0; iop < nop; iop++ {
			may_share_memory := 0

			if op[iop] == nil {
				/* Iterator will always allocate */
				continue
			}

			if op_itflags[iop]&NPY_OP_ITFLAG_WRITE == 0 {
				/*
				 * Copy output operands only, not inputs.
				 * A more sophisticated heuristic could be
				 * substituted here later.
				 */
				continue
			}

			for iother := 0; iother < nop; iother++ {
				if iother == iop || op[iother] == nil {
					continue
				}

				if op_itflags[iother]&NPY_OP_ITFLAG_READ == 0 {
					/* No data dependence for arrays not read from */
					continue
				}

				if op_itflags[iother]&NPY_OP_ITFLAG_FORCECOPY != 0 {
					/* Already copied */
					continue
				}

				/*
				 * If the arrays are views to exactly the same data, no need
				 * to make copies, if the caller (eg ufunc) says it accesses
				 * data only in the iterator order.
				 *
				 * However, if there is internal overlap (e.g. a zero stride on
				 * a non-unit dimension), a copy cannot be avoided.
				 */
				if op_flags[iop]&NPY_ITER_OVERLAP_ASSUME_ELEMENTWISE != 0 &&
					op_flags[iother]&NPY_ITER_OVERLAP_ASSUME_ELEMENTWISE != 0 &&
					PyArray_BYTES(op[iop]) == PyArray_BYTES(op[iother]) &&
					PyArray_NDIM(op[iop]) == PyArray_NDIM(op[iother]) &&
					PyArray_CompareLists(PyArray_DIMS(op[iop]),
						PyArray_DIMS(op[iother]),
						PyArray_NDIM(op[iop])) &&
					PyArray_CompareLists(PyArray_STRIDES(op[iop]),
						PyArray_STRIDES(op[iother]),
						PyArray_NDIM(op[iop])) &&
					PyArray_DESCR(op[iop]) == PyArray_DESCR(op[iother]) &&
					solve_may_have_internal_overlap(op[iop], 1) == 0 {

					continue
				}

				/*
				 * Use max work = 1. If the arrays are large, it might
				 * make sense to go further.
				 */
				may_share_memory = solve_may_share_memory(op[iop],
					op[iother],
					1)

				if may_share_memory != 0 {
					op_itflags[iop] |= NPY_OP_ITFLAG_FORCECOPY
					break
				}
			}
		}
	}

	for iop := 0; iop < nop; iop++ {
		/*
		 * Check whether there are any WRITEMASKED REDUCE operands
		 * which should be validated after all the strides are filled
		 * in.
		 */
		if op_itflags[iop]&(NPY_OP_ITFLAG_WRITEMASKED|NPY_OP_ITFLAG_REDUCE) ==
			NPY_OP_ITFLAG_WRITEMASKED|NPY_OP_ITFLAG_REDUCE {
			check_writemasked_reductions = true
		}

		/* NULL means an output the iterator should allocate */
		if op[iop] == nil {
			/* Check whether the subtype was disabled */
			op_subtype := subtype
			if op_flags[iop]&NPY_ITER_NO_SUBTYPE != 0 {
				op_subtype = &PyArray_Type
			}

			/*
			 * Allocate the output array.
			 *
			 * Note that here, ndim is always correct if no op_axes was given
			 * (but the actual dimension of op can be larger). If op_axes
			 * is given, ndim is not actually used.
			 */
			out := npyiter_new_temp_array(ts, iter, op_subtype,
				flags, &op_itflags[iop],
				ndim,
				nil,
				op_dtype[iop],
				op_axes_of(iop))
			if out == nil {
				return false
			}

			op[iop] = out

			npyiter_sync_finalized_op_dtype(&op_dtype[iop], op[iop])

			/*
			 * Now we need to replace the pointers and strides with values
			 * from the new array.
			 */
			npyiter_replace_axisdata(iter, iop, op[iop], ndim,
				op_axes_of(iop))

			/* New arrays need no cast */
			op_itflags[iop] &^= NPY_OP_ITFLAG_CAST
		} else if op_itflags[iop]&(NPY_OP_ITFLAG_CAST|NPY_OP_ITFLAG_READ|NPY_OP_ITFLAG_WRITE) ==
			NPY_OP_ITFLAG_CAST|NPY_OP_ITFLAG_READ &&
			PyArray_NDIM(op[iop]) == 0 {
			/*
			 * If casting is required, the operand is read-only, and
			 * it's an array scalar, make a copy whether or not the
			 * copy flag is enabled.
			 */
			temp := asArrayOrNil(PyArray_NewFromDescr(ts,
				&PyArray_Type, op_dtype[iop],
				0, nil, nil, nullptr, 0, vm.NULL))
			if temp == nil {
				return false
			}
			if PyArray_CopyInto(ts, temp, op[iop]) != 0 {
				return false
			}
			op[iop] = temp

			npyiter_sync_finalized_op_dtype(&op_dtype[iop], op[iop])

			/*
			 * Now we need to replace the pointers and strides with values
			 * from the temporary array.
			 */
			npyiter_replace_axisdata(iter, iop, op[iop], 0, nil)

			/* New arrays need no cast */
			op_itflags[iop] &^= NPY_OP_ITFLAG_CAST
		} else if (op_itflags[iop]&NPY_OP_ITFLAG_CAST != 0 &&
			op_flags[iop]&(NPY_ITER_COPY|NPY_ITER_UPDATEIFCOPY) != 0) ||
			op_itflags[iop]&NPY_OP_ITFLAG_FORCECOPY != 0 {
			/*
			 * Make a temporary copy if,
			 * 1. If casting is required and permitted, or,
			 * 2. If force-copy is requested
			 */
			ondim := PyArray_NDIM(op[iop])

			/* Allocate the temporary array, if possible */
			temp := npyiter_new_temp_array(ts, iter, &PyArray_Type,
				flags, &op_itflags[iop],
				ondim,
				PyArray_DIMS(op[iop]),
				op_dtype[iop],
				op_axes_of(iop))
			if temp == nil {
				return false
			}

			/*
			 * If the data will be read, copy it into temp.
			 * TODO: It might be possible to do a view into
			 *       op[iop]'s mask instead here.
			 */
			if op_itflags[iop]&NPY_OP_ITFLAG_READ != 0 {
				if PyArray_CopyInto(ts, temp, op[iop]) != 0 {
					return false
				}
			}
			/* If the data will be written to, set WRITEBACKIFCOPY
			   and require a context manager */
			if op_itflags[iop]&NPY_OP_ITFLAG_WRITE != 0 {
				if PyArray_SetWritebackIfCopyBase(ts, temp, op[iop]) < 0 {
					return false
				}
				op_itflags[iop] |= NPY_OP_ITFLAG_HAS_WRITEBACK
			}

			op[iop] = temp

			npyiter_sync_finalized_op_dtype(&op_dtype[iop], op[iop])

			/*
			 * Now we need to replace the pointers and strides with values
			 * from the temporary array.
			 */
			npyiter_replace_axisdata(iter, iop, op[iop], ondim,
				op_axes_of(iop))

			/* The temporary copy needs no cast */
			op_itflags[iop] &^= NPY_OP_ITFLAG_CAST
		} else {
			/*
			 * Buffering must be enabled for casting/conversion if copy
			 * wasn't specified.
			 */
			if op_itflags[iop]&NPY_OP_ITFLAG_CAST != 0 &&
				itflags&NPY_ITFLAG_BUFFER == 0 {
				vm.PyErr_SetString(ts, vm.PyExc_TypeError,
					"Iterator operand required copying or buffering, "+
						"but neither copying nor buffering was enabled")
				return false
			}
		}

		/* Here we can finally check for contiguous iteration */
		if op_itflags[iop]&NPY_OP_ITFLAG_CONTIG != 0 {
			axisdata := NIT_AXISDATA(iter)
			stride := NAD_STRIDES(axisdata)[iop]

			if stride != op_dtype[iop].Elsize {
				/*
				 * Need to copy to buffer (cast) to ensure contiguous
				 * NOTE: This is the wrong place in case of axes reorder
				 *       (there is an xfailing test for this).
				 */
				op_itflags[iop] |= NPY_OP_ITFLAG_CAST
				if itflags&NPY_ITFLAG_BUFFER == 0 {
					vm.PyErr_SetString(ts, vm.PyExc_TypeError,
						"Iterator operand required buffering, "+
							"to be contiguous as requested, but "+
							"buffering is not enabled")
					return false
				}
			}
		}
	}

	if check_writemasked_reductions {
		for iop := 0; iop < nop; iop++ {
			/*
			 * Check whether there are any WRITEMASKED REDUCE operands
			 * which should be validated now that all the strides are filled
			 * in.
			 */
			if op_itflags[iop]&(NPY_OP_ITFLAG_WRITEMASKED|NPY_OP_ITFLAG_REDUCE) ==
				NPY_OP_ITFLAG_WRITEMASKED|NPY_OP_ITFLAG_REDUCE {
				/*
				 * If the ARRAYMASK has 'bigger' dimensions
				 * than this REDUCE WRITEMASKED operand,
				 * the result would be more than one mask
				 * value per reduction element, something which
				 * is invalid. This function provides validation
				 * for that.
				 */
				if !check_mask_for_writemasked_reduction(ts, iter, iop) {
					return false
				}
			}
		}
	}

	return true
}

// asArrayOrNil returns the array op refers to, or nil for NULL.
func asArrayOrNil(op vm.Value) *PyArrayObject {
	if op.IsNULL() {
		return nil
	}
	return asArray(op)
}

/*
 * The __array_priority__ attribute of the inputs determines
 * the subtype of any output arrays.  This function finds the
 * subtype of the input array with highest priority.
 */
// orochi: returns -1 with an error set: PyArray_GetPriority is not
// translated yet, so an input that is not an exact ndarray (whose
// priority is NPY_PRIORITY, which cannot raise the subtype priority)
// raises.
func npyiter_get_priority_subtype(ts *vm.ThreadState, nop int, op []*PyArrayObject,
	op_itflags []npyiter_opitflags,
	subtype_priority *float64,
	subtype **vm.TypeObject) int {
	for iop := 0; iop < nop; iop++ {
		if op[iop] != nil && op_itflags[iop]&NPY_OP_ITFLAG_READ != 0 {
			if !PyArray_CheckExact(arrayValue(op[iop])) {
				return notTranslated(ts, "PyArray_GetPriority (npyiter_get_priority_subtype)")
			}
			priority := NPY_PRIORITY
			if priority > *subtype_priority {
				*subtype_priority = priority
				*subtype = vm.Py_TYPE(arrayValue(op[iop]))
			}
		}
	}
	return 0
}

// NPY_PRIORITY is the default __array_priority__ (ndarraytypes.h).
const NPY_PRIORITY = 0.0

func npyiter_allocate_transfer_functions(ts *vm.ThreadState, iter *NpyIter) bool {
	itflags := NIT_ITFLAGS(iter)
	/*int ndim = NIT_NDIM(iter);*/
	iop, nop := 0, NIT_NOP(iter)

	op_itflags := NIT_OPITFLAGS(iter)
	bufferdata := NIT_BUFFERDATA(iter)
	axisdata := NIT_AXISDATA(iter)
	op := NIT_OPERANDS(iter)
	op_dtype := NIT_DTYPES(iter)
	strides := NAD_STRIDES(axisdata)
	var op_stride npy_intp
	transferinfo := NBF_TRANSFERINFO(bufferdata)

	reduce_axisdata := NIT_INDEX_AXISDATA(iter, int(bufferdata.outerdim))
	reduce_strides := NAD_STRIDES(reduce_axisdata)

	/* combined cast flags, the new cast flags for each cast: */
	cflags := PyArrayMethod_MINIMAL_FLAGS
	var nc_flags NPY_ARRAYMETHOD_FLAGS

	for iop = 0; iop < nop; iop++ {
		flags := op_itflags[iop]

		/*
		 * Reduce operands buffer the outer stride if it is nonzero; compare
		 * `npyiter_fill_buffercopy_params`.
		 * (Inner strides cannot _all_ be zero if the outer is, but some.)
		 */
		if (op_itflags[iop]&NPY_OP_ITFLAG_REDUCE) != 0 && reduce_strides[iop] != 0 {
			op_stride = reduce_strides[iop]
		} else {
			op_stride = strides[iop]
		}

		/*
		 * RemoveMultiIndex may coalesce a size-one inner axis, changing its
		 * zero stride.  Do not specialize for a stride that can change.
		 */
		if (itflags&NPY_ITFLAG_HASMULTIINDEX) != 0 &&
			NAD_SHAPE(axisdata) == 1 && op_stride == 0 {
			op_stride = NPY_MAX_INTP
		}

		/*
		 * If we have determined that a buffer may be needed,
		 * allocate the appropriate transfer functions
		 */
		if flags&NPY_OP_ITFLAG_BUFNEVER == 0 {
			aligned := 0
			if IsUintAligned(op[iop]) {
				aligned = 1
			}
			if flags&NPY_OP_ITFLAG_READ != 0 {
				move_references := 0
				if PyArray_GetDTypeTransferFunction(ts,
					aligned,
					op_stride,
					op_dtype[iop].Elsize,
					PyArray_DESCR(op[iop]),
					op_dtype[iop],
					move_references,
					&transferinfo[iop].read,
					&nc_flags) != NPY_SUCCEED {
					iop -= 1 /* This one cannot be cleaned up yet. */
					goto fail
				}
				cflags = PyArrayMethod_COMBINED_FLAGS(cflags, nc_flags)
			} else {
				transferinfo[iop].read.Func = nil
			}
			if flags&NPY_OP_ITFLAG_WRITE != 0 {
				move_references := 1

				/* If the operand is WRITEMASKED, use a masked transfer fn */
				if flags&NPY_OP_ITFLAG_WRITEMASKED != 0 {
					maskop := NIT_MASKOP(iter)
					mask_dtype := PyArray_DESCR(op[maskop])

					/*
					 * If the mask's stride is contiguous, use it, otherwise
					 * the mask may or may not be buffered, so the stride
					 * could be inconsistent.
					 */
					mask_stride := NPY_MAX_INTP
					if strides[maskop] == mask_dtype.Elsize {
						mask_stride = mask_dtype.Elsize
					}
					if PyArray_GetMaskedDTypeTransferFunction(ts,
						aligned,
						op_dtype[iop].Elsize,
						op_stride,
						mask_stride,
						op_dtype[iop],
						PyArray_DESCR(op[iop]),
						mask_dtype,
						move_references,
						&transferinfo[iop].write,
						&nc_flags) != NPY_SUCCEED {
						goto fail
					}
					cflags = PyArrayMethod_COMBINED_FLAGS(cflags, nc_flags)
				} else {
					if PyArray_GetDTypeTransferFunction(ts,
						aligned,
						op_dtype[iop].Elsize,
						op_stride,
						op_dtype[iop],
						PyArray_DESCR(op[iop]),
						move_references,
						&transferinfo[iop].write,
						&nc_flags) != NPY_SUCCEED {
						goto fail
					}
					cflags = PyArrayMethod_COMBINED_FLAGS(cflags, nc_flags)
				}
			} else {
				transferinfo[iop].write.Func = nil
			}

			/* Get the decref function, used for no-writeback and on error */
			if PyDataType_REFCHK(op_dtype[iop]) {
				/*
				 * By passing NULL to dst_type and setting move_references
				 * to 1, we get back a function that just decrements the
				 * src references.
				 */
				if PyArray_GetClearFunction(ts,
					aligned,
					op_dtype[iop].Elsize, op_dtype[iop],
					&transferinfo[iop].clear, &nc_flags) < 0 {
					goto fail
				}
				cflags = PyArrayMethod_COMBINED_FLAGS(cflags, nc_flags)
			} else {
				transferinfo[iop].clear.Func = nil
			}
		} else {
			transferinfo[iop].read.Func = nil
			transferinfo[iop].write.Func = nil
			transferinfo[iop].clear.Func = nil
		}
	}

	/* Store the combined transfer flags on the iterator */
	iter.itflags |= uint32(cflags) << NPY_ITFLAG_TRANSFERFLAGS_SHIFT

	return true

fail:
	for i := 0; i < iop+1; i++ {
		NPY_cast_info_xfree(&transferinfo[iop].read)
		NPY_cast_info_xfree(&transferinfo[iop].write)
	}
	return false
}

/*NUMPY_API
 * Allocate a new iterator for one array object.
 */
func NpyIter_New(ts *vm.ThreadState, op *PyArrayObject, flags uint32,
	order NPY_ORDER, casting NPY_CASTING,
	dtype *PyArray_Descr) *NpyIter {
	/* Split the flags into separate global and op flags */
	op_flags := flags & NPY_ITER_PER_OP_FLAGS
	flags &= NPY_ITER_GLOBAL_FLAGS

	return NpyIter_AdvancedNew(ts, 1, []*PyArrayObject{op}, flags, order, casting,
		[]uint32{op_flags}, []*PyArray_Descr{dtype},
		-1, nil, nil, 0)
}
