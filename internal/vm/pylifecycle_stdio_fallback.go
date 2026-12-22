// The stand-in create_stdio of Python/pylifecycle.c for interpreters
// whose codec registry has no encodings: stdio.go's text streams. On the
// platforms without _io it is the create_stdio; on darwin and linux it
// is the fallback of a built-in-only embedding whose path configuration
// found no encodings package (see pylifecycle.go).

package vm

import "io"

// create_stdio_fallback returns the standard stream name ("<stdin>", "<stdout>" or
// "<stderr>"), for writing when write_mode is set, with encoding and
// errors. orochi: the io module is not translated for these platforms:
// the stream is stdio.go's text stream over f, the Go reader or writer
// of PyConfig's Stdin, Stdout or Stderr, which reads and writes the run's
// C stream itself. A nil f is CPython's invalid file descriptor.
func create_stdio_fallback(tstate *ThreadState, config *PyConfig, ioModule Value, f any, write_mode int, name string, encoding, errors string) Value {
	var line_buffering, write_through bool
	buffered_stdio := config.BufferedStdio

	if f == nil { // !_Py_IsValidFD(fd)
		return Py_None
	}

	/* stdin is always opened in buffered mode, first because it shouldn't
	   make a difference in common use cases, second because TextIOWrapper
	   depends on the presence of a read1() method which only exists on
	   buffered streams.
	*/

	isatty := stdioIsatty(f) // raw.isatty()
	if buffered_stdio == 0 {
		write_through = true
	} else {
		write_through = false
	}
	if buffered_stdio != 0 && (isatty || name == "<stderr>") { // fd == fileno(stderr)
		line_buffering = true
	} else {
		line_buffering = false
	}

	var newline *string
	if MS_WINDOWS {
		/* sys.stdin: enable universal newline mode, translate "\r\n" and "\r"
		   newlines to "\n".
		   sys.stdout and sys.stderr: translate "\n" to "\r\n". */
		newline = nil
	} else {
		/* sys.stdin: split lines at "\n".
		   sys.stdout and sys.stderr: don't translate newlines (use "\n"). */
		nl := "\n"
		newline = &nl
	}

	var r io.Reader
	var w io.Writer
	var mode string
	// orochi: the interpreters of the run read and write the stream
	// through the locks of the run's C streams.
	if write_mode != 0 {
		w, _ = f.(io.Writer)
		w = cStdioWriter(tstate.interp.runtime, w)
	} else {
		r, _ = f.(io.Reader)
		r = cStdioReader(tstate.interp.runtime, r)
	}
	stream := newStdioTextStream(tstate, r, w, name, encoding, errors, newline, line_buffering, write_through)
	if stream.IsNULL() {
		return NULL
	}

	if write_mode != 0 {
		mode = "w"
	} else {
		mode = "r"
	}
	text := PyUnicode_FromString(mode)
	if PyObject_SetAttr(tstate, stream, _Py_ID.mode.value(), text) < 0 {
		return NULL
	}
	return stream
}
