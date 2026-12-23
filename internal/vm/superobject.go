// Translates the cooperative super of Objects/typeobject.c of CPython
// 3.15.3.

package vm

import (
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// superobject is a super object.
type superobject struct {
	Object
	typ     *TypeObject
	obj     Value
	objType *TypeObject
}

// PySuper_Type is the type of super objects.
var PySuper_Type TypeObject

// asSuper returns the super object op refers to.
func asSuper(op Value) *superobject { return cast[superobject](op.O) }

// typeOrNone returns t as a Value, or None when t is nil (a NULL member
// reads as None).
func typeOrNone(t *TypeObject) Value {
	if t == nil {
		return Py_None
	}
	return typeValue(t)
}

// super_repr is repr(super).
func super_repr(ts *ThreadState, self Value) Value {
	su := asSuper(self)
	typeName := "NULL"
	if su.typ != nil {
		typeName = su.typ.TpName
	}
	if su.objType != nil {
		return PyUnicode_FromFormat(ts, "<super: <class '%s'>, <%s object>>", typeName, su.objType.TpName)
	}
	return PyUnicode_FromFormat(ts, "<super: <class '%s'>, NULL>", typeName)
}

// _super_lookup_descr does a super lookup without executing descriptors or
// falling back to getattr on the super object itself.
//
// May return NULL with or without an exception set, like
// PyDict_GetItemWithError.
func _super_lookup_descr(ts *ThreadState, suType, suObjType *TypeObject, name Value) Value {
	mro := lookup_tp_mro(suObjType)
	if mro == nil {
		return NULL
	}
	// orochi: mro is the tuple itself; replacing su_obj_type's tp_mro
	// during the lookup leaves this one alone, as the strong reference does
	// in C.
	n := len(mro.ObItem)
	// No need to check the last one: it's gonna be skipped anyway.
	i := 0
	for ; i+1 < n; i++ {
		if Is(typeValue(suType), mro.ObItem[i]) {
			break
		}
	}
	i++ // skip su->type (if any)
	if i >= n {
		return NULL
	}
	for ; i < n; i++ {
		obj := mro.ObItem[i]
		dict := lookup_tp_dict(ts, asType(obj))
		var res Value
		if PyDict_GetItemRef(ts, dict.value(), name, &res) != 0 {
			// found or error
			return res
		}
	}
	return NULL
}

// do_super_lookup looks name up past suType in the MRO of suObjType. If
// method is not nil, we are looking for a method descriptor, and setting
// *method = 1 means we found one.
func do_super_lookup(ts *ThreadState, su *superobject, suType *TypeObject, suObj Value, suObjType *TypeObject, name Value, method *int, suppress bool) Value {
	if suObjType != nil {
		res := _super_lookup_descr(ts, suType, suObjType, name)
		if !res.IsNULL() {
			return super_bind_descr(ts, res, suObj, suObjType, method)
		} else if PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if su == nil {
		suv := PyObject_Vectorcall(ts, typeValue(&PySuper_Type), []Value{typeValue(suType), suObj}, nil)
		if suv.IsNULL() {
			return NULL
		}
		su = asSuper(suv)
	}
	return _PyObject_GenericGetAttrWithDict(ts, valueOf(su), asStr(name), nil, suppress)
}

// super_bind_descr is the end of do_super_lookup for res, which
// _super_lookup_descr found.
func super_bind_descr(ts *ThreadState, res, suObj Value, suObjType *TypeObject, method *int) Value {
	if method != nil && _PyType_HasFeature(Py_TYPE(res), Py_TPFLAGS_METHOD_DESCRIPTOR) {
		*method = 1
	} else if f := Py_TYPE(res).TpDescrGet; f != nil {
		// Only pass 'obj' param if this is instance-mode super
		// (See SF ID #743627)
		obj := suObj
		if Is(suObj, typeValue(suObjType)) {
			obj = NULL
		}
		res = f(ts, res, obj, typeValue(suObjType))
	}
	return res
}

// super_getattro is the tp_getattro of super.
func super_getattro(ts *ThreadState, self Value, name *StrObject) Value {
	return super_getattro_impl(ts, self, name, false)
}

// super_getattro_impl is super_getattro. orochi: with suppress, an attribute
// that neither the classes nor the super object have is NULL without an
// exception, for PyObject_GetOptionalAttr.
func super_getattro_impl(ts *ThreadState, self Value, name *StrObject, suppress bool) Value {
	su := asSuper(self)
	// We want __class__ to return the class of the super object (i.e.
	// super, or a subclass), not the class of su->obj.
	if PyUnicode_GET_LENGTH(name) == 9 && _PyUnicode_Equal(name, _Py_ID.__class__) {
		return _PyObject_GenericGetAttrWithDict(ts, self, name, nil, suppress)
	}
	return do_super_lookup(ts, su, su.typ, su.obj, su.objType, name.value(), nil, suppress)
}

// supercheck checks that a super() call makes sense and returns a type.
//
// obj can be a class, or an instance of one:
//
//   - If it is a class, it must be a subclass of 'type'. This case is
//     used for class methods; the return value is obj.
//
//   - If it is an instance, it must be an instance of 'type'. This is the
//     normal case; the return value is obj.__class__.
//
// But... when obj is an instance, we want to allow for the case where
// Py_TYPE(obj) is not a subclass of type, but obj.__class__ is! This will
// allow using super() with a proxy for obj.
func supercheck(ts *ThreadState, t *TypeObject, obj Value) *TypeObject {
	// Check for first bullet above (special case)
	if PyType_Check(obj) && PyType_IsSubtype(asType(obj), t) {
		return asType(obj)
	}
	// Normal case
	if PyType_IsSubtype(Py_TYPE(obj), t) {
		return Py_TYPE(obj)
	}
	// Try the slow way
	var classAttr Value
	if PyObject_GetOptionalAttr(ts, obj, _Py_ID.__class__.value(), &classAttr) < 0 {
		return nil
	}
	if !classAttr.IsNULL() && PyType_Check(classAttr) && asType(classAttr) != Py_TYPE(obj) {
		if PyType_IsSubtype(asType(classAttr), t) {
			return asType(classAttr)
		}
	}
	var typeOrInstance, objStr string
	if PyType_Check(obj) {
		typeOrInstance = "type"
		objStr = asType(obj).TpName
	} else {
		typeOrInstance = "instance of"
		objStr = Py_TYPE(obj).TpName
	}
	PyErr_Format(ts, PyExc_TypeError,
		"super(type, obj): obj (%s %.200s) is not an instance or subtype of type (%.200s).",
		typeOrInstance, objStr, t.TpName)
	return nil
}

// _PySuper_Lookup is super(suType, suObj).name, for LOAD_SUPER_ATTR.
func _PySuper_Lookup(ts *ThreadState, suType *TypeObject, suObj, name Value, method *int) Value {
	suObjType := supercheck(ts, suType, suObj)
	if suObjType == nil {
		return NULL
	}
	return do_super_lookup(ts, nil, suType, suObj, suObjType, name, method, false)
}

// superLookupCached is _PySuper_Lookup for the LOAD_SUPER_ATTR at pc of code,
// which remembers what the classes of a few objects gave it.
func superLookupCached(ts *ThreadState, code *PyCodeObject, pc int, suType *TypeObject, suObj, name Value, method *int) Value {
	c, key, kind := cacheAt(code, pc), Py_TYPE(suObj), cacheSuperInstance
	if key.TpFlags&Py_TPFLAGS_TYPE_SUBCLASS != 0 {
		key, kind = asType(suObj), cacheSuperType
	}
	for e, i := c, 0; ; i++ {
		if e.kind == kind && e.entry.is(unsafe.Pointer(suType)) && attrCacheTypeValid(e, key) {
			return super_bind_descr(ts, e.value.get(), suObj, key, method)
		}
		if !c.polymorphic || i == len(c.poly().entries) {
			break
		}
		e = &c.poly().entries[i]
	}

	suObjType := supercheck(ts, suType, suObj)
	if suObjType == nil {
		return NULL
	}
	// The key is another type for a type whose super() goes on in its
	// metatype, and for an object whose __class__ is not its type.
	if suObjType != key || !attrCacheMayFill(c) || !assign_version_tag(ts, key) {
		return do_super_lookup(ts, nil, suType, suObj, suObjType, name, method, false)
	}
	version := key.TpVersionTag
	res := _super_lookup_descr(ts, suType, key, name)
	if res.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return do_super_lookup(ts, nil, suType, suObj, suObjType, name, method, false)
	}
	if key.TpVersionTag == version {
		e := c
		if c.kind != cacheEmpty && !(c.entry.is(unsafe.Pointer(suType)) && cacheOwnerIs(c, key)) {
			if !c.polymorphic {
				c.makePolymorphic()
			}
			e = &c.poly().entries[int(c.backoffShift)%len(c.poly().entries)]
			for i := range c.poly().entries {
				if c.poly().entries[i].kind == cacheEmpty {
					e = &c.poly().entries[i]
					break
				}
			}
		}
		noteAttrCacheFill(c)
		e.publishBorrowed(unsafe.Pointer(key), unsafe.Pointer(suType), res)
		e.version = version
		e.kind = kind
		// The condition of loadSuperAttr for a method that is not bound. The
		// version guards the TpGetattro of key too: a __getattr__ that the class
		// gets or loses changes both.
		e.index = int32(b2i(kind == cacheSuperInstance && (Py_IS_TYPE(res, &PyFunction_Type) ||
			_PyType_HasFeature(Py_TYPE(res), Py_TPFLAGS_METHOD_DESCRIPTOR) && isFunc(key.TpGetattro, PyObject_GenericGetAttr))))
	}
	return super_bind_descr(ts, res, suObj, key, method)
}

// loadSuperAttr is LOAD_SUPER_ATTR: in.A gets super(class, obj).name, and,
// for a method, in.A+1 gets the object, or NULL for an attribute that is
// not a method. B is the global super, B+1 the class and B+2 the object of
// both forms of super(). It reports false for an exception.
//
// It is out of the loop of the interpreter, whose frame it keeps small.
//
//go:noinline
func loadSuperAttr(ts *ThreadState, code *PyCodeObject, regs []Value, in *bytecode.Instr, pc int) bool {
	if ts.monitoringActive {
		if handled, ok := monitoringLoadSuperAttr(ts, code, regs, in); handled {
			return ok
		}
	}
	a, b, flags := in.A, in.B, in.Flags
	name := code.coNames.ObItem[in.C]
	globalSuper := regs[b]
	// LOAD_SUPER_ATTR_ATTR and LOAD_SUPER_ATTR_METHOD: CPython specializes
	// the instruction for a global super that is the builtin type and a
	// class that is a type, and takes the attribute from _PySuper_Lookup,
	// without the super object and, for a method, without its bound method.
	// A super() without arguments takes the first argument of the function:
	// orochi's frames hold a cell there when a closure captures it, and a
	// function without positional parameters has no such argument; they,
	// and any operands that do not qualify, make the general call below,
	// which also raises the errors.
	if Is(globalSuper, typeValue(&PySuper_Type)) &&
		(flags&2 != 0 || code.coArgcount != 0 && code.coLocalspluskinds[0]&CO_FAST_CELL == 0) {
		class, self := regs[b+1], regs[b+2]
		if !class.IsNULL() && !self.IsNULL() && PyType_Check(class) {
			var method int
			var methodP *int
			// orochi: C asks for a method without its bound method only if
			// tp_getattro of self's type is PyObject_GenericGetAttr, which
			// it is not for a type and for an instance of a class with
			// __getattr__. For the instance the call of a function is the
			// same without the bound method, which would cost an
			// allocation. (For a type, do_super_lookup may bind to NULL.)
			if flags&1 != 0 && !PyType_Check(self) {
				methodP = &method
			}
			res := superLookupCached(ts, code, pc, asType(class), self, name, methodP)
			if method != 0 && !Py_IS_TYPE(res, &PyFunction_Type) &&
				!isFunc(Py_TYPE(self).TpGetattro, PyObject_GenericGetAttr) {
				// Any other method is bound: that raises its own error for
				// a self of the wrong type.
				method = 0
				res = _PySuper_Lookup(ts, asType(class), self, name, nil)
			}
			if res.IsNULL() {
				return false
			}
			regs[a] = res
			if flags&1 != 0 {
				if method != 0 {
					regs[a+1] = self
				} else {
					regs[a+1] = NULL
				}
			}
			return true
		}
	}
	nargs := int32(0)
	if flags&2 != 0 {
		nargs = 2
	}
	super := PyObject_Vectorcall(ts, globalSuper, regs[b+1:b+1+nargs], nil)
	if super.IsNULL() {
		return false
	}
	if flags&1 != 0 {
		// _LOAD_SUPER_ATTR_METHOD's effect without its specialization: a
		// method of the super object
		var meth Value
		isMeth := _PyObject_GetMethod(ts, super, asStr(name), &meth)
		if meth.IsNULL() {
			return false
		}
		regs[a] = meth
		if isMeth != 0 {
			regs[a+1] = super
		} else {
			regs[a+1] = NULL
		}
		return true
	}
	attr := PyObject_GetAttr(ts, super, name)
	if attr.IsNULL() {
		return false
	}
	regs[a] = attr
	return true
}

// super_descr_get is the tp_descr_get of super.
func super_descr_get(ts *ThreadState, self, obj, typ Value) Value {
	su := asSuper(self)
	if obj.IsNULL() || Is(obj, Py_None) || !su.obj.IsNULL() {
		// Not binding to an object, or already bound
		return self
	}
	if !Py_IS_TYPE(self, &PySuper_Type) {
		// If su is an instance of a (strict) subclass of super, call its
		// type
		return PyObject_CallFunctionObjArgs(ts, typeValue(Py_TYPE(self)), typeOrNone(su.typ), obj)
	}
	// Inline the common case
	if su.typ == nil {
		// orochi: super.__new__(super) without __init__, where C reads
		// through a null pointer.
		PyErr_SetString(ts, PyExc_RuntimeError, "super.__get__(): the super object is not initialized")
		return NULL
	}
	objType := supercheck(ts, su.typ, obj)
	if objType == nil {
		return NULL
	}
	newv := PySuper_Type.TpNew(ts, &PySuper_Type, nil, nil)
	if newv.IsNULL() {
		return NULL
	}
	newobj := asSuper(newv)
	newobj.typ = su.typ
	newobj.obj = obj
	newobj.objType = objType
	return newv
}

// super_init_without_args fills in the type and the object of super()
// from __class__ and the first local variable of the frame cframe.
func super_init_without_args(ts *ThreadState, cframe *_PyInterpreterFrame, typeP **TypeObject, objP *Value) int {
	co := _PyFrame_GetCode(cframe)
	if co.coArgcount == 0 {
		PyErr_SetString(ts, PyExc_RuntimeError, "super(): no arguments")
		return -1
	}
	firstarg := cframe.localsplus[0]
	if firstarg.IsNULL() {
		PyErr_SetString(ts, PyExc_RuntimeError, "super(): arg[0] deleted")
		return -1
	}
	// The first argument might be a cell.
	// orochi: a comprehension with a variable of the same name has the value of
	// that variable in the slot, which C takes for a cell. It is the first
	// argument then, as it is when no closure captures the argument, but for a
	// cell object, of which this takes the content, as C does.
	if _PyLocals_GetKind(co.coLocalspluskinds, 0)&CO_FAST_CELL != 0 && _PyInterpreterFrame_LASTI(cframe) >= 0 && PyCell_Check(firstarg) {
		// orochi: CPython's frame keeps the argument in its slot until
		// MAKE_CELL turns it into a cell; orochi's frames make the cells
		// before the first instruction, so the slot holds the cell.
		firstarg = PyCell_GetRef(asCell(firstarg))
		if firstarg.IsNULL() {
			PyErr_SetString(ts, PyExc_RuntimeError, "super(): arg[0] deleted")
			return -1
		}
	}
	// Look for __class__ in the free vars.
	var t *TypeObject
	for i := PyUnstable_Code_GetFirstFree(co); i < co.coNlocalsplus; i++ {
		name := asStr(co.coLocalsplusnames.ObItem[i])
		if _PyUnicode_Equal(name, _Py_ID.__class__) {
			cell := cframe.localsplus[i]
			if cell.IsNULL() || !PyCell_Check(cell) {
				PyErr_SetString(ts, PyExc_RuntimeError, "super(): bad __class__ cell")
				return -1
			}
			tv := PyCell_GetRef(asCell(cell))
			if tv.IsNULL() {
				PyErr_SetString(ts, PyExc_RuntimeError, "super(): empty __class__ cell")
				return -1
			}
			if !PyType_Check(tv) {
				PyErr_Format(ts, PyExc_RuntimeError, "super(): __class__ is not a type (%s)", Py_TYPE(tv).TpName)
				return -1
			}
			t = asType(tv)
			break
		}
	}
	if t == nil {
		PyErr_SetString(ts, PyExc_RuntimeError, "super(): __class__ cell not found")
		return -1
	}
	*typeP = t
	*objP = firstarg
	return 0
}

// super_init is super.__init__.
func super_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	var typ, obj Value
	if !_PyArg_NoKeywords(ts, "super", kwds) {
		return -1
	}
	if !PyArg_ParseTuple(ts, args, "|O!O:super", &PyType_Type, &typ, &obj) {
		return -1
	}
	var t *TypeObject
	if !typ.IsNULL() {
		t = asType(typ)
	}
	if super_init_impl(ts, self, t, obj) < 0 {
		return -1
	}
	return 0
}

