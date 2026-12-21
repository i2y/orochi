// Translates Objects/typevarobject.c and Objects/clinic/typevarobject.c.h
// of CPython 3.15.3: TypeVar, ParamSpec, ParamSpecArgs, ParamSpecKwargs,
// TypeVarTuple, TypeAliasType and Generic of the typing module, the
// NoDefault marker, the _ConstEvaluator of the evaluate_* attributes,
// _Py_typing_type_repr (which the reprs of GenericAlias and Union use), and
// the functions that the intrinsics of the typing syntax call
// (_Py_make_typevar, _Py_make_paramspec, _Py_make_typevartuple,
// _Py_make_typealias, _Py_subscript_generic, _Py_set_typeparam_default).
//
// orochi: deallocation, GC traversal and clearing disappear (the
// tp_dealloc, tp_traverse, tp_clear, tp_alloc and tp_free slots), and
// PyObject_GC_New is PyType_GenericAlloc. The types that CPython makes for
// each interpreter with PyType_FromSpec (Generic, TypeVar, TypeVarTuple,
// ParamSpec, ParamSpecArgs, ParamSpecKwargs and _ConstEvaluator, which
// Interpreter.cachedObjects holds) are made by
// typevarobject_type_from_spec, a translation of the steps of
// PyType_FromMetaclass that their specs take; a spec's slots are a
// function that sets them on the new type. The managed dict and the
// managed list of weak references of TypeVar, ParamSpec and TypeVarTuple
// (Py_TPFLAGS_MANAGED_DICT, Py_TPFLAGS_MANAGED_WEAKREF), which CPython keeps
// before the object, are fields of their structs, and the weak references
// of ParamSpecArgs and ParamSpecKwargs too. The docs that Argument Clinic
// generates for the __new__ of the types (typevar_new__doc__ and the like)
// are left out: CPython does not use them either (the types have docs of
// their own). call_typing_func_object is unionobject.go's (unionobject.c
// has the same function); type_check and make_union are
// typevarobject_type_check and typevarobject_make_union here, as
// unionobject.go has different functions of these names.

package vm

import (
	"math"
	"strings"
	"unsafe"
)

/*[clinic input]
class typevar "typevarobject *" "&_PyTypeVar_Type"
class paramspec "paramspecobject *" "&_PyParamSpec_Type"
class paramspecargs "paramspecattrobject *" "&_PyParamSpecArgs_Type"
class paramspeckwargs "paramspecattrobject *" "&_PyParamSpecKwargs_Type"
class typevartuple "typevartupleobject *" "&_PyTypeVarTuple_Type"
class typealias "typealiasobject *" "&_PyTypeAlias_Type"
class Generic "PyObject *" "&PyGeneric_Type"
[clinic start generated code]*/

// typevarobject is a TypeVar.
type typevarobject struct {
	Object
	name                Value
	bound               Value
	evaluateBound       Value
	constraints         Value
	evaluateConstraints Value
	defaultValue        Value
	evaluateDefault     Value
	covariant           bool
	contravariant       bool
	inferVariance       bool

	// orochi: the managed dict and the managed list of weak references.
	dict        *DictObject
	weakreflist *weakrefList
}

// typevartupleobject is a TypeVarTuple.
type typevartupleobject struct {
	Object
	name            Value
	bound           Value
	defaultValue    Value
	evaluateDefault Value
	covariant       bool
	contravariant   bool
	inferVariance   bool

	// orochi: the managed dict and the managed list of weak references.
	dict        *DictObject
	weakreflist *weakrefList
}

// paramspecobject is a ParamSpec.
type paramspecobject struct {
	Object
	name            Value
	bound           Value
	defaultValue    Value
	evaluateDefault Value
	covariant       bool
	contravariant   bool
	inferVariance   bool

	// orochi: the managed dict and the managed list of weak references.
	dict        *DictObject
	weakreflist *weakrefList
}

// typealiasobject is a TypeAliasType.
type typealiasobject struct {
	Object
	name         Value
	qualname     Value
	typeParams   Value
	computeValue Value
	value        Value
	module       Value
}

// The formats of the __annotate__ functions (enum _PyAnnotateFormat of
// Include/internal/pycore_object.h). orochi: here, as typevarobject.c is
// their only user in the runtime.
const (
	_Py_ANNOTATE_FORMAT_VALUE                   = 1
	_Py_ANNOTATE_FORMAT_VALUE_WITH_FAKE_GLOBALS = 2
	_Py_ANNOTATE_FORMAT_FORWARDREF              = 3
	_Py_ANNOTATE_FORMAT_STRING                  = 4
)

// _Py_interp_cached_objects holds the types that _Py_initialize_generic
// makes for an interpreter (struct _Py_interp_cached_objects of
// Include/internal/pycore_interp_structs.h, interp->cached_objects).
// orochi: only its fields of the TypeVar and related types; the
// interpreter holds it as Interpreter.cachedObjects.
type _Py_interp_cached_objects struct {
	/* TypeVar and related types */
	genericType         *TypeObject
	typevarType         *TypeObject
	typevartupleType    *TypeObject
	paramspecType       *TypeObject
	paramspecargsType   *TypeObject
	paramspeckwargsType *TypeObject
	constevaluatorType  *TypeObject

	// dictDescriptor and weakrefDescriptor are the shared __dict__ and
	// __weakref__ descriptors of the classes of the interpreter
	// (CPython's interp->cached_objects.dict_descriptor and
	// .weakref_descriptor).
	dictDescriptor    Value
	weakrefDescriptor Value
}

/* The parsing of the arguments that Argument Clinic generates
   (Objects/clinic/typevarobject.c.h). */

var typevar_new_parser = _PyArg_Parser{
	keywords: []string{"name", "bound", "default", "covariant", "contravariant", "infer_variance"},
	fname:    "typevar",
}

