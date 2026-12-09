//go:build io_pending

// orochi: this file of the _io module builds only with -tags io_pending
// until the names it needs from other files exist (see the module's
// report), so that the package builds without it.

// Translates Modules/_io/_iomodule.c and Modules/_io/_iomodule.h of
// CPython 3.14.6 with Modules/_io/clinic/_iomodule.c.h: the built-in module
// _io (open, text_encoding, open_code, DEFAULT_BUFFER_SIZE,
// UnsupportedOperation, BlockingIOError and the types of iobase.go,
// fileio.go, bufferedio.go, bytesio.go, stringio.go and textio.go), the
// module state and PyNumber_AsOff_t; with the open_code hook of
// Objects/fileobject.c (PyFile_SetOpenCodeHook, PyFile_OpenCodeObject,
// PyFile_OpenCode).
//
// orochi: how this differs from CPython:
//   - The types of the module are static types, shared by all interpreters
//     (registerStaticType). CPython 3.14 makes them heap types per module
//     object with PyType_FromModuleAndSpec, which orochi does not have.
//     So their __flags__ lack Py_TPFLAGS_HEAPTYPE, __module__ is not in
//     their __dict__, and every _io module object of every interpreter
//     has the same types.
//   - The module state (_PyIO_State) is one per interpreter, made when it
//     is first needed (iomodule_exec, or a method that needs it), not one
//     per module object: get_io_state, get_io_state_by_cls and
//     find_io_state_by_def return it. So a second _io module object of an
//     interpreter (after del sys.modules['_io']) has the same
//     UnsupportedOperation, where CPython makes a new class.
//   - The module is named _io: CPython's PyModuleDef names it "io", and the
//     import machinery names the module after its spec, "_io"
//     (PyModule_FromDefAndSpec); orochi's PyModule_FromDef takes the name
//     of the definition.
//   - The C statics module_doc and module_methods are _io_module_doc and
//     _io_module_methods: the package is one namespace.
//   - The open_code hook is a variable of the package (process-wide, as
//     CPython's _PyRuntime.open_code_hook).
//   - iomodule_traverse, iomodule_clear and iomodule_free are left out:
//     there is no reference counting, and Go's collector frees the state.
//   - _PyIO_ConvertSsize_t of earlier versions is not in CPython 3.14.6:
//     the clinic code of the io modules converts the optional sizes with
//     _Py_convert_optional_to_ssize_t (modsupport.go).
//   - winconsoleio.c (the Windows console) is left out, and with it
//     HAVE_WINDOWS_CONSOLE_IO's branch of open().
//
// orochi: the names the files of the _io module need from other files,
// which keep them building only with -tags io_pending (the module's test
// overlay has stand-ins for them):
//   - Objects/bytearrayobject.c, for iobase.go:
//     PyByteArray_FromStringAndSize(ts *ThreadState, bytes []byte, size
//     int) Value (bytes nil: size zero bytes), PyByteArray_AS_STRING(v
//     Value) []byte and PyByteArray_AsString(v Value) []byte (the bytes,
//     which the caller writes into), PyByteArray_GET_SIZE(v Value) int,
//     PyByteArray_Resize(ts *ThreadState, v Value, size int) int; and the
//     type bytearray with its buffer protocol (_RawIOBase.read reads into
//     one).
//   - Objects/memoryobject.c, for bufferedio.go and bytesio.go:
//     PyMemoryView_FromBuffer(ts *ThreadState, info *Py_buffer) Value and
//     PyMemoryView_FromObject(ts *ThreadState, v Value) Value, with the
//     memoryview type (release, item and slice assignment, tobytes, obj).
//   - Objects/bytesobject.c, for textio.go: PyBytes_Concat(ts
//     *ThreadState, pv *Value, w Value) (*pv + w for a bytes-like w; on
//     error *pv becomes NULL with an exception set; nothing when *pv is
//     NULL).
//   - Objects/unicodeobject.c, for stringio.go: PyUnicode_AsUCS4(ts
//     *ThreadState, unicode Value, target []uint32, copy_null int)
//     []uint32 (len(target) is C's targetsize; target, or nil with an
//     exception set) and PyUnicode_AsUCS4Copy(ts *ThreadState, unicode
//     Value) []uint32 (a new slice of the length plus one, ending in 0, or
//     nil with MemoryError).
// What they need at run time beyond that: the format unit K of
// Python/getargs.c, storing into a *uint64 (PyArg_ParseTuple in
// IncrementalNewlineDecoder's getstate and setstate), and the codec
// registry with the encodings package (TextIOWrapper looks its encoding
// up), which needs the import system.

package vm

import (
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"weak"
)

/* --- Modules/_io/_iomodule.h ---------------------------------------- */

/*
 * Offset type for positioning.
 */

// Py_off_t is C's off_t, which has 8 bytes on darwin and linux.
type Py_off_t = int64

// PyLong_AsOff_t returns the off_t of the int v: PyLong_AsSsize_t where
// off_t and size_t have the same size, PyLong_AsLongLong where off_t is
// larger.
func PyLong_AsOff_t(ts *ThreadState, v Value) Py_off_t {
	if strconv.IntSize == 64 { // SIZEOF_OFF_T == SIZEOF_SIZE_T
		return Py_off_t(PyLong_AsSsize_t(ts, v))
	}
	return PyLong_AsLongLong(ts, v) // SIZEOF_OFF_T == SIZEOF_LONG_LONG
}

