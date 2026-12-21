// Translates Modules/_bz2module.c of CPython 3.14.6 with
// Modules/clinic/_bz2module.c.h: the built-in module _bz2 (BZ2Compressor
// and BZ2Decompressor, which Lib/bz2.py uses), over internal/bzip2, a Go
// translation of bzip2 1.0.8. The blocks output buffer of
// Include/internal/pycore_blocks_output_buffer.h is zlibmodule.go's.
//
// orochi: how this differs from CPython, beyond what internal/bzip2's
// header says of the library:
//   - bz_stream is bzip2.Stream, whose In is next_in and avail_in (the
//     input from next_in on, avail_in bytes long) and whose Out is
//     next_out and avail_out (the free space from next_out on); the
//     library advances them by reslicing from the front, and avail_in and
//     avail_out are their lengths. A pointer that the C code keeps into a
//     buffer (next_in between calls, next_out inside the output buffer,
//     input_buffer arithmetic) is a slice whose capacity reaches the end
//     of the buffer, so that the arithmetic of C's pointers is arithmetic
//     of capacities, as in zlibmodule.go. A NULL next_in is a nil In.
//     avail_in and avail_out are 32-bit in C, so C feeds input and output
//     in chunks of at most UINT_MAX bytes; Go's slices are int-sized, so
//     the chunks are formal only: they are the whole remaining input
//     every time (and keep C's loop structure).
//   - The types (_bz2.BZ2Compressor and _bz2.BZ2Decompressor) are static
//     types (registerStaticType), shared by all interpreters, with
//     CPython's names, slots, flags (without Py_TPFLAGS_HEAPTYPE), sizes
//     and docstrings, as zlibmodule.go's are; see its header. Their
//     __flags__ lack Py_TPFLAGS_HEAPTYPE and have the static-builtin
//     bits, and their __dict__ has no __module__ where CPython's heap
//     types have one.
//   - The lock of a compressor or decompressor object is a zlibLock
//     (zlibmodule.go's translation of PyThread_type_lock). ACQUIRE_LOCK
//     and RELEASE_LOCK are like zlibmodule.go's ENTER_ZLIB and
//     LEAVE_ZLIB. Py_BEGIN_ALLOW_THREADS and Py_END_ALLOW_THREADS are
//     PyEval_SaveThread and PyEval_RestoreThread of the thread state of
//     the caller. libbzip2 does not allocate with Python's allocator, so
//     BZ2_Malloc and BZ2_Free have no counterpart.
//   - The bytes objects that C fills in (the blocks of the output buffer,
//     unused_data) are written through bytesData before anything else
//     sees them. The input buffer of a decompressor (PyMem_Malloc and
//     PyMem_Realloc in C) is a []byte, and an allocation past
//     allocTooLarge raises the MemoryError of C's failed allocation.
//   - The big arrays of a stream (tt of a decompressor, arr1, arr2 and
//     ftab of a compressor) go back to a pool in internal/bzip2 when the
//     stream is finished (a compressor's last flush, a decompressor's
//     end of stream or error), instead of when the object dies, so that
//     the next stream does not allocate and clear them again; see
//     internal/bzip2/pool.go.
//   - Left out: the deallocators (BZ2Compressor_dealloc,
//     BZ2Decompressor_dealloc: Go's collector frees the objects, their
//     locks, their input buffers and the library's state, which
//     BZ2_bzCompressEnd and BZ2_bzDecompressEnd free in C), the GC
//     traversal and the module state functions (the types are static,
//     the module has no other state). _bz2 is a built-in module here, so
//     it has no __file__.

package vm

import (
	"math"

	"github.com/i2y/orochi/internal/bzip2"
)

/* Helper functions. */

