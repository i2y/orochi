// Translates Objects/exceptions.c of CPython 3.15.3: BaseException and the
// built-in exception hierarchy.
//
// orochi: MemoryError's preallocated instances are left out (Go cannot
// recover from running out of memory).

package vm

import "unsafe"

// BaseExceptionObject is an exception: CPython's PyBaseExceptionObject.
type BaseExceptionObject struct {
	Object
	dict            *DictObject
	args            *TupleObject
	notes           Value
	traceback       Value
	context         Value
	cause           Value
	suppressContext bool
}

// asBaseException returns the exception v refers to.
func asBaseException(v Value) *BaseExceptionObject { return cast[BaseExceptionObject](v.O) }

// PyExceptionInstance_Check reports whether v is an exception.
func PyExceptionInstance_Check(v Value) bool {
	return PyType_FastSubclass(Py_TYPE(v), Py_TPFLAGS_BASE_EXC_SUBCLASS)
}

// PyExceptionClass_Check reports whether v is an exception class.
func PyExceptionClass_Check(v Value) bool {
	return PyType_Check(v) && PyType_FastSubclass(asType(v), Py_TPFLAGS_BASE_EXC_SUBCLASS)
}

// PyExceptionClass_Name returns the tp_name of the exception class ob.
func PyExceptionClass_Name(ob Value) string { return asType(ob).TpName }

// exceptionLayout is the layout of instances of exceptions whose struct is
// T, which starts with BaseExceptionObject.
func exceptionLayout[T any]() *layout {
	return layoutOf[T](unsafe.Offsetof(BaseExceptionObject{}.dict))
}

// objectMember returns a member of type _Py_T_OBJECT: field gives the
// field of the instance; NULL reads as None and deleting stores NULL.
func objectMember[T any](name string, field func(*T) *Value, doc string) PyMemberDef {
	return PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			v := *field(cast[T](obj.O))
			if v.IsNULL() {
				return Py_None
			}
			return v
		},
		Set: func(ts *ThreadState, obj, value Value) int {
			*field(cast[T](obj.O)) = value
			return 0
		},
		Doc: doc,
	}
}

// BaseException_new is BaseException.__new__.
func BaseException_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	selfv := PyType_GenericAlloc(ts, t, 0)
	if selfv.IsNULL() {
		return NULL
	}
	self := asBaseException(selfv)
	// the dict is created on the fly in PyObject_GenericSetAttr
	if args != nil {
		self.args = args
		return selfv
	}
	self.args = emptyTuple
	return selfv
}

// BaseException_init is BaseException.__init__.
func BaseException_init(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) int {
	if !_PyArg_NoKeywords(ts, Py_TYPE(op).TpName, kwds) {
		return -1
	}
	asBaseException(op).args = args
	return 0
}

// BaseException_vectorcall makes an exception of a type whose __new__ and
// __init__ are BaseException's.
func BaseException_vectorcall(ts *ThreadState, typeObj Value, args []Value, kwnames *TupleObject) Value {
	t := asType(typeObj)
	if !_PyArg_NoKwnames(ts, t.TpName, kwnames) {
		return NULL
	}
	selfv := PyType_GenericAlloc(ts, t, 0)
	if selfv.IsNULL() {
		return NULL
	}
	// The dict is created on the fly in PyObject_GenericSetAttr()
	asBaseException(selfv).args = _PyTuple_FromArray(args)
	return selfv
}

// BaseException_str is str(exc).
func BaseException_str(ts *ThreadState, op Value) Value {
	self := asBaseException(op)
	switch len(self.args.ObItem) {
	case 0:
		return unicode_empty.value()
	case 1:
		return PyObject_Str(ts, self.args.ObItem[0])
	}
	return PyObject_Str(ts, self.args.value())
}

// BaseException_repr is repr(exc).
func BaseException_repr(ts *ThreadState, op Value) Value {
	self := asBaseException(op)
	name := _PyType_Name(Py_TYPE(op))
	if len(self.args.ObItem) == 1 {
		return PyUnicode_FromFormat(ts, "%s(%R)", name, self.args.ObItem[0])
	}
	return PyUnicode_FromFormat(ts, "%s%R", name, self.args.value())
}

// BaseException___reduce__ is BaseException.__reduce__.
func BaseException___reduce__(ts *ThreadState, op Value) Value {
	self := asBaseException(op)
	if self.args != nil && self.dict != nil {
		return PyTuple_Pack(typeValue(Py_TYPE(op)), self.args.value(), self.dict.value())
	}
	return PyTuple_Pack(typeValue(Py_TYPE(op)), self.args.value())
}

// BaseException___setstate__ is BaseException.__setstate__: the items of
// the dict state become attributes.
func BaseException___setstate__(ts *ThreadState, self, state Value) Value {
	if !Is(state, Py_None) {
		if !PyDict_Check(state) {
			PyErr_SetString(ts, PyExc_TypeError, "state is not a dictionary")
			return NULL
		}
		i := 0
		var dKey, dValue Value
		for PyDict_Next(state, &i, &dKey, &dValue) {
			if PyObject_SetAttr(ts, self, dKey, dValue) < 0 {
				return NULL
			}
		}
	}
	return Py_None
}

// BaseException_with_traceback sets self.__traceback__ to tb and returns
// self.
func BaseException_with_traceback(ts *ThreadState, self, tb Value) Value {
	if BaseException___traceback___set(ts, self, tb, nil) < 0 {
		return NULL
	}
	return self
}

// BaseException_add_note adds a note to the exception.
func BaseException_add_note(ts *ThreadState, self, note Value) Value {
	if !PyUnicode_Check(note) {
		_PyArg_BadArgument(ts, "add_note", "argument", "str", note)
		return NULL
	}
	var notes Value
	if PyObject_GetOptionalAttr(ts, self, _Py_ID.__notes__.value(), &notes) < 0 {
		return NULL
	}
	if notes.IsNULL() {
		notes = PyList_New(0).value()
		if PyObject_SetAttr(ts, self, _Py_ID.__notes__.value(), notes) < 0 {
			return NULL
		}
	} else if !PyList_Check(notes) {
		PyErr_SetString(ts, PyExc_TypeError, "Cannot add note: __notes__ is not a list")
		return NULL
	}
	if PyList_Append(ts, notes, note) < 0 {
		return NULL
	}
	return Py_None
}

func BaseException_args_get(ts *ThreadState, self Value, closure any) Value {
	args := asBaseException(self).args
	if args == nil {
		return Py_None
	}
	return args.value()
}

func BaseException_args_set(ts *ThreadState, self, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "args may not be deleted")
		return -1
	}
	seq := PySequence_Tuple(ts, value)
	if seq.IsNULL() {
		return -1
	}
	asBaseException(self).args = asTuple(seq)
	return 0
}

func BaseException___traceback___get(ts *ThreadState, self Value, closure any) Value {
	tb := asBaseException(self).traceback
	if tb.IsNULL() {
		return Py_None
	}
	return tb
}

func BaseException___traceback___set(ts *ThreadState, self, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "__traceback__ may not be deleted")
		return -1
	}
	if PyTraceBack_Check(value) {
		asBaseException(self).traceback = value
	} else if Is(value, Py_None) {
		asBaseException(self).traceback = NULL
	} else {
		PyErr_SetString(ts, PyExc_TypeError, "__traceback__ must be a traceback or None")
		return -1
	}
	return 0
}

func BaseException___context___get(ts *ThreadState, self Value, closure any) Value {
	ctx := asBaseException(self).context
	if ctx.IsNULL() {
		return Py_None
	}
	return ctx
}

func BaseException___context___set(ts *ThreadState, self, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "__context__ may not be deleted")
		return -1
	} else if Is(value, Py_None) {
		value = NULL
	} else if !PyExceptionInstance_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "exception context must be None or derive from BaseException")
		return -1
	}
	asBaseException(self).context = value
	return 0
}

func BaseException___cause___get(ts *ThreadState, self Value, closure any) Value {
	cause := asBaseException(self).cause
	if cause.IsNULL() {
		return Py_None
	}
	return cause
}

func BaseException___cause___set(ts *ThreadState, self, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "__cause__ may not be deleted")
		return -1
	} else if Is(value, Py_None) {
		value = NULL
	} else if !PyExceptionInstance_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "exception cause must be None or derive from BaseException")
		return -1
	}
	PyException_SetCause(self, value)
	return 0
}

// PyException_GetTraceback returns the traceback of self, or NULL.
func PyException_GetTraceback(self Value) Value { return asBaseException(self).traceback }

// PyException_SetTraceback sets the traceback of self.
func PyException_SetTraceback(ts *ThreadState, self, tb Value) int {
	return BaseException___traceback___set(ts, self, tb, nil)
}

// PyException_GetCause returns the __cause__ of self, or NULL.
func PyException_GetCause(self Value) Value { return asBaseException(self).cause }

// PyException_SetCause sets the __cause__ of self, which suppresses its
// context.
func PyException_SetCause(self, cause Value) {
	e := asBaseException(self)
	e.suppressContext = true
	e.cause = cause
}

// PyException_GetContext returns the __context__ of self, or NULL.
func PyException_GetContext(self Value) Value { return asBaseException(self).context }

// PyException_SetContext sets the __context__ of self.
func PyException_SetContext(self, context Value) { asBaseException(self).context = context }

// PyException_GetArgs returns the args of self.
func PyException_GetArgs(self Value) Value { return asBaseException(self).args.value() }

// PyException_SetArgs sets the args of self.
func PyException_SetArgs(self Value, args *TupleObject) { asBaseException(self).args = args }

// _PyException_AddNote adds the note to exc.
func _PyException_AddNote(ts *ThreadState, exc, note Value) int {
	if !PyExceptionInstance_Check(exc) {
		PyErr_Format(ts, PyExc_TypeError, "exc must be an exception, not '%s'", Py_TYPE(exc).TpName)
		return -1
	}
	r := BaseException_add_note(ts, exc, note)
	if r.IsNULL() {
		return -1
	}
	return 0
}

// The exception types. PyExc_X is CPython's _PyExc_X.
var (
	PyExc_BaseException_Type TypeObject
	PyExc_BaseException      = &PyExc_BaseException_Type

	PyExc_Exception, PyExc_TypeError, PyExc_StopAsyncIteration, PyExc_StopIteration,
	PyExc_GeneratorExit, PyExc_SystemExit, PyExc_BaseExceptionGroup, PyExc_KeyboardInterrupt,
	PyExc_ImportError, PyExc_ModuleNotFoundError, PyExc_ImportCycleError, PyExc_OSError, PyExc_BlockingIOError,
	PyExc_ConnectionError, PyExc_ChildProcessError, PyExc_BrokenPipeError,
	PyExc_ConnectionAbortedError, PyExc_ConnectionRefusedError, PyExc_ConnectionResetError,
	PyExc_FileExistsError, PyExc_FileNotFoundError, PyExc_IsADirectoryError,
	PyExc_NotADirectoryError, PyExc_InterruptedError, PyExc_PermissionError,
	PyExc_ProcessLookupError, PyExc_TimeoutError, PyExc_EOFError, PyExc_RuntimeError,
	PyExc_RecursionError, PyExc_PythonFinalizationError, PyExc_NotImplementedError,
	PyExc_NameError, PyExc_UnboundLocalError, PyExc_AttributeError, PyExc_SyntaxError,
	PyExc_IndentationError, PyExc_TabError, PyExc_IncompleteInputError, PyExc_LookupError,
	PyExc_IndexError, PyExc_KeyError, PyExc_ValueError, PyExc_UnicodeError,
	PyExc_UnicodeEncodeError, PyExc_UnicodeDecodeError, PyExc_UnicodeTranslateError,
	PyExc_AssertionError, PyExc_ArithmeticError, PyExc_FloatingPointError,
	PyExc_OverflowError, PyExc_ZeroDivisionError, PyExc_SystemError, PyExc_ReferenceError,
	PyExc_MemoryError, PyExc_BufferError, PyExc_Warning, PyExc_UserWarning,
	PyExc_DeprecationWarning, PyExc_PendingDeprecationWarning, PyExc_SyntaxWarning,
	PyExc_RuntimeWarning, PyExc_FutureWarning, PyExc_ImportWarning, PyExc_UnicodeWarning,
	PyExc_BytesWarning, PyExc_EncodingWarning, PyExc_ResourceWarning *TypeObject
)

// exceptionType returns a static exception type of the struct of base's
// instances (SimpleExtendsException and MiddlingExtendsException): its
// slots are inherited, and __new__ and __init__ are base's unless given.
func exceptionType(base *TypeObject, name, doc string) *TypeObject {
	return &TypeObject{
		Object:       Object{ObType: &PyType_Type},
		TpName:       name,
		TpBasicsize:  base.TpBasicsize,
		TpFlags:      Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
		TpDoc:        doc,
		TpBase:       base,
		TpDictoffset: base.TpDictoffset,
		TpInit:       base.TpInit,
		TpNew:        base.TpNew,
		layout:       base.layout,
	}
}

// simpleException is SimpleExtendsException: a type with BaseException's
// struct, __new__ and __init__.
func simpleException(base *TypeObject, name, doc string) *TypeObject {
	t := exceptionType(base, name, doc)
	t.TpBasicsize = PyExc_BaseException_Type.TpBasicsize
	t.TpInit = BaseException_init
	t.TpNew = BaseException_new
	return t
}

// complexException is ComplexExtendsException: a type with a struct of its
// own.
func complexException(base *TypeObject, name string, basicsize int, l *layout, init initproc, new_ newfunc,
	methods []PyMethodDef, members []PyMemberDef, getset []PyGetSetDef, str, repr reprfunc, doc string) *TypeObject {
	t := exceptionType(base, name, doc)
	t.TpBasicsize = basicsize
	t.layout = l
	t.TpInit = init
	t.TpNew = new_
	t.TpMethods = methods
	t.TpMembers = members
	t.TpGetset = getset
	t.TpStr = str
	t.TpRepr = repr
	return t
}

// PyStopIterationObject is a StopIteration.
type PyStopIterationObject struct {
	BaseExceptionObject
	value Value
}

func StopIteration_init(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) int {
	if BaseException_init(ts, op, args, kwds) == -1 {
		return -1
	}
	value := Py_None
	if len(args.ObItem) > 0 {
		value = args.ObItem[0]
	}
	cast[PyStopIterationObject](op.O).value = value
	return 0
}

