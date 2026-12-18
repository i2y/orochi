// Translates numpy/_core/src/multiarray/nditer_impl.h of NumPy 2.5.5: the
// private layout of the array iterator (NpyIter), its internal flags and
// its member access macros; and the NPY_ITER_* flags of
// numpy/_core/include/numpy/ndarraytypes.h.
//
// orochi: how this differs from NumPy:
//   - C allocates an iterator as one block (NIT_SIZEOF_ITERATOR) whose
//     members the NIT_* macros find by byte offsets computed from
//     (itflags, ndim, nop). Here NpyIter is a Go struct whose variable
//     parts are slices sized at construction: perm, dtypes, resetdataptr,
//     baseoffsets, operands, opitflags, the buffer data (a pointer, nil
//     unless NPY_ITFLAG_BUFFER), dataptrs, userptrs and axisdata. The
//     macros keep their names as functions (NIT_DTYPES(iter) returns the
//     slice), so the translated code reads like the C.
//   - An AXISDATA is a struct with shape, index and a strides slice of
//     nop+1 (the last is the index stride with NPY_ITFLAG_HASINDEX). C walks
//     the AXISDATA array with a pointer (NIT_ADVANCE_AXISDATA); the Go
//     code indexes the axisdata slice (NIT_INDEX_AXISDATA(iter, i)).
//     Copying an AXISDATA (C's memcpy of sizeof_axisdata) copies the values
//     of its strides, never the slice header, so that no two AXISDATA share
//     their strides (npyiter_copy_axisdata).
//   - C's char * data pointers are dataptrs (alloc.go). The extra slot
//     dataptrs[nop] (the index with NPY_ITFLAG_HASINDEX, which C stores as
//     a pointer-sized integer) is a dataptr with no buffer whose offset is
//     the index.
//   - The transfer functions of the buffers (NPY_cast_info,
//     NPY_traverse_info) are not translated yet: NpyIter_TransferInfo holds
//     their slots as nil, and an operand that needs a buffer (a cast or a
//     copy) raises in npyiter_allocate_transfer_functions.
//   - The construction timing and debug tracing macros are left out.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// The flags of NpyIter_New and NpyIter_AdvancedNew (ndarraytypes.h).
const (
	/*** Global flags that may be passed to the iterator constructors ***/

	/* Track an index representing C order */
	NPY_ITER_C_INDEX = 0x00000001
	/* Track an index representing Fortran order */
	NPY_ITER_F_INDEX = 0x00000002
	/* Track a multi-index */
	NPY_ITER_MULTI_INDEX = 0x00000004
	/* User code external to the iterator does the 1-dimensional innermost loop */
	NPY_ITER_EXTERNAL_LOOP = 0x00000008
	/* Convert all the operands to a common data type */
	NPY_ITER_COMMON_DTYPE = 0x00000010
	/* Operands may hold references, requiring API access during iteration */
	NPY_ITER_REFS_OK = 0x00000020
	/* Zero-sized operands should be permitted, iteration checks IterSize for 0 */
	NPY_ITER_ZEROSIZE_OK = 0x00000040
	/* Permits reductions (size-0 stride with dimension size > 1) */
	NPY_ITER_REDUCE_OK = 0x00000080
	/* Enables sub-range iteration */
	NPY_ITER_RANGED = 0x00000100
	/* Enables buffering */
	NPY_ITER_BUFFERED = 0x00000200
	/* When buffering is enabled, grows the inner loop if possible */
	NPY_ITER_GROWINNER = 0x00000400
	/* Delay allocation of buffers until first Reset* call */
	NPY_ITER_DELAY_BUFALLOC = 0x00000800
	/* When NPY_KEEPORDER is specified, disable reversing negative-stride axes */
	NPY_ITER_DONT_NEGATE_STRIDES = 0x00001000
	/*
	 * If output operands overlap with other operands (based on heuristics that
	 * has false positives but no false negatives), make temporary copies to
	 * eliminate overlap.
	 */
	NPY_ITER_COPY_IF_OVERLAP = 0x00002000

	/*** Per-operand flags that may be passed to the iterator constructors ***/

	/* The operand will be read from and written to */
	NPY_ITER_READWRITE = 0x00010000
	/* The operand will only be read from */
	NPY_ITER_READONLY = 0x00020000
	/* The operand will only be written to */
	NPY_ITER_WRITEONLY = 0x00040000
	/* The operand's data must be in native byte order */
	NPY_ITER_NBO = 0x00080000
	/* The operand's data must be aligned */
	NPY_ITER_ALIGNED = 0x00100000
	/* The operand's data must be contiguous (within the inner loop) */
	NPY_ITER_CONTIG = 0x00200000
	/* The operand may be copied to satisfy requirements */
	NPY_ITER_COPY = 0x00400000
	/* The operand may be copied with WRITEBACKIFCOPY to satisfy requirements */
	NPY_ITER_UPDATEIFCOPY = 0x00800000
	/* Allocate the operand if it is NULL */
	NPY_ITER_ALLOCATE = 0x01000000
	/* If an operand is allocated, don't use any subtype */
	NPY_ITER_NO_SUBTYPE = 0x02000000
	/* This is a virtual array slot, operand is NULL but temporary data is there */
	NPY_ITER_VIRTUAL = 0x04000000
	/* Require that the dimension match the iterator dimensions exactly */
	NPY_ITER_NO_BROADCAST = 0x08000000
	/* A mask is being used on this array, affects buffer -> array copy */
	NPY_ITER_WRITEMASKED = 0x10000000
	/* This array is the mask for all WRITEMASKED operands */
	NPY_ITER_ARRAYMASK = 0x20000000
	/* Assume iterator order data access for COPY_IF_OVERLAP */
	NPY_ITER_OVERLAP_ASSUME_ELEMENTWISE = 0x40000000

	NPY_ITER_GLOBAL_FLAGS  = 0x0000ffff
	NPY_ITER_PER_OP_FLAGS  = 0xffff0000
	_NPY_BITSOF_INT        = 32
	npy_iter_reduction_bit = 1 << (_NPY_BITSOF_INT - 2)
)

