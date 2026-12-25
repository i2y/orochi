//go:build testcapi

// Translates Modules/_testcapi/vectorcall.c of CPython 3.15.3: the tests of
// PEP 590 - Vectorcall.
//
// orochi: how this differs from CPython:
//   - A type has no offset of a vectorcall function in its instances: TpCall
//     is both tp_call and vectorcall. A type of this file whose instances
//     have a vectorcall function of their own has a TpCall that calls it
//     (MethodDescriptor_call), and testcapi_vectorcall_of finds the function
//     of an object for PyVectorcall_Call.
//   - Of the classes of make_vectorcall_class, whose instances have the
//     vectorcall function in their memory at tp_vectorcall_offset, TpCall is
//     testcapi_vectorcall_slot, which calls that function when it is set. The
//     memory holds 1 for it. So __call__ of such a class calls it too, where C
//     calls tp_call.

package vm

// testcapi_fastcall_args returns the arguments args, None or a tuple.
func testcapi_fastcall_args(ts *ThreadState, args Value) ([]Value, int) {
	if Is(args, Py_None) {
		return nil, 0
	} else if PyTuple_Check(args) {
		return asTuple(args).ObItem, 0
	}
	PyErr_SetString(ts, PyExc_TypeError, "args must be None or a tuple")
	return nil, -1
}

func testcapi_pyobject_fastcalldict(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "pyobject_fastcalldict", len(args), 3, 3) {
		return NULL
	}
	fn, func_args, kwargs := args[0], args[1], args[2]

	stack, res := testcapi_fastcall_args(ts, func_args)
	if res < 0 {
		return NULL
	}

	var kw *DictObject
	if PyDict_Check(kwargs) {
		kw = asDict(kwargs)
	} else if !Is(kwargs, Py_None) {
		PyErr_SetString(ts, PyExc_TypeError, "kwnames must be None or a dict")
		return NULL
	}

	return PyObject_VectorcallDict(ts, fn, stack, kw)
}

func testcapi_pyobject_vectorcall(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "pyobject_vectorcall", len(args), 3, 3) {
		return NULL
	}
	fn, func_args, kwnames := args[0], args[1], args[2]

	stack, res := testcapi_fastcall_args(ts, func_args)
	if res < 0 {
		return NULL
	}

	var names *TupleObject
	if PyTuple_Check(kwnames) {
		names = asTuple(kwnames)
		if len(stack) < len(names.ObItem) {
			PyErr_SetString(ts, PyExc_ValueError, "kwnames longer than args")
			return NULL
		}
	} else if !Is(kwnames, Py_None) {
		PyErr_SetString(ts, PyExc_TypeError, "kwnames must be None or a tuple")
		return NULL
	}
	return PyObject_Vectorcall(ts, fn, stack, names)
}

func testcapi_override_vectorcall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	return PyUnicode_FromString("overridden")
}

// testcapi_PyFunction_SetVectorcall is PyFunction_SetVectorcall: orochi has
// no versions of functions to clear.
func testcapi_PyFunction_SetVectorcall(fn *PyFunctionObject, vectorcall vectorcallfunc) {
	fn.withRare().vectorcall = vectorcall
}

func testcapi_function_setvectorcall(ts *ThreadState, self Value, fn Value) Value {
	if !PyFunction_Check(fn) {
		PyErr_SetString(ts, PyExc_TypeError, "'func' must be a function")
		return NULL
	}
	testcapi_PyFunction_SetVectorcall(asFunction(fn), testcapi_override_vectorcall)
	return Py_None
}

// testcapi_vectorcall_of returns the vectorcall function of callable
// without the check of Py_TPFLAGS_HAVE_VECTORCALL where the instances have
// one of their own, or nil.
func testcapi_vectorcall_of(callable Value) vectorcallfunc {
	t := Py_TYPE(callable)
	if PyObject_TypeCheck(callable, &MethodDescriptor2_Type) {
		return cast[MethodDescriptor2Object](callable.O).vectorcall
	}
	if PyObject_TypeCheck(callable, &MethodDescriptorBase_Type) {
		return cast[MethodDescriptorObject](callable.O).vectorcall
	}
	if t.TpFlags&Py_TPFLAGS_HAVE_VECTORCALL != 0 {
		return t.TpCall
	}
	return nil
}

