// Translates Objects/unionobject.c of CPython 3.15.3: typing.Union, the
// union of types that int | str and Union[int, str] make
// (_Py_union_type_or, _Py_union_from_tuple), and _Py_union_args, which
// isinstance() and issubclass() use.
//
// orochi: deallocation, GC traversal and critical sections disappear;
// weakreflist is a list of weak references of weakrefobject.go.
// Where CPython calls into the typing module (type_check), the import of
// typing fails until imports work, and the call raises what the import
// raises.

package vm

import "math"

// unionobject is a union of types.
type unionobject struct {
	Object
	args           Value // all args (tuple)
	hashableArgs   Value // frozenset or NULL
	unhashableArgs Value // tuple or NULL
	parameters     Value
	weakreflist    *weakrefList
}

// _PyUnion_Type is typing.Union (types.UnionType).
var _PyUnion_Type TypeObject

// _PyUnion_Check reports whether op is a union (of pycore_unionobject.h).
func _PyUnion_Check(op Value) bool { return Py_IS_TYPE(op, &_PyUnion_Type) }

// union_hash is hash(union): the hash of the frozenset of its args.
func union_hash(ts *ThreadState, self Value) Py_hash_t {
	alias := cast[unionobject](self.O)
	// If there are any unhashable args, treat this union as unhashable.
	// Otherwise, two unions might compare equal but have different hashes.
	if !alias.unhashableArgs.IsNULL() {
		// Attempt to get an error from one of the values.
		n := PyTuple_GET_SIZE(asTuple(alias.unhashableArgs))
		for i := 0; i < n; i++ {
			arg := PyTuple_GET_ITEM(asTuple(alias.unhashableArgs), i)
			hash := PyObject_Hash(ts, arg)
			if hash == -1 {
				return -1
			}
		}
		// The unhashable values somehow became hashable again. Still raise
		// an error.
		PyErr_Format(ts, PyExc_TypeError, "union contains %zd unhashable elements", n)
		return -1
	}
	return PyObject_Hash(ts, alias.hashableArgs)
}

// unions_equal reports whether a and b have the same args, in any order:
// 1 or 0, or -1 with an exception set.
func unions_equal(ts *ThreadState, a, b *unionobject) int {
	result := PyObject_RichCompareBool(ts, a.hashableArgs, b.hashableArgs, Py_EQ)
	if result == -1 {
		return -1
	}
	if result == 0 {
		return 0
	}
	if !a.unhashableArgs.IsNULL() && !b.unhashableArgs.IsNULL() {
		n := PyTuple_GET_SIZE(asTuple(a.unhashableArgs))
		if n != PyTuple_GET_SIZE(asTuple(b.unhashableArgs)) {
			return 0
		}
		for i := 0; i < n; i++ {
			argA := PyTuple_GET_ITEM(asTuple(a.unhashableArgs), i)
			result := PySequence_Contains(ts, b.unhashableArgs, argA)
			if result == -1 {
				return -1
			}
			if result == 0 {
				return 0
			}
		}
		for i := 0; i < n; i++ {
			argB := PyTuple_GET_ITEM(asTuple(b.unhashableArgs), i)
			result := PySequence_Contains(ts, a.unhashableArgs, argB)
			if result == -1 {
				return -1
			}
			if result == 0 {
				return 0
			}
		}
	} else if !a.unhashableArgs.IsNULL() || !b.unhashableArgs.IsNULL() {
		return 0
	}
	return 1
}

// union_richcompare compares unions for (in)equality.
func union_richcompare(ts *ThreadState, a, b Value, op int) Value {
	if !_PyUnion_Check(b) || (op != Py_EQ && op != Py_NE) {
		return Py_NotImplemented
	}

	equal := unions_equal(ts, cast[unionobject](a.O), cast[unionobject](b.O))
	if equal == -1 {
		return NULL
	}
	if op == Py_EQ {
		return PyBool_FromLong(equal != 0)
	}
	return PyBool_FromLong(equal == 0)
}

// unionbuilder collects the args of a union, each once.
type unionbuilder struct {
	args           Value // list
	hashableArgs   Value // set
	unhashableArgs Value // list or NULL
	isChecked      bool  // whether to call type_check()
}

