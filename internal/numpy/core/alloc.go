// Translates numpy/_core/src/multiarray/alloc.c of NumPy 2.5.5: the memory
// of arrays (PyDataMem_UserNEW, PyDataMem_UserNEW_ZEROED, the default
// handler) and the dimension caches (npy_alloc_cache_dim).
//
// orochi: how this differs from NumPy:
//   - Memory is Go's (internal/numpy/DESIGN.md, "Array memory"): a buffer is
//     one Go allocation of 8-byte words viewed as bytes, shared by the
//     array that made it and its views; C's char * into it is a dataptr,
//     the buffer and a byte offset. Python references (dtypes with
//     NPY_ITEM_REFCOUNT) live in the buffer's objs, one slot per 8 raw
//     bytes, never in the raw bytes, which Go's collector does not scan.
//   - Allocation is always zeroed (Go's), so PyDataMem_UserNEW and
//     PyDataMem_UserNEW_ZEROED are the same; the caches of small
//     allocations, hugepage madvise, tracemalloc tracking and the
//     user-settable handlers (PyDataMem_SetHandler) disappear. The handler
//     is a capsule named "mem_handler" holding the default handler's name,
//     for get_handler_name.
//   - npy_alloc_cache_dim allocates a []npy_intp.

package core

import (
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

// npyBuffer is the memory of arrays: one Go allocation, shared by the array
// that allocated it and every view of it.
type npyBuffer struct {
	// b is the raw bytes: 8-byte words viewed as bytes when NumPy allocates
	// them, or an exporter's memory.
	b []byte
	// objs holds the Python references of dtypes with NPY_ITEM_REFCOUNT:
	// the reference at byte offset off is objs[off/8]. nil for others.
	objs []vm.Value
}

// dataptr is C's char * into array memory: a buffer and a byte offset.
// The zero buffer with offset -1 is NULL.
type dataptr struct {
	buf *npyBuffer
	off int
}

// nullptr is C's NULL.
var nullptr = dataptr{off: -1}

// isNULL reports whether p is NULL.
func (p dataptr) isNULL() bool { return p.buf == nil }

// add returns p + n.
func (p dataptr) add(n npy_intp) dataptr { return dataptr{p.buf, p.off + n} }

// raw returns the address of the byte p points to, or nil when p does not
// point inside the buffer (an empty array or view may point at its end,
// which Go does not allow a pointer to). A loop calls it once per operand
// per call and addresses elements from it in index form.
func (p dataptr) raw() unsafe.Pointer {
	if p.buf == nil || p.off < 0 || p.off >= len(p.buf.b) {
		return nil
	}
	return unsafe.Add(unsafe.Pointer(unsafe.SliceData(p.buf.b)), p.off)
}

// addr returns the integer address of the byte p points to, for overlap
// and alignment tests (never converted back to a pointer).
func (p dataptr) addr() uintptr {
	if p.buf == nil {
		return 0
	}
	return uintptr(unsafe.Pointer(unsafe.SliceData(p.buf.b))) + uintptr(p.off)
}

// obj returns the slot of the reference at p + n. The offset of an object
// reference is a multiple of 8 (see npy_check_object_offset).
func (p dataptr) obj(n npy_intp) *vm.Value { return &p.buf.objs[(p.off+n)>>3] }

// bytes returns the n bytes at p.
func (p dataptr) bytes(n int) []byte { return p.buf.b[p.off : p.off+n] }

// npy_alloc_buffer allocates a buffer of nbytes zeroed bytes, with slots for
// references when refs.
func npy_alloc_buffer(nbytes npy_intp, refs bool) *npyBuffer {
	words := make([]uint64, (nbytes+7)/8)
	buf := &npyBuffer{b: unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(words))), nbytes)}
	if refs {
		buf.objs = make([]vm.Value, len(words))
	}
	return buf
}

// npy_buffer_of makes a buffer over the memory b of an exporter.
func npy_buffer_of(b []byte) *npyBuffer { return &npyBuffer{b: b} }

// npy_alloc_cache_dim allocates the dimensions and strides of an array.
func npy_alloc_cache_dim(sz int) []npy_intp { return make([]npy_intp, sz) }

// PyDataMem_UserNEW allocates the data of an array of descr.
func PyDataMem_UserNEW(nbytes npy_intp, descr *PyArray_Descr) dataptr {
	return dataptr{npy_alloc_buffer(nbytes, PyDataType_REFCHK(descr)), 0}
}

// PyDataMem_UserNEW_ZEROED is PyDataMem_UserNEW (Go's memory is zeroed).
func PyDataMem_UserNEW_ZEROED(nmemb, size npy_intp, descr *PyArray_Descr) dataptr {
	return PyDataMem_UserNEW(nmemb*size, descr)
}

// PyDataMem_GetHandler returns the current memory handler: the default
// handler's capsule.
func PyDataMem_GetHandler(ts *vm.ThreadState) vm.Value {
	st := npy_state(ts)
	if st.defaultHandler.IsNULL() {
		st.defaultHandler = vm.PyCapsule_New(ts, &default_handler, vm.Cstr("mem_handler"), nil)
	}
	return st.defaultHandler
}

// PyDataMem_Handler names a memory handler (C's struct with the allocator
// functions, which orochi does not have: Go allocates the buffers).
type PyDataMem_Handler struct {
	Name    string
	Version int
}

// default_handler is the default memory handler.
var default_handler = PyDataMem_Handler{Name: "default_allocator", Version: 1}

// newRawBuffer returns n zeroed bytes of scratch memory (C's PyMem_Calloc
// of a buffer that holds one item), with room for references.
func newRawBuffer(n int) dataptr {
	return dataptr{buf: &npyBuffer{b: make([]byte, n), objs: make([]vm.Value, (n+7)/8)}}
}
