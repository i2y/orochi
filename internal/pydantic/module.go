// Package pydantic is pydantic-core 2.50.5 in Go: the module
// pydantic_core._pydantic_core, a translation of the Rust sources of
// pydantic-core (MIT license) for the interpreters of internal/vm, and the
// Python files of the package pydantic_core. A program has it when it imports
// the package github.com/i2y/orochi/pydantic, as the orochi command does.
//
// This file translates src/lib.rs. The names in this package follow the names
// in the crate, in Go's spelling: ModelFieldsValidator is
// modelFieldsValidator, validate_assignment is validateAssignment. The head of
// each file names the files that it translates.
//
// orochi: how this differs from the crate as a whole:
//   - Interpreters run in parallel, so nothing that belongs to one of them is
//     in a package variable: the classes, the interned strings and the
//     singletons are in moduleState. Where the crate has a static with a
//     Python object in it (PyOnceLock), a file adds a slot of its own
//     (vm.NewInterpSlot) and fills it when it first needs it.
//   - Go's collector finds cycles through validators, serializers and
//     exceptions, so __traverse__ and __clear__ have no counterpart.
package pydantic

import (
	"github.com/i2y/orochi/internal/vm"
)

// Value is a reference to a Python object, and TS the thread state that every
// function that can run Python code takes first (the crate's py: Python).
type (
	Value = vm.Value
	TS    = vm.ThreadState
)

const (
	pydanticCoreVersion = "2.50.5"
	buildProfile        = "release"
	buildInfo           = "profile=release pgo=false"
)

const (
	moduleName       = "pydantic_core._pydantic_core"
	gatherModuleName = "pydantic_core._pydantic_core._schema_gather"
	// gatherFunctionModule is __module__ of the functions of _schema_gather:
	// pyo3 gives them the name of the module object, without the package.
	gatherFunctionModule = "_pydantic_core._schema_gather"
)

func init() {
	vm.PyImport_AppendInittab(moduleName, func(ts *TS) Value {
		return vm.PyModule_FromDef(ts, &moduleDef)
	})
}

