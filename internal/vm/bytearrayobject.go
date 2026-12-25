// Translates Objects/bytearrayobject.c of CPython 3.15.3, with the
// Argument Clinic code of Objects/clinic/bytearrayobject.c.h before the
// functions it parses for, and the bytearray API of Include/bytearrayobject.h
// and Include/cpython/bytearrayobject.h: the bytearray type with its buffer
// protocol and its iterator, and the PyByteArray_* C API. The methods that
// bytearray shares with bytes (Objects/bytes_methods.c and the stringlib
// templates, compiled here with bytearrayStringlib) are in bytes_methods.go,
// bytearray % args is bytesobject.go's _PyBytes_FormatEx and its writer.
//
// orochi: the memory of a bytearray is a Go slice, ob_bytes, of ob_alloc+1
// bytes (nil where C's backing bytes object is the empty one), and ob_start,
// C's pointer to the logical start inside it, is an offset into it; ob_size
// is C's Py_SIZE. CPython 3.15 keeps the data in a bytes object, whose
// length is ob_alloc; orochi keeps its Go-slice storage, but ob_alloc
// follows the 3.15 payload accounting, without the trailing NUL byte (the
// +1 of the Go slice holds it), so that __alloc__ and __sizeof__ report C's
// sizes. C's
// PyMem_Malloc and PyMem_Realloc are a new slice (with a copy of the old
// one's bytes for realloc); they fail with MemoryError past allocTooLarge
// (unicodeobject.go), as C's do when the memory is not there. Go zeroes
// new memory where C leaves it uninitialized (PyByteArray_FromStringAndSize
// with NULL, the growth of a realloc); every caller writes the bytes before
// Python code sees them, as in C. PyByteArray_AS_STRING returns the size
// bytes as a slice whose capacity runs to the end of ob_bytes, so the
// trailing NUL lies in its capacity: C's PyByteArray_AS_STRING(self)[size]
// is PyByteArray_AS_STRING(self)[:size+1][size] here. Py_SIZE(self) is
// PyByteArray_GET_SIZE(self) or the ob_size field, Py_SET_SIZE an
// assignment to it. The *_lock_held functions, which C splits off its slots
// and methods to run them in a critical section, keep their names, and the
// slots and methods that only take the critical section call them; the
// bytearray_is*, case and padding methods, which only take a critical
// section around a stringlib function, keep their names likewise. Left
// out: critical sections and the atomics of the free-threaded build
// (Py_GIL_DISABLED), reference counting, the deallocators (Go's collector;
// with them the SystemError "deallocated bytearray object has exported
// buffers", which a bytearray cannot reach without reference counts:
// collection waits until no export refers to it), GC traversal of the
// iterator, and the fixed version tag of bytearray
// (_Py_TYPE_VERSION_BYTEARRAY): bytearray gets its tag as the other static
// types do.

package vm

import (
	"bytes"
	"sync/atomic"
)

/* Object layout */

// PyByteArrayObject is a bytearray.
type PyByteArrayObject struct {
	Object
	ob_size    int    /* Py_SIZE: how many bytes the bytearray holds */
	ob_alloc   int    /* How many bytes allocated in ob_bytes */
	ob_bytes   []byte /* Physical backing buffer */
	ob_start   int    /* Logical start inside ob_bytes (orochi: an offset) */
	ob_exports int64  /* How many buffer exports (orochi: atomic for memoryview Go cleanups) */
	// orochi: lent is the bytes object whose memory the bytearray has until
	// something other than take_bytes wants its bytes, which makes a copy of
	// them (bytearray_own). ob_bytes is nil then, not an empty slice of some
	// memory (evalFast relies on it), ob_start 0, and ob_size and ob_alloc
	// are the length. The memory is a string, so that nothing can write to
	// it.
	lent *PyBytesObject
	// orochi: the memoryviews that hold exports (memoryview_exports.go).
	views memoryview_exports
	// orochi: scanCounts is the scan-mode bookkeeping of the exports
	// (memoryview_exports.go).
	scanCounts memoryview_counters
}

func (self *PyByteArrayObject) value() Value { return valueOf(self) }

/* Type object */

// PyByteArray_Type is bytearray.
var PyByteArray_Type TypeObject

// PyByteArrayIter_Type is the type of iter(bytearray).
var PyByteArrayIter_Type TypeObject

/* Type check macros */

// PyByteArray_Check reports whether self is a bytearray.
func PyByteArray_Check(self Value) bool { return PyObject_TypeCheck(self, &PyByteArray_Type) }

// PyByteArray_CheckExact reports whether self is exactly a bytearray.
func PyByteArray_CheckExact(self Value) bool { return Py_IS_TYPE(self, &PyByteArray_Type) }

/* Macros and static inline functions, trading safety for speed */

// _PyByteArray_CAST returns the bytearray op.
func _PyByteArray_CAST(op Value) *PyByteArrayObject { return cast[PyByteArrayObject](op.O) }

// pyByteArraySizeMax is CPython 3.15's PyByteArray_SIZE_MAX,
// PY_SSIZE_T_MAX - _PyBytesObject_SIZE, where the 64-bit
// _PyBytesObject_SIZE is 33.
const pyByteArraySizeMax = maxSsize - 33

// pyBytesObjectSize is the 64-bit _PyBytesObject_SIZE, the fixed part of a
// bytes object allocation including one byte of ob_sval.
const pyBytesObjectSize = 33

// PyByteArray_AS_STRING returns the bytes of the bytearray op, which the
// caller may write into: a slice of Py_SIZE(op) bytes whose capacity runs
// to the end of its buffer (the trailing NUL lies past the length), or an
// empty slice of _PyByteArray_empty_string.
func PyByteArray_AS_STRING(op Value) []byte {
	self := _PyByteArray_CAST(op)
	if self.lent != nil {
		bytearray_own(self)
	}
	if self.ob_size != 0 {
		return self.ob_bytes[self.ob_start : self.ob_start+self.ob_size]
	}
	return _PyByteArray_empty_string.b[:0]
}

// own returns what PyByteArray_AS_STRING returns, and false when only that can
// tell: for an empty bytearray, and for one that is lent. Go inlines it, which
// it does not do with PyByteArray_AS_STRING.
func (self *PyByteArrayObject) own() ([]byte, bool) {
	if self.ob_size == 0 || self.lent != nil {
		return nil, false
	}
	return self.ob_bytes[self.ob_start : self.ob_start+self.ob_size], true
}

// bytearray_own gives self memory of its own for the bytes that it has from a
// bytes object (lent).
//
//go:noinline
func bytearray_own(self *PyByteArrayObject) {
	lent := self.lent.obSval // a variable, for which Go makes and copies without clearing
	backing := make([]byte, len(lent)+1)
	copy(backing, lent)
	self.ob_bytes, self.lent = backing, nil
}

// PyByteArray_GET_SIZE returns the number of bytes of the bytearray op.
func PyByteArray_GET_SIZE(op Value) int {
	self := _PyByteArray_CAST(op)
	return self.ob_size
}

/* For PyByteArray_AS_STRING(). */
var _PyByteArray_empty_string alignedByte

// alignedByte is the memory of the buffer of an empty object: one byte at
// an address that is a multiple of 8.
type alignedByte struct {
	_ [0]uint64
	b [1]byte
}

// makeAlignedBytes is make([]byte, n) at an address that is a multiple of
// 8, as C's allocators give (gh-140557: aligned at least to size_t). Go
// aligns a small object by its size, so the capacity is a multiple of 8.
func makeAlignedBytes(n int) []byte {
	return make([]byte, n, (n+7)&^7)
}

// byteAllocSizeClasses are Go's small allocation sizes. A bytearray slice
// gets the capacity of its size class while its length stays CPython's
// ob_alloc, so a later resize can use the memory Go had already allocated.
var byteAllocSizeClasses = [...]int{
	8, 16, 24, 32, 48, 64, 80, 96, 112, 128, 144, 160, 176, 192, 208, 224,
	240, 256, 288, 320, 352, 384, 416, 448, 480, 512, 576, 640, 704, 768,
	896, 1024, 1152, 1280, 1408, 1536, 1792, 2048, 2304, 2688, 3072, 3200,
	3456, 4096, 4864, 5376, 6144, 6528, 6784, 6912, 8192, 9472, 9728,
	10240, 10880, 12288, 13568, 14336, 16384, 18432, 19072, 20480, 21760,
	24576, 27264, 28672, 32768,
}

// byteAllocSmallTable indexes the size class of n <= 1024 by ceil(n/8),
// so that byteAllocCapacity is one load for the small sizes most
// bytearray allocations have.
var byteAllocSmallTable [129]uint16

func init() {
	for n := 1; n <= 1024; n++ {
		byteAllocSmallTable[(n+7)/8] = uint16(byteAllocCapacitySearch(n))
	}
}

