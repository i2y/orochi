package parser

// The functions of Parser/pegen.c, pegen_errors.c and action_helpers.c that
// the generated parser and pegen_h.go call, with the signatures their
// translations must keep. Each moves to its file when translated; this file
// goes away when the last one does.

import "github.com/i2y/orochi/internal/ast"

const notTranslated = "parser: not translated yet"

// pegen.c

func _PyPegen_insert_memo(p *Parser, mark int, type_ int, node any) int { panic(notTranslated) }
func _PyPegen_update_memo(p *Parser, mark int, type_ int, node any) int { panic(notTranslated) }
func _PyPegen_is_memoized(p *Parser, type_ int, pres *any) int          { panic(notTranslated) }

func _PyPegen_lookahead(positive int, func_ func(*Parser) any, p *Parser) int {
	panic(notTranslated)
}
func _PyPegen_lookahead_for_expr(positive int, func_ func(*Parser) ast.ExprTy, p *Parser) int {
	panic(notTranslated)
}
func _PyPegen_lookahead_for_stmt(positive int, func_ func(*Parser) ast.StmtTy, p *Parser) int {
	panic(notTranslated)
}
func _PyPegen_lookahead_with_int(positive int, func_ func(*Parser, int) *Token, p *Parser, arg int) int {
	panic(notTranslated)
}
func _PyPegen_lookahead_with_string(positive int, func_ func(*Parser, string) ast.ExprTy, p *Parser, arg string) int {
	panic(notTranslated)
}

func _PyPegen_expect_token(p *Parser, type_ int) *Token { panic(notTranslated) }
func _PyPegen_expect_forced_result(p *Parser, result any, expected string) any {
	panic(notTranslated)
}
func _PyPegen_expect_forced_token(p *Parser, type_ int, expected string) *Token {
	panic(notTranslated)
}
func _PyPegen_expect_soft_keyword(p *Parser, keyword string) ast.ExprTy { panic(notTranslated) }
func _PyPegen_soft_keyword_token(p *Parser) ast.ExprTy                  { panic(notTranslated) }
func _PyPegen_get_last_nonnwhitespace_token(p *Parser) *Token           { panic(notTranslated) }
func _PyPegen_fill_token(p *Parser) int                                 { panic(notTranslated) }
func _PyPegen_name_token(p *Parser) ast.ExprTy                          { panic(notTranslated) }
func _PyPegen_number_token(p *Parser) ast.ExprTy                        { panic(notTranslated) }

// _PyPegen_string_token returns the STRING token at the mark, as a *Token,
// or nil. It returns void * in C.
func _PyPegen_string_token(p *Parser) any { panic(notTranslated) }

func _PyPegen_new_type_comment(p *Parser, s string) *string { panic(notTranslated) }

// pegen_errors.c

func _Pypegen_stack_overflow(p *Parser) { panic(notTranslated) }

// _PyPegen_raise_error raises errtype at the last token, or at the next one
// with use_mark. errmsg is a PyUnicode_FromFormat format: %s and %U take a
// string, %d, %i and %zd an int, %c an int (a code point), %% is a percent.
func _PyPegen_raise_error(p *Parser, errtype string, use_mark int, errmsg string, va ...any) any {
	panic(notTranslated)
}

// _PyPegen_raise_error_known_location raises errtype at a location with
// 1-based columns (or CURRENT_POS).
func _PyPegen_raise_error_known_location(p *Parser, errtype string, lineno, col_offset, end_lineno, end_col_offset int, errmsg string, va []any) any {
	panic(notTranslated)
}

// action_helpers.c

