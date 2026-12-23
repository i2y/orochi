// Translates pydantic-core's src/serializers/errors.rs.

package pydantic

import (
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// The prefixes of messages of a jsonWriter that become an exception of their
// own (UNEXPECTED_TYPE_SER_MARKER and SERIALIZATION_ERR_MARKER).
const (
	unexpectedTypeMarker   = "__PydanticSerializationUnexpectedValue__"
	serializationErrMarker = "__PydanticSerializationError__"
)

// serErrorMessage returns the message of the failure of a function that wrote
// to w, and clears the exception if there is one (py_err_se_err).
func serErrorMessage(ts *TS, w *jsonWriter) string {
	if w.failed {
		return w.err
	}
	return takeErrorText(ts)
}

// raiseJSONError raises the exception for the failure of a function that
// wrote to w (se_err_py_err), and returns NULL.
//
// orochi: a MemoryError stays what it is, so that a program can catch that of the
// memory limit. The crate ends the process when its own memory runs out, and
// makes the text of an error of a MemoryError that Python code raises.
func raiseJSONError(ts *TS, w *jsonWriter) Value {
	if !w.failed && vm.PyErr_Occurred(ts) == vm.PyExc_MemoryError {
		return vm.NULL
	}
	s := serErrorMessage(ts, w)
	if msg, ok := strings.CutPrefix(s, unexpectedTypeMarker); ok {
		raiseUnexpectedValue(ts, &unexpectedValue{message: msg, hasMessage: msg != ""})
	} else if msg, ok := strings.CutPrefix(s, serializationErrMarker); ok {
		raiseSerializationError(ts, msg)
	} else {
		raiseSerializationError(ts, "Error serializing to JSON: "+s)
	}
	return vm.NULL
}

// raiseNulError raises the ValueError for a text that cannot become a C
// string since it has a NUL.
func raiseNulError(ts *TS, s string) bool {
	vm.PyErr_SetString(ts, vm.PyExc_ValueError,
		"nul byte found in provided data at position: "+strconv.Itoa(strings.IndexByte(s, 0)))
	return false
}

// serializationErrorObject is an instance of PydanticSerializationError.
type serializationErrorObject struct {
	vm.BaseExceptionObject
	message string
}

// raiseSerializationError raises PydanticSerializationError(message) and
// returns false.
func raiseSerializationError(ts *TS, message string) bool {
	t := class(ts, classPydanticSerializationError)
	exc := newSerializationError(ts, t, vm.ObjectOf[vm.TupleObject](vm.PyTuple_Pack(vm.PyUnicode_FromString(message))), message)
	if !exc.IsNULL() {
		vm.PyErr_SetObject(ts, t, exc)
	}
	return false
}

func newSerializationError(ts *TS, t *vm.TypeObject, args *vm.TupleObject, message string) Value {
	exc := vm.BaseException_new(ts, t, args, nil)
	if !exc.IsNULL() {
		vm.ObjectOf[serializationErrorObject](exc).message = message
	}
	return exc
}

var serializationErrorArgs = signature{
	function: "PydanticSerializationError.__new__", positional: []string{"message"}, positionalOnly: 1, required: 1,
}

var unexpectedValueArgs = signature{
	function:   "PydanticSerializationUnexpectedValue.__new__",
	positional: []string{"message", "field_name", "field_type", "input_value"}, positionalOnly: 4,
}

func init() {
	message := func(self Value) string { return vm.ObjectOf[serializationErrorObject](self).message }
	registerClass(classPydanticSerializationError, &classSpec{
		name:          "PydanticSerializationError",
		base:          func(*TS) *vm.TypeObject { return vm.PyExc_ValueError },
		basicsize:     96,
		layout:        vm.ExceptionLayoutOf[serializationErrorObject](),
		textSignature: "(message, /)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = func(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
				var v [1]Value
				if !serializationErrorArgs.parseTuple(ts, args, kwds, v[:]) {
					return vm.NULL
				}
				s, ok := argStr(ts, v[0], "message")
				if !ok {
					return vm.NULL
				}
				return newSerializationError(ts, t, args, s)
			}
			t.TpInit = exceptionNoInit
			t.TpStr = func(ts *TS, self Value) Value { return vm.PyUnicode_FromString(message(self)) }
			t.TpRepr = func(ts *TS, self Value) Value {
				return vm.PyUnicode_FromString("PydanticSerializationError(" + message(self) + ")")
			}
		},
	})
}

