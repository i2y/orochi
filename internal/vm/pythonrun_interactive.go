//go:build interactive_pending

// Translates the interactive loop of Python/pythonrun.c of CPython 3.14.6:
// _PyRun_InteractiveLoopObject, PyRun_InteractiveLoopFlags,
// pyrun_one_parse_ast, PyRun_InteractiveOneObjectEx,
// PyRun_InteractiveOneObject and PyRun_InteractiveOneFlags, the basic REPL
// that _PyRun_AnyFileObject (pymain.go) runs for an interactive file; with
// the half of _PyParser_InteractiveASTFromFile of Parser/peg_api.c that
// has Python objects.
//
// orochi: how this differs from CPython, and what is left out:
//   - The file builds only with -tags interactive_pending, until the
//     parser package has the interactive entry point it calls
//     (parser.InteractiveASTFromFile, with the prompt writer and the
//     PySys_WriteStderr of parser.ParserOptions, and prompts that may be
//     NULL in the tokenizer). Without the tag,
//     pythonrun_interactive_pending.go stands for the loop.
//   - There is no PyOS_Readline (Parser/myreadline.c): the tokenizer's
//     interactive input reads the lines of fp itself, as
//     PyOS_StdioReadline does, which is what CPython runs when stdin or
//     stdout is not a terminal: it flushes C's stdout, writes the prompt
//     to C's stderr (stdioReadlinePrompt), and reads a line as fgets
//     does. So there is no line editing, no hook of the readline module
//     (PyOS_ReadlineFunctionPointer) and no PyOS_InputHook, and signals
//     do not interrupt a read.
//   - fp, C's FILE *, is an io.Reader, which the tokenizer reads through a
//     bufio.Reader of tokenizer.BUFSIZ bytes (bufio.NewReaderSize): a
//     *bufio.Reader of that size or more, as C's stdin is (cStdin in
//     pymain.go), is read by each statement from where the previous one
//     stopped, as a FILE is; with another reader, what the tokenizer of a
//     statement read ahead is lost to the next.
//   - There is no arena, and no reference counts: Py_REF_DEBUG's
//     show_ref_count is not there. The parser returns the source it read
//     as bytes, of which _PyParser_InteractiveASTFromFile makes the str
//     interactive_src.
//   - The C strings of the encoding and the prompts (sys.stdin.encoding,
//     sys.ps1 and sys.ps2 as UTF-8) end at their first NUL character, as
//     C's do; an empty encoding is NULL for the parser (whose encoding
//     is a Go string), where C's tokenizer would look up a codec of that
//     name.

package vm

import (
	"io"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/parser"
	"github.com/i2y/orochi/internal/tokenizer"
)

// interactiveLoopTranslated says whether the interactive loop is built:
// the tests of the start-up expect the stand-in's error when it is not.
const interactiveLoopTranslated = true

// _PyRun_InteractiveLoopObject runs the statements of the interactive file
// fp, named filename, one at a time, until the end of the input, printing
// the exceptions they raise; it sets sys.ps1 and sys.ps2 to ">>> " and
// "... " when they are not set. It returns 0, or -1 after more than 16
// MemoryErrors in a row.
func _PyRun_InteractiveLoopObject(ts *ThreadState, fp io.Reader, filename Value, flags *PyCompilerFlags) int {
	local_flags := _PyCompilerFlags_INIT()
	if flags == nil {
		flags = &local_flags
	}

	var v Value
	if _PySys_GetOptionalAttr(ts, internedValue(ts, "ps1"), &v) < 0 {
		PyErr_Print(ts)
		return -1
	}
	if v.IsNULL() {
		v = PyUnicode_FromString(">>> ")
		if v.IsNULL() {
			PyErr_Clear(ts)
		}
		if _PySys_SetAttr(ts, internedValue(ts, "ps1"), v) < 0 {
			PyErr_Clear(ts)
		}
	}
	if _PySys_GetOptionalAttr(ts, internedValue(ts, "ps2"), &v) < 0 {
		PyErr_Print(ts)
		return -1
	}
	if v.IsNULL() {
		v = PyUnicode_FromString("... ")
		if v.IsNULL() {
			PyErr_Clear(ts)
		}
		if _PySys_SetAttr(ts, internedValue(ts, "ps2"), v) < 0 {
			PyErr_Clear(ts)
		}
	}

	err := 0
	var ret int
	nomem_count := 0
	for {
		ret = PyRun_InteractiveOneObjectEx(ts, fp, filename, flags)
		if ret == -1 && PyErr_Occurred(ts) != nil {
			/* Prevent an endless loop after multiple consecutive MemoryErrors
			 * while still allowing an interactive command to fail with a
			 * MemoryError. */
			if PyErr_ExceptionMatches(ts, PyExc_MemoryError) {
				nomem_count++
				if nomem_count > 16 {
					PyErr_Clear(ts)
					err = -1
					break
				}
			} else {
				nomem_count = 0
			}
			PyErr_Print(ts)
			flush_io(ts)
		} else {
			nomem_count = 0
		}
		if ret == tokenizer.E_EOF {
			break
		}
	}
	return err
}

