package orochi

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/i2y/orochi/internal/vm"
)

// ErrorType is a type of Python exceptions for the errors of Go functions that
// Python code calls: one of the built-in types below, or one of NewErrorType. An
// error that Errorf makes needs no Thread, so that a plain Go function can return
// it, and becomes an exception of the type when it leaves the function to Python:
//
//	if radius <= 0 {
//		return 0, orochi.ValueError.Errorf("radius must be positive, not %g", radius)
//	}
//
// An ErrorType is an error itself. A function that returns it raises the exception
// without a message, and errors.Is(err, orochi.ValueError) reports whether err is
// or wraps an error of the type or of a type that derives from it. An error that
// wraps one, as fmt.Errorf with %w makes it, is raised as the same type with the
// message of the whole error.
//
// As a member of a module (Members), an ErrorType is the exception type.
type ErrorType struct {
	// name is the name of the type, with its module unless it is built-in.
	name string
	base *ErrorType // nil: Exception
	// builtin is the type of a built-in ErrorType. The others have a type in each
	// interpreter, at the index id of errorTypes.
	builtin *vm.TypeObject
	id      int
}

// The built-in exception types. NewErrorType without a base derives from Exception.
var (
	ArithmeticError     = &ErrorType{name: "ArithmeticError", builtin: vm.PyExc_ArithmeticError}
	AttributeError      = &ErrorType{name: "AttributeError", builtin: vm.PyExc_AttributeError}
	BufferError         = &ErrorType{name: "BufferError", builtin: vm.PyExc_BufferError}
	ConnectionError     = &ErrorType{name: "ConnectionError", builtin: vm.PyExc_ConnectionError, base: OSError}
	EOFError            = &ErrorType{name: "EOFError", builtin: vm.PyExc_EOFError}
	FileExistsError     = &ErrorType{name: "FileExistsError", builtin: vm.PyExc_FileExistsError, base: OSError}
	FileNotFoundError   = &ErrorType{name: "FileNotFoundError", builtin: vm.PyExc_FileNotFoundError, base: OSError}
	IndexError          = &ErrorType{name: "IndexError", builtin: vm.PyExc_IndexError, base: LookupError}
	KeyError            = &ErrorType{name: "KeyError", builtin: vm.PyExc_KeyError, base: LookupError}
	LookupError         = &ErrorType{name: "LookupError", builtin: vm.PyExc_LookupError}
	NotImplementedError = &ErrorType{name: "NotImplementedError", builtin: vm.PyExc_NotImplementedError, base: RuntimeError}
	OSError             = &ErrorType{name: "OSError", builtin: vm.PyExc_OSError}
	OverflowError       = &ErrorType{name: "OverflowError", builtin: vm.PyExc_OverflowError, base: ArithmeticError}
	PermissionError     = &ErrorType{name: "PermissionError", builtin: vm.PyExc_PermissionError, base: OSError}
	RuntimeError        = &ErrorType{name: "RuntimeError", builtin: vm.PyExc_RuntimeError}
	TimeoutError        = &ErrorType{name: "TimeoutError", builtin: vm.PyExc_TimeoutError, base: OSError}
	TypeError           = &ErrorType{name: "TypeError", builtin: vm.PyExc_TypeError}
	ValueError          = &ErrorType{name: "ValueError", builtin: vm.PyExc_ValueError}
	ZeroDivisionError   = &ErrorType{name: "ZeroDivisionError", builtin: vm.PyExc_ZeroDivisionError, base: ArithmeticError}
)

// errorTypeCount numbers the ErrorTypes of NewErrorType (ErrorType.id).
var errorTypeCount atomic.Int64

// errorTypes are the types of the ErrorTypes in an interpreter, by ErrorType.id.
type errorTypes struct{ types []vm.Value }

var errorTypesSlot = vm.NewInterpSlot[errorTypes]()

// NewErrorType makes a type of exceptions of its own. name is its name with the
// module that has it as a member, such as "fastgeo.NotFound", and base is the type
// that it derives from, or nil for Exception. Each interpreter gets a type of its
// own on the first use. NewErrorType panics when name is not valid.
func NewErrorType(name string, base *ErrorType) *ErrorType {
	module, class, ok := cutLast(name)
	for part := range strings.SplitSeq(module, ".") {
		ok = ok && isIdentifier(part)
	}
	if !ok || !isIdentifier(class) {
		panic(fmt.Sprintf("orochi: NewErrorType name %q is not of the form module.Name", name))
	}
	return &ErrorType{name: name, base: base, id: int(errorTypeCount.Add(1) - 1)}
}

