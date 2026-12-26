// Translates Modules/_zstd/decompressor.c of CPython 3.15.3 with
// Modules/_zstd/clinic/decompressor.c.h: the type ZstdDecompressor of the
// module _zstd (zstdmodule.go).
//
// orochi: the decompression context is freed as soon as the end of the frame
// is reached, since no later call can use it, or by a cleanup
// (runtime.AddCleanup) when Go's collector finds the object unreachable,
// where ZstdDecompressor_dealloc frees it in C.

package vm

import (
	"runtime"

	"github.com/i2y/orochi/internal/zstd"
)

// zstdDecompressor is ZstdDecompressor.
type zstdDecompressor struct {
	Object

	/* Decompression context */
	dctx    *zstd.DCtx
	cleanup runtime.Cleanup

	/* ZstdDict object in use */
	dict Value

	/* Unconsumed input data. The length of input_buffer is C's
	   input_buffer_size. */
	input_buffer     []byte
	in_begin, in_end int

	/* Unused data */
	unused_data Value

	/* 0 if decompressor has (or may has) unconsumed input data, 0 or 1. */
	needs_input bool

	/* For ZstdDecompressor, 0 or 1.
	   1 means the end of the first frame has been reached. */
	eof bool

	/* Lock to protect the decompression context */
	lock    PyMutex
	callCut // guarded by lock
}

func zstdDecompressor_CAST(op Value) *zstdDecompressor { return cast[zstdDecompressor](op.O) }

// _get_DDict returns the digested dictionary. The caller holds self.lock.
func _get_DDict(ts *ThreadState, self *zstdDict) *zstd.DDict {
	if self.d_dict == nil {
		/* Create ZSTD_DDict instance from dictionary content */
		_save := PyEval_SaveThread(ts)
		ret := zstd.CreateDDict(self.dict_buffer)
		PyEval_RestoreThread(_save)
		self.d_dict = ret

		if self.d_dict == nil {
			PyErr_SetString(ts, asType(zstd_get_state(ts).ZstdError),
				"Failed to create a ZSTD_DDict instance from "+
					"Zstandard dictionary content.")
		}
	}

	return self.d_dict
}

func _zstd_set_d_parameters(ts *ThreadState, self *zstdDecompressor, options Value) int {
	mod_state := zstd_get_state(ts)

	if !PyDict_Check(options) {
		PyErr_Format(ts, PyExc_TypeError,
			"ZstdDecompressor() argument 'options' must be dict, not %T",
			options)
		return -1
	}

	pos := 0
	var key, value Value
	for PyDict_Next(options, &pos, &key, &value) {
		/* Check key type */
		if mod_state.CParameter_type != nil && Py_TYPE(key) == mod_state.CParameter_type {
			PyErr_SetString(ts, PyExc_TypeError,
				"decompression options dictionary key must not be a "+
					"CompressionParameter attribute")
			return -1
		}

		key_v := PyLong_AsInt(ts, key)
		if key_v == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}

		value_v := PyLong_AsInt(ts, value)
		if value_v == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}

		/* Set parameter to compression context */
		if err := self.dctx.SetParameter(zstd.DParameter(key_v), value_v); err != nil {
			set_parameter_error(ts, false, key_v, value_v)
			return -1
		}
	}
	return 0
}

func zstd_load_d_impl(ts *ThreadState, self *zstdDecompressor, zd *zstdDict, mod_state *zstdModuleState, type_ int) int {
	var err error
	switch type_ {
	case DICT_TYPE_DIGESTED:
		/* Get ZSTD_DDict */
		d_dict := _get_DDict(ts, zd)
		if d_dict == nil {
			return -1
		}
		/* Reference a prepared dictionary */
		err = self.dctx.RefDDict(d_dict)
	case DICT_TYPE_UNDIGESTED:
		/* Load a dictionary */
		err = self.dctx.LoadDictionary(zd.dict_buffer)
	case DICT_TYPE_PREFIX:
		/* Load a prefix */
		err = self.dctx.RefPrefix(zd.dict_buffer)
	}

	/* Check error */
	if err != nil {
		set_zstd_error(ts, mod_state, ERR_LOAD_D_DICT, err)
		return -1
	}
	return 0
}

// _zstd_load_d_dict loads a dictionary or prefix to the decompression context.
func _zstd_load_d_dict(ts *ThreadState, self *zstdDecompressor, dict Value) int {
	mod_state := zstd_get_state(ts)
	/* When decompressing, use digested dictionary by default. */
	type_ := DICT_TYPE_DIGESTED
	zd := _Py_parse_zstd_dict(ts, mod_state, dict, &type_)
	if zd == nil {
		return -1
	}
	PyMutex_Lock(ts, &zd.lock)
	defer PyMutex_Unlock(&zd.lock) // the thread may end in the call (zlibLeaveCall)
	return zstd_load_d_impl(ts, self, zd, mod_state, type_)
}

