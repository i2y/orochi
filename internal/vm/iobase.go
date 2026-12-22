//go:build darwin || linux

// Translates Modules/_io/iobase.c of CPython 3.14.6, with the argument
// parsing of Modules/_io/clinic/iobase.c.h before each function it parses
// for: the abstract classes _io._IOBase and _io._RawIOBase (PEP 3116).
//
// orochi: how this differs from CPython:
//   - The types are static types (see iomodule.go's header).
//   - iobase_traverse, iobase_clear and iobase_dealloc are left out, and
//     with them _PyIOBase_finalize, which only the destructors of the io
//     types call: there is no reference counting or deallocation (Go's
//     collector frees objects). iobase_finalize is the type's tp_finalize,
//     which finalize.go calls: for an io object (but a BytesIO or StringIO
//     of exactly that type, which hold memory only) when Go finds it
//     unreachable, as gc.collect() does, and when the interpreter exits.
//     So a file object that is dropped while open is closed, and FileIO's
//     close warns with ResourceWarning, when Go's collector next runs, not
//     at the moment the last reference goes.
//   - The functions of METH_NOARGS methods that C writes with an args
//     parameter (always NULL) keep it: iobaseNoargs adapts them to
//     methNoargs.

package vm

import "unsafe"

/*
   An implementation of the I/O abstract base classes hierarchy
   as defined by PEP 3116 - "New I/O"

   Classes defined here: IOBase, RawIOBase.

   Written by Amaury Forgeot d'Arc and Antoine Pitrou
*/

/*[clinic input]
module _io
class _io._IOBase "PyObject *" "clinic_state()->PyIOBase_Type"
class _io._RawIOBase "PyObject *" "clinic_state()->PyRawIOBase_Type"
[clinic start generated code]*/

/*
 * IOBase class, an abstract class
 */

// iobase is an instance of _io._IOBase.
type iobase struct {
	Object

	dict        *DictObject
	weakreflist *weakrefList
}

// iobaseNoargs adapts the function f of a METH_NOARGS method, which C
// writes with an args parameter that is always NULL, to methNoargs.
func iobaseNoargs(f func(ts *ThreadState, self, args Value) Value) methNoargs {
	return func(ts *ThreadState, self Value) Value { return f(ts, self, NULL) }
}

/* Internal methods */

/* Use this function whenever you want to check the internal `closed` status
   of the IOBase object rather than the virtual `closed` attribute as returned
   by whatever subclass. */

func iobase_is_closed(ts *ThreadState, self Value) int {
	return PyObject_HasAttrWithError(ts, self, _Py_ID.__IOBase_closed.value())
}

func iobase_unsupported(ts *ThreadState, state *_PyIO_State, message string) Value {
	PyErr_SetString(ts, asType(state.unsupportedOperation), message)
	return NULL
}

/* Positioning */

/*[clinic input]
_io._IOBase.seek
    cls: defining_class
    offset: int(unused=True)
      The stream position, relative to 'whence'.
    whence: int(unused=True, c_default='0') = os.SEEK_SET
      The relative position to seek from.
    /

Change the stream position to the given byte offset.

The offset is interpreted relative to the position indicated by
whence.  Values for whence are:

* os.SEEK_SET or 0 -- start of stream (the default); offset should
  be zero or positive
* os.SEEK_CUR or 1 -- current stream position; offset may be
  negative
* os.SEEK_END or 2 -- end of stream; offset is usually negative

Return the new absolute position.
[clinic start generated code]*/

var _io__IOBase_seek_parser = _PyArg_Parser{
	keywords: []string{"", ""},
	fname:    "seek",
}

func _io__IOBase_seek(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	var offset int
	whence := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io__IOBase_seek_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	offset = PyLong_AsInt(ts, args[0])
	if offset == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if nargs < 2 {
		goto skip_optional_posonly
	}
	whence = PyLong_AsInt(ts, args[1])
	if whence == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
skip_optional_posonly:
	return _io__IOBase_seek_impl(ts, self, cls, offset, whence)
}

func _io__IOBase_seek_impl(ts *ThreadState, self Value, cls *TypeObject, offset, whence int) Value {
	state := get_io_state_by_cls(ts, cls)
	return iobase_unsupported(ts, state, "seek")
}

/*[clinic input]
_io._IOBase.tell

Return current stream position.
[clinic start generated code]*/

func _io__IOBase_tell(ts *ThreadState, self Value) Value {
	return _io__IOBase_tell_impl(ts, self)
}

func _io__IOBase_tell_impl(ts *ThreadState, self Value) Value {
	// orochi: _PyObject_CallMethod(self, "seek", "ii", 0, 1) builds the
	// arguments from its format.
	return PyObject_CallMethodObjArgs(ts, self, _Py_ID.seek.value(), MakeInt(0), MakeInt(1))
}

