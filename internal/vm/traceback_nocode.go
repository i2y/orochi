// The text of an exception, made without running Python code: orochi's own.
// It is what the public package shows for an exception whose formatting by
// the traceback module was interrupted (the epilogue of a Run, cancel.go),
// as an exception can be made so that its formatting never ends: with a
// __str__, a __cause__ or a file name of its own, or by a program that puts
// a function in place of the traceback module's.
//
// The text is that of the C fallback of pythonrun_display.go
// (_PyErr_Display without the traceback module: the chained exceptions, the
// entries of the tracebacks with their source lines, the message lines).
// The difference is that nothing here calls a method, looks an attribute
// up, imports or writes to a Python file: it reads the fields of the
// objects.
//   - str(exc) is taken only from the str methods of the built-in
//     exceptions, for arguments that are exactly str, int, bool, float or
//     None. For the others the message is that of an exception whose str()
//     fails.
//   - The module of a type is read from the entries of its dict.
//   - The source lines are read from regular files, opened under the
//     sandbox of the interpreter, as UTF-8. The sources that only an
//     importer or linecache has are not shown.
//
// Its time is bounded: it writes the chained exceptions nearest to the
// exception, the last entries of each traceback and the lines of files up
// to a size (noCodeMaxChain, PyTraceBack_LIMIT, noCodeMaxSource).

package vm

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// noCodeMaxChain is the greatest number of exceptions of a chain that
	// PyErr_FormatExceptionNoCode writes.
	noCodeMaxChain = 100
	// noCodeMaxEntries is the greatest number of entries of all its
	// tracebacks.
	noCodeMaxEntries = 10 * PyTraceBack_LIMIT
	// noCodeMaxSource is the greatest size of the source files that it
	// reads, all together.
	noCodeMaxSource = 8 << 20
	// noCodeMaxArgs is the greatest number of arguments of an exception
	// whose str() it makes.
	noCodeMaxArgs = 10
)

// noCodeStrFailed is what is shown for an exception whose str() fails.
const noCodeStrFailed = "<exception str() failed>"

// PyErr_FormatExceptionNoCode returns the text of the exception exc with its
// traceback and its chained exceptions, without running Python code (see
// the top of the file). message, when it is not empty, is str(exc), which
// the caller has.
func PyErr_FormatExceptionNoCode(ts *ThreadState, exc Value, message string) string {
	if exc.IsNULL() || !PyExceptionInstance_Check(exc) {
		return ""
	}
	p := noCodePrinter{ts: ts, entries: noCodeMaxEntries, sourceLeft: noCodeMaxSource}

	// The chain, from exc back to the first exception
	// (print_exception_cause_and_context).
	type link struct {
		exc     Value
		message string // between it and the exception that it led to
	}
	chain := []link{{exc: exc}}
	seen := map[*Object]bool{exc.O: true}
	for len(chain) < noCodeMaxChain {
		value := chain[len(chain)-1].exc
		next, message := PyException_GetCause(value), cause_message
		if next.IsNULL() {
			if asBaseException(value).suppressContext {
				break
			}
			next, message = PyException_GetContext(value), context_message
		}
		if next.IsNULL() || !PyExceptionInstance_Check(next) || seen[next.O] {
			break
		}
		seen[next.O] = true
		chain = append(chain, link{next, message})
	}
	for i, l := range slices.Backward(chain) {
		if i == 0 {
			p.exception(l.exc, message)
			break
		}
		p.exception(l.exc, "")
		p.WriteString("\n" + l.message + "\n")
	}
	return p.String()
}

// noCodePrinter is the state of a PyErr_FormatExceptionNoCode.
type noCodePrinter struct {
	strings.Builder
	ts         *ThreadState
	entries    int                 // the entries of tracebacks that may still be written
	sources    map[string][][]byte // the lines of the files read
	sourceLeft int64               // the size of the files that may still be read
}

// exception writes the traceback and the message line of value
// (print_exception). message is str(value), or "" to make it.
func (p *noCodePrinter) exception(value Value, message string) {
	if tb := PyException_GetTraceback(value); !tb.IsNULL() && PyTraceBack_Check(tb) {
		p.WriteString(EXCEPTION_TB_HEADER)
		p.traceback(asTraceback(tb))
	}
	typ := Py_TYPE(value)
	if PyType_IsSubtype(typ, PyExc_SyntaxError) {
		// print_exception_file_and_line
		self := cast[PySyntaxErrorObject](value.O)
		if !self.filename.IsNULL() && PyUnicode_Check(self.filename) &&
			!self.lineno.IsNULL() && PyLong_CheckExact(self.lineno) {
			lineno, _ := PyLong_AsLongAndOverflow(self.lineno)
			fmt.Fprintf(p, "  File \"%s\", line %d\n", asStr(self.filename).goString(), lineno)
		}
	}
	p.WriteString(noCodeTypeName(typ))
	if message == "" {
		message = noCodeExceptionStr(p.ts, value)
	}
	if message != "" {
		p.WriteString(": " + message)
	}
	p.WriteString("\n")
}

