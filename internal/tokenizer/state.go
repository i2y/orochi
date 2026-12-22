// Translates Parser/lexer/state.c and Parser/lexer/state.h from CPython 3.15.3.
package tokenizer

import (
	"bufio"
	"io"

	"github.com/i2y/orochi/internal/pyerr"
)

const (
	MAXINDENT       = 100 // Max indentation level
	MAXLEVEL        = 200 // Max parentheses level
	MAXFSTRINGLEVEL = 150 // Max f-string nesting level
)

func INSIDE_FSTRING(tok *State) bool { return tok.TokModeStackIndex > 0 }
func INSIDE_FSTRING_EXPR(mode *Mode) bool {
	return mode.CurlyBracketExprStartDepth >= 0
}
func INSIDE_FSTRING_EXPR_AT_TOP(mode *Mode) bool {
	return mode.CurlyBracketDepth-mode.CurlyBracketExprStartDepth == 1
}

const (
	STATE_INIT = iota
	STATE_SEEK_CODING
	STATE_NORMAL
)

const (
	// Normal mode of operation: return a new token when asked in interactive mode.
	IUNDERFLOW_NORMAL = iota
	// Forcefully return ENDMARKER when asked for a new token in interactive mode.
	IUNDERFLOW_STOP
)

// Token translates struct token. Start and End are offsets into State.Buf,
// and -1 represents C's NULL. Columns are byte-based, as in C.
type Token struct {
	Level                                      int
	Lineno, ColOffset, EndLineno, EndColOffset int
	Start, End                                 int
	Metadata                                   *string // C's metadata (a str); nil for NULL
}

const (
	TOK_REGULAR_MODE = iota
	TOK_FSTRING_MODE
)

const (
	FSTRING = iota
	TSTRING
)

const MAX_EXPR_NESTING = 3

// Mode translates tokenizer_mode.
type Mode struct {
	Kind int

	CurlyBracketDepth          int
	CurlyBracketExprStartDepth int

	Quote          byte
	QuoteSize      int
	Raw            int
	Start          int
	MultiLineStart int
	FirstLine      int

	StartOffset          int
	MultiLineStartOffset int

	// LastExprStart is the offset in State.Buf just after the opening brace
	// of the current interpolation, or -1. State.Buf is retained while
	// INSIDE_FSTRING(tok), as CPython 3.15 requires of tok->buf.
	LastExprStart       int
	LastExprStartOffset int
	InDebug             int
	InFormatSpec        int

	StringKind int
}

// ReadlineFunc returns the next input line. io.EOF plays the role of
// StopIteration. With enc == "" the bytes are a Python str's UTF-8;
// otherwise they are bytes in that encoding.
type ReadlineFunc func() ([]byte, error)

// State translates struct tok_state. Buf is the backing input buffer; unlike
// C, its address never moves. All pointer-valued integer fields are offsets
// into Buf (or, for InteractiveSrcStart/End, into InteractiveSrc), with -1
// for NULL. BufPos is C's tok->buf pointer: it cannot be named Buf because
// the backing slice itself must be State.Buf for token offsets.
type State struct {
	// Input state; BufPos <= Cur <= Inp <= End. Buf normally has a NUL byte
	// at Inp, mirroring the terminator C relies on.
	Buf    []byte
	BufPos int // orochi: represents C's buf pointer; see the type comment.
	Cur    int
	Inp    int

	FpInteractive       int
	InteractiveSrc      []byte // orochi: backing store for the two fields below.
	InteractiveSrcStart int
	InteractiveSrcEnd   int
	End                 int
	Start               int
	Done                int

	FP           io.Reader
	Tabsize      int
	Indent       int
	Indstack     []int // orochi: these stacks grow (setStack), since C does not clear its arrays
	Atbol        int
	Pendin       int
	Prompt       *string   // nil for C's NULL
	NextPrompt   *string   // nil for C's NULL
	PromptWriter io.Writer // orochi: where interactive prompts are written.
	// orochi: PyOSReadline is PyOS_Readline (Parser/myreadline.c), with which
	// the interactive input reads a line of fp, C's FILE, which is the
	// tokenizer's reader of its file, after writing the prompt (nil:
	// none): the line with its newline, an empty line at the end of the
	// input, or false for C's NULL, when the read was interrupted or
	// failed (E_INTR). nil: the prompt goes to PromptWriter and the line
	// is read as fgets reads it, uninterrupted.
	PyOSReadline func(fp *bufio.Reader, prompt *string) ([]byte, bool)
	// orochi: WriteStderr is PySys_WriteStderr, with which the
	// interactive input writes the newline at its end; nil writes to
	// os.Stderr.
	WriteStderr func(s string)

	Lineno            int
	FirstLineno       int
	StartingColOffset int
	ColOffset         int
	Level             int

	Parenstack       []byte
	Parenlinenostack []int
	Parencolstack    []int
	Filename         string
	// FilenameSet tells that Filename is set, as C's tok->filename is not
	// NULL. A syntax error raised before it is set has None for its filename.
	FilenameSet bool
	Module      any

	Altindstack []int

	DecodingState  int
	DecodingErred  int
	Encoding       string
	ContLine       int
	LineStart      int
	MultiLineStart int

	// orochi: the Python objects decoding_readline and decoding_buffer are
	// represented internally by the file reader's decoder state.
	Readline ReadlineFunc
	Enc      string
	Str      int
	Input    []byte

	TypeComments int

	InteractiveUnderflow int
	Underflow            func(tok *State) int

	ReportWarnings int
	BarryAsBdfl    int

	TokModeStack      []*Mode // orochi: pointers, which stay good when the stack grows
	TokModeStackIndex int
	TokExtraTokens    int
	CommentNewline    int
	ImplicitNewline   int

	// Err is the Python exception that corresponds to the C exception state.
	// Constructors that would return NULL in C return a State with Err set.
	Err  *pyerr.Exception
	Warn pyerr.WarnExplicitFunc

	// Codecs decodes the source encodings that the tokenizer does not (see
	// Codecs). nil: only UTF-8, latin-1 and ASCII.
	Codecs Codecs

	// orochi: private io.Reader bookkeeping for file input. FILE* buffering
	// is part of the input implementation, not of tok_state's public shape.
	file *fileReader
}

