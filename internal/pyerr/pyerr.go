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

	// Cause is the exception this one replaced, if any (its __context__).
	Cause *Exception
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

// New returns an exception of the type typ with the message msg.
func New(typ, msg string) *Exception {
	return &Exception{Type: typ, Msg: msg}
}

// Newf returns an exception of the type typ whose message is formatted.
func Newf(typ, format string, args ...any) *Exception {
	return &Exception{Type: typ, Msg: fmt.Sprintf(format, args...)}
}

// WarnExplicitFunc issues a warning as PyErr_WarnExplicitObject(category,
// msg, filename, lineno, NULL, NULL) does. It returns nil, or the exception
// that the warning machinery raised instead: an exception whose Type is
// category when a filter turns the warning into an error.
type WarnExplicitFunc func(category, msg, filename string, lineno int) *Exception