func byteAllocCapacitySearch(n int) int {
	lo, hi := 0, len(byteAllocSizeClasses)-1
	for lo < hi {
		mid := (lo + hi) / 2
		if byteAllocSizeClasses[mid] < n {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return byteAllocSizeClasses[lo]
}

func byteAllocCapacity(n int) int {
	if n <= 1024 {
		if n == 0 {
			return 8
		}
		return int(byteAllocSmallTable[(n+7)/8])
	}
	if n <= 32768 {
		return byteAllocCapacitySearch(n)
	}
	const page = 8192
	if n > maxSsize-page+1 {
		return n
	}
	return (n + page - 1) &^ (page - 1)
}

func byteAllocGrowthCapacity(n int) int {
	exact := byteAllocCapacity(n)
	if n <= maxSsize/2 {
		if grown := byteAllocCapacity(n + n/2); grown > exact {
			return grown
		}
	}
	return exact
}

// bytearrayTakeMin is the least number of bytes whose memory take_bytes hands
// on: copying fewer costs less than what else it does.
const bytearrayTakeMin = 512

// bytearrayLendMin is the least number of bytes for which extend takes the
// memory of a bytes object (lent): copying fewer costs little.
const bytearrayLendMin = 16 << 10

func makeByteSliceGrowth(n int) []byte {
	return make([]byte, n, byteAllocGrowthCapacity(n))
}

/* Helpers */

// _getbytevalue stores in *value the byte that arg, an int (or an object
// with __index__) in range(256), stands for. It returns 0 with an exception
// set on error.
func _getbytevalue(ts *ThreadState, arg Value, value *int) int {
	// orochi: C's PyLong_AsLongAndOverflow calls _PyNumber_Index for an
	// object that is not an int itself; orochi's takes an int.
	if !PyLong_Check(arg) {
		arg = _PyNumber_Index(ts, arg)
		if arg.IsNULL() {
			*value = -1
			return 0
		}
	}
	face_value, _ := PyLong_AsLongAndOverflow(arg)

	if face_value < 0 || face_value >= 256 {
		/* this includes an overflow in converting to C long */
		PyErr_SetString(ts, PyExc_ValueError, "byte must be in range(0, 256)")
		*value = -1
		return 0
	}

	*value = int(face_value)
	return 1
}

func bytearray_getbuffer_lock_held(ts *ThreadState, self Value, view *Py_buffer, flags int) int {
	obj := _PyByteArray_CAST(self)
	if view == nil {
		PyErr_SetString(ts, PyExc_BufferError,
			"bytearray_getbuffer: view==NULL argument is obsolete")
		return -1
	}

	ptr := PyByteArray_AS_STRING(self)
	if PyBuffer_FillInfo(ts, view, self, ptr[:obj.ob_size], 0, flags) < 0 {
		return -1
	}
	atomic.AddInt64(&obj.ob_exports, 1)
	return 0
}

// bytearray_getbuffer is the bf_getbuffer of bytearray: a writable view of
// its bytes, which it cannot resize until the view is released.
func bytearray_getbuffer(ts *ThreadState, self Value, view *Py_buffer, flags int) int {
	var ret int
	ret = bytearray_getbuffer_lock_held(ts, self, view, flags)
	return ret
}

// bytearray_releasebuffer is the bf_releasebuffer of bytearray.
func bytearray_releasebuffer(ts *ThreadState, self Value, view *Py_buffer) {
	obj := _PyByteArray_CAST(self)
	atomic.AddInt64(&obj.ob_exports, -1)
}

// _ba_bytes_op is a search of bytes_methods.go (_Py_bytes_find, ...) that
// _bytearray_with_buffer runs over the bytes of a bytearray.
type _ba_bytes_op func(ts *ThreadState, buf []byte, sub Value, start int, end int) Value

func _bytearray_with_buffer(ts *ThreadState, self *PyByteArrayObject, op _ba_bytes_op, sub Value,
	start int, end int) Value {
	var res Value

	/* Increase exports to prevent bytearray storage from changing during op. */
	atomic.AddInt64(&self.ob_exports, 1)
	res = op(ts, PyByteArray_AS_STRING(self.value()), sub, start, end)
	atomic.AddInt64(&self.ob_exports, -1)
	return res
}

func _canresize(ts *ThreadState, self *PyByteArrayObject) bool {
	if atomic.LoadInt64(&self.ob_exports) > 0 {
		// orochi: CPython's reference counts have released a memoryview
		// temporary by now, so its export no longer counts. orochi scans the
		// running frames for views of this bytearray and releases the exports
		// of those they do not hold, synchronously; the exports of views the
		// running code holds stay, and fail below as in CPython. See
		// memoryview_settle_exports.
		memoryview_settle_exports(ts, &self.scanCounts, &self.views, "bytearray")
	}
	if atomic.LoadInt64(&self.ob_exports) > 0 {
		PyErr_SetString(ts, PyExc_BufferError,
			"Existing exports of data: object cannot be re-sized")
		return false
	}
	return true
}

/* Direct API functions */

// PyByteArray_FromObject returns bytearray(input).
func PyByteArray_FromObject(ts *ThreadState, input Value) Value {
	return PyObject_CallOneArg(ts, typeValue(&PyByteArray_Type), input)
}

// _PyByteArray_FromBufferObject returns a new bytearray of the bytes of
// the buffer of obj.
func _PyByteArray_FromBufferObject(ts *ThreadState, obj Value) Value {
	var result Value
	var view Py_buffer

	if PyObject_GetBuffer(ts, obj, &view, PyBUF_FULL_RO) < 0 {
		return NULL
	}
	result = PyByteArray_FromStringAndSize(ts, nil, view.Len)
	if !result.IsNULL() &&
		PyBuffer_ToContiguous(ts, PyByteArray_AS_STRING(result),
			&view, view.Len, 'C') < 0 {
		result = NULL
	}
	PyBuffer_Release(ts, &view)
	return result
}

// PyByteArray_FromStringAndSize returns a new bytearray of size bytes: a
// copy of bytes[:size], or, when bytes is nil, size bytes for the caller
// to fill in (orochi: zeros, where C's are uninitialized).
func PyByteArray_FromStringAndSize(ts *ThreadState, bytes []byte, size int) Value {
	var new *PyByteArrayObject
	var alloc int

	if size < 0 {
		PyErr_SetString(ts, PyExc_SystemError,
			"Negative size passed to PyByteArray_FromStringAndSize")
		return NULL
	}

	// The check of PyBytes_FromStringAndSize, which makes the memory of
	// CPython 3.15's bytearray.
	if size > pyByteArraySizeMax {
		PyErr_SetString(ts, PyExc_OverflowError,
			"byte string is too large")
		return NULL
	}

	new = &PyByteArrayObject{Object: Object{ObType: &PyByteArray_Type}} // PyObject_New

	if size == 0 {
		new.ob_bytes = nil
		alloc = 0
	} else {
		// CPython 3.15 allocates a bytes object of size bytes; the Go slice
		// gets one more byte for the trailing NUL.
		alloc = size
		// orochi: PyMem_Malloc fails past allocTooLarge.
		if allocTooLarge(alloc + 1) {
			return PyErr_NoMemory(ts)
		}
		new.ob_bytes = makeAlignedBytes(alloc + 1)
		if bytes != nil && size > 0 {
			copy(new.ob_bytes, bytes[:size])
		}
		new.ob_bytes[size] = '\x00' /* Trailing null byte */
	}
	new.ob_size = size
	new.ob_alloc = alloc
	new.ob_start = 0
	atomic.StoreInt64(&new.ob_exports, 0)

	return new.value()
}

// PyByteArray_Size returns the number of bytes of the bytearray self.
func PyByteArray_Size(self Value) int {
	return PyByteArray_GET_SIZE(self)
}

// PyByteArray_AsString returns the bytes of the bytearray self, which the
// caller may write into (see PyByteArray_AS_STRING).
func PyByteArray_AsString(self Value) []byte {
	return PyByteArray_AS_STRING(self)
}

// bytearray_resize_unchecked resizes without the checks of
// bytearray_resize_lock_held: the caller must have checked that the
// bytearray can be resized. Unlike the checked resize, this does not return
// early if requested_size is already the size of the bytearray: a caller
// which removed bytes by advancing ob_start and reducing the size uses it
// to release the memory.
func bytearray_resize_unchecked(ts *ThreadState, obj *PyByteArrayObject, requested_size int) int {
	var sval []byte
	/* All computations are done unsigned to avoid integer overflows
	   (see issue #22335). */
	alloc := uint(obj.ob_alloc)
	logical_offset := uint(obj.ob_start)
	size := uint(requested_size)

	/* Resize to 0 resets to empty bytes (see issue #153419). */
	if requested_size == 0 {
		obj.lent = nil
		obj.ob_bytes = nil
		obj.ob_start = 0
		obj.ob_size = 0
		obj.ob_alloc = 0
		return 0
	}

	if obj.lent != nil {
		bytearray_own(obj)
	}

	if size+logical_offset <= alloc {
		/* Current buffer is large enough to host the requested size,
		   decide on a strategy. */
		if size < alloc/2 {
			/* Major downsize; resize down to exact size */
			alloc = size
		} else {
			/* Minor downsize; quick exit */
			obj.ob_size = int(size)
			obj.ob_bytes[obj.ob_start+int(size)] = '\x00' /* Trailing null */
			return 0
		}
	} else {
		/* Need growing, decide on a strategy */
		if float64(size) <= float64(alloc)*1.125 {
			/* Moderate upsize; overallocate similar to list_resize() */
			alloc = size + (size >> 3)
			if size < 9 {
				alloc += 3
			} else {
				alloc += 6
			}
		} else {
			/* Major upsize; resize up to exact size */
			alloc = size
		}
	}
	if alloc > uint(pyByteArraySizeMax) {
		PyErr_NoMemory(ts)
		return -1
	}

	// orochi: PyMem_Malloc and PyMem_Realloc fail past allocTooLarge. The
	// Go slice is one byte longer than the payload, for the trailing NUL.
	if allocTooLarge(int(alloc) + 1) {
		PyErr_NoMemory(ts)
		return -1
	}
	// orochi: the new size may reuse the capacity of the old buffer, which
	// C reallocates, while at least half of that capacity stays in use. A
	// buffer that drops below half, as in the major downsize above, gets a
	// fresh one, which lets the old memory go as C's realloc does.
	need := int(alloc) + 1
	reuse := need <= cap(obj.ob_bytes) && cap(obj.ob_bytes)/2 <= need
	reused := false
	if logical_offset == 0 && reuse {
		sval = obj.ob_bytes[:need]
		reused = true
	} else if logical_offset > 0 && reuse {
		sval = obj.ob_bytes[:need]
		copy(sval, obj.ob_bytes[obj.ob_start:obj.ob_start+int(min(uint(requested_size), uint(obj.ob_size)))])
		reused = true
	} else if logical_offset > 0 {
		sval = makeByteSliceGrowth(need) // PyMem_Malloc
		// orochi: C copies from PyByteArray_AS_STRING(self); here from
		// ob_bytes at ob_start, as bytearray_setslice_linear calls this
		// after advancing ob_start but before changing the size, when
		// ob_start + Py_SIZE(self) lies past the buffer (C copies only
		// the requested bytes from there).
		copy(sval, obj.ob_bytes[obj.ob_start:obj.ob_start+int(min(uint(requested_size), uint(obj.ob_size)))])
	} else {
		sval = makeByteSliceGrowth(need) // PyMem_Realloc
		// orochi copies only the logical bytes, as the offset path does, so
		// that the memory past them is Go's zeroed memory, not the stale
		// bytes of a shrunken buffer.
		copy(sval, obj.ob_bytes[:min(requested_size, obj.ob_size)])
	}

	if reused && requested_size > obj.ob_size {
		clear(sval[obj.ob_size:requested_size])
	}
	obj.ob_bytes = sval
	obj.ob_start = 0
	obj.ob_size = int(size)
	obj.ob_alloc = int(alloc)
	obj.ob_bytes[size] = '\x00' /* Trailing null byte */

	return 0
}

func bytearray_resize_lock_held(ts *ThreadState, self Value, requested_size int) int {
	obj := _PyByteArray_CAST(self)

	if requested_size < 0 {
		PyErr_Format(ts, PyExc_ValueError,
			"Can only resize to positive sizes, got %zd", requested_size)
		return -1
	}

	if requested_size == obj.ob_size {
		return 0
	}
	if !_canresize(ts, obj) {
		return -1
	}

	// orochi: the quick exit of bytearray_resize_unchecked, which every
	// append and extend that fits takes, here, where Go inlines it.
	if bytearray_resize_quick(obj, requested_size) {
		return 0
	}
	return bytearray_resize_unchecked(ts, obj, requested_size)
}

// bytearray_resize_quick takes the "minor downsize; quick exit" of
// bytearray_resize_unchecked when requested_size, not 0, fits in the
// buffer past ob_start and is at least half of it: it sets the size and
// the trailing NUL and reports true. It reports false, changing nothing,
// for every other size.
func bytearray_resize_quick(obj *PyByteArrayObject, requested_size int) bool {
	alloc := uint(obj.ob_alloc)
	size := uint(requested_size)
	if requested_size == 0 || size+uint(obj.ob_start) > alloc || size < alloc/2 || obj.lent != nil {
		return false
	}
	obj.ob_size = requested_size
	obj.ob_bytes[obj.ob_start+requested_size] = '\x00' /* Trailing null */
	return true
}

// PyByteArray_Resize makes the bytearray self requested_size bytes long. It
// returns 0, or -1 with an exception set.
func PyByteArray_Resize(ts *ThreadState, self Value, requested_size int) int {
	var ret int
	ret = bytearray_resize_lock_held(ts, self, requested_size)
	return ret
}

// PyByteArray_Concat returns a new bytearray of the bytes of the buffers
// of a and b.
func PyByteArray_Concat(ts *ThreadState, a, b Value) Value {
	var va, vb Py_buffer
	var result Value

	va.Len = -1
	vb.Len = -1
	if getSimpleBuffer(ts, a, &va) != 0 ||
		getSimpleBuffer(ts, b, &vb) != 0 {
		PyErr_Format(ts, PyExc_TypeError, "can't concat %.100s to %.100s",
			Py_TYPE(b).TpName, Py_TYPE(a).TpName)
		goto done
	}

	if va.Len > pyByteArraySizeMax-vb.Len {
		PyErr_NoMemory(ts)
		goto done
	}

	result = PyByteArray_FromStringAndSize(ts, nil, va.Len+vb.Len)
	// result->ob_bytes is NULL if result is an empty bytearray:
	// if va.len + vb.len equals zero.
	if !result.IsNULL() && _PyByteArray_CAST(result).ob_bytes != nil {
		ob_bytes := _PyByteArray_CAST(result).ob_bytes
		copy(ob_bytes, va.Buf[:va.Len])
		copy(ob_bytes[va.Len:], vb.Buf[:vb.Len])
	}

done:
	if va.Len != -1 {
		releaseSimpleBuffer(ts, &va)
	}
	if vb.Len != -1 {
		releaseSimpleBuffer(ts, &vb)
	}
	return result
}

/* Functions stuffed into the type object */

func bytearray_length(ts *ThreadState, op Value) int {
	return PyByteArray_GET_SIZE(op)
}

func bytearray_iconcat_lock_held(ts *ThreadState, op Value, other Value) Value {
	self := _PyByteArray_CAST(op)

	if PyBytes_CheckExact(other) {
		bs := PyBytes_AS_STRING(other)
		size := self.ob_size
		if size >= growthCheckSize && size+len(bs) >= self.ob_alloc {
			// orochi: container_check_growth, where it needs room. Another
			// thread can change the bytearray in it.
			if _PyIter_CheckBounds(ts, 0) != 0 {
				return NULL
			}
			size = self.ob_size
		}
		if size > pyByteArraySizeMax-len(bs) {
			return PyErr_NoMemory(ts)
		}
		if bytearray_resize_lock_held(ts, op, size+len(bs)) < 0 {
			return NULL
		}
		copy(PyByteArray_AS_STRING(op)[size:], bs)
		return op
	}

	return bytearray_iconcat_slow(ts, op, other)
}

func bytearray_iconcat_slow(ts *ThreadState, op Value, other Value) Value {
	self := _PyByteArray_CAST(op)
	if container_check_growth(ts, self.ob_size) != 0 {
		return NULL
	}

	var vo Py_buffer
	if getSimpleBuffer(ts, other, &vo) != 0 {
		PyErr_Format(ts, PyExc_TypeError, "can't concat %.100s to %.100s",
			Py_TYPE(other).TpName, Py_TYPE(op).TpName)
		return NULL
	}

	size := self.ob_size
	if size > pyByteArraySizeMax-vo.Len {
		releaseSimpleBuffer(ts, &vo)
		return PyErr_NoMemory(ts)
	}

	if bytearray_resize_lock_held(ts, op, size+vo.Len) < 0 {
		releaseSimpleBuffer(ts, &vo)
		return NULL
	}

	copy(PyByteArray_AS_STRING(op)[size:], vo.Buf[:vo.Len])
	releaseSimpleBuffer(ts, &vo)
	return op
}

func bytearray_iconcat(ts *ThreadState, op Value, other Value) Value {
	var ret Value
	ret = bytearray_iconcat_lock_held(ts, op, other)
	return ret
}

func bytearray_repeat_lock_held(ts *ThreadState, op Value, count int) Value {
	if count < 0 {
		count = 0
	}
	mysize := PyByteArray_GET_SIZE(op)
	if count > 0 && mysize > pyByteArraySizeMax/count {
		return PyErr_NoMemory(ts)
	}
	size := mysize * count

	result := PyByteArray_FromStringAndSize(ts, nil, size)
	buf := PyByteArray_AS_STRING(op)
	if !result.IsNULL() && size != 0 {
		_PyBytes_Repeat(_PyByteArray_CAST(result).ob_bytes, size, buf, mysize)
	}
	return result
}

func bytearray_repeat(ts *ThreadState, op Value, count int) Value {
	var ret Value
	ret = bytearray_repeat_lock_held(ts, op, count)
	return ret
}

func bytearray_irepeat_lock_held(ts *ThreadState, op Value, count int) Value {
	if count < 0 {
		count = 0
	} else if count == 1 {
		return op
	}

	mysize := PyByteArray_GET_SIZE(op)
	if count > 0 && mysize > pyByteArraySizeMax/count {
		return PyErr_NoMemory(ts)
	}
	size := mysize * count
	if bytearray_resize_lock_held(ts, op, size) < 0 {
		return NULL
	}

	buf := PyByteArray_AS_STRING(op)
	_PyBytes_Repeat(buf, size, buf, mysize)

	return op
}

func bytearray_irepeat(ts *ThreadState, op Value, count int) Value {
	var ret Value
	ret = bytearray_irepeat_lock_held(ts, op, count)
	return ret
}

func bytearray_getitem_lock_held(ts *ThreadState, op Value, i int) Value {
	self := _PyByteArray_CAST(op)
	if i < 0 || i >= self.ob_size {
		PyErr_SetString(ts, PyExc_IndexError, "bytearray index out of range")
		return NULL
	}
	return _PyLong_FromUnsignedChar(PyByteArray_AS_STRING(op)[i])
}

func bytearray_getitem(ts *ThreadState, op Value, i int) Value {
	var ret Value
	ret = bytearray_getitem_lock_held(ts, op, i)
	return ret
}

func bytearray_subscript_lock_held(ts *ThreadState, op Value, index Value) Value {
	self := _PyByteArray_CAST(op)
	if index.isSmallInt() {
		i := int(index.smallInt())
		if i < 0 {
			i += self.ob_size
		}
		if uint(i) < uint(self.ob_size) && self.lent == nil {
			return MakeInt(int64(self.ob_bytes[self.ob_start+i]))
		}
	}
	if _PyIndex_Check(index) {
		i := PyNumber_AsSsize_t(ts, index, PyExc_IndexError)

		if i == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}

		if i < 0 {
			i += PyByteArray_GET_SIZE(op)
		}

		if i < 0 || i >= self.ob_size {
			PyErr_SetString(ts, PyExc_IndexError, "bytearray index out of range")
			return NULL
		}
		return _PyLong_FromUnsignedChar(PyByteArray_AS_STRING(op)[i])
	} else if PySlice_Check(index) {
		var start, stop, step, slicelength, i int
		var cur uint
		if PySlice_Unpack(ts, index, &start, &stop, &step) < 0 {
			return NULL
		}
		slicelength = PySlice_AdjustIndices(PyByteArray_GET_SIZE(op),
			&start, &stop, step)

		if slicelength <= 0 {
			return PyByteArray_FromStringAndSize(ts, nil, 0) // ("", 0)
		} else if step == 1 {
			data, ok := self.own()
			if !ok {
				data = PyByteArray_AS_STRING(op)
			}
			return PyByteArray_FromStringAndSize(ts, data[start:], slicelength)
		} else {
			source_buf := PyByteArray_AS_STRING(op)
			var result_buf []byte
			var result Value

			result = PyByteArray_FromStringAndSize(ts, nil, slicelength)
			if result.IsNULL() {
				return NULL
			}

			result_buf = PyByteArray_AS_STRING(result)
			for cur, i = uint(start), 0; i < slicelength; cur, i = cur+uint(step), i+1 {
				result_buf[i] = source_buf[cur]
			}
			return result
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"bytearray indices must be integers or slices, not %.200s",
			Py_TYPE(index).TpName)
		return NULL
	}
}

func bytearray_subscript(ts *ThreadState, op Value, index Value) Value {
	var ret Value
	ret = bytearray_subscript_lock_held(ts, op, index)
	return ret

}

// bytearray_setslice_linear replaces self[lo:hi] with bytes[:bytes_len].
func bytearray_setslice_linear(ts *ThreadState, self *PyByteArrayObject,
	lo int, hi int,
	bytes []byte, bytes_len int) int {
	avail := hi - lo
	buf := PyByteArray_AS_STRING(self.value())
	growth := bytes_len - avail
	res := 0

	if growth < 0 {
		if !_canresize(ts, self) {
			return -1
		}

		if lo == 0 {
			/* Shrink the buffer by advancing its logical start.  The bytes
			   are removed at this point; the resize below only releases
			   memory. */
			self.ob_start -= growth
			self.ob_size += growth // Py_SET_SIZE(self, Py_SIZE(self) + growth)
			/*
			  0   lo               hi             old_size
			  |   |<----avail----->|<-----tail------>|
			  |      |<-bytes_len->|<-----tail------>|
			  0    new_lo         new_hi          new_size
			*/
			if bytearray_resize_unchecked(ts, self, self.ob_size) < 0 {
				/* The operation is completed, but a MemoryError is still
				   raised and the memory block is not shrunk. */
				res = -1
			}
		} else {
			/*
			  0   lo               hi               old_size
			  |   |<----avail----->|<-----tomove------>|
			  |   |<-bytes_len->|<-----tomove------>|
			  0   lo         new_hi              new_size
			*/
			copy(buf[lo+bytes_len:], buf[hi:self.ob_size]) // memmove
			if bytearray_resize_lock_held(ts, self.value(),
				self.ob_size+growth) < 0 {
				/* Issue #19578: memmove() removed bytes, the bytearray
				   object cannot be restored in its previous state.

				   The operation is completed, but a MemoryError is still
				   raised and the memory block is not shrunk. */
				self.ob_size += growth
				PyByteArray_AS_STRING(self.value())[:self.ob_size+1][self.ob_size] = '\x00'
				res = -1
			}
		}
		buf = PyByteArray_AS_STRING(self.value())
	} else if growth > 0 {
		if self.ob_size > pyByteArraySizeMax-growth {
			PyErr_NoMemory(ts)
			return -1
		}

		if bytearray_resize_lock_held(ts, self.value(),
			self.ob_size+growth) < 0 {
			return -1
		}
		buf = PyByteArray_AS_STRING(self.value())
		/* Make the place for the additional bytes */
		/*
		  0   lo        hi               old_size
		  |   |<-avail->|<-----tomove------>|
		  |   |<---bytes_len-->|<-----tomove------>|
		  0   lo            new_hi              new_size
		*/
		copy(buf[lo+bytes_len:], buf[hi:hi+self.ob_size-lo-bytes_len]) // memmove
	}

	if bytes_len > 0 {
		copy(buf[lo:lo+bytes_len], bytes[:bytes_len])
	}
	return res
}

// bytearray_setslice replaces self[lo:hi] with the bytes of the buffer of
// values, or deletes them when values is NULL.
func bytearray_setslice(ts *ThreadState, self *PyByteArrayObject, lo int, hi int,
	values Value) int {
	var needed int
	var bytes []byte
	var vbytes Py_buffer
	res := 0

	vbytes.Len = -1
	if Is(values, self.value()) {
		/* Make a copy and call this function recursively */
		var err int
		values = PyByteArray_FromStringAndSize(ts, PyByteArray_AS_STRING(values),
			PyByteArray_GET_SIZE(values))
		if values.IsNULL() {
			return -1
		}
		err = bytearray_setslice(ts, self, lo, hi, values)
		return err
	}
	if values.IsNULL() {
		/* del b[lo:hi] */
		bytes = nil
		needed = 0
	} else {
		if getSimpleBuffer(ts, values, &vbytes) != 0 {
			PyErr_Format(ts, PyExc_TypeError,
				"can't set bytearray slice from %.100s",
				Py_TYPE(values).TpName)
			return -1
		}
		needed = vbytes.Len
		bytes = vbytes.Buf
	}

	// gh-153578: __buffer__() may have resized self; re-clamp both bounds.
	if lo < 0 {
		lo = 0
	} else if lo > self.ob_size {
		lo = self.ob_size
	}
	if hi < lo {
		hi = lo
	}
	if hi > self.ob_size {
		hi = self.ob_size
	}

	res = bytearray_setslice_linear(ts, self, lo, hi, bytes, needed)
	if vbytes.Len != -1 {
		releaseSimpleBuffer(ts, &vbytes)
	}
	return res
}

func bytearray_setitem_lock_held(ts *ThreadState, op Value, i int, value Value) int {
	self := _PyByteArray_CAST(op)

	// GH-91153: We need to do this *before* the size check, in case value has a
	// nasty __index__ method that changes the size of the bytearray:
	ival := -1
	if !value.IsNULL() && _getbytevalue(ts, value, &ival) == 0 {
		return -1
	}

	if i < 0 {
		i += self.ob_size
	}

	if i < 0 || i >= self.ob_size {
		PyErr_SetString(ts, PyExc_IndexError, "bytearray index out of range")
		return -1
	}

	if value.IsNULL() {
		return bytearray_setslice(ts, self, i, i+1, NULL)
	}

	PyByteArray_AS_STRING(op)[i] = byte(ival)
	return 0
}

func bytearray_setitem(ts *ThreadState, op Value, i int, value Value) int {
	var ret int
	ret = bytearray_setitem_lock_held(ts, op, i, value)
	return ret
}

func bytearray_ass_subscript_lock_held(ts *ThreadState, op Value, index Value, values Value) int {
	self := _PyByteArray_CAST(op)
	var start, stop, step, slicelen int
	// Do not store a reference to the internal buffer since
	// index.__index__() or _getbytevalue() may alter 'self'.
	// See https://github.com/python/cpython/issues/91153.

	if index.isSmallInt() && values.isSmallInt() && uint64(values.smallInt()) <= 255 {
		i := int(index.smallInt())
		if i < 0 {
			i += self.ob_size
		}
		if uint(i) < uint(self.ob_size) && self.lent == nil {
			self.ob_bytes[self.ob_start+i] = byte(values.smallInt())
			return 0
		}
	}

	if _PyIndex_Check(index) {
		i := PyNumber_AsSsize_t(ts, index, PyExc_IndexError)

		if i == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}

		ival := -1

		// GH-91153: We need to do this *before* the size check, in case values
		// has a nasty __index__ method that changes the size of the bytearray:
		if !values.IsNULL() && _getbytevalue(ts, values, &ival) == 0 {
			return -1
		}

		if i < 0 {
			i += PyByteArray_GET_SIZE(op)
		}

		if i < 0 || i >= self.ob_size {
			PyErr_SetString(ts, PyExc_IndexError, "bytearray index out of range")
			return -1
		}

		if values.IsNULL() {
			/* Fall through to slice assignment */
			start = i
			stop = i + 1
			step = 1
			slicelen = 1
		} else {
			PyByteArray_AS_STRING(op)[i] = byte(ival)
			return 0
		}
	} else if PySlice_Check(index) {
		if PySlice_Unpack(ts, index, &start, &stop, &step) < 0 {
			return -1
		}
		slicelen = PySlice_AdjustIndices(PyByteArray_GET_SIZE(op), &start,
			&stop, step)
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"bytearray indices must be integers or slices, not %.200s",
			Py_TYPE(index).TpName)
		return -1
	}

	var bytes []byte
	var needed int
	if values.IsNULL() {
		bytes = nil
		needed = 0
	} else if Is(values, op) || !PyByteArray_Check(values) {
		var err int
		if PyNumber_Check(values) || PyUnicode_Check(values) {
			PyErr_SetString(ts, PyExc_TypeError,
				"can assign only bytes, buffers, or iterables "+
					"of ints in range(0, 256)")
			return -1
		}
		/* Make a copy and call this function recursively */
		values = PyByteArray_FromObject(ts, values)
		if values.IsNULL() {
			return -1
		}
		err = bytearray_ass_subscript_lock_held(ts, op, index, values)
		return err
	} else {
		bytes = PyByteArray_AS_STRING(values)
		needed = PyByteArray_GET_SIZE(values)
	}

	/* Make sure b[5:2] = ... inserts before 5, not before 2. */
	if (step < 0 && start < stop) ||
		(step > 0 && start > stop) {
		stop = start
	}

	if step == 1 {
		return bytearray_setslice_linear(ts, self, start, stop, bytes, needed)
	} else {
		if needed == 0 {
			/* Delete slice */
			var cur uint
			var i int
			buf := PyByteArray_AS_STRING(op)

			if !_canresize(ts, self) {
				return -1
			}

			if slicelen == 0 {
				/* Nothing to do here. */
				return 0
			}

			if step < 0 {
				stop = start + 1
				start = stop + step*(slicelen-1) - 1
				step = -step
			}
			for cur, i = uint(start), 0; i < slicelen; cur, i = cur+uint(step), i+1 {
				lim := uint(step - 1)

				if cur+uint(step) >= uint(PyByteArray_GET_SIZE(op)) {
					lim = uint(PyByteArray_GET_SIZE(op)) - cur - 1
				}

				copy(buf[cur-uint(i):cur-uint(i)+lim], buf[cur+1:cur+1+lim]) // memmove
			}
			/* Move the tail of the bytes, in one chunk */
			cur = uint(start) + uint(slicelen)*uint(step)
			if cur < uint(PyByteArray_GET_SIZE(op)) {
				copy(buf[cur-uint(slicelen):], buf[cur:PyByteArray_GET_SIZE(op)]) // memmove
			}
			if bytearray_resize_lock_held(ts, op,
				PyByteArray_GET_SIZE(op)-slicelen) < 0 {
				return -1
			}

			return 0
		} else {
			/* Assign slice */
			var i int
			var cur uint
			buf := PyByteArray_AS_STRING(op)

			if needed != slicelen {
				PyErr_Format(ts, PyExc_ValueError,
					"attempt to assign bytes of size %zd "+
						"to extended slice of size %zd",
					needed, slicelen)
				return -1
			}
			for cur, i = uint(start), 0; i < slicelen; cur, i = cur+uint(step), i+1 {
				buf[cur] = bytes[i]
			}
			return 0
		}
	}
}

