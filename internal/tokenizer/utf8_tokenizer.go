// Translates Parser/tokenizer/utf8_tokenizer.c from CPython 3.15.3.
package tokenizer

/* Set up tokenizer for UTF-8 string */
func _PyTokenizer_FromUTF8(str string, execInput, preserveCRLF int) *State {
	tok := _PyTokenizer_tok_new()
	// C receives a NUL-terminated char*, so a NUL in a Go string ends the
	// input just as it would in C.
	b := []byte(str)
	tok.Input = _PyTokenizer_translate_newlines(b, execInput, preserveCRLF, tok)
	if tok.Input == nil {
		return tok
	}
	tok.DecodingState = STATE_NORMAL
	tok.Enc = ""
	tok.Str = 0
	tok.Encoding = "utf-8"

	tok.Buf = tok.Input
	tok.BufPos = 0
	tok.Cur = 0
	tok.Inp = 0
	tok.End = 0
	tok.Underflow = tok_underflow_string
	return tok
}

// FromUTF8 is _PyTokenizer_FromUTF8. Initialization failure is reported in
// the returned State's Err field.
func FromUTF8(str string, execInput, preserveCRLF bool) *State {
	return _PyTokenizer_FromUTF8(str, b2i(execInput), b2i(preserveCRLF))
}
