package parser

import (
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// This file is a reduction helper for TestMutationCorpus. It is intentionally
// inactive unless OROCHI_REDUCE_MUTATIONS is set; normal `go test` does not
// pay for reduction.

type behaviorSignature struct {
	pyOK, goOK     bool
	pyType, goType string
	pyMsg, goMsg   string
}

func signatureOf(src string, x *expectedResult) behaviorSignature {
	_, exc, _ := parseGoSource([]byte(src), "<string>", Py_file_input, &PyCompilerFlags{CfFlags: PyCF_ONLY_AST, CfFeatureVersion: PY_MINOR_VERSION}, false)
	s := behaviorSignature{pyOK: x.OK, goOK: exc == nil}
	if x.Error != nil {
		s.pyType = x.Error.Type
		s.pyMsg = derefS(x.Error.Msg)
	}
	if exc != nil {
		s.goType = exc.Type
		s.goMsg = exc.Msg
	}
	return s
}

func sameMismatch(src string, x *expectedResult, sig behaviorSignature) bool {
	ok, _ := compareWithExpected(src, Py_file_input, 0, 0, x)
	if ok {
		return false
	}
	return signatureOf(src, x) == sig
}

func mutationSourcesForReduction(t testing.TB) []string {
	files := []string{
		"../../third_party/cpython-src/Lib/abc.py",
		"../../third_party/cpython-src/Lib/fractions.py",
		"../../third_party/cpython-src/Lib/ast.py",
		"../../third_party/cpython-src/Lib/test/test_grammar.py",
	}
	r := rand.New(rand.NewSource(31415926))
	sources := make([]string, 0, 3000)
	seen := map[string]bool{}
	for len(sources) < 3000 {
		path := files[r.Intn(len(files))]
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		m := mutateTokens(string(data), r)
		if !seen[m] {
			seen[m] = true
			sources = append(sources, m)
		}
	}
	return sources
}

func splitLinesKeepends(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// reduceRound tries deleting non-overlapping chunks of size lines. Expected
// results for all candidates are computed in one Python process. Go results
// are then evaluated in order and the first deletion preserving the original
// mismatch signature wins.
func reduceRound(t testing.TB, lines []string, size int, sig behaviorSignature) ([]string, bool) {
	t.Helper()
	type cand struct {
		start, end int
		text       string
	}
	var cs []cand
	var reqs []parseRequest
	for start := 0; start < len(lines); start += size {
		end := start + size
		if end > len(lines) {
			end = len(lines)
		}
		if end-start == len(lines) {
			continue
		}
		var b strings.Builder
		for i, line := range lines {
			if i < start || i >= end {
				b.WriteString(line)
			}
		}
		text := b.String()
		cs = append(cs, cand{start, end, text})
		reqs = append(reqs, parseRequest{hex.EncodeToString([]byte(text)), "<string>", "exec", 0, nil})
	}
	if len(cs) == 0 {
		return lines, false
	}
	expected := runExpected(t, reqs)
	for i, c := range cs {
		if sameMismatch(c.text, &expected[i], sig) {
			out := make([]string, 0, len(lines)-(c.end-c.start))
			out = append(out, lines[:c.start]...)
			out = append(out, lines[c.end:]...)
			return out, true
		}
	}
	return lines, false
}

func reduceMismatchSource(t testing.TB, src string, x *expectedResult) string {
	t.Helper()
	sig := signatureOf(src, x)
	lines := splitLinesKeepends(src)
	// Large-to-small non-overlapping line deletion. This is deliberately
	// simple and deterministic; when a deletion succeeds, restart at the same
	// size because later line numbers have shifted.
	for size := len(lines) / 2; size >= 1; {
		if size == 0 {
			size = 1
		}
		var changed bool
		lines, changed = reduceRound(t, lines, size, sig)
		if changed {
			continue
		}
		if size == 1 {
			break
		}
		size /= 2
	}
	// Deleting a line often exposes a trailing prefix that can be removed. Try
	// deleting each indented block (a header plus following more-indented lines)
	// as a final pass.
	changed := true
	for changed {
		changed = false
		indent := func(s string) int {
			n := 0
			for n < len(s) && s[n] == ' ' {
				n++
			}
			return n
		}
		for i := 0; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "" {
				continue
			}
			ind := indent(lines[i])
			j := i + 1
			for j < len(lines) && (strings.TrimSpace(lines[j]) == "" || indent(lines[j]) > ind) {
				j++
			}
			if j == i+1 {
				continue
			}
			var b strings.Builder
			for k, line := range lines {
				if k < i || k >= j {
					b.WriteString(line)
				}
			}
			text := b.String()
			req := parseRequest{hex.EncodeToString([]byte(text)), "<string>", "exec", 0, nil}
			x := runExpected(t, []parseRequest{req})[0]
			if sameMismatch(text, &x, sig) {
				lines = append(append([]string{}, lines[:i]...), lines[j:]...)
				changed = true
				break
			}
		}
	}
	return strings.Join(lines, "")
}

func TestReduceMutationCases(t *testing.T) {
	if os.Getenv("OROCHI_REDUCE_MUTATIONS") == "" {
		t.Skip("set OROCHI_REDUCE_MUTATIONS=1 to reduce mutation mismatches")
	}
	sources := mutationSourcesForReduction(t)
	reqs := make([]parseRequest, len(sources))
	for i, src := range sources {
		reqs[i] = parseRequest{hex.EncodeToString([]byte(src)), "<string>", "exec", 0, nil}
	}
	expected := runExpected(t, reqs)
	count := 12
	if v := os.Getenv("OROCHI_REDUCE_COUNT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			count = n
		}
	}
	outdir := "../../.cache/reduced"
	if err := os.MkdirAll(outdir, 0755); err != nil {
		t.Fatal(err)
	}
	written := 0
	for i, src := range sources {
		ok, why := compareWithExpected(src, Py_file_input, 0, 0, &expected[i])
		if ok {
			continue
		}
		red := reduceMismatchSource(t, src, &expected[i])
		name := filepath.Join(outdir, fmt.Sprintf("case_%04d.py", i))
		meta := filepath.Join(outdir, fmt.Sprintf("case_%04d.txt", i))
		if err := os.WriteFile(name, []byte(red), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(meta, []byte(fmt.Sprintf("original length %d reduced length %d\n%s\n", len(src), len(red), why)), 0644); err != nil {
			t.Fatal(err)
		}
		t.Logf("reduced case %d: %d -> %d bytes", i, len(src), len(red))
		written++
		if written >= count {
			break
		}
	}
}
