// Translates Python/Python-tokenize.c from CPython 3.15.3.
package tokenizer

import (
	"io"

	"github.com/i2y/orochi/internal/pyerr"
)

// IterToken is the Go representation of one item produced by
// _tokenize.TokenizerIter: (type, string, (srow, scol), (erow, ecol), line).
type IterToken struct {
	Type   int
	String string
	SRow   int
	SCol   int
	ERow   int
	ECol   int
	Line   string
}

// Iter translates tokenizeriterobject.
type Iter struct {
	Tok  *State
	Done int

	/* Needed to cache line for performance */
	LastLine          string
	LastLineno        int
	LastEndLineno     int
	ByteColOffsetDiff int
}

// NewIter translates tokenizeriter_new. encoding is optional; when omitted
// or empty it is C's NULL, meaning that readline returns a Python str as
// UTF-8 bytes. A non-empty encoding means that readline returns bytes in
// that encoding, as in _tokenize.TokenizerIter.
func NewIter(readline ReadlineFunc, extraTokens bool, encoding ...string) *Iter {
	enc := ""
	if len(encoding) != 0 {
		enc = encoding[0]
	}
	it := &Iter{}
	it.Tok = _PyTokenizer_FromReadline(readline, enc, 1, 1)
	it.Tok.Filename = "<string>"
	it.Tok.FilenameSet = true
	if extraTokens {
		it.Tok.TokExtraTokens = 1
	}
	it.Done = 0
	it.LastLine = ""
	it.ByteColOffsetDiff = 0
	it.LastLineno = 0
	it.LastEndLineno = 0
	return it
}

func syntaxException(typ, msg, filename string, lineno, offset int, text *string, endLineno, endOffset int, endLinenoSet, endOffsetSet bool) *pyerr.Exception {
	return &pyerr.Exception{
		Type:         typ,
		Msg:          msg,
		Located:      true,
		Filename:     filename,
		Lineno:       lineno,
		Offset:       offset,
		Text:         text,
		EndLineno:    endLineno,
		EndOffset:    endOffset,
		EndLinenoSet: endLinenoSet,
		EndOffsetSet: endOffsetSet,
	}
}

func (it *Iter) _tokenizer_error() *pyerr.Exception {
	if it.Tok.Err != nil {
		return it.Tok.Err
	}

	msg := ""
	errtype := "SyntaxError"
	tok := it.Tok
	switch tok.Done {
	case E_TOKEN:
		msg = "invalid token"
	case E_EOF:
		offset := 0
		if tok.BufPos >= 0 && tok.Inp >= tok.BufPos {
			offset = tok.Inp - tok.BufPos
		}
		return syntaxException("SyntaxError", "unexpected EOF in multi-line statement",
			tok.Filename, tok.Lineno, offset, nil, tok.Lineno, 0, true, false)
	case E_DEDENT:
		msg = "unindent does not match any outer indentation level"
		errtype = "IndentationError"
	case E_INTR:
		return &pyerr.Exception{Type: "KeyboardInterrupt"}
	case E_NOMEM:
		return &pyerr.Exception{Type: "MemoryError"}
	case E_TABSPACE:
		errtype = "TabError"
		msg = "inconsistent use of tabs and spaces in indentation"
	case E_TOODEEP:
		errtype = "IndentationError"
		msg = "too many levels of indentation"
	case E_LINECONT:
		msg = "unexpected character after line continuation character"
	default:
		msg = "unknown tokenization error"
	}

	size := 0
	if tok.BufPos >= 0 && tok.Inp >= tok.BufPos {
		size = tok.Inp - tok.BufPos
	}
	if size > 0 {
		size-- // Remove the newline character from the end of the line
	}
	lineBytes := []byte(nil)
	if tok.BufPos >= 0 && size >= 0 && tok.BufPos+size <= len(tok.Buf) {
		lineBytes = tok.Buf[tok.BufPos : tok.BufPos+size]
	}
	errorLine, _ := decodeUTF8Replace(lineBytes)

	offset := _PyPegen_byte_offset_to_character_offset(errorLine, size+1)
	if offset == -1 {
		offset = 0
	}
	return syntaxException(errtype, msg, tok.Filename, tok.Lineno, offset,
		&errorLine, 0, 0, false, false)
}

func (it *Iter) _get_current_line(lineStart, size int, lineChanged *int) string {
	if lineStart < 0 {
		lineStart = 0
	}
	if lineStart > len(it.Tok.Buf) {
		lineStart = len(it.Tok.Buf)
	}
	if lineStart+size > len(it.Tok.Buf) {
		size = len(it.Tok.Buf) - lineStart
	}
	if size < 0 {
		size = 0
	}
	var line string
	if it.Tok.Lineno != it.LastLineno {
		// Line has changed since last token, so we fetch the new line and cache it
		// in the iter object.
		line, _ = decodeUTF8Replace(it.Tok.Buf[lineStart : lineStart+size])
		it.LastLine = line
		it.ByteColOffsetDiff = 0
	} else {
		line = it.LastLine
		*lineChanged = 0
	}
	return line
}

func _PyPegen_byte_offset_to_character_offset_line(line string, colOffset, endColOffset int) int {
	data := append([]byte(line), 0)
	length := 0
	for colOffset < endColOffset {
		if colOffset < 0 || colOffset >= len(data) {
			return -1
		}
		ch := data[colOffset]
		if ch < 0x80 {
			colOffset += 1
		} else if (ch & 0xe0) == 0xc0 {
			colOffset += 2
		} else if (ch & 0xf0) == 0xe0 {
			colOffset += 3
		} else if (ch & 0xf8) == 0xf0 {
			colOffset += 4
		} else {
			return -1
		}
		length++
	}
	return length
}

