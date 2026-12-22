// Translates Parser/token.c and Include/internal/pycore_token.h from CPython 3.15.3.
package tokenizer

/* Token types */
const (
	ENDMARKER        = 0
	NAME             = 1
	NUMBER           = 2
	STRING           = 3
	NEWLINE          = 4
	INDENT           = 5
	DEDENT           = 6
	LPAR             = 7
	RPAR             = 8
	LSQB             = 9
	RSQB             = 10
	COLON            = 11
	COMMA            = 12
	SEMI             = 13
	PLUS             = 14
	MINUS            = 15
	STAR             = 16
	SLASH            = 17
	VBAR             = 18
	AMPER            = 19
	LESS             = 20
	GREATER          = 21
	EQUAL            = 22
	DOT              = 23
	PERCENT          = 24
	LBRACE           = 25
	RBRACE           = 26
	EQEQUAL          = 27
	NOTEQUAL         = 28
	LESSEQUAL        = 29
	GREATEREQUAL     = 30
	TILDE            = 31
	CIRCUMFLEX       = 32
	LEFTSHIFT        = 33
	RIGHTSHIFT       = 34
	DOUBLESTAR       = 35
	PLUSEQUAL        = 36
	MINEQUAL         = 37
	STAREQUAL        = 38
	SLASHEQUAL       = 39
	PERCENTEQUAL     = 40
	AMPEREQUAL       = 41
	VBAREQUAL        = 42
	CIRCUMFLEXEQUAL  = 43
	LEFTSHIFTEQUAL   = 44
	RIGHTSHIFTEQUAL  = 45
	DOUBLESTAREQUAL  = 46
	DOUBLESLASH      = 47
	DOUBLESLASHEQUAL = 48
	AT               = 49
	ATEQUAL          = 50
	RARROW           = 51
	ELLIPSIS         = 52
	COLONEQUAL       = 53
	EXCLAMATION      = 54
	OP               = 55
	TYPE_IGNORE      = 56
	TYPE_COMMENT     = 57
	SOFT_KEYWORD     = 58
	FSTRING_START    = 59
	FSTRING_MIDDLE   = 60
	FSTRING_END      = 61
	TSTRING_START    = 62
	TSTRING_MIDDLE   = 63
	TSTRING_END      = 64
	COMMENT          = 65
	NL               = 66
	ERRORTOKEN       = 67
	ENCODING         = 68
	N_TOKENS         = 69
	NT_OFFSET        = 256
)

/* Special definitions for cooperation with parser */
func ISTERMINAL(x int) bool    { return x < NT_OFFSET }
func ISNONTERMINAL(x int) bool { return x >= NT_OFFSET }
func ISEOF(x int) bool         { return x == ENDMARKER }
func ISWHITESPACE(x int) bool {
	return x == ENDMARKER || x == NEWLINE || x == INDENT || x == DEDENT
}
func ISSTRINGLIT(x int) bool {
	return x == STRING || x == FSTRING_MIDDLE || x == TSTRING_MIDDLE
}

/* Token names */
var _PyParser_TokenNames = []string{
	"ENDMARKER",
	"NAME",
	"NUMBER",
	"STRING",
	"NEWLINE",
	"INDENT",
	"DEDENT",
	"LPAR",
	"RPAR",
	"LSQB",
	"RSQB",
	"COLON",
	"COMMA",
	"SEMI",
	"PLUS",
	"MINUS",
	"STAR",
	"SLASH",
	"VBAR",
	"AMPER",
	"LESS",
	"GREATER",
	"EQUAL",
	"DOT",
	"PERCENT",
	"LBRACE",
	"RBRACE",
	"EQEQUAL",
	"NOTEQUAL",
	"LESSEQUAL",
	"GREATEREQUAL",
	"TILDE",
	"CIRCUMFLEX",
	"LEFTSHIFT",
	"RIGHTSHIFT",
	"DOUBLESTAR",
	"PLUSEQUAL",
	"MINEQUAL",
	"STAREQUAL",
	"SLASHEQUAL",
	"PERCENTEQUAL",
	"AMPEREQUAL",
	"VBAREQUAL",
	"CIRCUMFLEXEQUAL",
	"LEFTSHIFTEQUAL",
	"RIGHTSHIFTEQUAL",
	"DOUBLESTAREQUAL",
	"DOUBLESLASH",
	"DOUBLESLASHEQUAL",
	"AT",
	"ATEQUAL",
	"RARROW",
	"ELLIPSIS",
	"COLONEQUAL",
	"EXCLAMATION",
	"OP",
	"TYPE_IGNORE",
	"TYPE_COMMENT",
	"SOFT_KEYWORD",
	"FSTRING_START",
	"FSTRING_MIDDLE",
	"FSTRING_END",
	"TSTRING_START",
	"TSTRING_MIDDLE",
	"TSTRING_END",
	"COMMENT",
	"NL",
	"<ERRORTOKEN>",
	"<ENCODING>",
	"<N_TOKENS>",
}

