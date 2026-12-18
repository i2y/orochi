// Translates, of numpy/_core/src/multiarray/lowlevel_strided_loops.c.src of
// NumPy 2.5.5 (lowlevel_strided_loops.go has the header's helpers), the
// strided copy functions without byte swapping (the "STRIDED
// COPYING/SWAPPING SPECIALIZED FUNCTIONS" with the prefixes
// "" and "_aligned", _strided_to_strided and _contig_to_contig),
// PyArray_GetStridedCopyFn, and the "PRIMITIVE FLAT TO/FROM NDIM
// FUNCTIONS" PyArray_TransferNDimToStrided and
// PyArray_TransferStridedToNDim.
//
// orochi: how this differs from NumPy:
//   - The template's repeat over @elsize@ (1, 2, 4, 8, 16) with its @type@
//     (npy_uint8 ... npy_uint64, and two npy_uint64 for 16) is a type
//     parameter: _aligned_strided_to_contig_size[npy_uint64] is C's
//     _aligned_strided_to_contig_size8; the 16-byte element is the
//     [2]uint64 of uint128pair, which copies as C's two npy_uint64
//     assignments.
//   - A function takes each operand's address once (dataptr.raw) and
//     reaches the elements by a byte offset, never by a pointer advanced
//     past the last element (internal/numpy/DESIGN.md, "Array memory");
//     memmove is Go's copy of byte slices, which allows overlap.
//   - The swapping functions (prefixes _swap, _aligned_swap, _swap_pair,
//     _aligned_swap_pair) and PyArray_GetStridedCopySwapFn /
//     PyArray_GetStridedCopySwapPairFn are not translated yet: only native
//     bool, int64 and float64 exist, whose same-dtype cast never swaps.
//   - NPY_USE_UNALIGNED_ACCESS is 0, as in C, so its branches are left out.
//   - PyArray_TransferNDimToStrided and PyArray_TransferStridedToNDim keep
//     C's *_inc arguments, which step through the axis data of the
//     iterator in C; the Go caller passes gathered slices with an
//     increment of 1 (npyiter_fill_buffercopy_params).

package core

