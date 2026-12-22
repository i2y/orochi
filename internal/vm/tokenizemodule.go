// Translates Python/Python-tokenize.c and
// Python/clinic/Python-tokenize.c.h of CPython 3.14.6: the _tokenize
// module, whose TokenizerIter the tokenize module of the standard library
// runs over the readline of a source.
//
// orochi: how this differs from CPython:
//   - TokenizerIter is a static type, shared by all interpreters
//     (registerStaticType), with CPython's name, slots and flags (without
//     Py_TPFLAGS_HEAPTYPE) and its size for __basicsize__. CPython 3.14
//     makes it a heap type per module object with PyType_FromModuleAndSpec,
//     which orochi does not have yet. So its __flags__ lack
//     Py_TPFLAGS_HEAPTYPE (and have the flags that PyType_Ready gives
//     static types), __module__ is not in its __dict__, and every _tokenize
//     module object has the same type. The module state (tokenize_state)
//     holds the type, which is the same for every module object, so every
//     module object holds the package's state, tokenize_static_state, as in
//     itertoolsmodule.go. The module's traverse, clear and free functions
//     and tokenizeriter_dealloc, which release references, are not
//     translated.
//   - The tokenizer half of the iterator is internal/tokenizer's Iter
//     (iter.go): the tok_state of tokenizeriterobject, its fields done,
//     last_lineno, last_end_lineno and byte_col_offset_diff, and the part of
//     tokenizeriter_next that reads the token (_PyTokenizer_Get,
//     _get_col_offsets and the adjustments of extra_tokens).
//     tokenizeriter_next calls its Next and makes the Python objects: the
//     string of the token, its line, which it caches in last_line as
//     _get_current_line does, and the tuple.
//   - The Go tokenizer calls a Go function for each line (its
//     ReadlineFunc), where C's tok_readline_string calls the readline
//     object, checks its result, decodes bytes and copies the UTF-8 of the
//     str into the buffer. tokenizeriter_readline is the part with Python
//     objects, run on the thread state of the call of tokenizeriter_next
//     that runs the tokenizer; the tokenizer copies the UTF-8 it returns.
//     The tokenizer is given no encoding (tok->encoding is NULL in the Go
//     state), as its own decoding knows only UTF-8, Latin-1 and ASCII: the
//     iterator keeps the encoding and decodes with PyUnicode_Decode, as C
//     does (the encoding is a cstring, whose NULL differs from "").
//   - The exceptions that C's tokenizer raises (PyErr_SetObject and
//     PyErr_WarnExplicitObject in the lexer) are pyerr.Exceptions in the
//     Go tokenizer's state (tok.Err), which tokenizeriter_next raises
//     through the frontEnd of the call (pythonrun.go) and then clears: in C
//     the state never holds them, the thread state does. The SyntaxWarnings
//     of the tokenizer go through the same frontEnd.
//   - No critical section (Py_BEGIN_CRITICAL_SECTION), which is for the
//     free-threaded build.

package vm

import (
	"errors"
	"io"
	"strings"

	"github.com/i2y/orochi/internal/tokenizer"
)

// tokenize_state is the state of a _tokenize module object.
type tokenize_state struct {
	TokenizerIter *TypeObject
}

// tokenize_static_state is the state of every _tokenize module object
// (orochi: see the file's comment). It is not changed after the package's
// initialization, so the interpreters share it.
var tokenize_static_state = tokenize_state{TokenizerIter: &tokenizeriter_type}

// get_tokenize_state returns the state of the _tokenize module module.
func get_tokenize_state(ts *ThreadState, module Value) *tokenize_state {
	state, _ := PyModule_GetState(ts, module).(*tokenize_state)
	return state
}

/*[clinic input]
module _tokenizer
class _tokenizer.tokenizeriter "tokenizeriterobject *" "_tokenize_get_state_by_type(type)->TokenizerIter"
[clinic start generated code]*/

// tokenizeriter_type is _tokenize.TokenizerIter (orochi: a static type;
// see the file's comment).
var tokenizeriter_type TypeObject

