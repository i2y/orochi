// Translates Parser/tokenizer/file_tokenizer.c from CPython 3.14.6.
package tokenizer

import (
	"bufio"
	"bytes"
	"io"
	"os"

	"github.com/i2y/orochi/internal/pyerr"
)

// fileReader is the Go equivalent of the buffered FILE* input used by the
// file tokenizer. It supports the one-byte pushback needed for BOM sniffing.
type fileReader struct {
	r        *bufio.Reader
	pushback []byte
	// decoding is set once fp_setreadl has selected a decoder
	// (tok->decoding_readline is not NULL); the lines are then read by
	// readDecodedLine.
	decoding bool
	// encoding is the name that this package decodes itself, when the state
	// has no Codecs; with Codecs, readline is the codec's stream.
	encoding string
	readline ReadlineFunc
}

func newFileReader(r io.Reader) *fileReader {
	return &fileReader{r: bufio.NewReaderSize(r, BUFSIZ)}
}

func (f *fileReader) readByte() (byte, bool) {
	if n := len(f.pushback); n != 0 {
		c := f.pushback[n-1]
		f.pushback = f.pushback[:n-1]
		return c, true
	}
	b, err := f.r.ReadByte()
	if err != nil {
		return 0, false
	}
	return b, true
}

func (f *fileReader) unreadByte(c byte) {
	f.pushback = append(f.pushback, c)
}

func fp_getc(tok *State) int {
	c, ok := tok.file.readByte()
	if !ok {
		return EOF
	}
	return int(c)
}

func fp_ungetc(c int, tok *State) {
	if c == EOF {
		// ungetc(EOF, stream) fails in C.
		return
	}
	tok.file.unreadByte(byte(c))
}

// readRawLine implements _Py_UniversalNewlineFgetsWithSize for the supported
// io.Reader: \r and \r\n are translated to \n. At most limit-1 bytes are read,
// as in fgets; limit <= 0 means unlimited (the text readline case).
func (f *fileReader) readRawLine(limit int) []byte {
	line := make([]byte, 0, 256)
	for limit <= 0 || len(line) < limit-1 {
		c, ok := f.readByte()
		if !ok {
			break
		}
		if c == '\r' {
			c2, ok2 := f.readByte()
			if ok2 && c2 != '\n' {
				f.unreadByte(c2)
			}
			c = '\n'
		}
		line = append(line, c)
		if c == '\n' {
			break
		}
	}
	return line
}

// readLine reads a line as the fgets loop of PyOS_StdioReadline
// (Parser/myreadline.c) does: up to and including '\n', or what is left
// at the end of the input; nothing at the end of the input.
func (f *fileReader) readLine() []byte {
	var line []byte
	for {
		c, ok := f.readByte()
		if !ok {
			break
		}
		line = append(line, c)
		if c == '\n' {
			break
		}
	}
	return line
}

// rest returns what the file has left, the bytes pushed back first.
func (f *fileReader) rest() []byte {
	var data []byte
	for i := len(f.pushback) - 1; i >= 0; i-- {
		data = append(data, f.pushback[i])
	}
	f.pushback = f.pushback[:0]
	// A read error ends the input here, as it does for the tokenizer's own
	// reads (fp_getc gives EOF).
	more, _ := io.ReadAll(f.r)
	return append(data, more...)
}

// readDecodedLine is the PyObject_CallNoArgs(tok->decoding_readline) of
// tok_readline_recode, with the line as UTF-8; nil at the end of the file.
func (f *fileReader) readDecodedLine(tok *State) ([]byte, *pyerr.Exception) {
	if f.readline != nil {
		line, err := f.readline()
		if err == io.EOF {
			return nil, nil
		}
		if err != nil {
			if exc, ok := err.(*pyerr.Exception); ok {
				return nil, exc
			}
			return nil, errorString("TypeError", err.Error())
		}
		return line, nil
	}
	raw := f.readRawLine(0)
	if len(raw) == 0 {
		return nil, nil
	}
	decoded, exc := decodeBytesWithErrors(tok, f.encoding, raw, "strict", true)
	if exc != nil {
		return nil, exc
	}
	return []byte(decoded), nil
}

