// Translates _PyUnicode_InitEncodings and its helpers of
// Objects/unicodeobject.c of CPython 3.15.3: the initialization of the
// codec registry, and the normalization of the filesystem and standard
// stream encodings to the names of their Python codecs.
//
// orochi: the global Py_FileSystemDefaultEncoding and
// Py_FileSystemDefaultEncodeErrors, and _Py_DumpPathConfig, are not
// translated.

package vm

// encode_wstr_utf8 encodes the wide string wstr as UTF-8, strict. orochi:
// wide strings are generalized UTF-8 already, so this only rejects lone
// surrogates as _Py_EncodeUTF8Ex(..., strict) does.
func encode_wstr_utf8(ts *ThreadState, wstr string, name string) (string, bool) {
	u := PyUnicode_FromString(wstr)
	if u.IsNULL() {
		return "", false
	}
	utf8, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(u))
	if !ok {
		if PyErr_ExceptionMatches(ts, PyExc_UnicodeEncodeError) {
			PyErr_Clear(ts)
			PyErr_Format(ts, PyExc_RuntimeError, "cannot encode %s", name)
		}
		return "", false
	}
	return utf8, true
}

// config_get_codec_name replaces *config_encoding with the normalized
// Python codec name of its encoding.
func config_get_codec_name(ts *ThreadState, configEncoding **string) int {
	encoding, ok := encode_wstr_utf8(ts, **configEncoding, "stdio_encoding")
	if !ok {
		return -1
	}

	codec := _PyCodec_Lookup(ts, cstr(encoding))
	if codec.IsNULL() {
		return -1
	}
	nameObj := PyObject_GetAttrString(ts, codec, "name")
	if nameObj.IsNULL() {
		return -1
	}
	if !PyUnicode_Check(nameObj) {
		PyErr_SetString(ts, PyExc_TypeError, "codec name is not a string")
		return -1
	}
	name := PyUnicode_AsUTF8(asStr(nameObj))
	*configEncoding = &name
	return 0
}

// init_stdio_encoding updates the stdio encoding to the normalized
// Python codec name.
func init_stdio_encoding(ts *ThreadState, interp *Interpreter) PyStatus {
	config := _PyInterpreterState_GetConfig(interp)
	if config_get_codec_name(ts, &config.StdioEncoding) < 0 {
		return _PyStatus_ERR("failed to get the Python codec name of the stdio encoding")
	}
	return _PyStatus_OK()
}

// init_fs_codec sets the codec of the file names of interp
// (interp->unicode.fs_codec) from its configuration.
func init_fs_codec(ts *ThreadState, interp *Interpreter) int {
	config := _PyInterpreterState_GetConfig(interp)
	if config.FilesystemEncoding == nil || config.FilesystemErrors == nil {
		PyErr_SetString(ts, PyExc_RuntimeError, "filesystem encoding or errors is not set")
		return -1
	}

	error_handler := _Py_GetErrorHandler(cstr(*config.FilesystemErrors))
	if error_handler == _Py_ERROR_UNKNOWN {
		PyErr_SetString(ts, PyExc_RuntimeError, "unknown filesystem error handler")
		return -1
	}

	encoding, ok := encode_wstr_utf8(ts, *config.FilesystemEncoding, "filesystem_encoding")
	if !ok {
		return -1
	}

	errors, ok := encode_wstr_utf8(ts, *config.FilesystemErrors, "filesystem_errors")
	if !ok {
		return -1
	}

	interp.fs_codec = _Py_unicode_fs_codec{
		encoding: encoding,
		/* encoding has been normalized by init_fs_encoding() */
		utf8:          encoding == "utf-8",
		errors:        cstr(errors),
		error_handler: error_handler,
	}
	return 0
}

// init_fs_encoding updates the filesystem encoding to the normalized
// Python codec name and initializes the filesystem codec.
func init_fs_encoding(ts *ThreadState) PyStatus {
	interp := ts.interp
	config := _PyInterpreterState_GetConfig(interp)
	if config_get_codec_name(ts, &config.FilesystemEncoding) < 0 {
		return _PyStatus_ERR("failed to get the Python codec of the filesystem encoding")
	}
	if init_fs_codec(ts, interp) < 0 {
		return _PyStatus_ERR("cannot initialize filesystem codec")
	}
	return _PyStatus_OK()
}

// _PyUnicode_InitEncodings initializes the codec registry and the
// encodings of the interpreter of ts.
func _PyUnicode_InitEncodings(ts *ThreadState) PyStatus {
	status := _PyCodec_InitRegistry(ts)
	if _PyStatus_EXCEPTION(status) {
		return status
	}
	status = init_fs_encoding(ts)
	if _PyStatus_EXCEPTION(status) {
		return status
	}
	return init_stdio_encoding(ts, ts.interp)
}