// typevar_new is TypeVar.__new__: the parsing of its arguments.
func typevar_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [6]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	nkwargs := 0
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	}
	noptargs := min(nargs, 1) + nkwargs - 1
	var name Value
	var constraints Value
	bound := Py_None
	default_value := Py_NoDefault
	covariant := 0
	contravariant := 0
	infer_variance := 0

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &typevar_new_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, true, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if !PyUnicode_Check(fastargs[0]) {
		_PyArg_BadArgument(ts, "typevar", "argument 'name'", "str", fastargs[0])
		goto exit
	}
	name = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !fastargs[1].IsNULL() {
		bound = fastargs[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[2].IsNULL() {
		default_value = fastargs[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[3].IsNULL() {
		covariant = PyObject_IsTrue(ts, fastargs[3])
		if covariant < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[4].IsNULL() {
		contravariant = PyObject_IsTrue(ts, fastargs[4])
		if contravariant < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	infer_variance = PyObject_IsTrue(ts, fastargs[5])
	if infer_variance < 0 {
		goto exit
	}
skip_optional_kwonly:
	constraints = PyTuple_GetSlice(ts, args.value(), 1, math.MaxInt)
	if constraints.IsNULL() {
		goto exit
	}
	return_value = typevar_new_impl(ts, typ, name, constraints, bound, default_value, covariant, contravariant, infer_variance)

exit:
	return return_value
}

const typevar_typing_subst__doc__ = "__typing_subst__($self, arg, /)\n" +
	"--\n" +
	"\n"

// typevar_typing_subst is TypeVar.__typing_subst__.
func typevar_typing_subst(ts *ThreadState, self, arg Value) Value {
	return_value := typevar_typing_subst_impl(ts, cast[typevarobject](self.O), arg)
	return return_value
}

const typevar_typing_prepare_subst__doc__ = "__typing_prepare_subst__($self, alias, args, /)\n" +
	"--\n" +
	"\n"

// typevar_typing_prepare_subst is TypeVar.__typing_prepare_subst__: the
// parsing of its arguments.
func typevar_typing_prepare_subst(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	var alias Value
	var __clinic_args Value
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "__typing_prepare_subst__", nargs, 2, 2) {
		goto exit
	}
	alias = args[0]
	__clinic_args = args[1]
	return_value = typevar_typing_prepare_subst_impl(ts, cast[typevarobject](self.O), alias, __clinic_args)

exit:
	return return_value
}

const typevar_reduce__doc__ = "__reduce__($self, /)\n" +
	"--\n" +
	"\n"

// typevar_reduce is TypeVar.__reduce__.
func typevar_reduce(ts *ThreadState, self Value) Value {
	return typevar_reduce_impl(ts, cast[typevarobject](self.O))
}

const typevar_has_default__doc__ = "has_default($self, /)\n" +
	"--\n" +
	"\n"

// typevar_has_default is TypeVar.has_default.
func typevar_has_default(ts *ThreadState, self Value) Value {
	return typevar_has_default_impl(ts, cast[typevarobject](self.O))
}

var paramspecargs_new_parser = _PyArg_Parser{
	keywords: []string{"origin"},
	fname:    "paramspecargs",
}

// paramspecargs_new is ParamSpecArgs.__new__: the parsing of its
// arguments.
func paramspecargs_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [1]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	var origin Value

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &paramspecargs_new_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	origin = fastargs[0]
	return_value = paramspecargs_new_impl(ts, typ, origin)

exit:
	return return_value
}

var paramspeckwargs_new_parser = _PyArg_Parser{
	keywords: []string{"origin"},
	fname:    "paramspeckwargs",
}

// paramspeckwargs_new is ParamSpecKwargs.__new__: the parsing of its
// arguments.
func paramspeckwargs_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [1]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	var origin Value

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &paramspeckwargs_new_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	origin = fastargs[0]
	return_value = paramspeckwargs_new_impl(ts, typ, origin)

exit:
	return return_value
}

var paramspec_new_parser = _PyArg_Parser{
	keywords: []string{"name", "bound", "default", "covariant", "contravariant", "infer_variance"},
	fname:    "paramspec",
}

// paramspec_new is ParamSpec.__new__: the parsing of its arguments.
func paramspec_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [6]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	nkwargs := 0
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	}
	noptargs := nargs + nkwargs - 1
	var name Value
	bound := Py_None
	default_value := Py_NoDefault
	covariant := 0
	contravariant := 0
	infer_variance := 0

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &paramspec_new_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if !PyUnicode_Check(fastargs[0]) {
		_PyArg_BadArgument(ts, "paramspec", "argument 'name'", "str", fastargs[0])
		goto exit
	}
	name = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !fastargs[1].IsNULL() {
		bound = fastargs[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[2].IsNULL() {
		default_value = fastargs[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[3].IsNULL() {
		covariant = PyObject_IsTrue(ts, fastargs[3])
		if covariant < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[4].IsNULL() {
		contravariant = PyObject_IsTrue(ts, fastargs[4])
		if contravariant < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	infer_variance = PyObject_IsTrue(ts, fastargs[5])
	if infer_variance < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = paramspec_new_impl(ts, typ, name, bound, default_value, covariant, contravariant, infer_variance)

exit:
	return return_value
}

const paramspec_typing_subst__doc__ = "__typing_subst__($self, arg, /)\n" +
	"--\n" +
	"\n"

// paramspec_typing_subst is ParamSpec.__typing_subst__.
func paramspec_typing_subst(ts *ThreadState, self, arg Value) Value {
	return_value := paramspec_typing_subst_impl(ts, cast[paramspecobject](self.O), arg)
	return return_value
}

const paramspec_typing_prepare_subst__doc__ = "__typing_prepare_subst__($self, alias, args, /)\n" +
	"--\n" +
	"\n"

// paramspec_typing_prepare_subst is ParamSpec.__typing_prepare_subst__:
// the parsing of its arguments.
func paramspec_typing_prepare_subst(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	var alias Value
	var __clinic_args Value
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "__typing_prepare_subst__", nargs, 2, 2) {
		goto exit
	}
	alias = args[0]
	__clinic_args = args[1]
	return_value = paramspec_typing_prepare_subst_impl(ts, cast[paramspecobject](self.O), alias, __clinic_args)

exit:
	return return_value
}

const paramspec_reduce__doc__ = "__reduce__($self, /)\n" +
	"--\n" +
	"\n"

// paramspec_reduce is ParamSpec.__reduce__.
func paramspec_reduce(ts *ThreadState, self Value) Value {
	return paramspec_reduce_impl(ts, cast[paramspecobject](self.O))
}

const paramspec_has_default__doc__ = "has_default($self, /)\n" +
	"--\n" +
	"\n"

// paramspec_has_default is ParamSpec.has_default.
func paramspec_has_default(ts *ThreadState, self Value) Value {
	return paramspec_has_default_impl(ts, cast[paramspecobject](self.O))
}

var typevartuple_parser = _PyArg_Parser{
	keywords: []string{"name", "bound", "covariant", "contravariant", "infer_variance", "default"},
	fname:    "typevartuple",
}

// typevartuple is TypeVarTuple.__new__: the parsing of its arguments.
func typevartuple(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [6]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	nkwargs := 0
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	}
	noptargs := nargs + nkwargs - 1
	var name Value
	bound := Py_None
	covariant := 0
	contravariant := 0
	infer_variance := 0
	default_value := Py_NoDefault

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &typevartuple_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if !PyUnicode_Check(fastargs[0]) {
		_PyArg_BadArgument(ts, "typevartuple", "argument 'name'", "str", fastargs[0])
		goto exit
	}
	name = fastargs[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !fastargs[1].IsNULL() {
		bound = fastargs[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[2].IsNULL() {
		covariant = PyObject_IsTrue(ts, fastargs[2])
		if covariant < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[3].IsNULL() {
		contravariant = PyObject_IsTrue(ts, fastargs[3])
		if contravariant < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	if !fastargs[4].IsNULL() {
		infer_variance = PyObject_IsTrue(ts, fastargs[4])
		if infer_variance < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	default_value = fastargs[5]
skip_optional_kwonly:
	return_value = typevartuple_impl(ts, typ, name, bound, covariant, contravariant, infer_variance, default_value)

exit:
	return return_value
}

const typevartuple_typing_subst__doc__ = "__typing_subst__($self, arg, /)\n" +
	"--\n" +
	"\n"

// typevartuple_typing_subst is TypeVarTuple.__typing_subst__.
func typevartuple_typing_subst(ts *ThreadState, self, arg Value) Value {
	return_value := typevartuple_typing_subst_impl(ts, cast[typevartupleobject](self.O), arg)
	return return_value
}

const typevartuple_typing_prepare_subst__doc__ = "__typing_prepare_subst__($self, alias, args, /)\n" +
	"--\n" +
	"\n"

// typevartuple_typing_prepare_subst is
// TypeVarTuple.__typing_prepare_subst__: the parsing of its arguments.
func typevartuple_typing_prepare_subst(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	var alias Value
	var __clinic_args Value
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "__typing_prepare_subst__", nargs, 2, 2) {
		goto exit
	}
	alias = args[0]
	__clinic_args = args[1]
	return_value = typevartuple_typing_prepare_subst_impl(ts, cast[typevartupleobject](self.O), alias, __clinic_args)

exit:
	return return_value
}

const typevartuple_reduce__doc__ = "__reduce__($self, /)\n" +
	"--\n" +
	"\n"

// typevartuple_reduce is TypeVarTuple.__reduce__.
func typevartuple_reduce(ts *ThreadState, self Value) Value {
	return typevartuple_reduce_impl(ts, cast[typevartupleobject](self.O))
}

const typevartuple_has_default__doc__ = "has_default($self, /)\n" +
	"--\n" +
	"\n"

// typevartuple_has_default is TypeVarTuple.has_default.
func typevartuple_has_default(ts *ThreadState, self Value) Value {
	return typevartuple_has_default_impl(ts, cast[typevartupleobject](self.O))
}

const typealias_reduce__doc__ = "__reduce__($self, /)\n" +
	"--\n" +
	"\n"

// typealias_reduce is TypeAliasType.__reduce__.
func typealias_reduce(ts *ThreadState, self Value) Value {
	return typealias_reduce_impl(ts, cast[typealiasobject](self.O))
}

var typealias_new_parser = _PyArg_Parser{
	keywords: []string{"name", "value", "type_params", "qualname"},
	fname:    "typealias",
}

// typealias_new is TypeAliasType.__new__: the parsing of its arguments.
func typealias_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [4]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	nkwargs := 0
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	}
	noptargs := nargs + nkwargs - 2
	var name Value
	var value Value
	type_params := NULL
	qualname := NULL

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &typealias_new_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if !PyUnicode_Check(fastargs[0]) {
		_PyArg_BadArgument(ts, "typealias", "argument 'name'", "str", fastargs[0])
		goto exit
	}
	name = fastargs[0]
	value = fastargs[1]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !fastargs[2].IsNULL() {
		type_params = fastargs[2]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	qualname = fastargs[3]
skip_optional_kwonly:
	return_value = typealias_new_impl(ts, typ, name, value, type_params, qualname)

exit:
	return return_value
}

/* NoDefault is a marker object to indicate that a parameter has no default. */

func NoDefault_repr(ts *ThreadState, op Value) Value {
	return PyUnicode_FromString("typing.NoDefault")
}

func NoDefault_reduce(ts *ThreadState, op Value) Value {
	return PyUnicode_FromString("NoDefault")
}

var nodefault_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methNoargs(NoDefault_reduce), MlFlags: METH_NOARGS},
}

func nodefault_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	if PyTuple_GET_SIZE(args) != 0 || (kwargs != nil && PyDict_GET_SIZE(kwargs) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "NoDefaultType takes no arguments")
		return NULL
	}
	return Py_NoDefault
}

const nodefault_doc = "NoDefaultType()\n" +
	"--\n" +
	"\n" +
	"The type of the NoDefault singleton."

// _PyNoDefault_Type is the type of NoDefault.
var _PyNoDefault_Type TypeObject

// _Py_NoDefaultStruct is NoDefault.
var _Py_NoDefaultStruct Object

// Py_NoDefault is NoDefault, C's &_Py_NoDefaultStruct (orochi: a Value,
// as Py_None is for &_Py_NoneStruct).
var Py_NoDefault = Value{O: &_Py_NoDefaultStruct}

func init() {
	_PyNoDefault_Type = TypeObject{
		TpName:    "NoDefaultType",
		TpRepr:    NoDefault_repr,
		TpFlags:   Py_TPFLAGS_DEFAULT,
		TpDoc:     nodefault_doc,
		TpMethods: nodefault_methods,
		TpNew:     nodefault_new,
	}
	_Py_NoDefaultStruct.ObType = &_PyNoDefault_Type
	registerStaticType(&_PyNoDefault_Type)
}

// constevaluatorobject is a _ConstEvaluator: the evaluate_* function of a
// value given at the creation of its type parameter or type alias.
type constevaluatorobject struct {
	Object
	value Value
}

func constevaluator_repr(ts *ThreadState, self Value) Value {
	ce := cast[constevaluatorobject](self.O)
	return PyUnicode_FromFormat(ts, "<constevaluator %R>", ce.value)
}

func constevaluator_call(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	ce := cast[constevaluatorobject](self.O)
	if !_PyArg_NoKeywords(ts, "constevaluator.__call__", kwargs) {
		return NULL
	}
	var format int
	if !PyArg_ParseTuple(ts, args, "i:constevaluator.__call__", &format) {
		return NULL
	}
	value := ce.value
	if format == _Py_ANNOTATE_FORMAT_STRING {
		writer := PyUnicodeWriter_Create(ts, 5) // cannot be <5
		if writer == nil {
			return NULL
		}
		if PyTuple_Check(value) {
			if PyUnicodeWriter_WriteChar(ts, writer, '(') < 0 {
				PyUnicodeWriter_Discard(writer)
				return NULL
			}
			for i := 0; i < PyTuple_GET_SIZE(asTuple(value)); i++ {
				item := PyTuple_GET_ITEM(asTuple(value), i)
				if i > 0 {
					if PyUnicodeWriter_WriteASCII(ts, writer, ", ") < 0 {
						PyUnicodeWriter_Discard(writer)
						return NULL
					}
				}
				if _Py_typing_type_repr(ts, writer, item) < 0 {
					PyUnicodeWriter_Discard(writer)
					return NULL
				}
			}
			if PyUnicodeWriter_WriteChar(ts, writer, ')') < 0 {
				PyUnicodeWriter_Discard(writer)
				return NULL
			}
		} else {
			if _Py_typing_type_repr(ts, writer, value) < 0 {
				PyUnicodeWriter_Discard(writer)
				return NULL
			}
		}
		return PyUnicodeWriter_Finish(ts, writer)
	}
	return value
}

// constevaluator_tp_call is the tp_call of _ConstEvaluator. orochi:
// TpCall is a vectorcall, which calls constevaluator_call (C's tp_call)
// with the arguments as a tuple and a dict.
func constevaluator_tp_call(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return callTupleDict(ts, constevaluator_call, self, args, kwnames)
}

func constevaluator_alloc(ts *ThreadState, value Value) Value {
	tp := ts.interp.cachedObjects.constevaluatorType
	ce := PyType_GenericAlloc(ts, tp, 0)
	if ce.IsNULL() {
		return NULL
	}
	cast[constevaluatorobject](ce.O).value = value
	return ce
}

const constevaluator_doc = "_ConstEvaluator()\n" +
	"--\n" +
	"\n" +
	"Internal type for implementing evaluation functions."

var constevaluator_spec typevarobject_type_spec

func init() {
	constevaluator_spec = typevarobject_type_spec{
		name:      "_typing._ConstEvaluator",
		basicsize: 24, // sizeof(constevaluatorobject)
		flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_DISALLOW_INSTANTIATION,
		slots: func(t *TypeObject) {
			t.TpDoc = constevaluator_doc
			t.TpRepr = constevaluator_repr
			t.TpCall = constevaluator_tp_call
		},
		layout: layoutOf[constevaluatorobject](0),
	}
}

// _Py_typing_type_repr writes the repr of p in a type expression to
// writer: "..." for Ellipsis, None for NoneType, repr(p) for what looks
// like a GenericAlias, the qualified name of what looks like a class
// (without the module for builtins), else repr(p).
func _Py_typing_type_repr(ts *ThreadState, writer *PyUnicodeWriter, p Value) int {
	var qualname, module, r Value
	var rc int

	if Is(p, Py_Ellipsis) {
		// The Ellipsis object
		r = PyUnicode_FromString("...")
		goto exit
	}

	if Is(p, typeValue(&_PyNone_Type)) {
		return PyUnicodeWriter_WriteASCII(ts, writer, "None")
	}

	rc = PyObject_HasAttrWithError(ts, p, _Py_ID.__origin__.value())
	if rc > 0 {
		rc = PyObject_HasAttrWithError(ts, p, _Py_ID.__args__.value())
	}
	if rc > 0 {
		// It looks like a GenericAlias
		goto use_repr
	}
	if rc < 0 {
		goto exit
	}

	if PyObject_GetOptionalAttr(ts, p, _Py_ID.__qualname__.value(), &qualname) < 0 {
		goto exit
	}
	if qualname.IsNULL() {
		goto use_repr
	}
	if PyObject_GetOptionalAttr(ts, p, _Py_ID.__module__.value(), &module) < 0 {
		goto exit
	}
	if module.IsNULL() || Is(module, Py_None) {
		goto use_repr
	}

	// Looks like a class
	if PyUnicode_Check(module) &&
		_PyUnicode_EqualToASCIIString(asStr(module), "builtins") {
		// builtins don't need a module name
		r = PyObject_Str(ts, qualname)
		goto exit
	} else {
		r = PyUnicode_FromFormat(ts, "%S.%S", module, qualname)
		goto exit
	}

use_repr:
	r = PyObject_Repr(ts, p)
exit:
	if r.IsNULL() {
		return -1
	}
	rc = PyUnicodeWriter_WriteStr(ts, writer, r)
	return rc
}

// call_typing_func_object is unionobject.go's: unionobject.c has the same
// static function.

// typevarobject_type_check is typevarobject.c's type_check:
// typing._type_check(arg, msg), or NoneType for None. orochi: renamed, as
// unionobject.go has unionobject.c's type_check, which lets the args that
// can be in a union through without calling typing.
func typevarobject_type_check(ts *ThreadState, arg Value, msg string) Value {
	// Calling typing.py here leads to bootstrapping problems
	if Is(arg, Py_None) {
		return typeValue(Py_TYPE(arg))
	}
	message_str := PyUnicode_FromString(msg)
	args := []Value{arg, message_str}
	result := call_typing_func_object(ts, "_type_check", args)
	return result
}

/*
 * Return a typing.Union. This is used as the nb_or (|) operator for
 * TypeVar and ParamSpec. We use this rather than _Py_union_type_or
 * (which would produce a types.Union) because historically TypeVar
 * supported unions with string forward references, and we want to
 * preserve that behavior. _Py_union_type_or only allows a small set
 * of types.
 */

// typevarobject_make_union is typevarobject.c's make_union. orochi:
// renamed, as unionobject.go has unionobject.c's make_union.
func typevarobject_make_union(ts *ThreadState, self, other Value) Value {
	args := PyTuple_Pack(self, other)
	u := _Py_union_from_tuple(ts, args)
	return u
}

// caller returns the module of the function that runs in the current
// frame, or None.
func caller(ts *ThreadState) Value {
	f := ts.currentFrame
	if f == nil {
		return Py_None
	}
	if f == nil || f.fFuncobj.IsNULL() {
		return Py_None
	}
	r := PyFunction_GetModule(ts, f.fFuncobj)
	if r.IsNULL() {
		PyErr_Clear(ts)
		return Py_None
	}
	return r
}

// unpack returns typing.Unpack[self].
func unpack(ts *ThreadState, self Value) Value {
	typing := PyImport_ImportModule(ts, "typing")
	if typing.IsNULL() {
		return NULL
	}
	unpack := PyObject_GetAttrString(ts, typing, "Unpack")
	if unpack.IsNULL() {
		return NULL
	}
	unpacked := PyObject_GetItem(ts, unpack, self)
	return unpacked
}

func contains_typevartuple(ts *ThreadState, params *TupleObject) int {
	n := PyTuple_GET_SIZE(params)
	tp := ts.interp.cachedObjects.typevartupleType
	for i := 0; i < n; i++ {
		param := PyTuple_GET_ITEM(params, i)
		if Py_IS_TYPE(param, tp) {
			return 1
		}
	}
	return 0
}

func unpack_typevartuples(ts *ThreadState, params Value) Value {
	// TypeVarTuple must be unpacked when passed to Generic, so we do that here.
	if contains_typevartuple(ts, asTuple(params)) != 0 {
		n := PyTuple_GET_SIZE(asTuple(params))
		new_params := PyTuple_New(n)
		tp := ts.interp.cachedObjects.typevartupleType
		for i := 0; i < n; i++ {
			param := PyTuple_GET_ITEM(asTuple(params), i)
			if Py_IS_TYPE(param, tp) {
				unpacked := unpack(ts, param)
				if unpacked.IsNULL() {
					return NULL
				}
				PyTuple_SET_ITEM(new_params, i, unpacked)
			} else {
				PyTuple_SET_ITEM(new_params, i, param)
			}
		}
		return new_params.value()
	} else {
		return params
	}
}

func typevar_repr(ts *ThreadState, self Value) Value {
	tv := cast[typevarobject](self.O)

	if tv.inferVariance {
		return tv.name
	}

	var variance byte
	if tv.covariant {
		variance = '+'
	} else if tv.contravariant {
		variance = '-'
	} else {
		variance = '~'
	}
	return PyUnicode_FromFormat(ts, "%c%U", variance, tv.name)
}

var typevar_members = []PyMemberDef{
	readonlyMember(objectMember[typevarobject]("__name__", func(tv *typevarobject) *Value { return &tv.name }, "")),
	// Py_T_BOOL
	{Name: "__covariant__",
		Get:      func(ts *ThreadState, obj Value) Value { return PyBool_FromLong(cast[typevarobject](obj.O).covariant) },
		Flags:    Py_READONLY,
		ReadOnly: true},
	// Py_T_BOOL
	{Name: "__contravariant__",
		Get: func(ts *ThreadState, obj Value) Value {
			return PyBool_FromLong(cast[typevarobject](obj.O).contravariant)
		},
		Flags:    Py_READONLY,
		ReadOnly: true},
	// Py_T_BOOL
	{Name: "__infer_variance__",
		Get: func(ts *ThreadState, obj Value) Value {
			return PyBool_FromLong(cast[typevarobject](obj.O).inferVariance)
		},
		Flags:    Py_READONLY,
		ReadOnly: true},
}

func typevar_bound(ts *ThreadState, op Value, closure any) Value {
	self := cast[typevarobject](op.O)
	if !self.bound.IsNULL() {
		return self.bound
	}
	if self.evaluateBound.IsNULL() {
		return Py_None
	}
	bound := PyObject_CallNoArgs(ts, self.evaluateBound)
	self.bound = bound
	return bound
}

func typevar_default(ts *ThreadState, op Value, closure any) Value {
	self := cast[typevarobject](op.O)
	if !self.defaultValue.IsNULL() {
		return self.defaultValue
	}
	if self.evaluateDefault.IsNULL() {
		return Py_NoDefault
	}
	default_value := PyObject_CallNoArgs(ts, self.evaluateDefault)
	self.defaultValue = default_value
	return default_value
}

func typevar_constraints(ts *ThreadState, op Value, closure any) Value {
	self := cast[typevarobject](op.O)
	if !self.constraints.IsNULL() {
		return self.constraints
	}
	if self.evaluateConstraints.IsNULL() {
		return PyTuple_New(0).value()
	}
	constraints := PyObject_CallNoArgs(ts, self.evaluateConstraints)
	self.constraints = constraints
	return constraints
}

func typevar_evaluate_bound(ts *ThreadState, op Value, closure any) Value {
	self := cast[typevarobject](op.O)
	if !self.evaluateBound.IsNULL() {
		return self.evaluateBound
	}
	if !self.bound.IsNULL() {
		return constevaluator_alloc(ts, self.bound)
	}
	return Py_None
}

func typevar_evaluate_constraints(ts *ThreadState, op Value, closure any) Value {
	self := cast[typevarobject](op.O)
	if !self.evaluateConstraints.IsNULL() {
		return self.evaluateConstraints
	}
	if !self.constraints.IsNULL() {
		return constevaluator_alloc(ts, self.constraints)
	}
	return Py_None
}

func typevar_evaluate_default(ts *ThreadState, op Value, closure any) Value {
	self := cast[typevarobject](op.O)
	if !self.evaluateDefault.IsNULL() {
		return self.evaluateDefault
	}
	if !self.defaultValue.IsNULL() {
		return constevaluator_alloc(ts, self.defaultValue)
	}
	return Py_None
}

var typevar_getset = []PyGetSetDef{
	{Name: "__bound__", Get: typevar_bound},
	{Name: "__constraints__", Get: typevar_constraints},
	{Name: "__default__", Get: typevar_default},
	{Name: "evaluate_bound", Get: typevar_evaluate_bound},
	{Name: "evaluate_constraints", Get: typevar_evaluate_constraints},
	{Name: "evaluate_default", Get: typevar_evaluate_default},
}

func typevar_alloc(ts *ThreadState, name, bound, evaluate_bound,
	constraints, evaluate_constraints,
	default_value Value,
	covariant, contravariant, infer_variance bool,
	module Value) *typevarobject {
	tp := ts.interp.cachedObjects.typevarType
	o := PyType_GenericAlloc(ts, tp, 0)
	if o.IsNULL() {
		return nil
	}
	tv := cast[typevarobject](o.O)

	tv.name = name

	tv.bound = bound
	tv.evaluateBound = evaluate_bound
	tv.constraints = constraints
	tv.evaluateConstraints = evaluate_constraints
	tv.defaultValue = default_value
	tv.evaluateDefault = NULL

	tv.covariant = covariant
	tv.contravariant = contravariant
	tv.inferVariance = infer_variance

	if !module.IsNULL() {
		if PyObject_SetAttrString(ts, o, "__module__", module) < 0 {
			return nil
		}
	}

	return tv
}

/*[clinic input]
@classmethod
typevar.__new__ as typevar_new

    name: object(subclass_of="&PyUnicode_Type")
    *constraints: tuple
    bound: object = None
    default as default_value: object(c_default="&_Py_NoDefaultStruct") = typing.NoDefault
    covariant: bool = False
    contravariant: bool = False
    infer_variance: bool = False

Create a TypeVar.
[clinic start generated code]*/

func typevar_new_impl(ts *ThreadState, typ *TypeObject, name, constraints,
	bound, default_value Value, covariant,
	contravariant, infer_variance int) Value {
	if covariant != 0 && contravariant != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"Bivariant types are not supported.")
		return NULL
	}

	if infer_variance != 0 && (covariant != 0 || contravariant != 0) {
		PyErr_SetString(ts, PyExc_ValueError,
			"Variance cannot be specified with infer_variance.")
		return NULL
	}

	if Is(bound, Py_None) {
		bound = NULL
	}
	if !bound.IsNULL() {
		bound = typevarobject_type_check(ts, bound, "Bound must be a type.")
		if bound.IsNULL() {
			return NULL
		}
	}

	n_constraints := PyTuple_GET_SIZE(asTuple(constraints))
	if n_constraints == 1 {
		PyErr_SetString(ts, PyExc_TypeError,
			"A single constraint is not allowed")
		return NULL
	} else if n_constraints == 0 {
		constraints = NULL
	} else if !bound.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"Constraints cannot be combined with bound=...")
		return NULL
	}
	module := caller(ts)
	if module.IsNULL() {
		return NULL
	}

	tv := valueOf(typevar_alloc(ts, name, bound, NULL,
		constraints, NULL,
		default_value,
		covariant != 0, contravariant != 0,
		infer_variance != 0, module))
	return tv
}