// testcapi_PyVectorcall_Call is PyVectorcall_Call.
func testcapi_PyVectorcall_Call(ts *ThreadState, callable Value, tuple *TupleObject, kwargs *DictObject) Value {
	fn := testcapi_vectorcall_of(callable)
	if fn == nil {
		PyErr_Format(ts, PyExc_TypeError,
			"'%.200s' object does not support vectorcall",
			Py_TYPE(callable).TpName)
		return NULL
	}

	/* Fast path for no keywords */
	if kwargs == nil || PyDict_GET_SIZE(kwargs) == 0 {
		return fn(ts, callable, tuple.ObItem, nil)
	}

	/* Convert arguments & call */
	args, kwnames := _PyStack_UnpackDict(ts, tuple.ObItem, kwargs)
	if kwnames == nil {
		return NULL
	}
	return _Py_CheckFunctionResult(ts, callable, fn(ts, callable, args, kwnames), "")
}

func testcapi_pyvectorcall_call(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "pyvectorcall_call", len(args), 2, 3) {
		return NULL
	}
	fn, argstuple := args[0], args[1]
	if !PyTuple_Check(argstuple) {
		PyErr_SetString(ts, PyExc_TypeError, "args must be a tuple")
		return NULL
	}
	var kwargs *DictObject
	if len(args) > 2 {
		if !PyDict_Check(args[2]) {
			PyErr_SetString(ts, PyExc_TypeError, "kwargs must be a dict")
			return NULL
		}
		kwargs = asDict(args[2])
	}

	return testcapi_PyVectorcall_Call(ts, fn, asTuple(argstuple), kwargs)
}

// testcapi_vectorcall_word returns the address in the memory of self of the
// vectorcall function of typ, or nil when typ has no vectorcall offset, which
// a type gets from its base.
func testcapi_vectorcall_word(self Value, typ *TypeObject) *uint64 {
	for ; typ != nil; typ = typ.TpBase {
		if typ.tpVectorcallOffset != 0 {
			return (*uint64)(typeDataAt(self, typ.tpVectorcallOffset, 8))
		}
	}
	return nil
}

// testcapi_vectorcall_slot returns the TpCall of a type whose instances have
// a vectorcall function, vectorcall, and whose tp_call is tpcall.
func testcapi_vectorcall_slot(vectorcall, tpcall vectorcallfunc) vectorcallfunc {
	return func(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
		tp := Py_TYPE(callable)
		if tp.TpFlags&Py_TPFLAGS_HAVE_VECTORCALL != 0 {
			if word := testcapi_vectorcall_word(callable, tp); word != nil && *word != 0 {
				return vectorcall(ts, callable, args, kwnames)
			}
		}
		return tpcall(ts, callable, args, kwnames)
	}
}

func VectorCallClass_tpcall(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return PyUnicode_FromString("tp_call")
}

func VectorCallClass_vectorcall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	return PyUnicode_FromString("vectorcall")
}

func testcapi_VectorCallClass_set_vectorcall(ts *ThreadState, self Value, arg Value) Value {
	if !PyType_Check(arg) {
		_PyArg_BadArgument(ts, "set_vectorcall", "argument", "type", arg)
		return NULL
	}
	typ := asType(arg)
	if !PyObject_TypeCheck(self, typ) {
		return PyErr_Format(ts,
			PyExc_TypeError,
			"expected %N instance",
			arg)
	}
	word := testcapi_vectorcall_word(self, typ)
	if word == nil {
		return PyErr_Format(ts,
			PyExc_TypeError,
			"type %N has no vectorcall offset",
			arg)
	}
	*word = 1
	return Py_None
}

