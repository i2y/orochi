// Translates Modules/_typesmodule.c of CPython 3.14.6: the built-in module
// _types, which Lib/types.py imports its names from.
//
// orochi: how this differs from CPython:
//   - EXPORT_STATIC_TYPE's assert that the type is immortal and the
//     reference count that PyModule_AddObjectRef takes are gone: orochi
//     has no reference counts.
//   - The module's slots Py_mod_multiple_interpreters and Py_mod_gil have
//     no counterpart in orochi's PyModuleDef.

/* _types module */

package vm

// types_exec exports the static types of the _types module.
func types_exec(ts *ThreadState, m Value) int {
	export := func(name string, tp *TypeObject) bool {
		return PyModule_AddObjectRef(ts, m, name, typeValue(tp)) >= 0
	}
	for _, e := range []struct {
		name string
		tp   *TypeObject
	}{
		{"AsyncGeneratorType", &PyAsyncGen_Type},
		{"BuiltinFunctionType", &PyCFunction_Type},
		// BuiltinMethodType is the same as BuiltinFunctionType
		{"BuiltinMethodType", &PyCFunction_Type},
		{"CapsuleType", &PyCapsule_Type},
		{"CellType", &PyCell_Type},
		{"ClassMethodDescriptorType", &PyClassMethodDescr_Type},
		{"CodeType", &PyCode_Type},
		{"CoroutineType", &PyCoro_Type},
		{"EllipsisType", &PyEllipsis_Type},
		{"FrameType", &PyFrame_Type},
		{"FunctionType", &PyFunction_Type},
		{"GeneratorType", &PyGen_Type},
		{"GenericAlias", &Py_GenericAliasType},
		{"GetSetDescriptorType", &PyGetSetDescr_Type},
		// LambdaType is the same as FunctionType
		{"LambdaType", &PyFunction_Type},
		{"MappingProxyType", &PyDictProxy_Type},
		{"MemberDescriptorType", &PyMemberDescr_Type},
		{"MethodDescriptorType", &PyMethodDescr_Type},
		{"MethodType", &PyMethod_Type},
		{"MethodWrapperType", &_PyMethodWrapper_Type},
		{"ModuleType", &PyModule_Type},
		{"NoneType", &_PyNone_Type},
		{"NotImplementedType", &_PyNotImplemented_Type},
		{"SimpleNamespace", &_PyNamespace_Type},
		{"TracebackType", &PyTraceBack_Type},
		{"UnionType", &_PyUnion_Type},
		{"WrapperDescriptorType", &PyWrapperDescr_Type},
	} {
		if !export(e.name, e.tp) {
			return -1
		}
	}
	return 0
}

// _typesmodule is the definition of the _types module.
var _typesmodule = PyModuleDef{
	MName: "_types",
	MDoc:  "Define names for built-in types.",
	MExec: types_exec,
}

// PyInit__types makes the _types module.
func PyInit__types(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_typesmodule)
}

func init() {
	PyImport_AppendInittab("_types", PyInit__types)
}
