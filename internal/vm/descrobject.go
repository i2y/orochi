// Translates Objects/descrobject.c of CPython 3.15.3, with its Argument
// Clinic code (Objects/clinic/descrobject.c.h), the descriptor structs of
// Include/descrobject.h, Include/cpython/descrobject.h and
// Include/internal/pycore_descrobject.h, and the part of PyMember_GetOne
// and PyMember_SetOne (Python/structmember.c) that does not depend on the
// type of the member: the descriptors of methods, class methods, members,
// getsets and slot wrappers, method-wrapper, mappingproxy and property.
//
// orochi: the dealloc, traverse and clear functions have no counterpart
// (Go's collector frees the objects), nor do tp_alloc and tp_free (the
// types allocate with PyType_GenericAlloc, by their layout) and
// tp_vectorcall_offset (TpCall is a vectorcall; see methoddescr_tp_call).
// descr_get_trampoline_call and descr_set_trampoline_call, which exist for
// Emscripten, are plain calls. PY_VECTORCALL_ARGUMENTS_OFFSET and the call
// statistics (EVAL_CALL_STAT_INC_IF_FUNCTION) have no counterpart either.

package vm

import "unsafe"

// PyGetSetDef describes a computed attribute of a type's instances.
type PyGetSetDef struct {
	Name    string
	Get     func(ts *ThreadState, obj Value, closure any) Value
	Set     func(ts *ThreadState, obj, value Value, closure any) int
	Doc     string
	Closure any
}

// PyMemberDef describes an attribute of the instances of a type that a Go
// struct field (or a __slots__ entry) holds. These can be read by
// PyMember_GetOne() and set by PyMember_SetOne() (except if their READONLY
// flag is set).
//
// orochi: Get and Set take the place of CPython's type code and offset:
// they convert as PyMember_GetOne and PyMember_SetOne do for the type of
// the member, and raise their errors (Get: the AttributeError of an unset
// Py_T_OBJECT_EX member; Set: "can't delete numeric/char attribute" for a
// member of a type other than Py_T_OBJECT_EX and _Py_T_OBJECT, and the
// errors of converting the value). ReadOnly is Py_READONLY, which Flags may
// also hold. A member that is not read-only has a Set: without one, the
// member has a type that PyMember_SetOne does not know (a SystemError).
type PyMemberDef struct {
	Name     string
	Get      func(ts *ThreadState, obj Value) Value // NULL with AttributeError when unset
	Set      func(ts *ThreadState, obj, value Value) int
	Flags    int
	Doc      string
	ReadOnly bool
	EmptyDoc bool // C's doc is "", not NULL: __doc__ is '', not None

	// The type and the offset, in the test modules (structmember_testcapi.go).
	memberDefTestcapi

	// ObjectSlot marks a member whose storage is one object slot of the
	// instance (CPython's Py_T_OBJECT_EX or _Py_T_OBJECT). SlotIndex is its
	// index in instExt.slots when the member is a Python __slots__ entry,
	// or -1 otherwise.
	ObjectSlot bool
	SlotIndex  int
}

// memberDoc returns m with the docstring doc.
func memberDoc(m PyMemberDef, doc string) PyMemberDef {
	m.Doc = doc
	return m
}

// Flags of PyMemberDef.
const (
	Py_READONLY        = 1
	Py_AUDIT_READ      = 2 // Added in 3.10, harmless no-op before that
	Py_RELATIVE_OFFSET = 8
)

/* Various kinds of descriptor objects */

// PyDescrObject is the part common to the descriptors (PyDescr_COMMON).
type PyDescrObject struct {
	Object
	dType     *TypeObject
	dName     *StrObject
	dQualname *StrObject
}

// PyMethodDescrObject describes a method written in Go.
type PyMethodDescrObject struct {
	PyDescrObject
	dMethod    *PyMethodDef
	vectorcall vectorcallfunc
}

// PyMemberDescrObject describes a member.
type PyMemberDescrObject struct {
	PyDescrObject
	dMember *PyMemberDef
}

// PyGetSetDescrObject describes a getset.
type PyGetSetDescrObject struct {
	PyDescrObject
	dGetset *PyGetSetDef
}

// PyWrapperDescrObject is a slot wrapper: the method (int.__add__, ...)
// that calls a slot of a type.
type PyWrapperDescrObject struct {
	PyDescrObject
	dBase    *wrapperbase
	dWrapped unsafe.Pointer // This can be any function pointer
}

// The descriptor types.
var (
	PyMethodDescr_Type      TypeObject
	PyClassMethodDescr_Type TypeObject
	PyMemberDescr_Type      TypeObject
	PyGetSetDescr_Type      TypeObject
	PyWrapperDescr_Type     TypeObject
	PyDictProxy_Type        TypeObject
	PyProperty_Type         TypeObject
	_PyMethodWrapper_Type   TypeObject
)

// asDescr returns the descriptor v refers to (C's cast to PyDescrObject*).
func asDescr(v Value) *PyDescrObject { return cast[PyDescrObject](v.O) }

// descr_name returns the name of descr, or NULL when it is not a str.
func descr_name(descr *PyDescrObject) Value {
	if descr.dName != nil && PyUnicode_Check(descr.dName.value()) {
		return descr.dName.value()
	}
	return NULL
}

// descr_repr formats the repr of descr: "<kind 'name'>" when its type is
// object, "<kind 'name' of 'type' objects>" otherwise.
func descr_repr(ts *ThreadState, descr *PyDescrObject, kind string) Value {
	var name Value
	if descr.dName != nil && PyUnicode_Check(descr.dName.value()) {
		name = descr.dName.value()
	}
	if descr.dType == &PyBaseObject_Type {
		return PyUnicode_FromFormat(ts, "<%s '%V'>", kind, name, "?")
	}
	return PyUnicode_FromFormat(ts, "<%s '%V' of '%s' objects>", kind, name, "?", descr.dType.TpName)
}

// methoddescr_repr is repr(method_descriptor). orochi: the static
// functions of descrobject.c whose names classobject.c also has take the
// prefix methoddescr_ (method_repr, method_get_doc).
func methoddescr_repr(ts *ThreadState, descr Value) Value {
	return descr_repr(ts, asDescr(descr), "method")
}

func member_repr(ts *ThreadState, descr Value) Value {
	return descr_repr(ts, asDescr(descr), "member")
}

func getset_repr(ts *ThreadState, descr Value) Value {
	return descr_repr(ts, asDescr(descr), "attribute")
}

func wrapperdescr_repr(ts *ThreadState, descr Value) Value {
	return descr_repr(ts, asDescr(descr), "slot wrapper")
}

// descr_check raises the TypeError of a descriptor used on an object that
// is not an instance of its type.
func descr_check(ts *ThreadState, descr *PyDescrObject, obj Value) int {
	if !PyObject_TypeCheck(obj, descr.dType) {
		PyErr_Format(ts, PyExc_TypeError,
			"descriptor '%V' for '%.100s' objects "+
				"doesn't apply to a '%.100s' object",
			descr_name(descr), "?",
			descr.dType.TpName,
			Py_TYPE(obj).TpName)
		return -1
	}
	return 0
}

// classmethod_get is __get__ of a class method descriptor: the method
// bound to the class.
func classmethod_get(ts *ThreadState, self, obj, typ Value) Value {
	descr := cast[PyMethodDescrObject](self.O)
	/* Ensure a valid type.  Class methods ignore obj. */
	if typ.IsNULL() {
		if !obj.IsNULL() {
			typ = typeValue(Py_TYPE(obj))
		} else {
			/* Wot - no type?! */
			return PyErr_Format(ts, PyExc_TypeError,
				"descriptor '%V' for type '%.100s' "+
					"needs either an object or a type",
				descr_name(&descr.PyDescrObject), "?",
				descr.dType.TpName)
		}
	}
	if !PyType_Check(typ) {
		return PyErr_Format(ts, PyExc_TypeError,
			"descriptor '%V' for type '%.100s' "+
				"needs a type, not a '%.100s' as arg 2",
			descr_name(&descr.PyDescrObject), "?",
			descr.dType.TpName,
			Py_TYPE(typ).TpName)
	}
	if !PyType_IsSubtype(asType(typ), descr.dType) {
		return PyErr_Format(ts, PyExc_TypeError,
			"descriptor '%V' requires a subtype of '%.100s' "+
				"but received '%.100s'",
			descr_name(&descr.PyDescrObject), "?",
			descr.dType.TpName,
			asType(typ).TpName)
	}
	var cls *TypeObject
	if descr.dMethod.MlFlags&METH_METHOD != 0 {
		cls = descr.dType
	}
	return PyCMethod_New(descr.dMethod, typ, NULL, cls)
}

