// Translates Parser/tokenizer/helpers.c and Parser/tokenizer/helpers.h from CPython 3.15.3.
package tokenizer

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/pyerr"
)

func ADVANCE_LINENO(tok *State) {
	tok.Lineno++
	tok.ColOffset = 0
}

/* ############## ERRORS ############## */

// byteColToCharCol converts a 1-based column in bytes into a 1-based
// column in characters. The line is UTF-8 encoded, so it is enough to
// skip continuation bytes.
func byteColToCharCol(line []byte, byteCol int) int {
	charCol := 1
	for i := 0; i < byteCol-1 && i < len(line); i++ {
		if line[i]&0xC0 != 0x80 {
			charCol++
		}
	}
	return charCol
}

func syntaxErrorMessage(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}

func _syntaxerror_range(tok *State, format string, colOffset, endColOffset int, args ...any) int {
	// In release builds, we don't want to overwrite a previous error.
	if tok.Done == E_ERROR {
		return ERRORTOKEN
	}
	errmsg := syntaxErrorMessage(format, args...)

	lineStart := tok.LineStart
	cur := tok.Cur
	if lineStart < 0 {
		lineStart = 0
	}
	if cur < lineStart {
		cur = lineStart
	}
	if lineStart > len(tok.Buf) {
		lineStart = len(tok.Buf)
	}
	if cur > len(tok.Buf) {
		cur = len(tok.Buf)
	}
	initial := tok.Buf[lineStart:cur]
	errtext, errlen := decodeUTF8Replace(initial)

	lineBytes := tok.Buf[lineStart:]
	if colOffset == -1 {
		colOffset = errlen
	} else if colOffset > 0 {
		colOffset = byteColToCharCol(lineBytes, colOffset)
	}
	if endColOffset == -1 {
		endColOffset = colOffset
	} else if endColOffset > 0 {
		endColOffset = byteColToCharCol(lineBytes, endColOffset)
	}

	lineLen := len(initial)
	fullLineStart := lineStart
	if fullLineStart < len(tok.Buf) {
		rest := tok.Buf[fullLineStart:]
		lineLen = len(rest)
		if i := bytes.IndexByte(rest, '\n'); i >= 0 && i < lineLen {
			lineLen = i
		}
		// C's strcspn stops at the terminating NUL as well.
		if z := bytes.IndexByte(rest, 0); z >= 0 && z < lineLen {
			lineLen = z
		}
	}
	if lineLen != cur-lineStart {
		errtext, _ = decodeUTF8Replace(tok.Buf[lineStart:min(lineStart+lineLen, len(tok.Buf))])
	}

	text := errtext
	tok.Err = &pyerr.Exception{
		Type:         "SyntaxError",
		Msg:          errmsg,
		Located:      true,
		Filename:     tok.Filename,
		FilenameNone: !tok.FilenameSet,
		Lineno:       tok.Lineno,
		Offset:       colOffset,
		Text:         &text,
		EndLineno:    tok.Lineno,
		EndOffset:    endColOffset,
		EndLinenoSet: true,
		EndOffsetSet: true,
	}
	tok.Done = E_ERROR
	return ERRORTOKEN
}

func _PyTokenizer_syntaxerror(tok *State, format string, args ...any) int {
	// This errors are cleaned on startup. Todo: Fix it.
	return _syntaxerror_range(tok, format, -1, -1, args...)
}

func _PyTokenizer_syntaxerror_known_range(tok *State, colOffset, endColOffset int, format string, args ...any) int {
	return _syntaxerror_range(tok, format, colOffset, endColOffset, args...)
}

func _PyTokenizer_indenterror(tok *State) int {
	tok.Done = E_TABSPACE
	tok.Cur = tok.Inp
	return ERRORTOKEN
}

func _PyTokenizer_error_ret(tok *State) int {
	tok.DecodingErred = 1
	// orochi: State.Buf is a Go slice owned by the state rather than a
	// malloc'ed pointer, but clearing it has the same externally visible
	// effect as C's free-and-NULL here.
	tok.Buf = nil
	tok.BufPos = -1
	tok.Cur = -1
	tok.Inp = -1
	tok.Start = -1
	tok.End = -1
	tok.Done = E_DECODE
	return -1 // as if it were EOF
}

