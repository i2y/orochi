// Translates the printing of exceptions of CPython 3.15.3: from
// Python/pythonrun.c, parse_exit_code, _Py_HandleSystemExitAndKeyboardInterrupt,
// handle_system_exit, _PyErr_PrintEx, _PyErr_Print, PyErr_PrintEx,
// PyErr_Print and the C fallback that prints an exception when the
// traceback module cannot (print_exception_* , print_chained,
// _PyErr_Display, PyErr_Display, _PyErr_DisplayException and
// PyErr_DisplayException); from Python/traceback.c, the printing of
// tracebacks (_Py_FindSourceFile, _Py_WriteIndent, display_source_line,
// _Py_DisplaySourceLine, ignore_source_errors, tb_displayline,
// tb_print_line_repeated, tb_printinternal, _PyTraceBack_Print and
// PyTraceBack_Print); and from Python/errors.c, sys.unraisablehook's
// arguments and default hook (UnraisableHookArgsType,
// make_unraisable_hook_args, write_unraisable_exc_file,
// write_unraisable_exc, _PyErr_WriteUnraisableDefaultHook,
// format_unraisable_v and format_unraisable).
//
// orochi: left out is the dumping of tracebacks
// for faulthandler and fatal errors (_Py_DumpTraceback and the rest of the
// second half of traceback.c), which other files translate where needed.
// PyErr_FormatUnraisable and PyErr_WriteUnraisable of errors.c, which
// call format_unraisable_v, are errors.go's. The io module does not exist
// yet: display_source_line reads the source file with os.ReadFile (see
// there). C's stdout and stderr are the run's streams (sysConfigStdout,
// sysConfigStderr of sysmodule.go).

package vm

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"strings"
	"syscall"

	"github.com/i2y/orochi/internal/tokenizer"
)

/* Python/pythonrun.c */

// parse_exit_code stores the exit status that code (SystemExit.code)
// gives in *exitcode_p and returns 1, or returns 0 when code is neither an
// int nor None.
func parse_exit_code(ts *ThreadState, code Value, exitcode_p *int) int {
	if PyLong_Check(code) {
		// gh-125842: Use a long long to avoid an overflow error when `long`
		// is 32-bit. We still truncate the result to an int.
		exitcode := int(int32(PyLong_AsLongLong(ts, code)))
		if exitcode == -1 && PyErr_Occurred(ts) != nil {
			// On overflow or other error, clear the exception and use -1
			// as the exit code to match historical Python behavior.
			PyErr_Clear(ts)
			*exitcode_p = -1
			return 1
		}
		*exitcode_p = exitcode
		return 1
	} else if Is(code, Py_None) {
		*exitcode_p = 0
		return 1
	}
	return 0
}

// _Py_HandleSystemExitAndKeyboardInterrupt handles the exception being
// raised when it is a SystemExit (unless -i was given): it stores the exit
// status in *exitcode_p, printing the code to sys.stderr when it is not an
// int or None, and returns 1. For a KeyboardInterrupt it records that one
// ended the program and returns 0; for other exceptions it returns 0.
func _Py_HandleSystemExitAndKeyboardInterrupt(ts *ThreadState, exitcode_p *int) int {
	if PyErr_ExceptionMatches(ts, PyExc_KeyboardInterrupt) {
		// orochi: _PyRuntime.signals.unhandled_keyboard_interrupt is the
		// run's (an interpreter made without a configuration has no run).
		if runtime := ts.interp.config.runtime; runtime != nil {
			runtime.unhandledKeyboardInterrupt.Store(1)
		}
		return 0
	}

	inspect := _Py_GetConfig(ts).Inspect
	if inspect != 0 {
		/* Don't exit if -i flag was given. This flag is set to 0
		 * when entering interactive mode for inspecting. */
		return 0
	}

	if !PyErr_ExceptionMatches(ts, PyExc_SystemExit) {
		return 0
	}

	cFlush(sysConfigStdout(ts.interp)) // fflush(stdout)

	exc := PyErr_GetRaisedException(ts)

	code := PyObject_GetAttr(ts, exc, _Py_ID.code.value())
	if code.IsNULL() {
		// If the exception has no 'code' attribute, print the exception below
		PyErr_Clear(ts)
	} else if parse_exit_code(ts, code, exitcode_p) != 0 {
		return 1
	} else {
		// If code is not an int or None, print it below
		exc = code
	}

	var sys_stderr Value
	if _PySys_GetOptionalAttr(ts, _Py_ID.stderr.value(), &sys_stderr) < 0 {
		PyErr_Clear(ts)
	} else if !sys_stderr.IsNULL() && !Is(sys_stderr, Py_None) {
		if PyFile_WriteObject(ts, exc, sys_stderr, Py_PRINT_RAW) < 0 {
			PyErr_Clear(ts)
		}
	} else {
		stderr := sysConfigStderr(ts.interp)
		if pyObjectPrint(ts, exc, stderr, Py_PRINT_RAW) < 0 {
			PyErr_Clear(ts)
		}
		cFlush(stderr) // fflush(stderr)
	}
	PySys_WriteStderr(ts, "\n")
	*exitcode_p = 1
	return 1
}

// handle_system_exit exits the run (Py_Exit) when the exception being
// raised is a SystemExit.
func handle_system_exit(ts *ThreadState) {
	var exitcode int
	if _Py_HandleSystemExitAndKeyboardInterrupt(ts, &exitcode) != 0 {
		Py_Exit(ts, exitcode)
	}
}