/*[clinic input]
_io._IOBase.truncate
    cls: defining_class
    size: object(unused=True) = None
    /

Truncate file to size bytes.

File pointer is left unchanged.  Size defaults to the current IO
position as reported by tell().  Return the new size.
[clinic start generated code]*/

var _io__IOBase_truncate_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "truncate",
}

func _io__IOBase_truncate(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	size := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_io__IOBase_truncate_parser,
		/*minpos*/ 0 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional_posonly
	}
	size = args[0]
skip_optional_posonly:
	return _io__IOBase_truncate_impl(ts, self, cls, size)
}

func _io__IOBase_truncate_impl(ts *ThreadState, self Value, cls *TypeObject, size Value) Value {
	state := get_io_state_by_cls(ts, cls)
	return iobase_unsupported(ts, state, "truncate")
}

/* Flush and close methods */

/*[clinic input]
_io._IOBase.flush

Flush write buffers, if applicable.

This is not implemented for read-only and non-blocking streams.
[clinic start generated code]*/

func _io__IOBase_flush(ts *ThreadState, self Value) Value {
	return _io__IOBase_flush_impl(ts, self)
}

func _io__IOBase_flush_impl(ts *ThreadState, self Value) Value {
	/* XXX Should this return the number of bytes written??? */
	closed := iobase_is_closed(ts, self)

	if closed == 0 {
		return Py_None
	}
	if closed > 0 {
		PyErr_SetString(ts, PyExc_ValueError, "I/O operation on closed file.")
	}
	return NULL
}

func iobase_closed_get(ts *ThreadState, self Value, context any) Value {
	closed := iobase_is_closed(ts, self)
	if closed < 0 {
		return NULL
	}
	return PyBool_FromLong(closed != 0)
}

func iobase_check_closed(ts *ThreadState, self Value) int {
	var res Value
	var closed int
	/* This gets the derived attribute, which is *not* __IOBase_closed
	   in most cases! */
	closed = PyObject_GetOptionalAttr(ts, self, _Py_ID.closed.value(), &res)
	if closed > 0 {
		closed = PyObject_IsTrue(ts, res)
		if closed > 0 {
			PyErr_SetString(ts, PyExc_ValueError, "I/O operation on closed file.")
			return -1
		}
	}
	return closed
}

// _PyIOBase_check_closed raises ValueError when self.closed is true; it
// returns None, or NULL with the exception set.
func _PyIOBase_check_closed(ts *ThreadState, self, args Value) Value {
	if iobase_check_closed(ts, self) != 0 {
		return NULL
	}
	return Py_None
}

func iobase_check_seekable(ts *ThreadState, self, args Value) Value {
	state := find_io_state_by_def(ts, Py_TYPE(self))
	return _PyIOBase_check_seekable(ts, state, self, args)
}

func iobase_check_readable(ts *ThreadState, self, args Value) Value {
	state := find_io_state_by_def(ts, Py_TYPE(self))
	return _PyIOBase_check_readable(ts, state, self, args)
}

func iobase_check_writable(ts *ThreadState, self, args Value) Value {
	state := find_io_state_by_def(ts, Py_TYPE(self))
	return _PyIOBase_check_writable(ts, state, self, args)
}

// _PyIOBase_cannot_pickle raises the TypeError of pickling self, an
// object of an io type that cannot be pickled (the __getstate__ of those
// types; orochi: a METH_NOARGS function without C's args parameter).
func _PyIOBase_cannot_pickle(ts *ThreadState, self Value) Value {
	PyErr_Format(ts, PyExc_TypeError,
		"cannot pickle '%.100s' instances", _PyType_Name(Py_TYPE(self)))
	return NULL
}

/* XXX: IOBase thinks it has to maintain its own internal state in
   `__IOBase_closed` and call flush() by itself, but it is redundant with
   whatever behaviour a non-trivial derived class will implement. */

/*[clinic input]
_io._IOBase.close

Flush and close the IO object.

This method has no effect if the file is already closed.
[clinic start generated code]*/

func _io__IOBase_close(ts *ThreadState, self Value) Value {
	return _io__IOBase_close_impl(ts, self)
}

func _io__IOBase_close_impl(ts *ThreadState, self Value) Value {
	var rc1, rc2 int
	closed := iobase_is_closed(ts, self)

	if closed < 0 {
		return NULL
	}
	if closed != 0 {
		return Py_None
	}

	rc1 = _PyFile_Flush(ts, self)
	exc := PyErr_GetRaisedException(ts)
	rc2 = PyObject_SetAttr(ts, self, _Py_ID.__IOBase_closed.value(), Py_True)
	_PyErr_ChainExceptions1(ts, exc)
	if rc1 < 0 || rc2 < 0 {
		return NULL
	}
	// orochi: the finalizer has nothing left to do (iobase_finalize), unless
	// the type has a `closed` of its own or sees the look-up of it.
	tp := Py_TYPE(self)
	if Is(_PyType_Lookup(ts, tp, _Py_ID.closed), _PyType_Lookup(ts, &PyIOBase_Type, _Py_ID.closed)) &&
		Is(_PyType_Lookup(ts, tp, _Py_ID.__getattribute__), _PyType_Lookup(ts, &PyBaseObject_Type, _Py_ID.__getattribute__)) {
		finalizerRelease(self, iobase_finalize)
	}

	return Py_None
}