func tok_concatenate_interactive_new_line(tok *State, line []byte) int {
	if line == nil {
		return 0
	}

	lineSize := cstringLenBytes(line)
	lastChar := byte(0)
	if lineSize > 0 {
		lastChar = line[lineSize-1]
	} else {
		lastChar = byteAt0(line, lineSize)
	}
	if lastChar != '\n' {
		lineSize++
	}
	// orochi: the source ends at InteractiveSrcEnd, before its NUL
	// terminator (both are -1 before the first line, so the size is 0).
	currentSize := tok.InteractiveSrcEnd - tok.InteractiveSrcStart
	newSize := currentSize + lineSize + 1
	if cap(tok.InteractiveSrc) < newSize {
		// orochi: C reallocates for each line, mostly in place.
		newStr := make([]byte, currentSize, 2*newSize)
		copy(newStr, tok.InteractiveSrc)
		tok.InteractiveSrc = newStr
	}
	tok.InteractiveSrc = tok.InteractiveSrc[:newSize]
	copy(tok.InteractiveSrc[currentSize:], line[:min(len(line), cstringLenBytes(line))])
	tok.ImplicitNewline = 0
	if lastChar != '\n' {
		/* Last line does not end in \n, fake one */
		tok.InteractiveSrc[currentSize+lineSize-1] = '\n'
		tok.ImplicitNewline = 1
	}
	tok.InteractiveSrc[currentSize+lineSize] = 0
	tok.InteractiveSrcStart = 0
	tok.InteractiveSrcEnd = currentSize + lineSize
	return 0
}

func tok_readline_raw(tok *State) int {
	for {
		if _PyLexer_tok_reserve_buf(tok, BUFSIZ) == 0 {
			return 0
		}
		nChars := tok.End - tok.Inp
		line := tok.file.readRawLine(nChars)
		if len(line) == 0 {
			return 1
		}
		if tok.FpInteractive != 0 &&
			tok_concatenate_interactive_new_line(tok, line) == -1 {
			return 0
		}
		copy(tok.Buf[tok.Inp:], line)
		tok.Inp += len(line)
		if tok.Inp < len(tok.Buf) {
			tok.Buf[tok.Inp] = 0
		}
		if tok.Inp == tok.BufPos {
			return 0
		}
		if tok.Buf[tok.Inp-1] == '\n' {
			break
		}
	}
	return 1
}

func tok_readline_recode(tok *State) int {
	buf, exc := tok.file.readDecodedLine(tok)
	if exc != nil {
		tok.Err = exc
		_PyTokenizer_error_ret(tok)
		return 0
	}
	buflen := len(buf)

	// Make room for the null terminator *and* potentially
	// an extra newline character that we may need to artificially add.
	bufferSize := buflen + 2
	if _PyLexer_tok_reserve_buf(tok, bufferSize) == 0 {
		return 0
	}
	copy(tok.Buf[tok.Inp:], buf)
	tok.Inp += buflen
	tok.Buf[tok.Inp] = 0
	if tok.FpInteractive != 0 &&
		tok_concatenate_interactive_new_line(tok, buf) == -1 {
		return 0
	}
	return 1
}

/*
Set the readline function for TOK to a StreamReader's readline function.

	With Codecs, the stream is the one that io.open(fd, "r", -1, enc) makes,
	over what is left of the file; the tokenizer has no file descriptor, so
	the byte that C seeks back to (the last byte of the line it has read, so
	that the readline that follows has something to discard) is a newline
	here. Without, it is this package's decoder for UTF-8, latin-1 and ASCII.
*/
func fp_setreadl(tok *State, enc string) int {
	native := canonicalEncoding(enc) == "utf-8" || canonicalEncoding(enc) == "iso-8859-1" ||
		canonicalEncoding(enc) == "ascii"
	if tok.Codecs != nil {
		rest := tok.file.rest()
		readline, exc := tok.Codecs.OpenReadline(enc, append([]byte{'\n'}, rest...))
		if exc == nil {
			tok.file.decoding = true
			tok.file.readline = readline
			return 1
		}
		// orochi: PyUnicode_Decode decodes UTF-8, latin-1 and ASCII itself,
		// so a runtime that has no codec registry (no encodings package)
		// can still read such a source, though it cannot open the stream,
		// which needs the registry. Any other error, a UnicodeDecodeError
		// of the first chunk included, is the failure of the stream.
		if !native || exc.Type != "LookupError" {
			tok.Err = exc
			return 0
		}
		tok.file.r = bufio.NewReaderSize(bytes.NewReader(rest), BUFSIZ)
	} else if !native {
		tok.Err = unknownEncodingSyntaxError(enc)
		return 0
	}
	tok.file.decoding = true
	tok.file.encoding = enc
	return 1
}

