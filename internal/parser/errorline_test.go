package parser

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
	"time"
)

// allocated returns the number of bytes that f allocates.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestLineAtOfManyLines checks that finding the line of an error does not copy
// the rest of the source for each line, which is hundreds of gigabytes here.
func TestLineAtOfManyLines(t *testing.T) {
	buf := []byte(strings.Repeat("abcdefghij\n", 200000) + "the last\n")
	begin := time.Now()
	n := allocated(func() {
		for _, c := range []struct {
			lineno int
			want   string
			ok     bool
		}{{200001, "the last", true}, {200000, "abcdefghij", true}, {1, "abcdefghij", true}, {200002, "", false}, {0, "", false}} {
			if got, ok := lineAt(buf, c.lineno); got != c.want || ok != c.ok {
				t.Errorf("line %d: got %q, %v", c.lineno, got, ok)
			}
		}
	})
	t.Logf("%d bytes for %d", n, len(buf))
	if n > 100*uint64(len(buf)) {
		t.Errorf("%d bytes for a source of %d", n, len(buf))
	}
	if d := time.Since(begin); d > time.Minute {
		t.Errorf("took %v", d)
	}
}

// TestFileWithLongString checks that reading a file with a string or a bracket
// over many lines, or any file from the standard input, does not copy the
// tokenizer's buffers for each line, which is hundreds of gigabytes here.
func TestFileWithLongString(t *testing.T) {
	const n = 200000
	for _, c := range []struct{ name, filename, src string }{
		{"string", "f", "x = \"\"\"\n" + strings.Repeat("abcdefghij\n", n) + "\"\"\"\n"},
		{"fstring", "f", "y = 1\nx = f\"\"\"\n" + strings.Repeat("abcdefghij {y}\n", n/20) + "\"\"\"\n"},
		{"bracket", "f", "x = (\n" + strings.Repeat("# abcdefghij\n", n) + "1)\n"},
		{"stdin", "<stdin>", strings.Repeat("# abcdefghij\n", n) + "x = 1\n"},
	} {
		begin := time.Now()
		n := allocated(func() {
			_, exc := ParseFile(bytes.NewReader([]byte(c.src)), c.filename, Py_file_input, &PyCompilerFlags{CfFeatureVersion: PY_MINOR_VERSION}, nil)
			if exc != nil {
				t.Errorf("%s: %s", c.name, exc.Msg)
			}
		})
		t.Logf("%s: %d bytes for %d", c.name, n, len(c.src))
		if n > 1000*uint64(len(c.src)) {
			t.Errorf("%s: %d bytes for a source of %d", c.name, n, len(c.src))
		}
		if d := time.Since(begin); d > time.Minute {
			t.Errorf("%s: took %v", c.name, d)
		}
	}
}