// catch_bz2_error raises the Python exception of the bzip2 error bzerror
// and reports whether there was one, as C's catch_bz2_error does (0: no
// error, 1: error).
func catch_bz2_error(ts *ThreadState, bzerror int) int {
	switch bzerror {
	case bzip2.BZ_OK, bzip2.BZ_RUN_OK, bzip2.BZ_FLUSH_OK,
		bzip2.BZ_FINISH_OK, bzip2.BZ_STREAM_END:
		return 0

	case bzip2.BZ_CONFIG_ERROR:
		PyErr_SetString(ts, PyExc_SystemError,
			"libbzip2 was not compiled correctly")
		return 1
	case bzip2.BZ_PARAM_ERROR:
		PyErr_SetString(ts, PyExc_ValueError,
			"Internal error - "+
				"invalid parameters passed to libbzip2")
		return 1
	case bzip2.BZ_MEM_ERROR:
		PyErr_NoMemory(ts)
		return 1
	case bzip2.BZ_DATA_ERROR, bzip2.BZ_DATA_ERROR_MAGIC:
		PyErr_SetString(ts, PyExc_OSError, "Invalid data stream")
		return 1
	case bzip2.BZ_IO_ERROR:
		PyErr_SetString(ts, PyExc_OSError, "Unknown I/O error")
		return 1
	case bzip2.BZ_UNEXPECTED_EOF:
		PyErr_SetString(ts, PyExc_EOFError,
			"Compressed file ended before the logical "+
				"end-of-stream was detected")
		return 1
	case bzip2.BZ_SEQUENCE_ERROR:
		PyErr_SetString(ts, PyExc_RuntimeError,
			"Internal error - "+
				"Invalid sequence of commands sent to libbzip2")
		return 1
	default:
		PyErr_Format(ts, PyExc_OSError,
			"Unrecognized error from libbzip2: %d", bzerror)
		return 1
	}
}

/* BZ2Compressor class. */

// BZ2Compressor is a _bz2.BZ2Compressor object.
type BZ2Compressor struct {
	Object
	bzs     bzip2.Stream
	flushed int
	lock    *zlibLock
}

func _BZ2Compressor_CAST(op Value) *BZ2Compressor { return cast[BZ2Compressor](op.O) }

// compress compresses the len_ bytes of data with the compressor c,
// action being BZ_RUN or BZ_FINISH, and returns the output.
func bz2compress(ts *ThreadState, c *BZ2Compressor, data []byte, len_ int, action int) Value {
	var result Value
	var buffer _BlocksOutputBuffer // {.list = NULL}
	var len__ int
	bzs := &c.bzs

	if OutputBuffer_InitAndGrow(ts, &buffer, -1, &bzs.Out) < 0 {
		goto error
	}
	bzs.In = data[:0:len_] // bzs->next_in = data; bzs->avail_in = 0
	len__ = len_

	for {
		var bzerror int

		/* On a 64-bit system, len might not fit in avail_in (an unsigned int).
		   Do compression in chunks of no more than UINT_MAX bytes each. */
		if len(bzs.In) == 0 && len__ > 0 {
			n := min(len__, math.MaxUint32) // (unsigned int)Py_MIN(len, UINT_MAX)
			bzs.In = bzs.In[:n]             // bzs->avail_in = n
			len__ -= n
		}

		/* In regular compression mode, stop when input data is exhausted. */
		if action == bzip2.BZ_RUN && len(bzs.In) == 0 {
			break
		}

		if len(bzs.Out) == 0 {
			if OutputBuffer_Grow(ts, &buffer, &bzs.Out) < 0 {
				goto error
			}
		}

		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		bzerror = bzip2.BZ2_bzCompress(bzs, action)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

		if catch_bz2_error(ts, bzerror) != 0 {
			goto error
		}

		/* In flushing mode, stop when all buffered data has been flushed. */
		if action == bzip2.BZ_FINISH && bzerror == bzip2.BZ_STREAM_END {
			// orochi: the compressor is finished (flush() cannot be
			// called again), so its arrays go back to the library's
			// pool now; C frees them when the object dies.
			bzip2.BZ2_bzCompressEnd(bzs)
			break
		}
	}

	result = OutputBuffer_Finish(ts, &buffer, len(bzs.Out))
	if !result.IsNULL() {
		return result
	}

error:
	OutputBuffer_OnError(&buffer)
	return NULL
}

