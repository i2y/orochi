// Translates Modules/zlibmodule.c of CPython 3.15.3 with
// Modules/clinic/zlibmodule.c.h (where zlibmodule.c includes it) and the
// blocks output buffer of Include/internal/pycore_blocks_output_buffer.h:
// the built-in module zlib (compress, decompress, compressobj,
// decompressobj, adler32, crc32, the Compress and Decompress objects,
// _ZlibDecompressor, which gzip and zipfile use, the constants and
// zlib.error), over internal/zlib, a Go translation of zlib 1.4.
//
// orochi: how this differs from CPython:
//   - zlib is internal/zlib, a translation of zlib 1.4, where the CPython
//     this is compared with links the system's zlib (1.2.12 on macOS):
//     ZLIB_VERSION and ZLIB_RUNTIME_VERSION say "1.4", the version of the
//     zlib the module runs on. zlib's check of the version that
//     deflateInit2 and inflateInit2 make in C (deflateInit2_ and
//     inflateInit2_ compare ZLIB_VERSION and sizeof(z_stream) with the
//     library's) has no counterpart, so Z_VERSION_ERROR never happens;
//     zlib_error keeps its branch.
//   - z_stream is zlib.Stream, whose In is next_in and avail_in (the input
//     from next_in on, avail_in bytes long) and whose Out is next_out and
//     avail_out (the free space from next_out on); zlib advances them by
//     reslicing from the front, and avail_in and avail_out are their
//     lengths. A pointer that the C code keeps into a buffer (next_in and
//     next_out between calls, ibuf, the next_posi of a _Uint32Window, the
//     input of a _ZlibDecompressor) is a slice that starts there and whose
//     capacity reaches the end of the buffer, so that the arithmetic of C's
//     pointers is arithmetic of capacities: buf + len - next_in is
//     cap(zst.In), next_out - buf is len(buf) - cap(zst.Out), and a slice
//     of the buffer from such a pointer on reslices it up to its capacity.
//     A NULL next_in is a nil In. zlib refuses a NULL next_out
//     (Z_STREAM_ERROR) and a NULL dictionary, adler32 and crc32 return
//     their initial values for a NULL buffer, and Go's empty slices may be
//     nil where C's pointers to empty buffers are not NULL: the output
//     buffers here are never nil (zlibBytesData), nor are the
//     dictionaries and the data of adler32 and crc32 (zlibBufferBytes).
//     zst.msg is zst.Msg, the empty string where C's is NULL (zlib never
//     sets an empty message).
//   - zlib's allocation hooks (zalloc, zfree and opaque, which the module
//     sets to PyZlib_Malloc and PyZlib_Free) are left out: Go's zlib
//     allocates with new and make, which do not fail as C's allocation
//     does with Z_MEM_ERROR; the branches of Z_MEM_ERROR stay.
//   - The types (zlib.Compress, zlib.Decompress and zlib._ZlibDecompressor)
//     are static types (registerStaticType), shared by all interpreters, with
//     CPython's names, slots, flags, sizes and docstrings. CPython makes them
//     heap types per module object with PyType_FromModuleAndSpec. They stand
//     for those heap types (see specSlots of TypeObject): Python code sees
//     the __flags__ and the __module__ of heap types, but every zlib module
//     object of every interpreter has the same types. The Go names of
//     Compress and Decompress are those of the static types that CPython had
//     before they became heap types (Comptype, Decomptype);
//     _ZlibDecompressor's is the one its clinic class names
//     (ZlibDecompressorType).
//   - The module state (zlibstate: the types and zlib.error) is one per
//     interpreter, made when it is first needed (zlib_get_state, by
//     zlib_exec, which makes zlib.error in C, or by a method, whose static
//     type cannot lead to the module that C's PyType_GetModuleState and
//     PyType_GetModule find). So a second zlib module object of an
//     interpreter (after del sys.modules['zlib']) has the same zlib.error,
//     where CPython makes a new one.
//   - The lock of a compression or decompression object (C's
//     PyThread_type_lock) is a zlibLock, a PyMutex (lock.go): the locks of
//     Python/thread_pthread.h are not translated, so zlibAllocateLock,
//     zlibAcquireLock and zlibReleaseLock do what the module asks of
//     PyThread_allocate_lock, PyThread_acquire_lock and
//     PyThread_release_lock. ENTER_ZLIB and LEAVE_ZLIB are functions that
//     take the lock (and ENTER_ZLIB the thread state of the caller).
//     Py_BEGIN_ALLOW_THREADS and Py_END_ALLOW_THREADS are
//     PyEval_SaveThread and PyEval_RestoreThread of the thread state of the
//     caller.
//   - The bytes objects that C fills in (the blocks of the output buffer,
//     the output of _ZlibDecompressor, unused_data) are written through
//     bytesData before anything else sees them (bytesobject.go's rule);
//     _PyBytes_Resize makes a new object (bytesobject.go). The input
//     buffer of _ZlibDecompressor (PyMem_Malloc and PyMem_Realloc) is a
//     []byte, and an allocation past allocTooLarge (unicodeobject.go)
//     raises the MemoryError of C's failed allocation.
//   - Left out: the deallocators (Comp_dealloc, Decomp_dealloc,
//     compobject_dealloc_impl and ZlibDecompressor_dealloc: Go's collector
//     frees the objects, their locks and zlib's state, which deflateEnd and
//     inflateEnd free in C), the GC traversal (compobject_traverse,
//     ZlibDecompressor_traverse, zlib_traverse, zlib_clear and zlib_free),
//     ZLIBNG_VERSION (zlib-ng's) and the check of zlib's version at
//     compile time. zlib is a built-in module here, so it has no __file__.
//   - The blocks output buffer (pycore_blocks_output_buffer.h, which _bz2
//     and _lzma share with zlib) is here, with its C names, until another
//     module needs it.

package vm

import (
	"math"
	"sync/atomic"
	"weak"

	"github.com/i2y/orochi/internal/zlib"
)

/* --- Include/internal/pycore_blocks_output_buffer.h -------------------- */

/*
   _BlocksOutputBuffer is used to maintain an output buffer
   that has unpredictable size. Suitable for compression/decompression
   API (bz2/lzma/zlib) that has stream->next_out and stream->avail_out:
        stream->next_out:  point to the next output position.
        stream->avail_out: the number of available bytes left in the buffer.

   It maintains a list of bytes object, so there is no overhead of resizing
   the buffer.

   Usage:

   1, Initialize the struct instance like this:
        _BlocksOutputBuffer buffer = {.list = NULL};
      Set .list to NULL for _BlocksOutputBuffer_OnError()

   2, Initialize the buffer use one of these functions:
        _BlocksOutputBuffer_InitAndGrow()
        _BlocksOutputBuffer_InitWithSize()

   3, If (avail_out == 0), grow the buffer:
        _BlocksOutputBuffer_Grow()

   4, Get the current outputted data size:
        _BlocksOutputBuffer_GetDataSize()

   5, Finish the buffer, and return a bytes object:
        _BlocksOutputBuffer_Finish()

   6, Clean up the buffer when an error occurred:
        _BlocksOutputBuffer_OnError()
*/

// _BlocksOutputBuffer is an output buffer made of blocks. orochi: its
// zero value is C's {.list = NULL}.
//
// Most outputs are smaller than the first block, which malloc gives C again
// and again while Go would clear 32 KB each time. So a module can keep the
// first block between calls: scratch points to where it is kept (nil: it is a
// bytes object like the others). It is then first and not in the list, and
// Finish copies what the output needs of it. The next collection of Go's drops
// a block that no call uses.
type _BlocksOutputBuffer struct {
	scratch *weak.Pointer[firstBlock]
	taken   weak.Pointer[firstBlock]
	first   []byte
	// List of bytes objects
	list *ListObject
	// Number of whole allocated size
	allocated int
	// Max length of the buffer, negative number means unlimited length.
	max_length int
}

const unable_allocate_msg = "Unable to allocate output buffer."

/* In 32-bit build, the max block size should <= INT32_MAX. */
const OUTPUT_BUFFER_MAX_BLOCK_SIZE = 256 * 1024 * 1024

// BUFFER_BLOCK_SIZE is the block size sequence. orochi: the header writes
// it with the macros KB (1024) and MB (1024*1024), which it undefines
// after the table.
var BUFFER_BLOCK_SIZE = [...]int{
	32 * 1024, 64 * 1024, 256 * 1024, 1 * 1024 * 1024, 4 * 1024 * 1024, 8 * 1024 * 1024, 16 * 1024 * 1024, 16 * 1024 * 1024,
	32 * 1024 * 1024, 32 * 1024 * 1024, 32 * 1024 * 1024, 32 * 1024 * 1024, 64 * 1024 * 1024, 64 * 1024 * 1024, 128 * 1024 * 1024, 128 * 1024 * 1024,
	OUTPUT_BUFFER_MAX_BLOCK_SIZE,
}

/* According to the block sizes defined by BUFFER_BLOCK_SIZE, the whole
   allocated size growth step is:
    1   32 KB       +32 KB
    2   96 KB       +64 KB
    3   352 KB      +256 KB
    4   1.34 MB     +1 MB
    5   5.34 MB     +4 MB
    6   13.34 MB    +8 MB
    7   29.34 MB    +16 MB
    8   45.34 MB    +16 MB
    9   77.34 MB    +32 MB
    10  109.34 MB   +32 MB
    11  141.34 MB   +32 MB
    12  173.34 MB   +32 MB
    13  237.34 MB   +64 MB
    14  301.34 MB   +64 MB
    15  429.34 MB   +128 MB
    16  557.34 MB   +128 MB
    17  813.34 MB   +256 MB
    18  1069.34 MB  +256 MB
    19  1325.34 MB  +256 MB
    20  1581.34 MB  +256 MB
    21  1837.34 MB  +256 MB
    22  2093.34 MB  +256 MB
    ...
*/

// zlibBytesData is PyBytes_AS_STRING of a bytes object that the caller
// has just made to fill in, as next_out: bytesData, except that it is not
// nil for the empty bytes object. orochi: C's zlib gets a pointer that is
// not NULL there, and zlib's deflate and inflate refuse a NULL next_out
// (see the header).
func zlibBytesData(b Value) []byte {
	if p := bytesData(b); p != nil {
		return p
	}
	return []byte{}
}

/* Initialize the buffer, and grow the buffer.

   max_length: Max length of the buffer, -1 for unlimited length.

   On success, return allocated size (>=0)
   On failure, return -1
*/
//
// orochi: next_out is a slice (see the header): it becomes the whole
// first block, whose length is the avail_out that the callers set to the
// result.
func _BlocksOutputBuffer_InitAndGrow(ts *ThreadState, buffer *_BlocksOutputBuffer, max_length int, next_out *[]byte) int {
	var b Value
	var block_size int

	// ensure .list was set to NULL

	if buffer.scratch != nil && (max_length < 0 || max_length >= BUFFER_BLOCK_SIZE[0]) {
		return buffer.takeScratch(BUFFER_BLOCK_SIZE[0], max_length, next_out)
	}

	// get block size
	if 0 <= max_length && max_length < BUFFER_BLOCK_SIZE[0] {
		block_size = max_length
	} else {
		block_size = BUFFER_BLOCK_SIZE[0]
	}

	// the first block
	b = PyBytes_FromStringAndSizeNULL(ts, block_size)
	if b.IsNULL() {
		return -1
	}

	// create the list
	buffer.list = PyList_New(1)
	if buffer.list == nil {
		return -1
	}
	PyList_SET_ITEM(buffer.list, 0, b)

	// set variables
	buffer.allocated = block_size
	buffer.max_length = max_length

	*next_out = zlibBytesData(b)
	return block_size
}

// A firstBlock is the memory of a first block, BUFFER_BLOCK_SIZE[0] bytes.
type firstBlock [32 * 1024]byte

// takeScratch makes size bytes of the kept block (at most
// BUFFER_BLOCK_SIZE[0]) the first block. The slot stays empty until
// putScratch: another thread that comes in between makes a block of its own.
func (buffer *_BlocksOutputBuffer) takeScratch(size, max_length int, next_out *[]byte) int {
	buffer.taken = *buffer.scratch
	*buffer.scratch = weak.Pointer[firstBlock]{}
	b := buffer.taken.Value()
	if b == nil {
		b = new(firstBlock)
		buffer.taken = weak.Make(b)
	}
	buffer.first = b[:size:size]
	buffer.allocated = size
	buffer.max_length = max_length
	*next_out = buffer.first
	return size
}

// putScratch gives the first block back. The caller drops its next_out.
func (buffer *_BlocksOutputBuffer) putScratch() {
	if buffer.first != nil {
		*buffer.scratch = buffer.taken
		buffer.first = nil
	}
}

// blocks is the number of blocks.
func (buffer *_BlocksOutputBuffer) blocks() int {
	n := 0
	if buffer.first != nil {
		n = 1
	}
	if buffer.list != nil {
		n += PyList_GET_SIZE(buffer.list)
	}
	return n
}

/* Initialize the buffer, with an initial size.

   Check block size limit in the outer wrapper function. For example, some libs
   accept UINT32_MAX as the maximum block size, then init_size should <= it.

   On success, return allocated size (>=0)
   On failure, return -1
*/
//
// orochi: next_out becomes the whole first block (see
// _BlocksOutputBuffer_InitAndGrow).
func _BlocksOutputBuffer_InitWithSize(ts *ThreadState, buffer *_BlocksOutputBuffer, init_size int, next_out *[]byte) int {
	var b Value

	// ensure .list was set to NULL

	// the first block. orochi: of at most initBlockMax bytes. The system
	// gives C only the pages that the output fills, but Go can clear the
	// whole block, so a large size (bufsize and length, which the program
	// chooses) would take that memory for a small output. The buffer grows
	// when the output is larger. A size that C cannot allocate is still an
	// error.
	if buffer.scratch != nil && 0 < init_size && init_size <= BUFFER_BLOCK_SIZE[0] {
		return buffer.takeScratch(init_size, -1, next_out)
	}
	const initBlockMax = 16 * 1024 * 1024
	if init_size > initBlockMax {
		if uint(init_size) > uint(maxSsize)-PyBytesObject_SIZE {
			PyErr_SetString(ts, PyExc_OverflowError, "byte string is too large")
			return -1
		}
		if allocTooLarge(init_size) {
			PyErr_NoMemory(ts)
			return -1
		}
		init_size = initBlockMax
	}
	b = PyBytes_FromStringAndSizeNULL(ts, init_size)
	if b.IsNULL() {
		return -1
	}

	// create the list
	buffer.list = PyList_New(1)
	if buffer.list == nil {
		return -1
	}
	PyList_SET_ITEM(buffer.list, 0, b)

	// set variables
	buffer.allocated = init_size
	buffer.max_length = -1

	*next_out = zlibBytesData(b)
	return init_size
}