// PySystemExitObject is a SystemExit.
type PySystemExitObject struct {
	BaseExceptionObject
	code Value
}

func SystemExit_init(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) int {
	if BaseException_init(ts, op, args, kwds) == -1 {
		return -1
	}
	self := cast[PySystemExitObject](op.O)
	switch size := len(args.ObItem); {
	case size == 0:
	case size == 1:
		self.code = args.ObItem[0]
	default:
		self.code = args.value()
	}
	return 0
}

// PyBaseExceptionGroupObject is a BaseExceptionGroup.
type PyBaseExceptionGroupObject struct {
	BaseExceptionObject
	msg     Value
	excs    Value
	excsStr Value
}

func BaseExceptionGroup_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	excGroup := ts.interp.excState.PyExc_ExceptionGroup
	var message, exceptions, exceptionsStr Value
	if !PyArg_ParseTuple(ts, args, "UO:BaseExceptionGroup.__new__", &message, &exceptions) {
		return NULL
	}
	if !PySequence_Check(exceptions) {
		PyErr_SetString(ts, PyExc_TypeError, "second argument (exceptions) must be a sequence")
		return NULL
	}
	// Save initial exceptions sequence as a string in case sequence is
	// mutated
	if !PyList_Check(exceptions) && !PyTuple_Check(exceptions) {
		exceptionsStr = PyObject_Repr(ts, exceptions)
		if exceptionsStr.IsNULL() {
			return NULL
		}
	}
	exceptions = PySequence_Tuple(ts, exceptions)
	if exceptions.IsNULL() {
		return NULL
	}
	excs := asTuple(exceptions)
	if len(excs.ObItem) == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "second argument (exceptions) must be a non-empty sequence")
		return NULL
	}
	nestedBaseExceptions := false
	for i, exc := range excs.ObItem {
		if !PyExceptionInstance_Check(exc) {
			return PyErr_Format(ts, PyExc_ValueError, "Item %zd of second argument (exceptions) is not an exception", i)
		}
		isNonbaseException := PyObject_IsInstance(ts, exc, typeValue(PyExc_Exception))
		if isNonbaseException < 0 {
			return NULL
		} else if isNonbaseException == 0 {
			nestedBaseExceptions = true
		}
	}
	cls := t
	if cls == excGroup {
		if nestedBaseExceptions {
			PyErr_SetString(ts, PyExc_TypeError, "Cannot nest BaseExceptions in an ExceptionGroup")
			return NULL
		}
	} else if cls == PyExc_BaseExceptionGroup {
		if !nestedBaseExceptions {
			// All nested exceptions are Exception subclasses, wrap them in
			// an ExceptionGroup
			cls = excGroup
		}
	} else {
		// user-defined subclass
		if nestedBaseExceptions {
			nonbase := PyObject_IsSubclass(ts, typeValue(cls), typeValue(PyExc_Exception))
			if nonbase == -1 {
				return NULL
			} else if nonbase == 1 {
				return PyErr_Format(ts, PyExc_TypeError, "Cannot nest BaseExceptions in '%.200s'", cls.TpName)
			}
		}
	}
	if cls == nil {
		// Don't crash during interpreter shutdown
		// (PyExc_ExceptionGroup may have been cleared)
		cls = PyExc_BaseExceptionGroup
	}
	selfv := BaseException_new(ts, cls, args, kwds)
	if selfv.IsNULL() {
		return NULL
	}
	self := cast[PyBaseExceptionGroupObject](selfv.O)
	self.msg = message
	self.excs = exceptions
	self.excsStr = exceptionsStr
	return selfv
}

func BaseExceptionGroup_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	if !_PyArg_NoKeywords(ts, Py_TYPE(self).TpName, kwds) {
		return -1
	}
	return BaseException_init(ts, self, args, kwds)
}

func BaseExceptionGroup_str(ts *ThreadState, op Value) Value {
	self := cast[PyBaseExceptionGroupObject](op.O)
	numExcs := len(asTuple(self.excs).ObItem)
	s := ""
	if numExcs > 1 {
		s = "s"
	}
	return PyUnicode_FromFormat(ts, "%S (%zd sub-exception%s)", self.msg, numExcs, s)
}

func BaseExceptionGroup_repr(ts *ThreadState, op Value) Value {
	self := cast[PyBaseExceptionGroupObject](op.O)
	var exceptionsStr Value
	// Use the saved exceptions string for custom sequences.
	if !self.excsStr.IsNULL() {
		exceptionsStr = self.excsStr
	} else {
		// Older versions delegated to BaseException, inserting the current
		// value of self.args[1]; but this can be mutable and go
		// out-of-sync with self.exceptions. Instead, use self.exceptions
		// for accuracy, making it look like self.args[1] for backwards
		// compatibility.
		if len(self.args.ObItem) == 2 && PyList_Check(self.args.ObItem[1]) {
			exceptionsList := PySequence_List(ts, self.excs)
			if exceptionsList.IsNULL() {
				return NULL
			}
			exceptionsStr = PyObject_Repr(ts, exceptionsList)
		} else {
			exceptionsStr = PyObject_Repr(ts, self.excs)
		}
		if exceptionsStr.IsNULL() {
			return NULL
		}
	}
	name := _PyType_Name(Py_TYPE(op))
	return PyUnicode_FromFormat(ts, "%s(%R, %U)", name, self.msg, exceptionsStr)
}

// BaseExceptionGroup_derive is BaseExceptionGroup.derive.
func BaseExceptionGroup_derive(ts *ThreadState, op, excs Value) Value {
	self := cast[PyBaseExceptionGroupObject](op.O)
	return PyObject_Call(ts, typeValue(PyExc_BaseExceptionGroup), asTuple(PyTuple_Pack(self.msg, excs)), nil)
}

// PyImportErrorObject is an ImportError.
type PyImportErrorObject struct {
	BaseExceptionObject
	msg      Value
	name     Value
	path     Value
	nameFrom Value
}

func ImportError_init(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) int {
	if BaseException_init(ts, op, args, nil) == -1 {
		return -1
	}
	self := cast[PyImportErrorObject](op.O)
	var name, path, nameFrom Value
	if !PyArg_ParseTupleAndKeywords(ts, emptyTuple, kwds, "|$OOO:ImportError",
		[]string{"name", "path", "name_from"}, &name, &path, &nameFrom) {
		return -1
	}
	self.name, self.path, self.nameFrom = name, path, nameFrom
	self.msg = NULL
	if len(args.ObItem) == 1 {
		self.msg = args.ObItem[0]
	}
	return 0
}

func ImportError_str(ts *ThreadState, op Value) Value {
	self := cast[PyImportErrorObject](op.O)
	if !self.msg.IsNULL() && PyUnicode_CheckExact(self.msg) {
		return self.msg
	}
	return BaseException_str(ts, op)
}

// ImportError_repr is repr(ImportError): the repr of BaseException, with
// name=%R and path=%R of the attributes that are set inside the
// parentheses.
func ImportError_repr(ts *ThreadState, self Value) Value {
	exc := cast[PyImportErrorObject](self.O)
	hasargs := len(asBaseException(self).args.ObItem) != 0
	if exc.name.IsNULL() && exc.path.IsNULL() {
		return BaseException_repr(ts, self)
	}
	writer := PyUnicodeWriter_Create(ts, 0)
	if writer == nil {
		return NULL
	}
	r := BaseException_repr(ts, self)
	if r.IsNULL() {
		goto error
	}
	if PyUnicodeWriter_WriteSubstring(ts, writer, r, 0, PyUnicode_GET_LENGTH(asStr(r))-1) < 0 {
		goto error
	}
	if !exc.name.IsNULL() {
		if hasargs {
			if PyUnicodeWriter_WriteASCII(ts, writer, ", ") < 0 {
				goto error
			}
		}
		if PyUnicodeWriter_WriteASCII(ts, writer, "name=") < 0 ||
			PyUnicodeWriter_WriteRepr(ts, writer, exc.name) < 0 {
			goto error
		}
		hasargs = true
	}
	if !exc.path.IsNULL() {
		if hasargs {
			if PyUnicodeWriter_WriteASCII(ts, writer, ", ") < 0 {
				goto error
			}
		}
		if PyUnicodeWriter_WriteASCII(ts, writer, "path=") < 0 ||
			PyUnicodeWriter_WriteRepr(ts, writer, exc.path) < 0 {
			goto error
		}
	}

	if PyUnicodeWriter_WriteChar(ts, writer, ')') < 0 {
		goto error
	}

	return PyUnicodeWriter_Finish(ts, writer)

error:
	PyUnicodeWriter_Discard(writer)
	return NULL
}

func ImportError_getstate(ts *ThreadState, op Value) Value {
	self := cast[PyImportErrorObject](op.O)
	var dict Value
	if self.dict != nil {
		dict = self.dict.value()
	}
	if !self.name.IsNULL() || !self.path.IsNULL() || !self.nameFrom.IsNULL() {
		if !dict.IsNULL() {
			dict = PyDict_Copy(ts, dict)
		} else {
			dict = PyDict_New()
		}
		if dict.IsNULL() {
			return NULL
		}
		if !self.name.IsNULL() && PyDict_SetItem(ts, dict, _Py_ID.name.value(), self.name) < 0 {
			return NULL
		}
		if !self.path.IsNULL() && PyDict_SetItem(ts, dict, _Py_ID.path.value(), self.path) < 0 {
			return NULL
		}
		if !self.nameFrom.IsNULL() && PyDict_SetItem(ts, dict, _Py_ID.name_from.value(), self.nameFrom) < 0 {
			return NULL
		}
		return dict
	} else if !dict.IsNULL() {
		return dict
	}
	return Py_None
}

// ImportError_reduce is ImportError.__reduce__.
func ImportError_reduce(ts *ThreadState, self Value) Value {
	state := ImportError_getstate(ts, self)
	if state.IsNULL() {
		return NULL
	}
	exc := asBaseException(self)
	if Is(state, Py_None) {
		return PyTuple_Pack(typeValue(Py_TYPE(self)), exc.args.value())
	}
	return PyTuple_Pack(typeValue(Py_TYPE(self)), exc.args.value(), state)
}

// PyOSErrorObject is an OSError.
type PyOSErrorObject struct {
	BaseExceptionObject
	myerrno   Value
	strerror  Value
	filename  Value
	filename2 Value
	written   int // only for BlockingIOError, -1 otherwise
}

// oserror_parse_args unpacks the arguments of OSError. orochi: winerror
// is parsed so OSError has a consistent signature, and ignored, as on
// non-Windows platforms.
func oserror_parse_args(ts *ThreadState, pArgs **TupleObject, myerrno, strerror, filename, filename2 *Value) int {
	args := *pArgs
	nargs := len(args.ObItem)
	var winerror Value
	if nargs >= 2 && nargs <= 5 {
		if !PyArg_UnpackTuple(ts, args, "OSError", 2, 5, myerrno, strerror, filename, &winerror, filename2) {
			return -1
		}
	}
	return 0
}

func oserror_init(ts *ThreadState, self *PyOSErrorObject, pArgs **TupleObject, myerrno, strerror, filename, filename2 Value) int {
	args := *pArgs
	nargs := len(args.ObItem)
	// self->filename will remain Py_None otherwise
	if !filename.IsNULL() && !Is(filename, Py_None) {
		if self.ObType == PyExc_BlockingIOError && PyNumber_Check(filename) {
			// BlockingIOError's 3rd argument can be the number of
			// characters written.
			self.written = PyNumber_AsSsize_t(ts, filename, PyExc_ValueError)
			if self.written == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
		} else {
			self.filename = filename
			if !filename2.IsNULL() && !Is(filename2, Py_None) {
				self.filename2 = filename2
			}
			if nargs >= 2 && nargs <= 5 {
				// filename, filename2, and winerror are removed from the
				// args tuple (for compatibility purposes, see
				// test_exceptions.py)
				args = tupleFromSlice(args.ObItem[:2])
				*pArgs = args
			}
		}
	}
	self.myerrno = myerrno
	self.strerror = strerror
	self.args = args
	return 0
}

// oserror_use_init reports whether OSError's arguments are parsed by
// __init__: when a subclass defines __init__ but not __new__.
func oserror_use_init(t *TypeObject) bool {
	return !isFunc(t.TpInit, OSError_init) && isFunc(t.TpNew, OSError_new)
}

func OSError_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var myerrno, strerror, filename, filename2 Value
	if !oserror_use_init(t) {
		if !_PyArg_NoKeywords(ts, t.TpName, kwds) {
			return NULL
		}
		if oserror_parse_args(ts, &args, &myerrno, &strerror, &filename, &filename2) != 0 {
			return NULL
		}
		errnomap := ts.interp.excState.errnomap
		if !myerrno.IsNULL() && PyLong_Check(myerrno) && errnomap != nil && t == PyExc_OSError {
			newtype := PyDict_GetItemWithError(ts, errnomap.value(), myerrno)
			if !newtype.IsNULL() {
				t = asType(newtype)
			} else if PyErr_Occurred(ts) != nil {
				return NULL
			}
		}
	}
	selfv := PyType_GenericAlloc(ts, t, 0)
	self := cast[PyOSErrorObject](selfv.O)
	self.written = -1
	if !oserror_use_init(t) {
		if oserror_init(ts, self, &args, myerrno, strerror, filename, filename2) != 0 {
			return NULL
		}
	} else {
		self.args = emptyTuple
	}
	return selfv
}

func OSError_init(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) int {
	self := cast[PyOSErrorObject](op.O)
	var myerrno, strerror, filename, filename2 Value
	if !oserror_use_init(Py_TYPE(op)) {
		// Everything already done in OSError_new
		return 0
	}
	if !_PyArg_NoKeywords(ts, Py_TYPE(op).TpName, kwds) {
		return -1
	}
	if oserror_parse_args(ts, &args, &myerrno, &strerror, &filename, &filename2) != 0 {
		return -1
	}
	if oserror_init(ts, self, &args, myerrno, strerror, filename, filename2) != 0 {
		return -1
	}
	return 0
}

func orNone(v Value) Value {
	if v.IsNULL() {
		return Py_None
	}
	return v
}

