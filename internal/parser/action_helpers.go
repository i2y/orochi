// Translated from CPython 3.14.6 Parser/action_helpers.c.

package parser

import (
	"strings"

	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/pyunicode"

	"github.com/i2y/orochi/internal/ast"
)

func exprLoc(e ast.ExprTy) ast.Loc {
	if e == nil {
		return ast.Loc{}
	}
	return *e.GetLoc()
}

func stmtLoc(s ast.StmtTy) ast.Loc {
	if s == nil {
		return ast.Loc{}
	}
	return *s.GetLoc()
}

func _PyPegen_singleton_seq(p *Parser, a any) ast.AsdlSeq { return ast.AsdlSeq{a} }

func _PyPegen_seq_insert_in_front(p *Parser, a any, seq ast.AsdlSeq) ast.AsdlSeq {
	if seq == nil {
		return ast.AsdlSeq{a}
	}
	r := make(ast.AsdlSeq, 0, len(seq)+1)
	r = append(r, a)
	return append(r, seq...)
}

func _PyPegen_seq_append_to_end(p *Parser, seq ast.AsdlSeq, a any) ast.AsdlSeq {
	if seq == nil {
		return ast.AsdlSeq{a}
	}
	return append(seq, a)
}

func _PyPegen_seq_flatten(p *Parser, seqs ast.AsdlSeq) ast.AsdlSeq {
	total := 0
	for _, x := range seqs {
		total += len(seqFromAny[any](x))
	}
	r := make(ast.AsdlSeq, 0, total)
	for _, x := range seqs {
		r = append(r, seqFromAny[any](x)...)
	}
	return r
}

func dottedName(e ast.ExprTy) (string, bool) {
	switch x := e.(type) {
	case *ast.Name:
		return string(x.Id), true
	case *ast.Attribute:
		if v, ok := dottedName(x.Value); ok {
			return v + "." + string(x.Attr), true
		}
	}
	return "", false
}

func _PyPegen_join_names_with_dot(p *Parser, firstName, secondName ast.ExprTy) ast.ExprTy {
	f, ok1 := dottedName(firstName)
	s, ok2 := dottedName(secondName)
	if !ok1 || !ok2 {
		return nil
	}
	l := exprLoc(firstName)
	r := exprLoc(secondName)
	return ast.PyAST_Name(ast.Identifier(f+"."+s), ast.Load, l.Lineno, l.ColOffset, r.EndLineno, r.EndColOffset)
}

func _PyPegen_seq_count_dots(seq ast.AsdlSeq) int {
	n := 0
	for _, x := range seq {
		s := ""
		if t, ok := x.(*Token); ok {
			s = t.Bytes
		} else {
			s, _ = x.(string)
		}
		if s == "..." {
			n += 3
		} else if s == "." {
			n++
		}
	}
	return n
}

func _PyPegen_alias_for_star(p *Parser, lineno, colOffset, endLineno, endColOffset int) ast.AliasTy {
	return ast.PyAST_alias("*", "", lineno, colOffset, endLineno, endColOffset)
}

func _PyPegen_map_names_to_ids(p *Parser, seq ast.AsdlExprSeq) ast.AsdlIdentifierSeq {
	r := make(ast.AsdlIdentifierSeq, len(seq))
	for i, e := range seq {
		n, ok := e.(*ast.Name)
		if !ok {
			return nil
		}
		r[i] = n.Id
	}
	return r
}

func _PyPegen_cmpop_expr_pair(p *Parser, cmpop ast.CmpopTy, expr ast.ExprTy) *CmpopExprPair {
	return &CmpopExprPair{cmpop, expr}
}
func _PyPegen_get_cmpops(p *Parser, seq ast.AsdlSeq) []ast.CmpopTy {
	r := make([]ast.CmpopTy, len(seq))
	for i, x := range seq {
		r[i] = cast[*CmpopExprPair](x).Cmpop
	}
	return r
}
func _PyPegen_get_exprs(p *Parser, seq ast.AsdlSeq) ast.AsdlExprSeq {
	r := make(ast.AsdlExprSeq, len(seq))
	for i, x := range seq {
		r[i] = cast[*CmpopExprPair](x).Expr
	}
	return r
}

func setContext(e ast.ExprTy, ctx ast.ExprContextTy) ast.ExprTy {
	switch x := e.(type) {
	case *ast.Name:
		x.Ctx = ctx
	case *ast.Attribute:
		x.Ctx = ctx
	case *ast.Subscript:
		x.Ctx = ctx
	case *ast.Starred:
		x.Ctx = ctx
	case *ast.List:
		x.Ctx = ctx
		for _, y := range x.Elts {
			setContext(y, ctx)
		}
	case *ast.Tuple:
		x.Ctx = ctx
		for _, y := range x.Elts {
			setContext(y, ctx)
		}
	}
	return e
}
func _PyPegen_set_expr_context(p *Parser, expr ast.ExprTy, ctx ast.ExprContextTy) ast.ExprTy {
	return setContext(expr, ctx)
}

