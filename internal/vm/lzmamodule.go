// Translates Modules/_lzmamodule.c of CPython 3.15.3 with
// Modules/clinic/_lzmamodule.c.h: the built-in module _lzma
// (LZMACompressor, LZMADecompressor, is_check_supported,
// _encode_filter_properties, _decode_filter_properties, LZMAError and the
// constants), over internal/lzma, a Go translation of liblzma 5.8.5.
//
// orochi: as in zlibmodule.go, the C module's heap types are static types
// shared by the interpreters, allocation hooks and deallocators disappear
// under Go's collector, and the object lock is a PyMutex. lzma_stream is
// lzma.Stream, whose In and Out are the unconsumed input and free output
// slices. Pointers into the decompressor's input buffer are represented by
// keeping the backing slice and copying only the unconsumed tails that C
// copies. ARM64 and RISC-V exist in the underlying library so that their
// .xz files decode, but they are not module constants, as in CPython.

package vm

import (
	"github.com/i2y/orochi/internal/lzma"
)

const (
	LZMA_FORMAT_AUTO  = 0
	LZMA_FORMAT_XZ    = 1
	LZMA_FORMAT_ALONE = 2
	LZMA_FORMAT_RAW   = 3
)

const lzmaCheckUnknown = lzma.CheckIDMax + 1

// lzmaModuleState is _lzma_state.
type lzmaModuleState struct {
	lzmaCompressorType   *TypeObject
	lzmaDecompressorType *TypeObject
	lzmaError            Value
	emptyTuple           Value
}

var lzmaStates = NewInterpSlot[lzmaModuleState]()

// lzma_get_state returns the interpreter's module state. orochi: this is
// also PyType_GetModuleState of the static types (see the header).
func lzma_get_state(ts *ThreadState) *lzmaModuleState {
	if state := lzmaStates.Get(ts); state != nil {
		return state
	}
	state := &lzmaModuleState{
		lzmaCompressorType:   &lzmaCompressorType,
		lzmaDecompressorType: &lzmaDecompressorType,
		emptyTuple:           emptyTuple.value(),
	}
	dict := PyDict_New()
	if !dict.IsNULL() {
		PyDict_SetItemString(ts, dict, "__doc__", PyUnicode_FromString("Call to liblzma failed."))
	}
	state.lzmaError = PyErr_NewException(ts, "_lzma.LZMAError", NULL, asDict(dict))
	if state.lzmaError.IsNULL() {
		// orochi: C makes the state when the module is imported; here a method
		// of a static type can be the first to need it. The caller fails with
		// the exception that making the class raised, and the next one tries
		// again.
		return nil
	}
	if prev := lzmaStates.Get(ts); prev != nil {
		return prev
	}
	lzmaStates.Set(ts, state)
	return state
}

func get_lzma_state(module Value) *lzmaModuleState {
	return asModule(module).mdState.(*lzmaModuleState)
}

// lzmaCompressor is Compressor.
type lzmaCompressor struct {
	Object
	lzs     lzma.Stream
	flushed int
	lock    *zlibLock
}

func lzmaCompressor_CAST(op Value) *lzmaCompressor { return cast[lzmaCompressor](op.O) }

// lzmaDecompressor is Decompressor. inputBuffer is C's input_buffer, of
// length and capacity inputBufferSize; lzs.In is a suffix view of it
// whenever it is not nil between calls.
type lzmaDecompressor struct {
	Object
	lzs             lzma.Stream
	check           int
	eof             byte
	unusedData      Value
	needsInput      byte
	inputBuffer     []byte
	inputBufferSize int
	lock            *zlibLock
}

func lzmaDecompressor_CAST(op Value) *lzmaDecompressor { return cast[lzmaDecompressor](op.O) }

func catch_lzma_error(ts *ThreadState, state *lzmaModuleState, lzret lzma.Ret) int {
	switch lzret {
	case lzma.OK, lzma.GetCheck, lzma.NoCheck, lzma.StreamEnd:
		return 0
	case lzma.UnsupportedCheck:
		PyErr_SetString(ts, asType(state.lzmaError), "Unsupported integrity check")
	case lzma.MemError:
		PyErr_NoMemory(ts)
	case lzma.MemlimitError:
		PyErr_SetString(ts, asType(state.lzmaError), "Memory usage limit exceeded")
	case lzma.FormatError:
		PyErr_SetString(ts, asType(state.lzmaError), "Input format not supported by decoder")
	case lzma.OptionsError:
		PyErr_SetString(ts, asType(state.lzmaError), "Invalid or unsupported options")
	case lzma.DataError:
		PyErr_SetString(ts, asType(state.lzmaError), "Corrupt input data")
	case lzma.BufError:
		PyErr_SetString(ts, asType(state.lzmaError), "Insufficient buffer space")
	case lzma.ProgError:
		PyErr_SetString(ts, asType(state.lzmaError), "Internal error")
	default:
		PyErr_Format(ts, asType(state.lzmaError), "Unrecognized error from liblzma: %d", int(lzret))
	}
	return 1
}

func lzmaNativeConverter(ts *ThreadState, obj Value, size int, typeName string, ptr *uint64) int {
	buf := make([]byte, size)
	bytes := PyLong_AsNativeBytes(ts, obj, buf,
		Py_ASNATIVEBYTES_NATIVE_ENDIAN|Py_ASNATIVEBYTES_ALLOW_INDEX|
			Py_ASNATIVEBYTES_REJECT_NEGATIVE|Py_ASNATIVEBYTES_UNSIGNED_BUFFER)
	if bytes < 0 {
		return 0
	}
	if bytes > size {
		PyErr_SetString(ts, PyExc_OverflowError, "Python int too large for C "+typeName)
		return 0
	}
	*ptr = nativeUint(buf)
	return 1
}

func lzma_vli_converter(ts *ThreadState, obj Value, ptr *uint64) int {
	return lzmaNativeConverter(ts, obj, 8, "lzma_vli", ptr)
}