/*[clinic input]
module _bz2
class _bz2.BZ2Compressor "BZ2Compressor *" "clinic_state()->bz2_compressor_type"
class _bz2.BZ2Decompressor "BZ2Decompressor *" "clinic_state()->bz2_decompressor_type"
[clinic start generated code]*/

/*[clinic input]
_bz2.BZ2Compressor.compress

    data: Py_buffer
    /

Provide data to the compressor object.

Returns a chunk of compressed data if possible, or b'' otherwise.

When you have finished providing data to the compressor, call the
flush() method to finish the compression process.
[clinic start generated code]*/

func _bz2_BZ2Compressor_compress_impl(ts *ThreadState, self *BZ2Compressor, data *Py_buffer) Value {
	result := NULL

	ACQUIRE_LOCK(ts, self.lock)
	if self.flushed != 0 {
		PyErr_SetString(ts, PyExc_ValueError, "Compressor has been flushed")
	} else {
		result = bz2compress(ts, self, data.Buf, data.Len, bzip2.BZ_RUN)
	}
	RELEASE_LOCK(self.lock)
	return result
}

/*[clinic input]
_bz2.BZ2Compressor.flush

Finish the compression process.

Returns the compressed data left in internal buffers.

The compressor object may not be used after this method is called.
[clinic start generated code]*/

func _bz2_BZ2Compressor_flush_impl(ts *ThreadState, self *BZ2Compressor) Value {
	result := NULL

	ACQUIRE_LOCK(ts, self.lock)
	if self.flushed != 0 {
		PyErr_SetString(ts, PyExc_ValueError, "Repeated call to flush()")
	} else {
		self.flushed = 1
		result = bz2compress(ts, self, nil, 0, bzip2.BZ_FINISH)
	}
	RELEASE_LOCK(self.lock)
	return result
}

// ACQUIRE_LOCK and RELEASE_LOCK are _bz2module.c's macros; see the header.
func ACQUIRE_LOCK(ts *ThreadState, lock *zlibLock) {
	if zlibAcquireLock(lock, 0) == 0 {
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		zlibAcquireLock(lock, 1)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	}
}

func RELEASE_LOCK(lock *zlibLock) { zlibReleaseLock(lock) }

/*[clinic input]
@classmethod
_bz2.BZ2Compressor.__new__

    compresslevel: int = 9
        Compression level, as a number between 1 and 9.
    /

Create a compressor object for compressing data incrementally.

For one-shot compression, use the compress() function instead.
[clinic start generated code]*/

func _bz2_BZ2Compressor_impl(ts *ThreadState, type_ *TypeObject, compresslevel int) Value {
	var bzerror int

	if !(1 <= compresslevel && compresslevel <= 9) {
		PyErr_SetString(ts, PyExc_ValueError,
			"compresslevel must be between 1 and 9")
		return NULL
	}

	// orochi: PyType_GenericAlloc is every type's tp_alloc.
	op := PyType_GenericAlloc(ts, type_, 0)
	if op.IsNULL() {
		return NULL
	}
	self := _BZ2Compressor_CAST(op)

	self.lock = zlibAllocateLock()
	if self.lock == nil {
		PyErr_SetString(ts, PyExc_MemoryError, "Unable to allocate lock")
		return NULL
	}

	bzerror = bzip2.BZ2_bzCompressInit(&self.bzs, compresslevel, 0, 0)
	if catch_bz2_error(ts, bzerror) != 0 {
		return NULL
	}

	return op
}

// BZ2Compressor_dealloc and BZ2Compressor_traverse: orochi: left out
// (see the header).

