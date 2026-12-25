// Translates Objects/funcobject.c of CPython 3.15.3: functions,
// classmethod and staticmethod. orochi: function watchers and the
// function versions of the specializing interpreter are left out; a
// function is called through _PyFunction_Vectorcall, which runs the
// evaluation loop (ceval.go).

package vm

import "unsafe"

// PyFunctionObject is a function.
type PyFunctionObject struct {
	Object

	// What a call reads comes first.

	funcGlobals    *DictObject
	funcBuiltins   *DictObject
	funcCode       *PyCodeObject // A code object, the __code__ attribute
	funcDefaults   *TupleObject  // nil or a tuple
	funcKwdefaults *DictObject   // nil or a dict
	funcClosure    *TupleObject  // nil or a tuple of cell objects

	// funcRare are the fields that few functions have, or nil. A call reads
	// whether it is nil.
	funcRare *functionRare

	// The rest is not read by an ordinary call.

	funcName        *StrObject
	funcQualname    *StrObject
	funcDoc         valueRef     // The __doc__ attribute, can be anything
	funcModule      valueRef     // The __module__ attribute, can be anything
	funcDict        *DictObject  // The __dict__ attribute, a dict or nil
	funcWeakreflist *weakrefList // List of weak references
}

// functionRare are the fields of a function that most functions do not have.
type functionRare struct {
	annotations *Object        // Annotations, a dict (or a tuple of pairs) or nil
	annotate    *Object        // Callable to fill the annotations dictionary, None or nil
	typeparams  *TupleObject   // Tuple of active type variables or nil
	vectorcall  vectorcallfunc // nil for _PyFunction_Vectorcall
}

// annotations returns func_annotations: a dict, a tuple of pairs or NULL.
func (f *PyFunctionObject) annotations() Value {
	if f.funcRare == nil {
		return NULL
	}
	return Value{O: f.funcRare.annotations}
}

// annotate returns func_annotate: a callable, None or NULL.
func (f *PyFunctionObject) annotate() Value {
	if f.funcRare == nil {
		return NULL
	}
	return Value{O: f.funcRare.annotate}
}

// typeparams returns func_typeparams: a tuple or nil.
func (f *PyFunctionObject) typeparams() *TupleObject {
	if f.funcRare == nil {
		return nil
	}
	return f.funcRare.typeparams
}

// withRare returns the rare fields of f to set one.
func (f *PyFunctionObject) withRare() *functionRare {
	if f.funcRare == nil {
		f.funcRare = new(functionRare)
	}
	return f.funcRare
}

// setAnnotations sets func_annotations.
func (f *PyFunctionObject) setAnnotations(v Value) {
	if f.funcRare != nil || !v.IsNULL() {
		f.withRare().annotations = v.O
	}
}

// setAnnotate sets func_annotate.
func (f *PyFunctionObject) setAnnotate(v Value) {
	if f.funcRare != nil || !v.IsNULL() {
		f.withRare().annotate = v.O
	}
}

// plainVectorcall reports whether the vectorcall slot of f is
// _PyFunction_Vectorcall.
func (f *PyFunctionObject) plainVectorcall() bool {
	return f.funcRare == nil || f.funcRare.vectorcall == nil
}

// PyFunction_Type is the type of functions.
var PyFunction_Type TypeObject

// PyFunction_Check reports whether op is a function.
func PyFunction_Check(op Value) bool { return Py_IS_TYPE(op, &PyFunction_Type) }

// asFunction returns the function op refers to.
func asFunction(op Value) *PyFunctionObject { return cast[PyFunctionObject](op.O) }

// PyFunction_GET_CODE returns the code object of the function op.
func PyFunction_GET_CODE(op Value) Value { return asFunction(op).funcCode.value() }

// nonDictBuiltins stands in a frame or a function for a __builtins__ that is
// no dict (types.MappingProxyType(...), or any other object).
//
// orochi: f_builtins and func_builtins are PyObject * in C. Nearly every one
// is a dict, and the loads of a global compare and read it as one, so the
// fields are *DictObject here, and any other object is kept in a box whose
// type is not a dict's: the paths for dicts, which check the exact type, do
// not take it, and no cache is filled from it. builtinsValue unwraps it.
type nonDictBuiltins struct {
	DictObject
	builtins Value
}

var nonDictBuiltins_Type = TypeObject{TpName: "non-dict builtins", TypeSlots: &emptyTypeSlots}

// builtinsValue returns the object that the field fBuiltins or funcBuiltins
// d holds, or NULL when d is nil.
func builtinsValue(d *DictObject) Value {
	if d == nil {
		return NULL
	}
	if d.ObType == &nonDictBuiltins_Type {
		return cast[nonDictBuiltins](header(d)).builtins
	}
	return d.value()
}

// builtinsField returns what the fields fBuiltins and funcBuiltins hold for
// builtins.
func builtinsField(builtins Value) *DictObject {
	if PyAnyDict_Check(builtins) {
		return asDict(builtins)
	}
	b := &nonDictBuiltins{builtins: builtins}
	b.ObType = &nonDictBuiltins_Type
	return &b.DictObject
}

// _PyDict_LoadBuiltinsFromGlobals returns globals["__builtins__"] (its dict
// when it is a module), or the builtins of the running frame when globals has
// none.
func _PyDict_LoadBuiltinsFromGlobals(ts *ThreadState, globals *DictObject) *DictObject {
	var ref Value
	if PyDict_GetItemRef(ts, globals.value(), _Py_ID.__builtins__.value(), &ref) < 0 {
		return nil
	}
	if ref.IsNULL() {
		if frame := _PyThreadState_GetFrame(ts); frame != nil {
			return frame.fBuiltins
		}
		return ts.interp.builtins
	}
	builtins := ref
	if PyModule_Check(builtins) {
		builtins = _PyModule_GetDict(builtins).value()
	}
	if PyDict_Check(builtins) { // written out: each new function comes here
		return asDict(builtins)
	}
	return builtinsField(builtins)
}