// _PyErr_PrintEx prints the exception being raised with sys.excepthook
// and clears it; with set_sys_last_vars it also sets sys.last_exc,
// sys.last_type, sys.last_value and sys.last_traceback. A SystemExit
// exits the run instead (handle_system_exit).
func _PyErr_PrintEx(ts *ThreadState, set_sys_last_vars int) {
	var typ, tb, hook Value
	var exc Value
	handle_system_exit(ts)

	exc = PyErr_GetRaisedException(ts) // _PyErr_GetRaisedException
	if exc.IsNULL() {
		goto done
	}
	typ = typeValue(Py_TYPE(exc))
	tb = PyException_GetTraceback(exc)
	if tb.IsNULL() {
		tb = Py_None
	}

	if set_sys_last_vars != 0 {
		if _PySys_SetAttr(ts, _Py_ID.last_exc.value(), exc) < 0 {
			PyErr_Clear(ts)
		}
		/* Legacy version: */
		if _PySys_SetAttr(ts, _Py_ID.last_type.value(), typ) < 0 {
			PyErr_Clear(ts)
		}
		if _PySys_SetAttr(ts, _Py_ID.last_value.value(), exc) < 0 {
			PyErr_Clear(ts)
		}
		if _PySys_SetAttr(ts, _Py_ID.last_traceback.value(), tb) < 0 {
			PyErr_Clear(ts)
		}
	}
	if _PySys_GetOptionalAttr(ts, _Py_ID.excepthook.value(), &hook) < 0 {
		PyErr_Clear(ts)
	}
	if _PySys_Audit(ts, "sys.excepthook", orNone(hook), typ, exc, tb) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_RuntimeError) {
			PyErr_Clear(ts)
			goto done
		}
		PyErr_FormatUnraisable(ts, "Exception ignored in audit hook")
	}
	if !hook.IsNULL() {
		args := []Value{typ, exc, tb}
		result := PyObject_Vectorcall(ts, hook, args, nil)
		if result.IsNULL() {
			handle_system_exit(ts)

			exc2 := PyErr_GetRaisedException(ts) // _PyErr_GetRaisedException
			cFlush(sysConfigStdout(ts.interp))   // fflush(stdout)
			PySys_WriteStderr(ts, "Error in sys.excepthook:\n")
			PyErr_DisplayException(ts, exc2)
			PySys_WriteStderr(ts, "\nOriginal exception was:\n")
			PyErr_DisplayException(ts, exc)
		}
	} else {
		PySys_WriteStderr(ts, "sys.excepthook is missing\n")
		PyErr_DisplayException(ts, exc)
	}

done:
}

// _PyErr_Print is PyErr_Print for ts.
func _PyErr_Print(ts *ThreadState) {
	_PyErr_PrintEx(ts, 1)
}

// PyErr_PrintEx prints the exception being raised (see _PyErr_PrintEx).
// orochi: CPython reads the current thread state.
func PyErr_PrintEx(ts *ThreadState, set_sys_last_vars int) {
	_PyErr_PrintEx(ts, set_sys_last_vars)
}

// PyErr_Print prints the exception being raised with sys.excepthook,
// setting sys.last_exc, and clears it; a SystemExit exits the run.
func PyErr_Print(ts *ThreadState) {
	PyErr_PrintEx(ts, 1)
}

// exception_print_context is the state of a printing of an exception.
type exception_print_context struct {
	file Value
	seen Value // Prevent cycles in recursion
}

// EXCEPTION_TB_HEADER is the first line of a traceback
// (Include/internal/pycore_traceback.h).
const EXCEPTION_TB_HEADER = "Traceback (most recent call last):\n"

func print_exception_invalid_type(ts *ThreadState, ctx *exception_print_context, value Value) int {
	f := ctx.file
	const msg = "TypeError: print_exception(): Exception expected " +
		"for value, "
	if PyFile_WriteString(ts, msg, f) < 0 {
		return -1
	}
	if PyFile_WriteString(ts, Py_TYPE(value).TpName, f) < 0 {
		return -1
	}
	if PyFile_WriteString(ts, " found\n", f) < 0 {
		return -1
	}
	return 0
}

func print_exception_traceback(ts *ThreadState, ctx *exception_print_context, value Value) int {
	f := ctx.file
	err := 0

	tb := PyException_GetTraceback(value)
	if !tb.IsNULL() && !Is(tb, Py_None) {
		header := EXCEPTION_TB_HEADER
		err = _PyTraceBack_Print(ts, tb, header, f)
	}
	return err
}

func print_exception_file_and_line(ts *ThreadState, ctx *exception_print_context, value_p *Value) int {
	f := ctx.file

	var tmp Value
	res := PyObject_GetOptionalAttr(ts, *value_p, _Py_ID.print_file_and_line.value(), &tmp)
	if res <= 0 {
		if res < 0 {
			PyErr_Clear(ts)
		}
		return 0
	}

	var filename Value
	lineno := 0
	v := PyObject_GetAttr(ts, *value_p, _Py_ID.filename.value())
	if v.IsNULL() {
		return -1
	}
	if Is(v, Py_None) {
		filename = _Py_STR.anon_string.value()
	} else {
		filename = v
	}

	line := PyUnicode_FromFormat(ts, "  File \"%S\", line %zd\n", filename, lineno)
	if line.IsNULL() {
		return -1
	}
	if PyFile_WriteObject(ts, line, f, Py_PRINT_RAW) < 0 {
		return -1
	}

	return 0
}

/* Prints the message line: module.qualname[: str(exc)] */
func print_exception_message(ts *ThreadState, ctx *exception_print_context, typ Value, value Value) int {
	f := ctx.file

	if PyErr_GivenExceptionMatches(ts, value, typeValue(PyExc_MemoryError)) {
		// The Python APIs in this function require allocating memory
		// for various objects. If we're out of memory, we can't do that,
		return -1
	}

	modulename := PyObject_GetAttr(ts, typ, _Py_ID.__module__.value())
	if modulename.IsNULL() || !PyUnicode_Check(modulename) {
		PyErr_Clear(ts)
		if PyFile_WriteString(ts, "<unknown>.", f) < 0 {
			return -1
		}
	} else {
		if !_PyUnicode_Equal(asStr(modulename), _Py_ID.builtins) &&
			!_PyUnicode_Equal(asStr(modulename), _Py_ID.__main__) {
			res := PyFile_WriteObject(ts, modulename, f, Py_PRINT_RAW)
			if res < 0 {
				return -1
			}
			if PyFile_WriteString(ts, ".", f) < 0 {
				return -1
			}
		}
	}

	qualname := PyType_GetQualName(ts, asType(typ))
	if qualname.IsNULL() || !PyUnicode_Check(qualname) {
		PyErr_Clear(ts)
		if PyFile_WriteString(ts, "<unknown>", f) < 0 {
			return -1
		}
	} else {
		res := PyFile_WriteObject(ts, qualname, f, Py_PRINT_RAW)
		if res < 0 {
			return -1
		}
	}

	if Is(value, Py_None) {
		return 0
	}

	s := PyObject_Str(ts, value)
	if s.IsNULL() {
		PyErr_Clear(ts)
		if PyFile_WriteString(ts, ": <exception str() failed>", f) < 0 {
			return -1
		}
	} else {
		/* only print colon if the str() of the
		   object is not the empty string
		*/
		if !PyUnicode_Check(s) || PyUnicode_GET_LENGTH(asStr(s)) != 0 {
			if PyFile_WriteString(ts, ": ", f) < 0 {
				return -1
			}
		}
		res := PyFile_WriteObject(ts, s, f, Py_PRINT_RAW)
		if res < 0 {
			return -1
		}
	}

	return 0
}

