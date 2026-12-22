// Translates Modules/_zstd/_zstdmodule.c, _zstdmodule.h and buffer.h of
// CPython 3.15.3 with Modules/_zstd/clinic/_zstdmodule.c.h: the built-in
// module _zstd (train_dict, finalize_dict, get_param_bounds, get_frame_size,
// get_frame_info, set_parameter_types, ZstdError and the constants), over
// internal/zstd, a Go translation of zstd 1.6.0. Its types are in
// zstdmodule_dict.go, zstdmodule_compressor.go and zstdmodule_decompressor.go.
//
// orochi: as in zlibmodule.go, the C module's heap types are static types
// shared by the interpreters, allocation hooks and deallocators disappear
// under Go's collector, and the module state is one per interpreter. The
// constants of ZstdCompressor are put in the dict of the static type once.

package vm

import (
	"runtime"
	"sync"
	"weak"

	"github.com/i2y/orochi/internal/zstd"
)

/* --- Modules/_zstd/_zstdmodule.h --------------------------------------- */

// zstdModuleState is _zstd_state.
type zstdModuleState struct {
	/* Module heap types. */
	ZstdDict_type         *TypeObject
	ZstdCompressor_type   *TypeObject
	ZstdDecompressor_type *TypeObject
	ZstdError             Value

	/* enum types set by set_parameter_types. */
	CParameter_type *TypeObject
	DParameter_type *TypeObject
}

// zstdErrorType is error_type.
type zstdErrorType int

const (
	ERR_DECOMPRESS zstdErrorType = iota
	ERR_COMPRESS
	ERR_SET_PLEDGED_INPUT_SIZE
	ERR_LOAD_D_DICT
	ERR_LOAD_C_DICT
	ERR_GET_C_BOUNDS
	ERR_GET_D_BOUNDS
	ERR_SET_C_LEVEL
	ERR_TRAIN_DICT
	ERR_FINALIZE_DICT
)

// The values of dictionary_type.
const (
	DICT_TYPE_DIGESTED   = 0
	DICT_TYPE_UNDIGESTED = 1
	DICT_TYPE_PREFIX     = 2
)

var zstdStates struct {
	sync.Mutex
	m map[weak.Pointer[Interpreter]]*zstdModuleState
}

// zstd_get_state returns the interpreter's module state. orochi: this is also
// PyType_GetModuleState of the static types (see the header).
func zstd_get_state(ts *ThreadState) *zstdModuleState {
	interp := ts.interp
	key := weak.Make(interp)
	zstdStates.Lock()
	state := zstdStates.m[key]
	zstdStates.Unlock()
	if state != nil {
		return state
	}
	state = &zstdModuleState{
		ZstdDict_type:         &zstdDictType,
		ZstdCompressor_type:   &zstdCompressorType,
		ZstdDecompressor_type: &zstdDecompressorType,
	}
	state.ZstdError = PyErr_NewExceptionWithDoc(ts,
		"compression.zstd.ZstdError",
		cstr("An error occurred in the zstd library."),
		NULL, nil)
	if state.ZstdError.IsNULL() {
		panic("orochi: cannot make compression.zstd.ZstdError: " + formatExceptionForPanic(ts))
	}
	zstdStates.Lock()
	defer zstdStates.Unlock()
	if prev := zstdStates.m[key]; prev != nil {
		return prev
	}
	if zstdStates.m == nil {
		zstdStates.m = make(map[weak.Pointer[Interpreter]]*zstdModuleState)
	}
	zstdStates.m[key] = state
	runtime.AddCleanup(interp, func(key weak.Pointer[Interpreter]) {
		zstdStates.Lock()
		delete(zstdStates.m, key)
		zstdStates.Unlock()
	}, key)
	return state
}

func get_zstd_state(module Value) *zstdModuleState {
	return asModule(module).mdState.(*zstdModuleState)
}

/* --- Modules/_zstd/buffer.h -------------------------------------------- */

// zstdOutputBuffer_InitAndGrow initializes the buffer, and grows the buffer.
// Return 0 on success
// Return -1 on failure
func zstdOutputBuffer_InitAndGrow(ts *ThreadState, buffer *_BlocksOutputBuffer, ob *zstd.OutBuffer, max_length int) int {
	if _BlocksOutputBuffer_InitAndGrow(ts, buffer, max_length, &ob.Dst) < 0 {
		return -1
	}
	ob.Pos = 0
	return 0
}