// dictGetNear is PyDict_GetItemRef for the interned str key of a dict of globals. near
// is the entry that had the key in the dict of the last call, which nearly always is the
// same dict. Another entry there, or none, costs a lookup and no more.
func dictGetNear(ts *ThreadState, mp *DictObject, key Value, near *int32, result *Value) int {
	if i, dk := uint(*near), mp.maKeys; i < uint(dk.dkNentries) && DK_IS_UNICODE(dk) {
		if ep := unicodeEntryAt(dk.dkEntries, int(i)); ep.meKey == key.O && !ep.meValue.IsNULL() {
			*result = ep.meValue
			return 1
		}
	}
	hash := setHashFast(ts, key)
	ix := _Py_dict_lookup(ts, mp, key, hash, result)
	if ix == DKIX_ERROR {
		*result = NULL
		return -1
	}
	if ix < 0 || result.IsNULL() {
		*result = NULL
		return 0
	}
	if ix <= 1<<30 {
		*near = int32(ix)
	}
	return 1
}

// PyFunction_NewWithQualName returns a function of code with globals;
// qualname NULL takes the code's.
func PyFunction_NewWithQualName(ts *ThreadState, code Value, globals *DictObject, qualname Value) Value {
	codeObj := asCode(code)
	name := codeObj.coName
	if qualname.IsNULL() {
		qualname = codeObj.coQualname.value()
	}
	consts := codeObj.coConsts
	doc := Py_None
	if codeObj.coFlags&CO_HAS_DOCSTRING != 0 {
		doc = consts.ObItem[0]
		if !PyUnicode_Check(doc) {
			doc = Py_None
		}
	}
	// __module__: Use globals['__name__'] if it exists, or NULL.
	var module Value
	if dictGetNear(ts, globals, _Py_ID.__name__.value(), &ts.nameEntry, &module) < 0 {
		return NULL
	}
	var builtins *DictObject
	var ref Value
	if dictGetNear(ts, globals, _Py_ID.__builtins__.value(), &ts.builtinsEntry, &ref) < 0 {
		return NULL
	}
	if !ref.IsNULL() && Py_IS_TYPE(ref, &PyDict_Type) {
		builtins = asDict(ref)
	} else if builtins = _PyDict_LoadBuiltinsFromGlobals(ts, globals); builtins == nil {
		return NULL
	}
	op := &PyFunctionObject{
		Object:       Object{ObType: &PyFunction_Type},
		funcGlobals:  globals,
		funcBuiltins: builtins,
		funcName:     name,
		funcQualname: asStr(qualname),
		funcCode:     codeObj,
		funcDoc:      valueRef{doc.O}, // a str or None
		funcModule:   valueRefOf(module),
	}
	return valueOf(op)
}

// PyFrameConstructor describes a function that _PyFunction_FromConstructor
// makes.
type PyFrameConstructor struct {
	fcGlobals    *DictObject
	fcBuiltins   *DictObject
	fcName       Value
	fcQualname   Value
	fcCode       *PyCodeObject
	fcDefaults   *TupleObject
	fcKwdefaults *DictObject
	fcClosure    *TupleObject
}

// _PyFunction_FromConstructor returns the function constr describes.
func _PyFunction_FromConstructor(ts *ThreadState, constr *PyFrameConstructor) *PyFunctionObject {
	var module Value
	if PyDict_GetItemRef(ts, constr.fcGlobals.value(), _Py_ID.__name__.value(), &module) < 0 {
		return nil
	}
	return &PyFunctionObject{
		Object:         Object{ObType: &PyFunction_Type},
		funcGlobals:    constr.fcGlobals,
		funcBuiltins:   constr.fcBuiltins,
		funcName:       asStr(constr.fcName),
		funcQualname:   asStr(constr.fcQualname),
		funcCode:       constr.fcCode,
		funcDefaults:   constr.fcDefaults,
		funcKwdefaults: constr.fcKwdefaults,
		funcClosure:    constr.fcClosure,
		funcDoc:        valueRef{Py_None.O},
		funcModule:     valueRefOf(module),
	}
}

// PyFunction_New returns a function of code with globals.
func PyFunction_New(ts *ThreadState, code Value, globals *DictObject) Value {
	return PyFunction_NewWithQualName(ts, code, globals, NULL)
}

// PyFunction_GetCode returns the code object of the function op.
func PyFunction_GetCode(ts *ThreadState, op Value) Value {
	if !PyFunction_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return asFunction(op).funcCode.value()
}

// PyFunction_GetGlobals returns the globals of the function op.
func PyFunction_GetGlobals(ts *ThreadState, op Value) Value {
	if !PyFunction_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return asFunction(op).funcGlobals.value()
}

// PyFunction_GetModule returns the __module__ of the function op.
func PyFunction_GetModule(ts *ThreadState, op Value) Value {
	if !PyFunction_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return asFunction(op).funcModule.value()
}

// PyFunction_GetDefaults returns the defaults of the function op, or NULL.
func PyFunction_GetDefaults(ts *ThreadState, op Value) Value {
	if !PyFunction_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if d := asFunction(op).funcDefaults; d != nil {
		return d.value()
	}
	return NULL
}

// PyFunction_SetDefaults sets the defaults of the function op (None or
// NULL: none).
func PyFunction_SetDefaults(ts *ThreadState, op, defaults Value) int {
	if !PyFunction_Check(op) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	var d *TupleObject
	if Is(defaults, Py_None) || defaults.IsNULL() {
		d = nil
	} else if PyTuple_Check(defaults) {
		d = asTuple(defaults)
	} else {
		PyErr_SetString(ts, PyExc_SystemError, "non-tuple default args")
		return -1
	}
	asFunction(op).funcDefaults = d
	aotChanged(ts)
	return 0
}

// PyFunction_GetKwDefaults returns the keyword defaults of the function
// op, or NULL.
func PyFunction_GetKwDefaults(ts *ThreadState, op Value) Value {
	if !PyFunction_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if d := asFunction(op).funcKwdefaults; d != nil {
		return d.value()
	}
	return NULL
}

// PyFunction_SetKwDefaults sets the keyword defaults of the function op
// (None or NULL: none).
func PyFunction_SetKwDefaults(ts *ThreadState, op, defaults Value) int {
	if !PyFunction_Check(op) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	var d *DictObject
	if Is(defaults, Py_None) || defaults.IsNULL() {
		d = nil
	} else if PyDict_Check(defaults) {
		d = asDict(defaults)
	} else {
		PyErr_SetString(ts, PyExc_SystemError, "non-dict keyword only default args")
		return -1
	}
	asFunction(op).funcKwdefaults = d
	aotChanged(ts)
	return 0
}

// PyFunction_GetClosure returns the closure of the function op, or NULL.
func PyFunction_GetClosure(ts *ThreadState, op Value) Value {
	if !PyFunction_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	if c := asFunction(op).funcClosure; c != nil {
		return c.value()
	}
	return NULL
}

