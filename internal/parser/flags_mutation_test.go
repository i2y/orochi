package parser

import (
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"testing"

	"github.com/i2y/orochi/internal/tokenizer"
)

func batchCompare(t *testing.T, sources []string, mode int, flags int, fv int) (same, diff int, details []string) {
	t.Helper()
	reqs := make([]parseRequest, len(sources))
	for i, src := range sources {
		r := parseRequest{hex.EncodeToString([]byte(src)), "<string>", modeName(mode), flags, nil}
		if fv != 0 {
			r.FeatureVersion = &[2]int{3, fv}
		}
		reqs[i] = r
	}
	expected := runExpected(t, reqs)
	for i, src := range sources {
		ok, why := compareWithExpected(src, mode, flags, fv, &expected[i])
		if ok {
			same++
		} else {
			diff++
			if len(details) < 80 {
				details = append(details, fmt.Sprintf("case %d len %d: %.500s", i, len(src), why))
			}
			if len(details) <= 5 && os.Getenv("OROCHI_WRITE_MISMATCHES") != "" {
				_ = os.WriteFile(fmt.Sprintf("../../.cache/mismatch_%d.py", i), []byte(src), 0644)
			}
		}
	}
	return
}

func TestParserFlags(t *testing.T) {
	var sources []string
	// Type comments, including the forms exercised by test_type_comments.py.
	typeCommentSources := []string{
		"x = 1 # type: int\n", "x = 1 # type: int # and more\n", "def f(a, b):\n    # type: (int, str) -> None\n    pass\n",
		"def f(a):\n    # type: int -> None\n    pass\n", "for x in y: # type: int\n    pass\n", "with x as y: # type: int\n    pass\n",
		"def f(a, # type: int\n b, # type: str\n): pass\n", "x = 1 # type: ignore\n", "x = 1 # type: ignore[attr-defined]\n",
	}
	for _, s := range typeCommentSources {
		sources = append(sources, s)
	}
	same, diff, details := batchCompare(t, sources, Py_file_input, PyCF_TYPE_COMMENTS, 0)
	t.Logf("type comments: identical=%d different=%d", same, diff)
	for _, d := range details {
		t.Log("type_comments", d)
	}
	if diff != 0 {
		t.Errorf("type comment mismatches: %d", diff)
	}

	// feature_version: underscores, variable annotations, async/await grammar,
	// pattern matching, type statements/parameters, and t-strings.
	features := []struct {
		src string
		fv  int
	}{
		{"x = 1_000\n", 5}, {"x = 1_000\n", 6}, {"x: int = 1\n", 5}, {"x: int = 1\n", 6},
		{"async def f():\n    await x\n", 4}, {"async def f():\n    await x\n", 5},
		{"match x:\n    case 1: pass\n", 9}, {"match x:\n    case 1: pass\n", 10},
		{"type X = int\n", 11}, {"type X = int\n", 12}, {"def f[T](x: T): return x\n", 11}, {"def f[T](x: T): return x\n", 12},
		{"x = t'{y}'\n", 13}, {"x = t'{y}'\n", 14},
	}
	sources = nil
	for _, x := range features {
		sources = append(sources, x.src)
	}
	// Compare each feature version in one batch per version.
	totalDiff := 0
	for _, fv := range []int{4, 5, 6, 9, 10, 11, 12, 13, 14} {
		var ss []string
		for _, x := range features {
			if x.fv == fv {
				ss = append(ss, x.src)
			}
		}
		if len(ss) == 0 {
			continue
		}
		same, diff, details = batchCompare(t, ss, Py_file_input, 0, fv)
		t.Logf("feature_version 3.%d: identical=%d different=%d", fv, same, diff)
		for _, d := range details {
			t.Log("feature", fv, d)
		}
		totalDiff += diff
	}
	if totalDiff != 0 {
		t.Errorf("feature_version mismatches: %d", totalDiff)
	}

	// Incomplete input, as codeop uses it.
	incomplete := []string{"x = (\n", "def f():\n", "if x:\n", "x = 1\n", "x = [1,\n"}
	same, diff, details = batchCompare(t, incomplete, Py_single_input, PyCF_ALLOW_INCOMPLETE_INPUT, 0)
	t.Logf("incomplete input: identical=%d different=%d", same, diff)
	for _, d := range details {
		t.Log("incomplete", d)
	}
	if diff != 0 {
		t.Errorf("incomplete-input mismatches: %d", diff)
	}

	// DONT_IMPLY_DEDENT affects single-input parsing of an indented compound statement.
	dedent := []string{"if x:\n    pass\n", "if x:\n    pass\n    pass\n", "x = 1\n"}
	same, diff, details = batchCompare(t, dedent, Py_single_input, PyCF_DONT_IMPLY_DEDENT, 0)
	t.Logf("dont imply dedent: identical=%d different=%d", same, diff)
	for _, d := range details {
		t.Log("dedent", d)
	}
	if diff != 0 {
		t.Errorf("dont-imply-dedent mismatches: %d", diff)
	}

	// Barry as BDFL, both through CO_FUTURE_BARRY_AS_BDFL and the future import.
	barry := []string{"x = 1 <> 2\n", "x = 1 != 2\n", "from __future__ import barry_as_FLUFL\nx = 1 <> 2\n", "from __future__ import barry_as_FLUFL\nx = 1 != 2\n"}
	same, diff, details = batchCompare(t, barry, Py_file_input, 0, 0)
	same2, diff2, details2 := batchCompare(t, barry[:2], Py_file_input, CO_FUTURE_BARRY_AS_BDFL, 0)
	t.Logf("barry: import identical=%d different=%d; compiler-flag identical=%d different=%d", same, diff, same2, diff2)
	for _, d := range append(details, details2...) {
		t.Log("barry", d)
	}
	if diff+diff2 != 0 {
		t.Errorf("barry mismatches: %d", diff+diff2)
	}
}

