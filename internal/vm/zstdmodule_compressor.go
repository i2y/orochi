// Translates Modules/_zstd/compressor.c of CPython 3.15.3 with
// Modules/_zstd/clinic/compressor.c.h: the type ZstdCompressor of the module
// _zstd (zstdmodule.go).
//
// orochi: ZstdCompressor_dealloc has no counterpart. The context hands its
// tables and buffers back at the end of each frame, and the jobs of the worker
// threads hold what they use, so Go's collector may take a compressor that is
// dropped in the middle of a frame.

package vm

import "github.com/i2y/orochi/internal/zstd"

// zstdCompressor is ZstdCompressor.
type zstdCompressor struct {
	Object

	/* Compression context */
	cctx *zstd.CCtx

	/* ZstdDict object in use */
	dict Value

	/* Last mode, initialized to ZSTD_e_end */
	last_mode int

	/* (nbWorker >= 1) ? 1 : 0 */
	use_multithread bool

	/* Compression level */
	compression_level int

	/* Lock to protect the compression context */
	lock    PyMutex
	callCut // guarded by lock
}

func zstdCompressor_CAST(op Value) *zstdCompressor { return cast[zstdCompressor](op.O) }

func zstd_contentsize_converter(ts *ThreadState, size Value, p *uint64) int {
	// None means the user indicates the size is unknown.
	if Is(size, Py_None) {
		*p = zstd.CONTENTSIZE_UNKNOWN
		return 1
	}
	/* ZSTD_CONTENTSIZE_UNKNOWN is 0ULL - 1
	   ZSTD_CONTENTSIZE_ERROR   is 0ULL - 2
	   Users should only pass values < ZSTD_CONTENTSIZE_ERROR */
	pledged_size := PyLong_AsUnsignedLongLong(ts, size)
	/* Here we check for (unsigned long long)-1 as a sign of an error in
	   PyLong_AsUnsignedLongLong */
	if pledged_size == ^uint64(0) && PyErr_Occurred(ts) != nil {
		*p = zstd.CONTENTSIZE_ERROR
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			PyErr_Format(ts, PyExc_ValueError,
				"size argument should be a positive int less "+
					"than %llu", zstd.CONTENTSIZE_ERROR)
			return 0
		}
		return 0
	}
	if pledged_size >= zstd.CONTENTSIZE_ERROR {
		*p = zstd.CONTENTSIZE_ERROR
		PyErr_Format(ts, PyExc_ValueError,
			"size argument should be a positive int less "+
				"than %llu", zstd.CONTENTSIZE_ERROR)
		return 0
	}
	*p = pledged_size
	return 1
}

func _zstd_set_c_level(ts *ThreadState, self *zstdCompressor, level int) int {
	/* Set integer compression level */
	min_level := zstd.MinCLevel()
	max_level := zstd.MaxCLevel()
	if level < min_level || level > max_level {
		PyErr_Format(ts, PyExc_ValueError,
			"illegal compression level %d; the valid range is [%d, %d]",
			level, min_level, max_level)
		return -1
	}

	/* Save for generating ZSTD_CDICT */
	self.compression_level = level

	/* Set compressionLevel to compression context */
	err := self.cctx.SetParameter(zstd.C_compressionLevel, level)

	/* Check error */
	if err != nil {
		set_zstd_error(ts, zstd_get_state(ts), ERR_SET_C_LEVEL, err)
		return -1
	}
	return 0
}