import (
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

// uint128pair is the 16-byte element of the copy functions, which C copies
// as two npy_uint64.
type uint128pair [2]uint64

// strided_copy_elem is the @type@ of the template's repeat over @elsize@.
type strided_copy_elem interface {
	uint8 | uint16 | uint32 | uint64 | uint128pair
}

/************* STRIDED COPYING/SWAPPING SPECIALIZED FUNCTIONS *************/

/*
 * unrolling gains about 20-50% if the copy can be done in one mov instruction
 * if not it can decrease performance
 * tested to improve performance on intel xeon 5x/7x, core2duo, amd phenom x4
 */

// _aligned_strided_to_strided_size is _aligned_strided_to_strided_size@elsize@.
func _aligned_strided_to_strided_size[T strided_copy_elem](ts *vm.ThreadState, context *PyArrayMethod_Context,
	args []dataptr, dimensions []npy_intp, strides []npy_intp, _ NpyAuxData) int {
	N := dimensions[0]
	if N == 0 {
		return 0
	}
	src, dst := args[0].raw(), args[1].raw()
	src_stride := strides[0]
	dst_stride := strides[1]
	for i := 0; i < N; i++ {
		/* aligned copy and swap */
		*(*T)(unsafe.Add(dst, i*dst_stride)) = *(*T)(unsafe.Add(src, i*src_stride))
	}
	return 0
}

// _aligned_strided_to_contig_size is _aligned_strided_to_contig_size@elsize@.
func _aligned_strided_to_contig_size[T strided_copy_elem](ts *vm.ThreadState, context *PyArrayMethod_Context,
	args []dataptr, dimensions []npy_intp, strides []npy_intp, _ NpyAuxData) int {
	N := dimensions[0]
	if N == 0 {
		return 0
	}
	src, dst := args[0].raw(), args[1].raw()
	src_stride := strides[0]
	elsize := int(unsafe.Sizeof(*new(T)))
	for i := 0; i < N; i++ {
		*(*T)(unsafe.Add(dst, i*elsize)) = *(*T)(unsafe.Add(src, i*src_stride))
	}
	return 0
}

// _aligned_contig_to_strided_size is _aligned_contig_to_strided_size@elsize@.
func _aligned_contig_to_strided_size[T strided_copy_elem](ts *vm.ThreadState, context *PyArrayMethod_Context,
	args []dataptr, dimensions []npy_intp, strides []npy_intp, _ NpyAuxData) int {
	N := dimensions[0]
	if N == 0 {
		return 0
	}
	src, dst := args[0].raw(), args[1].raw()
	dst_stride := strides[1]
	elsize := int(unsafe.Sizeof(*new(T)))
	for i := 0; i < N; i++ {
		*(*T)(unsafe.Add(dst, i*dst_stride)) = *(*T)(unsafe.Add(src, i*elsize))
	}
	return 0
}

// _strided_to_strided_size is the unaligned _strided_to_strided_size@elsize@
// (@elsize@ > 1).
func _strided_to_strided_size[T strided_copy_elem](ts *vm.ThreadState, context *PyArrayMethod_Context,
	args []dataptr, dimensions []npy_intp, strides []npy_intp, _ NpyAuxData) int {
	N := dimensions[0]
	elsize := int(unsafe.Sizeof(*new(T)))
	src, dst := args[0], args[1]
	src_stride := strides[0]
	dst_stride := strides[1]
	for i := 0; i < N; i++ {
		/* unaligned copy and swap */
		copy(dst.add(i*dst_stride).bytes(elsize), src.add(i*src_stride).bytes(elsize))
	}
	return 0
}

// _strided_to_contig_size is the unaligned _strided_to_contig_size@elsize@.
func _strided_to_contig_size[T strided_copy_elem](ts *vm.ThreadState, context *PyArrayMethod_Context,
	args []dataptr, dimensions []npy_intp, strides []npy_intp, _ NpyAuxData) int {
	N := dimensions[0]
	elsize := int(unsafe.Sizeof(*new(T)))
	src, dst := args[0], args[1]
	src_stride := strides[0]
	for i := 0; i < N; i++ {
		copy(dst.add(i*elsize).bytes(elsize), src.add(i*src_stride).bytes(elsize))
	}
	return 0
}

// _contig_to_strided_size is the unaligned _contig_to_strided_size@elsize@.
func _contig_to_strided_size[T strided_copy_elem](ts *vm.ThreadState, context *PyArrayMethod_Context,
	args []dataptr, dimensions []npy_intp, strides []npy_intp, _ NpyAuxData) int {
	N := dimensions[0]
	elsize := int(unsafe.Sizeof(*new(T)))
	src, dst := args[0], args[1]
	dst_stride := strides[1]
	for i := 0; i < N; i++ {
		copy(dst.add(i*dst_stride).bytes(elsize), src.add(i*elsize).bytes(elsize))
	}
	return 0
}

/*
 * specialized copy and swap for source stride 0,
 * interestingly unrolling here is like above is only marginally profitable for
 * small types and detrimental for >= 8byte moves on x86
 * but it profits from vectorization enabled with -O3
 */

// _aligned_strided_to_strided_size_srcstride0 is
// _aligned_strided_to_strided_size@elsize@_srcstride0.
func _aligned_strided_to_strided_size_srcstride0[T strided_copy_elem](ts *vm.ThreadState,
	context *PyArrayMethod_Context, args []dataptr, dimensions []npy_intp, strides []npy_intp,
	_ NpyAuxData) int {
	N := dimensions[0]
	dst_stride := strides[1]
	if N == 0 {
		return 0
	}
	src, dst := args[0].raw(), args[1].raw()
	temp := *(*T)(src)
	for i := 0; i < N; i++ {
		*(*T)(unsafe.Add(dst, i*dst_stride)) = temp
	}
	return 0
}

// _aligned_strided_to_contig_size_srcstride0 is
// _aligned_strided_to_contig_size@elsize@_srcstride0. orochi: C's memset
// for @elsize@ == 1 is the same loop.
func _aligned_strided_to_contig_size_srcstride0[T strided_copy_elem](ts *vm.ThreadState,
	context *PyArrayMethod_Context, args []dataptr, dimensions []npy_intp, strides []npy_intp,
	_ NpyAuxData) int {
	N := dimensions[0]
	if N == 0 {
		return 0
	}
	elsize := int(unsafe.Sizeof(*new(T)))
	src, dst := args[0].raw(), args[1].raw()
	temp := *(*T)(src)
	for i := 0; i < N; i++ {
		*(*T)(unsafe.Add(dst, i*elsize)) = temp
	}
	return 0
}

func _strided_to_strided(ts *vm.ThreadState, context *PyArrayMethod_Context,
	args []dataptr, dimensions []npy_intp, strides []npy_intp, _ NpyAuxData) int {
	N := dimensions[0]
	src, dst := args[0], args[1]
	src_stride, dst_stride := strides[0], strides[1]
	src_itemsize := context.Descriptors[0].Elsize

	for i := 0; i < N; i++ {
		copy(dst.add(i*dst_stride).bytes(src_itemsize), src.add(i*src_stride).bytes(src_itemsize))
	}
	return 0
}

func _contig_to_contig(ts *vm.ThreadState, context *PyArrayMethod_Context,
	args []dataptr, dimensions []npy_intp, _ []npy_intp, _ NpyAuxData) int {
	N := dimensions[0]
	src, dst := args[0], args[1]
	src_itemsize := context.Descriptors[0].Elsize

	copy(dst.bytes(src_itemsize*N), src.bytes(src_itemsize*N))
	return 0
}

func PyArray_GetStridedCopyFn(aligned int, src_stride, dst_stride, itemsize npy_intp) PyArrayMethod_StridedLoop {
	/*
	 * Skip the "unaligned" versions on CPUs which support unaligned
	 * memory accesses.
	 */
	if aligned != 0 {
		/* contiguous dst */
		if itemsize != 0 && dst_stride == itemsize {
			/* constant src */
			if src_stride == 0 {
				switch itemsize {
				case 1:
					return _aligned_strided_to_contig_size_srcstride0[uint8]
				case 2:
					return _aligned_strided_to_contig_size_srcstride0[uint16]
				case 4:
					return _aligned_strided_to_contig_size_srcstride0[uint32]
				case 8:
					return _aligned_strided_to_contig_size_srcstride0[uint64]
				case 16:
					return _aligned_strided_to_contig_size_srcstride0[uint128pair]
				}
			} else if src_stride == itemsize {
				/* contiguous src */
				return _contig_to_contig
			} else {
				/* general src */
				switch itemsize {
				case 1:
					return _aligned_strided_to_contig_size[uint8]
				case 2:
					return _aligned_strided_to_contig_size[uint16]
				case 4:
					return _aligned_strided_to_contig_size[uint32]
				case 8:
					return _aligned_strided_to_contig_size[uint64]
				case 16:
					return _aligned_strided_to_contig_size[uint128pair]
				}
			}

			return _strided_to_strided
		} else {
			/* general dst */
			/* constant src */
			if src_stride == 0 {
				switch itemsize {
				case 1:
					return _aligned_strided_to_strided_size_srcstride0[uint8]
				case 2:
					return _aligned_strided_to_strided_size_srcstride0[uint16]
				case 4:
					return _aligned_strided_to_strided_size_srcstride0[uint32]
				case 8:
					return _aligned_strided_to_strided_size_srcstride0[uint64]
				case 16:
					return _aligned_strided_to_strided_size_srcstride0[uint128pair]
				}
			} else if src_stride == itemsize {
				/* contiguous src */
				switch itemsize {
				case 1:
					return _aligned_contig_to_strided_size[uint8]
				case 2:
					return _aligned_contig_to_strided_size[uint16]
				case 4:
					return _aligned_contig_to_strided_size[uint32]
				case 8:
					return _aligned_contig_to_strided_size[uint64]
				case 16:
					return _aligned_contig_to_strided_size[uint128pair]
				}

				return _strided_to_strided
			} else {
				switch itemsize {
				case 1:
					return _aligned_strided_to_strided_size[uint8]
				case 2:
					return _aligned_strided_to_strided_size[uint16]
				case 4:
					return _aligned_strided_to_strided_size[uint32]
				case 8:
					return _aligned_strided_to_strided_size[uint64]
				case 16:
					return _aligned_strided_to_strided_size[uint128pair]
				}
			}
		}
	} else {
		if itemsize != 0 {
			if dst_stride == itemsize {
				/* contiguous dst */
				if src_stride == itemsize {
					/* contiguous src, dst */
					return _contig_to_contig
				} else {
					/* general src */
					switch itemsize {
					case 1:
						return _aligned_strided_to_contig_size[uint8]
					case 2:
						return _strided_to_contig_size[uint16]
					case 4:
						return _strided_to_contig_size[uint32]
					case 8:
						return _strided_to_contig_size[uint64]
					case 16:
						return _strided_to_contig_size[uint128pair]
					}
				}

				return _strided_to_strided
			} else if src_stride == itemsize {
				/* contiguous src, general dst */
				switch itemsize {
				case 1:
					return _aligned_contig_to_strided_size[uint8]
				case 2:
					return _contig_to_strided_size[uint16]
				case 4:
					return _contig_to_strided_size[uint32]
				case 8:
					return _contig_to_strided_size[uint64]
				case 16:
					return _contig_to_strided_size[uint128pair]
				}

				return _strided_to_strided
			}
		} else {
			/* general src, dst */
			switch itemsize {
			case 1:
				return _aligned_strided_to_strided_size[uint8]
			case 2:
				return _strided_to_strided_size[uint16]
			case 4:
				return _strided_to_strided_size[uint32]
			case 8:
				return _strided_to_strided_size[uint64]
			case 16:
				return _strided_to_strided_size[uint128pair]
			}
		}
	}

	return _strided_to_strided
}

/****************** PRIMITIVE FLAT TO/FROM NDIM FUNCTIONS ******************/

/* See documentation of arguments in lowlevel_strided_loops.h */
func PyArray_TransferNDimToStrided(ts *vm.ThreadState, ndim npy_intp,
	dst dataptr, dst_stride npy_intp,
	src dataptr, src_strides []npy_intp, src_strides_inc npy_intp,
	coords []npy_intp, coords_inc npy_intp,
	shape []npy_intp, shape_inc npy_intp,
	count, src_itemsize npy_intp,
	cast_info *NPY_cast_info) npy_intp {
	var i, M, N, coord0, shape0, src_stride0, coord1, shape1, src_stride1 npy_intp

	/* Finish off dimension 0 */
	coord0 = coords[0]
	shape0 = shape[0]
	src_stride0 = src_strides[0]
	N = shape0 - coord0

	strides := []npy_intp{src_stride0, dst_stride}

	args := []dataptr{src, dst}
	if N >= count {
		return npy_intp(cast_info.Func(ts, &cast_info.Context,
			args, []npy_intp{count}, strides, cast_info.Auxdata))
	}
	res := cast_info.Func(ts, &cast_info.Context,
		args, []npy_intp{N}, strides, cast_info.Auxdata)
	if res < 0 {
		return -1
	}
	count -= N

	/* If it's 1-dimensional, there's no more to copy */
	if ndim == 1 {
		return count
	}

	/* Adjust the src and dst pointers */
	coord1 = coords[coords_inc]
	shape1 = shape[shape_inc]
	src_stride1 = src_strides[src_strides_inc]
	src = src.add(-coord0*src_stride0 + src_stride1)
	dst = dst.add(N * dst_stride)

	/* Finish off dimension 1 */
	M = (shape1 - coord1 - 1)
	N = shape0 * M
	for i = 0; i < M; i++ {
		args[0] = src
		args[1] = dst
		if shape0 >= count {
			return npy_intp(cast_info.Func(ts, &cast_info.Context,
				args, []npy_intp{count}, strides, cast_info.Auxdata))
		} else {
			res = cast_info.Func(ts, &cast_info.Context,
				args, []npy_intp{shape0}, strides, cast_info.Auxdata)
			if res < 0 {
				return -1
			}
		}
		count -= shape0
		src = src.add(src_stride1)
		dst = dst.add(shape0 * dst_stride)
	}

	/* If it's 2-dimensional, there's no more to copy */
	if ndim == 2 {
		return count
	}

	/* General-case loop for everything else */
	/* Iteration structure for dimensions 2 and up */
	var it [NPY_MAXDIMS]struct {
		coord, shape, src_stride npy_intp
	}

	/* Copy the coordinates and shape */
	c, s, st := 2*coords_inc, 2*shape_inc, 2*src_strides_inc
	for i = 0; i < ndim-2; i++ {
		it[i].coord = coords[c]
		it[i].shape = shape[s]
		it[i].src_stride = src_strides[st]
		c += coords_inc
		s += shape_inc
		st += src_strides_inc
	}

	for {
		/* Adjust the src pointer from the dimension 0 and 1 loop */
		src = src.add(-shape1 * src_stride1)

		/* Increment to the next coordinate */
		for i = 0; i < ndim-2; i++ {
			src = src.add(it[i].src_stride)
			it[i].coord++
			if it[i].coord >= it[i].shape {
				it[i].coord = 0
				src = src.add(-it[i].src_stride * it[i].shape)
			} else {
				break
			}
		}
		/* If the last dimension rolled over, we're done */
		if i == ndim-2 {
			return count
		}

		/* A loop for dimensions 0 and 1 */
		for i = 0; i < shape1; i++ {
			args[0] = src
			args[1] = dst
			if shape0 >= count {
				return npy_intp(cast_info.Func(ts, &cast_info.Context,
					args, []npy_intp{count}, strides, cast_info.Auxdata))
			} else {
				res = cast_info.Func(ts, &cast_info.Context,
					args, []npy_intp{shape0}, strides, cast_info.Auxdata)
				if res < 0 {
					return -1
				}
			}
			count -= shape0
			src = src.add(src_stride1)
			dst = dst.add(shape0 * dst_stride)
		}
	}
}

/* See documentation of arguments in lowlevel_strided_loops.h */
func PyArray_TransferStridedToNDim(ts *vm.ThreadState, ndim npy_intp,
	dst dataptr, dst_strides []npy_intp, dst_strides_inc npy_intp,
	src dataptr, src_stride npy_intp,
	coords []npy_intp, coords_inc npy_intp,
	shape []npy_intp, shape_inc npy_intp,
	count, src_itemsize npy_intp,
	cast_info *NPY_cast_info) npy_intp {
	var i, M, N, coord0, shape0, dst_stride0, coord1, shape1, dst_stride1 npy_intp

	/* Finish off dimension 0 */
	coord0 = coords[0]
	shape0 = shape[0]
	dst_stride0 = dst_strides[0]
	N = shape0 - coord0

	strides := []npy_intp{src_stride, dst_stride0}

	args := []dataptr{src, dst}
	if N >= count {
		return npy_intp(cast_info.Func(ts, &cast_info.Context,
			args, []npy_intp{count}, strides, cast_info.Auxdata))
	}
	res := cast_info.Func(ts, &cast_info.Context,
		args, []npy_intp{N}, strides, cast_info.Auxdata)
	if res < 0 {
		return -1
	}
	count -= N

	/* If it's 1-dimensional, there's no more to copy */
	if ndim == 1 {
		return count
	}

	/* Adjust the src and dst pointers */
	coord1 = coords[coords_inc]
	shape1 = shape[shape_inc]
	dst_stride1 = dst_strides[dst_strides_inc]
	dst = dst.add(-coord0*dst_stride0 + dst_stride1)
	src = src.add(N * src_stride)

	/* Finish off dimension 1 */
	M = (shape1 - coord1 - 1)
	N = shape0 * M
	for i = 0; i < M; i++ {
		args[0] = src
		args[1] = dst
		if shape0 >= count {
			return npy_intp(cast_info.Func(ts, &cast_info.Context,
				args, []npy_intp{count}, strides, cast_info.Auxdata))
		} else {
			res = cast_info.Func(ts, &cast_info.Context,
				args, []npy_intp{shape0}, strides, cast_info.Auxdata)
			if res < 0 {
				return -1
			}
		}
		count -= shape0
		dst = dst.add(dst_stride1)
		src = src.add(shape0 * src_stride)
	}

	/* If it's 2-dimensional, there's no more to copy */
	if ndim == 2 {
		return count
	}

	/* General-case loop for everything else */
	/* Iteration structure for dimensions 2 and up */
	var it [NPY_MAXDIMS]struct {
		coord, shape, dst_stride npy_intp
	}

	/* Copy the coordinates and shape */
	c, s, st := 2*coords_inc, 2*shape_inc, 2*dst_strides_inc
	for i = 0; i < ndim-2; i++ {
		it[i].coord = coords[c]
		it[i].shape = shape[s]
		it[i].dst_stride = dst_strides[st]
		c += coords_inc
		s += shape_inc
		st += dst_strides_inc
	}

	for {
		/* Adjust the dst pointer from the dimension 0 and 1 loop */
		dst = dst.add(-shape1 * dst_stride1)

		/* Increment to the next coordinate */
		for i = 0; i < ndim-2; i++ {
			dst = dst.add(it[i].dst_stride)
			it[i].coord++
			if it[i].coord >= it[i].shape {
				it[i].coord = 0
				dst = dst.add(-it[i].dst_stride * it[i].shape)
			} else {
				break
			}
		}
		/* If the last dimension rolled over, we're done */
		if i == ndim-2 {
			return count
		}

		/* A loop for dimensions 0 and 1 */
		for i = 0; i < shape1; i++ {
			args[0] = src
			args[1] = dst
			if shape0 >= count {
				return npy_intp(cast_info.Func(ts, &cast_info.Context,
					args, []npy_intp{count}, strides, cast_info.Auxdata))
			} else {
				res = cast_info.Func(ts, &cast_info.Context,
					args, []npy_intp{shape0}, strides, cast_info.Auxdata)
				if res < 0 {
					return -1
				}
			}
			count -= shape0
			dst = dst.add(dst_stride1)
			src = src.add(shape0 * src_stride)
		}
	}
}