func OSError_str(ts *ThreadState, op Value) Value {
	self := cast[PyOSErrorObject](op.O)
	if !self.filename.IsNULL() {
		if !self.filename2.IsNULL() {
			return PyUnicode_FromFormat(ts, "[Errno %S] %S: %R -> %R",
				orNone(self.myerrno), orNone(self.strerror), self.filename, self.filename2)
		}
		return PyUnicode_FromFormat(ts, "[Errno %S] %S: %R",
			orNone(self.myerrno), orNone(self.strerror), self.filename)
	}
	if !self.myerrno.IsNULL() && !self.strerror.IsNULL() {
		return PyUnicode_FromFormat(ts, "[Errno %S] %S", self.myerrno, self.strerror)
	}
	return BaseException_str(ts, op)
}

// OSError_reduce is OSError.__reduce__.
func OSError_reduce(ts *ThreadState, op Value) Value {
	self := cast[PyOSErrorObject](op.O)
	args := self.args.value()
	// self->args is only the first two real arguments if there was a file
	// name given to OSError.
	if len(self.args.ObItem) == 2 && !self.filename.IsNULL() {
		items := []Value{self.args.ObItem[0], self.args.ObItem[1], self.filename}
		if !self.filename2.IsNULL() {
			// This tuple is essentially used as OSError(*args). So, to
			// recreate filename2, we need to pass in winerror as well.
			items = append(items, Py_None, self.filename2)
		}
		args = tupleFromSlice(items).value()
	}
	if self.dict != nil {
		return PyTuple_Pack(typeValue(Py_TYPE(op)), args, self.dict.value())
	}
	return PyTuple_Pack(typeValue(Py_TYPE(op)), args)
}

func OSError_written_get(ts *ThreadState, op Value, context any) Value {
	self := cast[PyOSErrorObject](op.O)
	if self.written == -1 {
		PyErr_SetString(ts, PyExc_AttributeError, "characters_written")
		return NULL
	}
	return MakeInt(int64(self.written))
}

func OSError_written_set(ts *ThreadState, op, arg Value, context any) int {
	self := cast[PyOSErrorObject](op.O)
	if arg.IsNULL() {
		if self.written == -1 {
			PyErr_SetString(ts, PyExc_AttributeError, "characters_written")
			return -1
		}
		self.written = -1
		return 0
	}
	n := PyNumber_AsSsize_t(ts, arg, PyExc_ValueError)
	if n == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	self.written = n
	return 0
}

// PyNameErrorObject is a NameError.
type PyNameErrorObject struct {
	BaseExceptionObject
	name Value
}

func NameError_init(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) int {
	if BaseException_init(ts, op, args, nil) == -1 {
		return -1
	}
	var name Value
	if !PyArg_ParseTupleAndKeywords(ts, emptyTuple, kwds, "|$O:NameError", []string{"name"}, &name) {
		return -1
	}
	cast[PyNameErrorObject](op.O).name = name
	return 0
}

// PyAttributeErrorObject is an AttributeError.
type PyAttributeErrorObject struct {
	BaseExceptionObject
	obj  Value
	name Value
}

func AttributeError_init(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) int {
	if BaseException_init(ts, op, args, nil) == -1 {
		return -1
	}
	self := cast[PyAttributeErrorObject](op.O)
	if kwds == nil {
		// orochi: without the parser, whose results are allocated.
		self.name = NULL
		self.obj = NULL
		return 0
	}
	var name, obj Value
	if !PyArg_ParseTupleAndKeywords(ts, emptyTuple, kwds, "|$OO:AttributeError", []string{"name", "obj"}, &name, &obj) {
		return -1
	}
	self.name = name
	self.obj = obj
	return 0
}

// AttributeError_getstate is AttributeError.__getstate__.
func AttributeError_getstate(ts *ThreadState, op Value) Value {
	self := cast[PyAttributeErrorObject](op.O)
	var dict Value
	if self.dict != nil {
		dict = self.dict.value()
	}
	if !self.name.IsNULL() || self.args != nil {
		if !dict.IsNULL() {
			dict = PyDict_Copy(ts, dict)
		} else {
			dict = PyDict_New()
		}
		if dict.IsNULL() {
			return NULL
		}
		if !self.name.IsNULL() && PyDict_SetItemString(ts, dict, "name", self.name) < 0 {
			return NULL
		}
		// We specifically are not pickling the obj attribute since there
		// are many cases where it is unlikely to be picklable. See
		// GH-103352.
		if self.args != nil && PyDict_SetItemString(ts, dict, "args", self.args.value()) < 0 {
			return NULL
		}
		return dict
	} else if !dict.IsNULL() {
		return dict
	}
	return Py_None
}

// AttributeError_reduce is AttributeError.__reduce__.
func AttributeError_reduce(ts *ThreadState, op Value) Value {
	state := AttributeError_getstate(ts, op)
	if state.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(typeValue(Py_TYPE(op)), asBaseException(op).args.value(), state)
}

// PySyntaxErrorObject is a SyntaxError.
type PySyntaxErrorObject struct {
	BaseExceptionObject
	msg              Value
	filename         Value
	lineno           Value
	offset           Value
	endLineno        Value
	endOffset        Value
	text             Value
	printFileAndLine Value
	metadata         Value
}

func SyntaxError_init(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) int {
	lenargs := len(args.ObItem)
	if BaseException_init(ts, op, args, kwds) == -1 {
		return -1
	}
	self := cast[PySyntaxErrorObject](op.O)
	if lenargs >= 1 {
		self.msg = args.ObItem[0]
	}
	if lenargs == 2 {
		info := PySequence_Tuple(ts, args.ObItem[1])
		if info.IsNULL() {
			return -1
		}
		var filename, lineno, offset, text, endLineno, endOffset, metadata Value
		if !PyArg_ParseTuple(ts, asTuple(info), "OOOO|OOO", &filename, &lineno, &offset, &text,
			&endLineno, &endOffset, &metadata) {
			return -1
		}
		self.filename = filename
		self.lineno = lineno
		self.offset = offset
		self.text = text
		self.endLineno = endLineno
		self.endOffset = endOffset
		self.metadata = metadata
		if !self.endLineno.IsNULL() && self.endOffset.IsNULL() {
			PyErr_SetString(ts, PyExc_TypeError, "end_offset must be provided when end_lineno is provided")
			return -1
		}
	}
	return 0
}

// my_basename returns name after its last separator.
func my_basename(name *StrObject) Value {
	size := PyUnicode_GET_LENGTH(name)
	offset := 0
	for i := 0; i < size; i++ {
		if PyUnicode_READ_CHAR(name, i) == SEP {
			offset = i + 1
		}
	}
	if offset != 0 {
		return PyUnicode_Substring(name, offset, size).value()
	}
	return name.value()
}

// SEP is the path separator.
const SEP = '/'

func SyntaxError_str(ts *ThreadState, op Value) Value {
	self := cast[PySyntaxErrorObject](op.O)
	// XXX -- do all the additional formatting with filename and lineno
	// here
	var filename Value
	if !self.filename.IsNULL() && PyUnicode_Check(self.filename) {
		filename = my_basename(asStr(self.filename))
	}
	haveLineno := !self.lineno.IsNULL() && PyLong_CheckExact(self.lineno)
	msg := orNone(self.msg)
	if filename.IsNULL() && !haveLineno {
		return PyObject_Str(ts, msg)
	}
	// Below, we always ignore overflow errors, just printing -1. Still, we
	// cannot allow an OverflowError to be raised, so we need to call
	// PyLong_AsLongAndOverflow.
	var lineno int64
	if haveLineno {
		var overflow int
		if lineno, overflow = PyLong_AsLongAndOverflow(self.lineno); overflow != 0 {
			lineno = -1
		}
	}
	// Even if 'filename' can be an instance of a subclass of 'str', we
	// only render its "true" content and do not use str(filename).
	if !filename.IsNULL() && haveLineno {
		return PyUnicode_FromFormat(ts, "%S (%U, line %ld)", msg, filename, lineno)
	} else if !filename.IsNULL() {
		return PyUnicode_FromFormat(ts, "%S (%U)", msg, filename)
	}
	// only have_lineno
	return PyUnicode_FromFormat(ts, "%S (line %ld)", msg, lineno)
}

// KeyError_str is str(KeyError): the repr of its one argument, so that
// the exception raised by {}[""] shows the repr of the empty key rather
// than nothing.
func KeyError_str(ts *ThreadState, op Value) Value {
	self := asBaseException(op)
	if len(self.args.ObItem) == 1 {
		return PyObject_Repr(ts, self.args.ObItem[0])
	}
	return BaseException_str(ts, op)
}

// --- UnicodeError -----------------------------------------------------------
//
// UnicodeError extends ValueError (its type is made in init, with
// UnicodeError_members and the types UnicodeEncodeError, UnicodeDecodeError
// and UnicodeTranslateError).
//
// orochi: how this section differs from exceptions.c:
//   - as_bytes, a C int that is 0 or 1 (as C asserts), is a bool;
//   - the asserts of the functions are left out (they stay as comments),
//     except the bodies of assert_adjusted_unicode_error_start, _end and
//     _len, functions of their own: C has them only without NDEBUG (they are
//     empty macros in CPython's release builds), orochi always runs them,
//     and they panic where C's asserts fail, which cannot happen, as the
//     values they check come clipped from unicode_error_adjust_start and
//     unicode_error_adjust_end;
//   - UnicodeError_clear, UnicodeError_dealloc and UnicodeError_traverse
//     disappear (no reference counts; Go's collector traces the objects).

// PyUnicodeErrorObject is a UnicodeEncodeError, UnicodeDecodeError or
// UnicodeTranslateError (CPython's PyUnicodeErrorObject of
// Include/cpython/pyerrors.h).
type PyUnicodeErrorObject struct {
	BaseExceptionObject
	encoding Value
	object   Value
	start    int
	end      int
	reason   Value
}

// check_unicode_error_attribute checks the validity of attr as a unicode or
// bytes object depending on as_bytes.
//
// The name is the attribute name and is only used for error reporting.
//
// On success, this returns 0.
// On failure, this sets a TypeError and returns -1.
func check_unicode_error_attribute(ts *ThreadState, attr Value, name string, as_bytes bool) int {
	// assert(as_bytes == 0 || as_bytes == 1)
	if attr.IsNULL() {
		PyErr_Format(ts, PyExc_TypeError,
			"UnicodeError '%s' attribute is not set",
			name)
		return -1
	}
	var ok bool // as_bytes ? PyBytes_Check(attr) : PyUnicode_Check(attr)
	if as_bytes {
		ok = PyBytes_Check(attr)
	} else {
		ok = PyUnicode_Check(attr)
	}
	if !ok {
		kind := "string"
		if as_bytes {
			kind = "bytes"
		}
		PyErr_Format(ts, PyExc_TypeError,
			"UnicodeError '%s' attribute must be a %s",
			name, kind)
		return -1
	}
	return 0
}

// as_unicode_error_attribute checks the validity of attr as a unicode or
// bytes object depending on as_bytes and returns it if it is the case.
//
// The name is the attribute name and is only used for error reporting.
//
// On success, this returns attr.
// On failure, this sets a TypeError and returns NULL.
func as_unicode_error_attribute(ts *ThreadState, attr Value, name string, as_bytes bool) Value {
	rc := check_unicode_error_attribute(ts, attr, name, as_bytes)
	if rc < 0 {
		return NULL
	}
	return attr // Py_NewRef(attr)
}

// PyUnicodeError_Check reports whether ptr is a UnicodeError (of a
// subclass too). orochi: C defines the macro a second time, the same,
// before PyUnicodeErrorObject_CAST.
func PyUnicodeError_Check(ptr Value) bool {
	return PyObject_TypeCheck(ptr, PyExc_UnicodeError)
}

// PyUnicodeError_CAST returns the UnicodeError that ptr refers to.
func PyUnicodeError_CAST(ptr Value) *PyUnicodeErrorObject {
	// assert(PyUnicodeError_Check(PTR))
	return cast[PyUnicodeErrorObject](ptr.O)
}

// class names to use when reporting errors
const (
	Py_UNICODE_ENCODE_ERROR_NAME    = "UnicodeEncodeError"
	Py_UNICODE_DECODE_ERROR_NAME    = "UnicodeDecodeError"
	Py_UNICODE_TRANSLATE_ERROR_NAME = "UnicodeTranslateError"
)

// check_unicode_error_type checks that self is a UnicodeError object.
//
// On success, this returns 0.
// On failure, this sets a TypeError exception and returns -1.
//
// The expect_type is the name of the expected type, which is
// only used for error reporting.
//
// As an implementation detail, the PyUnicode*Error_* functions
// currently allow *any* subclass of UnicodeError as self.
//
// Use one of the Py_UNICODE_*_ERROR_NAME constants to avoid typos.
func check_unicode_error_type(ts *ThreadState, self Value, expect_type string) int {
	// assert(self != NULL)
	if !PyUnicodeError_Check(self) {
		PyErr_Format(ts, PyExc_TypeError,
			"expecting a %s object, got %T", expect_type, self)
		return -1
	}
	return 0
}

// --- PyUnicodeEncodeObject: internal helpers --------------------------------
//
// In the helpers below, the caller is responsible to ensure that self
// is a PyUnicodeErrorObject, although this is verified on DEBUG builds
// through PyUnicodeError_CAST().

// unicode_error_get_encoding_impl returns the underlying (str) encoding
// attribute of a UnicodeError object.
func unicode_error_get_encoding_impl(ts *ThreadState, self Value) Value {
	// assert(self != NULL)
	exc := PyUnicodeError_CAST(self)
	return as_unicode_error_attribute(ts, exc.encoding, "encoding", false)
}

// unicode_error_get_object_impl returns the underlying object attribute
// of a UnicodeError object as a bytes or a string instance, depending on
// the as_bytes flag.
func unicode_error_get_object_impl(ts *ThreadState, self Value, as_bytes bool) Value {
	// assert(self != NULL)
	exc := PyUnicodeError_CAST(self)
	return as_unicode_error_attribute(ts, exc.object, "object", as_bytes)
}

// unicode_error_get_reason_impl returns the underlying (str) reason
// attribute of a UnicodeError object.
func unicode_error_get_reason_impl(ts *ThreadState, self Value) Value {
	// assert(self != NULL)
	exc := PyUnicodeError_CAST(self)
	return as_unicode_error_attribute(ts, exc.reason, "reason", false)
}