// method_get is __get__ of a method descriptor: the method bound to obj.
func method_get(ts *ThreadState, self, obj, typ Value) Value {
	descr := cast[PyMethodDescrObject](self.O)
	if obj.IsNULL() {
		return self
	}
	if descr_check(ts, &descr.PyDescrObject, obj) < 0 {
		return NULL
	}
	if descr.dMethod.MlFlags&METH_METHOD != 0 {
		if typ.IsNULL() || PyType_Check(typ) {
			return PyCMethod_New(descr.dMethod, obj, NULL, descr.dType)
		} else {
			return PyErr_Format(ts, PyExc_TypeError,
				"descriptor '%V' needs a type, not '%s', as arg 2",
				descr_name(&descr.PyDescrObject), "?",
				Py_TYPE(typ).TpName)
		}
	} else {
		return PyCFunction_NewEx(descr.dMethod, obj, NULL)
	}
}

// member_get is __get__ of a member descriptor.
func member_get(ts *ThreadState, self, obj, typ Value) Value {
	descr := cast[PyMemberDescrObject](self.O)
	if obj.IsNULL() {
		return self
	}
	if descr_check(ts, &descr.PyDescrObject, obj) < 0 {
		return NULL
	}

	if descr.dMember.Flags&Py_AUDIT_READ != 0 {
		if PySys_Audit(ts, "object.__getattr__", orNone(obj), descr.dMember.Name) < 0 {
			return NULL
		}
	}

	return PyMember_GetOne(ts, obj, descr.dMember)
}

// getset_get is __get__ of a getset descriptor.
func getset_get(ts *ThreadState, self, obj, typ Value) Value {
	descr := cast[PyGetSetDescrObject](self.O)
	if obj.IsNULL() {
		return self
	}
	if descr_check(ts, &descr.PyDescrObject, obj) < 0 {
		return NULL
	}
	if descr.dGetset.Get != nil {
		return descr.dGetset.Get(ts, obj, descr.dGetset.Closure)
	}
	return PyErr_Format(ts, PyExc_AttributeError,
		"attribute '%V' of '%.100s' objects is not readable",
		descr_name(&descr.PyDescrObject), "?",
		descr.dType.TpName)
}

// wrapperdescr_get is __get__ of a slot wrapper: the method-wrapper bound
// to obj.
func wrapperdescr_get(ts *ThreadState, self, obj, typ Value) Value {
	descr := cast[PyWrapperDescrObject](self.O)
	if obj.IsNULL() {
		return self
	}
	if descr_check(ts, &descr.PyDescrObject, obj) < 0 {
		return NULL
	}
	return PyWrapper_New(self, obj)
}

// descr_setcheck raises the TypeError of a descriptor set or deleted on an
// object that is not an instance of its type.
func descr_setcheck(ts *ThreadState, descr *PyDescrObject, obj, value Value) int {
	if !PyObject_TypeCheck(obj, descr.dType) {
		PyErr_Format(ts, PyExc_TypeError,
			"descriptor '%V' for '%.100s' objects "+
				"doesn't apply to a '%.100s' object",
			descr_name(descr), "?",
			descr.dType.TpName,
			Py_TYPE(obj).TpName)
		return -1
	}
	return 0
}

// member_set is __set__ and __delete__ (value NULL) of a member descriptor.
func member_set(ts *ThreadState, self, obj, value Value) int {
	descr := cast[PyMemberDescrObject](self.O)
	if descr_setcheck(ts, &descr.PyDescrObject, obj, value) < 0 {
		return -1
	}
	return PyMember_SetOne(ts, obj, descr.dMember, value)
}

// getset_set is __set__ and __delete__ (value NULL) of a getset
// descriptor.
func getset_set(ts *ThreadState, self, obj, value Value) int {
	descr := cast[PyGetSetDescrObject](self.O)
	if descr_setcheck(ts, &descr.PyDescrObject, obj, value) < 0 {
		return -1
	}
	if descr.dGetset.Set != nil {
		return descr.dGetset.Set(ts, obj, value, descr.dGetset.Closure)
	}
	PyErr_Format(ts, PyExc_AttributeError,
		"attribute '%V' of '%.100s' objects is not writable",
		descr_name(&descr.PyDescrObject), "?",
		descr.dType.TpName)
	return -1
}

// PyMember_GetOne returns the member l of obj (Python/structmember.c).
//
// orochi: l.Get is the switch on l->type, which reads the C field at
// l->offset of obj; without one, the member has no type that
// PyMember_GetOne knows (its default case).
func PyMember_GetOne(ts *ThreadState, obj Value, l *PyMemberDef) Value {
	if l.Flags&Py_RELATIVE_OFFSET != 0 {
		PyErr_SetString(ts, PyExc_SystemError,
			"PyMember_GetOne used with Py_RELATIVE_OFFSET")
		return NULL
	}
	if l.Get == nil {
		PyErr_SetString(ts, PyExc_SystemError, "bad memberdescr type")
		return NULL
	}
	return l.Get(ts, obj)
}

// PyMember_SetOne sets the member l of obj to v, or deletes it when v is
// NULL (Python/structmember.c).
//
// orochi: l.Set is the check of deleting a member of a type other than
// Py_T_OBJECT_EX and _Py_T_OBJECT and the switch on l->type, which writes
// the C field at l->offset of obj; a member that is not read-only and has
// no Set has no type that PyMember_SetOne knows (its default case).
func PyMember_SetOne(ts *ThreadState, obj Value, l *PyMemberDef, v Value) int {
	if l.Flags&Py_RELATIVE_OFFSET != 0 {
		PyErr_SetString(ts, PyExc_SystemError,
			"PyMember_SetOne used with Py_RELATIVE_OFFSET")
		return -1
	}

	if l.Flags&Py_READONLY != 0 || l.ReadOnly {
		PyErr_SetString(ts, PyExc_AttributeError, "readonly attribute")
		return -1
	}
	if l.Set == nil {
		PyErr_Format(ts, PyExc_SystemError,
			"bad memberdescr type for %s", l.Name)
		return -1
	}
	return l.Set(ts, obj, v)
}

/* Vectorcall functions for each of the PyMethodDescr calling conventions.
 *
 * First, common helpers
 */

// method_check_args checks the arguments of a call of the method
// descriptor func_: a self of its type first, and no keyword arguments
// when kwnames is given.
func method_check_args(ts *ThreadState, func_ Value, args []Value, nargs int, kwnames *TupleObject) int {
	if nargs < 1 {
		funcstr := _PyObject_FunctionStr(ts, func_)
		if !funcstr.IsNULL() {
			PyErr_Format(ts, PyExc_TypeError,
				"unbound method %U needs an argument", funcstr)
		}
		return -1
	}
	self := args[0]
	if descr_check(ts, asDescr(func_), self) < 0 {
		return -1
	}
	if kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0 {
		funcstr := _PyObject_FunctionStr(ts, func_)
		if !funcstr.IsNULL() {
			PyErr_Format(ts, PyExc_TypeError,
				"%U takes no keyword arguments", funcstr)
		}
		return -1
	}
	return 0
}

// method_enter_call enters the call of the method of the method
// descriptor func_ and returns that method, or nil when the recursion
// limit is reached. orochi: C's funcptr is any, and each vectorcall
// function asserts the type of its calling convention.
func method_enter_call(ts *ThreadState, func_ Value) any {
	if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
		return nil
	}
	return cast[PyMethodDescrObject](func_.O).dMethod.MlMeth
}

/* Now the actual vectorcall functions */

// orochi: nargsf is the length of args less that of kwnames
// (PyVectorcall_NARGS): args also holds the values of the keyword
// arguments, after the positional ones.

func method_vectorcall_VARARGS(ts *ThreadState, func_ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args) // PyVectorcall_NARGS(nargsf)
	if kwnames != nil {
		nargs -= PyTuple_GET_SIZE(kwnames)
	}
	if method_check_args(ts, func_, args, nargs, kwnames) != 0 {
		return NULL
	}
	argstuple := _PyTuple_FromArray(args[1:nargs])
	m := method_enter_call(ts, func_)
	if m == nil {
		return NULL
	}
	meth := m.(methVarargs)
	result := meth(ts, args[0], argstuple)
	_Py_LeaveRecursiveCallTstate(ts)
	return result
}

func method_vectorcall_VARARGS_KEYWORDS(ts *ThreadState, func_ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args) // PyVectorcall_NARGS(nargsf)
	if kwnames != nil {
		nargs -= PyTuple_GET_SIZE(kwnames)
	}
	if method_check_args(ts, func_, args, nargs, nil) != 0 {
		return NULL
	}
	argstuple := _PyTuple_FromArray(args[1:nargs])
	/* Create a temporary dict for keyword arguments */
	var kwdict *DictObject
	if kwnames != nil && PyTuple_GET_SIZE(kwnames) > 0 {
		kwdict = _PyStack_AsDict(ts, args[nargs:], kwnames)
		if kwdict == nil {
			return NULL
		}
	}
	m := method_enter_call(ts, func_)
	if m == nil {
		return NULL
	}
	meth := m.(methVarargsKw)
	result := meth(ts, args[0], argstuple, kwdict)
	_Py_LeaveRecursiveCallTstate(ts)
	return result
}

