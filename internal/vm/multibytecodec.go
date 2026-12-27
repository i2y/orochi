// Translates Modules/cjkcodecs/multibytecodec.c of CPython 3.15.3: the
// _multibytecodec module with its MultibyteCodec, MultibyteIncrementalEncoder,
// MultibyteIncrementalDecoder, MultibyteStreamReader and
// MultibyteStreamWriter types.
//
// orochi: C creates these five types per module with
// PyType_FromModuleAndSpec, so that every interpreter has its own types
// and PyType_GetModuleByDef finds the module state. orochi shares one
// static set of types between interpreters, as its other modules do; the
// type check and the interned "write" of the module state are static.

package vm

import (
	"strings"
	"unsafe"
)

// mbErrorKind is which of the ERROR_* sentinels of multibytecodec.h an
// error callback is, or mbErrorCustom for a registered handler name.
type mbErrorKind int

const (
	mbErrorStrict mbErrorKind = iota + 1
	mbErrorIgnore
	mbErrorReplace
	mbErrorCustom
)

// mbErrorCallback is the PyObject * error callback of the C code: one of
// the ERROR_* sentinels or the str name of a registered error handler.
type mbErrorCallback struct {
	kind   mbErrorKind
	custom Value // the str object, when kind is mbErrorCustom
}

// mbInternalErrorCallback is internal_error_callback.
func mbInternalErrorCallback(ts *ThreadState, errors string, noneOK bool) *mbErrorCallback {
	if errors == "" {
		return &mbErrorCallback{kind: mbErrorStrict}
	}
	switch errors {
	case "strict":
		return &mbErrorCallback{kind: mbErrorStrict}
	case "ignore":
		return &mbErrorCallback{kind: mbErrorIgnore}
	case "replace":
		return &mbErrorCallback{kind: mbErrorReplace}
	}
	return &mbErrorCallback{kind: mbErrorCustom, custom: PyUnicode_FromString(errors)}
}

// mbErrorsArg is the clinic conversion of the errors argument, str or None,
// of the method fname (accept={str, NoneType}): NULL for None.
func mbErrorsArg(ts *ThreadState, errors Value, fname string) (Value, bool) {
	if errors.IsNULL() || Is(errors, Py_None) {
		return NULL, true
	}
	if !PyUnicode_Check(errors) {
		_PyArg_BadArgument(ts, fname, "argument 'errors'", "str or None", errors)
		return NULL, false
	}
	s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(errors))
	if !ok {
		return NULL, false
	}
	if strings.IndexByte(s, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return NULL, false
	}
	return errors, true
}

// mbErrorsFromArg is internal_error_callback of the errors that mbErrorsArg
// returned.
func mbErrorsFromArg(ts *ThreadState, errors Value) *mbErrorCallback {
	if errors.IsNULL() {
		return &mbErrorCallback{kind: mbErrorStrict}
	}
	s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(errors))
	if !ok {
		return nil
	}
	return mbInternalErrorCallback(ts, s, false)
}

// mbCallErrorCallback is call_error_callback.
func mbCallErrorCallback(ts *ThreadState, errors *mbErrorCallback, exc Value) Value {
	cb := PyCodec_LookupError(ts, cstr(errors.customString(ts)))
	if cb.IsNULL() {
		return NULL
	}
	return PyObject_CallOneArg(ts, cb, exc)
}

func (e *mbErrorCallback) customString(ts *ThreadState) string {
	s, _ := PyUnicode_AsUTF8AndCheck(ts, asStr(e.custom))
	return s
}

// codecctx_errors_get is codecctx_errors_get.
func codecctx_errors_get(ts *ThreadState, op Value, closure any) Value {
	errors := mbStatefulErrors(op)
	switch errors.kind {
	case mbErrorStrict:
		return PyUnicode_FromString("strict")
	case mbErrorIgnore:
		return PyUnicode_FromString("ignore")
	case mbErrorReplace:
		return PyUnicode_FromString("replace")
	}
	return errors.custom // Py_NewRef
}

// codecctx_errors_set is codecctx_errors_set.
func codecctx_errors_set(ts *ThreadState, op, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError, "cannot delete attribute")
		return -1
	}
	if !PyUnicode_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "errors must be a string")
		return -1
	}
	str, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(value))
	if !ok {
		return -1
	}
	cb := mbInternalErrorCallback(ts, str, false)
	if cb == nil {
		return -1
	}
	*mbStatefulErrorsPtr(op) = cb
	return 0
}

// mbStatefulErrorsPtr returns the errors field of any of the four
// stateful codec objects.
func mbStatefulErrorsPtr(op Value) **mbErrorCallback {
	switch Py_TYPE(op) {
	case &MultibyteIncrementalEncoder_Type:
		return &(*MultibyteIncrementalEncoderObject)(mbObj(op)).errors
	case &MultibyteIncrementalDecoder_Type:
		return &(*MultibyteIncrementalDecoderObject)(mbObj(op)).errors
	case &MultibyteStreamReader_Type:
		return &(*MultibyteStreamReaderObject)(mbObj(op)).errors
	case &MultibyteStreamWriter_Type:
		return &(*MultibyteStreamWriterObject)(mbObj(op)).errors
	}
	// op can be an instance of a Python subclass of these types, whose
	// base struct is at offset 0.
	switch mbBaseOf(op) {
	case 1:
		return &(*MultibyteIncrementalEncoderObject)(mbObj(op)).errors
	case 2:
		return &(*MultibyteIncrementalDecoderObject)(mbObj(op)).errors
	case 3:
		return &(*MultibyteStreamReaderObject)(mbObj(op)).errors
	}
	return &(*MultibyteStreamWriterObject)(mbObj(op)).errors
}

func mbStatefulErrors(op Value) *mbErrorCallback { return *mbStatefulErrorsPtr(op) }

// mbBaseOf reports which stateful type op is, even through Python
// subclasses: 1 encoder, 2 decoder, 3 reader, 4 writer.
func mbBaseOf(op Value) int {
	t := Py_TYPE(op)
	for t != nil {
		switch t {
		case &MultibyteIncrementalEncoder_Type:
			return 1
		case &MultibyteIncrementalDecoder_Type:
			return 2
		case &MultibyteStreamReader_Type:
			return 3
		case &MultibyteStreamWriter_Type:
			return 4
		}
		t = t.TpBase
	}
	return 0
}

var codecctx_getsets = []PyGetSetDef{
	{Name: "errors", Get: codecctx_errors_get, Set: codecctx_errors_set,
		Doc: "how to treat errors"},
}

/* MultibyteCodec object */

// mbEncodeBuffer is MultibyteEncodeBuffer.
type mbEncodeBuffer struct {
	inobj  Value
	inpos  int
	inlen  int
	out    cjkOut
	excobj Value
}

// mbDecodeBuffer is MultibyteDecodeBuffer.
type mbDecodeBuffer struct {
	in     cjkIn // inbuf; inbuf_top is in.buf
	excobj Value
	writer *PyUnicodeWriter
}

