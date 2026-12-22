package parser

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// TestLineAtOfManyLines checks that finding the line of an error takes time
// linear in the size of the source: with a copy of the rest of the source for
// each line, this takes 25 seconds.
func TestLineAtOfManyLines(t *testing.T) {
	buf := []byte(strings.Repeat("abcdefghij\n", 200000) + "the last\n")
	begin := time.Now()
	for _, c := range []struct {
		lineno int
		want   string
		ok     bool
	}{{200001, "the last", true}, {200000, "abcdefghij", true}, {1, "abcdefghij", true}, {200002, "", false}, {0, "", false}} {
		if got, ok := lineAt(buf, c.lineno); got != c.want || ok != c.ok {
			t.Errorf("line %d: got %q, %v", c.lineno, got, ok)
		}
	}
	if d := time.Since(begin); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
}

// TestFileWithLongString checks that reading a file with a string or a bracket
// over many lines, or any file from the standard input, takes time linear in
// its size: with a copy of the tokenizer's buffers for each line, one of these
// takes 10 seconds and more.
func TestFileWithLongString(t *testing.T) {
	const n = 200000
	for _, c := range []struct{ name, filename, src string }{
		{"string", "f", "x = \"\"\"\n" + strings.Repeat("abcdefghij\n", n) + "\"\"\"\n"},
		{"fstring", "f", "y = 1\nx = f\"\"\"\n" + strings.Repeat("abcdefghij {y}\n", n/20) + "\"\"\"\n"},
		{"bracket", "f", "x = (\n" + strings.Repeat("# abcdefghij\n", n) + "1)\n"},
		{"stdin", "<stdin>", strings.Repeat("# abcdefghij\n", n) + "x = 1\n"},
	} {
		begin := time.Now()
		_, exc := ParseFile(bytes.NewReader([]byte(c.src)), c.filename, Py_file_input, &PyCompilerFlags{CfFeatureVersion: PY_MINOR_VERSION}, nil)
		if exc != nil {
			t.Errorf("%s: %s", c.name, exc.Msg)
		}
		if d := time.Since(begin); d > 5*time.Second {
			t.Errorf("%s: took %v", c.name, d)
		}
	}
}
