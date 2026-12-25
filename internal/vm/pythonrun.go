// Translates parts of Python/pythonrun.c of CPython 3.15.3: compiling
// source to a code object and running source files and strings. The
// display of uncaught exceptions is in pythonrun_display.go.
//
// orochi: the parser (internal/parser) and the compiler raise their
// exceptions as *pyerr.Exception values, which frontEnd turns into
// exception objects.

package vm

import (
	"fmt"
	"io"
	"math/big"
	"os"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/compiler"
	"github.com/i2y/orochi/internal/parser"
	"github.com/i2y/orochi/internal/pyerr"
)

// The start symbols of the grammar (Include/compile.h).
const (
	Py_single_input    = 256
	Py_file_input      = 257
	Py_eval_input      = 258
	Py_func_type_input = 345
)

// The flags of compile() (Include/cpython/compile.h).
const (
	PyCF_MASK = CO_FUTURE_DIVISION | CO_FUTURE_ABSOLUTE_IMPORT |
		CO_FUTURE_WITH_STATEMENT | CO_FUTURE_PRINT_FUNCTION |
		CO_FUTURE_UNICODE_LITERALS | CO_FUTURE_BARRY_AS_BDFL |
		CO_FUTURE_GENERATOR_STOP | CO_FUTURE_ANNOTATIONS
	PyCF_MASK_OBSOLETE          = CO_NESTED
	PyCF_SOURCE_IS_UTF8         = 0x0100
	PyCF_DONT_IMPLY_DEDENT      = 0x0200
	PyCF_ONLY_AST               = 0x0400
	PyCF_IGNORE_COOKIE          = 0x0800
	PyCF_TYPE_COMMENTS          = 0x1000
	PyCF_ALLOW_TOP_LEVEL_AWAIT  = 0x2000
	PyCF_ALLOW_INCOMPLETE_INPUT = 0x4000
	PyCF_OPTIMIZED_AST          = 0x8000 | PyCF_ONLY_AST
	PyCF_COMPILE_MASK           = PyCF_ONLY_AST | PyCF_ALLOW_TOP_LEVEL_AWAIT |
		PyCF_TYPE_COMMENTS | PyCF_DONT_IMPLY_DEDENT |
		PyCF_ALLOW_INCOMPLETE_INPUT | PyCF_OPTIMIZED_AST
)

// PyCompilerFlags are the flags of compile() (CPython's PyCompilerFlags).
type PyCompilerFlags struct {
	CfFlags          int // bitmask of CO_xxx flags relevant to future
	CfFeatureVersion int // minor Python version (PyCF_ONLY_AST)
}

// frontEnd connects a run of the parser or the compiler to the
// interpreter: it gives them the interpreter's options, issues their
// warnings, and raises their exceptions.
type frontEnd struct {
	ts *ThreadState
	// raised holds the exceptions that Python code raised while
	// the parser or the compiler ran, by the *pyerr.Exception that stood
	// for each of them there.
	raised map[*pyerr.Exception]Value
}

func newFrontEnd(ts *ThreadState) *frontEnd { return &frontEnd{ts: ts} }

// enter looks at the size of the stack before the parser or the compiler
// calls Python code: their own recursion, thousands of calls deep, is in no
// count, and the Python code can compile again (_Py_EnterRecursiveCallTstate
// looks at each 32nd count only). It returns false with RecursionError.
func (fe *frontEnd) enter() bool { return native_stack_check(fe.ts, " during compilation") == 0 }

// warningModule is the opaque representation of a Python module object in
// the VM-independent parser and compiler packages.
type warningModule struct{ value Value }

func warningModuleValue(module any) Value {
	switch m := module.(type) {
	case nil:
		return NULL
	case warningModule:
		return m.value
	case string:
		return PyUnicode_FromString(m)
	}
	return NULL
}

func opaqueWarningModule(module Value) any {
	if module.IsNULL() {
		return nil
	}
	return warningModule{module}
}

// parserOptions returns the options of the parser: the warnings and
// sys.get_int_max_str_digits(), which the parser reads from the
// interpreter in CPython.
func (fe *frontEnd) parserOptions() *parser.ParserOptions {
	digits := fe.ts.interp.intMaxStrDigits
	if digits == 0 {
		// No limit: the parser takes zero for the default.
		digits = -1
	}
	return &parser.ParserOptions{Warn: fe.warn, IntMaxStrDigits: digits, ParseInt: fe.parseInt, Check: fe.check, Codecs: fe,
		ProgramText: fe.programText, UcnhashCAPI: fe.ucnhashCAPI, Normalize: fe.normalizer()}
}

