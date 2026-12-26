// Translates Objects/memoryobject.c of CPython 3.15.3 with
// Objects/clinic/memoryobject.c.h and the declarations of
// Include/memoryobject.h, Include/cpython/memoryobject.h and
// Include/internal/pycore_memoryobject.h: the managed buffer, memoryview
// and its iterator. buffer.go has the functions of memoryobject.c that the
// buffer protocol needs (PyBuffer_ToContiguous with the static functions
// it calls: HAVE_PTR, ADJUST_PTR, last_dim_is_contiguous, equiv_format,
// equiv_shape, equiv_structure, copy_base, copy_rec, copy_buffer,
// init_strides_from_shape, init_fortran_strides_from_shape,
// buffer_to_contiguous, init_shared_values, init_shape_strides,
// init_suboffsets); this file uses them and has the rest, in C's order.
//
// orochi: how this differs from CPython:
//   - Memory (see buffer.go): C's char *buf of a Py_buffer is a []byte that
//     starts where buf points and goes on to the end of the exporter's
//     memory. The pointers to items are unsafe.Pointer values computed
//     from the start of the view for each item (ptr + i * strides[0]), not
//     advanced after the last one as C's loops do (tolist_base, tolist_rec,
//     cmp_base, cmp_rec), so that none points past the exporter's memory,
//     which Go's unsafe rules do not allow. For the same reason init_slice
//     moves the start of a view only for a slice that has items: C moves
//     it for an empty slice too, possibly to just past the end or just
//     before the start of the memory (mv[len(mv):], mv[::-1][len(mv):]),
//     where nothing reads it.
//   - Deallocation: there is no reference-count deallocation. mbuf_dealloc
//     and memory_dealloc are called where C's Py_DECREF frees a managed
//     buffer or a view that only the calling function refers to (a view or
//     managed buffer it has just made, on an error path or once it is done
//     with it), so that the counts of exports and the release of the
//     exporter's buffer are C's. A memoryview over an exporter whose
//     release slot only adjusts counts (bytearray's, mmap.mmap's) is also
//     tracked (memoryview_exports.go): an exporter that finds exports
//     where C's reference counts would have released temporary views
//     already (a bytearray's resize, an mmap's close or resize) collects
//     the heap and then releases, at once, the export of each tracked view
//     that is unreachable, as memory_dealloc would; a Go cleanup
//     (runtime.AddCleanup) releases the same export, exactly once, when
//     the collector finds the view between two such points. A view that is
//     still reachable keeps its export, as in C. Exporters whose release
//     can run Python code keep the old finalization gap. The GC functions
//     (mbuf_traverse,
//     mbuf_clear, memory_traverse, memory_clear, memoryiter_traverse) and
//     memoryiter_dealloc disappear, and so does unpacker_free, which only
//     frees memory. The checks of the results of PyObject_GC_New,
//     PyObject_GC_NewVar and PyMem_Malloc are gone (a Go allocation does
//     not fail), so mbuf_alloc, memory_alloc, mbuf_add_incomplete_view,
//     mbuf_copy_format and unpacker_new cannot fail;
//     mbuf_add_incomplete_view returns the view and
//     _PyManagedBuffer_FromObject the managed buffer, which C's callers
//     cast to their types. C's one-word atomic export counts are a mutex
//     in the managed buffer plus the view's atomic release state, so that
//     the Go cleanups can run concurrently with Python code.
//   - Formats are C strings: cstrAt reads them as C does, so a format with
//     a NUL character ends there (cast('B\0x') is cast('B')).
//   - The native formats: the sizes are Go's unsafe.Sizeof of the Go types
//     that match C's (int8 for char, int16 for short, int32 for int, int64
//     for long long, int for Py_ssize_t, uint for size_t, float32, float64,
//     bool for _Bool, uintptr for void *), which equal C's sizeof on the
//     platforms orochi supports. Go has no type for C's long, which is 32
//     bits wide on Windows (LLP64) and as wide as a pointer elsewhere
//     (LP64): memory_SIZEOF_LONG says which, 'l' and 'L' copy a long of
//     that size, and pylong_as_ld and pylong_as_lu raise PyLong_AsLong's
//     and PyLong_AsUnsignedLong's OverflowError for a value that does not
//     fit a 32-bit long (longobject.go's functions take a long of 64 bits),
//     as structmodule.go does. C's memcpy of a native value is
//     UNPACK_SINGLE and PACK_SINGLE, generic over the Go type.
//     PyLong_FromVoidPtr and PyLong_AsVoidPtr of Objects/longobject.c are
//     inlined into unpack_single and pack_single.
//   - memoryview.hex calls _Py_strhex_with_sep of Python/pystrhex.c, which
//     pystrhex.go provides.
//   - struct_get_unpacker imports the struct module (Lib/struct.py) for the
//     comparison of views whose formats are not the same native format;
//     until the start-up installs the import system, that import raises
//     ModuleNotFoundError (No module named 'struct'), which
//     memory_richcompare passes on, as fix_struct_error_int does every
//     ImportError, so those comparisons raise it.
//   - The basic size, item size and offset of the weak reference list are
//     those of a 64-bit build (CPython's, for __basicsize__,
//     __itemsize__ and __weakrefoffset__).

package vm

import (
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

/* --- Include/memoryobject.h, Include/cpython/memoryobject.h ------------- */

// PyMemoryView_Type is memoryview.
var PyMemoryView_Type TypeObject

// PyMemoryView_Check reports whether op is a memoryview.
func PyMemoryView_Check(op Value) bool { return Py_IS_TYPE(op, &PyMemoryView_Type) }

/*
The structs are declared here so that macros can work, but they shouldn't

	be considered public. Don't access their fields directly, use the macros
	and functions instead!
*/
const (
	_Py_MANAGED_BUFFER_RELEASED    = 0x001 /* access to exporter blocked */
	_Py_MANAGED_BUFFER_FREE_FORMAT = 0x002 /* free format */
)

// _PyManagedBufferObject is a managed buffer: the snapshot of an
// exporter's buffer that the memoryviews of the exporter share.
type _PyManagedBufferObject struct {
	Object
	mu      sync.Mutex // orochi: serializes exports with Go cleanups
	flags   int        /* state flags */
	exports int        /* number of direct memoryview exports */
	master  Py_buffer  /* snapshot buffer obtained from the original exporter */

	// orochi: the scan-mode export tracking of memoryview_exports.go:
	// genSource is the exporter's counts and genSet its scan generation
	// when the first view of this managed buffer was made; a view whose
	// managed buffer's stamp is older than the exporter's current
	// generation is a released view, which is all the scan release has to
	// record. The exact collection (mmap, and every exporter in
	// development mode) tracks each view instead, because a dead view
	// must count against the exports of a managed buffer that a live view
	// still shares.
	genSource *memoryview_counters
	genSet    int64
}

/* memoryview state flags */
const (
	_Py_MEMORYVIEW_RELEASED   = 0x001 /* access to master buffer blocked */
	_Py_MEMORYVIEW_C          = 0x002 /* C-contiguous layout */
	_Py_MEMORYVIEW_FORTRAN    = 0x004 /* Fortran contiguous layout */
	_Py_MEMORYVIEW_SCALAR     = 0x008 /* scalar: ndim = 0 */
	_Py_MEMORYVIEW_PIL        = 0x010 /* PIL-style layout */
	_Py_MEMORYVIEW_RESTRICTED = 0x020 /* Disallow new references to the memoryview's buffer */
)

// PyMemoryViewObject is a memoryview.
//
// orochi: obArray is C's ob_array, whose 3 * ndim items (Py_SIZE) hold
// the shape, strides and suboffsets.
type PyMemoryViewObject struct {
	Object
	mbuf        *_PyManagedBufferObject /* managed buffer */
	hash        Py_hash_t               /* hash value for read-only views */
	flags       int                     /* state flags */
	exports     int64                   /* number of buffer re-exports; orochi: atomic, as Go cleanups change it */
	view        Py_buffer               /* private copy of the exporter's view */
	weakreflist *weakrefList
	obArray     []int /* shape, strides, suboffsets */
	// orochi: obArraySmall backs obArray for the common ndim <= 2, saving
	// the separate allocation of C's variable object part.
	obArraySmall [6]int
	// orochi: exportState is the view's tracked export of the exact
	// collection (mmap, and every exporter in development mode); nil in
	// the scan mode, whose tracking is the managed buffer's stamp, and
	// memoryview_finalized in a view that has a finalizer.
	exportState *memoryview_export_state
	// orochi: holders are the objects that keep a buffer of this view (see
	// memoryview_exports.go).
	holders memoryview_exports
}

// _PyMemoryView_CAST returns the memoryview op refers to.
func _PyMemoryView_CAST(op Value) *PyMemoryViewObject { return cast[PyMemoryViewObject](op.O) }

/* Get a pointer to the memoryview's private copy of the exporter's buffer. */

// PyMemoryView_GET_BUFFER returns the buffer of the memoryview op.
func PyMemoryView_GET_BUFFER(op Value) *Py_buffer {
	return &_PyMemoryView_CAST(op).view
}

/* Get a pointer to the exporting object (this may be NULL!). */

// PyMemoryView_GET_BASE returns the exporter of the memoryview op.
func PyMemoryView_GET_BASE(op Value) Value {
	return _PyMemoryView_CAST(op).view.Obj
}

/* --- Include/internal/pycore_memoryobject.h ---------------------------- */

// _PyManagedBuffer_Type is the type of the managed buffers.
var _PyManagedBuffer_Type TypeObject

/* --- Objects/memoryobject.c -------------------------------------------- */

/*
 * Memoryview object implementation
 * --------------------------------
 *
 *   This implementation is a complete rewrite contributed by Stefan Krah in
 *   Python 3.3.  Substantial credit goes to Antoine Pitrou (who had already
 *   fortified and rewritten the previous implementation) and Nick Coghlan
 *   (who came up with the idea of the ManagedBuffer) for analyzing the complex
 *   ownership rules.
 *
 */

/****************************************************************************/
/*                           ManagedBuffer Object                           */
/****************************************************************************/

/*
   ManagedBuffer Object:
   ---------------------

     The purpose of this object is to facilitate the handling of chained
     memoryviews that have the same underlying exporting object. PEP-3118
     allows the underlying object to change while a view is exported. This
     could lead to unexpected results when constructing a new memoryview
     from an existing memoryview.

     Rather than repeatedly redirecting buffer requests to the original base
     object, all chained memoryviews use a single buffer snapshot. This
     snapshot is generated by the constructor _PyManagedBuffer_FromObject().

   Ownership rules:
   ----------------

     The master buffer inside a managed buffer is filled in by the original
     base object. shape, strides, suboffsets and format are read-only for
     all consumers.

     A memoryview's buffer is a private copy of the exporter's buffer. shape,
     strides and suboffsets belong to the memoryview and are thus writable.

     If a memoryview itself exports several buffers via memory_getbuf(), all
     buffer copies share shape, strides and suboffsets. In this case, the
     arrays are NOT writable.

   Reference count assumptions:
   ----------------------------

     The 'obj' member of a Py_buffer must either be NULL or refer to the
     exporting base object. In the Python codebase, all getbufferprocs
     return a new reference to view.obj (example: bytes_buffer_getbuffer()).

     PyBuffer_Release() decrements view.obj (if non-NULL), so the
     releasebufferprocs must NOT decrement view.obj.
*/

func mbuf_alloc() *_PyManagedBufferObject {
	var mbuf *_PyManagedBufferObject

	mbuf = &_PyManagedBufferObject{Object: Object{ObType: &_PyManagedBuffer_Type}}
	mbuf.flags = 0
	mbuf.exports = 0
	mbuf.master.Obj = NULL

	return mbuf
}

// _PyManagedBuffer_FromObject returns a new managed buffer over the buffer
// of base, or nil with an exception set.
func _PyManagedBuffer_FromObject(ts *ThreadState, base Value, flags int) *_PyManagedBufferObject {
	var mbuf *_PyManagedBufferObject

	mbuf = mbuf_alloc()

	if PyObject_GetBuffer(ts, base, &mbuf.master, flags) < 0 {
		mbuf.master.Obj = NULL
		return nil
	}
	memoryview_keep_buffer(&mbuf.master)

	return mbuf
}

func mbuf_release(ts *ThreadState, self *_PyManagedBufferObject) {
	var master Py_buffer
	if mbuf_take_master(self, &master) {
		/* PyBuffer_Release() decrements master->obj. */
		PyBuffer_Release(ts, &master)
	}
}

// mbuf_take_master marks self as released and reports whether its caller then
// has to release its buffer, which it stores in master.
func mbuf_take_master(self *_PyManagedBufferObject, master *Py_buffer) bool {
	self.mu.Lock()
	if self.flags&_Py_MANAGED_BUFFER_RELEASED != 0 {
		self.mu.Unlock()
		return false
	}
	self.flags |= _Py_MANAGED_BUFFER_RELEASED
	counters := self.genSource
	counted := counters != nil && self.genSet == counters.gen
	*master = self.master
	// The export is released through the local copy below, never through
	// self.master itself, so that a scan release in between cannot make
	// this path release it twice: in the scan mode a stamp that is no
	// longer the exporter's generation means the scan release has given
	// the export back already, and nothing here may release it again.
	scanReleased := counters != nil && !counted
	self.master.Obj = NULL
	// The slices can point into the memoryview that __buffer__ returned,
	// and would keep it reachable (memoryview_release_dropped).
	self.master.Shape, self.master.Strides, self.master.Suboffsets = nil, nil, nil
	self.mu.Unlock()

	if scanReleased {
		return false
	}
	if counted {
		counters.mvExports--
	}
	return true
}

// mbuf_dealloc is the deallocation of a managed buffer. orochi: there is
// no deallocation; it runs where C's Py_DECREF frees a managed buffer that
// only the calling function refers to (see the top of the file). The
// format that mbuf_copy_format copied is Go's collector's to free.
func mbuf_dealloc(ts *ThreadState, self *_PyManagedBufferObject) {
	mbuf_release(ts, self)
}

/****************************************************************************/
/*                             MemoryView Object                            */
/****************************************************************************/

/* In the process of breaking reference cycles mbuf_release() can be
   called before memory_release(). */

// BASE_INACCESSIBLE reports whether the buffer of mv is released.
func BASE_INACCESSIBLE(mv *PyMemoryViewObject) bool {
	if mv.flags&_Py_MEMORYVIEW_RELEASED != 0 ||
		mv.mbuf.flags&_Py_MANAGED_BUFFER_RELEASED != 0 {
		return true
	}
	// orochi: in the scan mode the scan release invalidates the managed
	// buffer without touching it, by moving the exporter's scan generation
	// past the buffer's stamp (memoryview_exports.go).
	counters := mv.mbuf.genSource
	return counters != nil && mv.mbuf.genSet != counters.gen
}

// CHECK_RELEASED raises ValueError and reports true when the buffer of mv
// is released. orochi: C's macro returns NULL from its caller, which does
// so here: if CHECK_RELEASED(ts, mv) { return NULL }.
func CHECK_RELEASED(ts *ThreadState, mv *PyMemoryViewObject) bool {
	if !BASE_INACCESSIBLE(mv) {
		return false
	}
	// orochi: a view whose export the scan of memoryview_settle_exports
	// released is still reachable, so the reader has the object in hand
	// and needs to know why it is released: name the resized exporter,
	// say what CPython does at that resize, and point at -X dev.
	// The stamp decides: a view the scan release invalidated carries the
	// generation from before it. A view that release() has released has the
	// flag, and says so whatever the exporter did afterwards.
	if mv.flags&_Py_MEMORYVIEW_RELEASED == 0 && mv.mbuf.flags&_Py_MANAGED_BUFFER_RELEASED == 0 &&
		mv.mbuf.genSource != nil &&
		mv.mbuf.genSet != mv.mbuf.genSource.gen && mv.mbuf.genSource.resizeType != nil {
		PyErr_SetString(ts, PyExc_ValueError,
			"operation forbidden on released memoryview object "+
				"(orochi: the "+*mv.mbuf.genSource.resizeType+
				" was resized while this memoryview was held outside the running code; "+
				"CPython raises BufferError at that resize, so the resize is the line to change; "+
				"run with -X dev for CPython's behavior)")
		return true
	}
	PyErr_SetString(ts, PyExc_ValueError,
		"operation forbidden on released memoryview object")
	return true
}

// CHECK_RELEASED_INT is CHECK_RELEASED for the callers that return -1.
func CHECK_RELEASED_INT(ts *ThreadState, mv *PyMemoryViewObject) bool {
	return CHECK_RELEASED(ts, mv)
}

// CHECK_RESTRICTED raises ValueError and reports true when mv is
// restricted (its caller returns NULL).
func CHECK_RESTRICTED(ts *ThreadState, mv *PyMemoryViewObject) bool {
	if mv.flags&_Py_MEMORYVIEW_RESTRICTED != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"cannot create new view on restricted memoryview")
		return true
	}
	return false
}

// CHECK_RESTRICTED_INT is CHECK_RESTRICTED for the callers that return -1.
func CHECK_RESTRICTED_INT(ts *ThreadState, mv *PyMemoryViewObject) bool {
	return CHECK_RESTRICTED(ts, mv)
}

/* See gh-92888. These macros signal that we need to check the memoryview
   again due to possible read after frees. */

