package cryptography

import (
	"fmt"
	"math"
	"math/big"

	"github.com/i2y/orochi/internal/pyo3"
	"github.com/i2y/orochi/internal/vm"
)

/* ----- arguments, with the errors of PyO3, the original's binding */

type signature = pyo3.Signature

var (
	sig      = pyo3.Sig
	method   = pyo3.Method
	newFunc  = pyo3.NewFunc
	noargs   = pyo3.NoArgs
	typeName = pyo3.TypeName
)

func typeError(ts *TS, format string, args ...any) {
	vm.PyErr_SetString(ts, vm.PyExc_TypeError, fmt.Sprintf(format, args...))
}

func valueError(ts *TS, text string) Value {
	vm.PyErr_SetString(ts, vm.PyExc_ValueError, text)
	return vm.NULL
}

// convertError is the error of an argument of another type than the one that
// the parameter has in Rust.
func convertError(ts *TS, v Value, param, to string) {
	typeError(ts, "argument '%s': '%s' object cannot be converted to '%s'", param, typeName(v), to)
}

// bytesArg returns the content of a bytes object.
func bytesArg(ts *TS, v Value, param string) ([]byte, bool) {
	if !vm.PyBytes_Check(v) {
		convertError(ts, v, param, "PyBytes")
		return nil, false
	}
	s, ok := vm.PyBytes_AsString(ts, v)
	return []byte(s), ok
}

// intArg returns the value of an int.
func intArg(ts *TS, v Value, param string) (*big.Int, bool) {
	if !vm.PyLong_Check(v) {
		convertError(ts, v, param, "PyInt")
		return nil, false
	}
	return vm.PyLong_AsBigCopy(v)
}

// indexArg returns the value of an object with __index__, which is 0 to most.
// param is the parameter's name, or "" for what is no argument. With
// math.MaxInt64 as most, a value takes 64 bits without a sign, as in the
// original, and one above most is most.
func indexArg(ts *TS, v Value, param string, most int64) (int, bool) {
	if !vm.PyIndex_Check(v) {
		if param != "" {
			param = "argument '" + param + "': "
		}
		typeError(ts, "%s'%s' object cannot be interpreted as an integer", param, typeName(v))
		return 0, false
	}
	if v = vm.PyNumber_Index(ts, v); v.IsNULL() {
		return 0, false
	}
	n, ok := vm.PyLong_AsBigCopy(v)
	if !ok {
		return 0, false
	}
	text := ""
	switch {
	case most == math.MaxInt64 && n.Sign() < 0:
		text = "can't convert negative int to unsigned"
	case most == math.MaxInt64 && n.IsUint64() && !n.IsInt64():
		return math.MaxInt64, true // more than any limit that a caller has
	case most == math.MaxInt64 && !n.IsInt64():
		text = "int too big to convert"
	case !n.IsInt64():
		text = "Python int too large to convert to C long"
	case n.Sign() < 0 || n.Int64() > most:
		text = "out of range integral type conversion attempted"
	default:
		return int(n.Int64()), true
	}
	vm.PyErr_SetString(ts, vm.PyExc_OverflowError, text)
	return 0, false
}

// withBuffer calls f with the bytes of v, an object with the buffer protocol,
// which f does not keep. It returns false with an exception set when v has no
// buffer or one of other items than bytes. param is the parameter's name, or
// "" for an error without one.
func withBuffer(ts *TS, v Value, param string, f func(data []byte)) bool {
	refuse := func() bool {
		cls := vm.PyObject_Repr(ts, vm.TypeValue(vm.Py_TYPE(v)))
		if cls.IsNULL() {
			return false
		}
		text, _ := vm.PyUnicode_AsGoString(cls)
		more := ""
		if vm.PyUnicode_Check(v) {
			more = "\nDid you mean to pass a bytestring instead?"
		}
		if param != "" {
			param = "argument '" + param + "': "
		}
		typeError(ts, "%sCannot convert \"%s\" instance to a buffer.%s", param, text, more)
		return false
	}
	if vm.Py_TYPE(v).BfGetbuffer == nil {
		return refuse()
	}
	var view vm.Py_buffer
	if vm.PyObject_GetBuffer(ts, v, &view, vm.PyBUF_ND|vm.PyBUF_FORMAT) < 0 {
		return false
	}
	switch view.Format {
	case "", "B", "c", "@B", "@c":
	default:
		vm.PyBuffer_Release(ts, &view)
		return refuse()
	}
	f(view.Buf[:view.Len])
	vm.PyBuffer_Release(ts, &view)
	return true
}