// ucnhashCAPI imports unicodedata for the \N escape of a string literal
// (parser.ParserOptions.UcnhashCAPI).
func (fe *frontEnd) ucnhashCAPI() *pyerr.Exception {
	if !fe.enter() {
		return fe.standIn(PyErr_GetRaisedException(fe.ts))
	}
	if _PyUnicode_GetNameCAPI(fe.ts) == nil {
		PyErr_Clear(fe.ts)
		return pyerr.New("UnicodeError", "\\N escapes not supported (can't load unicodedata module)")
	}
	return nil
}

// normalizer returns the calls of unicodedata.normalize of
// _PyPegen_new_identifier, which imports the function once per parser
// (init_normalization).
func (fe *frontEnd) normalizer() func(id string) (string, *pyerr.Exception) {
	normalize := NULL
	return func(id string) (string, *pyerr.Exception) {
		ts := fe.ts
		if !fe.enter() {
			return "", fe.standIn(PyErr_GetRaisedException(ts))
		}
		if normalize.IsNULL() {
			if normalize = PyImport_ImportModuleAttrString(ts, "unicodedata", "normalize"); normalize.IsNULL() {
				return "", fe.standIn(PyErr_GetRaisedException(ts))
			}
		}
		id2 := PyObject_Vectorcall(ts, normalize, []Value{PyUnicode_FromString("NFKC"), PyUnicode_FromString(id)}, nil)
		if id2.IsNULL() {
			return "", fe.standIn(PyErr_GetRaisedException(ts))
		}
		if !PyUnicode_Check(id2) {
			PyErr_Format(ts, PyExc_TypeError, "unicodedata.normalize() must return a string, not %.200s", _PyType_Name(Py_TYPE(id2)))
			return "", fe.standIn(PyErr_GetRaisedException(ts))
		}
		return PyUnicode_AsUTF8(asStr(id2)), nil
	}
}

// warn issues a warning of the parser or the compiler as
// PyErr_WarnExplicitObject(category, msg, filename, lineno, module, NULL)
// does. It returns nil, or the exception raised instead: an exception
// whose Type is category when a filter turned the warning into an error
// (which the caller replaces with a SyntaxError, as CPython's callers do
// after PyErr_ExceptionMatches(category) and PyErr_Clear()), or one that
// stands for the exception of the warnings machinery, which raise puts
// back.
func (fe *frontEnd) warn(category, msg, filename string, lineno int, module any) *pyerr.Exception {
	ts := fe.ts
	typ := builtinExceptionByName(category)
	if typ == nil {
		PyErr_Format(ts, PyExc_SystemError, "orochi: unknown warning category %s", category)
	} else if fe.enter() && PyErr_WarnExplicitObject(ts, typ, PyUnicode_FromString(msg), PyUnicode_FromString(filename), lineno, warningModuleValue(module), NULL) == 0 {
		return nil
	}
	exc := PyErr_GetRaisedException(ts)
	if typ != nil && PyErr_GivenExceptionMatches(ts, exc, typeValue(typ)) {
		return pyerr.New(category, msg)
	}
	// The parser asks by name whether the exception is a SyntaxError, or a
	// UnicodeError or another ValueError, whose text it puts into a SyntaxError.
	// A class of the program can have the name of any of them, or of a warning.
	name, text := raisedByCodec, ""
	if PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_SyntaxError)) {
		name = PyExc_SyntaxError.TpName
	} else if PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_ValueError)) {
		name = PyExc_ValueError.TpName
		if PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_UnicodeError)) {
			name = PyExc_UnicodeError.TpName
		}
		if str := PyObject_Str(ts, exc); str.IsNULL() {
			PyErr_Clear(ts)
			text = "unknown error"
		} else {
			text = asStr(str).goString()
		}
	}
	stand := pyerr.New(name, text)
	if fe.raised == nil {
		fe.raised = make(map[*pyerr.Exception]Value)
	}
	fe.raised[stand] = exc
	return stand
}