/*[clinic input]
typevar.__typing_subst__ as typevar_typing_subst

    arg: object
    /

[clinic start generated code]*/

func typevar_typing_subst_impl(ts *ThreadState, self *typevarobject, arg Value) Value {
	args := []Value{valueOf(self), arg}
	result := call_typing_func_object(ts, "_typevar_subst", args)
	return result
}

/*[clinic input]
typevar.__typing_prepare_subst__ as typevar_typing_prepare_subst

    alias: object
    args: object
    /

[clinic start generated code]*/

func typevar_typing_prepare_subst_impl(ts *ThreadState, self *typevarobject, alias,
	args Value) Value {
	params := PyObject_GetAttrString(ts, alias, "__parameters__")
	if params.IsNULL() {
		return NULL
	}
	i := PySequence_Index(ts, params, valueOf(self))
	if i == -1 {
		return NULL
	}
	args_len := PySequence_Length(ts, args)
	if args_len == -1 {
		return NULL
	}
	if i < args_len {
		// We already have a value for our TypeVar
		return args
	} else if i == args_len {
		// If the TypeVar has a default, use it.
		dflt := typevar_default(ts, valueOf(self), nil)
		if dflt.IsNULL() {
			return NULL
		}
		if !Is(dflt, Py_NoDefault) {
			new_args := PyTuple_Pack(dflt)
			result := PySequence_Concat(ts, args, new_args)
			return result
		}
	}
	PyErr_Format(ts, PyExc_TypeError,
		"Too few arguments for %S; actual %zd, expected at least %zd",
		alias, args_len, i+1)
	return NULL
}

