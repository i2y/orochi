package web

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

// PythonError returns the Python exception of ts as a Go error, and clears
// it.
func PythonError(ts *vm.ThreadState) error {
	exc := vm.PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		return errors.New("a function failed without an exception")
	}
	return errors.New(strings.TrimRight(vm.PyErr_FormatExceptionNoCode(ts, exc, Str(ts, exc)), "\n"))
}

// Str returns str(v) for a message to a person.
func Str(ts *vm.ThreadState, v vm.Value) string {
	s := vm.PyObject_Str(ts, v)
	if s.IsNULL() {
		vm.PyErr_Clear(ts)
		return "?"
	}
	text, _ := vm.PyUnicode_AsGoString(s)
	return text
}

// Intern returns the interned str of s.
func Intern(ts *vm.ThreadState, s string) vm.Value {
	return vm.ValueOf(vm.PyUnicode_InternFromString(ts, s))
}

// InContext reports whether match holds for exc or for one of the exceptions
// during whose handling it was raised.
func InContext(exc vm.Value, match func(exc vm.Value) bool) bool {
	for range 100 {
		if exc.IsNULL() || vm.Is(exc, vm.Py_None) {
			return false
		}
		if match(exc) {
			return true
		}
		exc = vm.PyException_GetContext(exc)
	}
	return false
}

// WriteError writes a response of the server's own.
func WriteError(rw http.ResponseWriter, status int) {
	header := rw.Header()
	header.Set("Content-Type", "text/plain; charset=utf-8")
	header.Set("Connection", "close")
	rw.WriteHeader(status)
	io.WriteString(rw, http.StatusText(status))
}