func lzma_mode_converter(ts *ThreadState, obj Value, ptr *lzma.Mode) int {
	var v uint64
	if lzmaNativeConverter(ts, obj, 4, "lzma_mode", &v) == 0 {
		return 0
	}
	*ptr = lzma.Mode(v)
	return 1
}

func lzma_mf_converter(ts *ThreadState, obj Value, ptr *lzma.MatchFinder) int {
	var v uint64
	if lzmaNativeConverter(ts, obj, 4, "lzma_match_finder", &v) == 0 {
		return 0
	}
	*ptr = lzma.MatchFinder(v)
	return 1
}

// lzmaUInt32Converter, lzmaModeConverter and lzmaMFConverter are the O&
// converters of PyArg_ParseTupleAndKeywords.
func lzmaUInt32Converter(ts *ThreadState, obj Value, addr any) int {
	return _PyLong_UInt32_Converter(ts, obj, addr.(*uint32))
}

func lzmaModeConverter(ts *ThreadState, obj Value, addr any) int {
	return lzma_mode_converter(ts, obj, addr.(*lzma.Mode))
}

func lzmaMFConverter(ts *ThreadState, obj Value, addr any) int {
	return lzma_mf_converter(ts, obj, addr.(*lzma.MatchFinder))
}

func parse_filter_spec_lzma(ts *ThreadState, state *lzmaModuleState, spec Value) *lzma.OptionsLZMA {
	optnames := []string{"id", "preset", "dict_size", "lc", "lp",
		"pb", "mode", "nice_len", "mf", "depth"}
	var id Value
	var presetObj Value
	preset := uint32(6) // LZMA_PRESET_DEFAULT

	/* First, fill in default values for all the options using a preset.
	   Then, override the defaults with any values given by the caller. */

	if PyMapping_GetOptionalItemString(ts, spec, "preset", &presetObj) < 0 {
		return nil
	}
	if !presetObj.IsNULL() {
		if _PyLong_UInt32_Converter(ts, presetObj, &preset) == 0 {
			return nil
		}
	}

	options := &lzma.OptionsLZMA{}
	if lzma.LZMAPreset(options, preset) {
		PyErr_Format(ts, asType(state.lzmaError), "Invalid compression preset: %u", preset)
		return nil
	}

	// PyArg_ParseTupleAndKeywords takes the spec as a dict (a subclass is
	// read as the dict it is, bypassing its overrides) and fails with a bad
	// internal call for anything else; either failure is the ValueError.
	if !PyDict_Check(spec) || !PyArg_ParseTupleAndKeywords(ts, asTuple(state.emptyTuple), asDict(spec),
		"|OOO&O&O&O&O&O&O&O&", optnames,
		&id, &presetObj,
		lzmaUInt32Converter, &options.DictSize,
		lzmaUInt32Converter, &options.LC,
		lzmaUInt32Converter, &options.LP,
		lzmaUInt32Converter, &options.PB,
		lzmaModeConverter, &options.Mode,
		lzmaUInt32Converter, &options.NiceLen,
		lzmaMFConverter, &options.MF,
		lzmaUInt32Converter, &options.Depth) {
		PyErr_SetString(ts, PyExc_ValueError, "Invalid filter specifier for LZMA filter")
		return nil
	}
	return options
}

func parse_filter_spec_delta(ts *ThreadState, state *lzmaModuleState, spec Value) *lzma.OptionsDelta {
	optnames := []string{"id", "dist"}
	var id Value
	dist := uint32(1)

	if !PyDict_Check(spec) || !PyArg_ParseTupleAndKeywords(ts, asTuple(state.emptyTuple), asDict(spec),
		"|OO&", optnames, &id, lzmaUInt32Converter, &dist) {
		PyErr_SetString(ts, PyExc_ValueError, "Invalid filter specifier for delta filter")
		return nil
	}
	return &lzma.OptionsDelta{Type: lzma.DeltaTypeByte, Dist: dist}
}

func parse_filter_spec_bcj(ts *ThreadState, state *lzmaModuleState, spec Value) *lzma.OptionsSimple {
	optnames := []string{"id", "start_offset"}
	var id Value
	startOffset := uint32(0)

	if !PyDict_Check(spec) || !PyArg_ParseTupleAndKeywords(ts, asTuple(state.emptyTuple), asDict(spec),
		"|OO&", optnames, &id, lzmaUInt32Converter, &startOffset) {
		PyErr_SetString(ts, PyExc_ValueError, "Invalid filter specifier for BCJ filter")
		return nil
	}
	return &lzma.OptionsSimple{StartOffset: startOffset}
}

func lzma_filter_converter(ts *ThreadState, state *lzmaModuleState, spec Value, f *lzma.Filter) int {
	if !PyMapping_Check(spec) {
		PyErr_SetString(ts, PyExc_TypeError, "Filter specifier must be a dict or dict-like object")
		return 0
	}
	var idObj Value
	if PyMapping_GetOptionalItemString(ts, spec, "id", &idObj) < 0 {
		return 0
	}
	if idObj.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError, "Filter specifier must have an \"id\" entry")
		return 0
	}
	var id uint64
	if lzma_vli_converter(ts, idObj, &id) == 0 {
		return 0
	}
	f.ID = id
	switch f.ID {
	case lzma.FilterLZMA1, lzma.FilterLZMA2:
		options := parse_filter_spec_lzma(ts, state, spec)
		if options == nil {
			return 0
		}
		f.Options = options
		return 1
	case lzma.FilterDelta:
		options := parse_filter_spec_delta(ts, state, spec)
		if options == nil {
			return 0
		}
		f.Options = options
		return 1
	case lzma.FilterX86, lzma.FilterPowerPC, lzma.FilterIA64,
		lzma.FilterARM, lzma.FilterARMThumb, lzma.FilterSPARC:
		options := parse_filter_spec_bcj(ts, state, spec)
		if options == nil {
			return 0
		}
		f.Options = options
		return 1
	default:
		PyErr_Format(ts, PyExc_ValueError, "Invalid filter ID: %llu", f.ID)
		return 0
	}
}