// multibytecodec_encerror is multibytecodec_encerror.
func multibytecodec_encerror(ts *ThreadState, codec *MultibyteCodec,
	state *MultibyteCodec_State, buf *mbEncodeBuffer,
	errors *mbErrorCallback, e int) int {
	var retobj, retstr Value
	var reason string
	var esize int

	if e > 0 {
		reason = "illegal multibyte sequence"
		esize = e
	} else {
		switch e {
		case MBERR_TOOSMALL:
			if !buf.out.grow(ts, -1) {
				return -1
			}
			return 0 // retry it
		case MBERR_TOOFEW:
			reason = "incomplete multibyte sequence"
			esize = buf.inpos
		case MBERR_INTERNAL:
			PyErr_SetString(ts, PyExc_RuntimeError, "internal codec error")
			return -1
		default:
			PyErr_SetString(ts, PyExc_RuntimeError, "unknown runtime error")
			return -1
		}
	}

	if errors.kind == mbErrorReplace {
		// Encode '?' through the codec, falling back to a raw '?'.
		replchar := "?"
		inpos := 0
		var r int
		for {
			r = codec.encode(state, codec, PyUnicode_1BYTE_KIND, replchar,
				&inpos, 1, &buf.out, 0)
			if r == MBERR_TOOSMALL {
				if !buf.out.grow(ts, -1) {
					return -1
				}
				continue
			}
			break
		}
		if r != 0 {
			if !buf.out.require(1) && !buf.out.grow(ts, 1) {
				return -1
			}
			buf.out.outbyte(0, '?')
			buf.out.advance(1)
		}
	}
	if errors.kind == mbErrorIgnore || errors.kind == mbErrorReplace {
		buf.inpos += esize
		return 0
	}

	start := buf.inpos
	end := start + esize

	// use cached exception object if available
	if buf.excobj.IsNULL() {
		buf.excobj = PyObject_CallFunctionObjArgs(ts, typeValue(PyExc_UnicodeEncodeError),
			PyUnicode_FromString(codec.encoding), buf.inobj,
			PyLong_FromSsize_t(start), PyLong_FromSsize_t(end), PyUnicode_FromString(reason))
		if buf.excobj.IsNULL() {
			return -1
		}
	} else {
		if PyUnicodeEncodeError_SetStart(ts, buf.excobj, start) != 0 ||
			PyUnicodeEncodeError_SetEnd(ts, buf.excobj, end) != 0 ||
			PyUnicodeEncodeError_SetReason(ts, buf.excobj, reason) != 0 {
			return -1
		}
	}

	if errors.kind == mbErrorStrict {
		PyCodec_StrictErrors(ts, buf.excobj)
		return -1
	}

	retobj = mbCallErrorCallback(ts, errors, buf.excobj)
	if retobj.IsNULL() {
		return -1
	}

	if !PyTuple_Check(retobj) || PyTuple_GET_SIZE(asTuple(retobj)) != 2 ||
		!(PyUnicode_Check(asTuple(retobj).ObItem[0]) || PyBytes_Check(asTuple(retobj).ObItem[0])) ||
		!PyLong_Check(asTuple(retobj).ObItem[1]) {
		PyErr_SetString(ts, PyExc_TypeError,
			"encoding error handler must return (str, int) tuple")
		return -1
	}
	tobj := asTuple(retobj).ObItem[0]

	if PyUnicode_Check(tobj) {
		var inpos int
		retstr = multibytecodec_encode(ts, codec, state, tobj, &inpos,
			&mbErrorCallback{kind: mbErrorStrict}, MBENC_FLUSH)
		if retstr.IsNULL() {
			return -1
		}
	} else {
		retstr = tobj
	}

	retstrsize := PyBytes_GET_SIZE(retstr)
	if retstrsize > 0 {
		if !buf.out.require(retstrsize) && !buf.out.grow(ts, retstrsize) {
			return -1
		}
		copy(buf.out.buf[buf.out.pos:], PyBytes_AS_STRING(retstr))
		buf.out.advance(retstrsize)
	}

	newpos := PyLong_AsSsize_t(ts, asTuple(retobj).ObItem[1])
	if newpos < 0 && PyErr_Occurred(ts) == nil {
		newpos += buf.inlen
	}
	if newpos < 0 || newpos > buf.inlen {
		PyErr_Clear(ts)
		PyErr_Format(ts, PyExc_IndexError,
			"position %zd from error handler out of bounds", newpos)
		return -1
	}
	buf.inpos = newpos
	return 0
}

// multibytecodec_decerror is multibytecodec_decerror.
func multibytecodec_decerror(ts *ThreadState, codec *MultibyteCodec,
	state *MultibyteCodec_State, buf *mbDecodeBuffer,
	errors *mbErrorCallback, e int) int {
	var reason string
	var esize int

	if e > 0 {
		reason = "illegal multibyte sequence"
		esize = e
	} else {
		switch e {
		case MBERR_TOOSMALL:
			return 0 // retry it
		case MBERR_TOOFEW:
			reason = "incomplete multibyte sequence"
			esize = len(buf.in.buf) - buf.in.pos
		case MBERR_INTERNAL:
			PyErr_SetString(ts, PyExc_RuntimeError, "internal codec error")
			return -1
		case MBERR_EXCEPTION:
			return -1
		default:
			PyErr_SetString(ts, PyExc_RuntimeError, "unknown runtime error")
			return -1
		}
	}

	if errors.kind == mbErrorReplace {
		if buf.writer.WriteChar(ts, 0xFFFD) < 0 {
			return -1
		}
	}
	if errors.kind == mbErrorIgnore || errors.kind == mbErrorReplace {
		buf.in.advance(esize)
		return 0
	}

	start := buf.in.pos
	end := start + esize

	// use cached exception object if available
	if buf.excobj.IsNULL() {
		buf.excobj = PyUnicodeDecodeError_Create(ts, codec.encoding,
			string(buf.in.buf), start, end, reason)
		if buf.excobj.IsNULL() {
			return -1
		}
	} else {
		if PyUnicodeDecodeError_SetStart(ts, buf.excobj, start) != 0 ||
			PyUnicodeDecodeError_SetEnd(ts, buf.excobj, end) != 0 ||
			PyUnicodeDecodeError_SetReason(ts, buf.excobj, reason) != 0 {
			return -1
		}
	}

	if errors.kind == mbErrorStrict {
		PyCodec_StrictErrors(ts, buf.excobj)
		return -1
	}

	retobj := mbCallErrorCallback(ts, errors, buf.excobj)
	if retobj.IsNULL() {
		return -1
	}

	if !PyTuple_Check(retobj) || PyTuple_GET_SIZE(asTuple(retobj)) != 2 ||
		!PyUnicode_Check(asTuple(retobj).ObItem[0]) ||
		!PyLong_Check(asTuple(retobj).ObItem[1]) {
		PyErr_SetString(ts, PyExc_TypeError,
			"decoding error handler must return (str, int) tuple")
		return -1
	}
	retuni := asTuple(retobj).ObItem[0]

	if _PyUnicodeWriter_WriteStr(ts, buf.writer, asStr(retuni)) < 0 {
		return -1
	}

	newpos := PyLong_AsSsize_t(ts, asTuple(retobj).ObItem[1])
	if newpos < 0 && PyErr_Occurred(ts) == nil {
		newpos += len(buf.in.buf)
	}
	if newpos < 0 || newpos > len(buf.in.buf) {
		PyErr_Clear(ts)
		PyErr_Format(ts, PyExc_IndexError,
			"position %zd from error handler out of bounds", newpos)
		return -1
	}
	buf.in.pos = newpos
	return 0
}

