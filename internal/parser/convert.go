package parser

import (
	"reflect"

	"github.com/i2y/orochi/internal/ast"
)

// Conversions the generated parser uses where C converts through void * or
// casts one asdl_seq type to another. A NULL pointer stays nil: Go would
// otherwise make a non-nil interface of a nil pointer or slice.

// dummy_name is the node _PyPegen_dummy_name returns: CPython's
// _PyRuntime.parser.dummy_name, an empty Name in Load context at 1:0-1:0.
var dummy_name ast.ExprTy = &ast.Name{Loc: ast.Loc{Lineno: 1, ColOffset: 0, EndLineno: 1, EndColOffset: 0}, Id: "", Ctx: ast.Load}

// dummy_stmt is the dummy name where it stands for a statement: an
// expression statement of it. orochi: C reads the location of a statement
// past the end of the dummy name, where _PyRuntime has zeros
// (_PyPegen_register_stmts).
var dummy_stmt ast.StmtTy = ast.PyAST_Expr(dummy_name, 0, 0, 0, 0)

// cast is C's conversion of a void * to T.
//
// orochi: C passes the dummy name, a non-NULL success marker, where any
// node may stand. In python.gram it reaches results of type expr_ty and
// stmt_ty only (the second alternative of invalid_def_raw, which has no
// action, gives it to function_def_raw), so it converts to itself as an
// expression and to dummy_stmt as a statement. The error pass, whose tree
// is dropped, needs the statement to keep scanning past a valid definition
// to an invalid one nested later.
func cast[T any](x any) T {
	var zero T
	if x == nil {
		return zero
	}
	if t, ok := x.(T); ok {
		return t
	}
	if x == any(dummy_name) {
		if s, ok := any(dummy_stmt).(T); ok {
			return s
		}
		return zero
	}
	panic("parser: cast of a value of another type")
}

// ptrAny is C's conversion of a pointer to void *.
func ptrAny[T any](x *T) any {
	if x == nil {
		return nil
	}
	return x
}

// seqAny is C's conversion of an asdl_seq * to void *.
func seqAny[T any](x []T) any {
	if x == nil {
		return nil
	}
	return x
}

// seqCast is C's cast of an asdl_seq * to a typed sequence.
func seqCast[T any](s []any) []T {
	if s == nil {
		return nil
	}
	t := make([]T, len(s))
	for i, x := range s {
		t[i] = cast[T](x)
	}
	return t
}

// seqFromAny is C's conversion of a void * that holds a sequence to a typed
// sequence.
func seqFromAny[T any](x any) []T {
	switch s := x.(type) {
	case nil:
		return nil
	case []T:
		return s
	case []any:
		return seqCast[T](s)
	}
	if x == any(dummy_name) {
		return nil // as in cast
	}
	// orochi: generated actions pass typed asdl sequences through void *.
	// []StmtTy and []any are different Go types, unlike C's asdl_seq *, so
	// convert any other slice reflectively.
	v := reflect.ValueOf(x)
	if v.IsValid() && v.Kind() == reflect.Slice {
		r := make([]T, v.Len())
		for i := range r {
			r[i] = cast[T](v.Index(i).Interface())
		}
		return r
	}
	panic("parser: not a sequence")
}

// seqGeneric is C's cast of a typed sequence to asdl_seq *.
func seqGeneric[T any](s []T) []any {
	if s == nil {
		return nil
	}
	t := make([]any, len(s))
	for i, x := range s {
		t[i] = x
	}
	return t
}

// _PyPegen_dummy_name returns a non-NULL result that stands for an
// alternative without an action (action_helpers.c).
func _PyPegen_dummy_name(p *Parser, va ...any) any {
	return dummy_name
}
