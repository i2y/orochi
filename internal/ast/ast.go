// Package ast holds the abstract syntax tree of Python 3.15: the node types of
// Parser/Python.asdl (generated in zast.go by tools/asdlgen) and the values of
// ASDL's built-in types.
package ast

import (
	"fmt"
	"math/big"
)

//go:generate python3 -I ../../tools/asdlgen/asdl_go.py ../../third_party/cpython-src/Parser zast.go

// Node is a node of the tree.
type Node interface {
	NodeKind() Kind
}

// Loc holds the attributes of a node with a location. Columns are byte
// offsets in the UTF-8 source, as in CPython.
type Loc struct {
	Lineno, ColOffset, EndLineno, EndColOffset int
}

// GetLoc returns the location of the node that embeds l.
func (l *Loc) GetLoc() *Loc { return l }

// Identifier is ASDL's identifier: a name, normalized to NFKC by the parser.
type Identifier = string

// ConstantValue is ASDL's constant. It holds one of:
//
//   - None, Ellipsis
//   - bool
//   - *big.Int (int)
//   - float64 (float)
//   - complex128 (complex)
//   - Str (str)
//   - Bytes (bytes)
//   - ConstTuple and ConstFrozenSet, which only the compiler's constant folding makes
type ConstantValue any

type (
	// NoneType is the type of None.
	NoneType struct{}
	// EllipsisType is the type of Ellipsis.
	EllipsisType struct{}
)

var (
	// None is the constant None.
	None = NoneType{}
	// Ellipsis is the constant Ellipsis (...).
	Ellipsis = EllipsisType{}
)

// Str is a str constant in generalized UTF-8 (internal/gutf8), which can hold
// lone surrogates.
type Str string

// Bytes is a bytes constant.
type Bytes string

// ConstTuple is a tuple constant.
type ConstTuple []ConstantValue

// ConstFrozenSet is a frozenset constant.
type ConstFrozenSet []ConstantValue

// ConstantTypeName returns Py_TYPE(v)->tp_name of the constant v.
func ConstantTypeName(v ConstantValue) string {
	switch v.(type) {
	case NoneType:
		return "NoneType"
	case EllipsisType:
		return "ellipsis"
	case bool:
		return "bool"
	case *big.Int:
		return "int"
	case float64:
		return "float"
	case complex128:
		return "complex"
	case Str:
		return "str"
	case Bytes:
		return "bytes"
	case ConstTuple:
		return "tuple"
	case ConstFrozenSet:
		return "frozenset"
	}
	panic(fmt.Sprintf("ast: %T is no constant", v))
}

var _ = big.NewInt