// _PyTokenizer_raise_init_error converts a tokenizer initialization
// failure to the located SyntaxError that compile() exposes, as CPython
// 3.15's Parser/tokenizer/helpers.c does. A LookupError, ValueError or
// UnicodeDecodeError, or an exception of a subclass of one of them, such
// as the UnicodeEncodeError of a decoded lone surrogate, becomes
// SyntaxError(msg) at line zero/offset -1; an existing SyntaxError only
// gains the filename attribute.
func _PyTokenizer_raise_init_error(tok *State, filename string) {
	exc := tok.Err
	if !(exc.Matches("LookupError") || exc.Matches("SyntaxError") ||
		exc.Matches("ValueError") || exc.Matches("UnicodeDecodeError")) {
		return
	}
	if exc.Matches("SyntaxError") {
		// PyObject_SetAttr(value, filename, filename): the arguments of
		// the exception keep the filename that they have.
		exc.FilenameAttr = filename
		exc.FilenameAttrSet = true
		return
	}
	// SyntaxError((errstr, (filename, 0, -1, None)))
	tok.Err = &pyerr.Exception{
		Type:      "SyntaxError",
		Msg:       exc.Msg,
		Located:   true,
		ShortArgs: true,
		Filename:  filename,
		Lineno:    0,
		Offset:    -1,
	}
}

// RaiseInitError is _PyTokenizer_raise_init_error for the parser, whose
// constructor entry points perform the same conversion in CPython.
func RaiseInitError(tok *State, filename string) {
	_PyTokenizer_raise_init_error(tok, filename)
}

func invalidEscapeMessageLong(c int) string {
	return fmt.Sprintf("\"\\%c\" is an invalid escape sequence. "+
		"Such sequences will not work in the future. "+
		"Did you mean \"\\\\%c\"? A raw string is also an option.", byte(c), byte(c))
}

func invalidEscapeMessageShort(c int) string {
	return fmt.Sprintf("\"\\%c\" is an invalid escape sequence. "+
		"Did you mean \"\\\\%c\"? A raw string is also an option.", byte(c), byte(c))
}

func _PyTokenizer_warn_invalid_escape_sequence(tok *State, firstInvalidEscapeChar int) int {
	if tok.ReportWarnings == 0 || tok.Warn == nil {
		return 0
	}

	msg := invalidEscapeMessageLong(firstInvalidEscapeChar)
	if exc := tok.Warn("SyntaxWarning", msg, tok.Filename, tok.Lineno, tok.Module); exc != nil {
		if exc.Type == "SyntaxWarning" {
			/* Replace the SyntaxWarning exception with a SyntaxError
			   to get a more accurate error report */
			return _PyTokenizer_syntaxerror(tok, "%s", invalidEscapeMessageShort(firstInvalidEscapeChar))
		}
		tok.Err = exc
		tok.Done = E_ERROR
		return -1
	}
	return 0
}

func _PyTokenizer_parser_warn(tok *State, category, format string, args ...any) int {
	if tok.ReportWarnings == 0 || tok.Warn == nil {
		return 0
	}

	errmsg := fmt.Sprintf(format, args...)
	if exc := tok.Warn(category, errmsg, tok.Filename, tok.Lineno, tok.Module); exc != nil {
		if exc.Type == category {
			/* Replace the warning exception with a SyntaxError
			   to get a more accurate error report */
			_PyTokenizer_syntaxerror(tok, "%s", errmsg)
		} else {
			tok.Err = exc
			tok.Done = E_ERROR
		}
		return -1
	}
	return 0
}

/* ############## STRING MANIPULATION ############## */

func cstringLenBytes(s []byte) int {
	if i := bytes.IndexByte(s, 0); i >= 0 {
		return i
	}
	return len(s)
}

func cstringLenString(s string) int {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return i
	}
	return len(s)
}

func cstrlenAt(buf []byte, pos int) int {
	if pos < 0 {
		return 0
	}
	n := 0
	for pos+n < len(buf) && buf[pos+n] != 0 {
		n++
	}
	return n
}

func byteAt0(buf []byte, pos int) byte {
	if pos < 0 || pos >= len(buf) {
		return 0
	}
	return buf[pos]
}

func _PyTokenizer_new_string(s []byte, tok *State) []byte {
	result := append([]byte(nil), s...)
	if result == nil && len(s) == 0 {
		result = []byte{}
	}
	return result
}

