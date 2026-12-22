//go:build testcapi

// Translates Modules/_testcapi/codec.c of CPython 3.15.3.

package vm

// === Codecs registration and un-registration ================================

func testcapi_codec_register(ts *ThreadState, module, search_function Value) Value {
	if PyCodec_Register(ts, search_function) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_codec_unregister(ts *ThreadState, module, search_function Value) Value {
	if PyCodec_Unregister(ts, search_function) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_codec_known_encoding(ts *ThreadState, module Value, args *TupleObject) Value {
	var encoding cstring // NULL case will be tested
	if !PyArg_ParseTuple(ts, args, "z", &encoding) {
		return NULL
	}
	return PyBool_FromLong(PyCodec_KnownEncoding(ts, encoding) != 0)
}

// === Codecs encoding and decoding interfaces ================================

func testcapi_codec_encode(ts *ThreadState, module Value, args *TupleObject) Value {
	var input Value
	var encoding cstring // NULL case will be tested
	var errors cstring   // can be NULL
	if !PyArg_ParseTuple(ts, args, "O|zz", &input, &encoding, &errors) {
		return NULL
	}
	return PyCodec_Encode(ts, input, encoding, errors)
}

func testcapi_codec_decode(ts *ThreadState, module Value, args *TupleObject) Value {
	var input Value
	var encoding cstring // NULL case will be tested
	var errors cstring   // can be NULL
	if !PyArg_ParseTuple(ts, args, "O|zz", &input, &encoding, &errors) {
		return NULL
	}
	return PyCodec_Decode(ts, input, encoding, errors)
}

func testcapi_codec_encoder(ts *ThreadState, module Value, args *TupleObject) Value {
	var encoding cstring // NULL case will be tested
	if !PyArg_ParseTuple(ts, args, "z", &encoding) {
		return NULL
	}
	return PyCodec_Encoder(ts, encoding)
}

func testcapi_codec_decoder(ts *ThreadState, module Value, args *TupleObject) Value {
	var encoding cstring // NULL case will be tested
	if !PyArg_ParseTuple(ts, args, "z", &encoding) {
		return NULL
	}
	return PyCodec_Decoder(ts, encoding)
}

func testcapi_codec_incremental_encoder(ts *ThreadState, module Value, args *TupleObject) Value {
	var encoding cstring // NULL case will be tested
	var errors cstring   // can be NULL
	if !PyArg_ParseTuple(ts, args, "zz", &encoding, &errors) {
		return NULL
	}
	return PyCodec_IncrementalEncoder(ts, encoding, errors)
}

func testcapi_codec_incremental_decoder(ts *ThreadState, module Value, args *TupleObject) Value {
	var encoding cstring // NULL case will be tested
	var errors cstring   // can be NULL
	if !PyArg_ParseTuple(ts, args, "zz", &encoding, &errors) {
		return NULL
	}
	return PyCodec_IncrementalDecoder(ts, encoding, errors)
}

func testcapi_codec_stream_reader(ts *ThreadState, module Value, args *TupleObject) Value {
	var encoding cstring // NULL case will be tested
	var stream Value
	var errors cstring // can be NULL
	if !PyArg_ParseTuple(ts, args, "zOz", &encoding, &stream, &errors) {
		return NULL
	}
	return PyCodec_StreamReader(ts, encoding, stream, errors)
}

func testcapi_codec_stream_writer(ts *ThreadState, module Value, args *TupleObject) Value {
	var encoding cstring // NULL case will be tested
	var stream Value
	var errors cstring // can be NULL
	if !PyArg_ParseTuple(ts, args, "zOz", &encoding, &stream, &errors) {
		return NULL
	}
	return PyCodec_StreamWriter(ts, encoding, stream, errors)
}

// === Codecs errors handlers =================================================

func testcapi_codec_register_error(ts *ThreadState, module Value, args *TupleObject) Value {
	var encoding string // must not be NULL
	var error Value
	if !PyArg_ParseTuple(ts, args, "sO", &encoding, &error) {
		return NULL
	}
	if PyCodec_RegisterError(ts, encoding, error) < 0 {
		return NULL
	}
	return Py_None
}

func testcapi_codec_lookup_error(ts *ThreadState, module Value, args *TupleObject) Value {
	var encoding cstring // NULL case will be tested
	if !PyArg_ParseTuple(ts, args, "z", &encoding) {
		return NULL
	}
	return PyCodec_LookupError(ts, encoding)
}

func testcapi_codec_strict_errors(ts *ThreadState, module, exc Value) Value {
	return PyCodec_StrictErrors(ts, exc)
}

func testcapi_codec_ignore_errors(ts *ThreadState, module, exc Value) Value {
	return PyCodec_IgnoreErrors(ts, exc)
}

func testcapi_codec_replace_errors(ts *ThreadState, module, exc Value) Value {
	return PyCodec_ReplaceErrors(ts, exc)
}

func testcapi_codec_xmlcharrefreplace_errors(ts *ThreadState, module, exc Value) Value {
	return PyCodec_XMLCharRefReplaceErrors(ts, exc)
}

func testcapi_codec_backslashreplace_errors(ts *ThreadState, module, exc Value) Value {
	return PyCodec_BackslashReplaceErrors(ts, exc)
}

var testcapi_codec_methods = []PyMethodDef{
	/* codecs registration */
	{MlName: "codec_register", MlMeth: methO(testcapi_codec_register), MlFlags: METH_O},
	{MlName: "codec_unregister", MlMeth: methO(testcapi_codec_unregister), MlFlags: METH_O},
	{MlName: "codec_known_encoding", MlMeth: methVarargs(testcapi_codec_known_encoding), MlFlags: METH_VARARGS},
	/* encoding and decoding interface */
	{MlName: "codec_encode", MlMeth: methVarargs(testcapi_codec_encode), MlFlags: METH_VARARGS},
	{MlName: "codec_decode", MlMeth: methVarargs(testcapi_codec_decode), MlFlags: METH_VARARGS},
	{MlName: "codec_encoder", MlMeth: methVarargs(testcapi_codec_encoder), MlFlags: METH_VARARGS},
	{MlName: "codec_decoder", MlMeth: methVarargs(testcapi_codec_decoder), MlFlags: METH_VARARGS},
	{MlName: "codec_incremental_encoder", MlMeth: methVarargs(testcapi_codec_incremental_encoder), MlFlags: METH_VARARGS},
	{MlName: "codec_incremental_decoder", MlMeth: methVarargs(testcapi_codec_incremental_decoder), MlFlags: METH_VARARGS},
	{MlName: "codec_stream_reader", MlMeth: methVarargs(testcapi_codec_stream_reader), MlFlags: METH_VARARGS},
	{MlName: "codec_stream_writer", MlMeth: methVarargs(testcapi_codec_stream_writer), MlFlags: METH_VARARGS},
	/* error handling */
	{MlName: "codec_register_error", MlMeth: methVarargs(testcapi_codec_register_error), MlFlags: METH_VARARGS},
	{MlName: "codec_lookup_error", MlMeth: methVarargs(testcapi_codec_lookup_error), MlFlags: METH_VARARGS},
	{MlName: "codec_strict_errors", MlMeth: methO(testcapi_codec_strict_errors), MlFlags: METH_O},
	{MlName: "codec_ignore_errors", MlMeth: methO(testcapi_codec_ignore_errors), MlFlags: METH_O},
	{MlName: "codec_replace_errors", MlMeth: methO(testcapi_codec_replace_errors), MlFlags: METH_O},
	{MlName: "codec_xmlcharrefreplace_errors", MlMeth: methO(testcapi_codec_xmlcharrefreplace_errors), MlFlags: METH_O},
	{MlName: "codec_backslashreplace_errors", MlMeth: methO(testcapi_codec_backslashreplace_errors), MlFlags: METH_O},
	// PyCodec_NameReplaceErrors() is tested in _testlimitedcapi/codec.c
}

func init() { testcapi_module.add(testcapi_codec_methods, nil) }
