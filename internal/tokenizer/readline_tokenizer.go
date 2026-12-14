// Translates Parser/tokenizer/readline_tokenizer.c from CPython 3.14.6.
package tokenizer

import (
	"io"

	"github.com/i2y/orochi/internal/pyerr"
)

const BUFSIZ = 8192

func errorString(typ, msg string) *pyerr.Exception {
	return &pyerr.Exception{Type: typ, Msg: msg}
}

func tok_readline_string(tok *State) int {
	rawLine, err := tok.Readline()
	if err != nil {
		if err == io.EOF {
			return 1
		}
		if exc, ok := err.(*pyerr.Exception); ok {
			tok.Err = exc
		} else {
			// orochi: a Python readline can raise any exception object. A Go
			// error carries no Python type, so preserve its text as TypeError.
			tok.Err = errorString("TypeError", err.Error())
		}
		_PyTokenizer_error_ret(tok)
		return 0
	}

	var line []byte
	if tok.Encoding != "" {
		decoded, exc := decodeBytesWithErrors(tok, tok.Encoding, rawLine, "replace", true)
		if exc != nil {
			tok.Err = exc
			_PyTokenizer_error_ret(tok)
			return 0
		}
		line = []byte(decoded)
	} else {
		line = rawLine
	}
	buflen := len(line)

	// Make room for the null terminator *and* potentially
	// an extra newline character that we may need to artificially add.
	bufferSize := buflen + 2
	if _PyLexer_tok_reserve_buf(tok, bufferSize) == 0 {
		return 0
	}
	copy(tok.Buf[tok.Inp:], line)
	tok.Inp += buflen
	tok.Buf[tok.Inp] = 0

	tok.LineStart = tok.Cur
	return 1
}

func tok_underflow_readline(tok *State) int {
	if tok.Start == -1 && !INSIDE_FSTRING(tok) {
		tok.Cur = tok.BufPos
		tok.Inp = tok.BufPos
	}
	if tok_readline_string(tok) == 0 {
		return 0
	}
	if tok.Inp == tok.Cur {
		tok.Done = E_EOF
		return 0
	}
	tok.ImplicitNewline = 0
	if tok.Buf[tok.Inp-1] != '\n' {
		/* Last line does not end in \n, fake one */
		tok.Buf[tok.Inp] = '\n'
		tok.Inp++
		tok.Buf[tok.Inp] = 0
		tok.ImplicitNewline = 1
	}

	if tok.TokModeStackIndex != 0 && _PyLexer_update_ftstring_expr(tok, 0) == 0 {
		return 0
	}

	ADVANCE_LINENO(tok)
	/* The default encoding is UTF-8, so make sure we don't have any
	   non-UTF-8 sequences in it. */
	if tok.Encoding == "" && !_PyTokenizer_ensure_utf8(tok.Cur, tok, tok.Lineno) {
		_PyTokenizer_error_ret(tok)
		return 0
	}
	if tok.Done == E_OK {
		return 1
	}
	return 0
}

func _PyTokenizer_FromReadline(readline ReadlineFunc, enc string, execInput, preserveCRLF int) *State {
	tok := _PyTokenizer_tok_new()
	tok.Buf = make([]byte, BUFSIZ)
	tok.BufPos = 0
	tok.Cur = 0
	tok.Inp = 0
	tok.End = BUFSIZ
	tok.FP = nil
	if enc != "" {
		tok.Encoding = enc
	}
	tok.DecodingState = STATE_NORMAL
	tok.Underflow = tok_underflow_readline
	tok.Readline = readline
	// orochi: CPython's readline tokenizer does not use exec_input or
	// preserve_crlf; io.StringIO(...).readline supplies whole lines already.
	_ = execInput
	_ = preserveCRLF
	return tok
}

// FromReadline is _PyTokenizer_FromReadline. With enc == "", readline's bytes
// are the UTF-8 encoding of the Python str; otherwise they are decoded from
// enc with errors="replace", as tok_readline_string does.
func FromReadline(readline ReadlineFunc, enc string, execInput, preserveCRLF bool) *State {
	return _PyTokenizer_FromReadline(readline, enc, b2i(execInput), b2i(preserveCRLF))
}
