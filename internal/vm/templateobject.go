// Translates Objects/templateobject.c of CPython 3.15.3: the templates of
// t-strings (string.templatelib.Template) and their iterator.

package vm

// templateiterobject is the iterator of a Template.
type templateiterobject struct {
	Object
	stringsiter        Value
	interpolationsiter Value
	fromStrings        bool
}

// _PyTemplateIter_Type is string.templatelib.TemplateIter.
var _PyTemplateIter_Type TypeObject

// templateiter_next returns the next string (skipping empty ones) or
// interpolation of the template.
func templateiter_next(ts *ThreadState, op Value) Value {
	self := cast[templateiterobject](op.O)
	var item Value
	if self.fromStrings {
		item = PyIter_Next(ts, self.stringsiter)
		self.fromStrings = false
		if item.IsNULL() {
			return NULL
		}
		if PyUnicode_GET_LENGTH(asStr(item)) == 0 {
			item = PyIter_Next(ts, self.interpolationsiter)
			self.fromStrings = true
		}
	} else {
		item = PyIter_Next(ts, self.interpolationsiter)
		self.fromStrings = true
	}
	return item
}

// templateobject is a Template.
type templateobject struct {
	Object
	strings        Value
	interpolations Value
}

// _PyTemplate_Type is string.templatelib.Template.
var _PyTemplate_Type TypeObject

// _PyTemplate_CheckExact reports whether op is a Template.
func _PyTemplate_CheckExact(op Value) bool { return Py_IS_TYPE(op, &_PyTemplate_Type) }

// template_new is Template(*args).
func template_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	if kwds != nil {
		PyErr_SetString(ts, PyExc_TypeError, "Template.__new__ only accepts *args arguments")
		return NULL
	}

	stringslen := 0
	interpolationslen := 0
	lastWasStr := false
	for _, item := range args.ObItem {
		if PyUnicode_Check(item) {
			if !lastWasStr {
				stringslen++
			}
			lastWasStr = true
		} else if _PyInterpolation_CheckExact(item) {
			if !lastWasStr {
				stringslen++
			}
			interpolationslen++
			lastWasStr = false
		} else {
			PyErr_Format(ts, PyExc_TypeError,
				"Template.__new__ *args need to be of type 'str' or 'Interpolation', got %T", item)
			return NULL
		}
	}
	if !lastWasStr {
		stringslen++
	}

	strings := make([]Value, 0, stringslen)
	interpolations := make([]Value, 0, interpolationslen)
	lastWasStr = false
	for _, item := range args.ObItem {
		if PyUnicode_Check(item) {
			if lastWasStr {
				laststring := strings[len(strings)-1]
				concat := PyUnicode_Concat(ts, laststring, item)
				if concat.IsNULL() {
					return NULL
				}
				// Replace laststring with concat
				strings[len(strings)-1] = concat
			} else {
				strings = append(strings, item)
			}
			lastWasStr = true
		} else if _PyInterpolation_CheckExact(item) {
			if !lastWasStr {
				strings = append(strings, unicode_empty.value())
			}
			interpolations = append(interpolations, item)
			lastWasStr = false
		}
	}
	if !lastWasStr {
		strings = append(strings, unicode_empty.value())
	}
	return _PyTemplate_Build(ts, tupleFromSlice(strings).value(), tupleFromSlice(interpolations).value())
}

// template_repr is the Template's repr().
func template_repr(ts *ThreadState, op Value) Value {
	self := cast[templateobject](op.O)
	return PyUnicode_FromFormat(ts, "%s(strings=%R, interpolations=%R)",
		_PyType_Name(Py_TYPE(op)), self.strings, self.interpolations)
}

// template_iter is iter() of a Template.
func template_iter(ts *ThreadState, op Value) Value {
	self := cast[templateobject](op.O)
	stringsiter := PyObject_GetIter(ts, self.strings)
	if stringsiter.IsNULL() {
		return NULL
	}
	interpolationsiter := PyObject_GetIter(ts, self.interpolations)
	if interpolationsiter.IsNULL() {
		return NULL
	}
	return valueOf(&templateiterobject{
		Object:             Object{ObType: &_PyTemplateIter_Type},
		stringsiter:        stringsiter,
		interpolationsiter: interpolationsiter,
		fromStrings:        true,
	})
}

