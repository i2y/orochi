// The exceptions that Python code raises in validators, and SchemaError.
// Translates src/errors/value_exception.rs, the class SchemaError of
// src/build_tools.rs and convert_err of src/validators/function.rs.

package pydantic

import (
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

/* ----- PydanticOmit, PydanticUseDefault */

func init() {
	marker := func(id classID, name string) {
		sig := signature{function: name + ".__new__"}
		text := func(*TS, Value) Value { return vm.PyUnicode_FromString(name + "()") }
		registerClass(id, &classSpec{
			name:          name,
			base:          func(*TS) *vm.TypeObject { return vm.PyExc_Exception },
			basicsize:     80,
			textSignature: "()",
			slots: func(t *vm.TypeObject) {
				t.TpNew = func(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
					if !sig.parseTuple(ts, args, kwds, nil) {
						return vm.NULL
					}
					return newException(ts, t)
				}
				t.TpRepr = text
				t.TpStr = text
			},
		})
	}
	marker(classPydanticOmit, "PydanticOmit")
	marker(classPydanticUseDefault, "PydanticUseDefault")
}

// newException returns a new instance of the exception class t without
// arguments. The args that Python code gives come from
// BaseException.__init__, so an exception made here has none.
func newException(ts *TS, t *vm.TypeObject) Value { return vm.BaseException_new(ts, t, nil, nil) }

/* ----- PydanticCustomError */

// customErrorObject is PydanticCustomError.
type customErrorObject struct {
	vm.BaseExceptionObject
	errorType       string
	messageTemplate string
	context         Value // a dict or NULL
}

var customErrorNew = signature{
	function:       "PydanticCustomError.__new__",
	positional:     []string{"error_type", "message_template", "context"},
	positionalOnly: 3,
	required:       2,
}

func init() {
	registerClass(classPydanticCustomError, &classSpec{
		name:          "PydanticCustomError",
		base:          func(*TS) *vm.TypeObject { return vm.PyExc_ValueError },
		subclass:      true,
		basicsize:     128,
		layout:        vm.ExceptionLayoutOf[customErrorObject](),
		textSignature: "(error_type, message_template, context=None, /)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = newCustomErrorObject
			t.TpRepr = func(ts *TS, self Value) Value {
				e := vm.ObjectOf[customErrorObject](self)
				message, ok := formatMessage(ts, e.messageTemplate, e.context)
				if !ok {
					return vm.NULL
				}
				return errorRepr(ts, message, e.errorType, e.context)
			}
			t.TpStr = customErrorMessage
			t.TpMethods = []vm.PyMethodDef{
				noargs("message", customErrorMessage),
				noargs("__reduce__", customErrorReduce),
			}
			t.TpGetset = []vm.PyGetSetDef{
				getter("type", func(e *customErrorObject) Value { return vm.PyUnicode_FromString(e.errorType) }),
				getter("message_template", func(e *customErrorObject) Value {
					return vm.PyUnicode_FromString(e.messageTemplate)
				}),
				getter("context", func(e *customErrorObject) Value { return orNone(e.context) }),
			}
		},
	})
}

// noargs describes a method without parameters and without a docstring.
func noargs(name string, f func(ts *TS, self Value) Value) vm.PyMethodDef {
	return vm.PyMethodDef{
		MlName: name, MlMeth: vm.MethNoargs(f), MlFlags: vm.METH_NOARGS, MlDoc: name + "($self)\n--\n\n",
	}
}

// getter describes a read-only attribute (#[getter]) of the instances T.
func getter[T any](name string, get func(self *T) Value) vm.PyGetSetDef {
	return vm.PyGetSetDef{
		Name: name,
		Get:  func(_ *TS, self Value, _ any) Value { return get(vm.ObjectOf[T](self)) },
	}
}

func orNone(v Value) Value {
	if v.IsNULL() {
		return vm.Py_None
	}
	return v
}