// unicode_error_set_reason_impl sets the underlying (str) reason attribute
// of a UnicodeError object.
//
// Return 0 on success and -1 on failure.
func unicode_error_set_reason_impl(self Value, reason string) int {
	// assert(self != NULL)
	value := PyUnicode_FromString(reason)
	if value.IsNULL() {
		return -1
	}
	exc := PyUnicodeError_CAST(self)
	exc.reason = value // Py_XSETREF(exc->reason, value)
	return 0
}

// unicode_error_set_start_impl sets the start attribute of a UnicodeError
// object.
//
// Return 0 on success and -1 on failure.
func unicode_error_set_start_impl(self Value, start int) int {
	// assert(self != NULL)
	exc := PyUnicodeError_CAST(self)
	exc.start = start
	return 0
}

// unicode_error_set_end_impl sets the end attribute of a UnicodeError
// object.
//
// Return 0 on success and -1 on failure.
func unicode_error_set_end_impl(self Value, end int) int {
	// assert(self != NULL)
	exc := PyUnicodeError_CAST(self)
	exc.end = end
	return 0
}

// --- PyUnicodeEncodeObject: internal getters --------------------------------

// unicode_error_adjust_start adjusts the (inclusive) start value of a
// UnicodeError object.
//
// The start can be negative or not, but when adjusting the value,
// we clip it in [0, max(0, objlen - 1)] and do not interpret it as
// a relative offset.
//
// This function always succeeds.
func unicode_error_adjust_start(start, objlen int) int {
	// assert(objlen >= 0)
	if start < 0 {
		start = 0
	}
	if start >= objlen {
		if objlen == 0 {
			start = 0
		} else {
			start = objlen - 1
		}
	}
	return start
}

// assert_adjusted_unicode_error_start asserts some properties of the
// adjusted start value (see the top of the section).
func assert_adjusted_unicode_error_start(start, objlen int) {
	if !(objlen >= 0) {
		panic("assert_adjusted_unicode_error_start: assertion failed: objlen >= 0")
	}
	/* in the future, `min_start` may be something else */
	min_start := 0
	if !(start >= min_start) {
		panic("assert_adjusted_unicode_error_start: assertion failed: start >= min_start")
	}
	/* in the future, `max_start` may be something else */
	max_start := max(min_start, objlen-1) // Py_MAX
	if !(start <= max_start) {
		panic("assert_adjusted_unicode_error_start: assertion failed: start <= max_start")
	}
}

// unicode_error_adjust_end adjusts the (exclusive) end value of a
// UnicodeError object.
//
// The end can be negative or not, but when adjusting the value,
// we clip it in [min(1, objlen), max(min(1, objlen), objlen)] and
// do not interpret it as a relative offset.
//
// This function always succeeds.
func unicode_error_adjust_end(end, objlen int) int {
	// assert(objlen >= 0)
	if end < 1 {
		end = 1
	}
	if end > objlen {
		end = objlen
	}
	return end
}

// PyUnicodeErrorObject_CAST returns the UnicodeError that op refers to.
func PyUnicodeErrorObject_CAST(op Value) *PyUnicodeErrorObject {
	// assert(PyUnicodeError_Check(op))
	return cast[PyUnicodeErrorObject](op.O)
}

// assert_adjusted_unicode_error_end asserts some properties of the
// adjusted end value (see the top of the section).
func assert_adjusted_unicode_error_end(end, objlen int) {
	if !(objlen >= 0) {
		panic("assert_adjusted_unicode_error_end: assertion failed: objlen >= 0")
	}
	/* in the future, `min_end` may be something else */
	min_end := min(1, objlen) // Py_MIN
	if !(end >= min_end) {
		panic("assert_adjusted_unicode_error_end: assertion failed: end >= min_end")
	}
	/* in the future, `max_end` may be something else */
	max_end := max(min_end, objlen) // Py_MAX
	if !(end <= max_end) {
		panic("assert_adjusted_unicode_error_end: assertion failed: end <= max_end")
	}
}

// unicode_error_adjust_len adjusts the length of the range described by a
// UnicodeError object.
//
// The start and end arguments must have been obtained by
// unicode_error_adjust_start() and unicode_error_adjust_end().
//
// The result is clipped in [0, objlen]. By construction, it
// will always be smaller than objlen as start and end
// are smaller than objlen.
func unicode_error_adjust_len(start, end, objlen int) int {
	assert_adjusted_unicode_error_start(start, objlen)
	assert_adjusted_unicode_error_end(end, objlen)
	ranlen := end - start
	// assert(ranlen <= objlen)
	if ranlen < 0 {
		return 0
	}
	return ranlen
}

// assert_adjusted_unicode_error_len asserts some properties of the
// adjusted range len value (see the top of the section).
func assert_adjusted_unicode_error_len(ranlen, objlen int) {
	if !(objlen >= 0) {
		panic("assert_adjusted_unicode_error_len: assertion failed: objlen >= 0")
	}
	if !(ranlen >= 0) {
		panic("assert_adjusted_unicode_error_len: assertion failed: ranlen >= 0")
	}
	if !(ranlen <= objlen) {
		panic("assert_adjusted_unicode_error_len: assertion failed: ranlen <= objlen")
	}
}

// _PyUnicodeError_GetParams gets various common parameters of a
// UnicodeError object.
//
// The caller is responsible to ensure that self is a PyUnicodeErrorObject,
// although this condition is verified by this function on DEBUG builds.
//
// Return 0 on success and -1 on failure.
//
// Output parameters:
//
//	obj          The 'object' attribute.
//	objlen       The 'object' length.
//	start        The clipped 'start' attribute.
//	end          The clipped 'end' attribute.
//	slen         The length of the slice described by the clipped 'start'
//	             and 'end' values. It always lies in [0, objlen].
//
// An output parameter can be nil to indicate that
// the corresponding value does not need to be stored.
//
// Input parameter:
//
//	as_bytes     If true, the error's 'object' attribute must be a `bytes`,
//	             i.e. 'self' is a `UnicodeDecodeError` instance. Otherwise,
//	             the 'object' attribute must be a string.
//
//	             A TypeError is raised if the 'object' type is incompatible.
func _PyUnicodeError_GetParams(ts *ThreadState, self Value,
	obj *Value, objlen *int,
	start, end, slen *int,
	as_bytes bool) int {
	// assert(self != NULL)
	// assert(as_bytes == 0 || as_bytes == 1)
	exc := PyUnicodeError_CAST(self)
	r := as_unicode_error_attribute(ts, exc.object, "object", as_bytes)
	if r.IsNULL() {
		return -1
	}

	var n int // as_bytes ? PyBytes_GET_SIZE(r) : PyUnicode_GET_LENGTH(r)
	if as_bytes {
		n = PyBytes_GET_SIZE(r)
	} else {
		n = PyUnicode_GET_LENGTH(asStr(r))
	}
	if objlen != nil {
		*objlen = n
	}

	start_value := -1
	if start != nil || slen != nil {
		start_value = unicode_error_adjust_start(exc.start, n)
	}
	if start != nil {
		assert_adjusted_unicode_error_start(start_value, n)
		*start = start_value
	}

	end_value := -1
	if end != nil || slen != nil {
		end_value = unicode_error_adjust_end(exc.end, n)
	}
	if end != nil {
		assert_adjusted_unicode_error_end(end_value, n)
		*end = end_value
	}

	if slen != nil {
		*slen = unicode_error_adjust_len(start_value, end_value, n)
		assert_adjusted_unicode_error_len(*slen, n)
	}

	if obj != nil {
		*obj = r
	}
	return 0
}

// --- PyUnicodeEncodeObject: 'encoding' getters ------------------------------
// Note: PyUnicodeTranslateError does not have an 'encoding' attribute.

// PyUnicodeEncodeError_GetEncoding returns the encoding attribute of the
// UnicodeEncodeError self, which must be a str.
func PyUnicodeEncodeError_GetEncoding(ts *ThreadState, self Value) Value {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_ENCODE_ERROR_NAME)
	if rc < 0 {
		return NULL
	}
	return unicode_error_get_encoding_impl(ts, self)
}

// PyUnicodeDecodeError_GetEncoding returns the encoding attribute of the
// UnicodeDecodeError self, which must be a str.
func PyUnicodeDecodeError_GetEncoding(ts *ThreadState, self Value) Value {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_DECODE_ERROR_NAME)
	if rc < 0 {
		return NULL
	}
	return unicode_error_get_encoding_impl(ts, self)
}

// --- PyUnicodeEncodeObject: 'object' getters --------------------------------

// PyUnicodeEncodeError_GetObject returns the object attribute of the
// UnicodeEncodeError self, which must be a str.
func PyUnicodeEncodeError_GetObject(ts *ThreadState, self Value) Value {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_ENCODE_ERROR_NAME)
	if rc < 0 {
		return NULL
	}
	return unicode_error_get_object_impl(ts, self, false)
}

// PyUnicodeDecodeError_GetObject returns the object attribute of the
// UnicodeDecodeError self, which must be a bytes.
func PyUnicodeDecodeError_GetObject(ts *ThreadState, self Value) Value {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_DECODE_ERROR_NAME)
	if rc < 0 {
		return NULL
	}
	return unicode_error_get_object_impl(ts, self, true)
}

// PyUnicodeTranslateError_GetObject returns the object attribute of the
// UnicodeTranslateError self, which must be a str.
func PyUnicodeTranslateError_GetObject(ts *ThreadState, self Value) Value {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_TRANSLATE_ERROR_NAME)
	if rc < 0 {
		return NULL
	}
	return unicode_error_get_object_impl(ts, self, false)
}

// --- PyUnicodeEncodeObject: 'start' getters ---------------------------------

// unicode_error_get_start_impl is the specialization of
// _PyUnicodeError_GetParams() for the start attribute.
//
// The caller is responsible to ensure that self is a PyUnicodeErrorObject,
// although this condition is verified by this function on DEBUG builds.
func unicode_error_get_start_impl(ts *ThreadState, self Value, start *int, as_bytes bool) int {
	// assert(self != NULL)
	return _PyUnicodeError_GetParams(ts, self, nil, nil,
		start, nil, nil,
		as_bytes)
}

// PyUnicodeEncodeError_GetStart stores the start of the UnicodeEncodeError
// self, clipped to its object, in *start.
func PyUnicodeEncodeError_GetStart(ts *ThreadState, self Value, start *int) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_ENCODE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_get_start_impl(ts, self, start, false)
}

// PyUnicodeDecodeError_GetStart stores the start of the UnicodeDecodeError
// self, clipped to its object, in *start.
func PyUnicodeDecodeError_GetStart(ts *ThreadState, self Value, start *int) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_DECODE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_get_start_impl(ts, self, start, true)
}

// PyUnicodeTranslateError_GetStart stores the start of the
// UnicodeTranslateError self, clipped to its object, in *start.
func PyUnicodeTranslateError_GetStart(ts *ThreadState, self Value, start *int) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_TRANSLATE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_get_start_impl(ts, self, start, false)
}

// --- PyUnicodeEncodeObject: 'start' setters ---------------------------------

// PyUnicodeEncodeError_SetStart sets the start of the UnicodeEncodeError
// self.
func PyUnicodeEncodeError_SetStart(ts *ThreadState, self Value, start int) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_ENCODE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_set_start_impl(self, start)
}

// PyUnicodeDecodeError_SetStart sets the start of the UnicodeDecodeError
// self.
func PyUnicodeDecodeError_SetStart(ts *ThreadState, self Value, start int) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_DECODE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_set_start_impl(self, start)
}

// PyUnicodeTranslateError_SetStart sets the start of the
// UnicodeTranslateError self.
func PyUnicodeTranslateError_SetStart(ts *ThreadState, self Value, start int) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_TRANSLATE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_set_start_impl(self, start)
}

// --- PyUnicodeEncodeObject: 'end' getters -----------------------------------

// unicode_error_get_end_impl is the specialization of
// _PyUnicodeError_GetParams() for the end attribute.
//
// The caller is responsible to ensure that self is a PyUnicodeErrorObject,
// although this condition is verified by this function on DEBUG builds.
func unicode_error_get_end_impl(ts *ThreadState, self Value, end *int, as_bytes bool) int {
	// assert(self != NULL)
	return _PyUnicodeError_GetParams(ts, self, nil, nil,
		nil, end, nil,
		as_bytes)
}

// PyUnicodeEncodeError_GetEnd stores the end of the UnicodeEncodeError
// self, clipped to its object, in *end.
func PyUnicodeEncodeError_GetEnd(ts *ThreadState, self Value, end *int) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_ENCODE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_get_end_impl(ts, self, end, false)
}

// PyUnicodeDecodeError_GetEnd stores the end of the UnicodeDecodeError
// self, clipped to its object, in *end.
func PyUnicodeDecodeError_GetEnd(ts *ThreadState, self Value, end *int) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_DECODE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_get_end_impl(ts, self, end, true)
}

// PyUnicodeTranslateError_GetEnd stores the end of the
// UnicodeTranslateError self, clipped to its object, in *end.
func PyUnicodeTranslateError_GetEnd(ts *ThreadState, self Value, end *int) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_TRANSLATE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_get_end_impl(ts, self, end, false)
}

// --- PyUnicodeEncodeObject: 'end' setters -----------------------------------

// PyUnicodeEncodeError_SetEnd sets the end of the UnicodeEncodeError self.
func PyUnicodeEncodeError_SetEnd(ts *ThreadState, self Value, end int) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_ENCODE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_set_end_impl(self, end)
}

// PyUnicodeDecodeError_SetEnd sets the end of the UnicodeDecodeError self.
func PyUnicodeDecodeError_SetEnd(ts *ThreadState, self Value, end int) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_DECODE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_set_end_impl(self, end)
}

// PyUnicodeTranslateError_SetEnd sets the end of the UnicodeTranslateError
// self.
func PyUnicodeTranslateError_SetEnd(ts *ThreadState, self Value, end int) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_TRANSLATE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_set_end_impl(self, end)
}

// --- PyUnicodeEncodeObject: 'reason' getters --------------------------------

// PyUnicodeEncodeError_GetReason returns the reason attribute of the
// UnicodeEncodeError self, which must be a str.
func PyUnicodeEncodeError_GetReason(ts *ThreadState, self Value) Value {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_ENCODE_ERROR_NAME)
	if rc < 0 {
		return NULL
	}
	return unicode_error_get_reason_impl(ts, self)
}