/*[clinic input]
typevar.__reduce__ as typevar_reduce

[clinic start generated code]*/

func typevar_reduce_impl(ts *ThreadState, self *typevarobject) Value {
	return self.name
}

/*[clinic input]
typevar.has_default as typevar_has_default

[clinic start generated code]*/

func typevar_has_default_impl(ts *ThreadState, self *typevarobject) Value {
	if !self.evaluateDefault.IsNULL() ||
		(!Is(self.defaultValue, Py_NoDefault) && !self.defaultValue.IsNULL()) {
		return Py_True
	}
	return Py_False
}

func typevar_mro_entries(ts *ThreadState, self, args Value) Value {
	PyErr_SetString(ts, PyExc_TypeError,
		"Cannot subclass an instance of TypeVar")
	return NULL
}

var typevar_methods = []PyMethodDef{
	// TYPEVAR_TYPING_SUBST_METHODDEF
	{MlName: "__typing_subst__", MlMeth: methO(typevar_typing_subst), MlFlags: METH_O,
		MlDoc: typevar_typing_subst__doc__},
	// TYPEVAR_TYPING_PREPARE_SUBST_METHODDEF
	{MlName: "__typing_prepare_subst__", MlMeth: methFastcall(typevar_typing_prepare_subst), MlFlags: METH_FASTCALL,
		MlDoc: typevar_typing_prepare_subst__doc__},
	// TYPEVAR_REDUCE_METHODDEF
	{MlName: "__reduce__", MlMeth: methNoargs(typevar_reduce), MlFlags: METH_NOARGS,
		MlDoc: typevar_reduce__doc__},
	// TYPEVAR_HAS_DEFAULT_METHODDEF
	{MlName: "has_default", MlMeth: methNoargs(typevar_has_default), MlFlags: METH_NOARGS,
		MlDoc: typevar_has_default__doc__},
	{MlName: "__mro_entries__", MlMeth: methO(typevar_mro_entries), MlFlags: METH_O},
}

const typevar_doc = "Type variable.\n" +
	"\n" +
	"The preferred way to construct a type variable is via the dedicated\n" +
	"syntax for generic functions, classes, and type aliases::\n" +
	"\n" +
	"    class Sequence[T]:  # T is a TypeVar\n" +
	"        ...\n" +
	"\n" +
	"This syntax can also be used to create bound and constrained type\n" +
	"variables::\n" +
	"\n" +
	"    # S is a TypeVar bound to str\n" +
	"    class StrSequence[S: str]:\n" +
	"        ...\n" +
	"\n" +
	"    # A is a TypeVar constrained to str or bytes\n" +
	"    class StrOrBytesSequence[A: (str, bytes)]:\n" +
	"        ...\n" +
	"\n" +
	"Type variables can also have defaults:\n" +
	"\n" +
	"    class IntDefault[T = int]:\n" +
	"        ...\n" +
	"\n" +
	"However, if desired, reusable type variables can also be constructed\n" +
	"manually, like so::\n" +
	"\n" +
	"   T = TypeVar('T')  # Can be anything\n" +
	"   S = TypeVar('S', bound=str)  # Can be any subtype of str\n" +
	"   A = TypeVar('A', str, bytes)  # Must be exactly str or bytes\n" +
	"   D = TypeVar('D', default=int)  # Defaults to int\n" +
	"\n" +
	"Type variables exist primarily for the benefit of static type\n" +
	"checkers.  They serve as the parameters for generic types as well\n" +
	"as for generic function and type alias definitions.\n" +
	"\n" +
	"The variance of type variables is inferred by type checkers when they\n" +
	"are created through the type parameter syntax and when\n" +
	"``infer_variance=True`` is passed. Manually created type variables may\n" +
	"be explicitly marked covariant or contravariant by passing\n" +
	"``covariant=True`` or ``contravariant=True``. By default, manually\n" +
	"created type variables are invariant. See PEP 484 and PEP 695 for more\n" +
	"details.\n"

var typevar_spec typevarobject_type_spec

func init() {
	typevar_spec = typevarobject_type_spec{
		name:      "typing.TypeVar",
		basicsize: 80, // sizeof(typevarobject)
		flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_MANAGED_DICT | Py_TPFLAGS_MANAGED_WEAKREF,
		slots: func(t *TypeObject) {
			t.TpDoc = typevar_doc
			t.TpMethods = typevar_methods
			t.NbOr = typevarobject_make_union
			t.TpNew = typevar_new
			t.TpRepr = typevar_repr
			t.TpMembers = typevar_members
			t.TpGetset = typevar_getset
		},
		layout: layoutOfWeak(unsafe.Offsetof(typevarobject{}.dict),
			func(o *typevarobject) **weakrefList { return &o.weakreflist }),
	}
}

// paramspecattrobject is a ParamSpecArgs or a ParamSpecKwargs.
type paramspecattrobject struct {
	Object
	origin Value // C's __origin__

	// orochi: the managed list of weak references.
	weakreflist *weakrefList
}

func paramspecattr_richcompare(ts *ThreadState, a, b Value, op int) Value {
	if !Py_IS_TYPE(a, Py_TYPE(b)) {
		return Py_NotImplemented
	}
	if op != Py_EQ && op != Py_NE {
		return Py_NotImplemented
	}
	lhs := cast[paramspecattrobject](a.O) // may be unsafe
	rhs := cast[paramspecattrobject](b.O) // safe fast cast
	return PyObject_RichCompare(ts, lhs.origin, rhs.origin, op)
}

var paramspecattr_members = []PyMemberDef{
	readonlyMember(objectMember[paramspecattrobject]("__origin__", func(psa *paramspecattrobject) *Value { return &psa.origin }, "")),
}

func paramspecattr_new(ts *ThreadState, tp *TypeObject, origin Value) *paramspecattrobject {
	o := PyType_GenericAlloc(ts, tp, 0)
	if o.IsNULL() {
		return nil
	}
	psa := cast[paramspecattrobject](o.O)
	psa.origin = origin
	return psa
}

func paramspecargs_repr(ts *ThreadState, self Value) Value {
	psa := cast[paramspecattrobject](self.O)
	tp := ts.interp.cachedObjects.paramspecType
	if Py_IS_TYPE(psa.origin, tp) {
		return PyUnicode_FromFormat(ts, "%U.args",
			cast[paramspecobject](psa.origin.O).name)
	}
	return PyUnicode_FromFormat(ts, "%R.args", psa.origin)
}

/*[clinic input]
@classmethod
paramspecargs.__new__ as paramspecargs_new

    origin: object

Create a ParamSpecArgs object.
[clinic start generated code]*/

func paramspecargs_new_impl(ts *ThreadState, typ *TypeObject, origin Value) Value {
	return valueOf(paramspecattr_new(ts, typ, origin))
}

func paramspecargs_mro_entries(ts *ThreadState, self, args Value) Value {
	PyErr_SetString(ts, PyExc_TypeError,
		"Cannot subclass an instance of ParamSpecArgs")
	return NULL
}

var paramspecargs_methods = []PyMethodDef{
	{MlName: "__mro_entries__", MlMeth: methO(paramspecargs_mro_entries), MlFlags: METH_O},
}

const paramspecargs_doc = "The args for a ParamSpec object.\n" +
	"\n" +
	"Given a ParamSpec object P, P.args is an instance of ParamSpecArgs.\n" +
	"\n" +
	"ParamSpecArgs objects have a reference back to their ParamSpec::\n" +
	"\n" +
	"    >>> P = ParamSpec(\"P\")\n" +
	"    >>> P.args.__origin__ is P\n" +
	"    True\n" +
	"\n" +
	"This type is meant for runtime introspection and has no special meaning\n" +
	"to static type checkers.\n"

var paramspecargs_spec typevarobject_type_spec

func init() {
	paramspecargs_spec = typevarobject_type_spec{
		name:      "typing.ParamSpecArgs",
		basicsize: 24, // sizeof(paramspecattrobject)
		flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_MANAGED_WEAKREF,
		slots: func(t *TypeObject) {
			t.TpDoc = paramspecargs_doc
			t.TpMethods = paramspecargs_methods
			t.TpNew = paramspecargs_new
			t.TpRepr = paramspecargs_repr
			t.TpMembers = paramspecattr_members
			t.TpRichcompare = paramspecattr_richcompare
		},
		layout: layoutOfWeak(0, func(o *paramspecattrobject) **weakrefList { return &o.weakreflist }),
	}
}

func paramspeckwargs_repr(ts *ThreadState, self Value) Value {
	psk := cast[paramspecattrobject](self.O)

	tp := ts.interp.cachedObjects.paramspecType
	if Py_IS_TYPE(psk.origin, tp) {
		return PyUnicode_FromFormat(ts, "%U.kwargs",
			cast[paramspecobject](psk.origin.O).name)
	}
	return PyUnicode_FromFormat(ts, "%R.kwargs", psk.origin)
}

/*[clinic input]
@classmethod
paramspeckwargs.__new__ as paramspeckwargs_new

    origin: object

Create a ParamSpecKwargs object.
[clinic start generated code]*/

func paramspeckwargs_new_impl(ts *ThreadState, typ *TypeObject, origin Value) Value {
	return valueOf(paramspecattr_new(ts, typ, origin))
}

func paramspeckwargs_mro_entries(ts *ThreadState, self, args Value) Value {
	PyErr_SetString(ts, PyExc_TypeError,
		"Cannot subclass an instance of ParamSpecKwargs")
	return NULL
}

var paramspeckwargs_methods = []PyMethodDef{
	{MlName: "__mro_entries__", MlMeth: methO(paramspeckwargs_mro_entries), MlFlags: METH_O},
}