func parse_filter_chain_spec(ts *ThreadState, state *lzmaModuleState, filters []lzma.Filter, filterspecs Value) int {
	numFilters := PySequence_Length(ts, filterspecs)
	if numFilters == -1 {
		return -1
	}
	if numFilters > lzma.FiltersMax {
		PyErr_Format(ts, PyExc_ValueError,
			"Too many filters - liblzma supports a maximum of %d", lzma.FiltersMax)
		return -1
	}
	for i := 0; i < numFilters; i++ {
		ok := true
		spec := PySequence_GetItem(ts, filterspecs, i)
		if spec.IsNULL() || lzma_filter_converter(ts, state, spec, &filters[i]) == 0 {
			ok = false
		}
		if !ok {
			filters[i].ID = lzma.VLIUnknown
			return -1
		}
	}
	filters[numFilters].ID = lzma.VLIUnknown
	return 0
}

/* LZMACompressor class. */

func lzmaCompress(ts *ThreadState, c *lzmaCompressor, data []byte, action lzma.Action) Value {
	var buffer _BlocksOutputBuffer
	state := lzma_get_state(ts)
	if state == nil {
		return NULL
	}

	if OutputBuffer_InitAndGrow(ts, &buffer, -1, &c.lzs.Out) < 0 {
		goto error
	}
	c.lzs.In = data

	for {
		_save := PyEval_SaveThread(ts)
		lzret := c.lzs.Code(action)
		PyEval_RestoreThread(_save)

		if lzret == lzma.BufError && len(data) == 0 && len(c.lzs.Out) > 0 {
			lzret = lzma.OK
		}
		if catch_lzma_error(ts, state, lzret) != 0 {
			goto error
		}
		if (action == lzma.Run && len(c.lzs.In) == 0) ||
			(action == lzma.Finish && lzret == lzma.StreamEnd) {
			break
		} else if len(c.lzs.Out) == 0 {
			if OutputBuffer_Grow(ts, &buffer, &c.lzs.Out) < 0 {
				goto error
			}
		}
	}

	{
		result := OutputBuffer_Finish(ts, &buffer, len(c.lzs.Out))
		// orochi: C leaves next_in and next_out dangling here; dropping them
		// keeps the caller's data and the result from being retained.
		c.lzs.In, c.lzs.Out = nil, nil
		if !result.IsNULL() {
			return result
		}
	}

error:
	c.lzs.In, c.lzs.Out = nil, nil
	OutputBuffer_OnError(&buffer)
	return NULL
}

const lzmaCompressor_compress__doc__ = "compress($self, data, /)\n" +
	"--\n" +
	"\n" +
	"Provide data to the compressor object.\n" +
	"\n" +
	"Returns a chunk of compressed data if possible, or b'' otherwise.\n" +
	"\n" +
	"When you have finished providing data to the compressor, call the\n" +
	"flush() method to finish the compression process."

func lzma_LZMACompressor_compress_impl(ts *ThreadState, self *lzmaCompressor, data *Py_buffer) Value {
	result := NULL
	if !ENTER_ZLIB(ts, self.lock) {
		return NULL
	}
	whole := false
	defer zlibLeaveCall(self.lock, &whole)
	if self.flushed != 0 {
		PyErr_SetString(ts, PyExc_ValueError, "Compressor has been flushed")
	} else {
		result = lzmaCompress(ts, self, data.Buf[:data.Len], lzma.Run)
	}
	whole = true
	return result
}