// super_init_impl sets up the super object self.
func super_init_impl(ts *ThreadState, self Value, t *TypeObject, obj Value) int {
	su := asSuper(self)
	var objType *TypeObject
	if t == nil {
		// Call super(), without args -- fill in from __class__ and first
		// local variable on the stack.
		frame := _PyThreadState_GetFrame(ts)
		if frame == nil {
			PyErr_SetString(ts, PyExc_RuntimeError, "super(): no current frame")
			return -1
		}
		if super_init_without_args(ts, frame, &t, &obj) < 0 {
			return -1
		}
	}
	if Is(obj, Py_None) {
		obj = NULL
	}
	if !obj.IsNULL() {
		objType = supercheck(ts, t, obj)
		if objType == nil {
			return -1
		}
	}
	su.typ = t
	su.obj = obj
	su.objType = objType
	return 0
}

const super_doc = "super() -> same as super(__class__, <first argument>)\n" +
	"super(type) -> unbound super object\n" +
	"super(type, obj) -> bound super object; requires isinstance(obj, type)\n" +
	"super(type, type2) -> bound super object; requires\n" +
	"    issubclass(type2, type)\n" +
	"Typical use to call a cooperative superclass method:\n" +
	"class C(B):\n" +
	"    def meth(self, arg):\n" +
	"        super().meth(arg)\n" +
	"This works for class methods too:\n" +
	"class C(B):\n" +
	"    @classmethod\n" +
	"    def cmeth(cls, arg):\n" +
	"        super().cmeth(arg)\n"