const paramspeckwargs_doc = "The kwargs for a ParamSpec object.\n" +
	"\n" +
	"Given a ParamSpec object P, P.kwargs is an instance of ParamSpecKwargs.\n" +
	"\n" +
	"ParamSpecKwargs objects have a reference back to their ParamSpec::\n" +
	"\n" +
	"    >>> P = ParamSpec(\"P\")\n" +
	"    >>> P.kwargs.__origin__ is P\n" +
	"    True\n" +
	"\n" +
	"This type is meant for runtime introspection and has no special meaning\n" +
	"to static type checkers.\n"

var paramspeckwargs_spec typevarobject_type_spec

func init() {
	paramspeckwargs_spec = typevarobject_type_spec{
		name:      "typing.ParamSpecKwargs",
		basicsize: 24, // sizeof(paramspecattrobject)
		flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_MANAGED_WEAKREF,
		slots: func(t *TypeObject) {
			t.TpDoc = paramspeckwargs_doc
			t.TpMethods = paramspeckwargs_methods
			t.TpNew = paramspeckwargs_new
			t.TpRepr = paramspeckwargs_repr
			t.TpMembers = paramspecattr_members
			t.TpRichcompare = paramspecattr_richcompare
		},
		layout: layoutOfWeak(0, func(o *paramspecattrobject) **weakrefList { return &o.weakreflist }),
	}
}

func paramspec_repr(ts *ThreadState, self Value) Value {
	ps := cast[paramspecobject](self.O)

	if ps.inferVariance {
		return ps.name
	}

	var variance byte
	if ps.covariant {
		variance = '+'
	} else if ps.contravariant {
		variance = '-'
	} else {
		variance = '~'
	}
	return PyUnicode_FromFormat(ts, "%c%U", variance, ps.name)
}

var paramspec_members = []PyMemberDef{
	readonlyMember(objectMember[paramspecobject]("__name__", func(ps *paramspecobject) *Value { return &ps.name }, "")),
	readonlyMember(objectMember[paramspecobject]("__bound__", func(ps *paramspecobject) *Value { return &ps.bound }, "")),
	// Py_T_BOOL
	{Name: "__covariant__",
		Get:      func(ts *ThreadState, obj Value) Value { return PyBool_FromLong(cast[paramspecobject](obj.O).covariant) },
		Flags:    Py_READONLY,
		ReadOnly: true},
	// Py_T_BOOL
	{Name: "__contravariant__",
		Get: func(ts *ThreadState, obj Value) Value {
			return PyBool_FromLong(cast[paramspecobject](obj.O).contravariant)
		},
		Flags:    Py_READONLY,
		ReadOnly: true},
	// Py_T_BOOL
	{Name: "__infer_variance__",
		Get: func(ts *ThreadState, obj Value) Value {
			return PyBool_FromLong(cast[paramspecobject](obj.O).inferVariance)
		},
		Flags:    Py_READONLY,
		ReadOnly: true},
}

func paramspec_args(ts *ThreadState, self Value, closure any) Value {
	tp := ts.interp.cachedObjects.paramspecargsType
	return valueOf(paramspecattr_new(ts, tp, self))
}

func paramspec_kwargs(ts *ThreadState, self Value, closure any) Value {
	tp := ts.interp.cachedObjects.paramspeckwargsType
	return valueOf(paramspecattr_new(ts, tp, self))
}

func paramspec_default(ts *ThreadState, op Value, closure any) Value {
	self := cast[paramspecobject](op.O)
	if !self.defaultValue.IsNULL() {
		return self.defaultValue
	}
	if self.evaluateDefault.IsNULL() {
		return Py_NoDefault
	}
	default_value := PyObject_CallNoArgs(ts, self.evaluateDefault)
	self.defaultValue = default_value
	return default_value
}

func paramspec_evaluate_default(ts *ThreadState, op Value, closure any) Value {
	self := cast[paramspecobject](op.O)
	if !self.evaluateDefault.IsNULL() {
		return self.evaluateDefault
	}
	if !self.defaultValue.IsNULL() {
		return constevaluator_alloc(ts, self.defaultValue)
	}
	return Py_None
}

var paramspec_getset = []PyGetSetDef{
	{Name: "args", Get: paramspec_args, Doc: "Represents positional arguments."},
	{Name: "kwargs", Get: paramspec_kwargs, Doc: "Represents keyword arguments."},
	{Name: "__default__", Get: paramspec_default, Doc: "The default value for this ParamSpec."},
	{Name: "evaluate_default", Get: paramspec_evaluate_default},
}

func paramspec_alloc(ts *ThreadState, name, bound, default_value Value, covariant,
	contravariant, infer_variance bool, module Value) *paramspecobject {
	tp := ts.interp.cachedObjects.paramspecType
	o := PyType_GenericAlloc(ts, tp, 0)
	if o.IsNULL() {
		return nil
	}
	ps := cast[paramspecobject](o.O)
	ps.name = name
	ps.bound = bound
	ps.covariant = covariant
	ps.contravariant = contravariant
	ps.inferVariance = infer_variance
	ps.defaultValue = default_value
	ps.evaluateDefault = NULL
	if !module.IsNULL() {
		if PyObject_SetAttrString(ts, o, "__module__", module) < 0 {
			return nil
		}
	}
	return ps
}

/*[clinic input]
@classmethod
paramspec.__new__ as paramspec_new

    name: object(subclass_of="&PyUnicode_Type")
    *
    bound: object = None
    default as default_value: object(c_default="&_Py_NoDefaultStruct") = typing.NoDefault
    covariant: bool = False
    contravariant: bool = False
    infer_variance: bool = False

Create a ParamSpec object.
[clinic start generated code]*/

func paramspec_new_impl(ts *ThreadState, typ *TypeObject, name, bound,
	default_value Value, covariant, contravariant,
	infer_variance int) Value {
	if covariant != 0 && contravariant != 0 {
		PyErr_SetString(ts, PyExc_ValueError, "Bivariant types are not supported.")
		return NULL
	}
	if infer_variance != 0 && (covariant != 0 || contravariant != 0) {
		PyErr_SetString(ts, PyExc_ValueError, "Variance cannot be specified with infer_variance.")
		return NULL
	}
	module := caller(ts)
	if module.IsNULL() {
		return NULL
	}
	ps := valueOf(paramspec_alloc(ts,
		name, bound, default_value, covariant != 0, contravariant != 0, infer_variance != 0, module))
	return ps
}

/*[clinic input]
paramspec.__typing_subst__ as paramspec_typing_subst

    arg: object
    /

[clinic start generated code]*/

func paramspec_typing_subst_impl(ts *ThreadState, self *paramspecobject, arg Value) Value {
	args := []Value{valueOf(self), arg}
	result := call_typing_func_object(ts, "_paramspec_subst", args)
	return result
}

/*[clinic input]
paramspec.__typing_prepare_subst__ as paramspec_typing_prepare_subst

    alias: object
    args: object
    /

[clinic start generated code]*/

func paramspec_typing_prepare_subst_impl(ts *ThreadState, self *paramspecobject, alias,
	args Value) Value {
	args_array := []Value{valueOf(self), alias, args}
	result := call_typing_func_object(ts,
		"_paramspec_prepare_subst", args_array)
	return result
}

/*[clinic input]
paramspec.__reduce__ as paramspec_reduce

[clinic start generated code]*/

func paramspec_reduce_impl(ts *ThreadState, self *paramspecobject) Value {
	return self.name
}

/*[clinic input]
paramspec.has_default as paramspec_has_default

[clinic start generated code]*/

func paramspec_has_default_impl(ts *ThreadState, self *paramspecobject) Value {
	if !self.evaluateDefault.IsNULL() ||
		(!Is(self.defaultValue, Py_NoDefault) && !self.defaultValue.IsNULL()) {
		return Py_True
	}
	return Py_False
}

func paramspec_mro_entries(ts *ThreadState, self, args Value) Value {
	PyErr_SetString(ts, PyExc_TypeError,
		"Cannot subclass an instance of ParamSpec")
	return NULL
}

var paramspec_methods = []PyMethodDef{
	// PARAMSPEC_TYPING_SUBST_METHODDEF
	{MlName: "__typing_subst__", MlMeth: methO(paramspec_typing_subst), MlFlags: METH_O,
		MlDoc: paramspec_typing_subst__doc__},
	// PARAMSPEC_TYPING_PREPARE_SUBST_METHODDEF
	{MlName: "__typing_prepare_subst__", MlMeth: methFastcall(paramspec_typing_prepare_subst), MlFlags: METH_FASTCALL,
		MlDoc: paramspec_typing_prepare_subst__doc__},
	// PARAMSPEC_HAS_DEFAULT_METHODDEF
	{MlName: "has_default", MlMeth: methNoargs(paramspec_has_default), MlFlags: METH_NOARGS,
		MlDoc: paramspec_has_default__doc__},
	// PARAMSPEC_REDUCE_METHODDEF
	{MlName: "__reduce__", MlMeth: methNoargs(paramspec_reduce), MlFlags: METH_NOARGS,
		MlDoc: paramspec_reduce__doc__},
	{MlName: "__mro_entries__", MlMeth: methO(paramspec_mro_entries), MlFlags: METH_O},
}

const paramspec_doc = "Parameter specification variable.\n" +
	"\n" +
	"The preferred way to construct a parameter specification is via the\n" +
	"dedicated syntax for generic functions, classes, and type aliases,\n" +
	"where the use of '**' creates a parameter specification::\n" +
	"\n" +
	"    type IntFunc[**P] = Callable[P, int]\n" +
	"\n" +
	"The following syntax creates a parameter specification that defaults\n" +
	"to a callable accepting two positional-only arguments of types int\n" +
	"and str:\n" +
	"\n" +
	"    type IntFuncDefault[**P = [int, str]] = Callable[P, int]\n" +
	"\n" +
	"For compatibility with Python 3.11 and earlier, ParamSpec objects\n" +
	"can also be created as follows::\n" +
	"\n" +
	"    P = ParamSpec('P')\n" +
	"    DefaultP = ParamSpec('DefaultP', default=[int, str])\n" +
	"\n" +
	"Parameter specification variables exist primarily for the benefit of\n" +
	"static type checkers.  They are used to forward the parameter types of\n" +
	"one callable to another callable, a pattern commonly found in\n" +
	"higher-order functions and decorators.  They are only valid when used\n" +
	"in ``Concatenate``, or as the first argument to ``Callable``, or as\n" +
	"parameters for user-defined Generics. See class Generic for more\n" +
	"information on generic types.\n" +
	"\n" +
	"An example for annotating a decorator::\n" +
	"\n" +
	"    def add_logging[**P, T](f: Callable[P, T]) -> Callable[P, T]:\n" +
	"        '''A type-safe decorator to add logging to a function.'''\n" +
	"        def inner(*args: P.args, **kwargs: P.kwargs) -> T:\n" +
	"            logging.info(f'{f.__name__} was called')\n" +
	"            return f(*args, **kwargs)\n" +
	"        return inner\n" +
	"\n" +
	"    @add_logging\n" +
	"    def add_two(x: float, y: float) -> float:\n" +
	"        '''Add two numbers together.'''\n" +
	"        return x + y\n" +
	"\n" +
	"Parameter specification variables can be introspected. e.g.::\n" +
	"\n" +
	"    >>> P = ParamSpec(\"P\")\n" +
	"    >>> P.__name__\n" +
	"    'P'\n" +
	"\n" +
	"Note that only parameter specification variables defined in the global\n" +
	"scope can be pickled.\n"

var paramspec_spec typevarobject_type_spec

