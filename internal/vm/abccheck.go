// The checks of abc.ABCMeta when the answer is in the caches of the class.
//
// orochi: isinstance(x, ABC) and issubclass(C, ABC) call the Python functions
// ABCMeta.__instancecheck__ and __subclasscheck__, which call _abc. A call of a
// Python function from Go runs an evaluation of its own, which costs several
// times what the check does. Where the function is that of the frozen module
// abc and an answer from a cache of the class has no effect that a program can
// see, the answer is found here. In every other case, also when the check would
// raise, the caller calls the function, and it does so always while a tool or
// a trace function watches the calls.
package vm

// frozenFunctions are the code objects of the functions, once their module is
// loaded; nil when the interpreter runs another version of it.
type frozenFunctions struct {
	abcSubclasscheck *PyCodeObject // abc.ABCMeta.__subclasscheck__
	abcInstancecheck *PyCodeObject // abc.ABCMeta.__instancecheck__
}

// note finds the functions in co, the code object of the frozen module id. The
// first one counts, that of the import: a later one is of a program that looks
// at the code.
func (f *frozenFunctions) note(id string, co Value) {
	if id == "abc" && f.abcSubclasscheck == nil {
		f.abcSubclasscheck = nestedCode(co, "ABCMeta", "__subclasscheck__")
		f.abcInstancecheck = nestedCode(co, "ABCMeta", "__instancecheck__")
	}
}

// nestedCode returns the code object that path names, from the one of a module
// on, or nil.
func nestedCode(co Value, path ...string) *PyCodeObject {
next:
	for _, name := range path {
		if !PyCode_Check(co) {
			return nil
		}
		for _, c := range asCode(co).coConsts.ObItem {
			if !c.IsNULL() && PyCode_Check(c) && asStr(asCode(c).coName.value()).data == name {
				co = c
				continue next
			}
		}
		return nil
	}
	return asCode(co)
}

// runsCode reports whether fn is a Python function that runs code.
func runsCode(fn Value, code *PyCodeObject) bool {
	return code != nil && Py_IS_TYPE(fn, &PyFunction_Type) && asFunction(fn).funcCode == code
}

// abcCachedCheck returns what checker, the __subclasscheck__ or
// __instancecheck__ of the metaclass of cls, returns for arg when it is that of
// ABCMeta and the answer is in the caches of cls; else NULL, with no exception
// set.
func abcCachedCheck(ts *ThreadState, checker, cls, arg Value) Value {
	known := &importsOf(ts.interp).frozenFuncs
	var name *StrObject
	var def *PyMethodDef
	var subclass Value
	switch {
	case ts.monitoringActive:
		return NULL
	case runsCode(checker, known.abcSubclasscheck):
		if !PyType_Check(arg) {
			return NULL
		}
		name, def, subclass = abcNames.subclasscheck, abcSubclasscheckDef, arg
	case runsCode(checker, known.abcInstancecheck):
		// The __class__ of arg must be its type: that of object, found by
		// a lookup that calls nothing.
		tp := Py_TYPE(arg)
		if !isFunc(tp.TpGetattro, PyObject_GenericGetAttr) ||
			!Is(_PyType_Lookup(ts, tp, _Py_ID.__class__), _PyType_Lookup(ts, &PyBaseObject_Type, _Py_ID.__class__)) {
			return NULL
		}
		name, def, subclass = abcNames.instancecheck, abcInstancecheckDef, typeValue(tp)
	default:
		return NULL
	}

	builtin := dictGetStr(ts, asFunction(checker).funcGlobals, name)
	if builtin.IsNULL() || !Py_IS_TYPE(builtin, &PyCFunction_Type) || cast[PyCFunctionObject](builtin.O).mMl != def {
		return NULL
	}
	state := get_abc_state(ts, cast[PyCFunctionObject](builtin.O).mSelf)

	// _get_impl, for a class whose attributes are looked up as type does.
	if !PyType_Check(cls) || !isFunc(Py_TYPE(cls).TpGetattro, type_getattro) ||
		!_PyType_Lookup(ts, Py_TYPE(cls), _Py_ID._abc_impl).IsNULL() {
		return NULL
	}
	v := _PyType_Lookup(ts, asType(cls), _Py_ID._abc_impl)
	if state == nil || v.IsNULL() || !Py_IS_TYPE(v, state._abc_data_type) {
		return NULL
	}
	impl := _abc_data_CAST(v)

	switch _in_weak_set(ts, impl, &impl._abc_cache, subclass) {
	case 1:
		return Py_True
	case 0:
		if get_cache_version(impl) == get_invalidation_counter(state) {
			switch _in_weak_set(ts, impl, &impl._abc_negative_cache, subclass) {
			case 1:
				return Py_False
			case 0:
				return NULL
			}
		} else {
			return NULL
		}
	}
	PyErr_Clear(ts)
	return NULL
}

// abcNames are the globals that the checks of ABCMeta call.
var abcNames = struct{ subclasscheck, instancecheck *StrObject }{
	unicodeFromString("_abc_subclasscheck"), unicodeFromString("_abc_instancecheck"),
}

// abcSubclasscheckDef and abcInstancecheckDef are the definitions of the
// functions of _abc with those names.
var abcSubclasscheckDef, abcInstancecheckDef *PyMethodDef

// cachedSpecialCheck is abcCachedCheck, for callSpecialCheck: a variable, as
// the initialization of the package would depend on itself.
var cachedSpecialCheck func(ts *ThreadState, checker, cls, arg Value) Value

func init() {
	cachedSpecialCheck = abcCachedCheck
	for i := range _abcmodule_methods {
		switch def := &_abcmodule_methods[i]; def.MlName {
		case "_abc_subclasscheck":
			abcSubclasscheckDef = def
		case "_abc_instancecheck":
			abcInstancecheckDef = def
		}
	}
}