// multibytecodec_encode is multibytecodec_encode. It returns the encoded
// bytes object.
func multibytecodec_encode(ts *ThreadState, codec *MultibyteCodec,
	state *MultibyteCodec_State, text Value, inpos_t *int,
	errors *mbErrorCallback, flags int) Value {
	s := asStr(text)
	datalen := PyUnicode_GET_LENGTH(s)

	if datalen == 0 && flags&MBENC_RESET == 0 {
		return PyBytes_FromStringAndSize("")
	}

	if largeRefused(ts, datalen*2+16) {
		return NULL
	}
	buf := mbEncodeBuffer{
		inobj: text,
		inlen: datalen,
		out:   cjkOut{buf: make([]byte, datalen*2+16)},
	}
	kind := PyUnicode_KIND(s)
	data := s.data

	for buf.inpos < buf.inlen {
		// error callbacks can relocate the cursor anywhere on the buffer
		r := codec.encode(state, codec, kind, data,
			&buf.inpos, buf.inlen, &buf.out, flags)
		if r == 0 || (r == MBERR_TOOFEW && flags&MBENC_FLUSH == 0) {
			break
		} else if multibytecodec_encerror(ts, codec, state, &buf, errors, r) != 0 {
			return NULL
		} else if r == MBERR_TOOFEW {
			break
		}
	}

	if codec.encreset != nil && flags&MBENC_RESET != 0 {
		for {
			r := codec.encreset(state, codec, &buf.out)
			if r == 0 {
				break
			} else if multibytecodec_encerror(ts, codec, state, &buf, errors, r) != 0 {
				return NULL
			}
		}
	}

	if inpos_t != nil {
		*inpos_t = buf.inpos
	}
	return bytesFromSlice(buf.out.buf[:buf.out.pos])
}

// mbMakeTuple is make_tuple.
func mbMakeTuple(ts *ThreadState, object Value, length int) Value {
	if object.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(object, PyLong_FromSsize_t(length))
}

var mbcodec_encode_parser = _PyArg_Parser{keywords: []string{"input", "errors"}, fname: "encode"}
var mbcodec_decode_parser = _PyArg_Parser{keywords: []string{"input", "errors"}, fname: "decode"}

func multibytecodec_encode_method(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &mbcodec_encode_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	input := args[0]
	errors := NULL
	if len(args) > 1 {
		errors = args[1]
	}
	errors, ok := mbErrorsArg(ts, errors, "encode")
	if !ok {
		return NULL
	}
	return multibytecodec_Encode_impl(ts, self, input, errors)
}

// multibytecodec_Encode_impl is _multibytecodec_MultibyteCodec_encode_impl.
func multibytecodec_Encode_impl(ts *ThreadState, selfV Value, input Value, errorsV Value) Value {
	self := (*MultibyteCodecObject)(mbObj(selfV))
	var ucvt Value
	if !PyUnicode_Check(input) {
		input = PyObject_Str(ts, input)
		ucvt = input
		if input.IsNULL() {
			return NULL
		} else if !PyUnicode_Check(input) {
			PyErr_SetString(ts, PyExc_TypeError,
				"couldn't convert the object to unicode.")
			return NULL
		}
	}
	_ = ucvt

	datalen := PyUnicode_GET_LENGTH(asStr(input))

	errorcb := mbErrorsFromArg(ts, errorsV)
	if errorcb == nil {
		return NULL
	}

	var state MultibyteCodec_State
	if self.codec.encinit != nil && self.codec.encinit(&state, self.codec) != 0 {
		return NULL
	}
	r := multibytecodec_encode(ts, self.codec, &state, input, nil, errorcb,
		MBENC_FLUSH|MBENC_RESET)
	if r.IsNULL() {
		return NULL
	}
	return mbMakeTuple(ts, r, datalen)
}

func multibytecodec_decode_method(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &mbcodec_decode_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	var input Py_buffer
	if PyObject_GetBuffer(ts, args[0], &input, PyBUF_SIMPLE) != 0 {
		return NULL
	}
	defer PyBuffer_Release(ts, &input)
	errors := NULL
	if len(args) > 1 {
		errors = args[1]
	}
	errors, ok := mbErrorsArg(ts, errors, "decode")
	if !ok {
		return NULL
	}
	return multibytecodec_Decode_impl(ts, self, &input, errors)
}

// multibytecodec_Decode_impl is _multibytecodec_MultibyteCodec_decode_impl.
func multibytecodec_Decode_impl(ts *ThreadState, selfV Value, input *Py_buffer, errorsV Value) Value {
	self := (*MultibyteCodecObject)(mbObj(selfV))
	data := input.Buf[:input.Len]
	datalen := len(data)

	errorcb := mbErrorsFromArg(ts, errorsV)
	if errorcb == nil {
		return NULL
	}

	if datalen == 0 {
		return mbMakeTuple(ts, unicode_empty.value(), 0)
	}

	writer := PyUnicodeWriter_Create(ts, datalen)
	if writer == nil {
		return NULL
	}
	writer.ts = ts
	buf := mbDecodeBuffer{
		in:     cjkIn{buf: data},
		writer: writer,
	}

	var state MultibyteCodec_State
	if self.codec.decinit != nil && self.codec.decinit(&state, self.codec) != 0 {
		return NULL
	}

	for buf.in.pos < len(buf.in.buf) {
		inleft := len(buf.in.buf) - buf.in.pos
		r := self.codec.decode(&state, self.codec, &buf.in, inleft, buf.writer)
		if r == 0 {
			break
		} else if multibytecodec_decerror(ts, self.codec, &state, &buf, errorcb, r) != 0 {
			return NULL
		}
	}

	res := PyUnicodeWriter_Finish(ts, buf.writer)
	if res.IsNULL() {
		return NULL
	}
	return mbMakeTuple(ts, res, datalen)
}

var multibytecodec_methods = []PyMethodDef{
	{MlName: "encode", MlMeth: methFastcallKw(multibytecodec_encode_method),
		MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc:   "encode($self, /, input, errors=None)\n--\n\nReturn an encoded string version of 'input'.\n\n'errors' may be given to set a different error handling scheme.\nDefault is 'strict' meaning that encoding errors raise\na UnicodeEncodeError.  Other possible values are 'ignore', 'replace'\nand 'xmlcharrefreplace' as well as any other name registered with\ncodecs.register_error that can handle UnicodeEncodeErrors."},
	{MlName: "decode", MlMeth: methFastcallKw(multibytecodec_decode_method),
		MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc:   "decode($self, /, input, errors=None)\n--\n\nDecodes 'input'.\n\n'errors' may be given to set a different error handling scheme.\nDefault is 'strict' meaning that encoding errors raise\na UnicodeDecodeError.  Other possible values are 'ignore' and\n'replace' as well as any other name registered with\ncodecs.register_error that is able to handle UnicodeDecodeErrors.\""},
}

// MultibyteCodecObject is MultibyteCodecObject of multibytecodec.h.
type MultibyteCodecObject struct {
	Object
	codec     *MultibyteCodec
	cjkModule Value
}

// MultibyteIncrementalEncoderObject is MultibyteIncrementalEncoderObject.
type MultibyteIncrementalEncoderObject struct {
	Object
	codec   *MultibyteCodec
	state   MultibyteCodec_State
	errors  *mbErrorCallback
	pending Value
}

// MultibyteIncrementalDecoderObject is MultibyteIncrementalDecoderObject.
type MultibyteIncrementalDecoderObject struct {
	Object
	codec       *MultibyteCodec
	state       MultibyteCodec_State
	errors      *mbErrorCallback
	pending     [MAXDECPENDING]byte
	pendingsize int
}