// tokenizeriterobject is a _tokenize.TokenizerIter.
type tokenizeriterobject struct {
	Object
	// iter is the tokenizer of the iterator (orochi: see the file's
	// comment): C's tok (iter.Tok), done (iter.Done), last_lineno,
	// last_end_lineno and byte_col_offset_diff.
	iter *tokenizer.Iter

	/* Needed to cache line for performance */
	last_line Value

	// orochi: the Python objects of the tok_state, which the Go tokenizer
	// does not hold: tok->readline, tok->encoding (NULL when readline
	// returns str) and tok->filename.
	readline Value
	encoding cstring
	filename Value
	// ts is the thread state of the call of tokenizeriter_next that runs
	// the tokenizer, for tokenizeriter_readline (orochi: C's readline runs
	// on the current thread state).
	ts *ThreadState
	// running is set while tokenizeriter_next runs.
	running bool
}

// tokenizeriterobject_CAST returns the TokenizerIter op refers to.
func tokenizeriterobject_CAST(op Value) *tokenizeriterobject {
	return cast[tokenizeriterobject](op.O)
}

/*[clinic input]
@classmethod
_tokenizer.tokenizeriter.__new__ as tokenizeriter_new

    readline: object
    /
    *
    extra_tokens: bool
    encoding: str(c_default="NULL") = 'utf-8'
[clinic start generated code]*/

// tokenizeriter_new_impl makes a TokenizerIter that tokenizes the lines
// that readline returns: str, or with encoding, bytes in that encoding.
func tokenizeriter_new_impl(ts *ThreadState, type_ *TypeObject, readline Value,
	extra_tokens int, encoding cstring) Value {
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if op.IsNULL() {
		return NULL
	}
	self := tokenizeriterobject_CAST(op)
	filename := PyUnicode_FromString("<string>")
	if filename.IsNULL() {
		return NULL
	}
	// orochi: _PyTokenizer_FromReadline(readline, encoding, 1, 1) is the
	// tokenizer's NewIter, which also sets tok->filename, tok_extra_tokens
	// and the fields that follow here. Its readline is
	// tokenizeriter_readline, which calls readline and decodes with
	// encoding, so the tokenizer is given no encoding (see the file's
	// comment).
	self.readline = readline
	self.encoding = encoding
	self.iter = tokenizer.NewIter(self.tokenizeriter_readline, extra_tokens != 0)
	self.filename = filename
	self.iter.Done = 0

	self.last_line = NULL
	self.iter.ByteColOffsetDiff = 0
	self.iter.LastLineno = 0
	self.iter.LastEndLineno = 0

	return op
}

// tokenizeriter_readline_failed is the error that tokenizeriter_readline
// returns with an exception set, where tok_readline_string calls
// _PyTokenizer_error_ret and returns 0.
var tokenizeriter_readline_failed = errors.New("_tokenize: readline raised an exception")

// tokenizeriter_readline returns the next line of the source of self in
// UTF-8: the part of tok_readline_string
// (Parser/tokenizer/readline_tokenizer.c) that calls tok->readline and
// makes its result UTF-8, which the tokenizer copies into its buffer.
//
// orochi: it returns io.EOF where tok_readline_string returns 1 without
// reading (readline raised StopIteration), and
// tokenizeriter_readline_failed with the exception set where it calls
// _PyTokenizer_error_ret and returns 0, which the tokenizer then does. The
// UTF-8 is valid (PyUnicode_AsUTF8AndCheck rejects a lone surrogate, as
// PyUnicode_AsUTF8AndSize does), so _PyTokenizer_ensure_utf8, which the
// tokenizer runs on it since tok->encoding is NULL in the Go state, passes.
func (self *tokenizeriterobject) tokenizeriter_readline() ([]byte, error) {
	ts := self.ts
	var line Value
	// orochi: a readline that is a builtin function can go on without end, and
	// a loop of Go code over the tokens has no other check.
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return nil, tokenizeriter_readline_failed
	}
	raw_line := PyObject_CallNoArgs(ts, self.readline)
	if raw_line.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
			PyErr_Clear(ts)
			return nil, io.EOF
		}
		return nil, tokenizeriter_readline_failed
	}
	if !self.encoding.isNULL() {
		if !PyBytes_Check(raw_line) {
			PyErr_Format(ts, PyExc_TypeError, "readline() returned a non-bytes object")
			return nil, tokenizeriter_readline_failed
		}
		line = PyUnicode_Decode(ts, PyBytes_AS_STRING(raw_line), self.encoding, cstr("replace"))
		if line.IsNULL() {
			return nil, tokenizeriter_readline_failed
		}
	} else {
		if !PyUnicode_Check(raw_line) {
			PyErr_Format(ts, PyExc_TypeError, "readline() returned a non-string object")
			return nil, tokenizeriter_readline_failed
		}
		line = raw_line
	}
	buf, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(line))
	if !ok {
		return nil, tokenizeriter_readline_failed
	}
	return []byte(buf), nil
}