func print_exception(ts *ThreadState, ctx *exception_print_context, value Value) int {
	f := ctx.file

	if !PyExceptionInstance_Check(value) {
		return print_exception_invalid_type(ts, ctx, value)
	}

	cFlush(sysConfigStdout(ts.interp)) // fflush(stdout)

	if print_exception_traceback(ts, ctx, value) < 0 {
		return -1
	}

	/* grab the type and notes now because value can change below */
	typ := typeValue(Py_TYPE(value))

	if print_exception_file_and_line(ts, ctx, &value) < 0 {
		return -1
	}
	if print_exception_message(ts, ctx, typ, value) < 0 {
		return -1
	}
	if PyFile_WriteString(ts, "\n", f) < 0 {
		return -1
	}
	return 0
}

const cause_message = "The above exception was the direct cause " +
	"of the following exception:\n"

const context_message = "During handling of the above exception, " +
	"another exception occurred:\n"

func print_chained(ts *ThreadState, ctx *exception_print_context, value Value, message string, tag string) int {
	f := ctx.file
	if _Py_EnterRecursiveCall(ts, " in print_chained") != 0 {
		return -1
	}
	res := print_exception_recursive(ts, ctx, value)
	_Py_LeaveRecursiveCall(ts)
	if res < 0 {
		return -1
	}

	if PyFile_WriteString(ts, "\n", f) < 0 {
		return -1
	}
	if PyFile_WriteString(ts, message, f) < 0 {
		return -1
	}
	if PyFile_WriteString(ts, "\n", f) < 0 {
		return -1
	}
	return 0
}

/* Return true if value is in seen or there was a lookup error.
 * Return false if lookup succeeded and the item was not found.
 * We suppress errors because this makes us err on the side of
 * under-printing which is better than over-printing irregular
 * exceptions (e.g., unhashable ones).
 */
func print_exception_seen_lookup(ts *ThreadState, ctx *exception_print_context, value Value) bool {
	check_id := builtin_id_of(value) // PyLong_FromVoidPtr(value)
	if check_id.IsNULL() {
		PyErr_Clear(ts)
		return true
	}

	in_seen := PySet_Contains(ts, ctx.seen, check_id)
	if in_seen == -1 {
		PyErr_Clear(ts)
		return true
	}

	if in_seen == 1 {
		/* value is in seen */
		return true
	}
	return false
}

func print_exception_cause_and_context(ts *ThreadState, ctx *exception_print_context, value Value) int {
	value_id := builtin_id_of(value) // PyLong_FromVoidPtr(value)
	if value_id.IsNULL() || PySet_Add(ts, ctx.seen, value_id) == -1 {
		PyErr_Clear(ts)
		return 0
	}

	if !PyExceptionInstance_Check(value) {
		return 0
	}

	cause := PyException_GetCause(value)
	if !cause.IsNULL() {
		err := 0
		if !print_exception_seen_lookup(ts, ctx, cause) {
			err = print_chained(ts, ctx, cause, cause_message, "cause")
		}
		return err
	}
	if asBaseException(value).suppressContext {
		return 0
	}
	context := PyException_GetContext(value)
	if !context.IsNULL() {
		err := 0
		if !print_exception_seen_lookup(ts, ctx, context) {
			err = print_chained(ts, ctx, context, context_message, "context")
		}
		return err
	}
	return 0
}

func print_exception_recursive(ts *ThreadState, ctx *exception_print_context, value Value) int {
	if _Py_EnterRecursiveCall(ts, " in print_exception_recursive") != 0 {
		return -1
	}
	if !ctx.seen.IsNULL() {
		/* Exception chaining */
		if print_exception_cause_and_context(ts, ctx, value) < 0 {
			goto error
		}
	}
	if print_exception(ts, ctx, value) < 0 {
		goto error
	}

	_Py_LeaveRecursiveCall(ts)
	return 0
error:
	_Py_LeaveRecursiveCall(ts)
	return -1
}

// _PyErr_Display writes the exception value, with its traceback, its
// causes and contexts, to the file-like object file: with the traceback
// module's _print_exception_bltin when it can be imported, else with the
// C fallback above. tb becomes value's traceback when value has none.
func _PyErr_Display(ts *ThreadState, file, unused, value, tb Value) {
	var print_exception_fn, result Value
	var ctx exception_print_context

	if PyExceptionInstance_Check(value) &&
		!tb.IsNULL() && PyTraceBack_Check(tb) {
		/* Put the traceback on the exception, otherwise it won't get
		   displayed.  See issue #18776. */
		cur_tb := PyException_GetTraceback(value)
		if cur_tb.IsNULL() {
			PyException_SetTraceback(ts, value, tb)
		}
	}

	// gh-161863: the interpreter can be not fully initialized when this
	// function is called; it may not be safe to call the import then.
	if ts.interp.importlib.IsNULL() {
		goto fallback
	}

	// Try first with the stdlib traceback module
	print_exception_fn = PyImport_ImportModuleAttrString(ts, "traceback", "_print_exception_bltin")
	if print_exception_fn.IsNULL() || !PyCallable_Check(print_exception_fn) {
		goto fallback
	}

	result = PyObject_CallOneArg(ts, print_exception_fn, value)

	if !result.IsNULL() {
		return
	}
fallback:
	PyErr_Clear(ts)
	ctx.file = file

	/* We choose to ignore seen being possibly NULL, and report
	   at least the main exception (it could be a MemoryError).
	*/
	ctx.seen = PySet_New(ts, NULL)
	if ctx.seen.IsNULL() {
		PyErr_Clear(ts)
	}
	if print_exception_recursive(ts, &ctx, value) < 0 {
		PyErr_Clear(ts)
		stderr := sysConfigStderr(ts.interp)
		pyObjectDump(ts, value, stderr)
		fmt.Fprintf(stderr, "lost sys.stderr\n")
	}

	/* Call file.flush() */
	if _PyFile_Flush(ts, file) < 0 {
		/* Silently ignore file.flush() error */
		PyErr_Clear(ts)
	}
}