func newCustomErrorObject(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
	var a [3]Value
	if !customErrorNew.parseTuple(ts, args, kwds, a[:]) {
		return vm.NULL
	}
	errorTypeName, ok := argStr(ts, a[0], "error_type")
	if !ok {
		return vm.NULL
	}
	messageTemplate, ok := argStr(ts, a[1], "message_template")
	if !ok {
		return vm.NULL
	}
	context, ok := argOptDict(ts, a[2], "context")
	if !ok {
		return vm.NULL
	}
	return makeCustomError(ts, t, errorTypeName, messageTemplate, context)
}

func makeCustomError(ts *TS, t *vm.TypeObject, errorTypeName, messageTemplate string, context Value) Value {
	self := newException(ts, t)
	if self.IsNULL() {
		return vm.NULL
	}
	e := vm.ObjectOf[customErrorObject](self)
	e.errorType, e.messageTemplate, e.context = errorTypeName, messageTemplate, context
	return self
}

func customErrorMessage(ts *TS, self Value) Value {
	e := vm.ObjectOf[customErrorObject](self)
	message, ok := formatMessage(ts, e.messageTemplate, e.context)
	if !ok {
		return vm.NULL
	}
	return vm.PyUnicode_FromString(message)
}

// errorRepr is the repr of a custom or a known error.
func errorRepr(ts *TS, message, errorTypeName string, context Value) Value {
	return vm.PyUnicode_FromString(message + " [type=" + errorTypeName + ", context=" +
		displayObject(ts, orNone(context)) + "]")
}

func customErrorReduce(ts *TS, self Value) Value {
	e := vm.ObjectOf[customErrorObject](self)
	args := vm.PyObject_GetAttr(ts, self, strArgs.value(ts))
	if args.IsNULL() {
		return vm.NULL
	}
	if !vm.PyTuple_Check(args) {
		notInstance(ts, args, "tuple")
		return vm.NULL
	}
	// args are the arguments that the __new__ of a subclass got, which can be
	// others than those of the class here.
	if len(vm.ObjectOf[vm.TupleObject](args).ObItem) == 0 {
		name, template := vm.PyUnicode_FromString(e.errorType), vm.PyUnicode_FromString(e.messageTemplate)
		if e.context.IsNULL() {
			args = vm.PyTuple_Pack(name, template)
		} else {
			args = vm.PyTuple_Pack(name, template, e.context)
		}
	}
	class := vm.TypeValue(vm.Py_TYPE(self))
	var dict Value
	if vm.PyObject_GetOptionalAttr(ts, self, strDunderDict.value(ts), &dict) < 0 {
		return vm.NULL
	}
	if !dict.IsNULL() {
		switch vm.PyObject_IsTrue(ts, dict) {
		case -1:
			return vm.NULL
		case 1:
			return vm.PyTuple_Pack(class, args, dict)
		}
	}
	return vm.PyTuple_Pack(class, args)
}

// formatMessage is PydanticCustomError::format_message: the template with the
// items of the dict context, which can be NULL, in the places of their keys.
// It returns false with an exception set on failure.
func formatMessage(ts *TS, template string, context Value) (string, bool) {
	message := template
	if context.IsNULL() {
		return message, true
	}
	size := vm.PyDict_Size(ts, context)
	var key, value Value
	for pos := 0; vm.PyDict_Next(context, &pos, &key, &value); {
		if vm.X_Py_CheckVisit(ts) {
			return "", false
		}
		if !vm.PyUnicode_Check(key) {
			notInstance(ts, key, "str")
			return "", false
		}
		name, ok := strUTF8(ts, key)
		if !ok {
			return "", false
		}
		name = "{" + name + "}"
		// The crate makes the text of each value, also of one that has no place
		// in the message: the text of an object can have effects.
		var text string
		if vm.PyUnicode_Check(value) {
			if text, ok = strUTF8(ts, value); !ok {
				return "", false
			}
		} else if n, isInt := tryI64(ts, value); isInt {
			text = strconv.FormatInt(n, 10)
		} else {
			text = displayObject(ts, value)
		}
		n := strings.Count(message, name)
		if grown := n * (len(text) - len(name)); grown > 0 && !vm.X_PyMem_Fits(len(message)+grown) {
			// orochi: a text can have the place of the next one many times.
			vm.PyErr_NoMemory(ts)
			return "", false
		}
		message = strings.ReplaceAll(message, name, text)
		if vm.PyDict_Size(ts, context) != size {
			// orochi: the crate panics (pyo3's PanicException).
			setError(ts, vm.PyExc_RuntimeError, "dictionary changed size during iteration")
			return "", false
		}
	}
	return message, true
}

