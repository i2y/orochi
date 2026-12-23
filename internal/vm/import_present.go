// The import of a name that is there already.
//
// orochi: `from . import name` in a function runs two functions of
// importlib._bootstrap each time, ModuleSpec.parent and _handle_fromlist, to
// find that the package's name is right and the name is in the module. This
// file finds the same without them. Any other case is left to them, and so
// are they when a program has replaced one, or when a tool watches the calls.

package vm

import (
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// importlibFunctions are objects of importlib._bootstrap, to know whether a
// program has replaced them.
type importlibFunctions struct {
	spec           *TypeObject   // ModuleSpec
	specParent     *PyCodeObject // of the getter of ModuleSpec.parent
	handleFromlist *PyCodeObject
	locations      Value // the str "submodule_search_locations"

	// moduleLock is _ModuleLock, and lockManager _ModuleLockManager. lockRelease and
	// managerExit are their methods release and __exit__ (import_release).
	moduleLock, lockManager  *TypeObject
	lockRelease, managerExit *PyCodeObject
	// undoes are the functions whose handlers release a lock, or take back an
	// import that failed.
	undoes []*PyCodeObject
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
	class := func(name, method string) (*TypeObject, *PyCodeObject) {
		c := PyDict_GetItemString(ts, d, name)
		if c.IsNULL() || !PyType_Check(c) {
			return nil, nil
		}
		return asType(c), functionCode(PyDict_GetItemString(ts, asType(c).TpDict.value(), method))
	}
	fns.moduleLock, fns.lockRelease = class("_ModuleLock", "release")
	fns.lockManager, fns.managerExit = class("_ModuleLockManager", "__exit__")
	fns.undoes = []*PyCodeObject{fns.lockRelease}
	for _, name := range []string{"_find_and_load", "_load_unlocked", "_load", "_exec", "_get_module_lock"} {
		fns.undoes = append(fns.undoes, functionCode(PyDict_GetItemString(ts, d, name)))
	}
}

// import_undoes reports whether the handlers of code run when a greenlet is
// unwound (greenletobject.go).
func import_undoes(ts *ThreadState, code *PyCodeObject) bool {
	return slices.Contains(ts.interp.importlibFns.undoes, code)
}

// import_release does what is left of the release of a module's lock when ts is in
// the code of importlib that releases it, and a check of the eval breaker there
// raises an interrupt of orochi's: that of a cancelled Run, of a limit, or of a
// greenlet that is unwound. Later imports of the module would wait for ever.
//
// It runs no Python code and waits for nothing. That code itself cannot be let run:
// a program can call it, with objects of its own, for as long as it likes.
func import_release(ts *ThreadState) {
	frame := ts.currentFrame
	if frame == nil || _PyFrame_IsIncomplete(frame) || len(frame.localsplus) == 0 {
		return
	}
	fns := &ts.interp.importlibFns
	code, self := asCode(frame.fExecutable), frame.localsplus[0]
	if code == nil || self.IsNULL() {
		return
	}
	// called counts the calls of a method that ts has made, of those in the code.
	called := func(method string) (made, all int) {
		for i := range code.code {
			in := &code.code[i]
			if instrBaseOp(code, in, i) == bytecode.OpLoadMethod &&
				_PyUnicode_EqualToASCIIString(asStr(PyTuple_GET_ITEM(code.coNames, int(in.C))), method) {
				all++
				if frame.instrPtr > i {
					made++
				}
			}
		}
		return made, all
	}
	switch released, releases := called("release"); {
	case releases != 1 || released != 0:
	case code == fns.managerExit && Py_TYPE(self) == fns.lockManager:
		if ext, ok := instanceShapeStorage(self); ok {
			lock, _ := shapeLookup(ext, PyUnicode_InternFromString(ts, "_lock"))
			fns.release(ts, lock, 0)
		}
	case code == fns.lockRelease:
		if popped, pops := called("pop"); pops == 2 {
			fns.release(ts, self, popped)
		}
	}
}

// release is _ModuleLock.release for lock, after its first popped calls of
// list.pop. It does nothing if lock is not as importlib makes and changes it, or if
// another thread is changing it now.
func (fns *importlibFunctions) release(ts *ThreadState, lock Value, popped int) {
	if lock.IsNULL() || Py_TYPE(lock) != fns.moduleLock {
		return
	}
	ext, ok := instanceShapeStorage(lock)
	if !ok {
		return
	}
	attr := func(name string, t *TypeObject) Value {
		v, _ := shapeLookup(ext, PyUnicode_InternFromString(ts, name))
		if v.IsNULL() || Py_TYPE(v) != t {
			return NULL
		}
		return v
	}
	guard, wakeup := attr("lock", &rlock_type), attr("wakeup", &lock_type)
	count, waiters := attr("count", &PyList_Type), attr("waiters", &PyList_Type)
	if guard.IsNULL() || wakeup.IsNULL() || count.IsNULL() || waiters.IsNULL() {
		return
	}
	if m := &rlockobject_CAST(guard).lock; PyMutex_IsLocked(&m.mutex) && !_PyRecursiveMutex_IsLockedByCurrentThread(ts, m) {
		return
	}
	pop := func(v Value) (left int) {
		list := asList(v)
		n := len(list.ObItem) - 1
		list.ObItem[n] = NULL
		list.ObItem = list.ObItem[:n]
		return n
	}
	if popped == 0 {
		owner := attr("owner", &PyLong_Type)
		if owner.IsNULL() || long_compare(owner, PyLong_FromUnsignedLongLong(PyThread_get_thread_ident(ts))) != 0 || len(asList(count).ObItem) == 0 {
			return
		}
		pop(count)
	}
	if len(asList(count).ObItem) != 0 {
		return
	}
	if popped < 2 {
		shapeStore(ts, lock, PyUnicode_InternFromString(ts, "owner"), Py_None)
		if len(asList(waiters).ObItem) == 0 {
			return
		}
		pop(waiters)
	}
	_PyMutex_TryUnlock(&lockobject_CAST(wakeup).lock)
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