func _zstd_set_c_parameters(ts *ThreadState, self *zstdCompressor, options Value) int {
	mod_state := zstd_get_state(ts)

	if !PyDict_Check(options) {
		PyErr_Format(ts, PyExc_TypeError,
			"ZstdCompressor() argument 'options' must be dict, not %T",
			options)
		return -1
	}

	pos := 0
	var key, value Value
	for PyDict_Next(options, &pos, &key, &value) {
		/* Check key type */
		if mod_state.DParameter_type != nil && Py_TYPE(key) == mod_state.DParameter_type {
			PyErr_SetString(ts, PyExc_TypeError,
				"compression options dictionary key must not be a "+
					"DecompressionParameter attribute")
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

		if key_v == int(zstd.C_compressionLevel) {
			if _zstd_set_c_level(ts, self, value_v) < 0 {
				return -1
			}
			continue
		}
		if key_v == int(zstd.C_nbWorkers) {
			/* From the zstd library docs:
			   1. When nbWorkers >= 1, triggers asynchronous mode when
			      used with ZSTD_compressStream2().
			   2, Default value is `0`, aka "single-threaded mode" : no
			      worker is spawned, compression is performed inside
			      caller's thread, all invocations are blocking. */
			if value_v != 0 {
				self.use_multithread = true
			}
		}

		/* Set parameter to compression context */
		if err := self.cctx.SetParameter(zstd.CParameter(key_v), value_v); err != nil {
			set_parameter_error(ts, true, key_v, value_v)
			return -1
		}
	}
	return 0
}

// _get_CDict returns the digested dictionary of a compression level. The
// caller holds self.lock.
func _get_CDict(ts *ThreadState, self *zstdDict, compressionLevel int) *zstd.CDict {
	cdict := self.c_dicts[compressionLevel]
	if cdict == nil {
		/* Create ZSTD_CDict instance */
		_save := PyEval_SaveThread(ts)
		cdict = zstd.CreateCDict(self.dict_buffer, compressionLevel)
		PyEval_RestoreThread(_save)

		if cdict == nil {
			PyErr_SetString(ts, asType(zstd_get_state(ts).ZstdError),
				"Failed to create a ZSTD_CDict instance from "+
					"Zstandard dictionary content.")
			return nil
		}
		self.c_dicts[compressionLevel] = cdict
	}
	return cdict
}

func zstd_load_c_impl(ts *ThreadState, self *zstdCompressor, zd *zstdDict, mod_state *zstdModuleState, type_ int) int {
	var err error
	switch type_ {
	case DICT_TYPE_DIGESTED:
		/* Get ZSTD_CDict */
		c_dict := _get_CDict(ts, zd, self.compression_level)
		if c_dict == nil {
			return -1
		}
		/* Reference a prepared dictionary.
		   It overrides some compression context's parameters. */
		err = self.cctx.RefCDict(c_dict)
	case DICT_TYPE_UNDIGESTED:
		/* Load a dictionary.
		   It doesn't override compression context's parameters. */
		err = self.cctx.LoadDictionary(zd.dict_buffer)
	case DICT_TYPE_PREFIX:
		/* Load a prefix */
		err = self.cctx.RefPrefix(zd.dict_buffer)
	}

	/* Check error */
	if err != nil {
		set_zstd_error(ts, mod_state, ERR_LOAD_C_DICT, err)
		return -1
	}
	return 0
}

func _zstd_load_c_dict(ts *ThreadState, self *zstdCompressor, dict Value) int {
	mod_state := zstd_get_state(ts)
	/* When compressing, use undigested dictionary by default. */
	type_ := DICT_TYPE_UNDIGESTED
	zd := _Py_parse_zstd_dict(ts, mod_state, dict, &type_)
	if zd == nil {
		return -1
	}
	PyMutex_Lock(ts, &zd.lock)
	defer PyMutex_Unlock(&zd.lock) // the thread may end in the call (zlibLeaveCall)
	return zstd_load_c_impl(ts, self, zd, mod_state, type_)
}

const zstd_ZstdCompressor_new__doc__ = "ZstdCompressor(level=None, options=None, zstd_dict=None)\n" +
	"--\n" +
	"\n" +
	"Create a compressor object for compressing data incrementally.\n" +
	"\n" +
	"  level\n" +
	"    The compression level to use. Defaults to COMPRESSION_LEVEL_DEFAULT.\n" +
	"  options\n" +
	"    A dict object that contains advanced compression parameters.\n" +
	"  zstd_dict\n" +
	"    A ZstdDict object, a pre-trained Zstandard dictionary.\n" +
	"\n" +
	"Thread-safe at method level.  For one-shot compression, use the\n" +
	"compress() function instead."

func zstd_ZstdCompressor_new_impl(ts *ThreadState, type_ *TypeObject, level, options, zstd_dict Value) Value {
	// orochi: the state that the methods of the object need.
	if zstd_get_state(ts) == nil {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0)
	if op.IsNULL() {
		return NULL
	}
	self := zstdCompressor_CAST(op)

	self.compression_level = zstd.CLEVEL_DEFAULT

	/* Compression context */
	self.cctx = zstd.CreateCCtx()
	wi := interpreterWeakPointer(ts.interp)
	self.cctx.GuardWorkers(func(f func()) { run_guard_of(wi, f) })

	/* Last mode */
	self.last_mode = int(zstd.E_end)

	if !Is(level, Py_None) && !Is(options, Py_None) {
		PyErr_SetString(ts, PyExc_TypeError,
			"Only one of level or options should be used.")
		return NULL
	}

	/* Set compression level */
	if !Is(level, Py_None) {
		if !PyLong_Check(level) {
			PyErr_SetString(ts, PyExc_TypeError,
				"invalid type for level, expected int")
			return NULL
		}
		level_v := PyLong_AsInt(ts, level)
		if level_v == -1 && PyErr_Occurred(ts) != nil {
			if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
				PyErr_Format(ts, PyExc_ValueError,
					"illegal compression level; the valid range is [%d, %d]",
					zstd.MinCLevel(), zstd.MaxCLevel())
			}
			return NULL
		}
		if _zstd_set_c_level(ts, self, level_v) < 0 {
			return NULL
		}
	}

	/* Set options dictionary */
	if !Is(options, Py_None) {
		if _zstd_set_c_parameters(ts, self, options) < 0 {
			return NULL
		}
	}

	/* Load Zstandard dictionary to compression context */
	if !Is(zstd_dict, Py_None) {
		if _zstd_load_c_dict(ts, self, zstd_dict) < 0 {
			return NULL
		}
		self.dict = zstd_dict
	}

	return op
}

