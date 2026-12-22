package tokenizer

import (
	"strings"
	"testing"
)

// The stacks of indents, parentheses and f-string modes grow up to the
// limits of C's arrays. The expected results are CPython 3.14's for the
// same sources.
func TestStackLimits(t *testing.T) {
	indents := func(n int) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(strings.Repeat(" ", i) + "if 1:\n")
		}
		return b.String() + strings.Repeat(" ", n) + "pass\n"
	}
	fstrings := func(n int) string { return strings.Repeat(`f"{`, n) + "1" + strings.Repeat(`}"`, n) + "\n" }
	parens := func(n int) string {
		return strings.Repeat("([{", n)[:n] + "\n"
	}
	for _, c := range []struct {
		name, src string
		done      int
		msg       string
	}{
		{"99 indents", indents(99), E_EOF, ""},
		{"100 indents", indents(100), E_TOODEEP, ""},
		{"149 f-strings", fstrings(149), E_EOF, ""},
		{"150 f-strings", fstrings(150), E_ERROR, "too many nested f-strings or t-strings"},
		{"201 parentheses", parens(201), E_ERROR, "too many nested parentheses"},
	} {
		tok := FromUTF8(c.src, true, false)
		var token Token
		for {
			if typ := tok.Get(&token); typ == ERRORTOKEN || typ == ENDMARKER {
				break
			}
		}
		msg := ""
		if tok.Err != nil {
			msg = tok.Err.Error()
		}
		if tok.Done != c.done || !strings.Contains(msg, c.msg) || (c.msg == "") != (msg == "") {
			t.Errorf("%s: done %d, error %q, want %d and %q", c.name, tok.Done, msg, c.done, c.msg)
		}
	}
}