// MultibyteStreamReaderObject is MultibyteStreamReaderObject.
type MultibyteStreamReaderObject struct {
	Object
	codec       *MultibyteCodec
	state       MultibyteCodec_State
	errors      *mbErrorCallback
	pending     [MAXDECPENDING]byte
	pendingsize int
	stream      Value
}

// MultibyteStreamWriterObject is MultibyteStreamWriterObject.
type MultibyteStreamWriterObject struct {
	Object
	codec   *MultibyteCodec
	state   MultibyteCodec_State
	errors  *mbErrorCallback
	pending Value
	stream  Value
}

var (
	MultibyteCodec_Type              TypeObject
	MultibyteIncrementalEncoder_Type TypeObject
	MultibyteIncrementalDecoder_Type TypeObject
	MultibyteStreamReader_Type       TypeObject
	MultibyteStreamWriter_Type       TypeObject
)

/* Utility functions for stateful codec mechanism */

type mbEncoderCtx struct {
	codec   *MultibyteCodec
	state   *MultibyteCodec_State
	errors  *mbErrorCallback
	pending *Value
}

// encoder_encode_stateful is encoder_encode_stateful.
func encoder_encode_stateful(ts *ThreadState, ctx *mbEncoderCtx, unistr Value, final bool) Value {
	if !PyUnicode_Check(unistr) {
		unistr = PyObject_Str(ts, unistr)
		if unistr.IsNULL() {
			return NULL
		} else if !PyUnicode_Check(unistr) {
			PyErr_SetString(ts, PyExc_TypeError,
				"couldn't convert the object to str.")
			return NULL
		}
	}

	origstate := *ctx.state
	var inbuf Value
	var origpending Value
	if !ctx.pending.IsNULL() {
		origpending = *ctx.pending
		inbuf = *ctx.pending
		PyUnicode_Append(ts, &inbuf, unistr)
		if inbuf.IsNULL() {
			return NULL
		}
		*ctx.pending = NULL
	} else {
		inbuf = unistr
	}
	inpos := 0
	datalen := PyUnicode_GET_LENGTH(asStr(inbuf))

	r := multibytecodec_encode(ts, ctx.codec, ctx.state, inbuf, &inpos,
		ctx.errors, mbencFlags(final))
	if r.IsNULL() {
		// recover the original pending buffer and codec state: the
		// discarded output may have included an escape sequence for a
		// state change
		*ctx.pending = origpending
		*ctx.state = origstate
		return NULL
	}

	if inpos < datalen {
		if datalen-inpos > MAXENCPENDING {
			// normal codecs can't reach here
			excobj := PyObject_CallFunctionObjArgs(ts, typeValue(PyExc_UnicodeEncodeError),
				PyUnicode_FromString(ctx.codec.encoding), inbuf,
				PyLong_FromSsize_t(inpos), PyLong_FromSsize_t(datalen),
				PyUnicode_FromString("pending buffer overflow"))
			*ctx.state = origstate
			if excobj.IsNULL() {
				return NULL
			}
			PyErr_SetObject(ts, PyExc_UnicodeEncodeError, excobj)
			return NULL
		}
		*ctx.pending = valueOf(PyUnicode_Substring(asStr(inbuf), inpos, datalen))
	}
	return r
}

func mbencFlags(final bool) int {
	if final {
		return MBENC_FLUSH | MBENC_RESET
	}
	return 0
}

type mbDecoderCtx struct {
	codec       *MultibyteCodec
	state       *MultibyteCodec_State
	errors      **mbErrorCallback // the object's, which an error handler can change
	pending     *[MAXDECPENDING]byte
	pendingsize *int
}

// decoder_append_pending is decoder_append_pending.
func decoder_append_pending(ts *ThreadState, ctx *mbDecoderCtx, buf *mbDecodeBuffer) int {
	npendings := len(buf.in.buf) - buf.in.pos
	if npendings+*ctx.pendingsize > MAXDECPENDING {
		excobj := PyUnicodeDecodeError_Create(ts, ctx.codec.encoding,
			string(buf.in.buf), 0, len(buf.in.buf), "pending buffer overflow")
		if excobj.IsNULL() {
			return -1
		}
		PyErr_SetObject(ts, PyExc_UnicodeDecodeError, excobj)
		return -1
	}
	copy(ctx.pending[*ctx.pendingsize:], buf.in.buf[buf.in.pos:])
	*ctx.pendingsize += npendings
	return 0
}

// decoder_prepare_buffer is decoder_prepare_buffer.
func decoder_prepare_buffer(buf *mbDecodeBuffer, data []byte) {
	buf.in = cjkIn{buf: data}
}

// decoder_feed_buffer is decoder_feed_buffer.
func decoder_feed_buffer(ts *ThreadState, ctx *mbDecoderCtx, buf *mbDecodeBuffer) int {
	for buf.in.pos < len(buf.in.buf) {
		inleft := len(buf.in.buf) - buf.in.pos
		r := ctx.codec.decode(ctx.state, ctx.codec, &buf.in, inleft, buf.writer)
		if r == 0 || r == MBERR_TOOFEW {
			break
		} else if multibytecodec_decerror(ts, ctx.codec, ctx.state, buf, *ctx.errors, r) != 0 {
			return -1
		}
	}
	return 0
}

/* MultibyteIncrementalEncoder object */

var mbinc_encode_parser = _PyArg_Parser{keywords: []string{"input", "final"}, fname: "encode"}

func mbiencoder_encode_method(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &mbinc_encode_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	final := 0
	if len(args) > 1 && !args[1].IsNULL() {
		final = PyObject_IsTrue(ts, args[1])
		if final < 0 {
			return NULL
		}
	}
	selfo := (*MultibyteIncrementalEncoderObject)(mbObj(self))
	return encoder_encode_stateful(ts, &mbEncoderCtx{
		codec: selfo.codec, state: &selfo.state, errors: selfo.errors, pending: &selfo.pending,
	}, args[0], final != 0)
}

// mbiencoder_getstate is _multibytecodec_MultibyteIncrementalEncoder_getstate_impl.
func mbiencoder_getstate(ts *ThreadState, self Value) Value {
	selfo := (*MultibyteIncrementalEncoderObject)(mbObj(self))
	// state made up of 1 byte for buffer size, up to MAXENCPENDING*4
	// bytes for the UTF-8 encoded buffer, and the state bytes
	statebytes := make([]byte, 1+MAXENCPENDING*4+cjkStateSize)
	statesize := 0

	if !selfo.pending.IsNULL() {
		s := asStr(selfo.pending)
		utf8, ok := PyUnicode_AsUTF8AndCheck(ts, s)
		if !ok {
			return NULL
		}
		pendingsize := len(utf8)
		if pendingsize > MAXENCPENDING*4 {
			excobj := PyObject_CallFunctionObjArgs(ts, typeValue(PyExc_UnicodeEncodeError),
				PyUnicode_FromString(selfo.codec.encoding), selfo.pending,
				PyLong_FromSsize_t(0), PyLong_FromSsize_t(PyUnicode_GET_LENGTH(s)),
				PyUnicode_FromString("pending buffer too large"))
			if excobj.IsNULL() {
				return NULL
			}
			PyErr_SetObject(ts, PyExc_UnicodeEncodeError, excobj)
			return NULL
		}
		statebytes[0] = byte(pendingsize)
		copy(statebytes[1:], utf8)
		statesize = 1 + pendingsize
	} else {
		statebytes[0] = 0
		statesize = 1
	}
	copy(statebytes[statesize:], selfo.state.c[:])
	statesize += cjkStateSize

	return _PyLong_FromByteArray(ts, statebytes[:statesize], true, false)
}