var moduleDef = vm.PyModuleDef{
	MName: moduleName,
	MSlots: []vm.PyModuleDef_Slot{
		{Slot: vm.Py_mod_multiple_interpreters, Value: vm.Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
		{Slot: vm.Py_mod_gil, Value: vm.Py_MOD_GIL_NOT_USED},
	},
	MExec: moduleExec,
}

// moduleState is the state of the module in one interpreter.
type moduleState struct {
	module    Value
	classes   [numClasses]*vm.TypeObject
	interned  []Value
	undefined Value // PydanticUndefined
	enumMeta  Value // enum.EnumMeta (ENUM_META_OBJECT), or NULL
	// validation is the state of the last validation, for the next one
	// (takeState).
	validation *validationState
}

var stateSlot = vm.NewInterpSlot[moduleState]()

// stateOf returns the state of the interpreter of ts. moduleExec makes it.
func stateOf(ts *TS) *moduleState { return stateSlot.Get(ts) }

// classID names a class of the module (each #[pyclass] of the crate), also
// those that the module does not show.
type classID int

const (
	classArgsKwargs classID = iota
	classMultiHostUrl
	classPydanticCustomError
	classPydanticKnownError
	classPydanticOmit
	classPydanticSerializationError
	classPydanticSerializationUnexpectedValue
	classPydanticUndefinedType
	classPydanticUseDefault
	classSchemaError
	classSchemaSerializer
	classSchemaValidator
	classSome
	classTzInfo
	classUrl
	classValidationError
	// In the submodule _schema_gather.
	classMissingDefinitionError
	// Not in a module.
	classAssignmentValidatorCallable
	classPythonSerializerError
	classSerializationCallable
	classSerializationInfo
	classSerializationIterator
	classValidationInfo
	classValidatorCallable
	classValidatorIterator
	classPyLineError
	numClasses
)

// classSpec says how to make a class (#[pyclass] and #[pymethods]).
type classSpec struct {
	// name is __name__; module is __module__, or "" for moduleName.
	name, module string
	// base returns the base class; nil is object.
	base func(ts *TS) *vm.TypeObject
	// subclass says that Python classes may derive from the class.
	subclass bool
	// basicsize is __basicsize__; 0 is the base's. The base of a class whose
	// instances hold more than the base's needs more than the base's.
	basicsize int
	// layout is the layout of the instances: vm.LayoutOf, or
	// vm.ExceptionLayoutOf for an exception; nil is the base's.
	layout *vm.Layout
	// slots sets the slots and the tables of methods, members and attributes
	// of t. Python code cannot call a class without a TpNew.
	slots func(t *vm.TypeObject)
	// textSignature is __text_signature__, such as "(value)".
	textSignature string
	// doc is __doc__; only a class that the module does not show has one.
	// Without it, __doc__ is "" for a class that Python code can call and None
	// for the others, as pyo3 has it.
	doc string
	// ready, when it is not nil, runs once the class is there: for class
	// attributes. It returns false with an exception set on failure.
	ready func(ts *TS, t *vm.TypeObject) bool
}

// classSpecs are the classes. notTranslated stands for those that no file has
// registered yet.
var classSpecs [numClasses]*classSpec

// registerClass gives the class id its spec. Call it from an init function in
// the file that translates the class.
func registerClass(id classID, spec *classSpec) {
	if classSpecs[id] != nil {
		panic("pydantic: two specs for the class " + spec.name)
	}
	classSpecs[id] = spec
}

// class returns the class id of the interpreter of ts.
func class(ts *TS, id classID) *vm.TypeObject { return stateOf(ts).classes[id] }

// isInstanceOf reports whether v is an instance of the class id or of a
// subclass.
func isInstanceOf(ts *TS, v Value, id classID) bool {
	return vm.PyObject_TypeCheck(v, class(ts, id))
}

// functionDefs are the functions of the module and of _schema_gather, by name.
var functionDefs = map[string]*vm.PyMethodDef{}

// registerFunction adds a function (#[pyfunction]) to the module, or to
// _schema_gather. Call it from an init function.
func registerFunction(def *vm.PyMethodDef) {
	if functionDefs[def.MlName] != nil {
		panic("pydantic: two functions " + def.MlName)
	}
	functionDefs[def.MlName] = def
}

// moduleNames are the public names of the module, in the order of __all__.
var moduleNames = []string{
	"ArgsKwargs", "MultiHostUrl", "Some", "Url", "PydanticCustomError", "PydanticKnownError", "PydanticOmit",
	"PydanticSerializationError", "PydanticSerializationUnexpectedValue", "PydanticUndefinedType",
	"PydanticUseDefault", "SchemaError", "SchemaSerializer", "SchemaValidator", "TzInfo", "ValidationError",
	"from_json", "list_all_errors", "to_json", "to_jsonable_python", "_schema_gather",
	"__version__", "build_profile", "build_info", "_recursion_limit", "PydanticUndefined",
}

// gatherNames are the public names of _schema_gather.
var gatherNames = []string{"MissingDefinitionError", "gather_schemas_for_cleaning"}

// moduleExec is module_init and what #[pymodule] does.
func moduleExec(ts *TS, m Value) int {
	st := &moduleState{module: m}
	stateSlot.Set(ts, st)
	st.interned = internStrings(ts)

	byName := map[string]Value{}
	for id := range classSpecs {
		spec := classSpecs[id]
		if spec == nil {
			spec = notTranslated(classID(id))
		}
		t := makeClass(ts, spec)
		if t == nil {
			return -1
		}
		st.classes[id] = t
		byName[spec.name] = vm.TypeValue(t)
	}
	undefined := vm.PyType_GenericAlloc(ts, st.classes[classPydanticUndefinedType], 0)
	if undefined.IsNULL() {
		return -1
	}
	st.undefined = undefined

	gather := vm.PyModule_New(ts, gatherFunctionModule)
	if gather.IsNULL() || !setString(ts, gather, "__doc__", "") || !addNames(ts, gather, gatherFunctionModule, gatherNames, byName) {
		return -1
	}
	byName["_schema_gather"] = gather
	byName["__version__"] = vm.PyUnicode_FromString(pydanticCoreVersion)
	byName["build_profile"] = vm.PyUnicode_FromString(buildProfile)
	byName["build_info"] = vm.PyUnicode_FromString(buildInfo)
	byName["_recursion_limit"] = vm.PyLong_FromLong(recursionGuardLimit)
	byName["PydanticUndefined"] = undefined
	if !setString(ts, m, "__doc__", "") || !addNames(ts, m, moduleName, moduleNames, byName) {
		return -1
	}
	return 0
}

func setString(ts *TS, m Value, name, value string) bool {
	return vm.PyDict_SetItemString(ts, vm.PyModule_GetDict(ts, m), name, vm.PyUnicode_FromString(value)) == 0
}

// addNames adds the names to the module m, from values or from functionDefs,
// and __all__. The functions get functionModule as __module__.
func addNames(ts *TS, m Value, functionModule string, names []string, values map[string]Value) bool {
	d := vm.PyModule_GetDict(ts, m)
	all := vm.PyTuple_New(len(names))
	for i, name := range names {
		v, ok := values[name]
		if !ok {
			def := functionDefs[name]
			if def == nil {
				def = &vm.PyMethodDef{MlName: name, MlFlags: vm.METH_VARARGS | vm.METH_KEYWORDS,
					MlMeth: vm.MethVarargsKw(func(ts *TS, _ Value, _ *vm.TupleObject, _ *vm.DictObject) Value {
						return notImplemented(ts, name)
					})}
			}
			v = vm.PyCFunction_NewEx(def, m, vm.PyUnicode_FromString(functionModule))
			if v.IsNULL() {
				return false
			}
		}
		if vm.PyDict_SetItemString(ts, d, name, v) < 0 {
			return false
		}
		all.ObItem[i] = vm.PyUnicode_FromString(name)
	}
	return vm.PyDict_SetItemString(ts, d, "__all__", vm.PySequence_List(ts, vm.ValueOf(all))) == 0
}

// makeClass makes the class of spec for the interpreter of ts, or returns nil
// with an exception set.
func makeClass(ts *TS, spec *classSpec) *vm.TypeObject {
	var base *vm.TypeObject
	if spec.base != nil {
		if base = spec.base(ts); base == nil {
			return nil
		}
	}
	flags := uint64(vm.Py_TPFLAGS_DEFAULT | vm.Py_TPFLAGS_HAVE_GC)
	if spec.subclass {
		flags |= vm.Py_TPFLAGS_BASETYPE
	}
	module := spec.module
	if module == "" {
		module = moduleName
	}
	callable := false
	t := vm.PyType_FromTypeSpec(ts, vm.NULL, &vm.TypeSpec{
		Name:      module + "." + spec.name,
		Basicsize: spec.basicsize,
		Flags:     flags,
		Layout:    spec.layout,
		Slots: func(t *vm.TypeObject) {
			if spec.slots != nil {
				spec.slots(t)
			}
			callable = t.TpNew != nil
			if !callable {
				t.TpFlags |= vm.Py_TPFLAGS_DISALLOW_INSTANTIATION
			}
			if spec.textSignature != "" {
				t.TpDoc = spec.name + spec.textSignature + "\n--\n\n"
			}
		},
	}, base)
	if t == nil {
		return nil
	}
	doc := vm.Py_None
	if callable || spec.doc != "" {
		doc = vm.PyUnicode_FromString(spec.doc)
	}
	if vm.PyObject_SetAttrString(ts, vm.TypeValue(t), "__doc__", doc) < 0 {
		return nil
	}
	if spec.ready != nil && !spec.ready(ts, t) {
		return nil
	}
	return t
}

// notImplemented raises NotImplementedError for a part of the crate that is
// not translated yet.
func notImplemented(ts *TS, name string) Value {
	vm.PyErr_SetString(ts, vm.PyExc_NotImplementedError, "pydantic_core of orochi: "+name+" is not there yet")
	return vm.NULL
}

// tzinfoClass returns datetime.tzinfo.
func tzinfoClass(ts *TS) *vm.TypeObject {
	t := vm.PyImport_ImportModuleAttrString(ts, "datetime", "tzinfo")
	if t.IsNULL() {
		return nil
	}
	return vm.AsType(t)
}

// notTranslated returns the spec of a class that no file has registered: a
// class with the right name and base whose calls raise NotImplementedError.
func notTranslated(id classID) *classSpec {
	exc := func(t **vm.TypeObject) func(ts *TS) *vm.TypeObject {
		return func(*TS) *vm.TypeObject { return *t }
	}
	specs := map[classID]classSpec{
		classArgsKwargs:                           {name: "ArgsKwargs"},
		classMultiHostUrl:                         {name: "MultiHostUrl", subclass: true},
		classPydanticCustomError:                  {name: "PydanticCustomError", base: exc(&vm.PyExc_ValueError), subclass: true},
		classPydanticKnownError:                   {name: "PydanticKnownError", base: exc(&vm.PyExc_ValueError)},
		classPydanticOmit:                         {name: "PydanticOmit", base: exc(&vm.PyExc_Exception)},
		classPydanticSerializationError:           {name: "PydanticSerializationError", base: exc(&vm.PyExc_ValueError)},
		classPydanticSerializationUnexpectedValue: {name: "PydanticSerializationUnexpectedValue", base: exc(&vm.PyExc_ValueError)},
		classPydanticUndefinedType:                {name: "PydanticUndefinedType"},
		classPydanticUseDefault:                   {name: "PydanticUseDefault", base: exc(&vm.PyExc_Exception)},
		classSchemaError:                          {name: "SchemaError", base: exc(&vm.PyExc_Exception)},
		classSchemaSerializer:                     {name: "SchemaSerializer"},
		classSchemaValidator:                      {name: "SchemaValidator"},
		classSome:                                 {name: "Some"},
		classTzInfo:                               {name: "TzInfo", base: tzinfoClass},
		classUrl:                                  {name: "Url", subclass: true},
		classValidationError:                      {name: "ValidationError", base: exc(&vm.PyExc_ValueError), subclass: true},
		classMissingDefinitionError:               {name: "MissingDefinitionError", module: gatherModuleName, base: exc(&vm.PyExc_LookupError)},
		classAssignmentValidatorCallable:          {name: "AssignmentValidatorCallable"},
		classPythonSerializerError:                {name: "PythonSerializerError", base: exc(&vm.PyExc_ValueError)},
		classSerializationCallable:                {name: "SerializationCallable"},
		classSerializationInfo:                    {name: "SerializationInfo"},
		classSerializationIterator:                {name: "SerializationIterator"},
		classValidationInfo:                       {name: "ValidationInfo"},
		classValidatorCallable:                    {name: "ValidatorCallable"},
		classValidatorIterator:                    {name: "ValidatorIterator"},
	}
	spec := specs[id]
	spec.slots = func(t *vm.TypeObject) {
		t.TpNew = func(ts *TS, _ *vm.TypeObject, _ *vm.TupleObject, _ *vm.DictObject) Value {
			return notImplemented(ts, spec.name)
		}
	}
	return &spec
}