/* BZ2Decompressor class. */

// BZ2Decompressor is a _bz2.BZ2Decompressor object.
type BZ2Decompressor struct {
	Object
	bzs         bzip2.Stream
	bzerror     int
	eof         byte /* Py_T_BOOL expects a char */
	unused_data Value
	needs_input byte
	// input_buffer is C's char *input_buffer: input_buffer_size bytes
	// (orochi: a []byte of that length and capacity, nil for NULL).
	input_buffer      []byte
	input_buffer_size int

	/* bzs->avail_in is only 32 bit, so we store the true length
	   separately. Conversion and looping is encapsulated in
	   decompress_buf() */
	bzs_avail_in_real int
	lock              *zlibLock
}

func _BZ2Decompressor_CAST(op Value) *BZ2Decompressor {
	return cast[BZ2Decompressor](op.O)
}

/*
Decompress data of length d->bzs_avail_in_real in d->bzs.next_in.  The output

	buffer is allocated dynamically and returned.  At most max_length bytes are
	returned, so some of the input may not be consumed. d->bzs.next_in and
	d->bzs_avail_in_real are updated to reflect the consumed input.
*/
func decompress_buf_bz2(ts *ThreadState, d *BZ2Decompressor, max_length int) Value {
	/* data_size is strictly positive, but because we repeatedly have to
	   compare against max_length and PyBytes_GET_SIZE we declare it as
	   signed */
	var result Value
	var buffer _BlocksOutputBuffer // {.list = NULL}
	bzs := &d.bzs

	if OutputBuffer_InitAndGrow(ts, &buffer, max_length, &bzs.Out) < 0 {
		goto error
	}

	for {
		var bzret int
		/* On a 64-bit system, buffer length might not fit in avail_out, so we
		   do decompression in chunks of no more than UINT_MAX bytes
		   each. Note that the expression for `avail` is guaranteed to be
		   positive, so the cast is safe. */
		n := min(d.bzs_avail_in_real, math.MaxUint32) // (unsigned int)Py_MIN(d->bzs_avail_in_real, UINT_MAX)
		bzs.In = bzs.In[:n]                           // bzs->avail_in = n
		d.bzs_avail_in_real -= n

		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		bzret = bzip2.BZ2_bzDecompress(bzs)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

		d.bzs_avail_in_real += len(bzs.In) // bzs->avail_in

		if catch_bz2_error(ts, bzret) != 0 {
			d.bzerror = bzret
			d.needs_input = 0 // _Py_atomic_store_char_relaxed(&d->needs_input, 0)
			// orochi: the decompressor is unusable now (decompress()
			// raises before it calls the library again), so tt goes
			// back to the library's pool (C frees it when the object
			// dies).
			bzip2.BZ2_bzDecompressEnd(bzs)
			goto error
		}
		if bzret == bzip2.BZ_STREAM_END {
			d.eof = 1
			// orochi: as above, for a decompressor at the end of its
			// stream (decompress() raises EOFError from now on).
			bzip2.BZ2_bzDecompressEnd(bzs)
			break
		} else if d.bzs_avail_in_real == 0 {
			break
		} else if len(bzs.Out) == 0 {
			if OutputBuffer_GetDataSize(&buffer, len(bzs.Out)) == max_length {
				break
			}
			if OutputBuffer_Grow(ts, &buffer, &bzs.Out) < 0 {
				goto error
			}
		}
	}

	result = OutputBuffer_Finish(ts, &buffer, len(bzs.Out))
	if !result.IsNULL() {
		return result
	}

error:
	OutputBuffer_OnError(&buffer)
	return NULL
}