// mbiencoder_setstate is _multibytecodec_MultibyteIncrementalEncoder_setstate_impl.
func mbiencoder_setstate(ts *ThreadState, self Value, statelong Value) Value {
	selfo := (*MultibyteIncrementalEncoderObject)(mbObj(self))
	if !PyLong_Check(statelong) {
		_PyArg_BadArgument(ts, "setstate", "argument", "int", statelong)
		return NULL
	}
	statebytes := make([]byte, 1+MAXENCPENDING*4+cjkStateSize)
	if _PyLong_AsByteArray(ts, statelong, statebytes, true, false, true) < 0 {
		return NULL
	}
	if int(statebytes[0]) > MAXENCPENDING*4 {
		PyErr_SetString(ts, PyExc_UnicodeError, "pending buffer too large")
		return NULL
	}
	pending := PyUnicode_DecodeUTF8(ts, string(statebytes[1:1+int(statebytes[0])]), cstr("strict"))
	if pending.IsNULL() {
		return NULL
	}
	selfo.pending = pending
	copy(selfo.state.c[:], statebytes[1+int(statebytes[0]):1+int(statebytes[0])+cjkStateSize])
	return Py_None
}

// mbiencoder_reset is _multibytecodec_MultibyteIncrementalEncoder_reset_impl.
func mbiencoder_reset(ts *ThreadState, self Value) Value {
	selfo := (*MultibyteIncrementalEncoderObject)(mbObj(self))
	if selfo.codec.encreset != nil {
		// Longest output: 4 bytes (b'\x0F\x1F(B') with ISO 2022
		out := cjkOut{buf: make([]byte, 4)}
		r := selfo.codec.encreset(&selfo.state, selfo.codec, &out)
		if r != 0 {
			return NULL
		}
	}
	selfo.pending = NULL
	return Py_None
}

var mbiencoder_methods = []PyMethodDef{
	{MlName: "encode", MlMeth: methFastcallKw(mbiencoder_encode_method),
		MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc:   "encode($self, /, input, final=False)\n--\n\n"},
	{MlName: "getstate", MlMeth: methNoargs(mbiencoder_getstate), MlFlags: METH_NOARGS,
		MlDoc: "getstate($self, /)\n--\n\n"},
	{MlName: "setstate", MlMeth: methO(mbiencoder_setstate), MlFlags: METH_O,
		MlDoc: "setstate($self, state, /)\n--\n\n"},
	{MlName: "reset", MlMeth: methNoargs(mbiencoder_reset), MlFlags: METH_NOARGS,
		MlDoc: "reset($self, /)\n--\n\n"},
}

// mbObj casts a Value to its base struct pointer. orochi: instances of
// Python subclasses share the base struct at offset 0.
func mbObj(v Value) unsafe.Pointer { return unsafe.Pointer(v.O) }

var incnewkwarglist = []string{"errors"}
var streamkwarglist = []string{"stream", "errors"}

// mbiencoder_new is mbiencoder_new.
func mbiencoder_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var errors string
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "|s:IncrementalEncoder", incnewkwarglist, &errors) {
		return NULL
	}
	selfV := PyType_GenericAlloc(ts, typ, 0)
	if selfV.IsNULL() {
		return NULL
	}
	selfo := (*MultibyteIncrementalEncoderObject)(mbObj(selfV))

	codec := PyObject_GetAttrString(ts, typeValue(typ), "codec")
	if codec.IsNULL() {
		return NULL
	}
	if Py_TYPE(codec) != &MultibyteCodec_Type {
		PyErr_SetString(ts, PyExc_TypeError, "codec is unexpected type")
		return NULL
	}

	selfo.codec = (*MultibyteCodecObject)(mbObj(codec)).codec
	selfo.pending = NULL
	selfo.errors = mbInternalErrorCallback(ts, errors, true)
	if selfo.errors == nil {
		return NULL
	}
	if selfo.codec.encinit != nil && selfo.codec.encinit(&selfo.state, selfo.codec) != 0 {
		return NULL
	}
	return selfV
}

func mbiencoder_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	return 0
}

/* MultibyteIncrementalDecoder object */

var mbinc_decode_parser = _PyArg_Parser{keywords: []string{"input", "final"}, fname: "decode"}

func mbidecoder_decode_method(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &mbinc_decode_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	var input Py_buffer
	if PyObject_GetBuffer(ts, args[0], &input, PyBUF_SIMPLE) != 0 {
		return NULL
	}
	defer PyBuffer_Release(ts, &input)
	final := 0
	if len(args) > 1 && !args[1].IsNULL() {
		final = PyObject_IsTrue(ts, args[1])
		if final < 0 {
			return NULL
		}
	}
	return mbidecoder_decode_impl(ts, self, &input, final != 0)
}

// mbidecoder_decode_impl is _multibytecodec_MultibyteIncrementalDecoder_decode_impl.
func mbidecoder_decode_impl(ts *ThreadState, selfV Value, input *Py_buffer, final bool) Value {
	selfo := (*MultibyteIncrementalDecoderObject)(mbObj(selfV))
	data := input.Buf[:input.Len]
	size := len(data)

	writer := PyUnicodeWriter_Create(ts, 0)
	if writer == nil {
		return NULL
	}
	writer.ts = ts
	buf := mbDecodeBuffer{writer: writer}
	origpending := selfo.pendingsize

	var wdata []byte
	if selfo.pendingsize == 0 {
		wdata = data
	} else {
		if largeRefused(ts, size+selfo.pendingsize) {
			return NULL
		}
		wdata = make([]byte, size+selfo.pendingsize)
		copy(wdata, selfo.pending[:selfo.pendingsize])
		copy(wdata[selfo.pendingsize:], data)
		selfo.pendingsize = 0
	}

	decoder_prepare_buffer(&buf, wdata)
	dctx := &mbDecoderCtx{
		codec: selfo.codec, state: &selfo.state, errors: &selfo.errors,
		pending: &selfo.pending, pendingsize: &selfo.pendingsize,
	}
	if decoder_feed_buffer(ts, dctx, &buf) != 0 {
		return NULL
	}

	if final && buf.in.pos < len(buf.in.buf) {
		if multibytecodec_decerror(ts, selfo.codec, &selfo.state, &buf, selfo.errors, MBERR_TOOFEW) != 0 {
			// recover the original pending buffer
			copy(selfo.pending[:], wdata[:origpending])
			selfo.pendingsize = origpending
			return NULL
		}
	}

	if buf.in.pos < len(buf.in.buf) { // pending sequence still exists
		if decoder_append_pending(ts, dctx, &buf) != 0 {
			return NULL
		}
	}

	res := PyUnicodeWriter_Finish(ts, buf.writer)
	if res.IsNULL() {
		return NULL
	}
	return res
}

// mbidecoder_getstate is _multibytecodec_MultibyteIncrementalDecoder_getstate_impl.
func mbidecoder_getstate(ts *ThreadState, self Value) Value {
	selfo := (*MultibyteIncrementalDecoderObject)(mbObj(self))
	buffer := PyBytes_FromStringAndSize(string(selfo.pending[:selfo.pendingsize]))
	statelong := _PyLong_FromByteArray(ts, selfo.state.c[:], true, false)
	if statelong.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(buffer, statelong)
}