// zstdOutputBuffer_InitWithSize initializes the buffer, with an initial size.
// init_size: the initial size.
// Return 0 on success
// Return -1 on failure
func zstdOutputBuffer_InitWithSize(ts *ThreadState, buffer *_BlocksOutputBuffer, ob *zstd.OutBuffer, max_length, init_size int) int {
	/* Get block size */
	block_size := init_size
	if 0 <= max_length && max_length < init_size {
		block_size = max_length
	}

	if _BlocksOutputBuffer_InitWithSize(ts, buffer, block_size, &ob.Dst) < 0 {
		return -1
	}
	// Set max_length, InitWithSize doesn't do this
	buffer.max_length = max_length
	ob.Pos = 0
	return 0
}

// zstdOutputBuffer_Grow grows the buffer.
// Return 0 on success
// Return -1 on failure
func zstdOutputBuffer_Grow(ts *ThreadState, buffer *_BlocksOutputBuffer, ob *zstd.OutBuffer) int {
	if _BlocksOutputBuffer_Grow(ts, buffer, &ob.Dst, 0) < 0 {
		return -1
	}
	ob.Pos = 0
	return 0
}

// zstdOutputBuffer_Finish finishes the buffer.
// Return a bytes object on success
// Return NULL on failure
func zstdOutputBuffer_Finish(ts *ThreadState, buffer *_BlocksOutputBuffer, ob *zstd.OutBuffer) Value {
	return _BlocksOutputBuffer_Finish(ts, buffer, len(ob.Dst)-ob.Pos)
}

// zstdOutputBuffer_ReachedMaxLength: Whether the output data has reached max_length.
// The avail_out must be 0, please check it before calling.
func zstdOutputBuffer_ReachedMaxLength(buffer *_BlocksOutputBuffer) bool {
	return buffer.allocated == buffer.max_length
}

/* --- Modules/_zstd/_zstdmodule.c --------------------------------------- */

func _Py_parse_zstd_dict(ts *ThreadState, state *zstdModuleState, dict Value, ptype *int) *zstdDict {
	/* Check ZstdDict */
	if PyObject_TypeCheck(dict, state.ZstdDict_type) {
		return zstdDict_CAST(dict)
	}

	/* Check (ZstdDict, type) */
	if PyTuple_CheckExact(dict) && PyTuple_GET_SIZE(asTuple(dict)) == 2 &&
		PyObject_TypeCheck(PyTuple_GET_ITEM(asTuple(dict), 0), state.ZstdDict_type) &&
		PyLong_Check(PyTuple_GET_ITEM(asTuple(dict), 1)) {
		type_ := PyLong_AsInt(ts, PyTuple_GET_ITEM(asTuple(dict), 1))
		if type_ == -1 && PyErr_Occurred(ts) != nil {
			return nil
		}
		if type_ == DICT_TYPE_DIGESTED ||
			type_ == DICT_TYPE_UNDIGESTED ||
			type_ == DICT_TYPE_PREFIX {
			*ptype = type_
			return zstdDict_CAST(PyTuple_GET_ITEM(asTuple(dict), 0))
		}
	}

	/* Wrong type */
	PyErr_SetString(ts, PyExc_TypeError,
		"zstd_dict argument should be a ZstdDict object.")
	return nil
}

// set_zstd_error formats the error message and sets ZstdError.
func set_zstd_error(ts *ThreadState, state *zstdModuleState, type_ zstdErrorType, zstd_ret error) {
	var msg string
	switch type_ {
	case ERR_DECOMPRESS:
		msg = "Unable to decompress Zstandard data: %s"
	case ERR_COMPRESS:
		msg = "Unable to compress Zstandard data: %s"
	case ERR_SET_PLEDGED_INPUT_SIZE:
		msg = "Unable to set pledged uncompressed content size: %s"

	case ERR_LOAD_D_DICT:
		msg = "Unable to load Zstandard dictionary or prefix for " +
			"decompression: %s"
	case ERR_LOAD_C_DICT:
		msg = "Unable to load Zstandard dictionary or prefix for " +
			"compression: %s"

	case ERR_GET_C_BOUNDS:
		msg = "Unable to get zstd compression parameter bounds: %s"
	case ERR_GET_D_BOUNDS:
		msg = "Unable to get zstd decompression parameter bounds: %s"
	case ERR_SET_C_LEVEL:
		msg = "Unable to set zstd compression level: %s"

	case ERR_TRAIN_DICT:
		msg = "Unable to train the Zstandard dictionary: %s"
	case ERR_FINALIZE_DICT:
		msg = "Unable to finalize the Zstandard dictionary: %s"
	}
	PyErr_Format(ts, asType(state.ZstdError), msg, zstd.GetErrorName(zstd_ret))
}