/* Grow the buffer. The avail_out must be 0, please check it before calling.

   On success, return allocated size (>=0)
   On failure, return -1
*/
//
// orochi: next_out becomes the whole new block (see
// _BlocksOutputBuffer_InitAndGrow).
func _BlocksOutputBuffer_Grow(ts *ThreadState, buffer *_BlocksOutputBuffer, next_out *[]byte, avail_out int) int {
	var b Value
	list_len := buffer.blocks()
	var block_size int

	// ensure no gaps in the data
	if avail_out != 0 {
		PyErr_SetString(ts, PyExc_SystemError,
			"avail_out is non-zero in _BlocksOutputBuffer_Grow().")
		return -1
	}

	// get block size
	if list_len < len(BUFFER_BLOCK_SIZE) {
		block_size = BUFFER_BLOCK_SIZE[list_len]
	} else {
		block_size = BUFFER_BLOCK_SIZE[len(BUFFER_BLOCK_SIZE)-1]
	}

	// check max_length
	if buffer.max_length >= 0 {
		// if (rest == 0), should not grow the buffer.
		rest := buffer.max_length - buffer.allocated

		// block_size of the last block
		if block_size > rest {
			block_size = rest
		}
	}

	// check buffer->allocated overflow
	if block_size > maxSsize-buffer.allocated { // PY_SSIZE_T_MAX
		PyErr_SetString(ts, PyExc_MemoryError, unable_allocate_msg)
		return -1
	}

	// create the block
	b = PyBytes_FromStringAndSizeNULL(ts, block_size)
	if b.IsNULL() {
		PyErr_SetString(ts, PyExc_MemoryError, unable_allocate_msg)
		return -1
	}
	if buffer.list == nil {
		buffer.list = PyList_New(0)
	}
	if PyList_Append(ts, valueOf(buffer.list), b) < 0 {
		return -1
	}

	// set variables
	buffer.allocated += block_size

	*next_out = zlibBytesData(b)
	return block_size
}

/* Return the current outputted data size. */
func _BlocksOutputBuffer_GetDataSize(buffer *_BlocksOutputBuffer, avail_out int) int {
	return buffer.allocated - avail_out
}

// Finish the buffer.
//
// Return a bytes object on success
// Return NULL on failure
func _BlocksOutputBuffer_Finish(ts *ThreadState, buffer *_BlocksOutputBuffer, avail_out int) Value {
	var result, block Value

	if buffer.list == nil {
		result = bytesCopyNew(buffer.first[:buffer.allocated-avail_out])
		buffer.putScratch()
		return result
	}
	list_len := PyList_GET_SIZE(buffer.list)

	// fast path for single block
	if buffer.first == nil && ((list_len == 1 && avail_out == 0) ||
		(list_len == 2 && PyBytes_GET_SIZE(PyList_GET_ITEM(buffer.list, 1)) == avail_out)) {
		block = PyList_GET_ITEM(buffer.list, 0)
		buffer.list = nil // Py_CLEAR(buffer->list)
		return block
	}

	// final bytes object
	result = PyBytes_FromStringAndSizeNULL(ts, buffer.allocated-avail_out)
	if result.IsNULL() {
		return NULL
	}

	// memory copy
	if list_len > 0 {
		posi := bytesData(result)
		posi = posi[copy(posi, buffer.first):]

		// blocks except the last one
		i := 0
		for ; i < list_len-1; i++ {
			block = PyList_GET_ITEM(buffer.list, i)
			copy(posi, PyBytes_AS_STRING(block))
			posi = posi[PyBytes_GET_SIZE(block):]
		}
		// the last block
		block = PyList_GET_ITEM(buffer.list, i)
		copy(posi, PyBytes_AS_STRING(block)[:PyBytes_GET_SIZE(block)-avail_out])
	}

	buffer.list = nil // Py_CLEAR(buffer->list)
	buffer.putScratch()
	return result
}

/* Clean up the buffer when an error occurred. */
func _BlocksOutputBuffer_OnError(buffer *_BlocksOutputBuffer) {
	buffer.list = nil // Py_CLEAR(buffer->list)
	buffer.putScratch()
}

/* --- Modules/zlibmodule.c ---------------------------------------------- */

/* zlibmodule.c -- gzip-compatible data compression */
/* See http://zlib.net/ */

/* Windows users:  read Python's PCbuild\readme.txt */

// Blocks output buffer wrappers
//
// orochi: next_out and avail_out are one slice (see the header), so the
// wrappers set the length of *next_out where C sets *avail_out, and take
// the avail_out they read as an int.

// On success, return value >= 0
// On failure, return -1
func OutputBuffer_InitAndGrow(ts *ThreadState, buffer *_BlocksOutputBuffer, max_length int, next_out *[]byte) int {
	var allocated int

	allocated = _BlocksOutputBuffer_InitAndGrow(ts, buffer, max_length, next_out)
	// *avail_out = (uint32_t) allocated: the length of *next_out, which
	// _BlocksOutputBuffer_InitAndGrow set.
	return allocated
}

// On success, return value >= 0
// On failure, return -1
func OutputBuffer_Grow(ts *ThreadState, buffer *_BlocksOutputBuffer, next_out *[]byte) int {
	var allocated int

	allocated = _BlocksOutputBuffer_Grow(ts, buffer, next_out, len(*next_out))
	// *avail_out = (uint32_t) allocated: the length of *next_out, which
	// _BlocksOutputBuffer_Grow set.
	return allocated
}

func OutputBuffer_GetDataSize(buffer *_BlocksOutputBuffer, avail_out int) int {
	return _BlocksOutputBuffer_GetDataSize(buffer, avail_out)
}

func OutputBuffer_Finish(ts *ThreadState, buffer *_BlocksOutputBuffer, avail_out int) Value {
	return _BlocksOutputBuffer_Finish(ts, buffer, avail_out)
}

func OutputBuffer_OnError(buffer *_BlocksOutputBuffer) {
	_BlocksOutputBuffer_OnError(buffer)
}

/* The max buffer size accepted by zlib is UINT32_MAX, the initial buffer size
   `init_size` may > it in 64-bit build. These wrapper functions maintain an
   UINT32_MAX sliding window for the first block:
    1. OutputBuffer_WindowInitWithSize()
    2. OutputBuffer_WindowGrow()
    3. OutputBuffer_WindowFinish()
    4. OutputBuffer_WindowOnError()

   ==== is the sliding window:
    1. ====------
           ^ next_posi, left_bytes is 6
    2. ----====--
               ^ next_posi, left_bytes is 2
    3. --------==
                 ^ next_posi, left_bytes is 0  */
//
// orochi: next_posi is a pointer into the first block (see the header).
type _Uint32Window struct {
	left_bytes int
	next_posi  []byte
}

// Initialize the buffer with an initial buffer size.
//
// On success, return value >= 0
// On failure, return value < 0
func OutputBuffer_WindowInitWithSize(ts *ThreadState, buffer *_BlocksOutputBuffer, window *_Uint32Window,
	init_size int, next_out *[]byte) int {
	allocated := _BlocksOutputBuffer_InitWithSize(ts, buffer, init_size, next_out)

	if allocated >= 0 {
		// the UINT32_MAX sliding window
		window_size := min(allocated, math.MaxUint32) // UINT32_MAX
		*next_out = (*next_out)[:window_size]         // *avail_out = (uint32_t) window_size

		window.left_bytes = allocated - window_size
		window.next_posi = (*next_out)[window_size:] // *next_out + window_size
	}
	return allocated
}

// Grow the buffer.
//
// On success, return value >= 0
// On failure, return value < 0
func OutputBuffer_WindowGrow(ts *ThreadState, buffer *_BlocksOutputBuffer, window *_Uint32Window,
	next_out *[]byte) int {
	var allocated int

	/* ensure no gaps in the data.
	   if inlined, this check could be optimized away.*/
	if len(*next_out) != 0 { // *avail_out != 0
		PyErr_SetString(ts, PyExc_SystemError,
			"*avail_out != 0 in OutputBuffer_WindowGrow().")
		return -1
	}

	// slide the UINT32_MAX sliding window
	if window.left_bytes > 0 {
		window_size := min(window.left_bytes, math.MaxUint32) // UINT32_MAX

		*next_out = window.next_posi[:window_size] // *next_out = window->next_posi; *avail_out = (uint32_t) window_size

		window.left_bytes -= window_size
		window.next_posi = (*next_out)[window_size:] // window->next_posi += window_size

		return window_size
	}

	// only the first block may > UINT32_MAX
	allocated = _BlocksOutputBuffer_Grow(ts, buffer, next_out, len(*next_out))
	// *avail_out = (uint32_t) allocated (see OutputBuffer_Grow)
	return allocated
}

// Finish the buffer.
//
// On success, return a bytes object
// On failure, return NULL
func OutputBuffer_WindowFinish(ts *ThreadState, buffer *_BlocksOutputBuffer, window *_Uint32Window,
	avail_out int) Value {
	real_avail_out := avail_out + window.left_bytes
	return _BlocksOutputBuffer_Finish(ts, buffer, real_avail_out)
}

func OutputBuffer_WindowOnError(buffer *_BlocksOutputBuffer, window *_Uint32Window) {
	_BlocksOutputBuffer_OnError(buffer)
}

// zlibLock is the lock of a compression or decompression object, C's
// PyThread_type_lock: a lock that is not recursive. orochi: a PyMutex
// (see the header).
type zlibLock struct {
	mu PyMutex
	// calling is the thread that holds mu while it runs Python code, the
	// __buffer__ or __release_buffer__ method of a zdict (zlibZdictBuffer),
	// or nil.
	calling atomic.Pointer[ThreadState]
	callCut
}

// callCut says whether a call of a compression or decompression object was cut: its
// thread ended when it wanted the GIL back, as a daemon thread does once the interpreter
// is finalized, or a mistake in orochi's own code ended its run. What the call had read
// and written is lost, so the object would go on with a hole in its data. The lock of the
// object guards it.
type callCut struct{ cut bool }

// check raises RuntimeError and returns false when a call of the object was cut.
func (c *callCut) check(ts *ThreadState) bool {
	if c.cut {
		PyErr_SetString(ts, PyExc_RuntimeError, "a thread has ended in the middle of a call of this object")
	}
	return !c.cut
}

// end notes, in a deferred call, how a call has ended: whole is set at its return.
func (c *callCut) end(whole *bool) { c.cut = c.cut || !*whole }

// zlibAllocateLock is PyThread_allocate_lock: a new lock, unlocked.
func zlibAllocateLock() *zlibLock { return &zlibLock{} }

// zlibAcquireLock is PyThread_acquire_lock(lock, waitflag), which is
// PyThread_acquire_lock_timed(lock, waitflag ? -1 : 0, 0): it takes lock,
// waiting for it when waitflag is not 0, and returns 1, or 0 when
// waitflag is 0 and the lock is held. It waits with the thread state of
// the caller as it is, as C's does (ENTER_ZLIB detaches it around the
// wait).
func zlibAcquireLock(lock *zlibLock, waitflag int) int {
	var timeout PyTime_t
	if waitflag != 0 {
		timeout = -1
	}
	return int(_PyMutex_LockTimed(nil, &lock.mu, timeout, _Py_LOCK_DONT_DETACH))
}

// zlibWaitLock is zlibAcquireLock(lock, 1) for the thread of ts, which releases
// the GIL for it: the end of its run ends the wait (runtime_end.go), and a
// thread that ends as it takes the GIL back leaves the lock free (LEAVE_ZLIB).
func zlibWaitLock(ts *ThreadState, lock *zlibLock) {
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	_PyMutex_LockTimed(ts, &lock.mu, -1, _PY_LOCK_DETACHED)
	attached := false
	defer func() {
		if !attached {
			zlibReleaseLock(lock)
		}
	}()
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	attached = true
}

// zlibReleaseLock is PyThread_release_lock.
func zlibReleaseLock(lock *zlibLock) { PyMutex_Unlock(&lock.mu) }

// ENTER_ZLIB takes the lock of a compression or decompression object,
// dropping the GIL while it waits for it. orochi: C's macro takes the
// object; this takes its lock and the thread state of the caller. It
// reports false, with an exception set and without the lock, when a call of
// the object was cut (callCut).
func ENTER_ZLIB(ts *ThreadState, lock *zlibLock) bool {
	if zlibAcquireLock(lock, 0) == 0 {
		zlibWaitLock(ts, lock)
	}
	if !lock.check(ts) {
		zlibReleaseLock(lock)
		return false
	}
	return true
}

// ENTER_ZLIB_Decompress is ENTER_ZLIB for a zlib.Decompress object. It
// reports false, with RuntimeError set, when the caller is a method of the
// zdict of that object which ts runs with the lock held: C waits for ever
// for the lock that its own thread holds.
func ENTER_ZLIB_Decompress(ts *ThreadState, lock *zlibLock) bool {
	if lock.calling.Load() == ts {
		PyErr_SetString(ts, PyExc_RuntimeError, "reentrant call of a decompressor from its zdict")
		return false
	}
	return ENTER_ZLIB(ts, lock)
}

// zlibZdictBuffer is PyObject_GetBuffer(zdict, view, PyBUF_SIMPLE), called
// with lock held.
func zlibZdictBuffer(ts *ThreadState, lock *zlibLock, zdict Value, view *Py_buffer) int {
	lock.calling.Store(ts)
	defer lock.calling.Store(nil)
	return getSimpleBuffer(ts, zdict, view)
}

// zlibZdictRelease is releaseSimpleBuffer(view) of the buffer of
// zlibZdictBuffer, called with lock held.
func zlibZdictRelease(ts *ThreadState, lock *zlibLock, view *Py_buffer) {
	lock.calling.Store(ts)
	defer lock.calling.Store(nil)
	releaseSimpleBuffer(ts, view)
}

// LEAVE_ZLIB releases the lock of a compression or decompression object.
func LEAVE_ZLIB(lock *zlibLock) { zlibReleaseLock(lock) }

// zlibLeaveCall is LEAVE_ZLIB in a function that releases the GIL while it holds the lock,
// which calls it in a defer statement and sets whole when it returns. Its thread may end
// there, and a finalizer that uses the object would wait for its lock for ever.
func zlibLeaveCall(lock *zlibLock, whole *bool) {
	lock.end(whole)
	zlibReleaseLock(lock)
}

/* The following parameters are copied from zutil.h, version 0.95 */
const DEFLATED = 8

// DEF_MEM_LEVEL is 8 (MAX_MEM_LEVEL, 9, is at least 8).
const DEF_MEM_LEVEL = 8

/* Initial buffer size. */
const (
	DEF_BUF_SIZE             = 16 * 1024
	DEF_MAX_INITIAL_BUF_SIZE = 16 * 1024 * 1024
)

// The constants of zlib.h (and MAX_WBITS of zconf.h) that the module
// uses, with zlib's values (internal/zlib's).
const (
	MAX_WBITS = 15

	Z_NO_FLUSH      = zlib.NoFlush
	Z_PARTIAL_FLUSH = zlib.PartialFlush
	Z_SYNC_FLUSH    = zlib.SyncFlush
	Z_FULL_FLUSH    = zlib.FullFlush
	Z_FINISH        = zlib.Finish
	Z_BLOCK         = zlib.Block
	Z_TREES         = zlib.Trees

	Z_OK            = zlib.OK
	Z_STREAM_END    = zlib.StreamEnd
	Z_NEED_DICT     = zlib.NeedDict
	Z_STREAM_ERROR  = zlib.StreamError
	Z_DATA_ERROR    = zlib.DataError
	Z_MEM_ERROR     = zlib.MemError
	Z_BUF_ERROR     = zlib.BufError
	Z_VERSION_ERROR = zlib.VersionError

	Z_NO_COMPRESSION      = zlib.NoCompression
	Z_BEST_SPEED          = zlib.BestSpeed
	Z_BEST_COMPRESSION    = zlib.BestCompression
	Z_DEFAULT_COMPRESSION = zlib.DefaultCompression

	Z_FILTERED         = zlib.Filtered
	Z_HUFFMAN_ONLY     = zlib.HuffmanOnly
	Z_RLE              = zlib.RLE
	Z_FIXED            = zlib.Fixed
	Z_DEFAULT_STRATEGY = zlib.DefaultStrategy
)