// CHECK_RELEASED_AGAIN is CHECK_RELEASED.
func CHECK_RELEASED_AGAIN(ts *ThreadState, mv *PyMemoryViewObject) bool {
	return CHECK_RELEASED(ts, mv)
}

// CHECK_RELEASED_INT_AGAIN is CHECK_RELEASED_INT.
func CHECK_RELEASED_INT_AGAIN(ts *ThreadState, mv *PyMemoryViewObject) bool {
	return CHECK_RELEASED_INT(ts, mv)
}

// CHECK_LIST_OR_TUPLE raises TypeError and reports true when v is neither
// a list nor a tuple (its caller returns NULL). orochi: name is the
// macro's stringified argument (#v).
func CHECK_LIST_OR_TUPLE(ts *ThreadState, v Value, name string) bool {
	if !PyList_Check(v) && !PyTuple_Check(v) {
		PyErr_SetString(ts, PyExc_TypeError,
			name+" must be a list or a tuple")
		return true
	}
	return false
}

// VIEW_ADDR returns the buffer of mv.
func VIEW_ADDR(mv *PyMemoryViewObject) *Py_buffer { return &mv.view }

/* HAVE_PTR (check for the presence of suboffsets in the first dimension)
   and ADJUST_PTR (adjust ptr if suboffsets are present) are in buffer.go. */

/* Memoryview buffer properties */

// MV_C_CONTIGUOUS reports whether the flags of a memoryview say it is
// C-contiguous.
func MV_C_CONTIGUOUS(flags int) bool {
	return flags&(_Py_MEMORYVIEW_SCALAR|_Py_MEMORYVIEW_C) != 0
}

// MV_F_CONTIGUOUS reports whether the flags of a memoryview say it is
// Fortran contiguous.
func MV_F_CONTIGUOUS(flags int) bool {
	return flags&(_Py_MEMORYVIEW_SCALAR|_Py_MEMORYVIEW_FORTRAN) != 0
}

// MV_ANY_CONTIGUOUS reports whether the flags of a memoryview say it is
// contiguous.
func MV_ANY_CONTIGUOUS(flags int) bool {
	return flags&(_Py_MEMORYVIEW_SCALAR|_Py_MEMORYVIEW_C|_Py_MEMORYVIEW_FORTRAN) != 0
}

/* Fast contiguity test. Caller must ensure suboffsets==NULL and ndim==1. */

// MV_CONTIGUOUS_NDIM1 reports whether the one-dimensional view is
// contiguous.
func MV_CONTIGUOUS_NDIM1(view *Py_buffer) bool {
	return view.Shape[0] == 1 || view.Strides[0] == view.Itemsize
}

/* getbuffer() requests */

func REQ_INDIRECT(flags int) bool       { return flags&PyBUF_INDIRECT == PyBUF_INDIRECT }
func REQ_C_CONTIGUOUS(flags int) bool   { return flags&PyBUF_C_CONTIGUOUS == PyBUF_C_CONTIGUOUS }
func REQ_F_CONTIGUOUS(flags int) bool   { return flags&PyBUF_F_CONTIGUOUS == PyBUF_F_CONTIGUOUS }
func REQ_ANY_CONTIGUOUS(flags int) bool { return flags&PyBUF_ANY_CONTIGUOUS == PyBUF_ANY_CONTIGUOUS }
func REQ_STRIDES(flags int) bool        { return flags&PyBUF_STRIDES == PyBUF_STRIDES }
func REQ_SHAPE(flags int) bool          { return flags&PyBUF_ND == PyBUF_ND }
func REQ_WRITABLE(flags int) bool       { return flags&PyBUF_WRITABLE != 0 }
func REQ_FORMAT(flags int) bool         { return flags&PyBUF_FORMAT != 0 }

/**************************************************************************/
/*                       Copy memoryview buffers                          */
/**************************************************************************/

/* The functions in this section take a source and a destination buffer
   with the same logical structure: format, itemsize, ndim and shape
   are identical, with ndim > 0.

   NOTE: All buffers are assumed to have PyBUF_FULL information, which
   is the case for memoryviews! */

/* HAVE_SUBOFFSETS_IN_LAST_DIM, last_dim_is_contiguous, equiv_format,
   equiv_shape, equiv_structure, copy_base and copy_rec are in buffer.go. */

/* Faster copying of one-dimensional arrays. */
func copy_single(ts *ThreadState, self *PyMemoryViewObject, dest, src *Py_buffer) int {
	if CHECK_RELEASED_INT_AGAIN(ts, self) {
		return -1
	}
	var mem []byte

	if !equiv_structure(ts, dest, src) {
		return -1
	}

	if !last_dim_is_contiguous(dest, src) {
		mem = make([]byte, dest.Shape[0]*dest.Itemsize)
	}

	copy_base(dest.Shape, dest.Itemsize,
		bufStart(dest), dest.Strides, dest.Suboffsets,
		bufStart(src), src.Strides, src.Suboffsets,
		mem)

	return 0
}

/* copy_buffer, init_strides_from_shape, init_fortran_strides_from_shape
   and buffer_to_contiguous are in buffer.go. */

/****************************************************************************/
/*                               Constructors                               */
/****************************************************************************/

/* init_shared_values, init_shape_strides and init_suboffsets are in
   buffer.go. */

/* len = product(shape) * itemsize */
func init_len(view *Py_buffer) {
	var i, len int

	len = 1
	for i = 0; i < view.Ndim; i++ {
		len *= view.Shape[i]
	}
	len *= view.Itemsize

	view.Len = len
}

/* Initialize memoryview buffer properties. */
func init_flags(mv *PyMemoryViewObject) {
	view := &mv.view
	flags := 0

	switch view.Ndim {
	case 0:
		flags |= (_Py_MEMORYVIEW_SCALAR | _Py_MEMORYVIEW_C |
			_Py_MEMORYVIEW_FORTRAN)
	case 1:
		if MV_CONTIGUOUS_NDIM1(view) {
			flags |= (_Py_MEMORYVIEW_C | _Py_MEMORYVIEW_FORTRAN)
		}
	default:
		if PyBuffer_IsContiguous(view, 'C') {
			flags |= _Py_MEMORYVIEW_C
		}
		if PyBuffer_IsContiguous(view, 'F') {
			flags |= _Py_MEMORYVIEW_FORTRAN
		}
	}

	if view.Suboffsets != nil {
		flags |= _Py_MEMORYVIEW_PIL
		flags &^= (_Py_MEMORYVIEW_C | _Py_MEMORYVIEW_FORTRAN)
	}

	mv.flags = flags
}

/*
Allocate a new memoryview and perform basic initialization. New memoryviews

	are exclusively created through the mbuf_add functions.
*/
func memory_alloc(ndim int) *PyMemoryViewObject {
	var mv *PyMemoryViewObject

	// PyObject_GC_NewVar(PyMemoryViewObject, &PyMemoryView_Type, 3*ndim)
	mv = &PyMemoryViewObject{Object: Object{ObType: &PyMemoryView_Type}}
	if 3*ndim <= len(mv.obArraySmall) {
		mv.obArray = mv.obArraySmall[:3*ndim]
	} else {
		mv.obArray = make([]int, 3*ndim)
	}

	mv.mbuf = nil
	mv.hash = -1
	mv.flags = 0
	mv.exports = 0
	mv.view.Ndim = ndim
	mv.view.Shape = mv.obArray[:ndim:ndim]
	mv.view.Strides = mv.obArray[ndim : 2*ndim : 2*ndim]
	mv.view.Suboffsets = mv.obArray[2*ndim:]
	mv.weakreflist = nil

	return mv
}

/*
Return a new memoryview that is registered with mbuf. If src is NULL,
use mbuf->master as the underlying buffer. Otherwise, use src.

The new memoryview has full buffer information: shape and strides
are always present, suboffsets as needed. Arrays are copied to
the memoryview's ob_array field.
*/
func mbuf_add_view(ts *ThreadState, mbuf *_PyManagedBufferObject, src *Py_buffer) Value {
	var mv *PyMemoryViewObject
	var dest *Py_buffer

	if src == nil {
		src = &mbuf.master
	}

	if src.Ndim > PyBUF_MAX_NDIM {
		PyErr_SetString(ts, PyExc_ValueError,
			"memoryview: number of dimensions must not exceed "+
				"64") // Py_STRINGIFY(PyBUF_MAX_NDIM)
		return NULL
	}

	mv = memory_alloc(src.Ndim)

	dest = &mv.view
	init_shared_values(dest, src)
	init_shape_strides(dest, src)
	init_suboffsets(dest, src)
	init_flags(mv)

	mv.mbuf = mbuf
	mbuf.mu.Lock()
	mbuf.exports++
	mbuf.mu.Unlock()

	// orochi: see memoryview_exports.go.
	memoryview_track(ts, mv, mbuf)

	return valueOf(mv)
}

/*
Register an incomplete view: shape, strides, suboffsets and flags still

	need to be initialized. Use 'ndim' instead of src->ndim to determine the
	size of the memoryview's ob_array.

	Assumption: ndim <= PyBUF_MAX_NDIM.
*/
func mbuf_add_incomplete_view(ts *ThreadState, mbuf *_PyManagedBufferObject, src *Py_buffer,
	ndim int) *PyMemoryViewObject {
	var mv *PyMemoryViewObject
	var dest *Py_buffer

	if src == nil {
		src = &mbuf.master
	}

	mv = memory_alloc(ndim)

	dest = &mv.view
	init_shared_values(dest, src)

	mv.mbuf = mbuf
	mbuf.mu.Lock()
	mbuf.exports++
	mbuf.mu.Unlock()

	// orochi: see memoryview_exports.go.
	memoryview_track(ts, mv, mbuf)

	return mv
}

/* Expose a raw memory area as a view of contiguous bytes. flags can be
   PyBUF_READ or PyBUF_WRITE. view->format is set to "B" (unsigned bytes).
   The memoryview has complete buffer information. */

// PyMemoryView_FromMemory returns a memoryview of mem. orochi: mem is the
// memory, so C's size is len(mem).
func PyMemoryView_FromMemory(ts *ThreadState, mem []byte, flags int) Value {
	var mbuf *_PyManagedBufferObject
	var mv Value
	var readonly int

	mbuf = mbuf_alloc()

	readonly = 1
	if flags == PyBUF_WRITE {
		readonly = 0
	}
	_ = PyBuffer_FillInfo(ts, &mbuf.master, NULL, mem, readonly,
		PyBUF_FULL_RO)

	mv = mbuf_add_view(ts, mbuf, nil)

	return mv
}

/* Create a memoryview from a given Py_buffer. For simple byte views,
   PyMemoryView_FromMemory() should be used instead.
   This function is the only entry point that can create a master buffer
   without full information. Because of this fact init_shape_strides()
   must be able to reconstruct missing values.  */

// PyMemoryView_FromBuffer returns a memoryview of the buffer info.
// orochi: a nil info.Buf is C's NULL buf only for a buffer of info.Len
// bytes that are not 0: the memory of an empty buffer may be a nil slice
// (that of an empty bytes object is), where C's buf points somewhere valid.
func PyMemoryView_FromBuffer(ts *ThreadState, info *Py_buffer) Value {
	var mbuf *_PyManagedBufferObject
	var mv Value

	if info.Buf == nil && info.Len != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"PyMemoryView_FromBuffer(): info->buf must not be NULL")
		return NULL
	}

	mbuf = mbuf_alloc()

	/* info->obj is either NULL or a borrowed reference. This reference
	   should not be decremented in PyBuffer_Release(). */
	mbuf.master = *info
	mbuf.master.Obj = NULL

	mv = mbuf_add_view(ts, mbuf, nil)

	return mv
}

// memoryview_lend returns a memoryview of mem for a method of the program that
// uses it during the call, such as readinto() and write() of a raw stream. owner
// is the buffer that mem is a part of, or nil for memory that Go made. The
// caller ends the loan with memoryview_lend_end.
//
// orochi: C makes the view with PyMemoryView_FromBuffer, which holds nothing.
// This view has an export of the object that owns the memory, like any other, so
// the memory stays for as long as the method keeps something that uses it.
func memoryview_lend(ts *ThreadState, owner *Py_buffer, mem []byte, readonly int) Value {
	var src Py_buffer
	_ = PyBuffer_FillInfo(ts, &src, NULL, mem, readonly, PyBUF_FULL_RO)
	var mbuf *_PyManagedBufferObject
	if owner != nil {
		obj := owner.Obj
		if !obj.IsNULL() && Py_TYPE(obj) == &_PyBufferWrapper_Type {
			// The memoryview that __buffer__ of a class returned.
			obj = PyBufferWrapper_CAST(obj).mv
		}
		switch {
		case obj.IsNULL():
		case PyMemoryView_Check(obj):
			mbuf = _PyMemoryView_CAST(obj).mbuf
		default:
			if mbuf = _PyManagedBuffer_FromObject(ts, obj, PyBUF_FULL_RO); mbuf == nil {
				return NULL
			}
		}
	}
	if mbuf == nil {
		mbuf = mbuf_alloc()
		mbuf.master = src
	}
	return mbuf_add_view(ts, mbuf, &src)
}

// memoryview_lend_end releases the view v of memoryview_lend after the call. It
// reports false when the method has made something else of the view that can
// still use the memory: another memoryview, or an object that has its buffer.
// These keep their export, and v is released only when no object has its buffer.
func memoryview_lend_end(ts *ThreadState, v Value) bool {
	mv := _PyMemoryView_CAST(v)
	mbuf := mv.mbuf
	if mv.flags&_Py_MEMORYVIEW_RELEASED == 0 {
		if get_exports(mv) > 0 {
			return false
		}
		_memory_release(ts, mv)
	}
	mbuf.mu.Lock()
	defer mbuf.mu.Unlock()
	return mbuf.exports == 0
}

/*
Create a memoryview from an object that implements the buffer protocol,

	using the given flags.
	If the object is a memoryview, the new memoryview must be registered
	with the same managed buffer. Otherwise, a new managed buffer is created.
*/
func PyMemoryView_FromObjectAndFlags(ts *ThreadState, v Value, flags int) Value {
	var mbuf *_PyManagedBufferObject

	if PyMemoryView_Check(v) {
		mv := _PyMemoryView_CAST(v)
		if CHECK_RELEASED(ts, mv) {
			return NULL
		}
		if CHECK_RESTRICTED(ts, mv) {
			return NULL
		}
		return mbuf_add_view(ts, mv.mbuf, &mv.view)
	} else if PyObject_CheckBuffer(v) {
		var ret Value
		mbuf = _PyManagedBuffer_FromObject(ts, v, flags)
		if mbuf == nil {
			return NULL
		}
		ret = mbuf_add_view(ts, mbuf, nil)
		if ret.IsNULL() {
			// Py_DECREF(mbuf) frees it (orochi: see the top of the file).
			mbuf_dealloc(ts, mbuf)
		}
		return ret
	}

	PyErr_Format(ts, PyExc_TypeError,
		"memoryview: a bytes-like object is required, not '%.200s'",
		Py_TYPE(v).TpName)
	return NULL
}

/* Create a memoryview from an object that implements the buffer protocol,
   using the given flags.
   If the object is a memoryview, the new memoryview must be registered
   with the same managed buffer. Otherwise, a new managed buffer is created. */

// _PyMemoryView_FromBufferProc returns a memoryview of the buffer that
// bufferproc gets from v (the __buffer__ method of a type with the buffer
// protocol: typeobject.c's wrap_buffer).
func _PyMemoryView_FromBufferProc(ts *ThreadState, v Value, flags int, bufferproc getbufferproc) Value {
	mbuf := mbuf_alloc()

	res := bufferproc(ts, v, &mbuf.master, flags)
	if res < 0 {
		mbuf.master.Obj = NULL
		return NULL
	}

	ret := mbuf_add_view(ts, mbuf, nil)
	if ret.IsNULL() {
		// Py_DECREF(mbuf) frees it (orochi: see the top of the file).
		mbuf_dealloc(ts, mbuf)
	}
	return ret
}

/* Create a memoryview from an object that implements the buffer protocol.
   If the object is a memoryview, the new memoryview must be registered
   with the same managed buffer. Otherwise, a new managed buffer is created. */

// PyMemoryView_FromObject returns memoryview(v).
func PyMemoryView_FromObject(ts *ThreadState, v Value) Value {
	return PyMemoryView_FromObjectAndFlags(ts, v, PyBUF_FULL_RO)
}

/* Copy the format string from a base object that might vanish. */

// orochi: a Go string is immutable and Go's collector keeps it, so the
// copy is an assignment, which cannot fail; the function returns nothing
// (C's int is 0 but for PyMem_Malloc's failure). A NULL fmt is "".
func mbuf_copy_format(mbuf *_PyManagedBufferObject, fmt string) {
	if fmt != "" {
		mbuf.master.Format = fmt
		mbuf.flags |= _Py_MANAGED_BUFFER_FREE_FORMAT
	}
}