// check looks for the end of the Run and the memory limit
// (parser.ParserOptions.Check).
func (fe *frontEnd) check() *pyerr.Exception {
	if fe.ts.visitsLook.Load() && cancel_visits(fe.ts, 256, 256) != 0 {
		return fe.standIn(PyErr_GetRaisedException(fe.ts))
	}
	return nil
}

// parseInt converts the decimal digits of an int literal (longWork).
func (fe *frontEnd) parseInt(digits string) (*big.Int, *pyerr.Exception) {
	w := &longWork{ts: fe.ts}
	z := w.parse(digits, 10)
	if w.failed {
		return nil, fe.standIn(PyErr_GetRaisedException(fe.ts))
	}
	return z, nil
}

// raise raises the exception e of the parser or the compiler, which ran
// on the file filename.
func (fe *frontEnd) raise(e *pyerr.Exception, filename Value) {
	exc := fe.exception(e, filename)
	if exc.IsNULL() {
		return
	}
	if e.Metadata != nil && PyType_IsSubtype(Py_TYPE(exc), PyExc_SyntaxError) {
		cast[PySyntaxErrorObject](exc.O).metadata = fe.syntaxMetadata(e.Metadata)
	}
	if _, standIn := fe.raised[e]; !standIn && PyException_GetContext(exc).IsNULL() {
		// The parser and the compiler raise with PyErr_SetObject, which
		// makes the exception being handled the context of the error.
		_PyErr_SetObject(fe.ts, Py_TYPE(exc), exc)
		return
	}
	PyErr_SetRaisedException(fe.ts, exc)
}

// syntaxMetadata returns the tuple that _PyPegen_set_syntax_error_metadata
// (Parser/pegen.c) makes of m.
func (fe *frontEnd) syntaxMetadata(m *pyerr.SyntaxMetadata) Value {
	ts := fe.ts
	theSource := NULL
	if m.SourceSet {
		encoding := "utf-8"
		if m.Encoding != "" {
			encoding = m.Encoding
		}
		theSource = PyUnicode_Decode(ts, m.Source, cstr(encoding), cstring{})
	}
	if theSource.IsNULL() {
		PyErr_Clear(ts)
		theSource = Py_None
	}
	return PyTuple_Pack(MakeInt(int64(m.Lineno)), MakeInt(int64(m.ColOffset)), theSource)
}

// exception returns the exception object for e, or NULL with an
// exception set.
func (fe *frontEnd) exception(e *pyerr.Exception, filename Value) Value {
	ts := fe.ts
	if exc, ok := fe.raised[e]; ok {
		return exc
	}
	var context Value
	if e.Cause != nil {
		if context = fe.exception(e.Cause, filename); context.IsNULL() {
			return NULL
		}
	}
	typ := builtinExceptionByName(e.Type)
	if typ == nil {
		PyErr_Format(ts, PyExc_SystemError, "orochi: unknown exception type %s: %s", e.Type, e.Msg)
		return NULL
	}
	var args Value
	if e.Located && e.AttrsOnly {
		// SyntaxError(msg), then PyErr_RangedSyntaxLocationObject.
		exc := PyObject_Call(ts, typeValue(typ), asTuple(PyTuple_Pack(PyUnicode_FromString(e.Msg))), nil)
		if exc.IsNULL() {
			return NULL
		}
		fn := filename
		if filename.IsNULL() || asStr(filename).goString() != e.Filename {
			fn = PyUnicode_FromString(e.Filename)
		}
		endLineno, endOffset := -1, -1
		if e.EndLinenoSet {
			endLineno = e.EndLineno
		}
		if e.EndOffsetSet {
			endOffset = e.EndOffset
		}
		PyErr_SetRaisedException(ts, exc)
		PyErr_RangedSyntaxLocationObject(ts, fn, e.Lineno, e.Offset, endLineno, endOffset)
		exc = PyErr_GetRaisedException(ts)
		if !context.IsNULL() {
			PyException_SetContext(exc, context)
		}
		return exc
	}
	if e.Located {
		// The arguments of _PyPegen_raise_error_known_location:
		// (msg, (filename, lineno, offset, text, end_lineno, end_offset)).
		fn := filename
		if filename.IsNULL() || asStr(filename).goString() != e.Filename {
			fn = PyUnicode_FromString(e.Filename)
		}
		if e.FilenameNone {
			fn = Py_None
		}
		text := Py_None
		if e.Text != nil {
			text = PyUnicode_FromString(*e.Text)
		}
		var loc Value
		if e.ShortArgs {
			// (filename, lineno, offset, text), as Py_BuildValue("(OiiO)").
			loc = PyTuple_Pack(fn, MakeInt(int64(e.Lineno)), MakeInt(int64(e.Offset)), text)
		} else {
			endLineno, endOffset := Py_None, Py_None
			if e.EndLinenoSet {
				endLineno = MakeInt(int64(e.EndLineno))
			}
			if e.EndOffsetSet {
				endOffset = MakeInt(int64(e.EndOffset))
			}
			loc = PyTuple_Pack(fn, MakeInt(int64(e.Lineno)), MakeInt(int64(e.Offset)), text, endLineno, endOffset)
		}
		args = PyTuple_Pack(PyUnicode_FromString(e.Msg), loc)
	} else if e.Type == "KeyboardInterrupt" && e.Msg == "" {
		args = PyTuple_Pack()
	} else if d := e.Decode; d != nil {
		args = PyTuple_Pack(PyUnicode_FromString(d.Encoding), PyBytes_FromStringAndSize(d.Object),
			MakeInt(int64(d.Start)), MakeInt(int64(d.End)), PyUnicode_FromString(d.Reason))
	} else {
		args = PyTuple_Pack(PyUnicode_FromString(e.Msg))
	}
	exc := PyObject_Call(ts, typeValue(typ), asTuple(args), nil)
	if exc.IsNULL() {
		return NULL
	}
	if e.FilenameAttrSet {
		fn := filename
		if filename.IsNULL() || asStr(filename).goString() != e.FilenameAttr {
			fn = PyUnicode_FromString(e.FilenameAttr)
		}
		if PyObject_SetAttr(ts, exc, _Py_ID.filename.value(), fn) < 0 {
			return NULL
		}
	}
	if !context.IsNULL() {
		PyException_SetContext(exc, context)
	}
	return exc
}