// zlibstate is the state of the zlib module (orochi: one per
// interpreter, see the header).
type zlibstate struct {
	Comptype             *TypeObject
	Decomptype           *TypeObject
	ZlibDecompressorType *TypeObject
	ZlibError            Value
	// block is the first block of the output buffers, kept between the calls
	// (see _BlocksOutputBuffer). The interpreter's GIL guards it.
	block weak.Pointer[firstBlock]
}

// zlibStates holds the state of each interpreter's zlib module
// (orochi: see the header).
var zlibStates = NewInterpSlot[zlibstate]()

// zlib_get_state returns the state of the zlib module of the interpreter
// of ts, making it the first time with the types and zlib.error, which
// zlib_exec makes in C. orochi: this stands for C's PyType_GetModuleState
// and PyType_GetModule (see the header).
func zlib_get_state(ts *ThreadState) *zlibstate {
	if state := zlibStates.Get(ts); state != nil {
		return state
	}
	state := &zlibstate{
		Comptype:             &Comptype,
		Decomptype:           &Decomptype,
		ZlibDecompressorType: &ZlibDecompressorType,
	}

	state.ZlibError = PyErr_NewException(ts, "zlib.error", NULL, nil)
	if state.ZlibError.IsNULL() {
		// orochi: C makes the state when the module is imported; here a method
		// of a static type can be the first to need it. The caller fails with
		// the exception that making the class raised, and the next one tries
		// again.
		return nil
	}

	if prev := zlibStates.Get(ts); prev != nil {
		// Another thread made the state first.
		return prev
	}
	zlibStates.Set(ts, state)
	return state
}

// get_zlib_state returns the state of the module object module (C's
// PyModule_GetState).
func get_zlib_state(module Value) *zlibstate {
	state := asModule(module).mdState
	return state.(*zlibstate)
}

// compobject is a compression object (zlib.Compress) or a decompression
// object (zlib.Decompress).
type compobject struct {
	Object
	zst             zlib.Stream
	unused_data     Value
	unconsumed_tail Value
	eof             byte // char
	is_initialised  bool
	zdict           Value
	lock            *zlibLock
}

func _compobject_CAST(op Value) *compobject { return cast[compobject](op.O) }

// zlib_error raises zlib.error for the error err of zlib, with msg and
// zlib's message for it.
func zlib_error(ts *ThreadState, state *zlibstate, zst zlib.Stream, err int, msg string) {
	zmsg := "" // Z_NULL
	/* In case of a version mismatch, zst.msg won't be initialized.
	   Check for this case first, before looking at zst.msg. */
	if err == Z_VERSION_ERROR {
		zmsg = "library version mismatch"
	}
	if zmsg == "" {
		zmsg = zst.Msg
	}
	if zmsg == "" {
		switch err {
		case Z_BUF_ERROR:
			zmsg = "incomplete or truncated stream"
		case Z_STREAM_ERROR:
			zmsg = "inconsistent stream state"
		case Z_DATA_ERROR:
			zmsg = "invalid input data"
		}
	}
	if zmsg == "" {
		PyErr_Format(ts, asType(state.ZlibError), "Error %d %s", err, msg)
	} else {
		PyErr_Format(ts, asType(state.ZlibError), "Error %d %s: %.200s", err, msg, zmsg)
	}
}

/*[clinic input]
module zlib
class zlib.Compress "compobject *" "&Comptype"
class zlib.Decompress "compobject *" "&Decomptype"
[clinic start generated code]*/

// newcompobject makes a compression or decompression object of type
// type_, which the caller initializes with deflateInit2 or inflateInit2.
func newcompobject(ts *ThreadState, type_ *TypeObject) *compobject {
	var self *compobject
	// orochi: PyType_GenericAlloc is every type's tp_alloc.
	op := PyType_GenericAlloc(ts, type_, 0)
	if op.IsNULL() {
		return nil
	}
	self = _compobject_CAST(op)
	self.eof = 0
	self.is_initialised = false
	self.zdict = NULL
	self.unused_data = bytes_get_empty() // Py_GetConstant(Py_CONSTANT_EMPTY_BYTES)
	if self.unused_data.IsNULL() {
		return nil
	}
	self.unconsumed_tail = bytes_get_empty() // Py_GetConstant(Py_CONSTANT_EMPTY_BYTES)
	if self.unconsumed_tail.IsNULL() {
		return nil
	}
	self.lock = zlibAllocateLock()
	if self.lock == nil {
		PyErr_SetString(ts, PyExc_MemoryError, "Unable to allocate lock")
		return nil
	}
	return self
}

// PyZlib_Malloc and PyZlib_Free: orochi: left out (see the header).

// arrange_input_buffer makes the next chunk of *remains bytes of input,
// at most UINT_MAX bytes, the input of zst. orochi: zst->avail_in is the
// length of zst.In, whose capacity reaches the end of the input (see the
// header).
func arrange_input_buffer(zst *zlib.Stream, remains *int) {
	zst.In = zst.In[:min(*remains, math.MaxUint32)] // zst->avail_in = (uInt)Py_MIN((size_t)*remains, UINT_MAX)
	*remains -= len(zst.In)
}

// zlibBufferBytes returns the bytes of the buffer view (C's buf and len)
// for the zlib functions that take a pointer and a length and do not
// read the input of a stream (deflateSetDictionary, inflateSetDictionary,
// adler32 and crc32). orochi: a slice that is not nil when the buffer is
// empty, where C's buf is a pointer that is not NULL: zlib refuses a NULL
// dictionary with Z_STREAM_ERROR, and adler32 and crc32 return their
// initial values (1 and 0) for a NULL buffer, not the value they are
// given (see the header).
func zlibBufferBytes(view *Py_buffer) []byte {
	if view.Buf == nil {
		return []byte{}
	}
	return view.Buf[:view.Len]
}

/*[clinic input]
zlib.compress

    data: Py_buffer
        Binary data to be compressed.
    /
    level: int(c_default="Z_DEFAULT_COMPRESSION") = Z_DEFAULT_COMPRESSION
        Compression level, in 0-9 or -1.
    wbits: int(c_default="MAX_WBITS") = MAX_WBITS
        The window buffer size and container format.

Returns a bytes object containing compressed data.
[clinic start generated code]*/

func zlib_compress_impl(ts *ThreadState, module Value, data *Py_buffer, level int, wbits int) Value {
	var return_value Value
	var flush int
	var zst zlib.Stream
	var buffer _BlocksOutputBuffer // {.list = NULL}
	var err int

	state := get_zlib_state(module)
	buffer.scratch = &state.block

	ibuf := data.Buf[:0:data.Len] // Byte *ibuf = data->buf (orochi: see the header)
	ibuflen := data.Len

	if OutputBuffer_InitAndGrow(ts, &buffer, -1, &zst.Out) < 0 {
		goto error
	}

	// orochi: zst.opaque, zst.zalloc and zst.zfree: see the header.
	zst.In = ibuf // zst.next_in = ibuf
	err = zst.DeflateInit2(level, DEFLATED, wbits, DEF_MEM_LEVEL,
		Z_DEFAULT_STRATEGY)

	switch err {
	case Z_OK:
	case Z_MEM_ERROR:
		PyErr_SetString(ts, PyExc_MemoryError,
			"Out of memory while compressing data")
		goto error
	case Z_STREAM_ERROR:
		PyErr_SetString(ts, asType(state.ZlibError), "Bad compression level")
		goto error
	default:
		zst.DeflateEnd()
		zlib_error(ts, state, zst, err, "while compressing data")
		goto error
	}

	for {
		arrange_input_buffer(&zst, &ibuflen)
		if ibuflen == 0 {
			flush = Z_FINISH
		} else {
			flush = Z_NO_FLUSH
		}

		for {
			if len(zst.Out) == 0 {
				if OutputBuffer_Grow(ts, &buffer, &zst.Out) < 0 {
					zst.DeflateEnd()
					goto error
				}
			}

			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			err = zst.Deflate(flush)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

			if err == Z_STREAM_ERROR {
				zst.DeflateEnd()
				zlib_error(ts, state, zst, err, "while compressing data")
				goto error
			}

			if len(zst.Out) != 0 { // while (zst.avail_out == 0)
				break
			}
		}

		if flush == Z_FINISH { // while (flush != Z_FINISH)
			break
		}
	}

	err = zst.DeflateEnd()
	if err == Z_OK {
		return_value = OutputBuffer_Finish(ts, &buffer, len(zst.Out))
		if return_value.IsNULL() {
			goto error
		}
		return return_value
	} else {
		zlib_error(ts, state, zst, err, "while finishing compression")
	}
error:
	OutputBuffer_OnError(&buffer)
	return NULL
}

/*[clinic input]
zlib.decompress

    data: Py_buffer
        Compressed data.
    /
    wbits: int(c_default="MAX_WBITS") = MAX_WBITS
        The window buffer size and container format.
    bufsize: Py_ssize_t(c_default="DEF_BUF_SIZE") = DEF_BUF_SIZE
        The initial output buffer size.

Returns a bytes object containing the uncompressed data.
[clinic start generated code]*/

func zlib_decompress_impl(ts *ThreadState, module Value, data *Py_buffer, wbits int,
	bufsize int) Value {
	var return_value Value
	var ibuf []byte
	var ibuflen int
	var err, flush int
	var zst zlib.Stream
	var buffer _BlocksOutputBuffer // {.list = NULL}
	var window _Uint32Window       // output buffer's UINT32_MAX sliding window

	state := get_zlib_state(module)
	buffer.scratch = &state.block

	if bufsize == 0 {
		bufsize = 1
	}

	if OutputBuffer_WindowInitWithSize(ts, &buffer, &window, bufsize,
		&zst.Out) < 0 {
		goto error
	}

	ibuf = data.Buf[:0:data.Len] // ibuf = data->buf (orochi: see the header)
	ibuflen = data.Len

	// orochi: zst.opaque, zst.zalloc and zst.zfree: see the header.
	zst.In = ibuf // zst.avail_in = 0; zst.next_in = ibuf
	err = zst.InflateInit2(wbits)

	switch err {
	case Z_OK:
	case Z_MEM_ERROR:
		PyErr_SetString(ts, PyExc_MemoryError,
			"Out of memory while decompressing data")
		goto error
	default:
		zst.InflateEnd()
		zlib_error(ts, state, zst, err, "while preparing to decompress data")
		goto error
	}

	for {
		arrange_input_buffer(&zst, &ibuflen)
		if ibuflen == 0 {
			flush = Z_FINISH
		} else {
			flush = Z_NO_FLUSH
		}

		for {
			if len(zst.Out) == 0 {
				if OutputBuffer_WindowGrow(ts, &buffer, &window,
					&zst.Out) < 0 {
					zst.InflateEnd()
					goto error
				}
			}

			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			err = zst.Inflate(flush)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

			switch err {
			case Z_OK, Z_BUF_ERROR, Z_STREAM_END:
			case Z_MEM_ERROR:
				zst.InflateEnd()
				PyErr_SetString(ts, PyExc_MemoryError,
					"Out of memory while decompressing data")
				goto error
			default:
				zst.InflateEnd()
				zlib_error(ts, state, zst, err, "while decompressing data")
				goto error
			}

			if len(zst.Out) != 0 { // while (zst.avail_out == 0)
				break
			}
		}

		if !(err != Z_STREAM_END && ibuflen != 0) {
			break
		}
	}

	if err != Z_STREAM_END {
		zst.InflateEnd()
		zlib_error(ts, state, zst, err, "while decompressing data")
		goto error
	}

	err = zst.InflateEnd()
	if err != Z_OK {
		zlib_error(ts, state, zst, err, "while finishing decompression")
		goto error
	}

	return_value = OutputBuffer_WindowFinish(ts, &buffer, &window, len(zst.Out))
	if !return_value.IsNULL() {
		return return_value
	}

error:
	OutputBuffer_WindowOnError(&buffer, &window)
	return NULL
}

/*[clinic input]
zlib.compressobj

    level: int(c_default="Z_DEFAULT_COMPRESSION") = Z_DEFAULT_COMPRESSION
        The compression level (an integer in the range 0-9 or -1; default is
        currently equivalent to 6).  Higher compression levels are slower,
        but produce smaller results.
    method: int(c_default="DEFLATED") = DEFLATED
        The compression algorithm.  If given, this must be DEFLATED.
    wbits: int(c_default="MAX_WBITS") = MAX_WBITS
        +9 to +15: The base-two logarithm of the window size.  Include a zlib
            container.
        -9 to -15: Generate a raw stream.
        +25 to +31: Include a gzip container.
    memLevel: int(c_default="DEF_MEM_LEVEL") = DEF_MEM_LEVEL
        Controls the amount of memory used for internal compression state.
        Valid values range from 1 to 9.  Higher values result in higher memory
        usage, faster compression, and smaller output.
    strategy: int(c_default="Z_DEFAULT_STRATEGY") = Z_DEFAULT_STRATEGY
        Used to tune the compression algorithm.  Possible values are
        Z_DEFAULT_STRATEGY, Z_FILTERED, and Z_HUFFMAN_ONLY.
    zdict: Py_buffer = NULL
        The predefined compression dictionary - a sequence of bytes
        containing subsequences that are likely to occur in the input data.

Return a compressor object.
[clinic start generated code]*/

// orochi: zdict->buf != NULL, the test of whether zdict was given, is
// !zdict.Obj.IsNULL(): PyObject_GetBuffer sets the exporter, and the Buf of
// an empty buffer may be nil where C's buf is not NULL.
func zlib_compressobj_impl(ts *ThreadState, module Value, level int, method int, wbits int,
	memLevel int, strategy int, zdict *Py_buffer) Value {
	var self *compobject
	var err int

	state := get_zlib_state(module)
	if !zdict.Obj.IsNULL() && uint(zdict.Len) > math.MaxUint32 { // UINT_MAX
		PyErr_SetString(ts, PyExc_OverflowError,
			"zdict length does not fit in an unsigned int")
		return NULL
	}

	self = newcompobject(ts, state.Comptype)
	if self == nil {
		goto error
	}
	// orochi: zst.opaque, zst.zalloc and zst.zfree: see the header.
	self.zst.In = nil // self->zst.next_in = NULL; self->zst.avail_in = 0
	err = self.zst.DeflateInit2(level, method, wbits, memLevel, strategy)
	switch err {
	case Z_OK:
		self.is_initialised = true
		if zdict.Obj.IsNULL() { // zdict->buf == NULL
			goto success
		} else {
			err = self.zst.DeflateSetDictionary(zlibBufferBytes(zdict))
			switch err {
			case Z_OK:
				goto success
			case Z_STREAM_ERROR:
				PyErr_SetString(ts, PyExc_ValueError, "Invalid dictionary")
				goto error
			default:
				PyErr_SetString(ts, PyExc_ValueError, "deflateSetDictionary()")
				goto error
			}
		}
	case Z_MEM_ERROR:
		PyErr_SetString(ts, PyExc_MemoryError,
			"Can't allocate memory for compression object")
		goto error
	case Z_STREAM_ERROR:
		PyErr_SetString(ts, PyExc_ValueError, "Invalid initialization option")
		goto error
	default:
		zlib_error(ts, state, self.zst, err, "while creating compression object")
		goto error
	}

error:
	self = nil // Py_CLEAR(self)
success:
	if self == nil {
		return NULL
	}
	return valueOf(self)
}

