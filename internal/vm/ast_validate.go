// Translates Python/ast.c of CPython 3.15.3: _PyAST_Validate, which checks
// the integrity of a syntax tree that compile() gets as an AST object
// (potentially constructed manually).
//
// orochi: how this differs from CPython:
//   - The tree is internal/ast's (see python_ast.go): identifiers are Go
//     strings, an absent optional identifier is the empty string, and the
//     constants are Go values (internal/ast's ConstantValue), or the object
//     itself (a Value) for an object that is not a constant (see
//     obj2ast_constant). So validate_constant and the checks of literals
//     test Go types where C tests the types of objects: *big.Int is an
//     exact int, float64 an exact float, complex128 an exact complex, bool
//     a bool, ast.Str an exact str, ast.Bytes exact bytes, ast.ConstTuple
//     and ast.ConstFrozenSet an exact tuple and frozenset of constants.
//   - ENTER_RECURSIVE() and LEAVE_RECURSIVE() bracket validate_constant,
//     validate_expr, validate_pattern and validate_stmt, and their early
//     returns (return 0 after ENTER_RECURSIVE()) skip LEAVE_RECURSIVE():
//     Py_LeaveRecursiveCall does nothing in CPython, whose recursion checks
//     compare the stack pointer with the stack's limit. orochi counts the
//     calls (ceval.go), so LEAVE_RECURSIVE() is deferred right after
//     ENTER_RECURSIVE() and runs on every return; and the message of the
//     RecursionError is orochi's ("maximum recursion depth exceeded during
//     compilation", where CPython says "Stack overflow (used N kB) during
//     compilation").
//   - Where C dereferences a NULL node that None in a list of patterns or
//     of except handlers leaves in the tree (and crashes), Go panics on the
//     nil node.
//   - _PyAST_GetDocString is internal/compiler's (getDocString) and
//     internal/symtable's: the compiler is the only one that uses it.
//   - As in C, the str of an Interpolation is not checked: any object is
//     accepted there. compile() checks it before it compiles a tree (see
//     astCompilableConstants in python_ast.go).

package vm

import (
	"math/big"

	"github.com/i2y/orochi/internal/ast"
)

// ENTER_RECURSIVE counts a recursing call of the validator. It returns
// true, with RecursionError set, when there are too many: the function
// that uses it then returns 0, as C's macro does.
func ENTER_RECURSIVE(ts *ThreadState) bool {
	return _Py_EnterRecursiveVisit(ts, " during compilation") != 0
}

// LEAVE_RECURSIVE ends a call that ENTER_RECURSIVE counted.
func LEAVE_RECURSIVE(ts *ThreadState) { _Py_LeaveRecursiveCall(ts) }

// VALIDATE_POSITIONS checks the location of node. It returns 1, or 0 with
// ValueError set (where C's macro returns 0 from the function that uses
// it).
func VALIDATE_POSITIONS(ts *ThreadState, node *ast.Loc) int {
	if node.Lineno > node.EndLineno {
		PyErr_Format(ts, PyExc_ValueError,
			"AST node line range (%d, %d) is not valid",
			node.Lineno, node.EndLineno)
		return 0
	}
	if (node.Lineno < 0 && node.EndLineno != node.Lineno) ||
		(node.ColOffset < 0 && node.ColOffset != node.EndColOffset) {
		PyErr_Format(ts, PyExc_ValueError,
			"AST node column range (%d, %d) for line range (%d, %d) is not valid",
			node.ColOffset, node.EndColOffset, node.Lineno, node.EndLineno)
		return 0
	}
	if node.Lineno == node.EndLineno && node.ColOffset > node.EndColOffset {
		PyErr_Format(ts, PyExc_ValueError,
			"line %d, column %d-%d is not a valid range",
			node.Lineno, node.ColOffset, node.EndColOffset)
		return 0
	}
	return 1
}

func validate_name(ts *ThreadState, name ast.Identifier) int {
	forbidden := [...]string{
		"None",
		"True",
		"False",
	}
	for i := 0; i < len(forbidden); i++ {
		if name == forbidden[i] {
			PyErr_Format(ts, PyExc_ValueError, "identifier field can't represent '%s' constant", forbidden[i])
			return 0
		}
	}
	return 1
}

func validate_comprehension(ts *ThreadState, gens []ast.ComprehensionTy) int {
	if len(gens) == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "comprehension with no generators")
		return 0
	}
	for i := 0; i < len(gens); i++ {
		comp := gens[i]
		if validate_expr(ts, comp.Target, ast.Store) == 0 ||
			validate_expr(ts, comp.Iter, ast.Load) == 0 ||
			validate_exprs(ts, comp.Ifs, ast.Load, 0) == 0 {
			return 0
		}
	}
	return 1
}

func validate_keywords(ts *ThreadState, keywords []ast.KeywordTy) int {
	for i := 0; i < len(keywords); i++ {
		if validate_expr(ts, keywords[i].Value, ast.Load) == 0 {
			return 0
		}
	}
	return 1
}

func validate_args(ts *ThreadState, args []ast.ArgTy) int {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if VALIDATE_POSITIONS(ts, arg.GetLoc()) == 0 {
			return 0
		}
		if arg.Annotation != nil && validate_expr(ts, arg.Annotation, ast.Load) == 0 {
			return 0
		}
	}
	return 1
}

func expr_context_name(ctx ast.ExprContextTy) string {
	switch ctx {
	case ast.Load:
		return "Load"
	case ast.Store:
		return "Store"
	case ast.Del:
		return "Del"
		// No default case so compiler emits warning for unhandled cases
	}
	panic("unreachable") // Py_UNREACHABLE()
}

