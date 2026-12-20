// Translates Objects/sentinelobject.c of CPython 3.15.3: the sentinel type,
// whose objects are unique markers with a name, a module and an optional
// custom repr.

package vm

// pySentinelObject is a sentinel.
type pySentinelObject struct {
	Object
	name   Value
	module Value
	repr   Value // custom repr, or NULL
}

// PySentinel_Type is the sentinel type, initialized in init below.
var PySentinel_Type TypeObject

// PySentinel_Check reports whether op is a sentinel.
func PySentinel_Check(op Value) bool { return Py_IS_TYPE(op, &PySentinel_Type) }

// PySentinel_CheckExact is PySentinel_Check.
func PySentinel_CheckExact(op Value) bool { return PySentinel_Check(op) }

// asSentinel returns the sentinel op refers to.
func asSentinel(op Value) *pySentinelObject { return cast[pySentinelObject](op.O) }

// sentinel_caller is caller() of the C: the module of the function whose
// frame runs the call of the sentinel, or None.
func sentinel_caller(ts *ThreadState) Value {
	f := _PyThreadState_GetFrame(ts)
	if f == nil || f.fFuncobj.IsNULL() || !PyFunction_Check(f.fFuncobj) {
		return Py_None
	}
	r := PyFunction_GetModule(ts, f.fFuncobj)
	if r.IsNULL() {
		return Py_None
	}
	return r
}

// sentinel_new_with_module makes a sentinel of type with the name, the
// module and the custom repr (NULL: none).
func sentinel_new_with_module(t *TypeObject, name, module, repr Value) Value {
	return valueOf(&pySentinelObject{
		Object: Object{ObType: t},
		name:   name,
		module: module,
		repr:   repr,
	})
}

// PySentinel_New is the C API: a sentinel of the name, the module and the
// custom repr, all as UTF-8 (moduleName and repr may be empty for None and
// none).
func PySentinel_New(ts *ThreadState, name, moduleName, repr string) Value {
	nameObj := PyUnicode_FromString(name)
	var reprObj Value
	if repr != "" {
		reprObj = PyUnicode_FromString(repr)
	}
	moduleObj := Py_None
	if moduleName != "" {
		moduleObj = PyUnicode_FromString(moduleName)
	}
	return sentinel_new_with_module(&PySentinel_Type, nameObj, moduleObj, reprObj)
}

/*
The parsing of the arguments that Argument Clinic generates

	(Objects/clinic/sentinelobject.c.h).
*/
var sentinel_new_parser = _PyArg_Parser{
	keywords: []string{"", "repr"},
	fname:    "sentinel",
}

// sentinel_new is sentinel.__new__: the parsing of its arguments, then
// sentinel_new_impl.
func sentinel_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	returnValue := NULL
	var argsbuf [2]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	nkwargs := 0
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	}
	noptargs := nargs + nkwargs - 1
	var name Value
	repr := Py_None

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &sentinel_new_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if !PyUnicode_Check(fastargs[0]) {
		_PyArg_BadArgument(ts, "sentinel", "argument 1", "str", fastargs[0])
		goto exit
	}
	name = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	repr = fastargs[1]

skip_optional_kwonly:
	returnValue = sentinel_new_impl(ts, t, name, repr)

exit:
	return returnValue
}

// sentinel_new_impl makes the sentinel: repr Py_None means no custom repr.
func sentinel_new_impl(ts *ThreadState, t *TypeObject, name, repr Value) Value {
	if Is(repr, Py_None) {
		repr = NULL
	} else if !PyUnicode_Check(repr) {
		_PyArg_BadArgument(ts, "sentinel", "argument 'repr'", "str or None", repr)
		return NULL
	}
	module := sentinel_caller(ts)
	return sentinel_new_with_module(t, name, module, repr)
}

// sentinel_richcompare is _Py_BaseObject_RichCompare of the C:
// object_richcompare under an entry point of its own, so that the slots of
// the type are not the ones of object and the comparison methods get
// their wrappers in the type's dict.
func sentinel_richcompare(ts *ThreadState, self, other Value, op int) Value {
	return object_richcompare(ts, self, other, op)
}

// sentinel_repr is repr(sentinel): the custom repr, or the name.
func sentinel_repr(ts *ThreadState, op Value) Value {
	self := asSentinel(op)
	if !self.repr.IsNULL() {
		return self.repr
	}
	return self.name
}

// sentinel_copy is sentinel.__copy__: the sentinel itself.
func sentinel_copy(ts *ThreadState, self Value) Value { return self }

// sentinel_deepcopy is sentinel.__deepcopy__: the sentinel itself.
func sentinel_deepcopy(ts *ThreadState, self, memo Value) Value { return self }

// sentinel_reduce is sentinel.__reduce__: the name, so that pickling is by
// reference to a global of it.
func sentinel_reduce(ts *ThreadState, op Value) Value { return asSentinel(op).name }

const sentinel_doc = "sentinel(name, /, *, repr=None)\n--\n\nCreate a unique sentinel object with the given name."

func init() {
	PySentinel_Type = TypeObject{
		TpName:          "sentinel",
		TpBasicsize:     40,
		TpRepr:          sentinel_repr,
		PyNumberMethods: PyNumberMethods{NbOr: _Py_union_type_or},
		TpHash:          PyObject_GenericHash,
		TpGetattro:      PyObject_GenericGetAttr,
		TpFlags:         Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		TpRichcompare:   sentinel_richcompare,
		TpDoc:           sentinel_doc,
		TpMethods: []PyMethodDef{
			{MlName: "__copy__", MlMeth: methNoargs(sentinel_copy), MlFlags: METH_NOARGS},
			{MlName: "__deepcopy__", MlMeth: methO(sentinel_deepcopy), MlFlags: METH_O},
			{MlName: "__reduce__", MlMeth: methNoargs(sentinel_reduce), MlFlags: METH_NOARGS},
		},
		TpNew:  sentinel_new,
		layout: layoutOf[pySentinelObject](0),
	}
	// The members are Py_T_OBJECT_EX of the C: reading a NULL one raises
	// AttributeError, and deleting one stores NULL.
	sentinelObjectEx := func(name string, field func(*pySentinelObject) *Value, readOnly bool) PyMemberDef {
		return PyMemberDef{
			Name: name,
			Get: func(ts *ThreadState, obj Value) Value {
				v := *field(asSentinel(obj))
				if v.IsNULL() {
					PyErr_Format(ts, PyExc_AttributeError,
						"'%.200s' object has no attribute '%s'",
						Py_TYPE(obj).TpName, name)
					return NULL
				}
				return v
			},
			Set: func(ts *ThreadState, obj, value Value) int {
				if value.IsNULL() && (*field(asSentinel(obj))).IsNULL() {
					// Deleting an attribute that is not there: the C's
					// Py_T_OBJECT_EX raises an AttributeError of the bare
					// attribute name.
					PyErr_SetString(ts, PyExc_AttributeError, name)
					return -1
				}
				*field(asSentinel(obj)) = value
				return 0
			},
			ReadOnly: readOnly,
		}
	}
	PySentinel_Type.TpMembers = []PyMemberDef{
		sentinelObjectEx("__name__", func(s *pySentinelObject) *Value { return &s.name }, true),
		sentinelObjectEx("__module__", func(s *pySentinelObject) *Value { return &s.module }, false),
	}
	registerStaticType(&PySentinel_Type)
}