// PyUnicodeDecodeError_GetReason returns the reason attribute of the
// UnicodeDecodeError self, which must be a str.
func PyUnicodeDecodeError_GetReason(ts *ThreadState, self Value) Value {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_DECODE_ERROR_NAME)
	if rc < 0 {
		return NULL
	}
	return unicode_error_get_reason_impl(ts, self)
}

// PyUnicodeTranslateError_GetReason returns the reason attribute of the
// UnicodeTranslateError self, which must be a str.
func PyUnicodeTranslateError_GetReason(ts *ThreadState, self Value) Value {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_TRANSLATE_ERROR_NAME)
	if rc < 0 {
		return NULL
	}
	return unicode_error_get_reason_impl(ts, self)
}

// --- PyUnicodeEncodeObject: 'reason' setters --------------------------------

// PyUnicodeEncodeError_SetReason sets the reason of the UnicodeEncodeError
// self to the str of reason.
func PyUnicodeEncodeError_SetReason(ts *ThreadState, self Value, reason string) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_ENCODE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_set_reason_impl(self, reason)
}

// PyUnicodeDecodeError_SetReason sets the reason of the UnicodeDecodeError
// self to the str of reason.
func PyUnicodeDecodeError_SetReason(ts *ThreadState, self Value, reason string) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_DECODE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_set_reason_impl(self, reason)
}

// PyUnicodeTranslateError_SetReason sets the reason of the
// UnicodeTranslateError self to the str of reason.
func PyUnicodeTranslateError_SetReason(ts *ThreadState, self Value, reason string) int {
	rc := check_unicode_error_type(ts, self, Py_UNICODE_TRANSLATE_ERROR_NAME)
	if rc < 0 {
		return -1
	}
	return unicode_error_set_reason_impl(self, reason)
}

// orochi: UnicodeError_clear, UnicodeError_dealloc and
// UnicodeError_traverse disappear (see the top of the section);
// UnicodeError_members is made in init.

/*
 *    UnicodeEncodeError extends UnicodeError
 */

// UnicodeEncodeError_init is UnicodeEncodeError.__init__.
func UnicodeEncodeError_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	if BaseException_init(ts, self, args, kwds) == -1 {
		return -1
	}

	var encoding, object, reason Value // borrowed
	start, end := -1, -1

	if !PyArg_ParseTuple(ts, args, "UUnnU",
		&encoding, &object, &start, &end, &reason) {
		return -1
	}

	exc := PyUnicodeErrorObject_CAST(self)
	exc.encoding = encoding // Py_XSETREF(exc->encoding, Py_NewRef(encoding))
	exc.object = object     // Py_XSETREF(exc->object, Py_NewRef(object))
	exc.start = start
	exc.end = end
	exc.reason = reason // Py_XSETREF(exc->reason, Py_NewRef(reason))
	return 0
}

// UnicodeEncodeError_str is str(UnicodeEncodeError). orochi: C's
// PyUnicode_ReadChar, which checks again that the object is a str and
// the index is in it, is PyUnicode_READ_CHAR, as unicodeobject.go has no
// PyUnicode_ReadChar.
func UnicodeEncodeError_str(ts *ThreadState, self Value) Value {
	exc := PyUnicodeErrorObject_CAST(self)
	var result Value
	var reason_str Value
	var encoding_str Value

	if exc.object.IsNULL() {
		/* Not properly initialized. */
		return unicode_empty.value() // Py_GetConstant(Py_CONSTANT_EMPTY_STR)
	}

	/* Get reason and encoding as strings, which they might not be if
	   they've been modified after we were constructed. */
	reason_str = PyObject_Str(ts, exc.reason)
	if reason_str.IsNULL() {
		return NULL // goto done
	}
	encoding_str = PyObject_Str(ts, exc.encoding)
	if encoding_str.IsNULL() {
		return NULL // goto done
	}
	// calls to PyObject_Str(...) above might mutate 'exc->object'
	if check_unicode_error_attribute(ts, exc.object, "object", false) < 0 {
		return NULL // goto done
	}
	len := PyUnicode_GET_LENGTH(asStr(exc.object))
	start, end := exc.start, exc.end

	if (start >= 0 && start < len) && (end >= 0 && end <= len) && end == start+1 {
		badchar := PyUnicode_READ_CHAR(asStr(exc.object), start) // PyUnicode_ReadChar
		var fmt string
		if badchar <= 0xff {
			fmt = "'%U' codec can't encode character '\\x%02x' in position %zd: %U"
		} else if badchar <= 0xffff {
			fmt = "'%U' codec can't encode character '\\u%04x' in position %zd: %U"
		} else {
			fmt = "'%U' codec can't encode character '\\U%08x' in position %zd: %U"
		}
		result = PyUnicode_FromFormat(ts,
			fmt,
			encoding_str,
			int(badchar),
			start,
			reason_str)
	} else {
		result = PyUnicode_FromFormat(ts,
			"'%U' codec can't encode characters in position %zd-%zd: %U",
			encoding_str,
			start,
			end-1,
			reason_str)
	}
	// done:
	return result
}

/*
 *    UnicodeDecodeError extends UnicodeError
 */

// UnicodeDecodeError_init is UnicodeDecodeError.__init__.
func UnicodeDecodeError_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	if BaseException_init(ts, self, args, kwds) == -1 {
		return -1
	}

	var encoding, object, reason Value // borrowed
	start, end := -1, -1

	if !PyArg_ParseTuple(ts, args, "UOnnU",
		&encoding, &object, &start, &end, &reason) {
		return -1
	}

	if PyBytes_Check(object) {
		// Py_INCREF(object): make 'object' a strong reference
	} else {
		var view Py_buffer
		if PyObject_GetBuffer(ts, object, &view, PyBUF_SIMPLE) != 0 {
			return -1
		}
		// 'object' is borrowed, so we can re-use the variable
		object = bytesCopy(view.Buf[:view.Len]) // PyBytes_FromStringAndSize(view.buf, view.len)
		PyBuffer_Release(ts, &view)
		if object.IsNULL() {
			return -1
		}
	}

	exc := PyUnicodeErrorObject_CAST(self)
	exc.encoding = encoding // Py_XSETREF(exc->encoding, Py_NewRef(encoding))
	exc.object = object     // Py_XSETREF(exc->object, object /* already a strong reference */)
	exc.start = start
	exc.end = end
	exc.reason = reason // Py_XSETREF(exc->reason, Py_NewRef(reason))
	return 0
}

// UnicodeDecodeError_str is str(UnicodeDecodeError).
func UnicodeDecodeError_str(ts *ThreadState, self Value) Value {
	exc := PyUnicodeErrorObject_CAST(self)
	var result Value
	var reason_str Value
	var encoding_str Value

	if exc.object.IsNULL() {
		/* Not properly initialized. */
		return unicode_empty.value() // Py_GetConstant(Py_CONSTANT_EMPTY_STR)
	}

	/* Get reason and encoding as strings, which they might not be if
	   they've been modified after we were constructed. */
	reason_str = PyObject_Str(ts, exc.reason)
	if reason_str.IsNULL() {
		return NULL // goto done
	}
	encoding_str = PyObject_Str(ts, exc.encoding)
	if encoding_str.IsNULL() {
		return NULL // goto done
	}
	// calls to PyObject_Str(...) above might mutate 'exc->object'
	if check_unicode_error_attribute(ts, exc.object, "object", true) < 0 {
		return NULL // goto done
	}
	len := PyBytes_GET_SIZE(exc.object)
	start, end := exc.start, exc.end

	if (start >= 0 && start < len) && (end >= 0 && end <= len) && end == start+1 {
		badbyte := int(PyBytes_AS_STRING(exc.object)[start] & 0xff)
		result = PyUnicode_FromFormat(ts,
			"'%U' codec can't decode byte 0x%02x in position %zd: %U",
			encoding_str,
			badbyte,
			start,
			reason_str)
	} else {
		result = PyUnicode_FromFormat(ts,
			"'%U' codec can't decode bytes in position %zd-%zd: %U",
			encoding_str,
			start,
			end-1,
			reason_str)
	}
	// done:
	return result
}

// PyUnicodeDecodeError_Create makes the UnicodeDecodeError
// UnicodeDecodeError(encoding, object, start, end, reason). orochi:
// object is C's object and length (a Go string carries its length), and
// PyObject_CallFunction is PyObject_CallFunctionObjArgs of the objects
// that its format, "sy#nns", makes.
func PyUnicodeDecodeError_Create(ts *ThreadState,
	encoding, object string,
	start, end int, reason string) Value {
	return PyObject_CallFunctionObjArgs(ts, typeValue(PyExc_UnicodeDecodeError),
		PyUnicode_FromString(encoding), PyBytes_FromStringAndSize(object),
		PyLong_FromSsize_t(start), PyLong_FromSsize_t(end), PyUnicode_FromString(reason))
}

/*
 *    UnicodeTranslateError extends UnicodeError
 */

// UnicodeTranslateError_init is UnicodeTranslateError.__init__.
func UnicodeTranslateError_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	if BaseException_init(ts, self, args, kwds) == -1 {
		return -1
	}

	var object, reason Value // borrowed
	start, end := -1, -1

	if !PyArg_ParseTuple(ts, args, "UnnU", &object, &start, &end, &reason) {
		return -1
	}

	exc := PyUnicodeErrorObject_CAST(self)
	exc.object = object // Py_XSETREF(exc->object, Py_NewRef(object))
	exc.start = start
	exc.end = end
	exc.reason = reason // Py_XSETREF(exc->reason, Py_NewRef(reason))
	return 0
}

// UnicodeTranslateError_str is str(UnicodeTranslateError). orochi: C's
// PyUnicode_ReadChar is PyUnicode_READ_CHAR (see UnicodeEncodeError_str).
func UnicodeTranslateError_str(ts *ThreadState, self Value) Value {
	exc := PyUnicodeErrorObject_CAST(self)
	var result Value
	var reason_str Value

	if exc.object.IsNULL() {
		/* Not properly initialized. */
		return unicode_empty.value() // Py_GetConstant(Py_CONSTANT_EMPTY_STR)
	}

	/* Get reason as a string, which it might not be if it's been
	   modified after we were constructed. */
	reason_str = PyObject_Str(ts, exc.reason)
	if reason_str.IsNULL() {
		return NULL // goto done
	}
	// call to PyObject_Str(...) above might mutate 'exc->object'
	if check_unicode_error_attribute(ts, exc.object, "object", false) < 0 {
		return NULL // goto done
	}
	len := PyUnicode_GET_LENGTH(asStr(exc.object))
	start, end := exc.start, exc.end

	if (start >= 0 && start < len) && (end >= 0 && end <= len) && end == start+1 {
		badchar := PyUnicode_READ_CHAR(asStr(exc.object), start) // PyUnicode_ReadChar
		var fmt string
		if badchar <= 0xff {
			fmt = "can't translate character '\\x%02x' in position %zd: %U"
		} else if badchar <= 0xffff {
			fmt = "can't translate character '\\u%04x' in position %zd: %U"
		} else {
			fmt = "can't translate character '\\U%08x' in position %zd: %U"
		}
		result = PyUnicode_FromFormat(ts,
			fmt,
			int(badchar),
			start,
			reason_str)
	} else {
		result = PyUnicode_FromFormat(ts,
			"can't translate characters in position %zd-%zd: %U",
			start,
			end-1,
			reason_str)
	}
	// done:
	return result
}

// _PyUnicodeTranslateError_Create makes the UnicodeTranslateError
// UnicodeTranslateError(object, start, end, reason). orochi:
// PyObject_CallFunction is PyObject_CallFunctionObjArgs of the objects
// that its format, "Onns", makes.
func _PyUnicodeTranslateError_Create(ts *ThreadState,
	object Value,
	start, end int, reason string) Value {
	return PyObject_CallFunctionObjArgs(ts, typeValue(PyExc_UnicodeTranslateError),
		object, PyLong_FromSsize_t(start), PyLong_FromSsize_t(end), PyUnicode_FromString(reason))
}

// excState is an interpreter's exception state: CPython's _Py_exc_state.
type excState struct {
	// errnomap maps errno values to subclasses of OSError.
	errnomap             *DictObject
	PyExc_ExceptionGroup *TypeObject
}

// The errno values of subclasses of OSError (of the platform: errnos_unix.go,
// errnos_windows.go).
var errnomapEntries = []struct {
	typ  **TypeObject
	code int
}{
	{&PyExc_BlockingIOError, EAGAIN},
	{&PyExc_BlockingIOError, EALREADY},
	{&PyExc_BlockingIOError, EINPROGRESS},
	{&PyExc_BlockingIOError, EWOULDBLOCK},
	{&PyExc_BrokenPipeError, EPIPE},
	{&PyExc_BrokenPipeError, ESHUTDOWN},
	{&PyExc_ChildProcessError, ECHILD},
	{&PyExc_ConnectionAbortedError, ECONNABORTED},
	{&PyExc_ConnectionRefusedError, ECONNREFUSED},
	{&PyExc_ConnectionResetError, ECONNRESET},
	{&PyExc_FileExistsError, EEXIST},
	{&PyExc_FileNotFoundError, ENOENT},
	{&PyExc_IsADirectoryError, EISDIR},
	{&PyExc_NotADirectoryError, ENOTDIR},
	{&PyExc_InterruptedError, EINTR},
	{&PyExc_PermissionError, EACCES},
	{&PyExc_PermissionError, EPERM},
	{&PyExc_ProcessLookupError, ESRCH},
	{&PyExc_TimeoutError, ETIMEDOUT},
}

// _PyExc_InitState makes the exception state of the interpreter of ts.
func _PyExc_InitState(ts *ThreadState) int {
	state := &ts.interp.excState
	state.errnomap = newDict()
	for _, e := range errnomapEntries {
		if PyDict_SetItem(ts, state.errnomap.value(), MakeInt(int64(e.code)), typeValue(*e.typ)) < 0 {
			return -1
		}
	}
	if haveENOTCAPABLE {
		// Extension for WASI capability-based security. Process lacks
		// capability to access a resource.
		if PyDict_SetItem(ts, state.errnomap.value(), MakeInt(int64(ENOTCAPABLE)), typeValue(PyExc_PermissionError)) < 0 {
			return -1
		}
	}
	return 0
}

