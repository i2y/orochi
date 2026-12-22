// Translated from CPython 3.15.3 Parser/pegen.c.

package parser

import (
	"bytes"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/pyunicode"
	"github.com/i2y/orochi/internal/tokenizer"
)

func _PyPegen_interactive_exit(p *Parser) ast.AsdlStmtSeq {
	if p.Errcode != nil {
		*p.Errcode = tokenizer.E_EOF
	}
	return nil
}

func _PyPegen_insert_memo(p *Parser, mark int, type_ int, node any) int {
	m := &Memo{Type: type_, Node: node, Mark: p.Mark, Next: p.Tokens[mark].Memo}
	p.Tokens[mark].Memo = m
	return 0
}

func _PyPegen_update_memo(p *Parser, mark int, type_ int, node any) int {
	for m := p.Tokens[mark].Memo; m != nil; m = m.Next {
		if m.Type == type_ {
			m.Node = node
			m.Mark = p.Mark
			return 0
		}
	}
	return _PyPegen_insert_memo(p, mark, type_, node)
}

func _get_keyword_or_name_type(p *Parser, newToken *tokenizer.Token) int {
	nameLen := newToken.EndColOffset - newToken.ColOffset
	if nameLen <= 0 || nameLen >= p.NKeywordLists || nameLen >= len(p.Keywords) || len(p.Keywords[nameLen]) == 0 {
		return tokenizer.NAME
	}
	text := ""
	if newToken.Start >= 0 && newToken.End >= newToken.Start && newToken.End <= len(p.Tok.Buf) {
		text = string(p.Tok.Buf[newToken.Start:newToken.End])
	}
	for _, k := range p.Keywords[nameLen] {
		if k.Str == text {
			return k.Type
		}
	}
	return tokenizer.NAME
}

func initialize_token(p *Parser, parserToken *Token, newToken *tokenizer.Token, tokenType int) int {
	if tokenType == tokenizer.NAME {
		parserToken.Type = _get_keyword_or_name_type(p, newToken)
	} else {
		parserToken.Type = tokenType
	}
	if newToken.Start != -1 && newToken.End != -1 && newToken.End >= newToken.Start && newToken.Start >= 0 && newToken.End <= len(p.Tok.Buf) {
		parserToken.Bytes = string(p.Tok.Buf[newToken.Start:newToken.End])
	} else {
		parserToken.Bytes = ""
	}
	parserToken.Metadata = newToken.Metadata
	newToken.Metadata = nil
	parserToken.Level = newToken.Level
	parserToken.Lineno = newToken.Lineno
	if p.Tok.Lineno == p.StartingLineno {
		parserToken.ColOffset = p.StartingColOffset + newToken.ColOffset
	} else {
		parserToken.ColOffset = newToken.ColOffset
	}
	parserToken.EndLineno = newToken.EndLineno
	if p.Tok.Lineno == p.StartingLineno {
		parserToken.EndColOffset = p.StartingColOffset + newToken.EndColOffset
	} else {
		parserToken.EndColOffset = newToken.EndColOffset
	}
	p.Fill++
	if tokenType == tokenizer.ERRORTOKEN && p.Tok.Done == tokenizer.E_DECODE {
		return _Pypegen_raise_decode_error(p)
	}
	if tokenType == tokenizer.ERRORTOKEN {
		return _Pypegen_tokenizer_error(p)
	}
	return 0
}

func _PyPegen_fill_token(p *Parser) int {
	if p.Fill&255 == 255 && p.Check != nil {
		if exc := p.Check(); exc != nil {
			p.Tok.Err = exc
			return -1
		}
	}
	var newToken tokenizer.Token
	type_ := p.Tok.Get(&newToken)
	for type_ == tokenizer.TYPE_IGNORE {
		length := newToken.EndColOffset - newToken.ColOffset
		tag := ""
		if newToken.Start >= 0 && newToken.Start+length <= len(p.Tok.Buf) {
			tag = string(p.Tok.Buf[newToken.Start : newToken.Start+length])
		}
		p.TypeIgnoreComments = append(p.TypeIgnoreComments, type_ignore_comment{Lineno: p.Tok.Lineno, Comment: tag})
		type_ = p.Tok.Get(&newToken)
	}
	if p.StartRule == Py_single_input && type_ == tokenizer.ENDMARKER && p.ParsingStarted != 0 {
		type_ = tokenizer.NEWLINE
		p.ParsingStarted = 0
		if p.Tok.Indent != 0 && p.Flags&PyPARSE_DONT_IMPLY_DEDENT == 0 {
			p.Tok.Pendin = -p.Tok.Indent
			p.Tok.Indent = 0
		}
	} else {
		p.ParsingStarted = 1
	}
	for p.Fill >= len(p.Tokens) {
		p.Tokens = append(p.Tokens, &Token{})
	}
	t := p.Tokens[p.Fill]
	return initialize_token(p, t, &newToken, type_)
}