func testcapi_make_vectorcall_class(ts *ThreadState, module Value, args []Value) Value {
	base := typeValue(&PyBaseObject_Type)
	if !_PyArg_CheckPositional(ts, "make_vectorcall_class", len(args), 0, 1) {
		return NULL
	}
	if len(args) > 0 {
		base = args[0]
		if !PyType_Check(base) {
			_PyArg_BadArgument(ts, "make_vectorcall_class", "argument 1", "type", base)
			return NULL
		}
	}
	basicsize := asType(base).TpBasicsize
	spec := PyType_SlotSpec{
		Name:      "_testcapi.VectorcallClass",
		Basicsize: basicsize + 8,
		Flags: Py_TPFLAGS_DEFAULT |
			Py_TPFLAGS_HAVE_VECTORCALL |
			Py_TPFLAGS_BASETYPE,
		Slots: []PyType_Slot{
			{Py_tp_call, testcapi_vectorcall_slot(VectorCallClass_vectorcall, VectorCallClass_tpcall)},
			{Py_tp_members, []PyMemberDef{
				PyMember_Def("__vectorcalloffset__", Py_T_PYSSIZET, basicsize, Py_READONLY, ""),
			}},
			{Py_tp_methods, []PyMethodDef{
				{MlName: "set_vectorcall", MlMeth: methO(testcapi_VectorCallClass_set_vectorcall), MlFlags: METH_O,
					MlDoc: "set_vectorcall($self, type, /)\n--\n\n" +
						"Set self's vectorcall function for `type` to one that returns \"vectorcall\""},
			}},
			{0, nil},
		},
	}

	return PyType_FromSpecWithBases(ts, &spec, base)
}

func testcapi_has_vectorcall_flag(ts *ThreadState, module Value, arg Value) Value {
	if !PyType_Check(arg) {
		_PyArg_BadArgument(ts, "has_vectorcall_flag", "argument", "type", arg)
		return NULL
	}
	return PyBool_FromLong(asType(arg).TpFlags&Py_TPFLAGS_HAVE_VECTORCALL != 0)
}

var testcapi_vectorcall_methods = []PyMethodDef{
	{MlName: "pyobject_fastcalldict", MlMeth: methFastcall(testcapi_pyobject_fastcalldict), MlFlags: METH_FASTCALL,
		MlDoc: "pyobject_fastcalldict($module, func, func_args, kwargs, /)\n--\n\n"},
	{MlName: "pyobject_vectorcall", MlMeth: methFastcall(testcapi_pyobject_vectorcall), MlFlags: METH_FASTCALL,
		MlDoc: "pyobject_vectorcall($module, func, func_args, kwnames, /)\n--\n\n"},
	{MlName: "function_setvectorcall", MlMeth: methO(testcapi_function_setvectorcall), MlFlags: METH_O},
	{MlName: "pyvectorcall_call", MlMeth: methFastcall(testcapi_pyvectorcall_call), MlFlags: METH_FASTCALL,
		MlDoc: "pyvectorcall_call($module, func, argstuple, kwargs=<unrepresentable>, /)\n--\n\n"},
	{MlName: "make_vectorcall_class", MlMeth: methFastcall(testcapi_make_vectorcall_class), MlFlags: METH_FASTCALL,
		MlDoc: "make_vectorcall_class($module, base=<unrepresentable>, /)\n--\n\n" +
			"Create a class whose instances return \"tpcall\" when called.\n\n" +
			"When the \"set_vectorcall\" method is called on an instance, a vectorcall\n" +
			"function that returns \"vectorcall\" will be installed."},
	{MlName: "has_vectorcall_flag", MlMeth: methO(testcapi_has_vectorcall_flag), MlFlags: METH_O,
		MlDoc: "has_vectorcall_flag($module, type, /)\n--\n\n" +
			"Return true iff Py_TPFLAGS_HAVE_VECTORCALL is set on the class."},
}

