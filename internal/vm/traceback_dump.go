// Translates the second half of Python/traceback.c of CPython 3.15.3, the
// dumping of tracebacks that faulthandler and the fatal errors use
// (_Py_DumpDecimal, _Py_DumpHexadecimal, _Py_DumpASCII, dump_frame,
// dump_traceback, _Py_DumpTraceback, write_thread_name, write_thread_id,
// _Py_DumpTracebackThreads, _Py_DumpStack, _Py_InitDumpStack), and
// _Py_DumpExtensionModules of Python/pylifecycle.c with
// _PyModule_IsExtension of Objects/moduleobject.c.
//
// orochi: how this differs from CPython:
//   - The functions write to a Go writer where C writes to a file
//     descriptor (the writers of fatal errors are the run's standard error;
//     faulthandlermodule.go gives the writer of a descriptor). Failed
//     writes are ignored, as _Py_write_noraise's are.
//   - A thread is a goroutine whose identifier is the one of its thread
//     state (see the top of pystate_threads.go), and whose name is the one
//     that _thread.set_name kept (what pthread_getname_np returns in
//     C): the Windows branch is the same.
//   - There is no way to tell that a thread state or a frame is freed
//     (_PyMem_IsPtrFreed): Go's collector never frees what these functions
//     reach. The dumps run without the GIL, as CPython's do (a signal
//     handler or the watchdog thread of dump_traceback_later): the state
//     of a thread that runs Python code at that time may be one step stale.
//   - The C stack of a thread is not available: _Py_DumpStack writes what
//     CPython writes where its C library has no backtrace()
//     (CAN_C_BACKTRACE is not defined). The frames of the Go stack are not
//     the C stack's.
//   - The tstate of the current thread (PyGILState_GetThisThreadState)
//     cannot be found from a goroutine: the callers pass it, and a dump
//     without one has no current thread.

package vm

import (
	"fmt"
	"io"
	"strconv"
)

/* --- Python/traceback.c ------------------------------------------------- */

// MAX_STRING_LENGTH is the longest string that _Py_DumpASCII writes: the
// rest is replaced by "...".
const MAX_STRING_LENGTH = 500

// MAX_FRAME_DEPTH is the greatest number of frames that dump_traceback
// writes for a thread.
const MAX_FRAME_DEPTH = 100

// DEFAULT_MAX_NTHREADS is the greatest number of threads that
// PyUnstable_DumpTracebackThreads writes when its caller gives no limit.
const DEFAULT_MAX_NTHREADS = 100

// _Py_DumpDecimal writes value, in decimal, to fd.
func _Py_DumpDecimal(fd io.Writer, value uint64) {
	putsNoraise(fd, strconv.FormatUint(value, 10))
}

// dump_hexadecimal writes value, in hexadecimal with at least width digits
// (at most as many as a uintptr_t has), to fd.
func dump_hexadecimal(fd io.Writer, value uint64, width int) {
	const size = 8 * 2 // sizeof(uintptr_t) * 2
	if width > size {
		width = size
	}
	/* it's ok if width is negative */
	if width < 0 {
		width = 0
	}
	putsNoraise(fd, fmt.Sprintf("%0*x", width, value))
}

// _Py_DumpHexadecimal writes value, in hexadecimal with width digits, to
// fd.
func _Py_DumpHexadecimal(fd io.Writer, value uint64, width int) {
	dump_hexadecimal(fd, value, width)
}