func lzma_LZMACompressor_compress(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var data Py_buffer
	if PyObject_GetBuffer(ts, arg, &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	return_value = lzma_LZMACompressor_compress_impl(ts, lzmaCompressor_CAST(self), &data)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	return return_value
}

const lzmaCompressor_flush__doc__ = "flush($self, /)\n" +
	"--\n" +
	"\n" +
	"Finish the compression process.\n" +
	"\n" +
	"Returns the compressed data left in internal buffers.\n" +
	"\n" +
	"The compressor object may not be used after this method is called."

func lzma_LZMACompressor_flush_impl(ts *ThreadState, self *lzmaCompressor) Value {
	result := NULL
	if !ENTER_ZLIB(ts, self.lock) {
		return NULL
	}
	whole := false
	defer zlibLeaveCall(self.lock, &whole)
	if self.flushed != 0 {
		PyErr_SetString(ts, PyExc_ValueError, "Repeated call to flush()")
	} else {
		self.flushed = 1
		result = lzmaCompress(ts, self, nil, lzma.Finish)
		// The public object cannot accept more input after flush. Release
		// the large match-finder workspace immediately; repeated flush and
		// compress calls still take their error paths above.
		self.lzs.End()
	}
	whole = true
	return result
}

func lzma_LZMACompressor_flush(ts *ThreadState, self Value) Value {
	return lzma_LZMACompressor_flush_impl(ts, lzmaCompressor_CAST(self))
}

func lzmaCompressorInitXZ(ts *ThreadState, state *lzmaModuleState, lzs *lzma.Stream,
	check int, preset uint32, filterspecs Value) int {
	var lzret lzma.Ret
	if Is(filterspecs, Py_None) {
		lzret = lzma.EasyEncoder(lzs, preset, lzma.Check(check))
	} else {
		filters := make([]lzma.Filter, lzma.FiltersMax+1)
		if parse_filter_chain_spec(ts, state, filters, filterspecs) == -1 {
			return -1
		}
		lzret = lzma.StreamEncoder(lzs, filters, lzma.Check(check))
	}
	if catch_lzma_error(ts, state, lzret) != 0 {
		return -1
	}
	return 0
}

func lzmaCompressorInitAlone(ts *ThreadState, state *lzmaModuleState, lzs *lzma.Stream,
	preset uint32, filterspecs Value) int {
	var lzret lzma.Ret
	if Is(filterspecs, Py_None) {
		var options lzma.OptionsLZMA
		if lzma.LZMAPreset(&options, preset) {
			PyErr_Format(ts, asType(state.lzmaError), "Invalid compression preset: %u", preset)
			return -1
		}
		lzret = lzma.AloneEncoder(lzs, &options)
	} else {
		filters := make([]lzma.Filter, lzma.FiltersMax+1)
		if parse_filter_chain_spec(ts, state, filters, filterspecs) == -1 {
			return -1
		}
		if filters[0].ID == lzma.FilterLZMA1 && filters[1].ID == lzma.VLIUnknown {
			lzret = lzma.AloneEncoder(lzs, filters[0].Options.(*lzma.OptionsLZMA))
		} else {
			PyErr_SetString(ts, PyExc_ValueError,
				"Invalid filter chain for FORMAT_ALONE - must be a single LZMA1 filter")
			lzret = lzma.ProgError
		}
	}
	if PyErr_Occurred(ts) != nil || catch_lzma_error(ts, state, lzret) != 0 {
		return -1
	}
	return 0
}

func lzmaCompressorInitRaw(ts *ThreadState, state *lzmaModuleState, lzs *lzma.Stream, filterspecs Value) int {
	if Is(filterspecs, Py_None) {
		PyErr_SetString(ts, PyExc_ValueError, "Must specify filters for FORMAT_RAW")
		return -1
	}
	filters := make([]lzma.Filter, lzma.FiltersMax+1)
	if parse_filter_chain_spec(ts, state, filters, filterspecs) == -1 {
		return -1
	}
	lzret := lzma.RawEncoder(lzs, filters)
	if catch_lzma_error(ts, state, lzret) != 0 {
		return -1
	}
	return 0
}

const lzmaCompressor_doc = "LZMACompressor(format=FORMAT_XZ, check=-1, preset=None, filters=None)\n" +
	"\n" +
	"Create a compressor object for compressing data incrementally.\n" +
	"\n" +
	"format specifies the container format to use for the output. This can\n" +
	"be FORMAT_XZ (default), FORMAT_ALONE, or FORMAT_RAW.\n" +
	"\n" +
	"check specifies the integrity check to use. For FORMAT_XZ, the default\n" +
	"is CHECK_CRC64. FORMAT_ALONE and FORMAT_RAW do not support integrity\n" +
	"checks; for these formats, check must be omitted, or be CHECK_NONE.\n" +
	"\n" +
	"The settings used by the compressor can be specified either as a\n" +
	"preset compression level (with the 'preset' argument), or in detail\n" +
	"as a custom filter chain (with the 'filters' argument). For FORMAT_XZ\n" +
	"and FORMAT_ALONE, the default is to use the PRESET_DEFAULT preset\n" +
	"level. For FORMAT_RAW, the caller must always specify a filter chain;\n" +
	"the raw compressor does not support preset compression levels.\n" +
	"\n" +
	"preset (if provided) should be an integer in the range 0-9, optionally\n" +
	"OR-ed with the constant PRESET_EXTREME.\n" +
	"\n" +
	"filters (if provided) should be a sequence of dicts. Each dict should\n" +
	"have an entry for \"id\" indicating the ID of the filter, plus\n" +
	"additional entries for options to the filter.\n" +
	"\n" +
	"For one-shot compression, use the compress() function instead.\n"

func lzmaCompressorNew(ts *ThreadState, cls *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	argNames := []string{"format", "check", "preset", "filters"}
	format := LZMA_FORMAT_XZ
	check := -1
	preset := uint32(6)
	presetObj := Py_None
	filterspecs := Py_None
	state := lzma_get_state(ts)
	if state == nil {
		return NULL
	}

	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs,
		"|iiOO:LZMACompressor", argNames,
		&format, &check, &presetObj, &filterspecs) {
		return NULL
	}

	if format != LZMA_FORMAT_XZ && check != -1 && check != int(lzma.CheckNone) {
		PyErr_SetString(ts, PyExc_ValueError,
			"Integrity checks are only supported by FORMAT_XZ")
		return NULL
	}
	if !Is(presetObj, Py_None) && !Is(filterspecs, Py_None) {
		PyErr_SetString(ts, PyExc_ValueError,
			"Cannot specify both preset and filter chain")
		return NULL
	}
	if !Is(presetObj, Py_None) && _PyLong_UInt32_Converter(ts, presetObj, &preset) == 0 {
		return NULL
	}

	op := PyType_GenericAlloc(ts, cls, 0)
	if op.IsNULL() {
		return NULL
	}
	self := lzmaCompressor_CAST(op)
	self.lock = zlibAllocateLock()
	self.flushed = 0

	switch format {
	case LZMA_FORMAT_XZ:
		if check == -1 {
			check = int(lzma.CheckCRC64)
		}
		if lzmaCompressorInitXZ(ts, state, &self.lzs, check, preset, filterspecs) != 0 {
			goto error
		}
	case LZMA_FORMAT_ALONE:
		if lzmaCompressorInitAlone(ts, state, &self.lzs, preset, filterspecs) != 0 {
			goto error
		}
	case LZMA_FORMAT_RAW:
		if lzmaCompressorInitRaw(ts, state, &self.lzs, filterspecs) != 0 {
			goto error
		}
	default:
		PyErr_Format(ts, PyExc_ValueError, "Invalid container format: %d", format)
		goto error
	}
	return valueOf(self)

error:
	return NULL
}

var lzmaCompressorMethods = []PyMethodDef{
	{MlName: "compress", MlMeth: methO(lzma_LZMACompressor_compress), MlFlags: METH_O, MlDoc: lzmaCompressor_compress__doc__},
	{MlName: "flush", MlMeth: methNoargs(lzma_LZMACompressor_flush), MlFlags: METH_NOARGS, MlDoc: lzmaCompressor_flush__doc__},
}

/* LZMADecompressor class. */