func validate_arguments(ts *ThreadState, args ast.ArgumentsTy) int {
	if validate_args(ts, args.Posonlyargs) == 0 || validate_args(ts, args.Args) == 0 {
		return 0
	}
	if args.Vararg != nil && args.Vararg.Annotation != nil &&
		validate_expr(ts, args.Vararg.Annotation, ast.Load) == 0 {
		return 0
	}
	if validate_args(ts, args.Kwonlyargs) == 0 {
		return 0
	}
	if args.Kwarg != nil && args.Kwarg.Annotation != nil &&
		validate_expr(ts, args.Kwarg.Annotation, ast.Load) == 0 {
		return 0
	}
	if len(args.Defaults) > len(args.Posonlyargs)+len(args.Args) {
		PyErr_SetString(ts, PyExc_ValueError, "more positional defaults than args on arguments")
		return 0
	}
	if len(args.KwDefaults) != len(args.Kwonlyargs) {
		PyErr_SetString(ts, PyExc_ValueError, "length of kwonlyargs is not the same as "+
			"kw_defaults on arguments")
		return 0
	}
	return b2i(validate_exprs(ts, args.Defaults, ast.Load, 0) != 0 && validate_exprs(ts, args.KwDefaults, ast.Load, 1) != 0)
}

// validate_constant checks that value is a constant: None, Ellipsis, an
// int, float, complex, bool, str or bytes, or a tuple or frozenset of
// constants.
// orochi: see the top of the file for the Go types. A Value is an object
// that obj2ast_constant could not turn into a constant: it is rejected
// with C's message, unless it is a tuple or frozenset, which is walked as
// C walks it to find the object to name.
func validate_constant(ts *ThreadState, value ast.ConstantValue) int {
	switch value := value.(type) {
	case ast.NoneType, ast.EllipsisType:
		return 1

	case *big.Int, float64, complex128, bool, ast.Str, ast.Bytes:
		return 1

	case ast.ConstTuple, ast.ConstFrozenSet:
		if ENTER_RECURSIVE(ts) {
			return 0
		}
		defer LEAVE_RECURSIVE(ts) // orochi: see the top of the file

		var items []ast.ConstantValue
		if t, ok := value.(ast.ConstTuple); ok {
			items = t
		} else {
			items = value.(ast.ConstFrozenSet)
		}
		for _, item := range items {
			if validate_constant(ts, item) == 0 {
				return 0
			}
		}

		// LEAVE_RECURSIVE(): deferred above.
		return 1

	case Value:
		if PyTuple_CheckExact(value) || PyFrozenSet_CheckExact(value) {
			if ENTER_RECURSIVE(ts) {
				return 0
			}
			defer LEAVE_RECURSIVE(ts) // orochi: see the top of the file

			it := PyObject_GetIter(ts, value)
			if it.IsNULL() {
				return 0
			}

			for {
				item := PyIter_Next(ts, it)
				if item.IsNULL() {
					if PyErr_Occurred(ts) != nil {
						return 0
					}
					break
				}

				constant, ok := astConstant(ts, item)
				if !ok || validate_constant(ts, constant) == 0 {
					return 0
				}
			}

			// LEAVE_RECURSIVE(): deferred above.
			return 1
		}

		if PyErr_Occurred(ts) == nil {
			PyErr_Format(ts, PyExc_TypeError,
				"got an invalid type in Constant: %s",
				_PyType_Name(Py_TYPE(value)))
		}
		return 0
	}
	PyErr_SetString(ts, PyExc_SystemError, "orochi: unknown kind of constant")
	return 0
}