/* Finalization and garbage collection support */

func iobase_finalize(ts *ThreadState, self Value) {
	var res Value
	var closed int

	/* Save the current exception, if any. */
	exc := PyErr_GetRaisedException(ts)

	/* If `closed` doesn't exist or can't be evaluated as bool, then the
	   object is probably in an unusable state, so ignore. */
	if PyObject_GetOptionalAttr(ts, self, _Py_ID.closed.value(), &res) <= 0 {
		PyErr_Clear(ts)
		closed = -1
	} else {
		closed = PyObject_IsTrue(ts, res)
		if closed == -1 {
			PyErr_Clear(ts)
		}
	}
	if closed == 0 {
		/* Signal close() that it was called as part of the object
		   finalization process. */
		if PyObject_SetAttr(ts, self, _Py_ID._finalizing.value(), Py_True) != 0 {
			PyErr_Clear(ts)
		}
		res = PyObject_CallMethodNoArgs(ts, self, _Py_ID.close.value())
		if res.IsNULL() {
			// orochi: finalizerUnraisable (finalize_messages.go).
			finalizerUnraisable(ts, "Exception ignored "+
				"while finalizing file %R", self)
		}
	}

	/* Restore the saved exception. */
	PyErr_SetRaisedException(ts, exc)
}

/* Inquiry methods */

/*[clinic input]
_io._IOBase.seekable

Return whether object supports random access.

If False, seek(), tell() and truncate() will raise OSError.
This method may need to do a test seek().
[clinic start generated code]*/

func _io__IOBase_seekable(ts *ThreadState, self Value) Value {
	return _io__IOBase_seekable_impl(ts, self)
}

func _io__IOBase_seekable_impl(ts *ThreadState, self Value) Value {
	return Py_False
}

// _PyIOBase_check_seekable raises UnsupportedOperation unless
// self.seekable() returns True; it returns the result, or NULL with the
// exception set. args is NULL or Py_True (C's caller then drops the
// result).
func _PyIOBase_check_seekable(ts *ThreadState, state *_PyIO_State, self, args Value) Value {
	res := PyObject_CallMethodNoArgs(ts, self, _Py_ID.seekable.value())
	if res.IsNULL() {
		return NULL
	}
	if !Is(res, Py_True) {
		iobase_unsupported(ts, state, "File or stream is not seekable.")
		return NULL
	}
	return res
}

/*[clinic input]
_io._IOBase.readable

Return whether object was opened for reading.

If False, read() will raise OSError.
[clinic start generated code]*/

func _io__IOBase_readable(ts *ThreadState, self Value) Value {
	return _io__IOBase_readable_impl(ts, self)
}

func _io__IOBase_readable_impl(ts *ThreadState, self Value) Value {
	return Py_False
}

/* May be called with any object */

// _PyIOBase_check_readable is _PyIOBase_check_seekable for readable().
func _PyIOBase_check_readable(ts *ThreadState, state *_PyIO_State, self, args Value) Value {
	res := PyObject_CallMethodNoArgs(ts, self, _Py_ID.readable.value())
	if res.IsNULL() {
		return NULL
	}
	if !Is(res, Py_True) {
		iobase_unsupported(ts, state, "File or stream is not readable.")
		return NULL
	}
	return res
}

/*[clinic input]
_io._IOBase.writable

Return whether object was opened for writing.

If False, write() will raise OSError.
[clinic start generated code]*/

func _io__IOBase_writable(ts *ThreadState, self Value) Value {
	return _io__IOBase_writable_impl(ts, self)
}

func _io__IOBase_writable_impl(ts *ThreadState, self Value) Value {
	return Py_False
}

/* May be called with any object */

// _PyIOBase_check_writable is _PyIOBase_check_seekable for writable().
func _PyIOBase_check_writable(ts *ThreadState, state *_PyIO_State, self, args Value) Value {
	res := PyObject_CallMethodNoArgs(ts, self, _Py_ID.writable.value())
	if res.IsNULL() {
		return NULL
	}
	if !Is(res, Py_True) {
		iobase_unsupported(ts, state, "File or stream is not writable.")
		return NULL
	}
	return res
}

/* Context manager */

func iobase_enter(ts *ThreadState, self, args Value) Value {
	if iobase_check_closed(ts, self) != 0 {
		return NULL
	}

	return self
}

func iobase_exit(ts *ThreadState, self Value, args *TupleObject) Value {
	return PyObject_CallMethodNoArgs(ts, self, _Py_ID.close.value())
}

/* Lower-level APIs */

/* XXX Should these be present even if unimplemented? */