// zstdParameterInfo is ParameterInfo.
type zstdParameterInfo struct {
	parameter      int
	parameter_name string
}

var zstd_cp_list = []zstdParameterInfo{
	{int(zstd.C_compressionLevel), "compression_level"},
	{int(zstd.C_windowLog), "window_log"},
	{int(zstd.C_hashLog), "hash_log"},
	{int(zstd.C_chainLog), "chain_log"},
	{int(zstd.C_searchLog), "search_log"},
	{int(zstd.C_minMatch), "min_match"},
	{int(zstd.C_targetLength), "target_length"},
	{int(zstd.C_strategy), "strategy"},

	{int(zstd.C_enableLongDistanceMatching), "enable_long_distance_matching"},
	{int(zstd.C_ldmHashLog), "ldm_hash_log"},
	{int(zstd.C_ldmMinMatch), "ldm_min_match"},
	{int(zstd.C_ldmBucketSizeLog), "ldm_bucket_size_log"},
	{int(zstd.C_ldmHashRateLog), "ldm_hash_rate_log"},

	{int(zstd.C_contentSizeFlag), "content_size_flag"},
	{int(zstd.C_checksumFlag), "checksum_flag"},
	{int(zstd.C_dictIDFlag), "dict_id_flag"},

	{int(zstd.C_nbWorkers), "nb_workers"},
	{int(zstd.C_jobSize), "job_size"},
	{int(zstd.C_overlapLog), "overlap_log"},
}

var zstd_dp_list = []zstdParameterInfo{
	{int(zstd.D_windowLogMax), "window_log_max"},
}

func set_parameter_error(ts *ThreadState, is_compress bool, key_v, value_v int) {
	var list []zstdParameterInfo
	var type_ string
	var bounds zstd.Bounds
	var err error

	if is_compress {
		list = zstd_cp_list
		type_ = "compression"
	} else {
		list = zstd_dp_list
		type_ = "decompression"
	}

	/* Find parameter's name */
	name := ""
	for _, info := range list {
		if key_v == info.parameter {
			name = info.parameter_name
			break
		}
	}

	/* Unknown parameter */
	if name == "" {
		name = PyUnicode_AsUTF8(asStr(PyUnicode_FromFormat(ts, "unknown parameter (key %d)", key_v)))
	}

	/* Get parameter bounds */
	if is_compress {
		bounds, err = zstd.CParamGetBounds(zstd.CParameter(key_v))
	} else {
		bounds, err = zstd.DParamGetBounds(zstd.DParameter(key_v))
	}
	if err != nil {
		PyErr_Format(ts, PyExc_ValueError, "invalid %s parameter '%s'",
			type_, name)
		return
	}

	/* Error message */
	PyErr_Format(ts, PyExc_ValueError,
		"%s parameter '%s' received an illegal value %d; "+
			"the valid range is [%d, %d]",
		type_, name, value_v, bounds.LowerBound, bounds.UpperBound)
}