// create_exception_group_class makes ExceptionGroup, a class of each
// interpreter.
func create_exception_group_class(ts *ThreadState) *TypeObject {
	state := &ts.interp.excState
	bases := PyTuple_Pack(typeValue(PyExc_BaseExceptionGroup), typeValue(PyExc_Exception))
	eg := PyErr_NewException(ts, "builtins.ExceptionGroup", bases, nil)
	if eg.IsNULL() {
		return nil
	}
	state.PyExc_ExceptionGroup = asType(eg)
	return state.PyExc_ExceptionGroup
}

// _PyBuiltins_AddExceptions adds the built-in exceptions to the builtins
// module bltinmod: the static ones, ExceptionGroup, and the aliases
// EnvironmentError and IOError.
func _PyBuiltins_AddExceptions(ts *ThreadState, bltinmod Value) int {
	modDict := PyModule_GetDict(ts, bltinmod)
	if modDict.IsNULL() {
		return -1
	}

	for _, item := range staticExceptions {
		if PyDict_SetItemString(ts, modDict, item.name, typeValue(item.exc)) != 0 {
			return -1
		}
	}

	excGroup := create_exception_group_class(ts)
	if excGroup == nil {
		return -1
	}
	if PyDict_SetItemString(ts, modDict, "ExceptionGroup", typeValue(excGroup)) != 0 {
		return -1
	}

	// INIT_ALIAS
	if PyDict_SetItemString(ts, modDict, "EnvironmentError", typeValue(PyExc_OSError)) != 0 {
		return -1
	}
	if PyDict_SetItemString(ts, modDict, "IOError", typeValue(PyExc_OSError)) != 0 {
		return -1
	}
	return 0
}

// staticExceptions are the exception types the builtins module has, in
// CPython's order.
var staticExceptions []struct {
	exc  *TypeObject
	name string
}

func init() {
	PyExc_BaseException_Type = TypeObject{
		Object:      Object{ObType: &PyType_Type},
		TpName:      "BaseException",
		TpBasicsize: 72,
		TpRepr:      BaseException_repr,
		TpStr:       BaseException_str,
		TpGetattro:  PyObject_GenericGetAttr,
		TpSetattro:  PyObject_GenericSetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASE_EXC_SUBCLASS,
		TpDoc:       "Common base class for all exceptions",
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(BaseException___reduce__), MlFlags: METH_NOARGS},
			{MlName: "__setstate__", MlMeth: methO(BaseException___setstate__), MlFlags: METH_O,
				MlDoc: "__setstate__($self, state, /)\n--\n\n"},
			{MlName: "with_traceback", MlMeth: methO(BaseException_with_traceback), MlFlags: METH_O,
				MlDoc: "with_traceback($self, tb, /)\n--\n\nSet self.__traceback__ to tb and return self."},
			{MlName: "add_note", MlMeth: methO(BaseException_add_note), MlFlags: METH_O,
				MlDoc: "add_note($self, note, /)\n--\n\nAdd a note to the exception"},
		},
		TpMembers: []PyMemberDef{
			{Name: "__suppress_context__",
				Get: func(ts *ThreadState, obj Value) Value { return PyBool_FromLong(asBaseException(obj).suppressContext) },
				Set: func(ts *ThreadState, obj, value Value) int {
					// Py_T_BOOL
					if value.IsNULL() {
						PyErr_SetString(ts, PyExc_TypeError, "can't delete numeric/char attribute")
						return -1
					}
					if !PyBool_Check(value) {
						PyErr_SetString(ts, PyExc_TypeError, "attribute value type must be bool")
						return -1
					}
					asBaseException(obj).suppressContext = Is(value, Py_True)
					return 0
				}},
		},
		TpGetset: []PyGetSetDef{
			{Name: "__dict__", Get: PyObject_GenericGetDict, Set: PyObject_GenericSetDict},
			{Name: "args", Get: BaseException_args_get, Set: BaseException_args_set},
			{Name: "__traceback__", Get: BaseException___traceback___get, Set: BaseException___traceback___set},
			{Name: "__context__", Get: BaseException___context___get, Set: BaseException___context___set},
			{Name: "__cause__", Get: BaseException___cause___get, Set: BaseException___cause___set},
		},
		TpDictoffset: 16,
		TpInit:       BaseException_init,
		TpNew:        BaseException_new,
		TpVectorcall: BaseException_vectorcall,
	}
	PyExc_BaseException_Type.layout = exceptionLayout[BaseExceptionObject]()
	base := PyExc_BaseException

	PyExc_Exception = simpleException(base, "Exception", "Common base class for all non-exit exceptions.")
	PyExc_TypeError = simpleException(PyExc_Exception, "TypeError", "Inappropriate argument type.")
	PyExc_StopAsyncIteration = simpleException(PyExc_Exception, "StopAsyncIteration", "Signal the end from iterator.__anext__().")
	PyExc_StopIteration = complexException(PyExc_Exception, "StopIteration", 80, exceptionLayout[PyStopIterationObject](),
		StopIteration_init, nil, nil,
		[]PyMemberDef{objectMember("value", func(e *PyStopIterationObject) *Value { return &e.value }, "generator return value")},
		nil, nil, nil, "Signal the end from iterator.__next__().")
	PyExc_GeneratorExit = simpleException(base, "GeneratorExit", "Request that a generator exit.")
	PyExc_SystemExit = complexException(base, "SystemExit", 80, exceptionLayout[PySystemExitObject](),
		SystemExit_init, nil, nil,
		[]PyMemberDef{objectMember("code", func(e *PySystemExitObject) *Value { return &e.code }, "exception code")},
		nil, nil, nil, "Request to exit from the interpreter.")
	PyExc_BaseExceptionGroup = complexException(base, "BaseExceptionGroup", 96, exceptionLayout[PyBaseExceptionGroupObject](),
		BaseExceptionGroup_init, BaseExceptionGroup_new,
		[]PyMethodDef{
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: "Exception groups are generic over the type of their contained exceptions"},
			{MlName: "derive", MlMeth: methO(BaseExceptionGroup_derive), MlFlags: METH_O,
				MlDoc: "derive($self, excs, /)\n--\n\n"},
			{MlName: "split", MlMeth: methO(BaseExceptionGroup_split), MlFlags: METH_O,
				MlDoc: "split($self, matcher_value, /)\n--\n\n"},
			{MlName: "subgroup", MlMeth: methO(BaseExceptionGroup_subgroup), MlFlags: METH_O,
				MlDoc: "subgroup($self, matcher_value, /)\n--\n\n"},
		},
		[]PyMemberDef{
			{Name: "message", Get: func(ts *ThreadState, o Value) Value {
				return orNone(cast[PyBaseExceptionGroupObject](o.O).msg)
			}, ReadOnly: true, Doc: "exception message"},
			{Name: "exceptions", Get: func(ts *ThreadState, o Value) Value {
				return orNone(cast[PyBaseExceptionGroupObject](o.O).excs)
			}, ReadOnly: true, Doc: "nested exceptions"},
		},
		nil, BaseExceptionGroup_str, BaseExceptionGroup_repr, "A combination of multiple unrelated exceptions.")
	PyExc_KeyboardInterrupt = simpleException(base, "KeyboardInterrupt", "Program interrupted by user.")
	PyExc_ImportError = complexException(PyExc_Exception, "ImportError", 104, exceptionLayout[PyImportErrorObject](),
		ImportError_init, nil,
		[]PyMethodDef{{MlName: "__reduce__", MlMeth: methNoargs(ImportError_reduce), MlFlags: METH_NOARGS}},
		[]PyMemberDef{
			objectMember("msg", func(e *PyImportErrorObject) *Value { return &e.msg }, "exception message"),
			objectMember("name", func(e *PyImportErrorObject) *Value { return &e.name }, "module name"),
			objectMember("path", func(e *PyImportErrorObject) *Value { return &e.path }, "module path"),
			objectMember("name_from", func(e *PyImportErrorObject) *Value { return &e.nameFrom }, "name imported from module"),
		},
		nil, ImportError_str, ImportError_repr, "Import can't find module, or can't find name in module.")
	PyExc_ModuleNotFoundError = exceptionType(PyExc_ImportError, "ModuleNotFoundError", "Module not found.")
	PyExc_ModuleNotFoundError.TpNew = nil
	PyExc_ImportCycleError = exceptionType(PyExc_ImportError, "ImportCycleError", "Import produces a cycle.")

	PyExc_OSError = complexException(PyExc_Exception, "OSError", 112, exceptionLayout[PyOSErrorObject](),
		OSError_init, OSError_new,
		[]PyMethodDef{{MlName: "__reduce__", MlMeth: methNoargs(OSError_reduce), MlFlags: METH_NOARGS}},
		[]PyMemberDef{
			objectMember("errno", func(e *PyOSErrorObject) *Value { return &e.myerrno }, "POSIX exception code"),
			objectMember("strerror", func(e *PyOSErrorObject) *Value { return &e.strerror }, "exception strerror"),
			objectMember("filename", func(e *PyOSErrorObject) *Value { return &e.filename }, "exception filename"),
			objectMember("filename2", func(e *PyOSErrorObject) *Value { return &e.filename2 }, "second exception filename"),
		},
		[]PyGetSetDef{{Name: "characters_written", Get: OSError_written_get, Set: OSError_written_set}},
		OSError_str, nil, "Base class for I/O related errors.")
	osError := func(b *TypeObject, name, doc string) *TypeObject {
		t := exceptionType(b, name, doc)
		t.TpNew = nil // MiddlingExtendsException: inherited
		return t
	}
	PyExc_BlockingIOError = osError(PyExc_OSError, "BlockingIOError", "I/O operation would block.")
	PyExc_ConnectionError = osError(PyExc_OSError, "ConnectionError", "Connection error.")
	PyExc_ChildProcessError = osError(PyExc_OSError, "ChildProcessError", "Child process error.")
	PyExc_BrokenPipeError = osError(PyExc_ConnectionError, "BrokenPipeError", "Broken pipe.")
	PyExc_ConnectionAbortedError = osError(PyExc_ConnectionError, "ConnectionAbortedError", "Connection aborted.")
	PyExc_ConnectionRefusedError = osError(PyExc_ConnectionError, "ConnectionRefusedError", "Connection refused.")
	PyExc_ConnectionResetError = osError(PyExc_ConnectionError, "ConnectionResetError", "Connection reset.")
	PyExc_FileExistsError = osError(PyExc_OSError, "FileExistsError", "File already exists.")
	PyExc_FileNotFoundError = osError(PyExc_OSError, "FileNotFoundError", "File not found.")
	PyExc_IsADirectoryError = osError(PyExc_OSError, "IsADirectoryError", "Operation doesn't work on directories.")
	PyExc_NotADirectoryError = osError(PyExc_OSError, "NotADirectoryError", "Operation only works on directories.")
	PyExc_InterruptedError = osError(PyExc_OSError, "InterruptedError", "Interrupted by signal.")
	PyExc_PermissionError = osError(PyExc_OSError, "PermissionError", "Not enough permissions.")
	PyExc_ProcessLookupError = osError(PyExc_OSError, "ProcessLookupError", "Process not found.")
	PyExc_TimeoutError = osError(PyExc_OSError, "TimeoutError", "Timeout expired.")

	PyExc_EOFError = simpleException(PyExc_Exception, "EOFError", "Read beyond end of file.")
	PyExc_RuntimeError = simpleException(PyExc_Exception, "RuntimeError", "Unspecified run-time error.")
	PyExc_RecursionError = simpleException(PyExc_RuntimeError, "RecursionError", "Recursion limit exceeded.")
	PyExc_PythonFinalizationError = simpleException(PyExc_RuntimeError, "PythonFinalizationError",
		"Operation blocked during Python finalization.")
	PyExc_NotImplementedError = simpleException(PyExc_RuntimeError, "NotImplementedError",
		"Method or function hasn't been implemented yet.")
	PyExc_NameError = complexException(PyExc_Exception, "NameError", 80, exceptionLayout[PyNameErrorObject](),
		NameError_init, nil, nil,
		[]PyMemberDef{objectMember("name", func(e *PyNameErrorObject) *Value { return &e.name }, "name")},
		nil, BaseException_str, nil, "Name not found globally.")
	PyExc_UnboundLocalError = exceptionType(PyExc_NameError, "UnboundLocalError", "Local name referenced but not bound to a value.")
	PyExc_UnboundLocalError.TpNew = nil
	PyExc_AttributeError = complexException(PyExc_Exception, "AttributeError", 88, exceptionLayout[PyAttributeErrorObject](),
		AttributeError_init, nil,
		[]PyMethodDef{
			{MlName: "__getstate__", MlMeth: methNoargs(AttributeError_getstate), MlFlags: METH_NOARGS},
			{MlName: "__reduce__", MlMeth: methNoargs(AttributeError_reduce), MlFlags: METH_NOARGS},
		},
		[]PyMemberDef{
			objectMember("name", func(e *PyAttributeErrorObject) *Value { return &e.name }, "attribute name"),
			objectMember("obj", func(e *PyAttributeErrorObject) *Value { return &e.obj }, "object"),
		},
		nil, BaseException_str, nil, "Attribute not found.")
	PyExc_SyntaxError = complexException(PyExc_Exception, "SyntaxError", 144, exceptionLayout[PySyntaxErrorObject](),
		SyntaxError_init, nil, nil,
		[]PyMemberDef{
			objectMember("msg", func(e *PySyntaxErrorObject) *Value { return &e.msg }, "exception msg"),
			objectMember("filename", func(e *PySyntaxErrorObject) *Value { return &e.filename }, "exception filename"),
			objectMember("lineno", func(e *PySyntaxErrorObject) *Value { return &e.lineno }, "exception lineno"),
			objectMember("offset", func(e *PySyntaxErrorObject) *Value { return &e.offset }, "exception offset"),
			objectMember("text", func(e *PySyntaxErrorObject) *Value { return &e.text }, "exception text"),
			objectMember("end_lineno", func(e *PySyntaxErrorObject) *Value { return &e.endLineno }, "exception end lineno"),
			objectMember("end_offset", func(e *PySyntaxErrorObject) *Value { return &e.endOffset }, "exception end offset"),
			objectMember("print_file_and_line", func(e *PySyntaxErrorObject) *Value { return &e.printFileAndLine },
				"exception print_file_and_line"),
			objectMember("_metadata", func(e *PySyntaxErrorObject) *Value { return &e.metadata }, "exception private metadata"),
		},
		nil, SyntaxError_str, nil, "Invalid syntax.")
	middling := func(b *TypeObject, name, doc string) *TypeObject {
		t := exceptionType(b, name, doc)
		t.TpNew = nil
		return t
	}
	PyExc_IndentationError = middling(PyExc_SyntaxError, "IndentationError", "Improper indentation.")
	PyExc_TabError = middling(PyExc_IndentationError, "TabError", "Improper mixture of spaces and tabs.")
	PyExc_IncompleteInputError = middling(PyExc_SyntaxError, "_IncompleteInputError", "incomplete input.")
	PyExc_LookupError = simpleException(PyExc_Exception, "LookupError", "Base class for lookup errors.")
	PyExc_IndexError = simpleException(PyExc_LookupError, "IndexError", "Sequence index out of range.")
	PyExc_KeyError = complexException(PyExc_LookupError, "KeyError", 72, exceptionLayout[BaseExceptionObject](),
		BaseException_init, nil, nil, nil, nil, KeyError_str, nil, "Mapping key not found.")
	PyExc_ValueError = simpleException(PyExc_Exception, "ValueError", "Inappropriate argument value (of correct type).")
	PyExc_UnicodeError = simpleException(PyExc_ValueError, "UnicodeError", "Unicode related error.")
	// UnicodeError_members are the members of the three types of
	// PyUnicodeErrorObject.
	UnicodeError_members := []PyMemberDef{
		objectMember("encoding", func(e *PyUnicodeErrorObject) *Value { return &e.encoding }, "exception encoding"),
		objectMember("object", func(e *PyUnicodeErrorObject) *Value { return &e.object }, "exception object"),
		ssizeMember("start", func(e *PyUnicodeErrorObject) *int { return &e.start }, "exception start"),
		ssizeMember("end", func(e *PyUnicodeErrorObject) *int { return &e.end }, "exception end"),
		objectMember("reason", func(e *PyUnicodeErrorObject) *Value { return &e.reason }, "exception reason"),
	}
	unicodeError := func(name string, init initproc, str reprfunc, doc string) *TypeObject {
		return complexException(PyExc_UnicodeError, name, 112, exceptionLayout[PyUnicodeErrorObject](),
			init, BaseException_new, nil, UnicodeError_members, nil, str, nil, doc)
	}
	PyExc_UnicodeEncodeError = unicodeError("UnicodeEncodeError", UnicodeEncodeError_init, UnicodeEncodeError_str, "Unicode encoding error.")
	PyExc_UnicodeDecodeError = unicodeError("UnicodeDecodeError", UnicodeDecodeError_init, UnicodeDecodeError_str, "Unicode decoding error.")
	PyExc_UnicodeTranslateError = unicodeError("UnicodeTranslateError", UnicodeTranslateError_init, UnicodeTranslateError_str,
		"Unicode translation error.")
	PyExc_AssertionError = simpleException(PyExc_Exception, "AssertionError", "Assertion failed.")
	PyExc_ArithmeticError = simpleException(PyExc_Exception, "ArithmeticError", "Base class for arithmetic errors.")
	PyExc_FloatingPointError = simpleException(PyExc_ArithmeticError, "FloatingPointError", "Floating-point operation failed.")
	PyExc_OverflowError = simpleException(PyExc_ArithmeticError, "OverflowError", "Result too large to be represented.")
	PyExc_ZeroDivisionError = simpleException(PyExc_ArithmeticError, "ZeroDivisionError",
		"Second argument to a division or modulo operation was zero.")
	PyExc_SystemError = simpleException(PyExc_Exception, "SystemError",
		"Internal error in the Python interpreter.\n\n"+
			"Please report this to the Python maintainer, along with the traceback,\n"+
			"the Python version, and the hardware/OS platform and version.")
	PyExc_ReferenceError = simpleException(PyExc_Exception, "ReferenceError", "Weak ref proxy used after referent went away.")
	PyExc_MemoryError = simpleException(PyExc_Exception, "MemoryError", "Out of memory.")
	PyExc_BufferError = simpleException(PyExc_Exception, "BufferError", "Buffer error.")
	PyExc_Warning = simpleException(PyExc_Exception, "Warning", "Base class for warning categories.")
	PyExc_UserWarning = simpleException(PyExc_Warning, "UserWarning", "Base class for warnings generated by user code.")
	PyExc_DeprecationWarning = simpleException(PyExc_Warning, "DeprecationWarning",
		"Base class for warnings about deprecated features.")
	PyExc_PendingDeprecationWarning = simpleException(PyExc_Warning, "PendingDeprecationWarning",
		"Base class for warnings about features which will be deprecated\nin the future.")
	PyExc_SyntaxWarning = simpleException(PyExc_Warning, "SyntaxWarning", "Base class for warnings about dubious syntax.")
	PyExc_RuntimeWarning = simpleException(PyExc_Warning, "RuntimeWarning",
		"Base class for warnings about dubious runtime behavior.")
	PyExc_FutureWarning = simpleException(PyExc_Warning, "FutureWarning",
		"Base class for warnings about constructs that will change semantically\nin the future.")
	PyExc_ImportWarning = simpleException(PyExc_Warning, "ImportWarning",
		"Base class for warnings about probable mistakes in module imports")
	PyExc_UnicodeWarning = simpleException(PyExc_Warning, "UnicodeWarning",
		"Base class for warnings about Unicode related problems, mostly\nrelated to conversion problems.")
	PyExc_BytesWarning = simpleException(PyExc_Warning, "BytesWarning",
		"Base class for warnings about bytes and buffer related problems, mostly\nrelated to conversion from str or comparing to str.")
	PyExc_EncodingWarning = simpleException(PyExc_Warning, "EncodingWarning",
		"Base class for warnings about encodings.")
	PyExc_ResourceWarning = simpleException(PyExc_Warning, "ResourceWarning",
		"Base class for warnings about resource usage.")

	for _, e := range []*TypeObject{
		// Level 1
		PyExc_BaseException,
		// Level 2: BaseException subclasses
		PyExc_BaseExceptionGroup, PyExc_Exception, PyExc_GeneratorExit, PyExc_KeyboardInterrupt, PyExc_SystemExit,
		// Level 3: Exception(BaseException) subclasses
		PyExc_ArithmeticError, PyExc_AssertionError, PyExc_AttributeError, PyExc_BufferError, PyExc_EOFError,
		PyExc_ImportError, PyExc_LookupError, PyExc_MemoryError, PyExc_NameError, PyExc_OSError,
		PyExc_ReferenceError, PyExc_RuntimeError, PyExc_StopAsyncIteration, PyExc_StopIteration,
		PyExc_SyntaxError, PyExc_SystemError, PyExc_TypeError, PyExc_ValueError, PyExc_Warning,
		// Level 4: ArithmeticError(Exception) subclasses
		PyExc_FloatingPointError, PyExc_OverflowError, PyExc_ZeroDivisionError,
		// Level 4: Warning(Exception) subclasses
		PyExc_BytesWarning, PyExc_DeprecationWarning, PyExc_EncodingWarning, PyExc_FutureWarning,
		PyExc_ImportWarning, PyExc_PendingDeprecationWarning, PyExc_ResourceWarning, PyExc_RuntimeWarning,
		PyExc_SyntaxWarning, PyExc_UnicodeWarning, PyExc_UserWarning,
		// Level 4: OSError(Exception) subclasses
		PyExc_BlockingIOError, PyExc_ChildProcessError, PyExc_ConnectionError, PyExc_FileExistsError,
		PyExc_FileNotFoundError, PyExc_InterruptedError, PyExc_IsADirectoryError, PyExc_NotADirectoryError,
		PyExc_PermissionError, PyExc_ProcessLookupError, PyExc_TimeoutError,
		// Level 4: Other subclasses
		PyExc_IndentationError, PyExc_IncompleteInputError, PyExc_IndexError, PyExc_KeyError,
		PyExc_ImportCycleError, PyExc_ModuleNotFoundError, PyExc_NotImplementedError, PyExc_PythonFinalizationError,
		PyExc_RecursionError, PyExc_UnboundLocalError, PyExc_UnicodeError,
		// Level 5: ConnectionError(OSError) subclasses
		PyExc_BrokenPipeError, PyExc_ConnectionAbortedError, PyExc_ConnectionRefusedError,
		PyExc_ConnectionResetError,
		// Level 5: IndentationError(SyntaxError) subclasses
		PyExc_TabError,
		// Level 5: UnicodeError(ValueError) subclasses
		PyExc_UnicodeDecodeError, PyExc_UnicodeEncodeError, PyExc_UnicodeTranslateError,
	} {
		registerStaticType(e)
		name := e.TpName
		staticExceptions = append(staticExceptions, struct {
			exc  *TypeObject
			name string
		}{e, name})
	}

	// The exceptions of Python/crossinterp_exceptions.h, which
	// _PyXI_InitTypes readies after these.
	init_static_exctypes()
}