/*[clinic input]
_io._IOBase.fileno
    cls: defining_class
    /

Return underlying file descriptor if one exists.

Raise OSError if the IO object does not use a file descriptor.
[clinic start generated code]*/

func _io__IOBase_fileno(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "fileno() takes no arguments")
		return NULL
	}
	return _io__IOBase_fileno_impl(ts, self, cls)
}

func _io__IOBase_fileno_impl(ts *ThreadState, self Value, cls *TypeObject) Value {
	state := get_io_state_by_cls(ts, cls)
	return iobase_unsupported(ts, state, "fileno")
}

/*[clinic input]
_io._IOBase.isatty

Return whether this is an 'interactive' stream.

Return False if it can't be determined.
[clinic start generated code]*/

func _io__IOBase_isatty(ts *ThreadState, self Value) Value {
	return _io__IOBase_isatty_impl(ts, self)
}

func _io__IOBase_isatty_impl(ts *ThreadState, self Value) Value {
	if iobase_check_closed(ts, self) != 0 {
		return NULL
	}
	return Py_False
}

/* Readline(s) and writelines */

/*[clinic input]
_io._IOBase.readline
    size as limit: Py_ssize_t(accept={int, NoneType}) = -1
    /

Read and return a line from the stream.

If size is specified, at most size bytes will be read.

The line terminator is always b'\n' for binary files; for text
files, the newlines argument to open can be used to select the line
terminator(s) recognized.
[clinic start generated code]*/

func _io__IOBase_readline(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	limit := -1

	if !_PyArg_CheckPositional(ts, "readline", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	if _Py_convert_optional_to_ssize_t(ts, args[0], &limit) == 0 {
		return NULL
	}
skip_optional:
	return _io__IOBase_readline_impl(ts, self, limit)
}

func _io__IOBase_readline_impl(ts *ThreadState, self Value, limit int) Value {
	/* For backwards compatibility, a (slowish) readline(). */

	var peek, buffer, result Value
	old_size := -1

	if PyObject_GetOptionalAttr(ts, self, _Py_ID.peek.value(), &peek) < 0 {
		return NULL
	}

	buffer = PyByteArray_FromStringAndSize(ts, nil, 0)
	if buffer.IsNULL() {
		return NULL
	}

	for limit < 0 || PyByteArray_GET_SIZE(buffer) < limit {
		nreadahead := 1
		var b Value

		// orochi: as in readall below.
		if _PyIter_CheckBounds(ts, 1) != 0 {
			goto fail
		}

		if !peek.IsNULL() {
			readahead := PyObject_CallOneArg(ts, peek, _PyLong_GetOne())
			if readahead.IsNULL() {
				/* NOTE: PyErr_SetFromErrno() calls PyErr_CheckSignals()
				   when EINTR occurs so we needn't do it ourselves. */
				if _PyIO_trap_eintr(ts) != 0 {
					continue
				}
				goto fail
			}
			if !PyBytes_Check(readahead) {
				PyErr_Format(ts, PyExc_OSError,
					"peek() should have returned a bytes object, "+
						"not '%.200s'", Py_TYPE(readahead).TpName)
				goto fail
			}
			if PyBytes_GET_SIZE(readahead) > 0 {
				n := 0
				buf := PyBytes_AS_STRING(readahead)
				if limit >= 0 {
					for {
						if n >= PyBytes_GET_SIZE(readahead) || n >= limit {
							break
						}
						n++
						if buf[n-1] == '\n' {
							break
						}
					}
				} else {
					for {
						if n >= PyBytes_GET_SIZE(readahead) {
							break
						}
						n++
						if buf[n-1] == '\n' {
							break
						}
					}
				}
				nreadahead = n
			}
		}

		// orochi: _PyObject_CallMethod(self, "read", "n", nreadahead)
		// builds the arguments from its format.
		b = PyObject_CallMethodOneArg(ts, self, _Py_ID.read.value(), PyLong_FromSsize_t(nreadahead))
		if b.IsNULL() {
			/* NOTE: PyErr_SetFromErrno() calls PyErr_CheckSignals()
			   when EINTR occurs so we needn't do it ourselves. */
			if _PyIO_trap_eintr(ts) != 0 {
				continue
			}
			goto fail
		}
		if !PyBytes_Check(b) {
			PyErr_Format(ts, PyExc_OSError,
				"read() should have returned a bytes object, "+
					"not '%.200s'", Py_TYPE(b).TpName)
			goto fail
		}
		if PyBytes_GET_SIZE(b) == 0 {
			break
		}

		old_size = PyByteArray_GET_SIZE(buffer)
		if PyByteArray_Resize(ts, buffer, old_size+PyBytes_GET_SIZE(b)) < 0 {
			goto fail
		}
		copy(PyByteArray_AS_STRING(buffer)[old_size:], PyBytes_AS_STRING(b))

		if PyByteArray_AS_STRING(buffer)[PyByteArray_GET_SIZE(buffer)-1] == '\n' {
			break
		}
	}

	result = PyBytes_FromStringAndSize(string(PyByteArray_AS_STRING(buffer)[:PyByteArray_GET_SIZE(buffer)]))
	return result
fail:
	return NULL
}

func iobase_iter(ts *ThreadState, self Value) Value {
	if iobase_check_closed(ts, self) != 0 {
		return NULL
	}

	return self
}

func iobase_iternext(ts *ThreadState, self Value) Value {
	// orochi: a readline that is a builtin function can go on without end,
	// and a loop of Go code over the lines has no other check.
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	line := PyObject_CallMethodNoArgs(ts, self, _Py_ID.readline.value())

	if line.IsNULL() {
		return NULL
	}

	if PyObject_Size(ts, line) <= 0 {
		/* Error or empty */
		return NULL
	}

	return line
}

/*[clinic input]
_io._IOBase.readlines
    hint: Py_ssize_t(accept={int, NoneType}) = -1
    /

Return a list of lines from the stream.

hint can be specified to control the number of lines read: no more
lines will be read if the total size (in bytes/characters) of all
lines so far exceeds hint.
[clinic start generated code]*/

func _io__IOBase_readlines(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	hint := -1

	if !_PyArg_CheckPositional(ts, "readlines", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	if _Py_convert_optional_to_ssize_t(ts, args[0], &hint) == 0 {
		return NULL
	}
skip_optional:
	return _io__IOBase_readlines_impl(ts, self, hint)
}

func _io__IOBase_readlines_impl(ts *ThreadState, self Value, hint int) Value {
	length := 0
	var result *ListObject
	var it Value

	result = PyList_New(0)

	if hint <= 0 {
		/* XXX special-casing this made sense in the Python version in order
		   to remove the bytecode interpretation overhead, but it could
		   probably be removed here. */
		ret := PyObject_CallMethodObjArgs(ts, result.value(), _Py_ID.extend.value(), self)
		if ret.IsNULL() {
			goto error
		}
		return result.value()
	}

	it = PyObject_GetIter(ts, self)
	if it.IsNULL() {
		goto error
	}

	for {
		var line_length int
		line := PyIter_Next(ts, it)
		if line.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				goto error
			} else {
				break /* StopIteration raised */
			}
		}

		if PyList_Append(ts, result.value(), line) < 0 {
			goto error
		}
		line_length = PyObject_Size(ts, line)
		if line_length < 0 {
			goto error
		}
		if line_length > hint-length {
			break
		}
		length += line_length
	}

	return result.value()

error:
	return NULL
}