// _Py_DumpASCII writes the str text to fd: its printable ASCII characters
// as they are and the others as \xHH, \uHHHH or \UHHHHHHHH, at most
// MAX_STRING_LENGTH of them and "..." when there are more. It writes
// nothing for another object.
func _Py_DumpASCII(fd io.Writer, text Value) {
	if !PyUnicode_Check(text) {
		return
	}
	s := asStr(text)

	size := PyUnicode_GET_LENGTH(s)
	truncated := false
	if MAX_STRING_LENGTH < size {
		size = MAX_STRING_LENGTH
		truncated = true
	}

	// Is an ASCII string without a character to escape? It can be written
	// at once.
	done := false
	if PyUnicode_IS_ASCII(s) {
		needEscape := false
		for i := 0; i < size; i++ {
			ch := PyUnicode_READ_CHAR(s, i)
			if !(' ' <= ch && ch <= 126) {
				needEscape = true
				break
			}
		}
		if !needEscape {
			putsNoraise(fd, s.data[:size])
			done = true
		}
	}

	if !done {
		for i := 0; i < size; i++ {
			ch := PyUnicode_READ_CHAR(s, i)
			switch {
			case ' ' <= ch && ch <= 126:
				/* printable ASCII character */
				putsNoraise(fd, string(rune(ch)))
			case ch <= 0xff:
				putsNoraise(fd, "\\x")
				_Py_DumpHexadecimal(fd, uint64(ch), 2)
			case ch <= 0xffff:
				putsNoraise(fd, "\\u")
				_Py_DumpHexadecimal(fd, uint64(ch), 4)
			default:
				putsNoraise(fd, "\\U")
				_Py_DumpHexadecimal(fd, uint64(ch), 8)
			}
		}
	}

	if truncated {
		putsNoraise(fd, "...")
	}
}

/* Write a frame into the file fd: "File "xxx", line xxx in xxx".

   Return 0 on success. Return -1 if the frame is invalid. */

func dump_frame(fd io.Writer, frame *_PyInterpreterFrame) int {
	if frame.owner == FRAME_OWNED_BY_INTERPRETER {
		/* Ignore trampoline frame */
		return 0
	}

	// _PyFrame_SafeGetCode: the executable of a frame is the code object, or
	// None where there is none yet.
	// The thread that runs the frame can take it away at any time.
	executable := objectValue(frame.fExecutable)
	if executable.IsNULL() || !PyCode_Check(executable) {
		return -1
	}
	code := asCode(executable)

	res := 0
	putsNoraise(fd, "  File ")
	if code.coFilename != nil && PyUnicode_Check(code.coFilename.value()) {
		putsNoraise(fd, "\"")
		_Py_DumpASCII(fd, code.coFilename.value())
		putsNoraise(fd, "\"")
	} else {
		putsNoraise(fd, "???")
		res = -1
	}

	putsNoraise(fd, ", line ")
	lasti := _PyInterpreterFrame_LASTI(frame)
	lineno := -1
	if lasti >= 0 {
		lineno = codeLine(code, lasti)
	}
	if lineno >= 0 {
		_Py_DumpDecimal(fd, uint64(lineno))
	} else {
		putsNoraise(fd, "???")
		res = -1
	}

	putsNoraise(fd, " in ")
	if code.coName != nil && PyUnicode_Check(code.coName.value()) {
		_Py_DumpASCII(fd, code.coName.value())
	} else {
		putsNoraise(fd, "???")
		res = -1
	}
	putsNoraise(fd, "\n")
	return res
}

func dump_traceback(fd io.Writer, tstate *ThreadState, write_header bool) {
	if write_header {
		putsNoraise(fd, "Stack (most recent call first):\n")
	}

	frame := tstate.currentFrame
	if frame == nil {
		// orochi: C writes "  <no Python frame>" for a NULL current_frame, which
		// a thread state never has: the chain of its frames ends with base_frame,
		// for which dump_frame writes nothing. Here the chain ends with nil.
		return
	}

	depth := uint(0)
	for {
		if MAX_FRAME_DEPTH <= depth {
			if MAX_FRAME_DEPTH < depth {
				putsNoraise(fd, "plus ")
				_Py_DumpDecimal(fd, uint64(depth))
				putsNoraise(fd, " frames\n")
			}
			break
		}

		// Read frame.previous early since the frame can be reused during
		// dump_frame().
		previous := frame.previous

		if dump_frame(fd, frame) < 0 {
			putsNoraise(fd, "  <invalid frame>\n")
			break
		}

		frame = previous
		if frame == nil {
			break
		}
		depth++
	}
}

