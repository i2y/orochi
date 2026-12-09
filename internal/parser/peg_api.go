// Translated from CPython 3.14.6 Parser/peg_api.c and the compiler-flag
// definitions of Include/cpython/compile.h.

package parser

import (
	"bytes"
	"io"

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

type PyCompilerFlags struct {
	CfFlags          int
	CfFeatureVersion int
}

// ParserOptions carries what CPython reads from the interpreter state.
type ParserOptions struct {
	Warn            pyerr.WarnExplicitFunc
	IntMaxStrDigits int // zero means sys.int_info.default_max_str_digits, 4300
}

func applyParserOptions(p *Parser, opts *ParserOptions) {
	if opts == nil {
		return
	}
	p.Tok.Warn = opts.Warn
	if opts.IntMaxStrDigits != 0 {
		p.IntMaxStrDigits = opts.IntMaxStrDigits
	}
}

func tokenizerInitFailed(tok *tokenizer.State, filename string) *pyerr.Exception {
	if tok.Err == nil {
		return nil
	}
	p := &Parser{Tok: tok}
	_PyPegen_raise_tokenizer_init_error(p, filename)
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
		tok = tokenizer.FromString(str, execInput != 0, false)
	}
	tok.Filename = filename
	if exc := tokenizerInitFailed(tok, filename); exc != nil {
		return nil, exc
	}
	parserFlags := compute_parser_flags(flags)
	featureVersion := 14
	if flags != nil && flags.CfFlags&PyCF_ONLY_AST != 0 && flags.CfFeatureVersion != 0 {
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

func _PyPegen_run_parser_from_file_pointer(fp io.Reader, startRule int, filename, enc, ps1, ps2 string, flags *PyCompilerFlags, errcode *int, opts *ParserOptions) (ast.ModTy, *pyerr.Exception) {
	tok := tokenizer.FromFile(fp, enc, ps1, ps2)
	if ps1 != "" || ps2 != "" || filename == "<stdin>" {
		tok.FpInteractive = 1
	}
	tok.Filename = filename
	if exc := tokenizerInitFailed(tok, filename); exc != nil {
		return nil, exc
	}
	parserFlags := compute_parser_flags(flags)
	p := _PyPegen_Parser_New(tok, startRule, parserFlags, 14, errcode)
	applyParserOptions(p, opts)
	result := _PyPegen_run_parser(p)
	if result == nil {
		return nil, tok.Err
	}
	mod, _ := result.(ast.ModTy)
	return mod, nil
}

func _PyParser_ASTFromFile(fp io.Reader, filename, enc string, mode int, ps1, ps2 string, flags *PyCompilerFlags, errcode *int, opts *ParserOptions) (ast.ModTy, *pyerr.Exception) {
	return _PyPegen_run_parser_from_file_pointer(fp, mode, filename, enc, ps1, ps2, flags, errcode, opts)
}

// ParseFile parses a stream of source bytes. Encoding declarations in the
// stream apply, unlike ParseString's already-decoded UTF-8 fast paths.
func ParseFile(fp io.Reader, filename string, mode int, flags *PyCompilerFlags, opts *ParserOptions) (ast.ModTy, *pyerr.Exception) {
	return _PyParser_ASTFromFile(fp, filename, "", mode, "", "", flags, nil, opts)
}