/*
Return a memoryview that is based on a contiguous copy of src.
Assumptions: src has PyBUF_FULL_RO information, src->ndim > 0.

Ownership rules:
 1. As usual, the returned memoryview has a private copy
    of src->shape, src->strides and src->suboffsets.
 2. src->format is copied to the master buffer and released
    in mbuf_dealloc(). The releasebufferproc of the bytes
    object is NULL, so it does not matter that mbuf_release()
    passes the altered format pointer to PyBuffer_Release().
*/
func memory_from_contiguous_copy(ts *ThreadState, src *Py_buffer, order byte) Value {
	var mbuf *_PyManagedBufferObject
	var mv *PyMemoryViewObject
	var bytes Value
	var dest *Py_buffer
	var i int

	bytes = PyBytes_FromStringAndSizeNULL(ts, src.Len)
	if bytes.IsNULL() {
		return NULL
	}

	mbuf = _PyManagedBuffer_FromObject(ts, bytes, PyBUF_FULL_RO)
	if mbuf == nil {
		return NULL
	}

	mbuf_copy_format(mbuf, src.Format)

	mv = mbuf_add_incomplete_view(ts, mbuf, nil, src.Ndim)

	dest = &mv.view

	/* shared values are initialized correctly except for itemsize */
	dest.Itemsize = src.Itemsize

	/* shape and strides */
	for i = 0; i < src.Ndim; i++ {
		dest.Shape[i] = src.Shape[i]
	}
	if order == 'C' || order == 'A' {
		init_strides_from_shape(dest)
	} else {
		init_fortran_strides_from_shape(dest)
	}
	/* suboffsets */
	dest.Suboffsets = nil

	/* flags */
	init_flags(mv)

	if copy_buffer(ts, dest, src) < 0 {
		// Py_DECREF(mv) frees it (orochi: see the top of the file).
		memory_dealloc(ts, valueOf(mv))
		return NULL
	}

	return valueOf(mv)
}

/*
   Return a new memoryview object based on a contiguous exporter with
   buffertype={PyBUF_READ, PyBUF_WRITE} and order={'C', 'F'ortran, or 'A'ny}.
   The logical structure of the input and output buffers is the same
   (i.e. tolist(input) == tolist(output)), but the physical layout in
   memory can be explicitly chosen.

   As usual, if buffertype=PyBUF_WRITE, the exporter's buffer must be writable,
   otherwise it may be writable or read-only.

   If the exporter is already contiguous with the desired target order,
   the memoryview will be directly based on the exporter.

   Otherwise, if the buffertype is PyBUF_READ, the memoryview will be
   based on a new bytes object. If order={'C', 'A'ny}, use 'C' order,
   'F'ortran order otherwise.
*/

// PyMemoryView_GetContiguous returns a contiguous memoryview of obj.
func PyMemoryView_GetContiguous(ts *ThreadState, obj Value, buffertype int, order byte) Value {
	var mv *PyMemoryViewObject
	var ret Value
	var view *Py_buffer

	v := PyMemoryView_FromObject(ts, obj)
	if v.IsNULL() {
		return NULL
	}
	mv = _PyMemoryView_CAST(v)

	view = &mv.view
	if buffertype == PyBUF_WRITE && view.Readonly != 0 {
		PyErr_SetString(ts, PyExc_BufferError,
			"underlying buffer is not writable")
		// Py_DECREF(mv) frees it (orochi: see the top of the file).
		memory_dealloc(ts, v)
		return NULL
	}

	if PyBuffer_IsContiguous(view, order) {
		return v
	}

	if buffertype == PyBUF_WRITE {
		PyErr_SetString(ts, PyExc_BufferError,
			"writable contiguous buffer requested "+
				"for a non-contiguous object.")
		// Py_DECREF(mv) frees it (orochi: see the top of the file).
		memory_dealloc(ts, v)
		return NULL
	}

	ret = memory_from_contiguous_copy(ts, view, order)
	// Py_DECREF(mv) frees it (orochi: see the top of the file).
	memory_dealloc(ts, v)
	return ret
}

/*[clinic input]
@classmethod
memoryview.__new__

    object: object

Create a new memoryview object which references the given object.
[clinic start generated code]*/

func memoryview_impl(ts *ThreadState, type_ *TypeObject, object Value) Value {
	return PyMemoryView_FromObject(ts, object)
}

/*[clinic input]
@classmethod
memoryview._from_flags

    object: object
    flags: int

Create a new memoryview object which references the given object.
[clinic start generated code]*/

func memoryview__from_flags_impl(ts *ThreadState, type_ *TypeObject, object Value, flags int) Value {
	return PyMemoryView_FromObjectAndFlags(ts, object, flags)
}

/****************************************************************************/
/*                         Previously in abstract.c                         */
/****************************************************************************/

/* Py_buffer_full and PyBuffer_ToContiguous are in buffer.go. */

func get_exports(buf *PyMemoryViewObject) int {
	return int(atomic.LoadInt64(&buf.exports))
}

/****************************************************************************/
/*                           Release/GC management                          */
/****************************************************************************/

/*
Inform the managed buffer that this particular memoryview will not access

	the underlying buffer again. If no other memoryviews are registered with
	the managed buffer, the underlying buffer is released instantly and
	marked as inaccessible for both the memoryview and the managed buffer.
*/
func _memory_release(ts *ThreadState, self *PyMemoryViewObject) {
	if self.flags&_Py_MEMORYVIEW_RELEASED != 0 {
		return
	}

	self.flags |= _Py_MEMORYVIEW_RELEASED
	// orochi: a view of the exact collection carries the tracked export;
	// the explicit release wins over the collection and the Go cleanup
	// through the same state. memoryview_release_mbuf runs either way,
	// for the tracked view that the state released or for the scan mode
	// and the untracked exporters, where it is the whole release.
	switch st := self.exportState; st {
	case nil:
	case memoryview_finalized:
		self.exportState = nil
		runtime.SetFinalizer(&self.Object, nil)
		releasedObjects.add(Value{O: &self.Object})
	default:
		memoryview_export_withdraw(st)
	}
	memoryview_release_mbuf(ts, self.mbuf)
}

// memoryview_release_mbuf releases the view's export of mbuf: when it was
// the last one, the underlying buffer is released instantly and marked as
// inaccessible for both the memoryview and the managed buffer.
func memoryview_release_mbuf(ts *ThreadState, mbuf *_PyManagedBufferObject) {
	if memoryview_drop_view(mbuf) {
		mbuf_release(ts, mbuf)
	}
}

// memoryview_drop_view takes one view's export off mbuf and reports whether it
// was the last one.
func memoryview_drop_view(mbuf *_PyManagedBufferObject) bool {
	mbuf.mu.Lock()
	mbuf.exports--
	last := mbuf.exports == 0
	mbuf.mu.Unlock()
	return last
}

/*[clinic input]
memoryview.release

Release the underlying buffer exposed by the memoryview object.
[clinic start generated code]*/

func memoryview_release_impl(ts *ThreadState, self *PyMemoryViewObject) Value {
	exports := get_exports(self)
	if exports > 0 {
		// orochi: of the objects that hold them some may be garbage, which
		// C has freed (see memoryview_exports.go).
		memoryview_settle_holders(ts, self)
		exports = get_exports(self)
	}
	if exports == 0 {
		_memory_release(ts, self)
		return Py_None
	}

	if exports > 0 {
		s := "s"
		if exports == 1 {
			s = ""
		}
		PyErr_Format(ts, PyExc_BufferError,
			"memoryview has %zd exported buffer%s", exports, s)
		return NULL
	}

	PyErr_SetString(ts, PyExc_SystemError,
		"memoryview: negative export count")
	return NULL
}

// memory_dealloc is the deallocation of a memoryview. orochi: there is no
// deallocation; it runs where C's Py_DECREF frees a view that only the
// calling function refers to (see the top of the file). The view keeps
// its managed buffer (C's Py_CLEAR(self->mbuf)), which changes nothing:
// the view's release has released the managed buffer if it was the last
// view, and the other views refer to it otherwise.
func memory_dealloc(ts *ThreadState, _self Value) {
	self := _PyMemoryView_CAST(_self)
	_memory_release(ts, self)
	if self.weakreflist != nil {
		PyObject_ClearWeakRefs(ts, _self)
	}
}

func memory_enter(ts *ThreadState, self Value) Value {
	if CHECK_RELEASED(ts, _PyMemoryView_CAST(self)) {
		return NULL
	}
	return self
}

func memory_exit(ts *ThreadState, self Value, args *TupleObject) Value {
	return memoryview_release_impl(ts, _PyMemoryView_CAST(self))
}

/****************************************************************************/
/*                         Casting format and shape                         */
/****************************************************************************/

// IS_BYTE_FORMAT reports whether f is a format of a byte.
func IS_BYTE_FORMAT(f string) bool { return f == "b" || f == "B" || f == "c" }

// cstrAt is s[i] of the C string s: the terminating NUL (0) at len(s).
// orochi: C reads formats as C strings, which end at their first NUL;
// reading s[i] for i up to the index of the first NUL gives the bytes C
// reads.
func cstrAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// The sizes of the C types of the native formats that Go has no type of
// the same name for (orochi: see the top of the file).
const memory_SIZEOF_VOID_P = int(unsafe.Sizeof(uintptr(0)))

// memory_SIZEOF_LONG is sizeof(long) (orochi: see the top of the file).
var memory_SIZEOF_LONG = func() int {
	if runtime.GOOS == "windows" {
		return int(unsafe.Sizeof(int32(0)))
	}
	return int(unsafe.Sizeof(uintptr(0)))
}()

func get_native_fmtchar(result *string, fmt string) int {
	size := -1

	if cstrAt(fmt, 0) == '@' {
		fmt = fmt[1:]
	}

	switch cstrAt(fmt, 0) {
	case 'c', 'b', 'B':
		size = int(unsafe.Sizeof(int8(0))) // sizeof(char)
	case 'h', 'H':
		size = int(unsafe.Sizeof(int16(0))) // sizeof(short)
	case 'i', 'I':
		size = int(unsafe.Sizeof(int32(0))) // sizeof(int)
	case 'l', 'L':
		size = memory_SIZEOF_LONG // sizeof(long)
	case 'q', 'Q':
		size = int(unsafe.Sizeof(int64(0))) // sizeof(long long)
	case 'n', 'N':
		size = int(unsafe.Sizeof(int(0))) // sizeof(Py_ssize_t)
	case 'f':
		size = int(unsafe.Sizeof(float32(0))) // sizeof(float)
	case 'd':
		size = int(unsafe.Sizeof(float64(0))) // sizeof(double)
	case 'e':
		size = int(unsafe.Sizeof(float32(0))) / 2 // sizeof(float) / 2
	case '?':
		size = int(unsafe.Sizeof(false)) // sizeof(_Bool)
	case 'P':
		size = memory_SIZEOF_VOID_P // sizeof(void *)
	case 'Z':
		switch cstrAt(fmt, 1) {
		case 'f':
			size = 2 * int(unsafe.Sizeof(float32(0))) // 2*sizeof(float)
		case 'd':
			size = 2 * int(unsafe.Sizeof(float64(0))) // 2*sizeof(double)
		}
		if size > 0 && cstrAt(fmt, 2) == 0 {
			*result = fmt[:2]
			return size
		}
		return -1
	}

	if size > 0 && cstrAt(fmt, 1) == 0 {
		*result = fmt[:1]
		return size
	}

	return -1
}

// get_native_fmtstr returns the native single character format fmt, with
// its '@' if it has one; or "" (C's NULL) for any other format.
func get_native_fmtstr(fmt string) string {
	at := 0

	if cstrAt(fmt, 0) == '@' {
		at = 1
		fmt = fmt[1:]
	}
	if cstrAt(fmt, 0) == 0 {
		return ""
	}
	if cstrAt(fmt, 0) == 'Z' {
		if cstrAt(fmt, 1) == 0 || cstrAt(fmt, 2) != 0 {
			return ""
		}
	} else {
		if cstrAt(fmt, 1) != 0 {
			return ""
		}
	}

	RETURN := func(s string) string {
		if at != 0 {
			return "@" + s
		}
		return s
	}

	switch fmt[0] {
	case 'c':
		return RETURN("c")
	case 'b':
		return RETURN("b")
	case 'B':
		return RETURN("B")
	case 'h':
		return RETURN("h")
	case 'H':
		return RETURN("H")
	case 'i':
		return RETURN("i")
	case 'I':
		return RETURN("I")
	case 'l':
		return RETURN("l")
	case 'L':
		return RETURN("L")
	case 'q':
		return RETURN("q")
	case 'Q':
		return RETURN("Q")
	case 'n':
		return RETURN("n")
	case 'N':
		return RETURN("N")
	case 'f':
		return RETURN("f")
	case 'd':
		return RETURN("d")
	case 'e':
		return RETURN("e")
	case 'Z':
		switch fmt[1] {
		case 'f':
			return RETURN("Zf")
		case 'd':
			return RETURN("Zd")
		}
	case '?':
		return RETURN("?")
	case 'P':
		return RETURN("P")
	}

	return ""
}

/*
Cast a memoryview's data type to 'format'. The input array must be

	C-contiguous. At least one of input-format, output-format must have
	byte size. The output array is 1-D, with the same byte length as the
	input array. Thus, view->len must be a multiple of the new itemsize.
*/
func cast_to_1D(ts *ThreadState, mv *PyMemoryViewObject, format Value) int {
	view := &mv.view
	var asciifmt Value
	var srcchar, destchar string
	var itemsize int
	ret := -1

	asciifmt = PyUnicode_AsASCIIString(ts, format)
	if asciifmt.IsNULL() {
		return ret
	}

	itemsize = get_native_fmtchar(&destchar, PyBytes_AS_STRING(asciifmt))
	if itemsize < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"memoryview: destination format must be a native "+
				"format prefixed with an optional '@'")
		goto out
	}

	if (get_native_fmtchar(&srcchar, view.Format) < 0 ||
		!IS_BYTE_FORMAT(srcchar)) && !IS_BYTE_FORMAT(destchar) {
		PyErr_SetString(ts, PyExc_TypeError,
			"memoryview: cannot cast between two non-byte formats")
		goto out
	}
	if view.Len%itemsize != 0 {
		PyErr_SetString(ts, PyExc_TypeError,
			"memoryview: length is not a multiple of itemsize")
		goto out
	}

	view.Format = get_native_fmtstr(PyBytes_AS_STRING(asciifmt))
	if view.Format == "" {
		/* NOT_REACHED: get_native_fmtchar() already validates the format. */
		PyErr_SetString(ts, PyExc_RuntimeError,
			"memoryview: internal error")
		goto out
	}
	view.Itemsize = itemsize

	view.Ndim = 1
	view.Shape[0] = view.Len / view.Itemsize
	view.Strides[0] = view.Itemsize
	view.Suboffsets = nil

	init_flags(mv)

	ret = 0

out:
	return ret
}

/* The memoryview must have space for 3*len(seq) elements. */
func copy_shape(ts *ThreadState, shape []int, seq Value, ndim int,
	itemsize int) int {
	var x, i int
	len := itemsize

	for i = 0; i < ndim; i++ {
		tmp := PySequence_Fast_ITEMS(seq)[i] // PySequence_Fast_GET_ITEM(seq, i)
		if !PyLong_Check(tmp) {
			PyErr_SetString(ts, PyExc_TypeError,
				"memoryview.cast(): elements of shape must be integers")
			return -1
		}
		x = PyLong_AsSsize_t(ts, tmp)
		if x == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		if x <= 0 {
			/* In general elements of shape may be 0, but not for casting. */
			PyErr_Format(ts, PyExc_ValueError,
				"memoryview.cast(): elements of shape must be integers > 0")
			return -1
		}
		if x > maxSsize/len {
			PyErr_Format(ts, PyExc_ValueError,
				"memoryview.cast(): product(shape) > SSIZE_MAX")
			return -1
		}
		len *= x
		shape[i] = x
	}

	return len
}

/*
Cast a 1-D array to a new shape. The result array will be C-contiguous.

	If the result array does not have exactly the same byte length as the
	input array, raise ValueError.
*/
func cast_to_ND(ts *ThreadState, mv *PyMemoryViewObject, shape Value, ndim int) int {
	view := &mv.view
	var len int

	view.Ndim = ndim
	if view.Ndim == 0 {
		view.Shape = nil
		view.Strides = nil
		len = view.Itemsize
	} else {
		len = copy_shape(ts, view.Shape, shape, ndim, view.Itemsize)
		if len < 0 {
			return -1
		}
		init_strides_from_shape(view)
	}

	if view.Len != len {
		PyErr_SetString(ts, PyExc_TypeError,
			"memoryview: product(shape) * itemsize != buffer size")
		return -1
	}

	init_flags(mv)

	return 0
}

func zero_in_shape(mv *PyMemoryViewObject) bool {
	view := &mv.view

	for i := 0; i < view.Ndim; i++ {
		if view.Shape[i] == 0 {
			return true
		}
	}

	return false
}

/*
   Cast a copy of 'self' to a different view. The input view must
   be C-contiguous. The function always casts the input view to a
   1-D output according to 'format'. At least one of input-format,
   output-format must have byte size.

   If 'shape' is given, the 1-D view from the previous step will
   be cast to a C-contiguous view with new shape and strides.

   All casts must result in views that will have the exact byte
   size of the original input. Otherwise, an error is raised.
*/
/*[clinic input]
memoryview.cast

    format: unicode
    shape: object = NULL

Cast a memoryview to a new format or shape.
[clinic start generated code]*/