/* Never change this */
const TABSIZE = 8

// setStack sets the item i of a stack, which has at least i items.
func setStack[T any](stack *[]T, i int, v T) {
	if i == len(*stack) {
		*stack = append(*stack, v)
	} else {
		(*stack)[i] = v
	}
}

/* Create and initialize a new tok_state structure */
func _PyTokenizer_tok_new() *State {
	tok := &State{}
	tok.Buf = nil
	tok.BufPos = -1
	tok.Cur = -1
	tok.Inp = -1
	tok.FpInteractive = 0
	tok.InteractiveSrcStart = -1
	tok.InteractiveSrcEnd = -1
	tok.Start = -1
	tok.End = -1
	tok.Done = E_OK
	tok.FP = nil
	tok.Input = nil
	tok.Tabsize = TABSIZE
	tok.Indent = 0
	tok.Indstack = []int{0}
	tok.Atbol = 1
	tok.Pendin = 0
	tok.Prompt = nil
	tok.NextPrompt = nil
	tok.Lineno = 0
	tok.StartingColOffset = -1
	tok.ColOffset = -1
	tok.Level = 0
	tok.Altindstack = []int{0}
	tok.DecodingState = STATE_INIT
	tok.DecodingErred = 0
	tok.Enc = ""
	tok.Encoding = ""
	tok.ContLine = 0
	tok.LineStart = -1
	tok.MultiLineStart = -1
	tok.Filename = ""
	tok.FilenameSet = false
	tok.TypeComments = 0
	tok.InteractiveUnderflow = IUNDERFLOW_NORMAL
	tok.Underflow = nil
	tok.Str = -1
	tok.ReportWarnings = 1
	tok.TokExtraTokens = 0
	tok.CommentNewline = 0
	tok.ImplicitNewline = 0
	tok.TokModeStack = []*Mode{{Kind: TOK_REGULAR_MODE, Quote: 0, QuoteSize: 0, InDebug: 0, Start: -1, MultiLineStart: -1, LastExprStart: -1}}
	tok.TokModeStackIndex = 0
	return tok
}

/*
Free a tok_state structure. Go's garbage collector owns the memory; this

	helper is retained for readers of the C code.
*/
func _PyTokenizer_Free(tok *State) {
}

func _PyToken_Free(token *Token) {
	token.Metadata = nil
}

func _PyToken_Init(token *Token) {
	token.Metadata = nil
}

func _PyLexer_type_comment_token_setup(tok *State, token *Token, typ, colOffset, endColOffset, start, end int) int {
	token.Level = tok.Level
	token.Lineno = tok.Lineno
	token.EndLineno = tok.Lineno
	token.ColOffset = colOffset
	token.EndColOffset = endColOffset
	token.Start = start
	token.End = end
	return typ
}

func _PyLexer_token_setup(tok *State, token *Token, typ, start, end int) int {
	token.Level = tok.Level
	if ISSTRINGLIT(typ) {
		token.Lineno = tok.FirstLineno
	} else {
		token.Lineno = tok.Lineno
	}
	token.EndLineno = tok.Lineno
	token.ColOffset = -1
	token.EndColOffset = -1
	token.Start = start
	token.End = end

	if start != -1 && end != -1 {
		token.ColOffset = tok.StartingColOffset
		token.EndColOffset = tok.ColOffset
	}
	return typ
}
