// Package pyerr describes the Python exceptions and warnings that code running
// before the object model exists (the tokenizer, the parser, the compiler)
// raises. The runtime turns an Exception into an exception object of the type
// it names.
//
// The translated CPython code raises an exception where the C code calls
// PyErr_SetObject or PyErr_Format and returns the error value; here it stores
// an *Exception in its state (or returns it) instead.
package pyerr

import "fmt"

// Exception is a Python exception: the name of its type in builtins and its
// arguments.
type Exception struct {
	// Type is the name of the exception type in builtins, such as
	// "SyntaxError", "IndentationError", "TabError", "_IncompleteInputError",
	// "ValueError", "UnicodeDecodeError", "OverflowError", "MemoryError",
	// "RecursionError" or "SystemError".
	Type string
	Msg  string

	// Located tells whether the exception carries the location arguments of
	// a SyntaxError, args[1] = (filename, lineno, offset, text, end_lineno,
	// end_offset).
	Located bool
	// AttrsOnly tells, for a located exception, that CPython sets the
	// location on the exception's attributes (PyErr_RangedSyntaxLocationObject,
	// as symtable.c's SET_ERROR_LOCATION and future.c do) rather than in its
	// arguments: args stays (msg,), and the text comes from the file.
	AttrsOnly bool
	Filename  string
	// FilenameNone tells that args[1][0] is None: the tokenizer raised the
	// error while it had no filename yet, as _syntaxerror_range does with a
	// NULL tok->filename.
	FilenameNone bool
	// FilenameAttr, when FilenameAttrSet is true, is set as the exception's
	// filename attribute once it is built, as _PyTokenizer_raise_init_error
	// does to a SyntaxError that it receives, leaving its arguments alone.
	FilenameAttr    string
	FilenameAttrSet bool
	// ShortArgs tells that args[1] has four items, (filename, lineno,
	// offset, text), and so the exception has no end location.
	ShortArgs bool
	Lineno    int
	Offset    int     // 1-based, in characters (code points) of Text, as SyntaxError.offset
	Text      *string // the source line, or nil for None
	EndLineno int
	EndOffset int

	// EndLinenoSet and EndOffsetSet tell whether EndLineno and EndOffset
	// are present. CPython uses None for absent end locations, and zero
	// would be a meaningful value here nowhere else except lineno, so the
	// presence bits keep None distinct from an integer.
	EndLinenoSet bool
	EndOffsetSet bool

	// Decode holds the other arguments of a UnicodeDecodeError, whose Msg is
	// its str(), where it is known: the parser raises some as they are.
	Decode *DecodeError

	// Metadata, when not nil, is what the parser sets as the _metadata of a
	// SyntaxError (_PyPegen_set_syntax_error_metadata).
	Metadata *SyntaxMetadata

	// Cause is the exception this one replaced, if any (its __context__).
	Cause *Exception
}

// DecodeError holds the arguments of a UnicodeDecodeError.
type DecodeError struct {
	Encoding   string
	Object     string
	Start, End int
	Reason     string
}

// SyntaxMetadata is the _metadata of a SyntaxError that the parser raises:
// the start of the last statement that it parsed, and the source.
type SyntaxMetadata struct {
	Lineno    int
	ColOffset int
	// Source is the source in the tokenizer's memory, when SourceSet is
	// true; the runtime decodes it from Encoding ("" for NULL: as UTF-8),
	// and gives None for a source that is not set or does not decode.
	Source    string
	SourceSet bool
	Encoding  string
}

// Matches reports whether e is of the class typ or of a subclass of it,
// as PyErr_GivenExceptionMatches does, for the classes that the tokenizer
// and the parser raise and test. It is false for a nil e.
func (e *Exception) Matches(typ string) bool {
	if e == nil {
		return false
	}
	if e.Type == typ {
		return true
	}
	switch typ {
	case "SyntaxError":
		return e.Type == "IndentationError" || e.Type == "TabError" || e.Type == "_IncompleteInputError"
	case "UnicodeError":
		return e.Type == "UnicodeDecodeError" || e.Type == "UnicodeEncodeError"
	case "ValueError":
		return e.Type == "UnicodeError" || e.Type == "UnicodeDecodeError" || e.Type == "UnicodeEncodeError"
	case "LookupError":
		return e.Type == "KeyError" || e.Type == "IndexError"
	}
	return false
}

// Error formats the exception as str() of the exception object does: a
// SyntaxError with a location reads "msg (filename, line N)".
func (e *Exception) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Located {
		switch {
		case e.Filename != "" && e.Lineno != 0:
			return fmt.Sprintf("%s: %s (%s, line %d)", e.Type, e.Msg, e.Filename, e.Lineno)
		case e.Filename != "":
			return fmt.Sprintf("%s: %s (%s)", e.Type, e.Msg, e.Filename)
		case e.Lineno != 0:
			return fmt.Sprintf("%s: %s (line %d)", e.Type, e.Msg, e.Lineno)
		}
	}
	return e.Type + ": " + e.Msg
}

// CompileRecursionLimit bounds the depth of the recursion of the passes of
// the compiler over a syntax tree: the preprocessing (astfold_expr,
// astfold_stmt, astfold_pattern), the symbol table (symtable_visit_stmt,
// symtable_visit_expr, symtable_visit_type_param, symtable_visit_pattern)
// and the code generation (codegen_visit_expr), where CPython's
// ENTER_RECURSIVE (Py_EnterRecursiveCall(" during compilation")) raises
// RecursionError as the C stack nears its end. orochi: Go grows a
// goroutine's stack until it ends the process, so a count of the levels
// stands in for the stack, as the C recursion limit of the runtime
// (internal/vm), which has the same value, does for its Go code. Left-
// recursive constructs, such as a long chain of + or of attributes, make
// trees that deep without deep recursion in the parser.
const CompileRecursionLimit = 10000

// CompileRecursionError returns the exception of a pass of the compiler
// that reached CompileRecursionLimit.
func CompileRecursionError() *Exception {
	return New("RecursionError", "maximum recursion depth exceeded during compilation")
}

// New returns an exception of the type typ with the message msg.
func New(typ, msg string) *Exception {
	return &Exception{Type: typ, Msg: msg}
}

// Newf returns an exception of the type typ whose message is formatted.
func Newf(typ, format string, args ...any) *Exception {
	return &Exception{Type: typ, Msg: fmt.Sprintf(format, args...)}
}

// WarnExplicitFunc issues a warning as PyErr_WarnExplicitObject(category,
// msg, filename, lineno, module, NULL) does. module is opaque to the
// parser and compiler; the caller that supplies the callback gives it a meaning. It returns nil, or the exception
// that the warning machinery raised instead: an exception whose Type is
// category when a filter turns the warning into an error.
type WarnExplicitFunc func(category, msg, filename string, lineno int, module any) *Exception