// PyErr_Display writes the exception value with its traceback to
// sys.stderr (see _PyErr_Display), or does nothing when sys.stderr is
// None.
func PyErr_Display(ts *ThreadState, unused, value, tb Value) {
	var file Value
	if _PySys_GetOptionalAttr(ts, _Py_ID.stderr.value(), &file) < 0 {
		exc := PyErr_GetRaisedException(ts)
		stderr := sysConfigStderr(ts.interp)
		pyObjectDump(ts, value, stderr)
		fmt.Fprintf(stderr, "lost sys.stderr\n")
		pyObjectDump(ts, exc, stderr)
		return
	}
	if file.IsNULL() {
		stderr := sysConfigStderr(ts.interp)
		pyObjectDump(ts, value, stderr)
		fmt.Fprintf(stderr, "lost sys.stderr\n")
		return
	}
	if Is(file, Py_None) {
		return
	}
	_PyErr_Display(ts, file, NULL, value, tb)
}

// _PyErr_DisplayException writes the exception exc to file.
func _PyErr_DisplayException(ts *ThreadState, file, exc Value) {
	_PyErr_Display(ts, file, NULL, exc, NULL)
}

// PyErr_DisplayException writes the exception exc to sys.stderr.
func PyErr_DisplayException(ts *ThreadState, exc Value) {
	PyErr_Display(ts, NULL, exc, NULL)
}

// cFlush is C's fflush of stdout or stderr: it flushes w when w buffers.
// orochi: the run's streams are Go writers, which mostly do not buffer.
func cFlush(w io.Writer) {
	if f, ok := w.(interface{ Flush() error }); ok {
		_ = f.Flush()
	}
}

// pyObjectPrint writes str(op) (with Py_PRINT_RAW in flags) or repr(op) to
// fp, returning 0, or -1 with an exception. orochi: the body of
// PyObject_Print of Objects/object.c for a Go writer, which object.go does
// not have; there is no reference count to report.
func pyObjectPrint(ts *ThreadState, op Value, fp io.Writer, flags int) int {
	ret := 0
	var write_error error // ferror(fp)
	if PyErr_CheckSignals(ts) != 0 {
		return -1
	}
	if _Py_EnterRecursiveCall(ts, " printing an object") != 0 {
		return -1
	}
	if op.IsNULL() {
		_, write_error = io.WriteString(fp, "<nil>")
	} else {
		var s Value
		if flags&Py_PRINT_RAW != 0 {
			s = PyObject_Str(ts, op)
		} else {
			s = PyObject_Repr(ts, op)
		}
		if s.IsNULL() {
			ret = -1
		} else {
			t, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(s))
			if !ok {
				ret = -1
			} else {
				_, write_error = io.WriteString(fp, t)
			}
		}
	}
	if ret == 0 {
		if write_error != nil {
			stdioSetFromGoError(ts, write_error) // PyErr_SetFromErrno(PyExc_OSError)
			ret = -1
		}
	}
	_Py_LeaveRecursiveCall(ts)
	return ret
}

// pyObjectDump writes what is known of op to fp, for debugging when an
// exception cannot be printed. orochi: the body of _PyObject_Dump of
// Objects/object.c, which object.go does not have; objects are never
// freed while referred to, and there is no reference count, so its
// "object refcount" line is left out.
func pyObjectDump(ts *ThreadState, op Value, fp io.Writer) {
	if op.IsNULL() {
		/* It seems like the object memory has been freed:
		   don't access it to prevent a segmentation fault. */
		// orochi: only NULL is a freed object (_PyObject_IsFreed); Go
		// prints it as 0x0, as macOS's libc does (glibc prints (nil)).
		fmt.Fprintf(fp, "<object at %p is freed>\n", (*Object)(nil))
		return
	}

	/* first, write fields which are the least likely to crash */
	fmt.Fprintf(fp, "object address  : %p\n", op.O)

	typ := Py_TYPE(op)
	fmt.Fprintf(fp, "object type     : %p\n", typ)
	fmt.Fprintf(fp, "object type name: %s\n", typ.TpName)

	/* the most dangerous part */
	fmt.Fprintf(fp, "object repr     : ")

	exc := PyErr_GetRaisedException(ts)

	_ = pyObjectPrint(ts, op, fp, 0)

	PyErr_SetRaisedException(ts, exc)

	fmt.Fprintf(fp, "\n")
}

/* Python/traceback.c */

// MAXPATHLEN is the longest path (Include/osdefs.h: PATH_MAX of the
// system, or MAXPATHLEN of Windows).
var MAXPATHLEN = func() int {
	switch runtime.GOOS {
	case "windows":
		return 256
	case "darwin", "ios", "freebsd", "netbsd", "openbsd", "dragonfly":
		return 1024
	}
	return 4096
}()

// display_read_file returns the contents of the file filename, whose name in
// the file system encoding is path, or ok false.
//
// orochi: it stands for io.open(filename, "rb") and the reads of the file,
// and raises the audit event of io.open: a hook that refuses it hides the
// source line.
func display_read_file(ts *ThreadState, filename Value, path string) (result []byte, ok bool) {
	if filename.IsNULL() ||
		PySys_Audit(ts, "open", filename, PyUnicode_FromString("r"), MakeInt(int64(os.O_RDONLY|syscall.O_CLOEXEC))) < 0 {
		PyErr_Clear(ts)
		return nil, false
	}
	result, err := sandboxReadFile(ts, path)
	return result, err == nil
}