/* ----- PydanticKnownError */

// knownErrorObject is PydanticKnownError.
type knownErrorObject struct {
	vm.BaseExceptionObject
	errorType errorType
}

var knownErrorNew = signature{
	function:       "PydanticKnownError.__new__",
	positional:     []string{"error_type", "context"},
	positionalOnly: 2,
	required:       1,
}

func init() {
	registerClass(classPydanticKnownError, &classSpec{
		name:          "PydanticKnownError",
		base:          func(*TS) *vm.TypeObject { return vm.PyExc_ValueError },
		basicsize:     152,
		layout:        vm.ExceptionLayoutOf[knownErrorObject](),
		textSignature: "(error_type, context=None, /)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = newKnownErrorObject
			t.TpRepr = func(ts *TS, self Value) Value {
				t := vm.ObjectOf[knownErrorObject](self).errorType
				message, ok := t.renderMessage(ts, true)
				if !ok {
					return vm.NULL
				}
				context := t.contextDict(ts)
				if context.IsNULL() {
					return vm.NULL
				}
				return errorRepr(ts, message, t.typeString(), context)
			}
			t.TpStr = knownErrorMessage
			t.TpMethods = []vm.PyMethodDef{noargs("message", knownErrorMessage)}
			t.TpGetset = []vm.PyGetSetDef{
				getter("type", func(e *knownErrorObject) Value { return vm.PyUnicode_FromString(e.errorType.typeString()) }),
				getter("message_template", func(e *knownErrorObject) Value {
					return vm.PyUnicode_FromString(e.errorType.messageTemplate(true))
				}),
				{Name: "context", Get: func(ts *TS, self Value, _ any) Value {
					return vm.ObjectOf[knownErrorObject](self).errorType.contextDict(ts)
				}},
			}
		},
	})
}

func newKnownErrorObject(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
	var a [2]Value
	if !knownErrorNew.parseTuple(ts, args, kwds, a[:]) {
		return vm.NULL
	}
	name, ok := argStr(ts, a[0], "error_type")
	if !ok {
		return vm.NULL
	}
	context, ok := argOptDict(ts, a[1], "context")
	if !ok {
		return vm.NULL
	}
	typ, ok := errorTypeFromPython(ts, name, context)
	if !ok {
		return vm.NULL
	}
	self := newException(ts, t)
	if !self.IsNULL() {
		vm.ObjectOf[knownErrorObject](self).errorType = typ
	}
	return self
}

func knownErrorMessage(ts *TS, self Value) Value {
	message, ok := vm.ObjectOf[knownErrorObject](self).errorType.renderMessage(ts, true)
	if !ok {
		return vm.NULL
	}
	return vm.PyUnicode_FromString(message)
}

/* ----- exceptions as errors of a validator */

// convertErr is convert_err: the error of a validator whose Python function
// raised the exception that is set, for the input value. Only a ValueError
// (also a PydanticCustomError or a ValidationError) and an AssertionError are
// errors of the input; a TypeError is not, so that wrong function signatures
// show. The exception stays set when the result is errInternal.
func convertErr(ts *TS, value inputValue) *valError {
	kind := kindValueError
	switch {
	case vm.PyErr_ExceptionMatches(ts, vm.PyExc_ValueError):
	case vm.PyErr_ExceptionMatches(ts, vm.PyExc_AssertionError):
		kind = kindAssertionError
	case vm.PyErr_ExceptionMatches(ts, class(ts, classPydanticOmit)):
		vm.X_PyErr_Clear(ts)
		return errOmit
	case vm.PyErr_ExceptionMatches(ts, class(ts, classPydanticUseDefault)):
		vm.X_PyErr_Clear(ts)
		return errUseDefault
	default:
		return errInternal
	}
	exc := vm.PyErr_GetRaisedException(ts)
	if kind == kindValueError {
		switch {
		case isInstanceOf(ts, exc, classPydanticCustomError):
			e := vm.ObjectOf[customErrorObject](exc)
			return newValErrorValue(errCustomError(e.errorType, e.messageTemplate, e.context), value)
		case isInstanceOf(ts, exc, classPydanticKnownError):
			return newValErrorValue(vm.ObjectOf[knownErrorObject](exc).errorType, value)
		case isInstanceOf(ts, exc, classValidationError):
			return vm.ObjectOf[validationErrorObject](exc).toValError()
		}
	}
	// The message is made when somebody asks for it, but an exception whose
	// text fails or has no UTF-8 form is an error now.
	text := vm.PyObject_Str(ts, exc)
	if text.IsNULL() {
		return errInternal
	}
	if _, ok := strUTF8(ts, text); !ok {
		return errInternal
	}
	return newValErrorValue(newErrorType1(kind, objectValue(exc)), value)
}