// PyFunction_SetClosure sets the closure of the function op (None: none).
func PyFunction_SetClosure(ts *ThreadState, op, closure Value) int {
	if !PyFunction_Check(op) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	var c *TupleObject
	if Is(closure, Py_None) {
		c = nil
	} else if PyTuple_Check(closure) {
		c = asTuple(closure)
	} else {
		PyErr_Format(ts, PyExc_SystemError, "expected tuple for closure, got '%.100s'", Py_TYPE(closure).TpName)
		return -1
	}
	asFunction(op).funcClosure = c
	return 0
}

// func_get_annotation_dict returns the annotations of op as a dict,
// calling __annotate__(1) when they are not computed yet (None when op has
// neither).
func func_get_annotation_dict(ts *ThreadState, op *PyFunctionObject) Value {
	if op.annotations().IsNULL() {
		if op.annotate().IsNULL() || !PyCallable_Check(op.annotate()) {
			return Py_None
		}
		annDict := PyObject_CallOneArg(ts, op.annotate(), MakeInt(1))
		if annDict.IsNULL() {
			return NULL
		}
		if !PyDict_Check(annDict) {
			return PyErr_Format(ts, PyExc_TypeError, "__annotate__() must return a dict, not %T",
				annDict)
		}
		if !op.annotations().IsNULL() {
			// Annotations were set during the call, keep them.
			return op.annotations()
		}
		op.setAnnotations(annDict)
		return annDict
	}
	if PyTuple_CheckExact(op.annotations()) {
		annTuple := asTuple(op.annotations())
		annDict := PyDict_New()
		for i := 0; i < len(annTuple.ObItem); i += 2 {
			if PyDict_SetItem(ts, annDict, annTuple.ObItem[i], annTuple.ObItem[i+1]) < 0 {
				return NULL
			}
		}
		op.setAnnotations(annDict)
	}
	return op.annotations()
}

// PyFunction_GetAnnotations returns the annotations of the function op.
func PyFunction_GetAnnotations(ts *ThreadState, op Value) Value {
	if !PyFunction_Check(op) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return func_get_annotation_dict(ts, asFunction(op))
}

// PyFunction_SetAnnotations sets the annotations of the function op (None:
// none).
func PyFunction_SetAnnotations(ts *ThreadState, op, annotations Value) int {
	if !PyFunction_Check(op) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	if Is(annotations, Py_None) {
		annotations = NULL
	} else if !annotations.IsNULL() && PyDict_Check(annotations) {
	} else {
		PyErr_SetString(ts, PyExc_SystemError, "non-dict annotations")
		return -1
	}
	fn := asFunction(op)
	fn.setAnnotations(annotations)
	fn.setAnnotate(NULL)
	return 0
}

// func_get_code is function.__code__.
func func_get_code(ts *ThreadState, self Value, closure any) Value {
	op := asFunction(self)
	if PySys_Audit(ts, "object.__getattr__", self, "__code__") < 0 {
		return NULL
	}
	return op.funcCode.value()
}

// func_set_code sets function.__code__.
func func_set_code(ts *ThreadState, self, value Value, closure any) int {
	op := asFunction(self)
	// Not legal to del f.func_code or to set it to anything other than a
	// code object.
	if value.IsNULL() || !PyCode_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "__code__ must be set to a code object")
		return -1
	}
	if PySys_Audit(ts, "object.__setattr__", self, "__code__", value) < 0 {
		return -1
	}
	nfree := int(asCode(value).coNfreevars)
	nclosure := 0
	if op.funcClosure != nil {
		nclosure = len(op.funcClosure.ObItem)
	}
	if nclosure != nfree {
		PyErr_Format(ts, PyExc_ValueError, "%U() requires a code object with %zd free vars, not %d",
			op.funcName, nclosure, nfree)
		return -1
	}
	oldFlags := int(op.funcCode.coFlags)
	newFlags := int(asCode(value).coFlags)
	mask := CO_GENERATOR | CO_COROUTINE | CO_ASYNC_GENERATOR
	if oldFlags&mask != newFlags&mask {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"Assigning a code object of non-matching type is deprecated "+
				"(e.g., from a generator to a plain function)", 1) < 0 {
			return -1
		}
	}
	op.funcCode = asCode(value)
	aotChanged(ts)
	return 0
}

// func_get_doc is function.__doc__: None when it was deleted.
func func_get_doc(ts *ThreadState, self Value, closure any) Value {
	doc := asFunction(self).funcDoc.value()
	if doc.IsNULL() {
		doc = Py_None
	}
	return doc
}

// func_set_doc sets function.__doc__: anything, or NULL to delete it.
func func_set_doc(ts *ThreadState, self, value Value, closure any) int {
	// Legal to del f.__doc__ or to set it to any object.
	asFunction(self).funcDoc = valueRefOf(value)
	return 0
}

// func_get_module is function.__module__: None when it was deleted.
func func_get_module(ts *ThreadState, self Value, closure any) Value {
	module := asFunction(self).funcModule.value()
	if module.IsNULL() {
		module = Py_None
	}
	return module
}

// func_set_module sets function.__module__: anything, or NULL to delete
// it.
func func_set_module(ts *ThreadState, self, value Value, closure any) int {
	// Legal to del f.__module__ or to set it to any object.
	asFunction(self).funcModule = valueRefOf(value)
	return 0
}

// func_get_name is function.__name__.
func func_get_name(ts *ThreadState, self Value, closure any) Value {
	return asFunction(self).funcName.value()
}

// func_set_name sets function.__name__.
func func_set_name(ts *ThreadState, self, value Value, closure any) int {
	// Not legal to del f.func_name or to set it to anything other than a
	// string object.
	if value.IsNULL() || !PyUnicode_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "__name__ must be set to a string object")
		return -1
	}
	asFunction(self).funcName = asStr(value)
	return 0
}

// func_get_qualname is function.__qualname__.
func func_get_qualname(ts *ThreadState, self Value, closure any) Value {
	return asFunction(self).funcQualname.value()
}

// func_set_qualname sets function.__qualname__.
func func_set_qualname(ts *ThreadState, self, value Value, closure any) int {
	// Not legal to del f.__qualname__ or to set it to anything other than
	// a string object.
	if value.IsNULL() || !PyUnicode_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "__qualname__ must be set to a string object")
		return -1
	}
	asFunction(self).funcQualname = asStr(value)
	return 0
}

