// Translates Objects/classobject.c of CPython 3.15.3: bound methods and
// instancemethod.

package vm

// PyMethodObject is a bound method: a function and the instance it is
// bound to.
type PyMethodObject struct {
	Object
	imFunc        Value        // The callable object implementing the method
	imSelf        Value        // The instance it is bound to
	imWeakreflist *weakrefList // List of weak references
}

// PyMethod_Type is the type of bound methods.
var PyMethod_Type TypeObject

// PyMethod_Check reports whether op is a bound method.
func PyMethod_Check(op Value) bool { return Py_IS_TYPE(op, &PyMethod_Type) }

// asMethod returns the bound method op refers to.
func asMethod(op Value) *PyMethodObject { return cast[PyMethodObject](op.O) }

// PyMethod_GET_FUNCTION returns the function of the bound method meth.
func PyMethod_GET_FUNCTION(meth Value) Value { return asMethod(meth).imFunc }

// PyMethod_GET_SELF returns the instance of the bound method meth.
func PyMethod_GET_SELF(meth Value) Value { return asMethod(meth).imSelf }

// PyMethod_Function returns the function of the bound method im.
func PyMethod_Function(ts *ThreadState, im Value) Value {
	if !PyMethod_Check(im) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return asMethod(im).imFunc
}

// PyMethod_Self returns the instance of the bound method im.
func PyMethod_Self(ts *ThreadState, im Value) Value {
	if !PyMethod_Check(im) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return asMethod(im).imSelf
}

// method_vectorcall calls the function with the instance prepended to the
// arguments.
func method_vectorcall(ts *ThreadState, method Value, args []Value, kwnames *TupleObject) Value {
	self := PyMethod_GET_SELF(method)
	fn := PyMethod_GET_FUNCTION(method)
	if Py_IS_TYPE(fn, &PyFunction_Type) {
		return _PyObject_VectorcallPrepend(ts, fn, self, args, kwnames)
	}
	// orochi: a call of another type may lead back to the method without a
	// Python frame (A.__index__ = MethodType(int, x); int(x)), and a method
	// can be the function of a method, and so on. C has no check here.
	if _Py_EnterRecursiveCall(ts, " while calling a Python object") != 0 {
		return NULL
	}
	res := _PyObject_VectorcallPrepend(ts, fn, self, args, kwnames)
	_Py_LeaveRecursiveCall(ts)
	return res
}

// PyMethod_New returns func bound to self. Method objects are used for
// bound instance methods returned by instancename.methodname.
// ClassName.methodname returns an ordinary function.
func PyMethod_New(ts *ThreadState, fn, self Value) Value {
	if self.IsNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return valueOf(&PyMethodObject{Object: Object{ObType: &PyMethod_Type}, imFunc: fn, imSelf: self})
}

// method___reduce__ is method.__reduce__().
func method___reduce__(ts *ThreadState, self Value) Value {
	funcself := PyMethod_GET_SELF(self)
	fn := PyMethod_GET_FUNCTION(self)
	funcname := PyObject_GetAttr(ts, fn, _Py_ID.__name__.value())
	if funcname.IsNULL() {
		return NULL
	}
	if _Py_IsPrivateName(funcname) {
		var classname Value
		if PyType_Check(funcself) {
			classname = PyType_GetName(ts, asType(funcself))
		} else {
			classname = PyType_GetName(ts, Py_TYPE(funcself))
		}
		if classname.IsNULL() {
			return NULL
		}
		funcname = _Py_Mangle(ts, classname, funcname)
		if funcname.IsNULL() {
			return NULL
		}
	}
	getattr := _PyEval_GetBuiltin(ts, _Py_ID.getattr)
	if getattr.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(getattr, PyTuple_Pack(funcself, funcname))
}

// method_get_doc is method.__doc__: the function's. Christian Tismer
// argued convincingly that method attributes should (nearly) always
// override function attributes. The one exception is __doc__; there's a
// default __doc__ which should only be used for the class, not for
// instances.
func method_get_doc(ts *ThreadState, self Value, context any) Value {
	return held_getattr(ts, asMethod(self).imFunc, _Py_ID.__doc__.value())
}

// method_getattro looks name up on the method type, then on the function.
func method_getattro(ts *ThreadState, obj Value, name *StrObject) Value {
	im := asMethod(obj)
	tp := Py_TYPE(obj)
	if !_PyType_IsReady(tp) {
		if PyType_Ready(ts, tp) < 0 {
			return NULL
		}
	}
	descr := _PyType_Lookup(ts, tp, name)
	if !descr.IsNULL() {
		if f := Py_TYPE(descr).TpDescrGet; f != nil {
			return f(ts, descr, obj, typeValue(Py_TYPE(obj)))
		}
		return descr
	}
	return held_getattr(ts, im.imFunc, name.value())
}