func validate_expr(ts *ThreadState, exp ast.ExprTy, ctx ast.ExprContextTy) int {
	if VALIDATE_POSITIONS(ts, exp.GetLoc()) == 0 {
		return 0
	}
	ret := -1
	if ENTER_RECURSIVE(ts) {
		return 0
	}
	defer LEAVE_RECURSIVE(ts) // orochi: see the top of the file
	check_ctx := 1
	var actual_ctx ast.ExprContextTy

	/* First check expression context. */
	switch exp.NodeKind() {
	case ast.Attribute_kind:
		actual_ctx = exp.(*ast.Attribute).Ctx
	case ast.Subscript_kind:
		actual_ctx = exp.(*ast.Subscript).Ctx
	case ast.Starred_kind:
		actual_ctx = exp.(*ast.Starred).Ctx
	case ast.Name_kind:
		if validate_name(ts, exp.(*ast.Name).Id) == 0 {
			return 0
		}
		actual_ctx = exp.(*ast.Name).Ctx
	case ast.List_kind:
		actual_ctx = exp.(*ast.List).Ctx
	case ast.Tuple_kind:
		actual_ctx = exp.(*ast.Tuple).Ctx
	default:
		if ctx != ast.Load {
			PyErr_Format(ts, PyExc_ValueError, "expression which can't be "+
				"assigned to in %s context", expr_context_name(ctx))
			return 0
		}
		check_ctx = 0
		/* set actual_ctx to prevent gcc warning */
		actual_ctx = 0
	}
	if check_ctx != 0 && actual_ctx != ctx {
		PyErr_Format(ts, PyExc_ValueError, "expression must have %s context but has %s instead",
			expr_context_name(ctx), expr_context_name(actual_ctx))
		return 0
	}

	/* Now validate expression. */
	switch exp.NodeKind() {
	case ast.BoolOp_kind:
		v := exp.(*ast.BoolOp)
		if len(v.Values) < 2 {
			PyErr_SetString(ts, PyExc_ValueError, "BoolOp with less than 2 values")
			return 0
		}
		ret = validate_exprs(ts, v.Values, ast.Load, 0)
	case ast.BinOp_kind:
		v := exp.(*ast.BinOp)
		ret = b2i(validate_expr(ts, v.Left, ast.Load) != 0 &&
			validate_expr(ts, v.Right, ast.Load) != 0)
	case ast.UnaryOp_kind:
		ret = validate_expr(ts, exp.(*ast.UnaryOp).Operand, ast.Load)
	case ast.Lambda_kind:
		v := exp.(*ast.Lambda)
		ret = b2i(validate_arguments(ts, v.Args) != 0 &&
			validate_expr(ts, v.Body, ast.Load) != 0)
	case ast.IfExp_kind:
		v := exp.(*ast.IfExp)
		ret = b2i(validate_expr(ts, v.Test, ast.Load) != 0 &&
			validate_expr(ts, v.Body, ast.Load) != 0 &&
			validate_expr(ts, v.Orelse, ast.Load) != 0)
	case ast.Dict_kind:
		v := exp.(*ast.Dict)
		if len(v.Keys) != len(v.Values) {
			PyErr_SetString(ts, PyExc_ValueError,
				"Dict doesn't have the same number of keys as values")
			return 0
		}
		/* null_ok=1 for keys expressions to allow dict unpacking to work in
		   dict literals, i.e. ``{**{a:b}}`` */
		ret = b2i(validate_exprs(ts, v.Keys, ast.Load /*null_ok=*/, 1) != 0 &&
			validate_exprs(ts, v.Values, ast.Load /*null_ok=*/, 0) != 0)
	case ast.Set_kind:
		ret = validate_exprs(ts, exp.(*ast.Set).Elts, ast.Load, 0)
	// #define COMP(NAME) ...
	case ast.ListComp_kind:
		v := exp.(*ast.ListComp)
		ret = b2i(validate_comprehension(ts, v.Generators) != 0 &&
			validate_expr(ts, v.Elt, ast.Load) != 0)
	case ast.SetComp_kind:
		v := exp.(*ast.SetComp)
		ret = b2i(validate_comprehension(ts, v.Generators) != 0 &&
			validate_expr(ts, v.Elt, ast.Load) != 0)
	case ast.GeneratorExp_kind:
		v := exp.(*ast.GeneratorExp)
		ret = b2i(validate_comprehension(ts, v.Generators) != 0 &&
			validate_expr(ts, v.Elt, ast.Load) != 0)
	// #undef COMP
	case ast.DictComp_kind:
		v := exp.(*ast.DictComp)
		ret = b2i(validate_comprehension(ts, v.Generators) != 0 &&
			validate_expr(ts, v.Key, ast.Load) != 0)
		if ret != 0 && v.Value != nil {
			ret = validate_expr(ts, v.Value, ast.Load)
		}
	case ast.Yield_kind:
		v := exp.(*ast.Yield)
		ret = b2i(v.Value == nil || validate_expr(ts, v.Value, ast.Load) != 0)
	case ast.YieldFrom_kind:
		ret = validate_expr(ts, exp.(*ast.YieldFrom).Value, ast.Load)
	case ast.Await_kind:
		ret = validate_expr(ts, exp.(*ast.Await).Value, ast.Load)
	case ast.Compare_kind:
		v := exp.(*ast.Compare)
		if len(v.Comparators) == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "Compare with no comparators")
			return 0
		}
		if len(v.Comparators) !=
			len(v.Ops) {
			PyErr_SetString(ts, PyExc_ValueError, "Compare has a different number "+
				"of comparators and operands")
			return 0
		}
		ret = b2i(validate_exprs(ts, v.Comparators, ast.Load, 0) != 0 &&
			validate_expr(ts, v.Left, ast.Load) != 0)
	case ast.Call_kind:
		v := exp.(*ast.Call)
		ret = b2i(validate_expr(ts, v.Func, ast.Load) != 0 &&
			validate_exprs(ts, v.Args, ast.Load, 0) != 0 &&
			validate_keywords(ts, v.Keywords) != 0)
	case ast.Constant_kind:
		if validate_constant(ts, exp.(*ast.Constant).Value) == 0 {
			return 0
		}
		ret = 1
	case ast.JoinedStr_kind:
		ret = validate_exprs(ts, exp.(*ast.JoinedStr).Values, ast.Load, 0)
	case ast.TemplateStr_kind:
		ret = validate_exprs(ts, exp.(*ast.TemplateStr).Values, ast.Load, 0)
	case ast.FormattedValue_kind:
		v := exp.(*ast.FormattedValue)
		if validate_expr(ts, v.Value, ast.Load) == 0 {
			return 0
		}
		if v.FormatSpec != nil {
			ret = validate_expr(ts, v.FormatSpec, ast.Load)
			break
		}
		ret = 1
	case ast.Interpolation_kind:
		v := exp.(*ast.Interpolation)
		if validate_expr(ts, v.Value, ast.Load) == 0 {
			return 0
		}
		if v.FormatSpec != nil {
			ret = validate_expr(ts, v.FormatSpec, ast.Load)
			break
		}
		ret = 1
	case ast.Attribute_kind:
		ret = validate_expr(ts, exp.(*ast.Attribute).Value, ast.Load)
	case ast.Subscript_kind:
		v := exp.(*ast.Subscript)
		ret = b2i(validate_expr(ts, v.Slice, ast.Load) != 0 &&
			validate_expr(ts, v.Value, ast.Load) != 0)
	case ast.Starred_kind:
		ret = validate_expr(ts, exp.(*ast.Starred).Value, ctx)
	case ast.Slice_kind:
		v := exp.(*ast.Slice)
		ret = b2i((v.Lower == nil || validate_expr(ts, v.Lower, ast.Load) != 0) &&
			(v.Upper == nil || validate_expr(ts, v.Upper, ast.Load) != 0) &&
			(v.Step == nil || validate_expr(ts, v.Step, ast.Load) != 0))
	case ast.List_kind:
		ret = validate_exprs(ts, exp.(*ast.List).Elts, ctx, 0)
	case ast.Tuple_kind:
		ret = validate_exprs(ts, exp.(*ast.Tuple).Elts, ctx, 0)
	case ast.NamedExpr_kind:
		v := exp.(*ast.NamedExpr)
		if v.Target.NodeKind() != ast.Name_kind {
			PyErr_SetString(ts, PyExc_TypeError,
				"NamedExpr target must be a Name")
			return 0
		}
		ret = validate_expr(ts, v.Value, ast.Load)
	/* This last case doesn't have any checking. */
	case ast.Name_kind:
		ret = 1
		// No default case so compiler emits warning for unhandled cases
	}
	if ret < 0 {
		PyErr_SetString(ts, PyExc_SystemError, "unexpected expression")
		ret = 0
	}
	// LEAVE_RECURSIVE(): deferred above.
	return ret
}