// PyLong_FromOff_t returns the int of the off_t v.
func PyLong_FromOff_t(v Py_off_t) Value { return PyLong_FromLongLong(v) }

// The range of Py_off_t.
const (
	PY_OFF_T_MAX = math.MaxInt64
	PY_OFF_T_MIN = math.MinInt64
)

// PY_PRIdOFF is the conversion of PyUnicode_FromFormat for a Py_off_t
// (orochi: it takes any Go integer, whatever the size modifier).
const PY_PRIdOFF = "zd"

/* Implementation details */

/* IO module structure */

// _PyIO_State is the state of the io module: struct _io_state.
type _PyIO_State struct {
	initialized          int
	unsupportedOperation Value

	/* Types */
	PyIOBase_Type                    *TypeObject
	PyIncrementalNewlineDecoder_Type *TypeObject
	PyRawIOBase_Type                 *TypeObject
	PyBufferedIOBase_Type            *TypeObject
	PyBufferedRWPair_Type            *TypeObject
	PyBufferedRandom_Type            *TypeObject
	PyBufferedReader_Type            *TypeObject
	PyBufferedWriter_Type            *TypeObject
	PyBytesIOBuffer_Type             *TypeObject
	PyBytesIO_Type                   *TypeObject
	PyFileIO_Type                    *TypeObject
	PyStringIO_Type                  *TypeObject
	PyTextIOBase_Type                *TypeObject
	PyTextIOWrapper_Type             *TypeObject
}

// ioStates maps each interpreter to its _PyIO_State (orochi: see the
// header).
var ioStates struct {
	sync.Mutex
	m map[weak.Pointer[Interpreter]]*_PyIO_State
}

// _PyIO_GetState returns the state of the io module of the interpreter of
// ts, making it the first time, as iomodule_exec does in CPython: the
// class UnsupportedOperation and the types.
func _PyIO_GetState(ts *ThreadState) *_PyIO_State {
	interp := ts.interp
	key := weak.Make(interp)
	ioStates.Lock()
	state := ioStates.m[key]
	ioStates.Unlock()
	if state != nil {
		return state
	}
	state = &_PyIO_State{}

	/* UnsupportedOperation inherits from ValueError and OSError */
	// orochi: PyObject_CallFunction((PyObject *)&PyType_Type, "s(OO){}",
	// ...) builds the arguments from its format.
	args := PyTuple_Pack(PyUnicode_FromString("UnsupportedOperation"),
		PyTuple_Pack(typeValue(PyExc_OSError), typeValue(PyExc_ValueError)),
		PyDict_New())
	state.unsupportedOperation = PyObject_Call(ts, typeValue(&PyType_Type), asTuple(args), nil)
	if state.unsupportedOperation.IsNULL() ||
		PyObject_SetAttrString(ts, state.unsupportedOperation, "__module__", internedValue(ts, "io")) < 0 {
		// orochi: C's iomodule_exec fails the import of the module; the
		// state is needed by methods that cannot fail for want of it, and
		// making a class fails only when memory runs out.
		panic("orochi: cannot make io.UnsupportedOperation: " + formatExceptionForPanic(ts))
	}

	state.PyIOBase_Type = &PyIOBase_Type
	state.PyIncrementalNewlineDecoder_Type = &PyIncrementalNewlineDecoder_Type
	state.PyRawIOBase_Type = &PyRawIOBase_Type
	state.PyBufferedIOBase_Type = &PyBufferedIOBase_Type
	state.PyBufferedRWPair_Type = &PyBufferedRWPair_Type
	state.PyBufferedRandom_Type = &PyBufferedRandom_Type
	state.PyBufferedReader_Type = &PyBufferedReader_Type
	state.PyBufferedWriter_Type = &PyBufferedWriter_Type
	state.PyBytesIOBuffer_Type = &PyBytesIOBuffer_Type
	state.PyBytesIO_Type = &PyBytesIO_Type
	state.PyFileIO_Type = &PyFileIO_Type
	state.PyStringIO_Type = &PyStringIO_Type
	state.PyTextIOBase_Type = &PyTextIOBase_Type
	state.PyTextIOWrapper_Type = &PyTextIOWrapper_Type
	state.initialized = 1

	ioStates.Lock()
	defer ioStates.Unlock()
	if prev := ioStates.m[key]; prev != nil {
		// Making the class ran Python code, which made the state first.
		return prev
	}
	if ioStates.m == nil {
		ioStates.m = make(map[weak.Pointer[Interpreter]]*_PyIO_State)
	}
	ioStates.m[key] = state
	runtime.AddCleanup(interp, func(key weak.Pointer[Interpreter]) {
		ioStates.Lock()
		delete(ioStates.m, key)
		ioStates.Unlock()
	}, key)
	return state
}

// get_io_state returns the state of the io module module.
func get_io_state(ts *ThreadState, module Value) *_PyIO_State {
	return _PyIO_GetState(ts)
}