var zstd_ZstdCompressor_new__parser = _PyArg_Parser{
	keywords: []string{"level", "options", "zstd_dict"},
	fname:    "ZstdCompressor",
}

func zstd_ZstdCompressor_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var argsbuf [3]Value
	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwargs, nil, &zstd_ZstdCompressor_new__parser,
		0 /*minpos*/, 3 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if fastargs == nil {
		return NULL
	}
	arg := func(i int) Value {
		if i >= len(fastargs) || fastargs[i].IsNULL() {
			return Py_None
		}
		return fastargs[i]
	}
	return zstd_ZstdCompressor_new_impl(ts, type_, arg(0), arg(1), arg(2))
}

func zstd_compress_lock_held(ts *ThreadState, self *zstdCompressor, data []byte, end_directive zstd.EndDirective) Value {
	/* Prepare input & output buffers */
	in := zstd.InBuffer{Src: data}
	var out zstd.OutBuffer
	var buffer _BlocksOutputBuffer

	/* Calculate output buffer's size */
	output_buffer_size := zstd.CompressBound(len(data))

	if zstdOutputBuffer_InitWithSize(ts, &buffer, &out, -1, output_buffer_size) < 0 {
		return NULL
	}

	/* Zstandard stream compress */
	for {
		in_pos, out_pos := in.Pos, out.Pos
		_save := PyEval_SaveThread(ts)
		zstd_ret, err := self.cctx.CompressStream2(&out, &in, end_directive)
		PyEval_RestoreThread(_save)

		/* Check error */
		if err != nil {
			set_zstd_error(ts, zstd_get_state(ts), ERR_COMPRESS, err)
			return NULL
		}

		/* Finished */
		if zstd_ret == 0 {
			break
		}

		/* Output buffer should be exhausted, grow the buffer. */
		if out.Pos == len(out.Dst) {
			if zstdOutputBuffer_Grow(ts, &buffer, &out) < 0 {
				return NULL
			}
		} else if end_directive == zstd.E_continue && in.Pos == in_pos && out.Pos == out_pos {
			// orochi: C loops here without end when the option
			// ZSTD_c_stableInBuffer (key 1006) is set and the first input is
			// small. The check of the signals ends the loop on a signal's
			// exception, a cancellation or the end of the step budget.
			if PyErr_CheckSignals(ts) < 0 {
				return NULL
			}
		}
	}

	/* Return a bytes object */
	return zstdOutputBuffer_Finish(ts, &buffer, &out)
}