// func_get_defaults is function.__defaults__.
func func_get_defaults(ts *ThreadState, self Value, closure any) Value {
	op := asFunction(self)
	if PySys_Audit(ts, "object.__getattr__", self, "__defaults__") < 0 {
		return NULL
	}
	if op.funcDefaults == nil {
		return Py_None
	}
	return op.funcDefaults.value()
}

// func_set_defaults sets or deletes function.__defaults__.
func func_set_defaults(ts *ThreadState, self, value Value, closure any) int {
	// Legal to del f.func_defaults. Can only set func_defaults to NULL or
	// a tuple.
	op := asFunction(self)
	if Is(value, Py_None) {
		value = NULL
	}
	if !value.IsNULL() && !PyTuple_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "__defaults__ must be set to a tuple object")
		return -1
	}
	if !value.IsNULL() {
		if PySys_Audit(ts, "object.__setattr__", self, "__defaults__", value) < 0 {
			return -1
		}
		op.funcDefaults = asTuple(value)
		aotChanged(ts)
	} else {
		if PySys_Audit(ts, "object.__delattr__", self, "__defaults__") < 0 {
			return -1
		}
		op.funcDefaults = nil
		aotChanged(ts)
	}
	return 0
}

// func_get_kwdefaults is function.__kwdefaults__.
func func_get_kwdefaults(ts *ThreadState, self Value, closure any) Value {
	op := asFunction(self)
	if PySys_Audit(ts, "object.__getattr__", self, "__kwdefaults__") < 0 {
		return NULL
	}
	if op.funcKwdefaults == nil {
		return Py_None
	}
	return op.funcKwdefaults.value()
}

// func_set_kwdefaults sets or deletes function.__kwdefaults__.
func func_set_kwdefaults(ts *ThreadState, self, value Value, closure any) int {
	op := asFunction(self)
	if Is(value, Py_None) {
		value = NULL
	}
	// Legal to del f.func_kwdefaults. Can only set func_kwdefaults to NULL
	// or a dict.
	if !value.IsNULL() && !PyDict_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "__kwdefaults__ must be set to a dict object")
		return -1
	}
	if !value.IsNULL() {
		if PySys_Audit(ts, "object.__setattr__", self, "__kwdefaults__", value) < 0 {
			return -1
		}
		op.funcKwdefaults = asDict(value)
		aotChanged(ts)
	} else {
		if PySys_Audit(ts, "object.__delattr__", self, "__kwdefaults__") < 0 {
			return -1
		}
		op.funcKwdefaults = nil
		aotChanged(ts)
	}
	return 0
}

// function___annotate___get is function.__annotate__.
func function___annotate___get(ts *ThreadState, self Value, closure any) Value {
	op := asFunction(self)
	if op.annotate().IsNULL() {
		return Py_None
	}
	return op.annotate()
}

// function___annotate___set sets function.__annotate__.
func function___annotate___set(ts *ThreadState, self, value Value, closure any) int {
	op := asFunction(self)
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "__annotate__ cannot be deleted")
		return -1
	}
	if Is(value, Py_None) {
		op.setAnnotate(value)
		return 0
	} else if PyCallable_Check(value) {
		op.setAnnotate(value)
		op.setAnnotations(NULL)
		return 0
	}
	PyErr_SetString(ts, PyExc_TypeError, "__annotate__ must be callable or None")
	return -1
}

// function___annotations___get is function.__annotations__.
func function___annotations___get(ts *ThreadState, self Value, closure any) Value {
	op := asFunction(self)
	if op.annotations().IsNULL() && (op.annotate().IsNULL() || !PyCallable_Check(op.annotate())) {
		op.setAnnotations(PyDict_New())
	}
	return func_get_annotation_dict(ts, op)
}

// function___annotations___set sets or deletes function.__annotations__.
func function___annotations___set(ts *ThreadState, self, value Value, closure any) int {
	op := asFunction(self)
	if Is(value, Py_None) {
		value = NULL
	}
	// Legal to del f.func_annotations. Can only set func_annotations to
	// NULL (through C api) or a dict.
	if !value.IsNULL() && !PyDict_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "__annotations__ must be set to a dict object")
		return -1
	}
	op.setAnnotations(value)
	op.setAnnotate(NULL)
	return 0
}

// function___type_params___get is function.__type_params__.
func function___type_params___get(ts *ThreadState, self Value, closure any) Value {
	op := asFunction(self)
	if t := op.typeparams(); t != nil {
		return t.value()
	}
	return emptyTuple.value()
}

// function___type_params___set sets function.__type_params__.
func function___type_params___set(ts *ThreadState, self, value Value, closure any) int {
	// Not legal to del f.__type_params__ or to set it to anything other
	// than a tuple object.
	if value.IsNULL() || !PyTuple_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "__type_params__ must be set to a tuple")
		return -1
	}
	asFunction(self).withRare().typeparams = asTuple(value)
	return 0
}

// _Py_set_function_type_params sets the type parameters of the function
// fn.
func _Py_set_function_type_params(ts *ThreadState, fn, typeParams Value) Value {
	asFunction(fn).withRare().typeparams = asTuple(typeParams)
	return fn
}

// funcNewParser parses the arguments of function().
var funcNewParser = _PyArg_Parser{
	keywords: []string{"code", "globals", "name", "argdefs", "closure", "kwdefaults"},
	fname:    "function",
}

// func_new is function(code, globals, name=None, argdefs=None,
// closure=None, kwdefaults=None).
func func_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var code, globals, name, defaults, closure, kwdefaults Value
	if !_PyArg_UnpackKeywordsTo(ts, &funcNewParser, args.ObItem, len(args.ObItem), kwargs, nil, 2, 6, 0,
		&code, &globals, &name, &defaults, &closure, &kwdefaults) {
		return NULL
	}
	if !PyObject_TypeCheck(code, &PyCode_Type) {
		_PyArg_BadArgument(ts, "function", "argument 'code'", PyCode_Type.TpName, code)
		return NULL
	}
	if !PyDict_Check(globals) {
		_PyArg_BadArgument(ts, "function", "argument 'globals'", PyDict_Type.TpName, globals)
		return NULL
	}
	if name.IsNULL() {
		name = Py_None
	}
	if defaults.IsNULL() {
		defaults = Py_None
	}
	if closure.IsNULL() {
		closure = Py_None
	}
	if kwdefaults.IsNULL() {
		kwdefaults = Py_None
	}
	return func_new_impl(ts, t, asCode(code), asDict(globals), name, defaults, closure, kwdefaults)
}