func bytearray_ass_subscript(ts *ThreadState, op Value, index Value, values Value) int {
	if PySlice_Check(index) && container_check_growth(ts, PyByteArray_GET_SIZE(op)) != 0 {
		return -1
	}
	var ret int
	ret = bytearray_ass_subscript_lock_held(ts, op, index, values)
	return ret
}

var bytearray___init___parser = _PyArg_Parser{keywords: []string{"source", "encoding", "errors"}, fname: "bytearray"}

// bytearray_vectorcall is type_call for bytearray() and bytearray(source)
// (orochi: C has no tp_vectorcall here).
func bytearray_vectorcall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if len(args) > 1 || kwnames != nil && len(kwnames.ObItem) != 0 {
		return callTupleDict(ts, type_call, callable, args, kwnames)
	}
	obj := PyType_GenericNew(ts, asType(callable), nil, nil)
	if obj.IsNULL() {
		return NULL
	}
	if len(args) == 1 && bytearray___init___impl(ts, obj, args[0], cstring{}, cstring{}) < 0 {
		return NULL
	}
	return obj
}

// bytearray___init__ is the tp_init of bytearray:
// bytearray(source=NULL, encoding=NULL, errors=NULL).
func bytearray___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	var argsbuf [3]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var arg Value
	var encoding cstring // NULL
	var errors cstring   // NULL

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &bytearray___init___parser,
		/*minpos*/ 0 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		arg = fastargs[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !fastargs[1].IsNULL() {
		if !arg_as_cstr(ts, "bytearray", "argument 'encoding'", fastargs[1], &encoding) {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !arg_as_cstr(ts, "bytearray", "argument 'errors'", fastargs[2], &errors) {
		goto exit
	}
skip_optional_pos:
	return_value = bytearray___init___impl(ts, self, arg, encoding, errors)

exit:
	return return_value
}

func bytearray___init___impl(ts *ThreadState, self Value, arg Value,
	encoding cstring, errors cstring) int {
	obj := _PyByteArray_CAST(self)
	var count int
	var it Value
	var iternext iternextfunc

	/* Disallow any __init__ call if the object is not resizable (has exports)
	   to make the handling of non-null source init values simpler. */
	if !_canresize(ts, obj) {
		return -1
	}

	/* Empty any previous contents (do this first of all!). */
	if PyByteArray_Resize(ts, self, 0) < 0 {
		return -1
	}

	/* Make a quick exit if no first argument */
	if arg.IsNULL() {
		if !encoding.isNULL() || !errors.isNULL() {
			msg := "errors without a string argument"
			if !encoding.isNULL() {
				msg = "encoding without a string argument"
			}
			PyErr_SetString(ts, PyExc_TypeError, msg)
			return -1
		}
		return 0
	}

	if PyUnicode_Check(arg) {
		/* Encode via the codec registry */
		var encoded, new Value
		if encoding.isNULL() {
			PyErr_SetString(ts, PyExc_TypeError,
				"string argument without an encoding")
			return -1
		}
		encoded = PyUnicode_AsEncodedString(ts, arg, encoding, errors)
		if encoded.IsNULL() {
			return -1
		}
		new = bytearray_iconcat(ts, self, encoded)
		if new.IsNULL() {
			return -1
		}
		return 0
	}

	/* If it's not unicode, there can't be encoding or errors */
	if !encoding.isNULL() || !errors.isNULL() {
		msg := "errors without a string argument"
		if !encoding.isNULL() {
			msg = "encoding without a string argument"
		}
		PyErr_SetString(ts, PyExc_TypeError, msg)
		return -1
	}

	/* Is it an int? */
	if _PyIndex_Check(arg) {
		count = PyNumber_AsSsize_t(ts, arg, PyExc_OverflowError)
		if count == -1 && PyErr_Occurred(ts) != nil {
			if !PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				return -1
			}
			PyErr_Clear(ts) /* fall through */
		} else {
			if count < 0 {
				PyErr_SetString(ts, PyExc_ValueError, "negative count")
				return -1
			}
			if count > 0 {
				if PyByteArray_Resize(ts, self, count) != 0 {
					return -1
				}
				clear(PyByteArray_AS_STRING(self)[:count]) // memset
			}
			return 0
		}
	}

	if src, ok := exactBytes(arg); ok && !Is(arg, self) { // orochi: no view, which is an allocation
		if PyByteArray_Resize(ts, self, len(src)) < 0 {
			return -1
		}
		copy(PyByteArray_AS_STRING(self), src)
		return 0
	}

	/* Use the buffer API */
	if PyObject_CheckBuffer(arg) {
		var size int
		var view Py_buffer
		if PyObject_GetBuffer(ts, arg, &view, PyBUF_FULL_RO) < 0 {
			return -1
		}
		size = view.Len
		if PyByteArray_Resize(ts, self, size) < 0 {
			goto fail
		}
		if PyBuffer_ToContiguous(ts, PyByteArray_AS_STRING(self),
			&view, size, 'C') < 0 {
			/* Don't expose the uninitialized bytes: reset to empty */
			PyByteArray_Resize(ts, self, 0)
			goto fail
		}
		PyBuffer_Release(ts, &view)
		return 0
	fail:
		PyBuffer_Release(ts, &view)
		return -1
	}

	if PyList_CheckExact(arg) || PyTuple_CheckExact(arg) {
		items := PySequence_Fast_ITEMS(arg)
		size := len(items) // PySequence_Fast_GET_SIZE(arg)
		if PyByteArray_Resize(ts, self, size) < 0 {
			return -1
		}
		s := PyByteArray_AS_STRING(self)
		for i := 0; i < size; i++ {
			var value int
			if !PyLong_CheckExact(items[i]) {
				/* Resize to 0 and go through slowpath */
				if obj.ob_size != 0 {
					if PyByteArray_Resize(ts, self, 0) < 0 {
						return -1
					}
				}
				goto slowpath
			}
			rc := _getbytevalue(ts, items[i], &value)
			if rc == 0 {
				/* Don't expose the uninitialized bytes: reset to empty */
				PyByteArray_Resize(ts, self, 0)
				return -1
			}
			s[i] = byte(value)
		}
		return 0
	}
slowpath:
	/* Get the iterator */
	it = PyObject_GetIter(ts, arg)
	if it.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_Format(ts, PyExc_TypeError,
				"cannot convert '%.200s' object to bytearray",
				Py_TYPE(arg).TpName)
		}
		return -1
	}
	iternext = Py_TYPE(it).TpIternext

	/* Run the iterator to exhaustion */
	for {
		var item Value
		var rc, value int

		/* Get the next item */
		item = iternext(ts, it)
		if item.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				if !PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
					goto error
				}
				PyErr_Clear(ts)
			}
			break
		}

		/* Interpret it as an int (__index__) */
		rc = _getbytevalue(ts, item, &value)
		if rc == 0 {
			goto error
		}

		/* Append the byte.

		   gh-158928: Iterators are arbitrary code which could modify the
		   bytearray so this must re-calculate if there is enough space. */
		needed := obj.ob_start + obj.ob_size + 1
		if needed < obj.ob_alloc {
			obj.ob_size++
			PyByteArray_AS_STRING(self)[:obj.ob_size+1][obj.ob_size] = '\x00'
		} else if PyByteArray_Resize(ts, self, obj.ob_size+1) < 0 {
			goto error
		}
		PyByteArray_AS_STRING(self)[obj.ob_size-1] = byte(value)
	}

	/* Clean up and return success */
	return 0