/*
Decompress implementation in pseudo code:

	initialize_output_buffer
	while True:
	    decompress_data
	    set_object_flag   # .eof

	    if output_buffer_exhausted:
	        if output_buffer_reached_max_length:
	            finish
	        grow_output_buffer
	    elif input_buffer_exhausted:
	        finish

ZSTD_decompressStream()'s size_t return value:

  - 0 when a frame is completely decoded and fully flushed,
    zstd's internal buffer has no data.

  - An error code, which can be tested using ZSTD_isError().

  - Or any other value > 0, which means there is still some decoding or
    flushing to do to complete current frame.

    Note, decompressing "an empty input" in any case will make it > 0.
*/
func zstd_decompress_lock_held(ts *ThreadState, self *zstdDecompressor, in *zstd.InBuffer, max_length int) Value {
	var out zstd.OutBuffer
	var buffer _BlocksOutputBuffer

	/* Initialize the output buffer */
	if zstdOutputBuffer_InitAndGrow(ts, &buffer, &out, max_length) < 0 {
		return NULL
	}

	for {
		/* Decompress */
		_save := PyEval_SaveThread(ts)
		zstd_ret, err := self.dctx.DecompressStream(&out, in)
		PyEval_RestoreThread(_save)

		/* Check error */
		if err != nil {
			set_zstd_error(ts, zstd_get_state(ts), ERR_DECOMPRESS, err)
			return NULL
		}

		/* Set .eof flag */
		if zstd_ret == 0 {
			/* Stop when a frame is decompressed */
			self.eof = true
			break
		}

		/* Need to check out before in. Maybe zstd's internal buffer still has
		   a few bytes that can be output, grow the buffer and continue. */
		if out.Pos == len(out.Dst) {
			/* Output buffer exhausted */

			/* Output buffer reached max_length */
			if zstdOutputBuffer_ReachedMaxLength(&buffer) {
				break
			}

			/* Grow output buffer */
			if zstdOutputBuffer_Grow(ts, &buffer, &out) < 0 {
				return NULL
			}
		} else if in.Pos == len(in.Src) {
			/* Finished */
			break
		}
	}

	/* Return a bytes object */
	return zstdOutputBuffer_Finish(ts, &buffer, &out)
}

func zstd_decompressor_reset_session_lock_held(self *zstdDecompressor) {
	/* Reset variables */
	self.in_begin = 0
	self.in_end = 0

	self.unused_data = NULL

	/* Reset variables in one operation */
	self.needs_input = true
	self.eof = false

	/* Resetting session is guaranteed to never fail */
	self.dctx.Reset(zstd.Reset_session_only)
}