func _PyPegen_key_value_pair(p *Parser, key, value ast.ExprTy) *KeyValuePair {
	return &KeyValuePair{key, value}
}
func _PyPegen_get_keys(p *Parser, seq ast.AsdlSeq) ast.AsdlExprSeq {
	r := make(ast.AsdlExprSeq, len(seq))
	for i, x := range seq {
		r[i] = cast[*KeyValuePair](x).Key
	}
	return r
}
func _PyPegen_get_values(p *Parser, seq ast.AsdlSeq) ast.AsdlExprSeq {
	r := make(ast.AsdlExprSeq, len(seq))
	for i, x := range seq {
		r[i] = cast[*KeyValuePair](x).Value
	}
	return r
}
func _PyPegen_key_pattern_pair(p *Parser, key ast.ExprTy, pattern ast.PatternTy) *KeyPatternPair {
	return &KeyPatternPair{key, pattern}
}
func _PyPegen_get_pattern_keys(p *Parser, seq ast.AsdlSeq) ast.AsdlExprSeq {
	r := make(ast.AsdlExprSeq, len(seq))
	for i, x := range seq {
		r[i] = cast[*KeyPatternPair](x).Key
	}
	return r
}
func _PyPegen_get_patterns(p *Parser, seq ast.AsdlSeq) ast.AsdlPatternSeq {
	r := make(ast.AsdlPatternSeq, len(seq))
	for i, x := range seq {
		r[i] = cast[*KeyPatternPair](x).Pattern
	}
	return r
}
func _PyPegen_name_default_pair(p *Parser, arg ast.ArgTy, value ast.ExprTy, tc *Token) *NameDefaultPair {
	if tc != nil {
		arg = _PyPegen_add_type_comment_to_arg(p, arg, tc)
	}
	if arg == nil {
		return nil
	}
	return &NameDefaultPair{arg, value}
}
func _PyPegen_slash_with_default(p *Parser, plainNames ast.AsdlArgSeq, namesWithDefaults ast.AsdlSeq) *SlashWithDefault {
	return &SlashWithDefault{plainNames, namesWithDefaults}
}
func _PyPegen_star_etc(p *Parser, vararg ast.ArgTy, kwonlyargs ast.AsdlSeq, kwarg ast.ArgTy) *StarEtc {
	return &StarEtc{vararg, kwonlyargs, kwarg}
}

func getNames(seq ast.AsdlSeq) ast.AsdlArgSeq {
	r := make(ast.AsdlArgSeq, len(seq))
	for i, x := range seq {
		r[i] = cast[*NameDefaultPair](x).Arg
	}
	return r
}
func getDefaults(seq ast.AsdlSeq) ast.AsdlExprSeq {
	r := make(ast.AsdlExprSeq, len(seq))
	for i, x := range seq {
		r[i] = cast[*NameDefaultPair](x).Value
	}
	return r
}
func joinArgs(a, b ast.AsdlArgSeq) ast.AsdlArgSeq {
	r := make(ast.AsdlArgSeq, 0, len(a)+len(b))
	r = append(r, a...)
	return append(r, b...)
}
func joinExprs(a, b ast.AsdlExprSeq) ast.AsdlExprSeq {
	r := make(ast.AsdlExprSeq, 0, len(a)+len(b))
	r = append(r, a...)
	return append(r, b...)
}

func _PyPegen_make_arguments(p *Parser, slashWithoutDefault ast.AsdlArgSeq, slashWithDefault *SlashWithDefault, plainNames ast.AsdlArgSeq, namesWithDefault ast.AsdlSeq, starEtc *StarEtc) ast.ArgumentsTy {
	var posonly ast.AsdlArgSeq
	if slashWithoutDefault != nil {
		posonly = slashWithoutDefault
	} else if slashWithDefault != nil {
		posonly = joinArgs(slashWithDefault.PlainNames, getNames(slashWithDefault.NamesWithDefaults))
	} else {
		posonly = make(ast.AsdlArgSeq, 0)
	}
	var posargs ast.AsdlArgSeq
	if namesWithDefault != nil {
		names := getNames(namesWithDefault)
		if plainNames != nil {
			posargs = joinArgs(plainNames, names)
		} else {
			posargs = names
		}
	} else if plainNames != nil {
		// CPython has an assert(0) here with a comment that the grammar never
		// produces this case. It does (def f(a): ...), and release CPython
		// consequently uses plain_names; do that too.
		posargs = plainNames
	} else {
		posargs = make(ast.AsdlArgSeq, 0)
	}
	var defaults ast.AsdlExprSeq
	if slashWithDefault != nil && namesWithDefault != nil {
		defaults = joinExprs(getDefaults(slashWithDefault.NamesWithDefaults), getDefaults(namesWithDefault))
	} else if slashWithDefault != nil {
		defaults = getDefaults(slashWithDefault.NamesWithDefaults)
	} else if namesWithDefault != nil {
		defaults = getDefaults(namesWithDefault)
	} else {
		defaults = make(ast.AsdlExprSeq, 0)
	}
	var vararg, kwarg ast.ArgTy
	var kwonly ast.AsdlArgSeq
	var kwdefaults ast.AsdlExprSeq
	if starEtc != nil {
		vararg = starEtc.Vararg
		kwarg = starEtc.Kwarg
		if starEtc.Kwonlyargs != nil {
			kwonly = getNames(starEtc.Kwonlyargs)
			kwdefaults = getDefaults(starEtc.Kwonlyargs)
		}
	}
	if kwonly == nil {
		kwonly = make(ast.AsdlArgSeq, 0)
	}
	if kwdefaults == nil {
		kwdefaults = make(ast.AsdlExprSeq, 0)
	}
	return ast.PyAST_arguments(posonly, posargs, vararg, kwonly, kwdefaults, kwarg, defaults)
}
func _PyPegen_empty_arguments(p *Parser) ast.ArgumentsTy {
	return ast.PyAST_arguments(make(ast.AsdlArgSeq, 0), make(ast.AsdlArgSeq, 0), nil, make(ast.AsdlArgSeq, 0), make(ast.AsdlExprSeq, 0), nil, make(ast.AsdlExprSeq, 0))
}