// get_io_state_by_cls returns the state of the module of the type cls.
func get_io_state_by_cls(ts *ThreadState, cls *TypeObject) *_PyIO_State {
	return _PyIO_GetState(ts)
}

// find_io_state_by_def returns the state of the io module that defines
// typ or one of its bases.
func find_io_state_by_def(ts *ThreadState, typ *TypeObject) *_PyIO_State {
	return _PyIO_GetState(ts)
}

// boolMember returns a member of type Py_T_BOOL of a T: field gives the
// field of the instance (Python/structmember.c's PyMember_GetOne and
// PyMember_SetOne for Py_T_BOOL).
func boolMember[T any](name string, field func(*T) *bool, doc string) PyMemberDef {
	return PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			return PyBool_FromLong(*field(cast[T](obj.O)))
		},
		Set: func(ts *ThreadState, obj, value Value) int {
			if value.IsNULL() {
				PyErr_SetString(ts, PyExc_TypeError, "can't delete numeric/char attribute")
				return -1
			}
			if !PyBool_Check(value) {
				PyErr_SetString(ts, PyExc_TypeError, "attribute value type must be bool")
				return -1
			}
			*field(cast[T](obj.O)) = Is(value, Py_True)
			return 0
		},
		Doc: doc,
	}
}

/* --- Modules/_io/_iomodule.c ---------------------------------------- */

/*
 * The main open() function
 */

// _io_open_impl is open(): see _io_open__doc__.
func _io_open_impl(ts *ThreadState, module, file Value, mode string,
	buffering int, encoding, errors, newline *string, closefd int, opener Value) Value {
	var creating, reading, writing, appending, updating int
	var text, binary int

	var rawmode []byte
	var line_buffering, isatty int

	var raw, modeobj, buffer, wrapper, result, path_or_fd Value

	is_number := PyNumber_Check(file)

	if is_number {
		path_or_fd = file
	} else {
		path_or_fd = PyOS_FSPath(ts, file)
		if path_or_fd.IsNULL() {
			return NULL
		}
	}

	var state *_PyIO_State
	if !is_number &&
		!PyUnicode_Check(path_or_fd) &&
		!PyBytes_Check(path_or_fd) {
		PyErr_Format(ts, PyExc_TypeError, "invalid file: %R", file)
		goto error
	}

	/* Decode mode */
	for i := 0; i < len(mode); i++ {
		c := mode[i]

		switch c {
		case 'x':
			creating = 1
		case 'r':
			reading = 1
		case 'w':
			writing = 1
		case 'a':
			appending = 1
		case '+':
			updating = 1
		case 't':
			text = 1
		case 'b':
			binary = 1
		default:
			goto invalid_mode
		}

		/* c must not be duplicated */
		if strings.IndexByte(mode[i+1:], c) >= 0 {
			goto invalid_mode
		}
	}

	if creating != 0 {
		rawmode = append(rawmode, 'x')
	}
	if reading != 0 {
		rawmode = append(rawmode, 'r')
	}
	if writing != 0 {
		rawmode = append(rawmode, 'w')
	}
	if appending != 0 {
		rawmode = append(rawmode, 'a')
	}
	if updating != 0 {
		rawmode = append(rawmode, '+')
	}

	/* Parameters validation */
	if text != 0 && binary != 0 {
		PyErr_SetString(ts, PyExc_ValueError, "can't have text and binary mode at once")
		goto error
	}

	if creating+reading+writing+appending > 1 {
		PyErr_SetString(ts, PyExc_ValueError, "must have exactly one of create/read/write/append mode")
		goto error
	}

	if binary != 0 && encoding != nil {
		PyErr_SetString(ts, PyExc_ValueError, "binary mode doesn't take an encoding argument")
		goto error
	}

	if binary != 0 && errors != nil {
		PyErr_SetString(ts, PyExc_ValueError, "binary mode doesn't take an errors argument")
		goto error
	}

	if binary != 0 && newline != nil {
		PyErr_SetString(ts, PyExc_ValueError, "binary mode doesn't take a newline argument")
		goto error
	}

	if binary != 0 && buffering == 1 {
		if PyErr_WarnEx(ts, PyExc_RuntimeWarning,
			"line buffering (buffering=1) isn't supported in "+
				"binary mode, the default buffer size will be used",
			1) < 0 {
			goto error
		}
	}

	/* Create the Raw file stream */
	state = get_io_state(ts, module)
	{
		RawIO_class := typeValue(state.PyFileIO_Type)
		// orochi: PyObject_CallFunction(RawIO_class, "OsOO", ...) builds
		// the arguments from its format.
		raw = PyObject_CallFunctionObjArgs(ts, RawIO_class,
			path_or_fd, PyUnicode_FromString(string(rawmode)),
			PyBool_FromLong(closefd != 0),
			opener)
	}

	if raw.IsNULL() {
		goto error
	}
	result = raw

	path_or_fd = NULL

	modeobj = PyUnicode_FromString(mode)

	/* buffering */
	if buffering < 0 {
		res := PyObject_CallMethodNoArgs(ts, raw, internedValue(ts, "_isatty_open_only"))
		if res.IsNULL() {
			goto error
		}
		isatty = PyObject_IsTrue(ts, res)
		if isatty < 0 {
			goto error
		}
	}

	if buffering == 1 || isatty != 0 {
		buffering = -1
		line_buffering = 1
	} else {
		line_buffering = 0
	}

	if buffering < 0 {
		blksize_obj := PyObject_GetAttr(ts, raw, internedValue(ts, "_blksize"))
		if blksize_obj.IsNULL() {
			goto error
		}
		// orochi: C assigns PyLong_AsLong's long to the int buffering,
		// keeping its low 32 bits.
		buffering = int(int32(PyLong_AsLong(ts, blksize_obj)))
		if buffering == -1 && PyErr_Occurred(ts) != nil {
			goto error
		}
		buffering = max(min(buffering, 8192*1024), DEFAULT_BUFFER_SIZE)
	}
	if buffering < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "invalid buffering size")
		goto error
	}

	/* if not buffering, returns the raw file object */
	if buffering == 0 {
		if binary == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "can't have unbuffered text I/O")
			goto error
		}

		return result
	}

	/* wraps into a buffered file */
	{
		var Buffered_class Value

		if updating != 0 {
			Buffered_class = typeValue(state.PyBufferedRandom_Type)
		} else if creating != 0 || writing != 0 || appending != 0 {
			Buffered_class = typeValue(state.PyBufferedWriter_Type)
		} else if reading != 0 {
			Buffered_class = typeValue(state.PyBufferedReader_Type)
		} else {
			PyErr_Format(ts, PyExc_ValueError, "unknown mode: '%s'", mode)
			goto error
		}

		// orochi: PyObject_CallFunction(Buffered_class, "Oi", raw,
		// buffering) builds the arguments from its format.
		buffer = PyObject_CallFunctionObjArgs(ts, Buffered_class, raw, PyLong_FromLong(int64(buffering)))
	}
	if buffer.IsNULL() {
		goto error
	}
	result = buffer

	/* if binary, returns the buffered file */
	if binary != 0 {
		return result
	}

	/* wraps into a TextIOWrapper */
	// orochi: PyObject_CallFunction(..., "OsssO", ...) builds the
	// arguments from its format; a NULL string becomes None.
	wrapper = PyObject_CallFunctionObjArgs(ts, typeValue(state.PyTextIOWrapper_Type),
		buffer,
		optionalStringValue(encoding), optionalStringValue(errors), optionalStringValue(newline),
		PyBool_FromLong(line_buffering != 0))
	if wrapper.IsNULL() {
		goto error
	}
	result = wrapper

	if PyObject_SetAttr(ts, wrapper, internedValue(ts, "mode"), modeobj) < 0 {
		goto error
	}
	return result