func _PyPegen_singleton_seq(p *Parser, a any) ast.AsdlSeq { panic(notTranslated) }
func _PyPegen_seq_insert_in_front(p *Parser, a any, seq ast.AsdlSeq) ast.AsdlSeq {
	panic(notTranslated)
}
func _PyPegen_seq_append_to_end(p *Parser, seq ast.AsdlSeq, a any) ast.AsdlSeq { panic(notTranslated) }
func _PyPegen_seq_flatten(p *Parser, seqs ast.AsdlSeq) ast.AsdlSeq             { panic(notTranslated) }
func _PyPegen_join_names_with_dot(p *Parser, first_name, second_name ast.ExprTy) ast.ExprTy {
	panic(notTranslated)
}
func _PyPegen_seq_count_dots(seq ast.AsdlSeq) int { panic(notTranslated) }
func _PyPegen_alias_for_star(p *Parser, lineno, col_offset, end_lineno, end_col_offset int) ast.AliasTy {
	panic(notTranslated)
}
func _PyPegen_map_names_to_ids(p *Parser, seq ast.AsdlExprSeq) ast.AsdlIdentifierSeq {
	panic(notTranslated)
}
func _PyPegen_cmpop_expr_pair(p *Parser, cmpop ast.CmpopTy, expr ast.ExprTy) *CmpopExprPair {
	panic(notTranslated)
}
func _PyPegen_get_cmpops(p *Parser, seq ast.AsdlSeq) []ast.CmpopTy  { panic(notTranslated) }
func _PyPegen_get_exprs(p *Parser, seq ast.AsdlSeq) ast.AsdlExprSeq { panic(notTranslated) }
func _PyPegen_set_expr_context(p *Parser, expr ast.ExprTy, ctx ast.ExprContextTy) ast.ExprTy {
	panic(notTranslated)
}
func _PyPegen_key_value_pair(p *Parser, key, value ast.ExprTy) *KeyValuePair { panic(notTranslated) }
func _PyPegen_get_keys(p *Parser, seq ast.AsdlSeq) ast.AsdlExprSeq           { panic(notTranslated) }
func _PyPegen_get_values(p *Parser, seq ast.AsdlSeq) ast.AsdlExprSeq         { panic(notTranslated) }
func _PyPegen_key_pattern_pair(p *Parser, key ast.ExprTy, pattern ast.PatternTy) *KeyPatternPair {
	panic(notTranslated)
}
func _PyPegen_get_pattern_keys(p *Parser, seq ast.AsdlSeq) ast.AsdlExprSeq { panic(notTranslated) }
func _PyPegen_get_patterns(p *Parser, seq ast.AsdlSeq) ast.AsdlPatternSeq  { panic(notTranslated) }
func _PyPegen_name_default_pair(p *Parser, arg ast.ArgTy, value ast.ExprTy, tc *Token) *NameDefaultPair {
	panic(notTranslated)
}
func _PyPegen_slash_with_default(p *Parser, plain_names ast.AsdlArgSeq, names_with_defaults ast.AsdlSeq) *SlashWithDefault {
	panic(notTranslated)
}
func _PyPegen_star_etc(p *Parser, vararg ast.ArgTy, kwonlyargs ast.AsdlSeq, kwarg ast.ArgTy) *StarEtc {
	panic(notTranslated)
}
func _PyPegen_make_arguments(p *Parser, slash_without_default ast.AsdlArgSeq, slash_with_default *SlashWithDefault, plain_names ast.AsdlArgSeq, names_with_default ast.AsdlSeq, star_etc *StarEtc) ast.ArgumentsTy {
	panic(notTranslated)
}
func _PyPegen_empty_arguments(p *Parser) ast.ArgumentsTy { panic(notTranslated) }
func _PyPegen_template_str(p *Parser, a *Token, raw_expressions ast.AsdlExprSeq, b *Token) ast.ExprTy {
	panic(notTranslated)
}
func _PyPegen_joined_str(p *Parser, a *Token, raw_expressions ast.AsdlExprSeq, b *Token) ast.ExprTy {
	panic(notTranslated)
}
func _PyPegen_interpolation(p *Parser, expression ast.ExprTy, debug *Token, conversion *ResultTokenWithMetadata, format *ResultTokenWithMetadata, closing_brace *Token, lineno, col_offset, end_lineno, end_col_offset int) ast.ExprTy {
	panic(notTranslated)
}
func _PyPegen_formatted_value(p *Parser, expression ast.ExprTy, debug *Token, conversion *ResultTokenWithMetadata, format *ResultTokenWithMetadata, closing_brace *Token, lineno, col_offset, end_lineno, end_col_offset int) ast.ExprTy {
	panic(notTranslated)
}
func _PyPegen_augoperator(p *Parser, kind ast.OperatorTy) *AugOperator { panic(notTranslated) }
func _PyPegen_function_def_decorators(p *Parser, decorators ast.AsdlExprSeq, function_def ast.StmtTy) ast.StmtTy {
	panic(notTranslated)
}
func _PyPegen_class_def_decorators(p *Parser, decorators ast.AsdlExprSeq, class_def ast.StmtTy) ast.StmtTy {
	panic(notTranslated)
}
func _PyPegen_keyword_or_starred(p *Parser, element any, is_keyword int) *KeywordOrStarred {
	panic(notTranslated)
}
func _PyPegen_seq_extract_starred_exprs(p *Parser, kwargs ast.AsdlSeq) ast.AsdlExprSeq {
	panic(notTranslated)
}
func _PyPegen_seq_delete_starred_exprs(p *Parser, kwargs ast.AsdlSeq) ast.AsdlKeywordSeq {
	panic(notTranslated)
}
func _PyPegen_collect_call_seqs(p *Parser, a ast.AsdlExprSeq, b ast.AsdlSeq, lineno, col_offset, end_lineno, end_col_offset int) ast.ExprTy {
	panic(notTranslated)
}
func _PyPegen_constant_from_token(p *Parser, tok *Token) ast.ExprTy         { panic(notTranslated) }
func _PyPegen_decoded_constant_from_token(p *Parser, tok *Token) ast.ExprTy { panic(notTranslated) }
func _PyPegen_constant_from_string(p *Parser, tok *Token) ast.ExprTy        { panic(notTranslated) }
func _PyPegen_concatenate_tstrings(p *Parser, strings ast.AsdlExprSeq, lineno, col_offset, end_lineno, end_col_offset int) ast.ExprTy {
	panic(notTranslated)
}
func _PyPegen_concatenate_strings(p *Parser, strings ast.AsdlExprSeq, lineno, col_offset, end_lineno, end_col_offset int) ast.ExprTy {
	panic(notTranslated)
}
func _PyPegen_ensure_imaginary(p *Parser, exp ast.ExprTy) ast.ExprTy  { panic(notTranslated) }
func _PyPegen_ensure_real(p *Parser, exp ast.ExprTy) ast.ExprTy       { panic(notTranslated) }
func _PyPegen_join_sequences(p *Parser, a, b ast.AsdlSeq) ast.AsdlSeq { panic(notTranslated) }
func _PyPegen_check_barry_as_flufl(p *Parser, t *Token) int           { panic(notTranslated) }
func _PyPegen_check_legacy_stmt(p *Parser, name ast.ExprTy) int       { panic(notTranslated) }
func _PyPegen_check_fstring_conversion(p *Parser, conv_token *Token, conv ast.ExprTy) *ResultTokenWithMetadata {
	panic(notTranslated)
}
func _PyPegen_setup_full_format_spec(p *Parser, colon *Token, spec ast.AsdlExprSeq, lineno, col_offset, end_lineno, end_col_offset int) *ResultTokenWithMetadata {
	panic(notTranslated)
}
func _PyPegen_make_module(p *Parser, a ast.AsdlStmtSeq) ast.ModTy  { panic(notTranslated) }
func _PyPegen_arguments_parsing_error(p *Parser, e ast.ExprTy) any { panic(notTranslated) }
func _PyPegen_get_last_comprehension_item(comprehension ast.ComprehensionTy) ast.ExprTy {
	panic(notTranslated)
}
func _PyPegen_nonparen_genexp_in_call(p *Parser, args ast.ExprTy, comprehensions ast.AsdlComprehensionSeq) any {
	panic(notTranslated)
}
func _PyPegen_checked_future_import(p *Parser, module ast.Identifier, names ast.AsdlAliasSeq, level int, lineno, col_offset, end_lineno, end_col_offset int) ast.StmtTy {
	panic(notTranslated)
}
func _PyPegen_register_stmts(p *Parser, stmts ast.AsdlStmtSeq) ast.AsdlStmtSeq { panic(notTranslated) }
func _PyPegen_register_stmt(p *Parser, s ast.StmtTy) ast.StmtTy                { panic(notTranslated) }
func _PyPegen_interactive_exit(p *Parser) ast.AsdlStmtSeq                      { panic(notTranslated) }
func _PyPegen_add_type_comment_to_arg(p *Parser, a ast.ArgTy, tc *Token) ast.ArgTy {
	panic(notTranslated)
}
func _PyPegen_get_expr_name(e ast.ExprTy) string { panic(notTranslated) }
func _PyPegen_get_invalid_target(e ast.ExprTy, targets_type TARGETS_TYPE) ast.ExprTy {
	panic(notTranslated)
}