// PyRun_InteractiveLoopFlags is _PyRun_InteractiveLoopObject with the
// filename bytes of the file system's encoding.
func PyRun_InteractiveLoopFlags(ts *ThreadState, fp io.Reader, filename string, flags *PyCompilerFlags) int {
	filename_obj := PyUnicode_DecodeFSDefault(ts, filename)
	if filename_obj.IsNULL() {
		PyErr_Print(ts)
		return -1
	}

	err := _PyRun_InteractiveLoopObject(ts, fp, filename_obj, flags)
	return err
}

// Call _PyParser_ASTFromFile() with sys.stdin.encoding, sys.ps1 and sys.ps2
func pyrun_one_parse_ast(ts *ThreadState, fp io.Reader, filename Value,
	flags *PyCompilerFlags, pmod *ast.ModTy, interactive_src *Value) int {
	// Get sys.stdin.encoding (as UTF-8)
	var attr Value
	var encoding_obj Value
	encoding := cstring{} // NULL
	if isCStdin(ts, fp) { // fp == stdin
		if _PySys_GetOptionalAttr(ts, internedValue(ts, "stdin"), &attr) < 0 {
			PyErr_Clear(ts)
		} else if !attr.IsNULL() && !Is(attr, Py_None) {
			if PyObject_GetOptionalAttr(ts, attr, internedValue(ts, "encoding"), &encoding_obj) < 0 {
				PyErr_Clear(ts)
			} else if !encoding_obj.IsNULL() && PyUnicode_Check(encoding_obj) {
				if s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(encoding_obj)); ok {
					encoding = cstr(cString(s))
				} else {
					PyErr_Clear(ts)
				}
			}
		}
	}

	// Get sys.ps1 (as UTF-8)
	ps1 := cstr("")
	if _PySys_GetOptionalAttr(ts, internedValue(ts, "ps1"), &attr) < 0 {
		PyErr_Clear(ts)
	} else if !attr.IsNULL() {
		ps1_obj := PyObject_Str(ts, attr)
		if ps1_obj.IsNULL() {
			PyErr_Clear(ts)
		} else if PyUnicode_Check(ps1_obj) {
			if s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(ps1_obj)); ok {
				ps1 = cstr(cString(s))
			} else {
				PyErr_Clear(ts)
				ps1 = cstr("")
			}
		}
	}

	// Get sys.ps2 (as UTF-8)
	ps2 := cstr("")
	if _PySys_GetOptionalAttr(ts, internedValue(ts, "ps2"), &attr) < 0 {
		PyErr_Clear(ts)
	} else if !attr.IsNULL() {
		ps2_obj := PyObject_Str(ts, attr)
		if ps2_obj.IsNULL() {
			PyErr_Clear(ts)
		} else if PyUnicode_Check(ps2_obj) {
			if s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(ps2_obj)); ok {
				ps2 = cstr(cString(s))
			} else {
				PyErr_Clear(ts)
				ps2 = cstr("")
			}
		}
	}

	errcode := 0
	*pmod = _PyParser_InteractiveASTFromFile(ts, fp, filename, encoding,
		Py_single_input, ps1, ps2,
		flags, &errcode, interactive_src)

	if *pmod == nil {
		if errcode == tokenizer.E_EOF {
			PyErr_Clear(ts)
			return tokenizer.E_EOF
		}
		return -1
	}
	return 0
}

/* A PyRun_InteractiveOneObject() auxiliary function that does not print the
 * error on failure. */
