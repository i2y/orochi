// Translates Objects/namespaceobject.c of CPython 3.15.3: the namespace
// object, types.SimpleNamespace, which sys.implementation is, and
// _PyNamespace_New.
//
// orochi: deallocation, GC traversal and clearing disappear.
// PyArg_ValidateKeywordArguments of Python/getargs.c is here until that
// part of getargs.c is translated.

package vm

import "unsafe"

// _PyNamespaceObject is a SimpleNamespace.
type _PyNamespaceObject struct {
	Object
	nsDict *DictObject
}

// _PyNamespace_Type is types.SimpleNamespace.
var _PyNamespace_Type TypeObject

// _PyNamespace_CAST returns the namespace op refers to.
func _PyNamespace_CAST(op Value) *_PyNamespaceObject { return cast[_PyNamespaceObject](op.O) }

// _PyNamespace_Check reports whether op is a SimpleNamespace.
func _PyNamespace_Check(op Value) bool { return PyObject_TypeCheck(op, &_PyNamespace_Type) }

// Methods

// namespace_new is SimpleNamespace.__new__: a namespace with an empty
// dict.
func namespace_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	self := PyType_GenericAlloc(ts, typ, 0)
	if !self.IsNULL() {
		ns := _PyNamespace_CAST(self)
		ns.nsDict = asDict(PyDict_New())
	}
	return self
}

// namespace_init is SimpleNamespace.__init__(mapping_or_iterable=(), /,
// **kwargs): it adds the items of dict(mapping_or_iterable) and kwargs.
func namespace_init(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) int {
	ns := _PyNamespace_CAST(op)
	var arg Value
	if !PyArg_UnpackTuple(ts, args, _PyType_Name(Py_TYPE(op)), 0, 1, &arg) {
		return -1
	}
	if !arg.IsNULL() {
		var dict Value
		if PyDict_CheckExact(arg) {
			dict = arg
		} else {
			dict = PyObject_CallOneArg(ts, typeValue(&PyDict_Type), arg)
			if dict.IsNULL() {
				return -1
			}
		}
		err := !PyArg_ValidateKeywordArguments(ts, dict) ||
			PyDict_Update(ts, ns.nsDict.value(), dict) < 0
		if err {
			return -1
		}
	}
	if kwds == nil {
		return 0
	}
	if !PyArg_ValidateKeywordArguments(ts, kwds.value()) {
		return -1
	}
	return PyDict_Update(ts, ns.nsDict.value(), kwds.value())
}

// namespace_repr is repr(SimpleNamespace): namespace(a=1, b=2), with the
// type's name for a subclass, and only the items whose key is a non-empty
// str.
func namespace_repr(ts *ThreadState, ns Value) Value {
	var i, loopError int
	var pairs, d, keys, keysIter Value
	var key Value
	var separator, pairsrepr, repr Value
	var name string

	if Py_IS_TYPE(ns, &_PyNamespace_Type) {
		name = "namespace"
	} else {
		name = Py_TYPE(ns).TpName
	}

	i = Py_ReprEnter(ts, ns)
	if i != 0 {
		if i > 0 {
			return PyUnicode_FromFormat(ts, "%s(...)", name)
		}
		return NULL
	}

	pairs = PyList_New(0).value()

	d = _PyNamespace_CAST(ns).nsDict.value()

	keys = PyDict_Keys(ts, d)
	if keys.IsNULL() {
		goto error
	}

	keysIter = PyObject_GetIter(ts, keys)
	if keysIter.IsNULL() {
		goto error
	}

	for {
		key = PyIter_Next(ts, keysIter)
		if key.IsNULL() {
			break
		}
		if PyUnicode_Check(key) && PyUnicode_GET_LENGTH(asStr(key)) > 0 {
			var value, item Value

			hasKey := PyDict_GetItemRef(ts, d, key, &value)
			if hasKey == 1 {
				item = PyUnicode_FromFormat(ts, "%U=%R", key, value)
				if item.IsNULL() {
					loopError = 1
				} else {
					loopError = PyList_Append(ts, pairs, item)
				}
			} else if hasKey < 0 {
				loopError = 1
			}
		}

		if loopError != 0 {
			goto error
		}
	}

	if PyErr_Occurred(ts) != nil {
		goto error
	}

	separator = PyUnicode_FromString(", ")

	pairsrepr = PyUnicode_Join(ts, separator, pairs)
	if pairsrepr.IsNULL() {
		goto error
	}

	repr = PyUnicode_FromFormat(ts, "%s(%S)", name, pairsrepr)

error:
	Py_ReprLeave(ts, ns)

	return repr
}