// _PyExc_InitTypes sets the vectorcall of the exception types whose
// __new__ and __init__ are BaseException's, once they are ready.
func _PyExc_InitTypes() {
	for _, e := range staticExceptions {
		if isFunc(e.exc.TpNew, BaseException_new) && isFunc(e.exc.TpInit, BaseException_init) {
			e.exc.TpVectorcall = BaseException_vectorcall
		}
	}
}

// ssizeMember returns a member of type Py_T_PYSSIZET.
func ssizeMember[T any](name string, field func(*T) *int, doc string) PyMemberDef {
	return PyMemberDef{
		Name: name,
		Get: func(ts *ThreadState, obj Value) Value {
			return MakeInt(int64(*field(cast[T](obj.O))))
		},
		Set: func(ts *ThreadState, obj, value Value) int {
			if value.IsNULL() {
				PyErr_SetString(ts, PyExc_TypeError, "can't delete numeric/char attribute")
				return -1
			}
			v := PyLong_AsSsize_t(ts, value)
			if v == -1 && PyErr_Occurred(ts) != nil {
				return -1
			}
			*field(cast[T](obj.O)) = v
			return 0
		},
		Doc: doc,
	}
}

// PyErr_NewException makes a new exception class: name is
// "module.classname", base the base class or a tuple of them (Exception
// when NULL), dict the class's namespace.
func PyErr_NewException(ts *ThreadState, name string, base Value, dict *DictObject) Value {
	dot := -1
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '.' {
			dot = i
			break
		}
	}
	if dot < 0 {
		PyErr_SetString(ts, PyExc_SystemError, "PyErr_NewException: name must be module.class")
		return NULL
	}
	if base.IsNULL() {
		base = typeValue(PyExc_Exception)
	}
	if dict == nil {
		dict = newDict()
	}
	r := PyDict_Contains(ts, dict.value(), _Py_ID.__module__.value())
	if r < 0 {
		return NULL
	}
	if r == 0 {
		if PyDict_SetItem(ts, dict.value(), _Py_ID.__module__.value(), PyUnicode_FromString(name[:dot])) != 0 {
			return NULL
		}
	}
	var bases Value
	if PyTuple_Check(base) {
		bases = base
	} else {
		bases = PyTuple_Pack(base)
	}
	// Create a real class.
	return PyObject_Vectorcall(ts, typeValue(&PyType_Type),
		[]Value{PyUnicode_FromString(name[dot+1:]), bases, dict.value()}, nil)
}

// PyErr_NewExceptionWithDoc is PyErr_NewException for a class whose
// __doc__ is doc (NULL: none) (Python/errors.c).
func PyErr_NewExceptionWithDoc(ts *ThreadState, name string, doc cstring,
	base Value, dict *DictObject) Value {
	if dict == nil {
		dict = asDict(PyDict_New())
	}

	if !doc.isNULL() {
		docobj := PyUnicode_FromString(doc.s)
		result := PyDict_SetItemString(ts, dict.value(), "__doc__", docobj)
		if result < 0 {
			return NULL
		}
	}

	return PyErr_NewException(ts, name, base, dict)
}

/* except* (moved from intrinsics.go, its first user) */

// _PyBaseExceptionGroup_Check reports whether x is a BaseExceptionGroup (the
// macro of Include/pyerrors.h).
func _PyBaseExceptionGroup_Check(x Value) bool {
	return PyObject_TypeCheck(x, PyExc_BaseExceptionGroup)
}

// _PyExc_CreateExceptionGroup returns BaseExceptionGroup(msg_str, excs).
func _PyExc_CreateExceptionGroup(ts *ThreadState, msgStr string, excs Value) Value {
	msg := PyUnicode_FromString(msgStr)
	args := PyTuple_Pack(msg, excs)
	result := PyObject_CallObject(ts, typeValue(PyExc_BaseExceptionGroup), args)
	return result
}

// callMethodOneArg is PyObject_CallMethod(obj, name, "(O)", arg) of
// Objects/call.c: obj.name(arg), with callmethod's check that the attribute
// is callable. orochi: PyObject_CallMethod's format strings are not
// translated; "(O)" calls the attribute with arg.
func callMethodOneArg(ts *ThreadState, obj Value, name string, arg Value) Value {
	callable := PyObject_GetAttrString(ts, obj, name)
	if callable.IsNULL() {
		return NULL
	}
	if !PyCallable_Check(callable) {
		PyErr_Format(ts, PyExc_TypeError,
			"attribute of type '%.200s' is not callable",
			Py_TYPE(callable).TpName)
		return NULL
	}
	return PyObject_CallOneArg(ts, callable, arg)
}