/*[clinic input]
_io._IOBase.writelines
    lines: object
    /

Write a list of lines to stream.

Line separators are not added, so it is usual for each of the
lines provided to have a line separator at the end.
[clinic start generated code]*/

func _io__IOBase_writelines(ts *ThreadState, self, lines Value) Value {
	var iter, res Value

	if iobase_check_closed(ts, self) != 0 {
		return NULL
	}

	iter = PyObject_GetIter(ts, lines)
	if iter.IsNULL() {
		return NULL
	}

	for {
		line := PyIter_Next(ts, iter)
		if line.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return NULL
			} else {
				break /* Stop Iteration */
			}
		}

		res = NULL
		for {
			res = PyObject_CallMethodObjArgs(ts, self, _Py_ID.write.value(), line)
			if !(res.IsNULL() && _PyIO_trap_eintr(ts) != 0) {
				break
			}
		}
		if res.IsNULL() {
			return NULL
		}
	}
	return Py_None
}

var iobase_methods = []PyMethodDef{
	{MlName: "seek", MlMeth: methMethod(_io__IOBase_seek), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__IOBase_seek__doc__},
	{MlName: "tell", MlMeth: methNoargs(_io__IOBase_tell), MlFlags: METH_NOARGS, MlDoc: _io__IOBase_tell__doc__},
	{MlName: "truncate", MlMeth: methMethod(_io__IOBase_truncate), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__IOBase_truncate__doc__},
	{MlName: "flush", MlMeth: methNoargs(_io__IOBase_flush), MlFlags: METH_NOARGS, MlDoc: _io__IOBase_flush__doc__},
	{MlName: "close", MlMeth: methNoargs(_io__IOBase_close), MlFlags: METH_NOARGS, MlDoc: _io__IOBase_close__doc__},

	{MlName: "seekable", MlMeth: methNoargs(_io__IOBase_seekable), MlFlags: METH_NOARGS, MlDoc: _io__IOBase_seekable__doc__},
	{MlName: "readable", MlMeth: methNoargs(_io__IOBase_readable), MlFlags: METH_NOARGS, MlDoc: _io__IOBase_readable__doc__},
	{MlName: "writable", MlMeth: methNoargs(_io__IOBase_writable), MlFlags: METH_NOARGS, MlDoc: _io__IOBase_writable__doc__},

	{MlName: "_checkClosed", MlMeth: iobaseNoargs(_PyIOBase_check_closed), MlFlags: METH_NOARGS},
	{MlName: "_checkSeekable", MlMeth: iobaseNoargs(iobase_check_seekable), MlFlags: METH_NOARGS},
	{MlName: "_checkReadable", MlMeth: iobaseNoargs(iobase_check_readable), MlFlags: METH_NOARGS},
	{MlName: "_checkWritable", MlMeth: iobaseNoargs(iobase_check_writable), MlFlags: METH_NOARGS},

	{MlName: "fileno", MlMeth: methMethod(_io__IOBase_fileno), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: _io__IOBase_fileno__doc__},
	{MlName: "isatty", MlMeth: methNoargs(_io__IOBase_isatty), MlFlags: METH_NOARGS, MlDoc: _io__IOBase_isatty__doc__},

	{MlName: "__enter__", MlMeth: iobaseNoargs(iobase_enter), MlFlags: METH_NOARGS},
	{MlName: "__exit__", MlMeth: methVarargs(iobase_exit), MlFlags: METH_VARARGS},

	{MlName: "readline", MlMeth: methFastcall(_io__IOBase_readline), MlFlags: METH_FASTCALL, MlDoc: _io__IOBase_readline__doc__},
	{MlName: "readlines", MlMeth: methFastcall(_io__IOBase_readlines), MlFlags: METH_FASTCALL, MlDoc: _io__IOBase_readlines__doc__},
	{MlName: "writelines", MlMeth: methO(_io__IOBase_writelines), MlFlags: METH_O, MlDoc: _io__IOBase_writelines__doc__},
}