func memoryview_cast_impl(ts *ThreadState, self *PyMemoryViewObject, format Value,
	shape Value) Value {
	var mv *PyMemoryViewObject
	ndim := 1
	var size int // ndim==0 ? 1 : (int)ndim

	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	if CHECK_RESTRICTED(ts, self) {
		return NULL
	}

	if !MV_C_CONTIGUOUS(self.flags) {
		PyErr_SetString(ts, PyExc_TypeError,
			"memoryview: casts are restricted to C-contiguous views")
		return NULL
	}
	if (!shape.IsNULL() || self.view.Ndim != 1) && zero_in_shape(self) {
		PyErr_SetString(ts, PyExc_TypeError,
			"memoryview: cannot cast view with zeros in shape or strides")
		return NULL
	}
	if !shape.IsNULL() {
		if CHECK_LIST_OR_TUPLE(ts, shape, "shape") {
			return NULL
		}
		ndim = len(PySequence_Fast_ITEMS(shape)) // PySequence_Fast_GET_SIZE(shape)
		if ndim > PyBUF_MAX_NDIM {
			PyErr_SetString(ts, PyExc_ValueError,
				"memoryview: number of dimensions must not exceed "+
					"64") // Py_STRINGIFY(PyBUF_MAX_NDIM)
			return NULL
		}
		if self.view.Ndim != 1 && ndim != 1 {
			PyErr_SetString(ts, PyExc_TypeError,
				"memoryview: cast must be 1D -> ND or ND -> 1D")
			return NULL
		}
	}

	size = ndim
	if ndim == 0 {
		size = 1
	}
	mv = mbuf_add_incomplete_view(ts, self.mbuf, &self.view, size)

	if cast_to_1D(ts, mv, format) < 0 {
		goto error
	}
	if !shape.IsNULL() && cast_to_ND(ts, mv, shape, ndim) < 0 {
		goto error
	}

	return valueOf(mv)

error:
	// Py_DECREF(mv) frees it (orochi: see the top of the file).
	memory_dealloc(ts, valueOf(mv))
	return NULL
}

/*[clinic input]
memoryview.toreadonly

Return a readonly version of the memoryview.
[clinic start generated code]*/

func memoryview_toreadonly_impl(ts *ThreadState, self *PyMemoryViewObject) Value {
	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	if CHECK_RESTRICTED(ts, self) {
		return NULL
	}
	/* Even if self is already readonly, we still need to create a new
	 * object for .release() to work correctly.
	 */
	v := mbuf_add_view(ts, self.mbuf, &self.view)
	if !v.IsNULL() {
		_PyMemoryView_CAST(v).view.Readonly = 1
	}
	return v
}

/**************************************************************************/
/*                               getbuffer                                */
/**************************************************************************/

func memory_getbuf(ts *ThreadState, _self Value, view *Py_buffer, flags int) int {
	self := _PyMemoryView_CAST(_self)
	base := &self.view
	baseflags := self.flags

	if CHECK_RELEASED_INT(ts, self) {
		return -1
	}
	if CHECK_RESTRICTED_INT(ts, self) {
		return -1
	}

	/* start with complete information */
	*view = *base
	view.Obj = NULL

	if REQ_WRITABLE(flags) && base.Readonly != 0 {
		PyErr_SetString(ts, PyExc_BufferError,
			"memoryview: underlying buffer is not writable")
		return -1
	}
	if !REQ_FORMAT(flags) {
		/* NULL indicates that the buffer's data type has been cast to 'B'.
		   view->itemsize is the _previous_ itemsize. If shape is present,
		   the equality product(shape) * itemsize = len still holds at this
		   point. The equality calcsize(format) = itemsize does _not_ hold
		   from here on! */
		view.Format = ""
	}

	if REQ_C_CONTIGUOUS(flags) && !MV_C_CONTIGUOUS(baseflags) {
		PyErr_SetString(ts, PyExc_BufferError,
			"memoryview: underlying buffer is not C-contiguous")
		return -1
	}
	if REQ_F_CONTIGUOUS(flags) && !MV_F_CONTIGUOUS(baseflags) {
		PyErr_SetString(ts, PyExc_BufferError,
			"memoryview: underlying buffer is not Fortran contiguous")
		return -1
	}
	if REQ_ANY_CONTIGUOUS(flags) && !MV_ANY_CONTIGUOUS(baseflags) {
		PyErr_SetString(ts, PyExc_BufferError,
			"memoryview: underlying buffer is not contiguous")
		return -1
	}
	if !REQ_INDIRECT(flags) && baseflags&_Py_MEMORYVIEW_PIL != 0 {
		PyErr_SetString(ts, PyExc_BufferError,
			"memoryview: underlying buffer requires suboffsets")
		return -1
	}
	if !REQ_STRIDES(flags) {
		if !MV_C_CONTIGUOUS(baseflags) {
			PyErr_SetString(ts, PyExc_BufferError,
				"memoryview: underlying buffer is not C-contiguous")
			return -1
		}
		view.Strides = nil
	}
	if !REQ_SHAPE(flags) {
		/* PyBUF_SIMPLE or PyBUF_WRITABLE: at this point buf is C-contiguous,
		   so base->buf = ndbuf->data. */
		if view.Format != "" {
			/* PyBUF_SIMPLE|PyBUF_FORMAT and PyBUF_WRITABLE|PyBUF_FORMAT do
			   not make sense. */
			PyErr_Format(ts, PyExc_BufferError,
				"memoryview: cannot cast to unsigned bytes if the format flag "+
					"is present")
			return -1
		}
		/* product(shape) * itemsize = len and calcsize(format) = itemsize
		   do _not_ hold from here on! */
		view.Ndim = 1
		view.Shape = nil
	}

	view.Obj = _self
	atomic.AddInt64(&self.exports, 1)

	return 0
}

func memory_releasebuf(ts *ThreadState, _self Value, view *Py_buffer) {
	self := _PyMemoryView_CAST(_self)
	atomic.AddInt64(&self.exports, -1)
	/* PyBuffer_Release() decrements view->obj after this function returns. */
}

/* Buffer methods: memory_as_buffer is set in PyMemoryView_Type. */

/****************************************************************************/
/*           Optimized pack/unpack for all native format specifiers         */
/****************************************************************************/

/*
Fix exceptions:
 1. Include format string in the error message.
 2. OverflowError -> ValueError.
 3. The error message from PyNumber_Index() is not ideal.
*/
func type_error_int(ts *ThreadState, fmt string) int {
	PyErr_Format(ts, PyExc_TypeError,
		"memoryview: invalid type for format '%s'", fmt)
	return -1
}

func value_error_int(ts *ThreadState, fmt string) int {
	PyErr_Format(ts, PyExc_ValueError,
		"memoryview: invalid value for format '%s'", fmt)
	return -1
}

func fix_error_int(ts *ThreadState, fmt string) int {
	if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
		PyErr_Clear(ts)
		return type_error_int(ts, fmt)
	} else if PyErr_ExceptionMatches(ts, PyExc_OverflowError) ||
		PyErr_ExceptionMatches(ts, PyExc_ValueError) {
		PyErr_Clear(ts)
		return value_error_int(ts, fmt)
	}

	return -1
}

// UNPACK_TO_BOOL: Return 0 if PTR represents "false", and 1 otherwise.
//
// orochi: the memcmp with the _Bool bool_false is a comparison of the
// byte with 0.
func UNPACK_TO_BOOL(ptr unsafe.Pointer) bool {
	return *(*byte)(ptr) != 0
}

/* Accept integer objects or objects with an __index__() method. */
func pylong_as_ld(ts *ThreadState, item Value) int64 {
	var tmp Value
	var ld int64

	tmp = _PyNumber_Index(ts, item)
	if tmp.IsNULL() {
		return -1
	}

	ld = PyLong_AsLong(ts, tmp)
	// orochi: PyLong_AsLong's OverflowError for a 32-bit long (see the
	// top of the file).
	if memory_SIZEOF_LONG == 4 && (ld < math.MinInt32 || ld > math.MaxInt32) {
		PyErr_SetString(ts, PyExc_OverflowError,
			"Python int too large to convert to C long")
		return -1
	}
	return ld
}

func pylong_as_lu(ts *ThreadState, item Value) uint64 {
	var tmp Value
	var lu uint64

	tmp = _PyNumber_Index(ts, item)
	if tmp.IsNULL() {
		return math.MaxUint64 // (unsigned long)-1
	}

	lu = PyLong_AsUnsignedLong(ts, tmp)
	// orochi: PyLong_AsUnsignedLong's OverflowError for a 32-bit long
	// (see the top of the file).
	if memory_SIZEOF_LONG == 4 && lu > math.MaxUint32 && PyErr_Occurred(ts) == nil {
		PyErr_SetString(ts, PyExc_OverflowError,
			"Python int too large to convert to C unsigned long")
		return math.MaxUint64
	}
	return lu
}

func pylong_as_lld(ts *ThreadState, item Value) int64 {
	var tmp Value
	var lld int64

	tmp = _PyNumber_Index(ts, item)
	if tmp.IsNULL() {
		return -1
	}

	lld = PyLong_AsLongLong(ts, tmp)
	return lld
}

func pylong_as_llu(ts *ThreadState, item Value) uint64 {
	var tmp Value
	var llu uint64

	tmp = _PyNumber_Index(ts, item)
	if tmp.IsNULL() {
		return math.MaxUint64 // (unsigned long long)-1
	}

	llu = PyLong_AsUnsignedLongLong(ts, tmp)
	return llu
}

func pylong_as_zd(ts *ThreadState, item Value) int {
	var tmp Value
	var zd int

	tmp = _PyNumber_Index(ts, item)
	if tmp.IsNULL() {
		return -1
	}

	zd = PyLong_AsSsize_t(ts, tmp)
	return zd
}

func pylong_as_zu(ts *ThreadState, item Value) uint {
	var tmp Value
	var zu uint

	tmp = _PyNumber_Index(ts, item)
	if tmp.IsNULL() {
		return math.MaxUint // (size_t)-1
	}

	zu = PyLong_AsSize_t(ts, tmp)
	return zu
}

/* Timings with the ndarray from _testbuffer.c indicate that using the
   struct module is around 15x slower than the two functions below. */

// UNPACK_SINGLE returns the value of type T at ptr, which may be
// unaligned (memcpy((char *)&x, ptr, sizeof x)). orochi: C's macro
// assigns it to dest.
func UNPACK_SINGLE[T any](ptr unsafe.Pointer) T {
	var x T
	n := int(unsafe.Sizeof(x))
	copy(memSlice(unsafe.Pointer(&x), n), memSlice(ptr, n))
	return x
}

// unpack_single_complex is the case 'Z' of unpack_single: the complex at
// ptr of the format Zf or Zd, and true; or false for any other format,
// which unpack_single reports as err_format.
func unpack_single_complex(ptr unsafe.Pointer, fmt string) (Value, bool) {
	var d [2]float64

	endian := PY_LITTLE_ENDIAN // #if PY_LITTLE_ENDIAN: 1, else 0

	switch cstrAt(fmt, 1) {
	case 'f':
		d[0] = PyFloat_Unpack4(memSlice(ptr, 4), endian)
		d[1] = PyFloat_Unpack4(memSlice(unsafe.Add(ptr, 4), 4), endian)

	case 'd':
		d[0] = PyFloat_Unpack8(memSlice(ptr, 8), endian)
		d[1] = PyFloat_Unpack8(memSlice(unsafe.Add(ptr, 8), 8), endian)

	default:
		return NULL, false
	}
	/* convert_double_complex: */
	return PyComplex_FromDoubles(d[0], d[1]), true
}

/*
Unpack a single item. 'fmt' can be any native format character in struct

	module syntax. This function is very sensitive to small changes. With this
	layout gcc automatically generates a fast jump table.
*/
func unpack_single(ts *ThreadState, self *PyMemoryViewObject, ptr unsafe.Pointer, fmt string) Value {
	var llu uint64
	var lu uint64
	var zu uint
	var lld int64
	var ld int64
	var zd int
	var d float64 // orochi: C's d[0]; unpack_single_complex has d[1]
	var uc uint8
	var p uintptr

	if CHECK_RELEASED_AGAIN(ts, self) {
		return NULL
	}

	endian := PY_LITTLE_ENDIAN // #if PY_LITTLE_ENDIAN: 1, else 0

	switch cstrAt(fmt, 0) {

	/* signed integers and fast path for 'B' */
	case 'B':
		uc = *(*uint8)(ptr)
		goto convert_uc
	case 'b':
		ld = int64(*(*int8)(ptr))
		goto convert_ld
	case 'h':
		ld = int64(UNPACK_SINGLE[int16](ptr))
		goto convert_ld
	case 'i':
		ld = int64(UNPACK_SINGLE[int32](ptr))
		goto convert_ld
	case 'l':
		// orochi: a long of memory_SIZEOF_LONG bytes (see the top of the
		// file).
		if memory_SIZEOF_LONG == 4 {
			ld = int64(UNPACK_SINGLE[int32](ptr))
		} else {
			ld = UNPACK_SINGLE[int64](ptr)
		}
		goto convert_ld

	/* boolean */
	case '?':
		ld = int64(b2i(UNPACK_TO_BOOL(ptr)))
		goto convert_bool

	/* unsigned integers */
	case 'H':
		lu = uint64(UNPACK_SINGLE[uint16](ptr))
		goto convert_lu
	case 'I':
		lu = uint64(UNPACK_SINGLE[uint32](ptr))
		goto convert_lu
	case 'L':
		// orochi: a long of memory_SIZEOF_LONG bytes (see the top of the
		// file).
		if memory_SIZEOF_LONG == 4 {
			lu = uint64(UNPACK_SINGLE[uint32](ptr))
		} else {
			lu = UNPACK_SINGLE[uint64](ptr)
		}
		goto convert_lu

	/* native 64-bit */
	case 'q':
		lld = UNPACK_SINGLE[int64](ptr)
		goto convert_lld
	case 'Q':
		llu = UNPACK_SINGLE[uint64](ptr)
		goto convert_llu

	/* ssize_t and size_t */
	case 'n':
		zd = UNPACK_SINGLE[int](ptr)
		goto convert_zd
	case 'N':
		zu = UNPACK_SINGLE[uint](ptr)
		goto convert_zu

	/* floats */
	case 'f':
		d = float64(UNPACK_SINGLE[float32](ptr))
		goto convert_double
	case 'd':
		d = UNPACK_SINGLE[float64](ptr)
		goto convert_double
	case 'e':
		d = PyFloat_Unpack2(memSlice(ptr, 2), endian)
		goto convert_double

	/* complexes */
	case 'Z':
		// orochi: in a function of its own, which keeps the frame of
		// unpack_single, that every item of every format goes through, as
		// small as before the complex formats.
		if v, ok := unpack_single_complex(ptr, fmt); ok {
			return v
		}
		goto err_format

	/* bytes object */
	case 'c':
		goto convert_bytes

	/* pointer */
	case 'P':
		p = UNPACK_SINGLE[uintptr](ptr)
		goto convert_pointer

	/* default */
	default:
		goto err_format
	}

convert_uc:
	/* PyLong_FromUnsignedLong() is slower */
	return PyLong_FromLong(int64(uc))
convert_ld:
	return PyLong_FromLong(ld)
convert_lu:
	return PyLong_FromUnsignedLong(lu)
convert_lld:
	return PyLong_FromLongLong(lld)
convert_llu:
	return PyLong_FromUnsignedLongLong(llu)
convert_zd:
	return PyLong_FromSsize_t(zd)
convert_zu:
	return PyLong_FromSize_t(zu)
convert_double:
	return PyFloat_FromDouble(d)
convert_bool:
	return PyBool_FromLong(ld != 0)
convert_bytes:
	return bytesCopy(memSlice(ptr, 1))
convert_pointer:
	// PyLong_FromVoidPtr(p), inlined (orochi: see the top of the file):
	// the pointer as an unsigned long (SIZEOF_VOID_P <= SIZEOF_LONG), else
	// as an unsigned long long.
	if memory_SIZEOF_VOID_P <= memory_SIZEOF_LONG {
		return PyLong_FromUnsignedLong(uint64(p))
	}
	return PyLong_FromUnsignedLongLong(uint64(p))
err_format:
	PyErr_Format(ts, PyExc_NotImplementedError,
		"memoryview: format %s not supported", fmt)
	return NULL
}

// PACK_SINGLE copies x, a value of type T, to ptr, which may be unaligned
// (memcpy(ptr, (char *)&x, sizeof x)). orochi: the caller converts the
// value to T, which C's macro does with (type)src.
func PACK_SINGLE[T any](ptr unsafe.Pointer, x T) {
	n := int(unsafe.Sizeof(x))
	copy(memSlice(ptr, n), memSlice(unsafe.Pointer(&x), n))
}