func decodeFStringPart(p *Parser, isRaw int, expr ast.ExprTy, b *Token) ast.ExprTy {
	c, ok := expr.(*ast.Constant)
	if !ok {
		return expr
	}
	s, ok := c.Value.(ast.Str)
	if !ok {
		return expr
	}
	if isRaw == 0 && !strings.Contains(string(s), "\\") {
		isRaw = 1
	}
	v, exc := _PyPegen_decode_string(p, isRaw, string(s), b)
	if exc != nil {
		p.Tok.Err = exc
		_Pypegen_raise_decode_error_known_location(p, expr)
		p.ErrorIndicator = 1
		return nil
	}
	if c.Kind != nil || v == ast.Str(s) {
		return expr
	}
	return ast.PyAST_Constant(v, nil, c.Lineno, c.ColOffset, c.EndLineno, c.EndColOffset)
}

func resizedFStringExprs(p *Parser, a *Token, raw ast.AsdlExprSeq, b *Token, kind byte) ast.AsdlExprSeq {
	isRaw := 0
	if a != nil {
		for _, c := range a.Bytes {
			if c == 'r' || c == 'R' {
				isRaw = 1
				break
			}
			if c == '\'' || c == '"' {
				break
			}
		}
	}
	res := make(ast.AsdlExprSeq, 0, len(raw)*2)
	for _, item := range raw {
		if item == nil {
			continue
		}
		// Debug expressions are represented by a JoinedStr/TemplateStr pair;
		// flatten them back into the outer sequence.
		switch x := item.(type) {
		case *ast.JoinedStr:
			// Debug interpolation is a two-element JoinedStr even in a
			// t-string (CPython's interpolation helper builds JoinedStr).
			if len(x.Values) == 2 {
				res = append(res, x.Values...)
				continue
			}
		case *ast.TemplateStr:
			if len(x.Values) == 2 {
				res = append(res, x.Values...)
				continue
			}
		}
		if c, ok := item.(*ast.Constant); ok {
			item = decodeFStringPart(p, isRaw, item, b)
			if item == nil {
				return nil
			}
			if cc, ok := item.(*ast.Constant); ok {
				if s, ok := cc.Value.(ast.Str); ok && len(s) == 0 {
					continue
				}
				_ = c
			}
		}
		res = append(res, item)
	}
	return res
}

func _PyPegen_joined_str(p *Parser, a *Token, raw ast.AsdlExprSeq, b *Token) ast.ExprTy {
	res := resizedFStringExprs(p, a, raw, b, 'f')
	if res == nil {
		return nil
	}
	return ast.PyAST_JoinedStr(res, a.Lineno, a.ColOffset, b.EndLineno, b.EndColOffset)
}
func _PyPegen_template_str(p *Parser, a *Token, raw ast.AsdlExprSeq, b *Token) ast.ExprTy {
	res := resizedFStringExprs(p, a, raw, b, 't')
	if res == nil {
		return nil
	}
	return ast.PyAST_TemplateStr(res, a.Lineno, a.ColOffset, b.EndLineno, b.EndColOffset)
}

func interpolationConversion(debug *Token, conversion *ResultTokenWithMetadata, format *ResultTokenWithMetadata) int {
	if conversion != nil {
		if n, ok := conversion.Result.(ast.ExprTy).(*ast.Name); ok && len(n.Id) > 0 {
			return int([]rune(string(n.Id))[0])
		}
	}
	if debug != nil && format == nil {
		return int('r')
	}
	return -1
}

func stripInterpolationExpression(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r' || s[end-1] == '=') {
		end--
	}
	return s[start:end]
}

func metadataString(m *string) string {
	if m == nil {
		return ""
	}
	return *m
}

func debugEndpoints(expression ast.ExprTy, conversion, format *ResultTokenWithMetadata, closing *Token, endLineno, endCol int) (int, int, *string) {
	if conversion != nil {
		if e, ok := conversion.Result.(ast.ExprTy); ok {
			l := exprLoc(e)
			return l.Lineno, l.ColOffset, conversion.Metadata
		}
	}
	if format != nil {
		if e, ok := format.Result.(ast.ExprTy); ok {
			l := exprLoc(e)
			return l.Lineno, l.ColOffset + 1, format.Metadata
		}
	}
	return endLineno, endCol, closing.Metadata
}

// stripInterpolationDebugExpr is _strip_interpolation_debug_expr. It
// discards whitespace and explicit line continuations after the debug "="
// but preserves whitespace before it. Unexpected metadata is preserved
// rather than dropping source text.
func stripInterpolationDebugExpr(s string) string {
	r := []rune(s)
	length := len(r)
	for length > 0 {
		hasNewline := false
		for length > 0 {
			c := r[length-1]
			if !pyunicode.IsWhitespace(c) {
				break
			}
			if c == '\r' || c == '\n' {
				hasNewline = true
			}
			length--
		}
		if !hasNewline || length == 0 || r[length-1] != '\\' {
			break
		}
		length--
	}
	if length == 0 || r[length-1] != '=' {
		return s
	}
	return string(r[:length-1])
}