var iobase_getset = []PyGetSetDef{
	{Name: "__dict__", Get: PyObject_GenericGetDict},
	{Name: "closed", Get: iobase_closed_get},
}

// orochi: iobase_members, __weaklistoffset__ and __dictoffset__, are
// tp_weaklistoffset and tp_dictoffset of the static type (see init), as
// PyType_FromMetaclass makes them.

// PyIOBase_Type is _io._IOBase (C's iobase_spec).
var PyIOBase_Type TypeObject

/*
 * RawIOBase class, Inherits from IOBase.
 */

/*
 * The read() method is implemented by calling readinto(); derived classes
 * that want to support read() only need to implement readinto() as a
 * primitive operation.  In general, readinto() can be more efficient than
 * read().
 *
 * (It would be tempting to also provide an implementation of readinto() in
 * terms of read(), in case the latter is a more suitable primitive operation,
 * but that would lead to nasty recursion in case a subclass doesn't implement
 * either.)
 */

/*[clinic input]
_io._RawIOBase.read
    size as n: Py_ssize_t = -1
    /
[clinic start generated code]*/

func _io__RawIOBase_read(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	n := -1

	if !_PyArg_CheckPositional(ts, "read", nargs, 0, 1) {
		return NULL
	}
	if nargs < 1 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		n = ival
	}
skip_optional:
	return _io__RawIOBase_read_impl(ts, self, n)
}

func _io__RawIOBase_read_impl(ts *ThreadState, self Value, n int) Value {
	var b, res Value

	if n < 0 {
		return PyObject_CallMethodNoArgs(ts, self, _Py_ID.readall.value())
	}

	/* TODO: allocate a bytes object directly instead and manually construct
	   a writable memoryview pointing to it. */
	b = PyByteArray_FromStringAndSize(ts, nil, n)
	if b.IsNULL() {
		return NULL
	}

	res = PyObject_CallMethodObjArgs(ts, self, _Py_ID.readinto.value(), b)
	if res.IsNULL() || Is(res, Py_None) {
		return res
	}

	bytes_filled := PyNumber_AsSsize_t(ts, res, PyExc_ValueError)
	if bytes_filled == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if bytes_filled < 0 || bytes_filled > n {
		PyErr_Format(ts, PyExc_ValueError,
			"readinto returned %zd outside buffer size %zd",
			bytes_filled, n)
		return NULL
	}

	// orochi: C copies bytes_filled bytes from the buffer of the
	// bytearray even when readinto() made it shorter (reading past its
	// end); here the bytes past its end are zeros.
	data := make([]byte, bytes_filled)
	copy(data, PyByteArray_AsString(b))
	res = bytesFromSlice(data)
	return res
}

/*[clinic input]
_io._RawIOBase.readall

Read until EOF, using multiple read() call.
[clinic start generated code]*/

func _io__RawIOBase_readall(ts *ThreadState, self Value) Value {
	return _io__RawIOBase_readall_impl(ts, self)
}