error:
	/* Error handling when it != NULL */
	return -1
}

// bytearray_repr_lock_held is the repr of a bytearray: the bytes repr
// (with its smart quotes) inside the type name.
func bytearray_repr_lock_held(ts *ThreadState, op Value) Value {
	className := _PyType_Name(Py_TYPE(op))
	data := PyByteArray_AS_STRING(op)
	bytesRepr := _Py_bytes_repr(ts, data, len(data), 1, "bytearray")
	if bytesRepr.IsNULL() {
		return NULL
	}
	return PyUnicode_FromFormat(ts, "%s(%U)", className, bytesRepr)
}

func bytearray_repr(ts *ThreadState, op Value) Value {
	var ret Value
	ret = bytearray_repr_lock_held(ts, op)
	return ret
}

func bytearray_str(ts *ThreadState, op Value) Value {
	if _Py_GetConfig(ts).BytesWarning != 0 {
		if PyErr_WarnEx(ts, PyExc_BytesWarning,
			"str() on a bytearray instance", 1) != 0 {
			return NULL
		}
	}
	return bytearray_repr(ts, op)
}

// exactBytes returns the memory of an exact bytes or bytearray, for as long as
// no Python code runs.
func exactBytes(v Value) (b []byte, ok bool) {
	switch Py_TYPE(v) {
	case &PyBytes_Type:
		return ucsSlice[uint8](PyBytes_AS_STRING(v)), true
	case &PyByteArray_Type:
		if data, ok := _PyByteArray_CAST(v).own(); ok {
			return data, true
		}
		return PyByteArray_AS_STRING(v), true
	}
	return nil, false
}

func bytearray_richcompare(ts *ThreadState, self, other Value, op int) Value {
	var self_size, other_size int
	var self_bytes, other_bytes Py_buffer
	var cmp int

	if a, ok := exactBytes(self); ok { // orochi: no buffers to export
		if b, ok := exactBytes(other); ok {
			if op == Py_EQ || op == Py_NE {
				return PyBool_FromLong((string(a) == string(b)) == (op == Py_EQ))
			}
			return Py_RETURN_RICHCOMPARE(bytes.Compare(a, b), 0, op)
		}
	}
	if !PyObject_CheckBuffer(self) || !PyObject_CheckBuffer(other) {
		if PyUnicode_Check(self) || PyUnicode_Check(other) {
			if _Py_GetConfig(ts).BytesWarning != 0 && (op == Py_EQ || op == Py_NE) {
				if PyErr_WarnEx(ts, PyExc_BytesWarning,
					"Comparison between bytearray and string", 1) != 0 {
					return NULL
				}
			}
		}
		return Py_NotImplemented
	}

	/* Bytearrays can be compared to anything that supports the buffer API. */
	if getSimpleBuffer(ts, self, &self_bytes) != 0 {
		PyErr_Clear(ts)
		return Py_NotImplemented
	}
	self_size = self_bytes.Len

	if getSimpleBuffer(ts, other, &other_bytes) != 0 {
		PyErr_Clear(ts)
		releaseSimpleBuffer(ts, &self_bytes)
		return Py_NotImplemented
	}
	other_size = other_bytes.Len

	if self_size != other_size && (op == Py_EQ || op == Py_NE) {
		/* Shortcut: if the lengths differ, the objects differ */
		releaseSimpleBuffer(ts, &self_bytes)
		releaseSimpleBuffer(ts, &other_bytes)
		return PyBool_FromLong(op == Py_NE)
	} else {
		n := min(self_size, other_size)
		cmp = bytes.Compare(self_bytes.Buf[:n], other_bytes.Buf[:n])
		/* In ISO C, memcmp() guarantees to use unsigned bytes! */

		releaseSimpleBuffer(ts, &self_bytes)
		releaseSimpleBuffer(ts, &other_bytes)

		if cmp != 0 {
			return Py_RETURN_RICHCOMPARE(cmp, 0, op)
		}

		return Py_RETURN_RICHCOMPARE(self_size, other_size, op)
	}

}

// orochi: bytearray_dealloc is left out (see the header).

/* -------------------------------------------------------------------- */
/* Methods */

// bytearrayStringlib is the stringlib instance of bytearray: the
// STRINGLIB_* defines before the stringlib includes of
// Objects/bytearrayobject.c (STRINGLIB_STR is PyByteArray_AS_STRING,
// STRINGLIB_NEW PyByteArray_FromStringAndSize, STRINGLIB_MUTABLE 1, and
// no STRINGLIB_GET_EMPTY).
type bytearrayStringlib struct{}

func (bytearrayStringlib) STR(op Value) []byte { return PyByteArray_AS_STRING(op) }
func (bytearrayStringlib) LEN(op Value) int    { return PyByteArray_GET_SIZE(op) }
func (bytearrayStringlib) NEW(ts *ThreadState, s []byte) Value {
	return PyByteArray_FromStringAndSize(ts, s, len(s))
}
func (bytearrayStringlib) NEW_NULL(ts *ThreadState, n int) Value {
	return PyByteArray_FromStringAndSize(ts, nil, n)
}
func (bytearrayStringlib) CHECK_EXACT(op Value) bool { return PyByteArray_CheckExact(op) }
func (bytearrayStringlib) MUTABLE() bool             { return true }
func (bytearrayStringlib) GET_EMPTY() Value          { return NULL }

const bytearray_find__doc__ = "find($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the lowest index in B where subsection 'sub' is found, such that 'sub' is contained within B[start:end].\n" +
	"\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytes.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytes.\n" +
	"\n" +
	"Return -1 on failure."

// orochi: the Argument Clinic code of find, count, index, rfind, rindex,
// startswith and endswith is bytesobject.go's bytes_find_args (C has a
// generated copy for each, which differ in the name and the impl).

func bytearray_find(ts *ThreadState, self Value, args []Value) Value {
	if len(args) == 1 && PyBytes_CheckExact(args[0]) {
		return PyLong_FromSsize_t(find_exact_bytes(PyByteArray_AS_STRING(self), args[0], 0, maxSsize, +1))
	}
	return bytes_find_args(ts, self, args, "find", bytearray_find_impl)
}

func bytearray_find_impl(ts *ThreadState, self Value, sub Value, start int,
	end int) Value {
	if PyBytes_CheckExact(sub) {
		return _Py_bytes_find(ts, PyByteArray_AS_STRING(self), sub, start, end)
	}
	return _bytearray_with_buffer(ts, _PyByteArray_CAST(self), _Py_bytes_find, sub, start, end)
}

const bytearray_count__doc__ = "count($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the number of non-overlapping occurrences of subsection 'sub' in bytes B[start:end].\n" +
	"\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytes.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytes."

func bytearray_count(ts *ThreadState, self Value, args []Value) Value {
	return bytes_find_args(ts, self, args, "count", bytearray_count_impl)
}

func bytearray_count_impl(ts *ThreadState, self Value, sub Value,
	start int, end int) Value {
	if PyBytes_CheckExact(sub) {
		return _Py_bytes_count(ts, PyByteArray_AS_STRING(self), sub, start, end)
	}
	return _bytearray_with_buffer(ts, _PyByteArray_CAST(self), _Py_bytes_count, sub, start, end)
}

const bytearray_clear__doc__ = "clear($self, /)\n" +
	"--\n" +
	"\n" +
	"Remove all items from the bytearray."

func bytearray_clear(ts *ThreadState, self Value) Value {
	return bytearray_clear_impl(ts, self)
}

func bytearray_clear_impl(ts *ThreadState, self Value) Value {
	if PyByteArray_Resize(ts, self, 0) < 0 {
		return NULL
	}
	return Py_None
}

const bytearray_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of B."

func bytearray_copy(ts *ThreadState, self Value) Value {
	var return_value Value

	return_value = bytearray_copy_impl(ts, self)

	return return_value
}

func bytearray_copy_impl(ts *ThreadState, self Value) Value {
	return PyByteArray_FromStringAndSize(ts, PyByteArray_AS_STRING(self),
		PyByteArray_GET_SIZE(self))
}

const bytearray_index__doc__ = "index($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the lowest index in B where subsection 'sub' is found, such that 'sub' is contained within B[start:end].\n" +
	"\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytes.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytes.\n" +
	"\n" +
	"Raise ValueError if the subsection is not found."

func bytearray_index(ts *ThreadState, self Value, args []Value) Value {
	return bytes_find_args(ts, self, args, "index", bytearray_index_impl)
}

func bytearray_index_impl(ts *ThreadState, self Value, sub Value,
	start int, end int) Value {
	if PyBytes_CheckExact(sub) {
		return _Py_bytes_index(ts, PyByteArray_AS_STRING(self), sub, start, end)
	}
	return _bytearray_with_buffer(ts, _PyByteArray_CAST(self), _Py_bytes_index, sub, start, end)
}

const bytearray_rfind__doc__ = "rfind($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the highest index in B where subsection 'sub' is found, such that 'sub' is contained within B[start:end].\n" +
	"\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytes.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytes.\n" +
	"\n" +
	"Return -1 on failure."

func bytearray_rfind(ts *ThreadState, self Value, args []Value) Value {
	return bytes_find_args(ts, self, args, "rfind", bytearray_rfind_impl)
}

func bytearray_rfind_impl(ts *ThreadState, self Value, sub Value,
	start int, end int) Value {
	if PyBytes_CheckExact(sub) {
		return _Py_bytes_rfind(ts, PyByteArray_AS_STRING(self), sub, start, end)
	}
	return _bytearray_with_buffer(ts, _PyByteArray_CAST(self), _Py_bytes_rfind, sub, start, end)
}

const bytearray_rindex__doc__ = "rindex($self, sub[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return the highest index in B where subsection 'sub' is found, such that 'sub' is contained within B[start:end].\n" +
	"\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytes.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytes.\n" +
	"\n" +
	"Raise ValueError if the subsection is not found."

func bytearray_rindex(ts *ThreadState, self Value, args []Value) Value {
	return bytes_find_args(ts, self, args, "rindex", bytearray_rindex_impl)
}

func bytearray_rindex_impl(ts *ThreadState, self Value, sub Value,
	start int, end int) Value {
	if PyBytes_CheckExact(sub) {
		return _Py_bytes_rindex(ts, PyByteArray_AS_STRING(self), sub, start, end)
	}
	return _bytearray_with_buffer(ts, _PyByteArray_CAST(self), _Py_bytes_rindex, sub, start, end)
}

func bytearray_contains(ts *ThreadState, self Value, arg Value) int {
	ret := -1
	ba := _PyByteArray_CAST(self)

	/* Increase exports to prevent bytearray storage from changing during _Py_bytes_contains(). */
	atomic.AddInt64(&ba.ob_exports, 1)
	ret = _Py_bytes_contains(ts, PyByteArray_AS_STRING(self)[:PyByteArray_GET_SIZE(self)],
		arg)
	atomic.AddInt64(&ba.ob_exports, -1)
	return ret
}

const bytearray_startswith__doc__ = "startswith($self, prefix[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return True if the bytearray starts with the specified prefix, False otherwise.\n" +
	"\n" +
	"  prefix\n" +
	"    A bytes or a tuple of bytes to try.\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytearray.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytearray."

func bytearray_startswith(ts *ThreadState, self Value, args []Value) Value {
	return bytes_find_args(ts, self, args, "startswith", bytearray_startswith_impl)
}

func bytearray_startswith_impl(ts *ThreadState, self Value, subobj Value,
	start int, end int) Value {
	return _bytearray_with_buffer(ts, _PyByteArray_CAST(self), _Py_bytes_startswith, subobj, start, end)
}

const bytearray_endswith__doc__ = "endswith($self, suffix[, start[, end]], /)\n" +
	"--\n" +
	"\n" +
	"Return True if the bytearray ends with the specified suffix, False otherwise.\n" +
	"\n" +
	"  suffix\n" +
	"    A bytes or a tuple of bytes to try.\n" +
	"  start\n" +
	"    Optional start position. Default: start of the bytearray.\n" +
	"  end\n" +
	"    Optional stop position. Default: end of the bytearray."

func bytearray_endswith(ts *ThreadState, self Value, args []Value) Value {
	return bytes_find_args(ts, self, args, "endswith", bytearray_endswith_impl)
}

func bytearray_endswith_impl(ts *ThreadState, self Value, subobj Value,
	start int, end int) Value {
	return _bytearray_with_buffer(ts, _PyByteArray_CAST(self), _Py_bytes_endswith, subobj, start, end)
}

const bytearray_removeprefix__doc__ = "removeprefix($self, prefix, /)\n" +
	"--\n" +
	"\n" +
	"Return a bytearray with the given prefix string removed if present.\n" +
	"\n" +
	"If the bytearray starts with the prefix string, return\n" +
	"bytearray[len(prefix):].  Otherwise, return a copy of the original\n" +
	"bytearray."

func bytearray_removeprefix(ts *ThreadState, self Value, arg Value) Value {
	var return_value Value
	var prefix Py_buffer

	if getSimpleBuffer(ts, arg, &prefix) != 0 {
		goto exit
	}
	return_value = bytearray_removeprefix_impl(ts, self, &prefix)

exit:
	/* Cleanup for prefix */
	if !prefix.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &prefix)
	}

	return return_value
}

func bytearray_removeprefix_impl(ts *ThreadState, self Value, prefix *Py_buffer) Value {
	self_start := PyByteArray_AS_STRING(self)
	self_len := PyByteArray_GET_SIZE(self)
	prefix_start := prefix.Buf
	prefix_len := prefix.Len

	if self_len >= prefix_len &&
		bytes.Equal(self_start[:prefix_len], prefix_start[:prefix_len]) {
		return PyByteArray_FromStringAndSize(ts, self_start[prefix_len:],
			self_len-prefix_len)
	}

	return PyByteArray_FromStringAndSize(ts, self_start, self_len)
}

const bytearray_removesuffix__doc__ = "removesuffix($self, suffix, /)\n" +
	"--\n" +
	"\n" +
	"Return a bytearray with the given suffix string removed if present.\n" +
	"\n" +
	"If the bytearray ends with the suffix string and that suffix is not\n" +
	"empty, return bytearray[:-len(suffix)].  Otherwise, return a copy of\n" +
	"the original bytearray."

func bytearray_removesuffix(ts *ThreadState, self Value, arg Value) Value {
	var return_value Value
	var suffix Py_buffer

	if getSimpleBuffer(ts, arg, &suffix) != 0 {
		goto exit
	}
	return_value = bytearray_removesuffix_impl(ts, self, &suffix)

exit:
	/* Cleanup for suffix */
	if !suffix.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &suffix)
	}

	return return_value
}

func bytearray_removesuffix_impl(ts *ThreadState, self Value, suffix *Py_buffer) Value {
	self_start := PyByteArray_AS_STRING(self)
	self_len := PyByteArray_GET_SIZE(self)
	suffix_start := suffix.Buf
	suffix_len := suffix.Len

	if self_len >= suffix_len &&
		bytes.Equal(self_start[self_len-suffix_len:self_len],
			suffix_start[:suffix_len]) {
		return PyByteArray_FromStringAndSize(ts, self_start,
			self_len-suffix_len)
	}

	return PyByteArray_FromStringAndSize(ts, self_start, self_len)
}

