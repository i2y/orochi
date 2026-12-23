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

	// moduleLock is _ModuleLock, and lockManager _ModuleLockManager. The others are
	// methods of them, of _ImportLockContext and of _BlockingOnManager
	// (import_release).
	moduleLock, lockManager   *TypeObject
	lockAcquire, lockRelease  *PyCodeObject
	managerEnter, managerExit *PyCodeObject
	contextEnter, contextExit *PyCodeObject
	blockingExit              *PyCodeObject
	// lockGetters are _get_module_lock and the callback that it makes.
	lockGetters []*PyCodeObject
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
	class := func(name, acquire, release string) (t *TypeObject, a, r *PyCodeObject) {
		c := PyDict_GetItemString(ts, d, name)
		if c.IsNULL() || !PyType_Check(c) {
			return nil, nil, nil
		}
		dict := asType(c).TpDict.value()
		return asType(c), functionCode(PyDict_GetItemString(ts, dict, acquire)), functionCode(PyDict_GetItemString(ts, dict, release))
	}
	fns.moduleLock, fns.lockAcquire, fns.lockRelease = class("_ModuleLock", "acquire", "release")
	fns.lockManager, fns.managerEnter, fns.managerExit = class("_ModuleLockManager", "__enter__", "__exit__")
	_, _, fns.blockingExit = class("_BlockingOnManager", "__enter__", "__exit__")
	_, fns.contextEnter, fns.contextExit = class("_ImportLockContext", "__enter__", "__exit__")
	fns.undoes = []*PyCodeObject{fns.lockAcquire, fns.lockRelease}
	for _, name := range []string{"_find_and_load", "_load_unlocked", "_load", "_exec", "_find_spec"} {
		fns.undoes = append(fns.undoes, functionCode(PyDict_GetItemString(ts, d, name)))
	}
	fns.lockGetters = nil
	if code := functionCode(PyDict_GetItemString(ts, d, "_get_module_lock")); code != nil {
		fns.lockGetters = []*PyCodeObject{code}
		for _, c := range code.coConsts.ObItem {
			if PyCode_Check(c) {
				fns.lockGetters = append(fns.lockGetters, asCode(c))
			}
		}
	}
	fns.undoes = append(fns.undoes, fns.lockGetters...)
}

// import_undoes reports whether the handlers of code run when a greenlet is
// unwound (greenletobject.go).
func import_undoes(ts *ThreadState, code *PyCodeObject) bool {
	return slices.Contains(ts.interp.importlibFns.undoes, code)
}

// import_release releases the lock that ts has in the code with which importlib takes
// or releases the lock of a module, or the import lock, when a check of the eval
// breaker there raises an interrupt of orochi's: that of a cancelled Run, of a limit,
// or of a greenlet that is unwound. Later imports would wait for ever.
//
// It runs no Python code and waits for nothing. That code itself cannot be let run:
// a program can call it, with objects of its own, for as long as it likes.
func import_release(ts *ThreadState) {
	fns := &ts.interp.importlibFns
	frame := ts.currentFrame
	if frame != nil && !_PyFrame_IsIncomplete(frame) && frame.previous != nil && fns.blockingExit != nil &&
		asCode(frame.fExecutable) == fns.blockingExit {
		frame = frame.previous // _ModuleLock.acquire, which has the lock already
	}
	if frame == nil || _PyFrame_IsIncomplete(frame) || len(frame.localsplus) == 0 {
		return
	}
	code, self := asCode(frame.fExecutable), frame.localsplus[0]
	if code == nil || self.IsNULL() {
		return
	}
	loads := func(i int, method string) bool {
		return i >= 0 && i < len(code.code) && instrBaseOp(code, &code.code[i], i) == bytecode.OpLoadMethod &&
			_PyUnicode_EqualToASCIIString(asStr(PyTuple_GET_ITEM(code.coNames, int(code.code[i].C))), method)
	}
	// called counts the calls of a method that ts has made in the code.
	called := func(method string) (n int) {
		for i := range frame.instrPtr {
			if loads(i, method) {
				n++
			}
		}
		return n
	}
	// The call before this check has taken the import lock, and no handler of the
	// code releases it yet.
	taken := loads(frame.instrPtr-1, "acquire_lock") && (code == fns.contextEnter || slices.Contains(fns.lockGetters, code))
	if interp := ts.interp; (taken || code == fns.contextExit && called("release_lock") == 0) &&
		_PyRecursiveMutex_IsLockedByCurrentThread(ts, &interp.importLock) {
		_PyImport_ReleaseLock(ts, interp)
		return
	}
	switch code {
	case fns.managerEnter, fns.managerExit:
		if Py_TYPE(self) == fns.lockManager && (called("acquire") == 1 || code == fns.managerExit && called("release") == 0) {
			if ext, ok := instanceShapeStorage(self); ok {
				lock, _ := shapeLookup(ext, PyUnicode_InternFromString(ts, "_lock"))
				fns.release(ts, lock, 0)
			}
		}
	case fns.lockAcquire:
		// It has the lock after count.append(), and returns before has_deadlock().
		if called("append") == 1 && called("has_deadlock") == 0 {
			fns.release(ts, self, 0)
		}
	case fns.lockRelease:
		if called("release") == 0 {
			fns.release(ts, self, called("pop"))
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