// Note: the ensure_literal_* functions are only used to validate a restricted
// set of non-recursive literals that have already been checked with
// validate_expr, so they don't accept the validator state
func ensure_literal_number(exp ast.ExprTy, allow_real bool, allow_imaginary bool) int {
	value := exp.(*ast.Constant).Value
	_, isFloat := value.(float64)
	_, isLong := value.(*big.Int)
	_, isComplex := value.(complex128)
	return b2i((allow_real && isFloat) ||
		(allow_real && isLong) ||
		(allow_imaginary && isComplex))
}

func ensure_literal_signed(exp ast.ExprTy, allow_real bool, allow_imaginary bool) int {
	v := exp.(*ast.UnaryOp)
	// Must be negation or positive ...
	if v.Op != ast.USub && v.Op != ast.UAdd {
		return 0
	}
	// ... of a constant ...
	operand := v.Operand
	if operand.NodeKind() != ast.Constant_kind {
		return 0
	}
	// ... number
	return ensure_literal_number(operand, allow_real, allow_imaginary)
}

func ensure_literal_complex(exp ast.ExprTy) int {
	v := exp.(*ast.BinOp)
	left := v.Left
	right := v.Right
	// Ensure op is addition or subtraction
	if v.Op != ast.Add && v.Op != ast.Sub {
		return 0
	}
	// Check LHS is a real number (potentially signed)
	switch left.NodeKind() {
	case ast.Constant_kind:
		if ensure_literal_number(left /*real=*/, true /*imaginary=*/, false) == 0 {
			return 0
		}
	case ast.UnaryOp_kind:
		if ensure_literal_signed(left /*real=*/, true /*imaginary=*/, false) == 0 {
			return 0
		}
	default:
		return 0
	}
	// Check RHS is an imaginary number (no separate sign allowed)
	switch right.NodeKind() {
	case ast.Constant_kind:
		if ensure_literal_number(right /*real=*/, false /*imaginary=*/, true) == 0 {
			return 0
		}
	default:
		return 0
	}
	return 1
}

func validate_pattern_match_value(ts *ThreadState, exp ast.ExprTy) int {
	if validate_expr(ts, exp, ast.Load) == 0 {
		return 0
	}

	switch exp.NodeKind() {
	case ast.Constant_kind:
		/* Ellipsis and immutable sequences are not allowed.
		   For True, False and None, MatchSingleton() should
		   be used */
		if validate_expr(ts, exp, ast.Load) == 0 {
			return 0
		}
		literal := exp.(*ast.Constant).Value
		switch literal.(type) {
		case *big.Int, float64, ast.Bytes, complex128, ast.Str:
			return 1
		}
		PyErr_SetString(ts, PyExc_ValueError,
			"unexpected constant inside of a literal pattern")
		return 0
	case ast.Attribute_kind:
		// Constants and attribute lookups are always permitted
		return 1
	case ast.UnaryOp_kind:
		// Signed numbers are permitted (whether real or imaginary)
		// Compiler will complain if AST folding doesn't create a constant
		if ensure_literal_signed(exp /*real=*/, true /*imaginary=*/, true) != 0 {
			return 1
		}
	case ast.BinOp_kind:
		// Complex literals are permitted
		// Compiler will complain if AST folding doesn't create a constant
		if ensure_literal_complex(exp) != 0 {
			return 1
		}
	case ast.JoinedStr_kind, ast.TemplateStr_kind:
		// Handled in the later stages
		return 1
	default:
	}
	PyErr_SetString(ts, PyExc_ValueError,
		"patterns may only match literals and attribute lookups")
	return 0
}

func validate_capture(ts *ThreadState, name ast.Identifier) int {
	if name == "_" {
		PyErr_Format(ts, PyExc_ValueError, "can't capture name '_' in patterns")
		return 0
	}
	return validate_name(ts, name)
}

