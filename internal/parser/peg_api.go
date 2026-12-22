// Translated from CPython 3.15.3 Parser/peg_api.c and the compiler-flag
// definitions of Include/cpython/compile.h.

package parser

import (
	"bufio"
	"bytes"
	"io"
	"math/big"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/tokenizer"
)

const (
	PyCF_SOURCE_IS_UTF8         = 0x0100
	PyCF_DONT_IMPLY_DEDENT      = 0x0200
	PyCF_ONLY_AST               = 0x0400
	PyCF_IGNORE_COOKIE          = 0x0800
	PyCF_TYPE_COMMENTS          = 0x1000
	PyCF_ALLOW_TOP_LEVEL_AWAIT  = 0x2000
	PyCF_ALLOW_INCOMPLETE_INPUT = 0x4000
	PyCF_OPTIMIZED_AST          = 0x8000 | PyCF_ONLY_AST
)

// PyCompilerFlags is C's PyCompilerFlags. CfFeatureVersion is the minor
// version of Python 3 whose grammar a parse with PyCF_ONLY_AST accepts.
// C's _PyCompilerFlags_INIT sets it to PY_MINOR_VERSION; a Go literal with
// PyCF_ONLY_AST must set it too, as its zero value is Python 3.0's grammar.
type PyCompilerFlags struct {
	CfFlags          int
	CfFeatureVersion int
}

// PY_MINOR_VERSION is the minor version of the Python whose grammar the
// parser translates, 3.15.
const PY_MINOR_VERSION = 15

// ParserOptions carries what CPython reads from the interpreter state.
type ParserOptions struct {
	Warn            pyerr.WarnExplicitFunc
	IntMaxStrDigits int // zero means sys.int_info.default_max_str_digits, 4300

	// ParseInt converts the decimal digits of a large int literal, which
	// takes long: a signal can interrupt it, as it interrupts
	// PyLong_FromString in C. nil: nothing interrupts the conversion.
	ParseInt func(digits string) (*big.Int, *pyerr.Exception)

	// Codecs decodes a source whose encoding is not UTF-8, latin-1 or ASCII
	// (the codec machinery that Parser/tokenizer reaches through
	// PyUnicode_Decode and io.open). nil: such an encoding is unknown.
	Codecs tokenizer.Codecs

	// ProgramText is _PyErr_ProgramDecodedTextObject: line lineno of the
	// file named filename, decoded from encoding ("" for NULL: the file's
	// own), with its newline; false where C returns NULL (no such file or
	// line). _PyPegen_raise_error_known_location asks for the text of a
	// SyntaxError in a Py_file_input parse, whatever its source. nil: the
	// text comes from the tokenizer's buffers.
	ProgramText func(filename string, lineno int, encoding string) (string, bool)

	// Normalize is a call of unicodedata.normalize("NFKC", id), of the
	// attribute that the module has then: C imports it for the first
	// identifier of a parse that is not ASCII. nil: the function itself.
	Normalize func(id string) (string, *pyerr.Exception)

	// Check is called once in 256 tokens. It returns the exception that ends
	// the parse of a long source, which nothing else stops: the interrupt of
	// the program or MemoryError. nil: no check.
	Check func() *pyerr.Exception

	// PromptWriter is where the interactive input of a file writes its
	// prompts: C's stderr, to which PyOS_StdioReadline writes them (nil:
	// os.Stderr). WriteStderr is PySys_WriteStderr, with which it writes
	// the newline at the end of the input (nil: os.Stderr).
	PromptWriter io.Writer
	WriteStderr  func(s string)

	// PyOSReadline, when not nil, is PyOS_Readline, with which the
	// interactive input of a file reads its lines (tokenizer.State
	// PyOSReadline); PromptWriter is then not used.
	PyOSReadline func(fp *bufio.Reader, prompt *string) ([]byte, bool)

	// UcnhashCAPI is _PyUnicode_GetNameCAPI as the \N escape of a string
	// calls it: it imports the unicodedata module the first time, and
	// returns the UnicodeError that the decoder raises when that fails. The
	// names themselves are read from pyunicode. nil: no import.
	UcnhashCAPI func() *pyerr.Exception

	// Module is tok->module of CPython 3.15: the module object that warning
	// attribution receives. It is opaque to this package.
	Module any
}

func applyParserOptions(p *Parser, opts *ParserOptions) {
	if opts == nil {
		return
	}
	p.Tok.Warn = opts.Warn
	if opts.Module != nil {
		p.Tok.Module = opts.Module
	}
	p.Tok.Codecs = opts.Codecs
	p.ProgramText = opts.ProgramText
	p.ParseInt = opts.ParseInt
	p.Check = opts.Check
	p.UcnhashCAPI = opts.UcnhashCAPI
	p.Normalize = opts.Normalize
	if opts.PromptWriter != nil {
		p.Tok.PromptWriter = opts.PromptWriter
	}
	p.Tok.PyOSReadline = opts.PyOSReadline
	p.Tok.WriteStderr = opts.WriteStderr
	if opts.IntMaxStrDigits != 0 {
		p.IntMaxStrDigits = opts.IntMaxStrDigits
	}
}

func tokenizerInitFailed(tok *tokenizer.State, filename string) *pyerr.Exception {
	if tok.Err == nil {
		return nil
	}
	tokenizer.RaiseInitError(tok, filename)
	return tok.Err
}