func zstd_stream_decompress_lock_held(ts *ThreadState, self *zstdDecompressor, data []byte, max_length int) Value {
	var in zstd.InBuffer
	var ret Value
	var use_input_buffer bool

	/* Check .eof flag */
	if self.eof {
		PyErr_SetString(ts, PyExc_EOFError,
			"Already at the end of a Zstandard frame.")
		return NULL
	}

	/* Prepare input buffer w/wo unconsumed data */
	if self.in_begin == self.in_end {
		/* No unconsumed data */
		use_input_buffer = false

		in.Src = data
	} else if len(data) == 0 {
		/* Has unconsumed data, fast path for b'' */
		use_input_buffer = true

		in.Src = self.input_buffer[self.in_begin:self.in_end]
	} else {
		/* Has unconsumed data */
		use_input_buffer = true

		/* Unconsumed data size in input_buffer */
		used_now := self.in_end - self.in_begin

		/* Number of bytes we can append to input buffer */
		avail_now := len(self.input_buffer) - self.in_end

		/* Number of bytes we can append if we move existing contents to
		   beginning of buffer */
		avail_total := len(self.input_buffer) - used_now

		if avail_total < len(data) {
			new_size := used_now + len(data)

			/* Allocate with new size */
			if allocTooLarge(new_size) {
				PyErr_NoMemory(ts)
				goto error
			}
			tmp := make([]byte, new_size)

			/* Copy unconsumed data to the beginning of new buffer */
			copy(tmp, self.input_buffer[self.in_begin:self.in_end])

			/* Switch to new buffer */
			self.input_buffer = tmp

			/* Set begin & end position */
			self.in_begin = 0
			self.in_end = used_now
		} else if avail_now < len(data) {
			/* Move unconsumed data to the beginning. */
			copy(self.input_buffer, self.input_buffer[self.in_begin:self.in_end])

			/* Set begin & end position */
			self.in_begin = 0
			self.in_end = used_now
		}

		/* Copy data to input buffer */
		copy(self.input_buffer[self.in_end:], data)
		self.in_end += len(data)

		in.Src = self.input_buffer[self.in_begin:self.in_end]
	}

	/* Decompress */
	ret = zstd_decompress_lock_held(ts, self, &in, max_length)
	if ret.IsNULL() {
		goto error
	}

	/* Unconsumed input data */
	if in.Pos == len(in.Src) {
		self.needs_input = !(PyBytes_GET_SIZE(ret) == max_length || self.eof)

		if use_input_buffer {
			/* Clear input_buffer */
			self.in_begin = 0
			self.in_end = 0
		}
	} else {
		data_size := len(in.Src) - in.Pos

		self.needs_input = false

		if !use_input_buffer {
			/* Discard buffer if it's too small
			   (resizing it may needlessly copy the current contents) */
			if self.input_buffer != nil && len(self.input_buffer) < data_size {
				self.input_buffer = nil
			}

			/* Allocate if necessary */
			if self.input_buffer == nil {
				if allocTooLarge(data_size) {
					PyErr_NoMemory(ts)
					goto error
				}
				self.input_buffer = make([]byte, data_size)
			}

			/* Copy unconsumed data */
			copy(self.input_buffer, in.Src[in.Pos:])
			self.in_begin = 0
			self.in_end = data_size
		} else {
			/* Use input buffer */
			self.in_begin += in.Pos
		}
	}

	if self.eof {
		// Release the context, with its large window, now (see the header).
		self.cleanup.Stop()
		self.dctx.Free()
		self.dctx = nil
	}
	return ret

error:
	/* Reset decompressor's states/session */
	zstd_decompressor_reset_session_lock_held(self)
	return NULL
}

const zstd_ZstdDecompressor_new__doc__ = "ZstdDecompressor(zstd_dict=None, options=None)\n" +
	"--\n" +
	"\n" +
	"Create a decompressor object for decompressing data incrementally.\n" +
	"\n" +
	"  zstd_dict\n" +
	"    A ZstdDict object, a pre-trained Zstandard dictionary.\n" +
	"  options\n" +
	"    A dict object that contains advanced decompression parameters.\n" +
	"\n" +
	"Thread-safe at method level.  For one-shot decompression, use the\n" +
	"decompress() function instead."

func zstd_ZstdDecompressor_new_impl(ts *ThreadState, type_ *TypeObject, zstd_dict, options Value) Value {
	// orochi: the state that the methods of the object need.
	if zstd_get_state(ts) == nil {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0)
	if op.IsNULL() {
		return NULL
	}
	self := zstdDecompressor_CAST(op)

	self.in_begin = -1
	self.in_end = -1

	/* needs_input flag */
	self.needs_input = true

	/* Decompression context */
	self.dctx = zstd.CreateDCtx()

	/* Load Zstandard dictionary to decompression context */
	if !Is(zstd_dict, Py_None) {
		if _zstd_load_d_dict(ts, self, zstd_dict) < 0 {
			return NULL
		}
		self.dict = zstd_dict
	}

	/* Set options dictionary */
	if !Is(options, Py_None) {
		if _zstd_set_d_parameters(ts, self, options) < 0 {
			return NULL
		}
	}

	self.cleanup = runtime.AddCleanup(self, guarded_cleanup(ts, (*zstd.DCtx).Free), self.dctx)
	return op
}

var zstd_ZstdDecompressor_new__parser = _PyArg_Parser{
	keywords: []string{"zstd_dict", "options"},
	fname:    "ZstdDecompressor",
}

func zstd_ZstdDecompressor_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var argsbuf [2]Value
	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwargs, nil, &zstd_ZstdDecompressor_new__parser,
		0 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if fastargs == nil {
		return NULL
	}
	arg := func(i int) Value {
		if i >= len(fastargs) || fastargs[i].IsNULL() {
			return Py_None
		}
		return fastargs[i]
	}
	return zstd_ZstdDecompressor_new_impl(ts, type_, arg(0), arg(1))
}

const zstd_ZstdDecompressor_unused_data__doc__ = "A bytes object of un-consumed input data.\n" +
	"\n" +
	"When ZstdDecompressor object stops after a frame is\n" +
	"decompressed, unused input data after the frame.  Otherwise this\n" +
	"will be b''."