func _PyPegen_interpolation(p *Parser, expression ast.ExprTy, debug *Token, conversion, format *ResultTokenWithMetadata, closingBrace *Token, lineno, colOffset, endLineno, endColOffset int) ast.ExprTy {
	conv := interpolationConversion(debug, conversion, format)
	endLine, endOff, meta := debugEndpoints(expression, conversion, format, closingBrace, endLineno, endColOffset)
	ms := metadataString(meta)
	exprstr := ast.Str(ms)
	if debug != nil {
		exprstr = ast.Str(stripInterpolationDebugExpr(ms))
	}
	node := ast.PyAST_Interpolation(expression, exprstr, conv, formatResult(format), lineno, colOffset, endLineno, endColOffset)
	if debug == nil {
		return node
	}
	debugText := ast.PyAST_Constant(ast.Str(ms), nil, lineno, colOffset+1, endLine, endOff-1)
	return ast.PyAST_JoinedStr([]ast.ExprTy{debugText, node}, lineno, colOffset, endLine, endOff)
}
func formatResult(f *ResultTokenWithMetadata) ast.ExprTy {
	if f == nil {
		return nil
	}
	x, _ := f.Result.(ast.ExprTy)
	return x
}

func _PyPegen_formatted_value(p *Parser, expression ast.ExprTy, debug *Token, conversion, format *ResultTokenWithMetadata, closingBrace *Token, lineno, colOffset, endLineno, endColOffset int) ast.ExprTy {
	conv := interpolationConversion(debug, conversion, format)
	node := ast.PyAST_FormattedValue(expression, conv, formatResult(format), lineno, colOffset, endLineno, endColOffset)
	if debug == nil {
		return node
	}
	endLine, endOff, meta := debugEndpoints(expression, conversion, format, closingBrace, endLineno, endColOffset)
	debugText := ast.PyAST_Constant(ast.Str(metadataString(meta)), nil, lineno, colOffset+1, endLine, endOff-1)
	return ast.PyAST_JoinedStr([]ast.ExprTy{debugText, node}, lineno, colOffset, endLine, endOff)
}

func _PyPegen_augoperator(p *Parser, kind ast.OperatorTy) *AugOperator { return &AugOperator{kind} }

func decorate(f ast.StmtTy, decorators ast.AsdlExprSeq) ast.StmtTy {
	switch x := f.(type) {
	case *ast.FunctionDef:
		x.DecoratorList = decorators
	case *ast.AsyncFunctionDef:
		x.DecoratorList = decorators
	case *ast.ClassDef:
		x.DecoratorList = decorators
	}
	return f
}
func _PyPegen_function_def_decorators(p *Parser, decorators ast.AsdlExprSeq, functionDef ast.StmtTy) ast.StmtTy {
	return decorate(functionDef, decorators)
}
func _PyPegen_class_def_decorators(p *Parser, decorators ast.AsdlExprSeq, classDef ast.StmtTy) ast.StmtTy {
	return decorate(classDef, decorators)
}

func _PyPegen_keyword_or_starred(p *Parser, element any, isKeyword int) *KeywordOrStarred {
	return &KeywordOrStarred{element, isKeyword}
}
func _PyPegen_seq_extract_starred_exprs(p *Parser, kwargs ast.AsdlSeq) ast.AsdlExprSeq {
	r := make(ast.AsdlExprSeq, 0, len(kwargs))
	for _, x := range kwargs {
		k := cast[*KeywordOrStarred](x)
		if k.IsKeyword == 0 {
			if e, ok := k.Element.(ast.ExprTy); ok {
				r = append(r, e)
			}
		}
	}
	return r
}
func _PyPegen_seq_delete_starred_exprs(p *Parser, kwargs ast.AsdlSeq) ast.AsdlKeywordSeq {
	r := make(ast.AsdlKeywordSeq, 0, len(kwargs))
	for _, x := range kwargs {
		k := cast[*KeywordOrStarred](x)
		if k.IsKeyword != 0 {
			if kw, ok := k.Element.(ast.KeywordTy); ok {
				r = append(r, kw)
			}
		}
	}
	return r
}
func _PyPegen_collect_call_seqs(p *Parser, a ast.AsdlExprSeq, b ast.AsdlSeq, lineno, colOffset, endLineno, endColOffset int) ast.ExprTy {
	args := a
	if args == nil {
		args = make(ast.AsdlExprSeq, 0)
	}
	args = append(args, _PyPegen_seq_extract_starred_exprs(p, b)...)
	keywords := _PyPegen_seq_delete_starred_exprs(p, b)
	if keywords == nil {
		keywords = make(ast.AsdlKeywordSeq, 0)
	}
	return ast.PyAST_Call(dummy_name, args, keywords, lineno, colOffset, endLineno, endColOffset)
}