func tok_underflow_interactive(tok *State) int {
	if tok.InteractiveUnderflow == IUNDERFLOW_STOP {
		tok.Done = E_INTERACT_STOP
		return 1
	}
	// orochi: PyOS_Readline(tok->fp ? tok->fp : stdin, stdout,
	// tok->prompt) is tok.PyOSReadline when it is set. Else it runs as
	// PyOS_StdioReadline does: the prompt goes to PromptWriter (C's
	// stderr, after a flush of C's stdout), then a line is read as fgets
	// reads it. At the end of the input the line is "" (not NULL, which
	// only an interrupted read returns; those reads are not interrupted).
	var newtok, line []byte
	if tok.PyOSReadline != nil {
		var ok bool
		if line, ok = tok.PyOSReadline(tok.file.r, tok.Prompt); ok {
			newtok = []byte{}
		}
	} else {
		if tok.PromptWriter == nil {
			tok.PromptWriter = os.Stderr
		}
		if tok.Prompt != nil {
			_, _ = io.WriteString(tok.PromptWriter, *tok.Prompt)
		}
		newtok = []byte{}
		line = tok.file.readLine()
	}
	if len(line) != 0 {
		newtok = _PyTokenizer_translate_newlines(line, 0, 0, tok)
		if newtok == nil {
			return 0
		}
		// remove the NUL terminator for the recoding/copying logic below
		newtok = newtok[:len(newtok)-1]
	}
	if tok.Encoding != "" && len(newtok) != 0 {
		/* Recode to UTF-8 */
		u, exc := _PyTokenizer_translate_into_utf8(tok, newtok, tok.Encoding)
		if exc != nil {
			tok.Err = exc
			tok.Done = E_DECODE
			return 0
		}
		newtok = u
	}
	if tok.FpInteractive != 0 &&
		tok_concatenate_interactive_new_line(tok, newtok) == -1 {
		return 0
	}
	if tok.NextPrompt != nil {
		tok.Prompt = tok.NextPrompt
	}
	if newtok == nil {
		tok.Done = E_INTR
	} else if len(newtok) == 0 {
		tok.Done = E_EOF
	} else if tok.Start != -1 {
		curMultiLineStart := tok.MultiLineStart - tok.BufPos
		_PyLexer_remember_fstring_buffers(tok)
		size := len(newtok)
		ADVANCE_LINENO(tok)
		if _PyLexer_tok_reserve_buf(tok, size+1) == 0 {
			return 0
		}
		copy(tok.Buf[tok.Cur:], newtok)
		tok.Buf[tok.Cur+size] = 0
		tok.Inp += size
		tok.MultiLineStart = tok.BufPos + curMultiLineStart
		_PyLexer_restore_fstring_buffers(tok)
	} else {
		_PyLexer_remember_fstring_buffers(tok)
		ADVANCE_LINENO(tok)
		buf := append(append([]byte(nil), newtok...), 0)
		tok.Buf = buf
		tok.BufPos = 0
		tok.Cur = 0
		tok.LineStart = 0
		tok.Inp = bytes.IndexByte(buf, 0)
		tok.End = tok.Inp + 1
		_PyLexer_restore_fstring_buffers(tok)
	}
	if tok.Done != E_OK {
		if tok.Prompt != nil {
			if tok.WriteStderr != nil {
				tok.WriteStderr("\n")
			} else {
				_, _ = io.WriteString(os.Stderr, "\n")
			}
		}
		return 0
	}

	if tok.TokModeStackIndex != 0 && _PyLexer_update_ftstring_expr(tok, 0) == 0 {
		return 0
	}
	return 1
}

