//go:build darwin || linux

package vm

import "testing"

// TestBufferedBufferAllocatedAtFirstUse checks that a buffered object
// allocates the bytes of its buffer at their first use, not in
// _buffered_init (see bufferData), while __sizeof__ counts them from the
// init on, as CPython's does, and a close drops them.
func TestBufferedBufferAllocatedAtFirstUse(t *testing.T) {
	ts := newInitializedThreadState(t)
	if PyImport_ImportModule(ts, "_io").IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	d := PyDict_New()
	if PyDict_SetItemString(ts, d, "__builtins__", PyEval_GetBuiltins(ts).value()) < 0 {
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
		if len(b.bufferMem) != 4096 {
			t.Errorf("%s after its first use: %d bytes allocated, want 4096", name, len(b.bufferMem))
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
