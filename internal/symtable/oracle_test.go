package symtable_test

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/symtable"
)

//go:generate python3 -m py_compile symtable_oracle.py

type oracleCase struct {
	Name     string
	Source   string
	Filename string
	Mode     string
}

type oracleRequest struct {
	ID       int    `json:"id"`
	Source   string `json:"source"`
	Filename string `json:"filename"`
	Mode     string `json:"mode"`
}

type oracleError struct {
	Type      string   `json:"type"`
	Args      []string `json:"args"`
	Msg       string   `json:"msg"`
	Filename  string   `json:"filename"`
	Lineno    *int     `json:"lineno"`
	Offset    *int     `json:"offset"`
	Text      *string  `json:"text"`
	EndLineno *int     `json:"end_lineno"`
	EndOffset *int     `json:"end_offset"`
}

type oracleSymbol struct {
	Name  string `json:"name"`
	Flags int64  `json:"flags"`
}

type oracleEntry struct {
	Type     int            `json:"type"`
	Name     string         `json:"name"`
	Lineno   int            `json:"lineno"`
	Nested   int            `json:"nested"`
	Symbols  []oracleSymbol `json:"symbols"`
	Varnames []string       `json:"varnames"`
	Children []*oracleEntry `json:"children"`
}

type oracleReply struct {
	ID           int             `json:"id"`
	Reply315     *oracleReply    `json:"-"`
	Tree         json.RawMessage `json:"tree"`
	ParseError   *oracleError    `json:"parse_error"`
	Symtable     *oracleEntry    `json:"symtable"`
	Error        *oracleError    `json:"error"`
	CompileFlags int             `json:"compile_flags"`
	FutureFlags  int             `json:"future_flags"`
	CompileError *oracleError    `json:"compile_error"`
}

// runOracleWithPython starts one CPython process, sends every case to it,
// stores its JSON lines in .cache/cacheName, and calls f for each decoded
// reply.
func runOracleWithPython(t *testing.T, python string, cacheName string, cases []oracleCase, f func(int, *oracleReply)) {
	t.Helper()
	script, err := filepath.Abs("symtable_oracle.py")
	if err != nil {
		t.Fatal(err)
	}
	// orochi: cpytest.Command uses -I, and isolated mode ignores
	// PYTHONHASHSEED. The order of CPython's sets is observable in the raw
	// symbol tables, so the oracle must run non-isolated with the seed that
	// symtable.go's translated set implementation uses.
	cmd := exec.Command(python, "-B", script)
	env := make([]string, 0, len(os.Environ())+2)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PYTHONHASHSEED=") {
			env = append(env, kv)
		}
	}
	cmd.Env = append(env, "PYTHONHASHSEED=0", "PYTHONDONTWRITEBYTECODE=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		enc := json.NewEncoder(stdin)
		for i, c := range cases {
			mode := c.Mode
			if mode == "" {
				mode = "exec"
			}
			filename := c.Filename
			if filename == "" {
				filename = c.Name
			}
			_ = enc.Encode(oracleRequest{
				ID:       i,
				Source:   hex.EncodeToString([]byte(c.Source)),
				Filename: filename,
				Mode:     mode,
			})
		}
		stdin.Close()
	}()

	cacheDir := filepath.Join("..", "..", ".cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(cacheDir, cacheName)
	cache, err := os.Create(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 1<<30)
	seen := 0
	for sc.Scan() {
		line := append([]byte(nil), sc.Bytes()...)
		cache.Write(line)
		cache.Write([]byte{'\n'})
		var r oracleReply
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatalf("oracle reply %d is not JSON: %v", seen, err)
		}
		f(seen, &r)
		seen++
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("reading oracle: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("oracle failed: %v\n%s", err, stderr.String())
	}
	if seen != len(cases) {
		t.Fatalf("oracle wrote %d replies for %d cases", seen, len(cases))
	}
}