// template_strings_concat joins the strings of two templates, the last of
// left with the first of right.
func template_strings_concat(ts *ThreadState, left, right Value) Value {
	l := asTuple(left).ObItem
	r := asTuple(right).ObItem
	concat := PyUnicode_Concat(ts, l[len(l)-1], r[0])
	if concat.IsNULL() {
		return NULL
	}
	newstrings := make([]Value, 0, len(l)+len(r)-1)
	newstrings = append(newstrings, l[:len(l)-1]...)
	newstrings = append(newstrings, concat)
	newstrings = append(newstrings, r[1:]...)
	return tupleFromSlice(newstrings).value()
}

// template_concat_templates returns self + other.
func template_concat_templates(ts *ThreadState, self, other *templateobject) Value {
	newstrings := template_strings_concat(ts, self.strings, other.strings)
	if newstrings.IsNULL() {
		return NULL
	}
	newinterpolations := PySequence_Concat(ts, self.interpolations, other.interpolations)
	if newinterpolations.IsNULL() {
		return NULL
	}
	return _PyTemplate_Build(ts, newstrings, newinterpolations)
}

// _PyTemplate_Concat is the Template's +.
func _PyTemplate_Concat(ts *ThreadState, self, other Value) Value {
	if _PyTemplate_CheckExact(self) && _PyTemplate_CheckExact(other) {
		return template_concat_templates(ts, cast[templateobject](self.O), cast[templateobject](other.O))
	}
	PyErr_Format(ts, PyExc_TypeError,
		"can only concatenate string.templatelib.Template (not \"%T\") to string.templatelib.Template",
		other)
	return NULL
}

// template_values_get is the Template's values attribute.
func template_values_get(ts *ThreadState, op Value, data any) Value {
	self := cast[templateobject](op.O)
	interpolations := asTuple(self.interpolations).ObItem
	values := make([]Value, len(interpolations))
	for i, item := range interpolations {
		values[i] = _PyInterpolation_GetValueRef(item)
	}
	return tupleFromSlice(values).value()
}

// template_reduce is the Template's __reduce__().
func template_reduce(ts *ThreadState, op Value) Value {
	mod := PyImport_ImportModule(ts, "string.templatelib")
	if mod.IsNULL() {
		return NULL
	}
	fn := PyObject_GetAttrString(ts, mod, "_template_unpickle")
	if fn.IsNULL() {
		return NULL
	}
	self := cast[templateobject](op.O)
	return PyTuple_Pack(fn, PyTuple_Pack(self.strings, self.interpolations))
}

// _PyTemplate_Build returns the template of strings and interpolations.
func _PyTemplate_Build(ts *ThreadState, strings, interpolations Value) Value {
	return valueOf(&templateobject{
		Object:         Object{ObType: &_PyTemplate_Type},
		strings:        strings,
		interpolations: interpolations,
	})
}

var template_slots = TypeSlots{
	PySequenceMethods: PySequenceMethods{SqConcat: _PyTemplate_Concat},
}

func init() {
	member := func(name, doc string, get func(*templateobject) Value) PyMemberDef {
		m := readonlyValueMember(name, get)
		m.Doc = doc
		return m
	}
	_PyTemplateIter_Type = TypeObject{
		TpName:      "string.templatelib.TemplateIter",
		TpDoc:       "Template iterator object",
		TpBasicsize: 40,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpIter:      PyObject_SelfIter,
		TpIternext:  templateiter_next,
		layout:      layoutOf[templateiterobject](0),
	}
	_PyTemplate_Type = TypeObject{
		TpName:      "string.templatelib.Template",
		TpDoc:       "Template object",
		TpBasicsize: 32,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TypeSlots:   &template_slots,
		TpNew:       template_new,
		TpRepr:      template_repr,
		TpMembers: []PyMemberDef{
			member("strings", "Strings", func(o *templateobject) Value { return o.strings }),
			member("interpolations", "Interpolations", func(o *templateobject) Value { return o.interpolations }),
		},
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(template_reduce), MlFlags: METH_NOARGS},
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: "Template supports [] for generic usage"},
		},
		TpGetset: []PyGetSetDef{
			{Name: "values", Get: template_values_get, Doc: "Values of interpolations"},
		},
		TpIter: template_iter,
		layout: layoutOf[templateobject](0),
	}
	registerStaticType(&_PyTemplateIter_Type)
	registerStaticType(&_PyTemplate_Type)
}