// super_vectorcall is the vectorcall of super.
func super_vectorcall(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	if !_PyArg_NoKwnames(ts, "super", kwnames) {
		return NULL
	}
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "super()", nargs, 0, 2) {
		return NULL
	}
	var t *TypeObject
	var obj Value
	selfType := asType(self)
	su := PyType_GenericAlloc(ts, selfType, 0)
	if su.IsNULL() {
		return NULL
	}
	// 1 or 2 argument form super().
	if nargs != 0 {
		arg0 := args[0]
		if !PyType_Check(arg0) {
			return PyErr_Format(ts, PyExc_TypeError, "super() argument 1 must be a type, not %.200s", Py_TYPE(arg0).TpName)
		}
		t = asType(arg0)
	}
	if nargs == 2 {
		obj = args[1]
	}
	if super_init_impl(ts, su, t, obj) < 0 {
		return NULL
	}
	return su
}

func init() {
	PySuper_Type = TypeObject{
		TpName:      "super",
		TpBasicsize: 40,
		TpRepr:      super_repr,
		TpGetattro:  super_getattro,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE,
		TpDoc:       super_doc,
		TpMembers: []PyMemberDef{
			memberDoc(readonlyValueMember("__thisclass__", func(su *superobject) Value { return typeOrNone(su.typ) }),
				"the class invoking super()"),
			memberDoc(readonlyValueMember("__self__", func(su *superobject) Value {
				if su.obj.IsNULL() {
					return Py_None
				}
				return su.obj
			}), "the instance invoking super(); may be None"),
			memberDoc(readonlyValueMember("__self_class__", func(su *superobject) Value { return typeOrNone(su.objType) }),
				"the type of the instance invoking super(); may be None"),
		},
		TpDescrGet:   super_descr_get,
		TpInit:       super_init,
		TpNew:        PyType_GenericNew,
		TpVectorcall: super_vectorcall,
		layout:       layoutOf[superobject](0),
	}
	registerStaticType(&PySuper_Type)
}