// decompress decompresses the len_ bytes of data after the input left
// over by the previous calls, at most max_length bytes of output when
// max_length is not negative. orochi: the pointers into the input are
// slices whose capacity reaches the end of their buffer (see the
// header).
func bz2decompress(ts *ThreadState, d *BZ2Decompressor, data []byte, len_ int, max_length int) Value {
	var input_buffer_in_use bool
	var result Value
	bzs := &d.bzs

	/* Prepend unconsumed input if necessary */
	if bzs.In != nil { // bzs->next_in != NULL
		var avail_now, avail_total int

		/* Number of bytes we can append to input buffer */
		avail_now = cap(bzs.In) - d.bzs_avail_in_real // (d->input_buffer + d->input_buffer_size) - (bzs->next_in + d->bzs_avail_in_real)

		/* Number of bytes we can append if we move existing
		   contents to beginning of buffer (overwriting
		   consumed input) */
		avail_total = d.input_buffer_size - d.bzs_avail_in_real

		if avail_total < len_ {
			offset := d.input_buffer_size - cap(bzs.In) // bzs->next_in - d->input_buffer
			var tmp []byte
			new_size := d.input_buffer_size + len_ - avail_now

			/* Assign to temporary variable first, so we don't
			   lose address of allocated buffer if realloc fails */
			// orochi: PyMem_Realloc(d->input_buffer, new_size) is a
			// new slice with the contents of the old one (see the
			// header).
			if allocTooLarge(new_size) {
				PyErr_SetNone(ts, PyExc_MemoryError)
				return NULL
			}
			tmp = make([]byte, new_size)
			copy(tmp, d.input_buffer)
			d.input_buffer = tmp
			d.input_buffer_size = new_size

			bzs.In = d.input_buffer[offset:offset] // bzs->next_in = d->input_buffer + offset
		} else if avail_now < len_ {
			copy(d.input_buffer, bzs.In[:d.bzs_avail_in_real]) // memmove
			bzs.In = d.input_buffer[:0]                        // bzs->next_in = d->input_buffer
		}
		copy(bzs.In[d.bzs_avail_in_real:d.bzs_avail_in_real+len_], data[:len_]) // memcpy
		d.bzs_avail_in_real += len_
		input_buffer_in_use = true
	} else {
		bzs.In = data[:0:len_] // bzs->next_in = data
		d.bzs_avail_in_real = len_
		input_buffer_in_use = false
	}

	result = decompress_buf_bz2(ts, d, max_length)
	if result.IsNULL() {
		bzs.In = nil // bzs->next_in = NULL
		return NULL
	}

	if d.eof != 0 {
		d.needs_input = 0
		if d.bzs_avail_in_real > 0 {
			unused_data := bytesCopy(bzs.In[:d.bzs_avail_in_real]) // PyBytes_FromStringAndSize(bzs->next_in, d->bzs_avail_in_real)
			if unused_data.IsNULL() {
				goto error
			}
			d.unused_data = unused_data // Py_XSETREF
		}
	} else if d.bzs_avail_in_real == 0 {
		bzs.In = nil // bzs->next_in = NULL
		d.needs_input = 1
	} else {
		d.needs_input = 0

		/* If we did not use the input buffer, we now have
		   to copy the tail from the caller's buffer into the
		   input buffer */
		if !input_buffer_in_use {

			/* Discard buffer if it's too small
			   (resizing it may needlessly copy the current contents) */
			if d.input_buffer != nil &&
				d.input_buffer_size < d.bzs_avail_in_real {
				d.input_buffer = nil // PyMem_Free(d->input_buffer)
			}

			/* Allocate if necessary */
			if d.input_buffer == nil {
				// orochi: PyMem_Malloc(d->bzs_avail_in_real) (see the
				// header).
				if allocTooLarge(d.bzs_avail_in_real) {
					PyErr_SetNone(ts, PyExc_MemoryError)
					goto error
				}
				d.input_buffer = make([]byte, d.bzs_avail_in_real)
				d.input_buffer_size = d.bzs_avail_in_real
			}

			/* Copy tail */
			copy(d.input_buffer, bzs.In[:d.bzs_avail_in_real])
			bzs.In = d.input_buffer[:0] // bzs->next_in = d->input_buffer
		}
	}

	return result

error:
	bzs.In = nil // bzs->next_in = NULL
	return NULL
}