type MethodDescriptorObject struct {
	Object
	vectorcall vectorcallfunc
}

func MethodDescriptor_vectorcall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	/* True if using the vectorcall function in MethodDescriptorObject
	 * but False for MethodDescriptor2Object */
	md := cast[MethodDescriptorObject](callable.O)
	return PyBool_FromLong(md.vectorcall != nil)
}

// MethodDescriptor_call calls the vectorcall function of callable.
func MethodDescriptor_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	return testcapi_vectorcall_of(callable)(ts, callable, args, kwnames)
}

func MethodDescriptor_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kw *DictObject) Value {
	op := PyType_GenericAlloc(ts, typ, 0)
	cast[MethodDescriptorObject](op.O).vectorcall = MethodDescriptor_vectorcall
	return op
}

func testcapi_func_descr_get(ts *ThreadState, fn, obj, typ Value) Value {
	if obj.IsNULL() || Is(obj, Py_None) {
		return fn
	}
	return PyMethod_New(ts, fn, obj)
}

func testcapi_nop_descr_get(ts *ThreadState, fn, obj, typ Value) Value {
	return fn
}

func testcapi_call_return_args(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	return args.value()
}

var MethodDescriptorBase_Type = TypeObject{
	TpName:      "MethodDescriptorBase",
	TpBasicsize: 24,
	TpNew:       MethodDescriptor_new,
	TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
		Py_TPFLAGS_METHOD_DESCRIPTOR | Py_TPFLAGS_HAVE_VECTORCALL,
	TpDescrGet: testcapi_func_descr_get,
	layout:     layoutOf[MethodDescriptorObject](0),
}

var MethodDescriptorDerived_Type = TypeObject{
	TpName:  "MethodDescriptorDerived",
	TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
}

var MethodDescriptorNopGet_Type = TypeObject{
	TpName:  "MethodDescriptorNopGet",
	TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
	TpCall: func(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
		return callTupleDict(ts, testcapi_call_return_args, callable, args, kwnames)
	},
	TpDescrGet: testcapi_nop_descr_get,
}

type MethodDescriptor2Object struct {
	base       MethodDescriptorObject
	vectorcall vectorcallfunc
}

func MethodDescriptor2_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kw *DictObject) Value {
	op := PyType_GenericAlloc(ts, typ, 0)
	if op.IsNULL() {
		return NULL
	}
	cast[MethodDescriptor2Object](op.O).base.vectorcall = nil
	cast[MethodDescriptor2Object](op.O).vectorcall = MethodDescriptor_vectorcall
	return op
}

var MethodDescriptor2_Type = TypeObject{
	TpName:      "MethodDescriptor2",
	TpBasicsize: 32,
	TpNew:       MethodDescriptor2_new,
	TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_VECTORCALL,
	layout:      layoutOf[MethodDescriptor2Object](0),
}

func testcapi_init_vectorcall(ts *ThreadState, m Value) int {
	MethodDescriptorDerived_Type.TpBase = &MethodDescriptorBase_Type
	MethodDescriptorNopGet_Type.TpBase = &MethodDescriptorBase_Type
	MethodDescriptor2_Type.TpBase = &MethodDescriptorBase_Type
	for _, t := range []*TypeObject{&MethodDescriptorBase_Type, &MethodDescriptorDerived_Type,
		&MethodDescriptorNopGet_Type, &MethodDescriptor2_Type} {
		if testcapimodule_PyType_Ready(ts, t) < 0 {
			return -1
		}
		if PyModule_AddType(ts, m, t) < 0 {
			return -1
		}
	}
	return 0
}

func init() {
	// orochi: set here, as MethodDescriptor_call refers to the types.
	MethodDescriptorBase_Type.TpCall = MethodDescriptor_call
	MethodDescriptor2_Type.TpCall = MethodDescriptor_call
	testcapi_module.add(testcapi_vectorcall_methods, testcapi_init_vectorcall)
}