func lzmaDecompressBuf(ts *ThreadState, d *lzmaDecompressor, maxLength int) Value {
	var buffer _BlocksOutputBuffer
	state := lzma_get_state(ts)
	if state == nil {
		return NULL
	}
	lzs := &d.lzs

	if OutputBuffer_InitAndGrow(ts, &buffer, maxLength, &lzs.Out) < 0 {
		goto error
	}

	for {
		_save := PyEval_SaveThread(ts)
		lzret := lzs.Code(lzma.Run)
		PyEval_RestoreThread(_save)

		if lzret == lzma.BufError && len(lzs.In) == 0 && len(lzs.Out) > 0 {
			lzret = lzma.OK
		}
		if catch_lzma_error(ts, state, lzret) != 0 {
			goto error
		}
		if lzret == lzma.GetCheck || lzret == lzma.NoCheck {
			d.check = int(lzs.GetCheck())
		}
		if lzret == lzma.StreamEnd {
			d.eof = 1
			break
		} else if len(lzs.Out) == 0 {
			if OutputBuffer_GetDataSize(&buffer, len(lzs.Out)) == maxLength {
				break
			}
			if OutputBuffer_Grow(ts, &buffer, &lzs.Out) < 0 {
				goto error
			}
		} else if len(lzs.In) == 0 {
			break
		}
	}

	{
		result := OutputBuffer_Finish(ts, &buffer, len(lzs.Out))
		if !result.IsNULL() {
			return result
		}
	}

error:
	OutputBuffer_OnError(&buffer)
	return NULL
}

// lzmaDecompress decompresses data after the input left over by the
// previous calls. See the header for the slice representation of C's
// input_buffer pointers.
func lzmaDecompress(ts *ThreadState, d *lzmaDecompressor, data []byte, maxLength int) Value {
	inputBufferInUse := false

	/* Prepend unconsumed input if necessary. lzs.In is a suffix view of
	   inputBuffer (C's next_in/avail_in into input_buffer), so its offset in
	   the buffer is the difference of the capacities. The buffer is moved or
	   grown exactly when C moves or reallocates it, and data is appended in
	   place otherwise: calls with b"" (the max_length loop) copy nothing. */
	if d.lzs.In != nil {
		availIn := len(d.lzs.In)
		offset := cap(d.inputBuffer) - cap(d.lzs.In)

		/* Number of bytes we can append to input buffer */
		availNow := d.inputBufferSize - (offset + availIn)

		/* Number of bytes we can append if we move existing
		   contents to beginning of buffer (overwriting
		   consumed input) */
		availTotal := d.inputBufferSize - availIn

		if availTotal < len(data) {
			newSize := d.inputBufferSize + len(data) - availNow
			if allocTooLarge(newSize) {
				PyErr_SetNone(ts, PyExc_MemoryError)
				return NULL
			}
			tmp := make([]byte, newSize)
			copy(tmp[offset:], d.lzs.In)
			d.inputBuffer = tmp
			d.inputBufferSize = newSize
			d.lzs.In = tmp[offset : offset+availIn]
		} else if availNow < len(data) {
			copy(d.inputBuffer, d.lzs.In)
			d.lzs.In = d.inputBuffer[:availIn]
		}
		d.lzs.In = d.lzs.In[:availIn+len(data)]
		copy(d.lzs.In[availIn:], data)
		inputBufferInUse = true
	} else {
		d.lzs.In = data
		inputBufferInUse = false
	}

	result := lzmaDecompressBuf(ts, d, maxLength)
	if result.IsNULL() {
		d.lzs.In = nil
		return NULL
	}
	outputFull := len(d.lzs.Out) == 0
	// orochi: lzs.Out is not used between calls; dropping it keeps the
	// returned bytes from being retained through the decompressor.
	d.lzs.Out = nil

	if d.eof != 0 {
		d.needsInput = 0
		if len(d.lzs.In) > 0 {
			unused := bytesCopy(d.lzs.In)
			if unused.IsNULL() {
				goto error
			}
			d.unusedData = unused
		}
		// No further input can be decoded after EOF. Release the container
		// and filter state now; in particular this lets the large dictionary
		// window be reused instead of waiting for the Go collector. The
		// public eof/check/unused_data state is already complete.
		d.lzs.In = nil
		d.lzs.End()
	} else if len(d.lzs.In) == 0 {
		d.lzs.In = nil
		if outputFull {
			/* (avail_in==0 && avail_out==0)
			   Maybe lzs's internal state still have a few bytes can
			   be output, try to output them next time. */
			d.needsInput = 0
		} else {
			/* Input buffer exhausted, output buffer has space. */
			d.needsInput = 1
		}
	} else {
		d.needsInput = 0

		/* If we did not use the input buffer, we now have
		   to copy the tail from the caller's buffer into the
		   input buffer */
		if !inputBufferInUse {
			availIn := len(d.lzs.In)

			/* Discard buffer if it's too small
			   (resizing it may needlessly copy the current contents) */
			if d.inputBuffer != nil && d.inputBufferSize < availIn {
				d.inputBuffer = nil
			}

			/* Allocate if necessary */
			if d.inputBuffer == nil {
				if allocTooLarge(availIn) {
					PyErr_SetNone(ts, PyExc_MemoryError)
					goto error
				}
				d.inputBuffer = make([]byte, availIn)
				d.inputBufferSize = availIn
			}

			/* Copy tail */
			copy(d.inputBuffer, d.lzs.In)
			d.lzs.In = d.inputBuffer[:availIn]
		}
	}
	return result

error:
	d.lzs.In = nil
	return NULL
}

const lzmaDecompressor_decompress__doc__ = "decompress($self, /, data, max_length=-1)\n" +
	"--\n" +
	"\n" +
	"Decompress *data*, returning uncompressed data as bytes.\n" +
	"\n" +
	"If *max_length* is nonnegative, returns at most *max_length* bytes\n" +
	"of decompressed data. If this limit is reached and further output\n" +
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

var lzmaDecompressorDecompressParser = _PyArg_Parser{
	keywords: []string{"data", "max_length"},
	fname:    "decompress",
}

func lzma_LZMADecompressor_decompress_impl(ts *ThreadState, self *lzmaDecompressor,
	data *Py_buffer, maxLength int) Value {
	result := NULL
	if !ENTER_ZLIB(ts, self.lock) {
		return NULL
	}
	whole := false
	defer zlibLeaveCall(self.lock, &whole)
	if self.eof != 0 {
		PyErr_SetString(ts, PyExc_EOFError, "Already at end of stream")
	} else {
		result = lzmaDecompress(ts, self, data.Buf[:data.Len], maxLength)
	}
	whole = true
	return result
}