const bytearray_resize__doc__ = "resize($self, size, /)\n" +
	"--\n" +
	"\n" +
	"Resize the internal buffer of bytearray to len.\n" +
	"\n" +
	"  size\n" +
	"    New size to resize to."

func bytearray_resize(ts *ThreadState, self Value, arg Value) Value {
	var return_value Value
	var size int

	{
		ival := -1
		iobj := _PyNumber_Index(ts, arg)
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		size = ival
	}
	return_value = bytearray_resize_impl(ts, self, size)

exit:
	return return_value
}

func bytearray_resize_impl(ts *ThreadState, self Value, size int) Value {
	start_size := PyByteArray_GET_SIZE(self)
	result := bytearray_resize_lock_held(ts, self, size)
	if result < 0 {
		return NULL
	}
	// Set new bytes to null bytes
	if size > start_size {
		clear(PyByteArray_AS_STRING(self)[start_size:size]) // memset
	}
	return Py_None
}

const bytearray_translate__doc__ = "translate($self, table, /, delete=b'')\n" +
	"--\n" +
	"\n" +
	"Return a copy with each character mapped by the given translation table.\n" +
	"\n" +
	"  table\n" +
	"    Translation table, which must be a bytes object of length 256.\n" +
	"\n" +
	"All characters occurring in the optional argument delete are\n" +
	"removed.  The remaining characters are mapped through the given\n" +
	"translation table."

var bytearray_translate_parser = _PyArg_Parser{keywords: []string{"", "delete"}, fname: "translate"}

func bytearray_translate(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	var argsbuf [2]Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 1
	var table Value
	var deletechars Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &bytearray_translate_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	table = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	deletechars = args[1]
skip_optional_pos:
	return_value = bytearray_translate_impl(ts, self, table, deletechars)

exit:
	return return_value
}

// bytearray_translate_impl is bytearray.translate. orochi: C's pointers
// input and output into the bytes of self and of the result are the
// offsets in and out.
func bytearray_translate_impl(ts *ThreadState, self Value, table Value,
	deletechars Value) Value {
	var input, output []byte
	var in, out int
	var table_chars []byte
	var i, c int
	input_obj := self
	var inlen int
	var result Value
	var trans_table [256]int
	var vtable, vdel Py_buffer

	if Is(table, Py_None) {
		table_chars = nil
		table = NULL
	} else if getSimpleBuffer(ts, table, &vtable) != 0 {
		return NULL
	} else {
		if vtable.Len != 256 {
			PyErr_SetString(ts, PyExc_ValueError,
				"translation table must be 256 characters long")
			releaseSimpleBuffer(ts, &vtable)
			return NULL
		}
		table_chars = vtable.Buf[:vtable.Len]
	}

	if !deletechars.IsNULL() {
		if getSimpleBuffer(ts, deletechars, &vdel) != 0 {
			if !table.IsNULL() {
				releaseSimpleBuffer(ts, &vtable)
			}
			return NULL
		}
	} else {
		vdel.Buf = nil
		vdel.Len = 0
	}

	inlen = PyByteArray_GET_SIZE(input_obj)
	result = PyByteArray_FromStringAndSize(ts, nil, inlen)
	if result.IsNULL() {
		goto done
	}
	output = PyByteArray_AS_STRING(result) // output_start
	input = PyByteArray_AS_STRING(input_obj)

	if vdel.Len == 0 && table_chars != nil {
		/* If no deletions are required, use faster code */
		for i = inlen - 1; i >= 0; i-- {
			c = int(input[in])
			in++
			output[out] = table_chars[c]
			out++
		}
		goto done
	}

	if table_chars == nil {
		for i = 0; i < 256; i++ {
			trans_table[i] = i // Py_CHARMASK(i)
		}
	} else {
		for i = 0; i < 256; i++ {
			trans_table[i] = int(table_chars[i]) // Py_CHARMASK(table_chars[i])
		}
	}

	for i = 0; i < vdel.Len; i++ {
		trans_table[vdel.Buf[i]] = -1
	}

	for i = inlen - 1; i >= 0; i-- {
		c = int(input[in])
		in++
		if trans_table[c] != -1 {
			output[out] = byte(trans_table[c])
			out++
		}
	}
	/* Fix the size of the resulting bytearray */
	if inlen > 0 {
		if PyByteArray_Resize(ts, result, out) < 0 {
			result = NULL
			goto done
		}
	}

done:
	if !table.IsNULL() {
		releaseSimpleBuffer(ts, &vtable)
	}
	if !deletechars.IsNULL() {
		releaseSimpleBuffer(ts, &vdel)
	}
	return result
}

const bytearray_maketrans__doc__ = "maketrans(frm, to, /)\n" +
	"--\n" +
	"\n" +
	"Return a translation table usable for the bytes or bytearray translate method.\n" +
	"\n" +
	"The returned table will be one where each byte in frm is mapped to\n" +
	"the byte at the same position in to.\n" +
	"\n" +
	"The bytes objects frm and to must be of the same length."

func bytearray_maketrans(ts *ThreadState, null Value, args []Value) Value {
	var return_value Value
	var frm, to Py_buffer
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "maketrans", nargs, 2, 2) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &frm) != 0 {
		goto exit
	}
	if getSimpleBuffer(ts, args[1], &to) != 0 {
		goto exit
	}
	return_value = bytearray_maketrans_impl(ts, &frm, &to)

exit:
	/* Cleanup for frm */
	if !frm.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &frm)
	}
	/* Cleanup for to */
	if !to.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &to)
	}

	return return_value
}

func bytearray_maketrans_impl(ts *ThreadState, frm *Py_buffer, to *Py_buffer) Value {
	return _Py_bytes_maketrans(ts, frm, to)
}

const bytearray_replace__doc__ = "replace($self, old, new, /, count=-1)\n" +
	"--\n" +
	"\n" +
	"Return a copy with all occurrences of substring old replaced by new.\n" +
	"\n" +
	"  count\n" +
	"    Maximum number of occurrences to replace.\n" +
	"    -1 (the default value) means replace all occurrences.\n" +
	"\n" +
	"If count is given, only the first count occurrences are replaced.\n" +
	"If count is not specified or -1, then all occurrences are replaced."

var bytearray_replace_parser = _PyArg_Parser{keywords: []string{"", "", "count"}, fname: "replace"}

func bytearray_replace(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	var old, new Py_buffer
	count := -1
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 2
	var argsbuf [3]Value

	if kwnames == nil && len(args) >= 2 && len(args) <= 3 {
		copy(argsbuf[:], args)
	} else if !_PyArg_UnpackKeywordsTo(ts, &bytearray_replace_parser, args, nargs, nil, kwnames,
		2, 3, 0, &argsbuf[0], &argsbuf[1], &argsbuf[2]) {
		goto exit
	}
	if getSimpleBuffer(ts, argsbuf[0], &old) != 0 {
		goto exit
	}
	if getSimpleBuffer(ts, argsbuf[1], &new) != 0 {
		goto exit
	}
	if noptargs != 0 {
		ival := -1
		iobj := _PyNumber_Index(ts, argsbuf[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		count = ival
	}
	return_value = bytearray_replace_impl(ts, self, &old, &new, count)

exit:
	/* Cleanup for old */
	if !old.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &old)
	}
	/* Cleanup for new */
	if !new.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &new)
	}

	return return_value
}

func bytearray_replace_impl(ts *ThreadState, self Value, old *Py_buffer,
	new *Py_buffer, count int) Value {
	return stringlib_replace[bytearrayStringlib](ts, self,
		old.Buf[:old.Len],
		new.Buf[:new.Len], count)
}

const bytearray_split__doc__ = "split($self, /, sep=None, maxsplit=-1)\n" +
	"--\n" +
	"\n" +
	"Return a list of the sections in the bytearray, using sep as the delimiter.\n" +
	"\n" +
	"  sep\n" +
	"    The delimiter according which to split the bytearray.\n" +
	"    None (the default value) means split on ASCII whitespace\n" +
	"    characters (space, tab, return, newline, formfeed, vertical tab).\n" +
	"  maxsplit\n" +
	"    Maximum number of splits to do.\n" +
	"    -1 (the default value) means no limit."

var bytearray_split_parser = _PyArg_Parser{keywords: []string{"sep", "maxsplit"}, fname: "split"}

// orochi: the Argument Clinic code of split and rsplit is bytesobject.go's
// bytes_split_args (C has a generated copy for each).

func bytearray_split(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return bytes_split_args(ts, self, args, kwnames, &bytearray_split_parser, bytearray_split_impl)
}

func bytearray_split_impl(ts *ThreadState, self Value, sep Value,
	maxsplit int) Value {
	var list Value
	obj := _PyByteArray_CAST(self)
	var vsub Py_buffer

	/* Increase exports to prevent bytearray storage from changing during _Py_bytes_contains(). */
	atomic.AddInt64(&obj.ob_exports, 1)
	sbuf := PyByteArray_AS_STRING(self)
	slen := PyByteArray_GET_SIZE(self)

	if maxsplit < 0 {
		maxsplit = maxSsize
	}

	if Is(sep, Py_None) {
		list = stringlib_split_whitespace[bytearrayStringlib](ts, self, sbuf[:slen], maxsplit)
		goto done
	}

	if getSimpleBuffer(ts, sep, &vsub) != 0 {
		goto done
	}

	list = stringlib_split[bytearrayStringlib](ts, self, sbuf[:slen],
		vsub.Buf[:vsub.Len], maxsplit)
	releaseSimpleBuffer(ts, &vsub)

done:
	atomic.AddInt64(&obj.ob_exports, -1)
	return list
}

const bytearray_partition__doc__ = "partition($self, sep, /)\n" +
	"--\n" +
	"\n" +
	"Partition the bytearray into three parts using the given separator.\n" +
	"\n" +
	"This will search for the separator sep in the bytearray.  If the\n" +
	"separator is found, returns a 3-tuple containing the part before the\n" +
	"separator, the separator itself, and the part after it as new\n" +
	"bytearray objects.\n" +
	"\n" +
	"If the separator is not found, returns a 3-tuple containing the copy\n" +
	"of the original bytearray object and two empty bytearray objects."

func bytearray_partition(ts *ThreadState, self Value, sep Value) Value {
	var return_value Value

	return_value = bytearray_partition_impl(ts, self, sep)

	return return_value
}

func bytearray_partition_impl(ts *ThreadState, self Value, sep Value) Value {
	var bytesep, result Value

	bytesep = _PyByteArray_FromBufferObject(ts, sep)
	if bytesep.IsNULL() {
		return NULL
	}

	result = stringlib_partition[bytearrayStringlib](ts,
		self,
		PyByteArray_AS_STRING(self),
		bytesep,
		PyByteArray_AS_STRING(bytesep),
	)

	return result
}

const bytearray_rpartition__doc__ = "rpartition($self, sep, /)\n" +
	"--\n" +
	"\n" +
	"Partition the bytearray into three parts using the given separator.\n" +
	"\n" +
	"This will search for the separator sep in the bytearray, starting at\n" +
	"the end.  If the separator is found, returns a 3-tuple containing\n" +
	"the part before the separator, the separator itself, and the part\n" +
	"after it as new bytearray objects.\n" +
	"\n" +
	"If the separator is not found, returns a 3-tuple containing two\n" +
	"empty bytearray objects and the copy of the original bytearray\n" +
	"object."

func bytearray_rpartition(ts *ThreadState, self Value, sep Value) Value {
	var return_value Value

	return_value = bytearray_rpartition_impl(ts, self, sep)

	return return_value
}

func bytearray_rpartition_impl(ts *ThreadState, self Value, sep Value) Value {
	var bytesep, result Value

	bytesep = _PyByteArray_FromBufferObject(ts, sep)
	if bytesep.IsNULL() {
		return NULL
	}

	result = stringlib_rpartition[bytearrayStringlib](ts,
		self,
		PyByteArray_AS_STRING(self),
		bytesep,
		PyByteArray_AS_STRING(bytesep),
	)

	return result
}

const bytearray_rsplit__doc__ = "rsplit($self, /, sep=None, maxsplit=-1)\n" +
	"--\n" +
	"\n" +
	"Return a list of the sections in the bytearray, using sep as the delimiter.\n" +
	"\n" +
	"  sep\n" +
	"    The delimiter according which to split the bytearray.\n" +
	"    None (the default value) means split on ASCII whitespace\n" +
	"    characters (space, tab, return, newline, formfeed, vertical tab).\n" +
	"  maxsplit\n" +
	"    Maximum number of splits to do.\n" +
	"    -1 (the default value) means no limit.\n" +
	"\n" +
	"Splitting is done starting at the end of the bytearray and working\n" +
	"to the front."

var bytearray_rsplit_parser = _PyArg_Parser{keywords: []string{"sep", "maxsplit"}, fname: "rsplit"}

func bytearray_rsplit(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return bytes_split_args(ts, self, args, kwnames, &bytearray_rsplit_parser, bytearray_rsplit_impl)
}

func bytearray_rsplit_impl(ts *ThreadState, self Value, sep Value,
	maxsplit int) Value {
	var list Value
	obj := _PyByteArray_CAST(self)
	var vsub Py_buffer

	/* Increase exports to prevent bytearray storage from changing during _Py_bytes_contains(). */
	atomic.AddInt64(&obj.ob_exports, 1)
	sbuf := PyByteArray_AS_STRING(self)
	slen := PyByteArray_GET_SIZE(self)

	if maxsplit < 0 {
		maxsplit = maxSsize
	}

	if Is(sep, Py_None) {
		list = stringlib_rsplit_whitespace[bytearrayStringlib](ts, self, sbuf[:slen], maxsplit)
		goto done
	}

	if getSimpleBuffer(ts, sep, &vsub) != 0 {
		goto done
	}

	list = stringlib_rsplit[bytearrayStringlib](ts, self, sbuf[:slen],
		vsub.Buf[:vsub.Len], maxsplit)
	releaseSimpleBuffer(ts, &vsub)

done:
	atomic.AddInt64(&obj.ob_exports, -1)
	return list
}

const bytearray_reverse__doc__ = "reverse($self, /)\n" +
	"--\n" +
	"\n" +
	"Reverse the order of the values in B in place."

func bytearray_reverse(ts *ThreadState, self Value) Value {
	var return_value Value

	return_value = bytearray_reverse_impl(ts, self)

	return return_value
}

// bytearray_reverse_impl is bytearray.reverse. orochi: C's pointers head
// and tail are offsets into the bytes.
func bytearray_reverse_impl(ts *ThreadState, self Value) Value {
	var swap byte
	var i, j int
	n := PyByteArray_GET_SIZE(self)

	j = n / 2
	buf := PyByteArray_AS_STRING(self)
	head := 0
	tail := head + n - 1
	for i = 0; i < j; i++ {
		swap = buf[head]
		buf[head] = buf[tail]
		head++
		buf[tail] = swap
		tail--
	}

	return Py_None
}

/*[python input]
class bytesvalue_converter(CConverter):
    type = 'int'
    converter = '_getbytevalue'
[python start generated code]*/

const bytearray_insert__doc__ = "insert($self, index, item, /)\n" +
	"--\n" +
	"\n" +
	"Insert a single item into the bytearray before the given index.\n" +
	"\n" +
	"  index\n" +
	"    The index where the value is to be inserted.\n" +
	"  item\n" +
	"    The item to be inserted."

