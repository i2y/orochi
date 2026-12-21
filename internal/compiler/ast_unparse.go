// Translated from CPython 3.15.3 Python/ast_unparse.c: the limited unparser
// that turns an annotation back into a string at compile time, for
// `from __future__ import annotations` (codegen_visit_annexpr).
//
// orochi: the PyUnicodeWriter is a strings.Builder holding generalized UTF-8
// (internal/gutf8), the representation of str in the AST and in the
// compiler's constants; concatenating generalized UTF-8 never merges code
// points, as PyUnicodeWriter never does. Writing to it cannot fail (memory
// errors disappear), so append_char and append_charp return nothing and the
// macros that only write (APPEND_CHAR, APPEND_STR, APPEND_STR_IF,
// APPEND_STR_IF_NOT_FIRST and the _FINISH forms) are plain calls. The macros
// that recurse (APPEND_EXPR and APPEND) return the exception, where C returns
// -1 with the exception set. Each append_ast_KIND function is given the node
// of its kind, which C reaches as e->v.KIND.

package compiler

import (
	"math"
	"math/big"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/gutf8"
	"github.com/i2y/orochi/internal/pyerr"
)

/* This limited unparser is used to convert annotations back to strings
 * during compilation rather than being a full AST unparser.
 * See ast.unparse for a full unparser (written in Python)
 */

const (
	dbl_open_br  = "{{" // _Py_DECLARE_STR(dbl_open_br, "{{")
	dbl_close_br = "}}" // _Py_DECLARE_STR(dbl_close_br, "}}")
)

func append_char(writer *strings.Builder, ch rune) {
	// PyUnicodeWriter_WriteChar(writer, ch)
	var buf [4]byte
	writer.Write(gutf8.AppendRune(buf[:0], ch))
}

func append_charp(writer *strings.Builder, charp string) {
	// PyUnicodeWriter_WriteUTF8(writer, charp, -1)
	writer.WriteString(charp)
}

// APPEND_STR_IF is the macro APPEND_STR_IF(cond, str).
func APPEND_STR_IF(writer *strings.Builder, cond bool, str string) {
	if cond {
		append_charp(writer, str)
	}
}

// APPEND_STR_IF_NOT_FIRST is the macro APPEND_STR_IF_NOT_FIRST(str) over
// the caller's variable first.
func APPEND_STR_IF_NOT_FIRST(writer *strings.Builder, first *bool, str string) {
	APPEND_STR_IF(writer, !*first, str)
	*first = false
}

func append_repr(writer *strings.Builder, obj ast.ConstantValue) *pyerr.Exception {
	repr, ex := PyObject_Repr(obj)
	if ex != nil {
		return ex
	}

	f, isFloat := obj.(float64)
	_, isComplex := obj.(complex128)
	if (isFloat && math.IsInf(f, 0)) ||
		isComplex {
		const str_replace_inf = "1e309" // evaluates to inf
		new_repr, ex := PyUnicode_Replace(
			ast.Str(repr),
			"inf", // &_Py_ID(inf)
			str_replace_inf,
		)
		if ex != nil {
			return ex
		}
		repr = new_repr
	}

	writer.WriteString(repr) // PyUnicodeWriter_WriteStr(writer, repr)
	return nil
}

/* Priority levels */

const (
	PR_TUPLE = iota
	PR_TEST  /* 'if'-'else', 'lambda' */
	PR_OR    /* 'or' */
	PR_AND   /* 'and' */
	PR_NOT   /* 'not' */
	PR_CMP   /* '<', '>', '==', '>=', '<=', '!=',
	   'in', 'not in', 'is', 'is not' */
	PR_EXPR
	PR_BOR = PR_EXPR /* '|' */
	// orochi: C's enum counts on from PR_BOR, which repeats PR_EXPR's
	// value; iota counts the line of PR_BOR too, hence iota - 1.
	PR_BXOR   = iota - 1 /* '^' */
	PR_BAND              /* '&' */
	PR_SHIFT             /* '<<', '>>' */
	PR_ARITH             /* '+', '-' */
	PR_TERM              /* '*', '@', '/', '%', '//' */
	PR_FACTOR            /* unary '+', '-', '~' */
	PR_POWER             /* '**' */
	PR_AWAIT             /* 'await' */
	PR_ATOM
)

// btoi is C's conversion of a bool to the int 0 or 1.
func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func append_ast_boolop(writer *strings.Builder, e *ast.BoolOp, level int) *pyerr.Exception {
	var i, value_count int
	var values []ast.ExprTy
	op := " or "
	if e.Op == ast.And {
		op = " and "
	}
	pr := PR_OR
	if e.Op == ast.And {
		pr = PR_AND
	}

	APPEND_STR_IF(writer, level > pr, "(")

	values = e.Values
	value_count = len(values)

	for i = 0; i < value_count; i++ {
		APPEND_STR_IF(writer, i > 0, op)
		if ex := append_ast_expr(writer, values[i], pr+1); ex != nil {
			return ex
		}
	}

	APPEND_STR_IF(writer, level > pr, ")")
	return nil
}