// func_new_impl makes a function of code and globals.
func func_new_impl(ts *ThreadState, t *TypeObject, code *PyCodeObject, globals *DictObject,
	name, defaults, closure, kwdefaults Value) Value {
	if !Is(name, Py_None) && !PyUnicode_Check(name) {
		PyErr_SetString(ts, PyExc_TypeError, "arg 3 (name) must be None or string")
		return NULL
	}
	if !Is(defaults, Py_None) && !PyTuple_Check(defaults) {
		PyErr_SetString(ts, PyExc_TypeError, "arg 4 (defaults) must be None or tuple")
		return NULL
	}
	if !PyTuple_Check(closure) {
		if code.coNfreevars != 0 && Is(closure, Py_None) {
			PyErr_SetString(ts, PyExc_TypeError, "arg 5 (closure) must be tuple")
			return NULL
		} else if !Is(closure, Py_None) {
			PyErr_SetString(ts, PyExc_TypeError, "arg 5 (closure) must be None or tuple")
			return NULL
		}
	}
	if !Is(kwdefaults, Py_None) && !PyDict_Check(kwdefaults) {
		PyErr_SetString(ts, PyExc_TypeError, "arg 6 (kwdefaults) must be None or dict")
		return NULL
	}
	// check that the closure is well-formed
	nclosure := 0
	if !Is(closure, Py_None) {
		nclosure = len(asTuple(closure).ObItem)
	}
	if int(code.coNfreevars) != nclosure {
		return PyErr_Format(ts, PyExc_ValueError, "%U requires closure of length %d, not %zd",
			code.coName, int(code.coNfreevars), nclosure)
	}
	if nclosure != 0 {
		for _, o := range asTuple(closure).ObItem {
			if !PyCell_Check(o) {
				return PyErr_Format(ts, PyExc_TypeError, "arg 5 (closure) expected cell, found %s",
					Py_TYPE(o).TpName)
			}
		}
	}
	if PySys_Audit(ts, "function.__new__", code.value()) < 0 {
		return NULL
	}
	newfunc := PyFunction_New(ts, code.value(), globals)
	if newfunc.IsNULL() {
		return NULL
	}
	f := asFunction(newfunc)
	if !Is(name, Py_None) {
		f.funcName = asStr(name)
	}
	if !Is(defaults, Py_None) {
		f.funcDefaults = asTuple(defaults)
	}
	if !Is(closure, Py_None) {
		f.funcClosure = asTuple(closure)
	}
	if !Is(kwdefaults, Py_None) {
		f.funcKwdefaults = asDict(kwdefaults)
	}
	return newfunc
}

// func_repr is repr(function).
func func_repr(ts *ThreadState, self Value) Value {
	return PyUnicode_FromFormat(ts, "<function %U at %p>", asFunction(self).funcQualname, self)
}

// func_descr_get binds a function to an object.
func func_descr_get(ts *ThreadState, fn, obj, t Value) Value {
	if Is(obj, Py_None) || obj.IsNULL() {
		return fn
	}
	return PyMethod_New(ts, fn, obj)
}

// func_vectorcall calls the function through its vectorcall slot.
func func_vectorcall(ts *ThreadState, fn Value, args []Value, kwnames *TupleObject) Value {
	if f := asFunction(fn); !f.plainVectorcall() {
		return f.funcRare.vectorcall(ts, fn, args, kwnames)
	}
	return _PyFunction_Vectorcall(ts, fn, args, kwnames)
}

// _PyFunction_VerifyStateless raises unless the function func is
// stateless: no defaults, closure or globals (but builtins), as its code
// verifies (_PyCode_VerifyStateless).
func _PyFunction_VerifyStateless(ts *ThreadState, fn Value) int {
	op := asFunction(fn)
	// Check the globals.
	var globalsns Value
	if op.funcGlobals != nil {
		globalsns = op.funcGlobals.value()
	}
	if !globalsns.IsNULL() && !PyDict_Check(globalsns) {
		PyErr_Format(ts, PyExc_TypeError,
			"unsupported globals %R", globalsns)
		return -1
	}
	// Check the builtins.
	builtinsns := builtinsValue(op.funcBuiltins)
	if !builtinsns.IsNULL() && !PyDict_Check(builtinsns) {
		PyErr_Format(ts, PyExc_TypeError,
			"unsupported builtins %R", builtinsns)
		return -1
	}
	// Disallow __defaults__.
	if defaults := op.funcDefaults; defaults != nil {
		if PyTuple_GET_SIZE(defaults) > 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"defaults not supported")
			return -1
		}
	}
	// Disallow __kwdefaults__.
	if kwdefaults := op.funcKwdefaults; kwdefaults != nil {
		if PyDict_Size(ts, kwdefaults.value()) > 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"keyword defaults not supported")
			return -1
		}
	}
	// Disallow __closure__.
	if closure := op.funcClosure; closure != nil {
		if PyTuple_GET_SIZE(closure) > 0 {
			PyErr_SetString(ts, PyExc_ValueError, "closures not supported")
			return -1
		}
	}
	// Check the code.
	if _PyCode_VerifyStateless(ts, op.funcCode, NULL, globalsns, builtinsns) < 0 {
		return -1
	}
	return 0
}

// functools_copy_attr copies the attribute name of wrapped to wrapper, if
// wrapped has it.
func functools_copy_attr(ts *ThreadState, wrapper, wrapped Value, name string) int {
	var value Value
	res := PyObject_GetOptionalAttr(ts, wrapped, internedValue(ts, name), &value)
	if !value.IsNULL() {
		res = PyObject_SetAttr(ts, wrapper, internedValue(ts, name), value)
	}
	return res
}

// functools_wraps copies __module__, __name__, __qualname__ and __doc__ of
// wrapped to wrapper, as functools.wraps(wrapper, wrapped) does.
func functools_wraps(ts *ThreadState, wrapper, wrapped Value) int {
	for _, attr := range []string{"__module__", "__name__", "__qualname__", "__doc__"} {
		if functools_copy_attr(ts, wrapper, wrapped, attr) < 0 {
			return -1
		}
	}
	return 0
}