// builtinExceptionByName returns the built-in exception type named name,
// or nil.
func builtinExceptionByName(name string) *TypeObject {
	for _, e := range staticExceptions {
		if e.name == name {
			return e.exc
		}
	}
	return nil
}

// parserFlags converts flags for the parser.
func parserFlags(flags *PyCompilerFlags) *parser.PyCompilerFlags {
	if flags == nil {
		return nil
	}
	return &parser.PyCompilerFlags{CfFlags: flags.CfFlags, CfFeatureVersion: flags.CfFeatureVersion}
}

// _PyParser_ASTFromString parses the source str of the file filename from
// the start symbol start (Parser/peg_api.c). It returns nil with an
// exception set on error.
func _PyParser_ASTFromString(ts *ThreadState, str []byte, filename Value, start int, flags *PyCompilerFlags, module Value) ast.ModTy {
	if PySys_Audit(ts, "compile", str, filename) < 0 {
		return nil
	}
	fe := newFrontEnd(ts)
	opts := fe.parserOptions()
	opts.Module = opaqueWarningModule(module)
	mod, exc := parser.ParseString(str, asStr(filename).goString(), start, parserFlags(flags), opts)
	if exc != nil {
		fe.raise(exc, filename)
		return nil
	}
	return mod
}

// _PyParser_ASTFromFile parses the file fp, named filename, from the
// start symbol start (Parser/peg_api.c). It returns nil with an exception
// set on error.
// orochi: the encoding, the prompts of an interactive file and errcode are
// not arguments: the interactive loop has a function of its own
// (pythonrun_interactive.go), and the file's encoding comes from its coding
// cookie.
func _PyParser_ASTFromFile(ts *ThreadState, fp io.Reader, filename Value, start int, flags *PyCompilerFlags) ast.ModTy {
	if PySys_Audit(ts, "compile", Py_None, filename) < 0 {
		return nil
	}
	fe := newFrontEnd(ts)
	mod, exc := parser.ParseFile(fp, asStr(filename).goString(), start, parserFlags(flags), fe.parserOptions())
	if exc != nil {
		fe.raise(exc, filename)
		return nil
	}
	return mod
}