// runOracle runs the cases with CPython 3.14, attaches the exact CPython
// 3.15 reply when that reference is configured, and calls f for each case.
// The 3.14 reply remains the primary oracle; buildAndCompare uses the 3.15
// reply only as an exact fallback for behavior that the language version
// changed intentionally.
func runOracle(t *testing.T, cacheName string, cases []oracleCase, f func(int, *oracleReply)) {
	t.Helper()
	replies := make([]*oracleReply, len(cases))
	runOracleWithPython(t, cpytest.Path(t), cacheName, cases, func(i int, r *oracleReply) {
		replies[i] = r
	})
	if python315, ok := cpytest.Lookup315(); ok {
		replies315 := make([]*oracleReply, len(cases))
		runOracleWithPython(t, python315, cacheName+".315", cases, func(i int, r *oracleReply) {
			replies315[i] = r
		})
		for i := range replies {
			replies[i].Reply315 = replies315[i]
		}
	}
	for i, r := range replies {
		f(i, r)
	}
}

func compareError(where string, got *pyerr.Exception, want *oracleError) string {
	if got == nil && want == nil {
		return ""
	}
	if got == nil {
		return fmt.Sprintf("%s: got no error, want %s: %s", where, want.Type, want.Msg)
	}
	if want == nil {
		return fmt.Sprintf("%s: got %s: %s, want no error", where, got.Type, got.Msg)
	}
	if got.Type != want.Type {
		return fmt.Sprintf("%s: error type got %s, want %s", where, got.Type, want.Type)
	}
	if got.Msg != want.Msg {
		return fmt.Sprintf("%s: error msg got %q, want %q", where, got.Msg, want.Msg)
	}
	if want.Lineno != nil && got.Lineno != *want.Lineno {
		return fmt.Sprintf("%s: error lineno got %d, want %d", where, got.Lineno, *want.Lineno)
	}
	if want.Offset != nil && got.Offset != *want.Offset {
		return fmt.Sprintf("%s: error offset got %d, want %d (msg %q)", where, got.Offset, *want.Offset, want.Msg)
	}
	if (want.EndLineno != nil) != got.EndLinenoSet || want.EndLineno != nil && got.EndLineno != *want.EndLineno {
		wantv := 0
		if want.EndLineno != nil {
			wantv = *want.EndLineno
		}
		return fmt.Sprintf("%s: error end_lineno got (%d,%v), want (%d,%v)", where, got.EndLineno, got.EndLinenoSet, wantv, want.EndLineno != nil)
	}
	if (want.EndOffset != nil) != got.EndOffsetSet || want.EndOffset != nil && got.EndOffset != *want.EndOffset {
		wantv := 0
		if want.EndOffset != nil {
			wantv = *want.EndOffset
		}
		return fmt.Sprintf("%s: error end_offset got (%d,%v), want (%d,%v)", where, got.EndOffset, got.EndOffsetSet, wantv, want.EndOffset != nil)
	}
	return ""
}