// _Py_FindSourceFile looks for the file named by the last component of
// filename in the directories of sys.path, and returns its contents, or
// ok false.
//
// orochi: it returns the bytes of the file (display_read_file), where
// CPython returns the file opened with io.open(namebuf, "rb"): see
// display_source_line.
func _Py_FindSourceFile(ts *ThreadState, filename Value, namelen int) (result []byte, ok bool) {
	var npath int
	var syspath Value

	filebytes := PyUnicode_EncodeFSDefault(ts, filename)
	if filebytes.IsNULL() {
		PyErr_Clear(ts)
		return nil, false
	}
	filepath := PyBytes_AS_STRING(filebytes)
	if i := strings.IndexByte(filepath, 0); i >= 0 {
		filepath = filepath[:i] // C reads the bytes up to the first NUL
	}

	/* Search tail of filename in sys.path before giving up */
	tail := filepath
	if i := strings.LastIndexByte(filepath, SEP); i >= 0 {
		tail = filepath[i+1:]
	}
	taillen := len(tail)

	if _PySys_GetOptionalAttr(ts, _Py_ID.path.value(), &syspath) < 0 {
		PyErr_Clear(ts)
		return nil, false
	}
	if syspath.IsNULL() || !PyList_Check(syspath) {
		return nil, false
	}
	npath = PyList_Size(ts, syspath)

	for i := 0; i < npath; i++ {
		v := PyList_GetItem(ts, syspath, i)
		if v.IsNULL() {
			PyErr_Clear(ts)
			break
		}
		if !PyUnicode_Check(v) {
			continue
		}
		path := PyUnicode_EncodeFSDefault(ts, v)
		if path.IsNULL() {
			PyErr_Clear(ts)
			continue
		}
		namebuf := PyBytes_AS_STRING(path)
		length := len(namebuf)
		if length+1+taillen >= namelen-1 {
			continue /* Too long */
		}
		if strings.IndexByte(namebuf, 0) >= 0 {
			continue /* v contains '\0' */
		}
		if length > 0 && namebuf[length-1] != SEP {
			namebuf += string(SEP)
		}
		namebuf += tail

		// io.open(namebuf, "rb")
		if binary, ok := display_read_file(ts, PyUnicode_DecodeFSDefaultAndSize(ts, namebuf), namebuf); ok {
			return binary, true
		}
	}
	return nil, false
}

/* Writes indent spaces. Returns 0 on success and non-zero on failure.
 */
func _Py_WriteIndent(ts *ThreadState, indent int, f Value) int {
	const buf = "          "
	for indent > 0 {
		s := buf
		if indent < 10 {
			s = buf[:indent]
		}
		if PyFile_WriteString(ts, s, f) < 0 {
			return -1
		}
		indent -= 10
	}
	return 0
}

// display_source_line writes line lineno of the file filename, without
// its indentation, to f after indent spaces, returning 0, or -1 when the
// line cannot be read (the exception, if any, set). *truncation becomes
// the count of the characters of indentation removed minus indent, and
// *line the line read.
//
// orochi: the io module is not translated: the file is read whole with
// os.ReadFile, where CPython opens it with io.open(filename, "rb") and
// reads its lines with an io.TextIOWrapper with the encoding of its coding
// cookie (UTF-8 by default) and universal newlines. The lines are split
// in the bytes at "\n", "\r\n" and "\r", which the encodings that
// PyUnicode_Decode knows (UTF-8, ASCII and Latin-1) keep as they are, and
// decoded up to line lineno; an encoding that the codec registry would
// give shows no line, as an unknown encoding does in CPython, and a
// decoding error after line lineno, in the part of the file that
// TextIOWrapper decodes with it, does not make the line fail.
func display_source_line(ts *ThreadState, f, filename Value, lineno int, indent int, truncation *int, line *Value) int {
	var i int
	var found_encoding, encoding string
	var binary []byte
	var lineobj Value

	/* open the file */
	if filename.IsNULL() {
		return 0
	}

	/* Do not attempt to open things like <string> or <stdin> */
	// orochi: C asserts that filename is a str.
	if !PyUnicode_Check(filename) {
		return 0
	}
	fn := asStr(filename)
	if PyUnicode_GET_LENGTH(fn) > 0 && PyUnicode_READ_CHAR(fn, 0) == '<' {
		length := PyUnicode_GET_LENGTH(fn)
		if length > 0 && PyUnicode_READ_CHAR(fn, length-1) == '>' {
			return 0
		}
	}

	// binary = io.open(filename, "rb"), which encodes the name with the
	// file system encoding.
	ok := false
	if filebytes := PyUnicode_EncodeFSDefault(ts, filename); filebytes.IsNULL() {
		PyErr_Clear(ts)
	} else {
		binary, ok = display_read_file(ts, filename, PyBytes_AS_STRING(filebytes))
	}
	if !ok {
		binary, ok = _Py_FindSourceFile(ts, filename, MAXPATHLEN+1)
		if !ok {
			return -1
		}
	}

	/* use the right encoding to decode the file as unicode */
	found_encoding = tokenizer.FindEncodingFilename(bytes.NewReader(binary), fn.goString(), newFrontEnd(ts))
	encoding = found_encoding
	if encoding == "" {
		encoding = "utf-8"
	}
	// fob = io.TextIOWrapper(binary, encoding), which fails for an encoding
	// that has no codec. orochi: the codecs are PyUnicode_Decode's, which
	// decode a line feed in each encoding they know.
	if PyUnicode_Decode(ts, "\n", cstr(encoding), cstr("strict")).IsNULL() {
		PyErr_Clear(ts)
		return 0
	}

	/* get the line number lineno */
	rest := binary
	for i = 0; i < lineno; i++ {
		lineobj = NULL
		if len(rest) == 0 {
			// PyFile_GetLine raises EOFError at the end of the file.
			break
		}
		end := bytes.IndexAny(rest, "\r\n")
		var raw []byte
		if end < 0 {
			raw, rest = rest, nil
		} else {
			raw = rest[:end]
			if rest[end] == '\r' && end+1 < len(rest) && rest[end+1] == '\n' {
				rest = rest[end+2:]
			} else {
				rest = rest[end+1:]
			}
		}
		lineobj = PyUnicode_Decode(ts, string(raw), cstr(encoding), cstr("strict"))
		if lineobj.IsNULL() {
			PyErr_Clear(ts)
			break
		}
	}
	if lineobj.IsNULL() || !PyUnicode_Check(lineobj) {
		return -1
	}

	if line != nil {
		*line = lineobj
	}

	/* remove the indentation of the line */
	lineStr := asStr(lineobj)
	for i = 0; i < PyUnicode_GET_LENGTH(lineStr); i++ {
		ch := PyUnicode_READ_CHAR(lineStr, i)
		if ch != ' ' && ch != '\t' && ch != '\014' {
			break
		}
	}
	if i != 0 {
		lineobj = PyUnicode_Substring(lineStr, i, PyUnicode_GET_LENGTH(lineStr)).value()
	}

	if truncation != nil {
		*truncation = i - indent
	}

	/* Write some spaces before the line */
	if _Py_WriteIndent(ts, indent, f) < 0 {
		return -1
	}

	/* finally display the line */
	if PyFile_WriteObject(ts, lineobj, f, Py_PRINT_RAW) < 0 {
		return -1
	}

	if PyFile_WriteString(ts, "\n", f) < 0 {
		return -1
	}

	return 0
}