// Codecs is the interpreter's codec machinery, which the tokenizer reaches
// for a source encoding that it does not decode itself. Parser/tokenizer
// calls PyUnicode_Decode and io.open there, and the tokenizer package has
// no object model, so the runtime passes the two calls in (a State with no
// Codecs knows UTF-8, latin-1 and ASCII only, and reports any other
// encoding as unknown).
//
// A method returns the exception that the call raised, as a *pyerr.Exception
// of the type that _PyPegen_raise_tokenizer_init_error and
// _Pypegen_raise_decode_error match on (UnicodeDecodeError, UnicodeEncodeError,
// ValueError, LookupError), whatever the exception's own class was, or one of
// another kind that the runtime raises as it is.
type Codecs interface {
	// Decode is PyUnicode_Decode(data, len(data), encoding, errors), and
	// then, when utf8 is set, PyUnicode_AsUTF8String of the result, which is
	// the second half of _PyTokenizer_translate_into_utf8. It returns the
	// UTF-8 bytes (nothing when utf8 is not set).
	Decode(encoding, errors string, data []byte, utf8 bool) (string, *pyerr.Exception)

	// OpenReadline is the io.open(fd, "r", -1, enc, None, None, False) of
	// fp_setreadl, with the readline of the stream it returns, over data: the
	// rest of the file, from the last byte that the tokenizer read, which the
	// first readline (also made here) discards. The result gives the next
	// line as PyUnicode_AsUTF8AndSize does and io.EOF at the end of the file.
	OpenReadline(encoding string, data []byte) (ReadlineFunc, *pyerr.Exception)
}

// canonicalEncoding gives the codec that Python's codec registry finds for
// the encoding name enc, if it is one of the codecs the tokenizer implements:
// "utf-8", "ascii" or "iso-8859-1". Any other name is returned unchanged, for
// DecodeSource and for the "unknown encoding" message.
//
// orochi: the tokenizer has no codec registry. This resolves the name as
// _PyCodec_Lookup does (normalizestring), followed by search_function of
// Lib/encodings/__init__.py (normalize_encoding, then the aliases of
// Lib/encodings/aliases.py), for those three codecs only.
func canonicalEncoding(enc string) string {
	norm := _Py_normalize_encoding(normalizestring(enc), false)
	modnames := []string{norm}
	aliased, ok := encodingAliases[norm]
	if !ok {
		aliased, ok = encodingAliases[strings.ReplaceAll(norm, ".", "_")]
	}
	if ok {
		modnames = []string{aliased, norm}
	}
	for _, modname := range modnames {
		if modname == "" || strings.Contains(modname, ".") {
			continue
		}
		switch modname {
		case "utf_8":
			return "utf-8"
		case "ascii":
			return "ascii"
		case "latin_1":
			return "iso-8859-1"
		}
	}
	return enc
}

// normalizestring converts a name as Python/codecs.c does before it asks the
// search functions: ASCII letters are converted to lower case, spaces are
// replaced with hyphens.
func normalizestring(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 { // strlen(string)
		s = s[:i]
	}
	p := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == ' ' {
			ch = '-'
		} else {
			ch = lowerASCII(ch)
		}
		p[i] = ch
	}
	return string(p)
}

// _Py_normalize_encoding normalizes an encoding name as
// Objects/unicodeobject.c does for encodings.normalize_encoding: ASCII
// letters and digits and dots are kept, lowercased when toLower is true;
// every run of other characters between two kept ones becomes one
// underscore.
func _Py_normalize_encoding(encoding string, toLower bool) string {
	var l []byte
	punct := false
	for i := 0; i < len(encoding); i++ {
		c := encoding[i]
		if c == 0 {
			break
		}
		if isalnumASCII(c) || c == '.' {
			if punct && len(l) != 0 {
				l = append(l, '_')
			}
			punct = false
			if toLower {
				c = lowerASCII(c)
			}
			l = append(l, c)
		} else {
			punct = true
		}
	}
	return string(l)
}