// set_inflate_zdict gives the dictionary self.zdict to the inflate stream
// of the decompression object self.
func set_inflate_zdict(ts *ThreadState, state *zlibstate, self *compobject) int {
	var zdict_buf Py_buffer
	if zlibZdictBuffer(ts, self.lock, self.zdict, &zdict_buf) == -1 {
		return -1
	}
	if uint(zdict_buf.Len) > math.MaxUint32 { // UINT_MAX
		PyErr_SetString(ts, PyExc_OverflowError,
			"zdict length does not fit in an unsigned int")
		zlibZdictRelease(ts, self.lock, &zdict_buf)
		return -1
	}
	var err int
	err = self.zst.InflateSetDictionary(zlibBufferBytes(&zdict_buf))
	zlibZdictRelease(ts, self.lock, &zdict_buf)
	if err != Z_OK {
		zlib_error(ts, state, self.zst, err, "while setting zdict")
		return -1
	}
	return 0
}

/*[clinic input]
zlib.decompressobj

    wbits: int(c_default="MAX_WBITS") = MAX_WBITS
        The window buffer size and container format.
    zdict: object(c_default="NULL") = b''
        The predefined compression dictionary.  This must be the same
        dictionary as used by the compressor that produced the input data.

Return a decompressor object.
[clinic start generated code]*/

func zlib_decompressobj_impl(ts *ThreadState, module Value, wbits int, zdict Value) Value {
	state := get_zlib_state(module)

	if !zdict.IsNULL() && !PyObject_CheckBuffer(zdict) {
		PyErr_SetString(ts, PyExc_TypeError,
			"zdict argument must support the buffer protocol")
		return NULL
	}

	self := newcompobject(ts, state.Decomptype)
	if self == nil {
		return NULL
	}
	// orochi: zst.opaque, zst.zalloc and zst.zfree: see the header.
	self.zst.In = nil // self->zst.next_in = NULL; self->zst.avail_in = 0
	if !zdict.IsNULL() {
		self.zdict = zdict
	}
	err := self.zst.InflateInit2(wbits)
	switch err {
	case Z_OK:
		self.is_initialised = true
		if !self.zdict.IsNULL() && wbits < 0 {
			if set_inflate_zdict(ts, state, self) < 0 {
				return NULL
			}
		}
		return valueOf(self)
	case Z_STREAM_ERROR:
		PyErr_SetString(ts, PyExc_ValueError, "Invalid initialization option")
		return NULL
	case Z_MEM_ERROR:
		PyErr_SetString(ts, PyExc_MemoryError,
			"Can't allocate memory for decompression object")
		return NULL
	default:
		zlib_error(ts, state, self.zst, err, "while creating decompression object")
		return NULL
	}
}

// compobject_dealloc_impl, compobject_traverse, Comp_dealloc and
// Decomp_dealloc: orochi: left out (see the header).

/*[clinic input]
zlib.Compress.compress

    cls: defining_class
    data: Py_buffer
        Binary data to be compressed.
    /

Returns a bytes object containing compressed data.

After calling this function, some of the input data may still
be stored in internal buffers for later processing.
Call the flush() method to clear these buffers.
[clinic start generated code]*/

func zlib_Compress_compress_impl(ts *ThreadState, self *compobject, cls *TypeObject,
	data *Py_buffer) Value {
	var return_value Value
	var err int
	var buffer _BlocksOutputBuffer // {.list = NULL}
	var ibuflen int
	// orochi: PyType_GetModuleState(cls) is the interpreter's state (see
	// the header).
	state := zlib_get_state(ts)
	if state == nil {
		return NULL
	}
	buffer.scratch = &state.block

	if !ENTER_ZLIB(ts, self.lock) {
		return NULL
	}
	whole := false
	defer zlibLeaveCall(self.lock, &whole)

	self.zst.In = data.Buf[:0:data.Len] // self->zst.next_in = data->buf (orochi: see the header)
	ibuflen = data.Len

	if OutputBuffer_InitAndGrow(ts, &buffer, -1, &self.zst.Out) < 0 {
		goto error
	}

	for {
		arrange_input_buffer(&self.zst, &ibuflen)

		for {
			if len(self.zst.Out) == 0 {
				if OutputBuffer_Grow(ts, &buffer, &self.zst.Out) < 0 {
					goto error
				}
			}

			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			err = self.zst.Deflate(Z_NO_FLUSH)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

			if err == Z_STREAM_ERROR {
				zlib_error(ts, state, self.zst, err, "while compressing data")
				goto error
			}

			if len(self.zst.Out) != 0 { // while (self->zst.avail_out == 0)
				break
			}
		}

		if ibuflen == 0 { // while (ibuflen != 0)
			break
		}
	}

	return_value = OutputBuffer_Finish(ts, &buffer, len(self.zst.Out))
	if !return_value.IsNULL() {
		goto success
	}

error:
	OutputBuffer_OnError(&buffer)
	return_value = NULL
success:
	self.zst.In, self.zst.Out = nil, nil
	whole = true
	return return_value
}

// zlibTail returns the last n bytes of data as a bytes object. A program that
// finds the end of a stream in a block that it read, as one does with a file of
// many streams, gets nearly all of the block back. So a tail of at least half of
// a bytes object shares its memory. The limits are for a tail of a tail of a
// tail: none of them keeps more than 256 KB alive, and none below 4 KB shares.
func zlibTail(data *Py_buffer, n int) Value {
	if !data.Obj.IsNULL() && PyBytes_CheckExact(data.Obj) && n >= 4<<10 && data.Len <= 256<<10 && n >= data.Len/2 {
		if s := PyBytes_AS_STRING(data.Obj); len(s) == data.Len {
			return PyBytes_FromStringAndSize(s[len(s)-n:])
		}
	}
	return bytesCopy(data.Buf[data.Len-n : data.Len])
}

/* Helper for objdecompress() and flush(). Saves any unconsumed input data in
   self->unused_data or self->unconsumed_tail, as appropriate. */
//
// orochi: data->buf + data->len - self->zst.next_in, the input left from
// next_in on, is cap(self.zst.In) (see the header).
//
// orochi: what is left of a bytes object is not copied when it is large (see
// zlibTail).
func save_unconsumed_input(ts *ThreadState, self *compobject, data *Py_buffer, err int) int {
	if err == Z_STREAM_END {
		/* The end of the compressed data has been reached. Store the leftover
		   input data in self->unused_data. */
		if len(self.zst.In) > 0 { // self->zst.avail_in > 0
			old_size := PyBytes_GET_SIZE(self.unused_data)
			var new_size, left_size int
			var new_data Value
			left_size = cap(self.zst.In) // (Byte *)data->buf + data->len - self->zst.next_in
			if left_size > (maxSsize - old_size) {
				PyErr_NoMemory(ts)
				return -1
			}
			new_size = old_size + left_size
			if old_size == 0 && left_size > 1 {
				new_data = zlibTail(data, left_size)
			} else {
				new_data = PyBytes_FromStringAndSizeNULL(ts, new_size)
				if new_data.IsNULL() {
					return -1
				}
				copy(bytesData(new_data),
					PyBytes_AS_STRING(self.unused_data)[:old_size])
				copy(bytesData(new_data)[old_size:],
					self.zst.In[:left_size])
			}
			self.unused_data = new_data // Py_SETREF
			// self->zst.next_in += left_size; self->zst.avail_in = 0
			self.zst.In = self.zst.In[:cap(self.zst.In)][left_size:]
		}
	}

	if len(self.zst.In) > 0 || PyBytes_GET_SIZE(self.unconsumed_tail) != 0 {
		/* This code handles two distinct cases:
		   1. Output limit was reached. Save leftover input in unconsumed_tail.
		   2. All input data was consumed. Clear unconsumed_tail. */
		left_size := cap(self.zst.In)                    // (Byte *)data->buf + data->len - self->zst.next_in
		self.unconsumed_tail = zlibTail(data, left_size) // Py_SETREF
	}

	return 0
}

/*[clinic input]
zlib.Decompress.decompress

    cls: defining_class
    data: Py_buffer
        The binary data to decompress.
    /
    max_length: Py_ssize_t = 0
        The maximum allowable length of the decompressed data.
        Unconsumed input data will be stored in
        the unconsumed_tail attribute.

Return a bytes object containing the decompressed version of the data.

After calling this function, some of the input data may still be
stored in internal buffers for later processing.
Call the flush() method to clear these buffers.
[clinic start generated code]*/

func zlib_Decompress_decompress_impl(ts *ThreadState, self *compobject, cls *TypeObject,
	data *Py_buffer, max_length int) Value {
	err := Z_OK
	var ibuflen int
	var return_value Value
	var buffer _BlocksOutputBuffer // {.list = NULL}

	// orochi: PyType_GetModule(cls), which cannot fail here, and its
	// state are the interpreter's state (see the header).
	state := zlib_get_state(ts)
	if state == nil {
		return NULL
	}
	buffer.scratch = &state.block
	if max_length == 0 {
		max_length = -1
	}

	if !ENTER_ZLIB_Decompress(ts, self.lock) {
		return NULL
	}
	whole := false
	defer zlibLeaveCall(self.lock, &whole)

	self.zst.In = data.Buf[:0:data.Len] // self->zst.next_in = data->buf (orochi: see the header)
	ibuflen = data.Len

	if OutputBuffer_InitAndGrow(ts, &buffer, max_length, &self.zst.Out) < 0 {
		goto abort
	}

	for {
		arrange_input_buffer(&self.zst, &ibuflen)

		for {
			if len(self.zst.Out) == 0 {
				if OutputBuffer_GetDataSize(&buffer, len(self.zst.Out)) == max_length {
					goto save
				}
				if OutputBuffer_Grow(ts, &buffer, &self.zst.Out) < 0 {
					goto abort
				}
			}

			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			err = self.zst.Inflate(Z_SYNC_FLUSH)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

			switch err {
			case Z_OK, Z_BUF_ERROR, Z_STREAM_END:
			default:
				if err == Z_NEED_DICT && !self.zdict.IsNULL() {
					if set_inflate_zdict(ts, state, self) < 0 {
						goto abort
					} else {
						break
					}
				}
				goto save
			}

			if !(len(self.zst.Out) == 0 || err == Z_NEED_DICT) {
				break
			}
		}

		if !(err != Z_STREAM_END && ibuflen != 0) {
			break
		}
	}

save:
	if save_unconsumed_input(ts, self, data, err) < 0 {
		goto abort
	}

	if err == Z_STREAM_END {
		/* This is the logical place to call inflateEnd, but the old behaviour
		   of only calling it on flush() is preserved. */
		self.eof = 1
	} else if err != Z_OK && err != Z_BUF_ERROR {
		/* We will only get Z_BUF_ERROR if the output buffer was full
		   but there wasn't more output when we tried again, so it is
		   not an error condition.
		*/
		zlib_error(ts, state, self.zst, err, "while decompressing data")
		goto abort
	}

	return_value = OutputBuffer_Finish(ts, &buffer, len(self.zst.Out))
	if !return_value.IsNULL() {
		goto success
	}

abort:
	OutputBuffer_OnError(&buffer)
	return_value = NULL
success:
	self.zst.In, self.zst.Out = nil, nil
	whole = true
	return return_value
}

/*[clinic input]
zlib.Compress.flush

    cls: defining_class
    mode: int(c_default="Z_FINISH") = zlib.Z_FINISH
        One of the constants Z_SYNC_FLUSH, Z_FULL_FLUSH, Z_FINISH.
        If mode == Z_FINISH, the compressor object can no longer be
        used after calling the flush() method.  Otherwise, more data
        can still be compressed.
    /

Return a bytes object containing any remaining compressed data.
[clinic start generated code]*/

func zlib_Compress_flush_impl(ts *ThreadState, self *compobject, cls *TypeObject, mode int) Value {
	var err int
	var return_value Value
	var buffer _BlocksOutputBuffer // {.list = NULL}

	// orochi: PyType_GetModuleState(cls) is the interpreter's state (see
	// the header).
	state := zlib_get_state(ts)
	if state == nil {
		return NULL
	}
	buffer.scratch = &state.block
	/* Flushing with Z_NO_FLUSH is a no-op, so there's no point in
	   doing any work at all; just return an empty string. */
	if mode == Z_NO_FLUSH {
		return PyBytes_FromStringAndSizeNULL(ts, 0)
	}

	if !ENTER_ZLIB(ts, self.lock) {
		return NULL
	}
	whole := false
	defer zlibLeaveCall(self.lock, &whole)

	self.zst.In = self.zst.In[:0] // self->zst.avail_in = 0

	if OutputBuffer_InitAndGrow(ts, &buffer, -1, &self.zst.Out) < 0 {
		goto error
	}

	for {
		if len(self.zst.Out) == 0 {
			if OutputBuffer_Grow(ts, &buffer, &self.zst.Out) < 0 {
				goto error
			}
		}

		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		err = self.zst.Deflate(mode)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

		if err == Z_STREAM_ERROR {
			zlib_error(ts, state, self.zst, err, "while flushing")
			goto error
		}

		if len(self.zst.Out) != 0 { // while (self->zst.avail_out == 0)
			break
		}
	}

	/* If mode is Z_FINISH, we also have to call deflateEnd() to free
	   various data structures. Note we should only get Z_STREAM_END when
	   mode is Z_FINISH, but checking both for safety*/
	if err == Z_STREAM_END && mode == Z_FINISH {
		err = self.zst.DeflateEnd()
		if err != Z_OK {
			zlib_error(ts, state, self.zst, err, "while finishing compression")
			goto error
		} else {
			self.is_initialised = false
		}

		/* We will only get Z_BUF_ERROR if the output buffer was full
		   but there wasn't more output when we tried again, so it is
		   not an error condition.
		*/
	} else if err != Z_OK && err != Z_BUF_ERROR {
		zlib_error(ts, state, self.zst, err, "while flushing")
		goto error
	}

	return_value = OutputBuffer_Finish(ts, &buffer, len(self.zst.Out))
	if !return_value.IsNULL() {
		goto success
	}

error:
	OutputBuffer_OnError(&buffer)
	return_value = NULL
success:
	self.zst.In, self.zst.Out = nil, nil
	whole = true
	return return_value
}

/* HAVE_ZLIB_COPY: zlib has deflateCopy and inflateCopy. */

/*[clinic input]
zlib.Compress.copy

    cls: defining_class

Return a copy of the compression object.
[clinic start generated code]*/

func zlib_Compress_copy_impl(ts *ThreadState, self *compobject, cls *TypeObject) Value {
	var err int
	// orochi: PyType_GetModuleState(cls) is the interpreter's state (see
	// the header).
	state := zlib_get_state(ts)
	if state == nil {
		return NULL
	}

	return_value := newcompobject(ts, state.Comptype)
	if return_value == nil {
		return NULL
	}

	/* Copy the zstream state
	 * We use ENTER_ZLIB / LEAVE_ZLIB to make this thread-safe
	 */
	if !ENTER_ZLIB(ts, self.lock) {
		return NULL
	}
	err = return_value.zst.DeflateCopy(&self.zst)
	switch err {
	case Z_OK:
	case Z_STREAM_ERROR:
		PyErr_SetString(ts, PyExc_ValueError, "Inconsistent stream state")
		goto error
	case Z_MEM_ERROR:
		PyErr_SetString(ts, PyExc_MemoryError,
			"Can't allocate memory for compression object")
		goto error
	default:
		zlib_error(ts, state, self.zst, err, "while copying compression object")
		goto error
	}
	return_value.unused_data = self.unused_data         // Py_XSETREF(..., Py_NewRef(self->unused_data))
	return_value.unconsumed_tail = self.unconsumed_tail // Py_XSETREF(..., Py_NewRef(self->unconsumed_tail))
	return_value.zdict = self.zdict                     // Py_XSETREF(..., Py_XNewRef(self->zdict))
	return_value.eof = self.eof

	/* Mark it as being initialized */
	return_value.is_initialised = true

	LEAVE_ZLIB(self.lock)
	return valueOf(return_value)

error:
	LEAVE_ZLIB(self.lock)
	return NULL
}