func PyRun_InteractiveOneObjectEx(ts *ThreadState, fp io.Reader, filename Value,
	flags *PyCompilerFlags) int {
	var mod ast.ModTy
	var interactive_src Value
	parse_res := pyrun_one_parse_ast(ts, fp, filename, flags, &mod, &interactive_src)
	if parse_res != 0 {
		return parse_res
	}

	main_module := PyImport_AddModuleRef(ts, "__main__")
	if main_module.IsNULL() {
		return -1
	}
	main_dict := PyModule_GetDict(ts, main_module) // borrowed ref

	res := run_mod(ts, mod, filename, main_dict, main_dict, flags, interactive_src, true)
	if res.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		if PyType_IsSubtype(Py_TYPE(exc), PyExc_SyntaxError) {
			/* fix "text" attribute */
			// assert(interactive_src != NULL)
			xs := PyUnicode_Splitlines(ts, interactive_src, true)
			if xs.IsNULL() {
				goto error
			}
			exc_lineno := PyObject_GetAttr(ts, exc, internedValue(ts, "lineno"))
			if exc_lineno.IsNULL() {
				goto error
			}
			n := PyLong_AsInt(ts, exc_lineno)
			if n <= 0 || n > PyList_GET_SIZE(asList(xs)) {
				goto error
			}
			line := PyList_GET_ITEM(asList(xs), n-1)
			PyObject_SetAttr(ts, exc, internedValue(ts, "text"), line)
		}
	error:
		PyErr_SetRaisedException(ts, exc)
		return -1
	}

	flush_io(ts)
	return 0
}

// PyRun_InteractiveOneObject reads and runs one statement of the
// interactive file fp, named filename, printing the exception it raises.
// It returns 0, E_EOF at the end of the input, or -1 when the statement
// could not be read or raised an exception.
func PyRun_InteractiveOneObject(ts *ThreadState, fp io.Reader, filename Value, flags *PyCompilerFlags) int {
	var res int

	res = PyRun_InteractiveOneObjectEx(ts, fp, filename, flags)
	if res == -1 {
		PyErr_Print(ts)
		flush_io(ts)
	}
	return res
}

// PyRun_InteractiveOneFlags is PyRun_InteractiveOneObject with the
// filename bytes of the file system's encoding.
func PyRun_InteractiveOneFlags(ts *ThreadState, fp io.Reader, filename_str string, flags *PyCompilerFlags) int {
	var filename Value
	var res int

	filename = PyUnicode_DecodeFSDefault(ts, filename_str)
	if filename.IsNULL() {
		PyErr_Print(ts)
		return -1
	}
	res = PyRun_InteractiveOneObject(ts, fp, filename, flags)
	return res
}

/* --- Parser/peg_api.c ------------------------------------------- */

// _PyParser_InteractiveASTFromFile parses the file fp, named filename_ob,
// from the start symbol mode, with the encoding enc and, when ps1 or ps2
// is not NULL, as interactive input with those prompts. It returns the
// syntax tree and stores the source it read in *interactive_src, or
// returns nil with an exception set; at the end of the input it sets
// *errcode to E_EOF (with a SyntaxError set, which the caller clears).
// orochi: the audit event and the Python objects are this half's; the
// parser package parses (parser.InteractiveASTFromFile), with the frontEnd
// of pythonrun.go for its warnings and errors.
func _PyParser_InteractiveASTFromFile(ts *ThreadState, fp io.Reader, filename_ob Value, enc cstring,
	mode int, ps1, ps2 cstring,
	flags *PyCompilerFlags, errcode *int,
	interactive_src *Value) ast.ModTy {
	if PySys_Audit(ts, "compile", Py_None, filename_ob) < 0 {
		return nil
	}
	fe := newFrontEnd(ts)
	opts := fe.parserOptions()
	opts.PromptWriter = stdioReadlinePrompt{ts.interp}
	opts.WriteStderr = func(s string) { PySys_WriteStderr(ts, "%s", s) }
	var src []byte
	mod, exc := parser.InteractiveASTFromFile(fp, asStr(filename_ob).goString(), enc.s, mode,
		cstringPtr(ps1), cstringPtr(ps2), parserFlags(flags), errcode, &src, opts)
	if exc != nil {
		fe.raise(exc, filename_ob)
		return nil
	}
	if mod == nil {
		return nil
	}
	if src != nil && interactive_src != nil {
		*interactive_src = PyUnicode_DecodeUTF8(ts, string(src), cstring{})
		if (*interactive_src).IsNULL() {
			return nil
		}
	}
	return mod
}

// cstringPtr returns the C string c as the parser takes it: nil for NULL.
func cstringPtr(c cstring) *string {
	if c.isNULL() {
		return nil
	}
	return &c.s
}

/* --- Parser/myreadline.c ---------------------------------------- */

// stdioReadlinePrompt writes the prompts of the tokenizer's interactive
// input as PyOS_StdioReadline does: it flushes C's stdout, writes the
// prompt to C's stderr and flushes it (C's streams are those of the run of
// interp: sysConfigStdout and sysConfigStderr).
type stdioReadlinePrompt struct{ interp *Interpreter }

func (p stdioReadlinePrompt) Write(prompt []byte) (int, error) {
	cFlush(sysConfigStdout(p.interp))
	stderr := sysConfigStderr(p.interp)
	n, err := stderr.Write(prompt)
	cFlush(stderr)
	return n, err
}