// encodingAliases are the entries of Lib/encodings/aliases.py whose codec
// the tokenizer implements.
var encodingAliases = map[string]string{
	// ascii codec
	"646": "ascii", "ansi_x3.4_1968": "ascii", "ansi_x3_4_1968": "ascii",
	"ansi_x3.4_1986": "ascii", "cp367": "ascii", "csascii": "ascii",
	"ibm367": "ascii", "iso646_us": "ascii", "iso_646.irv_1991": "ascii",
	"iso_ir_6": "ascii", "us": "ascii", "us_ascii": "ascii",

	// latin_1 codec
	"8859": "latin_1", "cp819": "latin_1", "csisolatin1": "latin_1",
	"ibm819": "latin_1", "iso8859": "latin_1", "iso8859_1": "latin_1",
	"iso_8859_1": "latin_1", "iso_8859_1_1987": "latin_1",
	"iso_ir_100": "latin_1", "l1": "latin_1", "latin": "latin_1",
	"latin1": "latin_1",

	// utf_8 codec
	"cp65001": "utf_8", "u8": "utf_8", "utf": "utf_8", "utf8": "utf_8",
	"utf8_ucs2": "utf_8", "utf8_ucs4": "utf_8", "csutf8": "utf_8",
}

func unicodeDecodeError(codec string, object []byte, start, end int, reason string) *pyerr.Exception {
	var pos string
	if end == start+1 {
		pos = fmt.Sprintf("byte 0x%02x in position %d", object[start], start)
	} else {
		pos = fmt.Sprintf("bytes in position %d-%d", start, end-1)
	}
	return &pyerr.Exception{
		Type:   "UnicodeDecodeError",
		Msg:    fmt.Sprintf("'%s' codec can't decode %s: %s", codec, pos, reason),
		Decode: &pyerr.DecodeError{Encoding: codec, Object: string(object), Start: start, End: end, Reason: reason},
	}
}

func asciiDecode(data []byte, errors string) (string, *pyerr.Exception) {
	for i, b := range data {
		if b < 0x80 {
			continue
		}
		if errors == "replace" {
			continue
		}
		return "", unicodeDecodeError("ascii", data, i, i+1, "ordinal not in range(128)")
	}
	if errors == "replace" {
		var out strings.Builder
		out.Grow(len(data))
		for _, b := range data {
			if b < 0x80 {
				out.WriteByte(b)
			} else {
				out.WriteRune('\uFFFD')
			}
		}
		return out.String(), nil
	}
	return string(data), nil
}

func latin1Decode(data []byte) string {
	rs := make([]rune, len(data))
	for i, b := range data {
		rs[i] = rune(b)
	}
	return string(rs)
}

type utf8SeqInfo struct {
	length    int
	contValid int
	avail     int
}

func utf8SequenceInfo(data []byte, i int) utf8SeqInfo {
	if i >= len(data) {
		return utf8SeqInfo{}
	}
	s := data
	b0 := s[i]
	if b0 < 0x80 {
		return utf8SeqInfo{length: 1}
	}
	expected := 0
	switch {
	case b0 < 0xC2:
		return utf8SeqInfo{length: 0}
	case b0 < 0xE0:
		expected = 1
	case b0 < 0xF0:
		expected = 2
	case b0 < 0xF5:
		expected = 3
	default:
		return utf8SeqInfo{length: 0}
	}
	info := utf8SeqInfo{length: expected + 1}
	limit := i + expected
	if limit >= len(s) {
		limit = len(s) - 1
	}
	for j := i + 1; j <= i+expected; j++ {
		if j >= len(s) {
			break
		}
		info.avail++
		if s[j] < 0x80 || s[j] >= 0xC0 {
			break
		}
		info.contValid++
	}
	// Apply the same overlong/surrogate/range checks as valid_utf8: they make
	// the first continuation byte invalid without consuming it as valid.
	if expected >= 1 && i+1 < len(s) {
		b1 := s[i+1]
		if (b0 == 0xE0 && b1 < 0xA0) || (b0 == 0xED && b1 >= 0xA0) ||
			(b0 == 0xF0 && b1 < 0x90) || (b0 == 0xF4 && b1 >= 0x90) {
			if info.contValid > 0 {
				info.contValid = 0
			}
		}
	}
	if info.contValid == expected {
		return info
	}
	info.length = 0
	return info
}

