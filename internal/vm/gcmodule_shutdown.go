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
	var file string
	switch co.coQualname.goString() {
	case "WeakSet.__init__.<locals>._remove":
		file = "_weakrefset.py"
	case "WeakKeyDictionary.__init__.<locals>.remove":
		file = "weakref.py"
	case "_removeHandlerRef":
		file = "logging/__init__.py"
	case "_get_module_lock.<locals>.cb", "_WeakValueDictionary.__init__.<locals>.KeyedRef.remove":
		return co.coFilename.goString() == "<frozen importlib._bootstrap>"
	default:
		return false
	}
	return codeInLibrary(ts, co, file)
}

// codeInLibrary reports whether co is of file, a file of the standard library that
// orochi embeds.
func codeInLibrary(ts *ThreadState, co *PyCodeObject, file string) bool {
	return co.coFilename.goString() == filepath.Join(embeddedStdlibRoot(&ts.interp.config.PyConfig), filepath.FromSlash(file))
}

// libraryFunction reports whether v is the function with the qualified name name
// of file (codeInLibrary).
func libraryFunction(ts *ThreadState, v Value, file, name string) bool {
	if v.IsNULL() || !PyFunction_Check(v) {
		return false
	}
	co := cast[PyFunctionObject](v.O).funcCode
	return co != nil && co.coQualname != nil && co.coFilename != nil &&
		co.coQualname.goString() == name && codeInLibrary(ts, co, file)
}

// definesInLibrary reports whether tp is the class of file (codeInLibrary) that
// defines name, a function, not one that inherits it.
func definesInLibrary(ts *ThreadState, tp *TypeObject, file, class, name string) bool {
	if tp.TpName != class || tp.TpDict == nil {
		return false
	}
	f, _ := dictGetQuiet(tp.TpDict, PyUnicode_InternFromString(ts, name))
	return libraryFunction(ts, f, file, class+"."+name)
}

// earlyWeakrefCallback reports whether callback, of a weak reference, does nothing
// any more once the finalization of the interpreter has begun, though a program sees
// what it does before: that of an executor of concurrent.futures, which wakes the
// threads of one that the program dropped by a None in their queue, a
// SimpleQueue, as no thread but the one that finalizes the interpreter runs then,
// and a weakref.finalize, as TemporaryDirectory makes one (finalizeHasRun).
func earlyWeakrefCallback(ts *ThreadState, callback Value) bool {
	if tp := Py_TYPE(callback); tp.TpName == "finalize" {
		class := &ts.interp.gc.finalizeClass
		if class.IsNULL() && finalizeInLibrary(ts, tp) {
			*class = typeValue(tp)
		}
		return Is(*class, typeValue(tp))
	}
	if !libraryFunction(ts, callback, "concurrent/futures/thread.py", "ThreadPoolExecutor._adjust_thread_count.<locals>.weakref_cb") {
		return false
	}
	defaults := cast[PyFunctionObject](callback.O).funcDefaults
	return defaults != nil && len(defaults.ObItem) == 1 && Py_IS_TYPE(defaults.ObItem[0], &SimpleQueueType)
}

// finalizeInLibrary reports whether tp is weakref.finalize with the __call__ of the
// standard library.
func finalizeInLibrary(ts *ThreadState, tp *TypeObject) bool {
	return definesInLibrary(ts, tp, "weakref.py", "finalize", "__call__")
}

// finalizeHasRun reports whether the objects of weakref.finalize call nothing any
// more: the function that weakref registers with atexit has called those that were
// left and has set finalize._shutdown. It has not when the program took it out. The
// program can also have given the class another __call__ since it made them.
func finalizeHasRun(ts *ThreadState) bool {
	class := ts.interp.gc.finalizeClass
	if class.IsNULL() {
		return true
	}
	shutdown, _ := typeAttrQuiet(ts, asType(class), PyUnicode_InternFromString(ts, "_shutdown"))
	return Is(shutdown, Py_True) && finalizeInLibrary(ts, asType(class))
}

func init() { registerFinalizerIdle(slot_tp_finalize, idleDel) }