// calculate_samples_stats returns the sizes of the samples, nil on error.
func calculate_samples_stats(ts *ThreadState, samples_bytes, samples_sizes Value) []int {
	chunks_number := PyTuple_GET_SIZE(asTuple(samples_sizes))
	if uint64(chunks_number) > 1<<32-1 {
		PyErr_Format(ts, PyExc_ValueError,
			"The number of samples should be <= %u.", uint32(1<<32-1))
		return nil
	}

	/* Prepare chunk_sizes */
	chunk_sizes := make([]int, chunks_number)

	sizes_sum := PyBytes_GET_SIZE(samples_bytes)
	for i := range chunk_sizes {
		size := PyLong_AsSize_t(ts, PyTuple_GET_ITEM(asTuple(samples_sizes), i))
		if size == ^uint(0) && PyErr_Occurred(ts) != nil {
			if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
				goto sum_error
			}
			return nil
		}
		if uint(sizes_sum) < size {
			goto sum_error
		}
		chunk_sizes[i] = int(size)
		sizes_sum -= int(size)
	}

	if sizes_sum == 0 {
		return chunk_sizes
	}
sum_error:
	PyErr_SetString(ts, PyExc_ValueError,
		"The samples size tuple doesn't match the "+
			"concatenation's size.")
	return nil
}

const zstd_train_dict__doc__ = "train_dict($module, samples_bytes, samples_sizes, dict_size, /)\n" +
	"--\n" +
	"\n" +
	"Train a Zstandard dictionary on sample data.\n" +
	"\n" +
	"  samples_bytes\n" +
	"    Concatenation of samples.\n" +
	"  samples_sizes\n" +
	"    Tuple of samples' sizes.\n" +
	"  dict_size\n" +
	"    The size of the dictionary."

func zstd_train_dict_impl(ts *ThreadState, module, samples_bytes, samples_sizes Value, dict_size int) Value {
	/* Check arguments */
	if dict_size <= 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"dict_size argument should be positive number.")
		return NULL
	}

	/* Check that the samples are valid and get their sizes */
	chunk_sizes := calculate_samples_stats(ts, samples_bytes, samples_sizes)
	if chunk_sizes == nil {
		return NULL
	}

	/* Allocate dict buffer */
	dst_dict_bytes := PyBytes_FromStringAndSizeNULL(ts, dict_size)
	if dst_dict_bytes.IsNULL() {
		return NULL
	}

	/* Train the dictionary */
	dst_dict_buffer := bytesData(dst_dict_bytes)
	samples_buffer := bytesData(samples_bytes)
	_save := PyEval_SaveThread(ts)
	size, err := zstd.TrainFromBuffer(dst_dict_buffer, samples_buffer, chunk_sizes)
	PyEval_RestoreThread(_save)

	/* Check Zstandard dict error */
	if err != nil {
		set_zstd_error(ts, get_zstd_state(module), ERR_TRAIN_DICT, err)
		return NULL
	}

	/* Resize dict_buffer */
	if _PyBytes_Resize(ts, &dst_dict_bytes, size) < 0 {
		return NULL
	}
	return dst_dict_bytes
}

// zstd_parse_ssize_t is Argument Clinic's conversion of a Py_ssize_t argument.
func zstd_parse_ssize_t(ts *ThreadState, arg Value, out *int) bool {
	ival := -1
	iobj := _PyNumber_Index(ts, arg)
	if !iobj.IsNULL() {
		ival = PyLong_AsSsize_t(ts, iobj)
	}
	if ival == -1 && PyErr_Occurred(ts) != nil {
		return false
	}
	*out = ival
	return true
}

func zstd_train_dict(ts *ThreadState, module Value, args []Value) Value {
	var dict_size int
	if !_PyArg_CheckPositional(ts, "train_dict", len(args), 3, 3) {
		return NULL
	}
	if !PyBytes_Check(args[0]) {
		_PyArg_BadArgument(ts, "train_dict", "argument 1", "bytes", args[0])
		return NULL
	}
	if !PyTuple_Check(args[1]) {
		_PyArg_BadArgument(ts, "train_dict", "argument 2", "tuple", args[1])
		return NULL
	}
	if !zstd_parse_ssize_t(ts, args[2], &dict_size) {
		return NULL
	}
	return zstd_train_dict_impl(ts, module, args[0], args[1], dict_size)
}

const zstd_finalize_dict__doc__ = "finalize_dict($module, custom_dict_bytes, samples_bytes, samples_sizes,\n" +
	"              dict_size, compression_level, /)\n" +
	"--\n" +
	"\n" +
	"Finalize a Zstandard dictionary.\n" +
	"\n" +
	"  custom_dict_bytes\n" +
	"    Custom dictionary content.\n" +
	"  samples_bytes\n" +
	"    Concatenation of samples.\n" +
	"  samples_sizes\n" +
	"    Tuple of samples' sizes.\n" +
	"  dict_size\n" +
	"    The size of the dictionary.\n" +
	"  compression_level\n" +
	"    Optimize for a specific Zstandard compression level, 0 means default."