func zstd_ZstdDecompressor_unused_data_get(ts *ThreadState, op Value, closure any) Value {
	self := zstdDecompressor_CAST(op)
	PyMutex_Lock(ts, &self.lock)
	defer PyMutex_Unlock(&self.lock)

	if !self.eof {
		return bytes_get_empty()
	}
	if self.unused_data.IsNULL() {
		if self.input_buffer == nil {
			self.unused_data = bytes_get_empty()
		} else {
			self.unused_data = bytesCopy(self.input_buffer[self.in_begin:self.in_end])
		}
	}
	return self.unused_data
}

const zstd_ZstdDecompressor_decompress__doc__ = "decompress($self, /, data, max_length=-1)\n" +
	"--\n" +
	"\n" +
	"Decompress *data*, returning uncompressed bytes if possible, or b'' otherwise.\n" +
	"\n" +
	"  data\n" +
	"    A bytes-like object, Zstandard data to be decompressed.\n" +
	"  max_length\n" +
	"    Maximum size of returned data. When it is negative, the size of\n" +
	"    output buffer is unlimited. When it is nonnegative, returns at\n" +
	"    most max_length bytes of decompressed data.\n" +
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
	"Attempting to decompress data after the end of a frame is reached\n" +
	"raises an EOFError.  Any data found after the end of the frame is\n" +
	"ignored and saved in the self.unused_data attribute."

func zstd_ZstdDecompressor_decompress_impl(ts *ThreadState, self *zstdDecompressor, data *Py_buffer, max_length int) Value {
	/* Thread-safe code */
	PyMutex_Lock(ts, &self.lock)
	defer PyMutex_Unlock(&self.lock) // the thread may end in the call (zlibLeaveCall)
	if !self.check(ts) {
		return NULL
	}
	whole := false
	defer self.end(&whole)
	ret := zstd_stream_decompress_lock_held(ts, self, data.Buf[:data.Len], max_length)
	whole = true
	return ret
}

var zstd_ZstdDecompressor_decompress__parser = _PyArg_Parser{
	keywords: []string{"data", "max_length"},
	fname:    "decompress",
}

func zstd_ZstdDecompressor_decompress(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	var argsbuf [2]Value
	noptargs := len(args) - 1
	var data Py_buffer
	max_length := -1

	args = _PyArg_UnpackKeywords(ts, args, builtinNargs(args, kwnames), nil, kwnames, &zstd_ZstdDecompressor_decompress__parser,
		1 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs != 0 && !zstd_parse_ssize_t(ts, args[1], &max_length) {
		goto exit
	}
	return_value = zstd_ZstdDecompressor_decompress_impl(ts, zstdDecompressor_CAST(self), &data, max_length)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	return return_value
}

var zstdDecompressor_methods = []PyMethodDef{
	{MlName: "decompress", MlMeth: methFastcallKw(zstd_ZstdDecompressor_decompress), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: zstd_ZstdDecompressor_decompress__doc__},
}

const zstdDecompressor_eof_doc = "True means the end of the first frame has been reached. If decompress data\n" +
	"after that, an EOFError exception will be raised."

const zstdDecompressor_needs_input_doc = "If the max_length output limit in .decompress() method has been reached,\n" +
	"and the decompressor has (or may has) unconsumed input data, it will be set\n" +
	"to False. In this case, passing b'' to the .decompress() method may output\n" +
	"further data."

var zstdDecompressor_members = []PyMemberDef{
	{Name: "eof", Get: func(ts *ThreadState, obj Value) Value {
		return PyBool_FromLong(zstdDecompressor_CAST(obj).eof)
	}, Flags: Py_READONLY, ReadOnly: true, Doc: zstdDecompressor_eof_doc},
	{Name: "needs_input", Get: func(ts *ThreadState, obj Value) Value {
		return PyBool_FromLong(zstdDecompressor_CAST(obj).needs_input)
	}, Flags: Py_READONLY, ReadOnly: true, Doc: zstdDecompressor_needs_input_doc},
}

var zstdDecompressor_getset = []PyGetSetDef{
	{Name: "unused_data", Get: zstd_ZstdDecompressor_unused_data_get, Doc: zstd_ZstdDecompressor_unused_data__doc__},
}

var zstdDecompressorType TypeObject

func init() {
	zstdDecompressorType = TypeObject{
		TpName:      "compression.zstd.ZstdDecompressor",
		specSlots:   true,
		TpBasicsize: 80, // sizeof(ZstdDecompressor)
		TpMethods:   zstdDecompressor_methods,
		TpMembers:   zstdDecompressor_members,
		TpGetset:    zstdDecompressor_getset,
		TpNew:       zstd_ZstdDecompressor_new,
		TpDoc:       zstd_ZstdDecompressor_new__doc__,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		layout:      layoutOf[zstdDecompressor](0),
	}
}
