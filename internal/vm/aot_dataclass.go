package vm

import (
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// Calls of data classes in compiled code. The module dataclasses makes the
// __init__ of a class with exec, from the fields of the class, so there is no
// compiled function for it. When all it does is to store its parameters in
// attributes of a new object, whose class stores them as object does, nothing can
// see that it ran: compiled code makes the object with its attributes at once.
//
// orochi: none of this is CPython's.

// aotDataInit is what a call of a data class needs of it.
type aotDataInit struct {
	fn    *PyFunctionObject // the __init__
	code  *PyCodeObject     // its code when it was looked at
	names []*StrObject      // the attributes
	// root and full are the shapes of a new object of the class before and
	// after __init__, nil before the first one was made.
	root, full *instanceShape
}

// AOTNewData returns a new object of the class of s, a data class, whose fields
// (AOTNewSite.Fields) have the values xs, NULL for the default. It is NULL when
// the interpreter has to make the call. room is how many calls the code may have
// running inside one another.
func AOTNewData(ts *ThreadState, s *AOTNewSite, room int, xs ...Value) Value {
	t := aotNewType(ts, s)
	if t == nil || !AOTMayCall(ts, room) {
		return NULL
	}
	data := ts.aotEnv.news[s.slot].data
	if data.fn.funcCode != data.code || data.code.coMonitoring != nil || len(xs) != len(data.names) {
		return NULL
	}
	values := make([]Value, len(xs))
	for i, x := range xs {
		if x.IsNULL() {
			if x = data.defaultOf(i); x.IsNULL() {
				return NULL
			}
		}
		values[i] = x
	}
	obj := PyType_GenericAlloc(ts, t, 0)
	ext := instExtOf(obj, t.layout)
	if data.full != nil && ext.shape == data.root {
		ext.shape, ext.shapeValues = data.full, values
		return obj
	}
	data.root, data.full = ext.shape, nil
	for i, x := range values {
		if !shapeStore(ts, obj, data.names[i], x) {
			return NULL // nothing refers to obj, and it has no __del__
		}
	}
	if ext.shape != nil && len(ext.shapeValues) == len(values) {
		data.full = ext.shape
	}
	return obj
}

// defaultOf returns the default of the parameter for the field i, or NULL.
func (d *aotDataInit) defaultOf(i int) Value {
	if d.fn.funcDefaults == nil {
		return NULL
	}
	defaults := d.fn.funcDefaults.ObItem
	first := len(d.names) - len(defaults)
	if first < 0 || i < first {
		return NULL
	}
	return defaults[i-first]
}

// aotFindData returns what AOTNewData needs of the class t, whose fields are
// expected to be fields, or nil when its __init__ does something else than to
// store its parameters in them, or when somebody could see that.
func aotFindData(ts *ThreadState, t *TypeObject, fields []string) *aotDataInit {
	if !isFunc(t.TpInit, slot_tp_init) || !isFunc(t.TpSetattro, PyObject_GenericSetAttr) || t.TpFinalize != nil || !layoutHasManagedExtDict(t.layout) {
		return nil
	}
	init := _PyType_Lookup(ts, t, _Py_ID.__init__)
	if init.IsNULL() || !Py_IS_TYPE(init, &PyFunction_Type) {
		return nil
	}
	d := &aotDataInit{fn: asFunction(init)}
	d.code = d.fn.funcCode
	for _, name := range fields {
		d.names = append(d.names, PyUnicode_InternFromString(ts, name))
	}
	if !d.code.storesParameters(d.names) {
		return nil
	}
	for _, name := range d.names {
		descr := _PyType_Lookup(ts, t, name)
		if !descr.IsNULL() && (!cacheableClassAttr(descr) || Py_TYPE(descr).TpDescrSet != nil) {
			return nil
		}
	}
	return d
}

// storesParameters reports whether all that the code co does is to store its
// parameters after the first one in the attributes names of the first, in their
// order.
func (co *PyCodeObject) storesParameters(names []*StrObject) bool {
	const others = CO_VARARGS | CO_VARKEYWORDS | CO_GENERATOR | CO_COROUTINE | CO_ASYNC_GENERATOR | CO_ITERABLE_COROUTINE
	if co.coArgcount != len(names)+1 || co.coKwonlyargcount != 0 || co.coFlags&others != 0 || co.coMonitoring != nil {
		return false
	}
	code := slices.Clone(co.instructions()) // an __init__ that has not run is encoded
	code = slices.DeleteFunc(code, func(in bytecode.Instr) bool { return in.Op == bytecode.OpNop })
	if len(code) != len(names)+2 {
		return false
	}
	for i, name := range names {
		in := code[i]
		if in.Op.Base() != bytecode.OpStoreAttr || in.A != 0 || int(in.C) != i+1 || !Is(co.coNames.ObItem[in.B], name.value()) {
			return false
		}
	}
	none, ret := code[len(names)], code[len(names)+1]
	return none.Op == bytecode.OpLoadNone && ret.Op == bytecode.OpReturn && none.A == ret.A
}