// bufferArg returns a copy of the bytes of v.
func bufferArg(ts *TS, v Value, param string) (data []byte, ok bool) {
	ok = withBuffer(ts, v, param, func(b []byte) { data = append([]byte{}, b...) })
	return data, ok
}

func newBytes(b []byte) Value { return vm.PyBytes_FromStringAndSize(string(b)) }

func isNone(v Value) bool { return v.IsNULL() || vm.Is(v, vm.Py_None) }

/* ----- the package's Python side */

// attrOf returns the attribute name of a module of the package.
func attrOf(ts *TS, module, name string) Value {
	return vm.PyImport_ImportModuleAttrString(ts, "cryptography."+module, name)
}

// isInstance reports whether v is an instance of the class name of a module of
// the package. ok is false when an exception is set.
func isInstance(ts *TS, v Value, module, name string) (is, ok bool) {
	class := attrOf(ts, module, name)
	if class.IsNULL() {
		return false, false
	}
	r := vm.PyObject_IsInstance(ts, v, class)
	return r > 0, r >= 0
}

// raise sets the exception name of cryptography.exceptions with args.
func raise(ts *TS, name string, args ...Value) Value {
	class := attrOf(ts, "exceptions", name)
	if class.IsNULL() {
		return vm.NULL
	}
	exc := vm.PyObject_CallFunctionObjArgs(ts, class, args...)
	if exc.IsNULL() {
		return vm.NULL
	}
	vm.PyErr_SetObject(ts, vm.Py_TYPE(exc), exc)
	return vm.NULL
}

// unsupported raises UnsupportedAlgorithm. reason is the name of a member of
// _Reasons.
func unsupported(ts *TS, text, reason string) Value {
	return raise(ts, "UnsupportedAlgorithm", vm.PyUnicode_FromString(text), stateSlot.Get(ts).reasons[reason])
}

func alreadyFinalized(ts *TS, text string) Value {
	return raise(ts, "AlreadyFinalized", vm.PyUnicode_FromString(text))
}

// textAttr returns the attribute name of v, a str.
func textAttr(ts *TS, v Value, name string) (string, bool) {
	a := vm.PyObject_GetAttrString(ts, v, name)
	if a.IsNULL() {
		return "", false
	}
	s, ok := vm.PyUnicode_AsGoString(a)
	if !ok {
		typeError(ts, "'%s' object cannot be converted to 'PyString'", typeName(a))
	}
	return s, ok
}

/* ----- descriptions of methods and attributes */

func getter[T any](name string, get func(self *T) Value) vm.PyGetSetDef {
	return vm.PyGetSetDef{Name: name, Get: func(_ *TS, self Value, _ any) Value { return get(vm.ObjectOf[T](self)) }}
}

// member is getter for what is a member of the original's class, a
// member_descriptor.
func member[T any](name string, get func(self *T) Value) vm.PyMemberDef {
	return vm.PyMemberDef{Name: name, ReadOnly: true, EmptyDoc: true, Get: func(_ *TS, self Value) Value { return get(vm.ObjectOf[T](self)) }}
}

// compareEqual is a TpRichcompare that has == and != only, for instances of
// one class.
func compareEqual(equal func(ts *TS, a, b Value) bool) vm.RichCmpFunc {
	return func(ts *TS, a, b Value, op int) Value {
		if vm.Py_TYPE(a) != vm.Py_TYPE(b) || op != vm.Py_EQ && op != vm.Py_NE {
			return vm.Py_NotImplemented
		}
		return vm.PyBool_FromLong(equal(ts, a, b) == (op == vm.Py_EQ))
	}
}