func append_ast_binop(writer *strings.Builder, e *ast.BinOp, level int) *pyerr.Exception {
	var op string
	var pr int
	rassoc := false /* is right-associative? */

	switch e.Op {
	case ast.Add:
		op = " + "
		pr = PR_ARITH
	case ast.Sub:
		op = " - "
		pr = PR_ARITH
	case ast.Mult:
		op = " * "
		pr = PR_TERM
	case ast.MatMult:
		op = " @ "
		pr = PR_TERM
	case ast.Div:
		op = " / "
		pr = PR_TERM
	case ast.Mod:
		op = " % "
		pr = PR_TERM
	case ast.LShift:
		op = " << "
		pr = PR_SHIFT
	case ast.RShift:
		op = " >> "
		pr = PR_SHIFT
	case ast.BitOr:
		op = " | "
		pr = PR_BOR
	case ast.BitXor:
		op = " ^ "
		pr = PR_BXOR
	case ast.BitAnd:
		op = " & "
		pr = PR_BAND
	case ast.FloorDiv:
		op = " // "
		pr = PR_TERM
	case ast.Pow:
		op = " ** "
		pr = PR_POWER
		rassoc = true
	default:
		return pyerr.New("SystemError",
			"unknown binary operator")
	}

	APPEND_STR_IF(writer, level > pr, "(")
	if ex := append_ast_expr(writer, e.Left, pr+btoi(rassoc)); ex != nil {
		return ex
	}
	append_charp(writer, op)
	if ex := append_ast_expr(writer, e.Right, pr+btoi(!rassoc)); ex != nil {
		return ex
	}
	APPEND_STR_IF(writer, level > pr, ")")
	return nil
}

func append_ast_unaryop(writer *strings.Builder, e *ast.UnaryOp, level int) *pyerr.Exception {
	var op string
	var pr int

	switch e.Op {
	case ast.Invert:
		op = "~"
		pr = PR_FACTOR
	case ast.Not:
		op = "not "
		pr = PR_NOT
	case ast.UAdd:
		op = "+"
		pr = PR_FACTOR
	case ast.USub:
		op = "-"
		pr = PR_FACTOR
	default:
		return pyerr.New("SystemError",
			"unknown unary operator")
	}

	APPEND_STR_IF(writer, level > pr, "(")
	append_charp(writer, op)
	if ex := append_ast_expr(writer, e.Operand, pr); ex != nil {
		return ex
	}
	APPEND_STR_IF(writer, level > pr, ")")
	return nil
}

func append_ast_arg(writer *strings.Builder, arg *ast.Arg) *pyerr.Exception {
	writer.WriteString(arg.Arg) // PyUnicodeWriter_WriteStr(writer, arg->arg)
	if arg.Annotation != nil {
		append_charp(writer, ": ")
		if ex := append_ast_expr(writer, arg.Annotation, PR_TEST); ex != nil {
			return ex
		}
	}
	return nil
}

func append_ast_args(writer *strings.Builder, args *ast.Arguments) *pyerr.Exception {
	var first bool
	var i, di, arg_count, posonlyarg_count, default_count int

	first = true

	/* positional-only and positional arguments with defaults */
	posonlyarg_count = len(args.Posonlyargs)
	arg_count = len(args.Args)
	default_count = len(args.Defaults)
	for i = 0; i < posonlyarg_count+arg_count; i++ {
		APPEND_STR_IF_NOT_FIRST(writer, &first, ", ")
		if i < posonlyarg_count {
			if ex := append_ast_arg(writer, args.Posonlyargs[i]); ex != nil {
				return ex
			}
		} else {
			if ex := append_ast_arg(writer, args.Args[i-posonlyarg_count]); ex != nil {
				return ex
			}
		}

		di = i - posonlyarg_count - arg_count + default_count
		if di >= 0 {
			append_char(writer, '=')
			if ex := append_ast_expr(writer, args.Defaults[di], PR_TEST); ex != nil {
				return ex
			}
		}
		if posonlyarg_count != 0 && i+1 == posonlyarg_count {
			append_charp(writer, ", /")
		}
	}

	/* vararg, or bare '*' if no varargs but keyword-only arguments present */
	if args.Vararg != nil || len(args.Kwonlyargs) != 0 {
		APPEND_STR_IF_NOT_FIRST(writer, &first, ", ")
		append_charp(writer, "*")
		if args.Vararg != nil {
			if ex := append_ast_arg(writer, args.Vararg); ex != nil {
				return ex
			}
		}
	}

	/* keyword-only arguments */
	arg_count = len(args.Kwonlyargs)
	default_count = len(args.KwDefaults)
	for i = 0; i < arg_count; i++ {
		APPEND_STR_IF_NOT_FIRST(writer, &first, ", ")
		if ex := append_ast_arg(writer, args.Kwonlyargs[i]); ex != nil {
			return ex
		}

		di = i - arg_count + default_count
		if di >= 0 {
			default_ := args.KwDefaults[di]
			if default_ != nil {
				append_char(writer, '=')
				if ex := append_ast_expr(writer, default_, PR_TEST); ex != nil {
					return ex
				}
			}
		}
	}

	/* **kwargs */
	if args.Kwarg != nil {
		APPEND_STR_IF_NOT_FIRST(writer, &first, ", ")
		append_charp(writer, "**")
		if ex := append_ast_arg(writer, args.Kwarg); ex != nil {
			return ex
		}
	}

	return nil
}