func _PyPegen_is_memoized(p *Parser, type_ int, pres *any) int {
	if p.Mark == p.Fill {
		if _PyPegen_fill_token(p) < 0 {
			p.ErrorIndicator = 1
			return -1
		}
	}
	t := p.Tokens[p.Mark]
	for m := t.Memo; m != nil; m = m.Next {
		if m.Type == type_ {
			p.Mark = m.Mark
			*pres = m.Node
			return 1
		}
	}
	return 0
}

func isNilResult(x any) bool {
	if x == nil {
		return true
	}
	v := reflect.ValueOf(x)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	}
	return false
}

func lookaheadResult(positive int, res any) int {
	if (!isNilResult(res)) == (positive != 0) {
		return 1
	}
	return 0
}
func _PyPegen_lookahead(positive int, func_ func(*Parser) any, p *Parser) int {
	mark := p.Mark
	res := func_(p)
	p.Mark = mark
	return lookaheadResult(positive, res)
}
func _PyPegen_lookahead_for_expr(positive int, func_ func(*Parser) ast.ExprTy, p *Parser) int {
	mark := p.Mark
	res := func_(p)
	p.Mark = mark
	return lookaheadResult(positive, res)
}
func _PyPegen_lookahead_for_stmt(positive int, func_ func(*Parser) ast.StmtTy, p *Parser) int {
	mark := p.Mark
	res := func_(p)
	p.Mark = mark
	return lookaheadResult(positive, res)
}
func _PyPegen_lookahead_with_int(positive int, func_ func(*Parser, int) *Token, p *Parser, arg int) int {
	mark := p.Mark
	res := func_(p, arg)
	p.Mark = mark
	return lookaheadResult(positive, res)
}
func _PyPegen_lookahead_with_string(positive int, func_ func(*Parser, string) ast.ExprTy, p *Parser, arg string) int {
	mark := p.Mark
	res := func_(p, arg)
	p.Mark = mark
	return lookaheadResult(positive, res)
}

func _PyPegen_expect_token(p *Parser, type_ int) *Token {
	if p.Mark == p.Fill {
		if _PyPegen_fill_token(p) < 0 {
			p.ErrorIndicator = 1
			return nil
		}
	}
	t := p.Tokens[p.Mark]
	if t.Type != type_ {
		return nil
	}
	p.Mark++
	return t
}

func _PyPegen_expect_forced_result(p *Parser, result any, expected string) any {
	if p.ErrorIndicator == 1 {
		return nil
	}
	if result == nil {
		RAISE_SYNTAX_ERROR(p, "expected (%s)", expected)
		return nil
	}
	return result
}

func _PyPegen_expect_forced_token(p *Parser, type_ int, expected string) *Token {
	if p.ErrorIndicator == 1 {
		return nil
	}
	if p.Mark == p.Fill {
		if _PyPegen_fill_token(p) < 0 {
			p.ErrorIndicator = 1
			return nil
		}
	}
	t := p.Tokens[p.Mark]
	if t.Type != type_ {
		RAISE_SYNTAX_ERROR_KNOWN_LOCATION(p, t, "expected '%s'", expected)
		return nil
	}
	p.Mark++
	return t
}

func _PyPegen_expect_soft_keyword(p *Parser, keyword string) ast.ExprTy {
	if p.Mark == p.Fill {
		if _PyPegen_fill_token(p) < 0 {
			p.ErrorIndicator = 1
			return nil
		}
	}
	t := p.Tokens[p.Mark]
	if t.Type != tokenizer.NAME || t.Bytes != keyword {
		return nil
	}
	return _PyPegen_name_token(p)
}