func _io__RawIOBase_readall_impl(ts *ThreadState, self Value) Value {
	var r int
	chunks := PyList_New(0)
	var result Value

	for {
		// orochi: a read that is a builtin function can go on without end, and
		// this loop has no other check.
		if _PyIter_CheckBounds(ts, 1) != 0 {
			return NULL
		}
		// orochi: _PyObject_CallMethod(self, "read", "i",
		// DEFAULT_BUFFER_SIZE) builds the arguments from its format.
		data := PyObject_CallMethodOneArg(ts, self, _Py_ID.read.value(), MakeInt(DEFAULT_BUFFER_SIZE))
		if data.IsNULL() {
			/* NOTE: PyErr_SetFromErrno() calls PyErr_CheckSignals()
			   when EINTR occurs so we needn't do it ourselves. */
			if _PyIO_trap_eintr(ts) != 0 {
				continue
			}
			return NULL
		}
		if Is(data, Py_None) {
			if PyList_GET_SIZE(chunks) == 0 {
				return data
			}
			break
		}
		if !PyBytes_Check(data) {
			PyErr_SetString(ts, PyExc_TypeError, "read() should return bytes")
			return NULL
		}
		if PyBytes_GET_SIZE(data) == 0 {
			/* EOF */
			break
		}
		r = PyList_Append(ts, chunks.value(), data)
		if r < 0 {
			return NULL
		}
	}
	result = PyBytes_Join(ts, valueOf(emptyBytes), chunks.value())
	return result
}

func rawiobase_readinto(ts *ThreadState, self Value, args *TupleObject) Value {
	PyErr_SetNone(ts, PyExc_NotImplementedError)
	return NULL
}

func rawiobase_write(ts *ThreadState, self Value, args *TupleObject) Value {
	PyErr_SetNone(ts, PyExc_NotImplementedError)
	return NULL
}

var rawiobase_methods = []PyMethodDef{
	{MlName: "read", MlMeth: methFastcall(_io__RawIOBase_read), MlFlags: METH_FASTCALL, MlDoc: _io__RawIOBase_read__doc__},
	{MlName: "readall", MlMeth: methNoargs(_io__RawIOBase_readall), MlFlags: METH_NOARGS, MlDoc: _io__RawIOBase_readall__doc__},
	{MlName: "readinto", MlMeth: methVarargs(rawiobase_readinto), MlFlags: METH_VARARGS},
	{MlName: "write", MlMeth: methVarargs(rawiobase_write), MlFlags: METH_VARARGS},
}

// PyRawIOBase_Type is _io._RawIOBase (C's rawiobase_spec).
var PyRawIOBase_Type TypeObject

func init() {
	PyIOBase_Type = TypeObject{
		TpName:      "_io._IOBase",
		TpBasicsize: 32, // sizeof(iobase)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:            iobase_doc,
		TpIter:           iobase_iter,
		TpIternext:       iobase_iternext,
		TpMethods:        iobase_methods,
		TpGetset:         iobase_getset,
		TpFinalize:       iobase_finalize,
		TpDictoffset:     16, // offsetof(iobase, dict)
		TpWeaklistoffset: 24, // offsetof(iobase, weakreflist)
		// orochi: a heap type made from a spec inherits object's tp_new;
		// a static type whose base is object would get
		// Py_TPFLAGS_DISALLOW_INSTANTIATION instead (type_ready_set_new),
		// so the type names object_new itself (which adds __new__ to its
		// __dict__, where CPython's has none).
		TpNew:  object_new,
		layout: layoutOfWeak(unsafe.Offsetof(iobase{}.dict), func(o *iobase) **weakrefList { return &o.weakreflist }),
	}
	registerStaticType(&PyIOBase_Type)

	/* Do not set Py_TPFLAGS_HAVE_GC so that tp_traverse and tp_clear are inherited */
	PyRawIOBase_Type = TypeObject{
		TpName: "_io._RawIOBase",
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE,
		TpDoc:     rawiobase_doc,
		TpMethods: rawiobase_methods,
		TpBase:    &PyIOBase_Type,
	}
	registerStaticType(&PyRawIOBase_Type)

	// orochi: the io objects are finalized (closed) when Go frees them
	// and at the interpreter's exit (finalize.go).
	registerFinalizerKind(iobase_finalize, finIO)
}

/* --- The documentation (Modules/_io/iobase.c, clinic) ---------------- */

const iobase_doc = "The abstract base class for all I/O classes.\n" +
	"\n" +
	"This class provides dummy implementations for many methods that\n" +
	"derived classes can override selectively; the default implementations\n" +
	"represent a file that cannot be read, written or seeked.\n" +
	"\n" +
	"Even though IOBase does not declare read, readinto, or write because\n" +
	"their signatures will vary, implementations and clients should\n" +
	"consider those methods part of the interface. Also, implementations\n" +
	"may raise UnsupportedOperation when operations they do not support are\n" +
	"called.\n" +
	"\n" +
	"The basic type used for binary data read from or written to a file is\n" +
	"bytes. Other bytes-like objects are accepted as method arguments too.\n" +
	"In some cases (such as readinto), a writable object is required. Text\n" +
	"I/O classes work with str data.\n" +
	"\n" +
	"Note that calling any method (except additional calls to close(),\n" +
	"which are ignored) on a closed stream should raise a ValueError.\n" +
	"\n" +
	"IOBase (and its subclasses) support the iterator protocol, meaning\n" +
	"that an IOBase object can be iterated over yielding the lines in a\n" +
	"stream.\n" +
	"\n" +
	"IOBase also supports the :keyword:`with` statement. In this example,\n" +
	"fp is closed after the suite of the with statement is complete:\n" +
	"\n" +
	"with open('spam.txt', 'r') as fp:\n" +
	"    fp.write('Spam and eggs!')\n"

