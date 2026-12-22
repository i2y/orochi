// Translated from CPython 3.15.3 Parser/pegen.h: the parser's types, and its
// macros and inline functions as functions.

package parser

import (
	"math/big"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/tokenizer"
)

// The flags of _PyPegen_Parser_New.
const (
	PyPARSE_DONT_IMPLY_DEDENT      = 0x0002
	PyPARSE_IGNORE_COOKIE          = 0x0010
	PyPARSE_BARRY_AS_BDFL          = 0x0020
	PyPARSE_TYPE_COMMENTS          = 0x0040
	PyPARSE_ALLOW_INCOMPLETE_INPUT = 0x0100
)

// The start rules (Include/compile.h).
const (
	Py_single_input    = 256
	Py_file_input      = 257
	Py_eval_input      = 258
	Py_func_type_input = 345
)

// The types of the exceptions the parser raises.
//
// orochi: pyerr.Exception names its type; CPython passes the type object.
const (
	PyExc_SyntaxError               = "SyntaxError"
	PyExc_IndentationError          = "IndentationError"
	PyExc_TabError                  = "TabError"
	PyExc_IncompleteInputError      = "_IncompleteInputError"
	PyExc_MemoryError               = "MemoryError"
	PyExc_ValueError                = "ValueError"
	PyExc_OverflowError             = "OverflowError"
	PyExc_UnicodeError              = "UnicodeError"
	PyExc_UnicodeDecodeError        = "UnicodeDecodeError"
	PyExc_LookupError               = "LookupError"
	PyExc_SyntaxWarning             = "SyntaxWarning"
	PyExc_DeprecationWarning        = "DeprecationWarning"
	PyExc_RuntimeWarning            = "RuntimeWarning"
	PyExc_KeyboardInterrupt         = "KeyboardInterrupt"
	PyExc_UnicodeEncodeError        = "UnicodeEncodeError"
	PyExc_SystemError               = "SystemError"
	PyExc_RecursionError            = "RecursionError"
	PyExc_PendingDeprecationWarning = "PendingDeprecationWarning"
)

// CURRENT_POS stands for the parser's current position in error locations.
const CURRENT_POS = -5

// TOK_GET_MODE returns the tokenizer's current mode.
func TOK_GET_MODE(tok *tokenizer.State) *tokenizer.Mode {
	return &tok.TokModeStack[tok.TokModeStackIndex]
}

// TOK_GET_STRING_PREFIX returns the prefix of the f- or t-string being read.
func TOK_GET_STRING_PREFIX(tok *tokenizer.State) byte {
	if TOK_GET_MODE(tok).StringKind == tokenizer.TSTRING {
		return 't'
	}
	return 'f'
}

// Memo is a memoized result of a rule at a token.
type Memo struct {
	Type int
	Node any
	Mark int
	Next *Memo
}

// Token is a token the parser has read.
type Token struct {
	Type int
	// Bytes is the token's text. orochi: C's bytes object.
	Bytes string
	Level int
	// orochi: the location is an ast.Loc, so a Token is located as nodes are.
	ast.Loc
	Memo *Memo
	// Metadata is the source of an f-string's replacement field, or nil.
	Metadata *string
}

// KeywordToken is a keyword and its token type.
type KeywordToken struct {
	Str  string
	Type int
}

// type_ignore_comment is an item of growable_comment_array.
type type_ignore_comment struct {
	Lineno  int
	Comment string // The " <tag>" in "# type: ignore <tag>"
}

// location is a location in the source.
type location struct {
	Lineno       int
	ColOffset    int
	EndLineno    int
	EndColOffset int
}

// Parser is the state of the parser.
type Parser struct {
	Tok    *tokenizer.State
	Tokens []*Token
	Mark   int
	Fill   int
	// orochi: Size is len(Tokens) in C; Tokens grows as a slice.
	Keywords          [][]KeywordToken
	SoftKeywords      []string
	NKeywordLists     int
	StartRule         int
	Errcode           *int
	ParsingStarted    int
	StartingLineno    int
	StartingColOffset int
	ErrorIndicator    int
	Flags             int
	FeatureVersion    int
	// TypeIgnoreComments is C's growable_comment_array.
	TypeIgnoreComments []type_ignore_comment
	KnownErrToken      *Token
	Level              int
	CallInvalidRules   int
	Debug              int
	LastStmtLocation   location
	// orochi: the integer digit limit of the interpreter, carried here
	// because parsenumber reads it in CPython.
	IntMaxStrDigits int
	// ParseInt: see ParserOptions.
	ParseInt    func(digits string) (*big.Int, *pyerr.Exception)
	UcnhashCAPI func() *pyerr.Exception // see ParserOptions
	Check       func() *pyerr.Exception // see ParserOptions
	// ProgramText: see ParserOptions.
	ProgramText func(filename string, lineno int, encoding string) (string, bool)
	// Normalize is C's normalize: see ParserOptions.
	Normalize func(id string) (string, *pyerr.Exception)
}