/*[clinic input]
_bz2.BZ2Decompressor.decompress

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

func _bz2_BZ2Decompressor_decompress_impl(ts *ThreadState, self *BZ2Decompressor, data *Py_buffer, max_length int) Value {
	result := NULL

	ACQUIRE_LOCK(ts, self.lock)
	if self.eof != 0 {
		PyErr_SetString(ts, PyExc_EOFError, "End of stream already reached")
	} else if self.bzerror != 0 {
		// Re-entering BZ2_bzDecompress() after an error can write out of bounds.
		PyErr_SetString(ts, PyExc_ValueError,
			"Decompressor is unusable after a previous error")
	} else {
		result = bz2decompress(ts, self, data.Buf, data.Len, max_length)
	}
	RELEASE_LOCK(self.lock)
	return result
}

/*[clinic input]
@classmethod
_bz2.BZ2Decompressor.__new__

Create a decompressor object for decompressing data incrementally.

For one-shot decompression, use the decompress() function instead.
[clinic start generated code]*/

func _bz2_BZ2Decompressor_impl(ts *ThreadState, type_ *TypeObject) Value {
	var bzerror int

	// orochi: PyType_GenericAlloc is every type's tp_alloc.
	op := PyType_GenericAlloc(ts, type_, 0)
	if op.IsNULL() {
		return NULL
	}
	self := _BZ2Decompressor_CAST(op)

	self.lock = zlibAllocateLock()
	if self.lock == nil {
		PyErr_SetString(ts, PyExc_MemoryError, "Unable to allocate lock")
		return NULL
	}

	self.bzerror = 0
	self.needs_input = 1
	self.bzs_avail_in_real = 0
	self.input_buffer = nil
	self.input_buffer_size = 0
	self.unused_data = PyBytes_FromStringAndSizeNULL(ts, 0)
	if self.unused_data.IsNULL() {
		return NULL
	}

	bzerror = bzip2.BZ2_bzDecompressInit(&self.bzs, 0, 0)
	if catch_bz2_error(ts, bzerror) != 0 {
		return NULL
	}

	return op
}

// BZ2Decompressor_dealloc and BZ2Decompressor_traverse: orochi: left
// out (see the header).

/* --- Modules/clinic/_bz2module.c.h ------------------------------------- */

const _bz2_BZ2Compressor_compress__doc__ = "compress($self, data, /)\n" +
	"--\n" +
	"\n" +
	"Provide data to the compressor object.\n" +
	"\n" +
	"Returns a chunk of compressed data if possible, or b'' otherwise.\n" +
	"\n" +
	"When you have finished providing data to the compressor, call the\n" +
	"flush() method to finish the compression process."