func method_vectorcall_FASTCALL_KEYWORDS_METHOD(ts *ThreadState, func_ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args) // PyVectorcall_NARGS(nargsf)
	if kwnames != nil {
		nargs -= PyTuple_GET_SIZE(kwnames)
	}
	if method_check_args(ts, func_, args, nargs, nil) != 0 {
		return NULL
	}
	m := method_enter_call(ts, func_)
	if m == nil {
		return NULL
	}
	meth := m.(methMethod)
	result := meth(ts, args[0],
		cast[PyMethodDescrObject](func_.O).dType,
		args[1:], kwnames)
	_Py_LeaveRecursiveCall(ts)
	return result
}

func method_vectorcall_FASTCALL(ts *ThreadState, func_ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args) // PyVectorcall_NARGS(nargsf)
	if kwnames != nil {
		nargs -= PyTuple_GET_SIZE(kwnames)
	}
	if method_check_args(ts, func_, args, nargs, kwnames) != 0 {
		return NULL
	}
	m := method_enter_call(ts, func_)
	if m == nil {
		return NULL
	}
	meth := m.(methFastcall)
	result := meth(ts, args[0], args[1:nargs])
	_Py_LeaveRecursiveCallTstate(ts)
	return result
}

func method_vectorcall_FASTCALL_KEYWORDS(ts *ThreadState, func_ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args) // PyVectorcall_NARGS(nargsf)
	if kwnames != nil {
		nargs -= PyTuple_GET_SIZE(kwnames)
	}
	if method_check_args(ts, func_, args, nargs, nil) != 0 {
		return NULL
	}
	m := method_enter_call(ts, func_)
	if m == nil {
		return NULL
	}
	meth := m.(methFastcallKw)
	result := meth(ts, args[0], args[1:], kwnames)
	_Py_LeaveRecursiveCallTstate(ts)
	return result
}

func method_vectorcall_NOARGS(ts *ThreadState, func_ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args) // PyVectorcall_NARGS(nargsf)
	if kwnames != nil {
		nargs -= PyTuple_GET_SIZE(kwnames)
	}
	if method_check_args(ts, func_, args, nargs, kwnames) != 0 {
		return NULL
	}
	if nargs != 1 {
		funcstr := _PyObject_FunctionStr(ts, func_)
		if !funcstr.IsNULL() {
			PyErr_Format(ts, PyExc_TypeError,
				"%U takes no arguments (%zd given)", funcstr, nargs-1)
		}
		return NULL
	}
	m := method_enter_call(ts, func_)
	if m == nil {
		return NULL
	}
	meth := m.(methNoargs)
	result := meth(ts, args[0])
	_Py_LeaveRecursiveCallTstate(ts)
	return result
}

func method_vectorcall_O(ts *ThreadState, func_ Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args) // PyVectorcall_NARGS(nargsf)
	if kwnames != nil {
		nargs -= PyTuple_GET_SIZE(kwnames)
	}
	if method_check_args(ts, func_, args, nargs, kwnames) != 0 {
		return NULL
	}
	if nargs != 2 {
		funcstr := _PyObject_FunctionStr(ts, func_)
		if !funcstr.IsNULL() {
			PyErr_Format(ts, PyExc_TypeError,
				"%U takes exactly one argument (%zd given)",
				funcstr, nargs-1)
		}
		return NULL
	}
	m := method_enter_call(ts, func_)
	if m == nil {
		return NULL
	}
	meth := m.(methO)
	result := meth(ts, args[0], args[1])
	_Py_LeaveRecursiveCallTstate(ts)
	return result
}

// methoddescr_tp_call is the TpCall of method_descriptor. orochi: CPython's
// tp_call is PyVectorcall_Call, which calls the function at
// tp_vectorcall_offset of the descriptor: its vectorcall, which
// PyDescr_NewMethod chose by the flags of the method. TpCall takes the
// vectorcall convention (see call.go), so the arguments go on as they are.
func methoddescr_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	return cast[PyMethodDescrObject](callable.O).vectorcall(ts, callable, args, kwnames)
}

/* Instances of classmethod_descriptor are unlikely to be called directly.
   For one, the analogous class "classmethod" (for Python classes) is not
   callable. Second, users are not likely to access a classmethod_descriptor
   directly, since it means pulling it from the class __dict__.

   This is just an excuse to say that this doesn't need to be optimized:
   we implement this simply by calling __get__ and then calling the result.
*/

// classmethoddescr_call calls a class method descriptor: its first
// argument is the class.
func classmethoddescr_call(ts *ThreadState, _descr Value, args *TupleObject, kwds *DictObject) Value {
	descr := cast[PyMethodDescrObject](_descr.O)
	argc := PyTuple_GET_SIZE(args)
	if argc < 1 {
		return PyErr_Format(ts, PyExc_TypeError,
			"descriptor '%V' of '%.100s' "+
				"object needs an argument",
			descr_name(&descr.PyDescrObject), "?",
			descr.dType.TpName)
	}
	self := args.ObItem[0]
	bound := classmethod_get(ts, _descr, NULL, self)
	if bound.IsNULL() {
		return NULL
	}
	return PyObject_VectorcallDict(ts, bound, args.ObItem[1:], kwds)
}

// classmethoddescr_tp_call is the TpCall of classmethod_descriptor.
// orochi: TpCall takes the vectorcall convention (see call.go); CPython
// calls classmethoddescr_call through _PyObject_MakeTpCall, as
// callTupleDict does.
func classmethoddescr_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	return callTupleDict(ts, classmethoddescr_call, callable, args, kwnames)
}

// wrapperdescr_raw_call calls the slot of descr with self and args.
// orochi: C casts d_base->wrapper to wrapperfunc_kwds for a wrapper that
// takes keyword arguments; wrapperbase holds that function in wrapperKw.
// kwds is a *DictObject, so the check that it is a dict is gone.
func wrapperdescr_raw_call(ts *ThreadState, descr *PyWrapperDescrObject, self Value, args *TupleObject, kwds *DictObject) Value {
	wrapper := descr.dBase.wrapper

	if descr.dBase.flags&PyWrapperFlag_KEYWORDS != 0 {
		wk := descr.dBase.wrapperKw
		return wk(ts, self, args, descr.dWrapped, kwds)
	}

	if kwds != nil && PyDict_GET_SIZE(kwds) != 0 {
		return PyErr_Format(ts, PyExc_TypeError,
			"wrapper %s() takes no keyword arguments",
			descr.dBase.name)
	}
	return wrapper(ts, self, args, descr.dWrapped)
}

// wrapperdescr_call calls a slot wrapper: its first argument is self.
func wrapperdescr_call(ts *ThreadState, _descr Value, args *TupleObject, kwds *DictObject) Value {
	descr := cast[PyWrapperDescrObject](_descr.O)

	/* Make sure that the first argument is acceptable as 'self' */
	argc := PyTuple_GET_SIZE(args)
	if argc < 1 {
		return PyErr_Format(ts, PyExc_TypeError,
			"descriptor '%V' of '%.100s' "+
				"object needs an argument",
			descr_name(&descr.PyDescrObject), "?",
			descr.dType.TpName)
	}
	self := args.ObItem[0]
	if _PyObject_RealIsSubclass(ts, typeValue(Py_TYPE(self)), typeValue(descr.dType)) == 0 {
		return PyErr_Format(ts, PyExc_TypeError,
			"descriptor '%V' "+
				"requires a '%.100s' object "+
				"but received a '%.100s'",
			descr_name(&descr.PyDescrObject), "?",
			descr.dType.TpName,
			Py_TYPE(self).TpName)
	}

	slice := PyTuple_GetSlice(ts, args.value(), 1, argc)
	if slice.IsNULL() {
		return NULL
	}
	args = asTuple(slice)
	result := wrapperdescr_raw_call(ts, descr, self, args, kwds)
	return result
}

// wrapperArgsCall is callTupleDict of wrapperdescr_raw_call for positional
// arguments. orochi: the wrappers of the slots that classes of Python code hand
// on most often, through super() or the name of the base, are called without a
// tuple of the arguments when their number is right. The caller checks the
// result (_Py_CheckFunctionResult).
func wrapperArgsCall(ts *ThreadState, descr *PyWrapperDescrObject, self Value, args []Value) Value {
	if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
		return NULL
	}
	result, called := wrapSlotDirect(ts, descr.dBase, self, args, descr.dWrapped)
	if !called {
		result = wrapperdescr_raw_call(ts, descr, self, _PyTuple_FromArray(args), nil)
	}
	_Py_LeaveRecursiveCallTstate(ts)
	return result
}

// wrapperdescr_tp_call is the TpCall of wrapper_descriptor. orochi: TpCall
// takes the vectorcall convention (see call.go); CPython calls
// wrapperdescr_call through _PyObject_MakeTpCall, as callTupleDict does.
func wrapperdescr_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if len(args) != 0 && (kwnames == nil || len(kwnames.ObItem) == 0) {
		descr := cast[PyWrapperDescrObject](callable.O)
		if _PyObject_RealIsSubclass(ts, typeValue(Py_TYPE(args[0])), typeValue(descr.dType)) != 0 {
			return _Py_CheckFunctionResult(ts, callable, wrapperArgsCall(ts, descr, args[0], args[1:]), "")
		}
	}
	return callTupleDict(ts, wrapperdescr_call, callable, args, kwnames)
}