// namespace_richcompare compares the dicts of two namespaces.
func namespace_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if (op == Py_EQ || op == Py_NE) &&
		PyObject_TypeCheck(self, &_PyNamespace_Type) &&
		PyObject_TypeCheck(other, &_PyNamespace_Type) {
		return PyObject_RichCompare(ts, _PyNamespace_CAST(self).nsDict.value(),
			_PyNamespace_CAST(other).nsDict.value(), op)
	}
	return Py_NotImplemented
}

const namespace_reduce__doc__ = "Return state information for pickling"

// namespace_reduce is SimpleNamespace.__reduce__(): (type, (), dict).
func namespace_reduce(ts *ThreadState, op Value) Value {
	ns := _PyNamespace_CAST(op)
	args := PyTuple_New(0).value()

	result := PyTuple_Pack(typeValue(Py_TYPE(op)), args, ns.nsDict.value())
	return result
}

// namespace_replace is SimpleNamespace.__replace__(**changes): a copy of
// the namespace, made by calling its type, with the changes.
func namespace_replace(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	if !_PyArg_NoPositional(ts, "__replace__", args) {
		return NULL
	}

	result := PyObject_CallNoArgs(ts, typeValue(Py_TYPE(self)))
	if result.IsNULL() {
		return NULL
	}
	if !_PyNamespace_Check(result) {
		PyErr_Format(ts, PyExc_TypeError,
			"expect %N type, but %T() returned '%T' object",
			&_PyNamespace_Type, self, result)
		return NULL
	}

	if PyDict_Update(ts, _PyNamespace_CAST(result).nsDict.value(),
		_PyNamespace_CAST(self).nsDict.value()) < 0 {
		return NULL
	}
	if kwargs != nil {
		if PyDict_Update(ts, _PyNamespace_CAST(result).nsDict.value(), kwargs.value()) < 0 {
			return NULL
		}
	}
	return result
}

const namespace_doc = "SimpleNamespace(mapping_or_iterable=(), /, **kwargs)\n" +
	"--\n\n" +
	"A simple attribute-based namespace."

func init() {
	_PyNamespace_Type = TypeObject{
		TpName:      "types.SimpleNamespace",
		TpBasicsize: 24, // sizeof(_PyNamespaceObject)
		TpRepr:      namespace_repr,
		TpGetattro:  PyObject_GenericGetAttr,
		TpSetattro:  PyObject_GenericSetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_BASETYPE,
		TpDoc:         namespace_doc,
		TpRichcompare: namespace_richcompare,
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(namespace_reduce), MlFlags: METH_NOARGS,
				MlDoc: namespace_reduce__doc__},
			{MlName: "__replace__", MlMeth: methVarargsKw(namespace_replace), MlFlags: METH_VARARGS | METH_KEYWORDS,
				MlDoc: "__replace__($self, /, **changes)\n--\n\n" +
					"Return a copy of the namespace object with new values for the specified attributes."},
		},
		TpMembers: []PyMemberDef{
			// _Py_T_OBJECT: NULL reads as None
			{Name: "__dict__",
				Get: func(ts *ThreadState, obj Value) Value {
					if d := _PyNamespace_CAST(obj).nsDict; d != nil {
						return d.value()
					}
					return Py_None
				},
				Flags:    Py_READONLY,
				ReadOnly: true},
		},
		TpDictoffset: 16, // offsetof(_PyNamespaceObject, ns_dict)
		TpInit:       namespace_init,
		TpNew:        namespace_new,
		layout:       layoutOf[_PyNamespaceObject](unsafe.Offsetof(_PyNamespaceObject{}.nsDict)),
	}
	registerStaticType(&_PyNamespace_Type)
}

// _PyNamespace_New returns a SimpleNamespace whose attributes are the items
// of kwds (a mapping, or NULL for none).
func _PyNamespace_New(ts *ThreadState, kwds Value) Value {
	ns := namespace_new(ts, &_PyNamespace_Type, nil, nil)
	if ns.IsNULL() {
		return NULL
	}

	if kwds.IsNULL() {
		return ns
	}
	if PyDict_Update(ts, _PyNamespace_CAST(ns).nsDict.value(), kwds) != 0 {
		return NULL
	}

	return ns
}

// PyArg_ValidateKeywordArguments checks that the keys of the dict kwargs
// are all strings, raising TypeError when they are not. orochi:
// Python/getargs.c's, here until that part of getargs.c is translated.
func PyArg_ValidateKeywordArguments(ts *ThreadState, kwargs Value) bool {
	if !PyDict_Check(kwargs) {
		PyErr_BadInternalCall(ts)
		return false
	}
	if !_PyDict_HasOnlyStringKeys(asDict(kwargs)) {
		PyErr_SetString(ts, PyExc_TypeError,
			"keywords must be strings")
		return false
	}
	return true
}