func _bz2_BZ2Compressor_compress(ts *ThreadState, self Value, arg Value) Value {
	return_value := NULL
	var data Py_buffer // {NULL, NULL}

	if PyObject_GetBuffer(ts, arg, &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	return_value = _bz2_BZ2Compressor_compress_impl(ts, _BZ2Compressor_CAST(self), &data)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

const _bz2_BZ2Compressor_flush__doc__ = "flush($self, /)\n" +
	"--\n" +
	"\n" +
	"Finish the compression process.\n" +
	"\n" +
	"Returns the compressed data left in internal buffers.\n" +
	"\n" +
	"The compressor object may not be used after this method is called."

func _bz2_BZ2Compressor_flush(ts *ThreadState, self Value) Value {
	return _bz2_BZ2Compressor_flush_impl(ts, _BZ2Compressor_CAST(self))
}

const _bz2_BZ2Compressor__doc__ = "BZ2Compressor(compresslevel=9, /)\n" +
	"--\n" +
	"\n" +
	"Create a compressor object for compressing data incrementally.\n" +
	"\n" +
	"  compresslevel\n" +
	"    Compression level, as a number between 1 and 9.\n" +
	"\n" +
	"For one-shot compression, use the compress() function instead."

func _bz2_BZ2Compressor(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	// orochi: clinic_state()->bz2_compressor_type is the static type
	// (see the header).
	base_tp := &BZ2CompressorType
	compresslevel := 9

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "BZ2Compressor", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "BZ2Compressor", PyTuple_GET_SIZE(args), 0, 1) {
		goto exit
	}
	if PyTuple_GET_SIZE(args) < 1 {
		goto skip_optional
	}
	compresslevel = PyLong_AsInt(ts, PyTuple_GET_ITEM(args, 0))
	if compresslevel == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional:
	return_value = _bz2_BZ2Compressor_impl(ts, type_, compresslevel)

exit:
	return return_value
}

const _bz2_BZ2Decompressor_decompress__doc__ = "decompress($self, /, data, max_length=-1)\n" +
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

// _bz2_BZ2Decompressor_decompress_parser describes the parameters of
// _bz2.BZ2Decompressor.decompress.
var _bz2_BZ2Decompressor_decompress_parser = _PyArg_Parser{
	keywords: []string{"data", "max_length"},
	fname:    "decompress",
}

func _bz2_BZ2Decompressor_decompress(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var data Py_buffer        // {NULL, NULL}
	max_length := -1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_bz2_BZ2Decompressor_decompress_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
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
	return_value = _bz2_BZ2Decompressor_decompress_impl(ts, _BZ2Decompressor_CAST(self), &data, max_length)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}

	return return_value
}

const _bz2_BZ2Decompressor__doc__ = "BZ2Decompressor()\n" +
	"--\n" +
	"\n" +
	"Create a decompressor object for decompressing data incrementally.\n" +
	"\n" +
	"For one-shot decompression, use the decompress() function instead."

func _bz2_BZ2Decompressor(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	base_tp := &BZ2DecompressorType

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoPositional(ts, "BZ2Decompressor", args) {
		goto exit
	}
	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "BZ2Decompressor", kwargs) {
		goto exit
	}
	return_value = _bz2_BZ2Decompressor_impl(ts, type_)

exit:
	return return_value
}

/* --- the types and the module ------------------------------------------ */

var BZ2Compressor_methods = []PyMethodDef{
	{MlName: "compress", MlMeth: methO(_bz2_BZ2Compressor_compress), MlFlags: METH_O, MlDoc: _bz2_BZ2Compressor_compress__doc__},
	{MlName: "flush", MlMeth: methNoargs(_bz2_BZ2Compressor_flush), MlFlags: METH_NOARGS, MlDoc: _bz2_BZ2Compressor_flush__doc__},
}

const BZ2Decompressor_eof__doc__ = "True if the end-of-stream marker has been reached."

const BZ2Decompressor_unused_data__doc__ = "Data found after the end of the compressed stream."

const BZ2Decompressor_needs_input_doc = "True if more input is needed before more decompressed data can be produced."

// BZ2Decompressor_members are the members of _bz2.BZ2Decompressor: eof
// and needs_input (Py_T_BOOL) and unused_data (Py_T_OBJECT_EX, which
// raises AttributeError when it is NULL).
var BZ2Decompressor_members = []PyMemberDef{
	{Name: "eof", Get: func(ts *ThreadState, obj Value) Value {
		return PyBool_FromLong(_BZ2Decompressor_CAST(obj).eof != 0)
	}, Flags: Py_READONLY, ReadOnly: true, Doc: BZ2Decompressor_eof__doc__},
	{Name: "needs_input", Get: func(ts *ThreadState, obj Value) Value {
		return PyBool_FromLong(_BZ2Decompressor_CAST(obj).needs_input != 0)
	}, Flags: Py_READONLY, ReadOnly: true, Doc: BZ2Decompressor_needs_input_doc},
}

