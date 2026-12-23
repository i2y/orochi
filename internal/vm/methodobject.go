// Translates Include/methodobject.h and the core of Objects/methodobject.c
// of CPython 3.15.3: functions written in Go (builtin_function_or_method).

package vm

import (
	"fmt"
	"unsafe"
)

// PyMethodDef describes a function written in Go: a module function or a
// method of a type.
type PyMethodDef struct {
	MlName string
	// MlMeth is the function, of the type MlFlags says:
	//   METH_NOARGS:                  func(ts *ThreadState, self Value) Value
	//   METH_O:                       func(ts *ThreadState, self, arg Value) Value
	//   METH_VARARGS:                 func(ts *ThreadState, self Value, args *TupleObject) Value
	//   METH_VARARGS | METH_KEYWORDS: func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value
	//   METH_FASTCALL:                func(ts *ThreadState, self Value, args []Value) Value
	//   METH_FASTCALL | METH_KEYWORDS: func(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value
	//   METH_METHOD | METH_FASTCALL | METH_KEYWORDS:
	//                                 func(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value
	MlMeth  any
	MlFlags int
	MlDoc   string
}

// Flags of PyMethodDef.
const (
	METH_VARARGS  = 0x0001
	METH_KEYWORDS = 0x0002
	METH_NOARGS   = 0x0004
	METH_O        = 0x0008
	METH_CLASS    = 0x0010
	METH_STATIC   = 0x0020
	METH_COEXIST  = 0x0040
	METH_FASTCALL = 0x0080
	METH_METHOD   = 0x0200
)

