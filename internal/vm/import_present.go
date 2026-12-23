// The import of a name that is there already.
//
// orochi: `from . import name` in a function runs two functions of
// importlib._bootstrap each time, ModuleSpec.parent and _handle_fromlist, to
// find that the package's name is right and the name is in the module. This
// file finds the same without them. Any other case is left to them, and so
// are they when a program has replaced one, or when a tool watches the calls.

package vm

import "slices"

// importlibFunctions are objects of importlib._bootstrap, to know whether a
// program has replaced them.
type importlibFunctions struct {
	spec           *TypeObject   // ModuleSpec
	specParent     *PyCodeObject // of the getter of ModuleSpec.parent
	handleFromlist *PyCodeObject
	locations      Value // the str "submodule_search_locations"

	// unlocks are _ModuleLock.release and _ModuleLockManager.__exit__, and
	// undoes the functions whose handlers call them, or take back an import that
	// failed.
	unlocks, undoes [2]*PyCodeObject
}

// recordImportlibFunctions sets interp.importlibFns.
func recordImportlibFunctions(ts *ThreadState) {
	interp := ts.interp
	d := asModule(interp.importlib).mdDict.value()
	fns := &interp.importlibFns
	fns.locations = PyUnicode_InternFromString(ts, "submodule_search_locations").value()
	if spec := PyDict_GetItemString(ts, d, "ModuleSpec"); !spec.IsNULL() && PyType_Check(spec) {
		if p := PyDict_GetItemString(ts, asType(spec).TpDict.value(), "parent"); !p.IsNULL() && Py_IS_TYPE(p, &PyProperty_Type) {
			fns.spec = asType(spec)
			fns.specParent = functionCode(_propertyobject_CAST(p).propGet)
		}
	}
	fns.handleFromlist = functionCode(PyDict_GetItemString(ts, d, "_handle_fromlist"))
	method := func(class, name string) *PyCodeObject {
		c := PyDict_GetItemString(ts, d, class)
		if c.IsNULL() || !PyType_Check(c) {
			return nil
		}
		return functionCode(PyDict_GetItemString(ts, asType(c).TpDict.value(), name))
	}
	fns.unlocks = [2]*PyCodeObject{method("_ModuleLock", "release"), method("_ModuleLockManager", "__exit__")}
	fns.undoes = [2]*PyCodeObject{functionCode(PyDict_GetItemString(ts, d, "_find_and_load")),
		functionCode(PyDict_GetItemString(ts, d, "_load_unlocked"))}
}

// import_unlocks reports whether ts is in the code with which importlib releases
// the lock of a module. It is short, and runs also where no other Python code
// does, after the grace of a cancelled Run (cancel.go) and as a greenlet is
// unwound (greenletobject.go): later imports of the module would wait for ever.
func import_unlocks(ts *ThreadState) bool {
	frame := ts.currentFrame
	return frame != nil && !_PyFrame_IsIncomplete(frame) &&
		slices.Contains(ts.interp.importlibFns.unlocks[:], asCode(frame.fExecutable))
}

// import_undoes reports whether the handlers of code run when a greenlet is
// unwound.
func import_undoes(ts *ThreadState, code *PyCodeObject) bool {
	fns := &ts.interp.importlibFns
	return slices.Contains(fns.undoes[:], code) || slices.Contains(fns.unlocks[:], code)
}

// functionCode returns the code of fn, or nil if it is no function.
func functionCode(fn Value) *PyCodeObject {
	if fn.IsNULL() || !Py_IS_TYPE(fn, &PyFunction_Type) {
		return nil
	}
	return asFunction(fn).funcCode
}

// specParentIs reports whether spec.parent is certainly equal to pkg, a str.
func specParentIs(ts *ThreadState, spec, pkg Value) bool {
	fns := &ts.interp.importlibFns
	if fns.specParent == nil || Py_TYPE(spec) != fns.spec || !PyUnicode_CheckExact(pkg) || ts.monitoringActive {
		return false
	}
	p := _PyType_Lookup(ts, fns.spec, _Py_ID.parent)
	if p.IsNULL() || !Py_IS_TYPE(p, &PyProperty_Type) || functionCode(_propertyobject_CAST(p).propGet) != fns.specParent {
		return false
	}
	var locations, name Value
	if PyObject_GetOptionalAttr(ts, spec, fns.locations, &locations) < 0 ||
		PyObject_GetOptionalAttr(ts, spec, _Py_ID.name.value(), &name) < 0 {
		PyErr_Clear(ts)
		return false
	}
	if locations.IsNULL() || name.IsNULL() || !PyUnicode_CheckExact(name) {
		return false
	}
	if !Is(locations, Py_None) {
		return Is(name, pkg) || _PyUnicode_Equal(asStr(name), asStr(pkg))
	}
	full, parent := asStr(name), asStr(pkg)
	n := PyUnicode_GET_LENGTH(parent)
	return PyUnicode_FindChar(full, '.', 0, PyUnicode_GET_LENGTH(full), -1) == n &&
		PyUnicode_Tailmatch(ts, name, pkg, 0, n, -1) == 1
}

// fromlistPresent reports whether _handle_fromlist(mod, fromlist, import_)
// certainly has nothing to import: every name is in the module's dict.
func fromlistPresent(ts *ThreadState, mod, fromlist Value) bool {
	fns := &ts.interp.importlibFns
	if fns.handleFromlist == nil || !Py_IS_TYPE(mod, &PyModule_Type) || !PyTuple_CheckExact(fromlist) || ts.monitoringActive {
		return false
	}
	d := asModule(mod).mdDict
	if d == nil {
		return false
	}
	for _, name := range asTuple(fromlist).ObItem {
		if !PyUnicode_CheckExact(name) || _PyUnicode_EqualToASCIIString(asStr(name), "*") {
			return false
		}
		var v Value
		if PyDict_GetItemRef(ts, d.value(), name, &v) <= 0 {
			PyErr_Clear(ts)
			return false
		}
		if Py_TYPE(v) == lazyImportType {
			return false
		}
	}
	var fn Value
	if PyDict_GetItemRef(ts, asModule(ts.interp.importlib).mdDict.value(), _Py_ID._handle_fromlist.value(), &fn) <= 0 {
		PyErr_Clear(ts)
		return false
	}
	return functionCode(fn) == fns.handleFromlist
}