func append_ast_lambda(writer *strings.Builder, e *ast.Lambda, level int) *pyerr.Exception {
	APPEND_STR_IF(writer, level > PR_TEST, "(")
	n_positional := len(e.Args.Args) +
		len(e.Args.Posonlyargs)
	if n_positional != 0 {
		append_charp(writer, "lambda ")
	} else {
		append_charp(writer, "lambda")
	}
	if ex := append_ast_args(writer, e.Args); ex != nil {
		return ex
	}
	append_charp(writer, ": ")
	if ex := append_ast_expr(writer, e.Body, PR_TEST); ex != nil {
		return ex
	}
	APPEND_STR_IF(writer, level > PR_TEST, ")")
	return nil
}

func append_ast_ifexp(writer *strings.Builder, e *ast.IfExp, level int) *pyerr.Exception {
	APPEND_STR_IF(writer, level > PR_TEST, "(")
	if ex := append_ast_expr(writer, e.Body, PR_TEST+1); ex != nil {
		return ex
	}
	append_charp(writer, " if ")
	if ex := append_ast_expr(writer, e.Test, PR_TEST+1); ex != nil {
		return ex
	}
	append_charp(writer, " else ")
	if ex := append_ast_expr(writer, e.Orelse, PR_TEST); ex != nil {
		return ex
	}
	APPEND_STR_IF(writer, level > PR_TEST, ")")
	return nil
}

func append_ast_dict(writer *strings.Builder, e *ast.Dict) *pyerr.Exception {
	var i, value_count int
	var key_node ast.ExprTy

	append_char(writer, '{')
	value_count = len(e.Values)

	for i = 0; i < value_count; i++ {
		APPEND_STR_IF(writer, i > 0, ", ")
		key_node = e.Keys[i]
		if key_node != nil {
			if ex := append_ast_expr(writer, key_node, PR_TEST); ex != nil {
				return ex
			}
			append_charp(writer, ": ")
			if ex := append_ast_expr(writer, e.Values[i], PR_TEST); ex != nil {
				return ex
			}
		} else {
			append_charp(writer, "**")
			if ex := append_ast_expr(writer, e.Values[i], PR_EXPR); ex != nil {
				return ex
			}
		}
	}

	append_char(writer, '}')
	return nil
}

func append_ast_set(writer *strings.Builder, e *ast.Set) *pyerr.Exception {
	var i, elem_count int

	append_char(writer, '{')
	elem_count = len(e.Elts)
	for i = 0; i < elem_count; i++ {
		APPEND_STR_IF(writer, i > 0, ", ")
		if ex := append_ast_expr(writer, e.Elts[i], PR_TEST); ex != nil {
			return ex
		}
	}

	append_char(writer, '}')
	return nil
}

func append_ast_list(writer *strings.Builder, e *ast.List) *pyerr.Exception {
	var i, elem_count int

	append_char(writer, '[')
	elem_count = len(e.Elts)
	for i = 0; i < elem_count; i++ {
		APPEND_STR_IF(writer, i > 0, ", ")
		if ex := append_ast_expr(writer, e.Elts[i], PR_TEST); ex != nil {
			return ex
		}
	}

	append_char(writer, ']')
	return nil
}

func append_ast_tuple(writer *strings.Builder, e *ast.Tuple, level int) *pyerr.Exception {
	var i, elem_count int

	elem_count = len(e.Elts)

	if elem_count == 0 {
		append_charp(writer, "()")
		return nil
	}

	APPEND_STR_IF(writer, level > PR_TUPLE, "(")

	for i = 0; i < elem_count; i++ {
		APPEND_STR_IF(writer, i > 0, ", ")
		if ex := append_ast_expr(writer, e.Elts[i], PR_TEST); ex != nil {
			return ex
		}
	}

	APPEND_STR_IF(writer, elem_count == 1, ",")
	APPEND_STR_IF(writer, level > PR_TUPLE, ")")
	return nil
}

func append_ast_comprehension(writer *strings.Builder, gen *ast.Comprehension) *pyerr.Exception {
	var i, if_count int

	if gen.IsAsync != 0 {
		append_charp(writer, " async for ")
	} else {
		append_charp(writer, " for ")
	}
	if ex := append_ast_expr(writer, gen.Target, PR_TUPLE); ex != nil {
		return ex
	}
	append_charp(writer, " in ")
	if ex := append_ast_expr(writer, gen.Iter, PR_TEST+1); ex != nil {
		return ex
	}

	if_count = len(gen.Ifs)
	for i = 0; i < if_count; i++ {
		append_charp(writer, " if ")
		if ex := append_ast_expr(writer, gen.Ifs[i], PR_TEST+1); ex != nil {
			return ex
		}
	}
	return nil
}