/*[clinic input]
zlib.Compress.__copy__

    cls: defining_class

[clinic start generated code]*/

func zlib_Compress___copy___impl(ts *ThreadState, self *compobject, cls *TypeObject) Value {
	return zlib_Compress_copy_impl(ts, self, cls)
}

/*[clinic input]
zlib.Compress.__deepcopy__

    cls: defining_class
    memo: object
    /

[clinic start generated code]*/

func zlib_Compress___deepcopy___impl(ts *ThreadState, self *compobject, cls *TypeObject,
	memo Value) Value {
	return zlib_Compress_copy_impl(ts, self, cls)
}

/*[clinic input]
zlib.Decompress.copy

    cls: defining_class

Return a copy of the decompression object.
[clinic start generated code]*/

func zlib_Decompress_copy_impl(ts *ThreadState, self *compobject, cls *TypeObject) Value {
	var err int
	// orochi: PyType_GetModuleState(cls) is the interpreter's state (see
	// the header).
	state := zlib_get_state(ts)
	if state == nil {
		return NULL
	}

	return_value := newcompobject(ts, state.Decomptype)
	if return_value == nil {
		return NULL
	}

	/* Copy the zstream state
	 * We use ENTER_ZLIB / LEAVE_ZLIB to make this thread-safe
	 */
	if !ENTER_ZLIB_Decompress(ts, self.lock) {
		return NULL
	}
	err = return_value.zst.InflateCopy(&self.zst)
	switch err {
	case Z_OK:
	case Z_STREAM_ERROR:
		PyErr_SetString(ts, PyExc_ValueError, "Inconsistent stream state")
		goto error
	case Z_MEM_ERROR:
		PyErr_SetString(ts, PyExc_MemoryError,
			"Can't allocate memory for decompression object")
		goto error
	default:
		zlib_error(ts, state, self.zst, err, "while copying decompression object")
		goto error
	}

	return_value.unused_data = self.unused_data         // Py_XSETREF(..., Py_NewRef(self->unused_data))
	return_value.unconsumed_tail = self.unconsumed_tail // Py_XSETREF(..., Py_NewRef(self->unconsumed_tail))
	return_value.zdict = self.zdict                     // Py_XSETREF(..., Py_XNewRef(self->zdict))
	return_value.eof = self.eof

	/* Mark it as being initialized */
	return_value.is_initialised = true

	LEAVE_ZLIB(self.lock)
	return valueOf(return_value)

error:
	LEAVE_ZLIB(self.lock)
	return NULL
}

/*[clinic input]
zlib.Decompress.__copy__

    cls: defining_class

[clinic start generated code]*/

func zlib_Decompress___copy___impl(ts *ThreadState, self *compobject, cls *TypeObject) Value {
	return zlib_Decompress_copy_impl(ts, self, cls)
}

/*[clinic input]
zlib.Decompress.__deepcopy__

    cls: defining_class
    memo: object
    /

[clinic start generated code]*/

func zlib_Decompress___deepcopy___impl(ts *ThreadState, self *compobject, cls *TypeObject,
	memo Value) Value {
	return zlib_Decompress_copy_impl(ts, self, cls)
}

/*[clinic input]
zlib.Decompress.flush

    cls: defining_class
    length: Py_ssize_t(c_default="DEF_BUF_SIZE") = zlib.DEF_BUF_SIZE
        the initial size of the output buffer.
    /

Return a bytes object containing any remaining decompressed data.
[clinic start generated code]*/

func zlib_Decompress_flush_impl(ts *ThreadState, self *compobject, cls *TypeObject,
	length int) Value {
	var err, flush int
	var data Py_buffer
	var return_value Value
	var ibuflen int
	var buffer _BlocksOutputBuffer // {.list = NULL}
	var window _Uint32Window       // output buffer's UINT32_MAX sliding window

	// orochi: PyType_GetModule(cls), which cannot fail here, and its
	// state are the interpreter's state (see the header).
	state := zlib_get_state(ts)
	if state == nil {
		return NULL
	}
	buffer.scratch = &state.block

	if length <= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "length must be greater than zero")
		return NULL
	}

	if !ENTER_ZLIB_Decompress(ts, self.lock) {
		return NULL
	}
	whole := false
	defer zlibLeaveCall(self.lock, &whole)

	/* A previous flush() already reached the end of the stream and freed the
	   decompression state, so there is nothing left to process. */
	if !self.is_initialised {
		whole = true
		return bytes_get_empty()
	}

	if getSimpleBuffer(ts, self.unconsumed_tail, &data) == -1 {
		whole = true
		return NULL
	}

	self.zst.In = data.Buf[:0:data.Len] // self->zst.next_in = data.buf (orochi: see the header)
	ibuflen = data.Len

	if OutputBuffer_WindowInitWithSize(ts, &buffer, &window, length,
		&self.zst.Out) < 0 {
		goto abort
	}

	for {
		arrange_input_buffer(&self.zst, &ibuflen)
		if ibuflen == 0 {
			flush = Z_FINISH
		} else {
			flush = Z_NO_FLUSH
		}

		for {
			if len(self.zst.Out) == 0 {
				if OutputBuffer_WindowGrow(ts, &buffer, &window,
					&self.zst.Out) < 0 {
					goto abort
				}
			}

			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			err = self.zst.Inflate(flush)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

			switch err {
			case Z_OK, Z_BUF_ERROR, Z_STREAM_END:
			default:
				goto save
			}

			if !(len(self.zst.Out) == 0 || err == Z_NEED_DICT) {
				break
			}
		}

		if !(err != Z_STREAM_END && ibuflen != 0) {
			break
		}
	}

save:
	if save_unconsumed_input(ts, self, &data, err) < 0 {
		goto abort
	}

	/* If at end of stream, clean up any memory allocated by zlib. */
	if err == Z_STREAM_END {
		self.eof = 1
		self.is_initialised = false
		err = self.zst.InflateEnd()
		if err != Z_OK {
			zlib_error(ts, state, self.zst, err, "while finishing decompression")
			goto abort
		}
	} else if err != Z_OK && err != Z_BUF_ERROR {
		zlib_error(ts, state, self.zst, err, "while decompressing data")
		goto abort
	}

	return_value = OutputBuffer_WindowFinish(ts, &buffer, &window, len(self.zst.Out))
	if !return_value.IsNULL() {
		goto success
	}

abort:
	OutputBuffer_WindowOnError(&buffer, &window)
	return_value = NULL
success:
	self.zst.In, self.zst.Out = nil, nil
	releaseSimpleBuffer(ts, &data)
	whole = true
	return return_value
}

// ZlibDecompressor is a _ZlibDecompressor object.
type ZlibDecompressor struct {
	Object
	zst         zlib.Stream
	zdict       Value
	lock        *zlibLock
	unused_data Value
	// input_buffer is C's uint8_t *input_buffer: input_buffer_size bytes
	// (orochi: a []byte of that length and capacity, nil for NULL).
	input_buffer      []byte
	input_buffer_size int
	/* zst>avail_in is only 32 bit, so we store the true length
	   separately. Conversion and looping is encapsulated in
	   decompress_buf() */
	avail_in_real  int
	is_initialised bool
	eof            byte /* Py_T_BOOL expects a char */
	needs_input    byte
}

func ZlibDecompressor_CAST(op Value) *ZlibDecompressor { return cast[ZlibDecompressor](op.O) }

/*[clinic input]
class zlib.ZlibDecompressor "ZlibDecompressor *" "&ZlibDecompressorType"
[clinic start generated code]*/

// ZlibDecompressor_dealloc and ZlibDecompressor_traverse: orochi: left
// out (see the header).

// set_inflate_zdict_ZlibDecompressor gives the dictionary self.zdict to the
// inflate stream of the _ZlibDecompressor self.
func set_inflate_zdict_ZlibDecompressor(ts *ThreadState, state *zlibstate, self *ZlibDecompressor) int {
	var zdict_buf Py_buffer
	if getSimpleBuffer(ts, self.zdict, &zdict_buf) == -1 {
		return -1
	}
	if uint(zdict_buf.Len) > math.MaxUint32 { // UINT_MAX
		PyErr_SetString(ts, PyExc_OverflowError,
			"zdict length does not fit in an unsigned int")
		releaseSimpleBuffer(ts, &zdict_buf)
		return -1
	}
	var err int
	err = self.zst.InflateSetDictionary(zlibBufferBytes(&zdict_buf))
	releaseSimpleBuffer(ts, &zdict_buf)
	if err != Z_OK {
		zlib_error(ts, state, self.zst, err, "while setting zdict")
		return -1
	}
	return 0
}

// arrange_output_buffer_with_maximum makes *buffer, the output of
// decompress_buf, length bytes long, doubling it up to max_length when it
// is full, and makes *next_out its free space; it returns the new length,
// -2 when the buffer is full and max_length long, or -1 on error.
// orochi: next_out and avail_out are one slice (see the header):
// *next_out - PyBytes_AS_STRING(*buffer) is the size of *buffer less
// cap(*next_out).
func arrange_output_buffer_with_maximum(ts *ThreadState, next_out *[]byte,
	buffer *Value, length int, max_length int) int {
	var occupied int

	if buffer.IsNULL() {
		*buffer = PyBytes_FromStringAndSizeNULL(ts, length)
		if buffer.IsNULL() {
			return -1
		}
		occupied = 0
	} else {
		occupied = PyBytes_GET_SIZE(*buffer) - cap(*next_out) // *next_out - (uint8_t *)PyBytes_AS_STRING(*buffer)

		if length == occupied {
			var new_length int
			/* can not scale the buffer over max_length */
			if length == max_length {
				return -2
			}
			if length <= (max_length >> 1) {
				new_length = length << 1
			} else {
				new_length = max_length
			}
			if _PyBytes_Resize(ts, buffer, new_length) < 0 {
				return -1
			}
			length = new_length
		}
	}

	// *avail_out = (uint32_t)Py_MIN((size_t)(length - occupied), UINT32_MAX);
	// *next_out = (uint8_t *)PyBytes_AS_STRING(*buffer) + occupied;
	*next_out = zlibBytesData(*buffer)[occupied : occupied+min(length-occupied, math.MaxUint32)]

	return length
}

// Decompress data of length self->avail_in_real in self->state.next_in. The
// output buffer is allocated dynamically and returned. If the max_length is
// of sufficiently low size, max_length is allocated immediately. At most
// max_length bytes are returned, so some of the input may not be consumed.
// self->state.next_in and self->avail_in_real are updated to reflect the
// consumed input.
func decompress_buf(ts *ThreadState, self *ZlibDecompressor, max_length int) Value {
	/* data_size is strictly positive, but because we repeatedly have to
	   compare against max_length and PyBytes_GET_SIZE we declare it as
	   signed */
	return_value := NULL
	var hard_limit int
	var obuflen int
	// orochi: PyType_GetModuleState(Py_TYPE(self)) is the interpreter's
	// state (see the header).
	state := zlib_get_state(ts)
	if state == nil {
		return NULL
	}

	err := Z_OK

	/* When sys.maxsize is passed as default use DEF_BUF_SIZE as start buffer.
	   In this particular case the data may not necessarily be very big, so
	   it is better to grow dynamically.*/
	if (max_length < 0) || max_length == maxSsize { // PY_SSIZE_T_MAX
		hard_limit = maxSsize
		obuflen = DEF_BUF_SIZE
	} else {
		/* Assume that decompressor is used in file decompression with a fixed
		   block size of max_length. In that case we will reach max_length almost
		   always (except at the end of the file). So it makes sense to allocate
		   max_length. */
		hard_limit = max_length
		obuflen = max_length
		if obuflen > DEF_MAX_INITIAL_BUF_SIZE {
			// Safeguard against memory overflow.
			obuflen = DEF_MAX_INITIAL_BUF_SIZE
		}
	}

	for {
		arrange_input_buffer(&self.zst, &self.avail_in_real)

		for {
			obuflen = arrange_output_buffer_with_maximum(ts, &self.zst.Out,
				&return_value,
				obuflen,
				hard_limit)
			if obuflen == -1 {
				PyErr_SetString(ts, PyExc_MemoryError,
					"Insufficient memory for buffer allocation")
				goto error
			} else if obuflen == -2 {
				break
			}
			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			err = self.zst.Inflate(Z_SYNC_FLUSH)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
			switch err {
			case Z_OK, Z_BUF_ERROR, Z_STREAM_END:
			default:
				if err == Z_NEED_DICT {
					goto error
				} else {
					break
				}
			}
			if len(self.zst.Out) != 0 { // while (self->zst.avail_out == 0)
				break
			}
		}
		if !(err != Z_STREAM_END && self.avail_in_real != 0) {
			break
		}
	}

	if err == Z_STREAM_END {
		self.eof = 1
		self.is_initialised = false
		/* Unlike the Decompress object we call inflateEnd here as there are no
		   backwards compatibility issues */
		err = self.zst.InflateEnd()
		if err != Z_OK {
			zlib_error(ts, state, self.zst, err, "while finishing decompression")
			goto error
		}
	} else if err != Z_OK && err != Z_BUF_ERROR {
		zlib_error(ts, state, self.zst, err, "while decompressing data")
		goto error
	}

	self.avail_in_real += len(self.zst.In) // self->zst.avail_in

	// self->zst.next_out - (uint8_t *)PyBytes_AS_STRING(return_value)
	if _PyBytes_Resize(ts, &return_value, PyBytes_GET_SIZE(return_value)-cap(self.zst.Out)) != 0 {
		goto error
	}

	goto success
error:
	return_value = NULL // Py_CLEAR(return_value)
success:
	return return_value
}