func init() {
	paramspec_spec = typevarobject_type_spec{
		name:      "typing.ParamSpec",
		basicsize: 56, // sizeof(paramspecobject)
		flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_MANAGED_DICT | Py_TPFLAGS_MANAGED_WEAKREF,
		slots: func(t *TypeObject) {
			t.TpDoc = paramspec_doc
			t.TpMembers = paramspec_members
			t.TpMethods = paramspec_methods
			t.TpGetset = paramspec_getset
			// Unions of ParamSpecs have no defined meaning, but they were allowed
			// by the Python implementation, so we allow them here too.
			t.NbOr = typevarobject_make_union
			t.TpNew = paramspec_new
			t.TpRepr = paramspec_repr
		},
		layout: layoutOfWeak(unsafe.Offsetof(paramspecobject{}.dict),
			func(o *paramspecobject) **weakrefList { return &o.weakreflist }),
	}
}

func unpack_iter(ts *ThreadState, self Value) Value {
	unpacked := unpack(ts, self)
	if unpacked.IsNULL() {
		return NULL
	}
	tuple := PyTuple_Pack(unpacked)
	result := PyObject_GetIter(ts, tuple)
	return result
}

func typevartuple_repr(ts *ThreadState, self Value) Value {
	tvt := cast[typevartupleobject](self.O)

	if tvt.inferVariance {
		return tvt.name
	}

	var variance byte
	if tvt.covariant {
		variance = '+'
	} else if tvt.contravariant {
		variance = '-'
	} else {
		variance = '~'
	}
	return PyUnicode_FromFormat(ts, "%c%U", variance, tvt.name)
}

var typevartuple_members = []PyMemberDef{
	readonlyMember(objectMember[typevartupleobject]("__name__", func(tvt *typevartupleobject) *Value { return &tvt.name }, "")),
	readonlyMember(objectMember[typevartupleobject]("__bound__", func(tvt *typevartupleobject) *Value { return &tvt.bound }, "")),
	// Py_T_BOOL
	{Name: "__covariant__",
		Get: func(ts *ThreadState, obj Value) Value {
			return PyBool_FromLong(cast[typevartupleobject](obj.O).covariant)
		},
		Flags:    Py_READONLY,
		ReadOnly: true},
	// Py_T_BOOL
	{Name: "__contravariant__",
		Get: func(ts *ThreadState, obj Value) Value {
			return PyBool_FromLong(cast[typevartupleobject](obj.O).contravariant)
		},
		Flags:    Py_READONLY,
		ReadOnly: true},
	// Py_T_BOOL
	{Name: "__infer_variance__",
		Get: func(ts *ThreadState, obj Value) Value {
			return PyBool_FromLong(cast[typevartupleobject](obj.O).inferVariance)
		},
		Flags:    Py_READONLY,
		ReadOnly: true},
}

func typevartuple_alloc(ts *ThreadState, name, bound, default_value Value,
	covariant, contravariant, infer_variance bool, module Value) *typevartupleobject {
	tp := ts.interp.cachedObjects.typevartupleType
	o := PyType_GenericAlloc(ts, tp, 0)
	if o.IsNULL() {
		return nil
	}
	tvt := cast[typevartupleobject](o.O)
	tvt.name = name
	tvt.bound = bound
	tvt.covariant = covariant
	tvt.contravariant = contravariant
	tvt.inferVariance = infer_variance
	tvt.defaultValue = default_value
	tvt.evaluateDefault = NULL
	if !module.IsNULL() {
		if PyObject_SetAttrString(ts, o, "__module__", module) < 0 {
			return nil
		}
	}
	return tvt
}

/*[clinic input]
@classmethod
typevartuple.__new__

    name: object(subclass_of="&PyUnicode_Type")
    *
    bound: object = None
    covariant: bool = False
    contravariant: bool = False
    infer_variance: bool = False
    default as default_value: object(c_default="&_Py_NoDefaultStruct") = typing.NoDefault

Create a new TypeVarTuple with the given name.
[clinic start generated code]*/

func typevartuple_impl(ts *ThreadState, typ *TypeObject, name, bound Value,
	covariant, contravariant, infer_variance int, default_value Value) Value {
	if covariant != 0 && contravariant != 0 {
		PyErr_SetString(ts, PyExc_ValueError, "Bivariant types are not supported.")
		return NULL
	}
	if infer_variance != 0 && (covariant != 0 || contravariant != 0) {
		PyErr_SetString(ts, PyExc_ValueError, "Variance cannot be specified with infer_variance.")
		return NULL
	}
	module := caller(ts)
	if module.IsNULL() {
		return NULL
	}
	result := valueOf(typevartuple_alloc(ts, name, bound, default_value,
		covariant != 0, contravariant != 0, infer_variance != 0, module))
	return result
}

/*[clinic input]
typevartuple.__typing_subst__ as typevartuple_typing_subst

    arg: object
    /

[clinic start generated code]*/

func typevartuple_typing_subst_impl(ts *ThreadState, self *typevartupleobject, arg Value) Value {
	PyErr_SetString(ts, PyExc_TypeError, "Substitution of bare TypeVarTuple is not supported")
	return NULL
}

/*[clinic input]
typevartuple.__typing_prepare_subst__ as typevartuple_typing_prepare_subst

    alias: object
    args: object
    /

[clinic start generated code]*/

func typevartuple_typing_prepare_subst_impl(ts *ThreadState, self *typevartupleobject,
	alias, args Value) Value {
	args_array := []Value{valueOf(self), alias, args}
	result := call_typing_func_object(ts,
		"_typevartuple_prepare_subst", args_array)
	return result
}

/*[clinic input]
typevartuple.__reduce__ as typevartuple_reduce

[clinic start generated code]*/

func typevartuple_reduce_impl(ts *ThreadState, self *typevartupleobject) Value {
	return self.name
}

/*[clinic input]
typevartuple.has_default as typevartuple_has_default

[clinic start generated code]*/

func typevartuple_has_default_impl(ts *ThreadState, self *typevartupleobject) Value {
	if !self.evaluateDefault.IsNULL() ||
		(!Is(self.defaultValue, Py_NoDefault) && !self.defaultValue.IsNULL()) {
		return Py_True
	}
	return Py_False
}

func typevartuple_mro_entries(ts *ThreadState, self, args Value) Value {
	PyErr_SetString(ts, PyExc_TypeError,
		"Cannot subclass an instance of TypeVarTuple")
	return NULL
}

func typevartuple_default(ts *ThreadState, op Value, closure any) Value {
	self := cast[typevartupleobject](op.O)
	if !self.defaultValue.IsNULL() {
		return self.defaultValue
	}
	if self.evaluateDefault.IsNULL() {
		return Py_NoDefault
	}
	default_value := PyObject_CallNoArgs(ts, self.evaluateDefault)
	self.defaultValue = default_value
	return default_value
}

func typevartuple_evaluate_default(ts *ThreadState, op Value, closure any) Value {
	self := cast[typevartupleobject](op.O)
	if !self.evaluateDefault.IsNULL() {
		return self.evaluateDefault
	}
	if !self.defaultValue.IsNULL() {
		return constevaluator_alloc(ts, self.defaultValue)
	}
	return Py_None
}

var typevartuple_getset = []PyGetSetDef{
	{Name: "__default__", Get: typevartuple_default, Doc: "The default value for this TypeVarTuple."},
	{Name: "evaluate_default", Get: typevartuple_evaluate_default},
}

var typevartuple_methods = []PyMethodDef{
	// TYPEVARTUPLE_TYPING_SUBST_METHODDEF
	{MlName: "__typing_subst__", MlMeth: methO(typevartuple_typing_subst), MlFlags: METH_O,
		MlDoc: typevartuple_typing_subst__doc__},
	// TYPEVARTUPLE_TYPING_PREPARE_SUBST_METHODDEF
	{MlName: "__typing_prepare_subst__", MlMeth: methFastcall(typevartuple_typing_prepare_subst), MlFlags: METH_FASTCALL,
		MlDoc: typevartuple_typing_prepare_subst__doc__},
	// TYPEVARTUPLE_REDUCE_METHODDEF
	{MlName: "__reduce__", MlMeth: methNoargs(typevartuple_reduce), MlFlags: METH_NOARGS,
		MlDoc: typevartuple_reduce__doc__},
	// TYPEVARTUPLE_HAS_DEFAULT_METHODDEF
	{MlName: "has_default", MlMeth: methNoargs(typevartuple_has_default), MlFlags: METH_NOARGS,
		MlDoc: typevartuple_has_default__doc__},
	{MlName: "__mro_entries__", MlMeth: methO(typevartuple_mro_entries), MlFlags: METH_O},
}

const typevartuple_doc = "Type variable tuple. A specialized form of type variable that enables\n" +
	"variadic generics.\n" +
	"\n" +
	"The preferred way to construct a type variable tuple is via the\n" +
	"dedicated syntax for generic functions, classes, and type aliases,\n" +
	"where a single '*' indicates a type variable tuple::\n" +
	"\n" +
	"    def move_first_element_to_last[T, *Ts](tup: tuple[T, *Ts]) -> tuple[*Ts, T]:\n" +
	"        return (*tup[1:], tup[0])\n" +
	"\n" +
	"Type variables tuples can have default values:\n" +
	"\n" +
	"    type AliasWithDefault[*Ts = (str, int)] = tuple[*Ts]\n" +
	"\n" +
	"For compatibility with Python 3.11 and earlier, TypeVarTuple objects\n" +
	"can also be created as follows::\n" +
	"\n" +
	"    Ts = TypeVarTuple('Ts')  # Can be given any name\n" +
	"    DefaultTs = TypeVarTuple('Ts', default=(str, int))\n" +
	"\n" +
	"Just as a TypeVar (type variable) is a placeholder for a single type,\n" +
	"a TypeVarTuple is a placeholder for an *arbitrary* number of types. For\n" +
	"example, if we define a generic class using a TypeVarTuple::\n" +
	"\n" +
	"    class C[*Ts]: ...\n" +
	"\n" +
	"Then we can parameterize that class with an arbitrary number of type\n" +
	"arguments::\n" +
	"\n" +
	"    C[int]       # Fine\n" +
	"    C[int, str]  # Also fine\n" +
	"    C[()]        # Even this is fine\n" +
	"\n" +
	"For more details, see PEP 646.\n" +
	"\n" +
	"Note that only TypeVarTuples defined in the global scope can be\n" +
	"pickled.\n"

var typevartuple_spec typevarobject_type_spec

func init() {
	typevartuple_spec = typevarobject_type_spec{
		name:      "typing.TypeVarTuple",
		basicsize: 56, // sizeof(typevartupleobject)
		flags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_MANAGED_DICT |
			Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_MANAGED_WEAKREF,
		slots: func(t *TypeObject) {
			t.TpDoc = typevartuple_doc
			t.TpMembers = typevartuple_members
			t.TpMethods = typevartuple_methods
			t.TpGetset = typevartuple_getset
			t.TpNew = typevartuple
			t.TpIter = unpack_iter
			t.TpRepr = typevartuple_repr
		},
		layout: layoutOfWeak(unsafe.Offsetof(typevartupleobject{}.dict),
			func(o *typevartupleobject) **weakrefList { return &o.weakreflist }),
	}
}