func zstd_compress_mt_continue_lock_held(ts *ThreadState, self *zstdCompressor, data []byte) Value {
	/* Prepare input & output buffers */
	in := zstd.InBuffer{Src: data}
	var out zstd.OutBuffer
	var buffer _BlocksOutputBuffer

	if zstdOutputBuffer_InitAndGrow(ts, &buffer, &out, -1) < 0 {
		return NULL
	}

	/* Zstandard stream compress */
	for {
		var err error
		_save := PyEval_SaveThread(ts)
		for {
			_, err = self.cctx.CompressStream2(&out, &in, zstd.E_continue)
			if out.Pos == len(out.Dst) || in.Pos == len(in.Src) || err != nil {
				break
			}
		}
		PyEval_RestoreThread(_save)

		/* Check error */
		if err != nil {
			set_zstd_error(ts, zstd_get_state(ts), ERR_COMPRESS, err)
			return NULL
		}

		/* Like compress_lock_held(), output as much as possible. */
		if out.Pos == len(out.Dst) {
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

// zstd_compress_done sets what compress() and flush() leave after a call that
// returns ret. The caller holds self.lock.
func zstd_compress_done(self *zstdCompressor, ret Value, mode int) {
	if !ret.IsNULL() {
		self.last_mode = mode
	} else {
		self.last_mode = int(zstd.E_end)

		/* Resetting cctx's session never fail */
		self.cctx.Reset(zstd.Reset_session_only)
	}
}

const zstd_ZstdCompressor_compress__doc__ = "compress($self, /, data, mode=ZstdCompressor.CONTINUE)\n" +
	"--\n" +
	"\n" +
	"Provide data to the compressor object.\n" +
	"\n" +
	"  mode\n" +
	"    Can be these 3 values ZstdCompressor.CONTINUE,\n" +
	"    ZstdCompressor.FLUSH_BLOCK, ZstdCompressor.FLUSH_FRAME\n" +
	"\n" +
	"Return a chunk of compressed data if possible, or b'' otherwise.\n" +
	"When you have finished providing data to the compressor, call the\n" +
	"flush() method to finish the compression process."

func zstd_ZstdCompressor_compress_impl(ts *ThreadState, self *zstdCompressor, data *Py_buffer, mode int) Value {
	/* Check mode value */
	if mode != int(zstd.E_continue) &&
		mode != int(zstd.E_flush) &&
		mode != int(zstd.E_end) {
		PyErr_SetString(ts, PyExc_ValueError,
			"mode argument wrong value, it should be one of "+
				"ZstdCompressor.CONTINUE, ZstdCompressor.FLUSH_BLOCK, "+
				"ZstdCompressor.FLUSH_FRAME.")
		return NULL
	}

	/* Thread-safe code */
	PyMutex_Lock(ts, &self.lock)
	defer PyMutex_Unlock(&self.lock) // the thread may end in the call (zlibLeaveCall)
	if !self.check(ts) {
		return NULL
	}
	whole := false
	defer self.end(&whole)

	/* Compress */
	var ret Value
	if self.use_multithread && mode == int(zstd.E_continue) {
		ret = zstd_compress_mt_continue_lock_held(ts, self, data.Buf[:data.Len])
	} else {
		ret = zstd_compress_lock_held(ts, self, data.Buf[:data.Len], zstd.EndDirective(mode))
	}

	zstd_compress_done(self, ret, mode)
	whole = true

	return ret
}

var zstd_ZstdCompressor_compress__parser = _PyArg_Parser{
	keywords: []string{"data", "mode"},
	fname:    "compress",
}

func zstd_ZstdCompressor_compress(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	var argsbuf [2]Value
	noptargs := len(args) - 1
	var data Py_buffer
	mode := int(zstd.E_continue)

	args = _PyArg_UnpackKeywords(ts, args, builtinNargs(args, kwnames), nil, kwnames, &zstd_ZstdCompressor_compress__parser,
		1 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs != 0 {
		mode = PyLong_AsInt(ts, args[1])
		if mode == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
	}
	return_value = zstd_ZstdCompressor_compress_impl(ts, zstdCompressor_CAST(self), &data, mode)

exit:
	/* Cleanup for data */
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	return return_value
}

const zstd_ZstdCompressor_flush__doc__ = "flush($self, /, mode=ZstdCompressor.FLUSH_FRAME)\n" +
	"--\n" +
	"\n" +
	"Finish the compression process.\n" +
	"\n" +
	"  mode\n" +
	"    Can be these 2 values ZstdCompressor.FLUSH_FRAME,\n" +
	"    ZstdCompressor.FLUSH_BLOCK\n" +
	"\n" +
	"Flush any remaining data left in internal buffers.  Since Zstandard\n" +
	"data consists of one or more independent frames, the compressor\n" +
	"object can still be used after this method is called."

func zstd_ZstdCompressor_flush_impl(ts *ThreadState, self *zstdCompressor, mode int) Value {
	/* Check mode value */
	if mode != int(zstd.E_end) && mode != int(zstd.E_flush) {
		PyErr_SetString(ts, PyExc_ValueError,
			"mode argument wrong value, it should be "+
				"ZstdCompressor.FLUSH_FRAME or "+
				"ZstdCompressor.FLUSH_BLOCK.")
		return NULL
	}

	/* Thread-safe code */
	PyMutex_Lock(ts, &self.lock)
	defer PyMutex_Unlock(&self.lock) // the thread may end in the call (zlibLeaveCall)
	if !self.check(ts) {
		return NULL
	}
	whole := false
	defer self.end(&whole)

	ret := zstd_compress_lock_held(ts, self, nil, zstd.EndDirective(mode))

	zstd_compress_done(self, ret, mode)
	whole = true

	return ret
}

var zstd_ZstdCompressor_flush__parser = _PyArg_Parser{
	keywords: []string{"mode"},
	fname:    "flush",
}

func zstd_ZstdCompressor_flush(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var argsbuf [1]Value
	noptargs := len(args)
	mode := int(zstd.E_end)

	args = _PyArg_UnpackKeywords(ts, args, builtinNargs(args, kwnames), nil, kwnames, &zstd_ZstdCompressor_flush__parser,
		0 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		return NULL
	}
	if noptargs != 0 {
		mode = PyLong_AsInt(ts, args[0])
		if mode == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return zstd_ZstdCompressor_flush_impl(ts, zstdCompressor_CAST(self), mode)
}

const zstd_ZstdCompressor_set_pledged_input_size__doc__ = "set_pledged_input_size($self, size, /)\n" +
	"--\n" +
	"\n" +
	"Set the uncompressed content size to be written into the frame header.\n" +
	"\n" +
	"  size\n" +
	"    The size of the uncompressed data to be provided to the compressor.\n" +
	"\n" +
	"This method can be used to ensure the header of the frame about to\n" +
	"be written includes the size of the data, unless the\n" +
	"CompressionParameter.content_size_flag is set to False.\n" +
	"If last_mode != FLUSH_FRAME, then a RuntimeError is raised.\n" +
	"\n" +
	"It is important to ensure that the pledged data size matches the\n" +
	"actual data size.  If they do not match the compressed output data\n" +
	"may be corrupted and the final chunk written may be lost."

func zstd_ZstdCompressor_set_pledged_input_size_impl(ts *ThreadState, self *zstdCompressor, size uint64) Value {
	/* Thread-safe code */
	PyMutex_Lock(ts, &self.lock)
	if !self.check(ts) {
		PyMutex_Unlock(&self.lock)
		return NULL
	}

	/* Check the current mode */
	if self.last_mode != int(zstd.E_end) {
		PyErr_SetString(ts, PyExc_ValueError,
			"set_pledged_input_size() method must be called "+
				"when last_mode == FLUSH_FRAME")
		PyMutex_Unlock(&self.lock)
		return NULL
	}

	/* Set pledged content size */
	err := self.cctx.SetPledgedSrcSize(size)
	PyMutex_Unlock(&self.lock)
	if err != nil {
		set_zstd_error(ts, zstd_get_state(ts), ERR_SET_PLEDGED_INPUT_SIZE, err)
		return NULL
	}

	return Py_None
}

func zstd_ZstdCompressor_set_pledged_input_size(ts *ThreadState, self, arg Value) Value {
	var size uint64
	if zstd_contentsize_converter(ts, arg, &size) == 0 {
		return NULL
	}
	return zstd_ZstdCompressor_set_pledged_input_size_impl(ts, zstdCompressor_CAST(self), size)
}

var zstdCompressor_methods = []PyMethodDef{
	{MlName: "compress", MlMeth: methFastcallKw(zstd_ZstdCompressor_compress), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: zstd_ZstdCompressor_compress__doc__},
	{MlName: "flush", MlMeth: methFastcallKw(zstd_ZstdCompressor_flush), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: zstd_ZstdCompressor_flush__doc__},
	{MlName: "set_pledged_input_size", MlMeth: methO(zstd_ZstdCompressor_set_pledged_input_size), MlFlags: METH_O, MlDoc: zstd_ZstdCompressor_set_pledged_input_size__doc__},
}

const zstdCompressor_last_mode_doc = "The last mode used to this compressor object, its value can be .CONTINUE,\n" +
	".FLUSH_BLOCK, .FLUSH_FRAME. Initialized to .FLUSH_FRAME.\n\n" +
	"It can be used to get the current state of a compressor, such as, data\n" +
	"flushed, or a frame ended."

var zstdCompressor_members = []PyMemberDef{
	{Name: "last_mode", Get: func(ts *ThreadState, obj Value) Value {
		return PyLong_FromLong(int64(zstdCompressor_CAST(obj).last_mode))
	}, Flags: Py_READONLY, ReadOnly: true, Doc: zstdCompressor_last_mode_doc},
}

var zstdCompressorType TypeObject

func init() {
	zstdCompressorType = TypeObject{
		TpName:      "compression.zstd.ZstdCompressor",
		specSlots:   true,
		TpBasicsize: 56, // sizeof(ZstdCompressor)
		TpMethods:   zstdCompressor_methods,
		TpMembers:   zstdCompressor_members,
		TpNew:       zstd_ZstdCompressor_new,
		TpDoc:       zstd_ZstdCompressor_new__doc__,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		layout:      layoutOf[zstdCompressor](0),
	}
}