func append_ast_comprehensions(writer *strings.Builder, comprehensions []ast.ComprehensionTy) *pyerr.Exception {
	var i, gen_count int
	gen_count = len(comprehensions)

	for i = 0; i < gen_count; i++ {
		if ex := append_ast_comprehension(writer, comprehensions[i]); ex != nil {
			return ex
		}
	}

	return nil
}

func append_ast_genexp(writer *strings.Builder, e *ast.GeneratorExp) *pyerr.Exception {
	append_char(writer, '(')
	if ex := append_ast_expr(writer, e.Elt, PR_TEST); ex != nil {
		return ex
	}
	if ex := append_ast_comprehensions(writer, e.Generators); ex != nil {
		return ex
	}
	append_char(writer, ')')
	return nil
}

func append_ast_listcomp(writer *strings.Builder, e *ast.ListComp) *pyerr.Exception {
	append_char(writer, '[')
	if ex := append_ast_expr(writer, e.Elt, PR_TEST); ex != nil {
		return ex
	}
	if ex := append_ast_comprehensions(writer, e.Generators); ex != nil {
		return ex
	}
	append_char(writer, ']')
	return nil
}

func append_ast_setcomp(writer *strings.Builder, e *ast.SetComp) *pyerr.Exception {
	append_char(writer, '{')
	if ex := append_ast_expr(writer, e.Elt, PR_TEST); ex != nil {
		return ex
	}
	if ex := append_ast_comprehensions(writer, e.Generators); ex != nil {
		return ex
	}
	append_char(writer, '}')
	return nil
}

func append_ast_dictcomp(writer *strings.Builder, e *ast.DictComp) *pyerr.Exception {
	append_char(writer, '{')
	if e.Value == nil {
		append_charp(writer, "**")
	}
	if ex := append_ast_expr(writer, e.Key, PR_TEST); ex != nil {
		return ex
	}
	if e.Value != nil {
		append_charp(writer, ": ")
		if ex := append_ast_expr(writer, e.Value, PR_TEST); ex != nil {
			return ex
		}
	}
	if ex := append_ast_comprehensions(writer, e.Generators); ex != nil {
		return ex
	}
	append_char(writer, '}')
	return nil
}

func append_ast_compare(writer *strings.Builder, e *ast.Compare, level int) *pyerr.Exception {
	var op string
	var i, comparator_count int
	var comparators []ast.ExprTy
	var ops []ast.CmpopTy

	APPEND_STR_IF(writer, level > PR_CMP, "(")

	comparators = e.Comparators
	ops = e.Ops
	comparator_count = len(comparators)
	// assert(comparator_count > 0);
	// assert(comparator_count == asdl_seq_LEN(ops));

	if ex := append_ast_expr(writer, e.Left, PR_CMP+1); ex != nil {
		return ex
	}

	for i = 0; i < comparator_count; i++ {
		switch ops[i] {
		case ast.Eq:
			op = " == "
		case ast.NotEq:
			op = " != "
		case ast.Lt:
			op = " < "
		case ast.LtE:
			op = " <= "
		case ast.Gt:
			op = " > "
		case ast.GtE:
			op = " >= "
		case ast.Is:
			op = " is "
		case ast.IsNot:
			op = " is not "
		case ast.In:
			op = " in "
		case ast.NotIn:
			op = " not in "
		default:
			return pyerr.New("SystemError",
				"unexpected comparison kind")
		}

		append_charp(writer, op)
		if ex := append_ast_expr(writer, comparators[i], PR_CMP+1); ex != nil {
			return ex
		}
	}

	APPEND_STR_IF(writer, level > PR_CMP, ")")
	return nil
}

func append_ast_keyword(writer *strings.Builder, kw *ast.Keyword) *pyerr.Exception {
	// orochi: an absent optional identifier is "" (C's NULL).
	if kw.Arg == "" {
		append_charp(writer, "**")
	} else {
		writer.WriteString(kw.Arg) // PyUnicodeWriter_WriteStr(writer, kw->arg)

		append_char(writer, '=')
	}

	if ex := append_ast_expr(writer, kw.Value, PR_TEST); ex != nil {
		return ex
	}
	return nil
}

func append_ast_call(writer *strings.Builder, e *ast.Call) *pyerr.Exception {
	var first bool
	var i, arg_count, kw_count int
	var expr ast.ExprTy

	if ex := append_ast_expr(writer, e.Func, PR_ATOM); ex != nil {
		return ex
	}

	arg_count = len(e.Args)
	kw_count = len(e.Keywords)
	if arg_count == 1 && kw_count == 0 {
		expr = e.Args[0]
		if genexp, ok := expr.(*ast.GeneratorExp); ok {
			/* Special case: a single generator expression. */
			return append_ast_genexp(writer, genexp)
		}
	}

	append_char(writer, '(')

	first = true
	for i = 0; i < arg_count; i++ {
		APPEND_STR_IF_NOT_FIRST(writer, &first, ", ")
		if ex := append_ast_expr(writer, e.Args[i], PR_TEST); ex != nil {
			return ex
		}
	}

	for i = 0; i < kw_count; i++ {
		APPEND_STR_IF_NOT_FIRST(writer, &first, ", ")
		if ex := append_ast_keyword(writer, e.Keywords[i]); ex != nil {
			return ex
		}
	}

	append_char(writer, ')')
	return nil
}