// methoddescr_get_doc is __doc__ of a method descriptor (C's
// method_get_doc).
func methoddescr_get_doc(ts *ThreadState, _descr Value, closure any) Value {
	descr := cast[PyMethodDescrObject](_descr.O)
	return _PyType_GetDocFromInternalDoc(descr.dMethod.MlName, descr.dMethod.MlDoc)
}

// method_get_text_signature is __text_signature__ of a method descriptor.
func method_get_text_signature(ts *ThreadState, _descr Value, closure any) Value {
	descr := cast[PyMethodDescrObject](_descr.O)
	return _PyType_GetTextSignatureFromInternalDoc(descr.dMethod.MlName,
		descr.dMethod.MlDoc,
		descr.dMethod.MlFlags)
}

// calculate_qualname returns the qualified name of descr: the
// __qualname__ of its type and its name.
func calculate_qualname(ts *ThreadState, descr *PyDescrObject) Value {
	if descr.dName == nil || !PyUnicode_Check(descr.dName.value()) {
		PyErr_SetString(ts, PyExc_TypeError,
			"<descriptor>.__name__ is not a unicode object")
		return NULL
	}

	type_qualname := PyObject_GetAttr(ts,
		typeValue(descr.dType), _Py_ID.__qualname__.value())
	if type_qualname.IsNULL() {
		return NULL
	}

	if !PyUnicode_Check(type_qualname) {
		PyErr_SetString(ts, PyExc_TypeError, "<descriptor>.__objclass__."+
			"__qualname__ is not a unicode object")
		return NULL
	}

	return PyUnicode_FromFormat(ts, "%S.%S", type_qualname, descr.dName.value())
}

// descr_get_qualname is __qualname__ of a descriptor.
func descr_get_qualname(ts *ThreadState, self Value, closure any) Value {
	descr := asDescr(self)
	if descr.dQualname == nil {
		qualname := calculate_qualname(ts, descr)
		if qualname.IsNULL() {
			return NULL
		}
		descr.dQualname = asStr(qualname)
	}
	return descr.dQualname.value()
}

// descr_reduce is __reduce__ of a descriptor: getattr(type, name).
// orochi: Py_BuildValue("N(OO)", ...) is PyTuple_Pack.
func descr_reduce(ts *ThreadState, self Value) Value {
	descr := asDescr(self)
	getattr := _PyEval_GetBuiltin(ts, _Py_ID.getattr)
	if getattr.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(getattr, PyTuple_Pack(typeValue(descr.dType), descr.dName.value()))
}

var descr_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methNoargs(descr_reduce), MlFlags: METH_NOARGS},
}

// descr_members are __objclass__ and __name__, the members of type
// _Py_T_OBJECT and flags Py_READONLY at d_type and d_name.
var descr_members = []PyMemberDef{
	{Name: "__objclass__", Get: func(ts *ThreadState, obj Value) Value {
		if t := asDescr(obj).dType; t != nil {
			return typeValue(t)
		}
		return Py_None
	}, Flags: Py_READONLY, ReadOnly: true},
	{Name: "__name__", Get: func(ts *ThreadState, obj Value) Value {
		if name := asDescr(obj).dName; name != nil {
			return name.value()
		}
		return Py_None
	}, Flags: Py_READONLY, ReadOnly: true},
}

var method_getset = []PyGetSetDef{
	{Name: "__doc__", Get: methoddescr_get_doc},
	{Name: "__qualname__", Get: descr_get_qualname},
	{Name: "__text_signature__", Get: method_get_text_signature},
}

// member_get_doc is __doc__ of a member descriptor. orochi: an empty Doc
// is C's NULL doc, unless EmptyDoc is set.
func member_get_doc(ts *ThreadState, _descr Value, closure any) Value {
	descr := cast[PyMemberDescrObject](_descr.O)
	if descr.dMember.Doc == "" && !descr.dMember.EmptyDoc {
		return Py_None
	}
	return PyUnicode_FromString(descr.dMember.Doc)
}

var member_getset = []PyGetSetDef{
	{Name: "__doc__", Get: member_get_doc},
	{Name: "__qualname__", Get: descr_get_qualname},
}

// getset_get_doc is __doc__ of a getset descriptor. orochi: an empty Doc
// is C's NULL doc.
func getset_get_doc(ts *ThreadState, self Value, closure any) Value {
	descr := cast[PyGetSetDescrObject](self.O)
	if descr.dGetset.Doc == "" {
		return Py_None
	}
	return PyUnicode_FromString(descr.dGetset.Doc)
}

var getset_getset = []PyGetSetDef{
	{Name: "__doc__", Get: getset_get_doc},
	{Name: "__qualname__", Get: descr_get_qualname},
}

// wrapperdescr_get_doc is __doc__ of a slot wrapper.
func wrapperdescr_get_doc(ts *ThreadState, self Value, closure any) Value {
	descr := cast[PyWrapperDescrObject](self.O)
	return _PyType_GetDocFromInternalDoc(descr.dBase.name, descr.dBase.doc)
}

// wrapperdescr_get_text_signature is __text_signature__ of a slot
// wrapper.
func wrapperdescr_get_text_signature(ts *ThreadState, self Value, closure any) Value {
	descr := cast[PyWrapperDescrObject](self.O)
	return _PyType_GetTextSignatureFromInternalDoc(descr.dBase.name,
		descr.dBase.doc, 0)
}

var wrapperdescr_getset = []PyGetSetDef{
	{Name: "__doc__", Get: wrapperdescr_get_doc},
	{Name: "__qualname__", Get: descr_get_qualname},
	{Name: "__text_signature__", Get: wrapperdescr_get_text_signature},
}

func init() {
	PyMethodDescr_Type = TypeObject{
		TpName:      "method_descriptor",
		TpBasicsize: 56, // sizeof(PyMethodDescrObject)
		TpRepr:      methoddescr_repr,
		TpCall:      methoddescr_tp_call,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_HAVE_VECTORCALL |
			Py_TPFLAGS_METHOD_DESCRIPTOR,
		TpMethods:  descr_methods,
		TpMembers:  descr_members,
		TpGetset:   method_getset,
		TpDescrGet: method_get,
		layout:     layoutOf[PyMethodDescrObject](0),
	}
	registerStaticType(&PyMethodDescr_Type)

	/* This is for METH_CLASS in C, not for "f = classmethod(f)" in Python! */
	PyClassMethodDescr_Type = TypeObject{
		TpName:      "classmethod_descriptor",
		TpBasicsize: 56, // sizeof(PyMethodDescrObject)
		TpRepr:      methoddescr_repr,
		TpCall:      classmethoddescr_tp_call,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpMembers:   descr_members,
		TpGetset:    method_getset,
		TpDescrGet:  classmethod_get,
		layout:      layoutOf[PyMethodDescrObject](0),
	}
	registerStaticType(&PyClassMethodDescr_Type)

	PyMemberDescr_Type = TypeObject{
		TpName:      "member_descriptor",
		TpBasicsize: 48, // sizeof(PyMemberDescrObject)
		TpRepr:      member_repr,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpMethods:   descr_methods,
		TpMembers:   descr_members,
		TpGetset:    member_getset,
		TpDescrGet:  member_get,
		TpDescrSet:  member_set,
		layout:      layoutOf[PyMemberDescrObject](0),
	}
	registerStaticType(&PyMemberDescr_Type)

	PyGetSetDescr_Type = TypeObject{
		TpName:      "getset_descriptor",
		TpBasicsize: 48, // sizeof(PyGetSetDescrObject)
		TpRepr:      getset_repr,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpMembers:   descr_members,
		TpGetset:    getset_getset,
		TpDescrGet:  getset_get,
		TpDescrSet:  getset_set,
		layout:      layoutOf[PyGetSetDescrObject](0),
	}
	registerStaticType(&PyGetSetDescr_Type)

	PyWrapperDescr_Type = TypeObject{
		TpName:      "wrapper_descriptor",
		TpBasicsize: 56, // sizeof(PyWrapperDescrObject)
		TpRepr:      wrapperdescr_repr,
		TpCall:      wrapperdescr_tp_call,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_METHOD_DESCRIPTOR,
		TpMethods:  descr_methods,
		TpMembers:  descr_members,
		TpGetset:   wrapperdescr_getset,
		TpDescrGet: wrapperdescr_get,
		layout:     layoutOf[PyWrapperDescrObject](0),
	}
	registerStaticType(&PyWrapperDescr_Type)
}

// descr_new returns a new descriptor of the type descrtype for the
// attribute name of typ.
func descr_new(ts *ThreadState, descrtype, typ *TypeObject, name string) *PyDescrObject {
	var descr *PyDescrObject
	if staticTypesReady {
		descr = asDescr(PyType_GenericAlloc(ts, descrtype, 0))
	} else {
		descr = staticDescr(ts, descrtype)
	}
	descr.dType = typ
	descr.dName = PyUnicode_InternFromString(ts, name)
	descr.dQualname = nil
	return descr
}