// _Py_DumpTraceback dumps the traceback of a Python thread into fd.
//
// The caller is responsible to call PyErr_CheckSignals() to call Python
// signal handlers if signals were received.
func _Py_DumpTraceback(fd io.Writer, tstate *ThreadState) {
	dump_traceback(fd, tstate, true)
}

// write_thread_name writes the name of the thread of tstate: " [name]"
// where it has one.
func write_thread_name(fd io.Writer, tstate *ThreadState) {
	name := tstate.threadName.get()
	if len(name) != 0 {
		putsNoraise(fd, " [")
		putsNoraise(fd, name)
		putsNoraise(fd, "]")
	}
}

// write_thread_id writes the thread identifier of tstate into fd:
// "Current thread 0xHHHH[ name] (most recent call first):\n" if is_current
// is true, "Thread 0xHHHH[ name] (most recent call first):\n" otherwise.
func write_thread_id(fd io.Writer, tstate *ThreadState, is_current bool) {
	if is_current {
		putsNoraise(fd, "Current thread 0x")
	} else {
		putsNoraise(fd, "Thread 0x")
	}
	_Py_DumpHexadecimal(fd, tstate.threadId, 8*2) // sizeof(unsigned long) * 2

	write_thread_name(fd, tstate)

	putsNoraise(fd, " (most recent call first):\n")
}

// _Py_DumpTracebackThreads dumps the traceback of all Python threads of
// interp into fd (the interpreter of current_tstate when interp is nil),
// and marks the thread of current_tstate as the current thread. It
// returns the message of the error that prevented it, or "".
//
// The caller is responsible to call PyErr_CheckSignals() to call Python
// signal handlers if signals were received.
// orochi: CPython finds the current thread state of a call that gives none
// (PyGILState_GetThisThreadState); a goroutine cannot, so such a dump has
// no current thread, and needs interp.
func _Py_DumpTracebackThreads(fd io.Writer, interp *Interpreter, current_tstate *ThreadState) string {
	return PyUnstable_DumpTracebackThreads(fd, interp, current_tstate, 0)
}

// PyUnstable_DumpTracebackThreads is _Py_DumpTracebackThreads with a limit
// of max_threads threads (DEFAULT_MAX_NTHREADS where it is 0): past it, the
// dump ends with "...".
func PyUnstable_DumpTracebackThreads(fd io.Writer, interp *Interpreter, current_tstate *ThreadState, max_threads int) string {
	if max_threads == 0 {
		max_threads = DEFAULT_MAX_NTHREADS
	}
	if interp == nil {
		if current_tstate == nil {
			/* We need the interpreter state to get Python threads */
			return "unable to get the interpreter state"
		}
		interp = current_tstate.interp
	}

	/* Get the current interpreter from the current thread */
	tstate := PyInterpreterState_ThreadHead(interp)
	if tstate == nil {
		return "unable to get the thread head state"
	}

	/* Dump the traceback of each thread */
	nthreads := 0
	for {
		if nthreads != 0 {
			putsNoraise(fd, "\n")
		}
		if nthreads >= max_threads {
			putsNoraise(fd, "...\n")
			break
		}

		write_thread_id(fd, tstate, tstate == current_tstate)
		if tstate == current_tstate && tstate.interp.gc.collecting != 0 {
			putsNoraise(fd, "  Garbage-collecting\n")
		}
		dump_traceback(fd, tstate, false)

		tstate = PyThreadState_Next(tstate)
		nthreads++
		if tstate == nil {
			break
		}
	}

	return ""
}

// _Py_DumpStack dumps the C stack of the current thread into fd.
// orochi: where CPython has no backtrace(), it writes the same two lines
// (see the top of the file).
func _Py_DumpStack(fd io.Writer) {
	putsNoraise(fd, "Current thread's C stack trace (most recent call first):\n")
	putsNoraise(fd, "  <cannot get C stack on this system>\n")
}

// _Py_InitDumpStack initializes the dump of the C stack: there is nothing
// to load.
func _Py_InitDumpStack() {}