func escape_braces(orig ast.ConstantValue) (string, *pyerr.Exception) {
	temp, ex := PyUnicode_Replace(orig, "{", // _Py_LATIN1_CHR('{')
		dbl_open_br)
	if ex != nil {
		return "", ex
	}
	return PyUnicode_Replace(ast.Str(temp), "}", // _Py_LATIN1_CHR('}')
		dbl_close_br)
}

func append_fstring_unicode(writer *strings.Builder, unicode ast.ConstantValue) *pyerr.Exception {
	escaped, ex := escape_braces(unicode)
	if ex != nil {
		return ex
	}
	writer.WriteString(escaped) // PyUnicodeWriter_WriteStr(writer, escaped)
	return nil
}

func append_fstring_element(writer *strings.Builder, e ast.ExprTy, is_format_spec bool) *pyerr.Exception {
	switch x := e.(type) {
	case *ast.Constant:
		return append_fstring_unicode(writer, x.Value)
	case *ast.JoinedStr:
		return append_joinedstr(writer, x, is_format_spec)
	case *ast.TemplateStr:
		return append_templatestr(writer, x)
	case *ast.FormattedValue:
		return append_formattedvalue(writer, x)
	case *ast.Interpolation:
		return append_interpolation(writer, x)
	default:
		return pyerr.New("SystemError",
			"unknown expression kind inside f-string or t-string")
	}
}

// Build body separately to enable wrapping the entire stream of Strs,
// Constants and FormattedValues in one opening and one closing quote.
func build_ftstring_body(values []ast.ExprTy, is_format_spec bool) (string, *pyerr.Exception) {
	var body_writer strings.Builder // PyUnicodeWriter_Create(256)
	body_writer.Grow(256)

	value_count := len(values)
	for i := 0; i < value_count; i++ {
		if ex := append_fstring_element(&body_writer,
			values[i],
			is_format_spec,
		); ex != nil {
			// PyUnicodeWriter_Discard(body_writer)
			return "", ex
		}
	}

	return body_writer.String(), nil // PyUnicodeWriter_Finish(body_writer)
}

func append_templatestr(writer *strings.Builder, e *ast.TemplateStr) *pyerr.Exception {
	body, ex := build_ftstring_body(e.Values, false)
	if ex != nil {
		return ex
	}

	append_charp(writer, "t")
	return append_repr(writer, ast.Str(body))
}

func append_joinedstr(writer *strings.Builder, e *ast.JoinedStr, is_format_spec bool) *pyerr.Exception {
	body, ex := build_ftstring_body(e.Values, is_format_spec)
	if ex != nil {
		return ex
	}

	if !is_format_spec {
		append_charp(writer, "f")
		return append_repr(writer, ast.Str(body))
	}
	writer.WriteString(body) // PyUnicodeWriter_WriteStr(writer, body)
	return nil
}

func append_interpolation_str(writer *strings.Builder, str ast.ConstantValue) *pyerr.Exception {
	outer_brace := "{"
	// PyUnicode_Find(str, _Py_LATIN1_CHR('{'), 0, 1, 1) == 0: str starts
	// with a brace.
	//
	// orochi: PyUnicode_Find returns -2 with a TypeError set when str is
	// not a str (an Interpolation built by hand: compile() takes any object
	// as its str). C does not check for -2 and goes on with the exception
	// set, so that compile() fails with SystemError "returned a result
	// with an exception set". Here the TypeError is returned at once.
	s, ex := ensure_unicode(str)
	if ex != nil {
		return ex
	}
	if strings.HasPrefix(s, "{") {
		/* Expression starts with a brace, split it with a space from the outer
		   one. */
		outer_brace = "{ "
	}
	append_charp(writer, outer_brace)
	writer.WriteString(s) // PyUnicodeWriter_WriteStr(writer, str)
	return nil
}

func append_interpolation_value(writer *strings.Builder, e ast.ExprTy) *pyerr.Exception {
	/* Grammar allows PR_TUPLE, but use >PR_TEST for adding parenthesis
	   around a lambda with ':' */
	temp_fv_str, ex := expr_as_unicode(e, PR_TEST+1)
	if ex != nil {
		return ex
	}
	return append_interpolation_str(writer, ast.Str(temp_fv_str))
}

func append_interpolation_conversion(writer *strings.Builder, conversion int) *pyerr.Exception {
	if conversion < 0 {
		return nil
	}

	var conversion_str string
	switch conversion {
	case 'a':
		conversion_str = "!a"
	case 'r':
		conversion_str = "!r"
	case 's':
		conversion_str = "!s"
	default:
		return pyerr.New("SystemError",
			"unknown f-value conversion kind")
	}
	append_charp(writer, conversion_str)
	return nil
}