// PyErr_Occurred returns the exception being raised, or nil.
//
// orochi: CPython keeps it in the thread state. The parser keeps it in its
// tokenizer's state, where the tokenizer raises, so both share one slot as
// they share the thread state in CPython.
func PyErr_Occurred(p *Parser) *pyerr.Exception {
	return p.Tok.Err
}

// PyErr_Clear clears the exception being raised.
func PyErr_Clear(p *Parser) {
	p.Tok.Err = nil
}

// CmpopExprPair is a comparison operator and its right operand.
type CmpopExprPair struct {
	Cmpop ast.CmpopTy
	Expr  ast.ExprTy
}

// KeyValuePair is a key and a value of a dict display.
type KeyValuePair struct {
	Key   ast.ExprTy
	Value ast.ExprTy
}

// KeyPatternPair is a key and a pattern of a mapping pattern.
type KeyPatternPair struct {
	Key     ast.ExprTy
	Pattern ast.PatternTy
}

// NameDefaultPair is a parameter and its default.
type NameDefaultPair struct {
	Arg   ast.ArgTy
	Value ast.ExprTy
}

// SlashWithDefault holds the positional-only parameters with a default.
type SlashWithDefault struct {
	PlainNames        ast.AsdlArgSeq
	NamesWithDefaults ast.AsdlSeq // asdl_seq* of NameDefaultsPair's
}

// StarEtc holds the parameters after the positional ones.
type StarEtc struct {
	Vararg     ast.ArgTy
	Kwonlyargs ast.AsdlSeq // asdl_seq* of NameDefaultsPair's
	Kwarg      ast.ArgTy
}

// AugOperator is the operator of an augmented assignment.
type AugOperator struct {
	Kind ast.OperatorTy
}

// KeywordOrStarred is a keyword argument or a starred argument.
type KeywordOrStarred struct {
	Element   any
	IsKeyword int
}

// ResultTokenWithMetadata is a result with the source text of an f-string's
// replacement field.
type ResultTokenWithMetadata struct {
	Result   any
	Metadata *string
}

// TARGETS_TYPE is the kind of assignment target being checked.
type TARGETS_TYPE int

const (
	STAR_TARGETS TARGETS_TYPE = iota
	DEL_TARGETS
	FOR_TARGETS
)

// located is what has a location: a Token or a node with attributes.
//
// orochi: the RAISE_* macros of C read the fields of either.
type located interface {
	GetLoc() *ast.Loc
}

func _PyPegen_tokens_are_adjacent(a, b *Token) int {
	if a.EndLineno == b.Lineno && a.EndColOffset == b.ColOffset {
		return 1
	}
	return 0
}

// RAISE_ERROR_KNOWN_LOCATION raises errtype at a location with 0-based
// columns.
func RAISE_ERROR_KNOWN_LOCATION(p *Parser, errtype string, lineno, col_offset, end_lineno, end_col_offset int, errmsg string, va ...any) any {
	_col_offset := CURRENT_POS
	if col_offset != CURRENT_POS {
		_col_offset = col_offset + 1
	}
	_end_col_offset := CURRENT_POS
	if end_col_offset != CURRENT_POS {
		_end_col_offset = end_col_offset + 1
	}
	_PyPegen_raise_error_known_location(p, errtype, lineno, _col_offset, end_lineno, _end_col_offset, errmsg, va)
	return nil
}

func RAISE_SYNTAX_ERROR(p *Parser, msg string, va ...any) any {
	return _PyPegen_raise_error(p, PyExc_SyntaxError, 0, msg, va...)
}

func RAISE_INDENTATION_ERROR(p *Parser, msg string, va ...any) any {
	return _PyPegen_raise_error(p, PyExc_IndentationError, 0, msg, va...)
}

func RAISE_SYNTAX_ERROR_ON_NEXT_TOKEN(p *Parser, msg string, va ...any) any {
	return _PyPegen_raise_error(p, PyExc_SyntaxError, 1, msg, va...)
}

func RAISE_SYNTAX_ERROR_KNOWN_RANGE(p *Parser, a, b located, msg string, va ...any) any {
	return RAISE_ERROR_KNOWN_LOCATION(p, PyExc_SyntaxError, a.GetLoc().Lineno, a.GetLoc().ColOffset, b.GetLoc().EndLineno, b.GetLoc().EndColOffset, msg, va...)
}

func RAISE_SYNTAX_ERROR_KNOWN_LOCATION(p *Parser, a located, msg string, va ...any) any {
	return RAISE_ERROR_KNOWN_LOCATION(p, PyExc_SyntaxError, a.GetLoc().Lineno, a.GetLoc().ColOffset, a.GetLoc().EndLineno, a.GetLoc().EndColOffset, msg, va...)
}