// PyDescr_NewMethod returns the descriptor of the method method of typ.
func PyDescr_NewMethod(ts *ThreadState, typ *TypeObject, method *PyMethodDef) Value {
	/* Figure out correct vectorcall function to use */
	var vectorcall vectorcallfunc
	switch method.MlFlags & (METH_VARARGS | METH_FASTCALL | METH_NOARGS |
		METH_O | METH_KEYWORDS | METH_METHOD) {
	case METH_VARARGS:
		vectorcall = method_vectorcall_VARARGS
	case METH_VARARGS | METH_KEYWORDS:
		vectorcall = method_vectorcall_VARARGS_KEYWORDS
	case METH_FASTCALL:
		vectorcall = method_vectorcall_FASTCALL
	case METH_FASTCALL | METH_KEYWORDS:
		vectorcall = method_vectorcall_FASTCALL_KEYWORDS
	case METH_NOARGS:
		vectorcall = method_vectorcall_NOARGS
	case METH_O:
		vectorcall = method_vectorcall_O
	case METH_METHOD | METH_FASTCALL | METH_KEYWORDS:
		vectorcall = method_vectorcall_FASTCALL_KEYWORDS_METHOD
	default:
		return PyErr_Format(ts, PyExc_SystemError,
			"%s() method: bad call flags", method.MlName)
	}

	descr := cast[PyMethodDescrObject](header(descr_new(ts, &PyMethodDescr_Type,
		typ, method.MlName)))
	descr.dMethod = method
	descr.vectorcall = vectorcall
	return valueOf(descr)
}

// PyDescr_NewClassMethod returns the descriptor of the class method method
// of typ.
func PyDescr_NewClassMethod(ts *ThreadState, typ *TypeObject, method *PyMethodDef) Value {
	descr := cast[PyMethodDescrObject](header(descr_new(ts, &PyClassMethodDescr_Type,
		typ, method.MlName)))
	descr.dMethod = method
	return valueOf(descr)
}

// PyDescr_NewMember returns the descriptor of the member member of typ.
func PyDescr_NewMember(ts *ThreadState, typ *TypeObject, member *PyMemberDef) Value {
	if member.Flags&Py_RELATIVE_OFFSET != 0 {
		PyErr_SetString(ts,
			PyExc_SystemError,
			"PyDescr_NewMember used with Py_RELATIVE_OFFSET")
		return NULL
	}
	descr := cast[PyMemberDescrObject](header(descr_new(ts, &PyMemberDescr_Type,
		typ, member.Name)))
	descr.dMember = member
	return valueOf(descr)
}

// PyDescr_NewGetSet returns the descriptor of the getset getset of typ.
func PyDescr_NewGetSet(ts *ThreadState, typ *TypeObject, getset *PyGetSetDef) Value {
	descr := cast[PyGetSetDescrObject](header(descr_new(ts, &PyGetSetDescr_Type,
		typ, getset.Name)))
	descr.dGetset = getset
	return valueOf(descr)
}

// PyDescr_NewWrapper returns the slot wrapper of base for the slot function
// wrapped of typ.
func PyDescr_NewWrapper(ts *ThreadState, typ *TypeObject, base *wrapperbase, wrapped unsafe.Pointer) Value {
	descr := cast[PyWrapperDescrObject](header(descr_new(ts, &PyWrapperDescr_Type,
		typ, base.name)))
	descr.dBase = base
	descr.dWrapped = wrapped
	return valueOf(descr)
}

// PyDescr_IsData reports whether ob is a data descriptor (its type has
// __set__). orochi: a bool for C's int.
func PyDescr_IsData(ob Value) bool { return Py_TYPE(ob).TpDescrSet != nil }

/* --- mappingproxy: read-only proxy for mappings --- */

/* This has no reason to be in this file except that adding new files is a
   bit of a pain */

// mappingproxyobject is a read-only view of a mapping (a type's __dict__).
type mappingproxyobject struct {
	Object
	mapping Value
}

func mappingproxy_len(ts *ThreadState, self Value) int {
	pp := cast[mappingproxyobject](self.O)
	// orochi: the mapping can be a proxy of a proxy, and so on: CPython
	// recurses here and in the functions below without a check.
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return -1
	}
	res := PyObject_Size(ts, pp.mapping)
	_Py_LeaveRecursiveCall(ts)
	return res
}

func mappingproxy_getitem(ts *ThreadState, self, key Value) Value {
	pp := cast[mappingproxyobject](self.O)
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return NULL // orochi: see mappingproxy_len
	}
	res := PyObject_GetItem(ts, pp.mapping, key)
	_Py_LeaveRecursiveCall(ts)
	return res
}

var mappingproxy_as_mapping = PyMappingMethods{
	MpLength:    mappingproxy_len,     /* mp_length */
	MpSubscript: mappingproxy_getitem, /* mp_subscript */
}

func mappingproxy_or(ts *ThreadState, left, right Value) Value {
	if PyObject_TypeCheck(left, &PyDictProxy_Type) {
		left = cast[mappingproxyobject](left.O).mapping
	}
	if PyObject_TypeCheck(right, &PyDictProxy_Type) {
		right = cast[mappingproxyobject](right.O).mapping
	}
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return NULL // orochi: see mappingproxy_len
	}
	res := PyNumber_Or(ts, left, right)
	_Py_LeaveRecursiveCall(ts)
	return res
}

func mappingproxy_ior(ts *ThreadState, self, other Value) Value {
	return PyErr_Format(ts, PyExc_TypeError,
		"'|=' is not supported by %s; use '|' instead", Py_TYPE(self).TpName)
}

var mappingproxy_as_number = PyNumberMethods{
	NbOr:        mappingproxy_or,
	NbInplaceOr: mappingproxy_ior,
}

func mappingproxy_contains(ts *ThreadState, self, key Value) int {
	pp := cast[mappingproxyobject](self.O)
	if PyDict_CheckExact(pp.mapping) {
		return PyDict_Contains(ts, pp.mapping, key)
	} else {
		if _Py_EnterRecursiveCall(ts, "") != 0 {
			return -1 // orochi: see mappingproxy_len
		}
		res := PySequence_Contains(ts, pp.mapping, key)
		_Py_LeaveRecursiveCall(ts)
		return res
	}
}

var mappingproxy_as_sequence = PySequenceMethods{
	SqContains: mappingproxy_contains, /* sq_contains */
}

func mappingproxy_get(ts *ThreadState, self Value, args []Value) Value {
	pp := cast[mappingproxyobject](self.O)
	/* newargs: mapping, key, default=None */
	var newargs [3]Value
	newargs[0] = pp.mapping
	newargs[2] = Py_None

	if !_PyArg_UnpackStack(ts, args, "get", 1, 2,
		&newargs[1], &newargs[2]) {
		return NULL
	}
	return PyObject_VectorcallMethod(ts, _Py_ID.get.value(), newargs[:],
		nil)
}

func mappingproxy_keys(ts *ThreadState, self Value) Value {
	pp := cast[mappingproxyobject](self.O)
	return PyObject_CallMethodNoArgs(ts, pp.mapping, _Py_ID.keys.value())
}

func mappingproxy_values(ts *ThreadState, self Value) Value {
	pp := cast[mappingproxyobject](self.O)
	return PyObject_CallMethodNoArgs(ts, pp.mapping, _Py_ID.values.value())
}

func mappingproxy_items(ts *ThreadState, self Value) Value {
	pp := cast[mappingproxyobject](self.O)
	return PyObject_CallMethodNoArgs(ts, pp.mapping, _Py_ID.items.value())
}

func mappingproxy_copy(ts *ThreadState, self Value) Value {
	pp := cast[mappingproxyobject](self.O)
	return PyObject_CallMethodNoArgs(ts, pp.mapping, _Py_ID.copy.value())
}

func mappingproxy_reversed(ts *ThreadState, self Value) Value {
	pp := cast[mappingproxyobject](self.O)
	return PyObject_CallMethodNoArgs(ts, pp.mapping, _Py_ID.__reversed__.value())
}

/* WARNING: mappingproxy methods must not give access
   to the underlying mapping */

var mappingproxy_methods = []PyMethodDef{
	{MlName: "get", MlMeth: methFastcall(mappingproxy_get), MlFlags: METH_FASTCALL,
		MlDoc: "get($self, key, default=None, /)\n--\n\n" +
			"Return the value for key if key is in the mapping, else default."},
	{MlName: "keys", MlMeth: methNoargs(mappingproxy_keys), MlFlags: METH_NOARGS,
		MlDoc: "D.keys() -> a set-like object providing a view on D's keys"},
	{MlName: "values", MlMeth: methNoargs(mappingproxy_values), MlFlags: METH_NOARGS,
		MlDoc: "D.values() -> an object providing a view on D's values"},
	{MlName: "items", MlMeth: methNoargs(mappingproxy_items), MlFlags: METH_NOARGS,
		MlDoc: "D.items() -> a set-like object providing a view on D's items"},
	{MlName: "copy", MlMeth: methNoargs(mappingproxy_copy), MlFlags: METH_NOARGS,
		MlDoc: "D.copy() -> a shallow copy of D"},
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
		MlDoc: "mappingproxy objects are generic over two types, signifying (respectively) the types of their keys and values"},
	{MlName: "__reversed__", MlMeth: methNoargs(mappingproxy_reversed), MlFlags: METH_NOARGS,
		MlDoc: "D.__reversed__() -> reverse iterator"},
}