// cutLast cuts name at its last dot.
func cutLast(name string) (before, after string, found bool) {
	i := strings.LastIndexByte(name, '.')
	if i < 0 {
		return "", name, false
	}
	return name[:i], name[i+1:], true
}

// Errorf returns an error that is raised as an exception of the type e with the
// message, which fmt.Errorf formats: with %w it wraps an error.
func (e *ErrorType) Errorf(format string, args ...any) error {
	return &typedError{typ: e, err: fmt.Errorf(format, args...)}
}

// Error returns the name of the type.
func (e *ErrorType) Error() string {
	if e == nil {
		return "<nil>"
	}
	return e.name
}

// Is reports whether target is a type that e derives from (errors.Is).
func (e *ErrorType) Is(target error) bool {
	typ, ok := target.(*ErrorType)
	if !ok || typ == nil {
		return false
	}
	for ; e != nil; e = e.base {
		if e == typ {
			return true
		}
	}
	return false
}

// Type returns the type of e in the interpreter of t, for isinstance and the like.
func (e *ErrorType) Type(t *Thread) (Object, error) {
	t.check()
	defer t.passes(t.begins())
	typ, err := e.memberType(t)
	if err != nil {
		return Object{}, err
	}
	return t.wrap(typ), nil
}

// memberType makes *ErrorType a classMember.
func (e *ErrorType) memberType(t *Thread) (vm.Value, error) {
	if e == nil {
		return vm.NULL, fmt.Errorf("nil ErrorType")
	}
	if e.builtin != nil {
		return vm.TypeValue(e.builtin), nil
	}
	if e.name == "" {
		return vm.NULL, fmt.Errorf("an ErrorType that NewErrorType did not make")
	}
	et := errorTypesSlot.Get(t.ts)
	if et != nil && e.id < len(et.types) && !et.types[e.id].IsNULL() {
		return et.types[e.id], nil
	}
	base := vm.NULL
	if e.base != nil {
		var err error
		if base, err = e.base.memberType(t); err != nil {
			return vm.NULL, err
		}
	}
	typ := vm.PyErr_NewException(t.ts, e.name, base, nil)
	if typ.IsNULL() {
		return vm.NULL, t.pyError()
	}
	if et = errorTypesSlot.Get(t.ts); et == nil {
		et = &errorTypes{}
		errorTypesSlot.Set(t.ts, et)
	}
	if e.id >= len(et.types) {
		et.types = append(et.types, make([]vm.Value, e.id+1-len(et.types))...)
	}
	et.types[e.id] = typ
	return typ, nil
}

// typedError is an error of ErrorType.Errorf.
type typedError struct {
	typ *ErrorType
	err error // what fmt.Errorf returned
}

func (e *typedError) Error() string { return e.err.Error() }

func (e *typedError) Unwrap() error { return e.err }

func (e *typedError) Is(target error) bool { return e.typ.Is(target) }

func (e *typedError) errorType() *ErrorType { return e.typ }

func (e *ErrorType) errorType() *ErrorType { return e }

// errorOfType is an error that has a type of exceptions: a *typedError or an
// *ErrorType.
type errorOfType interface {
	error
	errorType() *ErrorType
}

// raiseTyped raises err when it is or wraps an error of an ErrorType, and reports
// whether it did. what names the Go code that returned it.
func (t *Thread) raiseTyped(err error, what string) bool {
	e, ok := errors.AsType[errorOfType](err)
	if !ok {
		return false
	}
	typ := e.errorType()
	value, typeErr := typ.memberType(t)
	if typeErr != nil {
		if pyerr, ok := typeErr.(*Exception); ok {
			vm.PyErr_SetRaisedException(t.ts, pyerr.Object.value)
			return true
		}
		t.setException(t.interp.runtimeError, what+" returned an error of "+typeErr.Error())
		return true
	}
	if err == error(typ) {
		vm.PyErr_SetNone(t.ts, vm.AsType(value))
		return true
	}
	t.setException(value, err.Error())
	return true
}
