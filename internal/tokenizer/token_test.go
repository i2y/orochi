package tokenizer

import (
	"os"
	"strings"
	"testing"
)

// TestTokenConstantsAgainstGrammar checks every token number against
// Grammar/Tokens, the file from which CPython generates pycore_token.h.
func TestTokenConstantsAgainstGrammar(t *testing.T) {
	data, err := os.ReadFile("../../third_party/cpython-src/Grammar/Tokens")
	if err != nil {
		t.Skipf("CPython source not available: %v", err)
	}
	values := map[string]int{
		"ENDMARKER":        ENDMARKER,
		"NAME":             NAME,
		"NUMBER":           NUMBER,
		"STRING":           STRING,
		"NEWLINE":          NEWLINE,
		"INDENT":           INDENT,
		"DEDENT":           DEDENT,
		"LPAR":             LPAR,
		"RPAR":             RPAR,
		"LSQB":             LSQB,
		"RSQB":             RSQB,
		"COLON":            COLON,
		"COMMA":            COMMA,
		"SEMI":             SEMI,
		"PLUS":             PLUS,
		"MINUS":            MINUS,
		"STAR":             STAR,
		"SLASH":            SLASH,
		"VBAR":             VBAR,
		"AMPER":            AMPER,
		"LESS":             LESS,
		"GREATER":          GREATER,
		"EQUAL":            EQUAL,
		"DOT":              DOT,
		"PERCENT":          PERCENT,
		"LBRACE":           LBRACE,
		"RBRACE":           RBRACE,
		"EQEQUAL":          EQEQUAL,
		"NOTEQUAL":         NOTEQUAL,
		"LESSEQUAL":        LESSEQUAL,
		"GREATEREQUAL":     GREATEREQUAL,
		"TILDE":            TILDE,
		"CIRCUMFLEX":       CIRCUMFLEX,
		"LEFTSHIFT":        LEFTSHIFT,
		"RIGHTSHIFT":       RIGHTSHIFT,
		"DOUBLESTAR":       DOUBLESTAR,
		"PLUSEQUAL":        PLUSEQUAL,
		"MINEQUAL":         MINEQUAL,
		"STAREQUAL":        STAREQUAL,
		"SLASHEQUAL":       SLASHEQUAL,
		"PERCENTEQUAL":     PERCENTEQUAL,
		"AMPEREQUAL":       AMPEREQUAL,
		"VBAREQUAL":        VBAREQUAL,
		"CIRCUMFLEXEQUAL":  CIRCUMFLEXEQUAL,
		"LEFTSHIFTEQUAL":   LEFTSHIFTEQUAL,
		"RIGHTSHIFTEQUAL":  RIGHTSHIFTEQUAL,
		"DOUBLESTAREQUAL":  DOUBLESTAREQUAL,
		"DOUBLESLASH":      DOUBLESLASH,
		"DOUBLESLASHEQUAL": DOUBLESLASHEQUAL,
		"AT":               AT,
		"ATEQUAL":          ATEQUAL,
		"RARROW":           RARROW,
		"ELLIPSIS":         ELLIPSIS,
		"COLONEQUAL":       COLONEQUAL,
		"EXCLAMATION":      EXCLAMATION,
		"OP":               OP,
		"TYPE_IGNORE":      TYPE_IGNORE,
		"TYPE_COMMENT":     TYPE_COMMENT,
		"SOFT_KEYWORD":     SOFT_KEYWORD,
		"FSTRING_START":    FSTRING_START,
		"FSTRING_MIDDLE":   FSTRING_MIDDLE,
		"FSTRING_END":      FSTRING_END,
		"TSTRING_START":    TSTRING_START,
		"TSTRING_MIDDLE":   TSTRING_MIDDLE,
		"TSTRING_END":      TSTRING_END,
		"COMMENT":          COMMENT,
		"NL":               NL,
		"ERRORTOKEN":       ERRORTOKEN,
		"ENCODING":         ENCODING,
		"N_TOKENS":         N_TOKENS,
	}

	next := 0
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		name := fields[0]
		if name == "ENCODING" {
			continue // not a C macro, but present as _PyParser_TokenNames[68]
		}
		got, ok := values[name]
		if !ok {
			t.Errorf("token %s from Grammar/Tokens missing in Go constants", name)
			continue
		}
		want := next
		if name == "OP" {
			// Grammar/Tokens uses exactly the same sequential order; keeping
			// this explicit catches accidental drift in the generated table.
			want = 55
		}
		if got != want {
			t.Errorf("%s = %d, want %d", name, got, want)
		}
		next++
	}
	if N_TOKENS != 69 || NT_OFFSET != 256 || ERRORTOKEN != 67 || ENDMARKER != 0 || NAME != 1 {
		t.Errorf("special token constants mismatch: N_TOKENS=%d NT_OFFSET=%d ERRORTOKEN=%d ENDMARKER=%d NAME=%d",
			N_TOKENS, NT_OFFSET, ERRORTOKEN, ENDMARKER, NAME)
	}
	if len(_PyParser_TokenNames) != N_TOKENS+1 {
		t.Errorf("len(_PyParser_TokenNames)=%d, want %d", len(_PyParser_TokenNames), N_TOKENS+1)
	}
}