// _PyAST_Compile compiles mod, the syntax tree of the file filename, to a
// code object (Python/compile.c). It returns nil with an exception set on
// error.
func _PyAST_Compile(ts *ThreadState, mod ast.ModTy, filename Value, flags *PyCompilerFlags, optimize int, module Value) *PyCodeObject {
	fe := newFrontEnd(ts)
	mode := "exec"
	switch mod.(type) {
	case *ast.Expression:
		mode = "eval"
	case *ast.Interactive:
		mode = "single"
	}
	// compiler_setup merges the future features into flags->cf_flags.
	var cf *int
	if flags != nil {
		cf = &flags.CfFlags
	}
	// compiler_setup: c->c_optimize.
	if optimize == -1 {
		optimize = ts.interp.config.OptimizationLevel
	}
	code, exc := compiler.CompileWithModule(mod, asStr(filename).goString(), mode, cf, optimize, nil, fe.warn, opaqueWarningModule(module))
	if exc != nil {
		// The SyntaxErrors of the compiler, the symbol table and the
		// future checks take their text from the file, as
		// _PyErr_RaiseSyntaxError and PyErr_SyntaxLocationObjectFrom do.
		if exc.Located && exc.Text == nil && exc.Lineno > 0 {
			if text := PyErr_ProgramTextObject(ts, filename, exc.Lineno); !text.IsNULL() {
				s := asStr(text).goString()
				exc.Text = &s
			}
		}
		fe.raise(exc, filename)
		return nil
	}
	return _PyCode_FromBytecode(ts, code, asStr(filename))
}

// check_start validates the start symbol of the grammar.
func check_start(ts *ThreadState, start int) int {
	if start == Py_single_input || start == Py_file_input ||
		start == Py_eval_input || start == Py_func_type_input {
		return 0
	}
	PyErr_SetString(ts, PyExc_ValueError, "invalid start argument")
	return -1
}

// _PyRun_String runs str as the code of the file name (or
// "<string>" when name is NULL), parsed from the start symbol start, with
// the globals and locals.
// orochi: the source of a named string goes to linecache with the
// interactive filename, which needs the importers of files of the import
// system (linecache is a source file of Lib/).
func _PyRun_String(ts *ThreadState, str []byte, name Value, start int, globals, locals Value, flags *PyCompilerFlags, generateNewSource bool) Value {
	if check_start(ts, start) < 0 {
		return NULL
	}

	var source Value
	if !name.IsNULL() {
		if importlibExternal(ts) {
			source = PyUnicode_FromString(string(str))
		}
	} else {
		name = _Py_STR.anon_string.value()
	}

	var module Value
	if !globals.IsNULL() && PyDict_GetItemStringRef(ts, globals, "__name__", &module) < 0 {
		return NULL
	}

	mod := _PyParser_ASTFromString(ts, str, name, start, flags, module)
	if mod == nil {
		return NULL
	}
	return run_mod(ts, mod, name, globals, locals, flags, source, generateNewSource)
}

// PyRun_StringFlags runs str, parsed from the start symbol start, with
// the globals and locals.
func PyRun_StringFlags(ts *ThreadState, str []byte, start int, globals, locals Value, flags *PyCompilerFlags) Value {
	return _PyRun_String(ts, str, NULL, start, globals, locals, flags, false)
}

// _PyRun_File runs the file fp, named filename, parsed from the start
// symbol start, with the globals and locals.
func _PyRun_File(ts *ThreadState, fp io.Reader, filename Value, start int, globals, locals Value, closeit bool, flags *PyCompilerFlags) Value {
	if check_start(ts, start) < 0 {
		return NULL
	}

	mod := _PyParser_ASTFromFile(ts, fp, filename, start, flags)

	if closeit {
		if c, ok := fp.(io.Closer); ok {
			c.Close()
		}
	}

	if mod == nil {
		return NULL
	}
	return run_mod(ts, mod, filename, globals, locals, flags, NULL, false)
}

// PyRun_FileExFlags runs the file fp, named filename, parsed from the
// start symbol start, with the globals and locals.
func PyRun_FileExFlags(ts *ThreadState, fp io.Reader, filename string, start int, globals, locals Value, closeit bool, flags *PyCompilerFlags) Value {
	filename_obj := PyUnicode_DecodeFSDefault(ts, filename)
	if filename_obj.IsNULL() {
		PyErr_Print(ts)
		return NULL
	}

	return _PyRun_File(ts, fp, filename_obj, start, globals, locals, closeit, flags)
}