func utf8Decode(data []byte, errors string) (string, *pyerr.Exception) {
	if utf8.Valid(data) {
		return string(data), nil
	}
	var out strings.Builder
	out.Grow(len(data))
	for i := 0; i < len(data); {
		b0 := data[i]
		if b0 < 0x80 {
			out.WriteByte(b0)
			i++
			continue
		}
		info := utf8SequenceInfo(data, i)
		if info.length != 0 {
			out.Write(data[i : i+info.length])
			i += info.length
			continue
		}

		// Determine how CPython's UTF-8 decoder groups this invalid sequence.
		expected := 0
		switch {
		case b0 >= 0xC2 && b0 < 0xE0:
			expected = 1
		case b0 >= 0xE0 && b0 < 0xF0:
			expected = 2
		case b0 >= 0xF0 && b0 < 0xF5:
			expected = 3
		}
		consume := 1
		reason := "invalid start byte"
		if expected != 0 {
			validCont := 0
			for j := 1; j <= expected && i+j < len(data); j++ {
				bj := data[i+j]
				if bj < 0x80 || bj >= 0xC0 {
					break
				}
				// Constraint violations belong to the starter byte, not to
				// the continuation bytes, as in valid_utf8.
				if j == 1 && ((b0 == 0xE0 && bj < 0xA0) || (b0 == 0xED && bj >= 0xA0) ||
					(b0 == 0xF0 && bj < 0x90) || (b0 == 0xF4 && bj >= 0x90)) {
					break
				}
				validCont++
			}
			consume = 1 + validCont
			if validCont == expected {
				reason = "invalid start byte"
				consume = 1
			} else if i+consume == len(data) {
				reason = "unexpected end of data"
			} else {
				reason = "invalid continuation byte"
			}
		}
		if errors == "replace" {
			out.WriteRune('\uFFFD')
			i += consume
			continue
		}
		return "", unicodeDecodeError("utf-8", data, i, i+consume, reason)
	}
	return out.String(), nil
}

// DecodeUTF8 is PyUnicode_DecodeUTF8(s, len(s), NULL): the UnicodeDecodeError
// of s, or nil for valid UTF-8.
func DecodeUTF8(s string) *pyerr.Exception {
	if utf8.ValidString(s) {
		return nil
	}
	_, exc := utf8Decode([]byte(s), "strict")
	return exc
}

// DecodeUTF8Replace is PyUnicode_DecodeUTF8(data, len(data), "replace"): each
// maximal invalid subpart of the input becomes one U+FFFD.
func DecodeUTF8Replace(data []byte) string {
	s, _ := utf8Decode(data, "replace")
	return s
}

// decodeBytesWithErrors is PyUnicode_Decode(data, len(data), enc, errors),
// followed by PyUnicode_AsUTF8String of the result when utf8 is set. The
// codecs of UTF-8, latin-1 and ASCII are decoded here, as PyUnicode_Decode
// short-cuts them; any other goes through tok's Codecs.
func decodeBytesWithErrors(tok *State, enc string, data []byte, errors string, utf8 bool) (string, *pyerr.Exception) {
	switch canonicalEncoding(enc) {
	case "utf-8":
		return utf8Decode(data, errors)
	case "iso-8859-1":
		return latin1Decode(data), nil
	case "ascii":
		return asciiDecode(data, errors)
	}
	if tok != nil && tok.Codecs != nil {
		return tok.Codecs.Decode(enc, errors, data, utf8)
	}
	return "", &pyerr.Exception{Type: "LookupError", Msg: "unknown encoding: " + enc}
}

func unknownEncodingSyntaxError(enc string) *pyerr.Exception {
	// compile() exposes tokenizer initialization failures as a located
	// SyntaxError at line zero/offset -1. Keep that public shape for an
	// unknown source encoding when the state has no Codecs.
	return &pyerr.Exception{
		Type:    "SyntaxError",
		Msg:     "unknown encoding: " + enc,
		Located: true,
		Lineno:  0,
		Offset:  -1,
	}
}

func _PyTokenizer_translate_into_utf8(tok *State, str []byte, enc string) ([]byte, *pyerr.Exception) {
	n := cstringLenBytes(str)
	decoded, exc := decodeBytesWithErrors(tok, enc, str[:n], "strict", true)
	if exc != nil {
		if tok.Codecs == nil && exc.Type == "LookupError" && strings.HasPrefix(exc.Msg, "unknown encoding: ") {
			return nil, unknownEncodingSyntaxError(enc)
		}
		return nil, exc
	}
	return []byte(decoded), nil
}