// idleDel reports whether the __del__ of o does nothing as o is now
// (registerFinalizerIdle). It knows some classes of the standard library, of
// which a program that ends all that it began leaves objects behind: the event loop
// that asyncio.run has closed, the loop's watcher of child processes, a Popen
// whose process has ended, and a ZipFile, a GzipFile and a temporary file that are
// closed. That of a temporary file that is open only removes the file, unless it warns.
//
// No code of the program runs here, as it could end the objects that
// shutdownCollectionFinds goes through: a name that only the __eq__ of a key can
// find makes the answer false.
func idleDel(ts *ThreadState, o *Object) bool {
	v, tp := Value{O: o}, o.ObType
	if !isFunc(tp.TpGetattro, PyObject_GenericGetAttr) {
		return false
	}
	sure := true
	known := func(x Value, ok bool) Value {
		sure = sure && ok
		return x
	}
	lookup := func(name string) Value { return known(typeAttrQuiet(ts, tp, PyUnicode_InternFromString(ts, name))) }
	own := func(name string) Value { return known(instanceAttrQuiet(ts, v, name)) }
	method := func(file, class, name string) bool {
		return own(name).IsNULL() && libraryFunction(ts, lookup(name), file, class+"."+name)
	}
	attr := func(name string) Value {
		if d := lookup(name); !d.IsNULL() && Py_TYPE(d).TpDescrSet != nil {
			return NULL // a property, say
		}
		return own(name)
	}
	idle := false
	const events, unixEvents = "asyncio/base_events.py", "asyncio/unix_events.py"
	switch {
	case method(events, "BaseEventLoop", "__del__"):
		idle = method(events, "BaseEventLoop", "is_closed") && Is(attr("_closed"), Py_True)
	case method(unixEvents, "_ThreadedChildWatcher", "__del__"):
		threads := attr("_threads")
		idle = !threads.IsNULL() && PyDict_CheckExact(threads) && PyDict_Size(ts, threads) == 0
	case method("subprocess.py", "Popen", "__del__"):
		code := attr("returncode")
		idle = !code.IsNULL() && PyLong_CheckExact(code) && method("subprocess.py", "Popen", "_internal_poll")
	case method("zipfile/__init__.py", "ZipFile", "__del__"):
		idle = method("zipfile/__init__.py", "ZipFile", "close") && Is(attr("fp"), Py_None)
	case definesInLibrary(ts, tp, "gzip.py", "GzipFile", "__del__"):
		idle = Is(attr("fileobj"), Py_None)
	case definesInLibrary(ts, tp, "tempfile.py", "_TemporaryFileCloser", "__del__"):
		idle = Is(attr("close_called"), Py_True) || resourceWarningsIgnored(ts) // the file counts by itself
	}
	return idle && sure
}

// resourceWarningsIgnored reports whether the filters ignore every
// ResourceWarning, whatever its text is and wherever it comes from, as they do by
// default. A filter for some texts or some modules, before the one that ignores the
// rest, makes it false, and so do filters that only Python code can find.
func resourceWarningsIgnored(ts *ThreadState) bool {
	if ctx := get_warnings_context(ts, ts.interp); ctx.IsNULL() || !Is(ctx, Py_None) {
		PyErr_Clear(ts)
		return false
	}
	filters := warningsFiltersQuiet(ts)
	if filters.IsNULL() || !PyList_Check(filters) {
		return false
	}
	for _, item := range asList(filters).ObItem {
		if !PyTuple_CheckExact(item) || len(asTuple(item).ObItem) != 5 {
			return false
		}
		f := asTuple(item).ObItem
		action, message, category, module, line := f[0], f[1], f[2], f[3], f[4]
		if !PyType_Check(category) {
			return false
		}
		if !PyType_IsSubtype(PyExc_ResourceWarning, asType(category)) {
			continue
		}
		return Is(message, Py_None) && Is(module, Py_None) && PyLong_CheckExact(line) && _PyLong_IsZero(line) &&
			PyUnicode_Check(action) && _PyUnicode_EqualToASCIIString(asStr(action), "ignore")
	}
	return false
}

// warningsFiltersQuiet returns what get_warnings_filters does, or NULL where that
// would run Python code, as when the program has put an object of its own in the
// place of the module warnings.
func warningsFiltersQuiet(ts *ThreadState) Value {
	var module Value
	if modules := ts.interp.modules; modules != nil {
		var sure bool
		if module, sure = dictGetQuiet(modules, _Py_ID.warnings); !sure {
			return NULL
		}
	}
	if module.IsNULL() {
		return warnings_get_state(ts.interp).filters
	}
	if !PyModule_CheckExact(module) || asModule(module).mdDict == nil {
		return NULL
	}
	filters, _ := dictGetQuiet(asModule(module).mdDict, PyUnicode_InternFromString(ts, "filters"))
	return filters
}

// codeTraced reports whether a trace or profile function of ts, or a tool
// of sys.monitoring, can see which Python functions run.
func codeTraced(ts *ThreadState) bool {
	if !ts.traceObj.IsNULL() || !ts.profileObj.IsNULL() {
		return true
	}
	return slices.ContainsFunc(ts.interp.monitoring.toolNames[:], func(name Value) bool { return !name.IsNULL() })
}
