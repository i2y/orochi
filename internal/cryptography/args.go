package cryptography

import (
	"fmt"
	"math"
	"math/big"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

/* ----- arguments, with the errors of PyO3, the original's binding */

// signature describes the parameters of a function.
type signature struct {
	// function is the name in the errors, such as "Hash.__new__", whose last
	// part is that of the function.
	function string
	// params are the parameters, of which the first required have no default.
	// Those from keywordOnly on cannot be positional.
	params      []string
	required    int
	keywordOnly int
	// text is the text of the parameters for __text_signature__.
	text string
}

// sig returns the signature of a function whose parameters all are required
// but those in optional, which text shows with their defaults.
func sig(function, text string, optional int, params ...string) *signature {
	return &signature{function: function, text: text, params: params, required: len(params) - optional, keywordOnly: len(params)}
}

func (s *signature) fail(ts *TS, format string, args ...any) []Value {
	vm.PyErr_SetString(ts, vm.PyExc_TypeError, s.function+"() "+fmt.Sprintf(format, args...))
	return nil
}

// take returns the arguments in the order of the parameters, NULL for one that
// is not given, or nil with TypeError set.
func (s *signature) take(ts *TS, args []Value, names, values []Value) []Value {
	out := make([]Value, len(s.params)+1) // never nil
	if len(args) > s.keywordOnly {
		takes := fmt.Sprint(s.keywordOnly)
		if s.required < s.keywordOnly {
			takes = fmt.Sprintf("from %d to %d", s.required, s.keywordOnly)
		}
		was := "were"
		if len(args) == 1 {
			was = "was"
		}
		return s.fail(ts, "takes %s positional arguments but %d %s given", takes, len(args), was)
	}
	copy(out, args)
next:
	for i, key := range names {
		name, _ := vm.PyUnicode_AsGoString(key)
		for p, param := range s.params {
			if param == name {
				if !out[p].IsNULL() {
					return s.fail(ts, "got multiple values for argument '%s'", name)
				}
				out[p] = values[i]
				continue next
			}
		}
		return s.fail(ts, "got an unexpected keyword argument '%s'", name)
	}
	var missing []string
	for i := range s.required {
		if out[i].IsNULL() {
			missing = append(missing, "'"+s.params[i]+"'")
		}
	}
	switch n := len(missing); n {
	case 0:
		return out
	case 1:
		return s.fail(ts, "missing 1 required positional argument: %s", missing[0])
	case 2:
		return s.fail(ts, "missing 2 required positional arguments: %s and %s", missing[0], missing[1])
	default:
		return s.fail(ts, "missing %d required positional arguments: %s, and %s", n, strings.Join(missing[:n-1], ", "), missing[n-1])
	}
}

// method returns the definition of the method or function of s.
func method(s *signature, f func(ts *TS, self Value, args []Value) Value) *vm.PyMethodDef {
	name := s.function[strings.LastIndexByte(s.function, '.')+1:]
	return &vm.PyMethodDef{
		MlName:  name,
		MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS,
		MlMeth: vm.MethFastcallKw(func(ts *TS, self Value, args []Value, kwnames *vm.TupleObject) Value {
			var names []Value
			if kwnames != nil {
				names = kwnames.ObItem
			}
			n := len(args) - len(names)
			taken := s.take(ts, args[:n], names, args[n:])
			if taken == nil {
				return vm.NULL
			}
			return f(ts, self, taken)
		}),
		MlDoc: name + s.text + "\n--\n\n",
	}
}

// newFunc returns the TpNew of a class with the signature s.
func newFunc(s *signature, f func(ts *TS, args []Value) Value) vm.NewFunc {
	return func(ts *TS, _ *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
		var names, values []Value
		if kwds != nil {
			for _, item := range vm.PyDict_AppendItems(vm.ValueOf(kwds), nil) {
				names, values = append(names, item.Key), append(values, item.Value)
			}
		}
		taken := s.take(ts, args.ObItem, names, values)
		if taken == nil {
			return vm.NULL
		}
		return f(ts, taken)
	}
}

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

func typeName(v Value) string {
	name := vm.Py_TYPE(v).TpName
	return name[strings.LastIndexByte(name, '.')+1:]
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

func noargs(name string, f func(ts *TS, self Value) Value) vm.PyMethodDef {
	return vm.PyMethodDef{MlName: name, MlMeth: vm.MethNoargs(f), MlFlags: vm.METH_NOARGS, MlDoc: name + "($self)\n--\n\n"}
}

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