// _tokenizer_error raises the exception of the error that the tokenizer of
// it stopped at (tok->done), unless one is set already.
//
// orochi: the tokenizer's Iter has a translation of it too (iter.go),
// whose result its Next returns: a pyerr.Exception, which cannot be the
// exception that PyErr_SyntaxLocationObject makes for E_EOF (a SyntaxError
// of one argument whose location is in its attributes), nor the
// MemoryError that PyUnicode_DecodeUTF8 raises for the negative size of a
// buffer that _PyTokenizer_error_ret freed. So tokenizeriter_next raises
// this one, which reads the Go state as C reads the tok_state: the
// pointers are indices of tok.Buf, -1 for NULL.
func _tokenizer_error(ts *ThreadState, it *tokenizeriterobject) int {
	if PyErr_Occurred(ts) != nil {
		return -1
	}

	var msg string
	errtype := PyExc_SyntaxError
	tok := it.iter.Tok
	switch tok.Done {
	case tokenizer.E_TOKEN:
		msg = "invalid token"
	case tokenizer.E_EOF:
		PyErr_SetString(ts, PyExc_SyntaxError, "unexpected EOF in multi-line statement")
		col_offset := tok.Inp - tok.BufPos
		if col_offset < 0 {
			col_offset = 0
		}
		PyErr_SyntaxLocationObject(ts, it.filename, tok.Lineno, col_offset)
		return -1
	case tokenizer.E_DEDENT:
		msg = "unindent does not match any outer indentation level"
		errtype = PyExc_IndentationError
	case tokenizer.E_INTR:
		if PyErr_Occurred(ts) == nil {
			PyErr_SetNone(ts, PyExc_KeyboardInterrupt)
		}
		return -1
	case tokenizer.E_NOMEM:
		PyErr_NoMemory(ts)
		return -1
	case tokenizer.E_TABSPACE:
		errtype = PyExc_TabError
		msg = "inconsistent use of tabs and spaces in indentation"
	case tokenizer.E_TOODEEP:
		errtype = PyExc_IndentationError
		msg = "too many levels of indentation"
	case tokenizer.E_LINECONT:
		msg = "unexpected character after line continuation character"
	default:
		msg = "unknown tokenization error"
	}

	var errstr, error_line, tmp, value Value
	var offset int

	size := tok.Inp - tok.BufPos
	size -= 1 // Remove the newline character from the end of the line
	// orochi: C's PyUnicode_DecodeUTF8 raises MemoryError for a negative
	// size (unicode_decode_utf8 takes it for a size past
	// PY_SSIZE_T_MAX), which is the size here when tok->inp ==
	// tok->buf: an empty buffer, or the NULL buffer of a tokenizer that
	// _PyTokenizer_error_ret stopped.
	if size < 0 {
		PyErr_NoMemory(ts)
		return -1
	}
	error_line = PyUnicode_DecodeUTF8(ts, string(tok.Buf[tok.BufPos:tok.BufPos+size]), cstr("replace"))
	if error_line.IsNULL() {
		return -1
	}

	offset = _PyPegen_byte_offset_to_character_offset(ts, error_line, tok.Inp-tok.BufPos)
	if offset == -1 {
		return -1
	}
	tmp = PyTuple_Pack(it.filename, PyLong_FromSsize_t(tok.Lineno), PyLong_FromSsize_t(offset),
		error_line, Py_None, Py_None)

	errstr = PyUnicode_FromString(msg)

	value = PyTuple_Pack(errstr, tmp)

	PyErr_SetObject(ts, errtype, value)
	return 0
}