// descriptor_get_wrapped_attribute returns obj.__dict__[name], filling it
// from wrapped.name the first time; it serves __annotations__ and
// __annotate__ of classmethod and staticmethod objects.
func descriptor_get_wrapped_attribute(ts *ThreadState, wrapped, obj Value, name string) Value {
	dict := PyObject_GenericGetDict(ts, obj, nil)
	if dict.IsNULL() {
		return NULL
	}
	var res Value
	if PyDict_GetItemRef(ts, dict, internedValue(ts, name), &res) < 0 {
		return NULL
	}
	if !res.IsNULL() {
		return res
	}
	// orochi: C does not count this, and overflows its stack for a classmethod or
	// staticmethod that __init__ made its own callable.
	if _Py_EnterRecursiveCallTstate(ts, " while getting a wrapped attribute") != 0 {
		return NULL
	}
	res = PyObject_GetAttr(ts, wrapped, internedValue(ts, name))
	_Py_LeaveRecursiveCallTstate(ts)
	if res.IsNULL() {
		return NULL
	}
	if PyDict_SetItem(ts, dict, internedValue(ts, name), res) < 0 {
		return NULL
	}
	return res
}

// descriptor_set_wrapped_attribute sets or deletes oobj.__dict__[name].
func descriptor_set_wrapped_attribute(ts *ThreadState, oobj Value, name string, value Value, typeName string) int {
	dict := PyObject_GenericGetDict(ts, oobj, nil)
	if dict.IsNULL() {
		return -1
	}
	if value.IsNULL() {
		if PyDict_DelItem(ts, dict, internedValue(ts, name)) < 0 {
			if PyErr_ExceptionMatches(ts, PyExc_KeyError) {
				PyErr_Clear(ts)
				PyErr_Format(ts, PyExc_AttributeError, "'%.200s' object has no attribute '%U'",
					typeName, internedValue(ts, name))
			}
			return -1
		}
		return 0
	}
	return PyDict_SetItem(ts, dict, internedValue(ts, name), value)
}

// classmethod receives the class as implicit first argument, just like an
// instance method receives the instance.
type classmethod struct {
	Object
	cmCallable Value
	cmDict     *DictObject
}

// PyClassMethod_Type is classmethod.
var PyClassMethod_Type TypeObject

// cm_descr_get binds the callable to the class of obj (or to type).
func cm_descr_get(ts *ThreadState, self, obj, t Value) Value {
	cm := cast[classmethod](self.O)
	if t.IsNULL() {
		t = typeValue(Py_TYPE(obj))
	}
	return PyMethod_New(ts, cm.cmCallable, t)
}

// cm_set_callable sets the callable of cm and functools_wraps it, unless
// it already is the callable (cm_init sets what cm_new set).
func cm_set_callable(ts *ThreadState, cm *classmethod, self, callable Value) int {
	if Is(cm.cmCallable, callable) {
		// cm_init() sets the same callable than cm_new()
		return 0
	}
	if !cm.cmCallable.IsNULL() {
		aotChanged(ts) // orochi: compiled code knows the callable (aotPlanView)
	}
	cm.cmCallable = callable
	return functools_wraps(ts, self, cm.cmCallable)
}

// cm_new is classmethod.__new__.
func cm_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	if !_PyArg_NoKeywords(ts, "classmethod", kwds) {
		return NULL
	}
	var callable Value
	if !PyArg_UnpackTuple(ts, args, "classmethod", 1, 1, &callable) {
		return NULL
	}
	cmv := PyType_GenericAlloc(ts, t, 0)
	if cmv.IsNULL() {
		return NULL
	}
	cm := cast[classmethod](cmv.O)
	if cm_set_callable(ts, cm, cmv, callable) < 0 {
		return NULL
	}
	return cmv
}

// cm_init is classmethod.__init__(function).
func cm_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	if !_PyArg_NoKeywords(ts, "classmethod", kwds) {
		return -1
	}
	var callable Value
	if !PyArg_UnpackTuple(ts, args, "classmethod", 1, 1, &callable) {
		return -1
	}
	cm := cast[classmethod](self.O)
	return cm_set_callable(ts, cm, self, callable)
}

// cm_get___isabstractmethod__ is classmethod.__isabstractmethod__.
func cm_get___isabstractmethod__(ts *ThreadState, self Value, closure any) Value {
	res := _PyObject_IsAbstract(ts, cast[classmethod](self.O).cmCallable)
	if res == -1 {
		return NULL
	}
	return PyBool_FromLong(res != 0)
}

func cm_get___annotations__(ts *ThreadState, self Value, closure any) Value {
	return descriptor_get_wrapped_attribute(ts, cast[classmethod](self.O).cmCallable, self, "__annotations__")
}

func cm_set___annotations__(ts *ThreadState, self, value Value, closure any) int {
	return descriptor_set_wrapped_attribute(ts, self, "__annotations__", value, "classmethod")
}

func cm_get___annotate__(ts *ThreadState, self Value, closure any) Value {
	return descriptor_get_wrapped_attribute(ts, cast[classmethod](self.O).cmCallable, self, "__annotate__")
}

func cm_set___annotate__(ts *ThreadState, self, value Value, closure any) int {
	return descriptor_set_wrapped_attribute(ts, self, "__annotate__", value, "classmethod")
}

// cm_repr is repr(classmethod).
func cm_repr(ts *ThreadState, self Value) Value {
	return PyUnicode_FromFormat(ts, "<classmethod(%R)>", cast[classmethod](self.O).cmCallable)
}

// PyClassMethod_New returns classmethod(callable).
func PyClassMethod_New(ts *ThreadState, callable Value) Value {
	cmv := PyType_GenericAlloc(ts, &PyClassMethod_Type, 0)
	if cmv.IsNULL() {
		return NULL
	}
	if cm_set_callable(ts, cast[classmethod](cmv.O), cmv, callable) < 0 {
		return NULL
	}
	return cmv
}

// staticmethod does not receive an implicit first argument.
type staticmethod struct {
	Object
	smCallable Value
	smDict     *DictObject
}

// PyStaticMethod_Type is staticmethod.
var PyStaticMethod_Type TypeObject

// sm_descr_get returns the callable.
func sm_descr_get(ts *ThreadState, self, obj, t Value) Value {
	sm := cast[staticmethod](self.O)
	return sm.smCallable
}