// _Py_DisplaySourceLine is display_source_line.
func _Py_DisplaySourceLine(ts *ThreadState, f, filename Value, lineno int, indent int, truncation *int, line *Value) int {
	return display_source_line(ts, f, filename, lineno, indent, truncation, line)
}

const _TRACEBACK_SOURCE_LINE_INDENT = 4

func ignore_source_errors(ts *ThreadState) int {
	if PyErr_Occurred(ts) != nil {
		if PyErr_ExceptionMatches(ts, PyExc_KeyboardInterrupt) {
			return -1
		}
		PyErr_Clear(ts)
	}
	return 0
}

func tb_displayline(ts *ThreadState, tb *PyTracebackObject, f, filename Value, lineno int, frame *PyFrameObject, name Value) int {
	if filename.IsNULL() || name.IsNULL() {
		return -1
	}

	line := PyUnicode_FromFormat(ts, "  File \"%U\", line %d, in %U\n", filename, lineno, name)
	if line.IsNULL() {
		return -1
	}

	res := PyFile_WriteObject(ts, line, f, Py_PRINT_RAW)
	if res < 0 {
		return -1
	}

	err := 0

	truncation := _TRACEBACK_SOURCE_LINE_INDENT
	var source_line Value
	rc := display_source_line(ts, f, filename, lineno, _TRACEBACK_SOURCE_LINE_INDENT, &truncation, &source_line)
	if rc != 0 || source_line.IsNULL() {
		/* ignore errors since we can't report them, can we? */
		err = ignore_source_errors(ts)
	}
	return err
}

const TB_RECURSIVE_CUTOFF = 3 // Also hardcoded in traceback.py.

func tb_print_line_repeated(ts *ThreadState, f Value, cnt int64) int {
	cnt -= TB_RECURSIVE_CUTOFF
	var line Value
	if cnt > 1 {
		line = PyUnicode_FromFormat(ts, "  [Previous line repeated %ld more times]\n", cnt)
	} else {
		line = PyUnicode_FromFormat(ts, "  [Previous line repeated %ld more time]\n", cnt)
	}
	if line.IsNULL() {
		return -1
	}
	err := PyFile_WriteObject(ts, line, f, Py_PRINT_RAW)
	return err
}

func tb_printinternal(ts *ThreadState, tb *PyTracebackObject, f Value, limit int64) int {
	var code *PyCodeObject
	var depth int64
	var last_file *StrObject
	last_line := -1
	var last_name *StrObject
	var cnt int64
	tb1 := tb
	for tb1 != nil {
		depth++
		tb1 = tb1.tbNext
	}
	for tb != nil && depth > limit {
		depth--
		tb = tb.tbNext
	}
	for tb != nil {
		code = PyFrame_GetCode(tb.tbFrame)
		tb_lineno := tb.tbLineno
		if tb_lineno == -1 {
			tb_lineno = tb_get_lineno(tb)
		}
		if last_file == nil ||
			code.coFilename != last_file ||
			last_line == -1 || tb_lineno != last_line ||
			last_name == nil || code.coName != last_name {
			if cnt > TB_RECURSIVE_CUTOFF {
				if tb_print_line_repeated(ts, f, cnt) < 0 {
					return -1
				}
			}
			last_file = code.coFilename
			last_line = tb_lineno
			last_name = code.coName
			cnt = 0
		}
		cnt++
		if cnt <= TB_RECURSIVE_CUTOFF {
			if tb_displayline(ts, tb, f, code.coFilename.value(), tb_lineno, tb.tbFrame, code.coName.value()) < 0 {
				return -1
			}

			if PyErr_CheckSignals(ts) < 0 {
				return -1
			}
		}
		tb = tb.tbNext
	}
	if cnt > TB_RECURSIVE_CUTOFF {
		if tb_print_line_repeated(ts, f, cnt) < 0 {
			return -1
		}
	}
	return 0
}

const PyTraceBack_LIMIT = 1000

// _PyTraceBack_Print writes header and the entries of the traceback v (at
// most sys.tracebacklimit of the last ones, 1000 by default) to f.
func _PyTraceBack_Print(ts *ThreadState, v Value, header string, f Value) int {
	var limitv Value
	var limit int64 = PyTraceBack_LIMIT

	if v.IsNULL() {
		return 0
	}
	if !PyTraceBack_Check(v) {
		PyErr_BadInternalCall(ts)
		return -1
	}
	if _PySys_GetOptionalAttrString(ts, "tracebacklimit", &limitv) < 0 {
		return -1
	} else if !limitv.IsNULL() && PyLong_Check(limitv) {
		var overflow int
		limit, overflow = PyLong_AsLongAndOverflow(limitv)
		if overflow > 0 {
			limit = math.MaxInt64 // LONG_MAX
		} else if limit <= 0 {
			return 0
		}
	}

	if PyFile_WriteString(ts, header, f) < 0 {
		return -1
	}

	if tb_printinternal(ts, cast[PyTracebackObject](v.O), f, limit) < 0 {
		return -1
	}

	return 0
}