// _PyPegen_byte_offset_to_character_offset_raw returns the number of
// characters of the first col_offset bytes of the UTF-8 str (cut at its
// first NUL, whose byte may be counted), decoded with "replace".
//
// orochi: Parser/pegen.c's, which only Python-tokenize.c uses outside the
// parser; the parser package keeps its translation unexported. str is the
// C string with its terminating NUL.
func _PyPegen_byte_offset_to_character_offset_raw(ts *ThreadState, str string, col_offset int) int {
	len_ := strings.IndexByte(str, 0) // strlen(str)
	if len_ < 0 {
		len_ = len(str)
	}
	if col_offset > len_+1 {
		col_offset = len_ + 1
	}
	if col_offset > len(str) {
		// orochi: never: str has its NUL.
		col_offset = len(str)
	}
	text := PyUnicode_DecodeUTF8(ts, str[:col_offset], cstr("replace"))
	if text.IsNULL() {
		return -1
	}
	size := PyUnicode_GET_LENGTH(asStr(text))
	return size
}

// _PyPegen_byte_offset_to_character_offset returns the number of characters
// of the first col_offset bytes of the UTF-8 of the str line (Parser/pegen.c;
// orochi: see _PyPegen_byte_offset_to_character_offset_raw).
func _PyPegen_byte_offset_to_character_offset(ts *ThreadState, line Value, col_offset int) int {
	str := PyUnicode_AsUTF8(asStr(line)) + "\x00"
	return _PyPegen_byte_offset_to_character_offset_raw(ts, str, col_offset)
}

// tokenizeriter_next returns the next token of the iterator op as the tuple
// (type, string, (lineno, col_offset), (end_lineno, end_col_offset), line).
//
// orochi: a readline or a warning that takes a token of the iterator that
// called it, or another thread that does so meanwhile, would change the state
// that the tokenizer works on. It raises ValueError, as a generator that is
// already executing does. C has a critical section here, which does nothing in
// the build with the GIL.
func tokenizeriter_next(ts *ThreadState, op Value) Value {
	it := tokenizeriterobject_CAST(op)
	if it.running {
		PyErr_SetString(ts, PyExc_ValueError, "TokenizerIter already executing")
		return NULL
	}
	it.running = true
	res := tokenizeriter_next_impl(ts, it)
	it.running = false
	it.ts = nil
	return res
}

func tokenizeriter_next_impl(ts *ThreadState, it *tokenizeriterobject) Value {
	// orochi: the readline and the warnings of the tokenizer run on the
	// thread state of this call (see the file's comment). The fields read
	// here are those that _get_current_line and tokenizeriter_next read
	// before the token changes them.
	it.ts = ts
	fe := newFrontEnd(ts)
	it.iter.Tok.Warn = fe.warn
	done := it.iter.Done
	last_lineno := it.iter.LastLineno

	token, err := it.iter.Next()
	if err != nil && err != io.EOF {
		// type == ERRORTOKEN
		if PyErr_Occurred(ts) == nil {
			if it.iter.Tok.Err != nil {
				// orochi: the exception of the lexer, which C's lexer
				// raises (see the file's comment).
				fe.raise(it.iter.Tok.Err, it.filename)
			} else {
				_tokenizer_error(ts, it)
			}
		}
		it.iter.Tok.Err = nil
		return NULL
	}
	if err == io.EOF {
		if done != 0 {
			// it->done
			PyErr_SetString(ts, PyExc_StopIteration, "EOF")
			return NULL
		}
		// orochi: Next returns io.EOF too for the ENDMARKER of a source
		// that has no line, without extra_tokens, where C's
		// _get_current_line returns last_line, still NULL, since
		// tok->lineno is last_lineno, zero: tokenizeriter_next returns NULL
		// without an exception (and sets done, as Next does).
		return NULL
	}
	// PyUnicode_FromStringAndSize(token.start, token.end - token.start), or
	// the empty string for a token without its text.
	str := PyUnicode_DecodeUTF8(ts, token.String, cstring{})
	if str.IsNULL() {
		return NULL
	}

	// orochi: the type of the token after Next's adjustments, which keep
	// ENDMARKER and DEDENT.
	is_trailing_token := false
	if token.Type == tokenizer.ENDMARKER || (token.Type == tokenizer.DEDENT && it.iter.Tok.Done == tokenizer.E_EOF) {
		is_trailing_token = true
	}

	var line Value
	if it.iter.Tok.TokExtraTokens != 0 && is_trailing_token {
		line = unicode_empty.value() // Py_GetConstant(Py_CONSTANT_EMPTY_STR)
	} else if it.iter.Tok.Lineno != last_lineno {
		// _get_current_line: Line has changed since last token, so we fetch
		// the new line and cache it in the iter object. orochi: Next
		// decoded it ("replace") and reset byte_col_offset_diff.
		line = PyUnicode_FromString(token.Line)
		it.last_line = line
	} else {
		line = it.last_line
	}
	if line.IsNULL() {
		return NULL
	}

	return PyTuple_Pack(PyLong_FromLong(int64(token.Type)), str,
		PyTuple_Pack(PyLong_FromSsize_t(token.SRow), PyLong_FromSsize_t(token.SCol)),
		PyTuple_Pack(PyLong_FromSsize_t(token.ERow), PyLong_FromSsize_t(token.ECol)),
		line)
}