func mappingproxy_getiter(ts *ThreadState, self Value) Value {
	pp := cast[mappingproxyobject](self.O)
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return NULL // orochi: see mappingproxy_len
	}
	res := PyObject_GetIter(ts, pp.mapping)
	_Py_LeaveRecursiveCall(ts)
	return res
}

func mappingproxy_hash(ts *ThreadState, self Value) Py_hash_t {
	pp := cast[mappingproxyobject](self.O)
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return -1 // orochi: see mappingproxy_len
	}
	res := PyObject_Hash(ts, pp.mapping)
	_Py_LeaveRecursiveCall(ts)
	return res
}

func mappingproxy_str(ts *ThreadState, self Value) Value {
	pp := cast[mappingproxyobject](self.O)
	return PyObject_Str(ts, pp.mapping)
}

func mappingproxy_repr(ts *ThreadState, self Value) Value {
	pp := cast[mappingproxyobject](self.O)
	return PyUnicode_FromFormat(ts, "mappingproxy(%R)", pp.mapping)
}

func mappingproxy_richcompare(ts *ThreadState, self, w Value, op int) Value {
	if op == Py_EQ || op == Py_NE {
		v := cast[mappingproxyobject](self.O)
		// We have to guard the mutable `dict` instances, because it can
		// otherwise mutate the type's `__dict__` entries and cause crashes.
		// But, do not create copies on known types like `OrderedDict`
		// or immutable types like `frozendict`
		// for memory optimization. See gh-152405 for the details.
		if PyDict_CheckExact(v.mapping) &&
			!(PyAnyDict_CheckExact(w) ||
				Py_IS_TYPE(w, &PyDictProxy_Type) ||
				PyODict_CheckExact(w)) {
			// So, instead we send a copy:
			copy := PyDict_Copy(ts, v.mapping)
			if copy.IsNULL() {
				return NULL
			}
			return PyObject_RichCompare(ts, copy, w, op)
		}
		// Otherwise we are free to share the mapping directly:
		return PyObject_RichCompare(ts, v.mapping, w, op)
	}
	return Py_NotImplemented
}

// mappingproxy_check_mapping raises the TypeError of a mappingproxy of
// mapping, which is not a mapping.
func mappingproxy_check_mapping(ts *ThreadState, mapping Value) int {
	if !PyMapping_Check(mapping) ||
		PyList_Check(mapping) ||
		PyTuple_Check(mapping) {
		PyErr_Format(ts, PyExc_TypeError,
			"mappingproxy() argument must be a mapping, not %s",
			Py_TYPE(mapping).TpName)
		return -1
	}
	return 0
}

const mappingproxy_new__doc__ = "mappingproxy(mapping)\n" +
	"--\n" +
	"\n" +
	"Read-only proxy of a mapping."

var mappingproxy_new_parser = _PyArg_Parser{keywords: []string{"mapping"}, fname: "mappingproxy"}

// mappingproxy_new is mappingproxy.__new__(mapping), the parsing Argument
// Clinic generates.
func mappingproxy_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var mapping Value
	if !_PyArg_UnpackKeywordsTo(ts, &mappingproxy_new_parser, args.ObItem, len(args.ObItem), kwargs, nil,
		1, 1, 0, &mapping) {
		return NULL
	}
	return mappingproxy_new_impl(ts, typ, mapping)
}

// mappingproxy_new_impl is mappingproxy(mapping): a read-only proxy of
// mapping.
func mappingproxy_new_impl(ts *ThreadState, typ *TypeObject, mapping Value) Value {
	if mappingproxy_check_mapping(ts, mapping) == -1 {
		return NULL
	}

	mappingproxy := &mappingproxyobject{Object: Object{ObType: &PyDictProxy_Type}}
	mappingproxy.mapping = mapping
	return valueOf(mappingproxy)
}

// PyDictProxy_New returns a mappingproxy of mapping.
func PyDictProxy_New(ts *ThreadState, mapping Value) Value {
	if mappingproxy_check_mapping(ts, mapping) == -1 {
		return NULL
	}

	pp := &mappingproxyobject{Object: Object{ObType: &PyDictProxy_Type}}
	pp.mapping = mapping
	return valueOf(pp)
}

/* --- Wrapper object for "slot" methods --- */

/* This has no reason to be in this file except that adding new files is a
   bit of a pain */

// wrapperobject is a method-wrapper: a slot wrapper bound to an object.
type wrapperobject struct {
	Object
	descr *PyWrapperDescrObject
	self  Value
}

// Wrapper_Check reports whether v is a method-wrapper.
func Wrapper_Check(v Value) bool { return Py_IS_TYPE(v, &_PyMethodWrapper_Type) }

// wrapper_richcompare compares method-wrappers: equal when they wrap the
// same slot wrapper bound to the same object.
func wrapper_richcompare(ts *ThreadState, a, b Value, op int) Value {
	/* both arguments should be wrapperobjects */
	if (op != Py_EQ && op != Py_NE) ||
		!Wrapper_Check(a) || !Wrapper_Check(b) {
		return Py_NotImplemented
	}

	wa := cast[wrapperobject](a.O)
	wb := cast[wrapperobject](b.O)
	eq := wa.descr == wb.descr && Is(wa.self, wb.self)
	if eq == (op == Py_EQ) {
		return Py_True
	} else {
		return Py_False
	}
}

// wrapper_hash is hash(method-wrapper). orochi: Py_HashPointer is
// _Py_HashPointer (pyhash.go), which does the same.
func wrapper_hash(ts *ThreadState, self Value) Py_hash_t {
	wp := cast[wrapperobject](self.O)
	x := PyObject_GenericHash(ts, wp.self)
	y := _Py_HashPointer(unsafe.Pointer(wp.descr))
	x = x ^ y
	if x == -1 {
		x = -2
	}
	return x
}

// wrapper_repr is repr(method-wrapper).
func wrapper_repr(ts *ThreadState, self Value) Value {
	wp := cast[wrapperobject](self.O)
	return PyUnicode_FromFormat(ts, "<method-wrapper '%s' of %s object at %p>",
		wp.descr.dBase.name,
		Py_TYPE(wp.self).TpName,
		wp.self)
}

// wrapper_reduce is __reduce__ of a method-wrapper: getattr(self, name).
// orochi: Py_BuildValue("N(OO)", ...) is PyTuple_Pack.
func wrapper_reduce(ts *ThreadState, self Value) Value {
	wp := cast[wrapperobject](self.O)
	getattr := _PyEval_GetBuiltin(ts, _Py_ID.getattr)
	if getattr.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(getattr, PyTuple_Pack(wp.self, wp.descr.dName.value()))
}

var wrapper_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methNoargs(wrapper_reduce), MlFlags: METH_NOARGS},
}

var wrapper_members = []PyMemberDef{
	readonlyMember(objectMember[wrapperobject]("__self__", func(wp *wrapperobject) *Value { return &wp.self }, "")),
}

func wrapper_objclass(ts *ThreadState, wp Value, closure any) Value {
	c := typeValue(cast[wrapperobject](wp.O).descr.dType)

	return c
}

func wrapper_name(ts *ThreadState, wp Value, closure any) Value {
	s := cast[wrapperobject](wp.O).descr.dBase.name

	return PyUnicode_FromString(s)
}

func wrapper_doc(ts *ThreadState, self Value, closure any) Value {
	wp := cast[wrapperobject](self.O)
	return _PyType_GetDocFromInternalDoc(wp.descr.dBase.name, wp.descr.dBase.doc)
}

func wrapper_text_signature(ts *ThreadState, self Value, closure any) Value {
	wp := cast[wrapperobject](self.O)
	return _PyType_GetTextSignatureFromInternalDoc(wp.descr.dBase.name,
		wp.descr.dBase.doc, 0)
}

func wrapper_qualname(ts *ThreadState, self Value, closure any) Value {
	wp := cast[wrapperobject](self.O)
	return descr_get_qualname(ts, valueOf(wp.descr), nil)
}

var wrapper_getsets = []PyGetSetDef{
	{Name: "__objclass__", Get: wrapper_objclass},
	{Name: "__name__", Get: wrapper_name},
	{Name: "__qualname__", Get: wrapper_qualname},
	{Name: "__doc__", Get: wrapper_doc},
	{Name: "__text_signature__", Get: wrapper_text_signature},
}

// wrapper_call calls a method-wrapper.
func wrapper_call(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	wp := cast[wrapperobject](self.O)
	return wrapperdescr_raw_call(ts, wp.descr, wp.self, args, kwds)
}

