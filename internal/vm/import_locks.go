// The callbacks of importlib's locks.
//
// Each import leaves two dead weak references behind: that of its module's lock in
// _module_locks, and that of the list of the locks for which its thread waited in
// _blocking_on. Their callbacks, functions of importlib._bootstrap, take the entries
// out. CPython calls them before the import returns, as the last references go. In
// orochi they would run after a collection of Go's, at any later check of the eval
// breaker: a profiler of the program would count them, a trace function see them, the
// steps of a Run would include them, and at the recursion limit they would fail. So
// orochi does what they do in Go, where no program sees it.

package vm

// codeIn returns the code object with the name name among the constants of code, or nil.
func codeIn(code *PyCodeObject, name string) *PyCodeObject {
	if code == nil {
		return nil
	}
	for _, c := range code.coConsts.ObItem {
		if PyCode_Check(c) && asCode(c).coName.goString() == name {
			return asCode(c)
		}
	}
	return nil
}

// import_lockGone does the work of call when its callback is one of importlib's locks,
// and reports whether it did. Any other callback, and one whose containers a program has
// replaced, is left to the caller. The functions take the import lock for what they do.
// This is a single step under the GIL, after which _get_module_lock, wherever another
// thread has stopped in it, goes on as after the function.
func import_lockGone(ts *ThreadState, call weakrefCall) bool {
	if !PyFunction_Check(call.callback) {
		return false
	}
	fns := &ts.interp.importlibFns
	f := cast[PyFunctionObject](call.callback.O)
	if f.funcCode == nil || f.funcCode != fns.lockCallback && f.funcCode != fns.blockingCallback {
		return false
	}
	exc := PyErr_GetRaisedException(ts)
	defer PyErr_SetRaisedException(ts, exc)
	var dict, key Value
	if f.funcCode == fns.lockCallback {
		// def cb(ref, name=name): ... if _module_locks.get(name) is ref: del _module_locks[name]
		if f.funcDefaults == nil || len(f.funcDefaults.ObItem) != 1 {
			return false
		}
		key = f.funcDefaults.ObItem[0]
		dict = PyDict_GetItemString(ts, f.funcGlobals.value(), "_module_locks")
	} else {
		// def remove(wr): ... _weakref._remove_dead_weakref(self.data, wr.key)
		if f.funcClosure == nil || len(f.funcClosure.ObItem) != 1 {
			return false
		}
		ref := PyCell_GetRef(asCell(f.funcClosure.ObItem[0]))
		if ref.IsNULL() || !PyWeakref_Check(ref) {
			return false
		}
		self := _PyWeakref_GET_REF(ref)
		if self.IsNULL() || Py_TYPE(self) != fns.waitingLists {
			return false
		}
		iterating := PyObject_GetAttrString(ts, self, "_iterating")
		if iterating.IsNULL() || !PyAnySet_CheckExact(iterating) || PySet_GET_SIZE(iterating) != 0 {
			PyErr_Clear(ts)
			return false
		}
		dict = PyObject_GetAttrString(ts, self, "data")
		key = PyObject_GetAttrString(ts, call.ref, "key")
	}
	if dict.IsNULL() || key.IsNULL() || !PyDict_CheckExact(dict) || !PyUnicode_CheckExact(key) && !PyLong_CheckExact(key) ||
		_PyDict_DelItemIf(ts, dict, key, func(ts *ThreadState, value Value, _ any) int { return b2i(Is(value, call.ref)) }, nil) < 0 {
		PyErr_Clear(ts)
		return false
	}
	return true
}