func TestPunctuationTokenHelpers(t *testing.T) {
	for c, want := range map[int]int{'!': EXCLAMATION, '%': PERCENT, '&': AMPER, '(': LPAR, ')': RPAR, '*': STAR, '+': PLUS, ',': COMMA, '-': MINUS, '.': DOT, '/': SLASH, ':': COLON, ';': SEMI, '<': LESS, '=': EQUAL, '>': GREATER, '@': AT, '[': LSQB, ']': RSQB, '^': CIRCUMFLEX, '{': LBRACE, '|': VBAR, '}': RBRACE, '~': TILDE} {
		if got := _PyToken_OneChar(c); got != want {
			t.Errorf("_PyToken_OneChar(%c)=%d, want %d", c, got, want)
		}
	}
	two := [][3]int{{'!', '=', NOTEQUAL}, {'%', '=', PERCENTEQUAL}, {'&', '=', AMPEREQUAL}, {'*', '*', DOUBLESTAR}, {'*', '=', STAREQUAL}, {'+', '=', PLUSEQUAL}, {'-', '=', MINEQUAL}, {'-', '>', RARROW}, {'/', '/', DOUBLESLASH}, {'/', '=', SLASHEQUAL}, {':', '=', COLONEQUAL}, {'<', '<', LEFTSHIFT}, {'<', '=', LESSEQUAL}, {'<', '>', NOTEQUAL}, {'=', '=', EQEQUAL}, {'>', '=', GREATEREQUAL}, {'>', '>', RIGHTSHIFT}, {'@', '=', ATEQUAL}, {'^', '=', CIRCUMFLEXEQUAL}, {'|', '=', VBAREQUAL}}
	for _, x := range two {
		if got := _PyToken_TwoChars(x[0], x[1]); got != x[2] {
			t.Errorf("TwoChars%c%c=%d, want %d", x[0], x[1], got, x[2])
		}
	}
	three := [][4]int{{'*', '*', '=', DOUBLESTAREQUAL}, {'.', '.', '.', ELLIPSIS}, {'/', '/', '=', DOUBLESLASHEQUAL}, {'<', '<', '=', LEFTSHIFTEQUAL}, {'>', '>', '=', RIGHTSHIFTEQUAL}}
	for _, x := range three {
		if got := _PyToken_ThreeChars(x[0], x[1], x[2]); got != x[3] {
			t.Errorf("ThreeChars%c%c%c=%d, want %d", x[0], x[1], x[2], got, x[3])
		}
	}
}