func exceptiongroup_subset(ts *ThreadState, _orig *PyBaseExceptionGroupObject, excs Value, result *Value) int {
	/* Sets *result to an ExceptionGroup wrapping excs with metadata from
	 * _orig. If excs is empty, sets *result to NULL.
	 * Returns 0 on success and -1 on error.

	 * This function is used by split() to construct the match/rest parts,
	 * so excs is the matching or non-matching sub-sequence of orig->excs
	 * (this function does not verify that it is a subsequence).
	 */
	orig := valueOf(_orig)

	*result = NULL
	numExcs := PySequence_Size(ts, excs)
	if numExcs < 0 {
		return -1
	} else if numExcs == 0 {
		return 0
	}

	eg := callMethodOneArg(ts, orig, "derive", excs)
	if eg.IsNULL() {
		return -1
	}

	if !_PyBaseExceptionGroup_Check(eg) {
		PyErr_SetString(ts, PyExc_TypeError,
			"derive must return an instance of BaseExceptionGroup")
		return -1
	}

	/* Now we hold a reference to the new eg */

	tb := PyException_GetTraceback(orig)
	if !tb.IsNULL() {
		res := PyException_SetTraceback(ts, eg, tb)
		if res < 0 {
			return -1
		}
	}
	PyException_SetContext(eg, PyException_GetContext(orig))
	PyException_SetCause(eg, PyException_GetCause(orig))

	var notes Value
	if PyObject_GetOptionalAttr(ts, orig, _Py_ID.__notes__.value(), &notes) < 0 {
		return -1
	}
	if !notes.IsNULL() {
		if PySequence_Check(notes) {
			/* Make a copy so the parts have independent notes lists. */
			notesCopy := PySequence_List(ts, notes)
			if notesCopy.IsNULL() {
				return -1
			}
			res := PyObject_SetAttr(ts, eg, _Py_ID.__notes__.value(), notesCopy)
			if res < 0 {
				return -1
			}
		}
		/* else: __notes__ is supposed to be a list, and split() is not a
		 * good place to report earlier user errors, so we just ignore
		 * notes of non-sequence type.
		 */
	}

	*result = eg
	return 0
}

// _exceptiongroup_split_matcher_type is how split() matches the leaf
// exceptions.
type _exceptiongroup_split_matcher_type int

const (
	/* Exception type or tuple of thereof */
	EXCEPTION_GROUP_MATCH_BY_TYPE _exceptiongroup_split_matcher_type = 0
	/* A PyFunction returning True for matching exceptions */
	EXCEPTION_GROUP_MATCH_BY_PREDICATE _exceptiongroup_split_matcher_type = 1
	/* A set of the IDs of leaf exceptions to include in the result.
	 * This matcher type is used internally by the interpreter
	 * to construct reraised exceptions.
	 */
	EXCEPTION_GROUP_MATCH_INSTANCE_IDS _exceptiongroup_split_matcher_type = 2
)

func get_matcher_type(ts *ThreadState, value Value, typ *_exceptiongroup_split_matcher_type) int {
	if PyCallable_Check(value) && !PyType_Check(value) {
		*typ = EXCEPTION_GROUP_MATCH_BY_PREDICATE
		return 0
	}

	if PyExceptionClass_Check(value) {
		*typ = EXCEPTION_GROUP_MATCH_BY_TYPE
		return 0
	}

	if PyTuple_CheckExact(value) {
		n := PyTuple_GET_SIZE(asTuple(value))
		for i := 0; i < n; i++ {
			if !PyExceptionClass_Check(asTuple(value).ObItem[i]) {
				goto error
			}
		}
		*typ = EXCEPTION_GROUP_MATCH_BY_TYPE
		return 0
	}

error:
	PyErr_SetString(ts, PyExc_TypeError,
		"expected an exception type, a tuple of exception types, or a callable (other than a class)")
	return -1
}

// exceptionLeafID is PyLong_FromVoidPtr(exc) of Objects/longobject.c: the
// address of the object of the exception exc as an int, which identifies
// it in a set of leaf ids. orochi: Go's collector does not move heap
// objects, and the exceptions whose ids are in the set stay referenced
// while it is in use.
func exceptionLeafID(exc Value) Value {
	return MakeInt(int64(uintptr(unsafe.Pointer(exc.O))))
}

func exceptiongroup_split_check_match(ts *ThreadState, exc Value, matcherType _exceptiongroup_split_matcher_type, matcherValue Value) int {
	switch matcherType {
	case EXCEPTION_GROUP_MATCH_BY_TYPE:
		return b2i(PyErr_GivenExceptionMatches(ts, exc, matcherValue))
	case EXCEPTION_GROUP_MATCH_BY_PREDICATE:
		excMatches := PyObject_CallOneArg(ts, matcherValue, exc)
		if excMatches.IsNULL() {
			return -1
		}
		isTrue := PyObject_IsTrue(ts, excMatches)
		return isTrue
	case EXCEPTION_GROUP_MATCH_INSTANCE_IDS:
		if !_PyBaseExceptionGroup_Check(exc) {
			excID := exceptionLeafID(exc)
			res := PySet_Contains(ts, matcherValue, excID)
			return res
		}
		return 0
	}
	return 0
}

// _exceptiongroup_split_result is the result of exceptiongroup_split_recursive.
type _exceptiongroup_split_result struct {
	match Value
	rest  Value
}

func exceptiongroup_split_recursive(ts *ThreadState, exc Value,
	matcherType _exceptiongroup_split_matcher_type,
	matcherValue Value,
	constructRest bool,
	result *_exceptiongroup_split_result) int {
	result.match = NULL
	result.rest = NULL

	isMatch := exceptiongroup_split_check_match(ts, exc, matcherType, matcherValue)
	if isMatch < 0 {
		return -1
	}

	if isMatch != 0 {
		/* Full match */
		result.match = exc
		return 0
	} else if !_PyBaseExceptionGroup_Check(exc) {
		/* Leaf exception and no match */
		if constructRest {
			result.rest = exc
		}
		return 0
	}

	/* Partial match */

	eg := cast[PyBaseExceptionGroupObject](exc.O)
	numExcs := PyTuple_GET_SIZE(asTuple(eg.excs))

	retval := -1
	matchList := PyList_New(0)

	var restList *ListObject
	if constructRest {
		restList = PyList_New(0)
	}
	/* recursive calls */
	for i := 0; i < numExcs; i++ {
		e := asTuple(eg.excs).ObItem[i]
		var recResult _exceptiongroup_split_result
		if _Py_EnterRecursiveVisit(ts, " in exceptiongroup_split_recursive") != 0 {
			goto done
		}
		if exceptiongroup_split_recursive(ts, e, matcherType, matcherValue, constructRest, &recResult) < 0 {
			_Py_LeaveRecursiveCall(ts)
			goto done
		}
		_Py_LeaveRecursiveCall(ts)
		if !recResult.match.IsNULL() {
			if PyList_Append(ts, matchList.value(), recResult.match) < 0 {
				goto done
			}
		}
		if !recResult.rest.IsNULL() {
			if PyList_Append(ts, restList.value(), recResult.rest) < 0 {
				goto done
			}
		}
	}

	/* construct result */
	if exceptiongroup_subset(ts, eg, matchList.value(), &result.match) < 0 {
		goto done
	}

	if constructRest {
		if exceptiongroup_subset(ts, eg, restList.value(), &result.rest) < 0 {
			result.match = NULL
			goto done
		}
	}
	retval = 0
done:
	if retval < 0 {
		result.match = NULL
		result.rest = NULL
	}
	return retval
}

// BaseExceptionGroup_split_impl is BaseExceptionGroup.split(matcher_value).
func BaseExceptionGroup_split_impl(ts *ThreadState, self *PyBaseExceptionGroupObject, matcherValue Value) Value {
	var matcherType _exceptiongroup_split_matcher_type
	if get_matcher_type(ts, matcherValue, &matcherType) < 0 {
		return NULL
	}

	var splitResult _exceptiongroup_split_result
	constructRest := true
	if exceptiongroup_split_recursive(ts, valueOf(self), matcherType, matcherValue,
		constructRest, &splitResult) < 0 {
		return NULL
	}

	match, rest := splitResult.match, splitResult.rest
	if match.IsNULL() {
		match = Py_None
	}
	if rest.IsNULL() {
		rest = Py_None
	}
	result := PyTuple_Pack(match, rest)
	return result
}

// BaseExceptionGroup_split is the METH_O function of split (Argument
// Clinic's wrapper of BaseExceptionGroup_split_impl).
func BaseExceptionGroup_split(ts *ThreadState, self, matcherValue Value) Value {
	return BaseExceptionGroup_split_impl(ts, cast[PyBaseExceptionGroupObject](self.O), matcherValue)
}

// BaseExceptionGroup_subgroup_impl is
// BaseExceptionGroup.subgroup(matcher_value).
func BaseExceptionGroup_subgroup_impl(ts *ThreadState, self *PyBaseExceptionGroupObject, matcherValue Value) Value {
	var matcherType _exceptiongroup_split_matcher_type
	if get_matcher_type(ts, matcherValue, &matcherType) < 0 {
		return NULL
	}

	var splitResult _exceptiongroup_split_result
	constructRest := false
	if exceptiongroup_split_recursive(ts, valueOf(self), matcherType, matcherValue,
		constructRest, &splitResult) < 0 {
		return NULL
	}

	result := splitResult.match
	if result.IsNULL() {
		result = Py_None
	}
	return result
}

// BaseExceptionGroup_subgroup is the METH_O function of subgroup (Argument
// Clinic's wrapper of BaseExceptionGroup_subgroup_impl).
func BaseExceptionGroup_subgroup(ts *ThreadState, self, matcherValue Value) Value {
	return BaseExceptionGroup_subgroup_impl(ts, cast[PyBaseExceptionGroupObject](self.O), matcherValue)
}

func collect_exception_group_leaf_ids(ts *ThreadState, exc, leafIDs Value) int {
	if Is(exc, Py_None) {
		return 0
	}

	/* Add IDs of all leaf exceptions in exc to the leaf_ids set */

	if !_PyBaseExceptionGroup_Check(exc) {
		excID := exceptionLeafID(exc)
		res := PySet_Add(ts, leafIDs, excID)
		return res
	}
	eg := cast[PyBaseExceptionGroupObject](exc.O)
	numExcs := PyTuple_GET_SIZE(asTuple(eg.excs))
	/* recursive calls */
	for i := 0; i < numExcs; i++ {
		e := asTuple(eg.excs).ObItem[i]
		if _Py_EnterRecursiveVisit(ts, " in collect_exception_group_leaf_ids") != 0 {
			return -1
		}
		res := collect_exception_group_leaf_ids(ts, e, leafIDs)
		_Py_LeaveRecursiveCall(ts)
		if res < 0 {
			return -1
		}
	}
	return 0
}

// exception_group_projection is used by the interpreter to construct
// reraised exception groups. It takes an exception group eg and a list of
// exception groups keep and returns the sub-exception group of eg which
// contains all leaf exceptions that are contained in any exception group in
// keep.
func exception_group_projection(ts *ThreadState, eg, keep Value) Value {
	leafIDs := PySet_New(ts, NULL)
	if leafIDs.IsNULL() {
		return NULL
	}

	n := PyList_GET_SIZE(asList(keep))
	for i := 0; i < n; i++ {
		e := asList(keep).ObItem[i]
		if collect_exception_group_leaf_ids(ts, e, leafIDs) < 0 {
			return NULL
		}
	}

	var splitResult _exceptiongroup_split_result
	constructRest := false
	err := exceptiongroup_split_recursive(ts, eg, EXCEPTION_GROUP_MATCH_INSTANCE_IDS, leafIDs,
		constructRest, &splitResult)
	if err < 0 {
		return NULL
	}

	result := splitResult.match
	if result.IsNULL() {
		result = Py_None
	}
	return result
}

func is_same_exception_metadata(exc1, exc2 Value) bool {
	e1 := asBaseException(exc1)
	e2 := asBaseException(exc2)

	return Is(e1.notes, e2.notes) &&
		Is(e1.traceback, e2.traceback) &&
		Is(e1.cause, e2.cause) &&
		Is(e1.context, e2.context)
}

// _PyExc_PrepReraiseStar is used by the interpreter to calculate the
// exception group to be raised at the end of a try-except* construct.
//
// orig: the original except that was caught.
// excs: a list of exceptions that were raised/reraised in the except*
// clauses.
//
// Calculates an exception group to raise. It contains all exceptions in
// excs, where those that were reraised have same nesting structure as in
// orig, and those that were raised (if any) are added as siblings in a new
// EG.
//
// Returns NULL and sets an exception on failure.
func _PyExc_PrepReraiseStar(ts *ThreadState, orig, excs Value) Value {
	/* orig must be a raised & caught exception, so it has a traceback */

	numexcs := PyList_GET_SIZE(asList(excs))

	if numexcs == 0 {
		return Py_None
	}

	// orochi: C only asserts what the items are, and checks them in
	// PyUnstable_Exc_PrepReraiseStar. A jump by frame.f_lineno can put another
	// list here.
	for i, e := range asList(excs).ObItem {
		if e.IsNULL() || !PyExceptionInstance_Check(e) && !Is(e, Py_None) {
			return PyErr_Format(ts, PyExc_TypeError, "item %zd of excs is not an exception", i)
		}
	}

	if !_PyBaseExceptionGroup_Check(orig) {
		/* a naked exception was caught and wrapped. Only one except* clause
		 * could have executed,so there is at most one exception to raise.
		 */
		e := asList(excs).ObItem[0]
		return e
	}

	raisedList := PyList_New(0)
	reraisedList := PyList_New(0)

	/* Now we are holding refs to raised_list and reraised_list */

	var result Value

	/* Split excs into raised and reraised by comparing metadata with orig */
	for i := 0; i < numexcs; i++ {
		e := asList(excs).ObItem[i]
		if Is(e, Py_None) {
			continue
		}
		isReraise := is_same_exception_metadata(e, orig)
		appendList := raisedList
		if isReraise {
			appendList = reraisedList
		}
		if PyList_Append(ts, appendList.value(), e) < 0 {
			return NULL
		}
	}

	reraisedEg := exception_group_projection(ts, orig, reraisedList.value())
	if reraisedEg.IsNULL() {
		return NULL
	}

	numRaised := PyList_GET_SIZE(raisedList)
	if numRaised == 0 {
		result = reraisedEg
	} else if numRaised > 0 {
		res := 0
		if !Is(reraisedEg, Py_None) {
			res = PyList_Append(ts, raisedList.value(), reraisedEg)
		}
		if res < 0 {
			return NULL
		}
		if PyList_GET_SIZE(raisedList) > 1 {
			result = _PyExc_CreateExceptionGroup(ts, "", raisedList.value())
		} else {
			result = raisedList.ObItem[0]
		}
		if result.IsNULL() {
			return NULL
		}
	}

	return result
}