type mutationToken struct {
	start, end int
	text       string
}

func sourceTokens(src string) []mutationToken {
	tok := tokenizer.FromString([]byte(src), true, false, nil)
	out := make([]mutationToken, 0, 1024)
	for {
		var t tokenizer.Token
		typ := tok.Get(&t)
		if tok.Err != nil || typ == tokenizer.ENDMARKER || typ == tokenizer.ERRORTOKEN {
			break
		}
		if t.Start >= 0 && t.End > t.Start && t.End <= len(src) {
			out = append(out, mutationToken{t.Start, t.End, src[t.Start:t.End]})
		}
	}
	return out
}

// mutateTokens deletes, duplicates or swaps tokenizer tokens. It works on
// byte intervals rather than on a regexp approximation, so whitespace and
// line structure not belonging to tokens is preserved.
func mutateTokens(src string, r *rand.Rand) string {
	toks := sourceTokens(src)
	if len(toks) < 4 {
		return src
	}
	choice := r.Intn(3)
	i := 1 + r.Intn(len(toks)-2)
	a := toks[i]
	switch choice {
	case 0: // delete
		return src[:a.start] + src[a.end:]
	case 1: // duplicate
		return src[:a.end] + a.text + src[a.end:]
	default: // swap with a later token
		j := i + 1 + r.Intn(len(toks)-i-1)
		b := toks[j]
		if a.end > b.start {
			return src
		}
		return src[:a.start] + b.text + src[a.end:b.start] + a.text + src[b.end:]
	}
}

func TestMutationCorpus(t *testing.T) {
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
	same, diff, details := batchCompare(t, sources, Py_file_input, 0, 0)
	t.Logf("mutation cases: compared=%d identical=%d different=%d", len(sources), same, diff)
	for _, d := range details {
		t.Log("mutation", d)
	}
	if diff != 0 {
		t.Errorf("%d mutation cases differ", diff)
	}
}