// exceptionNoInit is the __init__ of an exception that Rust defines: __new__
// has done all.
func exceptionNoInit(*TS, Value, *vm.TupleObject, *vm.DictObject) int { return 0 }

// unexpectedValue is the content of a PydanticSerializationUnexpectedValue,
// which a warning is until its text is needed.
type unexpectedValue struct {
	message    string
	hasMessage bool
	// unionErrors are the exceptions of the choices of a union, whose texts
	// make the message (UnexpectedValueMessage::UnionErrors).
	unionErrors []Value

	fieldName    Value // a str, or NULL
	fieldType    string
	hasFieldType bool
	inputValue   Value // or NULL
}

// unexpectedValueObject is an instance of
// PydanticSerializationUnexpectedValue.
type unexpectedValueObject struct {
	vm.BaseExceptionObject
	unexpectedValue
}

// text returns the message, or false when there is none.
func (u *unexpectedValue) text(ts *TS) (string, bool) {
	if u.unionErrors == nil {
		return u.message, u.hasMessage
	}
	texts := make([]string, len(u.unionErrors))
	for i, err := range u.unionErrors {
		vm.PyErr_SetRaisedException(ts, err)
		texts[i] = takeErrorText(ts)
	}
	return strings.Join(texts, "\n"), true
}

func (u *unexpectedValue) str(ts *TS) string {
	message, _ := u.text(ts)
	var b strings.Builder
	b.WriteString(message)
	if u.hasFieldType {
		if message != "" {
			b.WriteString(": ")
		}
		b.WriteString("Expected `" + u.fieldType + "`")
		if !u.inputValue.IsNULL() {
			b.WriteString(" - serialized value may not be as expected")
		}
	}
	if !u.inputValue.IsNULL() {
		inputType := "<unknown python object>"
		if name := vm.PyType_GetName(ts, vm.Py_TYPE(u.inputValue)); !name.IsNULL() {
			inputType = toStringLossy(name)
		} else {
			vm.X_PyErr_Clear(ts)
		}
		value := truncateSafeRepr(ts, u.inputValue, 0)
		b.WriteString(" [")
		if !u.fieldName.IsNULL() {
			b.WriteString("field_name='" + displayObject(ts, u.fieldName) + "', ")
		}
		b.WriteString("input_value=" + value + ", input_type=" + inputType + "]")
	}
	if b.Len() == 0 {
		return "Unexpected Value"
	}
	return b.String()
}

func (u *unexpectedValue) repr(ts *TS) string {
	return "PydanticSerializationUnexpectedValue(" + u.str(ts) + ")"
}

// raiseUnexpectedValue raises u as PydanticSerializationUnexpectedValue and
// returns false. Its args are those of the constructor (to_py_err).
func raiseUnexpectedValue(ts *TS, u *unexpectedValue) bool {
	t := class(ts, classPydanticSerializationUnexpectedValue)
	exc := newUnexpectedValue(ts, t, vm.ObjectOf[vm.TupleObject](u.args(ts)), u)
	if !exc.IsNULL() {
		vm.PyErr_SetObject(ts, t, exc)
	}
	return false
}

// raiseUnexpectedText raises PydanticSerializationUnexpectedValue with a
// message only (new_from_msg) and returns false.
func raiseUnexpectedText(ts *TS, message string) bool {
	return raiseUnexpectedValue(ts, &unexpectedValue{message: message, hasMessage: true})
}

// args returns (message, field_name, field_type, input_value).
func (u *unexpectedValue) args(ts *TS) Value {
	message, fieldType := vm.Py_None, vm.Py_None
	if text, ok := u.text(ts); ok {
		message = vm.PyUnicode_FromString(text)
	}
	if u.hasFieldType {
		fieldType = vm.PyUnicode_FromString(u.fieldType)
	}
	return vm.PyTuple_Pack(message, orNone(u.fieldName), fieldType, orNone(u.inputValue))
}