func _PyPegen_constant_from_token(p *Parser, tok *Token) ast.ExprTy {
	return ast.PyAST_Constant(ast.Str(tok.Bytes), nil, tok.Lineno, tok.ColOffset, tok.EndLineno, tok.EndColOffset)
}
func _PyPegen_decoded_constant_from_token(p *Parser, tok *Token) ast.ExprTy {
	isRaw := 0
	if p.Tok.TokModeStackIndex > 0 {
		isRaw = TOK_GET_MODE(p.Tok).Raw
	}
	v, exc := _PyPegen_decode_string(p, isRaw, tok.Bytes, tok)
	if exc != nil {
		p.Tok.Err = exc
		_Pypegen_raise_decode_error(p)
		p.ErrorIndicator = 1
		return nil
	}
	return ast.PyAST_Constant(v, nil, tok.Lineno, tok.ColOffset, tok.EndLineno, tok.EndColOffset)
}
func _PyPegen_constant_from_string(p *Parser, tok *Token) ast.ExprTy {
	v, exc := _PyPegen_parse_string(p, tok)
	if exc != nil {
		p.Tok.Err = exc
		_Pypegen_raise_decode_error(p)
		p.ErrorIndicator = 1
		return nil
	}
	var kind *string
	if strings.HasPrefix(tok.Bytes, "u") {
		u := "u"
		kind = &u
	}
	return ast.PyAST_Constant(v, kind, tok.Lineno, tok.ColOffset, tok.EndLineno, tok.EndColOffset)
}

func constantString(c ast.ExprTy) (ast.Str, *string, bool) {
	x, ok := c.(*ast.Constant)
	if !ok {
		return "", nil, false
	}
	s, ok := x.Value.(ast.Str)
	return s, x.Kind, ok
}
func buildConcatenatedStr(stringsSeq ast.AsdlExprSeq) ast.AsdlExprSeq {
	flat := make(ast.AsdlExprSeq, 0)
	for _, e := range stringsSeq {
		switch x := e.(type) {
		case *ast.JoinedStr:
			flat = append(flat, x.Values...)
		case *ast.TemplateStr:
			flat = append(flat, x.Values...)
		default:
			flat = append(flat, e)
		}
	}
	out := make(ast.AsdlExprSeq, 0, len(flat))
	for i := 0; i < len(flat); i++ {
		e := flat[i]
		if c, ok := e.(*ast.Constant); ok {
			if s, is := c.Value.(ast.Str); is && len(s) == 0 {
				continue
			}
			if i+1 < len(flat) {
				if _, nextConst := flat[i+1].(*ast.Constant); nextConst {
					first := c
					last := c
					acc := stringOrEmpty(c.Value)
					j := i
					for j < len(flat) {
						cc, ok := flat[j].(*ast.Constant)
						if !ok {
							break
						}
						if j > i {
							acc += stringOrEmpty(cc.Value)
						}
						last = cc
						j++
					}
					i = j - 1
					e = ast.PyAST_Constant(ast.Str(acc), first.Kind, first.Lineno, first.ColOffset, last.EndLineno, last.EndColOffset)
				}
			}
			if c2, ok := e.(*ast.Constant); ok {
				if s, is := c2.Value.(ast.Str); is && len(s) == 0 {
					continue
				}
			}
		}
		out = append(out, e)
	}
	return out
}
func stringOrEmpty(v ast.ConstantValue) string {
	if s, ok := v.(ast.Str); ok {
		return string(s)
	}
	return ""
}

func _PyPegen_concatenate_tstrings(p *Parser, seq ast.AsdlExprSeq, lineno, colOffset, endLineno, endColOffset int) ast.ExprTy {
	return ast.PyAST_TemplateStr(buildConcatenatedStr(seq), lineno, colOffset, endLineno, endColOffset)
}

func _PyPegen_concatenate_strings(p *Parser, seq ast.AsdlExprSeq, lineno, colOffset, endLineno, endColOffset int) ast.ExprTy {
	fstr, unicodeFound, bytesFound := false, false, false
	for _, e := range seq {
		switch x := e.(type) {
		case *ast.Constant:
			if _, ok := x.Value.(ast.Bytes); ok {
				bytesFound = true
			} else {
				unicodeFound = true
			}
		case *ast.JoinedStr:
			fstr = true
		case *ast.TemplateStr:
			return nil
		default:
			fstr = true
		}
	}
	if bytesFound && (fstr || unicodeFound) {
		RAISE_SYNTAX_ERROR(p, "cannot mix bytes and nonbytes literals")
		return nil
	}
	if bytesFound {
		res := ""
		var kind *string
		if len(seq) > 0 {
			if c, ok := seq[0].(*ast.Constant); ok {
				kind = c.Kind
			}
		}
		for _, e := range seq {
			if c, ok := e.(*ast.Constant); ok {
				if b, ok := c.Value.(ast.Bytes); ok {
					res += string(b)
				}
			}
		}
		return ast.PyAST_Constant(ast.Bytes(res), kind, lineno, colOffset, endLineno, endColOffset)
	}
	if fstr {
		return ast.PyAST_JoinedStr(buildConcatenatedStr(seq), lineno, colOffset, endLineno, endColOffset)
	}
	if len(seq) == 1 {
		return seq[0]
	}
	acc := ""
	var kind *string
	if c, ok := seq[0].(*ast.Constant); ok {
		kind = c.Kind
	}
	last := seq[len(seq)-1]
	for _, e := range seq {
		if c, ok := e.(*ast.Constant); ok {
			if s, ok := c.Value.(ast.Str); ok {
				acc += string(s)
			}
		}
	}
	return ast.PyAST_Constant(ast.Str(acc), kind, lineno, colOffset, exprLoc(last).EndLineno, exprLoc(last).EndColOffset)
}