func zstd_finalize_dict_impl(ts *ThreadState, module, custom_dict_bytes, samples_bytes, samples_sizes Value,
	dict_size, compression_level int) Value {
	/* Check arguments */
	if dict_size <= 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"dict_size argument should be positive number.")
		return NULL
	}

	/* Check that the samples are valid and get their sizes */
	chunk_sizes := calculate_samples_stats(ts, samples_bytes, samples_sizes)
	if chunk_sizes == nil {
		return NULL
	}

	/* Allocate dict buffer */
	dst_dict_bytes := PyBytes_FromStringAndSizeNULL(ts, dict_size)
	if dst_dict_bytes.IsNULL() {
		return NULL
	}

	/* Parameters */
	params := zstd.Params{
		/* Optimize for a specific Zstandard compression level, 0 means default. */
		CompressionLevel: compression_level,
		/* Force dictID value, 0 means auto mode (32-bits random value). */
		DictID: 0,
	}

	/* Finalize the dictionary */
	dst_dict_buffer := bytesData(dst_dict_bytes)
	custom_dict_buffer := bytesData(custom_dict_bytes)
	samples_buffer := bytesData(samples_bytes)
	_save := PyEval_SaveThread(ts)
	size, err := zstd.FinalizeDictionary(dst_dict_buffer, custom_dict_buffer,
		samples_buffer, chunk_sizes, params)
	PyEval_RestoreThread(_save)

	/* Check Zstandard dict error */
	if err != nil {
		set_zstd_error(ts, get_zstd_state(module), ERR_FINALIZE_DICT, err)
		return NULL
	}

	/* Resize dict_buffer */
	if _PyBytes_Resize(ts, &dst_dict_bytes, size) < 0 {
		return NULL
	}
	return dst_dict_bytes
}

func zstd_finalize_dict(ts *ThreadState, module Value, args []Value) Value {
	var dict_size, compression_level int
	if !_PyArg_CheckPositional(ts, "finalize_dict", len(args), 5, 5) {
		return NULL
	}
	if !PyBytes_Check(args[0]) {
		_PyArg_BadArgument(ts, "finalize_dict", "argument 1", "bytes", args[0])
		return NULL
	}
	if !PyBytes_Check(args[1]) {
		_PyArg_BadArgument(ts, "finalize_dict", "argument 2", "bytes", args[1])
		return NULL
	}
	if !PyTuple_Check(args[2]) {
		_PyArg_BadArgument(ts, "finalize_dict", "argument 3", "tuple", args[2])
		return NULL
	}
	if !zstd_parse_ssize_t(ts, args[3], &dict_size) {
		return NULL
	}
	compression_level = PyLong_AsInt(ts, args[4])
	if compression_level == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return zstd_finalize_dict_impl(ts, module, args[0], args[1], args[2], dict_size, compression_level)
}

const zstd_get_param_bounds__doc__ = "get_param_bounds($module, /, parameter, is_compress)\n" +
	"--\n" +
	"\n" +
	"Get CompressionParameter/DecompressionParameter bounds.\n" +
	"\n" +
	"  parameter\n" +
	"    The parameter to get bounds.\n" +
	"  is_compress\n" +
	"    True for CompressionParameter, False for DecompressionParameter."

func zstd_get_param_bounds_impl(ts *ThreadState, module Value, parameter int, is_compress bool) Value {
	var bound zstd.Bounds
	var err error
	if is_compress {
		bound, err = zstd.CParamGetBounds(zstd.CParameter(parameter))
		if err != nil {
			set_zstd_error(ts, get_zstd_state(module), ERR_GET_C_BOUNDS, err)
			return NULL
		}
	} else {
		bound, err = zstd.DParamGetBounds(zstd.DParameter(parameter))
		if err != nil {
			set_zstd_error(ts, get_zstd_state(module), ERR_GET_D_BOUNDS, err)
			return NULL
		}
	}

	return PyTuple_Pack(PyLong_FromLong(int64(bound.LowerBound)), PyLong_FromLong(int64(bound.UpperBound)))
}

