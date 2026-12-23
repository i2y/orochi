//go:build darwin || linux

package vm

// sysStreamsHeld returns the standard streams that the sys module of ts's
// interpreter holds (sys.stdin, sys.stdout and sys.stderr, and the
// __stdin__, __stdout__ and __stderr__ that keep the first ones) whose
// finalizers run no code of the program, as those that the start-up makes:
// an _io.TextIOWrapper over an _io buffered stream over an _io.FileIO that
// does not close its file descriptor (and so does not warn about it), or
// over a stdioRawIO. Each comes with the buffer and the raw stream under it.
// Looking them up runs no Python code.
func sysStreamsHeld(ts *ThreadState) []*Object {
	sysdict := ts.interp.sysdict
	if sysdict == nil {
		return nil
	}
	var held []*Object
	for _, name := range [...]string{"stdin", "stdout", "stderr", "__stdin__", "__stdout__", "__stderr__"} {
		var text Value
		if PyDict_GetItemStringRef(ts, sysdict.value(), name, &text) < 0 {
			PyErr_Clear(ts)
		}
		if text.IsNULL() || !Py_IS_TYPE(text, &PyTextIOWrapper_Type) {
			continue
		}
		buffer := cast[textio](text.O).buffer
		if buffer.IsNULL() || !(Py_IS_TYPE(buffer, &PyBufferedReader_Type) || Py_IS_TYPE(buffer, &PyBufferedWriter_Type) ||
			Py_IS_TYPE(buffer, &PyBufferedRandom_Type)) {
			continue
		}
		raw := cast[buffered](buffer.O).raw
		switch {
		case raw.IsNULL():
			continue
		case Py_IS_TYPE(raw, &PyFileIO_Type):
			if cast[fileio](raw.O).closefd {
				continue
			}
		case !Py_IS_TYPE(raw, &stdioRawIO_Type):
			continue
		}
		held = append(held, text.O, buffer.O, raw.O)
	}
	return held
}

// unopenedFileIO reports whether o is an _io.FileIO, not of a subclass, that
// has no open file, so that its finalizer does nothing. One whose __init__
// failed to open its file is such an object: each import of a module whose
// bytecode is not cached leaves one.
func unopenedFileIO(o *Object) bool {
	return o.ObType == &PyFileIO_Type && cast[fileio](o).fd < 0
}