var tokenizeriter_new_parser = _PyArg_Parser{keywords: []string{"", "extra_tokens", "encoding"}, fname: "tokenizeriter"}

// tokenizeriter_new is TokenizerIter.__new__: the parsing that Argument
// Clinic generates.
func tokenizeriter_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [3]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	noptargs := nargs - 2
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	var readline Value
	var extra_tokens int
	encoding := cstring{} // NULL
	var encoding_str string
	var ok bool

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &tokenizeriter_new_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 1 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	readline = fastargs[0]
	extra_tokens = PyObject_IsTrue(ts, fastargs[1])
	if extra_tokens < 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !PyUnicode_Check(fastargs[2]) {
		_PyArg_BadArgument(ts, "tokenizeriter", "argument 'encoding'", "str", fastargs[2])
		goto exit
	}
	// PyUnicode_AsUTF8AndSize
	encoding_str, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(fastargs[2]))
	if !ok {
		goto exit
	}
	if strings.IndexByte(encoding_str, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		goto exit
	}
	encoding = cstr(encoding_str)
skip_optional_kwonly:
	return_value = tokenizeriter_new_impl(ts, type_, readline, extra_tokens, encoding)

exit:
	return return_value
}

func init() {
	tokenizeriter_type = TypeObject{
		TpName:      "_tokenize.TokenizerIter",
		TpBasicsize: 64, // sizeof(tokenizeriterobject)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE,
		TpIter:      PyObject_SelfIter,
		TpIternext:  tokenizeriter_next,
		TpNew:       tokenizeriter_new,
		layout:      layoutOf[tokenizeriterobject](0),
	}
	registerStaticType(&tokenizeriter_type)
}

// tokenizemodule_exec fills in the _tokenize module m.
func tokenizemodule_exec(ts *ThreadState, m Value) int {
	// orochi: the state of the module is the package's, which holds the
	// static type (see the file's comment), where C allocates m_size bytes
	// of state for each module object and makes the type from its spec
	// with PyType_FromModuleAndSpec.
	PyModule_SetState(m, &tokenize_static_state)
	state := get_tokenize_state(ts, m)
	if state == nil {
		return -1
	}

	if PyModule_AddType(ts, m, state.TokenizerIter) < 0 {
		return -1
	}

	return 0
}

// _tokenizemodule is the definition of the _tokenize module. Its methods
// are none (tokenize_methods has only the sentinel).
var _tokenizemodule = PyModuleDef{
	MName:  "_tokenize",
	MExec:  tokenizemodule_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// PyInit__tokenize makes the _tokenize module.
func PyInit__tokenize(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_tokenizemodule)
}

func init() {
	PyImport_AppendInittab("_tokenize", PyInit__tokenize)
}