func bytearray_insert(ts *ThreadState, self Value, args []Value) Value {
	var return_value Value
	var index int
	var item int
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "insert", nargs, 2, 2) {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		index = ival
	}
	if _getbytevalue(ts, args[1], &item) == 0 {
		goto exit
	}
	return_value = bytearray_insert_impl(ts, self, index, item)

exit:
	return return_value
}

func bytearray_insert_impl(ts *ThreadState, self Value, index int, item int) Value {
	if container_check_growth(ts, PyByteArray_GET_SIZE(self)) != 0 {
		return NULL
	}
	n := PyByteArray_GET_SIZE(self)
	var buf []byte

	if bytearray_resize_lock_held(ts, self, n+1) < 0 {
		return NULL
	}
	buf = PyByteArray_AS_STRING(self)

	if index < 0 {
		index += n
		if index < 0 {
			index = 0
		}
	}
	if index > n {
		index = n
	}
	copy(buf[index+1:n+1], buf[index:n]) // memmove
	buf[index] = byte(item)

	return Py_None
}

func bytearray_isalnum(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_isalnum[bytearrayStringlib](ts, self)
	return ret
}

func bytearray_isalpha(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_isalpha[bytearrayStringlib](ts, self)
	return ret
}

func bytearray_isascii(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_isascii[bytearrayStringlib](ts, self)
	return ret
}

func bytearray_isdigit(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_isdigit[bytearrayStringlib](ts, self)
	return ret
}

func bytearray_islower(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_islower[bytearrayStringlib](ts, self)
	return ret
}

func bytearray_isspace(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_isspace[bytearrayStringlib](ts, self)
	return ret
}

func bytearray_istitle(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_istitle[bytearrayStringlib](ts, self)
	return ret
}

func bytearray_isupper(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_isupper[bytearrayStringlib](ts, self)
	return ret
}

const bytearray_take_bytes__doc__ = "take_bytes($self, n=None, /)\n" +
	"--\n" +
	"\n" +
	"Take *n* bytes from the bytearray and return them as a bytes object.\n" +
	"\n" +
	"  n\n" +
	"    Bytes to take, negative indexes from end. None indicates all bytes."

// bytearray_take_bytes implements take_bytes: when fewer bytes are taken
// than left, the taken ones are copied out and the logical start advances;
// otherwise the taken ones keep the old backing (exactly sized) and the
// remaining ones move to a fresh, exact allocation.
func bytearray_take_bytes(ts *ThreadState, self Value, args []Value) Value {
	obj := _PyByteArray_CAST(self)
	if !_PyArg_CheckPositional(ts, "take_bytes", len(args), 0, 1) {
		return NULL
	}
	n := Py_None
	if len(args) != 0 {
		n = args[0]
	}

	var to_take int
	size := obj.ob_size
	if Is(n, Py_None) {
		to_take = size
	} else if _PyIndex_Check(n) {
		// Integer index, from start (zero, positive) or end (negative).
		to_take = PyNumber_AsSsize_t(ts, n, PyExc_IndexError)
		if to_take == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		// n.__index__() may have resized self; use the current size.
		size = obj.ob_size
		if to_take < 0 {
			to_take += size
		}
	} else {
		PyErr_SetString(ts, PyExc_TypeError, "n must be an integer or None")
		return NULL
	}

	if to_take < 0 || to_take > size {
		PyErr_Format(ts, PyExc_IndexError,
			"can't take %zd bytes outside size %zd",
			to_take, size)
		return NULL
	}

	// Exports may change the contents. No mutable bytes allowed.
	if !_canresize(ts, obj) {
		return NULL
	}

	if to_take == 0 || size == 0 {
		return bytes_get_empty()
	}

	remaining_length := size - to_take
	if obj.lent != nil {
		if remaining_length == 0 {
			// A new bytes object of the same memory.
			result := valueOf(newBytesObject(obj.lent.obSval))
			obj.lent, obj.ob_size, obj.ob_alloc = nil, 0, 0
			return result
		}
		bytearray_own(obj)
	}
	data := obj.ob_bytes[obj.ob_start : obj.ob_start+size]

	// optimization: If taking less than leaving, just copy the small to_take
	// portion out and move ob_start.
	if to_take < remaining_length {
		ret := bytesCopy(data[:to_take])
		obj.ob_start += to_take
		obj.ob_size = remaining_length
		return ret
	}

	var result Value
	if to_take >= bytearrayTakeMin && cap(obj.ob_bytes)-to_take <= to_take/8 {
		// The taken bytes keep the memory, as in C, where a bytes object
		// holds it. orochi: when little of it is lost; nothing refers to it
		// but obj, which has no exports and gets other memory below.
		result = bytesFromSlice(data[:to_take:to_take])
	} else {
		// Copy the taken bytes to a new bytes. Allocate and then copy so we
		// don't get a shared immortal one-character singleton!
		result = bytesCopyNew(data[:to_take])
	}

	// Move the remaining bytes to a fresh backing of the exact size.
	if remaining_length == 0 {
		obj.ob_bytes = nil
		obj.ob_start = 0
		obj.ob_size = 0
		obj.ob_alloc = 0
	} else {
		// orochi: PyMem_Malloc fails past allocTooLarge. The Go slice is one
		// byte longer than the payload, for the trailing NUL.
		if allocTooLarge(remaining_length + 1) {
			return NULL
		}
		backing := makeAlignedBytes(remaining_length + 1)
		copy(backing, data[to_take:])
		obj.ob_bytes = backing
		obj.ob_start = 0
		obj.ob_size = remaining_length
		obj.ob_alloc = remaining_length
		obj.ob_bytes[remaining_length] = '\x00' /* Trailing null byte */
	}
	return result
}

const bytearray_append__doc__ = "append($self, item, /)\n" +
	"--\n" +
	"\n" +
	"Append a single item to the end of the bytearray.\n" +
	"\n" +
	"  item\n" +
	"    The item to be appended."

func bytearray_append(ts *ThreadState, self Value, arg Value) Value {
	var return_value Value
	var item int

	if _getbytevalue(ts, arg, &item) == 0 {
		goto exit
	}
	return_value = bytearray_append_impl(ts, self, item)

exit:
	return return_value
}

func bytearray_append_impl(ts *ThreadState, self Value, item int) Value {
	if n := PyByteArray_GET_SIZE(self); n&1023 == 0 && container_check_growth(ts, n) != 0 {
		return NULL
	}
	n := PyByteArray_GET_SIZE(self)

	if bytearray_resize_lock_held(ts, self, n+1) < 0 {
		return NULL
	}

	PyByteArray_AS_STRING(self)[n] = byte(item)

	return Py_None
}

func bytearray_capitalize(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_capitalize[bytearrayStringlib](ts, self)
	return ret
}

func bytearray_center(ts *ThreadState, self Value, args []Value) Value {
	var ret Value
	ret = stringlib_center[bytearrayStringlib](ts, self, args)
	return ret
}

func bytearray_expandtabs(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var ret Value
	ret = stringlib_expandtabs[bytearrayStringlib](ts, self, args, kwnames)
	return ret
}

const bytearray_extend__doc__ = "extend($self, iterable_of_ints, /)\n" +
	"--\n" +
	"\n" +
	"Append all the items from the iterator or sequence to the end of the bytearray.\n" +
	"\n" +
	"  iterable_of_ints\n" +
	"    The iterable of items to append."

func bytearray_extend(ts *ThreadState, self Value, iterable_of_ints Value) Value {
	var return_value Value

	return_value = bytearray_extend_impl(ts, self, iterable_of_ints)

	return return_value
}

func bytearray_extend_impl(ts *ThreadState, self Value, iterable_of_ints Value) Value {
	obj := _PyByteArray_CAST(self)
	var it, item, bytearray_obj Value

	if PyBytes_CheckExact(iterable_of_ints) {
		bs := PyBytes_AS_STRING(iterable_of_ints)
		if len(bs) != 0 {
			size := obj.ob_size
			if size >= growthCheckSize && size+len(bs) >= obj.ob_alloc {
				// orochi: as in bytearray_iconcat_lock_held.
				if _PyIter_CheckBounds(ts, 0) != 0 {
					return NULL
				}
				size = obj.ob_size
			}
			if size > pyByteArraySizeMax-len(bs) {
				return PyErr_NoMemory(ts)
			}
			if size == 0 && len(bs) >= bytearrayTakeMin && len(bs) >= obj.ob_alloc &&
				atomic.LoadInt64(&obj.ob_exports) == 0 && !allocTooLarge(len(bs)+1) {
				// orochi: the first bytes of a buffer that take_bytes empties
				// (asyncio's StreamReader): memory of their size, which
				// take_bytes hands on, without the room to grow that
				// bytearray_resize_unchecked adds.
				// With many bytes it needs none until something else wants
				// them (lent), unless there is a memory limit, which would
				// not see the copy, or compiled functions, whose loops over
				// a bytearray are faster when they need not ask.
				if len(bs) >= bytearrayLendMin && memLimit.Load() == noMemoryLimit && aotRegistry.n.Load() == 0 {
					obj.lent, obj.ob_bytes = asBytes(iterable_of_ints), nil
				} else {
					backing := make([]byte, len(bs)+1)
					copy(backing, bs)
					obj.ob_bytes, obj.lent = backing, nil
				}
				obj.ob_start = 0
				obj.ob_size, obj.ob_alloc = len(bs), len(bs)
				return Py_None
			}
			if bytearray_resize_lock_held(ts, self, size+len(bs)) < 0 {
				return NULL
			}
			copy(PyByteArray_AS_STRING(self)[size:], bs)
		}
		return Py_None
	}
	if container_check_growth(ts, obj.ob_size) != 0 {
		return NULL
	}
	buf_size, len := 0, 0
	var value int
	var buf []byte
	stray, strayValue := -1, byte(0)

	/* bytearray_setslice code only accepts something supporting PEP 3118. */
	if PyObject_CheckBuffer(iterable_of_ints) {
		if bytearray_setslice(ts, obj, obj.ob_size, obj.ob_size, iterable_of_ints) == -1 {
			return NULL
		}

		return Py_None
	}

	it = PyObject_GetIter(ts, iterable_of_ints)
	if it.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_Format(ts, PyExc_TypeError,
				"can't extend bytearray with %.100s",
				Py_TYPE(iterable_of_ints).TpName)
		}
		return NULL
	}

	/* Try to determine the length of the argument. 32 is arbitrary. */
	buf_size = PyObject_LengthHint(ts, iterable_of_ints, 32)
	if buf_size == -1 {
		return NULL
	}

	bytearray_obj = PyByteArray_FromStringAndSize(ts, nil, buf_size)
	if bytearray_obj.IsNULL() {
		return NULL
	}
	buf = PyByteArray_AS_STRING(bytearray_obj)

	for {
		item = PyIter_Next(ts, it)
		if item.IsNULL() {
			break
		}
		if _getbytevalue(ts, item, &value) == 0 {
			if PyErr_ExceptionMatches(ts, PyExc_TypeError) && PyUnicode_Check(iterable_of_ints) {
				PyErr_Format(ts, PyExc_TypeError,
					"expected iterable of integers; got: 'str'")
			}
			return NULL
		}

		if len >= buf_size {
			var addition int
			if len == pyByteArraySizeMax {
				return PyErr_NoMemory(ts)
			}
			addition = 1
			if len != 0 {
				addition = len >> 1
			}
			if addition > pyByteArraySizeMax-len {
				buf_size = pyByteArraySizeMax
			} else {
				buf_size = len + addition
			}
			if bytearray_resize_lock_held(ts, bytearray_obj, buf_size) < 0 {
				return NULL
			}
			/* Recompute the `buf' pointer, since the resizing operation may
			   have invalidated it. */
			buf = PyByteArray_AS_STRING(bytearray_obj)
			if stray >= 0 && stray < len {
				buf[stray] = strayValue
				stray = -1
			}
		}
		// orochi: with C 3.15.3's growth (no +1), a growth of 0 at len == 1
		// leaves buf_size at len, so C writes this byte over the trailing
		// NUL, which lies in the capacity of buf, and the realloc of the
		// next resize carries it along. A resize here copies only the
		// logical bytes, so the byte is written again after it.
		if len == PyByteArray_GET_SIZE(bytearray_obj) {
			stray, strayValue = len, byte(value)
		}
		buf[:len+1][len] = byte(value)
		len++
	}

	if PyErr_Occurred(ts) != nil {
		return NULL
	}

	/* Resize down to exact size. */
	if bytearray_resize_lock_held(ts, bytearray_obj, len) < 0 {
		return NULL
	}
	if stray >= 0 && stray < len {
		PyByteArray_AS_STRING(bytearray_obj)[stray] = strayValue
	}

	if bytearray_setslice(ts, obj, obj.ob_size, obj.ob_size, bytearray_obj) == -1 {
		return NULL
	}

	return Py_None
}

const bytearray_pop__doc__ = "pop($self, index=-1, /)\n" +
	"--\n" +
	"\n" +
	"Remove and return a single item from B.\n" +
	"\n" +
	"  index\n" +
	"    The index from where to remove the item.\n" +
	"    -1 (the default value) means remove the last item.\n" +
	"\n" +
	"If no index argument is given, will pop the last item."

func bytearray_pop(ts *ThreadState, self Value, args []Value) Value {
	var return_value Value
	index := -1
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "pop", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		index = ival
	}
skip_optional:
	return_value = bytearray_pop_impl(ts, self, index)

exit:
	return return_value
}

func bytearray_pop_impl(ts *ThreadState, self Value, index int) Value {
	var value byte
	n := PyByteArray_GET_SIZE(self)
	var buf []byte

	if n == 0 {
		PyErr_SetString(ts, PyExc_IndexError,
			"pop from empty bytearray")
		return NULL
	}
	if index < 0 {
		index += PyByteArray_GET_SIZE(self)
	}
	if index < 0 || index >= PyByteArray_GET_SIZE(self) {
		PyErr_SetString(ts, PyExc_IndexError, "pop index out of range")
		return NULL
	}
	if !_canresize(ts, _PyByteArray_CAST(self)) {
		return NULL
	}

	buf = PyByteArray_AS_STRING(self)
	value = buf[index]
	copy(buf[index:n], buf[index+1:n+1]) // memmove, with the trailing NUL
	if bytearray_resize_lock_held(ts, self, n-1) < 0 {
		return NULL
	}

	return _PyLong_FromUnsignedChar(value)
}

const bytearray_remove__doc__ = "remove($self, value, /)\n" +
	"--\n" +
	"\n" +
	"Remove the first occurrence of a value in the bytearray.\n" +
	"\n" +
	"  value\n" +
	"    The value to remove."

func bytearray_remove(ts *ThreadState, self Value, arg Value) Value {
	var return_value Value
	var value int

	if _getbytevalue(ts, arg, &value) == 0 {
		goto exit
	}
	return_value = bytearray_remove_impl(ts, self, value)

exit:
	return return_value
}

func bytearray_remove_impl(ts *ThreadState, self Value, value int) Value {
	var where int
	n := PyByteArray_GET_SIZE(self)
	buf := PyByteArray_AS_STRING(self)

	where = ucslib_find_char(buf[:n], byte(value)) // stringlib_find_char(buf, n, value)
	if where < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "value not found in bytearray")
		return NULL
	}
	if !_canresize(ts, _PyByteArray_CAST(self)) {
		return NULL
	}

	copy(buf[where:n], buf[where+1:n+1]) // memmove, with the trailing NUL
	if bytearray_resize_lock_held(ts, self, n-1) < 0 {
		return NULL
	}

	return Py_None
}

// orochi: LEFTSTRIP, RIGHTSTRIP and BOTHSTRIP, which C defines here,
// are unicode_methods.go's (the same values; the package is one
// namespace).