func compareEntries(path string, got *symtable.PySTEntryObject, want *oracleEntry, diffs *[]string) {
	if got == nil || want == nil {
		*diffs = append(*diffs, fmt.Sprintf("%s: got entry %v, want %v", path, got != nil, want != nil))
		return
	}
	if int(got.SteType) != want.Type {
		*diffs = append(*diffs, fmt.Sprintf("%s: type got %d, want %d", path, got.SteType, want.Type))
	}
	if got.SteName != want.Name {
		*diffs = append(*diffs, fmt.Sprintf("%s: name got %q, want %q", path, got.SteName, want.Name))
	}
	if got.SteLoc.Lineno != want.Lineno {
		*diffs = append(*diffs, fmt.Sprintf("%s: lineno got %d, want %d", path, got.SteLoc.Lineno, want.Lineno))
	}
	if got.SteNested != want.Nested {
		*diffs = append(*diffs, fmt.Sprintf("%s: nested got %d, want %d", path, got.SteNested, want.Nested))
	}
	keys := got.SteSymbols.Keys()
	if len(keys) != len(want.Symbols) {
		*diffs = append(*diffs, fmt.Sprintf("%s: symbols length got %d %v, want %d %v", path, len(keys), keys, len(want.Symbols), symbolNames(want.Symbols)))
	} else {
		for i, key := range keys {
			ws := want.Symbols[i]
			if key != ws.Name {
				*diffs = append(*diffs, fmt.Sprintf("%s: symbol %d name got %q, want %q (got order %v; want %v)", path, i, key, ws.Name, keys, symbolNames(want.Symbols)))
				continue
			}
			flags, _ := got.SteSymbols.Get(key)
			if flags != ws.Flags {
				*diffs = append(*diffs, fmt.Sprintf("%s: symbol %q flags got %#x, want %#x", path, key, flags, ws.Flags))
			}
		}
	}
	if len(got.SteVarnames) != len(want.Varnames) {
		*diffs = append(*diffs, fmt.Sprintf("%s: varnames got %v, want %v", path, got.SteVarnames, want.Varnames))
	} else {
		for i := range got.SteVarnames {
			if got.SteVarnames[i] != want.Varnames[i] {
				*diffs = append(*diffs, fmt.Sprintf("%s: varname %d got %q, want %q", path, i, got.SteVarnames[i], want.Varnames[i]))
			}
		}
	}
	if len(got.SteChildren) != len(want.Children) {
		*diffs = append(*diffs, fmt.Sprintf("%s: children length got %d (%s), want %d (%s)", path,
			len(got.SteChildren), childNames(got.SteChildren), len(want.Children), oracleChildNames(want.Children)))
		return
	}
	for i := range got.SteChildren {
		compareEntries(path+"/"+want.Children[i].Name, got.SteChildren[i], want.Children[i], diffs)
		if len(*diffs) > 20 {
			return
		}
	}
}

func symbolNames(symbols []oracleSymbol) []string {
	names := make([]string, len(symbols))
	for i, s := range symbols {
		names[i] = s.Name
	}
	return names
}

func childNames(children []*symtable.PySTEntryObject) []string {
	names := make([]string, len(children))
	for i, c := range children {
		names[i] = c.SteName
	}
	return names
}

func oracleChildNames(children []*oracleEntry) []string {
	names := make([]string, len(children))
	for i, c := range children {
		names[i] = c.Name
	}
	return names
}

// buildAndCompareOne runs orochi's future and symtable stages on one
// CPython tree and compares both the table and the error with that oracle.
func buildAndCompareOne(t *testing.T, c oracleCase, r *oracleReply) (built bool, diff string) {
	t.Helper()
	if r.ParseError != nil {
		return false, "parse error"
	}
	mod, err := ast.FromJSON(r.Tree)
	if err != nil {
		t.Fatalf("%s: ast.FromJSON: %v", c.Name, err)
	}
	future, futureErr := symtable.PyFutureFromAST(mod.(ast.ModTy), c.Filename, []byte(c.Source))
	if futureErr != nil {
		// future.c errors are reported by the same symtable.symtable oracle call.
		diff = compareError("future", futureErr, r.Error)
		return false, diff
	}
	st, buildErr := symtable.PySymtableBuild(mod.(ast.ModTy), c.Filename, future, []byte(c.Source))
	if diff := compareError("symtable", buildErr, r.Error); diff != "" {
		return false, diff
	}
	if buildErr != nil {
		return false, ""
	}
	var diffs []string
	compareEntries(c.Name, st.StTop, r.Symtable, &diffs)
	if len(diffs) != 0 {
		return true, strings.Join(diffs, "\n")
	}
	return true, ""
}

// buildAndCompare compares with CPython 3.14, falling back to an exact
// CPython 3.15 result for behavior whose change is part of the language
// migration. The 3.15 comparison is built from the 3.15 AST, so it does not
// merely excuse differences in the table.
func buildAndCompare(t *testing.T, c oracleCase, r *oracleReply) (built bool, diff string) {
	t.Helper()
	built, diff = buildAndCompareOne(t, c, r)
	if diff == "" || r.Reply315 == nil {
		return built, diff
	}
	built315, diff315 := buildAndCompareOne(t, c, r.Reply315)
	if diff315 == "" {
		return built315, ""
	}
	return built, diff
}