invalid_mode:
	PyErr_Format(ts, PyExc_ValueError, "invalid mode: '%s'", mode)

error:
	if !result.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		PyObject_CallMethodNoArgs(ts, result, internedValue(ts, "close"))
		_PyErr_ChainExceptions1(ts, exc)
	}
	return NULL
}

// optionalStringValue returns the str of *s, or None for nil: what
// Py_BuildValue's "s" format makes of a C string or NULL.
func optionalStringValue(s *string) Value {
	if s == nil {
		return Py_None
	}
	return PyUnicode_FromString(*s)
}

// _io_text_encoding_impl is text_encoding(): see _io_text_encoding__doc__.
func _io_text_encoding_impl(ts *ThreadState, module, encoding Value, stacklevel int) Value {
	if encoding.IsNULL() || Is(encoding, Py_None) {
		interp := ts.interp
		if _PyInterpreterState_GetConfig(interp).WarnDefaultEncoding != 0 {
			if PyErr_WarnEx(ts, PyExc_EncodingWarning, "'encoding' argument not specified", stacklevel) != 0 {
				return NULL
			}
		}
		// orochi: _PyRuntime.preconfig is the pre-configuration of the
		// run of the interpreter; an interpreter made without a
		// configuration has none, and reads a zero one (as
		// set_flags_from_config does).
		preconfig := &PyPreConfig{}
		if interp.config.runtime != nil {
			preconfig = &interp.config.runtime.preconfig
		}
		if preconfig.Utf8Mode != 0 {
			encoding = internedValue(ts, "utf-8")
		} else {
			encoding = internedValue(ts, "locale")
		}
	}
	return encoding
}

// _io_open_code_impl is open_code(): see _io_open_code__doc__.
func _io_open_code_impl(ts *ThreadState, module, path Value) Value {
	return PyFile_OpenCodeObject(ts, path)
}

/*
 * Private helpers for the io module.
 */