// BZ2Decompressor_unused_data_get is BZ2Decompressor_unused_data_get of
// 3.15: empty bytes before the stream ends, the data after it once it does.
func BZ2Decompressor_unused_data_get(ts *ThreadState, obj Value, closure any) Value {
	self := _BZ2Decompressor_CAST(obj)
	if self.eof == 0 {
		return bytes_get_empty() // Py_GetConstant(Py_CONSTANT_EMPTY_BYTES)
	}
	return self.unused_data
}

var BZ2Decompressor_getset = []PyGetSetDef{
	{Name: "unused_data", Get: BZ2Decompressor_unused_data_get,
		Doc: BZ2Decompressor_unused_data__doc__},
}

var BZ2Decompressor_methods = []PyMethodDef{
	{MlName: "decompress", MlMeth: methFastcallKw(_bz2_BZ2Decompressor_decompress), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _bz2_BZ2Decompressor_decompress__doc__},
}

// BZ2CompressorType is _bz2.BZ2Compressor and BZ2DecompressorType is
// _bz2.BZ2Decompressor (orochi: static types, see the header).
var BZ2CompressorType, BZ2DecompressorType TypeObject

func _bz2_exec(ts *ThreadState, module Value) int {
	// orochi: the types are static and registered by init; C makes them
	// here with PyType_FromModuleAndSpec (see the header).
	if PyModule_AddType(ts, module, &BZ2CompressorType) < 0 {
		return -1
	}
	if PyModule_AddType(ts, module, &BZ2DecompressorType) < 0 {
		return -1
	}
	return 0
}

// _bz2module is the definition of the _bz2 module. _bz2_traverse,
// _bz2_clear and _bz2_free: orochi: left out (see the header).
var _bz2moduleDef = PyModuleDef{
	MName:  "_bz2",
	MExec:  _bz2_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// PyInit__bz2 makes the _bz2 module.
func PyInit__bz2(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_bz2moduleDef)
}

func init() {
	// bz2_compressor_type_slots and bz2_compressor_type_spec.
	BZ2CompressorType = TypeObject{
		TpName:      "_bz2.BZ2Compressor",
		TpBasicsize: 104, // sizeof(BZ2Compressor)
		// Py_tp_dealloc and Py_tp_traverse: see the header.
		TpMethods: BZ2Compressor_methods,
		TpNew:     _bz2_BZ2Compressor,
		TpDoc:     _bz2_BZ2Compressor__doc__,
		// Calling PyType_GetModuleState() on a subclass is not safe.
		// bz2_compressor_type_spec does not have Py_TPFLAGS_BASETYPE flag
		// which prevents to create a subclass.
		// So calling PyType_GetModuleState() in this file is always safe.
		TpFlags: Py_TPFLAGS_DEFAULT |
			Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[BZ2Compressor](0),
	}

	// bz2_decompressor_type_slots and bz2_decompressor_type_spec.
	BZ2DecompressorType = TypeObject{
		TpName:      "_bz2.BZ2Decompressor",
		TpBasicsize: 152, // sizeof(BZ2Decompressor)
		// Py_tp_dealloc and Py_tp_traverse: see the header.
		TpMethods: BZ2Decompressor_methods,
		TpMembers: BZ2Decompressor_members,
		TpGetset:  BZ2Decompressor_getset,
		TpNew:     _bz2_BZ2Decompressor,
		TpDoc:     _bz2_BZ2Decompressor__doc__,
		TpFlags: Py_TPFLAGS_DEFAULT |
			Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[BZ2Decompressor](0),
	}

	registerStaticType(&BZ2CompressorType)
	registerStaticType(&BZ2DecompressorType)

	PyImport_AppendInittab("_bz2", PyInit__bz2)
}