// unionbuilder_init makes ub empty.
func unionbuilder_init(ts *ThreadState, ub *unionbuilder, isChecked bool) bool {
	ub.args = PyList_New(0).value()
	ub.hashableArgs = PySet_New(ts, NULL)
	if ub.hashableArgs.IsNULL() {
		return false
	}
	ub.unhashableArgs = NULL
	ub.isChecked = isChecked
	return true
}

// orochi: unionbuilder_finalize only releases the references of the
// builder, so it disappears.

// unionbuilder_add_single_unchecked adds arg unless the builder has it:
// a hashable arg is looked up in a set, an unhashable one in a list.
func unionbuilder_add_single_unchecked(ts *ThreadState, ub *unionbuilder, arg Value) bool {
	hash := PyObject_Hash(ts, arg)
	if hash == -1 {
		PyErr_Clear(ts)
		if ub.unhashableArgs.IsNULL() {
			ub.unhashableArgs = PyList_New(0).value()
		} else {
			contains := PySequence_Contains(ts, ub.unhashableArgs, arg)
			if contains < 0 {
				return false
			}
			if contains == 1 {
				return true
			}
		}
		if PyList_Append(ts, ub.unhashableArgs, arg) < 0 {
			return false
		}
	} else {
		contains := PySet_Contains(ts, ub.hashableArgs, arg)
		if contains < 0 {
			return false
		}
		if contains == 1 {
			return true
		}
		if PySet_Add(ts, ub.hashableArgs, arg) < 0 {
			return false
		}
	}
	return PyList_Append(ts, ub.args, arg) == 0
}

// unionbuilder_add_single adds arg: None as NoneType, the args of a union,
// and, when the builder checks, what type_check makes of arg.
func unionbuilder_add_single(ts *ThreadState, ub *unionbuilder, arg Value) bool {
	if Is(arg, Py_None) {
		arg = typeValue(&_PyNone_Type) // immortal, so no refcounting needed
	} else if _PyUnion_Check(arg) {
		args := cast[unionobject](arg.O).args
		return unionbuilder_add_tuple(ts, ub, args)
	}
	if ub.isChecked {
		typ := type_check(ts, arg, "Union[arg, ...]: each arg must be a type.")
		if typ.IsNULL() {
			return false
		}
		result := unionbuilder_add_single_unchecked(ts, ub, typ)
		return result
	}
	return unionbuilder_add_single_unchecked(ts, ub, arg)
}

// unionbuilder_add_tuple adds the items of the tuple tuple.
func unionbuilder_add_tuple(ts *ThreadState, ub *unionbuilder, tuple Value) bool {
	n := PyTuple_GET_SIZE(asTuple(tuple))
	for i := 0; i < n; i++ {
		if !unionbuilder_add_single(ts, ub, PyTuple_GET_ITEM(asTuple(tuple), i)) {
			return false
		}
	}
	return true
}

// is_unionable reports whether obj can be an operand of the | of types:
// None, a type, a sentinel, a GenericAlias, a union or a TypeAliasType.
func is_unionable(obj Value) int {
	if Is(obj, Py_None) ||
		PyType_Check(obj) ||
		PySentinel_Check(obj) ||
		_PyGenericAlias_Check(obj) ||
		_PyUnion_Check(obj) ||
		Py_IS_TYPE(obj, &_PyTypeAlias_Type) {
		return 1
	}
	return 0
}

// _Py_union_type_or is the nb_or of type and GenericAlias: self | other,
// a union, or NotImplemented when one of them is not unionable.
func _Py_union_type_or(ts *ThreadState, self, other Value) Value {
	if is_unionable(self) == 0 || is_unionable(other) == 0 {
		return Py_NotImplemented
	}

	var ub unionbuilder
	// unchecked because we already checked is_unionable()
	if !unionbuilder_init(ts, &ub, false) {
		return NULL
	}
	if !unionbuilder_add_single(ts, &ub, self) ||
		!unionbuilder_add_single(ts, &ub, other) {
		return NULL
	}

	newUnion := make_union(ts, &ub)
	return newUnion
}