// mbidecoder_setstate is _multibytecodec_MultibyteIncrementalDecoder_setstate_impl.
func mbidecoder_setstate(ts *ThreadState, self Value, state Value) Value {
	selfo := (*MultibyteIncrementalDecoderObject)(mbObj(self))
	if !PyTuple_Check(state) {
		_PyArg_BadArgument(ts, "setstate", "argument", "tuple", state)
		return NULL
	}
	tuple := asTuple(state)
	var buffer, statelong Value
	// "SO!" format of C: bytes, exact-or-subclass long
	if PyTuple_GET_SIZE(tuple) != 2 {
		PyErr_SetString(ts, PyExc_TypeError, "setstate(): illegal state argument")
		return NULL
	}
	buffer = tuple.ObItem[0]
	statelong = tuple.ObItem[1]
	if !PyBytes_Check(buffer) || !PyLong_Check(statelong) {
		PyErr_SetString(ts, PyExc_TypeError, "setstate(): illegal state argument")
		return NULL
	}

	statebytes := make([]byte, 8)
	if _PyLong_AsByteArray(ts, statelong, statebytes, true, false, true) < 0 {
		return NULL
	}

	bdata := PyBytes_AS_STRING(buffer)
	buffersize := len(bdata)
	if buffersize > MAXDECPENDING {
		excobj := PyUnicodeDecodeError_Create(ts, selfo.codec.encoding,
			bdata, 0, buffersize, "pending buffer too large")
		if excobj.IsNULL() {
			return NULL
		}
		PyErr_SetObject(ts, PyExc_UnicodeDecodeError, excobj)
		return NULL
	}

	selfo.pendingsize = buffersize
	copy(selfo.pending[:], bdata)
	copy(selfo.state.c[:], statebytes)
	return Py_None
}

// mbidecoder_reset is _multibytecodec_MultibyteIncrementalDecoder_reset_impl.
func mbidecoder_reset(ts *ThreadState, self Value) Value {
	selfo := (*MultibyteIncrementalDecoderObject)(mbObj(self))
	if selfo.codec.decreset != nil && selfo.codec.decreset(&selfo.state, selfo.codec) != 0 {
		return NULL
	}
	selfo.pendingsize = 0
	return Py_None
}

var mbidecoder_methods = []PyMethodDef{
	{MlName: "decode", MlMeth: methFastcallKw(mbidecoder_decode_method),
		MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc:   "decode($self, /, input, final=False)\n--\n\n"},
	{MlName: "getstate", MlMeth: methNoargs(mbidecoder_getstate), MlFlags: METH_NOARGS,
		MlDoc: "getstate($self, /)\n--\n\n"},
	{MlName: "setstate", MlMeth: methO(mbidecoder_setstate), MlFlags: METH_O,
		MlDoc: "setstate($self, state, /)\n--\n\n"},
	{MlName: "reset", MlMeth: methNoargs(mbidecoder_reset), MlFlags: METH_NOARGS,
		MlDoc: "reset($self, /)\n--\n\n"},
}

// mbidecoder_new is mbidecoder_new.
func mbidecoder_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var errors string
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "|s:IncrementalDecoder", incnewkwarglist, &errors) {
		return NULL
	}
	selfV := PyType_GenericAlloc(ts, typ, 0)
	if selfV.IsNULL() {
		return NULL
	}
	selfo := (*MultibyteIncrementalDecoderObject)(mbObj(selfV))

	codec := PyObject_GetAttrString(ts, typeValue(typ), "codec")
	if codec.IsNULL() {
		return NULL
	}
	if Py_TYPE(codec) != &MultibyteCodec_Type {
		PyErr_SetString(ts, PyExc_TypeError, "codec is unexpected type")
		return NULL
	}

	selfo.codec = (*MultibyteCodecObject)(mbObj(codec)).codec
	selfo.pendingsize = 0
	selfo.errors = mbInternalErrorCallback(ts, errors, true)
	if selfo.errors == nil {
		return NULL
	}
	if selfo.codec.decinit != nil && selfo.codec.decinit(&selfo.state, selfo.codec) != 0 {
		return NULL
	}
	return selfV
}

func mbidecoder_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	return 0
}

/* MultibyteStreamReader object */

// mbstreamreader_iread is mbstreamreader_iread.
func mbstreamreader_iread(ts *ThreadState, selfV Value, method string, sizehint int) Value {
	selfo := (*MultibyteStreamReaderObject)(mbObj(selfV))
	if sizehint == 0 {
		return unicode_empty.value()
	}

	writer := PyUnicodeWriter_Create(ts, 0)
	if writer == nil {
		return NULL
	}
	writer.ts = ts
	buf := mbDecodeBuffer{writer: writer}

	for {
		var cres Value
		if sizehint < 0 {
			// orochi: PyObject_CallMethod(self->stream, method, NULL),
			// which looks the method up by a new string.
			cres = PyObject_CallMethodNoArgs(ts, selfo.stream, PyUnicode_FromString(method))
		} else {
			cres = PyObject_CallMethodOneArg(ts, selfo.stream, PyUnicode_FromString(method), PyLong_FromSsize_t(sizehint))
		}
		if cres.IsNULL() {
			return NULL
		}
		if !PyBytes_Check(cres) {
			PyErr_Format(ts, PyExc_TypeError,
				"stream function returned a non-bytes object (%.100s)",
				Py_TYPE(cres).TpName)
			return NULL
		}
		cbytes := PyBytes_AS_STRING(cres)
		endoffile := len(cbytes) == 0

		if selfo.pendingsize > 0 {
			if largeRefused(ts, 2*(len(cbytes)+selfo.pendingsize)) { // ctr and its copy
				return NULL
			}
			ctr := make([]byte, len(cbytes)+selfo.pendingsize)
			copy(ctr, selfo.pending[:selfo.pendingsize])
			copy(ctr[selfo.pendingsize:], cbytes)
			cbytes = string(ctr)
			selfo.pendingsize = 0
		}

		rsize := len(cbytes)
		decoder_prepare_buffer(&buf, []byte(cbytes))
		dctx := &mbDecoderCtx{
			codec: selfo.codec, state: &selfo.state, errors: &selfo.errors,
			pending: &selfo.pending, pendingsize: &selfo.pendingsize,
		}
		if rsize > 0 && decoder_feed_buffer(ts, dctx, &buf) != 0 {
			return NULL
		}

		if endoffile || sizehint < 0 {
			if buf.in.pos < len(buf.in.buf) &&
				multibytecodec_decerror(ts, selfo.codec, &selfo.state, &buf, selfo.errors, MBERR_TOOFEW) != 0 {
				return NULL
			}
		}

		if buf.in.pos < len(buf.in.buf) { // pending sequence exists
			if decoder_append_pending(ts, dctx, &buf) != 0 {
				return NULL
			}
		}

		if sizehint < 0 || buf.writer.pos != 0 || rsize == 0 {
			break
		}

		sizehint = 1 // read 1 more byte and retry
	}

	return PyUnicodeWriter_Finish(ts, buf.writer)
}

func mbstreamreader_readimpl(ts *ThreadState, self Value, sizeobj Value) Value {
	var size int
	if Is(sizeobj, Py_None) {
		size = -1
	} else if PyLong_Check(sizeobj) {
		size = PyLong_AsSsize_t(ts, sizeobj)
	} else {
		PyErr_SetString(ts, PyExc_TypeError, "arg 1 must be an integer")
		return NULL
	}
	if size == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return mbstreamreader_iread(ts, self, "read", size)
}