// method_new is method(function, instance).
func method_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	if (t == &PyMethod_Type || isFunc(t.TpInit, PyMethod_Type.TpInit)) && !_PyArg_NoKeywords(ts, "method", kwargs) {
		return NULL
	}
	if !_PyArg_CheckPositional(ts, "method", len(args.ObItem), 2, 2) {
		return NULL
	}
	function, instance := args.ObItem[0], args.ObItem[1]
	if !PyCallable_Check(function) {
		PyErr_SetString(ts, PyExc_TypeError, "first argument must be callable")
		return NULL
	}
	if instance.IsNULL() || Is(instance, Py_None) {
		PyErr_SetString(ts, PyExc_TypeError, "instance must not be None")
		return NULL
	}
	return PyMethod_New(ts, function, instance)
}

// method_richcompare compares bound methods: equal functions bound to the
// same instance.
func method_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if (op != Py_EQ && op != Py_NE) || !PyMethod_Check(self) || !PyMethod_Check(other) {
		return Py_NotImplemented
	}
	a, b := asMethod(self), asMethod(other)
	eq := PyObject_RichCompareBool(ts, a.imFunc, b.imFunc, Py_EQ)
	if eq == 1 {
		eq = b2i(Is(a.imSelf, b.imSelf))
	} else if eq < 0 {
		return NULL
	}
	if op == Py_EQ {
		return PyBool_FromLong(eq != 0)
	}
	return PyBool_FromLong(eq == 0)
}

// method_repr is repr(method).
func method_repr(ts *ThreadState, op Value) Value {
	a := asMethod(op)
	self, fn := a.imSelf, a.imFunc
	var funcname Value
	defname := "?"
	if PyObject_GetOptionalAttr(ts, fn, _Py_ID.__qualname__.value(), &funcname) < 0 ||
		(funcname.IsNULL() && PyObject_GetOptionalAttr(ts, fn, _Py_ID.__name__.value(), &funcname) < 0) {
		return NULL
	}
	if !funcname.IsNULL() && !PyUnicode_Check(funcname) {
		funcname = NULL
	}
	// XXX Shouldn't use repr()/%R here!
	return PyUnicode_FromFormat(ts, "<bound method %V of %R>", funcname, defname, self)
}

// method_hash is hash(method).
func method_hash(ts *ThreadState, self Value) Py_hash_t {
	a := asMethod(self)
	x := PyObject_GenericHash(ts, a.imSelf)
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return -1 // orochi: see method_vectorcall
	}
	y := PyObject_Hash(ts, a.imFunc)
	_Py_LeaveRecursiveCall(ts)
	if y == -1 {
		return -1
	}
	x = x ^ y
	if x == -1 {
		x = -2
	}
	return x
}

// method_descr_get returns the bound method itself.
func method_descr_get(ts *ThreadState, meth, obj, cls Value) Value { return meth }

// PyInstanceMethodObject is instancemethod(function): a descriptor that
// binds the function to instances.
type PyInstanceMethodObject struct {
	Object
	fn Value
}

// PyInstanceMethod_Type is instancemethod.
var PyInstanceMethod_Type TypeObject

// PyInstanceMethod_Check reports whether op is an instancemethod.
func PyInstanceMethod_Check(op Value) bool { return Py_IS_TYPE(op, &PyInstanceMethod_Type) }

// PyInstanceMethod_GET_FUNCTION returns the function of the instancemethod
// meth.
func PyInstanceMethod_GET_FUNCTION(meth Value) Value { return cast[PyInstanceMethodObject](meth.O).fn }

// PyInstanceMethod_New returns instancemethod(fn).
func PyInstanceMethod_New(fn Value) Value {
	return valueOf(&PyInstanceMethodObject{Object: Object{ObType: &PyInstanceMethod_Type}, fn: fn})
}

// PyInstanceMethod_Function returns the function of the instancemethod im.
func PyInstanceMethod_Function(ts *ThreadState, im Value) Value {
	if !PyInstanceMethod_Check(im) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return PyInstanceMethod_GET_FUNCTION(im)
}

// instancemethod_get_doc is instancemethod.__doc__: the function's.
func instancemethod_get_doc(ts *ThreadState, self Value, context any) Value {
	return PyObject_GetAttr(ts, PyInstanceMethod_GET_FUNCTION(self), _Py_ID.__doc__.value())
}

// instancemethod_getattro looks name up on the type, then on the function.
func instancemethod_getattro(ts *ThreadState, self Value, name *StrObject) Value {
	tp := Py_TYPE(self)
	if !_PyType_IsReady(tp) {
		if PyType_Ready(ts, tp) < 0 {
			return NULL
		}
	}
	descr := _PyType_Lookup(ts, tp, name)
	if !descr.IsNULL() {
		if f := Py_TYPE(descr).TpDescrGet; f != nil {
			return f(ts, descr, self, typeValue(Py_TYPE(self)))
		}
		return descr
	}
	return PyObject_GetAttr(ts, PyInstanceMethod_GET_FUNCTION(self), name.value())
}

