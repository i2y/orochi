// The messages of the finalizers of files and sockets: the ResourceWarning about
// one that the program did not close, and the exception that its close() raises.
//
// orochi: these finalizers may run where no Python code may, as they run none of
// their own (finQueued.native): in a call of a file, whose lock the thread has, in
// another finalizer, or on the thread of an idle run. To show a message runs Python
// code: it reads the line of the source and writes to sys.stderr, which can be the
// file of the call, and which looks for dropped files itself. So a finalizer of the
// queue closes its object and queues the message, with the text that it has while the
// object is open, as an action of its own. The messages are shown one after the other
// in the order of the finalizers.

package vm

// finalizerMessage calls show, which shows a message about an object whose
// finalizer ts runs, now or after the finalizer.
func finalizerMessage(ts *ThreadState, show func(ts *ThreadState)) {
	if ts.finalizing == nil {
		show(ts) // at exit (finalizeLiveObjects), or a call of the program
		return
	}
	ts.interp.fin.enqueue(ts.interp, finQueued{action: show})
}

// finalizerWarn is what C's finalizers do about an object that is not closed: the
// ResourceWarning with the text format of source, or, when a filter makes an
// exception of it, the message with the text ignored of obj. It leaves no exception.
func finalizerWarn(ts *ThreadState, source Value, format string, obj Value, ignored string) {
	message := PyUnicode_FromFormat(ts, format, source)
	if message.IsNULL() || resource_warning_ignored(ts, message) {
		PyErr_Clear(ts)
		return
	}
	ignoredText := PyUnicode_FromFormat(ts, ignored, obj)
	PyErr_Clear(ts)
	finalizerMessage(ts, func(ts *ThreadState) {
		exc := PyErr_GetRaisedException(ts)
		if warn_unicode(ts, PyExc_ResourceWarning, message, 1, source) < 0 {
			/* Spurious errors can appear at shutdown */
			if PyErr_ExceptionMatches(ts, PyExc_Warning) && !ignoredText.IsNULL() {
				PyErr_FormatUnraisable(ts, "%U", ignoredText)
			}
		}
		PyErr_SetRaisedException(ts, exc)
	})
}

// finalizerUnraisable is PyErr_FormatUnraisable(format, obj) in a finalizer of obj.
func finalizerUnraisable(ts *ThreadState, format string, obj Value) {
	raised := PyErr_GetRaisedException(ts)
	text := PyUnicode_FromFormat(ts, format, obj)
	PyErr_Clear(ts)
	finalizerMessage(ts, func(ts *ThreadState) {
		exc := PyErr_GetRaisedException(ts)
		PyErr_SetRaisedException(ts, raised)
		if text.IsNULL() {
			PyErr_FormatUnraisable(ts, format, obj)
		} else {
			PyErr_FormatUnraisable(ts, "%U", text)
		}
		PyErr_SetRaisedException(ts, exc)
	})
}

// resource_warning_ignored reports whether the filters ignore a ResourceWarning with
// the text message where ts is, as they do by default. It raises no exception.
func resource_warning_ignored(ts *ThreadState, message Value) bool {
	var filename, module, registry, item Value
	var lineno int
	if setup_context(ts, 1, nil, &filename, &lineno, &module, &registry) == 0 {
		PyErr_Clear(ts)
		return false
	}
	if Is(module, Py_None) {
		return true // as in warn_explicit
	}
	if module.IsNULL() {
		module = normalize_module(ts, filename)
	}
	if warnings_lock(ts, ts.interp) < 0 {
		PyErr_Clear(ts)
		return false
	}
	action := get_filter(ts, ts.interp, typeValue(PyExc_ResourceWarning), message, lineno, module, &item)
	warnings_unlock(ts, ts.interp)
	if action.IsNULL() {
		PyErr_Clear(ts)
		return false
	}
	return _PyUnicode_EqualToASCIIString(asStr(action), "ignore")
}