func validate_pattern(ts *ThreadState, p ast.PatternTy, star_ok int) int {
	if VALIDATE_POSITIONS(ts, p.GetLoc()) == 0 {
		return 0
	}
	ret := -1
	if ENTER_RECURSIVE(ts) {
		return 0
	}
	defer LEAVE_RECURSIVE(ts) // orochi: see the top of the file
	switch p.NodeKind() {
	case ast.MatchValue_kind:
		ret = validate_pattern_match_value(ts, p.(*ast.MatchValue).Value)
	case ast.MatchSingleton_kind:
		switch p.(*ast.MatchSingleton).Value.(type) {
		case ast.NoneType, bool:
			ret = 1
		default:
			ret = 0
		}
		if ret == 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"MatchSingleton can only contain True, False and None")
		}
	case ast.MatchSequence_kind:
		ret = validate_patterns(ts, p.(*ast.MatchSequence).Patterns /*star_ok=*/, 1)
	case ast.MatchMapping_kind:
		v := p.(*ast.MatchMapping)
		if len(v.Keys) != len(v.Patterns) {
			PyErr_SetString(ts, PyExc_ValueError,
				"MatchMapping doesn't have the same number of keys as patterns")
			ret = 0
			break
		}

		if v.Rest != "" && validate_capture(ts, v.Rest) == 0 {
			ret = 0
			break
		}

		keys := v.Keys
		for i := 0; i < len(keys); i++ {
			key := keys[i]
			if key == nil {
				return none_disallowed(ts, "expression")
			}
			if key.NodeKind() == ast.Constant_kind {
				switch key.(*ast.Constant).Value.(type) {
				case ast.NoneType, bool:
					/* validate_pattern_match_value will ensure the key
					   doesn't contain True, False and None but it is
					   syntactically valid, so we will pass those on in
					   a special case. */
					continue
				}
			}
			if validate_pattern_match_value(ts, key) == 0 {
				ret = 0
				break
			}
		}
		if ret == 0 {
			break
		}
		ret = validate_patterns(ts, v.Patterns /*star_ok=*/, 0)
	case ast.MatchClass_kind:
		v := p.(*ast.MatchClass)
		if len(v.KwdAttrs) != len(v.KwdPatterns) {
			PyErr_SetString(ts, PyExc_ValueError,
				"MatchClass doesn't have the same number of keyword attributes as patterns")
			ret = 0
			break
		}
		if validate_expr(ts, v.Cls, ast.Load) == 0 {
			ret = 0
			break
		}

		cls := v.Cls
		for {
			if cls.NodeKind() == ast.Name_kind {
				break
			} else if cls.NodeKind() == ast.Attribute_kind {
				cls = cls.(*ast.Attribute).Value
				continue
			} else {
				PyErr_SetString(ts, PyExc_ValueError,
					"MatchClass cls field can only contain Name or Attribute nodes.")
				ret = 0
				break
			}
		}
		if ret == 0 {
			break
		}

		for i := 0; i < len(v.KwdAttrs); i++ {
			identifier := v.KwdAttrs[i]
			if validate_name(ts, identifier) == 0 {
				ret = 0
				break
			}
		}
		if ret == 0 {
			break
		}

		if validate_patterns(ts, v.Patterns /*star_ok=*/, 0) == 0 {
			ret = 0
			break
		}

		ret = validate_patterns(ts, v.KwdPatterns /*star_ok=*/, 0)
	case ast.MatchStar_kind:
		v := p.(*ast.MatchStar)
		if star_ok == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "can't use MatchStar here")
			ret = 0
			break
		}
		ret = b2i(v.Name == "" || validate_capture(ts, v.Name) != 0)
	case ast.MatchAs_kind:
		v := p.(*ast.MatchAs)
		if v.Name != "" && validate_capture(ts, v.Name) == 0 {
			ret = 0
			break
		}
		if v.Pattern == nil {
			ret = 1
		} else if v.Name == "" {
			PyErr_SetString(ts, PyExc_ValueError,
				"MatchAs must specify a target name if a pattern is given")
			ret = 0
		} else {
			ret = validate_pattern(ts, v.Pattern /*star_ok=*/, 0)
		}
	case ast.MatchOr_kind:
		v := p.(*ast.MatchOr)
		if len(v.Patterns) < 2 {
			PyErr_SetString(ts, PyExc_ValueError,
				"MatchOr requires at least 2 patterns")
			ret = 0
			break
		}
		ret = validate_patterns(ts, v.Patterns /*star_ok=*/, 0)
		// No default case, so the compiler will emit a warning if new pattern
		// kinds are added without being handled here
	}
	if ret < 0 {
		PyErr_SetString(ts, PyExc_SystemError, "unexpected pattern")
		ret = 0
	}
	// LEAVE_RECURSIVE(): deferred above.
	return ret
}

// _validate_nonempty_seq checks that the sequence what of owner, of
// length n, is not empty.
// orochi: C takes the asdl_seq (validate_nonempty_seq casts it); the
// slices of internal/ast have different types, so this takes the length.
func _validate_nonempty_seq(ts *ThreadState, n int, what string, owner string) int {
	if n != 0 {
		return 1
	}
	PyErr_Format(ts, PyExc_ValueError, "empty %s on %s", what, owner)
	return 0
}

// validate_nonempty_seq is C's macro of the same name.
func validate_nonempty_seq[T any](ts *ThreadState, seq []T, what string, owner string) int {
	return _validate_nonempty_seq(ts, len(seq), what, owner)
}