// NPY_ITER_REDUCTION_AXIS marks an op_axes entry as a reduction axis
// (ndarraytypes.h).
func NPY_ITER_REDUCTION_AXIS(axis int) int { return axis + npy_iter_reduction_bit }

/* Internal iterator flags */
const (
	/* The perm is the identity */
	NPY_ITFLAG_IDENTPERM = 1 << 0
	/* The perm has negative entries (indicating flipped axes) */
	NPY_ITFLAG_NEGPERM = 1 << 1
	/* The iterator is tracking an index */
	NPY_ITFLAG_HASINDEX = 1 << 2
	/* The iterator is tracking a multi-index */
	NPY_ITFLAG_HASMULTIINDEX = 1 << 3
	/* The iteration order was forced on construction */
	NPY_ITFLAG_FORCEDORDER = 1 << 4
	/* The inner loop is handled outside the iterator */
	NPY_ITFLAG_EXLOOP = 1 << 5
	/* The iterator is ranged */
	NPY_ITFLAG_RANGE = 1 << 6
	/* The iterator is buffered */
	NPY_ITFLAG_BUFFER = 1 << 7
	/* The iterator should grow the buffered inner loop when possible */
	NPY_ITFLAG_GROWINNER = 1 << 8
	/* There is just one iteration, can specialize iternext for that */
	NPY_ITFLAG_ONEITERATION = 1 << 9
	/* Delay buffer allocation until first Reset* call */
	NPY_ITFLAG_DELAYBUF = 1 << 10
	/* Iteration includes one or more operands being reduced */
	NPY_ITFLAG_REDUCE = 1 << 11
	/* Reduce iteration doesn't need to recalculate reduce loops next time */
	NPY_ITFLAG_REUSE_REDUCE_LOOPS = 1 << 12
	/*
	 * Offset of (combined) ArrayMethod flags for all transfer functions.
	 * For now, we use the top 8 bits.
	 */
	NPY_ITFLAG_TRANSFERFLAGS_SHIFT = 24
)

/* Internal iterator per-operand iterator flags */
const (
	/* The operand will be written to */
	NPY_OP_ITFLAG_WRITE = 0x0001
	/* The operand will be read from */
	NPY_OP_ITFLAG_READ = 0x0002
	/* The operand needs type conversion/byte swapping/alignment */
	NPY_OP_ITFLAG_CAST = 0x0004
	/* The operand never needs buffering (implies BUF_SINGLESTRIDE) */
	NPY_OP_ITFLAG_BUFNEVER = 0x0008
	/* Whether the buffer filling can use a single stride (minus reduce if reduce) */
	NPY_OP_ITFLAG_BUF_SINGLESTRIDE = 0x0010
	/* The operand is being reduced */
	NPY_OP_ITFLAG_REDUCE = 0x0020
	/* The operand is for temporary use, does not have a backing array */
	NPY_OP_ITFLAG_VIRTUAL = 0x0040
	/* The operand requires masking when copying buffer -> array */
	NPY_OP_ITFLAG_WRITEMASKED = 0x0080
	/*
	 * Whether the buffer is *fully* filled and thus ready for reuse.
	 * (Must check if the start pointer matches until copy-from-buffer checks)
	 */
	NPY_OP_ITFLAG_BUF_REUSABLE = 0x0100
	/* The operand must be copied (with UPDATEIFCOPY if also ITFLAG_WRITE) */
	NPY_OP_ITFLAG_FORCECOPY = 0x0200
	/* The operand has temporary data, write it back at dealloc */
	NPY_OP_ITFLAG_HAS_WRITEBACK = 0x0400
	/* Whether the user requested a contiguous operand */
	NPY_OP_ITFLAG_CONTIG = 0x0800
)