func lzma_LZMADecompressor_decompress(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1
	var data Py_buffer
	maxLength := -1

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &lzmaDecompressorDecompressParser,
		1, 2, 0, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &data, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skipOptionalPos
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
		maxLength = ival
	}
skipOptionalPos:
	return_value = lzma_LZMADecompressor_decompress_impl(ts, lzmaDecompressor_CAST(self), &data, maxLength)

exit:
	if !data.Obj.IsNULL() {
		PyBuffer_Release(ts, &data)
	}
	return return_value
}

func lzmaDecompressorInitRaw(ts *ThreadState, state *lzmaModuleState, lzs *lzma.Stream, filterspecs Value) int {
	filters := make([]lzma.Filter, lzma.FiltersMax+1)
	if parse_filter_chain_spec(ts, state, filters, filterspecs) == -1 {
		return -1
	}
	lzret := lzma.RawDecoder(lzs, filters)
	if catch_lzma_error(ts, state, lzret) != 0 {
		return -1
	}
	return 0
}

const lzmaDecompressor_doc = "LZMADecompressor(format=FORMAT_AUTO, memlimit=None, filters=None)\n" +
	"--\n" +
	"\n" +
	"Create a decompressor object for decompressing data incrementally.\n" +
	"\n" +
	"  format\n" +
	"    Specifies the container format of the input stream.  If this is\n" +
	"    FORMAT_AUTO (the default), the decompressor will automatically detect\n" +
	"    whether the input is FORMAT_XZ or FORMAT_ALONE.  Streams created with\n" +
	"    FORMAT_RAW cannot be autodetected.\n" +
	"  memlimit\n" +
	"    Limit the amount of memory used by the decompressor.  This will cause\n" +
	"    decompression to fail if the input cannot be decompressed within the\n" +
	"    given limit.\n" +
	"  filters\n" +
	"    A custom filter chain.  This argument is required for FORMAT_RAW, and\n" +
	"    not accepted with any other format.  When provided, this should be a\n" +
	"    sequence of dicts, each indicating the ID and options for a single\n" +
	"    filter.\n" +
	"\n" +
	"For one-shot decompression, use the decompress() function instead."

var lzmaDecompressor_parser = _PyArg_Parser{
	keywords: []string{"format", "memlimit", "filters"},
	fname:    "LZMADecompressor",
}

func lzmaDecompressorNew(ts *ThreadState, cls *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var argsbuf [3]Value
	format := LZMA_FORMAT_AUTO
	memlimitObj := Py_None
	filterspecs := Py_None
	decoderFlags := uint32(lzma.TellAnyCheck | lzma.TellNoCheck)
	memlimit := uint64(^uint64(0))
	state := lzma_get_state(ts)
	if state == nil {
		return NULL
	}

	fastargs := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwargs, nil, &lzmaDecompressor_parser,
		/*minpos*/ 0 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		return NULL
	}
	arg := func(i int) Value {
		if i < len(fastargs) {
			return fastargs[i]
		}
		return NULL
	}
	if a := arg(0); !a.IsNULL() {
		format = PyLong_AsInt(ts, a)
		if format == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if a := arg(1); !a.IsNULL() {
		memlimitObj = a
	}
	if a := arg(2); !a.IsNULL() {
		filterspecs = a
	}

	if !Is(memlimitObj, Py_None) {
		if format == LZMA_FORMAT_RAW {
			PyErr_SetString(ts, PyExc_ValueError,
				"Cannot specify memory limit with FORMAT_RAW")
			return NULL
		}
		if _PyLong_UInt64_Converter(ts, memlimitObj, &memlimit) == 0 {
			return NULL
		}
	}
	if format == LZMA_FORMAT_RAW && Is(filterspecs, Py_None) {
		PyErr_SetString(ts, PyExc_ValueError, "Must specify filters for FORMAT_RAW")
		return NULL
	} else if format != LZMA_FORMAT_RAW && !Is(filterspecs, Py_None) {
		PyErr_SetString(ts, PyExc_ValueError, "Cannot specify filters except with FORMAT_RAW")
		return NULL
	}

	op := PyType_GenericAlloc(ts, cls, 0)
	if op.IsNULL() {
		return NULL
	}
	self := lzmaDecompressor_CAST(op)
	self.lzs.In = nil
	self.lock = zlibAllocateLock()
	self.check = lzmaCheckUnknown
	self.needsInput = 1
	self.inputBuffer = nil
	self.inputBufferSize = 0
	self.unusedData = PyBytes_FromStringAndSizeNULL(ts, 0)
	if self.unusedData.IsNULL() {
		goto error
	}

	switch format {
	case LZMA_FORMAT_AUTO:
		if catch_lzma_error(ts, state, lzma.AutoDecoder(&self.lzs, memlimit, decoderFlags)) != 0 {
			goto error
		}
	case LZMA_FORMAT_XZ:
		if catch_lzma_error(ts, state, lzma.StreamDecoder(&self.lzs, memlimit, decoderFlags)) != 0 {
			goto error
		}
	case LZMA_FORMAT_ALONE:
		self.check = int(lzma.CheckNone)
		if catch_lzma_error(ts, state, lzma.AloneDecoder(&self.lzs, memlimit)) != 0 {
			goto error
		}
	case LZMA_FORMAT_RAW:
		self.check = int(lzma.CheckNone)
		if lzmaDecompressorInitRaw(ts, state, &self.lzs, filterspecs) == -1 {
			goto error
		}
	default:
		PyErr_Format(ts, PyExc_ValueError, "Invalid container format: %d", format)
		goto error
	}
	return valueOf(self)

error:
	return NULL
}

var lzmaDecompressorMethods = []PyMethodDef{
	{MlName: "decompress", MlMeth: methFastcallKw(lzma_LZMADecompressor_decompress), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: lzmaDecompressor_decompress__doc__},
}