// decompress decompresses data (len_ bytes) after the input left over by
// the previous calls, at most max_length bytes of output when max_length
// is not negative. orochi: the pointers into the input are slices whose
// capacity reaches the end of their buffer (see the header):
// self->input_buffer + self->input_buffer_size - self->zst.next_in is
// cap(self.zst.In), and so is data + len - self->zst.next_in.
func decompress(ts *ThreadState, self *ZlibDecompressor, data []byte,
	len_ int, max_length int) Value {
	var input_buffer_in_use bool
	var result Value

	/* Prepend unconsumed input if necessary */
	if self.zst.In != nil { // self->zst.next_in != NULL
		var avail_now, avail_total int

		/* Number of bytes we can append to input buffer */
		avail_now = cap(self.zst.In) - self.avail_in_real // (self->input_buffer + self->input_buffer_size) - (self->zst.next_in + self->avail_in_real)

		/* Number of bytes we can append if we move existing
		   contents to beginning of buffer (overwriting
		   consumed input) */
		avail_total = self.input_buffer_size - self.avail_in_real

		if avail_total < len_ {
			offset := self.input_buffer_size - cap(self.zst.In) // self->zst.next_in - self->input_buffer
			var tmp []byte
			new_size := self.input_buffer_size + len_ - avail_now

			/* Assign to temporary variable first, so we don't
			   lose address of allocated buffer if realloc fails */
			// orochi: PyMem_Realloc(self->input_buffer, new_size) is a
			// new slice with the contents of the old one (see the header).
			if allocTooLarge(new_size) {
				PyErr_SetNone(ts, PyExc_MemoryError)
				return NULL
			}
			tmp = make([]byte, new_size)
			copy(tmp, self.input_buffer)
			self.input_buffer = tmp
			self.input_buffer_size = new_size

			self.zst.In = self.input_buffer[offset:offset] // self->zst.next_in = self->input_buffer + offset
		} else if avail_now < len_ {
			copy(self.input_buffer, self.zst.In[:self.avail_in_real]) // memmove
			self.zst.In = self.input_buffer[:0]                       // self->zst.next_in = self->input_buffer
		}
		copy(self.zst.In[self.avail_in_real:self.avail_in_real+len_], data[:len_]) // memcpy
		self.avail_in_real += len_
		input_buffer_in_use = true
	} else {
		self.zst.In = data[:0:len_] // self->zst.next_in = data
		self.avail_in_real = len_
		input_buffer_in_use = false
	}

	result = decompress_buf(ts, self, max_length)
	if result.IsNULL() {
		self.zst.In = nil // self->zst.next_in = NULL
		return NULL
	}

	if self.eof != 0 {
		self.needs_input = 0

		if self.avail_in_real > 0 {
			unused_data := bytesCopy(self.zst.In[:self.avail_in_real]) // PyBytes_FromStringAndSize((char *)self->zst.next_in, self->avail_in_real)
			if unused_data.IsNULL() {
				goto error
			}
			self.unused_data = unused_data // Py_XSETREF
		}
	} else if self.avail_in_real == 0 {
		self.zst.In = nil // self->zst.next_in = NULL
		self.needs_input = 1
	} else {
		self.needs_input = 0

		/* If we did not use the input buffer, we now have
		   to copy the tail from the caller's buffer into the
		   input buffer */
		if !input_buffer_in_use {

			/* Discard buffer if it's too small
			   (resizing it may needlessly copy the current contents) */
			if self.input_buffer != nil &&
				self.input_buffer_size < self.avail_in_real {
				self.input_buffer = nil // PyMem_Free(self->input_buffer)
			}

			/* Allocate if necessary */
			if self.input_buffer == nil {
				// orochi: PyMem_Malloc(self->avail_in_real) (see the
				// header).
				if allocTooLarge(self.avail_in_real) {
					PyErr_SetNone(ts, PyExc_MemoryError)
					goto error
				}
				self.input_buffer = make([]byte, self.avail_in_real)
				self.input_buffer_size = self.avail_in_real
			}

			/* Copy tail */
			copy(self.input_buffer, self.zst.In[:self.avail_in_real])
			self.zst.In = self.input_buffer[:0] // self->zst.next_in = self->input_buffer
		}
	}
	return result

error:
	self.zst.In = nil // self->zst.next_in = NULL
	return NULL
}

/*[clinic input]
zlib.ZlibDecompressor.decompress

    data: Py_buffer
    max_length: Py_ssize_t=-1

Decompress *data*, returning uncompressed data as bytes.

If *max_length* is nonnegative, returns at most *max_length* bytes
of decompressed data.  If this limit is reached and further output
can be produced, *self.needs_input* will be set to ``False``.  In
this case, the next call to *decompress()* may provide *data* as b''
to obtain more of the output.

If all of the input data was decompressed and returned (either
because this was less than *max_length* bytes, or because
*max_length* was negative), *self.needs_input* will be set to True.

Attempting to decompress data after the end of stream is reached
raises an EOFError.  Any data found after the end of the stream is
ignored and saved in the unused_data attribute.
[clinic start generated code]*/

func zlib_ZlibDecompressor_decompress_impl(ts *ThreadState, self *ZlibDecompressor,
	data *Py_buffer, max_length int) Value {
	result := NULL

	if !ENTER_ZLIB(ts, self.lock) {
		return NULL
	}
	whole := false
	defer zlibLeaveCall(self.lock, &whole)
	if self.eof != 0 {
		PyErr_SetString(ts, PyExc_EOFError, "End of stream already reached")
	} else {
		result = decompress(ts, self, data.Buf, data.Len, max_length)
	}
	whole = true
	return result
}

const zlib__ZlibDecompressor__doc__ = "_ZlibDecompressor(wbits=MAX_WBITS, zdict=b'')\n" +
	"--\n" +
	"\n" +
	"Create a decompressor object for decompressing data incrementally.\n" +
	"\n" +
	"  zdict\n" +
	"    The predefined compression dictionary. This is a sequence of bytes\n" +
	"    (such as a bytes object) containing subsequences that are expected\n" +
	"    to occur frequently in the data that is to be compressed. Those\n" +
	"    subsequences that are expected to be most common should come at the\n" +
	"    end of the dictionary. This must be the same dictionary as used by the\n" +
	"    compressor that produced the input data."

// zlib__ZlibDecompressor_impl makes a decompressor object for decompressing
// data incrementally.
func zlib__ZlibDecompressor_impl(ts *ThreadState, type_ *TypeObject, wbits int, zdict Value) Value {
	// orochi: PyType_GetModuleState(cls) is the interpreter's state (see
	// the header).
	state := zlib_get_state(ts)
	if state == nil {
		return NULL
	}

	// orochi: PyType_GenericAlloc is every type's tp_alloc.
	op := PyType_GenericAlloc(ts, type_, 0)
	if op.IsNULL() {
		return NULL
	}
	self := ZlibDecompressor_CAST(op)
	self.eof = 0
	self.needs_input = 1
	self.avail_in_real = 0
	self.input_buffer = nil
	self.input_buffer_size = 0
	self.zdict = zdict // Py_XNewRef(zdict)
	// orochi: zst.opaque, zst.zalloc and zst.zfree: see the header.
	self.zst.In = nil                    // self->zst.next_in = NULL; self->zst.avail_in = 0
	self.unused_data = bytes_get_empty() // Py_GetConstant(Py_CONSTANT_EMPTY_BYTES)
	if self.unused_data.IsNULL() {
		return NULL
	}
	self.lock = zlibAllocateLock()
	if self.lock == nil {
		PyErr_SetString(ts, PyExc_MemoryError, "Unable to allocate lock")
		return NULL
	}
	err := self.zst.InflateInit2(wbits)
	switch err {
	case Z_OK:
		self.is_initialised = true
		if !self.zdict.IsNULL() && wbits < 0 {
			if set_inflate_zdict_ZlibDecompressor(ts, state, self) < 0 {
				return NULL
			}
		}
		return op
	case Z_STREAM_ERROR:
		PyErr_SetString(ts, PyExc_ValueError, "Invalid initialization option")
		return NULL
	case Z_MEM_ERROR:
		PyErr_SetString(ts, PyExc_MemoryError,
			"Can't allocate memory for decompression object")
		return NULL
	default:
		zlib_error(ts, state, self.zst, err, "while creating decompression object")
		return NULL
	}
}

// zlib__ZlibDecompressor__parser describes the parameters of
// zlib._ZlibDecompressor.
var zlib__ZlibDecompressor__parser = _PyArg_Parser{
	keywords: []string{"wbits", "zdict"},
	fname:    "_ZlibDecompressor",
}

// zlib__ZlibDecompressor is the tp_new of zlib._ZlibDecompressor: the
// parsing of its arguments that Argument Clinic generates.
func zlib__ZlibDecompressor(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [2]Value
	nargs := len(args.ObItem)
	noptargs := nargs
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	wbits := MAX_WBITS
	zdict := NULL

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &zlib__ZlibDecompressor__parser,
		0 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		wbits = PyLong_AsInt(ts, fastargs[0])
		if wbits == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	zdict = fastargs[1]
skip_optional_pos:
	return_value = zlib__ZlibDecompressor_impl(ts, type_, wbits, zdict)

exit:
	return return_value
}

/* --- Modules/clinic/zlibmodule.c.h ------------------------------------- */

const zlib_compress__doc__ = "compress($module, data, /, level=Z_DEFAULT_COMPRESSION, wbits=MAX_WBITS)\n" +
	"--\n" +
	"\n" +
	"Returns a bytes object containing compressed data.\n" +
	"\n" +
	"  data\n" +
	"    Binary data to be compressed.\n" +
	"  level\n" +
	"    Compression level, in 0-9 or -1.\n" +
	"  wbits\n" +
	"    The window buffer size and container format."

// zlib_compress_parser describes the parameters of zlib.compress.
var zlib_compress_parser = _PyArg_Parser{
	keywords: []string{"", "level", "wbits"},
	fname:    "compress",
}

func zlib_compress(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var data Py_buffer        // {NULL, NULL}
	level := Z_DEFAULT_COMPRESSION
	wbits := MAX_WBITS

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zlib_compress_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		level = PyLong_AsInt(ts, args[1])
		if level == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	wbits = PyLong_AsInt(ts, args[2])
	if wbits == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_pos:
	return_value = zlib_compress_impl(ts, module, &data, level, wbits)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

const zlib_decompress__doc__ = "decompress($module, data, /, wbits=MAX_WBITS, bufsize=DEF_BUF_SIZE)\n" +
	"--\n" +
	"\n" +
	"Returns a bytes object containing the uncompressed data.\n" +
	"\n" +
	"  data\n" +
	"    Compressed data.\n" +
	"  wbits\n" +
	"    The window buffer size and container format.\n" +
	"  bufsize\n" +
	"    The initial output buffer size."

// zlib_decompress_parser describes the parameters of zlib.decompress.
var zlib_decompress_parser = _PyArg_Parser{
	keywords: []string{"", "wbits", "bufsize"},
	fname:    "decompress",
}

func zlib_decompress(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var data Py_buffer        // {NULL, NULL}
	wbits := MAX_WBITS
	bufsize := DEF_BUF_SIZE

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zlib_decompress_parser,
		/*minpos*/ 1 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		wbits = PyLong_AsInt(ts, args[1])
		if wbits == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		bufsize = ival
		if bufsize < 0 {
			PyErr_SetString(ts, PyExc_ValueError, "bufsize cannot be negative")
			goto exit
		}
	}
skip_optional_pos:
	return_value = zlib_decompress_impl(ts, module, &data, wbits, bufsize)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

const zlib_compressobj__doc__ = "compressobj($module, /, level=Z_DEFAULT_COMPRESSION, method=DEFLATED,\n" +
	"            wbits=MAX_WBITS, memLevel=DEF_MEM_LEVEL,\n" +
	"            strategy=Z_DEFAULT_STRATEGY, zdict=<unrepresentable>)\n" +
	"--\n" +
	"\n" +
	"Return a compressor object.\n" +
	"\n" +
	"  level\n" +
	"    The compression level (an integer in the range 0-9 or -1; default is\n" +
	"    currently equivalent to 6).  Higher compression levels are slower,\n" +
	"    but produce smaller results.\n" +
	"  method\n" +
	"    The compression algorithm.  If given, this must be DEFLATED.\n" +
	"  wbits\n" +
	"    +9 to +15: The base-two logarithm of the window size.  Include a zlib\n" +
	"        container.\n" +
	"    -9 to -15: Generate a raw stream.\n" +
	"    +25 to +31: Include a gzip container.\n" +
	"  memLevel\n" +
	"    Controls the amount of memory used for internal compression state.\n" +
	"    Valid values range from 1 to 9.  Higher values result in higher memory\n" +
	"    usage, faster compression, and smaller output.\n" +
	"  strategy\n" +
	"    Used to tune the compression algorithm.  Possible values are\n" +
	"    Z_DEFAULT_STRATEGY, Z_FILTERED, and Z_HUFFMAN_ONLY.\n" +
	"  zdict\n" +
	"    The predefined compression dictionary - a sequence of bytes\n" +
	"    containing subsequences that are likely to occur in the input data."

// zlib_compressobj_parser describes the parameters of zlib.compressobj.
var zlib_compressobj_parser = _PyArg_Parser{
	keywords: []string{"level", "method", "wbits", "memLevel", "strategy", "zdict"},
	fname:    "compressobj",
}

func zlib_compressobj(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [6]Value
	noptargs := len(args) - 0 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	level := Z_DEFAULT_COMPRESSION
	method := DEFLATED
	wbits := MAX_WBITS
	memLevel := DEF_MEM_LEVEL
	strategy := Z_DEFAULT_STRATEGY
	var zdict Py_buffer // {NULL, NULL}

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zlib_compressobj_parser,
		/*minpos*/ 0 /*maxpos*/, 6 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		level = PyLong_AsInt(ts, args[0])
		if level == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[1].IsNULL() {
		method = PyLong_AsInt(ts, args[1])
		if method == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[2].IsNULL() {
		wbits = PyLong_AsInt(ts, args[2])
		if wbits == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[3].IsNULL() {
		memLevel = PyLong_AsInt(ts, args[3])
		if memLevel == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[4].IsNULL() {
		strategy = PyLong_AsInt(ts, args[4])
		if strategy == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if getSimpleBuffer(ts, args[5], &zdict) != 0 {
		goto exit
	}
skip_optional_pos:
	return_value = zlib_compressobj_impl(ts, module, level, method, wbits, memLevel, strategy, &zdict)

exit:
	/* Cleanup for zdict */
	if !zdict.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &zdict)
	}

	return return_value
}

const zlib_decompressobj__doc__ = "decompressobj($module, /, wbits=MAX_WBITS, zdict=b'')\n" +
	"--\n" +
	"\n" +
	"Return a decompressor object.\n" +
	"\n" +
	"  wbits\n" +
	"    The window buffer size and container format.\n" +
	"  zdict\n" +
	"    The predefined compression dictionary.  This must be the same\n" +
	"    dictionary as used by the compressor that produced the input data."

// zlib_decompressobj_parser describes the parameters of
// zlib.decompressobj.
var zlib_decompressobj_parser = _PyArg_Parser{
	keywords: []string{"wbits", "zdict"},
	fname:    "decompressobj",
}

func zlib_decompressobj(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 0 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 0
	wbits := MAX_WBITS
	zdict := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zlib_decompressobj_parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		wbits = PyLong_AsInt(ts, args[0])
		if wbits == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	zdict = args[1]
skip_optional_pos:
	return_value = zlib_decompressobj_impl(ts, module, wbits, zdict)

exit:
	return return_value
}

const zlib_Compress_compress__doc__ = "compress($self, data, /)\n" +
	"--\n" +
	"\n" +
	"Returns a bytes object containing compressed data.\n" +
	"\n" +
	"  data\n" +
	"    Binary data to be compressed.\n" +
	"\n" +
	"After calling this function, some of the input data may still\n" +
	"be stored in internal buffers for later processing.\n" +
	"Call the flush() method to clear these buffers."

// zlib_Compress_compress_parser describes the parameters of
// zlib.Compress.compress.
var zlib_Compress_compress_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "compress",
}

func zlib_Compress_compress(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var data Py_buffer // {NULL, NULL}

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zlib_Compress_compress_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	return_value = zlib_Compress_compress_impl(ts, _compobject_CAST(self), cls, &data)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

const zlib_Decompress_decompress__doc__ = "decompress($self, data, /, max_length=0)\n" +
	"--\n" +
	"\n" +
	"Return a bytes object containing the decompressed version of the data.\n" +
	"\n" +
	"  data\n" +
	"    The binary data to decompress.\n" +
	"  max_length\n" +
	"    The maximum allowable length of the decompressed data.\n" +
	"    Unconsumed input data will be stored in\n" +
	"    the unconsumed_tail attribute.\n" +
	"\n" +
	"After calling this function, some of the input data may still be\n" +
	"stored in internal buffers for later processing.\n" +
	"Call the flush() method to clear these buffers."

// zlib_Decompress_decompress_parser describes the parameters of
// zlib.Decompress.decompress.
var zlib_Decompress_decompress_parser = _PyArg_Parser{
	keywords: []string{"", "max_length"},
	fname:    "decompress",
}

func zlib_Decompress_decompress(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var data Py_buffer        // {NULL, NULL}
	max_length := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zlib_Decompress_decompress_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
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
		max_length = ival
		if max_length < 0 {
			PyErr_SetString(ts, PyExc_ValueError, "max_length cannot be negative")
			goto exit
		}
	}
skip_optional_pos:
	return_value = zlib_Decompress_decompress_impl(ts, _compobject_CAST(self), cls, &data, max_length)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

const zlib_Compress_flush__doc__ = "flush($self, mode=zlib.Z_FINISH, /)\n" +
	"--\n" +
	"\n" +
	"Return a bytes object containing any remaining compressed data.\n" +
	"\n" +
	"  mode\n" +
	"    One of the constants Z_SYNC_FLUSH, Z_FULL_FLUSH, Z_FINISH.\n" +
	"    If mode == Z_FINISH, the compressor object can no longer be\n" +
	"    used after calling the flush() method.  Otherwise, more data\n" +
	"    can still be compressed."

// zlib_Compress_flush_parser describes the parameters of
// zlib.Compress.flush.
var zlib_Compress_flush_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "flush",
}

func zlib_Compress_flush(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	mode := Z_FINISH

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zlib_Compress_flush_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional_posonly
	}
	mode = PyLong_AsInt(ts, args[0])
	if mode == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_posonly:
	return_value = zlib_Compress_flush_impl(ts, _compobject_CAST(self), cls, mode)

exit:
	return return_value
}

/* defined(HAVE_ZLIB_COPY) */

const zlib_Compress_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the compression object."

func zlib_Compress_copy(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	if nargs != 0 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "copy() takes no arguments")
		return NULL
	}
	return zlib_Compress_copy_impl(ts, _compobject_CAST(self), cls)
}