// traceback writes the entries of tb (tb_printinternal).
func (p *noCodePrinter) traceback(tb *PyTracebackObject) {
	depth := 0
	for t := tb; t != nil; t = t.tbNext {
		depth++
	}
	for ; tb != nil && depth > PyTraceBack_LIMIT; depth-- {
		tb = tb.tbNext
	}
	var lastFile, lastName *StrObject
	lastLine, count := -1, 0
	repeated := func() {
		if n := count - TB_RECURSIVE_CUTOFF; n > 1 {
			fmt.Fprintf(p, "  [Previous line repeated %d more times]\n", n)
		} else if n == 1 {
			p.WriteString("  [Previous line repeated 1 more time]\n")
		}
	}
	for ; tb != nil; tb = tb.tbNext {
		code := PyFrame_GetCode(tb.tbFrame)
		lineno := tb.tbLineno
		if lineno == -1 {
			lineno = tb_get_lineno(tb)
		}
		if lastFile == nil || code.coFilename != lastFile || lastLine == -1 || lineno != lastLine ||
			lastName == nil || code.coName != lastName {
			repeated()
			lastFile, lastLine, lastName, count = code.coFilename, lineno, code.coName, 0
		}
		count++
		if count > TB_RECURSIVE_CUTOFF {
			continue
		}
		if p.entries == 0 {
			return
		}
		p.entries--
		filename := code.coFilename.goString()
		fmt.Fprintf(p, "  File \"%s\", line %d, in %s\n", filename, lineno, code.coName.goString())
		if line := p.sourceLine(filename, lineno); line != "" {
			p.WriteString(strings.Repeat(" ", _TRACEBACK_SOURCE_LINE_INDENT) + line + "\n")
		}
	}
	repeated()
}

// sourceLine returns line lineno of the source file filename without its
// indentation, or "" when it cannot be read (display_source_line).
func (p *noCodePrinter) sourceLine(filename string, lineno int) string {
	if filename == "" || filename[0] == '<' && filename[len(filename)-1] == '>' {
		return ""
	}
	lines, ok := p.sources[filename]
	if !ok {
		if data, err := readRegularFile(p.ts, filename, p.sourceLeft); err == nil {
			p.sourceLeft -= int64(len(data))
			data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
			data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
			data = bytes.ReplaceAll(data, []byte("\r"), []byte("\n"))
			lines = bytes.Split(data, []byte("\n"))
		}
		if p.sources == nil {
			p.sources = map[string][][]byte{}
		}
		p.sources[filename] = lines
	}
	if lineno < 1 || lineno > len(lines) || !utf8.Valid(lines[lineno-1]) {
		return ""
	}
	return strings.TrimLeft(string(lines[lineno-1]), " \t\f")
}

// noCodeTypeName returns the name of typ in a message line: its module,
// unless that is builtins or __main__, and its qualified name
// (print_exception_message).
func noCodeTypeName(typ *TypeObject) string {
	if typ.TpFlags&Py_TPFLAGS_HEAPTYPE == 0 {
		return strings.TrimPrefix(typ.TpName, "builtins.")
	}
	module := "<unknown>"
	if typ.TpDict != nil {
		// A lookup could call the __eq__ of another key of the dict.
		var pos int
		var key, value Value
		for PyDict_Next(typ.TpDict.value(), &pos, &key, &value) {
			if PyUnicode_CheckExact(key) && unicode_eq(asStr(key), _Py_ID.__module__) {
				if PyUnicode_Check(value) {
					module = asStr(value).goString()
				}
				break
			}
		}
	}
	name := typ.TpName
	if typ.HtQualname != nil {
		name = typ.HtQualname.goString()
	}
	if module == "builtins" || module == "__main__" {
		return name
	}
	return module + "." + name
}

// noCodeExceptionStr returns str(value) when a built-in type makes it, of
// arguments whose str() and repr() run no Python code, else
// noCodeStrFailed.
func noCodeExceptionStr(ts *ThreadState, value Value) string {
	typ := Py_TYPE(value)
	self := asBaseException(value)
	if self.args == nil {
		return noCodeStrFailed
	}
	fields := self.args.ObItem
	switch {
	case slotIs(&typ.TpStr, BaseException_str), slotIs(&typ.TpStr, KeyError_str):
	case slotIs(&typ.TpStr, ImportError_str):
		fields = append(slices.Clip(fields), cast[PyImportErrorObject](value.O).msg)
	case slotIs(&typ.TpStr, OSError_str):
		e := cast[PyOSErrorObject](value.O)
		fields = append(slices.Clip(fields), e.myerrno, e.strerror, e.filename, e.filename2)
	case slotIs(&typ.TpStr, SyntaxError_str):
		fields = append(slices.Clip(fields), cast[PySyntaxErrorObject](value.O).msg)
	default:
		return noCodeStrFailed
	}
	if len(fields) > noCodeMaxArgs {
		return noCodeStrFailed
	}
	for _, v := range fields {
		if !noCodeSafe(v) {
			return noCodeStrFailed
		}
	}
	// The repr() of the arguments is not to raise the interrupt
	// (cancel_visit), which has ended the other formatting.
	ts.recursionHeadroom++
	s := typ.TpStr(ts, value)
	ts.recursionHeadroom--
	if s.IsNULL() || !PyUnicode_Check(s) {
		PyErr_Clear(ts)
		return noCodeStrFailed
	}
	return asStr(s).goString()
}

// noCodeSafe reports whether str(v) and repr(v) run no Python code and take
// no long time.
func noCodeSafe(v Value) bool {
	switch {
	case v.IsNULL(), Is(v, Py_None), PyUnicode_CheckExact(v), PyBool_Check(v), PyFloat_CheckExact(v):
		return true
	case PyLong_CheckExact(v):
		_, overflow := PyLong_AsLongAndOverflow(v)
		return overflow == 0
	}
	return false
}
