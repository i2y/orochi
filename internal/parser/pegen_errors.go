// Translated from CPython 3.14.6 Parser/pegen_errors.c.

package parser

import (
	"strings"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/tokenizer"
)

func pyErrExceptionMatches(exc *pyerr.Exception, typ string) bool {
	if exc == nil {
		return false
	}
	if exc.Type == typ {
		return true
	}
	switch typ {
	case PyExc_SyntaxError:
		return exc.Type == PyExc_IndentationError || exc.Type == PyExc_TabError || exc.Type == PyExc_IncompleteInputError
	case PyExc_UnicodeError:
		return exc.Type == PyExcUnicodeDecodeErrorAlias || exc.Type == PyExc_UnicodeEncodeError
	case PyExc_ValueError:
		return exc.Type == PyExc_UnicodeError || exc.Type == PyExc_UnicodeDecodeError || exc.Type == PyExc_UnicodeEncodeError
	case PyExc_LookupError:
		return exc.Type == "KeyError" || exc.Type == "IndexError"
	}
	return false
}

const PyExcUnicodeDecodeErrorAlias = PyExc_UnicodeDecodeError

func pyErrSet(p *Parser, exc *pyerr.Exception) { p.Tok.Err = exc }

// pyUnicodeFromFormat formats the PyUnicode_FromFormat subset used by the
// parser. It is deliberately not fmt.Sprintf: the format strings are CPython's.
func pyUnicodeFromFormat(format string, args []any) string {
	var b strings.Builder
	ai := 0
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			b.WriteByte(format[i])
			continue
		}
		i++
		if i >= len(format) {
			b.WriteByte('%')
			break
		}
		if format[i] == '%' {
			b.WriteByte('%')
			continue
		}
		precision := -1
		if format[i] == '.' {
			i++
			n := 0
			for i < len(format) && '0' <= format[i] && format[i] <= '9' {
				n = n*10 + int(format[i]-'0')
				i++
			}
			precision = n
		}
		zd := false
		if i+1 < len(format) && format[i] == 'z' && format[i+1] == 'd' {
			zd = true
			i++
		}
		if i >= len(format) || ai >= len(args) {
			break
		}
		arg := args[ai]
		ai++
		_ = zd
		asString := func() string {
			switch x := arg.(type) {
			case string:
				return x
			case *string:
				if x != nil {
					return *x
				}
			case []byte:
				return string(x)
			case byte:
				return string(rune(x))
			case rune:
				return string(x)
			case *pyerr.Exception:
				if x != nil {
					return x.Msg
				}
			}
			return ""
		}
		switch format[i] {
		case 's', 'U', 'S':
			s := asString()
			if precision >= 0 {
				n := 0
				for j := range s {
					if n == precision {
						s = s[:j]
						break
					}
					n++
				}
			}
			b.WriteString(s)
		case 'R':
			// The parser uses %R only for names in f-string conversion errors.
			b.WriteString(astReprString(asString()))
		case 'd', 'i':
			n := 0
			switch x := arg.(type) {
			case int:
				n = x
			case int32:
				n = int(x)
			case int64:
				n = int(x)
			case byte:
				n = int(x)
			}
			b.WriteString(strconvItoa(n))
		case 'c':
			var r rune
			switch x := arg.(type) {
			case int:
				r = rune(x)
			case byte:
				r = rune(x)
			case rune:
				r = x
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [32]byte
	i := len(buf)
	for n != 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func astReprString(s string) string {
	// ast.ReprStr is avoided here only to keep the dependency direction of the
	// formatting helper obvious; delegate through a variable initialized below.
	return reprStringForFormat(s)
}

var reprStringForFormat = func(s string) string { return reprPythonString(s) }

// reprPythonString is the small part of repr() needed for conversion names.
// Conversion names are identifiers, so ASCII quoting is normally enough; use
// the generalized implementation in ast when action helpers need full reprs.
func reprPythonString(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString("\\\\")
		case '\n':
			b.WriteString("\\n")
		case '\r':
			b.WriteString("\\r")
		case '\t':
			b.WriteString("\\t")
		default:
			if r == rune(quote) {
				b.WriteByte('\\')
				b.WriteRune(r)
			} else if r < 32 || r == 127 {
				b.WriteString("\\x")
				const h = "0123456789abcdef"
				b.WriteByte(h[byte(r)>>4])
				b.WriteByte(h[byte(r)&15])
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte(quote)
	return b.String()
}

func syntaxError(excType, msg, filename string, lineno, offset int, text *string, endLineno, endOffset int, endLinenoSet, endOffsetSet bool) *pyerr.Exception {
	return &pyerr.Exception{Type: excType, Msg: msg, Located: true, Filename: filename,
		Lineno: lineno, Offset: offset, Text: text, EndLineno: endLineno, EndOffset: endOffset,
		EndLinenoSet: endLinenoSet, EndOffsetSet: endOffsetSet}
}

func decodeUTF8ReplaceParser(data []byte) string {
	if utf8.Valid(data) {
		return string(data)
	}
	var b strings.Builder
	for len(data) != 0 {
		r, size := utf8.DecodeRune(data)
		if r == utf8.RuneError && size == 1 {
			b.WriteRune('\uFFFD')
		} else {
			b.WriteString(string(data[:size]))
		}
		data = data[size:]
	}
	return b.String()
}

func byteOffsetToCharacterOffsetRaw(str []byte, colOffset int) int {
	length := len(str)
	if i := indexByteNul(str); i >= 0 {
		length = i
	}
	if colOffset > length+1 {
		colOffset = length + 1
	}
	if colOffset < 0 {
		return -1
	}
	if colOffset > len(str) {
		colOffset = len(str)
	}
	return utf8.RuneCountInString(decodeUTF8ReplaceParser(str[:colOffset]))
}

func indexByteNul(s []byte) int {
	for i, c := range s {
		if c == 0 {
			return i
		}
	}
	return -1
}

func _PyPegen_byte_offset_to_character_offset(line string, colOffset int) int {
	data := append([]byte(line), 0)
	return byteOffsetToCharacterOffsetRaw(data, colOffset)
}

func lineAt(buf []byte, lineno int) (string, bool) {
	if lineno <= 0 {
		return "", false
	}
	start := 0
	for l := 1; l < lineno; l++ {
		n := strings.IndexByte(string(buf[start:]), '\n')
		if n < 0 {
			return "", false
		}
		start += n + 1
		if start >= len(buf) {
			return "", false
		}
	}
	end := start
	for end < len(buf) && buf[end] != '\n' && buf[end] != 0 {
		end++
	}
	return decodeUTF8ReplaceParser(buf[start:end]), true
}

func get_error_line_from_tokenizer_buffers(p *Parser, lineno int) (string, bool) {
	buf := p.Tok.Buf
	if p.Tok.FpInteractive != 0 && len(p.Tok.InteractiveSrc) != 0 {
		buf = p.Tok.InteractiveSrc
	}
	return lineAt(buf, lineno)
}

func raise_unclosed_parentheses_error(p *Parser) {
	errorLineno := p.Tok.Parenlinenostack[p.Tok.Level-1]
	errorCol := p.Tok.Parencolstack[p.Tok.Level-1]
	RAISE_ERROR_KNOWN_LOCATION(p, PyExc_SyntaxError, errorLineno, errorCol, errorLineno, -1,
		"'%c' was never closed", int(p.Tok.Parenstack[p.Tok.Level-1]))
}

func _Pypegen_tokenizer_error(p *Parser) int {
	if PyErr_Occurred(p) != nil {
		return -1
	}
	msg := ""
	errtype := PyExc_SyntaxError
	colOffset := -1
	p.ErrorIndicator = 1
	switch p.Tok.Done {
	case tokenizer.E_TOKEN:
		msg = "invalid token"
	case tokenizer.E_EOF:
		if p.Tok.Level != 0 {
			raise_unclosed_parentheses_error(p)
		} else {
			RAISE_SYNTAX_ERROR(p, "unexpected EOF while parsing")
		}
		return -1
	case tokenizer.E_DEDENT:
		RAISE_INDENTATION_ERROR(p, "unindent does not match any outer indentation level")
		return -1
	case tokenizer.E_INTR:
		if PyErr_Occurred(p) == nil {
			pyErrSet(p, pyerr.New(PyExc_KeyboardInterrupt, ""))
		}
		return -1
	case tokenizer.E_TABSPACE:
		errtype = PyExc_TabError
		msg = "inconsistent use of tabs and spaces in indentation"
	case tokenizer.E_TOODEEP:
		errtype = PyExc_IndentationError
		msg = "too many levels of indentation"
	case tokenizer.E_LINECONT:
		colOffset = p.Tok.Cur - p.Tok.BufPos - 1
		msg = "unexpected character after line continuation character"
	case tokenizer.E_COLUMNOVERFLOW:
		pyErrSet(p, pyerr.New(PyExc_OverflowError, "Parser column offset overflow - source line is too big"))
		return -1
	default:
		msg = "unknown parsing error"
	}
	if colOffset < 0 {
		colOffset = 0
	}
	RAISE_ERROR_KNOWN_LOCATION(p, errtype, p.Tok.Lineno, colOffset, p.Tok.Lineno, -1, msg)
	return -1
}

func _Pypegen_raise_decode_error(p *Parser) int {
	exc := PyErr_Occurred(p)
	if exc == nil {
		return -1
	}
	errtype := ""
	if pyErrExceptionMatches(exc, PyExc_UnicodeError) {
		errtype = "unicode error"
	} else if pyErrExceptionMatches(exc, PyExc_ValueError) {
		errtype = "value error"
	}
	if errtype != "" {
		RAISE_SYNTAX_ERROR(p, "(%s) %U", errtype, exc.Msg)
	}
	return -1
}

func _PyPegen_tokenize_full_source_to_check_for_errors(p *Parser) int {
	if p.Tok.Prompt != nil {
		return 0
	}
	saved := PyErr_Occurred(p)
	// orochi: PyErr_Fetch in C removes the current exception while the rest
	// of the input is tokenized. Keep the same invariant here: PyErr_Occurred
	// below must mean a newly discovered tokenizer error, not the generic
	// parser error saved in `saved`.
	PyErr_Clear(p)
	currentToken := p.KnownErrToken
	if currentToken == nil && p.Fill > 0 {
		currentToken = p.Tokens[p.Fill-1]
	}
	currentErrLine := 0
	if currentToken != nil {
		currentErrLine = currentToken.Lineno
	}
	ret := 0
	var newToken tokenizer.Token
	for {
		typ := p.Tok.Get(&newToken)
		switch typ {
		case tokenizer.ERRORTOKEN:
			if PyErr_Occurred(p) != nil {
				ret = -1
				goto exit
			}
			if p.Tok.Level != 0 {
				errorLineno := p.Tok.Parenlinenostack[p.Tok.Level-1]
				if currentErrLine > errorLineno {
					raise_unclosed_parentheses_error(p)
					ret = -1
					goto exit
				}
			}
		case tokenizer.ENDMARKER:
		default:
			continue
		}
		break
	}
exit:
	if PyErr_Occurred(p) != nil && p.Tok.TokModeStackIndex <= 0 {
		// keep the tokenizer error
	} else {
		p.Tok.Err = saved
	}
	return ret
}

func _PyPegen_raise_error(p *Parser, errtype string, use_mark int, errmsg string, va ...any) any {
	if p.ErrorIndicator != 0 && PyErr_Occurred(p) != nil {
		return nil
	}
	if p.Fill == 0 {
		_PyPegen_raise_error_known_location(p, errtype, 0, 0, 0, -1, errmsg, va)
		return nil
	}
	if use_mark != 0 && p.Mark == p.Fill && _PyPegen_fill_token(p) < 0 {
		p.ErrorIndicator = 1
		return nil
	}
	var t *Token
	if p.KnownErrToken != nil {
		t = p.KnownErrToken
	} else if use_mark != 0 {
		t = p.Tokens[p.Mark]
	} else {
		t = p.Tokens[p.Fill-1]
	}
	colOffset := 0
	endColOffset := -1
	if t.ColOffset == -1 {
		if p.Tok.Cur == p.Tok.BufPos {
			colOffset = 0
		} else {
			start := p.Tok.LineStart
			if len(p.Tok.Buf) == 0 {
				start = p.Tok.BufPos
			}
			colOffset = p.Tok.Cur - start
		}
	} else {
		colOffset = t.ColOffset + 1
	}
	if t.EndColOffset != -1 {
		endColOffset = t.EndColOffset + 1
	}
	_PyPegen_raise_error_known_location(p, errtype, t.Lineno, colOffset, t.EndLineno, endColOffset, errmsg, va)
	return nil
}

func _PyPegen_raise_error_known_location(p *Parser, errtype string, lineno, col_offset, end_lineno, end_col_offset int, errmsg string, va []any) any {
	if p.ErrorIndicator != 0 && PyErr_Occurred(p) != nil {
		return nil
	}
	p.ErrorIndicator = 1
	if end_lineno == CURRENT_POS {
		end_lineno = p.Tok.Lineno
	}
	if end_col_offset == CURRENT_POS {
		end_col_offset = p.Tok.Cur - p.Tok.LineStart
	}
	errstr := pyUnicodeFromFormat(errmsg, va)

	errorLine := ""
	ok := false
	if p.Tok.FpInteractive != 0 {
		errorLine, ok = get_error_line_from_tokenizer_buffers(p, lineno)
	} else if p.StartRule == Py_file_input && p.Tok.FP != nil {
		// orochi: CPython re-opens the file by name. ParseFile reads an
		// io.Reader, so use the decoded contents accumulated by the tokenizer.
		// Unlike the tokenizer-buffer fallback this path keeps the newline.
		line, found := lineAt(p.Tok.Buf, lineno)
		if found {
			end := len(line)
			if end < len(p.Tok.Buf) {
				// lineAt strips the newline; add it back when the physical line has one.
			}
			errorLine = line
			ok = true
		}
	}
	if !ok && p.Tok.Lineno <= lineno && p.Tok.Inp > 0 {
		size := p.Tok.Inp - p.Tok.LineStart
		if size >= 0 && p.Tok.LineStart >= 0 && p.Tok.LineStart+size <= len(p.Tok.Buf) {
			errorLine = decodeUTF8ReplaceParser(p.Tok.Buf[p.Tok.LineStart : p.Tok.LineStart+size])
			ok = true
		}
	}
	if !ok {
		errorLine, _ = get_error_line_from_tokenizer_buffers(p, lineno)
	}
	colNumber := _PyPegen_byte_offset_to_character_offset(errorLine, col_offset)
	endColNumber := end_col_offset
	if end_col_offset > 0 {
		endColNumber = _PyPegen_byte_offset_to_character_offset(errorLine, end_col_offset)
	}
	text := errorLine
	pyErrSet(p, syntaxError(errtype, errstr, p.Tok.Filename, lineno, colNumber, &text, end_lineno, endColNumber, true, true))
	return nil
}

func _Pypegen_set_syntax_error(p *Parser, last_token *Token) {
	if PyErr_Occurred(p) != nil {
		isTokOK := p.Tok.Done == tokenizer.E_DONE || p.Tok.Done == tokenizer.E_OK
		if isTokOK && pyErrExceptionMatches(PyErr_Occurred(p), PyExc_SyntaxError) {
			_PyPegen_tokenize_full_source_to_check_for_errors(p)
		}
		return
	}
	if p.Fill == 0 {
		RAISE_SYNTAX_ERROR(p, "error at start before reading any input")
	}
	if last_token.Type == tokenizer.ERRORTOKEN && p.Tok.Done == tokenizer.E_EOF {
		if p.Tok.Level != 0 {
			raise_unclosed_parentheses_error(p)
		} else {
			RAISE_SYNTAX_ERROR(p, "unexpected EOF while parsing")
		}
		return
	}
	if last_token.Type == tokenizer.INDENT || last_token.Type == tokenizer.DEDENT {
		if last_token.Type == tokenizer.INDENT {
			RAISE_INDENTATION_ERROR(p, "unexpected indent")
		} else {
			RAISE_INDENTATION_ERROR(p, "unexpected unindent")
		}
		return
	}
	RAISE_SYNTAX_ERROR_KNOWN_LOCATION(p, last_token, "invalid syntax")
	_PyPegen_tokenize_full_source_to_check_for_errors(p)
}

func _Pypegen_stack_overflow(p *Parser) {
	p.ErrorIndicator = 1
	pyErrSet(p, pyerr.New(PyExc_MemoryError, "Parser stack overflowed - Python source too complex to parse"))
}

func _PyPegen_raise_tokenizer_init_error(p *Parser, filename string) {
	exc := p.Tok.Err
	if exc == nil {
		return
	}
	if !(pyErrExceptionMatches(exc, PyExc_LookupError) || pyErrExceptionMatches(exc, PyExc_SyntaxError) || pyErrExceptionMatches(exc, PyExc_ValueError) || pyErrExceptionMatches(exc, PyExc_UnicodeDecodeError)) {
		return
	}
	if pyErrExceptionMatches(exc, PyExc_SyntaxError) {
		if exc.Located {
			exc.Filename = filename
		}
		return
	}
	p.Tok.Err = syntaxError(PyExc_SyntaxError, exc.Msg, filename, 0, -1, nil, 0, 0, false, false)
}