// wrapper_tp_call is the TpCall of method-wrapper. orochi: TpCall takes
// the vectorcall convention (see call.go); CPython calls wrapper_call
// through _PyObject_MakeTpCall, as callTupleDict does.
func wrapper_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if kwnames == nil || len(kwnames.ObItem) == 0 {
		wp := cast[wrapperobject](callable.O)
		return _Py_CheckFunctionResult(ts, callable, wrapperArgsCall(ts, wp.descr, wp.self, args), "")
	}
	return callTupleDict(ts, wrapper_call, callable, args, kwnames)
}

func init() {
	_PyMethodWrapper_Type = TypeObject{
		TpName:        "method-wrapper",
		TpBasicsize:   32, // sizeof(wrapperobject)
		TpRepr:        wrapper_repr,
		TpHash:        wrapper_hash,
		TpCall:        wrapper_tp_call,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpRichcompare: wrapper_richcompare,
		TpMethods:     wrapper_methods,
		TpMembers:     wrapper_members,
		TpGetset:      wrapper_getsets,
		layout:        layoutOf[wrapperobject](0),
	}
	registerStaticType(&_PyMethodWrapper_Type)
}

// PyWrapper_New returns the method-wrapper of the slot wrapper d bound to
// self.
func PyWrapper_New(d, self Value) Value {
	descr := cast[PyWrapperDescrObject](d.O)

	wp := &wrapperobject{Object: Object{ObType: &_PyMethodWrapper_Type}}
	wp.descr = descr
	wp.self = self
	return valueOf(wp)
}

/* A built-in 'property' type */

/*
class property(object):

    def __init__(self, fget=None, fset=None, fdel=None, doc=None):
        if doc is None and fget is not None and hasattr(fget, "__doc__"):
            doc = fget.__doc__
        self.__get = fget
        self.__set = fset
        self.__del = fdel
        try:
            self.__doc__ = doc
        except AttributeError:  # read-only or dict-less class
            pass
        self.__name = None

    def __set_name__(self, owner, name):
        self.__name = name

    @property
    def __name__(self):
        return self.__name if self.__name is not None else self.fget.__name__

    @__name__.setter
    def __name__(self, value):
        self.__name = value

    def __get__(self, inst, type=None):
        if inst is None:
            return self
        if self.__get is None:
            raise AttributeError("property has no getter")
        return self.__get(inst)

    def __set__(self, inst, value):
        if self.__set is None:
            raise AttributeError("property has no setter")
        return self.__set(inst, value)

    def __delete__(self, inst):
        if self.__del is None:
            raise AttributeError("property has no deleter")
        return self.__del(inst)

*/

// propertyobject is a property (Include/internal/pycore_descrobject.h).
type propertyobject struct {
	Object
	propGet   Value
	propSet   Value
	propDel   Value
	propDoc   Value
	propName  Value
	getterDoc bool
}

// _propertyobject_CAST returns the property op refers to.
func _propertyobject_CAST(op Value) *propertyobject { return cast[propertyobject](op.O) }

var property_members = []PyMemberDef{
	readonlyMember(objectMember[propertyobject]("fget", func(p *propertyobject) *Value { return &p.propGet }, "")),
	readonlyMember(objectMember[propertyobject]("fset", func(p *propertyobject) *Value { return &p.propSet }, "")),
	readonlyMember(objectMember[propertyobject]("fdel", func(p *propertyobject) *Value { return &p.propDel }, "")),
	objectMember[propertyobject]("__doc__", func(p *propertyobject) *Value { return &p.propDoc }, ""),
}

const getter_doc = "Descriptor to obtain a copy of the property with a different getter."

func property_getter(ts *ThreadState, self, getter Value) Value {
	return property_copy(ts, self, getter, NULL, NULL)
}

const setter_doc = "Descriptor to obtain a copy of the property with a different setter."

func property_setter(ts *ThreadState, self, setter Value) Value {
	return property_copy(ts, self, NULL, setter, NULL)
}

const deleter_doc = "Descriptor to obtain a copy of the property with a different deleter."

func property_deleter(ts *ThreadState, self, deleter Value) Value {
	return property_copy(ts, self, NULL, NULL, deleter)
}

const set_name_doc = "__set_name__($self, owner, name, /)\n" +
	"--\n" +
	"\n" +
	"Method to set name of a property."

func property_set_name(ts *ThreadState, self Value, args *TupleObject) Value {
	if PyTuple_GET_SIZE(args) != 2 {
		PyErr_Format(ts,
			PyExc_TypeError,
			"__set_name__() takes 2 positional arguments but %zd were given",
			PyTuple_GET_SIZE(args))
		return NULL
	}

	prop := cast[propertyobject](self.O)
	name := args.ObItem[1]

	prop.propName = name

	return Py_None
}

var property_methods = []PyMethodDef{
	{MlName: "getter", MlMeth: methO(property_getter), MlFlags: METH_O, MlDoc: getter_doc},
	{MlName: "setter", MlMeth: methO(property_setter), MlFlags: METH_O, MlDoc: setter_doc},
	{MlName: "deleter", MlMeth: methO(property_deleter), MlFlags: METH_O, MlDoc: deleter_doc},
	{MlName: "__set_name__", MlMeth: methVarargs(property_set_name), MlFlags: METH_VARARGS, MlDoc: set_name_doc},
}

// property_name stores the name of prop in *name: its __set_name__ name,
// else the __name__ of its getter. It returns 1 with a name, 0 without
// one (*name NULL), and -1 with an exception set.
func property_name(ts *ThreadState, prop *propertyobject, name *Value) int {
	if !prop.propName.IsNULL() {
		*name = prop.propName
		return 1
	}
	if prop.propGet.IsNULL() {
		*name = NULL
		return 0
	}
	// orochi: the function can be a property, or the property itself; the
	// count is that of held_getattr.
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return -1
	}
	res := PyObject_GetOptionalAttr(ts, prop.propGet, _Py_ID.__name__.value(), name)
	_Py_LeaveRecursiveCall(ts)
	return res
}

// property_descr_get is property.__get__.
func property_descr_get(ts *ThreadState, self, obj, typ Value) Value {
	if obj.IsNULL() || Is(obj, Py_None) {
		return self
	}

	gs := cast[propertyobject](self.O)
	if gs.propGet.IsNULL() {
		var propname Value
		if property_name(ts, gs, &propname) < 0 {
			return NULL
		}
		qualname := PyType_GetQualName(ts, Py_TYPE(obj))
		if !propname.IsNULL() && !qualname.IsNULL() {
			PyErr_Format(ts, PyExc_AttributeError,
				"property %R of %R object has no getter",
				propname,
				qualname)
		} else if !qualname.IsNULL() {
			PyErr_Format(ts, PyExc_AttributeError,
				"property of %R object has no getter",
				qualname)
		} else {
			PyErr_SetString(ts, PyExc_AttributeError,
				"property has no getter")
		}
		return NULL
	}

	if PyFunction_Check(gs.propGet) {
		return PyObject_CallOneArg(ts, gs.propGet, obj) // its frame counts
	}
	// orochi: the call of a type such as list counts nothing, and it can come
	// back here: class A: __iter__ = property(list).
	if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
		return NULL
	}
	res := PyObject_CallOneArg(ts, gs.propGet, obj)
	_Py_LeaveRecursiveCallTstate(ts)
	return res
}

// property_descr_set is property.__set__ and, with value NULL,
// property.__delete__.
func property_descr_set(ts *ThreadState, self, obj, value Value) int {
	gs := cast[propertyobject](self.O)
	var func_, res Value

	if value.IsNULL() {
		func_ = gs.propDel
	} else {
		func_ = gs.propSet
	}

	if func_.IsNULL() {
		var propname Value
		if property_name(ts, gs, &propname) < 0 {
			return -1
		}
		var qualname Value
		if !obj.IsNULL() {
			qualname = PyType_GetQualName(ts, Py_TYPE(obj))
		}
		if !propname.IsNULL() && !qualname.IsNULL() {
			if value.IsNULL() {
				PyErr_Format(ts, PyExc_AttributeError,
					"property %R of %R object has no deleter",
					propname,
					qualname)
			} else {
				PyErr_Format(ts, PyExc_AttributeError,
					"property %R of %R object has no setter",
					propname,
					qualname)
			}
		} else if !qualname.IsNULL() {
			if value.IsNULL() {
				PyErr_Format(ts, PyExc_AttributeError,
					"property of %R object has no deleter",
					qualname)
			} else {
				PyErr_Format(ts, PyExc_AttributeError,
					"property of %R object has no setter",
					qualname)
			}
		} else {
			if value.IsNULL() {
				PyErr_SetString(ts, PyExc_AttributeError,
					"property has no deleter")
			} else {
				PyErr_SetString(ts, PyExc_AttributeError,
					"property has no setter")
			}
		}
		return -1
	}

	if value.IsNULL() {
		res = PyObject_CallOneArg(ts, func_, obj)
	} else {
		args := []Value{obj, value}
		res = PyObject_Vectorcall(ts, func_, args, nil)
	}

	if res.IsNULL() {
		return -1
	}

	return 0
}

