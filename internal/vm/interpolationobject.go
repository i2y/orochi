// Translates Objects/interpolationobject.c of CPython 3.14.6: the
// interpolations of t-strings (string.templatelib.Interpolation).

package vm

// The conversions of an f-string or t-string replacement field
// (Include/internal/pycore_ceval.h's FVC_*).
const (
	FVC_MASK  = 0x3
	FVC_NONE  = 0x0
	FVC_STR   = 0x1
	FVC_REPR  = 0x2
	FVC_ASCII = 0x3
)

// _conversion_converter checks the conversion argument of Interpolation().
func _conversion_converter(ts *ThreadState, arg Value, conversion *Value) bool {
	if Is(arg, Py_None) {
		return true
	}
	if !PyUnicode_Check(arg) {
		PyErr_Format(ts, PyExc_TypeError,
			"Interpolation() argument 'conversion' must be str, not %T", arg)
		return false
	}
	convStr := PyUnicode_AsUTF8(asStr(arg))
	if len(convStr) != 1 || !(convStr[0] == 'a' || convStr[0] == 'r' || convStr[0] == 's') {
		PyErr_SetString(ts, PyExc_ValueError,
			"Interpolation() argument 'conversion' must be one of 's', 'a' or 'r'")
		return false
	}
	*conversion = arg
	return true
}

// interpolationobject is an Interpolation.
type interpolationobject struct {
	Object
	value      Value
	expression Value
	conversion Value
	formatSpec Value
}

// _PyInterpolation_Type is string.templatelib.Interpolation.
var _PyInterpolation_Type TypeObject

// _PyInterpolation_CheckExact reports whether op is an Interpolation.
func _PyInterpolation_CheckExact(op Value) bool { return Py_IS_TYPE(op, &_PyInterpolation_Type) }

var interpolationNewParser = _PyArg_Parser{
	keywords: []string{"value", "expression", "conversion", "format_spec"},
	fname:    "Interpolation",
}

// interpolation_new is Interpolation(value, expression="",
// conversion=None, format_spec="").
func interpolation_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var value, expression, conversion, formatSpec Value
	if !_PyArg_UnpackKeywordsTo(ts, &interpolationNewParser, args.ObItem, len(args.ObItem), kwargs, nil, 1, 4, 0,
		&value, &expression, &conversion, &formatSpec) {
		return NULL
	}
	if expression.IsNULL() {
		expression = unicode_empty.value()
	} else if !PyUnicode_Check(expression) {
		_PyArg_BadArgument(ts, "Interpolation", "argument 'expression'", "str", expression)
		return NULL
	}
	if conversion.IsNULL() {
		conversion = Py_None
	} else if !_conversion_converter(ts, conversion, &conversion) {
		return NULL
	}
	if formatSpec.IsNULL() {
		formatSpec = unicode_empty.value()
	} else if !PyUnicode_Check(formatSpec) {
		_PyArg_BadArgument(ts, "Interpolation", "argument 'format_spec'", "str", formatSpec)
		return NULL
	}
	return interpolation_new_impl(ts, t, value, expression, conversion, formatSpec)
}

func interpolation_new_impl(ts *ThreadState, t *TypeObject, value, expression, conversion, formatSpec Value) Value {
	self := &interpolationobject{Object: Object{ObType: t}}
	self.value = value
	self.expression = expression
	self.conversion = conversion
	self.formatSpec = formatSpec
	return valueOf(self)
}

// interpolation_repr is the Interpolation's repr().
func interpolation_repr(ts *ThreadState, op Value) Value {
	self := cast[interpolationobject](op.O)
	return PyUnicode_FromFormat(ts, "%s(%R, %R, %R, %R)",
		_PyType_Name(Py_TYPE(op)), self.value, self.expression,
		self.conversion, self.formatSpec)
}

// interpolation_reduce is the Interpolation's __reduce__().
func interpolation_reduce(ts *ThreadState, op Value) Value {
	self := cast[interpolationobject](op.O)
	return PyTuple_Pack(typeValue(Py_TYPE(op)),
		PyTuple_Pack(self.value, self.expression, self.conversion, self.formatSpec))
}

// _PyInterpolation_InitTypes adds __match_args__ to Interpolation.
func _PyInterpolation_InitTypes(ts *ThreadState) int {
	tuple := PyTuple_Pack(internedValue(ts, "value"), internedValue(ts, "expression"),
		internedValue(ts, "conversion"), internedValue(ts, "format_spec"))
	dict := _PyType_GetDict(&_PyInterpolation_Type)
	if dict == nil {
		return -1
	}
	return PyDict_SetItemString(ts, dict.value(), "__match_args__", tuple)
}

// _PyInterpolation_Build returns the interpolation of value, whose source
// text is str, with the conversion (FVC_*) and format_spec.
func _PyInterpolation_Build(ts *ThreadState, value, str Value, conversion int, formatSpec Value) Value {
	interpolation := &interpolationobject{Object: Object{ObType: &_PyInterpolation_Type}}
	interpolation.value = value
	interpolation.expression = str
	interpolation.formatSpec = formatSpec
	if conversion == 0 {
		interpolation.conversion = Py_None
	} else {
		switch conversion {
		case FVC_ASCII:
			interpolation.conversion = PyUnicode_FromOrdinal(ts, 'a')
		case FVC_REPR:
			interpolation.conversion = PyUnicode_FromOrdinal(ts, 'r')
		case FVC_STR:
			interpolation.conversion = PyUnicode_FromOrdinal(ts, 's')
		default:
			PyErr_SetString(ts, PyExc_SystemError,
				"Interpolation() argument 'conversion' must be one of 's', 'a' or 'r'")
			return NULL
		}
	}
	return valueOf(interpolation)
}

// _PyInterpolation_GetValueRef returns the value of interpolation.
func _PyInterpolation_GetValueRef(interpolation Value) Value {
	return cast[interpolationobject](interpolation.O).value
}

func init() {
	member := func(name, doc string, get func(*interpolationobject) Value) PyMemberDef {
		m := readonlyValueMember(name, get)
		m.Doc = doc
		return m
	}
	_PyInterpolation_Type = TypeObject{
		TpName:      "string.templatelib.Interpolation",
		TpDoc:       "Interpolation object",
		TpBasicsize: 48,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpNew:       interpolation_new,
		TpRepr:      interpolation_repr,
		TpMembers: []PyMemberDef{
			member("value", "Value", func(o *interpolationobject) Value { return o.value }),
			member("expression", "Expression", func(o *interpolationobject) Value { return o.expression }),
			member("conversion", "Conversion", func(o *interpolationobject) Value { return o.conversion }),
			member("format_spec", "Format specifier", func(o *interpolationobject) Value { return o.formatSpec }),
		},
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(interpolation_reduce), MlFlags: METH_NOARGS,
				MlDoc: "__reduce__() -> (cls, state)"},
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: "Interpolations are generic over the types of their values"},
		},
		layout: layoutOf[interpolationobject](0),
	}
	registerStaticType(&_PyInterpolation_Type)
}