type npyiter_opitflags = int16

// NpyIter is the iterator (struct NpyIter_InternalOnly with its flexible
// data).
type NpyIter struct {
	/* Initial fixed position data */
	itflags                      uint32
	ndim                         int
	nop, maskop                  int
	itersize, iterstart, iterend npy_intp
	/* iterindex is only used if RANGED or BUFFERED is set */
	iterindex npy_intp

	/* The rest is variable (C's iter_flexdata) */
	perm         [NPY_MAXDIMS]int8
	dtypes       []*PyArray_Descr    // nop
	resetdataptr []dataptr           // nop+1
	baseoffsets  []npy_intp          // nop+1
	operands     []*PyArrayObject    // nop
	opitflags    []npyiter_opitflags // nop
	bufferdata   *NpyIter_BufferData // with NPY_ITFLAG_BUFFER only
	dataptrs     []dataptr           // nop+1
	userptrs     []dataptr           // nop+1
	axisdata     []NpyIter_AxisData  // ndim, at least 1
}

// NpyIter_TransferInfo holds the transfer functions of an operand's
// buffer. orochi: NPY_cast_info and NPY_traverse_info are not translated
// yet; a nil slot is C's NULL func.
type NpyIter_TransferInfo struct {
	read, write, clear any
}

// NpyIter_BufferData is the buffering data (NpyIter_BufferData_tag).
type NpyIter_BufferData struct {
	buffersize, size, bufiterend,
	reduce_pos, coresize, outersize, coreoffset, outerdim npy_intp
	strides             []npy_intp // NBF_STRIDES, nop
	reduce_outerstrides []npy_intp // NBF_REDUCE_OUTERSTRIDES, nop
	reduce_outerptrs    []dataptr  // NBF_REDUCE_OUTERPTRS, nop
	buffers             []dataptr  // NBF_BUFFERS, nop
	transferinfo        []NpyIter_TransferInfo
}

// NpyIter_AxisData is one axis of the iterator (NpyIter_AxisData_tag).
type NpyIter_AxisData struct {
	shape, index npy_intp
	strides      []npy_intp // nop+1
}

/* Internal-only ITERATOR DATA MEMBER ACCESS */

func NIT_ITFLAGS(iter *NpyIter) uint32                          { return iter.itflags }
func NIT_NDIM(iter *NpyIter) int                                { return iter.ndim }
func NIT_NOP(iter *NpyIter) int                                 { return iter.nop }
func NIT_MASKOP(iter *NpyIter) int                              { return iter.maskop }
func NIT_ITERSIZE(iter *NpyIter) npy_intp                       { return iter.itersize }
func NIT_ITERSTART(iter *NpyIter) npy_intp                      { return iter.iterstart }
func NIT_ITEREND(iter *NpyIter) npy_intp                        { return iter.iterend }
func NIT_ITERINDEX(iter *NpyIter) npy_intp                      { return iter.iterindex }
func NIT_PERM(iter *NpyIter) []int8                             { return iter.perm[:] }
func NIT_DTYPES(iter *NpyIter) []*PyArray_Descr                 { return iter.dtypes }
func NIT_RESETDATAPTR(iter *NpyIter) []dataptr                  { return iter.resetdataptr }
func NIT_BASEOFFSETS(iter *NpyIter) []npy_intp                  { return iter.baseoffsets }
func NIT_OPERANDS(iter *NpyIter) []*PyArrayObject               { return iter.operands }
func NIT_OPITFLAGS(iter *NpyIter) []npyiter_opitflags           { return iter.opitflags }
func NIT_BUFFERDATA(iter *NpyIter) *NpyIter_BufferData          { return iter.bufferdata }
func NIT_DATAPTRS(iter *NpyIter) []dataptr                      { return iter.dataptrs }
func NIT_USERPTRS(iter *NpyIter) []dataptr                      { return iter.userptrs }
func NIT_AXISDATA(iter *NpyIter) *NpyIter_AxisData              { return &iter.axisdata[0] }
func NIT_INDEX_AXISDATA(iter *NpyIter, i int) *NpyIter_AxisData { return &iter.axisdata[i] }

/* Internal-only BUFFERDATA MEMBER ACCESS */