// sm_set_callable sets the callable of sm and functools_wraps it, unless
// it already is the callable (sm_init sets what sm_new set).
func sm_set_callable(ts *ThreadState, sm *staticmethod, self, callable Value) int {
	if Is(sm.smCallable, callable) {
		// sm_init() sets the same callable than sm_new()
		return 0
	}
	if !sm.smCallable.IsNULL() {
		aotChanged(ts) // a class can have it
	}
	sm.smCallable = callable
	return functools_wraps(ts, self, sm.smCallable)
}

// sm_new is staticmethod.__new__.
func sm_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	if !_PyArg_NoKeywords(ts, "staticmethod", kwds) {
		return NULL
	}
	var callable Value
	if !PyArg_UnpackTuple(ts, args, "staticmethod", 1, 1, &callable) {
		return NULL
	}
	smv := PyType_GenericAlloc(ts, t, 0)
	if smv.IsNULL() {
		return NULL
	}
	sm := cast[staticmethod](smv.O)
	if sm_set_callable(ts, sm, smv, callable) < 0 {
		return NULL
	}
	return smv
}

// sm_init is staticmethod.__init__(function).
func sm_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	if !_PyArg_NoKeywords(ts, "staticmethod", kwds) {
		return -1
	}
	var callable Value
	if !PyArg_UnpackTuple(ts, args, "staticmethod", 1, 1, &callable) {
		return -1
	}
	sm := cast[staticmethod](self.O)
	return sm_set_callable(ts, sm, self, callable)
}

// sm_call calls the callable.
func sm_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	// orochi: C's PyObject_Call and _PyObject_MakeTpCall count the call: a
	// staticmethod can be made to hold itself.
	if _Py_EnterRecursiveCall(ts, " while calling a Python object") != 0 {
		return NULL
	}
	res := PyObject_Vectorcall(ts, cast[staticmethod](callable.O).smCallable, args, kwnames)
	_Py_LeaveRecursiveCall(ts)
	return res
}

// sm_get___isabstractmethod__ is staticmethod.__isabstractmethod__.
func sm_get___isabstractmethod__(ts *ThreadState, self Value, closure any) Value {
	res := _PyObject_IsAbstract(ts, cast[staticmethod](self.O).smCallable)
	if res == -1 {
		return NULL
	}
	return PyBool_FromLong(res != 0)
}

func sm_get___annotations__(ts *ThreadState, self Value, closure any) Value {
	return descriptor_get_wrapped_attribute(ts, cast[staticmethod](self.O).smCallable, self, "__annotations__")
}

func sm_set___annotations__(ts *ThreadState, self, value Value, closure any) int {
	return descriptor_set_wrapped_attribute(ts, self, "__annotations__", value, "staticmethod")
}

func sm_get___annotate__(ts *ThreadState, self Value, closure any) Value {
	return descriptor_get_wrapped_attribute(ts, cast[staticmethod](self.O).smCallable, self, "__annotate__")
}

func sm_set___annotate__(ts *ThreadState, self, value Value, closure any) int {
	return descriptor_set_wrapped_attribute(ts, self, "__annotate__", value, "staticmethod")
}

// sm_repr is repr(staticmethod).
func sm_repr(ts *ThreadState, self Value) Value {
	return PyUnicode_FromFormat(ts, "<staticmethod(%R)>", cast[staticmethod](self.O).smCallable)
}

// pendingStaticMethodWraps are the (staticmethod, callable) pairs made
// while the static types were being readied, whose functools_wraps
// sm_set_callable of 3.15 runs once they all are: the attribute
// machinery the copy needs does not work during type_ready (orochi: see
// the copy in PyStaticMethod_New).
var pendingStaticMethodWraps [][2]Value

// wrapStaticMethods functools_wraps every pending staticmethod of a
// static type (registerStaticTypeInit).
func wrapStaticMethods(ts *ThreadState) int {
	for _, pair := range pendingStaticMethodWraps {
		if functools_wraps(ts, pair[0], pair[1]) < 0 {
			return -1
		}
	}
	pendingStaticMethodWraps = nil
	return 0
}

// PyStaticMethod_New returns staticmethod(callable). CPython 3.15's
// sm_set_callable functools_wraps it, copying __module__, __name__,
// __qualname__ and __doc__ of the callable; orochi defers the copies
// made before the static types are ready (orochi: see the type).
func PyStaticMethod_New(ts *ThreadState, callable Value) Value {
	smv := PyType_GenericAlloc(ts, &PyStaticMethod_Type, 0)
	if !smv.IsNULL() {
		if !staticTypesReady {
			cast[staticmethod](smv.O).smCallable = callable
			if pendingStaticMethodWraps == nil {
				registerStaticTypeInit(wrapStaticMethods)
				pendingStaticMethodWraps = [][2]Value{}
			}
			pendingStaticMethodWraps = append(pendingStaticMethodWraps, [2]Value{smv, callable})
		} else {
			if sm_set_callable(ts, cast[staticmethod](smv.O), smv, callable) < 0 {
				return NULL
			}
		}
	}
	return smv
}

// _PyClassMethod_GetFunc returns the callable of the classmethod self.
func _PyClassMethod_GetFunc(self Value) Value { return cast[classmethod](self.O).cmCallable }

// _PyStaticMethod_GetFunc returns the callable of the staticmethod self.
func _PyStaticMethod_GetFunc(self Value) Value { return cast[staticmethod](self.O).smCallable }