const zlib_Compress___copy____doc__ = "__copy__($self, /)\n" +
	"--\n" +
	"\n"

func zlib_Compress___copy__(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	if nargs != 0 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "__copy__() takes no arguments")
		return NULL
	}
	return zlib_Compress___copy___impl(ts, _compobject_CAST(self), cls)
}

const zlib_Compress___deepcopy____doc__ = "__deepcopy__($self, memo, /)\n" +
	"--\n" +
	"\n"

// zlib_Compress___deepcopy___parser describes the parameters of
// zlib.Compress.__deepcopy__.
var zlib_Compress___deepcopy___parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "__deepcopy__",
}

func zlib_Compress___deepcopy__(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var memo Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zlib_Compress___deepcopy___parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	memo = args[0]
	return_value = zlib_Compress___deepcopy___impl(ts, _compobject_CAST(self), cls, memo)

exit:
	return return_value
}

const zlib_Decompress_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the decompression object."

func zlib_Decompress_copy(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	if nargs != 0 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "copy() takes no arguments")
		return NULL
	}
	return zlib_Decompress_copy_impl(ts, _compobject_CAST(self), cls)
}

const zlib_Decompress___copy____doc__ = "__copy__($self, /)\n" +
	"--\n" +
	"\n"

func zlib_Decompress___copy__(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	if nargs != 0 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "__copy__() takes no arguments")
		return NULL
	}
	return zlib_Decompress___copy___impl(ts, _compobject_CAST(self), cls)
}

const zlib_Decompress___deepcopy____doc__ = "__deepcopy__($self, memo, /)\n" +
	"--\n" +
	"\n"

// zlib_Decompress___deepcopy___parser describes the parameters of
// zlib.Decompress.__deepcopy__.
var zlib_Decompress___deepcopy___parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "__deepcopy__",
}

func zlib_Decompress___deepcopy__(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var memo Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zlib_Decompress___deepcopy___parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	memo = args[0]
	return_value = zlib_Decompress___deepcopy___impl(ts, _compobject_CAST(self), cls, memo)

exit:
	return return_value
}

const zlib_Decompress_flush__doc__ = "flush($self, length=zlib.DEF_BUF_SIZE, /)\n" +
	"--\n" +
	"\n" +
	"Return a bytes object containing any remaining decompressed data.\n" +
	"\n" +
	"  length\n" +
	"    the initial size of the output buffer."

// zlib_Decompress_flush_parser describes the parameters of
// zlib.Decompress.flush.
var zlib_Decompress_flush_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "flush",
}

func zlib_Decompress_flush(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	length := DEF_BUF_SIZE

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zlib_Decompress_flush_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional_posonly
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
		length = ival
	}
skip_optional_posonly:
	return_value = zlib_Decompress_flush_impl(ts, _compobject_CAST(self), cls, length)

exit:
	return return_value
}

const zlib_ZlibDecompressor_decompress__doc__ = "decompress($self, /, data, max_length=-1)\n" +
	"--\n" +
	"\n" +
	"Decompress *data*, returning uncompressed data as bytes.\n" +
	"\n" +
	"If *max_length* is nonnegative, returns at most *max_length* bytes\n" +
	"of decompressed data.  If this limit is reached and further output\n" +
	"can be produced, *self.needs_input* will be set to ``False``.  In\n" +
	"this case, the next call to *decompress()* may provide *data* as b''\n" +
	"to obtain more of the output.\n" +
	"\n" +
	"If all of the input data was decompressed and returned (either\n" +
	"because this was less than *max_length* bytes, or because\n" +
	"*max_length* was negative), *self.needs_input* will be set to True.\n" +
	"\n" +
	"Attempting to decompress data after the end of stream is reached\n" +
	"raises an EOFError.  Any data found after the end of the stream is\n" +
	"ignored and saved in the unused_data attribute."

// zlib_ZlibDecompressor_decompress_parser describes the parameters of
// zlib._ZlibDecompressor.decompress.
var zlib_ZlibDecompressor_decompress_parser = _PyArg_Parser{
	keywords: []string{"data", "max_length"},
	fname:    "decompress",
}

func zlib_ZlibDecompressor_decompress(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var data Py_buffer        // {NULL, NULL}
	max_length := -1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &zlib_ZlibDecompressor_decompress_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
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
		max_length = ival
	}
skip_optional_pos:
	return_value = zlib_ZlibDecompressor_decompress_impl(ts, ZlibDecompressor_CAST(self), &data, max_length)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

const zlib_adler32__doc__ = "adler32($module, data, value=1, /)\n" +
	"--\n" +
	"\n" +
	"Compute an Adler-32 checksum of data.\n" +
	"\n" +
	"  value\n" +
	"    Starting value of the checksum.\n" +
	"\n" +
	"The returned checksum is an integer."

func zlib_adler32(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer // {NULL, NULL}
	var value uint32 = 1

	if !_PyArg_CheckPositional(ts, "adler32", nargs, 1, 2) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if !zlibUint32BitwiseConverter(ts, args[1], &value) {
		goto exit
	}
skip_optional:
	return_value = zlib_adler32_impl(ts, module, &data, value)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

const zlib_crc32__doc__ = "crc32($module, data, value=0, /)\n" +
	"--\n" +
	"\n" +
	"Compute a CRC-32 checksum of data.\n" +
	"\n" +
	"  value\n" +
	"    Starting value of the checksum.\n" +
	"\n" +
	"The returned checksum is an integer."

func zlib_crc32(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var data Py_buffer // {NULL, NULL}
	var value uint32 = 0
	var _return_value uint32

	if !_PyArg_CheckPositional(ts, "crc32", nargs, 1, 2) {
		goto exit
	}
	if getSimpleBuffer(ts, args[0], &data) != 0 {
		goto exit
	}
	if nargs < 2 {
		goto skip_optional
	}
	if !zlibUint32BitwiseConverter(ts, args[1], &value) {
		goto exit
	}
skip_optional:
	_return_value = zlib_crc32_impl(ts, module, &data, value)
	if (_return_value == math.MaxUint32) && PyErr_Occurred(ts) != nil { // (unsigned int)-1
		goto exit
	}
	return_value = PyLong_FromUnsignedLong(uint64(_return_value))

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		releaseSimpleBuffer(ts, &data)
	}

	return return_value
}

/* --- Modules/zlibmodule.c, continued ----------------------------------- */

var comp_methods = []PyMethodDef{
	{MlName: "compress", MlMeth: methMethod(zlib_Compress_compress), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_Compress_compress__doc__},
	{MlName: "flush", MlMeth: methMethod(zlib_Compress_flush), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_Compress_flush__doc__},
	{MlName: "copy", MlMeth: methMethod(zlib_Compress_copy), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_Compress_copy__doc__},
	{MlName: "__copy__", MlMeth: methMethod(zlib_Compress___copy__), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_Compress___copy____doc__},
	{MlName: "__deepcopy__", MlMeth: methMethod(zlib_Compress___deepcopy__), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_Compress___deepcopy____doc__},
}

var Decomp_methods = []PyMethodDef{
	{MlName: "decompress", MlMeth: methMethod(zlib_Decompress_decompress), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_Decompress_decompress__doc__},
	{MlName: "flush", MlMeth: methMethod(zlib_Decompress_flush), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_Decompress_flush__doc__},
	{MlName: "copy", MlMeth: methMethod(zlib_Decompress_copy), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_Decompress_copy__doc__},
	{MlName: "__copy__", MlMeth: methMethod(zlib_Decompress___copy__), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_Decompress___copy____doc__},
	{MlName: "__deepcopy__", MlMeth: methMethod(zlib_Decompress___deepcopy__), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_Decompress___deepcopy____doc__},
}

var ZlibDecompressor_methods = []PyMethodDef{
	{MlName: "decompress", MlMeth: methFastcallKw(zlib_ZlibDecompressor_decompress), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_ZlibDecompressor_decompress__doc__},
}

// Decomp_unused_data_get and Decomp_unconsumed_tail_get are the getters
// of zlib.Decompress's unused_data and unconsumed_tail.
func Decomp_unused_data_get(ts *ThreadState, op Value, closure any) Value {
	self := _compobject_CAST(op)
	PyMutex_Lock(ts, &self.lock.mu)
	result := self.unused_data
	PyMutex_Unlock(&self.lock.mu)
	return result
}

func Decomp_unconsumed_tail_get(ts *ThreadState, op Value, closure any) Value {
	self := _compobject_CAST(op)
	PyMutex_Lock(ts, &self.lock.mu)
	result := self.unconsumed_tail
	PyMutex_Unlock(&self.lock.mu)
	return result
}

var Decomp_getset = []PyGetSetDef{
	{Name: "unused_data", Get: Decomp_unused_data_get},
	{Name: "unconsumed_tail", Get: Decomp_unconsumed_tail_get},
}

// Decomp_members are the members of zlib.Decompress (COMP_OFF(x) is
// offsetof(compobject, x)): eof (Py_T_BOOL).
var Decomp_members = []PyMemberDef{
	{Name: "eof", Get: func(ts *ThreadState, obj Value) Value {
		return PyBool_FromLong(_compobject_CAST(obj).eof != 0)
	}, Flags: Py_READONLY, ReadOnly: true},
}

const ZlibDecompressor_eof__doc__ = "True if the end-of-stream marker has been reached."

const ZlibDecompressor_unused_data__doc__ = "Data found after the end of the compressed stream."

const ZlibDecompressor_needs_input_doc = "True if more input is needed before more decompressed data can be produced."

// ZlibDecompressor_members are the members of zlib._ZlibDecompressor: eof
// and needs_input (Py_T_BOOL) and unused_data (Py_T_OBJECT_EX, which
// raises AttributeError when it is NULL).
var ZlibDecompressor_members = []PyMemberDef{
	{Name: "eof", Get: func(ts *ThreadState, obj Value) Value {
		return PyBool_FromLong(ZlibDecompressor_CAST(obj).eof != 0)
	}, Flags: Py_READONLY, ReadOnly: true, Doc: ZlibDecompressor_eof__doc__},
	{Name: "needs_input", Get: func(ts *ThreadState, obj Value) Value {
		return PyBool_FromLong(ZlibDecompressor_CAST(obj).needs_input != 0)
	}, Flags: Py_READONLY, ReadOnly: true, Doc: ZlibDecompressor_needs_input_doc},
}

// ZlibDecompressor_unused_data_get is the getter of
// zlib._ZlibDecompressor's unused_data.
func ZlibDecompressor_unused_data_get(ts *ThreadState, op Value, closure any) Value {
	self := ZlibDecompressor_CAST(op)
	PyMutex_Lock(ts, &self.lock.mu)
	result := self.unused_data
	PyMutex_Unlock(&self.lock.mu)
	return result
}

var ZlibDecompressor_getset = []PyGetSetDef{
	{Name: "unused_data", Get: ZlibDecompressor_unused_data_get, Doc: ZlibDecompressor_unused_data__doc__},
}

/*[clinic input]
zlib.adler32

    data: Py_buffer
    value: unsigned_int(bitwise=True) = 1
        Starting value of the checksum.
    /

Compute an Adler-32 checksum of data.

The returned checksum is an integer.
[clinic start generated code]*/

func zlib_adler32_impl(ts *ThreadState, module Value, data *Py_buffer, value uint32) Value {
	/* Releasing the GIL for very small buffers is inefficient
	   and may lower performance */
	if data.Len > 1024*5 {
		buf := data.Buf[:data.Len]
		len_ := data.Len

		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		/* Avoid truncation of length for very large buffers. adler32() takes
		   length as an unsigned int, which may be narrower than Py_ssize_t. */
		for uint(len_) > math.MaxUint32 { // UINT_MAX
			value = zlib.Adler32(value, buf[:math.MaxUint32])
			buf = buf[math.MaxUint32:]
			len_ -= math.MaxUint32
		}
		value = zlib.Adler32(value, buf[:len_])
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	} else {
		value = zlib.Adler32(value, zlibBufferBytes(data))
	}
	return PyLong_FromUnsignedLong(uint64(value & 0xffffffff))
}

/*[clinic input]
zlib.crc32 -> unsigned_int

    data: Py_buffer
    value: unsigned_int(bitwise=True) = 0
        Starting value of the checksum.
    /

Compute a CRC-32 checksum of data.

The returned checksum is an integer.
[clinic start generated code]*/

func zlib_crc32_impl(ts *ThreadState, module Value, data *Py_buffer, value uint32) uint32 {
	/* Releasing the GIL for very small buffers is inefficient
	   and may lower performance */
	if data.Len > 1024*5 {
		buf := data.Buf[:data.Len]
		len_ := data.Len

		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		/* Avoid truncation of length for very large buffers. crc32() takes
		   length as an unsigned int, which may be narrower than Py_ssize_t.
		   We further limit size due to bugs in Apple's macOS zlib.
		   See https://github.com/python/cpython/issues/105967.
		*/
		const ZLIB_CRC_CHUNK_SIZE = 0x40000000
		for len_ > ZLIB_CRC_CHUNK_SIZE {
			value = zlib.CRC32(value, buf[:ZLIB_CRC_CHUNK_SIZE])
			buf = buf[ZLIB_CRC_CHUNK_SIZE:]
			len_ -= ZLIB_CRC_CHUNK_SIZE
		}
		value = zlib.CRC32(value, buf[:len_])
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	} else {
		value = zlib.CRC32(value, zlibBufferBytes(data))
	}
	return value
}

// zlibUint32BitwiseConverter is Argument Clinic's unsigned_int(bitwise=True)
// conversion of 3.15: the low 32 bits of an int-like object, with the
// deprecation warning that values needing more bytes now get.
func zlibUint32BitwiseConverter(ts *ThreadState, arg Value, out *uint32) bool {
	var buf [4]byte
	bytes := PyLong_AsNativeBytes(ts, arg, buf[:],
		Py_ASNATIVEBYTES_NATIVE_ENDIAN|
			Py_ASNATIVEBYTES_ALLOW_INDEX|
			Py_ASNATIVEBYTES_UNSIGNED_BUFFER)
	if bytes < 0 {
		return false
	}
	*out = uint32(nativeUint(buf[:]))
	if bytes > len(buf) {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"integer value out of range", 1) < 0 {
			return false
		}
	}
	return true
}