// PyNumber_AsOff_t returns item, an object with __index__, as an off_t.
// On overflow it clips to PY_OFF_T_MIN or PY_OFF_T_MAX when err is nil,
// and raises err otherwise.
func PyNumber_AsOff_t(ts *ThreadState, item Value, err *TypeObject) Py_off_t {
	var result Py_off_t
	var runerr *TypeObject
	value := _PyNumber_Index(ts, item)
	if value.IsNULL() {
		return -1
	}

	/* We're done if PyLong_AsSsize_t() returns without error. */
	result = PyLong_AsOff_t(ts, value)
	if runerr = PyErr_Occurred(ts); result != -1 || runerr == nil {
		goto finish
	}

	/* Error handling code -- only manage OverflowError differently */
	if !PyErr_GivenExceptionMatches(ts, typeValue(runerr), typeValue(PyExc_OverflowError)) {
		goto finish
	}

	PyErr_Clear(ts)
	/* If no error-handling desired then the default clipping
	   is sufficient.
	*/
	if err == nil {
		if _PyLong_IsNegative(value) {
			result = PY_OFF_T_MIN
		} else {
			result = PY_OFF_T_MAX
		}
	} else {
		/* Otherwise replace the error with caller's error object. */
		PyErr_Format(ts, err, "cannot fit '%.200s' into an offset-sized integer", Py_TYPE(item).TpName)
	}

finish:
	return result
}

/*
 * Module definition
 */

/* --- Modules/_io/clinic/_iomodule.c.h ------------------------------- */

var _io_open_parser = _PyArg_Parser{
	keywords: []string{"file", "mode", "buffering", "encoding", "errors", "newline", "closefd", "opener"},
	fname:    "open",
}

// _ioOptionalString is the conversion of Argument Clinic's
// str(accept={str, NoneType}) argument named name of fname: nil for None.
// It reports false with an exception set on error.
func _ioOptionalString(ts *ThreadState, fname, name string, arg Value, s **string) bool {
	if Is(arg, Py_None) {
		*s = nil
		return true
	}
	if PyUnicode_Check(arg) {
		v, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
		if !ok {
			return false
		}
		if strings.IndexByte(v, 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			return false
		}
		*s = &v
		return true
	}
	_PyArg_BadArgument(ts, fname, "argument '"+name+"'", "str or None", arg)
	return false
}

// _ioString is the conversion of Argument Clinic's str argument named
// name of fname (displayname is how the message names it). It reports
// false with an exception set on error.
func _ioString(ts *ThreadState, fname, displayname string, arg Value, s *string) bool {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, fname, displayname, "str", arg)
		return false
	}
	v, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
	if !ok {
		return false
	}
	if strings.IndexByte(v, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return false
	}
	*s = v
	return true
}

