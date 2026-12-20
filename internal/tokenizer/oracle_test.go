package tokenizer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/pyerr"
)

func oraclePython(t *testing.T) string {
	t.Helper()
	return cpytest.Path(t)
}

type oracleError struct {
	Type      string `json:"type"`
	Msg       string `json:"msg"`
	Lineno    any    `json:"lineno"`
	Offset    any    `json:"offset"`
	EndLineno any    `json:"end_lineno"`
	EndOffset any    `json:"end_offset"`
	Text      any    `json:"text"`
}

type oracleResult struct {
	Tokens      []any        `json:"tokens"`
	Error       *oracleError `json:"error"`
	DecodeError bool         `json:"decode_error"`
	Encoding    string       `json:"encoding"`
}

func runOraclePython(py string, requests []map[string]string, extra bool) ([]oracleResult, error) {
	args := []string{"-I", "-B", "testdata/tokenize_ref.py"}
	if extra {
		args = append(args, "--extra")
	}
	cmd := exec.Command(py, args...)
	var input bytes.Buffer
	for _, req := range requests {
		b, err := json.Marshal(req)
		if err != nil {
			return nil, err
		}
		input.Write(b)
		input.WriteByte('\n')
	}
	cmd.Stdin = &input
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	lines := bytes.Split(bytes.TrimRight(out, "\n"), []byte("\n"))
	if len(lines) != len(requests) {
		return nil, fmt.Errorf("oracle returned %d lines for %d requests", len(lines), len(requests))
	}
	results := make([]oracleResult, len(lines))
	for i, line := range lines {
		if err := json.Unmarshal(line, &results[i]); err != nil {
			return nil, fmt.Errorf("bad oracle JSON on line %d: %v", i, err)
		}
	}
	return results, nil
}

func runOracle(t *testing.T, requests []map[string]string, extra bool) []oracleResult {
	t.Helper()
	results, err := runOraclePython(oraclePython(t), requests, extra)
	if err != nil {
		t.Fatalf("oracle failed: %v", err)
	}
	return results
}

func runOracle315(requests []map[string]string, extra bool) ([]oracleResult, error) {
	py, ok := cpytest.Lookup315()
	if !ok {
		return nil, fmt.Errorf("no CPython 3.15 reference")
	}
	return runOraclePython(py, requests, extra)
}

func stringIOReadline(text string) ReadlineFunc {
	pos := 0
	return func() ([]byte, error) {
		if pos >= len(text) {
			return nil, io.EOF
		}
		start := pos
		if i := strings.IndexByte(text[pos:], '\n'); i >= 0 {
			pos += i + 1
		} else {
			pos = len(text)
		}
		return []byte(text[start:pos]), nil
	}
}

func jsonNumber(v int) any { return float64(v) }

func goIterResult(text string, extra bool) map[string]any {
	it := NewIter(stringIOReadline(text), extra)
	tokens := []any{}
	for {
		tok, err := it.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			exc := err.(*pyerr.Exception)
			e := map[string]any{
				"type":       exc.Type,
				"msg":        exc.Msg,
				"lineno":     nil,
				"offset":     nil,
				"end_lineno": nil,
				"end_offset": nil,
				"text":       nil,
			}
			if exc.Located || exc.Lineno != 0 {
				e["lineno"] = jsonNumber(exc.Lineno)
				e["offset"] = jsonNumber(exc.Offset)
			}
			if exc.EndLinenoSet {
				e["end_lineno"] = jsonNumber(exc.EndLineno)
			}
			if exc.EndOffsetSet {
				e["end_offset"] = jsonNumber(exc.EndOffset)
			}
			if exc.Text != nil {
				e["text"] = *exc.Text
			}
			out := map[string]any{"error": e}
			if len(tokens) != 0 {
				out["tokens"] = tokens
			}
			return out
		}
		tokens = append(tokens, []any{
			jsonNumber(tok.Type), tok.String,
			[]any{jsonNumber(tok.SRow), jsonNumber(tok.SCol)},
			[]any{jsonNumber(tok.ERow), jsonNumber(tok.ECol)}, tok.Line,
		})
	}
	return map[string]any{"tokens": tokens}
}

func canonicalJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func oracleTokenErrorJSON(r oracleResult) string {
	m := map[string]any{}
	if r.Error != nil {
		m["error"] = r.Error
	}
	if len(r.Tokens) != 0 {
		m["tokens"] = r.Tokens
	} else if r.Error == nil {
		m["tokens"] = r.Tokens
	}
	b, _ := json.Marshal(m)
	return string(mustJSONRoundTrip(b))
}