var zstd_get_param_bounds__parser = _PyArg_Parser{
	keywords: []string{"parameter", "is_compress"},
	fname:    "get_param_bounds",
}

func zstd_get_param_bounds(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var argsbuf [2]Value
	args = _PyArg_UnpackKeywords(ts, args, builtinNargs(args, kwnames), nil, kwnames, &zstd_get_param_bounds__parser,
		2 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		return NULL
	}
	parameter := PyLong_AsInt(ts, args[0])
	if parameter == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	is_compress := PyObject_IsTrue(ts, args[1])
	if is_compress < 0 {
		return NULL
	}
	return zstd_get_param_bounds_impl(ts, module, parameter, is_compress != 0)
}

const zstd_get_frame_size__doc__ = "get_frame_size($module, /, frame_buffer)\n" +
	"--\n" +
	"\n" +
	"Get the size of a Zstandard frame, including the header and optional checksum.\n" +
	"\n" +
	"  frame_buffer\n" +
	"    A bytes-like object, it should start from the beginning of a frame,\n" +
	"    and contains at least one complete frame."

func zstd_get_frame_size_impl(ts *ThreadState, module Value, frame_buffer *Py_buffer) Value {
	frame_size, err := zstd.FindFrameCompressedSize(frame_buffer.Buf[:frame_buffer.Len])
	if err != nil {
		PyErr_Format(ts, asType(get_zstd_state(module).ZstdError),
			"Error when finding the compressed size of a Zstandard frame. "+
				"Ensure the frame_buffer argument starts from the "+
				"beginning of a frame, and its length is not less than this "+
				"complete frame. Zstd error message: %s.",
			zstd.GetErrorName(err))
		return NULL
	}

	return PyLong_FromSize_t(uint(frame_size))
}

var zstd_get_frame_size__parser = _PyArg_Parser{
	keywords: []string{"frame_buffer"},
	fname:    "get_frame_size",
}

func zstd_get_frame_size(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return zstd_frame_buffer_call(ts, module, args, kwnames, &zstd_get_frame_size__parser, zstd_get_frame_size_impl)
}

// zstd_frame_buffer_call is the clinic code of get_frame_size and
// get_frame_info, whose one argument is a buffer.
func zstd_frame_buffer_call(ts *ThreadState, module Value, args []Value, kwnames *TupleObject,
	parser *_PyArg_Parser, impl func(ts *ThreadState, module Value, frame_buffer *Py_buffer) Value) Value {
	var argsbuf [1]Value
	var frame_buffer Py_buffer
	args = _PyArg_UnpackKeywords(ts, args, builtinNargs(args, kwnames), nil, kwnames, parser,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		return NULL
	}
	if PyObject_GetBuffer(ts, args[0], &frame_buffer, PyBUF_SIMPLE) != 0 {
		return NULL
	}
	return_value := impl(ts, module, &frame_buffer)
	/* Cleanup for frame_buffer */
	if !frame_buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &frame_buffer)
	}
	return return_value
}

const zstd_get_frame_info__doc__ = "get_frame_info($module, /, frame_buffer)\n" +
	"--\n" +
	"\n" +
	"Get Zstandard frame information from a frame header.\n" +
	"\n" +
	"  frame_buffer\n" +
	"    A bytes-like object, containing the header of a Zstandard frame."

func zstd_get_frame_info_impl(ts *ThreadState, module Value, frame_buffer *Py_buffer) Value {
	data := frame_buffer.Buf[:frame_buffer.Len]

	/* ZSTD_getFrameContentSize */
	decompressed_size := zstd.GetFrameContentSize(data)

	/* #define ZSTD_CONTENTSIZE_UNKNOWN (0ULL - 1)
	   #define ZSTD_CONTENTSIZE_ERROR   (0ULL - 2) */
	if decompressed_size == zstd.CONTENTSIZE_ERROR {
		PyErr_SetString(ts, asType(get_zstd_state(module).ZstdError),
			"Error when getting information from the header of "+
				"a Zstandard frame. Ensure the frame_buffer argument "+
				"starts from the beginning of a frame, and its length "+
				"is not less than the frame header (6~18 bytes).")
		return NULL
	}

	/* ZSTD_getDictID_fromFrame */
	dict_id := PyLong_FromUnsignedLong(uint64(zstd.GetDictID_fromFrame(data)))

	/* Build tuple */
	if decompressed_size == zstd.CONTENTSIZE_UNKNOWN {
		return PyTuple_Pack(Py_None, dict_id)
	}
	return PyTuple_Pack(PyLong_FromUnsignedLongLong(decompressed_size), dict_id)
}