func validate_import_names(ts *ThreadState, seq []ast.AliasTy, what string, owner string) int {
	if validate_nonempty_seq(ts, seq, what, owner) == 0 {
		return 0
	}
	for _, alias := range seq {
		if validate_name(ts, alias.Name) == 0 ||
			(alias.Asname != "" && validate_name(ts, alias.Asname) == 0) {
			return 0
		}
	}
	return 1
}

func validate_assignlist(ts *ThreadState, targets []ast.ExprTy, ctx ast.ExprContextTy) int {
	owner := "Assign"
	if ctx == ast.Del {
		owner = "Delete"
	}
	return b2i(validate_nonempty_seq(ts, targets, "targets", owner) != 0 &&
		validate_exprs(ts, targets, ctx, 0) != 0)
}

func validate_body(ts *ThreadState, body []ast.StmtTy, owner string) int {
	return b2i(validate_nonempty_seq(ts, body, "body", owner) != 0 && validate_stmts(ts, body) != 0)
}

func validate_stmt(ts *ThreadState, stmt ast.StmtTy) int {
	if VALIDATE_POSITIONS(ts, stmt.GetLoc()) == 0 {
		return 0
	}
	ret := -1
	if ENTER_RECURSIVE(ts) {
		return 0
	}
	defer LEAVE_RECURSIVE(ts) // orochi: see the top of the file
	switch stmt.NodeKind() {
	case ast.FunctionDef_kind:
		v := stmt.(*ast.FunctionDef)
		ret = b2i(validate_body(ts, v.Body, "FunctionDef") != 0 &&
			validate_name(ts, v.Name) != 0 &&
			validate_type_params(ts, v.TypeParams) != 0 &&
			validate_arguments(ts, v.Args) != 0 &&
			validate_exprs(ts, v.DecoratorList, ast.Load, 0) != 0 &&
			(v.Returns == nil ||
				validate_expr(ts, v.Returns, ast.Load) != 0))
	case ast.ClassDef_kind:
		v := stmt.(*ast.ClassDef)
		ret = b2i(validate_body(ts, v.Body, "ClassDef") != 0 &&
			validate_name(ts, v.Name) != 0 &&
			validate_type_params(ts, v.TypeParams) != 0 &&
			validate_exprs(ts, v.Bases, ast.Load, 0) != 0 &&
			validate_keywords(ts, v.Keywords) != 0 &&
			validate_exprs(ts, v.DecoratorList, ast.Load, 0) != 0)
	case ast.Return_kind:
		v := stmt.(*ast.Return)
		ret = b2i(v.Value == nil || validate_expr(ts, v.Value, ast.Load) != 0)
	case ast.Delete_kind:
		ret = validate_assignlist(ts, stmt.(*ast.Delete).Targets, ast.Del)
	case ast.Assign_kind:
		v := stmt.(*ast.Assign)
		ret = b2i(validate_assignlist(ts, v.Targets, ast.Store) != 0 &&
			validate_expr(ts, v.Value, ast.Load) != 0)
	case ast.AugAssign_kind:
		v := stmt.(*ast.AugAssign)
		ret = b2i(validate_expr(ts, v.Target, ast.Store) != 0 &&
			validate_expr(ts, v.Value, ast.Load) != 0)
	case ast.AnnAssign_kind:
		v := stmt.(*ast.AnnAssign)
		if v.Target.NodeKind() != ast.Name_kind &&
			v.Simple != 0 {
			PyErr_SetString(ts, PyExc_TypeError,
				"AnnAssign with simple non-Name target")
			return 0
		}
		ret = b2i(validate_expr(ts, v.Target, ast.Store) != 0 &&
			(v.Value == nil ||
				validate_expr(ts, v.Value, ast.Load) != 0) &&
			validate_expr(ts, v.Annotation, ast.Load) != 0)
	case ast.TypeAlias_kind:
		v := stmt.(*ast.TypeAlias)
		if v.Name.NodeKind() != ast.Name_kind {
			PyErr_SetString(ts, PyExc_TypeError,
				"TypeAlias with non-Name name")
			return 0
		}
		ret = b2i(validate_expr(ts, v.Name, ast.Store) != 0 &&
			validate_type_params(ts, v.TypeParams) != 0 &&
			validate_expr(ts, v.Value, ast.Load) != 0)
	case ast.For_kind:
		v := stmt.(*ast.For)
		ret = b2i(validate_expr(ts, v.Target, ast.Store) != 0 &&
			validate_expr(ts, v.Iter, ast.Load) != 0 &&
			validate_body(ts, v.Body, "For") != 0 &&
			validate_stmts(ts, v.Orelse) != 0)
	case ast.AsyncFor_kind:
		v := stmt.(*ast.AsyncFor)
		ret = b2i(validate_expr(ts, v.Target, ast.Store) != 0 &&
			validate_expr(ts, v.Iter, ast.Load) != 0 &&
			validate_body(ts, v.Body, "AsyncFor") != 0 &&
			validate_stmts(ts, v.Orelse) != 0)
	case ast.While_kind:
		v := stmt.(*ast.While)
		ret = b2i(validate_expr(ts, v.Test, ast.Load) != 0 &&
			validate_body(ts, v.Body, "While") != 0 &&
			validate_stmts(ts, v.Orelse) != 0)
	case ast.If_kind:
		v := stmt.(*ast.If)
		ret = b2i(validate_expr(ts, v.Test, ast.Load) != 0 &&
			validate_body(ts, v.Body, "If") != 0 &&
			validate_stmts(ts, v.Orelse) != 0)
	case ast.With_kind:
		v := stmt.(*ast.With)
		if validate_nonempty_seq(ts, v.Items, "items", "With") == 0 {
			return 0
		}
		for i := 0; i < len(v.Items); i++ {
			item := v.Items[i]
			if validate_expr(ts, item.ContextExpr, ast.Load) == 0 ||
				(item.OptionalVars != nil && validate_expr(ts, item.OptionalVars, ast.Store) == 0) {
				return 0
			}
		}
		ret = validate_body(ts, v.Body, "With")
	case ast.AsyncWith_kind:
		v := stmt.(*ast.AsyncWith)
		if validate_nonempty_seq(ts, v.Items, "items", "AsyncWith") == 0 {
			return 0
		}
		for i := 0; i < len(v.Items); i++ {
			item := v.Items[i]
			if validate_expr(ts, item.ContextExpr, ast.Load) == 0 ||
				(item.OptionalVars != nil && validate_expr(ts, item.OptionalVars, ast.Store) == 0) {
				return 0
			}
		}
		ret = validate_body(ts, v.Body, "AsyncWith")
	case ast.Match_kind:
		v := stmt.(*ast.Match)
		if validate_expr(ts, v.Subject, ast.Load) == 0 ||
			validate_nonempty_seq(ts, v.Cases, "cases", "Match") == 0 {
			return 0
		}
		for i := 0; i < len(v.Cases); i++ {
			m := v.Cases[i]
			if validate_pattern(ts, m.Pattern /*star_ok=*/, 0) == 0 ||
				(m.Guard != nil && validate_expr(ts, m.Guard, ast.Load) == 0) ||
				validate_body(ts, m.Body, "match_case") == 0 {
				return 0
			}
		}
		ret = 1
	case ast.Raise_kind:
		v := stmt.(*ast.Raise)
		if v.Exc != nil {
			ret = b2i(validate_expr(ts, v.Exc, ast.Load) != 0 &&
				(v.Cause == nil || validate_expr(ts, v.Cause, ast.Load) != 0))
			break
		}
		if v.Cause != nil {
			PyErr_SetString(ts, PyExc_ValueError, "Raise with cause but no exception")
			return 0
		}
		ret = 1
	case ast.Try_kind:
		v := stmt.(*ast.Try)
		if validate_body(ts, v.Body, "Try") == 0 {
			return 0
		}
		if len(v.Handlers) == 0 &&
			len(v.Finalbody) == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "Try has neither except handlers nor finalbody")
			return 0
		}
		if len(v.Handlers) == 0 &&
			len(v.Orelse) != 0 {
			PyErr_SetString(ts, PyExc_ValueError, "Try has orelse but no except handlers")
			return 0
		}
		for i := 0; i < len(v.Handlers); i++ {
			if v.Handlers[i] == nil {
				return none_disallowed(ts, "except handler")
			}
			handler := v.Handlers[i].(*ast.ExceptHandler)
			if VALIDATE_POSITIONS(ts, handler.GetLoc()) == 0 {
				return 0
			}
			if (handler.Type != nil &&
				validate_expr(ts, handler.Type, ast.Load) == 0) ||
				(handler.Name != "" && validate_name(ts, handler.Name) == 0) ||
				validate_body(ts, handler.Body, "ExceptHandler") == 0 {
				return 0
			}
		}
		ret = b2i((len(v.Finalbody) == 0 ||
			validate_stmts(ts, v.Finalbody) != 0) &&
			(len(v.Orelse) == 0 ||
				validate_stmts(ts, v.Orelse) != 0))
	case ast.TryStar_kind:
		v := stmt.(*ast.TryStar)
		if validate_body(ts, v.Body, "TryStar") == 0 {
			return 0
		}
		if len(v.Handlers) == 0 &&
			len(v.Finalbody) == 0 {
			PyErr_SetString(ts, PyExc_ValueError, "TryStar has neither except handlers nor finalbody")
			return 0
		}
		if len(v.Handlers) == 0 &&
			len(v.Orelse) != 0 {
			PyErr_SetString(ts, PyExc_ValueError, "TryStar has orelse but no except handlers")
			return 0
		}
		// Unlike Try, C does not check the names of these handlers.
		for i := 0; i < len(v.Handlers); i++ {
			if v.Handlers[i] == nil {
				return none_disallowed(ts, "except handler")
			}
			handler := v.Handlers[i].(*ast.ExceptHandler)
			if (handler.Type != nil &&
				validate_expr(ts, handler.Type, ast.Load) == 0) ||
				validate_body(ts, handler.Body, "ExceptHandler") == 0 {
				return 0
			}
		}
		ret = b2i((len(v.Finalbody) == 0 ||
			validate_stmts(ts, v.Finalbody) != 0) &&
			(len(v.Orelse) == 0 ||
				validate_stmts(ts, v.Orelse) != 0))
	case ast.Assert_kind:
		v := stmt.(*ast.Assert)
		ret = b2i(validate_expr(ts, v.Test, ast.Load) != 0 &&
			(v.Msg == nil || validate_expr(ts, v.Msg, ast.Load) != 0))
	case ast.Import_kind:
		ret = validate_import_names(ts, stmt.(*ast.Import).Names, "names", "Import")
	case ast.ImportFrom_kind:
		v := stmt.(*ast.ImportFrom)
		if v.Level < 0 {
			PyErr_SetString(ts, PyExc_ValueError, "Negative ImportFrom level")
			return 0
		}
		ret = validate_import_names(ts, v.Names, "names", "ImportFrom")
	case ast.Global_kind:
		ret = validate_nonempty_seq(ts, stmt.(*ast.Global).Names, "names", "Global")
	case ast.Nonlocal_kind:
		ret = validate_nonempty_seq(ts, stmt.(*ast.Nonlocal).Names, "names", "Nonlocal")
	case ast.Expr_kind:
		ret = validate_expr(ts, stmt.(*ast.Expr).Value, ast.Load)
	case ast.AsyncFunctionDef_kind:
		v := stmt.(*ast.AsyncFunctionDef)
		ret = b2i(validate_body(ts, v.Body, "AsyncFunctionDef") != 0 &&
			validate_name(ts, v.Name) != 0 &&
			validate_type_params(ts, v.TypeParams) != 0 &&
			validate_arguments(ts, v.Args) != 0 &&
			validate_exprs(ts, v.DecoratorList, ast.Load, 0) != 0 &&
			(v.Returns == nil ||
				validate_expr(ts, v.Returns, ast.Load) != 0))
	case ast.Pass_kind, ast.Break_kind, ast.Continue_kind:
		ret = 1
		// No default case so compiler emits warning for unhandled cases
	}
	if ret < 0 {
		PyErr_SetString(ts, PyExc_SystemError, "unexpected statement")
		ret = 0
	}
	// LEAVE_RECURSIVE(): deferred above.
	return ret
}