// PyTraceBack_Print writes the traceback v to f, after the line
// "Traceback (most recent call last):".
func PyTraceBack_Print(ts *ThreadState, v, f Value) int {
	header := EXCEPTION_TB_HEADER
	return _PyTraceBack_Print(ts, v, header, f)
}

/* Python/errors.c: sys.unraisablehook */

const UnraisableHookArgs__doc__ = "UnraisableHookArgs\n" +
	"\n" +
	"Type used to pass arguments to sys.unraisablehook."

// UnraisableHookArgsType is the type of the argument of
// sys.unraisablehook.
var UnraisableHookArgsType TypeObject

var UnraisableHookArgs_fields = []PyStructSequence_Field{
	{"exc_type", "Exception type"},
	{"exc_value", "Exception value"},
	{"exc_traceback", "Exception traceback"},
	{"err_msg", "Error message"},
	{"object", "Object causing the exception"},
}

var UnraisableHookArgs_desc = PyStructSequence_Desc{
	Name:        "UnraisableHookArgs",
	Doc:         UnraisableHookArgs__doc__,
	Fields:      UnraisableHookArgs_fields,
	NInSequence: 5,
}

func init() {
	_PyStructSequence_RegisterBuiltin(&UnraisableHookArgsType, &UnraisableHookArgs_desc, 0)
}

// _PyErr_InitTypes makes the type of the arguments of sys.unraisablehook
// ready in the interpreter of ts, which pycore_init_types of
// Python/pylifecycle.c does for each interpreter before sys exists.
//
// orochi: the static type and the entries of its dict are the process's
// (see _PyStructSequence_InitBuiltinWithFlags), so the calls after the
// first find them made. Until the initialization of the static types
// (initStaticTypes of typeobject.go) calls it, _PySys_InitCore does; an
// interpreter without sys has no such type before then, and
// format_unraisable_v reports the failure to build the hook's arguments.
func _PyErr_InitTypes(ts *ThreadState) PyStatus {
	if _PyStructSequence_InitBuiltin(ts, &UnraisableHookArgsType,
		&UnraisableHookArgs_desc) < 0 {
		return _PyStatus_ERR("failed to initialize UnraisableHookArgs type")
	}
	return _PyStatus_OK()
}

func make_unraisable_hook_args(ts *ThreadState, exc_type, exc_value, exc_tb, err_msg, obj Value) Value {
	args := PyStructSequence_New(ts, &UnraisableHookArgsType)
	if args.IsNULL() {
		return NULL
	}

	pos := 0
	ADD_ITEM := func(exc_type Value) {
		if exc_type.IsNULL() {
			exc_type = Py_None
		}
		PyStructSequence_SET_ITEM(args, pos, exc_type)
		pos++
	}

	ADD_ITEM(exc_type)
	ADD_ITEM(exc_value)
	ADD_ITEM(exc_tb)
	ADD_ITEM(err_msg)
	ADD_ITEM(obj)

	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	return args
}

/*
Default implementation of sys.unraisablehook.

	It can be called to log the exception of a custom sys.unraisablehook.

	Do nothing if sys.stderr attribute doesn't exist or is set to None.
*/
func write_unraisable_exc_file(ts *ThreadState, exc_type, exc_value, exc_tb, err_msg, obj, file Value) int {
	if !obj.IsNULL() && !Is(obj, Py_None) {
		if !err_msg.IsNULL() && !Is(err_msg, Py_None) {
			if PyFile_WriteObject(ts, err_msg, file, Py_PRINT_RAW) < 0 {
				return -1
			}
			if PyFile_WriteString(ts, ": ", file) < 0 {
				return -1
			}
		} else {
			if PyFile_WriteString(ts, "Exception ignored in: ", file) < 0 {
				return -1
			}
		}

		if PyFile_WriteObject(ts, obj, file, 0) < 0 {
			PyErr_Clear(ts)
			if PyFile_WriteString(ts, "<object repr() failed>", file) < 0 {
				return -1
			}
		}
		if PyFile_WriteString(ts, "\n", file) < 0 {
			return -1
		}
	} else if !err_msg.IsNULL() && !Is(err_msg, Py_None) {
		if PyFile_WriteObject(ts, err_msg, file, Py_PRINT_RAW) < 0 {
			return -1
		}
		if PyFile_WriteString(ts, ":\n", file) < 0 {
			return -1
		}
	}

	// Try printing the exception using the stdlib module.
	// If this fails, then we have to use the C implementation.
	print_exception_fn := PyImport_ImportModuleAttrString(ts, "traceback",
		"_print_exception_bltin")
	if !print_exception_fn.IsNULL() && PyCallable_Check(print_exception_fn) {
		result := PyObject_Vectorcall(ts, print_exception_fn, []Value{exc_value, file}, nil)
		ok := !result.IsNULL()
		if ok {
			// Nothing else to do
			return 0
		}
	}
	// traceback module failed, fall back to pure C
	PyErr_Clear(ts)

	if !exc_tb.IsNULL() && !Is(exc_tb, Py_None) {
		if PyTraceBack_Print(ts, exc_tb, file) < 0 {
			/* continue even if writing the traceback failed */
			PyErr_Clear(ts)
		}
	}

	if exc_type.IsNULL() || Is(exc_type, Py_None) {
		return -1
	}

	modulename := PyObject_GetAttr(ts, exc_type, _Py_ID.__module__.value())
	if modulename.IsNULL() || !PyUnicode_Check(modulename) {
		PyErr_Clear(ts)
		if PyFile_WriteString(ts, "<unknown>", file) < 0 {
			return -1
		}
	} else {
		if !_PyUnicode_Equal(asStr(modulename), _Py_ID.builtins) &&
			!_PyUnicode_Equal(asStr(modulename), _Py_ID.__main__) {
			if PyFile_WriteObject(ts, modulename, file, Py_PRINT_RAW) < 0 {
				return -1
			}
			if PyFile_WriteString(ts, ".", file) < 0 {
				return -1
			}
		}
	}

	qualname := PyType_GetQualName(ts, asType(exc_type))
	if qualname.IsNULL() || !PyUnicode_Check(qualname) {
		PyErr_Clear(ts)
		if PyFile_WriteString(ts, "<unknown>", file) < 0 {
			return -1
		}
	} else {
		if PyFile_WriteObject(ts, qualname, file, Py_PRINT_RAW) < 0 {
			return -1
		}
	}

	if !exc_value.IsNULL() && !Is(exc_value, Py_None) {
		if PyFile_WriteString(ts, ": ", file) < 0 {
			return -1
		}
		if PyFile_WriteObject(ts, exc_value, file, Py_PRINT_RAW) < 0 {
			PyErr_Clear(ts)
			if PyFile_WriteString(ts, "<exception str() failed>", file) < 0 {
				return -1
			}
		}
	}

	if PyFile_WriteString(ts, "\n", file) < 0 {
		return -1
	}

	/* Explicitly call file.flush() */
	if _PyFile_Flush(ts, file) < 0 {
		return -1
	}

	return 0
}