func bytearray_strip_impl_helper(ts *ThreadState, self Value, bytes_ Value, striptype int) Value {
	var mysize, byteslen int
	var myptr []byte
	var bytesptr []byte
	var vbytes Py_buffer

	if Is(bytes_, Py_None) {
		bytesptr = []byte("\t\n\r\f\v ")
		byteslen = 6
	} else {
		if getSimpleBuffer(ts, bytes_, &vbytes) != 0 {
			return NULL
		}
		bytesptr = vbytes.Buf
		byteslen = vbytes.Len
	}
	myptr = PyByteArray_AS_STRING(self)
	mysize = PyByteArray_GET_SIZE(self)

	left := 0
	if striptype != RIGHTSTRIP {
		for left < mysize && bytes.IndexByte(bytesptr[:byteslen], myptr[left]) >= 0 {
			left++
		}
	}
	right := mysize
	if striptype != LEFTSTRIP {
		for {
			right--
			if !(right >= left && bytes.IndexByte(bytesptr[:byteslen], myptr[right]) >= 0) {
				break
			}
		}
		right++
	}
	if !Is(bytes_, Py_None) {
		releaseSimpleBuffer(ts, &vbytes)
	}
	return PyByteArray_FromStringAndSize(ts, myptr[left:], right-left)
}

const bytearray_strip__doc__ = "strip($self, bytes=None, /)\n" +
	"--\n" +
	"\n" +
	"Strip leading and trailing bytes contained in the argument.\n" +
	"\n" +
	"If the argument is omitted or None, strip leading and trailing ASCII\n" +
	"whitespace."

// orochi: the Argument Clinic code of strip, lstrip and rstrip is
// bytearray_strip_args (C has a generated copy for each, which differ in
// the name and the impl).
func bytearray_strip_args(ts *ThreadState, self Value, args []Value, name string,
	impl func(ts *ThreadState, self Value, bytes_ Value) Value) Value {
	var return_value Value
	bytes_ := Py_None
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, name, nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	bytes_ = args[0]
skip_optional:
	return_value = impl(ts, self, bytes_)

exit:
	return return_value
}

func bytearray_strip(ts *ThreadState, self Value, args []Value) Value {
	return bytearray_strip_args(ts, self, args, "strip", bytearray_strip_impl)
}

func bytearray_strip_impl(ts *ThreadState, self Value, bytes_ Value) Value {
	return bytearray_strip_impl_helper(ts, self, bytes_, BOTHSTRIP)
}

func bytearray_swapcase(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_swapcase[bytearrayStringlib](ts, self)
	return ret
}

func bytearray_title(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_title[bytearrayStringlib](ts, self)
	return ret
}

func bytearray_upper(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_upper[bytearrayStringlib](ts, self)
	return ret
}

func bytearray_lower(ts *ThreadState, self Value) Value {
	var ret Value
	ret = stringlib_lower[bytearrayStringlib](ts, self)
	return ret
}

func bytearray_zfill(ts *ThreadState, self Value, arg Value) Value {
	var ret Value
	ret = stringlib_zfill[bytearrayStringlib](ts, self, arg)
	return ret
}

const bytearray_lstrip__doc__ = "lstrip($self, bytes=None, /)\n" +
	"--\n" +
	"\n" +
	"Strip leading bytes contained in the argument.\n" +
	"\n" +
	"If the argument is omitted or None, strip leading ASCII whitespace."

func bytearray_lstrip(ts *ThreadState, self Value, args []Value) Value {
	return bytearray_strip_args(ts, self, args, "lstrip", bytearray_lstrip_impl)
}

func bytearray_lstrip_impl(ts *ThreadState, self Value, bytes_ Value) Value {
	return bytearray_strip_impl_helper(ts, self, bytes_, LEFTSTRIP)
}

const bytearray_rstrip__doc__ = "rstrip($self, bytes=None, /)\n" +
	"--\n" +
	"\n" +
	"Strip trailing bytes contained in the argument.\n" +
	"\n" +
	"If the argument is omitted or None, strip trailing ASCII whitespace."

func bytearray_rstrip(ts *ThreadState, self Value, args []Value) Value {
	return bytearray_strip_args(ts, self, args, "rstrip", bytearray_rstrip_impl)
}

func bytearray_rstrip_impl(ts *ThreadState, self Value, bytes_ Value) Value {
	return bytearray_strip_impl_helper(ts, self, bytes_, RIGHTSTRIP)
}

const bytearray_decode__doc__ = "decode($self, /, encoding='utf-8', errors='strict')\n" +
	"--\n" +
	"\n" +
	"Decode the bytearray using the codec registered for encoding.\n" +
	"\n" +
	"  encoding\n" +
	"    The encoding with which to decode the bytearray.\n" +
	"  errors\n" +
	"    The error handling scheme to use for the handling of decoding\n" +
	"    errors.  The default is 'strict' meaning that decoding errors\n" +
	"    raise a UnicodeDecodeError.  Other possible values are 'ignore'\n" +
	"    and 'replace' as well as any other name registered with\n" +
	"    codecs.register_error that can handle UnicodeDecodeErrors."

var bytearray_decode_parser = _PyArg_Parser{keywords: []string{"encoding", "errors"}, fname: "decode"}