var lzmaDecompressorMembers = []PyMemberDef{
	{Name: "check", Get: func(ts *ThreadState, obj Value) Value {
		return PyLong_FromLong(int64(lzmaDecompressor_CAST(obj).check))
	}, Flags: Py_READONLY, ReadOnly: true, Doc: "ID of the integrity check used by the input stream."},
	{Name: "eof", Get: func(ts *ThreadState, obj Value) Value {
		return PyBool_FromLong(lzmaDecompressor_CAST(obj).eof != 0)
	}, Flags: Py_READONLY, ReadOnly: true, Doc: "True if the end-of-stream marker has been reached."},
	{Name: "needs_input", Get: func(ts *ThreadState, obj Value) Value {
		return PyBool_FromLong(lzmaDecompressor_CAST(obj).needsInput != 0)
	}, Flags: Py_READONLY, ReadOnly: true, Doc: "True if more input is needed before more decompressed data can be produced."},
}

// lzmaDecompressor_unused_data_get is Decompressor_unused_data_get of 3.15:
// empty bytes before the stream ends, the data after it once it does.
func lzmaDecompressor_unused_data_get(ts *ThreadState, obj Value, closure any) Value {
	self := lzmaDecompressor_CAST(obj)
	if self.eof == 0 {
		return bytes_get_empty() // Py_GetConstant(Py_CONSTANT_EMPTY_BYTES)
	}
	return self.unusedData
}

var lzmaDecompressorGetset = []PyGetSetDef{
	{Name: "unused_data", Get: lzmaDecompressor_unused_data_get,
		Doc: "Data found after the end of the compressed stream."},
}

/* Filter specifier construction. */

func lzmaSpecAddField(ts *ThreadState, spec Value, key string, value uint64) int {
	valueObject := PyLong_FromUnsignedLongLong(value)
	if valueObject.IsNULL() {
		return -1
	}
	keyObject := PyUnicode_InternFromString(ts, key)
	return PyDict_SetItem(ts, spec, keyObject.value(), valueObject)
}

func lzmaBuildFilterSpec(ts *ThreadState, f *lzma.Filter) Value {
	spec := PyDict_New()
	if spec.IsNULL() {
		return NULL
	}
	if lzmaSpecAddField(ts, spec, "id", f.ID) == -1 {
		goto error
	}
	switch f.ID {
	case lzma.FilterLZMA1:
		options := f.Options.(*lzma.OptionsLZMA)
		if lzmaSpecAddField(ts, spec, "lc", uint64(options.LC)) == -1 ||
			lzmaSpecAddField(ts, spec, "lp", uint64(options.LP)) == -1 ||
			lzmaSpecAddField(ts, spec, "pb", uint64(options.PB)) == -1 ||
			lzmaSpecAddField(ts, spec, "dict_size", uint64(options.DictSize)) == -1 {
			goto error
		}
	case lzma.FilterLZMA2:
		options := f.Options.(*lzma.OptionsLZMA)
		if lzmaSpecAddField(ts, spec, "dict_size", uint64(options.DictSize)) == -1 {
			goto error
		}
	case lzma.FilterDelta:
		options := f.Options.(*lzma.OptionsDelta)
		if lzmaSpecAddField(ts, spec, "dist", uint64(options.Dist)) == -1 {
			goto error
		}
	case lzma.FilterX86, lzma.FilterPowerPC, lzma.FilterIA64,
		lzma.FilterARM, lzma.FilterARMThumb, lzma.FilterSPARC:
		if options, ok := f.Options.(*lzma.OptionsSimple); ok && options != nil {
			if lzmaSpecAddField(ts, spec, "start_offset", uint64(options.StartOffset)) == -1 {
				goto error
			}
		}
	default:
		PyErr_Format(ts, PyExc_ValueError, "Invalid filter ID: %llu", f.ID)
		goto error
	}
	return spec

error:
	return NULL
}

/* Module-level functions. */

const lzmaIsCheckSupportedDoc = "is_check_supported($module, check_id, /)\n" +
	"--\n" +
	"\n" +
	"Test whether the given integrity check is supported.\n" +
	"\n" +
	"Always returns True for CHECK_NONE and CHECK_CRC32."

func lzma_is_check_supported_impl(checkID int) Value {
	return PyBool_FromLong(lzma.CheckIsSupported(lzma.Check(checkID)))
}

func lzma_is_check_supported(ts *ThreadState, module, arg Value) Value {
	checkID := PyLong_AsInt(ts, arg)
	if checkID == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return lzma_is_check_supported_impl(checkID)
}

const lzmaEncodeFilterPropertiesDoc = "_encode_filter_properties($module, filter, /)\n" +
	"--\n" +
	"\n" +
	"Return a bytes object encoding the options (properties) of the filter specified by *filter* (a dict).\n" +
	"\n" +
	"The result does not include the filter ID itself, only the options."

func lzma_encode_filter_properties_impl(ts *ThreadState, module Value, filter lzma.Filter) Value {
	state := get_lzma_state(module)
	encodedSize, lzret := lzma.PropertiesSize(&filter)
	if catch_lzma_error(ts, state, lzret) != 0 {
		return NULL
	}
	result := PyBytes_FromStringAndSizeNULL(ts, int(encodedSize))
	if result.IsNULL() {
		return NULL
	}
	lzret = lzma.PropertiesEncode(&filter, bytesData(result)[:encodedSize])
	if catch_lzma_error(ts, state, lzret) != 0 {
		return NULL
	}
	return result
}

func lzma_encode_filter_properties(ts *ThreadState, module, arg Value) Value {
	state := get_lzma_state(module)
	filter := lzma.Filter{ID: lzma.VLIUnknown}
	if lzma_filter_converter(ts, state, arg, &filter) == 0 {
		return NULL
	}
	return lzma_encode_filter_properties_impl(ts, module, filter)
}

const lzmaDecodeFilterPropertiesDoc = "_decode_filter_properties($module, filter_id, encoded_props, /)\n" +
	"--\n" +
	"\n" +
	"Return a bytes object encoding the options (properties) of the filter specified by *filter* (a dict).\n" +
	"\n" +
	"The result does not include the filter ID itself, only the options."