func write_unraisable_exc(ts *ThreadState, exc_type, exc_value, exc_tb, err_msg, obj Value) int {
	var file Value
	if _PySys_GetOptionalAttr(ts, _Py_ID.stderr.value(), &file) < 0 {
		return -1
	}
	if file.IsNULL() || Is(file, Py_None) {
		return 0
	}

	res := write_unraisable_exc_file(ts, exc_type, exc_value, exc_tb, err_msg, obj, file)

	return res
}

// _PyErr_WriteUnraisableDefaultHook is sys.unraisablehook's default:
// it writes the unraisable exception that args (an UnraisableHookArgs)
// describes to sys.stderr.
func _PyErr_WriteUnraisableDefaultHook(ts *ThreadState, args Value) Value {
	if !Py_IS_TYPE(args, &UnraisableHookArgsType) {
		PyErr_SetString(ts, PyExc_TypeError, "sys.unraisablehook argument type "+
			"must be UnraisableHookArgs")
		return NULL
	}

	/* Borrowed references */
	exc_type := PyStructSequence_GET_ITEM(args, 0)
	exc_value := PyStructSequence_GET_ITEM(args, 1)
	exc_tb := PyStructSequence_GET_ITEM(args, 2)
	err_msg := PyStructSequence_GET_ITEM(args, 3)
	obj := PyStructSequence_GET_ITEM(args, 4)

	if write_unraisable_exc(ts, exc_type, exc_value, exc_tb, err_msg, obj) < 0 {
		return NULL
	}
	return Py_None
}

/* Call sys.unraisablehook().

   This function can be used when an exception has occurred but there is no way
   for Python to handle it. For example, when a destructor raises an exception
   or during garbage collection (gc.collect()).

   If format is non-NULL, the error message is formatted using format and
   variable arguments as in PyUnicode_FromFormat().
   Otherwise, use "Exception ignored in" error message.

   An exception must be set when calling this function. */
//
// orochi: format "" is C's NULL format.
func format_unraisable_v(ts *ThreadState, format string, va []any, obj Value) {
	var err_msg_str string
	var haveErrMsgStr bool
	var err_msg, hook, hook_args, res Value
	var exc_type, exc_value, exc_tb Value

	_PyErr_Fetch(ts, &exc_type, &exc_value, &exc_tb)

	if exc_type.IsNULL() {
		/* sys.unraisablehook requires that at least exc_type is set */
		goto default_hook
	}

	if exc_tb.IsNULL() {
		frame := PyThreadState_GetFrame(ts)
		if frame != nil {
			exc_tb = _PyTraceBack_FromFrame(ts, NULL, frame)
			if exc_tb.IsNULL() {
				PyErr_Clear(ts)
			}
		}
	}

	_PyErr_NormalizeException(ts, &exc_type, &exc_value, &exc_tb)

	if !exc_tb.IsNULL() && !Is(exc_tb, Py_None) && PyTraceBack_Check(exc_tb) {
		if PyException_SetTraceback(ts, exc_value, exc_tb) < 0 {
			PyErr_Clear(ts)
		}
	}

	if format != "" {
		err_msg = PyUnicode_FromFormat(ts, format, va...)
		if err_msg.IsNULL() {
			PyErr_Clear(ts)
		}
	}

	hook_args = make_unraisable_hook_args(ts, exc_type, exc_value, exc_tb, err_msg, obj)
	if hook_args.IsNULL() {
		err_msg_str, haveErrMsgStr = "Exception ignored while building "+
			"sys.unraisablehook arguments", true
		goto error
	}

	if _PySys_GetOptionalAttr(ts, _Py_ID.unraisablehook.value(), &hook) < 0 {
		haveErrMsgStr = false
		obj = NULL
		goto error
	}
	if hook.IsNULL() {
		goto default_hook
	}

	if _PySys_Audit(ts, "sys.unraisablehook", hook, hook_args) < 0 {
		err_msg_str, haveErrMsgStr = "Exception ignored in audit hook", true
		obj = NULL
		goto error
	}

	if Is(hook, Py_None) {
		goto default_hook
	}

	res = PyObject_CallOneArg(ts, hook, hook_args)
	if !res.IsNULL() {
		goto done
	}

	/* sys.unraisablehook failed: log its error using default hook */
	obj = hook
	haveErrMsgStr = false

error:
	/* err_msg_str and obj have been updated and we have a new exception */
	if !haveErrMsgStr {
		err_msg_str = "Exception ignored in sys.unraisablehook"
	}
	err_msg = PyUnicode_FromString(err_msg_str)
	_PyErr_Fetch(ts, &exc_type, &exc_value, &exc_tb)

default_hook:
	/* Call the default unraisable hook (ignore failure) */
	_ = write_unraisable_exc(ts, exc_type, exc_value, exc_tb, err_msg, obj)

done:
	PyErr_Clear(ts) /* Just in case */
}

// format_unraisable calls sys.unraisablehook for the exception being
// raised in obj, with the message that format and args make (format ""
// for none).
func format_unraisable(ts *ThreadState, obj Value, format string, args ...any) {
	format_unraisable_v(ts, format, args, obj)
}

// PyErr_DisplayExceptionToFile writes the exception exc, with its
// traceback and chained causes, to the file-like object file. It is the
// exported form of _PyErr_DisplayException for embedding APIs that capture
// a traceback without changing process-wide sys.stderr.
func PyErr_DisplayExceptionToFile(ts *ThreadState, file, exc Value) {
	_PyErr_Display(ts, file, NULL, exc, NULL)
}