// union_repr is repr(union): the args joined by " | ".
func union_repr(ts *ThreadState, self Value) Value {
	alias := cast[unionobject](self.O)
	length := PyTuple_GET_SIZE(asTuple(alias.args))
	if _Py_CheckVisits(ts, length) {
		return NULL
	}

	// Shortest type name "int" (3 chars) + " | " (3 chars) separator
	estimate := length
	if length <= math.MaxInt/6 {
		estimate = length * 6
	}
	writer := PyUnicodeWriter_Create(ts, estimate)
	if writer == nil {
		return NULL
	}

	for i := 0; i < length; i++ {
		if i > 0 && PyUnicodeWriter_WriteASCII(ts, writer, " | ") < 0 {
			goto error
		}
		p := PyTuple_GET_ITEM(asTuple(alias.args), i)
		if _Py_typing_type_repr(ts, writer, p) < 0 {
			goto error
		}
	}

	// orochi: an #if 0 block that also writes args, hashable_args and
	// unhashable_args is left out.

	return PyUnicodeWriter_Finish(ts, writer)

error:
	PyUnicodeWriter_Discard(writer)
	return NULL
}

// union_init_parameters populates __parameters__ if needed.
func union_init_parameters(ts *ThreadState, alias *unionobject) int {
	result := 0
	if alias.parameters.IsNULL() {
		alias.parameters = _Py_make_parameters(ts, alias.args)
		if alias.parameters.IsNULL() {
			result = -1
		}
	}
	return result
}

// union_getitem is union[item]: the union of the args with their type
// variables substituted.
func union_getitem(ts *ThreadState, self, item Value) Value {
	alias := cast[unionobject](self.O)
	if union_init_parameters(ts, alias) < 0 {
		return NULL
	}

	newargs := _Py_subs_parameters(ts, self, alias.args, alias.parameters, item)
	if newargs.IsNULL() {
		return NULL
	}

	res := _Py_union_from_tuple(ts, newargs)
	return res
}

// union_parameters is union.__parameters__.
func union_parameters(ts *ThreadState, self Value, unused any) Value {
	alias := cast[unionobject](self.O)
	if union_init_parameters(ts, alias) < 0 {
		return NULL
	}
	return alias.parameters
}

// union_name is union.__name__ and union.__qualname__.
func union_name(ts *ThreadState, self Value, ignored any) Value {
	return PyUnicode_FromString("Union")
}

// union_origin is union.__origin__: typing.Union.
func union_origin(ts *ThreadState, self Value, ignored any) Value {
	return typeValue(&_PyUnion_Type)
}

// union_nb_or is union | other and other | union.
func union_nb_or(ts *ThreadState, a, b Value) Value {
	var ub unionbuilder
	if !unionbuilder_init(ts, &ub, true) {
		return NULL
	}
	if !unionbuilder_add_single(ts, &ub, a) ||
		!unionbuilder_add_single(ts, &ub, b) {
		return NULL
	}
	return make_union(ts, &ub)
}

var cls_attrs = []string{
	"__module__", // Required for compatibility with typing module
}

// union_getattro is getattr(union, name): the attributes of cls_attrs are
// typing.Union's.
func union_getattro(ts *ThreadState, self Value, name *StrObject) Value {
	alias := self
	if PyUnicode_Check(name.value()) {
		for _, p := range cls_attrs {
			if _PyUnicode_EqualToASCIIString(name, p) {
				return PyObject_GetAttr(ts, typeValue(Py_TYPE(alias)), name.value())
			}
		}
	}
	return PyObject_GenericGetAttr(ts, self, name)
}

// _Py_union_args returns the args of the union self (a tuple).
func _Py_union_args(self Value) Value {
	return cast[unionobject](self.O).args
}

// call_typing_func_object calls the function name of the typing module
// with args.
func call_typing_func_object(ts *ThreadState, name string, args []Value) Value {
	typing := PyImport_ImportModule(ts, "typing")
	if typing.IsNULL() {
		return NULL
	}
	fn := PyObject_GetAttrString(ts, typing, name)
	if fn.IsNULL() {
		return NULL
	}
	result := PyObject_Vectorcall(ts, fn, args, nil)
	return result
}

// type_check returns what an arg of Union[...] stands for: NoneType for
// None, arg itself when it is unionable, else typing._type_check(arg,
// msg).
func type_check(ts *ThreadState, arg Value, msg string) Value {
	if Is(arg, Py_None) {
		// NoneType is immortal, so don't need an INCREF
		return typeValue(Py_TYPE(arg))
	}
	// Fast path to avoid calling into typing.py
	if is_unionable(arg) != 0 {
		return arg
	}
	messageStr := PyUnicode_FromString(msg)
	args := []Value{arg, messageStr}
	result := call_typing_func_object(ts, "_type_check", args)
	return result
}

