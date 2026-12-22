// Package orochi embeds the orochi Python interpreter in Go programs.
//
// An Interpreter is opened with New. Python code and object operations run
// inside Run, which gives the calling goroutine a Thread holding the
// interpreter's GIL. Concurrent Runs take turns on the GIL, as Python
// threads do. A host function receives the Thread of its Python call, so it
// must use that Thread rather than starting a nested Run. Run rejects a
// nested call on the goroutine of an enclosing Run, unless that Run's thread
// is detached (see Thread.Detach).
//
// Go code that blocks, in a host function or in a Run, should call
// Thread.Detach, which releases the GIL while it blocks, as C extensions do
// with Py_BEGIN_ALLOW_THREADS.
//
// Objects are opaque strong references; Go's garbage collector owns their
// storage. They may be kept between Runs, but every operation on them needs
// a Thread of the interpreter that owns them.
package orochi

import (
	"fmt"

	"github.com/i2y/orochi/internal/vm"
)

// Object is an opaque handle to a Python object.
//
// The zero Object is invalid. Objects belong to the interpreter that made
// them; passing one to another interpreter makes the operation return an
// error. An Object is a strong reference and may be kept between calls to
// Run, but operations on it still require a Thread of its interpreter.
type Object struct {
	value vm.Value
	owner *Interpreter
}

var (
	// None is Python's None. It is valid before an interpreter is opened.
	None = Object{value: vm.Py_None}
	// True is Python's True. It is valid before an interpreter is opened.
	True = Object{value: vm.Py_True}
	// False is Python's False. It is valid before an interpreter is opened.
	False = Object{value: vm.Py_False}
)

func (o Object) valid() bool { return !o.value.IsNULL() }

// IsNone reports whether obj is Python's None. It does not run Python code
// and needs no thread.
func (obj Object) IsNone() bool { return obj.valid() && vm.Is(obj.value, vm.Py_None) }

// Is reports whether obj and other are the same object, Python's "is". It
// does not run Python code and needs no thread.
func (obj Object) Is(other Object) bool {
	return obj.valid() && other.valid() && vm.Is(obj.value, other.value)
}

// Exception is a Python exception that crossed the Go API.
//
// Object is the exception object. Type is its type's qualified name and
// Message is str(Object). Traceback is empty while the exception is handled
// inside a Run. Run formats it, while the interpreter's GIL is still held,
// before returning an error chain containing the exception; Thread.Traceback
// formats it on demand inside a Run. The form is the one the orochi command
// prints. Traceback is also empty when formatting itself failed or when its
// correct form is empty (an integer or nil SystemExit code).
type Exception struct {
	// Object is the Python exception object. It remains valid after the
	// Run that raised it.
	Object Object
	// Type is the exception type's qualified name.
	Type string
	// Message is str(Object).
	Message string
	// Traceback is the formatted traceback, in the form the orochi command
	// prints. It is filled when the exception leaves a Run in an error
	// chain, or when Thread.Traceback is called. For SystemExit it is what
	// the command prints instead: empty for an integer or nil code, or
	// str(code) followed by a newline. When the Run is interrupted and the
	// formatting takes too long, it is a plainer text (see Interpreter.Run).
	Traceback string

	tracebackFormatted bool
}

// Error returns "Type: Message", or Type when the message is empty.
func (e *Exception) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message == "" {
		return e.Type
	}
	return e.Type + ": " + e.Message
}

// CompareOp is a Python rich comparison operation.
type CompareOp int

// Python's six rich comparisons.
const (
	// LT is Python's < comparison.
	LT CompareOp = iota
	// LE is Python's <= comparison.
	LE
	// EQ is Python's == comparison.
	EQ
	// NE is Python's != comparison.
	NE
	// GT is Python's > comparison.
	GT
	// GE is Python's >= comparison.
	GE
)

func (op CompareOp) valid() bool { return op >= LT && op <= GE }

// ownershipError is the error for an object of another interpreter.
func ownershipError(obj Object) error {
	return fmt.Errorf("orochi: object belongs to another interpreter")
}

// validObjectError is the error for the zero Object.
func validObjectError() error { return fmt.Errorf("orochi: invalid zero Object") }