var zstd_get_frame_info__parser = _PyArg_Parser{
	keywords: []string{"frame_buffer"},
	fname:    "get_frame_info",
}

func zstd_get_frame_info(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return zstd_frame_buffer_call(ts, module, args, kwnames, &zstd_get_frame_info__parser, zstd_get_frame_info_impl)
}

const zstd_set_parameter_types__doc__ = "set_parameter_types($module, /, c_parameter_type, d_parameter_type)\n" +
	"--\n" +
	"\n" +
	"Set CompressionParameter and DecompressionParameter types for validity check.\n" +
	"\n" +
	"  c_parameter_type\n" +
	"    CompressionParameter IntEnum type object\n" +
	"  d_parameter_type\n" +
	"    DecompressionParameter IntEnum type object"

func zstd_set_parameter_types_impl(module, c_parameter_type, d_parameter_type Value) Value {
	mod_state := get_zstd_state(module)
	mod_state.CParameter_type = asType(c_parameter_type)
	mod_state.DParameter_type = asType(d_parameter_type)
	return Py_None
}

var zstd_set_parameter_types__parser = _PyArg_Parser{
	keywords: []string{"c_parameter_type", "d_parameter_type"},
	fname:    "set_parameter_types",
}

func zstd_set_parameter_types(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var argsbuf [2]Value
	args = _PyArg_UnpackKeywords(ts, args, builtinNargs(args, kwnames), nil, kwnames, &zstd_set_parameter_types__parser,
		2 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !PyType_Check(args[0]) {
		_PyArg_BadArgument(ts, "set_parameter_types", "argument 'c_parameter_type'", PyType_Type.TpName, args[0])
		return NULL
	}
	if !PyType_Check(args[1]) {
		_PyArg_BadArgument(ts, "set_parameter_types", "argument 'd_parameter_type'", PyType_Type.TpName, args[1])
		return NULL
	}
	return zstd_set_parameter_types_impl(module, args[0], args[1])
}

var zstdMethods = []PyMethodDef{
	{MlName: "train_dict", MlMeth: methFastcall(zstd_train_dict), MlFlags: METH_FASTCALL, MlDoc: zstd_train_dict__doc__},
	{MlName: "finalize_dict", MlMeth: methFastcall(zstd_finalize_dict), MlFlags: METH_FASTCALL, MlDoc: zstd_finalize_dict__doc__},
	{MlName: "get_param_bounds", MlMeth: methFastcallKw(zstd_get_param_bounds), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: zstd_get_param_bounds__doc__},
	{MlName: "get_frame_size", MlMeth: methFastcallKw(zstd_get_frame_size), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: zstd_get_frame_size__doc__},
	{MlName: "get_frame_info", MlMeth: methFastcallKw(zstd_get_frame_info), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: zstd_get_frame_info__doc__},
	{MlName: "set_parameter_types", MlMeth: methFastcallKw(zstd_set_parameter_types), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: zstd_set_parameter_types__doc__},
}

func zstd_exec(ts *ThreadState, m Value) int {
	mod_state := zstd_get_state(ts)
	PyModule_SetState(m, mod_state)

	/* Reusable objects & variables */
	mod_state.CParameter_type = nil
	mod_state.DParameter_type = nil

	/* Create and add heap types */
	for _, t := range []*TypeObject{
		mod_state.ZstdDict_type,
		mod_state.ZstdCompressor_type,
		mod_state.ZstdDecompressor_type,
		asType(mod_state.ZstdError),
	} {
		if PyModule_AddType(ts, m, t) < 0 {
			return -1
		}
	}

	/* Add constants */
	if PyModule_AddIntConstant(ts, m, "zstd_version_number", int64(zstd.VersionNumber())) < 0 {
		return -1
	}
	if PyModule_AddStringConstant(ts, m, "zstd_version", zstd.VersionString()) < 0 {
		return -1
	}

	for _, c := range []struct {
		name  string
		value int64
	}{
		{"ZSTD_CLEVEL_DEFAULT", int64(zstd.DefaultCLevel())},
		{"ZSTD_DStreamOutSize", int64(zstd.DStreamOutSize())},

		/* Add zstd compression parameters. All should also be in cp_list. */
		{"ZSTD_c_compressionLevel", int64(zstd.C_compressionLevel)},
		{"ZSTD_c_windowLog", int64(zstd.C_windowLog)},
		{"ZSTD_c_hashLog", int64(zstd.C_hashLog)},
		{"ZSTD_c_chainLog", int64(zstd.C_chainLog)},
		{"ZSTD_c_searchLog", int64(zstd.C_searchLog)},
		{"ZSTD_c_minMatch", int64(zstd.C_minMatch)},
		{"ZSTD_c_targetLength", int64(zstd.C_targetLength)},
		{"ZSTD_c_strategy", int64(zstd.C_strategy)},

		{"ZSTD_c_enableLongDistanceMatching", int64(zstd.C_enableLongDistanceMatching)},
		{"ZSTD_c_ldmHashLog", int64(zstd.C_ldmHashLog)},
		{"ZSTD_c_ldmMinMatch", int64(zstd.C_ldmMinMatch)},
		{"ZSTD_c_ldmBucketSizeLog", int64(zstd.C_ldmBucketSizeLog)},
		{"ZSTD_c_ldmHashRateLog", int64(zstd.C_ldmHashRateLog)},

		{"ZSTD_c_contentSizeFlag", int64(zstd.C_contentSizeFlag)},
		{"ZSTD_c_checksumFlag", int64(zstd.C_checksumFlag)},
		{"ZSTD_c_dictIDFlag", int64(zstd.C_dictIDFlag)},

		{"ZSTD_c_nbWorkers", int64(zstd.C_nbWorkers)},
		{"ZSTD_c_jobSize", int64(zstd.C_jobSize)},
		{"ZSTD_c_overlapLog", int64(zstd.C_overlapLog)},

		/* Add zstd decompression parameters. All should also be in dp_list. */
		{"ZSTD_d_windowLogMax", int64(zstd.D_windowLogMax)},

		/* Add ZSTD_strategy enum members */
		{"ZSTD_fast", 1},
		{"ZSTD_dfast", 2},
		{"ZSTD_greedy", 3},
		{"ZSTD_lazy", 4},
		{"ZSTD_lazy2", 5},
		{"ZSTD_btlazy2", 6},
		{"ZSTD_btopt", 7},
		{"ZSTD_btultra", 8},
		{"ZSTD_btultra2", 9},
	} {
		if PyModule_AddIntConstant(ts, m, c.name, c.value) < 0 {
			return -1
		}
	}

	return 0
}

var zstdModuleDef = PyModuleDef{
	MName:    "_zstd",
	MDoc:     "Implementation module for Zstandard compression.",
	MMethods: zstdMethods,
	MExec:    zstd_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

func PyInit__zstd(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &zstdModuleDef)
}

// zstd_init_type_dict adds the ZSTD_EndDirective enum members to
// ZstdCompressor.
func zstd_init_type_dict(ts *ThreadState) int {
	for _, c := range []struct {
		name  string
		value zstd.EndDirective
	}{
		{"CONTINUE", zstd.E_continue},
		{"FLUSH_BLOCK", zstd.E_flush},
		{"FLUSH_FRAME", zstd.E_end},
	} {
		if PyDict_SetItemString(ts, valueOf(zstdCompressorType.TpDict), c.name, PyLong_FromLong(int64(c.value))) < 0 {
			return -1
		}
	}
	PyType_Modified(ts, &zstdCompressorType)
	return 0
}

func init() {
	registerStaticType(&zstdDictType)
	registerStaticType(&zstdCompressorType)
	registerStaticType(&zstdDecompressorType)
	registerStaticTypeInit(zstd_init_type_dict)
	PyImport_AppendInittab("_zstd", PyInit__zstd)
}
