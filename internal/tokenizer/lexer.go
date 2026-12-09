// Translates Parser/lexer/lexer.c and Parser/lexer/lexer.h from CPython 3.14.6.
package tokenizer

import (
	"bytes"
	"fmt"
	"math"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/pyunicode"
)

/* Alternate tab spacing */
const ALTTABSIZE = 1

const EOF = -1

func is_potential_identifier_start(c int) bool {
	return (c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		c == '_' ||
		(c >= 128)
}

func is_potential_identifier_char(c int) bool {
	return (c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') ||
		c == '_' ||
		(c >= 128)
}

func py_isdigit(c int) bool { return c >= '0' && c <= '9' }
func py_isxdigit(c int) bool {
	return py_isdigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
func py_tolower(c int) int {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func TOK_GET_MODE(tok *State) *Mode {
	return &tok.TokModeStack[tok.TokModeStackIndex]
}
func TOK_NEXT_MODE(tok *State) *Mode {
	tok.TokModeStackIndex++
	return &tok.TokModeStack[tok.TokModeStackIndex]
}

func FTSTRING_MIDDLE(tokMode *Mode) int {
	if tokMode.StringKind == TSTRING {
		return TSTRING_MIDDLE
	}
	return FSTRING_MIDDLE
}
func FTSTRING_END(tokMode *Mode) int {
	if tokMode.StringKind == TSTRING {
		return TSTRING_END
	}
	return FSTRING_END
}
func TOK_GET_STRING_PREFIX(tok *State) int {
	if TOK_GET_MODE(tok).StringKind == TSTRING {
		return 't'
	}
	return 'f'
}

/*
Spaces in this constant are treated as "zero or more spaces or tabs" when

	tokenizing.
*/
const type_comment_prefix = "# type: "

func contains_null_bytes(buf []byte) bool {
	return bytes.IndexByte(buf, 0) != -1
}

/* Get next char, updating state; error code goes into tok->done */
func tok_nextc(tok *State) int {
	for {
		if tok.Cur != tok.Inp {
			if uint32(tok.ColOffset) >= uint32(math.MaxInt32) {
				tok.Done = E_COLUMNOVERFLOW
				return EOF
			}
			tok.ColOffset++
			c := int(byteAt0(tok.Buf, tok.Cur)) /* Fast path */
			tok.Cur++
			return c
		}
		if tok.Done != E_OK {
			return EOF
		}
		rc := 0
		if tok.Underflow != nil {
			rc = tok.Underflow(tok)
		}
		if rc == 0 {
			tok.Cur = tok.Inp
			return EOF
		}
		tok.LineStart = tok.Cur

		if tok.LineStart >= 0 && tok.Inp >= tok.LineStart && tok.Inp <= len(tok.Buf) &&
			contains_null_bytes(tok.Buf[tok.LineStart:tok.Inp]) {
			_PyTokenizer_syntaxerror(tok, "source code cannot contain null bytes")
			tok.Cur = tok.Inp
			return EOF
		}
	}
}

/* Back-up one character */
func tok_backup(tok *State, c int) {
	if c != EOF {
		tok.Cur--
		if tok.Cur < tok.BufPos {
			panic("tokenizer beginning of buffer")
		}
		if int(byteAt0(tok.Buf, tok.Cur)) != c&0xff {
			panic(fmt.Sprintf("tok_backup: wrong character at %d: got %02x want %02x", tok.Cur, byteAt0(tok.Buf, tok.Cur), c&0xff))
		}
		tok.ColOffset--
	}
}

func set_ftstring_expr(tok *State, token *Token, c int) int {
	tokMode := TOK_GET_MODE(tok)

	if !(tokMode.InDebug != 0 || tokMode.StringKind == TSTRING) || token.Metadata != nil {
		return 0
	}

	// Look for a # character outside of string literals
	hashDetected := false
	inString := false
	var quoteChar byte
	exprLen := tokMode.LastExprSize - tokMode.LastExprEnd
	if exprLen < 0 {
		exprLen = 0
	}
	if exprLen > len(tokMode.LastExprBuffer) {
		exprLen = len(tokMode.LastExprBuffer)
	}

	for i := 0; i < exprLen; i++ {
		ch := tokMode.LastExprBuffer[i]

		// Skip escaped characters
		if ch == '\\' {
			i++
			continue
		}

		// Handle quotes
		if ch == '"' || ch == '\'' {
			if !inString {
				inString = true
				quoteChar = ch
			} else if ch == quoteChar {
				inString = false
			}
			continue
		}

		// Check for # outside strings
		if ch == '#' && !inString {
			hashDetected = true
			break
		}
	}

	var exprBytes []byte
	// If we found a # character in the expression, we need to handle comments
	if hashDetected {
		result := make([]byte, 0, exprLen)
		i := 0
		inString = false
		quoteChar = 0

		// Process each character
		for i < exprLen {
			ch := tokMode.LastExprBuffer[i]

			// Handle string quotes
			if ch == '"' || ch == '\'' {
				if !inString {
					inString = true
					quoteChar = ch
				} else if ch == quoteChar {
					inString = false
				}
				result = append(result, ch)
			} else if ch == '#' && !inString {
				// Skip comments
				for i < exprLen && tokMode.LastExprBuffer[i] != '\n' {
					i++
				}
				if i < exprLen {
					result = append(result, '\n')
				}
			} else {
				// Copy other chars
				result = append(result, ch)
			}
			i++
		}
		exprBytes = result
	} else {
		exprBytes = tokMode.LastExprBuffer[:exprLen]
	}

	decoded, exc := utf8Decode(exprBytes, "strict")
	if exc != nil {
		tok.Err = exc
		return -1
	}
	token.Metadata = &decoded
	return 0
}

func _PyLexer_update_ftstring_expr(tok *State, cur int) int {
	size := cstrlenAt(tok.Buf, tok.Cur)
	tokMode := TOK_GET_MODE(tok)

	switch cur {
	case 0:
		if tokMode.LastExprBuffer == nil || tokMode.LastExprEnd >= 0 {
			return 1
		}
		old := len(tokMode.LastExprBuffer)
		if tokMode.LastExprSize > old {
			old = tokMode.LastExprSize
		}
		newBuffer := make([]byte, tokMode.LastExprSize+size)
		copy(newBuffer, tokMode.LastExprBuffer[:min(len(tokMode.LastExprBuffer), tokMode.LastExprSize)])
		for i := 0; i < size; i++ {
			newBuffer[tokMode.LastExprSize+i] = byteAt0(tok.Buf, tok.Cur+i)
		}
		tokMode.LastExprBuffer = newBuffer
		tokMode.LastExprSize += size
	case '{':
		newBuffer := make([]byte, size)
		for i := 0; i < size; i++ {
			newBuffer[i] = byteAt0(tok.Buf, tok.Cur+i)
		}
		tokMode.LastExprBuffer = newBuffer
		tokMode.LastExprSize = size
		tokMode.LastExprEnd = -1
	case '}', '!':
		tokMode.LastExprEnd = cstrlenAt(tok.Buf, tok.Start)
	case ':':
		if tokMode.LastExprEnd == -1 {
			tokMode.LastExprEnd = cstrlenAt(tok.Buf, tok.Start)
		}
	default:
		panic("unreachable")
	}
	return 1
}

func lookahead(tok *State, test string) int {
	s := 0
	res := 0
	for {
		c := tok_nextc(tok)
		if s == len(test) {
			if !is_potential_identifier_char(c) {
				res = 1
			}
		} else if c == int(test[s]) {
			s++
			continue
		}

		tok_backup(tok, c)
		for s != 0 {
			s--
			tok_backup(tok, int(test[s]))
		}
		return res
	}
}

func verify_end_of_number(tok *State, c int, kind string) int {
	if tok.TokExtraTokens != 0 {
		// When we are parsing extra tokens, we don't want to emit warnings
		// about invalid literals, because we want to be a bit more liberal.
		return 1
	}
	/* Emit a warning only if the numeric literal is immediately followed by
	 * one of the keywords which can occur after a numeric literal in valid
	 * code. Otherwise raise a syntax error for another identifier character.
	 */
	r := 0
	if c == 'a' {
		r = lookahead(tok, "nd")
	} else if c == 'e' {
		r = lookahead(tok, "lse")
	} else if c == 'f' {
		r = lookahead(tok, "or")
	} else if c == 'i' {
		c2 := tok_nextc(tok)
		if c2 == 'f' || c2 == 'n' || c2 == 's' {
			r = 1
		}
		tok_backup(tok, c2)
	} else if c == 'o' {
		r = lookahead(tok, "r")
	} else if c == 'n' {
		r = lookahead(tok, "ot")
	}
	if r != 0 {
		tok_backup(tok, c)
		if _PyTokenizer_parser_warn(tok, "SyntaxWarning",
			"invalid %s literal", kind) != 0 {
			return 0
		}
		tok_nextc(tok)
	} else if c < 128 && is_potential_identifier_char(c) {
		tok_backup(tok, c)
		_PyTokenizer_syntaxerror(tok, "invalid %s literal", kind)
		return 0
	}
	return 1
}

func scanIdentifier(s string) int {
	rs := []rune(s)
	if len(rs) == 0 {
		return 0
	}
	ch := rs[0]
	if !pyunicode.IsXIDStart(ch) && ch != 0x5F /* LOW LINE */ {
		return 0
	}
	i := 1
	for ; i < len(rs); i++ {
		if !pyunicode.IsXIDContinue(rs[i]) {
			return i
		}
	}
	return i
}

/* Verify that the identifier follows PEP 3131. */
func verify_identifier(tok *State) int {
	if tok.TokExtraTokens != 0 {
		return 1
	}
	if tok.DecodingErred != 0 {
		return 0
	}
	if tok.Start < 0 || tok.Cur < tok.Start || tok.Cur > len(tok.Buf) {
		tok.Done = E_ERROR
		return 0
	}
	raw := tok.Buf[tok.Start:tok.Cur]
	s, exc := utf8Decode(raw, "strict")
	if exc != nil {
		tok.Err = exc
		tok.Done = E_DECODE
		return 0
	}
	rs := []rune(s)
	invalid := scanIdentifier(s)
	if invalid < len(rs) {
		ch := rs[invalid]
		if invalid+1 < len(rs) {
			/* Determine the offset in UTF-8 encoded input */
			prefix := string(rs[:invalid+1])
			tok.Cur = tok.Start + len([]byte(prefix))
		}
		if pyunicode.IsPrintable(ch) {
			_PyTokenizer_syntaxerror(tok, "invalid character '%c' (U+%04X)", ch, ch)
		} else {
			_PyTokenizer_syntaxerror(tok, "invalid non-printable character U+%04X", ch)
		}
		return 0
	}
	return 1
}

func tok_decimal_tail(tok *State) int {
	var c int
	for {
		for {
			c = tok_nextc(tok)
			if !py_isdigit(c) {
				break
			}
		}
		if c != '_' {
			break
		}
		c = tok_nextc(tok)
		if !py_isdigit(c) {
			tok_backup(tok, c)
			_PyTokenizer_syntaxerror(tok, "invalid decimal literal")
			return 0
		}
	}
	return c
}

func tok_continuation_line(tok *State) int {
	c := tok_nextc(tok)
	if c == '\r' {
		c = tok_nextc(tok)
	}
	if c != '\n' {
		tok.Done = E_LINECONT
		return -1
	}
	c = tok_nextc(tok)
	if c == EOF {
		tok.Done = E_EOF
		tok.Cur = tok.Inp
		return -1
	}
	tok_backup(tok, c)
	return c
}

func maybe_raise_syntax_error_for_string_prefixes(tok *State,
	sawB, sawR, sawU, sawF, sawT int) int {
	// Supported: rb, rf, rt (in any order)
	// Unsupported: ub, ur, uf, ut, bf, bt, ft (in any order)
	returnSyntaxError := func(prefix1, prefix2 string) int {
		_PyTokenizer_syntaxerror_known_range(
			tok, tok.Start+1-tok.LineStart,
			tok.Cur-tok.LineStart,
			"'%s' and '%s' prefixes are incompatible", prefix1, prefix2)
		return -1
	}

	if sawU != 0 && sawB != 0 {
		return returnSyntaxError("u", "b")
	}
	if sawU != 0 && sawR != 0 {
		return returnSyntaxError("u", "r")
	}
	if sawU != 0 && sawF != 0 {
		return returnSyntaxError("u", "f")
	}
	if sawU != 0 && sawT != 0 {
		return returnSyntaxError("u", "t")
	}

	if sawB != 0 && sawF != 0 {
		return returnSyntaxError("b", "f")
	}
	if sawB != 0 && sawT != 0 {
		return returnSyntaxError("b", "t")
	}

	if sawF != 0 && sawT != 0 {
		return returnSyntaxError("f", "t")
	}

	return 0
}

// scanNumber translates the number-literal portion of tok_get_normal_mode.
// It returns NUMBER or ERRORTOKEN and leaves the input in the same place as
// the corresponding C code, including its backups.
func scanNumber(tok *State, first int) int {
	c := first
	zeroDecimal := false
	nonzero := 0
	zerosEnd := 0

	if c == '0' {
		/* Hex, octal or binary -- maybe. */
		c = tok_nextc(tok)
		if c == 'x' || c == 'X' {
			/* Hex */
			c = tok_nextc(tok)
			for {
				if c == '_' {
					c = tok_nextc(tok)
				}
				if !py_isxdigit(c) {
					tok_backup(tok, c)
					return _PyTokenizer_syntaxerror(tok, "invalid hexadecimal literal")
				}
				for {
					c = tok_nextc(tok)
					if !py_isxdigit(c) {
						break
					}
				}
				if c != '_' {
					break
				}
			}
			if verify_end_of_number(tok, c, "hexadecimal") == 0 {
				return ERRORTOKEN
			}
		} else if c == 'o' || c == 'O' {
			/* Octal */
			c = tok_nextc(tok)
			for {
				if c == '_' {
					c = tok_nextc(tok)
				}
				if c < '0' || c >= '8' {
					if py_isdigit(c) {
						return _PyTokenizer_syntaxerror(tok,
							"invalid digit '%c' in octal literal", c)
					}
					tok_backup(tok, c)
					return _PyTokenizer_syntaxerror(tok, "invalid octal literal")
				}
				for {
					c = tok_nextc(tok)
					if !('0' <= c && c < '8') {
						break
					}
				}
				if c != '_' {
					break
				}
			}
			if py_isdigit(c) {
				return _PyTokenizer_syntaxerror(tok,
					"invalid digit '%c' in octal literal", c)
			}
			if verify_end_of_number(tok, c, "octal") == 0 {
				return ERRORTOKEN
			}
		} else if c == 'b' || c == 'B' {
			/* Binary */
			c = tok_nextc(tok)
			for {
				if c == '_' {
					c = tok_nextc(tok)
				}
				if c != '0' && c != '1' {
					if py_isdigit(c) {
						return _PyTokenizer_syntaxerror(tok, "invalid digit '%c' in binary literal", c)
					}
					tok_backup(tok, c)
					return _PyTokenizer_syntaxerror(tok, "invalid binary literal")
				}
				for {
					c = tok_nextc(tok)
					if c != '0' && c != '1' {
						break
					}
				}
				if c != '_' {
					break
				}
			}
			if py_isdigit(c) {
				return _PyTokenizer_syntaxerror(tok, "invalid digit '%c' in binary literal", c)
			}
			if verify_end_of_number(tok, c, "binary") == 0 {
				return ERRORTOKEN
			}
		} else {
			zeroDecimal = true
			/* maybe old-style octal; c is first char of it */
			/* in any case, allow '0' as a literal */
			for {
				if c == '_' {
					c = tok_nextc(tok)
					if !py_isdigit(c) {
						tok_backup(tok, c)
						return _PyTokenizer_syntaxerror(tok, "invalid decimal literal")
					}
				}
				if c != '0' {
					break
				}
				c = tok_nextc(tok)
			}
			zerosEnd = tok.Cur
			if py_isdigit(c) {
				nonzero = 1
				c = tok_decimal_tail(tok)
				if c == 0 {
					return ERRORTOKEN
				}
			}
		}
	} else {
		/* Decimal */
		c = tok_decimal_tail(tok)
		if c == 0 {
			return ERRORTOKEN
		}
		zeroDecimal = true // share the floating-point tail below
	}

	if zeroDecimal {
		fraction := false
		if c == '.' {
			c = tok_nextc(tok)
			fraction = true
		} else if nonzero != 0 && c != 'e' && c != 'E' && c != 'j' && c != 'J' && tok.TokExtraTokens == 0 {
			/* Old-style octal: now disallowed. */
			tok_backup(tok, c)
			return _PyTokenizer_syntaxerror_known_range(
				tok, tok.Start+1-tok.LineStart,
				zerosEnd-tok.LineStart,
				"leading zeros in decimal integer "+
					"literals are not permitted; "+
					"use an 0o prefix for octal integers")
		}
		c = scanFloatingTail(tok, c, fraction)
		if c == -2 {
			return ERRORTOKEN
		}
		if c == -3 {
			return NUMBER
		}
	}

	tok_backup(tok, c)
	return NUMBER
}

const (
	scanError       = -2
	scanEarlyNumber = -3
)

// scanFloatingTail translates the fraction/exponent/imaginary part shared by
// decimal integers, fractions that start with '.', and zero-prefixed decimal
// literals. fraction is true when c is the first character after a dot.
func scanFloatingTail(tok *State, c int, fraction bool) int {
	if fraction {
		/* Fraction */
		if py_isdigit(c) {
			c = tok_decimal_tail(tok)
			if c == 0 {
				return scanError
			}
		}
	}
	if c == 'e' || c == 'E' {
		e := c
		/* Exponent part */
		c = tok_nextc(tok)
		if c == '+' || c == '-' {
			c = tok_nextc(tok)
			if !py_isdigit(c) {
				tok_backup(tok, c)
				_PyTokenizer_syntaxerror(tok, "invalid decimal literal")
				return scanError
			}
		} else if !py_isdigit(c) {
			tok_backup(tok, c)
			if verify_end_of_number(tok, e, "decimal") == 0 {
				return scanError
			}
			tok_backup(tok, e)
			return scanEarlyNumber
		}
		c = tok_decimal_tail(tok)
		if c == 0 {
			return scanError
		}
	}
	if c == 'j' || c == 'J' {
		/* Imaginary part */
		c = tok_nextc(tok)
		if verify_end_of_number(tok, c, "imaginary") == 0 {
			return scanError
		}
	} else if verify_end_of_number(tok, c, "decimal") == 0 {
		return scanError
	}
	return c
}

// scanFStringStart translates the f_string_quote block.
func scanFStringStart(tok *State, token *Token, c int) int {
	pStart := -1
	pEnd := -1
	makeToken := func(tokenType int) int {
		return _PyLexer_token_setup(tok, token, tokenType, pStart, pEnd)
	}
	if !(py_tolower(int(byteAt0(tok.Buf, tok.Start))) == 'f' ||
		py_tolower(int(byteAt0(tok.Buf, tok.Start))) == 'r' ||
		py_tolower(int(byteAt0(tok.Buf, tok.Start))) == 't') ||
		(c != '\'' && c != '"') {
		return -1
	}

	quote := c
	quoteSize := 1 /* 1 or 3 */

	/* Nodes of type STRING, especially multi line strings
	   must be handled differently in order to get both
	   the starting line number and the column offset right. */
	tok.FirstLineno = tok.Lineno
	tok.MultiLineStart = tok.LineStart

	/* Find the quote size and start of string */
	afterQuote := tok_nextc(tok)
	if afterQuote == quote {
		afterAfterQuote := tok_nextc(tok)
		if afterAfterQuote == quote {
			quoteSize = 3
		} else {
			tok_backup(tok, afterAfterQuote)
			tok_backup(tok, afterQuote)
		}
	}
	if afterQuote != quote {
		tok_backup(tok, afterQuote)
	}

	pStart = tok.Start
	pEnd = tok.Cur
	if tok.TokModeStackIndex+1 >= MAXFSTRINGLEVEL {
		return makeToken(_PyTokenizer_syntaxerror(tok, "too many nested f-strings or t-strings"))
	}
	theCurrentTok := TOK_NEXT_MODE(tok)
	theCurrentTok.Kind = TOK_FSTRING_MODE
	theCurrentTok.Quote = byte(quote)
	theCurrentTok.QuoteSize = quoteSize
	theCurrentTok.Start = tok.Start
	theCurrentTok.MultiLineStart = tok.LineStart
	theCurrentTok.FirstLine = tok.Lineno
	theCurrentTok.StartOffset = -1
	theCurrentTok.MultiLineStartOffset = -1
	theCurrentTok.LastExprBuffer = nil
	theCurrentTok.LastExprSize = 0
	theCurrentTok.LastExprEnd = -1
	theCurrentTok.InFormatSpec = 0
	theCurrentTok.InDebug = 0

	stringKind := FSTRING
	switch byteAt0(tok.Buf, tok.Start) {
	case 'T', 't':
		if py_tolower(int(byteAt0(tok.Buf, tok.Start+1))) == 'r' {
			theCurrentTok.Raw = 1
		} else {
			theCurrentTok.Raw = 0
		}
		stringKind = TSTRING
	case 'F', 'f':
		if py_tolower(int(byteAt0(tok.Buf, tok.Start+1))) == 'r' {
			theCurrentTok.Raw = 1
		} else {
			theCurrentTok.Raw = 0
		}
	case 'R', 'r':
		theCurrentTok.Raw = 1
		if py_tolower(int(byteAt0(tok.Buf, tok.Start+1))) == 't' {
			stringKind = TSTRING
		}
	default:
		panic("unreachable")
	}

	theCurrentTok.StringKind = stringKind
	theCurrentTok.CurlyBracketDepth = 0
	theCurrentTok.CurlyBracketExprStartDepth = -1
	if stringKind == TSTRING {
		return makeToken(TSTRING_START)
	}
	return makeToken(FSTRING_START)
}

// scanString translates the letter_quote block.
func scanString(tok *State, token *Token, c int) int {
	pStart := -1
	pEnd := -1
	makeToken := func(tokenType int) int {
		return _PyLexer_token_setup(tok, token, tokenType, pStart, pEnd)
	}
	if c != '\'' && c != '"' {
		return -1
	}
	quote := c
	quoteSize := 1 /* 1 or 3 */
	endQuoteSize := 0
	hasEscapedQuote := 0

	/* Nodes of type STRING, especially multi line strings
	   must be handled differently in order to get both
	   the starting line number and the column offset right. */
	tok.FirstLineno = tok.Lineno
	tok.MultiLineStart = tok.LineStart

	/* Find the quote size and start of string */
	c = tok_nextc(tok)
	if c == quote {
		c = tok_nextc(tok)
		if c == quote {
			quoteSize = 3
		} else {
			endQuoteSize = 1 /* empty string found */
		}
	}
	if c != quote {
		tok_backup(tok, c)
	}

	/* Get rest of string */
	for endQuoteSize != quoteSize {
		c = tok_nextc(tok)
		if tok.Done == E_ERROR {
			return makeToken(ERRORTOKEN)
		}
		if tok.Done == E_DECODE {
			break
		}
		if c == EOF || (quoteSize == 1 && c == '\n') {
			// shift the tok_state's location into
			// the start of string, and report the error
			// from the initial quote character
			tok.Cur = tok.Start
			tok.Cur++
			tok.LineStart = tok.MultiLineStart
			start := tok.Lineno
			tok.Lineno = tok.FirstLineno

			if INSIDE_FSTRING(tok) {
				/* When we are in an f-string, before raising the
				 * unterminated string literal error, check whether
				 * does the initial quote matches with f-strings quotes
				 * and if it is, then this must be a missing '}' token
				 * so raise the proper error */
				theCurrentTok := TOK_GET_MODE(tok)
				if int(theCurrentTok.Quote) == quote &&
					theCurrentTok.QuoteSize == quoteSize {
					return makeToken(_PyTokenizer_syntaxerror(tok,
						"%c-string: expecting '}'", TOK_GET_STRING_PREFIX(tok)))
				}
			}

			if quoteSize == 3 {
				_PyTokenizer_syntaxerror(tok, "unterminated triple-quoted string literal"+
					" (detected at line %d)", start)
				if c != '\n' {
					tok.Done = E_EOFS
				}
				return makeToken(ERRORTOKEN)
			}
			if hasEscapedQuote != 0 {
				_PyTokenizer_syntaxerror(
					tok,
					"unterminated string literal (detected at line %d); "+
						"perhaps you escaped the end quote?",
					start,
				)
			} else {
				_PyTokenizer_syntaxerror(
					tok, "unterminated string literal (detected at line %d)", start,
				)
			}
			if c != '\n' {
				tok.Done = E_EOLS
			}
			return makeToken(ERRORTOKEN)
		}
		if c == quote {
			endQuoteSize += 1
		} else {
			endQuoteSize = 0
			if c == '\\' {
				c = tok_nextc(tok) /* skip escaped char */
				if c == quote {    /* but record whether the escaped char was a quote */
					hasEscapedQuote = 1
				}
				if c == '\r' {
					c = tok_nextc(tok)
				}
			}
		}
	}
	pStart = tok.Start
	pEnd = tok.Cur
	return makeToken(STRING)
}

func tok_get_normal_mode(tok *State, currentTok *Mode, token *Token) int {
	var c int
	blankline := 0
	nonascii := 0

	pStart := -1
	pEnd := -1
	makeToken := func(tokenType int) int {
		return _PyLexer_token_setup(tok, token, tokenType, pStart, pEnd)
	}
	makeTypeCommentToken := func(tokenType, colOffset, endColOffset int) int {
		return _PyLexer_type_comment_token_setup(tok, token, tokenType, colOffset, endColOffset, pStart, pEnd)
	}

nextline:
	tok.Start = -1
	tok.StartingColOffset = -1
	blankline = 0

	/* Get indentation level */
	if tok.Atbol != 0 {
		col := 0
		altcol := 0
		tok.Atbol = 0
		contLineCol := 0
		for {
			c = tok_nextc(tok)
			if c == ' ' {
				col++
				altcol++
			} else if c == '\t' {
				col = (col/tok.Tabsize + 1) * tok.Tabsize
				altcol = (altcol/ALTTABSIZE + 1) * ALTTABSIZE
			} else if c == '\014' { /* Control-L (formfeed) */
				col = 0
				altcol = 0 /* For Emacs users */
			} else if c == '\\' {
				// Indentation cannot be split over multiple physical lines
				// using backslashes. This means that if we found a backslash
				// preceded by whitespace, **the first one we find** determines
				// the level of indentation of whatever comes next.
				if contLineCol == 0 {
					contLineCol = col
				}
				c = tok_continuation_line(tok)
				if c == -1 {
					return makeToken(ERRORTOKEN)
				}
			} else if c == EOF && tok.Err != nil {
				return makeToken(ERRORTOKEN)
			} else {
				break
			}
		}
		tok_backup(tok, c)
		if c == '#' || c == '\n' || c == '\r' {
			/* Lines with only whitespace and/or comments
			   shouldn't affect the indentation and are
			   not passed to the parser as NEWLINE tokens,
			   except *totally* empty lines in interactive
			   mode, which signal the end of a command group. */
			if col == 0 && c == '\n' && tok.Prompt != nil {
				blankline = 0 /* Let it through */
			} else if tok.Prompt != nil && tok.Lineno == 1 {
				/* In interactive mode, if the first line contains
				   only spaces and/or a comment, let it through. */
				blankline = 0
				col = 0
				altcol = 0
			} else {
				blankline = 1 /* Ignore completely */
			}
			/* We can't jump back right here since we still
			   may need to skip to the end of a comment */
		}
		if blankline == 0 && tok.Level == 0 {
			if contLineCol != 0 {
				col = contLineCol
				altcol = contLineCol
			}
			if col == tok.Indstack[tok.Indent] {
				/* No change */
				if altcol != tok.Altindstack[tok.Indent] {
					return makeToken(_PyTokenizer_indenterror(tok))
				}
			} else if col > tok.Indstack[tok.Indent] {
				/* Indent -- always one */
				if tok.Indent+1 >= MAXINDENT {
					tok.Done = E_TOODEEP
					tok.Cur = tok.Inp
					return makeToken(ERRORTOKEN)
				}
				if altcol <= tok.Altindstack[tok.Indent] {
					return makeToken(_PyTokenizer_indenterror(tok))
				}
				tok.Pendin++
				tok.Indent++
				tok.Indstack[tok.Indent] = col
				tok.Altindstack[tok.Indent] = altcol
			} else /* col < tok->indstack[tok->indent] */ {
				/* Dedent -- any number, must be consistent */
				for tok.Indent > 0 && col < tok.Indstack[tok.Indent] {
					tok.Pendin--
					tok.Indent--
				}
				if col != tok.Indstack[tok.Indent] {
					tok.Done = E_DEDENT
					tok.Cur = tok.Inp
					return makeToken(ERRORTOKEN)
				}
				if altcol != tok.Altindstack[tok.Indent] {
					return makeToken(_PyTokenizer_indenterror(tok))
				}
			}
		}
	}

	tok.Start = tok.Cur
	tok.StartingColOffset = tok.ColOffset

	/* Return pending indents/dedents */
	if tok.Pendin != 0 {
		if tok.Pendin < 0 {
			if tok.TokExtraTokens != 0 {
				pStart = tok.Cur
				pEnd = tok.Cur
			}
			tok.Pendin++
			return makeToken(DEDENT)
		}
		if tok.TokExtraTokens != 0 {
			pStart = tok.BufPos
			pEnd = tok.Cur
		}
		tok.Pendin--
		return makeToken(INDENT)
	}

	/* Peek ahead at the next character */
	c = tok_nextc(tok)
	tok_backup(tok, c)

again:
	tok.Start = -1
	/* Skip spaces */
	for {
		c = tok_nextc(tok)
		if c != ' ' && c != '\t' && c != '\014' {
			break
		}
	}

	/* Set start of current token */
	if tok.Cur == -1 {
		tok.Start = -1
	} else {
		tok.Start = tok.Cur - 1
	}
	tok.StartingColOffset = tok.ColOffset - 1

	/* Skip comment, unless it's a type comment */
	if c == '#' {
		p := -1
		if tok.TokExtraTokens != 0 {
			p = tok.Start
		}

		for c != EOF && c != '\n' && c != '\r' {
			c = tok_nextc(tok)
		}

		if tok.TypeComments != 0 {
			p = tok.Start
			currentStartingColOffset := tok.StartingColOffset
			prefix := type_comment_prefix
			pi := 0
			for pi < len(prefix) && p < tok.Cur {
				if prefix[pi] == ' ' {
					for byteAt0(tok.Buf, p) == ' ' || byteAt0(tok.Buf, p) == '\t' {
						p++
						currentStartingColOffset++
					}
				} else if int(prefix[pi]) == int(byteAt0(tok.Buf, p)) {
					p++
					currentStartingColOffset++
				} else {
					break
				}
				pi++
			}

			/* This is a type comment if we matched all of type_comment_prefix. */
			if pi == len(prefix) {
				// +6 in order to skip the word 'ignore'
				ignoreEnd := p + 6
				ignoreEndColOffset := currentStartingColOffset + 6
				tok_backup(tok, c) /* don't eat the newline or EOF */

				typeStart := p

				/* A TYPE_IGNORE is "type: ignore" followed by the end of the token
				 * or anything ASCII and non-alphanumeric. */
				isTypeIgnore := tok.Cur >= ignoreEnd &&
					p+6 <= len(tok.Buf) && bytes.Equal(tok.Buf[p:p+6], []byte("ignore")) &&
					!(tok.Cur > ignoreEnd &&
						(byteAt0(tok.Buf, ignoreEnd) >= 128 || isalnumASCII(byteAt0(tok.Buf, ignoreEnd))))

				if isTypeIgnore {
					pStart = ignoreEnd
					pEnd = tok.Cur

					/* If this type ignore is the only thing on the line, consume the newline also. */
					if blankline != 0 {
						tok_nextc(tok)
						tok.Atbol = 1
					}
					return makeTypeCommentToken(TYPE_IGNORE, ignoreEndColOffset, tok.ColOffset)
				}
				pStart = typeStart
				pEnd = tok.Cur
				return makeTypeCommentToken(TYPE_COMMENT, currentStartingColOffset, tok.ColOffset)
			}
		}
		if tok.TokExtraTokens != 0 {
			tok_backup(tok, c) /* don't eat the newline or EOF */
			pStart = p
			pEnd = tok.Cur
			tok.CommentNewline = blankline
			return makeToken(COMMENT)
		}
	}

	if tok.Done == E_INTERACT_STOP {
		return makeToken(ENDMARKER)
	}

	/* Check for EOF and errors now */
	if c == EOF {
		if tok.Level != 0 {
			return makeToken(ERRORTOKEN)
		}
		if tok.Done == E_EOF {
			return makeToken(ENDMARKER)
		}
		return makeToken(ERRORTOKEN)
	}

	/* Identifier (most frequent token!) */
	nonascii = 0
	if is_potential_identifier_start(c) {
		/* Process the various legal combinations of b"", r"", u"", and f"". */
		sawB, sawR, sawU, sawF, sawT := 0, 0, 0, 0, 0
		for {
			if sawB == 0 && (c == 'b' || c == 'B') {
				sawB = 1
			} else if sawU == 0 && (c == 'u' || c == 'U') {
				/* Since this is a backwards compatibility support literal we don't
				   want to support it in arbitrary order like byte literals. */
				sawU = 1
			} else if sawR == 0 && (c == 'r' || c == 'R') {
				/* ur"" and ru"" are not supported */
				sawR = 1
			} else if sawF == 0 && (c == 'f' || c == 'F') {
				sawF = 1
			} else if sawT == 0 && (c == 't' || c == 'T') {
				sawT = 1
			} else {
				break
			}
			c = tok_nextc(tok)
			if c == '"' || c == '\'' {
				// Raise error on incompatible string prefixes:
				status := maybe_raise_syntax_error_for_string_prefixes(
					tok, sawB, sawR, sawU, sawF, sawT)
				if status < 0 {
					return makeToken(ERRORTOKEN)
				}

				// Handle valid f or t string creation:
				if sawF != 0 || sawT != 0 {
					pStart = tok.Start
					pEnd = tok.Cur
					return scanFStringStart(tok, token, c)
				}
				pStart = tok.Start
				pEnd = tok.Cur
				return scanString(tok, token, c)
			}
		}
		for is_potential_identifier_char(c) {
			if c >= 128 {
				nonascii = 1
			}
			c = tok_nextc(tok)
		}
		tok_backup(tok, c)
		if nonascii != 0 && verify_identifier(tok) == 0 {
			return makeToken(ERRORTOKEN)
		}

		pStart = tok.Start
		pEnd = tok.Cur

		return makeToken(NAME)
	}

	if c == '\r' {
		c = tok_nextc(tok)
	}

	/* Newline */
	if c == '\n' {
		tok.Atbol = 1
		if blankline != 0 || tok.Level > 0 {
			if tok.TokExtraTokens != 0 {
				if tok.CommentNewline != 0 {
					tok.CommentNewline = 0
				}
				pStart = tok.Start
				pEnd = tok.Cur
				return makeToken(NL)
			}
			goto nextline
		}
		if tok.CommentNewline != 0 && tok.TokExtraTokens != 0 {
			tok.CommentNewline = 0
			pStart = tok.Start
			pEnd = tok.Cur
			return makeToken(NL)
		}
		pStart = tok.Start
		pEnd = tok.Cur - 1 /* Leave '\n' out of the string */
		tok.ContLine = 0
		return makeToken(NEWLINE)
	}

	/* Period or number starting with period? */
	if c == '.' {
		c = tok_nextc(tok)
		if py_isdigit(c) {
			// fraction
			c = scanFloatingTail(tok, c, true)
			if c == -2 {
				return makeToken(ERRORTOKEN)
			}
			if c != -3 {
				tok_backup(tok, c)
			}
			pStart = tok.Start
			pEnd = tok.Cur
			return makeToken(NUMBER)
		} else if c == '.' {
			c = tok_nextc(tok)
			if c == '.' {
				pStart = tok.Start
				pEnd = tok.Cur
				return makeToken(ELLIPSIS)
			}
			tok_backup(tok, c)
			tok_backup(tok, '.')
		} else {
			tok_backup(tok, c)
		}
		pStart = tok.Start
		pEnd = tok.Cur
		return makeToken(DOT)
	}

	/* Number */
	if py_isdigit(c) {
		typ := scanNumber(tok, c)
		if typ == ERRORTOKEN {
			return makeToken(ERRORTOKEN)
		}
		pStart = tok.Start
		pEnd = tok.Cur
		return makeToken(typ)
	}

	/* f-string or t-string quote (reached after its prefix was scanned) */
	if rc := scanFStringStart(tok, token, c); rc != -1 {
		return rc
	}

	/* String */
	if rc := scanString(tok, token, c); rc != -1 {
		return rc
	}

	/* Line continuation */
	if c == '\\' {
		c = tok_continuation_line(tok)
		if c == -1 {
			return makeToken(ERRORTOKEN)
		}
		tok.ContLine = 1
		goto again /* Read next line */
	}

	return tok_scan_punctuation(tok, currentTok, token, c, makeToken)
}

func tok_scan_punctuation(tok *State, currentTok *Mode, token *Token, c int, makeToken func(int) int) int {
	pStart := -1
	pEnd := -1
	localMakeToken := func(tokenType int) int {
		if pStart == -1 && pEnd == -1 {
			pStart = tok.Start
			pEnd = tok.Cur
		}
		return _PyLexer_token_setup(tok, token, tokenType, pStart, pEnd)
	}
	if makeToken == nil {
		makeToken = localMakeToken
	}

	/* Punctuation character */
	isPunctuation := c == ':' || c == '}' || c == '!' || c == '{'
	if isPunctuation && INSIDE_FSTRING(tok) && INSIDE_FSTRING_EXPR(currentTok) {
		/* This code block gets executed before the curly_bracket_depth is incremented
		 * by the `{` case, so for ensuring that we are on the 0th level, we need
		 * to adjust it manually */
		cursor := currentTok.CurlyBracketDepth
		if c != '{' {
			cursor--
		}
		inFormatSpec := currentTok.InFormatSpec
		cursorInFormatWithDebug := cursor == 1 && (currentTok.InDebug != 0 || inFormatSpec != 0)
		cursorValid := cursor == 0 || cursorInFormatWithDebug
		if cursorValid && _PyLexer_update_ftstring_expr(tok, c) == 0 {
			return makeToken(ENDMARKER)
		}
		if cursorValid && c != '{' && set_ftstring_expr(tok, token, c) != 0 {
			return makeToken(ERRORTOKEN)
		}

		if c == ':' && cursor == currentTok.CurlyBracketExprStartDepth {
			currentTok.Kind = TOK_FSTRING_MODE
			currentTok.InFormatSpec = 1
			pStart = tok.Start
			pEnd = tok.Cur
			return _PyLexer_token_setup(tok, token, _PyToken_OneChar(c), pStart, pEnd)
		}
	}

	/* Check for two-character token */
	{
		c2 := tok_nextc(tok)
		currentToken := _PyToken_TwoChars(c, c2)
		if currentToken != OP {
			c3 := tok_nextc(tok)
			currentToken3 := _PyToken_ThreeChars(c, c2, c3)
			if currentToken3 != OP {
				currentToken = currentToken3
			} else {
				tok_backup(tok, c3)
			}
			pStart = tok.Start
			pEnd = tok.Cur
			return _PyLexer_token_setup(tok, token, currentToken, pStart, pEnd)
		}
		tok_backup(tok, c2)
	}

	/* Keep track of parentheses nesting level */
	switch c {
	case '(', '[', '{':
		if tok.Level >= MAXLEVEL {
			return makeToken(_PyTokenizer_syntaxerror(tok, "too many nested parentheses"))
		}
		tok.Parenstack[tok.Level] = byte(c)
		tok.Parenlinenostack[tok.Level] = tok.Lineno
		tok.Parencolstack[tok.Level] = tok.Start - tok.LineStart
		tok.Level++
		if INSIDE_FSTRING(tok) {
			currentTok.CurlyBracketDepth++
		}
	case ')', ']', '}':
		if INSIDE_FSTRING(tok) && currentTok.CurlyBracketDepth == 0 && c == '}' {
			return makeToken(_PyTokenizer_syntaxerror(tok,
				"%c-string: single '}' is not allowed", TOK_GET_STRING_PREFIX(tok)))
		}
		if tok.TokExtraTokens == 0 && tok.Level == 0 {
			return makeToken(_PyTokenizer_syntaxerror(tok, "unmatched '%c'", c))
		}
		if tok.Level > 0 {
			tok.Level--
			opening := int(tok.Parenstack[tok.Level])
			if tok.TokExtraTokens == 0 && !((opening == '(' && c == ')') ||
				(opening == '[' && c == ']') ||
				(opening == '{' && c == '}')) {
				/* If the opening bracket belongs to an f-string's expression
				   part and the closing bracket is arbitrary, report an
				   unmatched f-string bracket instead. */
				if INSIDE_FSTRING(tok) && opening == '{' {
					previousBracket := currentTok.CurlyBracketDepth - 1
					if previousBracket == currentTok.CurlyBracketExprStartDepth {
						return makeToken(_PyTokenizer_syntaxerror(tok,
							"%c-string: unmatched '%c'", TOK_GET_STRING_PREFIX(tok), c))
					}
				}
				if tok.Parenlinenostack[tok.Level] != tok.Lineno {
					return makeToken(_PyTokenizer_syntaxerror(tok,
						"closing parenthesis '%c' does not match "+
							"opening parenthesis '%c' on line %d",
						c, opening, tok.Parenlinenostack[tok.Level]))
				}
				return makeToken(_PyTokenizer_syntaxerror(tok,
					"closing parenthesis '%c' does not match "+
						"opening parenthesis '%c'",
					c, opening))
			}
		}

		if INSIDE_FSTRING(tok) {
			currentTok.CurlyBracketDepth--
			if currentTok.CurlyBracketDepth < 0 {
				return makeToken(_PyTokenizer_syntaxerror(tok, "%c-string: unmatched '%c'",
					TOK_GET_STRING_PREFIX(tok), c))
			}
			if c == '}' && currentTok.CurlyBracketDepth == currentTok.CurlyBracketExprStartDepth {
				currentTok.CurlyBracketExprStartDepth--
				currentTok.Kind = TOK_FSTRING_MODE
				currentTok.InFormatSpec = 0
				currentTok.InDebug = 0
			}
		}
	}

	if !pyunicode.IsPrintable(rune(c)) {
		return makeToken(_PyTokenizer_syntaxerror(tok, "invalid non-printable character U+%04X", c))
	}

	if c == '=' && INSIDE_FSTRING_EXPR_AT_TOP(currentTok) {
		currentTok.InDebug = 1
	}

	/* Punctuation character */
	pStart = tok.Start
	pEnd = tok.Cur
	return _PyLexer_token_setup(tok, token, _PyToken_OneChar(c), pStart, pEnd)
}

func tok_get_fstring_mode(tok *State, currentTok *Mode, token *Token) int {
	pStart := -1
	pEnd := -1
	endQuoteSize := 0
	unicodeEscape := 0
	makeToken := func(tokenType int) int {
		return _PyLexer_token_setup(tok, token, tokenType, pStart, pEnd)
	}

	tok.Start = tok.Cur
	tok.FirstLineno = tok.Lineno
	tok.StartingColOffset = tok.ColOffset

	// If we start with a bracket, we defer to the normal mode as there is nothing for us to tokenize
	// before it.
	startChar := tok_nextc(tok)
	if startChar == '{' {
		peek1 := tok_nextc(tok)
		tok_backup(tok, peek1)
		tok_backup(tok, startChar)
		if peek1 != '{' {
			currentTok.CurlyBracketExprStartDepth++
			if currentTok.CurlyBracketExprStartDepth >= MAX_EXPR_NESTING {
				return makeToken(_PyTokenizer_syntaxerror(tok,
					"%c-string: expressions nested too deeply", TOK_GET_STRING_PREFIX(tok)))
			}
			TOK_GET_MODE(tok).Kind = TOK_REGULAR_MODE
			return tok_get_normal_mode(tok, currentTok, token)
		}
	} else {
		tok_backup(tok, startChar)
	}

	// Check if we are at the end of the string
	for i := 0; i < currentTok.QuoteSize; i++ {
		quote := tok_nextc(tok)
		if quote != int(currentTok.Quote) {
			tok_backup(tok, quote)
			goto fStringMiddle
		}
	}

	if currentTok.LastExprBuffer != nil {
		currentTok.LastExprBuffer = nil
		currentTok.LastExprSize = 0
		currentTok.LastExprEnd = -1
	}

	pStart = tok.Start
	pEnd = tok.Cur
	tok.TokModeStackIndex--
	return makeToken(FTSTRING_END(currentTok))

fStringMiddle:

	// TODO: This is a bit of a hack, but it works for now.
	tok.MultiLineStart = tok.LineStart
	for endQuoteSize != currentTok.QuoteSize {
		c := tok_nextc(tok)
		if tok.Done == E_ERROR || tok.Done == E_DECODE {
			return makeToken(ERRORTOKEN)
		}
		inFormatSpec := currentTok.InFormatSpec != 0 && INSIDE_FSTRING_EXPR(currentTok)

		if c == EOF || (currentTok.QuoteSize == 1 && c == '\n') {
			if tok.DecodingErred != 0 {
				return makeToken(ERRORTOKEN)
			}

			// If we are in a format spec and we found a newline,
			// it means that the format spec ends here and we should
			// return to the regular mode.
			if inFormatSpec && c == '\n' {
				if currentTok.QuoteSize == 1 {
					return makeToken(
						_PyTokenizer_syntaxerror(
							tok,
							"%c-string: newlines are not allowed in format specifiers for single quoted %c-strings",
							TOK_GET_STRING_PREFIX(tok), TOK_GET_STRING_PREFIX(tok),
						),
					)
				}
				tok_backup(tok, c)
				TOK_GET_MODE(tok).Kind = TOK_REGULAR_MODE
				currentTok.InFormatSpec = 0
				pStart = tok.Start
				pEnd = tok.Cur
				return makeToken(FTSTRING_MIDDLE(currentTok))
			}

			// shift the tok_state's location into
			// the start of string, and report the error
			// from the initial quote character
			tok.Cur = currentTok.Start
			tok.Cur++
			tok.LineStart = currentTok.MultiLineStart
			start := tok.Lineno

			theCurrentTok := TOK_GET_MODE(tok)
			tok.Lineno = theCurrentTok.FirstLine

			if currentTok.QuoteSize == 3 {
				_PyTokenizer_syntaxerror(tok,
					"unterminated triple-quoted %c-string literal"+
						" (detected at line %d)",
					TOK_GET_STRING_PREFIX(tok), start)
				if c != '\n' {
					tok.Done = E_EOFS
				}
				return makeToken(ERRORTOKEN)
			}
			return makeToken(_PyTokenizer_syntaxerror(tok,
				"unterminated %c-string literal (detected at"+
					" line %d)", TOK_GET_STRING_PREFIX(tok), start))
		}

		if c == int(currentTok.Quote) {
			endQuoteSize += 1
			continue
		}
		endQuoteSize = 0

		if c == '{' {
			if _PyLexer_update_ftstring_expr(tok, c) == 0 {
				return makeToken(ENDMARKER)
			}
			peek := tok_nextc(tok)
			if peek != '{' || inFormatSpec {
				tok_backup(tok, peek)
				tok_backup(tok, c)
				currentTok.CurlyBracketExprStartDepth++
				if currentTok.CurlyBracketExprStartDepth >= MAX_EXPR_NESTING {
					return makeToken(_PyTokenizer_syntaxerror(tok,
						"%c-string: expressions nested too deeply", TOK_GET_STRING_PREFIX(tok)))
				}
				TOK_GET_MODE(tok).Kind = TOK_REGULAR_MODE
				currentTok.InFormatSpec = 0
				pStart = tok.Start
				pEnd = tok.Cur
			} else {
				pStart = tok.Start
				pEnd = tok.Cur - 1
			}
			return makeToken(FTSTRING_MIDDLE(currentTok))
		} else if c == '}' {
			if unicodeEscape != 0 {
				pStart = tok.Start
				pEnd = tok.Cur
				return makeToken(FTSTRING_MIDDLE(currentTok))
			}
			peek := tok_nextc(tok)

			// The tokenizer can only be in the format spec if we have already completed the expression
			// scanning and we are not at the top level of the bracket stack.
			cursor := currentTok.CurlyBracketDepth
			if peek == '}' && !inFormatSpec && cursor == 0 {
				pStart = tok.Start
				pEnd = tok.Cur - 1
			} else {
				tok_backup(tok, peek)
				tok_backup(tok, c)
				TOK_GET_MODE(tok).Kind = TOK_REGULAR_MODE
				currentTok.InFormatSpec = 0
				pStart = tok.Start
				pEnd = tok.Cur
			}
			return makeToken(FTSTRING_MIDDLE(currentTok))
		} else if c == '\\' {
			peek := tok_nextc(tok)
			if peek == '\r' {
				peek = tok_nextc(tok)
			}
			// Special case when the backslash is right before a curly
			// brace. We have to restore and return the control back
			// to the loop for the next iteration.
			if peek == '{' || peek == '}' {
				if currentTok.Raw == 0 {
					if _PyTokenizer_warn_invalid_escape_sequence(tok, peek) != 0 {
						return makeToken(ERRORTOKEN)
					}
				}
				tok_backup(tok, peek)
				continue
			}

			if currentTok.Raw == 0 {
				if peek == 'N' {
					/* Handle named unicode escapes (\N{BULLET}) */
					peek = tok_nextc(tok)
					if peek == '{' {
						unicodeEscape = 1
					} else {
						tok_backup(tok, peek)
					}
				}
			} /* else {
			   skip the escaped character
			}*/
		}
	}

	// Backup the f-string quotes to emit a final FSTRING_MIDDLE and
	// add the quotes to the FSTRING_END in the next tokenizer iteration.
	for i := 0; i < currentTok.QuoteSize; i++ {
		tok_backup(tok, int(currentTok.Quote))
	}
	pStart = tok.Start
	pEnd = tok.Cur
	return makeToken(FTSTRING_MIDDLE(currentTok))
}

func tok_get(tok *State, token *Token) int {
	currentTok := TOK_GET_MODE(tok)
	if currentTok.Kind == TOK_REGULAR_MODE {
		return tok_get_normal_mode(tok, currentTok, token)
	}
	return tok_get_fstring_mode(tok, currentTok, token)
}

func _PyTokenizer_Get(tok *State, token *Token) int {
	result := tok_get(tok, token)
	if tok.DecodingErred != 0 {
		result = ERRORTOKEN
		tok.Done = E_DECODE
	}
	return result
}

// Get is _PyTokenizer_Get.
func (tok *State) Get(t *Token) int {
	return _PyTokenizer_Get(tok, t)
}

// utf8.Valid is referenced here only to keep this translation's strict UTF-8
// behavior aligned with the helpers during development; do not remove the
// import while scanIdentifier operates on runes.
var _ = utf8.Valid