func mustJSONRoundTrip(b []byte) []byte {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		panic(err)
	}
	out, _ := json.Marshal(v)
	return out
}

func oracleComparison(t *testing.T, text string, ref oracleResult, extra bool) (gotJSON, wantJSON string, matched bool) {
	t.Helper()
	got := goIterResult(text, extra)
	gotJSON = canonicalJSON(t, got)
	wantJSON = oracleTokenErrorJSON(ref)
	return gotJSON, wantJSON, gotJSON == wantJSON
}

func compareOracle(t *testing.T, label, text string, ref oracleResult, extra bool) (matched bool, tokens int) {
	t.Helper()
	gotJSON, wantJSON, matched := oracleComparison(t, text, ref, extra)
	if !matched {
		t.Errorf("%s (extra=%v) mismatch\noracle: %.2000s\ngo:     %.2000s", label, extra, wantJSON, gotJSON)
		return false, len(ref.Tokens)
	}
	return true, len(ref.Tokens)
}

type oracleMismatch struct {
	index         int
	label         string
	request       map[string]string
	gotJSON       string
	wantJSON      string
	oracle315JSON string
}

func decodeNativeForCorpus(encoding string, data []byte) (string, bool) {
	switch canonicalEncoding(encoding) {
	case "utf-8":
		return string(data), true
	case "ascii":
		s, exc := asciiDecode(data, "strict")
		return s, exc == nil
	case "iso-8859-1":
		return latin1Decode(data), true
	}
	return "", false
}

func TestLibCorpus(t *testing.T) {
	root := "../../third_party/cpython-src/Lib"
	var files []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".py") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Skipf("CPython Lib not available: %v", err)
	}
	if len(files) == 0 {
		t.Skip("CPython Lib is empty")
	}

	requests := make([]map[string]string, len(files))
	for i, f := range files {
		requests[i] = map[string]string{"path": f}
	}

	for _, extra := range []bool{false, true} {
		refs := runOracle(t, requests, extra)
		comparedFiles, comparedTokens, skipped := 0, 0, 0
		var skipReasons []string
		for i, ref := range refs {
			f := files[i]
			if ref.DecodeError {
				skipped++
				skipReasons = append(skipReasons, fmt.Sprintf("%s: detect_encoding error", f))
				continue
			}
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			text, ok := decodeNativeForCorpus(ref.Encoding, data)
			if !ok {
				skipped++
				skipReasons = append(skipReasons, fmt.Sprintf("%s: unsupported encoding %s", f, ref.Encoding))
				continue
			}
			matched, n := compareOracle(t, f+" (encoding "+ref.Encoding+")", text, ref, extra)
			if matched {
				comparedFiles++
				comparedTokens += n
			} else {
				comparedTokens += n
			}
		}
		t.Logf("extra_tokens=%v: compared %d files and %d tokens; skipped %d files", extra, comparedFiles, comparedTokens, skipped)
		for _, reason := range skipReasons {
			t.Logf("skipped: %s", reason)
		}
	}
}