type (
	methNoargs     = func(ts *ThreadState, self Value) Value
	methO          = func(ts *ThreadState, self, arg Value) Value
	methVarargs    = func(ts *ThreadState, self Value, args *TupleObject) Value
	methVarargsKw  = func(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value
	methFastcall   = func(ts *ThreadState, self Value, args []Value) Value
	methFastcallKw = func(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value
	// methMethod is the function of METH_METHOD | METH_FASTCALL |
	// METH_KEYWORDS (PyCMethod): it also gets the class that defines it.
	methMethod = func(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value
)

// PyCFunctionObject is a builtin function or a method of an object bound
// to it.
type PyCFunctionObject struct {
	Object
	mMl          *PyMethodDef // Description of the C function to call
	mSelf        Value        // Passed as 'self' arg to the C func, can be NULL
	mModule      Value        // The __module__ attribute, can be anything
	mWeakreflist *weakrefList // List of weak references
	mClass       *TypeObject  // the class that defines the method (METH_METHOD), else nil
}

// PyCFunction_Type is builtin_function_or_method; PyCMethod_Type,
// builtin_method, is its subtype for the functions that get the class
// that defines them (METH_METHOD; CPython's PyCMethodObject, whose
// mm_class is mClass here).
var (
	PyCFunction_Type TypeObject
	PyCMethod_Type   TypeObject
)

// PyCFunction_Check reports whether v is a builtin function.
func PyCFunction_Check(v Value) bool { return PyType_IsSubtype(Py_TYPE(v), &PyCFunction_Type) }

// PyCMethod_New returns a builtin function for ml bound to self.
//
// orochi: every PyMethodDef is orochi's own, so the three errors that
// CPython raises as SystemError for a C extension's bad definition are bugs
// of orochi here, and panic.
func PyCMethod_New(ml *PyMethodDef, self Value, module Value, cls *TypeObject) Value {
	/* Figure out correct vectorcall function to use */
	switch ml.MlFlags & (METH_VARARGS | METH_FASTCALL | METH_NOARGS |
		METH_O | METH_KEYWORDS | METH_METHOD) {
	case METH_VARARGS, METH_VARARGS | METH_KEYWORDS, METH_FASTCALL,
		METH_FASTCALL | METH_KEYWORDS, METH_NOARGS, METH_O,
		METH_METHOD | METH_FASTCALL | METH_KEYWORDS:
	default:
		panic(fmt.Sprintf("orochi: %s() method: bad call flags", ml.MlName))
	}
	typ := &PyCFunction_Type
	if ml.MlFlags&METH_METHOD != 0 {
		if cls == nil {
			panic("orochi: attempting to create PyCMethod with a METH_METHOD flag but no class")
		}
		typ = &PyCMethod_Type
	} else if cls != nil {
		panic("orochi: attempting to create PyCFunction with class but no METH_METHOD flag")
	}
	op := &PyCFunctionObject{Object: Object{ObType: typ}, mMl: ml, mSelf: self, mModule: module, mClass: cls}
	return valueOf(op)
}

// PyCFunction_NewEx returns a builtin function for ml bound to self.
func PyCFunction_NewEx(ml *PyMethodDef, self Value, module Value) Value {
	return PyCMethod_New(ml, self, module, nil)
}

// cfunction_vectorcall calls a builtin function.
//
// orochi: one function for CPython's cfunction_vectorcall_FASTCALL,
// _FASTCALL_KEYWORDS, _FASTCALL_KEYWORDS_METHOD, _NOARGS and _O, and
// cfunction_call (METH_VARARGS), which CPython chooses among when it makes
// the function object.
func cfunction_vectorcall(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	f := cast[PyCFunctionObject](callable.O)
	return callMethodDefClass(ts, f.mMl, f.mSelf, f.mClass, callable, args, kwnames)
}

// cfunction_call calls a METH_VARARGS | METH_KEYWORDS function with the
// tuple and the dict of a call (_PyObject_Call).
func cfunction_call(ts *ThreadState, func_ Value, args *TupleObject, kwargs *DictObject) Value {
	f := cast[PyCFunctionObject](func_.O)
	return f.mMl.MlMeth.(methVarargsKw)(ts, PyCFunction_GET_SELF(func_), args, kwargs)
}

// callMethodDef calls the function of ml with self and the arguments.
// callable is the object called, for messages.
func callMethodDef(ts *ThreadState, ml *PyMethodDef, self, callable Value, args []Value, kwnames *TupleObject) Value {
	return callMethodDefClass(ts, ml, self, nil, callable, args, kwnames)
}

// callMethodDefClass is callMethodDef for a function that may get the
// class that defines it, cls (METH_METHOD). A static method gets NULL as its
// self, whatever self is.
func callMethodDefClass(ts *ThreadState, ml *PyMethodDef, self Value, cls *TypeObject, callable Value, args []Value, kwnames *TupleObject) Value {
	if _Py_EnterRecursiveCallTstate(ts, " while calling a Python object") != 0 {
		return NULL
	}
	defer _Py_LeaveRecursiveCallTstate(ts)
	nkw := 0
	if kwnames != nil {
		nkw = len(kwnames.ObItem)
	}
	nargs := len(args) - nkw
	flags := ml.MlFlags & (METH_VARARGS | METH_FASTCALL | METH_NOARGS | METH_O | METH_KEYWORDS | METH_METHOD | METH_STATIC)
call:
	switch flags {
	case METH_NOARGS:
		if nkw > 0 {
			return cfunctionNoKwargs(ts, callable)
		}
		if nargs != 0 {
			return funcstrError(ts, callable, "%U takes no arguments (%zd given)", nargs)
		}
		return ml.MlMeth.(methNoargs)(ts, self)
	case METH_O:
		if nkw > 0 {
			return cfunctionNoKwargs(ts, callable)
		}
		if nargs != 1 {
			return funcstrError(ts, callable, "%U takes exactly one argument (%zd given)", nargs)
		}
		return ml.MlMeth.(methO)(ts, self, args[0])
	case METH_FASTCALL:
		if nkw > 0 {
			return cfunctionNoKwargs(ts, callable)
		}
		return ml.MlMeth.(methFastcall)(ts, self, args)
	case METH_FASTCALL | METH_KEYWORDS:
		return ml.MlMeth.(methFastcallKw)(ts, self, args, kwnames)
	case METH_METHOD | METH_FASTCALL | METH_KEYWORDS:
		return ml.MlMeth.(methMethod)(ts, self, cls, args, kwnames)
	case METH_VARARGS:
		// cfunction_call: a METH_VARARGS function has no vectorcall, and
		// its message names ml_name alone (cfunction_check_kwargs, of the
		// other kinds, names _PyObject_FunctionStr).
		if nkw > 0 {
			PyErr_Format(ts, PyExc_TypeError,
				"%.200s() takes no keyword arguments",
				ml.MlName)
			return NULL
		}
		return ml.MlMeth.(methVarargs)(ts, self, _PyTuple_FromArray(args))
	case METH_VARARGS | METH_KEYWORDS:
		argstuple := _PyTuple_FromArray(args[:nargs])
		var kwdict *DictObject
		if nkw > 0 {
			kwdict = _PyStack_AsDict(ts, args[nargs:], kwnames)
		}
		return ml.MlMeth.(methVarargsKw)(ts, self, argstuple, kwdict)
	}
	if flags&METH_STATIC != 0 {
		// PyCFunction_GET_SELF. The switch has no case for the flag, so that
		// the other calls have no test for it.
		self = NULL
		flags &^= METH_STATIC
		goto call
	}
	PyErr_SetString(ts, PyExc_SystemError, "Bad call flags for builtin function")
	return NULL
}

// cfunctionNoKwargs raises the TypeError of keyword arguments given to a
// function that takes none.
func cfunctionNoKwargs(ts *ThreadState, callable Value) Value {
	return funcstrError(ts, callable, "%U takes no keyword arguments")
}

// funcstrError raises a TypeError whose message starts with
// _PyObject_FunctionStr(callable).
func funcstrError(ts *ThreadState, callable Value, format string, args ...any) Value {
	funcstr := _PyObject_FunctionStr(ts, callable)
	if funcstr.IsNULL() {
		return NULL
	}
	return PyErr_Format(ts, PyExc_TypeError, format, append([]any{funcstr}, args...)...)
}

// _PyStack_AsDict returns the dict of the keyword arguments values named by
// kwnames.
func _PyStack_AsDict(ts *ThreadState, values []Value, kwnames *TupleObject) *DictObject {
	if kwdict := dictFromStrs(kwnames.ObItem, values, 1, len(kwnames.ObItem)); kwdict != nil {
		return kwdict
	}
	kwdict := newDict()
	for i, key := range kwnames.ObItem {
		if PyDict_SetItem(ts, kwdict.value(), key, values[i]) < 0 {
			return nil
		}
	}
	return kwdict
}

// meth_repr is repr(builtin function).
func meth_repr(ts *ThreadState, self Value) Value {
	m := cast[PyCFunctionObject](self.O)
	if m.mSelf.IsNULL() || PyModule_Check(m.mSelf) {
		return PyUnicode_FromFormat(ts, "<built-in function %s>", m.mMl.MlName)
	}
	return PyUnicode_FromFormat(ts, "<built-in method %s of %s object at %p>",
		m.mMl.MlName, Py_TYPE(m.mSelf).TpName, m.mSelf)
}

// meth_get__name__ is __name__ of a builtin function.
func meth_get__name__(ts *ThreadState, self Value, closure any) Value {
	return PyUnicode_FromString(cast[PyCFunctionObject](self.O).mMl.MlName)
}

// meth_get__qualname__ is __qualname__ of a builtin function: the name, or
// the qualified name of self's type (or of self, a type) and the name.
func meth_get__qualname__(ts *ThreadState, self Value, closure any) Value {
	m := cast[PyCFunctionObject](self.O)
	if m.mSelf.IsNULL() || PyModule_Check(m.mSelf) {
		return PyUnicode_FromString(m.mMl.MlName)
	}
	var typ Value
	if PyType_Check(m.mSelf) {
		typ = m.mSelf
	} else {
		typ = typeValue(Py_TYPE(m.mSelf))
	}
	typeQualname := PyObject_GetAttr(ts, typ, _Py_ID.__qualname__.value())
	if typeQualname.IsNULL() {
		return NULL
	}
	if !PyUnicode_Check(typeQualname) {
		PyErr_SetString(ts, PyExc_TypeError, "<method>.__class__.__qualname__ is not a unicode object")
		return NULL
	}
	return PyUnicode_FromFormat(ts, "%S.%s", typeQualname, m.mMl.MlName)
}

// meth_get__self__ is __self__ of a builtin function.
func meth_get__self__(ts *ThreadState, self Value, closure any) Value {
	var s Value

	s = PyCFunction_GET_SELF(self)
	if s.IsNULL() {
		s = Py_None
	}
	return s
}

// PyCFunction_GET_SELF returns the self of the builtin function f, which
// is NULL for a static method (METH_STATIC), whose m_self is its type.
func PyCFunction_GET_SELF(f Value) Value {
	fn := cast[PyCFunctionObject](f.O)
	if fn.mMl.MlFlags&METH_STATIC != 0 {
		return NULL
	}
	return fn.mSelf
}

// meth_get__doc__ is __doc__ of a builtin function.
func meth_get__doc__(ts *ThreadState, self Value, closure any) Value {
	m := cast[PyCFunctionObject](self.O)
	return _PyType_GetDocFromInternalDoc(m.mMl.MlName, m.mMl.MlDoc)
}

// meth_get__text_signature__ is __text_signature__ of a builtin function.
func meth_get__text_signature__(ts *ThreadState, self Value, closure any) Value {
	m := cast[PyCFunctionObject](self.O)
	return _PyType_GetTextSignatureFromInternalDoc(m.mMl.MlName, m.mMl.MlDoc, m.mMl.MlFlags)
}

// meth_richcompare compares builtin functions: equal when they are the
// same function bound to the same object.
func meth_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if (op != Py_EQ && op != Py_NE) || !PyCFunction_Check(self) || !PyCFunction_Check(other) {
		return Py_NotImplemented
	}
	a, b := cast[PyCFunctionObject](self.O), cast[PyCFunctionObject](other.O)
	eq := Is(a.mSelf, b.mSelf)
	if eq {
		eq = a.mMl == b.mMl
	}
	if op == Py_EQ {
		return PyBool_FromLong(eq)
	}
	return PyBool_FromLong(!eq)
}

// meth_hash is hash(builtin function).
func meth_hash(ts *ThreadState, self Value) Py_hash_t {
	a := cast[PyCFunctionObject](self.O)
	x := _Py_HashPointer(unsafe.Pointer(a.mSelf.O))
	y := _Py_HashPointer(unsafe.Pointer(a.mMl))
	x ^= y
	if x == -1 {
		x = -2
	}
	return x
}

// meth_reduce is __reduce__ of a builtin function.
func meth_reduce(ts *ThreadState, self Value) Value {
	m := cast[PyCFunctionObject](self.O)
	if m.mSelf.IsNULL() || PyModule_Check(m.mSelf) {
		return PyUnicode_FromString(m.mMl.MlName)
	}
	getattr := _PyEval_GetBuiltin(ts, _Py_ID.getattr)
	if getattr.IsNULL() {
		return NULL
	}
	return PyTuple_Pack(getattr, PyTuple_Pack(m.mSelf, PyUnicode_FromString(m.mMl.MlName)))
}

func init() {
	PyCFunction_Type = TypeObject{
		holdsExport:   true,
		TpName:        "builtin_function_or_method",
		TpBasicsize:   56, // sizeof(PyCFunctionObject)
		TpRepr:        meth_repr,
		TpHash:        meth_hash,
		TpCall:        cfunction_vectorcall,
		TpGetattro:    PyObject_GenericGetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_HAVE_VECTORCALL,
		TpRichcompare: meth_richcompare,
		// offsetof(PyCFunctionObject, m_weakreflist)
		TpWeaklistoffset: 40,
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(meth_reduce), MlFlags: METH_NOARGS},
		},
		TpMembers: []PyMemberDef{
			objectMember[PyCFunctionObject]("__module__", func(m *PyCFunctionObject) *Value { return &m.mModule }, ""),
		},
		TpGetset: []PyGetSetDef{
			{Name: "__doc__", Get: meth_get__doc__},
			{Name: "__name__", Get: meth_get__name__},
			{Name: "__qualname__", Get: meth_get__qualname__},
			{Name: "__self__", Get: meth_get__self__},
			{Name: "__text_signature__", Get: meth_get__text_signature__},
		},
		layout: layoutOfWeak(0, func(o *PyCFunctionObject) **weakrefList { return &o.mWeakreflist }),
	}
	registerStaticType(&PyCFunction_Type)

	PyCMethod_Type = TypeObject{
		holdsExport: true,
		TpName:      "builtin_method",
		TpBasicsize: 64, // sizeof(PyCMethodObject)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpBase:      &PyCFunction_Type,
	}
	registerStaticType(&PyCMethod_Type)
}