func _PyPegen_get_last_nonnwhitespace_token(p *Parser) *Token {
	var token *Token
	for m := p.Mark - 1; m >= 0; m-- {
		token = p.Tokens[m]
		if token.Type != tokenizer.ENDMARKER && (token.Type < tokenizer.NEWLINE || token.Type > tokenizer.DEDENT) {
			break
		}
	}
	return token
}

func _PyPegen_new_identifier(p *Parser, n string) ast.Identifier {
	id := n
	if !isASCIIString(id) && p.Normalize != nil {
		id2, exc := p.Normalize(id)
		if exc != nil {
			p.Tok.Err = exc
			p.ErrorIndicator = 1
			return ""
		}
		id = id2
	} else if !isASCIIString(id) {
		norm, err := pyunicode.NormalizeString("NFKC", id)
		if err != nil {
			p.Tok.Err = pyerr.New(PyExc_ValueError, err.Error())
			p.ErrorIndicator = 1
			return ""
		}
		id = norm
	}
	for _, forbidden := range []string{"None", "True", "False"} {
		if id == forbidden {
			p.Tok.Err = pyerr.New(PyExc_ValueError, "identifier field can't represent '"+forbidden+"' constant")
			p.ErrorIndicator = 1
			return ""
		}
	}
	return ast.Identifier(id)
}
func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func _PyPegen_name_from_token(p *Parser, t *Token) ast.ExprTy {
	if t == nil {
		return nil
	}
	id := _PyPegen_new_identifier(p, t.Bytes)
	if p.ErrorIndicator != 0 {
		return nil
	}
	return ast.PyAST_Name(id, ast.Load, t.Lineno, t.ColOffset, t.EndLineno, t.EndColOffset)
}
func _PyPegen_name_token(p *Parser) ast.ExprTy {
	return _PyPegen_name_from_token(p, _PyPegen_expect_token(p, tokenizer.NAME))
}
func _PyPegen_string_token(p *Parser) any { return ptrAny(_PyPegen_expect_token(p, tokenizer.STRING)) }
func _PyPegen_soft_keyword_token(p *Parser) ast.ExprTy {
	t := _PyPegen_expect_token(p, tokenizer.NAME)
	if t == nil {
		return nil
	}
	for _, keyword := range p.SoftKeywords {
		if keyword == t.Bytes {
			return _PyPegen_name_from_token(p, t)
		}
	}
	return nil
}

func stripUnderscores(s string) string {
	if !strings.Contains(s, "_") {
		return s
	}
	return strings.ReplaceAll(s, "_", "")
}

func countPythonIntDigits(s string) int {
	start := 0
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") || strings.HasPrefix(s, "0o") || strings.HasPrefix(s, "0O") || strings.HasPrefix(s, "0b") || strings.HasPrefix(s, "0B") {
		start = 2
	}
	n := 0
	for i := start; i < len(s); i++ {
		if s[i] != '_' {
			n++
		}
	}
	return n
}

// maxIntLiteral is the number of the decimal digits of an int literal from
// which on Parser.ParseInt converts it.
const maxIntLiteral = 1 << 13

func parsePythonInt(p *Parser, s string) (*big.Int, *pyerr.Exception) {
	limit := p.IntMaxStrDigits
	orig := s
	s = stripUnderscores(s)
	base := 10
	digits := s
	if len(s) >= 2 && s[0] == '0' {
		switch s[1] {
		case 'x', 'X':
			base = 16
			digits = s[2:]
		case 'o', 'O':
			base = 8
			digits = s[2:]
		case 'b', 'B':
			base = 2
			digits = s[2:]
		}
	}
	if base == 10 {
		if strings.Trim(digits, "0") == "" {
			// PyOS_strtoul skips the zeros, whatever their number.
			return new(big.Int), nil
		}
		ndigits := countPythonIntDigits(orig)
		if limit > 0 && ndigits > limit && ndigits > 640 {
			return nil, pyerr.Newf(PyExc_ValueError, "Exceeds the limit (%d digits) for integer string conversion: value has %d digits; use sys.set_int_max_str_digits() to increase the limit", limit, ndigits)
		}
	}
	if base == 10 && len(digits) > maxIntLiteral && p.ParseInt != nil {
		return p.ParseInt(digits)
	}
	z, ok := new(big.Int).SetString(digits, base)
	if !ok {
		return nil, pyerr.New(PyExc_ValueError, "invalid integer literal")
	}
	return z, nil
}