// _io_open is the parsing of open's arguments that Argument Clinic
// generates.
func _io_open(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [8]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var file Value
	mode := "r"
	buffering := -1
	var encoding, errors, newline *string
	closefd := 1
	opener := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io_open_parser,
		/*minpos*/ 1 /*maxpos*/, 8 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	file = args[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		if !_ioString(ts, "open", "argument 'mode'", args[1], &mode) {
			return NULL
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[2].IsNULL() {
		buffering = PyLong_AsInt(ts, args[2])
		if buffering == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[3].IsNULL() {
		if !_ioOptionalString(ts, "open", "encoding", args[3], &encoding) {
			return NULL
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[4].IsNULL() {
		if !_ioOptionalString(ts, "open", "errors", args[4], &errors) {
			return NULL
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[5].IsNULL() {
		if !_ioOptionalString(ts, "open", "newline", args[5], &newline) {
			return NULL
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[6].IsNULL() {
		closefd = PyObject_IsTrue(ts, args[6])
		if closefd < 0 {
			return NULL
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	opener = args[7]
skip_optional_pos:
	return _io_open_impl(ts, module, file, mode, buffering, encoding, errors, newline, closefd, opener)
}

// _io_text_encoding is the parsing of text_encoding's arguments that
// Argument Clinic generates.
func _io_text_encoding(ts *ThreadState, module Value, args []Value) Value {
	var encoding Value
	stacklevel := 2

	if !_PyArg_CheckPositional(ts, "text_encoding", len(args), 1, 2) {
		return NULL
	}
	encoding = args[0]
	if len(args) < 2 {
		goto skip_optional
	}
	stacklevel = PyLong_AsInt(ts, args[1])
	if stacklevel == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional:
	return _io_text_encoding_impl(ts, module, encoding, stacklevel)
}

var _io_open_code_parser = _PyArg_Parser{
	keywords: []string{"path"},
	fname:    "open_code",
}

// _io_open_code is the parsing of open_code's arguments that Argument
// Clinic generates.
func _io_open_code(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var path Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io_open_code_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "open_code", "argument 'path'", "str", args[0])
		return NULL
	}
	path = args[0]
	return _io_open_code_impl(ts, module, path)
}

/* --- Modules/_io/_iomodule.c (continued) ----------------------------- */

var _io_module_methods = []PyMethodDef{
	{MlName: "open", MlMeth: methFastcallKw(_io_open), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _io_open__doc__},
	{MlName: "text_encoding", MlMeth: methFastcall(_io_text_encoding), MlFlags: METH_FASTCALL, MlDoc: _io_text_encoding__doc__},
	{MlName: "open_code", MlMeth: methFastcallKw(_io_open_code), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: _io_open_code__doc__},
}

// ADD_TYPE adds the type typ to the module m (orochi: typ is a static
// type, which PyModule_AddType readies, where C makes a heap type from its
// spec and base).
func ADD_TYPE(ts *ThreadState, m Value, typ *TypeObject) int {
	if PyModule_AddType(ts, m, typ) < 0 {
		return -1
	}
	return 0
}

// iomodule_exec fills in the module m.
func iomodule_exec(ts *ThreadState, m Value) int {
	state := get_io_state(ts, m)
	PyModule_SetState(m, state)

	/* DEFAULT_BUFFER_SIZE */
	if PyModule_AddIntConstant(ts, m, "DEFAULT_BUFFER_SIZE", DEFAULT_BUFFER_SIZE) < 0 {
		return -1
	}

	/* UnsupportedOperation inherits from ValueError and OSError */
	// orochi: the state made the class (see _PyIO_GetState).
	if PyModule_AddObjectRef(ts, m, "UnsupportedOperation", state.unsupportedOperation) < 0 {
		return -1
	}

	/* BlockingIOError, for compatibility */
	if PyModule_AddObjectRef(ts, m, "BlockingIOError", typeValue(PyExc_BlockingIOError)) < 0 {
		return -1
	}

	// Base classes
	if ADD_TYPE(ts, m, state.PyIncrementalNewlineDecoder_Type) < 0 ||
		ADD_TYPE(ts, m, state.PyBytesIOBuffer_Type) < 0 ||
		ADD_TYPE(ts, m, state.PyIOBase_Type) < 0 ||

		// PyIOBase_Type subclasses
		ADD_TYPE(ts, m, state.PyTextIOBase_Type) < 0 ||
		ADD_TYPE(ts, m, state.PyBufferedIOBase_Type) < 0 ||
		ADD_TYPE(ts, m, state.PyRawIOBase_Type) < 0 ||

		// PyBufferedIOBase_Type(PyIOBase_Type) subclasses
		ADD_TYPE(ts, m, state.PyBytesIO_Type) < 0 ||
		ADD_TYPE(ts, m, state.PyBufferedWriter_Type) < 0 ||
		ADD_TYPE(ts, m, state.PyBufferedReader_Type) < 0 ||
		ADD_TYPE(ts, m, state.PyBufferedRWPair_Type) < 0 ||
		ADD_TYPE(ts, m, state.PyBufferedRandom_Type) < 0 ||

		// PyRawIOBase_Type(PyIOBase_Type) subclasses
		ADD_TYPE(ts, m, state.PyFileIO_Type) < 0 ||

		// PyTextIOBase_Type(PyIOBase_Type) subclasses
		ADD_TYPE(ts, m, state.PyStringIO_Type) < 0 ||
		ADD_TYPE(ts, m, state.PyTextIOWrapper_Type) < 0 {
		return -1
	}

	return 0
}

// _PyIO_Module describes the module _io (orochi: see the header for its
// name).
var _PyIO_Module = PyModuleDef{
	MName:    "_io",
	MDoc:     _io_module_doc,
	MMethods: _io_module_methods,
	MExec:    iomodule_exec,
}

// PyInit__io makes the module _io.
func PyInit__io(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_PyIO_Module)
}

func init() {
	PyImport_AppendInittab("_io", PyInit__io)
}

/* --- Objects/fileobject.c: the open_code hook ------------------------ */

/* ************************** open_code hook ***************************
 * The open_code hook allows embedders to override the method used to
 * open files that are going to be used by the runtime to execute code
 */

// Py_OpenCodeHookFunction opens the file at path for the runtime to run
// its code (C's typedef PyObject *(*Py_OpenCodeHookFunction)(PyObject *,
// void *)).
type Py_OpenCodeHookFunction func(ts *ThreadState, path Value, userData any) Value

// The open_code hook and its data (CPython's _PyRuntime.open_code_hook and
// open_code_userdata; see the header).
var (
	open_code_hook     Py_OpenCodeHookFunction
	open_code_userdata any
	open_code_mu       sync.Mutex
)

// PyFile_SetOpenCodeHook sets the open_code hook, which can be set once.
// orochi: C asks Py_IsInitialized() of the current thread; ts is nil
// before any interpreter runs.
func PyFile_SetOpenCodeHook(ts *ThreadState, hook Py_OpenCodeHookFunction, userData any) int {
	initialized := ts != nil && Py_IsInitialized(ts)
	if initialized &&
		PySys_Audit(ts, "setopencodehook") < 0 {
		return -1
	}

	open_code_mu.Lock()
	defer open_code_mu.Unlock()
	if open_code_hook != nil {
		if initialized {
			PyErr_SetString(ts, PyExc_SystemError, "failed to change existing open_code hook")
		}
		return -1
	}

	open_code_hook = hook
	open_code_userdata = userData
	return 0
}

// PyFile_OpenCodeObject opens the file at path, a str, for the runtime to
// run its code: with the open_code hook, or _io.open(path, 'rb').
func PyFile_OpenCodeObject(ts *ThreadState, path Value) Value {
	var f Value

	if !PyUnicode_Check(path) {
		PyErr_Format(ts, PyExc_TypeError, "'path' must be 'str', not '%.200s'", Py_TYPE(path).TpName)
		return NULL
	}

	open_code_mu.Lock()
	hook, userData := open_code_hook, open_code_userdata
	open_code_mu.Unlock()
	if hook != nil {
		f = hook(ts, path, userData)
	} else {
		open := PyImport_ImportModuleAttrString(ts, "_io", "open")
		if !open.IsNULL() {
			// orochi: PyObject_CallFunction(open, "Os", path, "rb")
			// builds the arguments from its format.
			f = PyObject_CallFunctionObjArgs(ts, open, path, PyUnicode_FromString("rb"))
		}
	}

	return f
}

// PyFile_OpenCode is PyFile_OpenCodeObject for the path utf8path.
func PyFile_OpenCode(ts *ThreadState, utf8path string) Value {
	pathobj := PyUnicode_FromString(utf8path)
	return PyFile_OpenCodeObject(ts, pathobj)
}

/* --- The documentation (Modules/_io/_iomodule.c, clinic) ------------- */

const _io_module_doc = "The io module provides the Python interfaces to stream handling. The\n" +
	"builtin open function is defined in this module.\n" +
	"\n" +
	"At the top of the I/O hierarchy is the abstract base class IOBase. It\n" +
	"defines the basic interface to a stream. Note, however, that there is no\n" +
	"separation between reading and writing to streams; implementations are\n" +
	"allowed to raise an OSError if they do not support a given operation.\n" +
	"\n" +
	"Extending IOBase is RawIOBase which deals simply with the reading and\n" +
	"writing of raw bytes to a stream. FileIO subclasses RawIOBase to provide\n" +
	"an interface to OS files.\n" +
	"\n" +
	"BufferedIOBase deals with buffering on a raw byte stream (RawIOBase). Its\n" +
	"subclasses, BufferedWriter, BufferedReader, and BufferedRWPair buffer\n" +
	"streams that are readable, writable, and both respectively.\n" +
	"BufferedRandom provides a buffered interface to random access\n" +
	"streams. BytesIO is a simple stream of in-memory bytes.\n" +
	"\n" +
	"Another IOBase subclass, TextIOBase, deals with the encoding and decoding\n" +
	"of streams into text. TextIOWrapper, which extends it, is a buffered text\n" +
	"interface to a buffered raw stream (`BufferedIOBase`). Finally, StringIO\n" +
	"is an in-memory stream for text.\n" +
	"\n" +
	"Argument names are not part of the specification, and only the arguments\n" +
	"of open() are intended to be used as keyword arguments.\n" +
	"\n" +
	"data:\n" +
	"\n" +
	"DEFAULT_BUFFER_SIZE\n" +
	"\n" +
	"   An int containing the default buffer size used by the module's buffered\n" +
	"   I/O classes.\n"

const _io_open__doc__ = "open($module, /, file, mode='r', buffering=-1, encoding=None,\n" +
	"     errors=None, newline=None, closefd=True, opener=None)\n" +
	"--\n" +
	"\n" +
	"Open file and return a stream.  Raise OSError upon failure.\n" +
	"\n" +
	"file is either a text or byte string giving the name (and the path\n" +
	"if the file isn't in the current working directory) of the file to\n" +
	"be opened or an integer file descriptor of the file to be\n" +
	"wrapped.  (If a file descriptor is given, it is closed when the\n" +
	"returned I/O object is closed, unless closefd is set to False.)\n" +
	"\n" +
	"mode is an optional string that specifies the mode in which the file\n" +
	"is opened.  It defaults to 'r' which means open for reading in text\n" +
	"mode.  Other common values are 'w' for writing (truncating the file if\n" +
	"it already exists), 'x' for creating and writing to a new file, and\n" +
	"'a' for appending (which on some Unix systems, means that all writes\n" +
	"append to the end of the file regardless of the current seek position).\n" +
	"In text mode, if encoding is not specified the encoding used is platform\n" +
	"dependent: locale.getencoding() is called to get the current locale\n" +
	"encoding.  (For reading and writing raw bytes use binary mode and leave\n" +
	"encoding unspecified.)  The available modes are:\n" +
	"\n" +
	"========= ==========================================================\n" +
	"Character Meaning\n" +
	"--------- ----------------------------------------------------------\n" +
	"'r'       open for reading (default)\n" +
	"'w'       open for writing, truncating the file first\n" +
	"'x'       create a new file and open it for writing\n" +
	"'a'       open for writing, appending to the end of the file if it\n" +
	"          exists\n" +
	"'b'       binary mode\n" +
	"'t'       text mode (default)\n" +
	"'+'       open a disk file for updating (reading and writing)\n" +
	"========= ==========================================================\n" +
	"\n" +
	"The default mode is 'rt' (open for reading text).  For binary random\n" +
	"access, the mode 'w+b' opens and truncates the file to 0 bytes, while\n" +
	"'r+b' opens the file without truncation.  The 'x' mode implies 'w' and\n" +
	"raises an `FileExistsError` if the file already exists.\n" +
	"\n" +
	"Python distinguishes between files opened in binary and text modes,\n" +
	"even when the underlying operating system doesn't.  Files opened in\n" +
	"binary mode (appending 'b' to the mode argument) return contents as\n" +
	"bytes objects without any decoding.  In text mode (the default, or when\n" +
	"'t' is appended to the mode argument), the contents of the file are\n" +
	"returned as strings, the bytes having been first decoded using a\n" +
	"platform-dependent encoding or using the specified encoding if given.\n" +
	"\n" +
	"buffering is an optional integer used to set the buffering policy.\n" +
	"Pass 0 to switch buffering off (only allowed in binary mode), 1 to\n" +
	"select line buffering (only usable in text mode), and an integer > 1 to\n" +
	"indicate the size of a fixed-size chunk buffer.   When no buffering\n" +
	"argument is given, the default buffering policy works as follows:\n" +
	"\n" +
	"* Binary files are buffered in fixed-size chunks; the size of the buffer\n" +
	"  is max(min(blocksize, 8 MiB), DEFAULT_BUFFER_SIZE) when the device\n" +
	"  block size is available.\n" +
	"  On most systems, the buffer will typically be 128 kilobytes long.\n" +
	"\n" +
	"* \"Interactive\" text files (files for which isatty() returns True)\n" +
	"  use line buffering.  Other text files use the policy described above\n" +
	"  for binary files.\n" +
	"\n" +
	"encoding is the name of the encoding used to decode or encode the\n" +
	"file.  This should only be used in text mode.  The default encoding is\n" +
	"platform dependent, but any encoding supported by Python can be\n" +
	"passed.  See the codecs module for the list of supported encodings.\n" +
	"\n" +
	"errors is an optional string that specifies how encoding errors are to\n" +
	"be handled---this argument should not be used in binary mode.  Pass\n" +
	"'strict' to raise a ValueError exception if there is an encoding error\n" +
	"(the default of None has the same effect), or pass 'ignore' to ignore\n" +
	"errors.  (Note that ignoring encoding errors can lead to data loss.)\n" +
	"See the documentation for codecs.register or run 'help(codecs.Codec)'\n" +
	"for a list of the permitted encoding error strings.\n" +
	"\n" +
	"newline controls how universal newlines works (it only applies to text\n" +
	"mode).  It can be None, '', '\\n', '\\r', and '\\r\\n'.  It works as\n" +
	"follows:\n" +
	"\n" +
	"* On input, if newline is None, universal newlines mode is enabled.\n" +
	"  Lines in the input can end in '\\n', '\\r', or '\\r\\n', and these are\n" +
	"  translated into '\\n' before being returned to the caller.  If it is\n" +
	"  '', universal newline mode is enabled, but line endings are returned\n" +
	"  to the caller untranslated.  If it has any of the other legal values,\n" +
	"  input lines are only terminated by the given string, and the line\n" +
	"  ending is returned to the caller untranslated.\n" +
	"\n" +
	"* On output, if newline is None, any '\\n' characters written are\n" +
	"  translated to the system default line separator, os.linesep.  If\n" +
	"  newline is '' or '\\n', no translation takes place.  If newline is any\n" +
	"  of the other legal values, any '\\n' characters written are translated\n" +
	"  to the given string.\n" +
	"\n" +
	"If closefd is False, the underlying file descriptor will be kept open\n" +
	"when the file is closed.  This does not work when a file name is given\n" +
	"and must be True in that case.\n" +
	"\n" +
	"A custom opener can be used by passing a callable as *opener*.  The\n" +
	"underlying file descriptor for the file object is then obtained by\n" +
	"calling *opener* with (*file*, *flags*).  *opener* must return an open\n" +
	"file descriptor (passing os.open as *opener* results in functionality\n" +
	"similar to passing None).\n" +
	"\n" +
	"open() returns a file object whose type depends on the mode, and\n" +
	"through which the standard file operations such as reading and writing\n" +
	"are performed.  When open() is used to open a file in a text mode ('w',\n" +
	"'r', 'wt', 'rt', etc.), it returns a TextIOWrapper.  When used to open\n" +
	"a file in a binary mode, the returned class varies: in read binary\n" +
	"mode, it returns a BufferedReader; in write binary and append binary\n" +
	"modes, it returns a BufferedWriter, and in read/write mode, it returns\n" +
	"a BufferedRandom.\n" +
	"\n" +
	"It is also possible to use a string or bytearray as a file for both\n" +
	"reading and writing.  For strings StringIO can be used like a file\n" +
	"opened in a text mode, and for bytes a BytesIO can be used like a file\n" +
	"opened in a binary mode."

const _io_text_encoding__doc__ = "text_encoding($module, encoding, stacklevel=2, /)\n" +
	"--\n" +
	"\n" +
	"A helper function to choose the text encoding.\n" +
	"\n" +
	"When encoding is not None, this function returns it.\n" +
	"Otherwise, this function returns the default text encoding\n" +
	"(i.e. \"locale\" or \"utf-8\" depends on UTF-8 mode).\n" +
	"\n" +
	"This function emits an EncodingWarning if encoding is None and\n" +
	"sys.flags.warn_default_encoding is true.\n" +
	"\n" +
	"This can be used in APIs with an encoding=None parameter.\n" +
	"However, please consider using encoding=\"utf-8\" for new APIs."

const _io_open_code__doc__ = "open_code($module, /, path)\n" +
	"--\n" +
	"\n" +
	"Opens the provided file with the intent to import the contents.\n" +
	"\n" +
	"This may perform extra validation beyond open(), but is otherwise\n" +
	"interchangeable with calling open(path, 'rb')."