func append_interpolation_format_spec(writer *strings.Builder, e ast.ExprTy) *pyerr.Exception {
	if e != nil {
		append_char(writer, ':') // PyUnicodeWriter_WriteChar(writer, ':')
		if ex := append_fstring_element(writer, e, true); ex != nil {
			return ex
		}
	}
	return nil
}

func append_interpolation(writer *strings.Builder, e *ast.Interpolation) *pyerr.Exception {
	if ex := append_interpolation_str(writer, e.Str); ex != nil {
		return ex
	}

	if ex := append_interpolation_conversion(writer, e.Conversion); ex != nil {
		return ex
	}

	if ex := append_interpolation_format_spec(writer, e.FormatSpec); ex != nil {
		return ex
	}

	append_charp(writer, "}")
	return nil
}

func append_formattedvalue(writer *strings.Builder, e *ast.FormattedValue) *pyerr.Exception {
	if ex := append_interpolation_value(writer, e.Value); ex != nil {
		return ex
	}

	if ex := append_interpolation_conversion(writer, e.Conversion); ex != nil {
		return ex
	}

	if ex := append_interpolation_format_spec(writer, e.FormatSpec); ex != nil {
		return ex
	}

	append_char(writer, '}')
	return nil
}

func append_ast_constant(writer *strings.Builder, constant ast.ConstantValue) *pyerr.Exception {
	if tuple, ok := constant.(ast.ConstTuple); ok { // PyTuple_CheckExact(constant)
		var i, elem_count int

		elem_count = len(tuple)
		append_char(writer, '(')
		for i = 0; i < elem_count; i++ {
			APPEND_STR_IF(writer, i > 0, ", ")
			if ex := append_ast_constant(writer, tuple[i]); ex != nil {
				return ex
			}
		}

		APPEND_STR_IF(writer, elem_count == 1, ",")
		append_char(writer, ')')
		return nil
	}
	return append_repr(writer, constant)
}

func append_ast_attribute(writer *strings.Builder, e *ast.Attribute) *pyerr.Exception {
	var period string
	v := e.Value
	if ex := append_ast_expr(writer, v, PR_ATOM); ex != nil {
		return ex
	}

	/* Special case: integers require a space for attribute access to be
	   unambiguous. */
	if isExactLongConstant(v) {
		period = " ."
	} else {
		period = "."
	}
	append_charp(writer, period)

	writer.WriteString(e.Attr) // PyUnicodeWriter_WriteStr(writer, e->v.Attribute.attr)
	return nil
}

// isExactLongConstant is the test v->kind == Constant_kind &&
// PyLong_CheckExact(v->v.Constant.value). orochi: a bool constant is a Go
// bool, not a *big.Int, as bool is a subclass of int that
// PyLong_CheckExact rejects.
func isExactLongConstant(v ast.ExprTy) bool {
	c, ok := v.(*ast.Constant)
	if !ok {
		return false
	}
	_, ok = c.Value.(*big.Int)
	return ok
}

func append_ast_slice(writer *strings.Builder, e *ast.Slice) *pyerr.Exception {
	if e.Lower != nil {
		if ex := append_ast_expr(writer, e.Lower, PR_TEST); ex != nil {
			return ex
		}
	}

	append_char(writer, ':')

	if e.Upper != nil {
		if ex := append_ast_expr(writer, e.Upper, PR_TEST); ex != nil {
			return ex
		}
	}

	if e.Step != nil {
		append_char(writer, ':')
		if ex := append_ast_expr(writer, e.Step, PR_TEST); ex != nil {
			return ex
		}
	}
	return nil
}

func append_ast_subscript(writer *strings.Builder, e *ast.Subscript) *pyerr.Exception {
	if ex := append_ast_expr(writer, e.Value, PR_ATOM); ex != nil {
		return ex
	}
	append_char(writer, '[')
	if ex := append_ast_expr(writer, e.Slice, PR_TUPLE); ex != nil {
		return ex
	}
	append_char(writer, ']')
	return nil
}

func append_ast_starred(writer *strings.Builder, e *ast.Starred) *pyerr.Exception {
	append_char(writer, '*')
	if ex := append_ast_expr(writer, e.Value, PR_EXPR); ex != nil {
		return ex
	}
	return nil
}

func append_ast_yield(writer *strings.Builder, e *ast.Yield) *pyerr.Exception {
	if e.Value == nil {
		append_charp(writer, "(yield)")
		return nil
	}

	append_charp(writer, "(yield ")
	if ex := append_ast_expr(writer, e.Value, PR_TEST); ex != nil {
		return ex
	}
	append_char(writer, ')')
	return nil
}

func append_ast_yield_from(writer *strings.Builder, e *ast.YieldFrom) *pyerr.Exception {
	append_charp(writer, "(yield from ")
	if ex := append_ast_expr(writer, e.Value, PR_TEST); ex != nil {
		return ex
	}
	append_char(writer, ')')
	return nil
}