func _PyPegen_ensure_imaginary(p *Parser, exp ast.ExprTy) ast.ExprTy {
	c, ok := exp.(*ast.Constant)
	if !ok {
		RAISE_SYNTAX_ERROR_KNOWN_LOCATION(p, exp, "imaginary number required in complex literal")
		return nil
	}
	if _, ok := c.Value.(complex128); !ok {
		RAISE_SYNTAX_ERROR_KNOWN_LOCATION(p, exp, "imaginary number required in complex literal")
		return nil
	}
	return exp
}
func _PyPegen_ensure_real(p *Parser, exp ast.ExprTy) ast.ExprTy {
	c, ok := exp.(*ast.Constant)
	if !ok {
		RAISE_SYNTAX_ERROR_KNOWN_LOCATION(p, exp, "real number required in complex literal")
		return nil
	}
	switch c.Value.(type) {
	case complex128:
		RAISE_SYNTAX_ERROR_KNOWN_LOCATION(p, exp, "real number required in complex literal")
		return nil
	}
	return exp
}

func _PyPegen_join_sequences(p *Parser, a, b ast.AsdlSeq) ast.AsdlSeq {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	r := make(ast.AsdlSeq, 0, len(a)+len(b))
	r = append(r, a...)
	return append(r, b...)
}

func _PyPegen_check_barry_as_flufl(p *Parser, t *Token) int {
	if p.Flags&PyPARSE_BARRY_AS_BDFL != 0 && t.Bytes != "<>" {
		RAISE_SYNTAX_ERROR(p, "with Barry as BDFL, use '<>' instead of '!='")
		return -1
	}
	if p.Flags&PyPARSE_BARRY_AS_BDFL == 0 && t.Bytes != "!=" {
		return 1
	}
	return 0
}
func _PyPegen_check_legacy_stmt(p *Parser, name ast.ExprTy) int {
	n, ok := name.(*ast.Name)
	if !ok {
		return 0
	}
	if n.Id == "print" || n.Id == "exec" {
		return 1
	}
	return 0
}

func resultTokenWithMetadata(result any, metadata *string) *ResultTokenWithMetadata {
	return &ResultTokenWithMetadata{result, metadata}
}

func _PyPegen_check_fstring_conversion(p *Parser, convToken *Token, conv ast.ExprTy) *ResultTokenWithMetadata {
	if convToken.Lineno != conv.GetLoc().Lineno || convToken.EndColOffset != conv.GetLoc().ColOffset {
		RAISE_SYNTAX_ERROR_KNOWN_RANGE(p, convToken, conv, "%c-string: conversion type must come right after the exclamation mark", int(TOK_GET_STRING_PREFIX(p.Tok)))
		return nil
	}
	n, ok := conv.(*ast.Name)
	if !ok {
		return nil
	}
	r := []rune(string(n.Id))
	if len(r) != 1 || (r[0] != 's' && r[0] != 'r' && r[0] != 'a') {
		RAISE_SYNTAX_ERROR_KNOWN_LOCATION(p, conv, "%c-string: invalid conversion character %R: expected 's', 'r', or 'a'", int(TOK_GET_STRING_PREFIX(p.Tok)), string(n.Id))
		return nil
	}
	return resultTokenWithMetadata(conv, convToken.Metadata)
}

func _PyPegen_setup_full_format_spec(p *Parser, colon *Token, spec ast.AsdlExprSeq, lineno, colOffset, endLineno, endColOffset int) *ResultTokenWithMetadata {
	if spec == nil {
		return nil
	}
	filtered := make(ast.AsdlExprSeq, 0, len(spec))
	for _, e := range spec {
		if c, ok := e.(*ast.Constant); ok {
			if s, is := c.Value.(ast.Str); is && len(s) == 0 {
				continue
			}
		}
		filtered = append(filtered, e)
	}
	var res ast.ExprTy
	if len(filtered) == 0 || (len(filtered) == 1 && filtered[0].NodeKind() == ast.Constant_kind) {
		res = ast.PyAST_JoinedStr(filtered, lineno, colOffset, endLineno, endColOffset)
	} else {
		res = _PyPegen_concatenate_strings(p, filtered, lineno, colOffset, endLineno, endColOffset)
	}
	if res == nil {
		return nil
	}
	return resultTokenWithMetadata(res, colon.Metadata)
}

func _PyPegen_make_module(p *Parser, a ast.AsdlStmtSeq) ast.ModTy {
	typeIgnores := make([]ast.TypeIgnoreTy, 0, len(p.TypeIgnoreComments))
	for _, c := range p.TypeIgnoreComments {
		tag := _PyPegen_new_type_comment(p, c.Comment)
		if tag == nil {
			return nil
		}
		typeIgnores = append(typeIgnores, ast.PyAST_TypeIgnore(c.Lineno, *tag))
	}
	return ast.PyAST_Module(a, typeIgnores)
}
func _PyPegen_new_type_comment(p *Parser, s string) *string { return &s }

func _PyPegen_arguments_parsing_error(p *Parser, e ast.ExprTy) any {
	kwargUnpacking := false
	if c, ok := e.(*ast.Call); ok {
		for _, kw := range c.Keywords {
			if kw.Arg == "" {
				kwargUnpacking = true
			}
		}
	}
	if kwargUnpacking {
		return RAISE_SYNTAX_ERROR(p, "positional argument follows keyword argument unpacking")
	}
	return RAISE_SYNTAX_ERROR(p, "positional argument follows keyword argument")
}