/*
Pack a single item. 'fmt' can be any native format character in

	struct module syntax.
*/
func pack_single(ts *ThreadState, self *PyMemoryViewObject, ptr unsafe.Pointer, item Value, fmt string) int {
	var llu uint64
	var lu uint64
	var zu uint
	var lld int64
	var ld int64
	var zd int
	var d float64
	var p uintptr

	endian := PY_LITTLE_ENDIAN // #if PY_LITTLE_ENDIAN: 1, else 0

	switch cstrAt(fmt, 0) {
	/* signed integers */
	case 'b', 'h', 'i', 'l':
		ld = pylong_as_ld(ts, item)
		if ld == -1 && PyErr_Occurred(ts) != nil {
			goto err_occurred
		}
		if CHECK_RELEASED_INT_AGAIN(ts, self) {
			return -1
		}
		switch fmt[0] {
		case 'b':
			if ld < math.MinInt8 || ld > math.MaxInt8 {
				goto err_range
			}
			*(*int8)(ptr) = int8(ld)
		case 'h':
			if ld < math.MinInt16 || ld > math.MaxInt16 {
				goto err_range
			}
			PACK_SINGLE(ptr, int16(ld))
		case 'i':
			if ld < math.MinInt32 || ld > math.MaxInt32 {
				goto err_range
			}
			PACK_SINGLE(ptr, int32(ld))
		default: /* 'l' */
			// orochi: a long of memory_SIZEOF_LONG bytes (see the top of
			// the file).
			if memory_SIZEOF_LONG == 4 {
				PACK_SINGLE(ptr, int32(ld))
			} else {
				PACK_SINGLE(ptr, ld)
			}
		}

	/* unsigned integers */
	case 'B', 'H', 'I', 'L':
		lu = pylong_as_lu(ts, item)
		if lu == math.MaxUint64 && PyErr_Occurred(ts) != nil {
			goto err_occurred
		}
		if CHECK_RELEASED_INT_AGAIN(ts, self) {
			return -1
		}
		switch fmt[0] {
		case 'B':
			if lu > math.MaxUint8 {
				goto err_range
			}
			*(*uint8)(ptr) = uint8(lu)
		case 'H':
			if lu > math.MaxUint16 {
				goto err_range
			}
			PACK_SINGLE(ptr, uint16(lu))
		case 'I':
			if lu > math.MaxUint32 {
				goto err_range
			}
			PACK_SINGLE(ptr, uint32(lu))
		default: /* 'L' */
			// orochi: a long of memory_SIZEOF_LONG bytes (see the top of
			// the file).
			if memory_SIZEOF_LONG == 4 {
				PACK_SINGLE(ptr, uint32(lu))
			} else {
				PACK_SINGLE(ptr, lu)
			}
		}

	/* native 64-bit */
	case 'q':
		lld = pylong_as_lld(ts, item)
		if lld == -1 && PyErr_Occurred(ts) != nil {
			goto err_occurred
		}
		if CHECK_RELEASED_INT_AGAIN(ts, self) {
			return -1
		}
		PACK_SINGLE(ptr, lld)
	case 'Q':
		llu = pylong_as_llu(ts, item)
		if llu == math.MaxUint64 && PyErr_Occurred(ts) != nil {
			goto err_occurred
		}
		if CHECK_RELEASED_INT_AGAIN(ts, self) {
			return -1
		}
		PACK_SINGLE(ptr, llu)

	/* ssize_t and size_t */
	case 'n':
		zd = pylong_as_zd(ts, item)
		if zd == -1 && PyErr_Occurred(ts) != nil {
			goto err_occurred
		}
		if CHECK_RELEASED_INT_AGAIN(ts, self) {
			return -1
		}
		PACK_SINGLE(ptr, zd)
	case 'N':
		zu = pylong_as_zu(ts, item)
		if zu == math.MaxUint && PyErr_Occurred(ts) != nil {
			goto err_occurred
		}
		if CHECK_RELEASED_INT_AGAIN(ts, self) {
			return -1
		}
		PACK_SINGLE(ptr, zu)

	/* floats */
	case 'f', 'd', 'e':
		d = PyFloat_AsDouble(ts, item)
		if d == -1.0 && PyErr_Occurred(ts) != nil {
			goto err_occurred
		}
		if CHECK_RELEASED_INT_AGAIN(ts, self) {
			return -1
		}
		if fmt[0] == 'f' {
			PACK_SINGLE(ptr, float32(d))
		} else if fmt[0] == 'd' {
			PACK_SINGLE(ptr, d)
		} else {
			if PyFloat_Pack2(ts, d, memSlice(ptr, 2), endian) < 0 {
				goto err_occurred
			}
		}

	/* complexes */
	case 'Z':
		switch cstrAt(fmt, 1) {
		case 'f', 'd':
			c := PyComplex_AsCComplex(ts, item)
			if c.real == -1.0 && PyErr_Occurred(ts) != nil {
				goto err_occurred
			}
			if CHECK_RELEASED_INT_AGAIN(ts, self) {
				return -1
			}
			if cstrAt(fmt, 1) == 'd' {
				x := [2]float64{c.real, c.imag}
				copy(memSlice(ptr, 16), memSlice(unsafe.Pointer(&x[0]), 16))
			} else {
				x := [2]float32{float32(c.real), float32(c.imag)}
				copy(memSlice(ptr, 8), memSlice(unsafe.Pointer(&x[0]), 8))
			}

		default:
			goto err_format
		}

	/* bool */
	case '?':
		ld = int64(PyObject_IsTrue(ts, item))
		if ld < 0 {
			return -1 /* preserve original error */
		}
		if CHECK_RELEASED_INT_AGAIN(ts, self) {
			return -1
		}
		PACK_SINGLE(ptr, ld != 0) // (_Bool)ld

	/* bytes object */
	case 'c':
		if !PyBytes_Check(item) {
			return type_error_int(ts, fmt)
		}
		if PyBytes_GET_SIZE(item) != 1 {
			return value_error_int(ts, fmt)
		}
		// orochi: C writes here after an index's __index__ has released the
		// view, as it does for no other format.
		if CHECK_RELEASED_INT_AGAIN(ts, self) {
			return -1
		}
		*(*byte)(ptr) = PyBytes_AS_STRING(item)[0]

	/* pointer */
	case 'P':
		// p = PyLong_AsVoidPtr(item), inlined (orochi: see the top of the
		// file).
		if memory_SIZEOF_VOID_P <= memory_SIZEOF_LONG { // #if SIZEOF_VOID_P <= SIZEOF_LONG
			var x int64 // long

			if PyLong_Check(item) && _PyLong_IsNegative(item) {
				x = PyLong_AsLong(ts, item)
			} else {
				x = int64(PyLong_AsUnsignedLong(ts, item))
			}
			if x == -1 && PyErr_Occurred(ts) != nil {
				p = 0 // NULL
			} else {
				p = uintptr(x)
			}
		} else {
			var x int64 // long long

			if PyLong_Check(item) && _PyLong_IsNegative(item) {
				x = PyLong_AsLongLong(ts, item)
			} else {
				x = int64(PyLong_AsUnsignedLongLong(ts, item))
			}
			if x == -1 && PyErr_Occurred(ts) != nil {
				p = 0 // NULL
			} else {
				p = uintptr(x)
			}
		}
		if p == 0 && PyErr_Occurred(ts) != nil {
			goto err_occurred
		}
		if CHECK_RELEASED_INT_AGAIN(ts, self) {
			return -1
		}
		PACK_SINGLE(ptr, p)

	/* default */
	default:
		goto err_format
	}

	return 0

err_occurred:
	return fix_error_int(ts, fmt)
err_range:
	return value_error_int(ts, fmt)
err_format:
	PyErr_Format(ts, PyExc_NotImplementedError,
		"memoryview: format %s not supported", fmt)
	return -1
}

/****************************************************************************/
/*                       unpack using the struct module                     */
/****************************************************************************/

/*
For reasonable performance it is necessary to cache all objects required

	for unpacking. An unpacker can handle the format passed to unpack_from().
	Invariant: All pointer fields of the struct should either be NULL or valid
	pointers.
*/
type unpacker struct {
	unpack_from Value  /* Struct.unpack_from(format) */
	mview       Value  /* cached memoryview */
	item        []byte /* buffer for mview */
	itemsize    int    /* len(item) */
}

func unpacker_new() *unpacker {
	x := &unpacker{}

	x.unpack_from = NULL
	x.mview = NULL
	x.item = nil
	x.itemsize = 0

	return x
}

/* unpacker_free only frees memory (orochi: see the top of the file). */

/* Return a new unpacker for the given format. */
func struct_get_unpacker(ts *ThreadState, fmt string, itemsize int) *unpacker {
	var Struct Value /* XXX cache it in globals? */
	var structobj Value
	var format Value
	var x *unpacker

	Struct = PyImport_ImportModuleAttrString(ts, "struct", "Struct")
	if Struct.IsNULL() {
		return nil
	}

	x = unpacker_new()

	format = PyBytes_FromString(fmt)

	structobj = PyObject_CallOneArg(ts, Struct, format)
	if structobj.IsNULL() {
		goto error
	}

	x.unpack_from = PyObject_GetAttrString(ts, structobj, "unpack_from")
	if x.unpack_from.IsNULL() {
		goto error
	}

	x.item = make([]byte, itemsize)
	x.itemsize = itemsize

	x.mview = PyMemoryView_FromMemory(ts, x.item, PyBUF_WRITE)
	if x.mview.IsNULL() {
		goto error
	}

out:
	return x

error:
	x = nil
	goto out
}

/* unpack a single item */
func struct_unpack_single(ts *ThreadState, ptr unsafe.Pointer, x *unpacker) Value {
	var v Value

	copy(x.item, memSlice(ptr, x.itemsize))
	v = PyObject_CallOneArg(ts, x.unpack_from, x.mview)
	if v.IsNULL() {
		return NULL
	}

	// orochi: a program may have replaced struct.Struct; C reads the result as
	// a tuple whatever it is.
	if !PyTuple_Check(v) {
		PyErr_Format(ts, PyExc_TypeError,
			"unpack_from() should return a tuple, not %T", v)
		return NULL
	}
	if PyTuple_GET_SIZE(asTuple(v)) == 1 {
		res := PyTuple_GET_ITEM(asTuple(v), 0)
		return res
	}

	return v
}

/****************************************************************************/
/*                              Representations                             */
/****************************************************************************/

/* allow explicit form of native format */

// adjust_fmt returns the single character format of view, without its
// '@'; or "" (C's NULL) with NotImplementedError set for any other format.
func adjust_fmt(ts *ThreadState, view *Py_buffer) string {
	var fmt string

	fmt = view.Format
	if cstrAt(view.Format, 0) == '@' {
		fmt = view.Format[1:]
	}
	// orochi: the test of a single character first, which the common
	// formats pass; C tests the complex formats first, and no format
	// passes both tests.
	if cstrAt(fmt, 0) != 0 && cstrAt(fmt, 1) == 0 {
		return fmt
	}
	if cstrAt(fmt, 0) == 'Z' && cstrAt(fmt, 1) != 0 && cstrAt(fmt, 2) == 0 {
		return fmt
	}

	PyErr_Format(ts, PyExc_NotImplementedError,
		"memoryview: unsupported format %s", view.Format)
	return ""
}

/* Base case for multi-dimensional unpacking. Assumption: ndim == 1. */

// orochi: the pointer of each item is computed from ptr (see the top of
// the file).
func tolist_base(ts *ThreadState, self *PyMemoryViewObject, ptr unsafe.Pointer, shape []int,
	strides []int, suboffsets []int,
	fmt string) Value {
	var lst *ListObject
	var item Value
	var i int

	lst = PyList_New(shape[0])

	for i = 0; i < shape[0]; i++ {
		xptr := ADJUST_PTR(unsafe.Add(ptr, i*strides[0]), suboffsets, 0)
		item = unpack_single(ts, self, xptr, fmt)
		if item.IsNULL() {
			return NULL
		}
		PyList_SET_ITEM(lst, i, item)
	}

	return lst.value()
}

/* Unpack a multi-dimensional array into a nested list.
   Assumption: ndim >= 1. */

// orochi: the pointer of each item is computed from ptr (see the top of
// the file).
func tolist_rec(ts *ThreadState, self *PyMemoryViewObject, ptr unsafe.Pointer, ndim int, shape []int,
	strides []int, suboffsets []int,
	fmt string) Value {
	var lst *ListObject
	var item Value
	var i int

	if ndim == 1 {
		return tolist_base(ts, self, ptr, shape, strides, suboffsets, fmt)
	}

	lst = PyList_New(shape[0])

	var sub []int // suboffsets ? suboffsets+1 : NULL
	if suboffsets != nil {
		sub = suboffsets[1:]
	}
	for i = 0; i < shape[0]; i++ {
		xptr := ADJUST_PTR(unsafe.Add(ptr, i*strides[0]), suboffsets, 0)
		item = tolist_rec(ts, self, xptr, ndim-1, shape[1:],
			strides[1:], sub,
			fmt)
		if item.IsNULL() {
			return NULL
		}
		PyList_SET_ITEM(lst, i, item)
	}

	return lst.value()
}

/* Return a list representation of the memoryview. Currently only buffers
   with native format strings are supported. */
/*[clinic input]
memoryview.tolist

Return the data in the buffer as a list of elements.
[clinic start generated code]*/

func memoryview_tolist_impl(ts *ThreadState, self *PyMemoryViewObject) Value {
	view := &self.view
	var fmt string

	if CHECK_RELEASED(ts, self) {
		return NULL
	}

	fmt = adjust_fmt(ts, view)
	if fmt == "" {
		return NULL
	}
	if view.Ndim == 0 {
		return unpack_single(ts, self, bufStart(view), fmt)
	} else if view.Ndim == 1 {
		return tolist_base(ts, self, bufStart(view), view.Shape,
			view.Strides, view.Suboffsets,
			fmt)
	} else {
		return tolist_rec(ts, self, bufStart(view), view.Ndim, view.Shape,
			view.Strides, view.Suboffsets,
			fmt)
	}
}

/*[clinic input]
memoryview.tobytes

    order: str(accept={str, NoneType}, c_default="NULL") = 'C'

Return the data in the buffer as a byte string.

Order can be {'C', 'F', 'A'}.  When order is 'C' or 'F', the data of
the original array is converted to C or Fortran order.  For
contiguous views, 'A' returns an exact copy of the physical memory.
In particular, in-memory Fortran order is preserved.  For
non-contiguous views, the data is converted to C first.  order=None
is the same as order='C'.
[clinic start generated code]*/

func memoryview_tobytes_impl(ts *ThreadState, self *PyMemoryViewObject, order cstring) Value {
	src := VIEW_ADDR(self)
	ord := byte('C')
	var bytes Value

	if CHECK_RELEASED(ts, self) {
		return NULL
	}

	if !order.isNULL() {
		if order.s == "F" {
			ord = 'F'
		} else if order.s == "A" {
			ord = 'A'
		} else if order.s != "C" {
			PyErr_SetString(ts, PyExc_ValueError,
				"order must be 'C', 'F' or 'A'")
			return NULL
		}
	}

	if ord == 'C' && len(src.Buf) >= src.Len && PyBuffer_IsContiguous(src, 'C') {
		return bytesCopy(src.Buf[:src.Len])
	}

	bytes = PyBytes_FromStringAndSizeNULL(ts, src.Len)
	if bytes.IsNULL() {
		return NULL
	}

	if PyBuffer_ToContiguous(ts, bytesData(bytes), src, src.Len, ord) < 0 {
		return NULL
	}

	return bytes
}

/*[clinic input]
memoryview.hex

    sep: object = NULL
        An optional single character or byte to separate hex bytes.
    bytes_per_sep: int = 1
        How many bytes between separators.  Positive values count from
        the right, negative values count from the left.

Return the data in the buffer as a str of hexadecimal numbers.

Example:
>>> value = memoryview(b'\xb9\x01\xef')
>>> value.hex()
'b901ef'
>>> value.hex(':')
'b9:01:ef'
>>> value.hex(':', 2)
'b9:01ef'
>>> value.hex(':', -2)
'b901:ef'
[clinic start generated code]*/

func memoryview_hex_impl(ts *ThreadState, self *PyMemoryViewObject, sep Value,
	bytes_per_sep int) Value {
	src := VIEW_ADDR(self)
	var bytes Value
	var ret Value

	if CHECK_RELEASED(ts, self) {
		return NULL
	}

	if MV_C_CONTIGUOUS(self.flags) {
		// Prevent 'self' from being freed if computing len(sep) mutates 'self'
		// in _Py_strhex_with_sep().
		// See: https://github.com/python/cpython/issues/143195.
		atomic.AddInt64(&self.exports, 1)
		ret := _Py_strhex_with_sep(ts, src.Buf[:src.Len], sep, bytes_per_sep)
		atomic.AddInt64(&self.exports, -1)
		return ret
	}

	bytes = PyBytes_FromStringAndSizeNULL(ts, src.Len)
	if bytes.IsNULL() {
		return NULL
	}

	if PyBuffer_ToContiguous(ts, bytesData(bytes), src, src.Len, 'C') < 0 {
		return NULL
	}

	ret = _Py_strhex_with_sep(ts,
		bytesData(bytes),
		sep, bytes_per_sep)

	return ret
}

func memory_repr(ts *ThreadState, _self Value) Value {
	self := _PyMemoryView_CAST(_self)
	if self.flags&_Py_MEMORYVIEW_RELEASED != 0 {
		return PyUnicode_FromFormat(ts, "<released memory at %p>", _self)
	} else {
		return PyUnicode_FromFormat(ts, "<memory at %p>", _self)
	}
}

/**************************************************************************/
/*                          Indexing and slicing                          */
/**************************************************************************/