// _Py_make_typevar makes the TypeVar of a type parameter (the intrinsics
// INTRINSIC_TYPEVAR, INTRINSIC_TYPEVAR_WITH_BOUND and
// INTRINSIC_TYPEVAR_WITH_CONSTRAINTS).
func _Py_make_typevar(ts *ThreadState, name, evaluate_bound, evaluate_constraints Value) Value {
	return valueOf(typevar_alloc(ts, name, NULL, evaluate_bound, NULL, evaluate_constraints,
		NULL, false, false, true, NULL))
}

// _Py_make_paramspec makes the ParamSpec of a type parameter (the
// intrinsic INTRINSIC_PARAMSPEC).
func _Py_make_paramspec(ts *ThreadState, v Value) Value {
	return valueOf(paramspec_alloc(ts, v, NULL, NULL, false, false, true, NULL))
}

// _Py_make_typevartuple makes the TypeVarTuple of a type parameter (the
// intrinsic INTRINSIC_TYPEVARTUPLE).
func _Py_make_typevartuple(ts *ThreadState, v Value) Value {
	return valueOf(typevartuple_alloc(ts, v, NULL, NULL, false, false, true, NULL))
}

func get_type_param_default(ts *ThreadState, typeparam Value) Value {
	// Does not modify refcount of existing objects.
	if Py_IS_TYPE(typeparam, ts.interp.cachedObjects.typevarType) {
		return typevar_default(ts, typeparam, nil)
	} else if Py_IS_TYPE(typeparam, ts.interp.cachedObjects.paramspecType) {
		return paramspec_default(ts, typeparam, nil)
	} else if Py_IS_TYPE(typeparam, ts.interp.cachedObjects.typevartupleType) {
		return typevartuple_default(ts, typeparam, nil)
	} else {
		PyErr_Format(ts, PyExc_TypeError, "Expected a type param, got %R", typeparam)
		return NULL
	}
}

func typealias_get_value(ts *ThreadState, ta *typealiasobject) Value {
	if !ta.value.IsNULL() {
		return ta.value
	}
	result := PyObject_CallNoArgs(ts, ta.computeValue)
	if result.IsNULL() {
		return NULL
	}
	ta.value = result
	return result
}

func typealias_repr(ts *ThreadState, self Value) Value {
	ta := cast[typealiasobject](self.O)
	return ta.qualname
}

var typealias_members = []PyMemberDef{
	readonlyMember(objectMember[typealiasobject]("__name__", func(ta *typealiasobject) *Value { return &ta.name }, "")),
	readonlyMember(objectMember[typealiasobject]("__qualname__", func(ta *typealiasobject) *Value { return &ta.qualname }, "")),
}

func typealias_value(ts *ThreadState, self Value, closure any) Value {
	ta := cast[typealiasobject](self.O)
	return typealias_get_value(ts, ta)
}

func typealias_evaluate_value(ts *ThreadState, self Value, closure any) Value {
	ta := cast[typealiasobject](self.O)
	if !ta.computeValue.IsNULL() {
		return ta.computeValue
	}
	return constevaluator_alloc(ts, ta.value)
}

func typealias_parameters(ts *ThreadState, self Value, closure any) Value {
	ta := cast[typealiasobject](self.O)
	if ta.typeParams.IsNULL() {
		return PyTuple_New(0).value()
	}
	return unpack_typevartuples(ts, ta.typeParams)
}

func typealias_type_params(ts *ThreadState, self Value, closure any) Value {
	ta := cast[typealiasobject](self.O)
	if ta.typeParams.IsNULL() {
		return PyTuple_New(0).value()
	}
	return ta.typeParams
}

func typealias_module(ts *ThreadState, self Value, closure any) Value {
	ta := cast[typealiasobject](self.O)
	if !ta.module.IsNULL() {
		return ta.module
	}
	if !ta.computeValue.IsNULL() {
		mod := PyFunction_GetModule(ts, ta.computeValue)
		if !mod.IsNULL() {
			// PyFunction_GetModule() returns a borrowed reference,
			// and it may return NULL (e.g., for functions defined
			// in an exec()'ed block).
			return mod
		}
	}
	return Py_None
}

// typealias_set_module is the setter of __module__ (typealias_set_module
// of typevarobject.c); deletion stores NULL.
func typealias_set_module(ts *ThreadState, self, value Value, closure any) int {
	ta := cast[typealiasobject](self.O)
	ta.module = value
	return 0
}

var typealias_getset = []PyGetSetDef{
	{Name: "__parameters__", Get: typealias_parameters},
	{Name: "__type_params__", Get: typealias_type_params},
	{Name: "__value__", Get: typealias_value},
	{Name: "evaluate_value", Get: typealias_evaluate_value},
	{Name: "__module__", Get: typealias_module, Set: typealias_set_module},
}

func typealias_check_type_params(ts *ThreadState, type_params Value, err *int) Value {
	// Can return type_params or NULL without exception set.
	// Does not change the reference count of type_params,
	// sets `*err` to 1 when error happens and sets an exception,
	// otherwise `*err` is set to 0.
	*err = 0
	if type_params.IsNULL() {
		return NULL
	}

	length := PyTuple_GET_SIZE(asTuple(type_params))
	if length == 0 { // 0-length tuples are the same as `NULL`.
		return NULL
	}

	default_seen := 0
	for index := 0; index < length; index++ {
		type_param := PyTuple_GET_ITEM(asTuple(type_params), index)
		dflt := get_type_param_default(ts, type_param)
		if dflt.IsNULL() {
			*err = 1
			return NULL
		}
		if Is(dflt, Py_NoDefault) {
			if default_seen != 0 {
				*err = 1
				PyErr_Format(ts, PyExc_TypeError,
					"non-default type parameter '%R' "+
						"follows default type parameter",
					type_param)
				return NULL
			}
		} else {
			default_seen = 1
		}
	}

	return type_params
}

func typealias_convert_type_params(type_params Value) Value {
	if type_params.IsNULL() ||
		Is(type_params, Py_None) ||
		(PyTuple_Check(type_params) && PyTuple_GET_SIZE(asTuple(type_params)) == 0) {
		return NULL
	} else {
		return type_params
	}
}

func typealias_alloc(ts *ThreadState, name, qualname, type_params, compute_value,
	value, module Value) *typealiasobject {
	o := PyType_GenericAlloc(ts, &_PyTypeAlias_Type, 0)
	if o.IsNULL() {
		return nil
	}
	ta := cast[typealiasobject](o.O)
	ta.name = name
	ta.qualname = qualname
	ta.typeParams = type_params
	ta.computeValue = compute_value
	ta.value = value
	ta.module = module
	return ta
}

/*[clinic input]
typealias.__reduce__ as typealias_reduce

[clinic start generated code]*/

func typealias_reduce_impl(ts *ThreadState, self *typealiasobject) Value {
	return self.name
}

func typealias_subscript(ts *ThreadState, op, args Value) Value {
	self := cast[typealiasobject](op.O)
	if self.typeParams.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"Only generic type aliases are subscriptable")
		return NULL
	}
	return Py_GenericAlias(ts, op, args)
}

var typealias_methods = []PyMethodDef{
	// TYPEALIAS_REDUCE_METHODDEF
	{MlName: "__reduce__", MlMeth: methNoargs(typealias_reduce), MlFlags: METH_NOARGS,
		MlDoc: typealias_reduce__doc__},
}

/*[clinic input]
@classmethod
typealias.__new__ as typealias_new

    name: object(subclass_of="&PyUnicode_Type")
    value: object
    *
    type_params: object(c_default="NULL") = ()
    qualname: object(c_default="NULL") = None

Create a TypeAliasType.
[clinic start generated code]*/

func typealias_new_impl(ts *ThreadState, typ *TypeObject, name, value,
	type_params, qualname Value) Value {
	if !type_params.IsNULL() && !PyTuple_Check(type_params) {
		PyErr_SetString(ts, PyExc_TypeError, "type_params must be a tuple")
		return NULL
	}

	err := 0
	checked_params := typealias_check_type_params(ts, type_params, &err)
	if err != 0 {
		return NULL
	}

	if qualname.IsNULL() || Is(qualname, Py_None) {
		// If qualname was not set directly, we use name instead.
		qualname = name
	} else {
		if !PyUnicode_Check(qualname) {
			PyErr_SetString(ts, PyExc_TypeError, "qualname must be a string")
			return NULL
		}
	}

	module := caller(ts)
	if module.IsNULL() {
		return NULL
	}
	ta := valueOf(typealias_alloc(ts, name, qualname, checked_params, NULL, value,
		module))
	return ta
}

const typealias_doc = "Type alias.\n" +
	"\n" +
	"Type aliases are created through the type statement::\n" +
	"\n" +
	"    type Alias = int\n" +
	"\n" +
	"In this example, Alias and int will be treated equivalently by static\n" +
	"type checkers.\n" +
	"\n" +
	"At runtime, Alias is an instance of TypeAliasType. The __name__\n" +
	"attribute holds the name of the type alias. The value of the type alias\n" +
	"is stored in the __value__ attribute. It is evaluated lazily, so the\n" +
	"value is computed only if the attribute is accessed. The __module__\n" +
	"attribute holds the name of the module in which the type alias was\n" +
	"defined; it can be assigned to.\n" +
	"\n" +
	"Type aliases can also be generic::\n" +
	"\n" +
	"    type ListOrSet[T] = list[T] | set[T]\n" +
	"\n" +
	"In this case, the type parameters of the alias are stored in the\n" +
	"__type_params__ attribute.\n" +
	"\n" +
	"See PEP 695 for more information.\n"

// _PyTypeAlias_Type is typing.TypeAliasType.
var _PyTypeAlias_Type TypeObject

func init() {
	_PyTypeAlias_Type = TypeObject{
		TpName:      "typing.TypeAliasType",
		TpBasicsize: 64, // sizeof(typealiasobject)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		TpDoc:       typealias_doc,
		TpMembers:   typealias_members,
		TpMethods:   typealias_methods,
		TpGetset:    typealias_getset,
		TpNew:       typealias_new,
		TpIter:      unpack_iter,
		TpRepr:      typealias_repr,
		// typealias_as_number
		PyNumberMethods: PyNumberMethods{
			NbOr: _Py_union_type_or,
		},
		// typealias_as_mapping
		PyMappingMethods: PyMappingMethods{
			MpSubscript: typealias_subscript,
		},
		layout: layoutOf[typealiasobject](0),
	}
	registerStaticType(&_PyTypeAlias_Type)
}

// _Py_make_typealias makes the TypeAliasType of a type statement from the
// tuple (name, type_params, compute_value) (the intrinsic
// INTRINSIC_TYPEALIAS).
func _Py_make_typealias(ts *ThreadState, args Value) Value {
	name := PyTuple_GET_ITEM(asTuple(args), 0)
	type_params := typealias_convert_type_params(PyTuple_GET_ITEM(asTuple(args), 1))
	compute_value := PyTuple_GET_ITEM(asTuple(args), 2)
	qualname := asFunction(compute_value).funcCode.coQualname.value()
	return valueOf(typealias_alloc(ts, name, qualname, type_params, compute_value, NULL, NULL))
}