func NBF_STRIDES(bufferdata *NpyIter_BufferData) []npy_intp { return bufferdata.strides }
func NBF_REDUCE_OUTERSTRIDES(bufferdata *NpyIter_BufferData) []npy_intp {
	return bufferdata.reduce_outerstrides
}
func NBF_REDUCE_OUTERPTRS(bufferdata *NpyIter_BufferData) []dataptr {
	return bufferdata.reduce_outerptrs
}
func NBF_BUFFERS(bufferdata *NpyIter_BufferData) []dataptr { return bufferdata.buffers }
func NBF_TRANSFERINFO(bufferdata *NpyIter_BufferData) []NpyIter_TransferInfo {
	return bufferdata.transferinfo
}

/* Internal-only AXISDATA MEMBER ACCESS. */

func NAD_SHAPE(axisdata *NpyIter_AxisData) npy_intp     { return axisdata.shape }
func NAD_INDEX(axisdata *NpyIter_AxisData) npy_intp     { return axisdata.index }
func NAD_STRIDES(axisdata *NpyIter_AxisData) []npy_intp { return axisdata.strides }

// NAD_NSTRIDES is the number of strides in use: nop, and one more for the
// index.
func NAD_NSTRIDES(itflags uint32, nop int) int {
	if itflags&NPY_ITFLAG_HASINDEX != 0 {
		return nop + 1
	}
	return nop
}

// npyiter_copy_axisdata is C's memcpy of one AXISDATA onto another.
func npyiter_copy_axisdata(dst, src *NpyIter_AxisData) {
	dst.shape = src.shape
	dst.index = src.index
	copy(dst.strides, src.strides)
}

// npyiter_alloc makes an iterator for (itflags, ndim, nop): C's
// PyMem_Malloc(NIT_SIZEOF_ITERATOR(itflags, ndim, nop)).
func npyiter_alloc(itflags uint32, ndim, nop int) *NpyIter {
	iter := &NpyIter{
		dtypes:       make([]*PyArray_Descr, nop),
		resetdataptr: make([]dataptr, nop+1),
		baseoffsets:  make([]npy_intp, nop+1),
		operands:     make([]*PyArrayObject, nop),
		opitflags:    make([]npyiter_opitflags, nop),
		dataptrs:     make([]dataptr, nop+1),
		userptrs:     make([]dataptr, nop+1),
	}
	nad := ndim
	if nad == 0 {
		nad = 1
	}
	iter.axisdata = make([]NpyIter_AxisData, nad)
	strides := make([]npy_intp, nad*(nop+1))
	for i := range iter.axisdata {
		iter.axisdata[i].strides = strides[i*(nop+1) : (i+1)*(nop+1) : (i+1)*(nop+1)]
	}
	if itflags&NPY_ITFLAG_BUFFER != 0 {
		iter.bufferdata = &NpyIter_BufferData{
			strides:             make([]npy_intp, nop),
			reduce_outerstrides: make([]npy_intp, nop),
			reduce_outerptrs:    make([]dataptr, nop),
			buffers:             make([]dataptr, nop),
			transferinfo:        make([]NpyIter_TransferInfo, nop),
		}
		for i := range iter.bufferdata.buffers {
			iter.bufferdata.buffers[i] = nullptr
		}
	}
	return iter
}

/* Internal helper functions shared between implementation files */

/**
 * Undo the axis permutation of the iterator. When the operand has fewer
 * dimensions then the iterator, this can return negative values for
 * inserted (broadcast) dimensions.
 * @param axis Axis for which to undo the iterator axis permutation.
 * @param ndim If `op_axes` is being used, this is the iterator dimension,
 *             otherwise this is the operand dimension.
 * @param perm The iterator axis permutation NIT_PERM(iter)
 * @param axis_flipped Will be set to true if this is a flipped axis
 *        (i.e. is iterated in reversed order) and otherwise false.
 *        Can be NULL if the information is not needed.
 * @return The unpermuted axis. Without `op_axes` this is correct, with
 *         `op_axes` this indexes into `op_axes` (unpermuted iterator axis)
 */
func npyiter_undo_iter_axis_perm(axis, ndim int, perm []int8, axis_flipped *bool) int {
	p := perm[axis]
	/* The iterator treats axis reversed, thus adjust by ndim */
	flipped := p < 0
	if axis_flipped != nil {
		*axis_flipped = flipped
	}
	if flipped {
		axis = ndim + int(p)
	} else {
		axis = ndim - int(p) - 1
	}
	return axis
}

// NpyIter_IterNextFunc advances the iterator; it returns 0 at the end or
// on an error (with an exception set).
type NpyIter_IterNextFunc func(ts *vm.ThreadState, iter *NpyIter) int