func validate_stmts(ts *ThreadState, seq []ast.StmtTy) int {
	for i := 0; i < len(seq); i++ {
		stmt := seq[i]
		if stmt != nil {
			if validate_stmt(ts, stmt) == 0 {
				return 0
			}
		} else {
			PyErr_SetString(ts, PyExc_ValueError,
				"None disallowed in statement list")
			return 0
		}
	}
	return 1
}

func validate_exprs(ts *ThreadState, exprs []ast.ExprTy, ctx ast.ExprContextTy, null_ok int) int {
	for i := 0; i < len(exprs); i++ {
		expr := exprs[i]
		if expr != nil {
			if validate_expr(ts, expr, ctx) == 0 {
				return 0
			}
		} else if null_ok == 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"None disallowed in expression list")
			return 0
		}

	}
	return 1
}

// none_disallowed raises the ValueError of a None in the list of what.
// orochi: for the lists of except handlers, patterns, mapping keys and type
// parameters, where C reads through the NULL and crashes. The message is
// that of the lists of statements and expressions.
func none_disallowed(ts *ThreadState, what string) int {
	PyErr_Format(ts, PyExc_ValueError, "None disallowed in %s list", what)
	return 0
}

func validate_patterns(ts *ThreadState, patterns []ast.PatternTy, star_ok int) int {
	for i := 0; i < len(patterns); i++ {
		pattern := patterns[i]
		if pattern == nil {
			return none_disallowed(ts, "pattern")
		}
		if validate_pattern(ts, pattern, star_ok) == 0 {
			return 0
		}
	}
	return 1
}