// property_copy returns a property of the type of old with old's
// functions, the ones given (not NULL or None) replacing them.
func property_copy(ts *ThreadState, old, get, set, del Value) Value {
	pold := cast[propertyobject](old.O)
	var doc Value

	typ := PyObject_Type(ts, old)
	if typ.IsNULL() {
		return NULL
	}

	if get.IsNULL() || Is(get, Py_None) {
		get = orNone(pold.propGet)
	}
	if set.IsNULL() || Is(set, Py_None) {
		set = orNone(pold.propSet)
	}
	if del.IsNULL() || Is(del, Py_None) {
		del = orNone(pold.propDel)
	}
	if pold.getterDoc && !Is(get, Py_None) {
		/* make _init use __doc__ from getter */
		doc = Py_None
	} else {
		doc = orNone(pold.propDoc)
	}

	new := PyObject_CallFunctionObjArgs(ts, typ, get, set, del, doc)
	if new.IsNULL() {
		return NULL
	}

	if PyObject_TypeCheck(new, &PyProperty_Type) {
		cast[propertyobject](new.O).propName = pold.propName
	}
	return new
}

const property_init__doc__ = "property(fget=None, fset=None, fdel=None, doc=None)\n" +
	"--\n" +
	"\n" +
	"Property attribute.\n" +
	"\n" +
	"  fget\n" +
	"    function to be used for getting an attribute value\n" +
	"  fset\n" +
	"    function to be used for setting an attribute value\n" +
	"  fdel\n" +
	"    function to be used for del'ing an attribute\n" +
	"  doc\n" +
	"    docstring\n" +
	"\n" +
	"Typical use is to define a managed attribute x:\n" +
	"\n" +
	"class C(object):\n" +
	"    def getx(self): return self._x\n" +
	"    def setx(self, value): self._x = value\n" +
	"    def delx(self): del self._x\n" +
	"    x = property(getx, setx, delx, \"I'm the 'x' property.\")\n" +
	"\n" +
	"Decorators make defining new properties or modifying existing ones easy:\n" +
	"\n" +
	"class C(object):\n" +
	"    @property\n" +
	"    def x(self):\n" +
	"        \"I am the 'x' property.\"\n" +
	"        return self._x\n" +
	"    @x.setter\n" +
	"    def x(self, value):\n" +
	"        self._x = value\n" +
	"    @x.deleter\n" +
	"    def x(self):\n" +
	"        del self._x"

var property_init_parser = _PyArg_Parser{keywords: []string{"fget", "fset", "fdel", "doc"}, fname: "property"}

// property_init is property.__init__(fget=None, fset=None, fdel=None,
// doc=None), the parsing Argument Clinic generates.
func property_init(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	var fget, fset, fdel, doc Value
	if !_PyArg_UnpackKeywordsTo(ts, &property_init_parser, args.ObItem, len(args.ObItem), kwargs, nil,
		0, 4, 0, &fget, &fset, &fdel, &doc) {
		return -1
	}
	return property_init_impl(ts, cast[propertyobject](self.O), fget, fset, fdel, doc)
}

// property_getter_changed makes the types that hold the property prop count as
// changed, since the inline caches and compiled code know its getter by the
// version of the type. It looks at all types, for a property that is
// initialized a second time.
//
// orochi: CPython goes on with the old getter where LOAD_ATTR is specialized.
func property_getter_changed(ts *ThreadState, prop Value) {
	seen := map[*TypeObject]bool{}
	for todo := []*TypeObject{&PyBaseObject_Type}; len(todo) != 0; {
		t := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[t] {
			continue
		}
		seen[t] = true
		if d := lookup_tp_dict(ts, t); d != nil && t.TpFlags&Py_TPFLAGS_IMMUTABLETYPE == 0 {
			var pos int
			var value Value
			for PyDict_Next(valueOf(d), &pos, nil, &value) {
				if Is(value, prop) {
					PyType_Modified(ts, t)
					break
				}
			}
		}
		todo = append(todo, subclassesOf(ts, t)...)
	}
}

// property_init_impl initializes the property self.
func property_init_impl(ts *ThreadState, self *propertyobject, fget, fset, fdel, doc Value) int {
	if Is(fget, Py_None) {
		fget = NULL
	}
	if Is(fset, Py_None) {
		fset = NULL
	}
	if Is(fdel, Py_None) {
		fdel = NULL
	}

	if !self.propGet.IsNULL() && !Is(self.propGet, fget) {
		property_getter_changed(ts, valueOf(self))
	}
	self.propGet = fget
	self.propSet = fset
	self.propDel = fdel
	self.propDoc = NULL
	self.propName = NULL

	self.getterDoc = false
	var prop_doc Value

	if !doc.IsNULL() && !Is(doc, Py_None) {
		prop_doc = doc
	} else if !fget.IsNULL() {
		/* if no docstring given and the getter has one, use that one */
		rc := PyObject_GetOptionalAttr(ts, fget, _Py_ID.__doc__.value(), &prop_doc)
		if rc < 0 {
			return rc
		}
		if Is(prop_doc, Py_None) {
			prop_doc = NULL
		}
		if !prop_doc.IsNULL() {
			self.getterDoc = true
		}
	}

	/* At this point `prop_doc` is either NULL or
	   a non-None object with incremented ref counter */

	if Py_IS_TYPE(valueOf(self), &PyProperty_Type) {
		self.propDoc = prop_doc
	} else {
		/* If this is a property subclass, put __doc__ in the dict
		   or designated slot of the subclass instance instead, otherwise
		   it gets shadowed by __doc__ in the class's dict. */

		if prop_doc.IsNULL() {
			prop_doc = Py_None
		}
		err := PyObject_SetAttr(ts,
			valueOf(self), _Py_ID.__doc__.value(), prop_doc)
		if err < 0 {
			if !self.getterDoc &&
				PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
				PyErr_Clear(ts)
				// https://github.com/python/cpython/issues/98963#issuecomment-1574413319
				// Python silently dropped this doc assignment through 3.11.
				// We preserve that behavior for backwards compatibility.
				//
				// If we ever want to deprecate this behavior, only raise a
				// warning or error when proc_doc is not None so that
				// property without a specific doc= still works.
				return 0
			} else {
				return -1
			}
		}
	}

	return 0
}

// property_get__name__ is property.__name__.
func property_get__name__(ts *ThreadState, op Value, closure any) Value {
	prop := _propertyobject_CAST(op)
	var name Value
	if property_name(ts, prop, &name) < 0 {
		return NULL
	}
	if name.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError,
			"'property' object has no attribute '__name__'")
	}
	return name
}

// property_set__name__ sets or (value NULL) deletes property.__name__.
func property_set__name__(ts *ThreadState, op, value Value, closure any) int {
	prop := _propertyobject_CAST(op)
	prop.propName = value
	return 0
}

// property_get___isabstractmethod__ is property.__isabstractmethod__:
// whether one of its functions is abstract.
func property_get___isabstractmethod__(ts *ThreadState, op Value, closure any) Value {
	prop := _propertyobject_CAST(op)
	res := _PyObject_IsAbstract(ts, prop.propGet)
	if res == -1 {
		return NULL
	} else if res != 0 {
		return Py_True
	}

	res = _PyObject_IsAbstract(ts, prop.propSet)
	if res == -1 {
		return NULL
	} else if res != 0 {
		return Py_True
	}

	res = _PyObject_IsAbstract(ts, prop.propDel)
	if res == -1 {
		return NULL
	} else if res != 0 {
		return Py_True
	}
	return Py_False
}

var property_getsetlist = []PyGetSetDef{
	{Name: "__name__", Get: property_get__name__, Set: property_set__name__},
	{Name: "__isabstractmethod__", Get: property_get___isabstractmethod__},
}

var dictProxy_slots = TypeSlots{
	PyNumberMethods:   mappingproxy_as_number,
	PySequenceMethods: mappingproxy_as_sequence,
	PyMappingMethods:  mappingproxy_as_mapping,
}

func init() {
	PyDictProxy_Type = TypeObject{
		TpName:      "mappingproxy",
		TpBasicsize: 24, // sizeof(mappingproxyobject)
		TpRepr:      mappingproxy_repr,
		TypeSlots:   &dictProxy_slots,
		TpHash:      mappingproxy_hash,
		TpStr:       mappingproxy_str,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_MAPPING,
		TpDoc:         mappingproxy_new__doc__,
		TpRichcompare: mappingproxy_richcompare,
		TpIter:        mappingproxy_getiter,
		TpMethods:     mappingproxy_methods,
		TpNew:         mappingproxy_new,
		layout:        layoutOf[mappingproxyobject](0),
	}
	registerStaticType(&PyDictProxy_Type)

	PyProperty_Type = TypeObject{
		TpName:      "property",
		TpBasicsize: 64, // sizeof(propertyobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_BASETYPE,
		TpDoc:      property_init__doc__,
		TpMethods:  property_methods,
		TpMembers:  property_members,
		TpGetset:   property_getsetlist,
		TpDescrGet: property_descr_get,
		TpDescrSet: property_descr_set,
		TpInit:     property_init,
		TpNew:      PyType_GenericNew,
		layout:     layoutOf[propertyobject](0),
	}
	registerStaticType(&PyProperty_Type)
}