func mbstreamreader_read(ts *ThreadState, self Value, args []Value) Value {
	sizeobj := Py_None
	if !_PyArg_CheckPositional(ts, "read", len(args), 0, 1) {
		return NULL
	}
	if len(args) > 0 {
		sizeobj = args[0]
	}
	return mbstreamreader_readimpl(ts, self, sizeobj)
}

func mbstreamreader_readline(ts *ThreadState, self Value, args []Value) Value {
	sizeobj := Py_None
	if !_PyArg_CheckPositional(ts, "readline", len(args), 0, 1) {
		return NULL
	}
	if len(args) > 0 {
		sizeobj = args[0]
	}
	var size int
	if Is(sizeobj, Py_None) {
		size = -1
	} else if PyLong_Check(sizeobj) {
		size = PyLong_AsSsize_t(ts, sizeobj)
	} else {
		PyErr_SetString(ts, PyExc_TypeError, "arg 1 must be an integer")
		return NULL
	}
	if size == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return mbstreamreader_iread(ts, self, "readline", size)
}

func mbstreamreader_readlines(ts *ThreadState, self Value, args []Value) Value {
	sizehintobj := Py_None
	if !_PyArg_CheckPositional(ts, "readlines", len(args), 0, 1) {
		return NULL
	}
	if len(args) > 0 {
		sizehintobj = args[0]
	}
	var sizehint int
	if Is(sizehintobj, Py_None) {
		sizehint = -1
	} else if PyLong_Check(sizehintobj) {
		sizehint = PyLong_AsSsize_t(ts, sizehintobj)
	} else {
		PyErr_SetString(ts, PyExc_TypeError, "arg 1 must be an integer")
		return NULL
	}
	if sizehint == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	r := mbstreamreader_iread(ts, self, "read", sizehint)
	if r.IsNULL() {
		return NULL
	}
	return PyUnicode_Splitlines(ts, r, true)
}

func mbstreamreader_reset(ts *ThreadState, self Value) Value {
	selfo := (*MultibyteStreamReaderObject)(mbObj(self))
	if selfo.codec.decreset != nil && selfo.codec.decreset(&selfo.state, selfo.codec) != 0 {
		return NULL
	}
	selfo.pendingsize = 0
	return Py_None
}

var mbstreamreader_methods = []PyMethodDef{
	{MlName: "read", MlMeth: methFastcall(mbstreamreader_read), MlFlags: METH_FASTCALL,
		MlDoc: "read($self, sizeobj=None, /)\n--\n\n"},
	{MlName: "readline", MlMeth: methFastcall(mbstreamreader_readline), MlFlags: METH_FASTCALL,
		MlDoc: "readline($self, sizeobj=None, /)\n--\n\n"},
	{MlName: "readlines", MlMeth: methFastcall(mbstreamreader_readlines), MlFlags: METH_FASTCALL,
		MlDoc: "readlines($self, sizehintobj=None, /)\n--\n\n"},
	{MlName: "reset", MlMeth: methNoargs(mbstreamreader_reset), MlFlags: METH_NOARGS,
		MlDoc: "reset($self, /)\n--\n\n"},
}

var mbstreamreader_members = []PyMemberDef{
	{Name: "stream",
		Get: func(ts *ThreadState, obj Value) Value {
			return (*MultibyteStreamReaderObject)(mbObj(obj)).stream
		},
		Set:      nil,
		Flags:    0,
		ReadOnly: true},
}

// mbstreamreader_new is mbstreamreader_new.
func mbstreamreader_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var stream Value
	var errors string
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "O|s:StreamReader", streamkwarglist, &stream, &errors) {
		return NULL
	}
	selfV := PyType_GenericAlloc(ts, typ, 0)
	if selfV.IsNULL() {
		return NULL
	}
	selfo := (*MultibyteStreamReaderObject)(mbObj(selfV))

	codec := PyObject_GetAttrString(ts, typeValue(typ), "codec")
	if codec.IsNULL() {
		return NULL
	}
	if Py_TYPE(codec) != &MultibyteCodec_Type {
		PyErr_SetString(ts, PyExc_TypeError, "codec is unexpected type")
		return NULL
	}

	selfo.codec = (*MultibyteCodecObject)(mbObj(codec)).codec
	selfo.stream = stream
	selfo.pendingsize = 0
	selfo.errors = mbInternalErrorCallback(ts, errors, true)
	if selfo.errors == nil {
		return NULL
	}
	if selfo.codec.decinit != nil && selfo.codec.decinit(&selfo.state, selfo.codec) != 0 {
		return NULL
	}
	return selfV
}

func mbstreamreader_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	return 0
}

/* MultibyteStreamWriter object */

// mbstreamwriter_iwrite is mbstreamwriter_iwrite.
func mbstreamwriter_iwrite(ts *ThreadState, selfV Value, unistr Value) int {
	selfo := (*MultibyteStreamWriterObject)(mbObj(selfV))
	str := encoder_encode_stateful(ts, &mbEncoderCtx{
		codec: selfo.codec, state: &selfo.state, errors: selfo.errors, pending: &selfo.pending,
	}, unistr, false)
	if str.IsNULL() {
		return -1
	}
	// orochi: state->str_write, the interned "write", is the static
	// string, which interning "write" gives in every interpreter.
	wr := PyObject_CallMethodOneArg(ts, selfo.stream, _Py_ID.write.value(), str)
	if wr.IsNULL() {
		return -1
	}
	return 0
}

var mbstreamwriter_write_parser = _PyArg_Parser{keywords: []string{""}, fname: "write"}

func mbstreamwriter_write(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var argsbuf [1]Value
	args = _PyArg_UnpackKeywords(ts, args, builtinNargs(args, kwnames), nil, kwnames, &mbstreamwriter_write_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if mbstreamwriter_iwrite(ts, self, args[0]) != 0 {
		return NULL
	}
	return Py_None
}

var mbstreamwriter_writelines_parser = _PyArg_Parser{keywords: []string{""}, fname: "writelines"}

func mbstreamwriter_writelines(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	var argsbuf [1]Value
	args = _PyArg_UnpackKeywords(ts, args, builtinNargs(args, kwnames), nil, kwnames, &mbstreamwriter_writelines_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	lines := args[0]
	if !PySequence_Check(lines) {
		PyErr_SetString(ts, PyExc_TypeError, "arg must be a sequence object")
		return NULL
	}
	for i := 0; i < PySequence_Length(ts, lines); i++ {
		// length can be changed even within this loop
		// orochi: the __len__ and the __getitem__ can be builtin functions.
		if i&1023 == 1023 && _PyIter_CheckBounds(ts, 1024) != 0 {
			return NULL
		}
		strobj := PySequence_GetItem(ts, lines, i)
		if strobj.IsNULL() {
			return NULL
		}
		r := mbstreamwriter_iwrite(ts, self, strobj)
		if r == -1 {
			return NULL
		}
	}
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return Py_None
}

func mbstreamwriter_reset_method(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if len(args) != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "reset() takes no arguments")
		return NULL
	}
	selfo := (*MultibyteStreamWriterObject)(mbObj(self))
	pending := selfo.pending
	if pending.IsNULL() {
		pending = unicode_empty.value() // Py_GetConstantBorrowed(Py_CONSTANT_EMPTY_STR)
	}
	pwrt := multibytecodec_encode(ts, selfo.codec, &selfo.state,
		pending, nil, selfo.errors, MBENC_FLUSH|MBENC_RESET)
	// some pending buffer can be truncated when UnicodeEncodeError is
	// raised on 'strict' mode. but, 'reset' method is designed to reset
	// the pending buffer or states so failed string sequence ought to be
	// missed
	selfo.pending = NULL
	if pwrt.IsNULL() {
		return NULL
	}
	if PyBytes_GET_SIZE(pwrt) > 0 {
		wr := PyObject_CallMethodOneArg(ts, selfo.stream, _Py_ID.write.value(), pwrt)
		if wr.IsNULL() {
			return NULL
		}
	}
	return Py_None
}