const generic_doc = "Abstract base class for generic types.\n" +
	"\n" +
	"On Python 3.12 and newer, generic classes implicitly inherit from\n" +
	"Generic when they declare a parameter list after the class's name::\n" +
	"\n" +
	"    class Mapping[KT, VT]:\n" +
	"        def __getitem__(self, key: KT) -> VT:\n" +
	"            ...\n" +
	"        # Etc.\n" +
	"\n" +
	"On older versions of Python, however, generic classes have to\n" +
	"explicitly inherit from Generic.\n" +
	"\n" +
	"After a class has been declared to be generic, it can then be used as\n" +
	"follows::\n" +
	"\n" +
	"    def lookup_name[KT, VT](mapping: Mapping[KT, VT], key: KT, default: VT) -> VT:\n" +
	"        try:\n" +
	"            return mapping[key]\n" +
	"        except KeyError:\n" +
	"            return default\n"

const generic_class_getitem_doc = "Parameterizes a generic class.\n" +
	"\n" +
	"At least, parameterizing a generic class is the *main* thing this\n" +
	"method does.  For example, for some generic class `Foo`, this is\n" +
	"called when we do `Foo[int]` - there, with `cls=Foo` and\n" +
	"`params=int`.\n" +
	"\n" +
	"However, note that this method is also called when defining generic\n" +
	"classes in the first place with `class Foo[T]: ...`.\n"

// call_typing_args_kwargs calls the function name of the typing module
// with cls, the args and the keyword arguments kwargs.
func call_typing_args_kwargs(ts *ThreadState, name string, cls *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var typing, fn Value
	var new_args *TupleObject
	var nargs int
	var result Value
	typing = PyImport_ImportModule(ts, "typing")
	if typing.IsNULL() {
		goto error
	}
	fn = PyObject_GetAttrString(ts, typing, name)
	if fn.IsNULL() {
		goto error
	}
	nargs = PyTuple_GET_SIZE(args)
	new_args = PyTuple_New(nargs + 1)
	PyTuple_SET_ITEM(new_args, 0, typeValue(cls))
	for i := 0; i < nargs; i++ {
		arg := PyTuple_GET_ITEM(args, i)
		PyTuple_SET_ITEM(new_args, i+1, arg)
	}
	result = PyObject_Call(ts, fn, new_args, kwargs)
	return result
error:
	return NULL
}

func generic_init_subclass(ts *ThreadState, cls Value, args *TupleObject, kwargs *DictObject) Value {
	return call_typing_args_kwargs(ts, "_generic_init_subclass",
		asType(cls), args, kwargs)
}

func generic_class_getitem(ts *ThreadState, cls Value, args *TupleObject, kwargs *DictObject) Value {
	return call_typing_args_kwargs(ts, "_generic_class_getitem",
		asType(cls), args, kwargs)
}

// _Py_subscript_generic returns Generic[*params], the base that a class
// with type parameters gets (the intrinsic INTRINSIC_SUBSCRIPT_GENERIC).
func _Py_subscript_generic(ts *ThreadState, params Value) Value {
	params = unpack_typevartuples(ts, params)
	// orochi: C does not check the result of unpack_typevartuples, which
	// is NULL when typing.Unpack fails, and would pass the NULL on to
	// _GenericAlias.
	if params.IsNULL() {
		return NULL
	}

	interp := ts.interp
	if interp.cachedObjects.genericType == nil {
		PyErr_SetString(ts, PyExc_SystemError, "Cannot find Generic type")
		return NULL
	}
	args := []Value{typeValue(interp.cachedObjects.genericType), params}
	result := call_typing_func_object(ts, "_GenericAlias", args)
	return result
}

var generic_methods = []PyMethodDef{
	{MlName: "__class_getitem__", MlMeth: methVarargsKw(generic_class_getitem),
		MlFlags: METH_VARARGS | METH_KEYWORDS | METH_CLASS,
		MlDoc:   generic_class_getitem_doc},
	{MlName: "__init_subclass__", MlMeth: methVarargsKw(generic_init_subclass),
		MlFlags: METH_VARARGS | METH_KEYWORDS | METH_CLASS,
		MlDoc:   "Function to initialize subclasses."},
}

var generic_spec typevarobject_type_spec

func init() {
	generic_spec = typevarobject_type_spec{
		name:      "typing.Generic",
		basicsize: 16, // sizeof(PyObject)
		flags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
		slots: func(t *TypeObject) {
			t.TpDoc = generic_doc
			t.TpMethods = generic_methods
		},
		// orochi: no layout: Generic's instances are object's, whose
		// layout PyType_Ready gives the type.
	}
}

// typevarobject_type_spec is the PyType_Spec of a type that
// _Py_initialize_generic makes. orochi: slots sets the slots of the spec
// (C's PyType_Slot array, without Py_tp_dealloc, Py_tp_alloc, Py_tp_free,
// Py_tp_traverse and Py_tp_clear) on the new type, and layout says how
// Go lays out its instances (nil: as its base's); no spec has an itemsize.
type typevarobject_type_spec struct {
	name      string
	basicsize int
	flags     uint64
	slots     func(t *TypeObject)
	layout    *layout
}

// typevarobject_type_from_spec returns the heap type of spec, as
// PyType_FromSpec(spec) does. orochi: it translates the steps of
// PyType_FromMetaclass (Objects/typeobject.c) that the specs of this file
// take: no metaclass, module or bases are given, no slot gives the bases
// (so the only base is object), and no member sets a special offset
// (__weaklistoffset__, __dictoffset__, __vectorcalloffset__).
// check_basicsize_includes_size_and_offsets is left out: the layout, not
// the basicsize, says how Go lays out the instances.
func typevarobject_type_from_spec(ts *ThreadState, spec *typevarobject_type_spec) *TypeObject {
	// Prepare the type name and qualname
	s := spec.name
	if i := strings.LastIndexByte(spec.name, '.'); i >= 0 {
		s = spec.name[i+1:]
	}
	ht_name := asStr(PyUnicode_FromString(s))

	// Get a tuple of bases.
	// orochi: get_bases_tuple(NULL, spec): (object,).
	bases := asTuple(PyTuple_Pack(typeValue(&PyBaseObject_Type)))

	// If this is an immutable type, check if all bases are also immutable,
	// and (for now) fire a deprecation warning if not.
	// orochi: object, the only base, is immutable.

	// Calculate the metaclass
	// orochi: type, which is a subclass of type with type's tp_new.
	metaclass := _PyType_CalculateMetaclass(ts, &PyType_Type, bases)
	if metaclass == nil {
		return nil
	}

	// Calculate best base, and check that all bases are type objects
	base := find_best_base(ts, bases)
	if base == nil {
		return nil
	}

	// Calculate sizes
	basicsize := spec.basicsize
	if basicsize == 0 {
		// Inherit
		basicsize = base.TpBasicsize
	}
	itemsize := 0

	// Allocate the new type
	//
	// orochi: with no room for the members, which the type holds in
	// TpMembers.
	resValue := PyType_GenericAlloc(ts, metaclass, 0)
	if resValue.IsNULL() {
		return nil
	}
	typ := asType(resValue)

	// The flags must be initialized early, before the GC traverses us
	typ.TpFlags = spec.flags | Py_TPFLAGS_HEAPTYPE
	typ.HtModule = NULL

	// Set slots we have prepared
	typ.TpBase = base
	typ.TpBases = bases
	typ.HtQualname = ht_name
	typ.HtName = ht_name
	typ.TpName = spec.name

	// Copy the sizes
	typ.TpBasicsize = basicsize
	typ.TpItemsize = itemsize

	// Copy all the ordinary slots
	//
	// orochi: the members are not copied: the PyMemberDefs of orochi's
	// types are never written to.
	spec.slots(typ)
	typ.layout = spec.layout

	// Set up offsets
	typ.TpWeaklistoffset = 0
	typ.TpDictoffset = 0

	// Ready the type (which includes inheritance).
	//
	// After this call we should generally only touch up what's
	// accessible to Python code, like __dict__.
	if PyType_Ready(ts, typ) < 0 {
		return nil
	}

	dict := lookup_tp_dict(ts, typ)
	if typ.TpDoc != "" {
		__doc__ := PyUnicode_FromString(_PyType_DocWithoutSignature(typ.TpName, typ.TpDoc))
		if PyDict_SetItem(ts, dict.value(), _Py_ID.__doc__.value(), __doc__) < 0 {
			return nil
		}
	}

	// Set type.__module__
	r := PyDict_Contains(ts, dict.value(), _Py_ID.__module__.value())
	if r < 0 {
		return nil
	}
	if r == 0 {
		if i := strings.LastIndexByte(spec.name, '.'); i >= 0 {
			modname := PyUnicode_FromString(spec.name[:i])
			if PyDict_SetItem(ts, dict.value(), _Py_ID.__module__.value(), modname) != 0 {
				return nil
			}
		} else {
			if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
				"builtin type %.200s has no __module__ attribute", spec.name) != 0 {
				return nil
			}
		}
	}

	return typ
}

// _Py_initialize_generic makes the types of interp's cachedObjects.
func _Py_initialize_generic(ts *ThreadState, interp *Interpreter) int {
	MAKE_TYPE := func(spec *typevarobject_type_spec, type_ **TypeObject) int {
		t := typevarobject_type_from_spec(ts, spec)
		if t == nil {
			return -1
		}
		*type_ = t
		return 0
	}

	if MAKE_TYPE(&generic_spec, &interp.cachedObjects.genericType) < 0 {
		return -1
	}
	if MAKE_TYPE(&typevar_spec, &interp.cachedObjects.typevarType) < 0 {
		return -1
	}
	if MAKE_TYPE(&typevartuple_spec, &interp.cachedObjects.typevartupleType) < 0 {
		return -1
	}
	if MAKE_TYPE(&paramspec_spec, &interp.cachedObjects.paramspecType) < 0 {
		return -1
	}
	if MAKE_TYPE(&paramspecargs_spec, &interp.cachedObjects.paramspecargsType) < 0 {
		return -1
	}
	if MAKE_TYPE(&paramspeckwargs_spec, &interp.cachedObjects.paramspeckwargsType) < 0 {
		return -1
	}
	if MAKE_TYPE(&constevaluator_spec, &interp.cachedObjects.constevaluatorType) < 0 {
		return -1
	}
	return 0
}

// _Py_clear_generic_types forgets the types of interp's cachedObjects.
func _Py_clear_generic_types(interp *Interpreter) {
	interp.cachedObjects.genericType = nil
	interp.cachedObjects.typevarType = nil
	interp.cachedObjects.typevartupleType = nil
	interp.cachedObjects.paramspecType = nil
	interp.cachedObjects.paramspecargsType = nil
	interp.cachedObjects.paramspeckwargsType = nil
	interp.cachedObjects.constevaluatorType = nil
}

// _Py_set_typeparam_default sets the function that evaluates the default
// of the type parameter typeparam (the intrinsic
// INTRINSIC_SET_TYPEPARAM_DEFAULT).
func _Py_set_typeparam_default(ts *ThreadState, typeparam, evaluate_default Value) Value {
	if Py_IS_TYPE(typeparam, ts.interp.cachedObjects.typevarType) {
		cast[typevarobject](typeparam.O).evaluateDefault = evaluate_default
		return typeparam
	} else if Py_IS_TYPE(typeparam, ts.interp.cachedObjects.paramspecType) {
		cast[paramspecobject](typeparam.O).evaluateDefault = evaluate_default
		return typeparam
	} else if Py_IS_TYPE(typeparam, ts.interp.cachedObjects.typevartupleType) {
		cast[typevartupleobject](typeparam.O).evaluateDefault = evaluate_default
		return typeparam
	} else {
		PyErr_Format(ts, PyExc_TypeError, "Expected a type param, got %R", typeparam)
		return NULL
	}
}