// flush_io_stream flushes the stream sys.<name>, ignoring errors.
func flush_io_stream(ts *ThreadState, name string) {
	var f Value
	if _PySys_GetOptionalAttrString(ts, name, &f) < 0 {
		PyErr_Clear(ts)
	}
	if !f.IsNULL() {
		if _PyFile_Flush(ts, f) < 0 {
			PyErr_Clear(ts)
		}
	}
}

// flush_io flushes sys.stderr and sys.stdout, keeping the exception being
// raised.
func flush_io(ts *ThreadState) {
	exc := PyErr_GetRaisedException(ts)
	flush_io_stream(ts, "stderr")
	flush_io_stream(ts, "stdout")
	PyErr_SetRaisedException(ts, exc)
}

// run_eval_code_obj runs the code co with the globals and locals, giving
// globals the interpreter's builtins as __builtins__ when it has none.
func run_eval_code_obj(ts *ThreadState, co *PyCodeObject, globals, locals Value) Value {
	// Set globals['__builtins__'] if it doesn't exist
	if globals.IsNULL() || !PyAnyDict_Check(globals) {
		PyErr_SetString(ts, PyExc_SystemError,
			"globals must be a real dict or a real frozendict")
		return NULL
	}
	hasBuiltins := PyDict_ContainsString(ts, globals, "__builtins__")
	if hasBuiltins < 0 {
		return NULL
	}
	if hasBuiltins == 0 {
		if PyDict_SetItemString(ts, globals, "__builtins__", ts.interp.builtins.value()) < 0 {
			return NULL
		}
	}

	return PyEval_EvalCode(ts, co.value(), asDict(globals), locals)
}

// get_interactive_filename returns the name under which the source of an
// interactive run goes to linecache: "<stdin-3>" for "<stdin>".
func get_interactive_filename(ts *ThreadState, filename Value, count int) Value {
	f := asStr(filename)
	length := PyUnicode_GET_LENGTH(f)

	if length >= 2 && PyUnicode_READ_CHAR(f, 0) == '<' && PyUnicode_READ_CHAR(f, length-1) == '>' {
		middle := PyUnicode_Substring(f, 1, length-1)
		return PyUnicode_FromFormat(ts, "<%U-%zd>", middle.value(), count)
	}
	return PyUnicode_FromFormat(ts, "%U-%zd", filename, count)
}

// run_mod compiles mod, the syntax tree of the file filename, and runs it
// with the globals and locals. interactiveSrc, when not NULL, is the
// source, which goes to linecache.
func run_mod(ts *ThreadState, mod ast.ModTy, filename, globals, locals Value, flags *PyCompilerFlags, interactiveSrc Value, generateNewSource bool) Value {
	interactiveFilename := filename
	if !interactiveSrc.IsNULL() {
		interp := ts.interp
		if generateNewSource {
			interactiveFilename = get_interactive_filename(ts, filename, interp.interactiveSrcCount)
			interp.interactiveSrcCount++
		}
		if interactiveFilename.IsNULL() {
			return NULL
		}
	}

	var module Value
	if !globals.IsNULL() && PyDict_GetItemStringRef(ts, globals, "__name__", &module) < 0 {
		return NULL
	}

	co := _PyAST_Compile(ts, mod, interactiveFilename, flags, -1, module)
	if co == nil {
		return NULL
	}

	if !interactiveSrc.IsNULL() {
		printTbFunc := PyImport_ImportModuleAttrString(ts, "linecache", "_register_code")
		if printTbFunc.IsNULL() {
			return NULL
		}

		if !PyCallable_Check(printTbFunc) {
			PyErr_SetString(ts, PyExc_ValueError, "linecache._register_code is not callable")
			return NULL
		}

		result := PyObject_CallFunctionObjArgs(ts, printTbFunc, co.value(), interactiveSrc, filename)
		if result.IsNULL() {
			return NULL
		}
	}

	if PySys_Audit(ts, "exec", co.value()) < 0 {
		return NULL
	}

	return run_eval_code_obj(ts, co, globals, locals)
}

// Py_CompileStringObject compiles the source str of the file filename,
// parsed from the start symbol start, to a code object.
func Py_CompileStringObject(ts *ThreadState, str []byte, filename Value, start int, flags *PyCompilerFlags, optimize int) Value {
	return Py_CompileStringObjectWithModule(ts, str, filename, start, flags, optimize, NULL)
}