func RAISE_SYNTAX_ERROR_STARTING_FROM(p *Parser, a located, msg string, va ...any) any {
	return RAISE_ERROR_KNOWN_LOCATION(p, PyExc_SyntaxError, a.GetLoc().Lineno, a.GetLoc().ColOffset, CURRENT_POS, CURRENT_POS, msg, va...)
}

func RAISE_SYNTAX_ERROR_INVALID_TARGET(p *Parser, type_ TARGETS_TYPE, e ast.ExprTy) any {
	return _RAISE_SYNTAX_ERROR_INVALID_TARGET(p, type_, e)
}

// CHECK_CALL sets the error indicator when a helper returns NULL, as
// CHECK(type, result) does. orochi: Go has no void * to cast through, so
// there is one function for results of interface and pointer types and one
// (CHECK_CALL_seq) for sequences.
func CHECK_CALL[T comparable](p *Parser, result T) T {
	var zero T
	if result == zero {
		// assert(PyErr_Occurred())
		p.ErrorIndicator = 1
	}
	return result
}

// CHECK_CALL_seq is CHECK_CALL for sequences.
func CHECK_CALL_seq[T any](p *Parser, result []T) []T {
	if result == nil {
		p.ErrorIndicator = 1
	}
	return result
}

// CHECK_CALL_NULL_ALLOWED is CHECK_NULL_ALLOWED, for helpers that may return
// NULL without an error. Example: _PyPegen_seq_extract_starred_exprs.
func CHECK_CALL_NULL_ALLOWED[T comparable](p *Parser, result T) T {
	var zero T
	if result == zero && PyErr_Occurred(p) != nil {
		p.ErrorIndicator = 1
	}
	return result
}

// CHECK_CALL_NULL_ALLOWED_seq is CHECK_CALL_NULL_ALLOWED for sequences.
func CHECK_CALL_NULL_ALLOWED_seq[T any](p *Parser, result []T) []T {
	if result == nil && PyErr_Occurred(p) != nil {
		p.ErrorIndicator = 1
	}
	return result
}

func _RAISE_SYNTAX_ERROR_INVALID_TARGET(p *Parser, type_ TARGETS_TYPE, e ast.ExprTy) any {
	invalid_target := CHECK_CALL_NULL_ALLOWED(p, _PyPegen_get_invalid_target(e, type_))
	if invalid_target != nil {
		var msg string
		if type_ == STAR_TARGETS || type_ == FOR_TARGETS {
			msg = "cannot assign to %s"
		} else {
			msg = "cannot delete %s"
		}
		return RAISE_SYNTAX_ERROR_KNOWN_LOCATION(p, invalid_target, msg, _PyPegen_get_expr_name(invalid_target))
	}
	return nil
}

// PyPegen_last_item returns the last item of seq.
func PyPegen_last_item[T any](seq []T) T {
	return seq[len(seq)-1]
}

// PyPegen_first_item returns the first item of seq.
func PyPegen_first_item[T any](seq []T) T {
	return seq[0]
}

// NEW_TYPE_COMMENT returns the type comment of the token tc, or nil.
func NEW_TYPE_COMMENT(p *Parser, tc *Token) *string {
	if tc == nil {
		return nil
	}
	bytes := tc.Bytes
	tco := _PyPegen_new_type_comment(p, bytes)
	if tco == nil {
		p.ErrorIndicator = 1 // Inline CHECK_CALL
		return nil
	}
	return tco
}

// INVALID_VERSION_CHECK raises a SyntaxError when node needs a newer Python
// than p.FeatureVersion, as CHECK_VERSION(type, version, msg, node) does.
func INVALID_VERSION_CHECK[T comparable](p *Parser, version int, msg string, node T) T {
	var zero T
	if node == zero {
		p.ErrorIndicator = 1 // Inline CHECK_CALL
		return zero
	}
	if p.FeatureVersion < version {
		p.ErrorIndicator = 1
		RAISE_SYNTAX_ERROR(p, "%s only supported in Python 3.%i and greater", msg, version)
		return zero
	}
	return node
}

// INVALID_VERSION_CHECK_seq is INVALID_VERSION_CHECK for sequences.
func INVALID_VERSION_CHECK_seq[T any](p *Parser, version int, msg string, node []T) []T {
	if node == nil {
		p.ErrorIndicator = 1 // Inline CHECK_CALL
		return nil
	}
	if p.FeatureVersion < version {
		p.ErrorIndicator = 1
		RAISE_SYNTAX_ERROR(p, "%s only supported in Python 3.%i and greater", msg, version)
		return nil
	}
	return node
}
