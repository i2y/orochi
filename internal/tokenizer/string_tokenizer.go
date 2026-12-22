// Translates Parser/tokenizer/string_tokenizer.c from CPython 3.15.3.
package tokenizer

import (
	"bytes"

	"github.com/i2y/orochi/internal/pyerr"
)

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func tok_underflow_string(tok *State) int {
	end := -1
	if tok.Inp >= 0 && tok.Inp < len(tok.Buf) {
		if i := bytes.IndexByte(tok.Buf[tok.Inp:], '\n'); i >= 0 {
			end = tok.Inp + i + 1
		} else if z := bytes.IndexByte(tok.Buf[tok.Inp:], 0); z >= 0 {
			end = tok.Inp + z
		}
	}
	if end == -1 || end == tok.Inp {
		tok.Done = E_EOF
		return 0
	}
	if tok.Start == -1 {
		tok.BufPos = tok.Cur
	}
	tok.LineStart = tok.Cur
	ADVANCE_LINENO(tok)
	tok.Inp = end
	return 1
}

/* Fetch a byte from TOK, using the string buffer. */
func buf_getc(tok *State) int {
	c := int(byteAt0(tok.Buf, tok.Str))
	tok.Str++
	return c
}

/* Unfetch a byte from TOK, using the string buffer. */
func buf_ungetc(c int, tok *State) {
	tok.Str--
}

/*
Set the readline function for TOK to ENC. For the string-based

	tokenizer, this means to just record the encoding.
*/
func buf_setreadl(tok *State, enc string) int {
	tok.Enc = enc
	return 1
}

/*
Decode a byte string STR for use as the buffer of TOK.

	Look for encoding declarations inside STR, and record them
	inside TOK.
*/
func decode_str(input []byte, single int, tok *State, preserveCRLF int) int {
	tok.Input = _PyTokenizer_translate_newlines(input, single, preserveCRLF, tok)
	if tok.Input == nil {
		return -1
	}
	tok.Enc = ""
	// orochi: during decoding State.Buf is the temporary encoded input. At
	// the end it is replaced by the post-BOM UTF-8 buffer, so all token
	// offsets remain offsets into State.Buf.
	tok.Buf = tok.Input
	tok.BufPos = 0
	tok.Str = 0
	if !_PyTokenizer_check_bom(buf_getc, buf_ungetc, buf_setreadl, tok) {
		_PyTokenizer_error_ret(tok)
		return -1
	}
	strPos := tok.Str /* string after BOM if any */
	var utf8 []byte
	if tok.Enc != "" {
		n := cstrlenAt(tok.Buf, strPos)
		var exc *pyerr.Exception
		utf8, exc = _PyTokenizer_translate_into_utf8(tok, tok.Buf[strPos:strPos+n], tok.Enc)
		if exc != nil {
			tok.Err = exc
			_PyTokenizer_error_ret(tok)
			return -1
		}
		tok.Buf = append(append([]byte(nil), utf8...), 0)
		strPos = 0
	}

	newl := [2]int{-1, -1}
	lineno := 0
	for s := strPos; byteAt0(tok.Buf, s) != 0; s++ {
		if byteAt0(tok.Buf, s) == '\n' {
			newl[lineno] = s
			lineno++
			if lineno == 2 {
				break
			}
		}
	}
	tok.Enc = ""
	/* need to check line 1 and 2 separately since check_coding_spec
	   assumes a single line as input */
	if newl[0] >= 0 {
		tok.Lineno = 1
		if !_PyTokenizer_check_coding_spec(strPos, newl[0]-strPos, tok, buf_setreadl) {
			return -1
		}
		if tok.Enc == "" && tok.DecodingState != STATE_NORMAL && newl[1] >= 0 {
			tok.Lineno = 2
			if !_PyTokenizer_check_coding_spec(newl[0]+1, newl[1]-newl[0], tok, buf_setreadl) {
				return -1
			}
		}
	}
	tok.Lineno = 0
	if tok.Enc != "" {
		n := cstrlenAt(tok.Buf, strPos)
		var exc *pyerr.Exception
		utf8, exc = _PyTokenizer_translate_into_utf8(tok, tok.Buf[strPos:strPos+n], tok.Enc)
		if exc != nil {
			tok.Err = exc
			_PyTokenizer_error_ret(tok)
			return -1
		}
		withNUL := append(append([]byte(nil), utf8...), 0)
		translated := _PyTokenizer_translate_newlines(withNUL, single, preserveCRLF, tok)
		if translated == nil {
			_PyTokenizer_error_ret(tok)
			return -1
		}
		tok.Input = translated
		tok.Buf = translated
		strPos = 0
	} else if !_PyTokenizer_ensure_utf8(strPos, tok, 1) {
		_PyTokenizer_error_ret(tok)
		return -1
	}

	// C returns a pointer into the original allocation (after any BOM). Go
	// copies that suffix so that it can be State.Buf starting at offset zero.
	n := cstrlenAt(tok.Buf, strPos)
	final := append([]byte(nil), tok.Buf[strPos:strPos+n]...)
	final = append(final, 0)
	tok.Input = final
	tok.Buf = final
	tok.Str = 0
	return 0
}

/* Set up tokenizer for string */
func _PyTokenizer_FromString(str []byte, execInput, preserveCRLF int, codecs Codecs) *State {
	tok := _PyTokenizer_tok_new()
	tok.Codecs = codecs
	decoded := decode_str(str, execInput, tok, preserveCRLF)
	if decoded == -1 {
		if tok.Err == nil {
			tok.Err = errorString("SystemError", "tokenizer initialization failed")
		}
		return tok
	}

	tok.BufPos = 0
	tok.Cur = 0
	tok.Inp = 0
	tok.End = 0
	tok.Underflow = tok_underflow_string
	return tok
}

// FromString is _PyTokenizer_FromString. If initialization fails in a way
// that returns NULL with an exception in C, the returned State has Err set.
// codecs decodes a source whose encoding is not UTF-8, latin-1 or ASCII (nil:
// such a source is an unknown encoding).
func FromString(str []byte, execInput, preserveCRLF bool, codecs Codecs) *State {
	return _PyTokenizer_FromString(str, b2i(execInput), b2i(preserveCRLF), codecs)
}