func _PyTokenizer_translate_newlines(s []byte, execInput, preserveCRLF int, tok *State) []byte {
	n := cstringLenBytes(s)
	in := s[:n]
	skipNextLF := false
	buf := make([]byte, 0, n+2)
	var c byte
	for i := 0; i < n; i++ {
		c = in[i]
		if skipNextLF {
			skipNextLF = false
			if c == '\n' {
				if i+1 >= n {
					c = 0
					break
				}
				i++
				c = in[i]
			}
		}
		if preserveCRLF == 0 && c == '\r' {
			skipNextLF = true
			c = '\n'
		}
		buf = append(buf, c)
	}
	/* If this is exec input, add a newline to the end of the string if
	   there isn't one already. */
	if execInput != 0 && c != '\n' && c != 0 {
		buf = append(buf, '\n')
	}
	buf = append(buf, 0)
	return buf
}

/* ############## ENCODING STUFF ############## */

/*
See whether the file starts with a BOM. If it does,

	invoke the set_readline function with the new encoding.
	Return true on success, false on failure.
*/
func _PyTokenizer_check_bom(getChar func(*State) int,
	ungetChar func(int, *State),
	setReadline func(*State, string) int,
	tok *State) bool {
	ch1 := getChar(tok)
	tok.DecodingState = STATE_SEEK_CODING
	if ch1 == EOF {
		return true
	} else if ch1 == 0xEF {
		ch2 := getChar(tok)
		if ch2 != 0xBB {
			ungetChar(ch2, tok)
			ungetChar(ch1, tok)
			return true
		}
		ch3 := getChar(tok)
		if ch3 != 0xBF {
			ungetChar(ch3, tok)
			ungetChar(ch2, tok)
			ungetChar(ch1, tok)
			return true
		}
	} else {
		ungetChar(ch1, tok)
		return true
	}
	tok.Encoding = "utf-8"
	/* No need to set_readline: input is already utf-8 */
	return true
}

/* for utf-8 and latin-1 */
func get_normal_name(s string) string {
	buf := make([]byte, 0, 13)
	for i := 0; i < 12; i++ {
		if i >= len(s) || s[i] == 0 {
			break
		}
		c := s[i]
		if c == '_' {
			buf = append(buf, '-')
		} else {
			buf = append(buf, lowerASCII(c))
		}
	}
	b := string(buf)
	if b == "utf-8" || strings.HasPrefix(b, "utf-8-") {
		return "utf-8"
	} else if b == "latin-1" || b == "iso-8859-1" || b == "iso-latin-1" ||
		strings.HasPrefix(b, "latin-1-") || strings.HasPrefix(b, "iso-8859-1-") || strings.HasPrefix(b, "iso-latin-1-") {
		return "iso-8859-1"
	}
	return s
}