func _PyPegen_run_parser_from_string(str []byte, startRule int, filename string, flags *PyCompilerFlags, opts *ParserOptions) (ast.ModTy, *pyerr.Exception) {
	// orochi: C's str is NUL-terminated, so the tokenizer sees the source
	// up to its first NUL byte. Callers that must reject embedded NUL bytes
	// (compile(), exec() and eval() through _Py_SourceAsString) check before
	// they call the parser, as in CPython.
	if i := bytes.IndexByte(str, 0); i >= 0 {
		str = str[:i]
	}
	execInput := 0
	if startRule == Py_file_input {
		execInput = 1
	}
	var tok *tokenizer.State
	if flags != nil && flags.CfFlags&PyCF_IGNORE_COOKIE != 0 {
		tok = tokenizer.FromUTF8(string(str), execInput != 0, false)
	} else {
		var codecs tokenizer.Codecs
		if opts != nil {
			codecs = opts.Codecs
		}
		tok = tokenizer.FromString(str, execInput != 0, false, codecs)
	}
	tok.Filename = filename
	tok.FilenameSet = true
	if exc := tokenizerInitFailed(tok, filename); exc != nil {
		return nil, exc
	}
	parserFlags := compute_parser_flags(flags)
	featureVersion := PY_MINOR_VERSION
	if flags != nil && flags.CfFlags&PyCF_ONLY_AST != 0 {
		featureVersion = flags.CfFeatureVersion
	}
	p := _PyPegen_Parser_New(tok, startRule, parserFlags, featureVersion, nil)
	applyParserOptions(p, opts)
	result := _PyPegen_run_parser(p)
	if result == nil {
		return nil, tok.Err
	}
	mod, _ := result.(ast.ModTy)
	return mod, nil
}

func _PyParser_ASTFromString(str []byte, filename string, mode int, flags *PyCompilerFlags, opts *ParserOptions) (ast.ModTy, *pyerr.Exception) {
	return _PyPegen_run_parser_from_string(str, mode, filename, flags, opts)
}

// ParseString parses source bytes as compile(filename, mode) does.
func ParseString(source []byte, filename string, mode int, flags *PyCompilerFlags, opts *ParserOptions) (ast.ModTy, *pyerr.Exception) {
	return _PyParser_ASTFromString(source, filename, mode, flags, opts)
}

func _PyPegen_run_parser_from_file_pointer(fp io.Reader, startRule int, filename, enc string, ps1, ps2 *string, flags *PyCompilerFlags, errcode *int, interactiveSrc *[]byte, opts *ParserOptions) (ast.ModTy, *pyerr.Exception) {
	var codecs tokenizer.Codecs
	if opts != nil {
		codecs = opts.Codecs
	}
	tok := tokenizer.FromFile(fp, enc, ps1, ps2, codecs)
	if ps1 != nil || ps2 != nil || filename == "<stdin>" {
		tok.FpInteractive = 1
	}
	tok.Filename = filename
	tok.FilenameSet = true
	tok.Module = "__main__"
	if exc := tokenizerInitFailed(tok, filename); exc != nil {
		return nil, exc
	}
	parserFlags := compute_parser_flags(flags)
	p := _PyPegen_Parser_New(tok, startRule, parserFlags, PY_MINOR_VERSION, errcode)
	applyParserOptions(p, opts)
	result := _PyPegen_run_parser(p)
	if result == nil {
		return nil, tok.Err
	}
	mod, _ := result.(ast.ModTy)
	// orochi: the source is returned as bytes, of which the caller
	// makes the str (PyUnicode_FromString) that C makes here.
	if tok.FpInteractive != 0 && tok.InteractiveSrcStart != -1 && interactiveSrc != nil {
		*interactiveSrc = append([]byte{}, tok.InteractiveSrc[tok.InteractiveSrcStart:tok.InteractiveSrcEnd]...)
	}
	return mod, nil
}

func _PyParser_ASTFromFile(fp io.Reader, filename, enc string, mode int, ps1, ps2 *string, flags *PyCompilerFlags, errcode *int, opts *ParserOptions) (ast.ModTy, *pyerr.Exception) {
	return _PyPegen_run_parser_from_file_pointer(fp, mode, filename, enc, ps1, ps2, flags, errcode, nil, opts)
}

func _PyParser_InteractiveASTFromFile(fp io.Reader, filename, enc string, mode int, ps1, ps2 *string, flags *PyCompilerFlags, errcode *int, interactiveSrc *[]byte, opts *ParserOptions) (ast.ModTy, *pyerr.Exception) {
	return _PyPegen_run_parser_from_file_pointer(fp, mode, filename, enc, ps1, ps2, flags, errcode, interactiveSrc, opts)
}

// InteractiveASTFromFile is _PyParser_InteractiveASTFromFile without its
// audit event, which the caller raises: it parses fp from the start rule
// mode with the encoding enc ("" for NULL) and the prompts ps1 and ps2
// (nil for NULL), with which the tokenizer reads fp as interactive input.
// When the input ends before a statement it returns nil and sets *errcode
// to E_EOF. When the parse succeeds and the input is interactive, it sets
// *interactiveSrc to the source the tokenizer read.
func InteractiveASTFromFile(fp io.Reader, filename, enc string, mode int, ps1, ps2 *string, flags *PyCompilerFlags, errcode *int, interactiveSrc *[]byte, opts *ParserOptions) (ast.ModTy, *pyerr.Exception) {
	return _PyParser_InteractiveASTFromFile(fp, filename, enc, mode, ps1, ps2, flags, errcode, interactiveSrc, opts)
}

// ParseFile parses a stream of source bytes. Encoding declarations in the
// stream apply, unlike ParseString's already-decoded UTF-8 fast paths.
func ParseFile(fp io.Reader, filename string, mode int, flags *PyCompilerFlags, opts *ParserOptions) (ast.ModTy, *pyerr.Exception) {
	return _PyParser_ASTFromFile(fp, filename, "", mode, nil, nil, flags, nil, opts)
}