// TokenNames is the exported spelling of _PyParser_TokenNames.
var TokenNames = _PyParser_TokenNames

/* Return the token corresponding to a single character */
func _PyToken_OneChar(c1 int) int {
	switch c1 {
	case '!':
		return EXCLAMATION
	case '%':
		return PERCENT
	case '&':
		return AMPER
	case '(':
		return LPAR
	case ')':
		return RPAR
	case '*':
		return STAR
	case '+':
		return PLUS
	case ',':
		return COMMA
	case '-':
		return MINUS
	case '.':
		return DOT
	case '/':
		return SLASH
	case ':':
		return COLON
	case ';':
		return SEMI
	case '<':
		return LESS
	case '=':
		return EQUAL
	case '>':
		return GREATER
	case '@':
		return AT
	case '[':
		return LSQB
	case ']':
		return RSQB
	case '^':
		return CIRCUMFLEX
	case '{':
		return LBRACE
	case '|':
		return VBAR
	case '}':
		return RBRACE
	case '~':
		return TILDE
	}
	return OP
}

func _PyToken_TwoChars(c1, c2 int) int {
	switch c1 {
	case '!':
		switch c2 {
		case '=':
			return NOTEQUAL
		}
	case '%':
		switch c2 {
		case '=':
			return PERCENTEQUAL
		}
	case '&':
		switch c2 {
		case '=':
			return AMPEREQUAL
		}
	case '*':
		switch c2 {
		case '*':
			return DOUBLESTAR
		case '=':
			return STAREQUAL
		}
	case '+':
		switch c2 {
		case '=':
			return PLUSEQUAL
		}
	case '-':
		switch c2 {
		case '=':
			return MINEQUAL
		case '>':
			return RARROW
		}
	case '/':
		switch c2 {
		case '/':
			return DOUBLESLASH
		case '=':
			return SLASHEQUAL
		}
	case ':':
		switch c2 {
		case '=':
			return COLONEQUAL
		}
	case '<':
		switch c2 {
		case '<':
			return LEFTSHIFT
		case '=':
			return LESSEQUAL
		case '>':
			return NOTEQUAL
		}
	case '=':
		switch c2 {
		case '=':
			return EQEQUAL
		}
	case '>':
		switch c2 {
		case '=':
			return GREATEREQUAL
		case '>':
			return RIGHTSHIFT
		}
	case '@':
		switch c2 {
		case '=':
			return ATEQUAL
		}
	case '^':
		switch c2 {
		case '=':
			return CIRCUMFLEXEQUAL
		}
	case '|':
		switch c2 {
		case '=':
			return VBAREQUAL
		}
	}
	return OP
}

func _PyToken_ThreeChars(c1, c2, c3 int) int {
	switch c1 {
	case '*':
		switch c2 {
		case '*':
			switch c3 {
			case '=':
				return DOUBLESTAREQUAL
			}
		}
	case '.':
		switch c2 {
		case '.':
			switch c3 {
			case '.':
				return ELLIPSIS
			}
		}
	case '/':
		switch c2 {
		case '/':
			switch c3 {
			case '=':
				return DOUBLESLASHEQUAL
			}
		}
	case '<':
		switch c2 {
		case '<':
			switch c3 {
			case '=':
				return LEFTSHIFTEQUAL
			}
		}
	case '>':
		switch c2 {
		case '>':
			switch c3 {
			case '=':
				return RIGHTSHIFTEQUAL
			}
		}
	}
	return OP
}