func errorCorpusCases() []string {
	cases := []string{
		"'abc", "\"abc", "'''abc", "\"\"\"abc", "'a\\\n", "'a\\'\n", "x='abc\n", "x='''a\nb\n", "r'abc", "b'abc",
		"(", "[", "{", "(\n", "x=(1,\n", "x=(1,\n 2", ")", "]", "}", "(]", "([)", "x=(1]\n", "x=(\n1]\n",
		"if x:\n  y\n z\n", "if x:\n\t y\n \ty\n", "\tx\n \ty\n", "if x:\n  y\n   z\n  q\n", "  x\n x\n", "\t \tx\n\t  x\n",
		"€\n", "\u00a0\n", "\u200b\n", "x€y\n", "x\u200by\n", "\x0b\n", "\x07\n", "\x7f\n", "€=1\n", "π=1\n", "变量=1\n",
		"1_\n", "1__0\n", "0b2\n", "0b\n", "0b102\n", "0o8\n", "0o\n", "0o18\n", "0x\n", "0xz\n", "0x_1\n", "012\n", "00\n", "0_7\n", "0007\n", "1e\n", "1e+\n", "1e-\n", "1.e+\n", "1e+x\n", "1jj\n", "1j_x\n", "1if\n", "1in\n", "1is\n", "1or\n", "1and\n", "1else\n", "1for\n", "1not\n", "1abc\n", "0x1abc\n", ".5\n", "1.\n", "1.e2\n", "1e2j\n",
		"x=1\\x\n", "x=1\\ \n", "x=1\\\n", "\\\n", "\\\n x\n", "x\\\ny\n", "x=1\\\n+2\n",
		"\x00\n", "x\x00\n", "x=1\r\n", "x=1\r", "x\ry\n", "\f\n", " \fx\n",
		"f\"x\"\n", "f\"{x}\"\n", "f\"{x=}\"\n", "f\"{x!r}\"\n", "f\"{x:03}\"\n", "f\"{x:{w}}\"\n", "f\"{{}}\"\n", "f\"{ {1:2} }\"\n", "f\"\"\"{x}\n{y}\"\"\"\n", "f\"{(1,2)}\"\n", "f\"{\"x\"}\"\n", "t\"{x}\"\n", "tr\"{x!r:03}\"\n",
		"f\"{\"\n", "f\"}\"\n", "f\"{a!x}\"\n", "f\"{a:{b:{c:{d}}}}\"\n", "f\"{a:{b:{c}}}\"\n", "f\"{x\"\n", "f\"{x\n", "f\"\"\"{x\n", "f\"{x!\"\n", "f\"{x:\"\n", "f\"{x:\n}\"\n", "f\"{]\"\n", "f\"{)}\"\n", "f\"{a#c}\"\n", "ft\"x\"\n", "bf\"x\"\n", "ub\"x\"\n", "ur\"x\"\n",
		"\"\"\n", "\"\"\"\"\"\"\n", "''''''\n", "r\"\\\"\n", "br\"\\\"\n", "u\"x\"\n", "b\"x\"\n", "rb\"x\"\n", "fr\"{x}\"\n", "rf\"{x}\"\n", "t\"\"\n",
		"π=1\n", "π2=1\n", "_\u0301=1\n", "\u0301=1\n", "a\u0301=1\n", "a\u200c=1\n",
	}
	cases = append(cases, strings.Repeat("(", 201))
	cases = append(cases, "if x:\n"+strings.Repeat(" x\n", 101))
	cases = append(cases, "x="+strings.Repeat("1", 10000)+"\n")
	return cases
}

func TestErrors(t *testing.T) {
	cases := errorCorpusCases()
	if len(cases) < 60 {
		t.Fatalf("only %d error cases", len(cases))
	}
	requests := make([]map[string]string, len(cases))
	for i, src := range cases {
		requests[i] = map[string]string{"source": src}
	}
	for _, extra := range []bool{false, true} {
		refs := runOracle(t, requests, extra)
		var mismatches []oracleMismatch
		for i, ref := range refs {
			label := fmt.Sprintf("case %d %q", i, cases[i])
			gotJSON, wantJSON, matched := oracleComparison(t, cases[i], ref, extra)
			if !matched {
				mismatches = append(mismatches, oracleMismatch{
					index: i, label: label, request: requests[i], gotJSON: gotJSON, wantJSON: wantJSON,
				})
			}
		}
		if len(mismatches) == 0 {
			continue
		}
		fallbackReqs := make([]map[string]string, len(mismatches))
		for i, m := range mismatches {
			fallbackReqs[i] = m.request
		}
		refs315, err315 := runOracle315(fallbackReqs, extra)
		for i, m := range mismatches {
			if err315 == nil {
				m.oracle315JSON = oracleTokenErrorJSON(refs315[i])
				if m.gotJSON == m.oracle315JSON {
					continue
				}
			}
			if m.oracle315JSON != "" {
				t.Errorf("%s (extra=%v) mismatch\noracle 3.14: %.2000s\noracle 3.15: %.2000s\ngo:          %.2000s", m.label, extra, m.wantJSON, m.oracle315JSON, m.gotJSON)
			} else {
				t.Errorf("%s (extra=%v) mismatch\noracle: %.2000s\ngo:     %.2000s", m.label, extra, m.wantJSON, m.gotJSON)
			}
		}
	}
}

func BenchmarkTokenizerTypingPy(b *testing.B) {
	data, err := os.ReadFile("../../third_party/cpython-src/Lib/typing.py")
	if err != nil {
		b.Skip("CPython typing.py not available")
	}
	text := string(data)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		it := NewIter(stringIOReadline(text), false)
		for {
			_, err := it.Next()
			if err != nil {
				break
			}
		}
	}
}