func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func isalnumASCII(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

/* Return the coding spec in line, or "" if none is found. */
func get_coding_spec(line []byte, size int, tok *State) (string, bool) {
	spec := ""
	/* Coding spec must be in a comment, and that comment must be
	 * the only statement on the source code line. */
	i := 0
	for ; i < size-6; i++ {
		if line[i] == '#' {
			break
		}
		if line[i] != ' ' && line[i] != '\t' && line[i] != '\014' {
			return "", true
		}
	}
	for ; i < size-6; i++ { /* XXX inefficient search */
		if i+6 <= len(line) && bytes.Equal(line[i:i+6], []byte("coding")) {
			t := i + 6
			if t >= len(line) || (line[t] != ':' && line[t] != '=') {
				continue
			}
			for {
				t++
				if t >= len(line) || (line[t] != ' ' && line[t] != '\t') {
					break
				}
			}

			begin := t
			for t < len(line) && (isalnumASCII(line[t]) || line[t] == '-' || line[t] == '_' || line[t] == '.') {
				t++
			}

			if begin < t {
				spec = get_normal_name(string(line[begin:t]))
				break
			}
		}
	}
	return spec, true
}

/*
Check whether the line contains a coding spec. If it does,

	invoke the set_readline function for the new encoding.
*/
func _PyTokenizer_check_coding_spec(linePos, size int, tok *State,
	setReadline func(*State, string) int) bool {
	if tok.ContLine != 0 {
		/* It's a continuation line, so it can't be a coding spec. */
		tok.DecodingState = STATE_NORMAL
		return true
	}
	end := linePos + size
	if end > len(tok.Buf) {
		end = len(tok.Buf)
	}
	cs, ok := get_coding_spec(tok.Buf[linePos:end], size, tok)
	if !ok {
		return false
	}
	if cs == "" {
		for i := 0; i < size && linePos+i < len(tok.Buf); i++ {
			c := tok.Buf[linePos+i]
			if c == '#' || c == '\n' || c == '\r' {
				break
			}
			if c != ' ' && c != '\t' && c != '\014' {
				/* Stop checking coding spec after a line containing
				 * anything except a comment. */
				tok.DecodingState = STATE_NORMAL
				break
			}
		}
		return true
	}
	tok.DecodingState = STATE_NORMAL
	if tok.Encoding == "" {
		if cs != "utf-8" && setReadline(tok, cs) == 0 {
			_PyTokenizer_raise_init_error(tok, tok.Filename)
			_PyTokenizer_error_ret(tok)
			return false
		}
		tok.Encoding = cs
	} else { /* then, compare cs with BOM */
		if tok.Encoding != cs {
			tok.LineStart = linePos
			tok.Cur = linePos
			_PyTokenizer_syntaxerror_known_range(tok, 0, size,
				"encoding problem: %s with BOM", cs)
			_PyTokenizer_error_ret(tok)
			return false
		}
	}
	return true
}

/*
Check whether the characters at s start a valid

	UTF-8 sequence. Return the number of characters forming
	the sequence if yes, 0 if not.
*/
func valid_utf8(buf []byte, pos int) int {
	s := func(n int) byte { return byteAt0(buf, pos+n) }
	if s(0) < 0x80 {
		/* single-byte code */
		return 1
	}
	expected := 0
	if s(0) < 0xE0 {
		/* \xC2\x80-\xDF\xBF -- 0080-07FF */
		if s(0) < 0xC2 {
			return 0
		}
		expected = 1
	} else if s(0) < 0xF0 {
		/* \xE0\xA0\x80-\xEF\xBF\xBF -- 0800-FFFF */
		if s(0) == 0xE0 && s(1) < 0xA0 {
			return 0
		} else if s(0) == 0xED && s(1) >= 0xA0 {
			return 0
		}
		expected = 2
	} else if s(0) < 0xF5 {
		/* \xF0\x90\x80\x80-\xF4\x8F\xBF\xBF -- 10000-10FFFF */
		if (s(1) < 0x90 && s(0) == 0xF0) || (s(1) >= 0x90 && s(0) == 0xF4) {
			return 0
		}
		expected = 3
	} else {
		/* invalid start byte */
		return 0
	}
	length := expected + 1
	for i := 1; i <= expected; i++ {
		if s(i) < 0x80 || s(i) >= 0xC0 {
			return 0
		}
	}
	return length
}

func _PyTokenizer_ensure_utf8(line int, tok *State, lineno int) bool {
	badchar := -1
	lineStart := line
	c := line
	for {
		ch := byteAt0(tok.Buf, c)
		if ch == 0 {
			break
		}
		length := valid_utf8(tok.Buf, c)
		if length == 0 {
			badchar = c
			break
		}
		if ch == '\n' {
			lineno++
			lineStart = c + 1
		}
		c += length
	}
	if badchar >= 0 {
		tok.Lineno = lineno
		tok.LineStart = lineStart
		tok.Cur = badchar
		where := ""
		if tok.Filename != "" {
			where = " in file " + tok.Filename
		}
		colOffset := badchar - lineStart + 1
		_PyTokenizer_syntaxerror_known_range(tok,
			colOffset, colOffset,
			"Non-UTF-8 code starting with '\\x%02x'"+
				"%s on line %d, "+
				"but no encoding declared; "+
				"see https://peps.python.org/pep-0263/ for details",
			byteAt0(tok.Buf, badchar), where, lineno)
		return false
	}
	return true
}

// decodeUTF8Replace decodes exactly as PyUnicode_DecodeUTF8(..., "replace")
// and returns the string and its length in Unicode code points.
func decodeUTF8Replace(data []byte) (string, int) {
	if utf8.Valid(data) {
		return string(data), utf8.RuneCount(data)
	}
	s, exc := utf8Decode(data, "replace")
	if exc != nil {
		// unreachable for errors="replace", but keep a safe fallback
		return string(data), utf8.RuneCountInString(string(data))
	}
	return s, utf8.RuneCountInString(s)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