/* ----- SchemaError */

// schemaErrorObject is SchemaError: a message, or the errors of a schema that
// was validated.
type schemaErrorObject struct {
	vm.BaseExceptionObject
	message string
	errors  *errorReport
}

var schemaErrorNew = signature{
	function:   "SchemaError.__new__",
	positional: []string{"message"},
	required:   1,
}

func init() {
	registerClass(classSchemaError, &classSpec{
		name:          "SchemaError",
		base:          func(*TS) *vm.TypeObject { return vm.PyExc_Exception },
		basicsize:     120,
		layout:        vm.ExceptionLayoutOf[schemaErrorObject](),
		textSignature: "(message)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = newSchemaErrorObject
			t.TpRepr = func(ts *TS, self Value) Value {
				e := vm.ObjectOf[schemaErrorObject](self)
				if e.errors != nil {
					return e.errors.display(ts, "Invalid Schema:", false)
				}
				return vm.PyUnicode_FromString("SchemaError(" + rustDebugString(e.message) + ")")
			}
			t.TpStr = func(ts *TS, self Value) Value {
				e := vm.ObjectOf[schemaErrorObject](self)
				if e.errors != nil {
					return e.errors.display(ts, "Invalid Schema:", false)
				}
				return vm.PyUnicode_FromString(e.message)
			}
			t.TpMethods = []vm.PyMethodDef{
				noargs("error_count", func(_ *TS, self Value) Value {
					e := vm.ObjectOf[schemaErrorObject](self)
					if e.errors == nil {
						return vm.PyLong_FromLong(0)
					}
					return vm.PyLong_FromLong(int64(len(e.errors.lines)))
				}),
				noargs("errors", func(ts *TS, self Value) Value {
					e := vm.ObjectOf[schemaErrorObject](self)
					if e.errors == nil {
						return vm.ValueOf(vm.PyList_New(0))
					}
					return e.errors.list(ts, false, false, true)
				}),
			}
		},
	})
}

func newSchemaErrorObject(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
	var a [1]Value
	if !schemaErrorNew.parseTuple(ts, args, kwds, a[:]) {
		return vm.NULL
	}
	message, ok := argStr(ts, a[0], "message")
	if !ok {
		return vm.NULL
	}
	self := newException(ts, t)
	if !self.IsNULL() {
		vm.ObjectOf[schemaErrorObject](self).message = message
	}
	return self
}

// raiseSchemaValError is SchemaError::from_val_error: it raises the
// SchemaError for the errors that a schema has. It returns false.
func raiseSchemaValError(ts *TS, e *valError) bool {
	switch e.kind {
	case omitErr:
		return raiseSchemaError(ts, "Unexpected Omit error.")
	case useDefaultErr:
		return raiseSchemaError(ts, "Unexpected UseDefault error.")
	case lineErrors:
		report := newErrorReport(ts, vm.PyUnicode_FromString("Schema"), inputPython, e, nil, false)
		if report == nil {
			return false
		}
		self := newException(ts, class(ts, classSchemaError))
		if !self.IsNULL() {
			vm.ObjectOf[schemaErrorObject](self).errors = report
			vm.PyErr_SetRaisedException(ts, self)
		}
	}
	return false
}