func append_ast_await(writer *strings.Builder, e *ast.Await, level int) *pyerr.Exception {
	APPEND_STR_IF(writer, level > PR_AWAIT, "(")
	append_charp(writer, "await ")
	if ex := append_ast_expr(writer, e.Value, PR_ATOM); ex != nil {
		return ex
	}
	APPEND_STR_IF(writer, level > PR_AWAIT, ")")
	return nil
}

func append_named_expr(writer *strings.Builder, e *ast.NamedExpr, level int) *pyerr.Exception {
	APPEND_STR_IF(writer, level > PR_TUPLE, "(")
	if ex := append_ast_expr(writer, e.Target, PR_ATOM); ex != nil {
		return ex
	}
	append_charp(writer, " := ")
	if ex := append_ast_expr(writer, e.Value, PR_ATOM); ex != nil {
		return ex
	}
	APPEND_STR_IF(writer, level > PR_TUPLE, ")")
	return nil
}

func append_ast_expr(writer *strings.Builder, e ast.ExprTy, level int) *pyerr.Exception {
	switch x := e.(type) {
	case *ast.BoolOp:
		return append_ast_boolop(writer, x, level)
	case *ast.BinOp:
		return append_ast_binop(writer, x, level)
	case *ast.UnaryOp:
		return append_ast_unaryop(writer, x, level)
	case *ast.Lambda:
		return append_ast_lambda(writer, x, level)
	case *ast.IfExp:
		return append_ast_ifexp(writer, x, level)
	case *ast.Dict:
		return append_ast_dict(writer, x)
	case *ast.Set:
		return append_ast_set(writer, x)
	case *ast.GeneratorExp:
		return append_ast_genexp(writer, x)
	case *ast.ListComp:
		return append_ast_listcomp(writer, x)
	case *ast.SetComp:
		return append_ast_setcomp(writer, x)
	case *ast.DictComp:
		return append_ast_dictcomp(writer, x)
	case *ast.Yield:
		return append_ast_yield(writer, x)
	case *ast.YieldFrom:
		return append_ast_yield_from(writer, x)
	case *ast.Await:
		return append_ast_await(writer, x, level)
	case *ast.Compare:
		return append_ast_compare(writer, x, level)
	case *ast.Call:
		return append_ast_call(writer, x)
	case *ast.Constant:
		// e->v.Constant.value == Py_Ellipsis
		if _, ok := x.Value.(ast.EllipsisType); ok {
			append_charp(writer, "...")
			return nil
		}
		if x.Kind != nil {
			writer.WriteString(*x.Kind) // PyUnicodeWriter_WriteStr(writer, e->v.Constant.kind)
		}
		return append_ast_constant(writer, x.Value)
	case *ast.JoinedStr:
		return append_joinedstr(writer, x, false)
	case *ast.TemplateStr:
		return append_templatestr(writer, x)
	case *ast.FormattedValue:
		return append_formattedvalue(writer, x)
	case *ast.Interpolation:
		return append_interpolation(writer, x)
	/* The following exprs can be assignment targets. */
	case *ast.Attribute:
		return append_ast_attribute(writer, x)
	case *ast.Subscript:
		return append_ast_subscript(writer, x)
	case *ast.Starred:
		return append_ast_starred(writer, x)
	case *ast.Slice:
		return append_ast_slice(writer, x)
	case *ast.Name:
		writer.WriteString(x.Id) // PyUnicodeWriter_WriteStr(writer, e->v.Name.id)
		return nil
	case *ast.List:
		return append_ast_list(writer, x)
	case *ast.Tuple:
		return append_ast_tuple(writer, x, level)
	case *ast.NamedExpr:
		return append_named_expr(writer, x, level)
		// No default so compiler emits a warning for unhandled cases
	}
	return pyerr.New("SystemError",
		"unknown expression kind")
}

func expr_as_unicode(e ast.ExprTy, level int) (string, *pyerr.Exception) {
	var writer strings.Builder // PyUnicodeWriter_Create(256)
	writer.Grow(256)

	if ex := append_ast_expr(&writer, e, level); ex != nil {
		// PyUnicodeWriter_Discard(writer)
		return "", ex
	}
	return writer.String(), nil // PyUnicodeWriter_Finish(writer)
}

// _PyAST_ExprAsUnicode returns the string that `from __future__ import
// annotations` stores for the annotation e (e unparsed), or the exception
// that C raises.
func _PyAST_ExprAsUnicode(e ast.ExprTy) (string, *pyerr.Exception) {
	return expr_as_unicode(e, PR_TEST)
}

// The object operations that the unparser calls, over the constants of the
// AST.
//
// orochi: the compiler has no objects yet; a constant of the AST is an
// ast.ConstantValue and a str is generalized UTF-8 (ast.Str). These helpers
// translate the parts of the C API that ast_unparse.c reaches.