// _Py_union_from_tuple returns Union[args]: the union of the items of the
// exact tuple args, or of args itself.
func _Py_union_from_tuple(ts *ThreadState, args Value) Value {
	var ub unionbuilder
	if !unionbuilder_init(ts, &ub, true) {
		return NULL
	}
	if PyTuple_CheckExact(args) {
		if !unionbuilder_add_tuple(ts, &ub, args) {
			return NULL
		}
	} else {
		if !unionbuilder_add_single(ts, &ub, args) {
			return NULL
		}
	}
	return make_union(ts, &ub)
}

// union_class_getitem is Union[args].
func union_class_getitem(ts *ThreadState, cls, args Value) Value {
	return _Py_union_from_tuple(ts, args)
}

// union_mro_entries is union.__mro_entries__(bases), which raises.
func union_mro_entries(ts *ThreadState, self, args Value) Value {
	return PyErr_Format(ts, PyExc_TypeError,
		"Cannot subclass %R", self)
}

var union_slots = TypeSlots{
	PyMappingMethods: PyMappingMethods{
		MpSubscript: union_getitem,
	},
	PyNumberMethods: PyNumberMethods{
		NbOr: union_nb_or, // Add __or__ function
	},
}

func init() {
	_PyUnion_Type = TypeObject{
		TpName: "typing.Union",
		TpDoc: "Represent a union type\n" +
			"\n" +
			"E.g. for int | str",
		TpBasicsize: 56, // sizeof(unionobject)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpHash:      union_hash,
		TpGetattro:  union_getattro,
		TpMembers: []PyMemberDef{
			readonlyMember(objectMember[unionobject]("__args__", func(u *unionobject) *Value { return &u.args }, "")),
		},
		TpMethods: []PyMethodDef{
			{MlName: "__mro_entries__", MlMeth: methO(union_mro_entries), MlFlags: METH_O},
			{MlName: "__class_getitem__", MlMeth: methO(union_class_getitem), MlFlags: METH_O | METH_CLASS,
				MlDoc: "Create a union containing the given types"},
		},
		TpRichcompare: union_richcompare,
		TypeSlots:     &union_slots,
		TpRepr:        union_repr,
		TpGetset: []PyGetSetDef{
			{Name: "__name__", Get: union_name, Doc: "Name of the type"},
			{Name: "__qualname__", Get: union_name, Doc: "Qualified name of the type"},
			{Name: "__origin__", Get: union_origin, Doc: "Always returns the type"},
			{Name: "__parameters__", Get: union_parameters, Doc: "Type variables in the types.UnionType."},
		},
		TpWeaklistoffset: 48, // offsetof(unionobject, weakreflist)
		layout:           layoutOfWeak(0, func(o *unionobject) **weakrefList { return &o.weakreflist }),
	}
	registerStaticType(&_PyUnion_Type)
}

// make_union returns the union of the args of ub: an error when there are
// none, the arg itself when there is one.
func make_union(ts *ThreadState, ub *unionbuilder) Value {
	n := PyList_GET_SIZE(asList(ub.args))
	if n == 0 {
		PyErr_SetString(ts, PyExc_TypeError, "Cannot take a Union of no types.")
		return NULL
	}
	if n == 1 {
		result := asList(ub.args).ObItem[0]
		return result
	}

	var args, hashableArgs, unhashableArgs Value
	args = PyList_AsTuple(ts, ub.args)
	if args.IsNULL() {
		return NULL
	}
	hashableArgs = PyFrozenSet_New(ts, ub.hashableArgs)
	if hashableArgs.IsNULL() {
		return NULL
	}
	if !ub.unhashableArgs.IsNULL() {
		unhashableArgs = PyList_AsTuple(ts, ub.unhashableArgs)
		if unhashableArgs.IsNULL() {
			return NULL
		}
	}

	result := &unionobject{Object: Object{ObType: &_PyUnion_Type}}

	result.parameters = NULL
	result.args = args
	result.hashableArgs = hashableArgs
	result.unhashableArgs = unhashableArgs
	result.weakreflist = nil
	return valueOf(result)
}