// Py_CompileStringObjectWithModule is Py_CompileStringObject with the
// module object of CPython 3.15's _Py_CompileString.
func Py_CompileStringObjectWithModule(ts *ThreadState, str []byte, filename Value, start int, flags *PyCompilerFlags, optimize int, module Value) Value {
	if check_start(ts, start) < 0 {
		return NULL
	}

	mod := _PyParser_ASTFromString(ts, str, filename, start, flags, module)
	if mod == nil {
		return NULL
	}
	if flags != nil && flags.CfFlags&PyCF_ONLY_AST != 0 {
		syntax_check_only := flags.CfFlags&PyCF_OPTIMIZED_AST == PyCF_ONLY_AST /* unoptiomized AST */
		if _PyCompile_AstPreprocess(ts, mod, filename, flags, optimize, syntax_check_only, module) < 0 {
			return NULL
		}
		result := PyAST_mod2obj(ts, mod)
		return result
	}
	co := _PyAST_Compile(ts, mod, filename, flags, optimize, module)
	if co == nil {
		return NULL
	}
	return co.value()
}

// Py_CompileStringExFlags is Py_CompileStringObject with the filename as
// a Go string.
func Py_CompileStringExFlags(ts *ThreadState, str []byte, filename string, start int, flags *PyCompilerFlags, optimize int) Value {
	filename_obj := PyUnicode_DecodeFSDefault(ts, filename)
	if filename_obj.IsNULL() {
		return NULL
	}
	return Py_CompileStringObject(ts, str, filename_obj, start, flags, optimize)
}

// maybe_pyc_file reports whether the file filename is a .pyc file: its
// name ends with ".pyc" (CPython also checks the magic number of an
// unnamed file, which orochi does not run).
func maybe_pyc_file(filename Value) bool {
	return PyUnicode_Check(filename) && strings.HasSuffix(asStr(filename).goString(), ".pyc")
}

// _PyRun_SimpleFile runs the file fp, named filename, as the __main__
// module. It returns the result of the module, or NULL when the code
// raised an exception; the caller prints it.
// orochi: __main__.__loader__ is set only once the import system is set
// up.
func _PyRun_SimpleFile(ts *ThreadState, fp io.Reader, filename Value, closeit bool, flags *PyCompilerFlags) Value {
	res := NULL
	setFileName := false
	var dict, v Value

	mainModule := PyImport_AddModuleRef(ts, "__main__")
	if mainModule.IsNULL() {
		goto done
	}
	{
		dict = PyModule_GetDict(ts, mainModule)

		hasFile := PyDict_ContainsString(ts, dict, "__file__")
		if hasFile < 0 {
			goto done
		}
		if hasFile == 0 {
			if PyDict_SetItemString(ts, dict, "__file__", filename) < 0 {
				fmt.Fprintf(sysConfigStderr(ts.interp), "python: failed to set __main__.__file__\n")
				goto done
			}
			setFileName = true
		}

		if maybe_pyc_file(filename) {
			// Try to run a pyc file. First, re-open in binary
			if closeit {
				if c, ok := fp.(io.Closer); ok {
					c.Close()
				}
			}

			pycFp, _ := Py_fopen(ts, filename, "rb")
			if pycFp == nil {
				fmt.Fprintf(sysConfigStderr(ts.interp), "python: Can't reopen .pyc file\n")
				goto done
			}

			if importlibExternal(ts) && set_main_loader(ts, dict, filename, "SourcelessFileLoader") < 0 {
				fmt.Fprintf(sysConfigStderr(ts.interp), "python: failed to set __main__.__loader__\n")
				pycFp.Close()
				goto done
			}
			v = run_pyc_file(ts, pycFp, dict, dict, flags)
		} else {
			// When running from stdin, leave __main__.__loader__ alone
			if (!PyUnicode_Check(filename) || !PyUnicode_EqualToUTF8(filename, "<stdin>")) &&
				importlibExternal(ts) &&
				set_main_loader(ts, dict, filename, "SourceFileLoader") < 0 {
				fmt.Fprintf(sysConfigStderr(ts.interp), "python: failed to set __main__.__loader__\n")
				goto done
			}
			v = _PyRun_File(ts, fp, filename, Py_file_input, dict, dict, closeit, flags)
		}
	}
	flush_io(ts)
	res = v

done:
	if setFileName && !dict.IsNULL() {
		if PyDict_PopString(ts, dict, "__file__", nil) < 0 {
			fmt.Fprintf(sysConfigStderr(ts.interp), "python: failed to delete __main__.__file__\n")
			res = NULL
		}
	}
	return res
}