/* --- Objects/moduleobject.c, Python/pylifecycle.c ----------------------- */

// _PyModule_IsExtension reports whether obj is a module made from a module
// definition that has methods: a module that C code implements, and here
// the built-in modules whose definition has methods.
func _PyModule_IsExtension(obj Value) bool {
	if !PyModule_Check(obj) {
		return false
	}
	def := asModule(obj).mdDef
	return def != nil && def.MMethods != nil
}

// _Py_DumpExtensionModules dumps the list of extension modules of
// sys.modules, excluding stdlib modules (sys.stdlib_module_names), into fd.
//
// The list is not sorted on purpose.
func _Py_DumpExtensionModules(fd io.Writer, interp *Interpreter) {
	if interp == nil {
		return
	}
	modules := _PyImport_GetModules(interp)
	if modules.IsNULL() || !PyDict_Check(modules) {
		return
	}

	var key, value Value

	// Iterate on the dict of sys instead of looking the name up, as C does
	// to allocate nothing.
	var stdlib_module_names Value
	if interp.sysdict != nil {
		pos := 0
		for _PyDict_Next(interp.sysdict.value(), &pos, &key, &value, nil) {
			if PyUnicode_Check(key) &&
				PyUnicode_CompareWithASCIIString(asStr(key), "stdlib_module_names") == 0 {
				stdlib_module_names = value
				break
			}
		}
	}
	// If we failed to get sys.stdlib_module_names or it's not a frozenset,
	// don't exclude stdlib modules.
	if !stdlib_module_names.IsNULL() && !PyFrozenSet_Check(stdlib_module_names) {
		stdlib_module_names = NULL
	}

	// List extensions
	header := true
	count := 0
	pos := 0
	for _PyDict_Next(modules, &pos, &key, &value, nil) {
		if !PyUnicode_Check(key) {
			continue
		}
		if !_PyModule_IsExtension(value) {
			continue
		}
		// Use the module name from the sys.modules key,
		// don't attempt to get the module object name.
		if !stdlib_module_names.IsNULL() {
			is_stdlib_ext := false

			i := 0
			var item Value
			var hash Py_hash_t
			// if stdlib_module_names is not NULL, it is always a frozenset.
			for _PySet_NextEntry(stdlib_module_names, &i, &item, &hash) {
				if !PyUnicode_Check(item) {
					continue
				}
				length := PyUnicode_GET_LENGTH(asStr(item))
				if dump_str_startswith(asStr(key), asStr(item)) {
					key_len := PyUnicode_GET_LENGTH(asStr(key))
					if key_len == length {
						is_stdlib_ext = true
						break
					}

					// Ignore sub-modules of stdlib packages. For example,
					// ignore "math.integer" if key starts with "math.".
					ch := PyUnicode_READ_CHAR(asStr(key), length)
					if ch == '.' {
						is_stdlib_ext = true
						break
					}
				}
			}
			if is_stdlib_ext {
				// Ignore stdlib extension
				continue
			}
		}

		if header {
			putsNoraise(fd, "\nExtension modules: ")
			header = false
		} else {
			putsNoraise(fd, ", ")
		}

		_Py_DumpASCII(fd, key)
		count++
	}

	if count != 0 {
		putsNoraise(fd, " (total: ")
		_Py_DumpDecimal(fd, uint64(count))
		putsNoraise(fd, ")")
		putsNoraise(fd, "\n")
	}
}

// dump_str_startswith reports whether the str a starts with b, as
// PyUnicode_Tailmatch(a, b, 0, len(b), -1) == 1 does, without a thread state.
func dump_str_startswith(a, b *StrObject) bool {
	n := PyUnicode_GET_LENGTH(b)
	if n > PyUnicode_GET_LENGTH(a) {
		return false
	}
	for i := 0; i < n; i++ {
		if PyUnicode_READ_CHAR(a, i) != PyUnicode_READ_CHAR(b, i) {
			return false
		}
	}
	return true
}
