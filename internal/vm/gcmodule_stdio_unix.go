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
		text, _ := dictGetQuiet(sysdict, PyUnicode_InternFromString(ts, name))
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

// idleFile reports whether the finalizer of o, a file object, does nothing but
// to close the descriptor (registerFinalizerIdle), which the program, of which
// no code runs any more, cannot see: o is a FileIO, a buffer over one or the
// text over such a buffer, with the methods of these types, nothing is left to
// write, and the filters ignore the warning that o was not closed. A program
// that reads a file as open(path).read() leaves three such objects. A text over a
// BytesIO is as good, and so is the buffer that a GzipFile writes to: it stays open
// when the GzipFile is closed. No other object may be under a buffer: a program can
// make two buffers that are each other's.
func idleFile(ts *ThreadState, o *Object) bool {
	switch o.ObType {
	case &PyBufferedReader_Type, &PyBufferedWriter_Type, &PyBufferedRandom_Type:
		b := cast[buffered](o)
		if b.ok <= 0 {
			return true // detached
		}
		return hasOnly(ts, b.dict, "") && (!VALID_WRITE_BUFFER(b) || b.writePos == b.writeEnd) &&
			!b.raw.IsNULL() && idleRaw(ts, b.raw.O)
	case &PyTextIOWrapper_Type:
		t := cast[textio](o)
		if t.ok <= 0 || t.detached != 0 {
			return true
		}
		return hasOnly(ts, t.dict, "mode") && t.pending_bytes_count == 0 && !t.buffer.IsNULL() &&
			t.buffer.O.ObType != &PyTextIOWrapper_Type && idleFile(ts, t.buffer.O)
	case &PyBytesIO_Type:
		return cast[bytesio](o).exports == 0 // else close() raises an exception
	}
	return idleRaw(ts, o)
}

// idleRaw is idleFile for what is under a buffer.
func idleRaw(ts *ThreadState, o *Object) bool {
	if o.ObType != &PyFileIO_Type {
		return definesInLibrary(ts, o.ObType, "gzip.py", "_WriteBufferStream", "write")
	}
	f := cast[fileio](o)
	return f.fd < 0 || hasOnly(ts, f.dict, "name") && (!f.closefd || resourceWarningsIgnored(ts))
}

// hasOnly reports whether d, the __dict__ of an object or nil, has no entry but
// one with the key name.
func hasOnly(ts *ThreadState, d *DictObject, name string) bool {
	if d == nil {
		return true
	}
	switch PyDict_Size(ts, d.value()) {
	case 0:
		return true
	case 1:
		x, _ := dictGetQuiet(d, PyUnicode_InternFromString(ts, name))
		return !x.IsNULL()
	}
	return false
}