// raiseUnionErrors raises the error of a union none of whose choices took the
// value (new_from_union_errors). Such an instance has empty args.
func raiseUnionErrors(ts *TS, errs []Value) {
	t := class(ts, classPydanticSerializationUnexpectedValue)
	exc := newUnexpectedValue(ts, t, vm.PyTuple_New(0), &unexpectedValue{unionErrors: errs})
	if !exc.IsNULL() {
		vm.PyErr_SetRaisedException(ts, exc)
	}
}

func newUnexpectedValue(ts *TS, t *vm.TypeObject, args *vm.TupleObject, u *unexpectedValue) Value {
	exc := vm.BaseException_new(ts, t, args, nil)
	if !exc.IsNULL() {
		vm.ObjectOf[unexpectedValueObject](exc).unexpectedValue = *u
	}
	return exc
}

func init() {
	self := func(v Value) *unexpectedValue { return &vm.ObjectOf[unexpectedValueObject](v).unexpectedValue }
	registerClass(classPydanticSerializationUnexpectedValue, &classSpec{
		name:          "PydanticSerializationUnexpectedValue",
		base:          func(*TS) *vm.TypeObject { return vm.PyExc_ValueError },
		basicsize:     144,
		layout:        vm.ExceptionLayoutOf[unexpectedValueObject](),
		textSignature: "(message=None, field_name=None, field_type=None, input_value=None, /)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = func(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
				var v [4]Value
				if !unexpectedValueArgs.parseTuple(ts, args, kwds, v[:]) {
					return vm.NULL
				}
				u := unexpectedValue{inputValue: argOpt(v[3])}
				ok := true
				if u.hasMessage = !argOpt(v[0]).IsNULL(); u.hasMessage {
					if u.message, ok = argStr(ts, v[0], "message"); !ok {
						return vm.NULL
					}
				}
				if u.fieldName, ok = argOptStr(ts, v[1], "field_name"); !ok {
					return vm.NULL
				}
				if u.hasFieldType = !argOpt(v[2]).IsNULL(); u.hasFieldType {
					if u.fieldType, ok = argStr(ts, v[2], "field_type"); !ok {
						return vm.NULL
					}
				}
				return newUnexpectedValue(ts, t, args, &u)
			}
			t.TpInit = exceptionNoInit
			t.TpStr = func(ts *TS, v Value) Value { return vm.PyUnicode_FromString(self(v).str(ts)) }
			t.TpRepr = func(ts *TS, v Value) Value { return vm.PyUnicode_FromString(self(v).repr(ts)) }
			t.TpMethods = []vm.PyMethodDef{
				{MlName: "__reduce__", MlMeth: vm.MethNoargs(unexpectedValue_reduce), MlFlags: vm.METH_NOARGS},
			}
		},
	})
}

// unexpectedValue_reduce is __reduce__. An instance that raiseUnionErrors made
// has empty args, for which the stored values stand.
func unexpectedValue_reduce(ts *TS, self Value) Value {
	args := vm.PyObject_GetAttr(ts, self, strArgs.value(ts))
	if args.IsNULL() {
		return vm.NULL
	}
	if !vm.PyTuple_Check(args) {
		notInstance(ts, args, "tuple")
		return vm.NULL
	}
	if len(vm.ObjectOf[vm.TupleObject](args).ObItem) == 0 {
		args = vm.ObjectOf[unexpectedValueObject](self).unexpectedValue.args(ts)
	}
	t := vm.TypeValue(vm.Py_TYPE(self))
	var dict Value
	if vm.PyObject_GetOptionalAttr(ts, self, strDunderDict.value(ts), &dict) < 0 {
		return vm.NULL
	}
	if !dict.IsNULL() {
		switch vm.PyObject_IsTrue(ts, dict) {
		case -1:
			return vm.NULL
		case 1:
			return vm.PyTuple_Pack(t, args, dict)
		}
	}
	return vm.PyTuple_Pack(t, args)
}