const rawiobase_doc = "Base class for raw binary I/O."

const _io__IOBase_seek__doc__ = "seek($self, offset, whence=os.SEEK_SET, /)\n" +
	"--\n" +
	"\n" +
	"Change the stream position to the given byte offset.\n" +
	"\n" +
	"  offset\n" +
	"    The stream position, relative to 'whence'.\n" +
	"  whence\n" +
	"    The relative position to seek from.\n" +
	"\n" +
	"The offset is interpreted relative to the position indicated by\n" +
	"whence.  Values for whence are:\n" +
	"\n" +
	"* os.SEEK_SET or 0 -- start of stream (the default); offset should\n" +
	"  be zero or positive\n" +
	"* os.SEEK_CUR or 1 -- current stream position; offset may be\n" +
	"  negative\n" +
	"* os.SEEK_END or 2 -- end of stream; offset is usually negative\n" +
	"\n" +
	"Return the new absolute position."

const _io__IOBase_tell__doc__ = "tell($self, /)\n" +
	"--\n" +
	"\n" +
	"Return current stream position."

const _io__IOBase_truncate__doc__ = "truncate($self, size=None, /)\n" +
	"--\n" +
	"\n" +
	"Truncate file to size bytes.\n" +
	"\n" +
	"File pointer is left unchanged.  Size defaults to the current IO\n" +
	"position as reported by tell().  Return the new size."

const _io__IOBase_flush__doc__ = "flush($self, /)\n" +
	"--\n" +
	"\n" +
	"Flush write buffers, if applicable.\n" +
	"\n" +
	"This is not implemented for read-only and non-blocking streams."

const _io__IOBase_close__doc__ = "close($self, /)\n" +
	"--\n" +
	"\n" +
	"Flush and close the IO object.\n" +
	"\n" +
	"This method has no effect if the file is already closed."

const _io__IOBase_seekable__doc__ = "seekable($self, /)\n" +
	"--\n" +
	"\n" +
	"Return whether object supports random access.\n" +
	"\n" +
	"If False, seek(), tell() and truncate() will raise OSError.\n" +
	"This method may need to do a test seek()."

const _io__IOBase_readable__doc__ = "readable($self, /)\n" +
	"--\n" +
	"\n" +
	"Return whether object was opened for reading.\n" +
	"\n" +
	"If False, read() will raise OSError."

const _io__IOBase_writable__doc__ = "writable($self, /)\n" +
	"--\n" +
	"\n" +
	"Return whether object was opened for writing.\n" +
	"\n" +
	"If False, write() will raise OSError."

const _io__IOBase_fileno__doc__ = "fileno($self, /)\n" +
	"--\n" +
	"\n" +
	"Return underlying file descriptor if one exists.\n" +
	"\n" +
	"Raise OSError if the IO object does not use a file descriptor."

const _io__IOBase_isatty__doc__ = "isatty($self, /)\n" +
	"--\n" +
	"\n" +
	"Return whether this is an 'interactive' stream.\n" +
	"\n" +
	"Return False if it can't be determined."

const _io__IOBase_readline__doc__ = "readline($self, size=-1, /)\n" +
	"--\n" +
	"\n" +
	"Read and return a line from the stream.\n" +
	"\n" +
	"If size is specified, at most size bytes will be read.\n" +
	"\n" +
	"The line terminator is always b'\\n' for binary files; for text\n" +
	"files, the newlines argument to open can be used to select the line\n" +
	"terminator(s) recognized."

const _io__IOBase_readlines__doc__ = "readlines($self, hint=-1, /)\n" +
	"--\n" +
	"\n" +
	"Return a list of lines from the stream.\n" +
	"\n" +
	"hint can be specified to control the number of lines read: no more\n" +
	"lines will be read if the total size (in bytes/characters) of all\n" +
	"lines so far exceeds hint."

const _io__IOBase_writelines__doc__ = "writelines($self, lines, /)\n" +
	"--\n" +
	"\n" +
	"Write a list of lines to stream.\n" +
	"\n" +
	"Line separators are not added, so it is usual for each of the\n" +
	"lines provided to have a line separator at the end."

const _io__RawIOBase_read__doc__ = "read($self, size=-1, /)\n" +
	"--\n" +
	"\n"

const _io__RawIOBase_readall__doc__ = "readall($self, /)\n" +
	"--\n" +
	"\n" +
	"Read until EOF, using multiple read() call."
