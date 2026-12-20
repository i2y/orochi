package ast_test

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/cpytest"
)

type astRequest struct {
	Source   string `json:"source"`
	Filename string `json:"filename"`
	Mode     string `json:"mode"`
	Dump     bool   `json:"dump"`
}

type astReply struct {
	Tree  json.RawMessage `json:"tree"`
	Dump  string          `json:"dump"`
	Error *struct {
		Type string `json:"type"`
	} `json:"error"`
}

// TestFromJSONLib loads CPython's tree of every file of Lib/ and checks that
// ast.Dump of the loaded tree is CPython's ast.dump of its tree.
func TestFromJSONLib(t *testing.T) {
	root := filepath.Join("..", "..", "third_party", "cpython-src", "Lib")
	if _, err := os.Stat(root); err != nil {
		t.Skip("CPython's source is needed: run tools/fetch-cpython.sh")
	}
	var files []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".py") {
			files = append(files, path)
		}
		return nil
	})
	if testing.Short() {
		files = files[:min(len(files), 200)]
	}

	// The tree being ported to is 3.15's: where its ast differs from 3.14's
	// (is_lazy of imports, anonymous-scope names), only the reference's dump
	// is orochi's, and its ast.dump omits Load contexts (ast.Dump315).
	command, dump := cpytest.Command, ast.Dump
	if _, ok := cpytest.Lookup315(); ok {
		command, dump = cpytest.Command315, ast.Dump315
	}
	cmd := command(t, "-c", cpytest.ASTJSON)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		enc := json.NewEncoder(stdin)
		for _, f := range files {
			src, err := os.ReadFile(f)
			if err != nil {
				panic(err)
			}
			enc.Encode(astRequest{Source: hex.EncodeToString(src), Filename: f, Mode: "exec", Dump: true})
		}
		stdin.Close()
	}()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(nil, 1<<30)
	var same, rejected int
	for _, f := range files {
		if !sc.Scan() {
			t.Fatalf("CPython stopped at %s: %v", f, sc.Err())
		}
		var r astReply
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if r.Error != nil {
			rejected++
			continue
		}
		n, err := ast.FromJSON(r.Tree)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if got := dump(n, true); got != r.Dump {
			i := 0
			for i < len(got) && i < len(r.Dump) && got[i] == r.Dump[i] {
				i++
			}
			lo := max(0, i-80)
			t.Errorf("%s: dumps differ at byte %d:\n got: ...%s\nwant: ...%s", f, i,
				got[lo:min(len(got), i+80)], r.Dump[lo:min(len(r.Dump), i+80)])
			continue
		}
		same++
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d files: %d identical, %d rejected by CPython", len(files), same, rejected)
}