func init() {
	PyFunction_Type = TypeObject{
		TpName:      "function",
		TpBasicsize: 152, // sizeof(PyFunctionObject)
		TpRepr:      func_repr,
		TpCall:      func_vectorcall,
		TpGetattro:  PyObject_GenericGetAttr,
		TpSetattro:  PyObject_GenericSetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_HAVE_VECTORCALL | Py_TPFLAGS_METHOD_DESCRIPTOR,
		TpDoc: "function(code, globals, name=None, argdefs=None, closure=None,\n" +
			"         kwdefaults=None)\n--\n\n" +
			"Create a function object.\n\n" +
			"  code\n    a code object\n" +
			"  globals\n    the globals dictionary\n" +
			"  name\n    a string that overrides the name from the code object\n" +
			"  argdefs\n    a tuple that specifies the default argument values\n" +
			"  closure\n    a tuple that supplies the bindings for free variables\n" +
			"  kwdefaults\n    a dictionary that specifies the default keyword argument values",
		TpWeaklistoffset: 96,
		TpMembers: []PyMemberDef{
			{Name: "__closure__", Flags: Py_READONLY, ReadOnly: true, Get: func(ts *ThreadState, obj Value) Value {
				if c := asFunction(obj).funcClosure; c != nil {
					return c.value()
				}
				return Py_None
			}},
			readonlyValueMember("__globals__", func(f *PyFunctionObject) Value { return f.funcGlobals.value() }),
			readonlyValueMember("__builtins__", func(f *PyFunctionObject) Value { return builtinsValue(f.funcBuiltins) }),
		},
		TpGetset: []PyGetSetDef{
			{Name: "__code__", Get: func_get_code, Set: func_set_code},
			{Name: "__defaults__", Get: func_get_defaults, Set: func_set_defaults},
			{Name: "__kwdefaults__", Get: func_get_kwdefaults, Set: func_set_kwdefaults},
			{Name: "__annotations__", Get: function___annotations___get, Set: function___annotations___set,
				Doc: "Dict of annotations in a function object."},
			{Name: "__annotate__", Get: function___annotate___get, Set: function___annotate___set,
				Doc: "Get the code object for a function."},
			{Name: "__dict__", Get: PyObject_GenericGetDict, Set: PyObject_GenericSetDict},
			{Name: "__doc__", Get: func_get_doc, Set: func_set_doc},
			{Name: "__module__", Get: func_get_module, Set: func_set_module},
			{Name: "__name__", Get: func_get_name, Set: func_set_name},
			{Name: "__qualname__", Get: func_get_qualname, Set: func_set_qualname},
			{Name: "__type_params__", Get: function___type_params___get, Set: function___type_params___set,
				Doc: "Get the declared type parameters for a function."},
		},
		TpDescrGet:   func_descr_get,
		TpDictoffset: 88,
		TpNew:        func_new,
		layout:       layoutOfWeak(unsafeOffsetofFuncDict, func(o *PyFunctionObject) **weakrefList { return &o.funcWeakreflist }),
	}
	PyClassMethod_Type = TypeObject{
		TpName:      "classmethod",
		TpBasicsize: 32,
		TpRepr:      cm_repr,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
		TpDoc: "classmethod(function, /)\n--\n\n" +
			"Convert a function to be a class method.\n\n" +
			"A class method receives the class as implicit first argument,\n" +
			"just like an instance method receives the instance.\n" +
			"To declare a class method, use this idiom:\n\n" +
			"  class C:\n" +
			"      @classmethod\n" +
			"      def f(cls, arg1, arg2, argN):\n" +
			"          ...\n\n" +
			"It can be called either on the class (e.g. C.f()) or on an instance\n" +
			"(e.g. C().f()).  The instance is ignored except for its class.\n" +
			"If a class method is called for a derived class, the derived class\n" +
			"object is passed as the implied first argument.\n\n" +
			"Class methods are different than C++ or Java static methods.\n" +
			"If you want those, see the staticmethod builtin.",
		TpMembers: []PyMemberDef{
			readonlyMember(objectMember[classmethod]("__func__", func(c *classmethod) *Value { return &c.cmCallable }, "")),
			readonlyMember(objectMember[classmethod]("__wrapped__", func(c *classmethod) *Value { return &c.cmCallable }, "")),
		},
		TpMethods: []PyMethodDef{ // cm_methodlist
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS},
		},
		TpGetset: []PyGetSetDef{
			{Name: "__isabstractmethod__", Get: cm_get___isabstractmethod__},
			{Name: "__dict__", Get: PyObject_GenericGetDict, Set: PyObject_GenericSetDict},
			{Name: "__annotations__", Get: cm_get___annotations__, Set: cm_set___annotations__},
			{Name: "__annotate__", Get: cm_get___annotate__, Set: cm_set___annotate__},
		},
		TpDescrGet:   cm_descr_get,
		TpDictoffset: 24,
		TpInit:       cm_init,
		TpNew:        cm_new,
		layout:       layoutOf[classmethod](unsafeOffsetofCmDict),
	}
	PyStaticMethod_Type = TypeObject{
		TpName:      "staticmethod",
		TpBasicsize: 32,
		TpRepr:      sm_repr,
		TpCall:      sm_call,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC,
		TpDoc: "staticmethod(function, /)\n--\n\n" +
			"Convert a function to be a static method.\n\n" +
			"A static method does not receive an implicit first argument.\n" +
			"To declare a static method, use this idiom:\n\n" +
			"     class C:\n" +
			"         @staticmethod\n" +
			"         def f(arg1, arg2, argN):\n" +
			"             ...\n\n" +
			"It can be called either on the class (e.g. C.f()) or on an instance\n" +
			"(e.g. C().f()). Both the class and the instance are ignored, and\n" +
			"neither is passed implicitly as the first argument to the method.\n\n" +
			"Static methods in Python are similar to those found in Java or C++.\n" +
			"For a more advanced concept, see the classmethod builtin.",
		TpMembers: []PyMemberDef{
			readonlyMember(objectMember[staticmethod]("__func__", func(s *staticmethod) *Value { return &s.smCallable }, "")),
			readonlyMember(objectMember[staticmethod]("__wrapped__", func(s *staticmethod) *Value { return &s.smCallable }, "")),
		},
		TpMethods: []PyMethodDef{ // sm_methodlist
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS},
		},
		TpGetset: []PyGetSetDef{
			{Name: "__isabstractmethod__", Get: sm_get___isabstractmethod__},
			{Name: "__dict__", Get: PyObject_GenericGetDict, Set: PyObject_GenericSetDict},
			{Name: "__annotations__", Get: sm_get___annotations__, Set: sm_set___annotations__},
			{Name: "__annotate__", Get: sm_get___annotate__, Set: sm_set___annotate__},
		},
		TpDescrGet:   sm_descr_get,
		TpDictoffset: 24,
		TpInit:       sm_init,
		TpNew:        sm_new,
		layout:       layoutOf[staticmethod](unsafeOffsetofSmDict),
	}
	registerStaticType(&PyFunction_Type)
	registerStaticType(&PyClassMethod_Type)
	registerStaticType(&PyStaticMethod_Type)
}

var (
	unsafeOffsetofFuncDict = unsafe.Offsetof(PyFunctionObject{}.funcDict)
	unsafeOffsetofCmDict   = unsafe.Offsetof(classmethod{}.cmDict)
	unsafeOffsetofSmDict   = unsafe.Offsetof(staticmethod{}.smDict)
)