// PyObject_Repr returns repr(obj) for a constant of the AST: the reprs of
// ast.ReprConstant (unicode_repr, PyBytes_Repr, float_repr, complex_repr,
// ...), with an int's decimal digits checked against the limit as
// long_to_decimal_string_internal checks them. Tuples and frozensets (which
// compile() accepts in a Constant built by hand) are formatted here so that
// the check reaches their items, as tuple_repr and set_repr call
// PyObject_Repr for each.
func PyObject_Repr(obj ast.ConstantValue) (string, *pyerr.Exception) {
	switch x := obj.(type) {
	case *big.Int:
		return long_to_decimal_string(x)
	case ast.ConstTuple:
		// tuple_repr in Objects/tupleobject.c.
		if len(x) == 0 {
			return "()", nil
		}
		var b strings.Builder
		b.WriteByte('(')
		for i, item := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			s, ex := PyObject_Repr(item)
			if ex != nil {
				return "", ex
			}
			b.WriteString(s)
		}
		if len(x) == 1 {
			b.WriteByte(',')
		}
		b.WriteByte(')')
		return b.String(), nil
	case ast.ConstFrozenSet:
		// set_repr in Objects/setobject.c. orochi: the items come in the
		// order the constant holds them (as ast.ReprConstant gives them),
		// where C iterates the set's hash table.
		if len(x) == 0 {
			return "frozenset()", nil
		}
		var b strings.Builder
		b.WriteString("frozenset({")
		for i, item := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			s, ex := PyObject_Repr(item)
			if ex != nil {
				return "", ex
			}
			b.WriteString(s)
		}
		b.WriteString("})")
		return b.String(), nil
	}
	return ast.ReprConstant(obj), nil
}

// Include/cpython/longintrepr.h (30-bit digits), Include/internal/pycore_long.h
// and Objects/longobject.c.
const (
	PyLong_SHIFT                      = 30
	_PY_LONG_DEFAULT_MAX_STR_DIGITS   = 4300
	_PY_LONG_MAX_STR_DIGITS_THRESHOLD = 640
	_MAX_STR_DIGITS_ERROR_FMT_TO_STR  = "Exceeds the limit (%d digits) for integer string conversion; use sys.set_int_max_str_digits() to increase the limit"
)

// long_to_decimal_string translates long_to_decimal_string_internal in
// Objects/longobject.c (the repr of an int) for the int constants of the
// AST, keeping its two checks of the decimal digit limit.
//
// orochi: C reads the limit from the interpreter
// (sys.set_int_max_str_digits()). The compiler is not given it, so the
// default limit, sys.int_info.default_max_str_digits (4300), applies here
// whatever the interpreter's limit is. big.Int.String computes the digits
// that both C's conversion loop and _pylong.int_to_decimal_string (which C
// switches to past 1000 digits of 30 bits, where the default limit has
// already failed the pre-check) compute.
func long_to_decimal_string(a *big.Int) (string, *pyerr.Exception) {
	size_a := (a.BitLen() + PyLong_SHIFT - 1) / PyLong_SHIFT // _PyLong_DigitCount(a)
	negative := a.Sign() < 0

	/* quick and dirty pre-check for overflowing the decimal digit limit,
	   based on the inequality 10/3 >= log2(10)

	   explanation in https://github.com/python/cpython/pull/96537
	*/
	if size_a >= 10*_PY_LONG_MAX_STR_DIGITS_THRESHOLD/
		(3*PyLong_SHIFT)+2 {
		max_str_digits := _PY_LONG_DEFAULT_MAX_STR_DIGITS // interp->long_state.max_str_digits
		if (max_str_digits > 0) &&
			(max_str_digits/(3*PyLong_SHIFT) <= (size_a-11)/10) {
			return "", pyerr.Newf("ValueError", _MAX_STR_DIGITS_ERROR_FMT_TO_STR,
				max_str_digits)
		}
	}

	str := a.String()
	strlen := len(str)
	if strlen > _PY_LONG_MAX_STR_DIGITS_THRESHOLD {
		max_str_digits := _PY_LONG_DEFAULT_MAX_STR_DIGITS // interp->long_state.max_str_digits
		strlen_nosign := strlen - btoi(negative)
		if (max_str_digits > 0) && (strlen_nosign > max_str_digits) {
			return "", pyerr.Newf("ValueError", _MAX_STR_DIGITS_ERROR_FMT_TO_STR,
				max_str_digits)
		}
	}
	return str, nil
}

// ensure_unicode translates ensure_unicode in Objects/unicodeobject.c: the
// TypeError of the str functions given an object that is not a str.
func ensure_unicode(obj ast.ConstantValue) (string, *pyerr.Exception) {
	s, ok := obj.(ast.Str)
	if !ok {
		return "", pyerr.Newf("TypeError",
			"must be str, not %.100s",
			ast.ConstantTypeName(obj))
	}
	return string(s), nil
}

// PyUnicode_Replace translates PyUnicode_Replace(str, substr, replstr, -1),
// which replaces every occurrence. substr and replstr are ASCII here, so
// replacing their bytes in generalized UTF-8 replaces their code points.
func PyUnicode_Replace(str ast.ConstantValue, substr, replstr string) (string, *pyerr.Exception) {
	s, ex := ensure_unicode(str)
	if ex != nil {
		return "", ex
	}
	return strings.ReplaceAll(s, substr, replstr), nil
}