func _PyPegen_get_last_comprehension_item(comprehension ast.ComprehensionTy) ast.ExprTy {
	if len(comprehension.Ifs) == 0 {
		return comprehension.Iter
	}
	return comprehension.Ifs[len(comprehension.Ifs)-1]
}
func _PyPegen_nonparen_genexp_in_call(p *Parser, args ast.ExprTy, comprehensions ast.AsdlComprehensionSeq) any {
	c, ok := args.(*ast.Call)
	if !ok {
		return nil
	}
	if len(c.Args) <= 1 {
		return nil
	}
	last := comprehensions[len(comprehensions)-1]
	return RAISE_SYNTAX_ERROR_KNOWN_RANGE(p, c.Args[len(c.Args)-1], _PyPegen_get_last_comprehension_item(last), "Generator expression must be parenthesized")
}

func _PyPegen_raise_error_for_missing_comma(p *Parser, a, b ast.ExprTy) any {
	// Don't raise for legacy statements like "print x" or "exec x".
	if _PyPegen_check_legacy_stmt(p, a) != 0 {
		return nil
	}
	// Only raise inside parentheses/brackets (level > 0).
	if p.Mark == 0 || p.Tokens[p.Mark-1].Level == 0 {
		return nil
	}
	// For multi-line expressions (like string concatenations), point to the
	// last line instead of the first for a more helpful error message. Use
	// a's col_offset as the starting column since all strings in the
	// concatenation typically share the same indentation.
	la, lb := exprLoc(a), exprLoc(b)
	if la.EndLineno > la.Lineno {
		return RAISE_ERROR_KNOWN_LOCATION(p, PyExc_SyntaxError, la.EndLineno, la.ColOffset,
			la.EndLineno, la.EndColOffset, "invalid syntax. Perhaps you forgot a comma?")
	}
	return RAISE_ERROR_KNOWN_LOCATION(p, PyExc_SyntaxError, la.Lineno, la.ColOffset,
		lb.EndLineno, lb.EndColOffset, "invalid syntax. Perhaps you forgot a comma?")
}

func emitImportSyntaxWarning(p *Parser, msg string, lineno, colOffset, endLineno, endColOffset int) int {
	warn := p.Tok.Warn
	if warn == nil {
		return 0
	}
	if werr := warn(PyExc_SyntaxWarning, msg, p.Tok.Filename, lineno, p.Tok.Module); werr != nil {
		if werr.Type == PyExc_SyntaxWarning {
			PyErr_Clear(p)
			RAISE_ERROR_KNOWN_LOCATION(p, PyExc_SyntaxError, lineno, colOffset, endLineno, endColOffset, "%s", msg)
		} else {
			p.Tok.Err = werr
			p.ErrorIndicator = 1
		}
		return -1
	}
	return 0
}

func warnRelativeImportOfLazy(p *Parser, dots ast.AsdlSeq, module ast.ExprTy) int {
	// Warn about `from . lazy import x`: the whitespace between the dots and
	// the module name is insignificant, so this is parsed exactly like
	// `from .lazy import x` (an import of the relative module "lazy"), but it
	// is most likely a transposition of `lazy from . import x` (PEP 810).
	if p.CallInvalidRules != 0 || len(dots) == 0 {
		return 0
	}
	lastDot, ok := dots[len(dots)-1].(*Token)
	if !ok {
		return 0
	}
	// Only fire if there is whitespace between the last dot and the name,
	// i.e. not for the common `from .lazy import x` spelling.
	ml := exprLoc(module)
	if lastDot.EndLineno == ml.Lineno && lastDot.EndColOffset == ml.ColOffset {
		return 0
	}
	count := _PyPegen_seq_count_dots(dots)
	buf := strings.Repeat(".", count)
	msg := "'from " + buf + " lazy import' is the same as 'from " + buf + "lazy import'; did you mean 'lazy from " + buf + " import'?"
	return emitImportSyntaxWarning(p, msg, ml.Lineno, ml.ColOffset, ml.EndLineno, ml.EndColOffset)
}

