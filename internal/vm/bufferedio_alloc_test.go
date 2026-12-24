//go:build darwin || linux

package vm

import "testing"

// TestBufferedBufferAllocatedAtFirstUse checks that a buffered object
// allocates the bytes of its buffer when it needs them, not in
// _buffered_init (see bufferRoom), while __sizeof__ counts them from the
// init on, as CPython's does, and a close drops them.
func TestBufferedBufferAllocatedAtFirstUse(t *testing.T) {
	ts := newInitializedThreadState(t)
	if PyImport_ImportModule(ts, "_io").IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	d := PyDict_New()
	if PyDict_SetItemString(ts, d, "__builtins__", PyEval_GetBuiltins(ts)) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	run := func(src string) {
		t.Helper()
		if PyRun_StringFlags(ts, []byte(src), Py_file_input, d, d, nil).IsNULL() {
			t.Fatalf("%s: %s", src, formatExceptionForPanic(ts))
		}
	}
	get := func(name string) *buffered {
		t.Helper()
		v := PyDict_GetItemString(ts, d, name)
		if v.IsNULL() {
			t.Fatalf("no %s", name)
		}
		return buffered_CAST(v)
	}
	size := func(name string) int64 {
		t.Helper()
		v := PyRun_StringFlags(ts, []byte(name+".__sizeof__()"), Py_eval_input, d, d, nil)
		if v.IsNULL() {
			t.Fatal(formatExceptionForPanic(ts))
		}
		return PyLong_AsLongLong(ts, v)
	}

	run("import _io\n" +
		"r = _io.BufferedReader(_io.BytesIO(b'abcdef'), 4096)\n" +
		"w = _io.BufferedWriter(_io.BytesIO(), 4096)\n" +
		"rw = _io.BufferedRandom(_io.BytesIO(b'xyz'), 4096)\n")
	for _, name := range []string{"r", "w", "rw"} {
		b := get(name)
		if !b.hasBuffer || b.bufferMem != nil {
			t.Errorf("%s after __init__: hasBuffer %v, %d bytes allocated, want the buffer to exist unallocated",
				name, b.hasBuffer, len(b.bufferMem))
		}
		if got, want := size(name), int64(b.ObType.TpBasicsize)+4096; got != want {
			t.Errorf("%s.__sizeof__() = %d before the first use, want %d", name, got, want)
		}
	}

	run("assert r.read(2) == b'ab'\nw.write(b'hi')\nassert rw.peek(1)[:1] == b'x'\n")
	for _, name := range []string{"r", "w", "rw"} {
		b := get(name)
		// A raw stream of Python reads into the whole buffer.
		if want := map[string]int{"r": 4096, "w": 512, "rw": 4096}[name]; len(b.bufferMem) != want {
			t.Errorf("%s after its first use: %d bytes allocated, want %d", name, len(b.bufferMem), want)
		}
		if got, want := size(name), int64(b.ObType.TpBasicsize)+4096; got != want {
			t.Errorf("%s.__sizeof__() = %d after the first use, want %d", name, got, want)
		}
	}

	run("r.close()\n")
	if b := get("r"); b.hasBuffer || b.bufferMem != nil {
		t.Errorf("r after close: hasBuffer %v, %d bytes, want no buffer", b.hasBuffer, len(b.bufferMem))
	}
	if got, want := size("r"), int64(get("r").ObType.TpBasicsize); got != want {
		t.Errorf("r.__sizeof__() = %d after close, want %d", got, want)
	}

	// A second __init__ drops the old buffer, and the new one, of the new
	// size, comes at its first use.
	run("w.__init__(_io.BytesIO(), 100)\n")
	if b := get("w"); !b.hasBuffer || b.bufferMem != nil {
		t.Errorf("w after a second __init__: hasBuffer %v, %d bytes allocated, want the buffer unallocated",
			b.hasBuffer, len(b.bufferMem))
	}
	run("w.write(b'x' * 50)\nw.flush()\nassert w.raw.getvalue() == b'x' * 50\n")
	if b := get("w"); len(b.bufferMem) != 100 {
		t.Errorf("w after a write: %d bytes allocated, want 100", len(b.bufferMem))
	}

	// The standard streams of an interpreter that has not used them hold
	// no bytes of buffer.
	for _, name := range []string{"stdin", "stdout", "stderr"} {
		f := PySys_GetObject(ts, name)
		if f.IsNULL() {
			t.Fatalf("no sys.%s", name)
		}
		buf := PyObject_GetAttrString(ts, f, "buffer")
		if buf.IsNULL() {
			t.Fatal(formatExceptionForPanic(ts))
		}
		if b := buffered_CAST(buf); !b.hasBuffer || b.bufferMem != nil {
			t.Errorf("sys.%s.buffer: hasBuffer %v, %d bytes allocated, want the buffer unallocated",
				name, b.hasBuffer, len(b.bufferMem))
		}
	}
}

// TestBufferedBufferGrows checks that the buffer of a file has the size of
// what it holds: a small file does not cost DEFAULT_BUFFER_SIZE.
func TestBufferedBufferGrows(t *testing.T) {
	ts := newInitializedThreadState(t)
	d := PyDict_New()
	if PyDict_SetItemString(ts, d, "__builtins__", PyEval_GetBuiltins(ts)) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	path := t.TempDir() + "/file"
	if PyDict_SetItemString(ts, d, "path", PyUnicode_FromString(path)) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	for _, step := range []struct {
		src  string
		size int
	}{
		{"f = open(path, 'wb'); f.write(b'x' * 100)", 512},
		{"f.write(b'x' * 412)", 512},
		{"f.write(b'y')", 1024},
		{"f.write(b'z' * 5000)", 5513},
		{"f.write(b'z' * 6000)", 11513},
		{"f.write(b'z' * 30000)", DEFAULT_BUFFER_SIZE},
		{"assert f.raw.tell() == 0; f.write(b'z' * 200000); assert f.raw.tell() > 200000", DEFAULT_BUFFER_SIZE},
		{"f.close(); f = open(path, 'wb'); f.write(b'a\\nbc\\n'); f.close()", 0},
		{"f = open(path, 'rb'); assert f.readline() == b'a\\n'", 512},
		{"assert f.read(1) == b'b' and f.readlines() == [b'c\\n'] and f.peek() == b''", 512},
		{"f.close(); f = open(path, 'r+b'); assert f.read(3) == b'a\\nb'; f.write(b'x' * 1000)", 1024},
		{"f.seek(1); assert f.read() == b'\\nb' + b'x' * 1000", 1024},
		{"f.write(b'q' * 131072); f.seek(0); assert f.read(1) == b'a'", DEFAULT_BUFFER_SIZE},
		{"f.close(); f = open(path, 'rb'); assert f.read(1) == b'a'", DEFAULT_BUFFER_SIZE},
		{"f.close(); f = open(path, 'rb', 100); assert f.read(1) == b'a'", 100},
	} {
		if PyRun_StringFlags(ts, []byte(step.src), Py_file_input, d, d, nil).IsNULL() {
			t.Fatalf("%s: %s", step.src, formatExceptionForPanic(ts))
		}
		if got := len(buffered_CAST(PyDict_GetItemString(ts, d, "f")).bufferMem); got != step.size {
			t.Errorf("%s: %d bytes allocated, want %d", step.src, got, step.size)
		}
	}
}