func tok_underflow_file(tok *State) int {
	if tok.DecodingState == STATE_INIT {
		/* We have not yet determined the encoding.
		   If an encoding is found, use the file-pointer
		   reader functions from now on. */
		if !_PyTokenizer_check_bom(fp_getc, fp_ungetc, fp_setreadl, tok) {
			_PyTokenizer_error_ret(tok)
			return 0
		}
	}
	raw := !tok.file.decoding
	if raw && tok.DecodingState != STATE_NORMAL {
		/* Keep the first line in the buffer to validate it later if
		 * the encoding has not yet been determined. */
	} else if tok.Start == -1 && !INSIDE_FSTRING(tok) {
		tok.Cur = tok.BufPos
		tok.Inp = tok.BufPos
	}
	/* Read until '\n' or EOF */
	if !raw {
		/* We already have a codec associated with this input. */
		if tok_readline_recode(tok) == 0 {
			return 0
		}
	} else {
		/* We want a 'raw' read. */
		if tok_readline_raw(tok) == 0 {
			return 0
		}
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
	if tok.DecodingState != STATE_NORMAL {
		if !_PyTokenizer_check_coding_spec(tok.Cur, cstrlenAt(tok.Buf, tok.Cur),
			tok, fp_setreadl) {
			return 0
		}
		if tok.Lineno >= 2 {
			tok.DecodingState = STATE_NORMAL
		}
	}
	if raw && tok.DecodingState == STATE_NORMAL {
		line := tok.Cur
		lineno := tok.Lineno
		if tok.Lineno <= 2 {
			line = tok.BufPos
			lineno = 1
		}
		if tok.Encoding == "" {
			/* The default encoding is UTF-8, so make sure we don't have any
			   non-UTF-8 sequences in it. */
			if !_PyTokenizer_ensure_utf8(line, tok, lineno) {
				_PyTokenizer_error_ret(tok)
				return 0
			}
		} else {
			n := cstrlenAt(tok.Buf, line)
			_, exc := decodeBytesWithErrors(tok, tok.Encoding, tok.Buf[line:line+n], "strict", false)
			if exc != nil {
				tok.Err = exc
				_PyTokenizer_error_ret(tok)
				return 0
			}
		}
	}
	if tok.Done == E_OK {
		return 1
	}
	return 0
}

/* Set up tokenizer for file */
func _PyTokenizer_FromFile(r io.Reader, enc string, ps1, ps2 *string, codecs Codecs) *State {
	tok := _PyTokenizer_tok_new()
	tok.Codecs = codecs
	tok.Buf = make([]byte, BUFSIZ)
	tok.BufPos = 0
	tok.Cur = 0
	tok.Inp = 0
	tok.End = BUFSIZ
	tok.FP = r
	tok.file = newFileReader(r)
	tok.Prompt = ps1
	tok.NextPrompt = ps2
	tok.PromptWriter = os.Stderr
	if ps1 != nil || ps2 != nil {
		tok.Underflow = tok_underflow_interactive
	} else {
		tok.Underflow = tok_underflow_file
	}
	if enc != "" {
		/* Must copy encoding declaration since it
		   gets copied into the parse tree. */
		tok.Encoding = enc
		tok.DecodingState = STATE_NORMAL
	}
	return tok
}

// _PyTokenizer_FindEncodingFilename is the io.Reader form of CPython's
// fd-based helper. It returns "" when no encoding declaration is found (the
// same "no result" case for which C returns NULL). The reader is consumed but
// not closed; ownership belongs to the caller, unlike fdopen_borrow/fclose in C.
func _PyTokenizer_FindEncodingFilename(r io.Reader, filename string, codecs Codecs) string {
	tok := _PyTokenizer_FromFile(r, "", nil, nil, codecs)
	if filename != "" {
		tok.Filename = filename
	} else {
		tok.Filename = "<string>"
	}
	// Warnings are disabled here as in C to avoid recursion while the warning
	// machinery itself tries to determine a source encoding.
	tok.ReportWarnings = 0
	for tok.Lineno < 2 && tok.Done == E_OK {
		var token Token
		_PyToken_Init(&token)
		_PyTokenizer_Get(tok, &token)
		_PyToken_Free(&token)
	}
	return tok.Encoding
}

// FindEncodingFilename is _PyTokenizer_FindEncodingFilename.
func FindEncodingFilename(r io.Reader, filename string, codecs Codecs) string {
	return _PyTokenizer_FindEncodingFilename(r, filename, codecs)
}

// FromFile is _PyTokenizer_FromFile, with nil for the NULL prompts.
// Interactive input is enabled when ps1 or ps2 is not nil; its prompts are
// written to State.PromptWriter (os.Stderr unless set).
func FromFile(r io.Reader, enc string, ps1, ps2 *string, codecs Codecs) *State {
	return _PyTokenizer_FromFile(r, enc, ps1, ps2, codecs)
}