func lzma_decode_filter_properties_impl(ts *ThreadState, module Value, filterID uint64, encodedProps *Py_buffer) Value {
	state := get_lzma_state(module)
	options, lzret := lzma.PropertiesDecode(filterID, encodedProps.Buf[:encodedProps.Len])
	if catch_lzma_error(ts, state, lzret) != 0 {
		return NULL
	}
	filter := lzma.Filter{ID: filterID, Options: options}
	return lzmaBuildFilterSpec(ts, &filter)
}

func lzma_decode_filter_properties(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	var filterID uint64
	var encodedProps Py_buffer
	if !_PyArg_CheckPositional(ts, "_decode_filter_properties", len(args), 2, 2) {
		goto exit
	}
	if lzma_vli_converter(ts, args[0], &filterID) == 0 {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[1], &encodedProps, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	return_value = lzma_decode_filter_properties_impl(ts, module, filterID, &encodedProps)

exit:
	if !encodedProps.Obj.IsNULL() {
		PyBuffer_Release(ts, &encodedProps)
	}
	return return_value
}

var lzmaMethods = []PyMethodDef{
	{MlName: "is_check_supported", MlMeth: methO(lzma_is_check_supported), MlFlags: METH_O, MlDoc: lzmaIsCheckSupportedDoc},
	{MlName: "_encode_filter_properties", MlMeth: methO(lzma_encode_filter_properties), MlFlags: METH_O, MlDoc: lzmaEncodeFilterPropertiesDoc},
	{MlName: "_decode_filter_properties", MlMeth: methFastcall(lzma_decode_filter_properties), MlFlags: METH_FASTCALL, MlDoc: lzmaDecodeFilterPropertiesDoc},
}

// lzmaModuleAddIntConstant is module_add_int_constant. The constants go in
// in C's order, which is the order of the module's dict.
func lzmaModuleAddIntConstant(ts *ThreadState, module Value, name string, value int64) int {
	return PyModule_Add(ts, module, name, PyLong_FromLongLong(value))
}

func lzma_exec(ts *ThreadState, module Value) int {
	state := lzma_get_state(ts)
	if state == nil {
		return -1
	}
	PyModule_SetState(module, state)

	for _, c := range []struct {
		name  string
		value int64
	}{
		{"FORMAT_AUTO", LZMA_FORMAT_AUTO},
		{"FORMAT_XZ", LZMA_FORMAT_XZ},
		{"FORMAT_ALONE", LZMA_FORMAT_ALONE},
		{"FORMAT_RAW", LZMA_FORMAT_RAW},
		{"CHECK_NONE", int64(lzma.CheckNone)},
		{"CHECK_CRC32", int64(lzma.CheckCRC32)},
		{"CHECK_CRC64", int64(lzma.CheckCRC64)},
		{"CHECK_SHA256", int64(lzma.CheckSHA256)},
		{"CHECK_ID_MAX", lzma.CheckIDMax},
		{"CHECK_UNKNOWN", lzmaCheckUnknown},
		{"FILTER_LZMA1", int64(lzma.FilterLZMA1)},
		{"FILTER_LZMA2", int64(lzma.FilterLZMA2)},
		{"FILTER_DELTA", int64(lzma.FilterDelta)},
		{"FILTER_X86", int64(lzma.FilterX86)},
		{"FILTER_IA64", int64(lzma.FilterIA64)},
		{"FILTER_ARM", int64(lzma.FilterARM)},
		{"FILTER_ARMTHUMB", int64(lzma.FilterARMThumb)},
		{"FILTER_SPARC", int64(lzma.FilterSPARC)},
		{"FILTER_POWERPC", int64(lzma.FilterPowerPC)},
		{"MF_HC3", int64(lzma.MFHC3)},
		{"MF_HC4", int64(lzma.MFHC4)},
		{"MF_BT2", int64(lzma.MFBT2)},
		{"MF_BT3", int64(lzma.MFBT3)},
		{"MF_BT4", int64(lzma.MFBT4)},
		{"MODE_FAST", int64(lzma.ModeFast)},
		{"MODE_NORMAL", int64(lzma.ModeNormal)},
		{"PRESET_DEFAULT", 6},
		{"PRESET_EXTREME", int64(lzma.PresetExtreme)},
	} {
		if lzmaModuleAddIntConstant(ts, module, c.name, c.value) < 0 {
			return -1
		}
	}

	if PyModule_AddObjectRef(ts, module, "LZMAError", state.lzmaError) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "LZMACompressor", typeValue(state.lzmaCompressorType)) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "LZMADecompressor", typeValue(state.lzmaDecompressorType)) < 0 {
		return -1
	}
	return 0
}

var lzmaModuleDef = PyModuleDef{
	MName:    "_lzma",
	MMethods: lzmaMethods,
	MExec:    lzma_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

func PyInit__lzma(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &lzmaModuleDef)
}

var lzmaCompressorType, lzmaDecompressorType TypeObject

func init() {
	lzmaCompressorType = TypeObject{
		TpName:      "_lzma.LZMACompressor",
		specSlots:   true,
		TpBasicsize: 184, // sizeof(LZMACompressor)
		TpMethods:   lzmaCompressorMethods,
		TpNew:       lzmaCompressorNew,
		TpDoc:       lzmaCompressor_doc,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE,
		layout:      layoutOf[lzmaCompressor](0),
	}
	lzmaDecompressorType = TypeObject{
		TpName:      "_lzma.LZMADecompressor",
		specSlots:   true,
		TpBasicsize: 224,
		TpMethods:   lzmaDecompressorMethods,
		TpMembers:   lzmaDecompressorMembers,
		TpGetset:    lzmaDecompressorGetset,
		TpNew:       lzmaDecompressorNew,
		TpDoc:       lzmaDecompressor_doc,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE,
		layout:      layoutOf[lzmaDecompressor](0),
	}
	registerStaticType(&lzmaCompressorType)
	registerStaticType(&lzmaDecompressorType)
	PyImport_AppendInittab("_lzma", PyInit__lzma)
}