func parsenumber(p *Parser, s string) (ast.ConstantValue, *pyerr.Exception) {
	s = stripUnderscores(s)
	imflag := len(s) != 0 && (s[len(s)-1] == 'j' || s[len(s)-1] == 'J')
	if imflag {
		s = s[:len(s)-1]
	}
	// A NUMBER token is an integer when it contains neither a point nor an exponent.
	isInt := !strings.ContainsAny(s, ".eE")
	if !isInt && len(s) > 0 && (s[0] == '0') && len(s) > 1 && (s[1] == 'x' || s[1] == 'X' || s[1] == 'o' || s[1] == 'O' || s[1] == 'b' || s[1] == 'B') {
		isInt = true
	}
	if isInt && !imflag {
		z, exc := parsePythonInt(p, s)
		if exc != nil {
			return nil, exc
		}
		return z, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	// CPython's dtoa and Go's ParseFloat both round correctly; range errors
	// still return the nearest infinity/zero, which is the value Python uses.
	if err != nil {
		if ne, ok := err.(*strconv.NumError); !ok || ne.Err != strconv.ErrRange {
			return nil, pyerr.New(PyExc_ValueError, err.Error())
		}
	}
	if imflag {
		return complex(0, f), nil
	}
	return f, nil
}

func _PyPegen_number_token(p *Parser) ast.ExprTy {
	t := _PyPegen_expect_token(p, tokenizer.NUMBER)
	if t == nil {
		return nil
	}
	numRaw := t.Bytes
	if p.FeatureVersion < 6 && strings.Contains(numRaw, "_") {
		p.ErrorIndicator = 1
		return cast[ast.ExprTy](RAISE_SYNTAX_ERROR(p, "Underscores in numeric literals are only supported in Python 3.6 and greater"))
	}
	c, exc := parsenumber(p, numRaw)
	if exc != nil {
		p.ErrorIndicator = 1
		if exc.Type == PyExc_ValueError {
			msg := exc.Msg + " - Consider hexadecimal for huge integer literals to avoid decimal conversion limits."
			// Columns are intentionally absent, as in CPython.
			RAISE_ERROR_KNOWN_LOCATION(p, PyExc_SyntaxError, t.Lineno, -1, t.EndLineno, -1, msg)
		} else {
			p.Tok.Err = exc
		}
		return nil
	}
	return ast.PyAST_Constant(c, nil, t.Lineno, t.ColOffset, t.EndLineno, t.EndColOffset)
}

func bad_single_statement(p *Parser) int {
	cur := p.Tok.Cur
	for {
		for cur < len(p.Tok.Buf) {
			c := p.Tok.Buf[cur]
			if c != ' ' && c != '\t' && c != '\n' && c != '\014' {
				break
			}
			cur++
		}
		if cur >= len(p.Tok.Buf) || p.Tok.Buf[cur] == 0 {
			return 0
		}
		if p.Tok.Buf[cur] != '#' {
			return 1
		}
		for cur < len(p.Tok.Buf) && p.Tok.Buf[cur] != 0 && p.Tok.Buf[cur] != '\n' {
			cur++
		}
	}
}

const (
	CO_FUTURE_BARRY_AS_BDFL = 0x400000
)

func compute_parser_flags(flags *PyCompilerFlags) int {
	if flags == nil {
		return 0
	}
	parserFlags := 0
	if flags.CfFlags&PyCF_DONT_IMPLY_DEDENT != 0 {
		parserFlags |= PyPARSE_DONT_IMPLY_DEDENT
	}
	if flags.CfFlags&PyCF_IGNORE_COOKIE != 0 {
		parserFlags |= PyPARSE_IGNORE_COOKIE
	}
	if flags.CfFlags&CO_FUTURE_BARRY_AS_BDFL != 0 {
		parserFlags |= PyPARSE_BARRY_AS_BDFL
	}
	if flags.CfFlags&PyCF_TYPE_COMMENTS != 0 {
		parserFlags |= PyPARSE_TYPE_COMMENTS
	}
	if flags.CfFlags&PyCF_ALLOW_INCOMPLETE_INPUT != 0 {
		parserFlags |= PyPARSE_ALLOW_INCOMPLETE_INPUT
	}
	return parserFlags
}

func _PyPegen_Parser_New(tok *tokenizer.State, startRule int, flags int, featureVersion int, errcode *int) *Parser {
	tok.TypeComments = 0
	if flags&PyPARSE_TYPE_COMMENTS != 0 {
		tok.TypeComments = 1
	}
	tok.BarryAsBdfl = 0
	if flags&PyPARSE_BARRY_AS_BDFL != 0 {
		tok.BarryAsBdfl = 1
	}
	return &Parser{Tok: tok, Tokens: []*Token{{}}, Mark: 0, Fill: 0, Errcode: errcode, StartRule: startRule, Flags: flags, FeatureVersion: featureVersion, IntMaxStrDigits: 4300}
}

func reset_parser_state_for_error_pass(p *Parser) {
	p.LastStmtLocation = location{}
	for i := 0; i < p.Fill && i < len(p.Tokens); i++ {
		p.Tokens[i].Memo = nil
	}
	p.Mark = 0
	p.CallInvalidRules = 1
	p.Tok.InteractiveUnderflow = tokenizer.IUNDERFLOW_STOP
}

func _is_end_of_source(p *Parser) bool {
	err := p.Tok.Done
	return err == tokenizer.E_EOF || err == tokenizer.E_EOFS || err == tokenizer.E_EOLS
}

func _PyPegen_set_syntax_error_metadata(p *Parser) {
	exc := PyErr_Occurred(p)
	if exc == nil || !pyErrExceptionMatches(exc, PyExc_SyntaxError) {
		return
	}
	metadata := &pyerr.SyntaxMetadata{Lineno: p.LastStmtLocation.Lineno, ColOffset: p.LastStmtLocation.ColOffset, Encoding: p.Tok.Encoding}
	// orochi: tok->str, which is NULL for a file, is offset Str of Input.
	if p.Tok.Input != nil {
		metadata.Source = cString(p.Tok.Input[p.Tok.Str:])
		metadata.SourceSet = true
	}
	if !metadata.SourceSet && p.Tok.FpInteractive != 0 && p.Tok.InteractiveSrcStart != -1 {
		metadata.Source = cString(p.Tok.InteractiveSrc[p.Tok.InteractiveSrcStart:])
		metadata.SourceSet = true
	}
	// orochi: the runtime decodes the source and makes the tuple.
	exc.Metadata = metadata
}

// cString returns b up to its first NUL byte.
func cString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

func _PyPegen_run_parser(p *Parser) any {
	res := _PyPegen_parse(p)
	if res != nil && PyErr_Occurred(p) != nil {
		// Discard a result returned with an exception still pending.
		return nil
	}
	if res == nil {
		if p.Flags&PyPARSE_ALLOW_INCOMPLETE_INPUT != 0 && _is_end_of_source(p) {
			PyErr_Clear(p)
			return _PyPegen_raise_error(p, PyExc_IncompleteInputError, 0, "incomplete input")
		}
		if PyErr_Occurred(p) != nil && !pyErrExceptionMatches(PyErr_Occurred(p), PyExc_SyntaxError) {
			return nil
		}
		var lastToken *Token
		if p.Fill > 0 {
			lastToken = p.Tokens[p.Fill-1]
		} else {
			lastToken = &Token{}
		}
		reset_parser_state_for_error_pass(p)
		_PyPegen_parse(p)
		_Pypegen_set_syntax_error(p, lastToken)

		// Set the metadata in the exception from p->last_stmt_location
		_PyPegen_set_syntax_error_metadata(p)
		return nil
	}
	if p.StartRule == Py_single_input && bad_single_statement(p) != 0 {
		p.Tok.Done = tokenizer.E_BADSINGLE
		return RAISE_SYNTAX_ERROR(p, "multiple statements found while compiling a single statement")
	}
	return res
}