func _PyPegen_byte_offset_to_character_offset_raw(str []byte, colOffset int) int {
	length := cstringLenBytes(str)
	if colOffset > length+1 {
		colOffset = length + 1
	}
	if colOffset < 0 {
		return -1
	}
	if colOffset > len(str) {
		colOffset = len(str)
	}
	_, size := decodeUTF8Replace(str[:colOffset])
	return size
}

func _PyPegen_byte_offset_to_character_offset(line string, colOffset int) int {
	// PyUnicode_AsUTF8 includes a terminating NUL byte, and the C helper can
	// count that terminator when colOffset is size+1 (as it is for several
	// tokenizer errors).
	data := append([]byte(line), 0)
	return _PyPegen_byte_offset_to_character_offset_raw(data, colOffset)
}

func (it *Iter) _get_col_offsets(token Token, lineStart int, line string, lineChanged int,
	lineno, endLineno int, colOffset, endColOffset *int) {
	byteOffset := -1
	if token.Start != -1 && token.Start >= lineStart {
		byteOffset = token.Start - lineStart
		if lineChanged != 0 {
			*colOffset = _PyPegen_byte_offset_to_character_offset_line(line, 0, byteOffset)
			it.ByteColOffsetDiff = byteOffset - *colOffset
		} else {
			*colOffset = byteOffset - it.ByteColOffsetDiff
		}
	}

	if token.End != -1 && token.End >= it.Tok.LineStart {
		endByteOffset := token.End - it.Tok.LineStart
		if lineno == endLineno {
			// If the whole token is at the same line, use token.start's byte
			// offset rather than rescanning the line.
			tokenColOffset := _PyPegen_byte_offset_to_character_offset_line(line, byteOffset, endByteOffset)
			*endColOffset = *colOffset + tokenColOffset
			it.ByteColOffsetDiff += token.End - token.Start - tokenColOffset
		} else {
			start := it.Tok.LineStart
			if start < 0 {
				start = 0
			}
			if start > len(it.Tok.Buf) {
				start = len(it.Tok.Buf)
			}
			*endColOffset = _PyPegen_byte_offset_to_character_offset_raw(it.Tok.Buf[start:], endByteOffset)
			it.ByteColOffsetDiff += endByteOffset - *endColOffset
		}
	}
	it.LastLineno = lineno
	it.LastEndLineno = endLineno
}

// Next translates tokenizeriter_next. It returns io.EOF for StopIteration and
// a *pyerr.Exception for a Python exception.
func (it *Iter) Next() (IterToken, error) {
	var out IterToken
	var token Token
	_PyToken_Init(&token)

	typ := _PyTokenizer_Get(it.Tok, &token)
	if typ == ERRORTOKEN {
		if it.Tok.Err != nil {
			return out, it.Tok.Err
		}
		return out, it._tokenizer_error()
	}
	if it.Done != 0 || typ == ERRORTOKEN {
		it.Done = 1
		return out, io.EOF
	}
	// With no input lines at all, the first readline underflow leaves the
	// tokenizer at line zero. In the non-extra token mode CPython reports
	// StopIteration immediately in this case instead of yielding ENDMARKER.
	if typ == ENDMARKER && it.Tok.TokExtraTokens == 0 && it.Tok.Lineno == 0 {
		it.Done = 1
		return out, io.EOF
	}

	str := ""
	if token.Start != -1 && token.End != -1 && token.End >= token.Start &&
		token.Start >= 0 && token.End <= len(it.Tok.Buf) {
		str = string(it.Tok.Buf[token.Start:token.End])
	}

	isTrailingToken := 0
	if typ == ENDMARKER || (typ == DEDENT && it.Tok.Done == E_EOF) {
		isTrailingToken = 1
	}

	lineStart := it.Tok.LineStart
	if ISSTRINGLIT(typ) {
		lineStart = it.Tok.MultiLineStart
	}
	var line string
	lineChanged := 1
	if it.Tok.TokExtraTokens != 0 && isTrailingToken != 0 {
		line = ""
	} else {
		size := it.Tok.Inp - lineStart
		if size >= 1 && it.Tok.ImplicitNewline != 0 {
			size -= 1
		}
		line = it._get_current_line(lineStart, size, &lineChanged)
	}

	lineno := it.Tok.Lineno
	if ISSTRINGLIT(typ) {
		lineno = it.Tok.FirstLineno
	}
	endLineno := it.Tok.Lineno
	colOffset := -1
	endColOffset := -1
	it._get_col_offsets(token, lineStart, line, lineChanged,
		lineno, endLineno, &colOffset, &endColOffset)

	if it.Tok.TokExtraTokens != 0 {
		if isTrailingToken != 0 {
			lineno = lineno + 1
			endLineno = lineno
			colOffset = 0
			endColOffset = 0
		}
		// Necessary adjustments to match the original Python tokenize
		// implementation
		if typ > DEDENT && typ < OP {
			typ = OP
		} else if typ == NEWLINE {
			if it.Tok.ImplicitNewline == 0 {
				if byteAt0(it.Tok.Buf, it.Tok.Start) == '\r' {
					str = "\r\n"
				} else {
					str = "\n"
				}
			}
			endColOffset++
		} else if typ == NL {
			if it.Tok.ImplicitNewline != 0 {
				str = ""
			}
		}
	}

	out = IterToken{
		Type:   typ,
		String: str,
		SRow:   lineno,
		SCol:   colOffset,
		ERow:   endLineno,
		ECol:   endColOffset,
		Line:   line,
	}
	if typ == ENDMARKER {
		it.Done = 1
	}
	return out, nil
}
