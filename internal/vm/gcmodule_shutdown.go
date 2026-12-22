package vm

import (
	"path/filepath"
	"slices"
)

// quietWeakrefCallback reports whether callback, of a weak reference, does
// nothing that a program can see when it runs at the finalization of the
// interpreter, so that no collection has to run for it: it takes a dead
// weak reference, which equals only itself, out of a container that the
// standard library keeps, and runs no code of the program. What the
// container drops with it has its own finalizer, which counts by itself
// (finEntry.armed). These are the callbacks of the ABCs' registries and
// caches (_abc), of the thread-local dicts (_thread._local), of
// weakref.WeakSet, whose sets threading, for each thread, and typing keep,
// of weakref.WeakKeyDictionary, of logging's list of handlers, and of
// importlib's locks: each import leaves one of its module's lock, by name,
// and _blocking_on's are by the number of the thread. That of
// weakref.WeakValueDictionary is not quiet: it looks up a key, whose __eq__
// can be the program's.
func quietWeakrefCallback(ts *ThreadState, callback Value) bool {
	if PyCFunction_Check(callback) {
		ml := cast[PyCFunctionObject](callback.O).mMl
		return ml == &_destroy_def || ml == &wr_callback_def
	}
	if !PyFunction_Check(callback) {
		return false
	}
	co := cast[PyFunctionObject](callback.O).funcCode
	if co == nil || co.coQualname == nil || co.coFilename == nil {
		return false
	}
	filename := co.coFilename.goString()
	var file string
	switch co.coQualname.goString() {
	case "WeakSet.__init__.<locals>._remove":
		file = "_weakrefset.py"
	case "WeakKeyDictionary.__init__.<locals>.remove":
		file = "weakref.py"
	case "_removeHandlerRef":
		file = filepath.Join("logging", "__init__.py")
	case "_get_module_lock.<locals>.cb", "_WeakValueDictionary.__init__.<locals>.KeyedRef.remove":
		return filename == "<frozen importlib._bootstrap>"
	default:
		return false
	}
	return filename == filepath.Join(embeddedStdlibRoot(&ts.interp.config.PyConfig), file)
}

// codeTraced reports whether a trace or profile function of ts, or a tool
// of sys.monitoring, can see which Python functions run.
func codeTraced(ts *ThreadState) bool {
	if !ts.traceObj.IsNULL() || !ts.profileObj.IsNULL() {
		return true
	}
	return slices.ContainsFunc(ts.interp.monitoring.toolNames[:], func(name Value) bool { return !name.IsNULL() })
}