func bytearray_decode(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	var argsbuf [2]Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 0
	var encoding cstring // NULL
	var errors cstring   // NULL

	if len(args) == 0 {
		return bytearray_decode_impl(ts, self, encoding, errors)
	}
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &bytearray_decode_parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		if !arg_as_cstr(ts, "decode", "argument 'encoding'", args[0], &encoding) {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !arg_as_cstr(ts, "decode", "argument 'errors'", args[1], &errors) {
		goto exit
	}
skip_optional_pos:
	return_value = bytearray_decode_impl(ts, self, encoding, errors)

exit:
	return return_value
}

func bytearray_decode_impl(ts *ThreadState, self Value, encoding cstring,
	errors cstring) Value {
	if b := PyByteArray_AS_STRING(self); encoding.isNULL() && errors.isNULL() && PyByteArray_CheckExact(self) && len(b) <= 256 && ucs1lib_find_max_char(b) < 128 {
		// orochi: UTF-8 is the default, and no codec, view or copy is needed.
		return newStrPiece(ucsString(b), true).value()
	}
	if encoding.isNULL() {
		encoding = cstr(PyUnicode_GetDefaultEncoding())
	}
	return PyUnicode_FromEncodedObject(ts, self, encoding, errors)
}

const alloc_doc = "B.__alloc__() -> int\n" +
	"\n" +
	"Return the number of bytes actually allocated."

func bytearray_alloc(ts *ThreadState, op Value) Value {
	self := _PyByteArray_CAST(op)
	alloc := self.ob_alloc
	if alloc > 0 {
		alloc += pyBytesObjectSize
	}
	return PyLong_FromSsize_t(alloc)
}

const bytearray_join__doc__ = "join($self, iterable_of_bytes, /)\n" +
	"--\n" +
	"\n" +
	"Concatenate any number of bytes/bytearray objects.\n" +
	"\n" +
	"The bytearray whose method is called is inserted in between each\n" +
	"pair.\n" +
	"\n" +
	"The result is returned as a new bytearray object."

func bytearray_join(ts *ThreadState, self Value, iterable_of_bytes Value) Value {
	var return_value Value

	return_value = bytearray_join_impl(ts, self, iterable_of_bytes)

	return return_value
}

func bytearray_join_impl(ts *ThreadState, self Value, iterable_of_bytes Value) Value {
	var ret Value
	obj := _PyByteArray_CAST(self)
	atomic.AddInt64(&obj.ob_exports, 1) // this protects `self` from being cleared/resized if `iterable_of_bytes` is a custom iterator
	ret = stringlib_bytes_join[bytearrayStringlib](ts, self, iterable_of_bytes)
	atomic.AddInt64(&obj.ob_exports, -1) // unexport `self`
	return ret
}

func bytearray_ljust(ts *ThreadState, self Value, args []Value) Value {
	var ret Value
	ret = stringlib_ljust[bytearrayStringlib](ts, self, args)
	return ret
}

func bytearray_rjust(ts *ThreadState, self Value, args []Value) Value {
	var ret Value
	ret = stringlib_rjust[bytearrayStringlib](ts, self, args)
	return ret
}

const bytearray_splitlines__doc__ = "splitlines($self, /, keepends=False)\n" +
	"--\n" +
	"\n" +
	"Return a list of the lines in the bytearray, breaking at line boundaries.\n" +
	"\n" +
	"Line breaks are not included in the resulting list unless keepends\n" +
	"is given and true."

var bytearray_splitlines_parser = _PyArg_Parser{keywords: []string{"keepends"}, fname: "splitlines"}

func bytearray_splitlines(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	var argsbuf [1]Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 0
	keepends := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &bytearray_splitlines_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	keepends = PyObject_IsTrue(ts, args[0])
	if keepends < 0 {
		goto exit
	}
skip_optional_pos:
	return_value = bytearray_splitlines_impl(ts, self, keepends)

exit:
	return return_value
}

func bytearray_splitlines_impl(ts *ThreadState, self Value, keepends int) Value {
	return stringlib_splitlines[bytearrayStringlib](ts,
		self, PyByteArray_AS_STRING(self),
		keepends,
	)
}

const bytearray_fromhex__doc__ = "fromhex($type, string, /)\n" +
	"--\n" +
	"\n" +
	"Create a bytearray object from a string of hexadecimal numbers.\n" +
	"\n" +
	"Spaces between two numbers are accepted.\n" +
	"Example:\n" +
	"    bytearray.fromhex('B9 01EF') -> bytearray(b'\\\\xb9\\\\x01\\\\xef')"

func bytearray_fromhex(ts *ThreadState, typ Value, string Value) Value {
	var return_value Value

	return_value = bytearray_fromhex_impl(ts, asType(typ), string)

	return return_value
}

func bytearray_fromhex_impl(ts *ThreadState, typ *TypeObject, string Value) Value {
	use_bytearray := 0
	if typ == &PyByteArray_Type {
		use_bytearray = 1
	}
	result := _PyBytes_FromHex(ts, string, use_bytearray)
	if typ != &PyByteArray_Type && !result.IsNULL() {
		result = PyObject_CallOneArg(ts, typeValue(typ), result)
	}
	return result
}

const bytearray_hex__doc__ = "hex($self, /, sep=<unrepresentable>, bytes_per_sep=1)\n" +
	"--\n" +
	"\n" +
	"Create a string of hexadecimal numbers from a bytearray object.\n" +
	"\n" +
	"  sep\n" +
	"    An optional single character or byte to separate hex bytes.\n" +
	"  bytes_per_sep\n" +
	"    How many bytes between separators.  Positive values count from\n" +
	"    the right, negative values count from the left.\n" +
	"\n" +
	"Example:\n" +
	">>> value = bytearray([0xb9, 0x01, 0xef])\n" +
	">>> value.hex()\n" +
	"'b901ef'\n" +
	">>> value.hex(':')\n" +
	"'b9:01:ef'\n" +
	">>> value.hex(':', 2)\n" +
	"'b9:01ef'\n" +
	">>> value.hex(':', -2)\n" +
	"'b901:ef'"

var bytearray_hex_parser = _PyArg_Parser{keywords: []string{"sep", "bytes_per_sep"}, fname: "hex"}

func bytearray_hex(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	var argsbuf [2]Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	noptargs := len(args) - 0
	var sep Value
	bytes_per_sep := 1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &bytearray_hex_parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		sep = args[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		bytes_per_sep = ival
	}
skip_optional_pos:
	return_value = bytearray_hex_impl(ts, self, sep, bytes_per_sep)

exit:
	return return_value
}

func bytearray_hex_impl(ts *ThreadState, self Value, sep Value, bytes_per_sep int) Value {
	argbuf := PyByteArray_AS_STRING(self)
	arglen := PyByteArray_GET_SIZE(self)
	// Prevent 'self' from being freed if computing len(sep) mutates 'self'
	// in _Py_strhex_with_sep().
	// See: https://github.com/python/cpython/issues/143195.
	obj := _PyByteArray_CAST(self)
	atomic.AddInt64(&obj.ob_exports, 1)
	res := _Py_strhex_with_sep(ts, argbuf[:arglen], sep, bytes_per_sep)
	atomic.AddInt64(&obj.ob_exports, -1)
	return res
}

// bytearray_common_reduce is the reduction of self for the pickle
// protocol proto, which __reduce__ and __reduce_ex__ share.
// orochi: C's static _common_reduce, renamed, as typeobject.c has its own.
func bytearray_common_reduce(ts *ThreadState, self Value, proto int) Value {
	var state Value
	var buf []byte

	state = _PyObject_GetState(ts, self)
	if state.IsNULL() {
		return NULL
	}

	if PyByteArray_GET_SIZE(self) == 0 {
		// Py_BuildValue("(O()N)", Py_TYPE(self), state)
		return PyTuple_Pack(typeValue(Py_TYPE(self)), emptyTuple.value(), state)
	}
	buf = PyByteArray_AS_STRING(self)
	if proto < 3 {
		/* use str based reduction for backwards compatibility with Python 2.x */
		latin1 := PyUnicode_DecodeLatin1(ts, string(buf), cstring{})
		// Py_BuildValue("(O(Ns)N)", Py_TYPE(self), latin1, "latin-1", state)
		if latin1.IsNULL() {
			return NULL
		}
		return PyTuple_Pack(typeValue(Py_TYPE(self)),
			PyTuple_Pack(latin1, PyUnicode_FromString("latin-1")), state)
	} else {
		/* use more efficient byte based reduction */
		// Py_BuildValue("(O(y#)N)", Py_TYPE(self), buf, Py_SIZE(self), state)
		return PyTuple_Pack(typeValue(Py_TYPE(self)),
			PyTuple_Pack(bytesCopy(buf)), state)
	}
}

const bytearray_reduce__doc__ = "__reduce__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return state information for pickling."

func bytearray_reduce(ts *ThreadState, self Value) Value {
	var return_value Value

	return_value = bytearray_reduce_impl(ts, self)

	return return_value
}

func bytearray_reduce_impl(ts *ThreadState, self Value) Value {
	return bytearray_common_reduce(ts, self, 2)
}

const bytearray_reduce_ex__doc__ = "__reduce_ex__($self, proto=0, /)\n" +
	"--\n" +
	"\n" +
	"Return state information for pickling."

func bytearray_reduce_ex(ts *ThreadState, self Value, args []Value) Value {
	var return_value Value
	proto := 0
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "__reduce_ex__", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	proto = PyLong_AsInt(ts, args[0])
	if proto == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = bytearray_reduce_ex_impl(ts, self, proto)

exit:
	return return_value
}

func bytearray_reduce_ex_impl(ts *ThreadState, self Value, proto int) Value {
	return bytearray_common_reduce(ts, self, proto)
}

const bytearray_sizeof__doc__ = "__sizeof__($self, /)\n" +
	"--\n" +
	"\n" +
	"Returns the size of the bytearray object in memory, in bytes."

func bytearray_sizeof(ts *ThreadState, self Value) Value {
	return bytearray_sizeof_impl(ts, self)
}

func bytearray_sizeof_impl(ts *ThreadState, self Value) Value {
	res := Py_TYPE(self).TpBasicsize // _PyObject_SIZE(Py_TYPE(self))
	alloc := _PyByteArray_CAST(self).ob_alloc
	if alloc > 0 {
		res += pyBytesObjectSize + alloc
	}
	return PyLong_FromSsize_t(res)
}

// bytearray_methods are the methods of bytearray, in C's order.
var bytearray_methods = []PyMethodDef{
	{MlName: "__alloc__", MlMeth: methNoargs(bytearray_alloc), MlFlags: METH_NOARGS, MlDoc: alloc_doc},
	{MlName: "__reduce__", MlMeth: methNoargs(bytearray_reduce), MlFlags: METH_NOARGS, MlDoc: bytearray_reduce__doc__},
	{MlName: "__reduce_ex__", MlMeth: methFastcall(bytearray_reduce_ex), MlFlags: METH_FASTCALL, MlDoc: bytearray_reduce_ex__doc__},
	{MlName: "__sizeof__", MlMeth: methNoargs(bytearray_sizeof), MlFlags: METH_NOARGS, MlDoc: bytearray_sizeof__doc__},
	{MlName: "append", MlMeth: methO(bytearray_append), MlFlags: METH_O, MlDoc: bytearray_append__doc__},
	{MlName: "capitalize", MlMeth: methNoargs(bytearray_capitalize), MlFlags: METH_NOARGS, MlDoc: _Py_capitalize__doc__},
	{MlName: "center", MlMeth: methFastcall(bytearray_center), MlFlags: METH_FASTCALL,
		MlDoc: stringlib_center__doc__},
	{MlName: "clear", MlMeth: methNoargs(bytearray_clear), MlFlags: METH_NOARGS, MlDoc: bytearray_clear__doc__},
	{MlName: "copy", MlMeth: methNoargs(bytearray_copy), MlFlags: METH_NOARGS, MlDoc: bytearray_copy__doc__},
	{MlName: "count", MlMeth: methFastcall(bytearray_count), MlFlags: METH_FASTCALL, MlDoc: bytearray_count__doc__},
	{MlName: "decode", MlMeth: methFastcallKw(bytearray_decode), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytearray_decode__doc__},
	{MlName: "endswith", MlMeth: methFastcall(bytearray_endswith), MlFlags: METH_FASTCALL, MlDoc: bytearray_endswith__doc__},
	{MlName: "expandtabs", MlMeth: methFastcallKw(bytearray_expandtabs),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: stringlib_expandtabs__doc__},
	{MlName: "extend", MlMeth: methO(bytearray_extend), MlFlags: METH_O, MlDoc: bytearray_extend__doc__},
	{MlName: "find", MlMeth: methFastcall(bytearray_find), MlFlags: METH_FASTCALL, MlDoc: bytearray_find__doc__},
	{MlName: "fromhex", MlMeth: methO(bytearray_fromhex), MlFlags: METH_O | METH_CLASS, MlDoc: bytearray_fromhex__doc__},
	{MlName: "hex", MlMeth: methFastcallKw(bytearray_hex), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytearray_hex__doc__},
	{MlName: "index", MlMeth: methFastcall(bytearray_index), MlFlags: METH_FASTCALL, MlDoc: bytearray_index__doc__},
	{MlName: "insert", MlMeth: methFastcall(bytearray_insert), MlFlags: METH_FASTCALL, MlDoc: bytearray_insert__doc__},
	{MlName: "isalnum", MlMeth: methNoargs(bytearray_isalnum), MlFlags: METH_NOARGS, MlDoc: _Py_isalnum__doc__},
	{MlName: "isalpha", MlMeth: methNoargs(bytearray_isalpha), MlFlags: METH_NOARGS, MlDoc: _Py_isalpha__doc__},
	{MlName: "isascii", MlMeth: methNoargs(bytearray_isascii), MlFlags: METH_NOARGS, MlDoc: _Py_isascii__doc__},
	{MlName: "isdigit", MlMeth: methNoargs(bytearray_isdigit), MlFlags: METH_NOARGS, MlDoc: _Py_isdigit__doc__},
	{MlName: "islower", MlMeth: methNoargs(bytearray_islower), MlFlags: METH_NOARGS, MlDoc: _Py_islower__doc__},
	{MlName: "isspace", MlMeth: methNoargs(bytearray_isspace), MlFlags: METH_NOARGS, MlDoc: _Py_isspace__doc__},
	{MlName: "istitle", MlMeth: methNoargs(bytearray_istitle), MlFlags: METH_NOARGS, MlDoc: _Py_istitle__doc__},
	{MlName: "isupper", MlMeth: methNoargs(bytearray_isupper), MlFlags: METH_NOARGS, MlDoc: _Py_isupper__doc__},
	{MlName: "join", MlMeth: methO(bytearray_join), MlFlags: METH_O, MlDoc: bytearray_join__doc__},
	{MlName: "ljust", MlMeth: methFastcall(bytearray_ljust), MlFlags: METH_FASTCALL,
		MlDoc: stringlib_ljust__doc__},
	{MlName: "lower", MlMeth: methNoargs(bytearray_lower), MlFlags: METH_NOARGS, MlDoc: _Py_lower__doc__},
	{MlName: "lstrip", MlMeth: methFastcall(bytearray_lstrip), MlFlags: METH_FASTCALL, MlDoc: bytearray_lstrip__doc__},
	{MlName: "maketrans", MlMeth: methFastcall(bytearray_maketrans), MlFlags: METH_FASTCALL | METH_STATIC, MlDoc: bytearray_maketrans__doc__},
	{MlName: "partition", MlMeth: methO(bytearray_partition), MlFlags: METH_O, MlDoc: bytearray_partition__doc__},
	{MlName: "pop", MlMeth: methFastcall(bytearray_pop), MlFlags: METH_FASTCALL, MlDoc: bytearray_pop__doc__},
	{MlName: "remove", MlMeth: methO(bytearray_remove), MlFlags: METH_O, MlDoc: bytearray_remove__doc__},
	{MlName: "replace", MlMeth: methFastcallKw(bytearray_replace), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytearray_replace__doc__},
	{MlName: "removeprefix", MlMeth: methO(bytearray_removeprefix), MlFlags: METH_O, MlDoc: bytearray_removeprefix__doc__},
	{MlName: "removesuffix", MlMeth: methO(bytearray_removesuffix), MlFlags: METH_O, MlDoc: bytearray_removesuffix__doc__},
	{MlName: "resize", MlMeth: methO(bytearray_resize), MlFlags: METH_O, MlDoc: bytearray_resize__doc__},
	{MlName: "reverse", MlMeth: methNoargs(bytearray_reverse), MlFlags: METH_NOARGS, MlDoc: bytearray_reverse__doc__},
	{MlName: "rfind", MlMeth: methFastcall(bytearray_rfind), MlFlags: METH_FASTCALL, MlDoc: bytearray_rfind__doc__},
	{MlName: "rindex", MlMeth: methFastcall(bytearray_rindex), MlFlags: METH_FASTCALL, MlDoc: bytearray_rindex__doc__},
	{MlName: "rjust", MlMeth: methFastcall(bytearray_rjust), MlFlags: METH_FASTCALL,
		MlDoc: stringlib_rjust__doc__},
	{MlName: "rpartition", MlMeth: methO(bytearray_rpartition), MlFlags: METH_O, MlDoc: bytearray_rpartition__doc__},
	{MlName: "rsplit", MlMeth: methFastcallKw(bytearray_rsplit), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytearray_rsplit__doc__},
	{MlName: "rstrip", MlMeth: methFastcall(bytearray_rstrip), MlFlags: METH_FASTCALL, MlDoc: bytearray_rstrip__doc__},
	{MlName: "take_bytes", MlMeth: methFastcall(bytearray_take_bytes), MlFlags: METH_FASTCALL, MlDoc: bytearray_take_bytes__doc__},
	{MlName: "split", MlMeth: methFastcallKw(bytearray_split), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytearray_split__doc__},
	{MlName: "splitlines", MlMeth: methFastcallKw(bytearray_splitlines), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytearray_splitlines__doc__},
	{MlName: "startswith", MlMeth: methFastcall(bytearray_startswith), MlFlags: METH_FASTCALL, MlDoc: bytearray_startswith__doc__},
	{MlName: "strip", MlMeth: methFastcall(bytearray_strip), MlFlags: METH_FASTCALL, MlDoc: bytearray_strip__doc__},
	{MlName: "swapcase", MlMeth: methNoargs(bytearray_swapcase), MlFlags: METH_NOARGS, MlDoc: _Py_swapcase__doc__},
	{MlName: "title", MlMeth: methNoargs(bytearray_title), MlFlags: METH_NOARGS, MlDoc: _Py_title__doc__},
	{MlName: "translate", MlMeth: methFastcallKw(bytearray_translate), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: bytearray_translate__doc__},
	{MlName: "upper", MlMeth: methNoargs(bytearray_upper), MlFlags: METH_NOARGS, MlDoc: _Py_upper__doc__},
	{MlName: "zfill", MlMeth: methO(bytearray_zfill), MlFlags: METH_O, MlDoc: stringlib_zfill__doc__},
}

func bytearray_mod_lock_held(ts *ThreadState, v, w Value) Value {
	if !PyByteArray_Check(v) {
		return Py_NotImplemented
	}

	self := _PyByteArray_CAST(v)
	/* Increase exports to prevent bytearray storage from changing during op. */
	atomic.AddInt64(&self.ob_exports, 1)
	res := _PyBytes_FormatEx(ts,
		PyByteArray_AS_STRING(v), PyByteArray_GET_SIZE(v), w, 1,
	)
	atomic.AddInt64(&self.ob_exports, -1)
	return res
}

func bytearray_mod(ts *ThreadState, v, w Value) Value {
	var ret Value
	ret = bytearray_mod_lock_held(ts, v, w)
	return ret
}

const bytearray_doc = "bytearray(iterable_of_ints) -> bytearray\n" +
	"bytearray(string, encoding[, errors]) -> bytearray\n" +
	"bytearray(bytes_or_buffer) -> mutable copy of bytes_or_buffer\n" +
	"bytearray(int) -> bytes array of size given by the parameter initialized with null bytes\n" +
	"bytearray() -> empty bytes array\n" +
	"\n" +
	"Construct a mutable bytearray object from:\n" +
	"  - an iterable yielding integers in range(256)\n" +
	"  - a text string encoded using the specified encoding\n" +
	"  - a bytes or a buffer object\n" +
	"  - any object implementing the buffer API.\n" +
	"  - an integer"

/*********************** Bytearray Iterator ****************************/

// bytesiterobject is an iterator over a bytearray.
type bytesiterobject struct {
	Object
	it_index int
	it_seq   *PyByteArrayObject /* Set to NULL when iterator is exhausted */
}

func bytearrayiter_next(ts *ThreadState, self Value) Value {
	it := cast[bytesiterobject](self.O)
	var val int

	index := it.it_index
	if index < 0 {
		return NULL
	}
	seq := it.it_seq

	if index < seq.ob_size {
		val = int(PyByteArray_AS_STRING(seq.value())[index])
	} else {
		val = -1
	}

	if val == -1 {
		it.it_index = -1
		it.it_seq = nil
		return NULL
	}
	it.it_index = index + 1
	return _PyLong_FromUnsignedChar(byte(val))
}

func bytearrayiter_length_hint(ts *ThreadState, self Value) Value {
	it := cast[bytesiterobject](self.O)
	len := 0
	index := it.it_index
	if index >= 0 {
		len = PyByteArray_GET_SIZE(it.it_seq.value()) - index
		if len < 0 {
			len = 0
		}
	}
	return PyLong_FromSsize_t(len)
}

// orochi: length_hint_doc and setstate_doc, which C defines here, are
// setobject.go's and rangeobject.go's (the same text).

func bytearrayiter_reduce(ts *ThreadState, self Value) Value {
	iter := _PyEval_GetBuiltin(ts, _Py_ID.iter)
	if iter.IsNULL() {
		return NULL // Py_BuildValue("N...", NULL, ...)
	}

	/* _PyEval_GetBuiltin can invoke arbitrary code,
	 * call must be before access of iterator pointers.
	 * see issue #101765 */
	it := cast[bytesiterobject](self.O)
	index := it.it_index
	if index >= 0 {
		// Py_BuildValue("N(O)n", iter, it->it_seq, index)
		return PyTuple_Pack(iter, PyTuple_Pack(it.it_seq.value()), PyLong_FromSsize_t(index))
	}
	// Py_BuildValue("N(())", iter)
	return PyTuple_Pack(iter, PyTuple_Pack(emptyTuple.value()))
}

func bytearrayiter_setstate(ts *ThreadState, self Value, state Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	index := PyLong_AsSsize_t(ts, state)
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	it := cast[bytesiterobject](self.O)
	if it.it_index >= 0 {
		if index < -1 {
			index = -1
		} else {
			size := PyByteArray_GET_SIZE(it.it_seq.value())
			if index > size {
				index = size /* iterator at end */
			}
		}
		it.it_index = index
	}
	return Py_None
}

var bytearrayiter_methods = []PyMethodDef{
	{MlName: "__length_hint__", MlMeth: methNoargs(bytearrayiter_length_hint), MlFlags: METH_NOARGS,
		MlDoc: length_hint_doc},
	{MlName: "__reduce__", MlMeth: methNoargs(bytearrayiter_reduce), MlFlags: METH_NOARGS,
		MlDoc: bytearray_reduce__doc__},
	{MlName: "__setstate__", MlMeth: methO(bytearrayiter_setstate), MlFlags: METH_O,
		MlDoc: setstate_doc},
}

func bytearray_iter(ts *ThreadState, seq Value) Value {
	var it *bytesiterobject

	if !PyByteArray_Check(seq) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	it = &bytesiterobject{Object: Object{ObType: &PyByteArrayIter_Type}} // PyObject_GC_New
	it.it_index = 0                                                      // -1 indicates exhausted
	it.it_seq = _PyByteArray_CAST(seq)
	return valueOf(it)
}

var byteArray_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbRemainder: bytearray_mod,
	},
	PySequenceMethods: PySequenceMethods{
		SqLength:        bytearray_length,
		SqConcat:        PyByteArray_Concat,
		SqRepeat:        bytearray_repeat,
		SqItem:          bytearray_getitem,
		SqAssItem:       bytearray_setitem,
		SqContains:      bytearray_contains,
		SqInplaceConcat: bytearray_iconcat,
		SqInplaceRepeat: bytearray_irepeat,
	},
	PyMappingMethods: PyMappingMethods{
		MpLength:       bytearray_length,
		MpSubscript:    bytearray_subscript,
		MpAssSubscript: bytearray_ass_subscript,
	},
	PyBufferProcs: PyBufferProcs{
		BfGetbuffer:     bytearray_getbuffer,
		BfReleasebuffer: bytearray_releasebuffer,
	},
}

func init() {
	PyByteArray_Type = TypeObject{
		TpName:      "bytearray",
		TpBasicsize: 64, // sizeof(PyByteArrayObject)
		TpItemsize:  0,
		TpRepr:      bytearray_repr,
		TypeSlots:   &byteArray_slots,
		TpStr:       bytearray_str,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			_Py_TPFLAGS_MATCH_SELF,
		TpDoc:         bytearray_doc,
		TpRichcompare: bytearray_richcompare,
		TpIter:        bytearray_iter,
		TpMethods:     bytearray_methods,
		TpInit:        bytearray___init__,
		TpNew:         PyType_GenericNew,
		TpVectorcall:  bytearray_vectorcall,
		layout:        layoutOf[PyByteArrayObject](0),
	}
	PyByteArrayIter_Type = TypeObject{
		fastIter:    fastIterByteArray,
		TpName:      "bytearray_iterator",
		TpBasicsize: 32, // sizeof(bytesiterobject)
		TpItemsize:  0,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  bytearrayiter_next,
		TpMethods:   bytearrayiter_methods,
		layout:      layoutOf[bytesiterobject](0),
	}
	registerStaticType(&PyByteArray_Type)
	memoryview_register_exporter(bytearray_releasebuffer, func(obj *Object) *memoryview_exports {
		return &cast[PyByteArrayObject](obj).views
	}, func(obj *Object) *memoryview_counters {
		self := cast[PyByteArrayObject](obj)
		self.scanCounts.total = &self.ob_exports
		return &self.scanCounts
	})
	registerStaticType(&PyByteArrayIter_Type)
}