// instancemethod_call calls the function.
func instancemethod_call(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return PyObject_Vectorcall(ts, PyInstanceMethod_GET_FUNCTION(self), args, kwnames)
}

// instancemethod_descr_get binds the function to obj, or returns it for
// the class.
func instancemethod_descr_get(ts *ThreadState, descr, obj, t Value) Value {
	fn := PyInstanceMethod_GET_FUNCTION(descr)
	if obj.IsNULL() {
		return fn
	}
	return PyMethod_New(ts, fn, obj)
}

// instancemethod_richcompare compares instancemethods by their functions.
func instancemethod_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if (op != Py_EQ && op != Py_NE) || !PyInstanceMethod_Check(self) || !PyInstanceMethod_Check(other) {
		return Py_NotImplemented
	}
	a := PyInstanceMethod_GET_FUNCTION(self)
	b := PyInstanceMethod_GET_FUNCTION(other)
	eq := PyObject_RichCompareBool(ts, a, b, Py_EQ)
	if eq < 0 {
		return NULL
	}
	if op == Py_EQ {
		return PyBool_FromLong(eq != 0)
	}
	return PyBool_FromLong(eq == 0)
}

// instancemethod_repr is repr(instancemethod).
func instancemethod_repr(ts *ThreadState, self Value) Value {
	fn := PyInstanceMethod_GET_FUNCTION(self)
	if fn.IsNULL() {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	var funcname Value
	if PyObject_GetOptionalAttr(ts, fn, _Py_ID.__name__.value(), &funcname) < 0 {
		return NULL
	}
	if !funcname.IsNULL() && !PyUnicode_Check(funcname) {
		funcname = NULL
	}
	return PyUnicode_FromFormat(ts, "<instancemethod %V at %p>", funcname, "?", self)
}

// instancemethod_new is instancemethod(function).
func instancemethod_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	if (t == &PyInstanceMethod_Type || isFunc(t.TpInit, PyInstanceMethod_Type.TpInit)) &&
		!_PyArg_NoKeywords(ts, "instancemethod", kwargs) {
		return NULL
	}
	if !_PyArg_CheckPositional(ts, "instancemethod", len(args.ObItem), 1, 1) {
		return NULL
	}
	function := args.ObItem[0]
	if !PyCallable_Check(function) {
		PyErr_SetString(ts, PyExc_TypeError, "first argument must be callable")
		return NULL
	}
	return PyInstanceMethod_New(function)
}

func init() {
	PyMethod_Type = TypeObject{
		TpName:        "method",
		TpBasicsize:   48,
		TpRepr:        method_repr,
		TpHash:        method_hash,
		TpCall:        method_vectorcall,
		TpGetattro:    method_getattro,
		TpSetattro:    PyObject_GenericSetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_HAVE_VECTORCALL,
		TpDoc:         "method(function, instance, /)\n--\n\nCreate a bound instance method object.",
		TpRichcompare: method_richcompare,
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(method___reduce__), MlFlags: METH_NOARGS},
		},
		TpMembers: []PyMemberDef{
			readonlyMember(objectMember[PyMethodObject]("__func__", func(m *PyMethodObject) *Value { return &m.imFunc },
				"the function (or other callable) implementing a method")),
			readonlyMember(objectMember[PyMethodObject]("__self__", func(m *PyMethodObject) *Value { return &m.imSelf },
				"the instance to which a method is bound")),
		},
		TpGetset: []PyGetSetDef{
			{Name: "__doc__", Get: method_get_doc},
		},
		TpDescrGet:       method_descr_get,
		TpWeaklistoffset: 32,
		TpNew:            method_new,
		layout:           layoutOfWeak(0, func(o *PyMethodObject) **weakrefList { return &o.imWeakreflist }),
	}
	PyInstanceMethod_Type = TypeObject{
		TpName:        "instancemethod",
		TpBasicsize:   24,
		TpRepr:        instancemethod_repr,
		TpCall:        instancemethod_call,
		TpGetattro:    instancemethod_getattro,
		TpSetattro:    PyObject_GenericSetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpDoc:         "instancemethod(function, /)\n--\n\nBind a function to a class.",
		TpRichcompare: instancemethod_richcompare,
		TpMembers: []PyMemberDef{
			readonlyMember(objectMember[PyInstanceMethodObject]("__func__", func(m *PyInstanceMethodObject) *Value { return &m.fn },
				"the function (or other callable) implementing a method")),
		},
		TpGetset: []PyGetSetDef{
			{Name: "__doc__", Get: instancemethod_get_doc},
		},
		TpDescrGet: instancemethod_descr_get,
		TpNew:      instancemethod_new,
		layout:     layoutOf[PyInstanceMethodObject](0),
	}
	registerStaticType(&PyMethod_Type)
	registerStaticType(&PyInstanceMethod_Type)
}