// adler32Combine is zlib's adler32_combine.
func adler32Combine(adler1, adler2 uint32, len2 int) uint32 {
	const BASE = 65521
	len2 %= BASE
	rem := uint32(len2)
	sum1 := adler1 & 0xffff
	sum2 := rem * sum1
	sum2 %= BASE
	sum1 += (adler2 & 0xffff) + BASE - 1
	sum2 += ((adler1 >> 16) & 0xffff) + ((adler2 >> 16) & 0xffff) + BASE - rem
	if sum1 >= BASE {
		sum1 -= BASE
	}
	if sum1 >= BASE {
		sum1 -= BASE
	}
	if sum2 >= BASE {
		sum2 -= BASE
	}
	if sum2 >= BASE {
		sum2 -= BASE
	}
	if sum2 >= BASE {
		sum2 -= BASE
	}
	return sum1 | (sum2 << 16)
}

// gf2MatrixTimes is zlib's gf2_matrix_times.
func gf2MatrixTimes(mat *[32]uint32, vec uint32) uint32 {
	sum := uint32(0)
	n := 0
	for vec != 0 {
		if vec&1 != 0 {
			sum ^= mat[n]
		}
		vec >>= 1
		n++
	}
	return sum
}

// gf2MatrixSquare is zlib's gf2_matrix_square.
func gf2MatrixSquare(square, mat *[32]uint32) {
	for n := 0; n < 32; n++ {
		square[n] = gf2MatrixTimes(mat, mat[n])
	}
}

// crc32Combine is zlib's crc32_combine.
func crc32Combine(crc1, crc2 uint32, len2 int) uint32 {
	var even, odd [32]uint32
	odd[0] = 0xedb88320
	row := uint32(1)
	for n := 1; n < 32; n++ {
		odd[n] = row
		row <<= 1
	}
	gf2MatrixSquare(&even, &odd)
	gf2MatrixSquare(&odd, &even)
	for len2 != 0 {
		gf2MatrixSquare(&even, &odd)
		if len2&1 != 0 {
			crc1 = gf2MatrixTimes(&even, crc1)
		}
		len2 >>= 1
		if len2 == 0 {
			break
		}
		gf2MatrixSquare(&odd, &even)
		if len2&1 != 0 {
			crc1 = gf2MatrixTimes(&odd, crc1)
		}
		len2 >>= 1
	}
	return crc1 ^ crc2
}

// zlib_adler32_combine_impl combines two Adler-32 checksums into one.
func zlib_adler32_combine_impl(ts *ThreadState, module Value, adler1, adler2 uint32, len2obj Value) uint32 {
	len2 := PyLong_AsSsize_t(ts, len2obj)
	if len2 < 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_ValueError, "len2 must be non-negative")
		}
		return math.MaxUint32
	}
	return adler32Combine(adler1, adler2, len2)
}

// zlib_crc32_combine_impl combines two CRC-32 checksums into one.
func zlib_crc32_combine_impl(ts *ThreadState, module Value, crc1, crc2 uint32, len2obj Value) uint32 {
	len2 := PyLong_AsSsize_t(ts, len2obj)
	if len2 < 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_ValueError, "len2 must be non-negative")
		}
		return math.MaxUint32
	}
	return crc32Combine(crc1, crc2, len2)
}

// zlib_getattr is the module __getattr__: the deprecated __version__,
// and the AttributeError of every other missing attribute.
func zlib_getattr(ts *ThreadState, self Value, args *TupleObject) Value {
	var name Value
	if !PyArg_UnpackTuple(ts, args, "__getattr__", 1, 1, &name) {
		return NULL
	}
	if PyUnicode_Check(name) && PyUnicode_EqualToUTF8(name, "__version__") {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"'__version__' is deprecated and slated for removal in Python 3.20", 1) < 0 {
			return NULL
		}
		return PyUnicode_FromString("1.0")
	}
	PyErr_Format(ts, PyExc_AttributeError, "module 'zlib' has no attribute %R", name)
	return NULL
}

var zlib_methods = []PyMethodDef{
	{MlName: "adler32", MlMeth: methFastcall(zlib_adler32), MlFlags: METH_FASTCALL, MlDoc: zlib_adler32__doc__},
	{MlName: "adler32_combine", MlMeth: methFastcall(zlib_adler32_combine), MlFlags: METH_FASTCALL, MlDoc: zlib_adler32_combine__doc__},
	{MlName: "compress", MlMeth: methFastcallKw(zlib_compress), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_compress__doc__},
	{MlName: "compressobj", MlMeth: methFastcallKw(zlib_compressobj), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_compressobj__doc__},
	{MlName: "crc32", MlMeth: methFastcall(zlib_crc32), MlFlags: METH_FASTCALL, MlDoc: zlib_crc32__doc__},
	{MlName: "crc32_combine", MlMeth: methFastcall(zlib_crc32_combine), MlFlags: METH_FASTCALL, MlDoc: zlib_crc32_combine__doc__},
	{MlName: "decompress", MlMeth: methFastcallKw(zlib_decompress), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_decompress__doc__},
	{MlName: "decompressobj", MlMeth: methFastcallKw(zlib_decompressobj), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: zlib_decompressobj__doc__},
	{MlName: "__getattr__", MlMeth: methVarargs(zlib_getattr), MlFlags: METH_VARARGS, MlDoc: "Module __getattr__"},
}

// Comptype is zlib.Compress, Decomptype zlib.Decompress and
// ZlibDecompressorType zlib._ZlibDecompressor (orochi: static types, see
// the header).
var Comptype, Decomptype, ZlibDecompressorType TypeObject

const zlib_module_documentation = "The functions in this module allow compression and decompression using the\n" +
	"zlib library, which is based on GNU zip.\n" +
	"\n" +
	"adler32(string[, start]) -- Compute an Adler-32 checksum.\n" +
	"adler32_combine(adler1, adler2, len2, /) -- Combine two Adler-32 checksums.\n" +
	"compress(data[, level]) -- Compress data, with compression level 0-9 or -1.\n" +
	"compressobj([level[, ...]]) -- Return a compressor object.\n" +
	"crc32(string[, start]) -- Compute a CRC-32 checksum.\n" +
	"crc32_combine(crc1, crc2, len2, /) -- Combine two CRC-32 checksums.\n" +
	"decompress(string,[wbits],[bufsize]) -- Decompresses a compressed string.\n" +
	"decompressobj([wbits[, zdict]]) -- Return a decompressor object.\n" +
	"\n" +
	"'wbits' is window buffer size and container format.\n" +
	"Compressor objects support compress() and flush() methods; decompressor\n" +
	"objects support decompress() and flush()."

// zlib_clear, zlib_traverse and zlib_free: orochi: left out (see the
// header).

func zlib_exec(ts *ThreadState, mod Value) int {
	// orochi: the state is the interpreter's, which zlib_get_state makes
	// the first time with the static types (C makes them here with
	// PyType_FromModuleAndSpec) and zlib.error (C's PyErr_NewException
	// here); see the header.
	state := zlib_get_state(ts)
	if state == nil {
		return -1
	}
	PyModule_SetState(mod, state)

	if PyModule_AddObjectRef(ts, mod, "error", state.ZlibError) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, mod, "_ZlibDecompressor",
		typeValue(state.ZlibDecompressorType)) < 0 {
		return -1
	}

	// ZLIB_ADD_INT_MACRO(c) for each constant, in C's order.
	for _, c := range []struct {
		name  string
		value int64
	}{
		{"MAX_WBITS", MAX_WBITS},
		{"DEFLATED", DEFLATED},
		{"DEF_MEM_LEVEL", DEF_MEM_LEVEL},
		{"DEF_BUF_SIZE", DEF_BUF_SIZE},
		// compression levels
		{"Z_NO_COMPRESSION", Z_NO_COMPRESSION},
		{"Z_BEST_SPEED", Z_BEST_SPEED},
		{"Z_BEST_COMPRESSION", Z_BEST_COMPRESSION},
		{"Z_DEFAULT_COMPRESSION", Z_DEFAULT_COMPRESSION},
		// compression strategies
		{"Z_FILTERED", Z_FILTERED},
		{"Z_HUFFMAN_ONLY", Z_HUFFMAN_ONLY},
		{"Z_RLE", Z_RLE},     // Z_RLE: 1.2.0.1
		{"Z_FIXED", Z_FIXED}, // Z_FIXED: 1.2.2.2
		{"Z_DEFAULT_STRATEGY", Z_DEFAULT_STRATEGY},
		// allowed flush values
		{"Z_NO_FLUSH", Z_NO_FLUSH},
		{"Z_PARTIAL_FLUSH", Z_PARTIAL_FLUSH},
		{"Z_SYNC_FLUSH", Z_SYNC_FLUSH},
		{"Z_FULL_FLUSH", Z_FULL_FLUSH},
		{"Z_FINISH", Z_FINISH},
		{"Z_BLOCK", Z_BLOCK}, // Z_BLOCK: 1.2.0.5 for inflate, 1.2.3.4 for deflate
		{"Z_TREES", Z_TREES}, // Z_TREES: 1.2.3.4, only for inflate
	} {
		if PyModule_AddIntConstant(ts, mod, c.name, c.value) < 0 {
			return -1
		}
	}
	if PyModule_Add(ts, mod, "ZLIB_VERSION",
		PyUnicode_FromString(zlib.Version)) < 0 {
		return -1
	}
	if PyModule_Add(ts, mod, "ZLIB_RUNTIME_VERSION",
		PyUnicode_FromString(zlib.ZlibVersion())) < 0 {
		return -1
	}
	// ZLIBNG_VERSION: orochi: left out (see the header).
	return 0
}

// zlibmodule is the definition of the zlib module (orochi: zlib_slots
// is its MExec; see the header for the other slots and the functions of
// the state).
var zlibmodule = PyModuleDef{
	MName:    "zlib",
	MDoc:     zlib_module_documentation,
	MMethods: zlib_methods,
	MExec:    zlib_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_zlib makes the zlib module.
func PyInit_zlib(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &zlibmodule)
}

func init() {
	// Comptype_slots and Comptype_spec.
	Comptype = TypeObject{
		TpName:      "zlib.Compress",
		specSlots:   true,
		TpBasicsize: 168, // sizeof(compobject)
		// Py_tp_dealloc and Py_tp_traverse: see the header.
		TpMethods: comp_methods,
		TpFlags: Py_TPFLAGS_DEFAULT |
			Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[compobject](0),
	}

	// Decomptype_slots and Decomptype_spec.
	Decomptype = TypeObject{
		TpName:      "zlib.Decompress",
		specSlots:   true,
		TpBasicsize: 168, // sizeof(compobject)
		// Py_tp_dealloc and Py_tp_traverse: see the header.
		TpMethods: Decomp_methods,
		TpMembers: Decomp_members,
		TpGetset:  Decomp_getset,
		TpFlags: Py_TPFLAGS_DEFAULT |
			Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[compobject](0),
	}

	// ZlibDecompressor_type_slots and ZlibDecompressor_type_spec.
	ZlibDecompressorType = TypeObject{
		TpName:      "zlib._ZlibDecompressor",
		specSlots:   true,
		TpBasicsize: 184, // sizeof(ZlibDecompressor)
		// Py_tp_dealloc and Py_tp_traverse: see the header.
		TpMembers: ZlibDecompressor_members,
		TpGetset:  ZlibDecompressor_getset,
		TpNew:     zlib__ZlibDecompressor,
		TpDoc:     zlib__ZlibDecompressor__doc__,
		TpMethods: ZlibDecompressor_methods,
		// Calling PyType_GetModuleState() on a subclass is not safe.
		// ZlibDecompressor_type_spec does not have Py_TPFLAGS_BASETYPE flag
		// which prevents to create a subclass.
		// So calling PyType_GetModuleState() in this file is always safe.
		TpFlags: Py_TPFLAGS_DEFAULT |
			Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[ZlibDecompressor](0),
	}

	registerStaticType(&Comptype)
	registerStaticType(&Decomptype)
	registerStaticType(&ZlibDecompressorType)

	PyImport_AppendInittab("zlib", PyInit_zlib)
}

const zlib_adler32_combine__doc__ = "adler32_combine($module, adler1, adler2, len2, /)\n" +
	"--\n" +
	"\n" +
	"Combine two Adler-32 checksums into one.\n" +
	"\n" +
	"  adler1\n" +
	"    Adler-32 checksum for sequence A\n" +
	"  adler2\n" +
	"    Adler-32 checksum for sequence B\n" +
	"  len2\n" +
	"    Length of sequence B\n" +
	"\n" +
	"Given the Adler-32 checksum 'adler1' of a sequence A and the\n" +
	"Adler-32 checksum 'adler2' of a sequence B of length 'len2',\n" +
	"return the Adler-32 checksum of A and B concatenated."

// zlib_adler32_combine is the parsing of zlib.adler32_combine's arguments
// that Argument Clinic generates.
func zlib_adler32_combine(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var adler1, adler2 uint32
	var _return_value uint32

	if !_PyArg_CheckPositional(ts, "adler32_combine", nargs, 3, 3) {
		goto exit
	}
	if !zlibUint32BitwiseConverter(ts, args[0], &adler1) {
		goto exit
	}
	if !zlibUint32BitwiseConverter(ts, args[1], &adler2) {
		goto exit
	}
	if !PyLong_Check(args[2]) {
		_PyArg_BadArgument(ts, "adler32_combine", "argument 3", "int", args[2])
		goto exit
	}
	_return_value = zlib_adler32_combine_impl(ts, module, adler1, adler2, args[2])
	if _return_value == math.MaxUint32 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromUnsignedLong(uint64(_return_value))

exit:
	return return_value
}

const zlib_crc32_combine__doc__ = "crc32_combine($module, crc1, crc2, len2, /)\n" +
	"--\n" +
	"\n" +
	"Combine two CRC-32 checksums into one.\n" +
	"\n" +
	"  crc1\n" +
	"    CRC-32 checksum for sequence A\n" +
	"  crc2\n" +
	"    CRC-32 checksum for sequence B\n" +
	"  len2\n" +
	"    Length of sequence B\n" +
	"\n" +
	"Given the CRC-32 checksum 'crc1' of a sequence A and the\n" +
	"CRC-32 checksum 'crc2' of a sequence B of length 'len2',\n" +
	"return the CRC-32 checksum of A and B concatenated."

// zlib_crc32_combine is the parsing of zlib.crc32_combine's arguments
// that Argument Clinic generates.
func zlib_crc32_combine(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var crc1, crc2 uint32
	var _return_value uint32

	if !_PyArg_CheckPositional(ts, "crc32_combine", nargs, 3, 3) {
		goto exit
	}
	if !zlibUint32BitwiseConverter(ts, args[0], &crc1) {
		goto exit
	}
	if !zlibUint32BitwiseConverter(ts, args[1], &crc2) {
		goto exit
	}
	if !PyLong_Check(args[2]) {
		_PyArg_BadArgument(ts, "crc32_combine", "argument 3", "int", args[2])
		goto exit
	}
	_return_value = zlib_crc32_combine_impl(ts, module, crc1, crc2, args[2])
	if _return_value == math.MaxUint32 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromUnsignedLong(uint64(_return_value))

exit:
	return return_value
}