func validate_typeparam(ts *ThreadState, tp ast.TypeParamTy) int {
	if VALIDATE_POSITIONS(ts, tp.GetLoc()) == 0 {
		return 0
	}
	ret := -1
	switch tp.NodeKind() {
	case ast.TypeVar_kind:
		v := tp.(*ast.TypeVar)
		ret = b2i(validate_name(ts, v.Name) != 0 &&
			(v.Bound == nil ||
				validate_expr(ts, v.Bound, ast.Load) != 0) &&
			(v.DefaultValue == nil ||
				validate_expr(ts, v.DefaultValue, ast.Load) != 0))
	case ast.ParamSpec_kind:
		v := tp.(*ast.ParamSpec)
		ret = b2i(validate_name(ts, v.Name) != 0 &&
			(v.DefaultValue == nil ||
				validate_expr(ts, v.DefaultValue, ast.Load) != 0))
	case ast.TypeVarTuple_kind:
		v := tp.(*ast.TypeVarTuple)
		ret = b2i(validate_name(ts, v.Name) != 0 &&
			(v.DefaultValue == nil ||
				validate_expr(ts, v.DefaultValue, ast.Load) != 0))
	}
	return ret
}

func validate_type_params(ts *ThreadState, tps []ast.TypeParamTy) int {
	var i int
	for i = 0; i < len(tps); i++ {
		tp := tps[i]
		if tp == nil {
			return none_disallowed(ts, "type parameter")
		}
		if validate_typeparam(ts, tp) == 0 {
			return 0
		}
	}
	return 1
}

// _PyAST_Validate checks the tree mod, which compile() got as an AST
// object. It returns 1, or 0 with an exception set.
func _PyAST_Validate(ts *ThreadState, mod ast.ModTy) int {
	res := -1

	switch mod.NodeKind() {
	case ast.Module_kind:
		res = validate_stmts(ts, mod.(*ast.Module).Body)
	case ast.Interactive_kind:
		res = validate_stmts(ts, mod.(*ast.Interactive).Body)
	case ast.Expression_kind:
		res = validate_expr(ts, mod.(*ast.Expression).Body, ast.Load)
	case ast.FunctionType_kind:
		v := mod.(*ast.FunctionType)
		res = b2i(validate_exprs(ts, v.Argtypes, ast.Load /*null_ok=*/, 0) != 0 &&
			validate_expr(ts, v.Returns, ast.Load) != 0)
		// No default case so compiler emits warning for unhandled cases
	}

	if res < 0 {
		PyErr_SetString(ts, PyExc_SystemError, "impossible module node")
		return 0
	}
	return res
}