// lookup_dimension returns the pointer to the item at index of dimension
// dim from ptr, or nil (C's NULL) with IndexError set.
func lookup_dimension(ts *ThreadState, view *Py_buffer, ptr unsafe.Pointer, dim int, index int) unsafe.Pointer {
	var nitems int /* items in the given dimension */

	nitems = view.Shape[dim]
	if index < 0 {
		index += nitems
	}
	if index < 0 || index >= nitems {
		PyErr_Format(ts, PyExc_IndexError,
			"index out of bounds on dimension %d", dim+1)
		return nil
	}

	ptr = unsafe.Add(ptr, view.Strides[dim]*index)

	ptr = ADJUST_PTR(ptr, view.Suboffsets, dim)

	return ptr
}

/* Get the pointer to the item at index. */
func ptr_from_index(ts *ThreadState, view *Py_buffer, index int) unsafe.Pointer {
	ptr := bufStart(view)
	return lookup_dimension(ts, view, ptr, 0, index)
}

/* Get the pointer to the item at tuple. */
func ptr_from_tuple(ts *ThreadState, view *Py_buffer, tup Value) unsafe.Pointer {
	ptr := bufStart(view)
	var dim int
	nindices := PyTuple_GET_SIZE(asTuple(tup))

	if nindices > view.Ndim {
		PyErr_Format(ts, PyExc_TypeError,
			"cannot index %d-dimension view with %zd-element tuple",
			view.Ndim, nindices)
		return nil
	}

	for dim = 0; dim < nindices; dim++ {
		var index int
		index = PyNumber_AsSsize_t(ts, PyTuple_GET_ITEM(asTuple(tup), dim),
			PyExc_IndexError)
		if index == -1 && PyErr_Occurred(ts) != nil {
			return nil
		}
		ptr = lookup_dimension(ts, view, ptr, dim, index)
		if ptr == nil {
			return nil
		}
	}
	return ptr
}

/*
Return the item at index. In a one-dimensional view, this is an object

	with the type specified by view->format. Otherwise, the item is a sub-view.
	The function is used in memory_subscript() and memory_as_sequence.
*/
func memory_item(ts *ThreadState, _self Value, index int) Value {
	self := _PyMemoryView_CAST(_self)
	view := &self.view
	var fmt string

	if CHECK_RELEASED(ts, self) {
		return NULL
	}

	fmt = adjust_fmt(ts, view)
	if fmt == "" {
		return NULL
	}

	if view.Ndim == 0 {
		PyErr_SetString(ts, PyExc_TypeError, "invalid indexing of 0-dim memory")
		return NULL
	}
	if view.Ndim == 1 {
		ptr := ptr_from_index(ts, view, index)
		if ptr == nil {
			return NULL
		}
		return unpack_single(ts, self, ptr, fmt)
	}

	PyErr_SetString(ts, PyExc_NotImplementedError,
		"multi-dimensional sub-views are not implemented")
	return NULL
}

/* Return the item at position *key* (a tuple of indices). */
func memory_item_multi(ts *ThreadState, self *PyMemoryViewObject, tup Value) Value {
	view := &self.view
	var fmt string
	nindices := PyTuple_GET_SIZE(asTuple(tup))
	var ptr unsafe.Pointer

	if CHECK_RELEASED(ts, self) {
		return NULL
	}

	fmt = adjust_fmt(ts, view)
	if fmt == "" {
		return NULL
	}

	if nindices < view.Ndim {
		PyErr_SetString(ts, PyExc_NotImplementedError,
			"sub-views are not implemented")
		return NULL
	}
	ptr = ptr_from_tuple(ts, view, tup)
	if ptr == nil {
		return NULL
	}
	return unpack_single(ts, self, ptr, fmt)
}

// bufAdd is C's (char *)buf + off for the Buf of a view: the memory from
// off on, which goes on to the end of the exporter's memory as buf does.
// off may be negative (a view with a negative stride starts at its last
// item), but buf + off lies inside the exporter's memory.
func bufAdd(buf []byte, off int) []byte {
	return unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(buf)), off)), len(buf)-off)
}

func init_slice(ts *ThreadState, base *Py_buffer, key Value, dim int) int {
	var start, stop, step, slicelength int

	if PySlice_Unpack(ts, key, &start, &stop, &step) < 0 {
		return -1
	}
	slicelength = PySlice_AdjustIndices(base.Shape[dim], &start, &stop, step)

	// orochi: C jumps to the label adjust_buf in the first branch when
	// all suboffsets are negative; Go cannot jump into a block, so the
	// branch is taken when adjust_buf is set.
	adjust_buf := base.Suboffsets == nil || dim == 0
	if !adjust_buf {
		n := dim - 1
		for n >= 0 && base.Suboffsets[n] < 0 {
			n--
		}
		if n < 0 {
			adjust_buf = true /* all suboffsets are negative */
		} else {
			base.Suboffsets[n] = base.Suboffsets[n] + base.Strides[dim]*start
		}
	}
	if adjust_buf {
		// orochi: only for a slice with items (see the top of the file); a
		// view without items may have any strides.
		if slicelength > 0 && base.Len > 0 {
			base.Buf = bufAdd(base.Buf, base.Strides[dim]*start)
		}
	}
	base.Shape[dim] = slicelength
	base.Strides[dim] = base.Strides[dim] * step

	return 0
}

func is_multislice(key Value) bool {
	var size, i int

	if !PyTuple_Check(key) {
		return false
	}
	size = PyTuple_GET_SIZE(asTuple(key))
	if size == 0 {
		return false
	}

	for i = 0; i < size; i++ {
		x := PyTuple_GET_ITEM(asTuple(key), i)
		if !PySlice_Check(x) {
			return false
		}
	}
	return true
}

func is_multiindex(key Value) bool {
	var size, i int

	if !PyTuple_Check(key) {
		return false
	}
	size = PyTuple_GET_SIZE(asTuple(key))
	for i = 0; i < size; i++ {
		x := PyTuple_GET_ITEM(asTuple(key), i)
		if !_PyIndex_Check(x) {
			return false
		}
	}
	return true
}

/*
mv[obj] returns an object holding the data for one element if obj

	fully indexes the memoryview or another memoryview object if it
	does not.

	0-d memoryview objects can be referenced using mv[...] or mv[()]
	but not with anything else.
*/
func memory_subscript(ts *ThreadState, _self Value, key Value) Value {
	self := _PyMemoryView_CAST(_self)
	var view *Py_buffer
	view = &self.view

	if CHECK_RELEASED(ts, self) {
		return NULL
	}

	if view.Ndim == 0 {
		if PyTuple_Check(key) && PyTuple_GET_SIZE(asTuple(key)) == 0 {
			fmt := adjust_fmt(ts, view)
			if fmt == "" {
				return NULL
			}
			return unpack_single(ts, self, bufStart(view), fmt)
		} else if Is(key, Py_Ellipsis) {
			return _self
		} else {
			PyErr_SetString(ts, PyExc_TypeError,
				"invalid indexing of 0-dim memory")
			return NULL
		}
	}

	if key.isSmallInt() && view.Ndim == 1 && view.Format == "B" && view.Suboffsets == nil {
		// orochi: a view of bytes, the usual one.
		i := int(key.smallInt())
		if i < 0 {
			i += view.Shape[0]
		}
		if uint(i) < uint(view.Shape[0]) {
			return MakeInt(int64(*(*byte)(unsafe.Add(bufStart(view), i*view.Strides[0]))))
		}
	}
	if _PyIndex_Check(key) {
		var index int
		index = PyNumber_AsSsize_t(ts, key, PyExc_IndexError)
		if index == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		return memory_item(ts, _self, index)
	} else if PySlice_Check(key) {
		if CHECK_RESTRICTED(ts, self) {
			return NULL
		}
		var sliced *PyMemoryViewObject

		v := mbuf_add_view(ts, self.mbuf, view)
		if v.IsNULL() {
			return NULL
		}
		sliced = _PyMemoryView_CAST(v)

		if init_slice(ts, &sliced.view, key, 0) < 0 {
			// Py_DECREF(sliced) frees it (orochi: see the top of the
			// file).
			memory_dealloc(ts, v)
			return NULL
		}
		init_len(&sliced.view)
		init_flags(sliced)

		return v
	} else if is_multiindex(key) {
		return memory_item_multi(ts, self, key)
	} else if is_multislice(key) {
		PyErr_SetString(ts, PyExc_NotImplementedError,
			"multi-dimensional slicing is not implemented")
		return NULL
	}

	PyErr_SetString(ts, PyExc_TypeError, "memoryview: invalid slice key")
	return NULL
}

func memory_ass_sub(ts *ThreadState, _self Value, key Value, value Value) int {
	self := _PyMemoryView_CAST(_self)
	view := &self.view
	var src Py_buffer
	var fmt string
	var ptr unsafe.Pointer

	if CHECK_RELEASED_INT(ts, self) {
		return -1
	}

	fmt = adjust_fmt(ts, view)
	if fmt == "" {
		return -1
	}

	if view.Readonly != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "cannot modify read-only memory")
		return -1
	}
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "cannot delete memory")
		return -1
	}
	if view.Ndim == 0 {
		if Is(key, Py_Ellipsis) ||
			(PyTuple_Check(key) && PyTuple_GET_SIZE(asTuple(key)) == 0) {
			ptr = bufStart(view)
			return pack_single(ts, self, ptr, value, fmt)
		} else {
			PyErr_SetString(ts, PyExc_TypeError,
				"invalid indexing of 0-dim memory")
			return -1
		}
	}

	if _PyIndex_Check(key) {
		var index int
		if 1 < view.Ndim {
			PyErr_SetString(ts, PyExc_NotImplementedError,
				"sub-views are not implemented")
			return -1
		}
		index = PyNumber_AsSsize_t(ts, key, PyExc_IndexError)
		if index == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		ptr = ptr_from_index(ts, view, index)
		if ptr == nil {
			return -1
		}
		return pack_single(ts, self, ptr, value, fmt)
	}
	/* one-dimensional: fast path */
	if PySlice_Check(key) && view.Ndim == 1 {
		var dest Py_buffer /* sliced view */
		var arrays [3]int
		ret := -1

		/* rvalue must be an exporter */
		if PyObject_GetBuffer(ts, value, &src, PyBUF_FULL_RO) < 0 {
			return ret
		}

		dest = *view
		dest.Shape = arrays[0:1:1]
		dest.Shape[0] = view.Shape[0]
		dest.Strides = arrays[1:2:2]
		dest.Strides[0] = view.Strides[0]
		if view.Suboffsets != nil {
			dest.Suboffsets = arrays[2:3:3]
			dest.Suboffsets[0] = view.Suboffsets[0]
		}

		if init_slice(ts, &dest, key, 0) < 0 {
			goto end_block
		}
		dest.Len = dest.Shape[0] * dest.Itemsize

		ret = copy_single(ts, self, &dest, &src)

	end_block:
		PyBuffer_Release(ts, &src)
		return ret
	}
	if is_multiindex(key) {
		var ptr unsafe.Pointer
		if PyTuple_GET_SIZE(asTuple(key)) < view.Ndim {
			PyErr_SetString(ts, PyExc_NotImplementedError,
				"sub-views are not implemented")
			return -1
		}
		ptr = ptr_from_tuple(ts, view, key)
		if ptr == nil {
			return -1
		}
		return pack_single(ts, self, ptr, value, fmt)
	}
	if PySlice_Check(key) || is_multislice(key) {
		/* Call memory_subscript() to produce a sliced lvalue, then copy
		   rvalue into lvalue. This is already implemented in _testbuffer.c. */
		PyErr_SetString(ts, PyExc_NotImplementedError,
			"memoryview slice assignments are currently restricted "+
				"to ndim = 1")
		return -1
	}

	PyErr_SetString(ts, PyExc_TypeError, "memoryview: invalid slice key")
	return -1
}

func memory_length(ts *ThreadState, _self Value) int {
	self := _PyMemoryView_CAST(_self)
	if CHECK_RELEASED_INT(ts, self) {
		return -1
	}
	if self.view.Ndim == 0 {
		PyErr_SetString(ts, PyExc_TypeError, "0-dim memory has no length")
		return -1
	}
	return self.view.Shape[0]
}

/* As mapping, as sequence: memory_as_mapping (memory_length,
   memory_subscript, memory_ass_sub) and memory_as_sequence (memory_length,
   memory_item) are set in PyMemoryView_Type. */

/****************************************************************************/
/*                              Counting                                    */
/****************************************************************************/

/*[clinic input]
memoryview.count

    value: object
    /

Count the number of occurrences of a value.
[clinic start generated code]*/

func memoryview_count_impl(ts *ThreadState, self *PyMemoryViewObject, value Value) Value {
	iter := PyObject_GetIter(ts, valueOf(self))
	if iter.IsNULL() {
		return NULL
	}

	count := 0
	var item Value
	for PyIter_NextItem(ts, iter, &item) != 0 {
		if item.IsNULL() {
			return NULL
		}
		if Is(item, value) && !item.isInlineFloat() {
			count++ // no overflow since count <= len(mv) <= PY_SSIZE_T_MAX
			continue
		}
		contained := richCompareNewItem(ts, item, value)
		if contained > 0 { // more likely than 'contained < 0'
			count++ // no overflow since count <= len(mv) <= PY_SSIZE_T_MAX
		} else if contained < 0 {
			return NULL
		}
	}
	return PyLong_FromSsize_t(count)
}

/**************************************************************************/
/*                             Lookup                                     */
/**************************************************************************/

/*[clinic input]
memoryview.index

    value: object
    start: slice_index(accept={int}) = 0
    stop: slice_index(accept={int}, c_default="PY_SSIZE_T_MAX") = sys.maxsize
    /

Return the index of the first occurrence of a value.

Raises ValueError if the value is not present.
[clinic start generated code]*/

func memoryview_index_impl(ts *ThreadState, self *PyMemoryViewObject, value Value,
	start int, stop int) Value {
	view := &self.view
	if CHECK_RELEASED(ts, self) {
		return NULL
	}

	if view.Ndim == 0 {
		PyErr_SetString(ts, PyExc_TypeError, "invalid lookup on 0-dim memory")
		return NULL
	}

	if view.Ndim == 1 {
		n := view.Shape[0]

		if start < 0 {
			start = max(start+n, 0)
		}

		if stop < 0 {
			stop = max(stop+n, 0)
		}

		stop = min(stop, n)

		start = min(start, stop)

		obj := valueOf(self)
		for index := start; index < stop; index++ {
			// Note: while memoryviews can be mutated during iterations
			// when calling the == operator, their shape cannot. As such,
			// it is safe to assume that the index remains valid for the
			// entire loop.

			item := memory_item(ts, obj, index)
			if item.IsNULL() {
				return NULL
			}
			if Is(item, value) && !item.isInlineFloat() {
				return PyLong_FromSsize_t(index)
			}
			contained := richCompareNewItem(ts, item, value)
			if contained > 0 { // more likely than 'contained < 0'
				return PyLong_FromSsize_t(index)
			} else if contained < 0 {
				return NULL
			}
		}

		PyErr_SetString(ts, PyExc_ValueError, "memoryview.index(x): x not found")
		return NULL
	}

	PyErr_SetString(ts, PyExc_NotImplementedError,
		"multi-dimensional lookup is not implemented")
	return NULL

}

/**************************************************************************/
/*                             Comparisons                                */
/**************************************************************************/

const (
	MV_COMPARE_EX       = -1 /* exception */
	MV_COMPARE_NOT_IMPL = -2 /* not implemented */
)

/* Translate a StructError to "not equal". Preserve other exceptions. */
func fix_struct_error_int(ts *ThreadState) int {
	/* XXX Cannot get at StructError directly? */
	if PyErr_ExceptionMatches(ts, PyExc_ImportError) ||
		PyErr_ExceptionMatches(ts, PyExc_MemoryError) {
		return MV_COMPARE_EX
	}
	/* StructError: invalid or unknown format -> not equal */
	PyErr_Clear(ts)
	return 0
}

/* Unpack and compare single items of p and q using the struct module. */
func struct_unpack_cmp(ts *ThreadState, p, q unsafe.Pointer,
	unpack_p, unpack_q *unpacker) int {
	var v, w Value
	var ret int

	/* At this point any exception from the struct module should not be
	   StructError, since both formats have been accepted already. */
	v = struct_unpack_single(ts, p, unpack_p)
	if v.IsNULL() {
		return MV_COMPARE_EX
	}

	w = struct_unpack_single(ts, q, unpack_q)
	if w.IsNULL() {
		return MV_COMPARE_EX
	}
	// orochi: the items of the tuple v are new objects, so in C a NaN there
	// is not identical to the NaN of w, and not equal. A float is a value
	// here, and two NaNs with the same bits are identical.
	if tuple_has_nan(v) {
		return 0
	}

	/* MV_COMPARE_EX == -1: exceptions are preserved */
	ret = richCompareNewItem(ts, v, w)

	return ret
}

// tuple_has_nan reports whether v is a tuple with a NaN.
func tuple_has_nan(v Value) bool {
	if !PyTuple_Check(v) {
		return false
	}
	for _, item := range asTuple(v).ObItem {
		if PyFloat_CheckExact(item) && math.IsNaN(PyFloat_AS_DOUBLE(item)) {
			return true
		}
	}
	return false
}