// PyRun_SimpleFileExFlags runs the file fp, named filename, as the
// __main__ module, printing the exception that ends it. It returns 0, or
// -1 when the file could not be decoded or the code raised an exception.
func PyRun_SimpleFileExFlags(ts *ThreadState, fp io.Reader, filename string, closeit bool, flags *PyCompilerFlags) int {
	filenameObj := PyUnicode_DecodeFSDefault(ts, filename)
	if filenameObj.IsNULL() {
		PyErr_Print(ts)
		return -1
	}
	result := _PyRun_SimpleFile(ts, fp, filenameObj, closeit, flags)
	if result.IsNULL() {
		PyErr_Print(ts)
		return -1
	}
	return 0
}

// run_pyc_file runs the marshalled code object of the .pyc file fp with
// the globals and locals, closing fp. orochi: fp is an *os.File, as
// Py_fopen returns one.
func run_pyc_file(ts *ThreadState, fp *os.File, globals, locals Value, flags *PyCompilerFlags) Value {
	magic := PyMarshal_ReadLongFromFile(ts, fp)
	if magic != PyImport_GetMagicNumber() {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"Bad magic number in .pyc file")
		}
		goto error
	}
	/* Skip the rest of the header. */
	_ = PyMarshal_ReadLongFromFile(ts, fp)
	_ = PyMarshal_ReadLongFromFile(ts, fp)
	_ = PyMarshal_ReadLongFromFile(ts, fp)
	if PyErr_Occurred(ts) != nil {
		goto error
	}
	{
		v := PyMarshal_ReadLastObjectFromFile(ts, fp)
		if v.IsNULL() || !PyCode_Check(v) {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"Bad code object in .pyc file")
			goto error
		}
		fp.Close()
		co := asCode(v)
		v = run_eval_code_obj(ts, co, globals, locals)
		if !v.IsNULL() && flags != nil {
			flags.CfFlags |= int(co.coFlags) & PyCF_MASK
		}
		return v
	}

error:
	fp.Close()
	return NULL
}

// set_main_loader sets __main__.__loader__ to a new loader of the class
// loaderName of importlib._bootstrap_external for filename.
func set_main_loader(ts *ThreadState, d, filename Value, loaderName string) int {
	loaderType := _PyImport_GetImportlibExternalLoader(ts, loaderName)
	if loaderType.IsNULL() {
		return -1
	}

	loader := PyObject_CallFunctionObjArgs(ts, loaderType, _Py_ID.__main__.value(), filename)
	if loader.IsNULL() {
		return -1
	}

	if PyDict_SetItemString(ts, d, "__loader__", loader) < 0 {
		return -1
	}
	return 0
}

// _PyRun_SimpleString runs command as the code of the __main__ module,
// named name (or "<string>" when name is NULL). It returns the result of
// the module, or NULL when the code raised an exception; the caller
// prints it.
func _PyRun_SimpleString(ts *ThreadState, command []byte, name Value, flags *PyCompilerFlags) Value {
	mainModule := PyImport_AddModuleRef(ts, "__main__")
	if mainModule.IsNULL() {
		return NULL
	}
	dict := PyModule_GetDict(ts, mainModule)

	return _PyRun_String(ts, command, name, Py_file_input, dict, dict, flags, false)
}

// PyRun_SimpleStringFlags runs command as the code of the __main__
// module, and prints the exception that ends it. It returns 0, or -1 when
// the code raised an exception.
func PyRun_SimpleStringFlags(ts *ThreadState, command []byte, flags *PyCompilerFlags) int {
	res := _PyRun_SimpleString(ts, command, NULL, flags)
	if res.IsNULL() {
		PyErr_Print(ts)
		return -1
	}
	return 0
}

// importlibExternal reports whether the import system of the interpreter
// of ts imports source files: whether _PyImport_InitExternal has installed
// importlib._bootstrap_external, which importlib._bootstrap keeps as
// _bootstrap_external (None until then).
func importlibExternal(ts *ThreadState) bool {
	importlib := ts.interp.importlib
	if importlib.IsNULL() {
		return false
	}
	external := PyObject_GetAttrString(ts, importlib, "_bootstrap_external")
	if external.IsNULL() {
		PyErr_Clear(ts)
		return false
	}
	return !Is(external, Py_None)
}