var mbstreamwriter_methods = []PyMethodDef{
	{MlName: "write", MlMeth: methMethod(mbstreamwriter_write),
		MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc:   "write($self, strobj, /)\n--\n\n"},
	{MlName: "writelines", MlMeth: methMethod(mbstreamwriter_writelines),
		MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc:   "writelines($self, lines, /)\n--\n\n"},
	{MlName: "reset", MlMeth: methMethod(mbstreamwriter_reset_method),
		MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc:   "reset($self, /)\n--\n\n"},
}

var mbstreamwriter_members = []PyMemberDef{
	{Name: "stream",
		Get: func(ts *ThreadState, obj Value) Value {
			return (*MultibyteStreamWriterObject)(mbObj(obj)).stream
		},
		Set:      nil,
		Flags:    0,
		ReadOnly: true},
}

// mbstreamwriter_new is mbstreamwriter_new.
func mbstreamwriter_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var stream Value
	var errors string
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "O|s:StreamWriter", streamkwarglist, &stream, &errors) {
		return NULL
	}
	selfV := PyType_GenericAlloc(ts, typ, 0)
	if selfV.IsNULL() {
		return NULL
	}
	selfo := (*MultibyteStreamWriterObject)(mbObj(selfV))

	codec := PyObject_GetAttrString(ts, typeValue(typ), "codec")
	if codec.IsNULL() {
		return NULL
	}
	if Py_TYPE(codec) != &MultibyteCodec_Type {
		PyErr_SetString(ts, PyExc_TypeError, "codec is unexpected type")
		return NULL
	}

	selfo.codec = (*MultibyteCodecObject)(mbObj(codec)).codec
	selfo.stream = stream
	selfo.pending = NULL
	selfo.errors = mbInternalErrorCallback(ts, errors, true)
	if selfo.errors == nil {
		return NULL
	}
	if selfo.codec.encinit != nil && selfo.codec.encinit(&selfo.state, selfo.codec) != 0 {
		return NULL
	}
	return selfV
}

func mbstreamwriter_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	return 0
}

/* Module definition */

// _multibytecodec___create_codec is _multibytecodec.__create_codec.
func _multibytecodec___create_codec(ts *ThreadState, module, arg Value) Value {
	if PyCapsule_IsValid(arg, cstr(CODEC_CAPSULE)) == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "argument type invalid")
		return NULL
	}
	data, _ := PyCapsule_GetPointer(ts, arg, cstr(CODEC_CAPSULE)).(*codec_capsule)
	if data == nil {
		PyErr_SetString(ts, PyExc_ValueError, "argument type invalid")
		return NULL
	}
	codec := data.codec
	if codec.codecinit != nil && codec.codecinit(codec) != 0 {
		return NULL
	}
	self := &MultibyteCodecObject{Object: Object{ObType: &MultibyteCodec_Type}}
	self.codec = codec
	self.cjkModule = data.cjk_module
	return valueOf(self)
}

var _multibytecodec_methods = []PyMethodDef{
	{MlName: "__create_codec", MlMeth: methO(_multibytecodec___create_codec),
		MlFlags: METH_O, MlDoc: "__create_codec($module, arg, /)\n--\n\n"},
}

func _multibytecodec_exec(ts *ThreadState, mod Value) int {
	for _, t := range []*TypeObject{
		&MultibyteIncrementalEncoder_Type,
		&MultibyteIncrementalDecoder_Type,
		&MultibyteStreamReader_Type,
		&MultibyteStreamWriter_Type,
	} {
		if PyModule_AddType(ts, mod, t) < 0 {
			return -1
		}
	}
	return 0
}

var _multibytecodec_def = &PyModuleDef{
	MName:    "_multibytecodec",
	MMethods: _multibytecodec_methods,
	MSlots:   perInterpreterGILModuleSlots,
}

func PyInit__multibytecodec(ts *ThreadState) Value {
	def := *_multibytecodec_def
	def.MExec = _multibytecodec_exec
	return PyModule_FromDef(ts, &def)
}

func init() {
	MultibyteCodec_Type = TypeObject{
		TpName:      "_multibytecodec.MultibyteCodec",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(MultibyteCodecObject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpMethods:   multibytecodec_methods,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[MultibyteCodecObject](0),
	}
	MultibyteIncrementalEncoder_Type = TypeObject{
		TpName:      "_multibytecodec.MultibyteIncrementalEncoder",
		specSlots:   true,
		TpBasicsize: 56, // sizeof(MultibyteIncrementalEncoderObject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpMethods:   mbiencoder_methods,
		TpGetset:    codecctx_getsets,
		TpInit:      mbiencoder_init,
		TpNew:       mbiencoder_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[MultibyteIncrementalEncoderObject](0),
	}
	MultibyteIncrementalDecoder_Type = TypeObject{
		TpName:      "_multibytecodec.MultibyteIncrementalDecoder",
		specSlots:   true,
		TpBasicsize: 72, // sizeof(MultibyteIncrementalDecoderObject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpMethods:   mbidecoder_methods,
		TpGetset:    codecctx_getsets,
		TpInit:      mbidecoder_init,
		TpNew:       mbidecoder_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[MultibyteIncrementalDecoderObject](0),
	}
	MultibyteStreamReader_Type = TypeObject{
		TpName:      "_multibytecodec.MultibyteStreamReader",
		specSlots:   true,
		TpBasicsize: 80, // sizeof(MultibyteStreamReaderObject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpMethods:   mbstreamreader_methods,
		TpMembers:   mbstreamreader_members,
		TpGetset:    codecctx_getsets,
		TpInit:      mbstreamreader_init,
		TpNew:       mbstreamreader_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[MultibyteStreamReaderObject](0),
	}
	MultibyteStreamWriter_Type = TypeObject{
		TpName:      "_multibytecodec.MultibyteStreamWriter",
		specSlots:   true,
		TpBasicsize: 64, // sizeof(MultibyteStreamWriterObject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpMethods:   mbstreamwriter_methods,
		TpMembers:   mbstreamwriter_members,
		TpGetset:    codecctx_getsets,
		TpInit:      mbstreamwriter_init,
		TpNew:       mbstreamwriter_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[MultibyteStreamWriterObject](0),
	}
	registerStaticType(&MultibyteCodec_Type)
	registerStaticType(&MultibyteIncrementalEncoder_Type)
	registerStaticType(&MultibyteIncrementalDecoder_Type)
	registerStaticType(&MultibyteStreamReader_Type)
	registerStaticType(&MultibyteStreamWriter_Type)
	PyImport_AppendInittab("_multibytecodec", PyInit__multibytecodec)
}
