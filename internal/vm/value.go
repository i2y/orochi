// Package vm is the orochi runtime: the object model (CPython's Objects/), the
// interpreter (Python/ceval.c) and the built-in modules, translated from
// CPython 3.15.3 as DESIGN.md describes.
//
// Errors follow CPython's convention, which keeps the translations line by
// line: a function that fails sets the exception on the thread state it takes
// as its first argument and returns the zero Value (C's NULL) or -1.
package vm

import (
	"math"
	"unsafe"
)

// Value is a Python object reference: CPython's PyObject *. The zero Value is
// C's NULL, which no Python code ever sees.
//
// An int that fits in an int64 and a float are held in N, with O pointing to
// the sentinel object smallIntObject or floatObject, so they never allocate.
// For every other object, O points to the object and N is 0.
//
// Values cannot be compared with ==; use [Is] for identity.
type Value struct {
	_ [0]func()
	N uint64
	O *Object
}

// Object is the header of every object: CPython's PyObject. Each object type
// is a Go struct whose first field is Object (CPython's PyObject_HEAD), so a
// *Object converts to the struct of its type.
type Object struct {
	ObType *TypeObject
}

var (
	// smallIntObject is the O of an int held in N (an exact int whose value
	// fits in an int64). Every int that fits is held so, so each int value
	// has one representation.
	smallIntObject = &smallIntHeader
	// floatObject is the O of an exact float held in N (its IEEE bits).
	floatObject = &floatHeader

	// Compiled code compares with the addresses of the two, which no load gives.
	smallIntHeader, floatHeader Object
)

// NULL is C's NULL: the zero Value.
var NULL Value

// IsNULL reports whether v is NULL.
func (v Value) IsNULL() bool { return v.O == nil }

// Is reports whether a and b are the same object (Python's is). Ints and
// floats held in values are the same object when their values are the same,
// as in PyPy (orochi: CPython can make equal ints and floats distinct
// objects).
func Is(a, b Value) bool { return a.O == b.O && a.N == b.N }

// Py_TYPE returns the type of v.
func Py_TYPE(v Value) *TypeObject { return v.O.ObType }

// Py_IS_TYPE reports whether the type of v is t.
func Py_IS_TYPE(v Value, t *TypeObject) bool { return v.O.ObType == t }

// objectValue returns the Value that refers to o, an object that is not held
// in a value.
func objectValue(o *Object) Value { return Value{O: o} }

// MakeInt returns the int i.
func MakeInt(i int64) Value { return Value{N: uint64(i), O: smallIntObject} }

// MakeFloat returns the float f.
func MakeFloat(f float64) Value { return Value{N: math.Float64bits(f), O: floatObject} }

// isSmallInt reports whether v is an int held in N.
func (v Value) isSmallInt() bool { return v.O == smallIntObject }

// isInlineFloat reports whether v is a float held in N.
func (v Value) isInlineFloat() bool { return v.O == floatObject }

// smallInt returns the int held in v, which must be one.
func (v Value) smallInt() int64 { return int64(v.N) }

// inlineFloat returns the float held in v, which must be one.
func (v Value) inlineFloat() float64 { return math.Float64frombits(v.N) }

// cast converts a pointer to the header of an object to its struct. The
// caller checks the type first.
func cast[T any](o *Object) *T { return (*T)(unsafe.Pointer(o)) }

// header returns the header of the object x, whose struct starts with Object.
func header[T any](x *T) *Object { return (*Object)(unsafe.Pointer(x)) }

// valueOf returns the Value that refers to the object x.
func valueOf[T any](x *T) Value { return Value{O: (*Object)(unsafe.Pointer(x))} }