/* Unpack and compare single items of p and q. If both p and q have the same
   single element native format, the comparison uses a fast path (gcc creates
   a jump table and converts memcpy into simple assignments on x86/x64).

   Otherwise, the comparison is delegated to the struct module, which is
   30-60x slower. */

// CMP_SINGLE reports whether the values of type T at p and q are equal.
// orochi: C's macro sets equal.
func CMP_SINGLE[T comparable](p, q unsafe.Pointer) bool {
	x := UNPACK_SINGLE[T](p)
	y := UNPACK_SINGLE[T](q)
	return x == y
}

func unpack_cmp(ts *ThreadState, p, q unsafe.Pointer, fmt string,
	unpack_p, unpack_q *unpacker) int {
	switch fmt[0] {

	/* signed integers and fast path for 'B' */
	case 'B':
		return b2i(*(*uint8)(p) == *(*uint8)(q))
	case 'b':
		return b2i(*(*int8)(p) == *(*int8)(q))
	case 'h':
		return b2i(CMP_SINGLE[int16](p, q))
	case 'i':
		return b2i(CMP_SINGLE[int32](p, q))
	case 'l':
		// orochi: a long of memory_SIZEOF_LONG bytes (see the top of the
		// file).
		if memory_SIZEOF_LONG == 4 {
			return b2i(CMP_SINGLE[int32](p, q))
		}
		return b2i(CMP_SINGLE[int64](p, q))

	/* boolean */
	case '?':
		return b2i(UNPACK_TO_BOOL(p) == UNPACK_TO_BOOL(q))

	/* unsigned integers */
	case 'H':
		return b2i(CMP_SINGLE[uint16](p, q))
	case 'I':
		return b2i(CMP_SINGLE[uint32](p, q))
	case 'L':
		// orochi: a long of memory_SIZEOF_LONG bytes (see the top of the
		// file).
		if memory_SIZEOF_LONG == 4 {
			return b2i(CMP_SINGLE[uint32](p, q))
		}
		return b2i(CMP_SINGLE[uint64](p, q))

	/* native 64-bit */
	case 'q':
		return b2i(CMP_SINGLE[int64](p, q))
	case 'Q':
		return b2i(CMP_SINGLE[uint64](p, q))

	/* ssize_t and size_t */
	case 'n':
		return b2i(CMP_SINGLE[int](p, q))
	case 'N':
		return b2i(CMP_SINGLE[uint](p, q))

	/* floats */
	/* XXX DBL_EPSILON? */
	case 'f':
		return b2i(CMP_SINGLE[float32](p, q))
	case 'd':
		return b2i(CMP_SINGLE[float64](p, q))
	case 'e':
		{
			endian := PY_LITTLE_ENDIAN // #if PY_LITTLE_ENDIAN: 1, else 0
			/* Note: PyFloat_Unpack2 should never fail */
			u := PyFloat_Unpack2(memSlice(p, 2), endian)
			v := PyFloat_Unpack2(memSlice(q, 2), endian)
			return b2i(u == v)
		}

	/* complexes */
	case 'Z':
		switch fmt[1] {
		case 'f':
			var x, y [2]float32
			copy(memSlice(unsafe.Pointer(&x[0]), 8), memSlice(p, 8))
			copy(memSlice(unsafe.Pointer(&y[0]), 8), memSlice(q, 8))
			return b2i(x[0] == y[0] && x[1] == y[1])
		case 'd':
			var x, y [2]float64
			copy(memSlice(unsafe.Pointer(&x[0]), 16), memSlice(p, 16))
			copy(memSlice(unsafe.Pointer(&y[0]), 16), memSlice(q, 16))
			return b2i(x[0] == y[0] && x[1] == y[1])
		}
		return MV_COMPARE_EX // orochi: C's break ends in NOT REACHED

	/* bytes object */
	case 'c':
		return b2i(*(*byte)(p) == *(*byte)(q))

	/* pointer */
	case 'P':
		return b2i(CMP_SINGLE[uintptr](p, q))

	/* use the struct module */
	case '_':
		return struct_unpack_cmp(ts, p, q, unpack_p, unpack_q)
	}

	/* NOT REACHED */
	PyErr_SetString(ts, PyExc_RuntimeError,
		"memoryview: internal error in richcompare")
	return MV_COMPARE_EX
}

/* Base case for recursive array comparisons. Assumption: ndim == 1. */

// orochi: the pointers of the items are computed from p and q (see the
// top of the file).
func cmp_base(ts *ThreadState, p, q unsafe.Pointer, shape []int,
	pstrides []int, psuboffsets []int,
	qstrides []int, qsuboffsets []int,
	fmt string, unpack_p, unpack_q *unpacker) int {
	var i int
	var equal int

	for i = 0; i < shape[0]; i++ {
		xp := ADJUST_PTR(unsafe.Add(p, i*pstrides[0]), psuboffsets, 0)
		xq := ADJUST_PTR(unsafe.Add(q, i*qstrides[0]), qsuboffsets, 0)
		equal = unpack_cmp(ts, xp, xq, fmt, unpack_p, unpack_q)
		if equal <= 0 {
			return equal
		}
	}

	return 1
}

/* Recursively compare two multi-dimensional arrays that have the same
   logical structure. Assumption: ndim >= 1. */

// orochi: the pointers of the items are computed from p and q (see the
// top of the file).
func cmp_rec(ts *ThreadState, p, q unsafe.Pointer,
	ndim int, shape []int,
	pstrides []int, psuboffsets []int,
	qstrides []int, qsuboffsets []int,
	fmt string, unpack_p, unpack_q *unpacker) int {
	var i int
	var equal int

	if ndim == 1 {
		return cmp_base(ts, p, q, shape,
			pstrides, psuboffsets,
			qstrides, qsuboffsets,
			fmt, unpack_p, unpack_q)
	}

	var psub, qsub []int // psuboffsets ? psuboffsets+1 : NULL, ...
	if psuboffsets != nil {
		psub = psuboffsets[1:]
	}
	if qsuboffsets != nil {
		qsub = qsuboffsets[1:]
	}
	for i = 0; i < shape[0]; i++ {
		xp := ADJUST_PTR(unsafe.Add(p, i*pstrides[0]), psuboffsets, 0)
		xq := ADJUST_PTR(unsafe.Add(q, i*qstrides[0]), qsuboffsets, 0)
		equal = cmp_rec(ts, xp, xq, ndim-1, shape[1:],
			pstrides[1:], psub,
			qstrides[1:], qsub,
			fmt, unpack_p, unpack_q)
		if equal <= 0 {
			return equal
		}
	}

	return 1
}

// memory_hold_view adds n to the exports of v, if it is a memoryview: its
// release() raises BufferError while it has any.
func memory_hold_view(v Value, n int64) {
	if PyMemoryView_Check(v) {
		atomic.AddInt64(&_PyMemoryView_CAST(v).exports, n)
	}
}

func memory_richcompare(ts *ThreadState, v, w Value, op int) Value {
	var res Value
	var wbuf Py_buffer
	var vv *Py_buffer
	var ww *Py_buffer      // NULL
	var unpack_v *unpacker // NULL
	var unpack_w *unpacker // NULL
	var vfmt, wfmt string
	held := false
	equal := MV_COMPARE_NOT_IMPL

	if op != Py_EQ && op != Py_NE {
		goto result /* Py_NotImplemented */
	}

	if BASE_INACCESSIBLE(_PyMemoryView_CAST(v)) {
		equal = b2i(Is(v, w))
		goto result
	}
	vv = VIEW_ADDR(_PyMemoryView_CAST(v))

	// For formats supported by the struct module a memoryview is equal to
	// itself: there is no need to compare individual values.
	// This is not true for float values since they can be NaN, and NaN
	// is not equal to itself.  So only use this optimization on format known to
	// not use floats.
	if Is(v, w) {
		if format := vv.Format; format != "" {
			if format[0] == '@' {
				format = format[1:]
			}
			// Include only formats known by struct, exclude float formats
			// "d" (double), "f" (float) and "e" (16-bit float).
			// Do not optimize "P" format.
			if len(format) == 1 && strings.IndexByte("bBchHiIlLnNqQ?", format[0]) >= 0 {
				equal = 1
				goto result
			}
		}
	}

	if PyMemoryView_Check(w) {
		if BASE_INACCESSIBLE(_PyMemoryView_CAST(w)) {
			equal = b2i(Is(v, w))
			goto result
		}
		ww = VIEW_ADDR(_PyMemoryView_CAST(w))
	} else {
		// orochi: w's __buffer__ could release v, and C would then read
		// memory that v's exporter has freed. release() raises BufferError
		// meanwhile, as it does during hash().
		atomic.AddInt64(&_PyMemoryView_CAST(v).exports, 1)
		ret := PyObject_GetBuffer(ts, w, &wbuf, PyBUF_FULL_RO)
		atomic.AddInt64(&_PyMemoryView_CAST(v).exports, -1)
		if ret < 0 {
			PyErr_Clear(ts)
			goto result /* Py_NotImplemented */
		}
		ww = &wbuf
	}

	if !equiv_shape(vv, ww) {
		PyErr_Clear(ts)
		equal = 0
		goto result
	}

	/* Use fast unpacking for identical primitive C type formats. */
	if get_native_fmtchar(&vfmt, vv.Format) < 0 {
		vfmt = "_"
	}
	if get_native_fmtchar(&wfmt, ww.Format) < 0 {
		wfmt = "_"
	}
	if vfmt == "_" || wfmt == "_" || vfmt != wfmt {
		/* Use struct module unpacking. NOTE: Even for equal format strings,
		   memcmp() cannot be used for item comparison since it would give
		   incorrect results in the case of NaNs or uninitialized padding
		   bytes. */
		vfmt = "_"
		// orochi: a class that replaced struct.Struct could release the
		// views, too.
		held = true
		memory_hold_view(v, 1)
		memory_hold_view(w, 1)
		unpack_v = struct_get_unpacker(ts, vv.Format, vv.Itemsize)
		if unpack_v == nil {
			equal = fix_struct_error_int(ts)
			goto result
		}
		unpack_w = struct_get_unpacker(ts, ww.Format, ww.Itemsize)
		if unpack_w == nil {
			equal = fix_struct_error_int(ts)
			goto result
		}
	}

	if vv.Ndim == 0 {
		equal = unpack_cmp(ts, bufStart(vv), bufStart(ww),
			vfmt, unpack_v, unpack_w)
	} else if vv.Ndim == 1 {
		equal = cmp_base(ts, bufStart(vv), bufStart(ww), vv.Shape,
			vv.Strides, vv.Suboffsets,
			ww.Strides, ww.Suboffsets,
			vfmt, unpack_v, unpack_w)
	} else {
		equal = cmp_rec(ts, bufStart(vv), bufStart(ww), vv.Ndim, vv.Shape,
			vv.Strides, vv.Suboffsets,
			ww.Strides, ww.Suboffsets,
			vfmt, unpack_v, unpack_w)
	}

result:
	if held {
		memory_hold_view(v, -1)
		memory_hold_view(w, -1)
	}
	if equal < 0 {
		if equal == MV_COMPARE_NOT_IMPL {
			res = Py_NotImplemented
		} else { /* exception */
			res = NULL
		}
	} else if (equal != 0 && op == Py_EQ) || (equal == 0 && op == Py_NE) {
		res = Py_True
	} else {
		res = Py_False
	}

	if ww == &wbuf {
		PyBuffer_Release(ts, ww)
	}

	return res
}

/**************************************************************************/
/*                                Hash                                    */
/**************************************************************************/

func memory_hash(ts *ThreadState, _self Value) Py_hash_t {
	self := _PyMemoryView_CAST(_self)
	if self.hash == -1 {
		view := &self.view
		mem := view.Buf
		var ret int
		var fmt string

		if CHECK_RELEASED_INT(ts, self) {
			return -1
		}

		if view.Readonly == 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"cannot hash writable memoryview object")
			return -1
		}
		ret = get_native_fmtchar(&fmt, view.Format)
		if ret < 0 || !IS_BYTE_FORMAT(fmt) {
			PyErr_SetString(ts, PyExc_ValueError,
				"memoryview: hashing is restricted to formats 'B', 'b' or 'c'")
			return -1
		}
		if !view.Obj.IsNULL() {
			// Prevent 'self' from being freed when computing the item's hash.
			// See https://github.com/python/cpython/issues/142664.
			atomic.AddInt64(&self.exports, 1)
			h := PyObject_Hash(ts, view.Obj)
			atomic.AddInt64(&self.exports, -1)
			if h == -1 {
				/* Keep the original error message */
				return -1
			}
		}

		if !MV_C_CONTIGUOUS(self.flags) {
			mem = make([]byte, view.Len)
			if buffer_to_contiguous(ts, mem, view, 'C') < 0 {
				return -1
			}
		}

		/* Can't fail */
		// orochi: Py_HashBuffer takes the bytes as a string, which only
		// lives for the call.
		self.hash = Py_HashBuffer(&_Py_HashSecret, unsafe.String(unsafe.SliceData(mem), view.Len))
	}

	return self.hash
}

/**************************************************************************/
/*                                 getters                                */
/**************************************************************************/

func _IntTupleFromSsizet(len int, vals []int) Value {
	var i int
	var o Value
	var intTuple *TupleObject

	if vals == nil {
		return PyTuple_New(0).value()
	}

	intTuple = PyTuple_New(len)
	for i = 0; i < len; i++ {
		o = PyLong_FromSsize_t(vals[i])
		PyTuple_SET_ITEM(intTuple, i, o)
	}
	return intTuple.value()
}

func memory_obj_get(ts *ThreadState, _self Value, closure any) Value {
	self := _PyMemoryView_CAST(_self)
	view := &self.view

	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	if view.Obj.IsNULL() {
		return Py_None
	}
	return view.Obj
}

func memory_nbytes_get(ts *ThreadState, _self Value, closure any) Value {
	self := _PyMemoryView_CAST(_self)
	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	return PyLong_FromSsize_t(self.view.Len)
}

func memory_format_get(ts *ThreadState, _self Value, closure any) Value {
	self := _PyMemoryView_CAST(_self)
	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	return PyUnicode_FromString(self.view.Format)
}

func memory_itemsize_get(ts *ThreadState, _self Value, closure any) Value {
	self := _PyMemoryView_CAST(_self)
	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	return PyLong_FromSsize_t(self.view.Itemsize)
}

func memory_shape_get(ts *ThreadState, _self Value, closure any) Value {
	self := _PyMemoryView_CAST(_self)
	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	return _IntTupleFromSsizet(self.view.Ndim, self.view.Shape)
}

func memory_strides_get(ts *ThreadState, _self Value, closure any) Value {
	self := _PyMemoryView_CAST(_self)
	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	return _IntTupleFromSsizet(self.view.Ndim, self.view.Strides)
}

func memory_suboffsets_get(ts *ThreadState, _self Value, closure any) Value {
	self := _PyMemoryView_CAST(_self)
	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	return _IntTupleFromSsizet(self.view.Ndim, self.view.Suboffsets)
}

func memory_readonly_get(ts *ThreadState, _self Value, closure any) Value {
	self := _PyMemoryView_CAST(_self)
	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	return PyBool_FromLong(self.view.Readonly != 0)
}

func memory_ndim_get(ts *ThreadState, _self Value, closure any) Value {
	self := _PyMemoryView_CAST(_self)
	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	return PyLong_FromLong(int64(self.view.Ndim))
}

func memory_c_contiguous(ts *ThreadState, _self Value, closure any) Value {
	self := _PyMemoryView_CAST(_self)
	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	return PyBool_FromLong(MV_C_CONTIGUOUS(self.flags))
}

func memory_f_contiguous(ts *ThreadState, _self Value, closure any) Value {
	self := _PyMemoryView_CAST(_self)
	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	return PyBool_FromLong(MV_F_CONTIGUOUS(self.flags))
}

func memory_contiguous(ts *ThreadState, _self Value, closure any) Value {
	self := _PyMemoryView_CAST(_self)
	if CHECK_RELEASED(ts, self) {
		return NULL
	}
	return PyBool_FromLong(MV_ANY_CONTIGUOUS(self.flags))
}

const memory_obj_doc = "The underlying object of the memoryview."
const memory_nbytes_doc = "The amount of space in bytes that the array would use in\n" +
	" a contiguous representation."
const memory_readonly_doc = "A bool indicating whether the memory is read only."
const memory_itemsize_doc = "The size in bytes of each element of the memoryview."
const memory_format_doc = "A string containing the format (in struct module style)\n" +
	" for each element in the view."
const memory_ndim_doc = "An integer indicating how many dimensions of a multi-dimensional\n" +
	" array the memory represents."
const memory_shape_doc = "A tuple of ndim integers giving the shape of the memory\n" +
	" as an N-dimensional array."
const memory_strides_doc = "A tuple of ndim integers giving the size in bytes to access\n" +
	" each element for each dimension of the array."
const memory_suboffsets_doc = "A tuple of integers used internally for PIL-style arrays."
const memory_c_contiguous_doc = "A bool indicating whether the memory is C contiguous."
const memory_f_contiguous_doc = "A bool indicating whether the memory is Fortran contiguous."
const memory_contiguous_doc = "A bool indicating whether the memory is contiguous."
const memory_exit_doc = "__exit__($self, /, *exc_info)\n--\n\n" +
	"Release the underlying buffer exposed by the memoryview object."