func _PyPegen_checked_from_import(p *Parser, dots ast.AsdlSeq, moduleName ast.ExprTy, names ast.AsdlAliasSeq, lazyToken ast.ExprTy, lineno, colOffset, endLineno, endColOffset int) ast.StmtTy {
	name, _ := moduleName.(*ast.Name)
	module := ast.Identifier("")
	if name != nil {
		module = name.Id
	}
	level := _PyPegen_seq_count_dots(dots)
	if level == 0 && module == "__future__" {
		if lazyToken != nil {
			RAISE_SYNTAX_ERROR_KNOWN_LOCATION(p, lazyToken, "lazy from __future__ import is not allowed")
			return nil
		}
		valid := map[string]bool{"nested_scopes": true, "generators": true, "division": true, "absolute_import": true, "with_statement": true, "print_function": true, "unicode_literals": true, "barry_as_FLUFL": true, "generator_stop": true, "annotations": true}
		for _, a := range names {
			if a.Name == "barry_as_FLUFL" {
				p.Flags |= PyPARSE_BARRY_AS_BDFL
				p.Tok.BarryAsBdfl = 1
			}
			if !valid[string(a.Name)] {
				msg := "future feature " + string(a.Name) + " is not defined"
				if a.Name == "braces" {
					msg = "not a chance"
				}
				// orochi: CPython reports this while validating the future
				// statement after parsing, even with PyCF_ONLY_AST. It is
				// raised here because ParseString/ParseFile are the compiler's
				// parser entry points and have no later validation pass.
				// future.c sets the location with PyErr_RangedSyntaxLocationObject.
				p.Tok.Err = &pyerr.Exception{Type: PyExc_SyntaxError, Msg: msg, Located: true, AttrsOnly: true, Filename: p.Tok.Filename, Lineno: a.Lineno, Offset: a.ColOffset + 1, Text: nil, EndLineno: a.EndLineno, EndOffset: a.EndColOffset + 1, EndLinenoSet: true, EndOffsetSet: true}
				p.ErrorIndicator = 1
				return nil
			}
		}
	} else if level > 0 && lazyToken == nil && module == "lazy" {
		if warnRelativeImportOfLazy(p, dots, moduleName) < 0 {
			return nil
		}
	}
	isLazy := 0
	if lazyToken != nil {
		isLazy = 1
	}
	return ast.PyAST_ImportFrom(module, names, level, isLazy, lineno, colOffset, endLineno, endColOffset)
}

func _PyPegen_register_stmts(p *Parser, stmts ast.AsdlStmtSeq) ast.AsdlStmtSeq {
	if p.CallInvalidRules == 0 || len(stmts) == 0 {
		return stmts
	}
	last := stmts[len(stmts)-1]
	l := stmtLoc(last)
	if p.LastStmtLocation.Lineno > l.Lineno {
		return stmts
	}
	p.LastStmtLocation = location{l.Lineno, l.ColOffset, l.EndLineno, l.EndColOffset}
	return stmts
}

// orochi: _PyPegen_register_stmt is declared in CPython's pegen.h but has no
// definition and is not used by python.gram or parser.c. Keep the declared
// helper as the single-statement form of register_stmts.
func _PyPegen_register_stmt(p *Parser, s ast.StmtTy) ast.StmtTy {
	if s != nil {
		_PyPegen_register_stmts(p, []ast.StmtTy{s})
	}
	return s
}

func _PyPegen_add_type_comment_to_arg(p *Parser, a ast.ArgTy, tc *Token) ast.ArgTy {
	if tc == nil {
		return a
	}
	return ast.PyAST_arg(a.Arg, a.Annotation, &tc.Bytes, a.Lineno, a.ColOffset, a.EndLineno, a.EndColOffset)
}

func _PyPegen_get_expr_name(e ast.ExprTy) string {
	switch x := e.(type) {
	case *ast.Attribute:
		return "attribute"
	case *ast.Subscript:
		return "subscript"
	case *ast.Starred:
		return "starred"
	case *ast.Name:
		return "name"
	case *ast.List:
		return "list"
	case *ast.Tuple:
		return "tuple"
	case *ast.Lambda:
		return "lambda"
	case *ast.Call:
		return "function call"
	case *ast.BoolOp, *ast.BinOp, *ast.UnaryOp:
		return "expression"
	case *ast.GeneratorExp:
		return "generator expression"
	case *ast.Yield, *ast.YieldFrom:
		return "yield expression"
	case *ast.Await:
		return "await expression"
	case *ast.ListComp:
		return "list comprehension"
	case *ast.SetComp:
		return "set comprehension"
	case *ast.DictComp:
		return "dict comprehension"
	case *ast.Dict:
		return "dict literal"
	case *ast.Set:
		return "set display"
	case *ast.JoinedStr, *ast.FormattedValue:
		return "f-string expression"
	case *ast.TemplateStr, *ast.Interpolation:
		return "t-string expression"
	case *ast.Constant:
		switch v := x.Value.(type) {
		case ast.NoneType:
			return "None"
		case ast.EllipsisType:
			return "ellipsis"
		case bool:
			if v {
				return "True"
			}
			return "False"
		}
		return "literal"
	case *ast.Compare:
		return "comparison"
	case *ast.IfExp:
		return "conditional expression"
	case *ast.NamedExpr:
		return "named expression"
	}
	return "expression"
}

func _PyPegen_get_invalid_target(e ast.ExprTy, targetsType TARGETS_TYPE) ast.ExprTy {
	if e == nil {
		return nil
	}
	switch x := e.(type) {
	case *ast.List:
		for _, y := range x.Elts {
			if z := _PyPegen_get_invalid_target(y, targetsType); z != nil {
				return z
			}
		}
		return nil
	case *ast.Tuple:
		for _, y := range x.Elts {
			if z := _PyPegen_get_invalid_target(y, targetsType); z != nil {
				return z
			}
		}
		return nil
	case *ast.Starred:
		if targetsType == DEL_TARGETS {
			return e
		}
		return _PyPegen_get_invalid_target(x.Value, targetsType)
	case *ast.Compare:
		if targetsType == FOR_TARGETS {
			if len(x.Ops) > 0 && x.Ops[0] == ast.In {
				return _PyPegen_get_invalid_target(x.Left, targetsType)
			}
			return nil
		}
		return e
	case *ast.Name, *ast.Subscript, *ast.Attribute:
		return nil
	default:
		return e
	}
}