var memory_getsetlist = []PyGetSetDef{
	{Name: "obj", Get: memory_obj_get, Doc: memory_obj_doc},
	{Name: "nbytes", Get: memory_nbytes_get, Doc: memory_nbytes_doc},
	{Name: "readonly", Get: memory_readonly_get, Doc: memory_readonly_doc},
	{Name: "itemsize", Get: memory_itemsize_get, Doc: memory_itemsize_doc},
	{Name: "format", Get: memory_format_get, Doc: memory_format_doc},
	{Name: "ndim", Get: memory_ndim_get, Doc: memory_ndim_doc},
	{Name: "shape", Get: memory_shape_get, Doc: memory_shape_doc},
	{Name: "strides", Get: memory_strides_get, Doc: memory_strides_doc},
	{Name: "suboffsets", Get: memory_suboffsets_get, Doc: memory_suboffsets_doc},
	{Name: "c_contiguous", Get: memory_c_contiguous, Doc: memory_c_contiguous_doc},
	{Name: "f_contiguous", Get: memory_f_contiguous, Doc: memory_f_contiguous_doc},
	{Name: "contiguous", Get: memory_contiguous, Doc: memory_contiguous_doc},
}

var memory_methods = []PyMethodDef{
	MEMORYVIEW_RELEASE_METHODDEF,
	MEMORYVIEW_TOBYTES_METHODDEF,
	MEMORYVIEW_HEX_METHODDEF,
	MEMORYVIEW_TOLIST_METHODDEF,
	MEMORYVIEW_CAST_METHODDEF,
	MEMORYVIEW_TOREADONLY_METHODDEF,
	MEMORYVIEW__FROM_FLAGS_METHODDEF,
	MEMORYVIEW_COUNT_METHODDEF,
	MEMORYVIEW_INDEX_METHODDEF,
	{MlName: "__enter__", MlMeth: methNoargs(memory_enter), MlFlags: METH_NOARGS},
	{MlName: "__exit__", MlMeth: methVarargs(memory_exit), MlFlags: METH_VARARGS, MlDoc: memory_exit_doc},
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
		MlDoc: "memoryviews are generic over the type of their underlying data"},
}

/**************************************************************************/
/*                          Memoryview Iterator                           */
/**************************************************************************/

// _PyMemoryIter_Type is the type of iter(memoryview).
var _PyMemoryIter_Type TypeObject

type memoryiterobject struct {
	Object
	itIndex  int
	itSeq    *PyMemoryViewObject // Set to NULL when iterator is exhausted
	itLength int
	itFmt    string
}

func memoryiter_next(ts *ThreadState, self Value) Value {
	it := cast[memoryiterobject](self.O)
	var seq *PyMemoryViewObject
	seq = it.itSeq
	if seq == nil {
		return NULL
	}

	if it.itIndex < it.itLength {
		if CHECK_RELEASED(ts, seq) {
			return NULL
		}
		view := &seq.view
		ptr := bufStart(&seq.view)

		ptr = unsafe.Add(ptr, view.Strides[0]*it.itIndex)
		it.itIndex++
		ptr = ADJUST_PTR(ptr, view.Suboffsets, 0)
		if ptr == nil {
			return NULL
		}
		return unpack_single(ts, seq, ptr, it.itFmt)
	}

	it.itSeq = nil
	return NULL
}

func memory_iter(ts *ThreadState, seq Value) Value {
	if !PyMemoryView_Check(seq) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if CHECK_RELEASED(ts, _PyMemoryView_CAST(seq)) {
		return NULL
	}
	obj := _PyMemoryView_CAST(seq)
	ndims := obj.view.Ndim
	if ndims == 0 {
		PyErr_SetString(ts, PyExc_TypeError, "invalid indexing of 0-dim memory")
		return NULL
	}
	if ndims != 1 {
		PyErr_SetString(ts, PyExc_NotImplementedError,
			"multi-dimensional sub-views are not implemented")
		return NULL
	}

	fmt := adjust_fmt(ts, &obj.view)
	if fmt == "" {
		return NULL
	}

	var it *memoryiterobject
	it = &memoryiterobject{Object: Object{ObType: &_PyMemoryIter_Type}}
	it.itFmt = fmt
	it.itLength = memory_length(ts, seq)
	it.itIndex = 0
	it.itSeq = obj
	return valueOf(it)
}

var memoryView_slots = TypeSlots{
	PySequenceMethods: PySequenceMethods{ // memory_as_sequence
		SqLength: memory_length,
		SqItem:   memory_item,
	},
	PyMappingMethods: PyMappingMethods{ // memory_as_mapping
		MpLength:       memory_length,
		MpSubscript:    memory_subscript,
		MpAssSubscript: memory_ass_sub,
	},
	PyBufferProcs: PyBufferProcs{ // memory_as_buffer
		BfGetbuffer:     memory_getbuf,
		BfReleasebuffer: memory_releasebuf,
	},
}

func init() {
	_PyManagedBuffer_Type = TypeObject{
		TpName:      "managedbuffer",
		TpBasicsize: 112, // sizeof(_PyManagedBufferObject) of a 64-bit build
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		layout:      layoutOf[_PyManagedBufferObject](0),
	}
	registerStaticType(&_PyManagedBuffer_Type)

	_PyMemoryIter_Type = TypeObject{
		holdsExport: true,
		TpName:      "memory_iterator",
		TpBasicsize: 48, // sizeof(memoryiterobject) of a 64-bit build
		// methods
		TpGetattro: PyObject_GenericGetAttr,
		TpFlags:    Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:     PyObject_SelfIter,
		TpIternext: memoryiter_next,
		layout:     layoutOf[memoryiterobject](0),
	}
	registerStaticType(&_PyMemoryIter_Type)

	PyMemoryView_Type = TypeObject{
		holdsExport: true,
		TpName:      "memoryview",
		TpBasicsize: 144, // offsetof(PyMemoryViewObject, ob_array) of a 64-bit build
		TpItemsize:  8,   // sizeof(Py_ssize_t)
		TpRepr:      memory_repr,
		TypeSlots:   &memoryView_slots,
		TpHash:      memory_hash,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_SEQUENCE,
		TpDoc:            memoryview__doc__,
		TpRichcompare:    memory_richcompare,
		TpWeaklistoffset: 136, // offsetof(PyMemoryViewObject, weakreflist) of a 64-bit build
		TpIter:           memory_iter,
		TpMethods:        memory_methods,
		TpGetset:         memory_getsetlist,
		TpNew:            memoryview,
		TpVectorcall:     memoryview_vectorcall,
		layout:           layoutOfWeak(0, func(o *PyMemoryViewObject) **weakrefList { return &o.weakreflist }),
	}
	registerStaticType(&PyMemoryView_Type)
	memoryview_register_exporter(memory_releasebuf, func(obj *Object) *memoryview_exports {
		return &cast[PyMemoryViewObject](obj).holders
	}, func(obj *Object) *memoryview_counters {
		return nil
	})
}

/* --- Objects/clinic/memoryobject.c.h ----------------------------------- */

const memoryview__doc__ = "memoryview(object)\n" +
	"--\n" +
	"\n" +
	"Create a new memoryview object which references the given object."

var memoryview__parser = _PyArg_Parser{keywords: []string{"object"}, fname: "memoryview"}

// memoryview_vectorcall is memoryview(object) without the argument
// tuple of tp_new: the single positional argument reaches memoryview_impl
// directly; anything else repacks and takes the slow path.
func memoryview_vectorcall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if len(args) == 1 && (kwnames == nil || len(kwnames.ObItem) == 0) {
		return memoryview_impl(ts, asType(callable), args[0])
	}
	return callTupleDict(ts, type_call, callable, args, kwnames)
}

func memoryview(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var return_value Value
	var argsbuf [1]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	var object Value

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &memoryview__parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	object = fastargs[0]
	return_value = memoryview_impl(ts, type_, object)

exit:
	return return_value
}

const memoryview__from_flags__doc__ = "_from_flags($type, /, object, flags)\n" +
	"--\n" +
	"\n" +
	"Create a new memoryview object which references the given object."

var memoryview__from_flags__parser = _PyArg_Parser{keywords: []string{"object", "flags"}, fname: "_from_flags"}

func memoryview__from_flags(ts *ThreadState, type_ Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var argsbuf [2]Value
	var object Value
	var flags int

	if !_PyArg_UnpackKeywordsTo(ts, &memoryview__from_flags__parser, args, nargs, nil, kwnames,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0, &argsbuf[0], &argsbuf[1]) {
		goto exit
	}
	object = argsbuf[0]
	flags = PyLong_AsInt(ts, argsbuf[1])
	if flags == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = memoryview__from_flags_impl(ts, asType(type_), object, flags)

exit:
	return return_value
}

const memoryview_release__doc__ = "release($self, /)\n" +
	"--\n" +
	"\n" +
	"Release the underlying buffer exposed by the memoryview object."

func memoryview_release(ts *ThreadState, self Value) Value {
	return memoryview_release_impl(ts, _PyMemoryView_CAST(self))
}

const memoryview_cast__doc__ = "cast($self, /, format, shape=<unrepresentable>)\n" +
	"--\n" +
	"\n" +
	"Cast a memoryview to a new format or shape."

var memoryview_cast__parser = _PyArg_Parser{keywords: []string{"format", "shape"}, fname: "cast"}

func memoryview_cast(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var format Value
	var shape Value

	if !_PyArg_UnpackKeywordsTo(ts, &memoryview_cast__parser, args, nargs, nil, kwnames,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0, &argsbuf[0], &argsbuf[1]) {
		goto exit
	}
	if !PyUnicode_Check(argsbuf[0]) {
		_PyArg_BadArgument(ts, "cast", "argument 'format'", "str", argsbuf[0])
		goto exit
	}
	format = argsbuf[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	shape = argsbuf[1]
skip_optional_pos:
	return_value = memoryview_cast_impl(ts, _PyMemoryView_CAST(self), format, shape)

exit:
	return return_value
}

const memoryview_toreadonly__doc__ = "toreadonly($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a readonly version of the memoryview."

func memoryview_toreadonly(ts *ThreadState, self Value) Value {
	return memoryview_toreadonly_impl(ts, _PyMemoryView_CAST(self))
}

const memoryview_tolist__doc__ = "tolist($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the data in the buffer as a list of elements."

func memoryview_tolist(ts *ThreadState, self Value) Value {
	return memoryview_tolist_impl(ts, _PyMemoryView_CAST(self))
}

const memoryview_tobytes__doc__ = "tobytes($self, /, order='C')\n" +
	"--\n" +
	"\n" +
	"Return the data in the buffer as a byte string.\n" +
	"\n" +
	"Order can be {'C', 'F', 'A'}.  When order is 'C' or 'F', the data of\n" +
	"the original array is converted to C or Fortran order.  For\n" +
	"contiguous views, 'A' returns an exact copy of the physical memory.\n" +
	"In particular, in-memory Fortran order is preserved.  For\n" +
	"non-contiguous views, the data is converted to C first.  order=None\n" +
	"is the same as order='C'."

var memoryview_tobytes__parser = _PyArg_Parser{keywords: []string{"order"}, fname: "tobytes"}

func memoryview_tobytes(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	if nargs == 0 && (kwnames == nil || len(kwnames.ObItem) == 0) {
		return memoryview_tobytes_impl(ts, _PyMemoryView_CAST(self), cstring{})
	}
	var argsbuf [1]Value
	noptargs := len(args) - 0 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	var order cstring         // const char *order = NULL;

	if !_PyArg_UnpackKeywordsTo(ts, &memoryview_tobytes__parser, args, nargs, nil, kwnames,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0, &argsbuf[0]) {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if Is(argsbuf[0], Py_None) {
		order = cstring{}
	} else if PyUnicode_Check(argsbuf[0]) {
		order_s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(argsbuf[0])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
		if strings.IndexByte(order_s, 0) >= 0 { // strlen(order) != (size_t)order_length
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
		order = cstr(order_s)
	} else {
		_PyArg_BadArgument(ts, "tobytes", "argument 'order'", "str or None", argsbuf[0])
		goto exit
	}
skip_optional_pos:
	return_value = memoryview_tobytes_impl(ts, _PyMemoryView_CAST(self), order)

exit:
	return return_value
}

const memoryview_hex__doc__ = "hex($self, /, sep=<unrepresentable>, bytes_per_sep=1)\n" +
	"--\n" +
	"\n" +
	"Return the data in the buffer as a str of hexadecimal numbers.\n" +
	"\n" +
	"  sep\n" +
	"    An optional single character or byte to separate hex bytes.\n" +
	"  bytes_per_sep\n" +
	"    How many bytes between separators.  Positive values count from\n" +
	"    the right, negative values count from the left.\n" +
	"\n" +
	"Example:\n" +
	">>> value = memoryview(b'\\xb9\\x01\\xef')\n" +
	">>> value.hex()\n" +
	"'b901ef'\n" +
	">>> value.hex(':')\n" +
	"'b9:01:ef'\n" +
	">>> value.hex(':', 2)\n" +
	"'b9:01ef'\n" +
	">>> value.hex(':', -2)\n" +
	"'b901:ef'"

var memoryview_hex__parser = _PyArg_Parser{keywords: []string{"sep", "bytes_per_sep"}, fname: "hex"}

func memoryview_hex(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var argsbuf [2]Value
	noptargs := len(args) - 0 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	var sep Value
	bytes_per_sep := 1

	if !_PyArg_UnpackKeywordsTo(ts, &memoryview_hex__parser, args, nargs, nil, kwnames,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0, &argsbuf[0], &argsbuf[1]) {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !argsbuf[0].IsNULL() {
		sep = argsbuf[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	{
		ival := -1
		if iobj := _PyNumber_Index(ts, argsbuf[1]); !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		bytes_per_sep = ival
	}
skip_optional_pos:
	return_value = memoryview_hex_impl(ts, _PyMemoryView_CAST(self), sep, bytes_per_sep)

exit:
	return return_value
}

const memoryview_count__doc__ = "count($self, value, /)\n" +
	"--\n" +
	"\n" +
	"Count the number of occurrences of a value."

func memoryview_count(ts *ThreadState, self Value, value Value) Value {
	var return_value Value

	return_value = memoryview_count_impl(ts, _PyMemoryView_CAST(self), value)

	return return_value
}

const memoryview_index__doc__ = "index($self, value, start=0, stop=sys.maxsize, /)\n" +
	"--\n" +
	"\n" +
	"Return the index of the first occurrence of a value.\n" +
	"\n" +
	"Raises ValueError if the value is not present."

func memoryview_index(ts *ThreadState, self Value, args []Value) Value {
	var return_value Value
	var value Value
	start := 0
	stop := maxSsize // PY_SSIZE_T_MAX
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "index", nargs, 1, 3) {
		goto exit
	}
	value = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if !_PyEval_SliceIndexNotNone(ts, args[1], &start) {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	if !_PyEval_SliceIndexNotNone(ts, args[2], &stop) {
		goto exit
	}
skip_optional:
	return_value = memoryview_index_impl(ts, _PyMemoryView_CAST(self), value, start, stop)

exit:
	return return_value
}

var (
	MEMORYVIEW__FROM_FLAGS_METHODDEF = PyMethodDef{MlName: "_from_flags",
		MlMeth: methFastcallKw(memoryview__from_flags), MlFlags: METH_FASTCALL | METH_KEYWORDS | METH_CLASS,
		MlDoc: memoryview__from_flags__doc__}
	MEMORYVIEW_RELEASE_METHODDEF = PyMethodDef{MlName: "release",
		MlMeth: methNoargs(memoryview_release), MlFlags: METH_NOARGS,
		MlDoc: memoryview_release__doc__}
	MEMORYVIEW_CAST_METHODDEF = PyMethodDef{MlName: "cast",
		MlMeth: methFastcallKw(memoryview_cast), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: memoryview_cast__doc__}
	MEMORYVIEW_TOREADONLY_METHODDEF = PyMethodDef{MlName: "toreadonly",
		MlMeth: methNoargs(memoryview_toreadonly), MlFlags: METH_NOARGS,
		MlDoc: memoryview_toreadonly__doc__}
	MEMORYVIEW_TOLIST_METHODDEF = PyMethodDef{MlName: "tolist",
		MlMeth: methNoargs(memoryview_tolist), MlFlags: METH_NOARGS,
		MlDoc: memoryview_tolist__doc__}
	MEMORYVIEW_TOBYTES_METHODDEF = PyMethodDef{MlName: "tobytes",
		MlMeth: methFastcallKw(memoryview_tobytes), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: memoryview_tobytes__doc__}
	MEMORYVIEW_HEX_METHODDEF = PyMethodDef{MlName: "hex",
		MlMeth: methFastcallKw(memoryview_hex), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: memoryview_hex__doc__}
	MEMORYVIEW_COUNT_METHODDEF = PyMethodDef{MlName: "count",
		MlMeth: methO(memoryview_count), MlFlags: METH_O,
		MlDoc: memoryview_count__doc__}
	MEMORYVIEW_INDEX_METHODDEF = PyMethodDef{MlName: "index",
		MlMeth: methFastcall(memoryview_index), MlFlags: METH_FASTCALL,
		MlDoc: memoryview_index__doc__}
)
